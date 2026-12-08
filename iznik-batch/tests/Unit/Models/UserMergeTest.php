<?php

namespace Tests\Unit\Models;

use App\Models\User;
use App\Services\TrashNothing\Sync\TnUserIdMergeConflict;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Exceptions;
use Tests\TestCase;

/**
 * Tests for User::merge() — ported from the legacy V1 PHP UserTest::testMerge()
 * and iznik-server-go TestPostUserMerge.
 */
class UserMergeTest extends TestCase
{
    private const MERGE_REASON = 'Test merge';
    private const OLDER_DATE = '2020-01-01 00:00:00';

    public function test_merge_consolidates_emails(): void
    {
        $user1 = $this->createTestUser();
        $user2 = $this->createTestUser();

        $extraEmail = $this->createTestUserEmail($user2);

        $this->assertTrue(User::merge($user1->id, $user2->id, self::MERGE_REASON));

        // All emails from user2 should now belong to user1.
        $user1Emails = DB::table('users_emails')->where('userid', $user1->id)->pluck('email')->toArray();
        $this->assertContains($extraEmail->email, $user1Emails);

        // user2 should have no emails left.
        $this->assertEquals(0, DB::table('users_emails')->where('userid', $user2->id)->count());
    }

    public function test_merge_preserves_user1_primary_email(): void
    {
        $user1 = $this->createTestUser();
        $user2 = $this->createTestUser();

        $user1PrimaryEmail = $user1->email_preferred;

        $this->assertTrue(User::merge($user1->id, $user2->id, self::MERGE_REASON));

        // user1's original primary should still be preferred.
        $preferred = DB::table('users_emails')
            ->where('userid', $user1->id)
            ->where('preferred', 1)
            ->value('email');

        $this->assertEquals($user1PrimaryEmail, $preferred);
    }

    public function test_merge_transfers_messages(): void
    {
        $user1 = $this->createTestUser();
        $user2 = $this->createTestUser();

        $message = $this->createTestMessage($user2);

        $this->assertTrue(User::merge($user1->id, $user2->id, self::MERGE_REASON));

        // Message should now belong to user1.
        $fromUser = DB::table('messages')->where('id', $message->id)->value('fromuser');
        $this->assertEquals($user1->id, $fromUser);
    }

    public function test_merge_deletes_source_user(): void
    {
        $user1 = $this->createTestUser();
        $user2 = $this->createTestUser();

        $user2Id = $user2->id;

        $this->assertTrue(User::merge($user1->id, $user2->id, self::MERGE_REASON));

        $this->assertNull(User::find($user2Id));
    }

    public function test_merge_logs_action(): void
    {
        $user1 = $this->createTestUser();
        $user2 = $this->createTestUser();

        $this->assertTrue(User::merge($user1->id, $user2->id, self::MERGE_REASON));

        $log = DB::table('logs')
            ->where('user', $user1->id)
            ->where('type', 'User')
            ->where('subtype', 'Merged')
            ->first();

        $this->assertNotNull($log);
        $this->assertStringContainsString('Merged', $log->text);
    }

    public function test_merge_preserves_highest_system_role(): void
    {
        $user1 = $this->createTestUser(['systemrole' => User::SYSTEMROLE_USER]);
        $user2 = $this->createTestUser(['systemrole' => User::SYSTEMROLE_SUPPORT]);

        $this->assertTrue(User::merge($user1->id, $user2->id, self::MERGE_REASON));

        $role = DB::table('users')->where('id', $user1->id)->value('systemrole');
        $this->assertEquals(User::SYSTEMROLE_SUPPORT, $role);
    }

    public function test_merge_keeps_the_stricter_posting_status(): void
    {
        $clean = $this->createTestUser(['postingstatus' => 'DEFAULT']);
        $prohibited = $this->createTestUser(['postingstatus' => 'PROHIBITED']);
        $this->assertTrue(User::merge($clean->id, $prohibited->id, self::MERGE_REASON));
        $this->assertEquals('PROHIBITED', DB::table('users')->where('id', $clean->id)->value('postingstatus'));

        $unmoderated = $this->createTestUser(['postingstatus' => 'UNMODERATED']);
        $moderated = $this->createTestUser(['postingstatus' => 'MODERATED']);
        $this->assertTrue(User::merge($unmoderated->id, $moderated->id, self::MERGE_REASON));
        $this->assertEquals('MODERATED', DB::table('users')->where('id', $unmoderated->id)->value('postingstatus'));

        $restricted = $this->createTestUser(['postingstatus' => 'PROHIBITED']);
        $other = $this->createTestUser(['postingstatus' => 'DEFAULT']);
        $this->assertTrue(User::merge($restricted->id, $other->id, self::MERGE_REASON));
        $this->assertEquals('PROHIBITED', DB::table('users')->where('id', $restricted->id)->value('postingstatus'), 'a clean absorbed account does not loosen the survivor');
    }

    /**
     * TrashNothing accounts are never merged with a Freegle account, in either direction, whether
     * the account is known by its TN id or by its preferred TN address. MergeUsersTx in
     * iznik-server-go refuses the same.
     */
    public function test_merge_refuses_a_tn_account_with_a_freegle_account_and_reports_it(): void
    {
        Exceptions::fake();

        $freegle  = $this->createTestUser();
        $stamped  = $this->createTestUser(['tnuserid' => 99020206]);
        $byAddress = $this->createTestUser([
            'email_preferred' => 'byaddress-' . uniqid() . '-g1@user.trashnothing.com',
        ]);

        $this->assertFalse(User::merge($freegle->id, $stamped->id, self::MERGE_REASON));
        $this->assertFalse(User::merge($stamped->id, $freegle->id, self::MERGE_REASON));
        $this->assertFalse(User::merge($freegle->id, $byAddress->id, self::MERGE_REASON));

        $this->assertNotNull(User::find($freegle->id));
        $this->assertNotNull(User::find($stamped->id));
        $this->assertNotNull(User::find($byAddress->id));
        $this->assertEquals(99020206, DB::table('users')->where('id', $stamped->id)->value('tnuserid'));
        $this->assertNull(DB::table('users')->where('id', $freegle->id)->value('tnuserid'));

        Exceptions::assertReportedCount(3);
        Exceptions::assertReported(fn (TnUserIdMergeConflict $e) =>
            str_contains($e->getMessage(), 'Refused merge of a Trash Nothing account'));
    }

    /**
     * Nor with each other: a stamped account and a twin holding the same username are two accounts,
     * and only a TN id says which is the member's.
     */
    public function test_merge_refuses_a_tn_twin_with_the_same_username(): void
    {
        Exceptions::fake();

        $username = 'twin-' . uniqid();
        $stamped  = $this->createTestUser([
            'tnuserid'        => 99020207,
            'email_preferred' => "{$username}-g1@user.trashnothing.com",
        ]);
        $twin = $this->createTestUser(['email_preferred' => "{$username}-g2@user.trashnothing.com"]);

        $this->assertFalse(User::merge($stamped->id, $twin->id, self::MERGE_REASON));

        $this->assertNotNull(User::find($twin->id));
        Exceptions::assertReported(TnUserIdMergeConflict::class);
    }

    public function test_merge_refuses_different_tn_user_ids_and_reports_it(): void
    {
        Exceptions::fake();

        $user1 = $this->createTestUser(['tnuserid' => 99020201]);
        $user2 = $this->createTestUser(['tnuserid' => 99020202]);

        $this->assertFalse(User::merge($user1->id, $user2->id, self::MERGE_REASON));

        $this->assertNotNull(User::find($user1->id));
        $this->assertNotNull(User::find($user2->id));
        $this->assertEquals(99020202, DB::table('users')->where('id', $user2->id)->value('tnuserid'));

        // Reported, so it reaches Sentry: one report naming both accounts.
        Exceptions::assertReportedCount(1);
        Exceptions::assertReported(fn (TnUserIdMergeConflict $e) =>
            str_contains($e->getMessage(), 'Refused merge')
            && str_contains($e->getMessage(), '99020201')
            && str_contains($e->getMessage(), '99020202'));
    }

    /** Never means never: forcing a merge passes canMerge() and nothing else. */
    public function test_forced_merge_of_tn_accounts_is_still_refused(): void
    {
        Exceptions::fake();

        $user1 = $this->createTestUser(['tnuserid' => 99020203]);
        $user2 = $this->createTestUser(['tnuserid' => 99020204]);

        $this->assertFalse(User::merge($user1->id, $user2->id, self::MERGE_REASON, true));

        $this->assertNotNull(User::find($user2->id));
        $this->assertEquals(99020204, DB::table('users')->where('id', $user2->id)->value('tnuserid'));

        Exceptions::assertReportedCount(1);
        Exceptions::assertReported(fn (TnUserIdMergeConflict $e) =>
            str_contains($e->getMessage(), 'Refused merge'));
    }

    private function giveTnAddress(User $user, string $localPart): void
    {
        DB::table('users_emails')->insert([
            'userid'    => $user->id,
            'email'     => $localPart . '-' . uniqid() . '-g1@user.trashnothing.com',
            'preferred' => 0,
        ]);
    }

    /**
     * Two usernames may be two members, as two TN ids are, and a merge cannot be undone. Neither is
     * a TrashNothing account here (the TN addresses are not preferred), so the usernames refuse it.
     */
    public function test_merge_refuses_two_tn_usernames_and_reports_it(): void
    {
        Exceptions::fake();

        $user1 = $this->createTestUser();
        $user2 = $this->createTestUser();
        $this->giveTnAddress($user1, 'one');
        $this->giveTnAddress($user2, 'two');

        $this->assertFalse(User::merge($user1->id, $user2->id, self::MERGE_REASON));

        $this->assertNotNull(User::find($user1->id));
        $this->assertNotNull(User::find($user2->id));

        Exceptions::assertReportedCount(1);
        Exceptions::assertReported(fn (TnUserIdMergeConflict $e) =>
            str_contains($e->getMessage(), 'Refused merge')
            && str_contains($e->getMessage(), 'two TN usernames'));
    }

    public function test_forced_merge_of_two_tn_usernames_is_still_refused(): void
    {
        Exceptions::fake();

        $user1 = $this->createTestUser();
        $user2 = $this->createTestUser();
        $this->giveTnAddress($user1, 'one');
        $this->giveTnAddress($user2, 'two');

        $this->assertFalse(User::merge($user1->id, $user2->id, self::MERGE_REASON, true));

        $this->assertNotNull(User::find($user2->id));

        Exceptions::assertReportedCount(1);
        Exceptions::assertReported(fn (TnUserIdMergeConflict $e) =>
            str_contains($e->getMessage(), 'Refused merge of two TN usernames'));
    }

    public function test_merge_returns_false_for_same_user(): void
    {
        $user = $this->createTestUser();

        $this->assertFalse(User::merge($user->id, $user->id, self::MERGE_REASON));
    }

    public function test_merge_returns_false_for_nonexistent_user(): void
    {
        $user = $this->createTestUser();

        $this->assertFalse(User::merge($user->id, 999999999, self::MERGE_REASON));
    }

    public function test_merge_respects_can_merge_setting(): void
    {
        $user1 = $this->createTestUser(['settings' => ['canmerge' => false]]);
        $user2 = $this->createTestUser();

        $this->assertFalse(User::merge($user1->id, $user2->id, self::MERGE_REASON));

        // user2 should still exist.
        $this->assertNotNull(User::find($user2->id));
    }

    public function test_merge_force_bypasses_can_merge(): void
    {
        $user1 = $this->createTestUser(['settings' => ['canmerge' => false]]);
        $user2 = $this->createTestUser();

        $this->assertTrue(User::merge($user1->id, $user2->id, self::MERGE_REASON, true));

        $this->assertNull(User::find($user2->id));
    }

    public function test_merge_consolidates_chat_rooms(): void
    {
        $user1 = $this->createTestUser();
        $user2 = $this->createTestUser();
        $other = $this->createTestUser();

        // user2 has a chat with 'other'.
        $room = $this->createTestChatRoom($user2, $other);
        $this->createTestChatMessage($room, $user2, ['message' => 'hello from user2']);

        $this->assertTrue(User::merge($user1->id, $user2->id, self::MERGE_REASON));

        // Chat room should now reference user1 instead of user2.
        $mergedRoom = DB::table('chat_rooms')
            ->where(function ($q) use ($user1, $other) {
                $q->where(function ($q2) use ($user1, $other) {
                    $q2->where('user1', $user1->id)->where('user2', $other->id);
                })->orWhere(function ($q2) use ($user1, $other) {
                    $q2->where('user1', $other->id)->where('user2', $user1->id);
                });
            })
            ->first();

        $this->assertNotNull($mergedRoom);
    }

    public function test_merge_merges_chat_messages_into_existing_room(): void
    {
        $user1 = $this->createTestUser();
        $user2 = $this->createTestUser();
        $other = $this->createTestUser();

        // Both user1 and user2 have chats with 'other'.
        $room1 = $this->createTestChatRoom($user1, $other);
        $this->createTestChatMessage($room1, $user1, ['message' => 'from user1']);

        $room2 = $this->createTestChatRoom($user2, $other);
        $this->createTestChatMessage($room2, $user2, ['message' => 'from user2']);

        $this->assertTrue(User::merge($user1->id, $user2->id, self::MERGE_REASON));

        // Both messages should now be in room1.
        $messagesInRoom1 = DB::table('chat_messages')->where('chatid', $room1->id)->count();
        $this->assertEquals(2, $messagesInRoom1);
    }

    public function test_merge_keeps_oldest_added_date(): void
    {
        $user1 = $this->createTestUser(['added' => '2024-06-01 00:00:00']);
        $user2 = $this->createTestUser(['added' => self::OLDER_DATE]);

        $this->assertTrue(User::merge($user1->id, $user2->id, self::MERGE_REASON));

        $added = DB::table('users')->where('id', $user1->id)->value('added');
        $this->assertEquals(self::OLDER_DATE, $added);
    }

    public function test_merge_takes_non_null_fullname_from_user2(): void
    {
        $user1 = $this->createTestUser(['fullname' => null]);
        $user2 = $this->createTestUser(['fullname' => 'Real Name']);

        $this->assertTrue(User::merge($user1->id, $user2->id, self::MERGE_REASON));

        $name = DB::table('users')->where('id', $user1->id)->value('fullname');
        $this->assertEquals('Real Name', $name);
    }
}
