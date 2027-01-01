<?php

namespace Tests\Feature\Mail;

use App\Mail\Session\VerifyEmailMail;
use App\Models\User;
use App\Services\PushNotificationService;
use App\Support\EmailConfirmKey;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Mail;
use Tests\TestCase;

/**
 * The email that asks somebody to confirm an address, and the key in its link: who the key is for, what
 * confirming it may do, and which mailbox it goes to.
 */
class ConfirmAddressTest extends TestCase
{
    protected function setUp(): void
    {
        parent::setUp();

        Mail::fake();
        $this->mock(PushNotificationService::class);
    }

    public function test_the_key_names_the_member_who_asked(): void
    {
        $member = $this->createTestUser();
        $address = $this->uniqueEmail('new');

        $mail = $this->ask($member, $address);

        $this->assertMatchesRegularExpression("/^{$member->id}a0-[0-9a-z]{12,}$/", $this->keyFor($address));
        $this->assertSame(EmailConfirmKey::LENGTH, strlen($this->keyFor($address)));
        $this->assertStringContainsString('/settings/confirmmail/' . $this->keyFor($address), $mail->confirmUrl);
        $this->assertSame('Please verify your email', $mail->envelope()->subject);

        // The link signs nobody in: whoever opens it where nobody is signed in is asked to sign in first.
        $this->assertArrayNotHasKey('u', $this->query($mail));
        $this->assertArrayNotHasKey('k', $this->query($mail));
        $this->assertSame('changeemail', $this->query($mail)['src'] ?? null);
        $this->assertStringContainsString('sign in', $this->bodyOf($mail));
    }

    public function test_a_link_that_can_join_two_accounts_says_so_and_signs_nobody_in(): void
    {
        $asking = $this->createTestUser(['fullname' => 'Alex Asking']);
        $holder = $this->createTestUser(['fullname' => 'Harper Holder']);
        $address = $holder->emails()->first()->email;

        $mail = $this->ask($asking, $address);

        $this->assertMatchesRegularExpression("/^{$asking->id}j{$holder->id}-[0-9a-z]{12,}$/", $this->keyFor($address));
        $this->assertSame($address, $mail->email);
        $this->assertArrayNotHasKey('u', $this->query($mail));
        $this->assertArrayNotHasKey('k', $this->query($mail));

        $this->assertSame('Join your two Freegle accounts?', $mail->envelope()->subject);
        $html = $this->bodyOf($mail);
        $this->assertStringContainsString('Alex Asking', $html);
        $this->assertStringContainsString('Harper Holder', $html);
        $this->assertStringContainsString('will be closed', $html);
        $this->assertStringContainsString('Join my accounts', $html);

        // Asking changes nothing on the account that has the address.
        $this->assertSame($holder->id, (int) DB::table('users_emails')->where('email', $address)->value('userid'));
    }

    public function test_an_address_on_an_account_that_cannot_be_joined_only_moves(): void
    {
        $asking = $this->createTestUser(['fullname' => 'Alex Asking']);
        $holder = $this->createTestUser(['fullname' => 'Harper Holder', 'settings' => ['canmerge' => false]]);
        $address = $holder->emails()->first()->email;

        $mail = $this->ask($asking, $address);

        $this->assertArrayNotHasKey('k', $this->query($mail));
        $this->assertSame('Please verify your email', $mail->envelope()->subject);
        $this->assertStringStartsWith("{$asking->id}a{$holder->id}-", $this->keyFor($address));
        $html = $this->bodyOf($mail);
        $this->assertStringContainsString('Alex Asking', $html);
        $this->assertStringContainsString('another Freegle account', $html);
        $this->assertStringNotContainsString('will be closed', $html);
    }

    public function test_an_address_on_an_account_with_a_higher_system_role_only_moves(): void
    {
        foreach ([[User::SYSTEMROLE_USER, User::SYSTEMROLE_MODERATOR], [User::SYSTEMROLE_MODERATOR, User::SYSTEMROLE_SUPPORT],
            [User::SYSTEMROLE_SUPPORT, User::SYSTEMROLE_ADMIN]] as [$mine, $theirs]) {
            Mail::fake();
            $asking = $this->createTestUser(['fullname' => 'Alex Asking', 'systemrole' => $mine]);
            $holder = $this->createTestUser(['fullname' => 'Harper Holder', 'systemrole' => $theirs]);
            $address = $holder->emails()->first()->email;

            $mail = $this->ask($asking, $address);

            $this->assertSame('Please verify your email', $mail->envelope()->subject, "{$mine} asking about {$theirs}");
            $this->assertStringNotContainsString('will be closed', $this->bodyOf($mail));
            $this->assertMatchesRegularExpression("/^{$asking->id}a{$holder->id}-[0-9a-z]{12,}$/", $this->keyFor($address));
        }
    }

    public function test_an_address_on_an_account_with_the_same_or_a_lower_system_role_can_join(): void
    {
        $asking = $this->createTestUser(['fullname' => 'Alex Asking', 'systemrole' => User::SYSTEMROLE_SUPPORT]);
        $holder = $this->createTestUser(['fullname' => 'Harper Holder', 'systemrole' => User::SYSTEMROLE_SUPPORT]);
        $address = $holder->emails()->first()->email;

        $this->assertSame('Join your two Freegle accounts?', $this->ask($asking, $address)->envelope()->subject);
        $this->assertStringStartsWith("{$asking->id}j{$holder->id}-", $this->keyFor($address));
    }

    /**
     * The unique index on users_emails.email ignores accents, so an address with one finds the row
     * of the address without. They are different mailboxes.
     */
    public function test_an_address_that_only_resembles_a_stored_one_gets_no_key_and_no_mail(): void
    {
        $asking = $this->createTestUser();
        $holder = $this->createTestUser();
        $stored = $holder->emails()->first()->email;
        $similar = str_replace('@test.com', '@tést.com', $stored);
        $this->assertNotSame($stored, $similar);

        $this->queue($asking, $similar);

        Mail::assertNothingSent();
        $this->assertNull($this->keyFor($stored));
        $this->assertSame(1, DB::table('users_emails')->where('email', $stored)->count());
        $this->assertFinished();
    }

    public function test_a_resembling_address_does_not_pick_up_a_key_somebody_else_was_just_sent(): void
    {
        $asking = $this->createTestUser();
        $member = $this->createTestUser();
        $address = $this->uniqueEmail('mine');

        $this->ask($member, $address);
        $key = $this->keyFor($address);
        Mail::fake();

        $this->queue($asking, str_replace('@', 'é@', $address));
        $this->queue($asking, preg_replace('/^m/', 'm̈', $address));

        foreach (Mail::sent(VerifyEmailMail::class) as $sent) {
            $this->assertStringNotContainsString($key, $sent->confirmUrl);
        }
        $this->assertSame($key, $this->keyFor($address));
    }

    public function test_each_member_who_asks_about_an_address_gets_their_own_key(): void
    {
        $first = $this->createTestUser();
        $second = $this->createTestUser();
        $address = $this->uniqueEmail('shared');

        $firstMail = $this->ask($first, $address);
        Mail::fake();
        $secondMail = $this->ask($second, $address);

        $this->assertStringContainsString("/confirmmail/{$first->id}a0-", $firstMail->confirmUrl);
        $this->assertStringContainsString("/confirmmail/{$second->id}a0-", $secondMail->confirmUrl);
        $this->assertStringStartsWith("{$second->id}a0-", $this->keyFor($address));
    }

    public function test_asking_again_within_ten_minutes_sends_the_same_link(): void
    {
        $member = $this->createTestUser();
        $address = $this->uniqueEmail('twice');

        $first = $this->ask($member, $address);
        Mail::fake();
        $second = $this->ask($member, $address);
        $this->assertSame($first->confirmUrl, $second->confirmUrl);

        DB::table('users_emails')->where('email', $address)->update(['validatetime' => now()->subMinutes(11)]);
        Mail::fake();
        $third = $this->ask($member, $address);
        $this->assertNotSame($first->confirmUrl, $third->confirmUrl);
    }

    /** The address was free when they asked, and has gone to another account since. */
    public function test_an_address_taken_since_gets_a_new_key_that_can_join(): void
    {
        $asking = $this->createTestUser();
        $holder = $this->createTestUser();
        $address = $this->uniqueEmail('taken');

        $this->ask($asking, $address);
        DB::table('users_emails')->where('email', $address)->update(['userid' => $holder->id]);
        Mail::fake();
        $mail = $this->ask($asking, $address);

        $this->assertStringStartsWith("{$asking->id}j{$holder->id}-", $this->keyFor($address));
        $this->assertArrayNotHasKey('k', $this->query($mail));
    }

    public function test_an_invisible_character_in_a_pasted_address_is_dropped(): void
    {
        $member = $this->createTestUser();
        $address = $this->uniqueEmail('pasted');

        $mail = $this->ask($member, ' ' . $address . "\u{200F}");

        $this->assertSame($address, $mail->email);
        $this->assertSame($address, DB::table('users_emails')->where('email', $address)->value('email'));
        $this->assertTrue($mail->hasTo($address));
    }

    public function test_confirming_your_own_address_again_makes_it_primary_and_sends_nothing(): void
    {
        $member = $this->createTestUser();
        $second = $this->createTestUserEmail($member, ['validated' => now()]);

        $this->queue($member, strtoupper($second->email));

        Mail::assertNothingSent();
        $this->assertSame(
            [$second->email],
            DB::table('users_emails')->where('userid', $member->id)->where('preferred', 1)->pluck('email')->all()
        );
    }

    /** Ask to confirm an address and return the one email that went out. */
    private function ask(User $member, string $address): VerifyEmailMail
    {
        $this->queue($member, $address);

        $sent = Mail::sent(VerifyEmailMail::class);
        $this->assertCount(1, $sent);

        return $sent->first();
    }

    private function queue(User $member, string $address): void
    {
        DB::table('background_tasks')->insert([
            'task_type' => 'email_verify',
            'data' => json_encode(['user_id' => $member->id, 'email' => $address]),
            'created_at' => now(),
        ]);
        $this->artisan('queue:background-tasks', ['--max-iterations' => 1, '--sleep' => 0])->assertSuccessful();
        $this->artisan('mail:spool:process')->assertSuccessful();
    }

    private function assertFinished(): void
    {
        $task = DB::table('background_tasks')->where('task_type', 'email_verify')->orderByDesc('id')->first();
        $this->assertNotNull($task->processed_at, 'finished, not retried');
    }

    private function keyFor(string $address): ?string
    {
        return DB::table('users_emails')->where('email', $address)->value('validatekey');
    }

    /** @return array<string,string> */
    private function query(VerifyEmailMail $mail): array
    {
        parse_str((string) parse_url($mail->confirmUrl, PHP_URL_QUERY), $params);

        return $params;
    }

    private function bodyOf(VerifyEmailMail $mail): string
    {
        return html_entity_decode(strip_tags($mail->render()));
    }
}
