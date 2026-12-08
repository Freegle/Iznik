<?php

namespace App\Console\Commands\Birthday;

use App\Services\BirthdayService;
use Illuminate\Console\Command;
use Symfony\Component\Console\Attribute\AsCommand;
use App\Console\Concerns\OnCronJobsTab;

#[AsCommand(name: 'birthday:send-emails')]
class SendBirthdayEmailsCommand extends Command
{
    use OnCronJobsTab;

    const CRON_TAB_NAME = 'Birthday Emails';

    const CRON_TAB_CATEGORY = 'Email — Engagement';

    const CRON_TAB_DESCRIPTION = 'Sends birthday celebration emails to members of groups founded on today\'s date';

    protected $signature = 'birthday:send-emails
                            {--email= : Send test email to this address (stops after one)}
                            {--groups= : Comma-separated group IDs to process}
                            {--dry-run : List eligible groups/members without sending}';

    protected $description = 'Send birthday emails to members of groups founded on today\'s date';

    public function handle(BirthdayService $service): int
    {
        $dryRun = (bool) $this->option('dry-run');

        if ($dryRun) {
            $this->info('[DRY RUN] Birthday email dry run — no emails will be sent.');
        }

        $emailOverride = $this->option('email') ?: null;
        $groupIds = null;

        if ($this->option('groups')) {
            $groupIds = array_map('intval', explode(',', $this->option('groups')));
        }

        $count = $service->sendBirthdayEmails($emailOverride, $groupIds, $dryRun);

        $verb = $dryRun ? 'Would send' : 'Sent';
        $this->info("{$verb} {$count} birthday email(s).");

        return self::SUCCESS;
    }
}
