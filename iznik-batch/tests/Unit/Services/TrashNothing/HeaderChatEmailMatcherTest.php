<?php

namespace Tests\Unit\Services\TrashNothing;

use App\Services\TrashNothing\Ingestion\TnChatMessage;
use App\Services\TrashNothing\Verify\HeaderChatEmailMatcher;
use Tests\TestCase;

/**
 * The join of section 5.2: the feed's id, which TN's chat mail carries in its
 * X-Trash-Nothing-Message-ID header.
 */
class HeaderChatEmailMatcherTest extends TestCase
{
    private function email(string $tnChatMessageId): array
    {
        return ['tn_chat_message_id' => $tnChatMessageId];
    }

    private function record(int $id, string $subject = 'Re: OFFER: Sofa (Town)'): TnChatMessage
    {
        return TnChatMessage::fromArray([
            'tn_chat_message_id' => $id, 'date' => '2026-11-30T15:00:00', 'from_tn_user_id' => 9001,
            'subject' => $subject, 'content' => 'x', 'to_email' => 'notify-1-2@users.ilovefreegle.org',
        ]);
    }

    /** @param array<string, TnChatMessage> $pairs */
    private function pairedIds(array $pairs): array
    {
        $ids = array_map(fn (TnChatMessage $r) => $r->id, $pairs);
        ksort($ids);

        return $ids;
    }

    public function test_the_header_pairs_a_record_tn_withheld(): void
    {
        $result = (new HeaderChatEmailMatcher)->pair([
            'a' => $this->email('2'),
        ], [
            $this->record(1),
            $this->record(2, TnChatMessage::REDACTED),
        ]);

        $this->assertSame(['a' => '2'], $this->pairedIds($result));
    }

    public function test_an_id_the_feed_lacks_is_left_unpaired(): void
    {
        $result = (new HeaderChatEmailMatcher)->pair([
            'a' => $this->email('7'),
        ], [
            $this->record(1),
        ]);

        $this->assertSame([], $result);
    }

    public function test_a_record_pairs_with_one_email_only(): void
    {
        $result = (new HeaderChatEmailMatcher)->pair([
            'a' => $this->email('1'),
            'b' => $this->email('1'),
        ], [
            $this->record(1),
        ]);

        $this->assertSame(['a' => '1'], $this->pairedIds($result));
    }
}
