<?php

namespace App\Console\Commands\Group;

use App\Services\GroupClosedReminderService;
use App\Traits\LogsBatchJob;
use Illuminate\Console\Command;
use Illuminate\Support\Facades\Log;
use Symfony\Component\Console\Attribute\AsCommand;
use App\Console\Concerns\OnCronJobsTab;

#[AsCommand(name: 'groups:remind-closed')]
class RemindClosedGroupsCommand extends Command
{
    use OnCronJobsTab;

    const CRON_TAB_NAME = 'Closed-Group Reminder';

    const CRON_TAB_CATEGORY = 'Groups & Chats';

    const CRON_TAB_DESCRIPTION = 'Reminds owners of groups closed to new members';

    use LogsBatchJob;

    protected $signature = 'groups:remind-closed
                            {--dry-run : Show what would be sent without actually emailing}';

    protected $description = 'Send weekly reminders to mods of groups that are currently closed';

    public function handle(GroupClosedReminderService $service): int
    {
        $dryRun = $this->option('dry-run');

        if ($dryRun) {
            $this->info('DRY RUN — no emails will be sent.');
        }

        return $this->runWithLogging(function () use ($service, $dryRun) {
            Log::info('Starting closed group reminders', ['dry_run' => $dryRun]);

            $stats = $service->sendReminders($dryRun);

            $verb = $dryRun ? 'would send' : 'sent';
            $this->info("Checked {$stats['groups_checked']} closed group(s): {$verb} {$stats['sent']} reminder(s), skipped {$stats['skipped']}.");
            Log::info('Closed group reminders complete', $stats);

            return Command::SUCCESS;
        });
    }
}
