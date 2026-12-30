<?php

namespace App\Mail\Session;

use App\Mail\MjmlMailable;
use App\Mail\Traits\LoggableEmail;
use App\Mail\Traits\TrackableEmail;
use Illuminate\Mail\Mailables\Address;
use Illuminate\Mail\Mailables\Envelope;

/**
 * Sent once a merge offer has combined two accounts, after both said yes or after the week. It
 * goes to the kept account and to the address the other account had. Not sent for a merge a
 * moderator does.
 */
class MergeDoneMail extends MjmlMailable
{
    use TrackableEmail;
    use LoggableEmail;

    public function __construct(
        public readonly int $recipientUserId,
        public readonly string $recipientEmail,
        public readonly string $keptName,
        public readonly string $keptEmail,
    ) {
        parent::__construct();

        $this->initTracking(
            'MergeDone',
            $this->recipientEmail,
            $this->recipientUserId,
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
        return 'Your two Freegle accounts are now one';
    }

    public function build(): static
    {
        return $this->mjmlView(
            'emails.mjml.session.merge-done',
            array_merge([
                'keptName' => $this->keptName,
                'keptEmail' => $this->keptEmail,
                'supportEmail' => config('freegle.mail.support_addr'),
                'email' => $this->recipientEmail,
            ], $this->getTrackingData())
        )->to($this->recipientEmail)
            ->applyLogging('MergeDone');
    }

    /**
     * About the member's own account, so it carries no List-Unsubscribe.
     */
    protected function unsubscribeType(): ?string
    {
        return null;
    }

    protected function getRecipientUserId(): ?int
    {
        return $this->recipientUserId;
    }
}
