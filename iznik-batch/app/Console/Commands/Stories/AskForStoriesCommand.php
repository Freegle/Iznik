<?php

namespace App\Console\Commands\Stories;

use App\Services\StoriesAskService;
use Illuminate\Console\Command;
use Symfony\Component\Console\Attribute\AsCommand;
use App\Console\Concerns\OnCronJobsTab;

#[AsCommand(name: 'stories:ask')]
class AskForStoriesCommand extends Command
{
    use OnCronJobsTab;

    const CRON_TAB_NAME = 'Ask for Stories';

    const CRON_TAB_CATEGORY = 'Stories';

    const CRON_TAB_DESCRIPTION = 'Asks eligible users with outcomes/offers to share their Freegle story';

    protected $signature = 'stories:ask
                            {--dry-run : Report counts without sending emails or recording requests}';

    protected $description = 'Ask eligible users to share their Freegle story (migrated from stories.php)';

    public function handle(StoriesAskService $service): int
    {
        $dryRun = (bool) $this->option('dry-run');

        $result = $service->askForStories($dryRun);

        $this->line("Considered: {$result['considered']}");
        $this->line("Asked: {$result['asked']}");

        if ($dryRun) {
            $this->line('[dry-run] No emails sent, no records written.');
        }

        return Command::SUCCESS;
    }
}
