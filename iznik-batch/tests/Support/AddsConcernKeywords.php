<?php

namespace Tests\Support;

use Illuminate\Support\Facades\DB;

trait AddsConcernKeywords
{
    /** Add a Freegle-wide keyword, as ModTools does. */
    protected function addConcernKeyword(
        string $keyword,
        string $action = 'block',
        ?string $category = null,
        string $matchMode = 'literal',
        ?string $exclude = null
    ): void {
        DB::table('concern_keywords')->updateOrInsert(
            ['keyword' => $keyword, 'scope' => 'global', 'group_id' => 0],
            [
                'category' => $category ?? ($action === 'block' ? 'scam' : 'review'),
                'match_mode' => $matchMode,
                'action' => $action,
                'exclude' => $exclude,
            ]
        );
    }
}
