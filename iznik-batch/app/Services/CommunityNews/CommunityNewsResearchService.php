<?php

namespace App\Services\CommunityNews;

use App\Models\CommunityNewsArea;
use App\Models\CommunityNewsItem;
use App\Models\Group;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Facades\Log;
use Illuminate\Support\Facades\Process;

/**
 * Researches an area and writes a handful of warm, local Community News nuggets.
 *
 * One Anthropic call per area, using the web_search server tool to find genuinely
 * local goings-on, returning a friendly intro + a list of items as JSON. This is
 * the "rip-off" of the zeitgeist digest-brief: gather locality content, then one
 * model call writes the briefing. Everything else is deterministic PHP.
 */
class CommunityNewsResearchService
{
    private const ANTHROPIC_URL = 'https://api.anthropic.com/v1/messages';

    /** Both prompts ask what the area covers; the answer cannot change mid-run. */
    private array $placesMemo = [];

    /** The pages the current run's web search returned, keyed by normalised URL. */
    private array $searchedUrls = [];

    /** The same links without their queries. */
    private array $searchedPages = [];

    /** Built-in CLI tools the research never needs: it reads the web, not our files. */
    private const CLI_REFUSED_TOOLS = 'Read,Grep,Glob,Bash,Edit,MultiEdit,Write,NotebookEdit,Task';

    public function __construct(
        private CommunityNewsSourceService $sources,
        private SourceFreshness $freshness,
        private CommunityNewsAreaService $areas,
    ) {
    }

    /**
     * Research one area and (unless dry-run) store fresh CommunityNewsItem rows.
     *
     * @return array{ok:bool, items:int, intro:?string, preview?:array}
     */
    public function researchArea(CommunityNewsArea $area, bool $dryRun = false): array
    {
        // Maintain the curated source store (spot dead feeds) on each real run,
        // then seed the model with the live known-good local sources.
        if (!$dryRun) {
            $this->sources->maintainArea($area);
        }
        $seedSources = $this->sources->liveSourcesForArea($area);

        $parsed = $this->generate($area, $seedSources);
        if ($parsed === null) {
            return ['ok' => false, 'items' => 0, 'intro' => null];
        }

        [$intro, $items] = $parsed;

        if ($dryRun) {
            return ['ok' => true, 'items' => count($items), 'intro' => $intro, 'preview' => $items];
        }

        $stored = 0;
        foreach ($items as $it) {
            if ($this->alreadyResearched($area, $it['url'])) {
                Log::info('CommunityNews: skipping a URL already researched for this area', [
                    'area' => $area->id,
                    'url' => $it['url'],
                ]);
                continue;
            }

            // The date filters downstream only catch events already over; this
            // catches the opposite, a stale source written up as current.
            $stale = $this->freshness->staleReason($it['url'], $it['date'] ?? null);
            if ($stale !== null) {
                Log::info('CommunityNews: rejecting an item with a stale source', [
                    'area' => $area->id,
                    'title' => $it['title'],
                    'url' => $it['url'],
                    'reason' => $stale,
                ]);
                continue;
            }

            CommunityNewsItem::create([
                'areaid' => $area->id,
                'title' => mb_substr($it['title'], 0, 250),
                'snippet' => $it['blurb'],
                'url' => $it['url'],
                'source' => $it['source'] !== null ? mb_substr($it['source'], 0, 250) : null,
                // Null unless this is a dated event; the newsletter uses it to
                // skip anything already over by the time it sends.
                'event_date' => $it['date'] ?? null,
                'researched_at' => now(),
            ]);
            $stored++;
        }

        $area->update([
            'lastresearched' => now(),
            'intro' => $intro !== '' ? $intro : $area->intro,
        ]);

        return ['ok' => true, 'items' => $stored, 'intro' => $intro];
    }

    /**
     * Make the model call (with web_search) and parse the result.
     *
     * @return array{0:string,1:array<int,array{title:string,blurb:string,url:?string,source:?string}>}|null
     */
    public function generate(CommunityNewsArea $area, array $seedSources = []): ?array
    {
        $mode = $this->driverMode();
        if ($mode === null) {
            Log::warning('CommunityNews: no Anthropic credentials — set CLAUDE_CODE_OAUTH_TOKEN (from `claude setup-token`) to run on a Claude subscription, or ANTHROPIC_API_KEY; cannot research', ['area' => $area->id]);
            return null;
        }

        $maxItems = (int) config('freegle.communitynews.items_per_area', 6);

        $this->searchedUrls = [];
        $this->searchedPages = [];
        $finalText = $mode === 'subscription'
            ? $this->researchViaCli($area, $seedSources)
            : $this->researchViaApi($area, $seedSources);

        if ($finalText === null || trim($finalText) === '') {
            Log::warning('CommunityNews: empty research response', ['area' => $area->id]);
            return null;
        }

        $parsed = $this->parse($finalText, $maxItems);
        if ($parsed === null) {
            return null;
        }

        [$intro, $items] = $parsed;

        return [$intro, $this->keepFoundLinks($area, $items, $seedSources)];
    }

    /**
     * Keeps an item only when its link is one the run's web search returned, or is on the site of
     * one of the area's curated sources. Items are published as Freegle, so a link the model wrote
     * itself, perhaps because a page told it to, is left out.
     */
    private function keepFoundLinks(CommunityNewsArea $area, array $items, array $seedSources): array
    {
        $sourceHosts = [];
        foreach ($seedSources as $s) {
            $host = self::host((string) ($s['url'] ?? ''));
            if ($host !== null) {
                $sourceHosts[$host] = true;
            }
        }

        return array_values(array_filter($items, function (array $it) use ($area, $sourceHosts) {
            if ($it['url'] === null) {
                return true;
            }
            $host = self::host($it['url']);
            if ($this->wasSearched($it['url']) || ($host !== null && isset($sourceHosts[$host]))) {
                return true;
            }
            Log::info('CommunityNews: leaving out an item whose link the search did not return', [
                'area' => $area->id,
                'title' => $it['title'],
                'url' => $it['url'],
            ]);

            return false;
        }));
    }

    /** Lower-case host without a leading www., or null when the URL has none. */
    private static function host(string $url): ?string
    {
        $host = parse_url($url, PHP_URL_HOST);
        if (! is_string($host) || $host === '') {
            return null;
        }

        return preg_replace('/^www\./', '', strtolower($host));
    }

    /**
     * A URL compared without its scheme, fragment, a trailing slash or the case of the host. With
     * $withQuery false the query is left off too.
     */
    private static function normaliseUrl(string $url, bool $withQuery = true): string
    {
        $url = trim(preg_replace('/#.*$/s', '', $url));
        $parts = parse_url($url);
        if (! is_array($parts) || ! isset($parts['host'])) {
            return $url;
        }

        $path = rtrim($parts['path'] ?? '', '/');

        return '//'.strtolower(self::host($url).(isset($parts['port']) ? ':'.$parts['port'] : ''))
            .$path.($withQuery && isset($parts['query']) ? '?'.$parts['query'] : '');
    }

    /**
     * Whether the search returned this link. A link with no query also matches a result that had
     * one, since the model often leaves off tracking parameters.
     */
    private function wasSearched(string $url): bool
    {
        if (isset($this->searchedUrls[self::normaliseUrl($url)])) {
            return true;
        }

        return parse_url($url, PHP_URL_QUERY) === null
            && isset($this->searchedPages[self::normaliseUrl($url, false)]);
    }

    private function rememberSearched(string $url): void
    {
        if (preg_match('#^https?://#i', $url)) {
            $this->searchedUrls[self::normaliseUrl($url)] = true;
            $this->searchedPages[self::normaliseUrl($url, false)] = true;
        }
    }

    /**
     * True when this area has already had this exact URL written up recently.
     *
     * Research runs every few days and keeps re-finding the same pages, so the
     * same story lands repeatedly: the 2014 RiverFest article was harvested for
     * Hove twice within six days, and the second copy is the one that reached
     * the newsfeed. Bounded rather than forever so a genuinely annual event can
     * come round again.
     */
    private function alreadyResearched(CommunityNewsArea $area, ?string $url): bool
    {
        if ($url === null || trim($url) === '') {
            return false;
        }

        $days = max(1, (int) config('freegle.communitynews.source_dedup_days', 180));

        return CommunityNewsItem::where('areaid', $area->id)
            ->where('url', $url)
            ->where('researched_at', '>', now()->subDays($days))
            ->exists();
    }

    /**
     * Which backend runs the research call.
     *
     *  - 'subscription': a `claude setup-token` OAuth token (CLAUDE_CODE_OAUTH_TOKEN)
     *    is configured — run headlessly on a Claude subscription via the `claude`
     *    CLI, with no metered API spend. Takes precedence when set.
     *  - 'api': only ANTHROPIC_API_KEY is set — the raw Messages-API call.
     *  - null: neither credential configured; research is a no-op.
     */
    private function driverMode(): ?string
    {
        if (trim((string) config('freegle.communitynews.oauth_token', '')) !== '') {
            return 'subscription';
        }
        if (trim((string) config('freegle.communitynews.anthropic_api_key', '')) !== '') {
            return 'api';
        }

        return null;
    }

    /**
     * Metered path: one raw Anthropic Messages-API call using the web_search
     * (and, when we have curated seeds, web_fetch) server tools. Returns the
     * model's final text, or null on failure.
     */
    private function researchViaApi(CommunityNewsArea $area, array $seedSources): ?string
    {
        $apiKey = config('freegle.communitynews.anthropic_api_key');
        $model = config('freegle.communitynews.model', 'claude-opus-4-8');
        $maxItems = (int) config('freegle.communitynews.items_per_area', 6);
        $maxIterations = (int) config('freegle.communitynews.max_search_iterations', 8);

        $messages = [[
            'role' => 'user',
            'content' => $this->userPrompt($area, $maxItems, $seedSources),
        ]];

        $tools = [[
            'type' => 'web_search_20260209',
            'name' => 'web_search',
            'max_uses' => 8,
            'user_location' => [
                'type' => 'approximate',
                'country' => 'GB',
                'city' => $this->plainAreaName($area),
            ],
        ]];

        // With curated local feeds to hand, let the model fetch them directly.
        // web_fetch only fetches URLs already in the conversation — i.e. the seed
        // list we put in the prompt — so it can't wander off to arbitrary pages.
        if (!empty($seedSources)) {
            $tools[] = [
                'type' => 'web_fetch_20260209',
                'name' => 'web_fetch',
                'max_uses' => 10,
            ];
        }

        for ($iter = 0; $iter < max(1, $maxIterations); $iter++) {
            try {
                $response = Http::timeout(180)
                    ->withHeaders([
                        'x-api-key' => $apiKey,
                        'anthropic-version' => '2023-06-01',
                        'content-type' => 'application/json',
                    ])
                    ->post(self::ANTHROPIC_URL, [
                        'model' => $model,
                        'max_tokens' => 4096,
                        'system' => $this->systemPrompt($area),
                        'messages' => $messages,
                        'tools' => $tools,
                    ]);
            } catch (\Throwable $e) {
                Log::warning('CommunityNews research call threw', ['area' => $area->id, 'error' => $e->getMessage()]);
                return null;
            }

            if (!$response->successful()) {
                Log::warning('CommunityNews research call failed', [
                    'area' => $area->id,
                    'status' => $response->status(),
                    'body' => mb_substr($response->body(), 0, 500),
                ]);
                return null;
            }

            $data = $response->json();
            $this->logUsage($area, $model, $data);
            $content = $data['content'] ?? [];
            $stop = $data['stop_reason'] ?? null;

            $thisText = '';
            foreach ($content as $block) {
                if (($block['type'] ?? '') === 'text') {
                    $thisText .= $block['text'];
                }
                if (($block['type'] ?? '') === 'web_search_tool_result' && is_array($block['content'] ?? null)) {
                    foreach ($block['content'] as $found) {
                        if (is_array($found) && is_string($found['url'] ?? null)) {
                            $this->rememberSearched($found['url']);
                        }
                    }
                }
            }

            // web_search runs a server-side loop; pause_turn means "resume" —
            // echo the assistant turn back and continue (no new user message).
            if ($stop === 'pause_turn') {
                $messages[] = ['role' => 'assistant', 'content' => $content];
                continue;
            }

            return $thisText;
        }

        return null;
    }

    /**
     * Subscription path: run the same research headlessly through the `claude`
     * CLI on a `claude setup-token` OAuth token (CLAUDE_CODE_OAUTH_TOKEN) — no
     * metered API spend. The CLI's built-in WebSearch (and WebFetch, when we have
     * curated seed URLs) stands in for the Messages-API server tools. Returns the
     * model's final text, or null on failure.
     *
     * Runs with a clean per-run CLAUDE_CONFIG_DIR so this repo's Claude hooks /
     * skills / settings never load into an unattended batch job, and in non-bare
     * mode (bare mode ignores CLAUDE_CODE_OAUTH_TOKEN). --output-format json wraps
     * the answer as {"result": "<text>", ...}.
     */
    private function researchViaCli(CommunityNewsArea $area, array $seedSources): ?string
    {
        $token = trim((string) config('freegle.communitynews.oauth_token', ''));
        $model = (string) config('freegle.communitynews.model', 'claude-opus-4-8');
        $maxItems = (int) config('freegle.communitynews.items_per_area', 6);
        $bin = (string) config('freegle.communitynews.claude_bin', 'claude');

        $configDir = trim((string) config('freegle.communitynews.claude_config_dir', ''));
        if ($configDir === '') {
            $configDir = rtrim(sys_get_temp_dir(), '/') . '/cn-claude-' . $area->id;
        }
        @mkdir($configDir, 0700, true);

        $allowedTools = empty($seedSources) ? 'WebSearch' : 'WebSearch,WebFetch';

        // stream-json shows the search results as well as the answer, so the links can be checked
        // against what the search returned.
        $command = [
            $bin,
            '-p', $this->userPrompt($area, $maxItems, $seedSources),
            '--append-system-prompt', $this->systemPrompt($area),
            '--allowedTools', $allowedTools,
            '--disallowedTools', self::CLI_REFUSED_TOOLS,
            '--model', $model,
            '--output-format', 'stream-json',
            '--verbose',
        ];

        try {
            // A full Opus research run (several web searches + writing) can
            // comfortably exceed 4 minutes; the API path effectively gets
            // 180s × max_search_iterations, so give the one-shot CLI similar room.
            // Run in the config directory, which holds nothing of ours, so the CLI has no app files to hand.
            $result = Process::timeout(600)
                ->path($configDir)
                ->env([
                    'CLAUDE_CODE_OAUTH_TOKEN' => $token,
                    'CLAUDE_CONFIG_DIR' => $configDir,
                    // Make the subscription token win: the CLI bills the metered API whenever
                    // ANTHROPIC_API_KEY is present (the reason monitor-fsm/run-loop.sh unsets it),
                    // and the batch process inherits that key from its own environment. `false`
                    // removes it from the child env (Symfony Process convention) so `claude`
                    // authenticates with the setup-token subscription, not the API key.
                    'ANTHROPIC_API_KEY' => false,
                ])
                ->run($command);
        } catch (\Throwable $e) {
            Log::warning('CommunityNews claude CLI threw', ['area' => $area->id, 'error' => $e->getMessage()]);
            return null;
        }

        // The last event is {"type":"result","result":"<text>","total_cost_usd":...,"usage":{...}}.
        $decoded = $this->readCliStream($result->output());
        if (is_array($decoded)) {
            $this->logUsage($area, $model, $decoded);
        }

        // A used-up subscription refuses every call until it resets, so trying the next area only adds a refusal.
        if (is_array($decoded) && !empty($decoded['is_error']) && (int) ($decoded['api_error_status'] ?? 0) === 429) {
            throw new CommunityNewsLimitReached((string) ($decoded['result'] ?? 'usage limit reached'));
        }

        if (!$result->successful()) {
            Log::warning('CommunityNews claude CLI failed', [
                'area' => $area->id,
                'exit' => $result->exitCode(),
                'err' => mb_substr($result->errorOutput(), 0, 500),
                // A refusal such as a used-up subscription is reported here, not on stderr.
                'result' => is_array($decoded) ? mb_substr((string) ($decoded['result'] ?? ''), 0, 300) : null,
            ]);
            return null;
        }

        if (!is_array($decoded) || !array_key_exists('result', $decoded)) {
            Log::warning('CommunityNews: unparseable claude CLI output', [
                'area' => $area->id,
                'raw' => mb_substr($result->output(), 0, 300),
            ]);
            return null;
        }

        return (string) $decoded['result'];
    }

    /**
     * Reads the CLI's stream-json output: remembers the pages each WebSearch call returned, and
     * gives back the result event, or null when there is none.
     */
    private function readCliStream(string $output): ?array
    {
        $searches = [];
        $final = null;
        foreach (preg_split('/\R/', $output) as $line) {
            $event = json_decode(trim($line), true);
            if (! is_array($event)) {
                continue;
            }
            $type = $event['type'] ?? '';
            if ($type === 'result') {
                $final = $event;
                continue;
            }
            $content = $event['message']['content'] ?? null;
            if (! is_array($content)) {
                continue;
            }
            foreach ($content as $block) {
                if (! is_array($block)) {
                    continue;
                }
                if ($type === 'assistant' && ($block['type'] ?? '') === 'tool_use' && ($block['name'] ?? '') === 'WebSearch') {
                    $searches[(string) ($block['id'] ?? '')] = true;
                } elseif ($type === 'user' && ($block['type'] ?? '') === 'tool_result'
                    && isset($searches[(string) ($block['tool_use_id'] ?? '')])) {
                    $text = $block['content'] ?? '';
                    if (is_array($text)) {
                        $text = implode("\n", array_map(fn ($part) => is_array($part) && is_string($part['text'] ?? null) ? $part['text'] : '', $text));
                    }
                    // The result lists the pages as JSON: [{"title":"...","url":"..."}, ...].
                    preg_match_all('#"url"\s*:\s*("(?:[^"\\\\]|\\\\.)*")#i', (string) $text, $m);
                    foreach ($m[1] as $quoted) {
                        $url = json_decode($quoted);
                        if (is_string($url)) {
                            $this->rememberSearched($url);
                        }
                    }
                }
            }
        }

        return $final;
    }

    /**
     * One log line per model call with what it used, so the research's share of a shared subscription can be
     * measured. The CLI's result and a Messages-API response both carry a 'usage' block; the CLI adds the cost,
     * the turns and the web searches. A missing figure is logged as null, not 0.
     */
    private function logUsage(CommunityNewsArea $area, string $model, array $data): void
    {
        $usage = is_array($data['usage'] ?? null) ? $data['usage'] : [];
        $tools = is_array($usage['server_tool_use'] ?? null) ? $usage['server_tool_use'] : [];
        Log::info('CommunityNews research usage', [
            'area' => $area->id,
            'model' => $model,
            'input_tokens' => $usage['input_tokens'] ?? null,
            'output_tokens' => $usage['output_tokens'] ?? null,
            'cache_creation_tokens' => $usage['cache_creation_input_tokens'] ?? null,
            'cache_read_tokens' => $usage['cache_read_input_tokens'] ?? null,
            'web_searches' => $tools['web_search_requests'] ?? null,
            'web_fetches' => $tools['web_fetch_requests'] ?? null,
            'turns' => $data['num_turns'] ?? null,
            'duration_ms' => $data['duration_ms'] ?? null,
            'cost_usd' => $data['total_cost_usd'] ?? null,
            'error' => (bool) ($data['is_error'] ?? false),
        ]);
    }

    /**
     * Null only when the answer has no readable JSON. An answer that found nothing is still an answer: it comes
     * back with no items so the area is stamped as researched, or it would head the oldest-first queue every hour.
     *
     * @return array{0:string,1:array}|null
     */
    public function parse(string $text, int $maxItems): ?array
    {
        $json = $this->extractJson($text);
        if ($json === null) {
            Log::warning('CommunityNews: could not parse research JSON', ['preview' => mb_substr($text, 0, 300)]);
            return null;
        }

        $intro = isset($json['intro']) && is_string($json['intro']) ? $this->replaceEmDashes(trim($json['intro'])) : '';
        // Zero mixed language: a token "Shwmae, Caernarfon!" opening never
        // reaches the stored intro, however the model phrases it. Items are
        // exempt - a Welsh event NAME is a name, not a greeting.
        $intro = IntroLanguage::stripForeignGreeting($intro);

        $items = [];
        foreach ((array) ($json['items'] ?? []) as $it) {
            if (!is_array($it)) {
                continue;
            }
            $title = $this->replaceEmDashes(trim((string) ($it['title'] ?? '')));
            $blurb = $this->replaceEmDashes(trim((string) ($it['blurb'] ?? '')));
            if ($title === '' || $blurb === '') {
                continue;
            }
            $url = isset($it['url']) ? trim((string) $it['url']) : '';
            if ($url !== '' && !preg_match('#^https?://#i', $url)) {
                $url = '';
            }
            $items[] = [
                'title' => $title,
                'blurb' => $blurb,
                'url' => $url !== '' ? $url : null,
                'source' => isset($it['source']) && trim((string) $it['source']) !== '' ? trim((string) $it['source']) : null,
                'date' => $this->parseEventDate($it['date'] ?? null),
            ];
            if (count($items) >= $maxItems) {
                break;
            }
        }

        return [$intro, $items];
    }

    /**
     * The day an item's event happens, or null when it isn't a dated event.
     *
     * Deliberately strict: only an exact YYYY-MM-DD is accepted. A loose parse
     * would happily read "Saturday" as some arbitrary date, and a wrong date is
     * far worse than none — it either hides an event that is still to come or
     * lets a past one through, which is the whole problem this exists to stop.
     * Anything unparseable, or absurdly far from now, is treated as "no date"
     * and the item simply flows through as undated.
     */
    private function parseEventDate(mixed $raw): ?string
    {
        if (!is_string($raw)) {
            return null;
        }
        $value = trim($raw);
        if ($value === '' || !preg_match('/^\d{4}-\d{2}-\d{2}$/', $value)) {
            return null;
        }

        try {
            $date = \Carbon\Carbon::createFromFormat('Y-m-d', $value);
        } catch (\Throwable $e) {
            return null;
        }
        // createFromFormat accepts overflow (2026-02-31 becomes 3 March), which
        // means a nonsense date would silently become a real one.
        if ($date === false || $date->format('Y-m-d') !== $value) {
            return null;
        }

        // A community listing is about the coming weeks. A date years out is a
        // parsing artefact (or a typo in the source), not a real local event, and
        // trusting it would keep a stale item eligible indefinitely.
        if ($date->lt(now()->subYear()) || $date->gt(now()->addYear())) {
            return null;
        }

        return $date->toDateString();
    }

    /**
     * House style: no em dashes in member-facing news text. Enforced in code
     * rather than the prompt so it holds however the model phrases things.
     */
    private function replaceEmDashes(string $text): string
    {
        return trim(preg_replace('/\s*—\s*/u', ' - ', $text));
    }

    private function extractJson(string $text): ?array
    {
        $text = trim($text);

        // Strip a ```json ... ``` fence if present.
        if (preg_match('/```(?:json)?\s*(.*?)\s*```/s', $text, $m)) {
            $text = $m[1];
        }

        $start = strpos($text, '{');
        $end = strrpos($text, '}');
        if ($start === false || $end === false || $end < $start) {
            return null;
        }

        $decoded = json_decode(substr($text, $start, $end - $start + 1), true);

        return is_array($decoded) ? $decoded : null;
    }

    private function systemPrompt(CommunityNewsArea $area): string
    {
        $name = $area->name;
        $coverage = $this->coverageBlock($area);
        $localTo = $this->localToPhrase($area);

        return <<<SYS
        You are the editor of "Community News", a warm, gently quirky round-up of genuinely local goings-on for {$name}.
        {$coverage}

        It goes out to ordinary Freegle members. Freegle is a UK network where neighbours give away things they no longer need, for free — keeping usable stuff out of landfill. Your readers are normal people (not professionals or activists) who care a little about their community and about not being wasteful. Write for them: friendly, down-to-earth, a touch of warmth and humour, never corporate, worthy or preachy.

        Use web search to find REAL, CURRENT, interesting local things in and around {$localTo} — community events, litter picks, swaps and give-aways, festivals and fairs, library/park/museum happenings, local good-news stories, seasonal things to do, and environmental or reuse-flavoured bits — the sort of thing a friendly neighbour would tip you off about. Prefer this week and the next couple of weeks.

        Rules:
        - Only include things you actually found via search, each with a real source URL. Never invent an event, date, place or link.
        - Check every source is CURRENT before you use it. Local events recur every year and old write-ups rank well in search, so an article about a PREVIOUS year's edition looks exactly like this year's. Check when the page was published and what year its text and any poster image give; if it describes an earlier year, or you cannot tell that it is about the coming weeks, leave the item out. Never carry a date forward from an old article into this year.
        - Keep everything genuinely LOCAL to {$localTo}. If you can't find enough real local material, return fewer items — quality over quantity.
        - Say WHERE each item is, by name, in the text of the item. A reader at one end of the area needs to know at a glance whether something is near them.
        - Do NOT include repair cafés or Restart/Fixit-style repair events — Freegle already lists these separately (synced from the Restart Project and Repair Café Wales), so they would be duplicates.
        - UK English. Light, second-person, roughly 40-60 words per item: what it is and why someone might fancy it. No hashtags, no marketing-speak, at most the occasional emoji.
        - Write ENTIRELY in English, the intro included, even for areas in Wales or Scotland. Never open with or sprinkle in greetings or phrases from Welsh, Gaelic or any other language ("Croeso", "Shwmae", "Bore da"): a half-and-half opening like "Croeso i mid August" reads as tokenism, not warmth. Welsh or Gaelic NAMES of places, events and organisations (the Eisteddfod, a Menter Iaith event) are fine when that is their real name.
        - Where it fits NATURALLY, end an item with a short, playful Freegle tie-in — one sentence linking the story to giving or asking for things on your local Freegle community ("Need dancing shoes? Ask on Freegle", "Got records gathering dust? Someone nearby would love them"). Skip it where it would feel forced; never salesy.
        - Give dates ABSOLUTELY ("Saturday 2 August", "until 14 September"), never relatively ("this Saturday", "tomorrow", "next week") — items may be published up to a couple of weeks after you write them, so relative dates go stale.
        - Don't plug Freegle itself unless a Freegle event genuinely comes up.
        SYS;
    }

    private function userPrompt(CommunityNewsArea $area, int $maxItems, array $seedSources = []): string
    {
        $name = $area->name;
        $lat = $area->lat;
        $lng = $area->lng;
        $groups = $this->groupNames($area);
        $places = $this->places($area);
        $placeLine = $places
            ? "\nPlaces in this area, biggest first: " . implode(', ', $places)
                . ". Spread the items across them rather than clustering on {$name}."
            : '';
        $seedBlock = $this->seedBlock($seedSources);
        // The model cannot resolve "this Saturday" without knowing today's date.
        $today = now()->toDateString();

        return <<<USER
        Area: {$name} (roughly centred on {$lat}, {$lng}; it covers the Freegle communities: {$groups}).{$placeLine}
        {$seedBlock}
        Find up to {$maxItems} interesting, genuinely local community happenings for readers here, this week or in the next couple of weeks.

        If an item happens on a particular day, give that day as "date" in YYYY-MM-DD form. Today is {$today}, so work out the actual date of anything described as "Saturday" or "next week". Give the FINAL day for something running over several days — readers stop being shown an item once its date has passed, and a multi-day event is still worth going to until it ends. If your blurb mentions a specific day ("Saturday 8 August"), you MUST also supply the matching "date" — blurb and date must always agree. Leave "date" out only when the item genuinely has no date — an ongoing service, a new footpath, a refurbished library — and never guess: for an undated item, an omitted date is much better than a wrong one.

        Then reply with ONLY a JSON object — no prose, no code fences — in exactly this shape:
        {"intro":"one or two warm, quirky sentences in UK English introducing this week's round-up for {$name}","items":[{"title":"punchy title","blurb":"~45-word friendly description","url":"the source URL you found","source":"the site or organisation name","date":"YYYY-MM-DD or omitted"}]}
        USER;
    }

    /** A prompt block listing the curated local sources to check first. */
    private function seedBlock(array $seedSources): string
    {
        if (empty($seedSources)) {
            return '';
        }

        $lines = [];
        foreach (array_slice($seedSources, 0, 30) as $s) {
            $lines[] = '- ' . $s['name'] . ' (' . $s['url'] . ')';
        }
        $list = implode("\n", $lines);

        return "\nCheck these known-good LOCAL sources FIRST (fetch them) for what's on, then use web search to fill any gaps:\n{$list}\n";
    }

    /**
     * The prompt's statement of what this area covers.
     *
     * One digest for the whole area is the point: a member is mailed for the
     * community whose catchment they live in, so the round-up has to be about
     * everywhere in it, not just the town the area happens to be named after.
     */
    /** @return array<int,string> */
    private function places(CommunityNewsArea $area): array
    {
        return $this->placesMemo[$area->id] ??= $this->areas->placesCovered($area);
    }

    private function coverageBlock(CommunityNewsArea $area): string
    {
        $places = $this->places($area);
        if (count($places) < 2) {
            return '';
        }

        $list = implode(', ', $places);

        return "This area takes in {$list}. Readers live across all of it, so cover the area as a whole: "
            . 'a round-up that only ever visits the biggest town is no use to someone at the other end. '
            . 'One round-up for the lot, with the items spread about.';
    }

    /** How to describe the area's ground in a sentence. */
    private function localToPhrase(CommunityNewsArea $area): string
    {
        $places = $this->places($area);
        if (count($places) < 2) {
            return $area->name;
        }

        return implode(', ', $places);
    }

    private function groupNames(CommunityNewsArea $area): string
    {
        $ids = array_map('intval', $area->groupids ?? []);
        if (empty($ids)) {
            return $area->name;
        }

        $names = Group::whereIn('id', $ids)
            ->orderBy('id')
            ->limit(30)
            ->pluck('namefull', 'id')
            ->map(fn ($full, $id) => $full)
            ->filter()
            ->values()
            ->all();

        return $names ? implode(', ', $names) : $area->name;
    }

    private function plainAreaName(CommunityNewsArea $area): string
    {
        // Drop a trailing "& nearby" tag for the search location hint.
        return trim(preg_replace('/\s*&\s*nearby\s*$/i', '', $area->name)) ?: $area->name;
    }
}
