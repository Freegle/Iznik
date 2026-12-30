<?php

namespace App\Console\Commands\Ux;

use App\Console\Concerns\OnCronJobsTab;
use App\Services\LokiService;
use App\Services\Ux\UxRollupService;
use App\Services\Ux\WeeklyReportText;
use Carbon\Carbon;
use Illuminate\Console\Command;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Mail;
use Illuminate\Support\Facades\Schema;
use Symfony\Component\Console\Attribute\AsCommand;

/**
 * Mondays: mail the five week-on-week changes in getting through a form, clicks that did nothing and
 * second thoughts that are least likely to be chance, from the ux_* rollup tables, so a person knows
 * where to look and what to look at. Nothing acts on it.
 *
 * This works out what changed. App\Services\Ux\WeeklyReportText puts it into words.
 *
 * The mail gives shares and relative changes, never counts. How many people came is set by things
 * outside the site (the weather, a news story, a scraper), so a count on its own says nothing about
 * the site; a share does.
 *
 * - A share is over people, not events: a person is counted once a day, by member id or else by
 *   address (the people_* columns the rollup writes). A week rolled up before those columns existed
 *   is compared in events, and the mail says so.
 * - When only the arrivals at a form step moved, on some device, that is probably traffic and not the
 *   page. It is listed apart, in one line, and left out of the comparison.
 * - Each change is compared device by device, only on devices with enough people in both weeks, and
 *   ranked by how unlikely it is to be chance (a two-proportion z score), which the mail does not
 *   print. A difference that small samples would throw up by chance (z under MIN_Z) is not listed.
 *   The same test, per device, says which devices got better, which worse, and which did not change.
 * - A click change that Loki says two people made most of is listed apart, not in the five.
 * - When what the site recorded was far from usual (health ratio outside 0.7 to 1.3), the mail warns of it
 *   before the changes.
 * - A form step links to its funnel on the UX tab for the same week; the mail ends with a link to
 *   the tab for the week.
 *
 * A table is only compared when BOTH weeks have a full seven rollup days.
 *
 * Nothing is sent when the tables hold no rows for either week.
 */
#[AsCommand(name: 'ux:weekly-report')]
class WeeklyReportCommand extends Command
{
    use OnCronJobsTab;

    const CRON_TAB_NAME = 'UX Weekly Report';

    const CRON_TAB_CATEGORY = 'AI & Analytics';

    protected $signature = 'ux:weekly-report';

    protected $description = 'Mail the five clearest week-on-week UX changes to geeks@';

    /** A step or component needs at least this many people (or events) in BOTH weeks, on the devices compared. */
    private const MIN_EVENTS = 50;

    /** A device is compared only with at least this many in both weeks. */
    private const MIN_DEVICE_EVENTS = 20;

    private const TOP = 5;

    /** At most this many click changes are looked up in Loki, to find five not made by two people. */
    private const MAX_LOOKUPS = 10;

    private const WEEK_DAYS = 7;

    /** A device class whose weekly clicks moved by this factor either way, from at least SOURCE_MIN. */
    private const SOURCE_FACTOR = 1.5;

    private const SOURCE_MIN = 1000;

    /** Two people making at least this share of the clicks are named as the reason. */
    private const FEW_PEOPLE_SHARE = 0.5;

    /**
     * Arrivals that moved by this factor either way, while the people finishing stayed within STEADY
     * (a tenth), are traffic. The band is narrow on purpose: wider, and a real fall in the people
     * finishing would be filed as traffic and never compared.
     */
    private const TRAFFIC_FACTOR = 1.5;

    private const STEADY = 1.1;

    /**
     * A change is listed only when its z score is at least this: about one chance in twenty of a
     * difference this big when nothing changed. Below it the week's difference is noise. A device
     * under it is "no real change".
     */
    private const MIN_Z = 2.0;

    /** The columns that count people, per table: [base, hits]. */
    private const PEOPLE = [
        'ux_flow_daily' => ['people_entered', 'people_completed'],
        'ux_component_daily' => ['people', 'people_trouble'],
    ];

    private const NAME = '/^[A-Za-z0-9_-]*$/';

    /** Loki would not count the people: more than its 500-series cap. */
    private const TOO_MANY = 'too many';

    public function handle(LokiService $loki, WeeklyReportText $text): int
    {
        $today = Carbon::now('UTC')->startOfDay();
        $cur = [$today->copy()->subDays(7)->toDateString(), $today->copy()->subDay()->toDateString()];
        $prev = [$today->copy()->subDays(14)->toDateString(), $today->copy()->subDays(8)->toDateString()];

        $unhealthy = DB::table('ux_telemetry_health_daily')
            ->whereBetween('date', $cur)
            ->where(fn ($q) => $q->where('ratio', '<', 0.7)->orWhere('ratio', '>', 1.3))
            ->orderBy('date')->orderBy('metric')->get()
            // An event metric's alarm is only believed once it has a like-for-like baseline.
            ->filter(fn ($h) => UxRollupService::healthAlarmTrusted($h->metric, (string) $h->date))
            ->values();

        $notCompared = [];
        $inEvents = [];
        $changes = [];
        $sources = [
            'ux_flow_daily' => 'conversionChanges',
            'ux_component_daily' => 'frictionChanges',
            'ux_regret_daily' => 'regretChanges',
        ];
        foreach ($sources as $table => $method) {
            $days = [$this->rollupDays($table, $cur), $this->rollupDays($table, $prev)];
            if ($days[0] < self::WEEK_DAYS || $days[1] < self::WEEK_DAYS) {
                if ($days[0] > 0 || $days[1] > 0) {
                    $notCompared[$table] = $days;
                }

                continue;
            }
            $people = $this->countsPeople($table, [$prev[0], $cur[1]]);
            if (isset(self::PEOPLE[$table]) && ! $people) {
                $inEvents[] = $table;
            }
            $changes = array_merge($changes, $this->$method($cur, $prev, $people));
        }

        $anyRows = DB::table('ux_flow_daily')->whereBetween('date', [$prev[0], $cur[1]])->exists()
            || DB::table('ux_component_daily')->whereBetween('date', [$prev[0], $cur[1]])->exists()
            || DB::table('ux_regret_daily')->whereBetween('date', [$prev[0], $cur[1]])->exists()
            || DB::table('ux_telemetry_health_daily')->whereBetween('date', [$prev[0], $cur[1]])->exists();
        if (! $anyRows) {
            $this->info('No UX rollup rows for the last two weeks; nothing to report.');

            return self::SUCCESS;
        }

        // Traffic is told apart before ranking, so a flood of arrivals cannot take a place in the five.
        $traffic = [];
        foreach ($changes as $c) {
            foreach ($c['traffic'] as $t) {
                $traffic[] = [$c, $t];
            }
        }
        // The biggest moves first.
        usort($traffic, fn ($a, $b) => abs(log($b[1]['base'])) <=> abs(log($a[1]['base'])));
        $changes = array_values(array_filter($changes, fn ($c) => $c['compared'] && abs($c['z']) >= self::MIN_Z));
        usort($changes, fn ($a, $b) => [abs($b['z']), abs($b['delta'])] <=> [abs($a['z']), abs($a['delta'])]);

        // A click change that two people made is theirs, not everyone's: it is listed apart and the next
        // change takes its place.
        $top = [];
        $fewPeople = [];
        $lookups = 0;
        $notLookedUp = 0;
        foreach ($changes as $c) {
            if (count($top) >= self::TOP) {
                break;
            }
            if ($c['kind'] === 'friction') {
                if ($lookups >= self::MAX_LOOKUPS) {
                    $notLookedUp++;

                    continue;
                }
                $lookups++;
                $c['detail'] = $this->frictionDetail($loki, $c['page'], $c['component'], $today);
                if (($few = $text->fewPeople($c['detail'], self::FEW_PEOPLE_SHARE)) !== null) {
                    $fewPeople[] = $c + ['few' => $few];

                    continue;
                }
            }
            $top[] = $c;
        }

        $to = config('freegle.ux.report_to') ?: config('freegle.geeks_addr', 'geeks@ilovefreegle.org');
        $body = $text->body([
            'cur' => $cur, 'changes' => $top, 'unhealthy' => $unhealthy, 'shifts' => $this->sourceShifts($cur, $prev),
            'traffic' => $traffic, 'fewPeople' => $fewPeople, 'notLookedUp' => $notLookedUp,
            'inEvents' => $inEvents, 'notCompared' => $notCompared,
        ]);
        $subject = $text->subject($top, $cur);
        Mail::raw($body, function ($message) use ($to, $subject) {
            $message->to($to)->subject($subject);
        });

        $this->info(sprintf('UX report emailed: %d telemetry problem(s), %d change(s).', count($unhealthy), count($top)));

        return self::SUCCESS;
    }

    /** Distinct days in the range that have a row in the rollup table. */
    private function rollupDays(string $table, array $range): int
    {
        return (int) DB::table($table)->whereBetween('date', $range)->distinct()->count('date');
    }

    /** Whether every row of the table in the range has its people counts, so the weeks compare in people. */
    private function countsPeople(string $table, array $range): bool
    {
        if (! isset(self::PEOPLE[$table])) {
            return false;
        }
        [$base] = self::PEOPLE[$table];

        return Schema::hasColumn($table, $base)
            && ! DB::table($table)->whereBetween('date', $range)->whereNull($base)->exists();
    }

    /**
     * Device classes whose clicks moved by half or more between the weeks, from at least SOURCE_MIN.
     *
     * @return array<int, array{device: string, moved: int, ratio: ?float, change: string}>
     */
    private function sourceShifts(array $cur, array $prev): array
    {
        $clicks = function (array $range): array {
            $out = [];
            foreach (DB::table('ux_component_daily')->whereBetween('date', $range)->get(['device_class', 'clicks']) as $r) {
                $device = (string) ($r->device_class ?? '');
                $out[$device] = ($out[$device] ?? 0) + (int) $r->clicks;
            }

            return $out;
        };
        $now = $clicks($cur);
        $before = $clicks($prev);

        $out = [];
        foreach (array_unique(array_merge(array_keys($now), array_keys($before))) as $device) {
            $a = $before[$device] ?? 0;
            $b = $now[$device] ?? 0;
            if ($device === '' || max($a, $b) < self::SOURCE_MIN) {
                continue;
            }
            if ($b >= $a * self::SOURCE_FACTOR || $a >= $b * self::SOURCE_FACTOR) {
                $out[] = ['device' => (string) $device, 'moved' => abs($b - $a), 'ratio' => $a > 0 ? $b / $a : null, 'change' => match (true) {
                    $a < self::SOURCE_MIN / 10 => 'started',
                    $b < self::SOURCE_MIN / 10 => 'stopped',
                    default => 'moved',
                }];
            }
        }
        usort($out, fn ($x, $y) => $y['moved'] <=> $x['moved']);

        return $out;
    }

    /** The two-proportion z score of $h of $n against $bh of $bn. */
    private function z(float $h, float $n, float $bh, float $bn): float
    {
        $pooled = ($h + $bh) / ($n + $bn);
        $se = sqrt(max(0.0, $pooled * (1 - $pooled) * (1 / $n + 1 / $bn)));

        return $se > 0 ? ($h / $n - $bh / $bn) / $se : 0.0;
    }

    /**
     * One change, compared device by device. $now and $before map a device to [base, hits]: the people
     * who arrived and the people who finished (or clicked, and had trouble). Only devices with
     * MIN_DEVICE_EVENTS in both weeks are compared.
     *
     * With $arrivals (a funnel step, where the base is people arriving at a page), a device whose base
     * moved by TRAFFIC_FACTOR while its hits stayed within STEADY is traffic: more (or fewer) people
     * arrived and the same number finished. It is returned apart and not compared. Clicks get no such
     * rule: a scraper does not click, and the same trouble among more clicks is a change in the rate.
     *
     * rateBefore is last week's rate at this week's mix of devices, so a shift between devices does not
     * read as a change. z is the two-proportion z score of the two rates. Each device has its own, and is
     * 'sure' when that is at least MIN_Z.
     *
     * @return array{compared: bool, rateBefore: float, rateNow: float, base: float, hits: float, z: float, devices: array, traffic: array, new: array}
     */
    private function compare(array $now, array $before, bool $arrivals = false): array
    {
        $count = 0;
        $countBefore = 0;
        $hits = 0;
        $hitsBefore = 0;
        $expected = 0.0;
        $devices = [];
        $traffic = [];
        $new = [];
        foreach ($now as $device => [$n, $h]) {
            [$bn, $bh] = $before[$device] ?? [0, 0];
            // Arrivals are told apart by address and finishers by member id, so several members behind
            // one address can finish more often than they "arrived". Nobody finishes without arriving.
            $h = min($h, $n);
            $bh = min($bh, $bn);
            if ($bn < self::MIN_DEVICE_EVENTS || $n < self::MIN_DEVICE_EVENTS) {
                if ($bn === 0 && $n >= self::MIN_DEVICE_EVENTS) {
                    $new[] = (string) $device;
                }

                continue;
            }
            $baseMoved = $n >= $bn * self::TRAFFIC_FACTOR || $bn >= $n * self::TRAFFIC_FACTOR;
            $hitsSteady = $bh > 0 && $h <= $bh * self::STEADY && $bh <= $h * self::STEADY;
            if ($arrivals && $baseMoved && $hitsSteady && min($n, $bn) >= self::MIN_EVENTS) {
                $traffic[] = ['device' => (string) $device, 'base' => $n / $bn, 'hits' => $h / $bh];

                continue;
            }
            $count += $n;
            $countBefore += $bn;
            $hits += $h;
            $hitsBefore += $bh;
            $expected += $n * ($bh / $bn);
            $devices[] = ['device' => (string) $device, 'rateNow' => $h / $n, 'rateBefore' => $bh / $bn,
                'sure' => abs($this->z($h, $n, $bh, $bn)) >= self::MIN_Z];
        }
        $none = ['compared' => false, 'rateBefore' => 0.0, 'rateNow' => 0.0, 'base' => 1.0, 'hits' => null, 'z' => 0.0,
            'devices' => [], 'traffic' => $traffic, 'new' => $new];
        if ($count < self::MIN_EVENTS || $countBefore < self::MIN_EVENTS) {
            return $none;
        }

        $rateNow = $hits / $count;
        $rateBefore = $expected / $count;
        $pooled = ($hits + $rateBefore * $countBefore) / ($count + $countBefore);
        $se = sqrt(max(0.0, $pooled * (1 - $pooled) * (1 / $count + 1 / $countBefore)));

        return [
            'compared' => true, 'rateBefore' => $rateBefore, 'rateNow' => $rateNow,
            'base' => $count / $countBefore, 'hits' => $hitsBefore > 0 ? $hits / $hitsBefore : null,
            'z' => $se > 0 ? ($rateNow - $rateBefore) / $se : 0.0,
            'devices' => $devices, 'traffic' => $traffic, 'new' => $new,
        ];
    }

    /**
     * @param  callable(object): array  $key  row => [key, device, base, hits]
     * @return array<string, array<string, array{0: int, 1: int}>>
     */
    private function byKeyAndDevice(iterable $rows, callable $key): array
    {
        $out = [];
        foreach ($rows as $r) {
            [$k, $device, $n, $h] = $key($r);
            $device = (string) ($device ?? '');
            $out[$k][$device] ??= [0, 0];
            $out[$k][$device][0] += $n;
            $out[$k][$device][1] += $h;
        }

        return $out;
    }

    /** Every key's comparison that has something to say: a change to rank, or traffic to name. */
    private function changes(array $now, array $before, callable $describe, bool $arrivals = false): array
    {
        $out = [];
        foreach ($now as $key => $devices) {
            $c = $this->compare($devices, $before[$key] ?? [], $arrivals);
            if (! $c['compared'] && ! $c['traffic']) {
                continue;
            }
            $out[] = $c + ['key' => $key, 'delta' => $c['rateNow'] - $c['rateBefore']] + $describe((string) $key);
        }

        return $out;
    }

    /**
     * Each kind of change says what it is called ('name'), whether its share is over people and not events
     * ('people') and whether a higher share is better ('higherIsBetter'). WeeklyReportText does the wording.
     */
    private function conversionChanges(array $cur, array $prev, bool $people): array
    {
        // In events a step is completed once per visit, so the rate is over visits, not first visits.
        $read = fn (array $range) => $this->byKeyAndDevice(
            DB::table('ux_flow_daily')->whereBetween('date', $range)->get(),
            fn ($r) => $people
                ? [$r->flow.'/'.$r->step, $r->device_class, (int) $r->people_entered, (int) $r->people_completed]
                : [$r->flow.'/'.$r->step, $r->device_class, (int) $r->entered + (int) $r->reentered, (int) $r->completed]
        );

        return $this->changes($read($cur), $read($prev), function (string $key) use ($people) {
            [$flow, $step] = explode('/', $key, 2);

            return [
                'kind' => 'conversion',
                'name' => WeeklyReportText::stepTitle($flow, $step),
                'people' => $people,
                'higherIsBetter' => true,
                'link' => ['ux_section' => 'funnels', 'ux_flow' => $flow, 'ux_step' => $step],
            ];
        }, true);
    }

    private function frictionChanges(array $cur, array $prev, bool $people): array
    {
        $read = fn (array $range) => $this->byKeyAndDevice(
            DB::table('ux_component_daily')->whereBetween('date', $range)->get(),
            fn ($r) => $people
                ? [$r->page.' / '.$r->component, $r->device_class, (int) $r->people, (int) $r->people_trouble]
                : [$r->page.' / '.$r->component, $r->device_class, (int) $r->clicks,
                    (int) $r->rage_clicks + (int) $r->dead_clicks + (int) $r->repeated_intent]
        );

        return $this->changes($read($cur), $read($prev), function (string $key) use ($people) {
            [$page, $component] = explode(' / ', $key, 2);

            return [
                'kind' => 'friction',
                'name' => WeeklyReportText::partTitle($page, $component),
                'people' => $people,
                'higherIsBetter' => false,
                'page' => $page, 'component' => $component,
            ];
        });
    }

    /**
     * Regret rates get the same thin-data guard as the others: a base under 50 swings wildly. The table
     * has no device and counts posts, promises and replies, not people, so a signal is compared whole.
     */
    private function regretChanges(array $cur, array $prev, bool $people): array
    {
        $read = fn (array $range) => $this->byKeyAndDevice(
            DB::table('ux_regret_daily')->whereBetween('date', $range)->get(['signal', 'count', 'base']),
            fn ($r) => [$r->signal, '', (int) $r->base, (int) $r->count]
        );

        return $this->changes($read($cur), $read($prev), fn (string $key) => [
            'kind' => 'regret', 'name' => WeeklyReportText::regretTitle($key), 'people' => false, 'higherIsBetter' => false,
        ]);
    }

    /**
     * Who made a component's clicks this week, and what the trouble clicks were on, from Loki. Each part
     * is null when Loki did not answer it. People is TOO_MANY when Loki refused to count them because more
     * than 500 sessions clicked (its series cap); then the two-person check cannot be made either.
     *
     * @return array{people: int|string|null, topTwo: ?int, total: ?int, trouble: ?int, elements: ?array}
     */
    private function frictionDetail(LokiService $loki, string $page, string $component, Carbon $end): array
    {
        $none = ['people' => null, 'topTwo' => null, 'total' => null, 'trouble' => null, 'elements' => null];
        if (! preg_match(self::NAME, $page) || ! preg_match(self::NAME, $component)) {
            return $none;
        }
        $sel = '{app="freegle", source="client", event_type="interaction"}';
        $line = $component !== '' ? ' |= "'.$component.'"' : '';
        $clicks = $sel.$line.' | json page_route, component, interaction_type, session_id, interactive, rage, repeat_no_api, tag, label'
            .' | interaction_type="click" | page_route="'.$page.'" | component="'.$component.'"';
        $troubled = $clicks.' | interactive="false" or rage="true" or repeat_no_api="true"';

        // Evaluated once, at midnight at the end of the week. Loki rounds the start of a range query down to
        // a multiple of its step, so a 7-day step would land on a Thursday and read the wrong week.
        $run = function (string $logql) use ($loki, $end) {
            $series = $loki->queryMetricRange($logql, $end, $end, 86400);
            if ($series === null) {
                return $loki->lastMetricStatus === 400 && preg_match('/maximum (number )?of series/i', (string) $loki->lastMetricError)
                    ? self::TOO_MANY : null;
            }
            $out = [];
            foreach ($series as $s) {
                if ($s['points']) {
                    $out[] = [$s['labels'], (float) end($s['points'])];
                }
            }

            return $out;
        };
        $sum = fn ($r) => is_array($r) ? (int) array_sum(array_column($r, 1)) : null;

        $people = $run("count(sum by (session_id) (count_over_time($clicks [7d])))");
        $top = $people === self::TOO_MANY ? null : $run("topk(2, sum by (session_id) (count_over_time($clicks [7d])))");
        $total = $run("sum(count_over_time($clicks [7d]))");
        $trouble = $run("sum(count_over_time($troubled [7d]))");
        $elements = $run("topk(3, sum by (tag, label) (count_over_time($troubled [7d])))");
        if (is_array($elements)) {
            usort($elements, fn ($a, $b) => $b[1] <=> $a[1]);
            $elements = array_map(fn ($e) => [$e[0], (int) $e[1]], $elements);
        } else {
            $elements = null;
        }

        return [
            'people' => $people === self::TOO_MANY ? self::TOO_MANY : $sum($people),
            'topTwo' => $sum($top),
            'total' => $sum($total),
            'trouble' => is_array($trouble) ? $sum($trouble) : null,
            'elements' => $elements,
        ];
    }
}
