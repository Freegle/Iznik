<?php

namespace App\Support;

/**
 * The key in the link of an email that asks somebody to confirm an address, kept in
 * users_emails.validatekey. It says who asked, and what confirming it may do:
 *
 *   <user id of the member who asked> <a or j> <random hex>, 32 characters with nothing between
 *
 * "a" adds the address to that member's account. "j" can also join the account that has the address
 * now into theirs, and is only written when the email said so.
 *
 * The Go API reads it (iznik-server-go/user/email_confirm_key.go) and refuses it from any other
 * member. The whole key is looked up, so changing the id or the letter makes a key that does not
 * exist. Keep the two sides, and the examples in their tests, in step.
 */
final class EmailConfirmKey
{
    /** The width of users_emails.validatekey. */
    public const LENGTH = 32;

    public static function make(int $requesterId, bool $mayJoin): string
    {
        $start = self::start($requesterId, $mayJoin);

        return $start . substr(bin2hex(random_bytes(16)), 0, self::LENGTH - strlen($start));
    }

    /** Whether this is a key the same member was given for the same purpose. */
    public static function isFor(string $key, int $requesterId, bool $mayJoin): bool
    {
        return str_starts_with($key, self::start($requesterId, $mayJoin));
    }

    private static function start(int $requesterId, bool $mayJoin): string
    {
        return $requesterId . ($mayJoin ? 'j' : 'a');
    }
}
