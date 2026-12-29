<?php

use Illuminate\Database\Migrations\Migration;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Schema;

/**
 * An index for finding the live volunteering opportunities.
 *
 * The API looks for national opportunities, the ones in no community, each time a member's list is fetched. With
 * nothing to find the live ones by, it read the whole table every time: 17,000 rows for about 250 live ones.
 *
 * Production SQL: 2026_12_29_000001_add_volunteering_live_index_migration.sql
 */
return new class extends Migration
{
    private const INDEX = 'volunteering_live';

    public function up(): void
    {
        if (! $this->indexExists()) {
            DB::statement('ALTER TABLE volunteering ADD INDEX '.self::INDEX.' (expired, deleted), ALGORITHM=INPLACE, LOCK=NONE');
        }
    }

    public function down(): void
    {
        if ($this->indexExists()) {
            DB::statement('ALTER TABLE volunteering DROP INDEX '.self::INDEX);
        }
    }

    private function indexExists(): bool
    {
        return Schema::hasIndex('volunteering', self::INDEX);
    }
};
