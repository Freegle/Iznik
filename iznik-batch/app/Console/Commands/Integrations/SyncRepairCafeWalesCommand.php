<?php

namespace App\Console\Commands\Integrations;

use App\Services\RepairCafeWalesService;
use Illuminate\Console\Command;
use Illuminate\Contracts\Cache\LockTimeoutException;
use Illuminate\Support\Facades\Cache;
use Symfony\Component\Console\Attribute\AsCommand;
use App\Console\Concerns\OnCronJobsTab;

#[AsCommand(name: 'integrations:sync-repaircafewales')]
class SyncRepairCafeWalesCommand extends Command
{
    use OnCronJobsTab;

    const CRON_TAB_NAME = 'Repair Cafe Wales Sync';

    const CRON_TAB_CATEGORY = 'Data';

    const CRON_TAB_DESCRIPTION = 'Imports upcoming Repair Cafe Wales iCal events into community events';

    protected $signature = 'integrations:sync-repaircafewales
                            {--dry-run : Log what would change without writing to the database}';

    protected $description = 'Sync upcoming Repair Cafe Wales events into community events';

    public function handle(RepairCafeWalesService $service): int
    {
        $lock = Cache::lock('integrations:sync-repaircafewales', 3600);

        try {
            $lock->block(0);
        } catch (LockTimeoutException) {
            $this->warn('Another instance is already running.');
            return Command::SUCCESS;
        }

        try {
            $dryRun = (bool) $this->option('dry-run');
            $result = $service->sync($dryRun);

            $prefix = $dryRun ? '[DRY RUN] Would process' : 'Processed';
            $this->info("{$prefix} {$result['added']} new event(s), {$result['updated']} updated, {$result['deleted']} deleted.");
        } finally {
            $lock->release();
        }

        return Command::SUCCESS;
    }
}
