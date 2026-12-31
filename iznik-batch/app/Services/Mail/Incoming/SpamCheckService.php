<?php

namespace App\Services\Mail\Incoming;

use App\Services\ContentCheckService;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Log;

/**
 * Spam detection service for incoming email.
 *
 * Implements all spam checks from the legacy V1 PHP Spam and MailRouter classes:
 * - Keyword matching (the concern_keywords list, through ContentCheckService)
 * - IP country blocking (spam_countries + GeoIP)
 * - IP whitelist (spam_whitelist_ips)
 * - Subject reuse detection across groups
 * - Bulk volunteer mail detection
 * - Greeting spam pattern detection
 * - Reference to known spammers
 * - Spamhaus DBL blacklist
 * - SpamAssassin/rspamd external scoring
 * - Review checks (scripts, money, external emails, language, links)
 * - Image spam detection (repeated hash)
 * - Our-domain spoofing detection
 */
class SpamCheckService
{
    // Thresholds matching legacy Spam.php constants
    public const GROUP_THRESHOLD = 20;

    public const SUBJECT_THRESHOLD = 30;

    // The subject reputation check below counts history over this trailing window rather than for
    // all time. Without it it accumulates years of legitimate subject reuse, which under
    // single-group posting (where a high distinct-group count is a much weaker signal) turns
    // it into a false-positive factory. 90 days keeps a meaningful spam window without that drift.
    public const HISTORY_WINDOW_DAYS = 90;

    public const IMAGE_THRESHOLD = 5;

    public const IMAGE_THRESHOLD_TIME = 24; // hours

    public const ASSASSIN_THRESHOLD = 8;

    // Spam reason constants matching legacy
    public const REASON_NOT_SPAM = 'NotSpam';

    public const REASON_COUNTRY_BLOCKED = 'CountryBlocked';

    public const REASON_SUBJECT_USED_FOR_DIFFERENT_GROUPS = 'SubjectUsedForDifferentGroups';

    public const REASON_SPAMASSASSIN = 'SpamAssassin';

    public const REASON_GREETING = 'Greetings spam';

    public const REASON_REFERRED_TO_SPAMMER = 'Referenced known spammer';

    public const REASON_KNOWN_KEYWORD = 'Known spam keyword';

    public const REASON_DBL = 'URL on DBL';

    public const REASON_BULK_VOLUNTEER_MAIL = 'BulkVolunteerMail';

    public const REASON_USED_OUR_DOMAIN = 'UsedOurDomain';

    public const REASON_WORRY_WORD = 'WorryWord';

    public const REASON_SCRIPT = 'Script';

    public const REASON_LINK = 'Link';

    public const REASON_MONEY = 'Money';

    public const REASON_EMAIL = 'Email';

    public const REASON_LANGUAGE = 'Language';

    public const REASON_IMAGE_SENT_MANY_TIMES = 'SameImage';

    // The two values of concern_keywords.action
    public const ACTION_SPAM = 'block';

    public const ACTION_REVIEW = 'flag';

    // Greetings for greeting spam detection
    private const GREETINGS = [
        'hello', 'salutations', 'hey', 'good morning', 'sup', 'hi',
        'good evening', 'good afternoon', 'greetings',
    ];

    // URL pattern matching legacy Utils::URL_PATTERN
    private const URL_PATTERN = '/https?:\/\/[^\s<>\'"]+/i';

    // Most distinct hosts in one mail that are looked up on the Spamhaus DBL.
    private const MAX_DBL_HOSTS = 20;

    // Most distinct addresses in one mail that are looked up among known spammers.
    private const MAX_SPAMMER_ADDRESSES = 20;

    // Email pattern matching legacy Message::EMAIL_REGEXP
    private const EMAIL_REGEXP = '/[a-zA-Z0-9._%+\-]+@[a-zA-Z0-9.\-]+\.[a-zA-Z]{2,}/';

    // Known bad URL patterns matching legacy Utils::URL_BAD
    private const URL_BAD = [
        'bit.do',
        'goo.gl/forms',
    ];

    public function __construct(private ?ContentCheckService $contentCheck = null) {}

    /**
     * The keyword list and its matching belong to ContentCheckService. This service keeps no copy, so a
     * keyword added in ModTools applies to the next mail.
     */
    private function contentCheck(): ContentCheckService
    {
        return $this->contentCheck ??= app(ContentCheckService::class);
    }

    /**
     * Run all message-level spam checks (matching legacy Spam::checkMessage).
     *
     * Returns null if message is clean, or [isSpam, reason, detail] if spam found.
     *
     * When $forChatReply is true, skip subject-based heuristics
     * (subject reuse, bulk-volunteer, greeting, subject-keyword) because the
     * subject of an email reply just echoes the original post's subject and
     * those checks produce guaranteed false positives.
     *
     * A flag keyword asks for a person to look; only a block keyword says the mail is spam. A caller that
     * drops mail or files it as spam passes ACTION_SPAM alone.
     *
     * @param  string[]  $keywordActions  Keyword actions that count
     * @return array{bool, string, string}|null
     */
    public function checkMessage(
        ParsedEmail $email,
        bool $forChatReply = false,
        array $keywordActions = [self::ACTION_REVIEW, self::ACTION_SPAM]
    ): ?array {
        $ip = $email->senderIp;
        $fromName = $email->fromName ?? '';
        $subject = $email->subject ?? '';
        $body = (new StripQuotedService)->strip($email->textBody ?? '');

        // Check for our-domain spoofing in from name
        $groupDomain = config('freegle.mail.group_domain');
        $userDomain = config('freegle.mail.user_domain');

        if (stripos($fromName, $groupDomain) !== false || stripos($fromName, $userDomain) !== false) {
            return [true, self::REASON_USED_OUR_DOMAIN, "Used our domain inside from name {$fromName}"];
        }

        // IP-based checks (only for non-TN, non-internal IPs)
        $fromTN = $email->isFromTrashNothing();

        if ($ip && ! $fromTN) {
            // Skip internal IPs
            if (str_starts_with($ip, '10.')) {
                $ip = null;
            } else {
                // Check IP whitelist
                if ($this->isIPWhitelisted($ip)) {
                    $ip = null;
                }
            }
        }

        if ($ip && ! $fromTN) {
            // Check IP country blocking
            $countryResult = $this->checkIPCountry($ip);
            if ($countryResult !== null) {
                return $countryResult;
            }
        }

        // Subject-based heuristics. Skipped for chat replies because the reply's
        // subject is just the original post's subject (e.g. "Washing Machine (BD4)"),
        // so subject-reuse/bulk/greeting checks are guaranteed false positives.
        $prunedSubject = $this->pruneSubject($subject);
        if (! $forChatReply) {
            // Subject reuse detection (only for subjects >= 10 chars)
            if (strlen($prunedSubject) >= 10) {
                $subjectResult = $this->checkSubjectReuse($prunedSubject);
                if ($subjectResult !== null) {
                    return $subjectResult;
                }
            }

            // Bulk volunteer mail detection
            $bulkResult = $this->checkBulkVolunteerMail($email);
            if ($bulkResult !== null) {
                return $bulkResult;
            }

            // Greeting spam detection
            $greetingResult = $this->checkGreetingSpam($prunedSubject, $body);
            if ($greetingResult !== null) {
                return $greetingResult;
            }
        }

        // Reference to known spammers
        $spammerRef = $this->checkReferToSpammer($body);
        if ($spammerRef !== null) {
            return [true, self::REASON_REFERRED_TO_SPAMMER, "Refers to known spammer {$spammerRef}"];
        }

        // Keyword-based spam checks (body + subject)
        $fromAddress = $email->fromAddress ?? '';
        $supportAddr = config('freegle.mail.noreply_addr', 'noreply@ilovefreegle.org');
        $infoAddr = 'info@'.explode('@', $supportAddr)[1];

        if ($fromAddress !== $supportAddr && $fromAddress !== $infoAddr) {
            $keywordResult = $this->checkSpamKeywords($body, $keywordActions);
            if ($keywordResult !== null) {
                return $keywordResult;
            }

            // Subject-keyword check skipped for chat replies (subject echoes original post).
            if (! $forChatReply) {
                $keywordResult = $this->checkSpamKeywords($subject, $keywordActions);
                if ($keywordResult !== null) {
                    return $keywordResult;
                }
            }
        }

        return null;
    }

    /**
     * Check message content for spam keywords.
     *
     * Also checks Spamhaus DBL for URLs and our-domain spoofing in URLs.
     *
     * @param  string  $message  Text to check
     * @param  array  $actions  Keyword actions to match (ACTION_SPAM, ACTION_REVIEW)
     * @return array{bool, string, string}|null
     */
    public function checkSpamKeywords(string $message, array $actions): ?array
    {
        $ret = null;

        // Strip job text URLs (matches legacy)
        $message = preg_replace('/\<https\:\/\/www\.ilovefreegle\.org\/jobs\/.*\>.*$/im', '', $message);

        // Decode HTML entities used by spammers
        $message = str_replace('&#616;', 'i', $message);
        $message = str_replace('&#537;', 's', $message);
        $message = str_replace('&#206;', 'I', $message);
        $message = str_replace('=C2', '£', $message);

        $hit = $this->contentCheck()->checkMailKeywords($message, $actions);
        if ($hit !== null) {
            $ret = [true, self::REASON_KNOWN_KEYWORD, "Refers to keyword '{$hit['keyword']}'"];
        }

        // Check URLs for Spamhaus DBL and our-domain spoofing
        if (preg_match_all(self::URL_PATTERN, $message, $matches)) {
            $checked = [];
            $groupDomain = config('freegle.mail.group_domain');
            $userDomain = config('freegle.mail.user_domain');

            // Spamhaus answers per host, so each host is asked once, and a mail with links to many hosts is only
            // asked about the first few. Each question is a DNS lookup that holds up the mail behind it.
            $dblListed = [];

            foreach ($matches[0] as $url) {
                // Check for bad URL patterns
                $bad = false;
                $url2 = str_replace(['http:', 'https:'], '', $url);
                foreach (self::URL_BAD as $badone) {
                    if (strpos($url2, $badone) !== false) {
                        $bad = true;
                    }
                }

                if (! $bad && strlen($url) > 0) {
                    $urlDomain = substr($url, strpos($url, '://') + 3);

                    if (! isset($checked[$urlDomain])) {
                        // Check Spamhaus DBL
                        $host = strtolower((string) parse_url("http://{$urlDomain}", PHP_URL_HOST));
                        if (! array_key_exists($host, $dblListed) && count($dblListed) < self::MAX_DBL_HOSTS) {
                            $dblListed[$host] = $this->checkSpamhausDbl("http://{$urlDomain}");
                        }

                        if ($dblListed[$host] ?? false) {
                            $ret = [true, self::REASON_DBL, "Blacklisted url {$urlDomain}"];
                            $checked[$urlDomain] = $ret;
                        }

                        // Check for our-domain spoofing in URLs
                        if (preg_match('/.+'.preg_quote($groupDomain, '/').'/', $urlDomain) ||
                            preg_match('/.+'.preg_quote($userDomain, '/').'/', $urlDomain)) {
                            $ret = [true, self::REASON_USED_OUR_DOMAIN, "Used our domain inside {$urlDomain}"];
                            $checked[$urlDomain] = $ret;
                        }
                    }
                }
            }
        }

        return $ret;
    }

    /**
     * Review check (matching legacy Spam::checkReview).
     *
     * Checks for: scripts, links, keywords, money symbols, external emails,
     * references to spammers, and non-English language.
     *
     * @param  string  $message  Text to check
     * @param  bool  $checkLanguage  Whether to check language
     * @return string|null Reason constant if review needed, null if clean
     */
    public function checkReview(string $message, bool $checkLanguage = true): ?string
    {
        // Spammer trick: encoded dot in URLs
        $message = str_replace('&#12290;', '.', $message);

        if (strlen($message) === 0) {
            return null;
        }

        $check = null;

        // Script tag detection
        if (! $check && stripos($message, '<script') !== false) {
            $check = self::REASON_SCRIPT;
        }

        // URL/link detection
        if (! $check) {
            $check = $this->checkReviewLinks($message);
        }

        // Keyword check (Review action only)
        if (! $check && $this->contentCheck()->checkMailKeywords($message, [self::ACTION_REVIEW]) !== null) {
            $check = self::REASON_KNOWN_KEYWORD;
        }

        // Money symbols
        if (! $check && (strpos($message, '$') !== false || strpos($message, '£') !== false || strpos($message, '(a)') !== false)) {
            $check = self::REASON_MONEY;
        }

        // External email addresses
        if (! $check) {
            $check = $this->checkExternalEmails($message);
        }

        // Reference to known spammer
        if (! $check && $this->checkReferToSpammer($message) !== null) {
            $check = self::REASON_REFERRED_TO_SPAMMER;
        }

        // Language detection
        if (! $check && $checkLanguage) {
            $check = $this->checkLanguage($message);
        }

        return $check;
    }

    /**
     * Check if IP is in the whitelist.
     */
    public function isIPWhitelisted(string $ip): bool
    {
        return DB::table('spam_whitelist_ips')
            ->where('ip', $ip)
            ->exists();
    }

    /**
     * Check IP against country blocklist via GeoIP.
     *
     * @return array{bool, string, string}|null
     */
    public function checkIPCountry(string $ip): ?array
    {
        $country = $this->lookupIPCountry($ip);
        if ($country === null) {
            return null;
        }

        $blocked = DB::table('spam_countries')
            ->where('country', $country)
            ->exists();

        if ($blocked) {
            return [true, self::REASON_COUNTRY_BLOCKED, "Blocking IP {$ip} as it's in {$country}"];
        }

        return null;
    }

    /**
     * Look up the country NAME for an IP address using GeoIP (used for the
     * country blocklist, which stores full names).
     *
     * This method can be overridden in tests to avoid requiring the GeoIP database.
     */
    protected function lookupIPCountry(string $ip): ?string
    {
        return $this->readGeoIPCountry($ip)?->name;
    }

    /**
     * Look up the ISO 3166-1 alpha-2 country CODE for an IP (e.g. "GB").
     *
     * Stored in messages.fromcountry so ModTools can flag posts from outside
     * the UK (MessageHistory.vue). The 2-letter code is expanded to a full
     * country name on read. Returns null when the country can't be determined,
     * matching V1's skip-on-error behaviour (Message.php / Spam.php).
     */
    public function lookupIPCountryCode(string $ip): ?string
    {
        return $this->readGeoIPCountry($ip)?->isoCode;
    }

    /**
     * Open the GeoIP database and resolve an IP to its country record, or null
     * on any failure (database absent, unresolvable IP). Shared by the name and
     * code lookups above. The name lookup stays overridable in tests, so the
     * existing country-block tests keep working without a database.
     */
    protected function readGeoIPCountry(string $ip): ?\GeoIp2\Record\Country
    {
        try {
            $mmdbPath = config('freegle.geoip.mmdb_path', '/usr/share/GeoIP/GeoLite2-Country.mmdb');
            if (! file_exists($mmdbPath)) {
                return null;
            }

            $reader = new \GeoIp2\Database\Reader($mmdbPath);

            return $reader->country($ip)->country;
        } catch (\Throwable $e) {
            // \Throwable (not just \Exception) so a missing geoip2 package
            // (class-not-found is an \Error) degrades to "unknown" rather than
            // fataling the mail pipeline - e.g. if vendor lags a deploy.
            Log::debug('GeoIP lookup failed', ['ip' => $ip, 'error' => $e->getMessage()]);

            return null;
        }
    }

    /**
     * Check if pruned subject has been used across too many groups.
     *
     * @return array{bool, string, string}|null
     */
    public function checkSubjectReuse(string $prunedSubject): ?array
    {
        $count = DB::table('messages_history')
            ->where('prunedsubject', 'LIKE', "{$prunedSubject}%")
            ->where('arrival', '>=', now()->subDays(self::HISTORY_WINDOW_DAYS))
            ->whereNotNull('groupid')
            ->distinct('groupid')
            ->count('groupid');

        if ($count >= self::SUBJECT_THRESHOLD) {
            // Check whitelist
            $whitelisted = DB::table('spam_whitelist_subjects')
                ->where('subject', $prunedSubject)
                ->exists();

            if (! $whitelisted) {
                return [true, self::REASON_SUBJECT_USED_FOR_DIFFERENT_GROUPS,
                    "Warning - subject {$prunedSubject} recently used on {$count} groups"];
            }
        }

        return null;
    }

    /**
     * Check if sender or subject has been sent to too many volunteer addresses.
     *
     * @return array{bool, string, string}|null
     */
    public function checkBulkVolunteerMail(ParsedEmail $email): ?array
    {
        $groupDomain = config('freegle.mail.group_domain');
        $from = $email->envelopeFrom;
        $subject = $email->subject ?? '';
        $cutoff = now()->subHours(24)->format('Y-m-d H:i:s');

        // Check sender to many volunteer addresses
        $senderCount = DB::table('messages')
            ->where('envelopefrom', $from)
            ->where('envelopeto', 'LIKE', "%-volunteers@{$groupDomain}")
            ->where('arrival', '>=', $cutoff)
            ->count();

        if ($senderCount >= self::GROUP_THRESHOLD) {
            return [true, self::REASON_BULK_VOLUNTEER_MAIL,
                "Warning - {$from} mailed {$senderCount} group volunteer addresses recently"];
        }

        // Check subject to many volunteer addresses
        $subjectCount = DB::table('messages')
            ->where('subject', 'LIKE', $subject)
            ->where('envelopeto', 'LIKE', "%-volunteers@{$groupDomain}")
            ->where('arrival', '>=', $cutoff)
            ->count();

        if ($subjectCount >= self::GROUP_THRESHOLD) {
            return [true, self::REASON_BULK_VOLUNTEER_MAIL,
                "Warning - subject {$subject} mailed to {$subjectCount} group volunteer addresses recently"];
        }

        return null;
    }

    /**
     * Check for greeting spam pattern (matching legacy Spam::checkMessage).
     *
     * Greeting spam has: greetings in subject + line1, OR greetings in line1 + line3,
     * combined with HTTP links or .php references.
     *
     * @return array{bool, string, string}|null
     */
    public function checkGreetingSpam(string $subject, string $body): ?array
    {
        if (stripos($body, 'http') === false && stripos($body, '.php') === false) {
            return null;
        }

        $lines = explode("\n", $body);
        $line1 = $lines[0] ?? '';
        $line3 = $lines[2] ?? '';

        $subjGreeting = false;
        $line1Greeting = false;
        $line3Greeting = false;

        foreach (self::GREETINGS as $greeting) {
            if (stripos($subject, $greeting) === 0) {
                $subjGreeting = true;
            }
            if (stripos($line1, $greeting) === 0) {
                $line1Greeting = true;
            }
            if (stripos($line3, $greeting) === 0) {
                $line3Greeting = true;
            }
        }

        if (($subjGreeting && $line1Greeting) || ($line1Greeting && $line3Greeting)) {
            return [true, self::REASON_GREETING, 'Message looks like a greetings spam'];
        }

        return null;
    }

    /**
     * Check if text references a known spammer's email address.
     *
     * @return string|null The spammer's email if found, null otherwise
     */
    public function checkReferToSpammer(string $text): ?string
    {
        if (strpos($text, '@') === false) {
            return null;
        }

        if (! preg_match_all(self::EMAIL_REGEXP, $text, $matches)) {
            return null;
        }

        // One query for the first few distinct addresses, matched exactly. The column's collation ignores case, as
        // LIKE did, and a % or _ in an address is only itself.
        $emails = array_slice(array_values(array_unique(array_map('strtolower', $matches[0]))), 0, self::MAX_SPAMMER_ADDRESSES);

        $found = DB::table('spam_users')
            ->join('users_emails', 'spam_users.userid', '=', 'users_emails.userid')
            ->where('spam_users.collection', 'Spammer')
            ->whereIn('users_emails.email', $emails)
            ->pluck('users_emails.email');

        if ($found->isEmpty()) {
            return null;
        }

        // The first address in the text that is a spammer's, as before.
        foreach ($emails as $email) {
            foreach ($found as $spammerEmail) {
                if (strtolower($spammerEmail) === $email) {
                    return $spammerEmail;
                }
            }
        }

        return $found->first();
    }

    /**
     * Check a URL against Spamhaus DBL.
     *
     * The lookup itself is a DNS query, made by SpamhausDblLookup, which is
     * resolved from the container so that the test suite can answer it without
     * the network.
     */
    public function checkSpamhausDbl(string $url): bool
    {
        try {
            // Extract domain from URL
            $parsed = parse_url($url);
            $host = $parsed['host'] ?? '';
            if (empty($host)) {
                return false;
            }

            // Strip www. prefix
            $host = preg_replace('/^www\./', '', $host);

            return app(SpamhausDblLookup::class)->isListed($host);
        } catch (\Exception $e) {
            Log::debug('Spamhaus DBL check failed', ['url' => $url, 'error' => $e->getMessage()]);

            return false;
        }
    }

    /**
     * Run SpamAssassin check via spamc (matching legacy MailRouter::checkSpam).
     *
     * Only checks messages whose subject is NOT in standard Freegle format
     * (e.g., "OFFER: Item (Location)").
     *
     * @param  string  $rawMessage  The full raw email message
     * @param  string  $subject  The message subject
     * @return array{float|null, bool} [score, isSpam]
     */
    public function checkSpamAssassin(string $rawMessage, string $subject): array
    {
        // Only content-check if subject is NOT in standard Freegle format
        if (preg_match('/.*?\:(.*)\(.*\)/', $subject)) {
            return [null, false];
        }

        $host = config('freegle.spam_check.spamassassin_host', '127.0.0.1');
        $port = (int) config('freegle.spam_check.spamassassin_port', 783);

        try {
            $score = $this->querySpamd($rawMessage, $host, $port);

            if ($score !== null && $score >= self::ASSASSIN_THRESHOLD) {
                return [$score, true];
            }

            return [$score, false];
        } catch (\Exception $e) {
            Log::warning('SpamAssassin check failed', ['error' => $e->getMessage()]);

            return [null, false];
        }
    }

    /**
     * Query spamd server. Can be overridden in tests.
     */
    protected function querySpamd(string $message, string $host, int $port): ?float
    {
        $socket = @fsockopen($host, $port, $errno, $errstr, 5);
        if (! $socket) {
            Log::warning('Cannot connect to spamd', ['host' => $host, 'port' => $port, 'error' => $errstr]);

            return null;
        }

        $length = strlen($message);
        // Must use SPAMC/1.2 — spamd rejects 1.5.
        $request = "CHECK SPAMC/1.2\r\nContent-length: {$length}\r\n\r\n{$message}";

        stream_set_timeout($socket, 30);
        fwrite($socket, $request);
        // Signal end-of-write so spamd knows the full message has been sent.
        stream_socket_shutdown($socket, STREAM_SHUT_WR);

        $response = '';
        while (! feof($socket)) {
            $response .= fread($socket, 8192);
            $info = stream_get_meta_data($socket);
            if ($info['timed_out']) {
                fclose($socket);
                Log::warning('SpamAssassin timed out after 30 seconds', ['host' => $host]);

                return null;
            }
        }
        fclose($socket);

        // Parse score from response: "Spam: True ; 15.5 / 5.0"
        if (preg_match('/Spam:\s*(True|False|Yes|No)\s*;\s*([\d.]+)\s*\//', $response, $matches)) {
            return (float) $matches[2];
        }

        return null;
    }

    /**
     * Check links in message for review (matching legacy Spam::checkReview link logic).
     */
    private function checkReviewLinks(string $message): ?string
    {
        // Check for removed URLs
        if (stripos($message, '(URL removed)') !== false) {
            return self::REASON_LINK;
        }

        if (preg_match_all(self::URL_PATTERN, $message, $matches)) {
            // Get whitelisted domains (count >= 3, length > 5, excluding shorteners)
            $whitelistedDomains = DB::table('spam_whitelist_links')
                ->where('count', '>=', 3)
                // keep-raw: LENGTH() has no builder method.
                ->whereRaw('LENGTH(domain) > 5')
                ->where('domain', 'NOT LIKE', '%linkedin%')
                ->where('domain', 'NOT LIKE', '%goo.gl%')
                ->where('domain', 'NOT LIKE', '%bit.ly%')
                ->where('domain', 'NOT LIKE', '%tinyurl%')
                ->pluck('domain')
                ->toArray();

            $valid = 0;
            $total = 0;

            foreach ($matches[0] as $url) {
                // Skip bad URLs
                $bad = false;
                $url2 = str_replace(['http:', 'https:'], '', $url);
                foreach (self::URL_BAD as $badone) {
                    if (strpos($url2, $badone) !== false) {
                        $bad = true;
                    }
                }

                if (! $bad && strlen($url) > 0) {
                    $domain = substr($url, strpos($url, '://') + 3);
                    $total++;
                    $trusted = false;

                    foreach ($whitelistedDomains as $whitelisted) {
                        if (stripos($domain, $whitelisted) === 0) {
                            $valid++;
                            $trusted = true;
                        }
                    }
                }
            }

            if ($valid < $total) {
                return self::REASON_LINK;
            }
        }

        return null;
    }

    /**
     * Check for external email addresses in message text.
     */
    private function checkExternalEmails(string $message): ?string
    {
        if (preg_match_all(self::EMAIL_REGEXP, $message, $matches)) {
            foreach ($matches[0] as $email) {
                // Exclude our domains, partner domains, noreply on our domain
                $isNoreplyOnOurDomain = stripos($email, 'noreply@') === 0 &&
                    stripos($email, 'ilovefreegle.org') !== false;

                if (! $this->isOurDomain($email) &&
                    strpos($email, 'trashnothing') === false &&
                    strpos($email, 'yahoogroups') === false &&
                    ! $isNoreplyOnOurDomain) {
                    return self::REASON_EMAIL;
                }
            }
        }

        return null;
    }

    /**
     * Check if email is on one of our domains (matching legacy Mail::ourDomain).
     */
    private function isOurDomain(string $email): bool
    {
        $internalDomains = config('freegle.mail.internal_domains', []);
        foreach ($internalDomains as $domain) {
            if (stripos($email, '@'.$domain) !== false) {
                return true;
            }
        }
        // Also check the base domain
        if (stripos($email, '@ilovefreegle.org') !== false) {
            return true;
        }

        return false;
    }

    /**
     * Check message language (matching legacy Spam::checkReview language detection).
     *
     * Only checks messages > 50 chars. Accepts English and Welsh.
     */
    private function checkLanguage(string $message): ?string
    {
        // Strip 'xxx' and trim
        $message = str_ireplace('xxx', '', strtolower(trim($message)));

        if (strlen($message) <= 50) {
            return null;
        }

        try {
            if (! class_exists(\Nitotm\Eld\LanguageDetector::class)) {
                return null;
            }

            static $eld = null;
            $eld ??= new \Nitotm\Eld\LanguageDetector();
            $res = $eld->detect($message);

            // Flag only when confident the text is neither English nor Welsh; ELD's
            // isReliable() leaves short/ambiguous text alone (Discourse #9919).
            if ($res->language !== 'en' && $res->language !== 'cy' && $res->isReliable()) {
                return self::REASON_LANGUAGE;
            }

            return null;
        } catch (\Exception $e) {
            Log::debug('Language detection failed', ['error' => $e->getMessage()]);

            return null;
        }
    }

    /**
     * Prune a subject line to its core content (matching legacy Message::getPrunedSubject).
     *
     * Strips OFFER/WANTED/TAKEN/RECEIVED prefix and location suffix.
     */
    public function pruneSubject(string $subject): string
    {
        // Strip standard prefixes: OFFER:, WANTED:, TAKEN:, RECEIVED:
        $subject = preg_replace('/^(OFFER|WANTED|TAKEN|RECEIVED)\s*:\s*/i', '', $subject);

        // Strip location suffix in parentheses at end
        $subject = preg_replace('/\s*\([^)]*\)\s*$/', '', $subject);

        return trim($subject);
    }

    /**
     * Check if a chat image hash has been used too many times recently.
     *
     * @return bool true if the image has been used more than IMAGE_THRESHOLD times
     */
    public function checkImageSpam(string $hash): bool
    {
        $count = DB::table('chat_images')
            ->join('chat_messages', 'chat_images.id', '=', 'chat_messages.imageid')
            ->where('chat_images.hash', $hash)
            ->where('chat_messages.date', '>', now()->subHours(self::IMAGE_THRESHOLD_TIME + 1))
            ->count();

        return $count > self::IMAGE_THRESHOLD;
    }
}
