<?php

namespace App\Services;

use App\Database\Expressions\Comparison;
use App\Database\Expressions\Count;
use App\Models\ChatImage;
use App\Models\ChatMessage;
use App\Models\ChatRoom;
use App\Models\EmailTracking;
use App\Models\Message;
use App\Models\MessageGroup;
use App\Traits\ChunkedProcessing;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Log;

class PurgeService
{
    use ChunkedProcessing;

    /**
     * Chunk size for deletion operations.
     */
    protected int $chunkSize = 1000;

    /**
     * Where the spam purge keeps its place in chat_messages: the highest id it has finished
     * examining, in the `config` table. Same pattern as ripple_leave_check_last_log_id.
     */
    private const SPAM_WATERMARK_KEY = 'purge_chats_spam_last_id';

    /**
     * How long past the purge cutoff the watermark trails, in days.
     *
     * A message can be rejected after it is old enough to purge: the 09:00 chats:review-pending run
     * auto-rejects review items older than 7 days (so a message is rejected at 7 to 8 days old, just
     * after the 7 day purge cutoff), and a moderator can reject while it is still in the queue. The
     * watermark therefore only moves past messages older than cutoff + this trail, so every message
     * is looked at again on each nightly run until it is 14 days old, which leaves a week of slack
     * for a missed review run. In production the trail costs about 66,000 rows a night, against
     * about 20.5 million for a scan from the start.
     */
    private const SPAM_WATERMARK_TRAIL_DAYS = 7;

    private const SPAMMER_COLLECTION = 'Spammer';

    /**
     * How many ids one scan statement covers. Chat message ids are sparse (about 3 per row), so
     * this is roughly a third as many rows. Bounds each SELECT so the first run, which starts at
     * id 0, is many short reads and not one statement over the whole table.
     */
    protected int $spamScanWindow = 200000;

    /**
     * Purge rejected chat messages older than the specified days.
     *
     * Two passes, both chunked with each DELETE its own short transaction:
     *
     * 1. A scan of ids above a persisted watermark. Rejected messages are rare (a handful a day),
     *    so a scan from the start of the table every night was 20.5 million rows to find them,
     *    300 s on db3 in one pass and another 250 s in the loop's empty second pass.
     * 2. The rejected messages of known spammers, by their userid index. Marking a user a spammer
     *    rejects all their messages whatever their age, so those are the rejections the watermark
     *    can pass before they happen.
     */
    public function purgeSpamChatMessages(int $daysOld = 7, bool $dryRun = false): int
    {
        $cutoff = now()->subDays($daysOld);
        $upper = $this->newestChatMessageIdBefore($cutoff);
        $safe = $this->newestChatMessageIdBefore($cutoff->copy()->subDays(self::SPAM_WATERMARK_TRAIL_DAYS));
        $watermark = $this->getSpamWatermark();

        $total = 0;
        $seen = [];
        $pos = $watermark;

        while ($pos < $upper) {
            $end = min($pos + $this->spamScanWindow, $upper);

            do {
                $ids = $this->rejectedIdsBetween($pos, $end, $cutoff);
                $full = $ids->count() >= $this->chunkSize;

                if ($dryRun) {
                    foreach ($ids as $id) {
                        $seen[$id] = true;
                    }
                } else {
                    $total += $this->deleteChatMessages($ids->all());
                }

                $pos = $full ? (int) $ids->last() : $end;
            } while ($full);

            // Short chunk: the window is finished. Persist progress so an interrupted first run
            // resumes, but never past the trail.
            if (!$dryRun && min($end, $safe) > $watermark) {
                $watermark = min($end, $safe);
                $this->setSpamWatermark($watermark);
            }
        }

        // Rejected messages of spammers, wherever the watermark is.
        do {
            $ids = ChatMessage::whereIn('userid', function ($q) {
                $q->select('userid')->from('spam_users')->where('collection', self::SPAMMER_COLLECTION);
            })
                ->where('reviewrejected', 1)
                ->where('date', '<', $cutoff)
                ->orderBy('id')
                ->limit($this->chunkSize)
                ->pluck('id');
            $full = $ids->count() >= $this->chunkSize;

            if ($dryRun) {
                foreach ($ids as $id) {
                    $seen[$id] = true;
                }
                break;
            }

            $total += $this->deleteChatMessages($ids->all());
        } while ($full);

        if ($dryRun) {
            return count($seen);
        }

        if ($total > 0) {
            Log::info("Purged {$total} spam chat messages");
        }

        return $total;
    }

    /**
     * Id of the newest chat message dated before $when, or 0. A backward walk of the date index
     * that stops at the first row.
     *
     * Of several messages with the same date PostgreSQL may give any, so there the highest id is asked for. MySQL
     * is not asked: its index is (date, seenbyall), which cannot give the order (date, id), so it would sort every
     * message older than $when, millions of rows, to find one.
     */
    private function newestChatMessageIdBefore(\Carbon\CarbonInterface $when): int
    {
        return (int) ChatMessage::where('date', '<', $when)
            ->orderByDesc('date')
            ->when(DB::connection()->getDriverName() === 'pgsql', fn ($q) => $q->orderByDesc('id'))
            ->limit(1)
            ->value('id');
    }

    /**
     * Rejected messages old enough to purge with $after < id <= $upTo, lowest id first. The id
     * range keeps this a bounded primary-key range read.
     */
    private function rejectedIdsBetween(int $after, int $upTo, \Carbon\CarbonInterface $cutoff): \Illuminate\Support\Collection
    {
        return ChatMessage::where('id', '>', $after)
            ->where('id', '<=', $upTo)
            ->where('reviewrejected', 1)
            ->where('date', '<', $cutoff)
            ->orderBy('id')
            ->limit($this->chunkSize)
            ->pluck('id');
    }

    /**
     * @param int[] $ids
     */
    private function deleteChatMessages(array $ids): int
    {
        if ($ids === []) {
            return 0;
        }

        return ChatMessage::whereIn('id', $ids)->delete();
    }

    private function getSpamWatermark(): int
    {
        return (int) (DB::table('config')->where('key', self::SPAM_WATERMARK_KEY)->value('value') ?? 0);
    }

    private function setSpamWatermark(int $id): void
    {
        DB::table('config')->upsert(['key' => self::SPAM_WATERMARK_KEY, 'value' => (string) $id], ['key'], ['value']);
    }

    /**
     * Purge empty chat rooms (no messages).
     */
    public function purgeEmptyChatRooms(bool $dryRun = false): int
    {
        if ($dryRun) {
            return ChatRoom::leftJoin('chat_messages', 'chat_rooms.id', '=', 'chat_messages.chatid')
                ->whereNull('chat_messages.chatid')
                ->whereIn('chat_rooms.chattype', [ChatRoom::TYPE_USER2USER, ChatRoom::TYPE_USER2MOD])
                ->count();
        }

        $total = 0;

        // Keyset watermark, for the same reason as purgeOrphanedUserLogs: this anti-join drives a
        // range scan of chat_rooms on `typelatest` (3.8M rows in production), and without an id
        // bound every chunk repeats that scan from the start to refill the LIMIT.
        $lastId = 0;

        do {
            $emptyRooms = ChatRoom::leftJoin('chat_messages', 'chat_rooms.id', '=', 'chat_messages.chatid')
                ->whereNull('chat_messages.chatid')
                ->whereIn('chat_rooms.chattype', [ChatRoom::TYPE_USER2USER, ChatRoom::TYPE_USER2MOD])
                ->where('chat_rooms.id', '>', $lastId)
                ->select('chat_rooms.id')
                ->orderBy('chat_rooms.id')
                ->limit($this->chunkSize)
                ->pluck('id');

            if ($emptyRooms->isEmpty()) {
                break;
            }

            $lastId = (int) $emptyRooms->last();

            ChatRoom::whereIn('id', $emptyRooms)->delete();
            $total += $emptyRooms->count();

            if ($total % $this->logInterval === 0) {
                Log::info("Purged {$total} empty chat rooms");
            }
        } while (true);

        return $total;
    }

    /**
     * Purge orphaned chat images.
     */
    public function purgeOrphanedChatImages(bool $dryRun = false): int
    {
        if ($dryRun) {
            return ChatImage::whereNull('chatmsgid')->count();
        }

        $total = 0;

        do {
            $deleted = ChatImage::whereNull('chatmsgid')
                ->limit($this->chunkSize)
                ->delete();

            $total += $deleted;

            if ($total % $this->logInterval === 0 && $total > 0) {
                Log::info("Purged {$total} orphaned chat images");
            }
        } while ($deleted > 0);

        return $total;
    }

    /**
     * Purge old messages_history (spam checking data).
     */
    public function purgeOldMessagesHistory(int $daysOld = 31, bool $dryRun = false): int
    {
        $cutoff = now()->subDays($daysOld);

        if ($dryRun) {
            return DB::table('messages_history')
                ->where('arrival', '<', $cutoff)
                ->count();
        }

        $total = 0;

        do {
            $deleted = DB::table('messages_history')
                ->where('arrival', '<', $cutoff)
                ->limit($this->chunkSize)
                ->delete();

            $total += $deleted;

            if ($total % $this->logInterval === 0 && $total > 0) {
                Log::info("Purged {$total} messages_history records");
            }
        } while ($deleted > 0);

        return $total;
    }

    /**
     * Old Pending copies of posts that are Pending only. A post that is live in another
     * collection survives a stale Pending copy (for example a retired or rippled one).
     */
    private function stalePendingQuery($cutoff)
    {
        return MessageGroup::where('collection', MessageGroup::COLLECTION_PENDING)
            ->where('arrival', '<', $cutoff)
            ->whereNotExists(function ($q) {
                $q->select(DB::raw(1))
                    ->from('messages_groups as other')
                    ->whereColumn('other.msgid', 'messages_groups.msgid')
                    ->where('other.deleted', 0)
                    ->where('other.collection', '!=', MessageGroup::COLLECTION_PENDING);
            });
    }

    /**
     * Old copies on non-Freegle groups of posts that are on no Freegle group.
     */
    private function nonFreegleOnlyQuery($cutoff)
    {
        return MessageGroup::join('groups', 'messages_groups.groupid', '=', 'groups.id')
            ->where('messages_groups.arrival', '<=', $cutoff)
            ->where('groups.type', '!=', 'Freegle')
            ->whereNotExists(function ($q) {
                $q->select(DB::raw(1))
                    ->from('messages_groups as fg')
                    ->join('groups as fgroups', 'fg.groupid', '=', 'fgroups.id')
                    ->whereColumn('fg.msgid', 'messages_groups.msgid')
                    ->where('fgroups.type', 'Freegle');
            });
    }

    /**
     * Purge old pending messages.
     */
    public function purgePendingMessages(int $daysOld = 90, bool $dryRun = false): int
    {
        $cutoff = now()->subDays($daysOld);

        if ($dryRun) {
            return $this->stalePendingQuery($cutoff)->count();
        }

        $total = 0;

        do {
            $pendingMsgIds = $this->stalePendingQuery($cutoff)
                ->limit($this->chunkSize)
                ->pluck('msgid');

            if ($pendingMsgIds->isEmpty()) {
                break;
            }

            $this->retryOnDeadlock(fn () => Message::whereIn('id', $pendingMsgIds)->delete());
            $total += $pendingMsgIds->count();

            if ($total % $this->logInterval === 0) {
                Log::info("Purged {$total} pending messages");
            }
        } while (true);

        return $total;
    }

    /**
     * Purge old draft messages.
     */
    public function purgeOldDrafts(int $daysOld = 90, bool $dryRun = false): int
    {
        $cutoff = now()->subDays($daysOld);

        if ($dryRun) {
            return DB::table('messages_drafts')
                ->where('timestamp', '<', $cutoff)
                ->count();
        }

        $total = 0;

        do {
            $draftMsgIds = DB::table('messages_drafts')
                ->where('timestamp', '<', $cutoff)
                ->limit($this->chunkSize)
                ->pluck('msgid');

            if ($draftMsgIds->isEmpty()) {
                break;
            }

            $this->retryOnDeadlock(fn () => Message::whereIn('id', $draftMsgIds)->delete());
            $total += $draftMsgIds->count();

            if ($total % $this->logInterval === 0) {
                Log::info("Purged {$total} old drafts");
            }
        } while (true);

        return $total;
    }

    /**
     * Purge messages from non-Freegle groups.
     */
    public function purgeNonFreegleMessages(int $daysOld = 90, bool $dryRun = false): int
    {
        $cutoff = now()->subDays($daysOld);

        if ($dryRun) {
            return $this->nonFreegleOnlyQuery($cutoff)->count();
        }

        $total = 0;

        do {
            $msgIds = $this->nonFreegleOnlyQuery($cutoff)
                ->limit($this->chunkSize)
                ->pluck('messages_groups.msgid');

            if ($msgIds->isEmpty()) {
                break;
            }

            $this->retryOnDeadlock(fn () => Message::whereIn('id', $msgIds)->delete());
            $total += $msgIds->count();

            if ($total % $this->logInterval === 0) {
                Log::info("Purged {$total} non-Freegle messages");
            }
        } while (true);

        return $total;
    }

    /**
     * Purge soft-deleted messages after retention period.
     */
    public function purgeDeletedMessages(int $retentionDays = 2, bool $dryRun = false): int
    {
        $cutoff = now()->subDays($retentionDays);
        $earliestDate = now()->subDays(90);

        if ($dryRun) {
            return Message::where('date', '>=', $earliestDate)
                ->whereNotNull('deleted')
                ->where('deleted', '<=', $cutoff)
                ->count();
        }

        $total = 0;

        do {
            $deleted = $this->retryOnDeadlock(fn () => Message::where('date', '>=', $earliestDate)
                ->whereNotNull('deleted')
                ->where('deleted', '<=', $cutoff)
                ->limit($this->chunkSize)
                ->delete());

            $total += $deleted;

            if ($total % $this->logInterval === 0 && $total > 0) {
                Log::info("Purged {$total} deleted messages");
            }
        } while ($deleted > 0);

        return $total;
    }

    /**
     * Purge stranded messages (not on any groups, no chat refs, no drafts).
     */
    public function purgeStrandedMessages(int $daysOld = 2, bool $dryRun = false): int
    {
        $cutoff = now()->subDays($daysOld);

        if ($dryRun) {
            return Message::leftJoin('messages_groups', 'messages_groups.msgid', '=', 'messages.id')
                ->leftJoin('chat_messages', 'chat_messages.refmsgid', '=', 'messages.id')
                ->leftJoin('messages_drafts', 'messages_drafts.msgid', '=', 'messages.id')
                ->where('messages.arrival', '<=', $cutoff)
                ->whereNull('messages_groups.msgid')
                ->whereNull('chat_messages.refmsgid')
                ->whereNull('messages_drafts.msgid')
                ->count();
        }

        $total = 0;

        do {
            $strandedIds = Message::leftJoin('messages_groups', 'messages_groups.msgid', '=', 'messages.id')
                ->leftJoin('chat_messages', 'chat_messages.refmsgid', '=', 'messages.id')
                ->leftJoin('messages_drafts', 'messages_drafts.msgid', '=', 'messages.id')
                ->where('messages.arrival', '<=', $cutoff)
                ->whereNull('messages_groups.msgid')
                ->whereNull('chat_messages.refmsgid')
                ->whereNull('messages_drafts.msgid')
                ->limit($this->chunkSize)
                ->pluck('messages.id');

            if ($strandedIds->isEmpty()) {
                break;
            }

            $this->retryOnDeadlock(fn () => Message::whereIn('id', $strandedIds)->delete());
            $total += $strandedIds->count();

            if ($total % $this->logInterval === 0) {
                Log::info("Purged {$total} stranded messages");
            }
        } while (true);

        return $total;
    }

    /**
     * Purge HTML body from old messages to save space.
     */
    public function purgeHtmlBody(int $daysOld = 2, bool $dryRun = false): int
    {
        $cutoff = now()->subDays($daysOld);
        $earliestDate = now()->subDays(90);

        if ($dryRun) {
            return Message::where('arrival', '>=', $earliestDate)
                ->where('arrival', '<=', $cutoff)
                ->whereNotNull('htmlbody')
                ->count();
        }

        $total = 0;

        do {
            $updated = $this->retryOnDeadlock(fn () => Message::where('arrival', '>=', $earliestDate)
                ->where('arrival', '<=', $cutoff)
                ->whereNotNull('htmlbody')
                ->limit($this->chunkSize)
                ->update(['htmlbody' => null]));

            $total += $updated;

            if ($total % $this->logInterval === 0 && $total > 0) {
                Log::info("Purged HTML body from {$total} messages");
            }
        } while ($updated > 0);

        return $total;
    }

    /**
     * Purge message source (raw email) from 30-60 day old messages.
     *
     * V1: purge_messages.php NULLs out messages.message for messages
     * between 30-60 days old. We don't need the full raw email source
     * after that period — the text body is preserved separately.
     */
    public function purgeMessageSource(bool $dryRun = false): int
    {
        $start = now()->subDays(30)->startOfDay();
        $end = now()->subDays(60)->startOfDay();
        $total = 0;

        if ($dryRun) {
            return Message::where('arrival', '>=', $end)
                ->where('arrival', '<=', $start)
                ->whereNotNull('message')
                ->whereRaw('LENGTH(message) > 0')
                ->count();
        }

        do {
            $updated = $this->retryOnDeadlock(fn () => Message::where('arrival', '>=', $end)
                ->where('arrival', '<=', $start)
                ->whereNotNull('message')
                ->whereRaw('LENGTH(message) > 0')
                ->limit($this->chunkSize)
                ->update(['message' => '']));

            $total += $updated;

            if ($total % $this->logInterval === 0 && $total > 0) {
                Log::info("Purged message source from {$total} messages");
            }
        } while ($updated > 0);

        return $total;
    }

    /**
     * Purge unvalidated email addresses.
     */
    public function purgeUnvalidatedEmails(int $daysOld = 7, bool $dryRun = false): int
    {
        $cutoff = now()->subDays($daysOld);

        $query = DB::table('users_emails')
            ->whereNull('userid')
            ->where('added', '<', $cutoff);

        return $dryRun ? $query->count() : $query->delete();
    }

    /**
     * Purge old users_nearby data.
     */
    public function purgeUsersNearby(int $daysOld = 90, bool $dryRun = false): int
    {
        $cutoff = now()->subDays($daysOld);

        if ($dryRun) {
            return DB::table('users_nearby')
                ->where('timestamp', '<=', $cutoff)
                ->count();
        }

        $total = 0;

        do {
            $deleted = DB::table('users_nearby')
                ->where('timestamp', '<=', $cutoff)
                ->limit($this->chunkSize)
                ->delete();

            $total += $deleted;

            if ($total % 100 === 0 && $total > 0) {
                Log::info("Purged {$total} users_nearby records");
            }
        } while ($deleted > 0);

        return $total;
    }

    /**
     * Purge old isochrones not linked to users.
     */
    public function purgeOrphanedIsochrones(bool $dryRun = false): int
    {
        $orphanedIds = DB::table('isochrones')
            ->leftJoin('isochrones_users', 'isochrones_users.isochroneid', '=', 'isochrones.id')
            ->whereNull('isochrones_users.id')
            ->pluck('isochrones.id');

        $count = $orphanedIds->count();

        if ($dryRun) {
            return $count;
        }

        if ($count > 0) {
            DB::table('isochrones')->whereIn('id', $orphanedIds)->delete();
            Log::info("Purged {$count} orphaned isochrones");
        }

        return $count;
    }

    /**
     * Purge completed admin records.
     */
    public function purgeCompletedAdmins(int $daysOld = 90, bool $dryRun = false): int
    {
        $cutoff = now()->subDays($daysOld);

        $adminIds = DB::table('admins')
            ->join('admins_users', 'admins_users.adminid', '=', 'admins.id')
            ->where('complete', '<=', $cutoff)
            ->distinct()
            ->pluck('admins.id');

        if ($dryRun) {
            $total = 0;

            foreach ($adminIds as $adminId) {
                $total += DB::table('admins_users')
                    ->where('adminid', $adminId)
                    ->count();
            }

            return $total;
        }

        $total = 0;

        foreach ($adminIds as $adminId) {
            do {
                $deleted = DB::table('admins_users')
                    ->where('adminid', $adminId)
                    ->limit(10000)
                    ->delete();

                $total += $deleted;
            } while ($deleted > 0);
        }

        Log::info("Purged {$total} admin_users records");

        return $total;
    }

    /**
     * Purge old email tracking data.
     *
     * Deletes tracking records older than the specified retention period.
     * Associated clicks and images are deleted via cascade.
     *
     * Retention is 30 days: the only consumer of historical email_tracking is the
     * ModTools outgoing-mail stats dashboard (which itself defaults to <=30-day
     * windows); bounce/open/click/AMP-reply processing all operate on recently-sent
     * emails. Left unpurged the table grows unbounded (it had reached ~6.65M rows /
     * 6 months) and the stats endpoints full-scan it and time out (504). Run daily
     * from purgeAllLogs() (purge:logs).
     */
    public function purgeEmailTracking(int $daysOld = 30, bool $dryRun = false): int
    {
        $cutoff = now()->subDays($daysOld);

        if ($dryRun) {
            return EmailTracking::where('sent_at', '<', $cutoff)->count();
        }

        $total = 0;

        do {
            $deleted = EmailTracking::where('sent_at', '<', $cutoff)
                ->limit($this->chunkSize)
                ->delete();

            $total += $deleted;

            if ($total % $this->logInterval === 0 && $total > 0) {
                Log::info("Purged {$total} email tracking records");
            }
        } while ($deleted > 0);

        return $total;
    }

    /**
     * Purge old message likes (older than 1 year).
     *
     * Migrated from purge_logs.php
     */
    public function purgeOldLikes(int $daysOld = 365, bool $dryRun = false): int
    {
        $cutoff = now()->subDays($daysOld)->startOfDay();

        if ($dryRun) {
            return DB::table('messages_likes')->where('timestamp', '<', $cutoff)->count();
        }

        // `messages_likes.timestamp` is unindexed, so DELETE WHERE timestamp < ?
        // would do a full scan and gap-lock the rows it touches — on Galera that
        // deadlocks against concurrent inserts. v1 (purge_logs.php) avoids this
        // by reading distinct old msgids first (read-only full scan, no gap
        // locks) and then deleting per msgid using the `(msgid, type)` index.
        $msgids = DB::table('messages_likes')
            ->where('timestamp', '<', $cutoff)
            ->distinct()
            ->pluck('msgid');

        $total = 0;

        foreach ($msgids as $msgid) {
            $total += DB::table('messages_likes')
                ->where('msgid', $msgid)
                ->where('timestamp', '<', $cutoff)
                ->delete();
        }

        return $total;
    }

    /**
     * Purge old login/logout logs (older than 1 year).
     */
    public function purgeLoginLogoutLogs(int $daysOld = 365, bool $dryRun = false): int
    {
        $cutoff = now()->subDays($daysOld)->startOfDay();

        if ($dryRun) {
            return DB::table('logs')->where('type', 'User')->where(function ($q) {
                $q->where('subtype', 'Login')->orWhere('subtype', 'Logout');
            })->where('timestamp', '<', $cutoff)->count();
        }

        $total = 0;

        do {
            $count = DB::table('logs')->where('type', 'User')->where(fn ($w) => $w->where('subtype', 'Login')->orWhere('subtype', 'Logout'))->where('timestamp', '<', $cutoff)->limit($this->chunkSize)->delete();
            $total += $count;
        } while ($count > 0);

        return $total;
    }

    /**
     * Purge user deletion logs (older than 31 days).
     */
    public function purgeUserDeletionLogs(int $daysOld = 31, bool $dryRun = false): int
    {
        $cutoff = now()->subDays($daysOld)->startOfDay();

        if ($dryRun) {
            return DB::table('logs')->where('type', 'User')->where('subtype', 'Deleted')->where('timestamp', '<', $cutoff)->count();
        }

        $total = 0;

        do {
            $count = DB::table('logs')->where('type', 'User')->where('subtype', 'Deleted')->where('timestamp', '<', $cutoff)->limit($this->chunkSize)->delete();
            $total += $count;
        } while ($count > 0);

        return $total;
    }

    /**
     * Purge user creation logs (older than 31 days).
     */
    public function purgeUserCreationLogs(int $daysOld = 31, bool $dryRun = false): int
    {
        $cutoff = now()->subDays($daysOld)->startOfDay();

        if ($dryRun) {
            return DB::table('logs')->where('type', 'User')->where('subtype', 'Created')->where('timestamp', '<', $cutoff)->count();
        }

        $total = 0;

        do {
            $count = DB::table('logs')->where('type', 'User')->where('subtype', 'Created')->where('timestamp', '<', $cutoff)->limit($this->chunkSize)->delete();
            $total += $count;
        } while ($count > 0);

        return $total;
    }

    /**
     * Purge logs with no subtype (older than 31 days).
     */
    public function purgeBlankSubtypeLogs(int $daysOld = 31, bool $dryRun = false): int
    {
        $cutoff = now()->subDays($daysOld)->startOfDay();

        if ($dryRun) {
            return DB::table('logs')->where(function ($q) {
                $q->where('type', 'User')->orWhere('type', 'Group');
            })->where('subtype', '')->where('timestamp', '<', $cutoff)->count();
        }

        $total = 0;

        do {
            $count = DB::table('logs')->where(fn ($w) => $w->where('type', 'User')->orWhere('type', 'Group'))->where('subtype', '')->where('timestamp', '<', $cutoff)->limit($this->chunkSize)->delete();
            $total += $count;
        } while ($count > 0);

        return $total;
    }

    /**
     * Purge bounce logs (older than 90 days).
     */
    public function purgeBounceLogs(int $daysOld = 90, bool $dryRun = false): int
    {
        $cutoff = now()->subDays($daysOld)->startOfDay();

        if ($dryRun) {
            return DB::table('logs')->where('type', 'User')->where('subtype', 'Bounce')->where('timestamp', '<', $cutoff)->count();
        }

        $total = 0;

        do {
            $count = DB::table('logs')->where('type', 'User')->where('subtype', 'Bounce')->where('timestamp', '<', $cutoff)->limit($this->chunkSize)->delete();
            $total += $count;
        } while ($count > 0);

        return $total;
    }

    /**
     * Purge old bounce emails (older than 31 days).
     */
    public function purgeOldBounceEmails(int $daysOld = 31, bool $dryRun = false): int
    {
        $cutoff = now()->subDays($daysOld)->startOfDay();

        if ($dryRun) {
            return DB::table('bounces_emails')->where('date', '<', $cutoff)->count();
        }

        $total = 0;

        do {
            $count = DB::table('bounces_emails')->where('date', '<', $cutoff)->limit($this->chunkSize)->delete();
            $total += $count;
        } while ($count > 0);

        return $total;
    }

    /**
     * Purge old email logs (older than 25 hours or in the future).
     */
    public function purgeEmailLogs(bool $dryRun = false): int
    {
        $cutoff = now()->subHours(25);
        $future = now()->startOfDay()->addDay();

        if ($dryRun) {
            return DB::table('logs_emails')
                ->where('timestamp', '<', $cutoff)
                ->orWhere('timestamp', '>', $future)
                ->count();
        }

        $total = 0;

        do {
            $count = DB::table('logs_emails')->where(fn ($w) => $w->where('timestamp', '<', $cutoff)->orWhere('timestamp', '>', $future))->limit($this->chunkSize)->delete();
            $total += $count;
        } while ($count > 0);

        return $total;
    }

    /**
     * Purge logs for non-Freegle groups (older than 31 days).
     */
    public function purgeNonFreegleGroupLogs(int $daysOld = 31, bool $dryRun = false): int
    {
        $cutoff = now()->subDays($daysOld)->startOfDay();

        $groups = DB::table('groups')
            ->where('type', '!=', 'Freegle')
            ->pluck('id');

        if ($dryRun) {
            $total = 0;

            foreach ($groups as $groupId) {
                $total += DB::table('logs')
                    ->where('timestamp', '<', $cutoff)
                    ->where('groupid', $groupId)
                    ->count();
            }

            return $total;
        }

        $total = 0;

        foreach ($groups as $groupId) {
            do {
                $count = DB::table('logs')->where('timestamp', '<', $cutoff)->where('groupid', $groupId)->limit($this->chunkSize)->delete();
                $total += $count;
            } while ($count > 0);
        }

        return $total;
    }

    /**
     * How many logs name a message that no longer exists, between two times. The statement is built
     * and run here, not inline, so the parity test runs the same method and sees the statement that
     * is sent.
     *
     * @internal
     */
    public static function countOrphanedMessageLogs(\DateTimeInterface|string $from, \DateTimeInterface|string $to): int
    {
        return DB::table('logs')
            ->leftJoin('messages', 'messages.id', '=', 'logs.msgid')
            ->whereNotNull('logs.msgid')
            ->whereNull('messages.id')
            ->where('logs.timestamp', '>=', $from)
            ->where('logs.timestamp', '<', $to)
            ->count();
    }

    /**
     * Deletes one log row, by id. Built and run here for the same reason as the count above.
     *
     * @internal
     */
    public static function deleteLog(int $id): int
    {
        return DB::table('logs')->where('id', $id)->delete();
    }

    /**
     * Purge logs for messages that no longer exist (30-60 days old).
     */
    public function purgeOrphanedMessageLogs(bool $dryRun = false): int
    {
        $start = now()->subDays(30)->startOfDay();
        $end = now()->subDays(60)->startOfDay();

        if ($dryRun) {
            return self::countOrphanedMessageLogs($end, $start);
        }

        $total = 0;

        do {
            // Fetch a chunk of orphan IDs rather than every match — keeps memory
            // bounded even when the 30-day window contains millions of rows.
            $logs = DB::select(
                "SELECT logs.id FROM logs LEFT JOIN messages ON messages.id = logs.msgid WHERE logs.msgid IS NOT NULL AND messages.id IS NULL AND logs.timestamp >= ? AND logs.timestamp < ? LIMIT {$this->chunkSize}",
                [$end, $start]
            );

            foreach ($logs as $log) {
                self::deleteLog((int) $log->id);
                $total++;
            }
        } while (count($logs) > 0);

        return $total;
    }

    /**
     * Purge source logs (older than 1 year).
     */
    public function purgeSrcLogs(int $daysOld = 365, bool $dryRun = false): int
    {
        $cutoff = now()->subDays($daysOld)->startOfDay();

        if ($dryRun) {
            return DB::table('logs_src')->where('date', '<', $cutoff)->count();
        }

        $total = 0;

        do {
            $count = DB::table('logs_src')->where('date', '<', $cutoff)->limit($this->chunkSize)->delete();
            $total += $count;
        } while ($count > 0);

        return $total;
    }

    /**
     * Purge JS error logs (older than 30 days).
     */
    public function purgeJsErrorLogs(int $daysOld = 30, bool $dryRun = false): int
    {
        $cutoff = now()->subDays($daysOld)->startOfDay();

        if ($dryRun) {
            return DB::table('logs_errors')->where('date', '<', $cutoff)->count();
        }

        $total = 0;

        do {
            $count = DB::table('logs_errors')->where('date', '<', $cutoff)->limit($this->chunkSize)->delete();
            $total += $count;
        } while ($count > 0);

        return $total;
    }

    /**
     * Purge plugin logs (older than 1 day).
     */
    public function purgePluginLogs(int $daysOld = 1, bool $dryRun = false): int
    {
        $cutoff = now()->subDays($daysOld)->startOfDay();

        if ($dryRun) {
            return DB::table('logs')->where('timestamp', '<', $cutoff)->where('type', 'Plugin')->count();
        }

        $total = 0;

        do {
            $count = DB::table('logs')->where('timestamp', '<', $cutoff)->where('type', 'Plugin')->limit($this->chunkSize)->delete();
            $total += $count;
        } while ($count > 0);

        return $total;
    }

    /**
     * Purge SQL logs (older than 4 hours).
     */
    public function purgeSqlLogs(int $hoursOld = 4, bool $dryRun = false): int
    {
        $cutoff = now()->subHours($hoursOld);

        if ($dryRun) {
            return DB::table('logs_sql')->where('date', '<', $cutoff)->count();
        }

        $total = 0;

        do {
            $count = DB::table('logs_sql')->where('date', '<', $cutoff)->limit($this->chunkSize)->delete();
            $total += $count;
        } while ($count > 0);

        return $total;
    }

    /**
     * Purge old user activity logs (older than 2 years).
     */
    public function purgeUserActivityLogs(int $daysOld = 730, bool $dryRun = false): int
    {
        $cutoff = now()->subDays($daysOld)->startOfDay();

        if ($dryRun) {
            return DB::table('users_active')->where('timestamp', '<', $cutoff)->count();
        }

        $total = 0;

        do {
            $count = DB::table('users_active')->where('timestamp', '<', $cutoff)->limit($this->chunkSize)->delete();
            $total += $count;
        } while ($count > 0);

        return $total;
    }

    /**
     * Purge logs for users that no longer exist (older than 30 days).
     */
    public function purgeOrphanedUserLogs(int $daysOld = 30, bool $dryRun = false): int
    {
        $cutoff = now()->subDays($daysOld)->startOfDay();

        if ($dryRun) {
            $logs = DB::select(
                "SELECT COUNT(*) as cnt FROM logs LEFT JOIN users ON users.id = logs.user WHERE logs.timestamp < ? AND logs.user IS NOT NULL AND users.id IS NULL",
                [$cutoff]
            );

            return $logs[0]->cnt;
        }

        $total = 0;

        // Keyset watermark. Without `logs.id > ?` every chunk re-runs the anti-join from the
        // start of the table, so the cost is O(chunks x table) and rises as the run proceeds:
        // LIMIT bounds the result, not the scan, so once the remaining orphans are sparse each
        // chunk reads further to fill it. Measured on production at 2.9M rows read per row
        // deleted, with one chunk taking 640s. Resuming from the last id turns the sweep into a
        // single pass. ORDER BY is what makes the keyset sound - without it LIMIT could return
        // rows in any order and the watermark would skip unprocessed ones.
        $lastId = 0;

        do {
            $logs = DB::select(
                "SELECT logs.id FROM logs LEFT JOIN users ON users.id = logs.user WHERE logs.timestamp < ? AND logs.user IS NOT NULL AND users.id IS NULL AND logs.id > ? ORDER BY logs.id LIMIT {$this->chunkSize}",
                [$cutoff, $lastId]
            );

            foreach ($logs as $log) {
                self::deleteLog((int) $log->id);
                $total++;
                $lastId = (int) $log->id;
            }
        } while (count($logs) > 0);

        return $total;
    }

    /**
     * Run all log purge operations.
     *
     * Migrated from the legacy V1 PHP purge_logs cron script.
     */
    public function purgeAllLogs(bool $dryRun = false): array
    {
        $results = [];

        $results['old_likes'] = $this->purgeOldLikes(dryRun: $dryRun);
        $results['login_logout_logs'] = $this->purgeLoginLogoutLogs(dryRun: $dryRun);
        $results['user_deletion_logs'] = $this->purgeUserDeletionLogs(dryRun: $dryRun);
        $results['user_creation_logs'] = $this->purgeUserCreationLogs(dryRun: $dryRun);
        $results['blank_subtype_logs'] = $this->purgeBlankSubtypeLogs(dryRun: $dryRun);
        $results['bounce_logs'] = $this->purgeBounceLogs(dryRun: $dryRun);
        $results['old_bounce_emails'] = $this->purgeOldBounceEmails(dryRun: $dryRun);
        $results['email_logs'] = $this->purgeEmailLogs(dryRun: $dryRun);
        // email_tracking is log-like and was previously only purged by the
        // unscheduled purge:all, so it grew unbounded. Purge it daily here.
        $results['email_tracking'] = $this->purgeEmailTracking(dryRun: $dryRun);
        $results['non_freegle_group_logs'] = $this->purgeNonFreegleGroupLogs(dryRun: $dryRun);
        $results['orphaned_message_logs'] = $this->purgeOrphanedMessageLogs(dryRun: $dryRun);
        $results['src_logs'] = $this->purgeSrcLogs(dryRun: $dryRun);
        $results['js_error_logs'] = $this->purgeJsErrorLogs(dryRun: $dryRun);
        $results['plugin_logs'] = $this->purgePluginLogs(dryRun: $dryRun);
        $results['sql_logs'] = $this->purgeSqlLogs(dryRun: $dryRun);
        $results['user_activity_logs'] = $this->purgeUserActivityLogs(dryRun: $dryRun);
        $results['orphaned_user_logs'] = $this->purgeOrphanedUserLogs(dryRun: $dryRun);

        return $results;
    }

    /**
     * Purge old user sessions.
     *
     * Deletes sessions where lastactive is older than the specified days.
     * Uses chunked deletion to avoid locking the cluster.
     *
     * Migrated from purge_sessions.php
     */
    public function purgeSessions(int $daysOld = 31, bool $dryRun = false): int
    {
        $cutoff = now()->subDays($daysOld)->startOfDay();

        if ($dryRun) {
            return DB::table('sessions')
                ->where('lastactive', '<', $cutoff)
                ->count();
        }

        $total = 0;

        do {
            $deleted = DB::table('sessions')
                ->where('lastactive', '<', $cutoff)
                ->limit($this->chunkSize)
                ->delete();

            $total += $deleted;

            if ($total % $this->logInterval === 0 && $total > 0) {
                Log::info("Purged {$total} sessions");
            }
        } while ($deleted > 0);

        return $total;
    }

    /**
     * Purge old login link credentials.
     *
     * Deletes users_logins entries of type 'Link' older than the specified days.
     *
     * Migrated from purge_sessions.php
     */
    public function purgeOldLoginLinks(int $daysOld = 31, bool $dryRun = false): int
    {
        $cutoff = now()->subDays($daysOld)->startOfDay();

        $query = DB::table('users_logins')
            ->where('lastaccess', '<', $cutoff)
            ->where('type', 'Link');

        return $dryRun ? $query->count() : $query->delete();
    }

    /**
     * Remove duplicate consecutive search history entries.
     *
     * Finds searches from recent days where the same user searched the
     * same term/location/groups consecutively, and removes the duplicates.
     *
     * Migrated from searchdups.php
     */
    public function deduplicateSearchHistory(int $daysBack = 2, bool $dryRun = false): int
    {
        $cutoff = now()->subDays($daysBack)->startOfDay();
        $deleted = 0;

        $searches = DB::table('search_history')
            ->where('date', '>', $cutoff)
            ->orderBy('userid')
            ->orderBy('groups')
            ->orderBy('id')
            ->get(['id', 'userid', 'term', 'locationid', 'groups']);

        $last = null;

        foreach ($searches as $search) {
            if ($last !== null) {
                $isDuplicate = $search->userid === $last->userid
                    && $search->term === $last->term
                    && $search->locationid === $last->locationid
                    && $search->groups === $last->groups;

                if ($isDuplicate) {
                    if (! $dryRun) {
                        DB::table('search_history')->where('id', $search->id)->delete();
                    }
                    $deleted++;
                }
            }

            $last = $search;
        }

        return $deleted;
    }

    /**
     * Remove duplicate consecutive chat messages.
     *
     * Finds chat messages from recent days where the same message text
     * and reference message were sent consecutively in a chat room.
     *
     * Migrated from chatdups.php
     */
    public function deduplicateChatMessages(int $daysBack = 3, bool $dryRun = false): int
    {
        $cutoff = now()->subDays($daysBack)->startOfDay();
        $deleted = 0;

        $duplicateChats = DB::table('chat_messages')
            ->select('chatid', 'message', 'refmsgid', DB::raw('COUNT(*) as count'))
            ->where('date', '>=', $cutoff)
            ->groupBy('chatid', 'message', 'refmsgid')
            ->having(new Comparison(new Count(), '>', 1))
            ->get();

        foreach ($duplicateChats as $chat) {
            $messages = DB::table('chat_messages')
                ->where('date', '>', $cutoff)
                ->where('chatid', $chat->chatid)
                ->orderBy('id')
                ->get(['id', 'userid', 'type', 'message', 'refmsgid', 'refchatid', 'imageid', 'scheduleid']);

            $last = null;

            foreach ($messages as $msg) {
                if ($last !== null
                    && $last->userid === $msg->userid
                    && $last->type === $msg->type
                    && $last->message === $msg->message
                    && $last->refmsgid === $msg->refmsgid
                    && $last->refchatid === $msg->refchatid
                    && $last->imageid === $msg->imageid
                    && $last->scheduleid === $msg->scheduleid) {
                    if (! $dryRun) {
                        DB::table('chat_messages')->where('id', $msg->id)->delete();
                    }
                    $deleted++;
                } else {
                    $last = $msg;
                }
            }
        }

        return $deleted;
    }

    /**
     * Run all purge operations.
     */
    public function runAll(bool $dryRun = false): array
    {
        $results = [];

        $results['spam_chat_messages'] = $this->purgeSpamChatMessages(dryRun: $dryRun);
        $results['empty_chat_rooms'] = $this->purgeEmptyChatRooms(dryRun: $dryRun);
        $results['orphaned_chat_images'] = $this->purgeOrphanedChatImages(dryRun: $dryRun);
        $results['messages_history'] = $this->purgeOldMessagesHistory(dryRun: $dryRun);
        $results['pending_messages'] = $this->purgePendingMessages(dryRun: $dryRun);
        $results['old_drafts'] = $this->purgeOldDrafts(dryRun: $dryRun);
        $results['non_freegle_messages'] = $this->purgeNonFreegleMessages(dryRun: $dryRun);
        $results['deleted_messages'] = $this->purgeDeletedMessages(dryRun: $dryRun);
        $results['stranded_messages'] = $this->purgeStrandedMessages(dryRun: $dryRun);
        $results['html_body'] = $this->purgeHtmlBody(dryRun: $dryRun);
        $results['unvalidated_emails'] = $this->purgeUnvalidatedEmails(dryRun: $dryRun);
        $results['users_nearby'] = $this->purgeUsersNearby(dryRun: $dryRun);
        $results['orphaned_isochrones'] = $this->purgeOrphanedIsochrones(dryRun: $dryRun);
        $results['completed_admins'] = $this->purgeCompletedAdmins(dryRun: $dryRun);
        $results['email_tracking'] = $this->purgeEmailTracking(dryRun: $dryRun);
        $results['sessions'] = $this->purgeSessions(dryRun: $dryRun);
        $results['login_links'] = $this->purgeOldLoginLinks(dryRun: $dryRun);

        return $results;
    }
}
