<?php

use Illuminate\Database\Migrations\Migration;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Schema;

/**
 * An index on rippling_reach_leaves that answers the routing server's question by itself.
 *
 * The routing server asks which posts can reach an area, by leaf (the area) and fp (the build of the map). The old
 * index had the leaf and the post but not the fp, so MySQL went to the table for each row just to read it, and the
 * half that belong to the previous build were thrown away. With the fp in the index it reads only the rows that count
 * and never the table.
 *
 * Production SQL: 2026_12_29_000002_index_reach_leaves_by_build_migration.sql
 */
return new class extends Migration
{
    private const TABLE = 'rippling_reach_leaves';

    public function up(): void
    {
        if (! Schema::hasIndex(self::TABLE, 'leaf_fp_msgid')) {
            DB::statement('ALTER TABLE '.self::TABLE.' ADD INDEX leaf_fp_msgid (leaf, fp, msgid), ALGORITHM=INPLACE, LOCK=NONE');
        }
        if (Schema::hasIndex(self::TABLE, 'leaf_msgid')) {
            DB::statement('ALTER TABLE '.self::TABLE.' DROP INDEX leaf_msgid, ALGORITHM=INPLACE, LOCK=NONE');
        }
    }

    public function down(): void
    {
        if (! Schema::hasIndex(self::TABLE, 'leaf_msgid')) {
            DB::statement('ALTER TABLE '.self::TABLE.' ADD INDEX leaf_msgid (leaf, msgid), ALGORITHM=INPLACE, LOCK=NONE');
        }
        if (Schema::hasIndex(self::TABLE, 'leaf_fp_msgid')) {
            DB::statement('ALTER TABLE '.self::TABLE.' DROP INDEX leaf_fp_msgid, ALGORITHM=INPLACE, LOCK=NONE');
        }
    }
};
