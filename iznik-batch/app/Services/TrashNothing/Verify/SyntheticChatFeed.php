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
 * What it cannot test is TN: whether its ids, dates and fields really are these. The record's id
 * is the email's X-Trash-Nothing-Log-Id, standing in for TN's chat message id, which the mail
 * does not carry.
 */
final class SyntheticChatFeed
{
    public static function fromEmail(ParsedEmail $email, CarbonImmutable $arrival): ?TnChatMessage
    {
        $logId = trim((string) $email->getHeader(ChatEmailInventory::HEADER_LOG_ID));
        if ($logId === '') {
            return null;
        }

        $fdMsgid = $email->getHeader('x-fd-msgid');

        return TnChatMessage::fromArray([
            'tn_chat_message_id' => $logId,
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

    /** The text part, or the HTML part made text, as createChatMessageFromEmail() reads it. */
    private static function text(ParsedEmail $email): string
    {
        if ($email->textBody !== null) {
            return $email->textBody;
        }

        return $email->htmlBody !== null ? (new \Html2Text\Html2Text($email->htmlBody))->getText() : '';
    }
}
