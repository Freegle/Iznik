<?php

use Illuminate\Database\Migrations\Migration;
use Illuminate\Support\Facades\Schema;

/**
 * concern_keywords is the only Freegle-wide keyword list. The two tables it replaced were left behind, and
 * code that still read them ignored every keyword added since.
 */
return new class extends Migration
{
    public function up(): void
    {
        Schema::dropIfExists('spam_keywords');
        Schema::dropIfExists('worrywords');
    }

    public function down(): void
    {
        // Nothing reads them, and their rows are in concern_keywords.
    }
};
