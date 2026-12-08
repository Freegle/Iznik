<?php

namespace App\Console\Commands\Mail;

use App\Services\AlertService;
use Illuminate\Console\Command;
use Symfony\Component\Console\Attribute\AsCommand;
use App\Console\Concerns\OnCronJobsTab;

#[AsCommand(name: 'mail:alerts:send')]
class SendAlertsCommand extends Command
{
    use OnCronJobsTab;

    const CRON_TAB_NAME = 'Alert Sender';

    const CRON_TAB_CATEGORY = 'Email — Engagement';

    const CRON_TAB_DESCRIPTION = 'Sends queued admin/system alert emails to members';

    protected $signature = 'mail:alerts:send
                            {--dry-run : Preview without sending}';

    protected $description = 'Process incomplete alerts and email them to group moderators';

    public function handle(AlertService $service): int
    {
        $dryRun = (bool) $this->option('dry-run');

        $count = $service->processAlerts(dryRun: $dryRun);

        $prefix = $dryRun ? '[DRY RUN] Would send' : 'Sent';
        $this->info("{$prefix} {$count} alert email(s).");

        return self::SUCCESS;
    }
}
