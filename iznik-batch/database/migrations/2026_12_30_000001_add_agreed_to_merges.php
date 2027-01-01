<?php

use Illuminate\Database\Migrations\Migration;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Schema;

/**
 * Adds six columns to merges for the first yes to a merge offer, which waits for the other
 * account rather than merging at once:
 *
 * - agreed: when the first yes came. NULL until then.
 * - agreedby: the account that said it. NULL when the link did not say which account it was.
 * - keepuser: the account to keep, as chosen with that yes.
 * - asked: when the other account was emailed to check. The week it has to answer runs from then.
 * - referred: when the offer was passed to a volunteer instead, because the other account can't be
 *   emailed. It never goes ahead by itself.
 * - secret: what each account's own link is made from. It never leaves the server. NULL on an
 *   older offer until a link is needed. Not merges.uid, which older emails sent to both accounts.
 *
 * Nullable columns added with ALGORITHM=INSTANT: a metadata-only change, no table rebuild.
 */
return new class extends Migration
{
    private const COLUMNS = [
        'agreed' => 'TIMESTAMP NULL DEFAULT NULL',
        'agreedby' => 'BIGINT UNSIGNED NULL DEFAULT NULL',
        'keepuser' => 'BIGINT UNSIGNED NULL DEFAULT NULL',
        'asked' => 'TIMESTAMP NULL DEFAULT NULL',
        'referred' => 'TIMESTAMP NULL DEFAULT NULL',
        'secret' => 'VARCHAR(64) NULL DEFAULT NULL',
    ];

    public function up(): void
    {
        foreach (self::COLUMNS as $column => $type) {
            if (!Schema::hasColumn('merges', $column)) {
                DB::statement("ALTER TABLE merges ADD COLUMN {$column} {$type}, ALGORITHM=INSTANT");
            }
        }
    }

    public function down(): void
    {
        foreach (array_keys(self::COLUMNS) as $column) {
            if (Schema::hasColumn('merges', $column)) {
                DB::statement("ALTER TABLE merges DROP COLUMN {$column}");
            }
        }
    }
};
