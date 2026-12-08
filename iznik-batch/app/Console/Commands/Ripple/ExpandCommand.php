<?php

namespace App\Console\Commands\Ripple;

use App\Database\Expressions\Comparison;
use App\Database\Expressions\StAsText;
use App\Database\Expressions\StUnion;
use App\Database\Expressions\Subquery;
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
                            {--within-poly= : Restrict the run to posts whose origin lies within this WKT polygon (area testing)}
                            {--within-group= : Restrict the run to posts within these group IDs\' area - comma-separated, resolved to the union of their polygons (group experiment / area testing)}';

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

        // Mirror the current trial group set (RIPPLE_WITHIN_GROUPS) into the shared
        // `config` table (key 'ripple.within_groups') so the Go API - which runs on a
        // different server and can't read this batch env var - can scope the rippling
        // dashboard to just the trial groups. Alongside it, publish the hazard schedule for
        // the same reason. Cheap upserts; skipped on --dry-run.
        if (!$dryRun) {
            $this->publishTrialGroups();
            $this->publishHazardHours();
        }

        $limit = max(1, (int) $this->option('limit'));
        $onlyMsgid = $this->option('msgid') !== null ? (int) $this->option('msgid') : null;

        // Resolve the area scope (one post wins over an area if both somehow given). --within-group
        // is a convenience that resolves to the group's stored polygon (groups.polyindex).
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
     * Publish the current rippling trial group set into the shared `config` table.
     *
     * The trial groups live in RIPPLE_WITHIN_GROUPS (config freegle.ripple.within_groups),
     * which only the batch container sees. The Go API runs on a separate server, so it reads
     * the value from the `config` table (key 'ripple.within_groups') to scope the rippling
     * dashboard to the trial groups. We upsert a comma-separated id list on each run.
     */
    protected function publishTrialGroups(): void
    {
        $withinGroups = array_map('strval', (array) config('freegle.ripple.within_groups', []));

        DB::table('config')->upsert(
            [['key' => 'ripple.within_groups', 'value' => implode(',', $withinGroups)]],
            ['key'],
            ['value'],
        );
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
     * --within-poly takes a raw WKT polygon. --within-group is a convenience that loads the
     * group's stored area polygon (groups.polyindex). Returns null when neither is given,
     * the WKT string when an area is requested, or false on a usage/lookup error (so the
     * caller aborts rather than silently rippling the whole eligible set).
     *
     * @return string|null|false
     */
    private function resolveWithinPoly()
    {
        $poly = $this->option('within-poly');
        $groupId = $this->option('within-group');

        if ($poly !== null && $groupId !== null) {
            $this->error('Use only one of --within-poly or --within-group, not both.');

            return false;
        }

        if ($poly !== null) {
            $poly = trim($poly);
            if ($poly === '') {
                $this->error('--within-poly was empty.');

                return false;
            }

            return $poly;
        }

        if ($groupId !== null) {
            // A comma-separated list of group ids (the experiment scope). Resolve to the UNION of
            // their stored area polygons (the same polyindex the cross-post step tests) so one run
            // ripples every experiment group's posts. The scheduled cron passes the env-backed list
            // (freegle.ripple.within_groups); it can also be given by hand for area testing.
            $groupIds = array_values(array_filter(
                array_map('intval', explode(',', (string) $groupId)),
                fn ($id) => $id > 0
            ));
            if (empty($groupIds)) {
                $this->error('--within-group had no usable group ids.');

                return false;
            }
            $idList = implode(',', $groupIds);

            // Keep only ids that actually have a polygon. MySQL ST_Union is BINARY (not an
            // aggregate), so chain ST_Union over per-id subqueries - this avoids round-tripping
            // each (large) polygon out to WKT and back through a giant query string.
            $validIds = DB::table('groups')->whereIn('id', $groupIds)->whereNotNull('polyindex')
                ->pluck('id')->map(fn ($v) => (int) $v)->all();
            if (empty($validIds)) {
                $this->error("None of the --within-group ids [{$idList}] have a usable polyindex polygon.");

                return false;
            }
            $count = count($validIds);
            // ST_Union is chained right-nested (one per --within-group id) since MySQL's
            // ST_Union is strictly binary, not an aggregate - see StUnion's docblock. Each
            // leaf is a Subquery wrapping `SELECT polyindex FROM groups WHERE id = <id>` so
            // MySQL performs every union step itself; only the final combined polygon's
            // WKT crosses to PHP, avoiding an N-way round-trip of (possibly large)
            // intermediate polygons through PHP. Subquery requires a bindings-free builder
            // (see its docblock), so the predicate is built with Comparison rather than the
            // normal bound where('id', $id) - safe here since $id is always our own
            // already-cast int, never external input.
            $groupPoly = fn (int $id) => new Subquery(
                DB::table('groups')->select('polyindex')->where(new Comparison('id', '=', $id))
            );
            $expr = $groupPoly(array_pop($validIds));
            foreach (array_reverse($validIds) as $id) {
                $expr = new StUnion($groupPoly($id), $expr);
            }
            $wkt = DB::query()->value(new StAsText($expr));
            if (!$wkt) {
                $this->error("ST_Union of --within-group polygons [{$idList}] returned NULL.");

                return false;
            }
            $this->info("Resolved --within-group=[{$idList}] to the union of {$count} area polygon(s).");

            return $wkt;
        }

        return null;
    }
}
