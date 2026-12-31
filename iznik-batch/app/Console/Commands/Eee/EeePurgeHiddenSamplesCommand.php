<?php

namespace App\Console\Commands\Eee;

use App\Services\EeeClassificationService;
use Illuminate\Console\Command;
use Symfony\Component\Console\Attribute\AsCommand;

/**
 * Remove sampled posts that members can no longer see from the local classifications store.
 * Run it before copying the store to the electricals browser, which shows each sample.
 *
 *   php artisan eee:purge-hidden-samples
 */
#[AsCommand(name: 'eee:purge-hidden-samples')]
class EeePurgeHiddenSamplesCommand extends Command
{
    protected $signature = 'eee:purge-hidden-samples';

    protected $description = 'Remove deleted or unapproved posts from the item-type samples';

    public function handle(EeeClassificationService $classifier): int
    {
        $removed = $classifier->purgeHiddenSamples();
        $this->info("Removed {$removed} sample rows.");
        return Command::SUCCESS;
    }
}
