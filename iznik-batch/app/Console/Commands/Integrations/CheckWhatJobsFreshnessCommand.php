<?php

namespace App\Console\Commands\Integrations;

use App\Services\WhatJobsService;
use Carbon\Carbon;
use Illuminate\Console\Command;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Http;
use Symfony\Component\Console\Attribute\AsCommand;
use App\Console\Concerns\OnCronJobsTab;

/**
 * Fails when the jobs table is not showing WhatJobs' current feed, so the SysAdmin Cron Jobs tab
 * goes red: the scheduler records the exit code (CronJobStatusListener) and the tab counts a
 * failed last run. Two checks:
 *
 * - The newest job is older than 48 hours. The sync's own check watches jobs.seenat, which
 *   proves the sync ran, and stays green when WhatJobs stops publishing, because the sync still
 *   rebuilds the table from the old file. On 20 October 2026 the feed stopped and nobody noticed
 *   until every job on the site looked old.
 * - WhatJobs published a newer feed than the one the table was built from, more than 9 hours
 *   ago. On 26 November 2026 the sync refused five newer feeds in a row; the table still held
 *   jobs from the day before, so the first check passed, and WhatJobs counted half our clicks as
 *   Latent (on postings they had withdrawn) and did not pay for them. The feed's Last-Modified
 *   is compared with the one the feed gate stored when the table was last rebuilt (or when a
 *   run found the content identical). Nine hours because the syncs run at 04:40 and every three
 *   hours from 09:00 to 21:00 UTC, so a feed published just after 21:00 is loaded at about 05:00.
 */
#[AsCommand(name: 'integrations:check-whatjobs-freshness')]
class CheckWhatJobsFreshnessCommand extends Command
{
    use OnCronJobsTab;

    const CRON_TAB_NAME = 'WhatJobs Feed Freshness';

    const CRON_TAB_CATEGORY = 'Data';

    const CRON_TAB_DESCRIPTION = 'Fails when the newest job from WhatJobs is more than 48 hours old: the feed has stopped updating, or the sync has stopped. Turns this tab red, so a stale feed is noticed within two days rather than when every job looks old';

    protected $signature = 'integrations:check-whatjobs-freshness';

    protected $description = 'Fail when the jobs table is not showing the current WhatJobs feed';

    public function handle(WhatJobsService $service): int
    {
        $feed = trim((string) config('freegle.whatjobs.feed1', ''));
        if ($feed === '') {
            $this->info('No WhatJobs feed configured: nothing to check.');

            return self::SUCCESS;
        }

        $newestOk = $this->newestJobIsRecent($feed);
        $loadedOk = $this->latestFeedIsLoaded($service);

        return $newestOk && $loadedOk ? self::SUCCESS : self::FAILURE;
    }

    private function newestJobIsRecent(string $feed): bool
    {
        $limitHours = (int) config('freegle.whatjobs.max_feed_age_hours', 48);
        $newest = DB::table('jobs')->max('posted_at');
        if ($newest === null) {
            $this->error('There are no WhatJobs jobs at all. The sync has never loaded the feed, or emptied it.');

            return false;
        }

        $age = Carbon::parse($newest)->diffInHours(now());
        if ($age <= $limitHours) {
            $this->info("Newest WhatJobs job was posted {$newest}, {$age} hours ago.");

            return true;
        }

        $modified = $this->feedLastModified($feed);
        $this->error(
            "The newest WhatJobs job was posted {$newest}, {$age} hours ago (limit {$limitHours}). "
            .($modified
                ? "WhatJobs last changed the feed {$modified}: if that is old too, the feed has stopped and WhatJobs need telling."
                : 'Could not ask WhatJobs when the feed last changed.')
            .' Otherwise see the integrations:sync-whatjobs cron log.'
        );

        return false;
    }

    private function latestFeedIsLoaded(WhatJobsService $service): bool
    {
        $limitHours = (int) config('freegle.whatjobs.max_unloaded_feed_hours', 9);
        $state = $service->readFeedGateState();
        $ok = true;

        foreach (array_filter([config('freegle.whatjobs.feed1'), config('freegle.whatjobs.feed2')]) as $url) {
            $loaded = $state['feeds'][WhatJobsService::feedStateKey($url)]['last_modified'] ?? null;
            if (! $loaded) {
                // Nothing recorded yet for this feed: the next rebuild records it.
                continue;
            }

            $published = $this->feedLastModified($url);
            if (! $published) {
                // Say so rather than pass quietly: without the header this check cannot work.
                $this->warn('Could not read when WhatJobs last changed a feed (no Last-Modified), so could not check it is loaded.');

                continue;
            }
            if (strtotime($published) <= strtotime($loaded)) {
                continue;
            }

            $waiting = (int) floor((now()->timestamp - strtotime($published)) / 3600);
            if ($waiting < $limitHours) {
                continue;
            }

            $ok = false;
            $this->error("WhatJobs published a new feed {$published}, {$waiting} hours ago, and the jobs table has not loaded it.");
            $this->error(
                "It still holds the feed of {$loaded}, last rebuilt ".($state['last_rebuild'] ?? 'at an unknown time').'. '
                .'WhatJobs do not pay for clicks on postings that have left their feed. '
                .'See the integrations:sync-whatjobs cron log for a refused or failed rebuild.'
            );
        }

        return $ok;
    }

    /** When WhatJobs last changed the feed file, from its Last-Modified header. */
    private function feedLastModified(string $url): ?string
    {
        try {
            $response = Http::timeout(30)->head($url);

            return $response->successful() ? ($response->header('Last-Modified') ?: null) : null;
        } catch (\Throwable) {
            return null;
        }
    }
}
