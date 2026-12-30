<?php

namespace Tests\Unit\Services\Merge;

use App\Mail\Session\MergeCheckMail;
use App\Mail\Session\MergeDoneMail;
use App\Mail\Session\MergeOfferMail;
use App\Mail\Session\MergeReferMail;
use App\Models\Membership;
use App\Models\User;
use App\Services\EmailSpoolerService;
use App\Services\Merge\MergeOfferKeys;
use App\Services\Merge\MergeOfferMailer;
use Illuminate\Support\Facades\DB;
use Tests\TestCase;

class MergeOfferMailerTest extends TestCase
{
    /** @var array<int, array{0: object, 1: string}> */
    private array $spooled = [];

    private EmailSpoolerService $spooler;

    protected function setUp(): void
    {
        parent::setUp();
        $this->spooled = [];
        $this->spooler = \Mockery::mock(EmailSpoolerService::class);
        $this->spooler->shouldReceive('spool')->andReturnUsing(function ($mail, $to) {
            $this->spooled[] = [$mail, $to];

            return 'id';
        });
    }

    private function offer(array $extra = [], array $u2attrs = []): array
    {
        $u1 = $this->createTestUser(['fullname' => 'Sam Example']);
        $u2 = $this->createTestUser(array_merge(['fullname' => 'Sam Other'], $u2attrs));
        $secret = bin2hex(random_bytes(16));
        $id = DB::table('merges')->insertGetId(array_merge([
            'user1' => $u1->id,
            'user2' => $u2->id,
            'offeredby' => $u1->id,
            'secret' => $secret,
        ], $extra));

        return [DB::table('merges')->where('id', $id)->first(), $u1, $u2];
    }

    public function test_the_offer_gives_each_account_its_own_link_and_names_its_own_address(): void
    {
        [$offer, $u1, $u2] = $this->offer();

        (new MergeOfferMailer())->send($offer->id, $u1, $u2, $this->spooler);

        $this->assertCount(2, $this->spooled);
        foreach ($this->spooled as [$mail, $to]) {
            $this->assertInstanceOf(MergeOfferMail::class, $mail);
            $this->assertSame(MergeOfferKeys::link($offer->id, $mail->recipientUserId), $mail->mergeUrl);
            $this->assertStringNotContainsString($offer->secret, $mail->mergeUrl, 'the offer secret is never sent');
            $this->assertSame($to, $mail->recipientEmail);
        }
        $this->assertNotSame($this->spooled[0][0]->mergeUrl, $this->spooled[1][0]->mergeUrl);

        $html = view('emails.mjml.session.merge-offer', [
            'name1' => 'A', 'email1' => 'a***@example.com', 'name2' => 'B', 'email2' => 'b***@example.com',
            'mergeUrl' => 'https://example.com/merge?id=1&uid=k', 'email' => 'second@example.com',
        ])->render();
        $this->assertStringContainsString('sent to second@example.com', $html, 'the footer names the recipient');
        $this->assertStringContainsString('you can ignore this email', $html);
        $this->assertStringContainsString('We will not join them without telling you first', $html);
    }

    public function test_the_check_goes_only_to_the_other_account_and_names_who_asked(): void
    {
        [$offer, $u1, $u2] = $this->offer(['agreed' => '2027-01-03 10:00:00', 'agreedby' => null]);
        $this->travelTo('2027-01-04 10:00:00');

        $sent = (new MergeOfferMailer())->sendCheck($offer, [$u2->id], (int) $u1->id, $this->spooler);

        $this->assertSame(1, $sent);
        [$mail, $to] = $this->spooled[0];
        $this->assertInstanceOf(MergeCheckMail::class, $mail);
        $this->assertSame($u2->email_preferred, $to);
        $this->assertTrue($mail->askerKnown);
        $this->assertSame('Sam Example', $mail->otherName);
        $this->assertSame('Sam Other', $mail->yourName);
        $this->assertStringContainsString('*', $mail->otherEmail);
        $this->assertSame('Monday 11 January', $mail->mergeOn);
        $this->assertSame(MergeOfferKeys::link($offer->id, $u2->id), $mail->mergeUrl);

        $html = view('emails.mjml.session.merge-check', [
            'yourName' => 'Sam Other', 'yourEmail' => 'o***@example.com',
            'otherName' => 'Sam Example', 'otherEmail' => 's***@example.com',
            'askerKnown' => true, 'mergeOn' => 'Monday 11 January',
            'mergeUrl' => 'https://example.com/merge?id=1&uid=k', 'email' => 'other@example.com',
        ])->render();
        $this->assertStringContainsString('Somebody using <strong>Sam Example</strong>', $html);
        $this->assertStringContainsString('you need do nothing', $html);
        $this->assertStringContainsString('Monday 11 January', $html);
        $this->assertStringContainsString('please press the button before then and say no. We will leave them alone.', $html);
        $this->assertStringContainsString('cannot easily undo it', $html);
    }

    public function test_when_we_do_not_know_who_asked_both_get_a_version_that_does_not_say(): void
    {
        [$offer, $u1, $u2] = $this->offer(['agreed' => '2027-01-04 10:00:00']);

        $sent = (new MergeOfferMailer())->sendCheck($offer, [$u1->id, $u2->id], 0, $this->spooler);

        $this->assertSame(2, $sent);
        foreach ($this->spooled as [$mail]) {
            $this->assertFalse($mail->askerKnown);
        }

        $html = view('emails.mjml.session.merge-check', [
            'yourName' => 'Sam Other', 'yourEmail' => 'o***@example.com',
            'otherName' => 'Sam Example', 'otherEmail' => 's***@example.com',
            'askerKnown' => false, 'mergeOn' => 'Monday 11 January',
            'mergeUrl' => 'https://example.com/merge?id=1&uid=k', 'email' => 'other@example.com',
        ])->render();
        $this->assertStringNotContainsString('Somebody using', $html);
        $this->assertStringContainsString('Somebody has asked us to combine these two Freegle accounts', $html);
    }

    public function test_the_check_goes_with_other_mail_off_but_not_to_a_bouncing_address(): void
    {
        [$offer, $u1] = $this->offer(['agreed' => '2027-01-04 10:00:00'], ['settings' => ['simplemail' => User::SIMPLE_MAIL_NONE]]);
        [$offer2, $v1] = $this->offer(['agreed' => '2027-01-04 10:00:00'], ['bouncing' => 1]);

        $mailer = new MergeOfferMailer();
        $this->assertSame(1, $mailer->sendCheck($offer, [(int) $offer->user2], (int) $u1->id, $this->spooler));
        $this->assertSame(0, $mailer->sendCheck($offer2, [(int) $offer2->user2], (int) $v1->id, $this->spooler));
    }

    public function test_a_volunteer_is_told_who_said_yes_and_who_could_not_be_asked(): void
    {
        [$offer, $u1, $u2] = $this->offer(['agreed' => '2027-01-04 10:00:00'], ['bouncing' => 1]);
        $volunteer = $this->createTestUser(['systemrole' => User::SYSTEMROLE_SUPPORT]);
        $offer->offeredby = $volunteer->id;

        (new MergeOfferMailer())->sendReferral($offer, (int) $u1->id, $this->spooler);

        [$mail, $to] = $this->spooled[0];
        $this->assertInstanceOf(MergeReferMail::class, $mail);
        $this->assertSame($volunteer->email_preferred, $to);
        $this->assertSame([['id' => $u1->id, 'name' => 'Sam Example'], ['id' => $u2->id, 'name' => 'Sam Other']], $mail->accounts);
        $this->assertSame('Sam Example', $mail->saysYes);
        $this->assertSame(['Sam Other'], $mail->cannotEmail);

        $view = fn (?string $saysYes, array $cannotEmail) => preg_replace('/\s+/', ' ', view('emails.mjml.session.merge-refer', [
            'accounts' => $mail->accounts, 'saysYes' => $saysYes, 'cannotEmail' => $cannotEmail,
            'decideUrl' => 'https://modtools.example/members/related', 'email' => 'mod@example.com',
        ])->render());
        $html = $view('Sam Example', ['Sam Other']);
        $this->assertStringContainsString("<strong>Sam Example</strong> (member {$u1->id})", $html);
        $this->assertStringContainsString('<strong>Sam Example</strong> says yes. We can\'t email <strong>Sam Other</strong>, so nobody there has been asked.', $html);
        $this->assertStringContainsString('https://modtools.example/members/related', $html);
        $this->assertStringContainsString("we can't easily undo it", $html);

        // Neither was asked, even the one we could email.
        $this->assertStringContainsString("One of them says yes, but we can't tell which. We can't email <strong>Sam Other</strong>, so we haven't checked with either of them.", $view(null, ['Sam Other']));
        $this->assertStringContainsString("We can't email <strong>Sam Example</strong> or <strong>Sam Other</strong>", $view(null, ['Sam Example', 'Sam Other']));
    }

    /**
     * A moderator decides only on other people's accounts, and only when neither account is a
     * Moderator or Owner of a community where the moderator does not hold at least that role. Otherwise
     * Support decides. Same rule as MayMergeDirectly in the Go API.
     */
    public function test_a_moderator_is_asked_to_decide_only_what_they_could_merge_themselves(): void
    {
        $referredTo = function (string $volunteerRole, ?string $theirRoleHere, ?string $theirRoleElsewhere, ?string $mineElsewhere, bool $ownAccount = false) {
            $here = $this->createTestGroup();
            $elsewhere = $this->createTestGroup();
            $volunteer = $this->createTestUser(['systemrole' => User::SYSTEMROLE_MODERATOR]);
            $this->createMembership($volunteer, $here, ['role' => $volunteerRole]);
            if ($mineElsewhere) {
                $this->createMembership($volunteer, $elsewhere, ['role' => $mineElsewhere]);
            }

            $u1 = $ownAccount ? $volunteer : $this->createTestUser(['fullname' => 'Sam Example']);
            $u2 = $this->createTestUser(['fullname' => 'Sam Other', 'bouncing' => 1, 'systemrole' => $theirRoleHere || $theirRoleElsewhere ? User::SYSTEMROLE_MODERATOR : User::SYSTEMROLE_USER]);
            if (!$ownAccount) {
                $this->createMembership($u1, $here, ['role' => Membership::ROLE_MEMBER]);
            }
            $this->createMembership($u2, $here, ['role' => $theirRoleHere ?? Membership::ROLE_MEMBER]);
            if ($theirRoleElsewhere) {
                $this->createMembership($u2, $elsewhere, ['role' => $theirRoleElsewhere]);
            }

            $id = DB::table('merges')->insertGetId(['user1' => $u1->id, 'user2' => $u2->id, 'offeredby' => $volunteer->id, 'secret' => 's']);
            $this->spooled = [];
            (new MergeOfferMailer())->sendReferral(DB::table('merges')->where('id', $id)->first(), (int) $u1->id, $this->spooler);

            return $this->spooled[0][1] === $volunteer->email_preferred ? 'volunteer' : $this->spooled[0][1];
        };
        $support = config('freegle.mail.support_addr');

        $this->assertSame('volunteer', $referredTo(Membership::ROLE_MODERATOR, null, null, null), 'two members of their community');
        $this->assertSame($support, $referredTo(Membership::ROLE_OWNER, null, null, null, true), 'one is their own account');
        $this->assertSame($support, $referredTo(Membership::ROLE_MODERATOR, Membership::ROLE_MODERATOR, null, null), 'a fellow moderator and a member, where they are not an owner');
        $this->assertSame('volunteer', $referredTo(Membership::ROLE_OWNER, Membership::ROLE_MODERATOR, null, null), 'a moderator and a member, where they are an owner');
        $this->assertSame($support, $referredTo(Membership::ROLE_MODERATOR, Membership::ROLE_OWNER, null, null), 'an owner where they only moderate');
        $this->assertSame('volunteer', $referredTo(Membership::ROLE_OWNER, Membership::ROLE_OWNER, null, null), 'a fellow owner');
        $this->assertSame($support, $referredTo(Membership::ROLE_MODERATOR, null, Membership::ROLE_MODERATOR, null), 'a moderator of a community they are not on');
        $this->assertSame($support, $referredTo(Membership::ROLE_MODERATOR, null, Membership::ROLE_MODERATOR, Membership::ROLE_MEMBER), 'a moderator where they are only a member');
        $this->assertSame('volunteer', $referredTo(Membership::ROLE_MODERATOR, null, Membership::ROLE_MODERATOR, Membership::ROLE_OWNER), 'a moderator where they own it');
    }

    public function test_done_goes_to_the_kept_address_and_the_old_one_with_the_support_address(): void
    {
        [, $u1] = $this->offer();

        $sent = (new MergeOfferMailer())->sendDone($u1, 'old-address@example.com', $this->spooler);

        $this->assertSame(2, $sent);
        $this->assertEqualsCanonicalizing([$u1->email_preferred, 'old-address@example.com'], array_column($this->spooled, 1));
        $this->assertInstanceOf(MergeDoneMail::class, $this->spooled[0][0]);
        $this->assertSame('Your two Freegle accounts are now one', $this->spooled[0][0]->getSubject());

        $html = view('emails.mjml.session.merge-done', [
            'keptName' => 'Sam Example', 'keptEmail' => 's***@example.com',
            'supportEmail' => config('freegle.mail.support_addr'), 'email' => 'old-address@example.com',
        ])->render();
        $this->assertStringContainsString('Sam Example', $html);
        $this->assertStringContainsString(config('freegle.mail.support_addr'), $html);
    }
}
