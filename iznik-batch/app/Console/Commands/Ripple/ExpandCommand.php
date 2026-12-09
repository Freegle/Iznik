<?php

namespace App\Console\Commands\Ripple;

use App\Services\Ripple\ExpandService;
use App\Traits\GracefulShutdown;
use Illuminate\Console\Command;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Log;
use Symfony\Component\Console\Attribute\AsCommand;
use App\Console\Concerns\OnCronJobsTab;

/**
 * ripple:expand — maintains the rippling-out reach (rippling_reach) for every
 * active post. Runs every minute in the batch container (see routes/console.php),
 * computing reach via the routing server. Dark in PR A: nothing reads the reach
 * yet, so this only populates rippling_reach.
 */
#[AsCommand(name: 'ripple:expand')]
class ExpandCommand extends Command
{
    use OnCronJobsTab;

    const CRON_TAB_NAME = 'Rippling Expand';

    const CRON_TAB_CATEGORY = 'Rippling';

    const CRON_TAB_DESCRIPTION = 'Maintains rippling-out reach for active posts (gated by ripple.enabled / within_groups)';

    use GracefulShutdown;

    protected $signature = 'ripple:expand
                            {--dry-run : Compute and report without writing reach}
                            {--limit=50 : Max posts to initialise/advance this run. initialiseNew computes ALL schedules (Phase 1) before writing any (Phase 2), so on a memory-pressured routing host a large batch stalls the whole tick before any reach row lands; 50 keeps each tick small and completing, and the per-minute cron still drains the backlog quickly}
                            {--msgid= : Restrict the whole run to a single message ID (controlled testing)}
                            {--within-poly= : Restrict the run to posts whose origin lies within this WKT polygon (area testing)}';

    protected $description = 'Maintain rippling-out reach (rippling_reach) for active posts';

    public function handle(ExpandService $service): int
    {
        $this->registerShutdownHandlers();

        // INTERIM headroom, not a fix (2026-08-26, first post-drop evening).
        // Bulk runs accumulate memory across hundreds of advances and were
        // dying at the default 1GB roughly every 45 minutes, each death also
        // wedging the run lock below for its full TTL - so expansion limped at
        // ~a quarter of its cadence with 1,200+ posts overdue. The streaming
        // clip subtract removed the biggest single consumer; what remains
        // grows gradually (final straw is always a query-result buffer,
        // Connection.php:411) and is being charted by the mem_mb field
        // ExpandService now logs per advance. Doubling the ceiling keeps
        // rippling alive while that curve identifies the leak; REMOVE once the
        // per-advance memory is flat.
        ini_set('memory_limit', '2048M');

        // Hard single-instance guard. The scheduler's withoutOverlapping() is unreliable for
        // runInBackground() jobs: the overlap mutex is released as soon as the foreground tick
        // forks the background process, so a fresh run launches every minute even while the
        // previous one is still going. On 2026-06-26 that let ~90 ripple:expand runs pile up,
        // each holding messages_groups/logs row locks across slow spatial INSERT...SELECTs and
        // starving the serial background-tasks worker (1205 lock-wait storm + backlog). This
        // DB-backed lock (CACHE_STORE=database -> cache_locks table) is owned by this process
        // and auto-expires, so at most one bulk run executes at a time and a crashed run can't
        // wedge the lock forever. Controlled one-offs (--msgid / --dry-run) are exempt: they do
        // no bulk expansion and an operator must be able to run them alongside the cron.
        // The TTL must exceed the WORST honest run, or the guard defeats
        // itself: a backlogged run is 500 rows x one catchment each, and a
        // late-tick (39-45 minute budget) catchment costs ~4.3s materialised
        // (measured on an idle node, 2026-08-30), so a full run is ~36 minutes
        // plus DB work. At 1800s the lock expired mid-run, the every-minute
        // schedule admitted a fresh run each expiry, and the stack grew to
        // EIGHT concurrent expands - exactly the routing server's 8
        // compute-gate slots - so every catchment hit the 60s client timeout,
        // goodput went to zero and 7,300 rows fell overdue. 3600s covers the
        // worst run; a completed run still releases immediately, and the cost
        // of a crashed run's wedge (next run waits out the remainder, the
        // documented recreate gotcha) rises to at most an hour - far cheaper
        // than the stacking collapse.
        $exemptFromLock = $this->option('msgid') !== null || (bool) $this->option('dry-run');
        $lock = $exemptFromLock ? null : Cache::lock('ripple:expand:run', 3600);
        if ($lock !== null && !$lock->get()) {
            Log::info('ripple:expand skipped: another run already holds the lock');
            $this->info('Another ripple:expand run is in progress; exiting.');

            return Command::SUCCESS;
        }

        try {
            return $this->runExpansion($service);
        } finally {
            $lock?->release();
        }
    }

    /**
     * The actual expansion run, guarded by the single-instance lock in handle().
     */
    private function runExpansion(ExpandService $service): int
    {
        $dryRun = (bool) $this->option('dry-run');

        // Publish the hazard schedule into the shared `config` table so the Go API, which runs
        // on a different server, can quote arrival dates. Cheap upsert; skipped on --dry-run.
        if (!$dryRun) {
            $this->publishHazardHours();
        }

        $limit = max(1, (int) $this->option('limit'));
        $onlyMsgid = $this->option('msgid') !== null ? (int) $this->option('msgid') : null;

        // Resolve the area scope (one post wins over an area if both somehow given).
        $withinPolyWkt = $this->resolveWithinPoly();
        if ($withinPolyWkt === false) {
            return Command::FAILURE;
        }

        if ($dryRun) {
            $this->info('DRY RUN — no reach will be written.');
        }
        if ($onlyMsgid !== null) {
            $this->info("Restricting run to message ID: {$onlyMsgid}");
        } elseif ($withinPolyWkt !== null) {
            $this->info('Restricting run to posts within the given polygon.');
        }

        Log::info('ripple:expand starting', [
            'dry_run' => $dryRun, 'limit' => $limit, 'msgid' => $onlyMsgid,
            'within_poly' => $withinPolyWkt !== null,
        ]);

        $stats = $service->process($dryRun, $limit, $onlyMsgid, $withinPolyWkt);

        $prefix = $dryRun ? '[DRY RUN] ' : '';
        $this->info(sprintf(
            '%sInitialised: %d, Expanded: %d (completed: %d), Removed: %d, Skipped: %d, Errors: %d',
            $prefix,
            $stats['initialized'],
            $stats['expanded'],
            $stats['completed'],
            $stats['removed'],
            $stats['skipped'],
            $stats['errors']
        ));

        if ($stats['errors'] > 0) {
            $this->warn("Errors: {$stats['errors']}");
        }

        Log::info('ripple:expand complete', $stats);

        return $stats['errors'] > 0 ? Command::FAILURE : Command::SUCCESS;
    }


    /**
     * Publish the hazard schedule into the shared `config` table.
     *
     * Tick k of a post's reach becomes live at arrival + hazard_hours[k-1], so this is
     * what lets the API turn "the tick whose drive-time budget would cover you" into a
     * date it can show a member. The schedule is owned by this container, and the API
     * runs elsewhere, so it is published rather than restated as env vars where the two
     * could silently drift and we would quote an arrival that never happens.
     */
    protected function publishHazardHours(): void
    {
        DB::table('config')->upsert(
            [[
                'key' => 'ripple.hazard_hours',
                'value' => json_encode(array_values(array_map(
                    'intval',
                    (array) config('freegle.ripple.hazard_hours', [1, 3, 6, 12, 24, 48, 72, 120, 168])
                ))),
            ]],
            ['key'],
            ['value'],
        );
    }

    /**
     * Resolve the optional area scope into a WKT polygon string for the service.
     *
     * --within-poly takes a raw WKT polygon. Returns null when it is not given,
     * the WKT string when an area is requested, or false on a usage/lookup error (so the
     * caller aborts rather than silently rippling the whole eligible set).
     *
     * @return string|null|false
     */
    private function resolveWithinPoly()
    {
        $poly = $this->option('within-poly');
        if ($poly !== null) {
            $poly = trim($poly);
            if ($poly === '') {
                $this->error('--within-poly was empty.');

                return false;
            }

            return $poly;
        }

        return null;
    }
}
