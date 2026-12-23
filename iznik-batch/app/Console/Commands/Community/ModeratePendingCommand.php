<?php

namespace App\Console\Commands\Community;

use App\Console\Concerns\OnCronJobsTab;
use App\Services\CommunityItemModerationService;
use Illuminate\Console\Command;
use Symfony\Component\Console\Attribute\AsCommand;

#[AsCommand(name: 'community:moderate-pending')]
class ModeratePendingCommand extends Command
{
    use OnCronJobsTab;

    const CRON_TAB_NAME = 'Events and Volunteering Moderation';

    const CRON_TAB_CATEGORY = 'Messages — Lifecycle';

    const CRON_TAB_DESCRIPTION = 'Checks pending events and volunteering opportunities and puts them live or refuses them';

    protected $signature = 'community:moderate-pending';

    protected $description = 'Decide pending events and volunteering opportunities, as posts are decided';

    public function handle(CommunityItemModerationService $service): int
    {
        $stats = $service->process();

        $this->info("Approved {$stats['approved']}, refused {$stats['refused']}, waiting {$stats['waiting']}.");

        return Command::SUCCESS;
    }
}
