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
            'desktop', 'div ', 'with no label', 'telemetry', 'was last week'] as $word) {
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
        $this->assertSame('UX weekly report: 2 Mar to 8 Mar 2026', $mails[0]->getOriginalMessage()->getSubject());
        $this->assertStringStartsWith('Where members had trouble using Freegle in the week 2 Mar to 8 Mar 2026, compared with the week 23 Feb to 1 Mar 2026.', $text);
        // The link opens the UX tab. A bare /sysadmin opens Housekeeping.
        $this->assertStringContainsString('https://mod.example.org/sysadmin?tab=ux', $text);
        $this->assertStringContainsString("1. Worse: offering something, the \"give-photos\" step.\n   People who reached it and got past it: 80% last week, 40% this week.", $text);
        $this->assertStringContainsString("2. Worse: a post card on Browse.\n   People clicking there who had a click that did nothing or had to be repeated: 1% last week, 11% this week.", $text);
        $this->assertStringContainsString("3. Worse: posts withdrawn within a day.\n   Share of all posts: 2% last week, 12% this week.", $text);
        $this->assertStringNotContainsString('withdrawn_24h', $text);
        $this->assertStringNotContainsString('PostCard', $text);
        $this->assertStringNotContainsString('browse-term', $this->prose());
        $this->assertStringNotContainsString('give-tiny', $text);
        $this->assertStringNotContainsString('thin part', $text);
        // Five and only five: the smallest drifts (give-a, give-b) are left out.
        $this->assertSame(5, preg_match_all('/^\d\. /m', $text));
        $this->assertStringNotContainsString('give-a', $text);
        $this->assertStringNotContainsString('BEFORE YOU READ', $text);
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
        $this->assertStringContainsString("1. Worse: offering something, the \"give-details\" step.\n   People who reached it and got past it: 60% last week, 30% this week.", $text);
        // Nothing changed for the people on the photos step, so it is not listed at all.
        $this->assertStringNotContainsString('give-photos', $text);
        $this->assertStringNotContainsString(' 2% this week', $text);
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
        $this->assertStringContainsString("LEFT OUT: PROBABLY BOTS OR A MAILING, NOT THE PAGE\n- The join form on computers: 14 times as many people reached it this week, but about the same number got past it.", $text);
        // Only phones are compared.
        $this->assertStringContainsString("1. Worse: the join form.\n   People who reached it and got past it, on phone browsers: 50% last week, 40% this week.", $text);
        $this->assertStringNotContainsString('Computers: ', $text);
        // The changes come first; what was left out after them.
        $this->assertLessThan(strpos($text, 'PROBABLY BOTS'), strpos($text, 'THE FIVE CLEAREST'));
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
        $this->assertStringContainsString('- The join form on computers: 14 times as many people reached it this week', $text);
        $this->assertStringContainsString('Nothing changed by more than chance would explain.', $text);
    }

    public function test_the_same_trouble_among_many_more_people_clicking_is_a_change_not_traffic(): void
    {
        $this->fullWeeks();
        $this->clickRow('2026-02-24', 'Card', 1000, 200);
        $this->clickRow('2026-03-03', 'Card', 3000, 200);

        $this->artisan('ux:weekly-report')->assertExitCode(0);

        $text = $this->text();
        $this->assertStringNotContainsString('PROBABLY BOTS', $text);
        $this->assertStringContainsString("1. Better: the card part on Browse.\n   People clicking there who had a click that did nothing or had to be repeated: 20% last week, 7% this week.\n   3 times as many people clicked there this week.", $text);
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
        $this->assertSame(5, preg_match_all('/the "step\d" step on computers: /', $text));
        $this->assertStringContainsString('- Offering something, the "step8" step on computers: 8 times as many people reached it this week, but about the same number got past it.', $text);
        $this->assertStringNotContainsString('"step3"', $text);
        $this->assertStringContainsString('- And others where the arrivals moved less.', $text);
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
        $this->assertStringNotContainsString('PROBABLY BOTS', $text);
        $this->assertStringContainsString("People who reached it and got past it, on computers: 50% last week, 27% this week.\n   50% more people reached it this week.", $text);
    }

    public function test_more_members_finishing_than_addresses_arriving_is_capped_and_still_compared(): void
    {
        $this->fullWeeks();
        // Members behind shared addresses: 120 finish from 100 addresses. This week 60 do.
        $this->step('2026-02-24', 'signup', 100, 120, 'login', 0, 'mobile');
        $this->step('2026-03-03', 'signup', 100, 60, 'login', 0, 'mobile');

        $this->artisan('ux:weekly-report')->assertExitCode(0);

        $text = $this->text();
        $this->assertStringContainsString('the join form.', $text);
        $this->assertStringContainsString('on phone browsers: 100% last week, 60% this week.', $text);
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
        $this->assertStringNotContainsString('PROBABLY BOTS', $text);
        $this->assertStringContainsString("1. Worse: the join form.\n   People who reached it and got past it, on computers: 40% last week, 10% this week.\n   2 times as many people reached it this week.", $text);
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
        $this->assertStringContainsString("1. Better: offering something, the \"give-photos\" step.\n   Visits to it that got past it: 80% last week, 94% this week.\n   60% more visits to it this week.", $text);
        $this->assertStringContainsString('- Getting through forms and clicks that did nothing are counted per visit or click this week, not per person, because the week before was saved before people were counted.', $text);
        // Said before the changes it qualifies, not after them.
        $this->assertLessThan(strpos($text, 'THE FIVE CLEAREST'), strpos($text, 'BEFORE YOU READ'));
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
        $this->assertStringContainsString('Visits to it that got past it', $text);
        $this->assertStringContainsString('- Getting through forms is counted per visit or click this week, not per person,', $text);
    }

    public function test_unhealthy_telemetry_leads_the_mail(): void
    {
        $this->fullWeeks();
        $this->step('2026-03-03', 'give-photos', 100, 40);
        $this->step('2026-02-24', 'give-photos', 100, 80);
        DB::table('ux_telemetry_health_daily')->insert(['date' => '2026-03-04', 'metric' => 'flow_start:give', 'expected' => 100, 'observed' => 40, 'ratio' => 0.4]);
        DB::table('ux_telemetry_health_daily')->insert(['date' => '2026-03-05', 'metric' => 'event:page_view', 'expected' => 100, 'observed' => 100, 'ratio' => 1.0]);
        // Last week's fine and the week before's bad one do not count.
        DB::table('ux_telemetry_health_daily')->insert(['date' => '2026-02-25', 'metric' => 'event:flow', 'expected' => 100, 'observed' => 10, 'ratio' => 0.1]);

        $this->artisan('ux:weekly-report')->assertExitCode(0);

        $text = $this->text();
        $this->assertStringContainsString('- On 4 Mar the site recorded 60% fewer "Offering something" starts per visit to its first page than usual.', $text);
        $this->assertStringContainsString('Treat changes on that day with care.', $text);
        $this->assertStringNotContainsString('form steps', $text);
        $this->assertStringNotContainsString('pages opened', $text);
        $this->assertLessThan(strpos($text, 'give-photos'), strpos($text, 'BEFORE YOU READ'));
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
        $this->assertStringContainsString('NOT COMPARED, because a week has fewer than 7 days of figures', $text);
        $this->assertStringContainsString('- Getting through forms: 7 days this week, 4 the week before.', $text);
        $this->assertStringContainsString('- Clicks that did nothing: 7 days this week, 4 the week before.', $text);
        // Regret has both weeks complete, so it is not listed.
        $this->assertStringNotContainsString('Second thoughts: ', $text);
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
        $this->assertStringNotContainsString('On 4 Mar', $text);
        $this->assertStringContainsString('- On 8 Mar the site recorded 90% fewer form steps than usual.', $text);
    }

    public function test_only_health_rows_still_sends_so_a_broken_pipeline_is_not_silent(): void
    {
        DB::table('ux_telemetry_health_daily')->insert(['date' => '2026-03-04', 'metric' => 'event:flow', 'expected' => 100, 'observed' => 0, 'ratio' => 0]);

        $this->artisan('ux:weekly-report')->assertExitCode(0);

        $this->assertCount(1, $this->mails());
    }

    public function test_a_change_is_ranked_by_how_sure_it_is_not_by_how_many_points(): void
    {
        $this->fullWeeks();
        // 40 points among 60 people is less sure than 10 points among 2,000.
        $this->clickRow('2026-02-24', 'Small', 60, 30);
        $this->clickRow('2026-03-03', 'Small', 60, 6);
        $this->clickRow('2026-02-24', 'Big', 2000, 600);
        $this->clickRow('2026-03-03', 'Big', 2000, 400);

        $this->artisan('ux:weekly-report')->assertExitCode(0);

        $text = $this->text();
        $this->assertLessThan(strpos($text, 'the small part'), strpos($text, 'the big part'));
        $this->assertStringContainsString("1. Better: the big part on Browse.\n   People clicking there who had a click that did nothing or had to be repeated: 30% last week, 20% this week.", $text);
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
        $this->assertStringContainsString("1. Better: the chat part on Browse.\n   People clicking there who had a click that did nothing or had to be repeated, on phone browsers: 60% last week, 40% this week.", $text);
        $this->assertStringContainsString('   Not compared in the iPhone app: nothing came from it the week before.', $text);
        $this->assertStringNotContainsString('13%', $text);
        $this->assertNoCounts();
        $this->assertNoJargon();
    }

    public function test_a_change_on_one_device_says_where_and_that_the_others_did_not_change(): void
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
        $this->assertStringContainsString("1. Better on phone browsers: the photo box on the add photos page when asking for something.\n"
            ."   People clicking there who had a click that did nothing or had to be repeated, on phone browsers: 84% last week, 9% this week.\n"
            ."   No real change in the iPhone app.\n"
            ."   The problem clicks were mostly on: the text \"What should it look like?\" (65%); the \"Add Photos\" button (8%); a part of the page with no text (7%).\n", $text);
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
        $this->assertStringContainsString('1. Worse: the some widget part on the describe it page when asking for something.', $text);
        $this->assertStringContainsString(', on watch: 10% last week, 60% this week.', $text);
        $this->assertStringContainsString('mostly on: a button with no text (42%); the "Postcode" box (33%); the picture "A sofa" (25%).', $text);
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

        $this->assertStringContainsString("1. Mixed: the card part on Browse.\n"
            ."   People clicking there who had a click that did nothing or had to be repeated:\n"
            ."     All devices together: 18% last week, 13% this week.\n"
            ."     Phone browsers: 40% last week, 10% this week (better).\n"
            ."     The iPhone app: 5% last week, 20% this week (worse).\n"
            ."   No real change on tablets.\n", $this->text());
        $this->assertNoJargon();
    }

    public function test_a_device_that_starts_or_stops_sending_is_named_before_the_changes(): void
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
        $this->assertStringContainsString('- The iPhone app started sending clicks this week, probably after a release.', $text);
        $this->assertStringContainsString('- Tablets sent 2.5 times as many clicks this week.', $text);
        $this->assertStringContainsString('- Each device is only compared with itself, so this does not affect the changes below.', $text);
        $this->assertStringContainsString('- The Android app stopped sending clicks this week, probably after a release or a fault.', $text);
        $this->assertStringNotContainsString('Phone browsers sent', $text);
        // Nobody had trouble in either week, so there is no change to list.
        $this->assertStringContainsString('Nothing changed by more than chance would explain.', $text);
        $this->assertLessThan(strpos($text, 'THE FIVE CLEAREST'), strpos($text, 'BEFORE YOU READ'));
        $this->assertNoCounts();
        $this->assertNoJargon();
    }

    public function test_a_telemetry_alarm_is_said_against_usual_by_day_in_plain_names(): void
    {
        $this->fullWeeks();
        DB::table('ux_telemetry_health_daily')->insert(['date' => '2026-03-08', 'metric' => 'event:impressions', 'expected' => 8183, 'observed' => 10888, 'ratio' => 1.331]);
        DB::table('ux_telemetry_health_daily')->insert(['date' => '2026-03-08', 'metric' => 'event:interaction', 'expected' => 100, 'observed' => 138, 'ratio' => 1.38]);
        DB::table('ux_telemetry_health_daily')->insert(['date' => '2026-03-07', 'metric' => 'event:flow', 'expected' => 100, 'observed' => 40, 'ratio' => 0.4]);
        DB::table('ux_telemetry_health_daily')->insert(['date' => '2026-03-06', 'metric' => 'event:new_thing', 'expected' => 100, 'observed' => 500, 'ratio' => 5]);
        DB::table('ux_telemetry_health_daily')->insert(['date' => '2026-03-05', 'metric' => 'event:session_start', 'expected' => 100, 'observed' => 0, 'ratio' => 0]);

        $this->artisan('ux:weekly-report')->assertExitCode(0);

        $text = $this->text();
        // Two on one day are one sentence.
        $this->assertStringContainsString('- On 8 Mar the site recorded 33% more things shown on screen than usual and 38% more clicks than usual.', $text);
        $this->assertStringContainsString('- On 7 Mar the site recorded 60% fewer form steps than usual.', $text);
        // A metric with no plain name prints as its key.
        $this->assertStringContainsString('- On 6 Mar the site recorded 5 times the usual number of event:new_thing.', $text);
        $this->assertStringContainsString('- On 5 Mar the site recorded no visits at all.', $text);
        $this->assertStringContainsString('Treat changes on those days with care.', $text);
        $this->assertStringNotContainsString('10,888', $text);
        $this->assertNoCounts();
    }

    private function frictionLoki(int $people, array $top, int $total, int $trouble, array $elements): void
    {
        $this->lokiMatrix('/^count\(sum by \(session_id\)/', [[[], $people]]);
        $this->lokiMatrix('/^topk\(2, sum by \(session_id\)/', array_map(fn ($n, $i) => [['session_id' => 's'.$i], $n], $top, array_keys($top)));
        $this->lokiMatrix('/^sum\(count_over_time/', [[[], $total]]);
        $this->lokiMatrix('/^sum\(count_over_time.*repeat_no_api="true" \[7d\]\)\)$/', [[[], $trouble]]);
        $this->lokiMatrix('/^topk\(3, sum by \(tag, label\)/', $elements);
    }

    public function test_a_friction_change_says_what_share_of_the_trouble_each_element_had(): void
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
        $this->assertStringContainsString('the volunteer opportunity part on Browse', $text);
        $this->assertStringNotContainsString('ONE OR TWO PEOPLE', $text);
        $this->assertStringContainsString('   The problem clicks were mostly on: the "Volunteer Secretary" link (41%); the "'.str_repeat('x', 40).'..." link (8%); a picture (1%).', $text);
        $this->assertTrue($this->lokiSent('page_route="browse-term"', 'component="VolunteerOpportunity"', '|= "VolunteerOpportunity"'));
        $this->assertStringContainsString('More on the UX tab in ModTools SysAdmin: https://mod.example.org/sysadmin?tab=ux&ux_period=custom&ux_from=2026-03-02&ux_to=2026-03-08', $text);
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
        $this->assertStringContainsString("LEFT OUT: ONE OR TWO PEOPLE MADE MOST OF THE CLICKS\n- Chat messages on Browse, on computers: better, but two people made 85% of the clicks.", $text);
        $this->assertStringContainsString('1. Worse: offering something, the "give-photos" step.', $text);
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
        $this->assertSame(10, preg_match_all('/^- The thing\d+ part on Browse: worse, but two people made 90% of the clicks\.$/m', $text));
        $this->assertStringContainsString('2 more click changes could not be checked for one or two people, so they are not listed.', $text);
    }

    public function test_when_loki_does_not_answer_the_mail_says_so(): void
    {
        $this->fullWeeks();
        $this->clickRow('2026-02-24', 'PostCard', 100, 0, 1, 0);
        $this->clickRow('2026-03-03', 'PostCard', 100, 5, 6, 0);
        $this->lokiDown = true;

        $this->artisan('ux:weekly-report')->assertExitCode(0);

        $this->assertStringContainsString('   Where the problem clicks were is not known: the log store did not answer.', $this->text());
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
        $this->assertStringContainsString('1. Better: the top menu on Browse.', $text);
        $this->assertStringContainsString('   The problem clicks were mostly on: the "Chats" link (60%).', $text);
        $this->assertStringNotContainsString('did not answer', $text);
        $this->assertStringNotContainsString('ONE OR TWO PEOPLE', $text);
        // The two-person check needs the per-session counts Loki refused, so it is not asked for.
        $this->assertFalse($this->lokiSent('topk(2, sum by (session_id)'));
    }

    public function test_a_step_links_to_its_funnel_and_step_for_the_same_week(): void
    {
        $this->fullWeeks();
        $this->step('2026-02-24', 'give-photos', 100, 80);
        $this->step('2026-03-03', 'give-photos', 100, 40);

        $this->artisan('ux:weekly-report')->assertExitCode(0);

        $this->assertStringContainsString('   See it: https://mod.example.org/sysadmin?tab=ux&ux_section=funnels&ux_flow=give&ux_step=give-photos&ux_period=custom&ux_from=2026-03-02&ux_to=2026-03-08', $this->text());
    }

    public function test_a_step_that_is_a_page_is_named_as_the_page(): void
    {
        $this->fullWeeks();
        $this->step('2026-02-24', 'give-mobile-photos', 100, 80);
        $this->step('2026-03-03', 'give-mobile-photos', 100, 40);

        $this->artisan('ux:weekly-report')->assertExitCode(0);

        $this->assertStringContainsString('1. Worse: the add photos page when offering something.', $this->text());
    }

    public function test_it_is_scheduled_for_monday_0740(): void
    {
        $event = collect(app(Schedule::class)->events())->first(fn ($e) => str_contains($e->command, 'ux:weekly-report'));
        $this->assertNotNull($event);
        $this->assertSame('40 7 * * 1', $event->expression);
    }
}
