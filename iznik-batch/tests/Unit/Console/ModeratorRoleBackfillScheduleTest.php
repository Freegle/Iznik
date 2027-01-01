<?php

namespace Tests\Unit\Console;

use Illuminate\Console\Scheduling\Schedule;
use Illuminate\Support\Facades\Facade;
use Tests\TestCase;

/**
 * The Go API puts the Moderator system role right whenever a membership goes, but a role left
 * behind by any other path would otherwise stay for good. The backfill tidies those up daily.
 */
class ModeratorRoleBackfillScheduleTest extends TestCase
{
    public function test_backfill_runs_daily_outside_the_backup_drain(): void
    {
        config([
            'freegle.schedule.profile' => 'full',
            'freegle.schedule.overlay' => null,
        ]);

        $schedule = new Schedule();
        $this->app->instance(Schedule::class, $schedule);
        Facade::clearResolvedInstances();

        require base_path('routes/console.php');

        $found = null;
        foreach ($schedule->events() as $event) {
            if (str_contains((string) $event->command, 'users:backfill-moderator-roles')) {
                $found = $event;
            }
        }

        $this->assertNotNull($found, 'users:backfill-moderator-roles is not scheduled');

        $parts = preg_split('/\s+/', trim($found->expression));
        $this->assertSame('*', $parts[2]);
        $this->assertSame('*', $parts[3]);
        $this->assertSame('*', $parts[4]);

        $at = (int) $parts[1] * 60 + (int) $parts[0];
        [$drainHour, $drainMinute] = array_map('intval', explode(':', (string) config('freegle.backup.drain.start')));
        $drainStart = $drainHour * 60 + $drainMinute;
        $drainEnd = $drainStart + (int) config('freegle.backup.drain.minutes');
        $this->assertTrue($at < $drainStart || $at >= $drainEnd, 'inside the drain window it would be skipped');
    }
}
