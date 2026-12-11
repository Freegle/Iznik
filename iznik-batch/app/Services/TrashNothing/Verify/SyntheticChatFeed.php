<?php

namespace App\Services\TrashNothing\Verify;

use App\Services\Mail\Incoming\ParsedEmail;
use App\Services\TrashNothing\Ingestion\TnChatMessage;
use Carbon\CarbonImmutable;

/**
 * The record TN's chat-messages feed should give for a TN member's chat email, built from the
 * email itself in TN's shape (section 7.1 of plans/2026-11-12-tn-api-chat-ingestion.md). For
 * tn:chat-parity-check --feed=email, which tests everything on our side against real mail, the
 * reading of the address included, on the assumption that the feed says what the mail says.
 *
 * What it cannot test is TN: whether its dates and fields really are these. The record's id is
 * the feed's, from the X-Trash-Nothing-Message-ID header TN's chat mail carries from December 2026;
 * older mail has only X-Trash-Nothing-Log-Id, which stands in for it.
 */
final class SyntheticChatFeed
{
    public static function fromEmail(ParsedEmail $email, CarbonImmutable $arrival): ?TnChatMessage
    {
        $id = ChatEmailInventory::tnChatMessageId($email) ?? trim((string) $email->getHeader(ChatEmailInventory::HEADER_LOG_ID));
        if ($id === '') {
            return null;
        }

        $fdMsgid = $email->getHeader('x-fd-msgid');

        return TnChatMessage::fromArray([
            'tn_chat_message_id' => $id,
            // When TN sent it, as near as the mail says: its Date, else when it arrived.
            'date' => ($email->date?->copy() ?? $arrival)->utc()->format('Y-m-d\TH:i:s'),
            'from_tn_user_id' => $email->getTrashNothingUserId() ?? 0,
            // TN knows our id for the member it replied as when our notify address names it.
            'from_fd_user_id' => $email->chatUserId,
            'from_tn_username' => $email->fromName,
            'subject' => $email->subject,
            'content' => self::text($email),
            'photos' => null,
            'fd_message_id' => $fdMsgid !== null && ctype_digit(trim($fdMsgid)) ? (int) $fdMsgid : null,
            'to_email' => $email->envelopeTo,
        ]);
    }

    /**
     * TN withholds the subject and text of real members' chat from our key (December 2026). For the
     * parity check on TN's feed, each such record takes them from its own email, found by the feed's
     * id in the mail's header, so everything else in the record is still compared with what the email
     * path did. The text is then the email's and not TN's, which only a test account's records show.
     * A record whose email has no header, or is not in the window, keeps the marker.
     *
     * @param  list<TnChatMessage>  $records
     * @param  array<string, array>  $entries  ChatEmailInventory entries built with their records
     * @return array{0: list<TnChatMessage>, 1: int}  The records, and how many took the email's text
     */
    public static function fillWithheld(array $records, array $entries): array
    {
        $fromEmail = [];
        foreach ($entries as $entry) {
            if (($entry['tn_chat_message_id'] ?? null) !== null && ($entry['record'] ?? null) instanceof TnChatMessage) {
                $fromEmail[(string) $entry['tn_chat_message_id']] = $entry['record'];
            }
        }

        $filled = 0;
        foreach ($records as $i => $record) {
            $email = $fromEmail[$record->id] ?? null;
            if ($record->isRedacted() && $email !== null) {
                $records[$i] = $record->withSubjectAndText($email->subject, $email->text);
                $filled++;
            }
        }

        return [$records, $filled];
    }

    /** The text part, or the HTML part made text, as createChatMessageFromEmail() reads it. */
    private static function text(ParsedEmail $email): string
    {
        if ($email->textBody !== null) {
            return $email->textBody;
        }

        return $email->htmlBody !== null ? (new \Html2Text\Html2Text($email->htmlBody))->getText() : '';
    }
}
