<?php

namespace Tests\Feature\Monitoring;

use App\Console\Concerns\OnCronJobsTab;
use App\Monitoring\CronTabRegistry;
use Carbon\CarbonImmutable;
use Illuminate\Console\Scheduling\EventMutex;
use Illuminate\Console\Scheduling\Schedule;
use Illuminate\Support\Facades\Artisan;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Log;
use Tests\TestCase;

class CronTabRegistryTest extends TestCase
{
    private function registry(?Schedule $schedule = null): CronTabRegistry
    {
        return new CronTabRegistry($this->app, $schedule ?? $this->app->make(Schedule::class));
    }

    /** @return array<string, array<string, mixed>> the real registry, keyed by command */
    private function entries(): array
    {
        return array_column($this->registry()->build(), null, 'command');
    }

    public function test_every_scheduled_command_is_on_the_tab_with_a_known_category(): void
    {
        $entries = $this->entries();

        $this->assertGreaterThan(150, count($entries));
        foreach ($entries as $command => $entry) {
            $this->assertNotSame('', trim($entry['name']), "{$command} has no name");
            $this->assertNotSame('', trim($entry['description']), "{$command} has no description");
            $this->assertNotSame('', trim($entry['schedule']), "{$command} has no schedule");
            $this->assertGreaterThan(0, $entry['interval_minutes'], "{$command} has no interval");
            $this->assertContains($entry['category'], CronTabRegistry::CATEGORIES, "{$command} has an unknown category");
        }
    }

    public function test_every_command_the_schedule_file_names_uses_the_trait(): void
    {
        // Read from the file, not the live schedule, so commands scheduled only when a feature
        // is switched on (mail:relay-logs:ingest, firstreply:engage) are checked here too.
        // Commented-out schedule lines (retired jobs) are left out.
        $lines = file(base_path('routes/console.php'), FILE_IGNORE_NEW_LINES);
        $source = implode("\n", array_filter($lines, fn ($l) => ! preg_match('#^\s*(//|\*|/\*)#', $l)));
        preg_match_all('/Schedule::command\(\s*[\'"]([a-z0-9][a-z0-9:_-]*)/', $source, $m);
        $names = array_values(array_unique($m[1]));
        $this->assertGreaterThan(150, count($names));

        $commands = Artisan::all();
        foreach ($names as $name) {
            $this->assertArrayHasKey($name, $commands, "{$name} is scheduled but is not a command");
            $this->assertContains(
                OnCronJobsTab::class,
                class_uses_recursive($commands[$name]),
                "{$name} is scheduled but does not use OnCronJobsTab, so the Cron Jobs tab would not describe it"
            );
            $this->assertContains($commands[$name]->cronJobsTab()['category'], CronTabRegistry::CATEGORIES, "{$name} has an unknown category");
        }
    }

    public function test_a_scheduled_command_without_the_trait_is_still_listed(): void
    {
        // One command without the trait must not blank the tab or hide itself.
        Log::spy();
        $schedule = new Schedule;
        $schedule->command('list')->daily();

        $entries = $this->registry($schedule)->build();
        $list = array_values(array_filter($entries, fn ($e) => $e['command'] === 'list'));

        $this->assertCount(1, $list);
        $this->assertStringContainsString('OnCronJobsTab', $list[0]['description']);
        Log::shouldHaveReceived('warning')->withArgs(fn ($m) => str_contains($m, 'list does not use OnCronJobsTab'));
    }

    public function test_a_quarterly_job_published_on_new_years_eve_allows_its_current_gap(): void
    {
        // 1 October to 1 January is 92 days; the runs after it are 90 and 91 apart.
        $schedule = new Schedule;
        $event = $schedule->command('mail:donations:summary')->quarterly();

        [$gap] = $this->registry($schedule)->timing([$event], CarbonImmutable::parse('2026-12-31 12:00:00'));

        $this->assertSame(92 * 24 * 60, $gap);
    }

    public function test_a_quarterly_job_is_active_whenever_it_is_published(): void
    {
        $schedule = new Schedule;
        $event = $schedule->command('mail:donations:summary')->quarterly();

        // Published the day after a quarter starts: the next two runs are three and six months on.
        [$gap, $active] = $this->registry($schedule)->timing([$event], CarbonImmutable::parse('2027-01-02 12:00:00'));

        $this->assertTrue($active);
        $this->assertGreaterThanOrEqual(89 * 24 * 60, $gap);
        $this->assertLessThanOrEqual(92 * 24 * 60, $gap);
    }

    public function test_jobs_that_are_not_scheduled_commands_are_listed(): void
    {
        $entries = $this->entries();

        $this->assertSame(10080, $entries['deploy:green-master']['interval_minutes']);
        $this->assertSame('System', $entries['deploy:green-master']['category']);
        foreach (['lb', 'db', 'mail', 'docker', 'arbitrator', 'reach', 'rollout'] as $slot) {
            $this->assertArrayHasKey("freegle-maint {$slot}", $entries);
        }
        foreach (['db1', 'db2', 'db3', 'bulk2', 'ha', 'docker'] as $host) {
            $this->assertSame('Host Maintenance', $entries["host-patch {$host}"]['category'] ?? null, "host-patch {$host}");
            $this->assertTrue($entries["host-patch {$host}"]['active']);
        }
    }

    public function test_entries_the_tab_has_always_watched_keep_their_settings(): void
    {
        $entries = $this->entries();

        // The only writer of the point cloud behind rippling reach; if it stops, nothing else notices.
        $this->assertSame(1440, $entries['users:update-approx-locs']['interval_minutes']);
        $this->assertSame('User Management', $entries['users:update-approx-locs']['category']);
        $this->assertTrue($entries['users:update-approx-locs']['active']);

        $this->assertSame(1, $entries['queue:background-tasks']['interval_minutes']);
        $this->assertSame('System', $entries['queue:background-tasks']['category']);

        $this->assertSame(60, $entries['integrations:check-whatjobs-freshness']['interval_minutes']);
        $this->assertTrue($entries['integrations:check-whatjobs-freshness']['active']);

        // Long-running shards: a run does not start every minute, so the trait sets a floor.
        $this->assertSame(15, $entries['mail:digest:unified']['interval_minutes']);
    }

    public function test_a_time_window_allows_the_overnight_gap(): void
    {
        $schedule = new Schedule;
        $event = $schedule->command('mail:donations:summary')->hourly()->between('06:00', '22:00');

        [$gap, $active, $partial] = $this->registry($schedule)->timing([$event], CarbonImmutable::parse('2026-12-02 12:00:00'));

        $this->assertSame(480, $gap); // 22:00 to 06:00
        $this->assertTrue($active);
        $this->assertTrue($partial);
    }

    public function test_a_window_across_midnight_is_read_the_way_the_scheduler_reads_it(): void
    {
        $schedule = new Schedule;
        $event = $schedule->command('mail:donations:summary')->hourly()->between('22:00', '02:00');

        [$gap, $active] = $this->registry($schedule)->timing([$event], CarbonImmutable::parse('2026-12-02 12:00:00'));

        $this->assertSame(1200, $gap); // 02:00 to 22:00
        $this->assertTrue($active);
    }

    public function test_a_condition_that_is_off_makes_the_job_inactive(): void
    {
        $schedule = new Schedule;
        $event = $schedule->command('mail:donations:summary')->hourly()->when(fn () => false);

        [$gap, $active] = $this->registry($schedule)->timing([$event], CarbonImmutable::parse('2026-12-02 12:00:00'));

        $this->assertFalse($active);
        $this->assertSame(60, $gap);
    }

    public function test_a_held_overlap_lock_does_not_make_the_job_look_switched_off(): void
    {
        $held = new class implements EventMutex
        {
            public function create($event)
            {
                return false;
            }

            public function exists($event)
            {
                return true;
            }

            public function forget($event) {}
        };
        $schedule = new Schedule;
        $event = $schedule->command('mail:donations:summary')->everyMinute()->withoutOverlapping();
        $event->preventOverlapsUsing($held);

        [$gap, $active] = $this->registry($schedule)->timing([$event], CarbonImmutable::parse('2026-12-02 12:00:00'));

        $this->assertTrue($active);
        $this->assertSame(1, $gap);
        $this->assertSame($held, $event->mutex, 'the event keeps its own lock');
    }

    public function test_several_schedules_of_one_command_are_merged_over_the_same_span(): void
    {
        // A weekly run must not leave a week-long tail after a busy schedule's sample ends.
        $schedule = new Schedule;
        $busy = $schedule->command('mail:donations:summary')->everyThreeHours();
        $weekly = $schedule->command('mail:donations:summary', ['--weekly'])->weeklyOn(0, '02:30');

        [$gap] = $this->registry($schedule)->timing([$busy, $weekly], CarbonImmutable::parse('2026-12-02 12:00:00'));

        $this->assertSame(180, $gap);
    }

    public function test_cron_expressions_in_words(): void
    {
        $this->assertSame('Every minute', CronTabRegistry::describe('* * * * *'));
        $this->assertSame('Every 15 minutes', CronTabRegistry::describe('*/15 * * * *'));
        $this->assertSame('Hourly at :07', CronTabRegistry::describe('7 * * * *'));
        $this->assertSame('Every 3 hours at :00', CronTabRegistry::describe('0 */3 * * *'));
        $this->assertSame('Daily at 04:40', CronTabRegistry::describe('40 4 * * *'));
        $this->assertSame('Daily at 06:00, 18:00', CronTabRegistry::describe('0 6,18 * * *'));
        $this->assertSame('Weekly (Sun 02:30 UK time)', CronTabRegistry::describe('30 2 * * 0', 'Europe/London'));
        $this->assertSame('Monthly (day 1, 15:00)', CronTabRegistry::describe('0 15 1 * *'));
        $this->assertSame('Cron 3-53/10 * * * *', CronTabRegistry::describe('3-53/10 * * * *'));
    }

    public function test_publish_replaces_the_registry(): void
    {
        DB::table('cron_job_registry')->insert([
            'command' => 'retired:job', 'name' => 'Retired', 'description' => 'x', 'schedule' => 'x',
            'interval_minutes' => 60, 'category' => 'Data', 'active' => 1, 'position' => 0,
        ]);

        $count = $this->registry()->publish();

        $this->assertSame($count, DB::table('cron_job_registry')->count());
        $this->assertFalse(DB::table('cron_job_registry')->where('command', 'retired:job')->exists());
        $this->assertTrue(DB::table('cron_job_registry')->where('command', 'cron:publish-tab')->exists());
        $positions = DB::table('cron_job_registry')->orderBy('position')->pluck('category')->all();
        $ranks = array_map(fn ($c) => array_search($c, CronTabRegistry::CATEGORIES, true), $positions);
        $sorted = $ranks;
        sort($sorted);
        $this->assertSame($sorted, $ranks, 'rows are in the tab\'s category order');
    }

    public function test_the_publish_command_reports_the_count(): void
    {
        $this->artisan('cron:publish-tab')->expectsOutputToContain('jobs to the Cron Jobs tab')->assertSuccessful();
    }
}
