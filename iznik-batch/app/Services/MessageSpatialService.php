<?php

namespace App\Services;

use App\Database\Sql;
use App\Database\Expressions\Comparison;
use App\Database\Expressions\Not;
use App\Database\Expressions\Point;
use App\Database\Expressions\StSrid;
use App\Database\Expressions\StX;
use App\Database\Expressions\StY;
use App\Models\Message;
use App\Models\MessageGroup;
use App\Services\Ripple\ReachBoundsService;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Log;

class MessageSpatialService
{
    // How long a post stays in messages_spatial (and so on Browse) after its last live
    // arrival. 90 days, the default maxagetoshow: expiry (MessageExpiryService) withdraws a
    // post at max(repost interval x (max + 1), maxagetoshow), so with a 90-day window each
    // community's own settings decide when a post leaves Browse, up to 90 days. A few
    // communities' settings give longer (mostly WANTEDs); Browse still stops at 90. It was 31 days, V1's
    // MessageCollection::RECENTPOSTS, which overrode every community that had asked for more.
    public const RECENT_DAYS = 90;

    // The window before the change. It grows from this one day a day from the date in
    // freegle.browse_window.grow_from - see indexWindowCutoff().
    public const PREVIOUS_RECENT_DAYS = 31;

    /** The SRID label geometry columns carry: 3857 on MySQL, 4326 on PostgreSQL (config freegle.srid). */
    private static function srid(): int
    {
        return (int) config('freegle.srid');
    }

    /**
     * Ranking that decides which single membership represents a post in
     * messages_spatial: the post's own (non-rippled) membership first, then the
     * latest arrival, with groupid as a final tie-break so exactly one row always
     * wins (msgid+groupid is unique). Both consumers are GENERATED from this list -
     * the ORDER BY in addApprovedMessage and the "is any membership better"
     * anti-join in upsertRecentMessages - so the immediate-add path and the
     * reconciler cannot disagree about which row represents a post.
     */
    private const REPRESENTATIVE_ORDER = [
        ['rippled_in', 'asc'],
        ['arrival', 'desc'],
        ['groupid', 'asc'],
    ];

    private SpatialAdminService $spatialAdmin;

    /** Prunes/restores rippling sandwich bounds when a post's outcome flips. */
    private ReachBoundsService $reachBounds;

    public function __construct(SpatialAdminService $spatialAdmin, ?ReachBoundsService $reachBounds = null)
    {
        $this->spatialAdmin = $spatialAdmin;
        $this->reachBounds = $reachBounds ?? new ReachBoundsService();
    }

    public function updateSpatialIndex(bool $dryRun = false): array
    {
        $stats = [
            'upserted_recent' => $this->upsertRecentMessages($dryRun),
            'outcomes_updated' => $this->updateOutcomesAndPromises($dryRun),
            'removed_deleted' => $this->removeDeletedMessages($dryRun),
            'removed_old' => $this->removeOldMessages($dryRun),
            'removed_non_approved' => $this->removeNonApprovedMessages($dryRun),
        ];

        $total = array_sum($stats);
        $stats['total'] = $total;

        Log::info("MessageSpatialIndex: " . ($dryRun ? 'would update ' : 'updated ') . "{$total} entries", $stats);

        return $stats;
    }

    /**
     * Of the posts given, which ones are supposed to be in messages_spatial right now?
     *
     * The index can be missing a post that is perfectly alive: the index job can be
     * down, or die between its delete and add passes - and historically its age pass
     * deleted ~3,000 still-qualifying posts at the end of every run off their dead
     * memberships' arrivals (removeOldMessages, fixed alongside this check). Reading
     * those absences as "the post has gone" was retracting live posts' rippling
     * reaches by the thousand per day.
     *
     * So anything that wants to read "not in the index" as "this post has gone" asks
     * here first. This shares qualifyingMemberships() with upsertRecentMessages so
     * the writer and the reader cannot drift apart.
     *
     * @param  int[]  $msgids
     * @return int[]  those that qualify
     */
    public static function stillQualifyForIndex(array $msgids): array
    {
        if (empty($msgids)) {
            return [];
        }

        return self::qualifyingMemberships()
            ->whereIn('messages.id', $msgids)
            ->distinct()
            ->pluck('messages.id')
            ->map(static fn ($id) => (int) $id)
            ->all();
    }

    /**
     * Base query for "this post belongs in the index via this membership": recent
     * arrival, located, live post on a live approved membership from a live user, and
     * no disqualifying current outcome. Shared by the add side (upsertRecentMessages)
     * and by stillQualifyForIndex, the check ripple:expand uses before treating an
     * absence as a removal - one predicate, so the two cannot disagree.
     */
    /**
     * The oldest arrival that still belongs in the index: midnight, RECENT_DAYS ago - but
     * never earlier than PREVIOUS_RECENT_DAYS before the day the window started growing.
     *
     * Widening the window in one step would put back every post that had already aged out
     * between the two windows, about 55,000 on production. Each would come back with a new
     * messages_spatial.id and no reach row, so rippling would spread every one of them again
     * at full reach in one run (ExpandService::initialiseNew), and "Mark all seen"
     * (browse_cleared.spatialid) would show them all as new. Growing a day a day means only
     * posts that are still in the index are kept longer; nothing comes back.
     *
     * Until grow_from the window stays at PREVIOUS_RECENT_DAYS. A grow_from in the future must
     * never shrink it below that, or the remove pass would take live posts out of Browse.
     *
     * Only null means the full window (tests). Anything that is not a YYYY-MM-DD date
     * (optionally followed by a time) counts as today, so the window stays at
     * PREVIOUS_RECENT_DAYS rather than jumping to the full window. strtotime() alone is not
     * enough: it reads rubbish as 1970 and "09/31/2026x" as 1 October, and either would bring
     * aged-out posts back at once.
     */
    private static function indexWindowCutoff(): string
    {
        $today = strtotime('Midnight today');
        $full = strtotime('Midnight ' . self::RECENT_DAYS . ' days ago');

        $growFrom = config('freegle.browse_window.grow_from');
        if ($growFrom !== null) {
            $start = $today;
            if (preg_match('/^(\d{4})-(\d{2})-(\d{2})(?:[ T][0-9:.]+)?$/', trim((string) $growFrom), $m)
                && checkdate((int) $m[2], (int) $m[3], (int) $m[1])) {
                $start = min(strtotime("{$m[1]}-{$m[2]}-{$m[3]}"), $today);
            }
            $floor = strtotime('-' . self::PREVIOUS_RECENT_DAYS . ' days', $start);
            $full = max($full, $floor);
        }

        return date('Y-m-d', $full);
    }

    /** How many days the index currently keeps, while the window is still growing. */
    public static function windowDays(): int
    {
        return (int) round((strtotime('Midnight today') - strtotime(self::indexWindowCutoff())) / 86400);
    }

    /**
     * The reconciler's messages_groups access: the qualifying membership window, with each
     * post's memberships already ranked by REPRESENTATIVE_ORDER so the representative is
     * `representative_rank = 1`. Aliased back to `messages_groups` so every predicate and
     * column reference in qualifyingMemberships() reads the same either way.
     *
     * Two separate fixes, and the measurements say both are needed (production, 2026-09-18,
     * upsertRecentMessages runs every five minutes and was the largest batch consumer on db2 at
     * 28.8s mean, 58s max, 288 runs a day):
     *
     *   current                      37.10s
     *   FORCE INDEX (arrival) only   14.95s
     *   ROW_NUMBER only              32.43s
     *   both                          4.69s
     *
     * FORCE INDEX (arrival): the optimiser drove from the `collection` index, which has 21
     * distinct values in the whole table, examining 5,524,838 rows at filtered: 6.13. The
     * selective predicate is `arrival >= cutoff` - a 626,197-row window with an index on it.
     * The hint rots if that index is renamed, which is what it is called out here for.
     *
     * ROW_NUMBER: replaces a correlated NOT EXISTS with three OR'd arms, run once per driving
     * row, with one pass. Safe because messages_groups.rippled_in is NOT NULL, so the ranking
     * and the old comparison cannot diverge on NULLs - that was the one semantic risk. Rows tied
     * on all three ranking columns were kept by NOT EXISTS and are cut to one here, but they
     * collapse to the same output row under the DISTINCT either way.
     *
     * NOT for stillQualifyForIndex, which shares qualifyingMemberships(): it restricts on
     * `messages.id IN (...)` and wants the msgid index. Forcing `arrival` there would turn a
     * keyed lookup into a scan of the whole window on every ripple:expand call - the opposite of
     * the win. MessageSpatialServiceTest asserts that it stays unhinted.
     *
     * Verified equivalent on production over a window widened to arrival >= 2026-07-20, because
     * the real five-minute window returns 0 rows and proves nothing: 39,259 rows, identical
     * BIT_XOR(CRC32(id|groupid|arrival|msgtype)) = 1342925774 and
     * SUM(CRC32(id|lat|lng)) = 84420472292007 both ways.
     */
    private static function representativeMembershipSource(string $cutoff): string
    {
        $order = [];
        foreach (self::REPRESENTATIVE_ORDER as [$col, $dir]) {
            $order[] = $col . ' ' . strtoupper($dir);
        }

        // $cutoff is generated by indexWindowCutoff() (a date string), and the collection is a
        // class constant - neither is user input, so both embed safely. They cannot be bound:
        // this is a FROM-clause expression, not a where.
        return '(SELECT msgid, groupid, arrival, rippled_in, collection, deleted, '
            . 'ROW_NUMBER() OVER (PARTITION BY msgid ORDER BY ' . implode(', ', $order) . ') '
            . 'AS representative_rank '
            . 'FROM messages_groups' . Sql::forceIndex('arrival') . ' '
            . "WHERE arrival >= '" . $cutoff . "' "
            . "AND collection = '" . MessageGroup::COLLECTION_APPROVED . "' "
            . 'AND deleted = 0'
            . ') AS messages_groups';
    }

    private static function qualifyingMemberships(?string $membershipSource = null): \Illuminate\Database\Query\Builder
    {
        $cutoff = self::indexWindowCutoff();

        // $membershipSource lets the reconciler swap in its ranked, index-hinted derived table
        // (representativeMembershipSource) while keeping every predicate below identical. It is
        // aliased back to `messages_groups`, so nothing downstream has to know which one it got.
        // Callers that look posts up BY ID - stillQualifyForIndex - must leave this null: see
        // representativeMembershipSource for why the hint would be actively harmful there.
        $membership = $membershipSource === null ? 'messages_groups' : DB::raw($membershipSource);

        $q = DB::table('messages')
            ->join($membership, 'messages_groups.msgid', '=', 'messages.id')
            ->join('users', 'users.id', '=', 'messages.fromuser')
            ->where('messages_groups.arrival', '>=', $cutoff)
            ->whereNotNull('messages.lat')
            ->whereNotNull('messages.lng')
            ->whereNull('messages.deleted')
            ->where('messages_groups.collection', MessageGroup::COLLECTION_APPROVED)
            // The membership itself must be live. Rippling's "removed on origin removal" (and
            // group-leave retraction) sets messages_groups.deleted=1 while leaving
            // collection=Approved and messages.deleted NULL, so without this a removed copy with
            // a recent arrival is indexed straight back into browse. (Whatever set that arrival —
            // e.g. autorepost — should not have touched a dead membership either; see
            // AutoRepostService::getCandidates.)
            ->where('messages_groups.deleted', 0)
            ->whereNull('users.deleted');

        return self::joinLatestOutcome($q, 'messages.id')
            ->where(function ($q) {
                // No outcome, or completed (Taken/Received posts stay in the index). Anything
                // else disqualifies. Same value set as V1; what changed is that only the
                // LATEST outcome row is consulted (see joinLatestOutcome).
                $q->whereNull('messages_outcomes.outcome')
                    ->orWhereIn('messages_outcomes.outcome', [Message::OUTCOME_TAKEN, Message::OUTCOME_RECEIVED]);
            });
    }

    /**
     * LEFT JOIN the one messages_outcomes row that states the post's CURRENT outcome.
     *
     * A post's outcome is its latest row. The write paths treat the table that way:
     * reposting deletes previous outcomes, extending a deadline deletes Expired, and
     * Taken/Received/Withdrawn are permanent once current. A few posts still carry
     * both an old row and a newer contradicting one (write paths that skipped the
     * cleanup), and for those the newest row wins. Joining ALL rows instead - as V1
     * and this port originally did - made the passes disagree with each other: the
     * add side saw the Taken row and added the post, the outcome pass saw the Expired
     * row and deleted it, every run, forever.
     */
    private static function joinLatestOutcome($query, string $msgidColumn)
    {
        return $query->leftJoin('messages_outcomes', function ($join) use ($msgidColumn) {
            $join->on('messages_outcomes.msgid', '=', $msgidColumn)
                ->whereNotExists(function ($sub) {
                    $sub->select('newer_outcome.id')
                        ->from('messages_outcomes as newer_outcome')
                        ->whereColumn('newer_outcome.msgid', 'messages_outcomes.msgid')
                        ->whereColumn('newer_outcome.id', '>', 'messages_outcomes.id');
                });
        });
    }

    private function upsertRecentMessages(bool $dryRun = false): int
    {
        $cutoff = self::indexWindowCutoff();

        $msgs = self::qualifyingMemberships(self::representativeMembershipSource($cutoff))
            // ONE membership represents the post: messages_spatial holds a single row per
            // msgid, and everything downstream reads its groupid as the post's own
            // community. Without this, EVERY qualifying membership whose groupid or
            // arrival differed from the stored row was selected, and the loop below
            // rewrote the same row once per membership, last write winning - a rippled
            // post's recorded community and arrival ping-ponged between its memberships
            // forever, ~182K row rewrites per run for a ~56K-row table.
            //
            // The winner is rank 1 under REPRESENTATIVE_ORDER. This used to be a correlated
            // NOT EXISTS ("no qualifying sibling beats me") evaluated once per driving row;
            // representativeMembershipSource computes the same answer once, with a window
            // function, and carries the index hint that makes the scan affordable.
            ->where('messages_groups.representative_rank', 1)
            ->leftJoin('messages_spatial', 'messages_spatial.msgid', '=', 'messages_groups.msgid')
            ->where(function ($q) {
                $q->whereNull('messages_spatial.msgid')
                    ->orWhere(new Comparison(new StX('messages_spatial.point'), '!=', 'messages.lng'))
                    ->orWhere(new Comparison(new StY('messages_spatial.point'), '!=', 'messages.lat'))
                    ->orWhereNull('messages_spatial.groupid')
                    ->orWhereColumn('messages_spatial.groupid', '!=', 'messages_groups.groupid')
                    ->orWhereColumn('messages_groups.arrival', '!=', 'messages_spatial.arrival')
                    // Null-safe: the type is nullable on both sides, so a plain !=
                    // never matches a row that needs correcting. No builder equivalent
                    // of <=>, so it is a Comparison expression.
                    ->orWhere(new Not(new Comparison('messages_spatial.msgtype', '<=>', 'messages.type')));
            })
            ->select(
                'messages.id',
                'messages.lat',
                'messages.lng',
                'messages_groups.groupid',
                'messages_groups.arrival',
                // messages.type, not the denormalised messages_groups.msgtype: the
                // latter is NULL on the origin membership of a web-posted message,
                // and this row is what browse, search and the sitemap filter on.
                DB::raw('messages.type as msgtype'),
            )
            ->distinct()
            ->get();

        $count = 0;
        foreach ($msgs as $msg) {
            if (!$dryRun) {
                // Atomic INSERT ... ON DUPLICATE KEY UPDATE via upsert(). Passing column
                // names (not a key=>value map) as the third argument makes it compile
                // `col = VALUES(col)`, which reuses the just-computed insert value, so the
                // update side needs no separate ST_SRID(POINT(...)). lat/lng are DECIMAL
                // columns, which PDO returns as strings - cast to float so Point() renders
                // them as literals (RendersOperands treats a bare string as a COLUMN NAME,
                // not a value - see its docblock).
                DB::table('messages_spatial')->upsert(
                    [[
                        'msgid' => $msg->id,
                        'point' => new StSrid(new Point((float) $msg->lng, (float) $msg->lat), self::srid()),
                        'groupid' => $msg->groupid,
                        'msgtype' => $msg->msgtype,
                        'arrival' => $msg->arrival,
                    ]],
                    ['msgid'],
                    ['point', 'groupid', 'msgtype', 'arrival']
                );
            }
            $count++;
        }

        return $count;
    }

    private function updateOutcomesAndPromises(bool $dryRun = false): int
    {
        // joinLatestOutcome yields at most one outcome row per post, so the remove
        // decision below is made on the post's CURRENT outcome. (V1 ordered this query
        // by outcome timestamp as if the newest row would win, but processed every row,
        // so any old Expired/Withdrawn row deleted a post the add side had just
        // re-added - the two passes fought over the same post every run.)
        // promised means every item still available is spoken for, not "somebody
        // has been promised something": an offer of seven jars with one promise
        // has six left and stays open. A promise carries no quantity, so one
        // promise counts as one item. The Go feeds apply the same rule
        // (message.PromisedFor / PromisedSQL), and this column feeds the feeds
        // that read messages_spatial rather than messages_promises (#1444).
        $msgs = self::joinLatestOutcome(DB::table('messages_spatial'), 'messages_spatial.msgid')
            ->join('messages', 'messages.id', '=', 'messages_spatial.msgid')
            ->select(
                'messages_spatial.id',
                'messages_spatial.msgid',
                'messages_spatial.successful',
                'messages_spatial.promised',
                'messages_outcomes.outcome',
                'messages.availablenow',
            )
            // keep-raw: a correlated COUNT has no builder equivalent.
            ->selectRaw('(SELECT COUNT(*) FROM messages_promises mp WHERE mp.msgid = messages_spatial.msgid) AS promisecount')
            ->get();

        $count = 0;
        $deletedMsgids = [];
        foreach ($msgs as $msg) {
            if ($msg->outcome === Message::OUTCOME_WITHDRAWN || $msg->outcome === Message::OUTCOME_EXPIRED) {
                if (!$dryRun) {
                    DB::table('messages_spatial')->where('id', $msg->id)->delete();
                    $deletedMsgids[] = $msg->msgid;
                }
                $count++;
            } elseif ($msg->outcome === Message::OUTCOME_TAKEN || $msg->outcome === Message::OUTCOME_RECEIVED) {
                if (!$msg->successful) {
                    if (!$dryRun) {
                        DB::table('messages_spatial')->where('id', $msg->id)->update(['successful' => 1]);
                        // Completed → prune the post from the cheap reach path via its
                        // BOUNDS row only; the exact polygon stays for the consumers that
                        // still need it (docs/developers/reference/rippling-algorithm.md section 11).
                        $this->reachBounds->degradeForCompleted((int) $msg->msgid);
                    }
                    $count++;
                }
            } elseif ($msg->successful) {
                if (!$dryRun) {
                    DB::table('messages_spatial')->where('id', $msg->id)->update(['successful' => 0]);
                    // Reopened (outcome removed) → restore working bounds from the stored
                    // polygon, or the post would stay invisible to the cheap reach path.
                    $this->reachBounds->syncFromPolygon((int) $msg->msgid);
                }
                $count++;
            }

            $shouldBePromised = self::promisedFor((int) $msg->promisecount, $msg->availablenow);

            if ($msg->promised && !$shouldBePromised) {
                if (!$dryRun) {
                    DB::table('messages_spatial')->where('id', $msg->id)->update(['promised' => 0]);
                }
                $count++;
            } elseif (!$msg->promised && $shouldBePromised) {
                if (!$dryRun) {
                    DB::table('messages_spatial')->where('id', $msg->id)->update(['promised' => 1]);
                }
                $count++;
            }
        }

        if (!empty($deletedMsgids)) {
            $this->spatialAdmin->removeItems('messages', $deletedMsgids);
        }

        return $count;
    }

    /**
     * Whether a post with this many promises and this many items still available
     * should show as promised. Mirrors message.PromisedFor in the Go API: one
     * promise counts as one item, and a post with nothing left (0 or NULL) needs
     * only one promise.
     */
    public static function promisedFor(int $promisecount, ?int $availablenow): bool
    {
        if ($promisecount <= 0) {
            return false;
        }

        return $promisecount >= max(1, (int) $availablenow);
    }

    private function removeDeletedMessages(bool $dryRun = false): int
    {
        $rows = DB::table('messages_spatial')
            ->join('messages', 'messages_spatial.msgid', '=', 'messages.id')
            ->leftJoin('users', 'users.id', '=', 'messages.fromuser')
            ->where(function ($q) {
                $q->whereNull('messages.fromuser')
                    ->orWhereNotNull('messages.deleted')
                    ->orWhereNotNull('users.deleted');
            })
            ->select('messages_spatial.id', 'messages_spatial.msgid')
            ->get();

        if ($rows->isEmpty()) {
            return 0;
        }

        if (!$dryRun) {
            DB::table('messages_spatial')->whereIn('id', $rows->pluck('id'))->delete();
            $this->spatialAdmin->removeItems('messages', $rows->pluck('msgid')->all());
        }

        return $rows->count();
    }

    private function removeOldMessages(bool $dryRun = false): int
    {
        $cutoff = self::indexWindowCutoff();

        // A post is over-age only when NO live approved membership is within the
        // window - the same memberships the add side would index it from. Only live
        // rows count on both sides of the decision: a dead membership can neither
        // age a post out nor keep it in.
        //
        // This pass originally joined ALL memberships and deleted on ANY stale one
        // (as V1 did), which tripped over dead rows - the tombstones a retracted
        // rippled-in copy leaves behind (deleted=1). An old post revived by a repost
        // has a fresh live membership too, so ~3,000 such posts were deleted at the
        // end of every run off their tombstones' arrivals and re-added by the next
        // run's upsert: out of browse for minutes of every cycle, completed flags
        // wiped and rewritten, and (before stillQualifyForIndex) thousands of
        // spurious reach retractions and re-initialisations a day.
        $rows = DB::table('messages_spatial')
            ->whereNotExists(function ($sub) use ($cutoff) {
                $sub->select('messages_groups.msgid')
                    ->from('messages_groups')
                    ->whereColumn('messages_groups.msgid', 'messages_spatial.msgid')
                    ->where('messages_groups.arrival', '>=', $cutoff)
                    ->where('messages_groups.collection', MessageGroup::COLLECTION_APPROVED)
                    ->where('messages_groups.deleted', 0);
            })
            ->select('messages_spatial.id', 'messages_spatial.msgid')
            ->get();

        if ($rows->isEmpty()) {
            return 0;
        }

        if (!$dryRun) {
            DB::table('messages_spatial')->whereIn('id', $rows->pluck('id'))->delete();
            $this->spatialAdmin->removeItems('messages', $rows->pluck('msgid')->all());
        }

        return $rows->count();
    }

    private function removeNonApprovedMessages(bool $dryRun = false): int
    {
        // Join on BOTH msgid AND groupid: messages_spatial holds one row per post (unique
        // msgid) for a specific group, so a spatial row must only be dropped when the
        // messages_groups row for ITS OWN group is non-approved. Joining on msgid alone
        // would let a rippled-in Pending row on another group (#6) delete the origin post's
        // approved spatial row, flickering it out of browse every spatial-index run.
        //
        // Also drop it when its own membership is soft-deleted (deleted=1): rippling's "removed
        // on origin removal" leaves collection=Approved but sets deleted=1, so the collection
        // check alone would leave a removed copy in browse until it ages out. upsertRecentMessages
        // runs before this pass, so a message still live on ANOTHER group has already had its
        // spatial row re-pointed to that group and is not caught here.
        $rows = DB::table('messages_spatial')
            ->join('messages_groups', function ($join) {
                $join->on('messages_groups.msgid', '=', 'messages_spatial.msgid')
                    ->on('messages_groups.groupid', '=', 'messages_spatial.groupid');
            })
            ->where(function ($q) {
                $q->where('messages_groups.collection', '!=', MessageGroup::COLLECTION_APPROVED)
                    ->orWhere('messages_groups.deleted', 1);
            })
            ->select('messages_spatial.id', 'messages_spatial.msgid')
            ->get();

        if ($rows->isEmpty()) {
            return 0;
        }

        if (!$dryRun) {
            DB::table('messages_spatial')->whereIn('id', $rows->pluck('id'))->delete();
            $this->spatialAdmin->removeItems('messages', $rows->pluck('msgid')->all());
        }

        return $rows->count();
    }

    /**
     * Add a single just-approved message to the spatial index immediately, so it
     * appears in browse/search without waiting for the every-5-minute reconciler.
     *
     * Built on the SAME qualifying predicate as the reconciler
     * (qualifyingMemberships) ranked by the same REPRESENTATIVE_ORDER, so the row
     * it writes is exactly the row the next reconciler run would keep - a
     * hand-rolled variant here once picked an out-of-window origin membership the
     * reconciler would never consider, putting a stale row in browse for the five
     * minutes until the reconciler corrected it. On top of the shared predicate
     * this path requires NO outcome rows at all, deliberately stricter than the
     * reconciler's latest-outcome rule: it only exists for genuinely fresh
     * approvals, and messages_spatial backs the public browse/map. Safe to call
     * inside the same transaction that set the collection to Approved (it reads
     * its own uncommitted write).
     */
    public function addApprovedMessage(int $msgid): void
    {
        $query = self::qualifyingMemberships()
            ->where('messages.id', $msgid)
            ->whereNull('messages_outcomes.id')
            ->select(
                'messages.id',
                'messages.lat',
                'messages.lng',
                'messages.type as msgtype',
                'messages_groups.groupid',
                'messages_groups.arrival',
            );

        foreach (self::REPRESENTATIVE_ORDER as [$col, $dir]) {
            $query->orderBy("messages_groups.$col", $dir);
        }

        $msg = $query->first();

        if (!$msg) {
            return;
        }

        // Atomic INSERT ... ON DUPLICATE KEY UPDATE via upsert() - see the equivalent
        // conversion (and its verification) in upsertRecentMessages() above.
        DB::table('messages_spatial')->upsert(
            [[
                'msgid' => $msg->id,
                'point' => new StSrid(new Point((float) $msg->lng, (float) $msg->lat), self::srid()),
                'groupid' => $msg->groupid,
                'msgtype' => $msg->msgtype,
                'arrival' => $msg->arrival,
            ]],
            ['msgid'],
            ['point', 'groupid', 'msgtype', 'arrival']
        );
    }
}
