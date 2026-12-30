<?php

namespace App\Support;

/**
 * Hides a member's login key in text that is about to be logged. The key signs the member in, so
 * it appears in two places that end up in logs: the mail-back unsubscribe address
 * (unsubscribe-<id>-<key>-<type>@...) and the k= parameter of a login link, plain or URL-encoded.
 * The rest of the text is kept, so a log line still says which member and which mail it was.
 */
final class LoginKeyRedactor
{
    public const HIDDEN = '[redacted]';

    private const PATTERNS = [
        // unsubscribe-<id>-<key>-<type>@
        '/(unsubscribe-\d+-)[^-@\s"\'<>]+(?=-)/i',
        // ?k= or &k= (also &amp;k=), and the same URL-encoded inside another link.
        '/((?:[?&]|%3F|%26)(?:amp;)?k(?:=|%3D))[^&\s"\'<>#%]+/i',
    ];

    public static function text(string $text): string
    {
        return preg_replace(self::PATTERNS, '${1}'.self::HIDDEN, $text) ?? $text;
    }

    /** Every string in a value, at any depth. Keys and other types are kept as they are. */
    public static function values(mixed $value): mixed
    {
        if (is_string($value)) {
            return self::text($value);
        }

        if (is_array($value)) {
            return array_map([self::class, 'values'], $value);
        }

        return $value;
    }
}
