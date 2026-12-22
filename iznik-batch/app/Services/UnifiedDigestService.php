<?php

namespace App\Services;

use App\Database\Sql;
use App\Database\Spatial;
use App\Database\Expressions\JsonUnquote;
use App\Database\Expressions\Alias;
use App\Database\Expressions\Arithmetic;
use App\Database\Expressions\CaseWhen;
use App\Database\Expressions\CastAs;
use App\Database\Expressions\Coalesce;
use App\Database\Expressions\Comparison;
use App\Database\Expressions\Crc32;
use App\Database\Expressions\DateAdd;
use App\Database\Expressions\Exists;
use App\Database\Expressions\Greatest;
use App\Database\Expressions\InsertedValue;
use App\Database\Expressions\IsNull;
use App\Database\Expressions\JsonExtract;
use App\Database\Expressions\Logical;
use App\Database\Expressions\Not;
use App\Database\Expressions\Point;
use App\Database\Expressions\StAsText;
use App\Database\Expressions\StContains;
use App\Database\Expressions\StGeometryType;
use App\Database\Expressions\StSrid;
use App\Database\Expressions\Value;
use App\Mail\Digest\DigestStyle;
use App\Mail\Digest\UnifiedDigest;
use App\Mail\Traits\FeatureFlags;
use App\Models\ChatMessage;
use App\Models\Membership;
use App\Models\Message;
use App\Models\MessageGroup;
use App\Models\User;
use App\Models\UserDigest;
use App\Services\Ripple\DigestPostScorer;
use App\Services\Ripple\DistancePreferenceFilter;
use App\Services\Ripple\RingIndex;
use App\Services\Ripple\RoutingRetryableException;
use Illuminate\Support\Collection;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Facades\Log;
use Illuminate\Support\Facades\Mail;

/**
 * Service for sending unified Freegle digests.
 *
 * This replaces the per-group digest system with a user-centric approach:
 * - One digest per user containing posts from all their communities
 * - Cross-posted items are deduplicated (shown once with "Posted to: A, B, C")
 * - Progress tracked per-user instead of per-group
 */
class UnifiedDigestService
{
    use FeatureFlags;

    public const EMAIL_TYPE = 'UnifiedDigest';

    /** The deferral gate, resolved once per run. */
    private ?\App\Services\Mail\MailSuppressionService $suppressionService = NULL;

    /**
     * Whether a provider is currently refusing our mail to this member.
     *
     * Consulted before every render. The service is a singleton and caches
     * the active suppression set in-process, so this stays cheap enough to
     * call once per recipient across tens of thousands of members.
     */
    private function suppressions(): \App\Services\Mail\MailSuppressionService
    {
        if ($this->suppressionService === NULL) {
            $this->suppressionService = app(\App\Services\Mail\MailSuppressionService::class);
        }

        return $this->suppressionService;
    }

    /** Per-run cache of post reach radius in metres, keyed by msgid. */
    private array $reachRadiusCache = [];

    /**
     * Digest mode constants.
     */
    public const MODE_IMMEDIATE = 'immediate';
    public const MODE_DAILY = 'daily';
    /** Reach-mail: decoupled, sharded pass that mails members newly inside a rippling post's reach. */
    public const MODE_REACH = 'reach';

    /**
     * Hard ceiling on how many posts getPostsForUser() loads into memory in one run.
     *
     * A digest renders at most DigestStyle::DIGEST_POST_CAP (65) posts, but the load is
     * unbounded by nature: it fetches every post since the member's last-digest cursor.
     * When the daily run falls behind (or a member is in many groups after rippling), that
     * window grows to days × groups and the eager-loaded Collection (attachments/fromUser/
     * groups) blows the PHP memory_limit — the run then dies part-way, so higher-id members
     * are never reached, their cursor stays stale, and the next run's window is even bigger
     * (self-amplifying). Capping the LOAD bounds per-member memory regardless of backlog:
     * updateDigestTracker() advances the cursor past exactly what was loaded. Kept well above
     * the render cap so scoring/dedup still choose from a large pool for normal daily volume.
     * A window that fills it while the cursor is more than DIGEST_SKIP_AHEAD_HOURS old is not
     * drained oldest-first: see loadPostsForUser().
     */
    public const DIGEST_LOAD_CAP = 500;

    /**
     * How far back a backlogged member's window starts. A member in many busy communities can
     * get more than DIGEST_LOAD_CAP rows a day, so draining oldest-first never catches up and
     * each digest is built from older and older posts. When the window from the cursor fills
     * the cap and the cursor is older than this, the window is the newest DIGEST_LOAD_CAP rows
     * of the last this-many hours instead, and the cursor moves to the newest of them.
     */
    public const DIGEST_SKIP_AHEAD_HOURS = 24;

    /**
     * How long a post the cap left out keeps being offered again (users_digests.carryover).
     *
     * A carried post is shown only in the room DIGEST_POST_CAP leaves once the new posts are
     * in (see newPostsFirst), so a member whose daily volume is above the cap may never have
     * room for it. Without an age bound it would then be re-offered for as long as it stayed
     * live - measured at up to 59 days on production - and it would sit at the head of every
     * window, because the load query is oldest-first and carried posts are older than the
     * cursor. Three days is two further chances after the digest that could not fit it; past
     * that it is not news to anybody.
     */
    public const CARRYOVER_MAX_AGE_DAYS = 3;

    /**
     * How long a post the reach gate held back stays eligible for a member's daily digest
     * (users_digests.held_back), counted from the post's arrival.
     *
     * The cursor moves past a post the gate excluded, so without this list a post whose reach
     * grows over the member after that is never mailed. Reach grows on a hazard schedule of
     * 1, 3, 6, 12, 24, 48, 72, 120 and 168 hours. On production, members enter a post's reach
     * after the first six hours in about 7% of cases, and 99.7% of entries are within 72
     * hours; the rest are 120 and 168 hour steps that reach few members. Three days therefore
     * keeps almost every late entrant, and it is also the age past which a post is no longer
     * news (the same bound as CARRYOVER_MAX_AGE_DAYS).
     */
    public const HELD_BACK_MAX_AGE_DAYS = 3;

    /**
     * The most held-back ids kept per member (the newest are kept). Each id costs one slot of
     * DIGEST_LOAD_CAP through the primary-key arm in getPostsForUser(), so the list is bounded
     * in the same way carryoverFrom() bounds the carryover.
     */
    public const HELD_BACK_MAX = 200;

    /**
     * Send unified digests to users who want them.
     *
     * @param string $mode One of MODE_IMMEDIATE or MODE_DAILY
     * @param int|null $userId Specific user ID to process (for testing)
     * @return array Statistics about the operation
     */
    public function sendDigests(string $mode, ?int $userId = null, ?int $limit = null, bool $dryRun = false, ?int $groupId = null, int $shard = 0, int $shards = 1, ?callable $shouldStop = null): array
    {
        if ($mode === self::MODE_IMMEDIATE) {
            return $this->sendImmediateDigests($limit, $dryRun, $groupId, $userId, $shard, $shards, $shouldStop);
        }

        if ($mode === self::MODE_REACH) {
            return $this->sendReachDigests($limit, $dryRun, $shard, $shards, $shouldStop);
        }

        $stats = [
            'users_processed' => 0,
            'emails_sent' => 0,
            'no_new_posts' => 0,
            'suppressed' => 0,
            'errors' => 0,
        ];

        // Check if this email type is enabled.
        if (!self::isEmailTypeEnabled(self::EMAIL_TYPE)) {
            Log::info('UnifiedDigest emails disabled via FREEGLE_MAIL_ENABLED_TYPES');

            return $stats;
        }

        $users = $this->getUsersForDigest($mode, $userId, $shard, $shards);

        if ($limit) {
            $users = $users->take($limit);
        }

        foreach ($users as $user) {
            // Graceful interrupt: SIGTERM/SIGINT (or an abort-file touch) flips
            // the caller's shouldStop flag. Check between users so a kill
            // drains the current per-user spool write before exiting — at
            // worst one duplicate next run, never a torn write.
            if ($shouldStop !== null && $shouldStop()) {
                $stats['stopped'] = TRUE;
                Log::info('UnifiedDigestService: Daily digest stopping on shutdown signal', [
                    'users_processed' => $stats['users_processed'],
                    'emails_sent'     => $stats['emails_sent'],
                ]);
                break;
            }

            try {
                $result = $this->sendDigestToUser($user, $mode, $dryRun);

                if ($result['status'] === 'sent') {
                    $stats['emails_sent'] += $result['count'];
                } elseif ($result['status'] === 'no_posts') {
                    $stats['no_new_posts']++;
                } elseif ($result['status'] === 'suppressed') {
                    $stats['suppressed']++;
                }
            } catch (\Throwable $e) {
                Log::error("UnifiedDigestService: Failed to send digest to user {$user->id}", [
                    'error' => $e->getMessage(),
                    'trace' => $e->getTraceAsString(),
                ]);
                $stats['errors']++;
            }

            $stats['users_processed']++;
        }

        Log::info('UnifiedDigestService: Digest send complete', $stats);

        return $stats;
    }

    /**
     * V1-parity per-group iteration for immediate-mode digests.
     *
     * Mirrors the legacy V1 PHP Digest implementation exactly: walk the V1
     * `groups_digests` table, find new messages per group since that group's
     * cursor, send one notification to every member at emailfrequency=-1
     * (minus the poster), then advance the cursor. Using V1's table directly
     * (rather than a parallel per-user table) keeps both systems' notion of
     * "where we got up to" in sync, so re-enabling V1 in an emergency
     * fallback doesn't double-send.
     *
     * Cursor comparison uses a (arrival, msgid) tuple — V1 only uses arrival
     * and relies on its microsecond uniqueness, but tightening this here is
     * strictly safer for the rare collision case at no extra cost.
     *
     * @param int|null $groupLimit Cap groups processed per run (manual sanity)
     * @param bool $dryRun Skip the spool write and cursor advance
     * @param int|null $groupId Restrict to a single group (manual testing)
     * @param int|null $userId Restrict recipients to one user (manual testing)
     * @param int $shard Shard index (0..shards-1) for parallel workers
     * @param int $shards Total shard count; groups partitioned by MOD(groupid, shards)
     * @return array Statistics about the operation
     */
    public function sendImmediateDigests(?int $groupLimit = null, bool $dryRun = false, ?int $groupId = null, ?int $userId = null, int $shard = 0, int $shards = 1, ?callable $shouldStop = null): array
    {
        $stats = [
            'groups_processed' => 0,
            'users_processed' => 0,
            'emails_sent' => 0,
            'no_new_posts_groups' => 0,
            'errors' => 0,
        ];

        if (!self::isEmailTypeEnabled(self::EMAIL_TYPE)) {
            Log::info('UnifiedDigest emails disabled via FREEGLE_MAIL_ENABLED_TYPES');
            return $stats;
        }

        // This used to carry an EXISTS against memberships, to skip groups with no
        // immediate members at all. It was the single most expensive thing this service
        // did: 0.61-0.88s per execution, run about 232,000 times a day across the shards,
        // roughly one and a half to two cores of the database sustained - to skip 12
        // groups out of 505.
        //
        // Dropping it is safe because it decided nothing. processGroupImmediate selects
        // recipients with exactly the same condition (emailfrequency = Immediate,
        // collection = Approved), so a group with none produces an empty recipient list
        // and sends nothing. And a group that reaches that point with messages but no
        // recipients still advances its cursor, so it cannot re-scan the same messages
        // every tick.
        //
        // The 12 groups now cost one cursor-bounded message lookup each per pass, against
        // a correlated subquery that ran for all 505.
        $query = DB::table('groups_digests as gd')
            ->where('gd.frequency', Membership::EMAIL_FREQUENCY_IMMEDIATE)
            ->select('gd.groupid', 'gd.msgid as cursor_msgid', 'gd.msgdate as cursor_msgdate');

        // Partition groups across parallel shards. MOD(groupid, shards) =
        // shard means each group is owned by exactly one shard. Disjoint
        // → safe to run shards concurrently with no overlap, no advisory
        // locking between them.
        if ($shards > 1) {
            $query->where(new Comparison(new Arithmetic('gd.groupid', '%', $shards), '=', $shard));
        }

        if ($groupId) {
            $query->where('gd.groupid', $groupId);
        }
        if ($groupLimit) {
            $query->limit($groupLimit);
        }

        $touchedUsers = [];

        foreach ($query->cursor() as $row) {
            // Graceful interrupt — check between groups so the in-flight
            // group's cursor advance completes before exit.
            if ($shouldStop !== null && $shouldStop()) {
                $stats['stopped'] = TRUE;
                Log::info('UnifiedDigestService: Immediate digest stopping on shutdown signal', [
                    'groups_processed' => $stats['groups_processed'],
                    'emails_sent'      => $stats['emails_sent'],
                ]);
                break;
            }

            try {
                $result = $this->processGroupImmediate($row, $dryRun, $userId);
                $stats['emails_sent'] += $result['emails'];
                foreach ($result['users'] as $uid) {
                    $touchedUsers[$uid] = true;
                }
                if ($result['emails'] === 0) {
                    $stats['no_new_posts_groups']++;
                }
            } catch (\Exception $e) {
                Log::error("UnifiedDigestService: Failed immediate send for group {$row->groupid}", [
                    'error' => $e->getMessage(),
                    'trace' => $e->getTraceAsString(),
                ]);
                $stats['errors']++;
            }
            $stats['groups_processed']++;
        }

        $stats['users_processed'] = count($touchedUsers);
        Log::info('UnifiedDigestService: Immediate digest send complete', $stats);
        return $stats;
    }

    /**
     * Process one group's immediate-mode notifications.
     *
     * A member gets at most one immediate email per post, however many of their groups it
     * is on. This runs once per group, so a post on several of a member's groups would
     * otherwise be mailed to them once per group - it reaches them as one item and should
     * arrive once. The rippling_reach_notified ledger, which this path already writes to
     * keep the reach mailer from re-mailing, is read here for the same purpose: a later
     * group's pass sees the earlier one's row and skips the recipient.
     *
     * @return array{emails: int, users: int[]}
     */
    protected function processGroupImmediate(object $cursorRow, bool $dryRun, ?int $userFilter = null): array
    {
        $groupid = (int) $cursorRow->groupid;

        // Lockdown holds `email` (plan 2026-09-27-lockdown-switch.md, section 11.7): checked
        // before anything else for this group, including the cursor read below. This group's
        // watermark (groups_digests cursor) advances on every exit path from this function,
        // including "nothing to send" (see .claude/rules/mail-and-data.md - "a digest cursor
        // that moves past posts it never sent") - so a check placed inside the function, after
        // messages have already been examined, would be too late for two of its three exits.
        // Checking here instead means a held group is left completely untouched and is
        // re-examined from the same cursor on the very next pass once email resumes. Counted
        // once per group, not per recipient - matches sendReachDigests and spoolPostToRecipients,
        // which defer the same 'digest_immediate' mail type from its other two entry points.
        $lockdown = app(\App\Services\Lockdown\LockdownService::class);
        $lockdown->ack('mail-loops');
        if ($lockdown->held('email')) {
            $lockdown->count('deferred:digest_immediate');
            return ['emails' => 0, 'users' => []];
        }

        $cursorMsgdate = $cursorRow->cursor_msgdate;
        $cursorMsgid = (int) ($cursorRow->cursor_msgid ?? 0);

        $messages = $this->getGroupMessagesSinceCursor($groupid, $cursorMsgdate, $cursorMsgid);

        if ($messages->isEmpty()) {
            // Every new message in this group is rippling-excluded (delivered by the
            // expander-driven reach mailer instead). Advance the cursor past them to the
            // latest approved post — otherwise, after full rippling rollout the cursor
            // freezes here forever and the (unbounded) scan window grows every tick.
            $this->advanceCursorPastExcluded($groupid, $cursorMsgdate, $cursorMsgid, $dryRun);
            return ['emails' => 0, 'users' => []];
        }

        // Recipients: members at emailfrequency=-1, plus allowlist gate. The
        // inactivity gate must match the daily path's V1-parity threshold
        // (getUsersForDigest: Engage::USER_INACTIVE = 365*12*3600 = 182.5 days),
        // NOT a stricter 90-day cutoff. A 90-day window silently dropped members
        // who are inactive for 90-182.5 days from per-post emails even though V1
        // (Digest.php recipient query had no lastaccess filter at all) and the
        // daily digest would still mail them. NULL lastaccess (new users who have
        // never logged in) are included so a brand-new immediate member gets posts
        // right away.
        $memberQuery = DB::table('memberships')
            ->join('users', 'users.id', '=', 'memberships.userid')
            ->where('memberships.groupid', $groupid)
            ->where('memberships.emailfrequency', Membership::EMAIL_FREQUENCY_IMMEDIATE)
            ->where('memberships.collection', Membership::COLLECTION_APPROVED)
            ->whereNull('users.deleted')
            ->where('users.bouncing', 0)
            ->where(function ($q) {
                $q->whereJsonDoesntContainKey('users.settings->simplemail')
                  ->orWhere('users.settings->simplemail', '!=', User::SIMPLE_MAIL_NONE);
            })
            ->where(function ($q) {
                $q->whereNull('users.lastaccess')
                  ->orWhere('users.lastaccess', '>', now()->subSeconds(365 * 12 * 3600));
            });

        if ($userFilter) {
            $memberQuery->where('memberships.userid', $userFilter);
        }

        $memberIds = $memberQuery->pluck('memberships.userid')->all();

        $allowlist = $this->getImmediateAllowlist();
        if ($allowlist !== ['*'] && !empty($memberIds)) {
            $lower = array_map('strtolower', $allowlist);
            // LOWER(email) is a no-op here: every text column (incl. users_emails.email) is
            // utf8mb4_unicode_ci, so plain equality already matches case-insensitively.
            $memberIds = DB::table('users_emails')
                ->whereIn('userid', $memberIds)
                ->whereIn('email', $lower)
                ->pluck('userid')->unique()->all();
        }

        if (empty($memberIds)) {
            // Advance cursor anyway — there's nothing to mail in this group
            // (config gate, allowlist), so we shouldn't re-scan the same
            // messages forever. V1 advances the cursor unconditionally too.
            $last = $messages->last();
            $this->advanceGroupCursor($groupid, $last->mg_arrival, (int) $last->mg_msgid, $dryRun);
            return ['emails' => 0, 'users' => []];
        }

        $users = User::whereIn('id', $memberIds)
            ->with(['emails', 'memberships'])
            ->get()
            ->keyBy('id');

        // Resolve each recipient's latlng ONCE, before the message loop — not once per
        // message. $users is already a small, once-per-group collection, so this is a
        // single extra pass, not a per-message cost. Used by the distance-preference
        // filter below (settings.browseMaxDistance); see the design doc's insertion
        // point B.
        $recipientLatLng = [];
        foreach ($users as $uid => $recipientUser) {
            $recipientLatLng[$uid] = $this->resolveUserLatLng($recipientUser);
        }

        // Each address once per pass rather than per (message, recipient): email_preferred
        // queries users_emails on every read.
        $recipientEmail = [];
        foreach ($users as $uid => $recipientUser) {
            $recipientEmail[$uid] = $recipientUser->email_preferred;
        }

        $this->primeAuthorMaxMiles($messages->pluck('fromuser'));

        // Who has already had an immediate email about each of these ITEMS, from an earlier
        // group's pass in this run or a previous one. Keyed on the item rather than on the
        // message, so a second copy of one thing - a hand cross-post, an unmerged
        // TrashNothing copy, a repost - counts as something the member has already been told
        // about. One query for the whole batch rather than a lookup per (message, recipient).
        $alreadyMailed = [];
        $itemOf = [];
        $batchMsgids = $messages->pluck('mg_msgid')->map(fn ($v) => (int) $v)->all();
        if (!empty($batchMsgids)) {
            // Every copy of a batch item maps to that item, so a ledger row written against
            // any copy - including one that is not in this batch at all - is found.
            $siblings = $this->itemSiblingMsgids($batchMsgids);
            $ledgerItemOf = [];
            foreach ($batchMsgids as $batchMsgid) {
                $copies = $siblings[$batchMsgid] ?? [$batchMsgid];
                $itemOf[$batchMsgid] = min($copies);
                foreach ($copies as $copy) {
                    $ledgerItemOf[$copy] = $itemOf[$batchMsgid];
                }
            }
            foreach (
                DB::table('rippling_reach_notified')
                    ->whereIn('msgid', array_keys($ledgerItemOf))
                    ->whereIn('userid', $memberIds)
                    ->get(['msgid', 'userid']) as $row
            ) {
                $item = $ledgerItemOf[(int) $row->msgid] ?? (int) $row->msgid;
                $alreadyMailed[$item][(int) $row->userid] = true;
            }
        }

        $emailsSent = 0;
        $touched = [];
        $lastProcessed = null;
        $deferred = false;

        foreach ($messages as $message) {
            // Defer messages without a usable attachment so the email
            // doesn't render with a generic placeholder while AI image
            // generation is still in flight. After
            // ATTACHMENT_WAIT_DEADLINE_MINUTES we send anyway (the
            // placeholder is a known-good static URL — never a broken
            // link, just visually weaker). If we defer, STOP processing
            // this group's batch so later messages don't leapfrog the
            // deferred one and trigger a cursor jump that skips it.
            if (!$this->isImmediateMessageReady($message)) {
                $deferred = true;
                break;
            }

            $sponsorsCache = null;
            foreach ($users as $uid => $user) {
                if (!$recipientEmail[$uid]) {
                    continue;
                }
                // The member's provider is refusing our mail, so rendering
                // this would only add to a queue that cannot drain. Skipped
                // here rather than at send time because the MJML render below
                // is what actually costs us. Nothing to catch up later: the
                // group cursor advances regardless of individual recipients
                // (see $lastProcessed below), and a three-day-old OFFER is
                // taken or gone by the time a provider recovers anyway.
                if ($this->suppressions()->shouldSkip($recipientEmail[$uid], (int) $uid, 'digest_immediate')) {
                    continue;
                }
                // Already mailed about this item - from another of their groups, from an
                // earlier run, or from another copy of the same thing. A thing does not become
                // two things by being posted to two groups the member is in, nor by being
                // posted twice.
                $item = $itemOf[(int) $message->mg_msgid] ?? (int) $message->mg_msgid;
                if (isset($alreadyMailed[$item][(int) $uid])) {
                    continue;
                }
                // Distance-preference filter (settings.browseMaxDistance) — skip
                // spooling for this (message, recipient) pair when out of range, but
                // the message is still counted as processed below ($lastProcessed is
                // set outside this inner loop), so the group cursor advances
                // regardless of how many recipients were filtered. Own posts always
                // bypass (V1-parity own-post loop-back, test_immediate_includes_poster_own_post).
                $isOwnPost = (int) $message->fromuser === (int) $uid;
                if (!$this->passesDistancePreference(
                    $recipientLatLng[$uid] ?? null,
                    $message->lat,
                    $message->lng,
                    $user,
                    $isOwnPost,
                    $this->authorMaxMiles((int) $message->fromuser)
                )) {
                    continue;
                }
                if (!$dryRun) {
                    if ($sponsorsCache === null) {
                        // Immediate digest is about THIS group's post only, so
                        // scope sponsors to the group (V1 parity), not the
                        // recipient's whole membership union. The whole batch
                        // is one $groupid, so a single lookup serves every
                        // recipient in this loop.
                        $sponsorsCache = $this->getSponsorsForGroup((int) $groupid);
                    }
                    $deduped = collect([
                        ['message' => $message, 'postedToGroups' => [$groupid]],
                    ]);
                    // Spool through EmailSpoolerService so transient SMTP
                    // failures get retried by the processor rather than
                    // dropping a recipient. Permanent address-rejection
                    // failures (non-ASCII local-part, 550 etc) are classified
                    // + recorded as bounces inside spool() and return ''.
                    //
                    // spool() builds the message (incl. MJML render) up front
                    // and re-throws anything that ISN'T a permanent address
                    // failure (transient render/build error). That exception
                    // must not escape this foreach: if it did, $lastProcessed
                    // would not advance past this message, the group cursor
                    // would stall, and the NEXT cron tick would re-send the
                    // whole batch — exactly the bug that gave Penny Langley 27
                    // copies of the same post in 13 min. Catch it, skip the one
                    // recipient, and let the message still count as processed.
                    $spooled = false;
                    try {
                        app(\App\Services\EmailSpoolerService::class)->spool(
                            new UnifiedDigest($user, $deduped, self::MODE_IMMEDIATE, $sponsorsCache),
                            $recipientEmail[$uid],
                            emailType: 'digest_immediate',
                        );
                        $spooled = true;
                    } catch (\Throwable $e) {
                        Log::warning('Skipping immediate digest recipient after spool failure; continuing loop', [
                            'user_id' => $uid,
                            'email' => $recipientEmail[$uid],
                            'group' => $groupid,
                            'msgid' => (int) $message->mg_msgid,
                            'error' => $e->getMessage(),
                        ]);
                    }
                    // Record this send. Two readers depend on it:
                    //
                    //  - the reach mailer (mailNewlyReachedForPost), which excludes anyone already
                    //    here, so a rippled post is not mailed twice - once on arrival by this path
                    //    and again by the reach engine minutes later once its reach row appears;
                    //  - this path itself, on a later group's pass, so a post on several of the
                    //    member's groups reaches them once.
                    //
                    // Written for every send, not only while rippling is switched on: the second
                    // reader needs it either way, and a row for a post that never ripples is simply
                    // never read by the first.
                    if ($spooled) {
                        // Coordinate with the expander-driven reach mailer: record this send so
                        // mailNewlyReachedForPost never re-mails the same member once the post's
                        // reach row appears (the post is cursor-mailed on arrival, before the reach
                        // engine creates rippling_reach minutes later). Kept OUTSIDE the spool try so
                        // a ledger-write failure can't masquerade as a spool failure or abort the
                        // loop; harmless for non-rippling posts (the row is simply never read).
                        try {
                            DB::table('rippling_reach_notified')->insertOrIgnore([
                                'msgid' => (int) $message->mg_msgid,
                                'userid' => (int) $uid,
                                'notified_at' => now(),
                            ]);
                        } catch (\Throwable $e) {
                            Log::warning('Immediate digest: notified-ledger write failed (member may be re-mailed)', [
                                'user_id' => $uid,
                                'msgid' => (int) $message->mg_msgid,
                                'error' => $e->getMessage(),
                            ]);
                        }

                        $alreadyMailed[$item][(int) $uid] = true;
                    }
                }
                $emailsSent++;
                $touched[$uid] = true;
            }

            $lastProcessed = $message;
        }

        // Advance the cursor to the LAST SUCCESSFULLY PROCESSED message,
        // not the last message in the candidate batch. If we deferred,
        // the deferred message and everything after it stay in the
        // "after cursor" range so the next tick re-considers them.
        //
        // Skip the advance entirely when --user is restricting recipients:
        // only some members got mailed, so advancing would skip everyone
        // else for these messages on the next unrestricted run. --user
        // is a testing affordance and must not mutate prod cursor state.
        if ($lastProcessed && $userFilter === null) {
            $this->advanceGroupCursor(
                $groupid,
                $lastProcessed->mg_arrival,
                (int) $lastProcessed->mg_msgid,
                $dryRun
            );
        }

        if ($deferred) {
            Log::debug("UnifiedDigestService: deferred unattached messages in group {$groupid}");
        }

        return ['emails' => $emailsSent, 'users' => array_keys($touched)];
    }

    /**
     * Number of minutes to wait for an AI-generated attachment before
     * giving up and mailing with the offer/wanted placeholder. Long
     * enough to cover normal generation latency, short enough that a
     * permanently-stuck AI job doesn't hold immediate notifications
     * back forever.
     */
    public const ATTACHMENT_WAIT_DEADLINE_MINUTES = 5;

    /**
     * Whether this message is ready to be mailed as part of an immediate
     * digest. A message is ready if either:
     *   - it has a usable attachment (user-uploaded or AI-generated and
     *     fully written to messages_attachments), OR
     *   - it arrived more than ATTACHMENT_WAIT_DEADLINE_MINUTES ago, in
     *     which case we mail it with the type-specific placeholder
     *     rather than holding the notification indefinitely.
     *
     * The placeholder fallback is a static URL hosted on the site
     * (offer_placeholder / wanted_placeholder); known-good, never broken.
     */
    protected function isImmediateMessageReady(Message $message): bool
    {
        if ($message->attachments && $message->attachments->isNotEmpty()) {
            $usable = $message->attachments->first(function ($a) {
                return !empty($a->externaluid)
                    || !empty($a->externalurl)
                    || (int) ($a->archived ?? 0) === 1;
            });
            if ($usable) {
                return true;
            }
        }

        $arrival = $message->mg_arrival
            ?? ($message->arrival instanceof \Carbon\Carbon ? $message->arrival : \Carbon\Carbon::parse($message->arrival ?? $message->date));
        $arrival = $arrival instanceof \Carbon\Carbon ? $arrival : \Carbon\Carbon::parse($arrival);

        return $arrival->lessThanOrEqualTo(now()->subMinutes(self::ATTACHMENT_WAIT_DEADLINE_MINUTES));
    }

    /**
     * Fetch messages in a group since the (arrival, msgid) cursor.
     *
     * Tuple comparison (NOT V1's plain arrival > msgdate) so that two
     * messages with identical microsecond-precision arrival timestamps
     * can't both fall past the cursor and one of them be missed.
     */

    /**
     * Decoupled, sharded reach-mail pass. Mails members who are newly inside a rippling post's
     * reach polygon — the work that used to run inline in ExpandService's serial Phase-2 loop,
     * where (per the 2026-06-24 live profile) it was ~75% of the run's wall-clock. Pulling it out
     * lets the reach writes stay serial (Galera single-writer) while the mail fans out in parallel.
     *
     * Processes rippling_reach rows whose reach changed recently (updated_at within the configured
     * window — reach only changes on init/advance, never on this pass, which writes only
     * rippling_reach_notified), partitioned across parallel workers by MOD(msgid, shards) exactly
     * as the immediate-digest cron partitions by MOD(groupid, shards). Disjoint partitions → shards
     * run concurrently with no locking. Idempotent regardless of window overlap: the
     * rippling_reach_notified ledger means an already-notified member is never re-mailed.
     *
     * @param int|null $limit Cap on posts processed per run (null = no cap).
     * @param int $shard Shard index (0..shards-1).
     * @param int $shards Total shard count; posts partitioned by MOD(msgid, shards).
     * @return array{posts_processed:int,emails_sent:int,errors:int,stopped?:bool}
     */
    public function sendReachDigests(?int $limit = null, bool $dryRun = false, int $shard = 0, int $shards = 1, ?callable $shouldStop = null): array
    {
        $stats = ['posts_processed' => 0, 'members_processed' => 0, 'emails_sent' => 0, 'errors' => 0, 'retryable' => 0];

        if (!self::isEmailTypeEnabled(self::EMAIL_TYPE)) {
            return $stats;
        }

        // Lockdown holds `email` (plan 2026-09-27-lockdown-switch.md, section 11.7): checked
        // before the shard mark is read, not down in the per-post loop. The mark is this pass's
        // watermark, committed once at the end whenever the pass is "clean" (no errors, not
        // stopped) - the same batch shape as StoriesNewsletterService's newsletter row, not a
        // per-recipient one. Checking only per-post would still let the mark advance past posts
        // this pass examined but deferred, and unlike a digest cursor there is no later re-scan:
        // once a post's updated_at falls behind the mark it drops out of the query for good
        // unless its reach changes again. So a held pass returns before the mark is even read,
        // leaving it exactly where it was, and before drainMemberQueue's pending-row deletes too
        // (that queue is drained only from here). Counted once per pass, not per post - the
        // per-recipient defer for this same 'digest_immediate' mail lives in
        // spoolPostToRecipients, which also covers mailPostToUsers' match-mail path and
        // AutoApproveService's direct call, neither of which goes through this pass at all.
        $lockdown = app(\App\Services\Lockdown\LockdownService::class);
        $lockdown->ack('mail-loops');
        if ($lockdown->held('email')) {
            $lockdown->count('deferred:digest_immediate');
            return $stats;
        }

        // Only posts whose reach changed since the last pass need a mail check: an unchanged
        // polygon has no newly-inside members the ledger has not already covered. Each shard
        // resumes from a stored mark rather than re-reading a 60-minute window every minute.
        // That window was 47-68% of db2, ~95% of it re-doing unchanged work, and it doubled as
        // the only grace period for members who became eligible after a post's reach settled.
        // That job now belongs to the member queue (drainMemberQueue), so the mark can be exact.
        //
        // The mark is the time this pass STARTED, taken before the query. Timestamps are
        // second-granular, so storing the newest updated_at seen would skip a row written in
        // the same second after the read; pass-start guarantees it is >= mark next tick. The
        // small overlap is harmless because the ledger dedupes. A cold start (no mark) reads
        // the last hour, which is what the window read, so it costs what today costs.
        $passStart = now();
        $mark = $this->reachMailMark($shard) ?? now()->subMinutes(60);

        $query = DB::table('rippling_reach')
            ->whereIn('status', ['expanding', 'done'])
            ->where('updated_at', '>=', $mark->toDateTimeString());

        // Disjoint MOD(msgid, shards) partition — same model as sendImmediateDigests' MOD(groupid,
        // shards); each post is owned by exactly one shard, so shards run concurrently safely.
        if ($shards > 1) {
            $query->where(new Comparison(new Arithmetic('msgid', '%', $shards), '=', $shard));
        }

        $query->orderBy('updated_at'); // oldest-changed first so a backlog drains fairly
        if ($limit !== null) {
            $query->limit($limit);
        }

        foreach ($query->pluck('msgid') as $msgid) {
            if ($shouldStop && $shouldStop()) {
                $stats['stopped'] = true;
                break;
            }
            try {
                $stats['emails_sent'] += $this->mailNewlyReachedForPost((int) $msgid, $dryRun, null, true);
                $stats['posts_processed']++;
            } catch (\Throwable $e) {
                $stats['errors']++;
                if ($e instanceof RoutingRetryableException) {
                    $stats['retryable']++;
                }
                Log::warning('reach-mail: failed for post', ['msgid' => $msgid, 'error' => $e->getMessage()]);
            }
        }

        // The other direction: members whose eligibility changed since the last pass.
        $this->drainMemberQueue($stats, $dryRun, $shard, $shards, $shouldStop);

        // Advance after a complete, real pass. A dry run must leave the mark where it is or the next
        // real pass skips what it previewed, and a pass stopped early must too. The only failure
        // that holds the mark is routing being unreachable or returning a retryable error: asking
        // again may work, and re-examining is free of side effects (the ledger dedupes). A post that
        // failed for any other reason is logged and not retried, because it would fail the same way
        // and each held pass re-reads the whole window.
        if (! $dryRun && empty($stats['stopped'])) {
            if ($stats['retryable'] === 0) {
                $this->setReachMailMark($shard, $passStart);
                $this->clearReachMailHold($shard);
            } else {
                // The hold is timed from the first pass that routing failed, not from the age of the
                // mark, so a blip after a quiet spell is still given the full window.
                $heldSince = $this->reachMailHoldSince($shard) ?? $passStart;
                if ($heldSince->lt(now()->subMinutes(self::REACH_MARK_MAX_HOLD_MINUTES))) {
                    // Routing has been failing for longer than the hold allows. Let the mark move on
                    // so the re-read does not keep growing; this is the one error line for the outage.
                    Log::error('reach-mail: routing still failing after the hold window, giving up on the posts it failed for', [
                        'shard' => $shard,
                        'retryable_failures' => $stats['retryable'],
                        'held_minutes' => self::REACH_MARK_MAX_HOLD_MINUTES,
                    ]);
                    $this->setReachMailMark($shard, $passStart);
                    $this->clearReachMailHold($shard);
                } else {
                    $this->setReachMailHoldSince($shard, $heldSince);
                }
            }
        }

        return $stats;
    }

    /**
     * Drain the member side of reach mail: members queued in rippling_reach_member_pending
     * because they joined a group, moved, returned after a long absence or switched to
     * immediate mail (see ReachMemberQueueService and iznik-server-go's reachqueue). For
     * each, find the live posts whose reach changed in the last hour and might cover them, and
     * ask mailNewlyReachedForPost about that one member - the same containment test and the
     * same ledger the post side uses, so there is one definition of "in reach" and nobody is
     * mailed twice.
     *
     * Candidates are posts on a group the member belongs to with immediate mail, whose stored
     * outer bound contains the member's point (the spatial index does that), plus any post
     * whose overflow ring admits the point per the ring index. Both are limited to reaches
     * that changed no earlier than freegle.ripple.reach_member_window_minutes before the
     * member was queued: every open post that covers a member of a dozen busy communities is
     * over a thousand posts, and each is its own mail. The look-back is measured from the
     * queue row, so a drain that runs late covers the same posts, and never reaches further
     * back than twice the setting. mailNewlyReachedForPost then
     * applies the exact label test, so a candidate the bound admits but the label does not
     * is simply not mailed.
     *
     * Partitioned by MOD(userid, shards) like posts are by msgid, so concurrent shards drain
     * disjoint members. The row is removed once the member has been evaluated, mailed or
     * not: a member no live reach covers has nothing to wait for. A dry run leaves the queue
     * as it found it.
     */
    private function drainMemberQueue(array &$stats, bool $dryRun, int $shard, int $shards, ?callable $shouldStop): void
    {
        $srid = (int) config('freegle.srid', 3857);
        $windowMinutes = (int) config('freegle.ripple.reach_member_window_minutes', 60);

        // Oldest-queued first. A row that fails for its own reasons is moved to the back (its
        // `added` is set to now), so it cannot sit at the head and starve the rows behind it.
        $pending = DB::table('rippling_reach_member_pending')->orderBy('added')->orderBy('id');
        if ($shards > 1) {
            $pending->whereRaw('MOD(userid, ?) = ?', [$shards, $shard]);
        }

        foreach ($pending->limit(500)->get(['id', 'userid', 'reason', 'added']) as $row) {
            if ($shouldStop && $shouldStop()) {
                $stats['stopped'] = true;
                break;
            }

            try {
                // When the member became eligible, for every later pass: reach mail does not
                // tell them about a post that arrived before then (mailNewlyReachedForPost).
                // The latest time wins. A join is not recorded here: it is about one
                // community, and the membership's own `added` already says when. A dry run
                // writes nothing; the recipient query reads the queue row as well, so its
                // preview is limited the same way.
                if (! $dryRun && $row->reason !== \App\Services\Ripple\ReachMemberQueueService::REASON_JOINED && $this->reachMemberSinceReady()) {
                    DB::statement(
                        'INSERT INTO rippling_reach_member_since (userid, since) VALUES (?, ?) '.
                        Sql::onDuplicateKeyUpdate(['userid'], [], [
                            'since = '.Sql::render(new Greatest('rippling_reach_member_since.since', new InsertedValue('since'))),
                        ]),
                        [$row->userid, $row->added]
                    );
                }

                // From the queue row, but never further back than twice the look-back: a row
                // that waited days would otherwise bring days of posts at once.
                $changedSince = \Illuminate\Support\Carbon::parse($row->added)->subMinutes($windowMinutes)
                    ->max(now()->subMinutes(2 * $windowMinutes))
                    ->toDateTimeString();
                $user = User::find($row->userid);
                $point = $user ? $this->resolveUserLatLng($user) : null;

                if ($point !== null) {
                    [$lat, $lng] = $point;

                    $candidates = DB::table('rippling_reach as mr')
                        ->whereIn('mr.status', ['expanding', 'done'])
                        ->where('mr.updated_at', '>=', $changedSince)
                        ->where(new Comparison(new StGeometryType('mr.outer_bound'), '<>', Value::of('POINT')))
                        ->where(new StContains('mr.outer_bound', new StSrid(new Point((float) $lng, (float) $lat), $srid)))
                        ->whereExists(function ($q) use ($row) {
                            $q->select(DB::raw(1))
                                ->from('messages_groups as mg')
                                ->join('memberships as m', 'm.groupid', '=', 'mg.groupid')
                                ->whereColumn('mg.msgid', 'mr.msgid')
                                ->where('mg.collection', 'Approved')
                                ->where('mg.deleted', 0)
                                ->where('m.userid', $row->userid)
                                ->where('m.emailfrequency', Membership::EMAIL_FREQUENCY_IMMEDIATE)
                                ->where('m.collection', 'Approved');
                        })
                        ->pluck('mr.msgid')
                        ->map(fn ($id) => (int) $id)
                        ->all();

                    $settings = is_string($user->settings) ? (json_decode($user->settings, true) ?: []) : (array) $user->settings;
                    $band = $settings['browseDensityBand'] ?? null;
                    $ringAdmitted = RingIndex::admittedFor($lat, $lng, RingIndex::lanesFor(is_string($band) ? $band : null));
                    if ($ringAdmitted !== []) {
                        $ringAdmitted = DB::table('rippling_reach')
                            ->whereIn('msgid', $ringAdmitted)
                            ->whereIn('status', ['expanding', 'done'])
                            ->where('updated_at', '>=', $changedSince)
                            ->pluck('msgid')
                            ->map(fn ($id) => (int) $id)
                            ->all();
                    }

                    foreach (array_unique(array_merge($candidates, $ringAdmitted)) as $msgid) {
                        $stats['emails_sent'] += $this->mailNewlyReachedForPost((int) $msgid, $dryRun, (int) $row->userid, true);
                    }
                }

                $stats['members_processed']++;
                if (! $dryRun) {
                    DB::table('rippling_reach_member_pending')->where('id', $row->id)->delete();
                }
            } catch (\Throwable $e) {
                $stats['errors']++;
                Log::warning('reach-mail: failed for queued member', ['userid' => $row->userid, 'error' => $e->getMessage()]);

                if ($e instanceof RoutingRetryableException) {
                    // Routing is down for everyone: the rest would each wait out the timeout too.
                    // The row stays at the head, which is right, as every row is waiting on the same thing.
                    $stats['retryable']++;
                    break;
                }

                if (! $dryRun) {
                    // `added` is also what the look-back is measured from, so a row sent to the
                    // back is measured from now.
                    DB::table('rippling_reach_member_pending')->where('id', $row->id)->update(['added' => now()]);
                }
            }
        }
    }

    /**
     * Where shard N of the reach pass keeps its mark. Shards partition posts by MOD(msgid, N)
     * and run concurrently, so each has its own.
     */
    /** The longest a routing outage may hold a shard's reach-mail mark back, in minutes, timed from the first failing pass. */
    public const REACH_MARK_MAX_HOLD_MINUTES = 15;

    public static function reachMailMarkKey(int $shard): string
    {
        return "reach_mail_mark_shard{$shard}";
    }

    public static function reachMailHoldKey(int $shard): string
    {
        return "reach_mail_hold_since_shard{$shard}";
    }

    private function reachMailHoldSince(int $shard): ?\Illuminate\Support\Carbon
    {
        $raw = DB::table('config')->where('key', self::reachMailHoldKey($shard))->value('value');

        return $raw ? \Illuminate\Support\Carbon::parse($raw) : null;
    }

    private function setReachMailHoldSince(int $shard, \Illuminate\Support\Carbon $at): void
    {
        DB::table('config')->upsert(
            ['key' => self::reachMailHoldKey($shard), 'value' => $at->toDateTimeString()],
            ['key'],
            ['value']
        );
    }

    private function clearReachMailHold(int $shard): void
    {
        DB::table('config')->where('key', self::reachMailHoldKey($shard))->delete();
    }

    private function reachMailMark(int $shard): ?\Illuminate\Support\Carbon
    {
        $raw = DB::table('config')->where('key', self::reachMailMarkKey($shard))->value('value');

        return $raw ? \Illuminate\Support\Carbon::parse($raw) : null;
    }

    private function setReachMailMark(int $shard, \Illuminate\Support\Carbon $at): void
    {
        DB::table('config')->upsert(
            ['key' => self::reachMailMarkKey($shard), 'value' => $at->toDateTimeString()],
            ['key'],
            ['value']
        );
    }

    /**
     * Newly-reached rippling immediate mail (#0 step 4). Called by the decoupled, sharded reach-mail
     * pass (sendReachDigests) and by AutoApproveService (the post-'done' approval gap) — no longer
     * inline in ExpandService's serial loop. Mails the post to every immediate-eligible member of a
     * group it is APPROVED on whose location the reach NOW covers and who has not already been
     * notified (rippling_reach_notified), recording each so a later tick — or another rippled-in
     * group — never re-mails them. Because it re-runs every tick (no cursor), members the reach
     * reaches later are picked up; the cursor digest excludes reach-row posts so neither path
     * double-mails. Member point = settings.mylocation (both coords) else lastlocation. Returns
     * the number spooled. Best-effort: any failure is logged, never aborts the expander.
     *
     * Members-only by design: the memberships JOIN restricts immediate reach-mail to users who
     * have already joined a group this post is on. Cold-emailing non-members about a group they
     * haven't joined is not appropriate; non-members within reach discover the post via browse and
     * the daily digest. Do not "fix" the JOIN to include non-members.
     */
    /**
     * The ring's BOUNDING BOX as a widening of who this post's mail enumerates.
     *
     * Not the ring itself. The ring is 37,000 vertices of WKT inside a JSON
     * column: testing it here means parsing it per candidate row, and - worse -
     * it means this path deciding for itself who a ring admits while every other
     * surface asks the spatial index. That is how the mail came to invite members
     * the site refused. The box is four numeric comparisons and no geometry, and
     * it is only ever a prefilter: keepRingAdmitted() asks the index which of
     * these candidates the ring really admits.
     *
     * Returns ['', []] when no lane is on, so a post with no applicable lane runs
     * precisely the query it always ran.
     *
     * @return array{0: string, 1: array<int, mixed>}
     */
    private function overflowBboxBranch(int $msgid, string $lngExpr, string $latExpr): array
    {
        $none = ['', []];

        $ruralOn = (bool) config('freegle.ripple.rural_access.enabled', false);
        $fairnessOn = (bool) config('freegle.ripple.fairness.enabled', false);
        $clusterOn = (bool) config('freegle.ripple.cluster.enabled', false);
        if (! $ruralOn && ! $fairnessOn && ! $clusterOn) {
            return $none;
        }

        try {
            // The ring document: overflow_cells, which mirrors the retired
            // overflow_bounds lane keys by design and carries the bbox scalar
            // too (rows written before the drop lack it, and fall to the
            // widen-to-everyone branch, which is safe).
            $raw = DB::table('rippling_reach')->where('msgid', $msgid)->value('overflow_cells');
            $bounds = is_string($raw) ? json_decode($raw, true) : null;
            if (! is_array($bounds)) {
                return $none;
            }

            // Does this post carry a ring on any lane that is switched on? If not,
            // there is nothing to widen for and the query stays exactly as it was.
            $applicable = ($ruralOn && ! empty($bounds['rural']))
                || ($fairnessOn && ! empty($bounds['fairness']))
                || ($clusterOn && ! empty($bounds['cluster']));
            if (! $applicable) {
                return $none;
            }

            $box = $bounds['bbox'] ?? null;
            if (! is_array($box) || count($box) < 4) {
                // A ring with no stored box. Widen to every candidate rather than to
                // none: narrowing is an optimisation, and skipping the lane instead
                // would take this post's ring dark HERE while the site went on
                // honouring it - a member invited by neither, or worse, shown a post
                // the mail never mentioned. The index still decides who is in, and
                // the candidate set is this post's own group members at this
                // frequency, not the membership at large.
                return [' OR 1 = 1', []];
            }

            [$minLng, $minLat, $maxLng, $maxLat] = array_map('floatval', array_slice($box, 0, 4));

            // Compared against the member's coordinate EXPRESSIONS (mylocation else
            // lastlocation), not against a constructed point. Building a geometry to
            // pull ST_X/ST_Y back out of it would cost a geometry per candidate row -
            // and, because the point expression carries its own SRID placeholder,
            // naming it twice silently changes how many binds this fragment needs.
            // Four values, four placeholders, no geometry.
            $sql = " OR ($lngExpr BETWEEN ? AND ? AND $latExpr BETWEEN ? AND ?)";

            return [$sql, [$minLng, $maxLng, $minLat, $maxLat]];
        } catch (\Throwable $e) {
            Log::warning('ripple: overflow bbox branch failed', ['msgid' => $msgid, 'error' => $e->getMessage()]);

            return $none;
        }
    }

    /**
     * Keep the members the post's ring actually admits, plus everyone the
     * committed reach already covered.
     *
     * The rows arrive from a query widened by the ring's bounding box, so the
     * ones outside the polygon are candidates and nothing more. The spatial
     * index decides - the same index, and the same answer, that browse, search,
     * the badge, the message page and the reply gate get. A member this drops is
     * a member no surface would have admitted; a member it keeps can find the
     * post and reply to it.
     */
    private function keepRingAdmitted(array $rows, int $msgid): array
    {
        $candidates = [];
        $kept = [];

        foreach ($rows as $i => $row) {
            if ((int) ($row->in_primary ?? 0) === 1) {
                $kept[] = $row;                       // already in the committed reach
                continue;
            }
            if ($row->resolved_lat === null || $row->resolved_lng === null) {
                continue;                             // no location: no ring can admit them
            }
            $lanes = RingIndex::lanesFor(is_string($row->density_band ?? null) ? $row->density_band : null);
            if ($lanes === []) {
                continue;
            }
            $candidates[$i] = [
                'lat' => (float) $row->resolved_lat,
                'lng' => (float) $row->resolved_lng,
                'lanes' => $lanes,
            ];
        }

        // The deprivation lane is per MEMBER, not per post: apiv2 tests the ring
        // belonging to the viewer's OWN fifth (rippling.ViewerFairnessPath), so the
        // mail must ask the same or the two admit different people. The fifth is not
        // recorded anywhere - it is asked of the spatial server, in one call for all
        // the candidates, as it always was.
        foreach ($this->fairnessLanes($msgid, $candidates) as $i => $lane) {
            $candidates[$i]['lanes'][] = $lane;
        }
        $candidates = array_filter($candidates, fn ($c) => $c['lanes'] !== []);

        foreach (RingIndex::admits($msgid, $candidates) as $i) {
            $kept[] = $rows[$i];
        }

        return $kept;
    }

    /**
     * The fairness ring path for each candidate, keyed as $candidates is.
     *
     * Absent for anyone whose fifth is unknown or outside the lane's range, and for
     * everyone if the lookup fails - the same fail-closed posture the old
     * quintile filter had, for the same reason: 0 means "no data", never "deprived".
     *
     * @param  array<int|string, array{lat: float, lng: float, lanes: array<int, string>}>  $candidates
     * @return array<int|string, string>
     */
    private function fairnessLanes(int $msgid, array $candidates): array
    {
        if ($candidates === [] || ! (bool) config('freegle.ripple.fairness.enabled', false)) {
            return [];
        }

        $keys = array_keys($candidates);
        $points = array_map(fn ($c) => [$c['lat'], $c['lng']], array_values($candidates));
        $maxQuintile = max(1, min(4, (int) config('freegle.ripple.fairness.max_quintile', 1)));

        try {
            $base = rtrim((string) config('freegle.routing_server_url'), '/');
            $response = Http::timeout(10)->post($base.'/v1/quintiles', ['points' => $points]);
            $quintiles = $response->successful() ? ($response->json('quintiles') ?? null) : null;

            // A short or missing array cannot be matched back to people by position, and
            // a mismatched one would attribute one member's deprivation to another.
            if (! is_array($quintiles) || count($quintiles) !== count($points)) {
                throw new \RuntimeException('quintile lookup returned '
                    .(is_array($quintiles) ? count($quintiles) : 'nothing')
                    .' answers for '.count($points).' points');
            }
        } catch (\Throwable $e) {
            Log::warning('ripple: fairness quintile lookup failed, no ring admits on that lane', [
                'msgid' => $msgid, 'candidates' => count($points), 'error' => $e->getMessage(),
            ]);

            return [];
        }

        $lanes = [];
        foreach ($keys as $i => $key) {
            $q = (int) ($quintiles[$i] ?? 0);
            if ($q >= 1 && $q <= $maxQuintile) {
                // Quoted: a JSON path member that is a number is not a bare
                // identifier, so $.fairness.1 addresses nothing.
                $lanes[$key] = '$.fairness."'.$q.'"';
            }
        }

        return $lanes;
    }

    /**
     * Whether rippling_reach_member_since is there to read and write. Production tables are
     * created by hand before a deploy; without this, a deploy that got ahead of the table
     * would fail every reach mail query and move the pass's mark past the posts it could not
     * mail. Only a yes is remembered, so a long-running pass picks the table up without a
     * restart. Remove this once the table is on production.
     */
    private function reachMemberSinceReady(): bool
    {
        // keep-raw: the check Schema::hasTable makes, answered by the write node. The read
        // node can be behind a table that was only just created.
        return self::$reachMemberSinceReady
            || (self::$reachMemberSinceReady = DB::connection()->selectFromWriteConnection(
                'select 1 from information_schema.tables where table_schema = '.Sql::currentSchema()." and table_name = 'rippling_reach_member_since' limit 1"
            ) !== []);
    }

    private static bool $reachMemberSinceReady = false;

    private function srid(): int
    {
        return (int) config('freegle.srid', 3857);
    }

    /**
     * @param bool $propagateFailure When true a failure is rethrown after logging, so the reach pass and
     *     the member queue can hold their mark and their row and try again. The default swallows it, for
     *     callers (AutoApproveService) where the mail is best effort.
     */
    public function mailNewlyReachedForPost(int $msgid, bool $dryRun = false, ?int $onlyUserid = null, bool $propagateFailure = false): int
    {
        if (!self::isEmailTypeEnabled(self::EMAIL_TYPE)) {
            return 0;
        }

        try {
            $msg = Message::with($this->digestPostEagerLoads())->find($msgid);
            if ($msg === null) {
                return 0;
            }

            $srid = (int) config('freegle.srid', 3857);
            // The resolved-point CASE expression is repeated for ST_Contains' argument AND
            // projected as plain columns — same "mylocation else lastlocation" order
            // as resolveUserLatLng, so the distance-preference filter below measures from
            // exactly the point that decided reach-polygon membership, not a second,
            // possibly-divergent resolution.
            // One definition of the member's point, used by the projection, by the reach
            // containment and by any overflow ring - so a member cannot be admitted on one
            // resolution and then measured from another.
            $myLat = Sql::jsonExtract('u.settings', '$.mylocation.lat');
            $myLng = Sql::jsonExtract('u.settings', '$.mylocation.lng');
            $myNumber = fn (string $json) => Sql::render(new CastAs(DB::raw($json), 'DECIMAL', 10, 6));
            $latExpr = "CASE WHEN $myLat IS NOT NULL
                                 AND $myLng IS NOT NULL AND u.tnuserid IS NULL
                            THEN {$myNumber($myLat)}
                            ELSE l.lat END";
            $lngExpr = "CASE WHEN $myLat IS NOT NULL
                                 AND $myLng IS NOT NULL AND u.tnuserid IS NULL
                            THEN {$myNumber($myLng)}
                            ELSE l.lng END";
            $point = Spatial::point($lngExpr, $latExpr, '?');
            $notPoint = fn (string $column) => Spatial::geometryType($column)." <> 'POINT'";

            // The ring WIDENS who this query enumerates, but it does not decide who
            // the ring admits. That decision belongs to the spatial index, and to
            // nothing else - see RingIndex. Here the widening is the ring bbox
            // only: four numeric comparisons against the stored box, no geometry
            // parsed, no ST_Contains against a 37k-vertex ring. Members it lets
            // through are candidates; the index says which of them are in.
            // The lane name is no longer needed here: which lane admits whom is
            // settled by the lanes each candidate is asked about, in keepRingAdmitted.
            [$overflowSql, $overflowParams] = $this->overflowBboxBranch($msgid, $lngExpr, $latExpr);

            // Which arm brought each member in, and which lanes they are in. Both
            // are needed now for every ring lane, not just fairness: a candidate
            // outside the polygon is only a recipient if the ring index says so,
            // and the index needs their band to know which rural ring may admit
            // them. NOTE: these sit before the WHERE in the SQL text, so their
            // parameters come FIRST in the array below.
            // The containment test per candidate member. The SQL narrows by
            // the stored OUTER BOUND (a superset), and exactness lives in
            // PHP: the post's stored LABEL is evaluated at every surviving
            // candidate's point in one routing call - the reach record, with
            // no grid fallback. No label means nobody is newly-reached. Routing
            // unreachable fails the check for a caller that retries (the reach
            // pass, the member queue), so it holds its mark or row and re-asks;
            // for the best-effort callers it means nobody this round.
            // For a union-active post the origin group's whole area is
            // admitted, so that flag rides along per candidate.
            $reachSvc = app(\App\Services\Ripple\ReachService::class);
            $reachRow = DB::table('rippling_reach')->where('msgid', $msgid)->first();
            // Staged-next label when its stamp is the live partition, else
            // the live one - the routing server can only decode its own.
            $probeLabels = \App\Services\Ripple\ReachService::pickLabels($reachRow);
            $currentSecs = $reachRow !== null
                ? $reachSvc->currentBudgetSecs((int) ($reachRow->tick ?? 0), (float) ($reachRow->max_drive_min ?? 0), $reachRow->schedule ?? null)
                : 0.0;
            $unionSecs = $reachRow->origin_union_secs ?? null;
            $unionActive = $unionSecs !== null && (float) $unionSecs >= 0 && $currentSecs >= (float) $unionSecs;
            $containSql = "(".$notPoint('mr.outer_bound')." AND ST_Contains(mr.outer_bound, $point))";
            $mrJoin = '';
            $originAreaFlag = '';
            if ($unionActive) {
                $groupsTable = Sql::table('groups');
                $originAreaFlag = ", CASE WHEN ST_Contains((SELECT g2.polyindex FROM messages_groups mg2
                        JOIN $groupsTable g2 ON g2.id = mg2.groupid
                        WHERE mg2.msgid = mr.msgid AND mg2.deleted = 0
                          AND g2.polyindex IS NOT NULL AND ".$notPoint('g2.polyindex')."
                        ORDER BY mg2.arrival ASC LIMIT 1), $point) THEN 1 ELSE 0 END AS in_origin_area";
            }

            // in_primary: from the outer bound, refined by the PHP probe
            // below. density_band rides along for the ring index whenever
            // either consumer needs post-filtering.
            $primaryFlag = ", $containSql AS in_primary"
                . ', '.Sql::jsonText('u.settings', '$.browseDensityBand').' AS density_band'
                . $originAreaFlag;
            $primaryParams = $unionActive ? [$srid, $srid] : [$srid];

            // Every msgid that is the same item as this one. A member who already had an
            // immediate mail about any copy has had this post, so the ledger is read across the
            // whole set - otherwise a hand cross-post or an unmerged TrashNothing copy mails
            // them again as its own reach grows over them.
            $itemCopies = $this->itemSiblingMsgids([$msgid])[$msgid] ?? [$msgid];
            $itemCopiesSql = implode(',', array_fill(0, count($itemCopies), '?'));

            // The member-queue drain asks about ONE member. Same query, same containment,
            // same ledger - keyed to that member rather than enumerating everyone on the
            // post, which at ~0.7s a post would cost about what the pass's mark saves.
            $onlySql = $onlyUserid !== null ? ' AND u.id = ?' : '';
            $onlyParams = $onlyUserid !== null ? [$onlyUserid] : [];

            // A member who became eligible after the post arrived on their community is not
            // told about it: joining, moving, returning or switching to immediate mail is not
            // a reason to hear about every open post, at once or as each one's reach next
            // changes. A join is per community and is read from the membership's own `added`.
            // The other three are about the member: rippling_reach_member_since holds the
            // time once the queue has been drained, rippling_reach_member_pending until then.
            // A post that arrived inside the look-back before that time is still theirs, and
            // so is one that arrives on another of their communities later, since arrival is
            // per community.
            $eligibleWindow = (int) config('freegle.ripple.reach_member_window_minutes', 60);
            $arrivalPlus = Sql::render(new DateAdd(DB::raw('mg.arrival'), DB::raw('?'), 'MINUTE'));
            $simpleMail = Sql::jsonText('u.settings', '$.simplemail');
            $sinceSql = '';
            $sinceParams = [];
            if ($this->reachMemberSinceReady()) {
                $sinceSql = '
                   AND NOT EXISTS (
                         SELECT 1 FROM rippling_reach_member_since s
                         WHERE s.userid = u.id AND s.since > '.$arrivalPlus.'
                       )';
                $sinceParams = [$eligibleWindow];
            }

            // status <> 'held': a frozen reach belongs to a post whose origin copy has been
            // pulled back for moderation. Browse, the badge and search hide it, so mailing it
            // would be the one surface still pushing a post that is under review. Nobody is lost by
            // waiting: when a moderator approves the home copy the same row goes back to
            // 'expanding', and the pass that follows mails whoever the reach then covers and
            // rippling_reach_notified has not recorded.
            //
            // Taken, Received, Withdrawn and Expired all mean the post is closed, and a member
            // newly inside the reach of a closed post has nothing to reply to.
            //
            // A TrashNothing member (tnuserid set) is a partner's member and gets no reach mail,
            // as they get no daily digest.
            // keep-raw: spatial predicates (ST_Contains) and the JSON point resolution have no query-builder equivalent.
            $recipientRows = collect(DB::select(
                "SELECT DISTINCT u.id AS id,
                       $latExpr AS resolved_lat,
                       $lngExpr AS resolved_lng$primaryFlag
                 FROM messages_groups mg
                 JOIN rippling_reach mr ON mr.msgid = mg.msgid$mrJoin
                 JOIN memberships m ON m.groupid = mg.groupid
                      AND m.emailfrequency = ? AND m.collection = 'Approved'
                 JOIN users u ON u.id = m.userid
                 LEFT JOIN locations l ON l.id = u.lastlocation
                 WHERE mg.msgid = ? AND mg.collection = 'Approved' AND mg.deleted = 0
                   AND mr.status <> 'held'
                   AND NOT EXISTS (
                         SELECT 1 FROM messages_outcomes mo
                         WHERE mo.msgid = mg.msgid AND mo.outcome IN ('Taken', 'Received', 'Withdrawn', 'Expired')
                       )
                   AND u.tnuserid IS NULL
                   AND u.deleted IS NULL AND (u.lastaccess IS NULL OR u.lastaccess > ?)
                   AND u.bouncing = 0
                   AND COALESCE($simpleMail, '') <> 'None'$onlySql
                   AND m.added <= $arrivalPlus
                   AND NOT EXISTS (
                         SELECT 1 FROM rippling_reach_member_pending p
                         WHERE p.userid = u.id AND p.reason <> 'joined'
                           AND p.added > $arrivalPlus
                       )$sinceSql
                   AND ($containSql$overflowSql)
                   AND NOT EXISTS (
                         SELECT 1 FROM rippling_reach_notified n
                         WHERE n.msgid IN ($itemCopiesSql) AND n.userid = u.id
                       )",
                array_merge(
                    $primaryParams,
                    [Membership::EMAIL_FREQUENCY_IMMEDIATE, $msgid, now()->subSeconds(365 * 12 * 3600)],
                    $onlyParams,
                    [$eligibleWindow, $eligibleWindow],
                    $sinceParams,
                    [$srid],
                    $overflowParams,
                    $itemCopies
                )
            ));

            // Refine the outer-bound superset to the exact reach. Labels
            // first: ONE routing call evaluates the stored label at every
            // candidate point at the current budget, and a union-active
            // post also admits candidates inside its origin group's area.
            // The cell grid remains the fallback for unlabelled posts or
            // when routing cannot answer; a candidate nothing can decide is
            // only a recipient if a ring admits them, exactly like a
            // candidate outside the reach.
            $labelIn = [];
            if ($probeLabels !== null && $probeLabels !== '' && $currentSecs > 0) {
                $points = [];
                foreach ($recipientRows as $i => $row) {
                    if ($row->resolved_lat !== null && $row->resolved_lng !== null) {
                        $points[$i] = [(float) $row->resolved_lat, (float) $row->resolved_lng];
                    }
                }
                $evals = $points !== [] ? $reachSvc->reachArrivalBatch((string) $probeLabels, $currentSecs, $points) : [];
                // Routing could not answer (it returns null rather than throwing). Reading that as
                // "nobody is reached" would let the pass move its mark past this post for good, so
                // a caller that retries is told, and tries again.
                // Only an outage that may clear is worth the pass holding its mark for; a request the
                // service rejected will fail the same way next time.
                if ($evals === null && $propagateFailure) {
                    $message = 'reach-arrival could not evaluate the label for post ' . $msgid;
                    throw $reachSvc->lastArrivalFailureRetryable()
                        ? new RoutingRetryableException($message)
                        : new \RuntimeException($message);
                }
                foreach ($points as $i => $p) {
                    $labelIn[$i] = (bool) (($evals[$i]['in'] ?? false));
                }
            }
            foreach ($recipientRows as $i => $row) {
                $in = ($labelIn[$i] ?? false) || !empty($row->in_origin_area);
                $row->in_primary = ((int) ($row->in_primary ?? 0) === 1 && $in) ? 1 : 0;
            }
            $recipientRows = $recipientRows->filter(
                fn ($row) => (int) ($row->in_primary ?? 0) === 1 || $overflowSql !== ''
            )->values();

            if ($overflowSql !== '') {
                $recipientRows = collect($this->keepRingAdmitted($recipientRows->all(), $msgid));
            }

            $recipientIds = $recipientRows->pluck('id')->map(fn ($v) => (int) $v)->all();

            if (empty($recipientIds)) {
                return 0;
            }

            // Recipient point resolved by the SQL above (mylocation else lastlocation) —
            // reused by the distance-preference filter below instead of re-resolving.
            $recipientLatLng = [];
            foreach ($recipientRows as $row) {
                $recipientLatLng[(int) $row->id] = ($row->resolved_lat !== null && $row->resolved_lng !== null)
                    ? [(float) $row->resolved_lat, (float) $row->resolved_lng]
                    : null;
            }

            // Same allowlist gate as the cursor immediate digest.
            $allowlist = $this->getImmediateAllowlist();
            if ($allowlist !== ['*']) {
                $lower = array_map('strtolower', $allowlist);
                // LOWER(email) is a no-op here: every text column (incl. users_emails.email) is
                // utf8mb4_unicode_ci, so plain equality already matches case-insensitively.
                $recipientIds = DB::table('users_emails')
                    ->whereIn('userid', $recipientIds)
                    ->whereIn('email', $lower)
                    ->pluck('userid')->unique()->map(fn ($v) => (int) $v)->all();
                if (empty($recipientIds)) {
                    return 0;
                }
            }

            return count($this->spoolPostToRecipients($msg, $recipientIds, $recipientLatLng, $dryRun));
        } catch (\Throwable $e) {
            Log::warning('ripple: mailNewlyReachedForPost failed', ['msgid' => $msgid, 'error' => $e->getMessage()]);
            if ($propagateFailure) {
                throw $e;
            }
            return 0;
        }
    }

    /**
     * Mail one post immediately to an explicit list of members, bypassing both the
     * reach ledger's "newly reached" logic and the recipient's digest frequency.
     *
     * This exists for match mail (App\Services\FirstReply\MatchMailService), which
     * picks the members whose own open post of the opposite type, or saved search,
     * matches a specific post, and tells them now rather than when their daily
     * digest runs or when the ripple eventually arrives. The caller has already
     * decided WHO; this decides nothing except whether each of them can be mailed
     * at all.
     *
     * The layout is the reach immediate digest, so recipients get the format they
     * already recognise. $reasons (userid => 'wanted'|'search') adds the one thing
     * that must differ: a line saying why this particular mail is for them, and
     * the post's own subject on the envelope. Without that it reads as the daily
     * digest arriving early, which is the mail they are already ignoring.
     *
     * Returns the ids actually mailed rather than a count, because the caller has
     * to know exactly who received it - not including anyone whose spool failed.
     *
     * @param int[] $userIds
     * @param array<int,string> $reasons
     * @return int[]
     */
    public function mailPostToUsers(int $msgid, array $userIds, bool $dryRun = false, array $reasons = []): array
    {
        if (!self::isEmailTypeEnabled(self::EMAIL_TYPE) || empty($userIds)) {
            return [];
        }

        try {
            $msg = Message::with($this->digestPostEagerLoads())->find($msgid);
            if ($msg === null) {
                return [];
            }

            $allowlist = $this->getImmediateAllowlist();
            if ($allowlist !== ['*']) {
                $lower = array_map('strtolower', $allowlist);
                // LOWER(email) is a no-op here: every text column (incl. users_emails.email)
                // is utf8mb4_unicode_ci, so plain equality already matches case-insensitively.
                // Same reasoning already applied a few lines above in
                // mailNewlyReachedForPost() - this call site had never been brought in line.
                $userIds = DB::table('users_emails')
                    ->whereIn('userid', $userIds)
                    ->whereIn('email', $lower)
                    ->pluck('userid')->unique()->map(fn ($v) => (int) $v)->all();
                if (empty($userIds)) {
                    return [];
                }
            }

            // The distance-preference filter needs each recipient's point, resolved
            // the same "mylocation else lastlocation" way the reach query resolves it -
            // via resolvedLatLngCase(), shared with mailNewlyReachedForPost().
            [$resolvedLat, $resolvedLng] = $this->resolvedLatLngCase('u.settings', 'u.tnuserid', 'l.lat', 'l.lng');
            $latLng = [];
            foreach (DB::table('users as u')
                ->leftJoin('locations as l', 'l.id', '=', 'u.lastlocation')
                ->whereIn('u.id', $userIds)
                ->select([
                    'u.id as id',
                    new Alias($resolvedLat, 'resolved_lat'),
                    new Alias($resolvedLng, 'resolved_lng'),
                ])
                ->get() as $row) {
                $latLng[(int) $row->id] = ($row->resolved_lat !== null && $row->resolved_lng !== null)
                    ? [(float) $row->resolved_lat, (float) $row->resolved_lng]
                    : null;
            }

            return $this->spoolPostToRecipients(
                $msg, $userIds, $latLng, $dryRun, writeReachLedger: false, matchReasons: $reasons
            );
        } catch (\Throwable $e) {
            Log::warning('firstreply: mailPostToUsers failed', ['msgid' => $msgid, 'error' => $e->getMessage()]);
            return [];
        }
    }

    /**
     * Spool one post as an immediate digest to a resolved recipient list.
     *
     * Shared by the reach mailer and by first-reply scouting so the two cannot
     * drift on the things that decide whether a member should be mailed at all:
     * bouncing/absent preferred address, the browseMaxDistance slider, and the
     * poster's own exemption from their own post.
     *
     * Returns the ids actually spooled to, so a caller can act on exactly who was
     * mailed. Both public entry points count them; only first-reply scouting
     * needs the ids themselves.
     *
     * @param int[] $recipientIds
     * @param array<int,array{0:float,1:float}|null> $recipientLatLng
     * @return int[]
     */
    private function spoolPostToRecipients(
        Message $msg,
        array $recipientIds,
        array $recipientLatLng,
        bool $dryRun,
        bool $writeReachLedger = true,
        array $matchReasons = []
    ): array {
        $msgid = (int) $msg->id;

        $postedToGroups = DB::table('messages_groups')->where('msgid', $msgid)
            ->where('collection', MessageGroup::COLLECTION_APPROVED)->where('deleted', 0)
            ->pluck('groupid')->map(fn ($v) => (int) $v)->all();
        $sponsorsCache = !empty($postedToGroups) ? $this->getSponsorsForGroup((int) $postedToGroups[0]) : null;

        $users = User::whereIn('id', $recipientIds)->with(['emails', 'memberships'])->get();

        // Anyone who has already had an immediate mail about this ITEM - this message, or
        // another copy of the same thing - is done. The reach query filters those members out
        // before they reach here; first-reply scouting chooses its own recipients and does not,
        // so without this a scouted member can be mailed a copy of something they have had.
        $alreadyHadItem = DB::table('rippling_reach_notified')
            ->whereIn('msgid', $this->itemSiblingMsgids([$msgid])[$msgid] ?? [$msgid])
            ->whereIn('userid', $recipientIds)
            ->pluck('userid')->map(fn ($v) => (int) $v)->flip()->all();

        $mailed = [];
        foreach ($users as $user) {
            // Read once: email_preferred queries users_emails on every read.
            $email = $user->email_preferred;
            if (!$email) {
                continue;
            }
            // A bouncing address, or a member who turned all our mail off, is not mailed, as in the
            // daily digest.
            if ($user->bouncing || $user->getSimpleMail() === User::SIMPLE_MAIL_NONE) {
                continue;
            }
            if (isset($alreadyHadItem[(int) $user->id])) {
                continue;
            }
            // Provider is deferring us. Skipping before spool deliberately
            // leaves rippling_reach_notified unwritten, so if the provider
            // recovers while the post is still inside the reach window the
            // next tick picks this member up again by itself.
            if ($this->suppressions()->shouldSkip($email, (int) $user->id, 'digest_immediate')) {
                continue;
            }
            // Distance-preference filter (settings.browseMaxDistance). Deliberately
            // does NOT write rippling_reach_notified on a filtered-out skip (unlike
            // the "already sent" path below) - see the design doc's "Reach-mail
            // ledger semantics" edge case: leaving the ledger unwritten lets a later
            // tick re-consider this (post, user) pair if the member widens their
            // slider (or their location changes) while the post is still inside the
            // reach-mail recency window; once that window closes the post drops out
            // of sendReachDigests' candidate query regardless, so the cost is bounded.
            // Own posts always bypass (mirrors the cursor path's own-post exception).
            $isOwnPost = (int) $user->id === (int) $msg->fromuser;
            if (!$this->passesDistancePreference(
                $recipientLatLng[(int) $user->id] ?? null,
                $msg->lat,
                $msg->lng,
                $user,
                $isOwnPost,
                $this->authorMaxMiles((int) $msg->fromuser)
            )) {
                continue;
            }
            // Lockdown holds `email` (plan 2026-09-27-lockdown-switch.md, section 11.7):
            // checked here, after every eligibility gate above and before the spool write, the
            // same spot the suppression check sits in. Skipping before spool deliberately
            // leaves rippling_reach_notified unwritten, exactly like the suppression and
            // distance-preference skips above - so once email resumes this member is a fresh
            // candidate again, picked up by whichever entry point reaches them (the reach-mail
            // pass, the member queue, or a later match-mail/auto-approve call). Counted per
            // recipient per pass, not deduplicated - this is the same 'digest_immediate' mail
            // sendReachDigests defers once per pass at the batch level for its own shard mark;
            // this is the per-recipient defer for the entry points that mark doesn't cover.
            $lockdown = app(\App\Services\Lockdown\LockdownService::class);
            $lockdown->ack('mail-loops');
            if ($lockdown->held('email')) {
                $lockdown->count('deferred:digest_immediate');
                continue;
            }
            if ($dryRun) {
                $mailed[] = (int) $user->id;
                continue;
            }
            $deduped = collect([['message' => $msg, 'postedToGroups' => $postedToGroups]]);
            try {
                app(\App\Services\EmailSpoolerService::class)->spool(
                    new UnifiedDigest(
                        $user, $deduped, self::MODE_IMMEDIATE, $sponsorsCache,
                        matchReason: $matchReasons[(int) $user->id] ?? null
                    ),
                    $email,
                    emailType: 'digest_immediate',
                );
                if ($writeReachLedger) {
                    DB::table('rippling_reach_notified')->insertOrIgnore([
                        'msgid' => $msgid,
                        'userid' => (int) $user->id,
                        'notified_at' => now(),
                    ]);
                }
                $mailed[] = (int) $user->id;
            } catch (\Throwable $e) {
                Log::warning('ripple: failed to spool reach immediate mail', [
                    'msgid' => $msgid, 'user_id' => $user->id, 'error' => $e->getMessage(),
                ]);
            }
        }

        // #0 / §15 instrumentation: count immediate mails sent on expansion.
        if (!empty($mailed) && !$dryRun) {
            $count = count($mailed);
            $today = now()->toDateString();

            $updated = DB::table('rippling_event_metrics')
                ->where('day', $today)
                ->where('event', 'immediate_mailed')
                ->increment('count', $count);

            if ($updated === 0) {
                try {
                    DB::table('rippling_event_metrics')->insert([
                        'day' => $today,
                        'event' => 'immediate_mailed',
                        'count' => $count,
                    ]);
                } catch (\Throwable) {
                    DB::table('rippling_event_metrics')
                        ->where('day', $today)
                        ->where('event', 'immediate_mailed')
                        ->increment('count', $count);
                }
            }
        }

        return $mailed;
    }

    protected function getGroupMessagesSinceCursor(int $groupid, ?string $cursorMsgdate, int $cursorMsgid): Collection
    {
        $query = Message::select(
                'messages.*',
                'messages_groups.groupid as mg_groupid',
                'messages_groups.arrival as mg_arrival',
                'messages_groups.msgid as mg_msgid'
            )
            ->join('messages_groups', 'messages.id', '=', 'messages_groups.msgid')
            ->where('messages_groups.groupid', $groupid)
            ->where('messages_groups.collection', MessageGroup::COLLECTION_APPROVED)
            ->where('messages_groups.deleted', 0)
            ->whereNull('messages.deleted')
            // Rippling posts (those with a rippling_reach row) are mailed by the
            // expander-driven reach mailer (mailNewlyReachedForPost) — reach-gated and
            // ledger-deduped — so exclude them here or the cursor digest would double-mail.
            // Inert until the reach engine populates rippling_reach (no rows → no exclusion).
            ->whereNotExists(function ($q) {
                $q->from('rippling_reach')
                    ->whereColumn('rippling_reach.msgid', 'messages.id');
            })
            // V1 parity (Digest.php:218): a post with any outcome
            // (Taken/Received/Withdrawn/...) is no longer available, so it
            // must not appear in the immediate digest either.
            ->whereNotExists(function ($q) {
                $q->from('messages_outcomes')
                    ->whereColumn('messages_outcomes.msgid', 'messages.id');
            })
            ->whereIn('messages.type', [Message::TYPE_OFFER, Message::TYPE_WANTED]);

        if ($cursorMsgdate) {
            // (arrival, msgid) > (cursorMsgdate, cursorMsgid)
            $query->whereRowValues(
                ['messages_groups.arrival', 'messages_groups.msgid'],
                '>',
                [$cursorMsgdate, $cursorMsgid]
            );
        }

        return $query
            ->orderBy('messages_groups.arrival', 'asc')
            ->orderBy('messages_groups.msgid', 'asc')
            // Bound the per-tick scan; the cursor advances to the last processed message so
            // the next tick continues. Prevents an unbounded window on a busy group.
            ->limit(500)
            ->with($this->digestPostEagerLoads())
            ->get();
    }

    /**
     * Advance the per-group cursor to the latest approved post when every new message was
     * rippling-excluded (so getGroupMessagesSinceCursor returned nothing to mail). Without
     * this the cursor would never move past reach posts and the scan window would grow
     * without bound after full rippling rollout. Mirrors getGroupMessagesSinceCursor's
     * filters minus the reach exclusion, taking the newest (arrival, msgid) as the watermark.
     */
    protected function advanceCursorPastExcluded(int $groupid, ?string $cursorMsgdate, int $cursorMsgid, bool $dryRun): void
    {
        $watermark = DB::table('messages_groups as mg')
            ->join('messages', 'messages.id', '=', 'mg.msgid')
            ->where('mg.groupid', $groupid)
            ->where('mg.collection', MessageGroup::COLLECTION_APPROVED)
            ->where('mg.deleted', 0)
            ->whereNull('messages.deleted')
            ->whereIn('messages.type', [Message::TYPE_OFFER, Message::TYPE_WANTED]);

        if ($cursorMsgdate) {
            $watermark->whereRowValues(
                ['mg.arrival', 'mg.msgid'],
                '>',
                [$cursorMsgdate, $cursorMsgid]
            );
        }

        $row = $watermark
            ->orderByDesc('mg.arrival')->orderByDesc('mg.msgid')
            ->select('mg.arrival', 'mg.msgid')
            ->first();

        if ($row) {
            $this->advanceGroupCursor($groupid, $row->arrival, (int) $row->msgid, $dryRun);
        }
    }

    /**
     * Advance the per-group cursor after processing immediate-mode messages.
     *
     * Writes both msgid and msgdate so the next tick's tuple comparison
     * lines up correctly even if two messages share an arrival timestamp.
     */
    protected function advanceGroupCursor(int $groupid, $msgdate, int $msgid, bool $dryRun): void
    {
        if ($dryRun) {
            return;
        }
        DB::table('groups_digests')
            ->where('groupid', $groupid)
            ->where('frequency', Membership::EMAIL_FREQUENCY_IMMEDIATE)
            ->update([
                'msgid' => $msgid,
                'msgdate' => $msgdate,
                'ended' => now(),
            ]);
    }

    /**
     * Parse the immediate-mode allowlist from config.
     *
     * Returns:
     *   ['*']   — wildcard (empty config OR explicit '*'), allow all users
     *   [...]   — list of email addresses, restrict to those
     *
     * The checked-in default is a single pilot email so production
     * deployments start restricted; clearing the env var or setting it to
     * '*' opens the floodgates for real.
     */
    protected function getImmediateAllowlist(): array
    {
        $raw = trim((string) config('freegle.digest.immediate_allowlist', ''));
        if ($raw === '' || $raw === '*') {
            return ['*'];
        }
        $parts = array_filter(array_map('trim', explode(',', $raw)), fn ($s) => $s !== '');
        // Mixed '*' + addresses → treat as wildcard.
        if (in_array('*', $parts, true)) {
            return ['*'];
        }
        return $parts === [] ? ['*'] : array_values($parts);
    }

    /**
     * Allowlist for the unified-digest DAILY mode.
     *
     * Unlike immediate (which defaults to '*' = everyone), daily defaults
     * to EMPTY = nobody. V1's bulk3 digest.php cron still owns daily, so the
     * new-format daily digest only goes to addresses an operator opts in via
     * FREEGLE_DIGEST_DAILY_ALLOWLIST — letting us pilot the new format to a
     * single recipient (in addition to V1's mail) before any cutover.
     *
     * @return array [] = send to nobody; ['*'] = everyone; otherwise the
     *               list of opted-in email addresses (lower/exact as given).
     */
    protected function getDailyAllowlist(): array
    {
        $raw = trim((string) config('freegle.digest.daily_allowlist', ''));
        if ($raw === '') {
            return [];
        }
        $parts = array_filter(array_map('trim', explode(',', $raw)), fn ($s) => $s !== '');
        // Any '*' among the entries → treat as wildcard (everyone).
        if (in_array('*', $parts, true)) {
            return ['*'];
        }
        return array_values($parts);
    }

    /**
     * Constrain a memberships query to the cadences a digest mode serves.
     *
     * Immediate matches exactly emailfrequency = -1. Daily collapses EVERY
     * periodic cadence into one roll-up: any value > 0 (hourly=1, 2h, 4h,
     * 8h, daily=24). The per-group digest that used to service the
     * intermediate cadences (1/2/4/8h) has been removed, so without this fold
     * those members would have no sender and silently stop receiving mail.
     * emailfrequency = 0 (NEVER) is an opt-out and is excluded from both.
     *
     * @param \Illuminate\Contracts\Database\Query\Builder|\Illuminate\Database\Eloquent\Builder $query
     * @param string $mode One of MODE_IMMEDIATE or MODE_DAILY
     * @param string $column Column to constrain (qualified when joining)
     */
    protected function applyDigestFrequency($query, string $mode, string $column = 'emailfrequency'): void
    {
        if ($mode === self::MODE_IMMEDIATE) {
            $query->where($column, Membership::EMAIL_FREQUENCY_IMMEDIATE);
        } else {
            // Any positive cadence — fold 1/2/4/8/24h all into daily.
            $query->where($column, '>', Membership::EMAIL_FREQUENCY_NEVER);
        }
    }

    /**
     * Get users who should receive digests based on mode.
     *
     * @param string $mode One of MODE_IMMEDIATE or MODE_DAILY
     * @param int|null $userId Specific user ID to process
     * @param int $shard Shard index (0..shards-1) for parallel daily workers
     * @param int $shards Total shard count; users partitioned by MOD(users.id, shards)
     * @return \Illuminate\Support\LazyCollection
     */
    protected function getUsersForDigest(string $mode, ?int $userId = null, int $shard = 0, int $shards = 1): \Illuminate\Support\LazyCollection
    {
        // V1 parity (the legacy V1 PHP User::sendOurMails and
        // Engage::USER_INACTIVE = 365*12*3600 = 182.5 days): the canonical
        // "is this user reachable" gate excludes anyone inactive for half a
        // year, all Trash Nothing-imported users (handled separately by TN),
        // and any address known to be bouncing. V2 previously used 90 days
        // and didn't check tnuserid / bouncing, which (a) silently dropped
        // ~30k users V1 still emails and (b) silently emailed TN users and
        // bouncing addresses V1 explicitly skips — measured 2026-06-11
        // before this patch.
        $query = User::query()
            ->whereNull('deleted')
            ->whereNotNull('lastaccess')
            ->where('lastaccess', '>', now()->subSeconds(365 * 12 * 3600))
            ->whereNull('tnuserid')
            ->where('bouncing', 0);

        if ($userId) {
            $query->where('id', $userId);
        }

        // Daily-mode horizontal sharding: partition the userbase across
        // parallel workers by MOD(users.id, shards) so each user is owned by
        // exactly one shard (disjoint partitions, no inter-worker locking).
        // An explicit --user bypasses this. Immediate mode shards by group
        // inside sendImmediateDigests instead, so don't double-shard here.
        if ($mode === self::MODE_DAILY && !$userId && $shards > 1) {
            // Hash the id, don't MOD it directly. Under Galera/Percona the auto-increment
            // stride equals the cluster size (auto_increment_increment, 3 on a 3-node
            // cluster) and each node has a different offset, so users.id is NOT contiguous.
            // MOD(users.id, shards) then skews hard whenever shards shares a factor with the
            // cluster size (e.g. 3/6/9 → almost everyone lands on one shard). CRC32 gives a
            // uniform spread for ANY shard count and is immune to the stride / a cluster-size
            // change. Disjoint partitions still hold (each id maps to exactly one shard).
            $query->where(new Comparison(new Arithmetic(new Crc32('users.id'), '%', $shards), '=', $shard));
        }

        // V1 parity (the legacy V1 PHP Digest implementation): per-group
        // memberships.emailfrequency is authoritative at send time. The
        // global users.settings.simplemail only acts as the join-time
        // DEFAULT that populates a new membership's emailfrequency (see
        // User.php SIMPLE_MAIL_* mapping) — once a per-group value
        // exists, that value alone controls delivery. Without this
        // alignment, a user with legacy simplemail='Full' who later
        // switched some groups to Daily was being treated as a Full
        // user for every group and getting immediate spam for groups
        // they had explicitly downgraded.
        //
        // simplemail='None' remains an account-level opt-out per V1's
        // User::sendOurMails(), so we exclude those users here.
        //
        // Daily mode collapses EVERY periodic cadence (hourly/2h/4h/8h/daily)
        // into the one daily roll-up — see applyDigestFrequency(). With the
        // per-group digest removed, those intermediate cadences would
        // otherwise have no sender at all, so a member set to e.g. 4-hourly
        // must still be picked up here rather than silently dropped.
        $query->whereExists(function ($subquery) use ($mode) {
            $subquery->from('memberships')
                ->whereColumn('memberships.userid', 'users.id')
                ->where('memberships.collection', Membership::COLLECTION_APPROVED);
            $this->applyDigestFrequency($subquery, $mode, 'memberships.emailfrequency');
        })->where(function ($q) {
            $q->whereJsonDoesntContainKey('users.settings->simplemail')
                ->orWhere('users.settings->simplemail', '!=', User::SIMPLE_MAIL_NONE);
        });

        if ($mode === self::MODE_IMMEDIATE) {
            // Safety gate — FREEGLE_DIGEST_IMMEDIATE_ALLOWLIST. Default (or
            // '*') allows every eligible user; a comma-separated list
            // restricts to those addresses. The checked-in config default
            // pins this to a single pilot address so prod deploys start
            // restricted; ops clears the env var (or sets it to '*') to
            // flip immediate emails on for everyone.
            $allowlist = $this->getImmediateAllowlist();
            if ($allowlist !== ['*']) {
                $lowercased = array_map('strtolower', $allowlist);
                // LOWER(email) is a no-op here: users_emails.email is utf8mb4_unicode_ci, so
                // plain equality already matches case-insensitively.
                $query->whereExists(function ($q) use ($lowercased) {
                    $q->from('users_emails')
                        ->whereColumn('users_emails.userid', 'users.id')
                        ->whereIn('users_emails.email', $lowercased);
                });
                Log::info('UnifiedDigestService: immediate mode restricted to allowlist', [
                    'allowlist_count' => count($allowlist),
                ]);
            }
        } elseif ($mode === self::MODE_DAILY && !$userId) {
            // Once-per-day guard. The daily digest sends incrementally off the
            // per-user users_digests cursor (everything since lastmsgid), so if
            // the command is invoked more than once in a day — a manual resume,
            // a staged rollout, an extra cron tick — each run sends a fresh
            // increment and the user gets several digests in one day (observed
            // 2026-06-11: ~11.7k users got 2-5 digests after repeated manual
            // runs). V1 relied purely on being cron'd once daily.
            //
            // Skip any user whose last daily digest already went out on the
            // current London day. A rolling 24h window was rejected: seeded by
            // off-schedule sends it makes the digest time drift permanently off
            // the 08:00 cron slot (a user sent at 16:00 today wouldn't clear a
            // 24h window by 08:00 tomorrow, so the 08:00 cron would skip them
            // and they'd creep later each day). Anchoring to the London
            // calendar day means tomorrow's 08:00 cron is a fresh day and
            // re-includes everyone, while a second run the same day is skipped
            // — once daily, at the scheduled time. Digests effectively never
            // send in the 00:00-08:00 window so the midnight boundary is moot.
            // An explicit --user (manual sampling/resend) bypasses this.
            //
            // The "already today" boundary is the UTC instant of London
            // midnight, computed in PHP (Carbon, DST-correct) rather than via
            // SQL CONVERT_TZ — the latter needs MySQL's named-timezone tables
            // loaded, which would silently fail open (return NULL) where they
            // aren't (e.g. the test DB). lastsent is stored UTC, so a plain
            // ">=" against this UTC bound is an index-friendly range scan.
            $londonDayStartUtc = \Carbon\Carbon::now('Europe/London')
                ->startOfDay()
                ->setTimezone('UTC')
                ->toDateTimeString();
            $query->whereNotExists(function ($q) use ($londonDayStartUtc) {
                $q->from('users_digests')
                    ->whereColumn('users_digests.userid', 'users.id')
                    ->where('users_digests.mode', self::MODE_DAILY)
                    ->where('users_digests.lastsent', '>=', $londonDayStartUtc);
            });

            // Safety gate — FREEGLE_DIGEST_DAILY_ALLOWLIST. Daily unified
            // digests are OFF by default (empty list): V1's bulk3
            // digest.php cron still owns daily, so an unconfigured deploy
            // sends nothing here and can't double-mail the whole userbase.
            // A comma-separated address list pins the new-format daily
            // digest to those pilot users — sent IN ADDITION to V1's daily
            // digest, for a tracked side-by-side comparison. '*' opens it to
            // everyone for the eventual full cutover. An explicit --user
            // bypasses this gate entirely (manual sampling).
            $allowlist = $this->getDailyAllowlist();
            if ($allowlist === []) {
                $query->whereIn('messages.id', []);
                Log::info('UnifiedDigestService: daily mode disabled (empty FREEGLE_DIGEST_DAILY_ALLOWLIST); V1 cron owns daily');
            } elseif ($allowlist !== ['*']) {
                $lowercased = array_map('strtolower', $allowlist);
                // LOWER(email) is a no-op here: users_emails.email is utf8mb4_unicode_ci, so
                // plain equality already matches case-insensitively.
                $query->whereExists(function ($q) use ($lowercased) {
                    $q->from('users_emails')
                        ->whereColumn('users_emails.userid', 'users.id')
                        ->whereIn('users_emails.email', $lowercased);
                });
                Log::info('UnifiedDigestService: daily mode restricted to allowlist', [
                    'allowlist_count' => count($allowlist),
                ]);
            }
        }

        // Stream in keyset-paginated chunks with eager loads applied per chunk — these
        // are full User models with relations, so a single get() over the 90-day-active
        // userbase exhausts memory. The caller's take($limit) stays lazy.
        //
        // Daily: drain MOST-OVERDUE-FIRST (never-sent, then oldest lastsent) instead of the
        // default user-id order. When the send window can't clear the whole population in one
        // day (rippling ~tripled it), id-order permanently starves the same high-id tail — it
        // never gets a turn — while lower ids get re-sent. Overdue-first rotates the lag fairly
        // across everyone and self-corrects: as throughput rises (optimisation/hardware) the
        // window reaches further down the queue until it completes. See streamDailyOverdueFirst.
        if ($mode === self::MODE_DAILY && !$userId) {
            return $this->streamDailyOverdueFirst($query, 500);
        }

        return $query->with(['emails', 'memberships'])->lazyById(500);
    }

    /**
     * Stream daily-digest recipients most-overdue-first: never-sent users (no daily
     * users_digests row, or NULL lastsent) first, then by lastsent ascending.
     *
     * Memory-safe (chunked eager loads, like lazyById) and revisit-safe: both phases advance a
     * strictly-forward keyset cursor, so a user whose lastsent we stamp to "today" mid-run — or a
     * no-post user whose lastsent we don't stamp (updateDigestTracker only stamps when posts were
     * sent) — is never re-fetched within the run. The once-per-London-day guard already in $query
     * excludes anyone sent today, so phase 2's "previously sent" means sent on a PRIOR day.
     */
    protected function streamDailyOverdueFirst(\Illuminate\Database\Eloquent\Builder $query, int $chunk): \Illuminate\Support\LazyCollection
    {
        $eager = ['emails', 'memberships'];
        $joinDaily = function ($j) {
            $j->on('ud_ord.userid', '=', 'users.id')->where('ud_ord.mode', '=', self::MODE_DAILY);
        };

        return \Illuminate\Support\LazyCollection::make(function () use ($query, $chunk, $eager, $joinDaily) {
            // Phase 1 — never sent (most overdue): id keyset so an un-stamped no-post user isn't revisited.
            $lastId = 0;
            while (true) {
                $rows = (clone $query)
                    ->leftJoin('users_digests as ud_ord', $joinDaily)
                    ->whereNull('ud_ord.lastsent')
                    ->where('users.id', '>', $lastId)
                    ->orderBy('users.id')
                    ->select('users.*')
                    ->with($eager)
                    ->limit($chunk)
                    ->get();
                if ($rows->isEmpty()) {
                    break;
                }
                foreach ($rows as $u) {
                    yield $u;
                }
                $lastId = (int) $rows->last()->id;
            }

            // Phase 2 — previously sent: composite (lastsent, id) keyset, oldest first.
            $curSent = null;
            $curId = 0;
            while (true) {
                $b = (clone $query)
                    ->leftJoin('users_digests as ud_ord', $joinDaily)
                    ->whereNotNull('ud_ord.lastsent');
                if ($curSent !== null) {
                    $b->where(function ($w) use ($curSent, $curId) {
                        $w->where('ud_ord.lastsent', '>', $curSent)
                            ->orWhere(function ($w2) use ($curSent, $curId) {
                                $w2->where('ud_ord.lastsent', '=', $curSent)->where('users.id', '>', $curId);
                            });
                    });
                }
                $rows = $b->orderBy('ud_ord.lastsent')
                    ->orderBy('users.id')
                    ->select('users.*')
                    ->addSelect('ud_ord.lastsent as _ord_lastsent')
                    ->with($eager)
                    ->limit($chunk)
                    ->get();
                if ($rows->isEmpty()) {
                    break;
                }
                foreach ($rows as $u) {
                    yield $u;
                }
                $last = $rows->last();
                $curSent = $last->_ord_lastsent;
                $curId = (int) $last->id;
            }
        });
    }

    /**
     * Send the daily roll-up to a specific user: every new post since their previous send,
     * bundled into one email.
     *
     * DAILY ONLY. sendDigests() routes immediate to sendImmediateDigests (the per-group cursor
     * walk) and reach to sendReachDigests, and each of those mails one post at a time itself.
     * $mode is still carried because the tracker row and the mailable are keyed on it, not
     * because this method branches on it.
     *
     * @param User $user
     * @param string $mode
     * @return array{status: 'sent'|'no_posts'|'skipped'|'suppressed', count: int}
     */
    protected function sendDigestToUser(User $user, string $mode, bool $dryRun = false): array
    {
        if ($mode !== self::MODE_DAILY) {
            // A wiring mistake, not a mode to handle. Loud, because the quiet alternative is
            // mailing people the wrong shape of digest.
            throw new \InvalidArgumentException("sendDigestToUser is daily-only, got '{$mode}'");
        }

        $email = $user->email_preferred;

        if (!$email) {
            Log::debug("UnifiedDigestService: User {$user->id} has no email address");
            return ['status' => 'skipped', 'count' => 0];
        }

        // The member's provider is refusing our mail. Return BEFORE the
        // digest tracker is touched: leaving the watermark where it is means
        // that when the provider recovers, the next daily run spans the whole
        // gap and sends exactly one catch-up digest covering it, rather than
        // one stale digest per day missed. That is the entire catch-up
        // mechanism for digests - no replay queue needed.
        if ($this->suppressions()->shouldSkip($email, (int) $user->id, 'digest_' . $mode)) {
            return ['status' => 'suppressed', 'count' => 0];
        }

        // Lockdown holds `email` (plan 2026-09-27-lockdown-switch.md, section 11.7): checked
        // here, after the no-email and suppression gates and before the tracker is even fetched.
        // This member's watermark ($digestTracker) advances on every exit path below it,
        // including both "nothing to send" returns (see .claude/rules/mail-and-data.md - "a
        // digest cursor that moves past posts it never sent") - so checking any later would let
        // a held run examine this member's posts and advance past them anyway. Checking here
        // instead leaves the tracker untouched, so the very next daily run re-examines from the
        // same point once email resumes. Counted per user per pass, not deduplicated.
        $lockdown = app(\App\Services\Lockdown\LockdownService::class);
        $lockdown->ack('mail-loops');
        if ($lockdown->held('email')) {
            $lockdown->count('deferred:digest_' . $mode);
            return ['status' => 'skipped', 'count' => 0];
        }

        // Get or create digest tracking record.
        $digestTracker = $this->getOrCreateDigestTracker($user, $mode);

        // One query for the whole window, carrying has_outcome / has_success
        // flags; partition here rather than re-querying.
        $loaded = $this->loadPostsForUser($user, $digestTracker, $mode);
        $allPosts = $loaded['posts'];
        // What the reach gate held back and the cursor is about to pass. Stored with the
        // cursor on every exit that moves it, so it is offered again rather than lost.
        $heldBack = ['ids' => $loaded['held'], 'examined' => $loaded['examined']];

        // Pinned posts (paid bulk-offer clearances) are force-included at the TOP of every
        // DAILY digest while they are still open, independent of the cursor window and the
        // per-member reach-gate, so they recur every day until the goods are gone. Fetched and
        // deduplicated separately, and never fed to the cursor (updateDigestTracker uses only
        // $allPosts), so a pinned post never suppresses itself on the next run.
        $pinnedCards = $this->deduplicatePosts($this->getPinnedOpenPostsForUser($user, $mode));

        if ($allPosts->isEmpty() && $pinnedCards->isEmpty()) {
            // Everything examined was held back by the reach gate (or there was nothing). The
            // cursor still moves over what was examined, and the held ids go with it, so the
            // window does not fill with posts the member cannot yet be sent.
            if (!$dryRun && $heldBack['examined'] !== null) {
                $this->updateDigestTracker($digestTracker, $allPosts, false, null, $heldBack);
            }
            return ['status' => 'no_posts', 'count' => 0];
        }

        // available  = no outcome at all (the live posts)
        // completed  = a Taken/Received outcome (the "came and went" list, daily only)
        // withdrawn/expired (has_outcome && !has_success) appear in neither.
        $posts = $allPosts->filter(fn ($p) => !$p->has_outcome)->values();

        // Order the live posts by the rippling digest-preview score (nearer +
        // newer + less-seen float up), matching the /rippling "Digest preview".
        // Dedup runs after, so the kept cross-post representative is the top-scoring one.
        $latlng = $this->resolveUserLatLng($user);
        $posts = $this->scoreAndSortAvailable($posts, $latlng);
        // Distance-preference filter (settings.browseMaxDistance) — a pure narrowing
        // step layered after scoring/sorting and before dedup, so the kept
        // cross-post representative (picked in deduplicatePosts below) is both the
        // top-scoring AND the in-range one. Deliberately independent of
        // scoreAndSortAvailable's internal $post->_dist (which is only set when that
        // method doesn't early-return) — see DistancePreferenceFilter and the design
        // doc's "Insertion points" section.
        $posts = $this->filterByDistancePreference($posts, $user, $latlng);

        // Carried-over posts sink BELOW the new ones, whatever they score. They are older
        // than the cursor by construction, so letting the score interleave them gives the
        // member a digest whose dates jump around - which is what the roll-up is meant to
        // stop. They take the room DIGEST_POST_CAP leaves once the new posts are in, and
        // age out of the carryover when it never comes (see carryoverFrom).
        $posts = $this->newPostsFirst($posts, $digestTracker);

        $completedPosts = $this->deduplicateCompletedPosts(
            $this->filterByDistancePreference(
                $allPosts->filter(fn ($p) => $p->has_success)->values(),
                $user,
                $latlng
            )
        );

        if ($posts->isEmpty() && $pinnedCards->isEmpty()) {
            // No live posts to send. Still advance the cursor past everything
            // examined (incl. completed/withdrawn) so they don't re-surface,
            // and don't send a completed-only digest. Anything carried over was
            // examined too and did not make it, so it is not carried again.
            if (!$dryRun) {
                $this->updateDigestTracker($digestTracker, $allPosts, false, [], $heldBack);
            }
            return ['status' => 'no_posts', 'count' => 0];
        }

        // Deduplicate cross-posted items.
        $deduplicatedPosts = $this->deduplicatePosts($posts);

        // ...and drop the ones whose item went out in an earlier digest. deduplicatePosts
        // collapses the copies that land in ONE digest; this is the same decision across
        // digests, which is how one item reached members on four days running (Discourse 9808).
        // The posts the last digest left out at the cap are exempt: nothing of them was sent,
        // and a copy behind the cursor is not evidence that it was.
        $deduplicatedPosts = $this->dropCardsAlreadyCovered(
            $deduplicatedPosts,
            $digestTracker->lastmsgdate,
            $this->digestGroupIdsForUser($user, $mode),
            array_map('intval', $digestTracker->carryover ?? []),
            array_map('intval', $digestTracker->held_back ?? [])
        );

        if ($deduplicatedPosts->isEmpty() && $pinnedCards->isEmpty()) {
            // Nothing to send, but still advance the tracker past these posts
            // so the next tick doesn't re-fetch and re-filter the same set.
            if (!$dryRun) {
                $this->updateDigestTracker($digestTracker, $allPosts, false, [], $heldBack);
            }
            return ['status' => 'no_posts', 'count' => 0];
        }

        // Sponsors. The roll-up spans all the user's groups, so the cross-group union is
        // right. (The immediate paths scope sponsors per-post to that post's group instead -
        // V1 parity, one group's email, one group's sponsors.)
        $sponsors = $this->getSponsorsForUser($user, $mode);

        // Put the pinned posts (paid bulk-offer clearances) at the very TOP of the daily
        // digest, dropping any that also appear in the normal window set so they are not
        // shown twice. Pinned posts are always shown while open, regardless of the cursor.
        if ($pinnedCards->isNotEmpty()) {
            $pinnedIds = $pinnedCards->pluck('message.id')->all();
            $deduplicatedPosts = $pinnedCards->concat(
                $deduplicatedPosts->reject(
                    fn ($c) => in_array($c['message']->id, $pinnedIds, true)
                )
            )->values();
        }

        // Daily mode: one rolled-up digest. $completedPosts (the "came and
        // went" Taken/Received set) was partitioned from the same query above.
        if (!$dryRun) {
            $digest = new UnifiedDigest($user, $deduplicatedPosts, $mode, $sponsors, $completedPosts);
            app(\App\Services\EmailSpoolerService::class)->spool($digest, emailType: 'digest_daily');
            // Advance the cursor past everything examined this window (live,
            // completed and withdrawn) so nothing re-surfaces tomorrow. Pass
            // emailWasSent=true so lastsent is stamped even when $allPosts is empty
            // (a pinned-only digest still sent an email) — see updateDigestTracker.
            // The posts the email left out at the cap are carried to the next run.
            $this->updateDigestTracker(
                $digestTracker,
                $allPosts,
                true,
                $this->carryoverFrom($digest->droppedPostIds(), $deduplicatedPosts),
                $heldBack
            );
        }

        return ['status' => 'sent', 'count' => 1];
    }

    /**
     * Get or create a digest tracking record for a user.
     *
     * A fresh tracker keeps the null sentinel, which getPostsForUser reads as "the last 24
     * hours", which is what a daily digest member expects on their first send.
     *
     * @param User $user
     * @param string $mode
     * @return UserDigest
     */
    protected function getOrCreateDigestTracker(User $user, string $mode): UserDigest
    {
        return UserDigest::firstOrCreate(
            [
                'userid' => $user->id,
                'mode' => $mode,
            ],
            [
                'lastmsgid' => null,
                'lastmsgdate' => null,
            ]
        );
    }

    /**
     * Get all posts for a user from their member groups since last digest.
     *
     * V1 parity (the legacy V1 PHP Digest implementation): per-group
     * memberships.emailfrequency is authoritative at send time. The
     * global users.settings.simplemail is NEVER consulted here — it
     * only sets the join-time default for emailfrequency on new
     * memberships. So a user with simplemail='Full' who later switched
     * one group to Daily must receive ONLY a daily roll-up for that
     * group from this method, not posts from every group they belong
     * to. This is the bug that caused user 801 (Emma, Richmond Upon
     * Thames) to be flooded with immediate emails for groups she had
     * explicitly downgraded.
     *
     * @param User $user
     * @param UserDigest $tracker
     * @param string $mode One of MODE_IMMEDIATE or MODE_DAILY
     * @return Collection
     */
    /**
     * Column-constrained eager-load spec for digest posts, shared by every digest
     * query so they load the same lean set.
     *
     * - groups: only the display-name columns. The default (groups.*) pulls each
     *   group's boundary polygons (poly/polyofficial/polyindex) plus settings/
     *   welcomemail/description — none of which a digest renders — and that was
     *   ~27% of per-user DB time. The digest only needs id + nameshort/namefull
     *   (namedisplay derives from those).
     * - attachments: the primary-photo pointer columns plus externalmods. The email
     *   digest shows one photo per post (getPrimaryAttachment) and ignores externalmods,
     *   but the daily-posts PUSH shares this eager-load and its collage prefers a real
     *   photo over an AI illustration (PushNotificationService::attachmentIsAi reads
     *   attachments.externalmods) - without the column every photo is silently treated
     *   as real. The heavy `data` blob stays excluded (that was the real dead weight).
     *   msgid is required for the hasMany to match rows to their message.
     */
    private function digestPostEagerLoads(): array
    {
        return [
            'attachments' => fn ($q) => $q->select('id', 'msgid', 'primary', 'externaluid', 'externalurl', 'archived', 'externalmods'),
            'fromUser',
            'groups' => fn ($q) => $q->select('groups.id', 'groups.nameshort', 'groups.namefull'),
        ];
    }

    /**
     * The posts a ring admits this member to, as an SQL exclusion for the reach gate.
     *
     * The reach gate rejects a post when a reach row says the member is outside it.
     * A ring exists precisely to admit people the capped reach did not cover, so a
     * post a ring admits must not be rejected: the fragment narrows the reject to
     * posts NOT on that list.
     *
     * The list comes from RingIndex - the same call, and so the same answer, that
     * the website's feed, badge and search get for this member. Asking differently
     * here is how the digest came to name posts the site would not show.
     *
     * Fails closed, because RingIndex does: no rings means no rescue, which shows
     * the committed reach only rather than mailing a post nobody can open.
     *
     * @param array $latlng [lat, lng] - the member's location.
     * @return array{0: string, 1: array} SQL fragment (may be empty) and its bindings.
     */
    private function ringRescueIds(User $user, array $latlng): array
    {
        $none = ['', []];

        $settings = $user->settings;
        if (is_string($settings)) {
            $settings = json_decode($settings, true) ?: [];
        }
        $band = is_array($settings) ? ($settings['browseDensityBand'] ?? null) : null;

        $lanes = RingIndex::lanesFor(is_string($band) ? $band : null);
        if ($lanes === []) {
            return $none;
        }

        $ids = RingIndex::admittedFor($latlng[0], $latlng[1], $lanes);
        if ($ids === []) {
            return $none;
        }

        return [
            ' AND rr.msgid NOT IN (' . implode(',', array_fill(0, count($ids), '?')) . ')',
            $ids,
        ];
    }

    /**
     * Docblock for the daily digest / daily-posts push reach gate below.
     *
     * A member whose own rings admit a post must not be told they have not been reached
     * by it, exactly as on browse, in search and at the reply gate. Which posts those
     * are is asked of the spatial index once for this member (ringRescueIds ->
     * RingIndex::admittedFor) and spliced in as a list of ids; the ring geometry is not
     * tested here, or anywhere else in this codebase, because one question with two
     * implementations is what put members in the position of being emailed posts the
     * site refused them.
     */
    public function getPostsForUser(User $user, UserDigest $tracker, string $mode): Collection
    {
        return $this->loadPostsForUser($user, $tracker, $mode)['posts'];
    }

    /**
     * getPostsForUser() plus what the daily digest needs to keep the posts the reach gate held
     * back from being lost when its cursor moves on.
     *
     * 'posts' is exactly what getPostsForUser() returns: the posts the member may be sent now.
     * 'held' is the ids of live posts the gate kept out (the reach does not cover the member yet,
     * or the reach is frozen) that the cursor is about to pass; the digest stores them in
     * users_digests.held_back, and the next run offers them again through a primary-key arm that
     * applies the same gate. 'examined' is the (msgid, arrival) of the newest row looked at,
     * passing or held back, which is where the cursor goes.
     *
     * @return array{posts: Collection, held: int[], examined: ?array{id: int, arrival: mixed}}
     */
    public function loadPostsForUser(User $user, UserDigest $tracker, string $mode): array
    {
        $none = ['posts' => collect(), 'held' => [], 'examined' => null];
        $groupIds = collect($this->digestGroupIdsForUser($user, $mode));

        if ($groupIds->isEmpty()) {
            return $none;
        }

        // Two outcome flags come back with the posts so the caller can partition in
        // PHP rather than going back to the database:
        //   has_outcome   — any outcome row exists (Taken/Received/Withdrawn/…)
        //   has_success   — a Taken/Received outcome exists
        // From these: available = !has_outcome; "came and went" = has_success;
        // withdrawn/expired (has_outcome && !has_success) are dropped by the
        // caller. V1 parity (Digest.php:218 only lists count(outcomes)==0 as
        // available); matches the platform browse/map dropping any outcome.
        $successList = "'" . Message::OUTCOME_TAKEN . "','" . Message::OUTCOME_RECEIVED . "'";

        // Built fresh per arm. The window and the carryover are two queries, not one, and
        // each needs its own builder - see the comment on the two arms below.
        $baseQuery = fn () => Message::select('messages.*', 'messages_groups.groupid', 'messages_groups.arrival')
            ->selectRaw('EXISTS(SELECT 1 FROM messages_outcomes mo WHERE mo.msgid = messages.id) AS has_outcome')
            ->selectRaw("EXISTS(SELECT 1 FROM messages_outcomes mo WHERE mo.msgid = messages.id AND mo.outcome IN ($successList)) AS has_success")
            // Engagement signal for the rippling 'budget' (underexposure) score term;
            // mirrors iznik-routing-go/digest_simulator.go (views = SUM of 'View'
            // like counts; replies = approved 'Interested' chat replies).
            ->selectRaw("(SELECT COALESCE(SUM(ml.count),0) FROM messages_likes ml WHERE ml.msgid = messages.id AND ml.type = 'View') AS views")
            // keep-raw: a correlated COUNT subquery as a select column, with the shared gate ChatMessage::heldByQuestionSql inside it; the builder cannot express either.
            ->selectRaw("(SELECT COUNT(*) FROM chat_messages cm WHERE cm.refmsgid = messages.id AND cm.type = 'Interested' AND cm.reviewrejected = 0 AND cm.reviewrequired = 0 AND NOT ".ChatMessage::heldByQuestionSql('cm').") AS replies")
            // Has THIS recipient already had a chance to see the post? A messages_likes
            // 'View' row means they viewed it in-app OR opened/clicked a digest that
            // contained it (mail:digest:mark-seen writes the latter). Used to sink
            // already-seen posts in the daily order, mirroring the browse feed's
            // unseen-first sort which reads the same signal.
            ->selectRaw('EXISTS(SELECT 1 FROM messages_likes mlseen WHERE mlseen.msgid = messages.id AND mlseen.userid = ? AND mlseen.type = ?) AS seen_by_user', [$user->id, 'View'])
            ->join('messages_groups', 'messages.id', '=', 'messages_groups.msgid')
            ->whereIn('messages_groups.groupid', $groupIds)
            ->where('messages_groups.collection', MessageGroup::COLLECTION_APPROVED)
            ->where('messages_groups.deleted', 0)
            ->whereNull('messages.deleted')
            ->whereIn('messages.type', [Message::TYPE_OFFER, Message::TYPE_WANTED])
            ->orderBy('messages_groups.arrival', 'asc');

        // The exclusions both arms share. Resolved ONCE - the reach gate calls the spatial
        // index and the routing labels, and asking them twice would be both slower and
        // capable of giving the two arms different answers mid-run.
        //
        // Reach-gate rippling posts for the daily digest and the daily-posts push (both
        // call this) just like the immediate path: a post with a rippling_reach row is only
        // included once its reach covers this member (nearest-first), so daily/push members
        // are not notified of posts they cannot yet reply to. Posts with no reach row are
        // unaffected. Skipped entirely when we can't resolve the member's location (fail
        // open — no regression for locationless members).
        // A frozen reach (status 'held') means the post's origin copy has been pulled back for
        // moderation. Browse, the badge and search hide it outright, so the daily digest and
        // the daily-posts push (which share this query) must not carry it either.
        //
        // Written as its own clause rather than folded into the reach gate below: that gate
        // is an EXISTS over reach rows which do NOT contain the member, so adding
        // "status <> 'held'" inside it would take the frozen row OUT of the rejection set and
        // let the post through - the exact opposite of the intent.
        //
        // Neither is a WHERE clause any more. They are one select column, reach_held_back, and
        // the caller drops the flagged rows. A WHERE exclusion made the cursor blind to what it
        // passed: a post held back this run sat behind the cursor next run, so a reach that
        // later grew over the member never mailed it. As a column the rows come back, the cursor
        // can be told what it is moving past, and those posts are kept in users_digests.held_back
        // and offered again (see loadPostsForUser()). The column costs nothing in the plan: it
        // is the same correlated EXISTS, evaluated for the rows returned rather than as a
        // filter, and the window is, if anything, simpler for losing two anti-joins.
        $heldSql = "EXISTS (SELECT 1 FROM rippling_reach rrh
                WHERE rrh.msgid = messages.id AND rrh.status = 'held')";
        $gateSql = $heldSql;
        $gateParams = [];

        $latlng = $this->resolveUserLatLng($user);
        if ($latlng !== null) {
            // The member's whole containment universe comes from the spatial
            // index as an id list (the same authority, and the same call
            // shape, the feed and badge use) and the gate is a pure id
            // comparison - no geometry in this query at all. Failure fails
            // CLOSED, like RingIndex::admits: a spatial outage holds
            // reach-gated posts for a later digest rather than mailing what
            // nobody could check.
            [$ringRescue, $ringParams] = $this->ringRescueIds($user, $latlng);
            $containing = app(\App\Services\Ripple\CellSetService::class)
                ->reachContaining($latlng[0], $latlng[1]) ?? [];
            // Stored labels are the deciding record wherever they exist: drop
            // any grid-admitted post whose label says this member is NOT
            // reachable by road at the post's current budget, and ADD any
            // labelled post the grid prefilter missed whose label admits the
            // member (discover) - the same narrowing-plus-union, from the same
            // one-call authority, the browse feed applies, so the digest can
            // never mail what browse hides nor hide what browse shows.
            // Posts without labels, and everything when routing is
            // unavailable, keep the grid verdict.
            $eval = app(\App\Services\Ripple\ReachService::class)
                ->labelVerdictsWithDiscover((float) $latlng[0], (float) $latlng[1], $containing);
            if ($containing !== [] && $eval['verdicts'] !== []) {
                $containing = array_values(array_filter(
                    $containing,
                    fn ($id) => ($eval['verdicts'][(int) $id] ?? '') !== 'out'
                ));
            }
            foreach ($eval['discovered'] as $id) {
                $containing[] = $id;
            }
            $inSql = '';
            $inParams = [];
            if ($containing !== []) {
                $inSql = ' AND rr.msgid NOT IN (' . implode(',', array_fill(0, count($containing), '?')) . ')';
                $inParams = $containing;
            }
            // Hold a post back when a reach row exists, the member is not in
            // its containment list, and no ring rescues them.
            // keep-raw: correlated EXISTS with a spliced ringRescue fragment
            // (ringRescueIds returns SQL text) - the builder cannot compose
            // another service's fragment.
            $gateSql = "($heldSql OR EXISTS (SELECT 1 FROM rippling_reach rr
                    WHERE rr.msgid = messages.id$inSql$ringRescue))";
            $gateParams = array_merge($inParams, $ringParams);
        }

        $armFor = function () use ($baseQuery, $gateSql, $gateParams) {
            // keep-raw: the gate is a correlated EXISTS with a spliced ring fragment, as above.
            return $baseQuery()->selectRaw("$gateSql AS reach_held_back", $gateParams);
        };

        // THREE ARMS, DELIBERATELY THREE QUERIES.
        //
        // The window is everything since the cursor. The carryover is the posts the member's
        // last digest had to leave out at the post cap, and the held-back arm is the posts the
        // reach gate kept out of an earlier digest; both are older than the cursor by
        // construction. They used to be one query with the carryover ORed into the window.
        // That cost the groupid(groupid,collection,deleted,arrival) index: the OR puts a
        // predicate on messages.id inside a range whose column is messages_groups.arrival,
        // MySQL cannot index-merge across the two tables, and with ORDER BY arrival ASC LIMIT
        // it falls back to walking the arrival index from the oldest of 11M rows. Measured on
        // production, same member and same moment: 60-74s ORed against 0.29s with the
        // carryover arm taken out. At that cost every daily shard sits inside this one query
        // and the run cannot finish inside its window at all.
        //
        // Split, each arm gets the plan it should have: the window is a range on the groupid
        // index, and the carryover and the held-back posts are primary-key lookups of at most
        // DIGEST_POST_CAP and HELD_BACK_MAX ids.
        $window = $armFor();
        if ($tracker->lastmsgdate) {
            // messages_groups.arrival keeps microseconds but the cursor is stored in whole
            // seconds, cut down from the newest arrival sent. Windowing on "after the cursor"
            // would offer that newest post again, so the window starts at the next whole second.
            //
            // PostgreSQL keeps the cursor's microseconds, so there the cursor is the newest arrival
            // itself and the window is everything after it: starting a second later would never
            // offer a post that arrived within that second. A cursor with no fraction was copied
            // from MySQL, already cut down, and is treated as MySQL treats it.
            if (DB::connection()->getDriverName() === 'pgsql' && $tracker->lastmsgdate->micro !== 0) {
                $window->where('messages_groups.arrival', '>', $tracker->lastmsgdate);
            } else {
                $window->where('messages_groups.arrival', '>=', $tracker->lastmsgdate->copy()->addSecond());
            }
        } else {
            $window->where('messages_groups.arrival', '>=', now()->subDay());
        }

        // Bound the load (see DIGEST_LOAD_CAP): oldest-first + this limit means a member whose
        // cursor is under DIGEST_SKIP_AHEAD_HOURS old drains in DIGEST_LOAD_CAP-sized batches
        // (updateDigestTracker advances the cursor past exactly what is returned here) instead
        // of loading days of posts at once and exhausting memory. An older cursor skips ahead, below. Normal daily volume
        // is well under the cap, so steady-state digests are unchanged. The cap counts the rows
        // the reach gate holds back as well as the ones it passes, because both are examined and
        // both are moved past.
        $posts = $window->limit(self::DIGEST_LOAD_CAP)->get();

        // Backlogged: the window from the cursor filled the cap and the cursor is more than
        // DIGEST_SKIP_AHEAD_HOURS old. Reading on from the cursor would offer days-old posts and
        // leave the cursor still behind, so skip ahead: take the newest rows of the last
        // DIGEST_SKIP_AHEAD_HOURS instead. The rows skipped are older than a day and are not
        // offered. The cursor still only moves forward (updateDigestTracker). A member whose
        // window is under the cap, or whose cursor is recent, reads exactly as before, and the
        // immediate mode keeps its own group cursors and is not touched.
        $skipFrom = null;
        if ($mode !== self::MODE_IMMEDIATE
            && $tracker->lastmsgdate
            && $posts->count() >= self::DIGEST_LOAD_CAP
            && $tracker->lastmsgdate < now()->subHours(self::DIGEST_SKIP_AHEAD_HOURS)) {
            $skipFrom = now()->subHours(self::DIGEST_SKIP_AHEAD_HOURS);
            // Leave room for the carried and held-back ids, which are merged in below and share
            // the cap: otherwise they would push the newest window rows out.
            $room = max(1, self::DIGEST_LOAD_CAP
                - count($tracker->carryover ?? []) - count($tracker->held_back ?? []));
            $posts = $armFor()
                ->where('messages_groups.arrival', '>=', $skipFrom)
                ->reorder('messages_groups.arrival', 'desc')
                ->orderBy('messages.id', 'desc')
                ->limit($room)
                ->get()
                ->reverse()
                ->values();
            \Illuminate\Support\Facades\Log::info('Digest window skipped ahead for a backlogged member', [
                'mode' => $mode,
                'rows_in_last_window' => $posts->count(),
            ]);
        }

        // Loading the carried posts is NOT showing them first: newPostsFirst() sinks them below
        // the new posts before the cap is applied, so they only take the room the cap leaves.
        // It does mean each carried id costs a DIGEST_LOAD_CAP slot a new post could have had,
        // which is why carryoverFrom() bounds the list by age, seen-ness and size.
        $carryover = array_values(array_filter(array_map('intval', $tracker->carryover ?? [])));
        if ($carryover !== []) {
            $posts = $armFor()
                ->whereIn('messages.id', $carryover)
                ->limit(self::DIGEST_LOAD_CAP)
                ->get()
                ->concat($posts);
        }

        // The posts the gate held back from an earlier digest. Each is offered again here and
        // goes through the same gate: one the reach now covers comes back unflagged and is sent
        // like any other post; one it does not cover comes back flagged and stays held until it
        // is too old (HELD_BACK_MAX_AGE_DAYS). A post that has gone (outcome, deleted, no longer
        // approved) is not returned live and drops out of the list.
        $heldBack = array_values(array_filter(array_map('intval', $tracker->held_back ?? [])));
        if ($heldBack !== []) {
            $posts = $armFor()
                ->whereIn('messages.id', $heldBack)
                ->limit(self::DIGEST_LOAD_CAP)
                ->get()
                // Age is judged here, not in SQL: a range on arrival beside the id list would
                // let the planner pick the group index for this arm.
                ->filter(fn ($post) => $post->arrival !== null
                    && \Illuminate\Support\Carbon::parse($post->arrival) >= now()->subDays(self::HELD_BACK_MAX_AGE_DAYS))
                ->concat($posts);
        }

        // De-duplicate on the (msgid, groupid) PAIR. A carried post whose arrival is also
        // inside the window satisfies both arms and comes back from both - 234 rows of 1,921
        // in the production sample. It must NOT be collapsed by msgid alone: this query
        // deliberately returns one row per copy of a cross-posted item, and deduplicatePosts()
        // downstream needs all of them to pick the representative copy.
        $rows = $posts
            ->unique(fn ($post) => (int) $post->id . ':' . (int) $post->groupid)
            ->sortBy('arrival')
            ->take(self::DIGEST_LOAD_CAP)
            ->values();

        if ($rows->isEmpty()) {
            // Skipped ahead and nothing arrived in the last day: move the cursor to the start of
            // that day, or it stays behind and every run reads the full window again.
            return $skipFrom === null ? $none : [
                'posts' => collect(),
                'held' => [],
                'examined' => ['id' => $tracker->lastmsgid, 'arrival' => $skipFrom],
            ];
        }

        // The cursor goes to the newest row examined, held back or not. Anything held back that
        // it passes is kept, newest first and no more than HELD_BACK_MAX, so it is offered again
        // rather than lost. A held-back post is kept only while it is live and young.
        $last = $rows->last();
        $examined = ['id' => (int) $last->id, 'arrival' => $last->arrival];
        $cutoff = now()->subDays(self::HELD_BACK_MAX_AGE_DAYS);
        $held = $rows
            ->filter(fn ($post) => (int) $post->reach_held_back === 1
                && !$post->has_outcome
                && $post->arrival !== null
                && \Illuminate\Support\Carbon::parse($post->arrival) >= $cutoff)
            ->pluck('id')
            ->map(fn ($id) => (int) $id)
            ->unique()
            ->values()
            ->take(-self::HELD_BACK_MAX)
            ->all();

        return [
            'posts' => $rows
                ->filter(fn ($post) => (int) $post->reach_held_back !== 1)
                ->values()
                ->load($this->digestPostEagerLoads()),
            'held' => $held,
            'examined' => $examined,
        ];
    }

    /**
     * Open pinned posts (paid bulk-offer clearances) on any of the recipient's approved groups,
     * to be force-included at the TOP of their daily digest.
     *
     * "Open" mirrors getPostsForUser: Approved on the group, not deleted, an Offer/Wanted, and
     * with NO outcome (Taken/Received/Withdrawn/Expired). Deliberately NOT window-limited and NOT
     * reach-gated, so a pinned post recurs in every daily digest until it closes.
     *
     * @return Collection of Message (each with ->groupid, ->arrival, and has_outcome/has_success=0)
     */
    private function getPinnedOpenPostsForUser(User $user, string $mode = self::MODE_DAILY): Collection
    {
        // Only communities on this digest's cadence: one set to no emails sends nothing, and an
        // immediate one is already mailed per post.
        $groupIds = collect($this->digestGroupIdsForUser($user, $mode));

        if ($groupIds->isEmpty()) {
            return collect();
        }

        // views/replies: correlated aggregate subqueries via selectSub() with the
        // sub-builder's ->aggregate set directly (see getPostsForUser() above for the
        // full explanation). "views" drops the SQL COALESCE(...,0) because its one
        // consumer, (int) ($post->views ?? 0), already treats a NULL SUM as 0.
        $subViews = DB::table('messages_likes as ml')
            ->whereColumn('ml.msgid', 'messages.id')
            ->where('ml.type', 'View');
        $subViews->aggregate = ['function' => 'sum', 'columns' => ['ml.count']];

        $subReplies = DB::table('chat_messages as cm')
            ->whereColumn('cm.refmsgid', 'messages.id')
            ->where('cm.type', 'Interested')
            ->where('cm.reviewrejected', 0)
            ->where('cm.reviewrequired', 0);
        $subReplies->aggregate = ['function' => 'count', 'columns' => ['*']];

        $posts = Message::select('messages.*', 'messages_groups.groupid', 'messages_groups.arrival')
            ->selectSub($subViews, 'views')
            ->selectSub($subReplies, 'replies')
            ->join('messages_groups', 'messages.id', '=', 'messages_groups.msgid')
            ->join('messages_pinned', 'messages_pinned.msgid', '=', 'messages.id')
            ->whereIn('messages_groups.groupid', $groupIds)
            ->where('messages_groups.collection', MessageGroup::COLLECTION_APPROVED)
            ->where('messages_groups.deleted', 0)
            ->whereNull('messages.deleted')
            ->whereIn('messages.type', [Message::TYPE_OFFER, Message::TYPE_WANTED])
            ->whereNotExists(function ($q) {
                $q->from('messages_outcomes')
                    ->whereColumn('messages_outcomes.msgid', 'messages.id');
            })
            ->orderBy('messages_groups.arrival', 'desc')
            ->with($this->digestPostEagerLoads())
            ->get();

        // Live posts only (the whereNotExists above already enforces that): has_outcome/
        // has_success are constant 0 — the caller treats these as available, matching the
        // flags getPostsForUser computes. Set in PHP rather than a literal SQL "0 AS ..."
        // select, since the value never varies per row.
        $posts->each(function ($post) {
            $post->has_outcome = 0;
            $post->has_success = 0;
        });

        return $posts;
    }

    /**
     * The SQL-level counterpart of resolveUserLatLng() below: a resolved-point CASE pair
     * for use directly in a query (SELECT list and/or a spatial WHERE test), for the two
     * call sites (mailNewlyReachedForPost, mailPostToUsers) that need the point INSIDE a
     * query rather than resolved in PHP per-row. Same "mylocation else lastlocation" order,
     * and same all-or-nothing rule: $settingsColumn's mylocation is only used when BOTH lat
     * AND lng are present in it, otherwise both fall back to the joined location columns
     * together — never mixing a JSON lat with a joined-table lng.
     *
     * Verified against MySQL 8 to render byte-identical SQL to (and match row-for-row the
     * output of) the CASE/JSON_EXTRACT/CAST construct these call sites used to hand-write as
     * raw SQL, including its edge case: a `mylocation.lat` that is JSON null (present as a
     * key, but null) is NOT SQL NULL, so `JSON_EXTRACT(...) IS NOT NULL` is true for it and
     * CAST(JSON null AS DECIMAL) yields 0 rather than falling back to the joined column — a
     * pre-existing quirk of the original construct, preserved here rather than fixed.
     *
     * A TN member's mylocation is ignored (tnuserid must be NULL), as User::chosenLatLng does.
     *
     * @return array{0: CaseWhen, 1: CaseWhen} [resolvedLatExpression, resolvedLngExpression]
     */
    private function resolvedLatLngCase(string $settingsColumn, string $tnuseridColumn, string $fallbackLatColumn, string $fallbackLngColumn): array
    {
        $mylocationLat = new JsonExtract($settingsColumn, Value::of('$.mylocation.lat'));
        $mylocationLng = new JsonExtract($settingsColumn, Value::of('$.mylocation.lng'));

        $bothPresent = Logical::and(
            new IsNull($mylocationLat, not: true),
            new IsNull($mylocationLng, not: true),
            new IsNull($tnuseridColumn),
        );

        $lat = (new CaseWhen())
            ->when($bothPresent)
            ->then(new CastAs($mylocationLat, 'DECIMAL', 10, 6))
            ->otherwise($fallbackLatColumn);

        $lng = (new CaseWhen())
            ->when($bothPresent)
            ->then(new CastAs($mylocationLng, 'DECIMAL', 10, 6))
            ->otherwise($fallbackLngColumn);

        return [$lat, $lng];
    }

    /**
     * Resolve a member's point as settings.mylocation (both coords) else their lastlocation —
     * the same order the immediate-mail recipient query uses, so the digest, the push and the
     * immediate path all agree on where a member is. Returns [lat, lng] or null if unknown.
     * A TN member's mylocation is ignored (User::chosenLatLng).
     *
     * @return array{0:float,1:float}|null
     */
    private function resolveUserLatLng(User $user): ?array
    {
        $chosen = User::chosenLatLng($user->settings, $user->tnuserid);
        if ($chosen) {
            return $chosen;
        }

        if ($user->lastlocation) {
            $loc = DB::table('locations')->where('id', $user->lastlocation)->first(['lat', 'lng']);
            if ($loc && $loc->lat !== null && $loc->lng !== null) {
                return [(float) $loc->lat, (float) $loc->lng];
            }
        }

        return null;
    }

    /**
     * Whether a candidate post passes the recipient's distance preference
     * (settings.browseMaxDistance) — the single choke point all three
     * member-notification pipelines call (daily digest, immediate cursor,
     * reach-mail). True = keep (spool/include this post for this recipient);
     * false = filter out. See DistancePreferenceFilter and the design doc
     * docs/superpowers/specs/2026-07-01-distance-preference-email-filtering-design.md.
     *
     * Fail-open (returns true, i.e. no filtering) when: the feature's
     * kill-switch is off (freegle.ripple.distance_filter.enabled), the
     * recipient's or post's location can't be resolved, the post is the
     * recipient's own, or the recipient's setting is absent/sentinel
     * (the overwhelming majority — checked via maxDistanceMiles() before any
     * haversine is computed, so that fast path costs nothing extra).
     *
     * @param array{0:float,1:float}|null $recipientLatLng Recipient's resolved point.
     * @param mixed $lat Post/message latitude (numeric or null).
     * @param mixed $lng Post/message longitude (numeric or null).
     */
    /**
     * Narrow a post collection to the ones inside the member's distance preference.
     *
     * Public and shared because the daily EMAIL digest and the daily-posts PUSH must answer
     * "is this near enough for this member" identically. They previously did not: the email
     * applied this filter and the push, which calls getPostsForUser directly, did not - so a
     * member's own distance setting hid a post from their inbox while it still arrived on
     * their phone.
     *
     * $latlng may be passed when the caller has already resolved it (the digest does, for
     * scoring), otherwise it is resolved here.
     *
     * @param  \Illuminate\Support\Collection  $posts
     * @return \Illuminate\Support\Collection
     */
    public function filterByDistancePreference($posts, User $user, ?array $latlng = null)
    {
        $latlng ??= $this->resolveUserLatLng($user);

        // With a drive-minutes budget in play, resolve every candidate's drive
        // time in ONE routing call up front — the per-post gate then reads the
        // answers from the service's memo instead of paying an HTTP round trip
        // per post. Only worth doing when the budget can actually apply (a
        // limited miles slider AND a minutes budget, same as the gate).
        $filter = app(DistancePreferenceFilter::class);
        if ($latlng !== null
            && config('freegle.ripple.distance_filter.enabled', true)
            && $filter->maxDistanceMiles($user) < DistancePreferenceFilter::DISTANCE_UNLIMITED
            && $filter->maxMinutes($user) > 0) {
            $targets = [];
            foreach ($posts as $p) {
                if ($p->lat !== null && $p->lng !== null) {
                    $targets[] = [(float) $p->lat, (float) $p->lng];
                }
            }
            if ($targets !== []) {
                $this->driveMinutes()->prefetch($latlng[0], $latlng[1], $targets);
            }
        }

        $this->primeAuthorMaxMiles(collect($posts)->map(fn ($p) => $p->fromuser));

        return $posts->filter(fn ($p) => $this->passesDistancePreference(
            $latlng,
            $p->lat,
            $p->lng,
            $user,
            (int) $p->fromuser === (int) $user->id,
            $this->authorMaxMiles((int) $p->fromuser)
        ))->values();
    }

    private function passesDistancePreference(?array $recipientLatLng, $lat, $lng, User $user, bool $isOwnPost, ?float $authorMaxMiles = null): bool
    {
        if ($isOwnPost) {
            return true;
        }

        if (!config('freegle.ripple.distance_filter.enabled', true)) {
            return true;
        }

        if ($recipientLatLng === null || $lat === null || $lng === null) {
            // Fail open: matches the existing reach-gate/scorer precedent of
            // "skip when we can't resolve — no regression for locationless members".
            return true;
        }

        $filter = app(DistancePreferenceFilter::class);
        // INBOUND cap: the recipient only wants posts within their chosen distance —
        // measured in drive MINUTES when they have a budget and the routing engine
        // answers, crow miles otherwise, exactly the site's rule (roadMinuteVerdict /
        // countWithinBudget), so a member's email and browse page can never disagree
        // about the same post.
        // OUTBOUND cap: the post author only wants their post shown to people within
        // their chosen distance of it (the same setting, read from the author). Still
        // crow miles, deliberately: apiv2's AuthorReachCapWhere is crow-miles SQL, and
        // the two outbound surfaces must move together or not at all.
        $recipientMax = $filter->maxDistanceMiles($user);
        $authorMax = $authorMaxMiles ?? (float) DistancePreferenceFilter::DISTANCE_UNLIMITED;
        if ($recipientMax >= DistancePreferenceFilter::DISTANCE_UNLIMITED
            && $authorMax >= DistancePreferenceFilter::DISTANCE_UNLIMITED) {
            // Fast path: neither side limits distance, the majority case. No haversine needed.
            return true;
        }

        $distanceMiles = $filter->distanceMiles(
            $recipientLatLng[0],
            $recipientLatLng[1],
            (float) $lat,
            (float) $lng
        );

        $driveMinutes = null;
        $recipientMaxMinutes = 0.0;
        if ($recipientMax < DistancePreferenceFilter::DISTANCE_UNLIMITED) {
            $recipientMaxMinutes = $filter->maxMinutes($user);
            if ($recipientMaxMinutes > 0) {
                // Memo-served after filterByDistancePreference's prefetch; the
                // immediate pipelines (one post at a time) pay one single-target
                // call per new (recipient, post) pair. Null on any failure —
                // the crow rule below takes over, which is the old behaviour.
                $driveMinutes = $this->driveMinutes()->minutesBetween(
                    $recipientLatLng[0],
                    $recipientLatLng[1],
                    (float) $lat,
                    (float) $lng
                );
            }
        }

        return $filter->passesInbound($distanceMiles, $driveMinutes, $recipientMax, $recipientMaxMinutes, false)
            && $filter->passes($distanceMiles, $authorMax, false);
    }

    /**
     * The per-run drive-minutes client. A property, not app(), so its memo
     * spans every (recipient, post) pair of the run.
     */
    private ?\App\Services\Ripple\DriveMinutesService $driveMinutesService = null;

    private function driveMinutes(): \App\Services\Ripple\DriveMinutesService
    {
        return $this->driveMinutesService ??= new \App\Services\Ripple\DriveMinutesService();
    }

    /**
     * The post author's OUTBOUND distance cap in miles (settings.browseMaxDistance),
     * memoised per author id so repeated posts by the same freegler — across
     * recipients and groups within a run — cost a single lookup. Absent author or
     * absent/sentinel setting resolves to DISTANCE_UNLIMITED (no outbound cap).
     *
     * Uses authorMaxDistanceMiles, NOT maxDistanceMiles: the latter falls back to the
     * member's density band default, which describes how far THEY would travel to collect
     * and must never become a cap on how far their own posts may go.
     */
    private array $authorMaxMilesCache = [];

    private function authorMaxMiles(int $fromuser): float
    {
        if (!array_key_exists($fromuser, $this->authorMaxMilesCache)) {
            $author = User::select('id', 'settings')->find($fromuser);
            $this->authorMaxMilesCache[$fromuser] = $author
                ? app(DistancePreferenceFilter::class)->authorMaxDistanceMiles($author)
                : (float) DistancePreferenceFilter::DISTANCE_UNLIMITED;
        }

        return $this->authorMaxMilesCache[$fromuser];
    }

    /**
     * Fill the authorMaxMiles() memo for every author given with one query, so a digest
     * with many posts by different people does not look each author up separately.
     *
     * @param iterable<int|string|null> $fromusers
     */
    private function primeAuthorMaxMiles(iterable $fromusers): void
    {
        $missing = [];
        foreach ($fromusers as $fromuser) {
            $fromuser = (int) $fromuser;
            if (!array_key_exists($fromuser, $this->authorMaxMilesCache)) {
                $missing[$fromuser] = true;
            }
        }

        if ($missing === []) {
            return;
        }

        $filter = app(DistancePreferenceFilter::class);
        $authors = User::select('id', 'settings')->whereIn('id', array_keys($missing))->get()->keyBy('id');
        foreach (array_keys($missing) as $fromuser) {
            $author = $authors->get($fromuser);
            $this->authorMaxMilesCache[$fromuser] = $author
                ? $filter->authorMaxDistanceMiles($author)
                : (float) DistancePreferenceFilter::DISTANCE_UNLIMITED;
        }
    }

    /**
     * The post's reach extent in metres: the greatest great-circle distance from
     * the post origin (rippling_reach.lat/lng) to any vertex of its reach polygon.
     * Used as the closeness denominator in the digest score.
     *
     * rippling_reach.polygon stores lng/lat DEGREES (tagged SRID 3857 by Freegle
     * convention — the coordinates are WGS84 degrees, not projected metres), so we
     * parse the WKT ring and measure each vertex against the origin with haversine
     * to get true metres. The recipient->post distance (see scoreAndSortAvailable)
     * is measured the same way, so close = 1 - dist/reach is a consistent
     * true-metre ratio and the configured default (~30km) is meaningful.
     *
     * Posts with no rippling_reach row (rippling dark, or backlog posts arriving
     * before the go-live cutoff) fall back to the configured default. Cached per
     * run because many recipients share the same posts.
     */
    private function reachRadiusMetres(int $msgid): float
    {
        if (array_key_exists($msgid, $this->reachRadiusCache)) {
            return $this->reachRadiusCache[$msgid];
        }

        $default = (float) config('freegle.ripple.score.default_reach_metres', 30000);

        $row = DB::selectOne(
            'SELECT rr.lng AS ox, rr.lat AS oy,
                    ST_AsText(ST_Envelope(rr.outer_bound)) AS outer_env
               FROM rippling_reach rr WHERE rr.msgid = ?',
            [$msgid]
        );

        return $this->reachRadiusCache[$msgid] = $this->reachRadiusFromRow($row, $default);
    }

    /**
     * One row's reach radius: the OUTER BOUND envelope's furthest corner
     * from the origin - the column every writer keeps refreshed - else the
     * configured default.
     */
    private function reachRadiusFromRow(?object $row, float $default): float
    {
        if (!$row) {
            return $default;
        }
        if (!empty($row->outer_env) && preg_match_all('/(-?\d+\.?\d*) (-?\d+\.?\d*)/', (string) $row->outer_env, $m, PREG_SET_ORDER)) {
            $best = 0.0;
            foreach ($m as $pt) {
                $d = $this->haversineMetres((float) $row->oy, (float) $row->ox, (float) $pt[2], (float) $pt[1]);
                if ($d > $best) {
                    $best = $d;
                }
            }
            if ($best > 0) {
                return $best;
            }
        }

        return $default;
    }



    /**
     * Prime {@see $reachRadiusCache} for a whole batch of posts in a SINGLE query.
     *
     * scoreAndSortAvailable() scores every candidate post for a recipient, and each
     * post needs its reach radius. Fetching them one msgid at a time (the fallback in
     * reachRadiusMetres) is one remote-DB round-trip per post — ~100+ round-trips for
     * one recipient, and the daily digest is DB-round-trip-bound, so that dominated
     * throughput. This collapses the uncached msgids into one IN(...) lookup. msgids
     * with no rippling_reach row are cached to the default so they are never re-queried.
     */
    private function primeReachRadiusCache(Collection $posts): void
    {
        $default = (float) config('freegle.ripple.score.default_reach_metres', 30000);

        $ids = [];
        foreach ($posts as $post) {
            $mid = (int) $post->id;
            if (!array_key_exists($mid, $this->reachRadiusCache)) {
                $ids[$mid] = true;
            }
        }
        if (empty($ids)) {
            return;
        }
        $ids = array_keys($ids);

        foreach (array_chunk($ids, 500) as $chunk) {
            $rows = DB::table('rippling_reach')
                ->select('msgid', 'lng as ox', 'lat as oy')
                ->addSelect(DB::raw('ST_AsText(ST_Envelope(outer_bound)) AS outer_env'))
                ->whereIn('msgid', $chunk)
                ->get()
                ->all();
            foreach ($rows as $row) {
                $this->reachRadiusCache[(int) $row->msgid] = $this->reachRadiusFromRow($row, $default);
            }
        }

        // Any requested msgid with no rippling_reach row (rippling dark, or backlog
        // posts before go-live): cache the default so it isn't re-queried per recipient.
        foreach ($ids as $mid) {
            if (!array_key_exists($mid, $this->reachRadiusCache)) {
                $this->reachRadiusCache[$mid] = $default;
            }
        }
    }

    /**
     * Score the available (live) posts with the rippling digest-preview algorithm
     * and return them ordered by score descending. See DigestPostScorer for the
     * formula and the haversine/drive-time performance approximation.
     *
     * When the recipient's location is unknown we cannot compute closeness, so we
     * leave the posts in their incoming (arrival) order — fail open, no regression.
     */
    private function scoreAndSortAvailable(Collection $posts, ?array $latlng): Collection
    {
        if ($latlng === null || $posts->count() < 2) {
            return $posts->values();
        }

        $scorer = app(DigestPostScorer::class);
        $weights = (array) config('freegle.ripple.score.weights');
        $env = [
            'window_hours' => (float) config('freegle.ripple.score.window_hours', 24),
            'budget_decay' => (float) config('freegle.ripple.score.budget_decay', 25),
            // The reference close term's horizon - the same tuned knob the
            // /rippling digest preview defaults to (RIPPLE_MAX_MINUTES).
            'max_minutes' => (float) config('freegle.ripple.score.max_minutes', config('freegle.ripple.max_minutes', 30)),
        ];

        // Load every candidate post's reach radius in ONE query rather than one
        // round-trip per post (the daily digest is DB-round-trip-bound).
        $this->primeReachRadiusCache($posts);

        // Drive minutes for every candidate in ONE routing call. Scoring runs
        // before the distance filter, so this prefetch also warms the memo the
        // filter reads - the run pays one call per recipient for both.
        $targets = [];
        foreach ($posts as $p) {
            if ($p->lat !== null && $p->lng !== null) {
                $targets[] = [(float) $p->lat, (float) $p->lng];
            }
        }
        if ($targets !== []) {
            $this->driveMinutes()->prefetch($latlng[0], $latlng[1], $targets);
        }

        $now = now();
        foreach ($posts as $post) {
            $reach = $this->reachRadiusMetres((int) $post->id);
            // Post origin: messages.lat/lng (already on the row via messages.* select).
            // Great-circle metres recipient -> post, the same unit as the reach radius.
            $dist = $this->haversineMetres(
                $latlng[0],
                $latlng[1],
                (float) $post->lat,
                (float) $post->lng
            );
            $arrival = $post->arrival instanceof \DateTimeInterface
                ? $post->arrival
                : \Illuminate\Support\Carbon::parse($post->arrival);
            $ageH = max(0.0, $now->floatDiffInHours($arrival));
            // Memo hit from the prefetch above; null (crow fallback in the
            // scorer) when the engine had no answer for this post.
            $driveMinutes = ($post->lat !== null && $post->lng !== null)
                ? $this->driveMinutes()->minutesBetween($latlng[0], $latlng[1], (float) $post->lat, (float) $post->lng)
                : null;
            $s = $scorer->score(
                $dist,
                $reach,
                $ageH,
                (int) ($post->views ?? 0),
                (int) ($post->replies ?? 0),
                false, // anchor/home-group not yet implemented; see /rippling (digest_simulator.go homeGroups). Default weight 0.
                $weights,
                $env,
                $driveMinutes
            );
            // Sink posts the recipient has already had a chance to see (in-app view
            // or an opened/clicked digest) so the digest leads with fresh posts.
            $score = (float) $s['total'];
            if (! empty($post->seen_by_user)) {
                $score *= (float) config('freegle.digest.seen_penalty', 0.15);
            }
            $post->_score = $score;
            $post->_dist = $dist;
        }

        // Pin the two posts nearest the recipient to the top, then the rest by score.
        // Reduces "I keep seeing posts far away" complaints while keeping the scored
        // order for everything below the top two.
        return $this->pinClosestTwo($posts->sortByDesc('_score')->values());
    }

    /**
     * Move the two nearest posts (smallest recipient->post distance) to the front,
     * nearest first, preserving the scored order of the rest. Each post must carry
     * the _dist set in scoreAndSortAvailable. No-op for two or fewer posts.
     */
    private function pinClosestTwo(Collection $sorted): Collection
    {
        if ($sorted->count() <= 2) {
            return $sorted;
        }
        // Pin only among posts the recipient hasn't already seen, so a nearby
        // already-seen post isn't forced back to the very top.
        $closest = $sorted->filter(fn ($p) => empty($p->seen_by_user))
            ->sortBy('_dist')->take(2)->values();
        $closestIds = $closest->pluck('id')->all();
        $rest = $sorted->reject(fn ($p) => in_array($p->id, $closestIds, true))->values();
        return $closest->concat($rest)->values();
    }

    /**
     * New posts first, then the ones a previous digest could not fit, each keeping its
     * scored order within its half.
     *
     * A carried post is older than the cursor by construction, so when the score is free to
     * interleave it the member gets a digest that opens with last week's dates - the exact
     * complaint the daily roll-up exists to avoid. Sinking the carried half means they fill
     * whatever room DIGEST_POST_CAP has left after the new posts and no more.
     *
     * The trade is deliberate: a member whose genuine daily volume is already over the cap
     * has no room left, so their carried posts wait until a quiet day or age out. That is
     * better than showing them stale posts in place of today's.
     */
    private function newPostsFirst(Collection $posts, UserDigest $tracker): Collection
    {
        // Posts held back by the reach gate and now admitted are older than the cursor too.
        $carried = array_flip(array_map('intval', array_merge(
            $tracker->carryover ?? [],
            $tracker->held_back ?? []
        )));

        if ($carried === []) {
            return $posts;
        }

        [$old, $new] = $posts->partition(fn ($p) => isset($carried[(int) $p->id]));

        return $new->concat($old)->values();
    }

    /**
     * Which of the posts the cap left out are worth offering again: the msgids stored on
     * users_digests.carryover and re-admitted to the window by getPostsForUser().
     *
     * Two kinds are dropped rather than carried:
     *
     *  - Posts the member has ALREADY SEEN (in-app view, or an opened/clicked digest).
     *    scoreAndSortAvailable multiplies those by freegle.digest.seen_penalty, so they
     *    cannot win a slot against anything unseen; carrying them only spends the member's
     *    DIGEST_LOAD_CAP window on posts that will never be shown, and since carried posts
     *    are older than the cursor they spend it at the FRONT of the window, where they
     *    displace genuinely new ones.
     *  - Posts older than CARRYOVER_MAX_AGE_DAYS. Nothing else ever removes an id from this
     *    list except the post getting an outcome or being deleted, so without an age bound
     *    a busy member accumulates a permanent block of old posts.
     *
     * What survives both is then capped at DIGEST_POST_CAP, keeping the head of the list.
     * The age bound alone does not bound the SIZE - a member posting-rich enough to drop
     * hundreds fills the list with three days of RECENT posts (measured: the bound trims the
     * mean by a fifth and the worst case by nine) - and size is what costs them, because the
     * window query is oldest-first under DIGEST_LOAD_CAP, so every carried id is a slot a new
     * post does not get and the member's cursor falls further behind. One digest's worth is
     * also the most that could ever be shown, and droppedPostIds() is in the digest's own
     * priority order, so the head is the part with a real chance.
     *
     * A card with no arrival is not carried: pinned clearances are force-included every day
     * regardless of the cursor (getPinnedOpenPostsForUser), so carrying one is pointless.
     *
     * @param int[] $droppedIds msgids the email could not fit - UnifiedDigest::droppedPostIds()
     * @param Collection $cards the cards the digest was built from ($card['message'] per card)
     * @return int[]
     */
    private function carryoverFrom(array $droppedIds, Collection $cards): array
    {
        if ($droppedIds === []) {
            return [];
        }

        $cutoff = now()->subDays(self::CARRYOVER_MAX_AGE_DAYS);
        $byId = $cards->keyBy(fn ($c) => (int) $c['message']->id);

        $keep = array_filter($droppedIds, function ($id) use ($byId, $cutoff) {
            $card = $byId->get((int) $id);
            $post = $card['message'] ?? null;

            if (!$post || !empty($post->seen_by_user) || empty($post->arrival)) {
                return false;
            }

            $arrival = $post->arrival instanceof \DateTimeInterface
                ? $post->arrival
                : \Illuminate\Support\Carbon::parse($post->arrival);

            return $arrival >= $cutoff;
        });

        return array_slice(array_values($keep), 0, DigestStyle::DIGEST_POST_CAP);
    }

    /**
     * Great-circle distance in metres between two (lat,lng) points in degrees.
     * Used for both the recipient->post distance and the post reach radius, so the
     * close = 1 - dist/reach ratio is a consistent true-metre ratio.
     */
    private function haversineMetres(float $lat1, float $lng1, float $lat2, float $lng2): float
    {
        $r = 6371000.0; // mean Earth radius (metres)
        $dLat = deg2rad($lat2 - $lat1);
        $dLng = deg2rad($lng2 - $lng1);
        $a = sin($dLat / 2) ** 2
            + cos(deg2rad($lat1)) * cos(deg2rad($lat2)) * sin($dLng / 2) ** 2;

        return $r * 2 * atan2(sqrt($a), sqrt(1 - $a));
    }

    /**
     * Deduplicate posts that are cross-posted to multiple groups.
     *
     * Two posts are considered duplicates when ALL of the following match:
     * - Same fromuser
     * - Same item name (from subject)
     * - Same location
     * - Same body, OR the same tnpostid (a definitive match for TN cross-posts)
     *
     * There is no time rule here: the window is whatever the caller passed, which for a digest
     * is the digest's own window. The per-message paths, which have no such window of their
     * own, get one from itemSiblingMsgids() (ITEM_DEDUP_DAYS).
     *
     * @param Collection $posts
     * @return Collection Collection of deduplicated posts with 'groups' array
     */
    public function deduplicatePosts(Collection $posts): Collection
    {
        $deduplicated = collect();
        // key => LIST of entry indices sharing that dedup key. A single key can hold several
        // distinct-body items (e.g. the same poster reposts one item with slightly reworded body,
        // or posts two genuinely different things at one location under the same subject), so we
        // must keep every distinct-body representative — not just the first. Keying on only the
        // first meant the SECOND item's cross-post/ripple copies kept failing bodiesMatch against
        // the wrong representative and each got pushed as its own card, so a reposted item that
        // rippled into N groups showed N times in the digest (Discourse #9850: linda_rowlands' bed
        // 10x — one repost collapsed, the reworded repost's 10 rippled copies did not).
        $processed = [];

        foreach ($posts as $post) {
            $key = $this->getDeduplicationKey($post);
            $merged = false;

            // Merge into the first same-key representative whose body matches (true duplicate,
            // incl. every cross-post/ripple copy of the same message). bodiesMatch still keeps two
            // genuinely different items sharing a subject+location apart.
            foreach ($processed[$key] ?? [] as $existingIndex) {
                $existing = $deduplicated[$existingIndex];
                if ($this->bodiesMatch($existing['message'], $post)) {
                    $existing['postedToGroups'][] = $post->groupid;
                    $deduplicated[$existingIndex] = $existing;
                    $merged = true;
                    break;
                }
            }

            if (!$merged) {
                // No body-matching representative yet — a new distinct post. Register it under the
                // key so its OWN later copies collapse into it (the fix: previously only the very
                // first post per key was ever a merge target).
                $index = $deduplicated->count();
                $deduplicated->push([
                    'message' => $post,
                    'postedToGroups' => [$post->groupid],
                ]);
                $processed[$key][] = $index;
            }
        }

        return $deduplicated;
    }

    /**
     * How far back to look for other copies of an item when deciding whether a member has
     * already had their immediate mail about it. The duplicates this catches are copies of one
     * item - a hand cross-post, an unmerged TrashNothing copy, a repost a day or two later -
     * and they all land close together. Past this a member re-offering the same thing is news
     * again, and gets a fresh mail.
     */
    public const ITEM_DEDUP_DAYS = 7;

    /**
     * Ceiling on the copies considered in one lookup. Far above any real posting rate, so it
     * only ever bites on a runaway poster, and when it does the cost is a duplicate mail
     * slipping through - never a post going unmailed.
     */
    public const ITEM_DEDUP_CANDIDATE_CAP = 2000;

    /**
     * Group message ids by ITEM, the way the daily digest groups cards.
     *
     * The immediate paths mail one message at a time, so on their own they mail once per COPY:
     * a member in two groups a poster hand-cross-posted to, or holding an unmerged
     * TrashNothing set, gets the same thing twice within minutes. The daily digest already
     * collapses copies (deduplicatePosts); this exposes the same decision to the per-message
     * paths, reusing getDeduplicationKey() and bodiesMatch() rather than restating them, so the
     * two can never drift.
     *
     * @param int[] $msgids
     * @return array<int,int[]> msgid => the msgids that are the same item, including itself
     */
    public function itemSiblingMsgids(array $msgids): array
    {
        $msgids = array_values(array_unique(array_map('intval', $msgids)));
        if (empty($msgids)) {
            return [];
        }

        // Answer from the per-run memo where we can. This matters most for the daily digest,
        // which asks about the same posts once per member of a group. Safe against a copy
        // appearing mid-run: the copy is a new id, so it gets its own lookup, and that lookup
        // sees the earlier post.
        $wanted = array_values(array_filter($msgids, fn ($id) => !isset($this->itemSiblingMemo[$id])));

        if (!empty($wanted)) {
            $this->lookUpItemSiblings($wanted);
        }

        $siblings = [];
        foreach ($msgids as $id) {
            $siblings[$id] = $this->itemSiblingMemo[$id] ?? [$id];
        }

        return $siblings;
    }

    /**
     * Do the lookup for msgids the memo does not hold yet, and memo the answers.
     *
     * @param int[] $msgids
     */
    private function lookUpItemSiblings(array $msgids): void
    {
        foreach ($msgids as $id) {
            $this->itemSiblingMemo[$id] = [$id];
        }

        $cols = ['id', 'fromuser', 'subject', 'textbody', 'tnpostid', 'locationid'];
        $targets = Message::whereIn('id', $msgids)->whereNotNull('subject')->get($cols);
        $posters = $targets->pluck('fromuser')->filter()->unique()->values()->all();
        if (empty($posters)) {
            return;
        }

        // Same poster, same place, recent, and the same kinds of post the immediate paths mail.
        // The (fromuser, arrival, type) index serves this directly, and the location narrowing
        // is free: it is part of the dedup key, so a copy from anywhere else could never match.
        $locations = $targets->pluck('locationid')->unique();
        $candidates = Message::whereIn('fromuser', $posters)
            ->where('arrival', '>=', now()->subDays(self::ITEM_DEDUP_DAYS))
            ->whereNull('deleted')
            ->whereNotNull('subject')
            ->whereIn('type', [Message::TYPE_OFFER, Message::TYPE_WANTED])
            ->where(function ($q) use ($locations) {
                $known = $locations->reject(fn ($v) => $v === null)->values()->all();
                if (!empty($known)) {
                    $q->orWhereIn('locationid', $known);
                }
                if ($locations->contains(null)) {
                    $q->orWhereNull('locationid');
                }
            })
            ->orderByDesc('arrival')
            ->limit(self::ITEM_DEDUP_CANDIDATE_CAP)
            ->get($cols);

        if ($candidates->count() >= self::ITEM_DEDUP_CANDIDATE_CAP) {
            // Newest first, and copies sit next to their originals in time, so a truncated
            // lookup still finds the copies that matter. Worth knowing about all the same: it
            // means someone is posting at a rate nobody anticipated.
            Log::warning('UnifiedDigestService: item dedup candidate cap hit', [
                'posters' => count($posters),
                'cap' => self::ITEM_DEDUP_CANDIDATE_CAP,
            ]);
        }

        // Bucket by dedup key once, so each message is a hash lookup rather than a scan of
        // every candidate.
        $byKey = [];
        foreach ($candidates as $candidate) {
            $byKey[$this->getDeduplicationKey($candidate)][] = $candidate;
        }

        foreach ($targets as $target) {
            $id = (int) $target->id;
            foreach ($byKey[$this->getDeduplicationKey($target)] ?? [] as $candidate) {
                $candidateId = (int) $candidate->id;
                if ($candidateId !== $id && $this->bodiesMatch($target, $candidate)) {
                    $this->itemSiblingMemo[$id][] = $candidateId;
                }
            }
        }
    }

    /** Per-run memo of msgid => the msgids that are the same item. See itemSiblingMsgids(). */
    private array $itemSiblingMemo = [];

    /**
     * The groups a digest of this mode draws on for this member.
     *
     * Immediate pulls only the member's immediate (-1) groups; daily pulls every group on a
     * periodic cadence (hourly/2h/4h/8h/daily), folding them all into the single daily roll-up.
     * See applyDigestFrequency().
     *
     * @return int[]
     */
    public function digestGroupIdsForUser(User $user, string $mode): array
    {
        $membershipQuery = $user->memberships()
            ->where('collection', Membership::COLLECTION_APPROVED);
        $this->applyDigestFrequency($membershipQuery, $mode);

        return $membershipQuery->pluck('groupid')->map(fn ($v) => (int) $v)->all();
    }

    /**
     * Of these messages, the ones whose item this member has already been sent - an older copy
     * of the same thing, from a run their cursor has already passed.
     *
     * deduplicatePosts() collapses copies that land in ONE digest; this catches the copy that
     * lands in the NEXT one, which is how the same item reached members on four days running
     * (Discourse 9808). The cursor stands in for a record of what was sent, and it is a close
     * stand-in because copies of an item share a poster and a location: the two things that
     * decide whether a post reaches a member at all - it being their own, and their distance
     * slider - therefore treat every copy alike. A copy the cursor has passed is one the member
     * either received or was never going to.
     *
     * @param int[] $msgids
     * @param int[] $groupIds The member's groups for this digest mode.
     * @param \DateTimeInterface|string|null $cursorMsgdate Where their mail got to last time.
     * @return array<int,true> msgid => true for the ones already covered
     */
    public function itemsCoveredBeforeCursor(
        array $msgids,
        \DateTimeInterface|string|null $cursorMsgdate,
        array $groupIds,
        array $notSentMsgids = []
    ): array
    {
        if ($cursorMsgdate === null || empty($msgids) || empty($groupIds)) {
            // No cursor means this is the member's first run: nothing has been covered yet, so
            // suppressing anything here would silently lose them a post.
            return [];
        }

        $siblings = $this->itemSiblingMsgids($msgids);
        $inBatch = array_flip(array_map('intval', $msgids));
        // Copies the cursor passed without sending them (held back by the reach gate) are not
        // evidence that the item went out.
        $notSent = array_flip(array_map('intval', $notSentMsgids));

        $olderCopies = [];
        foreach ($siblings as $msgid => $copies) {
            foreach ($copies as $copy) {
                if ($copy !== $msgid && !isset($inBatch[$copy]) && !isset($notSent[$copy])) {
                    $olderCopies[$copy] = true;
                }
            }
        }

        if (empty($olderCopies)) {
            return [];
        }

        // Only copies on the member's own groups, and only those the cursor has passed.
        $covered = DB::table('messages_groups')
            ->whereIn('msgid', array_keys($olderCopies))
            ->whereIn('groupid', $groupIds)
            ->where('collection', MessageGroup::COLLECTION_APPROVED)
            ->where('deleted', 0)
            ->where('arrival', '<=', $cursorMsgdate)
            ->pluck('msgid')->map(fn ($v) => (int) $v)->flip()->all();

        $alreadyCovered = [];
        foreach ($siblings as $msgid => $copies) {
            foreach ($copies as $copy) {
                if ($copy !== $msgid && isset($covered[$copy])) {
                    $alreadyCovered[$msgid] = true;
                    break;
                }
            }
        }

        return $alreadyCovered;
    }

    /**
     * Drop the deduplicated cards whose item the member has already been sent in an earlier
     * run. Shared by the daily digest and the daily push so the inbox and the phone cannot
     * disagree about what counts as something they have already seen.
     *
     * @param Collection $cards Entries of ['message' => Message, 'postedToGroups' => int[]]
     * @param int[] $keepMsgids Messages never dropped here: carried over because the cap left
     *     them out, so they were not sent whatever a copy behind the cursor suggests.
     * @param int[] $notSentMsgids Messages the cursor passed without sending (held back by the
     *     reach gate): a copy of an item that is one of these does not count as having sent it.
     */
    public function dropCardsAlreadyCovered(
        Collection $cards,
        \DateTimeInterface|string|null $cursorMsgdate,
        array $groupIds,
        array $keepMsgids = [],
        array $notSentMsgids = []
    ): Collection
    {
        if ($cards->isEmpty()) {
            return $cards;
        }

        $covered = $this->itemsCoveredBeforeCursor(
            $cards->map(fn ($card) => (int) $card['message']->id)->all(),
            $cursorMsgdate,
            $groupIds,
            $notSentMsgids
        );

        if (empty($covered)) {
            return $cards;
        }

        $keep = array_flip($keepMsgids);

        return $cards->reject(
            fn ($card) => isset($covered[(int) $card['message']->id]) && !isset($keep[(int) $card['message']->id])
        )->values();
    }

    /**
     * The single id standing for each message's item, so "has this member already had this
     * item?" is one array lookup. Stable across runs for every copy of an item (the lowest
     * msgid in the set), so two copies seen in different runs land on the same entry.
     *
     * @param int[] $msgids
     * @return array<int,int> msgid => item id
     */
    public function itemIdsForMsgids(array $msgids): array
    {
        $items = [];
        foreach ($this->itemSiblingMsgids($msgids) as $msgid => $siblings) {
            $items[$msgid] = min($siblings);
        }

        return $items;
    }

    /**
     * Deduplicate the "came and went" (Taken/Received) posts.
     *
     * The greyed daily came-and-went section renders Message objects, but it
     * must collapse cross-posted items exactly the way the live section does.
     * The previous ->unique('id') only caught the *same* msgid (one message on
     * several groups); it left an item that was cross-posted as separate
     * messages (different msgids, but the same tnpostid or
     * fromuser+subject+location) showing once per group. Reuse deduplicatePosts()
     * so the decision is identical, then take the representative message of each
     * deduplicated group.
     *
     * @param Collection $posts Message objects (each with a ->groupid).
     * @return Collection of Message
     */
    public function deduplicateCompletedPosts(Collection $posts): Collection
    {
        // Resolve groupid -> Group from the loaded ->groups of the input posts so
        // we can reflect the merged cross-post groups back onto each
        // representative — the came-and-went card reads ->groups for its byline.
        $groupModels = [];
        foreach ($posts as $post) {
            if ($post->relationLoaded('groups')) {
                foreach ($post->groups as $group) {
                    $groupModels[$group->id] = $group;
                }
            }
        }

        return $this->deduplicatePosts($posts)->map(function ($deduped) use ($groupModels) {
            $message = $deduped['message'];

            // Show every group the item was posted to — parity with the live
            // section's merged "Posted to: A, B" — by overriding the
            // representative's ->groups with the union deduplicatePosts() built.
            $merged = collect($deduped['postedToGroups'])->unique()
                ->map(fn ($gid) => $groupModels[$gid] ?? null)
                ->filter()
                ->values();
            if ($merged->isNotEmpty()) {
                $message->setRelation('groups', $merged);
            }

            return $message;
        })->values();
    }

    /**
     * Check if two messages have matching body content.
     */
    protected function bodiesMatch(Message $a, Message $b): bool
    {
        // TrashNothing posts with same tnpostid are always duplicates.
        if ($a->tnpostid && $b->tnpostid && $a->tnpostid === $b->tnpostid) {
            return true;
        }

        return $this->normalizeBody($a->textbody) === $this->normalizeBody($b->textbody);
    }

    /**
     * Normalize body text for comparison.
     */
    protected function normalizeBody(?string $body): string
    {
        if ($body === null) {
            return '';
        }

        $normalized = strtolower(trim($body));
        $normalized = preg_replace('/\s+/', ' ', $normalized);

        return substr($normalized, 0, 200);
    }

    /**
     * Generate a deduplication key for a message.
     *
     * @param Message $message
     * @return string
     */
    protected function getDeduplicationKey(Message $message): string
    {
        // Always key on CONTENT (fromuser + normalized subject + location), never
        // tnpostid. A TrashNothing item re-posted / re-crossposted on different days
        // gets a NEW tnpostid each time, so a "tn:{id}" key produced a distinct key
        // per posting and the digest listed the same item once per posting (Neville
        // Reid, Discourse 9808/#233: "Small lamp" 4x, 27 such items in 4 days).
        // (Browse is not the comparison to reach for here: it collapses on msgid and
        // nothing else, so it shows every copy. That asymmetry is deliberate - see
        // docs/developers/reference/trashnothing.md.) bodiesMatch() still
        // treats an equal tnpostid as a definitive duplicate and otherwise compares
        // normalized bodies, so genuine cross-posts (same tnpostid) AND same-item
        // reposts (different tnpostid, same body) both merge, while two different
        // items that merely share subject+location stay separate (bodies differ).
        $normalizedSubject = $this->normalizeSubject($message->subject ?? '');

        return implode('|', [
            $message->fromuser,
            $normalizedSubject,
            $message->locationid ?? 'unknown',
        ]);
    }

    /**
     * Normalize a subject line for comparison.
     * Removes OFFER/WANTED prefix and location suffix.
     *
     * @param string $subject
     * @return string
     */
    protected function normalizeSubject(string $subject): string
    {
        // Remove OFFER/WANTED prefix.
        $normalized = preg_replace('/^(OFFER|WANTED)\s*:\s*/i', '', $subject);

        // Remove location suffix (stuff in parentheses at the end).
        $normalized = preg_replace('/\s*\([^)]+\)\s*$/', '', $normalized);

        // Normalize whitespace.
        $normalized = preg_replace('/\s+/', ' ', trim($normalized));

        return strtolower($normalized);
    }

    /**
     * Whether users_digests.held_back exists yet. Only a yes is remembered: a long-running
     * process that started before the schema change must see the column once it is there.
     */
    protected static function heldBackColumnExists(): bool
    {
        return self::$heldBackColumn = self::$heldBackColumn
            || \Illuminate\Support\Facades\Schema::hasColumn('users_digests', 'held_back');
    }

    protected static bool $heldBackColumn = false;

    /**
     * Update the digest tracker after sending.
     *
     * @param UserDigest $tracker
     * @param Collection $posts
     */
    protected function updateDigestTracker(UserDigest $tracker, Collection $posts, bool $emailWasSent = false, ?array $carryover = null, ?array $heldBack = null): void
    {
        // Posts the digest left out at the post cap: re-offered by getPostsForUser() next
        // run. Null means "leave whatever is stored" (callers that did not examine them).
        $carry = $carryover === null ? [] : ['carryover' => ($carryover === [] ? null : array_values($carryover))];

        // Posts the reach gate held back and the cursor is moving past: stored so the next run
        // offers them again. The list is replaced whole, so a post that was sent, has gone or
        // is too old leaves it. Null means the caller did not examine any.
        //
        // The column is named only once it exists. This update runs after the mail is spooled
        // and is what stamps lastsent, so a batch deployed ahead of the schema change would
        // fail here for every member and send them the digest again on each run.
        $held = [];
        if ($heldBack !== null && self::heldBackColumnExists()) {
            $held = ['held_back' => $heldBack['ids'] === [] ? null : array_values($heldBack['ids'])];
        }

        // The cursor goes to the newest row examined. That is the last post sent, unless the
        // gate held back something newer, in which case it is that: the held ones are in
        // held_back, so passing them loses nothing, and leaving the cursor behind them would
        // fill the window with posts the member cannot be sent.
        $lastPost = $posts->last();
        $examined = $heldBack['examined'] ?? null;
        if ($examined !== null && ($lastPost === null || $lastPost->arrival === null
            || ($examined['arrival'] !== null
                && \Illuminate\Support\Carbon::parse($examined['arrival']) > \Illuminate\Support\Carbon::parse($lastPost->arrival)))) {
            $lastPost = (object) ['id' => $examined['id'], 'arrival' => $examined['arrival']];
        }

        if ($lastPost) {
            // The cursor only ever moves FORWARD. $posts is arrival-ascending, so last() is
            // normally the newest thing examined - but a run whose window had nothing new
            // returns the carryover alone, and those are older than the cursor by
            // construction. Writing that arrival back would re-open a window the member has
            // already been sent: they would be re-offered posts, and the next run would scan
            // days instead of hours. Carried posts are re-offered through the carryover list,
            // which is the mechanism for exactly this - the cursor is not it.
            $advance = $tracker->lastmsgdate === null
                || $lastPost->arrival === null
                || $tracker->lastmsgdate <= $lastPost->arrival;

            // lastsent is the "a digest went out" stamp, so it is written only when posts were
            // sent or considered for sending; a run that examined nothing but held-back posts
            // moves the cursor and the held list and leaves it alone.
            $stamp = ($posts->isNotEmpty() || $emailWasSent) ? ['lastsent' => now()] : [];

            $tracker->update(($advance ? [
                'lastmsgid' => $lastPost->id,
                'lastmsgdate' => $lastPost->arrival,
            ] : []) + $stamp + $carry + $held);
        } elseif ($emailWasSent) {
            // A daily email WAS sent but there are no cursor posts to advance past —
            // the digest contained only a pinned post, which is never part of the
            // cursor set (see the pinned-post block in sendDigest). Stamp lastsent
            // anyway so the once-per-London-day guard skips this user on the next tick.
            // Without this, a pinned-only digest re-sends every minute (incident
            // 2026-07-05: the once-per-day guard never fired, so 67 members received the
            // daily digest up to ~198 times).
            $tracker->update(['lastsent' => now()] + $carry + $held);
        }
    }

    /**
     * Format the "Posted to" text for display.
     *
     * @param array $groupIds
     * @return string
     */
    public function formatPostedTo(array $groupIds): string
    {
        if (count($groupIds) <= 1) {
            return '';
        }

        $groupNames = DB::table('groups')
            ->whereIn('id', $groupIds)
            ->pluck('nameshort');

        return 'Posted to: ' . $groupNames->implode(', ');
    }

    /**
     * Get active sponsors for a user's groups, deduplicated.
     *
     * A sponsor like Essex County Council may sponsor multiple groups in
     * the same area. In a unified digest, we show each sponsor once
     * (the highest-amount entry wins for ordering) rather than repeating
     * them per group.
     *
     * @param User $user
     * @return Collection Deduplicated sponsor records
     */
    public function getSponsorsForUser(User $user, string $mode = self::MODE_DAILY): Collection
    {
        // Only communities on this digest's cadence, as for the posts.
        $groupIds = collect($this->digestGroupIdsForUser($user, $mode));

        if ($groupIds->isEmpty()) {
            return collect();
        }

        // Fetch all active, visible sponsors for the user's groups.
        $sponsors = DB::table('groups_sponsorship')
            ->whereIn('groupid', $groupIds)
            ->where('visible', TRUE)
            ->where('startdate', '<=', now())
            ->where('enddate', '>=', now()->startOfDay())
            ->orderByDesc('amount')
            ->get();

        // Deduplicate by name — same sponsor across multiple groups
        // appears once. Keep the entry with the highest amount (first
        // in the result set due to ORDER BY amount DESC).
        return $sponsors->unique('name')->values();
    }

    /**
     * Active, visible sponsors for a SINGLE group.
     *
     * V1 parity for the immediate digest: an immediate email is about one
     * group's post, so it must carry only that group's sponsors — not the
     * union across every group the recipient belongs to (which is what
     * {@see getSponsorsForUser} returns for the combined daily digest). No
     * name-dedupe here: a single group can't list the same sponsor twice in a
     * way that needs collapsing, and dropping the dedupe keeps the query cheap.
     */
    public function getSponsorsForGroup(int $groupId): Collection
    {
        if ($groupId <= 0) {
            return collect();
        }

        return DB::table('groups_sponsorship')
            ->where('groupid', $groupId)
            ->where('visible', TRUE)
            ->where('startdate', '<=', now())
            ->where('enddate', '>=', now()->startOfDay())
            ->orderByDesc('amount')
            ->get();
    }

}
