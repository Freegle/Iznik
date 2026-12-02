<?php

namespace App\Console\Commands\Data;

use App\Services\AppVersionFetcherService;
use Illuminate\Console\Command;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Log;
use Symfony\Component\Console\Attribute\AsCommand;

#[AsCommand(name: 'data:fetch-app-versions')]
class FetchAppVersionsCommand extends Command
{
    protected $signature = 'data:fetch-app-versions
                            {--dry-run : Show what would be fetched without making changes}';

    protected $description = 'Fetch latest iOS and Android app versions from app stores and store in config';

    public function handle(AppVersionFetcherService $service): int
    {
        $dryRun = (bool) $this->option('dry-run');

        if ($dryRun) {
            $this->info('Dry run — fetching versions but not writing to config.');
        } else {
            Log::info('FetchAppVersions: Starting');
        }

        $result = $service->fetchAll($dryRun);

        $this->info('Fetched: ' . implode(', ', $result['fetched']));

        if (!empty($result['failed'])) {
            $this->warn('Failed: ' . implode(', ', $result['failed']));
        }

        if (!empty($result['writes'])) {
            $current = DB::table('config')
                ->whereIn('key', array_keys($result['writes']))
                ->pluck('value', 'key')
                ->all();

            $this->line($dryRun ? 'Would write:' : 'Wrote:');
            foreach ($result['writes'] as $key => $value) {
                $old = $current[$key] ?? '(unset)';
                $marker = ($old === $value) ? '=' : '→';
                $this->line(sprintf('  %s  %-40s  %s %s %s', $marker, $key, $old, $marker === '=' ? '==' : '→', $value));
            }
        }

        if (!$dryRun) {
            Log::info('FetchAppVersions: Done', $result);
        }

        // A store that could not be read keeps its old release date in config. Fail, so this
        // run's own row goes red rather than the stale date reading as a stalled release in
        // data:check-app-releases.
        if (!empty($result['failed'])) {
            $this->error('Could not read: '.implode(', ', $result['failed']).'. The store page or API may have changed.');

            return Command::FAILURE;
        }

        return Command::SUCCESS;
    }
}
