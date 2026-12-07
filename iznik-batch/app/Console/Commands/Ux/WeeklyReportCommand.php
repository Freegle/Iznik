<?php

namespace App\Console\Commands\Ux;

use App\Console\Concerns\OnCronJobsTab;
use App\Services\LokiService;
use App\Services\Ux\UxRollupService;
use Carbon\Carbon;
use Illuminate\Console\Command;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Mail;
use Illuminate\Support\Facades\Schema;
use Symfony\Component\Console\Attribute\AsCommand;

/**
 * Mondays: mail the five week-on-week changes in getting through a form, clicks that did nothing and
 * second thoughts that are least likely to be chance, from the ux_* rollup tables, so a person knows
 * where to look and what to look at. Nothing acts on it.
 *
 * The mail is read by people who do not know the telemetry, so it is written in plain words: each
 * change starts with Better, Worse or Mixed and where (which device), names pages and parts of pages
 * as a member would, and gives last week before this week. No statistics words, code names or HTML
 * tags reach it.
 *
 * The mail gives shares and relative changes, never counts. How many people came is set by things
 * outside the site (the weather, a news story, a scraper), so a count on its own says nothing about
 * the site; a share does.
 *
 * - A share is over people, not events: a person is counted once a day, by member id or else by
 *   address (the people_* columns the rollup writes). A week rolled up before those columns existed
 *   is compared in events, and the mail says so.
 * - When only the arrivals at a form step moved, on some device, that is probably traffic and not the
 *   page. It is listed apart, in one line, and left out of the comparison.
 * - Each change is compared device by device, only on devices with enough people in both weeks, and
 *   ranked by how unlikely it is to be chance (a two-proportion z score), which the mail does not
 *   print. A difference that small samples would throw up by chance (z under MIN_Z) is not listed.
 *   The same test, per device, says which devices got better, which worse, and which did not change.
 * - A click change that Loki says two people made most of is listed apart, not in the five.
 * - Telemetry that changed (health ratio outside 0.7 to 1.3) leads the mail, by day.
 * - A form step links to its funnel on the UX tab for the same week; the mail ends with a link to
 *   the tab for the week.
 *
 * A table is only compared when BOTH weeks have a full seven rollup days.
 *
 * Nothing is sent when the tables hold no rows for either week.
 */
#[AsCommand(name: 'ux:weekly-report')]
class WeeklyReportCommand extends Command
{
    use OnCronJobsTab;

    const CRON_TAB_NAME = 'UX Weekly Report';

    const CRON_TAB_CATEGORY = 'AI & Analytics';

    protected $signature = 'ux:weekly-report';

    protected $description = 'Mail the five clearest week-on-week UX changes to geeks@';

    /** A step or component needs at least this many people (or events) in BOTH weeks, on the devices compared. */
    private const MIN_EVENTS = 50;

    /** A device is compared only with at least this many in both weeks. */
    private const MIN_DEVICE_EVENTS = 20;

    private const TOP = 5;

    /** At most this many click changes are looked up in Loki, to find five not made by two people. */
    private const MAX_LOOKUPS = 10;

    private const WEEK_DAYS = 7;

    /** A device class whose weekly clicks moved by this factor either way, from at least SOURCE_MIN. */
    private const SOURCE_FACTOR = 1.5;

    private const SOURCE_MIN = 1000;

    /** Two people making at least this share of the clicks are named as the reason. */
    private const FEW_PEOPLE_SHARE = 0.5;

    /**
     * Arrivals that moved by this factor either way, while the people finishing stayed within STEADY
     * (a tenth), are traffic. The band is narrow on purpose: wider, and a real fall in the people
     * finishing would be filed as traffic and never compared.
     */
    private const TRAFFIC_FACTOR = 1.5;

    private const STEADY = 1.1;

    /** At most this many traffic lines are printed; the rest are counted. */
    private const TRAFFIC_LINES = 5;

    /**
     * A change is listed only when its z score is at least this: about one chance in twenty of a
     * difference this big when nothing changed. Below it the week's difference is noise. A device
     * under it is "no real change".
     */
    private const MIN_Z = 2.0;

    /** A side that moved by less than this is "no change". */
    private const NO_CHANGE = 0.05;

    /** Rollup tables the changes come from, and what the mail calls them. */
    private const COMPARED = [
        'ux_flow_daily' => 'getting through forms',
        'ux_component_daily' => 'clicks that did nothing',
        'ux_regret_daily' => 'second thoughts',
    ];

    /** The columns that count people, per table: [base, hits]. */
    private const PEOPLE = [
        'ux_flow_daily' => ['people_entered', 'people_completed'],
        'ux_component_daily' => ['people', 'people_trouble'],
    ];

    /** The same titles as FLOW_TITLES in iznik-nuxt3/modtools/composables/useUxFlows.js. */
    private const FLOW_TITLES = [
        'give' => 'Offering something', 'ask' => 'Asking for something', 'reply' => 'Replying to a post',
        'chat_promise' => 'Promising an item', 'chat_outcome' => 'Marking taken or received',
        'login' => 'Signing in or joining', 'settings' => 'Settings',
    ];

    /** Steps whose name is not a page. A step that is a page takes its name from PAGE_TITLES. */
    private const STEP_TITLES = [
        'login/signup' => 'the join form', 'login/signin' => 'the log in form',
        'login/forgot' => 'the forgotten password form',
        'chat_promise/choose' => 'choosing who to promise an item to',
        'chat_outcome/choose' => 'saying what happened to a post',
        'settings/settings' => 'saving settings',
    ];

    /** Pages, by route name, as a member would say them. Any other page prints as its path. */
    private const PAGE_TITLES = [
        'index' => 'the Home page', 'browse' => 'Browse', 'browse-term' => 'Browse', 'message-id' => 'a post',
        'myposts' => 'My posts', 'chats' => 'the list of chats', 'chats-id' => 'a chat',
        'chitchat' => 'ChitChat', 'chitchat-id' => 'a ChitChat thread', 'settings' => 'Settings', 'help' => 'Help',
        'give' => 'the first page of offering something', 'give-mobile' => 'the first page of offering something',
        'give-mobile-photos' => 'the add photos page when offering something',
        'give-mobile-details' => 'the describe it page when offering something',
        'give-mobile-options' => 'the options page when offering something',
        'give-options' => 'the options page when offering something',
        'give-whereami' => 'the where are you page when offering something',
        'give-mobile-whereami' => 'the where are you page when offering something',
        'give-whoami' => 'the email address page when offering something',
        'ask' => 'the first page of asking for something', 'ask-mobile' => 'the first page of asking for something',
        'find' => 'the first page of asking for something',
        'ask-mobile-photos' => 'the add photos page when asking for something',
        'ask-mobile-details' => 'the describe it page when asking for something',
        'ask-whereami' => 'the where are you page when asking for something',
        'ask-mobile-whereami' => 'the where are you page when asking for something',
        'ask-whoami' => 'the email address page when asking for something',
        'explore' => 'Explore', 'explore-id' => 'a community page in Explore',
        'explore-groupid-msgid' => 'a post opened from Explore', 'explore-join-id' => 'the join a community page',
        'explore-region-region' => 'a region in Explore', 'explore-place-place' => 'a place in Explore',
        'adsoff' => 'the turn off ads page', 'donate' => 'the donate page', 'jobs' => 'the jobs page',
        'job-id' => 'a job advert', 'profile-id' => "a member's profile", 'post' => 'the post page',
        'communityevent-id' => 'a community event', 'communityevents-groupid' => 'the community events page',
        'volunteering-id' => 'a volunteering opportunity', 'volunteerings-groupid' => 'the volunteering page',
        'forgot' => 'the forgotten password page', 'stories-groupid' => 'the stories page',
    ];

    /** Parts of a page, by component name. Any other component prints as its name in words. */
    private const COMPONENT_TITLES = [
        'PhotoUploader' => 'the photo box', 'ChatMessage' => 'chat messages', 'NavbarMobile' => 'the top menu',
        'NavbarDesktop' => 'the top menu', 'MessageSummary' => 'a post in the list', 'ChatReplyPane' => 'the reply box',
        'OurMessage' => 'a post', 'PostCard' => 'a post card',
    ];

    /** Components that are the page itself rather than a part of it. */
    private const WHOLE_PAGE = ['', 'LayoutCommon'];

    /** A device as the subject of a sentence, and after a preposition. */
    private const DEVICES = [
        'desktop' => ['computers', 'on computers'], 'mobile' => ['phone browsers', 'on phone browsers'],
        'tablet' => ['tablets', 'on tablets'], 'app-ios' => ['the iPhone app', 'in the iPhone app'],
        'app-android' => ['the Android app', 'in the Android app'],
    ];

    /** A regret signal as a sentence subject, and what it is a share of. */
    private const REGRET_TITLES = [
        'withdrawn_24h' => ['posts withdrawn within a day', 'posts'],
        'duplicate_10m' => ['the same post made twice within ten minutes', 'posts'],
        'promise_reneged' => ['promises taken back', 'promises'],
        'reply_after_taken' => ['replies to a post already taken', 'replies'],
    ];

    private const HEALTH_TITLES = [
        'event:session_start' => 'visits', 'event:page_view' => 'pages opened', 'event:flow' => 'form steps',
        'event:interaction' => 'clicks', 'event:impressions' => 'things shown on screen',
    ];

    private const NAME = '/^[A-Za-z0-9_-]*$/';

    /** Loki would not count the people: more than its 500-series cap. */
    private const TOO_MANY = 'too many';

    public function handle(LokiService $loki): int
    {
        $today = Carbon::now('UTC')->startOfDay();
        $cur = [$today->copy()->subDays(7)->toDateString(), $today->copy()->subDay()->toDateString()];
        $prev = [$today->copy()->subDays(14)->toDateString(), $today->copy()->subDays(8)->toDateString()];

        $unhealthy = DB::table('ux_telemetry_health_daily')
            ->whereBetween('date', $cur)
            ->where(fn ($q) => $q->where('ratio', '<', 0.7)->orWhere('ratio', '>', 1.3))
            ->orderBy('date')->orderBy('metric')->get()
            // An event metric's alarm is only believed once it has a like-for-like baseline.
            ->filter(fn ($h) => UxRollupService::healthAlarmTrusted($h->metric, (string) $h->date))
            ->values();

        $notCompared = [];
        $inEvents = [];
        $changes = [];
        $sources = [
            'ux_flow_daily' => 'conversionChanges',
            'ux_component_daily' => 'frictionChanges',
            'ux_regret_daily' => 'regretChanges',
        ];
        foreach ($sources as $table => $method) {
            $days = [$this->rollupDays($table, $cur), $this->rollupDays($table, $prev)];
            if ($days[0] < self::WEEK_DAYS || $days[1] < self::WEEK_DAYS) {
                if ($days[0] > 0 || $days[1] > 0) {
                    $notCompared[] = [self::COMPARED[$table], $days[0], $days[1]];
                }

                continue;
            }
            $people = $this->countsPeople($table, [$prev[0], $cur[1]]);
            if (isset(self::PEOPLE[$table]) && ! $people) {
                $inEvents[] = self::COMPARED[$table];
            }
            $changes = array_merge($changes, $this->$method($cur, $prev, $people));
        }

        $anyRows = DB::table('ux_flow_daily')->whereBetween('date', [$prev[0], $cur[1]])->exists()
            || DB::table('ux_component_daily')->whereBetween('date', [$prev[0], $cur[1]])->exists()
            || DB::table('ux_regret_daily')->whereBetween('date', [$prev[0], $cur[1]])->exists()
            || DB::table('ux_telemetry_health_daily')->whereBetween('date', [$prev[0], $cur[1]])->exists();
        if (! $anyRows) {
            $this->info('No UX rollup rows for the last two weeks; nothing to report.');

            return self::SUCCESS;
        }

        // Traffic is told apart before ranking, so a flood of arrivals cannot take a place in the five.
        $traffic = [];
        foreach ($changes as $c) {
            foreach ($c['traffic'] as $t) {
                $traffic[] = [$c, $t];
            }
        }
        // The biggest moves first.
        usort($traffic, fn ($a, $b) => abs(log($b[1]['base'])) <=> abs(log($a[1]['base'])));
        $changes = array_values(array_filter($changes, fn ($c) => $c['compared'] && abs($c['z']) >= self::MIN_Z));
        usort($changes, fn ($a, $b) => [abs($b['z']), abs($b['delta'])] <=> [abs($a['z']), abs($a['delta'])]);

        // A click change that two people made is theirs, not everyone's: it is listed apart and the next
        // change takes its place.
        $top = [];
        $fewPeople = [];
        $lookups = 0;
        $notLookedUp = 0;
        foreach ($changes as $c) {
            if (count($top) >= self::TOP) {
                break;
            }
            if ($c['kind'] === 'friction') {
                if ($lookups >= self::MAX_LOOKUPS) {
                    $notLookedUp++;

                    continue;
                }
                $lookups++;
                $c['detail'] = $this->frictionDetail($loki, $c['page'], $c['component'], $today);
                if ($this->fewPeople($c['detail']) !== null) {
                    $fewPeople[] = $c;

                    continue;
                }
            }
            $top[] = $c;
        }

        $to = config('freegle.ux.report_to') ?: config('freegle.geeks_addr', 'geeks@ilovefreegle.org');
        $body = $this->compose($cur, $prev, $unhealthy, $this->sourceShifts($cur, $prev), $traffic, $top, $notCompared, $inEvents, $fewPeople, $notLookedUp);
        $subject = 'UX weekly report: '.$this->dates($cur);
        Mail::raw($body, function ($message) use ($to, $subject) {
            $message->to($to)->subject($subject);
        });

        $this->info(sprintf('UX report emailed: %d telemetry problem(s), %d change(s).', count($unhealthy), count($top)));

        return self::SUCCESS;
    }

    /** Distinct days in the range that have a row in the rollup table. */
    private function rollupDays(string $table, array $range): int
    {
        return (int) DB::table($table)->whereBetween('date', $range)->distinct()->count('date');
    }

    /** Whether every row of the table in the range has its people counts, so the weeks compare in people. */
    private function countsPeople(string $table, array $range): bool
    {
        if (! isset(self::PEOPLE[$table])) {
            return false;
        }
        [$base] = self::PEOPLE[$table];

        return Schema::hasColumn($table, $base)
            && ! DB::table($table)->whereBetween('date', $range)->whereNull($base)->exists();
    }

    /**
     * Device classes whose clicks moved by half or more between the weeks, from at least SOURCE_MIN.
     *
     * @return array<int, array{device: string, now: int, before: int}>
     */
    private function sourceShifts(array $cur, array $prev): array
    {
        $clicks = function (array $range): array {
            $out = [];
            foreach (DB::table('ux_component_daily')->whereBetween('date', $range)->get(['device_class', 'clicks']) as $r) {
                $device = (string) ($r->device_class ?? '');
                $out[$device] = ($out[$device] ?? 0) + (int) $r->clicks;
            }

            return $out;
        };
        $now = $clicks($cur);
        $before = $clicks($prev);

        $out = [];
        foreach (array_unique(array_merge(array_keys($now), array_keys($before))) as $device) {
            $a = $before[$device] ?? 0;
            $b = $now[$device] ?? 0;
            if ($device === '' || max($a, $b) < self::SOURCE_MIN) {
                continue;
            }
            if ($b >= $a * self::SOURCE_FACTOR || $a >= $b * self::SOURCE_FACTOR) {
                $out[] = ['device' => (string) $device, 'now' => $b, 'before' => $a];
            }
        }
        usort($out, fn ($x, $y) => abs($y['now'] - $y['before']) <=> abs($x['now'] - $x['before']));

        return $out;
    }

    /** The two-proportion z score of $h of $n against $bh of $bn. */
    private function z(float $h, float $n, float $bh, float $bn): float
    {
        $pooled = ($h + $bh) / ($n + $bn);
        $se = sqrt(max(0.0, $pooled * (1 - $pooled) * (1 / $n + 1 / $bn)));

        return $se > 0 ? ($h / $n - $bh / $bn) / $se : 0.0;
    }

    /**
     * One change, compared device by device. $now and $before map a device to [base, hits]: the people
     * who arrived and the people who finished (or clicked, and had trouble). Only devices with
     * MIN_DEVICE_EVENTS in both weeks are compared.
     *
     * With $arrivals (a funnel step, where the base is people arriving at a page), a device whose base
     * moved by TRAFFIC_FACTOR while its hits stayed within STEADY is traffic: more (or fewer) people
     * arrived and the same number finished. It is returned apart and not compared. Clicks get no such
     * rule: a scraper does not click, and the same trouble among more clicks is a change in the rate.
     *
     * rateBefore is last week's rate at this week's mix of devices, so a shift between devices does not
     * read as a change. z is the two-proportion z score of the two rates; each device has its own.
     *
     * @return array{compared: bool, rateBefore: float, rateNow: float, base: float, hits: float, z: float, devices: array, traffic: array, new: array}
     */
    private function compare(array $now, array $before, bool $arrivals = false): array
    {
        $count = 0;
        $countBefore = 0;
        $hits = 0;
        $hitsBefore = 0;
        $expected = 0.0;
        $devices = [];
        $traffic = [];
        $new = [];
        foreach ($now as $device => [$n, $h]) {
            [$bn, $bh] = $before[$device] ?? [0, 0];
            // Arrivals are told apart by address and finishers by member id, so several members behind
            // one address can finish more often than they "arrived". Nobody finishes without arriving.
            $h = min($h, $n);
            $bh = min($bh, $bn);
            if ($bn < self::MIN_DEVICE_EVENTS || $n < self::MIN_DEVICE_EVENTS) {
                if ($bn === 0 && $n >= self::MIN_DEVICE_EVENTS) {
                    $new[] = (string) $device;
                }

                continue;
            }
            $baseMoved = $n >= $bn * self::TRAFFIC_FACTOR || $bn >= $n * self::TRAFFIC_FACTOR;
            $hitsSteady = $bh > 0 && $h <= $bh * self::STEADY && $bh <= $h * self::STEADY;
            if ($arrivals && $baseMoved && $hitsSteady && min($n, $bn) >= self::MIN_EVENTS) {
                $traffic[] = ['device' => (string) $device, 'base' => $n / $bn, 'hits' => $h / $bh];

                continue;
            }
            $count += $n;
            $countBefore += $bn;
            $hits += $h;
            $hitsBefore += $bh;
            $expected += $n * ($bh / $bn);
            $devices[] = ['device' => (string) $device, 'rateNow' => $h / $n, 'rateBefore' => $bh / $bn,
                'z' => $this->z($h, $n, $bh, $bn)];
        }
        $none = ['compared' => false, 'rateBefore' => 0.0, 'rateNow' => 0.0, 'base' => 1.0, 'hits' => null, 'z' => 0.0,
            'devices' => [], 'traffic' => $traffic, 'new' => $new];
        if ($count < self::MIN_EVENTS || $countBefore < self::MIN_EVENTS) {
            return $none;
        }

        $rateNow = $hits / $count;
        $rateBefore = $expected / $count;
        $pooled = ($hits + $rateBefore * $countBefore) / ($count + $countBefore);
        $se = sqrt(max(0.0, $pooled * (1 - $pooled) * (1 / $count + 1 / $countBefore)));

        return [
            'compared' => true, 'rateBefore' => $rateBefore, 'rateNow' => $rateNow,
            'base' => $count / $countBefore, 'hits' => $hitsBefore > 0 ? $hits / $hitsBefore : null,
            'z' => $se > 0 ? ($rateNow - $rateBefore) / $se : 0.0,
            'devices' => $devices, 'traffic' => $traffic, 'new' => $new,
        ];
    }

    /**
     * @param  callable(object): array  $key  row => [key, device, base, hits]
     * @return array<string, array<string, array{0: int, 1: int}>>
     */
    private function byKeyAndDevice(iterable $rows, callable $key): array
    {
        $out = [];
        foreach ($rows as $r) {
            [$k, $device, $n, $h] = $key($r);
            $device = (string) ($device ?? '');
            $out[$k][$device] ??= [0, 0];
            $out[$k][$device][0] += $n;
            $out[$k][$device][1] += $h;
        }

        return $out;
    }

    /** Every key's comparison that has something to say: a change to rank, or traffic to name. */
    private function changes(array $now, array $before, callable $describe, bool $arrivals = false): array
    {
        $out = [];
        foreach ($now as $key => $devices) {
            $c = $this->compare($devices, $before[$key] ?? [], $arrivals);
            if (! $c['compared'] && ! $c['traffic']) {
                continue;
            }
            $out[] = $c + ['key' => $key, 'delta' => $c['rateNow'] - $c['rateBefore']] + $describe((string) $key);
        }

        return $out;
    }

    /**
     * Each kind of change says what it measures ('measure'), what its base is in a sentence ('baseNoun':
     * "4 times as many <base> this week") and whether a higher share is better ('higherIsBetter').
     */
    private function conversionChanges(array $cur, array $prev, bool $people): array
    {
        // In events a step is completed once per visit, so the rate is over visits, not first visits.
        $read = fn (array $range) => $this->byKeyAndDevice(
            DB::table('ux_flow_daily')->whereBetween('date', $range)->get(),
            fn ($r) => $people
                ? [$r->flow.'/'.$r->step, $r->device_class, (int) $r->people_entered, (int) $r->people_completed]
                : [$r->flow.'/'.$r->step, $r->device_class, (int) $r->entered + (int) $r->reentered, (int) $r->completed]
        );

        return $this->changes($read($cur), $read($prev), function (string $key) use ($people) {
            [$flow, $step] = explode('/', $key, 2);

            return [
                'kind' => 'conversion',
                'name' => $this->stepTitle($flow, $step),
                'measure' => $people ? 'People who reached it and got past it' : 'Visits to it that got past it',
                'baseNoun' => $people ? 'people reached it' : 'visits to it',
                'higherIsBetter' => true,
                'link' => ['ux_section' => 'funnels', 'ux_flow' => $flow, 'ux_step' => $step],
            ];
        }, true);
    }

    private function frictionChanges(array $cur, array $prev, bool $people): array
    {
        $read = fn (array $range) => $this->byKeyAndDevice(
            DB::table('ux_component_daily')->whereBetween('date', $range)->get(),
            fn ($r) => $people
                ? [$r->page.' / '.$r->component, $r->device_class, (int) $r->people, (int) $r->people_trouble]
                : [$r->page.' / '.$r->component, $r->device_class, (int) $r->clicks,
                    (int) $r->rage_clicks + (int) $r->dead_clicks + (int) $r->repeated_intent]
        );

        return $this->changes($read($cur), $read($prev), function (string $key) use ($people) {
            [$page, $component] = explode(' / ', $key, 2);
            $where = $this->pageTitle($page);

            return [
                'kind' => 'friction',
                'name' => in_array($component, self::WHOLE_PAGE, true) ? $where : $this->componentTitle($component).' on '.$where,
                'measure' => $people
                    ? 'People clicking there who had a click that did nothing or had to be repeated'
                    : 'Clicks there that did nothing or had to be repeated',
                'baseNoun' => $people ? 'people clicked there' : 'clicks there',
                'higherIsBetter' => false,
                'page' => $page, 'component' => $component,
            ];
        });
    }

    /**
     * Regret rates get the same thin-data guard as the others: a base under 50 swings wildly. The table
     * has no device and counts posts, promises and replies, not people, so a signal is compared whole.
     */
    private function regretChanges(array $cur, array $prev, bool $people): array
    {
        $read = fn (array $range) => $this->byKeyAndDevice(
            DB::table('ux_regret_daily')->whereBetween('date', $range)->get(['signal', 'count', 'base']),
            fn ($r) => [$r->signal, '', (int) $r->base, (int) $r->count]
        );

        return $this->changes($read($cur), $read($prev), function (string $key) {
            [$title, $of] = self::REGRET_TITLES[$key] ?? [$key, 'the base'];

            return [
                'kind' => 'regret', 'name' => $title, 'measure' => 'Share of all '.$of, 'baseNoun' => $of,
                'higherIsBetter' => false,
            ];
        });
    }

    private function pageTitle(string $page): string
    {
        return self::PAGE_TITLES[$page] ?? 'the /'.str_replace('-', '/', $page).' page';
    }

    /** A component as words: PhotoUploader is "the photo box"; one with no plain name is "the volunteer opportunity part". */
    private function componentTitle(string $component): string
    {
        if (isset(self::COMPONENT_TITLES[$component])) {
            return self::COMPONENT_TITLES[$component];
        }

        return 'the '.strtolower(trim((string) preg_replace('/(?<=[a-z0-9])(?=[A-Z])/', ' ', $component))).' part';
    }

    /** A step is named by STEP_TITLES, else as the page it is, else as its flow and key. */
    private function stepTitle(string $flow, string $step): string
    {
        return self::STEP_TITLES[$flow.'/'.$step]
            ?? self::PAGE_TITLES[$step]
            ?? lcfirst(self::FLOW_TITLES[$flow] ?? $flow).', the "'.$step.'" step';
    }

    /** [subject, after a preposition] for a device; one without a plain name is its key. */
    private function device(string $device): array
    {
        return self::DEVICES[$device] ?? [$device, 'on '.$device];
    }

    /**
     * Who made a component's clicks this week, and what the trouble clicks were on, from Loki. Each part
     * is null when Loki did not answer it. People is TOO_MANY when Loki refused to count them because more
     * than 500 sessions clicked (its series cap); then the two-person check cannot be made either.
     *
     * @return array{people: int|string|null, topTwo: ?int, total: ?int, trouble: ?int, elements: ?array}
     */
    private function frictionDetail(LokiService $loki, string $page, string $component, Carbon $end): array
    {
        $none = ['people' => null, 'topTwo' => null, 'total' => null, 'trouble' => null, 'elements' => null];
        if (! preg_match(self::NAME, $page) || ! preg_match(self::NAME, $component)) {
            return $none;
        }
        $sel = '{app="freegle", source="client", event_type="interaction"}';
        $line = $component !== '' ? ' |= "'.$component.'"' : '';
        $clicks = $sel.$line.' | json page_route, component, interaction_type, session_id, interactive, rage, repeat_no_api, tag, label'
            .' | interaction_type="click" | page_route="'.$page.'" | component="'.$component.'"';
        $troubled = $clicks.' | interactive="false" or rage="true" or repeat_no_api="true"';

        // Evaluated once, at midnight at the end of the week. Loki rounds the start of a range query down to
        // a multiple of its step, so a 7-day step would land on a Thursday and read the wrong week.
        $run = function (string $logql) use ($loki, $end) {
            $series = $loki->queryMetricRange($logql, $end, $end, 86400);
            if ($series === null) {
                return $loki->lastMetricStatus === 400 && preg_match('/maximum (number )?of series/i', (string) $loki->lastMetricError)
                    ? self::TOO_MANY : null;
            }
            $out = [];
            foreach ($series as $s) {
                if ($s['points']) {
                    $out[] = [$s['labels'], (float) end($s['points'])];
                }
            }

            return $out;
        };
        $sum = fn ($r) => is_array($r) ? (int) array_sum(array_column($r, 1)) : null;

        $people = $run("count(sum by (session_id) (count_over_time($clicks [7d])))");
        $top = $people === self::TOO_MANY ? null : $run("topk(2, sum by (session_id) (count_over_time($clicks [7d])))");
        $total = $run("sum(count_over_time($clicks [7d]))");
        $trouble = $run("sum(count_over_time($troubled [7d]))");
        $elements = $run("topk(3, sum by (tag, label) (count_over_time($troubled [7d])))");
        if (is_array($elements)) {
            usort($elements, fn ($a, $b) => $b[1] <=> $a[1]);
            $elements = array_map(fn ($e) => [$this->element($e[0]), (int) $e[1]], $elements);
        } else {
            $elements = null;
        }

        return [
            'people' => $people === self::TOO_MANY ? self::TOO_MANY : $sum($people),
            'topTwo' => $sum($top),
            'total' => $sum($total),
            'trouble' => is_array($trouble) ? $sum($trouble) : null,
            'elements' => $elements,
        ];
    }

    /** "Two people made 85% of the clicks" when two people made FEW_PEOPLE_SHARE of them or more, else null. */
    private function fewPeople(array $d): ?string
    {
        if ($d['people'] === self::TOO_MANY || $d['people'] === null || $d['topTwo'] === null || ! $d['total']
            || $d['topTwo'] / $d['total'] < self::FEW_PEOPLE_SHARE) {
            return null;
        }

        return sprintf('%s made %d%% of the clicks', $d['people'] <= 2 ? 'one or two people' : 'two people',
            (int) round(100 * $d['topTwo'] / $d['total']));
    }

    /**
     * An element as a member would point at it: 'the "Add Photos" button', 'the text "What should..."',
     * 'a part of the page with no text'. A label is cut at 40 characters.
     */
    private function element(array $labels): string
    {
        $label = trim((string) ($labels['label'] ?? ''));
        if (mb_strlen($label) > 40) {
            $label = mb_substr($label, 0, 40).'...';
        }
        $tag = strtolower((string) ($labels['tag'] ?? ''));
        if ($label === '') {
            return match ($tag) {
                'button' => 'a button with no text',
                'a' => 'a link with no text',
                'img', 'svg' => 'a picture',
                default => 'a part of the page with no text',
            };
        }

        return match ($tag) {
            'button' => 'the "'.$label.'" button',
            'a' => 'the "'.$label.'" link',
            'img' => 'the picture "'.$label.'"',
            'input', 'textarea', 'select' => 'the "'.$label.'" box',
            default => 'the text "'.$label.'"',
        };
    }

    /** A share as a whole percent; under 1% keeps a decimal so it does not read as none. */
    private function pct(float $v): string
    {
        $p = $v * 100;

        return $p > 0 && $p < 1 ? sprintf('%.1f%%', $p) : sprintf('%d%%', (int) round($p));
    }

    /** "84% last week, 9% this week", with a decimal when whole percents would read the same. */
    private function lastThis(float $before, float $now): string
    {
        [$a, $b] = [$this->pct($before), $this->pct($now)];
        if ($a === $b) {
            [$a, $b] = [sprintf('%.1f%%', $before * 100), sprintf('%.1f%%', $now * 100)];
        }

        return $a.' last week, '.$b.' this week';
    }

    /** A number without trailing zeros: 2, 2.5, 14. */
    private function plain(float $v): string
    {
        return rtrim(rtrim(sprintf('%.1f', $v), '0'), '.');
    }

    /** How much one side moved, as a ratio of this week to last: "4 times as many", "50% more", "55% fewer". */
    private function howMany(float $ratio): string
    {
        if ($ratio >= 2) {
            return $this->plain($ratio).' times as many';
        }

        return sprintf('%d%% %s', (int) round(abs($ratio - 1) * 100), $ratio > 1 ? 'more' : 'fewer');
    }

    /** "4 times the usual number of clicks", "33% more clicks than usual", "60% fewer clicks than usual". */
    private function againstUsual(float $ratio, string $what): string
    {
        if ($ratio <= 0) {
            return 'no '.$what.' at all';
        }
        if ($ratio >= 2) {
            return $this->plain($ratio).' times the usual number of '.$what;
        }

        return sprintf('%d%% %s %s than usual', (int) round(abs($ratio - 1) * 100), $ratio > 1 ? 'more' : 'fewer', $what);
    }

    /** "a", "a and b", "a, b and c". */
    private function listOf(array $items): string
    {
        $items = array_values($items);
        if (count($items) <= 1) {
            return $items[0] ?? '';
        }
        $last = array_pop($items);

        return implode(', ', $items).' and '.$last;
    }

    /** "30 Nov to 6 Dec 2026". */
    private function dates(array $range): string
    {
        [$from, $to] = [Carbon::parse($range[0]), Carbon::parse($range[1])];

        return $from->format($from->year === $to->year ? 'j M' : 'j M Y').' to '.$to->format('j M Y');
    }

    private function link(array $cur, array $params): string
    {
        $query = http_build_query(['tab' => 'ux'] + $params + ['ux_period' => 'custom', 'ux_from' => $cur[0], 'ux_to' => $cur[1]]);

        return rtrim((string) config('freegle.sites.mod', 'https://modtools.org'), '/').'/sysadmin?'.$query;
    }

    private function healthTitle(string $metric): string
    {
        if (isset(self::HEALTH_TITLES[$metric])) {
            return self::HEALTH_TITLES[$metric];
        }
        if (str_starts_with($metric, 'flow_start:')) {
            $flow = substr($metric, strlen('flow_start:'));

            return '"'.(self::FLOW_TITLES[$flow] ?? $flow).'" starts per visit to its first page';
        }

        return $metric;
    }

    private function compose(array $cur, array $prev, $unhealthy, array $shifts, array $traffic, array $changes, array $notCompared = [], array $inEvents = [], array $fewPeople = [], int $notLookedUp = 0): string
    {
        $body = sprintf("Where members had trouble using Freegle in the week %s, compared with the week %s.\n", $this->dates($cur), $this->dates($prev));
        $body .= "Every figure is a share (such as how many clicks did nothing), so a busier or quieter week does not change it.\n\n";

        $before = [];
        if (count($unhealthy)) {
            $byDate = [];
            foreach ($unhealthy as $h) {
                $byDate[(string) $h->date][] = $this->againstUsual((float) $h->ratio, $this->healthTitle((string) $h->metric));
            }
            foreach ($byDate as $date => $what) {
                $before[] = sprintf('On %s the site recorded %s.', Carbon::parse($date)->format('j M'), $this->listOf($what));
            }
            $before[] = 'A jump like that is usually a new release, or a fault in what the site records, not a change in what members did. Treat changes on '
                .(count($byDate) > 1 ? 'those days' : 'that day').' with care.';
        }
        foreach ($shifts as $s) {
            $who = ucfirst($this->device($s['device'])[0]);
            $before[] = $s['before'] < self::SOURCE_MIN / 10
                ? $who.' started sending clicks this week, probably after a release.'
                : ($s['now'] < self::SOURCE_MIN / 10
                    ? $who.' stopped sending clicks this week, probably after a release or a fault.'
                    : sprintf('%s sent %s clicks this week.', $who, $this->howMany($s['now'] / $s['before'])));
        }
        if ($shifts) {
            $before[] = 'Each device is only compared with itself, so this does not affect the changes below.';
        }
        if ($inEvents) {
            $before[] = ucfirst($this->listOf($inEvents)).' '.(count($inEvents) > 1 ? 'are' : 'is')
                .' counted per visit or click this week, not per person, because the week before was saved before people were counted. One person trying again and again can move these figures.';
        }
        if ($before) {
            $body .= "BEFORE YOU READ\n";
            foreach ($before as $line) {
                $body .= '- '.$line."\n";
            }
            $body .= "\n";
        }

        $body .= "THE FIVE CLEAREST CHANGES, clearest first\n";
        if (! $changes) {
            $body .= "Nothing changed by more than chance would explain.\n";
        }
        foreach ($changes as $i => $c) {
            $body .= "\n".$this->changeText($i + 1, $c, $cur);
        }
        if ($notLookedUp) {
            $body .= sprintf("\n%d more click change%s could not be checked for one or two people, so %s not listed.\n",
                $notLookedUp, $notLookedUp === 1 ? '' : 's', $notLookedUp === 1 ? 'it is' : 'they are');
        }

        if ($fewPeople) {
            $body .= "\nLEFT OUT: ONE OR TWO PEOPLE MADE MOST OF THE CLICKS\n";
            foreach ($fewPeople as $c) {
                [$word, , $better, $worse] = $this->verdict($c);
                $where = array_map(fn ($d) => $this->device($d['device'])[1], array_merge($better, $worse));
                $body .= sprintf("- %s%s: %s, but %s.\n", ucfirst($c['name']), $where ? ', '.$this->listOf($where) : '',
                    lcfirst($word), $this->fewPeople($c['detail']));
            }
        }

        if ($traffic) {
            $body .= "\nLEFT OUT: PROBABLY BOTS OR A MAILING, NOT THE PAGE\n";
            foreach (array_slice($traffic, 0, self::TRAFFIC_LINES) as [$c, $t]) {
                $body .= sprintf("- %s%s: %s %s this week, but about the same number got past it.\n", ucfirst($c['name']),
                    $t['device'] !== '' ? ' '.$this->device($t['device'])[1] : '', $this->howMany($t['base']), $c['baseNoun']);
            }
            if (count($traffic) > self::TRAFFIC_LINES) {
                $body .= "- And others where the arrivals moved less.\n";
            }
        }

        if ($notCompared) {
            $body .= "\nNOT COMPARED, because a week has fewer than ".self::WEEK_DAYS." days of figures\n";
            foreach ($notCompared as [$name, $now, $before]) {
                $body .= sprintf("- %s: %d day%s this week, %d the week before.\n", ucfirst($name), $now, $now === 1 ? '' : 's', $before);
            }
        }

        $body .= "\nMore on the UX tab in ModTools SysAdmin: ".$this->link($cur, [])."\n";

        return $body;
    }

    /**
     * Better, Worse or Mixed, and where. A device counts as changed when its own difference is unlikely
     * to be chance; Mixed is some devices better and some worse. When the change is only clear with the
     * devices added together, it is said for all of them.
     *
     * @return array{0: string, 1: string, 2: array, 3: array, 4: array} word, scope, better, worse, unchanged devices
     */
    private function verdict(array $c): array
    {
        $good = fn (float $delta) => $c['higherIsBetter'] ? $delta > 0 : $delta < 0;
        $better = [];
        $worse = [];
        $same = [];
        $named = array_values(array_filter($c['devices'], fn ($d) => $d['device'] !== ''));
        foreach ($named as $d) {
            if (abs($d['z']) < self::MIN_Z) {
                $same[] = $d;
            } elseif ($good($d['rateNow'] - $d['rateBefore'])) {
                $better[] = $d;
            } else {
                $worse[] = $d;
            }
        }
        if ($better && $worse) {
            return ['Mixed', '', $better, $worse, $same];
        }
        // The devices that moved decide the word; only when none did on its own does the total.
        $word = $better ? 'Better' : ($worse ? 'Worse' : ($good($c['rateNow'] - $c['rateBefore']) ? 'Better' : 'Worse'));
        $moved = $better ?: $worse;
        $scope = $moved && $same
            ? ' '.$this->listOf(array_map(fn ($d) => $this->device($d['device'])[1], $moved))
            : '';

        return [$word, $scope, $better, $worse, $same];
    }

    private function changeText(int $n, array $c, array $cur): string
    {
        [$word, $scope, $better, $worse, $same] = $this->verdict($c);
        $out = $word === 'Mixed'
            ? sprintf("%d. Mixed: %s.\n", $n, $c['name'])
            : sprintf("%d. %s%s: %s.\n", $n, $word, $scope, $c['name']);
        $moved = array_merge($better, $worse);

        if ($word === 'Mixed') {
            $out .= '   '.$c['measure'].":\n";
            $out .= sprintf("     All devices together: %s.\n", $this->lastThis($c['rateBefore'], $c['rateNow']));
            foreach ($moved as $d) {
                $out .= sprintf("     %s: %s (%s).\n", ucfirst($this->device($d['device'])[0]),
                    $this->lastThis($d['rateBefore'], $d['rateNow']), in_array($d, $better, true) ? 'better' : 'worse');
            }
        } elseif (count($moved) === 1) {
            $out .= sprintf("   %s, %s: %s.\n", $c['measure'], $this->device($moved[0]['device'])[1],
                $this->lastThis($moved[0]['rateBefore'], $moved[0]['rateNow']));
        } elseif ($moved) {
            $out .= '   '.$c['measure'].":\n";
            foreach ($moved as $d) {
                $out .= sprintf("     %s: %s.\n", ucfirst($this->device($d['device'])[0]), $this->lastThis($d['rateBefore'], $d['rateNow']));
            }
        } else {
            $out .= sprintf("   %s: %s%s.\n", $c['measure'], $this->lastThis($c['rateBefore'], $c['rateNow']),
                count(array_filter($c['devices'], fn ($d) => $d['device'] !== '')) > 1 ? ', all devices together' : '');
        }
        if ($moved && $same) {
            $out .= '   No real change '.$this->listOf(array_map(fn ($d) => $this->device($d['device'])[1], $same)).".\n";
        }
        foreach ($c['new'] as $device) {
            $out .= sprintf("   Not compared %s: nothing came from it the week before.\n", $this->device($device)[1]);
        }
        if (abs($c['base'] - 1) >= self::TRAFFIC_FACTOR - 1 || $c['base'] <= 1 / self::TRAFFIC_FACTOR) {
            $out .= sprintf("   %s %s this week.\n", ucfirst($this->howMany($c['base'])), $c['baseNoun']);
        }
        if ($c['kind'] === 'friction') {
            $out .= $this->elementLine($c['detail']);
        }
        if (isset($c['link'])) {
            $out .= '   See it: '.$this->link($cur, $c['link'])."\n";
        }

        return $out;
    }

    private function elementLine(array $d): string
    {
        if ($d['elements']) {
            $share = fn (int $n) => $d['trouble'] ? sprintf(' (%d%%)', (int) round(100 * $n / $d['trouble'])) : '';

            return '   The problem clicks were mostly on: '.implode('; ', array_map(fn ($e) => $e[0].$share($e[1]), $d['elements'])).".\n";
        }
        if ($d['elements'] === null) {
            return "   Where the problem clicks were is not known: the log store did not answer.\n";
        }

        return '';
    }
}
