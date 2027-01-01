<?php

namespace Tests\Unit\Services;

use App\Models\Group;
use App\Models\Membership;
use App\Models\User;
use App\Services\UnifiedDigestService;
use Illuminate\Support\Facades\DB;
use Tests\TestCase;

/**
 * The immediate mails ask each community, many times a day, for the posts since the last one mailed. What that
 * costs must depend on how many are new, not on how many the community has ever had.
 */
class ImmediateDigestCursorTest extends TestCase
{
    private const CURSOR = '2026-06-10 12:00:00';

    private User $poster;

    private Group $group;

    protected function setUp(): void
    {
        parent::setUp();
        $this->poster = $this->createTestUser();
        $this->group = $this->createTestGroup();
    }

    private function postAt(string $arrival): int
    {
        $id = $this->createTestMessage($this->poster, $this->group)->id;
        DB::table('messages_groups')->where('msgid', $id)->update(['arrival' => $arrival, 'collection' => 'Approved', 'deleted' => 0]);

        return $id;
    }

    private function invoke(string $method, mixed ...$args): mixed
    {
        return (new \ReflectionMethod(UnifiedDigestService::class, $method))->invoke(app(UnifiedDigestService::class), ...$args);
    }

    private function postsSince(int $cursorMsgid): array
    {
        return $this->invoke('getGroupMessagesSinceCursor', $this->group->id, self::CURSOR, $cursorMsgid)->pluck('mg_msgid')->all();
    }

    private function rowsRead(callable $f): int
    {
        $read = fn (): int => array_sum(array_column(DB::select("SHOW SESSION STATUS LIKE 'Handler_read%'"), 'Value'));
        $before = $read();
        $f();

        return $read() - $before;
    }

    public function test_it_finds_the_posts_after_the_cursor_and_those_of_the_same_second_with_a_higher_id(): void
    {
        $this->postAt('2026-06-10 11:59:59');
        $sameSecond = $this->postAt(self::CURSOR);
        $sameSecondLater = $this->postAt(self::CURSOR);
        $after = $this->postAt('2026-06-10 12:00:01');

        $this->assertSame([$sameSecondLater, $after], $this->postsSince($sameSecond));
        $this->assertSame([$after], $this->postsSince($sameSecondLater));
    }

    public function test_the_cursor_moves_to_the_newest_post(): void
    {
        $first = $this->postAt(self::CURSOR);
        $this->postAt('2026-06-10 12:00:01');
        $newest = $this->postAt('2026-06-10 12:00:05');
        DB::table('groups_digests')->insert([
            'groupid' => $this->group->id, 'frequency' => Membership::EMAIL_FREQUENCY_IMMEDIATE, 'msgid' => $first, 'msgdate' => self::CURSOR,
        ]);

        $this->invoke('advanceCursorPastExcluded', $this->group->id, self::CURSOR, $first, false);

        $row = DB::table('groups_digests')->where('groupid', $this->group->id)->first();
        $this->assertSame($newest, (int) $row->msgid);
    }

    /**
     * Gives the community this many posts from before the cursor, by copying one.
     */
    private function giveItAHistory(int $msgid, int $posts): void
    {
        $newest = (int) DB::table('messages')->max('id');
        DB::insert('INSERT INTO messages (fromuser, type, subject, textbody, message, arrival)
            WITH RECURSIVE n (i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < ?)
            SELECT fromuser, type, subject, textbody, message, ? FROM messages JOIN n WHERE id = ?', [$posts, '2026-05-01 09:00:00', $msgid]);
        DB::insert('INSERT INTO messages_groups (msgid, groupid, arrival, collection, deleted)
            SELECT id, ?, arrival, ?, 0 FROM messages WHERE id > ? AND fromuser = ?', [$this->group->id, 'Approved', $newest, $this->poster->id]);
    }

    public function test_the_posts_before_the_cursor_are_not_read(): void
    {
        DB::statement('SET SESSION cte_max_recursion_depth = 5000');
        $last = $this->postAt(self::CURSOR);
        $after = $this->postAt('2026-06-10 12:00:01');
        $this->giveItAHistory($last, 3000);

        $this->assertSame([$after], $this->postsSince($last));
        $this->assertLessThan(200, $this->rowsRead(fn () => $this->postsSince($last)));
        $this->assertLessThan(200, $this->rowsRead(
            fn () => $this->invoke('advanceCursorPastExcluded', $this->group->id, self::CURSOR, $last, true)
        ));
    }
}
