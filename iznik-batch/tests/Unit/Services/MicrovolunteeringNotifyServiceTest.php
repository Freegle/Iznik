<?php

namespace Tests\Unit\Services;

use App\Models\Membership;
use App\Services\MicrovolunteeringNotifyService;
use Illuminate\Support\Facades\DB;
use Tests\TestCase;

/**
 * Unit tests for MicrovolunteeringNotifyService, exercised directly rather
 * than through the `microvolunteering:notify` artisan command.
 *
 * Tests\Feature\AI\MicrovolunteeringNotifyCommandTest already covers the
 * command's happy-path DB effects (who gets notified for Pending vs Approved
 * messages, the microactions review exclusion, etc). This class targets what
 * that Feature test does not:
 *   - the returned $stats array itself (the command never inspects it)
 *   - the CANDIDATES_PER_MESSAGE (10) cap via array_rand
 *   - the alreadyNotifiedToday cross-message exclusion (distinct from the
 *     per-message MAX_PER_USER existing-count check)
 *   - the dry-run branch of markStaleReviewedNotificationsSeen (SELECT COUNT
 *     rather than UPDATE)
 *   - the users_skipped++ stat for the existing-count-at-cap path specifically
 */
class MicrovolunteeringNotifyServiceTest extends TestCase
{
    private function createGroup(bool $microvolunteering = true): int
    {
        $nameshort = 'TestGroup' . uniqid();

        return DB::table('groups')->insertGetId([
            'nameshort'         => $nameshort,
            // namefull carries a unique key, so it must vary per group - the
            // cross-group hold tests create two groups in one test.
            'namefull'          => 'Test Group ' . $nameshort,
            'type'              => 'Freegle',
            'publish'           => 1,
            'onhere'            => 1,
            'microvolunteering' => $microvolunteering ? 1 : 0,
            'polyindex'         => DB::raw("ST_GeomFromText('POINT(-0.1 51.5)', 3857)"),
        ]);
    }

    private function createUser(string $trustlevel = 'Basic'): int
    {
        $userId = DB::table('users')->insertGetId([
            'fullname'   => 'Test User ' . uniqid(),
            'trustlevel' => $trustlevel,
            'lastaccess' => now(),
            'added'      => now(),
        ]);

        $email = 'test-' . uniqid() . '@example.com';
        DB::table('users_emails')->insert([
            'userid'    => $userId,
            'email'     => $email,
            'backwards' => strrev($email),
            'preferred' => 1,
            'added'     => now(),
        ]);

        return $userId;
    }

    private function addMembership(int $userId, int $groupId, string $role = Membership::ROLE_MEMBER): void
    {
        DB::table('memberships')->insert([
            'userid'     => $userId,
            'groupid'    => $groupId,
            'role'       => $role,
            'collection' => 'Approved',
            'added'      => now(),
        ]);
    }

    private function createMessage(int $groupId, int $fromuser, string $collection = 'Approved', ?int $heldBy = null): int
    {
        $msgId = DB::table('messages')->insertGetId([
            'subject'  => 'OFFER: Test item (Test Area)',
            'message'  => 'Test item description.',
            'type'     => 'Offer',
            'fromuser' => $fromuser,
            'deleted'  => null,
        ]);

        DB::table('messages_groups')->insert([
            'msgid'      => $msgId,
            'groupid'    => $groupId,
            'collection' => $collection,
            'arrival'    => now(),
            // Per-group hold - the real source of truth. messages.heldby is a
            // dead column nothing writes any more; don't seed it.
            'heldby'     => $heldBy,
        ]);

        return $msgId;
    }

    // ─────────────────────────────────────────────────────────────────────────
    // Returned stats array
    // ─────────────────────────────────────────────────────────────────────────

    /**
     * A pending post that will publish by itself (auto-moderated member, community in the
     * trial) is offered first and the notification says how long there is.
     */
    public function test_self_publishing_post_is_notified_first_and_says_when_it_goes_live(): void
    {
        config([
            'freegle.autoapprove.enabled'       => true,
            'freegle.autoapprove.delay_minutes' => 20,
        ]);

        $group    = $this->createGroup();
        $reviewer = $this->createUser('Moderate');
        $this->addMembership($reviewer, $group);

        // An older pending post from a moderated member: a moderator will deal with it.
        $moderated = $this->createUser();
        $this->addMembership($moderated, $group);
        DB::table('memberships')->where('userid', $moderated)->where('groupid', $group)->update(['ourPostingStatus' => 'MODERATED']);
        $moderatedMsg = $this->createMessage($group, $moderated, 'Pending');
        DB::table('messages_groups')->where('msgid', $moderatedMsg)->update(['arrival' => now()->subMinutes(30)]);

        // A newer pending post from an auto-moderated member, 5 minutes into its 20.
        $auto = $this->createUser();
        $this->addMembership($auto, $group);
        DB::table('memberships')->where('userid', $auto)->where('groupid', $group)->update(['ourPostingStatus' => null]);
        $autoMsg = $this->createMessage($group, $auto, 'Pending');
        DB::table('messages_groups')->where('msgid', $autoMsg)->update(['arrival' => now()->subMinutes(5)]);
        // Automated review has approved it, so it will publish once the wait is up.
        DB::table('messages_automod')->insert([
            'msgid' => $autoMsg, 'groupid' => $group, 'mode' => 'approve', 'chart_version' => '5',
            'verdict' => 'approve', 'end_node' => 'APPROVE', 'reason' => null, 'path' => '[]',
            'created' => now()->subMinutes(5),
        ]);

        $stats = (new MicrovolunteeringNotifyService())->notifyForMessages();

        // One reviewer, one notification per run: it goes to the self-publishing post.
        $this->assertSame(1, $stats['users_notified']);
        $row = DB::table('users_notifications')->where('touser', $reviewer)->where('type', 'Exhort')->first();
        $this->assertNotNull($row);
        $this->assertSame('/microvolunteering/message/' . $autoMsg, $row->url);
        $this->assertStringContainsString('could go live in about 15 minutes', $row->text);
        $this->assertStringContainsString('OFFER: Test item', $row->text);
    }

    public function test_pending_post_waiting_for_a_moderator_keeps_the_plain_wording(): void
    {
        config(['freegle.autoapprove.enabled' => true]);

        $group    = $this->createGroup();
        $reviewer = $this->createUser('Moderate');
        $this->addMembership($reviewer, $group);
        $moderated = $this->createUser();
        $this->addMembership($moderated, $group);
        DB::table('memberships')->where('userid', $moderated)->where('groupid', $group)->update(['ourPostingStatus' => 'MODERATED']);
        $this->createMessage($group, $moderated, 'Pending');

        (new MicrovolunteeringNotifyService())->notifyForMessages();

        $row = DB::table('users_notifications')->where('touser', $reviewer)->where('type', 'Exhort')->first();
        $this->assertNotNull($row);
        $this->assertStringStartsWith('Click here to review:', $row->text);
        $this->assertStringNotContainsString('go live', $row->text);
    }

    public function test_self_publishing_wording_needs_the_trial_to_include_the_community(): void
    {
        config(['freegle.autoapprove.enabled' => false, 'freegle.autoapprove.trial_group_ids' => '']);

        $group    = $this->createGroup();
        $reviewer = $this->createUser('Moderate');
        $this->addMembership($reviewer, $group);
        $auto = $this->createUser();
        $this->addMembership($auto, $group);
        DB::table('memberships')->where('userid', $auto)->where('groupid', $group)->update(['ourPostingStatus' => null]);
        $this->createMessage($group, $auto, 'Pending');

        (new MicrovolunteeringNotifyService())->notifyForMessages();

        $row = DB::table('users_notifications')->where('touser', $reviewer)->where('type', 'Exhort')->first();
        $this->assertNotNull($row);
        $this->assertStringNotContainsString('go live', $row->text);
    }

    public function test_stats_are_all_zero_when_no_messages(): void
    {
        $service = new MicrovolunteeringNotifyService();

        $stats = $service->notifyForMessages();

        $this->assertSame([
            'messages_considered'         => 0,
            'users_notified'              => 0,
            'users_skipped'               => 0,
            'stale_notifications_cleared' => 0,
        ], $stats);
    }

    public function test_stats_reflect_a_single_notification(): void
    {
        $groupId  = $this->createGroup();
        $fromUser = $this->createUser('Basic');
        $reviewer = $this->createUser('Moderate');

        $this->addMembership($fromUser, $groupId);
        $this->addMembership($reviewer, $groupId);

        $this->createMessage($groupId, $fromUser, 'Pending');

        $service = new MicrovolunteeringNotifyService();
        $stats   = $service->notifyForMessages();

        $this->assertSame(1, $stats['messages_considered']);
        $this->assertSame(1, $stats['users_notified']);
        $this->assertSame(0, $stats['users_skipped']);
        $this->assertSame(0, $stats['stale_notifications_cleared']);
    }

    // ─────────────────────────────────────────────────────────────────────────
    // Only posts a member can still vote on
    // ─────────────────────────────────────────────────────────────────────────

    /**
     * 121778084 was withdrawn on 5 September and a Bromley member was asked to
     * review it the next morning; the vote was refused with a 403 (SR-DYS36).
     */
    public function test_a_withdrawn_post_notifies_nobody(): void
    {
        $groupId  = $this->createGroup();
        $fromUser = $this->createUser('Basic');
        $reviewer = $this->createUser('Basic');
        $this->addMembership($fromUser, $groupId);
        $this->addMembership($reviewer, $groupId);

        $msgId = $this->createMessage($groupId, $fromUser, 'Approved');
        DB::table('messages_outcomes')->insert(['msgid' => $msgId, 'outcome' => 'Withdrawn', 'timestamp' => now()]);

        $stats = (new MicrovolunteeringNotifyService())->notifyForMessages();

        $this->assertSame(0, $stats['users_notified']);
        $this->assertSame(0, DB::table('users_notifications')->where('touser', $reviewer)->count());
    }

    /**
     * A rippled copy retracted from a group keeps its arrival time, so without this
     * the group's members were asked about a post that is no longer on it.
     */
    public function test_a_copy_removed_from_a_group_notifies_nobody_there(): void
    {
        $groupId  = $this->createGroup();
        $fromUser = $this->createUser('Basic');
        $reviewer = $this->createUser('Basic');
        $this->addMembership($fromUser, $groupId);
        $this->addMembership($reviewer, $groupId);

        $msgId = $this->createMessage($groupId, $fromUser, 'Approved');
        DB::table('messages_groups')->where('msgid', $msgId)->update(['deleted' => 1]);

        $stats = (new MicrovolunteeringNotifyService())->notifyForMessages();

        $this->assertSame(0, $stats['users_notified']);
    }

    public function test_a_rejected_copy_notifies_nobody(): void
    {
        $groupId  = $this->createGroup();
        $fromUser = $this->createUser('Basic');
        $reviewer = $this->createUser('Basic');
        $this->addMembership($fromUser, $groupId);
        $this->addMembership($reviewer, $groupId);

        $this->createMessage($groupId, $fromUser, 'Rejected');

        $stats = (new MicrovolunteeringNotifyService())->notifyForMessages();

        $this->assertSame(0, $stats['users_notified']);
    }

    // ─────────────────────────────────────────────────────────────────────────
    // CANDIDATES_PER_MESSAGE cap (array_rand branch)
    // ─────────────────────────────────────────────────────────────────────────

    public function test_candidates_are_capped_at_ten_per_message(): void
    {
        $groupId  = $this->createGroup();
        $fromUser = $this->createUser('Basic');
        $this->addMembership($fromUser, $groupId);

        for ($i = 0; $i < 15; $i++) {
            $reviewer = $this->createUser('Moderate');
            $this->addMembership($reviewer, $groupId);
        }

        $msgId = $this->createMessage($groupId, $fromUser, 'Pending');

        $service = new MicrovolunteeringNotifyService();
        $stats   = $service->notifyForMessages();

        $this->assertSame(10, $stats['users_notified']);

        $inserted = DB::table('users_notifications')
            ->where('type', 'Exhort')
            ->where('url', '/microvolunteering/message/' . $msgId)
            ->count();
        $this->assertSame(10, $inserted);
    }

    // ─────────────────────────────────────────────────────────────────────────
    // alreadyNotifiedToday — cross-message exclusion
    // ─────────────────────────────────────────────────────────────────────────

    public function test_user_notified_about_another_message_today_is_excluded_from_new_message(): void
    {
        $groupId  = $this->createGroup();
        $fromUser = $this->createUser('Basic');
        $reviewer = $this->createUser('Moderate');

        $this->addMembership($fromUser, $groupId);
        $this->addMembership($reviewer, $groupId);

        // Reviewer already got an Exhort notification today about a different message.
        DB::table('users_notifications')->insert([
            'touser'    => $reviewer,
            'type'      => 'Exhort',
            'url'       => '/microvolunteering/message/999999',
            'timestamp' => now(),
        ]);

        $msgId = $this->createMessage($groupId, $fromUser, 'Pending');

        $service = new MicrovolunteeringNotifyService();
        $stats   = $service->notifyForMessages();

        $this->assertSame(1, $stats['messages_considered']);
        $this->assertSame(0, $stats['users_notified']);
        $this->assertSame(0, $stats['users_skipped']);

        $this->assertDatabaseMissing('users_notifications', [
            'touser' => $reviewer,
            'url'    => '/microvolunteering/message/' . $msgId,
        ]);
    }

    // ─────────────────────────────────────────────────────────────────────────
    // Per-group hold (messages_groups.heldby) - a hold on one rippled-to
    // group must not affect the review invitation for the same post's
    // unheld copy on a different group, and must still suppress it on the
    // held group itself.
    // ─────────────────────────────────────────────────────────────────────────

    public function test_hold_on_one_group_does_not_suppress_notification_for_unheld_group(): void
    {
        $groupA    = $this->createGroup();
        $groupB    = $this->createGroup();
        $fromUser  = $this->createUser('Basic');
        // Separate reviewers per group, each a member of only their own group,
        // so notifiedThisRun dedup cannot mask a bug that lets B's held row
        // into the candidate set: if it does, reviewerB gets notified too.
        $reviewerA = $this->createUser('Moderate');
        $reviewerB = $this->createUser('Moderate');
        $holder    = $this->createUser('Moderate');

        $this->addMembership($fromUser, $groupA);
        $this->addMembership($reviewerA, $groupA);
        $this->addMembership($reviewerB, $groupB);

        $msgId = DB::table('messages')->insertGetId([
            'subject'  => 'OFFER: Test item (Test Area)',
            'message'  => 'Test item description.',
            'type'     => 'Offer',
            'fromuser' => $fromUser,
            'deleted'  => null,
        ]);

        // Same message, rippled to two groups: held on B only, A untouched.
        DB::table('messages_groups')->insert([
            'msgid'      => $msgId,
            'groupid'    => $groupA,
            'collection' => 'Pending',
            'arrival'    => now(),
            'heldby'     => null,
        ]);
        DB::table('messages_groups')->insert([
            'msgid'      => $msgId,
            'groupid'    => $groupB,
            'collection' => 'Pending',
            'arrival'    => now(),
            'heldby'     => $holder,
        ]);

        $service = new MicrovolunteeringNotifyService();
        $stats   = $service->notifyForMessages();

        // Group B's row is filtered out of the candidate set before the loop
        // even runs - it never becomes a "considered" message at all.
        $this->assertSame(1, $stats['messages_considered']);
        $this->assertSame(1, $stats['users_notified']);

        $this->assertDatabaseHas('users_notifications', [
            'touser' => $reviewerA,
            'type'   => 'Exhort',
            'url'    => '/microvolunteering/message/' . $msgId,
        ]);
        $this->assertDatabaseMissing('users_notifications', [
            'touser' => $reviewerB,
            'type'   => 'Exhort',
            'url'    => '/microvolunteering/message/' . $msgId,
        ]);
    }

    // ─────────────────────────────────────────────────────────────────────────
    // users_skipped++ for the per-message MAX_PER_USER existing-count check
    // (distinct from the alreadyNotifiedToday pool-filter path: the existing
    // rows here are deliberately outside the 24h window so the reviewer stays
    // eligible in the pool and is only rejected by the per-candidate count).
    // ─────────────────────────────────────────────────────────────────────────

    public function test_users_skipped_increments_when_existing_notifications_for_this_message_hit_cap(): void
    {
        $groupId  = $this->createGroup();
        $fromUser = $this->createUser('Basic');
        $reviewer = $this->createUser('Moderate');

        $this->addMembership($fromUser, $groupId);
        $this->addMembership($reviewer, $groupId);

        $msgId = $this->createMessage($groupId, $fromUser, 'Pending');
        $url   = '/microvolunteering/message/' . $msgId;

        for ($i = 0; $i < 3; $i++) {
            DB::table('users_notifications')->insert([
                'touser'    => $reviewer,
                'type'      => 'Exhort',
                'url'       => $url,
                'timestamp' => now()->subDays(2),
            ]);
        }

        $service = new MicrovolunteeringNotifyService();
        $stats   = $service->notifyForMessages();

        $this->assertSame(0, $stats['users_notified']);
        $this->assertSame(1, $stats['users_skipped']);

        $this->assertSame(3, DB::table('users_notifications')
            ->where('touser', $reviewer)->where('url', $url)->count());
    }

    // ─────────────────────────────────────────────────────────────────────────
    // Dry-run branch of markStaleReviewedNotificationsSeen (SELECT COUNT, no UPDATE)
    // ─────────────────────────────────────────────────────────────────────────

    public function test_dry_run_counts_stale_notifications_without_clearing_them(): void
    {
        $groupId  = $this->createGroup();
        $fromUser = $this->createUser('Basic');
        $reviewer = $this->createUser('Moderate');

        $this->addMembership($fromUser, $groupId);
        $this->addMembership($reviewer, $groupId);

        $msgId = $this->createMessage($groupId, $fromUser, 'Pending');

        DB::table('microactions')->insert([
            'actiontype'     => 'CheckMessage',
            'userid'         => $reviewer,
            'msgid'          => $msgId,
            'result'         => 'Approve',
            'score_negative' => 0,
        ]);

        $notifId = DB::table('users_notifications')->insertGetId([
            'touser' => $reviewer,
            'type'   => 'Exhort',
            'url'    => '/microvolunteering/message/' . $msgId,
        ]);

        $service = new MicrovolunteeringNotifyService();
        $stats   = $service->notifyForMessages(dryRun: true);

        $this->assertSame(1, $stats['stale_notifications_cleared']);

        $this->assertDatabaseHas('users_notifications', [
            'id'   => $notifId,
            'seen' => 0,
        ]);
    }

    public function test_non_dry_run_actually_clears_stale_notifications_and_matches_stat(): void
    {
        $groupId  = $this->createGroup();
        $fromUser = $this->createUser('Basic');
        $reviewer = $this->createUser('Moderate');

        $this->addMembership($fromUser, $groupId);
        $this->addMembership($reviewer, $groupId);

        $msgId = $this->createMessage($groupId, $fromUser, 'Pending');

        DB::table('microactions')->insert([
            'actiontype'     => 'CheckMessage',
            'userid'         => $reviewer,
            'msgid'          => $msgId,
            'result'         => 'Approve',
            'score_negative' => 0,
        ]);

        $notifId = DB::table('users_notifications')->insertGetId([
            'touser' => $reviewer,
            'type'   => 'Exhort',
            'url'    => '/microvolunteering/message/' . $msgId,
        ]);

        $service = new MicrovolunteeringNotifyService();
        $stats   = $service->notifyForMessages();

        $this->assertSame(1, $stats['stale_notifications_cleared']);

        $this->assertDatabaseHas('users_notifications', [
            'id'   => $notifId,
            'seen' => 1,
        ]);
    }

    /**
     * The candidate query must not correlate users_notifications to the message at all.
     *
     * It used to, as a LEFT JOIN on `url LIKE CONCAT('/microvolunteering/message/',
     * messages.id)`. A value computed per row cannot use the url index, so it scanned;
     * rewriting it as `=` made the index eligible and made things far worse, because a url
     * ref lookup is costed at the whole table while that index reports cardinality 1, so
     * every one of ~40k outer rows was range-checked and rejected. It never completed once
     * and the five-minute schedule stacked 18 copies against production on 2026-09-13.
     *
     * Constants are the fix: an IN list of complete urls is a ref lookup per value.
     * Measured on production, 17.03s for the joined form against 1.00s for this one, with
     * a result set identical row for row.
     */
    public function test_the_candidate_query_does_not_correlate_notifications_per_row(): void
    {
        $groupId  = $this->createGroup();
        $fromUser = $this->createUser('Basic');
        $this->addMembership($fromUser, $groupId);
        $this->createMessage($groupId, $fromUser, 'Pending');

        $joined = [];
        $constantLookup = [];
        DB::listen(function ($query) use (&$joined, &$constantLookup) {
            if (stripos($query->sql, 'LEFT JOIN users_notifications') !== false) {
                $joined[] = $query->sql;
            }

            if (stripos($query->sql, 'from users_notifications') !== false
                && stripos($query->sql, 'url in (') !== false) {
                $constantLookup[] = $query->sql;
            }
        });

        (new MicrovolunteeringNotifyService())->notifyForMessages();

        $this->assertEmpty(
            $joined,
            'the candidate query must not join users_notifications: a per-row correlation on url cannot use its index'
        );
        $this->assertNotEmpty(
            $constantLookup,
            'the already-notified exclusion must be a constant url lookup'
        );
        $this->assertDoesNotMatchRegularExpression(
            "/url\s*(=|LIKE)\s*CONCAT\(/i",
            $constantLookup[0],
            'the exclusion lookup must pass whole urls, not build them per row'
        );
    }

    /**
     * Behaviour guard for the same change: a message that already has its own Exhort
     * notification must stay out of the candidate set.
     */
    public function test_message_with_its_own_notification_is_not_considered_again(): void
    {
        $groupId  = $this->createGroup();
        $fromUser = $this->createUser('Basic');
        $reviewer = $this->createUser('Moderate');
        $this->addMembership($fromUser, $groupId);
        $this->addMembership($reviewer, $groupId);

        $msgId = $this->createMessage($groupId, $fromUser, 'Pending');

        DB::table('users_notifications')->insert([
            'touser'    => $reviewer,
            'type'      => 'Exhort',
            'url'       => '/microvolunteering/message/' . $msgId,
            'timestamp' => now(),
        ]);

        $stats = (new MicrovolunteeringNotifyService())->notifyForMessages();

        $this->assertSame(0, $stats['messages_considered'], 'a message already exhorted must not be offered again');
    }

    /**
     * Only a post automated review has approved will publish by itself. One it held, or has
     * not decided yet, waits for a moderator and gets the ordinary wording - and the ordinary
     * place in the queue.
     */
    public function test_a_post_automated_review_held_keeps_the_plain_wording(): void
    {
        config(['freegle.autoapprove.enabled' => true, 'freegle.autoapprove.delay_minutes' => 20]);

        $group    = $this->createGroup();
        $reviewer = $this->createUser('Moderate');
        $this->addMembership($reviewer, $group);
        $auto = $this->createUser();
        $this->addMembership($auto, $group);
        DB::table('memberships')->where('userid', $auto)->where('groupid', $group)->update(['ourPostingStatus' => null]);
        $autoMsg = $this->createMessage($group, $auto, 'Pending');
        DB::table('messages_groups')->where('msgid', $autoMsg)->update(['arrival' => now()->subMinutes(5)]);
        DB::table('messages_automod')->insert([
            'msgid' => $autoMsg, 'groupid' => $group, 'mode' => 'approve', 'chart_version' => '5',
            'verdict' => 'hold', 'end_node' => 'HOLD_MONEY', 'reason' => 'Asks for money', 'path' => '[]',
            'created' => now()->subMinutes(4),
        ]);

        (new MicrovolunteeringNotifyService())->notifyForMessages();

        $row = DB::table('users_notifications')->where('touser', $reviewer)->where('type', 'Exhort')->first();
        $this->assertNotNull($row);
        $this->assertStringStartsWith('Click here to review', $row->text);
        $this->assertStringNotContainsString('could go live', $row->text);
    }

    /**
     * The cron publishes only on an approve recorded in approve mode, and never a copy a
     * moderator has sent back, so neither may be announced as about to go live.
     */
    public function test_a_shadow_approve_or_a_sent_back_post_keeps_the_plain_wording(): void
    {
        config(['freegle.autoapprove.enabled' => true, 'freegle.autoapprove.delay_minutes' => 20]);

        foreach (['shadow decision' => ['shadow', 0], 'sent back' => ['approve', 1]] as $label => [$mode, $needsModerator]) {
            $group    = $this->createGroup();
            $reviewer = $this->createUser('Moderate');
            $this->addMembership($reviewer, $group);
            $auto = $this->createUser();
            $this->addMembership($auto, $group);
            DB::table('memberships')->where('userid', $auto)->where('groupid', $group)->update(['ourPostingStatus' => null]);
            $autoMsg = $this->createMessage($group, $auto, 'Pending');
            DB::table('messages_groups')->where('msgid', $autoMsg)
                ->update(['arrival' => now()->subMinutes(5), 'needs_moderator' => $needsModerator]);
            DB::table('messages_automod')->insert([
                'msgid' => $autoMsg, 'groupid' => $group, 'mode' => $mode, 'chart_version' => '5',
                'verdict' => 'approve', 'end_node' => 'APPROVE', 'reason' => null, 'path' => '[]',
                'created' => now()->subMinutes(4),
            ]);

            (new MicrovolunteeringNotifyService())->notifyForMessages();

            $row = DB::table('users_notifications')->where('touser', $reviewer)->where('type', 'Exhort')->first();
            $this->assertNotNull($row, $label);
            $this->assertStringNotContainsString('could go live', $row->text, $label);
        }
    }

    public function test_a_content_check_or_edit_in_the_same_second_as_the_decision_keeps_the_plain_wording(): void
    {
        config(['freegle.autoapprove.enabled' => true, 'freegle.autoapprove.delay_minutes' => 20]);

        $group    = $this->createGroup();
        $reviewer = $this->createUser('Moderate');
        $this->addMembership($reviewer, $group);
        $auto = $this->createUser();
        $this->addMembership($auto, $group);
        DB::table('memberships')->where('userid', $auto)->where('groupid', $group)->update(['ourPostingStatus' => null]);
        $autoMsg = $this->createMessage($group, $auto, 'Pending');
        $decided = now()->subMinutes(4)->startOfSecond();
        DB::table('messages_groups')->where('msgid', $autoMsg)->update([
            'arrival' => now()->subMinutes(5),
            'contentcheck_checked_at' => $decided,
        ]);
        DB::table('messages_automod')->insert([
            'msgid' => $autoMsg, 'groupid' => $group, 'mode' => 'approve', 'chart_version' => '5',
            'verdict' => 'approve', 'end_node' => 'APPROVE', 'reason' => null, 'path' => '[]',
            'created' => $decided,
        ]);

        (new MicrovolunteeringNotifyService())->notifyForMessages();

        $row = DB::table('users_notifications')->where('touser', $reviewer)->where('type', 'Exhort')->first();
        $this->assertNotNull($row);
        $this->assertStringNotContainsString('could go live', $row->text, 'the clean cron needs the decision strictly newer than the check, so this post will not publish');
    }

    public function test_a_post_automated_review_has_not_decided_keeps_the_plain_wording(): void
    {
        config(['freegle.autoapprove.enabled' => true, 'freegle.autoapprove.delay_minutes' => 20]);

        $group    = $this->createGroup();
        $reviewer = $this->createUser('Moderate');
        $this->addMembership($reviewer, $group);
        $auto = $this->createUser();
        $this->addMembership($auto, $group);
        DB::table('memberships')->where('userid', $auto)->where('groupid', $group)->update(['ourPostingStatus' => null]);
        $autoMsg = $this->createMessage($group, $auto, 'Pending');
        DB::table('messages_groups')->where('msgid', $autoMsg)->update(['arrival' => now()->subMinutes(5)]);

        (new MicrovolunteeringNotifyService())->notifyForMessages();

        $row = DB::table('users_notifications')->where('touser', $reviewer)->where('type', 'Exhort')->first();
        $this->assertNotNull($row);
        $this->assertStringNotContainsString('could go live', $row->text);
    }
}
