<?php

namespace Tests\Unit\Support;

use App\Mail\Chat\ReferToSupportMail;
use App\Models\UserEmail;
use App\Support\SafeMail;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Log;
use Illuminate\Support\Facades\Mail;
use Symfony\Component\Mailer\Exception\InvalidArgumentException as SymfonyInvalidArgumentException;
use Symfony\Component\Mailer\Exception\TransportException as SymfonyTransportException;
use Symfony\Component\Mime\Exception\RfcComplianceException as SymfonyRfcComplianceException;
use Tests\TestCase;

class SafeMailTest extends TestCase
{
    /**
     * Permanent failure (non-ASCII local-part etc) must be caught: bounce
     * recorded for the recipient, warning logged, false returned, NO re-throw.
     */
    public function test_permanent_failure_marks_recipient_bouncing_and_returns_false(): void
    {
        [$email, $emailId] = $this->memberWithAddress('jörg.' . uniqid() . '@example.com');

        // Stub Mail::to(...)->send() to throw the same exception Symfony Mailer
        // throws for non-ASCII local-part addresses.
        Mail::shouldReceive('to')
            ->once()
            ->andReturnSelf();
        Mail::shouldReceive('send')
            ->once()
            ->andThrow(new SymfonyInvalidArgumentException(
                'Invalid addresses: non-ASCII characters not supported in local-part of email.'
            ));

        Log::spy();

        $mail = $this->makeFakeMailable();
        $delivered = SafeMail::send($mail, $email, 'Recipient Name');

        $this->assertFalse($delivered, 'permanent failure must return false, not throw');

        $this->assertNotNull($this->bouncedAt($emailId), 'the bounce is recorded against their address');

        // Logged at warning level (so it does NOT escalate to Sentry as error).
        Log::shouldHaveReceived('warning')
            ->withArgs(fn ($msg, $ctx = []) => str_contains((string) $msg, 'can never be sent'));
        Log::shouldNotHaveReceived('error');
    }

    /** The same words are used when it is the sender's address that cannot be used. */
    public function test_a_bad_sender_address_does_not_count_against_the_recipient(): void
    {
        [$email, $emailId] = $this->memberWithAddress('good.' . uniqid() . '@example.com');

        Mail::shouldReceive('to')->once()->andReturnSelf();
        Mail::shouldReceive('send')->once()->andThrow(new SymfonyInvalidArgumentException(
            'Invalid addresses: non-ASCII characters not supported in local-part of email.'
        ));

        $this->assertFalse(SafeMail::send($this->makeFakeMailable(), $email));
        $this->assertNull($this->bouncedAt($emailId));
    }

    /** @return array{0: string, 1: int} the address and its users_emails id, not bouncing */
    private function memberWithAddress(string $address): array
    {
        $emailId = $this->createTestUser()->emails->first()->id;
        DB::table('users_emails')->where('id', $emailId)->update(['email' => $address, 'bounced' => null]);

        return [$address, $emailId];
    }

    private function bouncedAt(int $emailId): ?string
    {
        return DB::table('users_emails')->where('id', $emailId)->value('bounced');
    }

    /**
     * Transient SMTP failures (mail-host hiccup mid-send: closed-unexpectedly,
     * connect-refused, timed-out) must be swallowed at WARNING level — they
     * are not the recipient's fault and one blip during a 50k-recipient run
     * shouldn't crash the whole job or trigger Sentry. The recipient is NOT
     * marked as bouncing because the address itself is fine.
     */
    public function test_transient_failure_logs_warning_skips_recipient_no_bounce(): void
    {
        $user = $this->createTestUser();
        $email = $user->emails->first()->email;
        $emailId = $user->emails->first()->id;
        DB::table('users_emails')->where('id', $emailId)->update(['bounced' => null]);

        Mail::shouldReceive('to')->once()->andReturnSelf();
        Mail::shouldReceive('send')->once()->andThrow(new SymfonyTransportException(
            'Connection to "mail-host:25" has been closed unexpectedly.'
        ));

        Log::spy();

        $delivered = SafeMail::send($this->makeFakeMailable(), $email);

        $this->assertFalse($delivered, 'transient failure must return false, not throw');

        Log::shouldHaveReceived('warning')
            ->withArgs(fn ($msg, $ctx = []) => str_contains((string) $msg, 'transient SMTP failure'));
        Log::shouldNotHaveReceived('error');

        $bounced = DB::table('users_emails')->where('id', $emailId)->value('bounced');
        $this->assertNull($bounced, 'transient failure must NOT mark email as bouncing');
    }

    /**
     * Mojibake leading-character addresses (U+200F RTL mark, zero-width
     * spaces, etc) throw Symfony's Mime\RfcComplianceException — the address
     * will never deliver, so classify as permanent and mark bouncing.
     * Production hit this on 2026-05-16 16:50 in mail:engage with a Gmail
     * address whose user pasted a copy with an invisible RTL prefix.
     */
    public function test_rfc2822_compliance_failure_is_treated_permanent(): void
    {
        [$email, $emailId] = $this->memberWithAddress("\u{200F}member." . uniqid() . '@example.com');

        Mail::shouldReceive('to')->once()->andReturnSelf();
        Mail::shouldReceive('send')->once()->andThrow(new SymfonyRfcComplianceException(
            'Email "' . $email . '" does not comply with addr-spec of RFC 2822.'
        ));

        $delivered = SafeMail::send($this->makeFakeMailable(), $email);

        $this->assertFalse($delivered, 'RFC 2822 failure must be classified permanent, not re-thrown');
        $this->assertNotNull($this->bouncedAt($emailId), 'RFC 2822 non-compliance is permanent, so it marks them bouncing');
    }

    /**
     * The "timed out" variant of the same TransportException class —
     * production hit this on 2026-05-15 07:31/08:01 with the actual message
     * `Connection to "mail-host:25" timed out.` and the old `[^"]+` regex
     * didn't match the quoted host, so SafeMail re-threw.
     */
    public function test_transient_failure_timeout_variant_is_caught(): void
    {
        $user = $this->createTestUser();
        $email = $user->emails->first()->email;
        $emailId = $user->emails->first()->id;
        DB::table('users_emails')->where('id', $emailId)->update(['bounced' => null]);

        Mail::shouldReceive('to')->once()->andReturnSelf();
        Mail::shouldReceive('send')->once()->andThrow(new SymfonyTransportException(
            'Connection to "mail-host:25" timed out.'
        ));

        $delivered = SafeMail::send($this->makeFakeMailable(), $email);

        $this->assertFalse($delivered, 'timed-out variant must be classified transient, not re-thrown');

        $bounced = DB::table('users_emails')->where('id', $emailId)->value('bounced');
        $this->assertNull($bounced, 'transient timeout must NOT mark email as bouncing');
    }

    /**
     * Anything not classified as permanent OR transient must still propagate —
     * unknown failure modes should be loud, not silently swallowed.
     */
    public function test_unknown_failure_propagates(): void
    {
        $user = $this->createTestUser();
        $email = $user->emails->first()->email;

        Mail::shouldReceive('to')->once()->andReturnSelf();
        Mail::shouldReceive('send')->once()->andThrow(new \RuntimeException(
            'Something nobody has seen before'
        ));

        $this->expectException(\RuntimeException::class);
        SafeMail::send($this->makeFakeMailable(), $email);
    }

    /**
     * Successful send returns true and does not record a bounce.
     */
    public function test_successful_send_returns_true(): void
    {
        $user = $this->createTestUser();
        $email = $user->emails->first()->email;

        Mail::shouldReceive('to')->once()->andReturnSelf();
        Mail::shouldReceive('send')->once()->andReturnNull();

        $delivered = SafeMail::send($this->makeFakeMailable(), $email);

        $this->assertTrue($delivered);
    }

    private function makeFakeMailable(): ReferToSupportMail
    {
        // Cheapest concrete MjmlMailable in the codebase. We never actually
        // render — Mail::send is mocked.
        return new ReferToSupportMail(
            referrerName: 'Mod',
            referrerId: 1,
            chatId: 2,
            chatType: 'User2Mod',
            memberName: 'Member',
            memberId: 3,
            fromAddress: 'noreply@test.invalid',
            fromName: 'Freegle',
            replyToAddress: 'mod@test.invalid',
            replyToName: 'Mod',
        );
    }
}
