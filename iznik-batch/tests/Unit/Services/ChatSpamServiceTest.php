<?php

namespace Tests\Unit\Services;

use App\Mail\Chat\SpamWarningMail;
use App\Models\ChatRoom;
use App\Services\ChatSpamService;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Mail;
use Tests\TestCase;

class ChatSpamServiceTest extends TestCase
{
    protected ChatSpamService $service;

    protected function setUp(): void
    {
        parent::setUp();
        $this->service = new ChatSpamService();
    }

    /**
     * The probable-spammer query forces chat_messages' date index: without it the optimiser
     * ranges over every message ever reviewed. A hint names an index, so it fails outright if
     * the index is renamed or dropped; this pins both the hint and the index.
     */
    public function test_auto_mark_spam_reads_chat_messages_by_its_date_index(): void
    {
        if (! $this->mySqlOnly('an index hint; PostgreSQL has none and plans the query itself')) {
            return;
        }

        $indexes = collect(\Illuminate\Support\Facades\Schema::getIndexes('chat_messages'))->pluck('name');
        $this->assertContains('date', $indexes, 'chat_messages must keep an index named date');

        $sql = [];
        DB::listen(function ($query) use (&$sql) {
            $sql[] = $query->sql;
        });

        $this->service->autoMarkSpam(true);

        $this->assertNotEmpty(
            array_filter($sql, fn ($s) => str_contains($s, 'FROM chat_messages FORCE INDEX (date)')),
            'the probable-spammer query should force the date index'
        );
    }

    // -------------------------------------------------------------------------
    // warnInnocentUsers
    // -------------------------------------------------------------------------

    public function test_warn_innocent_users_sends_warning_email(): void
    {
        $spammer = $this->createTestUser();
        $innocent = $this->createTestUser();
        $room = $this->createTestChatRoom($spammer, $innocent, [
            'latestmessage' => now()->subDays(3),
            'flaggedspam'   => 0,
        ]);

        DB::table('spam_users')->insert([
            'userid'     => $spammer->id,
            'collection' => 'Spammer',
            'added'      => now(),
        ]);

        // Create a visible message in the room
        $this->createTestChatMessage($room, $spammer, [
            'reviewrequired'      => 0,
            'reviewrejected'      => 0,
            'processingsuccessful' => 1,
        ]);

        Mail::fake();

        $sent = $this->service->warnInnocentUsers();

        $this->assertEquals(1, $sent);
        Mail::assertSent(SpamWarningMail::class, function ($mail) use ($innocent) {
            return $mail->recipient->id === $innocent->id;
        });

        $this->assertEquals(1, $room->fresh()->flaggedspam);
    }

    public function test_warn_innocent_users_skips_already_flagged_rooms(): void
    {
        $spammer = $this->createTestUser();
        $innocent = $this->createTestUser();
        $room = $this->createTestChatRoom($spammer, $innocent, [
            'latestmessage' => now()->subDays(3),
            'flaggedspam'   => 1,
        ]);

        DB::table('spam_users')->insert([
            'userid'     => $spammer->id,
            'collection' => 'Spammer',
            'added'      => now(),
        ]);

        $this->createTestChatMessage($room, $spammer);

        Mail::fake();

        $sent = $this->service->warnInnocentUsers();

        $this->assertEquals(0, $sent);
    }

    public function test_warn_innocent_users_skips_rooms_with_no_visible_messages(): void
    {
        $spammer = $this->createTestUser();
        $innocent = $this->createTestUser();
        $room = $this->createTestChatRoom($spammer, $innocent, [
            'latestmessage' => now()->subDays(3),
            'flaggedspam'   => 0,
        ]);

        DB::table('spam_users')->insert([
            'userid'     => $spammer->id,
            'collection' => 'Spammer',
            'added'      => now(),
        ]);

        // Message held for review — not visible
        $this->createTestChatMessage($room, $spammer, [
            'reviewrequired'      => 1,
            'reviewrejected'      => 0,
            'processingsuccessful' => 0,
        ]);

        Mail::fake();

        $sent = $this->service->warnInnocentUsers();

        $this->assertEquals(0, $sent);
    }

    public function test_warn_innocent_users_skips_old_rooms(): void
    {
        $spammer = $this->createTestUser();
        $innocent = $this->createTestUser();
        $room = $this->createTestChatRoom($spammer, $innocent, [
            'latestmessage' => now()->subDays(10),
            'flaggedspam'   => 0,
        ]);

        DB::table('spam_users')->insert([
            'userid'     => $spammer->id,
            'collection' => 'Spammer',
            'added'      => now(),
        ]);

        $this->createTestChatMessage($room, $spammer);

        Mail::fake();

        $sent = $this->service->warnInnocentUsers();

        $this->assertEquals(0, $sent);
    }

    /**
     * Regression: messages_groups has no `id` column (PK is composite (msgid, groupid)).
     * Using ->orderByDesc('id') previously threw SQLSTATE[42S22] for any reply path
     * where a chat_message had a refmsgid pointing at a real message, causing
     * chats:process-spam to fail every 5 minutes in prod.
     */
    public function test_warn_innocent_users_with_refmsgid_does_not_throw_on_messages_groups_lookup(): void
    {
        $spammer = $this->createTestUser();
        $innocent = $this->createTestUser();
        $group = $this->createTestGroup();
        $msg = $this->createTestMessage($spammer, $group, [
            'subject' => 'OFFER: Test (Town)',
        ]);
        $room = $this->createTestChatRoom($spammer, $innocent, [
            'latestmessage' => now()->subDays(3),
            'flaggedspam'   => 0,
        ]);

        DB::table('spam_users')->insert([
            'userid'     => $spammer->id,
            'collection' => 'Spammer',
            'added'      => now(),
        ]);

        // Visible chat message that references the offer — exercises the
        // findReplyDetails path that queries messages_groups for the group.
        $this->createTestChatMessage($room, $spammer, [
            'refmsgid'             => $msg->id,
            'reviewrequired'       => 0,
            'reviewrejected'       => 0,
            'processingsuccessful' => 1,
        ]);

        Mail::fake();

        $sent = $this->service->warnInnocentUsers();

        $this->assertEquals(1, $sent);
        Mail::assertSent(SpamWarningMail::class);
    }

    public function test_warn_innocent_users_identifies_innocent_when_user2_is_spammer(): void
    {
        $innocent = $this->createTestUser();
        $spammer = $this->createTestUser();

        // Room where innocent=user1, spammer=user2
        $room = $this->createTestChatRoom($innocent, $spammer, [
            'latestmessage' => now()->subDays(3),
            'flaggedspam'   => 0,
        ]);

        DB::table('spam_users')->insert([
            'userid'     => $spammer->id,
            'collection' => 'Spammer',
            'added'      => now(),
        ]);

        $this->createTestChatMessage($room, $spammer, [
            'reviewrequired'      => 0,
            'reviewrejected'      => 0,
            'processingsuccessful' => 1,
        ]);

        Mail::fake();

        $sent = $this->service->warnInnocentUsers();

        $this->assertEquals(1, $sent);
        Mail::assertSent(SpamWarningMail::class, function ($mail) use ($innocent) {
            return $mail->recipient->id === $innocent->id;
        });
    }

    // -------------------------------------------------------------------------
    // autoMarkSpam
    // -------------------------------------------------------------------------

    public function test_auto_mark_spam_marks_pending_messages_for_high_rejection_users(): void
    {
        $user = $this->createTestUser();
        $other = $this->createTestUser();
        $room = $this->createTestChatRoom($user, $other);
        $mod = $this->createTestUser();

        // 6 messages rejected by a moderator
        for ($i = 0; $i < 6; $i++) {
            $this->createTestChatMessage($room, $user, [
                'date'                => now()->subDays(5),
                'reviewrequired'      => 0,
                'processingsuccessful' => 0,
                'reviewrejected'      => 1,
                'reviewedby'          => $mod->id,
            ]);
        }

        // 1 pending message
        $pending = $this->createTestChatMessage($room, $user, [
            'date'                => now()->subDays(1),
            'reviewrequired'      => 1,
            'processingrequired'  => 1,
            'processingsuccessful' => 0,
            'reviewrejected'      => 0,
        ]);

        $count = $this->service->autoMarkSpam();

        $this->assertEquals(1, $count);

        $refreshed = $pending->fresh();
        $this->assertEquals(1, $refreshed->reviewrejected);
        $this->assertEquals(0, $refreshed->reviewrequired);
    }

    public function test_auto_mark_spam_skips_users_with_few_rejections(): void
    {
        $user = $this->createTestUser();
        $other = $this->createTestUser();
        $room = $this->createTestChatRoom($user, $other);

        // Only 3 rejected messages — below threshold of 5
        for ($i = 0; $i < 3; $i++) {
            $this->createTestChatMessage($room, $user, [
                'reviewrequired'      => 0,
                'processingsuccessful' => 0,
                'reviewrejected'      => 1,
            ]);
        }

        $count = $this->service->autoMarkSpam();

        $this->assertEquals(0, $count);
    }

    public function test_auto_mark_spam_skips_users_with_previously_approved_message(): void
    {
        $user = $this->createTestUser();
        $other = $this->createTestUser();
        $room = $this->createTestChatRoom($user, $other);

        // 6 rejected messages
        for ($i = 0; $i < 6; $i++) {
            $this->createTestChatMessage($room, $user, [
                'reviewrequired'      => 0,
                'processingsuccessful' => 0,
                'reviewrejected'      => 1,
            ]);
        }

        // 1 previously approved message (review cleared, reviewedby is set, reviewrejected=0)
        $reviewer = $this->createTestUser();
        $this->createTestChatMessage($room, $user, [
            'reviewrequired'      => 0,
            'processingsuccessful' => 1,
            'reviewrejected'      => 0,
            'reviewedby'          => $reviewer->id,
        ]);

        // 1 message held for review, which must be left alone.
        $pending = $this->createTestChatMessage($room, $user, [
            'reviewrequired'      => 1,
            'processingrequired'  => 1,
            'processingsuccessful' => 0,
            'reviewrejected'      => 0,
        ]);

        $count = $this->service->autoMarkSpam();

        $this->assertEquals(0, $count);
        $this->assertEquals(1, $pending->fresh()->reviewrequired);
    }

    public function test_auto_mark_spam_skips_users_whose_messages_a_moderator_approved(): void
    {
        $user = $this->createTestUser();
        $other = $this->createTestUser();
        $room = $this->createTestChatRoom($user, $other);
        $mod = $this->createTestUser();

        // Approving a message in review clears reviewrequired and records the reviewer.
        for ($i = 0; $i < 3; $i++) {
            $this->createTestChatMessage($room, $user, [
                'date'                => now()->subDays(40),
                'reviewrequired'      => 0,
                'processingsuccessful' => 1,
                'reviewrejected'      => 0,
                'reviewedby'          => $mod->id,
            ]);
        }

        // 6 rejected messages in the lookback window.
        for ($i = 0; $i < 6; $i++) {
            $this->createTestChatMessage($room, $user, [
                'date'                => now()->subDays(5),
                'reviewrequired'      => 0,
                'processingsuccessful' => 0,
                'reviewrejected'      => 1,
                'reviewedby'          => $mod->id,
            ]);
        }

        // 1 message held for review.
        $pending = $this->createTestChatMessage($room, $user, [
            'date'                => now()->subDays(1),
            'reviewrequired'      => 1,
            'processingrequired'  => 1,
            'processingsuccessful' => 0,
            'reviewrejected'      => 0,
        ]);

        $count = $this->service->autoMarkSpam();

        $this->assertEquals(0, $count);

        $refreshed = $pending->fresh();
        $this->assertEquals(1, $refreshed->reviewrequired);
        $this->assertEquals(0, $refreshed->reviewrejected);
    }

    public function test_auto_mark_spam_ignores_rejections_nobody_reviewed(): void
    {
        $user = $this->createTestUser();
        $other = $this->createTestUser();
        $room = $this->createTestChatRoom($user, $other);

        // Block keyword drops and earlier automatic rejections have no reviewer.
        for ($i = 0; $i < 6; $i++) {
            $this->createTestChatMessage($room, $user, [
                'date'                => now()->subDays(5),
                'reviewrequired'      => 0,
                'processingsuccessful' => 0,
                'reviewrejected'      => 1,
                'reviewedby'          => null,
            ]);
        }

        $pending = $this->createTestChatMessage($room, $user, [
            'date'                => now()->subDays(1),
            'reviewrequired'      => 1,
            'processingrequired'  => 1,
            'processingsuccessful' => 0,
            'reviewrejected'      => 0,
        ]);

        $this->assertEquals(0, $this->service->autoMarkSpam());
        $this->assertEquals(1, $pending->fresh()->reviewrequired);
        $this->assertEquals(0, $pending->fresh()->reviewrejected);
    }

    public function test_auto_mark_spam_ignores_rejections_by_the_system_reviewer(): void
    {
        $user = $this->createTestUser();
        $other = $this->createTestUser();
        $room = $this->createTestChatRoom($user, $other);
        $system = $this->createTestUser();

        $email = 'modtools@modtools.org';
        $existing = DB::table('users_emails')->where('email', $email)->value('userid');
        if ($existing) {
            $systemId = (int) $existing;
        } else {
            $systemId = $system->id;
            DB::table('users_emails')->insert([
                'userid'    => $systemId,
                'email'     => $email,
                'canon'     => 'modtools@modtools.org',
                'preferred' => 0,
            ]);
        }

        // Stale reviews are rejected automatically in the system moderator's name.
        for ($i = 0; $i < 6; $i++) {
            $this->createTestChatMessage($room, $user, [
                'date'                => now()->subDays(5),
                'reviewrequired'      => 0,
                'processingsuccessful' => 0,
                'reviewrejected'      => 1,
                'reviewedby'          => $systemId,
            ]);
        }

        $pending = $this->createTestChatMessage($room, $user, [
            'date'                => now()->subDays(1),
            'reviewrequired'      => 1,
            'processingrequired'  => 1,
            'processingsuccessful' => 0,
            'reviewrejected'      => 0,
        ]);

        $this->assertEquals(0, $this->service->autoMarkSpam());
        $this->assertEquals(1, $pending->fresh()->reviewrequired);
    }
}
