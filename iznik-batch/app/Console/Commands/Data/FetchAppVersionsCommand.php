<?php

namespace App\Console\Commands\Data;

use App\Services\AppVersionFetcherService;
use Carbon\Carbon;
use Illuminate\Console\Command;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Log;
use Symfony\Component\Console\Attribute\AsCommand;
use App\Console\Concerns\OnCronJobsTab;

#[AsCommand(name: 'data:fetch-app-versions')]
class FetchAppVersionsCommand extends Command
{
    use OnCronJobsTab;

    const CRON_TAB_NAME = 'App Versions Fetch';

    const CRON_TAB_CATEGORY = 'Data';

    const CRON_TAB_DESCRIPTION = 'Fetches latest iOS and Android app versions from app stores. Fails when a store cannot be read, so a broken fetch is not mistaken for a stalled release';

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

        // A store that could not be read keeps its old release date in config. Fail when one has
        // not been read for a day, so this run's own row goes red rather than the stale date
        // reading as a stalled release in data:check-app-releases. A single failed request (a
        // timeout, a rate limit) is only a warning: the next run, six hours on, usually works.
        $stale = $this->notReadForADay($result['failed']);
        if ($stale !== []) {
            $this->error('Not read for over 24 hours: '.implode(', ', $stale).'. The store page or API may have changed.');

            return Command::FAILURE;
        }

        return Command::SUCCESS;
    }

    /**
     * The failed stores ("ios_fd", "android_mt") whose last successful read, recorded by the
     * fetcher, is missing or more than 24 hours old.
     */
    private function notReadForADay(array $failed): array
    {
        $stale = [];
        foreach ($failed as $store) {
            [$platform, $app] = explode('_', $store, 2);
            $at = DB::table('config')->where('key', "app_{$app}_version_{$platform}_fetched")->value('value');
            try {
                $old = !$at || Carbon::parse($at)->lt(now()->subDay());
            } catch (\Throwable) {
                $old = true;
            }
            if ($old) {
                $stale[] = $store;
            }
        }

        return $stale;
    }
}
