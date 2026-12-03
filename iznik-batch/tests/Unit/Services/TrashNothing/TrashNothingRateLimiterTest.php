<?php

namespace Tests\Unit\Services\TrashNothing;

use App\Services\LokiService;
use App\Services\TrashNothing\Sync\RatingsSyncer;
use App\Services\TrashNothing\Sync\TrashNothingRateLimiter;
use App\Services\TrashNothing\Sync\UserChangesSyncer;
use Illuminate\Support\Facades\Http;
use Tests\TestCase;

/**
 * The throttle in front of the TN API.
 *
 * TN rate-limits per API key. One tn:sync run calls /ratings, /user-changes,
 * /posts/all and /chat-messages with that key, and the chat parity and coverage
 * checks read /chat-messages in processes of their own, so the throttle is only
 * worth anything if every syncer, in every process, shares it.
 */
class TrashNothingRateLimiterTest extends TestCase
{
    public function test_the_container_hands_every_caller_the_same_limiter(): void
    {
        $this->assertSame(
            app(TrashNothingRateLimiter::class),
            app(TrashNothingRateLimiter::class),
            'The limiter must be a singleton or each syncer throttles only itself.',
        );
    }

    public function test_it_waits_the_configured_interval_between_requests(): void
    {
        $file = tempnam(sys_get_temp_dir(), 'tn-rate');

        try {
            $limiter = new TrashNothingRateLimiter(minIntervalUs: 200_000, stateFile: $file);

            $limiter->await();
            $start = microtime(true);
            $limiter->await();
            $elapsedUs = (microtime(true) - $start) * 1_000_000;

            // Generous lower bound: usleep can return slightly early on some kernels.
            $this->assertGreaterThan(150_000, $elapsedUs);
        } finally {
            @unlink($file);
        }
    }

    public function test_limiters_in_different_processes_share_one_budget(): void
    {
        // tn:chat-parity-check and tn:verify-chat-coverage read the chat feed in their own
        // processes while tn:sync runs. Two limiters share nothing in memory, as two processes
        // would not, so only the shared state file can space them.
        $file = tempnam(sys_get_temp_dir(), 'tn-rate');

        try {
            $first  = new TrashNothingRateLimiter(minIntervalUs: 200_000, stateFile: $file);
            $second = new TrashNothingRateLimiter(minIntervalUs: 200_000, stateFile: $file);

            $first->await();
            $start = microtime(true);
            $second->await();
            $elapsedUs = (microtime(true) - $start) * 1_000_000;

            $this->assertGreaterThan(150_000, $elapsedUs, 'A request from another process must wait out the interval too.');
        } finally {
            @unlink($file);
        }
    }

    public function test_an_unwritable_state_file_still_spaces_this_process(): void
    {
        $limiter = new TrashNothingRateLimiter(minIntervalUs: 200_000, stateFile: '/nonexistent-dir/tn-rate');

        $limiter->await();
        $start = microtime(true);
        $limiter->await();

        $this->assertGreaterThan(150_000, (microtime(true) - $start) * 1_000_000);
    }

    public function test_a_stored_time_in_the_future_waits_at_most_one_interval(): void
    {
        $file = tempnam(sys_get_temp_dir(), 'tn-rate');
        file_put_contents($file, sprintf('%.6F', microtime(true) + 3600));

        try {
            $start = microtime(true);
            (new TrashNothingRateLimiter(minIntervalUs: 200_000, stateFile: $file))->await();

            $this->assertLessThan(0.5, microtime(true) - $start);
        } finally {
            @unlink($file);
        }
    }

    public function test_a_zero_interval_disables_the_wait(): void
    {
        $limiter = new TrashNothingRateLimiter(minIntervalUs: 0);

        $start = microtime(true);
        $limiter->await();
        $limiter->await();

        $this->assertLessThan(0.1, microtime(true) - $start);
    }

    public function test_ratings_and_user_changes_share_one_budget_with_the_posts_sync(): void
    {
        // Both syncers must draw on the SAME limiter, so a ratings backlog
        // cannot burn the whole budget and leave the posts sync taking 429s.
        Http::fake([
            '*/ratings*'      => Http::response(['ratings' => []], 200),
            '*/user-changes*' => Http::response(['changes' => []], 200),
        ]);

        $limiter = new class extends TrashNothingRateLimiter {
            public int $calls = 0;

            public function __construct()
            {
                parent::__construct(minIntervalUs: 0);
            }

            public function await(): void
            {
                $this->calls++;
                parent::await();
            }
        };

        $loki = app(LokiService::class);
        $from = '2026-03-20T10:00:00Z';
        $to   = '2026-03-20T11:00:00Z';

        (new RatingsSyncer(true, false, 'test-key', 'https://example.test/api', $loki, $limiter))->sync($from, $to);
        (new UserChangesSyncer(true, false, 'test-key', 'https://example.test/api', $loki, $limiter))->sync($from, $to);

        $this->assertSame(2, $limiter->calls, 'Each TN API request must pass through the shared limiter.');
    }
}
