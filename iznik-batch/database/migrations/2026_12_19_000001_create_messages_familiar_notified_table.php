<?php

use Illuminate\Database\Migrations\Migration;
use Illuminate\Database\Schema\Blueprint;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Schema;

/**
 * messages_familiar_notified: which post the familiar-posts mail (messages:familiar-posts) has told which member
 * about, and when. The unique (msgid, userid) stops a member hearing about the same post twice, and
 * (userid, mailed_at) answers the command's limits: once a day, two days a week.
 *
 * It starts with the last week of the notify arm's exposures from the experiment familiar-poster, so the limits
 * carry on across the change. Cascades away with the message or the member.
 */
return new class extends Migration
{
    public function up(): void
    {
        if (! Schema::hasTable('messages_familiar_notified')) {
            Schema::create('messages_familiar_notified', function (Blueprint $t) {
                $t->id();
                $t->unsignedBigInteger('msgid');
                $t->unsignedBigInteger('userid');
                $t->timestamp('mailed_at')->useCurrent();
                $t->unique(['msgid', 'userid']);
                $t->index(['userid', 'mailed_at']);
                $t->foreign('msgid')->references('id')->on('messages')->cascadeOnDelete();
                $t->foreign('userid')->references('id')->on('users')->cascadeOnDelete();
            });
        }

        if (Schema::hasTable('ux_experiment_exposures')) {
            DB::statement(
                "INSERT IGNORE INTO messages_familiar_notified (msgid, userid, mailed_at)
                 SELECT e.subject_id, e.userid, e.exposed_at
                 FROM ux_experiment_exposures e
                 JOIN messages m ON m.id = e.subject_id
                 JOIN users u ON u.id = e.userid
                 WHERE e.experiment = 'familiar-poster' AND e.arm = 'notify' AND e.subject_type = 'post'
                   AND e.exposed_at >= NOW() - INTERVAL 7 DAY"
            );
        }
    }

    public function down(): void
    {
        Schema::dropIfExists('messages_familiar_notified');
    }
};
