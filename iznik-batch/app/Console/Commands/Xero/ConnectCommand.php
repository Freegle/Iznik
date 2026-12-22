<?php

namespace App\Console\Commands\Xero;

use App\Services\Xero\XeroException;
use App\Services\Xero\XeroOAuth;
use Illuminate\Console\Command;
use Symfony\Component\Console\Attribute\AsCommand;

/**
 * Start connecting Freegle's Xero app, or say how the connection stands.
 */
#[AsCommand(name: 'xero:connect')]
class ConnectCommand extends Command
{
    protected $signature = 'xero:connect
                            {--status : Say whether Xero is connected, without starting anything}';

    protected $description = 'Make the link the treasurer opens to let Freegle read its Xero (run once, then only if the connection is lost)';

    public function handle(XeroOAuth $oauth): int
    {
        if ($this->option('status')) {
            $status = $oauth->status();
            $this->line($status['connected']
                ? "Connected to {$status['organisation']} since {$status['connected_at']}."
                : 'Not connected.');
            if ($status['connected']) {
                $this->line("Its organisation id, for XERO_TENANT_ID, is {$status['organisation_id']}.");
            }
            if ($status['approval_waiting']) {
                $this->line('An approval has arrived and will be finished within a minute.');
            } elseif ($status['link_waiting']) {
                $this->line('A connect link has been made and not yet used.');
            }

            return self::SUCCESS;
        }

        try {
            $url = $oauth->connectLink();
        } catch (XeroException $e) {
            $this->error($e->getMessage());

            return self::FAILURE;
        }

        $hours = XeroOAuth::STATE_TTL_HOURS;
        $this->line("Send this link to someone with Standard or Administrator access to Freegle's Xero. It works once, for {$hours} hours:");
        $this->newLine();
        $this->line($url);
        $this->newLine();
        $this->line('They log in, choose Freegle and click Allow. The connection is finished within a minute;');
        $this->line('check with php artisan xero:connect --status.');

        return self::SUCCESS;
    }
}
