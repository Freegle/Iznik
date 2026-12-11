<?php

namespace App\Monitoring;

use App\Console\Concerns\OnCronJobsTab;
use App\Listeners\CronJobStatusListener;
use Carbon\Carbon;
use Carbon\CarbonImmutable;
use Cron\CronExpression;
use Illuminate\Console\Scheduling\Event;
use Illuminate\Console\Scheduling\Schedule;
use Illuminate\Contracts\Foundation\Application;
use Illuminate\Support\Facades\Artisan;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Log;

/**
 * Builds what the ModTools SysAdmin Cron Jobs tab lists, from the schedule in routes/console.php
 * and the OnCronJobsTab trait on each scheduled command, plus the jobs that are not scheduled
 * commands (config/cron_tab.php). cron:publish-tab writes it to cron_job_registry, which the Go
 * API reads.
 *
 * The interval is the longest gap between two runs that would actually happen over the coming
 * week (half a year for rarer jobs), with each event's conditions (->when, ->between) checked at
 * the time of each run. So a job that runs every three hours between 8am and 10pm is allowed its
 * overnight gap, and a job whose condition is off is inactive rather than overdue.
 */
class CronTabRegistry
{
    /** The tab's sections, in the order it shows them. */
    public const CATEGORIES = [
        'System',
        'Email — Chat',
        'Email — Engagement',
        'Email — Admin',
        'Email — Bounces',
        'Email — Digests',
        'Messages — Lifecycle',
        'Messages — Index',
        'Cleanup',
        'Data',
        'Monitoring',
        'AI & Analytics',
        'Groups & Chats',
        'Locations',
        'User Management',
        'Newsfeed',
        'Stories',
        'Spam / Abuse',
        'Discourse',
        'Push',
        'Rippling',
        'Host Maintenance',
    ];

    private const WEEK_MINUTES = 8 * 24 * 60;

    // Long enough for a quarterly job to have two runs from any starting day.
    private const RARE_MINUTES = 200 * 24 * 60;

    private const MAX_RUNS = 4000;

    public function __construct(private Application $app, private Schedule $schedule) {}

    /**
     * One entry per command: command, name, description, schedule, interval_minutes, category,
     * active, position.
     *
     * @return list<array<string, mixed>>
     */
    public function build(?Carbon $from = null): array
    {
        $from = CarbonImmutable::instance($from ?? now())->startOfMinute();
        $commands = Artisan::all();

        $byCommand = [];
        foreach ($this->schedule->events() as $event) {
            $line = CronJobStatusListener::extractCommand($event->command ?? '');
            if ($line === null) {
                continue; // A closure: nothing records its runs.
            }
            $byCommand[strtok($line, ' ')][] = $event;
        }

        // Every command's runs are checked together, which is much quicker than one at a time.
        $timings = $this->timings($byCommand, $from);

        $entries = [];
        foreach ($byCommand as $name => $events) {
            $command = $commands[$name] ?? null;
            if ($command !== null && in_array(OnCronJobsTab::class, class_uses_recursive($command), true)) {
                $tab = $command->cronJobsTab();
            } else {
                // Still listed, so one command without the trait cannot hide itself or blank the
                // tab. CronTabRegistryTest fails for it; this is for one that slipped through.
                Log::warning("CronTabRegistry: scheduled command {$name} does not use OnCronJobsTab");
                $tab = [
                    'name' => $name,
                    'category' => 'System',
                    'description' => 'Not described: this command needs the OnCronJobsTab trait.',
                    'min_interval' => null,
                ];
            }
            [$interval, $active, $partial] = $timings[$name];
            $entries[] = [
                'command' => $name,
                'name' => $tab['name'],
                'description' => $tab['description'],
                'schedule' => $this->describeAll($events, $active, $partial),
                'interval_minutes' => max($interval, $tab['min_interval'] ?? 0),
                'category' => $tab['category'],
                'active' => $active,
            ];
        }

        foreach (config('cron_tab.external', []) as $job) {
            $entries[] = $job + ['active' => true];
        }

        return $this->ordered($entries);
    }

    /** Replace the registry table with the current entries. */
    public function publish(): int
    {
        $entries = $this->build();
        DB::transaction(function () use ($entries) {
            $keep = array_column($entries, 'command');
            DB::table('cron_job_registry')->whereNotIn('command', $keep)->delete();
            foreach ($entries as $entry) {
                DB::table('cron_job_registry')->updateOrInsert(
                    ['command' => $entry['command']],
                    array_diff_key($entry, ['command' => true]) + ['updated_at' => now()]
                );
            }
        });

        return count($entries);
    }

    /**
     * The longest gap between real runs, whether any run happens, and whether the conditions
     * skip some runs (a time window).
     *
     * @param  list<Event>  $events
     * @return array{0: int, 1: bool, 2: bool}
     */
    public function timing(array $events, CarbonImmutable $from): array
    {
        return $this->timings([$events], $from)[0];
    }

    /**
     * timing() for several commands at once.
     *
     * @param  array<array-key, list<Event>>  $byCommand
     * @return array<array-key, array{0: int, 1: bool, 2: bool}>
     */
    private function timings(array $byCommand, CarbonImmutable $from): array
    {
        $sampled = array_map(fn (array $events) => $this->sample($events, $from), $byCommand);

        // Which commands' events are due at each time. Carbon::setTestNow() is far slower than
        // checking an event's conditions, so the clock is set once for each time rather than once
        // for each run.
        $due = [];
        foreach ($sampled as $name => $runs) {
            foreach ($runs as $i => $times) {
                foreach ($times as $at) {
                    $due[$at][] = [$name, $i];
                }
            }
        }

        $passing = [];
        $all = [];
        $skipped = [];
        $previous = Carbon::getTestNow();
        try {
            foreach ($due as $at => $events) {
                Carbon::setTestNow(Carbon::createFromTimestamp($at));
                foreach ($events as [$name, $i]) {
                    $all[$name][] = $at;
                    if ($this->passes($byCommand[$name][$i], $at)) {
                        $passing[$name][] = $at;
                    } else {
                        $skipped[$name] = true;
                    }
                }
            }
        } finally {
            Carbon::setTestNow($previous);
        }

        $timings = [];
        foreach (array_keys($byCommand) as $name) {
            $active = isset($passing[$name]);
            $gap = $this->longestGap($active ? $passing[$name] : $all[$name] ?? []);
            $timings[$name] = [$gap, $active, $active && isset($skipped[$name])];
        }

        return $timings;
    }

    /**
     * Each event's run times, as far as all of one command's events were sampled.
     *
     * @param  list<Event>  $events
     * @return list<list<int>>
     */
    private function sample(array $events, CarbonImmutable $from): array
    {
        // Every schedule of the command is sampled over the same span, and runs are counted
        // only up to where all of them were sampled, so a sparse schedule's tail cannot read as
        // a long gap in a busy one.
        foreach ([self::WEEK_MINUTES, self::RARE_MINUTES] as $horizon) {
            $sampled = array_map(fn (Event $e) => $this->runs($e, $from, $horizon), $events);
            if (array_sum(array_map(fn ($s) => count($s[0]), $sampled)) >= 2) {
                break;
            }
        }
        $cutoff = min(array_map(fn ($s) => $s[1], $sampled));

        return array_map(fn ($s) => array_values(array_filter($s[0], fn (int $at) => $at <= $cutoff)), $sampled);
    }

    /**
     * The event's run times from $from over $horizon minutes, and the time up to which they
     * were sampled (earlier than the horizon when MAX_RUNS cut a busy schedule short).
     *
     * @return array{0: list<int>, 1: int}
     */
    private function runs(Event $event, CarbonImmutable $from, int $horizon): array
    {
        $tz = $event->timezone ?: config('app.timezone');
        $cron = new CronExpression($event->expression);
        // Sampled from one horizon before $from, so the gap the job is in now counts too: a
        // quarterly job published on 31 December is between its 1 October and 1 January runs.
        $end = $from->addMinutes($horizon)->getTimestamp();
        $runs = [];
        $at = $from->subMinutes($horizon)->toDateTime();
        while (true) {
            $at = $cron->getNextRunDate($at, 0, false, $tz);
            if ($at->getTimestamp() > $end) {
                return [$runs, $end];
            }
            $runs[] = $at->getTimestamp();
            if (count($runs) >= self::MAX_RUNS) {
                return [$runs, $at->getTimestamp()];
            }
        }
    }

    /**
     * Whether the event's own conditions (->when, ->skip, ->between, ->unlessBetween) let it run
     * at that time. This follows Event::filtersPass with two differences:
     *
     * - ->between() and ->unlessBetween() capture "now" when the schedule is defined, so moving
     *   the clock does not move them. Their window is read from the condition and checked
     *   against the run time instead (timeWindowAt).
     * - ->withoutOverlapping() adds a skip for while the job's lock is held; a long-running job
     *   holds it most of the time, which would read as never running. So the check runs with a
     *   lock that is never held, and the event's own is put back after.
     *
     * The caller has set the clock to $at.
     */
    private function passes(Event $event, int $at): bool
    {
        $mutex = $event->mutex;
        $event->mutex = new NeverHeldEventMutex;
        try {
            foreach ($this->conditions($event, 'filters') as $callback) {
                if (! ($this->timeWindowAt($callback, $event, $at) ?? $this->app->call($callback))) {
                    return false;
                }
            }
            foreach ($this->conditions($event, 'rejects') as $callback) {
                if ($this->timeWindowAt($callback, $event, $at) ?? $this->app->call($callback)) {
                    return false;
                }
            }

            return true;
        } catch (\Throwable) {
            return true; // A condition that cannot be checked here is not a reason to hide the job.
        } finally {
            $event->mutex = $mutex;
        }
    }

    /** @return list<callable> */
    private function conditions(Event $event, string $property): array
    {
        $r = new \ReflectionProperty(Event::class, $property);

        return $r->getValue($event);
    }

    /**
     * For a condition made by ->between() or ->unlessBetween() (a closure holding $now,
     * $startTime and $endTime), whether $at falls in its window, worked out the way
     * Event::inTimeInterval does but for $at. Null for any other condition.
     */
    private function timeWindowAt(callable $callback, Event $event, int $at): ?bool
    {
        if (! $callback instanceof \Closure) {
            return null;
        }
        $vars = (new \ReflectionFunction($callback))->getStaticVariables();
        if (! isset($vars['now'], $vars['startTime'], $vars['endTime'])) {
            return null;
        }
        $tz = $event->timezone ?: config('app.timezone');
        $now = Carbon::createFromTimestamp($at, $tz);
        $start = $now->copy()->setTimeFrom($vars['startTime']);
        $end = $now->copy()->setTimeFrom($vars['endTime']);
        if ($end->lessThan($start)) {
            if ($start->greaterThan($now)) {
                $start->subDay();
            } else {
                $end->addDay();
            }
        }

        return $now->between($start, $end);
    }

    /** @param list<int> $times */
    private function longestGap(array $times): int
    {
        sort($times);
        $times = array_values(array_unique($times));
        if (count($times) < 2) {
            return self::RARE_MINUTES;
        }
        $gap = 0;
        for ($i = 1; $i < count($times); $i++) {
            $gap = max($gap, $times[$i] - $times[$i - 1]);
        }

        return max(1, intdiv($gap, 60));
    }

    /** @param list<Event> $events */
    private function describeAll(array $events, bool $active, bool $partial): string
    {
        $parts = [];
        foreach ($events as $event) {
            $parts[] = self::describe($event->expression, $event->timezone ?: null);
        }
        $text = implode('; ', array_values(array_unique($parts)));
        if (! $active) {
            return $text.' (switched off)';
        }

        return $partial ? $text.' (set hours only)' : $text;
    }

    /** A cron expression in words, for the common shapes; the expression itself otherwise. */
    public static function describe(string $expression, ?string $timezone = null): string
    {
        $suffix = ($timezone && $timezone !== 'UTC') ? ($timezone === 'Europe/London' ? ' UK time' : " {$timezone}") : '';
        $f = preg_split('/\s+/', trim($expression));
        if (count($f) !== 5) {
            return $expression;
        }
        [$min, $hour, $dom, $mon, $dow] = $f;
        $time = fn ($h, $m) => sprintf('%02d:%02d', (int) $h, (int) $m);
        $days = ['Sun', 'Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat', 'Sun'];

        if ($dom === '*' && $mon === '*' && $dow === '*') {
            if ($min === '*' && $hour === '*') {
                return 'Every minute';
            }
            if (preg_match('/^\*\/(\d+)$/', $min, $m) && $hour === '*') {
                return "Every {$m[1]} minutes";
            }
            if (ctype_digit($min) && $hour === '*') {
                return 'Hourly at :'.sprintf('%02d', (int) $min);
            }
            if (ctype_digit($min) && preg_match('/^\*\/(\d+)$/', $hour, $m)) {
                return "Every {$m[1]} hours at :".sprintf('%02d', (int) $min).$suffix;
            }
            if (ctype_digit($min) && preg_match('/^\d+(,\d+)*$/', $hour)) {
                $times = array_map(fn ($h) => $time($h, $min), explode(',', $hour));

                return 'Daily at '.implode(', ', $times).$suffix;
            }
        }
        if (ctype_digit($min) && ctype_digit($hour) && $dom === '*' && $mon === '*' && preg_match('/^\d$/', $dow)) {
            return "Weekly ({$days[(int) $dow]} ".$time($hour, $min).$suffix.')';
        }
        if (ctype_digit($min) && ctype_digit($hour) && ctype_digit($dom) && $mon === '*' && $dow === '*') {
            return "Monthly (day {$dom}, ".$time($hour, $min).$suffix.')';
        }

        return "Cron {$expression}".$suffix;
    }

    /** @param list<array<string, mixed>> $entries */
    private function ordered(array $entries): array
    {
        $rank = array_flip(self::CATEGORIES);
        usort($entries, fn ($a, $b) => [$rank[$a['category']] ?? 999, $a['name']] <=> [$rank[$b['category']] ?? 999, $b['name']]);
        foreach ($entries as $i => &$entry) {
            $entry['position'] = $i;
        }

        return $entries;
    }
}
