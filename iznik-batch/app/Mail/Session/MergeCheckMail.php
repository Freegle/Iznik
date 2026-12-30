<?php

namespace App\Mail\Session;

use App\Mail\MjmlMailable;
use App\Mail\Traits\LoggableEmail;
use App\Mail\Traits\TrackableEmail;
use Illuminate\Mail\Mailables\Address;
use Illuminate\Mail\Mailables\Envelope;

/**
 * Sent after the first yes to a merge offer, to the account that has not answered. It says the two
 * accounts will be combined on a date unless the member tells us they are not both theirs.
 *
 * When the yes came from an old link we do not know which account said it, so both accounts get
 * the version with $askerName null, which does not claim to know who asked.
 */
class MergeCheckMail extends MjmlMailable
{
    use TrackableEmail;
    use LoggableEmail;

    public function __construct(
        public readonly int $recipientUserId,
        public readonly string $recipientEmail,
        public readonly string $yourName,
        public readonly string $yourEmail,
        public readonly string $otherName,
        public readonly string $otherEmail,
        public readonly bool $askerKnown,
        public readonly string $mergeOn,
        public readonly string $mergeUrl,
    ) {
        parent::__construct();

        $this->initTracking(
            'MergeCheck',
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
        return 'We plan to combine your Freegle account with another one';
    }

    public function build(): static
    {
        return $this->mjmlView(
            'emails.mjml.session.merge-check',
            array_merge([
                'yourName' => $this->yourName,
                'yourEmail' => $this->yourEmail,
                'otherName' => $this->otherName,
                'otherEmail' => $this->otherEmail,
                'askerKnown' => $this->askerKnown,
                'mergeOn' => $this->mergeOn,
                'mergeUrl' => $this->mergeUrl,
                'email' => $this->recipientEmail,
            ], $this->getTrackingData())
        )->to($this->recipientEmail)
            ->applyLogging('MergeCheck');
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
