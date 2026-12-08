<?php

namespace Tests\Unit\Services\TrashNothing;

use App\Services\TrashNothing\Ingestion\TnChatMessage;
use App\Services\TrashNothing\Verify\HeaderChatEmailMatcher;
use Tests\TestCase;

/**
 * The exact join of section 5.2: the feed's id, which TN's chat mail carries in its
 * X-Trash-Nothing-Message-ID header, with the subject match for mail from before it.
 */
class HeaderChatEmailMatcherTest extends TestCase
{
    private const TO = 'notify-1-2@users.ilovefreegle.org';

    private function email(string $at, ?string $tnChatMessageId, string $subject = 'Re: OFFER: Sofa (Town)'): array
    {
        return ['subject' => $subject, 'tn_user_id' => 9001, 'envelope_to' => self::TO, 'timestamp' => $at, 'tn_chat_message_id' => $tnChatMessageId];
    }

    private function record(int $id, string $date, string $subject = 'Re: OFFER: Sofa (Town)'): TnChatMessage
    {
        return TnChatMessage::fromArray([
            'tn_chat_message_id' => $id, 'date' => $date, 'from_tn_user_id' => 9001,
            'subject' => $subject, 'content' => 'x', 'to_email' => self::TO,
        ]);
    }

    private function pairedIds(array $result): array
    {
        $ids = array_map(fn (TnChatMessage $r) => $r->id, $result['pairs']);
        ksort($ids);

        return $ids;
    }

    public function test_the_header_pairs_whatever_the_subject_and_time_say(): void
    {
        $result = (new HeaderChatEmailMatcher)->pair([
            'a' => $this->email('2026-11-30T15:00:00Z', '2'),
        ], [
            $this->record(1, '2026-11-30T15:00:00'),
            // Withheld, and an hour off: the id is all that is compared.
            $this->record(2, '2026-11-30T16:00:00', TnChatMessage::REDACTED),
        ]);

        $this->assertSame(['a' => '2'], $this->pairedIds($result));
        $this->assertSame([], $result['ambiguous']);
    }

    public function test_an_id_the_feed_lacks_is_left_unpaired_and_not_matched_by_subject(): void
    {
        $result = (new HeaderChatEmailMatcher)->pair([
            'a' => $this->email('2026-11-30T15:00:00Z', '7'),
        ], [
            $this->record(1, '2026-11-30T15:00:00'),
        ]);

        $this->assertSame([], $result['pairs']);
    }

    public function test_mail_without_the_header_falls_back_to_the_subject_over_the_records_left(): void
    {
        $result = (new HeaderChatEmailMatcher)->pair([
            'keyed' => $this->email('2026-11-30T15:00:00Z', '1'),
            'old' => $this->email('2026-11-30T15:00:01Z', null),
        ], [
            // The nearer by time is taken by the header, so the subject match gets the other.
            $this->record(1, '2026-11-30T15:00:01'),
            $this->record(2, '2026-11-30T15:00:05'),
        ]);

        $this->assertSame(['keyed' => '1', 'old' => '2'], $this->pairedIds($result));
    }
}
