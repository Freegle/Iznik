<?php

namespace App\Console\Commands\Chat;

use App\Services\TrystService;
use Illuminate\Console\Command;
use Symfony\Component\Console\Attribute\AsCommand;
use App\Console\Concerns\OnCronJobsTab;

#[AsCommand(name: 'chats:send-tryst-reminders')]
class SendTrystRemindersCommand extends Command
{
    use OnCronJobsTab;

    const CRON_TAB_NAME = 'Handover Reminders';

    const CRON_TAB_CATEGORY = 'Groups & Chats';

    // Each run is a loop that outlasts its one-minute schedule.
    const CRON_TAB_MIN_INTERVAL = 2;

    const CRON_TAB_DESCRIPTION = 'Sends calendar invites and reminders for arranged handovers (trysts)';

    protected $signature = 'chats:send-tryst-reminders
                            {--dry-run : Preview without sending}';

    protected $description = 'Send calendar invites and chat reminders for arranged handover trysts';

    public function handle(TrystService $service): int
    {
        $dryRun = (bool) $this->option('dry-run');

        $calendars = $service->sendCalendarsDue($dryRun);
        $reminders = $service->sendRemindersDue($dryRun);

        $prefix = $dryRun ? '[DRY RUN] Would send' : 'Sent';
        $this->info("{$prefix} {$calendars} calendar invite(s) and {$reminders} chat reminder(s).");

        return self::SUCCESS;
    }
}
