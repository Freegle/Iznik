<?php

namespace App\Services;

use App\Models\BackgroundTask;
use App\Models\ChatMessage;
use App\Models\ChatRoom;
use App\Models\Message;
use App\Services\FirstReply\FreegleUserService;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Log;

/**
 * The single place a post's visibility changes because it was taken down or
 * restored. Callers are: ContentCheckService (a danger signal on arrival),
 * ReportResolutionService (a report reaches quorum), AutoApproveService (a
 * held post it will not approve), and the tell_poster background task for
 * actions taken through ModTools' PATCH /message, so the same "poster told"
 * message goes out however the takedown was decided.
 *
 * Nothing here waits for a person: a takedown is immediate and always comes
 * with a reason the poster can act on, sent from Freegle into their chat with
 * the volunteers (tell()). A moderator can restore at any time.
 */
class TakedownService
{
    /**
     * Mark a post taken down and tell the poster why. Safe to call more than
     * once (e.g. a second, different reason arrives) — the reason is
     * appended and the poster is only notified the first time a message
     * moves from live to taken down.
     */
    public function takeDown(int $msgid, string $why, ?int $by = null): bool
    {
        $message = Message::find($msgid);

        if (! $message) {
            Log::warning("TakedownService::takeDown: message #{$msgid} not found");

            return false;
        }

        $alreadyDown = $message->deleted !== null;

        $existing = $message->contentcheck_reasons
            ? (json_decode($message->contentcheck_reasons, true) ?: [])
            : [];

        $message->deleted = now();
        // The time of the decision. Reports made before it are not counted again if the post is
        // restored (ReportResolutionService).
        $message->rejectedat = now();
        $message->collection = Message::COLLECTION_REJECTED;
        // The content check records objects here and a take-down records its reason as text.
        if (! in_array($why, $existing, true)) {
            $existing[] = $why;
        }
        $message->contentcheck_reasons = json_encode(array_values($existing));
        $message->save();

        $this->freezeReachIfNoLongerApproved($message);

        Log::info("TakedownService: took down message #{$msgid}: {$why}", ['by' => $by]);

        if (! $alreadyDown) {
            $this->tellTakenDown($message, $why);
        }

        return true;
    }

    /**
     * Restore a taken-down post to live. Only notifies the poster if the
     * post was actually down (so calling this on a live post is a no-op
     * beyond the return value).
     */
    public function restore(int $msgid, ?int $by = null): bool
    {
        $message = Message::find($msgid);

        if (! $message) {
            Log::warning("TakedownService::restore: message #{$msgid} not found");

            return false;
        }

        $wasDown = $message->deleted !== null;

        $message->deleted = null;
        $message->collection = Message::COLLECTION_APPROVED;
        $message->save();

        Log::info("TakedownService: restored message #{$msgid}", ['by' => $by]);

        if ($wasDown) {
            $this->tellRestored($message);
        }

        return true;
    }

    /**
     * Freeze this post's ripple once it is no longer live-Approved. Freezing
     * keeps the rippling_reach row but sets status='held' and
     * next_expansion_at=NULL, so: (a) it stops expanding outward, (b)
     * ExpandService's queries skip it, and (c) it is treated as reached (not
     * re-mailed) rather than un-reached if the member checks again.
     *
     * Mirrors iznik-server-go/microvolunteering FreezeReachIfOriginPending
     * exactly, including its asymmetry: restoring a post does not unfreeze
     * this — a restored post gets fresh reach through the normal approval
     * path, it does not resume a frozen one. No-op if the post is still
     * live-Approved, or there is no reach row.
     */
    private function freezeReachIfNoLongerApproved(Message $message): void
    {
        if ($message->deleted === null && $message->collection === Message::COLLECTION_APPROVED) {
            return;
        }

        DB::table('rippling_reach')
            ->where('msgid', $message->id)
            ->where('status', '<>', 'held')
            ->update(['status' => 'held', 'next_expansion_at' => null]);
    }

    /**
     * Tell the poster their post was taken down, and why.
     */
    public function tellTakenDown(Message $message, string $why): void
    {
        $this->tellPoster(
            $message,
            "We've taken down your post \"{$message->subject}\". {$why} "
            ."You're welcome to fix it and post again, or reply here if you think this is wrong."
        );
    }

    /**
     * Tell the poster their post is live again.
     */
    public function tellRestored(Message $message): void
    {
        $this->tellPoster($message, "Good news: we've put your post \"{$message->subject}\" back up. It's live again.");
    }

    private function tellPoster(Message $message, string $text): void
    {
        $this->tell((int) $message->fromuser, $text, (int) $message->id);
    }

    /**
     * Send a member a message from Freegle, in their chat with the volunteers.
     *
     * It is written by the Freegle account (FreegleUserService), not by the member, so it
     * counts as unread for them, is pushed and mailed to them as any new message is, and is
     * not sent on to the volunteers (ChatNotificationService, PushNotificationService). It is
     * written already processed, because there is no member text in it to check, and the
     * push is queued here as ChatProcessService would for an ordinary message. Whatever the
     * member writes back goes to the volunteers as usual.
     *
     * Returns the chat message id, or null if the member or the Freegle account cannot be had.
     */
    public function tell(int $userId, string $text, ?int $refmsgid = null): ?int
    {
        if ($userId <= 0) {
            return null;
        }

        $freegle = app(FreegleUserService::class)->userId();

        if (! $freegle) {
            Log::warning("TakedownService: no Freegle account, so user #{$userId} was not told: {$text}");

            return null;
        }

        $room = ChatRoom::getOrCreateUser2Mod($userId);

        if (! $room) {
            Log::warning("TakedownService: could not open User2Mod room for user #{$userId}");

            return null;
        }

        $message = ChatMessage::create([
            'chatid' => $room->id,
            'userid' => $freegle,
            'message' => $text,
            'type' => ChatMessage::TYPE_DEFAULT,
            'refmsgid' => $refmsgid,
            'date' => now(),
            'platform' => 0,
            'reviewrequired' => 0,
            'processingrequired' => 0,
            'processingsuccessful' => 1,
            'replyreceived' => 0,
        ]);

        BackgroundTask::create([
            'task_type' => BackgroundTask::TASK_PUSH_NOTIFY_CHAT_MESSAGE,
            'data' => ['message_id' => $message->id],
            'created_at' => now(),
            'attempts' => 0,
        ]);

        return (int) $message->id;
    }

    /**
     * Whether a member has already been sent this exact text from Freegle in their chat with
     * the volunteers. Lets a scheduled job tell someone once without keeping a record of its own.
     */
    public function alreadyTold(int $userId, string $text): bool
    {
        $freegle = app(FreegleUserService::class)->userId();

        return $freegle !== null && DB::table('chat_messages')
            ->join('chat_rooms', 'chat_rooms.id', '=', 'chat_messages.chatid')
            ->where('chat_rooms.user1', $userId)
            ->where('chat_rooms.chattype', ChatRoom::TYPE_USER2MOD)
            ->where('chat_messages.userid', $freegle)
            ->where('chat_messages.message', $text)
            ->exists();
    }

    /**
     * Whether Freegle has already told this member, about this post, something ending in
     * $ending. Matched on the post, the sender and the member's own chat rather than on the
     * wording, which carries a subject that can change or be shared by another post.
     */
    public function alreadyToldAbout(int $userId, int $msgid, string $ending): bool
    {
        $freegle = app(FreegleUserService::class)->userId();

        return $freegle !== null && DB::table('chat_messages')
            ->join('chat_rooms', 'chat_rooms.id', '=', 'chat_messages.chatid')
            ->where('chat_rooms.user1', $userId)
            ->where('chat_rooms.chattype', ChatRoom::TYPE_USER2MOD)
            ->where('chat_messages.userid', $freegle)
            ->where('chat_messages.refmsgid', $msgid)
            ->where('chat_messages.message', 'like', '%'.addcslashes($ending, '%_\\'))
            ->exists();
    }
}
