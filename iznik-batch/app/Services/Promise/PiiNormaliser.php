<?php

namespace App\Services\Promise;

class PiiNormaliser
{
    /**
     * Street suffixes that are safe to match when the street name is lower case. The
     * ambiguous ones (Drive, Close, Way, Walk, Park, Green, Hill, Row, Place) only match
     * after a capitalised name, so "20 min drive" or "5 minutes walk" stay as text.
     */
    private const SAFE_SUFFIX = 'Street|Road|Rd|Lane|Ln|Avenue|Crescent|Gardens|Terrace|Mews|Boulevard|Broadway';

    private const ALL_SUFFIX = 'Street|St|Road|Rd|Lane|Ln|Avenue|Ave|Close|Drive|Dr|Way|Court|Ct'
        . '|Crescent|Cres|Place|Pl|Gardens|Gdns|Terrace|Grove|Walk|Row|Square|Sq|Mews'
        . '|Parade|Rise|Park|Green|Hill|Vale|Croft|Wharf|Quay|Gate|Yard|Boulevard|Broadway';

    /** Lower-case words that can follow a street in running text ("12 elm road please"). */
    private const AFTER_STREET = 'please|pls|thanks|thank|and|or|but|then|so|if|after|before|around|about|at|on|in|by|for|to|from'
        . '|ok|okay|tomorrow|today|tonight|tmrw|ish|thx|cheers|between|until|till|when|where|which|that|i|we|you';

    /** Words that can follow a greeting without being a name ("Hi there", "Hello again"). */
    private const NOT_A_NAME = 'There|All|Everyone|Everybody|Again|Are|Is|Was|Can|Could|Would|Do|Did|Does'
        . '|Thanks|Thank|Just|Still|Sorry|Yes|No|Please|Ok|Okay|Sure|We|You|It|The|This|That'
        . '|My|Our|Hope|How|Hows|What|When|Where|Why|Who|If|Im|Ive|Id|Its|Have|Has|Will|Not|Great|Many|Lovely|Good';

    /** A capitalised name: "Sarah", "Zoë", "O'Brien", "Anne-Marie". Needs the u modifier. */
    private const NAME = '\p{Lu}(?:[\'’]\p{Lu})?\p{Ll}[\p{L}\'’-]*';

    /** One word of a capitalised street name: "High", "St.", "John's", "HIGH". */
    private const STREET_WORD = '(?:[A-Z][a-z]+(?:[\'’-][A-Za-z]+)*\.?|[A-Z]{3,})';

    /**
     * A UK number: 0, +44 or 0044, an optional "(0)", then nine or ten digits with up to two
     * spaces, dots, hyphens or brackets before each, so "(01632) 960 123" goes as a whole. A date
     * ("01-02-2026") is not a number, and neither is a run that goes on after a dot or hyphen.
     */
    private const PHONE = '/(?<!\d)(?<!\d[.\/-])(?!\d{1,2}[.-]\d{1,2}[.-]\d{2,4}(?!\d))'
        . '\(?(?:\+\s?44|0044|0)\)?(?:[\s.-]*\(0\))?(?:[\s.()-]{0,2}\d){9,10}(?![.-]?\d)/';

    /**
     * Normalise PII in text, replacing with placeholder tokens.
     *
     * Replaces:
     * - Emails → <EMAIL>
     * - URLs (http/https, www., domain with a path, trashnothing) → <URL>
     * - UK postcodes → <POSTCODE>
     * - UK phone numbers (0…, +44…, 0044…, however the digits are grouped) → <PHONE>
     * - Street addresses and what3words triples → <ADDRESS>
     * - A name after a greeting or a title ("Hi Sarah", "Mrs Patel") → "Hi <NAME>", "Mrs <NAME>"
     *
     * Names elsewhere in the text are NOT removed: a regex cannot tell a name from a word.
     * The output is still member chat text and belongs on controlled hosts only.
     *
     * Preserves emoji and accented characters. Guarantees valid UTF-8 output.
     * Collapses \r\n\t and runs of whitespace to single spaces.
     */
    public function normalise(string $text): string
    {
        // Valid UTF-8 first: a pattern with the u modifier returns null for a malformed string,
        // which would lose the whole message.
        $text = mb_convert_encoding($text, 'UTF-8', 'UTF-8');

        // Collapse line breaks, tabs, non-breaking spaces and runs of spaces to single spaces
        $text = preg_replace('/\s+/u', ' ', $text);

        // Trim leading/trailing whitespace
        $text = trim($text);

        // Full http(s) links first: they can contain an @ or a path that looks like an email.
        $text = preg_replace('/https?:\/\/\S+/i', '<URL>', $text);

        // Emails (basic pattern). Before the bare-domain links below, so a relay address on
        // trashnothing.com is replaced whole and its local part does not survive.
        $text = preg_replace(
            '/\b[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Z|a-z]{2,}\b/',
            '<EMAIL>',
            $text
        );

        // Links without a scheme: www.… , trashnothing.com… , and a domain followed by a path.
        $text = preg_replace(
            '/(?:\bwww\.\S+|(?<![@.\w])trashnothing\.com\S*|(?<![@.\w])(?:[a-z0-9-]+\.)+(?:com|co\.uk|org\.uk|org|net|uk|io|me)\/\S*)/i',
            '<URL>',
            $text
        );

        // what3words: ///filled.count.soap
        $text = preg_replace('/\/{3}\w+\.\w+\.\w+/u', '<ADDRESS>', $text);

        // Replace UK postcodes (simplified pattern: letter(s), number(s), space, number, letter, letter)
        // Covers formats like SW1A 1AA, M1 1AE, B33 8TH, CR2 6XH, etc.
        $text = preg_replace(
            '/\b[A-Z]{1,2}\d[A-Z\d]?\s?\d[A-Z]{2}\b/i',
            '<POSTCODE>',
            $text
        );

        // Replace phone numbers
        // Pattern 1: whole UK numbers, see PHONE.
        // Pattern 2: what is left of +44 ... (too short or too long for a UK number)
        // Pattern 3: what is left that starts with 0 and has at least five digits
        $text = preg_replace(self::PHONE, '<PHONE>', $text);
        $text = preg_replace(
            '/\+44\s?\d{1,5}\s?\d{1,5}\s?\d{1,5}/',
            '<PHONE>',
            $text
        );
        $text = preg_replace(
            '/\b(?:0[1-3]|0[4-8]|0[9])\d{1,5}\s?\d{1,5}\s?\d{1,5}\b/',
            '<PHONE>',
            $text
        );

        // Replace street addresses.
        // A bare "number + word" (e.g. "6 pm", "3 chairs", "2 days") is NOT an
        // address — that over-matched and injected fake <ADDRESS> tokens (a strong
        // promise signal) into times/quantities. Require a real street suffix.
        // Pattern 1: "Flat 3, Oakwood Lane": sub-dwelling prefix + number + capitalised name
        $text = preg_replace(
            '/\b(?i:Flat|Apartment|Apt|Suite|Unit|House)\s+\d+[a-z]?\s*,?\s*[A-Z][a-z]+(?:\s+[A-Z][a-z]+)*\b/',
            '<ADDRESS>',
            $text
        );
        // Pattern 2: "12 High Street", "12A St John's Road", "12-14, HIGH STREET": capitalised
        //            street name, any suffix, suffix in any case.
        $text = preg_replace(
            '/\b\d{1,4}[A-Za-z]?(?:\s?-\s?\d{1,4}[A-Za-z]?)?,?\s+' . self::STREET_WORD
                . '(?:\s+' . self::STREET_WORD . '){0,2}\s+(?i:' . self::ALL_SUFFIX . ')\b/u',
            '<ADDRESS>',
            $text
        );
        // Pattern 3: "12 elm road": lower-case street name, one name word, and only a suffix
        //            that is not also an everyday word. The suffix must end the phrase or be
        //            followed by punctuation or a connecting word (AFTER_STREET), so "3 old road
        //            bikes" and "2 fast lane drivers" stay as text.
        $text = preg_replace(
            '/\b\d{1,4}[a-z]?\s+[a-z]+\s+(?i:' . self::SAFE_SUFFIX . ')\b(?!\s+(?!(?:' . self::AFTER_STREET . ')\b)[a-z])/',
            '<ADDRESS>',
            $text
        );

        // A capitalised name straight after a greeting or a title. A greeting only masks a following
        // word when it is not an everyday word, so "Hi there" and "Hi Sarah Thanks" keep their words.
        // "hi sarah" is kept: in lower case a name looks like any other word.
        $text = preg_replace(
            '/\b((?i:hi|hiya|hello|hey|dear|good\s(?:morning|afternoon|evening)))\s+(?!(?:' . self::NOT_A_NAME . ')\b)'
                . self::NAME . '(?:\s+(?!(?:' . self::NOT_A_NAME . ')\b)' . self::NAME . ')?/u',
            '$1 <NAME>',
            $text
        );
        $text = preg_replace('/\b(Mr|Mrs|Ms|Miss|Mx|Dr)\.?\s+' . self::NAME . '/u', '$1 <NAME>', $text);

        return $text;
    }
}
