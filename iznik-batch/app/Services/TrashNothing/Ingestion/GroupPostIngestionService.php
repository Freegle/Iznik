<?php

namespace App\Services\TrashNothing\Ingestion;

use App\Models\Group;
use App\Models\Membership;
use App\Models\Message;
use App\Models\MessageAttachment;
use App\Models\MessageGroup;
use App\Models\User;
use App\Services\ItemService;
use App\Services\LokiService;
use App\Services\Mail\Incoming\RoutingResult;
use App\Services\Ripple\ReachMemberQueueService;
use App\Services\Ripple\RippleEngagementService;
use App\Services\SpatialQueryService;
use App\Services\TusService;
use App\Support\TransactionPolicy;
use App\Support\TrashNothingPicLinks;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Facades\Log;

/**
 * Ingests a TN API post into the database, mirroring the logic of
 * IncomingMailService::handleGroupPost + ::createGroupPostMessage.
 *
 * The email path (IncomingMailService) is never touched. Logic here is
 * duplicated — not extracted — until parity is proven.
 *
 * Because the two are tied together only by hand, a fix made to one and not
 * the other is invisible. Tests\Unit\Services\TrashNothing\EmailPathMirrorDriftTest
 * pins a digest of both mirrored email-path methods and fails the moment
 * either changes, so the mirror is at least LOOKED at on every such edit.
 * tn:parity-check remains the thorough check of whether it is right.
 *
 * With $dryRun = true, no DB writes occur. Every would-be write emits a
 * TN-SYNC-TRACE [WRITE] log line for diffing against the email path.
 */
class GroupPostIngestionService
{
    /**
     * routing_reason values that MUST stay byte-identical to the email path's,
     * so a comparison can group on them. Sourced from
     * IncomingMailService::handleGroupPost()'s dropped() calls.
     */
    public const REASON_UNKNOWN_USER = 'Post from unknown user';

    /**
     * API-only routing_reason values — no email-path branch produces these.
     * Stable strings: dashboards and the parity comparison group on them.
     */
    public const REASON_NO_USER_ID = 'no-user-id';

    /**
     * The poster could not be resolved because TN could not be asked who they are (5xx,
     * 429, timeout, challenge), because TN refused the lookup (a client error other than
     * 404), because the lookup failed so many runs running that the post was given up,
     * or because a deleted account still holds the tnuserid. See
     * TnUserProvisioner.
     *
     * Only the first is transient: the post sync stops at it and asks again next run, so it
     * leaves no routed entry until the post is finally ingested or skipped (PostSyncer).
     * The rest are final.
     *
     * All of them exist only because this path CREATES a Freegle user for a TN poster
     * Freegle has never met - a deliberate divergence from email-path case 2, which still
     * drops such a post as REASON_UNKNOWN_USER. Expect API-side Pending (a new user is
     * unmapped) against email-side Dropped/unknown-user for the same post; that is the
     * feature working, not a parity gap.
     */
    public const REASON_TN_USER_LOOKUP_FAILED = TnUserProvisioner::REASON_LOOKUP_FAILED;

    public const REASON_TN_USER_LOOKUP_REFUSED = TnUserProvisioner::REASON_LOOKUP_REFUSED;

    public const REASON_TN_USER_LOOKUP_GAVE_UP = TnUserProvisioner::REASON_LOOKUP_GAVE_UP;

    public const REASON_TN_USER_LOOKUP_KEY_REJECTED = TnUserProvisioner::REASON_LOOKUP_KEY_REJECTED;

    public const REASON_TN_ACCOUNT_DELETED = TnUserProvisioner::REASON_ACCOUNT_DELETED;

    public const REASON_DUPLICATE = 'duplicate';

    /**
     * A TN per-group COPY of a source post, discarded so Freegle's own rippling
     * does the cross-posting instead.
     *
     * An intended divergence rather than a parity gap: the email path receives
     * one email per TN group and ingests each as its own message, so an item
     * crossposted to N TN groups yields N email-path messages but ONE API-path
     * message. Expect email-side Approved/Pending against an API-side
     * Dropped/crosspost for the same item — that is the feature working.
     */
    public const REASON_CROSSPOST = 'crosspost';

    public const REASON_MESSAGE_CREATE_FAILED = 'message-create-failed';

    /**
     * The poster is banned from the group the post was placed on. A banned Freegle member
     * cannot post to the group, and neither can a TN one: placing the post anyway would
     * hand it to the moderators who banned them.
     */
    public const REASON_BANNED = 'banned';

    /**
     * The reasons a post is skipped for want of a user that are final, so they are decided and
     * not merely failed: noted in DeliberateSkips for tn:verify-email-coverage, which shows the
     * reason beside the miss, or counts the post as skipped on purpose when DeliberateSkips says
     * the reason is expected. Leaves out REASON_TN_USER_LOOKUP_FAILED (nothing decided), and
     * REASON_TN_USER_LOOKUP_GAVE_UP and REASON_TN_USER_LOOKUP_KEY_REJECTED (the post is still
     * wanted, and the verifier is the second chance it gets).
     */
    private const FINAL_USER_SKIPS = [
        self::REASON_UNKNOWN_USER,
        self::REASON_NO_USER_ID,
        self::REASON_TN_USER_LOOKUP_REFUSED,
        self::REASON_TN_ACCOUNT_DELETED,
    ];

    /**
     * Sentry hears of a skip that needs a person once a day for each reason. The sync meets the
     * same poster's posts again and again, and one report says there is a case to look at.
     */
    private const NEEDS_A_HUMAN_REPORTED_KEY_PREFIX = 'tn-ingest:needs-a-human-reported:';

    /** Why a post's consent made the poster's implicit membership ordinary, for the log. */
    public const REASON_CONSENTED = 'consented through TrashNothing';

    /**
     * Group/Joined log text for a membership ingestion creates. A group the poster chose has the
     * text TN's partner add writes; one they did not has its own, which ModTools shows and the
     * "seen on many groups" check leaves out, as it does 'Rippled'.
     */
    public const JOIN_LOG_CHOSEN = 'via partner';

    public const JOIN_LOG_UNADDRESSED = 'TrashNothing unaddressed';

    /**
     * messages.sourceheader for a post ingested from the TN API.
     *
     * The email path derives this from the X-trash-nothing-Source header, giving
     * TN-Web / TN-Facebook / TN-Mobile / TN-native-app
     * (IncomingMailService::determineSourceHeader). The API returns no equivalent
     * — its own `source` field says which TN feed the post came from, not which
     * client posted it — so the API path records the path instead.
     *
     * The 'TN-' PREFIX is the part that has to be right: three consumers key off
     * it and would silently misbehave on a post stamped plain 'Email' —
     * LoveJunkInvoiceService (the monthly TN invoice splits revenue on
     * `sourceheader LIKE 'TN-%'`), LoveJunkService (partner source attribution),
     * and ProcessBackgroundTasksCommand (skips freebie-alert creation for TN
     * posts, because TN syndicates those itself).
     */
    public const SOURCEHEADER = 'TN-API';

    /**
     * Context from the last ingest() call, for the caller to attach to its Loki
     * entry — mirroring IncomingMailService::$lastRoutingContext exactly, right
     * down to which branches populate which keys.
     *
     * This service deliberately does NOT log to Loki itself, because the email
     * path's router doesn't either: IncomingMailService accumulates context and
     * its callers (IncomingMailController / IncomingMailCommand) emit exactly
     * one entry after routing returns. PostSyncer is this path's equivalent
     * caller. Keeping emission at the caller is what guarantees one entry per
     * item on both paths.
     */
    private array $lastRoutingContext = [];

    /** True when the last createMessage() failed, as opposed to finding the post already saved. */
    private bool $createFailed = false;

    public function __construct(
        private readonly bool $dryRun,
        private readonly LokiService $loki,
        private readonly ItemService $itemService,
        private readonly TnUserProvisioner $userProvisioner,
        // Reads fixtures and writes no notes, like the provisioner's own flag.
        private readonly bool $localTesting = false,
    ) {}

    /**
     * Context from the last routing decision.
     *
     * Mirrors IncomingMailService::getLastRoutingContext().
     */
    public function getLastRoutingContext(): array
    {
        return $this->lastRoutingContext;
    }

    /**
     * Set the routing reason and return the ingest result.
     *
     * Mirrors IncomingMailService::dropped(), including the fact that it
     * REPLACES the accumulated context rather than merging into it — which is
     * why the email path's early drops carry a routing_reason and nothing else.
     * The extra $result parameter is the one difference: the email path always
     * returns RoutingResult::DROPPED here, whereas this path distinguishes
     * 'crosspost'/'duplicate'/'skipped'/'dropped' for its caller (all of which
     * still map to a Dropped subtype — see outcomeFor()).
     */
    private function dropped(string $reason, array $extraContext = [], string $result = 'dropped'): string
    {
        $this->lastRoutingContext = array_merge(['routing_reason' => $reason], $extraContext);

        return $result;
    }

    /**
     * Map an ingest() result to the email path's RoutingResult vocabulary, so
     * both paths' Loki entries use the same subtype values.
     *
     * 'crosspost'/'duplicate'/'skipped' all collapse to Dropped: none of them
     * creates a message, and the routing_reason distinguishes them. 'failed', a post that
     * should have been saved and was not, is the email path's temporary failure.
     */
    public static function outcomeFor(string $result): RoutingResult
    {
        return match ($result) {
            'approved' => RoutingResult::APPROVED,
            'pending' => RoutingResult::PENDING,
            'failed' => RoutingResult::FAILURE,
            default => RoutingResult::DROPPED,
        };
    }

    /**
     * Ingest a single TN API post for the given Freegle group.
     *
     * @param  mixed  $post  OpenAPI Post object or fixture array
     * @param  Group  $group  Resolved Freegle group
     * @param  bool  $modMessagingAllowed  Whether mods on $group may message this poster directly
     * @return string  'approved'|'pending'|'duplicate'|'crosspost'|'dropped'|'skipped'|'failed'
     */
    public function ingest(mixed $post, Group $group, bool $modMessagingAllowed = true): string
    {
        $postId   = $this->getField($post, 'post_id', 'getPostId');
        $tnUserId = $this->getField($post, 'user_id', 'getUserId');
        $title    = $this->getField($post, 'title', 'getTitle') ?? '';
        // The photos come with the post as attachments, so TN's link to them goes.
        $content  = TrashNothingPicLinks::strip($this->getField($post, 'content', 'getContent') ?? '');
        $date     = $this->getField($post, 'date', 'getDate');
        $lat      = $this->getField($post, 'latitude', 'getLatitude');
        $lng      = $this->getField($post, 'longitude', 'getLongitude');
        $tnType   = strtolower((string) $this->getField($post, 'type', 'getType'));
        $photos   = $this->getField($post, 'photos', 'getPhotos') ?? [];

        $subject = strtoupper($tnType) . ': ' . $title;

        // Mirrors IncomingMailService::route(), which clears the context at
        // entry so each item's context is only what its own winning branch set.
        $this->lastRoutingContext = [];

        // Crosspost de-duplication — API-path-only behaviour, deliberately NOT
        // mirroring the email path (which de-duplicates nothing).
        //
        // "The posts without a group ID are the "source" post
        // and the ones with group IDs are the copies that are sent to each group
        // because TN keeps a separate copy per group
        // so that each group moderator can approve/deny/edit as they see fit."
        // -Andrew
        //
        // Note this uses `group_id` purely as a HAS-IT/HASN'T-IT flag. Its
        // value is still never used for placement (resolved decision #7: it is
        // TN's own opaque internal id, which drifts out of step with Freegle
        // group boundaries). PostSyncer places the post on a community the member chose in
        // freegle_group_ids, or failing that from the post's own
        // coordinates via Location::groupsNear().
        //
        // REPOSTS are unaffected and deliberately not de-duplicated, matching
        // the email path: a repost is a new source post, so it has no
        // `group_id`, passes this check, and creates its own FD message exactly
        // as it does when it arrives by email.
        $tnGroupId = $this->getField($post, 'group_id', 'getGroupId');
        if ($tnGroupId !== null && $tnGroupId !== '') {
            Log::info('TN-SYNC-TRACE [POST-SKIP] reason=crosspost tnpostid=' . $postId . ' tn_group_id=' . $tnGroupId . ' resolved_groupid=' . $group->id);
            $this->loki->logEvent('tn-sync', 'post-skip-crosspost', [
                'tn_post_id'  => $postId,
                'tn_group_id' => $tnGroupId,
                'group_id'    => $group->id,
            ]);
            // Deliberate divergence from the email path, which ingests one
            // message per TN group copy — see REASON_CROSSPOST. Recorded so the
            // resulting volume difference is explained in the comparison rather
            // than looking like posts going missing.
            return $this->dropped(self::REASON_CROSSPOST, result: 'crosspost');
        }

        // Idempotency: skip if this post was already ingested, on any group,
        // whether the message we made is still live or has since been deleted —
        // see existingMessage() for why both hold.
        $existing = $this->existingMessage((string) $postId);
        if ($existing !== null) {
            $existingDeleted = $existing->deleted !== null;
            Log::info('TN-SYNC-TRACE [POST-SKIP] reason=duplicate tnpostid=' . $postId . ' groupid=' . $group->id . ' msgid=' . $existing->id . ($existingDeleted ? ' existing_deleted=true' : '') . ($this->dryRun ? ' would_be_duplicate=true' : ''));
            // existing_deleted separates "we already hold this" from "we held it
            // and it was deliberately removed", which is otherwise invisible in
            // the stream and is the case an operator needs to see before
            // concluding a post went missing.
            $this->loki->logEvent('tn-sync', 'post-skip-duplicate', [
                'tn_post_id'       => $postId,
                'group_id'         => $group->id,
                'message_id'       => (int) $existing->id,
                'existing_deleted' => $existingDeleted,
            ]);
            // No email-path analogue: the email path only discovers a duplicate
            // when the messages.messageid unique index rejects the insert, which
            // it reports as case 10 (a null return, no Loki entry of its own).
            return $this->dropped(self::REASON_DUPLICATE, result: 'duplicate');
        }

        // Resolve the Freegle user from TN's user id. TN's `user_id` is TN's OWN id,
        // not a Freegle id: treating it as one would hand the post to whichever
        // unrelated account happens to hold the number. The mapping is
        // users.tnuserid (unique, set when TN adds a member through the partner API); a
        // TN poster Freegle has never met is looked up on TN and created, deliberately
        // unlike email-path case 2 - see TnUserProvisioner. The post is skipped only when
        // that fails.
        $user = $tnUserId ? $this->userProvisioner->resolveOrCreate((int) $tnUserId, (string) $postId) : null;
        if ($user === null) {
            $reason = $tnUserId ? $this->unresolvedUserReason() : self::REASON_NO_USER_ID;
            $traceReason = match ($reason) {
                self::REASON_UNKNOWN_USER => 'unknown-user',
                default                   => $reason,
            };
            Log::info('TN-SYNC-TRACE [POST-SKIP] reason=' . $traceReason . ' tnpostid=' . $postId . ' tn_user_id=' . $tnUserId);
            $this->loki->logEvent('tn-sync', 'post-skip-unknown-user', [
                'tn_post_id' => $postId,
                'tn_user_id' => $tnUserId,
                'reason'     => $traceReason,
            ]);
            if (in_array($reason, self::FINAL_USER_SKIPS, true)) {
                $this->noteSkip((string) $postId, $reason, $tnUserId);
            }
            // Mirrors email-path case 2, which sets routing_reason and NOTHING
            // else — no group_id/group_name, even though the email path has
            // resolved the group by this point. dropped() REPLACES the context
            // rather than merging, which is what reproduces that omission here.
            return $this->dropped($reason, result: 'skipped');
        }

        // Checked before anything is written, so a banned poster's post leaves no trace on
        // the group: no message, no membership. One group per post, so a post skipped here
        // is not ingested at all.
        if (DB::table('users_banned')->where('userid', $user->id)->where('groupid', $group->id)->exists()) {
            Log::info('TN-SYNC-TRACE [POST-SKIP] reason=banned tnpostid=' . $postId . ' user_id=' . $user->id . ' group_id=' . $group->id);
            $this->loki->logEvent('tn-sync', 'post-skip-banned', [
                'tn_post_id' => $postId,
                'user_id'    => $user->id,
                'group_id'   => $group->id,
            ]);

            $this->noteSkip((string) $postId, self::REASON_BANNED, $tnUserId);

            return $this->dropped(self::REASON_BANNED, result: 'skipped');
        }

        // Update user's last access.
        Log::info('TN-SYNC-TRACE [WRITE] table=users op=update where=id=' . $user->id . ' set=lastaccess=now()');
        if (!$this->dryRun) {
            // ->save() rather than a query-builder update: $user is already a
            // loaded Eloquent model, and the repo convention is that writes go
            // through it so model events fire and Laravel Auditing sees them
            // (iznik-batch/CLAUDE.md, "Code Style"). The trace line above is
            // diffed byte-for-byte against the email path and is unaffected.
            $user->lastaccess = now();
            $user->save();
        }

        // No membership gate: when the member named no community on TN, the group
        // here comes from the post's own coordinates (Location::groupsNear()), not
        // from a group they belong to, so the poster is frequently not an
        // Approved member of the resolved group — that's expected, not an error.
        // If a membership does exist, its ourPostingStatus still applies (matches
        // the email path for genuine members), and a blank one is MODERATED as it is
        // on the email path, on the web and in the content check; otherwise fall back
        // to the same 'DEFAULT' a brand-new member gets. The group's own moderation
        // settings below still apply regardless.
        $membership = Membership::where('userid', $user->id)
            ->where('groupid', $group->id)
            ->where('collection', 'Approved')
            ->first();

        // With no membership, the status the moderators last gave this poster here, so leaving the
        // community does not clear a restriction.
        $lastStatus = null;
        if ($membership === null) {
            Log::info('TN-SYNC-TRACE [POST-META] reason=non-member tnpostid=' . $postId . ' user_id=' . $user->id . ' group_id=' . $group->id);
            // A dry run traces a new poster without saving them, so they have no id yet.
            $lastStatus = $user->id !== null ? self::lastPostingStatus((int) $user->id, $group->id) : null;
        }

        // Set context early - we know the group and user at this point.
        // Positioned exactly where IncomingMailService::handleGroupPost() sets
        // its equivalent, which is what makes the earlier drops above carry a
        // routing_reason and nothing else on BOTH paths.
        $this->lastRoutingContext = [
            'group_id'   => $group->id,
            'group_name' => $group->nameshort ?? $group->namefull ?? '',
            'user_id'    => $user->id,
        ];

        // A member blocked from posting is refused whatever the post looks like, as the website
        // and the email path refuse them. Checked before the unmapped and worry-word routes, which
        // would otherwise send the post to the moderators' pending queue.
        if (($membership !== null && strcasecmp((string) $membership->ourPostingStatus, 'PROHIBITED') === 0)
            || $lastStatus === Membership::POSTING_STATUS_PROHIBITED) {
            Log::info('TN-SYNC-TRACE [POST-SKIP] reason=prohibited tnpostid=' . $postId . ' user_id=' . $user->id);

            return 'dropped';
        }

        // Determine posting status, applying the same override hierarchy as the email path.
        $postingStatus = $membership === null
            ? ($lastStatus === Membership::POSTING_STATUS_MODERATED ? 'MODERATED' : 'DEFAULT')
            : ($membership->ourPostingStatus ?: 'MODERATED');

        $overrideModeration = $group->overridemoderation ?? 'None';
        if ($overrideModeration === 'ModerateAll') {
            $postingStatus = 'MODERATED';
        }

        if ($user->isModeratorOf($group->id)) {
            $postingStatus = 'MODERATED';
        }

        $groupSettings = is_array($group->settings) ? $group->settings : (json_decode($group->settings ?? '{}', true) ?: []);
        if (!empty($groupSettings['moderated'])) {
            $postingStatus = 'MODERATED';
        }

        // Determine routing result.
        $routingResult = 'pending';
        $pendingReason = null;
        // True when the post is Pending ONLY so the content check can gate it - an
        // unmoderated poster, clean of the checks above - rather than for a moderator
        // reason. Mirrors IncomingMailService::handleGroupPost()'s flag of the same
        // name, and drives the same "don't notify mods, don't index" branch below.
        $awaitingContentCheck = false;

        if ($user->lastlocation === null) {
            $pendingReason = 'unmapped user';
        } elseif ($this->subjectContainsWorryWords($subject, $content)) {
            $pendingReason = 'worry words';
        } else {
            // Unmoderated posters (DEFAULT/UNMODERATED - including the 'DEFAULT'
            // fallback a non-member gets above) are NOT approved on arrival. They
            // start Pending so messages:contentcheck gates them: clean posts are
            // auto-promoted within a minute, while posts matching a concern keyword or
            // content rule are held for a moderator instead of going live unchecked.
            // This matches IncomingMailService::handleGroupPost() and the web/API
            // submit path (iznik-server-go message.go). Approving on arrival here was
            // an unintended divergence - the email path was changed to gate these and
            // this path was not - not a deliberate one like those documented elsewhere
            // in this file.
            $routingResult = match ($postingStatus) {
                'PROHIBITED' => 'dropped',
                default      => 'pending',
            };
            $awaitingContentCheck = in_array($postingStatus, ['DEFAULT', 'UNMODERATED'], true);
        }

        if ($routingResult === 'dropped') {
            Log::info('TN-SYNC-TRACE [POST-SKIP] reason=prohibited tnpostid=' . $postId . ' user_id=' . $user->id);
            // Mirrors email-path case 6, which returns RoutingResult::DROPPED
            // directly rather than via dropped(), so it keeps the group/user
            // context set above and carries NO routing_reason. Returning without
            // calling dropped() reproduces that exactly.
            return 'dropped';
        }

        // Create the message record.
        $messageId = $this->createMessage($user, $group, $subject, $content, $lat, $lng, $date, $postId, $photos, $modMessagingAllowed);

        if ($messageId === null) {
            // A post that was already saved is a repeat, and drops. A post that could not be
            // saved is a failure, as on the email path (RoutingResult::FAILURE there).
            // dropped() would REPLACE the group/user context set above, so set the reason directly.
            $this->lastRoutingContext['routing_reason'] = self::REASON_MESSAGE_CREATE_FAILED;

            return $this->createFailed ? 'failed' : 'skipped';
        }

        // Mirrors IncomingMailService::handleGroupPost(), which appends the
        // created message id to the context it set earlier. On both paths this
        // key COLLIDES with the synthesized RFC822 message_id the caller passes
        // to Loki, and wins — see LokiService::buildRoutedMessage(). That is
        // what lets the email side be joined back to messages.tnpostid.
        $this->lastRoutingContext['message_id'] = $messageId;

        // Record in messages_postings (matches email path #12).
        Log::info('TN-SYNC-TRACE [WRITE] table=messages_postings op=insert set=msgid=' . $messageId . ',groupid=' . $group->id . ',repost=0,autorepost=0');
        if (!$this->dryRun) {
            DB::table('messages_postings')->insert([
                'msgid'      => $messageId,
                'groupid'    => $group->id,
                'repost'     => 0,
                'autorepost' => 0,
                'date'       => now(),
            ]);
        }

        // Note: unmoderated posters are no longer Approved on arrival (see the
        // routing note above). This branch is retained for completeness / any future
        // caller, matching the same retained branch on the email path; unmoderated
        // posters take the awaiting-content-check branch below.
        if ($routingResult === 'approved') {
            Log::info('TN-SYNC-TRACE [WRITE] table=messages_groups op=update where=msgid=' . $messageId . ' set=collection=Approved,approvedat=now()');
            if (!$this->dryRun) {
                MessageGroup::where('msgid', $messageId)
                    ->where('needs_moderator', 0)
                    ->where('locked_by_home', 0)
                    ->update([
                        'collection' => MessageGroup::COLLECTION_APPROVED,
                        'approvedat' => now(),
                    ]);
                $this->addToSpatialIndex($messageId, $group->id);
            }
            $this->loki->logEvent('tn-sync', 'post-create', ['tn_post_id' => $postId, 'msg_id' => $messageId, 'collection' => 'Approved']);
        } elseif ($awaitingContentCheck) {
            // Unmoderated poster: start Pending and let messages:contentcheck promote it
            // (clean) or hold it and notify mods (flagged). Deliberately NO mod
            // notification and NO spatial index here - both are the content-check job's
            // to do, so clean posts create no mod work and flagged posts never go live
            // unchecked. Identical to the email path's branch of the same name; the
            // trace and Loki lines are unchanged from the moderator-reason branch below
            // so the two pending kinds stay indistinguishable to a parity comparison,
            // exactly as they are on the email side.
            Log::info('TN-SYNC-TRACE [WRITE] table=messages_groups op=update where=msgid=' . $messageId . ' set=collection=Pending reason=' . ($pendingReason ?? 'posting-status'));
            if (!$this->dryRun) {
                MessageGroup::where('msgid', $messageId)->update(['collection' => MessageGroup::COLLECTION_PENDING]);
            }
            $this->loki->logEvent('tn-sync', 'post-create', ['tn_post_id' => $postId, 'msg_id' => $messageId, 'collection' => 'Pending', 'reason' => $pendingReason]);
        } else {
            // Pending for a moderator reason (moderated user/group, worry words,
            // unmapped user, Big Switch, mod poster) - notify mods now.
            Log::info('TN-SYNC-TRACE [WRITE] table=messages_groups op=update where=msgid=' . $messageId . ' set=collection=Pending reason=' . ($pendingReason ?? 'posting-status'));
            if (!$this->dryRun) {
                MessageGroup::where('msgid', $messageId)->update(['collection' => MessageGroup::COLLECTION_PENDING]);
                $this->notifyGroupMods($group->id);
            }
            $this->loki->logEvent('tn-sync', 'post-create', ['tn_post_id' => $postId, 'msg_id' => $messageId, 'collection' => 'Pending', 'reason' => $pendingReason]);
            // $pendingReason is deliberately NOT recorded as routing_reason. The
            // email path computes the same value and keeps it out of its Loki
            // context too (case 9 — it reaches laravel.log only), so exposing it
            // here would show up as a difference between the paths where none
            // exists. It remains available above on the batch_event stream.
        }

        $this->recordMembership($user, $group, $modMessagingAllowed, $lastStatus === Membership::POSTING_STATUS_MODERATED);

        return $routingResult;
    }

    /**
     * Makes sure the poster is a member of $group, and that the membership says whether they
     * chose it.
     *
     * The group here is the one whose area holds the post, which is often not one the poster
     * chose; freegle_group_ids says which they did ($modMessagingAllowed). A poster with no
     * membership is given one either way, so every TN post has a membership behind it:
     *
     * - not chosen: implicit, added_origin tn_unaddressed, mail off, as rippling gives a poster a
     *   membership on every group their post reaches;
     * - chosen: ordinary, added_origin partner, as TN's own partner add (PUT
     *   /memberships?partner=) gives one.
     *
     * An existing membership keeps its added_origin, which records how that row was made. A post
     * that comes with consent clears an implicit membership. Consent only goes one way: a later
     * post without it never makes a membership implicit again.
     *
     * Runs last, so a failure here never leaves the post half-routed. A failure is reported to
     * Sentry rather than thrown, and the post stays: with no membership behind it the post is
     * never auto-approved, and its poster cannot be contacted by that group's moderators.
     */
    private function recordMembership(User $user, Group $group, bool $modMessagingAllowed, bool $moderated = false): void
    {
        try {
            $existing = DB::table('memberships')
                ->where('userid', $user->id)
                ->where('groupid', $group->id)
                ->first(['rippled', 'implicit']);

            if ($existing !== null) {
                if ($modMessagingAllowed && ($existing->rippled || $existing->implicit)) {
                    Log::info('TN-SYNC-TRACE [MEMBERSHIP] op=clear-implicit user_id=' . $user->id . ' group_id=' . $group->id);
                    if (!$this->dryRun) {
                        app(RippleEngagementService::class)->clear($user->id, $group->id, self::REASON_CONSENTED);
                    }
                }

                return;
            }

            // A banned poster's row was deleted by the ban; never put it back. ingest() has
            // already skipped the post, so this only guards a future caller.
            if (DB::table('users_banned')->where('userid', $user->id)->where('groupid', $group->id)->exists()) {
                return;
            }

            $this->insertMembership($user, $group, $modMessagingAllowed, $moderated);
        } catch (\Throwable $e) {
            self::reportFailure('TN post ingestion: failed to record the poster\'s membership', $e, [
                'user_id'  => $user->id,
                'group_id' => $group->id,
            ]);
        }
    }

    /**
     * Logs a membership write that failed and sends it to Sentry, so it is seen and not just
     * left in the daily log. The caller carries on: a post is never lost for this.
     */
    public static function reportFailure(string $message, \Throwable $e, array $context = []): void
    {
        Log::error($message, $context + ['error' => $e->getMessage()]);

        if (app()->bound('sentry')) {
            app('sentry')->captureException($e);
        }
    }

    /**
     * The new membership, its memberships_history row and its Group/Joined log, together.
     *
     * The history row is what memberships:process works from: abuse checks, flagged comments,
     * and for a chosen group the per-group welcome, as TN's partner add gets. For a group the
     * poster did not choose, MembershipsProcessingService sends no welcome and leaves the join
     * out of the "seen on many groups" check, as it does for a ripple join, by its added_origin.
     */
    private function insertMembership(User $user, Group $group, bool $chosen, bool $moderated = false): void
    {
        Log::info('TN-SYNC-TRACE [MEMBERSHIP] op=insert-' . ($chosen ? 'ordinary' : 'implicit')
            . ' user_id=' . $user->id . ' group_id=' . $group->id . ' added_origin='
            . ($chosen ? Membership::ADDED_ORIGIN_PARTNER : Membership::ADDED_ORIGIN_TN_UNADDRESSED));
        if ($this->dryRun) {
            return;
        }

        self::writeMembership($user->id, $group->id, $chosen, now(), $moderated);
    }

    /**
     * The posting status a moderator last set for this member on this community, from the log
     * ModTools writes with every change, or null when there is none. It outlives the membership.
     */
    public static function lastPostingStatus(int $userId, int $groupId): ?string
    {
        $text = DB::table('logs')
            ->where('user', $userId)
            ->where('type', 'User')
            ->where('subtype', 'OurPostingStatus')
            ->where('groupid', $groupId)
            ->orderByDesc('id')
            ->value('text');

        return is_string($text) && trim($text) !== '' ? strtoupper(trim($text)) : null;
    }

    /**
     * Writes a TN poster's new membership, its history row and its join log, all dated $at, and
     * queues the member for reach mail as every other join path does. Ingestion passes now();
     * memberships:backfill-tn passes the arrival of the post the membership stands behind, so
     * both go through here and behave alike. Returns false, writing nothing, when a membership
     * already exists.
     *
     * The join log's text is the reason for the join: JOIN_LOG_CHOSEN for a group the poster
     * chose, JOIN_LOG_UNADDRESSED for one the post was placed on.
     */
    public static function writeMembership(int $userId, int $groupId, bool $chosen, \DateTimeInterface $at, bool $moderated = false): bool
    {
        $origin = Membership::addedOriginForInsert(
            $chosen ? Membership::ADDED_ORIGIN_PARTNER : Membership::ADDED_ORIGIN_TN_UNADDRESSED,
            'GroupPostIngestionService::writeMembership', $userId, $groupId,
        );

        $row = [
            'userid' => $userId,
            'groupid' => $groupId,
            'role' => Membership::ROLE_MEMBER,
            'collection' => Membership::COLLECTION_APPROVED,
            // Not left blank, as a ripple join leaves it: ContentCheckService::isUserModerated
            // reads a blank status as moderated, and would hold every post this poster makes
            // here. DEFAULT is what ingestion and the content check already give a TN poster
            // with no membership.
            // MODERATED only when the moderators had set it before the poster left.
            'ourPostingStatus' => $moderated ? Membership::POSTING_STATUS_MODERATED : Membership::POSTING_STATUS_DEFAULT,
            'added_origin' => $origin,
            'added' => $at,
        ];

        if (!$chosen) {
            // Mail off. Unlike a ripple join, nothing tells the poster they are on this group
            // (there is no intro mail), so it must not start mailing them. Digests already skip
            // TN users, but the events and volunteering roundups read these settings and nothing
            // else. A chosen group keeps the column defaults, as the partner add does.
            $row += [
                'emailfrequency' => Membership::EMAIL_FREQUENCY_NEVER,
                'eventsallowed' => 0,
                'volunteeringallowed' => 0,
                'implicit' => 1,
            ];
        }

        // All three or none: a membership with no history row skips the abuse checks, and one
        // with no join log is invisible in ModTools and to the origin backfill.
        // atomic() retries a deadlock or lock wait on a Galera cluster, which a bare transaction
        // does not. A retry starts again from the insertOrIgnore, with the earlier attempt rolled
        // back, so it can never leave a half-written membership; if another writer has made the
        // row by then, the retry returns false.
        $written = TransactionPolicy::atomic(function () use ($row, $userId, $groupId, $origin, $chosen, $at) {
            if (DB::table('memberships')->insertOrIgnore($row) === 0) {
                // Someone else made the row in the meantime; theirs stands.
                return false;
            }

            DB::table('memberships_history')->insert([
                'userid' => $userId,
                'groupid' => $groupId,
                'collection' => Membership::COLLECTION_APPROVED,
                'processingrequired' => 1,
                'added_origin' => $origin,
                'added' => $at,
            ]);

            DB::table('logs')->insert([
                'timestamp' => $at,
                'type' => 'Group',
                'subtype' => 'Joined',
                'user' => $userId,
                // A chosen group is the member's own join, as the partner add logs it. A group
                // they did not choose was the system's doing, as a ripple join is.
                'byuser' => $chosen ? $userId : null,
                'groupid' => $groupId,
                'text' => $chosen ? self::JOIN_LOG_CHOSEN : self::JOIN_LOG_UNADDRESSED,
            ]);

            return true;
        }, 'TN membership, history row and join log must exist together');

        if ($written) {
            // Digests skip TN users and reach mail only considers members with mail on, so it
            // sends nothing today; queued anyway so TN joins match every other join path.
            // The membership is already committed, so a failure here is reported and not thrown.
            try {
                ReachMemberQueueService::enqueue($userId, ReachMemberQueueService::REASON_JOINED);
            } catch (\Throwable $e) {
                self::reportFailure('TN membership written but reach mail queueing failed', $e, [
                    'user_id'  => $userId,
                    'group_id' => $groupId,
                ]);
            }
        }

        return $written;
    }

    private function createMessage(
        User $user,
        Group $group,
        string $subject,
        string $content,
        mixed $lat,
        mixed $lng,
        mixed $date,
        string $postId,
        array $photos,
        bool $modMessagingAllowed,
    ): ?int {
        $this->createFailed = false;
        // Set once the row is written, so a later failure can take it back.
        $message = null;

        try {
            $type = Message::determineType($subject);

            // Synthesized message-ID: unique per post+group, stable across retries.
            $messageid = $postId . '@tn.trashnothing.com-' . $group->id;

            // Resolve location: use API coordinates directly (replaces header parsing).
            $locationId = null;
            if ($lat !== null && $lng !== null) {
                $locationId = $this->findClosestPostcodeId((float) $lat, (float) $lng);
            } else {
                [$lat, $lng] = $user->getLatLng();
                if ($user->lastlocation) {
                    $locationId = $user->lastlocation;
                }
            }

            if ($lat !== null && $lng !== null && $locationId === null) {
                $locationId = $this->findClosestPostcodeId((float) $lat, (float) $lng);
            }

            // The id came from the spatial index, which is a separate store and can
            // outlive the row it points at - a purged or renumbered location leaves a
            // stale entry behind. users.lastlocation is a foreign key, so writing an id
            // that is no longer in `locations` throws, and because that happens inside
            // createMessage the whole post is lost rather than just its location. A
            // post with no location is still worth having, so verify before trusting it.
            if ($locationId !== null && !DB::table('locations')->where('id', $locationId)->exists()) {
                Log::info('TN-SYNC-TRACE [LOCATION-STALE] spatial index returned locationid=' . $locationId
                    . ' which is not in locations; ingesting without a location');
                $locationId = null;
            }

            // The bracket on TN's title is the member's own words for where they are, and
            // stays as they typed it. Trash Nothing asked us not to change it: members pick
            // the description more reliably than the map point, so when the two disagree it
            // is for moderators to raise with the member, not for us to overwrite. The
            // location itself is still mapped from the coordinates above.

            // TN is the master for a TN member's location (tn:sync keeps lastlocation in
            // step with it), so a post only fills it in when it is empty; the post's own
            // point is where the item is, not where the member is.
            if ($locationId && $user->id && $user->lastlocation === null) {
                Log::info('TN-SYNC-TRACE [WRITE] table=users op=update where=id=' . $user->id . ' set=lastlocation=' . $locationId);
                if (!$this->dryRun) {
                    $user->lastlocation = $locationId;
                    $user->save();
                }
            }

            $fromName = $user->fullname ?? $user->firstname ?? null;

            // The member's TN address is the sender, as it is on a post TN emails to the
            // group: ModTools reads it to say the post came via TrashNothing, and TN's
            // partner key acts as the owner only of posts whose sender is in TN's domain.
            $fromAddr = $user->tnAddress();

            // TN's own post date, however it arrived. The OpenAPI client hands
            // us a DateTime; an array-shaped post (fixtures, --local-testing,
            // the backfill path) carries the same value as an ISO-8601 string,
            // and taking now() for those silently rewrote every such post's
            // date to ingestion time.
            $postedAt = $this->normalizePostDate($date);

            // Synthesize minimal RFC822 message blob so downstream code that
            // re-parses messages.message still recovers the key fields.
            $dateStr = ($postedAt ?? now())->format('D, d M Y H:i:s +0000');
            $groupEmail = $group->nameshort . '@' . config('freegle.mail.group_domain', 'groups.ilovefreegle.org');
            $rfc822 = $this->synthesizeRfc822($fromName, $fromAddr, $groupEmail, $subject, $dateStr, $messageid, $postId, $lat, $lng, $content);

            $msgData = [
                'date'            => $postedAt !== null ? $postedAt->format('Y-m-d H:i:s') : now(),
                'source'          => Message::SOURCE_EMAIL,
                'sourceheader'    => self::SOURCEHEADER,
                'message'         => $rfc822,
                'fromuser'        => $user->id,
                'envelopefrom'    => $fromAddr,
                'envelopeto'      => $groupEmail,
                'fromname'        => $fromName,
                'fromaddr'        => $fromAddr,
                'replyto'         => null,
                'fromip'          => null,
                'fromcountry'     => null,
                'subject'         => $subject,
                'suggestedsubject' => $subject,
                'messageid'       => $messageid,
                'tnpostid'        => $postId,
                'textbody'        => $content,
                'type'            => $type,
                'lat'             => $lat !== null ? (float) $lat : null,
                'lng'             => $lng !== null ? (float) $lng : null,
                'locationid'      => $locationId,
                'spamtype'        => null,
                'spamreason'      => null,
            ];

            Log::info('TN-SYNC-TRACE [WRITE] table=messages op=insert set=' . json_encode([
                'messageid' => $messageid,
                'tnpostid'  => $postId,
                'groupid'   => $group->id,
                'fromuser'  => $user->id,
                'type'      => $type,
                'subject'   => $subject,
                'lat'       => $lat,
                'lng'       => $lng,
                'locationid' => $locationId,
            ]));

            if (!$this->dryRun) {
                $message = Message::create($msgData);
                if (!$message || !$message->id) {
                    Log::error('TN post ingestion: failed to create message record');
                    $this->createFailed = true;
                    return null;
                }
            }

            $messageId = $message?->id ?? 0;

            // messages_groups entry — starts as Incoming; collection updated after routing.
            // NB: this trace line is diffed byte-for-byte against the email path in
            // EmailApiParityTest, so mod_messaging_allowed (an API-only field with no
            // email-path equivalent) is deliberately NOT included here — see the
            // separate TN-SYNC-TRACE [POST-META] line in PostSyncer for that.
            Log::info('TN-SYNC-TRACE [WRITE] table=messages_groups op=insert set=msgid=' . $messageId . ',groupid=' . $group->id . ',msgtype=' . $type . ',collection=Incoming');
            if (!$this->dryRun) {
                MessageGroup::create([
                    'msgid'                 => $messageId,
                    'groupid'               => $group->id,
                    'msgtype'               => $type,
                    'collection'            => MessageGroup::COLLECTION_INCOMING,
                    'arrival'               => now(),
                    'mod_messaging_allowed' => $modMessagingAllowed,
                ]);
            }

            // messages_items link (weight statistics, same as email path).
            if (!$this->dryRun) {
                $this->itemService->recordFromSubject($messageId, $subject);
            }

            // messages_history.
            $prunedSubject = $this->pruneSubject($subject);
            Log::info('TN-SYNC-TRACE [WRITE] table=messages_history op=insert set=msgid=' . $messageId . ',groupid=' . $group->id . ',fromuser=' . $user->id);
            if (!$this->dryRun) {
                DB::table('messages_history')->insert([
                    'groupid'       => $group->id,
                    'source'        => Message::SOURCE_EMAIL,
                    'fromuser'      => $user->id,
                    'envelopefrom'  => $fromAddr,
                    'envelopeto'    => $groupEmail,
                    'fromname'      => $fromName,
                    'fromaddr'      => $fromAddr,
                    'fromip'        => null,
                    'subject'       => $subject,
                    'prunedsubject' => $prunedSubject,
                    'messageid'     => $messageid,
                    'msgid'         => $messageId,
                ]);
            }

            // Log receipt.
            Log::info('TN-SYNC-TRACE [WRITE] table=logs op=insert set=type=Message,subtype=Received,msgid=' . $messageId . ',groupid=' . $group->id);
            if (!$this->dryRun) {
                DB::table('logs')->insert([
                    'timestamp' => now(),
                    'type'      => 'Message',
                    'subtype'   => 'Received',
                    'groupid'   => $group->id,
                    'user'      => $user->id,
                    'msgid'     => $messageId,
                    'text'      => $messageid,
                ]);
            }

            // Process TN photos from API (replaces scraping trashnothing.com/pics/ links).
            if (!empty($photos)) {
                $this->createImageAttachments($messageId, $photos);
            }

            return $this->dryRun ? -1 : $messageId;

        } catch (\Exception $e) {
            $this->abandonHalfMadeMessage($message, $postId);

            if (str_contains($e->getMessage(), 'Duplicate entry')) {
                Log::info('TN post ingestion: duplicate messageid, skipping', ['tnpostid' => $postId]);
                return null;
            }

            Log::error('TN post ingestion: failed to create message', [
                'tnpostid' => $postId,
                'error'    => $e->getMessage(),
            ]);
            $this->createFailed = true;

            return null;
        }
    }

    /**
     * createMessage() has no transaction. A row written before a later step failed would keep the
     * post id, so every later run would call the post a duplicate and the coverage check would
     * count it as ingested. It is soft-deleted and gives up the id, so a
     * later run can create the post again.
     */
    private function abandonHalfMadeMessage(?Message $message, string $postId): void
    {
        if ($message === null || !$message->id) {
            return;
        }

        try {
            DB::table('messages')->where('id', $message->id)->update([
                'deleted'   => now(),
                'tnpostid'  => null,
                'messageid' => null,
            ]);
        } catch (\Throwable $e) {
            Log::error('TN post ingestion: could not take back a half-made message', [
                'tnpostid' => $postId,
                'msgid'    => $message->id,
                'error'    => $e->getMessage(),
            ]);
        }
    }

    /**
     * Leave a note of why this post was skipped, for tn:verify-email-coverage, and tell Sentry when
     * the reason is one a person has to put right. Neither happens in a dry run, which must leave
     * nothing behind for the next real run, or from fixtures.
     */
    private function noteSkip(string $tnPostId, string $reason, mixed $tnUserId): void
    {
        if ($this->dryRun || $this->localTesting) {
            return;
        }

        DeliberateSkips::record($tnPostId, $reason);

        if (DeliberateSkips::needsAHuman($reason)
            && Cache::add(self::NEEDS_A_HUMAN_REPORTED_KEY_PREFIX . $reason, true, now()->addDay())) {
            $message = "TrashNothing post {$tnPostId} (TN user {$tnUserId}) was skipped as {$reason}: only a person can put"
                . ' this right, and until then none of the poster\'s posts are ingested. Reported once a day for each reason';
            Log::error($message);

            if (app()->bound('sentry')) {
                app('sentry')->captureMessage($message, \Sentry\Severity::error());
            }
        }
    }

    /**
     * The routing_reason for a TN user id the provisioner could not resolve.
     *
     * TN having no usable user is the email path's unknown user, so it keeps that path's
     * wording; the other failures can only happen here.
     */
    private function unresolvedUserReason(): string
    {
        return match ($this->userProvisioner->lastFailureReason()) {
            TnUserProvisioner::REASON_LOOKUP_FAILED => self::REASON_TN_USER_LOOKUP_FAILED,
            TnUserProvisioner::REASON_LOOKUP_REFUSED => self::REASON_TN_USER_LOOKUP_REFUSED,
            TnUserProvisioner::REASON_LOOKUP_GAVE_UP => self::REASON_TN_USER_LOOKUP_GAVE_UP,
            TnUserProvisioner::REASON_LOOKUP_KEY_REJECTED => self::REASON_TN_USER_LOOKUP_KEY_REJECTED,
            TnUserProvisioner::REASON_ACCOUNT_DELETED => self::REASON_TN_ACCOUNT_DELETED,
            default => self::REASON_UNKNOWN_USER,
        };
    }

    /**
     * The message we already hold for this TN post, on any group, live or
     * deleted, or null if we have never ingested it. Lowest id wins, so the
     * answer is stable if an older duplicate somehow survives.
     *
     * ANY GROUP, because a source post is one post, and its group can differ
     * between reads: a post that names no community is placed by its coordinates
     * (Location::groupsNear()), so one on the line between two groups can resolve
     * to either, and a member can change the communities they chose on TN. The sync's windows
     * overlap, so it reads a post more than once, and a check scoped to the
     * group would make a second message on the neighbour.
     *
     * DELETED MESSAGES DELIBERATELY STILL COUNT, which is why this is not the
     * email path's findLiveTnMessage() (IncomingMailService.php:3135) with a
     * different name. The two ask different questions:
     *
     *  - findLiveTnMessage() asks "is there a live message I can hang another
     *    group off?", so it must skip deleted ones — attaching a messages_groups
     *    row to a deleted message would put the group's copy on something no
     *    member can see.
     *  - this asks "have we ingested this post before?" — an
     *    idempotency guard, which a deleted message answers yes to just as
     *    firmly as a live one. Filtering deleted out here would mean the next
     *    run whose window still covers the post RE-CREATES it, resurrecting
     *    something a moderator, the member or a user purge deliberately removed,
     *    and doing so again on every overlapping run.
     *
     * The two places that soft-delete a TN message as a *duplicate* rather than
     * as a decision — the email path's lost-create-race branch
     * (IncomingMailService.php:2999) and TnMergeCrosspostsCommand — both null
     * tnpostid in the same update, so they never match here and never block a
     * later ingest.
     *
     * Re-ingesting a post whose message was deliberately deleted is therefore an
     * explicit human action, not a side effect of a window overlap: clear the
     * tnpostid on the deleted row and re-run the sync for that window.
     */
    private function existingMessage(string $tnPostId): ?object
    {
        return DB::table('messages')
            ->where('messages.tnpostid', $tnPostId)
            ->orderBy('messages.id')
            ->select('messages.id', 'messages.deleted')
            ->first();
    }

    /**
     * Duplicate of IncomingMailService::containsWorryWords (subject + body).
     * Kept separate per plan: no extraction until email path parity is proven.
     */
    private function subjectContainsWorryWords(string $subject, string $body): bool
    {
        if (str_contains($subject, '£') || str_contains($body, '£')) {
            return true;
        }

        $worryWords = DB::table('concern_keywords')->where('scope', 'global')->get();

        foreach ($worryWords as $ww) {
            if ($ww->category === 'allowed') {
                $pattern  = '/\b' . preg_quote($ww->keyword, '/') . '\b/i';
                $subject  = preg_replace($pattern, '', $subject) ?? $subject;
                $body     = preg_replace($pattern, '', $body) ?? $body;
            }
        }

        foreach ($worryWords as $ww) {
            if ($ww->category !== 'allowed' && str_contains($ww->keyword, ' ')) {
                if (stripos($subject, $ww->keyword) !== false || stripos($body, $ww->keyword) !== false) {
                    return true;
                }
            }
        }

        $allWords = preg_split('/\b/', $subject . ' ' . $body);
        foreach ($allWords as $word) {
            $word = trim($word);
            if (empty($word)) {
                continue;
            }
            foreach ($worryWords as $ww) {
                if ($ww->category !== 'allowed' && !empty($ww->keyword)) {
                    $ratio = strlen($word) / strlen($ww->keyword);
                    if ($ratio >= 0.75 && $ratio <= 1.25 && levenshtein(strtolower($ww->keyword), strtolower($word)) < 1) {
                        return true;
                    }
                }
            }
        }

        return false;
    }

    /**
     * Duplicate of IncomingMailService::pruneSubject.
     */
    private function pruneSubject(?string $subject): ?string
    {
        if ($subject === null) {
            return null;
        }
        $pruned = preg_replace('/\s*\([^)]+\)\s*$/', '', $subject);
        $pruned = preg_replace('/^(OFFER|WANTED|TAKEN|RECEIVED)\s*:\s*/i', '', $pruned);
        return trim($pruned);
    }

    /**
     * Duplicate of IncomingMailService::findClosestPostcodeId.
     */
    private function findClosestPostcodeId(float $lat, float $lng): ?int
    {
        $ids = (new SpatialQueryService())->nearestIds('postcodes', $lat, $lng, 1);
        return $ids[0] ?? null;
    }

    /**
     * Duplicate of IncomingMailService::addToSpatialIndex.
     */
    private function addToSpatialIndex(int $messageId, int $groupId): void
    {
        $message = Message::query()->useWritePdo()->find($messageId);
        if (!$message || (!$message->lat && !$message->lng)) {
            return;
        }

        $srid = config('freegle.srid', 3857);
        $mg   = DB::table('messages_groups')->useWritePdo()
            ->where('msgid', $messageId)
            ->where('groupid', $groupId)
            ->first();

        $arrival = $mg->arrival ?? now();
        $msgType = $message->type;

        try {
            DB::statement(
                "INSERT INTO messages_spatial (msgid, point, groupid, msgtype, arrival)
                 VALUES (?, ST_GeomFromText('POINT({$message->lng} {$message->lat})', ?), ?, ?, ?)
                 ON DUPLICATE KEY UPDATE
                 point = ST_GeomFromText('POINT({$message->lng} {$message->lat})', ?),
                 groupid = ?, msgtype = ?, arrival = ?",
                [$messageId, $srid, $groupId, $msgType, $arrival, $srid, $groupId, $msgType, $arrival]
            );
        } catch (\Exception $e) {
            Log::warning('TN post ingestion: failed to add to spatial index', [
                'message_id' => $messageId,
                'error'      => $e->getMessage(),
            ]);
        }
    }

    /**
     * Duplicate of IncomingMailService::notifyGroupMods.
     */
    private function notifyGroupMods(int $groupId): void
    {
        try {
            $count = app(\App\Services\PushNotificationService::class)->notifyGroupMods($groupId);
            Log::info('TN post ingestion: notified group mods', ['group_id' => $groupId, 'count' => $count]);
        } catch (\Throwable $e) {
            Log::warning('TN post ingestion: failed to notify group mods', ['group_id' => $groupId, 'error' => $e->getMessage()]);
        }
    }

    /**
     * Download TN API photo URLs and create MessageAttachment records.
     * Replaces scrapeTnImageUrls + createTnImageAttachments from email path —
     * photos are delivered directly by the API, no HTML scraping needed.
     */
    private function createImageAttachments(int $messageId, array $photos): int
    {
        // Emitted unconditionally, with the INTENDED count, exactly as the
        // email path's createTnImageAttachments() does — otherwise a live
        // parity run shows the email path writing attachments and the API path
        // apparently writing none, which reads as a regression rather than as
        // a hole in the trace.
        Log::info('TN-SYNC-TRACE [WRITE] table=message_attachments op=insert set=msgid=' . $messageId . ' count=' . count($photos) . ($this->dryRun ? ' (dry-run, not fetching)' : ''));

        if ($this->dryRun) {
            return count($photos);
        }

        $tusService = app(TusService::class);
        $created    = 0;
        $isFirst    = true;

        foreach ($photos as $photo) {
            $url = $this->bestPhotoUrl($photo);
            if (!$url) {
                continue;
            }

            try {
                $response = Http::timeout(120)->get($url);
                if (!$response->successful()) {
                    Log::warning('TN post ingestion: failed to download photo', ['url' => $url, 'status' => $response->status()]);
                    continue;
                }

                $imageData   = $response->body();
                $contentType = $response->header('Content-Type') ?? 'image/jpeg';
                $hash        = $this->computeImageHash($imageData);

                if ($hash && MessageAttachment::where('msgid', $messageId)->where('hash', $hash)->exists()) {
                    continue;
                }

                $tusUrl = $tusService->upload($imageData, $contentType);
                if (!$tusUrl) {
                    Log::warning('TN post ingestion: failed to upload photo to tusd', ['url' => $url]);
                    continue;
                }

                $externalUid = TusService::urlToExternalUid($tusUrl);

                MessageAttachment::create([
                    'msgid'       => $messageId,
                    'externaluid' => $externalUid,
                    'hash'        => $hash,
                    'primary'     => $isFirst,
                ]);

                $created++;
                $isFirst = false;

            } catch (\Exception $e) {
                Log::warning('TN post ingestion: exception processing photo', ['url' => $url, 'error' => $e->getMessage()]);
            }
        }

        return $created;
    }

    /**
     * Return the best available URL from a TN Photo object or array.
     *
     * TN documents `images` as "all the versions of this photo ordered from
     * SMALLEST to largest" (see PublicApi/docs/Model/Photo.md), so the LAST
     * entry is the highest resolution — taking the first ingested a thumbnail
     * (220x294 observed live) where the email path, which scrapes the post
     * body, gets the full-size image (1200x900 for the same post). Falls back
     * to `url` ("a large version of this photo"), which TN also guarantees is
     * present somewhere in `images`.
     */
    private function bestPhotoUrl(mixed $photo): ?string
    {
        if (is_array($photo)) {
            $images = $photo['images'] ?? [];
            if (!empty($images)) {
                return end($images)['url'] ?? $photo['url'] ?? null;
            }
            return $photo['url'] ?? null;
        }

        // OpenAPI Photo object
        $images = $photo->getImages() ?? [];
        if (!empty($images)) {
            return end($images)->getUrl() ?? $photo->getUrl();
        }
        return $photo->getUrl();
    }

    /**
     * Compute perceptual hash for image deduplication.
     * Duplicate of IncomingMailService::computeImageHash.
     */
    private function computeImageHash(string $imageData): ?string
    {
        try {
            $img = @\imagecreatefromstring($imageData);
            if (!$img) {
                return substr(md5($imageData), 0, 16);
            }
            if (class_exists(\Jenssegers\ImageHash\ImageHash::class)) {
                $hasher = new \Jenssegers\ImageHash\ImageHash;
                $hash   = $hasher->hash($img)->toHex();
                \imagedestroy($img);
                return substr($hash, 0, 16);
            }
            \imagedestroy($img);
            return substr(md5($imageData), 0, 16);
        } catch (\Exception $e) {
            return substr(md5($imageData), 0, 16);
        }
    }

    /**
     * The From line of the blob synthesizeRfc822() writes: the member's TN address, or TN's
     * noreply address for a member who has none. tn:backfill-post-senders writes it too.
     */
    public static function fromHeader(?string $fromName, ?string $fromAddr): string
    {
        $address = $fromAddr ?? 'noreply@trashnothing.com';

        return 'From: ' . ($fromName ? "{$fromName} <{$address}>" : $address);
    }

    /**
     * Synthesize a minimal RFC822 message blob so any code that re-parses
     * messages.message can still recover the key fields.
     */
    private function synthesizeRfc822(
        ?string $fromName,
        ?string $fromAddr,
        string $groupEmail,
        string $subject,
        string $date,
        string $messageId,
        string $tnPostId,
        mixed $lat,
        mixed $lng,
        string $body,
    ): string {
        $coords = ($lat !== null && $lng !== null) ? "{$lat},{$lng}" : '';

        return implode("\r\n", [
            self::fromHeader($fromName, $fromAddr),
            "To: {$groupEmail}",
            "Subject: {$subject}",
            "Date: {$date}",
            "Message-ID: <{$messageId}>",
            "X-Trashnothing-Post-Id: {$tnPostId}",
            // Keeps a re-parse of this blob agreeing with messages.sourceheader:
            // IncomingMailService::determineSourceHeader() returns 'TN-' . this value.
            'X-Trash-Nothing-Source: API',
            $coords ? "X-Trashnothing-Coordinates: {$coords}" : '',
            'Content-Type: text/plain; charset=utf-8',
            '',
            $body,
        ]);
    }

    /**
     * Unified field accessor for both OpenAPI objects and fixture arrays.
     *
     * @param  mixed   $post      OpenAPI Post object or array
     * @param  string  $arrayKey  Key name for array (fixture) access
     * @param  string  $method    Getter method name for object access
     */
    /**
     * TN's post date as a DateTimeInterface, or null when there isn't a usable one.
     *
     * The API client returns a DateTime, but the same post reaches us as a plain
     * array with an ISO-8601 string from fixtures, --local-testing and anything
     * that rebuilt the post from JSON. Both must keep TN's date; only a missing
     * or unparseable value falls back to now().
     */
    private function normalizePostDate(mixed $date): ?\DateTimeInterface
    {
        if ($date instanceof \DateTimeInterface) {
            return $date;
        }

        if (is_string($date) && trim($date) !== '') {
            try {
                return new \DateTimeImmutable($date);
            } catch (\Exception $e) {
                Log::warning('TN post ingestion: unparseable post date, using now()', ['date' => $date]);
            }
        }

        return null;
    }

    private function getField(mixed $post, string $arrayKey, string $method): mixed
    {
        if (is_array($post)) {
            return $post[$arrayKey] ?? null;
        }
        return method_exists($post, $method) ? $post->$method() : null;
    }
}
