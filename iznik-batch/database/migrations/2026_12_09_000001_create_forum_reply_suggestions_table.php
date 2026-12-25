<?php

use Illuminate\Database\Migrations\Migration;
use Illuminate\Database\Schema\Blueprint;
use Illuminate\Support\Facades\Schema;

/**
 * One row per reply the forum helper has drafted for a forum post, for a person to read, edit and
 * send, discard or copy in the ModTools Support tab. A row of kind Fault is not a reply: its suggestion
 * is a question for the AI Support Helper about a fault somebody reported, and it is never posted. It is a work queue and not an archive: the
 * forum helper service deposits a row through the Go API, and discourse:purge-suggestions deletes
 * rows once they are older than the retention period (31 days by default).
 *
 * excerpt is the poster's own words, clipped, so the reviewer can see what is being answered
 * without leaving ModTools. sources and warnings are JSON lists held as text, as
 * support_ai_runs.transcript is.
 *
 * status: Pending waits for a person. Sending means a send was started and is in flight, or its
 * outcome is unknown. Sent, Discarded (by a person) and Superseded (replaced by a newer suggestion
 * for the topic, or withdrawn because the conversation moved on) are final, and so is Done, which a
 * person gives a fault once it has been dealt with.
 *
 * Production SQL: 2026_12_09_000001_create_forum_reply_suggestions_table_migration.sql
 */
return new class extends Migration
{
    public function up(): void
    {
        if (Schema::hasTable('forum_reply_suggestions')) {
            return;
        }

        Schema::create('forum_reply_suggestions', function (Blueprint $table) {
            $table->bigIncrements('id');
            // The forum topic, the post the reply answers, and that post's number in the topic.
            $table->unsignedInteger('topicid');
            $table->unsignedInteger('postid');
            $table->unsignedInteger('postnumber');
            // Highest post number in the topic when the reply was drafted, so a newer post shows.
            $table->unsignedInteger('lastpostnumber');
            $table->string('topictitle', 255);
            $table->string('category', 80)->nullable();
            // Forum username of the poster, and whether they are on the support team or the Geeks.
            $table->string('author', 80);
            $table->boolean('authorteam')->default(false);
            // The poster's Freegle account, when the forum could say, so the tab can tell somebody that a
            // reply is to their own post. No foreign key: the id comes from the forum.
            $table->unsignedBigInteger('authorid')->nullable();
            $table->text('excerpt');
            // A short safe extract of the post, quoted in the reply. Empty for a fault.
            $table->string('quote', 400);
            $table->enum('kind', ['Answer', 'Question', 'Escalate', 'Fault']);
            $table->text('suggestion');
            // The helper's note to the reviewer.
            $table->text('notes')->nullable();
            // JSON list of {title,url}.
            $table->text('sources')->nullable();
            // JSON list of strings: things to check before sending.
            $table->text('warnings')->nullable();
            $table->enum('status', ['Pending', 'Sending', 'Sent', 'Discarded', 'Superseded', 'Done'])->default('Pending');
            $table->string('statusreason', 255)->nullable();
            // The text actually sent, which may differ from the suggestion.
            $table->text('reply')->nullable();
            $table->unsignedBigInteger('decidedby')->nullable();
            $table->timestamp('decided_at')->nullable();
            // The forum post created by Send.
            $table->unsignedInteger('forumpostid')->nullable();
            $table->timestamp('created_at')->useCurrent();
            $table->timestamp('updated_at')->useCurrent()->useCurrentOnUpdate();

            // One post can have a reply and a fault, and never two of either: two replies could both be sent.
            // MySQL works this out from kind, so nothing can store the two out of step.
            $table->boolean('isfault')->storedAs("`kind` = 'Fault'");
            $table->unique(['postid', 'isfault'], 'forum_reply_suggestions_postid_isfault_unique');
            $table->index(['status', 'created_at'], 'forum_reply_suggestions_status_created');
            $table->index('topicid', 'forum_reply_suggestions_topicid');
            $table->index('created_at', 'forum_reply_suggestions_created_at');
            $table->foreign('decidedby', 'forum_reply_suggestions_decidedby_foreign')
                ->references('id')->on('users')->onDelete('set null');
        });
    }

    public function down(): void
    {
        Schema::dropIfExists('forum_reply_suggestions');
    }
};
