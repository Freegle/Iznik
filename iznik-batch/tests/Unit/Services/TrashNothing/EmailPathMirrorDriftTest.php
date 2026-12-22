<?php

namespace Tests\Unit\Services\TrashNothing;

use App\Services\Mail\Incoming\IncomingMailService;
use App\Services\TrashNothing\Ingestion\ChatMessageIngestionService;
use App\Services\TrashNothing\Ingestion\TnChatAddress;
use PHPUnit\Framework\Attributes\DataProvider;
use ReflectionClass;
use ReflectionMethod;
use Tests\TestCase;

/**
 * Guards the hand-maintained mirror between the email path and the TN chat API path.
 *
 * ChatMessageIngestionService is a deliberate line-by-line reimplementation of the email path's
 * chat handlers (see that class's docblock), and TnChatAddress reads an address in route()'s
 * phase order. Nothing in the language or the type system ties the two together, so a fix applied
 * to the email path and not mirrored is invisible: it compiles, the suite is green, and TN chat
 * messages quietly diverge from every other chat message on the site.
 *
 * tn:chat-parity-check is the thorough answer, but it needs live TN data. This test is the cheap
 * always-on half: it does not check that the mirror is CORRECT, only that nobody changed one side
 * without looking at the other.
 *
 * WHEN THIS TEST FAILS you have edited the email path. Do this:
 *   1. Decide whether the change also applies to the API path. Most do.
 *   2. If so, make the matching change in ChatMessageIngestionService (or TnChatAddress).
 *   3. Re-pin the digest below to the value the failure message prints.
 *   4. If the change was comment-only or cosmetic, just re-pin - the
 *      normalisation below already drops whole-line // comments and blank
 *      lines, so a digest change means real code moved.
 *
 * Re-pinning without step 1 defeats the whole point.
 */
class EmailPathMirrorDriftTest extends TestCase
{
    /**
     * Digest of each mirrored email-path method, normalised as below.
     *
     * Regenerate with the value printed by this test's failure message.
     */
    private const PINNED_DIGESTS = [
        // TN chat messages: mirrored in ChatMessageIngestionService (and the gate's predicate), per
        // plans/2026-11-12-tn-api-chat-ingestion.md 4.3. There is no closed-to-moderators rule and
        // no community join in findRefMessage: the chat API path has neither either.
        'handleChatNotificationReply' => 'd3984a8fc235085cf432cfc580058d6e24b8ee1817f5a8108144908b2ac6ae67',
        'handleDirectMail'            => 'ed1a2facf9611c799e84d116d7dc5470df37407be02bd4246ddedee5f0d843ff',
        'handleVolunteersMessage'     => 'b708a2a2d454a6587b88f09ef2483d0a928819d01a277a1143323f8c2304b81d',
        'createChatMessageFromEmail'  => '15069d129673bf6f101a6f94a105d03c6cd6bedb16255eaf6b9e8dc30cfae7e2',
        'findRefMessage'              => '31d82572a642cade7d350f7eeb0054aa9b39c2fa2687c2d88c896a7c36387093',
        'isUserInChat'                => 'a8cbc4861a373eee9a65bac460f9da100901337ca43356e539d0491980d3ea31',
        'trackEmailReply'             => 'c24176b0a0690f4d89fb706e7aa59f1caeb62d74a6597e6ed1d8d6024a67c687',
        'getOrCreateUserChat'         => '7170eaec0a5f8bb8c83e420103cf4b0126e45c88bdabdb5c1cac36a411b08aec',
        'holdReplyIfOutsideReach'     => 'f62c99a04fe46f31a82a9cf834be1558342addf8abdae5d459cdce67685101d7',
        'resolveReplierLatLng'        => '8b1792afdd9d9039e361a739878b57df5006f190f31c321e991976c54e1b9f43',
        'mapReportReason'             => '795492c5a676e27ee88127b1011d293dd3db48fc547315b692e49008045b6f1b',
        'isKnownSpammer'              => '03748f5a653ed3e37a1d0f2a66fc09babf4f7513a9e3d1b354a548c6f124d313',
        'isReadReceipt'               => 'ae56f409fa091f9959af06f8052106e8a93a10d833277ee100d3e32ef2868587',
        // How the chat feed's to_email is read: route()'s phase order (TnChatAddress), the recipient
        // a member address names, and the partner area a volunteers address names.
        'route'                       => '5b0d0e5b57683a6a5bfbf4eed303afd91f0cea3f9165f90519a1f466685658b0',
        'findUserByEmail'             => '05aec41d6c4d77dec6cfa9d2a9615702c7b6e5ec3135bef0171a36d8403eef33',
        'findGroup'                   => '35cb18a5a13c7ff12cec32311c5cf81cdb4084d46b628d5eecd30bb5bbd32393',
    ];

    public static function mirroredMethods(): array
    {
        return array_combine(array_keys(self::PINNED_DIGESTS), array_map(fn ($m) => [$m], array_keys(self::PINNED_DIGESTS)));
    }

    /** Where each pinned email-path method is mirrored. */
    private static function mirrorOf(string $method): string
    {
        return match (true) {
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
