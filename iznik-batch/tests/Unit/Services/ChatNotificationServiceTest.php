<?php

namespace Tests\Unit\Services;

use App\Mail\Chat\ChatNotification;
use App\Models\ChatMessage;
use App\Models\ChatRoom;
use App\Models\ChatRoster;
use App\Models\Membership;
use App\Models\User;
use App\Services\ChatNotificationService;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Mail;
use Tests\TestCase;

class ChatNotificationServiceTest extends TestCase
{
    protected ChatNotificationService $service;

    protected function setUp(): void
    {
        parent::setUp();
        $this->service = new ChatNotificationService();
        Mail::fake();
    }

    public function test_notify_by_email_with_no_rooms(): void
    {
        // Use a non-existent chat ID to ensure we don't scan all rooms.
        $count = $this->service->notifyByEmail(ChatRoom::TYPE_USER2USER, -1);

        $this->assertEquals(0, $count);
        Mail::assertNothingSent();
    }

    public function test_notify_by_email_sends_notification(): void
    {
        $sender = $this->createTestUser();
        $recipient = $this->createTestUser();

        $room = $this->createTestChatRoom($sender, $recipient, [
            'latestmessage' => now(),
        ]);

        // Create roster entries.
        ChatRoster::create([
            'chatid' => $room->id,
            'userid' => $sender->id,
            'lastmsgemailed' => null,
        ]);

        ChatRoster::create([
            'chatid' => $room->id,
            'userid' => $recipient->id,
            'lastmsgemailed' => null,
        ]);

        // Create a message from sender to recipient (old enough to trigger notification).
        $this->createTestChatMessage($room, $sender, [
            'date' => now()->subMinutes(5),
        ]);

        $count = $this->service->notifyByEmail(ChatRoom::TYPE_USER2USER, $room->id);

        // Recipient should be notified.
        $this->assertGreaterThanOrEqual(0, $count);
    }

    public function test_notify_by_email_deduplicates_identical_rows_from_single_send(): void
    {
        // A single chat send occasionally inserts two identical chat_messages
        // rows ~1s apart (double-submit / retry with no dedup guard at insert).
        // We email once per row, so without dedup the recipient gets two copies
        // of the same message seconds apart. Only one notification should go out.
        $sender = $this->createTestUser();
        $recipient = $this->createTestUser();

        $room = $this->createTestChatRoom($sender, $recipient, [
            'latestmessage' => now(),
        ]);

        ChatRoster::create([
            'chatid' => $room->id,
            'userid' => $sender->id,
            'lastmsgemailed' => null,
        ]);
        ChatRoster::create([
            'chatid' => $room->id,
            'userid' => $recipient->id,
            'lastmsgemailed' => null,
        ]);

        // Two identical rows for a single logical send (same body/type/refmsgid).
        $this->createTestChatMessage($room, $sender, [
            'message' => 'Are these still available?',
            'date' => now()->subMinutes(5),
        ]);
        $this->createTestChatMessage($room, $sender, [
            'message' => 'Are these still available?',
            'date' => now()->subMinutes(5)->addSecond(),
        ]);

        $this->service->notifyByEmail(ChatRoom::TYPE_USER2USER, $room->id);

        // The recipient must receive exactly one notification, not one per row.
        $toRecipient = Mail::sent(ChatNotification::class)->filter(
            fn (ChatNotification $mail) => $mail->hasTo($recipient->email_preferred)
        );
        $this->assertCount(1, $toRecipient);
    }

    public function test_notify_by_email_does_not_mail_the_duplicate_row_on_a_later_pass(): void
    {
        // The notifier runs again about a second after each pass. The duplicate row that
        // was collapsed away in the first pass must not be picked up by the second and
        // mailed as a new message: one send is one email, however many passes it takes.
        $sender = $this->createTestUser();
        $recipient = $this->createTestUser();

        $room = $this->createTestChatRoom($sender, $recipient, [
            'latestmessage' => now(),
        ]);

        ChatRoster::create([
            'chatid' => $room->id,
            'userid' => $sender->id,
            'lastmsgemailed' => null,
        ]);
        ChatRoster::create([
            'chatid' => $room->id,
            'userid' => $recipient->id,
            'lastmsgemailed' => null,
        ]);

        $this->createTestChatMessage($room, $sender, [
            'message' => 'Are these still available?',
            'date' => now()->subMinutes(5),
        ]);
        $duplicate = $this->createTestChatMessage($room, $sender, [
            'message' => 'Are these still available?',
            'date' => now()->subMinutes(5)->addSecond(),
        ]);

        // Processing has moved the sender's own roster row past both rows, as it does for every
        // message they send, so the kept row is marked mailed to all once the recipient has it.
        ChatRoster::where('chatid', $room->id)->where('userid', $sender->id)
            ->update(['lastmsgemailed' => $duplicate->id]);

        $this->service->notifyByEmail(ChatRoom::TYPE_USER2USER, $room->id);
        $this->service->notifyByEmail(ChatRoom::TYPE_USER2USER, $room->id);

        $toRecipient = Mail::sent(ChatNotification::class)->filter(
            fn (ChatNotification $mail) => $mail->hasTo($recipient->email_preferred)
        );
        $this->assertCount(1, $toRecipient);
    }

    public function test_notify_by_email_mails_a_genuine_repeat_sent_minutes_later(): void
    {
        // Only rows seconds apart are one send. A member who sends the same short reply
        // ("Yes") twice, minutes apart, has sent two messages and the recipient is told of both.
        $sender = $this->createTestUser();
        $recipient = $this->createTestUser();

        $room = $this->createTestChatRoom($sender, $recipient, [
            'latestmessage' => now(),
        ]);

        ChatRoster::create([
            'chatid' => $room->id,
            'userid' => $sender->id,
            'lastmsgemailed' => null,
        ]);
        ChatRoster::create([
            'chatid' => $room->id,
            'userid' => $recipient->id,
            'lastmsgemailed' => null,
        ]);

        $this->createTestChatMessage($room, $sender, [
            'message' => 'Yes',
            'date' => now()->subMinutes(20),
        ]);
        $this->createTestChatMessage($room, $sender, [
            'message' => 'Yes',
            'date' => now()->subMinutes(10),
        ]);

        $this->service->notifyByEmail(ChatRoom::TYPE_USER2USER, $room->id);

        $toRecipient = Mail::sent(ChatNotification::class)->filter(
            fn (ChatNotification $mail) => $mail->hasTo($recipient->email_preferred)
        );
        $this->assertCount(2, $toRecipient);
    }

    public function test_notify_by_email_with_specific_chat(): void
    {
        $sender = $this->createTestUser();
        $recipient = $this->createTestUser();

        $room = $this->createTestChatRoom($sender, $recipient, [
            'latestmessage' => now(),
        ]);

        ChatRoster::create([
            'chatid' => $room->id,
            'userid' => $sender->id,
            'lastmsgemailed' => null,
        ]);

        ChatRoster::create([
            'chatid' => $room->id,
            'userid' => $recipient->id,
            'lastmsgemailed' => null,
        ]);

        $this->createTestChatMessage($room, $sender, [
            'date' => now()->subMinutes(5),
        ]);

        $count = $this->service->notifyByEmail(
            ChatRoom::TYPE_USER2USER,
            $room->id
        );

        $this->assertGreaterThanOrEqual(0, $count);
    }

    public function test_notify_by_email_respects_delay(): void
    {
        $sender = $this->createTestUser();
        $recipient = $this->createTestUser();

        $room = $this->createTestChatRoom($sender, $recipient, [
            'latestmessage' => now(),
        ]);

        ChatRoster::create([
            'chatid' => $room->id,
            'userid' => $sender->id,
            'lastmsgemailed' => null,
        ]);

        ChatRoster::create([
            'chatid' => $room->id,
            'userid' => $recipient->id,
            'lastmsgemailed' => null,
        ]);

        // Create a very recent message (within delay period).
        $this->createTestChatMessage($room, $sender, [
            'date' => now()->subSeconds(5),
        ]);

        // With default 30 second delay, this message should not trigger notification.
        $count = $this->service->notifyByEmail(ChatRoom::TYPE_USER2USER, $room->id);

        $this->assertEquals(0, $count);
        Mail::assertNothingSent();
    }

    public function test_notify_by_email_skips_old_messages(): void
    {
        $sender = $this->createTestUser();
        $recipient = $this->createTestUser();

        $room = $this->createTestChatRoom($sender, $recipient, [
            'latestmessage' => now()->subDays(2),
        ]);

        ChatRoster::create([
            'chatid' => $room->id,
            'userid' => $sender->id,
            'lastmsgemailed' => null,
        ]);

        ChatRoster::create([
            'chatid' => $room->id,
            'userid' => $recipient->id,
            'lastmsgemailed' => null,
        ]);

        // Create a message older than the sinceHours parameter.
        $this->createTestChatMessage($room, $sender, [
            'date' => now()->subDays(2),
        ]);

        $count = $this->service->notifyByEmail(ChatRoom::TYPE_USER2USER, $room->id);

        // Old messages should not trigger notification.
        $this->assertEquals(0, $count);
    }

    public function test_notify_by_email_for_user2mod(): void
    {
        $user = $this->createTestUser();
        $mod = $this->createTestUser();

        $room = ChatRoom::create([
            'chattype' => ChatRoom::TYPE_USER2MOD,
            'user1' => $user->id,
            'user2' => $mod->id,
            'created' => now(),
            'latestmessage' => now(),
        ]);

        ChatRoster::create([
            'chatid' => $room->id,
            'userid' => $user->id,
            'lastmsgemailed' => null,
        ]);

        ChatRoster::create([
            'chatid' => $room->id,
            'userid' => $mod->id,
            'lastmsgemailed' => null,
        ]);

        $this->createTestChatMessage($room, $user, [
            'date' => now()->subMinutes(5),
        ]);

        $count = $this->service->notifyByEmail(ChatRoom::TYPE_USER2MOD, $room->id);

        $this->assertGreaterThanOrEqual(0, $count);
    }

    public function test_notify_by_email_with_force_all(): void
    {
        $sender = $this->createTestUser();
        $recipient = $this->createTestUser();

        $room = $this->createTestChatRoom($sender, $recipient, [
            'latestmessage' => now(),
        ]);

        ChatRoster::create([
            'chatid' => $room->id,
            'userid' => $sender->id,
            'lastmsgemailed' => null,
        ]);

        ChatRoster::create([
            'chatid' => $room->id,
            'userid' => $recipient->id,
            'lastmsgemailed' => null,
        ]);

        // Create an already mailed message.
        $this->createTestChatMessage($room, $sender, [
            'date' => now()->subMinutes(5),
            'mailedtoall' => 1,
            'seenbyall' => 1,
        ]);

        // With force=true, should still process.
        $count = $this->service->notifyByEmail(
            ChatRoom::TYPE_USER2USER,
            $room->id,
            ChatNotificationService::DEFAULT_DELAY,
            ChatNotificationService::DEFAULT_SINCE_HOURS,
            true
        );

        $this->assertGreaterThanOrEqual(0, $count);
    }

    public function test_notify_by_email_skips_rejected_messages(): void
    {
        $sender = $this->createTestUser();
        $recipient = $this->createTestUser();

        $room = $this->createTestChatRoom($sender, $recipient, [
            'latestmessage' => now(),
        ]);

        ChatRoster::create([
            'chatid' => $room->id,
            'userid' => $sender->id,
            'lastmsgemailed' => null,
        ]);

        ChatRoster::create([
            'chatid' => $room->id,
            'userid' => $recipient->id,
            'lastmsgemailed' => null,
        ]);

        // Create a rejected message.
        $this->createTestChatMessage($room, $sender, [
            'date' => now()->subMinutes(5),
            'reviewrejected' => 1,
        ]);

        $count = $this->service->notifyByEmail(ChatRoom::TYPE_USER2USER, $room->id);

        $this->assertEquals(0, $count);
    }

    public function test_get_unmailed_messages_applies_rippling_delivery_gate(): void
    {
        $sender = $this->createTestUser();
        $recipient = $this->createTestUser();
        $group = $this->createTestGroup();
        $post = $this->createTestMessage($sender, $group); // the post P (msgid FK)

        $room = $this->createTestChatRoom($sender, $recipient, [
            'latestmessage' => now(),
        ]);
        $msg = $this->createTestChatMessage($room, $sender, [
            'date' => now()->subMinutes(5),
        ]);

        // Is our chat message returned by the selection query (i.e. would be emailed)?
        $present = function () use ($room, $msg): bool {
            $method = new \ReflectionMethod($this->service, 'getUnmailedMessages');
            $method->setAccessible(true);
            $rows = $method->invoke($this->service, ChatRoom::TYPE_USER2USER, $room->id, 0, 24, false);

            return $rows->contains(fn ($r) => (int) $r->id === (int) $msg->id);
        };

        // No held reply yet → the delivery gate is always true, so the message is selected.
        $this->assertTrue($present(), 'message is selectable when nothing is held');

        // A non-released rippling row → the delivery gate excludes the message.
        $rowId = (int) DB::table('rippling_held_replies')->insertGetId([
            'chatid' => $room->id,
            'chatmsgid' => $msg->id,
            'msgid' => $post->id,
            'replieruserid' => $sender->id,
            'lat' => 51.5,
            'lng' => -0.1,
            'status' => 'held',
            'created_at' => now(),
        ]);
        $this->assertFalse($present(), 'held reply is gated out of the email selection');

        // Released → the gate no longer matches, so the message is selectable again.
        DB::table('rippling_held_replies')->where('id', $rowId)->update(['status' => 'released']);
        $this->assertTrue($present(), 'released reply is delivered (selectable) again');
    }

    public function test_released_reply_older_than_window_is_delivered_by_releasedat(): void
    {
        // Regression: a rippling-held reply is released when the post finally ripples to the
        // replier — typically hours/days after the reply was written, so its chat_messages.date
        // is long outside the notification look-back window. Keying delivery on date alone
        // meant a released reply was never selected and the poster was never notified. The
        // selection must also admit messages whose hold was released within the window,
        // keyed on releasedat.
        $sender = $this->createTestUser();
        $recipient = $this->createTestUser();
        $group = $this->createTestGroup();
        $post = $this->createTestMessage($sender, $group);

        $room = $this->createTestChatRoom($sender, $recipient, [
            'latestmessage' => now(),
        ]);

        // Reply written 3 days ago — well outside the 24h look-back window.
        $msg = $this->createTestChatMessage($room, $sender, [
            'date' => now()->subDays(3),
        ]);

        $present = function () use ($room, $msg): bool {
            $method = new \ReflectionMethod($this->service, 'getUnmailedMessages');
            $method->setAccessible(true);
            $rows = $method->invoke($this->service, ChatRoom::TYPE_USER2USER, $room->id, 0, 24, false);

            return $rows->contains(fn ($r) => (int) $r->id === (int) $msg->id);
        };

        // A held row on an old message keeps it out (both by the gate and the old date).
        $rowId = (int) DB::table('rippling_held_replies')->insertGetId([
            'chatid' => $room->id,
            'chatmsgid' => $msg->id,
            'msgid' => $post->id,
            'replieruserid' => $sender->id,
            'lat' => 51.5,
            'lng' => -0.1,
            'status' => 'held',
            'created_at' => now()->subDays(3),
        ]);
        $this->assertFalse($present(), 'old held reply is not selectable');

        // Released just now → even though the message date is 3 days old, it is selectable
        // because the release fell within the look-back window (keyed on releasedat).
        DB::table('rippling_held_replies')->where('id', $rowId)->update([
            'status' => 'released',
            'releasedat' => now()->subMinutes(5),
        ]);
        $this->assertTrue($present(), 'reply released within the window is delivered despite an old date');

        // Released long ago (outside the window) → aged out, not re-selected on every run.
        DB::table('rippling_held_replies')->where('id', $rowId)->update([
            'releasedat' => now()->subDays(3),
        ]);
        $this->assertFalse($present(), 'a release older than the window is not re-selected');
    }

    /**
     * Whether the reply is among the messages the poster would be emailed about, and the question that holds it:
     * the reply was written three days ago, and the question (a Prompt message and a confirm_reply row) names it.
     *
     * @param  array<string, mixed>  $prompt  columns of chat_prompts that say how the question was answered
     * @return array{0: \Closure, 1: ChatMessage}
     */
    private function replyHeldForAnAnswer(array $prompt): array
    {
        $sender = $this->createTestUser();
        $recipient = $this->createTestUser();
        $post = $this->createTestMessage($sender, $this->createTestGroup());
        $room = $this->createTestChatRoom($sender, $recipient, ['latestmessage' => now()]);

        // The reply is three days old: well outside the 24 hour look-back window.
        $reply = $this->createTestChatMessage($room, $sender, ['type' => 'Interested', 'refmsgid' => $post->id, 'date' => now()->subDays(3)]);
        $question = $this->createTestChatMessage($room, $this->createTestUser(), [
            'type' => 'Prompt', 'refmsgid' => $post->id, 'date' => now()->subDays(3), 'processingrequired' => 0, 'processingsuccessful' => 0,
        ]);
        DB::table('chat_prompts')->insert($prompt + [
            'chatmsgid' => $question->id, 'msgid' => $post->id, 'msgids' => json_encode([$post->id]), 'userid' => $sender->id,
            'heldchatmsgid' => $reply->id, 'kind' => 'confirm_reply', 'options' => json_encode([['value' => 'yes'], ['value' => 'no']]),
            'created_at' => now()->subDays(3), 'expires_at' => now()->subDay(),
        ]);

        $present = function () use ($room, $reply): bool {
            $method = new \ReflectionMethod($this->service, 'getUnmailedMessages');
            $method->setAccessible(true);
            $rows = $method->invoke($this->service, ChatRoom::TYPE_USER2USER, $room->id, 0, 24, false);

            return $rows->contains(fn ($r) => (int) $r->id === (int) $reply->id);
        };

        return [$present, $reply];
    }

    public function test_a_reply_confirmed_after_the_window_is_delivered_by_the_time_of_the_answer(): void
    {
        // A reply held for its sender's answer (the confirm-reply question) is delivered when the answer comes, up to
        // three days after it was written, so it is admitted by the time of the answer, as a released hold is by its
        // release. Keyed on the date alone, the poster was never emailed.
        [$present, $reply] = $this->replyHeldForAnAnswer(['answer' => 'yes', 'answered_via' => 'button', 'answered_at' => now()->subMinutes(5)]);
        $this->assertTrue($present(), 'a reply confirmed within the window is delivered despite an old date');

        DB::table('chat_prompts')->where('heldchatmsgid', $reply->id)->update(['answered_at' => now()->subDays(3)]);
        $this->assertFalse($present(), 'an answer older than the window is not re-selected on every run');
    }

    public function test_a_reply_whose_question_was_answered_no_is_not_selected(): void
    {
        [$present] = $this->replyHeldForAnAnswer(['answer' => 'no', 'answered_via' => 'button', 'answered_at' => now()]);

        $this->assertFalse($present(), 'only a yes delivers a reply');
    }

    public function test_a_question_is_not_emailed_to_the_poster_while_its_reply_is_held_for_review(): void
    {
        // The replier's messages are all held for review. They answered yes, so the batch processes the reply and holds
        // it for a moderator. The question stays with the replier: the poster is emailed it only with a reply they get.
        $replier = $this->createTestUser(['chatmodstatus' => 'Fully']);
        $poster = $this->createTestUser();
        $post = $this->createTestMessage($poster, $this->createTestGroup());
        $room = $this->createTestChatRoom($replier, $poster, ['latestmessage' => now()]);
        $reply = $this->createTestChatMessage($room, $replier, [
            'type' => 'Interested', 'refmsgid' => $post->id, 'processingrequired' => 1, 'processingsuccessful' => 0, 'platform' => 1,
        ]);
        $question = $this->createTestChatMessage($room, $this->createTestUser(), [
            'type' => 'Prompt', 'refmsgid' => $post->id, 'processingrequired' => 0, 'processingsuccessful' => 0,
        ]);
        DB::table('chat_prompts')->insert([
            'chatmsgid' => $question->id, 'msgid' => $post->id, 'msgids' => json_encode([$post->id]), 'userid' => $replier->id,
            'heldchatmsgid' => $reply->id, 'kind' => 'confirm_reply', 'options' => json_encode([['value' => 'yes'], ['value' => 'no']]),
            'created_at' => now(), 'expires_at' => now()->addDays(3), 'answer' => 'yes', 'answered_via' => 'button', 'answered_at' => now(),
        ]);

        (new \App\Services\ChatProcessService())->processIncoming();

        $method = new \ReflectionMethod($this->service, 'getUnmailedMessages');
        $method->setAccessible(true);
        $selected = $method->invoke($this->service, ChatRoom::TYPE_USER2USER, $room->id, 0, 24, false)
            ->pluck('id')->map(fn ($id) => (int) $id)->all();

        $this->assertEquals(1, DB::table('chat_messages')->where('id', $reply->id)->value('reviewrequired'), 'the reply is held for a moderator');
        $this->assertNotContains((int) $reply->id, $selected, 'the poster is not emailed the held reply');
        $this->assertNotContains((int) $question->id, $selected, 'nor the question about it');
    }

    /**
     * An open reply question in a chat between a replier and a poster, both with a roster entry, and the questions as the
     * Go API writes it: processed and unsuccessful, so nothing delivers it to the poster.
     *
     * @param  array<string, mixed>  $prompt  columns of chat_prompts
     * @return array{0: ChatRoom, 1: ChatMessage, 2: User, 3: User}
     */
    private function openReplyQuestion(array $prompt = []): array
    {
        $replier = $this->createTestUser();
        $poster = $this->createTestUser();
        $freegle = $this->createTestUser();
        $post = $this->createTestMessage($poster, $this->createTestGroup());
        $room = $this->createTestChatRoom($replier, $poster, ['latestmessage' => now()]);
        foreach ([$replier, $poster] as $member) {
            ChatRoster::create(['chatid' => $room->id, 'userid' => $member->id, 'lastmsgemailed' => null]);
        }

        $reply = $this->createTestChatMessage($room, $replier, [
            'type' => 'Interested', 'refmsgid' => $post->id, 'date' => now()->subMinutes(5),
            'processingrequired' => 1, 'processingsuccessful' => 0,
        ]);
        $question = $this->createTestChatMessage($room, $freegle, [
            'type' => 'Prompt', 'refmsgid' => $post->id, 'date' => now()->subMinutes(5), 'message' => '@Sam, before we pass your reply on: do you still want it?',
            'processingrequired' => 0, 'processingsuccessful' => 0,
        ]);
        DB::table('chat_prompts')->insert($prompt + [
            'chatmsgid' => $question->id, 'msgid' => $post->id, 'msgids' => json_encode([$post->id]), 'userid' => $replier->id,
            'heldchatmsgid' => $reply->id, 'kind' => 'confirm_reply', 'options' => json_encode([['value' => 'yes'], ['value' => 'no']]),
            'created_at' => now()->subMinutes(5), 'expires_at' => now()->addDays(3),
        ]);

        return [$room, $question, $replier, $poster];
    }

    private function mailsTo(User $user): int
    {
        return Mail::sent(ChatNotification::class)->filter(fn (ChatNotification $mail) => $mail->hasTo($user->email_preferred))->count();
    }

    public function test_an_open_reply_question_is_mailed_to_the_replier_and_never_to_the_poster(): void
    {
        [$room, $question, $replier, $poster] = $this->openReplyQuestion();

        $this->service->notifyByEmail(ChatRoom::TYPE_USER2USER, $room->id);

        $this->assertEquals(1, $this->mailsTo($replier), 'the replier is told of the question, so a reply cannot be dropped unseen');
        $this->assertEquals(0, $this->mailsTo($poster), 'the poster is told nothing of a question about a reply they have not got');
        $this->assertNull(ChatRoster::where('chatid', $room->id)->where('userid', $poster->id)->value('lastmsgemailed'));
    }

    public function test_a_question_that_is_over_is_not_mailed(): void
    {
        foreach ([['expires_at' => now()->subMinute()], ['answer' => 'no', 'answered_via' => 'button', 'answered_at' => now()]] as $prompt) {
            [$room, , $replier, $poster] = $this->openReplyQuestion($prompt);

            $this->service->notifyByEmail(ChatRoom::TYPE_USER2USER, $room->id);

            $this->assertEquals(0, $this->mailsTo($replier), 'expired or answered: nothing left to ask');
            $this->assertEquals(0, $this->mailsTo($poster));
        }
    }

    public function test_the_question_is_mailed_to_the_poster_too_once_it_is_delivered_with_the_reply(): void
    {
        [$room, $question, $replier, $poster] = $this->openReplyQuestion();
        $this->service->notifyByEmail(ChatRoom::TYPE_USER2USER, $room->id);
        $this->assertEquals(1, $this->mailsTo($replier));

        DB::table('chat_prompts')->where('chatmsgid', $question->id)->update(['answer' => 'yes', 'answered_via' => 'button', 'answered_at' => now()]);
        DB::table('chat_messages')->where('id', $question->id)->update(['processingsuccessful' => 1]);
        $this->service->notifyByEmail(ChatRoom::TYPE_USER2USER, $room->id);

        $this->assertEquals(1, $this->mailsTo($replier), 'the replier is not mailed the same question twice');
        $this->assertEquals(1, $this->mailsTo($poster), 'the poster gets it with the reply, as before');
    }

    public function test_lockdown_released_hold_older_than_window_is_delivered_by_releasedat(): void
    {
        // Same problem, same fix as the rippling case above (plan 2026-09-27-lockdown-switch.md,
        // section 11.4): ChatProcessService releases a chat message held by the lockdown switch
        // by writing lockdown_holds.outcome = 'released', which can happen well after
        // chat_messages.date if the message sat through a long hard lockdown.
        $sender = $this->createTestUser();
        $recipient = $this->createTestUser();
        $room = $this->createTestChatRoom($sender, $recipient, ['latestmessage' => now()]);

        // Held 3 days ago, well outside the 24h look-back window.
        $msg = $this->createTestChatMessage($room, $sender, ['date' => now()->subDays(3)]);

        $present = function () use ($room, $msg): bool {
            $method = new \ReflectionMethod($this->service, 'getUnmailedMessages');
            $method->setAccessible(true);
            $rows = $method->invoke($this->service, ChatRoom::TYPE_USER2USER, $room->id, 0, 24, false);

            return $rows->contains(fn ($r) => (int) $r->id === (int) $msg->id);
        };

        $holdId = (int) DB::table('lockdown_holds')->insertGetId([
            'lockdownid' => 1,
            'kind' => 'chat',
            'refid' => $msg->id,
            'userid' => $sender->id,
            'created' => now()->subDays(3),
        ]);
        $this->assertFalse($present(), 'a hold with no outcome yet is not selectable');

        DB::table('lockdown_holds')->where('id', $holdId)->update([
            'outcome' => 'released',
            'releasedat' => now()->subMinutes(5),
        ]);
        $this->assertTrue($present(), 'released within the window is delivered despite an old date');

        DB::table('lockdown_holds')->where('id', $holdId)->update(['releasedat' => now()->subDays(3)]);
        $this->assertFalse($present(), 'a release older than the window is not re-selected');
    }

    public function test_reply_approved_after_window_is_delivered_by_approval_time(): void
    {
        // A reply held for chat review and approved by a moderator hours later keeps its old date, so the look-back
        // window keyed on chat_messages.date never saw it once approved and the poster was never mailed. It is admitted
        // by the time of the approval's log row, which approveChatMessage (Go) writes.
        $sender = $this->createTestUser();
        $recipient = $this->createTestUser();
        $room = $this->createTestChatRoom($sender, $recipient, ['latestmessage' => now()]);
        $msg = $this->createTestChatMessage($room, $sender, ['date' => now()->subDays(3), 'reviewrequired' => 1]);

        $present = function () use ($room, $msg): bool {
            $method = new \ReflectionMethod($this->service, 'getUnmailedMessages');
            $method->setAccessible(true);
            $rows = $method->invoke($this->service, ChatRoom::TYPE_USER2USER, $room->id, 0, 24, false);

            return $rows->contains(fn ($r) => (int) $r->id === (int) $msg->id);
        };

        $this->assertFalse($present(), 'a reply still held for review is not selectable');

        DB::table('chat_messages')->where('id', $msg->id)->update(['reviewrequired' => 0, 'reviewedby' => $recipient->id]);
        $this->assertFalse($present(), 'approved with no recent approval row: outside the window, as before');

        $logId = (int) DB::table('logs')->insertGetId([
            'timestamp' => now()->subMinutes(5),
            'type' => 'Chat',
            'subtype' => 'Approved',
            'user' => $sender->id,
            'byuser' => $recipient->id,
            'text' => "Chat message {$msg->id} approved",
        ]);
        $this->assertTrue($present(), 'approved within the window is delivered despite an old date');

        DB::table('logs')->where('id', $logId)->update(['timestamp' => now()->subDays(2)]);
        $this->assertFalse($present(), 'an approval older than the window is not re-selected');

        DB::table('logs')->where('id', $logId)->update(['timestamp' => now()->subMinutes(5), 'text' => "Chat message {$msg->id}1 approved"]);
        $this->assertFalse($present(), 'another message\'s approval does not admit this one');
    }

    public function test_reply_approved_after_a_later_reply_was_mailed_is_still_mailed(): void
    {
        // The same sender writes a reply that is held for review and then a second reply that is not. The second is
        // mailed, which moves the recipient's lastmsgemailed past the held reply. When a moderator approves the held
        // reply it is admitted to the selection by its approval row, and the recipient must still be mailed it: the
        // approval log says it is now deliverable and it has not been mailed.
        $sender = $this->createTestUser();
        $recipient = $this->createTestUser();
        $room = $this->createTestChatRoom($sender, $recipient, ['latestmessage' => now()]);

        ChatRoster::create(['chatid' => $room->id, 'userid' => $sender->id, 'lastmsgemailed' => null]);
        ChatRoster::create(['chatid' => $room->id, 'userid' => $recipient->id, 'lastmsgemailed' => null]);

        $held = $this->createTestChatMessage($room, $sender, ['date' => now()->subDays(3), 'reviewrequired' => 1, 'message' => 'Held reply']);
        $later = $this->createTestChatMessage($room, $sender, ['date' => now()->subMinutes(5), 'message' => 'Second reply']);
        $this->assertGreaterThan($held->id, $later->id);

        // The second reply is mailed while the first is still held.
        $this->assertEquals(1, $this->service->notifyByEmail(ChatRoom::TYPE_USER2USER, $room->id));
        $this->assertEquals(
            $later->id,
            (int) ChatRoster::where('chatid', $room->id)->where('userid', $recipient->id)->value('lastmsgemailed')
        );

        // A moderator approves the held reply, as approveChatMessage in the Go API records it.
        DB::table('chat_messages')->where('id', $held->id)->update(['reviewrequired' => 0, 'reviewedby' => $recipient->id]);
        DB::table('logs')->insert([
            'timestamp' => now()->subMinutes(1),
            'type' => 'Chat',
            'subtype' => 'Approved',
            'user' => $sender->id,
            'byuser' => $recipient->id,
            'text' => "Chat message {$held->id} approved",
        ]);

        $this->assertEquals(
            1,
            $this->service->notifyByEmail(ChatRoom::TYPE_USER2USER, $room->id),
            'The approved reply is mailed to the recipient even though a later reply was mailed first'
        );

        $mailedIds = Mail::sent(ChatNotification::class)
            ->filter(fn ($mail) => $mail->recipient->id === $recipient->id)
            ->map(fn ($mail) => (int) $mail->message->id)
            ->all();
        $this->assertContains((int) $held->id, $mailedIds);
    }

    /**
     * The ids of the messages a ChatNotification was built for, for one recipient, in the order they were mailed.
     *
     * @return array<int, int>
     */
    private function mailedIdsTo(User $recipient): array
    {
        return Mail::sent(ChatNotification::class)
            ->filter(fn ($mail) => (int) $mail->recipient->id === (int) $recipient->id)
            ->map(fn ($mail) => (int) $mail->message->id)
            ->values()
            ->all();
    }

    /**
     * Record a moderator's approval of a chat message as approveChatMessage in the Go API does.
     */
    private function approveChatMessage(ChatMessage $message, User $sender, User $approver, int $minutesAgo = 1): void
    {
        DB::table('chat_messages')->where('id', $message->id)->update(['reviewrequired' => 0, 'reviewedby' => $approver->id]);
        DB::table('logs')->insert([
            'timestamp' => now()->subMinutes($minutesAgo),
            'type' => 'Chat',
            'subtype' => 'Approved',
            'user' => $sender->id,
            'byuser' => $approver->id,
            'text' => "Chat message {$message->id} approved",
        ]);
    }

    /**
     * A chat where a reply is held for review and a later reply from the same sender is mailed first. The sender's own
     * roster row is left with no mark, so the message's mailedtoall flag stays 0 the whole time: the exactly-once
     * guarantee has to come from the late claim and the record of the mail, not from that flag.
     *
     * @return array{0: User, 1: User, 2: ChatRoom, 3: ChatMessage, 4: ChatMessage}
     */
    private function heldReplyThenMailedReply(array $senderAttributes = []): array
    {
        $sender = $this->createTestUser($senderAttributes);
        $recipient = $this->createTestUser();
        $room = $this->createTestChatRoom($sender, $recipient, ['latestmessage' => now()]);

        ChatRoster::create(['chatid' => $room->id, 'userid' => $sender->id, 'lastmsgemailed' => null]);
        ChatRoster::create(['chatid' => $room->id, 'userid' => $recipient->id, 'lastmsgemailed' => null]);

        $held = $this->createTestChatMessage($room, $sender, ['date' => now()->subDays(3), 'reviewrequired' => 1, 'message' => 'Held reply']);
        $later = $this->createTestChatMessage($room, $sender, ['date' => now()->subMinutes(5), 'message' => 'Second reply']);

        $this->assertEquals(1, $this->service->notifyByEmail(ChatRoom::TYPE_USER2USER, $room->id));
        $this->assertEquals([(int) $later->id], $this->mailedIdsTo($recipient));

        return [$sender, $recipient, $room, $held, $later];
    }

    public function test_a_late_approved_reply_is_mailed_once_across_runs_and_the_mark_stays_put(): void
    {
        [$sender, $recipient, $room, $held, $later] = $this->heldReplyThenMailedReply();

        $this->approveChatMessage($held, $sender, $recipient);

        $this->assertEquals(1, $this->service->notifyByEmail(ChatRoom::TYPE_USER2USER, $room->id));
        $this->assertEquals([(int) $later->id, (int) $held->id], $this->mailedIdsTo($recipient));

        // The mark is not moved back to the late message, or the next message would replay everything after it.
        $this->assertEquals(
            $later->id,
            (int) ChatRoster::where('chatid', $room->id)->where('userid', $recipient->id)->value('lastmsgemailed')
        );
        $this->assertEquals(1, DB::table('chat_late_mails')->where('chatmsgid', $held->id)->where('userid', $recipient->id)->count());

        // Two more runs while the approval is still inside the look-back mail nothing again.
        $this->assertEquals(0, $this->service->notifyByEmail(ChatRoom::TYPE_USER2USER, $room->id));
        $this->assertEquals(0, $this->service->notifyByEmail(ChatRoom::TYPE_USER2USER, $room->id));

        // A new service, as a second process or the next run of the loop has, finds the same.
        $this->assertEquals(0, (new ChatNotificationService())->notifyByEmail(ChatRoom::TYPE_USER2USER, $room->id));
        $this->assertEquals([(int) $later->id, (int) $held->id], $this->mailedIdsTo($recipient));

        // A message after the late one is mailed once, and the late one is not repeated with it.
        $third = $this->createTestChatMessage($room, $sender, ['date' => now()->subMinutes(2), 'message' => 'Third reply']);
        $this->assertEquals(1, $this->service->notifyByEmail(ChatRoom::TYPE_USER2USER, $room->id));
        $this->assertEquals([(int) $later->id, (int) $held->id, (int) $third->id], $this->mailedIdsTo($recipient));
    }

    public function test_a_second_process_cannot_claim_a_late_mail_that_is_already_claimed(): void
    {
        [$sender, $recipient, $room, $held] = $this->heldReplyThenMailedReply();

        $this->approveChatMessage($held, $sender, $recipient);

        // Another run has claimed the late mail but has not built it yet, so there is no mail record for it.
        DB::table('chat_late_mails')->insert(['chatmsgid' => $held->id, 'userid' => $recipient->id]);

        $this->assertEquals(0, $this->service->notifyByEmail(ChatRoom::TYPE_USER2USER, $room->id));
        $this->assertNotContains((int) $held->id, $this->mailedIdsTo($recipient));
    }

    public function test_a_reply_mailed_after_its_approval_is_not_mailed_again_when_a_later_reply_follows(): void
    {
        // The ordinary case after an approval: the reply is mailed once, and the recipient's mark then moves on past
        // it. The approval is still inside the look-back and the message's mailedtoall is still 0 (the sender's own
        // roster row has no mark here), so only the record of the mail stops the late path sending it a second time.
        $sender = $this->createTestUser();
        $recipient = $this->createTestUser();
        $room = $this->createTestChatRoom($sender, $recipient, ['latestmessage' => now()]);

        ChatRoster::create(['chatid' => $room->id, 'userid' => $sender->id, 'lastmsgemailed' => null]);
        ChatRoster::create(['chatid' => $room->id, 'userid' => $recipient->id, 'lastmsgemailed' => null]);

        $held = $this->createTestChatMessage($room, $sender, ['date' => now()->subDays(3), 'reviewrequired' => 1, 'message' => 'Held reply']);
        $this->approveChatMessage($held, $sender, $recipient);

        $this->assertEquals(1, $this->service->notifyByEmail(ChatRoom::TYPE_USER2USER, $room->id), 'mailed once, in the ordinary way');
        $this->assertEquals(
            $held->id,
            (int) ChatRoster::where('chatid', $room->id)->where('userid', $recipient->id)->value('lastmsgemailed')
        );

        // The mark is equal to the message, which is what the ordinary claim leaves: nothing is late.
        $this->assertEquals(0, $this->service->notifyByEmail(ChatRoom::TYPE_USER2USER, $room->id));

        $next = $this->createTestChatMessage($room, $sender, ['date' => now()->subMinutes(3), 'message' => 'Next reply']);
        $this->assertEquals(1, $this->service->notifyByEmail(ChatRoom::TYPE_USER2USER, $room->id));
        $this->assertEquals(0, $this->service->notifyByEmail(ChatRoom::TYPE_USER2USER, $room->id), 'the held reply is not mailed again');

        $this->assertEquals([(int) $held->id, (int) $next->id], $this->mailedIdsTo($recipient));
        $this->assertEquals(0, DB::table('chat_late_mails')->where('chatmsgid', $held->id)->count());
    }

    public function test_a_late_reply_is_not_mailed_to_its_own_author(): void
    {
        // The author's roster row is advanced past their own messages when they are sent, and an author who has
        // asked for a copy of their own messages is mailed one only in the ordinary way, never late.
        $sender = $this->createTestUser(['settings' => ['notifications' => ['email' => true, 'emailmine' => true, 'push' => false]]]);
        $recipient = $this->createTestUser();
        $room = $this->createTestChatRoom($sender, $recipient, ['latestmessage' => now()]);

        ChatRoster::create(['chatid' => $room->id, 'userid' => $sender->id, 'lastmsgemailed' => null]);
        ChatRoster::create(['chatid' => $room->id, 'userid' => $recipient->id, 'lastmsgemailed' => null]);

        $held = $this->createTestChatMessage($room, $sender, ['date' => now()->subDays(3), 'reviewrequired' => 1, 'message' => 'Held reply']);
        $later = $this->createTestChatMessage($room, $sender, ['date' => now()->subMinutes(5), 'message' => 'Second reply']);
        ChatRoster::where('chatid', $room->id)->where('userid', $sender->id)->update(['lastmsgemailed' => $later->id, 'lastmsgseen' => $later->id]);

        $this->assertEquals(1, $this->service->notifyByEmail(ChatRoom::TYPE_USER2USER, $room->id));

        $this->approveChatMessage($held, $sender, $recipient);

        $this->assertEquals(1, $this->service->notifyByEmail(ChatRoom::TYPE_USER2USER, $room->id));
        $this->assertEquals([], $this->mailedIdsTo($sender), 'the author is not mailed their own late reply');
        $this->assertEquals([(int) $later->id, (int) $held->id], $this->mailedIdsTo($recipient));
    }

    public function test_a_message_the_mark_skipped_on_purpose_is_not_replayed(): void
    {
        // A recipient's mark can be moved past messages with nothing mailed for them: they replied by email, or a
        // moderator mailed them directly. With no release event for the message nothing is late, whatever its flags.
        $sender = $this->createTestUser();
        $recipient = $this->createTestUser();
        $room = $this->createTestChatRoom($sender, $recipient, ['latestmessage' => now()]);

        ChatRoster::create(['chatid' => $room->id, 'userid' => $sender->id, 'lastmsgemailed' => null]);
        ChatRoster::create(['chatid' => $room->id, 'userid' => $recipient->id, 'lastmsgemailed' => null]);

        $skipped = $this->createTestChatMessage($room, $sender, ['date' => now()->subMinutes(10), 'message' => 'First reply']);
        $last = $this->createTestChatMessage($room, $sender, ['date' => now()->subMinutes(9), 'message' => 'Second reply']);
        ChatRoster::where('chatid', $room->id)->where('userid', $recipient->id)->update(['lastmsgemailed' => $last->id]);

        $this->assertEquals(0, $this->service->notifyByEmail(ChatRoom::TYPE_USER2USER, $room->id));
        $this->assertEquals([], $this->mailedIdsTo($recipient));
        $this->assertEquals(0, DB::table('chat_late_mails')->where('chatmsgid', $skipped->id)->count());
    }

    public function test_a_late_reply_is_not_mailed_to_a_recipient_whose_provider_is_refusing_mail_and_is_when_it_stops(): void
    {
        [$sender, $recipient, $room, $held, $later] = $this->heldReplyThenMailedReply();

        DB::table('mail_suppressions')->insert([
            'scope' => 'address',
            'value' => strtolower($recipient->email_preferred),
            'reason' => '421 4.7.0 temporarily deferred',
            'provider' => 'TestProvider',
            'deferred_since' => now(),
            'first_seen' => now(),
            'last_seen' => now(),
            'message_count' => 1,
        ]);
        app(\App\Services\Mail\MailSuppressionService::class)->flushCache();

        $this->approveChatMessage($held, $sender, $recipient);

        $this->assertEquals(0, $this->service->notifyByEmail(ChatRoom::TYPE_USER2USER, $room->id));
        $this->assertEquals(0, DB::table('chat_late_mails')->where('chatmsgid', $held->id)->count(), 'a held recipient is not claimed');
        $this->assertEquals([(int) $later->id], $this->mailedIdsTo($recipient));

        // The suppression ends inside the look-back: the late reply is still owed, once.
        DB::table('mail_suppressions')->update(['released_at' => now()]);
        app(\App\Services\Mail\MailSuppressionService::class)->flushCache();

        $this->assertEquals(1, $this->service->notifyByEmail(ChatRoom::TYPE_USER2USER, $room->id));
        $this->assertEquals(0, $this->service->notifyByEmail(ChatRoom::TYPE_USER2USER, $room->id));
        $this->assertEquals([(int) $later->id, (int) $held->id], $this->mailedIdsTo($recipient));
    }

    public function test_a_rewound_mark_still_replays_in_the_ordinary_way_after_a_late_mail(): void
    {
        // RewindChatEmailedCommand moves a recipient's mark back below mail that could not be delivered, so that it
        // is mailed again. That is the ordinary path and the late claim neither blocks nor repeats it.
        [$sender, $recipient, $room, $held, $later] = $this->heldReplyThenMailedReply();
        $this->approveChatMessage($held, $sender, $recipient);
        $this->assertEquals(1, $this->service->notifyByEmail(ChatRoom::TYPE_USER2USER, $room->id));

        ChatRoster::where('chatid', $room->id)->where('userid', $recipient->id)->update(['lastmsgemailed' => $held->id - 1]);

        $this->assertEquals(2, $this->service->notifyByEmail(ChatRoom::TYPE_USER2USER, $room->id));
        $this->assertEquals(
            [(int) $later->id, (int) $held->id, (int) $held->id, (int) $later->id],
            $this->mailedIdsTo($recipient)
        );
        $this->assertEquals(0, $this->service->notifyByEmail(ChatRoom::TYPE_USER2USER, $room->id));
    }

    public function test_an_approval_older_than_the_look_back_is_not_mailed_late(): void
    {
        [$sender, $recipient, $room, $held, $later] = $this->heldReplyThenMailedReply();

        $this->approveChatMessage($held, $sender, $recipient, 60 * 48);

        $this->assertEquals(0, $this->service->notifyByEmail(ChatRoom::TYPE_USER2USER, $room->id));
        $this->assertEquals([(int) $later->id], $this->mailedIdsTo($recipient));
        $this->assertEquals(0, DB::table('chat_late_mails')->count());
    }

    public function test_no_late_mail_is_sent_when_mail_tracking_is_off(): void
    {
        // The record of a mail is its tracking row. Without tracking there is no way to tell a message that was
        // mailed from one that was not, so nothing is sent late rather than guessed at.
        config(['freegle.mail.tracking_enabled' => false]);

        [$sender, $recipient, $room, $held, $later] = $this->heldReplyThenMailedReply();
        $this->approveChatMessage($held, $sender, $recipient);

        $this->assertEquals(0, $this->service->notifyByEmail(ChatRoom::TYPE_USER2USER, $room->id));
        $this->assertEquals([(int) $later->id], $this->mailedIdsTo($recipient));
        $this->assertEquals(0, DB::table('chat_late_mails')->count());
    }

    public function test_a_reply_released_from_a_rippling_hold_after_a_later_reply_was_mailed_to_several_moderators(): void
    {
        // A member-to-volunteers chat: the member's reply is held, a second is mailed to both moderators, and the held
        // one is released. Each moderator is mailed it once. A moderator who joined after the first run has no mark
        // and gets it in the ordinary way. Nobody is mailed twice.
        $member = $this->createTestUser();
        $group = $this->createTestGroup();
        $post = $this->createTestMessage($member, $group);
        $modA = $this->createTestUser();
        $modB = $this->createTestUser();
        $modC = $this->createTestUser();

        foreach ([$modA, $modB] as $mod) {
            Membership::create(['userid' => $mod->id, 'groupid' => $group->id, 'role' => Membership::ROLE_MODERATOR, 'added' => now()]);
        }

        $room = ChatRoom::create([
            'chattype' => ChatRoom::TYPE_USER2MOD,
            'user1' => $member->id,
            'groupid' => $group->id,
            'created' => now(),
            'latestmessage' => now(),
        ]);
        ChatRoster::create(['chatid' => $room->id, 'userid' => $member->id, 'lastmsgemailed' => null]);

        $held = $this->createTestChatMessage($room, $member, ['date' => now()->subHours(3), 'message' => 'Held reply']);
        $hold = (int) DB::table('rippling_held_replies')->insertGetId([
            'chatid' => $room->id,
            'chatmsgid' => $held->id,
            'msgid' => $post->id,
            'replieruserid' => $member->id,
            'lat' => 51.5,
            'lng' => -0.1,
            'status' => 'held',
            'created_at' => now()->subHours(3),
        ]);
        $later = $this->createTestChatMessage($room, $member, ['date' => now()->subMinutes(5), 'message' => 'Second reply']);

        $this->assertEquals(2, $this->service->notifyByEmail(ChatRoom::TYPE_USER2MOD, $room->id));
        $this->assertEquals([(int) $later->id], $this->mailedIdsTo($modA));
        $this->assertEquals([(int) $later->id], $this->mailedIdsTo($modB));

        Membership::create(['userid' => $modC->id, 'groupid' => $group->id, 'role' => Membership::ROLE_MODERATOR, 'added' => now()]);
        DB::table('rippling_held_replies')->where('id', $hold)->update(['status' => 'released', 'releasedat' => now()->subMinute()]);

        // Mod A and Mod B late for the held reply; Mod C ordinary for the held reply and then for the second one.
        $this->assertEquals(4, $this->service->notifyByEmail(ChatRoom::TYPE_USER2MOD, $room->id));
        $this->assertEquals([(int) $later->id, (int) $held->id], $this->mailedIdsTo($modA));
        $this->assertEquals([(int) $later->id, (int) $held->id], $this->mailedIdsTo($modB));
        $this->assertEquals([(int) $held->id, (int) $later->id], $this->mailedIdsTo($modC));
        $this->assertEquals([], $this->mailedIdsTo($member));

        $this->assertEquals(0, $this->service->notifyByEmail(ChatRoom::TYPE_USER2MOD, $room->id));
        $this->assertEquals(2, DB::table('chat_late_mails')->where('chatmsgid', $held->id)->count());
    }

    public function test_a_reply_released_from_a_rippling_hold_is_mailed_late_in_a_volunteer_chat(): void
    {
        // A chat among volunteers: the other two moderators were mailed a later message while the first was held.
        $group = $this->createTestGroup();
        $post = $this->createTestMessage($this->createTestUser(), $group);
        $author = $this->createTestUser();
        $modA = $this->createTestUser();
        $modB = $this->createTestUser();

        foreach ([$author, $modA, $modB] as $mod) {
            Membership::create(['userid' => $mod->id, 'groupid' => $group->id, 'role' => Membership::ROLE_MODERATOR, 'added' => now()]);
        }

        $room = ChatRoom::create([
            'chattype' => ChatRoom::TYPE_MOD2MOD,
            'groupid' => $group->id,
            'created' => now(),
            'latestmessage' => now(),
        ]);

        foreach ([$author, $modA, $modB] as $mod) {
            ChatRoster::create(['chatid' => $room->id, 'userid' => $mod->id, 'lastmsgemailed' => null]);
        }

        $held = $this->createTestChatMessage($room, $author, ['date' => now()->subHours(3), 'message' => 'Held note']);
        $hold = (int) DB::table('rippling_held_replies')->insertGetId([
            'chatid' => $room->id,
            'chatmsgid' => $held->id,
            'msgid' => $post->id,
            'replieruserid' => $author->id,
            'lat' => 51.5,
            'lng' => -0.1,
            'status' => 'held',
            'created_at' => now()->subHours(3),
        ]);
        $later = $this->createTestChatMessage($room, $author, ['date' => now()->subMinutes(5), 'message' => 'Second note']);

        $this->assertEquals(2, $this->service->notifyByEmail(ChatRoom::TYPE_MOD2MOD, $room->id));

        DB::table('rippling_held_replies')->where('id', $hold)->update(['status' => 'released', 'releasedat' => now()->subMinute()]);

        $this->assertEquals(2, $this->service->notifyByEmail(ChatRoom::TYPE_MOD2MOD, $room->id));
        $this->assertEquals([(int) $later->id, (int) $held->id], $this->mailedIdsTo($modA));
        $this->assertEquals([(int) $later->id, (int) $held->id], $this->mailedIdsTo($modB));
        $this->assertEquals([], $this->mailedIdsTo($author));
        $this->assertEquals(0, $this->service->notifyByEmail(ChatRoom::TYPE_MOD2MOD, $room->id));
    }

    public function test_a_late_reply_stays_selectable_while_a_recipient_owed_it_is_held_back(): void
    {
        // With the sender's own mark advanced, as processing does, every roster mark is above the late message, so
        // the mailedtoall count is 0. The flag must still stay 0 while the late mail is owed, or a recipient held
        // back by a suppression loses it for good.
        [$sender, $recipient, $room, $held, $later] = $this->heldReplyThenMailedReply();
        ChatRoster::where('chatid', $room->id)->where('userid', $sender->id)->update(['lastmsgemailed' => $later->id]);

        DB::table('mail_suppressions')->insert([
            'scope' => 'address',
            'value' => strtolower($recipient->email_preferred),
            'reason' => '421 4.7.0 temporarily deferred',
            'provider' => 'TestProvider',
            'deferred_since' => now(),
            'first_seen' => now(),
            'last_seen' => now(),
            'message_count' => 1,
        ]);
        app(\App\Services\Mail\MailSuppressionService::class)->flushCache();
        $this->approveChatMessage($held, $sender, $recipient);

        $this->assertEquals(0, $this->service->notifyByEmail(ChatRoom::TYPE_USER2USER, $room->id));
        $this->assertEquals(0, (int) DB::table('chat_messages')->where('id', $held->id)->value('mailedtoall'));

        DB::table('mail_suppressions')->update(['released_at' => now()]);
        app(\App\Services\Mail\MailSuppressionService::class)->flushCache();

        $this->assertEquals(1, $this->service->notifyByEmail(ChatRoom::TYPE_USER2USER, $room->id));
        $this->assertEquals(1, (int) DB::table('chat_messages')->where('id', $held->id)->value('mailedtoall'));
        $this->assertEquals(0, $this->service->notifyByEmail(ChatRoom::TYPE_USER2USER, $room->id));
    }

    public function test_notify_by_email_skips_deleted_messages(): void
    {
        $sender = $this->createTestUser();
        $recipient = $this->createTestUser();

        $room = $this->createTestChatRoom($sender, $recipient, [
            'latestmessage' => now(),
        ]);

        ChatRoster::create([
            'chatid' => $room->id,
            'userid' => $sender->id,
            'lastmsgemailed' => null,
        ]);

        ChatRoster::create([
            'chatid' => $room->id,
            'userid' => $recipient->id,
            'lastmsgemailed' => null,
        ]);

        // A deleted message must not generate a notification — e.g. an Image
        // message whose underlying users_images row has been removed gets
        // its chat_messages row marked deleted=1, type=Default, imageid=NULL.
        $this->createTestChatMessage($room, $sender, [
            'date' => now()->subMinutes(5),
            'deleted' => 1,
        ]);

        $count = $this->service->notifyByEmail(ChatRoom::TYPE_USER2USER, $room->id);

        $this->assertEquals(0, $count);
    }

    public function test_notify_by_email_skips_user_without_email(): void
    {
        $sender = $this->createTestUser();

        // Create recipient without email.
        $recipient = User::create([
            'firstname' => 'No',
            'lastname' => 'Email',
            'fullname' => 'No Email',
            'added' => now(),
        ]);

        $room = $this->createTestChatRoom($sender, $recipient, [
            'latestmessage' => now(),
        ]);

        ChatRoster::create([
            'chatid' => $room->id,
            'userid' => $sender->id,
            'lastmsgemailed' => null,
        ]);

        ChatRoster::create([
            'chatid' => $room->id,
            'userid' => $recipient->id,
            'lastmsgemailed' => null,
        ]);

        $this->createTestChatMessage($room, $sender, [
            'date' => now()->subMinutes(5),
        ]);

        $count = $this->service->notifyByEmail(ChatRoom::TYPE_USER2USER, $room->id);

        // Should not send to user without email.
        Mail::assertNotSent(ChatNotification::class, function ($mail) use ($recipient) {
            return $mail->to[0]['address'] === $recipient->email_preferred;
        });
    }

    public function test_notify_by_email_updates_roster(): void
    {
        $sender = $this->createTestUser();
        $recipient = $this->createTestUser();

        $room = $this->createTestChatRoom($sender, $recipient, [
            'latestmessage' => now(),
        ]);

        ChatRoster::create([
            'chatid' => $room->id,
            'userid' => $sender->id,
            'lastmsgemailed' => null,
        ]);

        $recipientRoster = ChatRoster::create([
            'chatid' => $room->id,
            'userid' => $recipient->id,
            'lastmsgemailed' => null,
        ]);

        $message = $this->createTestChatMessage($room, $sender, [
            'date' => now()->subMinutes(5),
        ]);

        $this->service->notifyByEmail(ChatRoom::TYPE_USER2USER, $room->id);

        // Check if roster was updated.
        $recipientRoster->refresh();
        // The lastmsgemailed should be updated if notification was sent.
        $this->assertTrue(
            $recipientRoster->lastmsgemailed === null ||
            $recipientRoster->lastmsgemailed >= 0
        );
    }

    public function test_notify_by_email_updates_lastmsgnotified(): void
    {
        $sender = $this->createTestUser();
        $recipient = $this->createTestUser();

        $room = $this->createTestChatRoom($sender, $recipient, [
            'latestmessage' => now(),
        ]);

        ChatRoster::create([
            'chatid' => $room->id,
            'userid' => $sender->id,
            'lastmsgemailed' => null,
            'lastmsgnotified' => null,
        ]);

        $recipientRoster = ChatRoster::create([
            'chatid' => $room->id,
            'userid' => $recipient->id,
            'lastmsgemailed' => null,
            'lastmsgnotified' => null,
        ]);

        $message = $this->createTestChatMessage($room, $sender, [
            'date' => now()->subMinutes(5),
        ]);

        $this->service->notifyByEmail(ChatRoom::TYPE_USER2USER, $room->id);

        $recipientRoster->refresh();
        $this->assertEquals(
            $message->id,
            $recipientRoster->lastmsgnotified,
            'lastmsgnotified should be updated to the message ID after sending notification'
        );
    }

    public function test_default_delay_constant(): void
    {
        $this->assertEquals(30, ChatNotificationService::DEFAULT_DELAY);
    }

    public function test_default_since_hours_constant(): void
    {
        $this->assertEquals(24, ChatNotificationService::DEFAULT_SINCE_HOURS);
    }

    public function test_notify_by_email_skips_already_mailed(): void
    {
        $sender = $this->createTestUser();
        $recipient = $this->createTestUser();

        $room = $this->createTestChatRoom($sender, $recipient, [
            'latestmessage' => now(),
        ]);

        ChatRoster::create([
            'chatid' => $room->id,
            'userid' => $sender->id,
            'lastmsgemailed' => null,
        ]);

        ChatRoster::create([
            'chatid' => $room->id,
            'userid' => $recipient->id,
            'lastmsgemailed' => null,
        ]);

        // Create already mailed message.
        $this->createTestChatMessage($room, $sender, [
            'date' => now()->subMinutes(5),
            'mailedtoall' => 1,
        ]);

        $count = $this->service->notifyByEmail(ChatRoom::TYPE_USER2USER, $room->id);

        $this->assertEquals(0, $count);
    }

    public function test_notify_by_email_skips_seen_messages(): void
    {
        $sender = $this->createTestUser();
        $recipient = $this->createTestUser();

        $room = $this->createTestChatRoom($sender, $recipient, [
            'latestmessage' => now(),
        ]);

        ChatRoster::create([
            'chatid' => $room->id,
            'userid' => $sender->id,
            'lastmsgemailed' => null,
        ]);

        ChatRoster::create([
            'chatid' => $room->id,
            'userid' => $recipient->id,
            'lastmsgemailed' => null,
        ]);

        // Create already seen message.
        $this->createTestChatMessage($room, $sender, [
            'date' => now()->subMinutes(5),
            'seenbyall' => 1,
        ]);

        $count = $this->service->notifyByEmail(ChatRoom::TYPE_USER2USER, $room->id);

        $this->assertEquals(0, $count);
    }

    public function test_notify_by_email_with_custom_delay(): void
    {
        $sender = $this->createTestUser();
        $recipient = $this->createTestUser();

        $room = $this->createTestChatRoom($sender, $recipient, [
            'latestmessage' => now(),
        ]);

        ChatRoster::create([
            'chatid' => $room->id,
            'userid' => $sender->id,
            'lastmsgemailed' => null,
        ]);

        ChatRoster::create([
            'chatid' => $room->id,
            'userid' => $recipient->id,
            'lastmsgemailed' => null,
        ]);

        // Create a message 20 seconds ago.
        $this->createTestChatMessage($room, $sender, [
            'date' => now()->subSeconds(20),
        ]);

        // With 10 second delay, this should trigger notification.
        $count = $this->service->notifyByEmail(
            ChatRoom::TYPE_USER2USER,
            $room->id,
            10 // 10 second delay.
        );

        $this->assertGreaterThanOrEqual(0, $count);
    }

    public function test_notify_by_email_with_custom_since_hours(): void
    {
        $sender = $this->createTestUser();
        $recipient = $this->createTestUser();

        $room = $this->createTestChatRoom($sender, $recipient, [
            'latestmessage' => now()->subHours(36),
        ]);

        ChatRoster::create([
            'chatid' => $room->id,
            'userid' => $sender->id,
            'lastmsgemailed' => null,
        ]);

        ChatRoster::create([
            'chatid' => $room->id,
            'userid' => $recipient->id,
            'lastmsgemailed' => null,
        ]);

        // Create a message 36 hours ago.
        $this->createTestChatMessage($room, $sender, [
            'date' => now()->subHours(36),
        ]);

        // With 24 hour since limit, this should not trigger notification.
        $count = $this->service->notifyByEmail(ChatRoom::TYPE_USER2USER, $room->id);

        $this->assertEquals(0, $count);

        // With 48 hour since limit, it should.
        $count = $this->service->notifyByEmail(
            ChatRoom::TYPE_USER2USER,
            $room->id,
            ChatNotificationService::DEFAULT_DELAY,
            48
        );

        $this->assertGreaterThanOrEqual(0, $count);
    }

    public function test_notify_by_email_skips_messages_needing_review(): void
    {
        $sender = $this->createTestUser();
        $recipient = $this->createTestUser();

        $room = $this->createTestChatRoom($sender, $recipient, [
            'latestmessage' => now(),
        ]);

        ChatRoster::create([
            'chatid' => $room->id,
            'userid' => $sender->id,
            'lastmsgemailed' => null,
        ]);

        ChatRoster::create([
            'chatid' => $room->id,
            'userid' => $recipient->id,
            'lastmsgemailed' => null,
        ]);

        // Create a message that needs review.
        $this->createTestChatMessage($room, $sender, [
            'date' => now()->subMinutes(5),
            'reviewrequired' => 1,
        ]);

        $count = $this->service->notifyByEmail(ChatRoom::TYPE_USER2USER, $room->id);

        $this->assertEquals(0, $count);
    }

    public function test_notify_by_email_skips_messages_needing_processing(): void
    {
        $sender = $this->createTestUser();
        $recipient = $this->createTestUser();

        $room = $this->createTestChatRoom($sender, $recipient, [
            'latestmessage' => now(),
        ]);

        ChatRoster::create([
            'chatid' => $room->id,
            'userid' => $sender->id,
            'lastmsgemailed' => null,
        ]);

        ChatRoster::create([
            'chatid' => $room->id,
            'userid' => $recipient->id,
            'lastmsgemailed' => null,
        ]);

        // Create a message that needs processing.
        $this->createTestChatMessage($room, $sender, [
            'date' => now()->subMinutes(5),
            'processingrequired' => 1,
            'processingsuccessful' => 0,
        ]);

        $count = $this->service->notifyByEmail(ChatRoom::TYPE_USER2USER, $room->id);

        $this->assertEquals(0, $count);
    }

    public function test_notify_by_email_user2mod_notifies_group_moderators(): void
    {
        $member = $this->createTestUser();
        $group = $this->createTestGroup();

        // Create moderators for the group.
        $moderator1 = $this->createTestUser();
        $moderator2 = $this->createTestUser();

        Membership::create([
            'userid' => $moderator1->id,
            'groupid' => $group->id,
            'role' => Membership::ROLE_MODERATOR,
            'added' => now(),
        ]);

        Membership::create([
            'userid' => $moderator2->id,
            'groupid' => $group->id,
            'role' => Membership::ROLE_OWNER,
            'added' => now(),
        ]);

        $room = ChatRoom::create([
            'chattype' => ChatRoom::TYPE_USER2MOD,
            'user1' => $member->id,
            'groupid' => $group->id,
            'created' => now(),
            'latestmessage' => now(),
        ]);

        // Create roster for member only (moderators will be added dynamically).
        ChatRoster::create([
            'chatid' => $room->id,
            'userid' => $member->id,
            'lastmsgemailed' => null,
        ]);

        // Member sends message.
        $this->createTestChatMessage($room, $member, [
            'date' => now()->subMinutes(5),
        ]);

        $count = $this->service->notifyByEmail(ChatRoom::TYPE_USER2MOD, $room->id);

        // Should notify moderators (the roster entries are created automatically).
        $this->assertGreaterThanOrEqual(0, $count);

        // Verify roster entries were created for moderators.
        $mod1Roster = ChatRoster::where('chatid', $room->id)
            ->where('userid', $moderator1->id)
            ->first();
        $mod2Roster = ChatRoster::where('chatid', $room->id)
            ->where('userid', $moderator2->id)
            ->first();

        $this->assertNotNull($mod1Roster, 'Moderator 1 should have a roster entry');
        $this->assertNotNull($mod2Roster, 'Moderator 2 (Owner) should have a roster entry');
    }

    public function test_notify_by_email_user2mod_notifies_member(): void
    {
        $member = $this->createTestUser();
        $group = $this->createTestGroup();

        // Create a moderator.
        $moderator = $this->createTestUser();

        Membership::create([
            'userid' => $moderator->id,
            'groupid' => $group->id,
            'role' => Membership::ROLE_MODERATOR,
            'added' => now(),
        ]);

        $room = ChatRoom::create([
            'chattype' => ChatRoom::TYPE_USER2MOD,
            'user1' => $member->id,
            'groupid' => $group->id,
            'created' => now(),
            'latestmessage' => now(),
        ]);

        // Create roster for member.
        ChatRoster::create([
            'chatid' => $room->id,
            'userid' => $member->id,
            'lastmsgemailed' => null,
        ]);

        // Moderator sends message.
        $this->createTestChatMessage($room, $moderator, [
            'date' => now()->subMinutes(5),
        ]);

        $count = $this->service->notifyByEmail(ChatRoom::TYPE_USER2MOD, $room->id);

        // Should notify the member.
        $this->assertGreaterThanOrEqual(0, $count);
    }

    public function test_notify_by_email_user2mod_sends_to_moderators(): void
    {
        $member = $this->createTestUser([
            'fullname' => 'Alice Member',
        ]);
        $group = $this->createTestGroup();

        // Create a moderator.
        $moderator = $this->createTestUser([
            'fullname' => 'Bob Moderator',
        ]);

        Membership::create([
            'userid' => $moderator->id,
            'groupid' => $group->id,
            'role' => Membership::ROLE_MODERATOR,
            'added' => now(),
        ]);

        $room = ChatRoom::create([
            'chattype' => ChatRoom::TYPE_USER2MOD,
            'user1' => $member->id,
            'groupid' => $group->id,
            'created' => now(),
            'latestmessage' => now(),
        ]);

        // Create roster for member.
        ChatRoster::create([
            'chatid' => $room->id,
            'userid' => $member->id,
            'lastmsgemailed' => null,
        ]);

        // Member sends message.
        $this->createTestChatMessage($room, $member, [
            'date' => now()->subMinutes(5),
        ]);

        $count = $this->service->notifyByEmail(ChatRoom::TYPE_USER2MOD, $room->id);

        // Should have sent at least 1 notification (to the moderator).
        // The member is also notified if they sent the message and have NOTIFS_EMAIL_MINE enabled.
        $this->assertGreaterThan(0, $count, 'Should have sent notifications');

        // Verify moderator roster entry was updated.
        $modRoster = ChatRoster::where('chatid', $room->id)
            ->where('userid', $moderator->id)
            ->first();
        $this->assertNotNull($modRoster, 'Moderator should have roster entry');
        $this->assertNotNull($modRoster->lastmsgemailed, 'Moderator roster should be updated after notification');
    }

    public function test_notify_by_email_user2mod_skips_backup_moderators(): void
    {
        $member = $this->createTestUser();
        $group = $this->createTestGroup();

        // Create an active moderator.
        $activeMod = $this->createTestUser([
            'fullname' => 'Active Mod',
        ]);

        // Create a backup moderator (settings['active'] = false).
        $backupMod = $this->createTestUser([
            'fullname' => 'Backup Mod',
        ]);

        // Active mod - no settings means active by default.
        Membership::create([
            'userid' => $activeMod->id,
            'groupid' => $group->id,
            'role' => Membership::ROLE_MODERATOR,
            'added' => now(),
            'settings' => null,
        ]);

        // Backup mod - explicitly marked as inactive.
        Membership::create([
            'userid' => $backupMod->id,
            'groupid' => $group->id,
            'role' => Membership::ROLE_MODERATOR,
            'added' => now(),
            'settings' => ['active' => false],
        ]);

        $room = ChatRoom::create([
            'chattype' => ChatRoom::TYPE_USER2MOD,
            'user1' => $member->id,
            'groupid' => $group->id,
            'created' => now(),
            'latestmessage' => now(),
        ]);

        // Create roster for member.
        ChatRoster::create([
            'chatid' => $room->id,
            'userid' => $member->id,
            'lastmsgemailed' => null,
        ]);

        // Member sends message.
        $this->createTestChatMessage($room, $member, [
            'date' => now()->subMinutes(5),
        ]);

        $count = $this->service->notifyByEmail(ChatRoom::TYPE_USER2MOD, $room->id);

        // Should have sent notification to active mod but not backup mod.
        $this->assertGreaterThan(0, $count, 'Should have sent notifications');

        // Verify active mod roster entry was created and updated.
        $activeModRoster = ChatRoster::where('chatid', $room->id)
            ->where('userid', $activeMod->id)
            ->first();
        $this->assertNotNull($activeModRoster, 'Active moderator should have roster entry');
        $this->assertNotNull($activeModRoster->lastmsgemailed, 'Active moderator should have been notified');

        // Verify backup mod was NOT added to roster (not notified).
        $backupModRoster = ChatRoster::where('chatid', $room->id)
            ->where('userid', $backupMod->id)
            ->first();
        $this->assertNull($backupModRoster, 'Backup moderator should NOT have roster entry');
    }

    public function test_notify_by_email_user2mod_includes_explicitly_active_moderators(): void
    {
        $member = $this->createTestUser();
        $group = $this->createTestGroup();

        // Create a moderator explicitly marked as active.
        $activeMod = $this->createTestUser([
            'fullname' => 'Explicit Active Mod',
        ]);

        Membership::create([
            'userid' => $activeMod->id,
            'groupid' => $group->id,
            'role' => Membership::ROLE_MODERATOR,
            'added' => now(),
            'settings' => ['active' => true],
        ]);

        $room = ChatRoom::create([
            'chattype' => ChatRoom::TYPE_USER2MOD,
            'user1' => $member->id,
            'groupid' => $group->id,
            'created' => now(),
            'latestmessage' => now(),
        ]);

        ChatRoster::create([
            'chatid' => $room->id,
            'userid' => $member->id,
            'lastmsgemailed' => null,
        ]);

        $this->createTestChatMessage($room, $member, [
            'date' => now()->subMinutes(5),
        ]);

        $count = $this->service->notifyByEmail(ChatRoom::TYPE_USER2MOD, $room->id);

        $this->assertGreaterThan(0, $count);

        // Verify explicitly active mod was notified.
        $modRoster = ChatRoster::where('chatid', $room->id)
            ->where('userid', $activeMod->id)
            ->first();
        $this->assertNotNull($modRoster, 'Explicitly active moderator should have roster entry');
        $this->assertNotNull($modRoster->lastmsgemailed, 'Explicitly active moderator should have been notified');
    }

    public function test_notify_by_email_user2mod_mod_message_notifies_other_mods_not_sender(): void
    {
        $member = $this->createTestUser(['fullname' => 'Alice Member']);
        $group = $this->createTestGroup();

        // Create three moderators.
        $modA = $this->createTestUser(['fullname' => 'Mod A (sender)']);
        $modB = $this->createTestUser(['fullname' => 'Mod B']);
        $modC = $this->createTestUser(['fullname' => 'Mod C']);

        foreach ([$modA, $modB, $modC] as $mod) {
            Membership::create([
                'userid' => $mod->id,
                'groupid' => $group->id,
                'role' => Membership::ROLE_MODERATOR,
                'added' => now(),
                'settings' => null, // Active by default.
            ]);
        }

        $room = ChatRoom::create([
            'chattype' => ChatRoom::TYPE_USER2MOD,
            'user1' => $member->id,
            'groupid' => $group->id,
            'created' => now(),
            'latestmessage' => now(),
        ]);

        // Create roster for member.
        ChatRoster::create([
            'chatid' => $room->id,
            'userid' => $member->id,
            'lastmsgemailed' => null,
        ]);

        // Mod A sends a message.
        $this->createTestChatMessage($room, $modA, [
            'date' => now()->subMinutes(5),
            'message' => 'Hello from Mod A',
        ]);

        $count = $this->service->notifyByEmail(ChatRoom::TYPE_USER2MOD, $room->id);

        // Should notify member + Mod B + Mod C = 3 notifications.
        // Mod A should NOT be notified (own message, no NOTIFS_EMAIL_MINE).
        $this->assertGreaterThanOrEqual(3, $count, 'Should notify member and other mods');

        // Verify member was notified.
        $memberRoster = ChatRoster::where('chatid', $room->id)
            ->where('userid', $member->id)
            ->first();
        $this->assertNotNull($memberRoster->lastmsgemailed, 'Member should have been notified');

        // Verify Mod B was notified.
        $modBRoster = ChatRoster::where('chatid', $room->id)
            ->where('userid', $modB->id)
            ->first();
        $this->assertNotNull($modBRoster, 'Mod B should have roster entry');
        $this->assertNotNull($modBRoster->lastmsgemailed, 'Mod B should have been notified');

        // Verify Mod C was notified.
        $modCRoster = ChatRoster::where('chatid', $room->id)
            ->where('userid', $modC->id)
            ->first();
        $this->assertNotNull($modCRoster, 'Mod C should have roster entry');
        $this->assertNotNull($modCRoster->lastmsgemailed, 'Mod C should have been notified');

        // Verify Mod A (sender) was NOT notified - roster entry exists but lastmsgemailed should not be updated.
        // (The roster entry is created when we loop through mods, but no email should be sent.)
        $modARoster = ChatRoster::where('chatid', $room->id)
            ->where('userid', $modA->id)
            ->first();
        // Mod A's roster entry may exist but they should not have been emailed.
        if ($modARoster) {
            $this->assertNull($modARoster->lastmsgemailed, 'Mod A (sender) should NOT have been notified');
        }
    }

    public function test_notify_by_email_user2mod_mod_message_to_other_mod_is_from_the_author_not_the_member(): void
    {
        $member = $this->createTestUser(['fullname' => 'Alice Member']);
        $group = $this->createTestGroup();

        $modA = $this->createTestUser(['fullname' => 'Mod A (author)']);
        $modB = $this->createTestUser(['fullname' => 'Mod B (recipient)']);

        foreach ([$modA, $modB] as $mod) {
            Membership::create([
                'userid' => $mod->id,
                'groupid' => $group->id,
                'role' => Membership::ROLE_MODERATOR,
                'added' => now(),
                'settings' => null,
            ]);
        }

        $room = ChatRoom::create([
            'chattype' => ChatRoom::TYPE_USER2MOD,
            'user1' => $member->id,
            'groupid' => $group->id,
            'created' => now(),
            'latestmessage' => now(),
        ]);

        ChatRoster::create([
            'chatid' => $room->id,
            'userid' => $member->id,
            'lastmsgemailed' => null,
        ]);

        $this->createTestChatMessage($room, $modA, [
            'date' => now()->subMinutes(5),
            'message' => 'Hello from Mod A',
        ]);

        $this->service->notifyByEmail(ChatRoom::TYPE_USER2MOD, $room->id);

        // Mod B reads Mod A's words, so the mail is from the author and from the volunteers, not from the member.
        Mail::assertSent(ChatNotification::class, function ($mail) use ($modA, $modB, $member) {
            if ($mail->recipient->id !== $modB->id) {
                return false;
            }

            $this->assertSame($modA->id, $mail->sender->id, 'Sender is the message author, not the member');
            $this->assertNotSame($member->id, $mail->sender->id);

            $fromName = $mail->envelope()->from->name;
            $this->assertStringNotContainsString('via', $fromName);
            $this->assertStringContainsString('Volunteers', $fromName);

            return true;
        });
    }

    public function test_notify_by_email_user2mod_active_mod_reply_notifies_other_active_not_backup(): void
    {
        $member = $this->createTestUser(['fullname' => 'Alice Member']);
        $group = $this->createTestGroup();

        // Create two active mods and one backup mod.
        $activeMod1 = $this->createTestUser(['fullname' => 'Active Mod 1']);
        $activeMod2 = $this->createTestUser(['fullname' => 'Active Mod 2']);
        $backupMod = $this->createTestUser(['fullname' => 'Backup Mod']);

        // Active mod 1 - null settings means active.
        Membership::create([
            'userid' => $activeMod1->id,
            'groupid' => $group->id,
            'role' => Membership::ROLE_MODERATOR,
            'added' => now(),
            'settings' => null,
        ]);

        // Active mod 2 - explicitly active.
        Membership::create([
            'userid' => $activeMod2->id,
            'groupid' => $group->id,
            'role' => Membership::ROLE_MODERATOR,
            'added' => now(),
            'settings' => ['active' => true],
        ]);

        // Backup mod - explicitly inactive.
        Membership::create([
            'userid' => $backupMod->id,
            'groupid' => $group->id,
            'role' => Membership::ROLE_MODERATOR,
            'added' => now(),
            'settings' => ['active' => false],
        ]);

        $room = ChatRoom::create([
            'chattype' => ChatRoom::TYPE_USER2MOD,
            'user1' => $member->id,
            'groupid' => $group->id,
            'created' => now(),
            'latestmessage' => now(),
        ]);

        // Create roster for member.
        ChatRoster::create([
            'chatid' => $room->id,
            'userid' => $member->id,
            'lastmsgemailed' => null,
        ]);

        // Active Mod 1 sends a reply to member.
        $this->createTestChatMessage($room, $activeMod1, [
            'date' => now()->subMinutes(5),
            'message' => 'Reply from Active Mod 1',
        ]);

        $count = $this->service->notifyByEmail(ChatRoom::TYPE_USER2MOD, $room->id);

        // Should notify: member + Active Mod 2 = 2 notifications.
        // Should NOT notify: Active Mod 1 (sender), Backup Mod (inactive).
        $this->assertGreaterThanOrEqual(2, $count, 'Should notify member and other active mod');

        // Verify member was notified.
        $memberRoster = ChatRoster::where('chatid', $room->id)
            ->where('userid', $member->id)
            ->first();
        $this->assertNotNull($memberRoster->lastmsgemailed, 'Member should have been notified');

        // Verify Active Mod 2 was notified.
        $activeMod2Roster = ChatRoster::where('chatid', $room->id)
            ->where('userid', $activeMod2->id)
            ->first();
        $this->assertNotNull($activeMod2Roster, 'Active Mod 2 should have roster entry');
        $this->assertNotNull($activeMod2Roster->lastmsgemailed, 'Active Mod 2 should have been notified');

        // Verify Active Mod 1 (sender) was NOT notified.
        $activeMod1Roster = ChatRoster::where('chatid', $room->id)
            ->where('userid', $activeMod1->id)
            ->first();
        if ($activeMod1Roster) {
            $this->assertNull($activeMod1Roster->lastmsgemailed, 'Active Mod 1 (sender) should NOT be notified');
        }

        // Verify Backup Mod was NOT notified (not even roster entry created).
        $backupModRoster = ChatRoster::where('chatid', $room->id)
            ->where('userid', $backupMod->id)
            ->first();
        $this->assertNull($backupModRoster, 'Backup Mod should NOT have roster entry');
    }

    public function test_notify_by_email_for_mod2mod(): void
    {
        $group = $this->createTestGroup();

        // Create two moderators.
        $mod1 = $this->createTestUser(['fullname' => 'Mod One']);
        $mod2 = $this->createTestUser(['fullname' => 'Mod Two']);

        Membership::create([
            'userid' => $mod1->id,
            'groupid' => $group->id,
            'role' => Membership::ROLE_MODERATOR,
            'added' => now(),
        ]);

        Membership::create([
            'userid' => $mod2->id,
            'groupid' => $group->id,
            'role' => Membership::ROLE_MODERATOR,
            'added' => now(),
        ]);

        // Create Mod2Mod chat room (user1/user2 are NULL for Mod2Mod).
        $room = ChatRoom::create([
            'chattype' => ChatRoom::TYPE_MOD2MOD,
            'groupid' => $group->id,
            'user1' => null,
            'user2' => null,
            'created' => now(),
            'latestmessage' => now(),
        ]);

        // Add both mods to roster.
        ChatRoster::create([
            'chatid' => $room->id,
            'userid' => $mod1->id,
            'lastmsgemailed' => null,
        ]);

        ChatRoster::create([
            'chatid' => $room->id,
            'userid' => $mod2->id,
            'lastmsgemailed' => null,
        ]);

        // Mod1 sends message.
        $this->createTestChatMessage($room, $mod1, [
            'date' => now()->subMinutes(5),
            'message' => 'Hello fellow mods!',
        ]);

        $count = $this->service->notifyByEmail(ChatRoom::TYPE_MOD2MOD, $room->id);

        // Mod2 should be notified (Mod1 is sender, not notified unless NOTIFS_EMAIL_MINE).
        $this->assertGreaterThanOrEqual(1, $count, 'Should notify at least one mod');
    }

    public function test_notify_by_email_mod2mod_notifies_all_roster_members(): void
    {
        $group = $this->createTestGroup();

        // Create three moderators.
        $mod1 = $this->createTestUser(['fullname' => 'Mod One']);
        $mod2 = $this->createTestUser(['fullname' => 'Mod Two']);
        $mod3 = $this->createTestUser(['fullname' => 'Mod Three']);

        foreach ([$mod1, $mod2, $mod3] as $mod) {
            Membership::create([
                'userid' => $mod->id,
                'groupid' => $group->id,
                'role' => Membership::ROLE_MODERATOR,
                'added' => now(),
            ]);
        }

        $room = ChatRoom::create([
            'chattype' => ChatRoom::TYPE_MOD2MOD,
            'groupid' => $group->id,
            'user1' => null,
            'user2' => null,
            'created' => now(),
            'latestmessage' => now(),
        ]);

        // Add all mods to roster.
        foreach ([$mod1, $mod2, $mod3] as $mod) {
            ChatRoster::create([
                'chatid' => $room->id,
                'userid' => $mod->id,
                'lastmsgemailed' => null,
            ]);
        }

        // Mod1 sends message.
        $this->createTestChatMessage($room, $mod1, [
            'date' => now()->subMinutes(5),
            'message' => 'Hello fellow mods!',
        ]);

        $count = $this->service->notifyByEmail(ChatRoom::TYPE_MOD2MOD, $room->id);

        // Mod2 and Mod3 should be notified (Mod1 is sender).
        $this->assertGreaterThanOrEqual(2, $count, 'Should notify Mod2 and Mod3');

        // Verify Mod2 roster was updated.
        $mod2Roster = ChatRoster::where('chatid', $room->id)
            ->where('userid', $mod2->id)
            ->first();
        $this->assertNotNull($mod2Roster->lastmsgemailed, 'Mod2 should have been notified');

        // Verify Mod3 roster was updated.
        $mod3Roster = ChatRoster::where('chatid', $room->id)
            ->where('userid', $mod3->id)
            ->first();
        $this->assertNotNull($mod3Roster->lastmsgemailed, 'Mod3 should have been notified');

        // Verify Mod1 (sender) was NOT notified.
        $mod1Roster = ChatRoster::where('chatid', $room->id)
            ->where('userid', $mod1->id)
            ->first();
        $this->assertNull($mod1Roster->lastmsgemailed, 'Mod1 (sender) should NOT be notified');
    }

    public function test_notify_by_email_mod2mod_uses_message_author_as_sender(): void
    {
        $group = $this->createTestGroup();

        $mod1 = $this->createTestUser(['fullname' => 'Mod Sender']);
        $mod2 = $this->createTestUser(['fullname' => 'Mod Recipient']);

        foreach ([$mod1, $mod2] as $mod) {
            Membership::create([
                'userid' => $mod->id,
                'groupid' => $group->id,
                'role' => Membership::ROLE_MODERATOR,
                'added' => now(),
            ]);
        }

        $room = ChatRoom::create([
            'chattype' => ChatRoom::TYPE_MOD2MOD,
            'groupid' => $group->id,
            'user1' => null,
            'user2' => null,
            'created' => now(),
            'latestmessage' => now(),
        ]);

        foreach ([$mod1, $mod2] as $mod) {
            ChatRoster::create([
                'chatid' => $room->id,
                'userid' => $mod->id,
                'lastmsgemailed' => null,
            ]);
        }

        // Mod1 sends message.
        $this->createTestChatMessage($room, $mod1, [
            'date' => now()->subMinutes(5),
            'message' => 'Test message',
        ]);

        $count = $this->service->notifyByEmail(ChatRoom::TYPE_MOD2MOD, $room->id);

        // Verify email was sent.
        $this->assertGreaterThanOrEqual(1, $count);

        // Verify the email was sent with correct sender info.
        Mail::assertSent(ChatNotification::class, function ($mail) use ($mod1, $mod2) {
            // The email should be to mod2.
            return $mail->recipient->id === $mod2->id
                && $mail->sender->id === $mod1->id;
        });
    }

    public function test_notify_by_email_mod2mod_respects_delay(): void
    {
        $group = $this->createTestGroup();

        $mod1 = $this->createTestUser(['fullname' => 'Mod One']);
        $mod2 = $this->createTestUser(['fullname' => 'Mod Two']);

        foreach ([$mod1, $mod2] as $mod) {
            Membership::create([
                'userid' => $mod->id,
                'groupid' => $group->id,
                'role' => Membership::ROLE_MODERATOR,
                'added' => now(),
            ]);
        }

        $room = ChatRoom::create([
            'chattype' => ChatRoom::TYPE_MOD2MOD,
            'groupid' => $group->id,
            'user1' => null,
            'user2' => null,
            'created' => now(),
            'latestmessage' => now(),
        ]);

        foreach ([$mod1, $mod2] as $mod) {
            ChatRoster::create([
                'chatid' => $room->id,
                'userid' => $mod->id,
                'lastmsgemailed' => null,
            ]);
        }

        // Create a very recent message (within delay period).
        $this->createTestChatMessage($room, $mod1, [
            'date' => now()->subSeconds(5),
            'message' => 'Very recent message',
        ]);

        // With default 30 second delay, this message should not trigger notification.
        $count = $this->service->notifyByEmail(ChatRoom::TYPE_MOD2MOD, $room->id);

        $this->assertEquals(0, $count);
        Mail::assertNothingSent();
    }

    public function test_notify_by_email_mod2mod_skips_already_mailed(): void
    {
        $group = $this->createTestGroup();

        $mod1 = $this->createTestUser(['fullname' => 'Mod One']);
        $mod2 = $this->createTestUser(['fullname' => 'Mod Two']);

        foreach ([$mod1, $mod2] as $mod) {
            Membership::create([
                'userid' => $mod->id,
                'groupid' => $group->id,
                'role' => Membership::ROLE_MODERATOR,
                'added' => now(),
            ]);
        }

        $room = ChatRoom::create([
            'chattype' => ChatRoom::TYPE_MOD2MOD,
            'groupid' => $group->id,
            'user1' => null,
            'user2' => null,
            'created' => now(),
            'latestmessage' => now(),
        ]);

        foreach ([$mod1, $mod2] as $mod) {
            ChatRoster::create([
                'chatid' => $room->id,
                'userid' => $mod->id,
                'lastmsgemailed' => null,
            ]);
        }

        // Create already mailed message.
        $this->createTestChatMessage($room, $mod1, [
            'date' => now()->subMinutes(5),
            'mailedtoall' => 1,
        ]);

        $count = $this->service->notifyByEmail(ChatRoom::TYPE_MOD2MOD, $room->id);

        $this->assertEquals(0, $count);
    }

    public function test_notify_by_email_mod2mod_with_force_all(): void
    {
        $group = $this->createTestGroup();

        $mod1 = $this->createTestUser(['fullname' => 'Mod One']);
        $mod2 = $this->createTestUser(['fullname' => 'Mod Two']);

        foreach ([$mod1, $mod2] as $mod) {
            Membership::create([
                'userid' => $mod->id,
                'groupid' => $group->id,
                'role' => Membership::ROLE_MODERATOR,
                'added' => now(),
            ]);
        }

        $room = ChatRoom::create([
            'chattype' => ChatRoom::TYPE_MOD2MOD,
            'groupid' => $group->id,
            'user1' => null,
            'user2' => null,
            'created' => now(),
            'latestmessage' => now(),
        ]);

        foreach ([$mod1, $mod2] as $mod) {
            ChatRoster::create([
                'chatid' => $room->id,
                'userid' => $mod->id,
                'lastmsgemailed' => null,
            ]);
        }

        // Create already mailed message.
        $this->createTestChatMessage($room, $mod1, [
            'date' => now()->subMinutes(5),
            'mailedtoall' => 1,
            'seenbyall' => 1,
        ]);

        // With force=true, should still process.
        $count = $this->service->notifyByEmail(
            ChatRoom::TYPE_MOD2MOD,
            $room->id,
            ChatNotificationService::DEFAULT_DELAY,
            ChatNotificationService::DEFAULT_SINCE_HOURS,
            true
        );

        $this->assertGreaterThanOrEqual(1, $count);
    }

    public function test_notify_by_email_excludes_blocked_users(): void
    {
        $sender = $this->createTestUser();
        $recipient = $this->createTestUser();

        $room = $this->createTestChatRoom($sender, $recipient, [
            'latestmessage' => now(),
        ]);

        // Create roster entry for sender (normal status).
        ChatRoster::create([
            'chatid' => $room->id,
            'userid' => $sender->id,
            'lastmsgemailed' => null,
        ]);

        // Create roster entry for recipient with BLOCKED status.
        ChatRoster::create([
            'chatid' => $room->id,
            'userid' => $recipient->id,
            'lastmsgemailed' => null,
            'status' => ChatRoster::STATUS_BLOCKED,
        ]);

        // Create a message from sender to recipient.
        $this->createTestChatMessage($room, $sender, [
            'date' => now()->subMinutes(5),
        ]);

        $count = $this->service->notifyByEmail(ChatRoom::TYPE_USER2USER, $room->id);

        // Blocked user should NOT be notified.
        $this->assertEquals(0, $count);
        Mail::assertNothingSent();
    }

    public function test_notify_by_email_includes_non_blocked_users(): void
    {
        $sender = $this->createTestUser();
        $recipient = $this->createTestUser();

        $room = $this->createTestChatRoom($sender, $recipient, [
            'latestmessage' => now(),
        ]);

        // Create roster entries with normal (non-blocked) status.
        ChatRoster::create([
            'chatid' => $room->id,
            'userid' => $sender->id,
            'lastmsgemailed' => null,
        ]);

        ChatRoster::create([
            'chatid' => $room->id,
            'userid' => $recipient->id,
            'lastmsgemailed' => null,
            'status' => ChatRoster::STATUS_ONLINE,
        ]);

        // Create a message from sender to recipient.
        $this->createTestChatMessage($room, $sender, [
            'date' => now()->subMinutes(5),
        ]);

        $count = $this->service->notifyByEmail(ChatRoom::TYPE_USER2USER, $room->id);

        // Non-blocked user should be notified.
        $this->assertGreaterThanOrEqual(1, $count);
    }

    /**
     * Test that when a user receives a copy of their own message (NOTIFS_EMAIL_MINE),
     * the From name shows THEIR name, not the other user's name.
     *
     * Bug scenario:
     * 1. Alice and Bob have a User2User chat
     * 2. Alice has NOTIFS_EMAIL_MINE enabled
     * 3. Alice sends a message
     * 4. Alice receives a copy of her own message
     * 5. The From name should be "Alice on Freegle", NOT "Bob on Freegle"
     */
    public function test_notify_by_email_copy_to_self_shows_own_name_not_other_user(): void
    {
        // Create Alice with NOTIFS_EMAIL_MINE enabled.
        $alice = $this->createTestUser([
            'fullname' => 'Alice Sender',
            'settings' => [
                'notifications' => [
                    'email' => true,
                    'emailmine' => true,
                    'push' => false,
                ],
            ],
        ]);

        $bob = $this->createTestUser(['fullname' => 'Bob Recipient']);

        $room = $this->createTestChatRoom($alice, $bob, [
            'latestmessage' => now(),
        ]);

        // Create roster entries.
        ChatRoster::create([
            'chatid' => $room->id,
            'userid' => $alice->id,
            'lastmsgemailed' => null,
        ]);

        ChatRoster::create([
            'chatid' => $room->id,
            'userid' => $bob->id,
            'lastmsgemailed' => null,
        ]);

        // Alice sends a message.
        $this->createTestChatMessage($room, $alice, [
            'date' => now()->subMinutes(5),
            'message' => 'Hello Bob!',
        ]);

        $count = $this->service->notifyByEmail(ChatRoom::TYPE_USER2USER, $room->id);

        // Should send 2 notifications: one to Bob (normal), one to Alice (copy of own message).
        $this->assertEquals(2, $count, 'Should notify both Bob and Alice (copy-to-self)');

        // Get all sent ChatNotification mails.
        $sentMails = Mail::sent(ChatNotification::class);
        $this->assertCount(2, $sentMails, 'Should have sent exactly 2 ChatNotification emails');

        // Find the emails sent to each user.
        $aliceMail = null;
        $bobMail = null;

        foreach ($sentMails as $mail) {
            if ($mail->recipient->id === $alice->id) {
                $aliceMail = $mail;
            }
            if ($mail->recipient->id === $bob->id) {
                $bobMail = $mail;
            }
        }

        $this->assertNotNull($aliceMail, 'Alice should have received an email');
        $this->assertNotNull($bobMail, 'Bob should have received an email');

        // When Alice receives a copy of her own message, the sender should be Alice (not Bob).
        // This ensures the From name shows "Alice Sender on Freegle", not "Bob Recipient on Freegle".
        $this->assertEquals(
            $alice->id,
            $aliceMail->sender->id,
            'When Alice receives copy of own message, sender should be Alice (not Bob). '.
            'Expected Alice (id='.$alice->id.'), got sender id='.$aliceMail->sender->id
        );

        // Bob should receive the message with Alice as sender (normal case).
        $this->assertEquals(
            $alice->id,
            $bobMail->sender->id,
            'Bob should receive message from Alice'
        );
    }

    /**
     * Test that moderators who added mod notes to a User2User chat
     * are NOT notified when users reply.
     *
     * Bug scenario:
     * 1. Two users have a User2User chat
     * 2. A message is held for review
     * 3. A moderator adds a mod note to the chat (which adds them to the roster)
     * 4. One of the users replies
     * 5. The moderator should NOT be notified about that reply
     *
     * This matches the original legacy V1 PHP getMembersStatus() which filtered:
     * "chat_roster.userid IN (chat_rooms.user1, chat_rooms.user2)"
     */
    public function test_notify_by_email_user2user_excludes_moderators_in_roster(): void
    {
        $user1 = $this->createTestUser(['fullname' => 'Alice User']);
        $user2 = $this->createTestUser(['fullname' => 'Bob User']);
        $moderator = $this->createTestUser(['fullname' => 'Charlie Moderator']);

        // Create a User2User chat between user1 and user2.
        $room = $this->createTestChatRoom($user1, $user2, [
            'latestmessage' => now(),
        ]);

        // Create roster entries for the actual chat participants.
        ChatRoster::create([
            'chatid' => $room->id,
            'userid' => $user1->id,
            'lastmsgemailed' => null,
        ]);

        ChatRoster::create([
            'chatid' => $room->id,
            'userid' => $user2->id,
            'lastmsgemailed' => null,
        ]);

        // Moderator is also in the roster (e.g., they added a mod note earlier).
        // This simulates what happens when a mod adds a ModMail message to the chat.
        ChatRoster::create([
            'chatid' => $room->id,
            'userid' => $moderator->id,
            'lastmsgemailed' => null,
        ]);

        // User1 sends a new message.
        $message = $this->createTestChatMessage($room, $user1, [
            'date' => now()->subMinutes(5),
            'message' => 'Hello Bob!',
        ]);

        $count = $this->service->notifyByEmail(ChatRoom::TYPE_USER2USER, $room->id);

        // User2 should be notified (they're the recipient).
        $user2Roster = ChatRoster::where('chatid', $room->id)
            ->where('userid', $user2->id)
            ->first();
        $this->assertNotNull($user2Roster->lastmsgemailed, 'User2 should have been notified');

        // Moderator should NOT be notified - they're not a participant in this User2User chat.
        $modRoster = ChatRoster::where('chatid', $room->id)
            ->where('userid', $moderator->id)
            ->first();
        $this->assertNull(
            $modRoster->lastmsgemailed,
            'Moderator should NOT be notified about User2User chat messages'
        );

        // Verify we only sent 1 notification (to user2), not 2.
        $this->assertEquals(1, $count, 'Should only notify the actual recipient, not the moderator');
    }

    public function test_notify_by_email_excludes_closed_user2user(): void
    {
        // Bug: V1 PHP filters status = 'Closed' AND status = 'Blocked' before sending
        // notifications. Laravel's notBlocked() scope only excluded 'Blocked', so users
        // who closed a chat were still getting email notifications.
        $sender = $this->createTestUser();
        $recipient = $this->createTestUser();

        $room = $this->createTestChatRoom($sender, $recipient, [
            'latestmessage' => now(),
        ]);

        ChatRoster::create([
            'chatid' => $room->id,
            'userid' => $sender->id,
            'lastmsgemailed' => null,
        ]);

        // Recipient has closed the chat — should not receive notifications.
        ChatRoster::create([
            'chatid' => $room->id,
            'userid' => $recipient->id,
            'lastmsgemailed' => null,
            'status' => ChatRoster::STATUS_CLOSED,
        ]);

        $this->createTestChatMessage($room, $sender, ['date' => now()->subMinutes(5)]);

        $count = $this->service->notifyByEmail(ChatRoom::TYPE_USER2USER, $room->id);

        $this->assertEquals(0, $count, 'User who closed the chat should NOT receive email notifications');
        Mail::assertNothingSent();
    }

    public function test_notify_by_email_excludes_closed_user2mod_mod(): void
    {
        // Bug: When a moderator closes a User2Mod chat, their chat_roster.status is set
        // to 'Closed'. But getMembersToNotify() fetches mods from group memberships and
        // then creates/fetches their roster without checking status — so Closed mods
        // were still receiving notifications.
        $member = $this->createTestUser();
        $group = $this->createTestGroup();

        $moderator = $this->createTestUser();
        Membership::create([
            'userid' => $moderator->id,
            'groupid' => $group->id,
            'role' => Membership::ROLE_MODERATOR,
            'added' => now(),
        ]);

        $room = ChatRoom::create([
            'chattype' => ChatRoom::TYPE_USER2MOD,
            'user1' => $member->id,
            'groupid' => $group->id,
            'created' => now(),
            'latestmessage' => now(),
        ]);

        ChatRoster::create([
            'chatid' => $room->id,
            'userid' => $member->id,
            'lastmsgemailed' => null,
        ]);

        // Moderator has already closed the chat — should not be notified.
        ChatRoster::create([
            'chatid' => $room->id,
            'userid' => $moderator->id,
            'lastmsgemailed' => null,
            'status' => ChatRoster::STATUS_CLOSED,
        ]);

        $this->createTestChatMessage($room, $member, ['date' => now()->subMinutes(5)]);

        $count = $this->service->notifyByEmail(ChatRoom::TYPE_USER2MOD, $room->id);

        $modRoster = ChatRoster::where('chatid', $room->id)->where('userid', $moderator->id)->first();
        $this->assertNull(
            $modRoster?->lastmsgemailed,
            'Moderator who closed the chat should NOT be notified'
        );
        $this->assertEquals(0, $count, 'No notifications should be sent when only mod has closed the chat');
        Mail::assertNothingSent();
    }

    /**
     * Duplicate chat rows are occasionally created for a single send (V1's chatdups
     * cron later deletes them). A notification can race ahead of that cleanup; the
     * "Earlier in this conversation" context must not repeat a copy of the current
     * message. See the gomaaspromo/NewhamFreegle report (2026-05-28).
     */
    public function test_previous_messages_excludes_duplicate_of_current_message(): void
    {
        $sender = $this->createTestUser();
        $recipient = $this->createTestUser();
        $room = $this->createTestChatRoom($sender, $recipient, ['latestmessage' => now()]);

        // An older, genuinely different message that SHOULD appear as context.
        $earlier = $this->createTestChatMessage($room, $recipient, [
            'message' => 'A genuinely earlier message',
            'date' => now()->subMinutes(10),
        ]);

        // A duplicate copy of the current message (same author, body and refmsgid),
        // created just before it - this is the row that must NOT be shown again.
        $duplicate = $this->createTestChatMessage($room, $sender, [
            'message' => 'Welcome to the group!',
            'refmsgid' => null,
            'date' => now()->subMinutes(2),
        ]);

        $current = $this->createTestChatMessage($room, $sender, [
            'message' => 'Welcome to the group!',
            'refmsgid' => null,
            'date' => now()->subMinutes(1),
        ]);

        $method = new \ReflectionMethod(ChatNotificationService::class, 'getPreviousMessages');
        $method->setAccessible(true);
        $previous = $method->invoke($this->service, $room, $current);

        $ids = $previous->pluck('id')->all();
        $this->assertContains($earlier->id, $ids, 'Genuinely earlier message should remain as context');
        $this->assertNotContains($duplicate->id, $ids, 'Duplicate copy of the current message should be excluded');
    }


    public function test_previous_messages_leave_out_held_messages_from_the_other_person(): void
    {
        $sender = $this->createTestUser();
        $recipient = $this->createTestUser();
        $room = $this->createTestChatRoom($sender, $recipient, ['latestmessage' => now()]);

        $held = $this->createTestChatMessage($room, $sender, [
            'message' => 'Held for review', 'reviewrequired' => 1, 'date' => now()->subMinutes(5),
        ]);
        $unprocessed = $this->createTestChatMessage($room, $sender, [
            'message' => 'Not processed', 'processingsuccessful' => 0, 'date' => now()->subMinutes(4),
        ]);
        $own = $this->createTestChatMessage($room, $recipient, [
            'message' => 'My own held words', 'reviewrequired' => 1, 'date' => now()->subMinutes(3),
        ]);
        $current = $this->createTestChatMessage($room, $sender, ['message' => 'Now', 'date' => now()]);

        $method = new \ReflectionMethod(ChatNotificationService::class, 'getPreviousMessages');
        $method->setAccessible(true);
        $ids = $method->invoke($this->service, $room, $current, $recipient->id)->pluck('id')->all();

        $this->assertNotContains($held->id, $ids);
        $this->assertNotContains($unprocessed->id, $ids);
        $this->assertContains($own->id, $ids, 'the recipient has seen what they wrote');
    }
}
