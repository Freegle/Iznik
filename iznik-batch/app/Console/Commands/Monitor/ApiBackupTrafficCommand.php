<?php

namespace App\Console\Commands\Monitor;

use App\Services\LokiService;
use Carbon\Carbon;
use Illuminate\Console\Command;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Log;
use Symfony\Component\Console\Attribute\AsCommand;
use App\Console\Concerns\OnCronJobsTab;

/**
 * Nightly: checks that members' API requests over the last day went to one
 * apiv2 node, and raises a Sentry error for any hour in which another node
 * served a real share of them.
 *
 * The load balancer sends every request to the active node and uses the others
 * only as backups while it is down. If clients that failed over during a restart
 * are kept on a backup once the active node is back, the backup goes on serving
 * them for hours with no error anywhere: everything still works, but the backup
 * is also the database read node and carries load it should not. That is the
 * situation this looks for.
 *
 * Which node is active is not configured here: the node that served the most
 * requests over the window is taken to be it, so the check survives a change of
 * active node without an edit.
 *
 * An hour that a data-node maintenance run covered is not judged. The run stops the
 * active node's API on purpose, so the backup serves everyone for a quarter of an
 * hour or more (16% of 04:00 to 05:00 UTC on 3 December 2026). The run is read from
 * its row in cron_job_status, which freegle-maint writes through cron:record.
 * Clients that stay on the backup after the run show in the hours after it, and
 * those are judged.
 */
#[AsCommand(name: 'monitor:api-backup-traffic')]
class ApiBackupTrafficCommand extends Command
{
    use OnCronJobsTab;

    const CRON_TAB_NAME = 'API Backup Traffic';

    const CRON_TAB_CATEGORY = 'Monitoring';

    protected $signature = 'monitor:api-backup-traffic';

    protected $description = 'Raises a Sentry error if API requests were served by a backup apiv2 node while the active one was up';

    // Requests through the load balancer carry the member's address in "ip". The
    // ones without are the nodes' own health checks, which every node gets alike.
    // The cron_job_status row of the data-node maintenance slot.
    public const MAINTENANCE_JOB = 'freegle-maint db';

    // The run is excused until a little after it ends: the load balancer moves clients
    // back on its next health checks, and requests already started finish on the backup.
    private const MAINTENANCE_SETTLE_SECONDS = 300;

    private const LOGQL ='sum by (hostname) (count_over_time({source="api"} != `"ip":""` [1h]))';

    public function handle(LokiService $loki): int
    {
        $windowHours = (int) config('freegle.api_backup_traffic.window_hours', 24);
        $maxShare = (float) config('freegle.api_backup_traffic.max_hourly_share', 0.10);
        $minRequests = (int) config('freegle.api_backup_traffic.min_hourly_requests', 1000);

        // Each point covers the hour up to its timestamp, so the first point sits
        // an hour after the start of the window.
        $end = Carbon::now()->startOfHour();
        $start = $end->copy()->subHours($windowHours - 1);

        $series = $loki->queryMetricRange(self::LOGQL, $start, $end, 3600);

        if ($series === null) {
            return $this->raise('[ApiBackupTraffic] Could not query Loki for apiv2 request counts, so whether a backup node is serving members is unknown.');
        }

        // hostname => [unix hour => requests]
        $byHost = [];
        foreach ($series as $s) {
            $host = $s['labels']['hostname'] ?? '(unknown)';
            foreach ($s['points'] as $ts => $count) {
                $byHost[$host][$ts] = ($byHost[$host][$ts] ?? 0) + $count;
            }
        }

        $totals = array_map('array_sum', $byHost);
        arsort($totals);
        $active = array_key_first($totals);

        $hours = [];
        foreach ($byHost as $points) {
            foreach ($points as $ts => $count) {
                $hours[$ts] = ($hours[$ts] ?? 0) + $count;
            }
        }
        ksort($hours);

        $maintenance = $this->maintenanceRun();

        // hostname => list of [unix hour, share]
        $breaches = [];
        $judged = 0;
        $excused = 0;
        foreach ($hours as $ts => $hourTotal) {
            if ($hourTotal < $minRequests) {
                continue;
            }

            // The point at $ts covers the hour before it.
            if ($maintenance !== null && $ts > $maintenance[0] && $ts - 3600 < $maintenance[1]) {
                $excused++;

                continue;
            }

            $judged++;
            foreach ($byHost as $host => $points) {
                if ($host === $active) {
                    continue;
                }

                $share = ($points[$ts] ?? 0) / $hourTotal;
                if ($share > $maxShare) {
                    $breaches[$host][] = [$ts, $share];
                }
            }
        }

        if ($judged === 0 && $excused === 0) {
            // No traffic at all is not "all on one node": the log shipping or the
            // query is broken, and passing would hide exactly that.
            return $this->raise(sprintf(
                '[ApiBackupTraffic] No hour in the last %d had %d or more apiv2 requests in Loki, so the check could not run. Is the API logging to Loki?',
                $windowHours, $minRequests
            ));
        }

        if (! empty($breaches)) {
            $lines = [];
            foreach ($breaches as $host => $list) {
                $peak = max(array_column($list, 1));
                $lines[] = sprintf(
                    '%s served over %d%% of member API requests in %d of the last %d hours (peak %d%%, %s to %s UTC); %s is the active node.',
                    $host,
                    (int) round($maxShare * 100),
                    count($list),
                    $windowHours,
                    (int) round($peak * 100),
                    Carbon::createFromTimestamp($list[0][0] - 3600)->format('D H:i'),
                    Carbon::createFromTimestamp(end($list)[0])->format('D H:i'),
                    $active
                );
            }

            return $this->raise('[ApiBackupTraffic] '.implode(' ', $lines)
                .' A backup should only serve while the active node is down; hours of it mean clients stayed on the backup after a failover. Check the load balancer\'s stick rules for the API backend.');
        }

        $this->info(sprintf(
            'API traffic OK: %s served the members\' requests in all %d judged hours of the last %d (no other node over %d%%).',
            $active, $judged, $windowHours, (int) round($maxShare * 100)
        ).($excused > 0 ? sprintf(' %d hour(s) left out: data-node maintenance moved members to the backup on purpose.', $excused) : ''));

        return self::SUCCESS;
    }

    /**
     * The latest data-node maintenance run as [start, end] in unix seconds, the end
     * including the settle time, or null if there is none. A run still going counts
     * until now.
     *
     * @return array{0:int,1:int}|null
     */
    private function maintenanceRun(): ?array
    {
        try {
            $row = DB::table('cron_job_status')
                ->where('command', self::MAINTENANCE_JOB)
                ->first(['last_run_at', 'last_finished_at']);
        } catch (\Throwable $e) {
            Log::warning('[ApiBackupTraffic] could not read the maintenance run: '.$e->getMessage());

            return null;
        }

        if ($row === null || $row->last_run_at === null) {
            return null;
        }

        $now = Carbon::now()->getTimestamp();
        $start = Carbon::parse($row->last_run_at)->getTimestamp();
        $end = $row->last_finished_at !== null ? Carbon::parse($row->last_finished_at)->getTimestamp() : $now;
        if ($end < $start) {
            // Started again and not finished yet.
            $end = $now;
        }

        return [$start, $end + self::MAINTENANCE_SETTLE_SECONDS];
    }

    private function raise(string $message): int
    {
        $this->error($message);
        Log::warning($message);

        if (app()->bound('sentry')) {
            app('sentry')->captureMessage($message, \Sentry\Severity::error());
        }

        return self::FAILURE;
    }
}
