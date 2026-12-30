<?php

namespace App\Mail\Session;

use App\Mail\MjmlMailable;
use App\Mail\Traits\LoggableEmail;
use App\Mail\Traits\TrackableEmail;
use Illuminate\Mail\Mailables\Address;
use Illuminate\Mail\Mailables\Envelope;

/**
 * Email verification sent when a user adds a new email address.
 *
 * When another account has the address already, the person reading this may not be the one who asked. So
 * the email names the account that asked, and says that confirming joins the two accounts, or only
 * moves the address when they may not be joined.
 */
class VerifyEmailMail extends MjmlMailable
{
    use TrackableEmail;
    use LoggableEmail;

    public function __construct(
        public readonly int $userId,
        public readonly string $email,
        public readonly string $confirmUrl,
        /** The account that asked, when another account has the address. */
        public readonly ?string $askedBy = null,
        /** The account that has the address, when confirming joins it into the one that asked. */
        public readonly ?string $joinsAccount = null,
    ) {
        parent::__construct();

        $this->initTracking(
            'VerifyEmail',
            $this->email,
            $this->userId,
            null,
            $this->getSubject()
        );
    }

    public function envelope(): Envelope
    {
        return new Envelope(
            from: new Address(
                config('freegle.mail.noreply_addr'),
                config('freegle.branding.name')
            ),
            subject: $this->getSubject(),
        );
    }

    public function getSubject(): string
    {
        return $this->joinsAccount !== null ? 'Join your two Freegle accounts?' : 'Please verify your email';
    }

    public function build(): static
    {
        return $this->mjmlView(
            'emails.mjml.session.verify-email',
            array_merge([
                'email' => $this->email,
                'confirmUrl' => $this->confirmUrl,
                'askedBy' => $this->askedBy,
                'joinsAccount' => $this->joinsAccount,
            ], $this->getTrackingData())
        )->to($this->email)
            ->applyLogging('VerifyEmail');
    }

    /**
     * Transactional - they asked for it seconds ago - so it carries no List-Unsubscribe.
     */
    protected function unsubscribeType(): ?string
    {
        return null;
    }

    protected function getRecipientUserId(): ?int
    {
        return $this->userId;
    }
}
