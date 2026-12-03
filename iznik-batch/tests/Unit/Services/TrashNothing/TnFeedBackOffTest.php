<?php

namespace Tests\Unit\Services\TrashNothing;

use App\Services\LokiService;
use App\Services\TrashNothing\Sync\ChatMessageSyncer;
use App\Services\TrashNothing\Sync\RatingsSyncer;
use App\Services\TrashNothing\Sync\TrashNothingRateLimiter;
use App\Services\TrashNothing\Sync\UserChangesSyncer;
use Illuminate\Support\Facades\Http;
use PHPUnit\Framework\Attributes\DataProvider;
use Tests\TestCase;

/**
 * A 429 from any /fd/api feed holds every feed back: the read that got it fails as any refused
 * page does, so the stored date does not move, and nothing is sent to TN until the hold ends.
 */
class TnFeedBackOffTest extends TestCase
{
    private const BASE = 'https://tn.example.invalid/fd/api';

    private const FROM = '2026-11-17T09:00:00Z';

    private const TO = '2026-11-17T10:00:00Z';

    public static function feeds(): array
    {
        return [
            'ratings' => ['ratings'],
            'user-changes' => ['user-changes'],
            'chat-messages' => ['chat-messages'],
        ];
    }

    #[DataProvider('feeds')]
    public function test_a_429_fails_the_read_and_holds_back_every_feed(string $feed): void
    {
        Http::fake(['*' => Http::response('Too Many Requests', 429, ['Retry-After' => '120'])]);

        $limiter = new TrashNothingRateLimiter(0);
        $syncers = $this->syncers($limiter);

        $syncers[$feed]->sync(self::FROM, self::TO);

        $this->assertTrue($syncers[$feed]->fetchFailed(), 'A 429 is a page that could not be read.');
        $this->assertEqualsWithDelta(microtime(true) + 120, $limiter->holdUntil(), 2);
        Http::assertSentCount(1);

        foreach ($syncers as $name => $syncer) {
            $syncer->sync(self::FROM, self::TO);
            $this->assertTrue($syncer->fetchFailed(), "{$name} must not count as read while held back.");
        }

        Http::assertSentCount(1);
    }

    #[DataProvider('feeds')]
    public function test_another_refusal_does_not_hold_anything_back(string $feed): void
    {
        Http::fake(['*' => Http::response('Bad Request', 400, ['Retry-After' => '120'])]);

        $limiter = new TrashNothingRateLimiter(0);
        $this->syncers($limiter)[$feed]->sync(self::FROM, self::TO);

        $this->assertNull($limiter->holdUntil());
    }

    /**
     * @return array<string, RatingsSyncer|UserChangesSyncer|ChatMessageSyncer>
     */
    private function syncers(TrashNothingRateLimiter $limiter): array
    {
        $loki = app(LokiService::class);

        return [
            'ratings' => new RatingsSyncer(true, false, 'k', self::BASE, $loki, $limiter),
            'user-changes' => new UserChangesSyncer(true, false, 'k', self::BASE, $loki, $limiter),
            'chat-messages' => new ChatMessageSyncer(true, false, 'k', self::BASE, $loki, $limiter),
        ];
    }
}
