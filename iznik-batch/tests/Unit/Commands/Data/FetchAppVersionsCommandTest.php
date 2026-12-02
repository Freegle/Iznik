<?php

namespace Tests\Unit\Commands\Data;

use App\Services\AppVersionFetcherService;
use Illuminate\Console\Command;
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

    public function test_a_store_that_cannot_be_read_fails_the_run(): void
    {
        // The old date stays in config when a store cannot be read, so the run must fail on its
        // own row; otherwise the stale date reads as a stalled release in data:check-app-releases.
        $service = $this->createMock(AppVersionFetcherService::class);
        $service->method('fetchAll')->willReturn([
            'fetched' => ['ios_fd', 'ios_mt', 'android_mt'],
            'failed' => ['android_fd'],
            'writes' => [],
        ]);
        $this->app->instance(AppVersionFetcherService::class, $service);

        $this->artisan('data:fetch-app-versions --dry-run')
            ->expectsOutputToContain('android_fd')
            ->assertExitCode(Command::FAILURE);
    }
}
