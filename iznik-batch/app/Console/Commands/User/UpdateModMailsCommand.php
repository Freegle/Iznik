<?php

namespace App\Console\Commands\User;

use App\Services\UserModMailsService;
use Illuminate\Console\Command;
use Illuminate\Support\Facades\Log;
use Symfony\Component\Console\Attribute\AsCommand;
use App\Console\Concerns\OnCronJobsTab;

#[AsCommand(name: 'users:update-modmails')]
class UpdateModMailsCommand extends Command
{
    use OnCronJobsTab;

    const CRON_TAB_NAME = 'Mod Mails Sync';

    const CRON_TAB_CATEGORY = 'User Management';

    const CRON_TAB_DESCRIPTION = 'Syncs recent mod actions into users_modmails (rejected/deleted/replied) and prunes old entries';

    protected $signature = 'users:update-modmails
                            {--dry-run : Show counts without making changes}';

    protected $description = 'Sync recent mod actions into users_modmails and prune old entries (V1: users_modmails.php)';

    public function handle(UserModMailsService $service): int
    {
        $dryRun = (bool) $this->option('dry-run');

        if ($dryRun) {
            $this->info('Dry run — counting changes but not writing.');
        }

        $inserted = $service->updateModMails($dryRun);
        $deleted = $service->pruneOldEntries($dryRun);

        $verb = $dryRun ? 'would insert' : 'inserted';
        $verb2 = $dryRun ? 'would prune' : 'pruned';
        $this->info("users:update-modmails — {$verb}: {$inserted}, {$verb2}: {$deleted}");

        if (!$dryRun) {
            Log::info('users:update-modmails complete', ['inserted' => $inserted, 'pruned' => $deleted]);
        }

        return Command::SUCCESS;
    }
}
