<?php

namespace App\Console\Commands\LoveJunk;

use App\Services\LoveJunkInvoiceService;
use Illuminate\Console\Command;
use Symfony\Component\Console\Attribute\AsCommand;
use App\Console\Concerns\OnCronJobsTab;

#[AsCommand(name: 'lovejunk:send-tn-invoice')]
class SendTnInvoiceCommand extends Command
{
    use OnCronJobsTab;

    const CRON_TAB_NAME = 'LoveJunk → TN Invoice';

    const CRON_TAB_CATEGORY = 'Email — Engagement';

    const CRON_TAB_DESCRIPTION = 'Calculates the previous month\'s LoveJunk/TrashNothing split and emails the invoice to TN';

    protected $signature = 'lovejunk:send-tn-invoice
                            {--period= : Override period (YYYY-MM format, defaults to last month)}
                            {--dry-run : Calculate and log the invoice amount without sending email}';

    protected $description = 'Calculate and send the monthly LoveJunk/TrashNothing invoice split';

    public function handle(LoveJunkInvoiceService $service): int
    {
        $period = $this->option('period') ?: null;
        $dryRun = (bool) $this->option('dry-run');

        $result = $service->sendInvoice($period, $dryRun);

        $prefix = $dryRun ? '[DRY RUN] ' : '';
        $this->info("{$prefix}TN: {$result['tn']} posts ({$result['tn_percent']}%) — FD: {$result['fd']} posts ({$result['fd_percent']}%)");
        $this->info("{$prefix}TN invoice amount: £{$result['tn_amount']}");

        if (!$dryRun && $result['tn_amount'] > 0) {
            if (!empty($result['sent'])) {
                $this->info("Invoice email sent to {$result['recipient']}.");
            } else {
                $this->error('Invoice NOT sent: freegle.mail.tn_invoice_addr (FREEGLE_TN_INVOICE_ADDR) is not configured.');

                return self::FAILURE;
            }
        } elseif (!$dryRun && $result['tn_amount'] === 0.0) {
            $this->warn('No LoveJunk data for this period — no email sent.');
        }

        return self::SUCCESS;
    }
}
