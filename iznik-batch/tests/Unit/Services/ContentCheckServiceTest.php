<?php

namespace Tests\Unit\Services;

use App\Models\Membership;
use App\Models\Message;
use App\Models\MessageGroup;
use App\Services\ContentCheckService;
use App\Services\ContentEmbeddingService;
use Illuminate\Support\Facades\DB;
use PHPUnit\Framework\Attributes\DataProvider;
use ReflectionClass;
use Tests\TestCase;

class ContentCheckServiceTest extends TestCase
{
    protected ContentCheckService $service;

    protected function setUp(): void
    {
        parent::setUp();
        $this->service = new ContentCheckService();
    }

    // =========================================================================
    // Private method helpers via reflection
    // =========================================================================

    private function callPrivate(string $method, mixed ...$args): mixed
    {
        $ref = new ReflectionClass($this->service);
        $m = $ref->getMethod($method);
        $m->setAccessible(true);
        return $m->invoke($this->service, ...$args);
    }

    // =========================================================================
    // damerauLevenshtein — pure algorithm
    // =========================================================================

    #[DataProvider('damerauLevenshteinProvider')]
    public function test_damerau_levenshtein(string $a, string $b, int $expected): void
    {
        $dist = $this->callPrivate('damerauLevenshtein', $a, $b);
        $this->assertSame($expected, $dist);
    }

    public static function damerauLevenshteinProvider(): array
    {
        return [
            'identical strings'         => ['hello', 'hello', 0],
            'one insertion'             => ['hello', 'helllo', 1],
            'one deletion'              => ['helllo', 'hello', 1],
            'one substitution'          => ['hello', 'hxllo', 1],
            'adjacent transposition'    => ['beleived', 'believed', 1],
            'empty a'                   => ['', 'abc', 3],
            'empty b'                   => ['abc', '', 3],
            'both empty'                => ['', '', 0],
            'completely different'      => ['abc', 'xyz', 3],
            'two edits'                 => ['kitten', 'sitting', 3],
        ];
    }

    // =========================================================================
    // inflectionVariants — pure string logic
    // =========================================================================

    #[DataProvider('inflectionVariantsProvider')]
    public function test_inflection_variants_includes_expected(string $keyword, string $expectedVariant): void
    {
        $variants = $this->callPrivate('inflectionVariants', $keyword);
        $this->assertContains($expectedVariant, $variants, "Expected variant '{$expectedVariant}' for keyword '{$keyword}'");
    }

    public static function inflectionVariantsProvider(): array
    {
        return [
            'plural -s'          => ['sell', 'sells'],
            'plural -es'         => ['sell', 'selles'],
            '-ing suffix'        => ['sell', 'selling'],
            '-ed suffix'         => ['sell', 'selled'],
            '-y -> -ies'         => ['supply', 'supplies'],
            'CVC double+ed swap' => ['swap', 'swapped'],
            'CVC double+ing'     => ['swap', 'swapping'],
        ];
    }

    public function test_inflection_variants_no_cvc_when_ends_vowel(): void
    {
        // "true" ends in vowel 'e' — no CVC doubling
        $variants = $this->callPrivate('inflectionVariants', 'true');
        $this->assertNotContains('trueed', $variants);
        $this->assertNotContains('trueing', $variants);
    }

    // =========================================================================
    // matchesFuzzy — pure string matching (tested via public surface below)
    // =========================================================================

    public function test_matches_fuzzy_exact_match(): void
    {
        // Tested indirectly via checkVagueItem or via reflection
        $result = $this->callPrivate('matchesFuzzy', 'free stuff', 'stuff');
        $this->assertTrue($result);
    }

    public function test_matches_fuzzy_plural_inflection(): void
    {
        $result = $this->callPrivate('matchesFuzzy', 'selling drugs', 'sell');
        $this->assertTrue($result);
    }

    public function test_matches_fuzzy_strips_edge_punctuation(): void
    {
        $result = $this->callPrivate('matchesFuzzy', 'free (stuff)', 'stuff');
        $this->assertTrue($result);
    }

    public function test_matches_fuzzy_empty_keyword_returns_false(): void
    {
        $result = $this->callPrivate('matchesFuzzy', 'some text', '');
        $this->assertFalse($result);
    }

    public function test_matches_fuzzy_no_match(): void
    {
        $result = $this->callPrivate('matchesFuzzy', 'clean offer sofa', 'heroin');
        $this->assertFalse($result);
    }

    public function test_matches_fuzzy_transposition_for_long_keywords(): void
    {
        // "beleived" is an adjacent transposition of "believed"
        // (8 chars, damerau distance 1).
        $result = $this->callPrivate('matchesFuzzy', 'I beleived him', 'believed');
        $this->assertTrue($result);
    }

    public function test_matches_fuzzy_rejects_initial_consonant_swap(): void
    {
        // "hangers" vs "bangers" differ at position 0 — should NOT match
        $result = $this->callPrivate('matchesFuzzy', 'coat hangers', 'bangers');
        $this->assertFalse($result);
    }

    public function test_matches_fuzzy_rejects_single_substitution_word(): void
    {
        // "meditation" is one substitution from "medication" but a different word.
        $this->assertFalse($this->callPrivate('matchesFuzzy', 'meditation cushion', 'medication'));
        $this->assertTrue($this->callPrivate('matchesFuzzy', 'spare medication', 'medication'));
        $this->assertTrue($this->callPrivate('matchesFuzzy', 'spare medicaton', 'medication'));
    }

    public function test_matches_fuzzy_reads_each_new_text_and_repeated_or_numeric_words(): void
    {
        $repeated = str_repeat('sofa, ', 5000).'Beleived 12345678';
        $this->assertTrue($this->callPrivate('matchesFuzzy', $repeated, 'believed'));
        $this->assertTrue($this->callPrivate('matchesFuzzy', $repeated, 'sofa'));
        $this->assertTrue($this->callPrivate('matchesFuzzy', $repeated, '123456789'));
        // The next text is split afresh, not read from the last one.
        $this->assertFalse($this->callPrivate('matchesFuzzy', 'a clean offer', 'believed'));
        $this->assertTrue($this->callPrivate('matchesFuzzy', 'a clean offer', 'offer'));
    }

    public function test_within_one_edit_agrees_with_damerau_levenshtein(): void
    {
        mt_srand(7);
        $alphabet = 'abc';
        for ($n = 0; $n < 3000; $n++) {
            $a = '';
            $b = '';
            for ($i = mt_rand(0, 6); $i > 0; $i--) {
                $a .= $alphabet[mt_rand(0, 2)];
            }
            for ($i = mt_rand(0, 6); $i > 0; $i--) {
                $b .= $alphabet[mt_rand(0, 2)];
            }
            $this->assertSame(
                $this->callPrivate('damerauLevenshtein', $a, $b) <= 1,
                $this->callPrivate('withinOneEdit', $a, $b),
                "'$a' and '$b'"
            );
        }
    }

    public function test_matches_fuzzy_short_keyword_no_levenshtein(): void
    {
        // Short keywords (< 8 chars) use only exact/inflection, not levenshtein
        // "guns" ≠ "buns" (1 substitution at pos 0) — should not match
        $result = $this->callPrivate('matchesFuzzy', 'fresh buns for sale', 'guns');
        $this->assertFalse($result);
    }

    // =========================================================================
    // checkVagueItem — public, pure logic
    // =========================================================================

    #[DataProvider('vagueItemProvider')]
    public function test_check_vague_item(mixed $itemName, bool $expectFlag): void
    {
        $result = $this->service->checkVagueItem($itemName);

        if ($expectFlag) {
            $this->assertNotNull($result);
            $this->assertSame(ContentCheckService::CHECK_VAGUE, $result['check']);
        } else {
            $this->assertNull($result);
        }
    }

    public static function vagueItemProvider(): array
    {
        return [
            'null item'                  => [null, false],
            'empty string'               => ['', false],
            'whitespace only'            => ['   ', false],
            'specific item sofa'         => ['Sofa', false],
            'specific item TV'           => ['TV', false],
            'specific item PC'           => ['PC', false],
            'pure vague: stuff'          => ['stuff', true],
            'pure vague: things'         => ['things', true],
            'pure vague: items'          => ['items', true],
            'pure vague: junk'           => ['junk', true],
            'vague phrase: free stuff'   => ['free stuff', true],
            'vague: bits and pieces'     => ['bits and pieces', true],
            'mixed: assorted frames'     => ['assorted picture frames', false],
            'mixed: Marilyn stuff'       => ['Marilyn monroe stuff', false],
            'numeric token ignored'      => ['2024', false],
            'short token TV + vague'     => ['TV stuff', false], // "TV" is <=2 chars, ignored; "stuff" is vague but only 1 significant token
            'specific: computer desk'    => ['Computer desk', false],
            'vague: assorted'            => ['assorted', true],
            'mixed: assorted bike parts' => ['assorted bike parts', false],
            // Point 1: vocabulary gaps
            'vague: any'                 => ['Any', true],
            'vague: all'                 => ['all', true],
            'vague: everything'          => ['Everything', true],
            'vague: household goods'     => ['household goods', true],
            'vague: household items'     => ['household items', true],
            'vague: sundries'            => ['sundries', true],
            'vague: bric-a-brac'         => ['bric-a-brac', true],
            'vague: odds and ends'       => ['odds and ends', true],
            'vague: general'             => ['general', true],
            // Point 2: inflection folding
            'vague: thing (singular)'    => ['thing', true],
            'vague: item (singular)'     => ['item', true],
            // Point 3: category qualifiers don't rescue (vague + non-rescuing qualifier)
            'vague: assorted junk'       => ['assorted junk', true],
            'vague: various items'       => ['various items', true],
            'vague: miscellaneous stuff' => ['miscellaneous stuff', true],
            // Rescue still works for genuine specific tokens
            'specific rescues: vintage bundle' => ['vintage bundle', false],
            'specific rescues: baby bundle'    => ['baby bundle', false],
            'specific rescues: stamp collection' => ['stamp collection', false],
            // Point 7: ambiguous tokens alone don't flag
            'ambiguous alone: bundle'    => ['bundle', false],
            'ambiguous alone: collection' => ['collection', false],
            'ambiguous alone: lots'      => ['lots', false],
            'ambiguous alone: random'    => ['random', false],
            // Ambiguous + unambiguous vague still flags
            'ambiguous + vague: random stuff' => ['random stuff', true],
            'ambiguous + vague: bundle of junk' => ['bundle of junk', true],
        ];
    }

    // =========================================================================
    // checkPhoneNumbers — gated by group restrictpersonalinfo rule
    // =========================================================================

    #[DataProvider('phoneNumberProvider')]
    public function test_check_phone_numbers(string $subject, string $body, bool $expectFlag): void
    {
        // Phone number check is gated by restrictpersonalinfo; use a group that has it set.
        $group = $this->createTestGroup(['rules' => ['restrictpersonalinfo' => true]]);
        $result = $this->service->checkPhoneNumbers($subject, $body, $group->id);

        if ($expectFlag) {
            $this->assertNotNull($result);
            $this->assertSame(ContentCheckService::CHECK_PHONE_NUMBER, $result['check']);
            $this->assertSame('flag', $result['action']);
        } else {
            $this->assertNull($result);
        }
    }

    public function test_check_phone_numbers_not_flagged_without_group_rule(): void
    {
        // Groups without restrictpersonalinfo must not have posts flagged for phone numbers.
        $group = $this->createTestGroup();
        $result = $this->service->checkPhoneNumbers('', 'Call 07911 123456 for details', $group->id);

        $this->assertNull($result, 'Phone number must not flag when group has no restrictpersonalinfo rule');
    }

    public static function phoneNumberProvider(): array
    {
        return [
            'no number'                        => ['', 'Clean text', false],
            'UK mobile 07xxx'                  => ['', 'Call 07911 123456 for details', true],
            '+44 format'                       => ['', 'Ring +44 7911 123456', true],
            '0044 format'                      => ['', '0044 7911 123456', true],
            'landline 01xxx'                   => ['', '01234 567890 is our number', true],
            'number in subject'                => ['Call 07911 123456', '', true],
            'number with hyphens'              => ['', '07911-123-456', true],
            'too short number'                 => ['', '012 34', false],
            'postal code not a phone'          => ['', 'SW1A 1AA', false],
            'flat number not a phone'          => ['', 'Flat 12', false],
        ];
    }

    // =========================================================================
    // checkMessagingLinks — public, pure string matching
    // =========================================================================

    #[DataProvider('messagingLinkProvider')]
    public function test_check_messaging_links(string $subject, string $body, bool $expectFlag): void
    {
        $result = $this->service->checkMessagingLinks($subject, $body);

        if ($expectFlag) {
            $this->assertNotNull($result);
            $this->assertSame(ContentCheckService::CHECK_MESSAGING_LINK, $result['check']);
        } else {
            $this->assertNull($result);
        }
    }

    public static function messagingLinkProvider(): array
    {
        return [
            'no link'                    => ['Sofa available', 'Good condition', false],
            'whatsapp chat link'         => ['', 'Join us at chat.whatsapp.com/abc123', true],
            'wa.me link'                 => ['', 'Chat: wa.me/447911123456', true],
            'telegram t.me'              => ['', 'https://t.me/mygroup', true],
            'telegram.me'                => ['', 'telegram.me/join/xyz', true],
            'discord.gg'                 => ['', 'Join discord.gg/freegle', true],
            'discord invite'             => ['', 'discord.com/invite/abc', true],
            'signal.group'               => ['', 'https://signal.group/abc', true],
            'normal website'             => ['', 'See https://freegle.in for details', false],
            'link in subject'            => ['Join wa.me/group', '', true],
            'case insensitive'           => ['', 'Chat.WhatsApp.Com/group', true],
        ];
    }

    // =========================================================================
    // checkMoneySymbols — public, pure
    // =========================================================================

    #[DataProvider('moneySymbolProvider')]
    public function test_check_money_symbols(string $subject, string $body, bool $expectFlag): void
    {
        $result = $this->service->checkMoneySymbols($subject, $body);

        if ($expectFlag) {
            $this->assertNotNull($result);
            $this->assertSame(ContentCheckService::CHECK_MONEY, $result['check']);
            $this->assertSame('flag', $result['action']);
        } else {
            $this->assertNull($result);
        }
    }

    public static function moneySymbolProvider(): array
    {
        return [
            'no symbols'             => ['Sofa free', 'Take it', false],
            'pound in subject'       => ['Only £5', 'Great condition', true],
            'pound in body'          => ['Free sofa', 'Worth £200', true],
            'dollar in body'         => ['Free sofa', 'Worth $200', true],
            'both symbols'           => ['£ and $ offer', 'text', true],
            'euro symbol no flag'    => ['', '€100 value', false],
            'hash no flag'           => ['', '#100', false],
        ];
    }

    // =========================================================================
    // checkNotAnItem — public, pure (non-physical-item detection)
    // Positive/negative cases are drawn from the production reject log.
    // =========================================================================

    #[DataProvider('notAnItemProvider')]
    public function test_check_not_an_item(string $subject, string $body, ?string $category): void
    {
        $result = $this->service->checkNotAnItem($subject, $body);

        if ($category === null) {
            $this->assertNull($result, "Expected NO flag for: {$subject} {$body}");
        } else {
            $this->assertNotNull($result, "Expected a flag for: {$subject} {$body}");
            $this->assertSame(ContentCheckService::CHECK_NOT_AN_ITEM, $result['check']);
            $this->assertSame('flag', $result['action']);
            $this->assertSame($category, $result['category']);
        }
    }

    public static function notAnItemProvider(): array
    {
        return [
            // --- positives: flag, with expected category ---
            'cleaner wanted'      => ['WANTED: Cleaner wanted', '', 'service'],
            'man with a van'      => ['WANTED: Man with a Van', '', 'service'],
            'man and car removal' => ['WANTED: man and car removal', '', 'service'],
            'dog walker'          => ['WANTED: dog walker', '', 'service'],
            'babysitter needed'   => ['WANTED: babysitter needed', '', 'service'],
            'gardening service'   => ['OFFER: gardening service available', '', 'service'],
            'services plural'     => ['OFFER: Services', '', 'service'],
            'room to rent'        => ['OFFER: Room to rent', '', 'accommodation'],
            'warehouse to rent'   => ['WANTED: Storage warehouse to rent', '', 'accommodation'],
            'garage to rent'      => ['WANTED: Lockup garage to rent', '', 'accommodation'],
            'lodger'              => ['WANTED: lodger wanted', '', 'accommodation'],
            'job vacancy'         => ['', 'I have a job vacancy to fill', 'work'],
            'part time job'       => ['WANTED: part time job', '', 'work'],
            'food advice'         => ['WANTED: Food advice', '', 'advice'],

            // --- negatives: real production items that must NOT trip ---
            'vacuum cleaner'      => ['OFFER: Shark vacuum cleaner', '', null],
            'patio cleaner'       => ['OFFER: Patio Cleaner', '', null],
            'plain vacuum'        => ['WANTED: Vacuum cleaner', '', null],
            'removal boxes'       => ['WANTED: Removal boxes', '', null],
            'hair removal cream'  => ['OFFER: Nads hair removal cream', '', null],
            'job lot'             => ['OFFER: job lot of books', '', null],
            'dinner service'      => ['OFFER: Dinner service', '', null],
            'ladder loan'         => ['WANTED: Ladder loan', '', null],
            'loan camera'         => ['WANTED: Loan IR camera', '', null],
            'gardeners world'     => ["OFFER: Gardener's World magazines", '', null],
            'decorator spares'    => ['OFFER: Decorator spares', '', null],
            'different items'     => ['WANTED: different items', '', null],
            'lifted turf'         => ['OFFER: Lifted turf', '', null],
            'guitar tutor'        => ['OFFER: Guitar tutor', '', null],
            'plain sofa'          => ['WANTED: Sofa', '', null],
            'garden soil'         => ['OFFER: Garden soil', '', null],
            'motorway services'   => ['WANTED: footstool', 'Collection near the motorway services', null],
        ];
    }

    // =========================================================================
    // checkGreetingSpam — public, pure
    // =========================================================================

    #[DataProvider('greetingSpamProvider')]
    public function test_check_greeting_spam(string $subject, string $body, bool $expectFlag): void
    {
        $result = $this->service->checkGreetingSpam($subject, $body);

        if ($expectFlag) {
            $this->assertNotNull($result);
            $this->assertSame(ContentCheckService::CHECK_GREETING_SPAM, $result['check']);
            $this->assertSame('flag', $result['action']);
        } else {
            $this->assertNull($result);
        }
    }

    public static function greetingSpamProvider(): array
    {
        return [
            'no greeting no link'       => ['Sofa', 'Good condition sofa available', false],
            'greeting no link'          => ['', 'Hello, I have a sofa to give away', false],
            'no greeting with http'     => ['', 'See https://example.com for info', false],
            'hello + http link'         => ['', 'Hello, visit https://buy-here.com', true],
            'hi + http link'            => ['Hi there', 'Check https://site.com', true],
            'hey + www link'            => ['', 'Hey visit www.site.com today', true],
            'good morning + http'       => ['', 'Good morning, see https://offer.com', true],
            'salutations + www'         => ['', 'Salutations! www.spam.com', true],
            'greetings + link'          => ['', 'Greetings from https://site.org', true],
            'good evening + link'       => ['', 'Good evening, http://spam.biz', true],
            'sup + link'                => ['Sup', 'https://buy.com', true],
            'greeting case insensitive' => ['', 'HELLO check https://site.com', true],
        ];
    }

    // =========================================================================
    // checkSpamhaus — injectable DNS, no network calls
    // =========================================================================

    public function test_check_spamhaus_no_urls_returns_null(): void
    {
        $result = $this->service->checkSpamhaus('Free sofa', 'Good condition', fn($d) => []);
        $this->assertNull($result);
    }

    public function test_check_spamhaus_clean_domain_returns_null(): void
    {
        $called = [];
        $dns = function (string $domain) use (&$called): array {
            $called[] = $domain;
            return [];
        };

        $result = $this->service->checkSpamhaus('', 'See https://freegle.in for info', $dns);
        $this->assertNull($result);
        $this->assertNotEmpty($called);
    }

    public function test_check_spamhaus_blocked_domain_returns_flag(): void
    {
        $dns = fn(string $d) => [['ip' => '127.0.0.2']]; // non-empty = blocked

        $result = $this->service->checkSpamhaus('', 'Check https://spam-site.com for offers', $dns);
        $this->assertNotNull($result);
        $this->assertSame(ContentCheckService::CHECK_SPAMHAUS_DBL, $result['check']);
        $this->assertSame('flag', $result['action']);
        $this->assertStringContainsString('spam-site.com', $result['detail']);
    }

    public function test_check_spamhaus_only_first_blocked_url_returned(): void
    {
        $calls = [];
        $dns = function (string $domain) use (&$calls): array {
            $calls[] = $domain;
            // Block only the second domain
            return str_contains($domain, 'second') ? [['ip' => '127.0.0.2']] : [];
        };

        $result = $this->service->checkSpamhaus(
            '',
            'First https://first-clean.com then https://second-blocked.com',
            $dns
        );

        $this->assertNotNull($result);
        $this->assertStringContainsString('second-blocked.com', $result['detail']);
    }

    public function test_check_spamhaus_strips_www_prefix(): void
    {
        $checked = [];
        $dns = function (string $domain) use (&$checked): array {
            $checked[] = $domain;
            return [];
        };

        $this->service->checkSpamhaus('', 'Visit www.example.com today', $dns);

        // www. should be stripped before DNS lookup
        foreach ($checked as $domain) {
            $this->assertStringNotContainsString('www.', $domain);
        }
    }

    // =========================================================================
    // checkLanguage — pure (uses language detection library)
    // =========================================================================

    public function test_check_language_short_text_skipped(): void
    {
        // Text <= 80 chars is never checked regardless of content
        $result = $this->service->checkLanguage('', 'Hola'); // 4 chars
        $this->assertNull($result);
    }

    public function test_check_language_english_text_accepted(): void
    {
        $text = 'I have a sofa and two chairs that I no longer need. They are in good condition and free to collect.';
        $result = $this->service->checkLanguage('', $text);
        $this->assertNull($result);
    }

    public function test_check_language_real_world_terse_english_reply_not_flagged(): void
    {
        // Regression: this exact production chat reply (chat_messages 108721900)
        // was shown in ModTools chat review as "It might not be in English". At 60
        // chars it now falls below the 80-char detection gate, so it is no longer
        // checked — it was a false positive (terse English the library misranks as
        // a Latinate conlang). Uses the REAL detector (not a mock).
        $text = "Yes please can collect.Paul\n\nPossible collection times: Asap";
        $this->assertLessThan(80, strlen(trim($text)));
        $result = $this->service->checkLanguage('', $text);
        $this->assertNull($result, 'Terse English reply must not be flagged as non-English');
    }

    public function test_check_language_long_english_not_flagged_with_restricted_set(): void
    {
        // Longer English (>80 chars) where the FULL library would rank a Latinate
        // conlang (Interlingua/Occitan) top; with the restricted UK language set
        // English ranks top, so it is accepted. Uses the REAL detector to lock in
        // that the restricted set prevents conlang false positives (Discourse #9481).
        $text = 'Hi there, yes I would love these if still available, I can come and collect them this afternoon if that suits you, thank you so much';
        $this->assertGreaterThan(80, strlen($text));
        $result = $this->service->checkLanguage('', $text);
        $this->assertNull($result, 'Long English must rank English top with the restricted set and not be flagged');
    }

    public function test_check_language_xxx_stripped_before_check(): void
    {
        // "xxx" in text gets stripped; resulting text may still be checkable
        $text = 'I have xxx a sofa and chairs that I no longer need. They are in good condition and free to collect from SE1.';
        $result = $this->service->checkLanguage('', $text);
        $this->assertNull($result); // English after stripping xxx
    }

    public function test_check_language_flagged_for_non_english(): void
    {
        // Clear Spanish, well over 80 chars — ELD is confident, so it must flag.
        $text = 'Tengo un sofá que ya no necesito. Está en buenas condiciones y se puede recoger en cualquier momento del día. Contacta conmigo si estás interesado.';
        $result = $this->service->checkLanguage('', $text);
        $this->assertNotNull($result, 'Confident Spanish must be flagged');
        $this->assertSame(ContentCheckService::CHECK_LANGUAGE, $result['check']);
    }

    public function test_check_language_terse_list_style_english_not_flagged(): void
    {
        // Regression (Discourse #9919): a plainly-English offer that is all English
        // words, numbers and standard abbreviations. The old trigram library ranked
        // this as a Latinate language and false-flagged it; ELD picks English. Real detector.
        $text = 'Fridge freezer Beko W60 H180 good working order free to collect only from HA8 mon to fri evenings please, first to reply gets it.';
        $this->assertGreaterThan(80, strlen($text));
        $result = $this->service->checkLanguage('', $text);
        $this->assertNull($result, 'All-English-words offer must not be flagged as foreign (#9919)');
    }

    public function test_check_language_french_offer_flagged(): void
    {
        // A genuinely French offer that the old 0.8 ratio let through as a false
        // negative — ELD detects it confidently. Real detector.
        $text = 'Bonjour, je donne un canapé en bon état, à récupérer rapidement chez moi cette semaine, merci beaucoup et bonne journée à tous.';
        $result = $this->service->checkLanguage('', $text);
        $this->assertNotNull($result, 'Confident French must be flagged');
        $this->assertSame(ContentCheckService::CHECK_LANGUAGE, $result['check']);
    }

    public function test_check_language_text_below_80_chars_skipped(): void
    {
        // The detection gate was raised 50→80: detection is a coin-flip on short
        // text, so a sub-80-char message is skipped before detection even if a
        // detector would flag it. This is how terse English replies (Discourse
        // #9481) stop being false-flagged.
        $alwaysFlags = static fn(string $text) => ['fr' => 0.90, 'en' => 0.10];
        $text = 'Yes please can collect this thanks very much';
        $this->assertLessThanOrEqual(80, strlen($text));
        $result = $this->service->checkLanguage('', $text, $alwaysFlags);
        $this->assertNull($result, 'Sub-80-char text must be skipped before language detection');
    }

    public function test_clearly_non_english_still_flagged_with_v1_threshold(): void
    {
        // A message the detector confidently identifies as French must still be flagged.
        $nonEnglishDetector = static fn(string $text) => ['lang' => 'fr', 'reliable' => true];
        $text = 'Hi, is the sofa still available? I can collect on Saturday morning if that works for you. Thanks.';
        $result = $this->service->checkLanguage('', $text, $nonEnglishDetector);
        $this->assertNotNull($result);
        $this->assertEquals(ContentCheckService::CHECK_LANGUAGE, $result['check']);
    }

    // =========================================================================
    // isGroupModerated — needs DB
    // =========================================================================

    public function test_is_group_moderated_no_settings_returns_false(): void
    {
        $group = $this->createTestGroup();
        DB::table('groups')->where('id', $group->id)->update(['settings' => null]);

        $this->assertFalse($this->service->isGroupModerated($group->id));
    }

    public function test_is_group_moderated_empty_settings_returns_false(): void
    {
        $group = $this->createTestGroup();
        DB::table('groups')->where('id', $group->id)->update(['settings' => json_encode([])]);

        $this->assertFalse($this->service->isGroupModerated($group->id));
    }

    public function test_is_group_moderated_setting_on(): void
    {
        $group = $this->createTestGroup();
        DB::table('groups')->where('id', $group->id)->update([
            'settings' => json_encode(['moderated' => 1]),
        ]);

        $this->assertTrue($this->service->isGroupModerated($group->id));
    }

    public function test_is_group_moderated_setting_off(): void
    {
        $group = $this->createTestGroup();
        DB::table('groups')->where('id', $group->id)->update([
            'settings' => json_encode(['moderated' => false]),
        ]);

        $this->assertFalse($this->service->isGroupModerated($group->id));
    }

    public function test_is_group_moderated_ignores_rules_questionnaire(): void
    {
        // rules.fullymoderated is the member-facing questionnaire answer, not
        // the enforcement setting - it must not hold posts (Discourse #9987).
        $group = $this->createTestGroup();
        DB::table('groups')->where('id', $group->id)->update([
            'rules'    => json_encode(['fullymoderated' => true]),
            'settings' => json_encode(['moderated' => 0]),
        ]);

        $this->assertFalse($this->service->isGroupModerated($group->id));
    }

    public function test_is_group_moderated_nonexistent_group_returns_false(): void
    {
        $this->assertFalse($this->service->isGroupModerated(999999999));
    }

    // =========================================================================
    // isUserModerated — needs DB
    // =========================================================================

    public function test_is_user_moderated_null_status_is_moderated(): void
    {
        $user  = $this->createTestUser();
        $group = $this->createTestGroup();
        // Membership with NULL ourPostingStatus
        DB::table('memberships')->insert([
            'userid'  => $user->id,
            'groupid' => $group->id,
            'role'    => Membership::ROLE_MEMBER,
            'collection' => 'Approved',
            'emailfrequency' => -2,
            'ourPostingStatus' => null,
            'added'   => now(),
        ]);

        $msg = $this->createTestMessage($user, $group);

        $this->assertTrue($this->service->isUserModerated($msg->id, $group->id, $user->id));
    }

    public function test_is_user_moderated_explicit_moderated_status(): void
    {
        $user  = $this->createTestUser();
        $group = $this->createTestGroup();
        DB::table('memberships')->insert([
            'userid'  => $user->id,
            'groupid' => $group->id,
            'role'    => Membership::ROLE_MEMBER,
            'collection' => 'Approved',
            'emailfrequency' => -2,
            'ourPostingStatus' => 'MODERATED',
            'added'   => now(),
        ]);

        $msg = $this->createTestMessage($user, $group);

        $this->assertTrue($this->service->isUserModerated($msg->id, $group->id, $user->id));
    }

    public function test_is_user_moderated_prohibited_status(): void
    {
        $user  = $this->createTestUser();
        $group = $this->createTestGroup();
        DB::table('memberships')->insert([
            'userid'  => $user->id,
            'groupid' => $group->id,
            'role'    => Membership::ROLE_MEMBER,
            'collection' => 'Approved',
            'emailfrequency' => -2,
            'ourPostingStatus' => 'PROHIBITED',
            'added'   => now(),
        ]);

        $msg = $this->createTestMessage($user, $group);

        $this->assertTrue($this->service->isUserModerated($msg->id, $group->id, $user->id));
    }

    public function test_is_user_moderated_default_status_not_moderated(): void
    {
        // ENUM values are MODERATED / DEFAULT / PROHIBITED / UNMODERATED
        // (see memberships migration). DEFAULT means standard posting → not moderated.
        $user  = $this->createTestUser();
        $group = $this->createTestGroup();
        DB::table('memberships')->insert([
            'userid'  => $user->id,
            'groupid' => $group->id,
            'role'    => Membership::ROLE_MEMBER,
            'collection' => 'Approved',
            'emailfrequency' => -2,
            'ourPostingStatus' => 'DEFAULT',
            'added'   => now(),
        ]);

        $msg = $this->createTestMessage($user, $group);

        $this->assertFalse($this->service->isUserModerated($msg->id, $group->id, $user->id));
    }

    public function test_is_user_moderated_no_membership_is_moderated(): void
    {
        $user  = $this->createTestUser();
        $group = $this->createTestGroup();
        // No membership inserted
        $msg = $this->createTestMessage($user, $group);

        $this->assertTrue($this->service->isUserModerated($msg->id, $group->id, $user->id));
    }

    public function test_is_user_moderated_no_membership_on_a_tn_post_is_not_moderated(): void
    {
        // A TN API post is placed on the group its coordinates resolve to, not one
        // the poster chose, so the poster is frequently not a member and
        // GroupPostIngestionService falls back to the 'DEFAULT' a brand-new member
        // gets. Those posts now arrive Pending awaiting this check, so calling the
        // missing membership "moderated" would strand every one of them in the mod
        // queue with nothing able to promote it.
        $user  = $this->createTestUser();
        $group = $this->createTestGroup();
        // No membership inserted.
        $msg = $this->createTestMessage($user, $group, ['tnpostid' => 'tn-no-membership-' . uniqid()]);

        $this->assertFalse($this->service->isUserModerated($msg->id, $group->id, $user->id));
    }

    public function test_is_user_moderated_tn_post_still_respects_an_explicit_moderated_membership(): void
    {
        // The TN fallback above applies ONLY when there is no membership at all - a
        // real moderated membership still moderates.
        $user  = $this->createTestUser();
        $group = $this->createTestGroup();
        DB::table('memberships')->insert([
            'userid'  => $user->id,
            'groupid' => $group->id,
            'role'    => Membership::ROLE_MEMBER,
            'collection' => 'Approved',
            'emailfrequency' => -2,
            'ourPostingStatus' => 'MODERATED',
            'added'   => now(),
        ]);

        $msg = $this->createTestMessage($user, $group, ['tnpostid' => 'tn-moderated-' . uniqid()]);

        $this->assertTrue($this->service->isUserModerated($msg->id, $group->id, $user->id));
    }

    public function test_is_user_moderated_case_insensitive_moderated(): void
    {
        $user  = $this->createTestUser();
        $group = $this->createTestGroup();
        DB::table('memberships')->insert([
            'userid'  => $user->id,
            'groupid' => $group->id,
            'role'    => Membership::ROLE_MEMBER,
            'collection' => 'Approved',
            'emailfrequency' => -2,
            'ourPostingStatus' => 'moderated', // lowercase
            'added'   => now(),
        ]);

        $msg = $this->createTestMessage($user, $group);

        $this->assertTrue($this->service->isUserModerated($msg->id, $group->id, $user->id));
    }

    public function test_is_user_moderated_looks_up_fromuser_from_message(): void
    {
        $user  = $this->createTestUser();
        $group = $this->createTestGroup();
        DB::table('memberships')->insert([
            'userid'  => $user->id,
            'groupid' => $group->id,
            'role'    => Membership::ROLE_MEMBER,
            'collection' => 'Approved',
            'emailfrequency' => -2,
            'ourPostingStatus' => 'DEFAULT',
            'added'   => now(),
        ]);

        $msg = $this->createTestMessage($user, $group);

        // Pass null for fromuser — should look it up from messages table
        $this->assertFalse($this->service->isUserModerated($msg->id, $group->id, null));
    }

    // =========================================================================
    // checkConcernKeywords — needs DB (concern_keywords table)
    // =========================================================================

    public function test_check_concern_keywords_empty_table_returns_null(): void
    {
        // No keywords in DB
        $result = $this->service->checkConcernKeywords('free sofa', 'good condition', 1);
        $this->assertNull($result);
    }

    public function test_check_concern_keywords_fuzzy_match(): void
    {
        DB::table('concern_keywords')->insert([
            'keyword'    => 'heroin',
            'category'   => 'substance_regulated',
            'match_mode' => 'fuzzy',
            'scope'      => 'global',
            'group_id'   => 0,
            'action'     => 'block',
        ]);

        $result = $this->service->checkConcernKeywords('free heroin', 'good stuff', 1);
        $this->assertNotNull($result);
        $this->assertSame(ContentCheckService::CHECK_CONCERN_KEYWORD, $result['check']);
        $this->assertSame('substance_regulated', $result['category']);
        $this->assertSame('block', $result['action']);
    }

    public function test_check_concern_keywords_literal_match(): void
    {
        DB::table('concern_keywords')->insert([
            'keyword'    => 'knives',
            'category'   => 'review',
            'match_mode' => 'literal',
            'scope'      => 'global',
            'group_id'   => 0,
            'action'     => 'flag',
        ]);

        $result = $this->service->checkConcernKeywords('', 'I have some knives available', 1);
        $this->assertNotNull($result);
        $this->assertSame('flag', $result['action']);
    }

    public function test_check_concern_keywords_regex_match(): void
    {
        DB::table('concern_keywords')->insert([
            'keyword'    => 'crack\s+cocaine',
            'category'   => 'substance_regulated',
            'match_mode' => 'regex',
            'scope'      => 'global',
            'group_id'   => 0,
            'action'     => 'block',
        ]);

        $result = $this->service->checkConcernKeywords('', 'selling crack cocaine cheap', 1);
        $this->assertNotNull($result);
        $this->assertSame(ContentCheckService::CHECK_CONCERN_KEYWORD, $result['check']);
    }

    // Regression test for Discourse #10024: a regex-mode concern keyword must
    // report the text it actually matched in the post, not the raw pattern -
    // a moderator reading "Matched concern keyword 'crack\s+cocaine'" has no
    // idea what in the post triggered it.
    public function test_check_concern_keywords_regex_match_reports_matched_text_not_pattern(): void
    {
        DB::table('concern_keywords')->insert([
            'keyword'    => 'crack\s+cocaine',
            'category'   => 'substance_regulated',
            'match_mode' => 'regex',
            'scope'      => 'global',
            'group_id'   => 0,
            'action'     => 'block',
        ]);

        $result = $this->service->checkConcernKeywords('', 'selling crack cocaine cheap', 1);
        $this->assertNotNull($result);
        $this->assertSame('crack cocaine', $result['keyword'], 'keyword should be the matched text, not the regex pattern');
        $this->assertSame("Matched concern keyword 'crack cocaine'", $result['detail']);
        $this->assertStringNotContainsString('\s+', $result['detail'], 'detail must not leak the raw regex pattern');
    }

    public function test_check_concern_keywords_exclude_pattern_skips(): void
    {
        DB::table('concern_keywords')->insert([
            'keyword'    => 'guns',
            'category'   => 'review',
            'match_mode' => 'fuzzy',
            'scope'      => 'global',
            'group_id'   => 0,
            'action'     => 'flag',
            'exclude'    => 'toy|water\s+guns',
        ]);

        // Should be excluded because body matches the exclude pattern
        $result = $this->service->checkConcernKeywords('', 'water guns for kids', 1);
        $this->assertNull($result);
    }

    public function test_check_concern_keywords_allowed_category_skipped(): void
    {
        DB::table('concern_keywords')->insert([
            'keyword'    => 'sofa',
            'category'   => 'allowed',  // Should be excluded from checks
            'match_mode' => 'literal',
            'scope'      => 'global',
            'group_id'   => 0,
            'action'     => 'flag',
        ]);

        $result = $this->service->checkConcernKeywords('Free sofa', 'collect anytime', 1);
        $this->assertNull($result);
    }

    public function test_check_concern_keywords_group_scoped_matches_own_group(): void
    {
        $group = $this->createTestGroup();

        DB::table('concern_keywords')->insert([
            'keyword'    => 'badword',
            'category'   => 'review',
            'match_mode' => 'literal',
            'scope'      => 'group',
            'group_id'   => $group->id,
            'action'     => 'flag',
        ]);

        $result = $this->service->checkConcernKeywords('', 'contains badword text', $group->id);
        $this->assertNotNull($result);
    }

    public function test_check_concern_keywords_group_scoped_no_match_other_group(): void
    {
        $group = $this->createTestGroup();

        DB::table('concern_keywords')->insert([
            'keyword'    => 'badword',
            'category'   => 'review',
            'match_mode' => 'literal',
            'scope'      => 'group',
            'group_id'   => $group->id,
            'action'     => 'flag',
        ]);

        // Different group — should not match
        $result = $this->service->checkConcernKeywords('', 'contains badword text', $group->id + 999);
        $this->assertNull($result);
    }

    // =========================================================================
    // checkPerGroupWorryWords — needs DB
    // =========================================================================

    public function test_check_per_group_worry_words_no_settings_returns_null(): void
    {
        $group = $this->createTestGroup();
        // No spammers.worrywords in settings

        $result = $this->service->checkPerGroupWorryWords('free sofa', 'good condition', $group->id);
        $this->assertNull($result);
    }

    public function test_check_per_group_worry_words_matches(): void
    {
        $group = $this->createTestGroup();
        DB::table('groups')->where('id', $group->id)->update([
            'settings' => json_encode(['spammers' => ['worrywords' => 'dodgy, scammer']]),
        ]);

        $result = $this->service->checkPerGroupWorryWords('', 'this seller is a scammer', $group->id);
        $this->assertNotNull($result);
        $this->assertSame(ContentCheckService::CHECK_PER_GROUP_WORRY, $result['check']);
        $this->assertSame('flag', $result['action']);
    }

    public function test_check_per_group_worry_words_no_match(): void
    {
        $group = $this->createTestGroup();
        DB::table('groups')->where('id', $group->id)->update([
            'settings' => json_encode(['spammers' => ['worrywords' => 'dodgy, scammer']]),
        ]);

        $result = $this->service->checkPerGroupWorryWords('free chair', 'collect from SE1', $group->id);
        $this->assertNull($result);
    }

    /**
     * A community's word has to match wherever it stands as a word, as a Freegle-wide one does.
     * Compared with whole space-separated tokens alone, "cat" missed all of these.
     */
    #[\PHPUnit\Framework\Attributes\DataProvider('textHoldingTheWordCat')]
    public function test_check_per_group_worry_words_matches_the_word_wherever_it_stands(string $text): void
    {
        $group = $this->createTestGroup();
        DB::table('groups')->where('id', $group->id)->update([
            'settings' => json_encode(['spammers' => ['worrywords' => 'dodgy, Cat']]),
        ]);

        foreach ([[$text, ''], ['', $text]] as [$subject, $body]) {
            $result = $this->service->checkPerGroupWorryWords($subject, $body, $group->id);

            $this->assertNotNull($result, $text);
            $this->assertSame(ContentCheckService::CHECK_PER_GROUP_WORRY, $result['check']);
            $this->assertSame('Cat', $result['keyword']);
        }
    }

    public static function textHoldingTheWordCat(): array
    {
        return [
            'beside a slash'      => ['Small cat/dog bed'],
            'beside a hyphen'     => ['Large cat-carrier'],
            'after a full stop'   => ['Free to collect.Cat not included'],
            'in styled letters'   => ["Lovely \u{1D41C}\u{1D41A}\u{1D42D} needs a home"],
            'with invisible text' => ["Lovely c\u{200B}at needs a home"],
        ];
    }

    public function test_check_per_group_worry_words_does_not_match_inside_a_longer_word(): void
    {
        $group = $this->createTestGroup();
        DB::table('groups')->where('id', $group->id)->update([
            'settings' => json_encode(['spammers' => ['worrywords' => 'cat']]),
        ]);

        $this->assertNull($this->service->checkPerGroupWorryWords('Argos catalogue', 'Education books, cat5 cable', $group->id));
    }

    public function test_check_per_group_worry_words_multiword_phrase_matches(): void
    {
        // Discourse #9620 post 283: "free or at a discounted price" bypassed the
        // content filter. Mods configured "discounted price" as a two-word worry
        // word. matchesFuzzy() compared individual whitespace tokens against the
        // full phrase, so "discounted" ≠ "discounted price" → no match.
        $group = $this->createTestGroup();
        DB::table('groups')->where('id', $group->id)->update([
            'settings' => json_encode(['spammers' => ['worrywords' => 'discounted price']]),
        ]);

        $result = $this->service->checkPerGroupWorryWords(
            '',
            'I can give it away free or at a discounted price if needed',
            $group->id
        );
        $this->assertNotNull($result, 'Multi-word worry word "discounted price" must flag text containing that phrase');
        $this->assertSame(ContentCheckService::CHECK_PER_GROUP_WORRY, $result['check']);
    }

    public function test_check_per_group_worry_words_multiword_phrase_no_partial_match(): void
    {
        // "discounted price" as a phrase must NOT match text that only contains
        // "discounted" (one word) or "price" (one word) separately.
        $group = $this->createTestGroup();
        DB::table('groups')->where('id', $group->id)->update([
            'settings' => json_encode(['spammers' => ['worrywords' => 'discounted price']]),
        ]);

        $result = $this->service->checkPerGroupWorryWords(
            '',
            'Collection any time, discounted delivery not available, just free',
            $group->id
        );
        $this->assertNull($result, '"discounted price" phrase must not fire when only "discounted" appears alone');
    }

    public function test_matches_fuzzy_multiword_phrase_matches_in_haystack(): void
    {
        // matchesFuzzy() must handle multi-word keywords — the root cause of #9620.
        $result = $this->callPrivate('matchesFuzzy', 'free or at a discounted price today', 'discounted price');
        $this->assertTrue($result, 'matchesFuzzy must match a two-word keyword phrase found in the haystack');
    }

    public function test_matches_fuzzy_multiword_phrase_no_match_when_absent(): void
    {
        $result = $this->callPrivate('matchesFuzzy', 'free sofa in good condition', 'discounted price');
        $this->assertFalse($result);
    }

    // =========================================================================
    // checkKnownSpammer — needs DB
    // =========================================================================

    public function test_check_known_spammer_no_email_in_text_returns_null(): void
    {
        $result = $this->service->checkKnownSpammer('No email addresses here, just plain text.');
        $this->assertNull($result);
    }

    public function test_check_known_spammer_unknown_email_returns_null(): void
    {
        $result = $this->service->checkKnownSpammer('Contact legit@example.com for the sofa');
        $this->assertNull($result);
    }

    public function test_check_known_spammer_known_spammer_email_returns_flag(): void
    {
        $spammer = $this->createTestUser(['email_preferred' => 'spammer@evil.com']);

        DB::table('spam_users')->insert([
            'userid'     => $spammer->id,
            'collection' => 'Spammer',
            'added'      => now(),
        ]);

        // Insert the email directly — createTestUser already does this, but ensure preferred email matches
        DB::table('users_emails')
            ->where('userid', $spammer->id)
            ->update(['email' => 'spammer@evil.com']);

        $result = $this->service->checkKnownSpammer('Contact spammer@evil.com for this offer');
        $this->assertNotNull($result);
        $this->assertSame(ContentCheckService::CHECK_KNOWN_SPAMMER, $result['check']);
        $this->assertStringContainsString('spammer@evil.com', $result['detail']);
    }

    // =========================================================================
    // checkImageSpam — needs DB
    // =========================================================================

    public function test_check_image_spam_no_attachments_returns_null(): void
    {
        $user  = $this->createTestUser();
        $group = $this->createTestGroup();
        $msg   = $this->createTestMessage($user, $group);
        // No attachments

        $result = $this->service->checkImageSpam($msg->id);
        $this->assertNull($result);
    }

    public function test_check_image_spam_no_hash_on_attachment_returns_null(): void
    {
        $user  = $this->createTestUser();
        $group = $this->createTestGroup();
        $msg   = $this->createTestMessage($user, $group);

        DB::table('messages_attachments')->insert([
            'msgid' => $msg->id,
            'hash'  => null,
        ]);

        $result = $this->service->checkImageSpam($msg->id);
        $this->assertNull($result);
    }

    public function test_check_image_spam_under_threshold_returns_null(): void
    {
        $user  = $this->createTestUser();
        $group = $this->createTestGroup();
        $msg   = $this->createTestMessage($user, $group);

        $hash = 'testhash_' . uniqid();
        DB::table('messages_attachments')->insert([
            'msgid' => $msg->id,
            'hash'  => $hash,
        ]);

        // Only 1 occurrence (the message itself) — below threshold of 5
        DB::table('messages')->where('id', $msg->id)->update(['arrival' => now()->subHours(1)]);

        $result = $this->service->checkImageSpam($msg->id);
        $this->assertNull($result);
    }

    public function test_check_image_spam_above_threshold_returns_flag(): void
    {
        // messages_attachments.hash is VARCHAR(16); cap to fit so the inserted
        // value round-trips and matches the message string verbatim.
        $hash = substr('spamhash_' . uniqid(), 0, 16);
        $user  = $this->createTestUser();
        $group = $this->createTestGroup();

        // Create 6 messages with the same image hash within 24h
        for ($i = 0; $i < 6; $i++) {
            $msg = $this->createTestMessage($user, $group);
            DB::table('messages')->where('id', $msg->id)->update(['arrival' => now()->subHours(1)]);
            DB::table('messages_attachments')->insert([
                'msgid' => $msg->id,
                'hash'  => $hash,
            ]);
        }

        // Check the last message
        $result = $this->service->checkImageSpam($msg->id);
        $this->assertNotNull($result);
        $this->assertSame(ContentCheckService::CHECK_IMAGE_SPAM, $result['check']);
        $this->assertSame('flag', $result['action']);
        $this->assertStringContainsString($hash, $result['detail']);
    }

    public function test_check_image_spam_old_occurrences_not_counted(): void
    {
        $hash = 'oldhash_' . uniqid();
        $user  = $this->createTestUser();
        $group = $this->createTestGroup();

        // 4 messages with same hash but older than 24h
        for ($i = 0; $i < 4; $i++) {
            $msg = $this->createTestMessage($user, $group);
            DB::table('messages')->where('id', $msg->id)->update(['arrival' => now()->subHours(30)]);
            DB::table('messages_attachments')->insert([
                'msgid' => $msg->id,
                'hash'  => $hash,
            ]);
        }

        // One recent message with same hash — total within 24h = 1, below threshold
        $recentMsg = $this->createTestMessage($user, $group);
        DB::table('messages')->where('id', $recentMsg->id)->update(['arrival' => now()->subMinutes(5)]);
        DB::table('messages_attachments')->insert([
            'msgid' => $recentMsg->id,
            'hash'  => $hash,
        ]);

        $result = $this->service->checkImageSpam($recentMsg->id);
        $this->assertNull($result);
    }

    // =========================================================================
    // checkGreetingSpam — boundary: both greeting keywords
    // =========================================================================

    public function test_check_greeting_spam_good_afternoon_with_link(): void
    {
        $result = $this->service->checkGreetingSpam('', 'Good afternoon, visit https://buy.com now');
        $this->assertNotNull($result);
        $this->assertSame(ContentCheckService::CHECK_GREETING_SPAM, $result['check']);
    }

    // =========================================================================
    // checkMoneySymbols — boundary: only in combined text
    // =========================================================================

    public function test_check_money_symbols_pound_unicode(): void
    {
        // Unicode pound sign
        $result = $this->service->checkMoneySymbols('', "Worth \xc2\xa3200");
        $this->assertNotNull($result);
    }

    // =========================================================================
    // checkVagueItem — boundary: all-vague multi-word
    // =========================================================================

    public function test_check_vague_item_mixed_separators(): void
    {
        // Separators include hyphen and slash per the regex
        $result = $this->service->checkVagueItem('bits/pieces');
        // "bits" and "pieces" are both > 2 chars and vague
        $this->assertNotNull($result);
    }

    public function test_check_vague_item_only_stopwords_not_flagged(): void
    {
        // All tokens are stopwords — significantCount = 0 → not flagged
        $result = $this->service->checkVagueItem('and the or');
        $this->assertNull($result);
    }

    // =========================================================================
    // Block keywords are absolute
    //
    // A keyword with action 'block' is matched against the text as written:
    // the 'allowed' whitelist removal does not run first, the innocent-context
    // sidecar is not asked, literal matching is Unicode-aware, and a block hit
    // is reported ahead of any flag hit. Each of these once switched a block
    // keyword off with no error.
    // =========================================================================

    public function test_block_keyword_matches_despite_an_overlapping_allowed_entry(): void
    {
        // Allowed 'shop' used to be stripped first, leaving 'ilovefreegle.' for
        // the block keyword 'Ilovefreegle.shop' to match against.
        DB::table('concern_keywords')->insertOrIgnore([
            'keyword' => 'shop', 'category' => 'allowed', 'action' => 'flag',
            'match_mode' => 'literal', 'scope' => 'global', 'group_id' => 0,
        ]);
        DB::table('concern_keywords')->insertOrIgnore([
            'keyword' => 'Ilovefreegle.shop', 'category' => 'scam', 'action' => 'block',
            'match_mode' => 'literal', 'scope' => 'global', 'group_id' => 0,
        ]);

        $text = "(copy and paste into your browser):\nilovefreegle.shop\n\nOnce confirmed the funds will be credited.";

        $result = $this->service->checkConcernKeywords('', $text, 0);
        $this->assertNotNull($result, 'an allowed word inside a block keyword must not defeat the block');
        $this->assertSame('block', $result['action']);
        $this->assertSame('Ilovefreegle.shop', $result['keyword']);

        $this->assertNotNull($this->service->checkBlockKeywords('', $text), 'the block-only check must agree');
        $this->assertNotNull($this->service->checkChatMessage($text), 'and so must the chat check');
    }

    public function test_block_keyword_is_not_waived_by_the_innocent_context_check(): void
    {
        $embedding = $this->createMock(ContentEmbeddingService::class);
        $embedding->method('isInnocentContext')->willReturn(true);
        $service = new ContentCheckService($embedding);

        $blockWord = 'testblockword' . uniqid();
        $flagWord = 'testflagword' . uniqid();
        DB::table('concern_keywords')->insert([
            ['keyword' => $blockWord, 'category' => 'scam', 'action' => 'block',
             'match_mode' => 'literal', 'scope' => 'global', 'group_id' => 0],
            ['keyword' => $flagWord, 'category' => 'scam', 'action' => 'flag',
             'match_mode' => 'literal', 'scope' => 'global', 'group_id' => 0],
        ]);

        $blocked = $service->checkConcernKeywords('', "please confirm at {$blockWord} now", 0);
        $this->assertNotNull($blocked, 'a sidecar vote of "innocent" must not switch off a block keyword');
        $this->assertSame('block', $blocked['action']);

        // Flag keywords keep the waiver: that is what it is for.
        $this->assertNull($service->checkConcernKeywords('', "please confirm at {$flagWord} now", 0));
    }

    public function test_literal_keyword_in_bold_unicode_matches_bold_unicode_text(): void
    {
        // Scam mail writes its text in mathematical-bold letters to dodge filters.
        // ASCII \b treats every such letter as a boundary, so the keyword could
        // never match; the boundary must be Unicode-aware.
        $keyword = '𝐓𝐡𝐞 𝐯𝐚𝐥𝐮𝐞 𝐨𝐟 𝐭𝐡𝐞 𝐠𝐢𝐟𝐭 𝐯𝐨𝐮𝐜𝐡𝐞𝐫 𝐢𝐬 𝟏𝟎𝟎 𝐆𝐁𝐏';
        DB::table('concern_keywords')->insertOrIgnore([
            'keyword' => $keyword, 'category' => 'scam', 'action' => 'block',
            'match_mode' => 'literal', 'scope' => 'global', 'group_id' => 0,
        ]);

        $text = "𝐇𝐞𝐥𝐥𝐨, 𝐝𝐞𝐚𝐫 𝐮𝐬𝐞𝐫,\n\n𝐓𝐡𝐞 𝐯𝐚𝐥𝐮𝐞 𝐨𝐟 𝐭𝐡𝐞 𝐠𝐢𝐟𝐭 𝐯𝐨𝐮𝐜𝐡𝐞𝐫 𝐢𝐬 𝟏𝟎𝟎 𝐆𝐁𝐏\n\n𝐓𝐨 𝐚𝐜𝐭𝐢𝐯𝐚𝐭𝐞 𝐭𝐡𝐞 𝐯𝐨𝐮𝐜𝐡𝐞𝐫";

        $result = $this->service->checkConcernKeywords('', $text, 0);
        $this->assertNotNull($result, 'a bold-Unicode literal keyword must match bold-Unicode text');
        $this->assertSame($keyword, $result['keyword']);
    }

    public function test_literal_keyword_is_case_insensitive_and_whole_word(): void
    {
        $word = 'Testblockword' . uniqid();
        DB::table('concern_keywords')->insert([
            'keyword' => $word, 'category' => 'scam', 'action' => 'block',
            'match_mode' => 'literal', 'scope' => 'global', 'group_id' => 0,
        ]);

        $this->assertNotNull($this->service->checkBlockKeywords('', 'see ' . strtoupper($word) . ' here'));
        $this->assertNull($this->service->checkBlockKeywords('', 'see ' . $word . 'extra here'), 'still whole-word');
    }

    public function test_block_hit_is_reported_ahead_of_an_earlier_flag_hit(): void
    {
        $flagWord = 'aaaflagword' . uniqid();
        $blockWord = 'zzzblockword' . uniqid();
        DB::table('concern_keywords')->insert([
            ['keyword' => $flagWord, 'category' => 'review', 'action' => 'flag',
             'match_mode' => 'literal', 'scope' => 'global', 'group_id' => 0],
            ['keyword' => $blockWord, 'category' => 'scam', 'action' => 'block',
             'match_mode' => 'literal', 'scope' => 'global', 'group_id' => 0],
        ]);

        $result = $this->service->checkConcernKeywords('', "{$flagWord} and {$blockWord}", 0);
        $this->assertNotNull($result);
        $this->assertSame('block', $result['action'], 'a text matching both must be blocked, not merely flagged');
    }

    public function test_check_block_keywords_can_be_restricted_to_ids(): void
    {
        $one = 'testblockone' . uniqid();
        $two = 'testblocktwo' . uniqid();
        $idOne = DB::table('concern_keywords')->insertGetId([
            'keyword' => $one, 'category' => 'scam', 'action' => 'block',
            'match_mode' => 'literal', 'scope' => 'global', 'group_id' => 0,
        ]);
        DB::table('concern_keywords')->insert([
            'keyword' => $two, 'category' => 'scam', 'action' => 'block',
            'match_mode' => 'literal', 'scope' => 'global', 'group_id' => 0,
        ]);

        $this->assertNotNull($this->service->checkBlockKeywords('', "has {$two}"));
        $this->assertNull($this->service->checkBlockKeywords('', "has {$two}", [$idOne]));
        $this->assertNotNull($this->service->checkBlockKeywords('', "has {$one}", [$idOne]));
    }
}
