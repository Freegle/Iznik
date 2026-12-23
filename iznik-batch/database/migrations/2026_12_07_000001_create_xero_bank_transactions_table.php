<?php

use App\Models\XeroBankTransaction;
use Illuminate\Database\Migrations\Migration;
use Illuminate\Database\Schema\Blueprint;
use Illuminate\Support\Facades\Schema;

// One row per donation-coded Xero bank transaction that xero:import-donations has seen, with
// what became of it: recorded as a donation, matched but waiting for writes to be switched on,
// already recorded by hand, or left for a person to match.
return new class extends Migration
{
    public function up(): void
    {
        // Asked of the write node: the table may have been made by the raw SQL just before
        // the deploy, and Schema::hasTable asks the read node, which can be behind.
        if (XeroBankTransaction::tableExists()) {
            return;
        }

        Schema::create('xero_bank_transactions', function (Blueprint $table) {
            $table->id();
            $table->string('xero_id', 64)->unique();
            $table->string('contact_id', 64)->nullable()->index();
            $table->string('payer_name', 255);
            $table->string('payer_email', 255)->nullable();
            $table->string('reference', 255)->nullable();
            $table->decimal('amount', 10, 2);
            $table->date('transaction_date');
            $table->timestamp('xero_updated_at')->nullable();
            $table->string('outcome', 20)->index();
            $table->unsignedBigInteger('userid')->nullable()->index();
            $table->string('match_rule', 20)->nullable();
            $table->unsignedBigInteger('donationid')->nullable()->index();
            $table->timestamps();
        });
    }

    public function down(): void
    {
        Schema::dropIfExists('xero_bank_transactions');
    }
};
