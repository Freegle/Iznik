<?php

namespace Tests\Unit\Mail;

use App\Mail\Contracts\RetryableMailable;
use App\Mail\Digest\UnifiedDigest;
use App\Services\UnifiedDigestService;
use Illuminate\Support\Facades\Mail;
use Tests\TestCase;

/**
 * Verifies UnifiedDigest's RetryableMailable contract: the descriptor captures
 * the IDs needed to rebuild, and rebuildFromDescriptor reconstructs an
 * equivalent digest from fresh DB state (or cancels when data has gone).
 */
class UnifiedDigestRetryTest extends TestCase
{
    protected function setUp(): void
    {
        parent::setUp();
        Mail::fake();
    }

    public function test_is_a_retryable_mailable(): void
    {
        $this->assertInstanceOf(RetryableMailable::class, $this->makeDigest());
    }

    public function test_descriptor_captures_user_mode_and_posts(): void
    {
        [$digest, $user, $message] = $this->makeDigestWithContext();

        $descriptor = $digest->mailDescriptor();

        $this->assertSame($user->id, $descriptor['userid']);
        $this->assertSame(UnifiedDigestService::MODE_IMMEDIATE, $descriptor['mode']);
        $this->assertSame(
            [['msgid' => $message->id]],
            $descriptor['posts']
        );
        // Immediate digests have no "came and went" section.
        $this->assertSame([], $descriptor['completed']);
    }

    public function test_descriptor_round_trips_daily_completed_posts(): void
    {
        // The daily digest's "came and went" (Taken/Received) section is handed
        // to the constructor as completedPosts. A durable retry must round-trip
        // those message ids, otherwise the rebuilt daily digest renders without
        // the whole section — the gap this guards against.
        $poster = $this->createTestUser();
        $recipient = $this->createTestUser();

        $livePost = $this->createTestMessage($poster);
        $completedMessage = $this->createTestMessage($poster);

        $digest = new UnifiedDigest(
            $recipient,
            collect([['message' => $livePost]]),
            UnifiedDigestService::MODE_DAILY,
            collect(),
            collect([$completedMessage])
        );

        // Descriptor captures the completed message id.
        $this->assertSame([$completedMessage->id], $digest->mailDescriptor()['completed']);

        // Rebuild re-fetches it and restores the completedPosts collection.
        $rebuilt = UnifiedDigest::rebuildFromDescriptor($digest->mailDescriptor());
        $this->assertInstanceOf(UnifiedDigest::class, $rebuilt);

        $ref = new \ReflectionProperty(UnifiedDigest::class, 'completedPosts');
        $ref->setAccessible(true);
        $rebuiltCompleted = $ref->getValue($rebuilt);

        $this->assertCount(1, $rebuiltCompleted);
        $this->assertSame($completedMessage->id, $rebuiltCompleted->first()->id);
        // And it round-trips through a second descriptor.
        $this->assertSame([$completedMessage->id], $rebuilt->mailDescriptor()['completed']);
    }

    public function test_rebuild_drops_completed_posts_that_have_since_been_deleted(): void
    {
        // A completed message deleted between send and retry must drop out of
        // the rebuilt section rather than blow up the rebuild.
        $user = $this->createTestUser();
        $livePost = $this->createTestMessage($this->createTestUser());

        $rebuilt = UnifiedDigest::rebuildFromDescriptor([
            'userid' => $user->id,
            'mode' => UnifiedDigestService::MODE_DAILY,
            'posts' => [['msgid' => $livePost->id]],
            'completed' => [999999999],
        ]);

        $this->assertInstanceOf(UnifiedDigest::class, $rebuilt);

        $ref = new \ReflectionProperty(UnifiedDigest::class, 'completedPosts');
        $ref->setAccessible(true);
        $this->assertCount(0, $ref->getValue($rebuilt));
    }

    public function test_rebuild_from_descriptor_reconstructs_equivalent_digest(): void
    {
        [$digest, $user, $message] = $this->makeDigestWithContext();

        $rebuilt = UnifiedDigest::rebuildFromDescriptor($digest->mailDescriptor());

        $this->assertInstanceOf(UnifiedDigest::class, $rebuilt);
        // Round-trips back to the same identifiers.
        $this->assertSame($user->id, $rebuilt->user->id);
        $this->assertSame($user->id, $rebuilt->mailDescriptor()['userid']);
        $this->assertSame(
            [['msgid' => $message->id]],
            $rebuilt->mailDescriptor()['posts']
        );
    }

    public function test_rebuild_returns_null_for_unknown_user(): void
    {
        $rebuilt = UnifiedDigest::rebuildFromDescriptor([
            'userid' => 999999999,
            'mode' => UnifiedDigestService::MODE_IMMEDIATE,
            'posts' => [['msgid' => 1]],
        ]);

        $this->assertNull($rebuilt);
    }

    public function test_rebuild_returns_null_when_all_posts_missing(): void
    {
        $user = $this->createTestUser();

        $rebuilt = UnifiedDigest::rebuildFromDescriptor([
            'userid' => $user->id,
            'mode' => UnifiedDigestService::MODE_IMMEDIATE,
            'posts' => [['msgid' => 999999999]],
        ]);

        $this->assertNull($rebuilt);
    }

    private function makeDigest(): UnifiedDigest
    {
        return $this->makeDigestWithContext()[0];
    }

    /**
     * @return array{0: UnifiedDigest, 1: \App\Models\User, 2: \App\Models\Message}
     */
    private function makeDigestWithContext(): array
    {
        $poster = $this->createTestUser();
        $recipient = $this->createTestUser();
        $message = $this->createTestMessage($poster);

        $posts = collect([
            ['message' => $message],
        ]);

        $digest = new UnifiedDigest($recipient, $posts, UnifiedDigestService::MODE_IMMEDIATE, collect());

        return [$digest, $recipient, $message];
    }

    public function test_rebuilding_a_digest_for_a_retry_does_not_add_a_second_tracking_row(): void
    {
        [$digest, $recipient] = $this->makeDigestWithContext();

        $rows = fn () => \Illuminate\Support\Facades\DB::table('email_tracking')->where('userid', $recipient->id)->count();
        $this->assertSame(1, $rows(), 'one digest, one tracking row');

        // The first send failed and the durable retry rebuilds it: still one digest for the member,
        // so still one row.
        UnifiedDigest::rebuildFromDescriptor($digest->mailDescriptor());

        $this->assertSame(1, $rows(), 'a retried digest must not count as a second digest shown');
    }

    public function test_a_retried_digest_brings_its_tracking_row_up_to_date(): void
    {
        $poster = $this->createTestUser();
        $recipient = $this->createTestUser();
        $kept = $this->createTestMessage($poster);
        $gone = $this->createTestMessage($poster);

        $digest = new UnifiedDigest(
            $recipient,
            collect([
                ['message' => $kept],
                ['message' => $gone],
            ]),
            UnifiedDigestService::MODE_IMMEDIATE,
            collect()
        );
        $firstId = $digest->getTracking()->id;
        $this->assertSame([$kept->id, $gone->id], $digest->getTracking()->metadata['post_msgids']);

        // The first attempt was a while ago, and one of its posts has gone since.
        \Illuminate\Support\Facades\DB::table('email_tracking')->where('id', $firstId)
            ->update(['sent_at' => now()->subHours(20)]);
        \Illuminate\Support\Facades\DB::table('messages')->where('id', $gone->id)->delete();

        $rebuilt = UnifiedDigest::rebuildFromDescriptor($digest->mailDescriptor());

        $rows = \Illuminate\Support\Facades\DB::table('email_tracking')->where('userid', $recipient->id)->get();
        $this->assertCount(1, $rows, 'still one tracking row');
        $this->assertSame($firstId, $rebuilt->getTracking()->id, 'the rebuilt digest carries the first one\'s tracking row');
        $this->assertSame(
            [$kept->id],
            json_decode($rows->first()->metadata, true)['post_msgids'],
            'the row lists the posts in the mail that is sent'
        );
        $this->assertTrue(
            \Illuminate\Support\Carbon::parse($rows->first()->sent_at)->gt(now()->subMinutes(5)),
            'the row carries the time of the attempt that is sent'
        );
    }

    public function test_a_retried_digest_carries_no_tracking_when_tracking_is_switched_off(): void
    {
        [$digest] = $this->makeDigestWithContext();
        $this->assertNotNull($digest->getTracking());

        config(['freegle.mail.tracking_enabled' => false]);
        $rebuilt = UnifiedDigest::rebuildFromDescriptor($digest->mailDescriptor());

        $this->assertNull($rebuilt->getTracking());
    }
}
