<?php

namespace Tests\Feature\Integrations;

use App\Services\WhatJobsService;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Http;
use Tests\TestCase;

class CheckWhatJobsFreshnessCommandTest extends TestCase
{
    protected function setUp(): void
    {
        parent::setUp();
        DB::table('jobs')->delete();
        DB::table('config')->where('key', WhatJobsService::GATE_CONFIG_KEY)->delete();
        config(['freegle.whatjobs.feed1' => 'https://feeds.example/whatjobs.xml.gz', 'freegle.whatjobs.max_feed_age_hours' => 48]);
    }

    private function jobPosted(string $postedAt): void
    {
        DB::statement(
            'INSERT INTO jobs (job_reference, title, url, geometry, visible, clickability, posted_at)
             VALUES (?, ?, ?, ST_GeomFromText(?, ?), 1, 0, ?)',
            ['fresh-test-'.uniqid(), 'Driver', 'https://jobs.example/1', WhatJobsService::boxPoly(53.8, -1.5, 53.9, -1.4), config('freegle.srid', config('freegle.srid')), $postedAt]
        );
    }

    public function test_a_feed_with_a_job_from_today_passes(): void
    {
        $this->jobPosted(now()->subDays(5)->toDateTimeString());
        $this->jobPosted(now()->subHours(3)->toDateTimeString());

        $this->artisan('integrations:check-whatjobs-freshness')->assertSuccessful();
    }

    public function test_a_feed_whose_newest_job_is_over_two_days_old_fails_and_says_when_whatjobs_last_changed_it(): void
    {
        $this->jobPosted(now()->subHours(60)->toDateTimeString());
        Http::fake(['feeds.example/*' => Http::response('', 200, ['Last-Modified' => 'Tue, 20 Oct 2026 00:55:23 GMT'])]);

        $this->artisan('integrations:check-whatjobs-freshness')
            ->expectsOutputToContain('Tue, 20 Oct 2026 00:55:23 GMT')
            ->assertFailed();
    }

    /** Record that the jobs table was last rebuilt from the feed WhatJobs published at $lastModified. */
    private function loadedFeed(string $lastModified): void
    {
        $key = WhatJobsService::feedStateKey(config('freegle.whatjobs.feed1'));
        DB::table('config')->updateOrInsert(
            ['key' => WhatJobsService::GATE_CONFIG_KEY],
            ['value' => json_encode([
                'feeds' => [$key => ['etag' => null, 'last_modified' => $lastModified, 'hash' => 'h']],
                'last_rebuild' => '2026-11-25 12:33:17',
            ])]
        );
    }

    public function test_a_feed_whatjobs_published_hours_ago_that_we_have_not_loaded_fails(): void
    {
        // 26 November 2026: the table still held the feed of the 25th while WhatJobs had published
        // five newer ones, and the newest job in it was only a day old, so the age check passed.
        $this->travelTo('2026-11-26 13:00:00');
        $this->jobPosted('2026-11-25 10:00:00');
        $this->loadedFeed('Wed, 25 Nov 2026 11:50:00 GMT');
        Http::fake(['feeds.example/*' => Http::response('', 200, ['Last-Modified' => 'Thu, 26 Nov 2026 03:10:00 GMT'])]);

        $this->artisan('integrations:check-whatjobs-freshness')
            ->expectsOutputToContain('Thu, 26 Nov 2026 03:10:00 GMT')
            ->expectsOutputToContain('Wed, 25 Nov 2026 11:50:00 GMT')
            ->assertFailed();
    }

    public function test_a_feed_published_since_the_last_sync_is_not_yet_late(): void
    {
        // Published after the 21:00 run, it is loaded at 04:40: up to about eight hours is normal.
        $this->travelTo('2026-11-27 04:00:00');
        $this->jobPosted('2026-11-26 20:00:00');
        $this->loadedFeed('Thu, 26 Nov 2026 20:30:00 GMT');
        Http::fake(['feeds.example/*' => Http::response('', 200, ['Last-Modified' => 'Thu, 26 Nov 2026 21:10:00 GMT'])]);

        $this->artisan('integrations:check-whatjobs-freshness')->assertSuccessful();
    }

    public function test_the_feed_we_loaded_is_still_the_latest_passes(): void
    {
        $this->travelTo('2026-11-27 04:00:00');
        $this->jobPosted('2026-11-26 10:00:00');
        $this->loadedFeed('Thu, 26 Nov 2026 11:00:00 GMT');
        Http::fake(['feeds.example/*' => Http::response('', 200, ['Last-Modified' => 'Thu, 26 Nov 2026 11:00:00 GMT'])]);

        $this->artisan('integrations:check-whatjobs-freshness')->assertSuccessful();
    }

    public function test_a_feed_without_last_modified_is_reported_not_passed_quietly(): void
    {
        $this->travelTo('2026-11-27 04:00:00');
        $this->jobPosted('2026-11-26 10:00:00');
        $this->loadedFeed('Thu, 26 Nov 2026 11:00:00 GMT');
        Http::fake(['feeds.example/*' => Http::response('', 200)]);

        $this->artisan('integrations:check-whatjobs-freshness')
            ->expectsOutputToContain('could not check it is loaded')
            ->assertSuccessful();
    }

    public function test_no_jobs_at_all_fails(): void
    {
        $this->artisan('integrations:check-whatjobs-freshness')->assertFailed();
    }

    public function test_without_a_feed_there_is_nothing_to_check(): void
    {
        config(['freegle.whatjobs.feed1' => '']);

        $this->artisan('integrations:check-whatjobs-freshness')->assertSuccessful();
    }
}
