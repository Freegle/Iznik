<?php

namespace Tests\Unit\Services\TrashNothing;

use App\Services\TrashNothing\Ingestion\TnChatAddress;
use App\Services\TrashNothing\Ingestion\TnChatMessage;
use PHPUnit\Framework\Attributes\DataProvider;
use Tests\TestCase;

/**
 * TnChatAddress reads the address TN mailed as route() reads an envelope-to: section 3.2 of
 * plans/2026-11-12-tn-api-chat-ingestion.md, one case per row of its table.
 */
class TnChatAddressTest extends TestCase
{
    public function test_a_notify_address_is_a_chat_reply_with_its_chat_and_member(): void
    {
        $address = TnChatAddress::read('notify-1234-567@users.ilovefreegle.org', 'Re: OFFER: Sofa (Town)', 999);

        $this->assertSame(TnChatMessage::KIND_CHAT_REPLY, $address->kind);
        $this->assertSame(1234, $address->chatId);
        $this->assertSame(567, $address->chatUserId);
        $this->assertNull($address->recipientId);
    }

    public function test_a_notify_address_with_a_chat_message_id_is_still_a_chat_reply(): void
    {
        $address = TnChatAddress::read('notify-1234-567-89012@users.ilovefreegle.org', null, null);

        $this->assertSame(TnChatMessage::KIND_CHAT_REPLY, $address->kind);
        $this->assertSame(1234, $address->chatId);
    }

    public function test_a_members_address_with_a_post_is_a_post_reply_to_the_uid(): void
    {
        $address = TnChatAddress::read('jane-4321@users.ilovefreegle.org', 'Re: OFFER: Sofa (Town)', 999);

        $this->assertSame(TnChatMessage::KIND_POST_REPLY, $address->kind);
        $this->assertSame(4321, $address->recipientId);
    }

    public function test_a_members_address_without_a_post_is_a_user_message(): void
    {
        $address = TnChatAddress::read('jane-4321@users.ilovefreegle.org', 'Hello', null);

        $this->assertSame(TnChatMessage::KIND_USER_MESSAGE, $address->kind);
        $this->assertSame(4321, $address->recipientId);
    }

    public function test_the_volunteers_address_gives_the_community_and_a_report_is_told_by_its_subject(): void
    {
        $volunteers = TnChatAddress::read('TownFreegle-volunteers@groups.ilovefreegle.org', 'A question', null);
        $report = TnChatAddress::read('TownFreegle-volunteers@groups.ilovefreegle.org', 'Reporting member "x" (#12)', null);

        $this->assertSame(TnChatMessage::KIND_VOLUNTEERS, $volunteers->kind);
        $this->assertSame('TownFreegle', $volunteers->groupName);
        $this->assertSame(TnChatMessage::KIND_REPORT, $report->kind);
        $this->assertSame('TownFreegle', $report->groupName);
    }

    public static function notCarried(): array
    {
        return [
            'no address' => [null, TnChatAddress::NOT_CARRIED_NO_ADDRESS],
            'blank address' => ['  ', TnChatAddress::NOT_CARRIED_NO_ADDRESS],
            'noreply, row 8' => ['noreply@ilovefreegle.org', TnChatAddress::NOT_CARRIED_DIGEST_REPLY],
            'digest off, ends in digits like a member' => ['digestoff-4321-55@users.ilovefreegle.org', TnChatAddress::NOT_CARRIED_SYSTEM],
            'bounce' => ['bounce-4321-1700000000@users.ilovefreegle.org', TnChatAddress::NOT_CARRIED_SYSTEM],
            'replyto, row 7' => ['replyto-999-4321@users.ilovefreegle.org', TnChatAddress::NOT_CARRIED_SYSTEM],
            'subscribe' => ['TownFreegle-subscribe@groups.ilovefreegle.org', TnChatAddress::NOT_CARRIED_SYSTEM],
            'fbl' => ['fbl@users.ilovefreegle.org', TnChatAddress::NOT_CARRIED_SYSTEM],
            'a community' => ['TownFreegle@groups.ilovefreegle.org', TnChatAddress::NOT_CARRIED_GROUP],
            'a community auto address' => ['TownFreegle-auto@groups.ilovefreegle.org', TnChatAddress::NOT_CARRIED_GROUP],
            'another domain' => ['jane-4321@example.com', TnChatAddress::NOT_CARRIED_OTHER],
            'no uid' => ['jane@users.ilovefreegle.org', TnChatAddress::NOT_CARRIED_OTHER],
        ];
    }

    #[DataProvider('notCarried')]
    public function test_an_address_the_feed_does_not_carry_has_no_kind_and_says_why(?string $to, string $why): void
    {
        $address = TnChatAddress::read($to, 'Re: OFFER: Sofa (Town)', 999);

        $this->assertNull($address->kind);
        $this->assertSame($why, $address->notCarried);
        $this->assertSame('not-carried:' . $why, $address->describe());
    }
}
