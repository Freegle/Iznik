<?php

namespace App\Console\Commands;

use App\Services\Mail\Incoming\IncomingArchiveService;
use Illuminate\Console\Command;
use Symfony\Component\Console\Attribute\AsCommand;
use App\Console\Concerns\OnCronJobsTab;

#[AsCommand(name: 'mail:cleanup-archive')]
class CleanupIncomingArchiveCommand extends Command
{
    use OnCronJobsTab;

    const CRON_TAB_NAME = 'Email Archive Cleanup';

    const CRON_TAB_CATEGORY = 'Cleanup';

    const CRON_TAB_DESCRIPTION = 'Removes incoming email archives older than 48 hours';

    protected $signature = 'mail:cleanup-archive {--hours=48 : Maximum age in hours}';

    protected $description = 'Delete incoming email archive files older than the specified age';

    public function handle(IncomingArchiveService $archiveService): int
    {
        $hours = (int) $this->option('hours');
        $deleted = $archiveService->cleanup($hours);

        $this->info("Deleted {$deleted} archive file(s) older than {$hours} hours.");

        return self::SUCCESS;
    }
}
