<?php

namespace App\Mail\Session;

use App\Mail\MjmlMailable;
use App\Mail\Traits\LoggableEmail;
use App\Mail\Traits\TrackableEmail;
use Illuminate\Mail\Mailables\Address;
use Illuminate\Mail\Mailables\Envelope;

/**
 * Asks a volunteer to decide about a merge offer that one account said yes to, because the other
 * account can't be emailed. They decide on the Related Members page in ModTools.
 */
class MergeReferMail extends MjmlMailable
{
    use TrackableEmail;
    use LoggableEmail;

    /**
     * @param int|null $recipientUserId null when it goes to Support
     * @param array<array{id: int, name: string}> $accounts both accounts
     * @param string|null $saysYes who said yes, or null when the link did not say
     * @param array<string> $cannotEmail the names of the accounts we can't email
     */
    public function __construct(
        public readonly ?int $recipientUserId,
        public readonly string $recipientEmail,
        public readonly array $accounts,
        public readonly ?string $saysYes,
        public readonly array $cannotEmail,
    ) {
        parent::__construct();

        $this->initTracking(
            'MergeRefer',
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
        return 'Please decide: are these two accounts the same person?';
    }

    public function build(): static
    {
        return $this->mjmlView(
            'emails.mjml.session.merge-refer',
            array_merge([
                'accounts' => $this->accounts,
                'saysYes' => $this->saysYes,
                'cannotEmail' => $this->cannotEmail,
                'decideUrl' => config('freegle.sites.mod') . '/members/related',
                'email' => $this->recipientEmail,
            ], $this->getTrackingData())
        )->to($this->recipientEmail)
            ->applyLogging('MergeRefer');
    }

    /**
     * About an offer the volunteer made, so it carries no List-Unsubscribe.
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
