<?php

namespace Tests\Feature\TrashNothing;

use App\Models\ChatRoom;
use App\Models\User;
use App\Services\TrashNothing\Ingestion\TnChatMessage;
use Illuminate\Http\Client\Request;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Str;
use Tests\TestCase;

/**
 * tn:chat-parity-check, per layer of plans/2026-11-12-tn-api-chat-ingestion.md 5.3, from both
 * email sides.
 */
class TNChatParityCheckCommandTest extends TestCase
{
    use WritesTnChatArchive;

    private const WINDOW = ['--date-min' => '2026-11-17T10:00:00Z', '--date-max' => '2026-11-17T11:00:00Z'];

    private const ARRIVAL = '2026-11-17 10:30:00';

    private User $poster;

    private User $member;

    private ChatRoom $chat;

    protected function setUp(): void
    {
        parent::setUp();
        config([
            'freegle.trashnothing.api_key' => 'partner-key',
            'freegle.trashnothing.api_base_url' => 'https://tn.example.invalid/fd/api',
        ]);

        $this->poster = $this->createTestUser();
        $this->member = $this->createTestUser(['tnuserid' => random_int(50_000_000, 99_999_999)]);
        $this->chat = $this->createTestChatRoom($this->poster, $this->member);

        // The database side reads the email path's drops from Loki: none, unless a test says. Asked
        // for any routed mail at all, it has one entry unless a test says it is empty.
        config(['freegle.loki.query_url' => self::LOKI]);
        Http::fake([self::LOKI . '/*' => function (Request $r) {
            $lines = match (true) {
                $this->lokiEmpty => [],
                str_contains((string) $r['query'], 'subtype="Dropped"') => $this->lokiDrops,
                default => [['routing_outcome' => 'ToUser']],
            };

            return Http::response(['status' => 'success', 'data' => ['result' => [[
                'stream' => ['source' => 'incoming_mail'],
                'values' => array_map(fn (array $l, int $i) => [(string) (1_763_375_400_000_000_000 + $i), json_encode($l)], $lines, array_keys($lines)),
            ]]]]);
        }]);
    }

    private const LOKI = 'http://loki.example.invalid:3100';

    /** The email path's routed Loki entries for the mail it dropped in the window. */
    private array $lokiDrops = [];

    /** As yesterday's Loki, which has no mail entries at all. */
    private bool $lokiEmpty = false;

    /** A drop the email path logged for a TN member's mail to a chat that does not exist. */
    private function emailPathDroppedNoChat(): void
    {
        $this->lokiDrops[] = [
            'envelope_from' => 'member-g1@user.trashnothing.com',
            'envelope_to' => "notify-999999999-{$this->member->id}@" . config('freegle.mail.user_domain'),
            'subject' => 'Re: OFFER: Chair (Town)',
            'routing_outcome' => 'Dropped',
            'routing_reason' => 'Reply to non-existent chat',
        ];
    }

    /** TN's record for that mail: no email kept it, and the API path drops it the same way. */
    private function recordToNoChat(): array
    {
        return $this->record((string) Str::uuid(), [
            'subject' => 'Re: OFFER: Chair (Town)',
            'to_email' => "notify-999999999-{$this->member->id}@" . config('freegle.mail.user_domain'),
        ]);
    }

    protected function tearDown(): void
    {
        $this->removeChatArchive();
        parent::tearDown();
    }

    private function rawReply(string $logId, string $text, ?string $tnChatMessageId = null): string
    {
        return $this->tnChatReply($this->chat->id, $this->member->id, $this->member->tnuserid, $logId, $text, tnChatMessageId: $tnChatMessageId);
    }

    /** The email path's work: the chat message, and its raw mail kept beside it. */
    private function emailPathWrote(string $logId, string $text, array $chatMessage = [], ?string $tnChatMessageId = null): int
    {
        $msg = $this->createTestChatMessage($this->chat, $this->member, array_merge(['message' => $text, 'platform' => 0, 'date' => self::ARRIVAL], $chatMessage));
        $msgId = DB::table('messages')->insertGetId([
            'arrival' => self::ARRIVAL,
            'date' => self::ARRIVAL,
            'source' => 'Email',
            'message' => $this->rawReply($logId, $text, $tnChatMessageId),
            'fromuser' => $this->member->id,
            'fromaddr' => 'member-g1@user.trashnothing.com',
            'envelopefrom' => 'member-g1@user.trashnothing.com',
            'envelopeto' => "notify-{$this->chat->id}-{$this->member->id}@" . config('freegle.mail.user_domain'),
            'messageid' => $logId . '@m2.trashnothing.com',
            'subject' => 'Re: OFFER: Bookcase (Town)',
        ]);
        DB::table('chat_messages_byemail')->insert(['chatmsgid' => $msg->id, 'msgid' => $msgId]);

        return $msg->id;
    }

    /** The mail the email path kept says the sender's TN id is this, as TN's record for it will. */
    private function mailNamesTnId(string $logId, int $tnUserId): void
    {
        $row = DB::table('messages')->where('messageid', $logId . '@m2.trashnothing.com');
        $row->update(['message' => str_replace(
            'X-Trash-Nothing-User-Id: ' . $this->member->tnuserid,
            'X-Trash-Nothing-User-Id: ' . $tnUserId,
            (string) $row->value('message'),
        )]);
    }

    private function feed(array $records): void
    {
        Http::fake(['*/chat-messages*' => Http::response(['messages' => $records], 200)]);
    }

    private function record(string $logId, array $fields = []): array
    {
        return array_merge([
            'tn_chat_message_id' => self::feedId($logId),
            'date' => '2026-11-17T10:29:58',
            'from_tn_user_id' => $this->member->tnuserid,
            'to_email' => "notify-{$this->chat->id}-{$this->member->id}@" . config('freegle.mail.user_domain'),
            'content' => 'See you at six.',
            'from_tn_username' => 'Member',
            'subject' => 'Re: OFFER: Bookcase (Town)',
        ], $fields);
    }

    private function check(string $side = 'db', array $extra = []): \Illuminate\Testing\PendingCommand
    {
        return $this->artisan('tn:chat-parity-check', self::WINDOW + ['--email-side' => $side] + $extra);
    }

    public function test_matching_paths_pass(): void
    {
        $logId = (string) Str::uuid();
        $this->emailPathWrote($logId, 'See you at six.');
        $this->feed([$this->record($logId)]);

        $this->check()->expectsOutputToContain('[ok]   Layer 1, emails with no feed record: 0')->assertExitCode(0);

        Http::assertSent(fn (Request $r) => str_contains($r->url(), '/chat-messages') && $r['key'] === 'partner-key');
    }

    public function test_an_email_with_no_record_fails_coverage(): void
    {
        $logId = (string) Str::uuid();
        $this->emailPathWrote($logId, 'See you at six.');
        $this->feed([]);

        $this->check()->expectsOutputToContain('[FAIL] Layer 1, emails with no feed record: 1')->assertExitCode(1);
    }

    public function test_different_text_fails_content_without_printing_it(): void
    {
        $logId = (string) Str::uuid();
        $this->emailPathWrote($logId, 'See you at six.');
        $this->feed([$this->record($logId, ['content' => 'Something else entirely.'])]);

        $this->check()
            ->expectsOutputToContain('"fields":["text"],"email_length":15,"api_length":24,"same_for_first":1,"same_for_last":1')
            ->doesntExpectOutputToContain('Something else entirely')
            ->assertExitCode(1);
    }

    private const PHOTOS = [
        'https://trashnothing.com/img/2026-12-09/AbCdEfG-hIjKlMn-sofa.1200x785.jpg',
        'https://trashnothing.com/img/2026-12-09/OpQrStU-vWxYzAb-sofa.1200x785.jpg',
    ];

    /** As on production, so a link to TN is not held for review. */
    private function trustTnLinks(): void
    {
        DB::table('spam_whitelist_links')->updateOrInsert(['domain' => 'trashnothing.com'], ['count' => 3]);
    }

    public function test_photo_links_in_place_of_the_emails_link_to_their_page_on_tn_are_listed_not_failed(): void
    {
        $logId = (string) Str::uuid();
        $this->emailPathWrote($logId, "See you at six.\r\n\r\nPhotos: https://trashnothing.com/pics/2vwPHsx");
        $this->feed([$this->record($logId, ['photos' => self::PHOTOS])]);
        $this->trustTnLinks();

        $this->check()->expectsOutputToContain('[note] Photos: the email links to a page of them on TN, the record to each one: 1')->assertExitCode(0);
    }

    public function test_a_photo_sent_with_nothing_written_is_listed_too(): void
    {
        $logId = (string) Str::uuid();
        $this->emailPathWrote($logId, 'Photos: https://trashnothing.com/pics/2vwPHsx');
        $this->feed([$this->record($logId, ['content' => '', 'photos' => self::PHOTOS])]);
        $this->trustTnLinks();

        $this->check()->expectsOutputToContain('[note] Photos: the email links to a page of them on TN, the record to each one: 1')->assertExitCode(0);
    }

    public function test_other_text_lost_beside_a_photo_still_fails(): void
    {
        $logId = (string) Str::uuid();
        $this->emailPathWrote($logId, "See you at six.\r\n\r\nMind the dog.\r\n\r\nPhotos: https://trashnothing.com/pics/2vwPHsx");
        $this->feed([$this->record($logId, ['photos' => self::PHOTOS])]);
        $this->trustTnLinks();

        $this->check()->expectsOutputToContain('"fields":["text"]')->assertExitCode(1);
    }

    public function test_more_text_in_the_email_is_reported_not_failed(): void
    {
        $logId = (string) Str::uuid();
        $this->emailPathWrote($logId, "See you at six.\r\nSent from my phone today");
        $this->feed([$this->record($logId)]);

        $this->check()->expectsOutputToContain('[note] The email had more text than the record: 1')->assertExitCode(0);
    }

    public function test_an_arrival_hold_the_email_row_lacks_fails_and_a_processing_hold_does_not(): void
    {
        $held = (string) Str::uuid();
        $this->emailPathWrote($held, 'See you at six.', ['reviewrequired' => 1, 'reportreason' => 'Last']);
        $this->feed([$this->record($held)]);

        // Held only on the email side, for a reason processing writes: processing's own.
        $this->check()->assertExitCode(0);
    }

    public function test_api_hold_without_an_email_hold_fails(): void
    {
        $logId = (string) Str::uuid();
        $this->emailPathWrote($logId, 'I can pay £20 for it.');
        $this->feed([$this->record($logId, ['content' => 'I can pay £20 for it.'])]);

        $this->check()
            ->expectsOutputToContain('"fields":["hold"],"email_hold":null,"api_hold":"Money","previous":null')
            ->assertExitCode(1);
    }

    public function test_a_raw_mail_linked_to_two_chat_messages_is_compared_with_the_one_that_matches(): void
    {
        $logId = (string) Str::uuid();
        $first = $this->emailPathWrote($logId, 'A different message altogether, sent earlier.');
        // A second mail with the same Message-ID: the email path linked its chat message to the
        // raw copy the first one stored.
        $second = $this->createTestChatMessage($this->chat, $this->member, ['message' => 'See you at six.', 'platform' => 0, 'date' => self::ARRIVAL]);
        DB::table('chat_messages_byemail')->insert([
            'chatmsgid' => $second->id,
            'msgid' => DB::table('chat_messages_byemail')->where('chatmsgid', $first)->value('msgid'),
        ]);
        // The stored raw copy is the second mail's, whose text the record has.
        $this->feed([$this->record($logId)]);

        $this->check()
            ->expectsOutputToContain('"chat_message_ids":[' . $first . ',' . $second->id . '],"compared_with":' . $second->id)
            ->expectsOutputToContain('[ok]   Layer 4, both wrote but differ: 0')
            ->assertExitCode(0);
    }

    public function test_a_hold_a_moderator_has_reviewed_since_is_explained(): void
    {
        $logId = (string) Str::uuid();
        // Held on arrival, then approved: the row is unheld now, with who reviewed it.
        $this->emailPathWrote($logId, 'I can pay £20 for it.', ['reviewedby' => $this->poster->id]);
        $this->feed([$this->record($logId, ['content' => 'I can pay £20 for it.'])]);

        $this->check()
            ->expectsOutputToContain('"reason":"reviewed-since","api_hold":"Money"')
            ->assertExitCode(0);
    }

    public function test_a_hold_a_block_keyword_has_rejected_since_is_explained(): void
    {
        $logId = (string) Str::uuid();
        // Held on arrival, then rejected by a block keyword when processed, with no reviewer.
        $this->emailPathWrote($logId, 'I can pay £20 for it.', ['reviewrejected' => 1]);
        $this->feed([$this->record($logId, ['content' => 'I can pay £20 for it.'])]);

        $this->check()
            ->expectsOutputToContain('"reason":"rejected-since","api_hold":"Money"')
            ->assertExitCode(0);
    }

    public function test_a_chat_message_written_long_after_its_raw_mail_arrived_is_not_compared(): void
    {
        $logId = (string) Str::uuid();
        // A later mail with the same Message-ID: its chat message is linked to the copy this
        // mail stored, and this mail's own chat message is gone.
        $this->emailPathWrote($logId, 'A different message, sent later.', ['date' => '2026-11-17 12:55:00']);
        $this->feed([$this->record($logId)]);

        $this->check()
            ->expectsOutputToContain('"why":"linked-chat-message-is-a-later-mails","mail_arrived":"2026-11-17T10:30:00Z","chat_message_written":"2026-11-17T12:55:00Z"')
            ->expectsOutputToContain('[ok]   Layer 4, both wrote but differ: 0')
            ->assertExitCode(0);
    }

    public function test_text_cleared_by_forgetting_the_sender_is_explained(): void
    {
        $logId = (string) Str::uuid();
        $this->emailPathWrote($logId, 'See you at six.', ['message' => null]);
        $this->member->update(['forgotten' => now()]);
        $this->feed([$this->record($logId)]);

        $this->check()
            ->expectsOutputToContain('"reason":"sender-forgotten-since"')
            ->assertExitCode(0);
    }

    public function test_text_added_at_the_start_shows_as_a_long_run_at_the_end(): void
    {
        $logId = (string) Str::uuid();
        $this->emailPathWrote($logId, 'See you at six.');
        $this->feed([$this->record($logId, ['content' => "Hello.\n\nSee you at six."])]);

        $this->check()
            ->expectsOutputToContain('"email_length":15,"api_length":23,"same_for_first":0,"same_for_last":15')
            ->assertExitCode(1);
    }

    public function test_a_sender_found_by_address_that_does_not_hold_the_tn_id_is_explained(): void
    {
        $logId = (string) Str::uuid();
        // The email path filed it on the poster's side of the chat, an account with no TN id; the
        // TN id is the member's, who is in the same chat.
        $this->emailPathWrote($logId, 'See you at six.', ['userid' => $this->poster->id]);
        $this->feed([$this->record($logId)]);

        $this->check()
            ->expectsOutputToContain('"reason":"tn-id-on-another-account","email_sender":' . $this->poster->id . ',"api_sender":' . $this->member->id)
            ->assertExitCode(0);
    }

    /** TN's mail to a member that names no post, which the email path tied to one by its subject. */
    private function emailPathFoundThePostBySubject(string $logId, string $text, array $chatMessage = []): int
    {
        $post = $this->createTestMessage($this->poster, $this->createTestGroup());
        $id = $this->emailPathWrote($logId, $text, $chatMessage + ['type' => 'Interested', 'refmsgid' => $post->id]);
        DB::table('messages')->where('messageid', $logId . '@m2.trashnothing.com')->update(['envelopeto' => $this->posterAddress()]);

        return $id;
    }

    private function posterAddress(): string
    {
        return "poster-{$this->poster->id}@" . config('freegle.mail.user_domain');
    }

    public function test_a_post_only_the_email_path_found_by_subject_is_explained(): void
    {
        $logId = (string) Str::uuid();
        $this->emailPathFoundThePostBySubject($logId, 'See you at six.');
        $this->feed([$this->record($logId, ['to_email' => $this->posterAddress()])]);

        $this->check()
            ->expectsOutputToContain('"reason":"post-found-by-subject"')
            ->expectsOutputToContain('[ok]   Layer 4, both wrote but differ: 0')
            ->assertExitCode(0);
    }

    public function test_a_post_found_by_subject_does_not_excuse_different_text(): void
    {
        $logId = (string) Str::uuid();
        $this->emailPathFoundThePostBySubject($logId, 'See you at six.');
        $this->feed([$this->record($logId, ['to_email' => $this->posterAddress(), 'content' => 'Something else entirely.'])]);

        $this->check()->expectsOutputToContain('"fields":["text"]')->assertExitCode(1);
    }

    public function test_a_photo_in_a_message_whose_post_was_found_by_subject_is_still_listed_as_one(): void
    {
        $logId = (string) Str::uuid();
        $this->emailPathFoundThePostBySubject($logId, "See you at six.\r\n\r\nPhotos: https://trashnothing.com/pics/2vwPHsx");
        $this->feed([$this->record($logId, ['to_email' => $this->posterAddress(), 'photos' => self::PHOTOS])]);
        $this->trustTnLinks();

        $this->check()
            ->expectsOutputToContain('"reason":"post-found-by-subject"')
            ->expectsOutputToContain('[note] Photos: the email links to a page of them on TN, the record to each one: 1')
            ->assertExitCode(0);
    }

    public function test_a_post_the_email_path_found_for_a_message_that_names_its_own_is_not_excused(): void
    {
        $logId = (string) Str::uuid();
        $this->emailPathFoundThePostBySubject($logId, 'See you at six.');
        $named = $this->createTestMessage($this->poster, $this->createTestGroup());
        $this->feed([$this->record($logId, ['to_email' => $this->posterAddress(), 'fd_message_id' => $named->id])]);

        $this->check()->expectsOutputToContain('"fields":["refmsgid"]')->assertExitCode(1);
    }

    public function test_a_sender_the_tn_id_rule_skips_is_explained_not_failed(): void
    {
        $logId = (string) Str::uuid();
        $this->emailPathWrote($logId, 'See you at six.');
        // TN names an id no account holds: the API path skips it (plan 3.1).
        $this->mailNamesTnId($logId, $this->member->tnuserid + 1);
        $this->feed([$this->record($logId, ['from_tn_user_id' => $this->member->tnuserid + 1])]);

        $this->check()->expectsOutputToContain('[note] Explained: the TN id rule (3.1), a post found by subject (3.2), or a change to the email path\'s row since it was written: 1')->assertExitCode(0);
    }

    public function test_a_to_fd_user_id_that_is_not_the_member_the_address_gives_is_listed_not_failed(): void
    {
        $agrees = (string) Str::uuid();
        $differs = (string) Str::uuid();
        $this->emailPathWrote($agrees, 'See you at six.');
        $this->emailPathWrote($differs, 'See you at seven.', ['date' => '2026-11-17 10:45:00']);
        DB::table('messages')->where('messageid', $differs . '@m2.trashnothing.com')->update(['arrival' => '2026-11-17 10:45:00']);
        $this->feed([
            $this->record($agrees, ['to_fd_user_id' => $this->poster->id]),
            $this->record($differs, ['to_fd_user_id' => $this->poster->id + 1, 'date' => '2026-11-17T10:45:00', 'content' => 'See you at seven.']),
        ]);

        $this->check()
            ->expectsOutputToContain('[note] TN\'s to_fd_user_id is not the member the address gives, which wins (3.2): 1')
            ->expectsOutputToContain('"tn_message_id":"' . self::feedId($differs) . '"')
            ->assertExitCode(0);
    }

    public function test_a_record_with_no_email_is_an_extra(): void
    {
        $logId = (string) Str::uuid();
        $this->emailPathWrote($logId, 'See you at six.');
        $this->feed([$this->record($logId), $this->record((string) Str::uuid(), ['subject' => 'Re: WANTED: Desk (Town)'])]);

        $this->check()->expectsOutputToContain('Records with no email')->assertExitCode(0);
    }

    public function test_a_record_with_no_email_from_one_tn_member_to_another_fails(): void
    {
        $logId = (string) Str::uuid();
        $this->emailPathWrote($logId, 'See you at six.');
        $tnMember = $this->createTestUser(['tnuserid' => random_int(50_000_000, 99_999_999)]);
        $freegler = $this->createTestUser();
        $domain = config('freegle.mail.user_domain');
        $this->feed([
            $this->record($logId),
            $this->record((string) Str::uuid(), ['subject' => 'Hello', 'to_email' => "tn-{$tnMember->id}@{$domain}"]),
            $this->record((string) Str::uuid(), ['subject' => 'Hi there', 'to_email' => "fd-{$freegler->id}@{$domain}"]),
        ]);

        $this->check()
            ->expectsOutputToContain('[FAIL] Layer 2, records that should never be in the feed: 1')
            ->expectsOutputToContain('"why":"between-tn-members"')
            ->assertExitCode(1);
    }

    public function test_database_side_drops_that_agree_per_reason_pass(): void
    {
        $logId = (string) Str::uuid();
        $this->emailPathWrote($logId, 'See you at six.');
        $this->emailPathDroppedNoChat();
        $this->feed([$this->record($logId), $this->recordToNoChat()]);

        $this->check()
            ->expectsOutputToContain('[ok]   Layer 3, drops per reason that differ')
            ->expectsOutputToContain('{"reason":"Reply to non-existent chat","email":1,"api":1}')
            ->assertExitCode(0);
    }

    public function test_database_side_drops_that_differ_per_reason_fail(): void
    {
        $logId = (string) Str::uuid();
        $this->emailPathWrote($logId, 'See you at six.');
        $this->emailPathDroppedNoChat();
        $this->emailPathDroppedNoChat();
        $this->feed([$this->record($logId), $this->recordToNoChat()]);

        $this->check()
            ->expectsOutputToContain('[FAIL] Layer 3, drops per reason that differ')
            ->expectsOutputToContain('{"reason":"Reply to non-existent chat","email":2,"api":1}')
            ->assertExitCode(1);
    }

    public function test_drops_only_the_api_path_makes_are_listed_not_failed(): void
    {
        $logId = (string) Str::uuid();
        $this->emailPathWrote($logId, 'See you at six.');
        $this->feed([$this->record($logId), $this->record((string) Str::uuid(), ['subject' => 'Hello', 'to_email' => null])]);

        $this->check()
            ->expectsOutputToContain('{"reason":"tn-no-address","email":0,"api":1,"why":"api-only"}')
            ->assertExitCode(0);
    }

    public function test_an_unreadable_loki_fails_the_database_side(): void
    {
        $logId = (string) Str::uuid();
        $this->emailPathWrote($logId, 'See you at six.');
        $this->feed([$this->record($logId)]);
        config(['freegle.loki.query_url' => null]);

        $this->check()->expectsOutputToContain('could not be read from Loki in full')->assertExitCode(1);
    }

    public function test_a_loki_with_no_mail_in_it_is_not_a_pass_and_the_rest_is_still_compared(): void
    {
        $logId = (string) Str::uuid();
        $this->emailPathWrote($logId, 'See you at six.');
        $this->feed([$this->record($logId)]);
        $this->lokiEmpty = true;

        $this->check()
            ->expectsOutputToContain('[ok]   Layer 4, both wrote but differ: 0')
            ->expectsOutputToContain('or it has no mail for this window, so they were not compared')
            ->doesntExpectOutputToContain('Layer 3, drops per reason')
            ->assertExitCode(1);
    }

    public function test_a_feed_built_from_the_email_compares_no_drops(): void
    {
        $this->emailPathWrote((string) Str::uuid(), 'See you at six.');
        $this->emailPathDroppedNoChat();

        $this->check('db', ['--feed' => 'email'])
            ->doesntExpectOutputToContain('Layer 3, drops per reason')
            ->assertExitCode(0);
    }

    public function test_a_window_with_no_chat_mail_fails_and_says_what_the_database_keeps(): void
    {
        $this->emailPathWrote((string) Str::uuid(), 'See you at six.');
        // A stray copy years older, as production keeps a few, is not where the kept mail starts.
        $stray = $this->emailPathWrote((string) Str::uuid(), 'Old.');
        DB::table('messages')->where('id', DB::table('chat_messages_byemail')->where('chatmsgid', $stray)->value('msgid'))->update(['arrival' => '2017-11-07 18:21:00']);
        $this->feed([]);

        $this->artisan('tn:chat-parity-check', ['--email-side' => 'db', '--date-min' => '2026-11-01T00:00:00Z', '--date-max' => '2026-11-02T00:00:00Z'])
            ->expectsOutputToContain('No TN chat mail in this window, so nothing was compared. The database keeps chat mail from ' . self::ARRIVAL)
            ->assertExitCode(1);
    }

    public function test_the_feeds_id_in_the_mail_pairs_it(): void
    {
        $this->emailPathWrote((string) Str::uuid(), 'See you at six.', tnChatMessageId: '58600001');
        // Both have its subject and are as near in time; the header names one.
        $this->feed([$this->record('58600001'), $this->record('58600002', ['date' => '2026-11-17T10:30:02'])]);

        $this->check()->expectsOutputToContain('[ok]   Layer 1, emails with no feed record: 0')->assertExitCode(0);
    }

    public function test_a_record_tn_withheld_the_text_of_takes_it_from_its_email_and_is_compared(): void
    {
        $this->emailPathWrote((string) Str::uuid(), 'See you at six.', tnChatMessageId: '58600001');
        $this->feed([$this->record('58600001', ['subject' => TnChatMessage::REDACTED, 'content' => TnChatMessage::REDACTED])]);

        $this->check()
            ->expectsOutputToContain('TN withheld the subject and text of 1 records; 1 took them from their email')
            ->expectsOutputToContain('[ok]   Layer 4, both wrote but differ: 0')
            ->assertExitCode(0);
    }

    public function test_an_email_that_names_no_feed_record_stays_on_email_and_is_not_a_miss(): void
    {
        $this->emailPathWrote($logId = (string) Str::uuid(), 'See you at six.');
        // As TN's reports of posts, which the feed never carries.
        $this->emailPathWrote((string) Str::uuid(), 'Seen in the feed? No.', tnChatMessageId: '');
        $this->feed([$this->record($logId)]);

        $this->check()->expectsOutputToContain('[ok]   Layer 1, emails with no feed record: 0')->assertExitCode(0);
    }

    public function test_an_email_whose_header_names_a_record_tn_lacks_fails_coverage(): void
    {
        $this->emailPathWrote((string) Str::uuid(), 'See you at six.', tnChatMessageId: '58600001');
        $this->feed([$this->record('58600009')]);

        $this->check()->expectsOutputToContain('[FAIL] Layer 1, emails with no feed record: 1')->assertExitCode(1);
    }

    public function test_an_unreadable_feed_fails_the_run(): void
    {
        Http::fake(['*/chat-messages*' => Http::response(null, 500)]);

        $this->check()->expectsOutputToContain('could not be read in full')->assertExitCode(1);
    }

    public function test_archive_side_finds_the_mail_and_its_chat_message(): void
    {
        $logId = (string) Str::uuid();
        $this->emailPathWrote($logId, 'See you at six.');
        $this->writeArchive($this->rawReply($logId, 'See you at six.'), 'ToUser');
        // A Freegle member's mail in the same window is not TN's, and is ignored.
        $this->writeArchive(str_replace('member-g1@user.trashnothing.com', 'someone@example.com', $this->rawReply('x', 'Hi')), 'ToUser', 'someone@example.com');
        $this->feed([$this->record($logId)]);

        $this->check('archive', ['--json' => true])
            ->expectsOutputToContain('"failed": false')
            ->assertExitCode(0);
    }

    public function test_archive_side_email_drop_against_an_api_write_fails_outcome(): void
    {
        $logId = (string) Str::uuid();
        $this->writeArchive($this->rawReply($logId, 'See you at six.'), 'Dropped');
        $this->feed([$this->record($logId)]);

        $this->check('archive')->expectsOutputToContain('[FAIL] Layer 3, one path wrote and the other did not: 1')->assertExitCode(1);
    }

    public function test_apply_is_refused_without_the_yesterday_setting(): void
    {
        $this->feed([]);

        $this->check('db', ['--apply' => true])->expectsOutputToContain('FREEGLE_TN_PARITY_ALLOW_WRITES')->assertExitCode(1);
    }

    public function test_apply_writes_the_api_rows_and_compares_them(): void
    {
        config(['freegle.trashnothing.parity_allow_writes' => true]);
        $logId = (string) Str::uuid();
        $this->emailPathWrote($logId, 'See you at six.');
        $this->feed([$this->record($logId)]);

        $this->check('db', ['--apply' => true])
            ->expectsOutputToContain('Applied: 1 written of 1 records')
            ->expectsOutputToContain('[ok]   Layer 4, both wrote but differ: 0')
            ->assertExitCode(0);

        $this->assertSame(2, DB::table('chat_messages')->where('chatid', $this->chat->id)->count());
        $this->assertTrue(DB::table('chat_messages_tn')->where('tnmessageid', self::feedId($logId))->exists());
    }

    public function test_an_api_row_deleted_since_it_was_written_is_not_compared(): void
    {
        $logId = (string) Str::uuid();
        $this->emailPathWrote($logId, 'See you at six.');
        $apiRow = $this->createTestChatMessage($this->chat, $this->member);
        DB::table('chat_messages_tn')->insert(['chatmsgid' => $apiRow->id, 'tnmessageid' => self::feedId($logId)]);
        $apiRow->delete();
        $this->feed([$this->record($logId)]);

        $this->check()->expectsOutputToContain('"why":"api-row-gone"')->assertExitCode(0);
    }

    public function test_a_feed_built_from_the_email_needs_no_tn_and_agrees_with_the_email_path(): void
    {
        Http::preventStrayRequests();
        $logId = (string) Str::uuid();
        $this->emailPathWrote($logId, 'See you at six.');

        $this->check('db', ['--feed' => 'email'])
            ->expectsOutputToContain('Feed: built from the email, 1 records')
            ->expectsOutputToContain('[ok]   Layer 4, both wrote but differ: 0')
            ->assertExitCode(0);
    }

    public function test_a_feed_built_from_the_email_shows_the_tn_id_rule_on_a_shared_account(): void
    {
        Http::preventStrayRequests();
        // A TN id no account holds is looked up on TN, even in a read-only run. TN has no such
        // member here, so the sender stays unknown.
        Http::fake(['*/users/*' => Http::response(null, 404)]);
        $logId = (string) Str::uuid();
        $this->emailPathWrote($logId, 'See you at six.');
        // The mail names a TN id no account holds, as on an account two members share.
        DB::table('messages')->where('messageid', $logId . '@m2.trashnothing.com')->update([
            'message' => str_replace('X-Trash-Nothing-User-Id: ' . $this->member->tnuserid, 'X-Trash-Nothing-User-Id: 1', $this->rawReply($logId, 'See you at six.')),
        ]);

        $this->check('db', ['--feed' => 'email'])
            ->expectsOutputToContain('[note] Explained: the TN id rule (3.1), a post found by subject (3.2), or a change to the email path\'s row since it was written: 1')
            ->assertExitCode(0);
    }

    public function test_a_feed_built_from_the_email_can_be_applied(): void
    {
        config(['freegle.trashnothing.parity_allow_writes' => true]);
        Http::preventStrayRequests();
        $logId = (string) Str::uuid();
        $this->emailPathWrote($logId, 'See you at six.');

        $this->check('db', ['--feed' => 'email', '--apply' => true])
            ->expectsOutputToContain('Applied: 1 written of 1 records')
            ->assertExitCode(0);
    }

    public function test_apply_lists_each_record_it_did_not_write_with_why(): void
    {
        config(['freegle.trashnothing.parity_allow_writes' => true]);
        $logId = (string) Str::uuid();
        $chatMessageId = $this->emailPathWrote($logId, 'See you at six.');
        // A TN id no account holds, and TN has no such member: the API path skips it (plan 3.1).
        Http::fake(['*/users/*' => Http::response(null, 404)]);
        $this->mailNamesTnId($logId, 1);
        $this->feed([$this->record($logId, ['from_tn_user_id' => 1])]);

        $this->check('db', ['--apply' => true])
            ->expectsOutputToContain('Applied: 0 written of 1 records')
            ->expectsOutputToContain('  not written: {"log_id":"' . $logId . '","tn_message_id":"' . self::feedId($logId) . '","kind":"chat_reply","planned":"skipped","result":"skipped","reason":"tn-sender-unknown","email_chat_message_id":' . $chatMessageId . '}')
            ->assertExitCode(0);
    }

    private function writeArchive(string $raw, string $outcome, string $envelopeFrom = 'member-g1@user.trashnothing.com'): void
    {
        $this->archiveChatMail($raw, $this->notifyAddress($this->chat->id, $this->member->id), $outcome, self::ARRIVAL, $envelopeFrom);
    }
}
