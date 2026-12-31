<?php

use Illuminate\Database\Migrations\Migration;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Schema;

/**
 * Adds sessions.unproven: 1 on a session made by posting without signing in, with an address that had no
 * account. Nobody had proved the address then, so the first emailed sign-in link or social sign-in for the
 * account ends these sessions. NULL on every other session, which is never ended by this.
 *
 * A nullable column added with ALGORITHM=INSTANT: a metadata-only change, no table rebuild.
 */
return new class extends Migration
{
    public function up(): void
    {
        if (!Schema::hasColumn('sessions', 'unproven')) {
            DB::statement('ALTER TABLE sessions ADD COLUMN unproven TINYINT UNSIGNED NULL DEFAULT NULL, ALGORITHM=INSTANT');
        }
    }

    public function down(): void
    {
        if (Schema::hasColumn('sessions', 'unproven')) {
            DB::statement('ALTER TABLE sessions DROP COLUMN unproven, ALGORITHM=INSTANT');
        }
    }
};
