<?php

namespace App\Console\Commands\User;

use App\Console\Concerns\OnCronJobsTab;
use App\Services\UserManagementService;
use App\Traits\GracefulShutdown;
use App\Traits\LogsBatchJob;
use Illuminate\Console\Command;
use Illuminate\Support\Facades\Log;
use Symfony\Component\Console\Attribute\AsCommand;

/**
 * Demotes users whose users.systemrole is 'Moderator' but who hold no
 * Owner/Moderator group membership back to 'User'. Mirrors V1
 * User::updateSystemRole. The Go API does this whenever a membership goes
 * (user.SyncSystemRole); this runs daily to catch a role left behind by any
 * other path. Support and Admin are never touched.
 */
#[AsCommand(name: 'users:backfill-moderator-roles')]
class BackfillModeratorRolesCommand extends Command
{
    use GracefulShutdown, LogsBatchJob, OnCronJobsTab;

    const CRON_TAB_NAME = 'Moderator Roles';

    const CRON_TAB_CATEGORY = 'User Management';

    const CRON_TAB_DESCRIPTION = 'Takes ModTools away from people who no longer moderate any community. Support and Admin are left alone.';

    protected $signature = 'users:backfill-moderator-roles
                            {--dry-run : Show how many would change without updating}';

    protected $description = 'Demote stale Moderator systemroles (systemrole=Moderator with no Owner/Moderator membership) back to User';

    public function handle(UserManagementService $service): int
    {
        $this->registerShutdownHandlers();

        $dryRun = (bool) $this->option('dry-run');

        if ($dryRun) {
            $this->info('DRY RUN — no changes will be made.');
        }

        return $this->runWithLogging(function () use ($service, $dryRun) {
            Log::info('Starting stale Moderator systemrole backfill', ['dry_run' => $dryRun]);
            $this->info('Reconciling stale Moderator systemroles...');

            $stats = $service->backfillModeratorSystemRoles($dryRun);

            $verb = $dryRun ? 'Would demote' : 'Demoted';
            $this->info("{$verb} {$stats['demoted']} stale Moderator systemrole(s) to User.");
            Log::info('Stale Moderator systemrole backfill complete', $stats);

            return Command::SUCCESS;
        });
    }
}
