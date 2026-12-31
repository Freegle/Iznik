<?php

namespace Tests\Unit\Services\Mail\Incoming;

use App\Models\ChatMessage;
use App\Services\Mail\Incoming\IncomingMailService;
use App\Services\Mail\Incoming\MailParserService;
use App\Services\Mail\Incoming\RoutingResult;
use App\Services\TusService;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Http;
use Tests\Support\EmailFixtures;
use Tests\TestCase;

/**
 * Who an incoming mail may act for, and how much one mail may do.
 */
class IncomingMailSenderAndLimitsTest extends TestCase
{
    use EmailFixtures;

    private IncomingMailService $service;

    private MailParserService $parser;

    protected function setUp(): void
    {
        parent::setUp();
        $this->parser = app(MailParserService::class);
        $this->service = app(IncomingMailService::class);
    }

    protected function tearDown(): void
    {
        TusService::clearFake();
        parent::tearDown();
    }

    private function route(string $from, string $to, string $body = 'Hello', array $headers = []): RoutingResult
    {
        $raw = $this->createMinimalEmail(array_merge(['From' => $from, 'To' => $to, 'Subject' => 'Re: your post'], $headers), $body);

        return $this->service->route($this->parser->parse($raw, $from, $to));
    }

    // Chat replies

    public function test_a_chat_reply_from_the_other_members_address_is_not_written_as_this_member(): void
    {
        $ann = $this->createTestUser(['email_preferred' => $this->uniqueEmail('ann')]);
        $bob = $this->createTestUser(['email_preferred' => $this->uniqueEmail('bob')]);
        $chat = $this->createTestChatRoom($ann, $bob);

        $result = $this->route($bob->emails->first()->email, "notify-{$chat->id}-{$ann->id}@users.ilovefreegle.org", "I've changed my mind");

        $this->assertEquals(RoutingResult::DROPPED, $result);
        $this->assertFalse(DB::table('chat_messages')->where('chatid', $chat->id)->where('userid', $ann->id)->exists());
    }

    public function test_a_chat_reply_from_an_address_we_do_not_know_still_goes_through(): void
    {
        $ann = $this->createTestUser(['email_preferred' => $this->uniqueEmail('ann')]);
        $bob = $this->createTestUser(['email_preferred' => $this->uniqueEmail('bob')]);
        $chat = $this->createTestChatRoom($ann, $bob);

        $result = $this->route($this->uniqueEmail('ann-new-address'), "notify-{$chat->id}-{$ann->id}@users.ilovefreegle.org", 'Yes, still here');

        $this->assertEquals(RoutingResult::TO_USER, $result);
        $this->assertTrue(DB::table('chat_messages')->where('chatid', $chat->id)->where('userid', $ann->id)->exists());
    }

    // Mail-off addresses

    public static function mailOffAddresses(): array
    {
        return [
            'digest off' => ['digestoff-%u-%g', fn ($u, $g) => DB::table('memberships')->where('userid', $u)->where('groupid', $g)->value('emailfrequency')],
            'events off' => ['eventsoff-%u-%g', fn ($u, $g) => DB::table('memberships')->where('userid', $u)->where('groupid', $g)->value('eventsallowed')],
            'volunteering off' => ['volunteeringoff-%u-%g', fn ($u, $g) => DB::table('memberships')->where('userid', $u)->where('groupid', $g)->value('volunteeringallowed')],
            'newsletters off' => ['newslettersoff-%u', fn ($u) => DB::table('users')->where('id', $u)->value('newslettersallowed')],
            'relevant off' => ['relevantoff-%u', fn ($u) => DB::table('users')->where('id', $u)->value('relevantallowed')],
            'notification mails off' => ['notificationmailsoff-%u', fn ($u) => DB::table('users')->where('id', $u)->value('settings')],
        ];
    }

    #[\PHPUnit\Framework\Attributes\DataProvider('mailOffAddresses')]
    public function test_a_mail_off_address_changes_nothing_when_sent_from_elsewhere(string $local, \Closure $setting): void
    {
        $member = $this->createTestUser(['email_preferred' => $this->uniqueEmail('member')]);
        $group = $this->createTestGroup();
        $this->createMembership($member, $group);
        DB::table('memberships')->where('userid', $member->id)->update(['emailfrequency' => 24, 'eventsallowed' => 1, 'volunteeringallowed' => 1]);
        DB::table('users')->where('id', $member->id)->update(['newslettersallowed' => 1, 'relevantallowed' => 1, 'settings' => json_encode(['notificationmails' => true])]);

        $before = $setting($member->id, $group->id);
        $to = str_replace(['%u', '%g'], [$member->id, $group->id], $local).'@users.ilovefreegle.org';

        $result = $this->route($this->uniqueEmail('somebody-else'), $to);

        $this->assertEquals(RoutingResult::DROPPED, $result);
        $this->assertEquals($before, $setting($member->id, $group->id));
    }

    #[\PHPUnit\Framework\Attributes\DataProvider('mailOffAddresses')]
    public function test_a_mail_off_address_works_from_an_address_on_the_account(string $local, \Closure $setting): void
    {
        $member = $this->createTestUser(['email_preferred' => $this->uniqueEmail('member')]);
        $group = $this->createTestGroup();
        $this->createMembership($member, $group);
        $other = $this->uniqueEmail('member-other');
        DB::table('users_emails')->insert(['userid' => $member->id, 'email' => $other, 'preferred' => 0, 'added' => now()]);
        $to = str_replace(['%u', '%g'], [$member->id, $group->id], $local).'@users.ilovefreegle.org';

        $this->assertEquals(RoutingResult::TO_SYSTEM, $this->route($other, $to));
    }

    // Photos in a chat reply

    public function test_at_most_ten_photos_are_taken_from_one_mail_and_a_repeat_adds_none(): void
    {
        $ann = $this->createTestUser(['email_preferred' => $this->uniqueEmail('ann')]);
        $bob = $this->createTestUser(['email_preferred' => $this->uniqueEmail('bob')]);
        $chat = $this->createTestChatRoom($ann, $bob);
        $annEmail = $ann->emails->first()->email;
        $to = "notify-{$chat->id}-{$ann->id}@users.ilovefreegle.org";

        $uploads = [];
        for ($i = 0; $i < 40; $i++) {
            $uploads[] = ['status' => 201, 'headers' => ['Location' => "http://tus.test/files/photo-{$i}"], 'body' => ''];
            $uploads[] = ['status' => 200, 'headers' => [], 'body' => ''];
            $uploads[] = ['status' => 204, 'headers' => [], 'body' => ''];
        }
        TusService::fake($uploads);

        $png = 'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8DwHwAFBQIAX8jx0gAAAABJRU5ErkJggg==';
        $boundary = 'b-many-photos';
        $body = "--{$boundary}\r\nContent-Type: text/plain; charset=utf-8\r\n\r\nHere are the photos\r\n";
        for ($i = 0; $i < 12; $i++) {
            $body .= "--{$boundary}\r\nContent-Type: image/png; name=\"p{$i}.png\"\r\nContent-Transfer-Encoding: base64\r\n"
                ."Content-Disposition: attachment; filename=\"p{$i}.png\"\r\n\r\n{$png}\r\n";
        }
        $body .= "--{$boundary}--";

        $raw = $this->createMinimalEmail([
            'From' => $annEmail,
            'To' => $to,
            'Subject' => 'Re: your post',
            'Content-Type' => "multipart/mixed; boundary=\"{$boundary}\"",
        ], $body);
        $raw = preg_replace('/^Message-ID: [^\r\n]*\r\n/m', '', $raw);

        $this->service->route($this->parser->parse($raw, $annEmail, $to));
        $this->service->route($this->parser->parse($raw, $annEmail, $to));

        $photos = DB::table('chat_messages')->where('chatid', $chat->id)->where('type', ChatMessage::TYPE_IMAGE)->count();
        $texts = DB::table('chat_messages')->where('chatid', $chat->id)->where('type', '!=', ChatMessage::TYPE_IMAGE)->count();
        $this->assertSame(10, $photos);
        $this->assertSame(1, $texts, 'the same mail delivered again is one reply');
    }

    // Photo links in a group post

    public function test_a_group_post_not_from_trashnothing_fetches_no_pics_pages(): void
    {
        Http::fake(['trashnothing.com/pics/*' => Http::response('<html><body></body></html>', 200)]);
        $user = $this->createTestUser(['email_preferred' => $this->uniqueEmail('poster')]);
        $group = $this->createTestGroup();
        $this->createMembership($user, $group);

        $links = '';
        for ($i = 0; $i < 50; $i++) {
            $links .= "\nhttps://trashnothing.com/pics/p{$i}";
        }
        $this->route($user->emails->first()->email, "{$group->nameshort}@groups.ilovefreegle.org", "A table to give away.\n{$links}", ['Subject' => 'OFFER: Table (Testville)']);

        Http::assertNotSent(fn ($request) => str_contains($request->url(), 'trashnothing.com/pics'));
    }

    public function test_at_most_ten_pics_pages_are_fetched_for_one_post(): void
    {
        Http::fake(['trashnothing.com/pics/*' => Http::response('<html><body></body></html>', 200)]);

        $links = '';
        for ($i = 0; $i < 30; $i++) {
            $links .= "\nhttps://trashnothing.com/pics/p{$i}";
        }
        $this->service->scrapeTnImageUrls("Photos:{$links}");

        Http::assertSentCount(10);
    }
}
