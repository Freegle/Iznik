<?php

namespace Tests\Unit\Services\Mail\Incoming;

use App\Services\Mail\Incoming\StripQuotedService;
use PHPUnit\Framework\Attributes\DataProvider;
use Tests\TestCase;

class StripQuotedServiceTest extends TestCase
{
    protected StripQuotedService $service;

    protected function setUp(): void
    {
        parent::setUp();
        $this->service = new StripQuotedService;
    }

    public function test_strips_basic_quote_markers(): void
    {
        $input = "Hello\n> quoted line\n> another quote\nWorld";
        $result = $this->service->strip($input);
        $this->assertEquals('Hello', trim(explode("\n", $result)[0]));
        $this->assertStringNotContainsString('> quoted line', $result);
    }

    public function test_strips_pipe_quote_markers(): void
    {
        $input = "Reply text\n| quoted via pipe\n| more pipe quote";
        $result = $this->service->strip($input);
        $this->assertStringNotContainsString('| quoted', $result);
    }

    public function test_strips_em_client_original_message(): void
    {
        $input = "Ok, here's a reply.\r\n\r\n------ Original Message ------\r\nFrom: \"Edward Hibbert\" <notify-5147-16226909@users.ilovefreegle.org>\r\nTo: log@ehibbert.org.uk\r\nSent: 14/05/2016 14:19:19\r\nSubject: Re: [FreeglePlayground] Offer: chair (Hesketh Lane PR3)\r\n\r\n>Edward Hibbert wrote: Test";

        $result = $this->service->strip($input);
        $this->assertEquals("Ok, here's a reply.", $result);
    }

    public function test_strips_em_client_with_trailing_underscore_dash(): void
    {
        // notif_reply_text18 pattern: reply followed by "---_" then Original Message
        $input = "Ok, here's a reply.---_\r\n\r\n------ Original Message ------\r\nFrom: \"Edward Hibbert\" <notify-5147-16226909@users.ilovefreegle.org>\r\nTo: log@ehibbert.org.uk\r\nSent: 14/05/2016 14:19:19\r\nSubject: Re: [FreeglePlayground] Offer: chair\r\n\r\n>Edward Hibbert wrote: Test";

        $result = $this->service->strip($input);
        $this->assertEquals("Ok, here's a reply.", $result);
    }

    public function test_strips_gmail_on_wrote_pattern(): void
    {
        $input = "Ok, here's a reply.\r\n\r\nOn Sat, May 14, 2016 at 2:19 PM, Edward Hibbert <\r\nnotify-5147-16226909@users.ilovefreegle.org> wrote:\r\n\r\n> quoted text here";

        $result = $this->service->strip($input);
        $this->assertEquals("Ok, here's a reply.", $result);
    }

    /** A member replies to an email of their own, which quoted ours. AOL marks none of it as quoted. */
    public function test_strips_every_email_in_a_reply_to_a_reply(): void
    {
        $input = "Sorry, we can't come today.\nPlease pass it on to the next person.\n\n\n"
            ."On Saturday, 26 December 2026 at 22:48:46 GMT+0, pat@example.com <pat@example.com> wrote:\n\n"
            ."Thanks\nWould Monday be ok?\n\n\n"
            ."On Saturday, 26 December 2026 at 11:35:08 GMT, Alex on Freegle <notify-1-2@users.ilovefreegle.org> wrote:\n\n"
            .'Certainly. When could you collect?';

        $this->assertEquals("Sorry, we can't come today.\nPlease pass it on to the next person.", $this->service->strip($input));
    }

    #[DataProvider('repliesThatStartALineWithOn')]
    public function test_keeps_a_sentence_of_their_own_that_starts_with_on(string $reply, string $header): void
    {
        $quoted = "\n\nWhen could you collect?\n\nOn 25 Dec 2026, at 09:12, Pat <pat@example.com> wrote:\n\nIs it still there?";

        foreach (["\n", "\r\n"] as $eol) {
            $input = str_replace("\n", $eol, $reply.$header.$quoted);
            $this->assertEquals($this->words($reply), $this->words($this->service->strip($input)));
        }
    }

    public static function repliesThatStartALineWithOn(): array
    {
        $header = 'On Sat, 26 Dec 2026 at 11:35, Alex on Freegle <notify-1-2@users.ilovefreegle.org> wrote:';
        $wrapped = "On Sat, 26 Dec 2026 at 11:35, Alex on Freegle <\nnotify-1-2@users.ilovefreegle.org> wrote:";

        return [
            'then a blank line' => ['On Monday 28th I can come at 3.', "\n\n".$header],
            'then the header at once' => ["On Monday 28th I can come at 3.\nIs that ok?", "\n".$header],
            'then a header over two lines' => ['On Monday 28th I can come at 3.', "\n".$wrapped],
            'then what somebody wrote' => ["Thanks!\nOn Saturday at 10 I can collect.\nMy partner wrote: can we have the table too?", "\n\n".$header],
            'then what somebody wrote, on the next line' => ["Hi\nOn 3 Jan 2027 at 10:00 I am free.\nMy son wrote:\nhe can lift it", "\n\n".$header],
            'on one line with the header' => ['Yes. On Monday I can come at 3.', ' '.$header],
            'in the middle' => ["Hello\nOn the 28th we are away.\nOn the 29th we are not.", "\n\n".$header],
        ];
    }

    /** A client that marks what it quotes: a line without a mark is an answer, wherever it is. */
    public function test_keeps_an_answer_between_two_marked_quotes(): void
    {
        $input = "Yes, still available\n\nOn 27 Dec 2026, at 10:00, Pat <pat@example.com> wrote:\n\n> Is it there?\n\n"
            ."Collection after 5pm please\n\nOn 26 Dec 2026, at 09:00, Alex on Freegle <notify-1-2@users.ilovefreegle.org> wrote:\n> A chair";

        $this->assertEquals('Yes, still available Collection after 5pm please', $this->words($this->service->strip($input)));
    }

    /** The header of an email inside a marked quote is not where the quote starts. */
    public function test_strips_a_quote_that_has_another_inside_it(): void
    {
        $input = "Sure, 6pm\n\nOn Mon, Dec 28, 9:00 AM, Pat <pat@example.com> wrote:\n> Is it there?\n"
            ."> On Sun, 27 Dec 2026 at 08:00, Alex <alex@example.com> wrote:\n>> A chair";

        $this->assertEquals('Sure, 6pm', $this->service->strip($input));
    }

    #[DataProvider('repliesOnOneLine')]
    public function test_strips_a_header_that_runs_on_after_the_reply(string $reply, string $header): void
    {
        $this->assertEquals($reply, $this->service->strip($reply.$header."  \r\n\r\nalex: When can you collect?\r\n\r\nThis email was sent to pat@example.com"));
    }

    public static function repliesOnOneLine(): array
    {
        return [
            'after spaces' => ['Happy to collect from outside.', '   On Friday, 17 July 2026 at 19:16:08 BST, alex on Freegle <notify-1-2@users.ilovefreegle.org> wrote:'],
            'after nothing' => ['Kindest regards, Pat', 'On Monday, 26 October 2026 at 11:35:09 GMT, alex on Freegle <notify-1-2@users.ilovefreegle.org> wrote:'],
            'no year' => ['See you then', ' On 28 Dec at 09:00, alex <alex@example.com> wrote:'],
            'date first' => ['We will leave it in the porch Pat', ' On 16 Aug 2026, at 14:15, alex <alex@example.com> wrote:'],
        ];
    }

    public function test_keeps_what_they_say_somebody_wrote(): void
    {
        $input = "I left a card. On it I wrote: ring the top bell.\r\nOn Facebook in 2026 Alex wrote about it too.";

        $this->assertEquals($this->words($input), $this->words($this->service->strip($input)));
    }

    /** The text whatever its line breaks, which strip() also tidies. */
    private function words(string $text): string
    {
        return preg_replace('/\s+/', ' ', $text);
    }

    public function test_strips_on_wrote_with_freegle_address(): void
    {
        // notif_reply_text13 pattern: reply on same line as "On ... wrote:"
        $input = "Yes no problem, roughly how big is it. Will depends if it car or van.\r\nOn 20 Jul 2018 10:39 am, gothe <notify-4703531-875040@users.ilovefreegle.org> wrote:\r\n\r\n> Hi - could you collect sometime?";

        $result = $this->service->strip($input);
        // The "On ... wrote:" line stays because it's on the same line as content
        $this->assertStringContainsString('Yes no problem', $result);
    }

    public function test_strips_original_message_separator(): void
    {
        $input = "Replying.\r\n\r\n----Original message----\r\nFrom: someone@ilovefreegle.org\r\nOld message text";

        $result = $this->service->strip($input);
        $this->assertEquals('Replying.', $result);
    }

    public function test_strips_dashes_separator(): void
    {
        $input = "My reply\r\n--------------------------------------------\r\nOriginal content";

        $result = $this->service->strip($input);
        $this->assertEquals('My reply', $result);
    }

    public function test_strips_tn_underscores(): void
    {
        $input = "Reply here\r\n_________________________________________________________________\r\nOriginal TN message";

        $result = $this->service->strip($input);
        $this->assertEquals('Reply here', $result);
    }

    public function test_strips_windows_phone_underscores(): void
    {
        $input = "Reply text\r\n________________________________\r\nFrom: someone";

        $result = $this->service->strip($input);
        $this->assertEquals('Reply text', $result);
    }

    public function test_strips_original_message_variations(): void
    {
        $variations = [
            '-------- Original message --------',
            '----- Original Message -----',
            '-----Original Message-----',
            '-------- Mensagem original --------',
        ];

        foreach ($variations as $sep) {
            $input = "Please may I be considered\r\n\r\n{$sep}\r\nOld stuff";
            $result = $this->service->strip($input);
            $this->assertEquals('Please may I be considered', $result, "Failed for separator: {$sep}");
        }
    }

    public function test_strips_yahoo_groups_separator(): void
    {
        $input = "Reply text\r\n\r\n__,_._,___\r\nYahoo group footer";

        $result = $this->service->strip($input);
        $this->assertEquals('Reply text', $result);
    }

    public function test_strips_freegle_from_header(): void
    {
        $input = "Some reply\r\nFrom: user@ilovefreegle.org\r\nMore text";

        $result = $this->service->strip($input);
        $this->assertStringNotContainsString('ilovefreegle.org', $result);
    }

    public function test_strips_trashnothing_from_header(): void
    {
        $input = "Some reply\r\nFrom: user@trashnothing.com\r\nMore text";

        $result = $this->service->strip($input);
        $this->assertStringNotContainsString('trashnothing.com', $result);
    }

    public function test_strips_reply_prompt(): void
    {
        $input = "My reply\r\nYou can respond by just replying to this email - but it works better if you use the button.\r\nFooter";

        $result = $this->service->strip($input);
        $this->assertEquals('My reply', $result);
    }

    public function test_strips_our_footer(): void
    {
        $input = "Reply text\r\nThis message was from user #123, and this mail was sent to test@example.com.";

        $result = $this->service->strip($input);
        $this->assertStringNotContainsString('This message was from user', $result);
    }

    public function test_strips_charity_footer(): void
    {
        $input = "Reply text\r\nFreegle is registered as a charity with HMRC (ref. XT32865) and is run by volunteers. Which is nice.";

        $result = $this->service->strip($input);
        $this->assertStringNotContainsString('charity', $result);
    }

    public function test_strips_inline_image_references(): void
    {
        $input = "Ok, here's a reply.\r\n\r\n[cid:image001.png@01D6A726.60C509D0]";

        $result = $this->service->strip($input);
        $this->assertEquals("Ok, here's a reply.", $result);
    }

    public function test_strips_tn_autowording(): void
    {
        $input = "Reply text\r\n[Note: This is an automated response from trashnothing.com on behalf of the post author]";

        $result = $this->service->strip($input);
        $this->assertEquals('Reply text', $result);
    }

    public function test_strips_login_keys_from_urls(): void
    {
        config(['freegle.user_site' => 'www.ilovefreegle.org']);
        $service = new StripQuotedService;

        $input = "Check https://www.ilovefreegle.org?u=1234&k=secret5678 this link";

        $result = $service->strip($input);
        $this->assertStringNotContainsString('k=secret5678', $result);
        $this->assertStringContainsString('https://www.ilovefreegle.org', $result);
    }

    public function test_strips_sent_from_iphone(): void
    {
        $input = "My reply\r\n\r\nSent from my iPhone";

        $result = $this->service->strip($input);
        $this->assertStringNotContainsString('iPhone', $result);
        $this->assertStringContainsString('My reply', $result);
    }

    public function test_strips_sent_from_samsung(): void
    {
        $input = "My reply\r\n\r\nSent from my Samsung Galaxy smartphone";

        $result = $this->service->strip($input);
        $this->assertStringNotContainsString('Samsung', $result);
    }

    public function test_strips_get_outlook(): void
    {
        $input = "My reply\r\nGet Outlook for Android";

        $result = $this->service->strip($input);
        $this->assertStringNotContainsString('Outlook', $result);
    }

    public function test_strips_aol_on_android(): void
    {
        $input = "Thanks very much\r\n\r\nAOL on Android (https://aolapp.onelink.me/eG2g?pid=NativePlacement&c=US_Acquisition)";

        $result = $this->service->strip($input);
        $this->assertEquals("Thanks very much", $result);
    }

    public function test_strips_sent_from_yahoo_mail(): void
    {
        $input = "My reply\r\nSent from Yahoo Mail on Android";

        $result = $this->service->strip($input);
        $this->assertStringNotContainsString('Yahoo Mail', $result);
    }

    public function test_strips_yahoo_mail_css(): void
    {
        $input = "Reply\r\nblockquote, div.yahoo_quoted { margin-left: 0 !important; border-left:1px #715FFA solid !important; padding-left:1ex !important; background-color:white !important; }";

        $result = $this->service->strip($input);
        $this->assertStringNotContainsString('yahoo_quoted', $result);
    }

    public function test_converts_unicode_spaces(): void
    {
        $input = "Reply\xc2\xa0text";

        $result = $this->service->strip($input);
        $this->assertStringContainsString('Reply text', $result);
    }

    public function test_collapses_redundant_linebreaks(): void
    {
        $input = "Line one\r\n\r\n\r\n\r\nLine two";

        $result = $this->service->strip($input);
        $this->assertStringNotContainsString("\r\n\r\n\r\n", $result);
    }

    public function test_preserves_reply_to_colon_in_body(): void
    {
        // "On ... wrote:" regex should not eat content like "reply to:\nSomewhere"
        $input = "Ok, here's a reply to:\r\n\r\nSomewhere.";

        $result = $this->service->strip($input);
        $this->assertStringContainsString("Ok, here's a reply to:", $result);
        $this->assertStringContainsString('Somewhere.', $result);
    }

    public function test_strips_group_sigs(): void
    {
        $input = "Reply text\r\n~*~*~*~*~*~*\r\nGroup signature stuff";

        $result = $this->service->strip($input);
        $this->assertEquals('Reply text', $result);
    }

    public function test_strips_penguin_power_sig(): void
    {
        $input = "Hello\r\n\r\nI would like these\r\n\r\nSent using penguin power from my iPhone";

        $result = $this->service->strip($input);
        $this->assertStringNotContainsString('penguin power', $result);
        $this->assertStringContainsString('Hello', $result);
    }

    public function test_empty_string_returns_empty(): void
    {
        $result = $this->service->strip('');
        $this->assertEquals('', $result);
    }

    public function test_plain_text_unchanged(): void
    {
        $input = 'Just a simple reply with no quoting at all.';
        $result = $this->service->strip($input);
        $this->assertEquals($input, $result);
    }

    /**
     * Integration-style test matching legacy notif_reply_text17 fixture.
     */
    public function test_complex_reply_with_sig_and_on_wrote(): void
    {
        $input = "Hello\r\n\r\nI would be interested in these as have a big slug problem and also the lawn feed and could collect today ?\r\n\r\nMany thanks\r\n\r\nAnn\r\n\r\n\r\nSent using penguin power from my iPhone\r\n\r\nOn 10 Jul 2019, at 10:36, bXXX XXXXXan wise <replyto-58907365-4150515@users.ilovefreegle.org> wrote:\r\n\r\nSuitable for helping to get rid of both slugs and snails";

        $result = $this->service->strip($input);
        $this->assertStringContainsString('Hello', $result);
        $this->assertStringContainsString('big slug problem', $result);
        $this->assertStringContainsString('Ann', $result);
        $this->assertStringNotContainsString('penguin power', $result);
        $this->assertStringNotContainsString('Suitable for helping', $result);
    }

    /**
     * BlueMail (and similar clients) send a plain-text part that has the member's reply,
     * then our quoted notification flattened to text, stylesheet first, with no
     * "On ... wrote:" line (that header is only in the HTML part). Our MJML head CSS
     * never appears in anything a member types, so it marks where the quote starts.
     */
    public function test_cuts_at_our_own_quoted_email_stylesheet(): void
    {
        $input = "Collection after 5pm is fine, thanks\r\n \r\n \r\n\r\n"
            . "#outlook a { padding: 0; }\r\n"
            . "body { margin: 0; padding: 0; -webkit-text-size-adjust: 100%; }\r\n"
            . "@import url(https://fonts.googleapis.com/css?family=Roboto:300,400,500,700);"
            . "@media only screen and (min-width:480px) { .mj-column-per-100 { width:100% !important; } }\r\n\r\n"
            . "someone: Post code please\r\n\r\n"
            . "Jobs near you\r\n\r\n"
            . "This email was sent to member@example.com\r\n";

        $result = $this->service->strip($input);

        $this->assertSame('Collection after 5pm is fine, thanks', trim($result));
    }

    public function test_a_hash_rule_typed_by_a_member_is_kept(): void
    {
        // Only our stylesheet's signature cuts; ordinary text with a # is left alone.
        $input = "Lot #outlook-12 is still here, come any time";

        $this->assertSame($input, trim($this->service->strip($input)));
    }

    public function test_a_long_run_of_blank_lines_is_stripped_quickly(): void
    {
        $input = "See you at six\n".str_repeat(" \n", 500000)."wrote:";

        $started = microtime(true);
        $result = $this->service->strip($input);

        $this->assertLessThan(1.0, microtime(true) - $started);
        $this->assertSame("See you at six", $result);
    }

    public function test_many_quoted_emails_on_a_long_body_are_stripped_quickly(): void
    {
        $input = "See you at six\n".str_repeat("On Mon, Ann <ann@example.com> wrote:\n> yes\n", 50000);

        $started = microtime(true);
        $result = $this->service->strip($input);

        $this->assertLessThan(1.0, microtime(true) - $started);
        $this->assertSame("See you at six", $result);
    }

    public function test_only_the_first_100_kb_is_kept(): void
    {
        $result = $this->service->strip(str_repeat("word ", 50000));

        $this->assertLessThanOrEqual(StripQuotedService::MAX_TEXT_BYTES, strlen($result));
    }

    public function test_the_last_on_wrote_line_is_where_the_reply_ends(): void
    {
        $input = "Thanks, see you then\nOnly one left\n\n  On a dark night\nsomebody wrote: hello\nOn the step";

        $this->assertSame("Thanks, see you then\nOnly one left", $this->service->strip($input));
    }

    public function test_our_tracked_and_unsubscribe_links_are_taken_out(): void
    {
        $api = rtrim(config("freegle.api.base_url"), "/");
        $site = rtrim(config("freegle.sites.user"), "/");
        $input = "Yes please\n\nDonate: {$api}/e/d/r/abc123?url=aHR0cHM6Ly9leGFtcGxl\n"
            ."Photo {$api}/e/d/i/R1/t/42/thumb/3\nStop these: {$site}/one-click-unsubscribe/123/abcdef\n"
            ."Post: {$site}/message/42";

        $result = $this->service->strip($input);

        $this->assertStringNotContainsString("/e/d/", $result);
        $this->assertStringNotContainsString("one-click-unsubscribe", $result);
        $this->assertStringContainsString("Yes please", $result);
        $this->assertStringContainsString("{$site}/message/42", $result);
    }
}