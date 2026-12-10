<?php

namespace Tests\Unit\Services\TrashNothing;

use App\Services\LokiService;
use App\Services\TrashNothing\Verify\ChatEmailDrops;
use Carbon\CarbonImmutable;
use Illuminate\Http\Client\Request;
use Illuminate\Support\Facades\Http;
use Tests\TestCase;

class ChatEmailDropsTest extends TestCase
{
    private const LOKI = 'http://loki.example.invalid:3100';

    protected function setUp(): void
    {
        parent::setUp();
        config()->set('freegle.loki.query_url', self::LOKI);
    }

    public function test_counts_tn_members_chat_mail_drops_by_reason(): void
    {
        $this->fakeLoki([
            $this->line('jo-g12@user.trashnothing.com', 'notify-1234-567@users.ilovefreegle.org', 'Reply to non-existent chat'),
            $this->line('Al-g3@User.TrashNothing.com', 'notify-99-8@users.ilovefreegle.org', 'Reply to non-existent chat'),
            $this->line('jo-g12@user.trashnothing.com', 'jane-4321@users.ilovefreegle.org', 'Direct mail to unknown user address'),
            $this->line('jo-g12@user.trashnothing.com', 'TownFreegle-volunteers@groups.ilovefreegle.org', 'Volunteers message to unknown group'),
            // Not chat: a post to a community, a reply to noreply@, mail from TN itself, and a member of Freegle.
            $this->line('jo-g12@user.trashnothing.com', 'TownFreegle@groups.ilovefreegle.org', 'Known spammer'),
            $this->line('jo-g12@user.trashnothing.com', 'noreply@ilovefreegle.org', 'Reply to noreply'),
            $this->line('noreply@trashnothing.com', 'TownFreegle-volunteers@groups.ilovefreegle.org', 'Volunteers message to unknown group'),
            $this->line('someone@example.com', 'notify-1234-567@users.ilovefreegle.org', 'Reply to non-existent chat'),
        ]);

        $counts = $this->drops()->fromLoki(CarbonImmutable::parse('2026-11-17T09:00:00Z'), CarbonImmutable::parse('2026-11-17T10:00:00Z'));

        $this->assertSame([
            'Direct mail to unknown user address' => 1,
            'Reply to non-existent chat' => 2,
            'Volunteers message to unknown group' => 1,
        ], $counts);

        Http::assertSent(fn (Request $r) => str_contains(urldecode($r->url()), '{source="incoming_mail", type="routed", subtype="Dropped"}'));
    }

    public function test_an_unreadable_loki_is_not_zero_drops(): void
    {
        Http::fake(['*' => Http::response('boom', 500)]);

        $this->assertNull($this->drops()->fromLoki(CarbonImmutable::now()->subHour(), CarbonImmutable::now()));
    }

    public function test_a_loki_with_no_routed_mail_is_not_zero_drops(): void
    {
        $this->fakeLoki([]);

        $this->assertNull($this->drops()->fromLoki(CarbonImmutable::now()->subHour(), CarbonImmutable::now()));
    }

    public function test_routed_mail_with_no_drops_is_zero_drops(): void
    {
        Http::fake([self::LOKI . '/*' => fn (Request $r) => Http::response(['status' => 'success', 'data' => ['result' => str_contains((string) $r['query'], 'subtype="Dropped"') ? [] : [[
            'stream' => ['source' => 'incoming_mail'],
            'values' => [['1763370000000000000', json_encode(['routing_outcome' => 'ToUser'])]],
        ]]]])]);

        $this->assertSame([], $this->drops()->fromLoki(CarbonImmutable::now()->subHour(), CarbonImmutable::now()));
    }

    public function test_a_window_with_more_lines_than_one_query_returns_is_not_counted(): void
    {
        $line = $this->line('jo-g12@user.trashnothing.com', 'notify-1234-567@users.ilovefreegle.org', 'Reply to non-existent chat');
        $this->fakeLoki(array_fill(0, ChatEmailDrops::LINE_LIMIT, $line));

        $this->assertNull($this->drops()->fromLoki(CarbonImmutable::now()->subHour(), CarbonImmutable::now()));
    }

    private function drops(): ChatEmailDrops
    {
        return new ChatEmailDrops(new LokiService);
    }

    private function line(string $from, string $to, string $reason): array
    {
        return ['envelope_from' => $from, 'envelope_to' => $to, 'subject' => 'Re: something', 'routing_outcome' => 'Dropped', 'routing_reason' => $reason];
    }

    private function fakeLoki(array $lines): void
    {
        Http::fake([self::LOKI . '/*' => Http::response(['status' => 'success', 'data' => ['result' => [[
            'stream' => ['source' => 'incoming_mail'],
            'values' => array_map(fn (array $l, int $i) => [(string) (1_763_370_000_000_000_000 + $i), json_encode($l)], $lines, array_keys($lines)),
        ]]]])]);
    }
}
