<?php

namespace App\Console\Commands\Chat;

use App\Services\ChatChaseupModsService;
use App\Traits\LogsBatchJob;
use Illuminate\Console\Command;
use Symfony\Component\Console\Attribute\AsCommand;
use App\Console\Concerns\OnCronJobsTab;

#[AsCommand(name: 'chats:chaseup-mods')]
class ChaseupModsCommand extends Command
{
    use OnCronJobsTab;

    const CRON_TAB_NAME = 'Chase Up Mods on Chats';

    const CRON_TAB_CATEGORY = 'Groups & Chats';

    const CRON_TAB_DESCRIPTION = 'Notifies group mods about User2Mod chats where the member has had no reply for 6.55+ days';

    use LogsBatchJob;

    protected $signature = 'chats:chaseup-mods
                            {--dry-run : Count eligible chats without sending emails}';

    protected $description = 'Notify group mods about User2Mod chats where the member has had no reply';

    public function handle(ChatChaseupModsService $service): int
    {
        $dryRun = (bool) $this->option('dry-run');

        if ($dryRun) {
            $this->info('DRY RUN — no emails will be sent.');
        }

        return $this->runWithLogging(function () use ($service, $dryRun) {
            $stats = $service->chaseupMods($dryRun);

            $verb = $dryRun ? 'Would notify' : 'Notified';
            $this->info("{$verb} {$stats['notified']} mod(s) across {$stats['chats_checked']} chat(s) checked.");

            return Command::SUCCESS;
        });
    }
}
