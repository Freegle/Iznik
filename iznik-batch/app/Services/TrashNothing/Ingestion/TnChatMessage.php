<?php

namespace App\Services\TrashNothing\Ingestion;

/**
 * One record of TrashNothing's chat-messages feed (GET /fd/api/chat-messages): a message a TN
 * member sent to Freegle, which TN also emails to us until the cutover. The fields are TN's, as
 * section 7.1 of plans/2026-11-12-tn-api-chat-ingestion.md lists them.
 *
 * TN keeps no kinds and no Freegle chat or community ids. They come from the address TN mailed,
 * `to_email`, read by TnChatAddress as the email path reads an envelope-to (plan 3.2). A record
 * without one has no kind.
 *
 * A record is private conversation, so nothing here is ever logged whole.
 */
final class TnChatMessage
{
    /** A reply in an existing chat: the email went to our notify- address (row 1). */
    public const KIND_CHAT_REPLY = 'chat_reply';

    /** A first reply to a Freegle member's post (row 2). */
    public const KIND_POST_REPLY = 'post_reply';

    /** A message to a Freegle member not about a post (row 3). */
    public const KIND_USER_MESSAGE = 'user_message';

    /** A message to a community's volunteers (row 4). */
    public const KIND_VOLUNTEERS = 'volunteers';

    /** A report of a member or a post, to a community's volunteers (row 5). */
    public const KIND_REPORT = 'report';

    public const KINDS = [
        self::KIND_CHAT_REPLY,
        self::KIND_POST_REPLY,
        self::KIND_USER_MESSAGE,
        self::KIND_VOLUNTEERS,
        self::KIND_REPORT,
    ];

    /**
     * What TN puts in place of the subject and the text when it withholds them from our key (seen on
     * the live feed, December 2026). A record carrying it has nothing to write.
     */
    public const REDACTED = '[redacted-for-privacy]';

    /** What the address TN mailed says: the kind, and the chat, recipient or community. */
    public readonly TnChatAddress $address;

    /** A KIND_* value, or null when the address is missing or not one the feed carries. */
    public readonly ?string $kind;

    /**
     * @param  list<string>  $photos
     */
    public function __construct(
        // TN's id for the message, tn_chat_message_id.
        public readonly string $id,
        // When TN sent it to Freegle. Stored as chat_messages_tn.tndate, never as the message's date.
        public readonly ?string $date,
        public readonly int $tnUserId,
        // Our id for the sender, when TN has it. Null once they remove their TN account.
        public readonly ?int $fdUserId,
        // The sender's TN username: the From name the spam check reads. Null once they remove their account.
        public readonly ?string $tnUsername,
        // The Freegle member written to, as TN knows them: a check on what the address gives.
        public readonly ?int $toFdUserId,
        public readonly ?string $subject,
        public readonly string $text,
        // The addresses of the photos sent with it, which need no login. TN leaves them out of the
        // text; body() puts them in it. Null or empty, as on a record TN withheld the text of, is none.
        public readonly array $photos,
        // The Freegle post, as X-FD-MsgId names it today.
        public readonly ?int $fdMsgid,
        // The address TN mailed. About one record a day has none.
        public readonly ?string $toEmail,
    ) {
        $this->address = TnChatAddress::read($toEmail, $subject, $fdMsgid);
        $this->kind = $this->address->kind;
    }

    /**
     * @throws \InvalidArgumentException  for a record with no id, which cannot be made idempotent
     */
    public static function fromArray(array $r): self
    {
        $id = trim((string) ($r['tn_chat_message_id'] ?? ''));
        if ($id === '') {
            throw new \InvalidArgumentException('TN chat message record has no tn_chat_message_id');
        }

        return new self(
            id: $id,
            date: self::str($r['date'] ?? null),
            tnUserId: (int) ($r['from_tn_user_id'] ?? 0),
            fdUserId: self::int($r['from_fd_user_id'] ?? null),
            tnUsername: self::str($r['from_tn_username'] ?? null),
            toFdUserId: self::int($r['to_fd_user_id'] ?? null),
            subject: self::str($r['subject'] ?? null),
            text: (string) ($r['content'] ?? ''),
            photos: is_array($r['photos'] ?? null)
                ? array_values(array_filter($r['photos'], fn ($url) => is_string($url) && trim($url) !== ''))
                : [],
            fdMsgid: self::int($r['fd_message_id'] ?? null),
            toEmail: self::str($r['to_email'] ?? null),
        );
    }

    /**
     * How many of these records TN withheld the text or subject of. The parity check takes both from
     * the record's email (SyntheticChatFeed::fillWithheld) to compare the rest.
     *
     * @param  list<self>  $records
     */
    public static function redactedCount(array $records): int
    {
        return count(array_filter($records, fn (self $r) => $r->isRedacted()));
    }

    /**
     * The text as TN's email gives it: what the member wrote, then a link to each photo. The email
     * path stores a photo as the link TN puts in the text (plan, Q9), and so does this one.
     */
    public function body(): string
    {
        if ($this->photos === []) {
            return $this->text;
        }

        $links = implode("\n", $this->photos);

        return trim($this->text) === '' ? $links : rtrim($this->text) . "\n\n" . $links;
    }

    /**
     * The same record with its email's subject and text, and the address read again with the subject.
     * No photos, because the email's text already has the links to them.
     */
    public function withSubjectAndText(?string $subject, string $text): self
    {
        return new self($this->id, $this->date, $this->tnUserId, $this->fdUserId, $this->tnUsername, $this->toFdUserId,
            $subject, $text, [], $this->fdMsgid, $this->toEmail);
    }

    /**
     * Whether the sender has removed their TN account: TN then has neither their username nor our id
     * for them (Andrew, 9 December 2026). A member TN merely has no Freegle id for keeps a username.
     */
    public function senderLeftTn(): bool
    {
        return $this->fdUserId === null && $this->tnUsername === null;
    }

    /** Whether TN withheld the text or the subject: either is the marker and nothing else. */
    public function isRedacted(): bool
    {
        return trim($this->text) === self::REDACTED || trim((string) $this->subject) === self::REDACTED;
    }

    /**
     * Sort key: TN serves a window newest first, and it is written in (date, id) order (3.6). TN's
     * ids are numbers, so they are padded to sort as numbers.
     */
    public function sortKey(): string
    {
        return ($this->date !== null ? gmdate('Y-m-d\TH:i:s', strtotime($this->date) ?: 0) : '')
            . '|' . str_pad($this->id, 20, '0', STR_PAD_LEFT);
    }

    private static function int(mixed $v): ?int
    {
        return $v === null || $v === '' || (int) $v === 0 ? null : (int) $v;
    }

    private static function str(mixed $v): ?string
    {
        return $v === null || $v === '' ? null : (string) $v;
    }
}
