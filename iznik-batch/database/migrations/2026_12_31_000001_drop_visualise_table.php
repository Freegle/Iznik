<?php

use Illuminate\Database\Migrations\Migration;
use Illuminate\Support\Facades\Schema;

/**
 * Drops visualise, which holds who gave each item to whom. Nothing reads or writes it.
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
