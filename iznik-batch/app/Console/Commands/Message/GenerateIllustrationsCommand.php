<?php

namespace App\Console\Commands\Message;

use App\Console\Concerns\PreventsOverlapping;
use App\Services\MessageIllustrationsService;
use App\Traits\GracefulShutdown;
use Illuminate\Console\Command;
use Illuminate\Support\Facades\Log;
use Symfony\Component\Console\Attribute\AsCommand;
use App\Console\Concerns\OnCronJobsTab;

#[AsCommand(name: 'messages:generate-illustrations')]
class GenerateIllustrationsCommand extends Command
{
    use OnCronJobsTab;

    const CRON_TAB_NAME = 'AI Illustrations: Messages';

    const CRON_TAB_CATEGORY = 'AI & Analytics';

    const CRON_TAB_DESCRIPTION = 'Generates AI illustrations for messages with no photos (via pollinations.ai)';

    use PreventsOverlapping;
    use GracefulShutdown;

    protected $signature = 'messages:generate-illustrations
                            {--dry-run : Show what would be generated without making changes}';

    protected $description = 'Generate AI illustrations for messages that have no photos';

    public function handle(MessageIllustrationsService $service): int
    {
        if (!$this->acquireLock()) {
            $this->info('Already running, exiting.');
            return Command::SUCCESS;
        }

        try {
            $dryRun = (bool) $this->option('dry-run');

            if ($dryRun) {
                $this->info('Dry run — counting work but not calling the image generator or writing.');
            } else {
                Log::info('Starting message illustrations generation');
            }

            $result = $service->processIllustrations($dryRun);

            if ($dryRun) {
                $this->info("Illustrations: would clean {$result['cleaned']}, cache-hits {$result['cached_hits']}, would-fetch {$result['would_fetch']} (skipped — costs \$).");
            } else {
                $this->info("Illustrations: {$result['processed']} processed, {$result['cleaned']} cleaned up.");
                Log::info('Message illustrations complete', $result);
            }

            return Command::SUCCESS;
        } finally {
            $this->releaseLock();
        }
    }
}
