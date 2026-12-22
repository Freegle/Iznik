<?php

namespace App\Console\Commands\Xero;

use App\Console\Concerns\OnCronJobsTab;
use App\Models\XeroBankTransaction;
use App\Services\Xero\XeroAuthException;
use App\Services\Xero\XeroDonationImportService;
use App\Services\Xero\XeroException;
use App\Services\Xero\XeroOAuth;
use Carbon\Carbon;
use Illuminate\Console\Command;
use Illuminate\Support\Facades\Log;
use Symfony\Component\Console\Attribute\AsCommand;

/**
 * Daily pull of donation-coded bank transactions from Xero.
 */
#[AsCommand(name: 'xero:import-donations')]
class ImportDonationsCommand extends Command
{
    use OnCronJobsTab;

    const CRON_TAB_NAME = 'Xero: import donations';

    const CRON_TAB_CATEGORY = 'Data';

    const CRON_TAB_DESCRIPTION = 'Reads donation-coded bank transactions from Xero, matches them to members and, once switched on, records them';

    protected $signature = 'xero:import-donations
                            {--since= : Read transactions changed since this date (YYYY-MM-DD) instead of since the last run}
                            {--dry-run : Show what would happen and write nothing}
                            {--unmatched : List transactions nobody has matched yet, and read nothing from Xero}';

    protected $description = 'Import donations from Freegle\'s Xero, matched to members';

    public function handle(XeroDonationImportService $service, XeroOAuth $oauth): int
    {
        if ($this->option('unmatched')) {
            return $this->listUnmatched();
        }

        $since = $this->option('since') ? Carbon::parse((string) $this->option('since')) : null;

        try {
            $result = $service->import($since, (bool) $this->option('dry-run'));
        } catch (XeroAuthException $e) {
            // Never connected is the normal state until the treasurer approves the
            // app, so it is said, not reported as a failure every day. A connection
            // that worked and was lost is a failure.
            if (! $oauth->status()['connected']) {
                $this->warn($e->getMessage());

                return self::SUCCESS;
            }
            Log::error('Xero connection lost', ['error' => $e->getMessage()]);
            $this->error($e->getMessage());

            return self::FAILURE;
        } catch (XeroException $e) {
            Log::error('Xero donation import failed', ['error' => $e->getMessage()]);
            $this->error($e->getMessage());

            return self::FAILURE;
        }

        if ($result['skipped']) {
            $this->warn('XERO_DONATION_ACCOUNT_CODES is blank, so nothing counts as a donation. Skipped.');

            return self::SUCCESS;
        }

        $outcomes = collect($result['outcomes'])->map(fn ($n, $k) => "{$k} {$n}")->implode(', ') ?: 'none';
        $this->info("Read {$result['seen']} received transaction(s): {$result['donations']} donation(s) ({$outcomes}), {$result['excluded']} from excluded contacts, {$result['unreconciled']} not reconciled yet, {$result['recorded']} written to donations.");
        if (! config('freegle.xero.write_donations')) {
            $this->line('XERO_WRITE_DONATIONS is off: nothing was written to users_donations.');
        }

        return self::SUCCESS;
    }

    private function listUnmatched(): int
    {
        $rows = XeroBankTransaction::whereIn('outcome', [XeroBankTransaction::UNMATCHED, XeroBankTransaction::FOREIGN_CURRENCY])
            ->orderBy('transaction_date')
            ->get(['xero_id', 'transaction_date', 'amount', 'payer_name', 'reference', 'outcome']);

        if ($rows->isEmpty()) {
            $this->info('Every imported donation is matched.');

            return self::SUCCESS;
        }

        $this->table(['Xero id', 'Date', 'Amount', 'Payer', 'Reference', 'Why'], $rows->map(fn ($r) => [
            $r->xero_id, $r->transaction_date->toDateString(), $r->amount, $r->payer_name, $r->reference,
            $r->outcome === XeroBankTransaction::FOREIGN_CURRENCY ? 'not in pounds: record it in ModTools' : 'no member found',
        ])->all());
        $this->line('Match one with: php artisan xero:link <Xero id> <member id>');

        return self::SUCCESS;
    }
}
