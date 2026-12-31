<?php

namespace App\Support;

/**
 * Hides the secrets that our own links carry in text that is about to be logged: above all a member's
 * login key, which signs them in and is in the mail-back unsubscribe address
 * (unsubscribe-<id>-<key>-<type>@...) and in the k= parameter of a login link, plain or URL-encoded.
 * The rest of the text is kept, so a log line still says which member and which mail it was. The Go API
 * hides the same list (misc/redact.go), and the tests share the same cases.
 */
final class LoginKeyRedactor
{
    public const HIDDEN = '[redacted]';

    private const PATTERNS = [
        // unsubscribe-<id>-<key>-<type>@
        '/(unsubscribe-\d+-)[^-@\s"\'<>]+(?=-)/i',
        // A secret after ?, & or &amp;, and the same URL-encoded inside another link.
        '/((?:[?&;]|\\\\u0026|%(?:25)*(?:3F|26))'
            .'(?:k|jwt|token|persistent|sso|sig|uid|partner|key|edittoken|proof|secret|password|newpassword|rt|validatekey|confirmkey|api_key|apikey)'
            .'(?:=|%(?:25)*3D))[^&\s"\'<>#%;]+/i',
        // Links that carry the key in the path.
        '/((?:\/|%2F)(?:settings(?:\/|%2F)confirmmail|clearance(?:\/|%2F)update|bulkoffer(?:\/|%2F)update'
            .'|one-click-unsubscribe(?:\/|%2F)\d+)(?:\/|%2F))[^\/?&#\s"\'<>%]+/i',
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
