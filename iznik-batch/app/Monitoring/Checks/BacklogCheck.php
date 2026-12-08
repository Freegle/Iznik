<?php

namespace App\Monitoring\Checks;

use App\Console\BackupDrain;
use App\Monitoring\OutcomeResult;
use Carbon\CarbonInterface;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Log;

/**
 * Breaches when more than $threshold "pending" rows have been waiting longer
 * than $maxAgeMinutes. Use for CURSOR/QUEUE jobs: the failure mode is a stuck
 * worker letting work pile up, NOT an empty queue (which is normal and must
 * never alarm). $pending applies the predicate that defines an unprocessed row.
 *
 * While batch work is held off for the nightly backup (App\Console\BackupDrain) and the
 * hold has lasted longer than this check's maximum age, a backlog is the drain doing its job
 * rather than a stuck worker, and the check reports SKIPPED. A threshold longer than the
 * window, such as the 24-hour rippling check, is never excused by it. Skipped, not ok:
 * nothing was assessed, and the first run after the workers have caught up assesses it
 * properly.
 *
 * A breach logs the ids of the oldest rows it counted. By the time anyone looks the worker has
 * usually caught up, and without the ids there is no way to tell which rows they were (Sentry
 * BATCH-61 on 2 December 2026 could not be traced).
 */
class BacklogCheck extends AbstractOutcomeCheck
{
    /**
     * @param  callable(\Illuminate\Database\Query\Builder, CarbonInterface):void  $pending  Narrows the query to
     *                                                                                    the pending rows; also given the age cutoff.
     */
    public function __construct(
        string $slug,
        protected string $table,
        protected string $ageColumn,
        protected int $maxAgeMinutes,
        protected $pending,
        protected int $threshold = 0,
        protected string $key = 'id',
    ) {
        $this->slug = $slug;
        $this->category = 'cursor-staleness';
    }

    /** How many of the oldest pending rows a breach names in the log, by $key (a table with no id names them by msgid). */
    public const IDS_LOGGED = 5;

    /** The name the table's columns are qualified with: its alias when it has one. */
    private function qualifier(): string
    {
        return preg_match('/\s+as\s+(\S+)$/i', $this->table, $m) ? $m[1] : $this->table;
    }

    protected function check(CarbonInterface $now): OutcomeResult
    {
        if (BackupDrain::explainsBacklog($this->maxAgeMinutes, $now)) {
            return OutcomeResult::skipped(
                $this->slug,
                "{$this->table}: not assessed - batch work has been held off for the backup for longer than {$this->maxAgeMinutes} min"
            );
        }

        $cutoff = $now->copy()->subMinutes($this->maxAgeMinutes);

        $query = DB::table($this->table)->where($this->ageColumn, '<', $cutoff);
        ($this->pending)($query, $cutoff);

        $count = $query->count();

        if ($count > $this->threshold) {
            Log::info("[ScheduledOutcomes] {$this->slug}: the oldest pending rows of {$this->table}", [
                'ids' => (clone $query)->orderBy($this->ageColumn)->limit(self::IDS_LOGGED)->pluck($this->qualifier().'.'.$this->key)->all(),
            ]);

            return OutcomeResult::breach(
                $this->slug,
                "{$this->table}: {$count} pending row(s) older than {$this->maxAgeMinutes} min "
                    . "(threshold {$this->threshold}) — worker stuck?",
                $this->severity
            );
        }

        return OutcomeResult::ok(
            $this->slug,
            "{$this->table}: {$count} pending row(s) older than {$this->maxAgeMinutes} min "
                . "(threshold {$this->threshold})"
        );
    }
}
