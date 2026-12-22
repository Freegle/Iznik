<?php

namespace App\Services;

use App\Services\FirstReply\FreegleUserService;
use App\Mail\Chat\ChatNotification;
use App\Mail\Traits\FeatureFlags;
use App\Models\ChatMessage;
use App\Models\ChatRoom;
use App\Models\ChatRoster;
use App\Models\User;
use App\Services\Lockdown\LockdownHoldsService;
use Illuminate\Support\Collection;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Log;
use Illuminate\Support\Facades\Mail;

class ChatNotificationService
{
    use FeatureFlags;

    /**
     * Email type identifier for feature flag checking (User2User chats).
     */
    private const EMAIL_TYPE = 'ChatNotification';

    /**
     * Email type identifier for User2Mod chats (separate flag for gradual rollout).
     */
    private const EMAIL_TYPE_USER2MOD = 'ChatNotificationUser2Mod';

    /**
     * Email type identifier for Mod2Mod chats (separate flag for gradual rollout).
     */
    private const EMAIL_TYPE_MOD2MOD = 'ChatNotificationMod2Mod';

    /**
     * Identical rows from one sender no more than this many seconds apart are one send.
     */
    private const DUPLICATE_ROW_SECONDS = 5;

    /**
     * Default delay in seconds before notifying about a message.
     * This allows users to type multiple messages before notification.
     */
    public const DEFAULT_DELAY = 30;

    /**
     * How far back to look for unmailed messages.
     */
    public const DEFAULT_SINCE_HOURS = 24;

    /**
     * The ids of the messages this pass selected because a release event admitted them (an approval, a released
     * hold or an answered reply question), keyed by id. Only these can be mailed late, see getMembersToNotify().
     *
     * @var array<int, int>
     */
    protected array $releaseAdmitted = [];

    /**
     * Late mails settled in this process, keyed "message-user": mailed already, or claimed by this or another run.
     * Spares the evidence query on every pass of the loop while the release is inside the look-back.
     *
     * @var array<string, true>
     */
    protected array $lateSettled = [];

    /**
     * Optional spooler for deferred email sending.
     */
    protected ?EmailSpoolerService $spooler = null;

    /**
     * Set the spooler for deferred email sending.
     */
    public function setSpooler(EmailSpoolerService $spooler): void
    {
        $this->spooler = $spooler;
    }

    /**
     * Send notifications for a specific chat type.
     * Simplified: sends each message individually (no batching).
     */
    public function notifyByEmail(
        string $chatType,
        ?int $chatId = null,
        int $delay = self::DEFAULT_DELAY,
        int $sinceHours = self::DEFAULT_SINCE_HOURS,
        bool $forceAll = false,
        bool $dryRun = false
    ): int {
        // Check if ChatNotification emails are enabled.
        if (! self::isEmailTypeEnabled(self::EMAIL_TYPE)) {
            Log::info("ChatNotification emails are not enabled. Set FREEGLE_MAIL_ENABLED_TYPES to include 'ChatNotification'.");

            return 0;
        }

        // User2Mod notifications have a separate feature flag for gradual rollout.
        if ($chatType === ChatRoom::TYPE_USER2MOD && ! self::isEmailTypeEnabled(self::EMAIL_TYPE_USER2MOD)) {
            Log::info("ChatNotificationUser2Mod emails are not enabled. Set FREEGLE_MAIL_ENABLED_TYPES to include 'ChatNotificationUser2Mod'.");

            return 0;
        }

        // Mod2Mod notifications have a separate feature flag for gradual rollout.
        if ($chatType === ChatRoom::TYPE_MOD2MOD && ! self::isEmailTypeEnabled(self::EMAIL_TYPE_MOD2MOD)) {
            Log::info("ChatNotificationMod2Mod emails are not enabled. Set FREEGLE_MAIL_ENABLED_TYPES to include 'ChatNotificationMod2Mod'.");

            return 0;
        }

        $notified = 0;

        // Get unmailed messages that need notification.
        $messages = $this->getUnmailedMessages(
            $chatType,
            $chatId,
            $delay,
            $sinceHours,
            $forceAll,
            $dryRun
        );

        foreach ($messages as $message) {
            try {
                $notified += $this->processMessage($message, $chatType, $forceAll, $dryRun);
            } catch (\Exception $e) {
                Log::error("Error processing chat message {$message->id}: ".$e->getMessage());
            }
        }

        return $notified;
    }

    /**
     * Get unmailed messages that need notification.
     */
    protected function getUnmailedMessages(
        string $chatType,
        ?int $chatId,
        int $delay,
        int $sinceHours,
        bool $forceAll,
        bool $dryRun = false
    ): Collection {
        $startTime = now()->subHours($sinceHours);
        $endTime = now()->subSeconds($delay);

        // Rippling-out held replies (#3): a reply held while a post hadn't yet rippled to
        // the replier's area is delivered when the hold is RELEASED (status→'released'),
        // which typically happens hours/days after the reply was written — well outside the
        // notification look-back window keyed on chat_messages.date. Keying delivery on
        // chat_messages.date alone therefore never picks a released reply up: by release time
        // it has aged out and the poster is never notified. So also admit any message whose
        // rippling hold was released within the look-back window, keyed on releasedat. The
        // set is small (one row per held reply) and matched by primary key below.
        $releasedRecently = DB::table('rippling_held_replies')
            ->where('status', 'released')
            ->where('releasedat', '>=', $startTime)
            ->pluck('chatmsgid')
            ->all();

        // Lockdown holds (plan 2026-09-27-lockdown-switch.md, section 11.4): a message held
        // while chat was locked down is released - low risk, delivered - by ChatProcessService
        // possibly hours after chat_messages.date, for exactly the same reason as a released
        // rippling hold above, so it gets exactly the same fix: admit by lockdown_holds.releasedat.
        $lockdownReleasedRecently = DB::table('lockdown_holds')
            ->where('kind', LockdownHoldsService::KIND_CHAT)
            ->where('outcome', 'released')
            ->where('releasedat', '>=', $startTime)
            ->pluck('refid')
            ->all();

        // A reply held for the sender's answer (chat_prompts.kind confirm_reply) is delivered when the question is answered,
        // up to three days after it was written, so it is admitted by the time of the answer, as a released hold is by its
        // release. Only a yes delivers a reply; the other gates below still apply.
        $confirmedRecently = DB::table('chat_prompts')
            ->where('kind', 'confirm_reply')
            ->where('answer', 'yes')
            ->whereNotNull('heldchatmsgid')
            ->where('answered_at', '>=', $startTime)
            ->pluck('heldchatmsgid')
            ->all();

        // A message held for chat review is delivered when a moderator approves it, which leaves chat_messages.date alone
        // and can be hours later, so it is admitted by the time of the approval, as a released hold is by its release.
        // The approval's time is only in its log row, written by approveChatMessage in iznik-server-go/chat/chatmessage.go
        // with this exact text; the (timestamp, type, subtype) index answers it. Without this a reply approved more than
        // the look-back after it was written was never mailed: 4 of 502 approved in the week to 2026-11-10.
        $approvedRecently = DB::table('logs')
            ->where('timestamp', '>=', $startTime)
            ->where('type', 'Chat')
            ->where('subtype', 'Approved')
            ->pluck('text')
            ->map(fn ($text) => preg_match('/^Chat message (\d+) approved$/', (string) $text, $m) ? (int) $m[1] : null)
            ->filter()
            ->all();

        $releasedRecently = array_values(array_unique(array_merge($releasedRecently, $lockdownReleasedRecently, $confirmedRecently, $approvedRecently)));
        $this->releaseAdmitted = array_flip($releasedRecently);

        $query = ChatMessage::query()
            ->join('chat_rooms', 'chat_messages.chatid', '=', 'chat_rooms.id')
            ->join('users', 'chat_messages.userid', '=', 'users.id')
            ->where('chat_rooms.chattype', $chatType)
            ->where('chat_messages.date', '<=', $endTime)
            ->where(function ($q) use ($startTime, $releasedRecently) {
                $q->where('chat_messages.date', '>=', $startTime);
                if (! empty($releasedRecently)) {
                    $q->orWhereIn('chat_messages.id', $releasedRecently);
                }
            })
            ->where('chat_messages.deleted', 0)
            ->whereNull('users.deleted')
            ->select('chat_messages.*');

        // Rippling-out held replies (#3): an external reply held because the post hasn't
        // yet rippled to the replier's area must not be emailed to the poster. Enforced via
        // the rippling_held_replies delivery gate — NOT chat_messages.reviewrequired (that
        // bit is shared with the spam/mod hold). Until any reply is held the table is empty,
        // so the gate is always true and nothing changes.
        // Inlined equivalent of RippleReplyService::deliveryGateSql('chat_messages.id').
        $query->whereNotExists(function ($q) {
            $q->from('rippling_held_replies as cmr')
                ->whereColumn('cmr.chatmsgid', 'chat_messages.id')
                ->where('cmr.status', '<>', 'released');
        });

        // For User2User chats, only include reviewed messages. The question Freegle asks a replier about a reply
        // (chat_prompts kind confirm_reply) is the one exception while it is open: it is written unsuccessful so that
        // the poster is told nothing of it, and it is for the replier alone (getMembersToNotify), who is mailed about it
        // as about any chat message. Without that the replier who leaves the chat never learns of the question, and the
        // reply is dropped three days later with nobody told.
        if ($chatType === ChatRoom::TYPE_USER2USER) {
            // Held messages are not emailed, unless the warn-not-hold experiment is on, in
            // which case the mail carries a warning in place of the text
            // (ChatNotification::prepareMessage).
            if (\App\Support\ChatWarnNotHold::enabled()) {
                // Only a hold for something in the text is delivered.
                $query->where(function ($q) {
                    $q->where('chat_messages.reviewrequired', 0)
                        ->orWhere(function ($held) {
                            $held->whereIn('chat_messages.reportreason', \App\Support\ChatWarnNotHold::DELIVERED);
                        });
                });
            } else {
                $query->where('chat_messages.reviewrequired', 0);
            }
            $query->where('chat_messages.processingrequired', 0)
                ->where(function ($q) {
                    $q->where('chat_messages.processingsuccessful', 1)
                        ->orWhereExists(function ($open) {
                            $open->select(DB::raw(1))
                                ->from('chat_prompts as cq')
                                ->whereColumn('cq.chatmsgid', 'chat_messages.id')
                                ->where('cq.kind', 'confirm_reply')
                                ->whereNotNull('cq.userid')
                                ->whereNull('cq.answered_at')
                                ->where(function ($live) {
                                    $live->whereNull('cq.expires_at')->orWhere('cq.expires_at', '>', now());
                                });
                        });
                });
        }

        if (! $forceAll) {
            $query->where('chat_messages.mailedtoall', 0)
                ->where('chat_messages.seenbyall', 0)
                ->where('chat_messages.reviewrejected', 0);
        }

        if ($chatId) {
            $query->where('chat_rooms.id', $chatId);
        }

        $rows = $query->orderBy('chat_messages.id', 'asc')
            ->with(['chatRoom', 'user', 'refMessage'])
            ->get();

        // Collapse duplicate rows created for a single send. A single chat
        // send occasionally inserts two (or more) identical chat_messages
        // rows ~1s apart (double-submit / retry with no dedup guard at
        // insert). Because we email once per row, each duplicate would send
        // its own notification - the "two copies of one message, seconds
        // apart" reports. V1's chatdups cron (now cleanup:chat-duplicates)
        // deletes them keyed on chatid+message+refmsgid, but it runs only
        // every 2h whereas this notifier runs within ~30s of a send, so it
        // always loses the race. Dedup here on the same key, keeping the
        // lowest id (the query is ordered id asc, so the first occurrence is
        // kept - the row whose notification advances the roster). Only rows
        // within a few seconds of the kept row are one send: the same reply
        // sent minutes later is a new message and keeps its own email.
        $keptByKey = [];
        $kept = $rows->filter(function (ChatMessage $message) use (&$keptByKey) {
            $key = implode('|', [
                $message->chatid,
                $message->userid,
                $message->type,
                md5((string) $message->message),
                $message->refmsgid ?? '',
            ]);

            $previous = $keptByKey[$key] ?? null;

            if ($previous !== null && $message->date !== null && $previous->date !== null
                && abs($message->date->getTimestamp() - $previous->date->getTimestamp()) <= self::DUPLICATE_ROW_SECONDS) {
                return false;
            }

            $keptByKey[$key] = $message;

            return true;
        })->values();

        // The collapsed rows are left unmailed in the database, so the next pass would select the first of them
        // again and mail it as a new message. Mark them done: the kept row's notification stands for the send.
        if (! $dryRun) {
            $collapsedIds = $rows->pluck('id')->diff($kept->pluck('id'))->values()->all();

            if (! empty($collapsedIds)) {
                DB::table('chat_messages')->whereIn('id', $collapsedIds)->update(['mailedtoall' => 1]);
            }
        }

        return $kept;
    }

    /**
     * Process a single message and send notifications to relevant users.
     */
    protected function processMessage(ChatMessage $message, string $chatType, bool $forceAll, bool $dryRun = false): int
    {
        $notified = 0;
        $chatRoom = $message->chatRoom;

        if (! $chatRoom) {
            return 0;
        }

        // Get members who need to be notified about this message.
        $membersToNotify = $this->getMembersToNotify($chatRoom, $message, $forceAll);

        foreach ($membersToNotify as $roster) {
            try {
                $sendingTo = $roster->user;
                if (! $sendingTo || ! $sendingTo->email_preferred) {
                    continue;
                }

                // Check if we should notify this user about this message.
                if (! $this->shouldNotifyUser($sendingTo, $message, $chatRoom, $chatType, $roster->isModerator ?? false)) {
                    continue;
                }

                // A late mail: the recipient's mark is already past this message, so the ordinary claim below cannot
                // take it. It is owed only if no notification for it was ever built for this recipient. It is asked
                // before the lockdown and suppression checks, so that a message already mailed is not counted as
                // held or owed to a recipient who has it. A recipient who is not mailed at all, or is held, has
                // nothing claimed and is looked at again on the next pass.
                $late = (bool) ($roster->lateMail ?? false);
                if ($late && ! $this->lateMailOwed($message, (int) $sendingTo->id)) {
                    continue;
                }

                // Lockdown holds `email` (plan 2026-09-27-lockdown-switch.md, section 11.7):
                // deliberately AFTER the preference check above, for the same reason as the
                // suppression check below - a member who has chat notifications off was never
                // getting this mail, so there is nothing here to defer.
                //
                // Stops without touching chat_roster.lastmsgemailed, so this message is still
                // unmailed on the next run: nothing is dropped, and once email resumes the
                // ordinary claim-then-send path above picks it up exactly as if it were new.
                //
                // Counted once per pass over this recipient, not once per member-mail - unlike
                // mail_suppressed_counts below, which exists to drive an accurate one-off
                // catch-up and so guards against recounting the same held mail on every run,
                // deferred:chat is a coarser "how much of this loop's work is being held right
                // now" signal, expected to move every time the loop runs while email is held.
                $lockdown = app(\App\Services\Lockdown\LockdownService::class);
                $lockdown->ack('mail-loops');
                if ($lockdown->held('email')) {
                    $lockdown->count('deferred:chat');
                    continue;
                }

                // The member's provider is refusing our mail. Deliberately
                // AFTER the preference check: someone who has chat
                // notifications turned off was never going to get this email,
                // so recording it as owed would earn them a "you have unread
                // messages" catch-up they never asked for.
                //
                // Skips without touching chat_roster.lastmsgemailed, so the
                // watermark stays where it is and the catch-up can still see
                // there are unread messages. These are never replayed
                // individually - a stack of days-old notifications arriving
                // at once is its own harm - they become one summary instead.
                //
                // The message id is passed as the per-mail identity. Because this
                // path deliberately does not advance the watermark, the same unread
                // messages come round again on every run; without an identity the
                // counter recorded each pass as another held mail and reached 10,777
                // for one member in 106 minutes on 2026-08-20.
                if (app(\App\Services\Mail\MailSuppressionService::class)
                    ->shouldSkip($sendingTo->email_preferred, (int) $sendingTo->id, 'chat', (int) $message->id)) {
                    continue;
                }

                // Get the sender in the conversation.
                // For Mod2Mod, the sender is always the message author.
                // For User2User/User2Mod:
                //   - If this is a copy-to-self (recipient is the message author), use the message author.
                //   - For a User2Mod moderator recipient, use the message author: the chat's other
                //     user is the member, but the author may be another moderator.
                //   - Otherwise, use the "other" user in the chat.
                if ($chatType === ChatRoom::TYPE_MOD2MOD) {
                    $sendingFrom = $message->user;
                } elseif ($message->userid === $sendingTo->id) {
                    // Copy-to-self: recipient is the message author, so sender should be themselves.
                    $sendingFrom = $message->user;
                } elseif ($chatType === ChatRoom::TYPE_USER2MOD && $sendingTo->id !== $chatRoom->user1) {
                    $sendingFrom = $message->user;
                } elseif ($message->type === ChatMessage::TYPE_PROMPT
                    && ! in_array($message->userid, [$chatRoom->user1, $chatRoom->user2], true)) {
                    // A question from Freegle in a chat between two members is from Freegle, not from the other member.
                    $sendingFrom = $message->user;
                } else {
                    $sendingFrom = $this->getOtherUser($chatRoom, $sendingTo);
                }

                if ($dryRun) {
                    Log::info('Dry run: would send chat notification', [
                        'chat_id' => $chatRoom->id,
                        'message_id' => $message->id,
                        'to_user' => $sendingTo->id,
                    ]);
                } else {
                    // CLAIM BEFORE SENDING. This used to send first and advance the
                    // watermark afterwards, which is only safe if the second write
                    // cannot fail. It can: on 2026-08-24, while db3 was desynced for a
                    // table rebuild and ~1,800 commits were blocked, the mail went out
                    // and the watermark write timed out, so every subsequent run found
                    // the same message unnotified and sent it again. Two members
                    // received the same notification 258 and 247 times in 50 minutes.
                    //
                    // Advancing the watermark first inverts the failure mode. A
                    // conditional UPDATE is the claim: it only moves lastmsgemailed
                    // forward from below this message, so two concurrent runs cannot
                    // both claim it, and a claim that affects no rows means someone
                    // else already has it. If the claim times out we send nothing.
                    //
                    // That trade is deliberate: the cost of a lost claim is ONE missed
                    // notification, which the unread catch-up summary already covers,
                    // against hundreds of duplicates for the same member. Prefer
                    // at-most-once wherever the side effect leaves our control.
                    //
                    // A late mail is claimed in chat_late_mails instead, and leaves the mark where it is: moving
                    // it back to this message would replay everything after it.
                    $claimed = $late
                        ? $this->claimLateMail($message, (int) $sendingTo->id)
                        : ChatRoster::where('chatid', $chatRoom->id)
                            ->where('userid', $sendingTo->id)
                            ->where(function ($q) use ($message) {
                                $q->whereNull('lastmsgemailed')
                                    ->orWhere('lastmsgemailed', '<', $message->id);
                            })
                            ->update([
                                // lastmsgnotified is used by V1's push notification cron
                                // (notification_chaseup.php) to avoid re-notifying users for
                                // messages already handled by email.
                                'lastmsgemailed' => $message->id,
                                'lastmsgnotified' => $message->id,
                            ]);

                    if (! $claimed) {
                        continue;
                    }

                    // Send the notification email.
                    $this->sendNotificationEmail(
                        $sendingTo,
                        $sendingFrom,
                        $chatRoom,
                        $message,
                        $chatType
                    );

                    // Update message mailedtoall if all members have been notified.
                    $this->updateMailedToAll($message);
                }

                $notified++;

                Log::info('Sent chat notification', [
                    'chat_id' => $chatRoom->id,
                    'message_id' => $message->id,
                    'to_user' => $sendingTo->id,
                    'from_user' => $sendingFrom?->id,
                ]);
            } catch (\Exception $e) {
                Log::error("Error notifying user {$roster->userid} for message {$message->id}: ".$e->getMessage());
            }
        }

        return $notified;
    }

    /**
     * Get members who need to be notified about a specific message.
     *
     * For User2User chats: both users are in the roster, we notify those who haven't been mailed.
     * For User2Mod chats: we notify the member (user1) from roster, AND all group moderators.
     * For Mod2Mod chats: all mods are in the roster, we notify those who haven't been mailed.
     *
     * Users who have blocked the chat (status = 'Blocked') are excluded from notifications.
     */
    protected function getMembersToNotify(ChatRoom $chatRoom, ChatMessage $message, bool $forceAll): Collection
    {
        $results = collect();

        // A message a release event admitted (see $releaseAdmitted) may be owed to a recipient whose mark is already
        // past it, because a later message was mailed while it was held. Those recipients come back flagged lateMail.
        $lateOk = ! $forceAll && isset($this->releaseAdmitted[(int) $message->id]);

        // Mod2Mod: All mods in the chat are in the roster.
        if ($chatRoom->chattype === ChatRoom::TYPE_MOD2MOD) {
            $query = ChatRoster::where('chatid', $chatRoom->id)
                ->notBlocked()
                ->with('user');

            if (! $forceAll && ! $lateOk) {
                $query->where(function ($q) use ($message) {
                    $q->whereNull('lastmsgemailed')
                        ->orWhere('lastmsgemailed', '<', $message->id);
                });
            }

            return $query->get()
                ->filter(fn ($roster) => $this->rosterOwed($roster, $message, $forceAll, $lateOk))
                ->map(function ($roster) {
                    $roster->isModerator = true;

                    return $roster;
                })
                ->values();
        }

        if ($chatRoom->chattype === ChatRoom::TYPE_USER2MOD) {
            // User2Mod: Get member from roster.
            $memberRoster = ChatRoster::where('chatid', $chatRoom->id)
                ->where('userid', $chatRoom->user1)
                ->notBlocked()
                ->with('user')
                ->first();

            if ($memberRoster) {
                if ($this->rosterOwed($memberRoster, $message, $forceAll, $lateOk)) {
                    $memberRoster->isModerator = false;
                    $results->push($memberRoster);
                }
            }

            // A message from Freegle itself (TakedownService::tell) is for the member alone.
            // The volunteers did not write it and have nothing to answer.
            if (app(FreegleUserService::class)->isSystemUser((int) $message->userid)) {
                return $results;
            }

            // User2Mod: Get national moderators. ChatRoom::getOrCreateUser2Mod() seeds the
            // roster with every current moderator at creation time, but the moderator pool
            // can change afterwards, so re-check against the live systemrole list here too.
            $modUserIds = User::whereIn('systemrole', [
                User::SYSTEMROLE_MODERATOR,
                User::SYSTEMROLE_SUPPORT,
                User::SYSTEMROLE_ADMIN,
            ])->pluck('id');

            foreach ($modUserIds as $modUserId) {
                // Ensure mod is in roster (so we can track what we've mailed).
                $roster = ChatRoster::firstOrCreate(
                    ['chatid' => $chatRoom->id, 'userid' => $modUserId],
                    ['lastmsgseen' => null, 'lastmsgemailed' => null]
                );

                // Load the user relationship.
                $roster->load('user');

                // Skip mods who have closed or blocked this chat — V1 PHP also
                // skips these via the status filter in unseenCountForUser().
                if (in_array($roster->status, [ChatRoster::STATUS_CLOSED, ChatRoster::STATUS_BLOCKED])) {
                    continue;
                }

                // Check if we need to notify this moderator.
                if ($this->rosterOwed($roster, $message, $forceAll, $lateOk)) {
                    $roster->isModerator = true;
                    $results->push($roster);
                }
            }

            return $results->unique('userid');
        }

        // User2User: Use standard roster-based logic.
        // Only notify the actual chat participants (user1/user2), not mods who may have
        // added mod notes to the chat. See the legacy V1 PHP getMembersStatus().
        $query = ChatRoster::where('chatid', $chatRoom->id)
            ->whereIn('userid', [$chatRoom->user1, $chatRoom->user2])
            ->notBlocked()
            ->with('user');

        // A reply question the poster has not been shown goes to the replier it was asked of and to nobody else.
        $askedOnly = $message->type === ChatMessage::TYPE_PROMPT ? ChatMessage::questionAskedOnlyOf((int) $message->id) : null;
        if ($askedOnly !== null) {
            $query->where('userid', $askedOnly);
        }

        if (! $forceAll && ! $lateOk) {
            // Only get members who haven't been mailed this message yet.
            $query->where(function ($q) use ($message) {
                $q->whereNull('lastmsgemailed')
                    ->orWhere('lastmsgemailed', '<', $message->id);
            });
        }

        return $query->get()
            ->filter(fn ($roster) => $this->rosterOwed($roster, $message, $forceAll, $lateOk))
            ->map(function ($roster) {
                $roster->isModerator = false;

                return $roster;
            })
            ->values();
    }

    /**
     * Whether a roster row is owed this message, and whether it is owed late.
     *
     * Ordinary: the recipient's mark is below the message. Late: the message was admitted by a release event, the mark
     * is above it (a later message was mailed first) and the recipient is not the author. A mark equal to the message
     * is not late: it is what the ordinary claim leaves, so the message is already taken. The mark is never moved for
     * a late mail, so later messages are not replayed; processMessage() decides whether the late mail is really owed.
     * Sets $roster->lateMail.
     */
    protected function rosterOwed(ChatRoster $roster, ChatMessage $message, bool $forceAll, bool $lateOk): bool
    {
        $roster->lateMail = false;
        $mark = $roster->lastmsgemailed;

        if ($forceAll || $mark === null || (int) $mark < (int) $message->id) {
            return true;
        }

        if ($lateOk && (int) $mark > (int) $message->id && (int) $roster->userid !== (int) $message->userid) {
            $roster->lateMail = true;

            return true;
        }

        return false;
    }

    /**
     * Whether a late mail of this message to this recipient is still owed: no chat notification for it was ever
     * generated for them. The evidence is the email_tracking row that building the mail writes, with the chat and
     * message ids, so it covers mail sent before this check existed. With tracking switched off there is no evidence,
     * and a late mail is never sent rather than guessed at.
     */
    protected function lateMailOwed(ChatMessage $message, int $userId): bool
    {
        if (! config('freegle.mail.tracking_enabled', true)) {
            return false;
        }

        $key = $message->id.'-'.$userId;

        if (isset($this->lateSettled[$key])) {
            return false;
        }

        $mailed = DB::table('email_tracking')
            ->where('userid', $userId)
            ->where('email_type', 'ChatNotification')
            ->where('metadata->chat_id', (int) $message->chatid)
            ->where('metadata->message_id', (int) $message->id)
            ->exists();

        if ($mailed) {
            $this->lateSettled[$key] = true;
            if (count($this->lateSettled) > 5000) {
                $this->lateSettled = [$key => true];
            }
        }

        return ! $mailed;
    }

    /**
     * Whether any recipient is still owed a late mail of a release-admitted message.
     */
    protected function lateMailStillOwed(ChatMessage $message): bool
    {
        if (! isset($this->releaseAdmitted[(int) $message->id])) {
            return false;
        }

        $marked = ChatRoster::where('chatid', $message->chatid)
            ->where('userid', '<>', $message->userid)
            ->where('lastmsgemailed', '>', $message->id)
            ->pluck('userid');

        foreach ($marked as $userId) {
            if ($this->lateMailOwed($message, (int) $userId)) {
                return true;
            }
        }

        return false;
    }

    /**
     * Claim a late mail. The unique key on (chatmsgid, userid) makes this atomic: only one caller ever gets true.
     */
    protected function claimLateMail(ChatMessage $message, int $userId): bool
    {
        $claimed = DB::table('chat_late_mails')->insertOrIgnore([
            'chatmsgid' => $message->id,
            'userid' => $userId,
            'created' => now(),
        ]) === 1;

        $this->lateSettled[$message->id.'-'.$userId] = true;

        return $claimed;
    }

    /**
     * Check if a user should be notified about a specific message.
     *
     * @param  User  $user  The user to potentially notify
     * @param  ChatMessage  $message  The message to notify about
     * @param  ChatRoom  $chatRoom  The chat room
     * @param  string  $chatType  The chat type (User2User, User2Mod, etc.)
     * @param  bool  $isModerator  Whether this user is a moderator in this chat context
     */
    protected function shouldNotifyUser(User $user, ChatMessage $message, ChatRoom $chatRoom, string $chatType, bool $isModerator = false): bool
    {
        // Check if this is the user's own message.
        $isOwnMessage = $message->userid === $user->id;

        if ($isOwnMessage) {
            // Only send copy of own messages if user has this preference enabled.
            if (! $user->notifsOn(User::NOTIFS_EMAIL_MINE)) {
                return false;
            }
        }

        // For User2Mod chats:
        // - Always notify the member (user1)
        // - Notify moderators based on their notification preferences
        if ($chatType === ChatRoom::TYPE_USER2MOD) {
            if ($chatRoom->user1 === $user->id) {
                // Always notify the member.
                return true;
            }

            if ($isModerator) {
                // Notify moderator based on their email notification preferences.
                // Mods might have notifications off, in which case we don't bother them.
                return $user->notifsOn(User::NOTIFS_EMAIL);
            }
        }

        // For Mod2Mod chats:
        // - All participants are moderators
        // - Notify based on their email notification preferences for the group
        if ($chatType === ChatRoom::TYPE_MOD2MOD) {
            return $user->notifsOn(User::NOTIFS_EMAIL);
        }

        // TN users always get notifications.
        if ($user->isTN()) {
            return true;
        }

        // Check user's notification preferences.
        return $user->notifsOn(User::NOTIFS_EMAIL);
    }

    /**
     * Get the other user in a chat room.
     */
    protected function getOtherUser(ChatRoom $chatRoom, User $currentUser): ?User
    {
        if ($chatRoom->user1 === $currentUser->id) {
            return User::find($chatRoom->user2);
        }

        return User::find($chatRoom->user1);
    }

    /**
     * Get previous messages for context (up to 3 messages before the current one).
     */
    protected function getPreviousMessages(
        ChatRoom $chatRoom,
        ChatMessage $currentMessage,
        int $limit = 3
    ): Collection {
        return ChatMessage::where('chatid', $chatRoom->id)
            ->where('id', '<', $currentMessage->id)
            ->where('date', '>=', now()->subDays(90))
            ->where('reviewrejected', 0)
            ->where('deleted', 0)
            ->whereHas('user', function ($q) {
                $q->whereNull('deleted');
            })
            ->orderBy('id', 'desc')
            ->limit($limit)
            ->with(['user', 'refMessage'])
            ->get()
            // Drop duplicate copies of the current message. Duplicate chat rows
            // are occasionally created for a single send; V1's chatdups cron
            // (keyed on chatid+message+refmsgid) deletes them, but a notification
            // can race ahead of that cleanup and would otherwise repeat the
            // current message under "Earlier in this conversation".
            ->reject(function (ChatMessage $message) use ($currentMessage) {
                return $message->userid === $currentMessage->userid
                    && $message->message === $currentMessage->message
                    && $message->refmsgid === $currentMessage->refmsgid;
            })
            ->reverse()
            ->values();
    }

    /**
     * Send a notification email to a user.
     */
    protected function sendNotificationEmail(
        User $sendingTo,
        ?User $sendingFrom,
        ChatRoom $chatRoom,
        ChatMessage $message,
        string $chatType
    ): void {
        // Get previous messages for context.
        $previousMessages = $this->getPreviousMessages($chatRoom, $message);

        $mailable = new ChatNotification(
            $sendingTo,
            $sendingFrom,
            $chatRoom,
            $message,
            $chatType,
            $previousMessages
        );

        // Spooler is always available via container; the constructor only
        // accepts a nullable instance for legacy direct instantiation in
        // tests. Resolve from the app to keep that path safe too.
        $spooler = $this->spooler ?? app(EmailSpoolerService::class);
        $spooler->spool($mailable, $sendingTo->email_preferred, 'chat');
    }

    /**
     * Send a "waiting for reply" chase-up email to a user who is expected to
     * reply in a User2User chat. Reuses the standard chat-notification email
     * (same template, previous-message context and threading) with the subject
     * prefixed "WAITING FOR REPLY:".
     *
     * Mirrors the legacy V1 PHP ChatRoom::chaseupExpected() behaviour,
     * which constructs the ordinary user2user notification but prefixes the
     * subject. Used by ChatChaseupExpectedService / chats:chaseup-expected.
     */
    public function sendChaseupExpected(
        User $sendingTo,
        ?User $sendingFrom,
        ChatRoom $chatRoom,
        ChatMessage $message
    ): void {
        $previousMessages = $this->getPreviousMessages($chatRoom, $message);

        $mailable = new ChatNotification(
            $sendingTo,
            $sendingFrom,
            $chatRoom,
            $message,
            ChatRoom::TYPE_USER2USER,
            $previousMessages,
            waitingForReply: true
        );

        $spooler = $this->spooler ?? app(EmailSpoolerService::class);
        $spooler->spool($mailable, $sendingTo->email_preferred, 'chat');
    }

    /**
     * Whether a chase-up should be held back because the recipient's provider
     * is refusing our mail.
     *
     * Asked by the caller rather than swallowed here, because
     * ChatChaseupExpectedService remembers the message as chased once it sends -
     * and a chase-up we never sent must not count as one we did, or the member
     * is recorded as having been reminded when they were not.
     */
    public function chaseupSuppressed(User $sendingTo, ?int $mailKey = null): bool
    {
        // $mailKey is the chat message being chased. Like the notification path
        // above, this skips WITHOUT remembering the message as chased, so the
        // same expectation comes round on every run; without an identity the
        // held-mail counter recorded each pass as another withheld mail.
        return app(\App\Services\Mail\MailSuppressionService::class)
            ->shouldSkip($sendingTo->email_preferred, (int) $sendingTo->id, 'chat', $mailKey);
    }

    /**
     * Update the mailedtoall flag if all roster members have been notified.
     */
    protected function updateMailedToAll(ChatMessage $message): void
    {
        // Check if all roster members have been mailed this message.
        $notMailedCount = ChatRoster::where('chatid', $message->chatid)
            ->where(function ($q) use ($message) {
                $q->whereNull('lastmsgemailed')
                    ->orWhere('lastmsgemailed', '<', $message->id);
            })
            ->count();

        // A recipient who is owed a late mail has a mark above the message, so the count above misses them. While one
        // is still owed the flag stays 0, or the message would not be selected again and their mail would be lost.
        if ($notMailedCount === 0 && ! $this->lateMailStillOwed($message)) {
            $message->update(['mailedtoall' => 1]);
        }
    }
}
