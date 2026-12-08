<?php

namespace App\Console\Commands\Donation;

use App\Services\DonationService;
use Illuminate\Console\Command;
use Illuminate\Support\Facades\Log;
use Symfony\Component\Console\Attribute\AsCommand;
use App\Console\Concerns\OnCronJobsTab;

#[AsCommand(name: 'mail:donations:ask')]
class AskDonationsCommand extends Command
{
    use OnCronJobsTab;

    const CRON_TAB_NAME = 'Donation Ask';

    const CRON_TAB_CATEGORY = 'Email — Engagement';

    const CRON_TAB_DESCRIPTION = 'Emails eligible members asking for a donation';

    /**
     * The name and signature of the console command.
     */
    protected $signature = 'mail:donations:ask
                            {--dry-run : Show what would be sent without actually sending}';

    /**
     * The console command description.
     */
    protected $description = 'Ask users who received items for donations';

    /**
     * Execute the console command.
     */
    public function handle(DonationService $donationService): int
    {
        $dryRun = $this->option('dry-run');

        if ($dryRun) {
            $this->info('DRY RUN — no changes will be made.');
        }

        Log::info('Starting donation ask process', ['dry_run' => $dryRun]);
        $this->info('Asking for donations...');

        $stats = $donationService->askForDonations($dryRun);

        $this->table(
            ['Metric', 'Value'],
            [
                ['Processed', $stats['processed']],
                ['Emails sent', $stats['emails_sent']],
                ['Skipped (recent ask)', $stats['skipped_recent_ask']],
                ['Errors', $stats['errors']],
            ]
        );

        Log::info('Donation ask process complete', $stats);

        return $stats['errors'] > 0 ? Command::FAILURE : Command::SUCCESS;
    }
}
