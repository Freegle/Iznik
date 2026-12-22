<?php

namespace Tests\Unit\Services\TrashNothing;

use App\Services\Mail\Incoming\MailParserService;
use App\Services\TrashNothing\Ingestion\TnChatMessage;
use App\Services\TrashNothing\Verify\SyntheticChatFeed;
use Carbon\CarbonImmutable;
use Tests\TestCase;

/**
 * The record TN's chat feed should give for a TN member's chat email, built from the email, for
 * tn:chat-parity-check --feed=email.
 */
class SyntheticChatFeedTest extends TestCase
{
    private function record(string $envelopeTo, array $headers = [], string $subject = 'Re: OFFER: Bookcase (Town)'): ?TnChatMessage
    {
        $lines = [
            'From: Member Name <member-g1@user.trashnothing.com>',
            'To: ' . $envelopeTo,
            'Subject: ' . $subject,
            'Message-ID: <x@m2.trashnothing.com>',
            'Date: Tue, 17 Nov 2026 10:30:00 +0000',
        ];
        foreach ($headers as $k => $v) {
            $lines[] = "$k: $v";
        }
        $email = app(MailParserService::class)->parse(implode("\r\n", $lines) . "\r\n\r\nHello there.\r\n", 'member-g1@user.trashnothing.com', $envelopeTo);
        return SyntheticChatFeed::fromEmail($email, CarbonImmutable::parse('2026-11-17 10:31:00', 'UTC'));
    }

    public function test_a_chat_reply_is_in_tns_shape_with_the_address_it_was_mailed_to(): void
    {
        $to = 'notify-123-456@' . config('freegle.mail.user_domain');
        $r = $this->record($to, [
            'X-Trash-Nothing-Log-Id' => 'log-1', 'X-Trash-Nothing-User-Id' => '987654', 'X-FD-MsgId' => '555',
        ]);

        $this->assertSame('log-1', $r->id);
        $this->assertSame('chat_reply', $r->kind);
        $this->assertSame($to, $r->toEmail);
        $this->assertSame(123, $r->address->chatId);
        $this->assertSame(456, $r->fdUserId);
        $this->assertSame(987654, $r->tnUserId);
        $this->assertSame(555, $r->fdMsgid);
        $this->assertSame('2026-11-17T10:30:00', $r->date);
        $this->assertSame('Member Name', $r->tnUsername);
        $this->assertSame('Hello there.', trim($r->text));
    }

    public function test_a_direct_message_reads_the_recipient_and_a_volunteers_message_the_community_from_the_address(): void
    {
        $direct = $this->record('poster-789@' . config('freegle.mail.user_domain'), ['X-Trash-Nothing-Log-Id' => 'log-2', 'X-FD-MsgId' => '42']);
        $this->assertSame('post_reply', $direct->kind);
        $this->assertSame(789, $direct->address->recipientId);
        $this->assertSame(42, $direct->fdMsgid);

        $group = $this->createTestPartnerArea();
        $vol = $this->record($group->nameshort . '-volunteers@' . config('freegle.mail.group_domain'), ['X-Trash-Nothing-Log-Id' => 'log-3'], 'A question');
        $this->assertSame('volunteers', $vol->kind);
        $this->assertSame($group->nameshort, $vol->address->groupName);
    }

    public function test_mail_without_a_log_id_gives_no_record(): void
    {
        $this->assertNull($this->record('notify-1-2@' . config('freegle.mail.user_domain')));
    }

    public function test_the_feeds_id_in_the_header_is_the_records_id(): void
    {
        $r = $this->record('notify-1-2@' . config('freegle.mail.user_domain'), ['X-Trash-Nothing-Log-Id' => 'log-1', 'X-trash-nothing-Message-ID' => '58600001']);

        $this->assertSame('58600001', $r->id);
    }

    public function test_a_withheld_record_takes_the_subject_and_text_of_its_own_email_only(): void
    {
        $to = 'notify-1-2@' . config('freegle.mail.user_domain');
        $fromEmail = $this->record($to, ['X-trash-nothing-Message-ID' => '58600001']);
        $withheld = fn (string $id) => TnChatMessage::fromArray([
            'tn_chat_message_id' => $id, 'from_tn_user_id' => 1, 'to_email' => $to,
            'subject' => TnChatMessage::REDACTED, 'content' => TnChatMessage::REDACTED,
            'photos' => ['https://trashnothing.com/img/2026-12-09/AbCdEfG-hIjKlMn-sofa.1200x785.jpg'],
        ]);
        $given = TnChatMessage::fromArray(['tn_chat_message_id' => '58600003', 'subject' => 'Re: x', 'content' => 'Sent as is.', 'to_email' => $to]);

        [$records, $filled] = SyntheticChatFeed::fillWithheld(
            [$withheld('58600001'), $withheld('58600002'), $given],
            ['log-1' => ['tn_chat_message_id' => '58600001', 'record' => $fromEmail]],
        );

        $this->assertSame(1, $filled);
        $this->assertSame('Re: OFFER: Bookcase (Town)', $records[0]->subject);
        $this->assertSame('Hello there.', trim($records[0]->body()), 'The email\'s text has the photo links already.');
        $this->assertSame('chat_reply', $records[0]->kind);
        $this->assertTrue($records[1]->isRedacted(), 'No email in the window names it, so it keeps the marker.');
        $this->assertSame($given, $records[2]);
    }
}
