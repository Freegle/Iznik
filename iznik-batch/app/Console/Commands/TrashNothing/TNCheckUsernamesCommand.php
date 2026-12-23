<?php

namespace App\Console\Commands\TrashNothing;

use App\Console\Concerns\OnCronJobsTab;
use App\Services\LokiService;
use App\Services\TrashNothing\Ingestion\TnUserProvisioner;
use App\Services\TrashNothing\Sync\TnUsernameChecker;
use App\Services\TrashNothing\Sync\TrashNothingRateLimiter;
use App\Services\TrashNothing\Sync\UserChangesSyncer;
use Illuminate\Console\Command;
use Symfony\Component\Console\Attribute\AsCommand;

/**
 * Asks TN, by TN user id, for the username of every member whose account holds two, and applies it.
 * See TnUsernameChecker. One request an account, at the rate limit tn:sync shares.
 */
#[AsCommand(name: 'tn:check-usernames')]
class TNCheckUsernamesCommand extends Command
{
    use OnCronJobsTab;

    const CRON_TAB_NAME = 'TN Usernames';

    const CRON_TAB_CATEGORY = 'Data';

    protected $signature = 'tn:check-usernames
                            {--dry-run : Report what would be renamed and write nothing}';

    protected $description = 'Put right members still under a TN username they have given up.';

    public function handle(LokiService $loki, TrashNothingRateLimiter $rateLimiter): int
    {
        $dryRun = (bool) $this->option('dry-run');

        $counts = (new TnUsernameChecker(
            new TnUserProvisioner(
                dryRun: $dryRun,
                localTesting: false,
                publicApiKey: (string) config('freegle.trashnothing.public_api_key'),
                loki: $loki,
                rateLimiter: $rateLimiter,
            ),
            new UserChangesSyncer(
                $dryRun,
                false,
                (string) config('freegle.trashnothing.api_key'),
                (string) config('freegle.trashnothing.api_base_url'),
                $loki,
                $rateLimiter,
            ),
        ))->check();

        foreach ($counts as $outcome => $count) {
            $this->line("{$outcome}: {$count}");
        }

        if ($dryRun) {
            $this->info('Dry run: nothing written.');
        }

        return $counts['failed'] === 0 && $counts['not-reached'] === 0 ? Command::SUCCESS : Command::FAILURE;
    }
}
