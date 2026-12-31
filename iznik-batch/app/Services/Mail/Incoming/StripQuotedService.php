<?php

namespace App\Services\Mail\Incoming;

/**
 * Strip quoted reply text and signatures from email bodies.
 *
 * Ported from the legacy V1 PHP Message::stripQuoted() and Message::stripSigs().
 * Email quoting varies widely between clients; this handles the most common
 * patterns seen in Freegle traffic.
 */
class StripQuotedService
{
    public const MAX_TEXT_BYTES = 100000;

    /**
     * Strip quoted text, signatures, and boilerplate from an email body.
     */
    public function strip(string $textbody): string
    {
        // A reply is at the top and nobody writes 100 KB of one. Some of the patterns below take time that grows
        // faster than the text, so they are only given this much.
        if (strlen($textbody) > self::MAX_TEXT_BYTES) {
            $textbody = mb_strcut($textbody, 0, self::MAX_TEXT_BYTES, 'UTF-8');
        }

        // Convert unicode non-breaking spaces to ascii spaces.
        $textbody = str_replace("\xc2\xa0", "\x20", $textbody);

        // Before the marks go, because they show which lines are quoted.
        $reply = $this->aboveQuotedEmails($textbody);
        $textbody = $reply ?? $textbody;

        // Remove basic quoting (lines starting with > or |).
        $textbody = trim(preg_replace('#(^(>|\|).*(\n|$))+#mi', '', $textbody));

        // eM Client: "------ Original Message ------" with headers block after it.
        $p = strpos($textbody, '------ Original Message ------');
        if ($p !== false) {
            $q = strpos($textbody, "\r\n\r\n", $p);
            $textbody = ($q !== false)
                ? (substr($textbody, 0, $p) . substr($textbody, $q))
                : substr($textbody, 0, $p);
        }

        // Various "original message" separator patterns (top-quoted).
        $separators = [
            '----Original message----',
            '--------------------------------------------',
            '-------- Mensagem original --------',
            '_________________________________________________________________',
            '-------- Original message --------',
            '----- Original Message -----',
            '_____',
            '-----Original Message-----',
            '________________________________',
            '~*~*~*~*~*~*',
        ];

        foreach ($separators as $sep) {
            $p = strpos($textbody, $sep);
            if ($p) {
                $textbody = substr($textbody, 0, $p);
            }
        }

        // From: headers referencing Freegle or TN domains.
        if (preg_match('/(.*)^From\:.*?ilovefreegle\.org$(.*)/ms', $textbody, $matches)) {
            $textbody = $matches[1] . $matches[2];
        }
        if (preg_match('/(.*)^From\:.*?trashnothing\.com$(.*)/ms', $textbody, $matches)) {
            $textbody = $matches[1] . $matches[2];
        }

        // Our own reply prompt.
        $p = strpos($textbody, 'You can respond by just replying to this email');
        if ($p) {
            $textbody = substr($textbody, 0, $p);
        }

        // Our own email quoted as flattened text, stylesheet first. Some clients (BlueMail) put
        // the "On ... wrote:" header only in the HTML part, so the plain part has nothing else to
        // cut at. MJML's head CSS starts with this rule and nobody types it.
        if (preg_match('/^\s*#outlook a\s*\{/m', $textbody, $m, PREG_OFFSET_CAPTURE)) {
            $textbody = substr($textbody, 0, $m[0][1]);
        }

        // Any other "On ... wrote:" (assumes top-posting).
        if ($reply === null) {
            $textbody = $this->aboveLastOnWrote($textbody);
        }

        // Yahoo Groups separators.
        if (preg_match('/(.*)^To\:.*yahoogroups.*$.*__,_._,___(.*)/ms', $textbody, $matches)) {
            $textbody = $matches[1] . $matches[2];
        }
        if (preg_match('/(.*?)__,_._,___(.*)/ms', $textbody, $matches)) {
            $textbody = $matches[1];
        }
        if (preg_match('/(.*?)__._,_.___(.*)/ms', $textbody, $matches)) {
            $textbody = $matches[1];
        }

        // Stray header lines (possibly indented).
        $textbody = preg_replace('/[\r\n](\s*)To:.*?$/is', '', $textbody);
        $textbody = preg_replace('/[\r\n](\s*)From:.*?$/is', '', $textbody);
        $textbody = preg_replace('/[\r\n](\s*)Sent:.*?$/is', '', $textbody);
        $textbody = preg_replace('/[\r\n](\s*)Date:.*?$/is', '', $textbody);
        $textbody = preg_replace('/[\r\n](\s*)Subject:.*?$/is', '', $textbody);

        // Strip device/app signatures.
        $textbody = $this->stripSigs($textbody);

        // Yahoo Mail app CSS junk.
        $textbody = str_replace(
            'blockquote, div.yahoo_quoted { margin-left: 0 !important; border-left:1px #715FFA solid !important; padding-left:1ex !important; background-color:white !important; }',
            '',
            $textbody
        );
        $textbody = preg_replace('/\#yiv.*\}\}/', '', $textbody);

        // Strip login keys from our own URLs.
        $userSite = preg_quote(config('freegle.user_site', 'www.ilovefreegle.org'), '/');
        $textbody = preg_replace('/(https:\/\/' . $userSite . '\S*)(k=\S*)/', '$1', $textbody);

        $textbody = $this->removeTrackedLinks($textbody);

        // Redundant line breaks.
        $textbody = preg_replace('/(?:(?:\r\n|\r|\n)\s*){2}/s', "\r\n\r\n", $textbody);

        // Our own footer text.
        $textbody = preg_replace('/This message was from user .*?, and this mail was sent to .*?$/mi', '', $textbody);
        $textbody = preg_replace('/Freegle is registered as a charity.*?nice\./mi', '', $textbody);
        $textbody = preg_replace('/This mail was sent to.*?/mi', '', $textbody);
        $textbody = preg_replace('/You can change your settings by clicking here.*?/mi', '', $textbody);

        // Pipe character used as quote marker.
        $textbody = preg_replace('/^\|/mi', '', $textbody);
        $textbody = trim($textbody);
        if (str_ends_with($textbody, '|')) {
            $textbody = substr($textbody, 0, -1);
        }

        // Inline image references.
        $textbody = preg_replace('/\[cid\:.*?\]/', '', $textbody);

        // TN auto-wording.
        $textbody = str_replace(
            '[Note: This is an automated response from trashnothing.com on behalf of the post author]',
            '',
            $textbody
        );

        // Strip trailing underscores and dashes from quoting artifacts.
        return trim($textbody, " \t\n\r\0\x0B_-");
    }

    /**
     * What they wrote, without the emails they are replying to, or null when it shows no sign of those.
     *
     * A reply to a reply has an "On <date>, <somebody> wrote:" for each email in it. AOL, Yahoo and Apple Mail do not
     * always mark the lines under them as quoted, so to cut at any but the first leaves an earlier email, and
     * somebody's address, in the message.
     */
    /**
     * Our tracked links and one-click unsubscribe links carry a key that signs the member in or acts for them,
     * and the key is not visible in them, so they are taken out whole. Text kept unstripped still needs this.
     */
    public function removeTrackedLinks(string $textbody): string
    {
        return preg_replace(
            '/https?:\/\/(?:'.$this->hostPattern(config('freegle.api.base_url')).')\/e\/d\/\S*'
            .'|https?:\/\/(?:'.$this->hostPattern(config('freegle.sites.user')).')\/one-click-unsubscribe\/\S*/i',
            '',
            $textbody
        );
    }

    private function aboveQuotedEmails(string $textbody): ?string
    {
        // On lines of its own: up to three, none of them blank or the start of another. It starts with the date,
        // the time and a comma, which tells it from a sentence such as "On 3 Jan 2027 at 10:00 I am free".
        $alone = '[ \t]*On [^\n<]{0,40}\b20\d\d\b[^\n<]{0,8}\b\d?\d[:.]\d\d[^\n,]{0,14},[^\n]*?'
            .'(?:\n(?!\s*\n|\s*On\b)[^\n]*?){0,2}?\bwrote:[ \t\r]*$';
        // Anywhere in a line that is not marked as quoted, because some clients put the whole email on one line. An
        // address before "wrote:" is enough to know it by. It starts at the last "On" before the address.
        $withAddress = '(?![ \t]*>)[^\n]*?\KOn (?:(?!\bOn )[^\n<]){0,160}<[^<>\n]+@[^<>\n]+>\s*wrote:';

        if (! preg_match_all("/^(?:$alone|$withAddress)/m", $textbody, $matches, PREG_OFFSET_CAPTURE)) {
            return null;
        }

        $theirs = '';
        $from = 0;
        $last = count($matches[0]) - 1;
        foreach ($matches[0] as $i => [$header, $at]) {
            $before = $theirs.substr($textbody, $from, $at - $from);
            $after = substr($textbody, $at + strlen($header));

            // A client that marks what it quotes: other lines between two quotes are theirs. Otherwise nothing tells
            // the lines below from theirs, and they are all taken to be quoted.
            if ($i === $last || ! str_starts_with(ltrim($after), '>')) {
                return trim($before) !== '' ? $before : null;
            }

            $theirs = $before;
            $from = $at + strlen($header);
        }

        return null;
    }

    /**
     * A pattern for the host (and any port) of the configured address, or one that matches nothing when none is set.
     */
    private function hostPattern(?string $url): string
    {
        $host = $url ? parse_url($url, PHP_URL_HOST) : null;

        return $host ? preg_quote($host, '/').'(?::\d+)?' : '(?!)';
    }

    /**
     * The text above the last line that starts with "On" and has a "wrote:" somewhere after it, or all of it when
     * there is no such line.
     *
     * This gives what preg_match('/(.*)^\s*On.*?wrote\:(\s*)/ms') put in its first group, in one pass. That pattern
     * tries every line start against the rest of the text, so a long run of blank lines took tens of seconds.
     */
    private function aboveLastOnWrote(string $textbody): string
    {
        $lastWrote = strrpos($textbody, 'wrote:');
        if ($lastWrote === false || ! preg_match_all('/^[^\S\n]*On/m', $textbody, $lines, PREG_OFFSET_CAPTURE)) {
            return $textbody;
        }

        // Each match starts at the beginning of its line and ends just after the "On".
        for ($i = count($lines[0]) - 1; $i >= 0; $i--) {
            [$text, $lineStart] = $lines[0][$i];
            if ($lineStart + strlen($text) <= $lastWrote) {
                return substr($textbody, 0, $lineStart);
            }
        }

        return $textbody;
    }

    /**
     * Strip common device/app signature lines.
     */
    private function stripSigs(string $textbody): string
    {
        $patterns = [
            '/^Get Outlook for Android.*/ims',
            '/^Get Outlook for IOS.*/ims',
            '/^Sent from my Xperia.*/ims',
            '/^Sent from the all-new AOL app.*/ims',
            '/^AOL (on|for) (Android|iOS|iPhone|iPad)\b.*/ims',
            '/^Sent from my BlueMail/ims',
            '/^Sent using the mail\.com mail app.*/ims',
            '/^Sent from my phone.*/ims',
            '/^Sent from my iPad.*/ims',
            '/^Sent from my .*smartphone\./ims',
            '/^Sent from my iPhone.*/ims',
            '/Sent.* from my iPhone/i',
            '/Sent via BT Email App/i',
            '/^Sent from EE.*/ims',
            '/^Sent from my Samsung device.*/ims',
            '/^Sent from my Galaxy.*/ims',
            '/^Sent from my Samsung Galaxy smartphone.*/ims',
            '/^Sent from my Windows Phone.*/ims',
            '/^Sent from the trash nothing! Mobile App.*/ims',
            '/^Sent from my account on trashnothing\.com.*/ims',
            '/^Save time browsing & posting to.*/ims',
            '/^Sent on the go from.*/ims',
            '/^Sent from Yahoo Mail.*/ims',
            '/^Sent from Windows Mail.*/ims',
            '/^Sent from Mail.*/ims',
            '/^Sent from my BlackBerry.*/ims',
            '/^Sent from my Huawei Mobile.*/ims',
            '/^Sent from my Huawei phone.*/ims',
            '/^Sent from myMail for iOS.*/ims',
            '/^Von meinem Samsung Galaxy Smartphone gesendet.*/ims',
            '/^Sent from Samsung Mobile.*/ims',
            '/^Sent using penguin power from my iPhone.*/ims',
        ];

        foreach ($patterns as $pattern) {
            $textbody = preg_replace($pattern, '', $textbody);
        }

        return $textbody;
    }
}
