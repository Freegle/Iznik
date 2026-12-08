<?php

namespace App\Console\Commands\AI;

use App\Database\Sql;
use Illuminate\Console\Command;
use Illuminate\Database\Schema\Blueprint;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Schema;
use Symfony\Component\Console\Attribute\AsCommand;
use App\Console\Concerns\OnCronJobsTab;

/**
 * Keep ai_images.usage_count in step with how many posts actually use each AI image.
 *
 * This used to do a full recompute every hour: a JSON_EXTRACT scan of all 31.6M rows of
 * messages_attachments into a temp table, then a single-row UPDATE for each of the 50.6k
 * ai_images rows. That is 24 full scans and ~1.2M UPDATE statements a day - built on the
 * cluster's write node, and replicated to every other node - to move a counter whose
 * measured net change is about 8 rows an hour.
 *
 * So the full scan now runs once a night, and the hourly run only looks at attachments
 * added since the last one. That works because the "this is an AI image" flag is written
 * when the attachment row is inserted (MessageIllustrationsService inserts externalmods
 * as {"ai": true}; nothing sets it later), so a new use can never hide behind an id the
 * cursor has already passed.
 *
 * Counts can only go DOWN behind the cursor's back - a message is purged, or an image is
 * rotated (which rewrites externalmods and drops the ai flag). Those are corrected by the
 * nightly full run, so a decrement can lag by up to a day. usage_count is a review aid in
 * the AI image tool, not a number anything acts on, and the same figure was already up to
 * an hour stale.
 */
#[AsCommand(name: 'ai:usage-counts:update')]
class UpdateAIImageUsageCountsCommand extends Command
{
    use OnCronJobsTab;

    const CRON_TAB_NAME = 'AI Usage Counts';

    const CRON_TAB_CATEGORY = 'AI & Analytics';

    const CRON_TAB_DESCRIPTION = 'Updates usage counts for AI-generated images across posts';

    protected $signature = 'ai:usage-counts:update
                            {--full : Recompute every count from a full scan instead of applying the incremental delta}';

    protected $description = 'Update usage_count on ai_images from messages_attachments';

    // Where the incremental run remembers how far it has read. One row in the existing
    // config table, so there is no schema step.
    private const CURSOR_KEY = 'ai.usage_counts_cursor';

    // Both modes take this same lock, so the nightly full run and an hourly incremental
    // one can never be in flight together. Laravel's own withoutOverlapping() cannot do
    // this: it keys the mutex on the command string, and "ai:usage-counts:update" and
    // "ai:usage-counts:update --full" are different strings, so each only ever excludes
    // another copy of itself. Without a shared lock the nightly run - which takes long
    // enough that the next hourly tick fires while it is still going - finishes last and
    // stores the cursor it read at the start, moving it backwards. The incremental pass
    // adds to the counts rather than setting them, so everything between the two cursor
    // positions gets counted twice, and it stays wrong until the following night.
    private const RUN_LOCK_KEY = 'ai:usage-counts:run';

    public function handle(): int
    {
        $lock = Cache::lock(self::RUN_LOCK_KEY, 3600);

        if (!$lock->get()) {
            $this->info('Another ai:usage-counts:update run is in progress; exiting.');

            return Command::SUCCESS;
        }

        try {
            return $this->updateCounts();
        } finally {
            $lock->release();
        }
    }

    private function updateCounts(): int
    {
        // The highest attachment id that exists right now. Both paths work strictly up to
        // this id and then store it, so a row inserted while we run is left for the next
        // run rather than being counted twice or missed.
        $upTo = (int) DB::table('messages_attachments')->max('id');

        $cursor = $this->readCursor();

        if ($this->option('full') || $cursor === null) {
            if ($cursor === null && !$this->option('full')) {
                $this->info('No cursor stored yet - doing a full recompute to establish one.');
            }

            $this->fullRecompute($upTo);
        } else {
            $this->applyDelta($cursor, $upTo);
        }

        $this->writeCursor($upTo);

        return Command::SUCCESS;
    }

    /**
     * The original hourly job, now the nightly one: rebuild every count from scratch. This
     * is also what corrects any drift the incremental path cannot see (purged messages,
     * rotated images).
     */
    private function fullRecompute(int $upTo): void
    {
        // Step 1: Precompute all AI attachment counts into a temp table (one scan).
        // keep-raw: CREATE TEMPORARY TABLE ... AS SELECT is DDL the query builder does
        // not render. Unchanged from the version that has run hourly for months, bar the
        // id ceiling that pairs the scan with the stored cursor.
        //
        // keep-raw: DROP TEMPORARY TABLE has no Schema-builder equivalent —
        // Schema::dropIfExists() always compiles plain "drop table if exists"
        // (see MySqlGrammar::compileDropIfExists), which would drop a
        // permanent table of this name instead of just the session-local
        // temp table if one ever existed.
        DB::statement(Sql::dropTemporaryTable('tmp_ai_usage_counts'));

        // Schema DDL is fully expressible via the schema builder (temporary table,
        // explicit VARCHAR/CHARACTER SET/COLLATE, PRIMARY KEY) — verified by diffing
        // SHOW CREATE TABLE against the original raw CREATE TABLE ... AS SELECT.
        Schema::create('tmp_ai_usage_counts', function (Blueprint $table) {
            $table->temporary();
            $column = $table->string('externaluid', 255);
            // MySQL's column character set and collation; PostgreSQL has neither and compares by its database collation.
            if (DB::connection()->getDriverName() === 'mysql') {
                $column->charset('utf8mb4')->collation('utf8mb4_unicode_ci');
            }
            $column->primary();
            $table->integer('cnt');
        });

        // Population (was the "AS SELECT ..." half of the original single statement).
        DB::table('tmp_ai_usage_counts')->insertUsing(
            ['externaluid', 'cnt'],
            DB::table('messages_attachments')
                ->select('externaluid')
                // keep-raw: aliased COUNT(*) aggregate in a multi-row SELECT list under
                // GROUP BY; no builder method projects a named aggregate column.
                ->selectRaw('COUNT(*) as cnt')
                ->where('id', '<=', $upTo)
                ->where('externalmods->ai', true)
                ->whereNotNull('externaluid')
                ->where('externaluid', '!=', '')
                ->groupBy('externaluid')
        );

        // Step 2: Update one row at a time via JOIN, skipping rows where
        // the count hasn't changed. Single-row updates lock for microseconds
        // and don't interfere with concurrent operations.
        $totalUpdated = 0;
        $totalSkipped = 0;

        try {
            // lazyById() uses cursor-based pagination (WHERE id > lastId) rather
            // than LIMIT/OFFSET, so concurrent INSERT/DELETE on ai_images cannot
            // cause rows to be skipped or seen twice during iteration.
            $rows = DB::table('ai_images')
                ->whereNotNull('externaluid')
                ->where('externaluid', '!=', '')
                ->select('id')
                ->lazyById(500);

            foreach ($rows as $row) {
                if (DB::connection()->getDriverName() === 'pgsql') {
                    // PostgreSQL has no UPDATE with a join, and Laravel's stand-in for one leaves the joined
                    // table out of reach of the SET clause. The count is read by a subquery instead. A row
                    // with no count gets 0, as the left join gives it on MySQL.
                    // keep-raw: PostgreSQL only; a correlated subquery inside COALESCE has no builder form.
                    $count = DB::raw('COALESCE((SELECT t.cnt FROM tmp_ai_usage_counts t WHERE t.externaluid = ai_images.externaluid), 0)');
                    $affected = DB::table('ai_images')
                        ->where('id', $row->id)
                        ->where('usage_count', '!=', $count)
                        ->update(['usage_count' => $count]);
                    $affected > 0 ? $totalUpdated++ : $totalSkipped++;

                    continue;
                }

                // The JOIN and WHERE ai.id predicate are expressed via the query builder.
                $affected = DB::table('ai_images as ai')
                    ->leftJoin('tmp_ai_usage_counts as t', 't.externaluid', '=', 'ai.externaluid')
                    ->where('ai.id', $row->id)
                    // keep-raw: COALESCE(t.cnt, 0) is a function over a column value; no builder method expresses COALESCE.
                    ->where('ai.usage_count', '!=', DB::raw('COALESCE(t.cnt, 0)'))
                    // keep-raw: COALESCE(t.cnt, 0) is a function over a column value; no builder method expresses COALESCE.
                    ->update(['ai.usage_count' => DB::raw('COALESCE(t.cnt, 0)')]);

                if ($affected > 0) {
                    $totalUpdated++;
                } else {
                    $totalSkipped++;
                }
            }
        } finally {
            // keep-raw: same DROP TEMPORARY TABLE blocker as above — Schema::dropIfExists()
            // has no TEMPORARY-aware compile path (see comment on the earlier drop).
            DB::statement(Sql::dropTemporaryTable('tmp_ai_usage_counts'));
        }

        $this->info("Full recompute: updated {$totalUpdated} AI images, skipped {$totalSkipped} unchanged.");
    }

    /**
     * Add the uses that arrived since the last run: a primary-key range over the handful
     * of attachments inserted in the last hour, instead of a scan of all 31.6M rows.
     */
    private function applyDelta(int $cursor, int $upTo): void
    {
        if ($upTo <= $cursor) {
            $this->info('No new attachments since the last run.');

            return;
        }

        $newUses = DB::table('messages_attachments')
            ->where('id', '>', $cursor)
            ->where('id', '<=', $upTo)
            ->whereRaw("JSON_EXTRACT(externalmods, '\$.ai') = TRUE")
            ->whereNotNull('externaluid')
            ->where('externaluid', '!=', '')
            ->groupBy('externaluid')
            ->selectRaw('externaluid, COUNT(*) AS cnt')
            ->get();

        $updated = 0;

        foreach ($newUses as $use) {
            // Resolve to ids and increment one row at a time: a multi-row UPDATE is a
            // certification risk on Galera, and nothing guarantees an externaluid appears
            // in ai_images only once.
            $ids = DB::table('ai_images')->where('externaluid', $use->externaluid)->pluck('id');

            foreach ($ids as $id) {
                DB::table('ai_images')->where('id', $id)->increment('usage_count', (int) $use->cnt);
                $updated++;
            }
        }

        $this->info("Incremental: {$updated} AI images gained uses from attachments " . ($cursor + 1) . "-{$upTo}.");
    }

    private function readCursor(): ?int
    {
        $value = DB::table('config')->where('key', self::CURSOR_KEY)->value('value');

        return $value === null || $value === '' ? null : (int) $value;
    }

    private function writeCursor(int $upTo): void
    {
        // Only ever forward. The run lock stops the two scheduled jobs overlapping, but
        // the id this is called with comes from MAX(id) on a cluster that splits reads
        // and writes, so a read from a node that is behind can hand back a smaller
        // number than the cursor already holds. Storing it would make the next pass add
        // the counts for that range a second time.
        $current = $this->readCursor();

        if ($current !== null && $upTo <= $current) {
            return;
        }

        DB::table('config')->upsert(
            [['key' => self::CURSOR_KEY, 'value' => (string) $upTo]],
            ['key'],
            ['value'],
        );
    }
}
