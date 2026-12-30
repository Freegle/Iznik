<?php

namespace Tests\Feature\Ux;

use Carbon\Carbon;
use Illuminate\Console\Scheduling\Schedule;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Mail;
use Tests\Support\FakesUxLoki;
use Tests\TestCase;

/**
 * ux:weekly-report compares the last seven days with the seven before, using the rollup tables. It
 * reports shares and relative changes over people, never a count, in words a person who does not know
 * the telemetry can follow.
 */
class WeeklyReportCommandTest extends TestCase
{
    use FakesUxLoki;

    protected function setUp(): void
    {
        parent::setUp();
        // A Monday. Last week is 2026-03-02..08, the week before 2026-02-23..03-01.
        Carbon::setTestNow('2026-03-09 07:40:00');
        config()->set('freegle.ux.report_to', 'ux-test@example.org');
        config()->set('freegle.ux.health_change_points', []);
        config()->set('freegle.sites.mod', 'https://mod.example.org');
        config()->set('mail.default', 'array');
        Mail::purge('array');
        $this->fakeLoki();
        foreach (['ux_flow_daily', 'ux_component_daily', 'ux_regret_daily', 'ux_telemetry_health_daily'] as $t) {
            DB::table($t)->delete();
        }
    }

    protected function tearDown(): void
    {
        Carbon::setTestNow();
        parent::tearDown();
    }

    private function mails(): array
    {
        return Mail::mailer('array')->getSymfonyTransport()->messages()->all();
    }

    /** False for a test about weeks rolled up before people were counted: the people columns are left NULL. */
    private bool $people = true;

    /** A step's row. $people is [arrived, finished] when it differs from the event counts. */
    private function step(string $date, string $step, int $entered, int $completed, string $flow = 'give', int $reentered = 0, ?string $device = null, ?array $people = null): void
    {
        [$pe, $pc] = $people ?? [$entered, $completed];
        DB::table('ux_flow_daily')->insert([
            'date' => $date, 'flow' => $flow, 'step' => $step, 'device_class' => $device ?? '',
            'entered' => $entered, 'reentered' => $reentered, 'completed' => $completed,
            'people_entered' => $this->people ? $pe : null, 'people_completed' => $this->people ? $pc : null,
        ]);
    }

    /** A component's row. Without $people, everyone clicked once: people = clicks, people in trouble = trouble clicks. */
    private function clickRow(string $date, string $component, int $clicks, int $dead = 0, int $rage = 0, int $repeat = 0, ?string $device = null, ?array $people = null, string $page = 'browse-term'): void
    {
        [$p, $pt] = $people ?? [$clicks, $dead + $rage + $repeat];
        DB::table('ux_component_daily')->insert([
            'date' => $date, 'page' => $page, 'component' => $component, 'device_class' => $device ?? '',
            'clicks' => $clicks, 'dead_clicks' => $dead, 'rage_clicks' => $rage, 'repeated_intent' => $repeat,
            'people' => $this->people ? $p : null, 'people_trouble' => $this->people ? $pt : null,
        ]);
    }

    private function text(): string
    {
        return $this->mails()[0]->getOriginalMessage()->getTextBody();
    }

    /** One tiny row (too thin to compare) per table on each of the 14 days, so both weeks are complete. */
    private function fullWeeks(): void
    {
        for ($d = Carbon::parse('2026-02-23'); $d->lte(Carbon::parse('2026-03-08')); $d->addDay()) {
            $date = $d->toDateString();
            $this->step($date, 'filler', 1, 1, 'give');
            $this->clickRow($date, 'Filler', 1);
            DB::table('ux_regret_daily')->insert(['date' => $date, 'signal' => 'filler', 'count' => 0, 'base' => 1]);
        }
    }

    /** The mail with its dates and links taken out, so what is left can be searched for counts. */
    private function prose(): string
    {
        return preg_replace(['/https?:\/\/\S+/', '/\d{4}-\d{2}-\d{2}/'], '', $this->text());
    }

    private function assertNoCounts(): void
    {
        // Every number left is a rank ("1."), a share ("40%"), a relative change ("50% more", "11 times")
        // or a number of days. A count would be a bare number, or one followed by a noun.
        $this->assertDoesNotMatchRegularExpression('/\b\d[\d,]*(?:\.\d+)? (?:clicks|visits|people|completions|events|posts)\b/', $this->prose());
        $this->assertDoesNotMatchRegularExpression('/\b\d{1,3}(?:,\d{3})+\b/', $this->prose());
    }

    /** None of the words the old mail was written in: statistics, rollups, device keys, tags. */
    private function assertNoJargon(): void
    {
        foreach (['rollup', 'rolled up', 'events, not people', 'z score', 'mix of devices', 'app-ios', 'app-android',
            'desktop', 'div ', 'with no label', 'telemetry', 'was last week', 'No real change', 'form steps', 'things shown',
            'last week, ', 'UX weekly report'] as $word) {
            $this->assertStringNotContainsString($word, $this->prose(), $word);
        }
    }

    public function test_sends_nothing_when_there_are_no_rows(): void
    {
        $this->artisan('ux:weekly-report')->assertExitCode(0);

        $this->assertCount(0, $this->mails());
    }

    public function test_mails_the_five_clearest_changes_in_plain_names_and_ignores_thin_steps(): void
    {
        $this->fullWeeks();
        // Conversion: photos fell from 80% to 40%; details 60% -> 50%.
        $this->step('2026-02-24', 'give-photos', 1000, 800);
        $this->step('2026-03-03', 'give-photos', 1000, 400);
        $this->step('2026-02-24', 'give-details', 1000, 600);
        $this->step('2026-03-03', 'give-details', 1000, 500);
        // Too thin in the previous week: ignored however big the swing.
        $this->step('2026-02-24', 'give-tiny', 10, 10);
        $this->step('2026-03-03', 'give-tiny', 100, 0);
        // Friction: trouble on the card went from 1% to 11% of the people who clicked it.
        $this->clickRow('2026-02-24', 'PostCard', 1000, 0, 10, 0);
        $this->clickRow('2026-03-03', 'PostCard', 1000, 50, 60, 0);
        $this->clickRow('2026-03-03', 'Thin', 10, 10, 0, 0);
        $this->clickRow('2026-02-24', 'Thin', 10, 0, 0, 0);
        // Regret: withdrawn_24h 2% -> 12%.
        DB::table('ux_regret_daily')->insert(['date' => '2026-02-24', 'signal' => 'withdrawn_24h', 'count' => 20, 'base' => 1000]);
        DB::table('ux_regret_daily')->insert(['date' => '2026-03-03', 'signal' => 'withdrawn_24h', 'count' => 120, 'base' => 1000]);
        // Three more changes so there are more than five candidates.
        foreach (['a', 'b', 'c'] as $i => $s) {
            $this->step('2026-02-24', 'give-'.$s, 1000, 500);
            $this->step('2026-03-03', 'give-'.$s, 1000, 440 - 10 * $i);
        }

        $this->artisan('ux:weekly-report')->assertExitCode(0);

        $mails = $this->mails();
        $this->assertCount(1, $mails);
        $text = $mails[0]->getOriginalMessage()->getTextBody();
        $this->assertSame('ux-test@example.org', $mails[0]->getEnvelope()->getRecipients()[0]->getAddress());
        $this->assertSame('Freegle last week: 5 things got worse (2 to 8 March)', $mails[0]->getOriginalMessage()->getSubject());
        $this->assertStringStartsWith("Where people got stuck on Freegle last week (2 to 8 March), compared with the week before.\nFive things got worse.\n\nGOT WORSE\n\n1. ", $text);
        // The link opens the UX tab. A bare /sysadmin opens Housekeeping.
        $this->assertStringContainsString('https://mod.example.org/sysadmin?tab=ux', $text);
        $this->assertStringContainsString("1. Offering something: the \"give-photos\" step\n   Fewer people got through this step: 40% of those who reached it, down from 80% the week before.", $text);
        $this->assertStringContainsString("2. Browse: a post card\n   More people found that clicking it did nothing, or had to click again: 11% of those who clicked, up from 1% the week before.", $text);
        $this->assertStringContainsString("3. Posts withdrawn within a day\n   12% of posts were withdrawn within a day, up from 2% the week before.", $text);
        $this->assertStringNotContainsString('withdrawn_24h', $text);
        $this->assertStringNotContainsString('PostCard', $text);
        $this->assertStringNotContainsString('browse-term', $this->prose());
        $this->assertStringNotContainsString('give-tiny', $text);
        $this->assertStringNotContainsString('"thin" part', $text);
        // Five and only five: the smallest drifts (give-a, give-b) are left out.
        $this->assertSame(5, preg_match_all('/^\d\. /m', $text));
        $this->assertStringNotContainsString('give-a', $text);
        $this->assertStringNotContainsString('may be off', $text);
        $this->assertStringNotContainsString('GOT BETTER', $text);
        $this->assertStringNotContainsString('ALSO', $text);
        $this->assertNoCounts();
        $this->assertNoJargon();
    }

    public function test_a_rate_is_over_people_so_one_person_sending_many_events_does_not_move_it(): void
    {
        $this->fullWeeks();
        // The same 100 people arrive and 80 finish in both weeks. This week one of them is stuck in a
        // loop and enters the step 5,000 more times: in events that is 80% falling to under 2%.
        $this->step('2026-02-24', 'give-photos', 100, 80, 'give', 0, null, [100, 80]);
        $this->step('2026-03-03', 'give-photos', 100, 80, 'give', 5000, null, [100, 80]);
        // A real change, so there is something to list.
        $this->step('2026-02-24', 'give-details', 100, 60);
        $this->step('2026-03-03', 'give-details', 100, 30);

        $this->artisan('ux:weekly-report')->assertExitCode(0);

        $text = $this->text();
        $this->assertStringContainsString("1. Offering something: the \"give-details\" step\n   Fewer people got through this step: 30% of those who reached it, down from 60% the week before.", $text);
        // Nothing changed for the people on the photos step, so it is not listed at all.
        $this->assertStringNotContainsString('give-photos', $text);
        $this->assertStringNotContainsString(' 2%', $text);
    }

    public function test_arrivals_that_moved_while_the_people_finishing_did_not_are_traffic_and_are_left_out(): void
    {
        $this->fullWeeks();
        // A scraper opens the join form on desktop: fourteen times the arrivals, the same people joining.
        // Pooled with phones that would read as 45% falling to 5%.
        $this->step('2026-02-24', 'signup', 3500, 1400, 'login', 0, 'desktop');
        $this->step('2026-03-03', 'signup', 49000, 1380, 'login', 0, 'desktop');
        // On phones the form did get worse.
        $this->step('2026-02-24', 'signup', 1000, 500, 'login', 0, 'mobile');
        $this->step('2026-03-03', 'signup', 1000, 400, 'login', 0, 'mobile');

        $this->artisan('ux:weekly-report')->assertExitCode(0);

        $text = $this->text();
        $this->assertStringContainsString("ALSO\n\n- Signing up to Freegle, on computers: 14 times as many people reached this step as the week before, but about the same number got through. That is usually robots, or people from a mailing.", $text);
        // Only phones are compared.
        $this->assertStringContainsString("1. Signing up to Freegle, on the website on phones\n   Fewer people got through this step: 40% of those who reached it, down from 50% the week before.", $text);
        $this->assertStringNotContainsString('Computers: ', $text);
        // The changes come first; what was left out after them.
        $this->assertLessThan(strpos($text, 'usually robots'), strpos($text, 'GOT WORSE'));
        $this->assertNoCounts();
        $this->assertNoJargon();
    }

    public function test_a_step_where_only_the_arrivals_moved_is_not_one_of_the_changes(): void
    {
        $this->fullWeeks();
        $this->step('2026-02-24', 'signup', 3500, 1400, 'login', 0, 'desktop');
        $this->step('2026-03-03', 'signup', 49000, 1380, 'login', 0, 'desktop');

        $this->artisan('ux:weekly-report')->assertExitCode(0);

        $text = $this->text();
        $this->assertStringContainsString('- Signing up to Freegle, on computers: 14 times as many people reached this step', $text);
        $this->assertStringContainsString('Nothing changed by more than luck would explain.', $text);
        $this->assertSame('Freegle last week: no clear change (2 to 8 March)', $this->mails()[0]->getOriginalMessage()->getSubject());
    }

    public function test_the_same_trouble_among_many_more_people_clicking_is_a_change_not_traffic(): void
    {
        $this->fullWeeks();
        $this->clickRow('2026-02-24', 'Card', 1000, 200);
        $this->clickRow('2026-03-03', 'Card', 3000, 200);

        $this->artisan('ux:weekly-report')->assertExitCode(0);

        $text = $this->text();
        $this->assertStringNotContainsString('usually robots', $text);
        $this->assertStringContainsString("GOT BETTER\n\n1. Browse: the \"card\" part\n   Fewer people found that clicking it did nothing, or had to click again: 7% of those who clicked, down from 20% the week before.\n   3 times as many people clicked here as the week before.", $text);
    }

    public function test_only_the_five_biggest_moves_in_traffic_are_listed(): void
    {
        $this->fullWeeks();
        foreach ([2, 3, 4, 5, 6, 7, 8] as $times) {
            $this->step('2026-02-24', 'step'.$times, 100, 50, 'give', 0, 'desktop');
            $this->step('2026-03-03', 'step'.$times, 100 * $times, 50, 'give', 0, 'desktop');
        }

        $this->artisan('ux:weekly-report')->assertExitCode(0);

        $text = $this->text();
        $this->assertSame(5, preg_match_all('/the "step\d" step, on computers: /', $text));
        $this->assertStringContainsString('- Offering something: the "step8" step, on computers: 8 times as many people reached this step as the week before, but about the same number got through.', $text);
        $this->assertStringNotContainsString('"step3"', $text);
        $this->assertStringContainsString('- The same happened, by less, at some other steps.', $text);
        $this->assertLessThan(strpos($text, '"step4"'), strpos($text, '"step8"'));
    }

    public function test_a_fifth_fewer_people_finishing_is_not_filed_as_traffic(): void
    {
        $this->fullWeeks();
        // Half as many again arrive and a fifth fewer finish: the rate nearly halves. That is compared.
        $this->step('2026-02-24', 'signup', 1000, 500, 'login', 0, 'desktop');
        $this->step('2026-03-03', 'signup', 1500, 400, 'login', 0, 'desktop');

        $this->artisan('ux:weekly-report')->assertExitCode(0);

        $text = $this->text();
        $this->assertStringNotContainsString('usually robots', $text);
        $this->assertStringContainsString("Signing up to Freegle, on computers\n   Fewer people got through this step: 27% of those who reached it, down from 50% the week before.\n   50% more people reached this step than the week before.", $text);
    }

    public function test_more_members_finishing_than_addresses_arriving_is_capped_and_still_compared(): void
    {
        $this->fullWeeks();
        // Members behind shared addresses: 120 finish from 100 addresses. This week 60 do.
        $this->step('2026-02-24', 'signup', 100, 120, 'login', 0, 'mobile');
        $this->step('2026-03-03', 'signup', 100, 60, 'login', 0, 'mobile');

        $this->artisan('ux:weekly-report')->assertExitCode(0);

        $text = $this->text();
        $this->assertStringContainsString('Signing up to Freegle, on the website on phones', $text);
        $this->assertStringContainsString('60% of those who reached it, down from 100% the week before.', $text);
        $this->assertStringNotContainsString('120%', $text);
    }

    public function test_fewer_people_finishing_is_a_change_however_much_the_arrivals_moved(): void
    {
        $this->fullWeeks();
        // Twice the arrivals and half the people finishing: that is the form, not only the traffic.
        $this->step('2026-02-24', 'signup', 1000, 400, 'login', 0, 'desktop');
        $this->step('2026-03-03', 'signup', 2000, 200, 'login', 0, 'desktop');

        $this->artisan('ux:weekly-report')->assertExitCode(0);

        $text = $this->text();
        $this->assertStringNotContainsString('usually robots', $text);
        $this->assertStringContainsString("1. Signing up to Freegle, on computers\n   Fewer people got through this step: 10% of those who reached it, down from 40% the week before.\n   Twice as many people reached this step as the week before.", $text);
    }

    public function test_weeks_rolled_up_before_people_were_counted_are_compared_in_events_and_the_mail_says_so(): void
    {
        $this->people = false;
        $this->fullWeeks();
        // 100 first visits and 60 more: 150 completions is 93.8% of visits, not 150% of entries.
        $this->step('2026-02-24', 'give-photos', 100, 80, 'give', 0);
        $this->step('2026-03-03', 'give-photos', 100, 150, 'give', 60);

        $this->artisan('ux:weekly-report')->assertExitCode(0);

        $text = $this->text();
        $this->assertStringContainsString("1. Offering something: the \"give-photos\" step\n   More visits got through this step: 94% of the visits to it, up from 80% the week before.\n   60% more visits reached this step than the week before.", $text);
        $this->assertStringContainsString('- The figures for getting through each step and clicks where nothing happened count visits or clicks this week, not people, so one person trying again and again can move them.', $text);
        $this->assertNoCounts();
        $this->assertNoJargon();
    }

    public function test_one_day_without_people_counts_puts_the_whole_table_back_in_events(): void
    {
        $this->fullWeeks();
        $this->step('2026-02-24', 'give-photos', 100, 80);
        $this->step('2026-03-03', 'give-photos', 100, 40);
        DB::table('ux_flow_daily')->where('date', '2026-02-23')->update(['people_entered' => null, 'people_completed' => null]);

        $this->artisan('ux:weekly-report')->assertExitCode(0);

        $text = $this->text();
        $this->assertStringContainsString('of the visits to it', $text);
        $this->assertStringContainsString('- The figures for getting through each step count visits or clicks this week, not people,', $text);
    }

    private function health(string $date, string $metric, float $ratio): void
    {
        DB::table('ux_telemetry_health_daily')->insert(['date' => $date, 'metric' => $metric, 'expected' => 100, 'observed' => (int) (100 * $ratio), 'ratio' => $ratio]);
    }

    public function test_a_week_when_the_site_recorded_far_less_than_usual_says_so_once_before_the_changes(): void
    {
        $this->fullWeeks();
        $this->step('2026-03-03', 'give-photos', 100, 40);
        $this->step('2026-02-24', 'give-photos', 100, 80);
        // Three days in a row and one apart, several figures on the same day, and one day that was high.
        foreach (['2026-03-02', '2026-03-03', '2026-03-04', '2026-03-07'] as $date) {
            $this->health($date, 'event:flow', 0.4);
            $this->health($date, 'event:page_view', 0.5);
        }
        $this->health('2026-03-08', 'event:interaction', 1.4);
        // Low in one way and high in another: said once, as low.
        $this->health('2026-03-07', 'event:interaction', 1.5);
        $this->health('2026-03-05', 'event:page_view', 1.0);
        // An offer is one of the changes, so the figures for starting one matter to it.
        $this->health('2026-03-04', 'flow_start:give', 1.6);
        $this->health('2026-03-06', 'flow_start:ask', 0.4);
        // The week before does not count.
        $this->health('2026-02-25', 'event:flow', 0.1);

        $this->artisan('ux:weekly-report')->assertExitCode(0);

        $text = $this->text();
        $this->assertStringContainsString('These figures may be off: far less happened on the site than usual on 2 to 4 and 7 March, or our counting missed some of it. '
            .'Also, far more was recorded than usual on 8 March, which is often a new release or a fault in the counting. '
            .'Also, the figures for offering and asking look odd on 4 and 6 March. Some of the changes below may come from that.', $text);
        $this->assertSame(1, substr_count($text, 'may be off'));
        $this->assertLessThan(strpos($text, 'GOT WORSE'), strpos($text, 'may be off'));
        $this->assertNoCounts();
        $this->assertNoJargon();
    }

    public function test_odd_figures_for_starting_an_offer_are_left_out_when_no_offer_is_listed(): void
    {
        $this->fullWeeks();
        $this->health('2026-03-04', 'flow_start:give', 0.4);
        $this->step('2026-02-24', 'signup', 1000, 500, 'login');
        $this->step('2026-03-03', 'signup', 1000, 400, 'login');

        $this->artisan('ux:weekly-report')->assertExitCode(0);

        $this->assertStringContainsString('Signing up to Freegle', $this->text());
        $this->assertStringNotContainsString('may be off', $this->text());
    }

    public function test_a_quiet_christmas_is_called_christmas(): void
    {
        Carbon::setTestNow('2026-12-28 07:40:00');
        foreach (['24', '25', '26', '27'] as $day) {
            $this->health('2026-12-'.$day, 'event:page_view', 0.5);
        }
        $this->artisan('ux:weekly-report')->assertExitCode(0);
        $this->assertStringContainsString('far less happened on the site than usual on 24 to 27 December, probably because of Christmas. Some', $this->text());

        // One quiet day earlier in the week is not explained by it.
        Mail::purge('array');
        $this->health('2026-12-22', 'event:page_view', 0.5);
        $this->artisan('ux:weekly-report')->assertExitCode(0);
        $this->assertStringNotContainsString('Christmas', $this->text());
    }

    public function test_dates_that_cross_a_month_name_both(): void
    {
        Carbon::setTestNow('2026-03-02 07:40:00');
        $this->health('2026-02-28', 'event:flow', 0.4);
        $this->health('2026-03-01', 'event:flow', 0.4);
        $this->health('2026-02-24', 'event:flow', 0.4);

        $this->artisan('ux:weekly-report')->assertExitCode(0);

        $this->assertStringContainsString('last week (23 February to 1 March)', $this->text());
        $this->assertStringContainsString('than usual on 24 February and 28 February to 1 March, or our counting missed some of it.', $this->text());
    }

    public function test_a_partial_week_is_not_compared_and_the_mail_says_how_many_days_each_has(): void
    {
        $this->fullWeeks();
        // The previous week has only 4 rollup days, as when the tables began part-way through.
        DB::table('ux_flow_daily')->whereBetween('date', ['2026-02-23', '2026-02-25'])->delete();
        DB::table('ux_component_daily')->whereBetween('date', ['2026-02-23', '2026-02-25'])->delete();
        // Previous week's 4 days hold a quarter of the volume, so this week's base "doubles".
        $this->step('2026-02-26', 'give-photos', 100, 80);
        $this->step('2026-03-03', 'give-photos', 400, 160);

        $this->artisan('ux:weekly-report')->assertExitCode(0);

        $text = $this->text();
        $this->assertStringNotContainsString('give-photos', $text);
        $this->assertStringContainsString('- There is nothing here about getting through each step, because some days have no figures (we have 7 of 7 for last week, and 4 of 7 for the week before).', $text);
        $this->assertStringContainsString('- There is nothing here about clicks where nothing happened, because', $text);
        // Regret has both weeks complete, so it is not listed.
        $this->assertStringNotContainsString('about posts withdrawn', $text);
    }

    public function test_an_alarm_without_a_like_for_like_baseline_is_not_reported(): void
    {
        $this->fullWeeks();
        config()->set('freegle.ux.health_change_points', ['event:flow' => '2026-03-01']);
        // 4 March is only 3 days after the change, so its baseline was thin; 8 March has 7.
        DB::table('ux_telemetry_health_daily')->insert(['date' => '2026-03-04', 'metric' => 'event:flow', 'expected' => 5, 'observed' => 100, 'ratio' => 20]);
        DB::table('ux_telemetry_health_daily')->insert(['date' => '2026-03-08', 'metric' => 'event:flow', 'expected' => 100, 'observed' => 10, 'ratio' => 0.1]);

        $this->artisan('ux:weekly-report')->assertExitCode(0);

        $text = $this->text();
        $this->assertStringContainsString('far less happened on the site than usual on 8 March, ', $text);
        $this->assertStringNotContainsString('4 March', $text);
    }

    public function test_only_health_rows_still_sends_so_a_broken_pipeline_is_not_silent(): void
    {
        DB::table('ux_telemetry_health_daily')->insert(['date' => '2026-03-04', 'metric' => 'event:flow', 'expected' => 100, 'observed' => 0, 'ratio' => 0]);

        $this->artisan('ux:weekly-report')->assertExitCode(0);

        $this->assertCount(1, $this->mails());
    }

    public function test_the_five_are_picked_by_how_sure_they_are_not_by_how_many_points(): void
    {
        $this->fullWeeks();
        // 40 points among 60 people is less sure than 10 points among 2,000, so it is the one left out.
        $this->clickRow('2026-02-24', 'Small', 60, 30);
        $this->clickRow('2026-03-03', 'Small', 60, 6);
        foreach (range(1, 5) as $i) {
            $this->clickRow('2026-02-24', 'Big'.$i, 2000, 600);
            $this->clickRow('2026-03-03', 'Big'.$i, 2000, 400);
        }

        $this->artisan('ux:weekly-report')->assertExitCode(0);

        $text = $this->text();
        $this->assertSame(5, preg_match_all('/^\d\. Browse: the "big\d" part$/m', $text));
        $this->assertStringNotContainsString('"small"', $text);
        $this->assertStringContainsString("   Fewer people found that clicking it did nothing, or had to click again: 20% of those who clicked, down from 30% the week before.\n", $text);
        $this->assertNoCounts();
    }

    public function test_friction_is_compared_device_by_device_so_a_new_source_does_not_read_as_a_change(): void
    {
        $this->fullWeeks();
        // Phones go from 60% to 40%. An app that only began sending this week adds 1,000 people at 10%;
        // pooled, that would read as 60% to 12.7%.
        $this->clickRow('2026-02-24', 'Chat', 100, 60, 0, 0, 'mobile');
        $this->clickRow('2026-03-03', 'Chat', 100, 40, 0, 0, 'mobile');
        $this->clickRow('2026-03-03', 'Chat', 1000, 100, 0, 0, 'app-ios');

        $this->artisan('ux:weekly-report')->assertExitCode(0);

        $text = $this->text();
        $this->assertStringContainsString("1. Browse: the \"chat\" part, on the website on phones\n   Fewer people found that clicking it did nothing, or had to click again: 40% of those who clicked, down from 60% the week before.", $text);
        $this->assertStringContainsString('   This leaves out the iPhone app, which had no figures the week before.', $text);
        $this->assertStringNotContainsString('13%', $text);
        $this->assertNoCounts();
        $this->assertNoJargon();
    }

    public function test_a_change_on_one_device_says_where_and_does_not_mention_the_others(): void
    {
        $this->fullWeeks();
        // The photo box on phone browsers: 84% of people had trouble, now 9%. The iPhone app stays near 10%.
        $this->clickRow('2026-02-24', 'PhotoUploader', 500, 420, 0, 0, 'mobile', null, 'ask-mobile-photos');
        $this->clickRow('2026-03-03', 'PhotoUploader', 500, 45, 0, 0, 'mobile', null, 'ask-mobile-photos');
        $this->clickRow('2026-02-24', 'PhotoUploader', 500, 50, 0, 0, 'app-ios', null, 'ask-mobile-photos');
        $this->clickRow('2026-03-03', 'PhotoUploader', 500, 47, 0, 0, 'app-ios', null, 'ask-mobile-photos');
        $this->frictionLoki(400, [3, 2], 1000, 92, [
            [['tag' => 'div', 'label' => 'What should it look like?'], 60],
            [['tag' => 'button', 'label' => 'Add Photos'], 7],
            [['tag' => 'div', 'label' => ''], 6],
        ]);

        $this->artisan('ux:weekly-report')->assertExitCode(0);

        $text = $this->text();
        $this->assertStringContainsString("1. Asking for something: adding photos: the photo box, on the website on phones\n"
            ."   Fewer people found that clicking it did nothing, or had to click again: 9% of those who clicked, down from 84% the week before.\n"
            ."   Most often it was the words \"What should it look like?\".\n\n", $text);
        $this->assertStringNotContainsString('iPhone', $text);
        $this->assertStringNotContainsString('PhotoUploader', $text);
        $this->assertStringNotContainsString('ask-mobile-photos', $this->prose());
        $this->assertNoCounts();
        $this->assertNoJargon();
    }

    public function test_elements_and_devices_without_a_plain_name_still_read_as_words(): void
    {
        $this->fullWeeks();
        $this->clickRow('2026-02-24', 'SomeWidget', 200, 20, 0, 0, 'watch', null, 'ask-mobile-details');
        $this->clickRow('2026-03-03', 'SomeWidget', 200, 120, 0, 0, 'watch', null, 'ask-mobile-details');
        $this->frictionLoki(150, [3, 2], 200, 120, [
            [['tag' => 'button', 'label' => ''], 50],
            [['tag' => 'input', 'label' => 'Postcode'], 40],
            [['tag' => 'img', 'label' => 'A sofa'], 30],
        ]);

        $this->artisan('ux:weekly-report')->assertExitCode(0);

        $text = $this->text();
        $this->assertStringContainsString('1. Asking for something: describing the item: the "some widget" part, on watch', $text);
        $this->assertStringContainsString('60% of those who clicked, up from 10% the week before.', $text);
        // Most of the trouble was with a button that has no words on it, so there is nothing to name.
        $this->assertStringNotContainsString('Most often', $text);
    }

    public function test_some_devices_better_and_some_worse_is_mixed(): void
    {
        $this->fullWeeks();
        $this->clickRow('2026-02-24', 'Card', 1000, 400, 0, 0, 'mobile');
        $this->clickRow('2026-02-24', 'Card', 1000, 50, 0, 0, 'app-ios');
        $this->clickRow('2026-02-24', 'Card', 1000, 100, 0, 0, 'tablet');
        $this->clickRow('2026-03-03', 'Card', 1000, 100, 0, 0, 'mobile');
        $this->clickRow('2026-03-03', 'Card', 1000, 200, 0, 0, 'app-ios');
        $this->clickRow('2026-03-03', 'Card', 1000, 100, 0, 0, 'tablet');

        $this->artisan('ux:weekly-report')->assertExitCode(0);

        $text = $this->text();
        $this->assertStringContainsString('One thing got better for some people and worse for others.', $text);
        $this->assertStringContainsString("BETTER FOR SOME, WORSE FOR OTHERS\n\n1. Browse: the \"card\" part\n"
            ."   This is how many people found that clicking it did nothing, or had to click again. Of those who clicked:\n"
            ."   - Website on phones: 10%, down from 40% (better)\n"
            ."   - iPhone app: 20%, up from 5% (worse)\n", $text);
        $this->assertStringNotContainsString('ablets', $text);
        $this->assertSame('Freegle last week: 1 thing changed both ways (2 to 8 March)', $this->mails()[0]->getOriginalMessage()->getSubject());
        $this->assertNoJargon();
    }

    public function test_a_device_that_starts_or_stops_sending_is_named_after_the_changes(): void
    {
        $this->fullWeeks();
        $this->clickRow('2026-02-24', 'Card', 5000, 0, 0, 0, 'mobile');
        $this->clickRow('2026-03-03', 'Card', 5000, 0, 0, 0, 'mobile');
        $this->clickRow('2026-03-03', 'Card', 5000, 0, 0, 0, 'app-ios');
        $this->clickRow('2026-02-24', 'Card', 2000, 0, 0, 0, 'tablet');
        $this->clickRow('2026-02-24', 'Card', 3000, 0, 0, 0, 'app-android');
        $this->clickRow('2026-03-03', 'Card', 5000, 0, 0, 0, 'tablet');

        $this->artisan('ux:weekly-report')->assertExitCode(0);

        $text = $this->text();
        $this->assertStringContainsString('- Clicks in the iPhone app were recorded for the first time this week, probably because of a release.', $text);
        $this->assertStringContainsString('- 2.5 times as many clicks were recorded on tablets as the week before. The changes above allow for that.', $text);
        $this->assertStringContainsString('- Clicks in the Android app stopped being recorded this week. That is probably a release or a fault.', $text);
        $this->assertStringNotContainsString('website on phones', $text);
        // Nobody had trouble in either week, so there is no change to list.
        $this->assertStringContainsString('Nothing changed by more than luck would explain.', $text);
        $this->assertNoCounts();
        $this->assertNoJargon();
    }

    private function frictionLoki(int $people, array $top, int $total, int $trouble, array $elements): void
    {
        $this->lokiMatrix('/^count\(sum by \(session_id\)/', [[[], $people]]);
        $this->lokiMatrix('/^topk\(2, sum by \(session_id\)/', array_map(fn ($n, $i) => [['session_id' => 's'.$i], $n], $top, array_keys($top)));
        $this->lokiMatrix('/^sum\(count_over_time/', [[[], $total]]);
        $this->lokiMatrix('/^sum\(count_over_time.*repeat_no_api="true" \[7d\]\)\)$/', [[[], $trouble]]);
        $this->lokiMatrix('/^topk\(3, sum by \(tag, label\)/', $elements);
    }

    public function test_a_click_change_names_the_one_thing_most_of_the_trouble_was_with(): void
    {
        $this->fullWeeks();
        $this->clickRow('2026-02-24', 'VolunteerOpportunity', 100, 20, 0, 0, 'mobile');
        $this->clickRow('2026-03-03', 'VolunteerOpportunity', 347, 12, 0, 196, 'mobile');
        $this->frictionLoki(21, [40, 38], 347, 200, [
            [['tag' => 'a', 'label' => 'Volunteer Secretary'], 82],
            [['tag' => 'img', 'label' => ''], 2],
            [['tag' => 'a', 'label' => str_repeat('x', 60)], 15],
        ]);

        $this->artisan('ux:weekly-report')->assertExitCode(0);

        $text = $this->text();
        $this->assertStringContainsString('Browse: the "volunteer opportunity" part', $text);
        $this->assertStringNotContainsString('of the clicks', $text);
        $this->assertStringContainsString("   Most often it was the \"Volunteer Secretary\" link.\n", $text);
        $this->assertStringNotContainsString('xxx', $text);
        $this->assertTrue($this->lokiSent('page_route="browse-term"', 'component="VolunteerOpportunity"', '|= "VolunteerOpportunity"'));
        $this->assertStringContainsString('All the figures, in ModTools: https://mod.example.org/sysadmin?tab=ux&ux_period=custom&ux_from=2026-03-02&ux_to=2026-03-08', $text);
        $this->assertNoCounts();
    }

    public function test_a_change_made_mostly_by_two_people_is_listed_apart_and_the_next_takes_its_place(): void
    {
        $this->fullWeeks();
        $this->clickRow('2026-02-24', 'ChatMessage', 159, 111, 0, 0, 'desktop');
        $this->clickRow('2026-03-03', 'ChatMessage', 1675, 225, 0, 0, 'desktop', [140, 60]);
        $this->frictionLoki(133, [867, 551], 1675, 225, []);
        // A smaller change, made by everyone.
        $this->step('2026-02-24', 'give-photos', 100, 80);
        $this->step('2026-03-03', 'give-photos', 100, 60);

        $this->artisan('ux:weekly-report')->assertExitCode(0);

        $text = $this->text();
        $this->assertStringContainsString("ALSO\n\n- Browse: a message, on computers: this looked better, but two people made 85% of the clicks.", $text);
        $this->assertStringContainsString('1. Offering something: the "give-photos" step', $text);
        $this->assertSame(1, preg_match_all('/^\d\. /m', $text));
        $this->assertNoCounts();
    }

    public function test_click_changes_past_the_lookup_cap_are_counted_not_dropped_silently(): void
    {
        $this->fullWeeks();
        foreach (range(1, 12) as $i) {
            $this->clickRow('2026-02-24', 'Thing'.$i, 1000, 100);
            $this->clickRow('2026-03-03', 'Thing'.$i, 1000, 300 + $i);
        }
        $this->frictionLoki(10, [600, 300], 1000, 300, []);

        $this->artisan('ux:weekly-report')->assertExitCode(0);

        $text = $this->text();
        $this->assertSame(10, preg_match_all('/^- Browse: the "thing\d+" part: this looked worse, but two people made 90% of the clicks\.$/m', $text));
        $this->assertStringContainsString('- 2 more changes in clicks are left out, because we could not check whether one or two people caused them.', $text);
    }

    public function test_when_loki_does_not_answer_the_mail_says_so(): void
    {
        $this->fullWeeks();
        $this->clickRow('2026-02-24', 'PostCard', 100, 0, 1, 0);
        $this->clickRow('2026-03-03', 'PostCard', 100, 5, 6, 0);
        $this->lokiDown = true;

        $this->artisan('ux:weekly-report')->assertExitCode(0);

        $this->assertStringContainsString('   We could not check which button or link it was.', $this->text());
    }

    public function test_a_busy_component_over_lokis_series_cap_still_says_what_was_clicked(): void
    {
        $this->fullWeeks();
        $this->clickRow('2026-02-24', 'NavbarMobile', 1000, 100, 0, 0, 'mobile');
        $this->clickRow('2026-03-03', 'NavbarMobile', 1000, 50, 0, 0, 'mobile');
        $this->lokiMatrix('/^sum\(count_over_time/', [[[], 1000]]);
        $this->lokiMatrix('/^sum\(count_over_time.*repeat_no_api="true" \[7d\]\)\)$/', [[[], 50]]);
        $this->lokiMatrix('/^topk\(3, sum by \(tag, label\)/', [[['tag' => 'a', 'label' => 'Chats'], 30]]);
        $this->lokiError('/sum by \(session_id\)/', 400, 'maximum of series (500) reached for a single query');

        $this->artisan('ux:weekly-report')->assertExitCode(0);

        $text = $this->text();
        $this->assertStringContainsString('1. Browse: the menu, on the website on phones', $text);
        $this->assertStringContainsString('   Most often it was the "Chats" link.', $text);
        $this->assertStringNotContainsString('could not check', $text);
        $this->assertStringNotContainsString('of the clicks', $text);
        // The two-person check needs the per-session counts Loki refused, so it is not asked for.
        $this->assertFalse($this->lokiSent('topk(2, sum by (session_id)'));
    }

    public function test_a_step_links_to_its_funnel_and_step_for_the_same_week(): void
    {
        $this->fullWeeks();
        $this->step('2026-02-24', 'give-photos', 100, 80);
        $this->step('2026-03-03', 'give-photos', 100, 40);

        $this->artisan('ux:weekly-report')->assertExitCode(0);

        $this->assertStringContainsString('   See the details: https://mod.example.org/sysadmin?tab=ux&ux_section=funnels&ux_flow=give&ux_step=give-photos&ux_period=custom&ux_from=2026-03-02&ux_to=2026-03-08', $this->text());
    }

    public function test_a_step_that_is_a_page_is_named_as_the_page(): void
    {
        $this->fullWeeks();
        $this->step('2026-02-24', 'give-mobile-photos', 100, 80);
        $this->step('2026-03-03', 'give-mobile-photos', 100, 40);

        $this->artisan('ux:weekly-report')->assertExitCode(0);

        $this->assertStringContainsString('1. Offering something: adding photos', $this->text());
    }

    public function test_it_is_scheduled_for_monday_0740(): void
    {
        $event = collect(app(Schedule::class)->events())->first(fn ($e) => str_contains($e->command, 'ux:weekly-report'));
        $this->assertNotNull($event);
        $this->assertSame('40 7 * * 1', $event->expression);
    }

    public function test_what_got_worse_comes_first_however_clear_the_better_news_is(): void
    {
        $this->fullWeeks();
        $this->clickRow('2026-02-24', 'ProfileInfo', 1000, 900);
        $this->clickRow('2026-03-03', 'ProfileInfo', 1000, 100);
        $this->step('2026-02-24', 'signup', 1000, 500, 'login');
        $this->step('2026-03-03', 'signup', 1000, 400, 'login');

        $this->artisan('ux:weekly-report')->assertExitCode(0);

        $text = $this->text();
        $this->assertStringContainsString("\nOne thing got worse and one got better.\n\nGOT WORSE\n\n1. Signing up to Freegle\n", $text);
        $this->assertStringContainsString("\nGOT BETTER\n\n2. Browse: a member's profile pop-up\n", $text);
        $this->assertStringNotContainsString('It still happens', $text);
        $this->assertSame('Freegle last week: 1 thing got worse, 1 got better (2 to 8 March)', $this->mails()[0]->getOriginalMessage()->getSubject());
    }

    public function test_a_part_that_only_holds_the_page_is_named_as_the_page(): void
    {
        $this->fullWeeks();
        $this->clickRow('2026-02-24', 'VisibleWhen', 1000, 100, 0, 0, null, null, 'unsubscribe-id');
        $this->clickRow('2026-03-03', 'VisibleWhen', 1000, 300, 0, 0, null, null, 'unsubscribe-id');

        $this->artisan('ux:weekly-report')->assertExitCode(0);

        $this->assertStringContainsString("1. The Unsubscribe page\n   More people found that a click on this page did nothing, or had to click again: 30% of those who clicked, up from 10% the week before.\n", $this->text());
    }

    public function test_the_same_part_changing_the_same_way_on_several_pages_is_one_item(): void
    {
        $this->fullWeeks();
        // On Browse it changed on two devices and not on tablets, whose figures must not be mixed in.
        foreach (['mobile' => [1000, 600], 'desktop' => [980, 820], 'tablet' => [500, 500]] as $device => [$before, $now]) {
            $this->clickRow('2026-02-24', 'ProfileInfo', 1000, $before, 0, 0, $device);
            $this->clickRow('2026-03-03', 'ProfileInfo', 1000, $now, 0, 0, $device);
        }
        $this->clickRow('2026-02-24', 'ProfileInfo', 1000, 1000, 0, 0, 'app-android', null, 'chats-id');
        $this->clickRow('2026-03-03', 'ProfileInfo', 3000, 2400, 0, 0, 'app-android', null, 'chats-id');
        $this->clickRow('2026-02-24', 'ProfileInfo', 1000, 1000, 0, 0, 'app-ios', null, 'chats-id');
        $this->clickRow('2026-03-03', 'ProfileInfo', 3000, 2400, 0, 0, 'app-ios', null, 'chats-id');
        // The same part getting worse somewhere else is not folded in.
        $this->clickRow('2026-02-24', 'ProfileInfo', 1000, 100, 0, 0, null, null, 'message-id');
        $this->clickRow('2026-03-03', 'ProfileInfo', 1000, 300, 0, 0, null, null, 'message-id');

        $this->artisan('ux:weekly-report')->assertExitCode(0);

        $text = $this->text();
        $this->assertStringContainsString("GOT WORSE\n\n1. The page for one post: a member's profile pop-up\n", $text);
        $this->assertStringContainsString("GOT BETTER\n\n2. A member's profile pop-up, on several pages\n"
            ."   Fewer people found that clicking it did nothing, or had to click again. Of those who clicked:\n"
            ."   - Browse (computers and website on phones): 60% to 82%, was 98% to 100%\n"
            ."   - Chats (iPhone app and Android app): 80%, was 100%\n"
            ."   It still happens to most of those who clicked.\n"
            ."   Chats: 3 times as many people clicked here as the week before.\n", $text);
        $this->assertSame('Freegle last week: 1 thing got worse, 1 got better (2 to 8 March)', $this->mails()[0]->getOriginalMessage()->getSubject());
        $this->assertNoCounts();
        $this->assertNoJargon();
    }

    public function test_two_parts_with_the_same_plain_name_are_not_joined(): void
    {
        $this->fullWeeks();
        foreach (['SidebarLeft' => 300, 'SidebarRight' => 500] as $component => $now) {
            $this->clickRow('2026-02-24', $component, 1000, 100, 0, 0, null, null, 'myposts');
            $this->clickRow('2026-03-03', $component, 1000, $now, 0, 0, null, null, 'myposts');
        }

        $this->artisan('ux:weekly-report')->assertExitCode(0);

        $text = $this->text();
        $this->assertStringNotContainsString('on several pages', $text);
        $this->assertStringContainsString("1. My Posts: the column on the right\n", $text);
        $this->assertStringContainsString("2. My Posts: the column on the left\n", $text);
    }

    public function test_the_biggest_change_comes_first_and_the_mail_says_how_the_list_was_chosen(): void
    {
        $this->fullWeeks();
        // The small one is surer, because far more people are behind it.
        $this->clickRow('2026-02-24', 'PostFilters', 50000, 5000);
        $this->clickRow('2026-03-03', 'PostFilters', 50000, 7500);
        $this->clickRow('2026-02-24', 'PostMap', 200, 20);
        $this->clickRow('2026-03-03', 'PostMap', 200, 80);

        $this->artisan('ux:weekly-report')->assertExitCode(0);

        $text = $this->text();
        $this->assertLessThan(strpos($text, 'Browse: the filters'), strpos($text, 'Browse: the map'));
        $this->assertStringContainsString("Only the changes we are surest of are here. If a device is not named, it did not clearly change or too few people used it to tell.\n", $text);
    }

    public function test_a_modtools_part_on_a_page_both_sites_have_is_named_as_modtools(): void
    {
        $this->fullWeeks();
        $this->clickRow('2026-02-24', 'ModChatHeader', 1000, 100, 0, 0, null, null, 'chats-id');
        $this->clickRow('2026-03-03', 'ModChatHeader', 1000, 300, 0, 0, null, null, 'chats-id');

        $this->artisan('ux:weekly-report')->assertExitCode(0);

        $this->assertStringContainsString('1. ModTools: chats: the "mod chat header" part', $this->text());
    }

    public function test_fewer_promises_taken_back_is_better(): void
    {
        $this->fullWeeks();
        DB::table('ux_regret_daily')->insert(['date' => '2026-02-24', 'signal' => 'promise_reneged', 'count' => 100, 'base' => 1000]);
        DB::table('ux_regret_daily')->insert(['date' => '2026-03-03', 'signal' => 'promise_reneged', 'count' => 60, 'base' => 1000]);

        $this->artisan('ux:weekly-report')->assertExitCode(0);

        $this->assertStringContainsString("GOT BETTER\n\n1. Promises taken back\n   6% of promises were taken back, down from 10% the week before.\n", $this->text());
    }
}
