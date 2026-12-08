<?php

namespace App\Console\Commands\Jobs;

use App\Console\Concerns\PreventsOverlapping;
use App\Services\JobIllustrationsService;
use App\Traits\GracefulShutdown;
use Illuminate\Console\Command;
use Illuminate\Support\Facades\Log;
use Symfony\Component\Console\Attribute\AsCommand;
use App\Console\Concerns\OnCronJobsTab;

#[AsCommand(name: 'jobs:generate-illustrations')]
class GenerateIllustrationsCommand extends Command
{
    use OnCronJobsTab;

    const CRON_TAB_NAME = 'AI Illustrations: Jobs';

    const CRON_TAB_CATEGORY = 'AI & Analytics';

    const CRON_TAB_DESCRIPTION = 'Generates AI illustrations for canonical job categories (pre-caching)';

    use PreventsOverlapping;
    use GracefulShutdown;

    protected $signature = 'jobs:generate-illustrations
                            {--dry-run : Show what would be generated without making changes}';

    protected $description = 'Generate AI illustrations for canonical job categories';

    public function handle(JobIllustrationsService $service): int
    {
        if (!$this->acquireLock()) {
            $this->info('Already running, exiting.');
            return Command::SUCCESS;
        }

        try {
            $dryRun = (bool) $this->option('dry-run');

            if ($dryRun) {
                $this->info('Dry run — counting work but not calling the image generator.');
            } else {
                Log::info('Starting job illustrations generation');
            }

            $result = $service->processIllustrations($dryRun);

            if ($dryRun) {
                $this->info("Job illustrations: {$result['remaining']} missing canonical jobs, would-fetch {$result['would_fetch']} this batch (skipped — costs \$).");
            } else {
                $this->info("Job illustrations: {$result['processed']} processed, {$result['remaining']} remaining.");
                Log::info('Job illustrations complete', $result);
            }

            return Command::SUCCESS;
        } finally {
            $this->releaseLock();
        }
    }
}
