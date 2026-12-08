<?php

namespace App\Console\Commands\Donation;

use App\Services\PaypalDownloadService;
use Illuminate\Console\Command;
use Symfony\Component\Console\Attribute\AsCommand;
use App\Console\Concerns\OnCronJobsTab;

/**
 * Fallback PayPal donation downloader (V1 cron/paypal_download.php). The IPN
 * catches donations normally; this backfills any it missed over the last N days.
 */
#[AsCommand(name: 'donations:paypal-download')]
class PaypalDownloadCommand extends Command
{
    use OnCronJobsTab;

    const CRON_TAB_NAME = 'PayPal Download (fallback)';

    const CRON_TAB_CATEGORY = 'Data';

    const CRON_TAB_DESCRIPTION = 'Fallback: scans the last 30 days of PayPal NVP TransactionSearch results and upserts donations the IPN missed';

    protected $signature = 'donations:paypal-download';

    protected $description = 'Fallback: download recent PayPal donations the IPN missed into users_donations (V1 paypal_download.php)';

    public function handle(PaypalDownloadService $service): int
    {
        $result = $service->download(function (string $date, int $found, int $upserted) {
            $this->line("  {$date}: {$found} found, {$upserted} upserted so far");
        });

        if ($result['skipped']) {
            $this->warn('PayPal credentials not configured — skipped.');

            return self::SUCCESS;
        }

        $this->info(
            "Scanned {$result['days']} day(s): {$result['found']} donation(s) found, {$result['upserted']} upserted."
        );

        return self::SUCCESS;
    }
}
