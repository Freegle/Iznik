<?php

use Illuminate\Database\Migrations\Migration;
use Illuminate\Database\Schema\Blueprint;
use Illuminate\Support\Facades\Schema;

// What the SysAdmin Cron Jobs tab lists. cron:publish-tab rebuilds it from the schedule and the
// OnCronJobsTab trait on each command, so the Go API no longer keeps its own list.
return new class extends Migration
{
    public function up(): void
    {
        if (Schema::hasTable('cron_job_registry')) {
            return;
        }

        Schema::create('cron_job_registry', function (Blueprint $table) {
            $table->id();
            $table->string('command', 191)->unique();
            $table->string('name', 191);
            $table->text('description');
            $table->string('schedule', 191);
            $table->unsignedInteger('interval_minutes');
            $table->string('category', 64);
            $table->boolean('active')->default(true);
            $table->unsignedInteger('position')->default(0);
            $table->timestamp('updated_at')->useCurrent()->useCurrentOnUpdate();
        });
    }

    public function down(): void
    {
        Schema::dropIfExists('cron_job_registry');
    }
};
