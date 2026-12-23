<?php

namespace App\Console\Commands\Xero;

use App\Console\Concerns\OnCronJobsTab;
use App\Services\Xero\XeroException;
use App\Services\Xero\XeroOAuth;
use Illuminate\Console\Command;
use Illuminate\Support\Facades\Log;
use Symfony\Component\Console\Attribute\AsCommand;

/**
 * Finish a Xero connection the treasurer has approved. Runs every minute because
 * Xero's approval codes last five minutes; with nothing waiting it is one read.
 */
#[AsCommand(name: 'xero:finish-connect')]
class FinishConnectCommand extends Command
{
    use OnCronJobsTab;

    const CRON_TAB_NAME = 'Xero: finish connecting';

    const CRON_TAB_CATEGORY = 'Data';

    const CRON_TAB_DESCRIPTION = 'Turns an approval from the Xero consent page into a lasting connection, within a minute of the click';

    protected $signature = 'xero:finish-connect';

    protected $description = 'Finish a Xero connection approved through the link from xero:connect';

    public function handle(XeroOAuth $oauth): int
    {
        try {
            $organisation = $oauth->finishConnect();
        } catch (XeroException $e) {
            Log::error('Xero connection could not be finished', ['error' => $e->getMessage()]);
            $this->error($e->getMessage());

            return self::FAILURE;
        }

        if ($organisation !== null) {
            $this->info("Connected to Xero organisation {$organisation}.");
        }

        return self::SUCCESS;
    }
}
