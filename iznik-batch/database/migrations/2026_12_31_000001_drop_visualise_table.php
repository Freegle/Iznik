<?php

use Illuminate\Database\Migrations\Migration;
use Illuminate\Support\Facades\Schema;

/**
 * Drops visualise, which held who gave each item to whom, for a homepage map that is no longer
 * shown. Nothing reads or writes it now.
 */
return new class extends Migration
{
    public function up(): void
    {
        Schema::dropIfExists('visualise');
    }

    public function down(): void
    {
        // The rows are gone with the table, and nothing would fill it again.
    }
};
