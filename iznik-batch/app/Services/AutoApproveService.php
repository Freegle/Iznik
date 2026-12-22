<?php

namespace App\Services;

use App\Helpers\ItemQuality;
use App\Models\Message;
use App\Services\Lockdown\LockdownHoldsService;
use App\Services\Lockdown\LockdownService;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Log;

class AutoApproveService
{
    public function __construct(private readonly ?LockdownService $lockdown = null)
    {
    }

    /**
     * Messages must be pending for this many hours before auto-approval.
     */
    public const PENDING_HOURS = 48;

    /**
     * Account must be this many hours old before its messages auto-approve. Replaces V1's
     * per-group membership-hours gate (memberships.added): there is one collection per
     * message now (self-moderating-community.md), so "member of this group long enough" has
     * no receiving group to be long enough on. users.added — the account's own creation
     * time — is the natural national-equivalent gate, and is already used the same way for
     * account-age logic elsewhere (ReengageService).
     */
    public const ACCOUNT_HOURS = 48;

    /** Why a post auto-approve will not approve is taken down. Each says what to do. */
    public const REASON_VAGUE = "It doesn't say what the item is. Please post it again and say what the item is.";

    public const REASON_NO_LOCATION = "We don't know where it is. Please post it again with your postcode.";

    /**
     * Auto-approve pending messages that meet all criteria.
     *
     * Matches V1 autoapprove.php → Message::autoapprove(), collapsed from V1's
     * (msgid, groupid) pairs to one row per message: messages.collection replaced
     * messages_groups, so there is no per-group decision left to make.
     *
     * V1 side effects included:
     *   - notSpam(): records HAM in messages_spamham
     *   - SQL UPDATE messages (collection, approvedby, approvedat)
     *   - Log AUTOAPPROVED entry only (not the redundant APPROVED entry from approve())
     *
     * V1 side effects NOT included (handled elsewhere):
     *   - release(): query already filters heldby IS NULL
     *   - notifying moderators: Go API handles push notifications
     *   - maybeMail(): not called in autoapprove (no subject/body passed)
     *   - addToSpatialIndex(): handled by message_spatial.php cron
     *   - index(): handled by message_unindexed.php cron
     */
    public function process(bool $dryRun = false): array
    {
        $stats = [
            'approved' => 0,
            'skipped' => 0,
            'errors' => 0,
        ];

        $lockdown = $this->lockdown ?? app(LockdownService::class);
        $lockdown->ack('auto-approve');

        // Posts held: this run promotes nothing. ContentCheckService owns releasing the
        // backlog once posts is lifted (plan 11.4) - this guard just keeps this second,
        // independent promotion path from slipping items through in the meantime.
        if ($lockdown->held('posts')) {
            return $stats;
        }

        // V1 query: SELECT msgid, groupid, TIMESTAMPDIFF(HOUR, messages_groups.arrival, NOW()) AS ago
        // FROM messages_groups INNER JOIN messages ON messages.id = messages_groups.msgid
        // WHERE collection = 'Pending' AND messages_groups.heldby IS NULL HAVING ago > 48
        //
        // One row per message now — messages.collection replaced messages_groups, so there
        // is no group dimension left to group by or loop over.
        //
        // The Spam-on-any-group exclusion V1 needed is gone too: collection is a single
        // value, so filtering collection = Pending already excludes Spam outright.
        $candidates = DB::table('messages')
            ->join('users', 'users.id', '=', 'messages.fromuser')
            ->select(
                'messages.id as msgid',
                'messages.fromuser',
                'messages.spamtype',
                'messages.subject',
                'messages.contentcheck_reasons',
                'messages.type as msgtype',
                'messages.textbody',
                'messages.lat',
                'users.added as user_added'
            )
            ->where('messages.collection', Message::COLLECTION_PENDING)
            ->whereNull('messages.heldby')
            ->whereNull('messages.deleted')
            ->whereNull('users.deleted')
            // A member who was banned or set to PROHIBITED after posting is not to be let in by
            // the clock. MODERATED is the case this fallback exists for, so it is not excluded.
            ->whereNull('users.banned')
            ->where(function ($q) {
                $q->whereNull('users.postingstatus')->orWhere('users.postingstatus', '!=', 'PROHIBITED');
            })
            ->where('messages.arrival', '<=', now()->subHours(self::PENDING_HOURS + 1))
            // Never auto-approve a post that has already been collected. The take retires
            // the pending row it can see, but a take via a non-Go path (V1 mark()) leaves
            // it. Approving it would re-list a gone item and fire a "newly reached" mail, so
            // skip anything with a Taken/Received outcome.
            ->whereNotExists(function ($q) {
                $q->from('messages_outcomes')
                    ->whereColumn('messages_outcomes.msgid', 'messages.id')
                    ->whereIn('messages_outcomes.outcome', ['Taken', 'Received']);
            })
            // A post the lockdown is still holding is ContentCheckService's to admit once
            // posts is lifted (admitHeldPost() runs the real decision check), not this 48h
            // fallback's. A hold already resolved must not stop the row being picked up.
            ->whereNotExists(function ($q) {
                $q->from('lockdown_holds as lh')
                    ->whereColumn('lh.refid', 'messages.id')
                    ->where('lh.kind', LockdownHoldsService::KIND_POST)
                    ->whereNull('lh.outcome');
            })
            ->get();

        foreach ($candidates as $candidate) {
            $msgid = $candidate->msgid;

            // Re-read per post (section 11.6): a press landing between two posts of this
            // same run must stop the next one at once, not wait for the next invocation.
            // held() is a memory read within the five-second cache (see LockdownService),
            // so checking again here costs nothing beyond the first check every five seconds.
            $lockdown->ack('auto-approve');
            if ($lockdown->held('posts')) {
                break;
            }

            try {
                // V1 parity: skip auto-approving a message that was recently held/unheld.
                $recentLogs = DB::table('logs')
                    ->where('msgid', $msgid)
                    ->where('timestamp', '>', now()->subHours(self::PENDING_HOURS))
                    ->exists();

                if ($recentLogs) {
                    $stats['skipped']++;
                    continue;
                }

                // A post this will never approve is taken down now, with a reason the poster
                // can act on, rather than left waiting for a person who may not come.
                $refusal = $this->refusal($candidate);
                if ($refusal !== null) {
                    if (!$dryRun) {
                        app(TakedownService::class)->takeDown((int) $msgid, $refusal);
                    }
                    $stats['skipped']++;
                } elseif ($this->shouldApprove($candidate)) {
                    if ($dryRun) {
                        Log::info("Dry run: would auto-approve message #{$msgid}");
                        $stats['approved']++;
                    } else {
                        $this->approve($candidate);
                        $stats['approved']++;
                    }
                } else {
                    $stats['skipped']++;
                }

                // A rippling post can be auto-approved on a newly-reached area AFTER its reach
                // has finished expanding (the ExpandService tick loop only revisits 'expanding'
                // posts), so mail any now-reachable immediate members here too. Idempotent and a
                // no-op for non-rippling posts (the reach gate + ledger in mailNewlyReachedForPost).
                if (!$dryRun) {
                    app(\App\Services\UnifiedDigestService::class)->mailNewlyReachedForPost((int) $msgid);
                }
            } catch (\Exception $e) {
                Log::error("Error auto-approving message #{$msgid}: " . $e->getMessage());
                $stats['errors']++;
            }
        }

        return $stats;
    }

    /**
     * Why this post will never be auto-approved, or null if it can be (now or once the
     * account is old enough).
     *
     * An Offer of a vague item ("free stuff", "various items") with a body that adds
     * nothing says nothing a member can search for. An Offer or Wanted with no location is found by nobody. (users.added is
     * NOT NULL, so every account has an age to check.)
     */
    protected function refusal(object $candidate): ?string
    {
        // Only an Offer that says what it is nowhere, neither in the subject nor in the body,
        // is taken down. A Wanted can fairly ask for "anything for the garden", and an Offer of
        // "Misc" whose description lists the items goes up after the wait like any other.
        if ($candidate->msgtype === Message::TYPE_OFFER
            && ItemQuality::subjectItemIsVague($candidate->subject ?? null)
            && ! ItemQuality::bodySaysWhatItIs($candidate->textbody ?? null)) {
            return self::REASON_VAGUE;
        }

        if ($candidate->lat === null && in_array($candidate->msgtype, [Message::TYPE_OFFER, Message::TYPE_WANTED], true)) {
            return self::REASON_NO_LOCATION;
        }

        return null;
    }

    /**
     * Whether the account is old enough for its post to be approved. Replaces V1's
     * per-group membership age ($u->getMembershipAtt($gid, 'added')) with the age of the
     * account itself (users.added); see ACCOUNT_HOURS.
     */
    protected function shouldApprove(object $candidate): bool
    {
        $accountHours = (int) round((time() - strtotime($candidate->user_added)) / 3600);

        return $accountHours > self::ACCOUNT_HOURS;
    }

    /**
     * Approve a message.
     *
     * Matches V1 Message::approve() + Message::autoapprove() side effects.
     */
    protected function approve(object $candidate): void
    {
        $msgid = $candidate->msgid;

        // V1 notSpam(): if spamtype is SubjectUsedForDifferentGroups, whitelist the subject.
        // V1: Spam::notSpamSubject(getPrunedSubject()) → INSERT IGNORE INTO spam_whitelist_subjects
        if ($candidate->spamtype === 'SubjectUsedForDifferentGroups' && $candidate->subject) {
            $prunedSubject = self::getPrunedSubject($candidate->subject);
            DB::table('spam_whitelist_subjects')->insertOrIgnore([
                'subject' => $prunedSubject,
                'comment' => 'Marked as not spam',
            ]);
        }

        // V1 notSpam(): record HAM in messages_spamham if message was marked spam.
        if ($candidate->spamtype) {
            DB::table('messages_spamham')->upsert(
                ['msgid' => $msgid, 'spamham' => 'Ham'],
                ['msgid'],
                ['spamham']
            );
        }

        // V1 approve(): UPDATE messages_groups SET collection='Approved', approvedby=whoAmId(),
        // approvedat=NOW() WHERE msgid=? AND groupid=? AND collection!='Approved'. Single row
        // per message now, no groupid; arrival is left alone, matching
        // ContentCheckService::processUnprocessed()'s own approve path.
        // V1 whoAmId() returns NULL in cron context (no session).
        DB::table('messages')
            ->where('id', $msgid)
            ->where('collection', '!=', Message::COLLECTION_APPROVED)
            ->update([
                'collection' => Message::COLLECTION_APPROVED,
                'approvedby' => null,
                'approvedat' => now(),
            ]);

        // V1 autoapprove() log: type=Message, subtype=Autoapproved.
        DB::table('logs')->insert([
            'timestamp' => now(),
            'type' => 'Message',
            'subtype' => 'Autoapproved',
            'msgid' => $msgid,
            'user' => $candidate->fromuser,
        ]);

        Log::info("Auto-approved message #{$msgid}");
    }

    /**
     * V1 Message::getPrunedSubject() — strip location (parentheses), group name (brackets),
     * trim, and quoted-printable encode.
     */
    public static function getPrunedSubject(string $subject): string
    {
        // Strip possible location — e.g. "OFFER: Sofa (Southend)" → "OFFER: Sofa "
        if (preg_match('/(.*)\(.*\)/', $subject, $matches)) {
            $subject = $matches[1];
        }

        // Strip possible group name — e.g. "[Essex] OFFER: Sofa" → " OFFER: Sofa"
        if (preg_match('/\[.*\](.*)/', $subject, $matches)) {
            $subject = $matches[1];
        }

        $subject = trim($subject);

        // Remove odd characters (V1 uses quoted_printable_encode).
        $subject = quoted_printable_encode($subject);

        return $subject;
    }
}
