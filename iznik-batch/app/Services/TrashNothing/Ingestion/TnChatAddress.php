<?php

namespace App\Services\TrashNothing\Ingestion;

use App\Services\Mail\Incoming\MailParserService;
use App\Services\TrashNothing\Verify\TnEmailRoutingGate;

/**
 * What the address TN mailed says about a chat-messages record: which row of section 1 of
 * plans/2026-11-12-tn-api-chat-ingestion.md it is, and the chat, recipient or community it goes
 * to. TN keeps no kinds and no Freegle chat or community ids, so the feed gives the address
 * (`to_email`) and this reads it as route() reads an email's envelope-to (plan 3.2).
 *
 * The address is parsed by MailParserService itself, so the chat id, the community and the
 * volunteers suffix come out exactly as the email path sees them, and the phases are taken in
 * route()'s order. Only the tests on the address are made here: bounces, read receipts and
 * auto-replies are about mail, and the ingestion service deals with the one that can reach it,
 * an automated response.
 *
 * The address says where a message goes, never who sent it: the sender is decided by TN user id.
 */
final class TnChatAddress
{
    /** No address: TN has not sent to_email, so neither the kind nor the target can be known. */
    public const NOT_CARRIED_NO_ADDRESS = 'no-address';

    /** A command or system address route() handles in Phase 1 or by prefix. */
    public const NOT_CARRIED_SYSTEM = 'system-address';

    /** noreply@, which the email path answers with its "we can't tell which post" reply (row 8). */
    public const NOT_CARRIED_DIGEST_REPLY = 'digest-reply';

    /** A community's own address or its -auto@ one: group mail, not chat. */
    public const NOT_CARRIED_GROUP = 'group-address';

    /** Nothing route() would hand to one of the chat handlers. */
    public const NOT_CARRIED_OTHER = 'other-address';

    private function __construct(
        // A TnChatMessage::KIND_* value, or null when the address is not one the feed carries.
        public readonly ?string $kind,
        // Why kind is null: a NOT_CARRIED_* value.
        public readonly ?string $notCarried = null,
        // Row 1: the chat and the member the notify address names.
        public readonly ?int $chatId = null,
        public readonly ?int $chatUserId = null,
        // Rows 2 and 3: the member whose address it is, from the uid in it.
        public readonly ?int $recipientId = null,
        // Rows 4 and 5: the community's nameshort.
        public readonly ?string $groupName = null,
    ) {}

    /**
     * @param  ?string  $toEmail  The address TN mailed
     * @param  ?string  $subject  Tells a report from other mail to the volunteers
     * @param  ?int  $fdMsgid  Tells a first reply to a post from other direct mail
     */
    public static function read(?string $toEmail, ?string $subject, ?int $fdMsgid): self
    {
        $toEmail = trim((string) $toEmail);
        if ($toEmail === '') {
            return new self(null, self::NOT_CARRIED_NO_ADDRESS);
        }

        $email = app(MailParserService::class)->parse("Subject: \r\n\r\n", '', $toEmail);
        $localPart = strtolower(explode('@', $toEmail)[0] ?? '');

        // Phase 1, system addresses, and the command addresses claimed by prefix in Phases 2 and 3.
        if ($localPart === 'fbl' || $email->isSubscribeCommand() || $email->isUnsubscribeCommand()) {
            return new self(null, self::NOT_CARRIED_SYSTEM);
        }
        foreach (TnEmailRoutingGate::COMMAND_PREFIXES as $prefix) {
            if ($prefix !== 'notify-' && str_starts_with($localPart, $prefix)) {
                return new self(null, self::NOT_CARRIED_SYSTEM);
            }
        }

        // Phase 2, a reply in a chat (row 1).
        if ($email->isChatNotificationReply()) {
            return new self(TnChatMessage::KIND_CHAT_REPLY, chatId: $email->chatId, chatUserId: $email->chatUserId);
        }

        // Phase 3c, a reply to our noreply@ address (row 8).
        if ($email->isDigestReply()) {
            return new self(null, self::NOT_CARRIED_DIGEST_REPLY);
        }

        // Phase 4, to a community's volunteers (rows 4 and 5), told apart as handleVolunteersMessage does.
        if ($email->isToVolunteers) {
            return new self(
                str_starts_with($subject ?? '', 'Reporting ') ? TnChatMessage::KIND_REPORT : TnChatMessage::KIND_VOLUNTEERS,
                groupName: $email->targetGroupName,
            );
        }

        // Phase 5, group mail.
        if ($email->isToAuto || $email->targetGroupName !== null) {
            return new self(null, self::NOT_CARRIED_GROUP);
        }

        // Phase 6, direct mail to a member's address on our user domain (rows 2 and 3).
        $userDomain = preg_quote((string) config('freegle.mail.user_domain', 'users.ilovefreegle.org'), '/');
        if (! preg_match('/-\d+@' . $userDomain . '$/i', $toEmail)) {
            return new self(null, self::NOT_CARRIED_OTHER);
        }

        return new self(
            $fdMsgid !== null ? TnChatMessage::KIND_POST_REPLY : TnChatMessage::KIND_USER_MESSAGE,
            recipientId: self::uid($toEmail),
        );
    }

    /** The uid in a member's address, as IncomingMailService::findUserByEmail() reads it. */
    private static function uid(string $address): ?int
    {
        $userDomain = config('freegle.mail.user_domain', 'users.ilovefreegle.org');

        return preg_match('/.*\-(\d+)@' . preg_quote($userDomain, '/') . '$/', $address, $m) ? (int) $m[1] : null;
    }

    /** For the parity check and the trace: what kind of address it was, never the address. */
    public function describe(): string
    {
        return $this->kind ?? ('not-carried:' . $this->notCarried);
    }
}
