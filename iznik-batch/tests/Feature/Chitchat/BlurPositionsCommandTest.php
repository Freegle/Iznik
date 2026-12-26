<?php

namespace Tests\Feature\Chitchat;

use App\Console\Commands\Chitchat\BlurPositionsCommand;
use App\Support\LocationBlur;
use Illuminate\Support\Facades\DB;
use Tests\TestCase;

class BlurPositionsCommandTest extends TestCase
{
    protected function setUp(): void
    {
        parent::setUp();
        config(['freegle.location_blur_key' => 'a key for the tests']);
        DB::table('config')->where('key', BlurPositionsCommand::DONE_KEY)->delete();
        // Threads left by other tests are not this one's business.
        DB::table('config')->insert(['key' => BlurPositionsCommand::DONE_KEY, 'value' => (string) (DB::table('newsfeed')->max('id') ?? 0)]);
    }

    private function thread(int $userid, float $lat, float $lng): int
    {
        DB::insert("INSERT INTO newsfeed (userid, type, message, timestamp, position) VALUES (?, 'Message', 'Hello', '2026-11-01 09:00:00', ST_GeomFromText(?, 3857))", [$userid, "POINT($lng $lat)"]);

        return (int) DB::getPdo()->lastInsertId();
    }

    private function at(int $id): array
    {
        $r = DB::selectOne('SELECT ST_Y(position) AS lat, ST_X(position) AS lng, timestamp FROM newsfeed WHERE id = ?', [$id]);
        $this->assertSame('2026-11-01 09:00:00', (string) $r->timestamp, 'its date is left alone');

        return [round((float) $r->lat, 6), round((float) $r->lng, 6)];
    }

    public function test_it_moves_each_older_thread_once_and_leaves_newer_ones(): void
    {
        $user = $this->createTestUser();
        $old = $this->thread($user->id, 53.4084, -2.9916);
        $nowhere = $this->thread($user->id, 0, 0);
        $new = $this->thread($user->id, 53.4084, -2.9916);

        $this->artisan('chitchat:blur-positions', ['--upto' => $nowhere, '--dry-run' => true])->assertSuccessful();
        $this->assertSame([53.4084, -2.9916], $this->at($old), 'a dry run moves nothing');

        $this->artisan('chitchat:blur-positions', ['--upto' => $nowhere, '--sleep-ms' => 0])->expectsOutputToContain('Moved 1.')->assertSuccessful();
        $shown = array_map(fn ($v) => round($v, 3), LocationBlur::point($user->id, 53.4084, -2.9916));
        $this->assertSame($shown, $this->at($old));
        $this->assertSame([0.0, 0.0], $this->at($nowhere));
        $this->assertSame([53.4084, -2.9916], $this->at($new));

        // Even from the beginning again, it leaves the ones already moved.
        DB::table('config')->where('key', BlurPositionsCommand::DONE_KEY)->update(['value' => (string) ($old - 1)]);
        $this->artisan('chitchat:blur-positions', ['--upto' => $new, '--sleep-ms' => 0])->expectsOutputToContain('Moved 1.')->assertSuccessful();
        $this->assertSame($shown, $this->at($old), 'not moved again');
        $this->assertSame($shown, $this->at($new), 'the newer one, now asked for, is');
    }

    public function test_it_works_through_more_than_one_chunk(): void
    {
        $user = $this->createTestUser();
        $ids = array_map(fn () => $this->thread($user->id, 53.4084, -2.9916), range(1, 205));

        $this->artisan('chitchat:blur-positions', ['--upto' => end($ids), '--sleep-ms' => 0])->expectsOutputToContain('Moved 205.')->assertSuccessful();

        $shown = array_map(fn ($v) => round($v, 3), LocationBlur::point($user->id, 53.4084, -2.9916));
        foreach ([$ids[0], $ids[199], $ids[200], $ids[204]] as $id) {
            $this->assertSame($shown, $this->at($id));
        }
        $this->assertSame((string) end($ids), DB::table('config')->where('key', BlurPositionsCommand::DONE_KEY)->value('value'));
    }

    public function test_it_needs_to_know_where_to_stop_and_a_key(): void
    {
        $this->artisan('chitchat:blur-positions')->assertFailed();
        config(['freegle.location_blur_key' => '']);
        $this->artisan('chitchat:blur-positions', ['--upto' => 1])->assertFailed();
    }
}
