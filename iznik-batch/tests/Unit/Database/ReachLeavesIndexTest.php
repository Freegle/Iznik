<?php

namespace Tests\Unit\Database;

use Illuminate\Support\Facades\DB;
use Tests\TestCase;

class ReachLeavesIndexTest extends TestCase
{
    /**
     * The routing server's query (leafRowLoader in iznik-routing-go/reach_eval.go).
     */
    private const QUERY = 'SELECT msgid FROM rippling_reach_leaves WHERE leaf = ? AND (fp IS NULL OR fp IN (?))';

    public function test_finding_the_posts_that_reach_an_area_uses_only_the_index_and_only_the_current_build(): void
    {
        $user = $this->createTestUser();
        $group = $this->createTestGroup();
        $rows = [];
        $posts = [];
        for ($i = 0; $i < 40; $i++) {
            $posts[] = $msgid = $this->createTestMessage($user, $group)->id;
            foreach ([101, 102, 103, 104] as $leaf) {
                $rows[] = ['msgid' => $msgid, 'leaf' => $leaf, 'fp' => 1];
                $rows[] = ['msgid' => $msgid, 'leaf' => $leaf, 'fp' => 2];
            }
        }
        DB::table('rippling_reach_leaves')->insert($rows);
        // One post not yet marked with a build.
        DB::table('rippling_reach_leaves')->where(['msgid' => $posts[0], 'leaf' => 102, 'fp' => 2])->update(['fp' => null]);

        $plan = DB::selectOne('EXPLAIN '.self::QUERY, [102, 2]);
        $this->assertSame('leaf_fp_msgid', $plan->key);
        $this->assertStringContainsString('Using index', $plan->Extra);

        $before = $this->rowsRead();
        $found = array_column(DB::select(self::QUERY, [102, 2]), 'msgid');
        $read = $this->rowsRead() - $before;

        $this->assertEqualsCanonicalizing($posts, $found);
        $this->assertLessThan(60, $read, 'the 40 rows of the other build are not read');
    }

    private function rowsRead(): int
    {
        return array_sum(array_column(DB::select("SHOW SESSION STATUS LIKE 'Handler_read%'"), 'Value'));
    }
}
