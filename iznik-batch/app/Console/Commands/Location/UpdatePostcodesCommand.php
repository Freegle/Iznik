<?php

namespace App\Console\Commands\Location;

use App\Services\PostcodeDirectoryService;
use Illuminate\Console\Command;
use Symfony\Component\Console\Attribute\AsCommand;
use App\Console\Concerns\OnCronJobsTab;

/**
 * Add new UK postcodes and refresh changed lat/lng from the ONS Postcode Directory.
 * Began as a migration of V1 scripts/cli/doogal.php and the cron/doogal wrapper.
 */
#[AsCommand(name: 'locations:update-postcodes')]
class UpdatePostcodesCommand extends Command
{
    use OnCronJobsTab;

    const CRON_TAB_NAME = 'Postcode Refresh';

    const CRON_TAB_CATEGORY = 'Locations';

    const CRON_TAB_DESCRIPTION = 'Downloads the ONS Postcode Directory and adds new postcodes / refreshes moved lat/lng in the locations table';

    protected $signature = 'locations:update-postcodes
                            {--file= : Path to an already-extracted ONSPD CSV (skips download)}
                            {--url= : Download this ONSPD zip instead of the newest release}
                            {--keep : Keep the downloaded/extracted temp files}';

    protected $description = 'Add new UK postcodes and refresh changed lat/lng from the ONS Postcode Directory';

    public function handle(PostcodeDirectoryService $service): int
    {
        $file = $this->option('file');
        $downloaded = false;

        if (!$file) {
            $this->info('Downloading postcode dataset...');
            try {
                $file = $service->fetchCsv($this->option('url'));
                $downloaded = true;
            } catch (\Throwable $e) {
                $this->error('Download failed: '.$e->getMessage());

                return self::FAILURE;
            }
        }

        if (!is_file($file)) {
            $this->error("CSV file not found: {$file}");

            return self::FAILURE;
        }

        $this->info("Processing postcodes from: {$file}");

        try {
            $result = $service->process($file, function (int $processed, int $added, int $updated) {
                $this->line("  ...{$processed} processed ({$added} added, {$updated} updated)");
            });
        } catch (\Throwable $e) {
            $this->error($e->getMessage());

            return self::FAILURE;
        } finally {
            if ($downloaded && !$this->option('keep')) {
                @unlink($file);
                @rmdir(dirname($file));
            }
        }

        $this->info(
            "Done. Processed {$result['processed']}, added {$result['added']}, "
            ."updated {$result['updated']}, failed {$result['failed']}."
        );

        return self::SUCCESS;
    }
}
