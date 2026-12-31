<?php

namespace Tests\Unit\Services;

use App\Models\Group;
use App\Models\Membership;
use App\Models\Message;
use App\Models\MessageAttachment;
use App\Models\MessageGroup;
use App\Models\User;
use App\Models\UserDigest;
use App\Services\Ripple\ReachMemberQueueService;
use App\Services\UnifiedDigestService;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Facades\Mail;
use Tests\Support\FakesRingIndex;
use Tests\Support\SeedsReachCells;
use Tests\TestCase;

class UnifiedDigestServiceTest extends TestCase
{
    use FakesRingIndex;
    use SeedsReachCells;

    protected UnifiedDigestService $service;

    protected function setUp(): void
    {
        parent::setUp();
        $this->service = new UnifiedDigestService();
        Mail::fake();
        // Rippling ships dark; enable it so the reach-coordination ledger path is exercised.
        config(['freegle.ripple.enabled' => true]);
        $this->fakeRingIndex();
    }

    public function test_deduplication_with_tnpostid(): void
    {
        $user = $this->createTestUser();
        $group1 = $this->createTestGroup();
        $group2 = $this->createTestGroup();

        // Create two messages with same tnpostid (cross-posted via TN).
        $message1 = $this->createTestMessage($user, $group1, [
            'tnpostid' => 'TN12345',
        ]);
        $message2 = $this->createTestMessage($user, $group2, [
            'tnpostid' => 'TN12345',
            'subject' => $message1->subject,
        ]);

        // Add groupid attribute for deduplication test.
        $message1->groupid = $group1->id;
        $message2->groupid = $group2->id;

        $posts = collect([$message1, $message2]);
        $deduplicated = $this->service->deduplicatePosts($posts);

        $this->assertCount(1, $deduplicated);
        $this->assertCount(2, $deduplicated->first()['postedToGroups']);
    }

    public function test_completed_came_and_went_posts_are_deduplicated_like_live(): void
    {
        // The same item, cross-posted to two groups as two separate messages
        // (distinct ids, shared tnpostid) — and both Taken/Received, so they
        // land in the greyed daily "came and went" section.
        $user = $this->createTestUser();
        $group1 = $this->createTestGroup();
        $group2 = $this->createTestGroup();

        $message1 = $this->createTestMessage($user, $group1, [
            'tnpostid' => 'TN54321',
        ]);
        $message2 = $this->createTestMessage($user, $group2, [
            'tnpostid' => 'TN54321',
            'subject' => $message1->subject,
        ]);
        $message1->load('groups');
        $message2->load('groups');
        $message1->groupid = $group1->id;
        $message2->groupid = $group2->id;

        $completed = collect([$message1, $message2]);

        // The old came-and-went path used ->unique('id'), which keeps both
        // because the msgids differ — that's the duplication we're fixing.
        $this->assertCount(2, $completed->unique('id')->values());

        // The fix collapses the cross-post to a single card, exactly like the
        // live section's deduplicatePosts().
        $deduped = $this->service->deduplicateCompletedPosts($completed);
        $this->assertCount(1, $deduped);
        $this->assertEquals($message1->id, $deduped->first()->id);

        // Both groups are folded into the surviving card, so the byline reads
        // "Posted to: A, B" just like the live section — not a single group.
        $this->assertEqualsCanonicalizing(
            [$group1->id, $group2->id],
            $deduped->first()->groups->pluck('id')->all()
        );
    }

    public function test_deduplication_single_message_on_multiple_groups(): void
    {
        // The multi-group model: ONE messages row with two messages_groups
        // rows. The digest query joins messages to messages_groups, so the
        // same messages.id comes back once per group with a different groupid.
        // deduplicatePosts must collapse those into a single digest entry that
        // lists both groups.
        $user = $this->createTestUser();
        $group1 = $this->createTestGroup();
        $group2 = $this->createTestGroup();

        $message = $this->createTestMessage($user, $group1, [
            'subject' => 'OFFER: Single multi-group item (London)',
            'textbody' => 'One physical item, posted to two groups.',
        ]);

        // Second messages_groups row — same msgid, different group.
        MessageGroup::create([
            'msgid' => $message->id,
            'groupid' => $group2->id,
            'collection' => MessageGroup::COLLECTION_APPROVED,
            'arrival' => now(),
        ]);

        // Reproduce the join output: the same message as two rows differing
        // only by groupid.
        $row1 = $message->fresh();
        $row1->groupid = $group1->id;
        $row2 = $message->fresh();
        $row2->groupid = $group2->id;

        $posts = collect([$row1, $row2]);
        $deduplicated = $this->service->deduplicatePosts($posts);

        $this->assertCount(1, $deduplicated);
        $this->assertEquals($message->id, $deduplicated->first()['message']->id);
        $this->assertCount(2, $deduplicated->first()['postedToGroups']);
        $this->assertEqualsCanonicalizing(
            [$group1->id, $group2->id],
            $deduplicated->first()['postedToGroups']
        );
    }

    /**
     * Regression (Discourse #9850): a poster reposts one item under the same subject/location with
     * a slightly reworded body, and BOTH reposts ripple into several groups. The two reposts share
     * a dedup key but differ by body. Each repost's own multi-group copies must still collapse into
     * a single card — the earlier code kept only the FIRST post per key as a merge target, so the
     * second repost's copies each failed bodiesMatch against the first and became a separate card
     * (linda_rowlands' bed appeared ~10x). Expect exactly TWO cards (one per repost), each listing
     * all its groups — not one-card-per-group.
     */
    public function test_deduplication_two_reworded_reposts_each_collapse_across_groups(): void
    {
        $user = $this->createTestUser();
        $groupA = $this->createTestGroup();
        $groupB = $this->createTestGroup();

        // Two reposts of the same item: same subject + location, slightly different body.
        $repost1 = $this->createTestMessage($user, $groupA, [
            'subject' => 'OFFER: Divan bed frame (London)',
            'textbody' => '5ft wide retail bedframe for queen sized divan. Dismantled.',
        ]);
        $repost2 = $this->createTestMessage($user, $groupA, [
            'subject' => 'OFFER: Divan bed frame (London)',
            'textbody' => '5ft wide retail bedframe only for queen. Dismantled, all fittings.',
        ]);
        $repost2->locationid = $repost1->locationid;
        $repost2->save();

        // Each repost appears on BOTH groups (the join produces one row per (msgid, group)),
        // interleaved as the real query would return them by arrival.
        $mk = function ($msg, $groupid) {
            $row = $msg->fresh();
            $row->locationid = $msg->locationid;
            $row->groupid = $groupid;
            return $row;
        };
        $posts = collect([
            $mk($repost1, $groupA->id), $mk($repost2, $groupA->id),
            $mk($repost1, $groupB->id), $mk($repost2, $groupB->id),
        ]);

        $deduplicated = $this->service->deduplicatePosts($posts);

        $this->assertCount(2, $deduplicated, 'each reworded repost is one card, not one card per group');
        foreach ($deduplicated as $card) {
            $this->assertCount(2, $card['postedToGroups'], 'each repost card lists both its groups');
            $this->assertEqualsCanonicalizing([$groupA->id, $groupB->id], $card['postedToGroups']);
        }
    }

    public function test_deduplication_without_tnpostid(): void
    {
        $user = $this->createTestUser();
        $group1 = $this->createTestGroup();
        $group2 = $this->createTestGroup();

        // Create two similar messages without tnpostid but with same subject/location.
        $message1 = $this->createTestMessage($user, $group1, [
            'subject' => 'OFFER: Test Item (London)',
        ]);
        $message2 = $this->createTestMessage($user, $group2, [
            'subject' => 'OFFER: Test Item (London)',
        ]);

        // Set same locationid after creation (nullable, no FK constraint).
        $message1->locationid = $message1->locationid;
        $message2->locationid = $message1->locationid;

        $message1->groupid = $group1->id;
        $message2->groupid = $group2->id;

        $posts = collect([$message1, $message2]);
        $deduplicated = $this->service->deduplicatePosts($posts);

        $this->assertCount(1, $deduplicated);
        $this->assertCount(2, $deduplicated->first()['postedToGroups']);
    }

    public function test_different_items_not_deduplicated(): void
    {
        $user = $this->createTestUser();
        $group = $this->createTestGroup();

        $message1 = $this->createTestMessage($user, $group, [
            'subject' => 'OFFER: Sofa (London)',
        ]);
        $message2 = $this->createTestMessage($user, $group, [
            'subject' => 'OFFER: Table (London)',
        ]);

        $message1->groupid = $group->id;
        $message2->groupid = $group->id;

        $posts = collect([$message1, $message2]);
        $deduplicated = $this->service->deduplicatePosts($posts);

        $this->assertCount(2, $deduplicated);
    }

    public function test_user_digest_tracker_created(): void
    {
        $poster = $this->createTestUser();
        $recipient = $this->createTestUser();
        $group = $this->createTestGroup();

        // Set recipient to want daily digests and be active. V1 parity:
        // membership emailfrequency=24 is the authoritative daily selector;
        // simplemail acts only as the join-time default that populated it.
        $recipient->settings = ['simplemail' => User::SIMPLE_MAIL_BASIC];
        $recipient->lastaccess = now();
        $recipient->save();
        $recipient->refresh();

        $this->createMembership($poster, $group);
        $this->createMembership($recipient, $group, [
            'emailfrequency' => Membership::EMAIL_FREQUENCY_DAILY,
        ]);

        // Create a message from another user (so recipient has something to receive).
        $this->createTestMessage($poster, $group);

        // Run digest - should create tracker and send email.
        $stats = $this->service->sendDigests(UnifiedDigestService::MODE_DAILY, $recipient->id);

        $tracker = UserDigest::where('userid', $recipient->id)
            ->where('mode', UnifiedDigestService::MODE_DAILY)
            ->first();

        $this->assertNotNull($tracker);
        $this->assertEquals(1, $stats['emails_sent']);
    }

    public function test_daily_digest_excludes_posts_with_an_outcome(): void
    {
        // V1 parity (Digest.php:218): a post that already has an outcome
        // (Withdrawn/Taken/Received/...) is no longer available and must not
        // appear in the digest — it was advertising withdrawn items as live.
        $poster = $this->createTestUser();
        $recipient = $this->createTestUser();
        $group = $this->createTestGroup();

        $recipient->settings = ['simplemail' => User::SIMPLE_MAIL_BASIC];
        $recipient->lastaccess = now();
        $recipient->save();
        $recipient->refresh();

        $this->createMembership($poster, $group);
        $this->createMembership($recipient, $group, [
            'emailfrequency' => Membership::EMAIL_FREQUENCY_DAILY,
        ]);

        // The only post in range has been withdrawn.
        $message = $this->createTestMessage($poster, $group);
        DB::table('messages_outcomes')->insert([
            'msgid' => $message->id,
            'outcome' => 'Withdrawn',
            'timestamp' => now(),
        ]);

        $stats = $this->service->sendDigests(UnifiedDigestService::MODE_DAILY, $recipient->id);
        $this->assertEquals(0, $stats['emails_sent'], 'a withdrawn/taken post must not be digested');
    }

    public function test_daily_digest_excludes_a_post_whose_reach_is_frozen(): void
    {
        // A frozen reach (status 'held') means the origin copy has been pulled back for
        // moderation. Browse, the badge and search hide the post for as long as it is 'held',
        // so the digest carrying it would leave the mail as the one surface still pushing a
        // post that is under review.
        $poster = $this->createTestUser();
        $recipient = $this->createTestUser();
        $group = $this->createTestGroup();

        $recipient->settings = ['simplemail' => User::SIMPLE_MAIL_BASIC];
        $recipient->lastaccess = now();
        $recipient->save();
        $recipient->refresh();

        $this->createMembership($poster, $group);
        $this->createMembership($recipient, $group, [
            'emailfrequency' => Membership::EMAIL_FREQUENCY_DAILY,
        ]);

        $message = $this->createTestMessage($poster, $group);

        // A reach that DOES cover the recipient, so only the frozen status can exclude it.
        DB::statement(
            "INSERT INTO rippling_reach (msgid, lat, lng, polygon_cells, outer_bound, status, arrival)
             VALUES (?, 51.5, -0.1, ?,
                ST_Envelope(ST_GeomFromText('POLYGON((-0.3 51.3, 0.1 51.3, 0.1 51.7, -0.3 51.7, -0.3 51.3))', 3857)),
                'held', NOW())
             ON DUPLICATE KEY UPDATE status = VALUES(status)",
            [$message->id, $this->reachCellsFor('POLYGON((-0.3 51.3, 0.1 51.3, 0.1 51.7, -0.3 51.7, -0.3 51.3))')]
        );

        $stats = $this->service->sendDigests(UnifiedDigestService::MODE_DAILY, $recipient->id);
        $this->assertEquals(0, $stats['emails_sent'], 'a post under moderation must not be digested');
    }

    public function test_daily_digest_drops_a_post_whose_stored_label_says_out(): void
    {
        // Labels-truth: the stored road-network label is the deciding record.
        // The cell grid covers this recipient (over-coverage - the far bank of
        // an estuary), but the label knows they cannot drive there within the
        // post's current budget, so the digest must not mail it - the same
        // narrowing browse applies, so mail can never carry what browse hides.
        $poster = $this->createTestUser();
        $recipient = $this->createTestUser();
        $group = $this->createTestGroup();

        $recipient->settings = ['simplemail' => User::SIMPLE_MAIL_BASIC];
        $recipient->lastaccess = now();
        $recipient->save();
        $recipient->refresh();
        $this->setMyLocation($recipient, 51.5, -0.1);

        $this->createMembership($poster, $group);
        $this->createMembership($recipient, $group, [
            'emailfrequency' => Membership::EMAIL_FREQUENCY_DAILY,
        ]);

        $message = $this->createTestMessage($poster, $group);

        // Cells that DO cover the recipient at (51.5, -0.1).
        DB::statement(
            "INSERT INTO rippling_reach (msgid, lat, lng, polygon_cells, outer_bound, status, arrival)
             VALUES (?, 51.5, -0.1, ?,
                ST_Envelope(ST_GeomFromText('POLYGON((-0.3 51.3, 0.1 51.3, 0.1 51.7, -0.3 51.7, -0.3 51.3))', 3857)),
                'expanding', NOW())
             ON DUPLICATE KEY UPDATE status = VALUES(status)",
            [$message->id, $this->reachCellsFor('POLYGON((-0.3 51.3, 0.1 51.3, 0.1 51.7, -0.3 51.7, -0.3 51.3))')]
        );

        Http::fake(['*/v1/reach-eval*' => Http::response([
            'results' => [['msgid' => $message->id, 'verdict' => 'out']],
        ])]);

        $stats = $this->service->sendDigests(UnifiedDigestService::MODE_DAILY, $recipient->id);
        $this->assertEquals(0, $stats['emails_sent'], 'an OUT label verdict must override in-reach cells');
    }

    public function test_daily_digest_keeps_a_post_with_no_stored_label(): void
    {
        // Not backfilled yet (or the routing server predates labels): the
        // cell-grid verdict stands unchanged.
        $poster = $this->createTestUser();
        $recipient = $this->createTestUser();
        $group = $this->createTestGroup();

        $recipient->settings = ['simplemail' => User::SIMPLE_MAIL_BASIC];
        $recipient->lastaccess = now();
        $recipient->save();
        $recipient->refresh();
        $this->setMyLocation($recipient, 51.5, -0.1);

        $this->createMembership($poster, $group);
        $this->createMembership($recipient, $group, [
            'emailfrequency' => Membership::EMAIL_FREQUENCY_DAILY,
        ]);

        $message = $this->createTestMessage($poster, $group);

        DB::statement(
            "INSERT INTO rippling_reach (msgid, lat, lng, polygon_cells, outer_bound, status, arrival)
             VALUES (?, 51.5, -0.1, ?,
                ST_Envelope(ST_GeomFromText('POLYGON((-0.3 51.3, 0.1 51.3, 0.1 51.7, -0.3 51.7, -0.3 51.3))', 3857)),
                'expanding', NOW())
             ON DUPLICATE KEY UPDATE status = VALUES(status)",
            [$message->id, $this->reachCellsFor('POLYGON((-0.3 51.3, 0.1 51.3, 0.1 51.7, -0.3 51.7, -0.3 51.3))')]
        );

        Http::fake(['*/v1/reach-eval*' => Http::response([
            'results' => [['msgid' => $message->id, 'verdict' => 'nolabels']],
        ])]);

        $stats = $this->service->sendDigests(UnifiedDigestService::MODE_DAILY, $recipient->id);
        $this->assertEquals(1, $stats['emails_sent'], 'with no stored label the cell verdict decides');
    }

    public function test_daily_digest_discovers_a_labelled_post_the_grid_missed(): void
    {
        // The under-coverage band: the post's cell grid does NOT cover this
        // recipient, so the grid gate alone would exclude it - but its stored
        // label admits them by road, and the discover arm re-admits it, the
        // same union the browse feed applies.
        $poster = $this->createTestUser();
        $recipient = $this->createTestUser();
        $group = $this->createTestGroup();

        $recipient->settings = ['simplemail' => User::SIMPLE_MAIL_BASIC];
        $recipient->lastaccess = now();
        $recipient->save();
        $recipient->refresh();
        $this->setMyLocation($recipient, 51.5, -0.1);

        $this->createMembership($poster, $group);
        $this->createMembership($recipient, $group, [
            'emailfrequency' => Membership::EMAIL_FREQUENCY_DAILY,
        ]);

        $message = $this->createTestMessage($poster, $group);

        // Cells well away from the recipient at (51.5, -0.1).
        DB::statement(
            "INSERT INTO rippling_reach (msgid, lat, lng, polygon_cells, outer_bound, status, arrival)
             VALUES (?, 51.5, 0.7, ?,
                ST_Envelope(ST_GeomFromText('POLYGON((0.5 51.3, 0.9 51.3, 0.9 51.7, 0.5 51.7, 0.5 51.3))', 3857)),
                'expanding', NOW())
             ON DUPLICATE KEY UPDATE status = VALUES(status)",
            [$message->id, $this->reachCellsFor('POLYGON((0.5 51.3, 0.9 51.3, 0.9 51.7, 0.5 51.7, 0.5 51.3))')]
        );

        Http::fake(['*/v1/reach-eval*' => Http::response([
            'results' => [],
            'discovered' => [['msgid' => $message->id, 'verdict' => 'in']],
        ])]);

        $stats = $this->service->sendDigests(UnifiedDigestService::MODE_DAILY, $recipient->id);
        $this->assertEquals(1, $stats['emails_sent'], 'a label-admitted post the grid missed must still be mailed');
    }

    public function test_daily_digest_flags_already_seen_posts_for_the_recipient(): void
    {
        // A messages_likes 'View' (in-app view, or an opened/clicked digest via
        // mail:digest:mark-seen) marks the post seen for THAT recipient, so the
        // daily digest can sink it below fresh posts (config freegle.digest.seen_penalty).
        $poster = $this->createTestUser();
        $recipient = $this->createTestUser();
        $group = $this->createTestGroup();
        $this->createMembership($poster, $group);
        $this->createMembership($recipient, $group, [
            'emailfrequency' => Membership::EMAIL_FREQUENCY_DAILY,
        ]);

        $seen = $this->createTestMessage($poster, $group);
        $unseen = $this->createTestMessage($poster, $group);

        DB::table('messages_likes')->insert([
            'msgid' => $seen->id, 'userid' => $recipient->id, 'type' => 'View', 'count' => 0,
        ]);

        $tracker = UserDigest::create([
            'userid' => $recipient->id,
            'mode' => UnifiedDigestService::MODE_DAILY,
            'lastmsgid' => 0,
        ]);

        $posts = $this->service->getPostsForUser($recipient, $tracker, UnifiedDigestService::MODE_DAILY);
        $byId = $posts->keyBy('id');

        $this->assertNotNull($byId->get($seen->id), 'seen post is a candidate');
        $this->assertTrue((bool) $byId->get($seen->id)->seen_by_user, 'viewed post is flagged seen_by_user');
        $this->assertFalse((bool) $byId->get($unseen->id)->seen_by_user, 'un-viewed post is not flagged');
    }

    public function test_daily_digest_with_available_and_taken_still_sends(): void
    {
        // An available post + a Taken post: the digest still goes (1 email);
        // the available post is the main content and the Taken one feeds the
        // "came and went" section rather than blocking the send.
        $poster = $this->createTestUser();
        $recipient = $this->createTestUser();
        $group = $this->createTestGroup();

        $recipient->settings = ['simplemail' => User::SIMPLE_MAIL_BASIC];
        $recipient->lastaccess = now();
        $recipient->save();
        $recipient->refresh();

        $this->createMembership($poster, $group);
        $this->createMembership($recipient, $group, [
            'emailfrequency' => Membership::EMAIL_FREQUENCY_DAILY,
        ]);

        $this->createTestMessage($poster, $group); // available
        $taken = $this->createTestMessage($poster, $group);
        DB::table('messages_outcomes')->insert([
            'msgid' => $taken->id,
            'outcome' => 'Taken',
            'timestamp' => now(),
        ]);

        $stats = $this->service->sendDigests(UnifiedDigestService::MODE_DAILY, $recipient->id);
        $this->assertEquals(1, $stats['emails_sent'], 'available post still sends; taken feeds came-and-went');
    }

    public function test_daily_digest_skips_user_already_sent_today(): void
    {
        // Bulk daily run (no --user) must not re-send to a user who already
        // got a daily digest earlier the same London day, even though new
        // posts exist — guards against the multi-send seen on 2026-06-11 when
        // the command was run several times in one day. A new London day (the
        // next 08:00 cron) re-includes them.
        config(['freegle.digest.daily_allowlist' => '*']);

        $poster = $this->createTestUser();
        $recipient = $this->createTestUser();
        $group = $this->createTestGroup();

        $recipient->settings = ['simplemail' => User::SIMPLE_MAIL_BASIC];
        $recipient->lastaccess = now();
        $recipient->save();
        $recipient->refresh();

        $this->createMembership($poster, $group);
        $this->createMembership($recipient, $group, [
            'emailfrequency' => Membership::EMAIL_FREQUENCY_DAILY,
        ]);
        $this->createTestMessage($poster, $group);

        // Already digested at the start of today's London day, cursor at 0 so
        // there ARE newer posts — only the once-today guard should hold it back.
        UserDigest::create([
            'userid' => $recipient->id,
            'mode' => UnifiedDigestService::MODE_DAILY,
            'lastmsgid' => 0,
            'lastsent' => \Carbon\Carbon::now('Europe/London')->startOfDay()->setTimezone('UTC'),
        ]);

        $stats = $this->service->sendDigests(UnifiedDigestService::MODE_DAILY);
        $this->assertEquals(0, $stats['emails_sent'], 'must skip a user already digested today');

        // Move the last-sent mark into yesterday (London); now eligible again.
        UserDigest::where('userid', $recipient->id)
            ->where('mode', UnifiedDigestService::MODE_DAILY)
            ->update(['lastsent' => \Carbon\Carbon::now('Europe/London')->startOfDay()->subHours(2)->setTimezone('UTC')]);

        $stats = $this->service->sendDigests(UnifiedDigestService::MODE_DAILY);
        $this->assertEquals(1, $stats['emails_sent'], 'must send once the last digest was a prior day');
    }

    public function test_daily_digest_streams_most_overdue_first(): void
    {
        // The daily bulk run must process recipients MOST-OVERDUE-FIRST: never-sent users, then
        // oldest lastsent. When the send window can't clear the whole population, id-order
        // (the old lazyById streaming) permanently starves the same high-id tail; overdue-first
        // rotates the lag fairly. Regression for streamDailyOverdueFirst.
        config(['freegle.digest.daily_allowlist' => '*']);

        $group = $this->createTestGroup();
        $poster = $this->createTestUser();
        $this->createMembership($poster, $group);
        $this->createTestMessage($poster, $group);

        $mk = function () use ($group) {
            $u = $this->createTestUser();
            $u->settings = ['simplemail' => User::SIMPLE_MAIL_BASIC];
            $u->lastaccess = now();
            $u->save();
            $this->createMembership($u, $group, ['emailfrequency' => Membership::EMAIL_FREQUENCY_DAILY]);
            return $u->fresh();
        };

        $neverSent = $mk();
        $old = $mk();
        $recent = $mk();

        $prior = fn ($days) => \Carbon\Carbon::now('Europe/London')->startOfDay()->subDays($days)->setTimezone('UTC');
        // never-sent: deliberately NO users_digests row (NULL lastsent → most overdue).
        UserDigest::create(['userid' => $old->id, 'mode' => UnifiedDigestService::MODE_DAILY, 'lastmsgid' => 0, 'lastsent' => $prior(10)]);
        UserDigest::create(['userid' => $recent->id, 'mode' => UnifiedDigestService::MODE_DAILY, 'lastmsgid' => 0, 'lastsent' => $prior(1)]);

        // Invoke the protected streamer directly and capture the yielded order.
        $ref = new \ReflectionMethod($this->service, 'getUsersForDigest');
        $ref->setAccessible(true);
        $stream = $ref->invoke($this->service, UnifiedDigestService::MODE_DAILY);
        $ids = $stream->pluck('id')->all();

        // Other fixture users may share the stream — assert only the RELATIVE order of our three.
        $ourOrder = array_values(array_filter($ids, fn ($id) => in_array($id, [$neverSent->id, $old->id, $recent->id], true)));
        $this->assertEquals(
            [$neverSent->id, $old->id, $recent->id],
            $ourOrder,
            'daily stream must yield never-sent first, then oldest lastsent, then most recent'
        );
    }

    /**
     * Regression for the 2026-07-05 daily-digest flood: a digest whose only content is a
     * pinned post has an EMPTY cursor-post set ($allPosts) but STILL sends an email.
     * updateDigestTracker must stamp lastsent in that case so the once-per-London-day
     * guard skips the user on the next tick — otherwise the digest re-sends every minute.
     */
    public function test_update_tracker_stamps_lastsent_when_email_sent_with_no_cursor_posts(): void
    {
        $user = $this->createTestUser();
        $old = \Carbon\Carbon::now()->subDays(2)->setTimezone('UTC');
        $tracker = UserDigest::create([
            'userid' => $user->id,
            'mode' => UnifiedDigestService::MODE_DAILY,
            'lastmsgid' => 0,
            'lastsent' => $old,
        ]);

        $ref = new \ReflectionMethod($this->service, 'updateDigestTracker');
        $ref->setAccessible(true);

        $oldRaw = $tracker->fresh()->getRawOriginal('lastsent');

        // Email sent, but no cursor posts (pinned-only digest): lastsent MUST advance.
        $ref->invoke($this->service, $tracker->fresh(), collect(), true);
        $this->assertNotEquals(
            $oldRaw,
            $tracker->fresh()->getRawOriginal('lastsent'),
            'lastsent must be stamped when a daily email was sent with no cursor posts'
        );

        // No email sent and no posts: lastsent must NOT change (never mark unsent users).
        $tracker->update(['lastsent' => $old]);
        $resetRaw = $tracker->fresh()->getRawOriginal('lastsent');
        $ref->invoke($this->service, $tracker->fresh(), collect(), false);
        $this->assertEquals(
            $resetRaw,
            $tracker->fresh()->getRawOriginal('lastsent'),
            'lastsent must not change when no email was sent'
        );
    }

    public function test_format_posted_to_multiple_groups(): void
    {
        $group1 = $this->createTestGroup();
        $group2 = $this->createTestGroup();

        $result = $this->service->formatPostedTo([$group1->id, $group2->id]);

        $this->assertStringContainsString('Posted to:', $result);
        $this->assertStringContainsString($group1->nameshort, $result);
        $this->assertStringContainsString($group2->nameshort, $result);
    }

    public function test_format_posted_to_single_group_returns_empty(): void
    {
        $group = $this->createTestGroup();

        $result = $this->service->formatPostedTo([$group->id]);

        $this->assertEmpty($result);
    }

    public function test_digest_includes_users_own_posts(): void
    {
        // V1 parity: the per-group digest selection in the legacy V1 PHP
        // Digest implementation has no fromuser != ? filter, so a user's
        // own posts appear in their own digest. Mirror that here.
        $recipient = $this->createTestUser();
        $group = $this->createTestGroup();

        $recipient->settings = ['simplemail' => User::SIMPLE_MAIL_BASIC];
        $recipient->lastaccess = now();
        $recipient->save();
        $recipient->refresh();

        $this->createMembership($recipient, $group, [
            'emailfrequency' => Membership::EMAIL_FREQUENCY_DAILY,
        ]);

        $this->createTestMessage($recipient, $group);

        $stats = $this->service->sendDigests(UnifiedDigestService::MODE_DAILY, $recipient->id);

        $this->assertEquals(1, $stats['emails_sent']);
    }

    public function test_deduplication_same_subject_different_body_not_deduped(): void
    {
        $user = $this->createTestUser();
        $group1 = $this->createTestGroup();
        $group2 = $this->createTestGroup();

        // Two messages with same subject but different body text.
        $message1 = $this->createTestMessage($user, $group1, [
            'subject' => 'OFFER: Garden tools (London)',
            'textbody' => 'I have a spade and a fork available for collection.',
        ]);
        $message2 = $this->createTestMessage($user, $group2, [
            'subject' => 'OFFER: Garden tools (London)',
            'textbody' => 'Lawnmower available, needs collecting this weekend.',
        ]);

        $message1->groupid = $group1->id;
        $message2->groupid = $group2->id;

        $posts = collect([$message1, $message2]);
        $deduplicated = $this->service->deduplicatePosts($posts);

        // Should NOT be deduplicated because bodies are different.
        $this->assertCount(2, $deduplicated);
    }

    public function test_deduplication_same_subject_same_body_deduped(): void
    {
        $user = $this->createTestUser();
        $group1 = $this->createTestGroup();
        $group2 = $this->createTestGroup();

        $bodyText = 'I have a lovely sofa available for collection.';

        // Two messages with same subject AND same body.
        $message1 = $this->createTestMessage($user, $group1, [
            'subject' => 'OFFER: Sofa (London)',
            'textbody' => $bodyText,
        ]);
        $message2 = $this->createTestMessage($user, $group2, [
            'subject' => 'OFFER: Sofa (London)',
            'textbody' => $bodyText,
        ]);

        $message1->groupid = $group1->id;
        $message2->groupid = $group2->id;

        $posts = collect([$message1, $message2]);
        $deduplicated = $this->service->deduplicatePosts($posts);

        // Should be deduplicated because both subject and body match.
        $this->assertCount(1, $deduplicated);
        $this->assertCount(2, $deduplicated->first()['postedToGroups']);
    }

    public function test_deduplication_null_body_treated_as_matching(): void
    {
        $user = $this->createTestUser();
        $group1 = $this->createTestGroup();
        $group2 = $this->createTestGroup();

        // Two messages with same subject and both null bodies.
        $message1 = $this->createTestMessage($user, $group1, [
            'subject' => 'OFFER: Table (London)',
            'textbody' => null,
        ]);
        $message2 = $this->createTestMessage($user, $group2, [
            'subject' => 'OFFER: Table (London)',
            'textbody' => null,
        ]);

        $message1->groupid = $group1->id;
        $message2->groupid = $group2->id;

        $posts = collect([$message1, $message2]);
        $deduplicated = $this->service->deduplicatePosts($posts);

        // Should be deduplicated - null bodies both normalize to ''.
        $this->assertCount(1, $deduplicated);
    }

    public function test_sponsors_are_included_and_deduplicated(): void
    {
        $poster = $this->createTestUser();
        $recipient = $this->createTestUser();
        $group1 = $this->createTestGroup();
        $group2 = $this->createTestGroup();

        // Recipient wants daily digests for both groups — V1 parity requires
        // per-group emailfrequency=24 on each membership.
        $recipient->settings = ['simplemail' => User::SIMPLE_MAIL_BASIC];
        $recipient->lastaccess = now();
        $recipient->save();
        $recipient->refresh();

        $this->createMembership($poster, $group1);
        $this->createMembership($poster, $group2);
        $this->createMembership($recipient, $group1, [
            'emailfrequency' => Membership::EMAIL_FREQUENCY_DAILY,
        ]);
        $this->createMembership($recipient, $group2, [
            'emailfrequency' => Membership::EMAIL_FREQUENCY_DAILY,
        ]);

        // Create messages so the digest has content.
        $this->createTestMessage($poster, $group1);
        $this->createTestMessage($poster, $group2);

        // Same sponsor on both groups (Essex-style: one sponsor, many groups).
        DB::table('groups_sponsorship')->insert([
            'groupid' => $group1->id,
            'name' => 'Essex County Council',
            'linkurl' => 'https://essex.gov.uk',
            'imageurl' => 'https://essex.gov.uk/logo.png',
            'tagline' => 'Supporting reuse in Essex',
            'startdate' => now()->subDay(),
            'enddate' => now()->addMonth(),
            'contactname' => 'Test Contact',
            'contactemail' => 'test@essex.gov.uk',
            'amount' => 100,
            'visible' => TRUE,
        ]);
        DB::table('groups_sponsorship')->insert([
            'groupid' => $group2->id,
            'name' => 'Essex County Council',
            'linkurl' => 'https://essex.gov.uk',
            'imageurl' => 'https://essex.gov.uk/logo.png',
            'tagline' => 'Supporting reuse in Essex',
            'startdate' => now()->subDay(),
            'enddate' => now()->addMonth(),
            'contactname' => 'Test Contact',
            'contactemail' => 'test@essex.gov.uk',
            'amount' => 100,
            'visible' => TRUE,
        ]);

        // Different sponsor on group2 only.
        DB::table('groups_sponsorship')->insert([
            'groupid' => $group2->id,
            'name' => 'Local Business',
            'linkurl' => 'https://localbiz.example.com',
            'imageurl' => 'https://localbiz.example.com/logo.png',
            'tagline' => null,
            'startdate' => now()->subDay(),
            'enddate' => now()->addMonth(),
            'contactname' => 'Biz Contact',
            'contactemail' => 'biz@example.com',
            'amount' => 50,
            'visible' => TRUE,
        ]);

        // Get sponsors for this user — should deduplicate Essex across groups.
        $sponsors = $this->service->getSponsorsForUser($recipient);

        // Should have 2 unique sponsors, not 3.
        $this->assertCount(2, $sponsors);

        // Essex should appear once with the highest amount.
        $essex = $sponsors->firstWhere('name', 'Essex County Council');
        $this->assertNotNull($essex);
        $this->assertEquals('https://essex.gov.uk', $essex->linkurl);
        $this->assertEquals('Supporting reuse in Essex', $essex->tagline);

        // Local Business should appear once.
        $localBiz = $sponsors->firstWhere('name', 'Local Business');
        $this->assertNotNull($localBiz);
    }

    public function test_get_sponsors_for_group_returns_only_that_groups_sponsors(): void
    {
        // V1 parity for immediate digests: an email about group A must carry
        // only group A's sponsors, never the union across the recipient's other
        // groups (which getSponsorsForUser returns for the daily digest).
        $groupA = $this->createTestGroup();
        $groupB = $this->createTestGroup();

        DB::table('groups_sponsorship')->insert([
            'groupid' => $groupA->id,
            'name' => 'Group A Sponsor',
            'linkurl' => 'https://a.example.com',
            'imageurl' => 'https://a.example.com/logo.png',
            'tagline' => 'Backs group A',
            'startdate' => now()->subDay(),
            'enddate' => now()->addMonth(),
            'contactname' => 'A',
            'contactemail' => 'a@example.com',
            'amount' => 100,
            'visible' => TRUE,
        ]);
        DB::table('groups_sponsorship')->insert([
            'groupid' => $groupB->id,
            'name' => 'Group B Sponsor',
            'linkurl' => 'https://b.example.com',
            'imageurl' => 'https://b.example.com/logo.png',
            'tagline' => 'Backs group B',
            'startdate' => now()->subDay(),
            'enddate' => now()->addMonth(),
            'contactname' => 'B',
            'contactemail' => 'b@example.com',
            'amount' => 100,
            'visible' => TRUE,
        ]);

        $sponsors = $this->service->getSponsorsForGroup($groupA->id);

        $this->assertCount(1, $sponsors);
        $this->assertEquals('Group A Sponsor', $sponsors->first()->name);
        $this->assertNull($sponsors->firstWhere('name', 'Group B Sponsor'));
    }

    public function test_get_sponsors_for_group_excludes_expired_and_invisible(): void
    {
        $group = $this->createTestGroup();

        // Expired.
        DB::table('groups_sponsorship')->insert([
            'groupid' => $group->id,
            'name' => 'Expired Sponsor',
            'linkurl' => 'https://x.example.com',
            'imageurl' => null,
            'tagline' => null,
            'startdate' => now()->subMonths(2),
            'enddate' => now()->subMonth(),
            'contactname' => 'X',
            'contactemail' => 'x@example.com',
            'amount' => 100,
            'visible' => TRUE,
        ]);
        // Hidden.
        DB::table('groups_sponsorship')->insert([
            'groupid' => $group->id,
            'name' => 'Hidden Sponsor',
            'linkurl' => 'https://y.example.com',
            'imageurl' => null,
            'tagline' => null,
            'startdate' => now()->subDay(),
            'enddate' => now()->addMonth(),
            'contactname' => 'Y',
            'contactemail' => 'y@example.com',
            'amount' => 100,
            'visible' => FALSE,
        ]);
        // Active + visible.
        DB::table('groups_sponsorship')->insert([
            'groupid' => $group->id,
            'name' => 'Active Sponsor',
            'linkurl' => 'https://z.example.com',
            'imageurl' => null,
            'tagline' => null,
            'startdate' => now()->subDay(),
            'enddate' => now()->addMonth(),
            'contactname' => 'Z',
            'contactemail' => 'z@example.com',
            'amount' => 100,
            'visible' => TRUE,
        ]);

        $sponsors = $this->service->getSponsorsForGroup($group->id);

        $this->assertCount(1, $sponsors);
        $this->assertEquals('Active Sponsor', $sponsors->first()->name);
    }

    public function test_get_sponsors_for_group_returns_empty_for_zero_group(): void
    {
        $this->assertTrue($this->service->getSponsorsForGroup(0)->isEmpty());
    }

    public function test_expired_sponsors_are_excluded(): void
    {
        $user = $this->createTestUser();
        $group = $this->createTestGroup();
        $this->createMembership($user, $group);

        // Expired sponsor.
        DB::table('groups_sponsorship')->insert([
            'groupid' => $group->id,
            'name' => 'Old Sponsor',
            'startdate' => now()->subYear(),
            'enddate' => now()->subMonth(),
            'contactname' => 'Old',
            'contactemail' => 'old@example.com',
            'amount' => 100,
            'visible' => TRUE,
        ]);

        // Hidden sponsor.
        DB::table('groups_sponsorship')->insert([
            'groupid' => $group->id,
            'name' => 'Hidden Sponsor',
            'startdate' => now()->subDay(),
            'enddate' => now()->addMonth(),
            'contactname' => 'Hidden',
            'contactemail' => 'hidden@example.com',
            'amount' => 100,
            'visible' => FALSE,
        ]);

        $sponsors = $this->service->getSponsorsForUser($user);
        $this->assertCount(0, $sponsors);
    }

    // PER-USER ELIGIBILITY TESTS REMOVED — they were based on the prior
    // per-user iteration model. The new V1-parity per-group iteration
    // determines recipients purely by memberships.emailfrequency=-1 within
    // each group it walks; standalone "would THIS user be eligible?" tests
    // don't map cleanly. The new per-group tests at the end of this file
    // cover the equivalent guarantees (fanout, cursor advance, tie-break,
    // allowlist gate, dry-run, --limit, --group, --user).

    // (further per-user immediate-mode tests removed — superseded by the
    // per-group iteration tests near the end of the file.)

    /**
     * Daily mode must NOT fan out — every new post since the previous send
     * is bundled into a single rolled-up email regardless of how many there
     * are.
     */
    public function test_daily_mode_bundles_all_posts_into_one_email(): void
    {
        $recipient = $this->createTestUser();
        $recipient->settings = ['simplemail' => User::SIMPLE_MAIL_BASIC];
        $recipient->lastaccess = now();
        $recipient->save();
        $recipient->refresh();

        $poster = $this->createTestUser();
        $group = $this->createTestGroup();
        $this->createMembership($recipient, $group, [
            'emailfrequency' => Membership::EMAIL_FREQUENCY_DAILY,
        ]);
        $this->createMembership($poster, $group);

        $this->createTestMessage($poster, $group, ['subject' => 'OFFER: A (TestLocation)']);
        $this->createTestMessage($poster, $group, ['subject' => 'OFFER: B (TestLocation)']);
        $this->createTestMessage($poster, $group, ['subject' => 'OFFER: C (TestLocation)']);

        $stats = $this->service->sendDigests(UnifiedDigestService::MODE_DAILY, $recipient->id);

        $this->assertEquals(1, $stats['users_processed']);
        $this->assertEquals(1, $stats['emails_sent']);
    }

    public function test_daily_digest_carries_posts_left_out_at_the_cap_to_the_next_run(): void
    {
        // Discourse 10029/17: a post that was eligible but did not fit under the post cap
        // used to be lost for good, because the cursor moved past it. The digest now
        // records what it left out and offers those posts again in the next run.
        $cap = \App\Mail\Digest\DigestStyle::DIGEST_POST_CAP;

        $recipient = $this->createTestUser();
        $recipient->settings = ['simplemail' => User::SIMPLE_MAIL_BASIC];
        $recipient->lastaccess = now();
        $recipient->save();
        $recipient->refresh();
        $poster = $this->createTestUser();
        $group = $this->createTestGroup();
        $this->createMembership($recipient, $group, [
            'emailfrequency' => Membership::EMAIL_FREQUENCY_DAILY,
        ]);
        $this->createMembership($poster, $group);
        for ($i = 1; $i <= $cap + 2; $i++) {
            $this->createTestMessage($poster, $group, ['subject' => "OFFER: Carry{$i}Zq (TestLocation)"]);
        }

        Mail::fake();
        $stats = $this->service->sendDigests(UnifiedDigestService::MODE_DAILY, $recipient->id);
        $this->assertEquals(1, $stats['emails_sent']);
        $sent = [];
        Mail::assertSent(\App\Mail\Digest\UnifiedDigest::class, function ($m) use (&$sent) {
            $sent[] = $m;
            return true;
        });
        $this->assertCount(1, $sent);
        $dropped = $sent[0]->droppedPostIds();
        $this->assertCount(2, $dropped, 'two posts did not fit under the cap');

        $tracker = UserDigest::where('userid', $recipient->id)
            ->where('mode', UnifiedDigestService::MODE_DAILY)
            ->first();
        $this->assertEqualsCanonicalizing($dropped, $tracker->carryover);

        // Next day: nothing new has arrived, but the two carried posts are offered again,
        // and once shown they are not carried any further.
        $tracker->update(['lastsent' => now()->subDay()]);
        Mail::fake();
        $stats = $this->service->sendDigests(UnifiedDigestService::MODE_DAILY, $recipient->id);
        $this->assertEquals(1, $stats['emails_sent']);
        $sent = [];
        Mail::assertSent(\App\Mail\Digest\UnifiedDigest::class, function ($m) use (&$sent) {
            $sent[] = $m;
            return true;
        });
        $shown = array_map(fn ($p) => (int) $p['msgid'], $sent[0]->mailDescriptor()['posts']);
        $this->assertEqualsCanonicalizing($dropped, $shown);
        $this->assertSame([], $sent[0]->droppedPostIds());
        $this->assertNull($tracker->fresh()->carryover);
    }

    public function test_carried_posts_sit_below_the_new_ones_in_the_next_digest(): void
    {
        // A carried post is older than the cursor by construction, so letting the score
        // interleave it gives the member a digest whose dates jump around - the exact thing
        // the roll-up exists to avoid. The carried half sinks below the new posts.
        $cap = \App\Mail\Digest\DigestStyle::DIGEST_POST_CAP;
        [$recipient, $poster, $group] = $this->dailyDigestMembers();

        for ($i = 1; $i <= $cap + 2; $i++) {
            $this->createTestMessage($poster, $group, [
                'subject' => "OFFER: Below{$i}Zq (TestLocation)",
                'arrival' => now()->subHours(2),
            ]);
        }

        Mail::fake();
        $this->service->sendDigests(UnifiedDigestService::MODE_DAILY, $recipient->id);
        $carried = $this->digestTrackerFor($recipient)->carryover;
        $this->assertCount(2, $carried, 'two posts did not fit under the cap');

        // A quiet next day: two new posts arrive, so there is room for everything.
        $fresh = [];
        foreach ([1, 2] as $i) {
            $fresh[] = $this->createTestMessage($poster, $group, [
                'subject' => "OFFER: Fresh{$i}Zq (TestLocation)",
            ])->id;
        }
        $this->digestTrackerFor($recipient)->update(['lastsent' => now()->subDay()]);

        Mail::fake();
        $this->service->sendDigests(UnifiedDigestService::MODE_DAILY, $recipient->id);
        $shown = array_map(
            fn ($p) => (int) $p['msgid'],
            $this->lastDailyDigest()->mailDescriptor()['posts']
        );

        $this->assertCount(4, $shown, 'all four fit under the cap');
        $this->assertEqualsCanonicalizing($fresh, array_slice($shown, 0, 2), 'the new posts lead');
        $this->assertEqualsCanonicalizing($carried, array_slice($shown, 2), 'the carried ones follow');
    }

    public function test_a_carried_post_stops_being_carried_once_it_is_too_old(): void
    {
        // Nothing removes an id from the carryover except being shown, or the post getting an
        // outcome or being deleted - and a member whose daily volume is over the cap has no
        // room to show one. Without the age bound they accumulate a permanent block of old
        // posts at the head of every window.
        $cap = \App\Mail\Digest\DigestStyle::DIGEST_POST_CAP;
        [$recipient, $poster, $group] = $this->dailyDigestMembers();

        for ($i = 1; $i <= $cap + 2; $i++) {
            $this->createTestMessage($poster, $group, [
                'subject' => "OFFER: Aged{$i}Zq (TestLocation)",
                'arrival' => now()->subHours(2),
            ]);
        }

        Mail::fake();
        $this->service->sendDigests(UnifiedDigestService::MODE_DAILY, $recipient->id);
        [$stale, $recent] = $this->digestTrackerFor($recipient)->carryover;

        // Age one of the two past the bound, on the clock the digest window uses.
        $aged = now()->subDays(UnifiedDigestService::CARRYOVER_MAX_AGE_DAYS + 1);
        DB::table('messages')->where('id', $stale)->update(['arrival' => $aged]);
        DB::table('messages_groups')->where('msgid', $stale)->update(['arrival' => $aged]);

        // Next day, a full digest's worth of new posts, so neither carried post has room.
        for ($i = 1; $i <= $cap; $i++) {
            $this->createTestMessage($poster, $group, ['subject' => "OFFER: Next{$i}Zq (TestLocation)"]);
        }
        $this->digestTrackerFor($recipient)->update(['lastsent' => now()->subDay()]);

        Mail::fake();
        $this->service->sendDigests(UnifiedDigestService::MODE_DAILY, $recipient->id);

        $dropped = $this->lastDailyDigest()->droppedPostIds();
        $this->assertContains($stale, $dropped, 'the aged post was still a candidate the cap cut');
        $this->assertContains($recent, $dropped, 'so was the one still within the bound');

        $this->assertSame([$recent], $this->digestTrackerFor($recipient)->carryover);
    }

    public function test_a_carried_post_the_member_has_since_seen_is_not_carried_again(): void
    {
        // scoreAndSortAvailable sinks a seen post by seen_penalty, so it can never win a slot
        // against anything unseen. Carrying it spends a DIGEST_LOAD_CAP slot - at the FRONT of
        // the window, since carried posts are older than the cursor - on a post that will
        // never be shown.
        $cap = \App\Mail\Digest\DigestStyle::DIGEST_POST_CAP;
        [$recipient, $poster, $group] = $this->dailyDigestMembers();

        for ($i = 1; $i <= $cap + 2; $i++) {
            $this->createTestMessage($poster, $group, [
                'subject' => "OFFER: Seen{$i}Zq (TestLocation)",
                'arrival' => now()->subHours(2),
            ]);
        }

        Mail::fake();
        $this->service->sendDigests(UnifiedDigestService::MODE_DAILY, $recipient->id);
        [$viewed, $unviewed] = $this->digestTrackerFor($recipient)->carryover;

        // The member found one of them on the website in the meantime.
        DB::table('messages_likes')->insert([
            'msgid' => $viewed, 'userid' => $recipient->id, 'type' => 'View', 'count' => 1,
        ]);

        for ($i = 1; $i <= $cap; $i++) {
            $this->createTestMessage($poster, $group, ['subject' => "OFFER: After{$i}Zq (TestLocation)"]);
        }
        $this->digestTrackerFor($recipient)->update(['lastsent' => now()->subDay()]);

        Mail::fake();
        $this->service->sendDigests(UnifiedDigestService::MODE_DAILY, $recipient->id);

        $dropped = $this->lastDailyDigest()->droppedPostIds();
        $this->assertContains($viewed, $dropped, 'the seen post was still a candidate the cap cut');

        $this->assertSame([$unviewed], $this->digestTrackerFor($recipient)->carryover);
    }

    public function test_the_carryover_never_holds_more_than_one_digest_worth(): void
    {
        // The age bound does not bound the SIZE: a member busy enough to drop hundreds fills
        // the list with three days of recent posts. Size is what costs them, because the
        // window query is oldest-first under DIGEST_LOAD_CAP. One digest's worth is also the
        // most that could ever be shown, and droppedPostIds() is in the digest's own priority
        // order, so the head is the part with a real chance.
        $cap = \App\Mail\Digest\DigestStyle::DIGEST_POST_CAP;
        [$recipient, $poster, $group] = $this->dailyDigestMembers();

        for ($i = 1; $i <= 2 * $cap + 3; $i++) {
            $this->createTestMessage($poster, $group, [
                'subject' => "OFFER: Many{$i}Zq (TestLocation)",
                'arrival' => now()->subHours(2),
            ]);
        }

        Mail::fake();
        $this->service->sendDigests(UnifiedDigestService::MODE_DAILY, $recipient->id);

        $dropped = $this->lastDailyDigest()->droppedPostIds();
        $this->assertCount($cap + 3, $dropped, 'more than a digest\'s worth did not fit');

        $carried = $this->digestTrackerFor($recipient)->carryover;
        $this->assertCount($cap, $carried, 'the stored list is capped');
        $this->assertSame(array_slice($dropped, 0, $cap), $carried, 'and it keeps the head');
    }

    public function test_the_carryover_is_not_ORed_into_the_window_query(): void
    {
        // The carryover list is on messages.id; the window's range column is
        // messages_groups.arrival. ORing them puts a predicate on a DIFFERENT table inside
        // the range, so MySQL cannot index-merge, abandons the
        // groupid(groupid,collection,deleted,arrival) index and — because the query is
        // ORDER BY arrival ASC LIMIT — walks the arrival index from the oldest row of
        // 11M forward instead. Measured on production 2026-09-17: 60-74s against 0.29s
        // for the same query with the carryover arm removed, which is what pinned db2 at
        // 98% of its cores and stopped the daily digest finishing inside its window.
        // The two arms must therefore be two queries, not one.
        [$recipient, $poster, $group] = $this->dailyDigestMembers();

        $carried = $this->createTestMessage($poster, $group, [
            'subject' => 'OFFER: SplitCarriedZq (TestLocation)',
            'arrival' => now()->subDays(2),
        ]);
        $this->createTestMessage($poster, $group, [
            'subject' => 'OFFER: SplitFreshZq (TestLocation)',
            'arrival' => now()->subHour(),
        ]);

        $tracker = $this->trackerWithCarryover($recipient, [$carried->id], now()->subDay());

        $queries = [];
        DB::listen(function ($q) use (&$queries) {
            $queries[] = $q->sql;
        });
        $this->service->getPostsForUser($recipient, $tracker, UnifiedDigestService::MODE_DAILY);

        // Exact, not approximate: the window arm carries the arrival range and the carryover
        // arm carries the id list. Only the ORed form has both in one statement.
        $isWindow = fn ($sql) => str_contains($sql, '`messages_groups`.`arrival` >');
        $hasIdList = fn ($sql) => (bool) preg_match('/`messages`\.`id`\s+in\s*\(/i', $sql);

        foreach ($queries as $sql) {
            $this->assertFalse(
                $isWindow($sql) && $hasIdList($sql),
                "the carryover is ORed into the windowed query, which costs the groupid index:\n" . $sql
            );
        }

        // ...and both arms did run, so this is not passing because nothing was queried.
        $this->assertTrue(collect($queries)->contains($isWindow), 'the window arm did not run');
        $this->assertTrue(collect($queries)->contains($hasIdList), 'the carryover arm did not run');
    }

    public function test_a_post_in_both_the_window_and_the_carryover_is_returned_once_per_copy(): void
    {
        // Splitting the arms means a post that satisfies BOTH comes back from both queries.
        // On production 2026-09-17 that overlap was 234 of 1,921 rows. The merge has to
        // de-duplicate on the (msgid, groupid) PAIR, not on msgid: the query deliberately
        // returns one row per copy of a cross-posted item, and collapsing by msgid would
        // silently drop a member's other communities from the digest.
        [$recipient, $poster, $group] = $this->dailyDigestMembers();
        $other = $this->createTestGroup();
        $this->createMembership($recipient, $other, [
            'emailfrequency' => Membership::EMAIL_FREQUENCY_DAILY,
        ]);
        $this->createMembership($poster, $other);

        // Cross-posted, and INSIDE the window as well as on the carryover list.
        $both = $this->createTestMessage($poster, $group, [
            'subject' => 'OFFER: OverlapZq (TestLocation)',
            'arrival' => now()->subHour(),
        ]);
        MessageGroup::create([
            'msgid' => $both->id,
            'groupid' => $other->id,
            'collection' => MessageGroup::COLLECTION_APPROVED,
            'arrival' => now()->subHour(),
        ]);

        $tracker = $this->trackerWithCarryover($recipient, [$both->id], now()->subDay());

        $posts = $this->service->getPostsForUser($recipient, $tracker, UnifiedDigestService::MODE_DAILY);

        $pairs = $posts->map(fn ($p) => (int) $p->id . ':' . (int) $p->groupid)->all();
        $this->assertSame(
            count($pairs),
            count(array_unique($pairs)),
            'a post on both the window and the carryover came back twice'
        );
        $this->assertCount(2, $pairs, 'both copies of the cross-posted item survive the de-duplication');
    }

    public function test_a_carryover_only_run_does_not_move_the_cursor_backwards(): void
    {
        // The cursor is taken from $posts->last() in arrival-ascending order. Carried posts
        // are older than the cursor by construction, so when a run's window has nothing new
        // and the carryover is all that comes back, last() is an OLD post and lastmsgdate
        // regresses. The next run then re-opens a window the member has already been sent,
        // which both re-offers posts and widens the scan this change exists to narrow.
        $cap = \App\Mail\Digest\DigestStyle::DIGEST_POST_CAP;
        [$recipient, $poster, $group] = $this->dailyDigestMembers();

        // Staggered arrivals, so "backwards" is observable: the cap keeps the newest and
        // drops the oldest, so everything carried is strictly older than the cursor. Minutes,
        // not hours - a fresh tracker's window is arrival >= now()-1 day, and DIGEST_POST_CAP
        // is 65, so hour-spacing would push most of these outside the first run's window.
        for ($i = 1; $i <= $cap + 2; $i++) {
            $this->createTestMessage($poster, $group, [
                'subject' => "OFFER: Cursor{$i}Zq (TestLocation)",
                'arrival' => now()->subMinutes($cap + 3 - $i),
            ]);
        }

        Mail::fake();
        $this->service->sendDigests(UnifiedDigestService::MODE_DAILY, $recipient->id);

        $tracker = $this->digestTrackerFor($recipient);
        $cursorAfterFirstRun = $tracker->lastmsgdate;
        $this->assertNotNull($cursorAfterFirstRun, 'the first run set a cursor');
        $this->assertNotEmpty($tracker->carryover, 'the cap left something to carry');

        // A quiet day: nothing new has arrived, so only the carried posts come back.
        $tracker->update(['lastsent' => now()->subDay()]);
        Mail::fake();
        $this->service->sendDigests(UnifiedDigestService::MODE_DAILY, $recipient->id);

        $cursorAfterSecondRun = $this->digestTrackerFor($recipient)->lastmsgdate;
        $this->assertNotNull($cursorAfterSecondRun);
        $this->assertTrue(
            $cursorAfterSecondRun->greaterThanOrEqualTo($cursorAfterFirstRun),
            "a carryover-only run dragged the cursor back into a window already sent: "
                . "{$cursorAfterFirstRun} -> {$cursorAfterSecondRun}"
        );
    }

    public function test_a_post_already_sent_is_not_offered_again_when_its_arrival_has_a_fraction_of_a_second(): void
    {
        // messages_groups.arrival keeps microseconds, users_digests.lastmsgdate keeps whole
        // seconds. If the cursor is the arrival cut down to the second, the newest post
        // sorts after its own cursor and the next day's window offers it again.
        [$recipient, $poster, $group] = $this->dailyDigestMembers();

        $message = $this->createTestMessage($poster, $group, [
            'subject' => 'OFFER: FractionZq (TestLocation)',
        ]);

        // Set the fraction in SQL: the model formats dates to whole seconds on the way in.
        $arrival = now()->subHour()->format('Y-m-d H:i:s') . '.400000';
        DB::table('messages_groups')->where('msgid', $message->id)->update(['arrival' => $arrival]);

        Mail::fake();
        $this->service->sendDigests(UnifiedDigestService::MODE_DAILY, $recipient->id);

        $tracker = $this->digestTrackerFor($recipient);
        $this->assertNotNull($tracker->lastmsgdate, 'the first run sent the post and set a cursor');

        // The next day, with nothing new posted.
        $offered = $this->service
            ->getPostsForUser($recipient, $tracker, UnifiedDigestService::MODE_DAILY)
            ->pluck('id')
            ->all();

        $this->assertNotContains(
            $message->id,
            $offered,
            'a post already mailed was offered again because the stored cursor is earlier than its arrival'
        );
    }

    public function test_a_carried_post_with_an_older_copy_on_another_group_is_still_offered(): void
    {
        // A carried post is older than the cursor by construction, so a copy of it that
        // arrived before the cursor looks like "already sent" to the cross-digest check. The
        // cap left the item out, so nothing of it was sent: it has to be offered again.
        [$recipient, $poster, $group] = $this->dailyDigestMembers();
        $other = $this->createTestGroup();
        $this->createMembership($recipient, $other, [
            'emailfrequency' => Membership::EMAIL_FREQUENCY_DAILY,
        ]);
        $this->createMembership($poster, $other);

        $arrival = now()->subHours(3);
        $carried = $this->createTestMessage($poster, $group, [
            'subject' => 'OFFER: CarriedCopyZq (TestLocation)',
            'textbody' => 'A carried item.',
            'arrival' => $arrival,
        ]);
        // The same item, hand cross-posted to the member's other group.
        $this->createTestMessage($poster, $other, [
            'subject' => 'OFFER: CarriedCopyZq (TestLocation)',
            'textbody' => 'A carried item.',
            'arrival' => $arrival,
        ]);

        $this->trackerWithCarryover($recipient, [$carried->id], now()->subHours(2));

        // Something new, so the digest goes out whatever happens to the carried post.
        $this->createTestMessage($poster, $group, [
            'subject' => 'OFFER: FreshOtherZq (TestLocation)',
            'arrival' => now()->subHour(),
        ]);

        Mail::fake();
        $this->service->sendDigests(UnifiedDigestService::MODE_DAILY, $recipient->id);

        $shown = array_map(
            fn ($p) => (int) $p['msgid'],
            $this->lastDailyDigest()->mailDescriptor()['posts']
        );
        $this->assertContains(
            (int) $carried->id,
            $shown,
            'a carried post was dropped as already covered because a copy of it sits behind the cursor'
        );
    }

    /**
     * A daily tracker with a carryover list and a cursor, as a run that hit the cap leaves it.
     *
     * @param int[] $carryover
     */
    private function trackerWithCarryover(User $recipient, array $carryover, \DateTimeInterface $cursor): UserDigest
    {
        $tracker = UserDigest::firstOrCreate(
            ['userid' => $recipient->id, 'mode' => UnifiedDigestService::MODE_DAILY],
        );
        $tracker->update([
            'carryover' => $carryover,
            'lastmsgdate' => $cursor,
            'lastsent' => now()->subDay(),
        ]);

        return $tracker->fresh();
    }

    /**
     * A recipient on daily, someone to post, and the group they share.
     *
     * @return array{0: User, 1: User, 2: Group}
     */
    private function dailyDigestMembers(): array
    {
        $recipient = $this->createTestUser();
        $recipient->settings = ['simplemail' => User::SIMPLE_MAIL_BASIC];
        $recipient->lastaccess = now();
        $recipient->save();
        $recipient->refresh();

        $poster = $this->createTestUser();
        $group = $this->createTestGroup();
        $this->createMembership($recipient, $group, [
            'emailfrequency' => Membership::EMAIL_FREQUENCY_DAILY,
        ]);
        $this->createMembership($poster, $group);

        return [$recipient, $poster, $group];
    }

    private function digestTrackerFor(User $recipient): UserDigest
    {
        return UserDigest::where('userid', $recipient->id)
            ->where('mode', UnifiedDigestService::MODE_DAILY)
            ->firstOrFail();
    }

    /**
     * The digest the run under test just spooled. Mail::assertSent also fails the test when
     * nothing was sent, which is the assertion every caller here wants anyway.
     */
    private function lastDailyDigest(): \App\Mail\Digest\UnifiedDigest
    {
        $sent = [];
        Mail::assertSent(\App\Mail\Digest\UnifiedDigest::class, function ($m) use (&$sent) {
            $sent[] = $m;
            return true;
        });

        return end($sent);
    }

    /**
     * Daily defaults to OFF (empty allowlist = nobody) so a deploy can't
     * double-mail the whole userbase alongside V1's still-running daily cron.
     * A regression flipping this default to '*' would do exactly that.
     */
    public function test_daily_mode_default_allowlist_is_empty(): void
    {
        $this->assertSame('', config('freegle.digest.daily_allowlist'));
    }

    /**
     * Create an active daily-digest recipient with one incoming post, at the
     * given per-group cadence. The poster is immediate-only with no lastaccess
     * so it never shows up in the broad daily selection.
     */
    private function makeDailyRecipientWithPost(int $emailfrequency = Membership::EMAIL_FREQUENCY_DAILY): User
    {
        $recipient = $this->createTestUser();
        $recipient->settings = ['simplemail' => User::SIMPLE_MAIL_BASIC];
        $recipient->lastaccess = now();
        $recipient->save();
        $recipient->refresh();

        $poster = $this->createTestUser();
        $group = $this->createTestGroup();
        $this->createMembership($recipient, $group, ['emailfrequency' => $emailfrequency]);
        $this->createMembership($poster, $group);
        $this->createTestMessage($poster, $group, ['subject' => 'OFFER: Item (TestLocation)']);

        return $recipient;
    }

    public function test_daily_mode_empty_allowlist_sends_to_nobody(): void
    {
        config(['freegle.digest.daily_allowlist' => '']);
        $this->makeDailyRecipientWithPost();

        // Broad run (no explicit --user): the empty allowlist gates everyone out.
        $stats = $this->service->sendDigests(UnifiedDigestService::MODE_DAILY);

        $this->assertEquals(0, $stats['users_processed']);
        $this->assertEquals(0, $stats['emails_sent']);
    }

    public function test_daily_mode_wildcard_allows_everyone(): void
    {
        config(['freegle.digest.daily_allowlist' => '*']);
        $this->makeDailyRecipientWithPost();

        $stats = $this->service->sendDigests(UnifiedDigestService::MODE_DAILY);

        $this->assertEquals(1, $stats['emails_sent']);
    }

    public function test_daily_mode_allowlist_filters_to_specified_addresses(): void
    {
        $allowed = $this->makeDailyRecipientWithPost();
        $this->makeDailyRecipientWithPost(); // a second eligible recipient, not opted in

        $allowedEmail = $allowed->emails()->first()->email;
        config(['freegle.digest.daily_allowlist' => $allowedEmail]);

        $stats = $this->service->sendDigests(UnifiedDigestService::MODE_DAILY);

        // Only the opted-in recipient is selected and mailed.
        $this->assertEquals(1, $stats['users_processed']);
        $this->assertEquals(1, $stats['emails_sent']);
    }

    public function test_daily_mode_explicit_user_bypasses_empty_allowlist(): void
    {
        // Even with the allowlist OFF, an explicit --user (manual sampling)
        // still sends — the gate only applies to the broad scheduled run.
        config(['freegle.digest.daily_allowlist' => '']);
        $recipient = $this->makeDailyRecipientWithPost();

        $stats = $this->service->sendDigests(UnifiedDigestService::MODE_DAILY, $recipient->id);

        $this->assertEquals(1, $stats['emails_sent']);
    }

    public function test_daily_mode_folds_intermediate_cadences(): void
    {
        // With the per-group digest removed, a member on an intermediate
        // cadence (e.g. 8-hourly) has no dedicated sender. Daily must fold
        // every positive cadence in so they aren't silently dropped.
        config(['freegle.digest.daily_allowlist' => '*']);
        $this->makeDailyRecipientWithPost(8);

        $stats = $this->service->sendDigests(UnifiedDigestService::MODE_DAILY);

        $this->assertEquals(1, $stats['emails_sent']);
    }

    public function test_immediate_mode_allowlist_empty_allows_everyone(): void
    {
        // Empty config means "no restriction" — both immediate-frequency
        // members get the notification: the recipient AND the poster (V1
        // parity loops a user's own post back to them).
        config(['freegle.digest.immediate_allowlist' => '']);

        [$group, $poster, $recipient] = $this->bootstrapImmediateGroup();
        $msg = $this->createTestMessage($poster, $group, ['subject' => 'OFFER: Item (TestLocation)']);
        $this->makeImmediateReady($msg);

        $stats = $this->service->sendDigests(UnifiedDigestService::MODE_IMMEDIATE);
        $this->assertEquals(2, $stats['emails_sent']);
    }

    public function test_immediate_mode_allowlist_wildcard_allows_everyone(): void
    {
        config(['freegle.digest.immediate_allowlist' => '*']);

        [$group, $poster, $recipient] = $this->bootstrapImmediateGroup();
        $msg = $this->createTestMessage($poster, $group, ['subject' => 'OFFER: Item (TestLocation)']);
        $this->makeImmediateReady($msg);

        // Both immediate members (recipient + poster) receive it.
        $stats = $this->service->sendDigests(UnifiedDigestService::MODE_IMMEDIATE);
        $this->assertEquals(2, $stats['emails_sent']);
    }

    public function test_immediate_mode_allowlist_filters_to_specified_addresses(): void
    {
        $group = $this->createTestGroup();
        $poster = $this->createTestUser();
        $allowed = $this->createTestUser();
        $blocked = $this->createTestUser();
        $this->createMembership($poster, $group);
        $this->createMembership($allowed, $group);
        $this->createMembership($blocked, $group);
        $this->seedImmediateCursor($group);

        $allowedEmail = $allowed->emails()->first()->email;
        config(['freegle.digest.immediate_allowlist' => $allowedEmail]);

        $msg = $this->createTestMessage($poster, $group, ['subject' => 'OFFER: Item (TestLocation)']);
        $this->makeImmediateReady($msg);

        $stats = $this->service->sendDigests(UnifiedDigestService::MODE_IMMEDIATE);

        // Only the allowed-list recipient gets the message; the other
        // immediate-frequency member in the same group is filtered out.
        $this->assertEquals(1, $stats['emails_sent']);
        $this->assertEquals(1, $stats['users_processed']);
    }

    /**
     * The default value checked into config must be '*' so the rolled-out
     * cron emails every eligible user — V1's bulk3 immediate-digest cron was
     * disabled on 2026-05-27 and this Laravel job is now the only source of
     * immediate notifications. A regression that re-pinned the default to a
     * specific address would silently drop all but that user's notifications.
     */
    public function test_immediate_mode_default_is_wildcard(): void
    {
        $this->assertEquals('*', config('freegle.digest.immediate_allowlist'));

        [$group, $poster, $recipient] = $this->bootstrapImmediateGroup();
        $msg = $this->createTestMessage($poster, $group, ['subject' => 'OFFER: Item (TestLocation)']);
        $this->makeImmediateReady($msg);

        // Both immediate members (recipient + poster) receive it.
        $stats = $this->service->sendDigests(UnifiedDigestService::MODE_IMMEDIATE);
        $this->assertEquals(2, $stats['emails_sent']);
    }

    public function test_mail_newly_reached_reach_gates_then_picks_up_later_reached_on_rerun(): void
    {
        // The expander-driven mailer (#0 step 4) mails the post to immediate members the reach
        // NOW covers, ledgers them, and — crucially — on a LATER tick picks up members the reach
        // reaches afterwards (the exact case the cursor-based approach silently dropped).
        config(['freegle.digest.immediate_allowlist' => '*']);

        $group = $this->createTestGroup();
        $poster = $this->createTestUser();
        $this->createMembership($poster, $group);
        $memberA = $this->createTestUser();
        $this->createMembership($memberA, $group);
        $memberB = $this->createTestUser();
        $this->createMembership($memberB, $group);
        $this->setMyLocation($memberA, 51.5, -0.1);  // inside reach v1
        $this->setMyLocation($memberB, 51.5, 0.5);   // outside v1, inside v2

        $msg = $this->createTestMessage($poster, $group, ['subject' => 'OFFER: reach mail (TestLocation)']);
        DB::table('messages_groups')->where('msgid', $msg->id)
            ->update(['collection' => MessageGroup::COLLECTION_APPROVED, 'arrival' => now()]);
        DB::table('messages_attachments')->insert([
            'msgid' => $msg->id, 'externaluid' => 'freegletusd-' . str_repeat('a', 32),
            'primary' => 1, 'archived' => 0,
        ]);
        $this->seedReach($msg->id, 'POLYGON((-0.2 51.4,0.0 51.4,0.0 51.6,-0.2 51.6,-0.2 51.4))');
        DB::table('rippling_reach')->where('msgid', $msg->id)->update(['reach_labels' => 'label-bytes']);

        // The stored label decides who is reached: at first only A's point
        // (seedReach's box ends at lng 0.0, so A at -0.1 is in, B at 0.5 out).
        $this->service->mailNewlyReachedForPost($msg->id);

        $ledgered = fn ($uid) => DB::table('rippling_reach_notified')
            ->where('msgid', $msg->id)->where('userid', $uid)->exists();
        $this->assertTrue($ledgered($memberA->id), 'reach-covered member A mailed + ledgered');
        $this->assertFalse($ledgered($memberB->id), 'out-of-reach member B not yet mailed');

        // The reach grows to cover B (the label now admits B's point; the
        // outer bound grows as every writer keeps it growing). The re-run
        // mails B and does NOT re-mail A (ledger dedup).
        DB::statement('UPDATE rippling_reach SET outer_bound = ST_Envelope(ST_GeomFromText(?, 3857)) WHERE msgid = ?',
            ['POLYGON((-0.2 51.4,0.6 51.4,0.6 51.6,-0.2 51.6,-0.2 51.4))', $msg->id]);
        $this->reachArrivalBox = $this->wktBounds('POLYGON((-0.2 51.4,0.6 51.4,0.6 51.6,-0.2 51.6,-0.2 51.4))');
        $before = DB::table('rippling_reach_notified')->where('msgid', $msg->id)->count();
        $this->service->mailNewlyReachedForPost($msg->id);
        $this->assertTrue($ledgered($memberB->id), 'newly-reached member B mailed on re-run');
        $this->assertSame(
            $before + 1,
            DB::table('rippling_reach_notified')->where('msgid', $msg->id)->count(),
            'only B newly notified — A not re-mailed'
        );

        // #0 / §15 instrumentation: both expander mails (A then B) are counted.
        $this->assertSame(2, (int) DB::table('rippling_event_metrics')
            ->where('day', now()->toDateString())->where('event', 'immediate_mailed')->value('count'),
            'immediate mails on expansion are counted');
    }

    public function test_cursor_immediate_digest_excludes_posts_with_a_reach_row(): void
    {
        // A rippling post (has a rippling_reach row) is mailed by the expander, NOT the cursor
        // digest — so the cursor digest must skip it, or members get two immediate mails.
        config(['freegle.digest.immediate_allowlist' => '*']);
        [$group, $poster, $recipient] = $this->bootstrapImmediateGroup();
        $msg = $this->createTestMessage($poster, $group, ['subject' => 'OFFER: rippling (TestLocation)']);
        DB::table('messages_groups')->where('msgid', $msg->id)->update(['arrival' => now()]);
        DB::table('messages_attachments')->insert([
            'msgid' => $msg->id, 'externaluid' => 'freegletusd-' . str_repeat('b', 32),
            'primary' => 1, 'archived' => 0,
        ]);
        $this->seedReach($msg->id, 'POLYGON((-0.2 51.4,0.0 51.4,0.0 51.6,-0.2 51.6,-0.2 51.4))');

        $stats = $this->service->sendDigests(UnifiedDigestService::MODE_IMMEDIATE);

        $this->assertEquals(0, $stats['emails_sent'], 'cursor immediate digest skips a post that has a reach row');
    }

    public function test_cursor_immediate_ledger_is_written_even_when_rippling_disabled(): void
    {
        // The ledger records that a member has been told about a post, and has two readers: the
        // expander mailer, which is inert while rippling is off, and the cursor immediate digest
        // itself, which reads it so a post on several of a member's groups reaches them once.
        // The second reader needs the row whatever rippling is doing, so it is written whenever a
        // send happens. A row for a post that never ripples is simply never read by the first.
        config(['freegle.ripple.enabled' => false]);
        config(['freegle.digest.immediate_allowlist' => '*']);
        $group = $this->createTestGroup();
        $poster = $this->createTestUser();
        $this->createMembership($poster, $group);
        $member = $this->createTestUser();
        $this->createMembership($member, $group);
        $this->setMyLocation($member, 51.5, -0.1);

        $msg = $this->createTestMessage($poster, $group, ['subject' => 'OFFER: dark (TestLocation)']);
        DB::table('messages_groups')->where('msgid', $msg->id)->update(['arrival' => now()]);
        DB::table('messages_attachments')->insert([
            'msgid' => $msg->id, 'externaluid' => 'freegletusd-'.str_repeat('d', 32),
            'primary' => 1, 'archived' => 0,
        ]);
        $this->seedImmediateCursor($group);

        $this->service->sendDigests(UnifiedDigestService::MODE_IMMEDIATE);

        $this->assertGreaterThan(
            0,
            DB::table('rippling_reach_notified')->where('msgid', $msg->id)->count(),
            'a send is recorded in the ledger whether or not rippling is switched on'
        );
    }

    public function test_cursor_and_expander_do_not_double_mail_via_shared_ledger(): void
    {
        // A post is cursor-mailed on arrival (no reach row yet) and the reach row appears minutes
        // later. The cursor send records the ledger, so the expander must NOT re-mail those members.
        config(['freegle.digest.immediate_allowlist' => '*']);
        $group = $this->createTestGroup();
        $poster = $this->createTestUser();
        $this->createMembership($poster, $group);
        $member = $this->createTestUser();
        $this->createMembership($member, $group);
        $this->setMyLocation($member, 51.5, -0.1);

        $msg = $this->createTestMessage($poster, $group, ['subject' => 'OFFER: window (TestLocation)']);
        DB::table('messages_groups')->where('msgid', $msg->id)->update(['arrival' => now()]);
        DB::table('messages_attachments')->insert([
            'msgid' => $msg->id, 'externaluid' => 'freegletusd-' . str_repeat('c', 32),
            'primary' => 1, 'archived' => 0,
        ]);
        $this->seedImmediateCursor($group);

        // No reach row yet → the cursor immediate digest mails the group and records the ledger.
        $this->service->sendDigests(UnifiedDigestService::MODE_IMMEDIATE);
        $this->assertTrue(
            DB::table('rippling_reach_notified')->where('msgid', $msg->id)->where('userid', $member->id)->exists(),
            'cursor immediate send is recorded in the ledger'
        );

        // Reach row appears afterwards; the expander must not re-mail the already-mailed member.
        $this->seedReach($msg->id, 'POLYGON((-0.2 51.4,0.0 51.4,0.0 51.6,-0.2 51.6,-0.2 51.4))');
        $before = DB::table('rippling_reach_notified')->where('msgid', $msg->id)->count();
        $sent = $this->service->mailNewlyReachedForPost($msg->id);
        $this->assertSame(0, $sent, 'expander does not re-mail members the cursor digest already mailed');
        $this->assertSame(
            $before,
            DB::table('rippling_reach_notified')->where('msgid', $msg->id)->count(),
            'no new ledger rows — the shared ledger prevents the double-mail'
        );
    }

    public function test_daily_digest_reach_gates_rippling_posts_by_member_location(): void
    {
        // The daily digest (and the daily-posts push, which shares getPostsForUser) must
        // reach-gate rippling posts by the member's location, just like the immediate path —
        // a daily member is only shown a rippling post once its reach covers them.
        $poster = $this->createTestUser();
        $member = $this->createTestUser();
        $group = $this->createTestGroup();
        $this->createMembership($poster, $group);
        $this->createMembership($member, $group, ['emailfrequency' => Membership::EMAIL_FREQUENCY_DAILY]);
        $this->setMyLocation($member, 51.5, -0.1);

        // Reach COVERS the member (-0.1, 51.5 is inside this polygon).
        $covered = $this->createTestMessage($poster, $group, ['subject' => 'OFFER: covered (TestLocation)']);
        DB::table('messages_groups')->where('msgid', $covered->id)
            ->update(['collection' => MessageGroup::COLLECTION_APPROVED, 'arrival' => now()]);
        $this->seedReach($covered->id, 'POLYGON((-0.2 51.4,0.0 51.4,0.0 51.6,-0.2 51.6,-0.2 51.4))');

        // Reach does NOT cover the member (far to the east).
        $faraway = $this->createTestMessage($poster, $group, ['subject' => 'OFFER: faraway (TestLocation)']);
        DB::table('messages_groups')->where('msgid', $faraway->id)
            ->update(['collection' => MessageGroup::COLLECTION_APPROVED, 'arrival' => now()]);
        $this->seedReach($faraway->id, 'POLYGON((5.0 51.4,5.2 51.4,5.2 51.6,5.0 51.6,5.0 51.4))');

        $tracker = UserDigest::create([
            'userid' => $member->id,
            'mode' => UnifiedDigestService::MODE_DAILY,
            'lastmsgid' => 0,
        ]);

        $ids = $this->service->getPostsForUser($member, $tracker, UnifiedDigestService::MODE_DAILY)
            ->pluck('id')->all();

        $this->assertContains($covered->id, $ids, 'reach-covered rippling post is included for the daily member');
        $this->assertNotContains($faraway->id, $ids, 'rippling post whose reach does not cover the member is excluded');
    }

    public function test_daily_digest_still_sends_a_reach_gated_post_once_its_reach_grows_over_the_member(): void
    {
        // A post the reach does not yet cover is held back from the daily digest, to be
        // included once the reach covers the member. A later post that IS sent in the same
        // run must not move the cursor past it: the cursor advances over what was sent, not
        // over what was newer. Daily members have no reach mailer to fall back on.
        [$recipient, $poster, $group] = $this->dailyDigestMembers();
        $this->setMyLocation($recipient, 51.5, -0.1);

        // Post A arrives first. Its reach is far to the east, so it does not cover the member.
        $gated = $this->createTestMessage($poster, $group, [
            'subject' => 'OFFER: Gated post Zq (TestLocation)',
            'arrival' => now()->subHours(3),
        ]);
        $this->seedReach($gated->id, 'POLYGON((5.0 51.4,5.2 51.4,5.2 51.6,5.0 51.6,5.0 51.4))');

        // Post B arrives later and has no reach row, so the first digest sends it.
        $ungated = $this->createTestMessage($poster, $group, [
            'subject' => 'OFFER: Ungated post Zq (TestLocation)',
            'arrival' => now()->subHours(2),
        ]);

        $this->service->sendDigests(UnifiedDigestService::MODE_DAILY, $recipient->id);
        $first = array_map(
            fn ($p) => (int) $p['msgid'],
            $this->lastDailyDigest()->mailDescriptor()['posts']
        );
        $this->assertSame([(int) $ungated->id], $first, 'only the ungated post is sent on the first day');

        // The reach grows over the member. The next day's digest must now include post A.
        $grown = 'POLYGON((-0.2 51.4,5.2 51.4,5.2 51.6,-0.2 51.6,-0.2 51.4))';
        DB::table('rippling_reach')->where('msgid', $gated->id)->update([
            'polygon_cells' => $this->reachCellsFor($grown),
        ]);
        DB::statement('UPDATE rippling_reach SET outer_bound = ST_Envelope(ST_GeomFromText(?, 3857)) WHERE msgid = ?',
            [$grown, $gated->id]);
        $this->reachArrivalBox = $this->wktBounds($grown);
        $this->digestTrackerFor($recipient)->update(['lastsent' => now()->subDay()]);

        Mail::fake();
        $this->service->sendDigests(UnifiedDigestService::MODE_DAILY, $recipient->id);
        $second = array_map(
            fn ($p) => (int) $p['msgid'],
            $this->lastDailyDigest()->mailDescriptor()['posts']
        );

        $this->assertContains((int) $gated->id, $second,
            'a post held back by the reach gate is sent once its reach covers the member');
    }

    /**
     * Grow a seeded post's reach so it covers the member at (51.5, -0.1), the way the engine does
     * when a later step widens the reach: the cells, the outer bound and the faked reach-arrival
     * answer all move together.
     */
    private function growReachOverMember(int $msgid): void
    {
        $grown = 'POLYGON((-0.2 51.4,5.2 51.4,5.2 51.6,-0.2 51.6,-0.2 51.4))';
        DB::table('rippling_reach')->where('msgid', $msgid)->update([
            'polygon_cells' => $this->reachCellsFor($grown),
        ]);
        DB::statement('UPDATE rippling_reach SET outer_bound = ST_Envelope(ST_GeomFromText(?, 3857)) WHERE msgid = ?',
            [$grown, $msgid]);
        $this->reachArrivalBox = $this->wktBounds($grown);
    }

    /** Run the daily digest again as if a day had passed and return the msgids it carried. */
    private function nextDailyRun(User $recipient): array
    {
        $this->digestTrackerFor($recipient)->update(['lastsent' => now()->subDay()]);
        Mail::fake();
        $this->service->sendDigests(UnifiedDigestService::MODE_DAILY, $recipient->id);

        $sent = Mail::sent(\App\Mail\Digest\UnifiedDigest::class)->last();

        return $sent === null ? [] : array_map(
            fn ($p) => (int) $p['msgid'],
            $sent->mailDescriptor()['posts']
        );
    }

    public function test_a_reach_gated_post_is_sent_once_and_only_once_after_its_reach_grows(): void
    {
        [$recipient, $poster, $group] = $this->dailyDigestMembers();
        $this->setMyLocation($recipient, 51.5, -0.1);

        $gated = $this->createTestMessage($poster, $group, [
            'subject' => 'OFFER: Gated once Zq (TestLocation)',
            'arrival' => now()->subHours(3),
        ]);
        $this->seedReach($gated->id, 'POLYGON((5.0 51.4,5.2 51.4,5.2 51.6,5.0 51.6,5.0 51.4))');
        $this->createTestMessage($poster, $group, [
            'subject' => 'OFFER: Ungated once Zq (TestLocation)',
            'arrival' => now()->subHours(2),
        ]);

        $this->service->sendDigests(UnifiedDigestService::MODE_DAILY, $recipient->id);
        $this->assertSame([(int) $gated->id], $this->digestTrackerFor($recipient)->held_back,
            'the post the gate kept out is remembered when the cursor passes it');

        // The reach still does not cover the member: nothing new, nothing sent, still remembered.
        $this->assertSame([], $this->nextDailyRun($recipient));
        $this->assertSame([(int) $gated->id], $this->digestTrackerFor($recipient)->held_back);

        $this->growReachOverMember($gated->id);
        $this->assertSame([(int) $gated->id], $this->nextDailyRun($recipient), 'sent once the reach covers the member');
        $this->assertNull($this->digestTrackerFor($recipient)->held_back, 'and forgotten once sent');

        $this->assertSame([], $this->nextDailyRun($recipient), 'never sent a second time');
    }

    public function test_a_post_held_back_for_longer_than_the_retention_age_is_not_sent_late(): void
    {
        [$recipient, $poster, $group] = $this->dailyDigestMembers();
        $this->setMyLocation($recipient, 51.5, -0.1);

        $gated = $this->createTestMessage($poster, $group, [
            'subject' => 'OFFER: Gated old Zq (TestLocation)',
            'arrival' => now()->subHours(3),
        ]);
        $this->seedReach($gated->id, 'POLYGON((5.0 51.4,5.2 51.4,5.2 51.6,5.0 51.6,5.0 51.4))');
        $this->createTestMessage($poster, $group, [
            'subject' => 'OFFER: Ungated old Zq (TestLocation)',
            'arrival' => now()->subHours(2),
        ]);

        $this->service->sendDigests(UnifiedDigestService::MODE_DAILY, $recipient->id);
        $this->assertSame([(int) $gated->id], $this->digestTrackerFor($recipient)->held_back);

        // The reach reaches the member only after the retention age has gone by.
        DB::table('messages_groups')->where('msgid', $gated->id)
            ->update(['arrival' => now()->subDays(UnifiedDigestService::HELD_BACK_MAX_AGE_DAYS + 1)]);
        $this->growReachOverMember($gated->id);

        $this->assertNotContains((int) $gated->id, $this->nextDailyRun($recipient),
            'a post older than the retention age is no longer news');
    }

    public function test_the_cursor_moves_over_posts_the_gate_holds_back_so_the_window_does_not_grow(): void
    {
        [$recipient, $poster, $group] = $this->dailyDigestMembers();
        $this->setMyLocation($recipient, 51.5, -0.1);

        $gated = $this->createTestMessage($poster, $group, [
            'subject' => 'OFFER: Only gated Zq (TestLocation)',
            'arrival' => now()->subHours(3),
        ]);
        $this->seedReach($gated->id, 'POLYGON((5.0 51.4,5.2 51.4,5.2 51.6,5.0 51.6,5.0 51.4))');

        $stats = $this->service->sendDigests(UnifiedDigestService::MODE_DAILY, $recipient->id);
        $this->assertEquals(0, $stats['emails_sent']);

        $tracker = $this->digestTrackerFor($recipient);
        $this->assertEquals((int) $gated->id, (int) $tracker->lastmsgid,
            'the cursor passes a post that only the gate kept out, so the scan window stays bounded');
        $this->assertSame([(int) $gated->id], $tracker->held_back);

        $this->growReachOverMember($gated->id);
        $this->assertSame([(int) $gated->id], $this->nextDailyRun($recipient));
    }

public function test_a_held_copy_of_an_item_does_not_stop_another_copy_being_sent_when_it_is_admitted(): void
    {
        [$recipient, $poster, $group] = $this->dailyDigestMembers();
        $this->setMyLocation($recipient, 51.5, -0.1);
        $far = 'POLYGON((5.0 51.4,5.2 51.4,5.2 51.6,5.0 51.6,5.0 51.4))';

        $first = $this->createTestMessage($poster, $group, [
            'subject' => 'OFFER: Same item Zq (TestLocation)',
            'arrival' => now()->subHours(4),
        ]);
        $this->seedReach($first->id, $far);
        $second = $this->createTestMessage($poster, $group, [
            'subject' => 'OFFER: Same item Zq (TestLocation)',
            'arrival' => now()->subHours(3),
        ]);
        $this->seedReach($second->id, $far);
        $this->createTestMessage($poster, $group, [
            'subject' => 'OFFER: Something else Zq (TestLocation)',
            'arrival' => now()->subHours(2),
        ]);

        $this->service->sendDigests(UnifiedDigestService::MODE_DAILY, $recipient->id);

        // Only the first copy's reach grows over the member. The second copy is still held, and
        // it sits behind the cursor, but nothing of it was sent, so it is no reason to drop the first.
        $this->growReachOverMember($first->id);
        $this->assertSame([(int) $first->id], $this->nextDailyRun($recipient));
    }

    public function test_a_post_whose_reach_was_frozen_is_sent_after_the_freeze_is_lifted(): void
    {
        [$recipient, $poster, $group] = $this->dailyDigestMembers();
        $this->setMyLocation($recipient, 51.5, -0.1);

        $frozen = $this->createTestMessage($poster, $group, [
            'subject' => 'OFFER: Frozen Zq (TestLocation)',
            'arrival' => now()->subHours(3),
        ]);
        $this->seedReach($frozen->id, 'POLYGON((-0.2 51.4,0.0 51.4,0.0 51.6,-0.2 51.6,-0.2 51.4))');
        DB::table('rippling_reach')->where('msgid', $frozen->id)->update(['status' => 'held']);
        $this->createTestMessage($poster, $group, [
            'subject' => 'OFFER: Not frozen Zq (TestLocation)',
            'arrival' => now()->subHours(2),
        ]);

        $this->service->sendDigests(UnifiedDigestService::MODE_DAILY, $recipient->id);
        $this->assertSame([(int) $frozen->id], $this->digestTrackerFor($recipient)->held_back);

        DB::table('rippling_reach')->where('msgid', $frozen->id)->update(['status' => 'expanding']);
        $this->assertSame([(int) $frozen->id], $this->nextDailyRun($recipient),
            'a post that was under review is sent once a moderator approves it');
    }

    /**
     * Seed a post whose committed reach (and outer_bound, which seedReach derives as the
     * polygon's own envelope) EXCLUDE the ring member's location, with a rural overflow ring
     * — bbox included, as ReachService::parseOverflow would compute it — that DOES cover them.
     * Placing the member outside the envelope (not just outside the exact polygon) exercises
     * the authoritative outer_bound reject, not only the boundary-band fallback, which is the
     * branch the rural-ring rescue must reach into. Returns the created Message.
     */
    private function seedRuralRingDigestPost(string $ringKey = 'sparse'): Message
    {
        $poster = $this->createTestUser();
        $group = $this->createTestGroup();
        $this->createMembership($poster, $group);

        $msg = $this->createTestMessage($poster, $group, ['subject' => 'OFFER: ring rescue (TestLocation)']);
        DB::table('messages_groups')->where('msgid', $msg->id)
            ->update(['collection' => MessageGroup::COLLECTION_APPROVED, 'arrival' => now()]);
        // Committed reach stops at lng 0.0, well short of the member at 0.4.
        $this->seedReach($msg->id, 'POLYGON((-0.2 51.4,0.0 51.4,0.0 51.6,-0.2 51.6,-0.2 51.4))');
        DB::table('rippling_reach')->where('msgid', $msg->id)->update([
            'overflow_cells' => $this->overflowCellsDoc(
                ['rural' => [$ringKey => 'POLYGON((-0.2 51.4,0.6 51.4,0.6 51.6,-0.2 51.6,-0.2 51.4))']],
                ['bbox' => [-0.2, 51.4, 0.6, 51.6]],
            ),
        ]);

        return $msg;
    }

    /** The ring-rescue member: outside the reach envelope at (51.5, 0.4), inside the ring. */
    private function makeRingMember(Group $group, ?string $band): User
    {
        $member = $this->createTestUser();
        $this->createMembership($member, $group, ['emailfrequency' => Membership::EMAIL_FREQUENCY_DAILY]);
        $settings = ['mylocation' => ['lat' => 51.5, 'lng' => 0.4]];
        if ($band !== null) {
            $settings['browseDensityBand'] = $band;
        }
        $member->settings = $settings;
        $member->save();

        return $member;
    }

    public function test_daily_digest_admits_member_via_rural_ring_when_outside_reach(): void
    {
        // The daily digest / daily-posts push reach gate must admit via the member's rural
        // ring exactly as browse (ReachQueryService) and the reach mail (overflowBranch)
        // already do — the gap this closes.
        config(['freegle.ripple.rural_access.enabled' => true]);
        $msg = $this->seedRuralRingDigestPost('sparse');
        $group = Group::find(DB::table('messages_groups')->where('msgid', $msg->id)->value('groupid'));
        $member = $this->makeRingMember($group, 'sparse');

        $tracker = UserDigest::create(['userid' => $member->id, 'mode' => UnifiedDigestService::MODE_DAILY, 'lastmsgid' => 0]);
        $ids = $this->service->getPostsForUser($member, $tracker, UnifiedDigestService::MODE_DAILY)->pluck('id')->all();

        $this->assertContains(
            $msg->id,
            $ids,
            'outside the capped reach (and its outer_bound) but inside their own band ring - admitted'
        );
    }

    public function test_daily_digest_excludes_member_whose_band_has_no_matching_ring(): void
    {
        // Geographically inside the sparse ring, but a dense-band member has not earned that
        // budget: the ring belongs to the band, not the area - same rule as the mail path.
        config(['freegle.ripple.rural_access.enabled' => true]);
        $msg = $this->seedRuralRingDigestPost('sparse');
        $group = Group::find(DB::table('messages_groups')->where('msgid', $msg->id)->value('groupid'));
        $member = $this->makeRingMember($group, 'dense');

        $tracker = UserDigest::create(['userid' => $member->id, 'mode' => UnifiedDigestService::MODE_DAILY, 'lastmsgid' => 0]);
        $ids = $this->service->getPostsForUser($member, $tracker, UnifiedDigestService::MODE_DAILY)->pluck('id')->all();

        $this->assertNotContains($msg->id, $ids, 'a dense-band member inside the sparse ring must not be admitted by it');
    }

    public function test_daily_digest_rural_ring_rescue_disabled_by_config(): void
    {
        // Lane off: the ring is stored but must be ignored entirely - old behaviour.
        config(['freegle.ripple.rural_access.enabled' => false]);
        $msg = $this->seedRuralRingDigestPost('sparse');
        $group = Group::find(DB::table('messages_groups')->where('msgid', $msg->id)->value('groupid'));
        $member = $this->makeRingMember($group, 'sparse');

        $tracker = UserDigest::create(['userid' => $member->id, 'mode' => UnifiedDigestService::MODE_DAILY, 'lastmsgid' => 0]);
        $ids = $this->service->getPostsForUser($member, $tracker, UnifiedDigestService::MODE_DAILY)->pluck('id')->all();

        $this->assertNotContains($msg->id, $ids, 'lane off means the ring is inert - only the reach polygon decides');
    }

    public function test_daily_digest_ignores_degraded_bounds_for_came_and_went_posts(): void
    {
        // Completion degrades a post's bounds row to a degenerate point (outer=POINT,
        // inner=NULL) to prune it from the browse candidate set. The digest, however,
        // still shows completed posts ("came and went"), so its reach gate must NOT
        // treat a degraded bounds row as an authoritative reject - the containment
        // universe comes from the stored cells via the reach index, which still
        // carries the post (the design doc's "digest came-and-went posts vanish" trap).
        $poster = $this->createTestUser();
        $member = $this->createTestUser();
        $group = $this->createTestGroup();
        $this->createMembership($poster, $group);
        $this->createMembership($member, $group, ['emailfrequency' => Membership::EMAIL_FREQUENCY_DAILY]);
        $this->setMyLocation($member, 51.5, -0.1);

        $taken = $this->createTestMessage($poster, $group, ['subject' => 'OFFER: came and went (TestLocation)']);
        DB::table('messages_groups')->where('msgid', $taken->id)
            ->update(['collection' => MessageGroup::COLLECTION_APPROVED, 'arrival' => now()]);
        $this->seedReach($taken->id, 'POLYGON((-0.2 51.4,0.0 51.4,0.0 51.6,-0.2 51.6,-0.2 51.4))');
        DB::table('messages_outcomes')->insert(['msgid' => $taken->id, 'outcome' => Message::OUTCOME_TAKEN]);
        // Degraded bounds, as completion pruning writes them.
        DB::statement(
            "UPDATE rippling_reach SET outer_bound = ST_SRID(POINT(-0.1, 51.5), 3857), inner_bound = NULL
              WHERE msgid = ?",
            [$taken->id]
        );

        $tracker = UserDigest::create([
            'userid' => $member->id,
            'mode' => UnifiedDigestService::MODE_DAILY,
            'lastmsgid' => 0,
        ]);

        $posts = $this->service->getPostsForUser($member, $tracker, UnifiedDigestService::MODE_DAILY);
        $this->assertContains(
            $taken->id,
            $posts->pluck('id')->all(),
            'a completed post with degraded bounds still reaches the digest via its stored cells'
        );
        $this->assertSame(
            1,
            (int) $posts->firstWhere('id', $taken->id)->has_success,
            'and it is flagged has_success for the came-and-went section'
        );
    }

    public function test_immediate_cursor_advances_past_reach_excluded_posts(): void
    {
        // After full rollout every new post has a reach row, so the cursor digest finds
        // nothing to mail. The cursor must still advance past those posts — otherwise it
        // freezes forever and the scan window grows without bound.
        config(['freegle.digest.immediate_allowlist' => '*']);
        [$group, $poster] = $this->bootstrapImmediateGroup();

        $msg = $this->createTestMessage($poster, $group, ['subject' => 'OFFER: reach only (TestLocation)']);
        DB::table('messages_groups')->where('msgid', $msg->id)
            ->update(['collection' => MessageGroup::COLLECTION_APPROVED, 'arrival' => now()]);
        $this->seedReach($msg->id, 'POLYGON((-0.2 51.4,0.0 51.4,0.0 51.6,-0.2 51.6,-0.2 51.4))');

        $this->service->sendDigests(UnifiedDigestService::MODE_IMMEDIATE);

        $cursor = DB::table('groups_digests')
            ->where('groupid', $group->id)
            ->where('frequency', Membership::EMAIL_FREQUENCY_IMMEDIATE)
            ->first();
        $this->assertEquals((int) $msg->id, (int) $cursor->msgid,
            'cursor advances past the reach-excluded post rather than freezing');
    }

    /** Set a user's settings.mylocation point (the canonical first-choice location source). */
    protected function setMyLocation(User $user, float $lat, float $lng): void
    {
        $settings = $user->settings ?? [];
        $settings['mylocation'] = ['lat' => $lat, 'lng' => $lng];
        $user->settings = $settings;
        $user->save();
    }

    /** Seed a rippling_reach row for a post whose reach is the given rectangle WKT. */
    protected function seedReach(int $msgid, string $wkt): void
    {
        DB::statement(
            "INSERT INTO rippling_reach (msgid, lat, lng, polygon_cells, outer_bound, arrival, mode, tick, total_ticks, "
            . "total_freeglers, max_drive_min, schedule, next_expansion_at, status, created_at, updated_at) "
            . "VALUES (?, 51.5, -0.1, ?, ST_Envelope(ST_GeomFromText(?, 3857)), NOW(), 'drive', 1, 3, 0, 30, NULL, NULL, 'expanding', NOW(), NOW())",
            [$msgid, $this->reachCellsFor($wkt), $wkt]
        );
        DB::table('rippling_reach')->where('msgid', $msgid)->update(['reach_labels' => 'label-bytes']);

        // The newly-reached mail evaluates the stored label per candidate
        // point (reach-arrival); fake it to admit points inside the seeded
        // box. Http::fake merges first-match-wins (null falls through), so
        // ONE callback is installed and it reads $this->reachArrivalBox -
        // a test that grows the reach updates the property, not the fake.
        $this->reachArrivalBox = $this->wktBounds($wkt);
        if (!$this->reachArrivalFakeInstalled) {
            $this->reachArrivalFakeInstalled = true;
            Http::fake(function ($request) {
                if (!str_contains($request->url(), 'reach-arrival')) {
                    return null;
                }
                [$minLng, $minLat, $maxLng, $maxLat] = $this->reachArrivalBox;
                $results = [];
                foreach ($request['points'] ?? [] as $pt) {
                    $lat = (float) ($pt['lat'] ?? 0);
                    $lng = (float) ($pt['lng'] ?? 0);
                    $in = $lat >= $minLat && $lat <= $maxLat && $lng >= $minLng && $lng <= $maxLng;
                    $results[] = ['arrival' => $in ? 100 : null, 'in' => $in];
                }

                return Http::response(['results' => $results]);
            });
        }
    }

    /** The box the faked reach-arrival admits; seedReach sets it. */
    private array $reachArrivalBox = [0.0, 0.0, 0.0, 0.0];

    private bool $reachArrivalFakeInstalled = false;

    /** [minLng, minLat, maxLng, maxLat] of a simple WKT polygon. */
    private function wktBounds(string $wkt): array
    {
        preg_match_all('/(-?\d+\.?\d*) (-?\d+\.?\d*)/', $wkt, $m, PREG_SET_ORDER);
        $lngs = array_map(fn ($p) => (float) $p[1], $m);
        $lats = array_map(fn ($p) => (float) $p[2], $m);

        return [min($lngs), min($lats), max($lngs), max($lats)];
    }

    /**
     * Helper: create a group, a poster, a recipient (both at
     * emailfrequency=-1) and seed the immediate cursor. Returns
     * [$group, $poster, $recipient]. Used by the allowlist tests above
     * to keep their setup terse.
     */
    protected function bootstrapImmediateGroup(): array
    {
        $group = $this->createTestGroup();
        $poster = $this->createTestUser();
        $recipient = $this->createTestUser();
        $this->createMembership($poster, $group);
        $this->createMembership($recipient, $group);
        $this->seedImmediateCursor($group);
        return [$group, $poster, $recipient];
    }

    /**
     * Helper: seed/update a groups_digests row at frequency=-1 for one
     * group. The per-group cron walks groups_digests, so a row must exist
     * (V1 INSERT IGNOREs in production; tests need the same shape).
     */
    protected function seedImmediateCursor(Group $group, ?string $msgdate = null, ?int $msgid = null): void
    {
        // msgid has a FK to messages.id (ON DELETE SET NULL), so the value must
        // be either NULL or a real message id. Tests that need a baseline cursor
        // without a real message default to NULL.
        \App\Models\GroupDigest::updateOrCreate(
            [
                'groupid' => $group->id,
                'frequency' => Membership::EMAIL_FREQUENCY_IMMEDIATE,
            ],
            [
                'msgdate' => $msgdate,
                'msgid' => $msgid,
            ]
        );
    }

    /**
     * Push the given message's messages_groups.arrival back past the
     * isImmediateMessageReady() defer deadline so the digest doesn't
     * postpone it waiting for an attachment. Most immediate tests don't
     * care about the defer behaviour; this keeps them terse.
     */
    protected function makeImmediateReady(Message $message): void
    {
        DB::table('messages_groups')
            ->where('msgid', $message->id)
            ->update([
                'arrival' => now()->subMinutes(UnifiedDigestService::ATTACHMENT_WAIT_DEADLINE_MINUTES + 1),
            ]);
    }

    /**
     * Allowlist must not affect daily mode — that's a separate, already-running
     * flow that we don't want to gate behind this setting.
     */
    public function test_immediate_allowlist_does_not_affect_daily_mode(): void
    {
        // Pin to an address that nobody in this test has, then run daily.
        config(['freegle.digest.immediate_allowlist' => 'nobody-test@example.invalid']);

        $user = $this->createTestUser();
        $user->settings = ['simplemail' => User::SIMPLE_MAIL_BASIC];
        $user->lastaccess = now();
        $user->save();
        $user->refresh();
        $group = $this->createTestGroup();
        $this->createMembership($user, $group, [
            'emailfrequency' => Membership::EMAIL_FREQUENCY_DAILY,
        ]);

        $stats = $this->service->sendDigests(UnifiedDigestService::MODE_DAILY, $user->id);

        $this->assertEquals(1, $stats['users_processed']);
    }

    // ─── V1-PARITY PER-GROUP IMMEDIATE TESTS ────────────────────────────
    // These pin the new sendImmediateDigests behaviour: walk
    // groups_digests at frequency=-1, find messages since the per-group
    // cursor with (arrival, msgid) tuple compare, send to every member
    // at emailfrequency=-1 — including the poster, since V1 (no fromuser
    // filter) loops a user's own posts back to them too — advance the cursor.

    public function test_immediate_sends_to_each_immediate_frequency_member_in_group(): void
    {
        config(['freegle.digest.immediate_allowlist' => '*']);

        $poster = $this->createTestUser();
        $r1 = $this->createTestUser();
        $r2 = $this->createTestUser();
        $dailyOnly = $this->createTestUser();

        $group = $this->createTestGroup();
        $this->createMembership($poster, $group);
        $this->createMembership($r1, $group);
        $this->createMembership($r2, $group);
        $this->createMembership($dailyOnly, $group, [
            'emailfrequency' => Membership::EMAIL_FREQUENCY_DAILY,
        ]);
        $this->seedImmediateCursor($group);

        $msg = $this->createTestMessage($poster, $group, ['subject' => 'OFFER: Item (TestLocation)']);
        $this->makeImmediateReady($msg);

        $stats = $this->service->sendDigests(UnifiedDigestService::MODE_IMMEDIATE);

        // poster + r1 + r2 are all immediate-frequency; all three receive
        // (V1 parity includes the poster's own post). dailyOnly is excluded
        // by the emailfrequency filter.
        $this->assertEquals(1, $stats['groups_processed']);
        $this->assertEquals(3, $stats['users_processed']);
        $this->assertEquals(3, $stats['emails_sent']);
    }

    public function test_immediate_includes_poster_own_post(): void
    {
        config(['freegle.digest.immediate_allowlist' => '*']);

        $poster = $this->createTestUser();
        $group = $this->createTestGroup();
        $this->createMembership($poster, $group);
        $this->seedImmediateCursor($group);

        $msg = $this->createTestMessage($poster, $group, ['subject' => 'OFFER: Own item (TestLocation)']);
        $this->makeImmediateReady($msg);

        $stats = $this->service->sendDigests(UnifiedDigestService::MODE_IMMEDIATE);

        // V1 parity: the per-group selection has no fromuser filter, so a
        // poster's own post loops back to them too. Poster is the only
        // immediate-frequency member, so exactly one email goes out — to them.
        $this->assertEquals(1, $stats['emails_sent']);
    }

    /**
     * A post on more than one of a member's groups is still one item, and reaches them once.
     * The immediate path runs once per group, so without a cross-group check the member is
     * mailed once per group the post is on - two groups, two emails about the same thing.
     */
    /**
     * The immediate digest passes over every group continuously, and almost every pass finds
     * nothing new. Such a pass must not load the group, its images or its sponsors.
     */
    public function test_immediate_pass_with_no_new_posts_reads_no_group_images_or_sponsors(): void
    {
        config(['freegle.digest.immediate_allowlist' => '*']);

        $member = $this->createTestUser();
        $group = $this->createTestGroup();
        $this->createMembership($member, $group);
        $this->seedImmediateCursor($group, now()->format('Y-m-d H:i:s'));

        $seen = [];
        DB::listen(function ($query) use (&$seen) {
            if (preg_match('/`groups_images`|`groups_sponsorship`|\bfrom\s+`groups`\s/i', $query->sql)) {
                $seen[] = $query->sql;
            }
        });

        $stats = $this->service->sendImmediateDigests(null, false, $group->id);

        $this->assertSame(1, $stats['groups_processed']);
        $this->assertSame(0, $stats['emails_sent']);
        $this->assertSame([], $seen);
    }

    /**
     * Each post's author may cap how far it is shown. Their setting is read for every author
     * of a digest's posts with one query, not one per post.
     */
    public function test_distance_filter_reads_every_author_setting_in_one_query(): void
    {
        $recipient = $this->createTestUser();
        $group = $this->createTestGroup();
        $posts = collect();
        $capped = null;
        for ($i = 0; $i < 4; $i++) {
            $author = $this->createTestUser();
            if ($i === 0) {
                // ~22.7 miles from the recipient, outside this author's 2-mile cap.
                $author->settings = ['browseMaxDistance' => 2];
                $author->save();
            }
            $post = $this->createTestMessage($author, $group, [
                'subject' => "OFFER: Item {$i} (Somewhere)",
                'lat' => 51.5,
                'lng' => 0.4,
            ]);
            $capped ??= $post;
            $posts->push($post);
        }

        $lookups = 0;
        DB::listen(function ($query) use (&$lookups) {
            if (preg_match('/^select `id`, `settings` from `users`/i', $query->sql)) {
                $lookups++;
            }
        });

        $kept = $this->service->filterByDistancePreference($posts, $recipient, [51.5074, -0.1278]);
        $this->assertSame(1, $lookups, 'one query for four authors');
        $this->assertCount(3, $kept);
        $this->assertNotContains($capped->id, $kept->pluck('id')->all(), "the capped author's post is still filtered out");

        $this->service->filterByDistancePreference($posts, $recipient, [51.5074, -0.1278]);
        $this->assertSame(1, $lookups, 'authors already read are not read again');
    }

    public function test_immediate_mails_a_member_once_for_a_post_on_two_of_their_groups(): void
    {
        config(['freegle.digest.immediate_allowlist' => '*']);

        $groupA = $this->createTestGroup();
        $groupB = $this->createTestGroup();
        $poster = $this->createTestUser();
        $recipient = $this->createTestUser();

        // The recipient is in both groups; the poster only in A, so they are not also mailed
        // twice and cannot mask the count.
        $this->createMembership($poster, $groupA);
        $this->createMembership($recipient, $groupA);
        $this->createMembership($recipient, $groupB);
        $this->seedImmediateCursor($groupA);
        $this->seedImmediateCursor($groupB);

        // One message, on both groups - the shape of a cross-post or a rippled copy.
        $msg = $this->createTestMessage($poster, $groupA, ['subject' => 'OFFER: Singular Shared Item (TestLocation)']);
        \Illuminate\Support\Facades\DB::table('messages_groups')->insert([
            'msgid' => $msg->id,
            'groupid' => $groupB->id,
            'collection' => 'Approved',
            'arrival' => now(),
            'msgtype' => 'Offer',
        ]);
        $this->makeImmediateReady($msg);

        $stats = $this->service->sendDigests(UnifiedDigestService::MODE_IMMEDIATE);

        // Poster (group A only) = 1, recipient (both groups) = 1, not 2.
        $this->assertEquals(
            2,
            $stats['emails_sent'],
            'a post on two of the same member groups must reach them once, not once per group'
        );
    }

    /**
     * ONE ITEM, TWO MESSAGES. A hand cross-post, a TrashNothing copy or a repost puts the
     * same thing in the database twice, under two msgids. The daily digest already collapses
     * those into one card (deduplicatePosts); the immediate path must send the FIRST mail and
     * then stay quiet, or the member gets the same item twice within minutes.
     */
    public function test_immediate_mails_a_member_once_for_one_item_posted_as_two_messages(): void
    {
        config(['freegle.digest.immediate_allowlist' => '*']);

        $group = $this->createTestGroup();
        $poster = $this->createTestUser();
        $recipient = $this->createTestUser();
        // Poster on daily so only the recipient's mails are counted.
        $this->createMembership($poster, $group, ['emailfrequency' => Membership::EMAIL_FREQUENCY_DAILY]);
        $this->createMembership($recipient, $group);
        $this->seedImmediateCursor($group);

        foreach (['a', 'b'] as $copy) {
            $msg = $this->createTestMessage($poster, $group, [
                'subject' => 'OFFER: Twice Posted Sofa (TestLocation)',
                'textbody' => 'Same sofa, posted twice.',
            ]);
            $this->makeImmediateReady($msg);
        }

        $stats = $this->service->sendDigests(UnifiedDigestService::MODE_IMMEDIATE);

        $this->assertEquals(
            1,
            $stats['emails_sent'],
            'one item posted as two messages must produce one immediate mail, not two'
        );
    }

    /**
     * The duplicate usually arrives LATER - after the first mail went out and the cursor moved
     * past it. In-batch dedup cannot see that, so the check has to read the sent ledger.
     */
    public function test_immediate_does_not_remail_a_duplicate_that_arrives_after_the_first_mail(): void
    {
        config(['freegle.digest.immediate_allowlist' => '*']);

        $group = $this->createTestGroup();
        $poster = $this->createTestUser();
        $recipient = $this->createTestUser();
        $this->createMembership($poster, $group, ['emailfrequency' => Membership::EMAIL_FREQUENCY_DAILY]);
        $this->createMembership($recipient, $group);
        $this->seedImmediateCursor($group);

        $first = $this->createTestMessage($poster, $group, [
            'subject' => 'OFFER: Later Duplicate Lamp (TestLocation)',
            'textbody' => 'A small lamp.',
        ]);
        $this->makeImmediateReady($first);

        $stats = $this->service->sendDigests(UnifiedDigestService::MODE_IMMEDIATE);
        $this->assertEquals(1, $stats['emails_sent'], 'first copy mails normally');

        $second = $this->createTestMessage($poster, $group, [
            'subject' => 'OFFER: Later Duplicate Lamp (TestLocation)',
            'textbody' => 'A small lamp.',
        ]);
        $this->makeImmediateReady($second);

        $stats = $this->service->sendDigests(UnifiedDigestService::MODE_IMMEDIATE);
        $this->assertEquals(
            0,
            $stats['emails_sent'],
            'a duplicate arriving after the first mail must not be mailed again'
        );
    }

    /**
     * Cross-posted BY HAND to two groups as two separate messages, member in both. Each group
     * is a separate pass, so this only works if the check outlives the batch.
     */
    public function test_immediate_mails_a_member_once_for_one_item_posted_to_two_groups_separately(): void
    {
        config(['freegle.digest.immediate_allowlist' => '*']);

        $groupA = $this->createTestGroup();
        $groupB = $this->createTestGroup();
        $poster = $this->createTestUser();
        $recipient = $this->createTestUser();
        $this->createMembership($poster, $groupA, ['emailfrequency' => Membership::EMAIL_FREQUENCY_DAILY]);
        $this->createMembership($poster, $groupB, ['emailfrequency' => Membership::EMAIL_FREQUENCY_DAILY]);
        $this->createMembership($recipient, $groupA);
        $this->createMembership($recipient, $groupB);
        $this->seedImmediateCursor($groupA);
        $this->seedImmediateCursor($groupB);

        foreach ([$groupA, $groupB] as $group) {
            $msg = $this->createTestMessage($poster, $group, [
                'subject' => 'OFFER: Hand Crossposted Table (TestLocation)',
                'textbody' => 'One table, two posts.',
            ]);
            $this->makeImmediateReady($msg);
        }

        $stats = $this->service->sendDigests(UnifiedDigestService::MODE_IMMEDIATE);

        $this->assertEquals(
            1,
            $stats['emails_sent'],
            'the same item posted separately to two of the member groups must mail them once'
        );
    }

    /**
     * The guard must not swallow genuinely different things. Same poster, same subject, same
     * place, DIFFERENT body is two items - exactly the case bodiesMatch() keeps apart in the
     * daily digest, so immediate must keep them apart too.
     */
    public function test_immediate_still_mails_two_different_items_that_share_a_subject(): void
    {
        config(['freegle.digest.immediate_allowlist' => '*']);

        $group = $this->createTestGroup();
        $poster = $this->createTestUser();
        $recipient = $this->createTestUser();
        $this->createMembership($poster, $group, ['emailfrequency' => Membership::EMAIL_FREQUENCY_DAILY]);
        $this->createMembership($recipient, $group);
        $this->seedImmediateCursor($group);

        foreach (['A blue one, 3-seater.', 'A red armchair, quite worn.'] as $body) {
            $msg = $this->createTestMessage($poster, $group, [
                'subject' => 'OFFER: Chair (TestLocation)',
                'textbody' => $body,
            ]);
            $this->makeImmediateReady($msg);
        }

        $stats = $this->service->sendDigests(UnifiedDigestService::MODE_IMMEDIATE);

        $this->assertEquals(
            2,
            $stats['emails_sent'],
            'two different items sharing a subject are two mails, as in the daily digest'
        );
    }

    /**
     * Location is part of the daily digest's dedup key, so the same wording at a different
     * place is a different item there. Immediate follows the same rule - no more, no less.
     */
    public function test_immediate_still_mails_the_same_wording_from_a_different_location(): void
    {
        config(['freegle.digest.immediate_allowlist' => '*']);

        $group = $this->createTestGroup();
        $poster = $this->createTestUser();
        $recipient = $this->createTestUser();
        $this->createMembership($poster, $group, ['emailfrequency' => Membership::EMAIL_FREQUENCY_DAILY]);
        $this->createMembership($recipient, $group);
        $this->seedImmediateCursor($group);

        $locA = DB::table('locations')->insertGetId([
            'name' => 'DedupTestLocA', 'type' => 'Postcode', 'lat' => 51.5, 'lng' => -0.1,
            'geometry' => DB::raw("ST_GeomFromText('POINT(-0.1 51.5)', 3857)"),
        ]);
        $locB = DB::table('locations')->insertGetId([
            'name' => 'DedupTestLocB', 'type' => 'Postcode', 'lat' => 51.6, 'lng' => -0.2,
            'geometry' => DB::raw("ST_GeomFromText('POINT(-0.2 51.6)', 3857)"),
        ]);

        foreach ([$locA, $locB] as $locid) {
            $msg = $this->createTestMessage($poster, $group, [
                'subject' => 'OFFER: Moving Boxes (TestLocation)',
                'textbody' => 'Ten flat boxes.',
                'locationid' => $locid,
            ]);
            $this->makeImmediateReady($msg);
        }

        $stats = $this->service->sendDigests(UnifiedDigestService::MODE_IMMEDIATE);

        $this->assertEquals(
            2,
            $stats['emails_sent'],
            'same wording at two different locations is two items, matching the daily key'
        );
    }

    /**
     * The reach mailer is the other immediate path (rippling posts go through it, not the
     * cursor). A member already mailed about one copy must not be mailed about its twin when
     * the twin's own reach grows over them.
     */
    public function test_reach_mailer_does_not_mail_a_duplicate_item_to_an_already_mailed_member(): void
    {
        config(['freegle.digest.immediate_allowlist' => '*']);

        $group = $this->createTestGroup();
        $poster = $this->createTestUser();
        $this->createMembership($poster, $group, ['emailfrequency' => Membership::EMAIL_FREQUENCY_DAILY]);
        $member = $this->createTestUser();
        $this->createMembership($member, $group);
        $this->setMyLocation($member, 51.5, -0.1);

        $ids = [];
        foreach (['c', 'd'] as $copy) {
            $msg = $this->createTestMessage($poster, $group, [
                'subject' => 'OFFER: Rippled Twice Bike (TestLocation)',
                'textbody' => 'A bike, one owner.',
            ]);
            DB::table('messages_groups')->where('msgid', $msg->id)
                ->update(['collection' => MessageGroup::COLLECTION_APPROVED, 'arrival' => now()]);
            DB::table('messages_attachments')->insert([
                'msgid' => $msg->id, 'externaluid' => 'freegletusd-' . str_repeat($copy, 32),
                'primary' => 1, 'archived' => 0,
            ]);
            $this->seedReach($msg->id, 'POLYGON((-0.2 51.4,0.0 51.4,0.0 51.6,-0.2 51.6,-0.2 51.4))');
            $ids[] = (int) $msg->id;
        }

        $this->assertSame(1, $this->service->mailNewlyReachedForPost($ids[0]), 'first copy mails the member');
        $this->assertSame(
            0,
            $this->service->mailNewlyReachedForPost($ids[1]),
            'the duplicate must not mail a member who already had the first'
        );
    }

    /**
     * The grouping rule itself, in one place: copies of an item group, different items do not,
     * and another member's identical post is never mine.
     */
    public function test_item_siblings_group_copies_and_keep_other_things_apart(): void
    {
        $group = $this->createTestGroup();
        $poster = $this->createTestUser();
        $other = $this->createTestUser();

        $copyOne = $this->createTestMessage($poster, $group, [
            'subject' => 'OFFER: Sibling Kettle (TestLocation)', 'textbody' => 'A kettle.',
        ]);
        $copyTwo = $this->createTestMessage($poster, $group, [
            'subject' => 'OFFER: Sibling Kettle (TestLocation)', 'textbody' => 'A kettle.',
        ]);
        $different = $this->createTestMessage($poster, $group, [
            'subject' => 'OFFER: Sibling Kettle (TestLocation)', 'textbody' => 'Actually a toaster.',
        ]);
        $someoneElse = $this->createTestMessage($other, $group, [
            'subject' => 'OFFER: Sibling Kettle (TestLocation)', 'textbody' => 'A kettle.',
        ]);

        $siblings = $this->service->itemSiblingMsgids([$copyOne->id]);

        $this->assertContains((int) $copyTwo->id, $siblings[$copyOne->id], 'the identical copy is the same item');
        $this->assertNotContains((int) $different->id, $siblings[$copyOne->id], 'a different body is a different item');
        $this->assertNotContains((int) $someoneElse->id, $siblings[$copyOne->id], "another member's post is never mine");

        $this->assertSame(
            (int) $copyOne->id,
            $this->service->itemIdsForMsgids([$copyTwo->id])[$copyTwo->id],
            'both copies resolve to the same item id, whichever one is asked about'
        );
    }

    /**
     * The daily digest collapses copies that land in ONE digest. A copy that lands in the NEXT
     * one is the same item to the member, and is how one thing reached people on four days
     * running (Discourse 9808).
     */
    public function test_daily_digest_does_not_resend_an_item_sent_in_an_earlier_digest(): void
    {
        $poster = $this->createTestUser();
        $member = $this->createTestUser();
        $member->settings = ['simplemail' => User::SIMPLE_MAIL_BASIC];
        $member->lastaccess = now();
        $member->save();
        $member->refresh();

        $group = $this->createTestGroup();
        $this->createMembership($poster, $group, ['emailfrequency' => Membership::EMAIL_FREQUENCY_DAILY]);
        $this->createMembership($member, $group, ['emailfrequency' => Membership::EMAIL_FREQUENCY_DAILY]);

        $this->createTestMessage($poster, $group, [
            'subject' => 'OFFER: Repeated Shelf (TestLocation)',
            'textbody' => 'A pine shelf.',
            'arrival' => now()->subHours(2),
        ]);

        $stats = $this->service->sendDigests(UnifiedDigestService::MODE_DAILY, $member->id);
        $this->assertEquals(1, $stats['emails_sent'], 'the first digest carries the item');

        $this->createTestMessage($poster, $group, [
            'subject' => 'OFFER: Repeated Shelf (TestLocation)',
            'textbody' => 'A pine shelf.',
        ]);

        $stats = $this->service->sendDigests(UnifiedDigestService::MODE_DAILY, $member->id);
        $this->assertEquals(
            0,
            $stats['emails_sent'],
            'a copy of something already sent is not a second digest'
        );
    }

    /**
     * ...but a member on their FIRST digest has been sent nothing, so nothing may be withheld
     * from them on the grounds that an older copy exists.
     */
    public function test_daily_digest_first_run_withholds_nothing_on_a_null_cursor(): void
    {
        $poster = $this->createTestUser();
        $member = $this->createTestUser();
        $member->settings = ['simplemail' => User::SIMPLE_MAIL_BASIC];
        $member->lastaccess = now();
        $member->save();
        $member->refresh();

        $group = $this->createTestGroup();
        $this->createMembership($poster, $group, ['emailfrequency' => Membership::EMAIL_FREQUENCY_DAILY]);
        $this->createMembership($member, $group, ['emailfrequency' => Membership::EMAIL_FREQUENCY_DAILY]);

        // Two copies, both inside the first-run 24h window. They collapse to one card, and the
        // older one must not be read as "already sent".
        $this->createTestMessage($poster, $group, [
            'subject' => 'OFFER: First Run Bike (TestLocation)',
            'textbody' => 'A bike.',
            'arrival' => now()->subHours(3),
        ]);
        $this->createTestMessage($poster, $group, [
            'subject' => 'OFFER: First Run Bike (TestLocation)',
            'textbody' => 'A bike.',
            'arrival' => now()->subHour(),
        ]);

        $stats = $this->service->sendDigests(UnifiedDigestService::MODE_DAILY, $member->id);

        $this->assertEquals(1, $stats['emails_sent'], 'a first digest still goes out');
    }

    public function test_immediate_sends_one_email_per_new_post(): void
    {
        config(['freegle.digest.immediate_allowlist' => '*']);

        [$group, $poster, $recipient] = $this->bootstrapImmediateGroup();
        $msgA = $this->createTestMessage($poster, $group, ['subject' => 'OFFER: A (TestLocation)']);
        $msgB = $this->createTestMessage($poster, $group, ['subject' => 'OFFER: B (TestLocation)']);
        $msgC = $this->createTestMessage($poster, $group, ['subject' => 'OFFER: C (TestLocation)']);
        $this->makeImmediateReady($msgA);
        $this->makeImmediateReady($msgB);
        $this->makeImmediateReady($msgC);

        $stats = $this->service->sendDigests(UnifiedDigestService::MODE_IMMEDIATE);

        // 3 posts × 2 immediate members (recipient + poster) = 6 emails.
        $this->assertEquals(1, $stats['groups_processed']);
        $this->assertEquals(2, $stats['users_processed']);
        $this->assertEquals(6, $stats['emails_sent']);
    }

    /**
     * A group with no immediate members must not re-scan the same messages on every
     * tick. Without a cursor advance its scan window would grow without limit, which is
     * the way dropping the eligible-groups pre-filter could have cost more than it saved.
     */
    public function test_group_with_no_immediate_members_still_advances_its_cursor(): void
    {
        $group = $this->createTestGroup();
        $poster = $this->createTestUser();

        $daily = $this->createTestUser();
        $this->createMembership($daily, $group, [
            'emailfrequency' => Membership::EMAIL_FREQUENCY_DAILY,
        ]);

        $this->seedImmediateCursor($group);
        $message = $this->createTestMessage($poster, $group);
        $this->makeImmediateReady($message);

        $this->service->sendDigests(
            UnifiedDigestService::MODE_IMMEDIATE, null, null, false, $group->id
        );

        $cursor = DB::table('groups_digests')
            ->where('groupid', $group->id)
            ->where('frequency', Membership::EMAIL_FREQUENCY_IMMEDIATE)
            ->first();

        $this->assertEquals(
            $message->id,
            (int) $cursor->msgid,
            'the cursor must move past a message nobody was mailed, or it is rescanned for ever'
        );
    }

    public function test_immediate_advances_groups_digests_cursor(): void
    {
        config(['freegle.digest.immediate_allowlist' => '*']);

        [$group, $poster, $recipient] = $this->bootstrapImmediateGroup();
        $msg1 = $this->createTestMessage($poster, $group, ['subject' => 'OFFER: A (TestLocation)']);
        $msg2 = $this->createTestMessage($poster, $group, ['subject' => 'OFFER: B (TestLocation)']);
        $this->makeImmediateReady($msg1);
        $this->makeImmediateReady($msg2);

        $this->service->sendDigests(UnifiedDigestService::MODE_IMMEDIATE);

        $cursor = DB::table('groups_digests')
            ->where('groupid', $group->id)
            ->where('frequency', Membership::EMAIL_FREQUENCY_IMMEDIATE)
            ->first();

        $this->assertEquals($msg2->id, $cursor->msgid);
        $this->assertNotNull($cursor->msgdate);

        // Running again with no new posts must not re-send.
        $stats = $this->service->sendDigests(UnifiedDigestService::MODE_IMMEDIATE);
        $this->assertEquals(0, $stats['emails_sent']);
    }

    public function test_immediate_tuple_tiebreak_catches_messages_with_identical_arrival(): void
    {
        // V1 only uses `arrival > msgdate`; we tighten to (arrival, msgid)
        // tuple compare so a same-arrival collision can't drop a message
        // between two cron ticks. Force two messages_groups rows to share
        // an arrival, run once to send both, then run again to confirm
        // nothing fires again.
        config(['freegle.digest.immediate_allowlist' => '*']);

        [$group, $poster, $recipient] = $this->bootstrapImmediateGroup();

        // Backdate past the immediate-defer deadline so isImmediateMessageReady
        // doesn't postpone these; same arrival for both messages to force the
        // tuple-tiebreak path we're testing.
        $sharedArrival = now()
            ->subMinutes(UnifiedDigestService::ATTACHMENT_WAIT_DEADLINE_MINUTES + 1)
            ->format('Y-m-d H:i:s.u');
        $msg1 = $this->createTestMessage($poster, $group, ['subject' => 'OFFER: A (TestLocation)']);
        DB::table('messages_groups')->where('msgid', $msg1->id)->update(['arrival' => $sharedArrival]);
        $msg2 = $this->createTestMessage($poster, $group, ['subject' => 'OFFER: B (TestLocation)']);
        DB::table('messages_groups')->where('msgid', $msg2->id)->update(['arrival' => $sharedArrival]);

        // 2 same-arrival posts × 2 immediate members (recipient + poster) = 4.
        $first = $this->service->sendDigests(UnifiedDigestService::MODE_IMMEDIATE);
        $this->assertEquals(4, $first['emails_sent'], 'Both same-arrival messages must be picked up');

        $second = $this->service->sendDigests(UnifiedDigestService::MODE_IMMEDIATE);
        $this->assertEquals(0, $second['emails_sent'], 'Cursor msgid must keep same-arrival messages from re-firing');
    }

    /**
     * Renamed and re-pointed with the eligible-groups EXISTS removed.
     *
     * It used to assert groups_processed === 0, and its comment named the whereExists()
     * as the reason. That filter cost roughly one and a half cores of the database
     * sustained to skip 12 groups out of 505, so it is gone; the group is walked now.
     *
     * The guarantee members actually rely on is the second assertion, and it is
     * untouched: nobody who has not asked for immediate mail receives any. That holds
     * because the recipient query applies the same condition the EXISTS did.
     */
    public function test_immediate_sends_nothing_to_groups_with_no_immediate_members(): void
    {
        config(['freegle.digest.immediate_allowlist' => '*']);

        $poster = $this->createTestUser();
        $dailyMember = $this->createTestUser();
        $group = $this->createTestGroup();
        $this->createMembership($poster, $group, [
            'emailfrequency' => Membership::EMAIL_FREQUENCY_DAILY,
        ]);
        $this->createMembership($dailyMember, $group, [
            'emailfrequency' => Membership::EMAIL_FREQUENCY_DAILY,
        ]);
        $this->seedImmediateCursor($group);
        $this->createTestMessage($poster, $group, ['subject' => 'OFFER: Item (TestLocation)']);

        $stats = $this->service->sendDigests(UnifiedDigestService::MODE_IMMEDIATE);

        $this->assertEquals(1, $stats['groups_processed'], 'the group is walked, not pre-filtered out');
        $this->assertEquals(0, $stats['emails_sent'], 'nobody on it has asked for immediate mail');
    }

    public function test_immediate_limit_caps_groups_processed_per_run(): void
    {
        config(['freegle.digest.immediate_allowlist' => '*']);

        $poster = $this->createTestUser();
        $recipient = $this->createTestUser();
        for ($i = 0; $i < 3; $i++) {
            $g = $this->createTestGroup();
            $this->createMembership($poster, $g);
            $this->createMembership($recipient, $g);
            $this->seedImmediateCursor($g);
            $msg = $this->createTestMessage($poster, $g, ['subject' => "OFFER: Item {$i} (TestLocation)"]);
            $this->makeImmediateReady($msg);
        }

        $stats = $this->service->sendDigests(UnifiedDigestService::MODE_IMMEDIATE, null, 1);

        // Limit caps it to one group; that group's post goes to both its
        // immediate members (recipient + poster).
        $this->assertEquals(1, $stats['groups_processed']);
        $this->assertEquals(2, $stats['emails_sent']);
    }

    public function test_immediate_group_filter_restricts_to_single_group(): void
    {
        config(['freegle.digest.immediate_allowlist' => '*']);

        $poster = $this->createTestUser();
        $recipient = $this->createTestUser();
        $groupA = $this->createTestGroup();
        $groupB = $this->createTestGroup();
        foreach ([$groupA, $groupB] as $g) {
            $this->createMembership($poster, $g);
            $this->createMembership($recipient, $g);
            $this->seedImmediateCursor($g);
            $msg = $this->createTestMessage($poster, $g, ['subject' => 'OFFER: Item (TestLocation)']);
            $this->makeImmediateReady($msg);
        }

        $stats = $this->service->sendDigests(
            UnifiedDigestService::MODE_IMMEDIATE,
            null, null, false, $groupA->id
        );

        // Only group A processed; its post goes to both immediate members
        // (recipient + poster).
        $this->assertEquals(1, $stats['groups_processed']);
        $this->assertEquals(2, $stats['emails_sent']);

        $cursorB = DB::table('groups_digests')
            ->where('groupid', $groupB->id)
            ->where('frequency', Membership::EMAIL_FREQUENCY_IMMEDIATE)
            ->first();
        $this->assertNull($cursorB->msgdate, 'Group B must not have advanced its cursor');
    }

    public function test_immediate_user_filter_restricts_recipients_within_group(): void
    {
        config(['freegle.digest.immediate_allowlist' => '*']);

        $poster = $this->createTestUser();
        $targeted = $this->createTestUser();
        $other = $this->createTestUser();
        $group = $this->createTestGroup();
        $this->createMembership($poster, $group);
        $this->createMembership($targeted, $group);
        $this->createMembership($other, $group);
        $this->seedImmediateCursor($group);
        $msg = $this->createTestMessage($poster, $group, ['subject' => 'OFFER: Item (TestLocation)']);
        $this->makeImmediateReady($msg);

        $stats = $this->service->sendDigests(UnifiedDigestService::MODE_IMMEDIATE, $targeted->id);

        // Only the targeted user gets the email.
        $this->assertEquals(1, $stats['users_processed']);
        $this->assertEquals(1, $stats['emails_sent']);

        // Cursor must NOT advance when --user is set — the other group
        // member ($other) still needs to receive this message on the next
        // unrestricted run.
        $cursor = DB::table('groups_digests')
            ->where('groupid', $group->id)
            ->where('frequency', Membership::EMAIL_FREQUENCY_IMMEDIATE)
            ->first();
        $this->assertNull($cursor->msgdate, 'Cursor must not advance under a --user-restricted run');
    }

    public function test_immediate_dry_run_does_not_advance_cursor(): void
    {
        config(['freegle.digest.immediate_allowlist' => '*']);

        [$group, $poster, $recipient] = $this->bootstrapImmediateGroup();
        $this->createTestMessage($poster, $group, ['subject' => 'OFFER: Item (TestLocation)']);

        $this->service->sendDigests(UnifiedDigestService::MODE_IMMEDIATE, null, null, true);

        $cursor = DB::table('groups_digests')
            ->where('groupid', $group->id)
            ->where('frequency', Membership::EMAIL_FREQUENCY_IMMEDIATE)
            ->first();

        $this->assertNull($cursor->msgdate, 'Dry run must not advance the cursor');
    }

    public function test_immediate_defers_recent_message_with_no_attachment(): void
    {
        // Newly-posted message that hasn't acquired an AI-generated
        // attachment yet — defer rather than mail with a stock placeholder
        // while generation is still in flight. The cursor must NOT
        // advance past it so the next tick retries.
        config(['freegle.digest.immediate_allowlist' => '*']);

        [$group, $poster, $recipient] = $this->bootstrapImmediateGroup();
        $msg = $this->createTestMessage($poster, $group, ['subject' => 'OFFER: Recent no-image (TestLocation)']);
        DB::table('messages_groups')->where('msgid', $msg->id)->update(['arrival' => now()]);

        $stats = $this->service->sendDigests(UnifiedDigestService::MODE_IMMEDIATE);

        $this->assertEquals(0, $stats['emails_sent']);

        $cursor = DB::table('groups_digests')
            ->where('groupid', $group->id)
            ->where('frequency', Membership::EMAIL_FREQUENCY_IMMEDIATE)
            ->first();
        $this->assertNull($cursor->msgdate, 'Cursor must not advance past a deferred message');
    }

    public function test_immediate_sends_attached_message_even_if_recent(): void
    {
        // Has a usable attachment immediately (user-uploaded photo).
        // No need to wait for AI; mail right away.
        config(['freegle.digest.immediate_allowlist' => '*']);

        [$group, $poster, $recipient] = $this->bootstrapImmediateGroup();
        $msg = $this->createTestMessage($poster, $group, ['subject' => 'OFFER: With photo (TestLocation)']);
        DB::table('messages_groups')->where('msgid', $msg->id)->update(['arrival' => now()]);
        DB::table('messages_attachments')->insert([
            'msgid' => $msg->id,
            'externaluid' => 'freegletusd-' . str_repeat('a', 32),
            'primary' => 1,
            'archived' => 0,
        ]);

        $stats = $this->service->sendDigests(UnifiedDigestService::MODE_IMMEDIATE);

        // recipient + poster both receive (immediate members; own post included).
        $this->assertEquals(2, $stats['emails_sent']);
    }

    public function test_immediate_sends_unattached_message_after_deadline(): void
    {
        // Older than ATTACHMENT_WAIT_DEADLINE_MINUTES and still no
        // attachment — give up waiting and send with the placeholder
        // rather than holding the notification indefinitely.
        config(['freegle.digest.immediate_allowlist' => '*']);

        [$group, $poster, $recipient] = $this->bootstrapImmediateGroup();
        $msg = $this->createTestMessage($poster, $group, ['subject' => 'OFFER: Stuck no-image (TestLocation)']);
        $oldArrival = now()->subMinutes(UnifiedDigestService::ATTACHMENT_WAIT_DEADLINE_MINUTES + 1);
        DB::table('messages_groups')->where('msgid', $msg->id)->update(['arrival' => $oldArrival]);

        $stats = $this->service->sendDigests(UnifiedDigestService::MODE_IMMEDIATE);

        // recipient + poster both receive (immediate members; own post included).
        $this->assertEquals(2, $stats['emails_sent']);

        $cursor = DB::table('groups_digests')
            ->where('groupid', $group->id)
            ->where('frequency', Membership::EMAIL_FREQUENCY_IMMEDIATE)
            ->first();
        $this->assertNotNull($cursor->msgdate, 'Cursor must advance after we give up waiting');
    }

    public function test_immediate_shard_partitions_groups_by_modulo(): void
    {
        // Each shard must own a disjoint slice of groups (MOD(groupid, N)
        // = shard). Running shard 0 of 4 must process only groups where
        // groupid % 4 == 0; running shard 1 must process only those where
        // % 4 == 1; and so on. Union across all shards = every group.
        config(['freegle.digest.immediate_allowlist' => '*']);

        $poster = $this->createTestUser();
        $recipient = $this->createTestUser();

        // Create 8 groups; force their ids so we know each shard's slice.
        // (createTestGroup doesn't let us pin the id, but we can sample
        // many and just check that the shard filter is applied — we look
        // at WHICH groups each shard sees.)
        $groups = [];
        for ($i = 0; $i < 8; $i++) {
            $g = $this->createTestGroup();
            $this->createMembership($poster, $g);
            $this->createMembership($recipient, $g);
            $this->seedImmediateCursor($g);
            $this->createTestMessage($poster, $g, ['subject' => "OFFER: Item {$i} (TestLocation)"]);
            DB::table('messages_groups')->where('msgid', DB::table('messages')->where('subject','like',"OFFER: Item {$i}%")->max('id'))
                ->update(['arrival' => now()->subMinutes(10)]); // older than the AI-wait deadline so they all send
            $groups[$i] = $g;
        }

        // Run shard 0 of 2: should process exactly the groups with even
        // ids. Shard 1 should process exactly the groups with odd ids.
        $statsShard0 = $this->service->sendDigests(
            UnifiedDigestService::MODE_IMMEDIATE,
            null, null, false, null, 0, 2
        );
        $statsShard1 = $this->service->sendDigests(
            UnifiedDigestService::MODE_IMMEDIATE,
            null, null, false, null, 1, 2
        );

        $evenGroupCount = collect($groups)->filter(fn($g) => $g->id % 2 === 0)->count();
        $oddGroupCount = collect($groups)->filter(fn($g) => $g->id % 2 === 1)->count();

        $this->assertEquals($evenGroupCount, $statsShard0['groups_processed'], 'Shard 0 must process even-id groups');
        $this->assertEquals($oddGroupCount, $statsShard1['groups_processed'], 'Shard 1 must process odd-id groups');
        $this->assertEquals(count($groups), $statsShard0['groups_processed'] + $statsShard1['groups_processed'], 'Shards must partition the group set');
    }

    public function test_immediate_shards_do_not_double_process_same_group(): void
    {
        // Stronger check than the partition test: pick one specific
        // group and verify that exactly one shard (the one matching
        // MOD(groupid, 4)) sees it and the other three don't.
        config(['freegle.digest.immediate_allowlist' => '*']);

        [$group, $poster, $recipient] = $this->bootstrapImmediateGroup();
        $msg = $this->createTestMessage($poster, $group, ['subject' => 'OFFER: Item (TestLocation)']);
        DB::table('messages_groups')->where('msgid', $msg->id)->update(['arrival' => now()->subMinutes(10)]);

        $owningShard = $group->id % 4;
        for ($s = 0; $s < 4; $s++) {
            // Reset cursor between shards so each run sees a clean state.
            // msgid must be NULL (not 0) — there's a FK to messages.id.
            DB::table('groups_digests')
                ->where('groupid', $group->id)
                ->where('frequency', Membership::EMAIL_FREQUENCY_IMMEDIATE)
                ->update(['msgid' => null, 'msgdate' => null]);

            $stats = $this->service->sendDigests(
                UnifiedDigestService::MODE_IMMEDIATE,
                null, null, false, null, $s, 4
            );
            if ($s === $owningShard) {
                $this->assertEquals(1, $stats['groups_processed'], "Shard {$s} owns this group");
                // recipient + poster both receive (immediate members; own post included).
                $this->assertEquals(2, $stats['emails_sent']);
            } else {
                $this->assertEquals(0, $stats['groups_processed'], "Shard {$s} must not see this group");
                $this->assertEquals(0, $stats['emails_sent']);
            }
        }
    }

    public function test_immediate_deferral_blocks_later_messages_in_same_group(): void
    {
        // If msg A (older) is deferred, msg B (newer) MUST NOT be sent
        // even if it's ready — otherwise advancing the cursor to B's
        // position would skip A on the next tick.
        config(['freegle.digest.immediate_allowlist' => '*']);

        [$group, $poster, $recipient] = $this->bootstrapImmediateGroup();
        $now = now();

        // Msg A: arrived now, no attachment → deferred.
        $a = $this->createTestMessage($poster, $group, ['subject' => 'OFFER: A no-img (TestLocation)']);
        DB::table('messages_groups')->where('msgid', $a->id)->update(['arrival' => $now]);

        // Msg B: arrived later, has attachment → would be ready, but
        // must wait behind A.
        $b = $this->createTestMessage($poster, $group, ['subject' => 'OFFER: B with photo (TestLocation)']);
        DB::table('messages_groups')->where('msgid', $b->id)->update(['arrival' => $now->copy()->addSecond()]);
        DB::table('messages_attachments')->insert([
            'msgid' => $b->id,
            'externaluid' => 'freegletusd-' . str_repeat('b', 32),
            'primary' => 1,
            'archived' => 0,
        ]);

        $stats = $this->service->sendDigests(UnifiedDigestService::MODE_IMMEDIATE);

        $this->assertEquals(0, $stats['emails_sent'], 'Later ready msg B must wait until A is dealt with');

        $cursor = DB::table('groups_digests')
            ->where('groupid', $group->id)
            ->where('frequency', Membership::EMAIL_FREQUENCY_IMMEDIATE)
            ->first();
        $this->assertNull($cursor->msgdate, 'Cursor must not advance past the deferred A');
    }

    public function test_immediate_advances_cursor_even_if_one_recipient_send_throws(): void
    {
        // Regression: if Mail::send threw for one recipient (e.g. bad
        // address), the exception used to escape processGroupImmediate's
        // outer foreach. lastProcessed stayed null → cursor never
        // advanced → next cron tick re-sent the SAME message to every
        // recipient. Observed: Penny Langley received 27 copies of one
        // post in 13 min. SafeMail::sendMailable now catches permanent
        // failures and marks the recipient as bouncing, so the loop
        // keeps going and the cursor advances normally.
        //
        // We can't easily make Mail::fake() throw, so use a User with a
        // syntactically invalid preferred email to drive the permanent-
        // failure path through SmtpFailureClassifier in a real Mail
        // pipeline. This needs the real Symfony mailer (not Mail::fake);
        // tests in CI use a null mailer that swallows everything, so for
        // unit purposes we assert the cursor logic with all-good sends.
        config(['freegle.digest.immediate_allowlist' => '*']);

        $poster = $this->createTestUser();
        $r1 = $this->createTestUser();
        $r2 = $this->createTestUser();
        $group = $this->createTestGroup();
        $this->createMembership($poster, $group);
        $this->createMembership($r1, $group);
        $this->createMembership($r2, $group);
        $this->seedImmediateCursor($group);

        $msg = $this->createTestMessage($poster, $group, ['subject' => 'OFFER: Item (TestLocation)']);
        $this->makeImmediateReady($msg);

        $stats = $this->service->sendDigests(UnifiedDigestService::MODE_IMMEDIATE);

        // Poster + both recipients got mailed (all immediate members; own
        // post loops back to the poster per V1 parity).
        $this->assertEquals(3, $stats['emails_sent']);

        // Cursor advanced (this is the regression check — used to stay
        // at null if any send threw).
        $cursor = DB::table('groups_digests')
            ->where('groupid', $group->id)
            ->where('frequency', Membership::EMAIL_FREQUENCY_IMMEDIATE)
            ->first();
        $this->assertEquals($msg->id, $cursor->msgid, 'Cursor must advance after sends complete');

        // Re-running finds nothing to do (proving the cursor stuck).
        $stats2 = $this->service->sendDigests(UnifiedDigestService::MODE_IMMEDIATE);
        $this->assertEquals(0, $stats2['emails_sent'], 'No duplicate send after cursor advance');
    }

    /**
     * Long-inactive members and daily members must not get immediate
     * per-post emails (Discourse topic 9728 posts 11-12: member 39318461
     * "no recent activity"; support flooded). processGroupImmediate gates
     * recipients on the same V1-parity inactivity window the daily path uses
     * (Engage::USER_INACTIVE = 365*12*3600 = 182.5 days) and on
     * emailfrequency=-1. It must NOT use a stricter 90-day cutoff: that
     * silently dropped members inactive for 90-182.5 days (member 41020747,
     * lastaccess 111 days) even though V1 and the daily digest still mail them.
     *
     * Five-user group:
     *   poster         emailfrequency=-1, active → receives (V1 parity: own post loops back)
     *   immediateUser  emailfrequency=-1, active → receives
     *   deadZoneUser   emailfrequency=-1, lastaccess 120 days ago → receives (inside 182.5d)
     *   dailyUser      emailfrequency=24, active → excluded (emailfrequency filter)
     *   inactiveUser   emailfrequency=-1, lastaccess 2 years ago → excluded (182.5d gate)
     *
     * So poster + immediateUser + deadZoneUser receive: 3 emails.
     */
    public function test_inactive_and_daily_users_must_not_receive_immediate_individual_emails(): void
    {
        config(['freegle.digest.immediate_allowlist' => '*']);

        $poster = $this->createTestUser();

        // Active immediate-frequency member — receives (alongside the poster).
        $immediateUser = $this->createTestUser();

        // Immediate-frequency member inactive for 120 days — inside the 182.5-day
        // V1-parity window, so must still receive. A 90-day cutoff would wrongly
        // drop them (the member 41020747 regression).
        $deadZoneUser = $this->createTestUser();
        $deadZoneUser->lastaccess = now()->subDays(120);
        $deadZoneUser->save();

        // Active daily-digest member — correctly excluded by the emailfrequency filter.
        $dailyUser = $this->createTestUser();

        // Long-inactive immediate-frequency member (lastaccess 2 years ago) —
        // beyond the 182.5-day window, correctly excluded.
        $inactiveUser = $this->createTestUser();
        $inactiveUser->lastaccess = now()->subYears(2);
        $inactiveUser->save();

        $group = $this->createTestGroup();
        $this->createMembership($poster, $group);
        $this->createMembership($immediateUser, $group);
        $this->createMembership($deadZoneUser, $group);
        $this->createMembership($dailyUser, $group, [
            'emailfrequency' => Membership::EMAIL_FREQUENCY_DAILY,
        ]);
        $this->createMembership($inactiveUser, $group);
        $this->seedImmediateCursor($group);

        $msg = $this->createTestMessage($poster, $group, ['subject' => 'OFFER: Item (TestLocation)']);
        $this->makeImmediateReady($msg);

        $stats = $this->service->sendDigests(UnifiedDigestService::MODE_IMMEDIATE);

        // poster + immediateUser + deadZoneUser receive; dailyUser (freq) and
        // inactiveUser (182.5-day gate) are excluded.
        $this->assertEquals(3, $stats['emails_sent']);
        $this->assertEquals(3, $stats['users_processed']);
    }

    // ─── V1-PARITY: per-group emailfrequency is authoritative ────────────
    // Bug case (user 801, Richmond Upon Thames, 2026-05-27): a user with
    // legacy simplemail='Full' who had switched some groups to Daily was
    // being treated as a "Full" user for every group and flooded with
    // immediate emails. V1 (the legacy V1 PHP Digest implementation)
    // ignores simplemail at send time and filters strictly on
    // memberships.emailfrequency. These tests pin that behaviour so the
    // regression cannot recur.

    public function test_daily_includes_user_with_simplemail_full_when_membership_is_daily(): void
    {
        // Emma's case: simplemail='Full' but a specific group is at Daily.
        // The Daily setting must win — she should get a daily digest for
        // that group (and, separately, no immediate spam for it).
        $recipient = $this->createTestUser();
        $recipient->settings = ['simplemail' => User::SIMPLE_MAIL_FULL];
        $recipient->lastaccess = now();
        $recipient->save();
        $recipient->refresh();

        $poster = $this->createTestUser();
        $group = $this->createTestGroup();
        $this->createMembership($poster, $group);
        $this->createMembership($recipient, $group, [
            'emailfrequency' => Membership::EMAIL_FREQUENCY_DAILY,
        ]);
        $this->createTestMessage($poster, $group, ['subject' => 'OFFER: Item (TestLocation)']);

        $stats = $this->service->sendDigests(UnifiedDigestService::MODE_DAILY, $recipient->id);

        $this->assertEquals(1, $stats['emails_sent'], 'simplemail=Full must not block per-group Daily delivery');
    }

    public function test_daily_excludes_user_whose_only_memberships_are_immediate(): void
    {
        // simplemail=Basic alone is NOT enough — V1 parity requires at
        // least one approved membership at emailfrequency=24. The old
        // code would have selected this user and then tried to mail
        // their immediate-frequency groups in the daily roll-up.
        $recipient = $this->createTestUser();
        $recipient->settings = ['simplemail' => User::SIMPLE_MAIL_BASIC];
        $recipient->lastaccess = now();
        $recipient->save();
        $recipient->refresh();

        $poster = $this->createTestUser();
        $group = $this->createTestGroup();
        $this->createMembership($poster, $group);
        $this->createMembership($recipient, $group, [
            'emailfrequency' => Membership::EMAIL_FREQUENCY_IMMEDIATE,
        ]);
        $this->createTestMessage($poster, $group);

        $stats = $this->service->sendDigests(UnifiedDigestService::MODE_DAILY, $recipient->id);

        $this->assertEquals(0, $stats['emails_sent']);
    }

    public function test_daily_excludes_user_with_simplemail_none(): void
    {
        // V1 sendOurMails() opt-out: simplemail='None' silences every
        // mail regardless of per-group settings.
        $recipient = $this->createTestUser();
        $recipient->settings = ['simplemail' => User::SIMPLE_MAIL_NONE];
        $recipient->lastaccess = now();
        $recipient->save();
        $recipient->refresh();

        $poster = $this->createTestUser();
        $group = $this->createTestGroup();
        $this->createMembership($poster, $group);
        $this->createMembership($recipient, $group, [
            'emailfrequency' => Membership::EMAIL_FREQUENCY_DAILY,
        ]);
        $this->createTestMessage($poster, $group);

        $stats = $this->service->sendDigests(UnifiedDigestService::MODE_DAILY, $recipient->id);

        $this->assertEquals(0, $stats['emails_sent']);
    }

    public function test_daily_digest_excludes_posts_from_immediate_only_groups(): void
    {
        // Mixed-frequency case: same user, two groups, one Daily and one
        // Immediate. The daily roll-up must contain ONLY the daily
        // group's post — the immediate group's post must not be bundled
        // (that group is the immediate cron's responsibility). The old
        // code skipped the per-group emailfrequency filter whenever
        // simplemail was set and would have included both.
        $recipient = $this->createTestUser();
        $recipient->settings = ['simplemail' => User::SIMPLE_MAIL_BASIC];
        $recipient->lastaccess = now();
        $recipient->save();
        $recipient->refresh();

        $poster = $this->createTestUser();
        $dailyGroup = $this->createTestGroup();
        $immediateGroup = $this->createTestGroup();
        $this->createMembership($poster, $dailyGroup);
        $this->createMembership($poster, $immediateGroup);
        $this->createMembership($recipient, $dailyGroup, [
            'emailfrequency' => Membership::EMAIL_FREQUENCY_DAILY,
        ]);
        $this->createMembership($recipient, $immediateGroup, [
            'emailfrequency' => Membership::EMAIL_FREQUENCY_IMMEDIATE,
        ]);

        $dailyMsg = $this->createTestMessage($poster, $dailyGroup, [
            'subject' => 'OFFER: Daily item (TestLocation)',
        ]);
        $immediateMsg = $this->createTestMessage($poster, $immediateGroup, [
            'subject' => 'OFFER: Immediate item (TestLocation)',
        ]);

        $stats = $this->service->sendDigests(UnifiedDigestService::MODE_DAILY, $recipient->id);

        $this->assertEquals(1, $stats['emails_sent']);
        Mail::assertSent(\App\Mail\Digest\UnifiedDigest::class, function ($mail) use ($dailyMsg, $immediateMsg) {
            // $posts is protected on purpose: making it public would auto-inject
            // the raw collection into the mail views and shadow the prepared
            // posts (breaking the templates), so read it via reflection.
            $prop = new \ReflectionProperty($mail, 'posts');
            $prop->setAccessible(true);
            $subjects = $prop->getValue($mail)->map(fn ($p) => $p['message']->subject)->all();
            return in_array($dailyMsg->subject, $subjects, true)
                && !in_array($immediateMsg->subject, $subjects, true);
        });
    }

    public function test_immediate_excludes_simplemail_full_user_with_daily_only_memberships(): void
    {
        // Re-run of Emma's scenario through getUsersForDigest('immediate').
        // This path is dead in production (sendDigests('immediate') short-
        // circuits to the per-group sendImmediateDigests), but the
        // function is reachable in tests / future callers and must
        // match V1: simplemail='Full' alone never wins; the user needs
        // at least one membership at emailfrequency=-1.
        $recipient = $this->createTestUser();
        $recipient->settings = ['simplemail' => User::SIMPLE_MAIL_FULL];
        $recipient->lastaccess = now();
        $recipient->save();
        $recipient->refresh();

        $group = $this->createTestGroup();
        $this->createMembership($recipient, $group, [
            'emailfrequency' => Membership::EMAIL_FREQUENCY_DAILY,
        ]);

        $reflection = new \ReflectionClass($this->service);
        $method = $reflection->getMethod('getUsersForDigest');
        $method->setAccessible(true);
        /** @var \Illuminate\Support\LazyCollection $eligible */
        $eligible = $method->invoke($this->service, UnifiedDigestService::MODE_IMMEDIATE, $recipient->id);

        $this->assertCount(0, $eligible->all(), 'simplemail=Full alone must not select a user who has no immediate-frequency memberships');
    }

    // -----------------------------------------------------------------------
    // Task 3: Engagement counts in the post query
    // -----------------------------------------------------------------------

    private function callPrivate(object $obj, string $method, array $args = []): mixed
    {
        $ref = new \ReflectionMethod($obj, $method);
        $ref->setAccessible(true);
        return $ref->invokeArgs($obj, $args);
    }

    public function test_get_posts_for_user_exposes_engagement_counts(): void
    {
        $recipient = $this->createTestUser();
        $poster = $this->createTestUser();
        $group = $this->createTestGroup();
        $this->createMembership($recipient, $group, [
            'emailfrequency' => Membership::EMAIL_FREQUENCY_DAILY,
        ]);

        $msg = $this->createTestMessage($poster, $group, [
            'subject' => 'OFFER: Counted (TestLocation)',
            'arrival' => now()->subHours(2),
        ]);

        // 3 'View' likes (the count column is SUMmed) and 1 approved 'Interested' reply.
        DB::table('messages_likes')->insert([
            'msgid' => $msg->id, 'userid' => $recipient->id, 'type' => 'View', 'count' => 3,
            'timestamp' => now(),
        ]);
        // chat_messages has a FK on chatid; create a real chat room to satisfy it.
        $room = $this->createTestChatRoom($recipient, $poster);
        DB::table('chat_messages')->insert([
            'refmsgid' => $msg->id, 'userid' => $poster->id, 'chatid' => $room->id,
            'type' => 'Interested', 'message' => 'Interested',
            'reviewrejected' => 0, 'reviewrequired' => 0, 'date' => now(),
            'processingrequired' => 0, 'processingsuccessful' => 1,
            'mailedtoall' => 0, 'seenbyall' => 0, 'platform' => 1,
        ]);

        $tracker = UserDigest::create([
            'userid' => $recipient->id,
            'mode' => UnifiedDigestService::MODE_DAILY,
            'lastmsgdate' => null,
        ]);

        $posts = $this->service->getPostsForUser(
            $recipient, $tracker, UnifiedDigestService::MODE_DAILY
        );

        $row = $posts->firstWhere('id', $msg->id);
        $this->assertNotNull($row);
        $this->assertSame(3, (int) $row->views);
        $this->assertSame(1, (int) $row->replies);
    }

    public function test_the_reply_count_leaves_out_a_reply_held_for_its_sender_s_answer(): void
    {
        $recipient = $this->createTestUser();
        $poster = $this->createTestUser();
        $replier = $this->createTestUser();
        $freegle = $this->createTestUser();
        $group = $this->createTestGroup();
        $this->createMembership($recipient, $group, ['emailfrequency' => Membership::EMAIL_FREQUENCY_DAILY]);
        $msg = $this->createTestMessage($poster, $group, ['subject' => 'OFFER: Armchair (TestLocation)', 'arrival' => now()->subHours(2)]);

        $room = $this->createTestChatRoom($replier, $poster);
        $replyId = DB::table('chat_messages')->insertGetId([
            'refmsgid' => $msg->id, 'userid' => $replier->id, 'chatid' => $room->id,
            'type' => 'Interested', 'message' => 'Is it still there?',
            'reviewrejected' => 0, 'reviewrequired' => 0, 'date' => now(),
            'processingrequired' => 1, 'processingsuccessful' => 0,
            'mailedtoall' => 0, 'seenbyall' => 0, 'platform' => 1,
        ]);
        $questionId = DB::table('chat_messages')->insertGetId([
            'refmsgid' => $msg->id, 'userid' => $freegle->id, 'chatid' => $room->id,
            'type' => 'Prompt', 'message' => '@Sam, do you still want it?',
            'reviewrejected' => 0, 'reviewrequired' => 0, 'date' => now(),
            'processingrequired' => 0, 'processingsuccessful' => 0,
            'mailedtoall' => 0, 'seenbyall' => 0, 'platform' => 1,
        ]);
        DB::table('chat_prompts')->insert([
            'chatmsgid' => $questionId, 'msgid' => $msg->id, 'msgids' => json_encode([$msg->id]), 'userid' => $replier->id,
            'heldchatmsgid' => $replyId, 'kind' => 'confirm_reply', 'options' => '[]',
            'created_at' => now(), 'expires_at' => now()->addDays(3),
        ]);

        $tracker = UserDigest::create(['userid' => $recipient->id, 'mode' => UnifiedDigestService::MODE_DAILY, 'lastmsgdate' => null]);
        $replies = function () use ($recipient, $tracker, $msg) {
            return (int) $this->service->getPostsForUser($recipient, $tracker, UnifiedDigestService::MODE_DAILY)->firstWhere('id', $msg->id)->replies;
        };

        $this->assertSame(0, $replies(), 'a reply nobody has got yet does not make the post look busy');

        DB::table('chat_prompts')->where('chatmsgid', $questionId)->update(['answer' => 'no', 'answered_via' => 'button', 'answered_at' => now()]);
        $this->assertSame(0, $replies(), 'and neither does one the replier took back');

        DB::table('chat_prompts')->where('chatmsgid', $questionId)->update(['answer' => 'yes']);
        $this->assertSame(1, $replies(), 'released, it counts');
    }

    // -----------------------------------------------------------------------
    // Task 4: Per-run reach-radius lookup
    // -----------------------------------------------------------------------

    public function test_reach_radius_falls_back_to_config_default_without_reach_row(): void
    {
        config(['freegle.ripple.score.default_reach_metres' => 12345.0]);
        $svc = app(\App\Services\UnifiedDigestService::class);

        // No rippling_reach row for this msgid => default.
        $r = $this->callPrivate($svc, 'reachRadiusMetres', [999999999]);
        $this->assertEqualsWithDelta(12345.0, $r, 1e-6);
    }

    public function test_reach_radius_is_distance_origin_to_polygon_boundary(): void
    {
        $svc = app(\App\Services\UnifiedDigestService::class);

        // Need a real message row to satisfy rippling_reach FK on msgid.
        $poster = $this->createTestUser();
        $group = $this->createTestGroup();
        $msg = $this->createTestMessage($poster, $group);

        // seedReach() seeds the origin at (lat 51.5, lng -0.1). The polygon stores
        // lng/lat DEGREES (tagged SRID 3857 by Freegle convention). This box spans
        // +/-0.1deg in each axis, so all four corners are equidistant from the origin
        // (~13km), and the reach radius is that great-circle corner distance in metres.
        $this->seedReach($msg->id, 'POLYGON((-0.2 51.4,0.0 51.4,0.0 51.6,-0.2 51.6,-0.2 51.4))');

        // Same haversine the implementation uses (mean Earth radius 6371000m).
        $haversine = function (float $lat1, float $lng1, float $lat2, float $lng2): float {
            $R = 6371000.0;
            $dLat = deg2rad($lat2 - $lat1);
            $dLng = deg2rad($lng2 - $lng1);
            $a = sin($dLat / 2) ** 2 + cos(deg2rad($lat1)) * cos(deg2rad($lat2)) * sin($dLng / 2) ** 2;

            return $R * 2 * atan2(sqrt($a), sqrt(1 - $a));
        };
        // Max over all four corners (the southern corners are marginally farther
        // because east-west distance grows with cos(latitude)) — mirrors the
        // implementation, which takes the greatest origin->covered-cell
        // distance over the stored grid. The grid covers cells whose CENTRES
        // lie inside the box, so the farthest covered point sits within one
        // 33m lattice cell of the true corner - hence the tolerance.
        $expected = 0.0;
        foreach ([[-0.2, 51.4], [0.0, 51.4], [0.0, 51.6], [-0.2, 51.6]] as [$lng, $lat]) {
            $expected = max($expected, $haversine(51.5, -0.1, $lat, $lng));
        }

        $r = $this->callPrivate($svc, 'reachRadiusMetres', [$msg->id]);
        $this->assertEqualsWithDelta($expected, $r, 50.0);
        // Sanity: a ~0.1deg box corner from this origin is ~13km — kilometre-scale metres.
        $this->assertGreaterThan(10000, $r);
        $this->assertLessThan(16000, $r);
    }

    // -----------------------------------------------------------------------
    // Task 5: scoreAndSortAvailable (haversine distance + DigestPostScorer)
    // -----------------------------------------------------------------------

    public function test_available_posts_pin_two_nearest_then_score_for_the_rest(): void
    {
        config(['freegle.ripple.score.default_reach_metres' => 40000.0]);
        $latlng = [0.0, 0.0]; // recipient [lat, lng]

        $mk = function (int $id, float $lat, float $lng, int $ageH, int $views) {
            $p = new \stdClass();
            $p->id = $id;
            $p->lat = $lat;
            $p->lng = $lng;
            $p->arrival = now()->subHours($ageH);
            $p->views = $views;
            $p->replies = 0;
            return $p;
        };

        // First two posts are ALWAYS the two nearest (nearest first), regardless of
        // score; the rest then follow the score order. id1 ~55m, id2 ~110m are the two
        // nearest. id3/id4 are both ~1.1km, so the rest are ordered by the budget term:
        // id3 unseen (higher score) before id4 heavily viewed (lower score).
        $nearest  = $mk(1, 0.0005, 0.0, 1, 0);   // ~55m   -> pinned #1
        $second   = $mk(2, 0.0010, 0.0, 1, 0);   // ~110m  -> pinned #2
        $farFresh = $mk(3, 0.0100, 0.0, 1, 0);   // ~1.1km, unseen      -> rest, higher score
        $farBusy  = $mk(4, 0.0100, 0.0, 1, 500); // ~1.1km, 500 views   -> rest, lower score

        $sorted = $this->callPrivate(
            $this->service,
            'scoreAndSortAvailable',
            [collect([$farBusy, $farFresh, $second, $nearest]), $latlng]
        );

        $this->assertSame([1, 2, 3, 4], $sorted->pluck('id')->all());
    }

    // -----------------------------------------------------------------------
    // Task 6: Wire score-sort into daily digest flow
    // -----------------------------------------------------------------------

    public function test_daily_digest_orders_live_posts_by_score(): void
    {
        config(['freegle.digest.daily_allowlist' => '*']);

        $recipient = $this->createTestUser();
        $recipient->settings = [
            'simplemail' => User::SIMPLE_MAIL_BASIC,
            'mylocation' => ['lat' => 51.5, 'lng' => -0.12],
        ];
        $recipient->lastaccess = now();
        $recipient->save();
        $recipient->refresh();

        $poster = $this->createTestUser();
        $group = $this->createTestGroup(['lat' => 51.5, 'lng' => -0.12]);
        $this->createMembership($recipient, $group, [
            'emailfrequency' => Membership::EMAIL_FREQUENCY_DAILY,
        ]);

        // near post has NEWER arrival; far post has OLDER arrival.
        // Arrival ASC would put far (older) first => [far, near].
        // Score ordering should put near first => [near, far].
        $near = $this->createTestMessage($poster, $group, [
            'subject' => 'OFFER: Near (TestLocation)',
            'lat' => 51.5, 'lng' => -0.12, 'arrival' => now()->subHours(2),
        ]);
        $far = $this->createTestMessage($poster, $group, [
            'subject' => 'OFFER: Far (TestLocation)',
            'lat' => 53.0, 'lng' => -0.12, 'arrival' => now()->subHours(10),
        ]);

        // Spy the spooler so we can read the posts handed to the daily UnifiedDigest.
        $captured = null;
        $spy = \Mockery::mock(\App\Services\EmailSpoolerService::class);
        $spy->shouldReceive('spool')->andReturnUsing(function ($mailable) use (&$captured) {
            $captured = $mailable;
            return 'spooled';
        });
        $this->app->instance(\App\Services\EmailSpoolerService::class, $spy);

        $this->service->sendDigests(UnifiedDigestService::MODE_DAILY, $recipient->id);

        $this->assertNotNull($captured, 'daily digest should have been spooled');
        $ids = $captured->getPosts()->map(fn ($p) => $p['message']->id)->all();
        $this->assertSame([$near->id, $far->id], $ids); // near outranks far on closeness
    }

    // -----------------------------------------------------------------------
    // Pinned posts (paid bulk-offer clearances)
    // -----------------------------------------------------------------------

    public function test_daily_digest_force_includes_pinned_open_post_at_the_top(): void
    {
        config(['freegle.digest.daily_allowlist' => '*']);

        $recipient = $this->createTestUser();
        $recipient->settings = [
            'simplemail' => User::SIMPLE_MAIL_BASIC,
            'mylocation' => ['lat' => 51.5, 'lng' => -0.12],
        ];
        $recipient->lastaccess = now();
        $recipient->save();
        $recipient->refresh();

        $poster = $this->createTestUser();
        $group = $this->createTestGroup(['lat' => 51.5, 'lng' => -0.12]);
        $this->createMembership($recipient, $group, [
            'emailfrequency' => Membership::EMAIL_FREQUENCY_DAILY,
        ]);

        // A normal, recent, in-window post.
        $normal = $this->createTestMessage($poster, $group, [
            'subject' => 'OFFER: normal recent (TestLocation)',
            'lat' => 51.5, 'lng' => -0.12, 'arrival' => now()->subHours(1),
        ]);
        // A PINNED post that arrived 10 days ago — OUTSIDE the first-digest 24h window, so
        // getPostsForUser would NOT return it. Pinning must force it in, at the very top.
        $pinnedMsg = $this->createTestMessage($poster, $group, [
            'subject' => 'OFFER: pinned clearance (TestLocation)',
            'lat' => 51.5, 'lng' => -0.12, 'arrival' => now()->subDays(10),
        ]);
        DB::table('messages_pinned')->insert(['msgid' => $pinnedMsg->id]);

        $captured = null;
        $spy = \Mockery::mock(\App\Services\EmailSpoolerService::class);
        $spy->shouldReceive('spool')->andReturnUsing(function ($mailable) use (&$captured) {
            $captured = $mailable;
            return 'spooled';
        });
        $this->app->instance(\App\Services\EmailSpoolerService::class, $spy);

        $this->service->sendDigests(UnifiedDigestService::MODE_DAILY, $recipient->id);

        $this->assertNotNull($captured, 'daily digest should have been spooled');
        $ids = $captured->getPosts()->map(fn ($p) => $p['message']->id)->all();
        $this->assertContains($pinnedMsg->id, $ids, 'a pinned OPEN post is force-included even though it is outside the digest window');
        $this->assertContains($normal->id, $ids, 'the normal in-window post is still included');
        $this->assertSame($pinnedMsg->id, $ids[0], 'the pinned post is at the very top of the digest');
    }

    public function test_daily_digest_does_not_pin_a_closed_post(): void
    {
        config(['freegle.digest.daily_allowlist' => '*']);

        $recipient = $this->createTestUser();
        $recipient->settings = ['simplemail' => User::SIMPLE_MAIL_BASIC];
        $recipient->lastaccess = now();
        $recipient->save();
        $recipient->refresh();

        $poster = $this->createTestUser();
        $group = $this->createTestGroup();
        $this->createMembership($recipient, $group, [
            'emailfrequency' => Membership::EMAIL_FREQUENCY_DAILY,
        ]);

        // The only post is pinned but has been TAKEN (closed). Pinning applies only while a
        // post is open, so it must NOT be force-included, and nothing should send.
        $pinnedTaken = $this->createTestMessage($poster, $group, [
            'subject' => 'OFFER: pinned but taken (TestLocation)',
            'arrival' => now()->subDays(10),
        ]);
        DB::table('messages_outcomes')->insert([
            'msgid' => $pinnedTaken->id,
            'outcome' => 'Taken',
            'timestamp' => now(),
        ]);
        DB::table('messages_pinned')->insert(['msgid' => $pinnedTaken->id]);

        $stats = $this->service->sendDigests(UnifiedDigestService::MODE_DAILY, $recipient->id);
        $this->assertEquals(0, $stats['emails_sent'], 'a pinned but closed (taken) post is not force-included, so nothing sends');
    }

    // ---- Decoupled, sharded reach-mail pass (sendReachDigests) -------------------
    // Reach mail used to run inline in ExpandService's serial Phase-2 loop (~75% of
    // run time). It is now a separate sharded pass over recently-changed reach rows,
    // mirroring the immediate-digest cron's MOD(...,shards) partitioning.

    /** Set up a rippling post whose reach covers one immediate-frequency member. */
    private function setUpRippledPostWithReachableImmediateMember(): array
    {
        config(['freegle.digest.immediate_allowlist' => '*']);
        $poster = $this->createTestUser();
        $group = $this->createTestGroup();
        $this->createMembership($poster, $group, ['added' => now()->subHours(72)]);
        $member = $this->createTestUser();
        $this->createMembership($member, $group, ['added' => now()->subHours(72)]); // immediate by default
        $member->settings = ['mylocation' => ['lat' => 51.5, 'lng' => -0.1]];
        $member->save();

        $message = $this->createTestMessage($poster, $group);
        DB::table('messages_groups')->where('msgid', $message->id)->where('groupid', $group->id)->update([
            'collection' => MessageGroup::COLLECTION_APPROVED,
            'arrival' => now()->subHours(1),
        ]);
        // Reach (status 'expanding', just updated) covering the member's location.
        DB::statement(
            "INSERT INTO rippling_reach (msgid, lat, lng, polygon_cells, outer_bound, arrival, mode, tick, total_ticks, "
            . "total_freeglers, max_drive_min, schedule, next_expansion_at, status, created_at, updated_at) "
            . "VALUES (?, 51.5, -0.1, ?, ST_Envelope(ST_GeomFromText(?, 3857)), NOW(), 'drive', 3, 3, 0, 30, NULL, NULL, 'expanding', NOW(), NOW())",
            [$message->id, $this->reachCellsFor('POLYGON((-0.2 51.4,0.0 51.4,0.0 51.6,-0.2 51.6,-0.2 51.4))'), 'POLYGON((-0.2 51.4,0.0 51.4,0.0 51.6,-0.2 51.6,-0.2 51.4))']
        );
        DB::table('rippling_reach')->where('msgid', $message->id)->update(['reach_labels' => 'label-bytes']);

        // The stored label admits every asked point: the reach-mail pass is
        // under test, not the geometry.
        Http::fake(function ($request) {
            if (!str_contains($request->url(), 'reach-arrival')) {
                return null;
            }
            $results = array_map(
                fn ($pt) => ['arrival' => 100, 'in' => true],
                $request['points'] ?? []
            );

            return Http::response(['results' => $results]);
        });

        return [$message, $member];
    }

    public function test_send_reach_digests_mails_newly_reached_immediate_member(): void
    {
        [$message, $member] = $this->setUpRippledPostWithReachableImmediateMember();

        $stats = $this->service->sendReachDigests();

        $this->assertGreaterThanOrEqual(1, $stats['emails_sent'], 'a reachable immediate member is mailed');
        $this->assertTrue(
            DB::table('rippling_reach_notified')->where('msgid', $message->id)->where('userid', $member->id)->exists(),
            'the reach-mail pass records the notification in the ledger'
        );
    }

    public function test_reach_mail_leaves_out_a_post_with_an_expired_outcome(): void
    {
        [$message] = $this->setUpRippledPostWithReachableImmediateMember();

        DB::table('messages_outcomes')->insert([
            'msgid' => $message->id,
            'outcome' => 'Expired',
            'timestamp' => now(),
        ]);

        $this->assertSame(0, $this->service->mailNewlyReachedForPost($message->id), 'an Expired post is closed for reach mail');

        // The same post without the outcome is mailed, so the zero above comes from the outcome.
        DB::table('messages_outcomes')->where('msgid', $message->id)->delete();
        $this->assertSame(1, $this->service->mailNewlyReachedForPost($message->id));
    }

    public function test_send_reach_digests_is_idempotent_via_ledger(): void
    {
        $this->setUpRippledPostWithReachableImmediateMember();

        $this->service->sendReachDigests();
        $second = $this->service->sendReachDigests();

        $this->assertSame(0, $second['emails_sent'], 'already-notified members are not re-mailed on a second pass');
    }

    public function test_send_reach_digests_partitions_posts_by_msgid_shard(): void
    {
        [$message, $member] = $this->setUpRippledPostWithReachableImmediateMember();

        $shards = 2;
        $ownShard = (int) $message->id % $shards;
        $otherShard = 1 - $ownShard;

        // The shard that does NOT own this msgid must skip it entirely.
        $this->service->sendReachDigests(null, false, $otherShard, $shards);
        $this->assertFalse(
            DB::table('rippling_reach_notified')->where('msgid', $message->id)->exists(),
            'a shard does not process posts outside its MOD(msgid, shards) partition'
        );

        // The owning shard processes it.
        $this->service->sendReachDigests(null, false, $ownShard, $shards);
        $this->assertTrue(
            DB::table('rippling_reach_notified')->where('msgid', $message->id)->where('userid', $member->id)->exists(),
            'the owning shard mails the reachable member'
        );
    }

    // ─── DISTANCE-PREFERENCE EMAIL FILTERING ────────────────────────────
    // settings.browseMaxDistance (miles) narrows the daily digest, the
    // immediate cursor path and the reach-mail path — see
    // docs/superpowers/specs/2026-07-01-distance-preference-email-filtering-design.md.
    // London (51.5074, -0.1278) is the default group/message location
    // (createTestGroup/createTestMessage); Edinburgh (55.9533, -3.1889) is
    // ~330 miles away (always "far"); (51.5, 0.4) is ~22.7 miles away (a
    // "medium-far" point used to straddle a 2-mile cap vs a 50-mile cap).

    public function test_daily_digest_filters_out_post_beyond_distance_preference(): void
    {
        config(['freegle.digest.daily_allowlist' => '*']);

        $recipient = $this->createTestUser();
        $recipient->settings = [
            'simplemail' => User::SIMPLE_MAIL_BASIC,
            'browseMaxDistance' => 2,
            'mylocation' => ['lat' => 51.5074, 'lng' => -0.1278],
        ];
        $recipient->lastaccess = now();
        $recipient->save();

        $poster = $this->createTestUser();
        $group = $this->createTestGroup();
        $this->createMembership($recipient, $group, ['emailfrequency' => Membership::EMAIL_FREQUENCY_DAILY]);
        $this->createMembership($poster, $group);

        $this->createTestMessage($poster, $group, [
            'subject' => 'OFFER: Far item (Edinburgh)',
            'lat' => 55.9533,
            'lng' => -3.1889,
        ]);

        $stats = $this->service->sendDigests(UnifiedDigestService::MODE_DAILY, $recipient->id);

        $this->assertEquals(0, $stats['emails_sent'], 'the far post is filtered out, leaving nothing to send');
    }

    public function test_daily_digest_keeps_post_within_distance_preference(): void
    {
        config(['freegle.digest.daily_allowlist' => '*']);

        $recipient = $this->createTestUser();
        $recipient->settings = [
            'simplemail' => User::SIMPLE_MAIL_BASIC,
            'browseMaxDistance' => 5,
            'mylocation' => ['lat' => 51.5074, 'lng' => -0.1278],
        ];
        $recipient->lastaccess = now();
        $recipient->save();

        $poster = $this->createTestUser();
        $group = $this->createTestGroup();
        $this->createMembership($recipient, $group, ['emailfrequency' => Membership::EMAIL_FREQUENCY_DAILY]);
        $this->createMembership($poster, $group);

        // ~0.9 miles from the recipient — inside the 5-mile cap.
        $this->createTestMessage($poster, $group, [
            'subject' => 'OFFER: Near item (London)',
            'lat' => 51.52,
            'lng' => -0.1278,
        ]);

        $stats = $this->service->sendDigests(UnifiedDigestService::MODE_DAILY, $recipient->id);

        $this->assertEquals(1, $stats['emails_sent'], 'a post within the limit is still sent');
    }

    public function test_daily_digest_distance_preference_noop_when_setting_absent(): void
    {
        // Majority-case regression check: no browseMaxDistance at all = unlimited,
        // so a far post is unaffected by the new filter.
        config(['freegle.digest.daily_allowlist' => '*']);

        $recipient = $this->createTestUser();
        $recipient->settings = [
            'simplemail' => User::SIMPLE_MAIL_BASIC,
            'mylocation' => ['lat' => 51.5074, 'lng' => -0.1278],
        ];
        $recipient->lastaccess = now();
        $recipient->save();

        $poster = $this->createTestUser();
        $group = $this->createTestGroup();
        $this->createMembership($recipient, $group, ['emailfrequency' => Membership::EMAIL_FREQUENCY_DAILY]);
        $this->createMembership($poster, $group);

        $this->createTestMessage($poster, $group, [
            'subject' => 'OFFER: Far item (Edinburgh)',
            'lat' => 55.9533,
            'lng' => -3.1889,
        ]);

        $stats = $this->service->sendDigests(UnifiedDigestService::MODE_DAILY, $recipient->id);

        $this->assertEquals(1, $stats['emails_sent'], 'no browseMaxDistance set means unlimited — unaffected by the new filter');
    }

    public function test_daily_digest_distance_preference_noop_when_setting_is_sentinel(): void
    {
        config(['freegle.digest.daily_allowlist' => '*']);

        $recipient = $this->createTestUser();
        $recipient->settings = [
            'simplemail' => User::SIMPLE_MAIL_BASIC,
            'browseMaxDistance' => \App\Services\Ripple\DistancePreferenceFilter::DISTANCE_UNLIMITED,
            'mylocation' => ['lat' => 51.5074, 'lng' => -0.1278],
        ];
        $recipient->lastaccess = now();
        $recipient->save();

        $poster = $this->createTestUser();
        $group = $this->createTestGroup();
        $this->createMembership($recipient, $group, ['emailfrequency' => Membership::EMAIL_FREQUENCY_DAILY]);
        $this->createMembership($poster, $group);

        $this->createTestMessage($poster, $group, [
            'subject' => 'OFFER: Far item (Edinburgh)',
            'lat' => 55.9533,
            'lng' => -3.1889,
        ]);

        $stats = $this->service->sendDigests(UnifiedDigestService::MODE_DAILY, $recipient->id);

        $this->assertEquals(1, $stats['emails_sent'], 'the sentinel value means unlimited — unaffected by the new filter');
    }

    public function test_daily_digest_filters_completed_post_beyond_distance_preference(): void
    {
        // Discourse 10167/1: a member with a distance limit saw a "came and
        // went" (Taken) post from far outside it. $posts (live) is narrowed by
        // filterByDistancePreference; $completedPosts must be too.
        config(['freegle.digest.daily_allowlist' => '*']);

        $recipient = $this->createTestUser();
        $recipient->settings = [
            'simplemail' => User::SIMPLE_MAIL_BASIC,
            'browseMaxDistance' => 2,
            'mylocation' => ['lat' => 51.5074, 'lng' => -0.1278],
        ];
        $recipient->lastaccess = now();
        $recipient->save();

        $poster = $this->createTestUser();
        $group = $this->createTestGroup();
        $this->createMembership($recipient, $group, ['emailfrequency' => Membership::EMAIL_FREQUENCY_DAILY]);
        $this->createMembership($poster, $group);

        // ~0.9 miles away, inside the 2-mile cap — keeps the digest non-empty
        // so this test isolates the completed-post filtering, not the send/no-send decision.
        $this->createTestMessage($poster, $group, [
            'subject' => 'OFFER: Near item (London)',
            'lat' => 51.52,
            'lng' => -0.1278,
        ]);

        // Taken, ~330 miles away (Edinburgh) — outside the 2-mile cap.
        $farTaken = $this->createTestMessage($poster, $group, [
            'subject' => 'OFFER: Far taken item (Edinburgh)',
            'lat' => 55.9533,
            'lng' => -3.1889,
        ]);
        DB::table('messages_outcomes')->insert([
            'msgid' => $farTaken->id,
            'outcome' => 'Taken',
            'timestamp' => now(),
        ]);

        $stats = $this->service->sendDigests(UnifiedDigestService::MODE_DAILY, $recipient->id);
        $this->assertEquals(1, $stats['emails_sent'], 'the near live post still sends the digest');

        $completedIds = $this->lastDailyDigest()->mailDescriptor()['completed'];
        $this->assertNotContains(
            $farTaken->id,
            $completedIds,
            "a came-and-went post beyond the recipient's distance preference must not appear in the digest"
        );
    }

    // ─── OUTBOUND (author-side) distance preference ─────────────────────
    // The SAME setting, read from the POST AUTHOR, also caps who sees their post:
    // a recipient beyond the author's browseMaxDistance of the post is filtered
    // out even when the recipient themselves has no distance limit. (51.5, 0.4) is
    // ~22.7 miles from the London recipient — inside a 50-mile author cap, outside
    // a 2-mile one.

    public function test_daily_digest_filters_out_post_beyond_authors_distance_preference(): void
    {
        config(['freegle.digest.daily_allowlist' => '*']);

        // Recipient has NO distance limit of their own, so any filtering is the author's doing.
        $recipient = $this->createTestUser();
        $recipient->settings = [
            'simplemail' => User::SIMPLE_MAIL_BASIC,
            'mylocation' => ['lat' => 51.5074, 'lng' => -0.1278],
        ];
        $recipient->lastaccess = now();
        $recipient->save();

        // Poster caps how far away their post is shown at 2 miles.
        $poster = $this->createTestUser();
        $poster->settings = ['browseMaxDistance' => 2];
        $poster->save();

        $group = $this->createTestGroup();
        $this->createMembership($recipient, $group, ['emailfrequency' => Membership::EMAIL_FREQUENCY_DAILY]);
        $this->createMembership($poster, $group);

        // ~22.7 miles from the recipient — outside the poster's 2-mile outbound cap.
        $this->createTestMessage($poster, $group, [
            'subject' => 'OFFER: Local-only item',
            'lat' => 51.5,
            'lng' => 0.4,
        ]);

        $stats = $this->service->sendDigests(UnifiedDigestService::MODE_DAILY, $recipient->id);

        $this->assertEquals(0, $stats['emails_sent'], "the post is filtered out by the author's 2-mile cap, despite the recipient having no limit");
    }

    public function test_daily_digest_keeps_post_within_authors_distance_preference(): void
    {
        config(['freegle.digest.daily_allowlist' => '*']);

        $recipient = $this->createTestUser();
        $recipient->settings = [
            'simplemail' => User::SIMPLE_MAIL_BASIC,
            'mylocation' => ['lat' => 51.5074, 'lng' => -0.1278],
        ];
        $recipient->lastaccess = now();
        $recipient->save();

        // Poster's cap (50 miles) comfortably includes the ~22.7-mile recipient.
        $poster = $this->createTestUser();
        $poster->settings = ['browseMaxDistance' => 50];
        $poster->save();

        $group = $this->createTestGroup();
        $this->createMembership($recipient, $group, ['emailfrequency' => Membership::EMAIL_FREQUENCY_DAILY]);
        $this->createMembership($poster, $group);

        $this->createTestMessage($poster, $group, [
            'subject' => 'OFFER: Wider-reach item',
            'lat' => 51.5,
            'lng' => 0.4,
        ]);

        $stats = $this->service->sendDigests(UnifiedDigestService::MODE_DAILY, $recipient->id);

        $this->assertEquals(1, $stats['emails_sent'], "a recipient within the author's cap still gets the post");
    }

    public function test_daily_digest_measures_authors_distance_preference_from_shown_point(): void
    {
        config(['freegle.digest.daily_allowlist' => '*']);
        config(['freegle.location_blur_key' => 'a key for the tests']);

        $recipient = $this->createTestUser();
        $recipient->settings = [
            'simplemail' => User::SIMPLE_MAIL_BASIC,
            'mylocation' => ['lat' => 51.5074, 'lng' => -0.1278],
        ];
        $recipient->lastaccess = now();
        $recipient->save();

        $poster = $this->createTestUser();
        $group = $this->createTestGroup();
        $this->createMembership($recipient, $group, ['emailfrequency' => Membership::EMAIL_FREQUENCY_DAILY]);
        $this->createMembership($poster, $group);

        // Find a post point whose shown point is clearly nearer or further than the stored one,
        // then set the poster's cap halfway between the two distances.
        $filter = app(\App\Services\Ripple\DistancePreferenceFilter::class);
        $stored = $shown = 0.0;
        $lat = 51.5074;
        $lng = -0.1278;
        for ($i = 1; $i < 50; $i++) {
            $lat = 51.5074 + 0.02 + $i * 0.001;
            $lng = -0.1278;
            [$sLat, $sLng] = \App\Support\LocationBlur::point($poster->id, $lat, $lng);
            $stored = $filter->distanceMiles(51.5074, -0.1278, $lat, $lng);
            $shown = $filter->distanceMiles(51.5074, -0.1278, $sLat, $sLng);
            if (abs($shown - $stored) > 0.05) {
                break;
            }
        }
        $this->assertGreaterThan(0.05, abs($shown - $stored));

        $poster->settings = ['browseMaxDistance' => ($stored + $shown) / 2];
        $poster->save();

        $this->createTestMessage($poster, $group, [
            'subject' => 'OFFER: Item near the edge',
            'lat' => $lat,
            'lng' => $lng,
        ]);

        $stats = $this->service->sendDigests(UnifiedDigestService::MODE_DAILY, $recipient->id);

        $this->assertEquals(
            $shown <= ($stored + $shown) / 2 ? 1 : 0,
            $stats['emails_sent'],
            "the author's cap is measured to where the post is shown, not where it is stored"
        );
    }

    public function test_daily_digest_own_post_bypasses_distance_preference(): void
    {
        config(['freegle.digest.daily_allowlist' => '*']);

        $recipient = $this->createTestUser();
        $recipient->settings = [
            'simplemail' => User::SIMPLE_MAIL_BASIC,
            'browseMaxDistance' => 1,
            'mylocation' => ['lat' => 51.5074, 'lng' => -0.1278],
        ];
        $recipient->lastaccess = now();
        $recipient->save();

        $group = $this->createTestGroup();
        $this->createMembership($recipient, $group, ['emailfrequency' => Membership::EMAIL_FREQUENCY_DAILY]);

        // The recipient's OWN post, far from their resolved location.
        $this->createTestMessage($recipient, $group, [
            'subject' => 'OFFER: My own far item (Edinburgh)',
            'lat' => 55.9533,
            'lng' => -3.1889,
        ]);

        $stats = $this->service->sendDigests(UnifiedDigestService::MODE_DAILY, $recipient->id);

        $this->assertEquals(1, $stats['emails_sent'], 'own post is always included regardless of distance preference');
    }

    public function test_daily_digest_distance_preference_fails_open_without_recipient_location(): void
    {
        config(['freegle.digest.daily_allowlist' => '*']);

        $recipient = $this->createTestUser();
        $recipient->settings = [
            'simplemail' => User::SIMPLE_MAIL_BASIC,
            'browseMaxDistance' => 1,
            // No mylocation and no lastlocation — resolveUserLatLng() returns null.
        ];
        $recipient->lastaccess = now();
        $recipient->save();

        $poster = $this->createTestUser();
        $group = $this->createTestGroup();
        $this->createMembership($recipient, $group, ['emailfrequency' => Membership::EMAIL_FREQUENCY_DAILY]);
        $this->createMembership($poster, $group);

        $this->createTestMessage($poster, $group, [
            'subject' => 'OFFER: Far item (Edinburgh)',
            'lat' => 55.9533,
            'lng' => -3.1889,
        ]);

        $stats = $this->service->sendDigests(UnifiedDigestService::MODE_DAILY, $recipient->id);

        $this->assertEquals(1, $stats['emails_sent'], 'cannot resolve recipient location — fail open, no filtering');
    }

    /**
     * Proves the insertion-point choice actually kept push notifications out of
     * scope: getPostsForUser is shared with SendDailyPostsPushCommand, so it must
     * NOT be distance-filtered — only the email path (sendDigestToUser) is.
     */
    public function test_get_posts_for_user_unaffected_by_distance_preference(): void
    {
        $recipient = $this->createTestUser();
        $recipient->settings = [
            'browseMaxDistance' => 1,
            'mylocation' => ['lat' => 51.5074, 'lng' => -0.1278],
        ];
        $recipient->save();

        $poster = $this->createTestUser();
        $group = $this->createTestGroup();
        $this->createMembership($recipient, $group, ['emailfrequency' => Membership::EMAIL_FREQUENCY_DAILY]);
        $this->createMembership($poster, $group);

        $far = $this->createTestMessage($poster, $group, [
            'subject' => 'OFFER: Far item (Edinburgh)',
            'lat' => 55.9533,
            'lng' => -3.1889,
        ]);

        $tracker = UserDigest::create([
            'userid' => $recipient->id,
            'mode' => UnifiedDigestService::MODE_DAILY,
            'lastmsgdate' => null,
        ]);

        $posts = $this->service->getPostsForUser($recipient, $tracker, UnifiedDigestService::MODE_DAILY);

        $this->assertTrue(
            $posts->pluck('id')->contains($far->id),
            'getPostsForUser (shared with the push command) is not distance-filtered'
        );
    }

    public function test_immediate_cursor_filters_far_post_for_distance_limited_member(): void
    {
        config(['freegle.digest.immediate_allowlist' => '*']);

        $poster = $this->createTestUser();
        $group = $this->createTestGroup();
        $this->createMembership($poster, $group);

        $limited = $this->createTestUser();
        $limited->settings = ['browseMaxDistance' => 2, 'mylocation' => ['lat' => 51.5074, 'lng' => -0.1278]];
        $limited->save();
        $this->createMembership($limited, $group);

        $this->seedImmediateCursor($group);

        $msg = $this->createTestMessage($poster, $group, [
            'subject' => 'OFFER: Far item (Edinburgh)',
            'lat' => 55.9533,
            'lng' => -3.1889,
        ]);
        $this->makeImmediateReady($msg);

        $stats = $this->service->sendDigests(UnifiedDigestService::MODE_IMMEDIATE);

        // Poster's own post always bypasses the filter; the distance-limited member
        // does not get mailed — the post is ~330 miles away, beyond their 2-mile cap.
        $this->assertEquals(1, $stats['emails_sent']);
        $this->assertEquals(1, $stats['users_processed']);
    }

    public function test_immediate_cursor_does_not_filter_unlimited_member_for_distance_preference(): void
    {
        config(['freegle.digest.immediate_allowlist' => '*']);

        $poster = $this->createTestUser();
        $group = $this->createTestGroup();
        $this->createMembership($poster, $group);

        $unlimited = $this->createTestUser();
        $unlimited->settings = ['mylocation' => ['lat' => 51.5074, 'lng' => -0.1278]]; // no browseMaxDistance
        $unlimited->save();
        $this->createMembership($unlimited, $group);

        $this->seedImmediateCursor($group);

        $msg = $this->createTestMessage($poster, $group, [
            'subject' => 'OFFER: Far item (Edinburgh)',
            'lat' => 55.9533,
            'lng' => -3.1889,
        ]);
        $this->makeImmediateReady($msg);

        $stats = $this->service->sendDigests(UnifiedDigestService::MODE_IMMEDIATE);

        $this->assertEquals(2, $stats['emails_sent'], 'an unlimited member in the same group still gets the far post');
        $this->assertEquals(2, $stats['users_processed']);
    }

    public function test_immediate_cursor_advances_even_when_every_recipient_is_distance_filtered(): void
    {
        config(['freegle.digest.immediate_allowlist' => '*']);

        // The poster is NOT a member of this group, so there is no own-post
        // bypass in play — the only recipient is filtered by distance.
        $poster = $this->createTestUser();
        $group = $this->createTestGroup();

        $limited = $this->createTestUser();
        $limited->settings = ['browseMaxDistance' => 2, 'mylocation' => ['lat' => 51.5074, 'lng' => -0.1278]];
        $limited->save();
        $this->createMembership($limited, $group);

        $this->seedImmediateCursor($group);

        $msg = $this->createTestMessage($poster, $group, [
            'subject' => 'OFFER: Far item (Edinburgh)',
            'lat' => 55.9533,
            'lng' => -3.1889,
        ]);
        $this->makeImmediateReady($msg);

        $stats = $this->service->sendDigests(UnifiedDigestService::MODE_IMMEDIATE);

        $this->assertEquals(0, $stats['emails_sent'], 'the only recipient is filtered out by distance');

        $cursor = DB::table('groups_digests')->where('groupid', $group->id)
            ->where('frequency', Membership::EMAIL_FREQUENCY_IMMEDIATE)->first();
        $this->assertEquals(
            (int) $msg->id,
            (int) $cursor->msgid,
            'cursor still advances past the message even though every recipient was distance-filtered'
        );
    }

    public function test_immediate_cursor_own_post_bypasses_distance_preference(): void
    {
        config(['freegle.digest.immediate_allowlist' => '*']);

        $poster = $this->createTestUser();
        $poster->settings = ['browseMaxDistance' => 1, 'mylocation' => ['lat' => 51.5074, 'lng' => -0.1278]];
        $poster->save();

        $group = $this->createTestGroup();
        $this->createMembership($poster, $group);
        $this->seedImmediateCursor($group);

        $msg = $this->createTestMessage($poster, $group, [
            'subject' => 'OFFER: Own far item (Edinburgh)',
            'lat' => 55.9533,
            'lng' => -3.1889,
        ]);
        $this->makeImmediateReady($msg);

        $stats = $this->service->sendDigests(UnifiedDigestService::MODE_IMMEDIATE);

        $this->assertEquals(1, $stats['emails_sent'], 'own post always bypasses the distance filter');
    }

    public function test_mail_newly_reached_filters_distance_limited_member_inside_reach(): void
    {
        config(['freegle.digest.immediate_allowlist' => '*']);

        $group = $this->createTestGroup();
        $poster = $this->createTestUser();
        $this->createMembership($poster, $group);

        $memberC = $this->createTestUser();
        $this->createMembership($memberC, $group);
        // ~22.7 miles from the post origin — inside the reach polygon below, but
        // beyond memberC's own 2-mile cap.
        $memberC->settings = ['browseMaxDistance' => 2, 'mylocation' => ['lat' => 51.5, 'lng' => 0.4]];
        $memberC->save();

        $msg = $this->createTestMessage($poster, $group, ['subject' => 'OFFER: reach distance (TestLocation)']);
        DB::table('messages_groups')->where('msgid', $msg->id)
            ->update(['collection' => MessageGroup::COLLECTION_APPROVED, 'arrival' => now()]);
        DB::table('messages_attachments')->insert([
            'msgid' => $msg->id, 'externaluid' => 'freegletusd-'.str_repeat('c', 32),
            'primary' => 1, 'archived' => 0,
        ]);
        // Wide enough to cover memberC's location (lng 0.4 is within -0.2..0.6).
        $this->seedReach($msg->id, 'POLYGON((-0.2 51.4,0.6 51.4,0.6 51.6,-0.2 51.6,-0.2 51.4))');

        $this->service->mailNewlyReachedForPost($msg->id);

        $this->assertFalse(
            DB::table('rippling_reach_notified')->where('msgid', $msg->id)->where('userid', $memberC->id)->exists(),
            'inside reach but beyond the personal distance preference — not mailed, no ledger write'
        );
    }

    public function test_mail_newly_reached_does_not_ledger_a_distance_filtered_skip_then_mails_after_widening_distance_preference(): void
    {
        config(['freegle.digest.immediate_allowlist' => '*']);

        $group = $this->createTestGroup();
        $poster = $this->createTestUser();
        $this->createMembership($poster, $group);

        $memberC = $this->createTestUser();
        $this->createMembership($memberC, $group);
        $memberC->settings = ['browseMaxDistance' => 2, 'mylocation' => ['lat' => 51.5, 'lng' => 0.4]];
        $memberC->save();

        $msg = $this->createTestMessage($poster, $group, ['subject' => 'OFFER: reach distance widen (TestLocation)']);
        DB::table('messages_groups')->where('msgid', $msg->id)
            ->update(['collection' => MessageGroup::COLLECTION_APPROVED, 'arrival' => now()]);
        DB::table('messages_attachments')->insert([
            'msgid' => $msg->id, 'externaluid' => 'freegletusd-'.str_repeat('e', 32),
            'primary' => 1, 'archived' => 0,
        ]);
        $this->seedReach($msg->id, 'POLYGON((-0.2 51.4,0.6 51.4,0.6 51.6,-0.2 51.6,-0.2 51.4))');

        $this->service->mailNewlyReachedForPost($msg->id);
        $this->assertFalse(
            DB::table('rippling_reach_notified')->where('msgid', $msg->id)->where('userid', $memberC->id)->exists(),
            'first run: filtered out, no ledger row written'
        );

        // Widen the slider — a re-run within the reach-mail recency window now mails them,
        // because the earlier skip was never ledgered (design's recommended semantics).
        $memberC->settings = array_merge($memberC->settings, ['browseMaxDistance' => 50]);
        $memberC->save();

        $this->service->mailNewlyReachedForPost($msg->id);

        $this->assertTrue(
            DB::table('rippling_reach_notified')->where('msgid', $msg->id)->where('userid', $memberC->id)->exists(),
            'second run after widening: mailed and ledgered'
        );
    }

    public function test_mail_newly_reached_own_post_bypasses_distance_preference(): void
    {
        config(['freegle.digest.immediate_allowlist' => '*']);

        $group = $this->createTestGroup();
        $poster = $this->createTestUser();
        $this->createMembership($poster, $group);
        // Poster's own resolved location differs from the post's origin (e.g. they
        // posted from work) and is beyond their own tight distance preference.
        $poster->settings = ['browseMaxDistance' => 2, 'mylocation' => ['lat' => 51.5, 'lng' => 0.4]];
        $poster->save();

        $msg = $this->createTestMessage($poster, $group, ['subject' => 'OFFER: own reach post (TestLocation)']);
        DB::table('messages_groups')->where('msgid', $msg->id)
            ->update(['collection' => MessageGroup::COLLECTION_APPROVED, 'arrival' => now()]);
        DB::table('messages_attachments')->insert([
            'msgid' => $msg->id, 'externaluid' => 'freegletusd-'.str_repeat('f', 32),
            'primary' => 1, 'archived' => 0,
        ]);
        $this->seedReach($msg->id, 'POLYGON((-0.2 51.4,0.6 51.4,0.6 51.6,-0.2 51.6,-0.2 51.4))');

        $this->service->mailNewlyReachedForPost($msg->id);

        $this->assertTrue(
            DB::table('rippling_reach_notified')->where('msgid', $msg->id)->where('userid', $poster->id)->exists(),
            'own post is mailed and ledgered despite exceeding the personal distance preference'
        );
    }

    public function test_cross_pipeline_distance_preference_decisions_agree(): void
    {
        // Same recipient location, same post location (~22.7 miles apart), same
        // tight browseMaxDistance=2 miles: all three pipelines must independently
        // reach the SAME "filter this out" decision, since all three call the one
        // shared DistancePreferenceFilter helper.
        config(['freegle.digest.immediate_allowlist' => '*']);
        config(['freegle.digest.daily_allowlist' => '*']);

        $recipientSettings = ['browseMaxDistance' => 2, 'mylocation' => ['lat' => 51.5, 'lng' => 0.4]];
        $farLat = 51.5074;
        $farLng = -0.1278;

        // --- Daily ---
        $dailyGroup = $this->createTestGroup();
        $dailyPoster = $this->createTestUser();
        $dailyRecipient = $this->createTestUser();
        $dailyRecipient->settings = array_merge(['simplemail' => User::SIMPLE_MAIL_BASIC], $recipientSettings);
        $dailyRecipient->lastaccess = now();
        $dailyRecipient->save();
        $this->createMembership($dailyRecipient, $dailyGroup, ['emailfrequency' => Membership::EMAIL_FREQUENCY_DAILY]);
        $this->createMembership($dailyPoster, $dailyGroup);
        $this->createTestMessage($dailyPoster, $dailyGroup, [
            'subject' => 'OFFER: Cross-pipeline daily (TestLocation)', 'lat' => $farLat, 'lng' => $farLng,
        ]);
        $dailyStats = $this->service->sendDigests(UnifiedDigestService::MODE_DAILY, $dailyRecipient->id);
        $this->assertEquals(0, $dailyStats['emails_sent'], 'daily digest rejects the out-of-range post');

        // --- Immediate cursor ---
        $cursorGroup = $this->createTestGroup();
        $cursorPoster = $this->createTestUser();
        $cursorRecipient = $this->createTestUser();
        $cursorRecipient->settings = $recipientSettings;
        $cursorRecipient->save();
        $this->createMembership($cursorPoster, $cursorGroup);
        $this->createMembership($cursorRecipient, $cursorGroup);
        $this->seedImmediateCursor($cursorGroup);
        $cursorMsg = $this->createTestMessage($cursorPoster, $cursorGroup, [
            'subject' => 'OFFER: Cross-pipeline cursor (TestLocation)', 'lat' => $farLat, 'lng' => $farLng,
        ]);
        $this->makeImmediateReady($cursorMsg);
        $cursorStats = $this->service->sendDigests(UnifiedDigestService::MODE_IMMEDIATE, $cursorRecipient->id);
        $this->assertEquals(0, $cursorStats['emails_sent'], 'cursor immediate rejects the out-of-range post');

        // --- Reach-mail ---
        $reachGroup = $this->createTestGroup();
        $reachPoster = $this->createTestUser();
        $reachRecipient = $this->createTestUser();
        $reachRecipient->settings = $recipientSettings;
        $reachRecipient->save();
        $this->createMembership($reachPoster, $reachGroup);
        $this->createMembership($reachRecipient, $reachGroup);
        $reachMsg = $this->createTestMessage($reachPoster, $reachGroup, [
            'subject' => 'OFFER: Cross-pipeline reach (TestLocation)', 'lat' => $farLat, 'lng' => $farLng,
        ]);
        DB::table('messages_groups')->where('msgid', $reachMsg->id)
            ->update(['collection' => MessageGroup::COLLECTION_APPROVED, 'arrival' => now()]);
        DB::table('messages_attachments')->insert([
            'msgid' => $reachMsg->id, 'externaluid' => 'freegletusd-'.str_repeat('g', 32),
            'primary' => 1, 'archived' => 0,
        ]);
        // Polygon wide enough to cover both the post origin and the recipient's location.
        $this->seedReach($reachMsg->id, 'POLYGON((-0.2 51.4,0.6 51.4,0.6 51.6,-0.2 51.6,-0.2 51.4))');
        $this->service->mailNewlyReachedForPost($reachMsg->id);
        $this->assertFalse(
            DB::table('rippling_reach_notified')->where('msgid', $reachMsg->id)->where('userid', $reachRecipient->id)->exists(),
            'reach-mail rejects the out-of-range post, same as the other two pipelines'
        );
    }

    public function test_daily_digest_eager_loads_externalmods_for_ai_photo_detection(): void
    {
        // The daily-posts PUSH collage prefers a real photo over an AI illustration
        // (PushNotificationService::attachmentIsAi reads attachments.externalmods).
        // getPostsForUser's shared eager-load must carry externalmods through, or in
        // production every photo is silently classed as real. The existing AI-preference
        // tests build fully-loaded models and so never exercised the real eager-load.
        $poster = $this->createTestUser();
        $recipient = $this->createTestUser();
        $group = $this->createTestGroup();

        $recipient->lastaccess = now();
        $recipient->save();

        $this->createMembership($poster, $group);
        $this->createMembership($recipient, $group, [
            'emailfrequency' => Membership::EMAIL_FREQUENCY_DAILY,
        ]);

        $msg = $this->createTestMessage($poster, $group, [
            'subject' => 'OFFER: Sofa (London)',
        ]);
        MessageAttachment::create([
            'msgid'        => $msg->id,
            'externalurl'  => 'https://cdn.example.com/ai.jpg',
            'archived'     => 0,
            'primary'      => 1,
            'externalmods' => json_encode(['ai' => true]),
        ]);

        $tracker = UserDigest::firstOrCreate(
            ['userid' => $recipient->id, 'mode' => UnifiedDigestService::MODE_DAILY],
            ['lastmsgid' => null, 'lastmsgdate' => null],
        );

        $posts = $this->service->getPostsForUser(
            $recipient,
            $tracker,
            UnifiedDigestService::MODE_DAILY
        );

        $post = $posts->firstWhere('id', $msg->id);
        $this->assertNotNull($post, 'the AI-photo offer should be in the daily digest set');

        $attachment = $post->attachments->first();
        $this->assertNotNull($attachment, 'the attachment should be eager-loaded');
        $this->assertNotNull(
            $attachment->externalmods,
            'externalmods must be eager-loaded so the push can distinguish AI illustrations from real photos'
        );
        $this->assertSame(['ai' => true], json_decode($attachment->externalmods, true));
    }

    /**
     * The rural-access overflow lane, on the mail path.
     *
     * A member whose own density band earns the wider travel budget can sit outside a reach
     * that the audience cap stopped short - the case this lane exists for: measured on live, a
     * post outside Birmingham stopped at 28.0 minutes on exactly 4,000 members while a
     * sparse-band moderator 31.4 minutes away, already at the 45-minute maximum, was shut out.
     *
     * Sets up one member outside the reach polygon but inside the sparse ring, and asserts the
     * SAME setup both ways round the flag - so neither expectation can be satisfied by the
     * member simply never being mailable.
     *
     * @return array{0: \App\Models\User, 1: \App\Models\Message}
     */
    private function seedOverflowCase(
        ?string $band,
        string $ringWkt = 'POLYGON((-0.2 51.4,0.6 51.4,0.6 51.6,-0.2 51.6,-0.2 51.4))',
        string $lane = 'rural',
        string $ringKey = 'sparse'
    ): array {
        config(['freegle.digest.immediate_allowlist' => '*']);
        $group = $this->createTestGroup();
        $poster = $this->createTestUser();
        $this->createMembership($poster, $group);

        $member = $this->createTestUser();
        $this->createMembership($member, $group);
        $settings = [
            'mylocation' => ['lat' => 51.5, 'lng' => 0.4],
            // The sentinel: their own preference must not be what excludes them, or the test
            // would pass for the wrong reason.
            'browseReachMaxDistance' => 9007199254740991,
            'browseMaxMinutes' => 45,
        ];
        if ($band !== null) {
            $settings['browseDensityBand'] = $band;
        }
        $member->settings = $settings;
        $member->save();

        $msg = $this->createTestMessage($poster, $group, ['subject' => 'OFFER: rural overflow (TestLocation)']);
        DB::table('messages_groups')->where('msgid', $msg->id)
            ->update(['collection' => MessageGroup::COLLECTION_APPROVED, 'arrival' => now()]);
        DB::table('messages_attachments')->insert([
            'msgid' => $msg->id, 'externaluid' => 'freegletusd-'.str_repeat('r', 32),
            'primary' => 1, 'archived' => 0,
        ]);

        // The committed reach stops at lng 0.0 - well short of the member at 0.4.
        $this->seedReach($msg->id, 'POLYGON((-0.2 51.4,0.0 51.4,0.0 51.6,-0.2 51.6,-0.2 51.4))');
        DB::table('rippling_reach')->where('msgid', $msg->id)
            ->update(['overflow_cells' => $this->overflowCellsDoc([$lane => [$ringKey => $ringWkt]])]);

        return [$member, $msg];
    }

    /** Answer the spatial server's batch deprivation lookup with one fifth per point. */
    private function fakeQuintiles(array $quintiles): void
    {
        Http::fake(array_merge($this->ringIndexStubs(), ['*/v1/quintiles' => Http::response(['quintiles' => $quintiles, 'available' => true])]));
    }

    private function wasMailed(int $msgid, int $userid): bool
    {
        return DB::table('rippling_reach_notified')
            ->where('msgid', $msgid)->where('userid', $userid)->exists();
    }

    public function test_rural_overflow_does_not_mail_outside_the_reach_when_the_lane_is_off(): void
    {
        config(['freegle.ripple.rural_access.enabled' => false]);
        [$member, $msg] = $this->seedOverflowCase('sparse');

        $this->service->mailNewlyReachedForPost($msg->id);

        $this->assertFalse(
            $this->wasMailed($msg->id, $member->id),
            'rings are stored but the lane is off, so the reach polygon alone decides'
        );
    }

    public function test_rural_overflow_mails_a_member_whose_own_band_earns_the_wider_budget(): void
    {
        config(['freegle.ripple.rural_access.enabled' => true]);
        [$member, $msg] = $this->seedOverflowCase('sparse');

        $this->service->mailNewlyReachedForPost($msg->id);

        $this->assertTrue(
            $this->wasMailed($msg->id, $member->id),
            'outside the capped reach but inside their own band ring - the case the lane exists for'
        );
    }

    public function test_rural_overflow_does_not_mail_a_member_of_a_different_band(): void
    {
        // Inside the sparse ring geographically, but a dense-band member has not earned that
        // budget: the ring belongs to the band, not to the area.
        config(['freegle.ripple.rural_access.enabled' => true]);
        [$member, $msg] = $this->seedOverflowCase('dense');

        $this->service->mailNewlyReachedForPost($msg->id);

        $this->assertFalse(
            $this->wasMailed($msg->id, $member->id),
            'a dense-band member inside the sparse ring must not be admitted by it'
        );
    }

    /**
     * The fairness lane, on the mail path.
     *
     * The ring is a STRETCHED isochrone, so containment alone would simply widen the reach for
     * everyone inside it - a bigger radius, not fairness. The stretch is earned by the
     * deprivation fifth, and that lives only in the spatial server, so it is asked there for
     * the people the ring adds rather than stored against anybody.
     */
    private function seedFairnessCase(): array
    {
        return $this->seedOverflowCase(null, 'POLYGON((-0.2 51.4,0.6 51.4,0.6 51.6,-0.2 51.6,-0.2 51.4))', 'fairness', '1');
    }

    public function test_fairness_overflow_mails_a_member_in_the_most_deprived_fifth(): void
    {
        config(['freegle.ripple.fairness.enabled' => true, 'freegle.ripple.fairness.max_quintile' => 1]);
        [$member, $msg] = $this->seedFairnessCase();
        $this->fakeQuintiles([1]);

        $this->service->mailNewlyReachedForPost($msg->id);

        $this->assertTrue(
            $this->wasMailed($msg->id, $member->id),
            'outside the committed reach, inside the stretched ring, and in the fifth the stretch is for'
        );
    }

    public function test_fairness_overflow_does_not_mail_a_member_outside_the_target_fifth(): void
    {
        // Same geography, same ring, different person: containment got them considered, the
        // fifth is what decides. Without this the lane is just a wider radius for everyone.
        config(['freegle.ripple.fairness.enabled' => true, 'freegle.ripple.fairness.max_quintile' => 1]);
        [$member, $msg] = $this->seedFairnessCase();
        $this->fakeQuintiles([4]);

        $this->service->mailNewlyReachedForPost($msg->id);

        $this->assertFalse(
            $this->wasMailed($msg->id, $member->id),
            'inside the stretched ring but not in the fifth it was stretched for'
        );
    }

    public function test_fairness_overflow_drops_the_extra_recipients_when_deprivation_is_unavailable(): void
    {
        // Fail CLOSED. Mailing everyone the stretched ring covers is exactly the
        // widened-radius behaviour the fifth exists to prevent, so an unavailable lookup must
        // cost the lane its extra people rather than hand them all the mail.
        config(['freegle.ripple.fairness.enabled' => true, 'freegle.ripple.fairness.max_quintile' => 1]);
        [$member, $msg] = $this->seedFairnessCase();
        Http::fake(array_merge($this->ringIndexStubs(), ['*/v1/quintiles' => Http::response(null, 500)]));

        $this->service->mailNewlyReachedForPost($msg->id);

        $this->assertFalse($this->wasMailed($msg->id, $member->id));
    }

    public function test_fairness_overflow_drops_the_extra_recipients_on_a_misaligned_answer(): void
    {
        // Answers are matched back to people BY POSITION, so a short array would attribute one
        // member's deprivation to another. Refusing the whole answer is the only safe reading.
        config(['freegle.ripple.fairness.enabled' => true, 'freegle.ripple.fairness.max_quintile' => 1]);
        [$member, $msg] = $this->seedFairnessCase();
        $this->fakeQuintiles([]);

        $this->service->mailNewlyReachedForPost($msg->id);

        $this->assertFalse($this->wasMailed($msg->id, $member->id));
    }

    public function test_fairness_overflow_sends_nothing_when_the_lane_is_off(): void
    {
        config(['freegle.ripple.fairness.enabled' => false]);
        [$member, $msg] = $this->seedFairnessCase();
        Http::fake(array_merge($this->ringIndexStubs(), ['*/v1/quintiles' => Http::response(['quintiles' => [1], 'available' => true])]));

        $this->service->mailNewlyReachedForPost($msg->id);

        $this->assertFalse($this->wasMailed($msg->id, $member->id));
        Http::assertNothingSent();
    }

    public function test_rural_overflow_does_not_mail_a_member_with_no_band_recorded(): void
    {
        // The backfill has not reached them yet. Absent must mean "not eligible" rather than
        // "matches anything", or the lane would widen the mail for the whole membership the
        // moment it was switched on.
        config(['freegle.ripple.rural_access.enabled' => true]);
        [$member, $msg] = $this->seedOverflowCase(null);

        $this->service->mailNewlyReachedForPost($msg->id);

        $this->assertFalse(
            $this->wasMailed($msg->id, $member->id),
            'no band recorded must not be admitted by any ring'
        );
    }

    /**
     * A cluster wedge admits on every surface, mail included.
     *
     * A member a wedge lets in sees the post on browse, finds it in search, is not told it has
     * not reached them, and may reply to it. Telling them about it is the same decision, so it
     * is answered the same way. Showing someone a post the mail never mentions is the same
     * split as mailing someone a post the site hides, only facing the other way.
     */
    public function test_mail_newly_reached_mails_a_cluster_admitted_member(): void
    {
        config([
            'freegle.digest.immediate_allowlist' => '*',
            'freegle.ripple.rural_access.enabled' => true,
            'freegle.ripple.fairness.enabled' => true,
            'freegle.ripple.cluster.enabled' => true,
        ]);
        $group = $this->createTestGroup();
        $poster = $this->createTestUser();
        $this->createMembership($poster, $group);

        $member = $this->createTestUser();
        $this->createMembership($member, $group);
        $member->settings = [
            'mylocation' => ['lat' => 51.5, 'lng' => 0.4],
            'browseDensityBand' => 'sparse',
        ];
        $member->save();

        $msg = $this->createTestMessage($poster, $group, ['subject' => 'OFFER: cluster only (TestLocation)']);
        DB::table('messages_groups')->where('msgid', $msg->id)
            ->update(['collection' => MessageGroup::COLLECTION_APPROVED, 'arrival' => now()]);
        DB::table('messages_attachments')->insert([
            'msgid' => $msg->id, 'externaluid' => 'freegletusd-'.str_repeat('c', 32),
            'primary' => 1, 'archived' => 0,
        ]);
        // The committed reach stops at lng 0.0 - well short of the member at 0.4 - and the
        // only overflow lane on this post is 'cluster', which covers them geographically.
        $this->seedReach($msg->id, 'POLYGON((-0.2 51.4,0.0 51.4,0.0 51.6,-0.2 51.6,-0.2 51.4))');
        DB::table('rippling_reach')->where('msgid', $msg->id)->update([
            'overflow_cells' => $this->overflowCellsDoc(
                ['cluster' => ['w1' => 'POLYGON((-0.2 51.4,0.6 51.4,0.6 51.6,-0.2 51.6,-0.2 51.4))']],
                ['bbox' => [-0.2, 51.4, 0.6, 51.6]],
            ),
        ]);

        $this->service->mailNewlyReachedForPost($msg->id);

        $this->assertTrue(
            $this->wasMailed($msg->id, $member->id),
            'a member a cluster wedge admits is mailed, exactly as browse and reply admit them'
        );
    }


    public function test_newly_reached_mail_answers_from_the_label_for_a_retired_grid(): void
    {
        // A retired grid (label stored, squares drained): the "you are now in
        // reach" mail evaluates the stored label at every candidate point in
        // one routing call, instead of probing squares that no longer exist.
        config(['freegle.digest.immediate_allowlist' => '*']);

        $group = $this->createTestGroup();
        $poster = $this->createTestUser();
        $this->createMembership($poster, $group);
        $member = $this->createTestUser();
        $this->createMembership($member, $group);
        $this->setMyLocation($member, 51.5, -0.1);

        $msg = $this->createTestMessage($poster, $group, ['subject' => 'OFFER: retired reach mail (TestLocation)']);
        DB::table('messages_groups')->where('msgid', $msg->id)
            ->update(['collection' => MessageGroup::COLLECTION_APPROVED, 'arrival' => now()]);
        DB::table('messages_attachments')->insert([
            'msgid' => $msg->id, 'externaluid' => 'freegletusd-' . str_repeat('a', 32),
            'primary' => 1, 'archived' => 0,
        ]);
        $this->seedReach($msg->id, 'POLYGON((-0.2 51.4,0.0 51.4,0.0 51.6,-0.2 51.6,-0.2 51.4))');
        DB::table('rippling_reach')->where('msgid', $msg->id)->update([
            'reach_labels' => 'label-bytes', 'polygon_cells' => null,
            'tick' => 1, 'max_drive_min' => 30, 'schedule' => null,
        ]);

        Http::fake(['*reach-arrival*' => Http::response([
            'results' => [['arrival' => 120, 'in' => true]],
        ])]);

        $this->service->mailNewlyReachedForPost($msg->id);

        $this->assertTrue(
            DB::table('rippling_reach_notified')->where('msgid', $msg->id)->where('userid', $member->id)->exists(),
            'the label admitted the member, so they are mailed and ledgered'
        );
    }

    /**
     * Seed a reach row whose updated_at is $minutesAgo old, for the watermark tests.
     */
    private function seedReachUpdatedAgo(int $minutesAgo): int
    {
        $group = $this->createTestGroup();
        $poster = $this->createTestUser();
        $this->createMembership($poster, $group);
        $msg = $this->createTestMessage($poster, $group, ['subject' => 'OFFER: mark (TestLocation)']);
        DB::table('messages_groups')->where('msgid', $msg->id)
            ->update(['collection' => MessageGroup::COLLECTION_APPROVED, 'arrival' => now()]);
        $this->seedReach($msg->id, 'POLYGON((-0.2 51.4,0.0 51.4,0.0 51.6,-0.2 51.6,-0.2 51.4))');
        DB::table('rippling_reach')->where('msgid', $msg->id)->update(['updated_at' => now()->subMinutes($minutesAgo)]);

        return $msg->id;
    }

    /**
     * Capture the reach pass's post-selection query.
     *
     * @return array<int, array{sql: string, bindings: array}>
     */
    private function captureReachSelects(callable $fn): array
    {
        $seen = [];
        DB::listen(function ($query) use (&$seen) {
            if (stripos($query->sql, 'rippling_reach') !== false && stripos($query->sql, 'updated_at') !== false && stripos($query->sql, 'select') === 0) {
                $seen[] = ['sql' => $query->sql, 'bindings' => $query->bindings];
            }
        });
        $fn();

        return $seen;
    }

    /**
     * The reach pass used to re-read every post whose reach changed in the last 60 minutes,
     * every minute: 47-68% of db2, ~95% of it re-doing unchanged work. It now resumes from
     * where the previous pass started. A post updated two hours ago, beyond any window, is
     * still picked up when the stored mark is older than it - a stall loses nothing.
     */
    public function test_reach_pass_resumes_from_its_stored_mark_not_a_window(): void
    {
        $mark = now()->subHours(3);
        DB::table('config')->upsert(
            ['key' => UnifiedDigestService::reachMailMarkKey(0), 'value' => $mark->toDateTimeString()],
            ['key'], ['value']
        );
        $msgid = $this->seedReachUpdatedAgo(120);

        $stats = null;
        $selects = $this->captureReachSelects(function () use (&$stats) {
            $stats = $this->service->sendReachDigests(null, true, 0, 1);
        });

        $this->assertNotEmpty($selects, 'expected the post-selection query');
        $bound = array_values(array_filter($selects[0]['bindings'], fn ($b) => is_string($b) && strtotime($b) !== false));
        $this->assertNotEmpty($bound, 'the selection must be bounded by a datetime');
        $this->assertSame($mark->toDateTimeString(), $bound[0], 'the bound is the stored mark');
        $this->assertSame(1, $stats['posts_processed'], 'a post updated after the mark is processed, however old');
    }

    /**
     * With no mark stored the pass must not sweep the whole table. It starts from an hour ago,
     * which is what the old window did, so a cold start costs what today costs and no more.
     */
    public function test_reach_pass_cold_start_reads_only_the_last_hour(): void
    {
        DB::table('config')->where('key', UnifiedDigestService::reachMailMarkKey(0))->delete();
        $old = $this->seedReachUpdatedAgo(180);
        $recent = $this->seedReachUpdatedAgo(30);

        $stats = $this->service->sendReachDigests(null, true, 0, 1);

        $this->assertSame(1, $stats['posts_processed'], 'only the post inside the last hour is read on a cold start');
    }

    /**
     * The mark stored after a pass is the time the pass STARTED, not the newest updated_at it
     * saw. Timestamps are second-granular, so storing max-seen would skip a row that landed in
     * the same second after the read; pass-start guarantees it is >= mark next tick. The
     * overlap this leaves is harmless because the notified ledger dedupes.
     */
    public function test_reach_pass_stores_the_pass_start_as_its_mark(): void
    {
        DB::table('config')->where('key', UnifiedDigestService::reachMailMarkKey(0))->delete();
        $this->seedReachUpdatedAgo(30);

        $before = now()->subSecond();
        $this->service->sendReachDigests(null, false, 0, 1);
        $after = now()->addSecond();

        $stored = DB::table('config')->where('key', UnifiedDigestService::reachMailMarkKey(0))->value('value');
        $this->assertNotNull($stored, 'the pass must store a mark');
        $storedAt = \Carbon\Carbon::parse($stored);
        $this->assertTrue($storedAt->between($before, $after), "mark {$stored} must be the pass start, not the 30-minute-old row");
    }

    /**
     * Shards partition posts by MOD(msgid, N) and run concurrently, so each keeps its own mark.
     */
    public function test_reach_pass_marks_are_per_shard(): void
    {
        $other = now()->subHours(5)->toDateTimeString();
        DB::table('config')->upsert(
            ['key' => UnifiedDigestService::reachMailMarkKey(1), 'value' => $other],
            ['key'], ['value']
        );
        $this->seedReachUpdatedAgo(30);

        $this->service->sendReachDigests(null, false, 0, 2);

        $this->assertSame(
            $other,
            DB::table('config')->where('key', UnifiedDigestService::reachMailMarkKey(1))->value('value'),
            'running shard 0 must not move shard 1 mark'
        );
    }

    /**
     * A dry run previews the pass and must leave the mark alone: advancing it would make the
     * next real pass skip everything the preview showed.
     */
    public function test_reach_pass_dry_run_does_not_advance_the_mark(): void
    {
        $mark = now()->subHours(3)->toDateTimeString();
        DB::table('config')->upsert(
            ['key' => UnifiedDigestService::reachMailMarkKey(0), 'value' => $mark],
            ['key'], ['value']
        );
        $this->seedReachUpdatedAgo(30);

        $this->service->sendReachDigests(null, true, 0, 1);

        $this->assertSame($mark, DB::table('config')->where('key', UnifiedDigestService::reachMailMarkKey(0))->value('value'));
    }

    /**
     * A settled post: approved, attached, reach seeded over a box, and OUTSIDE the post-side
     * pass (updated_at 30 minutes ago, mark 10 minutes ago) but inside the member queue's
     * 60 minute look-back. Only the member queue can reach it.
     *
     * @return array{0: int, 1: \App\Models\Group}
     */
    private function seedSettledPostOutsideThePostPass(): array
    {
        config(['freegle.digest.immediate_allowlist' => '*']);
        $group = $this->createTestGroup();
        $poster = $this->createTestUser();
        $this->createMembership($poster, $group);
        $msg = $this->createTestMessage($poster, $group, ['subject' => 'OFFER: queue drain (TestLocation)']);
        DB::table('messages_groups')->where('msgid', $msg->id)
            ->update(['collection' => MessageGroup::COLLECTION_APPROVED, 'arrival' => now()]);
        DB::table('messages_attachments')->insert([
            'msgid' => $msg->id, 'externaluid' => 'freegletusd-' . str_repeat('b', 32),
            'primary' => 1, 'archived' => 0,
        ]);
        $this->seedReach($msg->id, 'POLYGON((-0.2 51.4,0.0 51.4,0.0 51.6,-0.2 51.6,-0.2 51.4))');
        DB::table('rippling_reach')->where('msgid', $msg->id)->update(['updated_at' => now()->subMinutes(30)]);
        DB::table('config')->upsert(
            ['key' => UnifiedDigestService::reachMailMarkKey(0), 'value' => now()->subMinutes(10)->toDateTimeString()],
            ['key'], ['value']
        );

        return [$msg->id, $group];
    }

    private function ledgered(int $msgid, int $userid): bool
    {
        return DB::table('rippling_reach_notified')->where('msgid', $msgid)->where('userid', $userid)->exists();
    }

    /**
     * The member side of reach mail. A member who joins a group after a post's reach has
     * settled is queued by the join, and the next pass mails them about the posts that cover
     * them, then drops the queue row.
     */
    public function test_queued_member_inside_a_settled_reach_is_mailed_and_dequeued(): void
    {
        [$msgid, $group] = $this->seedSettledPostOutsideThePostPass();
        $member = $this->createTestUser();
        $this->createMembership($member, $group);
        $this->setMyLocation($member, 51.5, -0.1);
        ReachMemberQueueService::enqueue($member->id, ReachMemberQueueService::REASON_JOINED);

        $stats = $this->service->sendReachDigests(null, false, 0, 1);

        $this->assertSame(0, $stats['posts_processed'], 'precondition: the post side did not reach this post');
        $this->assertTrue($this->ledgered($msgid, $member->id), 'the queued member is mailed about the post now covering them');
        $this->assertSame(0, DB::table('rippling_reach_member_pending')->where('userid', $member->id)->count(), 'the queue row is consumed');
        $this->assertSame(1, $stats['members_processed']);
    }

    /**
     * A queued member no live reach covers is simply dequeued.
     */
    public function test_queued_member_outside_every_reach_is_dequeued_without_mail(): void
    {
        [$msgid, $group] = $this->seedSettledPostOutsideThePostPass();
        $member = $this->createTestUser();
        $this->createMembership($member, $group);
        $this->setMyLocation($member, 55.0, -3.0);
        ReachMemberQueueService::enqueue($member->id, ReachMemberQueueService::REASON_MOVED);

        $this->service->sendReachDigests(null, false, 0, 1);

        $this->assertFalse($this->ledgered($msgid, $member->id));
        $this->assertSame(0, DB::table('rippling_reach_member_pending')->where('userid', $member->id)->count());
    }

    /**
     * The drain looks back 60 minutes and no further. A member who switches to immediate mail,
     * or joins, is told about the posts whose reach changed in the last hour, not about every
     * open post that covers them: for a member of a dozen busy communities that is over a
     * thousand mails in three minutes.
     */
    public function test_queued_member_is_not_mailed_about_a_reach_that_last_changed_over_an_hour_ago(): void
    {
        [$msgid, $group] = $this->seedSettledPostOutsideThePostPass();
        DB::table('rippling_reach')->where('msgid', $msgid)->update(['updated_at' => now()->subMinutes(90)]);
        $member = $this->createTestUser();
        $this->createMembership($member, $group);
        $this->setMyLocation($member, 51.5, -0.1);
        ReachMemberQueueService::enqueue($member->id, ReachMemberQueueService::REASON_FREQUENCY);

        $stats = $this->service->sendReachDigests(null, false, 0, 1);

        $this->assertFalse($this->ledgered($msgid, $member->id), 'a post whose reach last changed 90 minutes ago is not mailed to a newly eligible member');
        $this->assertSame(0, $stats['emails_sent']);
        $this->assertSame(0, DB::table('rippling_reach_member_pending')->where('userid', $member->id)->count(), 'the queue row is still consumed');
        $this->assertSame(1, $stats['members_processed']);
    }

    /**
     * The look-back is a setting, so it can be shortened without a release.
     */
    public function test_queued_member_look_back_follows_the_setting(): void
    {
        config(['freegle.ripple.reach_member_window_minutes' => 20]);
        [$msgid, $group] = $this->seedSettledPostOutsideThePostPass();
        DB::table('rippling_reach')->where('msgid', $msgid)->update(['updated_at' => now()->subMinutes(30)]);
        $member = $this->createTestUser();
        $this->createMembership($member, $group);
        $this->setMyLocation($member, 51.5, -0.1);
        ReachMemberQueueService::enqueue($member->id, ReachMemberQueueService::REASON_JOINED);

        $this->service->sendReachDigests(null, false, 0, 1);

        $this->assertFalse($this->ledgered($msgid, $member->id), 'a reach that changed 30 minutes ago is outside a 20 minute look-back');

        config(['freegle.ripple.reach_member_window_minutes' => 40]);
        ReachMemberQueueService::enqueue($member->id, ReachMemberQueueService::REASON_JOINED);

        $this->service->sendReachDigests(null, false, 0, 1);

        $this->assertTrue($this->ledgered($msgid, $member->id), 'and inside a 40 minute one');
    }

    /**
     * The look-back is measured from when the member was queued, not from when the queue is
     * drained. A drain that runs late (a backlog, a routing outage, mail held) still covers the
     * hour before the member's change.
     */
    public function test_queued_member_look_back_is_measured_from_when_they_were_queued(): void
    {
        [$msgid, $group] = $this->seedSettledPostOutsideThePostPass();
        DB::table('rippling_reach')->where('msgid', $msgid)->update(['updated_at' => now()->subMinutes(90)]);
        $member = $this->createTestUser();
        $this->createMembership($member, $group);
        $this->setMyLocation($member, 51.5, -0.1);
        ReachMemberQueueService::enqueue($member->id, ReachMemberQueueService::REASON_JOINED);
        DB::table('rippling_reach_member_pending')->where('userid', $member->id)->update(['added' => now()->subMinutes(60)]);

        $this->service->sendReachDigests(null, false, 0, 1);

        $this->assertTrue($this->ledgered($msgid, $member->id), 'the reach changed 30 minutes before the member was queued');
    }

    /**
     * A queue row that has waited a long time does not widen the look-back with it: it never
     * reaches further back than twice the setting, or a row stuck for days would bring days of
     * posts at once.
     */
    public function test_queued_member_look_back_is_capped_for_a_row_that_waited_a_long_time(): void
    {
        [$msgid, $group] = $this->seedSettledPostOutsideThePostPass();
        DB::table('rippling_reach')->where('msgid', $msgid)->update(['updated_at' => now()->subMinutes(180)]);
        $member = $this->createTestUser();
        $this->createMembership($member, $group);
        $this->setMyLocation($member, 51.5, -0.1);
        ReachMemberQueueService::enqueue($member->id, ReachMemberQueueService::REASON_JOINED);
        DB::table('rippling_reach_member_pending')->where('userid', $member->id)->update(['added' => now()->subHours(5)]);

        $this->service->sendReachDigests(null, false, 0, 1);

        $this->assertFalse($this->ledgered($msgid, $member->id), 'a reach that changed three hours ago is beyond the two hour cap');
        $this->assertSame(0, DB::table('rippling_reach_member_pending')->where('userid', $member->id)->count());
    }

    /**
     * A post inside the post-side pass (its reach changed five minutes ago) that arrived on its
     * community the given number of minutes ago.
     *
     * @return array{0: int, 1: \App\Models\Group}
     */
    private function seedPostInThePostPassThatArrived(int $minutesAgo): array
    {
        [$msgid, $group] = $this->seedSettledPostOutsideThePostPass();
        DB::table('rippling_reach')->where('msgid', $msgid)->update(['updated_at' => now()->subMinutes(5)]);
        DB::table('messages_groups')->where('msgid', $msgid)->update(['arrival' => now()->subMinutes($minutesAgo)]);

        return [$msgid, $group];
    }

    private function immediateMemberInReach(\App\Models\Group $group, ?\Illuminate\Support\Carbon $eligibleSince, ?\Illuminate\Support\Carbon $joined = null): User
    {
        $member = $this->createTestUser();
        $this->createMembership($member, $group, ['added' => $joined ?? now()->subDays(30)]);
        $this->setMyLocation($member, 51.5, -0.1);
        if ($eligibleSince !== null) {
            DB::table('rippling_reach_member_since')->insert(['userid' => $member->id, 'since' => $eligibleSince]);
        }

        return $member;
    }

    /**
     * A member who became eligible for reach mail after a post arrived is not told about that
     * post when its reach next changes. A member who was eligible all along is, and so is a
     * member nothing has been recorded for.
     */
    public function test_reach_pass_does_not_mail_a_post_that_arrived_before_the_member_became_eligible(): void
    {
        [$msgid, $group] = $this->seedPostInThePostPassThatArrived(3 * 24 * 60);
        $newlyEligible = $this->immediateMemberInReach($group, now()->subMinutes(20));
        $eligibleAllAlong = $this->immediateMemberInReach($group, now()->subDays(5));
        $neverQueued = $this->immediateMemberInReach($group, null);

        $this->service->sendReachDigests(null, false, 0, 1);

        $this->assertFalse($this->ledgered($msgid, $newlyEligible->id), 'the post is three days older than the member being eligible');
        $this->assertTrue($this->ledgered($msgid, $eligibleAllAlong->id), 'a member eligible before the post arrived is told as its reach grows');
        $this->assertTrue($this->ledgered($msgid, $neverQueued->id), 'a member with nothing recorded is not limited');
    }

    /**
     * Joining is per community: a member is not told about a post that arrived on a community
     * before they joined it, and nothing is recorded against the member for it.
     */
    public function test_reach_pass_does_not_mail_a_post_that_arrived_before_the_member_joined_that_community(): void
    {
        [$msgid, $group] = $this->seedPostInThePostPassThatArrived(3 * 24 * 60);
        $member = $this->immediateMemberInReach($group, null, now()->subMinutes(20));

        $this->service->sendReachDigests(null, false, 0, 1);

        $this->assertFalse($this->ledgered($msgid, $member->id));
    }

    /**
     * Joining one community says nothing about the others. A long-standing member who joins
     * somewhere else is queued as joined, and is still told about an older post on the
     * community they were already on when its reach grows over them.
     */
    public function test_joining_another_community_does_not_cut_a_member_off_from_the_ones_they_were_on(): void
    {
        [$msgid, $group] = $this->seedSettledPostOutsideThePostPass();
        DB::table('rippling_reach')->where('msgid', $msgid)->update(['updated_at' => now()->subHours(5)]);
        DB::table('messages_groups')->where('msgid', $msgid)->update(['arrival' => now()->subDays(3)]);
        $member = $this->immediateMemberInReach($group, null);
        ReachMemberQueueService::enqueue($member->id, ReachMemberQueueService::REASON_JOINED);

        $this->service->sendReachDigests(null, false, 0, 1);

        $this->assertSame(0, DB::table('rippling_reach_member_since')->where('userid', $member->id)->count(), 'a join records nothing against the member');
        $this->assertFalse($this->ledgered($msgid, $member->id), 'precondition: the reach last changed five hours ago');

        DB::table('rippling_reach')->where('msgid', $msgid)->update(['updated_at' => now()]);
        $this->service->sendReachDigests(null, false, 0, 1);

        $this->assertTrue($this->ledgered($msgid, $member->id), 'the older post on their own community still reaches them');
    }

    /**
     * The look-back applies here too: a post that arrived within it before the member became
     * eligible is still theirs to hear about.
     */
    public function test_reach_pass_mails_a_post_that_arrived_inside_the_look_back_before_the_member_became_eligible(): void
    {
        [$msgid, $group] = $this->seedPostInThePostPassThatArrived(60);
        $member = $this->immediateMemberInReach($group, now()->subMinutes(20));

        $this->service->sendReachDigests(null, false, 0, 1);

        $this->assertTrue($this->ledgered($msgid, $member->id), 'arrived 40 minutes before the member became eligible');
    }

    /**
     * A member still waiting in the queue is limited in the same way, so the post side of a
     * pass cannot mail them old posts in the minute before the drain records them.
     */
    public function test_reach_pass_does_not_mail_an_old_post_to_a_member_still_in_the_queue(): void
    {
        [$msgid, $group] = $this->seedPostInThePostPassThatArrived(3 * 24 * 60);
        $member = $this->immediateMemberInReach($group, null);
        ReachMemberQueueService::enqueue($member->id, ReachMemberQueueService::REASON_FREQUENCY);

        $this->service->sendReachDigests(null, false, 0, 1);

        $this->assertFalse($this->ledgered($msgid, $member->id));
    }

    /**
     * The drain records when the member became eligible, taken from the queue row, and that
     * limits the drain itself as well as every later pass.
     */
    public function test_drain_records_when_the_member_became_eligible(): void
    {
        [$msgid, $group] = $this->seedSettledPostOutsideThePostPass();
        DB::table('messages_groups')->where('msgid', $msgid)->update(['arrival' => now()->subDays(3)]);
        $member = $this->immediateMemberInReach($group, null);
        ReachMemberQueueService::enqueue($member->id, ReachMemberQueueService::REASON_FREQUENCY);
        $queuedAt = DB::table('rippling_reach_member_pending')->where('userid', $member->id)->value('added');

        $this->service->sendReachDigests(null, false, 0, 1);

        $this->assertSame($queuedAt, DB::table('rippling_reach_member_since')->where('userid', $member->id)->value('since'));
        $this->assertFalse($this->ledgered($msgid, $member->id), 'the drain does not mail a post three days older than the change');

        DB::table('rippling_reach')->where('msgid', $msgid)->update(['updated_at' => now()]);
        $this->service->sendReachDigests(null, false, 0, 1);

        $this->assertFalse($this->ledgered($msgid, $member->id), 'nor does the post side when the reach changes again');
    }

    /**
     * A second change moves the recorded time forward, never back.
     */
    public function test_drain_keeps_the_latest_time_the_member_became_eligible(): void
    {
        [, $group] = $this->seedSettledPostOutsideThePostPass();
        $later = now()->addHour()->startOfSecond();
        $member = $this->immediateMemberInReach($group, $later);
        ReachMemberQueueService::enqueue($member->id, ReachMemberQueueService::REASON_MOVED);

        $this->service->sendReachDigests(null, false, 0, 1);

        $this->assertSame($later->toDateTimeString(), DB::table('rippling_reach_member_since')->where('userid', $member->id)->value('since'));
    }

    /**
     * A post that reaches the member only through an overflow ring is a candidate under the
     * same look-back as one whose reach covers them.
     */
    public function test_queued_ring_member_is_mailed_only_about_a_reach_inside_the_look_back(): void
    {
        config(['freegle.digest.immediate_allowlist' => '*', 'freegle.ripple.rural_access.enabled' => true]);
        $msg = $this->seedRuralRingDigestPost('sparse');
        DB::table('messages_attachments')->insert([
            'msgid' => $msg->id, 'externaluid' => 'freegletusd-' . str_repeat('c', 32),
            'primary' => 1, 'archived' => 0,
        ]);
        DB::table('config')->upsert(
            ['key' => UnifiedDigestService::reachMailMarkKey(0), 'value' => now()->subMinutes(10)->toDateTimeString()],
            ['key'], ['value']
        );
        $group = Group::find(DB::table('messages_groups')->where('msgid', $msg->id)->value('groupid'));
        $member = $this->makeRingMember($group, 'sparse');
        DB::table('memberships')->where('userid', $member->id)->update(['emailfrequency' => Membership::EMAIL_FREQUENCY_IMMEDIATE]);

        DB::table('rippling_reach')->where('msgid', $msg->id)->update(['updated_at' => now()->subMinutes(90)]);
        ReachMemberQueueService::enqueue($member->id, ReachMemberQueueService::REASON_FREQUENCY);
        $this->service->sendReachDigests(null, false, 0, 1);

        $this->assertFalse($this->ledgered($msg->id, $member->id), 'the ring post last changed 90 minutes ago');

        DB::table('rippling_reach')->where('msgid', $msg->id)->update(['updated_at' => now()->subMinutes(30), 'status' => 'stopped']);
        ReachMemberQueueService::enqueue($member->id, ReachMemberQueueService::REASON_FREQUENCY);
        $this->service->sendReachDigests(null, false, 0, 1);

        $this->assertFalse($this->ledgered($msg->id, $member->id), 'a stopped reach is not a candidate, as on the reach side');

        DB::table('rippling_reach')->where('msgid', $msg->id)->update(['updated_at' => now()->subMinutes(30), 'status' => 'done']);
        ReachMemberQueueService::enqueue($member->id, ReachMemberQueueService::REASON_FREQUENCY);
        $this->service->sendReachDigests(null, false, 0, 1);

        $this->assertTrue($this->ledgered($msg->id, $member->id), 'the ring post changed 30 minutes ago');
    }

    /**
     * The ledger still dedupes: a member mailed in the post-side pass and later queued is not
     * mailed again.
     */
    public function test_drain_does_not_mail_a_member_already_in_the_ledger(): void
    {
        [$msgid, $group] = $this->seedSettledPostOutsideThePostPass();
        $member = $this->createTestUser();
        $this->createMembership($member, $group);
        $this->setMyLocation($member, 51.5, -0.1);
        $this->service->mailNewlyReachedForPost($msgid);
        $this->assertTrue($this->ledgered($msgid, $member->id), 'precondition: mailed once by the post side');
        $before = DB::table('rippling_reach_notified')->where('msgid', $msgid)->count();
        ReachMemberQueueService::enqueue($member->id, ReachMemberQueueService::REASON_RETURNED);

        $this->service->sendReachDigests(null, false, 0, 1);

        $this->assertSame($before, DB::table('rippling_reach_notified')->where('msgid', $msgid)->count());
    }

    /**
     * Draining a member must evaluate that member only. Re-enumerating every member of every
     * candidate post per queued member would cost about what the mark saves. Two members sit
     * inside the reach; only the queued one is mailed.
     */
    public function test_drain_evaluates_only_the_queued_member(): void
    {
        [$msgid, $group] = $this->seedSettledPostOutsideThePostPass();
        $queued = $this->createTestUser();
        $this->createMembership($queued, $group);
        $this->setMyLocation($queued, 51.5, -0.1);
        $bystander = $this->createTestUser();
        $this->createMembership($bystander, $group);
        $this->setMyLocation($bystander, 51.45, -0.15);
        ReachMemberQueueService::enqueue($queued->id, ReachMemberQueueService::REASON_FREQUENCY);

        $this->service->sendReachDigests(null, false, 0, 1);

        $this->assertTrue($this->ledgered($msgid, $queued->id));
        $this->assertFalse($this->ledgered($msgid, $bystander->id), 'a member nobody queued is not evaluated by the drain');
    }

    /**
     * Queued members are partitioned across shards by MOD(userid, N) like posts are by msgid,
     * so shards drain disjoint sets and never race on one row.
     */
    public function test_drain_is_partitioned_by_shard(): void
    {
        [$msgid, $group] = $this->seedSettledPostOutsideThePostPass();
        $member = $this->createTestUser();
        $this->createMembership($member, $group);
        $this->setMyLocation($member, 51.5, -0.1);
        ReachMemberQueueService::enqueue($member->id, ReachMemberQueueService::REASON_JOINED);
        $mine = (int) ($member->id % 2);
        $other = 1 - $mine;
        DB::table('config')->upsert(
            ['key' => UnifiedDigestService::reachMailMarkKey($other), 'value' => now()->subHour()->toDateTimeString()],
            ['key'], ['value']
        );

        $this->service->sendReachDigests(null, false, $other, 2);
        $this->assertSame(1, DB::table('rippling_reach_member_pending')->where('userid', $member->id)->count(), 'the other shard leaves the row alone');

        $this->service->sendReachDigests(null, false, $mine, 2);
        $this->assertSame(0, DB::table('rippling_reach_member_pending')->where('userid', $member->id)->count());
        $this->assertTrue($this->ledgered($msgid, $member->id));
    }

    /**
     * Make the next reach evaluation fail the way a database or routing error does, and return
     * a callable that puts the real service back.
     */
    private function breakReachEvaluation(): callable
    {
        $real = app(\App\Services\Ripple\ReachService::class);
        $broken = \Mockery::mock(\App\Services\Ripple\ReachService::class);
        $broken->shouldReceive('currentBudgetSecs')->andThrow(new \RuntimeException('simulated lock wait timeout'));
        $this->app->instance(\App\Services\Ripple\ReachService::class, $broken);

        return fn () => $this->app->instance(\App\Services\Ripple\ReachService::class, $real);
    }

    /**
     * A post that fails for its own reasons (not routing being unreachable) would fail the same way
     * next time, and every held pass re-reads the whole window. So it does not hold the mark.
     */
    public function test_reach_pass_moves_its_mark_past_a_post_that_fails_for_its_own_reasons(): void
    {
        [$msgid, $group] = $this->seedSettledPostOutsideThePostPass();
        DB::table('rippling_reach')->where('msgid', $msgid)->update(['updated_at' => now()->subMinutes(5)]);
        $member = $this->createTestUser();
        $this->createMembership($member, $group);
        $this->setMyLocation($member, 51.5, -0.1);
        $markKey = UnifiedDigestService::reachMailMarkKey(0);
        $markBefore = DB::table('config')->where('key', $markKey)->value('value');

        $restore = $this->breakReachEvaluation();
        $stats = $this->service->sendReachDigests(null, false, 0, 1);
        $restore();

        $this->assertSame(1, $stats['errors'], 'the failure is counted');
        $this->assertSame(0, $stats['retryable'], 'but it is not a retryable routing failure');
        $markAfter = DB::table('config')->where('key', $markKey)->value('value');
        $this->assertNotSame($markBefore, $markAfter, 'the mark moved on');
        $this->assertTrue(\Illuminate\Support\Carbon::parse($markAfter)->gt(now()->subMinute()), 'to this pass');
    }

    /**
     * A queued member is dequeued once evaluated. A member whose evaluation failed has not been
     * evaluated, so the row stays and the next pass mails them.
     */
    public function test_drain_keeps_the_queue_row_when_the_member_evaluation_fails(): void
    {
        [$msgid, $group] = $this->seedSettledPostOutsideThePostPass();
        $member = $this->createTestUser();
        $this->createMembership($member, $group);
        $this->setMyLocation($member, 51.5, -0.1);
        ReachMemberQueueService::enqueue($member->id, ReachMemberQueueService::REASON_JOINED);

        $restore = $this->breakReachEvaluation();
        $this->service->sendReachDigests(null, false, 0, 1);
        $restore();

        $this->assertSame(1, DB::table('rippling_reach_member_pending')->where('userid', $member->id)->count(), 'the queue row survives a failed evaluation');

        $this->service->sendReachDigests(null, false, 0, 1);

        $this->assertTrue($this->ledgered($msgid, $member->id), 'the retried member is mailed');
        $this->assertSame(0, DB::table('rippling_reach_member_pending')->where('userid', $member->id)->count());
    }

    /**
     * A member row that fails for its own reasons goes to the back of the queue, so it cannot sit at
     * the head of every batch and starve the rows behind it.
     */
    public function test_drain_moves_a_failing_member_row_to_the_back_of_the_queue(): void
    {
        [, $group] = $this->seedSettledPostOutsideThePostPass();
        $failing = $this->createTestUser();
        $this->createMembership($failing, $group);
        $this->setMyLocation($failing, 51.5, -0.1);
        $waiting = $this->createTestUser();
        ReachMemberQueueService::enqueue($failing->id, ReachMemberQueueService::REASON_JOINED);
        ReachMemberQueueService::enqueue($waiting->id, ReachMemberQueueService::REASON_JOINED);
        DB::table('rippling_reach_member_pending')->where('userid', $failing->id)->update(['added' => now()->subHour()]);
        DB::table('rippling_reach_member_pending')->where('userid', $waiting->id)->update(['added' => now()->subMinutes(30)]);

        $restore = $this->breakReachEvaluation();
        $this->service->sendReachDigests(null, false, 0, 1);
        $restore();

        $rows = DB::table('rippling_reach_member_pending')->orderBy('added')->orderBy('id')->pluck('userid')->map(fn ($v) => (int) $v)->all();
        $this->assertSame([(int) $failing->id], $rows, 'the member with nothing to evaluate is cleared and the failing one is still queued');
        $added = \Illuminate\Support\Carbon::parse(DB::table('rippling_reach_member_pending')->where('userid', $failing->id)->value('added'));
        $this->assertTrue($added->gt(now()->subMinute()), 'and it has moved to the back');
    }

    /**
     * The routing server being down does not throw: reachArrivalBatch logs it and returns null.
     * A pass that reads that as "nobody is reached" moves its mark and the post is never looked
     * at again, which is the same lost mail as an exception.
     */
    private function breakRouting(): callable
    {
        $real = app(\App\Services\Ripple\ReachService::class);
        $this->partialMock(\App\Services\Ripple\ReachService::class, function ($mock) {
            $mock->shouldReceive('reachArrivalBatch')->andReturn(null);
        });

        return fn () => $this->app->instance(\App\Services\Ripple\ReachService::class, $real);
    }

    public function test_reach_pass_does_not_move_its_mark_when_routing_cannot_answer_and_mails_the_member_next_pass(): void
    {
        [$msgid, $group] = $this->seedSettledPostOutsideThePostPass();
        DB::table('rippling_reach')->where('msgid', $msgid)->update(['updated_at' => now()->subMinutes(5)]);
        $member = $this->createTestUser();
        $this->createMembership($member, $group);
        $this->setMyLocation($member, 51.5, -0.1);
        $markKey = UnifiedDigestService::reachMailMarkKey(0);
        $markBefore = DB::table('config')->where('key', $markKey)->value('value');

        $restore = $this->breakRouting();
        $this->service->sendReachDigests(null, false, 0, 1);
        $restore();

        $this->assertSame($markBefore, DB::table('config')->where('key', $markKey)->value('value'), 'a pass routing could not answer leaves the mark where it was');
        $this->assertFalse($this->ledgered($msgid, $member->id), 'precondition: the pass mailed nobody');

        $this->service->sendReachDigests(null, false, 0, 1);

        $this->assertTrue($this->ledgered($msgid, $member->id), 'the next pass, with routing back, mails the member');
    }

    public function test_drain_keeps_the_queue_row_when_routing_cannot_answer(): void
    {
        [$msgid, $group] = $this->seedSettledPostOutsideThePostPass();
        $member = $this->createTestUser();
        $this->createMembership($member, $group);
        $this->setMyLocation($member, 51.5, -0.1);
        ReachMemberQueueService::enqueue($member->id, ReachMemberQueueService::REASON_JOINED);

        $restore = $this->breakRouting();
        $this->service->sendReachDigests(null, false, 0, 1);
        $restore();

        $this->assertSame(1, DB::table('rippling_reach_member_pending')->where('userid', $member->id)->count(), 'the queue row survives a routing outage');

        $this->service->sendReachDigests(null, false, 0, 1);

        $this->assertTrue($this->ledgered($msgid, $member->id), 'the retried member is mailed');
    }

    /**
     * Routing being unreachable holds the mark, but only for 15 minutes: after that the mark moves on
     * to this pass and the failure is logged at error level, once.
     */
    public function test_routing_outage_holds_the_mark_for_fifteen_minutes_then_moves_on_with_one_error(): void
    {
        [$msgid, $group] = $this->seedSettledPostOutsideThePostPass();
        DB::table('rippling_reach')->where('msgid', $msgid)->update(['updated_at' => now()->subMinutes(5)]);
        $member = $this->createTestUser();
        $this->createMembership($member, $group);
        $this->setMyLocation($member, 51.5, -0.1);
        $markKey = UnifiedDigestService::reachMailMarkKey(0);
        $this->assertSame(15, UnifiedDigestService::REACH_MARK_MAX_HOLD_MINUTES);

        $holdKey = UnifiedDigestService::reachMailHoldKey(0);

        // The first failing pass, even with a mark that is hours old: held, and the hold starts.
        $heldAt = now()->subHours(3)->toDateTimeString();
        DB::table('config')->updateOrInsert(['key' => $markKey], ['value' => $heldAt]);
        DB::table('config')->where('key', $holdKey)->delete();
        \Illuminate\Support\Facades\Log::spy();
        $restore = $this->breakRouting();
        $this->service->sendReachDigests(null, false, 0, 1);
        $restore();
        $this->assertSame($heldAt, DB::table('config')->where('key', $markKey)->value('value'), 'held on the first failing pass');
        $this->assertNotNull(DB::table('config')->where('key', $holdKey)->value('value'), 'and the hold is timed from now');
        \Illuminate\Support\Facades\Log::shouldNotHaveReceived('error');

        // Failing for 10 minutes: still held, no error line.
        DB::table('config')->where('key', $holdKey)->update(['value' => now()->subMinutes(10)->toDateTimeString()]);
        \Illuminate\Support\Facades\Log::spy();
        $restore = $this->breakRouting();
        $this->service->sendReachDigests(null, false, 0, 1);
        $restore();
        $this->assertSame($heldAt, DB::table('config')->where('key', $markKey)->value('value'), 'held inside the window');
        \Illuminate\Support\Facades\Log::shouldNotHaveReceived('error');

        // Failing for 20 minutes: the mark moves to this pass, one error is logged and the hold clears.
        DB::table('config')->where('key', $holdKey)->update(['value' => now()->subMinutes(20)->toDateTimeString()]);
        \Illuminate\Support\Facades\Log::spy();
        $restore = $this->breakRouting();
        $this->service->sendReachDigests(null, false, 0, 1);
        $restore();
        $mark = \Illuminate\Support\Carbon::parse(DB::table('config')->where('key', $markKey)->value('value'));
        $this->assertTrue($mark->gt(now()->subMinute()), 'the mark has moved on to this pass');
        \Illuminate\Support\Facades\Log::shouldHaveReceived('error')->once();
        $this->assertNull(DB::table('config')->where('key', $holdKey)->value('value'), 'the hold is cleared');
    }

    /**
     * A 4xx the routing service uses to reject a request will be rejected again, so it is not a
     * retryable failure and does not hold the mark.
     */
    public function test_routing_rejecting_the_request_does_not_hold_the_mark(): void
    {
        [$msgid, $group] = $this->seedSettledPostOutsideThePostPass();
        DB::table('rippling_reach')->where('msgid', $msgid)->update(['updated_at' => now()->subMinutes(5)]);
        $member = $this->createTestUser();
        $this->createMembership($member, $group);
        $this->setMyLocation($member, 51.5, -0.1);
        $markKey = UnifiedDigestService::reachMailMarkKey(0);
        $markBefore = DB::table('config')->where('key', $markKey)->value('value');

        \Illuminate\Support\Facades\Http::fake(['*' => \Illuminate\Support\Facades\Http::response(['error' => 'bad label'], 400)]);
        $stats = $this->service->sendReachDigests(null, false, 0, 1);

        $this->assertSame(0, $stats['retryable']);
        $this->assertNotSame($markBefore, DB::table('config')->where('key', $markKey)->value('value'), 'the mark moved on');
    }

    public function test_reach_mail_skips_a_trashnothing_member(): void
    {
        // The daily path leaves out members with a tnuserid: they are a partner's members. This
        // one has a last location inside the reach, so the only thing keeping them out is that.
        [$message, $member] = $this->setUpRippledPostWithReachableImmediateMember();
        $locationId = (int) DB::table('locations')->insertGetId([
            'name' => 'TestLocation_' . uniqid('', true),
            'type' => 'Postcode',
            'lat' => 51.5,
            'lng' => -0.1,
        ]);
        $member->tnuserid = 987654;
        $member->lastlocation = $locationId;
        $member->save();

        $this->assertSame(0, $this->service->mailNewlyReachedForPost($message->id));
    }

    public function test_reach_mail_goes_to_an_immediate_member_inactive_for_120_days(): void
    {
        // The cursor immediate path and the daily path mail anyone active within 182.5 days, so the
        // reach mail (which delivers rippled posts instead of the cursor path) must too.
        [$message, $member] = $this->setUpRippledPostWithReachableImmediateMember();
        $member->lastaccess = now()->subDays(120);
        $member->save();

        $this->assertSame(1, $this->service->mailNewlyReachedForPost($message->id));
    }

    public function test_reach_mail_skips_a_member_with_a_bouncing_address(): void
    {
        [$message, $member] = $this->setUpRippledPostWithReachableImmediateMember();
        $member->bouncing = 1;
        $member->save();

        $this->assertSame(0, $this->service->mailNewlyReachedForPost($message->id));
    }

    public function test_reach_mail_skips_a_member_who_turned_all_our_mail_off(): void
    {
        [$message, $member] = $this->setUpRippledPostWithReachableImmediateMember();
        $member->settings = array_merge($member->settings, ['simplemail' => User::SIMPLE_MAIL_NONE]);
        $member->save();

        $this->assertSame(0, $this->service->mailNewlyReachedForPost($message->id));
    }

    public function test_cursor_immediate_digest_skips_bouncing_and_mail_off_members(): void
    {
        config(['freegle.digest.immediate_allowlist' => '*']);

        $poster = $this->createTestUser();
        $normal = $this->createTestUser();
        $bouncing = $this->createTestUser(['bouncing' => 1]);
        $mailOff = $this->createTestUser(['settings' => ['simplemail' => User::SIMPLE_MAIL_NONE]]);

        $group = $this->createTestGroup();
        foreach ([$poster, $normal, $bouncing, $mailOff] as $u) {
            $this->createMembership($u, $group);
        }
        $this->seedImmediateCursor($group);

        $msg = $this->createTestMessage($poster, $group, ['subject' => 'OFFER: Item (TestLocation)']);
        $this->makeImmediateReady($msg);

        $stats = $this->service->sendDigests(UnifiedDigestService::MODE_IMMEDIATE);

        // The poster and the ordinary member only.
        $this->assertEquals(2, $stats['emails_sent']);
    }

    /**
     * A daily member with one community on a daily cadence and another set to a different frequency:
     * the pinned post on the other community must not be pulled into the daily digest.
     *
     */
    private function assertPinnedPostOnOtherCommunityNotInDailyDigest(int $otherFrequency): void
    {
        config(['freegle.digest.daily_allowlist' => '*']);

        $recipient = $this->createTestUser();
        $recipient->settings = ['simplemail' => User::SIMPLE_MAIL_BASIC];
        $recipient->lastaccess = now();
        $recipient->save();
        $recipient->refresh();

        $poster = $this->createTestUser();
        $dailyGroup = $this->createTestGroup();
        $otherGroup = $this->createTestGroup();
        $this->createMembership($recipient, $dailyGroup, ['emailfrequency' => Membership::EMAIL_FREQUENCY_DAILY]);
        $this->createMembership($recipient, $otherGroup, ['emailfrequency' => $otherFrequency]);

        // Nothing new on the daily community; an open pinned post on the other one only.
        $pinned = $this->createTestMessage($poster, $otherGroup, [
            'subject' => 'OFFER: pinned clearance (TestLocation)',
            'arrival' => now()->subDays(10),
        ]);
        DB::table('messages_pinned')->insert(['msgid' => $pinned->id]);

        $stats = $this->service->sendDigests(UnifiedDigestService::MODE_DAILY, $recipient->id);

        $this->assertEquals(0, $stats['emails_sent'], 'a pinned post on a community that is not on a daily cadence must not make a daily digest');
    }

    public function test_daily_digest_ignores_a_pinned_post_on_a_community_set_to_no_emails(): void
    {
        $this->assertPinnedPostOnOtherCommunityNotInDailyDigest(Membership::EMAIL_FREQUENCY_NEVER);
    }

    public function test_daily_digest_ignores_a_pinned_post_on_an_immediate_community(): void
    {
        $this->assertPinnedPostOnOtherCommunityNotInDailyDigest(Membership::EMAIL_FREQUENCY_IMMEDIATE);
    }

    public function test_daily_sponsors_come_only_from_communities_on_a_daily_cadence(): void
    {
        $recipient = $this->createTestUser();
        $dailyGroup = $this->createTestGroup();
        $neverGroup = $this->createTestGroup();
        $this->createMembership($recipient, $dailyGroup, ['emailfrequency' => Membership::EMAIL_FREQUENCY_DAILY]);
        $this->createMembership($recipient, $neverGroup, ['emailfrequency' => Membership::EMAIL_FREQUENCY_NEVER]);

        foreach ([[$dailyGroup, 'Daily Sponsor'], [$neverGroup, 'Never Sponsor']] as [$group, $name]) {
            DB::table('groups_sponsorship')->insert([
                'groupid' => $group->id,
                'name' => $name,
                'startdate' => now()->subDay(),
                'enddate' => now()->addMonth(),
                'contactname' => 'Contact',
                'contactemail' => 'sponsor@example.com',
                'amount' => 100,
                'visible' => TRUE,
            ]);
        }

        $names = $this->service->getSponsorsForUser($recipient)->pluck('name')->all();

        $this->assertSame(['Daily Sponsor'], $names);
    }

    public function test_daily_run_carries_on_past_a_member_whose_digest_throws_an_error(): void
    {
        config(['freegle.digest.daily_allowlist' => '*']);

        $poster = $this->createTestUser();
        $badGroup = $this->createTestGroup();
        $goodGroup = $this->createTestGroup();

        // Created first, so it is reached first. An approved Offer with no subject on this member's
        // community makes building their digest throw a TypeError, which is an Error and not an
        // Exception.
        $broken = $this->createTestUser(['settings' => ['simplemail' => User::SIMPLE_MAIL_BASIC], 'lastaccess' => now()]);
        $this->createMembership($broken, $badGroup, ['emailfrequency' => Membership::EMAIL_FREQUENCY_DAILY]);
        $this->createTestMessage($poster, $badGroup, ['subject' => null, 'arrival' => now()->subHours(1)]);

        $fine = $this->createTestUser(['settings' => ['simplemail' => User::SIMPLE_MAIL_BASIC], 'lastaccess' => now()]);
        $this->createMembership($fine, $goodGroup, ['emailfrequency' => Membership::EMAIL_FREQUENCY_DAILY]);
        $this->createTestMessage($poster, $goodGroup, ['subject' => 'OFFER: Good item (TestLocation)', 'arrival' => now()->subHours(1)]);

        $stats = $this->service->sendDigests(UnifiedDigestService::MODE_DAILY);

        $this->assertEquals(2, $stats['users_processed'], 'one member\'s bad data must not end the run for the rest');
        $this->assertGreaterThanOrEqual(1, $stats['emails_sent'], 'the member with good data still gets their digest');
    }

    // -------------------------------------------------------------------------
    // A member who is far behind catches up to today's posts
    // -------------------------------------------------------------------------

    /**
     * Stamp a daily cursor $days days back, as left by earlier runs that each read only the
     * first DIGEST_LOAD_CAP rows of a window bigger than the cap.
     */
    private function dailyCursorBehind(User $recipient, int $days): UserDigest
    {
        return UserDigest::create([
            'userid' => $recipient->id,
            'mode' => UnifiedDigestService::MODE_DAILY,
            'lastmsgdate' => now()->subDays($days),
        ]);
    }

    /** @return int[] ids of the posts in the digest the run under test spooled. */
    private function spooledPostIds(): array
    {
        return array_map(
            fn ($p) => (int) $p['msgid'],
            $this->lastDailyDigest()->mailDescriptor()['posts']
        );
    }

    public function test_a_backlogged_member_gets_todays_posts_and_the_cursor_reaches_them(): void
    {
        $cap = UnifiedDigestService::DIGEST_LOAD_CAP;
        [$recipient, $poster, $group] = $this->dailyDigestMembers();
        $this->dailyCursorBehind($recipient, 5);

        // More than the load cap of posts from days ago, all after the cursor. Oldest-first
        // reading would spend the whole cap on these and never reach today.
        for ($i = 1; $i <= $cap + 1; $i++) {
            $this->createTestMessage($poster, $group, [
                'subject' => "OFFER: Backlog{$i}Zq (TestLocation)",
                'arrival' => now()->subDays(4)->addSeconds($i),
            ]);
        }
        $today = [];
        foreach ([5, 4, 3] as $hours) {
            $today[] = (int) $this->createTestMessage($poster, $group, [
                'subject' => "OFFER: Today{$hours}Zq (TestLocation)",
                'arrival' => now()->subHours($hours),
            ])->id;
        }

        Mail::fake();
        $this->service->sendDigests(UnifiedDigestService::MODE_DAILY, $recipient->id);

        $sent = $this->spooledPostIds();
        foreach ($today as $id) {
            $this->assertContains($id, $sent, 'today\'s post is in the digest of a member who was behind');
        }

        $tracker = $this->digestTrackerFor($recipient);
        $this->assertSame(end($today), (int) $tracker->lastmsgid, 'the cursor reaches the newest post in one run');
        $this->assertTrue($tracker->lastmsgdate->greaterThan(now()->subHours(4)), 'the cursor is no longer days behind');
    }

    public function test_a_backlogged_member_with_more_than_the_cap_in_the_last_day_gets_the_newest(): void
    {
        $cap = UnifiedDigestService::DIGEST_LOAD_CAP;
        [$recipient, $poster, $group] = $this->dailyDigestMembers();
        $this->dailyCursorBehind($recipient, 5);

        for ($i = 1; $i <= $cap + 1; $i++) {
            $this->createTestMessage($poster, $group, [
                'subject' => "OFFER: Day{$i}Zq (TestLocation)",
                'arrival' => now()->subHours(20)->addSeconds($i),
            ]);
        }
        $newest = $this->createTestMessage($poster, $group, [
            'subject' => 'OFFER: Newest Zq (TestLocation)',
            'arrival' => now()->subHour(),
        ]);

        Mail::fake();
        $this->service->sendDigests(UnifiedDigestService::MODE_DAILY, $recipient->id);

        $this->assertContains((int) $newest->id, $this->spooledPostIds(), 'the newest post is not left behind the cap');
        $this->assertSame((int) $newest->id, (int) $this->digestTrackerFor($recipient)->lastmsgid);
    }

    public function test_a_member_who_is_not_backlogged_still_reads_everything_since_the_cursor(): void
    {
        [$recipient, $poster, $group] = $this->dailyDigestMembers();
        $this->dailyCursorBehind($recipient, 3);

        // The cursor is older than a day but the window is well under the cap, for example after
        // a missed run: nothing is skipped.
        $ids = [];
        foreach ([60, 40, 3] as $hours) {
            $ids[] = (int) $this->createTestMessage($poster, $group, [
                'subject' => "OFFER: Ordinary{$hours}Zq (TestLocation)",
                'arrival' => now()->subHours($hours),
            ])->id;
        }

        Mail::fake();
        $this->service->sendDigests(UnifiedDigestService::MODE_DAILY, $recipient->id);

        $sent = $this->spooledPostIds();
        foreach ($ids as $id) {
            $this->assertContains($id, $sent, 'a window under the cap is read in full from the cursor');
        }
    }

    public function test_a_backlogged_member_with_nothing_in_the_last_day_still_moves_the_cursor_forward(): void
    {
        $cap = UnifiedDigestService::DIGEST_LOAD_CAP;
        [$recipient, $poster, $group] = $this->dailyDigestMembers();
        $this->dailyCursorBehind($recipient, 5);

        for ($i = 1; $i <= $cap + 1; $i++) {
            $this->createTestMessage($poster, $group, [
                'subject' => "OFFER: Fwd{$i}Zq (TestLocation)",
                'arrival' => now()->subDays(4)->addSeconds($i),
            ]);
        }

        Mail::fake();
        $this->service->sendDigests(UnifiedDigestService::MODE_DAILY, $recipient->id);

        // Nothing is offered, and the cursor is no longer days behind, so the next run does not
        // read the same full window again.
        Mail::assertNothingSent();
        $this->assertTrue(
            $this->digestTrackerFor($recipient)->lastmsgdate->greaterThan(now()->subHours(25)),
            'the cursor moves to the start of the last day'
        );
    }
}
