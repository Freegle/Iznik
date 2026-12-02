<?php

namespace App\Console\Commands\Cron;

use App\Console\Concerns\OnCronJobsTab;
use App\Monitoring\CronTabRegistry;
use Illuminate\Console\Command;
use Symfony\Component\Console\Attribute\AsCommand;

/**
 * Rebuilds cron_job_registry, the list the ModTools SysAdmin Cron Jobs tab shows, from the
 * schedule and the OnCronJobsTab trait on each scheduled command. Runs when the batch container
 * starts (so a deploy publishes its own schedule) and hourly, so a ->when() condition that has
 * been switched on or off shows within the hour.
 */
#[AsCommand(name: 'cron:publish-tab')]
class PublishTabCommand extends Command
{
    use OnCronJobsTab;

    const CRON_TAB_NAME = 'Cron Jobs Tab';

    const CRON_TAB_CATEGORY = 'System';

    protected $signature = 'cron:publish-tab';

    protected $description = 'Rebuilds the list on this tab from the schedule, so every scheduled job shows here';

    public function handle(CronTabRegistry $registry): int
    {
        $count = $registry->publish();
        $this->info("Published {$count} jobs to the Cron Jobs tab.");

        return self::SUCCESS;
    }
}
