<?php

namespace Tests\Unit\Commands\Discourse;

use App\Console\Commands\Discourse\PurgeSuggestionsCommand;
use Illuminate\Console\Scheduling\Schedule;
use Illuminate\Support\Facades\DB;
use Tests\TestCase;

class PurgeSuggestionsCommandTest extends TestCase
{
    private int $next = 900000000;

    private function suggestion(string $status, string $age): int
    {
        $postid = $this->next++;

        return DB::table('forum_reply_suggestions')->insertGetId([
            'topicid' => 1,
            'postid' => $postid,
            'postnumber' => 2,
            'lastpostnumber' => 2,
            'topictitle' => 'A topic',
            'author' => 'poster',
            'excerpt' => 'Some words',
            'quote' => 'Some',
            'kind' => 'Answer',
            'suggestion' => 'A reply',
            'status' => $status,
            'created_at' => DB::raw("NOW() - INTERVAL {$age}"),
        ]);
    }

    private function exists(int $id): bool
    {
        return DB::table('forum_reply_suggestions')->where('id', $id)->exists();
    }

    public function test_old_rows_go_and_recent_rows_stay(): void
    {
        $old = $this->suggestion('Pending', '32 DAY');
        $recent = $this->suggestion('Pending', '30 DAY');

        $this->artisan('discourse:purge-suggestions')->assertSuccessful();

        $this->assertFalse($this->exists($old));
        $this->assertTrue($this->exists($recent));
    }

    public function test_every_status_is_purged_by_age(): void
    {
        $old = [];
        $recent = [];
        foreach (['Pending', 'Sending', 'Sent', 'Discarded', 'Superseded'] as $status) {
            $old[] = $this->suggestion($status, '40 DAY');
            $recent[] = $this->suggestion($status, '1 DAY');
        }

        $this->artisan('discourse:purge-suggestions')->assertSuccessful();

        foreach ($old as $id) {
            $this->assertFalse($this->exists($id));
        }
        foreach ($recent as $id) {
            $this->assertTrue($this->exists($id));
        }
    }

    public function test_more_than_one_chunk_is_deleted(): void
    {
        $rows = [];
        for ($i = 0; $i < 1203; $i++) {
            $rows[] = [
                'topicid' => 1, 'postid' => $this->next++, 'postnumber' => 2, 'lastpostnumber' => 2,
                'topictitle' => 'A topic', 'author' => 'poster', 'excerpt' => 'Some words',
                'quote' => 'Some', 'kind' => 'Answer', 'suggestion' => 'A reply',
                'status' => 'Sent', 'created_at' => now()->subDays(50),
            ];
        }
        foreach (array_chunk($rows, 300) as $chunk) {
            DB::table('forum_reply_suggestions')->insert($chunk);
        }
        $recent = $this->suggestion('Pending', '1 DAY');

        $this->artisan('discourse:purge-suggestions')
            ->expectsOutputToContain('Deleted 1203 ')
            ->assertSuccessful();

        $this->assertSame(1, DB::table('forum_reply_suggestions')->count());
        $this->assertTrue($this->exists($recent));
    }

    public function test_retention_comes_from_config(): void
    {
        config(['freegle.forum_helper.retention_days' => 7]);
        $old = $this->suggestion('Pending', '8 DAY');
        $recent = $this->suggestion('Pending', '6 DAY');

        $this->artisan('discourse:purge-suggestions')->assertSuccessful();

        $this->assertFalse($this->exists($old));
        $this->assertTrue($this->exists($recent));
    }

    public function test_default_retention_is_31_days(): void
    {
        $this->assertSame(31, config('freegle.forum_helper.retention_days'));
    }

    public function test_it_is_scheduled_daily_at_0250_and_is_on_the_cron_tab(): void
    {
        $event = collect($this->app->make(Schedule::class)->events())
            ->first(fn ($e) => str_contains($e->command ?? '', 'discourse:purge-suggestions'));

        $this->assertNotNull($event, 'discourse:purge-suggestions is not scheduled');
        $this->assertSame('50 2 * * *', $event->expression);
        $this->assertSame('Forum Reply Suggestions Purge', PurgeSuggestionsCommand::CRON_TAB_NAME);
        $this->assertSame('Cleanup', PurgeSuggestionsCommand::CRON_TAB_CATEGORY);
    }
}
