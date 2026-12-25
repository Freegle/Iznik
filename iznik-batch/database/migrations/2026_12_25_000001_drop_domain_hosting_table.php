<?php

use Illuminate\Database\Migrations\Migration;
use Illuminate\Support\Facades\Schema;

/**
 * domain_hosting held what a nightly scan found out about web domains, for the krystal-hosting-ad experiment. The
 * experiment ended without a clear result and its code is gone, so nothing reads or writes the table.
 */
return new class extends Migration
{
    public function up(): void
    {
        Schema::dropIfExists('domain_hosting');
    }

    public function down(): void
    {
        // Nothing reads it, and a scan could fill it again.
    }
};
