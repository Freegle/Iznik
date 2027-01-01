<?php

namespace Tests\Unit\Services\Mail\Incoming;

use App\Models\Group;
use App\Models\User;
use App\Services\Mail\Incoming\IncomingMailService;
use App\Services\Mail\Incoming\MailParserService;
use App\Services\Mail\Incoming\RoutingResult;
use Illuminate\Support\Facades\DB;
use PHPUnit\Framework\Attributes\DataProvider;
use Tests\Support\EmailFixtures;
use Tests\TestCase;

/**
 * Whose mail is it? The sender's address is looked up as written, then in a looser form that allows
 * for the ways one mailbox can be written. The loose form also drops the dots from the domain, so it
 * can match somebody at another domain, and that is not the same person.
 */
class SenderMatchingTest extends TestCase
{
    use EmailFixtures;

    /** @return array<string,array{string,string}> the address we hold, and the one the mail is from */
    public static function sameMailbox(): array
    {
        return [
            'as written' => ['NAME@mail.example.com', 'NAME@mail.example.com'],
            'capitals' => ['NAME@mail.example.com', 'NAME@Mail.Example.COM'],
            'a plus address' => ['NAME@mail.example.com', 'NAME+freegle@mail.example.com'],
            'held as a plus address' => ['NAME+freegle@mail.example.com', 'NAME@mail.example.com'],
            'dots in a gmail name' => ['NAME.x@gmail.com', 'NAMEx@gmail.com'],
            'googlemail for gmail' => ['NAME@gmail.com', 'NAME@googlemail.com'],
            'gmail for googlemail' => ['NAME.x@googlemail.com', 'NAMEx@gmail.com'],
        ];
    }

    #[DataProvider('sameMailbox')]
    public function test_mail_from_the_same_mailbox_acts_for_the_member(string $held, string $from): void
    {
        [$member, $group, $name] = $this->member($held);

        $this->assertSame(RoutingResult::TO_SYSTEM, $this->leaveByMail($group, str_replace('NAME', $name, $from)));
        $this->assertFalse($this->isMember($member, $group));
    }

    /** @return array<string,array{string,string}> */
    public static function anotherMailbox(): array
    {
        return [
            'a domain without the dot' => ['NAME@mail.example.com', 'NAME@mailexample.com'],
            'a domain with the dot elsewhere' => ['NAME@mail.example.com', 'NAME@mailexam.ple.com'],
            'the same, as a plus address' => ['NAME@mail.example.com', 'NAME+x@mailexample.com'],
            'a domain that starts like gmail' => ['NAME@gmail.com', 'NAME@gmailc.om'],
            'an accent in the domain' => ['NAME@mail.example.com', 'NAME@mail.exämple.com'],
            'an accent in the name' => ['NAMEe@mail.example.com', 'NAMEé@mail.example.com'],
        ];
    }

    #[DataProvider('anotherMailbox')]
    public function test_mail_from_an_address_that_only_resembles_it_does_not(string $held, string $from): void
    {
        [$member, $group, $name] = $this->member($held);

        $this->assertSame(RoutingResult::DROPPED, $this->leaveByMail($group, str_replace('NAME', $name, $from)));
        $this->assertTrue($this->isMember($member, $group));
    }

    public function test_the_member_at_the_same_domain_is_found_when_another_resembles_them(): void
    {
        [$other, $group, $name] = $this->member('NAME@mailexample.com');
        $member = $this->createTestUser(['email_preferred' => "{$name}+freegle@mail.example.com"]);
        $this->createMembership($member, $group);

        $this->assertSame(RoutingResult::TO_SYSTEM, $this->leaveByMail($group, "{$name}@mail.example.com"));
        $this->assertFalse($this->isMember($member, $group));
        $this->assertTrue($this->isMember($other, $group));
    }

    /** @return array{User,Group,string} */
    private function member(string $held): array
    {
        $name = 'sender' . str_replace('.', '', uniqid('', true));
        $member = $this->createTestUser(['email_preferred' => str_replace('NAME', $name, $held)]);
        $group = $this->createTestGroup();
        $this->createMembership($member, $group);

        return [$member, $group, $name];
    }

    private function leaveByMail(Group $group, string $from): RoutingResult
    {
        $to = "{$group->nameshort}-unsubscribe@groups.ilovefreegle.org";
        $raw = $this->createMinimalEmail(['From' => $from, 'To' => $to, 'Subject' => 'Unsubscribe']);

        return app(IncomingMailService::class)->route(app(MailParserService::class)->parse($raw, $from, $to));
    }

    private function isMember(User $user, Group $group): bool
    {
        return DB::table('memberships')->where('userid', $user->id)->where('groupid', $group->id)
            ->where('collection', 'Approved')->exists();
    }
}
