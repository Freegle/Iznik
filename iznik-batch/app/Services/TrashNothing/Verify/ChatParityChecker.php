<?php

namespace App\Services\TrashNothing\Verify;

use App\Models\ChatMessage;
use App\Models\ChatMessageTn;
use App\Models\ChatRoom;
use App\Services\Mail\Incoming\RoutingResult;
use App\Services\TrashNothing\Ingestion\ChatIngestPlan;
use App\Services\TrashNothing\Ingestion\ChatMessageIngestionService;
use App\Services\TrashNothing\Ingestion\TnChatMessage;
use Carbon\CarbonImmutable;

/**
 * Compares what the email path made of TN's chat mail with what the API path would make of the
 * feed records for the same messages, joined by HeaderChatEmailMatcher (plan 5.2). The layers of
 * plans/2026-11-12-tn-api-chat-ingestion.md, 5.3:
 *
 *   1. coverage: every email has a record (fails);
 *   2. extras: records with no email, by kind (reported);
 *   3. outcome: both made a message, or neither did (fails), apart from what 3.1 explains;
 *   4. content: where both made one, the same chat, sender, type, post, text and hold (fails).
 *
 * On the database side, given the email path's drops from Loki, layer 3 also compares drops as
 * counts per reason with the API path's for the records that have no email (fails).
 *
 * Layer 5, the Loki entries, is not compared here yet.
 *
 * Reports ids, kinds, reasons and field names, never text.
 */
class ChatParityChecker
{
    /** Skips only the API path makes, by rules it follows on purpose (plan 3.1). */
    private const EXPLAINED_SKIPS = [
        ChatMessageIngestionService::REASON_SENDER_UNKNOWN,
        ChatMessageIngestionService::REASON_SENDER_NOT_IN_CHAT,
        ChatMessageIngestionService::REASON_SENDER_LOOKUP_FAILED,
        ChatMessageIngestionService::REASON_SENDER_LOOKUP_KEY_REJECTED,
    ];

    /** Reasons only the API path gives, so the email path's count of them is always none. */
    private const API_ONLY_REASONS = [
        ChatMessageIngestionService::REASON_SENDER_UNKNOWN,
        ChatMessageIngestionService::REASON_SENDER_NOT_IN_CHAT,
        ChatMessageIngestionService::REASON_SENDER_LOOKUP_FAILED,
        ChatMessageIngestionService::REASON_SENDER_LOOKUP_KEY_REJECTED,
        ChatMessageIngestionService::REASON_NO_ADDRESS,
        ChatMessageIngestionService::REASON_ADDRESS_NOT_CARRIED,
        ChatMessageIngestionService::REASON_REDACTED,
        ChatMessageIngestionService::REASON_DUPLICATE,
    ];

    /**
     * Drops of mail the routing gate leaves to the email path whatever the cutover (plan 4.3), so
     * TN's feed need not carry it, and a count that differs is not a difference between the paths.
     */
    private const LEFT_TO_EMAIL_REASONS = [
        ChatMessageIngestionService::REASON_AUTO_REPLY_TO_CHAT,
        ChatMessageIngestionService::REASON_AUTO_REPLY,
        ChatMessageIngestionService::REASON_AUTO_REPLY_LEFT_TO_EMAIL,
    ];

    /**
     * Hold reasons chats:process-incoming writes (ChatProcessService). Processing can add a hold to
     * a message the email path wrote unheld, never clear one, so an email-side hold with one of
     * these and no API-side hold may be processing's own.
     */
    private const PROCESSING_REASONS = [
        'Spam', 'Last', 'WorryWord', 'Money', 'Link', 'URL on DBL', 'Email', 'Language',
        'Referenced known spammer', 'Greetings spam',
    ];

    public function __construct(private readonly ChatMessageIngestionService $ingestion) {}

    /**
     * @param  array<string, array>  $emails  From ChatEmailInventory, keyed by the email's own id.
     * @param  list<TnChatMessage>  $records  The feed over a window a little wider than the emails'.
     * @param  array{0: string, 1: string}  $window  The emails' window, for which records count as extras.
     * @param  array<string, int>|null  $emailDrops  The email path's drops in the window by reason, from
     *                                               Loki (ChatEmailDrops), when the emails cannot show
     *                                               them: the database side keeps only mail that made a
     *                                               message. Null compares no drops.
     */
    public function check(array $emails, array $records, array $window, ?array $emailDrops = null): ChatParityReport
    {
        $report = new ChatParityReport;
        $pairs = (new HeaderChatEmailMatcher)->pair($emails, $records);
        $unpaired = [];
        foreach ($records as $record) {
            $unpaired[$record->id] = $record;
        }

        foreach ($emails as $logId => $email) {
            $logId = (string) $logId;
            $report->count('email', $email['kind']);
            $record = $pairs[$logId] ?? null;

            if ($record === null) {
                $report->fail('coverage', ['log_id' => $logId, 'kind' => $email['kind'], 'email_outcome' => $email['outcome'], 'why' => 'no-record']);
                continue;
            }

            unset($unpaired[$record->id]);
            $this->compare($report, $logId, $email, $record);
        }

        [$from, $to] = [strtotime($window[0]), strtotime($window[1])];
        $apiDrops = [];
        foreach ($unpaired as $record) {
            $date = $record->date !== null ? strtotime($record->date) : null;
            if ($date !== null && ($date < $from || $date > $to)) {
                continue;
            }

            if ($emailDrops !== null) {
                $plan = $this->ingestion->plan($record);
                if (!$plan->writes() && $plan->reason() !== null) {
                    $apiDrops[$plan->reason()] = ($apiDrops[$plan->reason()] ?? 0) + 1;
                }
            }

            $report->count('extra', $record->address->describe());
            $extra = ['tn_message_id' => $record->id, 'kind' => $record->address->describe()];
            // Anything between two TN members should never be in the feed.
            if ($this->isBetweenTnMembers($record)) {
                $report->fail('extras', $extra + ['why' => 'between-tn-members']);
            } else {
                $report->note('extras', $extra);
            }
        }

        if ($emailDrops !== null) {
            $this->compareDrops($report, $emailDrops, $apiDrops);
        }

        return $report;
    }

    /**
     * Layer 3 for mail the email path dropped, as counts per reason: a dropped mail left no row to
     * pair a record with, so on the database side the records it would have paired with are among
     * those with no email (plan 5.6). The API path's reasons are the email path's own strings, so
     * the counts compare directly.
     *
     * @param  array<string, int>  $emailDrops
     * @param  array<string, int>  $apiDrops  For the records in the window with no email.
     */
    private function compareDrops(ChatParityReport $report, array $emailDrops, array $apiDrops): void
    {
        $reasons = array_unique(array_merge(array_keys($emailDrops), array_keys($apiDrops)));
        sort($reasons);

        foreach ($reasons as $reason) {
            $row = ['reason' => $reason, 'email' => $emailDrops[$reason] ?? 0, 'api' => $apiDrops[$reason] ?? 0];

            if (in_array($reason, self::API_ONLY_REASONS, true)) {
                $report->note('drops_explained', $row + ['why' => 'api-only']);
            } elseif (in_array($reason, self::LEFT_TO_EMAIL_REASONS, true)) {
                $report->note('drops_explained', $row + ['why' => 'left-to-email']);
            } elseif ($row['email'] === $row['api']) {
                $report->note('drops_agree', $row);
            } else {
                $report->fail('drops', $row);
            }
        }
    }

    private function compare(ChatParityReport $report, string $logId, array $email, TnChatMessage $record): void
    {
        $row = $email['chat_message'];
        $emailWrote = $row !== null
            || in_array($email['outcome'], [RoutingResult::TO_USER->value, RoutingResult::TO_VOLUNTEERS->value], true);

        // As things stood when the email path wrote its copy: before it, in the same chat.
        $plan = $this->ingestion->plan($record, $row['id'] ?? null);

        // Another mail had this one's Message-ID, so the email path linked both chat messages to the
        // one raw copy. Compare with the one whose text this record's is, if any is.
        $linked = $email['linked'] ?? [];
        if (count($linked) > 1) {
            $hash = ChatIngestPlan::textHash($plan->text);
            foreach ($linked as $candidate) {
                if (ChatIngestPlan::textHash($candidate['message']) === $hash && $candidate['id'] !== $row['id']) {
                    $row = $candidate;
                    $plan = $this->ingestion->plan($record, $row['id']);
                    break;
                }
            }
            $report->note('shared_message_id', ['log_id' => $logId, 'tn_message_id' => $record->id, 'kind' => $record->kind,
                'chat_message_ids' => array_column($linked, 'id'), 'compared_with' => $row['id']]);
        }

        // The email path stores the raw copy straight after the chat message, so a chat message
        // written well after the mail arrived came from a later mail with the same Message-ID, linked
        // to this copy. This mail's own chat message is no longer linked to it (deleted since), so
        // there is nothing of this mail's to compare with.
        if ($row !== null && $this->writtenAfterArrival($row, $email)) {
            $report->note('unverifiable', ['log_id' => $logId, 'tn_message_id' => $record->id, 'kind' => $record->kind,
                'chat_message_id' => $row['id'], 'why' => 'linked-chat-message-is-a-later-mails',
                'mail_arrived' => $email['timestamp'], 'chat_message_written' => $row['date']->format('Y-m-d\TH:i:s\Z')]);

            return;
        }
        $apiRow = $this->writtenRow($plan);
        if ($plan->result === ChatIngestPlan::RESULT_DUPLICATE && $apiRow === null) {
            $report->note('unverifiable', ['log_id' => $logId, 'tn_message_id' => $record->id, 'kind' => $record->kind, 'why' => 'api-row-gone']);

            return;
        }
        $apiWrites = $plan->writes() || $apiRow !== null;
        $ids = ['log_id' => $logId, 'tn_message_id' => $record->id, 'kind' => $record->kind, 'chat_message_id' => $row['id'] ?? null];
        $this->noteRecipientDisagreement($report, $ids, $record, $plan);

        // No account held the sender's TN id, so TN was asked: how many accounts the API path would
        // make, how many members TN does not know, and how often TN could not be asked.
        if (isset($plan->context['tn_lookup'])) {
            $report->note('sender_lookup', $ids + ['tn_user_id' => $record->tnUserId, 'tn_lookup' => $plan->context['tn_lookup']]);
        }

        if ($emailWrote !== $apiWrites) {
            if ($emailWrote && in_array($plan->reason(), self::EXPLAINED_SKIPS, true)) {
                $report->note('explained', $ids + ['reason' => $plan->reason()]);
            } else {
                $report->fail('outcome', $ids + [
                    'email' => $emailWrote ? 'wrote' : ($email['outcome'] ?? 'unknown'),
                    'api' => $apiWrites ? 'writes' : $plan->reason(),
                ]);
            }

            return;
        }

        if (!$emailWrote) {
            $report->count('agree', $record->kind);

            return;
        }

        if ($row === null) {
            // The email path wrote a message whose copy has gone (purged after two days).
            $report->note('unverifiable', $ids + ['why' => 'email-row-gone']);

            return;
        }

        $api = $apiRow ?? $plan->comparable();
        $apiText = $apiRow['text'] ?? $plan->text;
        $differences = $this->differences($row, $api, $plan);

        // The email path tied a message that names no post to one by its subject, which the API path
        // does not do (plan 3.2). So there it is about that post, and here it has the subject in front.
        if ($record->kind === TnChatMessage::KIND_USER_MESSAGE && $api['type'] === ChatMessage::TYPE_DEFAULT
            && $row['type'] === ChatMessage::TYPE_INTERESTED && $row['refmsgid'] !== null) {
            $differences = array_diff($differences, ['type', 'refmsgid']);
            $apiText = $this->withoutSubject($apiText, $record->subject);
            if (ChatIngestPlan::textHash($apiText) === ChatIngestPlan::textHash($row['message'])) {
                $differences = array_diff($differences, ['text']);
            }
            $report->note('explained', $ids + ['reason' => 'post-found-by-subject', 'refmsgid' => $row['refmsgid']]);
        }

        $textDiff = array_search('text', $differences, true);
        if ($textDiff !== false && $this->differsOnlyInPhotoLinks($row['message'], $apiText, $record->photos)) {
            unset($differences[$textDiff]);
            $report->note('photo_links', $ids);
        } elseif ($textDiff !== false && $this->emailHasExtraText($row['message'], $apiText)) {
            unset($differences[$textDiff]);
            $report->note('email_extra_text', $ids);
        }

        // The email path found the sender by address and the API path by TN id, and the TN id is
        // on the account the API path chose (plan 3.1). The chat follows the sender, so it differs
        // too. Reported apart: each is a message the email path filed on the wrong account.
        // No account held the TN id, so the API path makes one from TN's answer, where the email path
        // filed it on the account its address found. A dry run's account has no id yet.
        if (in_array('sender_id', $differences, true)
            && in_array($plan->context['tn_lookup'] ?? null, [ChatMessageIngestionService::LOOKUP_WOULD_CREATE, ChatMessageIngestionService::LOOKUP_CREATED], true)) {
            $differences = array_values(array_diff($differences, ['sender_id', 'chat_id']));
            $report->note('explained', $ids + [
                'reason' => 'sender-account-made-from-tn',
                'email_sender' => $row['sender_id'],
                'api_sender' => $api['sender_id'],
            ]);
        } elseif (in_array('sender_id', $differences, true) && $this->senderIsTheTnIdHolder($row, $api, $record)) {
            $differences = array_values(array_diff($differences, ['sender_id', 'chat_id']));
            $report->note('explained', $ids + [
                'reason' => 'tn-id-on-another-account',
                'email_sender' => $row['sender_id'],
                'api_sender' => $api['sender_id'],
            ]);
        }

        $differences = $this->explainChangesSince($report, $ids, $differences, $row, $api);

        if ($differences === []) {
            $report->count('agree', $record->kind);
        } else {
            $report->fail('content', $ids + ['fields' => array_values($differences)]
                + $this->detail($differences, $row, $api, $apiText));
        }
    }

    /**
     * Differences that come from what happened to the email path's row after it was written, as a
     * snapshot shows it a day or more later, and not from a difference between the paths:
     *
     *   - a hold a moderator has since approved or rejected, which clears it (reviewedby is set);
     *   - text forgetting the sender cleared (User::forget sets every message of theirs to NULL), as
     *     when TN removes the member's account.
     *
     * @return list<string>  The differences left.
     */
    private function explainChangesSince(ChatParityReport $report, array $ids, array $differences, array $row, array $api): array
    {
        if (in_array('hold', $differences, true) && $api['review_required'] && !$row['review_required']
            && ($row['reviewed_by'] ?? null) !== null) {
            $differences = array_values(array_diff($differences, ['hold']));
            $report->note('explained', $ids + ['reason' => 'reviewed-since', 'api_hold' => $api['report_reason']]);
        }

        // A block keyword rejects a message when chats:process-incoming reaches it, held or not, and
        // clears the hold with no reviewer (ChatProcessService::dropBlocked).
        if (in_array('hold', $differences, true) && $api['review_required'] && !$row['review_required']
            && ($row['review_rejected'] ?? false)) {
            $differences = array_values(array_diff($differences, ['hold']));
            $report->note('explained', $ids + ['reason' => 'rejected-since', 'api_hold' => $api['report_reason']]);
        }

        if (in_array('text', $differences, true) && $row['message'] === ''
            && \App\Models\User::where('id', $row['sender_id'])->whereNotNull('forgotten')->exists()) {
            $differences = array_values(array_diff($differences, ['text']));
            $report->note('explained', $ids + ['reason' => 'sender-forgotten-since']);
        }

        return $differences;
    }

    /**
     * TN's to_fd_user_id against the member the address gives: the poster written to on a direct
     * message, the other member of a User2User chat on a reply. The address wins, as on the email
     * path (plan 3.2), so a difference is listed, never failed. Mail to the volunteers has no member.
     */
    private function noteRecipientDisagreement(ChatParityReport $report, array $ids, TnChatMessage $record, ChatIngestPlan $plan): void
    {
        if ($record->toFdUserId === null || !$plan->writes() || $plan->chatType !== ChatRoom::TYPE_USER2USER) {
            return;
        }

        $recipient = $plan->recipientId;
        if ($recipient === null && $plan->chatId !== null) {
            $chat = ChatRoom::find($plan->chatId);
            $recipient = $chat === null ? null : ((int) $chat->user1 === $plan->senderId ? (int) $chat->user2 : (int) $chat->user1);
        }

        if ($recipient !== null && $recipient !== $record->toFdUserId) {
            $report->note('recipient_differs', $ids + ['to_fd_user_id' => $record->toFdUserId, 'address_recipient' => $recipient]);
        }
    }

    /** Slack for the moments between writing a chat message and storing its mail. */
    private const LATER_MAIL_MINUTES = 10;

    private function writtenAfterArrival(array $row, array $email): bool
    {
        if (!($row['date'] ?? null) instanceof CarbonImmutable) {
            return false;
        }

        return $row['date']->greaterThan(CarbonImmutable::parse($email['timestamp'])->addMinutes(self::LATER_MAIL_MINUTES));
    }

    /** The API path's sender holds the record's TN id and the email path's does not. */
    private function senderIsTheTnIdHolder(array $row, array $api, TnChatMessage $record): bool
    {
        if ($record->tnUserId === 0 || $api['sender_id'] === null) {
            return false;
        }

        $tnIds = \App\Models\User::whereIn('id', [$row['sender_id'], $api['sender_id']])->pluck('tnuserid', 'id');

        return (int) ($tnIds[$api['sender_id']] ?? 0) === $record->tnUserId
            && (int) ($tnIds[$row['sender_id']] ?? 0) !== $record->tnUserId;
    }

    /**
     * What a person needs to see why a field differs, without the text: the two holds and the hold
     * on the message before (as it is now, which a moderator may have changed since), the senders,
     * and for text, the lengths and where the two first part.
     */
    private function detail(array $differences, array $row, array $api, string $apiText): array
    {
        $detail = [];

        if (in_array('hold', $differences, true)) {
            $detail['email_hold'] = $row['review_required'] ? ($row['report_reason'] ?? 'held') : null;
            $detail['api_hold'] = $api['review_required'] ? ($api['report_reason'] ?? 'held') : null;
            $prev = \Illuminate\Support\Facades\DB::table('chat_messages')
                ->where('chatid', $row['chat_id'])
                ->where('id', '<', $row['id'])
                ->orderByDesc('id')
                ->first(['id', 'reviewrequired', 'reportreason']);
            $detail['previous'] = $prev === null ? null : [
                'id' => (int) $prev->id,
                'hold_now' => $prev->reviewrequired ? ($prev->reportreason ?? 'held') : null,
            ];
        }

        if (array_intersect(['sender_id', 'chat_id'], $differences) !== []) {
            $detail['email_sender'] = $row['sender_id'];
            $detail['api_sender'] = $api['sender_id'];
            $detail['email_chat'] = $row['chat_id'];
            $detail['api_chat'] = $api['chat_id'];
        }

        if (in_array('text', $differences, true)) {
            $email = ChatIngestPlan::normaliseText($row['message']);
            $apiNorm = ChatIngestPlan::normaliseText($apiText);
            $detail['email_length'] = mb_strlen($email);
            $detail['api_length'] = mb_strlen($apiNorm);
            $detail['same_for_first'] = $this->commonPrefixLength($email, $apiNorm);
            // Counted from the end: text added at the start shows as a long run here.
            $detail['same_for_last'] = $this->commonPrefixLength(implode('', array_reverse(mb_str_split($email))), implode('', array_reverse(mb_str_split($apiNorm))));
        }

        if (in_array('type', $differences, true) || in_array('refmsgid', $differences, true)) {
            $detail['email_type'] = $row['type'] . '/' . ($row['refmsgid'] ?? 'null');
            $detail['api_type'] = $api['type'] . '/' . ($api['refmsgid'] ?? 'null');
        }

        return $detail;
    }

    private function commonPrefixLength(string $a, string $b): int
    {
        $a = mb_str_split($a);
        $b = mb_str_split($b);
        $n = min(count($a), count($b));
        for ($i = 0; $i < $n; $i++) {
            if ($a[$i] !== $b[$i]) {
                return $i;
            }
        }

        return $n;
    }

    /**
     * The fields that differ between the email path's row and the API path's.
     *
     * @return list<string>
     */
    private function differences(array $row, array $api, ChatIngestPlan $plan): array
    {
        $diff = [];

        if ($api['chat_id'] !== null) {
            if ($api['chat_id'] !== $row['chat_id']) {
                $diff[] = 'chat_id';
            }
        } elseif (!$this->chatWouldMatch($row, $plan)) {
            // The API path would make the chat. It must be between the same people.
            $diff[] = 'chat_id';
        }

        foreach (['sender_id', 'chat_type', 'type', 'refmsgid'] as $field) {
            if ($api[$field] !== $row[$field]) {
                $diff[] = $field;
            }
        }

        if ($api['text_hash'] !== ChatIngestPlan::textHash($row['message'])) {
            $diff[] = 'text';
        }

        if ($this->holdDiffers($row, $api)) {
            $diff[] = 'hold';
        }

        return $diff;
    }

    /**
     * Holds set on arrival are kept by processing, which can add one but not clear one. So an
     * API-side hold the email row lacks is a difference, two holds must agree on the reason, and an
     * email-side hold alone is processing's when its reason is one processing writes.
     */
    private function holdDiffers(array $row, array $api): bool
    {
        if ($api['review_required'] && !$row['review_required']) {
            return true;
        }
        if ($api['review_required'] && $row['review_required']) {
            return $api['report_reason'] !== $row['report_reason'];
        }
        if ($row['review_required']) {
            return !in_array($row['report_reason'], self::PROCESSING_REASONS, true);
        }

        return false;
    }

    private function chatWouldMatch(array $row, ChatIngestPlan $plan): bool
    {
        if ($plan->chatType === ChatRoom::TYPE_USER2MOD) {
            return $row['chat_type'] === ChatRoom::TYPE_USER2MOD && $row['user1'] === $plan->senderId && $row['group_id'] === $plan->groupId;
        }

        $users = [$row['user1'], $row['user2']];
        sort($users);
        $planned = [$plan->senderId, $plan->recipientId];
        sort($planned);

        return $users === $planned;
    }

    /** The row the API path already wrote for the record, after --apply or after the cutover. */
    private function writtenRow(ChatIngestPlan $plan): ?array
    {
        if ($plan->result !== ChatIngestPlan::RESULT_DUPLICATE && $plan->chatMessageId === null) {
            return null;
        }

        $chatMsgId = $plan->chatMessageId ?? ChatMessageTn::where('tnmessageid', $plan->record->id)->value('chatmsgid');
        $row = $chatMsgId !== null ? app(ChatEmailInventory::class)->chatMessageRow((int) $chatMsgId) : null;
        if ($row === null) {
            return null;
        }

        return [
            'chat_id' => $row['chat_id'],
            'sender_id' => $row['sender_id'],
            'chat_type' => $row['chat_type'],
            'type' => $row['type'],
            'refmsgid' => $row['refmsgid'],
            'text_hash' => ChatIngestPlan::textHash($row['message']),
            'text' => $row['message'],
            'review_required' => $row['review_required'],
            'report_reason' => $row['report_reason'],
        ];
    }

    /**
     * The same text, then the API path's link to each photo against what the email ends with, one
     * "Photos:" link to a page on TN with all of them. An accepted difference (plan, decision 10).
     *
     * @param  list<string>  $photos
     */
    private function differsOnlyInPhotoLinks(string $emailText, string $apiText, array $photos): bool
    {
        $links = implode("\n", $photos);
        $api = ChatIngestPlan::normaliseText($apiText);
        if ($photos === [] || !str_ends_with($api, $links)) {
            return false;
        }

        $written = rtrim(substr($api, 0, -strlen($links)));
        $email = ChatIngestPlan::normaliseText($emailText);

        return str_starts_with($email, $written)
            && preg_match('#^\s*Photos: https?://(www\.)?trashnothing\.com/pics/\S+$#', substr($email, strlen($written))) === 1;
    }

    /** The text without the subject the API path puts in front of a message about no post. */
    private function withoutSubject(string $text, ?string $subject): string
    {
        $text = ChatIngestPlan::normaliseText($text);
        $subject = ChatIngestPlan::normaliseText((string) $subject);

        return $subject !== '' && str_starts_with($text, $subject . "\n") ? ltrim(substr($text, strlen($subject)), "\n") : $text;
    }

    /** The email had more text than the API: reported apart, because it is not lost text. */
    private function emailHasExtraText(string $emailText, string $apiText): bool
    {
        $api = ChatIngestPlan::normaliseText($apiText);

        return $api !== '' && str_contains(ChatIngestPlan::normaliseText($emailText), $api);
    }

    private function isBetweenTnMembers(TnChatMessage $record): bool
    {
        // The recipient is the uid in the address TN mailed (plan 3.2), or TN's to_fd_user_id without one.
        $recipientId = $record->address->recipientId ?? $record->toFdUserId;
        if (!in_array($record->kind, [TnChatMessage::KIND_POST_REPLY, TnChatMessage::KIND_USER_MESSAGE], true)
            || $recipientId === null) {
            return false;
        }

        $recipient = \App\Models\User::find($recipientId);

        return $recipient !== null && $recipient->isTrashNothingAccount();
    }
}
