<?php

namespace Tests\Unit\Console;

use App\Console\SelfReportedFailures;
use Illuminate\Contracts\Debug\ExceptionHandler;
use Tests\TestCase;

/**
 * monitor:scheduled-outcomes sends each breach to Sentry itself, then exits 1 so the cron tab
 * shows it red. The scheduler turned that exit into a second report of its own, "Scheduled
 * command ... failed with exit code [1]", alongside every specific one (Sentry BATCH-2V, 4,000
 * events). That second report is not sent; the scheduler's report of any other command is.
 */
class SelfReportedFailuresTest extends TestCase
{
    /** The scheduler's exception, worded exactly as Laravel's ScheduleRunCommand words it. */
    private function schedulerFailure(string $command): \Exception
    {
        return new \Exception("Scheduled command ['/usr/local/bin/php' 'artisan' {$command}] failed with exit code [1].");
    }

    public function test_the_monitors_exit_is_not_reported_again(): void
    {
        $handler = $this->app->make(ExceptionHandler::class);

        $this->assertTrue(SelfReportedFailures::alreadyReported($this->schedulerFailure('monitor:scheduled-outcomes')));
        $this->assertFalse($handler->shouldReport($this->schedulerFailure('monitor:scheduled-outcomes')));
    }

    public function test_another_commands_failure_is_still_reported(): void
    {
        $handler = $this->app->make(ExceptionHandler::class);

        $this->assertFalse(SelfReportedFailures::alreadyReported($this->schedulerFailure('mail:digest')));
        $this->assertTrue($handler->shouldReport($this->schedulerFailure('mail:digest')));
    }

    public function test_a_command_whose_name_only_starts_the_same_is_still_reported(): void
    {
        $this->assertFalse(SelfReportedFailures::alreadyReported($this->schedulerFailure('monitor:scheduled-outcomes-extra')));
    }

    public function test_the_monitor_run_with_an_option_is_covered_too(): void
    {
        $this->assertTrue(SelfReportedFailures::alreadyReported($this->schedulerFailure('monitor:scheduled-outcomes --only=x')));
    }

    public function test_an_exception_thrown_inside_the_monitor_is_still_reported(): void
    {
        // A crash is not a breach the monitor has already sent.
        $this->assertFalse(SelfReportedFailures::alreadyReported(new \RuntimeException('monitor:scheduled-outcomes crashed')));
    }
}
