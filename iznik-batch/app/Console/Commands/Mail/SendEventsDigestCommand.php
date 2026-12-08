<?php

namespace App\Console\Commands\Mail;

use App\Services\EventsDigestService;
use App\Traits\LogsBatchJob;
use Illuminate\Console\Command;
use Symfony\Component\Console\Attribute\AsCommand;
use App\Console\Concerns\OnCronJobsTab;

#[AsCommand(name: 'mail:events-digest')]
class SendEventsDigestCommand extends Command
{
    use OnCronJobsTab;

    const CRON_TAB_NAME = 'Community Events Digest';

    const CRON_TAB_CATEGORY = 'Email — Digests';

    const CRON_TAB_DESCRIPTION = 'Weekly digest of nearby community events';

    use LogsBatchJob;

    protected $signature = 'mail:events-digest
                            {--dry-run : Count eligible sends without actually sending emails}';

    protected $description = 'Send community event roundup emails to group members';

    public function handle(EventsDigestService $service): int
    {
        $dryRun = (bool) $this->option('dry-run');

        if ($dryRun) {
            $this->info('DRY RUN — no emails will be sent.');
        }

        return $this->runWithLogging(function () use ($service, $dryRun) {
            $stats = $service->sendEventDigests($dryRun);

            $verb = $dryRun ? 'Would send' : 'Sent';
            $this->info("{$verb} {$stats['sent']} email(s) to {$stats['users_processed']} user(s) across {$stats['groups_processed']} group(s).");

            return Command::SUCCESS;
        });
    }
}
