<?php

namespace App\Console\Commands\Cleanup;

use Illuminate\Console\Command;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Log;
use Symfony\Component\Console\Attribute\AsCommand;
use App\Console\Concerns\OnCronJobsTab;

#[AsCommand(name: 'cleanup:archive-profile-images')]
class ArchiveProfileImagesCommand extends Command
{
    use OnCronJobsTab;

    const CRON_TAB_NAME = 'Archive Profile Images';

    const CRON_TAB_CATEGORY = 'Cleanup';

    const CRON_TAB_DESCRIPTION = 'Removes older duplicate profile images (keeps most recent per user) and orphan rows where userid IS NULL';

    protected $signature = 'cleanup:archive-profile-images
                            {--dry-run : Show what would be deleted without actually deleting}';

    protected $description = 'Delete older duplicate profile images, keeping only the most recent per user';

    public function handle(): int
    {
        $dryRun = (bool) $this->option('dry-run');

        if ($dryRun) {
            $this->warn('DRY RUN — no changes will be made.');
        }

        $this->info('Archiving duplicate profile images...');

        // V1 (cron/archive_attachments.php) groups by userid. The bound NULL in the
        // GROUP BY result key produces `WHERE userid = NULL`, which is always false
        // in SQL — so per-user duplicates are removed but rows where userid IS NULL
        // are never reached. Those rows accumulate (placeholder gravatar/default
        // avatar entries from upload paths that didn't set userid) and must be
        // cleaned with an explicit `IS NULL` predicate.
        // keep-raw: two aliased aggregates (MAX(id), COUNT(*)) in a multi-row
        // SELECT list under GROUP BY, with HAVING on the COUNT(*) alias - the
        // query builder has no non-raw form for an aliased aggregate alongside
        // other selected/grouped columns.
        $dups = DB::select(
            'SELECT userid, MAX(id) AS max, COUNT(*) AS count
             FROM users_images
             WHERE userid IS NOT NULL
             GROUP BY userid HAVING COUNT(*) > 1'
        );

        $duplicatesDeleted = 0;

        foreach ($dups as $dup) {
            if ($dryRun) {
                $duplicatesDeleted += $dup->count - 1;
            } else {
                $affected = DB::table('users_images')
                    ->where('userid', $dup->userid)
                    ->where('id', '<', $dup->max)
                    ->delete();
                $duplicatesDeleted += $affected;
            }
        }

        // Delete orphan rows (userid IS NULL) one at a time by primary key.
        // Per-row deletion avoids Galera gap-lock issues on a large WHERE-driven
        // single-statement DELETE — the same pattern used by EngageUpdateService.
        // Stream ids in keyset-paginated chunks rather than pluck()-ing every orphan
        // row id into memory at once; deletes only fall behind the cursor, so safe.
        $orphansDeleted = 0;

        foreach (DB::table('users_images')->whereNull('userid')->lazyById(1000) as $row) {
            if ($dryRun) {
                $orphansDeleted++;
                continue;
            }
            DB::table('users_images')->where('id', $row->id)->delete();
            $orphansDeleted++;
        }

        $total = $duplicatesDeleted + $orphansDeleted;
        $verb  = $dryRun ? 'Would delete' : 'Deleted';
        $this->info("{$verb} {$total} profile image(s): {$duplicatesDeleted} duplicate, {$orphansDeleted} orphan (NULL userid).");
        Log::info('Archive profile images complete', [
            'duplicates_deleted' => $duplicatesDeleted,
            'orphans_deleted'    => $orphansDeleted,
            'total'              => $total,
            'dry_run'            => $dryRun,
        ]);

        return Command::SUCCESS;
    }
}
