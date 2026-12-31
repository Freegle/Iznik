<?php

namespace Tests\Unit\Services\TrashNothing;

use App\Services\Mail\Incoming\IncomingMailService;
use App\Services\TrashNothing\Ingestion\ChatMessageIngestionService;
use App\Services\TrashNothing\Ingestion\GroupPostIngestionService;
use App\Services\TrashNothing\Ingestion\TnChatAddress;
use PHPUnit\Framework\Attributes\DataProvider;
use ReflectionClass;
use ReflectionMethod;
use Tests\TestCase;

/**
 * Guards the hand-maintained mirror between the two TN post-ingestion paths.
 *
 * GroupPostIngestionService is a deliberate line-by-line reimplementation of
 * IncomingMailService::handleGroupPost() + ::createGroupPostMessage() — see
 * that class's docblock. Nothing in the language or the type system ties the
 * two together, so a fix applied to the email path and not mirrored is
 * invisible: it compiles, the suite is green, and TN posts quietly diverge
 * from every other post on the site.
 *
 * tn:parity-check is the thorough answer, but it is an on-demand command that
 * needs live TN data and a disposable database — nobody runs it on a routine
 * PR, and once the cutover flag is on it is tn:verify-email-coverage (coverage
 * only, not behaviour) that runs on a schedule. This test is the cheap
 * always-on half: it does not check that the mirror is CORRECT, only that
 * nobody changed one side without looking at the other.
 *
 * WHEN THIS TEST FAILS you have edited the email path. Do this:
 *   1. Decide whether the change also applies to the API path. Most do.
 *   2. If so, make the matching change in GroupPostIngestionService.
 *   3. Re-pin the digest below to the value the failure message prints.
 *   4. If the change was comment-only or cosmetic, just re-pin — the
 *      normalisation below already drops whole-line // comments and blank
 *      lines, so a digest change means real code moved.
 *
 * Re-pinning without step 1 defeats the whole point. It takes ten seconds to
 * check; a silently unmirrored fix costs a lot more than that to find later.
 */
class EmailPathMirrorDriftTest extends TestCase
{
    /**
     * Digest of each mirrored email-path method, normalised as below.
     *
     * Regenerate with the value printed by this test's failure message.
     */
    private const PINNED_DIGESTS = [
        // Re-pinned for the merge of master, after doing step 1 above rather than
        // skipping it. What master changed in the email path since this branch left it:
        //
        //  - 30fb3a827, a second delivery of the same TN email for a group is a no-op
        //    instead of an exception logged as an error. The API path does not need it:
        //    it already skips a post it has ingested for that group (the idempotency
        //    check in GroupPostIngestionService::ingest, "reason=duplicate").
        //  - 1fe4f0630, routing a cross-post email scopes its updates to that group's
        //    own row (Discourse 10142). The API path does not need it either: it skips
        //    TN's per-group copies outright ("reason=crosspost") and ingests only the
        //    source post, so there is never a second arrival to race with.
        //  - The rest are subscribe-mail and canon/backwards fixes, which are in the
        //    address-matching path, not in post ingestion.
        //
        // This branch's own edit to the method is TN-SYNC-TRACE logging, which the API
        // path already emits.
        //
        // Re-pinned on 25 September: the approval update now skips a copy marked
        // messages_groups.needs_moderator, which only a moderator's Approve clears.
        // The API mirror's approval update carries the same guard.
        //
        // Re-pinned for the deep review of incoming mail. Two edits, step 1 done for each:
        //
        //  - A member blocked from posting (PROHIBITED) is dropped before the spam, unmapped and
        //    worry-word routes. The API path has the same fix, in the same place.
        //  - A post that left no message behind is no longer reported as Pending or IncomingSpam:
        //    an error when saving failed, a drop when the mail had already been saved. The API
        //    path keeps its own outcome for this (see the messageId null branch in ingest()), which
        //    tn:parity-check compares; it is left alone until that comparison is reviewed.
        'handleGroupPost'         => '4e4324952c05901a35bb7e0b1746dc7ff0f6ef4ce807d8c6d070c09b7c2dd68f',
        // Re-pinned on 21 September: createGroupPostMessage now checks that the
        // location id the spatial index hands back still exists in `locations`
        // before writing it to users.lastlocation, and ingests without a location
        // when it does not. That is the guard the API mirror already had
        // (GroupPostIngestionService, "LOCATION-STALE"); without it a stale id
        // failed the foreign key and lost the whole post.
        //
        // Re-pinned on 1 October: a TN member's lastlocation is only filled in by a
        // post when it is empty, because TN is the master for it. The API mirror makes
        // the same check.
        //
        // Re-pinned for the deep review of incoming mail: the method now records that saving
        // failed, so handleGroupPost can tell a failure from a repeat delivery. The API path
        // reports a failed save through its own return value, so nothing is mirrored.
        //
        // Re-pinned for the decisions on incoming mail: the writes moved into writeGroupPost, run in
        // one transaction that createGroupPostMessage opens, and a transient database error is
        // thrown on. The API path writes row by row and does not mirror this; TrashNothing posts
        // arrive through the API now, and the email path for them is not kept in step.
        'createGroupPostMessage'  => '4df9c65810c7937ad8b621b963a880fdbc214c5dcd5b3e2d3b6042e921867270',
        // The body of createGroupPostMessage, which holds the message, group, history and log writes.
        'writeGroupPost'          => '21bd6517ef8b590df9a801ea6e8c2eda94e1d4abd484833883243eb5f4d698d8',

        // TN chat messages: mirrored in ChatMessageIngestionService (and the gate's predicate), per
        // plans/2026-11-12-tn-api-chat-ingestion.md 4.3. Pinned when the mirror was written.
        // Both re-pinned on 30 December: the email path now adds the sending address to an account only when
        // it is another alias of the same TN username. The API path adds none, and needs no change.
        // Re-pinned on 31 December: a reply into a chat with the volunteers needs its member or a current
        // moderator of the community. The API path needs no change: its writer is always the TN member,
        // and a TN account is never a moderator.
        'handleChatNotificationReply' => 'ee19c2c84dcd2b66cef19ab9f3b84cfe520f5440b57954b1c358e0f03af90694',
        'handleDirectMail'            => 'fafc2d698aa33c83ca961f32f2faa7f003d161aac0a75950a6a1d6f2fa1406d6',
        // Re-pinned on 23 December: spam from an account that belongs to no community is dropped, and a flag
        // keyword no longer counts as spam there. The API path needs neither: it only ever flags mail to
        // the volunteers, because its senders are all TN members, whom the email path does not drop either.
        'handleVolunteersMessage'     => 'b012e9a5272c4cef20dcbd1d7e39ff3326486b012510a6574fcf08f477c480af',
        //
        // Re-pinned on 3 December for master's e3fee86219: an email delivered twice with one
        // Message-ID is made into one chat message, not two. The API path needs no change: it is
        // idempotent on TN's chat message id (chat_messages_tn, "reason=duplicate", plan 3.4), so a
        // record read twice is written once.
        //
        // Re-pinned on 18 December for #2143: photos sent in the same email as a held reply are held
        // with it (RippleReplyService::holdPhotos). The API path needs no change: TN chat records
        // carry no photos that become separate chat messages.
        'createChatMessageFromEmail'  => '44d9d95e7cf969b6dec4b5ac5bf9b815f1294de4b98af55439eff36b4af8f72f',
        'findRefMessage'              => 'e68355ad9a5e3313b6959bc01328f2c7bbe87fb3d414a81149dc021fafdc324e',
        'chatIsClosedToModerator'     => '8e633855b20b4c66171948de6398a2375bdb0a2dbd0f21d93f01be3fc1a105ab',
        'isUserInChat'                => 'a8cbc4861a373eee9a65bac460f9da100901337ca43356e539d0491980d3ea31',
        'trackEmailReply'             => 'c24176b0a0690f4d89fb706e7aa59f1caeb62d74a6597e6ed1d8d6024a67c687',
        'getOrCreateUserChat'         => '7170eaec0a5f8bb8c83e420103cf4b0126e45c88bdabdb5c1cac36a411b08aec',
        'holdReplyIfOutsideReach'     => 'f62c99a04fe46f31a82a9cf834be1558342addf8abdae5d459cdce67685101d7',
        'resolveReplierLatLng'        => '8b1792afdd9d9039e361a739878b57df5006f190f31c321e991976c54e1b9f43',
        'mapReportReason'             => '795492c5a676e27ee88127b1011d293dd3db48fc547315b692e49008045b6f1b',
        'isKnownSpammer'              => '03748f5a653ed3e37a1d0f2a66fc09babf4f7513a9e3d1b354a548c6f124d313',
        'isReadReceipt'               => 'ae56f409fa091f9959af06f8052106e8a93a10d833277ee100d3e32ef2868587',
        // How the chat feed's to_email is read: route()'s phase order (TnChatAddress), the recipient
        // a member address names, and the community a volunteers address names.
        'route'                       => '5b0d0e5b57683a6a5bfbf4eed303afd91f0cea3f9165f90519a1f466685658b0',
        //
        // handleDirectMail, handleVolunteersMessage and findUserByEmail were re-pinned for the decisions
        // on incoming mail, with step 1 done: a sender's From is never read as an id address, and mail to
        // the volunteers from a stranger that is not spam makes an account and opens the chat. The chat
        // API path takes the recipient from the address's id (that is still read) and the sender from
        // TN's own member, so neither change applies there.
        //
        // findUserByEmail re-pinned on 30 December, with step 1 done: an address is matched at its own domain
        // only. Both paths now look the mailbox up through UserEmail::forMailbox, so the API path has the
        // same rule. The addresses TN names are at our own domain and TN's aliases share theirs, so neither
        // changes.
        'findUserByEmail'             => '9fa4a8744707d3fcd23faaaccde2e4bc9b35cd3628af19d09ad9289379592f8e',
        'findGroup'                   => '6ec3a24af58f6435baa995d5058778bfad872dab7a0dc4bfce37526aaf192b54',
    ];

    public static function mirroredMethods(): array
    {
        return array_combine(array_keys(self::PINNED_DIGESTS), array_map(fn ($m) => [$m], array_keys(self::PINNED_DIGESTS)));
    }

    /** Where each pinned email-path method is mirrored. */
    private static function mirrorOf(string $method): string
    {
        return match (true) {
            in_array($method, ['handleGroupPost', 'createGroupPostMessage', 'writeGroupPost'], true) => GroupPostIngestionService::class,
            $method === 'route' => TnChatAddress::class,
            default => ChatMessageIngestionService::class,
        };
    }

    #[DataProvider('mirroredMethods')]
    public function test_the_email_path_has_not_changed_without_the_api_mirror_being_reviewed(string $method): void
    {
        $actual = self::digestOf(IncomingMailService::class, $method);

        $this->assertSame(
            self::PINNED_DIGESTS[$method],
            $actual,
            sprintf(
                "IncomingMailService::%s() has changed.\n\n"
                . "It is mirrored by hand in %s. Check whether this change also belongs there, "
                . "make it if so, then re-pin PINNED_DIGESTS['%s'] in %s to:\n\n    %s\n",
                $method,
                self::mirrorOf($method),
                $method,
                basename(__FILE__),
                $actual,
            ),
        );
    }

    public function test_the_api_path_mirror_still_exists(): void
    {
        // A rename or removal of either side must fail loudly rather than
        // leave the digests above pinned to something nothing mirrors.
        $this->assertTrue(
            (new ReflectionClass(GroupPostIngestionService::class))->hasMethod('ingest'),
            'GroupPostIngestionService::ingest() is the API-path mirror entry point.',
        );
        $this->assertTrue(
            (new ReflectionClass(ChatMessageIngestionService::class))->hasMethod('plan'),
            'ChatMessageIngestionService::plan() is the chat mirror entry point.',
        );

        foreach (array_keys(self::PINNED_DIGESTS) as $method) {
            $this->assertTrue(
                (new ReflectionClass(IncomingMailService::class))->hasMethod($method),
                "IncomingMailService::{$method}() is pinned here but no longer exists — "
                . 'if it was renamed, update this test; if it was deleted, the API path is '
                . 'now the only implementation and this guard can go.',
            );
        }
    }

    /**
     * SHA-256 of a method's source with indentation, blank lines and whole-line
     * // comments removed, so reformatting and documentation churn do not fire
     * the guard but any change to the code itself does.
     */
    private static function digestOf(string $class, string $method): string
    {
        $reflection = new ReflectionMethod($class, $method);
        $source     = file($reflection->getFileName());
        $body       = array_slice(
            $source,
            $reflection->getStartLine() - 1,
            $reflection->getEndLine() - $reflection->getStartLine() + 1,
        );

        $significant = [];
        foreach ($body as $line) {
            $line = trim($line);
            if ($line === '' || str_starts_with($line, '//')) {
                continue;
            }
            $significant[] = $line;
        }

        return hash('sha256', implode("\n", $significant));
    }
}
