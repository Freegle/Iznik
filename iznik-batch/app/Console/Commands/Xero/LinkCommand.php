<?php

namespace App\Console\Commands\Xero;

use App\Services\Xero\XeroDonationImportService;
use App\Services\Xero\XeroException;
use Illuminate\Console\Command;
use Symfony\Component\Console\Attribute\AsCommand;

/**
 * Match an imported Xero transaction to a member by hand.
 */
#[AsCommand(name: 'xero:link')]
class LinkCommand extends Command
{
    protected $signature = 'xero:link
                            {xero_id : The Xero id, from xero:import-donations --unmatched}
                            {userid : The member it came from}';

    protected $description = 'Match an imported Xero donation to a member; later ones from the same Xero contact then match on their own';

    public function handle(XeroDonationImportService $service): int
    {
        try {
            $row = $service->link((string) $this->argument('xero_id'), (int) $this->argument('userid'));
        } catch (XeroException $e) {
            $this->error($e->getMessage());

            return self::FAILURE;
        }

        $this->info("Linked to member {$row->userid}: {$row->outcome}" . ($row->donationid ? " (donation {$row->donationid})" : '') . '.');

        return self::SUCCESS;
    }
}
