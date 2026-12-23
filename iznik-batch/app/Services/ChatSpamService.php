<?php

namespace App\Services;

use App\Database\Sql;
use App\Models\Membership;
use App\Mail\Chat\SpamWarningMail;
use App\Models\ChatMessage;
use App\Models\Group;
use App\Models\Message;
use App\Models\MessageGroup;
use App\Models\User;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Log;
use Illuminate\Support\Facades\Mail;

/**
 * Processes chat spam:
 *   1. Finds chat rooms where one participant is a known spammer and warns the innocent party.
 *   2. Auto-marks pending chat messages from high-rejection-rate users as spam.
 *
 * Mirrors V1 cron/chat_spam.php.
 */
class ChatSpamService
{
    /** How many days back to look for recent spam messages. */
    private const SPAM_LOOKBACK_DAYS = 31;

    /** Minimum number of rejected messages before auto-marking. */
    private const AUTO_MARK_THRESHOLD = 5;

    /**
     * Warn innocent users who have been chatting with spammers.
     *
     * Finds User2User chat rooms active in the last 7 days where one user is a known
     * spammer (spam_users.collection='Spammer') and the room hasn't already been flagged.
     * Sends a warning email to the non-spam user.
     *
     * @return int Number of warning emails sent.
     */
    public function warnInnocentUsers(bool $dryRun = false): int
    {
        $since = now()->subDays(7)->toDateTimeString();

        // One arm per side of the room: a spammer can be user1 or user2, and
        // the raw statement UNIONed the two rather than using an OR so that
        // each arm can use the index on its own join column.
        $arm = fn (string $side) => DB::table('chat_rooms')
            ->select('chat_rooms.id', 'spam_users.userid as spammer_id', 'user1', 'user2')
            ->join('spam_users', $side, '=', 'spam_users.userid')
            ->where('latestmessage', '>=', $since)
            ->where('flaggedspam', 0)
            ->where('spam_users.collection', 'Spammer');

        // ->union(), not ->unionAll(): the raw statement said UNION, which
        // de-duplicates. A room where BOTH users are spammers appears in both
        // arms, so unionAll would double-warn it.
        $rooms = $arm('user1')->union($arm('user2'))->get()->all();

        $sent = 0;

        foreach ($rooms as $room) {
            // Make sure there are visible messages (not just held/rejected)
            $visibleCount = DB::table('chat_messages')
                ->where('chatid', $room->id)
                ->where('reviewrequired', 0)
                ->where('reviewrejected', 0)
                ->where('processingsuccessful', 1)
                ->count();

            if ($visibleCount === 0) {
                continue;
            }

            $innocentId = $room->user1 == $room->spammer_id ? $room->user2 : $room->user1;
            $innocent = User::find($innocentId);

            if (! $innocent || ! $innocent->email_preferred) {
                continue;
            }

            $spammer = User::find($room->spammer_id);
            $spammerName = $spammer ? ($spammer->displayname ?? $spammer->fullname ?? 'Unknown') : 'Unknown';

            // Find a subject and reply-to from any related message in this chat
            [$replyTo, $replyName, $subject] = $this->findReplyDetails($room->id, $innocent);

            try {
                if (!$dryRun) {
                    $mail = new SpamWarningMail($innocent, $spammerName, $subject, $replyTo, $replyName);
                    app(\App\Services\EmailSpoolerService::class)->spool($mail, $innocent->email_preferred);

                    DB::table('chat_rooms')->where('id', $room->id)->update(['flaggedspam' => 1]);

                    Log::info('Chat spam warning sent', [
                        'chat_id'    => $room->id,
                        'innocent'   => $innocentId,
                        'spammer'    => $room->spammer_id,
                    ]);
                }

                $sent++;
            } catch (\Throwable $e) {
                Log::error('Failed to send chat spam warning', [
                    'chat_id' => $room->id,
                    'error'   => $e->getMessage(),
                ]);
            }
        }

        return $sent;
    }

    /**
     * Auto-mark pending review messages from probable spammers as rejected.
     *
     * Users with >5 chat messages rejected by a moderator in the last 31 days, who have never had a
     * message approved, and who are not moderators, are considered probable spammers.
     * Any of their messages still held for review are automatically rejected.
     * Only a moderator's rejections count: block keyword drops, the stale review clean-up and this
     * check's own earlier rejections have no human reviewer, so they cannot lock a member out.
     *
     * @return int Number of messages auto-marked as spam.
     */
    public function autoMarkSpam(bool $dryRun = false): int
    {
        $start = now()->subDays(self::SPAM_LOOKBACK_DAYS)->toDateString();

        // keep-raw: an aliased COUNT(*) alongside the grouped userid column in
        // a multi-row SELECT list under GROUP BY has no builder form.
        //
        // FORCE INDEX (date): left to itself the optimiser ranges over the reviewedby index,
        // which covers every message a moderator ever reviewed (about 515,000 rows), and only
        // then applies the 31-day window. On production that took 11.3s every five minutes; the
        // date index reads only the window (about 289,000 rows) and took 2.8s for the same rows.
        $users = DB::select(
            "SELECT DISTINCT chat_messages.userid, COUNT(*) AS count
             FROM chat_messages" . Sql::forceIndex('date') . "
             LEFT JOIN spam_users ON spam_users.userid = chat_messages.userid
             INNER JOIN users ON users.id = chat_messages.userid
             WHERE chat_messages.date >= ?
               AND reviewrejected = 1
               AND chat_messages.reviewedby IS NOT NULL
               AND chat_messages.reviewedby NOT IN (
                   SELECT userid FROM users_emails WHERE email = ? AND userid IS NOT NULL
               )
               AND (spam_users.collection IS NULL OR spam_users.collection != 'Whitelisted')
               AND users.systemrole = ?
             GROUP BY chat_messages.userid
             HAVING COUNT(*) > ?
             ORDER BY count DESC",
            [$start, ChatReviewPendingService::SYSTEM_MOD_EMAIL, User::SYSTEMROLE_USER, self::AUTO_MARK_THRESHOLD]
        );

        $count = 0;

        foreach ($users as $user) {
            $user = (object) $user;

            $isModerator = DB::table('memberships')
                ->where('userid', $user->userid)
                ->whereIn('role', [Membership::ROLE_MODERATOR, Membership::ROLE_OWNER])
                ->exists();

            if ($isModerator) {
                continue;
            }

            // Skip if a moderator ever approved one of their messages (could be spoofed).
            // Approving clears reviewrequired and records the reviewer.
            $hasApproved = DB::table('chat_messages')
                ->where('userid', $user->userid)
                ->where('reviewrequired', 0)
                ->whereNotNull('reviewedby')
                ->where('reviewrejected', 0)
                ->exists();

            if ($hasApproved) {
                continue;
            }

            $pending = DB::table('chat_messages')
                ->where('userid', $user->userid)
                ->where('reviewrequired', 1)
                ->whereNull('reviewedby')
                ->count();

            if ($pending === 0) {
                continue;
            }

            if (!$dryRun) {
                DB::table('chat_messages')
                    ->where('userid', $user->userid)
                    ->where('reviewrequired', 1)
                    ->whereNull('reviewedby')
                    ->update([
                        'reviewrequired' => 0,
                        'processingrequired' => 0,
                        'processingsuccessful' => 0,
                        'reviewrejected' => 1,
                        'reviewedby' => null,
                    ]);

                Log::info('Auto-marked chat messages as spam', [
                    'userid'  => $user->userid,
                    'count'   => $pending,
                    'rejects' => $user->count,
                ]);
            }

            $count += $pending;
        }

        return $count;
    }

    /**
     * Find a suitable reply-to address and message subject for the spam warning email.
     *
     * Tries to find the group that the chat was about via refmsgids, falling back to the
     * innocent user's first group membership.
     *
     * @return array{0: string, 1: string, 2: string|null} [replyTo, replyName, subject]
     */
    private function findReplyDetails(int $chatId, User $innocent): array
    {
        $support = config('freegle.mail.support', 'support@ilovefreegle.org');
        $siteName = config('freegle.branding.name', 'Freegle');
        $groupDomain = config('freegle.mail.group_domain', 'groups.ilovefreegle.org');

        $replyTo = $support;
        $replyName = $siteName;
        $subject = null;

        // Look for a related message in this chat via refmsgid
        $refMsg = DB::table('chat_messages')
            ->where('chatid', $chatId)
            ->whereNotNull('refmsgid')
            ->orderByDesc('id')
            ->value('refmsgid');

        if ($refMsg) {
            $msg = Message::find($refMsg);
            if ($msg) {
                $subject = $msg->subject;
                // messages_groups has no `id` column (PK is composite (msgid, groupid)).
                // Use `arrival` to pick the most recent attachment if multiple exist.
                $groupId = MessageGroup::where('msgid', $msg->id)
                    ->orderByDesc('arrival')
                    ->value('groupid');

                if ($groupId) {
                    $group = Group::find($groupId);
                    if ($group) {
                        $replyTo = $group->nameshort.'-volunteers@'.$groupDomain;
                        $replyName = ($group->namefull ?? $group->nameshort ?? $siteName).' Volunteers';
                    }
                }
            }
        }

        if ($replyTo === $support) {
            // Fall back to first group the innocent user is a member of
            $groupId = DB::table('memberships')
                ->where('userid', $innocent->id)
                ->value('groupid');

            if ($groupId) {
                $group = Group::find($groupId);
                if ($group) {
                    $replyTo = $group->nameshort.'-volunteers@'.$groupDomain;
                    $replyName = ($group->namefull ?? $group->nameshort ?? $siteName).' Volunteers';
                }
            }
        }

        return [$replyTo, $replyName, $subject];
    }
}
