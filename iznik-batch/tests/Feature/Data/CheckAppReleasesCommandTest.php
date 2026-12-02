<?php

namespace Tests\Feature\Data;

use Illuminate\Support\Facades\DB;
use Tests\TestCase;

class CheckAppReleasesCommandTest extends TestCase
{
    // The four store releases data:fetch-app-versions records: Freegle and ModTools, iOS and Android.
    private const KEYS = [
        'app_fd_version_ios_date',
        'app_fd_version_android_date',
        'app_mt_version_ios_date',
        'app_mt_version_android_date',
    ];

    protected function setUp(): void
    {
        parent::setUp();
        DB::table('config')->whereIn('key', self::KEYS)->delete();
        config(['freegle.app_release.max_age_days' => 14]);
    }

    private function released(string $key, string $date): void
    {
        DB::table('config')->updateOrInsert(['key' => $key], ['value' => $date]);
    }

    /** Every store release recent, in the formats the fetcher writes: ISO for iOS, "Nov 4, 2026" for Android. */
    private function allRecent(): void
    {
        $this->released('app_fd_version_ios_date', now()->subDays(3)->toIso8601ZuluString());
        $this->released('app_fd_version_android_date', now()->subDays(3)->format('M j, Y'));
        $this->released('app_mt_version_ios_date', now()->subDays(6)->toIso8601ZuluString());
        $this->released('app_mt_version_android_date', now()->subDays(6)->format('M j, Y'));
    }

    public function test_recent_releases_on_every_store_pass(): void
    {
        $this->allRecent();

        $this->artisan('data:check-app-releases')->assertSuccessful();
    }

    public function test_an_ios_release_older_than_the_limit_fails_and_names_it(): void
    {
        $this->allRecent();
        $this->released('app_fd_version_ios_date', now()->subDays(28)->toIso8601ZuluString());

        $this->artisan('data:check-app-releases')
            ->expectsOutputToContain('Freegle iOS')
            ->assertFailed();
    }

    public function test_an_android_release_older_than_the_limit_fails_and_names_it(): void
    {
        $this->allRecent();
        $this->released('app_mt_version_android_date', now()->subDays(20)->format('M j, Y'));

        $this->artisan('data:check-app-releases')
            ->expectsOutputToContain('ModTools Android')
            ->assertFailed();
    }

    public function test_a_store_with_no_recorded_release_fails(): void
    {
        $this->allRecent();
        DB::table('config')->where('key', 'app_fd_version_android_date')->delete();

        $this->artisan('data:check-app-releases')
            ->expectsOutputToContain('Freegle Android')
            ->assertFailed();
    }

    public function test_a_date_that_cannot_be_read_fails(): void
    {
        $this->allRecent();
        $this->released('app_mt_version_ios_date', 'not a date');

        $this->artisan('data:check-app-releases')
            ->expectsOutputToContain('ModTools iOS')
            ->assertFailed();
    }

    public function test_exactly_at_the_limit_still_passes(): void
    {
        $this->allRecent();
        $this->released('app_fd_version_ios_date', now()->subDays(14)->addHour()->toIso8601ZuluString());

        $this->artisan('data:check-app-releases')->assertSuccessful();
    }
}
