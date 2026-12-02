<?php

namespace Tests\Unit\Services\TrashNothing;

use App\Services\TrashNothing\Ingestion\TnChatMessage;
use App\Services\TrashNothing\Verify\SubjectChatEmailMatcher;
use Tests\TestCase;

/**
 * The subject match of section 5.2 of plans/2026-11-12-tn-api-chat-ingestion.md, which joins TN's
 * chat emails to its feed until the emails carry the feed's id.
 */
class SubjectChatEmailMatcherTest extends TestCase
{
    private const TO = 'notify-1-2@users.ilovefreegle.org';

    private function email(string $at, string $subject = 'Re: OFFER: Sofa (Town)', ?int $tnUserId = 9001, string $to = self::TO): array
    {
        return ['subject' => $subject, 'tn_user_id' => $tnUserId, 'envelope_to' => $to, 'timestamp' => $at];
    }

    private function record(int $id, string $date, string $subject = 'Re: OFFER: Sofa (Town)', int $tnUserId = 9001, ?string $to = self::TO): TnChatMessage
    {
        return TnChatMessage::fromArray([
            'tn_chat_message_id' => $id, 'date' => $date, 'from_tn_user_id' => $tnUserId,
            'subject' => $subject, 'content' => 'x', 'to_email' => $to,
        ]);
    }

    private function pairedIds(array $result): array
    {
        $ids = array_map(fn (TnChatMessage $r) => $r->id, $result['pairs']);
        ksort($ids);

        return $ids;
    }

    public function test_replies_repeating_a_subject_each_pair_with_the_nearest_record(): void
    {
        $result = (new SubjectChatEmailMatcher)->pair([
            'a' => $this->email('2026-11-30T15:00:04Z'),
            'b' => $this->email('2026-11-30T15:05:02Z'),
        ], [
            $this->record(2, '2026-11-30T15:05:00'),
            $this->record(1, '2026-11-30T15:00:00'),
        ]);

        $this->assertSame(['a' => '1', 'b' => '2'], $this->pairedIds($result));
        $this->assertSame([], $result['ambiguous']);
    }

    public function test_the_sender_and_address_must_agree_and_a_record_without_an_address_still_pairs(): void
    {
        $result = (new SubjectChatEmailMatcher)->pair([
            'other-sender' => $this->email('2026-11-30T15:00:01Z', tnUserId: 9002),
            'other-address' => $this->email('2026-11-30T15:00:01Z', to: 'notify-9-9@users.ilovefreegle.org'),
            'no-address-yet' => $this->email('2026-11-30T15:10:01Z', tnUserId: 9003),
        ], [
            $this->record(1, '2026-11-30T15:00:00'),
            $this->record(2, '2026-11-30T15:10:00', tnUserId: 9003, to: null),
        ]);

        $this->assertSame(['no-address-yet' => '2'], $this->pairedIds($result));
    }

    public function test_an_email_with_no_tn_user_id_pairs_on_the_rest(): void
    {
        $result = (new SubjectChatEmailMatcher)->pair(['a' => $this->email('2026-11-30T15:00:01Z', tnUserId: null)], [$this->record(1, '2026-11-30T15:00:00')]);

        $this->assertSame(['a' => '1'], $this->pairedIds($result));
    }

    public function test_subjects_are_compared_with_whitespace_made_alike_and_must_otherwise_agree(): void
    {
        $result = (new SubjectChatEmailMatcher)->pair([
            'spaced' => $this->email('2026-11-30T15:00:01Z', subject: "  Re: OFFER:\tSofa  (Town) "),
            'different' => $this->email('2026-11-30T15:00:01Z', subject: 'Re: OFFER: Chair (Town)'),
        ], [$this->record(1, '2026-11-30T15:00:00')]);

        $this->assertSame(['spaced' => '1'], $this->pairedIds($result));
    }

    public function test_records_too_far_away_in_time_do_not_pair(): void
    {
        $gap = SubjectChatEmailMatcher::MAX_GAP_SECONDS + 1;
        $result = (new SubjectChatEmailMatcher)->pair(
            ['a' => $this->email(gmdate('Y-m-d\TH:i:s\Z', strtotime('2026-11-30T15:00:00Z') + $gap))],
            [$this->record(1, '2026-11-30T15:00:00')],
        );

        $this->assertSame([], $result['pairs']);
    }

    public function test_a_tie_is_left_unpaired_not_guessed(): void
    {
        $result = (new SubjectChatEmailMatcher)->pair(['a' => $this->email('2026-11-30T15:00:05Z')], [
            $this->record(1, '2026-11-30T15:00:00'),
            $this->record(2, '2026-11-30T15:00:10'),
        ]);

        $this->assertSame([], $result['pairs']);
        $this->assertSame(['a'], $result['ambiguous']);
    }

    public function test_a_record_pairs_with_one_email_only(): void
    {
        $result = (new SubjectChatEmailMatcher)->pair([
            'near' => $this->email('2026-11-30T15:00:01Z'),
            'far' => $this->email('2026-11-30T15:00:30Z'),
        ], [$this->record(1, '2026-11-30T15:00:00')]);

        $this->assertSame(['near' => '1'], $this->pairedIds($result));
    }
}
