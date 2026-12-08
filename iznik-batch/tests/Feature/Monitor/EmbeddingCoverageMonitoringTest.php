<?php

namespace Tests\Feature\Monitor;

use App\Monitoring\OutcomeCheck;
use App\Monitoring\ScheduledOutcomeRegistry;
use Carbon\Carbon;
use Illuminate\Support\Facades\DB;
use Tests\TestCase;

/**
 * The embedding pipeline fails silently: nothing throws when embeddings:generate falls behind,
 * the posts just stop appearing in vector search. These two registry checks watch it from
 * outside, on the same predicate the command uses (live = messages_spatial successful=0,
 * promised=0; embedded = a messages_embeddings row).
 */
class EmbeddingCoverageMonitoringTest extends TestCase
{
    private $user;

    private $group;

    protected function setUp(): void
    {
        parent::setUp();
        Carbon::setTestNow(Carbon::create(2026, 10, 9, 12, 0, 0));
        DB::table('messages_embeddings')->delete();
        DB::table('messages_spatial')->delete();
        $this->user = $this->createTestUser();
        $this->group = $this->createTestGroup();
    }

    protected function tearDown(): void
    {
        Carbon::setTestNow();
        parent::tearDown();
    }

    private function check(string $slug): OutcomeCheck
    {
        foreach ((new ScheduledOutcomeRegistry())->checks() as $check) {
            if ($check->slug() === $slug) {
                return $check;
            }
        }

        $this->fail("check '{$slug}' not found in registry");
    }

    private function seedPost(Carbon $arrival, bool $embedded, int $successful = 0, int $promised = 0): int
    {
        $message = $this->createTestMessage($this->user, $this->group, ['arrival' => $arrival]);

        DB::statement(
            'INSERT INTO messages_spatial (msgid, groupid, msgtype, successful, promised, arrival, point)
             VALUES (?, ?, ?, ?, ?, ?, ST_GeomFromText(?, ' . config('freegle.srid') . '))',
            [$message->id, $this->group->id, 'Offer', $successful, $promised, $arrival, 'POINT(0 0)']
        );

        if ($embedded) {
            DB::statement(
                'INSERT INTO messages_embeddings (msgid, subject_embedding, model_version) VALUES (?, ?, ?)',
                [$message->id, str_repeat("\0", 1024), 'test']
            );
        }

        return $message->id;
    }

    public function test_coverage_skipped_when_there_are_no_live_posts(): void
    {
        $result = $this->check('embeddings:generate coverage')->evaluate(Carbon::now());

        $this->assertTrue($result->isSkipped(), $result->message);
    }

    public function test_coverage_ok_at_healthy_level(): void
    {
        config(['freegle.monitoring.embeddings_min_coverage_percent' => 90]);
        for ($i = 0; $i < 9; $i++) {
            $this->seedPost(Carbon::now()->subDays(2), true);
        }
        $this->seedPost(Carbon::now()->subDays(2), false);

        $result = $this->check('embeddings:generate coverage')->evaluate(Carbon::now());

        $this->assertTrue($result->isOk(), $result->message);
        $this->assertStringContainsString('90%', $result->message);
    }

    public function test_coverage_breaches_below_the_configured_floor(): void
    {
        config(['freegle.monitoring.embeddings_min_coverage_percent' => 95]);
        for ($i = 0; $i < 9; $i++) {
            $this->seedPost(Carbon::now()->subDays(2), true);
        }
        $this->seedPost(Carbon::now()->subDays(2), false);

        $result = $this->check('embeddings:generate coverage')->evaluate(Carbon::now());

        $this->assertTrue($result->isBreach(), $result->message);
        $this->assertStringContainsString('1 missing', $result->message);
    }

    public function test_coverage_ignores_posts_that_are_taken_or_promised(): void
    {
        config(['freegle.monitoring.embeddings_min_coverage_percent' => 99]);
        $this->seedPost(Carbon::now()->subDays(2), true);
        $this->seedPost(Carbon::now()->subDays(2), false, 1, 0);
        $this->seedPost(Carbon::now()->subDays(2), false, 0, 1);

        $result = $this->check('embeddings:generate coverage')->evaluate(Carbon::now());

        $this->assertTrue($result->isOk(), $result->message);
    }

    public function test_lag_ok_when_new_posts_are_inside_the_grace_period(): void
    {
        config(['freegle.monitoring.embeddings_lag_threshold' => 0]);
        $this->seedPost(Carbon::now()->subMinutes(10), false);

        $result = $this->check('embeddings:generate')->evaluate(Carbon::now());

        $this->assertTrue($result->isOk(), $result->message);
    }

    public function test_lag_breaches_when_recent_posts_stay_unembedded(): void
    {
        config(['freegle.monitoring.embeddings_lag_threshold' => 1]);
        $this->seedPost(Carbon::now()->subHour(), false);
        $this->seedPost(Carbon::now()->subHours(2), false);

        $result = $this->check('embeddings:generate')->evaluate(Carbon::now());

        $this->assertTrue($result->isBreach(), $result->message);
    }

    public function test_lag_tolerates_up_to_the_threshold(): void
    {
        config(['freegle.monitoring.embeddings_lag_threshold' => 2]);
        $this->seedPost(Carbon::now()->subHour(), false);
        $this->seedPost(Carbon::now()->subHours(2), false);

        $result = $this->check('embeddings:generate')->evaluate(Carbon::now());

        $this->assertTrue($result->isOk(), $result->message);
    }

    public function test_lag_ignores_posts_older_than_the_lookback_and_embedded_posts(): void
    {
        config(['freegle.monitoring.embeddings_lag_threshold' => 0]);
        // A permanent straggler from last week must not hold the check red.
        $this->seedPost(Carbon::now()->subDays(7), false);
        $this->seedPost(Carbon::now()->subHour(), true);

        $result = $this->check('embeddings:generate')->evaluate(Carbon::now());

        $this->assertTrue($result->isOk(), $result->message);
    }

    /**
     * An edit drops the embedding so the post is embedded again from the new text. The post has
     * waited since the edit, not since it arrived (Sentry BATCH-9Z, ten posts edited at once).
     */
    public function test_lag_counts_an_edited_post_from_the_edit(): void
    {
        config(['freegle.monitoring.embeddings_lag_threshold' => 0]);
        $justEdited = $this->seedPost(Carbon::now()->subHours(5), false);
        DB::table('messages')->where('id', $justEdited)->update(['editedat' => Carbon::now()->subMinutes(2)]);

        $result = $this->check('embeddings:generate')->evaluate(Carbon::now());
        $this->assertTrue($result->isOk(), $result->message);

        // Edited long enough ago and still not embedded: that is a stuck embedder.
        DB::table('messages')->where('id', $justEdited)->update(['editedat' => Carbon::now()->subHour()]);

        $result = $this->check('embeddings:generate')->evaluate(Carbon::now());
        $this->assertTrue($result->isBreach(), $result->message);
    }

    /** A moderator approving or reverting a member's edit drops the embedding too, and stamps only messages_edits. */
    public function test_lag_counts_an_approved_or_reverted_edit_from_the_moderators_action(): void
    {
        config(['freegle.monitoring.embeddings_lag_threshold' => 0]);
        $approved = $this->seedPost(Carbon::now()->subHours(5), false);
        $reverted = $this->seedPost(Carbon::now()->subHours(5), false);
        DB::table('messages_edits')->insert([
            ['msgid' => $approved, 'byuser' => $this->user->id, 'approvedat' => Carbon::now()->subMinutes(2), 'revertedat' => null],
            ['msgid' => $reverted, 'byuser' => $this->user->id, 'approvedat' => null, 'revertedat' => Carbon::now()->subMinutes(2)],
        ]);

        $result = $this->check('embeddings:generate')->evaluate(Carbon::now());
        $this->assertTrue($result->isOk(), $result->message);

        // An hour after the moderator acted, both still lack an embedding: both count.
        DB::table('messages_edits')->where('msgid', $approved)->update(['approvedat' => Carbon::now()->subHour()]);
        DB::table('messages_edits')->where('msgid', $reverted)->update(['revertedat' => Carbon::now()->subHour()]);

        $result = $this->check('embeddings:generate')->evaluate(Carbon::now());
        $this->assertTrue($result->isBreach(), $result->message);
        $this->assertStringContainsString('2 pending', $result->message);
    }

    /** A post whose edit a moderator approved within the lookback counts, however old the post and the edit. */
    public function test_lag_looks_back_from_a_moderators_action_too(): void
    {
        config(['freegle.monitoring.embeddings_lag_threshold' => 0]);
        $old = $this->seedPost(Carbon::now()->subHours(10), false);
        DB::table('messages')->where('id', $old)->update(['editedat' => Carbon::now()->subHours(9)]);
        DB::table('messages_edits')->insert(['msgid' => $old, 'byuser' => $this->user->id, 'approvedat' => Carbon::now()->subHour()]);

        $result = $this->check('embeddings:generate')->evaluate(Carbon::now());
        $this->assertTrue($result->isBreach(), $result->message);
    }

    /** A post edited near the end of the lookback still counts, from its edit. */
    public function test_lag_looks_back_from_the_edit_too(): void
    {
        config(['freegle.monitoring.embeddings_lag_threshold' => 0]);
        $old = $this->seedPost(Carbon::now()->subHours(10), false);
        DB::table('messages')->where('id', $old)->update(['editedat' => Carbon::now()->subHour()]);

        $result = $this->check('embeddings:generate')->evaluate(Carbon::now());
        $this->assertTrue($result->isBreach(), $result->message);
    }

    /** A breach names the posts, not the messages_spatial rows, so they can be looked up. */
    public function test_lag_names_the_posts_it_counted(): void
    {
        config(['freegle.monitoring.embeddings_lag_threshold' => 0]);
        $msgid = $this->seedPost(Carbon::now()->subHour(), false);
        // In a fresh database the two ids can coincide, which would hide the wrong one being named.
        DB::table('messages_spatial')->where('msgid', $msgid)->update(['id' => DB::raw('id + 100000')]);
        $logged = [];
        \Illuminate\Support\Facades\Event::listen(\Illuminate\Log\Events\MessageLogged::class, function ($e) use (&$logged) {
            if (str_contains($e->message, 'embeddings:generate')) {
                $logged[] = $e->context['ids'] ?? null;
            }
        });

        $this->check('embeddings:generate')->evaluate(Carbon::now());

        $this->assertSame([[$msgid]], array_map(fn ($ids) => array_map('intval', $ids), $logged));
    }
}
