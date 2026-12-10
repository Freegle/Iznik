<?php

namespace Tests\Unit\Services\TrashNothing;

use App\Services\LokiService;
use App\Services\TrashNothing\Ingestion\ChatIngestPlan;
use App\Services\TrashNothing\Ingestion\TnChatMessage;
use App\Services\TrashNothing\Sync\ChatMessageSyncer;
use Illuminate\Http\Client\Request;
use Illuminate\Support\Facades\Http;
use Tests\TestCase;

/**
 * ChatMessageSyncer: paging, day windows, ordering and a page that cannot be read. Read-only until
 * the cutover, so every record is planned and none written.
 */
class ChatMessageSyncerTest extends TestCase
{
    use CapturesRoutedLokiEntries;

    private function syncer(bool $localTesting = false): ChatMessageSyncer
    {
        return new ChatMessageSyncer(
            dryRun: false,
            localTesting: $localTesting,
            apiKey: 'partner-key',
            apiBaseUrl: 'https://tn.example.invalid/fd/api',
            loki: app(LokiService::class),
        );
    }

    private function row(string $id, string $date): array
    {
        // No to_email, so each is skipped without touching the database.
        return ['tn_chat_message_id' => $id, 'date' => $date, 'from_tn_user_id' => 1, 'content' => 'x'];
    }

    public function test_records_come_back_in_date_then_id_order(): void
    {
        Http::fake(['*/chat-messages*' => Http::response(['messages' => [
            $this->row('b', '2026-11-17T10:00:02Z'),
            $this->row('c', '2026-11-17T10:00:01Z'),
            $this->row('a', '2026-11-17T10:00:02Z'),
        ]], 200)]);

        $ids = array_map(fn ($r) => $r->id, $this->syncer()->records('2026-11-17T10:00:00Z', '2026-11-17T11:00:00Z'));

        $this->assertSame(['c', 'a', 'b'], $ids);
    }

    public function test_reads_every_page_of_a_full_window_and_a_day_at_a_time(): void
    {
        Http::fake(function (Request $request) {
            if ($request['page'] == 1) {
                $rows = [];
                for ($i = 0; $i < 100; $i++) {
                    $rows[] = $this->row('p1-' . $request['date_min'] . '-' . $i, '2026-11-17T10:00:00Z');
                }

                return Http::response(['messages' => $rows], 200);
            }

            return Http::response(['messages' => [$this->row('p2-' . $request['date_min'], '2026-11-17T10:00:00Z')]], 200);
        });

        [$count] = $this->syncer()->sync('2026-11-16T12:00:00Z', '2026-11-17T18:00:00Z');

        // Two days, each a full page and one more.
        $this->assertSame(202, $count);
        Http::assertSent(fn (Request $r) => $r['key'] === 'partner-key' && $r['per_page'] == 100);
    }

    public function test_an_unreadable_page_sets_fetch_failed_and_keeps_what_was_read(): void
    {
        Http::fake(fn (Request $request) => $request['page'] == 1
            ? Http::response(['messages' => array_map(fn ($i) => $this->row("r$i", '2026-11-17T10:00:00Z'), range(1, 100))], 200)
            : Http::response(null, 503));

        $syncer = $this->syncer();
        [$count, $maxDate] = $syncer->sync('2026-11-17T09:00:00Z', '2026-11-17T11:00:00Z');

        $this->assertTrue($syncer->fetchFailed());
        $this->assertSame(100, $count);
        $this->assertSame('2026-11-17T10:00:00Z', $maxDate);
    }

    public function test_a_response_without_a_messages_list_is_a_page_not_read(): void
    {
        // TN answers a bad request with a 400 and plain text; a 200 in another shape is no better.
        Http::fake(['*/chat-messages*' => Http::response(['chat_messages' => [$this->row('a', '2026-11-17T10:00:00')]], 200)]);

        $syncer = $this->syncer();
        [$count] = $syncer->sync('2026-11-17T09:00:00Z', '2026-11-17T11:00:00Z');

        $this->assertSame(0, $count);
        $this->assertTrue($syncer->fetchFailed());
    }

    public function test_a_record_with_no_id_is_skipped(): void
    {
        Http::fake(['*/chat-messages*' => Http::response(['messages' => [
            ['from_tn_user_id' => 1, 'content' => 'x'],
            $this->row('ok', '2026-11-17T10:00:00Z'),
        ]], 200)]);

        $syncer = $this->syncer();
        [$count] = $syncer->sync('2026-11-17T09:00:00Z', '2026-11-17T11:00:00Z');

        $this->assertSame(1, $count);
        $this->assertSame(1, $syncer->results()['invalid']);
        $this->assertSame(1, $syncer->results()[ChatIngestPlan::RESULT_SKIPPED]);
    }

    public function test_local_testing_reads_the_fixture_pages(): void
    {
        Http::preventStrayRequests();

        $syncer = $this->syncer(true);
        [$count, $maxDate] = $syncer->sync('2026-11-17T00:00:00Z', '2026-11-18T00:00:00Z');

        $this->assertSame(3, $count);
        $this->assertSame('2026-11-17T10:02:00', $maxDate);
    }

    public function test_writing_logs_one_routed_entry_per_record_and_notes_skips(): void
    {
        $this->enableLokiCapture();
        $poster = $this->createTestUser();
        $member = $this->createTestUser(['tnuserid' => random_int(50_000_000, 99_999_999)]);
        $chat = $this->createTestChatRoom($poster, $member);
        Http::fake(['*/chat-messages*' => Http::response(['messages' => [
            ['tn_chat_message_id' => 1001, 'date' => '2026-11-17T10:00:00', 'from_tn_user_id' => $member->tnuserid, 'to_email' => "notify-{$chat->id}-{$member->id}@" . config('freegle.mail.user_domain'), 'content' => 'Thanks.'],
            ['tn_chat_message_id' => 1002, 'date' => '2026-11-17T10:00:01', 'from_tn_user_id' => 1, 'to_email' => "notify-{$chat->id}-{$member->id}@" . config('freegle.mail.user_domain'), 'content' => 'Hello.'],
        ]], 200)]);

        $syncer = new ChatMessageSyncer(false, false, 'k', 'https://tn.example.invalid/fd/api', app(LokiService::class), write: true);
        $syncer->sync('2026-11-17T09:00:00Z', '2026-11-17T11:00:00Z');

        $entries = $this->routedEntries();
        $this->assertCount(2, $entries);
        $this->assertSame('tn_api', $entries[0]['labels']['source']);
        $this->assertSame('ToUser', $entries[0]['labels']['subtype']);
        $this->assertSame('1001', $entries[0]['message']['tn_message_id']);
        $this->assertSame("notify-{$chat->id}-{$member->id}@" . config('freegle.mail.user_domain'), $entries[0]['message']['envelope_to']);
        $this->assertSame('Dropped', $entries[1]['labels']['subtype']);
        $this->assertSame('tn-sender-unknown', $entries[1]['message']['routing_reason']);
        $this->assertSame('tn-sender-unknown', \App\Services\TrashNothing\Ingestion\DeliberateSkips::reasonFor('chat:1002'));

        // A window read again writes nothing and logs nothing more.
        $syncer->sync('2026-11-17T09:00:00Z', '2026-11-17T11:00:00Z');
        $this->assertCount(2, $this->routedEntries());
        $this->assertSame(1, \App\Models\ChatMessage::where('chatid', $chat->id)->count());

        $this->tearDownLokiCapture();
    }

    public function test_a_sender_no_account_holds_is_skipped_and_reported_once_a_day(): void
    {
        $poster = $this->createTestUser();
        $member = $this->createTestUser();
        $chat = $this->createTestChatRoom($poster, $member);
        $to = "notify-{$chat->id}-{$member->id}@" . config('freegle.mail.user_domain');
        $tnUserId = random_int(50_000_000, 99_999_999);
        Http::fake(['*/chat-messages*' => Http::response(['messages' => [
            ['tn_chat_message_id' => 4001, 'date' => '2026-11-17T10:00:00', 'from_tn_user_id' => $tnUserId, 'from_tn_username' => 'member', 'to_email' => $to, 'content' => 'Hello.'],
            ['tn_chat_message_id' => 4002, 'date' => '2026-11-17T10:00:01', 'from_tn_user_id' => $tnUserId, 'from_tn_username' => 'member', 'to_email' => $to, 'content' => 'Still there?'],
        ]], 200)]);
        \Illuminate\Support\Facades\Cache::forget('tn-chat:reported:tn-sender-unknown:' . now()->format('Y-m-d'));
        \Illuminate\Support\Facades\Log::spy();

        $syncer = new ChatMessageSyncer(false, false, 'k', 'https://tn.example.invalid/fd/api', app(LokiService::class), write: true);
        $syncer->sync('2026-11-17T09:00:00Z', '2026-11-17T11:00:00Z');

        $this->assertSame(0, \App\Models\ChatMessage::where('chatid', $chat->id)->count());
        \Illuminate\Support\Facades\Log::shouldHaveReceived('warning')->withArgs(
            fn ($message) => str_contains($message, "no account holds TN user {$tnUserId}") && str_contains($message, 'account to stamp')
        )->once();
    }

    public function test_a_record_with_no_address_is_reported_and_not_noted_as_decided(): void
    {
        $this->enableLokiCapture();
        Http::fake(['*/chat-messages*' => Http::response(['messages' => [
            $this->row('5001', '2026-11-17T10:00:00'),
            $this->row('5002', '2026-11-17T10:00:01'),
        ]], 200)]);
        \Illuminate\Support\Facades\Cache::forget('tn-chat:reported:tn-no-address:' . now()->format('Y-m-d'));
        \Illuminate\Support\Facades\Log::spy();

        $syncer = new ChatMessageSyncer(false, false, 'k', 'https://tn.example.invalid/fd/api', app(LokiService::class), write: true);
        $syncer->sync('2026-11-17T09:00:00Z', '2026-11-17T11:00:00Z');

        // Nobody got either, so the coverage check must not read one as decided.
        $this->assertNull(\App\Services\TrashNothing\Ingestion\DeliberateSkips::reasonFor('chat:5001'));
        $this->assertNull(\App\Services\TrashNothing\Ingestion\DeliberateSkips::reasonFor('chat:5002'));
        $this->assertFalse($syncer->fetchFailed(), 'The sync goes on past it.');
        \Illuminate\Support\Facades\Log::shouldHaveReceived('warning')->withArgs(fn ($message) => str_contains($message, 'TN gave no address for message 5001'))->once();
        \Illuminate\Support\Facades\Log::shouldNotHaveReceived('warning', [\Mockery::on(fn ($message) => str_contains($message, 'message 5002')), \Mockery::any()]);
        $entries = $this->routedEntries();
        $this->assertCount(2, $entries);
        $this->assertSame('tn-no-address', $entries[0]['message']['routing_reason']);

        $this->tearDownLokiCapture();
    }

    /** TN has no username or Freegle id for a member who has removed their account. */
    public function test_a_sender_who_has_left_tn_does_not_use_up_the_days_report(): void
    {
        $poster = $this->createTestUser();
        $member = $this->createTestUser();
        $chat = $this->createTestChatRoom($poster, $member);
        $to = "notify-{$chat->id}-{$member->id}@" . config('freegle.mail.user_domain');
        $left = random_int(50_000_000, 99_999_998);
        $unknown = $left + 1;
        Http::fake(['*/chat-messages*' => Http::response(['messages' => [
            ['tn_chat_message_id' => 4101, 'date' => '2026-11-17T10:00:00', 'from_tn_user_id' => $left, 'from_fd_user_id' => null, 'from_tn_username' => null, 'to_email' => $to, 'content' => 'No longer interested.'],
            ['tn_chat_message_id' => 4102, 'date' => '2026-11-17T10:00:01', 'from_tn_user_id' => $unknown, 'from_tn_username' => 'member', 'to_email' => $to, 'content' => 'Hello.'],
        ]], 200)]);
        \Illuminate\Support\Facades\Cache::forget('tn-chat:reported:tn-sender-unknown:' . now()->format('Y-m-d'));
        \Illuminate\Support\Facades\Log::spy();

        $syncer = new ChatMessageSyncer(false, false, 'k', 'https://tn.example.invalid/fd/api', app(LokiService::class), write: true);
        $syncer->sync('2026-11-17T09:00:00Z', '2026-11-17T11:00:00Z');

        $this->assertSame(['skipped' => 2], $syncer->results());
        \Illuminate\Support\Facades\Log::shouldNotHaveReceived('warning', [\Mockery::on(fn ($message) => str_contains($message, "TN user {$left}")), \Mockery::any()]);
        \Illuminate\Support\Facades\Log::shouldHaveReceived('warning')->withArgs(fn ($message) => str_contains($message, "no account holds TN user {$unknown}"))->once();
    }

    public function test_writing_stops_at_a_record_tn_withheld_the_text_of(): void
    {
        $poster = $this->createTestUser();
        $member = $this->createTestUser(['tnuserid' => random_int(50_000_000, 99_999_999)]);
        $chat = $this->createTestChatRoom($poster, $member);
        $to = "notify-{$chat->id}-{$member->id}@" . config('freegle.mail.user_domain');
        Http::fake(['*/chat-messages*' => Http::response(['messages' => [
            ['tn_chat_message_id' => 2001, 'date' => '2026-11-17T10:00:00', 'from_tn_user_id' => $member->tnuserid, 'to_email' => $to, 'content' => 'Thanks.'],
            ['tn_chat_message_id' => 2002, 'date' => '2026-11-17T10:00:01', 'from_tn_user_id' => $member->tnuserid, 'to_email' => $to, 'subject' => TnChatMessage::REDACTED, 'content' => TnChatMessage::REDACTED],
            ['tn_chat_message_id' => 2003, 'date' => '2026-11-17T10:00:02', 'from_tn_user_id' => $member->tnuserid, 'to_email' => $to, 'content' => 'See you.'],
        ]], 200)]);

        $syncer = new ChatMessageSyncer(false, false, 'k', 'https://tn.example.invalid/fd/api', app(LokiService::class), write: true);
        [$count, $maxDate] = $syncer->sync('2026-11-17T09:00:00Z', '2026-11-17T11:00:00Z');

        $this->assertTrue($syncer->fetchFailed(), 'The stored date must not pass a message nobody would get.');
        $this->assertSame([1, '2026-11-17T10:00:00'], [$count, $maxDate]);
        $this->assertSame(['Thanks.'], \App\Models\ChatMessage::where('chatid', $chat->id)->pluck('message')->all());
        $this->assertSame(1, $syncer->results()['redacted']);
    }

    public function test_reading_only_counts_a_withheld_record_as_skipped(): void
    {
        Http::fake(['*/chat-messages*' => Http::response(['messages' => [
            ['tn_chat_message_id' => 3001, 'date' => '2026-11-17T10:00:00', 'from_tn_user_id' => 1, 'to_email' => 'notify-1-2@' . config('freegle.mail.user_domain'), 'subject' => TnChatMessage::REDACTED, 'content' => TnChatMessage::REDACTED],
        ]], 200)]);

        $syncer = new ChatMessageSyncer(true, false, 'k', 'https://tn.example.invalid/fd/api', app(LokiService::class));
        $syncer->sync('2026-11-17T09:00:00Z', '2026-11-17T11:00:00Z');

        $this->assertFalse($syncer->fetchFailed());
        $this->assertSame(['skipped' => 1], $syncer->results());
        $plan = (new \App\Services\TrashNothing\Ingestion\ChatMessageIngestionService(true))->plan($syncer->records('2026-11-17T09:00:00Z', '2026-11-17T11:00:00Z')[0]);
        $this->assertSame('tn-redacted', $plan->reason());
    }

    public function test_cut_over_kinds_come_from_config_and_ignore_unknown_names(): void
    {
        config(['freegle.trashnothing.ingest_chat_kinds' => ' chat_reply, report ,bogus']);

        $this->assertSame(['chat_reply', 'report'], ChatMessageSyncer::cutOverKinds());
    }
}
