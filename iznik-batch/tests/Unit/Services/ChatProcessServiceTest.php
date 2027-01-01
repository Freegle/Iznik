<?php

namespace Tests\Unit\Services;

use App\Models\BackgroundTask;
use App\Models\ChatMessage;
use App\Models\ChatRoom;
use App\Models\ChatRoster;
use App\Models\User;
use App\Services\ChatProcessService;
use Illuminate\Support\Facades\DB;
use Tests\TestCase;

class ChatProcessServiceTest extends TestCase
{
    protected ChatProcessService $service;

    protected function setUp(): void
    {
        parent::setUp();
        $this->service = new ChatProcessService();
    }


    // --- Ban handling (Discourse: replies silently destroyed) ---

    /**
     * A ban belongs to the relationship between the two people, not to every community a
     * post happens to be on. Rippling puts a post on communities the poster never chose,
     * so asking "is the sender banned on ANY group this post is on?" silently destroyed
     * replies from members in good standing wherever they were talking.
     *
     * Live example: a Battersea member 410m from the poster, a member of her own community
     * and never banned there, had his reply thrown away because the post had rippled into a
     * community he happened to be banned on. The offerer was never told, and he had no idea
     * he had been ignored.
     */
    public function test_reply_delivered_when_sender_banned_only_on_an_unrelated_group_the_post_reached(): void
    {
        $poster = $this->createTestUser();
        $replier = $this->createTestUser();
        $room = $this->createTestChatRoom($poster, $replier);

        $shared = $this->createTestGroup();      // both belong here, replier in good standing
        $elsewhere = $this->createTestGroup();   // replier banned here; poster has no part in it
        $this->createMembership($poster, $shared);
        $this->createMembership($replier, $shared);

        // The post is on both: its own community, plus one it rippled into.
        $message = $this->createTestMessage($poster, $shared);
        DB::table('messages_groups')->insert([
            'msgid' => $message->id, 'groupid' => $elsewhere->id,
            'collection' => 'Approved', 'arrival' => now(), 'deleted' => 0, 'rippled_in' => 1,
        ]);

        DB::table('users_banned')->insert([
            'userid' => $replier->id, 'groupid' => $elsewhere->id, 'byuser' => $poster->id,
        ]);

        $msg = $this->createTestChatMessage($room, $replier, [
            'processingrequired' => 1, 'processingsuccessful' => 0,
            'platform' => 1, 'refmsgid' => $message->id,
        ]);

        $this->service->processIncoming();

        $updated = DB::table('chat_messages')->where('id', $msg->id)->first();
        $this->assertEquals(1, $updated->processingsuccessful,
            'a reply from someone in good standing where they are both members must be delivered');
    }

    /**
     * The protection that must survive: someone banned everywhere the two of them share is
     * blocked. That is a fact about the two people, so it holds regardless of which
     * communities the post reached or how it got there.
     */
    public function test_reply_suppressed_when_sender_banned_on_every_group_they_share(): void
    {
        $poster = $this->createTestUser();
        $replier = $this->createTestUser();
        $room = $this->createTestChatRoom($poster, $replier);

        $shared = $this->createTestGroup();
        $this->createMembership($poster, $shared);
        $this->createMembership($replier, $shared);

        $message = $this->createTestMessage($poster, $shared);

        DB::table('users_banned')->insert([
            'userid' => $replier->id, 'groupid' => $shared->id, 'byuser' => $poster->id,
        ]);

        $msg = $this->createTestChatMessage($room, $replier, [
            'processingrequired' => 1, 'processingsuccessful' => 0,
            'platform' => 1, 'refmsgid' => $message->id,
        ]);

        $this->service->processIncoming();

        $updated = DB::table('chat_messages')->where('id', $msg->id)->first();
        $this->assertEquals(0, $updated->processingsuccessful,
            'someone banned everywhere they share a community with the poster stays blocked');
        $this->assertEquals(ChatMessage::PROCESSFAIL_BANNED_IN_COMMON, $updated->processingfailreason,
            'support tools must be able to see WHY the reply never arrived');
    }

    /**
     * A ban removes the membership, so the replier shares no community with the poster any more. The reply is still
     * refused, because the post is on one community only and the replier is banned from it.
     */
    public function test_reply_suppressed_when_banned_from_the_only_group_of_the_post_without_membership(): void
    {
        $poster = $this->createTestUser();
        $replier = $this->createTestUser();
        $room = $this->createTestChatRoom($poster, $replier);

        $group = $this->createTestGroup();
        $this->createMembership($poster, $group);
        $message = $this->createTestMessage($poster, $group);

        DB::table('users_banned')->insert([
            'userid' => $replier->id, 'groupid' => $group->id, 'byuser' => $poster->id,
        ]);

        $msg = $this->createTestChatMessage($room, $replier, [
            'processingrequired' => 1, 'processingsuccessful' => 0,
            'platform' => 1, 'refmsgid' => $message->id, 'type' => ChatMessage::TYPE_INTERESTED,
        ]);

        $this->service->processIncoming();

        $updated = DB::table('chat_messages')->where('id', $msg->id)->first();
        $this->assertEquals(0, $updated->processingsuccessful, 'banned from every community of the post, so refused');
        $this->assertEquals('BannedFromPost', $updated->processingfailreason,
            'a refused reply carries its own reason');
    }

    /**
     * Banned from one community of the post, but the post is also on another: the replier can still see it there.
     */
    public function test_reply_delivered_when_banned_from_only_one_of_the_groups_of_the_post(): void
    {
        $poster = $this->createTestUser();
        $replier = $this->createTestUser();
        $room = $this->createTestChatRoom($poster, $replier);

        $bannedGroup = $this->createTestGroup();
        $otherGroup = $this->createTestGroup();
        $this->createMembership($poster, $bannedGroup);
        $this->createMembership($poster, $otherGroup);
        $this->createMembership($replier, $otherGroup);
        $message = $this->createTestMessage($poster, $bannedGroup);
        DB::table('messages_groups')->insert([
            'msgid' => $message->id, 'groupid' => $otherGroup->id, 'arrival' => now(), 'collection' => 'Approved',
        ]);

        DB::table('users_banned')->insert([
            'userid' => $replier->id, 'groupid' => $bannedGroup->id, 'byuser' => $poster->id,
        ]);

        $msg = $this->createTestChatMessage($room, $replier, [
            'processingrequired' => 1, 'processingsuccessful' => 0,
            'platform' => 1, 'refmsgid' => $message->id, 'type' => ChatMessage::TYPE_INTERESTED,
        ]);

        $this->service->processIncoming();

        $updated = DB::table('chat_messages')->where('id', $msg->id)->first();
        $this->assertNotEquals(ChatMessage::PROCESSFAIL_BANNED_IN_COMMON, $updated->processingfailreason,
            'a replier who can see the post on another community is not refused');
    }

    /**
     * Twin of the first test above with the message typed as a reply to the post: a member in good standing on a
     * community shared with the poster is delivered although the post rippled onto a community that banned them.
     */
    public function test_interested_reply_delivered_when_banned_only_on_a_community_the_post_rippled_into(): void
    {
        $poster = $this->createTestUser();
        $replier = $this->createTestUser();
        $room = $this->createTestChatRoom($poster, $replier);

        $shared = $this->createTestGroup();
        $elsewhere = $this->createTestGroup();
        $this->createMembership($poster, $shared);
        $this->createMembership($replier, $shared);

        $message = $this->createTestMessage($poster, $shared);
        DB::table('messages_groups')->insert([
            'msgid' => $message->id, 'groupid' => $elsewhere->id,
            'collection' => 'Approved', 'arrival' => now(), 'deleted' => 0, 'rippled_in' => 1,
        ]);
        DB::table('users_banned')->insert([
            'userid' => $replier->id, 'groupid' => $elsewhere->id, 'byuser' => $poster->id,
        ]);

        $msg = $this->createTestChatMessage($room, $replier, [
            'processingrequired' => 1, 'processingsuccessful' => 0,
            'platform' => 1, 'refmsgid' => $message->id, 'type' => ChatMessage::TYPE_INTERESTED,
        ]);

        $this->service->processIncoming();

        $updated = DB::table('chat_messages')->where('id', $msg->id)->first();
        $this->assertEquals(1, $updated->processingsuccessful,
            'a member in good standing on a community the post is on is delivered');
    }

    /**
     * Twin of the second test above with the message typed as a reply to the post: banned from the only community
     * the post is on, so refused.
     */
    public function test_interested_reply_suppressed_when_banned_on_the_community_they_share(): void
    {
        $poster = $this->createTestUser();
        $replier = $this->createTestUser();
        $room = $this->createTestChatRoom($poster, $replier);

        $shared = $this->createTestGroup();
        $this->createMembership($poster, $shared);
        $this->createMembership($replier, $shared);
        $message = $this->createTestMessage($poster, $shared);
        DB::table('users_banned')->insert([
            'userid' => $replier->id, 'groupid' => $shared->id, 'byuser' => $poster->id,
        ]);

        $msg = $this->createTestChatMessage($room, $replier, [
            'processingrequired' => 1, 'processingsuccessful' => 0,
            'platform' => 1, 'refmsgid' => $message->id, 'type' => ChatMessage::TYPE_INTERESTED,
        ]);

        $this->service->processIncoming();

        $updated = DB::table('chat_messages')->where('id', $msg->id)->first();
        $this->assertEquals(0, $updated->processingsuccessful);
    }

    /**
     * Send a reply to a post and return whether it was delivered.
     *
     * @param  array<int, array{ban?: bool, member?: bool, collection?: string, deleted?: int}>  $groups  one entry per community of the
     *                                                                              post: the first is the home community
     */
    private function replyIsDelivered(array $groups): bool
    {
        $poster = $this->createTestUser();
        $replier = $this->createTestUser();
        $room = $this->createTestChatRoom($poster, $replier);

        $message = null;
        foreach ($groups as $i => $spec) {
            $group = $this->createTestGroup();
            if ($i === 0) {
                $message = $this->createTestMessage($poster, $group);
                $this->createMembership($poster, $group);
                if (!empty($spec['deleted'])) {
                    DB::table('messages_groups')->where('msgid', $message->id)->update(['deleted' => 1]);
                }
            } else {
                DB::table('messages_groups')->insert([
                    'msgid' => $message->id, 'groupid' => $group->id, 'collection' => 'Approved',
                    'arrival' => now(), 'deleted' => $spec['deleted'] ?? 0, 'rippled_in' => 1,
                ]);
            }
            if (!empty($spec['member'])) {
                $this->createMembership($replier, $group, ['collection' => $spec['collection'] ?? 'Approved']);
            }
            if (!empty($spec['ban'])) {
                DB::table('users_banned')->insert([
                    'userid' => $replier->id, 'groupid' => $group->id, 'byuser' => $poster->id,
                ]);
            }
        }

        $msg = $this->createTestChatMessage($room, $replier, [
            'processingrequired' => 1, 'processingsuccessful' => 0,
            'platform' => 1, 'refmsgid' => $message->id, 'type' => ChatMessage::TYPE_INTERESTED,
        ]);

        $this->service->processIncoming();

        return (int) DB::table('chat_messages')->where('id', $msg->id)->value('processingsuccessful') === 1;
    }

    public function test_reply_rule_case_1_a_newcomer_banned_nowhere_and_a_member_of_nothing_is_allowed(): void
    {
        $this->assertTrue($this->replyIsDelivered([[]]));
    }

    public function test_reply_rule_case_3_banned_from_every_community_of_the_post_is_refused(): void
    {
        $this->assertFalse($this->replyIsDelivered([['ban' => true], ['ban' => true]]));
    }

    public function test_reply_rule_case_4_banned_at_home_and_not_a_member_of_the_rippled_copy_is_refused(): void
    {
        $this->assertFalse($this->replyIsDelivered([['ban' => true], []]));
    }

    public function test_reply_rule_case_5_banned_at_home_and_a_member_of_the_rippled_copy_is_allowed(): void
    {
        $this->assertTrue($this->replyIsDelivered([['ban' => true], ['member' => true]]));
    }

    public function test_reply_rule_a_membership_that_is_not_approved_does_not_count_as_somewhere_they_may_reply(): void
    {
        $this->assertFalse($this->replyIsDelivered([['ban' => true], ['member' => true, 'collection' => 'Pending']]));
    }

    public function test_reply_rule_case_6_a_withdrawn_copy_does_not_count_as_somewhere_they_may_reply(): void
    {
        $this->assertFalse($this->replyIsDelivered([['ban' => true], ['member' => true, 'deleted' => 1]]));
    }

    public function test_reply_rule_case_7_a_post_with_no_live_copy_is_not_refused_by_the_rule(): void
    {
        $this->assertTrue($this->replyIsDelivered([['deleted' => 1]]));
    }

    public function test_reply_rule_membership_in_a_community_that_banned_them_does_not_count(): void
    {
        $this->assertFalse($this->replyIsDelivered([['ban' => true, 'member' => true], []]));
    }

    public function test_a_reply_refused_through_a_rippled_copy_is_stored_with_its_own_reason(): void
    {
        $poster = $this->createTestUser();
        $replier = $this->createTestUser();
        $room = $this->createTestChatRoom($poster, $replier);

        $home = $this->createTestGroup();
        $other = $this->createTestGroup();
        $message = $this->createTestMessage($poster, $home);
        DB::table('messages_groups')->insert([
            'msgid' => $message->id, 'groupid' => $other->id, 'collection' => 'Approved',
            'arrival' => now(), 'deleted' => 0, 'rippled_in' => 1,
        ]);
        DB::table('users_banned')->insert([
            'userid' => $replier->id, 'groupid' => $home->id, 'byuser' => $poster->id,
        ]);

        $msg = $this->createTestChatMessage($room, $replier, [
            'processingrequired' => 1, 'processingsuccessful' => 0,
            'platform' => 1, 'refmsgid' => $message->id, 'type' => ChatMessage::TYPE_INTERESTED,
        ]);

        $this->service->processIncoming();

        $updated = DB::table('chat_messages')->where('id', $msg->id)->first();
        $this->assertEquals(0, $updated->processingsuccessful);
        $this->assertSame('BannedFromPost', $updated->processingfailreason);
    }

    public function test_a_photo_sent_after_a_refused_reply_is_refused_with_it(): void
    {
        $poster = $this->createTestUser();
        $replier = $this->createTestUser();
        $room = $this->createTestChatRoom($poster, $replier);
        $group = $this->createTestGroup();
        $message = $this->createTestMessage($poster, $group);
        DB::table('users_banned')->insert([
            'userid' => $replier->id, 'groupid' => $group->id, 'byuser' => $poster->id,
        ]);

        $reply = $this->createTestChatMessage($room, $replier, [
            'processingrequired' => 1, 'processingsuccessful' => 0,
            'platform' => 0, 'refmsgid' => $message->id, 'type' => ChatMessage::TYPE_INTERESTED,
        ]);
        $photo = $this->createTestChatMessage($room, $replier, [
            'processingrequired' => 1, 'processingsuccessful' => 0, 'message' => null,
            'platform' => 0, 'type' => ChatMessage::TYPE_IMAGE,
        ]);
        $second = $this->createTestChatMessage($room, $replier, [
            'processingrequired' => 1, 'processingsuccessful' => 0, 'message' => null,
            'platform' => 0, 'type' => ChatMessage::TYPE_IMAGE,
        ]);

        $this->service->processIncoming();

        foreach ([$reply, $photo, $second] as $m) {
            $row = DB::table('chat_messages')->where('id', $m->id)->first();
            $this->assertEquals(0, $row->processingsuccessful, "message {$m->id} is refused");
            $this->assertSame('BannedFromPost', $row->processingfailreason);
        }
    }

    public function test_a_photo_sent_after_a_refused_reply_is_delivered_when_the_ban_has_been_lifted(): void
    {
        $poster = $this->createTestUser();
        $replier = $this->createTestUser();
        $room = $this->createTestChatRoom($poster, $replier);
        $group = $this->createTestGroup();
        $message = $this->createTestMessage($poster, $group);
        DB::table('users_banned')->insert([
            'userid' => $replier->id, 'groupid' => $group->id, 'byuser' => $poster->id,
        ]);

        $reply = $this->createTestChatMessage($room, $replier, [
            'processingrequired' => 1, 'processingsuccessful' => 0,
            'platform' => 0, 'refmsgid' => $message->id, 'type' => ChatMessage::TYPE_INTERESTED,
        ]);
        $this->service->processIncoming();
        $this->assertSame('BannedFromPost', DB::table('chat_messages')->where('id', $reply->id)->value('processingfailreason'));

        DB::table('users_banned')->where('userid', $replier->id)->delete();
        $photo = $this->createTestChatMessage($room, $replier, [
            'processingrequired' => 1, 'processingsuccessful' => 0, 'message' => null,
            'platform' => 0, 'type' => ChatMessage::TYPE_IMAGE,
        ]);
        $this->service->processIncoming();

        $this->assertEquals(1, DB::table('chat_messages')->where('id', $photo->id)->value('processingsuccessful'));
    }

    public function test_a_photo_sent_after_a_taken_gone_reply_stays_undelivered_and_the_replier_is_told_once(): void
    {
        [$reply, $photo, $rowId] = $this->heldReplyThenPhoto();
        $msgid = (int) DB::table('rippling_held_replies')->where('id', $rowId)->value('msgid');
        app(\App\Services\Ripple\RippleReplyService::class)->markGone($msgid);
        $systemCount = fn () => DB::table('chat_messages')->where('chatid', $reply->chatid)->where('type', ChatMessage::TYPE_SYSTEM)->count();
        $this->assertSame(1, $systemCount(), 'the replier is told once when the reply is taken-gone');

        $this->service->processIncoming();

        $replyRow = DB::table('rippling_held_replies')->where('id', $rowId)->first();
        $photoRow = DB::table('rippling_held_replies')->where('chatmsgid', $photo->id)->first();
        $this->assertNotNull($photoRow, 'the photo has a row of its own');
        $this->assertSame('taken-gone', $photoRow->status);
        $this->assertSame($replyRow->releasedat, $photoRow->releasedat);
        $this->assertTrue(app(\App\Services\Ripple\RippleReplyService::class)->isDeliveryHeld($photo->id));
        $this->assertSame(1, $systemCount(), 'no second notice');
    }

    public function test_a_photo_after_a_later_reply_with_no_hold_is_not_held_by_an_earlier_held_reply(): void
    {
        [$replyA, $photoUnused, $rowId] = $this->heldReplyThenPhoto();
        DB::table('chat_messages')->where('id', $photoUnused->id)->delete();
        $room = ChatRoom::find($replyA->chatid);
        $replier = User::find($replyA->userid);
        $other = $this->createTestMessage(User::find($room->user1), $this->createTestGroup());
        $this->createTestChatMessage($room, $replier, [
            'refmsgid' => $other->id, 'type' => ChatMessage::TYPE_INTERESTED,
        ]);
        $photo = $this->createTestChatMessage($room, $replier, [
            'processingrequired' => 1, 'processingsuccessful' => 0, 'message' => null,
            'platform' => 1, 'type' => ChatMessage::TYPE_IMAGE,
        ]);

        $this->service->processIncoming();

        $this->assertFalse(DB::table('rippling_held_replies')->where('chatmsgid', $photo->id)->exists());
    }

    public function test_a_photo_sent_after_a_delivered_reply_is_delivered(): void
    {
        $poster = $this->createTestUser();
        $replier = $this->createTestUser();
        $room = $this->createTestChatRoom($poster, $replier);
        $group = $this->createTestGroup();
        $message = $this->createTestMessage($poster, $group);

        $this->createTestChatMessage($room, $replier, [
            'processingrequired' => 1, 'processingsuccessful' => 0,
            'platform' => 0, 'refmsgid' => $message->id, 'type' => ChatMessage::TYPE_INTERESTED,
        ]);
        $photo = $this->createTestChatMessage($room, $replier, [
            'processingrequired' => 1, 'processingsuccessful' => 0, 'message' => null,
            'platform' => 0, 'type' => ChatMessage::TYPE_IMAGE,
        ]);

        $this->service->processIncoming();

        $row = DB::table('chat_messages')->where('id', $photo->id)->first();
        $this->assertEquals(1, $row->processingsuccessful);
    }

    /**
     * A held reply in a chat, then the photo its sender sends after it.
     *
     * @return array{0: ChatMessage, 1: ChatMessage, 2: int} the held reply, the photo and the reply's hold row id
     */
    private function heldReplyThenPhoto(string $status = 'held'): array
    {
        $poster = $this->createTestUser();
        $replier = $this->createTestUser();
        $room = $this->createTestChatRoom($poster, $replier);
        $message = $this->createTestMessage($poster, $this->createTestGroup());

        $reply = $this->createTestChatMessage($room, $replier, [
            'refmsgid' => $message->id, 'type' => ChatMessage::TYPE_INTERESTED,
        ]);
        $rowId = DB::table('rippling_held_replies')->insertGetId([
            'chatid' => $room->id, 'chatmsgid' => $reply->id, 'msgid' => $message->id,
            'replieruserid' => $replier->id, 'source' => 'platform', 'lat' => 51.5, 'lng' => -0.1,
            'status' => $status, 'created_at' => now()->subHour()->startOfSecond(),
            'dueat' => now()->addMinutes(30)->startOfSecond(),
        ]);
        $photo = $this->createTestChatMessage($room, $replier, [
            'processingrequired' => 1, 'processingsuccessful' => 0, 'message' => null,
            'platform' => 1, 'type' => ChatMessage::TYPE_IMAGE,
        ]);

        return [$reply, $photo, $rowId];
    }

    public function test_a_photo_sent_after_a_held_reply_is_held_with_it(): void
    {
        [$reply, $photo, $rowId] = $this->heldReplyThenPhoto();

        $this->service->processIncoming();

        $replyRow = DB::table('rippling_held_replies')->where('id', $rowId)->first();
        $photoRow = DB::table('rippling_held_replies')->where('chatmsgid', $photo->id)->first();
        $this->assertNotNull($photoRow, 'the photo has a row of its own');
        $this->assertSame('held', $photoRow->status);
        $this->assertSame($replyRow->created_at, $photoRow->created_at, 'it carries the reply\'s hold time');
        $this->assertSame($replyRow->dueat, $photoRow->dueat);
        $this->assertTrue(DB::table('rippling_held_replies')
            ->where('chatmsgid', $photo->id)->where('status', '<>', 'released')->exists(), 'delivery is held');
    }

    public function test_two_photos_after_a_held_reply_are_both_held_on_the_replys_hold_time(): void
    {
        [$reply, $photo, $rowId] = $this->heldReplyThenPhoto();
        $room = ChatRoom::find($reply->chatid);
        $second = $this->createTestChatMessage($room, User::find($reply->userid), [
            'processingrequired' => 1, 'processingsuccessful' => 0, 'message' => null,
            'platform' => 1, 'type' => ChatMessage::TYPE_IMAGE,
        ]);

        $this->service->processIncoming();

        $replyRow = DB::table('rippling_held_replies')->where('id', $rowId)->first();
        foreach ([$photo, $second] as $p) {
            $photoRow = DB::table('rippling_held_replies')->where('chatmsgid', $p->id)->first();
            $this->assertNotNull($photoRow, "photo {$p->id} is held");
            $this->assertSame('held', $photoRow->status);
            $this->assertSame($replyRow->created_at, $photoRow->created_at);
            $this->assertSame($replyRow->dueat, $photoRow->dueat);
        }
    }

    public function test_a_photo_sent_after_a_released_reply_is_not_held(): void
    {
        [$reply, $photo] = $this->heldReplyThenPhoto('released');

        $this->service->processIncoming();

        $this->assertFalse(DB::table('rippling_held_replies')->where('chatmsgid', $photo->id)->exists());
    }

    public function test_a_photo_that_already_has_a_hold_row_is_not_given_a_second_one(): void
    {
        [$reply, $photo, $rowId] = $this->heldReplyThenPhoto();
        $replyRow = DB::table('rippling_held_replies')->where('id', $rowId)->first();
        app(\App\Services\Ripple\RippleReplyService::class)->holdPhotos($rowId, [$photo->id]);

        $this->service->processIncoming();

        $this->assertSame(1, DB::table('rippling_held_replies')->where('chatmsgid', $photo->id)->count());
    }

    public function test_a_photo_from_the_poster_is_not_held_by_the_repliers_hold(): void
    {
        [$reply, $photo, $rowId] = $this->heldReplyThenPhoto();
        $room = ChatRoom::find($reply->chatid);
        $posterPhoto = $this->createTestChatMessage($room, User::find($room->user1), [
            'processingrequired' => 1, 'processingsuccessful' => 0, 'message' => null,
            'platform' => 1, 'type' => ChatMessage::TYPE_IMAGE,
        ]);

        $this->service->processIncoming();

        $this->assertFalse(DB::table('rippling_held_replies')->where('chatmsgid', $posterPhoto->id)->exists());
    }

    /**
     * The silence was the worst part: a suppressed reply looked identical to one that was
     * never written, so it got misdiagnosed. Record why on the message itself.
     */
    public function test_spam_suppression_records_a_reason_for_support(): void
    {
        $user1 = $this->createTestUser();
        $user2 = $this->createTestUser();
        $room = $this->createTestChatRoom($user1, $user2);

        DB::table('spam_users')->insert([
            'userid' => $user1->id, 'collection' => 'Spammer', 'added' => now(),
        ]);

        $msg = $this->createTestChatMessage($room, $user1, [
            'processingrequired' => 1, 'processingsuccessful' => 0, 'platform' => 1,
        ]);

        $this->service->processIncoming();

        $updated = DB::table('chat_messages')->where('id', $msg->id)->first();
        $this->assertEquals(ChatMessage::PROCESSFAIL_SPAMMER, $updated->processingfailreason);
    }

    /**
     * Someone on the spammer list cannot reach the volunteers either. Their mail to the
     * volunteers address is already dropped on the way in, but the Contact button on a
     * group page opens a chat with the volunteers and nothing stopped that: the spam
     * check only covered member-to-member chats. A ban is different and deliberately
     * still gets through - that is how a banned member appeals (Discourse 10149).
     */
    public function test_a_spammer_cannot_message_the_volunteers(): void
    {
        $spammer = $this->createTestUser();
        $group = $this->createTestGroup();
        $room = $this->createTestChatRoom($spammer, $spammer, [
            'chattype' => ChatRoom::TYPE_USER2MOD,
            'user2' => null,
            'groupid' => $group->id,
        ]);
        DB::table('spam_users')->insert([
            'userid' => $spammer->id, 'collection' => 'Spammer', 'added' => now(),
        ]);

        $msg = $this->createTestChatMessage($room, $spammer, [
            'processingrequired' => 1, 'processingsuccessful' => 0, 'platform' => 1,
        ]);

        $this->service->processIncoming();

        $updated = DB::table('chat_messages')->where('id', $msg->id)->first();
        $this->assertEquals(0, $updated->processingsuccessful,
            'a spammer message to the volunteers must not be delivered');
        $this->assertEquals(ChatMessage::PROCESSFAIL_SPAMMER, $updated->processingfailreason);
    }

    /**
     * A message that arrived by email already held for review (spam check, content check or the
     * hold on a held predecessor) must stay held when it is processed. Processing starts from the
     * flag the row arrived with and only adds to it, so the message is not delivered and no push
     * is queued. A chat with the volunteers has no checks of its own here, so without this the
     * flag was cleared.
     */
    public function test_a_message_held_on_arrival_stays_held_after_processing(): void
    {
        $member = $this->createTestUser();
        $group = $this->createTestGroup();
        $room = $this->createTestChatRoom($member, $member, [
            'chattype' => ChatRoom::TYPE_USER2MOD,
            'user2' => null,
            'groupid' => $group->id,
        ]);

        $msg = $this->createTestChatMessage($room, $member, [
            'reviewrequired' => 1,
            'reportreason' => 'Spam',
            'processingrequired' => 1,
            'processingsuccessful' => 0,
            'platform' => 0,
        ]);

        $this->service->processIncoming();

        $updated = DB::table('chat_messages')->where('id', $msg->id)->first();
        $this->assertEquals(1, $updated->reviewrequired, 'the hold set on arrival must survive processing');
        $this->assertEquals('Spam', $updated->reportreason);
        $this->assertEquals(0, $updated->processingrequired);

        $pushed = DB::table('background_tasks')
            ->where('task_type', 'push_notify_chat_message')
            ->pluck('data')
            ->map(fn ($data) => json_decode($data, true)['message_id'] ?? null)
            ->all();
        $this->assertNotContains($msg->id, $pushed, 'a held message must not be pushed to the recipient');
    }

    /**
     * A ban is not the spammer list. Someone banned from the group must still be able to
     * write to its volunteers, because that is the route for appealing the ban
     * (Edward's decision on Discourse 10149).
     */
    public function test_a_banned_member_can_still_message_the_volunteers(): void
    {
        $member = $this->createTestUser();
        $group = $this->createTestGroup();
        $room = $this->createTestChatRoom($member, $member, [
            'chattype' => ChatRoom::TYPE_USER2MOD,
            'user2' => null,
            'groupid' => $group->id,
        ]);
        DB::table('users_banned')->insert([
            'userid' => $member->id, 'groupid' => $group->id, 'byuser' => $member->id,
        ]);

        $msg = $this->createTestChatMessage($room, $member, [
            'processingrequired' => 1, 'processingsuccessful' => 0, 'platform' => 1,
        ]);

        $this->service->processIncoming();

        $updated = DB::table('chat_messages')->where('id', $msg->id)->first();
        $this->assertEquals(1, $updated->processingsuccessful,
            'a banned member must still be able to appeal to the volunteers');
        $this->assertNull($updated->processingfailreason);
    }

    /**
     * Someone only PROPOSED for the spammer list is not on it yet, and writing to the
     * volunteers is how they would argue they should not be added. Member-to-member is
     * unchanged: a pending addition is still held back there, as it always was.
     */
    public function test_a_pending_spammer_can_still_message_the_volunteers(): void
    {
        $proposed = $this->createTestUser();
        $group = $this->createTestGroup();
        $room = $this->createTestChatRoom($proposed, $proposed, [
            'chattype' => ChatRoom::TYPE_USER2MOD,
            'user2' => null,
            'groupid' => $group->id,
        ]);
        DB::table('spam_users')->insert([
            'userid' => $proposed->id, 'collection' => 'PendingAdd', 'added' => now(),
        ]);

        $msg = $this->createTestChatMessage($room, $proposed, [
            'processingrequired' => 1, 'processingsuccessful' => 0, 'platform' => 1,
        ]);

        $this->service->processIncoming();

        $updated = DB::table('chat_messages')->where('id', $msg->id)->first();
        $this->assertEquals(1, $updated->processingsuccessful,
            'a proposed spammer must still be able to put their case to the volunteers');
    }

    // --- Basic processing ---

    public function test_message_with_processingrequired_gets_marked_processed(): void
    {
        $user1 = $this->createTestUser();
        $user2 = $this->createTestUser();
        $room = $this->createTestChatRoom($user1, $user2);

        $msg = $this->createTestChatMessage($room, $user1, [
            'processingrequired' => 1,
            'processingsuccessful' => 0,
            'platform' => 1,
        ]);

        $count = $this->service->processIncoming();

        $updated = DB::table('chat_messages')->where('id', $msg->id)->first();
        $this->assertEquals(0, $updated->processingrequired);
        $this->assertEquals(1, $updated->processingsuccessful);
        $this->assertEquals(0, $updated->reviewrequired);
        $this->assertGreaterThanOrEqual(1, $count);
    }

    public function test_already_processed_message_is_not_touched(): void
    {
        $user1 = $this->createTestUser();
        $user2 = $this->createTestUser();
        $room = $this->createTestChatRoom($user1, $user2);

        $this->createTestChatMessage($room, $user1, [
            'processingrequired' => 0,
            'processingsuccessful' => 1,
        ]);

        $count = $this->service->processIncoming();

        $this->assertEquals(0, $count);
    }

    public function test_returns_count_of_processed_messages(): void
    {
        $user1 = $this->createTestUser();
        $user2 = $this->createTestUser();
        $room = $this->createTestChatRoom($user1, $user2);

        $this->createTestChatMessage($room, $user1, ['processingrequired' => 1, 'processingsuccessful' => 0, 'platform' => 1]);
        $this->createTestChatMessage($room, $user2, ['processingrequired' => 1, 'processingsuccessful' => 0, 'platform' => 1]);

        $count = $this->service->processIncoming();

        $this->assertEquals(2, $count);
    }

    // --- Spammer checks ---

    public function test_message_from_confirmed_spammer_fails_processing(): void
    {
        $user1 = $this->createTestUser();
        $user2 = $this->createTestUser();
        $room = $this->createTestChatRoom($user1, $user2);

        DB::table('spam_users')->insert([
            'userid' => $user1->id,
            'collection' => 'Spammer',
            'added' => now(),
        ]);

        $msg = $this->createTestChatMessage($room, $user1, [
            'processingrequired' => 1,
            'processingsuccessful' => 0,
            'platform' => 1,
        ]);

        $this->service->processIncoming();

        $updated = DB::table('chat_messages')->where('id', $msg->id)->first();
        $this->assertEquals(0, $updated->processingrequired);
        $this->assertEquals(0, $updated->processingsuccessful);
    }

    public function test_message_from_pending_add_spammer_fails_processing(): void
    {
        $user1 = $this->createTestUser();
        $user2 = $this->createTestUser();
        $room = $this->createTestChatRoom($user1, $user2);

        DB::table('spam_users')->insert([
            'userid' => $user1->id,
            'collection' => 'PendingAdd',
            'added' => now(),
        ]);

        $msg = $this->createTestChatMessage($room, $user1, [
            'processingrequired' => 1,
            'processingsuccessful' => 0,
            'platform' => 1,
        ]);

        $this->service->processIncoming();

        $updated = DB::table('chat_messages')->where('id', $msg->id)->first();
        $this->assertEquals(0, $updated->processingrequired);
        $this->assertEquals(0, $updated->processingsuccessful);
    }

    public function test_message_from_whitelisted_user_processes_normally(): void
    {
        $user1 = $this->createTestUser();
        $user2 = $this->createTestUser();
        $room = $this->createTestChatRoom($user1, $user2);

        DB::table('spam_users')->insert([
            'userid' => $user1->id,
            'collection' => 'Whitelisted',
            'added' => now(),
        ]);

        $msg = $this->createTestChatMessage($room, $user1, [
            'processingrequired' => 1,
            'processingsuccessful' => 0,
            'platform' => 1,
        ]);

        $this->service->processIncoming();

        $updated = DB::table('chat_messages')->where('id', $msg->id)->first();
        $this->assertEquals(0, $updated->processingrequired);
        $this->assertEquals(1, $updated->processingsuccessful);
    }

    // --- Roster update ---

    public function test_email_message_updates_sender_roster(): void
    {
        $user1 = $this->createTestUser();
        $user2 = $this->createTestUser();
        $room = $this->createTestChatRoom($user1, $user2);

        // Create roster entry for user1 in this room
        DB::table('chat_roster')->insert([
            'chatid' => $room->id,
            'userid' => $user1->id,
            'status' => ChatRoster::STATUS_OFFLINE,
            'lastmsgseen' => null,
            'lastmsgemailed' => null,
        ]);

        $msg = $this->createTestChatMessage($room, $user1, [
            'processingrequired' => 1,
            'processingsuccessful' => 0,
            'platform' => 0,  // email reply
        ]);

        $this->service->processIncoming();

        $roster = DB::table('chat_roster')->where('chatid', $room->id)->where('userid', $user1->id)->first();
        $this->assertEquals($msg->id, $roster->lastmsgseen);
        $this->assertEquals($msg->id, $roster->lastmsgemailed);
    }

    // --- Closed chat reopen ---

    public function test_closed_chat_is_reopened_after_processing(): void
    {
        $user1 = $this->createTestUser();
        $user2 = $this->createTestUser();
        $room = $this->createTestChatRoom($user1, $user2);

        // user2's roster entry is CLOSED
        DB::table('chat_roster')->insert([
            'chatid' => $room->id,
            'userid' => $user2->id,
            'status' => ChatRoster::STATUS_CLOSED,
            'lastmsgseen' => null,
            'lastmsgemailed' => null,
        ]);

        $this->createTestChatMessage($room, $user1, [
            'processingrequired' => 1,
            'processingsuccessful' => 0,
            'platform' => 1,
        ]);

        $this->service->processIncoming();

        $roster = DB::table('chat_roster')->where('chatid', $room->id)->where('userid', $user2->id)->first();
        $this->assertEquals(ChatRoster::STATUS_OFFLINE, $roster->status);
    }

    public function test_closed_chat_stays_closed_while_the_message_is_held(): void
    {
        $sender = $this->createTestUser(['chatmodstatus' => 'Fully']);
        $recipient = $this->createTestUser();
        $room = $this->createTestChatRoom($sender, $recipient);

        DB::table('chat_roster')->insert([
            'chatid' => $room->id,
            'userid' => $recipient->id,
            'status' => ChatRoster::STATUS_CLOSED,
            'lastmsgseen' => null,
            'lastmsgemailed' => null,
        ]);

        $msg = $this->createTestChatMessage($room, $sender, [
            'processingrequired' => 1,
            'processingsuccessful' => 0,
            'platform' => 1,
        ]);

        $this->service->processIncoming();

        $this->assertEquals(1, DB::table('chat_messages')->where('id', $msg->id)->value('reviewrequired'));
        $this->assertEquals(
            ChatRoster::STATUS_CLOSED,
            DB::table('chat_roster')->where('chatid', $room->id)->where('userid', $recipient->id)->value('status'),
            'a held message must not reopen a chat the recipient closed'
        );
    }

    public function test_nudge_does_not_reopen_a_chat_the_other_person_closed(): void
    {
        $user1 = $this->createTestUser();
        $user2 = $this->createTestUser();
        $room = $this->createTestChatRoom($user1, $user2);

        DB::table('chat_roster')->insert([
            'chatid' => $room->id,
            'userid' => $user2->id,
            'status' => ChatRoster::STATUS_CLOSED,
            'lastmsgseen' => null,
            'lastmsgemailed' => null,
        ]);

        $this->createTestChatMessage($room, $user1, [
            'type' => ChatMessage::TYPE_NUDGE,
            'processingrequired' => 1,
            'processingsuccessful' => 0,
            'platform' => 1,
        ]);

        $this->service->processIncoming();

        $roster = DB::table('chat_roster')->where('chatid', $room->id)->where('userid', $user2->id)->first();
        $this->assertEquals(ChatRoster::STATUS_CLOSED, $roster->status, 'a nudge leaves the closed chat closed');
    }

    public function test_nudge_reopens_the_nudgers_own_closed_chat_but_not_the_other_persons(): void
    {
        $nudger = $this->createTestUser();
        $other = $this->createTestUser();
        $room = $this->createTestChatRoom($nudger, $other);

        foreach ([$nudger, $other] as $user) {
            DB::table('chat_roster')->insert([
                'chatid' => $room->id,
                'userid' => $user->id,
                'status' => ChatRoster::STATUS_CLOSED,
                'lastmsgseen' => null,
                'lastmsgemailed' => null,
            ]);
        }

        $this->createTestChatMessage($room, $nudger, [
            'type' => ChatMessage::TYPE_NUDGE,
            'processingrequired' => 1,
            'processingsuccessful' => 0,
            'platform' => 1,
        ]);

        $this->service->processIncoming();

        $status = fn ($user) => DB::table('chat_roster')->where('chatid', $room->id)->where('userid', $user->id)->value('status');
        $this->assertNotEquals(ChatRoster::STATUS_CLOSED, $status($nudger), 'the nudger has just acted in the chat, so it is open for them');
        $this->assertEquals(ChatRoster::STATUS_CLOSED, $status($other), 'the other person keeps their chat closed');
    }

    public function test_blocked_chat_stays_blocked_after_processing(): void
    {
        $user1 = $this->createTestUser();
        $user2 = $this->createTestUser();
        $room = $this->createTestChatRoom($user1, $user2);

        // user2's roster entry is BLOCKED
        DB::table('chat_roster')->insert([
            'chatid' => $room->id,
            'userid' => $user2->id,
            'status' => ChatRoster::STATUS_BLOCKED,
            'lastmsgseen' => null,
            'lastmsgemailed' => null,
        ]);

        $this->createTestChatMessage($room, $user1, [
            'processingrequired' => 1,
            'processingsuccessful' => 0,
            'platform' => 1,
        ]);

        $this->service->processIncoming();

        $roster = DB::table('chat_roster')->where('chatid', $room->id)->where('userid', $user2->id)->first();
        $this->assertEquals(ChatRoster::STATUS_BLOCKED, $roster->status);
    }

    // --- Review cascade ---

    public function test_message_held_when_previous_message_under_review(): void
    {
        $user1 = $this->createTestUser();
        $user2 = $this->createTestUser();
        $room = $this->createTestChatRoom($user1, $user2);

        // Previous message from user2 is under review
        $this->createTestChatMessage($room, $user2, [
            'reviewrequired' => 1,
            'processingrequired' => 0,
            'processingsuccessful' => 1,
        ]);

        // New message from user1 needs processing
        $msg = $this->createTestChatMessage($room, $user1, [
            'processingrequired' => 1,
            'processingsuccessful' => 0,
            'platform' => 1,
        ]);

        $this->service->processIncoming();

        $updated = DB::table('chat_messages')->where('id', $msg->id)->first();
        $this->assertEquals(1, $updated->reviewrequired);
        $this->assertEquals(0, $updated->processingrequired);
        $this->assertEquals(1, $updated->processingsuccessful);
    }

    // Regression: Discourse #9656. Once a member has a message held for review,
    // EVERY subsequent message must also be held until a mod clears them. V1's
    // chat_process daemon processed one message at a time, so the hold chain
    // propagated naturally. This service processes a whole burst at once, and the
    // chain query previously looked at the newest OTHER row (id != $id) — which,
    // mid-batch, is a later not-yet-processed message with reviewrequired = 0, so
    // the chain broke and innocuous messages between worry-word ones were
    // delivered. The chain must follow the immediately preceding message.
    public function test_hold_chain_propagates_across_a_burst_of_messages(): void
    {
        $user1 = $this->createTestUser();
        $user2 = $this->createTestUser();
        $room = $this->createTestChatRoom($user1, $user2);

        // An earlier message from user1 is already held for review.
        $this->createTestChatMessage($room, $user1, [
            'reviewrequired' => 1,
            'processingrequired' => 0,
            'processingsuccessful' => 1,
        ]);

        // Two further innocuous messages arrive in the SAME batch (both pending).
        // The second has the higher id, so under the old id != $id query it is the
        // "newest other row" seen while processing the first.
        $first = $this->createTestChatMessage($room, $user1, [
            'message' => 'innocuous one',
            'processingrequired' => 1,
            'processingsuccessful' => 0,
            'platform' => 1,
        ]);
        $second = $this->createTestChatMessage($room, $user1, [
            'message' => 'innocuous two',
            'processingrequired' => 1,
            'processingsuccessful' => 0,
            'platform' => 1,
        ]);

        $this->service->processIncoming();

        $u1 = DB::table('chat_messages')->where('id', $first->id)->first();
        $u2 = DB::table('chat_messages')->where('id', $second->id)->first();
        $this->assertEquals(1, $u1->reviewrequired, 'message after a held one must also be held');
        $this->assertEquals(1, $u2->reviewrequired, 'hold chain must continue through the whole burst');
    }

    // --- Content checks for Moderated members (regression: Discourse #9706) ---
    //
    // V1 ChatMessage::process() ran Spam::checkReview() on Moderated members'
    // messages and held any that matched. That scan was dropped when chat
    // processing was migrated to ChatProcessService, letting graphic/spam chat
    // content through unflagged. These tests pin the restored behaviour.

    public function test_moderated_user_message_with_concern_keyword_is_held_for_review(): void
    {
        DB::table('concern_keywords')->insert([
            'keyword' => 'testbadword_chat',
            'category' => 'review',
            'action' => 'flag',
            'match_mode' => 'literal',
            'scope' => 'global',
        ]);

        $sender = $this->createTestUser(['chatmodstatus' => 'Moderated']);
        $recipient = $this->createTestUser();
        $room = $this->createTestChatRoom($sender, $recipient);

        $msg = $this->createTestChatMessage($room, $sender, [
            'message' => 'Hello there testbadword_chat have a look',
            'processingrequired' => 1,
            'processingsuccessful' => 0,
            'platform' => 1,
        ]);

        $this->service->processIncoming();

        $updated = DB::table('chat_messages')->where('id', $msg->id)->first();
        $this->assertEquals(1, $updated->reviewrequired, 'Moderated member message matching a concern keyword should be held for review');
        // The specific check is surfaced as the reportreason so the modtools
        // review UI can tell the moderator WHY (a concern/worry word) instead of
        // the unhelpful "...no more information about why".
        $this->assertEquals('WorryWord', $updated->reportreason);
        $this->assertEquals(1, $updated->processingsuccessful);
    }

    public function test_held_message_reportreason_reflects_the_specific_check(): void
    {
        // A money symbol must be surfaced as reportreason 'Money', not the generic
        // 'Spam', so the review UI shows "It looks like it refers to money."
        $sender = $this->createTestUser(['chatmodstatus' => 'Moderated']);
        $recipient = $this->createTestUser();
        $room = $this->createTestChatRoom($sender, $recipient);

        $msg = $this->createTestChatMessage($room, $sender, [
            'message' => 'I can do it for £50 if you collect',
            'processingrequired' => 1,
            'processingsuccessful' => 0,
            'platform' => 1,
        ]);

        $this->service->processIncoming();

        $updated = DB::table('chat_messages')->where('id', $msg->id)->first();
        $this->assertEquals(1, $updated->reviewrequired, 'A money symbol from a Moderated member should be held');
        $this->assertEquals('Money', $updated->reportreason, 'reportreason must name the specific check (Money), not generic Spam');
    }

    public function test_moderated_user_clean_message_is_not_held(): void
    {
        $sender = $this->createTestUser(['chatmodstatus' => 'Moderated']);
        $recipient = $this->createTestUser();
        $room = $this->createTestChatRoom($sender, $recipient);

        $msg = $this->createTestChatMessage($room, $sender, [
            'message' => 'Hi, is the lamp still available please?',
            'processingrequired' => 1,
            'processingsuccessful' => 0,
            'platform' => 1,
        ]);

        $this->service->processIncoming();

        $updated = DB::table('chat_messages')->where('id', $msg->id)->first();
        $this->assertEquals(0, $updated->reviewrequired, 'Clean message from a Moderated member should pass through');
        $this->assertNull($updated->reportreason);
    }

    public function test_moderated_user_message_with_phone_number_is_not_held(): void
    {
        // Sharing a phone number to arrange a handover is normal, so chat
        // messages are deliberately NOT phone-number checked (V1 parity).
        $sender = $this->createTestUser(['chatmodstatus' => 'Moderated']);
        $recipient = $this->createTestUser();
        $room = $this->createTestChatRoom($sender, $recipient);

        $msg = $this->createTestChatMessage($room, $sender, [
            'message' => 'Text me on 07700 900123 to arrange',
            'processingrequired' => 1,
            'processingsuccessful' => 0,
            'platform' => 1,
        ]);

        $this->service->processIncoming();

        $updated = DB::table('chat_messages')->where('id', $msg->id)->first();
        $this->assertEquals(0, $updated->reviewrequired, 'A bare phone number in chat should NOT be held for review');
        $this->assertNull($updated->reportreason);
    }

    public function test_unmoderated_user_message_is_not_content_checked(): void
    {
        DB::table('concern_keywords')->insert([
            'keyword' => 'testbadword_chat',
            'category' => 'review',
            'action' => 'flag',
            'match_mode' => 'literal',
            'scope' => 'global',
        ]);

        $sender = $this->createTestUser(['chatmodstatus' => 'Unmoderated']);
        $recipient = $this->createTestUser();
        $room = $this->createTestChatRoom($sender, $recipient);

        $msg = $this->createTestChatMessage($room, $sender, [
            'message' => 'Hello there testbadword_chat have a look',
            'processingrequired' => 1,
            'processingsuccessful' => 0,
            'platform' => 1,
        ]);

        $this->service->processIncoming();

        $updated = DB::table('chat_messages')->where('id', $msg->id)->first();
        $this->assertEquals(0, $updated->reviewrequired, 'Unmoderated members bypass content checks (V1 parity)');
    }

    public function test_fully_moderated_user_message_is_always_held(): void
    {
        $sender = $this->createTestUser(['chatmodstatus' => 'Fully']);
        $recipient = $this->createTestUser();
        $room = $this->createTestChatRoom($sender, $recipient);

        $msg = $this->createTestChatMessage($room, $sender, [
            'message' => 'Hi, is the lamp still available please?',
            'processingrequired' => 1,
            'processingsuccessful' => 0,
            'platform' => 1,
        ]);

        $this->service->processIncoming();

        $updated = DB::table('chat_messages')->where('id', $msg->id)->first();
        $this->assertEquals(1, $updated->reviewrequired, 'Fully moderated members have every message held');
        $this->assertEquals('Spam', $updated->reportreason);
    }

    public function test_moderated_user_system_message_is_not_content_checked(): void
    {
        DB::table('concern_keywords')->insert([
            'keyword' => 'testbadword_chat',
            'category' => 'review',
            'action' => 'flag',
            'match_mode' => 'literal',
            'scope' => 'global',
        ]);

        $sender = $this->createTestUser(['chatmodstatus' => 'Moderated']);
        $recipient = $this->createTestUser();
        $room = $this->createTestChatRoom($sender, $recipient);

        $msg = $this->createTestChatMessage($room, $sender, [
            'message' => 'System note containing testbadword_chat',
            'type' => ChatMessage::TYPE_SYSTEM,
            'processingrequired' => 1,
            'processingsuccessful' => 0,
            'platform' => 1,
        ]);

        $this->service->processIncoming();

        $updated = DB::table('chat_messages')->where('id', $msg->id)->first();
        $this->assertEquals(0, $updated->reviewrequired, 'System/templated messages are not content checked');
    }

    // --- Push notification enqueue (Discourse: chat push lost since 2026-05-08) ---
    //
    // V1 ChatMessage::process() called notifyMembers() after a message passed
    // spam/review/ban checks. That FCM-push side was dropped when chat_process.php
    // was migrated to ChatProcessService (commit 5cbb607b7), leaving users with
    // no push for new chat messages — only the delayed digest email. Restore
    // V1 parity by enqueuing a push_notify_chat_message background task for
    // every successfully processed, non-held message.

    public function test_successfully_processed_message_enqueues_push_notification_task(): void
    {
        $user1 = $this->createTestUser();
        $user2 = $this->createTestUser();
        $room = $this->createTestChatRoom($user1, $user2);

        $msg = $this->createTestChatMessage($room, $user1, [
            'processingrequired' => 1,
            'processingsuccessful' => 0,
            'platform' => 1,
        ]);

        $this->service->processIncoming();

        $task = DB::table('background_tasks')
            ->where('task_type', 'push_notify_chat_message')
            ->orderByDesc('id')
            ->first();

        $this->assertNotNull($task, 'Expected a push_notify_chat_message task to be queued for a successfully processed message');
        $data = json_decode($task->data, TRUE);
        $this->assertEquals($msg->id, $data['message_id']);
    }

    public function test_held_for_review_message_does_not_enqueue_push(): void
    {
        // Fully-moderated sender → every message is held automatically.
        $sender = $this->createTestUser(['chatmodstatus' => 'Fully']);
        $recipient = $this->createTestUser();
        $room = $this->createTestChatRoom($sender, $recipient);

        $msg = $this->createTestChatMessage($room, $sender, [
            'processingrequired' => 1,
            'processingsuccessful' => 0,
            'platform' => 1,
        ]);

        $this->service->processIncoming();

        $task = DB::table('background_tasks')
            ->where('task_type', 'push_notify_chat_message')
            ->first();

        $this->assertNull($task, 'Held-for-review messages must not push — V1 invariant');

        // Sanity: message was processed and held, not discarded.
        $updated = DB::table('chat_messages')->where('id', $msg->id)->first();
        $this->assertEquals(1, $updated->reviewrequired);
        $this->assertEquals(1, $updated->processingsuccessful);
    }

    public function test_spammer_message_does_not_enqueue_push(): void
    {
        $sender = $this->createTestUser();
        $recipient = $this->createTestUser();
        $room = $this->createTestChatRoom($sender, $recipient);

        DB::table('spam_users')->insert([
            'userid' => $sender->id,
            'collection' => 'Spammer',
            'added' => now(),
        ]);

        $this->createTestChatMessage($room, $sender, [
            'processingrequired' => 1,
            'processingsuccessful' => 0,
            'platform' => 1,
        ]);

        $this->service->processIncoming();

        $task = DB::table('background_tasks')
            ->where('task_type', 'push_notify_chat_message')
            ->first();

        $this->assertNull($task, 'Spammer messages must not push');
    }

    // --- Block keywords drop the message (V1 parity: Spam::checkSpam) ---
    //
    // A Freegle-wide concern keyword with action 'block' does not hold the message
    // for review; it drops it: reviewrequired = 0, reviewrejected = 1, the row a
    // moderator's Reject writes. It never reaches the recipient, never enters the
    // Chat Review queue and never pushes. Only the keyword's action carries this:
    // links, money and language checks hold for review as before.

    private function seedBlockKeyword(string $word): void
    {
        DB::table('concern_keywords')->insert([
            'keyword' => $word,
            'category' => 'scam',
            'action' => 'block',
            'match_mode' => 'literal',
            'scope' => 'global',
        ]);
    }

    public function test_moderated_user_message_with_block_keyword_is_dropped_not_held(): void
    {
        $word = 'testblockword' . uniqid();
        $this->seedBlockKeyword($word);

        $sender = $this->createTestUser(['chatmodstatus' => 'Moderated']);
        $recipient = $this->createTestUser();
        $room = $this->createTestChatRoom($sender, $recipient);
        DB::table('chat_roster')->insert([
            'chatid' => $room->id, 'userid' => $recipient->id,
            'status' => ChatRoster::STATUS_CLOSED, 'lastmsgseen' => null, 'lastmsgemailed' => null,
        ]);

        $msg = $this->createTestChatMessage($room, $sender, [
            'message' => "Claim your voucher at {$word} today",
            'type' => ChatMessage::TYPE_INTERESTED,
            'processingrequired' => 1,
            'processingsuccessful' => 0,
            'platform' => 1,
        ]);
        // Creating the message stamps the room; clear that so the assertion
        // below sees only what processing does.
        DB::table('chat_rooms')->where('id', $room->id)->update(['latestmessage' => null]);

        $count = $this->service->processIncoming();

        $updated = DB::table('chat_messages')->where('id', $msg->id)->first();
        $this->assertEquals(0, $updated->reviewrequired, 'a block keyword must not put the message in the review queue');
        $this->assertEquals(1, $updated->reviewrejected, 'a block keyword drops the message, as a moderator Reject would');
        $this->assertNull($updated->reviewedby, 'nobody reviewed it');
        $this->assertEquals('WorryWord', $updated->reportreason, 'the reason stays so a moderator opening the chat can see why');
        $this->assertEquals(0, $updated->processingrequired);
        $this->assertEquals(1, $updated->processingsuccessful);

        $this->assertNull(
            DB::table('background_tasks')->where('task_type', 'push_notify_chat_message')->first(),
            'a dropped message must not push'
        );
        $this->assertNull(
            DB::table('chat_rooms')->where('id', $room->id)->value('latestmessage'),
            'a dropped message must not surface the room in the recipient\'s chat list'
        );
        $this->assertEquals(
            ChatRoster::STATUS_CLOSED,
            DB::table('chat_roster')->where('chatid', $room->id)->where('userid', $recipient->id)->value('status'),
            'a dropped message must not reopen a chat the recipient closed'
        );
        $this->assertEquals(1, $count, 'a dropped message counts as processed');
        $this->assertEquals(1, $this->service->droppedCount());
    }

    public function test_closing_message_on_an_outcome_is_checked_like_any_other(): void
    {
        $word = 'testblockword' . uniqid();
        $this->seedBlockKeyword($word);

        $poster = $this->createTestUser(['chatmodstatus' => 'Moderated']);
        $replier = $this->createTestUser();
        $room = $this->createTestChatRoom($poster, $replier);

        $msg = $this->createTestChatMessage($room, $poster, [
            'message' => "Sorry, it has gone. Try {$word} instead",
            'type' => ChatMessage::TYPE_COMPLETED,
            'processingrequired' => 1,
            'processingsuccessful' => 0,
            'platform' => 1,
        ]);

        $this->service->processIncoming();

        $updated = DB::table('chat_messages')->where('id', $msg->id)->first();
        $this->assertEquals(1, $updated->reviewrejected, 'a block keyword drops the closing message too');
    }

    public function test_changed_interest_message_is_checked_without_notifying_again(): void
    {
        $giver = $this->createTestUser();
        $replier = $this->createTestUser();
        $room = $this->createTestChatRoom($giver, $replier);
        DB::table('chat_roster')->updateOrInsert(
            ['chatid' => $room->id, 'userid' => $giver->id],
            ['status' => ChatRoster::STATUS_CLOSED]
        );

        $msg = $this->createTestChatMessage($room, $replier, [
            'message' => "I'd like these items from your offer:\n#1 Chair × 2",
            'type' => ChatMessage::TYPE_INTERESTED,
            'processingrequired' => 1,
            'processingsuccessful' => 0,
            'processingfailreason' => ChatMessage::PROCESSING_TEXT_CHANGED,
            'platform' => 1,
        ]);

        $this->service->processIncoming();

        $updated = DB::table('chat_messages')->where('id', $msg->id)->first();
        $this->assertEquals(1, $updated->processingsuccessful, 'the changed text is delivered once checked');
        $this->assertNull($updated->processingfailreason);
        $this->assertEquals(
            0,
            DB::table('background_tasks')->where('task_type', BackgroundTask::TASK_PUSH_NOTIFY_CHAT_MESSAGE)
                ->where('data', 'like', '%"message_id":' . $msg->id . '%')->count(),
            'a changed message does not push the giver again'
        );
        $this->assertEquals(
            ChatRoster::STATUS_CLOSED,
            DB::table('chat_roster')->where('chatid', $room->id)->where('userid', $giver->id)->value('status'),
            'a changed message does not reopen a chat the giver closed'
        );
    }

    public function test_flag_keyword_still_holds_for_review_rather_than_dropping(): void
    {
        $word = 'testflagword' . uniqid();
        DB::table('concern_keywords')->insert([
            'keyword' => $word, 'category' => 'review', 'action' => 'flag',
            'match_mode' => 'literal', 'scope' => 'global',
        ]);

        $sender = $this->createTestUser(['chatmodstatus' => 'Moderated']);
        $recipient = $this->createTestUser();
        $room = $this->createTestChatRoom($sender, $recipient);

        $msg = $this->createTestChatMessage($room, $sender, [
            'message' => "Hello there {$word} have a look",
            'processingrequired' => 1,
            'processingsuccessful' => 0,
            'platform' => 1,
        ]);

        $this->service->processIncoming();

        $updated = DB::table('chat_messages')->where('id', $msg->id)->first();
        $this->assertEquals(1, $updated->reviewrequired, 'a flag keyword holds for review');
        $this->assertEquals(0, $updated->reviewrejected, 'a flag keyword never drops');
        $this->assertEquals('WorryWord', $updated->reportreason);
        $this->assertEquals(0, $this->service->droppedCount());
    }

    public function test_fully_moderated_user_message_with_block_keyword_is_dropped(): void
    {
        // 'Fully' normally holds everything for review. V1 let a spam keyword beat
        // that, so the message is dropped rather than queued for a volunteer.
        $word = 'testblockword' . uniqid();
        $this->seedBlockKeyword($word);

        $sender = $this->createTestUser(['chatmodstatus' => 'Fully']);
        $recipient = $this->createTestUser();
        $room = $this->createTestChatRoom($sender, $recipient);

        $msg = $this->createTestChatMessage($room, $sender, [
            'message' => "Confirm your payment at {$word}",
            'processingrequired' => 1,
            'processingsuccessful' => 0,
            'platform' => 1,
        ]);

        $this->service->processIncoming();

        $updated = DB::table('chat_messages')->where('id', $msg->id)->first();
        $this->assertEquals(0, $updated->reviewrequired);
        $this->assertEquals(1, $updated->reviewrejected, 'a block keyword drops even for a fully moderated member');
        $this->assertNull(DB::table('background_tasks')->where('task_type', 'push_notify_chat_message')->first());
    }

    public function test_dropped_message_does_not_hold_the_next_one(): void
    {
        // The hold chain follows reviewrequired. A dropped message has
        // reviewrequired = 0, so, as in V1, it is not a held predecessor.
        $word = 'testblockword' . uniqid();
        $this->seedBlockKeyword($word);

        $sender = $this->createTestUser(['chatmodstatus' => 'Moderated']);
        $recipient = $this->createTestUser();
        $room = $this->createTestChatRoom($sender, $recipient);

        $this->createTestChatMessage($room, $sender, [
            'message' => "Go to {$word}",
            'processingrequired' => 1, 'processingsuccessful' => 0, 'platform' => 1,
        ]);
        $clean = $this->createTestChatMessage($room, $sender, [
            'message' => 'Is the lamp still available?',
            'processingrequired' => 1, 'processingsuccessful' => 0, 'platform' => 1,
        ]);

        $this->service->processIncoming();

        $updated = DB::table('chat_messages')->where('id', $clean->id)->first();
        $this->assertEquals(0, $updated->reviewrequired, 'a dropped predecessor does not hold the next message');
        $this->assertEquals(0, $updated->reviewrejected);
    }

    public function test_block_keyword_drops_even_when_an_allowed_entry_overlaps_it(): void
    {
        // The whitelist holds everyday words. Stripping 'shop' from the text before
        // the scan turned 'ilovefreegle.shop' into 'ilovefreegle.' and the block
        // keyword for the domain matched nothing, so a scam wave was delivered.
        DB::table('concern_keywords')->insertOrIgnore([
            'keyword' => 'shop', 'category' => 'allowed', 'action' => 'flag',
            'match_mode' => 'literal', 'scope' => 'global',
        ]);
        DB::table('concern_keywords')->insertOrIgnore([
            'keyword' => 'Ilovefreegle.shop', 'category' => 'scam', 'action' => 'block',
            'match_mode' => 'literal', 'scope' => 'global',
        ]);

        $sender = $this->createTestUser(['chatmodstatus' => 'Moderated']);
        $recipient = $this->createTestUser();
        $room = $this->createTestChatRoom($sender, $recipient);

        $msg = $this->createTestChatMessage($room, $sender, [
            'message' => "(copy and paste into your browser):\nilovefreegle.shop\n\nOnce confirmed the funds will be credited.",
            'type' => ChatMessage::TYPE_INTERESTED,
            'processingrequired' => 1, 'processingsuccessful' => 0, 'platform' => 1,
        ]);

        $this->service->processIncoming();

        $updated = DB::table('chat_messages')->where('id', $msg->id)->first();
        $this->assertEquals(1, $updated->reviewrejected, 'an allowed word inside a block keyword must not defeat the block');
        $this->assertEquals(0, $updated->reviewrequired);
    }

    // --- Replies waiting for the replier to confirm (Go chat/replyconfirm.go) ---

    /**
     * A reply to an item that looked damaged or too big to carry, with the question the
     * replier was asked about it.
     *
     * @param  array<string, mixed>  $prompt  columns of chat_prompts
     * @param  array<string, mixed>  $replierAttributes  columns of the replier, such as chatmodstatus
     * @param  array<string, mixed>  $reply  columns of the reply
     * @param  array<string, mixed>|null  $earlier  a message the replier wrote earlier in the chat, if any
     */
    private function replyAwaitingConfirmation(array $prompt, array $replierAttributes = [], array $reply = [], ?array $earlier = null): object
    {
        $poster = $this->createTestUser();
        $replier = $this->createTestUser($replierAttributes);
        $freegle = $this->createTestUser();
        $room = $this->createTestChatRoom($poster, $replier);
        $group = $this->createTestGroup();
        $post = $this->createTestMessage($poster, $group);

        if ($earlier !== null) {
            $this->createTestChatMessage($room, $replier, $earlier);
        }

        $reply = $this->createTestChatMessage($room, $replier, $reply + [
            'type' => ChatMessage::TYPE_INTERESTED, 'refmsgid' => $post->id,
            'processingrequired' => 1, 'processingsuccessful' => 0, 'platform' => 1,
        ]);
        $question = $this->createTestChatMessage($room, $freegle, [
            'type' => 'Prompt', 'refmsgid' => $post->id,
            'processingrequired' => 0, 'processingsuccessful' => 0,
        ]);

        DB::table('chat_prompts')->insert(array_merge([
            'chatmsgid' => $question->id, 'msgid' => $post->id, 'msgids' => json_encode([$post->id]),
            'userid' => $replier->id, 'heldchatmsgid' => $reply->id, 'kind' => 'confirm_reply',
            'options' => '[]', 'expires_at' => now()->addDays(3), 'created_at' => now(),
        ], $prompt));

        return $reply;
    }

    public function test_reply_waits_while_the_replier_is_asked_to_confirm(): void
    {
        $reply = $this->replyAwaitingConfirmation([]);

        $this->service->processIncoming();

        $updated = DB::table('chat_messages')->where('id', $reply->id)->first();
        $this->assertEquals(1, $updated->processingrequired, 'the poster must not get the reply before the replier answers');
        $this->assertEquals(0, $updated->processingsuccessful);
    }

    public function test_confirmed_reply_is_delivered(): void
    {
        $reply = $this->replyAwaitingConfirmation(['answer' => 'yes', 'answered_at' => now()]);

        $this->service->processIncoming();

        $updated = DB::table('chat_messages')->where('id', $reply->id)->first();
        $this->assertEquals(0, $updated->processingrequired);
        $this->assertEquals(1, $updated->processingsuccessful);

        // The poster gets the question and the answer in the same step as the reply.
        $questionId = DB::table('chat_prompts')->where('heldchatmsgid', $reply->id)->value('chatmsgid');
        $this->assertEquals(1, DB::table('chat_messages')->where('id', $questionId)->value('processingsuccessful'));
    }

    public function test_question_stays_hidden_while_the_reply_waits(): void
    {
        $reply = $this->replyAwaitingConfirmation([]);

        $this->service->processIncoming();

        $questionId = DB::table('chat_prompts')->where('heldchatmsgid', $reply->id)->value('chatmsgid');
        $this->assertEquals(0, DB::table('chat_messages')->where('id', $questionId)->value('processingsuccessful'),
            'the poster sees nothing until the replier says yes and the reply goes');
    }

    public function test_reply_never_confirmed_is_dropped_with_a_reason(): void
    {
        $reply = $this->replyAwaitingConfirmation(['expires_at' => now()->subMinute()]);

        $this->service->processIncoming();

        $updated = DB::table('chat_messages')->where('id', $reply->id)->first();
        $this->assertEquals(0, $updated->processingrequired);
        $this->assertEquals(0, $updated->processingsuccessful, 'they never said they still wanted it');
        $this->assertEquals(ChatMessage::PROCESSFAIL_NOT_CONFIRMED, $updated->processingfailreason);
    }

    // --- The question reaches the poster only with a reply the poster gets ---

    /** What the poster's chat fetch applies to a message: successful, not held for review and not rejected. */
    private function shownToPoster(int $messageId): bool
    {
        return ChatMessage::query()->visible()->whereKey($messageId)->exists();
    }

    private function questionOf(object $reply): int
    {
        return (int) DB::table('chat_prompts')->where('heldchatmsgid', $reply->id)->value('chatmsgid');
    }

    private function assertReplyAndQuestionHidden(object $reply, string $why): void
    {
        $this->assertFalse($this->shownToPoster($reply->id), "the poster does not get the reply: {$why}");
        $this->assertFalse(
            $this->shownToPoster($this->questionOf($reply)),
            "so the poster is not shown, or emailed, a question about a reply they never get: {$why}"
        );
    }

    public function test_a_confirmed_reply_from_a_member_whose_messages_are_all_held_keeps_its_question_hidden(): void
    {
        $reply = $this->replyAwaitingConfirmation(['answer' => 'yes', 'answered_at' => now()], ['chatmodstatus' => 'Fully']);

        $this->service->processIncoming();

        $updated = DB::table('chat_messages')->where('id', $reply->id)->first();
        $this->assertEquals(1, $updated->reviewrequired, 'the reply is held for a moderator');
        $this->assertEquals(1, $updated->processingsuccessful, 'and is processed, which is why the question was shown with it');
        $this->assertReplyAndQuestionHidden($reply, 'a Fully moderated member');
    }

    public function test_a_confirmed_reply_that_trips_a_content_check_keeps_its_question_hidden(): void
    {
        $reply = $this->replyAwaitingConfirmation(
            ['answer' => 'yes', 'answered_at' => now()],
            ['chatmodstatus' => 'Moderated'],
            ['message' => 'I can pay £50 if you hold it']
        );

        $this->service->processIncoming();

        $this->assertEquals(1, DB::table('chat_messages')->where('id', $reply->id)->value('reviewrequired'));
        $this->assertReplyAndQuestionHidden($reply, 'a Moderated member whose text has a money symbol');
    }

    public function test_a_confirmed_reply_dropped_by_a_block_keyword_keeps_its_question_hidden(): void
    {
        $word = 'testblockword' . uniqid();
        $this->seedBlockKeyword($word);
        $reply = $this->replyAwaitingConfirmation(
            ['answer' => 'yes', 'answered_at' => now()],
            ['chatmodstatus' => 'Moderated'],
            ['message' => "Claim your voucher at {$word} today"]
        );

        $this->service->processIncoming();

        $updated = DB::table('chat_messages')->where('id', $reply->id)->first();
        $this->assertEquals(1, $updated->reviewrejected, 'the reply is dropped');
        $this->assertEquals(1, $updated->processingsuccessful, 'and is processed, which is why the question was shown with it');
        $this->assertReplyAndQuestionHidden($reply, 'a block keyword');
    }

    public function test_a_confirmed_reply_that_follows_a_held_message_keeps_its_question_hidden(): void
    {
        $reply = $this->replyAwaitingConfirmation(
            ['answer' => 'yes', 'answered_at' => now()],
            [],
            [],
            ['reviewrequired' => 1, 'processingrequired' => 0, 'processingsuccessful' => 1]
        );

        $this->service->processIncoming();

        $this->assertEquals(1, DB::table('chat_messages')->where('id', $reply->id)->value('reviewrequired'), 'held with the message before it');
        $this->assertReplyAndQuestionHidden($reply, 'a held message before it');
    }

    public function test_a_confirmed_reply_that_is_delivered_still_shows_its_question(): void
    {
        $reply = $this->replyAwaitingConfirmation(['answer' => 'yes', 'answered_at' => now()], ['chatmodstatus' => 'Unmoderated']);

        $this->service->processIncoming();

        $this->assertTrue($this->shownToPoster($reply->id));
        $this->assertTrue($this->shownToPoster($this->questionOf($reply)), 'the question, the answer and the reply arrive together');
    }

    // --- The question sits between two messages and must not break the hold chain ---

    public function test_the_question_between_a_held_reply_and_the_next_message_does_not_break_the_hold_chain(): void
    {
        // A Moderated member's reply is held for review. The Freegle question about it sits right after it in the chat,
        // and the member's next message follows. With no question the next message is held too, because the one before
        // it is. The question must not let it through ahead of the reply.
        $reply = $this->replyAwaitingConfirmation(
            ['answer' => 'yes', 'answered_at' => now()],
            ['chatmodstatus' => 'Moderated'],
            ['message' => 'I can pay £50 if you hold it']
        );
        $next = $this->createTestChatMessage(ChatRoom::findOrFail($reply->chatid), User::findOrFail($reply->userid), [
            'message' => 'I can come tonight', 'processingrequired' => 1, 'processingsuccessful' => 0, 'platform' => 1,
        ]);
        $this->assertGreaterThan($this->questionOf($reply), $next->id, 'the question is the message before it');

        $this->service->processIncoming();

        $this->assertEquals(1, DB::table('chat_messages')->where('id', $reply->id)->value('reviewrequired'));
        $this->assertEquals(1, DB::table('chat_messages')->where('id', $next->id)->value('reviewrequired'),
            'held, as it would be if the question had not been asked');
        $this->assertEquals('Last', DB::table('chat_messages')->where('id', $next->id)->value('reportreason'), 'for the reason that the message before it is held');
    }

    public function test_a_confirmed_reply_is_not_delivered_after_the_item_has_gone(): void
    {
        $reply = $this->replyAwaitingConfirmation(['answer' => 'yes', 'answered_at' => now()], ['chatmodstatus' => 'Unmoderated']);
        DB::table('messages_outcomes')->insert(['msgid' => $reply->refmsgid, 'outcome' => 'Taken', 'timestamp' => now()]);

        $this->service->processIncoming();

        $updated = DB::table('chat_messages')->where('id', $reply->id)->first();
        $this->assertEquals(0, $updated->processingrequired);
        $this->assertEquals(0, $updated->processingsuccessful, 'the poster is not sent a reply about an item that has gone');
        $this->assertEquals(ChatMessage::PROCESSFAIL_POST_GONE, $updated->processingfailreason);
        $this->assertReplyAndQuestionHidden($reply, 'the item was taken while the reply waited');
    }

    // --- What the replier writes while the question is open waits behind it ---

    /** A further message from the replier, in the chat of the reply. */
    private function furtherMessageFrom(object $reply, array $attributes = []): ChatMessage
    {
        return $this->createTestChatMessage(ChatRoom::findOrFail($reply->chatid), User::findOrFail($reply->userid), $attributes + [
            'message' => 'no thanks, sorry', 'processingrequired' => 1, 'processingsuccessful' => 0, 'platform' => 1,
        ]);
    }

    public function test_a_message_written_while_the_question_is_open_waits_behind_it(): void
    {
        $reply = $this->replyAwaitingConfirmation([]);
        $next = $this->furtherMessageFrom($reply);

        $this->service->processIncoming();

        foreach ([$reply->id, $next->id] as $id) {
            $updated = DB::table('chat_messages')->where('id', $id)->first();
            $this->assertEquals(1, $updated->processingrequired, 'neither reaches the poster until the replier answers yes');
            $this->assertEquals(0, $updated->processingsuccessful);
        }
    }

    public function test_what_the_replier_wrote_is_delivered_after_a_yes_in_the_order_it_was_written(): void
    {
        $reply = $this->replyAwaitingConfirmation(['answer' => 'yes', 'answered_at' => now()], ['chatmodstatus' => 'Unmoderated']);
        $next = $this->furtherMessageFrom($reply);

        $this->service->processIncoming();

        foreach ([$reply->id, $next->id] as $id) {
            $updated = DB::table('chat_messages')->where('id', $id)->first();
            $this->assertEquals(0, $updated->processingrequired);
            $this->assertEquals(1, $updated->processingsuccessful);
        }
    }

    public function test_what_the_replier_wrote_is_dropped_with_the_reply_when_the_question_expires(): void
    {
        $reply = $this->replyAwaitingConfirmation(['expires_at' => now()->subMinute()]);
        $next = $this->furtherMessageFrom($reply, ['date' => now()->subHour()]);

        $this->service->processIncoming();

        foreach ([$reply->id, $next->id] as $id) {
            $updated = DB::table('chat_messages')->where('id', $id)->first();
            $this->assertEquals(0, $updated->processingrequired);
            $this->assertEquals(0, $updated->processingsuccessful);
            $this->assertEquals(ChatMessage::PROCESSFAIL_NOT_CONFIRMED, $updated->processingfailreason);
        }
    }

    public function test_a_message_written_after_the_question_expired_is_not_held(): void
    {
        $reply = $this->replyAwaitingConfirmation(['expires_at' => now()->subHour()]);
        $later = $this->furtherMessageFrom($reply, ['date' => now(), 'message' => 'Hello again'])->id;

        $this->service->processIncoming();

        $updated = DB::table('chat_messages')->where('id', $later)->first();
        $this->assertEquals(0, $updated->processingrequired);
        $this->assertEquals(1, $updated->processingsuccessful, 'the question is over, so this is an ordinary message');
        $this->assertNull($updated->processingfailreason);
    }

    public function test_the_poster_and_other_chats_are_not_held_by_the_question(): void
    {
        $reply = $this->replyAwaitingConfirmation([]);
        $room = ChatRoom::findOrFail($reply->chatid);

        $fromPoster = $this->createTestChatMessage($room, User::findOrFail($room->user1 === $reply->userid ? $room->user2 : $room->user1), [
            'message' => 'Yes, it is', 'processingrequired' => 1, 'processingsuccessful' => 0, 'platform' => 1,
        ]);
        $otherRoom = $this->createTestChatRoom(User::findOrFail($reply->userid), $this->createTestUser());
        $elsewhere = $this->createTestChatMessage($otherRoom, User::findOrFail($reply->userid), [
            'message' => 'Hello', 'processingrequired' => 1, 'processingsuccessful' => 0, 'platform' => 1,
        ]);

        $this->service->processIncoming();

        foreach ([$fromPoster->id, $elsewhere->id] as $id) {
            $updated = DB::table('chat_messages')->where('id', $id)->first();
            $this->assertEquals(0, $updated->processingrequired, 'only the replier in that chat is held');
            $this->assertEquals(1, $updated->processingsuccessful);
        }
    }

    public function test_a_nudge_after_a_held_message_does_not_release_the_next_one(): void
    {
        $sender = $this->createTestUser();
        $recipient = $this->createTestUser();
        $room = $this->createTestChatRoom($sender, $recipient);

        $this->createTestChatMessage($room, $sender, ['reviewrequired' => 1]);
        $this->createTestChatMessage($room, $sender, [
            'type' => ChatMessage::TYPE_NUDGE, 'message' => '', 'reviewrequired' => 0,
        ]);
        $next = $this->createTestChatMessage($room, $sender, [
            'processingrequired' => 1, 'processingsuccessful' => 0,
        ]);

        $this->service->processIncoming();

        $this->assertEquals(1, DB::table('chat_messages')->where('id', $next->id)->value('reviewrequired'));
    }

    public function test_a_photo_caption_with_a_concern_keyword_is_held(): void
    {
        DB::table('concern_keywords')->insert([
            'keyword' => 'testbadword_caption', 'category' => 'review', 'action' => 'flag',
            'match_mode' => 'literal', 'scope' => 'global',
        ]);

        $sender = $this->createTestUser(['chatmodstatus' => 'Moderated']);
        $recipient = $this->createTestUser();
        $room = $this->createTestChatRoom($sender, $recipient);

        $photo = $this->createTestChatMessage($room, $sender, [
            'type' => ChatMessage::TYPE_IMAGE, 'message' => 'see testbadword_caption here',
            'processingrequired' => 1, 'processingsuccessful' => 0,
        ]);
        $plain = $this->createTestChatMessage($this->createTestChatRoom($sender, $this->createTestUser()), $sender, [
            'type' => ChatMessage::TYPE_IMAGE, 'message' => '',
            'processingrequired' => 1, 'processingsuccessful' => 0,
        ]);

        $this->service->processIncoming();

        $this->assertEquals(1, DB::table('chat_messages')->where('id', $photo->id)->value('reviewrequired'));
        $this->assertEquals(0, DB::table('chat_messages')->where('id', $plain->id)->value('reviewrequired'), 'a photo with no caption goes through');
    }

    public function test_address_instructions_are_content_checked(): void
    {
        DB::table('concern_keywords')->insert([
            'keyword' => 'testbadword_address', 'category' => 'review', 'action' => 'flag',
            'match_mode' => 'literal', 'scope' => 'global',
        ]);

        $sender = $this->createTestUser(['chatmodstatus' => 'Moderated']);
        $recipient = $this->createTestUser();
        $room = $this->createTestChatRoom($sender, $recipient);

        $addressId = DB::table('users_addresses')->insertGetId([
            'userid' => $sender->id, 'instructions' => 'Ring the bell, testbadword_address',
        ]);

        $msg = $this->createTestChatMessage($room, $sender, [
            'type' => ChatMessage::TYPE_ADDRESS, 'message' => (string) $addressId,
            'processingrequired' => 1, 'processingsuccessful' => 0,
        ]);

        $this->service->processIncoming();

        $this->assertEquals(1, DB::table('chat_messages')->where('id', $msg->id)->value('reviewrequired'));
    }
}
