<?php

namespace App\Support;

/**
 * The key in the link of an email that asks somebody to confirm an address, kept in
 * users_emails.validatekey. It says who asked, which account had the address when the email was
 * written, and what confirming it may do:
 *
 *   <id of the member who asked> <a or j> <id of the account that had the address, or 0> - <random>
 *
 * all within 32 characters, the random part lower-case letters and digits. "a" adds the address to
 * that member's account, moving it from the other account if there was one. "j" also joins the
 * account that had the address into theirs, and is only written when the email said so.
 *
 * The Go API reads it (iznik-server-go/user/email_confirm_key.go). It refuses it from any other
 * member, and when the address is now on an account other than the one the key names. The whole key
 * is looked up, so changing an id or the letter makes a key that does not exist. Keep the two sides,
 * and the examples in their tests, in step.
 */
final class EmailConfirmKey
{
    /** The width of users_emails.validatekey. */
    public const LENGTH = 32;

    /**
     * The fewest random characters a key has. Lookups ignore capitals, so each carries log2(36) bits:
     * 12 of them are over 60 bits.
     */
    public const MIN_RANDOM = 12;

    private const ALPHABET = '0123456789abcdefghijklmnopqrstuvwxyz';

    /**
     * @param int $holderId the account that has the address now, or 0 for none
     * @param bool $joins whether confirming joins that account into the requester's
     */
    public static function make(int $requesterId, int $holderId, bool $joins): string
    {
        $start = self::start($requesterId, $holderId, $joins);
        $length = self::LENGTH - strlen($start);

        if ($length < self::MIN_RANDOM) {
            throw new \LengthException("No room for a confirm key for user {$requesterId} and user {$holderId}");
        }

        $random = '';
        for ($i = 0; $i < $length; $i++) {
            $random .= self::ALPHABET[random_int(0, strlen(self::ALPHABET) - 1)];
        }

        return $start . $random;
    }

    /** Whether this is a key the same member was given about the same account, to do the same. */
    public static function isFor(string $key, int $requesterId, int $holderId, bool $joins): bool
    {
        return str_starts_with($key, self::start($requesterId, $holderId, $joins));
    }

    private static function start(int $requesterId, int $holderId, bool $joins): string
    {
        return $requesterId . ($holderId && $joins ? 'j' : 'a') . $holderId . '-';
    }
}