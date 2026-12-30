<?php

namespace Tests\Feature\Merge;

use App\Services\Merge\MergeOfferKeys;
use Illuminate\Http\Client\Request;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Http;
use Tests\TestCase;

class CompleteAgreedMergesCommandTest extends TestCase
{
    private const URL = 'https://api.example.com/apiv2';

    protected function setUp(): void
    {
        parent::setUp();
        config()->set('freegle.api.v2_url', self::URL);
    }

    private function offer(array $extra = []): int
    {
        $u1 = $this->createTestUser();
        $u2 = $this->createTestUser();

        return DB::table('merges')->insertGetId(array_merge([
            'user1' => $u1->id,
            'user2' => $u2->id,
            'offeredby' => $u1->id,
            'secret' => bin2hex(random_bytes(16)),
            'agreed' => DB::raw('NOW() - INTERVAL 8 DAY'),
            'asked' => DB::raw('NOW() - INTERVAL 8 DAY'),
            'agreedby' => $u1->id,
            'keepuser' => $u1->id,
        ], $extra));
    }

    /** @return array<int> the offer ids the command asked the API to complete */
    private function completed(): array
    {
        $ids = [];
        Http::assertSent(function (Request $request) use (&$ids) {
            $ids[] = (int) $request['id'];

            return true;
        });

        return $ids;
    }

    public function test_asks_the_api_to_complete_each_due_offer_with_the_batch_key(): void
    {
        Http::fake([self::URL . '/merge' => Http::response(['ret' => 0], 200)]);
        $id = $this->offer();
        $secret = DB::table('merges')->where('id', $id)->value('secret');

        $this->artisan('merges:complete-agreed')
            ->expectsOutputToContain('merged: 1')
            ->assertSuccessful();

        Http::assertSent(fn (Request $r) => $r->url() === self::URL . '/merge'
            && $r->method() === 'POST'
            && (int) $r['id'] === $id
            && $r['action'] === 'Complete'
            && $r['uid'] === MergeOfferKeys::key($secret, $id, 'complete')
            && !str_contains($r->body(), $secret));
    }

    public function test_offers_not_yet_due_answered_or_without_a_yes_are_left_alone(): void
    {
        Http::fake([self::URL . '/merge' => Http::response(['ret' => 0], 200)]);
        $this->offer(['asked' => DB::raw('NOW() - INTERVAL 6 DAY')]);
        $this->offer(['asked' => null]);
        $this->offer(['accepted' => now()]);
        $this->offer(['rejected' => now()]);
        $this->offer(['agreed' => null, 'asked' => null, 'agreedby' => null, 'keepuser' => null]);
        $due = $this->offer();

        $this->artisan('merges:complete-agreed')->assertSuccessful();

        $this->assertSame([$due], $this->completed());
    }

    /** @return array<array<string, mixed>> the checks queued for an offer */
    private function checksQueued(int $id): array
    {
        return DB::table('background_tasks')->where('task_type', 'email_merge_check')
            ->where('data->merge_id', $id)->pluck('data')->map(fn ($d) => json_decode($d, true))->all();
    }

    public function test_it_asks_again_once_a_day_when_the_other_account_was_never_emailed(): void
    {
        Http::fake();
        $twoDays = DB::raw('NOW() - INTERVAL 2 DAY');
        $id = $this->offer(['agreed' => $twoDays, 'asked' => null]);
        $offer = DB::table('merges')->where('id', $id)->first();
        $oldLink = $this->offer(['agreed' => $twoDays, 'asked' => null, 'agreedby' => null]);
        $old = DB::table('merges')->where('id', $oldLink)->first();
        $justNow = $this->offer(['agreed' => now(), 'asked' => null]);
        $asked = $this->offer(['agreed' => $twoDays, 'asked' => $twoDays]);
        $turnedDown = $this->offer(['agreed' => $twoDays, 'asked' => null, 'rejected' => now()]);
        $withVolunteer = $this->offer(['agreed' => $twoDays, 'asked' => null, 'referred' => $twoDays]);

        $this->artisan('merges:complete-agreed', ['--dry-run' => true])->expectsOutputToContain('to ask again: 2')->assertSuccessful();
        $this->assertSame([], $this->checksQueued($id), 'a dry run queues nothing');

        $this->artisan('merges:complete-agreed')->expectsOutputToContain('asked again: 2')->assertSuccessful();
        $this->artisan('merges:complete-agreed')->expectsOutputToContain('asked again: 0')->assertSuccessful();

        $this->assertEquals([['merge_id' => $id, 'to' => [$offer->user2], 'asker' => $offer->user1]], $this->checksQueued($id));
        $this->assertEquals([['merge_id' => $oldLink, 'to' => [$old->user1, $old->user2], 'asker' => 0]], $this->checksQueued($oldLink));
        foreach ([$justNow, $asked, $turnedDown, $withVolunteer] as $other) {
            $this->assertSame([], $this->checksQueued($other));
        }

        // A day later the queue still has not got to them: asking again would send two emails.
        $tasks = fn () => DB::table('background_tasks')->where('task_type', 'email_merge_check');
        $tasks()->update(['created_at' => DB::raw('NOW() - INTERVAL 25 HOUR')]);
        $this->artisan('merges:complete-agreed')->expectsOutputToContain('asked again: 0')->assertSuccessful();

        // They failed: ask again.
        $tasks()->update(['failed_at' => now()]);
        $this->artisan('merges:complete-agreed')->expectsOutputToContain('asked again: 2')->assertSuccessful();
        Http::assertNothingSent();
    }

    public function test_dry_run_counts_and_calls_nothing(): void
    {
        Http::fake();
        $this->offer();

        $this->artisan('merges:complete-agreed', ['--dry-run' => true])
            ->expectsOutputToContain('DRY RUN')
            ->expectsOutputToContain('due: 1')
            ->assertSuccessful();

        Http::assertNothingSent();
    }

    public function test_one_failure_does_not_stop_the_rest_and_is_tried_again_next_time(): void
    {
        $failing = $this->offer();
        $ok = $this->offer();
        Http::fake(function (Request $r) use ($failing) {
            return (int) $r['id'] === $failing
                ? Http::response(['message' => 'database away'], 503)
                : Http::response(['ret' => 0], 200);
        });

        $this->artisan('merges:complete-agreed')
            ->expectsOutputToContain('failed: 1')
            ->assertFailed();

        $this->assertEqualsCanonicalizing([$failing, $ok], $this->completed());
        $this->assertNull(DB::table('merges')->where('id', $failing)->value('rejected'), 'left to try again');
    }

    public function test_an_offer_the_api_closes_is_not_tried_again(): void
    {
        $id = $this->offer();
        // The API closes an offer whose accounts can no longer be merged, then refuses.
        Http::fake(function (Request $r) use ($id) {
            DB::table('merges')->where('id', $id)->update(['rejected' => now()]);

            return Http::response(['message' => 'One of these accounts has asked not to be merged.'], 400);
        });

        $this->artisan('merges:complete-agreed')
            ->expectsOutputToContain('refused: 1')
            ->assertSuccessful();

        $this->artisan('merges:complete-agreed')->assertSuccessful();
        Http::assertSentCount(1);
    }

    public function test_a_request_the_api_cannot_read_leaves_the_offer_open_to_try_again(): void
    {
        $id = $this->offer();
        Http::fake([self::URL . '/merge' => Http::response(['message' => 'Missing parameters'], 400)]);

        $this->artisan('merges:complete-agreed')
            ->expectsOutputToContain('failed: 1')
            ->assertFailed();

        $this->assertNull(DB::table('merges')->where('id', $id)->value('rejected'), 'only the API closes an offer');

        $this->artisan('merges:complete-agreed')->assertFailed();
        Http::assertSentCount(2);
    }

    public function test_it_is_scheduled_hourly(): void
    {
        $events = collect(app(\Illuminate\Console\Scheduling\Schedule::class)->events())
            ->filter(fn ($e) => str_contains($e->command ?? '', 'merges:complete-agreed'));

        $this->assertCount(1, $events);
        $this->assertSame('0 * * * *', $events->first()->expression);
    }
}
