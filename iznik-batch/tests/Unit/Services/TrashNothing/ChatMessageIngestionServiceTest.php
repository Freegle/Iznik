<?php

namespace Tests\Unit\Services\TrashNothing;

use App\Models\ChatMessage;
use App\Models\ChatMessageTn;
use App\Models\ChatRoom;
use App\Models\Membership;
use App\Models\User;
use App\Services\Mail\Incoming\RoutingResult;
use App\Services\TrashNothing\Ingestion\ChatIngestPlan;
use App\Services\TrashNothing\Ingestion\ChatMessageIngestionService;
use App\Services\LokiService;
use App\Services\TrashNothing\Ingestion\TnChatMessage;
use App\Services\TrashNothing\Ingestion\TnUserProvisioner;
use App\Services\TrashNothing\Sync\TrashNothingRateLimiter;
use Illuminate\Http\Client\Request;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Http;
use Tests\TestCase;

/**
 * ChatMessageIngestionService::plan(): one test per row of section 1 of
 * plans/2026-11-12-tn-api-chat-ingestion.md and per reason a record is not written.
 */
class ChatMessageIngestionServiceTest extends TestCase
{
    private ChatMessageIngestionService $service;

    /**
     * TN's public API answer per TN user id, [status, body]; any other id is not found. ONE
     * Http::fake reads this, because fakes merge and the first registered stub wins.
     *
     * @var array<int, array{int, mixed}>
     */
    private array $tnUsers = [];

    protected function setUp(): void
    {
        parent::setUp();

        Http::fake(function (Request $request) {
            if (!preg_match('#/users/(\d+)#', $request->url(), $m)) {
                return Http::response('not found', 404);
            }
            [$status, $body] = $this->tnUsers[(int) $m[1]] ?? [404, 'User does not exist.'];

            return Http::response(is_array($body) ? json_encode($body) : $body, $status,
                ['Content-Type' => is_array($body) ? 'application/json' : 'text/html']);
        });

        $this->service = $this->service();
    }

    /** The service, with a provisioner as the syncer makes it: a dry run when the service is one. */
    private function service(bool $dryRun = false): ChatMessageIngestionService
    {
        return new ChatMessageIngestionService(dryRun: $dryRun, userProvisioner: new TnUserProvisioner(
            dryRun: $dryRun,
            localTesting: false,
            publicApiKey: 'test-public-key',
            loki: app(LokiService::class),
            rateLimiter: new TrashNothingRateLimiter(0),
        ));
    }

    /** A TN member no Freegle account holds, whom TN's public API knows. */
    private function memberOnlyTnKnows(): array
    {
        $tnUserId = random_int(900_000_000, 999_999_999);
        $username = 'chatter' . random_int(100000, 999999);
        $this->tnUsers[$tnUserId] = [200, [
            'user_id' => (string) $tnUserId, 'username' => $username, 'country' => 'GB', 'profile_image' => null,
            'member_since' => '2020-01-01T00:00:00Z', 'firstname' => null, 'lastname' => null,
            'reply_time' => null, 'feedback' => null, 'about_me' => null,
        ]];

        return [$tnUserId, $username];
    }

    private function tnUser(array $attributes = []): User
    {
        return $this->createTestUser(array_merge(['tnuserid' => random_int(50_000_000, 99_999_999)], $attributes));
    }

    private function record(array $fields): TnChatMessage
    {
        return TnChatMessage::fromArray(array_merge([
            'tn_chat_message_id' => random_int(10_000_000, 99_999_999),
            'date' => '2026-11-17T10:00:00',
            'content' => 'Yes please, I could collect tomorrow evening.',
            'from_tn_username' => 'testmember',
            'photos' => null,
        ], $fields));
    }

    /** The Reply-To of our chat notification, which TN mails a reply in a chat to (row 1). */
    private function notify(int $chatId, int $userId = 1): string
    {
        return "notify-{$chatId}-{$userId}@" . config('freegle.mail.user_domain');
    }

    /** A Freegle member's own address, which TN mails a direct message to (rows 2 and 3). */
    private function member(int $userId): string
    {
        return "member-{$userId}@" . config('freegle.mail.user_domain');
    }

    /** A community's volunteers address (rows 4 and 5). */
    private function volunteers(int $groupId): string
    {
        $nameshort = DB::table('groups')->where('id', $groupId)->value('nameshort') ?? 'NoSuchCommunity';

        return "{$nameshort}-volunteers@" . config('freegle.mail.group_domain');
    }

    public function test_chat_reply_writes_a_default_message_from_the_account_holding_the_tn_id(): void
    {
        $poster = $this->createTestUser();
        $member = $this->tnUser();
        $chat = $this->createTestChatRoom($poster, $member);

        $plan = $this->service->plan($this->record([
            'from_tn_user_id' => $member->tnuserid,
            'to_email' => $this->notify($chat->id),
            'fd_message_id' => 12345,
        ]));

        $this->assertSame(ChatIngestPlan::RESULT_WRITE, $plan->result);
        $this->assertSame(RoutingResult::TO_USER, $plan->outcome);
        $this->assertSame($chat->id, $plan->chatId);
        $this->assertSame($member->id, $plan->senderId);
        $this->assertSame(ChatMessage::TYPE_DEFAULT, $plan->messageType);
        // As the email path: a chat reply carries no refmsgid, even when TN names the post.
        $this->assertNull($plan->refmsgid);
        $this->assertFalse($plan->reviewRequired);
        $this->assertTrue($plan->touchLastAccess);
        $this->assertSame($chat->id, $plan->trackChatId);
        $this->assertSame(['user_id' => $member->id, 'chat_id' => $chat->id], $plan->context);
        $this->assertSame('Yes please, I could collect tomorrow evening.', $plan->text);
    }

    public function test_chat_reply_follows_a_merged_room_redirect_and_reports_the_named_chat(): void
    {
        $poster = $this->createTestUser();
        $member = $this->tnUser();
        $chat = $this->createTestChatRoom($poster, $member);
        $oldId = $chat->id + 1_000_000;
        DB::table('chat_room_redirects')->insert(['old_id' => $oldId, 'new_id' => $chat->id]);

        $plan = $this->service->plan($this->record([
            'from_tn_user_id' => $member->tnuserid, 'to_email' => $this->notify($oldId),
        ]));

        $this->assertSame($chat->id, $plan->chatId);
        $this->assertSame($oldId, $plan->context['chat_id']);
        $this->assertSame($oldId, $plan->trackChatId);
    }

    public function test_chat_reply_to_a_missing_chat_is_dropped_with_the_email_paths_reason(): void
    {
        $member = $this->tnUser();

        $plan = $this->service->plan($this->record([
            'from_tn_user_id' => $member->tnuserid, 'to_email' => $this->notify(999_999_999),
        ]));

        $this->assertSame(ChatIngestPlan::RESULT_DROPPED, $plan->result);
        $this->assertSame(RoutingResult::DROPPED, $plan->outcome);
        $this->assertSame('Reply to non-existent chat', $plan->reason());
    }

    public function test_chat_reply_from_an_unknown_tn_id_is_skipped_not_filed_on_the_named_account(): void
    {
        $poster = $this->createTestUser();
        // A shared account: it holds another member's TN id, and TN names it for this one.
        $shared = $this->tnUser();
        $chat = $this->createTestChatRoom($poster, $shared);

        $plan = $this->service->plan($this->record([
            'from_tn_user_id' => $shared->tnuserid + 1,
            'from_fd_user_id' => $shared->id,
            'to_email' => $this->notify($chat->id),
        ]));

        $this->assertSame(ChatIngestPlan::RESULT_SKIPPED, $plan->result);
        $this->assertSame('tn-sender-unknown', $plan->reason());
    }

    /**
     * The account TN names in from_fd_user_id is never the sender (conventions: only a TN user id says
     * who a TN member is). TN is asked, the member gets an account of their own, and that account is
     * in none of the old one's chats, so the reply is skipped. Nothing links the two.
     */
    public function test_chat_reply_never_uses_the_named_account_when_it_holds_no_tn_id(): void
    {
        $poster = $this->createTestUser();
        $member = $this->createTestUser();
        $chat = $this->createTestChatRoom($poster, $member);
        [$tnUserId] = $this->memberOnlyTnKnows();

        $plan = $this->service->plan($this->record([
            'from_tn_user_id' => $tnUserId, 'from_fd_user_id' => $member->id, 'to_email' => $this->notify($chat->id),
        ]));

        $this->assertSame(ChatIngestPlan::RESULT_SKIPPED, $plan->result);
        $this->assertSame('tn-sender-not-in-chat', $plan->reason());
        $made = User::where('tnuserid', $tnUserId)->first();
        $this->assertNotNull($made);
        $this->assertNotSame($member->id, $made->id);
        $this->assertSame($made->id, $plan->context['user_id']);
        $this->assertSame('created', $plan->context['tn_lookup']);
        $this->assertNull($member->fresh()->tnuserid);
    }

    public function test_a_sender_no_account_holds_gets_an_account_from_tn_and_sends_the_message(): void
    {
        $poster = $this->createTestUser();
        [$tnUserId, $username] = $this->memberOnlyTnKnows();

        $plan = $this->service->plan($this->record([
            'from_tn_user_id' => $tnUserId, 'to_email' => $this->member($poster->id), 'subject' => 'Hello',
        ]));

        $made = User::where('tnuserid', $tnUserId)->first();
        $this->assertNotNull($made);
        $this->assertSame(User::tnEmailForUsername($username), $made->emails()->value('email'));
        $this->assertSame(ChatIngestPlan::RESULT_WRITE, $plan->result);
        $this->assertSame($made->id, $plan->senderId);
        $this->assertSame('created', $plan->context['tn_lookup']);
        Http::assertSent(fn (Request $request) => str_contains($request->url(), "/users/{$tnUserId}"));

        // Asked again, the account holding the id is the sender and TN is not asked.
        $again = $this->service->plan($this->record([
            'from_tn_user_id' => $tnUserId, 'to_email' => $this->member($poster->id), 'subject' => 'Hello',
        ]));
        $this->assertSame($made->id, $again->senderId);
        $this->assertArrayNotHasKey('tn_lookup', $again->context);
        $this->assertSame(1, User::where('tnuserid', $tnUserId)->count());
    }

    /** Read-only (the feed before the cutover, the parity check): TN is asked, nothing is written. */
    public function test_a_dry_run_asks_tn_about_the_sender_and_makes_no_account(): void
    {
        $group = $this->createTestGroup();
        $poster = $this->createTestUser();
        $chat = $this->createTestChatRoom($poster, $this->createTestUser());
        [$tnUserId] = $this->memberOnlyTnKnows();
        $dry = $this->service(dryRun: true);
        $users = DB::table('users')->count();
        $emails = DB::table('users_emails')->count();

        $direct = $dry->plan($this->record(['from_tn_user_id' => $tnUserId, 'to_email' => $this->member($poster->id), 'subject' => 'Hello']));
        $volunteers = $dry->plan($this->record(['from_tn_user_id' => $tnUserId, 'to_email' => $this->volunteers($group->id)]));
        $reply = $dry->plan($this->record(['from_tn_user_id' => $tnUserId, 'to_email' => $this->notify($chat->id)]));

        Http::assertSent(fn (Request $request) => str_contains($request->url(), "/users/{$tnUserId}"));
        $this->assertSame([$users, $emails], [DB::table('users')->count(), DB::table('users_emails')->count()]);
        $this->assertSame(0, User::where('tnuserid', $tnUserId)->count());

        // What it would do, with the account it would make.
        foreach ([$direct, $volunteers] as $plan) {
            $this->assertSame(ChatIngestPlan::RESULT_WRITE, $plan->result);
            $this->assertNull($plan->senderId);
            $this->assertNull($plan->chatId);
            $this->assertSame('would-create', $plan->context['tn_lookup']);
        }
        $this->assertSame('tn-sender-not-in-chat', $reply->reason());
        $this->assertSame('would-create', $reply->context['tn_lookup']);
    }

    public function test_tn_not_knowing_the_sender_is_final_and_tn_not_answering_is_not(): void
    {
        $poster = $this->createTestUser();
        $unknown = random_int(900_000_000, 999_999_999);
        $down = $unknown + 1;
        $this->tnUsers[$down] = [503, 'Service Unavailable'];

        $final = $this->service->plan($this->record(['from_tn_user_id' => $unknown, 'to_email' => $this->member($poster->id)]));
        $transient = $this->service->plan($this->record(['from_tn_user_id' => $down, 'to_email' => $this->member($poster->id)]));

        $this->assertSame(ChatIngestPlan::RESULT_SKIPPED, $final->result);
        $this->assertSame('tn-sender-unknown', $final->reason());
        $this->assertSame(TnUserProvisioner::REASON_NOT_FOUND, $final->context['tn_lookup']);
        $this->assertSame('tn-sender-lookup-failed', $transient->reason());
        $this->assertSame(TnUserProvisioner::REASON_LOOKUP_FAILED, $transient->context['tn_lookup']);
        $this->assertSame(0, User::whereIn('tnuserid', [$unknown, $down])->count());
    }
    /** With no TN id to compare, the account TN names could be another member's that shares it. */
    public function test_chat_reply_with_no_tn_id_is_skipped_not_filed_on_the_named_account(): void
    {
        $poster = $this->createTestUser();
        $shared = $this->tnUser();
        $chat = $this->createTestChatRoom($poster, $shared);

        foreach ([0, null] as $tnId) {
            $plan = $this->service->plan($this->record([
                'from_tn_user_id' => $tnId, 'from_fd_user_id' => $shared->id, 'to_email' => $this->notify($chat->id),
            ]));

            $this->assertSame(ChatIngestPlan::RESULT_SKIPPED, $plan->result);
            $this->assertSame('tn-sender-unknown', $plan->reason());
        }
    }

    public function test_chat_reply_from_someone_not_in_the_chat_is_skipped(): void
    {
        $chat = $this->createTestChatRoom($this->createTestUser(), $this->createTestUser());
        $stranger = $this->tnUser();

        $plan = $this->service->plan($this->record([
            'from_tn_user_id' => $stranger->tnuserid, 'to_email' => $this->notify($chat->id),
        ]));

        $this->assertSame(ChatIngestPlan::RESULT_SKIPPED, $plan->result);
        $this->assertSame('tn-sender-not-in-chat', $plan->reason());
    }

    public function test_a_record_with_no_address_is_skipped_until_tn_sends_one(): void
    {
        $plan = $this->service->plan($this->record(['from_tn_user_id' => 1, 'to_fd_user_id' => 2, 'fd_message_id' => 3]));

        $this->assertNull($plan->record->kind);
        $this->assertSame(ChatIngestPlan::RESULT_SKIPPED, $plan->result);
        $this->assertSame('tn-no-address', $plan->reason());
    }

    public function test_an_address_the_email_path_hands_to_no_chat_handler_is_skipped_with_what_it_was(): void
    {
        $plan = $this->service->plan($this->record(['from_tn_user_id' => 1, 'to_email' => config('freegle.mail.noreply_addr')]));

        $this->assertSame(ChatIngestPlan::RESULT_SKIPPED, $plan->result);
        $this->assertSame('tn-address-not-carried', $plan->reason());
        $this->assertSame('not-carried:digest-reply', $plan->context['address']);
    }

    public function test_reply_after_a_held_message_is_held_unless_read_as_of_before_it(): void
    {
        $poster = $this->createTestUser();
        $member = $this->tnUser();
        $chat = $this->createTestChatRoom($poster, $member);
        $earlier = $this->createTestChatMessage($chat, $poster);
        $held = $this->createTestChatMessage($chat, $poster, ['reviewrequired' => 1]);
        $record = $this->record(['from_tn_user_id' => $member->tnuserid, 'to_email' => $this->notify($chat->id)]);

        $now = $this->service->plan($record);
        $this->assertTrue($now->reviewRequired);
        $this->assertSame('Last', $now->reportReason);

        // As the message stood when its email copy arrived, just after $earlier.
        $then = $this->service->plan($record, $held->id);
        $this->assertFalse($then->reviewRequired);
        $this->assertTrue($earlier->id < $held->id);
    }

    private const TN_AUTOMATED = "I will be away until Friday.\n\n[Note: This is an automated response from trashnothing.com on behalf of the post author]";

    public function test_an_automated_response_in_a_recently_active_chat_is_dropped_and_in_an_older_one_left_to_email(): void
    {
        $poster = $this->createTestUser();
        $member = $this->tnUser();
        $chat = $this->createTestChatRoom($poster, $member);
        $record = $this->record([
            'from_tn_user_id' => $member->tnuserid, 'to_email' => $this->notify($chat->id), 'content' => self::TN_AUTOMATED,
        ]);

        $chat->update(['latestmessage' => now()->subHours(4)]);
        $recent = $this->service->plan($record);
        $this->assertSame(ChatIngestPlan::RESULT_DROPPED, $recent->result);
        $this->assertSame('Auto-reply to chat notification', $recent->reason());

        // A late reply is usually a person's, so the email path keeps it. The gate leaves every reply
        // that reads as automated to the email path, so this path must not write it as well.
        $chat->update(['latestmessage' => now()->subHours(6)]);
        $quiet = $this->service->plan($record);
        $this->assertSame(ChatIngestPlan::RESULT_SKIPPED, $quiet->result);
        $this->assertSame(ChatMessageIngestionService::REASON_AUTO_REPLY_LEFT_TO_EMAIL, $quiet->reason());
    }

    public function test_an_automated_response_is_judged_as_of_when_the_email_copy_arrived(): void
    {
        $poster = $this->createTestUser();
        $member = $this->tnUser();
        $chat = $this->createTestChatRoom($poster, $member);
        $this->createTestChatMessage($chat, $poster, ['date' => now()->subDays(2)->subHour()]);
        $copy = $this->createTestChatMessage($chat, $member, ['date' => now()->subDays(2)]);
        $chat->update(['latestmessage' => now()->subDays(2)]);
        $record = $this->record([
            'from_tn_user_id' => $member->tnuserid, 'to_email' => $this->notify($chat->id), 'content' => self::TN_AUTOMATED,
        ]);

        $this->assertSame('Auto-reply to chat notification', $this->service->plan($record, $copy->id)->reason());
        $this->assertSame(ChatMessageIngestionService::REASON_AUTO_REPLY_LEFT_TO_EMAIL, $this->service->plan($record)->reason());
    }

    public function test_an_automated_response_to_a_member_or_the_volunteers_is_dropped_as_route_drops_it(): void
    {
        $group = $this->createTestGroup();
        $poster = $this->createTestUser();
        $post = $this->createTestMessage($poster, $group);
        $member = $this->tnUser();

        $direct = $this->service->plan($this->record([
            'from_tn_user_id' => $member->tnuserid, 'fd_message_id' => $post->id,
            'to_email' => $this->member($poster->id), 'content' => self::TN_AUTOMATED,
        ]));
        $volunteers = $this->service->plan($this->record([
            'from_tn_user_id' => $member->tnuserid, 'to_email' => $this->volunteers($group->id),
            'subject' => 'Out of Office', 'content' => 'Back soon.',
        ]));

        $this->assertSame('Auto-reply (OOO, vacation, etc.)', $direct->reason());
        $this->assertSame('Auto-reply (OOO, vacation, etc.)', $volunteers->reason());
        $this->assertSame(RoutingResult::DROPPED, $volunteers->outcome);
    }

    public function test_review_check_holds_text_mentioning_money(): void
    {
        $poster = $this->createTestUser();
        $member = $this->tnUser();
        $chat = $this->createTestChatRoom($poster, $member);

        $plan = $this->service->plan($this->record([
            'from_tn_user_id' => $member->tnuserid, 'to_email' => $this->notify($chat->id),
            'content' => 'I can give you £20 for it if you like.',
        ]));

        $this->assertTrue($plan->reviewRequired);
        $this->assertSame('Money', $plan->reportReason);
    }

    public function test_post_reply_is_interested_with_refmsgid_and_creates_the_chat_later(): void
    {
        $group = $this->createTestGroup();
        $poster = $this->createTestUser();
        $post = $this->createTestMessage($poster, $group);
        $member = $this->tnUser();

        $plan = $this->service->plan($this->record([
            'from_tn_user_id' => $member->tnuserid,
            'fd_message_id' => $post->id,
            'to_email' => $this->member($poster->id),
            'subject' => 'Re: ' . $post->subject,
        ]));

        $this->assertSame(ChatIngestPlan::RESULT_WRITE, $plan->result);
        $this->assertSame(ChatMessage::TYPE_INTERESTED, $plan->messageType);
        $this->assertSame($post->id, $plan->refmsgid);
        $this->assertSame($poster->id, $plan->recipientId);
        $this->assertNull($plan->chatId);
        $this->assertSame(ChatRoom::TYPE_USER2USER, $plan->chatType);
        $this->assertFalse($plan->touchLastAccess);
        // The subject stays off a reply tied to a post.
        $this->assertStringNotContainsString('Re:', $plan->text);
    }

    public function test_post_reply_to_an_address_merged_away_goes_to_the_account_holding_it_now(): void
    {
        $group = $this->createTestGroup();
        $poster = $this->createTestUser();
        $post = $this->createTestMessage($poster, $group);
        $member = $this->tnUser();
        // A merge leaves the old account's address on the survivor, as findUserByEmail() follows it.
        $old = $this->member(999_999_998);
        DB::table('users_emails')->insert(['userid' => $poster->id, 'email' => $old, 'canon' => $old, 'added' => now()]);

        $plan = $this->service->plan($this->record([
            'from_tn_user_id' => $member->tnuserid, 'fd_message_id' => $post->id, 'to_email' => $old,
        ]));

        $this->assertSame(ChatIngestPlan::RESULT_WRITE, $plan->result);
        $this->assertSame($poster->id, $plan->recipientId);
    }

    public function test_post_reply_finds_an_existing_chat_in_either_user_order(): void
    {
        $group = $this->createTestGroup();
        $poster = $this->createTestUser();
        $post = $this->createTestMessage($poster, $group);
        $member = $this->tnUser();
        $chat = $this->createTestChatRoom($member, $poster);

        $plan = $this->service->plan($this->record([
            'from_tn_user_id' => $member->tnuserid, 'fd_message_id' => $post->id,
            'to_email' => $this->member($poster->id),
        ]));

        $this->assertSame($chat->id, $plan->chatId);
        $this->assertSame($chat->id, $plan->context['chat_id']);
        $this->assertSame($poster->id, $plan->context['to_user_id']);
    }

    public function test_message_not_about_a_post_is_default_with_the_subject_in_front(): void
    {
        $recipient = $this->createTestUser();
        $member = $this->tnUser();

        $plan = $this->service->plan($this->record([
            'from_tn_user_id' => $member->tnuserid,
            'to_email' => $this->member($recipient->id), 'subject' => 'About your bookcase',
            'content' => 'Do you still have the bookcase?',
        ]));

        $this->assertSame(ChatMessage::TYPE_DEFAULT, $plan->messageType);
        $this->assertNull($plan->refmsgid);
        $this->assertSame("About your bookcase\r\n\r\nDo you still have the bookcase?", $plan->text);
    }

    /** In the shape of the first record TN sent whole, 9 December 2026. */
    public function test_photos_are_stored_as_links_after_the_text(): void
    {
        $recipient = $this->createTestUser();
        $member = $this->tnUser();
        $url = 'https://trashnothing.com/img/2026-12-09/AbCdEfG-hIjKlMn-sofa';
        $fields = [
            'from_tn_user_id' => $member->tnuserid, 'to_email' => $this->member($recipient->id),
            'subject' => 'Sofa (Town AB1)', 'content' => 'Here it is', 'photos' => ["$url.1200x785.jpg", "$url.800x600.jpg"],
        ];

        $plan = $this->service->plan($this->record($fields));
        $this->assertSame(ChatIngestPlan::RESULT_WRITE, $plan->result);
        $this->assertSame("Sofa (Town AB1)\r\n\r\nHere it is\r\n\r\n$url.1200x785.jpg\n$url.800x600.jpg", $plan->text);

        // A photo with nothing written is still a message.
        $alone = $this->service->plan($this->record(['content' => '', 'subject' => null, 'photos' => ["$url.1200x785.jpg"]] + $fields));
        $this->assertSame("$url.1200x785.jpg", $alone->text);
    }

    /** In the shape of TN's record 58629582, 9 December 2026. */
    public function test_a_chat_reply_of_photos_alone_is_written_as_a_link_to_each(): void
    {
        $poster = $this->createTestUser();
        $member = $this->tnUser();
        $chat = $this->createTestChatRoom($poster, $member);
        DB::table('spam_whitelist_links')->updateOrInsert(['domain' => 'trashnothing.com'], ['count' => 3]);
        $photos = [
            'https://trashnothing.com/img/2026-12-09/AbCdEfG-hIjKlMn-azul.1200x785.jpg',
            'https://trashnothing.com/img/2026-12-09/4OpQrSt-uVwXyZa-SunriseMeadows.1200x800.jpg',
        ];

        $plan = $this->service->apply($this->service->plan($this->record([
            'from_tn_user_id' => $member->tnuserid, 'from_fd_user_id' => $member->id, 'to_fd_user_id' => $poster->id,
            'to_email' => $this->notify($chat->id, $member->id), 'subject' => 'TN test (Town AB1)',
            'content' => '', 'photos' => $photos, 'fd_message_id' => null,
        ])));

        $this->assertSame(ChatIngestPlan::RESULT_WRITTEN, $plan->result);
        $message = ChatMessage::where('chatid', $chat->id)->sole();
        // A reply in a chat has no subject in front, unlike a message to a member about no post.
        $this->assertSame(implode("\n", $photos), $message->message);
        $this->assertSame(ChatMessage::TYPE_DEFAULT, $message->type);
        $this->assertSame(0, (int) $message->reviewrequired);
    }

    public function test_the_review_check_reads_the_photo_links(): void
    {
        $recipient = $this->createTestUser();
        $member = $this->tnUser();
        $record = $this->record([
            'from_tn_user_id' => $member->tnuserid, 'to_email' => $this->member($recipient->id),
            'photos' => ['https://trashnothing.com/img/2026-12-09/AbCdEfG-hIjKlMn-sofa.1200x785.jpg'],
        ]);

        // As for a link in TN's mail: held unless the domain is on the list of trusted ones.
        DB::table('spam_whitelist_links')->where('domain', 'LIKE', 'trashnothing.com%')->delete();
        $this->assertTrue($this->service->plan($record)->reviewRequired);

        DB::table('spam_whitelist_links')->insert(['domain' => 'trashnothing.com', 'count' => 3]);
        $this->assertFalse($this->service->plan($record)->reviewRequired);
    }

    public function test_direct_message_drops(): void
    {
        $member = $this->tnUser();

        $self = $this->service->plan($this->record([
            'from_tn_user_id' => $member->tnuserid, 'to_email' => $this->member($member->id),
        ]));
        $this->assertSame('Direct mail to self', $self->reason());

        $unknown = $this->service->plan($this->record([
            'from_tn_user_id' => $member->tnuserid, 'to_email' => $this->member(999_999_999),
        ]));
        $this->assertSame('Direct mail to unknown user address', $unknown->reason());

        DB::table('spam_users')->insert(['userid' => $member->id, 'collection' => 'Spammer', 'reason' => 'test']);
        $spammer = $this->service->plan($this->record([
            'from_tn_user_id' => $member->tnuserid, 'to_email' => $this->member($this->createTestUser()->id),
        ]));
        $this->assertSame('Known spammer', $spammer->reason());
    }

    public function test_volunteers_message_goes_to_the_user2mod_chat(): void
    {
        $group = $this->createTestGroup();
        $member = $this->tnUser();

        $new = $this->service->plan($this->record([
            'from_tn_user_id' => $member->tnuserid, 'to_email' => $this->volunteers($group->id),
            'subject' => 'A question', 'content' => 'How do I change my community?',
        ]));

        $this->assertSame(RoutingResult::TO_VOLUNTEERS, $new->outcome);
        $this->assertNull($new->chatId);
        $this->assertSame(ChatRoom::TYPE_USER2MOD, $new->chatType);
        $this->assertSame($group->id, $new->groupId);
        $this->assertSame($group->nameshort, $new->context['group_name']);
        $this->assertTrue($new->touchLastAccess);
        $this->assertSame('How do I change my community?', $new->text);

        $chat = ChatRoom::create(['chattype' => ChatRoom::TYPE_USER2MOD, 'user1' => $member->id, 'groupid' => $group->id]);
        $existing = $this->service->plan($this->record([
            'from_tn_user_id' => $member->tnuserid, 'to_email' => $this->volunteers($group->id),
        ]));
        $this->assertSame($chat->id, $existing->chatId);
    }

    public function test_a_report_keeps_its_transcript_and_a_volunteers_message_does_not(): void
    {
        $group = $this->createTestGroup();
        $member = $this->tnUser();
        $text = "This member is asking for money.\n> I want £50 first\n> or no deal";

        $report = $this->service->plan($this->record([
            'from_tn_user_id' => $member->tnuserid, 'to_email' => $this->volunteers($group->id),
            'subject' => 'Reporting member "x"', 'content' => $text,
        ]));
        $volunteers = $this->service->plan($this->record([
            'from_tn_user_id' => $member->tnuserid, 'to_email' => $this->volunteers($group->id),
            'subject' => 'Help', 'content' => $text,
        ]));

        $this->assertSame($text, $report->text);
        $this->assertSame('This member is asking for money.', $volunteers->text);
    }

    public function test_a_report_has_tracked_links_taken_out(): void
    {
        $group = $this->createTestGroup();
        $member = $this->tnUser();
        $apiHost = parse_url(config('freegle.api.base_url'), PHP_URL_HOST);
        $userHost = parse_url(config('freegle.sites.user'), PHP_URL_HOST);
        $text = "See https://{$apiHost}/e/d/abc123 and https://{$userHost}/one-click-unsubscribe/99/key123 here";

        $report = $this->service->plan($this->record([
            'from_tn_user_id' => $member->tnuserid, 'to_email' => $this->volunteers($group->id),
            'subject' => 'Reporting member "x"', 'content' => $text,
        ]));

        $this->assertStringContainsString('See', $report->text);
        $this->assertStringNotContainsString('/e/d/', $report->text);
        $this->assertStringNotContainsString('one-click-unsubscribe', $report->text);
    }

    public function test_volunteers_drops(): void
    {
        $member = $this->tnUser();
        $group = $this->createTestGroup();

        $this->assertSame('Volunteers message to unknown group', $this->service->plan($this->record([
            'from_tn_user_id' => $member->tnuserid, 'to_email' => $this->volunteers(999_999_999),
        ]))->reason());

        $this->assertSame('tn-sender-unknown', $this->service->plan($this->record([
            'from_tn_user_id' => 77_000_001, 'to_email' => $this->volunteers($group->id),
        ]))->reason());

        $member->update(['deleted' => now()]);
        $this->assertSame('Volunteers message from deleted user', $this->service->plan($this->record([
            'from_tn_user_id' => $member->tnuserid, 'to_email' => $this->volunteers($group->id),
        ]))->reason());
    }

    public function test_a_record_already_written_is_a_duplicate(): void
    {
        $poster = $this->createTestUser();
        $member = $this->tnUser();
        $chat = $this->createTestChatRoom($poster, $member);
        $msg = $this->createTestChatMessage($chat, $member);
        $record = $this->record(['from_tn_user_id' => $member->tnuserid, 'to_email' => $this->notify($chat->id)]);
        ChatMessageTn::create(['chatmsgid' => $msg->id, 'tnmessageid' => $record->id]);

        $plan = $this->service->plan($record);

        $this->assertSame(ChatIngestPlan::RESULT_DUPLICATE, $plan->result);
        $this->assertSame('duplicate', $plan->reason());
    }

    public function test_plan_writes_nothing(): void
    {
        $group = $this->createTestGroup();
        $poster = $this->createTestUser();
        $post = $this->createTestMessage($poster, $group);
        $member = $this->tnUser();
        $before = [DB::table('chat_rooms')->count(), DB::table('chat_messages')->count(), DB::table('chat_roster')->count()];

        $this->service->plan($this->record(['from_tn_user_id' => $member->tnuserid, 'fd_message_id' => $post->id, 'to_email' => $this->member($poster->id)]));
        $this->service->plan($this->record(['from_tn_user_id' => $member->tnuserid, 'to_email' => $this->volunteers($group->id)]));

        $this->assertSame($before, [DB::table('chat_rooms')->count(), DB::table('chat_messages')->count(), DB::table('chat_roster')->count()]);
    }

    public function test_record_needs_an_id(): void
    {
        $this->expectException(\InvalidArgumentException::class);
        TnChatMessage::fromArray(['from_tn_user_id' => 1, 'content' => 'x']);
    }

    public function test_record_reads_tns_fields(): void
    {
        $record = TnChatMessage::fromArray([
            'tn_chat_message_id' => 58506390, 'date' => '2026-11-30T15:39:26', 'from_tn_user_id' => 9048746,
            'from_fd_user_id' => null, 'from_tn_username' => 'someone', 'to_fd_user_id' => 41708916,
            'subject' => 'Re: OFFER: Sofa', 'content' => 'Hello', 'photos' => null, 'fd_message_id' => 122890694,
        ]);

        $this->assertSame('58506390', $record->id);
        $this->assertSame(9048746, $record->tnUserId);
        $this->assertNull($record->fdUserId);
        $this->assertSame('someone', $record->tnUsername);
        $this->assertSame(41708916, $record->toFdUserId);
        $this->assertSame('Hello', $record->text);
        $this->assertSame([], $record->photos);
        $this->assertSame(122890694, $record->fdMsgid);
        $this->assertNull($record->toEmail);
        $this->assertNull($record->kind);
        $this->assertSame('Hello', $record->body());
        // With no photos the text is left as it came.
        $this->assertSame("Hello\n", $this->record(['content' => "Hello\n"])->body());
    }

    public function test_records_sort_by_date_then_numeric_id(): void
    {
        $a = TnChatMessage::fromArray(['tn_chat_message_id' => 99, 'date' => '2026-11-30T15:00:00']);
        $b = TnChatMessage::fromArray(['tn_chat_message_id' => 100, 'date' => '2026-11-30T15:00:00']);
        $c = TnChatMessage::fromArray(['tn_chat_message_id' => 1, 'date' => '2026-11-30T15:00:01']);

        $this->assertLessThan(0, strcmp($a->sortKey(), $b->sortKey()));
        $this->assertLessThan(0, strcmp($b->sortKey(), $c->sortKey()));
    }

    // =========================================================================
    // apply()
    // =========================================================================

    public function test_apply_writes_a_chat_reply_as_the_email_path_would(): void
    {
        $poster = $this->createTestUser();
        $member = $this->tnUser(['lastaccess' => now()->subDays(30)]);
        $chat = $this->createTestChatRoom($poster, $member);
        DB::table('email_tracking')->insert([
            'tracking_id' => substr(md5(uniqid('', true)), 0, 32), 'email_type' => 'ChatNotification',
            'userid' => $member->id, 'recipient_email' => 'x@example.com',
            'metadata' => json_encode(['chat_id' => $chat->id]), 'sent_at' => now()->subHour(),
        ]);
        $record = $this->record([
            'from_tn_user_id' => $member->tnuserid, 'to_email' => $this->notify($chat->id),
            'date' => '2026-11-17T10:00:05',
        ]);

        $plan = $this->service->apply($this->service->plan($record));

        $this->assertSame(ChatIngestPlan::RESULT_WRITTEN, $plan->result);
        $message = ChatMessage::find($plan->chatMessageId);
        $this->assertSame($chat->id, (int) $message->chatid);
        $this->assertSame($member->id, (int) $message->userid);
        $this->assertSame(0, (int) $message->platform);
        $this->assertSame(1, (int) $message->processingrequired);
        $this->assertSame('Yes please, I could collect tomorrow evening.', $message->message);
        // Ingestion time, not TN's date.
        $this->assertTrue($message->date->gt(now()->subMinute()));

        $tn = ChatMessageTn::where('tnmessageid', $record->id)->first();
        $this->assertSame($message->id, (int) $tn->chatmsgid);
        $this->assertSame('2026-11-17 10:00:05', $tn->tndate->format('Y-m-d H:i:s'));

        $this->assertTrue($member->fresh()->lastaccess->gt(now()->subMinute()));
        $this->assertSame('tn_api', DB::table('email_tracking')->where('userid', $member->id)->value('replied_via'));
    }

    public function test_apply_creates_the_user2user_chat_with_both_on_the_roster(): void
    {
        $group = $this->createTestGroup();
        $poster = $this->createTestUser();
        $post = $this->createTestMessage($poster, $group);
        $member = $this->tnUser();

        $plan = $this->service->apply($this->service->plan($this->record([
            'from_tn_user_id' => $member->tnuserid, 'fd_message_id' => $post->id, 'to_email' => $this->member($poster->id),
        ])));

        $chat = ChatRoom::find($plan->chatId);
        $this->assertSame(ChatRoom::TYPE_USER2USER, $chat->chattype);
        $this->assertEqualsCanonicalizing([$poster->id, $member->id], [(int) $chat->user1, (int) $chat->user2]);
        $this->assertEqualsCanonicalizing([$poster->id, $member->id], DB::table('chat_roster')->where('chatid', $chat->id)->pluck('userid')->map(fn ($id) => (int) $id)->all());
        $this->assertSame($chat->id, $plan->context['chat_id']);

        $message = ChatMessage::find($plan->chatMessageId);
        $this->assertSame(ChatMessage::TYPE_INTERESTED, $message->type);
        $this->assertSame($post->id, (int) $message->refmsgid);
        // handleDirectMail leaves lastaccess alone.
        $this->assertFalse($plan->touchLastAccess);
    }

    public function test_apply_puts_a_volunteers_message_in_the_user2mod_chat_with_the_moderators(): void
    {
        $group = $this->createTestGroup();
        $moderator = $this->createTestUser();
        $this->createMembership($moderator, $group, ['role' => Membership::ROLE_MODERATOR]);
        $member = $this->tnUser();

        $plan = $this->service->apply($this->service->plan($this->record([
            'from_tn_user_id' => $member->tnuserid, 'to_email' => $this->volunteers($group->id),
        ])));

        $chat = ChatRoom::find($plan->chatId);
        $this->assertSame(ChatRoom::TYPE_USER2MOD, $chat->chattype);
        $this->assertSame($member->id, (int) $chat->user1);
        $this->assertTrue(DB::table('chat_roster')->where('chatid', $chat->id)->where('userid', $moderator->id)->exists());
        $this->assertSame(RoutingResult::TO_VOLUNTEERS, $plan->outcome);
    }

    public function test_a_record_written_twice_is_written_once(): void
    {
        $poster = $this->createTestUser();
        $member = $this->tnUser();
        $chat = $this->createTestChatRoom($poster, $member);
        $record = $this->record(['from_tn_user_id' => $member->tnuserid, 'to_email' => $this->notify($chat->id)]);

        // Two plans made before either is written: the unique key decides.
        $first = $this->service->plan($record);
        $second = $this->service->plan($record);

        $this->assertSame(ChatIngestPlan::RESULT_WRITTEN, $this->service->apply($first)->result);
        $this->assertSame(ChatIngestPlan::RESULT_DUPLICATE, $this->service->apply($second)->result);
        $this->assertSame(ChatIngestPlan::RESULT_DUPLICATE, $this->service->plan($record)->result);
        $this->assertSame(1, ChatMessage::where('chatid', $chat->id)->count());
    }

    /** The raw mail the email path keeps beside the chat message it made from it. */
    private function emailPathWrote(ChatRoom $chat, User $sender, string $headerLine): int
    {
        $message = $this->createTestChatMessage($chat, $sender, ['message' => 'Yes please.', 'platform' => 0, 'date' => now()]);
        $rawId = DB::table('messages')->insertGetId([
            'arrival' => now(), 'date' => now(), 'source' => 'Email',
            'message' => "From: Member <member-g1@user.trashnothing.com>\r\nSubject: Re: OFFER: Bookcase (Town)\r\n"
                . $headerLine . "\r\n\r\nYes please.\r\n",
            'fromuser' => $sender->id, 'fromaddr' => 'member-g1@user.trashnothing.com',
            'envelopefrom' => 'member-g1@user.trashnothing.com', 'envelopeto' => $this->notify($chat->id),
            'messageid' => uniqid('tn-', true) . '@m2.trashnothing.com', 'subject' => 'Re: OFFER: Bookcase (Town)',
        ]);
        DB::table('chat_messages_byemail')->insert(['chatmsgid' => $message->id, 'msgid' => $rawId]);

        return $message->id;
    }

    public function test_a_message_the_email_path_wrote_from_the_mail_naming_the_record_is_found(): void
    {
        $poster = $this->createTestUser();
        $member = $this->tnUser();
        $chat = $this->createTestChatRoom($poster, $member);
        $record = $this->record(['tn_chat_message_id' => 58600123, 'from_tn_user_id' => $member->tnuserid, 'to_email' => $this->notify($chat->id)]);
        $plan = $this->service->plan($record);

        $this->assertFalse($this->service->writtenByEmail($plan), 'Nothing written yet.');

        // A mail naming another record, one quoting this one's header in its text, and a message with
        // no mail kept, are not it.
        $this->emailPathWrote($chat, $member, 'X-trash-nothing-Message-ID: 586001234');
        $this->emailPathWrote($chat, $member, "X-Other: 1\r\n\r\nX-trash-nothing-Message-ID: 58600123");
        $this->createTestChatMessage($chat, $member);
        $this->assertFalse($this->service->writtenByEmail($plan));

        $this->emailPathWrote($chat, $member, 'X-Trash-Nothing-Message-ID: 58600123');
        $this->assertTrue($this->service->writtenByEmail($plan));
        $this->assertSame(ChatIngestPlan::RESULT_WRITE, $this->service->plan($record)->result, 'plan() does not ask: the parity check compares with that copy.');
    }

    public function test_a_copy_this_path_wrote_or_another_sender_wrote_is_not_the_email_paths(): void
    {
        $poster = $this->createTestUser();
        $member = $this->tnUser();
        $chat = $this->createTestChatRoom($poster, $member);
        $plan = $this->service->plan($this->record(['tn_chat_message_id' => 58600124, 'from_tn_user_id' => $member->tnuserid, 'to_email' => $this->notify($chat->id)]));

        $this->emailPathWrote($chat, $poster, 'X-trash-nothing-Message-ID: 58600124');
        $this->assertFalse($this->service->writtenByEmail($plan));

        $mine = $this->emailPathWrote($chat, $member, 'X-trash-nothing-Message-ID: 58600124');
        ChatMessageTn::create(['chatmsgid' => $mine, 'tnmessageid' => '58600999']);
        $this->assertFalse($this->service->writtenByEmail($plan));
    }

    public function test_apply_in_a_dry_run_and_on_a_plan_that_writes_nothing_writes_nothing(): void
    {
        $poster = $this->createTestUser();
        $member = $this->tnUser();
        $chat = $this->createTestChatRoom($poster, $member);
        $record = $this->record(['from_tn_user_id' => $member->tnuserid, 'to_email' => $this->notify($chat->id)]);

        $dry = $this->service(dryRun: true);
        $this->assertSame(ChatIngestPlan::RESULT_WRITE, $dry->apply($dry->plan($record))->result);

        $dropped = $this->service->plan($this->record(['from_tn_user_id' => 1]));
        $this->assertSame($dropped, $this->service->apply($dropped));

        $this->assertSame(0, ChatMessage::where('chatid', $chat->id)->count());
    }
}
