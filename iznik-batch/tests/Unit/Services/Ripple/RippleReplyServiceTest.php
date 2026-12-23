<?php

namespace Tests\Unit\Services\Ripple;

use App\Models\ChatMessage;
use App\Services\Ripple\ReachQueryService;
use App\Services\Ripple\RippleReplyService;
use Illuminate\Support\Facades\DB;
use Tests\Support\FakesRingIndex;
use Tests\Support\SeedsReachCells;
use Tests\TestCase;

class RippleReplyServiceTest extends TestCase
{
    use FakesRingIndex;
    use SeedsReachCells;

    // Box covering lng [-0.2, 0.0], lat [51.4, 51.6].
    private const POLY = 'POLYGON((-0.2 51.4, 0.0 51.4, 0.0 51.6, -0.2 51.6, -0.2 51.4))';
    private const INSIDE = [51.5, -0.1];   // [lat, lng]
    private const OUTSIDE = [52.0, 1.0];

    /**
     * When set, every reach-eval answer is a 503 - the routing server up but
     * unable to decide, which is what a reach outage looks like from here.
     *
     * A flag rather than a second Http::fake because fakes merge first-stub-wins,
     * so re-faking inside a test would leave the setUp answer in place.
     */
    private bool $reachEvalDown = false;

    protected function setUp(): void
    {
        parent::setUp();
        // Ring admission is the spatial index's answer now, on every surface;
        // the fake gives it from the rows each test seeds.
        $this->fakeRingIndex();
        DB::statement('DELETE FROM rippling_held_replies');
        DB::statement('DELETE FROM rippling_reach');

        // The routing server, faked by POINT: the label admits anywhere
        // inside the seeded reach box and refuses everywhere else. The gate
        // and hold/release plumbing are under test, not the geometry.
        \Illuminate\Support\Facades\Http::fake(function ($request) {
            if (!str_contains($request->url(), 'reach-eval')) {
                return null;
            }
            if ($this->reachEvalDown) {
                return \Illuminate\Support\Facades\Http::response('', 503);
            }
            $lat = (float) ($request['lat'] ?? 0);
            $lng = (float) ($request['lng'] ?? 0);
            $in = $lat >= 51.4 && $lat <= 51.6 && $lng >= -0.2 && $lng <= 0.0;
            $results = array_map(
                fn ($id) => ['msgid' => (int) $id, 'verdict' => $in ? 'in' : 'out'],
                $request['msgids'] ?? []
            );

            return \Illuminate\Support\Facades\Http::response(['results' => $results]);
        });
    }

    private function service(): RippleReplyService
    {
        return new RippleReplyService(new ReachQueryService());
    }

    private function seedReachedPost(): int
    {
        return $this->seedReachedPostWith(self::POLY, 51.5, -0.1);
    }

    /** As seedReachedPost, with the reach geometry and origin chosen by the caller. */
    private function seedReachedPostWith(string $poly, float $lat, float $lng): int
    {
        $user = $this->createTestUser();
        $group = $this->createTestGroup();
        $message = $this->createTestMessage($user, $group);
        DB::statement(
            "INSERT INTO rippling_reach
               (msgid, lat, lng, polygon_cells, outer_bound, arrival, mode, tick, total_ticks, total_freeglers,
                max_drive_min, schedule, next_expansion_at, status, created_at, updated_at)
             VALUES (?, ?, ?, ?, ST_Envelope(ST_GeomFromText(?, " . config('freegle.srid') . ")), NOW(), 'drive', 1, 3, 0, 30, NULL, NULL, 'expanding', NOW(), NOW())",
            [$message->id, $lat, $lng, $this->reachCellsFor($poly), $poly]
        );
        DB::table('rippling_reach')->where('msgid', $message->id)->update(['reach_labels' => 'label-bytes']);

        return (int) $message->id;
    }

    /** Returns [ripplingRowId, chatmsgid]. */
    private function seedHeldReply(int $msgid, array $latLng): array
    {
        $u1 = $this->createTestUser();
        $u2 = $this->createTestUser();
        $room = $this->createTestChatRoom($u1, $u2);
        // Deliberately NOT reviewrequired — the rippling hold must not rely on it.
        $cm = $this->createTestChatMessage($room, $u1);
        // hold() takes (lat, lng); $latLng is [lat, lng].
        $id = $this->service()->hold($room->id, $cm->id, $msgid, $u1->id, $latLng[0], $latLng[1]);

        return [$id, $cm->id];
    }

    public function test_should_hold_when_post_is_rippling_and_replier_outside_reach(): void
    {
        $msgid = $this->seedReachedPost();
        $svc = $this->service();
        $this->assertTrue($svc->shouldHold($msgid, self::OUTSIDE[0], self::OUTSIDE[1]));
        $this->assertFalse($svc->shouldHold($msgid, self::INSIDE[0], self::INSIDE[1]));
    }


    /**
     * A reach outage must not hold anybody's reply.
     *
     * The gate used to read "no verdict" as "outside", so when the reach
     * engine went down on 2026-09-02 every emailed reply from a member the
     * labels could not decide was held for sixteen hours. Nothing said so:
     * holding is silent to the replier, and the site looked well.
     */
    public function test_should_not_hold_when_the_reach_service_cannot_answer(): void
    {
        $msgid = $this->seedReachedPost();
        $this->reachEvalDown = true;

        $this->assertFalse($this->service()->shouldHold($msgid, self::OUTSIDE[0], self::OUTSIDE[1]));
    }

    /** An outage is not invisible: every reply it lets through is counted. */
    public function test_passing_a_reply_through_an_outage_is_counted(): void
    {
        $msgid = $this->seedReachedPost();
        DB::table('rippling_event_metrics')->where('event', 'reply_undecided_passthrough')->delete();
        $this->reachEvalDown = true;

        $this->service()->shouldHold($msgid, self::OUTSIDE[0], self::OUTSIDE[1]);

        $this->assertSame(1, (int) DB::table('rippling_event_metrics')
            ->where('event', 'reply_undecided_passthrough')->sum('count'));
    }

    /**
     * Failing open is only for the undecided. A replier the labels actually
     * refuse is still held, and is not counted as a passthrough - otherwise
     * the counter would measure ordinary traffic and show nothing during the
     * outage it exists to reveal.
     */
    public function test_a_refused_replier_is_still_held_and_not_counted_as_a_passthrough(): void
    {
        $msgid = $this->seedReachedPost();
        DB::table('rippling_event_metrics')->where('event', 'reply_undecided_passthrough')->delete();

        $this->assertTrue($this->service()->shouldHold($msgid, self::OUTSIDE[0], self::OUTSIDE[1]));
        $this->assertSame(0, (int) DB::table('rippling_event_metrics')
            ->where('event', 'reply_undecided_passthrough')->sum('count'));
    }

    public function test_should_not_hold_when_post_has_no_reach(): void
    {
        $this->assertFalse($this->service()->shouldHold(999999999, self::OUTSIDE[0], self::OUTSIDE[1]));
    }

    public function test_should_not_hold_with_unknown_location(): void
    {
        $msgid = $this->seedReachedPost();
        $this->assertFalse($this->service()->shouldHold($msgid, null, null));
    }

    /**
     * shouldHold's $band already reaches the rural ring end-to-end, via
     * ReachQueryService::isWithinReach -> isWithinOverflow (see ReachQueryServiceTest for the
     * ring admission tests proper): an email/TrashNothing replier outside the reach but inside
     * their own band's ring must not be held, so email replies behave identically to the web
     * reply gate and to browse.
     */
    public function test_should_not_hold_a_replier_admitted_by_their_rural_ring(): void
    {
        config(['freegle.ripple.rural_access.enabled' => true]);
        $msgid = $this->seedReachedPost();
        DB::table('rippling_reach')->where('msgid', $msgid)->update([
            'overflow_cells' => $this->overflowCellsDoc(
                ['rural' => ['sparse' => 'POLYGON((0.5 51.9,1.5 51.9,1.5 52.5,0.5 52.5,0.5 51.9))']],
                ['bbox' => [0.5, 51.9, 1.5, 52.5]],
            ),
        ]);

        $svc = $this->service();
        // Same point as self::OUTSIDE (52.0, 1.0), which is held with no band / lane off.
        $this->assertFalse($svc->shouldHold($msgid, 52.0, 1.0, 'sparse'));
        $this->assertTrue($svc->shouldHold($msgid, 52.0, 1.0, 'dense'), 'the ring belongs to the band, not the area');
        $this->assertTrue($svc->shouldHold($msgid, 52.0, 1.0, null), 'no band recorded is not eligible');
    }

    public function test_hold_records_held_row_and_blocks_delivery_without_touching_reviewrequired(): void
    {
        $msgid = $this->seedReachedPost();
        [$rowId, $cmid] = $this->seedHeldReply($msgid, self::OUTSIDE);

        $this->assertSame('held', DB::table('rippling_held_replies')->where('id', $rowId)->value('status'));
        // Delivery is gated by the rippling row, NOT by reviewrequired (which stays 0).
        $this->assertTrue($this->service()->isDeliveryHeld($cmid));
        $this->assertSame(0, (int) DB::table('chat_messages')->where('id', $cmid)->value('reviewrequired'));
    }

    public function test_release_covered_releases_replies_now_inside_reach(): void
    {
        $msgid = $this->seedReachedPost();
        [$rowId, $cmid] = $this->seedHeldReply($msgid, self::INSIDE); // inside the reach box

        $released = $this->service()->releaseCovered($msgid);

        $this->assertSame(1, $released);
        $this->assertSame('released', DB::table('rippling_held_replies')->where('id', $rowId)->value('status'));
        // Gate now allows delivery; reviewrequired never touched.
        $this->assertFalse($this->service()->isDeliveryHeld($cmid));
    }

    public function test_a_released_reply_is_pushed_to_the_poster(): void
    {
        $msgid = $this->seedReachedPost();
        [$rowId, $cmid] = $this->seedHeldReply($msgid, self::INSIDE);

        // The push queued when the reply was processed was dropped while it was held, so release must queue it again.
        $this->service()->releaseCovered($msgid);

        $queued = DB::table('background_tasks')
            ->where('task_type', 'push_notify_chat_message')
            ->get()
            ->filter(fn ($task) => (int) (json_decode($task->data, true)['message_id'] ?? 0) === $cmid);
        $this->assertCount(1, $queued);
    }

    public function test_a_released_reply_the_chat_processor_has_not_reached_is_left_to_the_processor(): void
    {
        $msgid = $this->seedReachedPost();
        [$rowId, $cmid] = $this->seedHeldReply($msgid, self::INSIDE);
        DB::table('chat_messages')->where('id', $cmid)->update(['processingrequired' => 1]);

        $this->service()->releaseCovered($msgid);

        // The processor queues the push itself when it gets to the message, so a second one here would push twice.
        $queued = DB::table('background_tasks')
            ->where('task_type', 'push_notify_chat_message')
            ->get()
            ->filter(fn ($task) => (int) (json_decode($task->data, true)['message_id'] ?? 0) === $cmid);
        $this->assertCount(0, $queued);
    }

    /** A held reply with the poster's chat closed: [row id, chat message id, poster id, chat id]. */
    private function seedHeldReplyInClosedChat(int $msgid, array $latLng, bool $processed): array
    {
        [$rowId, $cmid] = $this->seedHeldReply($msgid, $latLng);
        $chatid = (int) DB::table('chat_messages')->where('id', $cmid)->value('chatid');
        $poster = (int) DB::table('chat_rooms')->where('id', $chatid)->value('user2');
        DB::table('chat_messages')->where('id', $cmid)->update([
            'processingrequired' => $processed ? 0 : 1,
            'processingsuccessful' => $processed ? 1 : 0,
        ]);
        DB::table('chat_roster')->updateOrInsert(
            ['chatid' => $chatid, 'userid' => $poster],
            ['status' => 'Closed', 'lastmsgseen' => null, 'lastmsgemailed' => null]
        );

        return [$rowId, $cmid, $poster, $chatid];
    }

    private function rosterStatus(int $chatid, int $userid): ?string
    {
        return DB::table('chat_roster')->where('chatid', $chatid)->where('userid', $userid)->value('status');
    }

    public function test_a_reply_with_photos_reopens_the_posters_closed_chat_when_it_is_released(): void
    {
        $msgid = $this->seedReachedPost();
        $this->seedHeldReplyWithTwoPhotos($msgid, self::INSIDE);
        $chatid = (int) DB::table('rippling_held_replies')->where('msgid', $msgid)->value('chatid');
        $poster = (int) DB::table('chat_rooms')->where('id', $chatid)->value('user2');
        DB::table('chat_roster')->updateOrInsert(
            ['chatid' => $chatid, 'userid' => $poster],
            ['status' => 'Closed', 'lastmsgseen' => null, 'lastmsgemailed' => null]
        );

        $this->assertSame('Closed', $this->rosterStatus($chatid, $poster), 'closed while the reply and its photos are held');

        $this->service()->releaseCovered($msgid);

        $this->assertSame('Offline', $this->rosterStatus($chatid, $poster));
    }

    public function test_a_reply_held_by_rippling_does_not_reopen_the_posters_closed_chat(): void
    {
        $msgid = $this->seedReachedPost();
        [, , $poster, $chatid] = $this->seedHeldReplyInClosedChat($msgid, self::OUTSIDE, false);

        (new \App\Services\ChatProcessService())->processIncoming();

        $this->assertSame('Closed', $this->rosterStatus($chatid, $poster));
    }

    public function test_a_released_reply_reopens_the_posters_closed_chat(): void
    {
        $msgid = $this->seedReachedPost();
        [, , $poster, $chatid] = $this->seedHeldReplyInClosedChat($msgid, self::INSIDE, true);

        $this->service()->releaseCovered($msgid);

        $this->assertSame('Offline', $this->rosterStatus($chatid, $poster));
    }

    public function test_a_dropped_reply_does_not_reopen_the_posters_closed_chat(): void
    {
        $msgid = $this->seedReachedPost();
        [, , $poster, $chatid] = $this->seedHeldReplyInClosedChat($msgid, self::OUTSIDE, true);

        $this->service()->markGone($msgid);

        $this->assertSame('Closed', $this->rosterStatus($chatid, $poster));
    }

    public function test_a_reply_still_held_is_not_pushed(): void
    {
        $msgid = $this->seedReachedPost();
        [$rowId, $cmid] = $this->seedHeldReply($msgid, self::OUTSIDE);

        $this->service()->releaseCovered($msgid);

        $this->assertSame(0, DB::table('background_tasks')
            ->where('task_type', 'push_notify_chat_message')
            ->where('data', 'like', '%"message_id":' . $cmid . '%')
            ->count());
    }

    public function test_release_covered_keeps_replies_still_outside_held(): void
    {
        $msgid = $this->seedReachedPost();
        [$rowId, $cmid] = $this->seedHeldReply($msgid, self::OUTSIDE);

        $released = $this->service()->releaseCovered($msgid);

        $this->assertSame(0, $released);
        $this->assertSame('held', DB::table('rippling_held_replies')->where('id', $rowId)->value('status'));
        $this->assertTrue($this->service()->isDeliveryHeld($cmid));
    }

    public function test_mark_gone_keeps_delivery_blocked(): void
    {
        $msgid = $this->seedReachedPost();
        [$rowId, $cmid] = $this->seedHeldReply($msgid, self::OUTSIDE);

        $affected = $this->service()->markGone($msgid);

        $this->assertSame(1, $affected);
        $this->assertSame('taken-gone', DB::table('rippling_held_replies')->where('id', $rowId)->value('status'));
        // taken-gone still blocks delivery (status <> released).
        $this->assertTrue($this->service()->isDeliveryHeld($cmid));
    }

    public function test_mark_gone_tells_the_replier_the_post_is_gone(): void
    {
        $msgid = $this->seedReachedPost();
        [$rowId, $cmid] = $this->seedHeldReply($msgid, self::OUTSIDE);

        $rip = DB::table('rippling_held_replies')->where('id', $rowId)->first();
        $chat = DB::table('chat_rooms')->where('id', $rip->chatid)->first(['user1', 'user2']);
        $replier = (int) $rip->replieruserid;
        $poster = ((int) $chat->user1 === $replier) ? (int) $chat->user2 : (int) $chat->user1;

        $this->service()->markGone($msgid);

        // A System message is posted into the chat, authored by the poster (so the existing
        // chat pipeline notifies the REPLIER), referencing the taken post and queued for
        // delivery — it is NOT the held reply and is not delivery-gated.
        $sys = DB::table('chat_messages')
            ->where('chatid', $rip->chatid)
            ->where('type', ChatMessage::TYPE_SYSTEM)
            ->where('userid', $poster)
            ->first();
        $this->assertNotNull($sys, 'replier is told the post is gone via a System chat message');
        $this->assertSame((int) $msgid, (int) $sys->refmsgid);
        $this->assertStringContainsStringIgnoringCase('taken', $sys->message);
        // Inserted pre-processed so the spam/ban check (on the poster) and chain-holds can't
        // suppress it — it's live immediately and delivered via the chat-notification path.
        $this->assertSame(0, (int) $sys->processingrequired);
        $this->assertSame(1, (int) $sys->processingsuccessful);
        $this->assertNotEquals($cmid, $sys->id, 'the notice is a new message, not the held reply');
    }

    /**
     * The buffer band hugs the reach boundary, so what sets the wait is how far PAST THE
     * EDGE somebody is, not how far the item happens to be. Two repliers the same short
     * distance outside two different reaches are the same kind of near-miss and must wait
     * the same, even when one item is four miles away and the other nearly fifty.
     *
     * This is the case the old measure got backwards. On live rows it charged a replier
     * 0.79 miles outside the boundary 83 minutes because the item was 22.7 miles off,
     * while another 0.68 miles outside waited 35 - the size of the isochrone deciding the
     * wait rather than the person.
     */
    public function test_delay_for_an_outside_replier_comes_from_the_origin_distance(): void
    {
        // The label says in or out; it carries no miles. An in-reach replier
        // is zero miles outside (base delay); everyone else is delayed by
        // their distance from the post's origin - the documented measure the
        // stamp falls back to, so a hold always gets a due time.
        config([
            'freegle.ripple.reply_delay.enabled' => true,
            'freegle.ripple.reply_delay.base_minutes' => 15,
            'freegle.ripple.reply_delay.per_mile_minutes' => 3,
            'freegle.ripple.reply_delay.max_minutes' => 180,
        ]);

        $msgid = $this->seedReachedPost(); // origin 51.5, -0.1

        $justOutside = [51.5, 0.1]; // ~8.6 miles from the origin
        [$rowId] = $this->seedHeldReply($msgid, $justOutside);

        $row = DB::table('rippling_held_replies')->where('id', $rowId)->first();
        $wait = (strtotime($row->dueat) - strtotime($row->created_at)) / 60.0;

        $this->assertEqualsWithDelta(15.0 + 3 * 8.6, $wait, 3.0);
    }

    public function test_delay_grows_with_distance_past_the_edge_and_is_capped(): void
    {
        config([
            'freegle.ripple.reply_delay.base_minutes' => 15,
            'freegle.ripple.reply_delay.per_mile_minutes' => 3,
            'freegle.ripple.reply_delay.max_minutes' => 180,
        ]);
        $svc = $this->service();

        // On the boundary itself, and anyone inside it, still waits the base delay -
        // locals go first.
        $this->assertSame(15.0, $svc->delayMinutesForMiles(0.0));
        // Sixteen miles beyond the edge: a little after locals, not days.
        $this->assertSame(15.0 + 3 * 16.0, $svc->delayMinutesForMiles(16.0));
        // Two counties away: capped, so no reply is ever invisible for longer than that.
        $this->assertSame(180.0, $svc->delayMinutesForMiles(500.0));
        // Nonsense distance cannot produce a negative delay.
        $this->assertSame(15.0, $svc->delayMinutesForMiles(-5.0));
    }

    public function test_hold_stamps_the_due_time_it_computed(): void
    {
        config(['freegle.ripple.reply_delay.enabled' => true]);
        $msgid = $this->seedReachedPost();
        [$rowId] = $this->seedHeldReply($msgid, self::OUTSIDE);

        $row = DB::table('rippling_held_replies')->where('id', $rowId)->first();
        $this->assertNotNull($row->dueat, 'a hold is a delay, so it has a due time');
        $this->assertGreaterThan($row->created_at, $row->dueat);
    }

    public function test_release_due_delivers_a_reply_the_reach_will_never_cover(): void
    {
        config(['freegle.ripple.reply_delay.enabled' => true]);
        $msgid = $this->seedReachedPost();
        // OUTSIDE is well beyond the reach box and the reach is not growing, so before
        // this existed the only exit was the max-reach backstop, days later.
        [$rowId, $cmid] = $this->seedHeldReply($msgid, self::OUTSIDE);

        // Not due yet: still held.
        $this->assertSame(0, $this->service()->releaseDue($msgid));
        $this->assertTrue($this->service()->isDeliveryHeld($cmid));

        // Wind the reply back past its due time.
        DB::table('rippling_held_replies')->where('id', $rowId)->update([
            'created_at' => now()->subDay(),
            'dueat' => null,
        ]);

        $this->assertSame(1, $this->service()->releaseDue($msgid));
        $this->assertSame('released', DB::table('rippling_held_replies')->where('id', $rowId)->value('status'));
        $this->assertFalse($this->service()->isDeliveryHeld($cmid));
    }

    public function test_release_due_stamps_a_due_time_on_rows_held_by_the_web_path(): void
    {
        // The Go/web hold path does not compute the delay, so its rows arrive with a NULL
        // due time. The sweep stamps them, which is what keeps the policy in one place.
        config(['freegle.ripple.reply_delay.enabled' => true]);
        $msgid = $this->seedReachedPost();
        [$rowId] = $this->seedHeldReply($msgid, self::OUTSIDE);
        DB::table('rippling_held_replies')->where('id', $rowId)->update(['dueat' => null]);

        $this->service()->releaseDue($msgid);

        $this->assertNotNull(
            DB::table('rippling_held_replies')->where('id', $rowId)->value('dueat'),
            'the sweep fills in what the web path could not compute'
        );
        $this->assertSame('held', DB::table('rippling_held_replies')->where('id', $rowId)->value('status'));
    }

    public function test_release_due_does_nothing_when_the_delay_is_switched_off(): void
    {
        config(['freegle.ripple.reply_delay.enabled' => false]);
        $msgid = $this->seedReachedPost();
        [$rowId] = $this->seedHeldReply($msgid, self::OUTSIDE);
        DB::table('rippling_held_replies')->where('id', $rowId)->update(['created_at' => now()->subDay()]);

        $this->assertSame(0, $this->service()->releaseDue($msgid));
        $this->assertSame('held', DB::table('rippling_held_replies')->where('id', $rowId)->value('status'));
    }

    public function test_release_due_is_counted_separately_from_release_on_coverage(): void
    {
        // The whole point of the change is to see how many replies the delay delivers
        // that coverage never would have, so the two exits cannot share one counter.
        config(['freegle.ripple.reply_delay.enabled' => true]);
        DB::table('rippling_event_metrics')
            ->whereIn('event', ['released', 'released_delayed', 'released_covered'])->delete();
        $count = fn ($e) => (int) DB::table('rippling_event_metrics')
            ->where('day', now()->toDateString())->where('event', $e)->value('count');

        $msgid = $this->seedReachedPost();
        [$rowId] = $this->seedHeldReply($msgid, self::OUTSIDE);
        DB::table('rippling_held_replies')->where('id', $rowId)->update(['created_at' => now()->subDay()]);
        $this->service()->releaseDue($msgid);

        $msgid2 = $this->seedReachedPost();
        $this->seedHeldReply($msgid2, self::INSIDE);
        $this->service()->releaseCovered($msgid2);

        $this->assertSame(1, $count('released_delayed'));
        $this->assertSame(1, $count('released_covered'));
        $this->assertSame(2, $count('released'), 'both still count as a release overall');
    }

    public function test_held_reply_state_transitions_are_counted(): void
    {
        // #3 / §15 instrumentation: hold → 'held', release → 'released', markGone → 'taken_gone'.
        DB::table('rippling_event_metrics')->whereIn('event', ['held', 'released', 'taken_gone'])->delete();
        $count = fn ($e) => (int) DB::table('rippling_event_metrics')
            ->where('day', now()->toDateString())->where('event', $e)->value('count');

        $msgid = $this->seedReachedPost();
        $this->seedHeldReply($msgid, self::OUTSIDE);   // hold()
        $this->assertSame(1, $count('held'), 'hold counted');

        $this->service()->releaseAll($msgid);          // release()
        $this->assertSame(1, $count('released'), 'release counted');

        $msgid2 = $this->seedReachedPost();
        $this->seedHeldReply($msgid2, self::OUTSIDE);
        $this->service()->markGone($msgid2);           // taken-gone
        $this->assertSame(1, $count('taken_gone'), 'taken-gone counted');
    }

    private function seedHeldReplyWithTwoPhotos(int $msgid, array $latLng): void
    {
        [$id, $cmid] = $this->seedHeldReply($msgid, $latLng);
        $row = DB::table('rippling_held_replies')->where('id', $id)->first();
        $photoIds = [];
        foreach ([1, 2] as $ignored) {
            $photo = ChatMessage::create([
                'chatid' => $row->chatid, 'userid' => $row->replieruserid, 'type' => ChatMessage::TYPE_IMAGE,
                'date' => now(), 'platform' => 0, 'processingrequired' => 0, 'processingsuccessful' => 1,
                'reviewrequired' => 0, 'reviewrejected' => 0, 'replyreceived' => 0,
            ]);
            $photoIds[] = $photo->id;
        }
        $this->service()->holdPhotos($id, $photoIds);
    }

    public function test_a_held_reply_with_two_photos_is_counted_once(): void
    {
        DB::table('rippling_event_metrics')->whereIn('event', ['held', 'released', 'released_maxed', 'taken_gone'])->delete();
        $count = fn ($e) => (int) DB::table('rippling_event_metrics')
            ->where('day', now()->toDateString())->where('event', $e)->value('count');

        $msgid = $this->seedReachedPost();
        $this->seedHeldReplyWithTwoPhotos($msgid, self::OUTSIDE);
        $this->assertSame(3, DB::table('rippling_held_replies')->where('msgid', $msgid)->count(), 'a row for the reply and each photo');
        $this->assertSame(1, $count('held'), 'one reply, one hold');

        $this->assertSame(1, $this->service()->releaseAll($msgid), 'one reply released');
        $this->assertSame(1, $count('released'));
        $this->assertSame(1, $count('released_maxed'));
        $this->assertSame(0, DB::table('rippling_held_replies')->where('msgid', $msgid)->where('status', 'held')->count(), 'the photos go with it');

        $msgid2 = $this->seedReachedPost();
        $this->seedHeldReplyWithTwoPhotos($msgid2, self::OUTSIDE);
        $this->assertSame(1, $this->service()->markGone($msgid2), 'one reply dropped');
        $this->assertSame(1, $count('taken_gone'));
    }

    public function test_covered_release_counts_a_reply_with_two_photos_once(): void
    {
        $msgid = $this->seedReachedPost();
        $this->seedHeldReplyWithTwoPhotos($msgid, self::INSIDE);

        $this->assertSame(1, $this->service()->releaseCovered($msgid), 'one reply released');
        $this->assertSame(0, DB::table('rippling_held_replies')->where('msgid', $msgid)->where('status', 'held')->count(), 'its photos go with it');
    }

    public function test_covered_release_asks_the_reach_for_the_reply_and_releases_its_photos_with_it(): void
    {
        $msgid = $this->seedReachedPost();
        $this->seedHeldReplyWithTwoPhotos($msgid, self::INSIDE);

        $reach = new class extends ReachQueryService {
            public int $calls = 0;

            public function isWithinReach(int $msgid, float $lat, float $lng, ?string $band = null): bool
            {
                return ++$this->calls > 1;
            }
        };

        // The first answer is no: the reply and its photos all stay held.
        (new RippleReplyService($reach))->releaseCovered($msgid);
        $states = DB::table('rippling_held_replies')->where('msgid', $msgid)->pluck('status')->unique()->values()->all();
        $this->assertSame(['held'], $states, 'a no on the reply holds its photos');

        // The next answer is yes: all three release in one pass.
        (new RippleReplyService($reach))->releaseCovered($msgid);
        $states = DB::table('rippling_held_replies')->where('msgid', $msgid)->pluck('status')->unique()->values()->all();
        $this->assertSame(['released'], $states, 'a yes on the reply releases its photos');
        $this->assertSame(2, $reach->calls, 'the reach is asked once per pass for the reply');
    }

    public function test_releasing_a_held_row_counts_a_reply_and_not_its_photo(): void
    {
        $msgid = $this->seedReachedPost();
        [$replyRow] = $this->seedHeldReply($msgid, self::OUTSIDE);
        $reply = DB::table('rippling_held_replies')->where('id', $replyRow)->first();
        $photo = ChatMessage::create([
            'chatid' => $reply->chatid, 'userid' => $reply->replieruserid, 'type' => ChatMessage::TYPE_IMAGE,
            'date' => now(), 'platform' => 0, 'processingrequired' => 0, 'processingsuccessful' => 1,
            'reviewrequired' => 0, 'reviewrejected' => 0, 'replyreceived' => 0,
        ]);
        $this->service()->holdPhotos($replyRow, [$photo->id]);
        $photoRow = (int) DB::table('rippling_held_replies')->where('chatmsgid', $photo->id)->value('id');

        $this->assertSame(0, $this->service()->releaseHeldRow($photoRow), 'a photo is not a reply');
        $this->assertSame(1, $this->service()->releaseHeldRow($replyRow), 'a reply is');
    }

    public function test_marking_a_post_gone_tells_the_replier_once_per_chat(): void
    {
        $msgid = $this->seedReachedPost();
        $this->seedHeldReplyWithTwoPhotos($msgid, self::OUTSIDE);
        $chatid = (int) DB::table('rippling_held_replies')->where('msgid', $msgid)->value('chatid');

        $this->service()->markGone($msgid);

        $this->assertSame(1, DB::table('chat_messages')
            ->where('chatid', $chatid)->where('type', ChatMessage::TYPE_SYSTEM)->count(), 'one notice for the chat');
    }

    public function test_a_held_photo_comes_off_hold_in_the_same_pass_as_its_reply(): void
    {
        config(['freegle.ripple.reply_delay.enabled' => true]);
        $msgid = $this->seedReachedPost();
        [$rowId, $cmid] = $this->seedHeldReply($msgid, self::OUTSIDE);

        // The reply was held a day ago and is due. The photo is held now, in the same email, but takes the reply's
        // hold time, so one pass releases both.
        DB::table('rippling_held_replies')->where('id', $rowId)->update(['created_at' => now()->subDay(), 'dueat' => null]);
        $reply = DB::table('chat_messages')->where('id', $cmid)->first();
        $photo = ChatMessage::create([
            'chatid' => $reply->chatid, 'userid' => $reply->userid, 'type' => ChatMessage::TYPE_IMAGE,
            'date' => now(), 'platform' => 0, 'processingrequired' => 0, 'processingsuccessful' => 1,
            'reviewrequired' => 0, 'reviewrejected' => 0, 'replyreceived' => 0,
        ]);
        $this->service()->holdPhotos($rowId, [$photo->id]);

        $this->assertSame(1, $this->service()->releaseDue($msgid), 'one reply released');
        $this->assertFalse($this->service()->isDeliveryHeld($cmid), 'the reply is released');
        $this->assertFalse($this->service()->isDeliveryHeld($photo->id), 'the photo is released in the same pass');
    }
}
