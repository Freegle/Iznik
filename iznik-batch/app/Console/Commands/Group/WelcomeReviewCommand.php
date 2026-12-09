<?php

namespace App\Console\Commands\Group;

use App\Services\WelcomeReviewService;
use Illuminate\Console\Command;
use Symfony\Component\Console\Attribute\AsCommand;
use App\Console\Concerns\OnCronJobsTab;

#[AsCommand(name: 'groups:welcome-review')]
class WelcomeReviewCommand extends Command
{
    use OnCronJobsTab;

    const CRON_TAB_NAME = 'Welcome Mail Review';

    const CRON_TAB_CATEGORY = 'Groups & Chats';

    const CRON_TAB_DESCRIPTION = 'Sends each group\'s welcome email to its mods once a year for review (dedupes via groups.welcomereview)';

    protected $signature = 'groups:welcome-review
                            {--dry-run : Report counts without sending emails or updating records}';

    protected $description = 'Send a copy of each group\'s welcome mail to mods for annual review (migrated from group_welcomereview.php)';

    public function handle(WelcomeReviewService $service): int
    {
        $dryRun = (bool) $this->option('dry-run');

        $result = $service->sendWelcomeReviews($dryRun);

        $this->line("Groups processed: {$result['groups_processed']}");
        $this->line("Emails sent: {$result['sent']}");

        if ($dryRun) {
            $this->line('[dry-run] No emails sent, no records updated.');
        }

        return Command::SUCCESS;
    }
}
