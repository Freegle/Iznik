<?php

namespace Tests\Feature\Mail;

use App\Mail\Admin\AdminMail;
use App\Models\Group;
use App\Models\Membership;
use App\Models\User;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Mail;
use Tests\TestCase;

class SendAdminCommandTest extends TestCase
{
    /**
     * Create an approved admin for a group.
     */
    private function createAdmin(Group $group, array $overrides = []): int
    {
        return DB::table('admins')->insertGetId(array_merge([
            'createdby' => null,
            'groupid' => $group->id,
            'created' => now(),
            'subject' => 'Test Admin Email',
            'text' => 'This is a test admin message.',
            'ctalink' => 'https://www.ilovefreegle.org/donate',
            'ctatext' => 'Donate',
            'pending' => 0,
            'essential' => true,
            'activeonly' => false,
        ], $overrides));
    }

    /**
     * Test: the MJML part goes out with the member placeholders filled in, escaped as markup,
     * while the text part gets them as typed.
     */
    public function test_mjml_admin_sends_with_escaped_member_details(): void
    {
        config(['freegle.mail.enabled_types' => 'Admin']);
        Mail::fake();

        $group = $this->createTestGroup();
        $user = $this->createTestUser(['lastaccess' => now(), 'fullname' => 'Alex <i>Member</i>']);
        $this->createMembership($user, $group);

        $adminId = $this->createAdmin($group, [
            'text' => 'Dear $membername',
            'mjml' => '<mj-section><mj-column><mj-text>Dear $membername</mj-text></mj-column></mj-section>',
        ]);

        $this->artisan('mail:admin:send', ['--id' => $adminId])->assertSuccessful();

        Mail::assertSent(AdminMail::class, function (AdminMail $mail) {
            return $mail->adminText === 'Dear Alex <i>Member</i>'
                && str_contains($mail->adminMjml, 'Dear Alex &lt;i&gt;Member&lt;/i&gt;');
        });
    }

    /**
     * Test: an MJML part that will not build is dropped once, and members get the plain text.
     */
    public function test_broken_mjml_admin_sends_the_plain_text(): void
    {
        config(['freegle.mail.enabled_types' => 'Admin']);
        Mail::fake();

        $group = $this->createTestGroup();
        $user = $this->createTestUser(['lastaccess' => now()]);
        $this->createMembership($user, $group);

        $adminId = $this->createAdmin($group, [
            'text' => 'Plain news',
            'mjml' => '<mj-section><mj-column><mj-text>Broken</mj-column></mj-section>',
        ]);

        $this->artisan('mail:admin:send', ['--id' => $adminId])->assertSuccessful();

        Mail::assertSent(AdminMail::class, function (AdminMail $mail) {
            return $mail->adminMjml === null && $mail->adminText === 'Plain news';
        });
    }

    /**
     * Test: Approved admin sends to group members.
     * Mirrors V1 testBasic.
     */
    public function test_approved_admin_sends_to_members(): void
    {
        config(['freegle.mail.enabled_types' => 'Admin']);
        Mail::fake();

        $group = $this->createTestGroup();
        $user = $this->createTestUser(['lastaccess' => now()]);
        $this->createMembership($user, $group);

        $adminId = $this->createAdmin($group);

        $this->artisan('mail:admin:send', ['--id' => $adminId])
            ->assertSuccessful();

        Mail::assertSent(AdminMail::class, function (AdminMail $mail) use ($user) {
            return $mail->user->id === $user->id;
        });

        // Admin should be marked complete.
        $admin = DB::table('admins')->where('id', $adminId)->first();
        $this->assertNotNull($admin->complete);
    }

    public function test_nothing_is_sent_while_a_lockdown_holds_email(): void
    {
        config(['freegle.mail.enabled_types' => 'Admin']);
        Mail::fake();
        DB::table('lockdowns')->delete();
        \App\Services\Lockdown\LockdownService::flushCache();
        (new \App\Services\Lockdown\LockdownService())->press(null, 'wave');

        $group = $this->createTestGroup();
        $user = $this->createTestUser(['lastaccess' => now()]);
        $this->createMembership($user, $group);
        $adminId = $this->createAdmin($group);

        $this->artisan('mail:admin:send', ['--id' => $adminId])
            ->expectsOutputToContain('Email is held by the lockdown')
            ->assertSuccessful();

        Mail::assertNothingSent();
        $this->assertNull(DB::table('admins')->where('id', $adminId)->value('complete'), 'not marked sent');
        \App\Services\Lockdown\LockdownService::flushCache();
    }

    /**
     * Test: Pending admin sends 0 emails.
     * Mirrors V1 testBasic.
     */
    public function test_pending_admin_sends_nothing(): void
    {
        config(['freegle.mail.enabled_types' => 'Admin']);
        Mail::fake();

        $group = $this->createTestGroup();
        $user = $this->createTestUser(['lastaccess' => now()]);
        $this->createMembership($user, $group);

        $adminId = $this->createAdmin($group, ['pending' => 1]);

        $this->artisan('mail:admin:send', ['--id' => $adminId])
            ->assertSuccessful();

        Mail::assertNothingSent();
    }

    /**
     * Test: Users with no preferred email are skipped.
     */
    public function test_user_without_email_skipped(): void
    {
        config(['freegle.mail.enabled_types' => 'Admin']);
        Mail::fake();

        $group = $this->createTestGroup();

        // Create user with no email records.
        $user = User::create([
            'firstname' => 'No',
            'lastname' => 'Email',
            'fullname' => 'No Email',
            'added' => now(),
            'lastaccess' => now(),
        ]);
        $this->createMembership($user, $group);

        $adminId = $this->createAdmin($group);

        $this->artisan('mail:admin:send', ['--id' => $adminId])
            ->assertSuccessful();

        Mail::assertNothingSent();
    }

    /**
     * Test: Admin marked complete after processing.
     */
    public function test_admin_marked_complete(): void
    {
        config(['freegle.mail.enabled_types' => 'Admin']);
        Mail::fake();

        $group = $this->createTestGroup();
        $user = $this->createTestUser(['lastaccess' => now()]);
        $this->createMembership($user, $group);

        $adminId = $this->createAdmin($group);

        $this->artisan('mail:admin:send', ['--id' => $adminId])
            ->assertSuccessful();

        $admin = DB::table('admins')->where('id', $adminId)->first();
        $this->assertNotNull($admin->complete, 'Admin should be marked complete after sending.');
    }

    /**
     * Test: De-duplication via admins_users for suggested admins.
     * Mirrors V1 testSuggested.
     */
    public function test_suggested_admin_dedup(): void
    {
        config(['freegle.mail.enabled_types' => 'Admin']);
        Mail::fake();

        $group1 = $this->createTestGroup();
        $group2 = $this->createTestGroup();

        // User is a member of both groups.
        $user = $this->createTestUser(['lastaccess' => now()]);
        $this->createMembership($user, $group1);
        $this->createMembership($user, $group2);

        // Create a suggested admin (parent).
        $parentId = DB::table('admins')->insertGetId([
            'subject' => 'Suggested Admin',
            'text' => 'Suggested text',
            'pending' => 0,
            'essential' => true,
            'activeonly' => false,
            'created' => now(),
            'complete' => now(), // parent is marked complete after copying
        ]);

        // Create per-group copies with parentid.
        $copy1Id = $this->createAdmin($group1, ['parentid' => $parentId]);
        $copy2Id = $this->createAdmin($group2, ['parentid' => $parentId]);

        // Send group1 copy — user should receive it.
        $this->artisan('mail:admin:send', ['--id' => $copy1Id])
            ->assertSuccessful();

        Mail::assertSent(AdminMail::class, 1);

        // Check admins_users record.
        $this->assertDatabaseHas('admins_users', [
            'userid' => $user->id,
            'adminid' => $parentId,
        ]);

        // Send group2 copy — user should be skipped (dedup).
        Mail::fake(); // Reset mail fake.
        $this->artisan('mail:admin:send', ['--id' => $copy2Id])
            ->assertSuccessful();

        Mail::assertNothingSent();
    }

    /**
     * Test: activeonly=1 skips users with very old lastaccess (> 2 years ago).
     * These users are considered inactive and should not receive activeonly admins.
     */
    public function test_active_only_skips_very_old_lastaccess(): void
    {
        config(['freegle.mail.enabled_types' => 'Admin']);
        Mail::fake();

        $group = $this->createTestGroup();

        // User who last accessed over 2 years ago.
        $user = $this->createTestUser(['lastaccess' => now()->subYears(2)]);
        $this->createMembership($user, $group);

        $adminId = $this->createAdmin($group, ['activeonly' => true]);

        $this->artisan('mail:admin:send', ['--id' => $adminId])
            ->assertSuccessful();

        Mail::assertNothingSent();
    }

    /**
     * Test: activeonly=1 skips inactive users.
     * Mirrors V1 testActiveOnly.
     */
    public function test_active_only_skips_inactive(): void
    {
        config(['freegle.mail.enabled_types' => 'Admin']);
        Mail::fake();

        $group = $this->createTestGroup();

        // User with old lastaccess.
        $inactiveUser = $this->createTestUser(['lastaccess' => now()->subYear()]);
        $this->createMembership($inactiveUser, $group);

        $adminId = $this->createAdmin($group, ['activeonly' => true]);

        $this->artisan('mail:admin:send', ['--id' => $adminId])
            ->assertSuccessful();

        Mail::assertNothingSent();
    }

    /**
     * Test: activeonly=1 sends to active users.
     */
    public function test_active_only_sends_to_active(): void
    {
        config(['freegle.mail.enabled_types' => 'Admin']);
        Mail::fake();

        $group = $this->createTestGroup();

        $activeUser = $this->createTestUser(['lastaccess' => now()]);
        $this->createMembership($activeUser, $group);

        $adminId = $this->createAdmin($group, ['activeonly' => true]);

        $this->artisan('mail:admin:send', ['--id' => $adminId])
            ->assertSuccessful();

        Mail::assertSent(AdminMail::class, 1);
    }

    /**
     * Test: activeonly=0 sends to inactive users.
     */
    public function test_not_active_only_sends_to_inactive(): void
    {
        config(['freegle.mail.enabled_types' => 'Admin']);
        Mail::fake();

        $group = $this->createTestGroup();

        $inactiveUser = $this->createTestUser(['lastaccess' => now()->subYear()]);
        $this->createMembership($inactiveUser, $group);

        $adminId = $this->createAdmin($group, ['activeonly' => false]);

        $this->artisan('mail:admin:send', ['--id' => $adminId])
            ->assertSuccessful();

        Mail::assertSent(AdminMail::class, 1);
    }

    /**
     * Test: essential=0 + relevantallowed=0 → skipped (for non-mod members).
     * Mirrors V1 testNonessential.
     */
    public function test_nonessential_skips_opted_out_member(): void
    {
        config(['freegle.mail.enabled_types' => 'Admin']);
        Mail::fake();

        $group = $this->createTestGroup();

        $user = $this->createTestUser(['lastaccess' => now(), 'relevantallowed' => 0, 'marketingconsent' => 1]);
        $this->createMembership($user, $group);

        $adminId = $this->createAdmin($group, ['essential' => false]);

        $this->artisan('mail:admin:send', ['--id' => $adminId])
            ->assertSuccessful();

        Mail::assertNothingSent();
    }

    /**
     * Test: essential=0 + moderator with relevantallowed=0 → sent.
     * Mirrors V1 testNonessential.
     */
    public function test_nonessential_always_sends_to_moderator(): void
    {
        config(['freegle.mail.enabled_types' => 'Admin']);
        Mail::fake();

        $group = $this->createTestGroup();

        $mod = $this->createTestUser(['lastaccess' => now(), 'relevantallowed' => 0, 'marketingconsent' => 1]);
        $this->createMembership($mod, $group, [
            'role' => Membership::ROLE_MODERATOR,
        ]);

        $adminId = $this->createAdmin($group, ['essential' => false]);

        $this->artisan('mail:admin:send', ['--id' => $adminId])
            ->assertSuccessful();

        Mail::assertSent(AdminMail::class, 1);
    }

    /**
     * Test: essential=1 sends regardless of relevantallowed.
     * Mirrors V1 testNonessential.
     */
    public function test_essential_ignores_relevantallowed(): void
    {
        config(['freegle.mail.enabled_types' => 'Admin']);
        Mail::fake();

        $group = $this->createTestGroup();

        $user = $this->createTestUser(['lastaccess' => now(), 'relevantallowed' => 0]);
        $this->createMembership($user, $group);

        $adminId = $this->createAdmin($group, ['essential' => true]);

        $this->artisan('mail:admin:send', ['--id' => $adminId])
            ->assertSuccessful();

        Mail::assertSent(AdminMail::class, 1);
    }

    /**
     * A Newsletter ADMIN can be a fundraising appeal, so it only goes to people who agreed to hear
     * about ways to support Freegle (users.marketingconsent). Moderators are no exception.
     */
    public function test_nonessential_skips_member_and_moderator_without_marketing_consent(): void
    {
        config(['freegle.mail.enabled_types' => 'Admin']);
        Mail::fake();

        $group = $this->createTestGroup();

        $member = $this->createTestUser(['lastaccess' => now(), 'marketingconsent' => 0]);
        $this->createMembership($member, $group);
        $mod = $this->createTestUser(['lastaccess' => now(), 'marketingconsent' => 0]);
        $this->createMembership($mod, $group, ['role' => Membership::ROLE_MODERATOR]);

        $adminId = $this->createAdmin($group, ['essential' => false]);

        $this->artisan('mail:admin:send', ['--id' => $adminId])
            ->expectsTable(['Metric', 'Count'], $this->statsRows(['Skipped (no marketing consent)' => 2]))
            ->assertSuccessful();

        Mail::assertNothingSent();
    }

    public function test_nonessential_sends_to_member_with_marketing_consent(): void
    {
        config(['freegle.mail.enabled_types' => 'Admin']);
        Mail::fake();

        $group = $this->createTestGroup();

        $user = $this->createTestUser(['lastaccess' => now(), 'marketingconsent' => 1]);
        $this->createMembership($user, $group);

        $adminId = $this->createAdmin($group, ['essential' => false]);

        $this->artisan('mail:admin:send', ['--id' => $adminId])
            ->assertSuccessful();

        Mail::assertSent(AdminMail::class, 1);
    }

    /**
     * Turning off donation requests in Settings also keeps Newsletter ADMINs away, until the
     * pause lapses.
     */
    public function test_nonessential_skips_member_who_paused_donation_requests(): void
    {
        config(['freegle.mail.enabled_types' => 'Admin']);
        Mail::fake();

        $group = $this->createTestGroup();

        $paused = $this->createTestUser([
            'lastaccess' => now(),
            'marketingconsent' => 1,
            'settings' => ['nodonationasks' => TRUE, 'nodonationasksuntil' => now()->addMonth()->toIso8601String()],
        ]);
        $this->createMembership($paused, $group);

        $lapsed = $this->createTestUser([
            'lastaccess' => now(),
            'marketingconsent' => 1,
            'settings' => ['nodonationasks' => TRUE, 'nodonationasksuntil' => now()->subDay()->toIso8601String()],
        ]);
        $this->createMembership($lapsed, $group);

        $adminId = $this->createAdmin($group, ['essential' => false]);

        $this->artisan('mail:admin:send', ['--id' => $adminId])
            ->expectsTable(['Metric', 'Count'], $this->statsRows([
                'Emails Sent' => 1,
                'Skipped (donation requests off)' => 1,
            ]))
            ->assertSuccessful();

        Mail::assertSent(AdminMail::class, 1);
        Mail::assertSent(AdminMail::class, fn (AdminMail $mail) => $mail->user->id === $lapsed->id);
    }

    /**
     * Rippling and TrashNothing put people on communities they never chose. A Newsletter ADMIN
     * must not reach them in that community's name.
     */
    public function test_nonessential_skips_rippled_and_implicit_memberships(): void
    {
        config(['freegle.mail.enabled_types' => 'Admin']);
        Mail::fake();

        $group = $this->createTestGroup();

        $rippled = $this->createTestUser(['lastaccess' => now(), 'marketingconsent' => 1]);
        $this->createMembership($rippled, $group, ['rippled' => 1]);
        $implicit = $this->createTestUser(['lastaccess' => now(), 'marketingconsent' => 1]);
        $this->createMembership($implicit, $group, ['implicit' => 1]);

        $adminId = $this->createAdmin($group, ['essential' => false]);

        $this->artisan('mail:admin:send', ['--id' => $adminId])
            ->expectsTable(['Metric', 'Count'], $this->statsRows(['Skipped (not chosen by member)' => 2]))
            ->assertSuccessful();

        Mail::assertNothingSent();
    }

    /**
     * A TrashNothing member who uses an address of their own here is reached by an essential ADMIN only from a
     * community they chose, by the test that stops its moderators writing to them. For anybody else an
     * essential ADMIN still goes to every member, joined by rippling or not.
     */
    public function test_essential_reaches_a_trashnothing_member_only_where_they_chose_the_community(): void
    {
        config(['freegle.mail.enabled_types' => 'Admin']);
        Mail::fake();

        $group = $this->createTestGroup();
        $member = function (bool $tn, array $membership) use ($group): User {
            $user = $this->createTestUser(['lastaccess' => now()]);
            if ($tn) {
                DB::table('users')->where('id', $user->id)->update(['tnuserid' => $user->id]);
            }
            $this->createMembership($user, $group, $membership);

            return $user;
        };
        $member(true, ['implicit' => 1]);
        $member(true, ['implicit' => 1, 'rippled' => 1]);
        $chose = $member(true, []);
        $freegler = $member(false, ['implicit' => 1, 'rippled' => 1]);

        $adminId = $this->createAdmin($group, ['essential' => true]);
        $this->artisan('mail:admin:send', ['--id' => $adminId])->assertSuccessful();

        Mail::assertSent(AdminMail::class, 2);
        foreach ([$chose, $freegler] as $user) {
            Mail::assertSent(AdminMail::class, fn (AdminMail $mail) => $mail->user->id === $user->id);
        }
    }

    public function test_essential_ignores_marketing_consent_and_donation_requests(): void
    {
        config(['freegle.mail.enabled_types' => 'Admin']);
        Mail::fake();

        $group = $this->createTestGroup();

        $user = $this->createTestUser([
            'lastaccess' => now(),
            'marketingconsent' => 0,
            'settings' => ['nodonationasks' => TRUE],
        ]);
        $this->createMembership($user, $group);

        $adminId = $this->createAdmin($group, ['essential' => true]);

        $this->artisan('mail:admin:send', ['--id' => $adminId])
            ->assertSuccessful();

        Mail::assertSent(AdminMail::class, 1);
    }

    /**
     * The summary table the command prints, with every count zero except those given.
     */
    private function statsRows(array $counts): array
    {
        $rows = [
            'Admins Processed' => 1,
            'Emails Sent' => 0,
            'Skipped (active only)' => 0,
            'Skipped (relevantallowed)' => 0,
            'Skipped (no marketing consent)' => 0,
            'Skipped (donation requests off)' => 0,
            'Skipped (not chosen by member)' => 0,
            'Skipped (dedup)' => 0,
            'Skipped (no email)' => 0,
            'Skipped (simplemail=None)' => 0,
            'Errors' => 0,
        ];

        $out = [];
        foreach (array_replace($rows, $counts) as $metric => $count) {
            $out[] = [$metric, $count];
        }

        return $out;
    }

    /**
     * Test: --dry-run counts without sending.
     */
    public function test_dry_run_counts_without_sending(): void
    {
        config(['freegle.mail.enabled_types' => 'Admin']);
        Mail::fake();

        $group = $this->createTestGroup();
        $user = $this->createTestUser(['lastaccess' => now()]);
        $this->createMembership($user, $group);

        $adminId = $this->createAdmin($group);

        $this->artisan('mail:admin:send', ['--id' => $adminId, '--dry-run' => true])
            ->assertSuccessful();

        Mail::assertNothingSent();

        // Admin should NOT be marked complete on dry run.
        $admin = DB::table('admins')->where('id', $adminId)->first();
        $this->assertNull($admin->complete, 'Admin should not be marked complete on dry run.');
    }

    /**
     * Test: --limit stops after N emails.
     */
    public function test_limit_stops_after_n_emails(): void
    {
        config(['freegle.mail.enabled_types' => 'Admin']);
        Mail::fake();

        $group = $this->createTestGroup();

        // Create 3 users.
        for ($i = 0; $i < 3; $i++) {
            $user = $this->createTestUser(['lastaccess' => now()]);
            $this->createMembership($user, $group);
        }

        $adminId = $this->createAdmin($group);

        $this->artisan('mail:admin:send', ['--id' => $adminId, '--limit' => 1])
            ->assertSuccessful();

        Mail::assertSent(AdminMail::class, 1);
    }

    /**
     * Test: Feature flag disabled → no-op.
     */
    public function test_feature_flag_disabled_noop(): void
    {
        config(['freegle.mail.enabled_types' => '']);
        Mail::fake();

        $group = $this->createTestGroup();
        $user = $this->createTestUser(['lastaccess' => now()]);
        $this->createMembership($user, $group);

        $adminId = $this->createAdmin($group);

        $this->artisan('mail:admin:send', ['--id' => $adminId])
            ->assertSuccessful();

        Mail::assertNothingSent();
    }

    /**
     * Test: Deleted users are skipped.
     */
    public function test_deleted_user_skipped(): void
    {
        config(['freegle.mail.enabled_types' => 'Admin']);
        Mail::fake();

        $group = $this->createTestGroup();

        $user = $this->createTestUser([
            'lastaccess' => now(),
            'deleted' => now(),
        ]);
        $this->createMembership($user, $group);

        $adminId = $this->createAdmin($group);

        $this->artisan('mail:admin:send', ['--id' => $adminId])
            ->assertSuccessful();

        Mail::assertNothingSent();
    }

    /**
     * Test: sendafter in the future → not sent yet.
     */
    public function test_sendafter_future_not_sent(): void
    {
        config(['freegle.mail.enabled_types' => 'Admin']);
        Mail::fake();

        $group = $this->createTestGroup();
        $user = $this->createTestUser(['lastaccess' => now()]);
        $this->createMembership($user, $group);

        $adminId = $this->createAdmin($group, ['sendafter' => now()->addDay()]);

        $this->artisan('mail:admin:send', ['--id' => $adminId])
            ->assertSuccessful();

        Mail::assertNothingSent();
    }

    /**
     * Test: an admin approved long before its sendafter time is still sent when that time comes,
     * as a suggested copy approved a fortnight ahead of the date would be.
     */
    public function test_sendafter_long_after_approval_is_still_sent(): void
    {
        config(['freegle.mail.enabled_types' => 'Admin']);
        Mail::fake();

        $group = $this->createTestGroup();
        $user = $this->createTestUser(['lastaccess' => now()]);
        $this->createMembership($user, $group);

        $adminId = $this->createAdmin($group, [
            'created' => now()->subDays(15),
            'editedat' => now()->subDays(14),
            'sendafter' => now()->subHour(),
        ]);

        $this->artisan('mail:admin:send', ['--id' => $adminId])->assertSuccessful();

        Mail::assertSent(AdminMail::class, 1);
    }

    /**
     * Test: an old admin with no recent sendafter is still not sent late.
     */
    public function test_old_admin_with_old_sendafter_is_not_sent(): void
    {
        config(['freegle.mail.enabled_types' => 'Admin']);
        Mail::fake();

        $group = $this->createTestGroup();
        $user = $this->createTestUser(['lastaccess' => now()]);
        $this->createMembership($user, $group);

        $adminId = $this->createAdmin($group, [
            'created' => now()->subDays(30),
            'editedat' => now()->subDays(30),
            'sendafter' => now()->subDays(20),
        ]);

        $this->artisan('mail:admin:send', ['--id' => $adminId])->assertSuccessful();

        Mail::assertNothingSent();
    }

    /**
     * Test: sendafter in the past → sent.
     */
    public function test_sendafter_past_is_sent(): void
    {
        config(['freegle.mail.enabled_types' => 'Admin']);
        Mail::fake();

        $group = $this->createTestGroup();
        $user = $this->createTestUser(['lastaccess' => now()]);
        $this->createMembership($user, $group);

        $adminId = $this->createAdmin($group, ['sendafter' => now()->subHour()]);

        $this->artisan('mail:admin:send', ['--id' => $adminId])
            ->assertSuccessful();

        Mail::assertSent(AdminMail::class, 1);
    }

    /**
     * Test: simplemail=None skipped for non-essential admins.
     */
    public function test_simplemail_none_skipped_for_nonessential(): void
    {
        config(['freegle.mail.enabled_types' => 'Admin']);
        Mail::fake();

        $group = $this->createTestGroup();

        $user = $this->createTestUser([
            'lastaccess' => now(),
            'marketingconsent' => 1,
            'settings' => ['simplemail' => 'None'],
        ]);
        $this->createMembership($user, $group);

        $adminId = $this->createAdmin($group, ['essential' => false]);

        $this->artisan('mail:admin:send', ['--id' => $adminId])
            ->assertSuccessful();

        Mail::assertNothingSent();
    }

    /**
     * Test: --limit should NOT mark admin as complete (so remaining members can be sent next run).
     */
    public function test_limit_does_not_mark_admin_complete(): void
    {
        config(['freegle.mail.enabled_types' => 'Admin']);
        Mail::fake();

        $group = $this->createTestGroup();

        // Create 3 users.
        for ($i = 0; $i < 3; $i++) {
            $user = $this->createTestUser(['lastaccess' => now()]);
            $this->createMembership($user, $group);
        }

        $adminId = $this->createAdmin($group);

        $this->artisan('mail:admin:send', ['--id' => $adminId, '--limit' => 1])
            ->assertSuccessful();

        // Admin should NOT be marked complete since we hit the limit before processing all members.
        $admin = DB::table('admins')->where('id', $adminId)->first();
        $this->assertNull($admin->complete, 'Admin should not be marked complete when limit stops processing early.');
    }

    /**
     * Test: Admin with no group members should complete without errors.
     */
    public function test_admin_with_no_members_completes(): void
    {
        config(['freegle.mail.enabled_types' => 'Admin']);
        Mail::fake();

        $group = $this->createTestGroup();
        // No members added.

        $adminId = $this->createAdmin($group);

        $this->artisan('mail:admin:send', ['--id' => $adminId])
            ->assertSuccessful();

        Mail::assertNothingSent();

        // Admin should still be marked complete.
        $admin = DB::table('admins')->where('id', $adminId)->first();
        $this->assertNotNull($admin->complete, 'Admin with no members should still be marked complete.');
    }

    /**
     * Test: TN (TrashNothing) users are skipped.
     */
    public function test_tn_user_skipped(): void
    {
        config(['freegle.mail.enabled_types' => 'Admin']);
        Mail::fake();

        $group = $this->createTestGroup();

        // Create a TN user with @user.trashnothing.com email.
        $tnUser = $this->createTestUser([
            'lastaccess' => now(),
            'email_preferred' => 'tnuser_' . uniqid() . '@user.trashnothing.com',
        ]);
        $this->createMembership($tnUser, $group);

        $adminId = $this->createAdmin($group);

        $this->artisan('mail:admin:send', ['--id' => $adminId])
            ->assertSuccessful();

        Mail::assertNothingSent();
    }

    /**
     * Test: Regular (non-suggested) admin records in admins_users for dedup on retry.
     */
    public function test_regular_admin_dedup_on_retry(): void
    {
        config(['freegle.mail.enabled_types' => 'Admin']);
        Mail::fake();

        $group = $this->createTestGroup();
        $user = $this->createTestUser(['lastaccess' => now()]);
        $this->createMembership($user, $group);

        $adminId = $this->createAdmin($group);

        // First run — user should receive email.
        $this->artisan('mail:admin:send', ['--id' => $adminId])
            ->assertSuccessful();

        Mail::assertSent(AdminMail::class, 1);

        // Check admins_users record uses admin's own ID (no parent).
        $this->assertDatabaseHas('admins_users', [
            'userid' => $user->id,
            'adminid' => $adminId,
        ]);

        // Reset admin to incomplete for retry simulation.
        DB::table('admins')->where('id', $adminId)->update(['complete' => null]);
        Mail::fake();

        // Second run — user should be skipped via dedup.
        $this->artisan('mail:admin:send', ['--id' => $adminId])
            ->assertSuccessful();

        Mail::assertNothingSent();
    }

    /**
     * Test: AdminMail receives volunteers from the command.
     */
    public function test_volunteers_passed_to_admin_mail(): void
    {
        config(['freegle.mail.enabled_types' => 'Admin']);
        Mail::fake();

        $group = $this->createTestGroup();

        // Create a regular member who will receive the admin email.
        $user = $this->createTestUser(['lastaccess' => now()]);
        $this->createMembership($user, $group);

        // Create a moderator who hasn't opted out via "Show me as a volunteer"
        // (should appear in the volunteer list). users.settings.showmod defaults
        // to true when the JSON key is missing, so leaving settings unset is
        // exactly the same path as a real mod who never touched the toggle.
        $mod = $this->createTestUser([
            'lastaccess' => now(),
            'fullname' => 'Jane Smith',
        ]);
        $this->createMembership($mod, $group, [
            'role' => Membership::ROLE_MODERATOR,
        ]);

        $adminId = $this->createAdmin($group);

        $this->artisan('mail:admin:send', ['--id' => $adminId])
            ->assertSuccessful();

        Mail::assertSent(AdminMail::class, function (AdminMail $mail) {
            return !empty($mail->volunteers) && $mail->volunteers[0]['firstname'] === 'Jane';
        });
    }

    /**
     * Test: a moderator who has toggled "Show me as a volunteer" OFF
     * (users.settings.showmod = false) is excluded from the volunteer list.
     * Regression cover for the previous publishconsent=1 filter which used
     * the wrong consent column (see BirthdayService::getActiveVolunteers
     * for the full rationale and the V1→V2 parity history).
     */
    public function test_moderator_with_showmod_false_not_passed_to_admin_mail(): void
    {
        config(['freegle.mail.enabled_types' => 'Admin']);
        Mail::fake();

        $group = $this->createTestGroup();

        // Recipient.
        $user = $this->createTestUser(['lastaccess' => now()]);
        $this->createMembership($user, $group);

        // Mod who opted out via "Show me as a volunteer": settings.showmod = false.
        $optedOut = $this->createTestUser([
            'lastaccess' => now(),
            'fullname'   => 'Hidden Mod',
        ]);
        DB::table('users')
            ->where('id', $optedOut->id)
            ->update(['settings' => json_encode(['showmod' => false])]);
        $this->createMembership($optedOut, $group, [
            'role' => Membership::ROLE_MODERATOR,
        ]);

        $adminId = $this->createAdmin($group);

        $this->artisan('mail:admin:send', ['--id' => $adminId])
            ->assertSuccessful();

        Mail::assertSent(AdminMail::class, function (AdminMail $mail) {
            $firstnames = array_column($mail->volunteers ?? [], 'firstname');
            return ! in_array('Hidden', $firstnames, true);
        });
    }

    /**
     * Test: an ADMIN with volunteercredits off goes out without the local volunteers, for a
     * message from someone else rather than from the community's volunteers.
     */
    public function test_volunteer_credits_off_sends_no_volunteers(): void
    {
        config(['freegle.mail.enabled_types' => 'Admin']);
        Mail::fake();

        $group = $this->createTestGroup();
        $user = $this->createTestUser(['lastaccess' => now()]);
        $this->createMembership($user, $group);

        $mod = $this->createTestUser(['lastaccess' => now(), 'fullname' => 'Jane Smith']);
        $this->createMembership($mod, $group, ['role' => Membership::ROLE_MODERATOR]);

        $adminId = $this->createAdmin($group, ['volunteercredits' => 0]);

        $this->artisan('mail:admin:send', ['--id' => $adminId])
            ->assertSuccessful();

        Mail::assertSent(AdminMail::class, fn (AdminMail $mail) => $mail->volunteers === []
            && $mail->envelope()->from->name === config('freegle.branding.name'));
    }

    /**
     * Test: Very old admin (>7 days) is not picked up.
     */
    public function test_old_admin_not_processed(): void
    {
        config(['freegle.mail.enabled_types' => 'Admin']);
        Mail::fake();

        $group = $this->createTestGroup();
        $user = $this->createTestUser(['lastaccess' => now()]);
        $this->createMembership($user, $group);

        // Create admin that was created 10 days ago (older than 7-day cutoff).
        $adminId = $this->createAdmin($group, ['created' => now()->subDays(10)]);

        $this->artisan('mail:admin:send', ['--id' => $adminId])
            ->assertSuccessful();

        Mail::assertNothingSent();
    }

    /**
     * Test: Moderator guidance stored on an admin is never sent to members.
     */
    public function test_moderator_guidance_is_not_sent_to_members(): void
    {
        config(['freegle.mail.enabled_types' => 'Admin']);
        Mail::fake();

        $group = $this->createTestGroup();
        $user = $this->createTestUser(['lastaccess' => now()]);
        $this->createMembership($user, $group);

        $guidance = 'GUIDANCE-FOR-MODS-ONLY adapt this for your area';
        $adminId = $this->createAdmin($group, ['modguidance' => $guidance]);

        $this->artisan('mail:admin:send', ['--id' => $adminId])->assertSuccessful();

        $checked = false;
        Mail::assertSent(AdminMail::class, function (AdminMail $mail) use ($guidance, &$checked) {
            $html = $mail->render();
            $text = view('emails.text.admin.admin', $mail->buildViewData())->render();

            $this->assertStringContainsString('This is a test admin message.', $html);
            $this->assertStringNotContainsString($guidance, $html);
            $this->assertStringNotContainsString($guidance, $text);
            $this->assertStringNotContainsString($guidance, $mail->adminText);
            $checked = true;

            return true;
        });
        $this->assertTrue($checked);

        // Sending must not touch the guidance column.
        $this->assertEquals($guidance, DB::table('admins')->where('id', $adminId)->value('modguidance'));
    }
}
