<?php

namespace Tests\Unit\Services\Mail\Incoming;

use App\Services\Mail\Incoming\ParsedEmail;
use App\Services\Mail\Incoming\SpamCheckService;
use App\Services\Mail\Incoming\SpamhausDblLookup;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Schema;
use Tests\Support\AddsConcernKeywords;
use Tests\Support\EmailFixtures;
use Tests\TestCase;

/**
 * Tests for SpamCheckService - all spam detection features.
 *
 * Matches the legacy V1 PHP Spam and MailRouter checks.
 */
class SpamCheckServiceTest extends TestCase
{
    use AddsConcernKeywords;
    use EmailFixtures;

    private SpamCheckService $service;

    protected function setUp(): void
    {
        parent::setUp();
        $this->service = new SpamCheckService;
    }

    // ========================================
    // IP Whitelist Tests
    // ========================================

    public function test_ip_not_whitelisted_returns_false(): void
    {
        $this->assertFalse($this->service->isIPWhitelisted('192.168.1.1'));
    }

    public function test_ip_whitelisted_returns_true(): void
    {
        DB::table('spam_whitelist_ips')->insert([
            'ip' => '10.20.30.40',
            'comment' => 'Test whitelist',
            'date' => now(),
        ]);

        $this->assertTrue($this->service->isIPWhitelisted('10.20.30.40'));
    }

    // ========================================
    // IP Country Blocking Tests
    // ========================================

    public function test_ip_country_not_blocked_returns_null(): void
    {
        // Use a testable subclass to mock GeoIP
        $service = $this->createServiceWithMockedGeoIP('United Kingdom');

        $this->assertNull($service->checkIPCountry('1.2.3.4'));
    }

    public function test_ip_country_blocked_returns_spam_result(): void
    {
        DB::table('spam_countries')->insert([
            'country' => 'Nigeria',
        ]);

        $service = $this->createServiceWithMockedGeoIP('Nigeria');
        $result = $service->checkIPCountry('1.2.3.4');

        $this->assertNotNull($result);
        $this->assertTrue($result[0]);
        $this->assertEquals(SpamCheckService::REASON_COUNTRY_BLOCKED, $result[1]);
        $this->assertStringContainsString('Nigeria', $result[2]);
    }

    public function test_ip_country_unknown_returns_null(): void
    {
        $service = $this->createServiceWithMockedGeoIP(null);
        $this->assertNull($service->checkIPCountry('1.2.3.4'));
    }

    public function test_lookup_ip_country_code_returns_iso_code(): void
    {
        // The ISO code is what gets stored in messages.fromcountry on incoming
        // mail, so ModTools can flag posts from outside the UK.
        $service = $this->createServiceWithMockedGeoIPCode('GB');
        $this->assertSame('GB', $service->lookupIPCountryCode('1.2.3.4'));
    }

    public function test_lookup_ip_country_code_returns_null_when_unresolved(): void
    {
        // Fail-soft: no country resolved (e.g. private IP or absent database)
        // stores NULL rather than breaking the post.
        $service = $this->createServiceWithMockedGeoIPCode(null);
        $this->assertNull($service->lookupIPCountryCode('192.168.1.1'));
    }

    // ========================================
    // Subject Reuse Detection Tests
    // ========================================

    public function test_subject_under_threshold_returns_null(): void
    {
        $this->assertNull($this->service->checkSubjectReuse('Test item for sale'));
    }

    public function test_subject_over_threshold_returns_spam_result(): void
    {
        for ($i = 0; $i < SpamCheckService::SUBJECT_THRESHOLD + 1; $i++) {
            $group = $this->createTestGroup();
            DB::table('messages_history')->insert([
                'prunedsubject' => 'Spam subject line',
                'groupid' => $group->id,
                'arrival' => now(),
            ]);
        }

        $result = $this->service->checkSubjectReuse('Spam subject line');

        $this->assertNotNull($result);
        $this->assertTrue($result[0]);
        $this->assertEquals(SpamCheckService::REASON_SUBJECT_USED_FOR_DIFFERENT_GROUPS, $result[1]);
    }

    public function test_subject_over_threshold_but_whitelisted_returns_null(): void
    {
        for ($i = 0; $i < SpamCheckService::SUBJECT_THRESHOLD + 1; $i++) {
            $group = $this->createTestGroup();
            DB::table('messages_history')->insert([
                'prunedsubject' => 'Whitelisted subject',
                'groupid' => $group->id,
                'arrival' => now(),
            ]);
        }

        DB::table('spam_whitelist_subjects')->insert([
            'subject' => 'Whitelisted subject',
            'comment' => 'Known good subject',
            'date' => now(),
        ]);

        $this->assertNull($this->service->checkSubjectReuse('Whitelisted subject'));
    }

    public function test_subject_ignores_history_outside_window(): void
    {
        // A subject reused across many groups, but all older than the history window, must not be
        // flagged - the check used to accumulate subject history indefinitely.
        for ($i = 0; $i < SpamCheckService::SUBJECT_THRESHOLD + 1; $i++) {
            $group = $this->createTestGroup();
            DB::table('messages_history')->insert([
                'prunedsubject' => 'Old reused subject',
                'groupid' => $group->id,
                'arrival' => now()->subDays(SpamCheckService::HISTORY_WINDOW_DAYS + 1),
            ]);
        }

        $this->assertNull($this->service->checkSubjectReuse('Old reused subject'));
    }

    // ========================================
    // Greeting Spam Tests
    // ========================================

    public function test_greeting_spam_with_subject_and_line1_greeting_plus_link(): void
    {
        $result = $this->service->checkGreetingSpam(
            'Hello there friend',
            "Hello how are you?\nThis is something\nhttp://evil.com/spam"
        );

        $this->assertNotNull($result);
        $this->assertEquals(SpamCheckService::REASON_GREETING, $result[1]);
    }

    public function test_greeting_spam_with_line1_and_line3_greeting_plus_link(): void
    {
        $result = $this->service->checkGreetingSpam(
            'Some subject',
            "Hi friend\nsome text\nHey there\nhttp://evil.com/spam"
        );

        $this->assertNotNull($result);
        $this->assertEquals(SpamCheckService::REASON_GREETING, $result[1]);
    }

    public function test_no_greeting_spam_without_link(): void
    {
        $this->assertNull($this->service->checkGreetingSpam(
            'Hello',
            "Hello there\nsome text\nHi again"
        ));
    }

    public function test_no_greeting_spam_with_link_but_no_greeting(): void
    {
        $this->assertNull($this->service->checkGreetingSpam(
            'OFFER: Sofa (London)',
            "I have a sofa\nhttp://example.com/photo\nPlease collect"
        ));
    }

    // ========================================
    // Reference to Known Spammer Tests
    // ========================================

    public function test_no_spammer_reference_returns_null(): void
    {
        $this->assertNull($this->service->checkReferToSpammer('Normal message with user@example.com'));
    }

    public function test_spammer_reference_returns_email(): void
    {
        $spammer = $this->createTestUser();
        DB::table('spam_users')->insert([
            'userid' => $spammer->id,
            'collection' => 'Spammer',
            'added' => now(),
        ]);

        $spammerEmail = $spammer->emails->first()->email;
        $result = $this->service->checkReferToSpammer("Contact me at {$spammerEmail} for details");

        $this->assertEquals($spammerEmail, $result);
    }

    public function test_no_at_sign_skips_spammer_check(): void
    {
        $this->assertNull($this->service->checkReferToSpammer('No email addresses here'));
    }

    // ========================================
    // Keyword-Based Spam Tests
    // ========================================

    public function test_spam_keyword_detected(): void
    {
        $this->addConcernKeyword('Western Union', 'block');

        $result = $this->service->checkSpamKeywords(
            'Please send money via Western Union',
            [SpamCheckService::ACTION_SPAM]
        );

        $this->assertNotNull($result);
        $this->assertEquals(SpamCheckService::REASON_KNOWN_KEYWORD, $result[1]);
    }

    public function test_review_keyword_detected(): void
    {
        $this->addConcernKeyword('earn money', 'flag');

        $result = $this->service->checkSpamKeywords(
            'You can earn money fast',
            [SpamCheckService::ACTION_REVIEW]
        );

        $this->assertNotNull($result);
    }

    public function test_keyword_with_exclude_pattern_not_flagged(): void
    {
        $this->addConcernKeyword('free', 'block', exclude: 'freegle');

        $result = $this->service->checkSpamKeywords(
            'I love freegle free stuff',
            [SpamCheckService::ACTION_SPAM]
        );

        // The exclude pattern 'freegle' matches, so it should NOT flag
        $this->assertNull($result);
    }

    public function test_keyword_not_matching_action_not_flagged(): void
    {
        $this->addConcernKeyword('suspicious', 'flag');

        $result = $this->service->checkSpamKeywords(
            'This is suspicious',
            [SpamCheckService::ACTION_SPAM]  // Only checking Spam, not Review
        );

        $this->assertNull($result);
    }

    public function test_html_entity_decoding_catches_obfuscated_spam(): void
    {
        $this->addConcernKeyword('Isis', 'block');

        $result = $this->service->checkSpamKeywords(
            'Join &#206;&#537;&#616;&#537;',  // Obfuscated "Isis"
            [SpamCheckService::ACTION_SPAM]
        );

        $this->assertNotNull($result);
    }

    public function test_url_in_job_post_not_flagged(): void
    {
        $this->addConcernKeyword('click here', 'block');

        $result = $this->service->checkSpamKeywords(
            '<https://www.ilovefreegle.org/jobs/12345> click here for job details',
            [SpamCheckService::ACTION_SPAM]
        );

        // The job URL line is stripped, so 'click here' in same line goes too
        $this->assertNull($result);
    }

    /**
     * The mail check once read a list of its own, so a keyword added in ModTools did nothing to mail. There
     * is one Freegle-wide list, and no older table is left to read by mistake.
     */
    public function test_there_is_one_keyword_list(): void
    {
        $this->assertTrue(Schema::hasTable('concern_keywords'));
        $this->assertFalse(Schema::hasTable('spam_keywords'), 'spam_keywords was replaced by concern_keywords');
        $this->assertFalse(Schema::hasTable('worrywords'), 'worrywords was replaced by concern_keywords');
    }

    public function test_a_new_keyword_applies_to_the_next_mail(): void
    {
        $text = "Seasonal Gift\n\nA special prize from S&T!";
        $this->assertNull($this->service->checkSpamKeywords($text, [SpamCheckService::ACTION_SPAM]));

        $this->addConcernKeyword('A special prize from S&T');

        $result = $this->service->checkSpamKeywords($text, [SpamCheckService::ACTION_SPAM]);
        $this->assertNotNull($result);
        $this->assertSame("Refers to keyword 'A special prize from S&T'", $result[2]);
    }

    /** These words matter in a post. In a letter they are ordinary. */
    public function test_keywords_about_what_a_post_offers_do_not_mark_mail_as_spam(): void
    {
        $this->addConcernKeyword('zzcash', 'flag', 'review', 'fuzzy');
        $this->addConcernKeyword('zzhostel', 'flag', 'safeguarding');
        $this->addConcernKeyword('zzpoison', 'block', 'substance_regulated', 'fuzzy');
        $both = [SpamCheckService::ACTION_SPAM, SpamCheckService::ACTION_REVIEW];

        foreach (['zzcash', 'zzhostel', 'zzpoison'] as $word) {
            $this->assertNull($this->service->checkSpamKeywords("I wanted to ask about {$word} please", $both), $word);
        }

        $this->addConcernKeyword('zzvoucher', 'flag', 'review');
        $this->assertNotNull($this->service->checkSpamKeywords('I wanted to ask about zzvoucher please', $both));
    }

    // ========================================
    // Our Domain Spoofing in URLs Tests
    // ========================================

    public function test_our_domain_spoofing_in_url_detected(): void
    {
        $result = $this->service->checkSpamKeywords(
            'Visit http://evil.groups.ilovefreegle.org/phishing',
            [SpamCheckService::ACTION_SPAM]
        );

        $this->assertNotNull($result);
        $this->assertEquals(SpamCheckService::REASON_USED_OUR_DOMAIN, $result[1]);
    }

    public function test_url_on_spamhaus_dbl_is_spam(): void
    {
        $this->app->instance(SpamhausDblLookup::class, new SpamhausDblLookup(listed: ['bad.example.com']));

        $result = $this->service->checkSpamKeywords(
            'Visit https://www.bad.example.com/offer now',
            [SpamCheckService::ACTION_SPAM]
        );

        $this->assertNotNull($result);
        $this->assertEquals(SpamCheckService::REASON_DBL, $result[1]);
        $this->assertStringContainsString('www.bad.example.com', $result[2]);
    }

    public function test_url_not_on_spamhaus_dbl_is_not_spam(): void
    {
        $this->app->instance(SpamhausDblLookup::class, new SpamhausDblLookup(listed: ['bad.example.com']));

        $this->assertNull($this->service->checkSpamKeywords(
            'Visit https://www.good.example.com/offer now',
            [SpamCheckService::ACTION_SPAM]
        ));
        $this->assertFalse($this->service->checkSpamhausDbl('not a url'));
    }

    // ========================================
    // Bulk Volunteer Mail Tests
    // ========================================

    public function test_bulk_volunteer_mail_under_threshold_returns_null(): void
    {
        $email = $this->createParsedEmailForSpamTest([
            'envelopeFrom' => 'sender@example.com',
            'subject' => 'Test subject',
        ]);

        $this->assertNull($this->service->checkBulkVolunteerMail($email));
    }

    public function test_bulk_volunteer_mail_sender_over_threshold(): void
    {
        $groupDomain = config('freegle.mail.group_domain');

        for ($i = 0; $i < SpamCheckService::GROUP_THRESHOLD + 1; $i++) {
            DB::table('messages')->insert([
                'envelopefrom' => 'spammer@evil.com',
                'envelopeto' => "group{$i}-volunteers@{$groupDomain}",
                'arrival' => now(),
                'date' => now(),
                'source' => 'Email',
            ]);
        }

        $email = $this->createParsedEmailForSpamTest([
            'envelopeFrom' => 'spammer@evil.com',
            'subject' => 'Buy stuff',
        ]);

        $result = $this->service->checkBulkVolunteerMail($email);

        $this->assertNotNull($result);
        $this->assertEquals(SpamCheckService::REASON_BULK_VOLUNTEER_MAIL, $result[1]);
    }

    // ========================================
    // Prune Subject Tests
    // ========================================

    public function test_prune_subject_strips_offer_prefix(): void
    {
        $this->assertEquals('Test Item', $this->service->pruneSubject('OFFER: Test Item (London)'));
    }

    public function test_prune_subject_strips_wanted_prefix(): void
    {
        $this->assertEquals('Test Item', $this->service->pruneSubject('WANTED: Test Item (London)'));
    }

    public function test_prune_subject_strips_taken_prefix(): void
    {
        $this->assertEquals('Test Item', $this->service->pruneSubject('TAKEN: Test Item (London)'));
    }

    public function test_prune_subject_no_prefix_strips_location(): void
    {
        $this->assertEquals('Test Item', $this->service->pruneSubject('Test Item (London)'));
    }

    public function test_prune_subject_plain_text_unchanged(): void
    {
        $this->assertEquals('Just a plain subject', $this->service->pruneSubject('Just a plain subject'));
    }

    // ========================================
    // Review Check Tests
    // ========================================

    public function test_review_detects_script_tag(): void
    {
        $this->assertEquals(
            SpamCheckService::REASON_SCRIPT,
            $this->service->checkReview('<script>alert("xss")</script>')
        );
    }

    public function test_review_detects_money_symbol_dollar(): void
    {
        $this->assertEquals(
            SpamCheckService::REASON_MONEY,
            $this->service->checkReview('Send me $500 please')
        );
    }

    public function test_review_detects_money_symbol_pound(): void
    {
        $this->assertEquals(
            SpamCheckService::REASON_MONEY,
            $this->service->checkReview('Send me £500 please')
        );
    }

    public function test_review_detects_external_email(): void
    {
        $this->assertEquals(
            SpamCheckService::REASON_EMAIL,
            $this->service->checkReview('Contact me at person@gmail.com')
        );
    }

    public function test_review_allows_our_domain_email(): void
    {
        $this->assertNull(
            $this->service->checkReview('Contact us at support@ilovefreegle.org', false)
        );
    }

    public function test_review_empty_message_returns_null(): void
    {
        $this->assertNull($this->service->checkReview(''));
    }

    public function test_review_clean_message_returns_null(): void
    {
        $this->assertNull($this->service->checkReview('I have a nice sofa to give away', false));
    }

    // ========================================
    // Image Spam Tests
    // ========================================

    public function test_image_hash_under_threshold_returns_false(): void
    {
        $this->assertFalse($this->service->checkImageSpam('abc123'));
    }

    public function test_image_hash_over_threshold_returns_true(): void
    {
        $user1 = $this->createTestUser();
        $user2 = $this->createTestUser();
        $room = $this->createTestChatRoom($user1, $user2);

        for ($i = 0; $i < SpamCheckService::IMAGE_THRESHOLD + 2; $i++) {
            // Insert chat image first (without chatmsgid to avoid circular FK)
            $imageId = DB::table('chat_images')->insertGetId([
                'hash' => 'spamhash12345678',
                'contenttype' => 'image/jpeg',
            ]);

            // Insert chat message referencing the image
            $msgId = DB::table('chat_messages')->insertGetId([
                'chatid' => $room->id,
                'userid' => $user1->id,
                'imageid' => $imageId,
                'type' => 'Image',
                'date' => now(),
                'platform' => 1,
            ]);

            // Update chat image to reference the message
            DB::table('chat_images')->where('id', $imageId)->update(['chatmsgid' => $msgId]);
        }

        $this->assertTrue($this->service->checkImageSpam('spamhash12345678'));
    }

    // ========================================
    // SpamAssassin Tests
    // ========================================

    public function test_spamassassin_skips_standard_freegle_subject(): void
    {
        [$score, $isSpam] = $this->service->checkSpamAssassin(
            'raw email content',
            'OFFER: Nice Sofa (London)'
        );

        $this->assertNull($score);
        $this->assertFalse($isSpam);
    }

    public function test_spamassassin_checks_non_standard_subject(): void
    {
        // Create service with mocked spamd that returns low score
        $service = $this->createServiceWithMockedSpamd(2.5);

        [$score, $isSpam] = $service->checkSpamAssassin(
            'raw email content',
            'Buy cheap pills now'
        );

        $this->assertEquals(2.5, $score);
        $this->assertFalse($isSpam);
    }

    public function test_spamassassin_flags_high_score_as_spam(): void
    {
        $service = $this->createServiceWithMockedSpamd(12.5);

        [$score, $isSpam] = $service->checkSpamAssassin(
            'raw email content',
            'Buy cheap pills now'
        );

        $this->assertEquals(12.5, $score);
        $this->assertTrue($isSpam);
    }

    // ========================================
    // Full checkMessage Integration Tests
    // ========================================

    public function test_check_message_clean_returns_null(): void
    {
        $email = $this->createParsedEmailForSpamTest([
            'fromName' => 'Normal User',
            'subject' => 'OFFER: Nice table (London)',
            'textBody' => 'I have a table to give away',
        ]);

        $this->assertNull($this->service->checkMessage($email));
    }

    public function test_check_message_detects_our_domain_in_from_name(): void
    {
        $email = $this->createParsedEmailForSpamTest([
            'fromName' => 'admin@groups.ilovefreegle.org',
            'subject' => 'Important',
            'textBody' => 'Urgent action required',
        ]);

        $result = $this->service->checkMessage($email);

        $this->assertNotNull($result);
        $this->assertEquals(SpamCheckService::REASON_USED_OUR_DOMAIN, $result[1]);
    }

    public function test_check_message_skips_ip_checks_for_tn(): void
    {
        // TN messages skip IP checks even with a blocked country
        DB::table('spam_countries')->insert(['country' => 'TestCountry']);

        $service = $this->createServiceWithMockedGeoIP('TestCountry');

        $email = $this->createParsedEmailForSpamTest([
            'senderIp' => '1.2.3.4',
            'isFromTN' => true,
        ]);

        $this->assertNull($service->checkMessage($email));
    }

    public function test_check_message_skips_ip_checks_for_internal_ips(): void
    {
        DB::table('spam_countries')->insert(['country' => 'TestCountry']);

        $service = $this->createServiceWithMockedGeoIP('TestCountry');

        $email = $this->createParsedEmailForSpamTest([
            'senderIp' => '10.0.0.1',
        ]);

        $this->assertNull($service->checkMessage($email));
    }

    public function test_check_message_for_chat_reply_skips_subject_reuse(): void
    {
        // A common post subject like "Washing Machine" legitimately appears on many
        // groups in messages_history. An email reply to a chat notification echoes
        // that subject as "Re: Washing Machine", so subject-reuse must NOT fire on
        // the reply when the chat-reply flag is set.
        //
        // pruneSubject() (matching V1 Message::getPrunedSubject) strips the
        // location suffix but not the "Re:" prefix, so the reply prunes to
        // "Re: Washing Machine". Seed messages_history with that exact pruned
        // form so the LIKE prefix match actually hits and the without-flag
        // assertion below has something to flag.
        for ($i = 0; $i < SpamCheckService::SUBJECT_THRESHOLD + 1; $i++) {
            $group = $this->createTestGroup();
            DB::table('messages_history')->insert([
                'prunedsubject' => 'Re: Washing Machine',
                'groupid' => $group->id,
                'arrival' => now(),
            ]);
        }

        $email = $this->createParsedEmailForSpamTest([
            'subject' => 'Re: Washing Machine (BD4)',
            'textBody' => 'Okey that\'s fine i can only collect after 7pm',
        ]);

        // Without the chat-reply flag, subject reuse trips.
        $postResult = $this->service->checkMessage($email);
        $this->assertNotNull($postResult);
        $this->assertEquals(SpamCheckService::REASON_SUBJECT_USED_FOR_DIFFERENT_GROUPS, $postResult[1]);

        // With forChatReply=true, the same email is clean.
        $this->assertNull($this->service->checkMessage($email, forChatReply: true));
    }

    // ========================================
    // Link Whitelist / Review Link Tests
    // ========================================

    public function test_review_link_whitelisted_domain_not_flagged(): void
    {
        DB::table('spam_whitelist_links')->insert([
            'domain' => 'www.freecycle.org',
            'count' => 10,
        ]);

        $this->assertNull(
            $this->service->checkReview('Check out http://www.freecycle.org/stuff', false)
        );
    }

    public function test_review_link_unknown_domain_flagged(): void
    {
        $this->assertEquals(
            SpamCheckService::REASON_LINK,
            $this->service->checkReview('Visit http://dodgy-site.xyz/spam', false)
        );
    }

    // ========================================
    // Helper Methods
    // ========================================

    /**
     * Create a ParsedEmail for spam testing with sensible defaults.
     */
    private function createParsedEmailForSpamTest(array $overrides = []): ParsedEmail
    {
        $defaults = [
            'rawMessage' => 'From: test@test.com\r\nSubject: Test\r\n\r\nBody',
            'envelopeFrom' => 'test@test.com',
            'envelopeTo' => 'group@groups.ilovefreegle.org',
            'subject' => 'OFFER: Test (London)',
            'fromAddress' => 'test@test.com',
            'fromName' => 'Test User',
            'toAddresses' => ['group@groups.ilovefreegle.org'],
            'messageId' => '<test-'.uniqid().'@test.com>',
            'date' => null,
            'textBody' => 'Test message body',
            'htmlBody' => null,
            'headers' => [],
            'targetGroupName' => null,
            'isToVolunteers' => false,
            'isToAuto' => false,
            'bounceRecipient' => null,
            'bounceStatus' => null,
            'bounceDiagnostic' => null,
            'chatId' => null,
            'chatUserId' => null,
            'chatMessageId' => null,
            'commandUserId' => null,
            'commandGroupId' => null,
            'senderIp' => null,
            'isFromTN' => false,
        ];

        $merged = array_merge($defaults, $overrides);

        // Handle TN flag via headers
        $headers = $merged['headers'];
        if ($merged['isFromTN']) {
            $headers['x-trash-nothing-secret'] = 'test-secret';
        }

        return new ParsedEmail(
            $merged['rawMessage'],
            $merged['envelopeFrom'],
            $merged['envelopeTo'],
            $merged['subject'],
            $merged['fromAddress'],
            $merged['fromName'],
            $merged['toAddresses'],
            $merged['messageId'],
            $merged['date'],
            $merged['textBody'],
            $merged['htmlBody'],
            $headers,
            $merged['targetGroupName'],
            $merged['isToVolunteers'],
            $merged['isToAuto'],
            $merged['bounceRecipient'],
            $merged['bounceStatus'],
            $merged['bounceDiagnostic'],
            $merged['chatId'],
            $merged['chatUserId'],
            $merged['chatMessageId'],
            $merged['commandUserId'],
            $merged['commandGroupId'],
            $merged['senderIp']
        );
    }

    /**
     * Create a SpamCheckService with mocked GeoIP lookup.
     */
    private function createServiceWithMockedGeoIP(?string $country): SpamCheckService
    {
        return new class($country) extends SpamCheckService
        {
            public function __construct(private ?string $mockCountry) {}

            protected function lookupIPCountry(string $ip): ?string
            {
                return $this->mockCountry;
            }
        };
    }

    /**
     * Create a SpamCheckService whose GeoIP record lookup yields a given ISO
     * code (or null), without needing the mmdb database.
     */
    private function createServiceWithMockedGeoIPCode(?string $isoCode): SpamCheckService
    {
        return new class($isoCode) extends SpamCheckService
        {
            public function __construct(private ?string $mockIsoCode) {}

            protected function readGeoIPCountry(string $ip): ?\GeoIp2\Record\Country
            {
                if ($this->mockIsoCode === null) {
                    return null;
                }

                return new \GeoIp2\Record\Country(['iso_code' => $this->mockIsoCode]);
            }
        };
    }

    /**
     * Create a SpamCheckService with mocked spamd response.
     */
    private function createServiceWithMockedSpamd(float $score): SpamCheckService
    {
        return new class($score) extends SpamCheckService
        {
            public function __construct(private float $mockScore) {}

            protected function querySpamd(string $message, string $host, int $port): ?float
            {
                return $this->mockScore;
            }
        };
    }

    public function test_each_host_is_looked_up_on_the_dbl_once(): void
    {
        $lookup = $this->countingDblLookup();

        $links = "";
        for ($i = 0; $i < 200; $i++) {
            $links .= " https://www.shop.example.com/item/{$i}";
        }
        $this->assertNull($this->service->checkSpamKeywords("Have a look:{$links}", [SpamCheckService::ACTION_SPAM]));

        $this->assertSame(1, $lookup->calls);
    }

    public function test_at_most_twenty_hosts_are_looked_up_on_the_dbl(): void
    {
        $lookup = $this->countingDblLookup();

        $links = "";
        for ($i = 0; $i < 300; $i++) {
            $links .= " https://host{$i}.example.com/";
        }
        $this->service->checkSpamKeywords("Have a look:{$links}", [SpamCheckService::ACTION_SPAM]);

        $this->assertSame(20, $lookup->calls);
    }

    public function test_a_listed_host_is_found_on_a_later_link_too(): void
    {
        $this->app->instance(SpamhausDblLookup::class, new SpamhausDblLookup(listed: ["bad.example.com"]));

        $result = $this->service->checkSpamKeywords(
            "https://bad.example.com/a and https://good.example.com/ and https://bad.example.com/b",
            [SpamCheckService::ACTION_SPAM]
        );

        $this->assertSame(SpamCheckService::REASON_DBL, $result[1]);
        $this->assertStringContainsString("bad.example.com/b", $result[2]);
    }

    public function test_a_percent_sign_in_an_address_matches_only_itself(): void
    {
        $spammer = $this->createTestUser();
        DB::table("spam_users")->insert(["userid" => $spammer->id, "collection" => "Spammer", "added" => now()]);
        $spammerEmail = $spammer->emails->first()->email;
        [$local, $domain] = explode("@", $spammerEmail);

        $this->assertNull($this->service->checkReferToSpammer("Write to %@{$domain} or ".substr($local, 0, 1)."%@{$domain}"));
        $this->assertSame($spammerEmail, $this->service->checkReferToSpammer("Write to ".strtoupper($spammerEmail)));
    }

    public function test_addresses_in_a_mail_are_looked_up_in_one_query(): void
    {
        $text = "";
        for ($i = 0; $i < 500; $i++) {
            $text .= " person{$i}@example.com";
        }

        DB::enableQueryLog();
        $this->assertNull($this->service->checkReferToSpammer($text));
        $queries = array_filter(DB::getQueryLog(), fn ($q) => str_contains($q["query"], "spam_users"));
        DB::disableQueryLog();

        $this->assertCount(1, $queries);
    }

    private function countingDblLookup(): SpamhausDblLookup
    {
        $lookup = new class extends SpamhausDblLookup
        {
            public int $calls = 0;

            public function isListed(string $host): bool
            {
                $this->calls++;

                return false;
            }
        };
        $this->app->instance(SpamhausDblLookup::class, $lookup);

        return $lookup;
    }
}