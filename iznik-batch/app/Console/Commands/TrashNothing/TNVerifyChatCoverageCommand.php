<?php

namespace App\Console\Commands\TrashNothing;

use App\Console\Concerns\OnCronJobsTab;
use App\Models\ChatMessageTn;
use App\Services\LokiService;
use App\Services\TrashNothing\Ingestion\ChatIngestPlan;
use App\Services\TrashNothing\Ingestion\ChatMessageIngestionService;
use App\Services\TrashNothing\Ingestion\DeliberateSkips;
use App\Services\TrashNothing\Ingestion\TnChatMessage;
use App\Services\TrashNothing\Sync\ChatMessageSyncer;
use App\Services\TrashNothing\Verify\ChatEmailInventory;
use App\Services\TrashNothing\Verify\HeaderChatEmailMatcher;
use App\Services\TrashNothing\Verify\TnEmailRoutingGate;
use Carbon\CarbonImmutable;
use Illuminate\Console\Command;
use Illuminate\Support\Facades\Log;
use Symfony\Component\Console\Attribute\AsCommand;

/**
 * After the chat cutover: every TN member's chat email the incoming archive kept, of a kind the
 * cutover moved and that the gate kept from the email path (outcome SkippedTnApi), must have been written from TN's chat-messages feed (a chat_messages_tn row for
 * the record it pairs with) or decided on purpose (a note in DeliberateSkips). The email path no
 * longer routes that mail, so a miss is a message nobody received. Mail that names no feed record
 * stays on email and is only counted: if TN stopped sending the header, all of it would be, and the
 * sync and the email path would both write every message. See
 * plans/2026-11-12-tn-api-chat-ingestion.md 5.4.
 *
 * The feed is read for the window and each email paired with its record by the feed's id in the
 * mail's X-Trash-Nothing-Message-ID header (HeaderChatEmailMatcher, 5.2). An email with no record is
 * a miss TN does not have. With --auto-ingest, a miss whose record TN has is written through the same plan() and
 * apply() as the sync, behind three rails: a cap on how many in one run (above it, none are written
 * and Sentry hears), an age limit, and an alert for one still missing after.
 */
#[AsCommand(name: 'tn:verify-chat-coverage')]
class TNVerifyChatCoverageCommand extends Command
{
    use OnCronJobsTab;

    const CRON_TAB_NAME = 'TN Chat Coverage';

    const CRON_TAB_CATEGORY = 'Data';

    protected $signature = 'tn:verify-chat-coverage
                            {--date-min= : Start of the window (ISO-8601, UTC)}
                            {--date-max= : End of the window (ISO-8601, UTC)}
                            {--auto-ingest : Write a miss TN still has, behind the rails (also freegle.trashnothing.verify_chat_coverage.auto_ingest)}
                            {--force : Run although the chat cutover flag is off, when "covered" proves nothing}';

    protected $description = 'Check that every TN chat email of a moved kind was written from TN\'s chat-messages feed.';

    /** The feed is read this much wider than the emails: TN's date and our arrival differ a little. */
    private const FEED_SLOP_MINUTES = 10;

    public function handle(ChatEmailInventory $inventory, LokiService $loki): int
    {
        if (!config('freegle.trashnothing.ingest_chat_via_api') && !$this->option('force')) {
            $this->warn('The chat cutover flag is off, so the email path still writes these messages. Use --force to run anyway.');

            return Command::SUCCESS;
        }

        $cfg = (array) config('freegle.trashnothing.verify_chat_coverage', []);
        [$from, $to] = $this->window($cfg);
        $this->info("TN chat coverage, {$from->toIso8601ZuluString()} to {$to->toIso8601ZuluString()}");

        $emails = $inventory->fromArchive($from, $to);
        if (!$emails['stats']['archive_present']) {
            $this->error('The incoming archive is missing, so coverage cannot be checked.');

            return Command::FAILURE;
        }

        $kinds = ChatMessageSyncer::cutOverKinds();
        $counts = ['emails' => 0, 'covered' => 0, 'decided' => 0, 'not_moved' => 0, 'no_feed_record' => 0, 'missing' => 0, 'backfilled' => 0, 'routed_by_email' => 0];

        // Not moved: the email path still writes these.
        $moved = array_filter($emails['entries'], fn ($entry) => in_array($entry['kind'], $kinds, true));
        $counts['emails'] = count($emails['entries']);
        $counts['not_moved'] = $counts['emails'] - count($moved);

        // Only mail the gate kept from the email path is the feed's to write. The rest was routed: mail
        // that arrived before the flag was turned on, within the window, and the email path wrote it.
        // Expecting a row for it would read it as missing, and the backfill would deliver it twice.
        $skipped = array_filter($moved, fn ($entry) => $entry['outcome'] === TnEmailRoutingGate::OUTCOME_SKIPPED);
        $counts['routed_by_email'] = count($moved) - count($skipped);
        $moved = $skipped;
        $counts['no_feed_record'] = $emails['stats']['no_feed_record'];
        if ($counts['no_feed_record'] > 0) {
            $this->line("  left to email, naming no feed record: {$counts['no_feed_record']}");
        }

        $syncer = new ChatMessageSyncer(
            dryRun: false,
            localTesting: false,
            apiKey: (string) config('freegle.trashnothing.api_key', ''),
            apiBaseUrl: (string) config('freegle.trashnothing.api_base_url', ''),
            loki: $loki,
            write: true,
        );
        $pairs = [];
        if ($moved !== []) {
            $records = $syncer->records(
                $from->subMinutes(self::FEED_SLOP_MINUTES)->toIso8601ZuluString(),
                $to->addMinutes(self::FEED_SLOP_MINUTES)->toIso8601ZuluString(),
            );
            if ($syncer->fetchFailed()) {
                $this->error('TN\'s chat-messages feed could not be read in full, so coverage cannot be checked.');
                $loki->logBatchJob('tn:verify-chat-coverage', 'failed', ['reason' => 'feed-unreadable']);

                return Command::FAILURE;
            }
            $pairs = (new HeaderChatEmailMatcher)->pair($moved, $records);
        }

        $classified = [];
        foreach ($moved as $logId => $entry) {
            $record = $pairs[$logId] ?? null;
            if ($record === null) {
                $classified[$logId] = ['entry' => $entry, 'status' => 'absent', 'record' => null];
                continue;
            }

            if (ChatMessageTn::where('tnmessageid', $record->id)->exists()) {
                $counts['covered']++;
                continue;
            }

            $reason = DeliberateSkips::reasonFor(ChatMessageSyncer::SKIP_KEY_PREFIX . $record->id);
            if ($reason !== null) {
                $counts['decided']++;
                $this->line('  decided: ' . json_encode(['log_id' => $logId, 'tn_message_id' => $record->id, 'kind' => $entry['kind'], 'reason' => $reason]));
                continue;
            }

            $classified[$logId] = ['entry' => $entry, 'status' => 'found', 'record' => $record];
        }

        if ($this->option('auto-ingest') || (bool) ($cfg['auto_ingest'] ?? false)) {
            $this->backfill($classified, $counts, $cfg, $syncer);
        }

        $counts['missing'] = count($classified);
        foreach ($classified as $logId => $c) {
            $this->line('  missing: ' . json_encode([
                'log_id' => $logId,
                'tn_message_id' => $c['record']?->id,
                'kind' => $c['entry']['kind'],
                'timestamp' => $c['entry']['timestamp'],
                'tn' => $c['status'],
            ]));
        }

        $this->line(json_encode($counts));
        $loki->logBatchJob('tn:verify-chat-coverage', $classified === [] ? 'completed' : 'failed', $counts + [
            'date_min' => $from->toIso8601ZuluString(),
            'date_max' => $to->toIso8601ZuluString(),
        ]);

        if ($classified !== []) {
            $this->error("{$counts['missing']} TN chat messages arrived by email and were never written.");

            return Command::FAILURE;
        }

        return Command::SUCCESS;
    }

    /**
     * Write the misses TN still has, behind the rails: none when there are more than the cap, none
     * older than the age limit, and Sentry hears of one still not written after.
     *
     * @param  array<string, array{entry: array, status: string, record: ?TnChatMessage}>  $classified
     */
    private function backfill(array &$classified, array &$counts, array $cfg, ChatMessageSyncer $syncer): void
    {
        $backfill = array_filter($classified, fn ($c) => $c['status'] === 'found');
        $max = (int) ($cfg['auto_ingest_max'] ?? 20);

        if (count($backfill) > $max) {
            $this->report("TN chat coverage found " . count($backfill) . " messages TN has that were never written, more than the {$max} it will backfill in one run: nothing written, the sync needs looking at");

            return;
        }

        $maxAge = (int) ($cfg['max_age_hours'] ?? 24);
        foreach ($backfill as $logId => $c) {
            $record = $c['record'];
            if ($record->date !== null && strtotime($record->date) < now()->subHours($maxAge)->getTimestamp()) {
                $classified[$logId]['status'] = 'too-old';
                continue;
            }

            $plan = $syncer->ingestOne($record);
            $classified[$logId]['status'] = 'backfill-' . $plan->result;
            if ($plan->result === ChatIngestPlan::RESULT_WRITTEN || $plan->result === ChatIngestPlan::RESULT_DUPLICATE) {
                $counts['backfilled']++;
                unset($classified[$logId]);
            } elseif ($plan->reason() === ChatMessageIngestionService::REASON_REDACTED) {
                // TN withheld the text, so there is nothing to write: still missing, not decided.
                $classified[$logId]['status'] = 'text-withheld';
            } elseif ($plan->reason() === ChatMessageIngestionService::REASON_NO_ADDRESS) {
                // TN does not say who it was to, so nobody got it: still missing, not decided.
                $classified[$logId]['status'] = 'no-address';
            } elseif (ChatMessageSyncer::waitsForSenderLookup($plan)
                || $plan->reason() === ChatMessageIngestionService::REASON_SENDER_LOOKUP_KEY_REJECTED) {
                // TN could not be asked who sent it: still missing, not decided, and the next run asks again.
                $classified[$logId]['status'] = 'sender-lookup-failed';
            } elseif (in_array($plan->result, [ChatIngestPlan::RESULT_SKIPPED, ChatIngestPlan::RESULT_DROPPED], true)) {
                // Decided now, as the sync would have: noted, and listed as decided next run.
                $counts['decided']++;
                $this->line('  decided: ' . json_encode(['log_id' => $logId, 'kind' => $record->kind, 'reason' => $plan->reason()]));
                unset($classified[$logId]);
            } else {
                $this->report("TN chat coverage backfilled {$logId} and it is still not written ({$plan->result})");
            }
        }
    }

    /** @return array{CarbonImmutable, CarbonImmutable} */
    private function window(array $cfg): array
    {
        $to = $this->option('date-max')
            ? CarbonImmutable::parse((string) $this->option('date-max'), 'UTC')
            : CarbonImmutable::now('UTC')->subMinutes((int) ($cfg['lag_minutes'] ?? 60));
        $from = $this->option('date-min')
            ? CarbonImmutable::parse((string) $this->option('date-min'), 'UTC')
            : $to->subMinutes((int) ($cfg['window_minutes'] ?? 60) + (int) ($cfg['overlap_minutes'] ?? 15));

        return [$from, $to];
    }

    private function report(string $message): void
    {
        $this->error($message);
        Log::error($message);
        if (function_exists('\Sentry\captureMessage')) {
            \Sentry\captureMessage($message);
        }
    }
}
