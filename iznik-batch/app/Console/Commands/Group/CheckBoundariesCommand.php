<?php

namespace App\Console\Commands\Group;

use App\Services\GroupBoundaryService;
use Illuminate\Console\Command;
use Illuminate\Support\Facades\Log;
use Symfony\Component\Console\Attribute\AsCommand;
use App\Console\Concerns\OnCronJobsTab;

#[AsCommand(name: 'groups:check-boundaries')]
class CheckBoundariesCommand extends Command
{
    use OnCronJobsTab;

    const CRON_TAB_NAME = 'Boundary Geometry Check';

    const CRON_TAB_CATEGORY = 'Groups & Chats';

    const CRON_TAB_DESCRIPTION = 'Validates each Freegle group\'s CGA/DPA polygon intersection against authority 74579; emails geeks on error';

    protected $signature = 'groups:check-boundaries
                            {--dry-run : Report how many groups would be checked without running checks}';

    protected $description = 'Validate spatial CGA/DPA boundary geometry for all Freegle groups';

    public function handle(GroupBoundaryService $service): int
    {
        $dryRun = (bool) $this->option('dry-run');

        if ($dryRun) {
            $this->info('DRY RUN — no spatial checks will be executed.');
        }

        Log::info('Starting group boundary checks', ['dry_run' => $dryRun]);

        $stats = $service->checkBoundaries($dryRun);

        if ($dryRun) {
            $this->info("[DRY RUN] Would check boundaries for {$stats['total']} group(s).");
        } else {
            $this->info("Checked {$stats['total']} group(s), {$stats['errors']} error(s) detected.");
        }

        Log::info('Group boundary check complete', $stats);

        return Command::SUCCESS;
    }
}
