<?php

namespace Tests\Unit\Commands\Data;

use App\Services\AppVersionFetcherService;
use Illuminate\Console\Command;
use Illuminate\Support\Facades\DB;
use Tests\TestCase;

class FetchAppVersionsCommandTest extends TestCase
{
    public function test_dry_run_calls_service_without_writing(): void
    {
        $service = $this->createMock(AppVersionFetcherService::class);
        $service->expects($this->once())
            ->method('fetchAll')
            ->with(true)
            ->willReturn(['fetched' => [], 'failed' => [], 'writes' => []]);

        $this->app->instance(AppVersionFetcherService::class, $service);

        $this->artisan('data:fetch-app-versions --dry-run')
            ->expectsOutputToContain('Dry run')
            ->assertExitCode(Command::SUCCESS);
    }

    private function androidFdFails(): void
    {
        $service = $this->createMock(AppVersionFetcherService::class);
        $service->method('fetchAll')->willReturn([
            'fetched' => ['ios_fd', 'ios_mt', 'android_mt'],
            'failed' => ['android_fd'],
            'writes' => [],
        ]);
        $this->app->instance(AppVersionFetcherService::class, $service);
    }

    public function test_a_store_not_read_for_over_a_day_fails_the_run(): void
    {
        // The old date stays in config when a store cannot be read, so the run must fail on its
        // own row; otherwise the stale date reads as a stalled release in data:check-app-releases.
        DB::table('config')->updateOrInsert(['key' => 'app_fd_version_android_fetched'], ['value' => now()->subHours(30)->toIso8601ZuluString()]);
        $this->androidFdFails();

        $this->artisan('data:fetch-app-versions --dry-run')
            ->expectsOutputToContain('android_fd')
            ->assertExitCode(Command::FAILURE);
    }

    public function test_a_store_never_read_fails_the_run(): void
    {
        DB::table('config')->where('key', 'app_fd_version_android_fetched')->delete();
        $this->androidFdFails();

        $this->artisan('data:fetch-app-versions --dry-run')->assertExitCode(Command::FAILURE);
    }

    public function test_one_failed_read_of_a_store_read_recently_only_warns(): void
    {
        // A timeout or rate limit now and then must not turn the row red for six hours.
        DB::table('config')->updateOrInsert(['key' => 'app_fd_version_android_fetched'], ['value' => now()->subHours(7)->toIso8601ZuluString()]);
        $this->androidFdFails();

        $this->artisan('data:fetch-app-versions --dry-run')
            ->expectsOutputToContain('Failed: android_fd')
            ->assertExitCode(Command::SUCCESS);
    }
}
