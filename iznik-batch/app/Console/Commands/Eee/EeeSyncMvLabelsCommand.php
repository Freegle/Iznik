<?php

namespace App\Console\Commands\Eee;

use Illuminate\Console\Command;
use Illuminate\Http\Client\ConnectionException;
use Illuminate\Http\Client\RequestException;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Http;
use Symfony\Component\Console\Attribute\AsCommand;
use App\Console\Concerns\OnCronJobsTab;

/**
 * Push fresh EEELabel rows from microactions to the eee-browser labels DB.
 *
 * Source: microactions where actiontype = 'EEELabel'
 *   userid -> labeller name 'mv-<userid>'
 *   eee_attachment_id -> messages_attachments.id -> resolve to (messageid, attid)
 *   eee_condition / eee_weight / eee_size -> one eee_field_labels row each
 *
 * Sink: POST to https://freegle-eee-browser.fly.dev/api/review/sync-mv-labels
 * authenticated by EEE_SYNC_SECRET shared secret.
 *
 * Last-synced cursor stored in cache key 'eee:sync-mv-labels:since'; pass
 * --since=<datetime> to override or --full to resend everything.
 *
 * Run via scheduler every 10 minutes; safe to re-run because the endpoint
 * upserts on (messageid, attid, field, labeller).
 */
#[AsCommand(name: 'eee:sync-mv-labels')]
class EeeSyncMvLabelsCommand extends Command
{
    use OnCronJobsTab;

    const CRON_TAB_NAME = 'EEE MV Label Sync';

    const CRON_TAB_CATEGORY = 'AI & Analytics';

    const CRON_TAB_DESCRIPTION = 'Syncs microvolunteering item-type labels for the EEE classifier';

    protected $signature = 'eee:sync-mv-labels
                            {--url=         : Override eee-browser URL (default: https://freegle-eee-browser.fly.dev)}
                            {--since=       : Only push rows newer than this YYYY-MM-DD HH:MM:SS (default: cached cursor)}
                            {--full         : Push ALL EEELabel rows (ignores cursor)}
                            {--dry-run      : Show what would be pushed without sending}
                            {--batch-size=500 : Rows per HTTP POST}';

    protected $description = 'Sync EEELabel micro-volunteering rows to the eee-browser labels DB';

    private const CACHE_KEY = 'eee:sync-mv-labels:since';

    /** How many runs in a row have not reached the browser at all. */
    private const UNREACHABLE_RUNS_KEY = 'eee:sync-mv-labels:unreachable-runs';

    /** Tries per batch. The browser on fly.dev sometimes takes longer than the timeout to answer. */
    private const ATTEMPTS = 3;

    /**
     * Runs in a row that cannot reach the browser before the EEE alarm is raised. Every ten minutes,
     * so half an hour of it: longer than a slow start, short enough that labels are not left behind.
     */
    private const UNREACHABLE_RUNS_BEFORE_ALARM = 3;

    public function handle(): int
    {
        $url    = $this->option('url') ?: env('EEE_SYNC_URL', 'https://freegle-eee-browser.fly.dev');
        $secret = env('EEE_SYNC_SECRET');
        $batchSize = max(1, (int) $this->option('batch-size'));
        $dryRun = (bool) $this->option('dry-run');

        if (!$dryRun && !$secret) {
            // Scheduled every 10 minutes: no secret means the label loop is dark.
            \App\Support\EeeAlarm::raise('sync-secret',
                'eee:sync-mv-labels cannot run: EEE_SYNC_SECRET is not set');
            $this->error('EEE_SYNC_SECRET env var is required (set on iznik-batch and on freegle-eee-browser).');
            return Command::FAILURE;
        }

        $since = $this->option('full')
            ? '1970-01-01 00:00:00'
            : ($this->option('since') ?: Cache::get(self::CACHE_KEY, '1970-01-01 00:00:00'));

        $this->info("Syncing EEELabel rows newer than {$since} -> {$url}");

        // Pull source rows. Join to messages_attachments so we know the msgid.
        $rows = DB::table('microactions as ma')
            ->join('messages_attachments as att', 'att.id', '=', 'ma.eee_attachment_id')
            ->where('ma.actiontype', 'EEELabel')
            ->where('ma.timestamp', '>', $since)
            ->orderBy('ma.timestamp')
            ->select(
                'ma.userid', 'ma.eee_attachment_id', 'ma.timestamp',
                'ma.eee_condition', 'ma.eee_weight', 'ma.eee_size',
                'att.msgid'
            )
            ->get();

        if ($rows->isEmpty()) {
            $this->info('No new EEELabel rows to sync.');
            return Command::SUCCESS;
        }

        $labels = [];
        $newestSeen = $since;
        foreach ($rows as $r) {
            $labeller = 'mv-' . (int) $r->userid;
            $whenIso  = date('Y-m-d\TH:i:s', strtotime($r->timestamp));
            if ($r->timestamp > $newestSeen) $newestSeen = $r->timestamp;

            if (!empty($r->eee_condition)) {
                $labels[] = [
                    'messageid' => (int) $r->msgid,
                    'attid'     => (int) $r->eee_attachment_id,
                    'field'     => 'Condition',
                    'labeller'  => $labeller,
                    'label'     => $r->eee_condition,
                    'labelled_at' => $whenIso,
                ];
            }
            if (!empty($r->eee_weight)) {
                $labels[] = [
                    'messageid' => (int) $r->msgid,
                    'attid'     => (int) $r->eee_attachment_id,
                    'field'     => 'Weight (kg)',
                    'labeller'  => $labeller,
                    'label'     => $r->eee_weight,
                    'labelled_at' => $whenIso,
                ];
            }
            if (!empty($r->eee_size)) {
                $labels[] = [
                    'messageid' => (int) $r->msgid,
                    'attid'     => (int) $r->eee_attachment_id,
                    'field'     => 'Size',
                    'labeller'  => $labeller,
                    'label'     => $r->eee_size,
                    'labelled_at' => $whenIso,
                ];
            }
        }

        $this->info(sprintf('Built %d label rows from %d microactions.', count($labels), $rows->count()));

        if ($dryRun) {
            $this->line('First 5:');
            foreach (array_slice($labels, 0, 5) as $l) {
                $this->line('  ' . json_encode($l));
            }
            return Command::SUCCESS;
        }

        $totalInserted = 0; $totalRejected = 0;
        foreach (array_chunk($labels, $batchSize) as $i => $chunk) {
            try {
                $resp = Http::timeout(30)
                    ->retry(self::ATTEMPTS, 5000, fn ($e) => self::worthRetrying($e), throw: false)
                    ->withHeaders(['X-EEE-Sync-Secret' => $secret])
                    ->post($url . '/api/review/sync-mv-labels', ['labels' => $chunk]);
            } catch (ConnectionException $e) {
                return $this->unreachable($i, $e->getMessage());
            }

            if ($resp->serverError()) {
                return $this->unreachable($i, 'HTTP '.$resp->status());
            }

            if (!$resp->successful()) {
                if (in_array($resp->status(), [401, 403], true)) {
                    \App\Support\EeeAlarm::raise('sync-credential',
                        'eee:sync-mv-labels rejected by eee-browser (HTTP ' . $resp->status() . ') - EEE_SYNC_SECRET mismatch?');
                }
                $this->error(sprintf('Batch %d failed: HTTP %d %s', $i, $resp->status(), $resp->body()));
                return Command::FAILURE;
            }
            $body = $resp->json();
            $totalInserted += $body['inserted'] ?? 0;
            $totalRejected += $body['rejected'] ?? 0;
            $this->line(sprintf('  batch %d: inserted=%d rejected=%d', $i, $body['inserted'] ?? 0, $body['rejected'] ?? 0));
        }

        Cache::forget(self::UNREACHABLE_RUNS_KEY);
        $this->info("Done. Inserted {$totalInserted}, rejected {$totalRejected}.");
        Cache::put(self::CACHE_KEY, $newestSeen, now()->addYear());
        $this->line("Cursor advanced to {$newestSeen}.");
        return Command::SUCCESS;
    }

    /**
     * A timeout or a refused connection, or a server error: what fly.dev gives while the browser's machine
     * is starting or down. A 4xx is the request or the secret, and trying again would not change it.
     */
    private static function worthRetrying(\Throwable $e): bool
    {
        return $e instanceof ConnectionException
            || ($e instanceof RequestException && $e->response->serverError());
    }

    /**
     * Every try at a batch timed out, could not connect or got a server error. The cursor is left where it was, so the next
     * run sends the same labels; the endpoint upserts, so a batch that did arrive is not doubled. The
     * alarm is raised only when this has happened several runs in a row.
     */
    private function unreachable(int $batch, string $why): int
    {
        $runs = (int) Cache::get(self::UNREACHABLE_RUNS_KEY, 0) + 1;
        Cache::put(self::UNREACHABLE_RUNS_KEY, $runs, now()->addDay());

        $this->error(sprintf('Batch %d: eee-browser unreachable after %d tries (run %d in a row): %s',
            $batch, self::ATTEMPTS, $runs, $why));

        if ($runs >= self::UNREACHABLE_RUNS_BEFORE_ALARM) {
            \App\Support\EeeAlarm::raise('sync-unreachable',
                "eee:sync-mv-labels cannot reach eee-browser: {$runs} runs in a row failed - " . $why);
        }

        return Command::FAILURE;
    }
}
