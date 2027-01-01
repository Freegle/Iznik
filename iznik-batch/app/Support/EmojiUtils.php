<?php

namespace App\Support;

/**
 * Utility class for handling emoji encoding/decoding.
 *
 * Emojis are stored in the database in an escaped format (\u{codepoints}\u)
 * to ensure compatibility with older database configurations. This class
 * provides methods to decode them back to actual emoji characters for display.
 */
class EmojiUtils
{
    /**
     * Decode emoji escape sequences to actual emoji characters.
     *
     * The escape format is \u{codepoints}\u where codepoints are hex values
     * separated by hyphens. For example:
     * - \u1f600\u -> 😀
     * - \u1f1ec-1f1e7\u -> 🇬🇧
     *
     * @param string|null $str The string containing emoji escape sequences
     * @return string|null The string with actual emoji characters
     */
    public static function decodeEmojis(?string $str): ?string
    {
        if ($str === null || $str === '') {
            return $str;
        }

        return preg_replace_callback(
            '/\\\\\\\\u(.*?)\\\\\\\\u/',
            function ($matches) {
                $codePoints = self::emojiCodePoints($matches[1]);
                if ($codePoints === null) {
                    return $matches[0];
                }

                $emoji = '';
                foreach ($codePoints as $codePoint) {
                    $emoji .= mb_chr($codePoint, 'UTF-8');
                }
                return $emoji;
            },
            $str
        );
    }

    /**
     * The code points of an escape such as "1f44d-1f3fb", or null when it is not an emoji.
     *
     * Each part must be 1 to 6 hex digits naming a real character, not half of a surrogate pair.
     * Only characters outside plain ASCII are decoded, apart from a digit, # or * that starts a
     * keycap (followed by FE0F or 20E3). Anything else is left as written, so the escape cannot
     * be used to spell out ordinary text.
     *
     * @return int[]|null
     */
    private static function emojiCodePoints(string $escape): ?array
    {
        $codePoints = [];
        foreach (explode('-', $escape) as $part) {
            if (!preg_match('/^[0-9a-fA-F]{1,6}$/', $part)) {
                return null;
            }
            $value = hexdec($part);
            if ($value > 0x10FFFF || ($value >= 0xD800 && $value <= 0xDFFF)) {
                return null;
            }
            $codePoints[] = $value;
        }

        foreach ($codePoints as $i => $value) {
            if ($value >= 0x80) {
                continue;
            }
            $next = $codePoints[$i + 1] ?? null;
            $keycap = ($value === 0x23 || $value === 0x2A || ($value >= 0x30 && $value <= 0x39))
                && ($next === 0xFE0F || $next === 0x20E3);
            if (!$keycap) {
                return null;
            }
        }

        return $codePoints;
    }
}
