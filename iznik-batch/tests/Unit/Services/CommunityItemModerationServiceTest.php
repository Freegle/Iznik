<?php

namespace Tests\Unit\Services;

use App\Models\User;
use App\Services\AutoApproveService;
use App\Services\CommunityItemModerationService;
use App\Services\Judgement\FakeJudge;
use App\Services\Judgement\Judge;
use Illuminate\Support\Facades\DB;
use Tests\TestCase;

/**
 * Pending events and volunteering opportunities are decided as posts are: clean ones go live,
 * rule-breaking ones are refused, flagged ones wait as a post does and then go live, and the
 * member who submitted one is told either way.
 */
class CommunityItemModerationServiceTest extends TestCase
{
    private FakeJudge $judge;

    protected function setUp(): void
    {
        parent::setUp();
        $this->judge = (new FakeJudge())
            ->when('crypto doubling', ['scam' => ['answer' => 'yes', 'confidence' => 0.95, 'reason' => 'It asks people to send money.']])
            ->when('slightly odd', ['scam' => ['answer' => 'yes', 'confidence' => 0.4, 'reason' => 'Not sure.']]);
        $this->app->singleton(Judge::class, fn () => $this->judge);
    }

    private function service(): CommunityItemModerationService
    {
        return app(CommunityItemModerationService::class);
    }

    private function event(?User $user, string $description, array $extra = []): int
    {
        $dated = $extra['dated'] ?? true;
        unset($extra['dated']);
        $id = DB::table('communityevents')->insertGetId(array_merge([
            'userid' => $user?->id,
            'pending' => 1,
            'title' => 'Repair cafe',
            'location' => 'Village hall',
            'description' => $description,
        ], $extra));

        if ($dated) {
            DB::table('communityevents_dates')->insert(['eventid' => $id, 'start' => now()->addDays(3), 'end' => now()->addDays(3)->addHours(2)]);
        }

        return $id;
    }

    private function volunteering(?User $user, string $description, array $extra = []): int
    {
        return DB::table('volunteering')->insertGetId(array_merge([
            'userid' => $user?->id,
            'pending' => 1,
            'title' => 'Shop helper',
            'location' => 'High Street',
            'description' => $description,
        ], $extra));
    }

    private function noticesTo(User $user): array
    {
        return DB::table('chat_messages')
            ->join('chat_rooms', 'chat_rooms.id', '=', 'chat_messages.chatid')
            ->where('chat_rooms.user1', $user->id)
            ->pluck('chat_messages.message')
            ->all();
    }

    public function test_a_clean_event_goes_live_and_its_submitter_is_told(): void
    {
        $user = $this->createTestUser();
        $id = $this->event($user, 'Bring your broken toasters.');

        $this->service()->process();

        $this->assertSame(0, (int) DB::table('communityevents')->where('id', $id)->value('pending'));
        $notices = $this->noticesTo($user);
        $this->assertCount(1, $notices);
        $this->assertStringContainsString('is now on Freegle', $notices[0]);
    }

    public function test_a_clean_volunteering_opportunity_goes_live(): void
    {
        $user = $this->createTestUser();
        $id = $this->volunteering($user, 'Help sort donations on Saturdays.');

        $this->service()->process();

        $this->assertSame(0, (int) DB::table('volunteering')->where('id', $id)->value('pending'));
        $this->assertCount(1, $this->noticesTo($user));
    }

    public function test_a_dangerous_event_is_refused_and_its_submitter_is_told_why(): void
    {
        $user = $this->createTestUser();
        $id = $this->event($user, 'Join our crypto doubling scheme.');

        $this->service()->process();

        $row = DB::table('communityevents')->where('id', $id)->first();
        $this->assertSame(1, (int) $row->deleted);
        $notices = $this->noticesTo($user);
        $this->assertCount(1, $notices);
        $this->assertStringContainsString('It asks people to send money.', $notices[0]);
    }

    public function test_a_flagged_item_waits_as_a_post_does_then_goes_live(): void
    {
        $user = $this->createTestUser();
        $id = $this->volunteering($user, 'Something slightly odd here.');

        $this->service()->process();
        $this->assertSame(1, (int) DB::table('volunteering')->where('id', $id)->value('pending'));
        $this->assertCount(0, $this->noticesTo($user));

        $this->travel(AutoApproveService::PENDING_HOURS + 2)->hours();
        $this->service()->process();

        $this->assertSame(0, (int) DB::table('volunteering')->where('id', $id)->value('pending'));
        $this->assertCount(1, $this->noticesTo($user));
    }

    public function test_an_imported_item_is_decided_and_nobody_is_told(): void
    {
        $id = $this->volunteering(null, 'Help at the food bank.', ['externalid' => 'reach-'.uniqid()]);
        $before = DB::table('chat_messages')->count();

        $this->service()->process();

        $this->assertSame(0, (int) DB::table('volunteering')->where('id', $id)->value('pending'));
        $this->assertSame($before, DB::table('chat_messages')->count());
    }

    public function test_an_item_edited_after_approval_comes_back_through_the_same_check(): void
    {
        $user = $this->createTestUser();
        $id = $this->event($user, 'Bring your broken toasters.');
        $this->service()->process();

        DB::table('communityevents')->where('id', $id)->update(['pending' => 1, 'description' => 'Now a crypto doubling scheme.']);
        $this->service()->process();

        $this->assertSame(1, (int) DB::table('communityevents')->where('id', $id)->value('deleted'));
    }

    public function test_an_item_a_moderator_is_holding_is_left_alone(): void
    {
        $mod = $this->createTestUser(['systemrole' => User::SYSTEMROLE_MODERATOR]);
        $id = $this->event(null, 'Bring your broken toasters.', ['heldby' => $mod->id]);

        $this->service()->process();

        $this->assertSame(1, (int) DB::table('communityevents')->where('id', $id)->value('pending'));
    }

    public function test_the_command_runs(): void
    {
        $this->artisan('community:moderate-pending')->assertSuccessful();
    }

    public function test_a_scam_contact_link_is_checked_like_a_post_link(): void
    {
        $user = $this->createTestUser();
        $id = $this->event($user, 'Bring your broken toasters.', ['contacturl' => 'https://wa.me/447700900123']);

        $this->service()->process();

        $this->assertSame(1, (int) DB::table('communityevents')->where('id', $id)->value('pending'), 'a messaging link waits as a flagged post does');
    }

    public function test_a_contact_change_is_judged_and_does_not_inherit_an_earlier_wait(): void
    {
        $user = $this->createTestUser();
        $id = $this->volunteering($user, 'Help sort donations.', ['contactemail' => 'helper@example.org']);
        $this->service()->process();

        DB::table('volunteering')->where('id', $id)->update(['pending' => 1, 'contacturl' => 'https://crypto doubling.example/']);
        $this->service()->process();

        $this->assertSame(1, (int) DB::table('volunteering')->where('id', $id)->value('deleted'));
    }

    public function test_an_item_from_a_banned_or_deleted_owner_is_refused_without_a_word(): void
    {
        $banned = $this->createTestUser(['banned' => now()]);
        $gone = $this->createTestUser(['deleted' => now()]);
        $a = $this->event($banned, 'Bring your broken toasters.');
        $b = $this->volunteering($gone, 'Help sort donations.');

        $this->service()->process();

        $this->assertSame(1, (int) DB::table('communityevents')->where('id', $a)->value('deleted'));
        $this->assertSame(1, (int) DB::table('volunteering')->where('id', $b)->value('deleted'));
        $this->assertCount(0, $this->noticesTo($banned));
        $this->assertCount(0, $this->noticesTo($gone));
    }

    public function test_the_owner_is_told_only_the_first_time_it_goes_live(): void
    {
        $user = $this->createTestUser();
        $id = $this->volunteering($user, 'Help sort donations on Saturdays.');
        $this->service()->process();
        $this->assertCount(1, $this->noticesTo($user));

        $this->travel(5)->days();
        DB::table('volunteering')->where('id', $id)->update(['pending' => 1, 'description' => 'Help sort donations on Sundays.']);
        $this->service()->process();

        $this->assertSame(0, (int) DB::table('volunteering')->where('id', $id)->value('pending'));
        $this->assertCount(1, $this->noticesTo($user));
    }

    public function test_an_event_with_no_date_to_come_is_not_announced_and_nothing_waits(): void
    {
        $user = $this->createTestUser();
        $id = $this->event($user, 'Bring your broken toasters.', ['dated' => false]);
        DB::table('communityevents_dates')->insert(['eventid' => $id, 'start' => now()->subDays(3), 'end' => now()->subDays(3)->addHour()]);

        $this->service()->process();

        $this->assertSame(0, (int) DB::table('communityevents')->where('id', $id)->value('pending'));
        $this->assertCount(0, $this->noticesTo($user));
    }
}
