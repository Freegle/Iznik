<?php

namespace App\Console\Commands\TrashNothing;

use App\Console\Concerns\OnCronJobsTab;
use App\Services\LokiService;
use App\Services\TrashNothing\Ingestion\ChatIngestPlan;
use App\Services\TrashNothing\Ingestion\ChatMessageIngestionService;
use App\Services\TrashNothing\Ingestion\TnChatMessage;
use App\Services\TrashNothing\Sync\ChatMessageSyncer;
use App\Services\TrashNothing\Verify\ChatEmailDrops;
use App\Services\TrashNothing\Verify\ChatEmailInventory;
use App\Services\TrashNothing\Verify\ChatParityChecker;
use App\Services\TrashNothing\Verify\ChatParityReport;
use App\Services\TrashNothing\Verify\HeaderChatEmailMatcher;
use App\Services\TrashNothing\Verify\SyntheticChatFeed;
use Carbon\CarbonImmutable;
use Illuminate\Console\Command;
use Illuminate\Support\Facades\DB;
use Symfony\Component\Console\Attribute\AsCommand;

/**
 * Compares what the email path made of TN members' chat mail with what the API path would make
 * of TN's chat-messages feed for the same messages. Read-only. See
 * plans/2026-11-12-tn-api-chat-ingestion.md, 5.3 and 5.6.
 *
 * It reads production chats, so it runs only on batch-prod or on yesterday's copy, and prints
 * ids, outcomes and field names, never what anyone wrote.
 */
#[AsCommand(name: 'tn:chat-parity-check')]
class TNChatParityCheckCommand extends Command
{
    use OnCronJobsTab;

    const CRON_TAB_NAME = 'TN Chat Parity';

    const CRON_TAB_CATEGORY = 'Data';

    /** How far behind real time the default window ends, so both paths and processing have settled. */
    private const LAG_MINUTES = 60;

    private const WINDOW_MINUTES = 60;

    /** The feed is read this much wider than the emails: TN's date and our arrival differ a little. */
    private const FEED_SLOP_MINUTES = 10;

    /** How many of each failure are listed; the counts are always whole. */
    private const LISTED = 50;

    protected $signature = 'tn:chat-parity-check
                            {--date-min= : Start of the window (ISO-8601, UTC). Default: two hours before the end of the email side}
                            {--date-max= : End of the window (ISO-8601, UTC). Default: an hour before the end of the email side}
                            {--email-side=archive : Where the email side comes from: "archive" (batch-prod) or "db" (yesterday: the raw mail kept beside each chat message)}
                            {--feed=tn : Where the API side comes from: "tn" (TN\'s chat-messages feed) or "email" (the record TN should send, built from each email, to test our side before TN serves the feed)}
                            {--apply : Write the API path\'s messages for real first, and compare written rows. Yesterday only: refused unless FREEGLE_TN_PARITY_ALLOW_WRITES is set}
                            {--json : Print the whole report as JSON}';

    protected $description = 'Compare TN chat messages the email path wrote with what the API path would write from TN\'s feed.';

    public function handle(ChatEmailInventory $inventory, ChatEmailDrops $drops, LokiService $loki): int
    {
        $side = (string) $this->option('email-side');
        if (!in_array($side, ['archive', 'db'], true)) {
            $this->error('--email-side must be "archive" or "db".');

            return Command::FAILURE;
        }

        if ($this->option('apply') && !config('freegle.trashnothing.parity_allow_writes')) {
            $this->error('--apply writes chat messages, so it runs only where FREEGLE_TN_PARITY_ALLOW_WRITES is set: a yesterday clone.');

            return Command::FAILURE;
        }

        $feed = (string) $this->option('feed');
        if (!in_array($feed, ['tn', 'email'], true)) {
            $this->error('--feed must be "tn" or "email".');

            return Command::FAILURE;
        }

        [$from, $to] = $this->window($side);
        $withheld = 0;
        $textFromEmail = 0;
        $this->info("TN chat parity, {$side} side, {$from->toIso8601ZuluString()} to {$to->toIso8601ZuluString()}");

        // Each email's own record is built for TN's feed too, for the text TN withholds.
        $synthesize = $feed === 'email';
        $emails = $side === 'db' ? $inventory->fromDatabase($from, $to, true) : $inventory->fromArchive($from, $to, true);
        if ($side === 'archive' && !$emails['stats']['archive_present']) {
            $this->error('The incoming archive is missing, so there is nothing to compare against.');

            return Command::FAILURE;
        }

        if ($synthesize) {
            $records = array_values(array_filter(array_column($emails['entries'], 'record')));
            $this->line('Feed: built from the email, ' . count($records) . ' records. This tests our side only.');
        } else {
            $syncer = new ChatMessageSyncer(
                dryRun: true,
                localTesting: false,
                apiKey: (string) config('freegle.trashnothing.api_key', ''),
                apiBaseUrl: (string) config('freegle.trashnothing.api_base_url', ''),
                loki: $loki,
            );
            $records = $syncer->records(
                $from->subMinutes(self::FEED_SLOP_MINUTES)->toIso8601ZuluString(),
                $to->addMinutes(self::FEED_SLOP_MINUTES)->toIso8601ZuluString(),
            );
            if ($syncer->fetchFailed()) {
                $this->error('TN\'s chat-messages feed could not be read in full, so the comparison would be wrong.');

                return Command::FAILURE;
            }
            // TN withholds members' text from our key. Each such record takes it from its email, so
            // the rest is compared; one with no email in the window keeps the marker, and the API
            // path skips it as tn-redacted.
            $withheld = TnChatMessage::redactedCount($records);
            [$records, $textFromEmail] = SyntheticChatFeed::fillWithheld($records, $emails['entries']);
            if ($withheld > 0) {
                $this->line("TN withheld the subject and text of {$withheld} records; {$textFromEmail} took them from their email, so their text is not TN's.");
            }
        }

        // The database keeps only mail that made a message, so the email path's drops come from its
        // routed Loki entries (plan 5.6). A feed built from the email has a record only for that mail.
        $emailDrops = null;
        $dropsUnread = false;
        if ($side === 'db' && !$synthesize) {
            $emailDrops = $drops->fromLoki($from, $to);
            $dropsUnread = $emailDrops === null;
        }

        if ($this->option('apply')) {
            $this->applyAll($records, $emails['entries']);
        }

        $report = (new ChatParityChecker(new ChatMessageIngestionService(true)))
            ->check($emails['entries'], $records, [$from->toIso8601ZuluString(), $to->toIso8601ZuluString()], $emailDrops);

        $this->print($report, $emails['stats'], count($records), $emailDrops !== null);

        // Nothing compared is not a pass: the window has no TN chat mail in it, most often because
        // it is outside the two days a snapshot keeps.
        if ($report->total('email') === 0) {
            $this->error('No TN chat mail in this window, so nothing was compared.' . $this->keptRange($inventory, $side));

            return Command::FAILURE;
        }

        // The rest is compared all the same, but a run that did not compare the drops is not a pass.
        if ($dropsUnread) {
            $this->error('The email path\'s drops could not be read from Loki in full, or it has no mail for this window, so they were not compared.');
        }
        $failed = $report->failed() || $dropsUnread;

        $loki->logBatchJob('tn:chat-parity-check', $failed ? 'failed' : 'completed', $report->summary() + [
            'email_side' => $side,
            'feed' => $feed,
            'text_withheld' => $withheld,
            'text_from_email' => $textFromEmail,
            'drops_unread' => $dropsUnread,
            'date_min' => $from->toIso8601ZuluString(),
            'date_max' => $to->toIso8601ZuluString(),
        ]);

        return $failed ? Command::FAILURE : Command::SUCCESS;
    }

    /**
     * Write every record as the API path would, each as of the email copy it is paired
     * with, so the comparison is of written rows (plan 5.6). The checker then finds each as already
     * written, and pairs them the same way.
     *
     * @param  list<TnChatMessage>  $records
     */
    private function applyAll(array $records, array $emails): void
    {
        $ingestion = new ChatMessageIngestionService;
        $emailFor = [];
        foreach ((new HeaderChatEmailMatcher)->pair($emails, $records) as $logId => $record) {
            $emailFor[$record->id] = (string) $logId;
        }
        $written = 0;
        $notWritten = [];
        foreach ($records as $record) {
            $logId = $emailFor[$record->id] ?? null;
            $asOf = $logId !== null ? ($emails[$logId]['chat_message']['id'] ?? null) : null;
            $plan = $ingestion->plan($record, $asOf);
            $applied = $ingestion->apply($plan);
            if ($applied->result === ChatIngestPlan::RESULT_WRITTEN) {
                $written++;
            } else {
                // What plan() decided and what apply() made of it, so a record held back on one run
                // and written on the next shows which step stopped it.
                $notWritten[] = ['log_id' => $logId, 'tn_message_id' => $record->id, 'kind' => $record->kind, 'planned' => $plan->result,
                    'result' => $applied->result, 'reason' => $applied->reason(), 'email_chat_message_id' => $asOf];
            }
        }
        $this->line("Applied: {$written} written of " . count($records) . ' records');
        foreach ($notWritten as $item) {
            $this->line('  not written: ' . json_encode($item));
        }
    }

    /** Where the database's chat mail starts and ends, to choose a window that has some. */
    private function keptRange(ChatEmailInventory $inventory, string $side): string
    {
        if ($side !== 'db') {
            return '';
        }
        $range = $inventory->databaseChatMailRange();

        return $range === null
            ? ' The database keeps no chat mail at all.'
            : " The database keeps chat mail from {$range[0]} to {$range[1]} (UTC).";
    }

    /** @return array{CarbonImmutable, CarbonImmutable} */
    private function window(string $side): array
    {
        // On yesterday NOW() is today, not the snapshot: anchor on the last mail the snapshot has.
        $end = $side === 'db'
            ? CarbonImmutable::parse((string) (DB::table('messages')->max('arrival') ?? 'now'), 'UTC')
            : CarbonImmutable::now('UTC');

        $to = $this->option('date-max')
            ? CarbonImmutable::parse((string) $this->option('date-max'), 'UTC')
            : $end->subMinutes(self::LAG_MINUTES);
        $from = $this->option('date-min')
            ? CarbonImmutable::parse((string) $this->option('date-min'), 'UTC')
            : $to->subMinutes(self::WINDOW_MINUTES);

        return [$from, $to];
    }

    private function print(ChatParityReport $report, array $stats, int $records, bool $dropsCompared): void
    {
        if ($this->option('json')) {
            $this->line(json_encode($report->toArray() + ['stats' => $stats, 'records' => $records], JSON_PRETTY_PRINT));

            return;
        }

        $this->line('Email side: ' . json_encode($stats));
        $this->line("Feed records read: {$records}");

        $kinds = array_unique(array_merge(array_keys($report->counts('email')), array_keys($report->counts('extra'))));
        sort($kinds);
        $this->table(['kind', 'emails', 'agree', 'extras'], array_map(fn ($k) => [
            $k, $report->counts('email')[$k] ?? 0, $report->counts('agree')[$k] ?? 0, $report->counts('extra')[$k] ?? 0,
        ], $kinds));

        $sections = [
            'coverage' => ['Layer 1, emails with no feed record', true],
            'outcome' => ['Layer 3, one path wrote and the other did not', true],
            'content' => ['Layer 4, both wrote but differ', true],
            'extras' => ['Layer 2, records that should never be in the feed', true],
            'drops' => ['Layer 3, drops per reason that differ: the email path\'s from Loki, the API path\'s for records with no email', true],
            'drops_agree' => ['Drops per reason that agree', false],
            'drops_explained' => ['Drops only one path makes, not compared', false],
            'explained' => ['Explained: the TN id rule (3.1), a post found by subject (3.2), or a change to the email path\'s row since it was written', false],
            'photo_links' => ['Photos: the email links to a page of them on TN, the record to each one', false],
            'email_extra_text' => ['The email had more text than the record', false],
            'unverifiable' => ['Could not be compared', false],
            'shared_message_id' => ['Mails sharing a Message-ID, so one raw copy is linked to several chat messages', false],
            'recipient_differs' => ['TN\'s to_fd_user_id is not the member the address gives, which wins (3.2)', false],
            'sender_lookup' => ['Senders no account held, so TN was asked: would-create is an account the API path would make', false],
        ];
        if (!$dropsCompared) {
            unset($sections['drops']);
        }
        foreach ($sections as $key => [$title, $isFailure]) {
            $items = $isFailure ? $report->failures($key) : $report->notes($key);
            if ($items === [] && !$isFailure) {
                continue;
            }
            $this->line('');
            $this->line(($isFailure ? ($items === [] ? '[ok]   ' : '[FAIL] ') : '[note] ') . $title . ': ' . count($items));
            foreach (array_slice($items, 0, self::LISTED) as $item) {
                $this->line('  ' . json_encode($item));
            }
        }

        $extras = $report->notes('extras');
        if ($extras !== []) {
            $this->line('');
            $this->line('[note] Records with no email (row 8 replies the email path loses, and others): ' . count($extras));
        }
    }
}
