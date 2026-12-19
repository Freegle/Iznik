<?php

namespace Tests\Feature\TrashNothing;

use App\Models\ChatMessage;
use App\Models\ChatMessageTn;
use App\Models\ChatRoom;
use App\Models\User;
use App\Services\TrashNothing\Ingestion\DeliberateSkips;
use App\Services\TrashNothing\Ingestion\TnChatMessage;
use App\Services\TrashNothing\Sync\ChatMessageSyncer;
use Illuminate\Http\Client\Request;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Str;
use Tests\TestCase;

/**
 * tn:verify-chat-coverage: after the cutover, every archived TN chat email of a moved kind was
 * written from the feed, decided on purpose, or is a miss (plan 5.4).
 */
class TNVerifyChatCoverageCommandTest extends TestCase
{
    use WritesTnChatArchive;

    private const WINDOW = ['--date-min' => '2026-11-17T10:00:00Z', '--date-max' => '2026-11-17T11:00:00Z'];

    private User $member;

    private ChatRoom $chat;

    protected function setUp(): void
    {
        parent::setUp();
        config([
            'freegle.trashnothing.ingest_chat_via_api' => true,
            'freegle.trashnothing.api_key' => 'partner-key',
            'freegle.trashnothing.api_base_url' => 'https://tn.example.invalid/fd/api',
        ]);
        $this->member = $this->createTestUser(['tnuserid' => random_int(50_000_000, 99_999_999)]);
        $this->chat = $this->createTestChatRoom($this->createTestUser(), $this->member);
    }

    protected function tearDown(): void
    {
        $this->removeChatArchive();
        parent::tearDown();
    }

    private function emailed(string $logId, string $at = '2026-11-17 10:30:00', ?string $tnChatMessageId = null): void
    {
        $this->archiveChatMail(
            $this->tnChatReply($this->chat->id, $this->member->id, $this->member->tnuserid, $logId, 'See you then.', tnChatMessageId: $tnChatMessageId),
            $this->notifyAddress($this->chat->id, $this->member->id),
            'SkippedTnApi',
            $at,
        );
    }

    /** The feed for the window holds these records. */
    private function feedHas(array $records): void
    {
        Http::fake(['*/chat-messages*' => Http::response(['messages' => $records], 200)]);
    }

    /** TN's record for an emailed reply: the mail names it when both have the same id. */
    private function record(int $id, string $date = '2026-11-17T10:30:00'): array
    {
        return [
            'tn_chat_message_id' => $id, 'date' => $date,
            'from_tn_user_id' => $this->member->tnuserid,
            'to_email' => $this->notifyAddress($this->chat->id, $this->member->id),
            'subject' => 'Re: OFFER: Bookcase (Town)', 'content' => 'See you then.',
        ];
    }

    /** A window half an hour either side of $at. */
    private function around(\DateTimeInterface $at): array
    {
        $at = \Carbon\CarbonImmutable::instance($at)->utc();

        return ['--date-min' => $at->subMinutes(30)->toIso8601ZuluString(), '--date-max' => $at->addMinutes(30)->toIso8601ZuluString()];
    }

    public function test_written_and_decided_messages_are_covered(): void
    {
        $this->emailed((string) Str::uuid(), '2026-11-17 10:30:00', '1001');
        $this->emailed((string) Str::uuid(), '2026-11-17 10:40:00', '1002');
        $this->feedHas([$this->record(1001), $this->record(1002, '2026-11-17T10:40:00')]);
        ChatMessageTn::create(['chatmsgid' => $this->createTestChatMessage($this->chat, $this->member)->id, 'tnmessageid' => '1001']);
        DeliberateSkips::record(ChatMessageSyncer::SKIP_KEY_PREFIX . '1002', 'tn-sender-unknown');

        $this->artisan('tn:verify-chat-coverage', self::WINDOW)
            ->expectsOutputToContain('"covered":1,"decided":1')
            ->assertExitCode(0);

        Http::assertSent(fn (Request $r) => str_contains($r->url(), '/chat-messages?') && $r['key'] === 'partner-key');
    }

    public function test_a_message_deleted_since_it_was_written_is_still_covered_and_not_written_again(): void
    {
        $at = now()->subHour()->startOfSecond();
        $this->emailed((string) Str::uuid(), $at->utc()->format('Y-m-d H:i:s'), '1001');
        $this->feedHas([$this->record(1001, $at->utc()->format('Y-m-d\TH:i:s'))]);
        $message = $this->createTestChatMessage($this->chat, $this->member);
        ChatMessageTn::create(['chatmsgid' => $message->id, 'tnmessageid' => '1001']);

        // As cleanup:chat-duplicates does to a repeat of the message before it.
        ChatMessage::where('id', $message->id)->delete();

        $row = ChatMessageTn::where('tnmessageid', '1001')->first();
        $this->assertNotNull($row, 'The row outlives its message.');
        $this->assertNull($row->chatmsgid);
        $this->artisan('tn:verify-chat-coverage', $this->around($at) + ['--auto-ingest' => true])
            ->expectsOutputToContain('"covered":1')
            ->assertExitCode(0);
        $this->assertSame(0, ChatMessage::where('chatid', $this->chat->id)->count());
    }

    public function test_a_miss_tn_does_not_have_fails_the_run(): void
    {
        $this->emailed((string) Str::uuid());
        $this->feedHas([]);

        $this->artisan('tn:verify-chat-coverage', self::WINDOW)
            ->expectsOutputToContain('"tn":"absent"')
            ->assertExitCode(1);
    }

    public function test_mail_that_names_no_feed_record_is_left_to_email(): void
    {
        $this->emailed((string) Str::uuid(), tnChatMessageId: '');
        Http::preventStrayRequests();

        $this->artisan('tn:verify-chat-coverage', self::WINDOW)
            ->expectsOutputToContain('left to email, naming no feed record: 1')
            ->expectsOutputToContain('"emails":0,"covered":0,"decided":0,"not_moved":0,"no_feed_record":1,"missing":0')
            ->assertExitCode(0);
    }

    public function test_an_unreadable_feed_fails_the_run(): void
    {
        $this->emailed((string) Str::uuid());
        Http::fake(['*/chat-messages*' => Http::response('Invalid API key', 400)]);

        $this->artisan('tn:verify-chat-coverage', self::WINDOW)
            ->expectsOutputToContain('could not be read in full')
            ->assertExitCode(1);
    }

    public function test_the_feeds_id_in_the_mail_pairs_it_whatever_tn_withholds(): void
    {
        $this->emailed((string) Str::uuid(), '2026-11-17 10:30:00', '1002');
        // Withheld, and the nearer of the two by time: the header still names 1002.
        $this->feedHas([
            ['subject' => TnChatMessage::REDACTED, 'content' => TnChatMessage::REDACTED] + $this->record(1001),
            ['subject' => TnChatMessage::REDACTED, 'content' => TnChatMessage::REDACTED] + $this->record(1002, '2026-11-17T10:31:00'),
        ]);
        ChatMessageTn::create(['chatmsgid' => $this->createTestChatMessage($this->chat, $this->member)->id, 'tnmessageid' => '1002']);

        $this->artisan('tn:verify-chat-coverage', self::WINDOW)
            ->expectsOutputToContain('"covered":1')
            ->assertExitCode(0);
    }

    public function test_a_miss_tn_withheld_the_text_of_is_not_backfilled(): void
    {
        $at = now()->subHour()->startOfSecond();
        $this->emailed((string) Str::uuid(), $at->utc()->format('Y-m-d H:i:s'), '1001');
        $this->feedHas([['subject' => TnChatMessage::REDACTED, 'content' => TnChatMessage::REDACTED] + $this->record(1001, $at->utc()->format('Y-m-d\TH:i:s'))]);

        $this->artisan('tn:verify-chat-coverage', $this->around($at) + ['--auto-ingest' => true])
            ->expectsOutputToContain('"tn":"text-withheld"')
            ->assertExitCode(1);
        $this->assertFalse(ChatMessageTn::where('tnmessageid', '1001')->exists());
        $this->assertNull(DeliberateSkips::reasonFor(ChatMessageSyncer::SKIP_KEY_PREFIX . '1001'), 'Withheld is not a decision.');
    }

    public function test_a_miss_tn_gives_no_address_for_stays_missing(): void
    {
        $at = now()->subHour()->startOfSecond();
        $this->emailed((string) Str::uuid(), $at->utc()->format('Y-m-d H:i:s'), '1001');
        $this->feedHas([['to_email' => null] + $this->record(1001, $at->utc()->format('Y-m-d\TH:i:s'))]);

        // As the sync left it: skipped, with no note.
        $this->artisan('tn:verify-chat-coverage', $this->around($at))->expectsOutputToContain('"tn":"found"')->assertExitCode(1);

        $this->artisan('tn:verify-chat-coverage', $this->around($at) + ['--auto-ingest' => true])
            ->expectsOutputToContain('"tn":"no-address"')
            ->assertExitCode(1);
        $this->assertNull(DeliberateSkips::reasonFor(ChatMessageSyncer::SKIP_KEY_PREFIX . '1001'));
    }

    /** A sender no account holds whom TN cannot be asked about: left for the next run, not decided. */
    public function test_a_miss_whose_sender_tn_cannot_be_asked_about_stays_missing(): void
    {
        $at = now()->subHour()->startOfSecond();
        $this->emailed((string) Str::uuid(), $at->utc()->format('Y-m-d H:i:s'), '1001');
        $tnUserId = random_int(900_000_000, 999_999_999);
        Http::fake([
            '*/chat-messages*' => Http::response(['messages' => [['from_tn_user_id' => $tnUserId] + $this->record(1001, $at->utc()->format('Y-m-d\TH:i:s'))]], 200),
            '*/users/*' => Http::response('Service Unavailable', 503),
        ]);

        $this->artisan('tn:verify-chat-coverage', $this->around($at) + ['--auto-ingest' => true])
            ->expectsOutputToContain('"tn":"sender-lookup-failed"')
            ->assertExitCode(1);
        $this->assertFalse(ChatMessageTn::where('tnmessageid', '1001')->exists());
        $this->assertNull(DeliberateSkips::reasonFor(ChatMessageSyncer::SKIP_KEY_PREFIX . '1001'), 'TN not answering is not a decision.');
        $this->assertSame(0, User::where('tnuserid', $tnUserId)->count());
    }

    public function test_a_miss_tn_has_is_reported_and_left_unless_auto_ingest_is_asked_for(): void
    {
        $at = now()->subHour()->startOfSecond();
        $this->emailed((string) Str::uuid(), $at->utc()->format('Y-m-d H:i:s'), '1001');
        $this->feedHas([$this->record(1001, $at->utc()->format('Y-m-d\TH:i:s'))]);

        $this->artisan('tn:verify-chat-coverage', $this->around($at))->expectsOutputToContain('"tn":"found"')->assertExitCode(1);
        $this->assertFalse(ChatMessageTn::where('tnmessageid', '1001')->exists());

        $this->artisan('tn:verify-chat-coverage', $this->around($at) + ['--auto-ingest' => true])
            ->expectsOutputToContain('"backfilled":1')
            ->assertExitCode(0);
        $this->assertSame('See you then.', ChatMessage::find(ChatMessageTn::where('tnmessageid', '1001')->value('chatmsgid'))->message);
    }

    public function test_backfill_refuses_a_message_too_old_and_a_run_with_too_many(): void
    {
        $this->emailed((string) Str::uuid(), tnChatMessageId: '1001');
        $this->feedHas([$this->record(1001)]);

        $this->artisan('tn:verify-chat-coverage', self::WINDOW + ['--auto-ingest' => true])
            ->expectsOutputToContain('"tn":"too-old"')
            ->assertExitCode(1);

        config(['freegle.trashnothing.verify_chat_coverage.auto_ingest_max' => 0]);
        $this->artisan('tn:verify-chat-coverage', self::WINDOW + ['--auto-ingest' => true])
            ->expectsOutputToContain('more than the 0 it will backfill')
            ->assertExitCode(1);
        $this->assertFalse(ChatMessageTn::where('tnmessageid', '1001')->exists());
    }

    /**
     * Mail routed before the flag was turned on is in the window for a while after it. The email path
     * wrote it, so it is not the feed's to write, and backfilling it would deliver it twice.
     */
    public function test_mail_the_email_path_routed_is_not_expected_from_the_feed(): void
    {
        $at = now()->subHour()->startOfSecond();
        $this->archiveChatMail(
            $this->tnChatReply($this->chat->id, $this->member->id, $this->member->tnuserid, (string) Str::uuid(), 'See you then.', tnChatMessageId: '1001'),
            $this->notifyAddress($this->chat->id, $this->member->id),
            'ToUser',
            $at->utc()->format('Y-m-d H:i:s'),
        );
        $this->feedHas([$this->record(1001, $at->utc()->format('Y-m-d\TH:i:s'))]);

        $this->artisan('tn:verify-chat-coverage', $this->around($at) + ['--auto-ingest' => true])
            ->expectsOutputToContain('"missing":0,"backfilled":0,"routed_by_email":1')
            ->assertExitCode(0);
        $this->assertFalse(ChatMessageTn::where('tnmessageid', '1001')->exists());
        $this->assertSame(0, ChatMessage::where('chatid', $this->chat->id)->count());
    }

    public function test_a_kind_not_moved_is_left_to_email(): void
    {
        config(['freegle.trashnothing.ingest_chat_kinds' => 'post_reply']);
        $this->emailed((string) Str::uuid());
        Http::preventStrayRequests();

        $this->artisan('tn:verify-chat-coverage', self::WINDOW)
            ->expectsOutputToContain('"not_moved":1')
            ->assertExitCode(0);
    }

    public function test_with_the_flag_off_it_does_nothing_unless_forced(): void
    {
        config(['freegle.trashnothing.ingest_chat_via_api' => false]);
        $this->emailed((string) Str::uuid());
        $this->feedHas([]);

        $this->artisan('tn:verify-chat-coverage', self::WINDOW)->expectsOutputToContain('Use --force')->assertExitCode(0);
        $this->artisan('tn:verify-chat-coverage', self::WINDOW + ['--force' => true])->assertExitCode(1);
    }
}
