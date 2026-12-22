<?php

namespace Tests\Unit\Services;

use App\Mail\Message\DeadlineReached;
use App\Models\Message;
use App\Models\MessageGroup;
use App\Models\MessageOutcome;
use App\Services\MessageExpiryService;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Mail;
use Tests\TestCase;

class MessageExpiryServiceTest extends TestCase
{
    protected MessageExpiryService $service;

    protected function setUp(): void
    {
        parent::setUp();
        // Ensure feature flag is enabled for tests.
        config(['freegle.mail.enabled_types' => config('freegle.mail.enabled_types') . ',MessageExpiry']);
        $this->service = new MessageExpiryService();
    }

    public function test_deadline_expired_post_keeps_its_expired_outcome_so_the_extend_link_can_work(): void
    {
        Mail::fake();

        $user = $this->createTestUser();
        $group = $this->createTestGroup();
        $this->createMembership($user, $group);

        $message = $this->createTestMessage($user, $group);
        $message->deadline = now()->subDays(1)->format('Y-m-d');
        $message->save();

        // The 03:00 schedule runs the deadline pass and then the age pass in one command.
        $this->service->processDeadlineExpired();
        $this->service->processExpiredFromSpatialIndex();

        // The DeadlineReached email offers Extend, and extending only works by removing an
        // Expired outcome, so it has to still be there.
        $this->assertDatabaseHas('messages_outcomes', [
            'msgid' => $message->id,
            'outcome' => MessageOutcome::OUTCOME_EXPIRED,
            'comments' => null,
        ]);
        $this->assertEquals(
            0,
            (int) DB::table('messages_outcomes')->where('msgid', $message->id)->value('feedback'),
            'the deadline pass writes no member words, so it is not counted or listed as feedback'
        );
        $this->assertDatabaseMissing('messages_outcomes', [
            'msgid' => $message->id,
            'outcome' => MessageOutcome::OUTCOME_WITHDRAWN,
        ]);
    }

    public function test_process_deadline_expired_with_no_messages(): void
    {
        $stats = $this->service->processDeadlineExpired();

        $this->assertEquals(0, $stats['processed']);
        $this->assertEquals(0, $stats['emails_sent']);
        $this->assertEquals(0, $stats['errors']);
    }

    public function test_process_deadline_expired_sends_email(): void
    {
        Mail::fake();

        $user = $this->createTestUser();
        $group = $this->createTestGroup();
        $this->createMembership($user, $group);

        $message = $this->createTestMessage($user, $group);

        // Set deadline to yesterday.
        $message->deadline = now()->subDays(1)->format('Y-m-d');
        $message->save();

        $stats = $this->service->processDeadlineExpired();

        $this->assertEquals(1, $stats['processed']);
        $this->assertEquals(1, $stats['emails_sent']);
        $this->assertEquals(0, $stats['errors']);

        Mail::assertSent(DeadlineReached::class);

        // Verify outcome was created.
        $this->assertDatabaseHas('messages_outcomes', [
            'msgid' => $message->id,
            'outcome' => MessageOutcome::OUTCOME_EXPIRED,
        ]);
    }

    public function test_process_deadline_expired_skips_messages_with_outcome(): void
    {
        Mail::fake();

        $user = $this->createTestUser();
        $group = $this->createTestGroup();
        $this->createMembership($user, $group);

        $message = $this->createTestMessage($user, $group);

        // Set deadline to yesterday and add an outcome.
        $message->deadline = now()->subDays(1)->format('Y-m-d');
        $message->save();

        MessageOutcome::create([
            'msgid' => $message->id,
            'outcome' => MessageOutcome::OUTCOME_TAKEN,
            'timestamp' => now(),
        ]);

        $stats = $this->service->processDeadlineExpired();

        $this->assertEquals(0, $stats['processed']);
        Mail::assertNothingSent();
    }

    public function test_process_deadline_expired_skips_future_deadline(): void
    {
        Mail::fake();

        $user = $this->createTestUser();
        $group = $this->createTestGroup();
        $this->createMembership($user, $group);

        $message = $this->createTestMessage($user, $group);

        // Set deadline to tomorrow.
        $message->deadline = now()->addDays(1)->format('Y-m-d');
        $message->save();

        $stats = $this->service->processDeadlineExpired();

        $this->assertEquals(0, $stats['processed']);
        Mail::assertNothingSent();
    }

    public function test_process_deadline_expired_skips_user_without_email(): void
    {
        Mail::fake();

        $user = $this->createTestUser();
        $group = $this->createTestGroup();
        $this->createMembership($user, $group);

        $message = $this->createTestMessage($user, $group);

        // Set deadline to yesterday.
        $message->deadline = now()->subDays(1)->format('Y-m-d');
        $message->save();

        // Remove user's email.
        DB::table('users_emails')->where('userid', $user->id)->delete();

        $stats = $this->service->processDeadlineExpired();

        $this->assertEquals(1, $stats['processed']);
        $this->assertEquals(0, $stats['emails_sent']);
        Mail::assertNothingSent();
    }

    public function test_multi_group_message_processed_once(): void
    {
        Mail::fake();

        $user = $this->createTestUser();
        $group1 = $this->createTestGroup();
        $group2 = $this->createTestGroup();
        $this->createMembership($user, $group1);
        $this->createMembership($user, $group2);

        $message = $this->createTestMessage($user, $group1);

        // Add the same message to a second group.
        DB::table('messages_groups')->insert([
            'msgid' => $message->id,
            'groupid' => $group2->id,
            'collection' => 'Approved',
            'arrival' => now(),
        ]);

        $message->deadline = now()->subDays(1)->format('Y-m-d');
        $message->save();

        $stats = $this->service->processDeadlineExpired();

        // Message in 2 groups must only be processed once.
        $this->assertEquals(1, $stats['processed']);
        $this->assertEquals(1, $stats['emails_sent']);
        $this->assertEquals(1, MessageOutcome::where('msgid', $message->id)->count());

        Mail::assertSent(DeadlineReached::class, 1);
    }

    /**
     * A post with no group row is not on the site, so there is nothing to expire
     * it off. The candidate query used to get this from an INNER JOIN to
     * messages_groups; it now gets it from a WHERE EXISTS, and the two have to
     * agree.
     */
    public function test_message_with_no_group_is_not_expired(): void
    {
        Mail::fake();

        $user = $this->createTestUser();
        $group = $this->createTestGroup();
        $this->createMembership($user, $group);

        $message = $this->createTestMessage($user, $group);
        $message->deadline = now()->subDays(1)->format('Y-m-d');
        $message->save();

        DB::table('messages_groups')->where('msgid', $message->id)->delete();

        $stats = $this->service->processDeadlineExpired();

        $this->assertEquals(0, $stats['processed']);
        $this->assertEquals(0, MessageOutcome::where('msgid', $message->id)->count());
        Mail::assertNothingSent();
    }

    /**
     * @return array{0: Message, 1: \App\Models\User}
     */
    private function expiredDeadlineMessage(): array
    {
        $user = $this->createTestUser();
        $group = $this->createTestGroup();
        $this->createMembership($user, $group);

        $message = $this->createTestMessage($user, $group);
        $message->deadline = now()->subDays(1)->format('Y-m-d');
        $message->save();

        return [$message, $user];
    }

    private function assertNotExpiredOrMailed(Message $message): void
    {
        $stats = $this->service->processDeadlineExpired();

        $this->assertEquals(0, $stats['processed']);
        $this->assertEquals(0, $stats['emails_sent']);
        $this->assertEquals(0, MessageOutcome::where('msgid', $message->id)->count());
        Mail::assertNothingSent();
    }

    public function test_deleted_message_is_not_expired_or_mailed(): void
    {
        Mail::fake();
        [$message] = $this->expiredDeadlineMessage();
        DB::table('messages')->where('id', $message->id)->update(['deleted' => now()]);

        $this->assertNotExpiredOrMailed($message);
    }

    public function test_message_not_in_the_approved_collection_is_not_expired_or_mailed(): void
    {
        Mail::fake();
        [$message] = $this->expiredDeadlineMessage();
        DB::table('messages_groups')->where('msgid', $message->id)->update(['collection' => 'Pending']);

        $this->assertNotExpiredOrMailed($message);
    }

    public function test_retracted_rippled_copy_alone_is_not_expired_or_mailed(): void
    {
        Mail::fake();
        [$message] = $this->expiredDeadlineMessage();
        DB::table('messages_groups')->where('msgid', $message->id)->update(['deleted' => 1]);

        $this->assertNotExpiredOrMailed($message);
    }

    public function test_message_from_a_deleted_user_is_not_expired_or_mailed(): void
    {
        Mail::fake();
        [$message, $user] = $this->expiredDeadlineMessage();
        DB::table('users')->where('id', $user->id)->update(['deleted' => now()]);

        $this->assertNotExpiredOrMailed($message);
    }

    public function test_live_approved_posting_still_expires_beside_a_retracted_copy(): void
    {
        Mail::fake();
        [$message] = $this->expiredDeadlineMessage();
        $other = $this->createTestGroup();
        DB::table('messages_groups')->insert([
            'msgid' => $message->id,
            'groupid' => $other->id,
            'collection' => 'Approved',
            'arrival' => now()->subDays(2),
            'rippled_in' => 1,
            'deleted' => 1,
        ]);

        $stats = $this->service->processDeadlineExpired();

        $this->assertEquals(1, $stats['processed']);
        $this->assertEquals(1, MessageOutcome::where('msgid', $message->id)->count());
    }

    /**
     * The candidate ids are collected in one pass and the full models fetched in
     * chunks, so a candidate set that straddles a chunk boundary must still be
     * processed in full.
     */
    public function test_every_candidate_is_processed_across_chunk_boundaries(): void
    {
        Mail::fake();

        $user = $this->createTestUser();
        $group = $this->createTestGroup();
        $this->createMembership($user, $group);

        $deadline = now()->subDays(1)->format('Y-m-d');
        $wanted = MessageExpiryService::EXPIRE_CHUNK + 2;

        // The same rows createTestMessage() would make, inserted in two
        // statements rather than four queries per post: this test is about
        // the count, and 2,000 round trips to make 502 posts was most of its
        // running time.
        $rows = [];
        for ($i = 0; $i < $wanted; $i++) {
            $rows[] = [
                'type' => Message::TYPE_OFFER,
                'fromuser' => $user->id,
                'subject' => 'OFFER: Test Item (TestLocation)',
                'textbody' => 'This is a test offer message.',
                'source' => 'Platform',
                'date' => now(),
                'arrival' => now(),
                'lat' => $group->lat,
                'lng' => $group->lng,
                'deadline' => $deadline,
            ];
        }
        DB::table('messages')->insert($rows);
        $msgids = DB::table('messages')->where('fromuser', $user->id)->pluck('id');
        $this->assertCount($wanted, $msgids);
        DB::table('messages_groups')->insert($msgids->map(fn ($id) => [
            'msgid' => $id,
            'groupid' => $group->id,
            'collection' => MessageGroup::COLLECTION_APPROVED,
            'arrival' => now(),
        ])->all());

        // Dry run: this is about the chunking, and writing 502 outcomes and
        // sending 502 mails to prove it would only make the test slow.
        $stats = $this->service->processDeadlineExpired(true);

        $this->assertEquals($wanted, $stats['processed']);
    }

    public function test_expiry_clears_messages_outcomes_intended(): void
    {
        Mail::fake();

        $user = $this->createTestUser();
        $group = $this->createTestGroup();
        $this->createMembership($user, $group);

        $message = $this->createTestMessage($user, $group);

        $message->deadline = now()->subDays(1)->format('Y-m-d');
        $message->save();

        // Create a pre-existing intended outcome.
        DB::table('messages_outcomes_intended')->insert([
            'msgid' => $message->id,
            'outcome' => MessageOutcome::OUTCOME_TAKEN,
            'timestamp' => now(),
        ]);

        $stats = $this->service->processDeadlineExpired();

        $this->assertEquals(1, $stats['processed']);

        // Intended outcome must be cleared.
        $this->assertDatabaseMissing('messages_outcomes_intended', ['msgid' => $message->id]);

        // Real outcome must be created.
        $this->assertDatabaseHas('messages_outcomes', [
            'msgid' => $message->id,
            'outcome' => MessageOutcome::OUTCOME_EXPIRED,
        ]);
    }

    public function test_process_expired_from_spatial_index_acts_on_already_expired(): void
    {
        $user = $this->createTestUser();
        $group = $this->createTestGroup();
        $this->createMembership($user, $group);

        $message = $this->createTestMessage($user, $group);

        // Existing EXPIRED outcome, written by the deadline-expiry path on an earlier day.
        MessageOutcome::create([
            'msgid' => $message->id,
            'outcome' => MessageOutcome::OUTCOME_EXPIRED,
            // Written on an earlier day: the age pass leaves an Expired outcome written today alone so Extend can work.
            'timestamp' => now()->subDays(2),
        ]);

        // Spatial index entry waiting for cleanup.
        DB::table('messages_spatial')->insert([
            'msgid' => $message->id,
            'point' => DB::raw("ST_GeomFromText('POINT(0 0)', 3857)"),
            'successful' => 0,
        ]);

        $count = $this->service->processExpiredFromSpatialIndex();

        $this->assertEquals(1, $count);

        // V1 mark() does DELETE FROM messages_outcomes before INSERT, so the
        // Expired row is replaced by the Withdrawn "Auto-expired" — exactly one
        // outcome row should remain. Leaving both would cause the Go outcome
        // handler to return 409 when the owner later tries to mark Taken.
        $this->assertEquals(
            1,
            MessageOutcome::where('msgid', $message->id)->count(),
            'processMessageExpiry must replace existing outcomes, not stack them'
        );
        $this->assertDatabaseHas('messages_outcomes', [
            'msgid' => $message->id,
            'outcome' => MessageOutcome::OUTCOME_WITHDRAWN,
            'comments' => 'Auto-expired',
        ]);
        $this->assertDatabaseMissing('messages_outcomes', [
            'msgid' => $message->id,
            'outcome' => MessageOutcome::OUTCOME_EXPIRED,
        ]);

        // Spatial entry deleted.
        $this->assertDatabaseMissing('messages_spatial', [
            'msgid' => $message->id,
        ]);
    }

    /**
     * Regression: a message that hits the deadline-expiry path and then, on a later day, the
     * spatial-index expiry path must end up with exactly one outcome row. Duplicate
     * (Expired + Withdrawn) rows would make the Go API answer 409 when the owner
     * tried to mark the post Taken.
     */
    public function test_deadline_then_spatial_expiry_leaves_single_outcome(): void
    {
        Mail::fake();

        $user = $this->createTestUser();
        $group = $this->createTestGroup();
        $this->createMembership($user, $group);

        $message = $this->createTestMessage($user, $group);
        $message->deadline = now()->subDays(1)->format('Y-m-d');
        $message->save();

        // Spatial index entry — present so the second-phase cleanup picks the
        // message up after the deadline path marks it Expired.
        DB::table('messages_spatial')->insert([
            'msgid' => $message->id,
            'point' => DB::raw("ST_GeomFromText('POINT(0 0)', 3857)"),
            'successful' => 0,
        ]);

        // Phase 1 — deadline expiry inserts the EXPIRED outcome.
        $stats = $this->service->processDeadlineExpired();
        $this->assertEquals(1, $stats['processed']);

        // Phase 2 — spatial-index expiry runs next. The Expired outcome is fresh, so it leaves the post
        // alone: the deadline email offers Extend, which works by removing that outcome.
        $count = $this->service->processExpiredFromSpatialIndex();
        $this->assertEquals(0, $count);
        $this->assertDatabaseHas('messages_outcomes', [
            'msgid' => $message->id,
            'outcome' => MessageOutcome::OUTCOME_EXPIRED,
        ]);

        // A day later the age pass does withdraw it, replacing the Expired row rather than appending
        // Withdrawn.
        MessageOutcome::where('msgid', $message->id)->update(['timestamp' => now()->subDays(2)]);
        $count = $this->service->processExpiredFromSpatialIndex();
        $this->assertEquals(1, $count);

        $this->assertEquals(
            1,
            MessageOutcome::where('msgid', $message->id)->count(),
            'a message hitting both expiry paths must keep a single outcome row'
        );
        $this->assertDatabaseHas('messages_outcomes', [
            'msgid' => $message->id,
            'outcome' => MessageOutcome::OUTCOME_WITHDRAWN,
            'comments' => 'Auto-expired',
        ]);
    }

    public function test_process_expired_from_spatial_index_no_op_for_fresh_message(): void
    {
        $user = $this->createTestUser();
        $group = $this->createTestGroup();
        $this->createMembership($user, $group);

        // Default group has no custom settings → OFFER expiretime = GREATEST(90, 3*(5+1)) = 90.
        // A message with today's arrival is 0 days old, so the virtual-expiry filter doesn't fire.
        $message = $this->createTestMessage($user, $group);

        DB::table('messages_spatial')->insert([
            'msgid' => $message->id,
            'point' => DB::raw("ST_GeomFromText('POINT(0 0)', 3857)"),
            'successful' => 0,
        ]);

        $count = $this->service->processExpiredFromSpatialIndex();

        $this->assertEquals(0, $count);
        $this->assertDatabaseMissing('messages_outcomes', [
            'msgid' => $message->id,
        ]);
        $this->assertDatabaseHas('messages_spatial', [
            'msgid' => $message->id,
        ]);
    }

    public function test_aged_post_expires_even_when_its_spatial_row_is_gone(): void
    {
        // The spatial index only keeps posts from the last 31 days, so a post whose expiry
        // threshold is longer than that lost its spatial row before it ever came due. The
        // expiry job used to read its candidates from that index, so such a post was never
        // withdrawn: tens of thousands of live posts three months to a year old on
        // production (Discourse 9808/806). Candidates come from the live postings now.
        $user = $this->createTestUser();
        $group = $this->createTestGroup([
            'settings' => [
                'maxagetoshow' => 45,
            ],
        ]);
        $this->createMembership($user, $group);

        // 46 days on the group: past the 45-day threshold, and past the 31-day spatial window.
        $message = $this->createTestMessage($user, $group, ['arrival' => now()->subDays(46)]);
        $this->assertDatabaseMissing('messages_spatial', ['msgid' => $message->id]);

        $count = $this->service->processExpiredFromSpatialIndex();

        $this->assertEquals(1, $count);
        $this->assertDatabaseHas('messages_outcomes', [
            'msgid' => $message->id,
            'outcome' => MessageOutcome::OUTCOME_WITHDRAWN,
            'comments' => 'Auto-expired',
        ]);
    }

    public function test_post_older_than_spatial_window_but_inside_threshold_is_left_alone(): void
    {
        // Older than the 31-day spatial window, but the group gives it 90 days: nothing to do.
        $user = $this->createTestUser();
        $group = $this->createTestGroup([
            'settings' => [
                'maxagetoshow' => 90,
            ],
        ]);
        $this->createMembership($user, $group);

        $message = $this->createTestMessage($user, $group, ['arrival' => now()->subDays(40)]);

        $count = $this->service->processExpiredFromSpatialIndex();

        $this->assertEquals(0, $count);
        $this->assertDatabaseMissing('messages_outcomes', ['msgid' => $message->id]);
    }

    public function test_process_expired_from_spatial_index_virtual_expiry_by_age(): void
    {
        $user = $this->createTestUser();

        // Group with maxagetoshow=30 and reposts that yield 3*(3+1)=12 → expiretime = 30.
        $group = $this->createTestGroup([
            'settings' => [
                'maxagetoshow' => 30,
            ],
        ]);
        $this->createMembership($user, $group);

        // Group arrival 31 days ago → past expiretime.
        $arrival = now()->subDays(31);
        $message = $this->createTestMessage($user, $group, ['arrival' => $arrival]);

        DB::table('messages_spatial')->insert([
            'msgid' => $message->id,
            'point' => DB::raw("ST_GeomFromText('POINT(0 0)', 3857)"),
            'successful' => 0,
        ]);

        $count = $this->service->processExpiredFromSpatialIndex();

        $this->assertEquals(1, $count);

        // V1 inserts only an OUTCOME_WITHDRAWN "Auto-expired"; the virtual EXPIRED is never persisted.
        $this->assertDatabaseHas('messages_outcomes', [
            'msgid' => $message->id,
            'outcome' => MessageOutcome::OUTCOME_WITHDRAWN,
            'comments' => 'Auto-expired',
        ]);
        $this->assertDatabaseMissing('messages_outcomes', [
            'msgid' => $message->id,
            'outcome' => MessageOutcome::OUTCOME_EXPIRED,
        ]);
        $this->assertDatabaseMissing('messages_spatial', [
            'msgid' => $message->id,
        ]);
    }

    public function test_process_expired_from_spatial_index_respects_reposts_when_maxagetoshow_zero(): void
    {
        $user = $this->createTestUser();

        // maxagetoshow=0 means reposts-based expiry alone. That is the system setting, 3 days
        // for an OFFER and 3 reposts: 3*(3+1) = 12 days. The community's own reposts setting
        // (4 days, 5 reposts, which would be 24) is ignored.
        $group = $this->createTestGroup([
            'settings' => [
                'maxagetoshow' => 0,
                'reposts' => ['offer' => 4, 'wanted' => 7, 'max' => 5, 'chaseups' => 5],
            ],
        ]);
        $this->createMembership($user, $group);

        $youngMsg = $this->createTestMessage($user, $group, [
            'type' => Message::TYPE_OFFER,
            'arrival' => now()->subDays(10),
        ]);
        $oldMsg = $this->createTestMessage($user, $group, [
            'type' => Message::TYPE_OFFER,
            'arrival' => now()->subDays(14),
        ]);

        foreach ([$youngMsg, $oldMsg] as $m) {
            DB::table('messages_spatial')->insert([
                'msgid' => $m->id,
                'point' => DB::raw("ST_GeomFromText('POINT(0 0)', 3857)"),
                'successful' => 0,
            ]);
        }

        $count = $this->service->processExpiredFromSpatialIndex();

        $this->assertEquals(1, $count);
        $this->assertDatabaseMissing('messages_outcomes', ['msgid' => $youngMsg->id]);
        $this->assertDatabaseHas('messages_outcomes', [
            'msgid' => $oldMsg->id,
            'outcome' => MessageOutcome::OUTCOME_WITHDRAWN,
            'comments' => 'Auto-expired',
        ]);
    }

    public function test_the_system_row_sets_the_repost_lifetime(): void
    {
        $user = $this->createTestUser();
        $group = $this->createTestGroup(['settings' => ['maxagetoshow' => 0]]);
        $this->createMembership($user, $group);

        $offer = $this->createTestMessage($user, $group, ['type' => Message::TYPE_OFFER, 'arrival' => now()->subDays(14)]);
        $wanted = $this->createTestMessage($user, $group, ['type' => Message::TYPE_WANTED, 'arrival' => now()->subDays(14)]);

        // 3 days and 3 reposts: an OFFER lasts 12 days, a WANTED (7 days) lasts 28. Only the OFFER is out.
        $this->assertEquals(1, $this->service->processExpiredFromSpatialIndex());
        $this->assertDatabaseHas('messages_outcomes', ['msgid' => $offer->id, 'comments' => 'Auto-expired']);
        $this->assertDatabaseMissing('messages_outcomes', ['msgid' => $wanted->id]);

        // Change the row and the lifetime follows: a WANTED now lasts 4*(1+1) = 8 days, so at 14 it is out.
        DB::table('config')->where('key', 'reposts')->update(['value' => json_encode(['offer' => 3, 'wanted' => 4, 'max' => 1, 'chaseups' => 5])]);
        $this->assertEquals(1, $this->service->processExpiredFromSpatialIndex());
        $this->assertDatabaseHas('messages_outcomes', ['msgid' => $wanted->id, 'comments' => 'Auto-expired']);
    }

    public function test_process_expired_from_spatial_index_skips_when_recent_chat_reply(): void
    {
        $user = $this->createTestUser();
        $other = $this->createTestUser();
        $group = $this->createTestGroup([
            'settings' => [
                'maxagetoshow' => 30,
            ],
        ]);
        $this->createMembership($user, $group);

        $message = $this->createTestMessage($user, $group, ['arrival' => now()->subDays(31)]);

        DB::table('messages_spatial')->insert([
            'msgid' => $message->id,
            'point' => DB::raw("ST_GeomFromText('POINT(0 0)', 3857)"),
            'successful' => 0,
        ]);

        // A chat room with a recent reply (last 6 days) referencing this msg.
        $chatid = DB::table('chat_rooms')->insertGetId([
            'chattype' => 'User2User',
            'user1' => $user->id,
            'user2' => $other->id,
            'latestmessage' => now(),
        ]);
        DB::table('chat_messages')->insert([
            'chatid' => $chatid,
            'userid' => $other->id,
            'refmsgid' => $message->id,
            'type' => 'Default',
            'message' => 'Interested!',
            'date' => now()->subDays(1),
        ]);

        $count = $this->service->processExpiredFromSpatialIndex();

        $this->assertEquals(0, $count);
        $this->assertDatabaseMissing('messages_outcomes', ['msgid' => $message->id]);
        $this->assertDatabaseHas('messages_spatial', ['msgid' => $message->id]);
    }

    public function test_process_expired_from_spatial_index_skips_when_promised(): void
    {
        $user = $this->createTestUser();
        $other = $this->createTestUser();
        $group = $this->createTestGroup([
            'settings' => [
                'maxagetoshow' => 30,
            ],
        ]);
        $this->createMembership($user, $group);

        $message = $this->createTestMessage($user, $group, ['arrival' => now()->subDays(31)]);

        DB::table('messages_spatial')->insert([
            'msgid' => $message->id,
            'point' => DB::raw("ST_GeomFromText('POINT(0 0)', 3857)"),
            'successful' => 0,
        ]);

        DB::table('messages_promises')->insert([
            'msgid' => $message->id,
            'userid' => $other->id,
            'promisedat' => now(),
        ]);

        $count = $this->service->processExpiredFromSpatialIndex();

        $this->assertEquals(0, $count);
        $this->assertDatabaseMissing('messages_outcomes', ['msgid' => $message->id]);
        $this->assertDatabaseHas('messages_spatial', ['msgid' => $message->id]);
    }

    public function test_process_expired_from_spatial_index_dry_run_writes_nothing(): void
    {
        $user = $this->createTestUser();
        $group = $this->createTestGroup([
            'settings' => [
                'maxagetoshow' => 30,
            ],
        ]);
        $this->createMembership($user, $group);

        $message = $this->createTestMessage($user, $group, ['arrival' => now()->subDays(31)]);

        DB::table('messages_spatial')->insert([
            'msgid' => $message->id,
            'point' => DB::raw("ST_GeomFromText('POINT(0 0)', 3857)"),
            'successful' => 0,
        ]);

        $count = $this->service->processExpiredFromSpatialIndex(true);

        $this->assertEquals(1, $count);
        $this->assertDatabaseMissing('messages_outcomes', ['msgid' => $message->id]);
        $this->assertDatabaseHas('messages_spatial', ['msgid' => $message->id]);
    }

    public function test_process_expired_from_spatial_index_skips_taken_outcome(): void
    {
        $user = $this->createTestUser();
        $group = $this->createTestGroup();
        $this->createMembership($user, $group);

        $message = $this->createTestMessage($user, $group);

        // Existing TAKEN outcome (not EXPIRED) — V1 also no-op.
        MessageOutcome::create([
            'msgid' => $message->id,
            'outcome' => MessageOutcome::OUTCOME_TAKEN,
            'timestamp' => now(),
        ]);

        DB::table('messages_spatial')->insert([
            'msgid' => $message->id,
            'point' => DB::raw("ST_GeomFromText('POINT(0 0)', 3857)"),
            'successful' => 0,
        ]);

        $count = $this->service->processExpiredFromSpatialIndex();

        $this->assertEquals(0, $count);
        $this->assertEquals(1, MessageOutcome::where('msgid', $message->id)->count());
        $this->assertEquals(MessageOutcome::OUTCOME_TAKEN, MessageOutcome::where('msgid', $message->id)->first()->outcome);
    }

    public function test_expire_lookback_days_constant(): void
    {
        $this->assertEquals(90, MessageExpiryService::EXPIRE_LOOKBACK_DAYS);
    }

    /**
     * Regression: WANTED posts older than maxagetoshow must expire.
     *
     * V1 applies the same formula symmetrically to both types: interval × (max+1).
     * The bug was that the batch SQL fallback defaults used V1 Message::getPublic()'s
     * own incorrect fallbacks (wanted=14, max=10) instead of Group::defaultSettings
     * (wanted=7, max=5). For groups without stored reposts settings this inflated the
     * WANTED threshold from GREATEST(90, 7*6)=90 to GREATEST(90, 14*11)=154, leaving
     * posts hidden from display for months before auto-expiry.
     *
     * Fix: SQL fallbacks now match Group::defaultSettings (wanted=7, max=5).
     * With those defaults: WANTED threshold = GREATEST(90, 7*(5+1)) = 90 days.
     */
    public function test_wanted_post_expires_after_maxagetoshow_threshold(): void
    {
        $user = $this->createTestUser();
        // Default group (no custom settings) → maxagetoshow=90, reposts.offer=3,
        // reposts.wanted=7, max=5 (Group::defaultSettings).
        $group = $this->createTestGroup();
        $this->createMembership($user, $group);

        // Both posts are 95 days old — past GREATEST(90, 7*(5+1))=90 threshold.
        $arrival = now()->subDays(95);

        $offer = $this->createTestMessage($user, $group, [
            'type' => Message::TYPE_OFFER,
            'arrival' => $arrival,
        ]);
        $wanted = $this->createTestMessage($user, $group, [
            'type' => Message::TYPE_WANTED,
            'subject' => 'WANTED: Some Item (TestLocation)',
            'arrival' => $arrival,
        ]);

        foreach ([$offer, $wanted] as $m) {
            DB::table('messages_spatial')->insert([
                'msgid' => $m->id,
                'point' => DB::raw("ST_GeomFromText('POINT(0 0)', 3857)"),
                'successful' => 0,
            ]);
        }

        $count = $this->service->processExpiredFromSpatialIndex();

        // Both OFFER and WANTED must be expired after crossing maxagetoshow.
        $this->assertEquals(2, $count);

        $this->assertDatabaseHas('messages_outcomes', [
            'msgid' => $offer->id,
            'outcome' => MessageOutcome::OUTCOME_WITHDRAWN,
            'comments' => 'Auto-expired',
        ]);
        $this->assertDatabaseHas('messages_outcomes', [
            'msgid' => $wanted->id,
            'outcome' => MessageOutcome::OUTCOME_WITHDRAWN,
            'comments' => 'Auto-expired',
        ]);
        $this->assertDatabaseMissing('messages_spatial', ['msgid' => $offer->id]);
        $this->assertDatabaseMissing('messages_spatial', ['msgid' => $wanted->id]);
    }

    /**
     * Regression: expiry must use the MOST GENEROUS group, matching the
     * expiresat the Go API shows the poster. A rippled-in copy on a group
     * with maxagetoshow=0 (18-day threshold) must not expire a message whose
     * home group still gives it 90 days.
     */
    public function test_most_generous_group_governs_expiry(): void
    {
        $user = $this->createTestUser();

        // Home group: default settings → threshold GREATEST(90, 3*(5+1)) = 90 days.
        $home = $this->createTestGroup();
        // Rippled-into group: maxagetoshow=0 → threshold 3*(5+1) = 18 days.
        $short = $this->createTestGroup([
            'settings' => [
                'maxagetoshow' => 0,
            ],
        ]);
        $this->createMembership($user, $home);
        $this->createMembership($user, $short);

        // 25 days old on both groups: past the short group's 18-day threshold,
        // well within the home group's 90.
        $message = $this->createTestMessage($user, $home, ['arrival' => now()->subDays(25)]);
        DB::table('messages_groups')->insert([
            'msgid' => $message->id,
            'groupid' => $short->id,
            'collection' => 'Approved',
            'arrival' => now()->subDays(25),
            'rippled_in' => 1,
        ]);

        DB::table('messages_spatial')->insert([
            'msgid' => $message->id,
            'point' => DB::raw("ST_GeomFromText('POINT(0 0)', 3857)"),
            'successful' => 0,
        ]);

        $count = $this->service->processExpiredFromSpatialIndex();

        $this->assertEquals(0, $count);
        $this->assertDatabaseMissing('messages_outcomes', ['msgid' => $message->id]);
        $this->assertDatabaseHas('messages_spatial', ['msgid' => $message->id]);

        // Once the home group's threshold has passed too, it expires.
        DB::table('messages_groups')
            ->where('msgid', $message->id)
            ->update(['arrival' => now()->subDays(95)]);

        $count = $this->service->processExpiredFromSpatialIndex();

        $this->assertEquals(1, $count);
        $this->assertDatabaseHas('messages_outcomes', [
            'msgid' => $message->id,
            'outcome' => MessageOutcome::OUTCOME_WITHDRAWN,
            'comments' => 'Auto-expired',
        ]);
    }

    /**
     * Regression: postings rippling has retracted (deleted=1, arrival frozen)
     * or that are not Approved must not count towards expiry — a dead copy
     * must never expire the live post.
     */
    public function test_deleted_and_non_approved_postings_ignored_for_expiry(): void
    {
        $user = $this->createTestUser();
        $home = $this->createTestGroup([
            'settings' => [
                'maxagetoshow' => 30,
            ],
        ]);
        $other = $this->createTestGroup([
            'settings' => [
                'maxagetoshow' => 30,
            ],
        ]);
        $this->createMembership($user, $home);
        $this->createMembership($user, $other);

        // Live home posting is fresh; the retracted rippled copy is long past
        // the threshold with its arrival frozen at retraction time.
        $message = $this->createTestMessage($user, $home, ['arrival' => now()->subDays(5)]);
        DB::table('messages_groups')->insert([
            'msgid' => $message->id,
            'groupid' => $other->id,
            'collection' => 'Approved',
            'arrival' => now()->subDays(40),
            'rippled_in' => 1,
            'deleted' => 1,
        ]);

        DB::table('messages_spatial')->insert([
            'msgid' => $message->id,
            'point' => DB::raw("ST_GeomFromText('POINT(0 0)', 3857)"),
            'successful' => 0,
        ]);

        $count = $this->service->processExpiredFromSpatialIndex();

        $this->assertEquals(0, $count);
        $this->assertDatabaseMissing('messages_outcomes', ['msgid' => $message->id]);
        $this->assertDatabaseHas('messages_spatial', ['msgid' => $message->id]);

        // A message whose ONLY postings are deleted must not be expired here
        // either — spatial cleanup owns that case.
        DB::table('messages_groups')
            ->where('msgid', $message->id)
            ->update(['deleted' => 1]);

        $count = $this->service->processExpiredFromSpatialIndex();

        $this->assertEquals(0, $count);
        $this->assertDatabaseMissing('messages_outcomes', ['msgid' => $message->id]);
    }

    public function test_process_expired_from_spatial_index_logs_progress(): void
    {
        $user = $this->createTestUser();
        $group = $this->createTestGroup();
        $this->createMembership($user, $group);

        // Create 100 messages with EXISTING EXPIRED outcomes + spatial entries
        // (so the V1-mirroring filter actually picks them up).
        for ($i = 0; $i < 100; $i++) {
            $message = $this->createTestMessage($user, $group, [
                'subject' => "OFFER: Test Item $i (TestLocation)",
            ]);

            MessageOutcome::create([
                'msgid' => $message->id,
                'outcome' => MessageOutcome::OUTCOME_EXPIRED,
                // Written on an earlier day: the age pass leaves an Expired outcome written today alone so Extend can work.
                'timestamp' => now()->subDays(2),
            ]);

            DB::table('messages_spatial')->insert([
                'msgid' => $message->id,
                'point' => DB::raw("ST_GeomFromText('POINT(0 0)', 3857)"),
                'successful' => 0,
            ]);
        }

        $count = $this->service->processExpiredFromSpatialIndex();

        $this->assertEquals(100, $count);
    }

    public function test_age_pass_leaves_an_expired_outcome_until_a_later_day(): void
    {
        $user = $this->createTestUser();
        $group = $this->createTestGroup();
        $this->createMembership($user, $group);

        $message = $this->createTestMessage($user, $group);

        // The last moment the grace covers: the very start of the oldest day it still protects.
        MessageOutcome::create([
            'msgid' => $message->id,
            'outcome' => MessageOutcome::OUTCOME_EXPIRED,
            'timestamp' => today()->subDays(MessageExpiryService::EXPIRED_GRACE_DAYS - 1),
        ]);

        $this->assertEquals(0, $this->service->processExpiredFromSpatialIndex());
        $this->assertDatabaseHas('messages_outcomes', [
            'msgid' => $message->id,
            'outcome' => MessageOutcome::OUTCOME_EXPIRED,
        ]);
    }

    public function test_age_pass_withdraws_an_expired_outcome_from_the_first_run_on_a_later_day(): void
    {
        $user = $this->createTestUser();
        $group = $this->createTestGroup();
        $this->createMembership($user, $group);

        $message = $this->createTestMessage($user, $group);

        // One second past the grace.
        MessageOutcome::create([
            'msgid' => $message->id,
            'outcome' => MessageOutcome::OUTCOME_EXPIRED,
            'timestamp' => today()->subDays(MessageExpiryService::EXPIRED_GRACE_DAYS - 1)->subSecond(),
        ]);

        $this->assertEquals(1, $this->service->processExpiredFromSpatialIndex());
        $this->assertDatabaseHas('messages_outcomes', [
            'msgid' => $message->id,
            'outcome' => MessageOutcome::OUTCOME_WITHDRAWN,
            'comments' => 'Auto-expired',
        ]);
    }

    public function test_age_expiry_keeps_a_taken_outcome_that_sits_beside_an_expired_one(): void
    {
        $user = $this->createTestUser();
        $group = $this->createTestGroup();
        $this->createMembership($user, $group);

        $message = $this->createTestMessage($user, $group);

        // Expired by deadline, then completed by the member afterwards.
        MessageOutcome::create([
            'msgid' => $message->id,
            'outcome' => MessageOutcome::OUTCOME_EXPIRED,
            'timestamp' => now()->subDays(3),
        ]);
        MessageOutcome::create([
            'msgid' => $message->id,
            'outcome' => MessageOutcome::OUTCOME_TAKEN,
            'timestamp' => now()->subDays(2),
        ]);

        $this->service->processExpiredFromSpatialIndex();

        $this->assertDatabaseHas('messages_outcomes', [
            'msgid' => $message->id,
            'outcome' => MessageOutcome::OUTCOME_TAKEN,
        ]);
        $this->assertDatabaseMissing('messages_outcomes', [
            'msgid' => $message->id,
            'outcome' => MessageOutcome::OUTCOME_WITHDRAWN,
        ]);
    }

    public function test_age_expiry_does_not_overwrite_a_post_completed_or_promised_since_the_list_was_built(): void
    {
        $user = $this->createTestUser();
        $other = $this->createTestUser();
        $group = $this->createTestGroup();
        $this->createMembership($user, $group);

        $taken = $this->createTestMessage($user, $group);
        MessageOutcome::create([
            'msgid' => $taken->id,
            'outcome' => MessageOutcome::OUTCOME_TAKEN,
            'timestamp' => now(),
        ]);

        $promised = $this->createTestMessage($user, $group);
        DB::table('messages_promises')->insert([
            'msgid' => $promised->id,
            'userid' => $other->id,
            'promisedat' => now(),
        ]);

        // processExpiredFromSpatialIndex builds its id list once and then calls this per id, so a
        // post can become Taken or Promised in between.
        $method = new \ReflectionMethod($this->service, 'processMessageExpiry');
        $method->setAccessible(true);
        $method->invoke($this->service, $taken->id);
        $method->invoke($this->service, $promised->id);

        $this->assertDatabaseHas('messages_outcomes', [
            'msgid' => $taken->id,
            'outcome' => MessageOutcome::OUTCOME_TAKEN,
        ]);
        $this->assertDatabaseMissing('messages_outcomes', [
            'msgid' => $taken->id,
            'outcome' => MessageOutcome::OUTCOME_WITHDRAWN,
        ]);
        $this->assertDatabaseMissing('messages_outcomes', ['msgid' => $promised->id]);
    }
}
