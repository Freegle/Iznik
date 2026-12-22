<?php

namespace App\Services\Mail;

use App\Models\UserEmail;
use App\Services\Mail\Incoming\BounceService;
use Illuminate\Support\Facades\Log;
use Symfony\Component\Mime\Address;
use Symfony\Component\Mime\Encoder\IdnAddressEncoder;
use Symfony\Component\Mime\Exception\ExceptionInterface;

/**
 * Classifies SMTP / mailer exceptions and records permanent bounces.
 *
 * Permanent failures (550 etc, malformed local-part, non-ASCII addresses)
 * indicate the recipient address itself is invalid and retrying will
 * never succeed — these should mark the address as bouncing so no future
 * job tries to send to it. Transient failures (connect-refused, timed-out
 * to mail-host:25 at container startup) should NOT be marked as permanent.
 *
 * Extracted from EmailSpoolerService so any direct-send path can use the
 * same classification without duplicating the regex list. (The paths this
 * once named - mail:mod-notifs, mail:engage, mail:donations:* - all went
 * through EmailSpoolerService::spool() in commit 3c8b5c6de and no longer
 * bypass the spooler.)
 *
 * Note what this class CANNOT see. These patterns match failures our own SMTP
 * client is handed when it passes a message to the relay. A provider
 * deferring the relay's onward delivery happens a hop further out, long after
 * we have been told 250 and moved on: SmtpFailureClassifier will never see a
 * Yahoo 421. That blind spot is what App\Services\Mail\Deferrals exists
 * for - it reads the relay's queue directly.
 */
class SmtpFailureClassifier
{
    /**
     * Permanent SMTP failures: recipient is invalid, will never succeed.
     * Each pattern is matched case-insensitively where the /i flag is set.
     */
    private const PERMANENT_PATTERNS = [
        // RFC 5321 permanent failure codes (5xx).
        '/\b550\b/',                          // Mailbox unavailable
        '/\b551\b/',                          // User not local
        '/\b552\b/',                          // Exceeded storage allocation
        '/\b553\b/',                          // Mailbox name not allowed
        '/\b554\b/',                          // Transaction failed
        '/\b501\s+5\.1\.3\b/',                // Bad recipient address syntax
        '/\b5\.[01]\.[13]\b/',                // Bad destination / address syntax
        '/\b5\.2\.1\b/',                      // Mailbox disabled
        // Address format errors (caught before SMTP).
        '/non-ASCII characters/i',
        '/Invalid address/i',
        '/Bad recipient address syntax/i',
        // Symfony's Mime\RfcComplianceException: thrown for addresses with
        // mojibake leading characters (e.g. U+200F RTL mark prefixed onto a
        // gmail address). Production hit this on 2026-05-16 16:50 in
        // mail:engage — the address would never deliver, so mark bouncing
        // and skip instead of crashing the per-user loop.
        '/does not comply with addr-spec of RFC 2822/i',
        ...self::UNNAMED_ADDRESS_PATTERNS,
    ];

    /**
     * Symfony refusing an address without saying which one. It may be the recipient's, or the From or
     * Reply-To: a community's own contact address, say, on an email to every member of it.
     */
    private const UNNAMED_ADDRESS_PATTERNS = [
        '/cannot be converted to an ASCII representation/i',
        '/Email address contains control characters/i',
        '/Invalid addresses: non-ASCII characters/i',
    ];

    /**
     * Transient SMTP failures: connect-refused, timed-out, etc. Worth retrying
     * (and worth logging at warning, not error, to avoid Sentry noise during
     * container-startup ordering issues).
     */
    private const TRANSIENT_PATTERNS = [
        '/Connection refused/i',
        // Symfony's TransportException formats the host as `"%s"`, e.g.
        //   `Connection to "mail-host:25" timed out.`
        // The previous `[^"]+` required at least one non-quote char between
        // `to ` and the host, so the regex didn't match and the exception
        // re-threw — production hit this on 2026-05-15 07:31 and 08:01.
        // Match the quoted host explicitly.
        '/Connection (?:to|with) "[^"]+" timed out/i',
        '/Connection could not be established/i',
        '/stream_socket_client\(\): Unable to connect/i',
        '/Connection reset by peer/i',
        '/has been closed unexpectedly/i',
        // Symfony's UnexpectedResponseException wording when the server hangs
        // up between SMTP commands and the socket returns nothing — same root
        // cause as "has been closed unexpectedly" but a different code path.
        // 2026-05-27 mail:engage hit this on MAIL FROM after EHLO completed.
        '/got empty code/i',
        '/\b421\b/',                          // Service not available
    ];

    public function isPermanent(string $errorMessage): bool
    {
        foreach (self::PERMANENT_PATTERNS as $pattern) {
            if (preg_match($pattern, $errorMessage)) {
                return true;
            }
        }
        return false;
    }

    /**
     * The recipient a permanent failure is about, or null when it is not about any of them. One
     * permanent bounce stops all mail to a member, so this must never name a member whose own
     * address is good.
     *
     * @param string[] $recipients the addresses the email was going to, the main one first
     */
    public function offendingRecipient(string $errorMessage, array $recipients): ?string
    {
        // It names the address, which can have quotes in it. When that is the sender's, no member is found for it.
        if (preg_match('/Email "(.+)" does not comply with addr-spec/is', $errorMessage, $m)) {
            return $m[1];
        }

        if (preg_match('/Invalid sender "/i', $errorMessage)) {
            return null;
        }

        // Only the answer to RCPT TO is about the recipient, and only there does Symfony expect these codes.
        // To MAIL FROM and to the message itself it expects 250 alone.
        if (preg_match('~Expected response code "([\d/]+)"~', $errorMessage, $m) && $m[1] !== '250/251/252') {
            return null;
        }

        foreach (self::UNNAMED_ADDRESS_PATTERNS as $pattern) {
            if (preg_match($pattern, $errorMessage)) {
                foreach ($recipients as $address) {
                    if (! $this->canBeAddressed($address)) {
                        return $address;
                    }
                }

                return null;
            }
        }

        return $recipients[0] ?? null;
    }

    private function canBeAddressed(string $address): bool
    {
        try {
            (new IdnAddressEncoder())->encodeString((new Address($address))->getAddress());

            // The relay takes only ASCII before the @.
            return ! preg_match('/[^\x00-\x7F].*@/', $address);
        } catch (ExceptionInterface) {
            return false;
        }
    }

    public function isTransient(string $errorMessage): bool
    {
        foreach (self::TRANSIENT_PATTERNS as $pattern) {
            if (preg_match($pattern, $errorMessage)) {
                return true;
            }
        }
        return false;
    }

    /**
     * Record a permanent bounce for the recipient via BounceService. Failures
     * to record are caught so they don't cascade into the caller's failure
     * handling.
     */
    public function recordPermanentBounce(
        string $recipientEmail,
        string $errorMessage,
        ?string $traceId = null
    ): void {
        try {
            $userEmail = UserEmail::where('email', $recipientEmail)->first();

            if ($userEmail === null) {
                Log::debug('SMTP bounce recipient not in users_emails', [
                    'email' => $recipientEmail,
                ]);
                return;
            }

            $bounceService = app(BounceService::class);
            $bounceService->recordBounce(
                $userEmail->id,
                'SMTP rejection: ' . $errorMessage,
                true,
            );

            if ($traceId !== null) {
                $bounceService->updateEmailTracking($traceId, $recipientEmail);
            }

            $suspended = $bounceService->checkAndSuspendUser($userEmail->userid);

            Log::info('Recorded SMTP bounce', [
                'email'     => $recipientEmail,
                'user_id'   => $userEmail->userid,
                'suspended' => $suspended,
            ]);
        } catch (\Throwable $e) {
            Log::error('Failed to record SMTP bounce', [
                'error'     => $e->getMessage(),
                'recipient' => $recipientEmail,
            ]);
        }
    }
}
