<?php

namespace App\Services\TrashNothing\Ingestion;

use App\Models\ChatMessage;
use App\Models\ChatMessageTn;
use App\Models\ChatRoom;
use App\Models\Group;
use App\Models\User;
use App\Models\UserEmail;
use App\Services\LokiService;
use App\Services\Mail\Incoming\ParsedEmail;
use App\Services\Mail\Incoming\RoutingResult;
use App\Services\Mail\Incoming\SpamCheckService;
use App\Services\Mail\Incoming\StripQuotedService;
use App\Services\Ripple\RippleReplyService;
use App\Services\TrashNothing\Sync\TrashNothingRateLimiter;
use App\Services\TrashNothing\Verify\ChatEmailInventory;
use App\Support\TransactionPolicy;
use Carbon\Carbon;
use Illuminate\Database\UniqueConstraintViolationException;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Log;

/**
 * Ingests a record of TrashNothing's chat-messages feed, mirroring what the email path does with
 * the email TN sends for the same message: IncomingMailService's handleChatNotificationReply,
 * handleDirectMail and handleVolunteersMessage, and createChatMessageFromEmail, which they share.
 *
 * The email path is never touched. Logic here is duplicated, not extracted, until parity is
 * proven, as GroupPostIngestionService does for posts, and EmailPathMirrorDriftTest pins the
 * email methods so an edit to them forces a look at this one. Where this path follows a different
 * rule on purpose, the rule is named where it is applied (plan section 3):
 *
 *   - the sender is the account holding the TN user id, never one found by address or named by
 *     TN's from_fd_user_id; when no account holds it, TN is asked and an account is made, as the
 *     posts path does (TnUserProvisioner);
 *   - the post comes from TN's id for it, and there is no fuzzy subject match;
 *   - no address is attached to the sender's account.
 *
 * The kind, chat, recipient and community come from the address TN mailed (TnChatAddress), read
 * as the email path reads an envelope-to. TN's own notices to volunteers make no chat message at
 * TN, so the feed never carries them, and they stay on email.
 *
 * plan() decides; apply() writes the message. The one write plan() can make is the sender's account,
 * when no account holds their TN id and TN says who they are, and only when the service is not a
 * dry run: a dry run (tn:chat-parity-check, and the feed read before the cutover) still asks TN, and
 * the plan says what it answered (context tn_lookup), but no account is made. Like the posts service
 * it never logs to Loki: its caller writes one routed entry per record.
 */
class ChatMessageIngestionService
{
    // routing_reason values byte-identical to the email path's, so the two paths' Loki entries
    // and the parity check can group on them.
    public const REASON_NO_CHAT = 'Reply to non-existent chat';

    public const REASON_CLOSED_TO_MODERATOR = 'Moderator reply to a chat closed to moderators';

    public const REASON_UNKNOWN_RECIPIENT = 'Direct mail to unknown user address';

    public const REASON_TO_SELF = 'Direct mail to self';

    public const REASON_UNKNOWN_GROUP = 'Volunteers message to unknown group';

    public const REASON_DELETED_SENDER = 'Volunteers message from deleted user';

    public const REASON_KNOWN_SPAMMER = 'Known spammer';

    public const REASON_NO_USER_CHAT = 'Could not create chat for direct mail';

    public const REASON_NO_USER2MOD_CHAT = 'Could not create User2Mod chat';

    public const REASON_AUTO_REPLY_TO_CHAT = 'Auto-reply to chat notification';

    public const REASON_AUTO_REPLY = 'Auto-reply (OOO, vacation, etc.)';

    /** handleChatNotificationReply trusts the auto-reply patterns only in a chat this recently active. */
    private const AUTO_REPLY_RECENT_HOURS = 5;

    // API-only routing_reason values. Stable strings: the parity check and dashboards group on them.

    /**
     * No account holds the sender's TN user id, and none could be made for it: the record has no TN
     * id, or TN gave a final answer (no such member, or a lookup it refused for good;
     * the context's tn_lookup says which). Decided: the sync notes it and moves on (plan 3.1).
     */
    public const REASON_SENDER_UNKNOWN = 'tn-sender-unknown';

    /**
     * No account holds the sender's TN user id and TN could not be asked about them. Nothing is
     * decided: the sync stops at the record and holds the stored date, so the next run asks again.
     */
    public const REASON_SENDER_LOOKUP_FAILED = 'tn-sender-lookup-failed';

    /**
     * No account holds the sender's TN user id and TN rejected the public API key, which says
     * nothing about the sender. Not decided and not held, as on the posts path: the sync goes on,
     * and tn:verify-chat-coverage lists the message as missing until the key works.
     */
    public const REASON_SENDER_LOOKUP_KEY_REJECTED = 'tn-sender-lookup-key-rejected';

    /** tn_lookup in a plan's context: TN knows the sender and a dry run made no account for them. */
    public const LOOKUP_WOULD_CREATE = 'would-create';

    /** tn_lookup in a plan's context: TN knows the sender and an account was made for them. */
    public const LOOKUP_CREATED = 'created';

    /** The account holding the sender's TN user id is not in the chat TN named (plan 3.1). */
    public const REASON_SENDER_NOT_IN_CHAT = 'tn-sender-not-in-chat';

    /** The record has no to_email, so its kind and target cannot be known (plan 3.2). */
    public const REASON_NO_ADDRESS = 'tn-no-address';

    /** The address TN mailed is not one the email path hands to a chat handler: the kind is in the context. */
    public const REASON_ADDRESS_NOT_CARRIED = 'tn-address-not-carried';

    /** TN withheld the subject or the text (TnChatMessage::REDACTED), so there is nothing to write. */
    public const REASON_REDACTED = 'tn-redacted';

    public const REASON_DUPLICATE = 'duplicate';

    /** A chat reply that reads as automated, in a chat quiet for five hours: the email path writes it. */
    public const REASON_AUTO_REPLY_LEFT_TO_EMAIL = 'tn-auto-reply-left-to-email';

    /** The email path already wrote this message, from the mail naming the record (around a switch of the flag). */
    public const REASON_WRITTEN_BY_EMAIL = 'tn-written-by-email';

    /** How far back to look for the email path's copy of a message. purge:messages keeps its raw mail about two days. */
    private const EMAIL_COPY_LOOKBACK_DAYS = 2;

    /** The value trackEmailReply() records on the email path is 'email'. */
    public const REPLIED_VIA = 'tn_api';

    /** chat_messages.reportreason enum values, as IncomingMailService::mapReportReason(). */
    private const REPORT_REASONS = [
        'Spam', 'Other', 'Last', 'Force', 'Fully', 'TooMany', 'User',
        'UnknownMessage', 'SameImage', 'DodgyImage',
        'CountryBlocked',
        'SubjectUsedForDifferentGroups',
        'SpamAssassin',
        'Greetings spam',
        'Referenced known spammer',
        'Known spam keyword',
        'URL on DBL',
        'BulkVolunteerMail',
        'UsedOurDomain',
        'WorryWord',
        'Script',
        'Link',
        'Money',
        'Email',
        'Language',
    ];

    private SpamCheckService $spamCheck;

    private StripQuotedService $stripQuoted;

    private TnUserProvisioner $userProvisioner;

    /** What asking about the sender of the record being planned gave, for the plan's context. */
    private ?string $senderLookup = null;

    /**
     * @param  TnUserProvisioner|null  $userProvisioner  Must be a dry run when this service is. Made
     *                                                   to match when not given, with the rate
     *                                                   limiter every TN caller shares.
     */
    public function __construct(
        private readonly bool $dryRun = false,
        ?SpamCheckService $spamCheck = null,
        ?StripQuotedService $stripQuoted = null,
        ?TnUserProvisioner $userProvisioner = null,
        bool $localTesting = false,
    ) {
        $this->spamCheck = $spamCheck ?? app(SpamCheckService::class);
        $this->stripQuoted = $stripQuoted ?? new StripQuotedService;
        $this->userProvisioner = $userProvisioner ?? new TnUserProvisioner(
            dryRun: $dryRun,
            localTesting: $localTesting,
            // TN's public API, as the posts sync asks it: the partner key is refused there.
            publicApiKey: (string) config('freegle.trashnothing.public_api_key', config('freegle.trashnothing.api_key', '')),
            loki: app(LokiService::class),
            rateLimiter: app(TrashNothingRateLimiter::class),
        );
    }

    /**
     * Decide what to do with a record, writing nothing.
     *
     * @param  int|null  $asOfChatMessageId  For the parity check: the email path's copy of this
     *                                       message. Reads of the chat's history look only at
     *                                       messages before it, as they stood when it arrived.
     */
    public function plan(TnChatMessage $record, ?int $asOfChatMessageId = null): ChatIngestPlan
    {
        $this->senderLookup = null;

        if (ChatMessageTn::where('tnmessageid', $record->id)->exists()) {
            return ChatIngestPlan::notWritten($record, ChatIngestPlan::RESULT_DUPLICATE, self::REASON_DUPLICATE);
        }

        if ($record->isRedacted()) {
            return ChatIngestPlan::notWritten($record, ChatIngestPlan::RESULT_SKIPPED, self::REASON_REDACTED);
        }

        return match ($record->kind) {
            TnChatMessage::KIND_CHAT_REPLY => $this->planChatReply($record, $asOfChatMessageId),
            TnChatMessage::KIND_POST_REPLY, TnChatMessage::KIND_USER_MESSAGE => $this->planDirect($record, $asOfChatMessageId),
            TnChatMessage::KIND_VOLUNTEERS, TnChatMessage::KIND_REPORT => $this->planVolunteers($record, $asOfChatMessageId),
            default => $record->address->notCarried === TnChatAddress::NOT_CARRIED_NO_ADDRESS
                ? ChatIngestPlan::notWritten($record, ChatIngestPlan::RESULT_SKIPPED, self::REASON_NO_ADDRESS)
                : ChatIngestPlan::notWritten($record, ChatIngestPlan::RESULT_SKIPPED, self::REASON_ADDRESS_NOT_CARRIED, [
                    'address' => $record->address->describe(),
                ]),
        };
    }

    /**
     * Row 1, a reply in an existing chat: handleChatNotificationReply.
     *
     * Not mirrored, because they are about mail: misdirected read receipts, bounces and the
     * Auto-Submitted header. Mirrored: an automated response is dropped when the chat had a message
     * in the last five hours (row 6). Replaced: the stale-chat check on the sender's address, by the
     * TN id rule.
     */
    private function planChatReply(TnChatMessage $r, ?int $asOf): ChatIngestPlan
    {
        $chatId = (int) $r->address->chatId;

        // Follow redirects from merged duplicate rooms.
        $chat = ChatRoom::find($chatId);
        if ($chat === null) {
            $redirect = DB::table('chat_room_redirects')->where('old_id', $chatId)->first();
            if ($redirect) {
                $chat = ChatRoom::find($redirect->new_id);
            }
        }
        if ($chat === null) {
            return ChatIngestPlan::notWritten($r, ChatIngestPlan::RESULT_DROPPED, self::REASON_NO_CHAT);
        }

        // Real auto-responders fire soon after our notification; a late reply is usually human.
        if ($this->isAutoReply($r)) {
            if ($this->chatActiveRecently($chat, $asOf)) {
                return ChatIngestPlan::notWritten($r, ChatIngestPlan::RESULT_DROPPED, self::REASON_AUTO_REPLY_TO_CHAT);
            }

            // In a quiet chat the email path writes it. The gate leaves every chat reply that reads as
            // automated to the email path (TnEmailRoutingGate::chatKindByRoute), so writing it here too
            // would write it twice. The two paths must agree on who owns it, and the gate cannot ask
            // the database how recent the chat is.
            return ChatIngestPlan::notWritten($r, ChatIngestPlan::RESULT_SKIPPED, self::REASON_AUTO_REPLY_LEFT_TO_EMAIL, [
                'chat_id' => $chat->id,
            ]);
        }

        $sender = $this->sender($r);
        if ($sender === null) {
            return $this->senderUnknown($r, ['chat_id' => $chatId]);
        }

        // The email path checks that the user its address names is in the chat. The sender is
        // decided by TN id here instead, and it must be the one in the chat. An account just made
        // for them, or one a dry run would make, is in no chat yet. So is the account TN names when
        // it holds no TN id: replies from such a member are skipped, and no account is linked or
        // merged to let them through (.claude/rules/conventions.md).
        if ($sender->id === null || !$this->isUserInChat($sender->id, $chat)) {
            return ChatIngestPlan::notWritten($r, ChatIngestPlan::RESULT_SKIPPED, self::REASON_SENDER_NOT_IN_CHAT, $this->withLookup([
                'user_id' => $sender->id,
                'chat_id' => $chat->id,
            ]));
        }

        // Never fires for a TN sender, who cannot be a moderator, but kept so the rule has one
        // shape on both paths.
        if ($this->chatIsClosedToModerator($chat, $sender->id)) {
            return ChatIngestPlan::notWritten($r, ChatIngestPlan::RESULT_DROPPED, self::REASON_CLOSED_TO_MODERATOR, [
                'user_id' => $sender->id,
                'chat_id' => $chat->id,
            ]);
        }

        // The email path's chat reply runs the spam check as a chat reply, with no subject checks.
        $email = $this->asParsedEmail($r, $sender, false);

        return $this->writePlan(
            $r,
            RoutingResult::TO_USER,
            // The email path's context names the chat from the address, before any redirect.
            ['user_id' => $sender->id, 'chat_id' => $chatId],
            $chat->id,
            $chat->chattype,
            $sender,
            text: $this->text($r, null, false),
            spam: $this->spamCheck->checkMessage($email, forChatReply: true),
            asOf: $asOf,
            trackChatId: $chatId,
            touchLastAccess: true,
        );
    }

    /**
     * Rows 2 and 3, a message to a Freegle member, about a post or not: handleDirectMail. The
     * recipient comes from the address TN mailed, as the email path finds it; the post only from
     * fd_message_id, with no subject match (plan 3.2).
     */
    private function planDirect(TnChatMessage $r, ?int $asOf): ChatIngestPlan
    {
        // route() drops an auto-reply before any handler past Phase 2 sees it.
        if ($this->isAutoReply($r)) {
            return ChatIngestPlan::notWritten($r, ChatIngestPlan::RESULT_DROPPED, self::REASON_AUTO_REPLY);
        }

        $refMsgId = null;
        if ($r->fdMsgid !== null) {
            // As findRefMessage(): the post only has to exist.
            $refMsgId = DB::table('messages')->where('id', $r->fdMsgid)->value('id');
            $refMsgId = $refMsgId !== null ? (int) $refMsgId : null;
        }

        // In the email path's order: route() drops a known spammer before Phase 6 reaches
        // handleDirectMail, which looks for the recipient before the sender.
        $sender = $this->sender($r);
        if ($sender?->id !== null && $this->isKnownSpammer($sender->id)) {
            return ChatIngestPlan::notWritten($r, ChatIngestPlan::RESULT_DROPPED, self::REASON_KNOWN_SPAMMER);
        }

        $recipient = $this->recipient($r);
        if ($recipient === null) {
            return ChatIngestPlan::notWritten($r, ChatIngestPlan::RESULT_DROPPED, self::REASON_UNKNOWN_RECIPIENT);
        }

        if ($sender === null) {
            return $this->senderUnknown($r);
        }

        if ($sender->id === $recipient->id) {
            return ChatIngestPlan::notWritten($r, ChatIngestPlan::RESULT_DROPPED, self::REASON_TO_SELF);
        }

        // An account a dry run would make has no chat yet.
        $chat = $sender->id !== null ? $this->findUserChat($sender->id, $recipient->id) : null;

        // #20 on the email path: the subject goes in front of a message not tied to a post.
        $prependSubject = ($refMsgId === null && !empty($r->subject)) ? $r->subject : null;

        return $this->writePlan(
            $r,
            RoutingResult::TO_USER,
            ['user_id' => $sender->id, 'to_user_id' => $recipient->id, 'chat_id' => $chat?->id],
            $chat?->id,
            ChatRoom::TYPE_USER2USER,
            $sender,
            recipientId: $recipient->id,
            type: $refMsgId !== null ? ChatMessage::TYPE_INTERESTED : ChatMessage::TYPE_DEFAULT,
            refMsgId: $refMsgId,
            text: $this->text($r, $prependSubject, false),
            spam: $this->spamCheck->checkMessage($this->asParsedEmail($r, $sender, false), forChatReply: true),
            asOf: $asOf,
            trackChatId: $chat?->id,
        );
    }

    /**
     * Rows 4 and 5, to a community's volunteers, and reports: handleVolunteersMessage. A spam
     * finding holds the message for review and never drops it, because members report spam to
     * volunteers. SpamAssassin is not run: there is no mail for it to read.
     */
    private function planVolunteers(TnChatMessage $r, ?int $asOf): ChatIngestPlan
    {
        if ($this->isAutoReply($r)) {
            return ChatIngestPlan::notWritten($r, ChatIngestPlan::RESULT_DROPPED, self::REASON_AUTO_REPLY);
        }

        // In the email path's order: route() drops a known spammer before Phase 4 reaches
        // handleVolunteersMessage, which looks for the community before the sender.
        $sender = $this->sender($r);
        if ($sender?->id !== null && $this->isKnownSpammer($sender->id)) {
            return ChatIngestPlan::notWritten($r, ChatIngestPlan::RESULT_DROPPED, self::REASON_KNOWN_SPAMMER);
        }

        // As findGroup(): by the nameshort in the address.
        $group = empty($r->address->groupName) ? null : Group::where('nameshort', $r->address->groupName)->first();
        if ($group === null) {
            return ChatIngestPlan::notWritten($r, ChatIngestPlan::RESULT_DROPPED, self::REASON_UNKNOWN_GROUP);
        }

        if ($sender === null) {
            return $this->senderUnknown($r);
        }

        if ($sender->deleted !== null) {
            return ChatIngestPlan::notWritten($r, ChatIngestPlan::RESULT_DROPPED, self::REASON_DELETED_SENDER);
        }

        // An account a dry run would make has no chat yet (and where('user1', null) would match any).
        $chatId = $sender->id === null ? null : DB::table('chat_rooms')
            ->where('user1', $sender->id)
            ->where('groupid', $group->id)
            ->where('chattype', ChatRoom::TYPE_USER2MOD)
            ->value('id');

        // A TN report carries a transcript, which stripping would eat.
        $isReport = $r->kind === TnChatMessage::KIND_REPORT;

        return $this->writePlan(
            $r,
            RoutingResult::TO_VOLUNTEERS,
            [
                'group_id' => $group->id,
                'group_name' => $group->nameshort ?? $group->namefull ?? '',
                'user_id' => $sender->id,
                'chat_id' => $chatId !== null ? (int) $chatId : null,
            ],
            $chatId !== null ? (int) $chatId : null,
            ChatRoom::TYPE_USER2MOD,
            $sender,
            groupId: $group->id,
            text: $this->text($r, null, $isReport),
            // Without forChatReply: the subject checks run on mail to volunteers.
            spam: $this->spamCheck->checkMessage($this->asParsedEmail($r, $sender, true, $group)),
            asOf: $asOf,
            touchLastAccess: true,
        );
    }

    /**
     * The review decision and the row, as createChatMessageFromEmail() makes them: a spam finding,
     * then checkReview() on the text, then "the last message in this chat is held".
     *
     * @param  array{0: bool, 1: string, 2: string}|null  $spam
     */
    private function writePlan(
        TnChatMessage $r,
        RoutingResult $outcome,
        array $context,
        ?int $chatId,
        string $chatType,
        User $sender,
        string $text,
        ?array $spam,
        ?int $asOf,
        ?int $recipientId = null,
        ?int $groupId = null,
        string $type = ChatMessage::TYPE_DEFAULT,
        ?int $refMsgId = null,
        ?int $trackChatId = null,
        bool $touchLastAccess = false,
    ): ChatIngestPlan {
        $reviewRequired = false;
        $reportReason = null;

        if ($spam !== null) {
            $reviewRequired = true;
            $reportReason = $spam[1];
        }

        if (!$reviewRequired && strlen($text) > 0) {
            $reviewReason = $this->spamCheck->checkReview($text, true);
            if ($reviewReason !== null) {
                $reviewRequired = true;
                $reportReason = $reviewReason;
            }
        }

        if (!$reviewRequired && $chatId !== null && $this->lastMessageHeld($chatId, $asOf)) {
            $reviewRequired = true;
            $reportReason = 'Last';
        }

        return new ChatIngestPlan(
            record: $r,
            result: ChatIngestPlan::RESULT_WRITE,
            outcome: $outcome,
            context: $this->withLookup($context),
            chatId: $chatId,
            chatType: $chatType,
            senderId: $sender->id,
            recipientId: $recipientId,
            groupId: $groupId,
            messageType: $type,
            refmsgid: $refMsgId,
            text: $text,
            reviewRequired: $reviewRequired,
            reportReason: self::mapReportReason($reportReason),
            trackChatId: $trackChatId,
            touchLastAccess: $touchLastAccess,
        );
    }

    /**
     * Write what plan() decided: the chat if it does not exist yet, the chat message and its
     * chat_messages_tn row in one transaction, then what the email handler does after writing.
     * The unique key on TN's id decides a race, and a lost race is a duplicate, not an error.
     */
    public function apply(ChatIngestPlan $plan): ChatIngestPlan
    {
        if ($plan->result !== ChatIngestPlan::RESULT_WRITE) {
            return $plan;
        }

        if ($this->dryRun) {
            return $plan;
        }

        $record = $plan->record;

        try {
            [$chatId, $chatMessageId] = TransactionPolicy::atomic(function () use ($plan, $record) {
                $chatId = $this->chatFor($plan);
                if ($chatId === null) {
                    return [null, null];
                }

                $message = ChatMessage::create([
                    'chatid' => $chatId,
                    'userid' => $plan->senderId,
                    'message' => $plan->text,
                    'type' => $plan->messageType,
                    'refmsgid' => $plan->refmsgid,
                    // The time of ingestion, never TN's date: the notifier admits replies by date
                    // inside a four-hour look-back (plan 3.5).
                    'date' => now(),
                    // As email: ChatProcessService marks it seen and mailed for its sender.
                    'platform' => 0,
                    'reviewrequired' => $plan->reviewRequired ? 1 : 0,
                    'reportreason' => $plan->reportReason,
                    'processingrequired' => 1,
                    'replyreceived' => 0,
                ]);

                ChatMessageTn::create([
                    'chatmsgid' => $message->id,
                    'tnmessageid' => $record->id,
                    'tndate' => $record->date !== null ? gmdate('Y-m-d H:i:s', strtotime($record->date) ?: time()) : null,
                ]);

                return [$chatId, (int) $message->id];
            }, 'TN chat message and the record of which feed record it came from');
        } catch (UniqueConstraintViolationException) {
            return $plan->withResult(ChatIngestPlan::RESULT_DUPLICATE, self::REASON_DUPLICATE);
        }

        if ($chatId === null) {
            return $plan->withResult(ChatIngestPlan::RESULT_DROPPED, $plan->chatType === ChatRoom::TYPE_USER2MOD
                ? self::REASON_NO_USER2MOD_CHAT
                : self::REASON_NO_USER_CHAT);
        }

        if ($plan->touchLastAccess) {
            DB::table('users')->where('id', $plan->senderId)->update(['lastaccess' => now()]);
        }

        $sender = User::find($plan->senderId);

        // The rippling hold, on a reply tied to a post, as handleDirectMail does for TN mail.
        if ($plan->refmsgid !== null && $sender !== null) {
            $this->holdReplyIfOutsideReach($chatId, $chatMessageId, $plan->refmsgid, $sender);
        }

        // Only the member handlers mark the notification replied; mail to volunteers does not.
        if ($plan->outcome === RoutingResult::TO_USER) {
            $this->trackReply($plan->trackChatId ?? $chatId, $plan->senderId);
        }

        $context = $plan->context;
        if (array_key_exists('chat_id', $context) && $context['chat_id'] === null) {
            $context['chat_id'] = $chatId;
        }

        return $plan->withWritten($chatId, $chatMessageId, $context);
    }

    /**
     * Whether the email path already wrote this message, from TN's mail of it. chat_messages_tn knows
     * only what this path wrote, so without this the first sync after the flag is turned on writes again
     * each record in its window whose mail was routed before. The email path keeps each chat email's raw
     * mail beside the message it made (chat_messages_byemail), and TN's mail names the record in
     * X-trash-nothing-Message-ID (ChatEmailInventory::tnChatMessageId), so the match is exact. Only the
     * sender's recent messages in the chat that this path did not write are looked at.
     *
     * Read-only, and asked by ChatMessageSyncer before it applies a plan. Neither plan() nor apply()
     * asks it: the parity check compares plan() with exactly this copy, and its --apply writes beside it.
     */
    public function writtenByEmail(ChatIngestPlan $plan): bool
    {
        if (!$plan->writes()) {
            return false;
        }

        if ($plan->chatId === null) {
            // A chat this path is about to make has no copy in it.
            return false;
        }

        $raws = DB::table('chat_messages as cm')
            ->join('chat_messages_byemail as cme', 'cme.chatmsgid', '=', 'cm.id')
            ->join('messages as m', 'm.id', '=', 'cme.msgid')
            ->leftJoin('chat_messages_tn as cmt', 'cmt.chatmsgid', '=', 'cm.id')
            ->where('cm.chatid', $plan->chatId)
            ->where('cm.userid', $plan->senderId)
            ->where('cm.date', '>=', now()->subDays(self::EMAIL_COPY_LOOKBACK_DAYS))
            ->whereNull('cmt.id')
            ->orderByDesc('cm.id')
            ->limit(50)
            ->pluck('m.message');

        $header = '/^' . preg_quote(ChatEmailInventory::HEADER_TN_CHAT_MESSAGE_ID, '/') . ':[ \t]*'
            . preg_quote($plan->record->id, '/') . '[ \t]*$/mi';
        foreach ($raws as $raw) {
            // The headers only: a member could quote anything in the text.
            $head = preg_split("/\r?\n\r?\n/", (string) $raw, 2)[0];
            if (preg_match($header, str_replace("\r", '', $head))) {
                return true;
            }
        }

        return false;
    }

    /** The chat to write into, made as the email handler would make it when there is none. */
    private function chatFor(ChatIngestPlan $plan): ?int
    {
        if ($plan->chatType === ChatRoom::TYPE_USER2MOD && $plan->groupId !== null) {
            // As handleVolunteersMessage: this also brings latestmessage and the roster up to date.
            return ChatRoom::getOrCreateUser2Mod($plan->senderId, $plan->groupId)?->id;
        }

        if ($plan->chatId !== null) {
            return $plan->chatId;
        }

        if ($plan->recipientId === null) {
            return null;
        }

        return $this->getOrCreateUserChat($plan->senderId, $plan->recipientId)?->id;
    }

    /** IncomingMailService::getOrCreateUserChat(). */
    private function getOrCreateUserChat(int $userId1, int $userId2): ?ChatRoom
    {
        $chat = $this->findUserChat($userId1, $userId2);
        if ($chat !== null) {
            return $chat;
        }

        if ($userId1 > $userId2) {
            [$userId1, $userId2] = [$userId2, $userId1];
        }

        $chat = ChatRoom::create([
            'chattype' => ChatRoom::TYPE_USER2USER,
            'user1' => $userId1,
            'user2' => $userId2,
        ]);

        // Without roster rows the members are never mailed about the chat.
        DB::table('chat_roster')->insertOrIgnore(['chatid' => $chat->id, 'userid' => $userId1]);
        DB::table('chat_roster')->insertOrIgnore(['chatid' => $chat->id, 'userid' => $userId2]);

        return $chat;
    }

    /** IncomingMailService::trackEmailReply(), recording that the reply came by the TN API. */
    private function trackReply(int $chatId, int $userId): void
    {
        try {
            DB::table('email_tracking')
                ->where('email_type', 'ChatNotification')
                ->where('userid', $userId)
                ->where('replied_at', null)
                ->whereJsonContains('metadata->chat_id', $chatId)
                ->orderByDesc('sent_at')
                ->limit(1)
                ->update([
                    'replied_at' => now(),
                    'replied_via' => self::REPLIED_VIA,
                ]);
        } catch (\Throwable $e) {
            Log::warning('Failed to track TN chat reply', ['chat_id' => $chatId, 'user_id' => $userId, 'error' => $e->getMessage()]);
        }
    }

    /** IncomingMailService::holdReplyIfOutsideReach(), with the source TN mail gives it. */
    private function holdReplyIfOutsideReach(int $chatId, int $chatMsgId, int $msgid, User $replier): void
    {
        $latlng = $this->resolveReplierLatLng($replier);
        if ($latlng === null) {
            return;
        }

        [$lat, $lng] = $latlng;
        $service = app(RippleReplyService::class);
        $band = $replier->settings['browseDensityBand'] ?? null;

        if ($service->shouldHold($msgid, $lat, $lng, is_string($band) ? $band : null)) {
            $service->hold($chatId, $chatMsgId, $msgid, $replier->id, $lat, $lng, 'tn');
            Log::info('ripple:held-external-reply', [
                'msgid' => $msgid,
                'chatid' => $chatId,
                'chatmsgid' => $chatMsgId,
                'replieruserid' => $replier->id,
                'source' => 'tn',
            ]);
        }
    }

    /** IncomingMailService::resolveReplierLatLng(). */
    private function resolveReplierLatLng(User $replier): ?array
    {
        $chosen = User::chosenLatLng($replier->settings, $replier->tnuserid);
        if ($chosen) {
            return $chosen;
        }

        if ($replier->lastlocation) {
            $loc = DB::table('locations')->where('id', $replier->lastlocation)->first(['lat', 'lng']);
            if ($loc && $loc->lat !== null && $loc->lng !== null) {
                return [(float) $loc->lat, (float) $loc->lng];
            }
        }

        return null;
    }

    /**
     * The body createChatMessageFromEmail() stores: the subject in front when asked, the digest
     * reply label, and quoted text and signatures stripped unless kept for a report. Q9 found TN's
     * mail carries no quoting, so stripping takes little; it is run so whatever TN adds is treated
     * alike, including its automated-response note (row 6). Photos are links in the text (body()).
     */
    private function text(TnChatMessage $r, ?string $prependSubject, bool $skipStripQuoted): string
    {
        $body = $r->body();

        if ($prependSubject !== null) {
            $body = $prependSubject . "\r\n\r\n" . $body;
        }

        $isDigestReply = false;
        if (!$skipStripQuoted) {
            $groupDomain = preg_quote(config('freegle.mail.group_domain', 'groups.ilovefreegle.org'), '/');
            if (preg_match('/^\s*On.*?-auto@' . $groupDomain . '>\s*wrote\s*:/ms', $body) ||
                preg_match('/-----Original Message-----/', $body)) {
                $isDigestReply = true;
            }

            $body = $this->stripQuoted->strip($body);
        }

        if ($isDigestReply) {
            $body = rtrim($body) . "\r\n\r\n(Probably replied to digest - check View original email)";
        }

        return $body;
    }

    /**
     * The spam check reads a ParsedEmail. This is the one TN would have sent, as far as the check
     * looks at it: the sender's TN username as the From name, the subject and text, a TN sender (so
     * the IP checks are skipped, as for all TN mail), and the address it went to.
     */
    private function asParsedEmail(TnChatMessage $r, ?User $sender, bool $toVolunteers, ?Group $group = null): ParsedEmail
    {
        $from = $sender !== null ? $this->tnAddress($sender) : '';
        $to = (string) $r->toEmail;

        return new ParsedEmail(
            rawMessage: '',
            envelopeFrom: $from,
            envelopeTo: $to,
            subject: $r->subject,
            fromAddress: $from,
            fromName: $r->tnUsername,
            toAddresses: $to !== '' ? [$to] : [],
            messageId: null,
            date: null,
            textBody: $r->body(),
            htmlBody: null,
            headers: [],
            targetGroupName: $group?->nameshort,
            isToVolunteers: $toVolunteers,
            isToAuto: false,
            bounceRecipient: null,
            bounceStatus: null,
            bounceDiagnostic: null,
            chatId: null,
            chatUserId: null,
            chatMessageId: null,
            commandUserId: null,
            commandGroupId: null,
            senderIp: null,
        );
    }

    /**
     * The sender's TN address, which the email comes from: the preferred one if it is TN's, else
     * any. A member with none still reads as a TN sender, so the IP checks stay skipped.
     */
    private function tnAddress(User $sender): string
    {
        $suffix = '@user.' . config('freegle.mail.trashnothing_domain', 'trashnothing.com');
        // An account a dry run would make has no addresses, and where('userid', null) would find others'.
        $address = $sender->id === null ? null : DB::table('users_emails')
            ->where('userid', $sender->id)
            ->where('email', 'LIKE', '%' . $suffix)
            ->orderByDesc('preferred')
            ->orderBy('id')
            ->value('email');

        return $address ?? ('noreply@' . config('freegle.mail.trashnothing_domain', 'trashnothing.com'));
    }

    /**
     * The account TN means (plan 3.1): the one holding the TN id, a deleted one included, so the
     * handlers' own rules about a deleted sender still apply. Else TN is asked who the member is and
     * an account is made for them, as for a poster (TnUserProvisioner); a dry run gets an unsaved one.
     * The account TN names in from_fd_user_id is never used: only users.tnuserid says who a TN member
     * is. A record with no TN id has no sender. Null with $this->senderLookup saying why.
     */
    private function sender(TnChatMessage $r): ?User
    {
        $this->senderLookup = null;

        if ($r->tnUserId === 0) {
            return null;
        }

        $holder = User::where('tnuserid', $r->tnUserId)->orderBy('id')->first();
        if ($holder !== null) {
            return $holder;
        }

        $user = $this->userProvisioner->resolveOrCreate($r->tnUserId);
        if ($user === null) {
            $this->senderLookup = $this->userProvisioner->lastFailureReason() ?? TnUserProvisioner::REASON_LOOKUP_FAILED;

            return null;
        }

        if ($user->id === null) {
            $this->senderLookup = self::LOOKUP_WOULD_CREATE;
        } elseif ($user->wasRecentlyCreated) {
            $this->senderLookup = self::LOOKUP_CREATED;
        }

        return $user;
    }

    /** The context with what TN said about the sender, when it was asked. */
    private function withLookup(array $context): array
    {
        return $this->senderLookup === null ? $context : $context + ['tn_lookup' => $this->senderLookup];
    }

    /**
     * No sender. TN not answering decides nothing, so it has a reason of its own that the sync holds
     * on (REASON_SENDER_LOOKUP_FAILED); a rejected key likewise says nothing about the sender.
     */
    private function senderUnknown(TnChatMessage $r, array $extra = []): ChatIngestPlan
    {
        $reason = match ($this->senderLookup) {
            TnUserProvisioner::REASON_LOOKUP_FAILED => self::REASON_SENDER_LOOKUP_FAILED,
            TnUserProvisioner::REASON_LOOKUP_KEY_REJECTED => self::REASON_SENDER_LOOKUP_KEY_REJECTED,
            default => self::REASON_SENDER_UNKNOWN,
        };

        return ChatIngestPlan::notWritten($r, ChatIngestPlan::RESULT_SKIPPED, $reason, $this->withLookup(array_merge([
            'tn_user_id' => $r->tnUserId ?: null,
        ], $extra)));
    }

    /**
     * The member the address belongs to, as IncomingMailService::findUserByEmail() finds them: the
     * uid in it, else whoever holds the address now, which is how a merge is followed, else by canon.
     * This is the recipient, never the sender: the address says where the message goes.
     */
    private function recipient(TnChatMessage $r): ?User
    {
        if ($r->address->recipientId !== null) {
            $user = User::find($r->address->recipientId);
            if ($user !== null) {
                return $user;
            }
        }

        $address = (string) $r->toEmail;
        $userId = UserEmail::where('email', $address)->value('userid');
        if ($userId === null) {
            $canon = User::canonMail($address);
            $userId = $canon !== $address ? UserEmail::where('canon', $canon)->value('userid') : null;
        }

        return $userId !== null ? User::find($userId) : null;
    }

    /**
     * ParsedEmail::isAutoReply() on the subject and text, which is how the email path tells an
     * automated response, TN's own "[Note: This is an automated response ...]" included (row 6). TN
     * gives no flag for one, and its records carry no Auto-Submitted header.
     */
    private function isAutoReply(TnChatMessage $r): bool
    {
        return $this->asParsedEmail($r, null, false)->isAutoReply();
    }

    /**
     * Whether the chat had a message in the five hours before this one. For the parity check, as of
     * $asOf: the chat's messages before the email copy, against when that copy was written.
     */
    private function chatActiveRecently(ChatRoom $chat, ?int $asOf): bool
    {
        $latest = $chat->latestmessage;
        $at = now();
        if ($asOf !== null) {
            $latest = DB::table('chat_messages')->where('chatid', $chat->id)->where('id', '<', $asOf)->max('date');
            $at = Carbon::parse(DB::table('chat_messages')->where('id', $asOf)->value('date') ?? now());
        }

        return $latest !== null && Carbon::parse($latest)->gt($at->copy()->subHours(self::AUTO_REPLY_RECENT_HOURS));
    }

    /** As the email path's "last message in this chat is held, so hold this one", as of $asOf. */
    private function lastMessageHeld(int $chatId, ?int $asOf): bool
    {
        $query = DB::table('chat_messages')->where('chatid', $chatId);
        if ($asOf !== null) {
            $query->where('id', '<', $asOf);
        }

        return (bool) $query->orderByDesc('id')->limit(1)->value('reviewrequired');
    }

    /** IncomingMailService::isKnownSpammer(), on the account rather than the address it finds. */
    private function isKnownSpammer(int $userId): bool
    {
        return DB::table('spam_users')
            ->where('userid', $userId)
            ->where('collection', 'Spammer')
            ->exists();
    }

    /** IncomingMailService::isUserInChat(). */
    private function isUserInChat(int $userId, ChatRoom $chat): bool
    {
        if ($chat->chattype === ChatRoom::TYPE_USER2USER) {
            return $chat->user1 === $userId || $chat->user2 === $userId;
        }

        return DB::table('chat_roster')
            ->where('chatid', $chat->id)
            ->where('userid', $userId)
            ->exists();
    }

    /** IncomingMailService::chatIsClosedToModerator(). */
    private function chatIsClosedToModerator(ChatRoom $chat, int $writerId): bool
    {
        if ($chat->chattype !== ChatRoom::TYPE_USER2MOD || $chat->user1 === null || (int) $chat->user1 === $writerId) {
            return false;
        }

        $member = User::find($chat->user1);
        if ($member === null || $member->modsMayContact((int) $chat->groupid)) {
            return false;
        }

        return !User::find($writerId)?->isSupportOrAdmin();
    }

    /** The finding half of IncomingMailService::getOrCreateUserChat(): either user order. */
    private function findUserChat(int $userId1, int $userId2): ?ChatRoom
    {
        return ChatRoom::where('chattype', ChatRoom::TYPE_USER2USER)
            ->where(function ($q) use ($userId1, $userId2) {
                $q->where(function ($q2) use ($userId1, $userId2) {
                    $q2->where('user1', $userId1)->where('user2', $userId2);
                })->orWhere(function ($q2) use ($userId1, $userId2) {
                    $q2->where('user1', $userId2)->where('user2', $userId1);
                });
            })
            ->first();
    }

    /** IncomingMailService::mapReportReason(). */
    public static function mapReportReason(?string $reason): ?string
    {
        if ($reason === null) {
            return null;
        }

        return in_array($reason, self::REPORT_REASONS, true) ? $reason : 'Spam';
    }
}
