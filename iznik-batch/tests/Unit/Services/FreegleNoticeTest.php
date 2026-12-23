<?php

namespace Tests\Unit\Services;

use App\Mail\Chat\ChatNotification;
use App\Models\BackgroundTask;
use App\Models\ChatMessage;
use App\Models\ChatRoom;
use App\Models\Message;
use App\Models\Microaction;
use App\Models\User;
use App\Services\ChatNotificationService;
use App\Services\FirstReply\FreegleUserService;
use App\Services\PushNotificationService;
use App\Services\ReportResolutionService;
use App\Services\TakedownService;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Mail;
use Tests\TestCase;

/**
 * A notice Freegle sends a member (a post taken down or put back, a report answered, a
 * ChitChat post hidden) arrives as an ordinary new message from Freegle in their chat with
 * the volunteers: unread, pushed and mailed to them, and not sent on to the volunteers.
 */
class FreegleNoticeTest extends TestCase
{
    private User $moderator;

    protected function setUp(): void
    {
        parent::setUp();
        FreegleUserService::forget();
        Mail::fake();
        $this->moderator = $this->createTestUser(['systemrole' => User::SYSTEMROLE_MODERATOR]);
    }

    protected function tearDown(): void
    {
        FreegleUserService::forget();
        parent::tearDown();
    }

    private function freegleId(): int
    {
        return (int) app(FreegleUserService::class)->userId();
    }

    /** The notices sent to this member, newest last. */
    private function notices(User $member)
    {
        return ChatMessage::query()
            ->join('chat_rooms', 'chat_rooms.id', '=', 'chat_messages.chatid')
            ->where('chat_rooms.user1', $member->id)
            ->where('chat_rooms.chattype', ChatRoom::TYPE_USER2MOD)
            ->orderBy('chat_messages.id')
            ->get(['chat_messages.*']);
    }

    /** The Go chat list's unread count for this member in their chat with the volunteers. */
    private function unread(User $member): int
    {
        $room = ChatRoom::where('user1', $member->id)->where('chattype', ChatRoom::TYPE_USER2MOD)->first();
        $seen = (int) DB::table('chat_roster')->where('chatid', $room->id)->where('userid', $member->id)->value('lastmsgseen');

        return ChatMessage::where('chatid', $room->id)
            ->where('id', '>', $seen)
            ->where('userid', '!=', $member->id)
            ->where('processingsuccessful', 1)
            ->where('reviewrequired', 0)
            ->count();
    }

    private function mailsTo(User $user): int
    {
        return Mail::sent(ChatNotification::class)->filter(fn ($m) => $m->hasTo($user->email_preferred))->count();
    }

    private function ageNotices(User $member): void
    {
        foreach ($this->notices($member) as $notice) {
            DB::table('chat_messages')->where('id', $notice->id)->update(['date' => now()->subMinutes(5)]);
        }
    }

    public function test_a_takedown_notice_comes_from_freegle_and_is_unread_for_the_poster(): void
    {
        $poster = $this->createTestUser();
        $message = $this->createTestMessage($poster);

        app(TakedownService::class)->takeDown($message->id, 'This looks like spam.');

        $notice = $this->notices($poster)->last();
        $this->assertSame($this->freegleId(), (int) $notice->userid);
        $this->assertNotSame($poster->id, (int) $notice->userid);
        $this->assertSame(1, $this->unread($poster));
    }

    public function test_a_takedown_notice_is_pushed_to_the_poster_and_not_to_the_volunteers(): void
    {
        $poster = $this->createTestUser();
        $message = $this->createTestMessage($poster);

        app(TakedownService::class)->takeDown($message->id, 'This looks like spam.');

        $notice = $this->notices($poster)->last();
        $this->assertTrue(BackgroundTask::where('task_type', BackgroundTask::TASK_PUSH_NOTIFY_CHAT_MESSAGE)
            ->where('data->message_id', $notice->id)->exists(), 'a push is queued');

        $recipients = app(PushNotificationService::class)->getChatMessageRecipients($notice->id);
        $this->assertSame([$poster->id], $recipients['fd']);
        $this->assertSame([], $recipients['mt']);
    }

    public function test_a_takedown_notice_is_mailed_to_the_poster_and_not_to_the_volunteers(): void
    {
        $poster = $this->createTestUser();
        $message = $this->createTestMessage($poster);

        app(TakedownService::class)->takeDown($message->id, 'This looks like spam.');
        $this->ageNotices($poster);

        (new ChatNotificationService)->notifyByEmail(ChatRoom::TYPE_USER2MOD, $this->notices($poster)->last()->chatid);

        $this->assertSame(1, $this->mailsTo($poster));
        $this->assertSame(0, $this->mailsTo($this->moderator));
    }

    public function test_a_takedown_notice_is_mailed_to_a_trashnothing_member(): void
    {
        $poster = $this->createTestUser([
            'email_preferred' => 'notice'.uniqid().'@user.trashnothing.com',
            'tnuserid' => random_int(100000000, 999999999),
        ]);
        $message = $this->createTestMessage($poster);

        app(TakedownService::class)->takeDown($message->id, 'This looks like spam.');
        $this->ageNotices($poster);

        (new ChatNotificationService)->notifyByEmail(ChatRoom::TYPE_USER2MOD, $this->notices($poster)->last()->chatid);

        $this->assertSame(1, $this->mailsTo($poster));
        $this->assertSame(0, $this->mailsTo($this->moderator));
    }

    public function test_a_reply_to_the_notice_reaches_the_volunteers(): void
    {
        $poster = $this->createTestUser();
        $message = $this->createTestMessage($poster);
        app(TakedownService::class)->takeDown($message->id, 'This looks like spam.');
        $notice = $this->notices($poster)->last();
        DB::table('chat_roster')->where('chatid', $notice->chatid)->where('userid', $poster->id)
            ->update(['lastmsgemailed' => $notice->id, 'lastmsgseen' => $notice->id]);

        $reply = $this->createTestChatMessage(ChatRoom::find($notice->chatid), $poster, [
            'message' => 'It is not spam, it is a real sofa.',
            'date' => now()->subMinutes(5),
        ]);

        (new ChatNotificationService)->notifyByEmail(ChatRoom::TYPE_USER2MOD, $notice->chatid);

        $this->assertSame(1, $this->mailsTo($this->moderator));
        $this->assertContains($this->moderator->id, app(PushNotificationService::class)->getChatMessageRecipients($reply->id)['mt']);
    }

    public function test_a_reporter_is_told_from_freegle(): void
    {
        $poster = $this->createTestUser();
        $message = $this->createTestMessage($poster);
        $reporter1 = $this->createTestUser();
        $reporter2 = $this->createTestUser();
        $this->report($reporter1, $message->id);
        $this->report($reporter2, $message->id);

        app(ReportResolutionService::class)->resolvePending();

        $notice = $this->notices($reporter1)->last();
        $this->assertSame($this->freegleId(), (int) $notice->userid);
        $this->assertStringContainsString('taken down', $notice->message);
        $this->assertSame(1, $this->unread($reporter1));
    }

    private function report(User $reporter, int $msgid, ?\DateTimeInterface $when = null): void
    {
        Microaction::create([
            'actiontype' => 'CheckMessage',
            'userid' => $reporter->id,
            'msgid' => $msgid,
            'result' => 'Reject',
            'msgcategory' => 'ShouldntBeHere',
            'comments' => 'Reported via the website',
            'version' => 1,
            'score_negative' => 0,
            'timestamp' => $when ?? now(),
        ]);
    }

    // ---- tell_poster and tell_newsfeed_poster background tasks ----

    private function runTask(string $type, array $data): void
    {
        DB::table('background_tasks')->delete();
        DB::table('background_tasks')->insert([
            'task_type' => $type,
            'data' => json_encode($data),
            'created_at' => now(),
        ]);

        $this->artisan('queue:background-tasks', ['--max-iterations' => 1, '--sleep' => 0])->assertSuccessful();

        $this->assertSame(0, DB::table('background_tasks')->where('task_type', $type)->whereNull('processed_at')->count(),
            "{$type} was handled");
    }

    public function test_tell_poster_after_a_moderator_takes_a_post_down(): void
    {
        $poster = $this->createTestUser();
        $message = $this->createTestMessage($poster, ['deleted' => now()]);

        $this->runTask(BackgroundTask::TASK_TELL_POSTER, ['msgid' => $message->id, 'action' => 'TakeDown', 'reason' => 'Animals cannot be offered.']);

        $notice = $this->notices($poster)->last();
        $this->assertNotNull($notice);
        $this->assertSame($this->freegleId(), (int) $notice->userid);
        $this->assertStringContainsString('Animals cannot be offered.', $notice->message);
        $this->assertSame($message->id, (int) $notice->refmsgid);
    }

    public function test_tell_poster_after_a_moderator_restores_a_post(): void
    {
        $poster = $this->createTestUser();
        $message = $this->createTestMessage($poster);

        $this->runTask(BackgroundTask::TASK_TELL_POSTER, ['msgid' => $message->id, 'action' => 'Restore']);

        $notice = $this->notices($poster)->last();
        $this->assertNotNull($notice);
        $this->assertStringContainsString('back up', $notice->message);
    }

    public function test_tell_newsfeed_poster_tells_the_author_their_chitchat_post_was_hidden(): void
    {
        $author = $this->createTestUser();
        $srid = (int) config('freegle.srid', 3857);
        $id = DB::table('newsfeed')->insertGetId([
            'type' => 'Message',
            'userid' => $author->id,
            'message' => 'Selling my bike for 50 quid',
            'position' => DB::raw("ST_GeomFromText('POINT(0 0)', $srid)"),
            'hidden' => now(),
        ]);

        $this->runTask(BackgroundTask::TASK_TELL_NEWSFEED_POSTER, ['newsfeedid' => $id]);

        $notice = $this->notices($author)->last();
        $this->assertNotNull($notice);
        $this->assertSame($this->freegleId(), (int) $notice->userid);
        $this->assertStringContainsString('reported', $notice->message);
        $this->assertStringContainsString('Selling my bike', $notice->message);
    }

    // ---- reports that never reach quorum ----

    public function test_a_report_without_quorum_is_answered_once_after_seven_days(): void
    {
        $poster = $this->createTestUser();
        $message = $this->createTestMessage($poster);
        $reporter = $this->createTestUser();
        $this->report($reporter, $message->id, now()->subDays(ReportResolutionService::ANSWER_AFTER_DAYS - 1));

        app(ReportResolutionService::class)->resolvePending();
        $this->assertCount(0, $this->notices($reporter), 'not answered while it might still reach quorum');

        DB::table('microactions')->where('msgid', $message->id)->update(['timestamp' => now()->subDays(ReportResolutionService::ANSWER_AFTER_DAYS + 1)]);
        app(ReportResolutionService::class)->resolvePending();
        app(ReportResolutionService::class)->resolvePending();

        $notices = $this->notices($reporter);
        $this->assertCount(1, $notices);
        $this->assertStringContainsString('staying up', $notices->first()->message);
        $this->assertNull($message->fresh()->deleted);
    }

    public function test_reporters_are_told_once_when_a_moderator_puts_the_post_back(): void
    {
        $poster = $this->createTestUser();
        $message = $this->createTestMessage($poster);
        $reporter1 = $this->createTestUser();
        $reporter2 = $this->createTestUser();
        $this->report($reporter1, $message->id, now()->subMinute());
        $this->report($reporter2, $message->id, now()->subMinute());
        app(ReportResolutionService::class)->resolvePending();
        $this->assertNotNull($message->fresh()->deleted);

        app(TakedownService::class)->restore($message->id);
        app(ReportResolutionService::class)->resolvePending();
        app(ReportResolutionService::class)->resolvePending();

        $this->assertNull($message->fresh()->deleted, 'the reports that took it down are not counted again');
        $texts = $this->notices($reporter1)->pluck('message');
        $this->assertCount(2, $texts);
        $this->assertStringContainsString('taken down', $texts[0]);
        $this->assertStringContainsString('staying up', $texts[1]);
    }

    public function test_reports_older_than_the_window_are_not_read_again(): void
    {
        $poster = $this->createTestUser();
        $message = $this->createTestMessage($poster);
        $old = now()->subDays(ReportResolutionService::WINDOW_DAYS + 1);
        $this->report($this->createTestUser(), $message->id, $old);
        $this->report($this->createTestUser(), $message->id, $old);

        $resolved = app(ReportResolutionService::class)->resolvePending();

        $this->assertNotContains($message->id, $resolved);
        $this->assertNull($message->fresh()->deleted);
    }

    public function test_a_chitchat_post_a_volunteer_hid_does_not_blame_members(): void
    {
        $author = $this->createTestUser();
        $srid = (int) config('freegle.srid', 3857);
        $id = DB::table('newsfeed')->insertGetId([
            'type' => 'Message',
            'userid' => $author->id,
            'message' => 'A grumble',
            'position' => DB::raw("ST_GeomFromText('POINT(0 0)', $srid)"),
            'hidden' => now(),
        ]);

        $this->runTask(BackgroundTask::TASK_TELL_NEWSFEED_POSTER, ['newsfeedid' => $id, 'by' => 'volunteer']);

        $notice = $this->notices($author)->last();
        $this->assertStringContainsString('volunteer', $notice->message);
        $this->assertStringNotContainsString('members reported', $notice->message);
    }

    public function test_a_reporter_of_two_posts_with_the_same_subject_is_answered_about_each(): void
    {
        $reporter = $this->createTestUser();
        $old = now()->subDays(ReportResolutionService::ANSWER_AFTER_DAYS + 1);
        foreach ([1, 2] as $n) {
            $message = $this->createTestMessage($this->createTestUser(), ['subject' => 'OFFER: Sofa (Leeds)']);
            $this->report($reporter, $message->id, $old);
        }

        app(ReportResolutionService::class)->resolvePending();

        $this->assertCount(2, $this->notices($reporter));
    }

    public function test_an_edited_subject_does_not_answer_the_reporter_twice(): void
    {
        $reporter = $this->createTestUser();
        $message = $this->createTestMessage($this->createTestUser(), ['subject' => 'OFFER: Sofa (Leeds)']);
        $this->report($reporter, $message->id, now()->subDays(ReportResolutionService::ANSWER_AFTER_DAYS + 1));

        app(ReportResolutionService::class)->resolvePending();
        DB::table('messages')->where('id', $message->id)->update(['subject' => 'OFFER: Brown sofa (Leeds)']);
        app(ReportResolutionService::class)->resolvePending();

        $this->assertCount(1, $this->notices($reporter));
    }

    public function test_a_post_with_an_outcome_is_not_said_to_be_staying_up(): void
    {
        $reporter = $this->createTestUser();
        $message = $this->createTestMessage($this->createTestUser());
        DB::table('messages_outcomes')->insert(['msgid' => $message->id, 'outcome' => 'Taken', 'timestamp' => now()]);
        $this->report($reporter, $message->id, now()->subDays(ReportResolutionService::ANSWER_AFTER_DAYS + 1));

        app(ReportResolutionService::class)->resolvePending();

        $this->assertCount(0, $this->notices($reporter));
    }

    public function test_accounts_linked_in_a_chain_count_as_one_person_whatever_the_order(): void
    {
        $a = $this->createTestUser();
        $b = $this->createTestUser();
        $c = $this->createTestUser();
        DB::table('users_related')->insert([['user1' => $a->id, 'user2' => $b->id], ['user1' => $b->id, 'user2' => $c->id]]);
        $method = new \ReflectionMethod(ReportResolutionService::class, 'distinctPeople');

        foreach ([[$a, $c, $b], [$a, $b, $c], [$c, $a, $b]] as $order) {
            $ids = collect(array_map(fn ($u) => $u->id, $order));
            $this->assertSame(1, $method->invoke(app(ReportResolutionService::class), $ids));
        }
    }
}
