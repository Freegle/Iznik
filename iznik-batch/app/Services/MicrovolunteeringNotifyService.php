<?php

namespace App\Services;

use App\Models\Membership;
use App\Models\MessageAutomod;
use App\Services\Automod\AutomodMode;
use Carbon\Carbon;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Log;

/**
 * Sends onsite notifications asking active users to review pending messages.
 *
 * Migrated from the legacy V1 PHP microvolunteering cron script → MicroVolunteering::notifyForMessages().
 *
 * For each recent message from a microvolunteering-enabled group that has not yet
 * had a notification sent today, finds up to 10 eligible users per message and
 * inserts a users_notifications row of type 'Exhort' for each.
 *
 * Pending-collection messages require Moderate or Advanced trustlevel.
 * Approved-collection messages target regular Members with any trust level.
 */
class MicrovolunteeringNotifyService
{
    private const NOTIFICATION_TYPE = 'Exhort';
    private const NOTIFICATION_TITLE = 'Could you review this message to help us keep the site safe?';
    private const SELF_PUBLISHING_TITLE = 'Could you check this post before it goes live?';
    private const MAX_PER_USER = 3;
    private const CANDIDATES_PER_MESSAGE = 10;
    // Only mark-seen notifications from the recent window. There are ~2.5M unseen
    // type='Exhort' rows and no index on `type`, so an unbounded UPDATE full-scans
    // and holds gap/next-key locks across the whole range for the duration of the
    // (every-5-min) run — blocking concurrent Exhort inserts with 1205 lock-wait
    // timeouts (Sentry 2026-07-06) and risking Galera on the large write. Reviews
    // happen within days of the notification, and the touser_2 (timestamp,seen,mailed)
    // index range-scans this cheaply, so a 7-day bound keeps it correct + tiny.
    private const MARK_SEEN_WINDOW_DAYS = 7;

    /** @var array<string, int[]> "{groupid}:{P|A}" => active member userid[] cache for the current run */
    private array $eligibleCache = [];

    /** @var array<int, bool> userid => true for users with any Exhort microvolunteering notification today */
    private array $alreadyNotifiedToday = [];

    /** @var array<int, array<int, bool>> msgid => {userid => true} for users who already reviewed that message */
    private array $reviewedByMessage = [];

    public function notifyForMessages(bool $dryRun = false): array
    {
        $this->eligibleCache       = [];
        $this->alreadyNotifiedToday = $this->loadAlreadyNotifiedToday();
        $this->reviewedByMessage    = [];

        // Second surface of Discourse 9856: the exclusion below only stops a NEW
        // duplicate notification from being created. It does nothing about an
        // Exhort notification that already exists and is still unseen for a
        // message the recipient has since reviewed (e.g. inserted before this
        // exclusion existed, or via any other race) - that row would otherwise
        // stay seen=0 for ever, keeping the badge lit and its link re-presenting
        // the already-reviewed post. Sweep those clear on every run, independent
        // of today's candidate set, so the badge/count stays consistent with the
        // review-selection exclusion (confirmed against production: 81 such
        // stuck rows exist at time of writing).
        $staleNotificationsCleared = $this->markStaleReviewedNotificationsSeen($dryRun);

        $stats = [
            'messages_considered'         => 0,
            'users_notified'              => 0,
            'users_skipped'               => 0,
            'stale_notifications_cleared' => $staleNotificationsCleared,
        ];

        // Candidates first, correlation second.
        //
        // This used to be one statement with a LEFT JOIN onto users_notifications
        // correlated by `url LIKE CONCAT('/microvolunteering/message/', messages.id)`.
        // Correlating on a value computed per row is what costs: the optimiser cannot use
        // the url index for it and falls back to scanning, and when the equality form made
        // that index merely eligible it got worse still - a url ref lookup is costed at the
        // whole table because the index cardinality reads as 1, so every one of ~40k outer
        // rows was range-checked and rejected. That version never completed once and the
        // every-five-minute schedule stacked 18 copies against the read node on 2026-09-13.
        //
        // A CONSTANT url is a clean ref lookup on the same index (`type=ref, key=url,
        // rows=1`, 0.001s), so the exclusion is done afterwards with constants. Measured on
        // production: 17.03s for the joined form against 1.00s for this one, over 6,209
        // distinct message ids in 7 chunked lookups, returning a result set identical row
        // for row (23,926 rows both ways).
        // keep-raw: correlated NOT EXISTS over the most-recent outcome, which the builder cannot render.
        $msgs = DB::select("
            SELECT messages.id, messages.fromuser, messages_groups.groupid, messages.subject, messages_groups.collection,
                   messages_groups.arrival, poster.ourPostingStatus AS posterstatus,
                   messages_groups.needs_moderator,
                   ma.verdict AS automodverdict, ma.mode AS automodmode, ma.created AS automodcreated,
                   messages.editedat AS editedat, messages_groups.contentcheck_checked_at AS checkedat
            FROM messages
            INNER JOIN messages_groups ON messages.id = messages_groups.msgid
            INNER JOIN `groups` ON messages_groups.groupid = groups.id
            LEFT JOIN memberships poster ON poster.userid = messages.fromuser AND poster.groupid = messages_groups.groupid
            LEFT JOIN messages_automod ma ON ma.msgid = messages.id AND ma.groupid = messages_groups.groupid
            WHERE messages_groups.arrival > DATE_SUB(NOW(), INTERVAL 1 DAY)
              AND messages.deleted IS NULL
              -- A hold is per-group. Every other predicate here is already
              -- scoped to this messages_groups row (arrival, and groupid via
              -- the SELECT above); this one wasn't. messages.heldby is a
              -- legacy message-wide mirror that nothing writes any more, so
              -- checking it here let a copy held on this row's group still
              -- be offered up for \"please review\" - the hold only ever
              -- belonged to the group it was placed on.
              AND messages_groups.heldby IS NULL
              -- Only a copy a member can still vote on. A copy retracted from a
              -- group keeps its arrival time, and the vote is refused for a group
              -- whose copy is gone, so asking there only produced a 403 (SR-DYS36).
              AND messages_groups.deleted = 0
              AND messages_groups.collection IN ('Pending', 'Approved')
              -- Nor a post that is finished: its latest outcome is Taken, Received
              -- or Withdrawn (a later Repost makes it live again).
              AND NOT EXISTS (
                  SELECT 1 FROM messages_outcomes mo
                   WHERE mo.msgid = messages.id
                     AND mo.outcome IN ('Taken', 'Received', 'Withdrawn')
                     AND NOT EXISTS (
                         SELECT 1 FROM messages_outcomes later
                          WHERE later.msgid = mo.msgid AND later.id > mo.id
                     )
              )
              AND groups.microvolunteering = 1
        ");

        $msgs = $this->withoutMessagesNotifiedToday($msgs);

        $stats['messages_considered'] = count($msgs);

        // Posts that will publish by themselves come first: a human look matters most
        // while the auto-approve wait is still running. Each carries the minutes left. The rest
        // keep the order they were read in (usort is stable), and with no such post nothing moves.
        $minutesLeft = [];
        foreach ($msgs as $msg) {
            $left = $this->minutesUntilSelfPublish($msg);
            if ($left !== null) {
                $minutesLeft[$msg->id] = $left;
            }
        }
        usort($msgs, function ($a, $b) use ($minutesLeft) {
            $la = $minutesLeft[$a->id] ?? PHP_INT_MAX;
            $lb = $minutesLeft[$b->id] ?? PHP_INT_MAX;
            return $la <=> $lb;
        });

        // Users who have already recorded a CheckMessage microaction for a message
        // must never be re-notified about it. Without this, a rippling post - whose
        // messages_groups.arrival is refreshed each time it ripples into a new group -
        // keeps re-entering the "arrival within 1 day" gate and re-lights the same
        // person's "post to check" badge for ever, even after they have reviewed it.
        // See Discourse 9856.
        $this->reviewedByMessage = $this->loadReviewedByMessage(
            array_values(array_unique(array_map(fn ($m) => (int) $m->id, $msgs)))
        );

        Log::info("MicrovolunteeringNotify: considering " . count($msgs) . " messages");

        $notifiedThisRun = [];

        foreach ($msgs as $msg) {
            $url = '/microvolunteering/message/' . $msg->id;

            $candidates = $this->pickCandidates($msg, $notifiedThisRun);

            foreach ($candidates as $candidate) {
                $uid = $candidate->userid;

                if (in_array($uid, $notifiedThisRun)) {
                    $stats['users_skipped']++;
                    continue;
                }

                $existingCount = DB::table('users_notifications')
                    ->where('touser', $uid)
                    ->where(function ($q) use ($url) {
                        $q->where('url', 'like', $url)
                          ->orWhere('timestamp', '>=', now()->subDay());
                    })
                    ->where('type', self::NOTIFICATION_TYPE)
                    ->count();

                if ($existingCount >= self::MAX_PER_USER) {
                    $stats['users_skipped']++;
                    continue;
                }

                Log::debug("MicrovolunteeringNotify: notify user {$uid} about message {$msg->id}");

                if (!$dryRun) {
                    DB::table('users_notifications')->insert([
                        'fromuser'   => null,
                        'touser'     => $uid,
                        'type'       => self::NOTIFICATION_TYPE,
                        'newsfeedid' => null,
                        'url'        => $url,
                        'title'      => isset($minutesLeft[$msg->id]) ? self::SELF_PUBLISHING_TITLE : self::NOTIFICATION_TITLE,
                        'text'       => isset($minutesLeft[$msg->id])
                            ? 'This post could go live in about ' . $minutesLeft[$msg->id] . ' minute' . ($minutesLeft[$msg->id] === 1 ? '' : 's')
                                . ' unless someone spots a problem. Click here to review: ' . $msg->subject
                            : 'Click here to review: ' . $msg->subject,
                    ]);
                }

                $notifiedThisRun[] = $uid;
                $stats['users_notified']++;
            }
        }

        return $stats;
    }

    /**
     * Minutes until a pending post publishes by itself, or null when it will not: only a
     * post from a member with no posting status, on an approve-mode community, that
     * automated review has approved in approve mode (a current decision: later than any edit and
     * than the latest content check) is on that path. A post the review held, or has not decided
     * yet, or that a moderator sent back, waits for a moderator and gets the ordinary wording. The
     * wait runs from the later of arrival and the decision, as AutoApproveCleanService counts it;
     * the quality sample is not checked here, hence "could go live". Never below one minute.
     */
    private function minutesUntilSelfPublish(object $msg): ?int
    {
        if (($msg->collection ?? null) !== 'Pending' || ($msg->posterstatus ?? null) !== null) {
            return null;
        }

        if (!AutomodMode::isApproveMode((int) $msg->groupid)) {
            return null;
        }

        if (($msg->automodverdict ?? null) !== MessageAutomod::VERDICT_APPROVE
            || ($msg->automodmode ?? null) !== MessageAutomod::MODE_APPROVE
            || empty($msg->automodcreated)
            || (int) ($msg->needs_moderator ?? 0) === 1) {
            return null;
        }

        $decided = Carbon::parse($msg->automodcreated);
        // The clean cron needs the decision strictly newer than the edit and the content check, so a
        // check or edit in the same second is not a current decision.
        if ((!empty($msg->editedat) && Carbon::parse($msg->editedat)->gte($decided))
            || (!empty($msg->checkedat) && Carbon::parse($msg->checkedat)->gte($decided))) {
            return null;
        }

        $from = Carbon::parse($msg->arrival)->max($decided);
        $sinceFrom = max(0, (int) floor(now()->diffInMinutes($from, true)));

        return max(1, app(AutoApproveCleanService::class)->delayMinutes() - $sinceFrom);
    }

    /**
     * Pick up to CANDIDATES_PER_MESSAGE eligible reviewers for a message.
     *
     * V1 (and the original Laravel port) ran a `memberships ⨝ users LEFT JOIN
     * users_notifications … ORDER BY RAND() LIMIT 10` query per message,
     * which made MySQL evaluate the LEFT JOIN against `users_notifications`
     * for every member of the group and then sort the result. Across ~1900
     * messages that took ~3 minutes per cron tick.
     *
     * This version replaces that with three cheap pieces:
     *
     *   1. The active-member pool per (group, collection) — fetched once
     *      per pair from `memberships ⨝ users` with the lastaccess/trust/
     *      role predicates only. Cached for the run.
     *   2. The set of users who already received any microvolunteering
     *      Exhort notification in the last 24 h — fetched once at the
     *      start of the run and held as a {userid => true} map.
     *   3. Per-message: filter the cached pool by removing the poster,
     *      anyone in `notifiedThisRun`, and anyone already-notified-today;
     *      then `array_rand` up to CANDIDATES_PER_MESSAGE.
     *
     * Behaviourally close to V1: each eligible user has approximately
     * uniform probability of being picked per message, MAX_PER_USER cap
     * still applies via the existence-check in the caller, and the
     * `notifiedThisRun` dedup mirrors V1's $notified array.
     *
     * @return array<object{userid:int}>
     */
    private function pickCandidates(object $msg, array $notifiedThisRun): array
    {
        $pool = $this->getActivePoolForGroup($msg->groupid, $msg->collection);

        if (empty($pool)) {
            return [];
        }

        $skip = array_flip($notifiedThisRun);
        $skip[$msg->fromuser] = true;

        $reviewed = $this->reviewedByMessage[$msg->id] ?? [];

        $available = [];
        foreach ($pool as $uid) {
            if (isset($skip[$uid])) {
                continue;
            }
            if (isset($this->alreadyNotifiedToday[$uid])) {
                continue;
            }
            if (isset($reviewed[$uid])) {
                // Already reviewed this message - don't ask again.
                continue;
            }
            $available[] = $uid;
        }

        if (empty($available)) {
            return [];
        }

        if (count($available) <= self::CANDIDATES_PER_MESSAGE) {
            $picked = $available;
        } else {
            $keys   = (array) array_rand($available, self::CANDIDATES_PER_MESSAGE);
            $picked = [];
            foreach ($keys as $k) {
                $picked[] = $available[$k];
            }
        }

        return array_map(fn (int $uid) => (object) ['userid' => $uid], $picked);
    }

    /**
     * Active members for (group, collection-type), cached per run.
     *
     * For a Pending message: members active in the past 31 days with
     * trustlevel Moderate/Advanced (any role).
     *
     * For non-Pending: members active in the past 31 days with role=Member
     * and trustlevel Basic/Moderate/Advanced.
     *
     * The "no microvolunteering notification today" filter is applied
     * per-message via the run-scoped `alreadyNotifiedToday` map — it
     * doesn't appear here so this query stays index-friendly.
     *
     * @return int[]
     */
    private function getActivePoolForGroup(int $groupid, string $collection): array
    {
        $key = $groupid . ':' . ($collection === 'Pending' ? 'P' : 'A');

        if (isset($this->eligibleCache[$key])) {
            return $this->eligibleCache[$key];
        }

        $query = DB::table('memberships')
            ->join('users', 'memberships.userid', '=', 'users.id')
            ->where('memberships.groupid', $groupid)
            ->where('users.lastaccess', '>=', now()->subDays(31))
            ->distinct()
            ->select('memberships.userid');

        if ($collection === 'Pending') {
            $query->whereIn('users.trustlevel', ['Moderate', 'Advanced']);
        } else {
            $query->where('memberships.role', Membership::ROLE_MEMBER)
                  ->whereIn('users.trustlevel', ['Basic', 'Moderate', 'Advanced']);
        }

        $this->eligibleCache[$key] = $query->pluck('userid')->map(fn ($v) => (int) $v)->all();

        return $this->eligibleCache[$key];
    }

    /**
     * Drop candidate rows whose message already had a microvolunteering Exhort
     * notification in the last day. This is the anti-join that used to sit in the
     * candidate query as a correlated LEFT JOIN.
     *
     * The exclusion is by MESSAGE, not by message and group, which is what the join it
     * replaces did: `users_notifications.id IS NULL` against a condition naming only
     * messages.id. A notification about a message therefore takes it out of the running
     * for every group it sits on, the same as before.
     *
     * Chunked because the point is that every url is a constant: an IN list of constants
     * is a ref lookup per value on the url index, where the computed CONCAT the join used
     * could not be. 1,000 per chunk needed 7 statements and 0.28s for a day of messages.
     *
     * @param object[] $msgs
     * @return object[]
     */
    private function withoutMessagesNotifiedToday(array $msgs): array
    {
        if (empty($msgs)) {
            return [];
        }

        $ids = array_values(array_unique(array_map(fn ($m) => (int) $m->id, $msgs)));

        $notified = [];
        foreach (array_chunk($ids, 1000) as $chunk) {
            $urls = array_map(fn ($id) => '/microvolunteering/message/' . $id, $chunk);
            $placeholders = implode(',', array_fill(0, count($urls), '?'));

            $rows = DB::select(
                "SELECT url
                 FROM users_notifications
                 WHERE type = ?
                   AND timestamp >= DATE_SUB(NOW(), INTERVAL 1 DAY)
                   AND url IN ($placeholders)",
                array_merge([self::NOTIFICATION_TYPE], $urls)
            );

            foreach ($rows as $row) {
                $notified[$row->url] = true;
            }
        }

        if (empty($notified)) {
            return $msgs;
        }

        return array_values(array_filter(
            $msgs,
            fn ($m) => !isset($notified['/microvolunteering/message/' . (int) $m->id])
        ));
    }

    /**
     * Build {msgid => {userid => true}} for users who have already recorded a
     * CheckMessage microaction for each of the given messages. Preloaded once per
     * run (mirrors loadAlreadyNotifiedToday) so pickCandidates can skip anyone who
     * has already reviewed the message without a per-candidate query.
     *
     * @param int[] $msgids
     * @return array<int, array<int, bool>>
     */
    private function loadReviewedByMessage(array $msgids): array
    {
        if (empty($msgids)) {
            return [];
        }

        $rows = DB::table('microactions')
            ->select('userid', 'msgid')
            ->where('actiontype', 'CheckMessage')
            ->whereIn('msgid', $msgids)
            ->get();

        $map = [];
        foreach ($rows as $row) {
            $map[(int) $row->msgid][(int) $row->userid] = true;
        }
        return $map;
    }

    /**
     * Build {userid => true} for users with any microvolunteering Exhort
     * notification in the last 24 h. Equivalent to the per-message
     * `LEFT JOIN users_notifications … IS NULL` filter the V1 candidate
     * query did, hoisted out of the per-message hot loop.
     *
     * @return array<int, bool>
     */
    private function loadAlreadyNotifiedToday(): array
    {
        $rows = DB::table('users_notifications')
            ->select('touser')
            ->distinct()
            ->where('timestamp', '>=', now()->subDay())
            ->where('url', 'like', '/microvolunteering/message/%')
            ->where('type', self::NOTIFICATION_TYPE)
            ->get();

        $set = [];
        foreach ($rows as $row) {
            $set[(int) $row->touser] = true;
        }
        return $set;
    }

    /**
     * Mark seen any existing Exhort "post to check" notification whose recipient
     * has already recorded a CheckMessage microaction for the message it points
     * at. The per-message exclusion in pickCandidates only prevents a NEW
     * duplicate from being created; it cannot retroactively clear a notification
     * that already exists (e.g. inserted before this exclusion shipped, or via
     * any other race). Without this sweep the badge stays lit and the
     * notification's link keeps re-presenting an already-reviewed post
     * indefinitely. See Discourse 9856.
     *
     * @return int Number of notifications cleared (0 in dry-run mode, since
     *             nothing is written).
     */
    private function markStaleReviewedNotificationsSeen(bool $dryRun): int
    {
        // keep-raw: both statements below join on
        // un.url = CONCAT('/microvolunteering/message/', ma.msgid) - a per-row
        // correlated string built from the joined microactions.msgid column. There is
        // no query-builder method that projects CONCAT() over a column, so the join
        // condition (and therefore the surrounding UPDATE ... JOIN / COUNT ... JOIN)
        // has to stay raw SQL. The UPDATE also needs its own raw statement rather than
        // update() with a join, since the query builder has no join-update construct.
        if ($dryRun) {
            $row = DB::selectOne(
                "SELECT COUNT(*) AS count
                 FROM users_notifications un
                 INNER JOIN microactions ma
                     ON ma.userid = un.touser
                     AND ma.actiontype = 'CheckMessage'
                     AND un.url = CONCAT('/microvolunteering/message/', ma.msgid)
                 WHERE un.type = ? AND un.seen = 0
                   AND un.timestamp >= DATE_SUB(NOW(), INTERVAL " . self::MARK_SEEN_WINDOW_DAYS . " DAY)",
                [self::NOTIFICATION_TYPE]
            );

            return (int) $row->count;
        }

        // keep-raw: the join condition un.url = CONCAT('/microvolunteering/message/', ma.msgid)
        // applies CONCAT() to a column - no builder method projects that, and expressing it
        // via join()->on()->whereRaw() would still leave a raw fragment (whereRaw is itself a
        // raw call site), so the whole UPDATE ... JOIN stays as one raw statement.
        return DB::update(
            "UPDATE users_notifications un
             INNER JOIN microactions ma
                 ON ma.userid = un.touser
                 AND ma.actiontype = 'CheckMessage'
                 AND un.url = CONCAT('/microvolunteering/message/', ma.msgid)
             SET un.seen = 1
             WHERE un.type = ? AND un.seen = 0
               AND un.timestamp >= DATE_SUB(NOW(), INTERVAL " . self::MARK_SEEN_WINDOW_DAYS . " DAY)",
            [self::NOTIFICATION_TYPE]
        );
    }
}
