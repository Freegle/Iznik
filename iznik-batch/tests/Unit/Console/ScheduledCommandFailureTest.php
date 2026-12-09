<?php

namespace Tests\Unit\Console;

use App\Console\ScheduledCommandFailure;
use Sentry\Event;
use Sentry\EventHint;
use Tests\TestCase;

/**
 * The scheduler reports every failed command with the same exception from the same place, so Sentry put all of
 * them in one issue (BATCH-2V) and a real failure hid inside it. Each command now gets an issue of its own.
 */
class ScheduledCommandFailureTest extends TestCase
{
    /** The scheduler's exception, worded exactly as Laravel's ScheduleRunCommand words it. */
    private function schedulerFailure(string $command): \Exception
    {
        return new \Exception("Scheduled command [{$command}] failed with exit code [1].");
    }

    private function fingerprintFor(\Throwable $e): array
    {
        $event = ScheduledCommandFailure::beforeSend(Event::createEvent(), EventHint::fromArray(['exception' => $e]));

        return $event->getFingerprint();
    }

    public function test_the_command_is_read_from_the_schedulers_report(): void
    {
        $this->assertSame('data:check-app-releases',
            ScheduledCommandFailure::commandOf($this->schedulerFailure("'/usr/local/bin/php' 'artisan' data:check-app-releases")));
        $this->assertSame('monitor:scheduled-outcomes',
            ScheduledCommandFailure::commandOf($this->schedulerFailure("'/usr/local/bin/php' 'artisan' monitor:scheduled-outcomes --only=x")));
        $this->assertSame('/usr/bin/some-script --flag',
            ScheduledCommandFailure::commandOf($this->schedulerFailure('/usr/bin/some-script --flag')), 'a command that is not artisan is named whole');
    }

    public function test_anything_else_is_not_a_scheduler_report(): void
    {
        $this->assertNull(ScheduledCommandFailure::commandOf(new \RuntimeException("Scheduled command ['artisan' x] failed with exit code [1].")));
        $this->assertNull(ScheduledCommandFailure::commandOf(new \Exception('data:check-app-releases crashed')));
    }

    public function test_each_failing_command_gets_its_own_issue(): void
    {
        $releases = $this->fingerprintFor($this->schedulerFailure("'/usr/local/bin/php' 'artisan' data:check-app-releases"));
        $digest = $this->fingerprintFor($this->schedulerFailure("'/usr/local/bin/php' 'artisan' mail:digest"));

        $this->assertSame(['scheduled-command-failed', 'data:check-app-releases'], $releases);
        $this->assertSame(['scheduled-command-failed', 'mail:digest'], $digest);
    }

    public function test_other_events_keep_sentrys_own_grouping(): void
    {
        $this->assertSame([], $this->fingerprintFor(new \RuntimeException('something else')));
        $this->assertSame([], ScheduledCommandFailure::beforeSend(Event::createEvent())->getFingerprint());
    }

    public function test_sentry_is_configured_to_use_it(): void
    {
        $this->assertSame([ScheduledCommandFailure::class, 'beforeSend'], config('sentry.before_send'));

        // The client the SDK built from that config runs it.
        $beforeSend = app('sentry')->getClient()->getOptions()->getBeforeSendCallback();
        $event = $beforeSend(Event::createEvent(), EventHint::fromArray([
            'exception' => $this->schedulerFailure("'/usr/local/bin/php' 'artisan' data:check-app-releases"),
        ]));
        $this->assertSame(['scheduled-command-failed', 'data:check-app-releases'], $event->getFingerprint());
    }
}
