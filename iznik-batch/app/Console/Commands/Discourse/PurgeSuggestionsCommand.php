<?php

namespace App\Console\Commands\Discourse;

use App\Console\Concerns\OnCronJobsTab;
use Illuminate\Console\Command;
use Illuminate\Support\Facades\DB;
use Symfony\Component\Console\Attribute\AsCommand;

/**
 * Retention for the Discourse helper's drafted replies: a row is deleted once it is older than
 * freegle.forum_helper.retention_days (31 by default), whatever its status. The table is a work
 * queue for the ModTools Support tab, not an archive.
 */
#[AsCommand(name: 'discourse:purge-suggestions')]
class PurgeSuggestionsCommand extends Command
{
    use OnCronJobsTab;

    const CRON_TAB_NAME = 'Forum Reply Suggestions Purge';

    const CRON_TAB_CATEGORY = 'Cleanup';

    private const CHUNK = 500;

    protected $signature = 'discourse:purge-suggestions';

    protected $description = 'Delete Discourse helper reply suggestions older than the retention period';

    public function handle(): int
    {
        $days = max(1, (int) config('freegle.forum_helper.retention_days', 31));
        $cutoff = now()->subDays($days);

        $deleted = 0;
        do {
            $n = DB::table('forum_reply_suggestions')
                ->where('created_at', '<', $cutoff)
                ->limit(self::CHUNK)
                ->delete();
            $deleted += $n;
        } while ($n === self::CHUNK);

        $this->info("Deleted {$deleted} forum reply suggestions older than {$days} days.");

        return self::SUCCESS;
    }
}
