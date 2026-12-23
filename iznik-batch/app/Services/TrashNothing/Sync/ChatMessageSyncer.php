<?php

namespace App\Services\TrashNothing\Sync;

use App\Services\LokiService;
use App\Services\TrashNothing\Ingestion\ChatIngestPlan;
use App\Services\TrashNothing\Ingestion\ChatMessageIngestionService;
use App\Services\TrashNothing\Ingestion\DeliberateSkips;
use App\Services\TrashNothing\Ingestion\TnChatMessage;
use App\Services\TrashNothing\Ingestion\TnUserProvisioner;
use Illuminate\Support\Facades\Cache;
use Illuminate\Http\Client\ConnectionException;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Facades\Log;

/**
 * Reads TrashNothing's chat-messages feed (GET /fd/api/chat-messages, partner key) and hands each
 * record to ChatMessageIngestionService. See plans/2026-11-12-tn-api-chat-ingestion.md, 4.1.
 *
 * Until the cutover it only plans: each record is traced with what would be written, and nothing
 * is. The email path is still the one writing these messages. Once it writes, each record gets one
 * routed Loki entry, as each email does on the email path, and only the kinds the cutover has moved
 * (cutOverKinds()) are written: the rest still arrive by email.
 *
 * A response is never logged whole, and no record's text is ever logged: these are private
 * conversations.
 */
class ChatMessageSyncer
{
    use ReadsTnFeedByDay;

    private const PAGE_SIZE = 100;

    /** A kind the cutover has not moved yet: it still arrives, and is written, by email. */
    public const REASON_NOT_CUT_OVER = 'tn-kind-not-cut-over';

    /** DeliberateSkips keys for chat records, apart from the posts that share the store. */
    public const SKIP_KEY_PREFIX = 'chat:';

    private bool $fetchFailed = false;

    private ChatMessageIngestionService $ingestion;

    /** @var array<string, int> How many records ended each way in the last sync(), by result. */
    private array $results = [];

    public function __construct(
        private readonly bool $dryRun,
        private readonly bool $localTesting,
        private readonly string $apiKey,
        private readonly string $apiBaseUrl,
        private readonly LokiService $loki,
        // Shared with the other TN syncers: TN rate-limits per key, across every feed.
        private readonly ?TrashNothingRateLimiter $rateLimiter = null,
        ?ChatMessageIngestionService $ingestion = null,
        // Write what the feed carries: the cutover (freegle.trashnothing.ingest_chat_via_api).
        private readonly bool $write = false,
    ) {
        // Reading only writes nothing, the sender's account included: planning asks TN about a sender
        // no account holds, and only a service that writes makes the account.
        $this->ingestion = $ingestion ?? new ChatMessageIngestionService(
            dryRun: $dryRun || !$write,
            userProvisioner: new TnUserProvisioner(
                dryRun: $dryRun || !$write,
                localTesting: $localTesting,
                // TN's public API: the partner key in $apiKey is refused there.
                publicApiKey: (string) config('freegle.trashnothing.public_api_key', config('freegle.trashnothing.api_key', '')),
                loki: $loki,
                rateLimiter: $rateLimiter ?? app(TrashNothingRateLimiter::class),
            ),
        );
    }

    /**
     * Whether a plan is one nothing has been decided for because TN could not be asked who sent it.
     * Once this path writes, nobody else will write the message, so the sync stops at it as at a page
     * it could not read, and the stored date is held for the next run to ask again.
     */
    public static function waitsForSenderLookup(ChatIngestPlan $plan): bool
    {
        return $plan->reason() === ChatMessageIngestionService::REASON_SENDER_LOOKUP_FAILED;
    }

    /**
     * Whether the last sync() stopped at a page it could not fetch. The records after it were
     * never seen, so the caller must not move the stored date past them.
     */
    public function fetchFailed(): bool
    {
        return $this->fetchFailed;
    }

    /** @return array<string, int> */
    public function results(): array
    {
        return $this->results;
    }

    /**
     * @return array{int, string|null} [count, maxDate]
     */
    public function sync(string $from, string $to): array
    {
        $this->results = [];
        $count = 0;
        $maxDate = null;

        foreach ($this->records($from, $to) as $record) {
            try {
                $plan = $this->ingestion->plan($record);
                if ($this->write) {
                    $plan = $this->writePlan($plan);
                }
                $this->trace($plan);

                // TN could not say who sent it, so nothing is decided. Stop as for a failed write. The
                // command's hold on the stored date gives up after FEED_HOLD_MAX_MINUTES, so a sender
                // TN never answers for cannot hold the feed for ever.
                if ($this->write && self::waitsForSenderLookup($plan)) {
                    $this->results['held'] = ($this->results['held'] ?? 0) + 1;
                    Log::warning('TN sync: chat message held, TN could not be asked who sent it', [
                        'tn_message_id' => $record->id,
                        'tn_user_id' => $record->tnUserId,
                    ]);
                    $this->fetchFailed = true;
                    break;
                }

                $this->results[$plan->result] = ($this->results[$plan->result] ?? 0) + 1;
            } catch (\Throwable $e) {
                $this->results['error'] = ($this->results['error'] ?? 0) + 1;
                Log::error('TN sync: chat message failed', ['tn_message_id' => $record->id, 'error' => $e->getMessage()]);
                if (function_exists('\Sentry\captureException')) {
                    \Sentry\captureException($e);
                }

                // Once this path writes, nothing else will write the message. Stop as at a page that
                // could not be read, so the stored date stays before it and the next run tries again.
                if ($this->write) {
                    $this->fetchFailed = true;
                    break;
                }
            }

            // Only past a record that is dealt with, so the stored date never passes one that is not.
            $count++;

            if ($record->date !== null && (!$maxDate || strtotime($record->date) > strtotime($maxDate))) {
                $maxDate = $record->date;
            }
        }

        return [$count, $maxDate];
    }

    /**
     * Every record in the window, in (date, id) order. TN serves each page newest first, and the
     * review chain and the chat display go by chat_messages.id, so a window is written oldest first
     * (3.6).
     *
     * @return list<TnChatMessage>
     */
    public function records(string $from, string $to): array
    {
        $records = [];

        foreach ($this->pages($from, $to) as $page => $rows) {
            Log::info('TN-SYNC-TRACE [CHAT-PAGE] page=' . $page . ' count=' . count($rows));

            foreach ($rows as $row) {
                try {
                    $records[] = TnChatMessage::fromArray(is_array($row) ? $row : []);
                } catch (\InvalidArgumentException $e) {
                    $this->results['invalid'] = ($this->results['invalid'] ?? 0) + 1;
                    Log::warning('TN sync: chat message record without an id skipped');
                }
            }
        }

        usort($records, fn (TnChatMessage $a, TnChatMessage $b) => strcmp($a->sortKey(), $b->sortKey()));

        return $records;
    }

    /**
     * Plan one record and, when this syncer writes, write it as sync() would: the coverage check's
     * backfill, so a late message gets the same checks, note and routed entry as any other.
     */
    public function ingestOne(TnChatMessage $record): ChatIngestPlan
    {
        $plan = $this->ingestion->plan($record);

        return $this->write ? $this->writePlan($plan) : $plan;
    }

    /**
     * The kinds of TN chat message the cutover has moved, from freegle.trashnothing.ingest_chat_kinds.
     * The gate reads the same list, so a kind is never both skipped by email and left unwritten.
     *
     * @return list<string>
     */
    public static function cutOverKinds(): array
    {
        $kinds = array_map('trim', explode(',', (string) config('freegle.trashnothing.ingest_chat_kinds', '')));

        return array_values(array_intersect(TnChatMessage::KINDS, $kinds));
    }

    private function writePlan(ChatIngestPlan $plan): ChatIngestPlan
    {
        $record = $plan->record;

        // Nothing decided: sync() stops here and the next run asks TN again, and the coverage check
        // leaves it missing. Its routed entry is written once it is decided.
        if (self::waitsForSenderLookup($plan)) {
            return $plan;
        }

        // A rejected key says nothing about the sender and fails every lookup until it is fixed, so
        // it is not held (as on the posts path) and not noted as decided: the coverage check lists
        // the message as missing, and its backfill asks again. The provisioner tells Sentry of the key.
        if ($plan->reason() === ChatMessageIngestionService::REASON_SENDER_LOOKUP_KEY_REJECTED) {
            $this->logRouted($plan);

            return $plan;
        }

        if ($plan->writes() && !in_array($record->kind, self::cutOverKinds(), true)) {
            // The email path still routes this kind, so writing it here too would write it twice.
            $plan = $plan->withResult(ChatIngestPlan::RESULT_SKIPPED, self::REASON_NOT_CUT_OVER);
        } elseif ($plan->writes() && $this->ingestion->writtenByEmail($plan)) {
            // Mail routed before the flag was turned on, for a record this window reads again.
            $plan = $plan->withResult(ChatIngestPlan::RESULT_DUPLICATE, ChatMessageIngestionService::REASON_WRITTEN_BY_EMAIL);
        } else {
            $plan = $this->ingestion->apply($plan);
        }

        if ($plan->result === ChatIngestPlan::RESULT_DUPLICATE) {
            return $plan;
        }

        // A record TN withheld the text of is nothing decided: noted, it would read as decided for good.
        // Of a kind the email path still writes, it loses nothing. Of a moved kind, nobody gets it, so it
        // is reported, and tn:verify-chat-coverage lists its email as missing. The records after it are
        // still written: holding the sync for it would hold them too, and TN sends it the same each time.
        if ($plan->reason() === ChatMessageIngestionService::REASON_REDACTED) {
            if (in_array($record->kind, self::cutOverKinds(), true)) {
                $this->results['redacted'] = ($this->results['redacted'] ?? 0) + 1;
                $this->reportRedacted($record);
                $this->logRouted($plan);
            }

            return $plan;
        }

        // Nor is one with no address, which is a message nobody gets: it is reported instead. With no
        // note, a window read again logs it again, which is acceptable for something this rare.
        if ($plan->reason() === ChatMessageIngestionService::REASON_NO_ADDRESS) {
            $this->reportOncePerDay($plan);
            $this->logRouted($plan);

            return $plan;
        }

        // A record not written is noted with why, for tn:verify-chat-coverage, and the note keeps a
        // window read again from logging it twice: a written one is kept from that by its row.
        if (!$plan->writes()) {
            $key = self::SKIP_KEY_PREFIX . $record->id;
            if (DeliberateSkips::reasonFor($key) !== null) {
                return $plan;
            }
            DeliberateSkips::record($key, (string) $plan->reason());

            // Decision 1 of the plan: a sender the TN id cannot place is skipped and reported, so a
            // person can split the shared account or stamp the member's own. Nobody can do anything for
            // a sender who has left TN, and reporting one would use up the day's report.
            if ($plan->reason() === ChatMessageIngestionService::REASON_SENDER_NOT_IN_CHAT
                || ($plan->reason() === ChatMessageIngestionService::REASON_SENDER_UNKNOWN && !$record->senderLeftTn())) {
                $this->reportOncePerDay($plan);
            }
        }

        $this->logRouted($plan);

        return $plan;
    }

    /** One routed entry per record, as the email path writes one per email. */
    private function logRouted(ChatIngestPlan $plan): void
    {
        $record = $plan->record;
        $context = $plan->context + [
            'tn_message_id' => $record->id,
            'tn_user_id' => $record->tnUserId ?: null,
            'kind' => $record->kind,
        ];
        if ($plan->chatMessageId !== null) {
            $context['chat_message_id'] = $plan->chatMessageId;
        }
        if ($this->dryRun) {
            $context['dry_run'] = true;
        }

        $this->loki->logIngestedChatMessage(
            // The address the email for this message went to, as the email path logs its envelope-to.
            envelopeTo: (string) ($record->toEmail ?? ''),
            subject: (string) ($record->subject ?? ''),
            messageId: $record->id,
            routingOutcome: $plan->outcome->value,
            context: $context,
        );
    }

    /**
     * Sentry hears once a day, per reason, of a sender the TN id cannot place (decision 1), and of a
     * record with no address. A sender not in the chat TN names is most likely on an account two
     * members share, which a person can split with tn:split-shared-account, or a member whose only
     * account is an old one the email path made from their address, which nothing stamped with the TN
     * id: they now have a new account of their own, which is in none of the old one's chats. One no
     * account holds and none could be made for is a member TN does not know, or a record with no TN
     * id. TN leaves the address out when the member written to has had their account merged.
     */
    private function reportOncePerDay(ChatIngestPlan $plan): void
    {
        $reason = (string) $plan->reason();
        if (!Cache::add('tn-chat:reported:' . $reason . ':' . now()->format('Y-m-d'), true, now()->addDay())) {
            return;
        }

        $message = "TN chat message skipped ({$reason}): " . match ($reason) {
            ChatMessageIngestionService::REASON_SENDER_UNKNOWN => $plan->record->tnUserId === 0
                ? 'TN gave no TN user id for the sender, so nobody can be named as sending it: ask TN who sent it'
                : 'no account holds TN user ' . $plan->record->tnUserId . ' and none could be made for them ('
                    . ($plan->context['tn_lookup'] ?? '?') . '): ask TN who the member is',
            ChatMessageIngestionService::REASON_NO_ADDRESS => 'TN gave no address for message ' . $plan->record->id
                . ', so nobody got it: ask TN who it was to',
            default => 'user ' . ($plan->context['user_id'] ?? '?') . ' is not in chat ' . ($plan->context['chat_id'] ?? '?')
                . ', look for a shared account to split',
        };
        Log::warning($message, ['tn_message_id' => $plan->record->id]);
        if (function_exists('\Sentry\captureMessage')) {
            \Sentry\captureMessage($message);
        }
    }

    /** Logged every time, and Sentry hears once an hour: a message nobody gets until TN sends the text. */
    private function reportRedacted(TnChatMessage $record): void
    {
        $message = 'TN chat message skipped: TN withheld its text, so it cannot be written and nobody gets it';
        Log::error($message, ['tn_message_id' => $record->id]);
        if (Cache::add('tn-chat:reported:redacted:' . now()->format('Y-m-d-H'), true, now()->addHour())
            && function_exists('\Sentry\captureMessage')) {
            \Sentry\captureMessage($message);
        }
    }

    private function trace(ChatIngestPlan $plan): void
    {
        $r = $plan->record;
        $line = 'TN-SYNC-TRACE [CHAT-PLAN] tn_message_id=' . $r->id . ' kind=' . $r->address->describe() . ' result=' . $plan->result
            . ' outcome=' . $plan->outcome->value;

        if ($plan->writes()) {
            $line .= ' chat_id=' . ($plan->chatId ?? 'new') . ' chat_type=' . $plan->chatType
                . ' user_id=' . ($plan->senderId ?? 'new') . ' type=' . $plan->messageType
                . ' refmsgid=' . ($plan->refmsgid ?? 'null')
                . ' review=' . ($plan->reviewRequired ? ($plan->reportReason ?? '1') : '0')
                . ' text_hash=' . ChatIngestPlan::textHash($plan->text);
        } else {
            $line .= ' reason=' . $plan->reason();
        }

        // What TN said about a sender no account held: read-only runs count the accounts the cutover
        // would make from these.
        if (isset($plan->context['tn_lookup'])) {
            $line .= ' tn_lookup=' . $plan->context['tn_lookup'];
        }

        Log::info($line);
    }

    /**
     * @return array|null  Records, or null when the page could not be read.
     */
    private function fetchPage(int $page, string $from, string $to): ?array
    {
        if ($this->localTesting) {
            $file = base_path("tests/fixtures/tn_sync/chat_messages_page_{$page}.json");
            if (!file_exists($file)) {
                return [];
            }
            $payload = json_decode(file_get_contents($file), true);

            return is_array($payload) ? ($payload['messages'] ?? []) : [];
        }

        $limiter = $this->rateLimiter ?? app(TrashNothingRateLimiter::class);
        if (!$limiter->await()) {
            Log::warning('TN sync: chat-messages not read on page ' . $page . ': TN asked us to back off');

            return null;
        }

        // A dropped connection is a page not read. Guzzle quotes the URL, key and all, in the message.
        try {
            $response = Http::get("{$this->apiBaseUrl}/chat-messages", [
                'key' => $this->apiKey,
                'page' => $page,
                'per_page' => self::PAGE_SIZE,
                'date_min' => $from,
                'date_max' => $to,
            ]);
        } catch (ConnectionException $e) {
            Log::error('TN sync: chat-messages API unreachable on page ' . $page, ['error' => TrashNothingRateLimiter::redactApiKey($e->getMessage())]);

            return null;
        }

        $limiter->noteStatus($response->status(), $response->header('Retry-After'));

        if (!$response->successful()) {
            // Status only: the body of a chat feed could quote a member, and the URL holds the key.
            Log::error('TN sync: chat-messages API failed on page ' . $page, [
                'status' => $response->status(),
                'date_min' => $from,
                'date_max' => $to,
            ]);

            return null;
        }

        // TN wraps a page in {"messages": [...]}, at most 100 to a page, and ends with an empty one.
        $rows = $response->json('messages');

        return is_array($rows) ? $rows : null;
    }
}
