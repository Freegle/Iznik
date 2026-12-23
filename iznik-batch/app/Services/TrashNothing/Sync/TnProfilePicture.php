<?php

namespace App\Services\TrashNothing\Sync;

use Illuminate\Http\Client\ConnectionException;
use Illuminate\Support\Facades\Http;

/**
 * Whether TN shows one member behind several usernames. TN redirects a username's profile image to
 * its member's picture, and a username the member has given up still goes to the same one. The
 * address is a member's own even when they have not set a picture.
 *
 * That is evidence, not identity: only a TN user id says who someone is. Use it to decide whether a
 * person needs to look at an account, never to change one.
 *
 * The address could be used to recognise the member elsewhere, so it is compared and dropped: never
 * log or store it.
 */
class TnProfilePicture
{
    private const URL = 'https://trashnothing.com/api/users/%s/profile-image';

    /** Where TN sends every username it does not know. */
    private const NO_SUCH_MEMBER = '/avatar/0?';

    private const TIMEOUT_SECONDS = 10;

    public function __construct(private readonly TrashNothingRateLimiter $rateLimiter) {}

    /**
     * @param  list<string>  $usernames
     * @return bool|null  true when TN shows one member for all of them, false when it shows two for
     *                    any, null when it could not say
     */
    public function oneMember(array $usernames): ?bool
    {
        $pictures = array_map(fn (string $username) => $this->addressFor($username), $usernames);
        $known = array_filter($pictures, fn (?string $address) => $address !== null);

        if (count(array_unique($known)) > 1) {
            return false;
        }

        return count($known) === count($usernames) ? true : null;
    }

    private function addressFor(string $username): ?string
    {
        // The address takes no key, but a day's first run asks for hundreds: keep to TN's pace.
        if (!$this->rateLimiter->await()) {
            return null;
        }

        try {
            $response = Http::timeout(self::TIMEOUT_SECONDS)
                ->withOptions(['allow_redirects' => false])
                ->get(sprintf(self::URL, rawurlencode($username)));
        } catch (ConnectionException) {
            return null;
        }

        $address = $response->redirect() ? $response->header('Location') : '';

        return $address === '' || str_contains($address, self::NO_SUCH_MEMBER) ? null : $address;
    }
}
