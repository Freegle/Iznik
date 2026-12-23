<?php

namespace Tests\Unit\Services;

use App\Models\Group;
use App\Models\Message;
use App\Models\MessageGroup;
use App\Models\MessageOutcome;
use App\Services\ChaseUpService;
use App\Services\RepostSettings;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Log;
use Tests\TestCase;

class ChaseUpServiceTest extends TestCase
{
    protected ChaseUpService $service;

    protected function setUp(): void
    {
        parent::setUp();
        // Ensure feature flag is enabled for tests.
        config(['freegle.mail.enabled_types' => config('freegle.mail.enabled_types') . ',ChaseUp']);
        $this->service = new ChaseUpService();
    }

    /**
     * Create a chase-up eligible message: our domain, approved, max reposts reached,
     * has a chat reply old enough, no outcome.
     */
    private function createChaseCandidate(
        ?object $user = null,
        ?object $group = null,
        int $hoursOld = 500,
        int $autoreposts = 5,
        int $replyHoursAgo = 200,
    ): array {
        $domain = config('freegle.mail.user_domain', 'users.ilovefreegle.org');
        $user = $user ?? $this->createTestUser();
        $group = $group ?? $this->createTestGroup();

        $this->createMembership($user, $group, [
            'added' => now()->subDays(60),
        ]);

        $message = $this->createTestMessage($user, $group, [
            'fromaddr' => 'test-' . $user->id . '@' . $domain,
            'source' => Message::SOURCE_PLATFORM,
        ]);

        // Set arrival old enough and autoreposts at max.
        DB::table('messages_groups')
            ->where('msgid', $message->id)
            ->where('groupid', $group->id)
            ->update([
                'arrival' => now()->subHours($hoursOld),
                'autoreposts' => $autoreposts,
            ]);

        // Create a chat reply about this message.
        $replier = $this->createTestUser();
        $room = $this->createTestChatRoom($user, $replier);
        $this->createTestChatMessage($room, $replier, [
            'refmsgid' => $message->id,
            'date' => now()->subHours($replyHoursAgo),
        ]);

        return [
            'user' => $user,
            'group' => $group,
            'message' => $message,
            'replier' => $replier,
            'room' => $room,
        ];
    }

    public function test_an_intended_taken_on_a_split_post_marks_its_items_gone(): void
    {
        // TAKEN from the chase-up link is recorded here, not by the Go API, and a split post
        // is counted item by item; without its items marked gone it would count nothing.
        $message = $this->createTestMessage($this->createTestUser(), $this->createTestGroup());
        DB::table('messages_bulk_items')->insert([
            ['msgid' => $message->id, 'name' => 'Sofa', 'quantity' => 1, 'available' => 1],
            ['msgid' => $message->id, 'name' => 'Chairs', 'quantity' => 2, 'available' => 1],
        ]);
        DB::table('messages_autosplit')->insert(['msgid' => $message->id, 'state' => 'Split']);
        DB::table('messages')->where('id', $message->id)->update(['availableinitially' => 3, 'availablenow' => 3]);
        DB::table('messages_outcomes_intended')->insert([
            'msgid' => $message->id,
            'outcome' => 'Taken',
            'timestamp' => now()->subHour(),
        ]);

        $this->assertSame(1, app(ChaseUpService::class)->processIntendedOutcomes());

        $this->assertSame(0, DB::table('messages_bulk_items')->where('msgid', $message->id)->where('available', 1)->count());
        $this->assertSame(0, (int) DB::table('messages')->where('id', $message->id)->value('availablenow'));
    }

    public function test_an_intended_taken_on_a_clearance_leaves_its_items(): void
    {
        $message = $this->createTestMessage($this->createTestUser(), $this->createTestGroup());
        DB::table('messages_bulk_items')->insert(['msgid' => $message->id, 'name' => 'Desk', 'quantity' => 4, 'available' => 1]);
        DB::table('messages_outcomes_intended')->insert([
            'msgid' => $message->id,
            'outcome' => 'Taken',
            'timestamp' => now()->subHour(),
        ]);

        app(ChaseUpService::class)->processIntendedOutcomes();

        $this->assertSame(1, DB::table('messages_bulk_items')->where('msgid', $message->id)->where('available', 1)->count());
    }

    public function test_no_messages_returns_zero_stats(): void
    {
        $stats = $this->service->process();

        $this->assertEquals(0, $stats['chased']);
        $this->assertEquals(0, $stats['skipped']);
        $this->assertEquals(0, $stats['errors']);
    }

    public function test_chases_up_eligible_message(): void
    {
        $data = $this->createChaseCandidate();

        $stats = $this->service->process();

        $this->assertEquals(1, $stats['chased']);

        // Verify lastchaseup was set per-group.
        $mg = DB::table('messages_groups')
            ->where('msgid', $data['message']->id)
            ->where('groupid', $data['group']->id)
            ->first();
        $this->assertNotNull($mg->lastchaseup);
    }

    public function test_dry_run_does_not_modify_database(): void
    {
        $data = $this->createChaseCandidate();

        $stats = $this->service->process(dryRun: true);

        $this->assertEquals(1, $stats['chased']);

        // lastchaseup should still be null.
        $mg = DB::table('messages_groups')
            ->where('msgid', $data['message']->id)
            ->where('groupid', $data['group']->id)
            ->first();
        $this->assertNull($mg->lastchaseup);
    }

    public function test_skips_message_without_chat_reply(): void
    {
        $domain = config('freegle.mail.user_domain', 'users.ilovefreegle.org');
        $user = $this->createTestUser();
        $group = $this->createTestGroup();
        $this->createMembership($user, $group, [
            'added' => now()->subDays(60),
        ]);

        $message = $this->createTestMessage($user, $group, [
            'fromaddr' => 'test@' . $domain,
            'source' => Message::SOURCE_PLATFORM,
        ]);

        DB::table('messages_groups')
            ->where('msgid', $message->id)
            ->where('groupid', $group->id)
            ->update([
                'arrival' => now()->subHours(500),
                'autoreposts' => 5,
            ]);

        // No chat reply — message won't even appear in candidates (INNER JOIN).
        $stats = $this->service->process();

        $this->assertEquals(0, $stats['chased']);
    }

    public function test_skips_non_our_domain(): void
    {
        $user = $this->createTestUser();
        $group = $this->createTestGroup();
        $this->createMembership($user, $group, [
            'added' => now()->subDays(60),
        ]);

        $message = $this->createTestMessage($user, $group, [
            'fromaddr' => 'test@external.com',
            'source' => Message::SOURCE_PLATFORM,
        ]);

        DB::table('messages_groups')
            ->where('msgid', $message->id)
            ->where('groupid', $group->id)
            ->update([
                'arrival' => now()->subHours(500),
                'autoreposts' => 5,
            ]);

        $replier = $this->createTestUser();
        $room = $this->createTestChatRoom($user, $replier);
        $this->createTestChatMessage($room, $replier, [
            'refmsgid' => $message->id,
            'date' => now()->subHours(200),
        ]);

        $stats = $this->service->process();

        $this->assertEquals(0, $stats['chased']);
        $this->assertGreaterThan(0, $stats['skipped']);
    }

    public function test_skips_message_not_at_max_reposts(): void
    {
        // Only 2 autoreposts, max is 3 — canChaseup should return false.
        $data = $this->createChaseCandidate(autoreposts: 2);

        $stats = $this->service->process();

        $this->assertEquals(0, $stats['chased']);
    }

    public function test_a_post_just_past_the_chaseup_interval_is_still_fetched(): void
    {
        // The database is now asked to leave out posts whose last chase-up is too recent,
        // instead of fetching every one and discarding it. The danger in doing that is
        // asking for too little: a post left out of the fetch is never considered again,
        // so its chase-up is lost silently. The window therefore reaches back a day
        // further than the rule it stands in for.
        //
        // Defaults give an offer an interval of five days, so a chase-up sent five days
        // and an hour ago is due. It must survive the fetch.
        $data = $this->createChaseCandidate();
        DB::table('messages_groups')
            ->where('msgid', $data['message']->id)
            ->where('groupid', $data['group']->id)
            ->update(['lastchaseup' => now()->subHours(5 * 24 + 1)]);

        $stats = $this->service->process();

        $this->assertEquals(1, $stats['chased'], 'a due chase-up must not be filtered out of the fetch');
    }

    public function test_a_recently_chased_post_is_not_chased_again(): void
    {
        // The other side of the same window. This one is fetched - the window is
        // deliberately a day wider than the rule - and then declined in PHP, which is
        // the safe way round for the two to disagree.
        $data = $this->createChaseCandidate();
        DB::table('messages_groups')
            ->where('msgid', $data['message']->id)
            ->where('groupid', $data['group']->id)
            ->update(['lastchaseup' => now()->subHours(4 * 24)]);

        $stats = $this->service->process();

        $this->assertEquals(0, $stats['chased'], 'a post chased up four days ago is not due again yet');
    }

    public function test_skips_message_with_outcome(): void
    {
        $data = $this->createChaseCandidate();

        MessageOutcome::create([
            'msgid' => $data['message']->id,
            'outcome' => MessageOutcome::OUTCOME_TAKEN,
            'timestamp' => now(),
        ]);

        $stats = $this->service->process();

        $this->assertEquals(0, $stats['chased']);
    }

    public function test_skips_message_with_recent_reply(): void
    {
        // Reply only 1 hour ago — chaseup interval not met.
        $data = $this->createChaseCandidate(replyHoursAgo: 1);

        $stats = $this->service->process();

        $this->assertEquals(0, $stats['chased']);
        $this->assertGreaterThan(0, $stats['skipped']);
    }

    public function test_skips_closed_group(): void
    {
        $group = $this->createTestGroup([
            'settings' => ['closed' => true],
        ]);
        $data = $this->createChaseCandidate(group: $group);

        $stats = $this->service->process();

        $this->assertEquals(0, $stats['chased']);
    }

    public function test_skips_deleted_message(): void
    {
        $data = $this->createChaseCandidate();

        DB::table('messages')->where('id', $data['message']->id)->update([
            'deleted' => now(),
        ]);

        $stats = $this->service->process();

        $this->assertEquals(0, $stats['chased']);
    }

    public function test_skips_post_from_deleted_user(): void
    {
        $data = $this->createChaseCandidate();

        DB::table('users')->where('id', $data['user']->id)->update(['deleted' => now()]);

        $stats = $this->service->process();

        $this->assertEquals(0, $stats['chased']);
        $this->assertNull(DB::table('messages_groups')->where('msgid', $data['message']->id)->value('lastchaseup'));
    }

    public function test_skips_retracted_rippled_copy(): void
    {
        $data = $this->createChaseCandidate();

        // Rippling retracts a copy with deleted = 1 and leaves collection = Approved.
        DB::table('messages_groups')
            ->where('msgid', $data['message']->id)
            ->update(['deleted' => 1]);

        $stats = $this->service->process();

        $this->assertEquals(0, $stats['chased']);
        $this->assertNull(DB::table('messages_groups')->where('msgid', $data['message']->id)->value('lastchaseup'));
    }

    public function test_a_modmail_is_not_a_reply(): void
    {
        $data = $this->createChaseCandidate();

        DB::table('chat_messages')
            ->where('chatid', $data['room']->id)
            ->update(['type' => 'ModMail']);

        $stats = $this->service->process();

        $this->assertEquals(0, $stats['chased'], 'a post whose only chat row is a ModMail has no reply to chase');
    }

    public function test_a_recent_modmail_does_not_hide_an_old_reply(): void
    {
        $data = $this->createChaseCandidate();

        $this->createTestChatMessage($data['room'], $data['replier'], [
            'type' => 'ModMail',
            'date' => now()->subHour(),
        ]);

        $stats = $this->service->process();

        $this->assertEquals(1, $stats['chased']);
    }

    private function holdReply(array $data, string $status): void
    {
        $chatMessage = DB::table('chat_messages')->where('chatid', $data['room']->id)->first();

        DB::table('rippling_held_replies')->insert([
            'chatid' => $chatMessage->chatid,
            'chatmsgid' => $chatMessage->id,
            'msgid' => $data['message']->id,
            'replieruserid' => $data['replier']->id,
            'status' => $status,
        ]);
    }

    public function test_a_held_rippling_reply_is_not_a_reply(): void
    {
        $data = $this->createChaseCandidate();
        $this->holdReply($data, 'held');

        $stats = $this->service->process();

        $this->assertEquals(0, $stats['chased'], 'the poster has not seen a held reply, so there is nothing to chase');
    }

    public function test_a_released_rippling_reply_counts_as_a_reply(): void
    {
        $data = $this->createChaseCandidate();
        $this->holdReply($data, 'released');

        $stats = $this->service->process();

        $this->assertEquals(1, $stats['chased']);
    }

    public function test_crosspost_chased_up_once_not_per_group(): void
    {
        // A message cross-posted to two groups, both eligible for chase-up. The
        // chase-up is about the item's global outcome, so the poster must get ONE
        // email, not one per group.
        $domain = config('freegle.mail.user_domain', 'users.ilovefreegle.org');
        $user = $this->createTestUser();
        $groupA = $this->createTestGroup();
        $groupB = $this->createTestGroup();
        $this->createMembership($user, $groupA, ['added' => now()->subDays(60)]);
        $this->createMembership($user, $groupB, ['added' => now()->subDays(60)]);

        $message = $this->createTestMessage($user, $groupA, [
            'fromaddr' => 'test-' . $user->id . '@' . $domain,
            'source' => Message::SOURCE_PLATFORM,
        ]);

        // Group A row eligible (max reposts reached, old arrival).
        DB::table('messages_groups')
            ->where('msgid', $message->id)->where('groupid', $groupA->id)
            ->update(['arrival' => now()->subHours(500), 'autoreposts' => 5]);

        // Cross-post to group B, also eligible.
        MessageGroup::create([
            'msgid' => $message->id,
            'groupid' => $groupB->id,
            'collection' => MessageGroup::COLLECTION_APPROVED,
            'arrival' => now()->subHours(500),
        ]);
        DB::table('messages_groups')
            ->where('msgid', $message->id)->where('groupid', $groupB->id)
            ->update(['autoreposts' => 5]);

        // One chat reply about the item, old enough to trigger a chase-up.
        $replier = $this->createTestUser();
        $room = $this->createTestChatRoom($user, $replier);
        $this->createTestChatMessage($room, $replier, [
            'refmsgid' => $message->id,
            'date' => now()->subHours(200),
        ]);

        $stats = $this->service->process();

        // Exactly one chase-up for the single physical item, despite two groups.
        $this->assertEquals(1, $stats['chased'], 'cross-posted item must be chased up once, not once per group');

        // lastchaseup stamped on BOTH groups so neither re-fires on the next run.
        $rows = DB::table('messages_groups')->where('msgid', $message->id)->get();
        $this->assertCount(2, $rows);
        foreach ($rows as $r) {
            $this->assertNotNull($r->lastchaseup, 'lastchaseup must be set on every group of the item');
        }
    }

    /**
     * Rippling-out: a post eligible for chase-up on its home group that has also rippled
     * into another group is chased up ONCE (anchored to the home posting), and the stamp
     * lands on every group so neither re-fires.
     */
    public function test_rippled_item_chased_up_once_from_home(): void
    {
        $domain = config('freegle.mail.user_domain', 'users.ilovefreegle.org');
        $user = $this->createTestUser();
        $home = $this->createTestGroup();
        $rippled = $this->createTestGroup();
        $this->createMembership($user, $home, ['added' => now()->subDays(60)]);
        $this->createMembership($user, $rippled, ['added' => now()->subDays(60)]);

        $message = $this->createTestMessage($user, $home, [
            'fromaddr' => 'test-' . $user->id . '@' . $domain,
            'source' => Message::SOURCE_PLATFORM,
        ]);

        // Home posting: max reposts reached, old arrival, native (rippled_in=0).
        DB::table('messages_groups')
            ->where('msgid', $message->id)->where('groupid', $home->id)
            ->update(['arrival' => now()->subHours(500), 'autoreposts' => 5, 'rippled_in' => 0]);

        // Rippled-in posting: also "max reposts", but must NOT initiate a chase-up itself.
        MessageGroup::create([
            'msgid' => $message->id,
            'groupid' => $rippled->id,
            'collection' => MessageGroup::COLLECTION_APPROVED,
            'arrival' => now()->subHours(500),
        ]);
        DB::table('messages_groups')
            ->where('msgid', $message->id)->where('groupid', $rippled->id)
            ->update(['autoreposts' => 5, 'rippled_in' => 1]);

        $replier = $this->createTestUser();
        $room = $this->createTestChatRoom($user, $replier);
        $this->createTestChatMessage($room, $replier, [
            'refmsgid' => $message->id,
            'date' => now()->subHours(200),
        ]);

        $stats = $this->service->process();

        $this->assertEquals(1, $stats['chased'], 'chase-up anchored to home posting: exactly one');
        $rows = DB::table('messages_groups')->where('msgid', $message->id)->get();
        foreach ($rows as $r) {
            $this->assertNotNull($r->lastchaseup, 'lastchaseup must be set on every group of the item');
        }
    }

    /**
     * Rippling-out (defensive): a posting that exists ONLY as a rippled-in row (its home
     * posting has gone) must not initiate a chase-up — that is the home posting's job.
     */
    public function test_rippled_only_item_is_not_chased_up(): void
    {
        $domain = config('freegle.mail.user_domain', 'users.ilovefreegle.org');
        $user = $this->createTestUser();
        $rippled = $this->createTestGroup();
        $this->createMembership($user, $rippled, ['added' => now()->subDays(60)]);

        $message = $this->createTestMessage($user, $rippled, [
            'fromaddr' => 'test-' . $user->id . '@' . $domain,
            'source' => Message::SOURCE_PLATFORM,
        ]);
        DB::table('messages_groups')
            ->where('msgid', $message->id)->where('groupid', $rippled->id)
            ->update(['arrival' => now()->subHours(500), 'autoreposts' => 5, 'rippled_in' => 1]);

        $replier = $this->createTestUser();
        $room = $this->createTestChatRoom($user, $replier);
        $this->createTestChatMessage($room, $replier, [
            'refmsgid' => $message->id,
            'date' => now()->subHours(200),
        ]);

        $stats = $this->service->process();

        $this->assertEquals(0, $stats['chased'], 'a rippled-only posting must not be chased up');
    }

    /**
     * Per-group hold (Discourse 9970/2): notifyLanguishing() reads messages_groups.heldby,
     * not the removed message-wide mirror. A post cross-posted to two groups, held on only
     * one of them, must still surface the languishing, unheld copy on the OTHER group - a
     * hold on group B must not suppress group A.
     */
    public function test_notify_languishing_counts_unheld_group_when_a_different_group_is_held(): void
    {
        $domain = config('freegle.mail.user_domain', 'users.ilovefreegle.org');
        $user = $this->createTestUser();
        $groupA = $this->createTestGroup();
        $groupB = $this->createTestGroup();
        $this->createMembership($user, $groupA, ['added' => now()->subDays(60)]);
        $this->createMembership($user, $groupB, ['added' => now()->subDays(60)]);
        $holder = $this->createTestUser();

        $message = $this->createTestMessage($user, $groupA, [
            'fromaddr' => 'test-' . $user->id . '@' . $domain,
            'source' => Message::SOURCE_PLATFORM,
        ]);

        // Group A copy: languishing (old arrival, max reposts, no outcome/reply) and unheld.
        DB::table('messages_groups')
            ->where('msgid', $message->id)->where('groupid', $groupA->id)
            ->update([
                'arrival' => now()->subDays(5),
                'autoreposts' => 6,
                'msgtype' => Message::TYPE_OFFER,
            ]);

        // Cross-post to group B: also languishing, but held there.
        MessageGroup::create([
            'msgid' => $message->id,
            'groupid' => $groupB->id,
            'collection' => MessageGroup::COLLECTION_APPROVED,
            'arrival' => now()->subDays(5),
        ]);
        DB::table('messages_groups')
            ->where('msgid', $message->id)->where('groupid', $groupB->id)
            ->update([
                'autoreposts' => 6,
                'msgtype' => Message::TYPE_OFFER,
                'heldby' => $holder->id,
            ]);

        $count = $this->service->notifyLanguishing();

        // Only the unheld group A copy is counted - the hold on group B suppresses that
        // copy alone, not the whole message.
        $this->assertEquals(1, $count, 'a hold on group B must not suppress the unheld copy on group A');

        $this->assertDatabaseHas('users_notifications', [
            'touser' => $user->id,
            'type' => 'OpenPosts',
        ]);
    }

    /**
     * The membership row a post is created with has no msgtype of its own: only the
     * ripple, move and email paths fill that denormalised copy in. Reading the type
     * from the message keeps those posts eligible; reading it from the membership
     * dropped every one of them silently.
     */
    public function test_notify_languishing_counts_a_post_whose_membership_has_no_msgtype(): void
    {
        $domain = config('freegle.mail.user_domain', 'users.ilovefreegle.org');
        $user = $this->createTestUser();
        $group = $this->createTestGroup();
        $this->createMembership($user, $group, ['added' => now()->subDays(60)]);

        $message = $this->createTestMessage($user, $group, [
            'fromaddr' => 'test-' . $user->id . '@' . $domain,
            'source' => Message::SOURCE_PLATFORM,
        ]);

        DB::table('messages_groups')
            ->where('msgid', $message->id)->where('groupid', $group->id)
            ->update([
                'arrival' => now()->subDays(5),
                'autoreposts' => 6,
                'msgtype' => null,
            ]);

        $count = $this->service->notifyLanguishing();

        $this->assertEquals(1, $count, 'the post is an Offer and must be chased even with no msgtype on the membership');
        $this->assertDatabaseHas('users_notifications', [
            'touser' => $user->id,
            'type' => 'OpenPosts',
        ]);
    }

    public function test_tidy_outcomes_keeps_the_mark_completing_a_bulk_offer_adds_to_a_taken(): void
    {
        $message = $this->createTestMessage($this->createTestUser(), $this->createTestGroup());

        // Completing a bulk offer adds a Taken carrying this mark; putting the item back finds it by
        // the text, so the hourly tidy must not clear it as a dull comment.
        $outcomeId = DB::table('messages_outcomes')->insertGetId([
            'msgid' => $message->id,
            'outcome' => MessageOutcome::OUTCOME_TAKEN,
            'comments' => 'Auto-Expired',
            'timestamp' => now()->subDays(2),
        ]);

        $this->service->tidyOutcomes();

        $this->assertDatabaseHas('messages_outcomes', [
            'id' => $outcomeId,
            'outcome' => MessageOutcome::OUTCOME_TAKEN,
            'comments' => 'Auto-Expired',
        ]);
    }

    public function test_constants(): void
    {
        $this->assertEquals(90, ChaseUpService::LOOKBACK_DAYS);
        $this->assertEquals([
            'offer' => 3,
            'wanted' => 7,
            'max' => 3,
            'chaseups' => 5,
        ], RepostSettings::FALLBACK);
    }

    private function setSystemReposts(array $values): void
    {
        DB::table('config')->updateOrInsert(['key' => 'reposts'], ['value' => json_encode($values)]);
    }

    public function test_a_community_own_repost_setting_is_ignored(): void
    {
        $group = $this->createTestGroup();

        // This community asks for ten reposts before a chase-up. The system value of three applies.
        DB::table('groups')->where('id', $group->id)->update([
            'settings' => json_encode(['reposts' => ['offer' => 3, 'wanted' => 7, 'max' => 10, 'chaseups' => 5]]),
        ]);

        $this->createChaseCandidate(group: $group, autoreposts: 4);

        $this->assertEquals(1, $this->service->process()['chased']);
    }

    public function test_the_system_row_sets_how_many_reposts_come_before_a_chaseup(): void
    {
        $data = $this->createChaseCandidate(autoreposts: 3);

        $this->setSystemReposts(['offer' => 3, 'wanted' => 7, 'max' => 6, 'chaseups' => 5]);
        $this->assertEquals(0, $this->service->process()['chased'], 'three reposts is not yet six');

        $this->setSystemReposts(['offer' => 3, 'wanted' => 7, 'max' => 3, 'chaseups' => 5]);
        $this->assertEquals(1, $this->service->process()['chased']);
        $this->assertNotNull(DB::table('messages_groups')->where('msgid', $data['message']->id)->value('lastchaseup'));
    }

    public function test_the_system_row_sets_the_days_between_chaseups(): void
    {
        $data = $this->createChaseCandidate();
        DB::table('messages_groups')
            ->where('msgid', $data['message']->id)
            ->update(['lastchaseup' => now()->subDays(6)]);

        $this->setSystemReposts(['offer' => 3, 'wanted' => 7, 'max' => 3, 'chaseups' => 10]);
        $this->assertEquals(0, $this->service->process()['chased'], 'six days is inside a ten day gap');

        $this->setSystemReposts(['offer' => 3, 'wanted' => 7, 'max' => 3, 'chaseups' => 5]);
        $this->assertEquals(1, $this->service->process()['chased'], 'six days is past a five day gap');
    }

    public function test_a_missing_row_falls_back_to_the_built_in_values_and_warns(): void
    {
        DB::table('config')->where('key', 'reposts')->delete();
        Log::spy();

        $this->createChaseCandidate();

        $this->assertEquals(1, $this->service->process()['chased']);

        Log::shouldHaveReceived('warning')->withArgs(fn ($message) => str_contains($message, 'no `reposts` row'))->atLeast()->once();
    }
}
