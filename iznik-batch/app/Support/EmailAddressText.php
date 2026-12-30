<?php

namespace App\Support;

/**
 * Email addresses compared as they are written.
 *
 * The database's own comparison (utf8mb4_unicode_ci) ignores accents as well as capitals, so the row it
 * finds for an address can be for a different mailbox. Check the row with same() before acting on it
 * for the person who has the address. The Go API has the same rule in user.SameEmailAddress.
 */
final class EmailAddressText
{
    /** The address without spaces round it or the invisible formatting characters a paste can bring. */
    public static function clean(string $email): string
    {
        return preg_replace('/^[\s\p{Z}\p{Cf}]+|[\s\p{Z}\p{Cf}]+$|\p{Cf}+/u', '', $email) ?? trim($email);
    }

    /** Whether two addresses are written the same, capitals and invisible characters apart. */
    public static function same(string $a, string $b): bool
    {
        return $a !== '' && strtolower(self::clean($a)) === strtolower(self::clean($b));
    }

    /** Whether two addresses are at the same domain. Googlemail is Gmail. */
    public static function sameDomain(string $a, string $b): bool
    {
        return self::domain($a) !== '' && self::domain($a) === self::domain($b);
    }

    private static function domain(string $email): string
    {
        $domain = strtolower(substr((string) strrchr(self::clean($email), '@'), 1));

        return preg_replace('/^googlemail\./', 'gmail.', $domain);
    }
}
