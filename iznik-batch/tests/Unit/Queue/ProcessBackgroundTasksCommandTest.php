<?php

namespace Tests\Unit\Queue;

use App\Console\Commands\Queue\ProcessBackgroundTasksCommand;
use App\Mail\Admin\AdminMail;
use App\Mail\Chat\ChatSpamReportMail;
use App\Mail\Donation\DonateExternalMail;
use App\Mail\Newsfeed\ChitchatReportMail;
use App\Mail\Session\ForgotPasswordMail;
use App\Mail\Session\LoginLinkMail;
use App\Mail\Session\MergeOfferMail;
use App\Mail\Session\UnsubscribeConfirmMail;
use App\Mail\Session\VerifyEmailMail;
use App\Mail\Chat\ChatNotification;
use App\Mail\Message\ModStdMessageMail;
use App\Models\ChatRoom;
use App\Models\Membership;
use App\Models\MessageGroup;
use App\Models\User;
use App\Services\ChatNotificationService;
use App\Services\BlockedKeywordBackfillService;
use App\Services\ContentCheckService;
use App\Services\PushNotificationService;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Facades\Mail;
use Tests\TestCase;

class ProcessBackgroundTasksCommandTest extends TestCase
{
    protected function setUp(): void
    {
        parent::setUp();

        // background_tasks is created by migration 2026_02_09_120000_create_background_tasks_table;
        // it is not created here. A CREATE TABLE run after parent::setUp() is DDL, which MySQL
        // implicitly commits - that silently ends DatabaseTransactions' rollback-able transaction
        // for the rest of the test, so every write this class makes would otherwise leak into
        // later tests (in this class and beyond) uncommitted-turned-committed. See the same note
        // in ProcessBackgroundTasksCommandLockdownTest, whose setUp/tearDown this mirrors.
        DB::table('background_tasks')->delete();
    }

    protected function tearDown(): void
    {
        // delete(), not truncate(): TRUNCATE is DDL and MySQL implicitly commits on DDL, which
        // would end DatabaseTransactions' transaction before parent::tearDown() rolls it back.
        DB::table('background_tasks')->delete();
        parent::tearDown();
    }

    public function test_processes_push_notify_group_mods_task(): void
    {
        $group = $this->createTestGroup();
        $mod = $this->createTestUser();
        $this->createMembership($mod, $group, ['role' => Membership::ROLE_OWNER]);

        // Insert a task simulating what Go would insert.
        DB::table('background_tasks')->insert([
            'task_type' => 'push_notify_group_mods',
            'data' => json_encode(['group_id' => $group->id]),
            'created_at' => now(),
        ]);

        // Mock the push service - Firebase won't be configured in test.
        $mockPush = $this->mock(PushNotificationService::class);
        $mockPush->shouldReceive('notifyGroupMods')
            ->once()
            ->with($group->id)
            ->andReturn(1);

        $this->artisan('queue:background-tasks', [
            '--max-iterations' => 1,
            '--sleep' => 0,
        ])->assertSuccessful();

        // Flush the spool so Mail::fake intercepts the actual SMTP send.
        $this->artisan('mail:spool:process')->assertSuccessful();

        // Verify task was marked as processed.
        $task = DB::table('background_tasks')->first();
        $this->assertNotNull($task->processed_at);
        $this->assertNull($task->failed_at);
        $this->assertEquals(1, $task->attempts);
    }

    public function test_processes_push_notify_chat_message_task(): void
    {
        // Insert a task simulating what ChatProcessService enqueues after
        // a chat message passes spam/review/ban checks.
        DB::table('background_tasks')->insert([
            'task_type' => 'push_notify_chat_message',
            'data' => json_encode(['message_id' => 12345]),
            'created_at' => now(),
        ]);

        $mockPush = $this->mock(PushNotificationService::class);
        $mockPush->shouldReceive('notifyChatMessage')
            ->once()
            ->with(12345)
            ->andReturn(2);

        $this->artisan('queue:background-tasks', [
            '--max-iterations' => 1,
            '--sleep' => 0,
        ])->assertSuccessful();

        // Flush the spool so Mail::fake intercepts the actual SMTP send.
        $this->artisan('mail:spool:process')->assertSuccessful();

        $task = DB::table('background_tasks')->first();
        $this->assertNotNull($task->processed_at);
        $this->assertNull($task->failed_at);
        $this->assertEquals(1, $task->attempts);
    }

    public function test_push_notify_chat_message_without_message_id_fails(): void
    {
        DB::table('background_tasks')->insert([
            'task_type' => 'push_notify_chat_message',
            'data' => json_encode([]),  // missing message_id
            'created_at' => now(),
        ]);

        $this->mock(PushNotificationService::class);

        $this->artisan('queue:background-tasks', [
            '--max-iterations' => 1,
            '--sleep' => 0,
        ])->assertSuccessful();

        // Flush the spool so Mail::fake intercepts the actual SMTP send.
        $this->artisan('mail:spool:process')->assertSuccessful();

        // Bad task should be marked failed after MAX_ATTEMPTS=3 but not crash the worker.
        $task = DB::table('background_tasks')->first();
        $this->assertGreaterThanOrEqual(1, $task->attempts);
        $this->assertNull($task->processed_at);
        $this->assertStringContainsString('message_id', $task->error_message);
    }

    public function test_processes_email_admin_test_task(): void
    {
        Mail::fake();

        $mod = $this->createTestUser(['fullname' => 'Sam <b>Mod</b>']);
        $group = $this->createTestGroup();

        DB::table('background_tasks')->insert([
            'task_type' => 'email_admin_test',
            'data' => json_encode([
                'user_id' => $mod->id,
                'email' => 'tester@example.com',
                'groupid' => $group->id,
                'subject' => 'Spring news',
                'text' => 'Hello $membername',
                'mjml' => '<mj-section><mj-column><mj-text>Hi $membername</mj-text></mj-column></mj-section>',
                'ctatext' => '',
                'ctalink' => '',
                'essential' => true,
                'template' => '',
            ]),
            'created_at' => now(),
        ]);

        $this->mock(PushNotificationService::class);

        $this->artisan('queue:background-tasks', [
            '--max-iterations' => 1,
            '--sleep' => 0,
        ])->assertSuccessful();

        $this->artisan('mail:spool:process')->assertSuccessful();

        Mail::assertSent(AdminMail::class, function (AdminMail $mail) use ($group) {
            return $mail->hasTo('tester@example.com')
                && $mail->testRecipient === 'tester@example.com'
                && $mail->adminText === 'Hello Sam <b>Mod</b>'
                // Filled into markup, the name is escaped rather than becoming a tag.
                && str_contains($mail->adminMjml, 'Hi Sam &lt;b&gt;Mod&lt;/b&gt;')
                && $mail->groupName === ($group->namefull ?: $group->nameshort);
        });

        $task = DB::table('background_tasks')->first();
        $this->assertNotNull($task->processed_at);
        $this->assertNull($task->failed_at);
    }

    public function test_email_admin_test_without_volunteer_credits_lists_no_volunteers(): void
    {
        Mail::fake();

        $mod = $this->createTestUser(['fullname' => 'Jane Smith', 'lastaccess' => now()]);
        $group = $this->createTestGroup();
        $this->createMembership($mod, $group, ['role' => Membership::ROLE_MODERATOR]);

        DB::table('background_tasks')->insert([
            'task_type' => 'email_admin_test',
            'data' => json_encode([
                'user_id' => $mod->id,
                'email' => 'tester@example.com',
                'groupid' => $group->id,
                'subject' => 'A message from a partner',
                'text' => 'Hello',
                'volunteercredits' => false,
            ]),
            'created_at' => now(),
        ]);

        $this->mock(PushNotificationService::class);
        $this->artisan('queue:background-tasks', ['--max-iterations' => 1, '--sleep' => 0])->assertSuccessful();
        $this->artisan('mail:spool:process')->assertSuccessful();

        Mail::assertSent(AdminMail::class, fn (AdminMail $mail) => $mail->hasTo('tester@example.com')
            && $mail->volunteers === []
            && $mail->groupName === ($group->namefull ?: $group->nameshort));
    }

    public function test_email_admin_test_requires_an_address(): void
    {
        Mail::fake();
        $mod = $this->createTestUser();

        DB::table('background_tasks')->insert([
            'task_type' => 'email_admin_test',
            'data' => json_encode(['user_id' => $mod->id, 'subject' => 'S', 'text' => 'T']),
            'created_at' => now(),
        ]);

        $this->mock(PushNotificationService::class);
        $this->artisan('queue:background-tasks', ['--max-iterations' => 1, '--sleep' => 0])->assertSuccessful();
        $this->artisan('mail:spool:process')->assertSuccessful();

        Mail::assertNotSent(AdminMail::class);
        $this->assertStringContainsString('requires email', DB::table('background_tasks')->first()->error_message);
    }

    public function test_processes_email_chitchat_report_task(): void
    {
        Mail::fake();

        DB::table('background_tasks')->insert([
            'task_type' => 'email_chitchat_report',
            'data' => json_encode([
                'user_id' => 12345,
                'user_name' => 'Test Reporter',
                'user_email' => 'reporter@test.com',
                'newsfeed_id' => 67890,
                'reason' => 'Inappropriate content',
            ]),
            'created_at' => now(),
        ]);

        // Mock push service (not needed for this test but required by command).
        $this->mock(PushNotificationService::class);

        $this->artisan('queue:background-tasks', [
            '--max-iterations' => 1,
            '--sleep' => 0,
        ])->assertSuccessful();

        // Flush the spool so Mail::fake intercepts the actual SMTP send.
        $this->artisan('mail:spool:process')->assertSuccessful();

        // Verify email was sent.
        Mail::assertSent(ChitchatReportMail::class, function (ChitchatReportMail $mail) {
            return $mail->reporterName === 'Test Reporter'
                && $mail->reporterId === 12345
                && $mail->reporterEmail === 'reporter@test.com'
                && $mail->newsfeedId === 67890
                && $mail->reason === 'Inappropriate content';
        });

        // Verify task was marked as processed.
        $task = DB::table('background_tasks')->first();
        $this->assertNotNull($task->processed_at);
    }

    public function test_email_chitchat_report_falls_back_when_user_name_blank(): void
    {
        // Users without a fullname (or whose fullname is blank) used to fail
        // the report with "email_chitchat_report requires user_name". The report
        // should still send — id + email identify the reporter; the name is cosmetic.
        Mail::fake();

        DB::table('background_tasks')->insert([
            'task_type' => 'email_chitchat_report',
            'data' => json_encode([
                'user_id' => 42076407,
                'user_name' => '',
                'user_email' => 'mail@mattbloomfield.co.uk',
                'newsfeed_id' => 604243,
                'reason' => 'This is a bot or AI post.',
            ]),
            'created_at' => now(),
        ]);

        $this->mock(PushNotificationService::class);

        $this->artisan('queue:background-tasks', [
            '--max-iterations' => 1,
            '--sleep' => 0,
        ])->assertSuccessful();

        // Flush the spool so Mail::fake intercepts the actual SMTP send.
        $this->artisan('mail:spool:process')->assertSuccessful();

        Mail::assertSent(ChitchatReportMail::class, function (ChitchatReportMail $mail) {
            return $mail->reporterName === 'A Freegle user'
                && $mail->reporterId === 42076407
                && $mail->reporterEmail === 'mail@mattbloomfield.co.uk';
        });

        $task = DB::table('background_tasks')->first();
        $this->assertNotNull($task->processed_at);
        $this->assertNull($task->failed_at);
    }

    public function test_email_chitchat_report_sends_without_user_email(): void
    {
        // Regression: reporter with no preferred=1 email queues an empty user_email.
        // The consumer must still send the report — user_id identifies the reporter.
        Mail::fake();

        DB::table('background_tasks')->insert([
            'task_type' => 'email_chitchat_report',
            'data' => json_encode([
                'user_id' => 99001,
                'user_name' => 'No-Email Reporter',
                'user_email' => '',
                'newsfeed_id' => 88001,
                'reason' => 'Spam',
            ]),
            'created_at' => now(),
        ]);

        $this->mock(PushNotificationService::class);

        $this->artisan('queue:background-tasks', [
            '--max-iterations' => 1,
            '--sleep' => 0,
        ])->assertSuccessful();

        // Flush the spool so Mail::fake intercepts the actual SMTP send.
        $this->artisan('mail:spool:process')->assertSuccessful();

        Mail::assertSent(ChitchatReportMail::class, function (ChitchatReportMail $mail) {
            return $mail->reporterId === 99001
                && $mail->newsfeedId === 88001
                && $mail->reporterEmail === '';
        });

        $task = DB::table('background_tasks')->first();
        $this->assertNotNull($task->processed_at);
        $this->assertNull($task->failed_at);
    }

    public function test_skips_already_processed_tasks(): void
    {
        DB::table('background_tasks')->insert([
            'task_type' => 'push_notify_group_mods',
            'data' => json_encode(['group_id' => 1]),
            'created_at' => now(),
            'processed_at' => now(),  // Already processed.
        ]);

        $mockPush = $this->mock(PushNotificationService::class);
        $mockPush->shouldNotReceive('notifyGroupMods');

        $this->artisan('queue:background-tasks', [
            '--max-iterations' => 1,
            '--sleep' => 0,
        ])->assertSuccessful();

        // Flush the spool so Mail::fake intercepts the actual SMTP send.
        $this->artisan('mail:spool:process')->assertSuccessful();
    }

    public function test_marks_failed_after_max_attempts(): void
    {
        DB::table('background_tasks')->insert([
            'task_type' => 'unknown_task_type',
            'data' => json_encode(['test' => TRUE]),
            'created_at' => now(),
            'attempts' => 2,  // Already tried twice.
        ]);

        $this->mock(PushNotificationService::class);

        $this->artisan('queue:background-tasks', [
            '--max-iterations' => 1,
            '--sleep' => 0,
        ])->assertSuccessful();

        // Flush the spool so Mail::fake intercepts the actual SMTP send.
        $this->artisan('mail:spool:process')->assertSuccessful();

        // Should be marked as permanently failed.
        $task = DB::table('background_tasks')->first();
        $this->assertNotNull($task->failed_at);
        $this->assertNotNull($task->error_message);
        $this->assertStringContains('Unknown task type', $task->error_message);
    }

    public function test_handles_missing_required_fields(): void
    {
        // Email report with missing required fields.
        DB::table('background_tasks')->insert([
            'task_type' => 'email_chitchat_report',
            'data' => json_encode(['user_id' => 123]),  // Missing user_name, user_email, etc.
            'created_at' => now(),
        ]);

        $this->mock(PushNotificationService::class);

        $this->artisan('queue:background-tasks', [
            '--max-iterations' => 1,
            '--sleep' => 0,
        ])->assertSuccessful();

        // Flush the spool so Mail::fake intercepts the actual SMTP send.
        $this->artisan('mail:spool:process')->assertSuccessful();

        // Should have recorded the error but not permanently failed yet (attempts < 3).
        $task = DB::table('background_tasks')->first();
        $this->assertNull($task->processed_at);
        $this->assertNotNull($task->error_message);
        $this->assertEquals(1, $task->attempts);
    }

    public function test_processes_multiple_tasks_in_order(): void
    {
        Mail::fake();

        $group = $this->createTestGroup();

        // Insert tasks in order.
        DB::table('background_tasks')->insert([
            'task_type' => 'push_notify_group_mods',
            'data' => json_encode(['group_id' => $group->id]),
            'created_at' => now()->subSeconds(2),
        ]);

        DB::table('background_tasks')->insert([
            'task_type' => 'email_chitchat_report',
            'data' => json_encode([
                'user_id' => 1,
                'user_name' => 'Reporter',
                'user_email' => 'test@test.com',
                'newsfeed_id' => 100,
                'reason' => 'Test reason',
            ]),
            'created_at' => now(),
        ]);

        $mockPush = $this->mock(PushNotificationService::class);
        $mockPush->shouldReceive('notifyGroupMods')
            ->once()
            ->with($group->id)
            ->andReturn(0);

        $this->artisan('queue:background-tasks', [
            '--max-iterations' => 1,
            '--sleep' => 0,
        ])->assertSuccessful();

        // Flush the spool so Mail::fake intercepts the actual SMTP send.
        $this->artisan('mail:spool:process')->assertSuccessful();

        // Both should be processed.
        $tasks = DB::table('background_tasks')->get();
        $this->assertCount(2, $tasks);
        foreach ($tasks as $task) {
            $this->assertNotNull($task->processed_at);
        }
    }

    public function test_processes_email_donate_external_task(): void
    {
        Mail::fake();

        DB::table('background_tasks')->insert([
            'task_type' => 'email_donate_external',
            'data' => json_encode([
                'user_id' => 54321,
                'user_name' => 'Generous Donor',
                'user_email' => 'donor@test.com',
                'amount' => 25.50,
            ]),
            'created_at' => now(),
        ]);

        $this->mock(PushNotificationService::class);

        $this->artisan('queue:background-tasks', [
            '--max-iterations' => 1,
            '--sleep' => 0,
        ])->assertSuccessful();

        // Flush the spool so Mail::fake intercepts the actual SMTP send.
        $this->artisan('mail:spool:process')->assertSuccessful();

        // Verify email was sent with correct data and defaults to external source.
        Mail::assertSent(DonateExternalMail::class, function (DonateExternalMail $mail) {
            return $mail->userName === 'Generous Donor'
                && $mail->userId === 54321
                && $mail->userEmail === 'donor@test.com'
                && $mail->amount === 25.50
                && $mail->source === DonateExternalMail::SOURCE_EXTERNAL;
        });

        // Verify task was marked as processed.
        $task = DB::table('background_tasks')->first();
        $this->assertNotNull($task->processed_at);
    }

    public function test_processes_email_donate_paypal_task(): void
    {
        Mail::fake();

        DB::table('background_tasks')->insert([
            'task_type' => 'email_donate_external',
            'data' => json_encode([
                'user_id' => 111,
                'user_name' => 'PayPal Donor',
                'user_email' => 'paypal@test.com',
                'amount' => 30.00,
                'source' => 'paypal',
            ]),
            'created_at' => now(),
        ]);

        $this->mock(PushNotificationService::class);

        $this->artisan('queue:background-tasks', [
            '--max-iterations' => 1,
            '--sleep' => 0,
        ])->assertSuccessful();

        // Flush the spool so Mail::fake intercepts the actual SMTP send.
        $this->artisan('mail:spool:process')->assertSuccessful();

        Mail::assertSent(DonateExternalMail::class, function (DonateExternalMail $mail) {
            return $mail->source === DonateExternalMail::SOURCE_PAYPAL
                && $mail->getChannelPhrase() === 'PayPal Donate'
                && str_contains($mail->envelope()->subject, 'via PayPal Donate');
        });
    }

    public function test_processes_email_donate_stripe_task(): void
    {
        Mail::fake();

        DB::table('background_tasks')->insert([
            'task_type' => 'email_donate_external',
            'data' => json_encode([
                'user_id' => 222,
                'user_name' => 'Stripe Donor',
                'user_email' => 'stripe@test.com',
                'amount' => 40.00,
                'source' => 'stripe',
            ]),
            'created_at' => now(),
        ]);

        $this->mock(PushNotificationService::class);

        $this->artisan('queue:background-tasks', [
            '--max-iterations' => 1,
            '--sleep' => 0,
        ])->assertSuccessful();

        // Flush the spool so Mail::fake intercepts the actual SMTP send.
        $this->artisan('mail:spool:process')->assertSuccessful();

        Mail::assertSent(DonateExternalMail::class, function (DonateExternalMail $mail) {
            return $mail->source === DonateExternalMail::SOURCE_STRIPE
                && $mail->getChannelPhrase() === 'Stripe'
                && str_contains($mail->envelope()->subject, 'via Stripe');
        });
    }

    public function test_email_donate_external_fails_with_missing_fields(): void
    {
        DB::table('background_tasks')->insert([
            'task_type' => 'email_donate_external',
            'data' => json_encode(['user_id' => 123]),  // Missing user_name, user_email, amount.
            'created_at' => now(),
        ]);

        $this->mock(PushNotificationService::class);

        $this->artisan('queue:background-tasks', [
            '--max-iterations' => 1,
            '--sleep' => 0,
        ])->assertSuccessful();

        // Flush the spool so Mail::fake intercepts the actual SMTP send.
        $this->artisan('mail:spool:process')->assertSuccessful();

        // Should have recorded the error.
        $task = DB::table('background_tasks')->first();
        $this->assertNull($task->processed_at);
        $this->assertNotNull($task->error_message);
        $this->assertStringContains('email_donate_external requires', $task->error_message);
    }

    public function test_processes_email_forgot_password_task(): void
    {
        Mail::fake();

        DB::table('background_tasks')->insert([
            'task_type' => 'email_forgot_password',
            'data' => json_encode([
                'user_id' => 11111,
                'email' => 'forgetful@test.com',
                'reset_url' => 'https://www.ilovefreegle.org/settings?u=11111&k=abc123&src=forgotpass',
            ]),
            'created_at' => now(),
        ]);

        $this->mock(PushNotificationService::class);

        $this->artisan('queue:background-tasks', [
            '--max-iterations' => 1,
            '--sleep' => 0,
        ])->assertSuccessful();

        // Flush the spool so Mail::fake intercepts the actual SMTP send.
        $this->artisan('mail:spool:process')->assertSuccessful();

        // Verify email was sent with correct data.
        Mail::assertSent(ForgotPasswordMail::class, function (ForgotPasswordMail $mail) {
            return $mail->userId === 11111
                && $mail->email === 'forgetful@test.com'
                && $mail->resetUrl === 'https://www.ilovefreegle.org/settings?u=11111&k=abc123&src=forgotpass';
        });

        // Verify task was marked as processed.
        $task = DB::table('background_tasks')->first();
        $this->assertNotNull($task->processed_at);
    }

    public function test_forgot_password_sends_sign_in_link_when_passwordless(): void
    {
        Mail::fake();
        config([
            'freegle.auth.passwordless' => true,
            'freegle.auth.login_link_path' => '/',
            'freegle.sites.user' => 'https://www.example.org',
        ]);

        DB::table('background_tasks')->insert([
            'task_type' => 'email_forgot_password',
            'data' => json_encode([
                'user_id' => 11111,
                'email' => 'forgetful@test.com',
                // The host the API baked in is deliberately NOT the configured site.
                'reset_url' => 'http://localhost:4001/settings?u=11111&k=abc%2B123&src=forgotpass',
            ]),
            'created_at' => now(),
        ]);

        $this->mock(PushNotificationService::class);

        $this->artisan('queue:background-tasks', [
            '--max-iterations' => 1,
            '--sleep' => 0,
        ])->assertSuccessful();

        $this->artisan('mail:spool:process')->assertSuccessful();

        Mail::assertNotSent(ForgotPasswordMail::class);
        Mail::assertSent(LoginLinkMail::class, function (LoginLinkMail $mail) {
            return $mail->userId === 11111
                && $mail->email === 'forgetful@test.com'
                // Same u/k credentials, on the configured site and sign-in path.
                && $mail->loginUrl === 'https://www.example.org/?u=11111&k=abc%2B123';
        });

        $task = DB::table('background_tasks')->first();
        $this->assertNotNull($task->processed_at);

        config(['freegle.auth.passwordless' => false]);
    }

    public function test_sign_in_link_honours_a_custom_landing_path(): void
    {
        config([
            'freegle.auth.login_link_path' => 'signin',
            'freegle.sites.user' => 'https://www.example.org/',
        ]);

        $command = new \App\Console\Commands\Queue\ProcessBackgroundTasksCommand();
        $method = new \ReflectionMethod($command, 'signInLinkFromResetUrl');
        $method->setAccessible(true);

        $this->assertSame(
            'https://www.example.org/signin?u=42&k=key',
            $method->invoke($command, 'https://www.ilovefreegle.org/settings?u=42&k=key&src=forgotpass')
        );
    }

    public function test_forgot_password_task_without_a_link_gets_one_made_when_sent(): void
    {
        Mail::fake();
        config(['freegle.sites.user' => 'https://www.example.org']);
        $user = $this->createTestUser();
        $key = app(\App\Services\LoginLinkService::class)->getOrCreateKey($user->id);

        DB::table('background_tasks')->insert([
            'task_type' => 'email_forgot_password',
            'data' => json_encode(['user_id' => $user->id, 'email' => 'forgetful@example.com']),
            'created_at' => now(),
        ]);

        $this->mock(PushNotificationService::class);
        $this->artisan('queue:background-tasks', ['--max-iterations' => 1, '--sleep' => 0])->assertSuccessful();
        $this->artisan('mail:spool:process')->assertSuccessful();

        Mail::assertSent(ForgotPasswordMail::class, fn (ForgotPasswordMail $mail) => $mail->email === 'forgetful@example.com'
            && $mail->resetUrl === "https://www.example.org/settings?u={$user->id}&k={$key}&src=forgotpass");
        $this->assertNotNull(DB::table('background_tasks')->first()->processed_at);
    }

    public function test_unsubscribe_task_without_a_link_gets_one_made_when_sent(): void
    {
        Mail::fake();
        config(['freegle.sites.user' => 'https://www.example.org']);
        $user = $this->createTestUser();

        DB::table('background_tasks')->insert([
            'task_type' => 'email_unsubscribe',
            'data' => json_encode(['user_id' => $user->id, 'email' => 'leaving@example.com']),
            'created_at' => now(),
        ]);

        $this->mock(PushNotificationService::class);
        $this->artisan('queue:background-tasks', ['--max-iterations' => 1, '--sleep' => 0])->assertSuccessful();
        $this->artisan('mail:spool:process')->assertSuccessful();

        $key = DB::table('users_logins')->where('userid', $user->id)->where('type', 'Link')->value('credentials');
        $this->assertNotEmpty($key);
        Mail::assertSent(UnsubscribeConfirmMail::class, fn (UnsubscribeConfirmMail $mail) => $mail->email === 'leaving@example.com'
            && $mail->unsubUrl === "https://www.example.org/unsubscribe/{$user->id}?u={$user->id}&k={$key}&confirm=1");
    }

    public function test_a_queued_login_link_is_removed_once_the_task_is_done_or_has_failed_for_good(): void
    {
        Mail::fake();
        DB::table('background_tasks')->insert([
            ['task_type' => 'email_unsubscribe', 'attempts' => 0, 'created_at' => now(), 'data' => json_encode([
                'user_id' => 22222, 'email' => 'leaving@example.com',
                'unsub_url' => 'https://www.ilovefreegle.org/unsubscribe/22222?u=22222&k=def456&confirm=1'])],
            // No email, so this one fails; on its last attempt it fails for good.
            ['task_type' => 'email_forgot_password', 'attempts' => 2, 'created_at' => now(), 'data' => json_encode([
                'user_id' => 11111, 'reset_url' => 'https://www.ilovefreegle.org/settings?u=11111&k=abc123&src=forgotpass'])],
            // Fails, but will be tried again, so it keeps what it needs.
            ['task_type' => 'email_forgot_password', 'attempts' => 0, 'created_at' => now(), 'data' => json_encode([
                'user_id' => 11112, 'reset_url' => 'https://www.ilovefreegle.org/settings?u=11112&k=ghi789&src=forgotpass'])],
        ]);

        $this->mock(PushNotificationService::class);
        $this->artisan('queue:background-tasks', ['--max-iterations' => 1, '--sleep' => 0])->assertSuccessful();

        $tasks = DB::table('background_tasks')->orderBy('id')->get();
        $this->assertNotNull($tasks[0]->processed_at);
        $this->assertEquals(['user_id' => 22222, 'email' => 'leaving@example.com'], json_decode($tasks[0]->data, true));
        $this->assertNotNull($tasks[1]->failed_at);
        $this->assertSame(['user_id' => 11111], json_decode($tasks[1]->data, true));
        $this->assertNull($tasks[2]->failed_at);
        $this->assertStringContainsString('ghi789', $tasks[2]->data);
    }

    public function test_processes_email_unsubscribe_task(): void
    {
        Mail::fake();

        DB::table('background_tasks')->insert([
            'task_type' => 'email_unsubscribe',
            'data' => json_encode([
                'user_id' => 22222,
                'email' => 'leaving@test.com',
                'unsub_url' => 'https://www.ilovefreegle.org/unsubscribe/22222?u=22222&k=def456&confirm=1',
            ]),
            'created_at' => now(),
        ]);

        $this->mock(PushNotificationService::class);

        $this->artisan('queue:background-tasks', [
            '--max-iterations' => 1,
            '--sleep' => 0,
        ])->assertSuccessful();

        // Flush the spool so Mail::fake intercepts the actual SMTP send.
        $this->artisan('mail:spool:process')->assertSuccessful();

        // Verify email was sent with correct data.
        Mail::assertSent(UnsubscribeConfirmMail::class, function (UnsubscribeConfirmMail $mail) {
            return $mail->userId === 22222
                && $mail->email === 'leaving@test.com'
                && $mail->unsubUrl === 'https://www.ilovefreegle.org/unsubscribe/22222?u=22222&k=def456&confirm=1';
        });

        // Verify task was marked as processed.
        $task = DB::table('background_tasks')->first();
        $this->assertNotNull($task->processed_at);
    }

    public function test_exits_after_max_iterations(): void
    {
        $this->mock(PushNotificationService::class);

        $this->artisan('queue:background-tasks', [
            '--max-iterations' => 3,
            '--sleep' => 0,
        ])->assertSuccessful();

        // Flush the spool so Mail::fake intercepts the actual SMTP send.
        $this->artisan('mail:spool:process')->assertSuccessful();

        // Command should have exited cleanly after 3 iterations.
    }

    public function test_mod_stdmsg_reject_sends_email_from_group_volunteers(): void
    {
        Mail::fake();

        $group = $this->createTestGroup();
        $poster = $this->createTestUser();
        $posterEmail = $this->createTestUserEmail($poster, ['preferred' => 1]);
        $mod = $this->createTestUser(['fullname' => 'Wendy Moderator']);

        $msgId = DB::table('messages')->insertGetId([
            'fromuser' => $poster->id,
            'subject' => 'WANTED: Something (Test AB1)',
            'date' => now(),
        ]);
        DB::table('messages_groups')->insert([
            'msgid' => $msgId,
            'groupid' => $group->id,
            'collection' => 'Rejected',
        ]);

        DB::table('background_tasks')->insert([
            'task_type' => 'email_message_rejected',
            'data' => json_encode([
                'msgid' => $msgId,
                'byuser' => $mod->id,
                'groupid' => $group->id,
                'subject' => 'MODERATOR MESSAGE -: WANTED: Something (Test AB1)',
                'body' => 'Dear member, please repost with more detail.',
                'stdmsgid' => 0,
            ]),
            'created_at' => now(),
        ]);

        $mockPush = $this->mock(PushNotificationService::class);
        $mockPush->shouldReceive('notifyGroupMods')
            ->once()
            ->with($group->id)
            ->andReturn(0);

        $this->artisan('queue:background-tasks', [
            '--max-iterations' => 1,
            '--sleep' => 0,
        ])->assertSuccessful();

        // Flush the spool so Mail::fake intercepts the actual SMTP send.
        $this->artisan('mail:spool:process')->assertSuccessful();

        // Verify email was sent with correct from address and content.
        Mail::assertSent(ModStdMessageMail::class, function (ModStdMessageMail $mail) use ($group, $mod) {
            $this->assertEquals('Wendy Moderator', $mail->modName);
            $this->assertEquals($group->nameshort, $mail->groupNameShort);
            $this->assertEquals('MODERATOR MESSAGE -: WANTED: Something (Test AB1)', $mail->stdSubject);
            $this->assertEquals('Dear member, please repost with more detail.', $mail->stdBody);
            return TRUE;
        });

        // Verify log entry was created.
        $log = DB::table('logs')
            ->where('msgid', $msgId)
            ->where('type', 'Message')
            ->where('subtype', 'Rejected')
            ->first();
        $this->assertNotNull($log, 'Rejected log entry should be created');
        $this->assertEquals($mod->id, $log->byuser);

        $task = DB::table('background_tasks')->first();
        $this->assertNotNull($task->processed_at);
    }

    public function test_mod_stdmsg_approve_without_content_skips_email(): void
    {
        Mail::fake();

        $group = $this->createTestGroup();
        $poster = $this->createTestUser();
        $mod = $this->createTestUser();

        $msgId = DB::table('messages')->insertGetId([
            'fromuser' => $poster->id,
            'subject' => 'OFFER: Test item',
            'date' => now(),
        ]);
        DB::table('messages_groups')->insert([
            'msgid' => $msgId,
            'groupid' => $group->id,
            'collection' => 'Approved',
        ]);

        DB::table('background_tasks')->insert([
            'task_type' => 'email_message_approved',
            'data' => json_encode([
                'msgid' => $msgId,
                'byuser' => $mod->id,
                'groupid' => $group->id,
                'subject' => '',
                'body' => '',
            ]),
            'created_at' => now(),
        ]);

        $mockPush = $this->mock(PushNotificationService::class);
        $mockPush->shouldReceive('notifyGroupMods')
            ->once()
            ->with($group->id)
            ->andReturn(0);

        $this->artisan('queue:background-tasks', [
            '--max-iterations' => 1,
            '--sleep' => 0,
        ])->assertSuccessful();

        // Flush the spool so Mail::fake intercepts the actual SMTP send.
        $this->artisan('mail:spool:process')->assertSuccessful();

        // No email should be sent for empty stdmsg.
        Mail::assertNothingSent();

        // But the log entry should always be created (even without email content).
        $log = DB::table('logs')
            ->where('msgid', $msgId)
            ->where('type', 'Message')
            ->where('subtype', 'Approved')
            ->first();
        $this->assertNotNull($log, 'Approved log entry should be created even without email content');

        // And the task should be marked as processed (not failed).
        $task = DB::table('background_tasks')->first();
        $this->assertNotNull($task->processed_at);
    }

    public function test_mod_stdmsg_falls_back_to_messages_groups_for_groupid(): void
    {
        Mail::fake();

        $group = $this->createTestGroup();
        $poster = $this->createTestUser();
        $posterEmail = $this->createTestUserEmail($poster, ['preferred' => 1]);
        $mod = $this->createTestUser(['fullname' => 'Test Mod']);

        $msgId = DB::table('messages')->insertGetId([
            'fromuser' => $poster->id,
            'subject' => 'WANTED: Widget',
            'date' => now(),
        ]);
        DB::table('messages_groups')->insert([
            'msgid' => $msgId,
            'groupid' => $group->id,
            'collection' => 'Approved',
        ]);

        // Queue task WITHOUT groupid (old Go API format).
        DB::table('background_tasks')->insert([
            'task_type' => 'email_message_reply',
            'data' => json_encode([
                'msgid' => $msgId,
                'byuser' => $mod->id,
                'subject' => 'Re: WANTED: Widget',
                'body' => 'Thanks for posting!',
            ]),
            'created_at' => now(),
        ]);

        $mockPush = $this->mock(PushNotificationService::class);
        $mockPush->shouldReceive('notifyGroupMods')
            ->once()
            ->with($group->id)
            ->andReturn(0);

        $this->artisan('queue:background-tasks', [
            '--max-iterations' => 1,
            '--sleep' => 0,
        ])->assertSuccessful();

        // Flush the spool so Mail::fake intercepts the actual SMTP send.
        $this->artisan('mail:spool:process')->assertSuccessful();

        Mail::assertSent(ModStdMessageMail::class, function (ModStdMessageMail $mail) use ($group) {
            $this->assertEquals($group->nameshort, $mail->groupNameShort);
            return TRUE;
        });

        // The "Replied" mod-log entry is now written synchronously by the Go handleReply
        // handler, NOT by the batch. The batch INSERT was unconditional and re-ran on task
        // retry, duplicating the log row (Discourse 9672/6). In this batch-only test the Go
        // handler did not run, so there must be NO Replied log row from the batch.
        $log = DB::table('logs')
            ->where('msgid', $msgId)
            ->where('type', 'Message')
            ->where('subtype', 'Replied')
            ->first();
        $this->assertNull($log, 'Batch must not create the Replied log (Go writes it synchronously)');

        $task = DB::table('background_tasks')->first();
        $this->assertNotNull($task->processed_at);
    }

    public function test_mod_stdmsg_creates_chat_room_and_message(): void
    {
        Mail::fake();

        $group = $this->createTestGroup();
        $poster = $this->createTestUser();
        $posterEmail = $this->createTestUserEmail($poster, ['preferred' => 1]);
        $mod = $this->createTestUser(['fullname' => 'Chat Mod']);

        $msgId = DB::table('messages')->insertGetId([
            'fromuser' => $poster->id,
            'subject' => 'OFFER: Chat test',
            'date' => now(),
        ]);
        DB::table('messages_groups')->insert([
            'msgid' => $msgId,
            'groupid' => $group->id,
            'collection' => 'Rejected',
        ]);

        DB::table('background_tasks')->insert([
            'task_type' => 'email_message_rejected',
            'data' => json_encode([
                'msgid' => $msgId,
                'byuser' => $mod->id,
                'groupid' => $group->id,
                'subject' => 'Rejection notice',
                'body' => 'Please repost.',
                'stdmsgid' => 0,
            ]),
            'created_at' => now(),
        ]);

        $mockPush = $this->mock(PushNotificationService::class);
        $mockPush->shouldReceive('notifyGroupMods')
            ->once()
            ->with($group->id)
            ->andReturn(0);

        $this->artisan('queue:background-tasks', [
            '--max-iterations' => 1,
            '--sleep' => 0,
        ])->assertSuccessful();

        // Flush the spool so Mail::fake intercepts the actual SMTP send.
        $this->artisan('mail:spool:process')->assertSuccessful();

        // Verify a User2Mod chat room was created.
        $chatRoom = DB::table('chat_rooms')
            ->where('user1', $poster->id)
            ->where('groupid', $group->id)
            ->where('chattype', 'User2Mod')
            ->first();
        $this->assertNotNull($chatRoom, 'User2Mod chat room should be created');

        // Verify a chat message was created.
        $chatMsg = DB::table('chat_messages')
            ->where('chatid', $chatRoom->id)
            ->where('userid', $mod->id)
            ->where('type', 'ModMail')
            ->first();
        $this->assertNotNull($chatMsg, 'ModMail chat message should be created');
        $this->assertEquals($msgId, $chatMsg->refmsgid);
        $this->assertStringContains('Rejection notice', $chatMsg->message);
        $this->assertStringContains('Please repost.', $chatMsg->message);
    }

    public function test_message_rejected_reopens_mods_previously_closed_chat(): void
    {
        // Regression (Discourse #9481/541, reporter Derek): a mod actions a member
        // via a User2Mod chat they had previously CLOSED. The modmail is delivered
        // and latestmessage is bumped, but the mod's roster stays 'Closed', so the
        // ModTools chats list (which filters status != 'Closed') hides it — while
        // the member still sees it. Sending the modmail must reopen the mod's
        // closed roster so the chat reappears for them.
        Mail::fake();

        $group = $this->createTestGroup();
        $poster = $this->createTestUser();
        $this->createTestUserEmail($poster, ['preferred' => 1]);
        $mod = $this->createTestUser(['fullname' => 'Closed Roster Mod']);

        $msgId = DB::table('messages')->insertGetId([
            'fromuser' => $poster->id,
            'subject' => 'WANTED: Something (Test ZZ1)',
            'date' => now(),
        ]);
        DB::table('messages_groups')->insert([
            'msgid' => $msgId,
            'groupid' => $group->id,
            'collection' => 'Rejected',
        ]);

        // Pre-existing User2Mod chat that the mod had previously CLOSED, with a
        // stale latestmessage (as in the real report, an old chat).
        $chatId = DB::table('chat_rooms')->insertGetId([
            'user1' => $poster->id,
            'chattype' => 'User2Mod',
            'groupid' => $group->id,
            'latestmessage' => now()->subDays(400),
        ]);
        DB::table('chat_roster')->insert([
            'chatid' => $chatId,
            'userid' => $mod->id,
            'status' => 'Closed',
            'date' => now()->subDays(400),
        ]);

        DB::table('background_tasks')->insert([
            'task_type' => 'email_message_rejected',
            'data' => json_encode([
                'msgid' => $msgId,
                'byuser' => $mod->id,
                'groupid' => $group->id,
                'subject' => 'Message not approved: WANTED: Something (Test ZZ1)',
                'body' => 'Please repost with more detail.',
                'stdmsgid' => 0,
            ]),
            'created_at' => now(),
        ]);

        $mockPush = $this->mock(PushNotificationService::class);
        $mockPush->shouldReceive('notifyGroupMods')
            ->once()
            ->with($group->id)
            ->andReturn(0);

        $this->artisan('queue:background-tasks', [
            '--max-iterations' => 1,
            '--sleep' => 0,
        ])->assertSuccessful();
        $this->artisan('mail:spool:process')->assertSuccessful();

        // The modmail must have gone into the pre-existing chat (not a new one).
        $chatMsg = DB::table('chat_messages')
            ->where('chatid', $chatId)
            ->where('userid', $mod->id)
            ->where('type', 'ModMail')
            ->first();
        $this->assertNotNull($chatMsg, 'ModMail should be added to the existing chat');

        // The mod's roster must no longer be 'Closed', so the chat reappears in
        // their ModTools chats list.
        $status = DB::table('chat_roster')
            ->where('chatid', $chatId)
            ->where('userid', $mod->id)
            ->value('status');
        $this->assertNotEquals('Closed', $status, "Mod's previously-closed roster should be reopened after sending modmail");
        $this->assertEquals('Offline', $status);
    }

    public function test_mod_stdmsg_to_member_reopens_mods_previously_closed_chat(): void
    {
        // Mirrors test_message_rejected_reopens_mods_previously_closed_chat but for the
        // email_mod_stdmsg (direct mod-to-member message) code path handled by
        // handleModStdMessageForMember — which also calls reopenClosedRosters().
        Mail::fake();

        $group = $this->createTestGroup();
        $member = $this->createTestUser();
        $this->createTestUserEmail($member, ['preferred' => 1]);
        $mod = $this->createTestUser(['fullname' => 'Closed Roster Mod 2']);

        // Pre-existing User2Mod chat that the mod had previously CLOSED.
        $chatId = DB::table('chat_rooms')->insertGetId([
            'user1' => $member->id,
            'chattype' => 'User2Mod',
            'groupid' => $group->id,
            'latestmessage' => now()->subDays(30),
        ]);
        DB::table('chat_roster')->insert([
            'chatid' => $chatId,
            'userid' => $mod->id,
            'status' => 'Closed',
            'date' => now()->subDays(30),
        ]);

        DB::table('background_tasks')->insert([
            'task_type' => 'email_mod_stdmsg',
            'data' => json_encode([
                'userid' => $member->id,
                'byuser' => $mod->id,
                'groupid' => $group->id,
                'subject' => 'A note from your moderator',
                'body' => 'Please read our group rules.',
                'stdmsgid' => 0,
            ]),
            'created_at' => now(),
        ]);

        $this->artisan('queue:background-tasks', [
            '--max-iterations' => 1,
            '--sleep' => 0,
        ])->assertSuccessful();
        $this->artisan('mail:spool:process')->assertSuccessful();

        // The modmail must have gone into the pre-existing chat (not a new one).
        $chatMsg = DB::table('chat_messages')
            ->where('chatid', $chatId)
            ->where('userid', $mod->id)
            ->where('type', 'ModMail')
            ->first();
        $this->assertNotNull($chatMsg, 'ModMail should be added to the existing User2Mod chat');

        // The mod's roster must no longer be 'Closed' so the chat reappears.
        $status = DB::table('chat_roster')
            ->where('chatid', $chatId)
            ->where('userid', $mod->id)
            ->value('status');
        $this->assertNotEquals('Closed', $status, "Mod's previously-closed roster should be reopened after sending mod stdmsg");
        $this->assertEquals('Offline', $status);
    }

    public function test_message_outcome_logs_and_notifies_interested_users(): void
    {
        $group = $this->createTestGroup();
        $poster = $this->createTestUser();
        $replier = $this->createTestUser();

        $msgId = DB::table('messages')->insertGetId([
            'fromuser' => $poster->id,
            'subject' => 'OFFER: Test item',
            'date' => now(),
        ]);
        DB::table('messages_groups')->insert([
            'msgid' => $msgId,
            'groupid' => $group->id,
            'collection' => 'Approved',
        ]);

        // Create a User2User chat room where the replier expressed interest.
        $chatRoomId = DB::table('chat_rooms')->insertGetId([
            'chattype' => 'User2User',
            'user1' => $poster->id,
            'user2' => $replier->id,
        ]);
        DB::table('chat_messages')->insert([
            'chatid' => $chatRoomId,
            'userid' => $replier->id,
            'message' => 'Is this still available?',
            'type' => 'Interested',
            'refmsgid' => $msgId,
            'date' => now(),
            'reviewrequired' => 0,
            'reviewrejected' => 0,
        ]);

        DB::table('background_tasks')->insert([
            'task_type' => 'message_outcome',
            'data' => json_encode([
                'msgid' => $msgId,
                'byuser' => $poster->id,
                'outcome' => 'Taken',
                'happiness' => 'Happy',
                'comment' => 'Great experience',
                'userid' => 0,
                'message' => 'Sorry, this has now been taken.',
            ]),
            'created_at' => now(),
        ]);

        $this->mock(PushNotificationService::class);

        $this->artisan('queue:background-tasks', [
            '--max-iterations' => 1,
            '--sleep' => 0,
        ])->assertSuccessful();

        // Flush the spool so Mail::fake intercepts the actual SMTP send.
        $this->artisan('mail:spool:process')->assertSuccessful();

        // Verify log entry was created.
        $log = DB::table('logs')
            ->where('msgid', $msgId)
            ->where('type', 'Message')
            ->where('subtype', 'Outcome')
            ->first();
        $this->assertNotNull($log, 'Outcome log entry should be created');
        $this->assertEquals($poster->id, $log->user);
        $this->assertEquals($group->id, $log->groupid);
        $this->assertStringContains('Taken', $log->text);

        // Verify the interested replier got a Completed chat message.
        $completedMsg = DB::table('chat_messages')
            ->where('chatid', $chatRoomId)
            ->where('type', 'Completed')
            ->first();
        $this->assertNotNull($completedMsg, 'Completed chat message should be created');
        $this->assertEquals($poster->id, $completedMsg->userid);
        $this->assertEquals($msgId, $completedMsg->refmsgid);
        $this->assertEquals('Sorry, this has now been taken.', $completedMsg->message);
        // The poster's words go through the same checks as any other chat message.
        $this->assertEquals(1, $completedMsg->processingrequired);
        $this->assertEquals(0, $completedMsg->processingsuccessful);

        $task = DB::table('background_tasks')->first();
        $this->assertNotNull($task->processed_at);
    }

    /**
     * An offer with one replier whose reply is waiting for their answer to the question Freegle asked, and a chat with
     * a second replier whose reply went through.
     *
     * @return array{0: int, 1: int, 2: int, 3: int, 4: int, 5: int} post, held chat, held reply, question, other chat, other reply
     */
    private function offerWithAHeldReply(array $prompt = []): array
    {
        $group = $this->createTestGroup();
        $poster = $this->createTestUser();
        $replier = $this->createTestUser();
        $other = $this->createTestUser();
        $freegle = $this->createTestUser();

        $msgId = DB::table('messages')->insertGetId(['fromuser' => $poster->id, 'subject' => 'OFFER: Armchair', 'date' => now()]);
        DB::table('messages_groups')->insert(['msgid' => $msgId, 'groupid' => $group->id, 'collection' => 'Approved']);

        $heldChat = DB::table('chat_rooms')->insertGetId(['chattype' => 'User2User', 'user1' => $poster->id, 'user2' => $replier->id]);
        $reply = DB::table('chat_messages')->insertGetId([
            'chatid' => $heldChat, 'userid' => $replier->id, 'message' => 'Is it still available?', 'type' => 'Interested',
            'refmsgid' => $msgId, 'date' => now(), 'reviewrequired' => 0, 'reviewrejected' => 0,
            'processingrequired' => 1, 'processingsuccessful' => 0,
        ]);
        $question = DB::table('chat_messages')->insertGetId([
            'chatid' => $heldChat, 'userid' => $freegle->id, 'message' => '@Sam, do you still want it?', 'type' => 'Prompt',
            'refmsgid' => $msgId, 'date' => now(), 'processingrequired' => 0, 'processingsuccessful' => 0,
        ]);
        DB::table('chat_prompts')->insert($prompt + [
            'chatmsgid' => $question, 'msgid' => $msgId, 'msgids' => json_encode([$msgId]), 'userid' => $replier->id,
            'heldchatmsgid' => $reply, 'kind' => 'confirm_reply', 'options' => '[]', 'created_at' => now(), 'expires_at' => now()->addDays(3),
        ]);

        $otherChat = DB::table('chat_rooms')->insertGetId(['chattype' => 'User2User', 'user1' => $poster->id, 'user2' => $other->id]);
        $otherReply = DB::table('chat_messages')->insertGetId([
            'chatid' => $otherChat, 'userid' => $other->id, 'message' => 'Can I have it?', 'type' => 'Interested',
            'refmsgid' => $msgId, 'date' => now(), 'reviewrequired' => 0, 'reviewrejected' => 0,
            'processingrequired' => 0, 'processingsuccessful' => 1,
        ]);

        DB::table('background_tasks')->insert([
            'task_type' => 'message_outcome',
            'data' => json_encode(['msgid' => $msgId, 'byuser' => $poster->id, 'outcome' => 'Taken', 'happiness' => 'Happy', 'comment' => '', 'userid' => 0, 'message' => 'Sorry, this has now been taken.']),
            'created_at' => now(),
        ]);

        return [$msgId, $heldChat, $reply, $question, $otherChat, $otherReply];
    }

    public function test_message_outcome_expires_an_open_reply_question_and_drops_the_reply(): void
    {
        [$msgId, $heldChat, $reply, $question, $otherChat] = $this->offerWithAHeldReply();
        $behind = DB::table('chat_messages')->insertGetId([
            'chatid' => $heldChat, 'userid' => DB::table('chat_messages')->where('id', $reply)->value('userid'), 'message' => 'no thanks, sorry',
            'type' => 'Default', 'date' => now(), 'processingrequired' => 1, 'processingsuccessful' => 0,
        ]);

        $this->mock(PushNotificationService::class);
        $this->artisan('queue:background-tasks', ['--max-iterations' => 1, '--sleep' => 0])->assertSuccessful();

        $prompt = DB::table('chat_prompts')->where('chatmsgid', $question)->first();
        $this->assertEquals('expired', $prompt->answer, 'the question is over, so its buttons stop');
        $this->assertNotNull($prompt->answered_at);

        foreach ([$reply, $behind] as $id) {
            $row = DB::table('chat_messages')->where('id', $id)->first();
            $this->assertEquals(0, $row->processingrequired, 'the batch no longer has it to deliver');
            $this->assertEquals(0, $row->processingsuccessful);
            $this->assertEquals(\App\Models\ChatMessage::PROCESSFAIL_POST_GONE, $row->processingfailreason);
        }
    }

    public function test_message_outcome_writes_nothing_as_the_poster_into_a_chat_whose_reply_is_held(): void
    {
        [$msgId, $heldChat, , , $otherChat] = $this->offerWithAHeldReply();

        $this->mock(PushNotificationService::class);
        $this->artisan('queue:background-tasks', ['--max-iterations' => 1, '--sleep' => 0])->assertSuccessful();

        $this->assertEquals(0, DB::table('chat_messages')->where('chatid', $heldChat)->where('type', 'Completed')->count(),
            'the poster never saw the reply, so nothing is written as the poster');
        $this->assertEquals(1, DB::table('chat_messages')->where('chatid', $otherChat)->where('type', 'Completed')->count(),
            'a chat whose reply the poster did get is told as before');
    }

    public function test_message_outcome_leaves_alone_what_the_replier_wrote_after_answering_no(): void
    {
        [$msgId, $heldChat, $reply, $question] = $this->offerWithAHeldReply(['answer' => 'no', 'answered_at' => now()->subMinutes(5), 'answered_via' => 'button']);
        DB::table('chat_messages')->where('id', $reply)->update([
            'processingrequired' => 0, 'processingsuccessful' => 0, 'processingfailreason' => \App\Models\ChatMessage::PROCESSFAIL_REPLY_WITHDRAWN,
        ]);
        $later = DB::table('chat_messages')->insertGetId([
            'chatid' => $heldChat, 'userid' => DB::table('chat_messages')->where('id', $reply)->value('userid'), 'message' => 'Do you have anything else?',
            'type' => 'Default', 'date' => now(), 'processingrequired' => 1, 'processingsuccessful' => 0,
        ]);

        $this->mock(PushNotificationService::class);
        $this->artisan('queue:background-tasks', ['--max-iterations' => 1, '--sleep' => 0])->assertSuccessful();

        $row = DB::table('chat_messages')->where('id', $later)->first();
        $this->assertEquals(1, $row->processingrequired, 'an ordinary message written after the no is still to be delivered');
        $this->assertNull($row->processingfailreason);
        $this->assertEquals('no', DB::table('chat_prompts')->where('chatmsgid', $question)->value('answer'), 'and the answer stands');
    }

    public function test_message_outcome_leaves_alone_what_the_replier_wrote_after_a_yes_was_delivered(): void
    {
        [$msgId, $heldChat, $reply] = $this->offerWithAHeldReply(['answer' => 'yes', 'answered_at' => now()->subMinutes(5), 'answered_via' => 'button']);
        DB::table('chat_messages')->where('id', $reply)->update(['processingrequired' => 0, 'processingsuccessful' => 1]);
        $later = DB::table('chat_messages')->insertGetId([
            'chatid' => $heldChat, 'userid' => DB::table('chat_messages')->where('id', $reply)->value('userid'), 'message' => 'When can I collect?',
            'type' => 'Default', 'date' => now(), 'processingrequired' => 1, 'processingsuccessful' => 0,
        ]);

        $this->mock(PushNotificationService::class);
        $this->artisan('queue:background-tasks', ['--max-iterations' => 1, '--sleep' => 0])->assertSuccessful();

        $row = DB::table('chat_messages')->where('id', $later)->first();
        $this->assertEquals(1, $row->processingrequired, 'a message written after the yes went through is an ordinary one');
        $this->assertNull($row->processingfailreason);
    }

    public function test_message_outcome_leaves_a_delivered_reply_with_a_question_to_be_told(): void
    {
        [$msgId, $heldChat, $reply] = $this->offerWithAHeldReply(['answer' => 'yes', 'answered_at' => now(), 'answered_via' => 'button']);
        DB::table('chat_messages')->where('id', $reply)->update(['processingrequired' => 0, 'processingsuccessful' => 1]);

        $this->mock(PushNotificationService::class);
        $this->artisan('queue:background-tasks', ['--max-iterations' => 1, '--sleep' => 0])->assertSuccessful();

        $this->assertEquals(1, DB::table('chat_messages')->where('chatid', $heldChat)->where('type', 'Completed')->count(),
            'the poster has this reply, so they tell the replier it has gone');
        $this->assertEquals('yes', DB::table('chat_prompts')->where('heldchatmsgid', $reply)->value('answer'), 'and the answer stands');
    }

    public function test_message_outcome_drops_a_reply_answered_yes_but_not_yet_delivered(): void
    {
        [$msgId, $heldChat, $reply, $question] = $this->offerWithAHeldReply(['answer' => 'yes', 'answered_at' => now(), 'answered_via' => 'button']);

        $this->mock(PushNotificationService::class);
        $this->artisan('queue:background-tasks', ['--max-iterations' => 1, '--sleep' => 0])->assertSuccessful();

        $row = DB::table('chat_messages')->where('id', $reply)->first();
        $this->assertEquals(0, $row->processingrequired, 'the item has gone, so the batch must not deliver it');
        $this->assertEquals(0, $row->processingsuccessful);
        $this->assertEquals('yes', DB::table('chat_prompts')->where('chatmsgid', $question)->value('answer'), 'what they answered is not rewritten');
        $this->assertEquals(0, DB::table('chat_messages')->where('chatid', $heldChat)->where('type', 'Completed')->count());
    }

    public function test_message_outcome_skips_message_for_unpromised_chats(): void
    {
        $group = $this->createTestGroup();
        $poster = $this->createTestUser();
        $replier = $this->createTestUser();

        $msgId = DB::table('messages')->insertGetId([
            'fromuser' => $poster->id,
            'subject' => 'OFFER: Test item',
            'date' => now(),
        ]);
        DB::table('messages_groups')->insert([
            'msgid' => $msgId,
            'groupid' => $group->id,
            'collection' => 'Approved',
        ]);

        $chatRoomId = DB::table('chat_rooms')->insertGetId([
            'chattype' => 'User2User',
            'user1' => $poster->id,
            'user2' => $replier->id,
        ]);
        // Interested message.
        DB::table('chat_messages')->insert([
            'chatid' => $chatRoomId,
            'userid' => $replier->id,
            'message' => 'I want this',
            'type' => 'Interested',
            'refmsgid' => $msgId,
            'date' => now(),
            'reviewrequired' => 0,
            'reviewrejected' => 0,
        ]);
        // Reneged (unpromised) message — poster changed their mind.
        DB::table('chat_messages')->insert([
            'chatid' => $chatRoomId,
            'userid' => $poster->id,
            'message' => null,
            'type' => 'Reneged',
            'refmsgid' => $msgId,
            'date' => now(),
            'reviewrequired' => 0,
            'reviewrejected' => 0,
        ]);

        DB::table('background_tasks')->insert([
            'task_type' => 'message_outcome',
            'data' => json_encode([
                'msgid' => $msgId,
                'byuser' => $poster->id,
                'outcome' => 'Taken',
                'happiness' => '',
                'comment' => '',
                'userid' => 0,
                'message' => 'Sorry, this has been taken.',
            ]),
            'created_at' => now(),
        ]);

        $this->mock(PushNotificationService::class);

        $this->artisan('queue:background-tasks', [
            '--max-iterations' => 1,
            '--sleep' => 0,
        ])->assertSuccessful();

        // Flush the spool so Mail::fake intercepts the actual SMTP send.
        $this->artisan('mail:spool:process')->assertSuccessful();

        // The Completed message should have null message body (unpromised).
        $completedMsg = DB::table('chat_messages')
            ->where('chatid', $chatRoomId)
            ->where('type', 'Completed')
            ->first();
        $this->assertNotNull($completedMsg, 'Completed chat message should be created');
        $this->assertNull($completedMsg->message, 'Message should be null for unpromised chat');
    }

    public function test_message_outcome_excludes_user_who_got_item(): void
    {
        $group = $this->createTestGroup();
        $poster = $this->createTestUser();
        $taker = $this->createTestUser();

        $msgId = DB::table('messages')->insertGetId([
            'fromuser' => $poster->id,
            'subject' => 'OFFER: Test item',
            'date' => now(),
        ]);
        DB::table('messages_groups')->insert([
            'msgid' => $msgId,
            'groupid' => $group->id,
            'collection' => 'Approved',
        ]);

        $chatRoomId = DB::table('chat_rooms')->insertGetId([
            'chattype' => 'User2User',
            'user1' => $poster->id,
            'user2' => $taker->id,
        ]);
        DB::table('chat_messages')->insert([
            'chatid' => $chatRoomId,
            'userid' => $taker->id,
            'message' => 'I want this',
            'type' => 'Interested',
            'refmsgid' => $msgId,
            'date' => now(),
            'reviewrequired' => 0,
            'reviewrejected' => 0,
        ]);

        // Record that this user actually got the item.
        DB::table('messages_by')->insert([
            'msgid' => $msgId,
            'userid' => $taker->id,
            'count' => 1,
        ]);

        DB::table('background_tasks')->insert([
            'task_type' => 'message_outcome',
            'data' => json_encode([
                'msgid' => $msgId,
                'byuser' => $poster->id,
                'outcome' => 'Taken',
                'happiness' => '',
                'comment' => '',
                'userid' => $taker->id,
                'message' => 'Sorry, taken.',
            ]),
            'created_at' => now(),
        ]);

        $this->mock(PushNotificationService::class);

        $this->artisan('queue:background-tasks', [
            '--max-iterations' => 1,
            '--sleep' => 0,
        ])->assertSuccessful();

        // Flush the spool so Mail::fake intercepts the actual SMTP send.
        $this->artisan('mail:spool:process')->assertSuccessful();

        // No Completed message should be created — the taker already got it.
        $completedMsg = DB::table('chat_messages')
            ->where('chatid', $chatRoomId)
            ->where('type', 'Completed')
            ->first();
        $this->assertNull($completedMsg, 'Should not notify user who got the item');

        // But the log should still be there.
        $log = DB::table('logs')
            ->where('msgid', $msgId)
            ->where('type', 'Message')
            ->where('subtype', 'Outcome')
            ->first();
        $this->assertNotNull($log);
    }

    public function test_mod_stdmsg_for_member_sends_email_and_creates_chat(): void
    {
        Mail::fake();

        $group = $this->createTestGroup();
        $member = $this->createTestUser();
        $memberEmail = $this->createTestUserEmail($member, ['preferred' => 1]);
        $mod = $this->createTestUser(['fullname' => 'Test Moderator']);

        DB::table('background_tasks')->insert([
            'task_type' => 'email_mod_stdmsg',
            'data' => json_encode([
                'userid' => $member->id,
                'byuser' => $mod->id,
                'groupid' => $group->id,
                'subject' => 'Location Required please',
                'body' => 'Hello, can you please advise your postcode?',
                'action' => 'Leave Approved Member',
                'stdmsgid' => 0,
            ]),
            'created_at' => now(),
        ]);

        $this->mock(PushNotificationService::class);

        $this->artisan('queue:background-tasks', [
            '--max-iterations' => 1,
            '--sleep' => 0,
        ])->assertSuccessful();

        // Flush the spool so Mail::fake intercepts the actual SMTP send.
        $this->artisan('mail:spool:process')->assertSuccessful();

        // Verify email was sent.
        Mail::assertSent(ModStdMessageMail::class, function (ModStdMessageMail $mail) use ($mod) {
            $this->assertEquals('Test Moderator', $mail->modName);
            $this->assertEquals('Location Required please', $mail->stdSubject);
            $this->assertEquals('Hello, can you please advise your postcode?', $mail->stdBody);
            return TRUE;
        });

        // Verify task was processed.
        $task = DB::table('background_tasks')->first();
        $this->assertNotNull($task->processed_at);

        // Verify chat room and message were created.
        $chatRoom = DB::table('chat_rooms')
            ->where('user1', $member->id)
            ->where('groupid', $group->id)
            ->where('chattype', 'User2Mod')
            ->first();
        $this->assertNotNull($chatRoom, 'Chat room should be created');

        $chatMsg = DB::table('chat_messages')
            ->where('chatid', $chatRoom->id)
            ->where('userid', $mod->id)
            ->where('type', 'ModMail')
            ->first();
        $this->assertNotNull($chatMsg, 'Chat message should be created');
        $this->assertStringContains('Location Required please', $chatMsg->message);
    }

    public function test_mod_stdmsg_for_tn_user_sends_email_to_tn_proxy(): void
    {
        // Regression: on 2026-04-03 a stdmsg sent to TN user 41825411 was never received.
        // The member's only emails are @user.trashnothing.com proxies. Verify the batch
        // processor sends to the TN proxy address and does not silently skip the member.
        Mail::fake();

        $group = $this->createTestGroup();
        $tnEmail = 'user' . uniqid() . '@user.trashnothing.com';
        $member = $this->createTestUser(['email_preferred' => $tnEmail]);
        // A TrashNothing member of the group: mods may write to them (User::modsMayContact).
        $this->createMembership($member, $group);
        $mod = $this->createTestUser(['fullname' => 'Test Moderator']);

        DB::table('background_tasks')->insert([
            'task_type' => 'email_mod_stdmsg',
            'data' => json_encode([
                'userid' => $member->id,
                'byuser' => $mod->id,
                'groupid' => $group->id,
                'subject' => 'Membership of Hertford Freegle',
                'body' => 'Dear member, please update your location.',
                'stdmsgid' => 219508,
            ]),
            'created_at' => now(),
        ]);

        $this->mock(PushNotificationService::class);

        $this->artisan('queue:background-tasks', [
            '--max-iterations' => 1,
            '--sleep' => 0,
        ])->assertSuccessful();

        // Flush the spool so Mail::fake intercepts the actual SMTP send.
        $this->artisan('mail:spool:process')->assertSuccessful();

        // Email must be sent to the TN proxy — not skipped because the address is external.
        Mail::assertSent(ModStdMessageMail::class, function (ModStdMessageMail $mail) use ($tnEmail) {
            return collect($mail->to)->pluck('address')->contains($tnEmail);
        });

        // Chat message must be created so the conversation appears in modtools.
        $chatRoom = DB::table('chat_rooms')
            ->where('user1', $member->id)
            ->where('groupid', $group->id)
            ->where('chattype', 'User2Mod')
            ->first();
        $this->assertNotNull($chatRoom, 'Chat room should be created for TN user');

        $chatMsg = DB::table('chat_messages')
            ->where('chatid', $chatRoom->id)
            ->where('userid', $mod->id)
            ->where('type', 'ModMail')
            ->first();
        $this->assertNotNull($chatMsg, 'ModMail chat message should be created for TN user');
    }

    public function test_mod_stdmsg_for_member_sets_lastmsgemailed_after_direct_send(): void
    {
        // Regression: on 2026-04-03 the notification daemon found lastmsgemailed equal to
        // the new ModMail message ID and skipped emailing the member — they got nothing.
        // After handleModStdMessageForMember sends the email and creates the chat message,
        // it must update chat_roster.lastmsgemailed to that message ID so the notification
        // daemon (NotifyUser2ModCommand) does not send a duplicate and then mark it done.
        // Without this update the daemon would either:
        //   (a) send a duplicate notification (double email to member), or
        //   (b) find lastmsgemailed already set by some other path and skip sending entirely.
        Mail::fake();

        $group = $this->createTestGroup();
        $tnEmail = 'user' . uniqid() . '@user.trashnothing.com';
        $member = $this->createTestUser(['email_preferred' => $tnEmail]);
        // A TrashNothing member of the group: mods may write to them (User::modsMayContact).
        $this->createMembership($member, $group);
        $mod = $this->createTestUser(['fullname' => 'Test Moderator']);

        DB::table('background_tasks')->insert([
            'task_type' => 'email_mod_stdmsg',
            'data' => json_encode([
                'userid' => $member->id,
                'byuser' => $mod->id,
                'groupid' => $group->id,
                'subject' => 'Membership of Hertford Freegle',
                'body' => 'Dear member, please update your location.',
                'stdmsgid' => 219508,
            ]),
            'created_at' => now(),
        ]);

        $this->mock(PushNotificationService::class);

        $this->artisan('queue:background-tasks', [
            '--max-iterations' => 1,
            '--sleep' => 0,
        ])->assertSuccessful();

        // Flush the spool so Mail::fake intercepts the actual SMTP send.
        $this->artisan('mail:spool:process')->assertSuccessful();

        $chatRoom = DB::table('chat_rooms')
            ->where('user1', $member->id)
            ->where('groupid', $group->id)
            ->where('chattype', 'User2Mod')
            ->first();
        $this->assertNotNull($chatRoom);

        $chatMsg = DB::table('chat_messages')
            ->where('chatid', $chatRoom->id)
            ->where('userid', $mod->id)
            ->where('type', 'ModMail')
            ->first();
        $this->assertNotNull($chatMsg);

        // After the direct email send, lastmsgemailed MUST equal the new message ID.
        // This prevents NotifyUser2ModCommand from treating it as unnotified and either
        // sending a duplicate or (if something else already set it) silently skipping the member.
        $roster = DB::table('chat_roster')
            ->where('chatid', $chatRoom->id)
            ->where('userid', $member->id)
            ->first();
        $this->assertNotNull($roster, 'Member must have a roster entry');
        $this->assertEquals(
            $chatMsg->id,
            $roster->lastmsgemailed,
            'lastmsgemailed must be set to the ModMail message ID after direct send, ' .
            'otherwise the notification daemon will attempt to re-send'
        );
    }

    public function test_mod_stdmsg_only_marks_member_as_emailed_not_other_mods(): void
    {
        // After handleModStdMessageForMember runs:
        // - The member's lastmsgemailed must be set (direct email already sent — daemon must not duplicate).
        // - Other mods' lastmsgemailed must NOT be pre-set, so the notification daemon CAN notify them
        //   that a stdmsg was sent (V1 parity: mods see ModMail messages in their chat queue).
        Mail::fake();

        $group = $this->createTestGroup();
        $tnEmail = 'user' . uniqid() . '@user.trashnothing.com';
        $member = $this->createTestUser(['email_preferred' => $tnEmail]);
        // A TrashNothing member of the group: mods may write to them (User::modsMayContact).
        $this->createMembership($member, $group);
        $mod = $this->createTestUser(['fullname' => 'Sending Mod']);
        $otherMod = $this->createTestUser(['fullname' => 'Other Mod']);

        $this->createMembership($otherMod, $group, ['role' => Membership::ROLE_MODERATOR]);

        DB::table('background_tasks')->insert([
            'task_type' => 'email_mod_stdmsg',
            'data' => json_encode([
                'userid' => $member->id,
                'byuser' => $mod->id,
                'groupid' => $group->id,
                'subject' => 'Membership of Hertford Freegle',
                'body' => 'Dear member, please update your location.',
                'stdmsgid' => 219508,
            ]),
            'created_at' => now(),
        ]);

        $this->mock(PushNotificationService::class);

        $this->artisan('queue:background-tasks', [
            '--max-iterations' => 1,
            '--sleep' => 0,
        ])->assertSuccessful();

        // Flush the spool so Mail::fake intercepts the actual SMTP send.
        $this->artisan('mail:spool:process')->assertSuccessful();

        $chatRoom = DB::table('chat_rooms')
            ->where('user1', $member->id)
            ->where('groupid', $group->id)
            ->where('chattype', 'User2Mod')
            ->first();
        $this->assertNotNull($chatRoom);

        // Member's lastmsgemailed must be set — direct email already sent.
        $memberRoster = DB::table('chat_roster')
            ->where('chatid', $chatRoom->id)
            ->where('userid', $member->id)
            ->first();
        $this->assertNotNull($memberRoster->lastmsgemailed, 'Member lastmsgemailed must be set');

        // Other mod's roster must NOT have lastmsgemailed pre-set — the notification daemon
        // should be able to notify them that a stdmsg was sent to the member.
        $otherModRoster = DB::table('chat_roster')
            ->where('chatid', $chatRoom->id)
            ->where('userid', $otherMod->id)
            ->first();
        if ($otherModRoster) {
            $this->assertNull(
                $otherModRoster->lastmsgemailed,
                'Other mod lastmsgemailed must not be pre-set — daemon must be able to notify them'
            );
        }
    }

    /**
     * Approve a post with a standard message, then run the User2Mod chat notifier over the chat
     * it opened. Returns the poster, the sending mod, a second mod of the community and the chat.
     *
     * @return array{0: \App\Models\User, 1: \App\Models\User, 2: \App\Models\User, 3: object}
     */
    private function approveWithStdMsgThenNotify(bool $chatsMarkedRead): array
    {
        Mail::fake();

        $group = $this->createTestGroup();
        $poster = $this->createTestUser(['email_preferred' => 'poster' . uniqid() . '@example.com']);
        $mod = $this->createTestUser(['fullname' => 'Approving Mod']);
        $otherMod = $this->createTestUser(['fullname' => 'Other Mod']);
        $this->createMembership($poster, $group);
        $this->createMembership($mod, $group, ['role' => Membership::ROLE_MODERATOR]);
        $this->createMembership($otherMod, $group, ['role' => Membership::ROLE_MODERATOR]);

        $configId = DB::table('mod_configs')->insertGetId([
            'name' => 'Chatread Test Config',
            'createdby' => $mod->id,
            'chatread' => $chatsMarkedRead ? 1 : 0,
            'network' => 'Freegle',
        ]);
        DB::table('memberships')
            ->where('userid', $mod->id)
            ->where('groupid', $group->id)
            ->update(['configid' => $configId]);

        $msgId = DB::table('messages')->insertGetId([
            'fromuser' => $poster->id,
            'subject' => 'OFFER: Fridge freezer (Somewhere)',
            'date' => now(),
        ]);
        DB::table('messages_groups')->insert([
            'msgid' => $msgId,
            'groupid' => $group->id,
            'collection' => MessageGroup::COLLECTION_APPROVED,
        ]);

        DB::table('background_tasks')->insert([
            'task_type' => 'email_message_approved',
            'data' => json_encode([
                'msgid' => $msgId,
                'byuser' => $mod->id,
                'groupid' => $group->id,
                'subject' => 'Thanks for freegling: OFFER: Fridge freezer (Somewhere)',
                'body' => 'Just a note to say thanks for freegling.',
                'stdmsgid' => 0,
                'action' => 'Approve',
                'notifyposter' => 1,
            ]),
            'created_at' => now(),
        ]);

        $this->mock(PushNotificationService::class)->shouldReceive('notifyGroupMods')->andReturn(0);

        $this->artisan('queue:background-tasks', [
            '--max-iterations' => 1,
            '--sleep' => 0,
        ])->assertSuccessful();

        $chatRoom = DB::table('chat_rooms')
            ->where('user1', $poster->id)
            ->where('groupid', $group->id)
            ->where('chattype', ChatRoom::TYPE_USER2MOD)
            ->first();
        $this->assertNotNull($chatRoom, 'The standard message opens a chat with the poster');

        // The notifier runs on its own schedule; here it runs straight after, with no delay.
        app(ChatNotificationService::class)->notifyByEmail(ChatRoom::TYPE_USER2MOD, (int) $chatRoom->id, 0);
        $this->artisan('mail:spool:process')->assertSuccessful();

        return [$poster, $mod, $otherMod, $chatRoom];
    }

    private function chatNotificationsTo(\App\Models\User $user): int
    {
        return Mail::sent(ChatNotification::class, function (ChatNotification $mail) use ($user) {
            return collect($mail->to)->pluck('address')->contains($user->email_preferred);
        })->count();
    }

    public function test_approve_stdmsg_reaches_the_poster_once(): void
    {
        // On 2026-11-03 two posters approved with "Thanks for freegling" each got it twice: the
        // standard message itself, then the chat notifier's "Your conversation with the ...
        // Volunteers" carrying the same words 30 seconds later.
        [$poster, , $otherMod] = $this->approveWithStdMsgThenNotify(chatsMarkedRead: FALSE);

        Mail::assertSent(ModStdMessageMail::class, function (ModStdMessageMail $mail) use ($poster) {
            return collect($mail->to)->pluck('address')->contains($poster->email_preferred);
        });
        $this->assertSame(0, $this->chatNotificationsTo($poster), 'The poster already has the words; no chat notification');

        // The other moderators are still told what a colleague sent.
        $this->assertSame(1, $this->chatNotificationsTo($otherMod));
    }

    public function test_approve_stdmsg_counts_as_seen_by_the_mod_who_sent_it(): void
    {
        [, $mod, , $chatRoom] = $this->approveWithStdMsgThenNotify(chatsMarkedRead: FALSE);

        $chatMsgId = (int) DB::table('chat_messages')->where('chatid', $chatRoom->id)->where('type', 'ModMail')->value('id');
        $roster = DB::table('chat_roster')->where('chatid', $chatRoom->id)->where('userid', $mod->id)->first();

        $this->assertNotNull($roster);
        $this->assertSame($chatMsgId, (int) $roster->lastmsgseen, 'Your own standard message is not unread to you');
        $this->assertSame(0, $this->chatNotificationsTo($mod));
    }

    public function test_approve_stdmsg_with_chats_marked_read_sends_other_mods_no_copy(): void
    {
        [$poster, , $otherMod, $chatRoom] = $this->approveWithStdMsgThenNotify(chatsMarkedRead: TRUE);

        $chatMsg = DB::table('chat_messages')->where('chatid', $chatRoom->id)->where('type', 'ModMail')->first();
        $this->assertSame(1, (int) $chatMsg->mailedtoall);
        $this->assertSame(1, (int) $chatMsg->seenbyall);

        $otherRoster = DB::table('chat_roster')->where('chatid', $chatRoom->id)->where('userid', $otherMod->id)->first();
        $this->assertNotNull($otherRoster, 'The other moderators are in the chat');
        $this->assertSame((int) $chatMsg->id, (int) $otherRoster->lastmsgseen, 'Marked read for the other moderators');

        $this->assertSame(0, $this->chatNotificationsTo($otherMod));
        $this->assertSame(0, $this->chatNotificationsTo($poster));
    }

    public function test_member_stdmsg_with_chats_marked_read_sends_other_mods_no_copy(): void
    {
        Mail::fake();

        $group = $this->createTestGroup();
        $member = $this->createTestUser();
        $mod = $this->createTestUser(['fullname' => 'Sending Mod']);
        $otherMod = $this->createTestUser(['fullname' => 'Other Mod']);
        $this->createMembership($member, $group);
        $this->createMembership($mod, $group, ['role' => Membership::ROLE_MODERATOR]);
        $this->createMembership($otherMod, $group, ['role' => Membership::ROLE_MODERATOR]);

        $configId = DB::table('mod_configs')->insertGetId([
            'name' => 'Chatread Member Config',
            'createdby' => $mod->id,
            'chatread' => 1,
            'network' => 'Freegle',
        ]);
        DB::table('memberships')->where('userid', $mod->id)->where('groupid', $group->id)->update(['configid' => $configId]);

        DB::table('background_tasks')->insert([
            'task_type' => 'email_mod_stdmsg',
            'data' => json_encode([
                'userid' => $member->id,
                'byuser' => $mod->id,
                'groupid' => $group->id,
                'subject' => 'Your location',
                'body' => 'Please update your location.',
                'stdmsgid' => 0,
            ]),
            'created_at' => now(),
        ]);

        $this->mock(PushNotificationService::class)->shouldReceive('notifyGroupMods')->andReturn(0);

        $this->artisan('queue:background-tasks', [
            '--max-iterations' => 1,
            '--sleep' => 0,
        ])->assertSuccessful();

        $chatRoom = DB::table('chat_rooms')
            ->where('user1', $member->id)
            ->where('groupid', $group->id)
            ->where('chattype', ChatRoom::TYPE_USER2MOD)
            ->first();
        $this->assertNotNull($chatRoom);

        app(ChatNotificationService::class)->notifyByEmail(ChatRoom::TYPE_USER2MOD, (int) $chatRoom->id, 0);
        $this->artisan('mail:spool:process')->assertSuccessful();

        $chatMsg = DB::table('chat_messages')->where('chatid', $chatRoom->id)->where('type', 'ModMail')->first();
        $this->assertSame(1, (int) $chatMsg->mailedtoall);
        $this->assertSame(1, (int) $chatMsg->seenbyall);
        $this->assertSame(0, $this->chatNotificationsTo($otherMod));
        $this->assertSame(0, $this->chatNotificationsTo($member));
    }

    public function test_mod_stdmsg_for_member_creates_log_and_modmails_record(): void
    {
        Mail::fake();

        $group = $this->createTestGroup();
        $member = $this->createTestUser();
        $this->createTestUserEmail($member, ['preferred' => 1]);
        $mod = $this->createTestUser(['fullname' => 'Test Moderator']);

        DB::table('background_tasks')->insert([
            'task_type' => 'email_mod_stdmsg',
            'data' => json_encode([
                'userid' => $member->id,
                'byuser' => $mod->id,
                'groupid' => $group->id,
                'subject' => 'Please read our group rules',
                'body' => 'Welcome to the group. Please read our rules.',
                'action' => 'Leave Approved Member',
                'stdmsgid' => 42,
            ]),
            'created_at' => now(),
        ]);

        $this->mock(PushNotificationService::class);

        $this->artisan('queue:background-tasks', [
            '--max-iterations' => 1,
            '--sleep' => 0,
        ])->assertSuccessful();

        // Flush the spool so Mail::fake intercepts the actual SMTP send.
        $this->artisan('mail:spool:process')->assertSuccessful();

        // Verify a log entry was created (so modmail appears in mod logs).
        // V1 parity: modmails are logged as User/Mailed (not Message/Replied).
        $logEntry = DB::table('logs')
            ->where('type', 'User')
            ->where('subtype', 'Mailed')
            ->where('byuser', $mod->id)
            ->where('user', $member->id)
            ->where('groupid', $group->id)
            ->first();
        $this->assertNotNull($logEntry, 'Log entry should be created so modmail appears in logs');
        $this->assertEquals('Please read our group rules', $logEntry->text);
        $this->assertEquals(42, $logEntry->stdmsgid);

        // users_modmails is no longer populated here — the syncModMailCounts cron job
        // populates it by scanning the logs table.
    }

    public function test_mod_stdmsg_for_member_without_content_skips_email(): void
    {
        Mail::fake();

        $member = $this->createTestUser();
        $mod = $this->createTestUser();
        $group = $this->createTestGroup();

        DB::table('background_tasks')->insert([
            'task_type' => 'email_mod_stdmsg',
            'data' => json_encode([
                'userid' => $member->id,
                'byuser' => $mod->id,
                'groupid' => $group->id,
                'subject' => '',
                'body' => '',
                'action' => 'Leave Approved Member',
                'stdmsgid' => 0,
            ]),
            'created_at' => now(),
        ]);

        $this->mock(PushNotificationService::class);

        $this->artisan('queue:background-tasks', [
            '--max-iterations' => 1,
            '--sleep' => 0,
        ])->assertSuccessful();

        // Flush the spool so Mail::fake intercepts the actual SMTP send.
        $this->artisan('mail:spool:process')->assertSuccessful();

        Mail::assertNothingSent();

        $task = DB::table('background_tasks')->first();
        $this->assertNotNull($task->processed_at);
    }

    public function test_email_membership_approved_task_type_no_longer_exists(): void
    {
        // email_membership_approved was removed — membership approve now queues
        // email_mod_stdmsg directly (when content is provided) or nothing (no content).
        DB::table('background_tasks')->insert([
            'task_type' => 'email_membership_approved',
            'data' => json_encode([
                'userid' => 1,
                'byuser' => 2,
                'groupid' => 3,
                'subject' => 'Welcome',
                'body' => 'You have been approved.',
            ]),
            'created_at' => now(),
            'attempts' => 2,  // Already tried twice — next attempt marks as failed.
        ]);

        $this->mock(PushNotificationService::class);

        $this->artisan('queue:background-tasks', [
            '--max-iterations' => 1,
            '--sleep' => 0,
        ])->assertSuccessful();

        // Flush the spool so Mail::fake intercepts the actual SMTP send.
        $this->artisan('mail:spool:process')->assertSuccessful();

        // Should fail with "Unknown task type" on the third (final) attempt.
        $task = DB::table('background_tasks')->first();
        $this->assertNotNull($task->failed_at, 'Unknown task type should be permanently failed');
        $this->assertStringContains('Unknown task type', $task->error_message ?? '');
    }

    public function test_email_membership_rejected_task_type_no_longer_exists(): void
    {
        // email_membership_rejected was removed — membership reject now queues
        // email_mod_stdmsg directly (when content is provided) or nothing (no content).
        DB::table('background_tasks')->insert([
            'task_type' => 'email_membership_rejected',
            'data' => json_encode([
                'userid' => 1,
                'byuser' => 2,
                'groupid' => 3,
                'subject' => 'Sorry',
                'body' => 'Your application was rejected.',
                'stdmsgid' => 0,
            ]),
            'created_at' => now(),
            'attempts' => 2,  // Already tried twice — next attempt marks as failed.
        ]);

        $this->mock(PushNotificationService::class);

        $this->artisan('queue:background-tasks', [
            '--max-iterations' => 1,
            '--sleep' => 0,
        ])->assertSuccessful();

        // Flush the spool so Mail::fake intercepts the actual SMTP send.
        $this->artisan('mail:spool:process')->assertSuccessful();

        // Should fail with "Unknown task type" on the third (final) attempt.
        $task = DB::table('background_tasks')->first();
        $this->assertNotNull($task->failed_at, 'Unknown task type should be permanently failed');
        $this->assertStringContains('Unknown task type', $task->error_message ?? '');
    }

    public function test_processes_email_chat_spam_report_task(): void
    {
        Mail::fake();

        $reporter = $this->createTestUser(['fullname' => 'Melissa Reporter']);
        $other = $this->createTestUser(['fullname' => 'Creepy Guy']);

        $chatId = DB::table('chat_rooms')->insertGetId([
            'chattype' => 'User2User',
            'user1' => $reporter->id,
            'user2' => $other->id,
        ]);

        DB::table('background_tasks')->insert([
            'task_type' => 'email_chat_spam_report',
            'data' => json_encode([
                'chatid' => $chatId,
                'userid' => $reporter->id,
                'reason' => 'Spam',
                'comment' => 'asked me out',
            ]),
            'created_at' => now(),
        ]);

        $this->mock(PushNotificationService::class);

        $this->artisan('queue:background-tasks', ['--max-iterations' => 1, '--sleep' => 0])
            ->assertSuccessful();
        $this->artisan('mail:spool:process')->assertSuccessful();

        Mail::assertSent(ChatSpamReportMail::class, function (ChatSpamReportMail $mail) use ($reporter, $other, $chatId) {
            $this->assertEquals('Melissa Reporter', $mail->reporterName);
            $this->assertEquals($reporter->id, $mail->reporterId);
            $this->assertEquals('Creepy Guy', $mail->otherUserName);
            $this->assertEquals($chatId, $mail->chatId);
            $this->assertEquals('Spam', $mail->reason);
            $this->assertEquals('asked me out', $mail->comment);
            return TRUE;
        });

        $task = DB::table('background_tasks')->first();
        $this->assertNotNull($task->processed_at);
    }

    public function test_email_chat_spam_report_sends_without_a_comment(): void
    {
        Mail::fake();

        $reporter = $this->createTestUser(['fullname' => 'Melissa Reporter']);
        $other = $this->createTestUser(['fullname' => 'Creepy Guy']);

        $chatId = DB::table('chat_rooms')->insertGetId([
            'chattype' => 'User2User',
            'user1' => $reporter->id,
            'user2' => $other->id,
        ]);

        DB::table('background_tasks')->insert([
            'task_type' => 'email_chat_spam_report',
            'data' => json_encode([
                'chatid' => $chatId,
                'userid' => $reporter->id,
                'reason' => 'Other',
                'comment' => '',
            ]),
            'created_at' => now(),
        ]);

        $this->mock(PushNotificationService::class);

        $this->artisan('queue:background-tasks', ['--max-iterations' => 1, '--sleep' => 0])
            ->assertSuccessful();
        $this->artisan('mail:spool:process')->assertSuccessful();

        Mail::assertSent(ChatSpamReportMail::class, function (ChatSpamReportMail $mail) {
            $this->assertEquals('', $mail->comment);
            $this->assertEquals('Other', $mail->reason);
            return TRUE;
        });
    }

    public function test_email_chat_spam_report_skips_when_chat_missing(): void
    {
        Mail::fake();

        $reporter = $this->createTestUser();

        DB::table('background_tasks')->insert([
            'task_type' => 'email_chat_spam_report',
            'data' => json_encode([
                'chatid' => 99999999,
                'userid' => $reporter->id,
                'reason' => 'Spam',
                'comment' => '',
            ]),
            'created_at' => now(),
        ]);

        $this->mock(PushNotificationService::class);

        $this->artisan('queue:background-tasks', ['--max-iterations' => 1, '--sleep' => 0])
            ->assertSuccessful();
        $this->artisan('mail:spool:process')->assertSuccessful();

        Mail::assertNotSent(ChatSpamReportMail::class);
    }

    public function test_email_verify_sends_verification_email(): void
    {
        Mail::fake();

        $user = $this->createTestUser();

        DB::table('background_tasks')->insert([
            'task_type' => 'email_verify',
            'data' => json_encode([
                'user_id' => $user->id,
                'email' => 'newemail@test.com',
            ]),
            'created_at' => now(),
        ]);

        $this->mock(PushNotificationService::class);

        $this->artisan('queue:background-tasks', [
            '--max-iterations' => 1,
            '--sleep' => 0,
        ])->assertSuccessful();

        // Flush the spool so Mail::fake intercepts the actual SMTP send.
        $this->artisan('mail:spool:process')->assertSuccessful();

        Mail::assertSent(VerifyEmailMail::class, function (VerifyEmailMail $mail) use ($user) {
            $this->assertEquals($user->id, $mail->userId);
            $this->assertEquals('newemail@test.com', $mail->email);
            $this->assertNotEmpty($mail->confirmUrl);
            return TRUE;
        });

        $task = DB::table('background_tasks')->first();
        $this->assertNotNull($task->processed_at);

        // Verify a validation key was created in users_emails.
        $emailRow = DB::table('users_emails')
            ->where('email', 'newemail@test.com')
            ->first();
        $this->assertNotNull($emailRow);
        $this->assertNotNull($emailRow->validatekey);
    }

    /**
     * A TrashNothing address belongs to the account holding the TN id TrashNothing names for it, so
     * nobody adds one in their settings. The API refuses it; a task queued before that refusal is
     * finished without a key or a mail, so nothing can be confirmed.
     */
    public function test_email_verify_skips_a_trashnothing_address(): void
    {
        Mail::fake();

        $user  = $this->createTestUser();
        $email = 'verify-' . uniqid() . '-g4@user.trashnothing.com';

        DB::table('background_tasks')->insert([
            'task_type' => 'email_verify',
            'data' => json_encode(['user_id' => $user->id, 'email' => $email]),
            'created_at' => now(),
        ]);

        $this->mock(PushNotificationService::class);

        $this->artisan('queue:background-tasks', ['--max-iterations' => 1, '--sleep' => 0])
            ->assertSuccessful();
        $this->artisan('mail:spool:process')->assertSuccessful();

        Mail::assertNotSent(VerifyEmailMail::class);
        $this->assertNull(DB::table('users_emails')->where('email', $email)->value('validatekey'));
        $this->assertNotNull(DB::table('background_tasks')->first()->processed_at, 'finished, not retried');
    }

    public function test_email_verify_skips_existing_validated_email(): void
    {
        Mail::fake();

        $user = $this->createTestUser();
        // Already on the account AND already validated -> no need to re-verify.
        $userEmail = $this->createTestUserEmail($user, ['preferred' => 1, 'validated' => now()]);

        DB::table('background_tasks')->insert([
            'task_type' => 'email_verify',
            'data' => json_encode([
                'user_id' => $user->id,
                'email' => $userEmail->email,
            ]),
            'created_at' => now(),
        ]);

        $this->mock(PushNotificationService::class);

        $this->artisan('queue:background-tasks', [
            '--max-iterations' => 1,
            '--sleep' => 0,
        ])->assertSuccessful();

        // Flush the spool so Mail::fake intercepts the actual SMTP send.
        $this->artisan('mail:spool:process')->assertSuccessful();

        // Should NOT re-send verification for an already-validated email.
        Mail::assertNothingSent();

        $task = DB::table('background_tasks')->first();
        $this->assertNotNull($task->processed_at);
    }

    /**
     * REGRESSION: an address already on the account but UNVALIDATED (validated IS NULL) must still
     * get a (re)sent verification. The handler previously short-circuited on ANY existing address and
     * returned without sending, so an unconfirmed address could never be verified and the user was
     * stuck re-clicking "verify" with no mail arriving.
     */
    public function test_email_verify_resends_for_existing_unvalidated_email(): void
    {
        Mail::fake();

        $user = $this->createTestUser();
        // Already on the account, but never validated - the stuck state.
        $userEmail = $this->createTestUserEmail($user, ['preferred' => 0]);
        $this->assertNull($userEmail->validated, 'precondition: the existing email is unvalidated');

        DB::table('background_tasks')->insert([
            'task_type' => 'email_verify',
            'data' => json_encode([
                'user_id' => $user->id,
                'email' => $userEmail->email,
            ]),
            'created_at' => now(),
        ]);

        $this->mock(PushNotificationService::class);

        $this->artisan('queue:background-tasks', [
            '--max-iterations' => 1,
            '--sleep' => 0,
        ])->assertSuccessful();

        // Flush the spool so Mail::fake intercepts the actual SMTP send.
        $this->artisan('mail:spool:process')->assertSuccessful();

        // The verification mail MUST go out despite the address already being on the account.
        Mail::assertSent(VerifyEmailMail::class, function (VerifyEmailMail $mail) use ($user, $userEmail) {
            return $mail->userId === $user->id
                && $mail->email === $userEmail->email
                && ! empty($mail->confirmUrl);
        });

        // And a fresh validatekey must have been written so the confirm link works.
        $emailRow = DB::table('users_emails')->where('email', $userEmail->email)->first();
        $this->assertNotNull($emailRow->validatekey, 'validatekey should be set for the re-sent verification');
    }

    public function test_email_merge_sends_to_both_users(): void
    {
        Mail::fake();

        $user1 = $this->createTestUser(['fullname' => 'User One']);
        $user1Email = $this->createTestUserEmail($user1, ['preferred' => 1]);
        $user2 = $this->createTestUser(['fullname' => 'User Two']);
        $user2Email = $this->createTestUserEmail($user2, ['preferred' => 1]);

        // Create a merge record.
        $mergeId = DB::table('merges')->insertGetId([
            'user1' => $user1->id,
            'user2' => $user2->id,
            'offeredby' => $user1->id,
            'uid' => 'testuid123',
        ]);

        DB::table('background_tasks')->insert([
            'task_type' => 'email_merge',
            'data' => json_encode([
                'merge_id' => $mergeId,
                'uid' => 'testuid123',
                'user1' => $user1->id,
                'user2' => $user2->id,
            ]),
            'created_at' => now(),
        ]);

        $this->mock(PushNotificationService::class);

        $this->artisan('queue:background-tasks', [
            '--max-iterations' => 1,
            '--sleep' => 0,
        ])->assertSuccessful();

        // Flush the spool so Mail::fake intercepts the actual SMTP send.
        $this->artisan('mail:spool:process')->assertSuccessful();

        // Should send to both users.
        Mail::assertSent(MergeOfferMail::class, 2);

        $task = DB::table('background_tasks')->first();
        $this->assertNotNull($task->processed_at);
    }

    private function runMergeTask(string $type, array $data): void
    {
        DB::table('background_tasks')->insert([
            'task_type' => $type,
            'data' => json_encode($data),
            'created_at' => now(),
        ]);

        $this->mock(PushNotificationService::class);

        $this->artisan('queue:background-tasks', [
            '--max-iterations' => 1,
            '--sleep' => 0,
        ])->assertSuccessful();

        $this->artisan('mail:spool:process')->assertSuccessful();
    }

    public function test_email_merge_check_asks_only_the_other_account(): void
    {
        Mail::fake();

        $asker = $this->createTestUser(['fullname' => 'Asker']);
        $this->createTestUserEmail($asker, ['preferred' => 1]);
        $other = $this->createTestUser(['fullname' => 'Other']);
        $this->createTestUserEmail($other, ['preferred' => 1]);
        $mergeId = DB::table('merges')->insertGetId([
            'user1' => $asker->id,
            'user2' => $other->id,
            'offeredby' => $asker->id,
            'secret' => 'testsecretcheck',
            'agreed' => now(),
            'agreedby' => $asker->id,
            'keepuser' => $asker->id,
        ]);

        $this->runMergeTask('email_merge_check', ['merge_id' => $mergeId, 'to' => [$other->id], 'asker' => $asker->id]);

        Mail::assertSent(\App\Mail\Session\MergeCheckMail::class, 1);
        Mail::assertSent(\App\Mail\Session\MergeCheckMail::class, fn ($mail) => $mail->recipientUserId === $other->id
            && $mail->askerKnown
            && str_contains($mail->mergeUrl, 'uid=' . \App\Services\Merge\MergeOfferKeys::key('testsecretcheck', $mergeId, (string) $other->id))
            && $mail->mergeOn === app(\App\Services\Merge\MergeOfferMailer::class)->mergeOn((string) DB::table('merges')->where('id', $mergeId)->value('asked')));
    }

    // The other account's week starts when we ask it, so a failed email leaves the offer waiting.
    public function test_the_week_does_not_start_until_the_check_email_is_sent(): void
    {
        $asker = $this->createTestUser();
        $other = $this->createTestUser();
        $mergeId = DB::table('merges')->insertGetId([
            'user1' => $asker->id,
            'user2' => $other->id,
            'offeredby' => $asker->id,
            'agreed' => now(),
            'agreedby' => $asker->id,
            'keepuser' => $asker->id,
        ]);
        $handle = function ($spooler) use ($mergeId, $other, $asker) {
            $method = new \ReflectionMethod(\App\Console\Commands\Queue\ProcessBackgroundTasksCommand::class, 'handleEmailMergeCheck');
            $method->invoke(
                app(\App\Console\Commands\Queue\ProcessBackgroundTasksCommand::class),
                ['merge_id' => $mergeId, 'to' => [$other->id], 'asker' => $asker->id],
                $spooler
            );
        };
        $asked = fn () => DB::table('merges')->where('id', $mergeId)->value('asked');

        $broken = \Mockery::mock(\App\Services\EmailSpoolerService::class);
        $broken->shouldReceive('spool')->andThrow(new \RuntimeException('disk full'));
        try {
            $handle($broken);
            $this->fail('the failure should reach the queue, which tries again');
        } catch (\RuntimeException $e) {
            $this->assertSame('disk full', $e->getMessage());
        }
        $this->assertNull($asked());

        $working = \Mockery::mock(\App\Services\EmailSpoolerService::class);
        $working->shouldReceive('spool')->once()->andReturn('id');
        $handle($working);
        $this->assertNotNull($asked());

        // Asked once is enough, however many tasks there are.
        $handle($working);
    }

    /** An offer that one account said yes to, and the handler that asks the other one. */
    private function offerToAskAbout(array $offererAttributes = ['systemrole' => User::SYSTEMROLE_MODERATOR]): array
    {
        $asker = $this->createTestUser(['fullname' => 'Sam Asker']);
        $other = $this->createTestUser(['fullname' => 'Sam Other']);
        $offerer = $this->createTestUser($offererAttributes);
        $group = $this->createTestGroup();
        $this->createMembership($offerer, $group, ['role' => Membership::ROLE_MODERATOR]);
        $this->createMembership($asker, $group);
        $this->createMembership($other, $group);
        $id = DB::table('merges')->insertGetId([
            'user1' => $other->id,
            'user2' => $asker->id,
            'offeredby' => $offerer->id,
            'agreed' => now(),
            'agreedby' => $asker->id,
            'keepuser' => $asker->id,
        ]);
        $ask = function (array $to, int $askerId) use ($id): array {
            $sent = [];
            $spooler = \Mockery::mock(\App\Services\EmailSpoolerService::class);
            $spooler->shouldReceive('spool')->andReturnUsing(function ($mail, $address) use (&$sent) {
                $sent[] = [class_basename($mail), $address];

                return 'id';
            });
            $command = app(\App\Console\Commands\Queue\ProcessBackgroundTasksCommand::class);
            (new \ReflectionMethod($command, 'handleEmailMergeCheck'))
                ->invoke($command, ['merge_id' => $id, 'to' => $to, 'asker' => $askerId], $spooler);

            return $sent;
        };

        return [$id, $asker, $other, $offerer, $ask];
    }

    public static function accountsWeCannotEmail(): array
    {
        return [
            'its address bounces' => [fn (User $u) => DB::table('users')->where('id', $u->id)->update(['bouncing' => 1])],
            'it has no address' => [fn (User $u) => DB::table('users_emails')->where('userid', $u->id)->delete()],
            'it has only an address of ours' => [fn (User $u) => DB::table('users_emails')->where('userid', $u->id)->update(['email' => "sam-{$u->id}@users.ilovefreegle.org"])],
        ];
    }

    // Nobody can say no, so nobody is asked and the offer does not go ahead: a volunteer decides.
    #[\PHPUnit\Framework\Attributes\DataProvider('accountsWeCannotEmail')]
    public function test_an_offer_goes_to_a_volunteer_when_the_other_account_cannot_be_emailed(\Closure $make): void
    {
        [$id, $asker, $other, $offerer, $ask] = $this->offerToAskAbout();
        $make($other);
        // The pair was taken off the Related Members list when the volunteer asked.
        DB::table('users_related')->insert(['user1' => min($asker->id, $other->id), 'user2' => max($asker->id, $other->id), 'notified' => 1, 'reason' => 'why']);

        $this->assertSame([['MergeReferMail', $offerer->email_preferred]], $ask([$other->id], $asker->id));

        $offer = DB::table('merges')->where('id', $id)->first();
        $this->assertNull($offer->asked, 'the week never starts');
        $this->assertNotNull($offer->referred);
        $pair = DB::table('users_related')->where('user1', min($asker->id, $other->id))->where('user2', max($asker->id, $other->id))->first();
        $this->assertSame(0, (int) $pair->notified, 'back on the list');
        $this->assertSame('why', $pair->reason);

        $this->assertSame([], $ask([$other->id], $asker->id), 'the volunteer is told once');
    }

    // An old link does not say who said yes, so both are asked. If one can't be, neither is told that the
    // accounts will be combined on a day, because they may not be.
    public function test_when_it_is_not_known_who_said_yes_one_unreachable_account_is_enough(): void
    {
        [$id, $asker, $other, $offerer, $ask] = $this->offerToAskAbout();
        DB::table('merges')->where('id', $id)->update(['agreedby' => null]);
        DB::table('users')->where('id', $other->id)->update(['bouncing' => 1]);

        $this->assertSame([['MergeReferMail', $offerer->email_preferred]], $ask([$other->id, $asker->id], 0));
        $this->assertNotNull(DB::table('merges')->where('id', $id)->value('referred'));
        $this->assertSame(1, DB::table('users_related')->where('user1', min($asker->id, $other->id))
            ->where('user2', max($asker->id, $other->id))->where('notified', 0)->count(), 'listed though it was not before');
    }

    // The API closes an offer whose account has been deleted, so a volunteer is not troubled with it.
    public function test_a_deleted_account_is_left_to_the_api(): void
    {
        [$id, $asker, $other, , $ask] = $this->offerToAskAbout();
        DB::table('users')->where('id', $other->id)->update(['deleted' => now()]);

        $this->assertSame([], $ask([$other->id], $asker->id));
        $offer = DB::table('merges')->where('id', $id)->first();
        $this->assertNotNull($offer->asked);
        $this->assertNull($offer->referred);
    }

    public static function volunteersWeCannotAsk(): array
    {
        return [
            'has left' => [['systemrole' => User::SYSTEMROLE_MODERATOR, 'deleted' => '2026-01-01 00:00:00']],
            'is no longer a volunteer' => [['systemrole' => User::SYSTEMROLE_USER]],
            'has an address that bounces' => [['systemrole' => User::SYSTEMROLE_MODERATOR, 'bouncing' => 1]],
        ];
    }

    #[\PHPUnit\Framework\Attributes\DataProvider('volunteersWeCannotAsk')]
    public function test_support_is_asked_when_the_volunteer_who_made_the_offer_cannot_be(array $offerer): void
    {
        [, $asker, $other, , $ask] = $this->offerToAskAbout($offerer);
        DB::table('users')->where('id', $other->id)->update(['bouncing' => 1]);

        $this->assertSame([['MergeReferMail', config('freegle.mail.support_addr')]], $ask([$other->id], $asker->id));
    }

    // They would be sent to a card that they can't see, because they may no longer merge these two.
    public function test_support_is_asked_when_the_volunteer_no_longer_runs_both_accounts_communities(): void
    {
        [, $asker, $other, $offerer, $ask] = $this->offerToAskAbout();
        DB::table('users')->where('id', $other->id)->update(['bouncing' => 1]);
        $elsewhere = $this->createTestGroup();
        $this->createMembership($offerer, $elsewhere, ['role' => Membership::ROLE_MODERATOR]);
        DB::table('memberships')->where('userid', $other->id)->update(['groupid' => $elsewhere->id]);
        DB::table('memberships')->where('userid', $offerer->id)->where('groupid', $elsewhere->id)->update(['role' => Membership::ROLE_MEMBER]);

        $this->assertSame([['MergeReferMail', config('freegle.mail.support_addr')]], $ask([$other->id], $asker->id));
    }

    // A moderator may not merge an account that has more access than they do.
    public function test_support_is_asked_when_an_account_outranks_the_volunteer(): void
    {
        [, $asker, $other, , $ask] = $this->offerToAskAbout();
        DB::table('users')->where('id', $other->id)->update(['bouncing' => 1]);
        DB::table('users')->where('id', $asker->id)->update(['systemrole' => User::SYSTEMROLE_SUPPORT]);

        $this->assertSame([['MergeReferMail', config('freegle.mail.support_addr')]], $ask([$other->id], $asker->id));
    }

    public function test_a_volunteer_with_support_access_is_asked_whatever_they_moderate(): void
    {
        [, $asker, $other, $offerer, $ask] = $this->offerToAskAbout(['systemrole' => User::SYSTEMROLE_SUPPORT]);
        DB::table('users')->where('id', $other->id)->update(['bouncing' => 1]);
        DB::table('memberships')->where('userid', $offerer->id)->delete();

        $this->assertSame([['MergeReferMail', $offerer->email_preferred]], $ask([$other->id], $asker->id));
    }

    // The yes and this task are written together, so an offer with no yes means something is wrong.
    public function test_a_check_for_an_offer_with_no_yes_is_an_error(): void
    {
        $asker = $this->createTestUser();
        $other = $this->createTestUser();
        $mergeId = DB::table('merges')->insertGetId(['user1' => $asker->id, 'user2' => $other->id, 'offeredby' => $asker->id]);
        $method = new \ReflectionMethod(\App\Console\Commands\Queue\ProcessBackgroundTasksCommand::class, 'handleEmailMergeCheck');

        $this->expectException(\RuntimeException::class);
        $method->invoke(
            app(\App\Console\Commands\Queue\ProcessBackgroundTasksCommand::class),
            ['merge_id' => $mergeId, 'to' => [$other->id], 'asker' => $asker->id],
            \Mockery::mock(\App\Services\EmailSpoolerService::class)
        );
    }

    public function test_email_merge_check_is_not_sent_once_the_offer_was_turned_down(): void
    {
        Mail::fake();

        $asker = $this->createTestUser();
        $other = $this->createTestUser();
        $mergeId = DB::table('merges')->insertGetId([
            'user1' => $asker->id,
            'user2' => $other->id,
            'offeredby' => $asker->id,
            'uid' => 'testuidcheck2',
            'agreed' => now(),
            'rejected' => now(),
        ]);

        $this->runMergeTask('email_merge_check', ['merge_id' => $mergeId, 'to' => [$other->id], 'asker' => $asker->id]);

        Mail::assertNotSent(\App\Mail\Session\MergeCheckMail::class);
    }

    public function test_email_merge_done_tells_the_kept_and_the_old_address(): void
    {
        Mail::fake();

        $kept = $this->createTestUser(['fullname' => 'Kept']);
        $this->createTestUserEmail($kept, ['preferred' => 1]);

        $this->runMergeTask('email_merge_done', ['merge_id' => 1, 'kept' => $kept->id, 'discarded_email' => 'gone-account@example.com']);

        Mail::assertSent(\App\Mail\Session\MergeDoneMail::class, 2);
        Mail::assertSent(\App\Mail\Session\MergeDoneMail::class, fn ($mail) => $mail->recipientEmail === 'gone-account@example.com');
    }

    public function test_bcc_specific_sends_extra_email_for_message_reject(): void
    {
        Mail::fake();

        $group = $this->createTestGroup();
        $poster = $this->createTestUser();
        $posterEmail = $this->createTestUserEmail($poster, ['preferred' => 1]);
        $mod = $this->createTestUser(['fullname' => 'BCC Test Mod']);
        $this->createMembership($mod, $group, ['role' => Membership::ROLE_MODERATOR]);

        // Create a mod_config with ccrejectto = Specific.
        $configId = DB::table('mod_configs')->insertGetId([
            'name' => 'BCC Test Config',
            'createdby' => $mod->id,
            'ccrejectto' => 'Specific',
            'ccrejectaddr' => 'bcc-archive@example.com',
            'ccfollowupto' => 'Nobody',
            'ccfollowupaddr' => '',
            'ccrejmembto' => 'Nobody',
            'ccrejmembaddr' => '',
            'ccfollmembto' => 'Nobody',
            'ccfollmembaddr' => '',
            'network' => 'Freegle',
        ]);

        // Assign config to the mod's membership.
        DB::table('memberships')
            ->where('userid', $mod->id)
            ->where('groupid', $group->id)
            ->update(['configid' => $configId]);

        $msgId = DB::table('messages')->insertGetId([
            'fromuser' => $poster->id,
            'subject' => 'OFFER: BCC Test',
            'date' => now(),
        ]);
        DB::table('messages_groups')->insert([
            'msgid' => $msgId,
            'groupid' => $group->id,
            'collection' => 'Pending',
        ]);

        DB::table('background_tasks')->insert([
            'task_type' => 'email_message_rejected',
            'data' => json_encode([
                'msgid' => $msgId,
                'byuser' => $mod->id,
                'groupid' => $group->id,
                'subject' => 'Sorry, not suitable',
                'body' => 'Your post does not meet guidelines.',
                'stdmsgid' => 0,
                'action' => 'Reject',
            ]),
            'created_at' => now(),
        ]);

        $mockPush = $this->mock(PushNotificationService::class);
        $mockPush->shouldReceive('notifyGroupMods')->andReturn(0);

        $this->artisan('queue:background-tasks', [
            '--max-iterations' => 1,
            '--sleep' => 0,
        ])->assertSuccessful();

        // Flush the spool so Mail::fake intercepts the actual SMTP send.
        $this->artisan('mail:spool:process')->assertSuccessful();

        // Two emails: one to poster, one BCC.
        Mail::assertSent(ModStdMessageMail::class, 2);

        // Verify BCC copy was sent to the specific address.
        Mail::assertSent(ModStdMessageMail::class, function (ModStdMessageMail $mail) {
            return collect($mail->to)->pluck('address')->contains('bcc-archive@example.com');
        });

        // Verify BCC body has the V1 prefix.
        Mail::assertSent(ModStdMessageMail::class, function (ModStdMessageMail $mail) {
            if (! collect($mail->to)->pluck('address')->contains('bcc-archive@example.com')) {
                return FALSE;
            }
            return str_contains($mail->stdBody, '(This is a BCC of');
        });
    }

    public function test_bcc_me_resolves_to_mod_email_for_member_action(): void
    {
        Mail::fake();

        $group = $this->createTestGroup();
        $member = $this->createTestUser();
        $memberEmail = $this->createTestUserEmail($member, ['preferred' => 1]);
        $mod = $this->createTestUser(['fullname' => 'BCC Me Mod']);
        $this->createMembership($mod, $group, ['role' => Membership::ROLE_MODERATOR]);

        // Create a mod_config with ccfollmembto = Me.
        $configId = DB::table('mod_configs')->insertGetId([
            'name' => 'BCC Me Config',
            'createdby' => $mod->id,
            'ccrejectto' => 'Nobody',
            'ccrejectaddr' => '',
            'ccfollowupto' => 'Nobody',
            'ccfollowupaddr' => '',
            'ccrejmembto' => 'Nobody',
            'ccrejmembaddr' => '',
            'ccfollmembto' => 'Me',
            'ccfollmembaddr' => '',
            'network' => 'Freegle',
        ]);

        DB::table('memberships')
            ->where('userid', $mod->id)
            ->where('groupid', $group->id)
            ->update(['configid' => $configId]);

        DB::table('background_tasks')->insert([
            'task_type' => 'email_mod_stdmsg',
            'data' => json_encode([
                'userid' => $member->id,
                'byuser' => $mod->id,
                'groupid' => $group->id,
                'subject' => 'Location Required',
                'body' => 'Please update your location.',
                'stdmsgid' => 0,
                'action' => 'Leave Approved Member',
            ]),
            'created_at' => now(),
        ]);

        $this->mock(PushNotificationService::class);

        $this->artisan('queue:background-tasks', [
            '--max-iterations' => 1,
            '--sleep' => 0,
        ])->assertSuccessful();

        // Flush the spool so Mail::fake intercepts the actual SMTP send.
        $this->artisan('mail:spool:process')->assertSuccessful();

        // Two emails: one to member, one BCC to the mod.
        Mail::assertSent(ModStdMessageMail::class, 2);

        // The mod's preferred email should be the BCC recipient.
        $modEmail = DB::table('users_emails')
            ->where('userid', $mod->id)
            ->where('preferred', 1)
            ->value('email');

        Mail::assertSent(ModStdMessageMail::class, function (ModStdMessageMail $mail) use ($modEmail) {
            return collect($mail->to)->pluck('address')->contains($modEmail);
        });
    }

    public function test_bcc_nobody_sends_no_extra_email(): void
    {
        Mail::fake();

        $group = $this->createTestGroup();
        $poster = $this->createTestUser();
        $posterEmail = $this->createTestUserEmail($poster, ['preferred' => 1]);
        $mod = $this->createTestUser(['fullname' => 'No BCC Mod']);
        $this->createMembership($mod, $group, ['role' => Membership::ROLE_MODERATOR]);

        // Config with all CC set to Nobody.
        $configId = DB::table('mod_configs')->insertGetId([
            'name' => 'No BCC Config',
            'createdby' => $mod->id,
            'ccrejectto' => 'Nobody',
            'ccrejectaddr' => '',
            'ccfollowupto' => 'Nobody',
            'ccfollowupaddr' => '',
            'ccrejmembto' => 'Nobody',
            'ccrejmembaddr' => '',
            'ccfollmembto' => 'Nobody',
            'ccfollmembaddr' => '',
            'network' => 'Freegle',
        ]);

        DB::table('memberships')
            ->where('userid', $mod->id)
            ->where('groupid', $group->id)
            ->update(['configid' => $configId]);

        $msgId = DB::table('messages')->insertGetId([
            'fromuser' => $poster->id,
            'subject' => 'OFFER: No BCC Test',
            'date' => now(),
        ]);
        DB::table('messages_groups')->insert([
            'msgid' => $msgId,
            'groupid' => $group->id,
            'collection' => 'Pending',
        ]);

        DB::table('background_tasks')->insert([
            'task_type' => 'email_message_rejected',
            'data' => json_encode([
                'msgid' => $msgId,
                'byuser' => $mod->id,
                'groupid' => $group->id,
                'subject' => 'Not suitable',
                'body' => 'Sorry.',
                'stdmsgid' => 0,
                'action' => 'Reject',
            ]),
            'created_at' => now(),
        ]);

        $mockPush = $this->mock(PushNotificationService::class);
        $mockPush->shouldReceive('notifyGroupMods')->andReturn(0);

        $this->artisan('queue:background-tasks', [
            '--max-iterations' => 1,
            '--sleep' => 0,
        ])->assertSuccessful();

        // Flush the spool so Mail::fake intercepts the actual SMTP send.
        $this->artisan('mail:spool:process')->assertSuccessful();

        // Only one email — to the poster. No BCC.
        Mail::assertSent(ModStdMessageMail::class, 1);
    }

    public function test_bcc_groupname_substitution_in_address(): void
    {
        Mail::fake();

        $group = $this->createTestGroup();
        $poster = $this->createTestUser();
        $posterEmail = $this->createTestUserEmail($poster, ['preferred' => 1]);
        $mod = $this->createTestUser(['fullname' => 'Subst Mod']);
        $this->createMembership($mod, $group, ['role' => Membership::ROLE_MODERATOR]);

        // Config with $groupname in the BCC address.
        $configId = DB::table('mod_configs')->insertGetId([
            'name' => 'Groupname BCC Config',
            'createdby' => $mod->id,
            'ccrejectto' => 'Specific',
            'ccrejectaddr' => '$groupname-archive@example.com',
            'ccfollowupto' => 'Nobody',
            'ccfollowupaddr' => '',
            'ccrejmembto' => 'Nobody',
            'ccrejmembaddr' => '',
            'ccfollmembto' => 'Nobody',
            'ccfollmembaddr' => '',
            'network' => 'Freegle',
        ]);

        DB::table('memberships')
            ->where('userid', $mod->id)
            ->where('groupid', $group->id)
            ->update(['configid' => $configId]);

        $msgId = DB::table('messages')->insertGetId([
            'fromuser' => $poster->id,
            'subject' => 'OFFER: Subst Test',
            'date' => now(),
        ]);
        DB::table('messages_groups')->insert([
            'msgid' => $msgId,
            'groupid' => $group->id,
            'collection' => 'Approved',
        ]);

        DB::table('background_tasks')->insert([
            'task_type' => 'email_message_approved',
            'data' => json_encode([
                'msgid' => $msgId,
                'byuser' => $mod->id,
                'groupid' => $group->id,
                'subject' => 'Approved!',
                'body' => 'Your message is approved.',
                'stdmsgid' => 0,
                'action' => 'Approve',
            ]),
            'created_at' => now(),
        ]);

        $mockPush = $this->mock(PushNotificationService::class);
        $mockPush->shouldReceive('notifyGroupMods')->andReturn(0);

        $this->artisan('queue:background-tasks', [
            '--max-iterations' => 1,
            '--sleep' => 0,
        ])->assertSuccessful();

        // Flush the spool so Mail::fake intercepts the actual SMTP send.
        $this->artisan('mail:spool:process')->assertSuccessful();

        // BCC address should have $groupname replaced with the group's nameshort.
        $expectedBcc = $group->nameshort . '-archive@example.com';
        Mail::assertSent(ModStdMessageMail::class, function (ModStdMessageMail $mail) use ($expectedBcc) {
            return collect($mail->to)->pluck('address')->contains($expectedBcc);
        });
    }

    public function test_bcc_config_fallback_to_other_mod_config(): void
    {
        Mail::fake();

        $group = $this->createTestGroup();
        $poster = $this->createTestUser();
        $posterEmail = $this->createTestUserEmail($poster, ['preferred' => 1]);
        $modWithConfig = $this->createTestUser(['fullname' => 'Configured Mod']);
        $modWithoutConfig = $this->createTestUser(['fullname' => 'New Mod']);
        $this->createMembership($modWithConfig, $group, ['role' => Membership::ROLE_OWNER]);
        $this->createMembership($modWithoutConfig, $group, ['role' => Membership::ROLE_MODERATOR]);

        // Only modWithConfig has a config.
        $configId = DB::table('mod_configs')->insertGetId([
            'name' => 'Fallback Config',
            'createdby' => $modWithConfig->id,
            'ccrejectto' => 'Specific',
            'ccrejectaddr' => 'fallback-bcc@example.com',
            'ccfollowupto' => 'Nobody',
            'ccfollowupaddr' => '',
            'ccrejmembto' => 'Nobody',
            'ccrejmembaddr' => '',
            'ccfollmembto' => 'Nobody',
            'ccfollmembaddr' => '',
            'network' => 'Freegle',
        ]);

        DB::table('memberships')
            ->where('userid', $modWithConfig->id)
            ->where('groupid', $group->id)
            ->update(['configid' => $configId]);

        // modWithoutConfig has no configid set — should fall back.
        $msgId = DB::table('messages')->insertGetId([
            'fromuser' => $poster->id,
            'subject' => 'OFFER: Fallback Test',
            'date' => now(),
        ]);
        DB::table('messages_groups')->insert([
            'msgid' => $msgId,
            'groupid' => $group->id,
            'collection' => 'Pending',
        ]);

        DB::table('background_tasks')->insert([
            'task_type' => 'email_message_rejected',
            'data' => json_encode([
                'msgid' => $msgId,
                'byuser' => $modWithoutConfig->id,
                'groupid' => $group->id,
                'subject' => 'Rejected',
                'body' => 'Not allowed.',
                'stdmsgid' => 0,
                'action' => 'Reject',
            ]),
            'created_at' => now(),
        ]);

        $mockPush = $this->mock(PushNotificationService::class);
        $mockPush->shouldReceive('notifyGroupMods')->andReturn(0);

        $this->artisan('queue:background-tasks', [
            '--max-iterations' => 1,
            '--sleep' => 0,
        ])->assertSuccessful();

        // Flush the spool so Mail::fake intercepts the actual SMTP send.
        $this->artisan('mail:spool:process')->assertSuccessful();

        // Should still send BCC using the fallback config from the other mod.
        Mail::assertSent(ModStdMessageMail::class, 2);
        Mail::assertSent(ModStdMessageMail::class, function (ModStdMessageMail $mail) {
            return collect($mail->to)->pluck('address')->contains('fallback-bcc@example.com');
        });
    }

    public function test_freebie_alerts_add_calls_api_for_offer(): void
    {
        $poster = $this->createTestUser();
        $group = $this->createTestGroup();

        $msgId = DB::table('messages')->insertGetId([
            'fromuser' => $poster->id,
            'subject' => 'OFFER: Test sofa',
            'textbody' => 'Free sofa, good condition',
            'type' => 'Offer',
            'lat' => 52.5,
            'lng' => -1.8,
            'date' => now(),
        ]);
        DB::table('messages_groups')->insert([
            'msgid' => $msgId,
            'groupid' => $group->id,
            'collection' => 'Approved',
            'arrival' => now(),
        ]);

        DB::table('background_tasks')->insert([
            'task_type' => 'freebie_alerts_add',
            'data' => json_encode(['msgid' => $msgId]),
            'created_at' => now(),
        ]);

        config(['freegle.freebie_alerts.api_key' => 'test-key-123']);
        config(['freegle.freebie_alerts.api_url' => 'https://api.freebiealerts.app']);

        \Illuminate\Support\Facades\Http::fake([
            'api.freebiealerts.app/freegle/post/create' => \Illuminate\Support\Facades\Http::response(['success' => true], 200),
        ]);

        $this->mock(PushNotificationService::class);

        $this->artisan('queue:background-tasks', [
            '--max-iterations' => 1,
            '--sleep' => 0,
        ])->assertSuccessful();

        // Flush the spool so Mail::fake intercepts the actual SMTP send.
        $this->artisan('mail:spool:process')->assertSuccessful();

        \Illuminate\Support\Facades\Http::assertSent(function ($request) {
            return str_contains($request->url(), '/freegle/post/create')
                && $request->header('Key')[0] === 'test-key-123';
        });

        $task = DB::table('background_tasks')->where('task_type', 'freebie_alerts_add')->first();
        $this->assertNotNull($task->processed_at);
    }

    public function test_freebie_alerts_add_sends_the_point_the_site_shows(): void
    {
        config(['freegle.location_blur_key' => 'a key for the tests']);
        $poster = $this->createTestUser();
        $group = $this->createTestGroup();

        $msgId = DB::table('messages')->insertGetId([
            'fromuser' => $poster->id,
            'subject' => 'OFFER: Test chair',
            'textbody' => 'Free chair',
            'type' => 'Offer',
            'lat' => 52.5,
            'lng' => -1.8,
            'date' => now(),
        ]);
        DB::table('messages_groups')->insert([
            'msgid' => $msgId,
            'groupid' => $group->id,
            'collection' => 'Approved',
            'arrival' => now(),
        ]);
        DB::table('background_tasks')->insert([
            'task_type' => 'freebie_alerts_add',
            'data' => json_encode(['msgid' => $msgId]),
            'created_at' => now(),
        ]);

        config(['freegle.freebie_alerts.api_key' => 'test-key-123']);
        config(['freegle.freebie_alerts.api_url' => 'https://api.freebiealerts.app']);
        \Illuminate\Support\Facades\Http::fake([
            'api.freebiealerts.app/freegle/post/create' => \Illuminate\Support\Facades\Http::response(['success' => true], 200),
        ]);
        $this->mock(PushNotificationService::class);

        $this->artisan('queue:background-tasks', ['--max-iterations' => 1, '--sleep' => 0])->assertSuccessful();

        // Rounded as the API rounds the point it shows.
        [$lat, $lng] = array_map(fn ($v) => round($v, 3), \App\Support\LocationBlur::point($poster->id, 52.5, -1.8));
        $this->assertNotEquals([52.5, -1.8], [$lat, $lng]);
        \Illuminate\Support\Facades\Http::assertSent(function ($request) use ($lat, $lng) {
            return str_contains($request->url(), '/freegle/post/create')
                && (float) $request['latitude'] === $lat && (float) $request['longitude'] === $lng;
        });
    }

    public function test_freebie_alerts_add_skips_wanted_messages(): void
    {
        $poster = $this->createTestUser();
        $group = $this->createTestGroup();

        $msgId = DB::table('messages')->insertGetId([
            'fromuser' => $poster->id,
            'subject' => 'WANTED: Test sofa',
            'type' => 'Wanted',
            'lat' => 52.5,
            'lng' => -1.8,
            'date' => now(),
        ]);
        DB::table('messages_groups')->insert([
            'msgid' => $msgId,
            'groupid' => $group->id,
            'collection' => 'Approved',
        ]);

        DB::table('background_tasks')->insert([
            'task_type' => 'freebie_alerts_add',
            'data' => json_encode(['msgid' => $msgId]),
            'created_at' => now(),
        ]);

        config(['freegle.freebie_alerts.api_key' => 'test-key-123']);

        \Illuminate\Support\Facades\Http::fake();

        $this->mock(PushNotificationService::class);

        $this->artisan('queue:background-tasks', [
            '--max-iterations' => 1,
            '--sleep' => 0,
        ])->assertSuccessful();

        // Flush the spool so Mail::fake intercepts the actual SMTP send.
        $this->artisan('mail:spool:process')->assertSuccessful();

        // No HTTP call should be made for Wanted messages.
        \Illuminate\Support\Facades\Http::assertNothingSent();
    }

    public function test_freebie_alerts_add_skips_when_no_api_key(): void
    {
        $poster = $this->createTestUser();
        $group = $this->createTestGroup();

        $msgId = DB::table('messages')->insertGetId([
            'fromuser' => $poster->id,
            'subject' => 'OFFER: Test sofa',
            'type' => 'Offer',
            'lat' => 52.5,
            'lng' => -1.8,
            'date' => now(),
        ]);
        DB::table('messages_groups')->insert([
            'msgid' => $msgId,
            'groupid' => $group->id,
            'collection' => 'Approved',
        ]);

        DB::table('background_tasks')->insert([
            'task_type' => 'freebie_alerts_add',
            'data' => json_encode(['msgid' => $msgId]),
            'created_at' => now(),
        ]);

        config(['freegle.freebie_alerts.api_key' => '']);

        \Illuminate\Support\Facades\Http::fake();

        $this->mock(PushNotificationService::class);

        $this->artisan('queue:background-tasks', [
            '--max-iterations' => 1,
            '--sleep' => 0,
        ])->assertSuccessful();

        // Flush the spool so Mail::fake intercepts the actual SMTP send.
        $this->artisan('mail:spool:process')->assertSuccessful();

        // No HTTP call when API key is empty.
        \Illuminate\Support\Facades\Http::assertNothingSent();
    }

    public function test_freebie_alerts_add_skips_messages_with_outcome(): void
    {
        $poster = $this->createTestUser();
        $group = $this->createTestGroup();

        $msgId = DB::table('messages')->insertGetId([
            'fromuser' => $poster->id,
            'subject' => 'OFFER: Test sofa',
            'type' => 'Offer',
            'lat' => 52.5,
            'lng' => -1.8,
            'date' => now(),
        ]);
        DB::table('messages_groups')->insert([
            'msgid' => $msgId,
            'groupid' => $group->id,
            'collection' => 'Approved',
        ]);
        DB::table('messages_outcomes')->insert([
            'msgid' => $msgId,
            'outcome' => 'Taken',
        ]);

        DB::table('background_tasks')->insert([
            'task_type' => 'freebie_alerts_add',
            'data' => json_encode(['msgid' => $msgId]),
            'created_at' => now(),
        ]);

        config(['freegle.freebie_alerts.api_key' => 'test-key-123']);

        \Illuminate\Support\Facades\Http::fake();

        $this->mock(PushNotificationService::class);

        $this->artisan('queue:background-tasks', [
            '--max-iterations' => 1,
            '--sleep' => 0,
        ])->assertSuccessful();

        // Flush the spool so Mail::fake intercepts the actual SMTP send.
        $this->artisan('mail:spool:process')->assertSuccessful();

        \Illuminate\Support\Facades\Http::assertNothingSent();
    }

    public function test_freebie_alerts_add_sends_an_automatically_split_post_without_its_crops(): void
    {
        // Bulk items made by the auto-splitter do not make a clearance: the post goes to the
        // partners like any Offer. Its item crops stay behind, or the photo they were cut
        // from would arrive several times over.
        $poster = $this->createTestUser();
        $group = $this->createTestGroup();

        $msgId = DB::table('messages')->insertGetId([
            'fromuser' => $poster->id,
            'subject'  => 'OFFER: Sofa and two chairs',
            'textbody' => 'A sofa and two kitchen chairs.',
            'type'     => 'Offer',
            'lat'      => 52.5,
            'lng'      => -1.8,
            'date'     => now(),
        ]);
        DB::table('messages_groups')->insert([
            'msgid'      => $msgId,
            'groupid'    => $group->id,
            'collection' => 'Approved',
            'arrival'    => now(),
        ]);
        DB::table('messages_bulk_items')->insert([
            ['msgid' => $msgId, 'position' => 0, 'name' => 'Sofa', 'quantity' => 1, 'condition' => 'Unknown'],
            ['msgid' => $msgId, 'position' => 1, 'name' => 'Chairs', 'quantity' => 2, 'condition' => 'Unknown'],
        ]);
        DB::table('messages_autosplit')->insert(['msgid' => $msgId, 'state' => 'Split', 'kind' => 'several_items']);
        $photo = DB::table('messages_attachments')->insertGetId(['msgid' => $msgId, 'externaluid' => 'freegletusd-both', 'externalmods' => '{}', 'contenttype' => 'image/jpeg']);
        $crop = DB::table('messages_attachments')->insertGetId(['msgid' => $msgId, 'externaluid' => 'freegletusd-both', 'externalmods' => '{"cx":1,"cy":2,"cw":300,"ch":200,"fw":800,"fh":600,"precrop":true}', 'contenttype' => 'image/jpeg']);

        DB::table('background_tasks')->insert([
            'task_type'  => 'freebie_alerts_add',
            'data'       => json_encode(['msgid' => $msgId]),
            'created_at' => now(),
        ]);

        config(['freegle.freebie_alerts.api_key' => 'test-key-123']);
        config(['freegle.freebie_alerts.api_url' => 'https://api.freebiealerts.app']);

        \Illuminate\Support\Facades\Http::fake([
            'api.freebiealerts.app/freegle/post/create' => \Illuminate\Support\Facades\Http::response(['success' => true], 200),
        ]);

        $this->mock(PushNotificationService::class);

        $this->artisan('queue:background-tasks', [
            '--max-iterations' => 1,
            '--sleep'          => 0,
        ])->assertSuccessful();

        $this->artisan('mail:spool:process')->assertSuccessful();

        \Illuminate\Support\Facades\Http::assertSent(function ($request) use ($photo, $crop) {
            return str_contains($request->url(), '/freegle/post/create')
                && str_contains($request['images'], "timg_{$photo}.jpg")
                && ! str_contains($request['images'], "timg_{$crop}.jpg");
        });
    }

    public function test_freebie_alerts_add_skips_clearance_posts(): void
    {
        // Defense-in-depth: even if a freebie_alerts_add task was somehow enqueued for a
        // clearance/bulk-offer post, the handler must not call freebiealerts.app.
        $poster = $this->createTestUser();
        $group = $this->createTestGroup();

        $msgId = DB::table('messages')->insertGetId([
            'fromuser' => $poster->id,
            'subject'  => 'OFFER: Office Clearance',
            'textbody' => 'Desks and chairs available.',
            'type'     => 'Offer',
            'lat'      => 52.5,
            'lng'      => -1.8,
            'date'     => now(),
        ]);
        DB::table('messages_groups')->insert([
            'msgid'      => $msgId,
            'groupid'    => $group->id,
            'collection' => 'Approved',
            'arrival'    => now(),
        ]);
        // Mark as a clearance post.
        DB::table('messages_bulk_items')->insert([
            'msgid'     => $msgId,
            'position'  => 0,
            'name'      => 'Office desk',
            'quantity'  => 2,
            'condition' => 'Good',
        ]);

        DB::table('background_tasks')->insert([
            'task_type'  => 'freebie_alerts_add',
            'data'       => json_encode(['msgid' => $msgId]),
            'created_at' => now(),
        ]);

        config(['freegle.freebie_alerts.api_key' => 'test-key-123']);
        config(['freegle.freebie_alerts.api_url' => 'https://api.freebiealerts.app']);

        \Illuminate\Support\Facades\Http::fake();

        $this->mock(PushNotificationService::class);

        $this->artisan('queue:background-tasks', [
            '--max-iterations' => 1,
            '--sleep'          => 0,
        ])->assertSuccessful();

        // Flush the spool so Mail::fake intercepts the actual SMTP send.
        $this->artisan('mail:spool:process')->assertSuccessful();

        // No HTTP call should be made for clearance posts.
        \Illuminate\Support\Facades\Http::assertNothingSent();
    }

    public function test_freebie_alerts_remove_calls_api(): void
    {
        $msgId = 99999;

        DB::table('background_tasks')->insert([
            'task_type' => 'freebie_alerts_remove',
            'data' => json_encode(['msgid' => $msgId]),
            'created_at' => now(),
        ]);

        config(['freegle.freebie_alerts.api_key' => 'test-key-123']);
        config(['freegle.freebie_alerts.api_url' => 'https://api.freebiealerts.app']);

        \Illuminate\Support\Facades\Http::fake([
            "api.freebiealerts.app/freegle/post/{$msgId}/delete" => \Illuminate\Support\Facades\Http::response([], 200),
        ]);

        $this->mock(PushNotificationService::class);

        $this->artisan('queue:background-tasks', [
            '--max-iterations' => 1,
            '--sleep' => 0,
        ])->assertSuccessful();

        // Flush the spool so Mail::fake intercepts the actual SMTP send.
        $this->artisan('mail:spool:process')->assertSuccessful();

        \Illuminate\Support\Facades\Http::assertSent(function ($request) use ($msgId) {
            return str_contains($request->url(), "/freegle/post/{$msgId}/delete")
                && $request->header('Key')[0] === 'test-key-123';
        });

        $task = DB::table('background_tasks')->where('task_type', 'freebie_alerts_remove')->first();
        $this->assertNotNull($task->processed_at);
    }

    public function test_freebie_alerts_remove_skips_when_no_api_key(): void
    {
        DB::table('background_tasks')->insert([
            'task_type' => 'freebie_alerts_remove',
            'data' => json_encode(['msgid' => 99999]),
            'created_at' => now(),
        ]);

        config(['freegle.freebie_alerts.api_key' => '']);

        \Illuminate\Support\Facades\Http::fake();

        $this->mock(PushNotificationService::class);

        $this->artisan('queue:background-tasks', [
            '--max-iterations' => 1,
            '--sleep' => 0,
        ])->assertSuccessful();

        // Flush the spool so Mail::fake intercepts the actual SMTP send.
        $this->artisan('mail:spool:process')->assertSuccessful();

        \Illuminate\Support\Facades\Http::assertNothingSent();
    }

    private function createLiveOfferForPostFeeds(): int
    {
        $poster = $this->createTestUser();
        $group = $this->createTestGroup();

        $msgId = DB::table('messages')->insertGetId([
            'fromuser' => $poster->id,
            'subject' => 'OFFER: Test sofa',
            'textbody' => 'Free sofa, good condition',
            'type' => 'Offer',
            'lat' => 52.5,
            'lng' => -1.8,
            'date' => now(),
        ]);
        DB::table('messages_groups')->insert([
            'msgid' => $msgId,
            'groupid' => $group->id,
            'collection' => 'Approved',
            'arrival' => '2026-10-15 18:30:00',
        ]);

        return $msgId;
    }

    private function runBackgroundTasksOnce(): void
    {
        $this->mock(PushNotificationService::class);

        $this->artisan('queue:background-tasks', [
            '--max-iterations' => 1,
            '--sleep' => 0,
        ])->assertSuccessful();
    }

    public function test_post_feed_add_sends_the_offer_to_yeybu(): void
    {
        $msgId = $this->createLiveOfferForPostFeeds();

        DB::table('background_tasks')->insert([
            'task_type' => 'freebie_alerts_add',
            'data' => json_encode(['msgid' => $msgId]),
            'created_at' => now(),
        ]);

        config(['freegle.freebie_alerts.api_key' => '']);
        config(['freegle.yeybu.api_key' => 'yeybu-key']);
        config(['freegle.yeybu.api_url' => 'https://db.yeybu.com/feeds/v1']);

        \Illuminate\Support\Facades\Http::fake([
            'db.yeybu.com/*' => \Illuminate\Support\Facades\Http::response([], 200),
        ]);

        $this->runBackgroundTasksOnce();

        \Illuminate\Support\Facades\Http::assertSentCount(1);
        [$request] = \Illuminate\Support\Facades\Http::recorded()[0];
        $this->assertSame('https://db.yeybu.com/feeds/v1/freegle/post/create', $request->url());
        $this->assertSame('yeybu-key', $request->header('Key')[0]);
        $this->assertSame($msgId, $request['id']);
        $this->assertSame('OFFER: Test sofa', $request['title']);
        $this->assertSame('Free sofa, good condition', $request['description']);
        $this->assertEquals(52.5, (float) $request['latitude']);
        $this->assertEquals(-1.8, (float) $request['longitude']);
        $this->assertSame('', $request['images']);
        $this->assertSame('2026-10-15 18:30:00', $request['created_at']);
    }

    public function test_post_feed_add_sends_to_every_configured_partner_even_if_one_fails(): void
    {
        $msgId = $this->createLiveOfferForPostFeeds();

        DB::table('background_tasks')->insert([
            'task_type' => 'freebie_alerts_add',
            'data' => json_encode(['msgid' => $msgId]),
            'created_at' => now(),
        ]);

        config(['freegle.freebie_alerts.api_key' => 'fa-key']);
        config(['freegle.freebie_alerts.api_url' => 'https://api.freebiealerts.app']);
        config(['freegle.yeybu.api_key' => 'yeybu-key']);
        config(['freegle.yeybu.api_url' => 'https://db.yeybu.com/feeds/v1']);

        \Illuminate\Support\Facades\Http::fake([
            'api.freebiealerts.app/*' => \Illuminate\Support\Facades\Http::response([], 500),
            'db.yeybu.com/*' => \Illuminate\Support\Facades\Http::response([], 200),
        ]);

        $this->runBackgroundTasksOnce();

        \Illuminate\Support\Facades\Http::assertSent(fn ($request) => $request->url() === 'https://api.freebiealerts.app/freegle/post/create'
            && $request->header('Key')[0] === 'fa-key');
        \Illuminate\Support\Facades\Http::assertSent(fn ($request) => $request->url() === 'https://db.yeybu.com/feeds/v1/freegle/post/create'
            && $request->header('Key')[0] === 'yeybu-key');

        $task = DB::table('background_tasks')->where('task_type', 'freebie_alerts_add')->first();
        $this->assertNotNull($task->processed_at);
    }

    public function test_post_feed_remove_deletes_the_post_from_yeybu(): void
    {
        $msgId = 99999;

        DB::table('background_tasks')->insert([
            'task_type' => 'freebie_alerts_remove',
            'data' => json_encode(['msgid' => $msgId]),
            'created_at' => now(),
        ]);

        config(['freegle.freebie_alerts.api_key' => 'fa-key']);
        config(['freegle.freebie_alerts.api_url' => 'https://api.freebiealerts.app']);
        config(['freegle.yeybu.api_key' => 'yeybu-key']);
        config(['freegle.yeybu.api_url' => 'https://db.yeybu.com/feeds/v1']);

        \Illuminate\Support\Facades\Http::fake([
            'api.freebiealerts.app/*' => \Illuminate\Support\Facades\Http::response([], 200),
            'db.yeybu.com/*' => \Illuminate\Support\Facades\Http::response([], 200),
        ]);

        $this->runBackgroundTasksOnce();

        \Illuminate\Support\Facades\Http::assertSentCount(2);
        \Illuminate\Support\Facades\Http::assertSent(fn ($request) => $request->url() === "https://db.yeybu.com/feeds/v1/freegle/post/{$msgId}/delete"
            && $request->header('Key')[0] === 'yeybu-key'
            && $request->body() === '');
    }

    public function test_post_feed_skips_yeybu_when_no_key(): void
    {
        $msgId = $this->createLiveOfferForPostFeeds();

        DB::table('background_tasks')->insert([
            'task_type' => 'freebie_alerts_add',
            'data' => json_encode(['msgid' => $msgId]),
            'created_at' => now(),
        ]);

        config(['freegle.freebie_alerts.api_key' => '']);
        config(['freegle.yeybu.api_key' => '']);

        \Illuminate\Support\Facades\Http::fake();

        $this->runBackgroundTasksOnce();

        \Illuminate\Support\Facades\Http::assertNothingSent();
    }

    public function test_handle_fatal_shutdown_does_nothing_for_null_error(): void
    {
        $command = $this->app->make(\App\Console\Commands\Queue\ProcessBackgroundTasksCommand::class);

        \Illuminate\Support\Facades\Log::shouldReceive('critical')->never();

        $command->handleFatalShutdown(null);
    }

    public function test_handle_fatal_shutdown_does_nothing_for_non_fatal_error(): void
    {
        $command = $this->app->make(\App\Console\Commands\Queue\ProcessBackgroundTasksCommand::class);

        \Illuminate\Support\Facades\Log::shouldReceive('critical')->never();

        $command->handleFatalShutdown([
            'type' => E_WARNING,
            'message' => 'Some warning',
            'file' => '/app/foo.php',
            'line' => 42,
        ]);
    }

    public function test_handle_fatal_shutdown_logs_and_skips_sentry_when_not_bound(): void
    {
        $command = $this->app->make(\App\Console\Commands\Queue\ProcessBackgroundTasksCommand::class);

        \Illuminate\Support\Facades\Log::shouldReceive('critical')
            ->once()
            ->withArgs(function (string $message, array $context) {
                return str_contains($message, 'Fatal error in queue:background-tasks')
                    && str_contains($message, 'Allowed memory size')
                    && str_contains($message, '/app/Service.php:99');
            });

        $command->handleFatalShutdown([
            'type' => E_ERROR,
            'message' => 'Allowed memory size of 134217728 bytes exhausted',
            'file' => '/app/Service.php',
            'line' => 99,
        ]);
    }

    public function test_user_forget_task_forgets_user(): void
    {
        $user = $this->createTestUser();

        $taskId = DB::table('background_tasks')->insertGetId([
            'task_type'  => 'user_forget',
            'data'       => json_encode(['user_id' => $user->id, 'reason' => 'Support purge']),
            'created_at' => now(),
        ]);

        $this->artisan('queue:background-tasks', ['--max-iterations' => 1]);

        // Task should be marked processed.
        $task = DB::table('background_tasks')->find($taskId);
        $this->assertNotNull($task->processed_at, 'Task should be marked as processed');
        $this->assertNull($task->failed_at, 'Task should not be marked as failed');

        // User personal data should be wiped.
        $updated = DB::table('users')->where('id', $user->id)->first();
        $this->assertNull($updated->firstname);
        $this->assertEquals("Deleted User #{$user->id}", $updated->fullname);
        $this->assertNotNull($updated->forgotten);
    }

    public function test_user_forget_task_records_error_without_user_id(): void
    {
        $taskId = DB::table('background_tasks')->insertGetId([
            'task_type'  => 'user_forget',
            'data'       => json_encode(['reason' => 'Support purge']),
            'created_at' => now(),
        ]);

        $this->artisan('queue:background-tasks', ['--max-iterations' => 1]);

        $task = DB::table('background_tasks')->find($taskId);
        $this->assertNull($task->processed_at, 'Task with missing user_id should not be processed successfully');
        $this->assertNotNull($task->error_message, 'Task with missing user_id should record an error message');
        $this->assertStringContainsString('user_id', $task->error_message);
    }

    public function test_tn_sync_command_task_passes_local_testing_flag(): void
    {
        // When local_testing is true in the task data, tn:sync must use fixture files
        // and never hit the live TN API. preventStrayRequests() enforces this: any
        // unexpected Http call will throw, failing the test.
        config([
            'freegle.trashnothing.api_base_url' => 'https://trashnothing.com/fd/api',
            'freegle.trashnothing.sync_date_file' => sys_get_temp_dir() . '/tn_sync_test_' . uniqid() . '.txt',
        ]);

        Http::preventStrayRequests();

        $taskId = DB::table('background_tasks')->insertGetId([
            'task_type' => 'tn_sync_command',
            'data' => json_encode([
                'from' => '2026-01-01T00:00:00Z',
                'to' => '2026-01-02T00:00:00Z',
                'local_testing' => true,
            ]),
            'created_at' => now(),
        ]);

        $this->artisan('queue:background-tasks', ['--max-iterations' => 1]);

        $task = DB::table('background_tasks')->find($taskId);
        $this->assertNotNull($task->processed_at, 'Task should be processed when local_testing is true');
        $this->assertNull($task->failed_at, 'Task should not fail when local_testing is true');
    }

    public function test_tn_sync_command_task_without_local_testing_calls_http(): void
    {
        // When local_testing is absent the command must hit the TN API.
        // Fake the Http calls to avoid real network requests.
        config([
            'freegle.trashnothing.api_base_url' => 'https://trashnothing.com/fd/api',
            'freegle.trashnothing.sync_date_file' => sys_get_temp_dir() . '/tn_sync_test_' . uniqid() . '.txt',
        ]);

        Http::fake([
            '*/ratings*' => Http::response(['ratings' => []], 200),
            '*/user-changes*' => Http::response(['changes' => []], 200),
        ]);

        $taskId = DB::table('background_tasks')->insertGetId([
            'task_type' => 'tn_sync_command',
            'data' => json_encode([
                'from' => '2026-01-01T00:00:00Z',
                'to' => '2026-01-02T00:00:00Z',
            ]),
            'created_at' => now(),
        ]);

        $this->artisan('queue:background-tasks', ['--max-iterations' => 1]);

        $task = DB::table('background_tasks')->find($taskId);
        $this->assertNotNull($task->processed_at, 'Task should be processed without local_testing');
        $this->assertNull($task->failed_at, 'Task should not fail without local_testing');
        Http::assertSent(fn ($request) => str_contains((string) $request->url(), 'ratings'));
    }

    /**
     * A TN post placed on a Freegle community its poster never chose carries no agreement
     * to hear from that community's volunteers. ModTools offers no standard messages for
     * one and the Go API refuses them, so a task arriving here with content came from a
     * stale client - and must still send the poster nothing.
     */
    public function test_mod_stdmsg_on_an_unaddressed_tn_post_sends_the_poster_nothing(): void
    {
        Mail::fake();

        $group = $this->createTestGroup();
        $poster = $this->createTestUser();
        $this->createTestUserEmail($poster, ['preferred' => 1]);
        $mod = $this->createTestUser(['fullname' => 'Test Moderator']);

        $msgId = DB::table('messages')->insertGetId([
            'fromuser' => $poster->id,
            'subject' => 'OFFER: Test item',
            'date' => now(),
        ]);
        DB::table('messages_groups')->insert([
            'msgid' => $msgId,
            'groupid' => $group->id,
            'collection' => 'Approved',
            'rippled_in' => 0,
            'mod_messaging_allowed' => 0,
        ]);

        DB::table('background_tasks')->insert([
            'task_type' => 'email_message_approved',
            'data' => json_encode([
                'msgid' => $msgId,
                'byuser' => $mod->id,
                'groupid' => $group->id,
                'subject' => 'About your post',
                'body' => 'Please add a photo.',
            ]),
            'created_at' => now(),
        ]);

        $mockPush = $this->mock(PushNotificationService::class);
        $mockPush->shouldReceive('notifyGroupMods')->once()->with($group->id)->andReturn(0);

        $this->artisan('queue:background-tasks', [
            '--max-iterations' => 1,
            '--sleep' => 0,
        ])->assertSuccessful();
        $this->artisan('mail:spool:process')->assertSuccessful();

        Mail::assertNotSent(ModStdMessageMail::class);

        // No modmail thread with them either - that is the relationship they never agreed to.
        $this->assertDatabaseMissing('chat_rooms', [
            'user1' => $poster->id,
            'groupid' => $group->id,
            'chattype' => 'User2Mod',
        ]);

        // The moderator's own audit trail still stands: the action happened, only the
        // message to the poster did not.
        $this->assertDatabaseHas('logs', [
            'type' => 'Message',
            'subtype' => 'Approved',
            'msgid' => $msgId,
            'byuser' => $mod->id,
        ]);

        $task = DB::table('background_tasks')->first();
        $this->assertNotNull($task->processed_at);
        $this->assertNull($task->failed_at);
    }

    /**
     * An ordinary post by the same kind of poster is unaffected - the rule is about the
     * post nobody chose, not about Trash Nothing.
     */
    public function test_mod_stdmsg_still_reaches_the_poster_of_an_ordinary_post(): void
    {
        Mail::fake();

        $group = $this->createTestGroup();
        $poster = $this->createTestUser();
        $this->createTestUserEmail($poster, ['preferred' => 1]);
        $mod = $this->createTestUser(['fullname' => 'Test Moderator']);

        $msgId = DB::table('messages')->insertGetId([
            'fromuser' => $poster->id,
            'subject' => 'OFFER: Test item',
            'date' => now(),
        ]);
        DB::table('messages_groups')->insert([
            'msgid' => $msgId,
            'groupid' => $group->id,
            'collection' => 'Approved',
            'rippled_in' => 0,
            'mod_messaging_allowed' => 1,
        ]);

        DB::table('background_tasks')->insert([
            'task_type' => 'email_message_approved',
            'data' => json_encode([
                'msgid' => $msgId,
                'byuser' => $mod->id,
                'groupid' => $group->id,
                'subject' => 'About your post',
                'body' => 'Please add a photo.',
            ]),
            'created_at' => now(),
        ]);

        $mockPush = $this->mock(PushNotificationService::class);
        $mockPush->shouldReceive('notifyGroupMods')->once()->with($group->id)->andReturn(0);

        $this->artisan('queue:background-tasks', [
            '--max-iterations' => 1,
            '--sleep' => 0,
        ])->assertSuccessful();
        $this->artisan('mail:spool:process')->assertSuccessful();

        Mail::assertSent(ModStdMessageMail::class);
    }

    /**
     * The member-level half: a TrashNothing member hears from a group's volunteers only
     * through a membership of that group they chose. A placement, or no membership because
     * they left, gets nothing. Anyone who is not a TrashNothing member is unaffected.
     */
    public function test_mod_stdmsg_for_member_needs_a_membership_a_tn_member_chose(): void
    {
        Mail::fake();

        $group = $this->createTestGroup();
        $mod = $this->createTestUser(['fullname' => 'Test Moderator']);

        $placed = $this->createTestUser(['tnuserid' => random_int(900000000, 999999999)]);
        $this->createTestUserEmail($placed, ['preferred' => 1]);
        $this->createMembership($placed, $group, ['implicit' => 1, 'added_origin' => Membership::ADDED_ORIGIN_TN_UNADDRESSED]);

        $left = $this->createTestUser(['tnuserid' => random_int(900000000, 999999999)]);
        $this->createTestUserEmail($left, ['preferred' => 1]);

        $chose = $this->createTestUser(['tnuserid' => random_int(900000000, 999999999)]);
        $this->createTestUserEmail($chose, ['preferred' => 1]);
        $this->createMembership($chose, $group);

        $ordinary = $this->createTestUser();
        $this->createTestUserEmail($ordinary, ['preferred' => 1]);

        foreach ([$placed, $left, $chose, $ordinary] as $target) {
            DB::table('background_tasks')->insert([
                'task_type' => 'email_mod_stdmsg',
                'data' => json_encode([
                    'userid' => $target->id,
                    'byuser' => $mod->id,
                    'groupid' => $group->id,
                    'subject' => 'A note from your volunteers',
                    'body' => 'Hello there, could you add a postcode please?',
                    'action' => 'Leave Approved Member',
                    'stdmsgid' => 0,
                ]),
                'created_at' => now(),
            ]);
        }

        $this->mock(PushNotificationService::class);

        $this->artisan('queue:background-tasks', [
            '--max-iterations' => 4,
            '--sleep' => 0,
        ])->assertSuccessful();
        $this->artisan('mail:spool:process')->assertSuccessful();

        $recipients = [];
        Mail::assertSent(ModStdMessageMail::class, function (ModStdMessageMail $mail) use (&$recipients) {
            $recipients[] = $mail->recipientUserId;
            return TRUE;
        });
        sort($recipients);
        $expected = [$chose->id, $ordinary->id];
        sort($expected);
        $this->assertSame($expected, $recipients);
    }

    /**
     * Reject and Delete Approved Member delete the membership and then queue the note that
     * explains it, so by the time this runs the member has no membership and the check
     * would refuse every one. The API decides before it deletes and says so in the task:
     * `modsmaycontact` is the answer then, whatever the table says now.
     */
    public function test_mod_stdmsg_for_a_removed_tn_member_follows_the_decision_the_api_recorded(): void
    {
        Mail::fake();

        $group = $this->createTestGroup();
        $mod = $this->createTestUser(['fullname' => 'Test Moderator']);

        $contactable = $this->createTestUser(['tnuserid' => random_int(900000000, 999999999)]);
        $this->createTestUserEmail($contactable, ['preferred' => 1]);

        $notContactable = $this->createTestUser(['tnuserid' => random_int(900000000, 999999999)]);
        $this->createTestUserEmail($notContactable, ['preferred' => 1]);

        // Neither has a membership: the action removed it.
        foreach ([[$contactable, true], [$notContactable, false]] as [$target, $mayContact]) {
            DB::table('background_tasks')->insert([
                'task_type' => 'email_mod_stdmsg',
                'data' => json_encode([
                    'userid' => $target->id,
                    'byuser' => $mod->id,
                    'groupid' => $group->id,
                    'subject' => 'Your membership',
                    'body' => 'We have removed you from the community.',
                    'action' => 'Delete Approved Member',
                    'stdmsgid' => 0,
                    'notifyposter' => 1,
                    'modsmaycontact' => $mayContact,
                ]),
                'created_at' => now(),
            ]);
        }

        $this->mock(PushNotificationService::class);

        $this->artisan('queue:background-tasks', [
            '--max-iterations' => 2,
            '--sleep' => 0,
        ])->assertSuccessful();
        $this->artisan('mail:spool:process')->assertSuccessful();

        $recipients = [];
        Mail::assertSent(ModStdMessageMail::class, function (ModStdMessageMail $mail) use (&$recipients) {
            $recipients[] = $mail->recipientUserId;
            return TRUE;
        });
        $this->assertSame([$contactable->id], $recipients);
    }

    /**
     * A task queued before the API recorded its decision has no `modsmaycontact`, and so
     * does every action that leaves the membership in place. Those still ask the table.
     */
    public function test_mod_stdmsg_without_a_recorded_decision_still_asks_the_membership(): void
    {
        Mail::fake();

        $group = $this->createTestGroup();
        $mod = $this->createTestUser(['fullname' => 'Test Moderator']);

        $left = $this->createTestUser(['tnuserid' => random_int(900000000, 999999999)]);
        $this->createTestUserEmail($left, ['preferred' => 1]);

        $chose = $this->createTestUser(['tnuserid' => random_int(900000000, 999999999)]);
        $this->createTestUserEmail($chose, ['preferred' => 1]);
        $this->createMembership($chose, $group);

        foreach ([$left, $chose] as $target) {
            DB::table('background_tasks')->insert([
                'task_type' => 'email_mod_stdmsg',
                'data' => json_encode([
                    'userid' => $target->id,
                    'byuser' => $mod->id,
                    'groupid' => $group->id,
                    'subject' => 'Your membership',
                    'body' => 'A note from your volunteers.',
                    'action' => 'Delete Approved Member',
                    'stdmsgid' => 0,
                ]),
                'created_at' => now(),
            ]);
        }

        $this->mock(PushNotificationService::class);

        $this->artisan('queue:background-tasks', [
            '--max-iterations' => 2,
            '--sleep' => 0,
        ])->assertSuccessful();
        $this->artisan('mail:spool:process')->assertSuccessful();

        $recipients = [];
        Mail::assertSent(ModStdMessageMail::class, function (ModStdMessageMail $mail) use (&$recipients) {
            $recipients[] = $mail->recipientUserId;
            return TRUE;
        });
        $this->assertSame([$chose->id], $recipients);
    }

    /**
     * Support and Admin act for Freegle as a whole, so the TrashNothing contact rule does not
     * stop their mail.
     */
    public function test_mod_stdmsg_from_support_reaches_a_tn_member_who_did_not_choose_the_group(): void
    {
        Mail::fake();

        $group = $this->createTestGroup();
        $support = $this->createTestUser(['fullname' => 'Support Volunteer', 'systemrole' => User::SYSTEMROLE_SUPPORT]);
        $placed = $this->createTestUser(['tnuserid' => random_int(900000000, 999999999)]);
        $this->createTestUserEmail($placed, ['preferred' => 1]);
        $this->createMembership($placed, $group, ['implicit' => 1, 'added_origin' => Membership::ADDED_ORIGIN_TN_UNADDRESSED]);

        DB::table('background_tasks')->insert([
            'task_type' => 'email_mod_stdmsg',
            'data' => json_encode([
                'userid' => $placed->id,
                'byuser' => $support->id,
                'groupid' => $group->id,
                'subject' => 'A note from Support',
                'body' => 'Hello, this is Freegle Support.',
                'action' => 'Leave Approved Member',
                'stdmsgid' => 0,
            ]),
            'created_at' => now(),
        ]);

        $this->mock(PushNotificationService::class);

        $this->artisan('queue:background-tasks', [
            '--max-iterations' => 1,
            '--sleep' => 0,
        ])->assertSuccessful();
        $this->artisan('mail:spool:process')->assertSuccessful();

        Mail::assertSent(ModStdMessageMail::class, fn (ModStdMessageMail $mail) => $mail->recipientUserId === $placed->id);
    }

    /**
     * A standard message about a post goes to its poster, so a TrashNothing poster who has
     * left the group gets none, though the action and its log still stand.
     */
    public function test_mod_stdmsg_about_a_post_skips_a_tn_poster_who_left_the_group(): void
    {
        Mail::fake();

        $group = $this->createTestGroup();
        $mod = $this->createTestUser(['fullname' => 'Test Moderator']);
        $poster = $this->createTestUser(['tnuserid' => random_int(900000000, 999999999)]);
        $this->createTestUserEmail($poster, ['preferred' => 1]);
        $msgId = $this->createPostWithModMessaging($poster, $group, 1);

        DB::table('background_tasks')->insert([
            'task_type' => 'email_message_approved',
            'data' => json_encode([
                'msgid' => $msgId,
                'byuser' => $mod->id,
                'groupid' => $group->id,
                'subject' => 'About your post',
                'body' => 'Please add a photo.',
            ]),
            'created_at' => now(),
        ]);

        $mockPush = $this->mock(PushNotificationService::class);
        $mockPush->shouldReceive('notifyGroupMods')->once()->with($group->id)->andReturn(0);

        $this->artisan('queue:background-tasks', [
            '--max-iterations' => 1,
            '--sleep' => 0,
        ])->assertSuccessful();
        $this->artisan('mail:spool:process')->assertSuccessful();

        Mail::assertNotSent(ModStdMessageMail::class);
        $this->assertTrue(
            DB::table('logs')->where('msgid', $msgId)->where('type', 'Message')->where('subtype', 'Approved')->exists(),
            'the approval is still logged',
        );
    }

    /**
     * An absent id must read as "not restricted", not as "restricted".
     *
     * A task whose payload carries no msgid or no userid tells us nothing about the person,
     * and these checks only ever REMOVE a moderator's ability to write to someone.
     * Answering otherwise on a missing id would silence perfectly ordinary standard
     * messages whenever a payload was malformed or came from an older client.
     */
    public function test_missing_ids_read_as_unrestricted(): void
    {
        $command = new ProcessBackgroundTasksCommand();

        $unaddressed = new \ReflectionMethod(ProcessBackgroundTasksCommand::class, 'postIsUnaddressed');
        $unaddressed->setAccessible(true);
        $this->assertFalse($unaddressed->invoke($command, 0), 'postIsUnaddressed(0) must not restrict');
        $this->assertFalse($unaddressed->invoke($command, -1), 'postIsUnaddressed(-1) must not restrict');

        $contact = new \ReflectionMethod(ProcessBackgroundTasksCommand::class, 'modsMayContact');
        $contact->setAccessible(true);
        $this->assertTrue($contact->invoke($command, 0, 1), 'modsMayContact(0) must not restrict');
        $this->assertTrue($contact->invoke($command, -1, 1), 'modsMayContact(-1) must not restrict');
    }

    /**
     * A post by $user on $group whose origin row carries the given mod_messaging_allowed.
     */
    private function createPostWithModMessaging($user, $group, int $allowed): int
    {
        $msgId = DB::table('messages')->insertGetId([
            'fromuser' => $user->id,
            'subject' => 'OFFER: Test item ' . $allowed,
            'date' => now(),
        ]);
        DB::table('messages_groups')->insert([
            'msgid' => $msgId,
            'groupid' => $group->id,
            'collection' => 'Approved',
            'rippled_in' => 0,
            'mod_messaging_allowed' => $allowed,
        ]);

        return $msgId;
    }

    /**
     * Custom assertion for string containment (PHPUnit 10+ compatible).
     */
    private function assertStringContains(string $needle, string $haystack): void
    {
        $this->assertTrue(
            str_contains($haystack, $needle),
            "Failed asserting that '{$haystack}' contains '{$needle}'."
        );
    }

    /**
     * A moderator of a group a post rippled INTO administers their own copy of it. Their
     * removal must not be relayed to the freegler, who posted somewhere else and has never
     * heard of that community (Discourse 10102). The group still gets its own moderation
     * log entry and its volunteers still get their push, because the action DID happen
     * there - it is only the correspondence that belongs to the home community.
     */
    public function test_mod_stdmsg_with_notifyposter_off_sends_no_mail_but_still_logs(): void
    {
        Mail::fake();

        $group = $this->createTestGroup();
        $poster = $this->createTestUser();
        $this->createTestUserEmail($poster, ['preferred' => 1]);
        $mod = $this->createTestUser(['fullname' => 'Carol Moderator']);

        $msgId = DB::table('messages')->insertGetId([
            'fromuser' => $poster->id,
            'subject' => 'OFFER: brown rabbit (Longton ST3)',
            'date' => now(),
        ]);
        DB::table('messages_groups')->insert([
            'msgid' => $msgId,
            'groupid' => $group->id,
            'collection' => 'Rejected',
        ]);

        DB::table('background_tasks')->insert([
            'task_type' => 'email_message_rejected',
            'data' => json_encode([
                'msgid' => $msgId,
                'byuser' => $mod->id,
                'groupid' => $group->id,
                'subject' => 'Re: OFFER: brown rabbit (Longton ST3)',
                'body' => 'We do not accept posts for living creatures.',
                'stdmsgid' => 0,
                'notifyposter' => 0,
            ]),
            'created_at' => now(),
        ]);

        $mockPush = $this->mock(PushNotificationService::class);
        $mockPush->shouldReceive('notifyGroupMods')
            ->once()
            ->with($group->id)
            ->andReturn(0);

        $this->artisan('queue:background-tasks', [
            '--max-iterations' => 1,
            '--sleep' => 0,
        ])->assertSuccessful();

        $this->artisan('mail:spool:process')->assertSuccessful();

        Mail::assertNotSent(ModStdMessageMail::class);

        $log = DB::table('logs')
            ->where('msgid', $msgId)
            ->where('type', 'Message')
            ->where('subtype', 'Rejected')
            ->first();
        $this->assertNotNull($log, 'the acting group still records what it did');

        $this->assertEquals(0, DB::table('chat_messages')->where('refmsgid', $msgId)->count(),
            'and no modmail chat is opened with the poster');
    }

    /**
     * The flag is absent on every task queued before this change and on every home-group
     * action, and absent must keep meaning "tell the poster".
     */
    public function test_mod_stdmsg_without_notifyposter_still_mails_the_poster(): void
    {
        Mail::fake();

        $group = $this->createTestGroup();
        $poster = $this->createTestUser();
        $this->createTestUserEmail($poster, ['preferred' => 1]);
        $mod = $this->createTestUser(['fullname' => 'Sharon Moderator']);

        $msgId = DB::table('messages')->insertGetId([
            'fromuser' => $poster->id,
            'subject' => 'OFFER: brown rabbit (Longton ST3)',
            'date' => now(),
        ]);
        DB::table('messages_groups')->insert([
            'msgid' => $msgId,
            'groupid' => $group->id,
            'collection' => 'Rejected',
        ]);

        DB::table('background_tasks')->insert([
            'task_type' => 'email_message_rejected',
            'data' => json_encode([
                'msgid' => $msgId,
                'byuser' => $mod->id,
                'groupid' => $group->id,
                'subject' => 'Re: OFFER: brown rabbit (Longton ST3)',
                'body' => 'Sorry, we cannot take this.',
                'stdmsgid' => 0,
            ]),
            'created_at' => now(),
        ]);

        $mockPush = $this->mock(PushNotificationService::class);
        $mockPush->shouldReceive('notifyGroupMods')->once()->with($group->id)->andReturn(0);

        $this->artisan('queue:background-tasks', [
            '--max-iterations' => 1,
            '--sleep' => 0,
        ])->assertSuccessful();

        $this->artisan('mail:spool:process')->assertSuccessful();

        Mail::assertSent(ModStdMessageMail::class);
    }


    /**
     * The member-facing half of the same rule: a group removes a member whose only tie to
     * it is a post that rippled in, and says nothing to them (Discourse 10102).
     */
    public function test_member_stdmsg_with_notifyposter_off_sends_no_mail(): void
    {
        Mail::fake();

        $group = $this->createTestGroup();
        $member = $this->createTestUser();
        $this->createTestUserEmail($member, ['preferred' => 1]);
        $mod = $this->createTestUser(['fullname' => 'Carol Moderator']);

        DB::table('background_tasks')->insert([
            'task_type' => 'email_mod_stdmsg',
            'data' => json_encode([
                'userid' => $member->id,
                'groupid' => $group->id,
                'byuser' => $mod->id,
                'subject' => 'Removed',
                'body' => 'We do not accept posts for living creatures.',
                'stdmsgid' => 0,
                'action' => 'Delete Approved Member',
                'notifyposter' => 0,
            ]),
            'created_at' => now(),
        ]);

        $this->artisan('queue:background-tasks', [
            '--max-iterations' => 1,
            '--sleep' => 0,
        ])->assertSuccessful();

        $this->artisan('mail:spool:process')->assertSuccessful();

        Mail::assertNotSent(ModStdMessageMail::class);
    }

    /** Absent still means notify, for every task queued before the flag existed. */
    public function test_member_stdmsg_without_notifyposter_still_mails(): void
    {
        Mail::fake();

        $group = $this->createTestGroup();
        $member = $this->createTestUser();
        $this->createTestUserEmail($member, ['preferred' => 1]);
        $mod = $this->createTestUser(['fullname' => 'Sharon Moderator']);

        DB::table('background_tasks')->insert([
            'task_type' => 'email_mod_stdmsg',
            'data' => json_encode([
                'userid' => $member->id,
                'groupid' => $group->id,
                'byuser' => $mod->id,
                'subject' => 'Removed',
                'body' => 'Sorry, this has not worked out.',
                'stdmsgid' => 0,
                'action' => 'Delete Approved Member',
            ]),
            'created_at' => now(),
        ]);

        $this->artisan('queue:background-tasks', [
            '--max-iterations' => 1,
            '--sleep' => 0,
        ])->assertSuccessful();

        $this->artisan('mail:spool:process')->assertSuccessful();

        Mail::assertSent(ModStdMessageMail::class);
    }


    // --- concern_keyword_backfill ---
    //
    // The Go API queues this when a Freegle-wide block keyword is created, so the
    // keyword is applied to the chat messages and posts of the last 24 hours that
    // arrived before it existed.

    public function test_concern_keyword_backfill_applies_a_new_block_keyword_to_recent_chat_and_posts(): void
    {
        $this->mock(PushNotificationService::class);
        $service = new BlockedKeywordBackfillService(new ContentCheckService());
        $service->pauseMicros = 0;
        $this->app->instance(BlockedKeywordBackfillService::class, $service);

        $word = 'testblockword' . uniqid();
        $keywordId = DB::table('concern_keywords')->insertGetId([
            'keyword' => $word, 'category' => 'scam', 'action' => 'block',
            'match_mode' => 'literal', 'scope' => 'global', 'group_id' => 0,
        ]);

        $sender = $this->createTestUser();
        $recipient = $this->createTestUser();
        $room = $this->createTestChatRoom($sender, $recipient);
        $chat = $this->createTestChatMessage($room, $sender, ['message' => "Confirm at {$word} now"]);

        $group = $this->createTestGroup();
        $post = $this->createTestMessage($sender, $group, ['textbody' => "Claim it at {$word}"]);

        DB::table('background_tasks')->insert([
            'task_type' => 'concern_keyword_backfill',
            'data' => json_encode(['keyword_id' => $keywordId]),
            'created_at' => now(),
        ]);

        $this->artisan('queue:background-tasks', ['--max-iterations' => 1, '--sleep' => 0])
            ->assertSuccessful();

        $this->assertEquals(1, DB::table('chat_messages')->where('id', $chat->id)->value('reviewrejected'));
        $this->assertNotNull(DB::table('messages')->where('id', $post->id)->value('deleted'));
        $this->assertNotNull(
            DB::table('background_tasks')->where('task_type', 'concern_keyword_backfill')->value('processed_at')
        );
    }

    public function test_concern_keyword_backfill_ignores_a_flag_keyword(): void
    {
        $this->mock(PushNotificationService::class);

        $word = 'testflagword' . uniqid();
        $keywordId = DB::table('concern_keywords')->insertGetId([
            'keyword' => $word, 'category' => 'review', 'action' => 'flag',
            'match_mode' => 'literal', 'scope' => 'global', 'group_id' => 0,
        ]);

        $sender = $this->createTestUser();
        $recipient = $this->createTestUser();
        $room = $this->createTestChatRoom($sender, $recipient);
        $chat = $this->createTestChatMessage($room, $sender, ['message' => "Hello {$word}"]);

        DB::table('background_tasks')->insert([
            'task_type' => 'concern_keyword_backfill',
            'data' => json_encode(['keyword_id' => $keywordId]),
            'created_at' => now(),
        ]);

        $this->artisan('queue:background-tasks', ['--max-iterations' => 1, '--sleep' => 0])
            ->assertSuccessful();

        $this->assertEquals(0, DB::table('chat_messages')->where('id', $chat->id)->value('reviewrejected'),
            'a flag keyword holds new content only; it must not touch delivered messages');
        $this->assertNotNull(DB::table('background_tasks')->first()->processed_at);
    }

    public function test_concern_keyword_backfill_requires_keyword_id(): void
    {
        $this->mock(PushNotificationService::class);

        DB::table('background_tasks')->insert([
            'task_type' => 'concern_keyword_backfill',
            'data' => json_encode([]),
            'created_at' => now(),
        ]);

        $this->artisan('queue:background-tasks', ['--max-iterations' => 1, '--sleep' => 0])
            ->assertSuccessful();

        $task = DB::table('background_tasks')->first();
        $this->assertNull($task->processed_at);
        $this->assertStringContainsString('requires keyword_id', $task->error_message);
    }

    private function configureBothPostFeeds(): void
    {
        config(['freegle.freebie_alerts.api_key' => 'fa-key']);
        config(['freegle.freebie_alerts.api_url' => 'https://api.freebiealerts.app']);
        config(['freegle.yeybu.api_key' => 'yeybu-key']);
        config(['freegle.yeybu.api_url' => 'https://db.yeybu.com/feeds/v1']);
    }

    private function queuePostFeedTask(string $type, array $data, $createdAt = null): int
    {
        return DB::table('background_tasks')->insertGetId([
            'task_type' => $type,
            'data' => json_encode($data),
            'created_at' => $createdAt ?? now(),
        ]);
    }

    private function postFeedRetries(): array
    {
        return DB::table('background_tasks')
            ->whereNull('processed_at')
            ->orderBy('id')
            ->get()
            ->all();
    }

    public function test_post_feed_add_retries_only_the_partner_that_timed_out(): void
    {
        $msgId = $this->createLiveOfferForPostFeeds();
        $this->queuePostFeedTask('freebie_alerts_add', ['msgid' => $msgId]);
        $this->configureBothPostFeeds();

        Http::fake([
            'api.freebiealerts.app/*' => Http::response([], 200),
            'db.yeybu.com/*' => Http::response([], 504),
        ]);
        \Illuminate\Support\Facades\Log::spy();

        $this->runBackgroundTasksOnce();

        $retries = $this->postFeedRetries();
        $this->assertCount(1, $retries);
        $this->assertSame('freebie_alerts_add', $retries[0]->task_type);
        $data = json_decode($retries[0]->data, true);
        $this->assertSame($msgId, $data['msgid']);
        $this->assertSame('yeybu', $data['feed']);
        $this->assertSame(1, $data['retries']);
        $this->assertFalse($data['alerted']);
        $this->assertGreaterThan(now()->getTimestamp(), \Illuminate\Support\Carbon::parse($retries[0]->created_at)->getTimestamp());

        // A first failure is not an error yet.
        \Illuminate\Support\Facades\Log::shouldNotHaveReceived('error');
    }

    public function test_post_feed_retry_waits_until_it_is_due(): void
    {
        $msgId = $this->createLiveOfferForPostFeeds();
        $this->queuePostFeedTask('freebie_alerts_add', [
            'msgid' => $msgId,
            'feed' => 'yeybu',
            'first_failed_at' => now()->toIso8601String(),
            'retries' => 1,
            'alerted' => false,
        ], now()->addMinutes(2));
        $this->configureBothPostFeeds();
        Http::fake();

        $this->runBackgroundTasksOnce();

        Http::assertNothingSent();
        $this->assertCount(1, $this->postFeedRetries());
    }

    public function test_post_feed_retry_goes_only_to_its_partner(): void
    {
        $msgId = $this->createLiveOfferForPostFeeds();
        $taskId = $this->queuePostFeedTask('freebie_alerts_add', [
            'msgid' => $msgId,
            'feed' => 'yeybu',
            'first_failed_at' => now()->subMinutes(3)->toIso8601String(),
            'retries' => 1,
            'alerted' => false,
        ]);
        $this->configureBothPostFeeds();
        Http::fake(['*' => Http::response([], 200)]);

        $this->runBackgroundTasksOnce();

        Http::assertSentCount(1);
        Http::assertSent(fn ($request) => $request->url() === 'https://db.yeybu.com/feeds/v1/freegle/post/create');
        $this->assertNotNull(DB::table('background_tasks')->where('id', $taskId)->value('processed_at'));
        $this->assertCount(0, $this->postFeedRetries());
    }

    public function test_post_feed_retried_add_sends_nothing_once_the_post_is_taken(): void
    {
        $msgId = $this->createLiveOfferForPostFeeds();
        DB::table('messages_outcomes')->insert(['msgid' => $msgId, 'outcome' => 'Taken']);
        $this->queuePostFeedTask('freebie_alerts_add', [
            'msgid' => $msgId,
            'feed' => 'yeybu',
            'first_failed_at' => now()->subMinutes(3)->toIso8601String(),
            'retries' => 1,
            'alerted' => false,
        ]);
        $this->configureBothPostFeeds();
        Http::fake();

        $this->runBackgroundTasksOnce();

        Http::assertNothingSent();
        $this->assertCount(0, $this->postFeedRetries());
    }

    public function test_post_feed_retried_add_sends_nothing_once_the_post_is_deleted(): void
    {
        $msgId = $this->createLiveOfferForPostFeeds();
        DB::table('messages')->where('id', $msgId)->update(['deleted' => now()]);
        $this->queuePostFeedTask('freebie_alerts_add', [
            'msgid' => $msgId,
            'feed' => 'yeybu',
            'first_failed_at' => now()->subMinutes(3)->toIso8601String(),
            'retries' => 1,
            'alerted' => false,
        ]);
        $this->configureBothPostFeeds();
        Http::fake();

        $this->runBackgroundTasksOnce();

        Http::assertNothingSent();
    }

    public function test_post_feed_retried_remove_is_skipped_when_the_post_is_live_again(): void
    {
        $msgId = $this->createLiveOfferForPostFeeds();
        $this->queuePostFeedTask('freebie_alerts_remove', [
            'msgid' => $msgId,
            'feed' => 'yeybu',
            'first_failed_at' => now()->subMinutes(3)->toIso8601String(),
            'retries' => 1,
            'alerted' => false,
        ]);
        $this->configureBothPostFeeds();
        Http::fake();

        $this->runBackgroundTasksOnce();

        Http::assertNothingSent();
        $this->assertCount(0, $this->postFeedRetries());
    }

    public function test_post_feed_retried_remove_is_sent_when_the_post_is_still_gone(): void
    {
        $msgId = $this->createLiveOfferForPostFeeds();
        DB::table('messages_outcomes')->insert(['msgid' => $msgId, 'outcome' => 'Taken']);
        $this->queuePostFeedTask('freebie_alerts_remove', [
            'msgid' => $msgId,
            'feed' => 'yeybu',
            'first_failed_at' => now()->subMinutes(3)->toIso8601String(),
            'retries' => 1,
            'alerted' => false,
        ]);
        $this->configureBothPostFeeds();
        Http::fake(['*' => Http::response([], 200)]);

        $this->runBackgroundTasksOnce();

        Http::assertSentCount(1);
        Http::assertSent(fn ($request) => $request->url() === "https://db.yeybu.com/feeds/v1/freegle/post/{$msgId}/delete");
    }

    public function test_post_feed_failure_is_an_error_once_it_has_lasted_an_hour(): void
    {
        $msgId = $this->createLiveOfferForPostFeeds();
        $this->queuePostFeedTask('freebie_alerts_add', [
            'msgid' => $msgId,
            'feed' => 'yeybu',
            'first_failed_at' => now()->subMinutes(61)->toIso8601String(),
            'retries' => 6,
            'alerted' => false,
        ]);
        $this->configureBothPostFeeds();
        Http::fake(['*' => Http::response([], 504)]);
        \Illuminate\Support\Facades\Log::spy();

        $this->runBackgroundTasksOnce();

        \Illuminate\Support\Facades\Log::shouldHaveReceived('error')
            ->withArgs(fn ($message) => $message === 'Post feed add still failing after an hour')
            ->once();

        $retries = $this->postFeedRetries();
        $this->assertCount(1, $retries);
        $data = json_decode($retries[0]->data, true);
        $this->assertTrue($data['alerted']);
        $this->assertSame(7, $data['retries']);

        // The delay is capped at half an hour.
        $due = \Illuminate\Support\Carbon::parse($retries[0]->created_at)->getTimestamp() - now()->getTimestamp();
        $this->assertLessThanOrEqual(1800, $due);
        $this->assertGreaterThan(1700, $due);
    }

    public function test_post_feed_failure_already_reported_is_not_reported_again(): void
    {
        $msgId = $this->createLiveOfferForPostFeeds();
        $this->queuePostFeedTask('freebie_alerts_add', [
            'msgid' => $msgId,
            'feed' => 'yeybu',
            'first_failed_at' => now()->subHours(3)->toIso8601String(),
            'retries' => 10,
            'alerted' => true,
        ]);
        $this->configureBothPostFeeds();
        Http::fake(['*' => Http::response([], 503)]);
        \Illuminate\Support\Facades\Log::spy();

        $this->runBackgroundTasksOnce();

        \Illuminate\Support\Facades\Log::shouldNotHaveReceived('error');
        $this->assertCount(1, $this->postFeedRetries());
    }

    public function test_post_feed_is_given_up_after_a_day(): void
    {
        $msgId = $this->createLiveOfferForPostFeeds();
        $this->queuePostFeedTask('freebie_alerts_add', [
            'msgid' => $msgId,
            'feed' => 'yeybu',
            'first_failed_at' => now()->subHours(25)->toIso8601String(),
            'retries' => 50,
            'alerted' => true,
        ]);
        $this->configureBothPostFeeds();
        Http::fake(['*' => Http::response([], 504)]);
        \Illuminate\Support\Facades\Log::spy();

        $this->runBackgroundTasksOnce();

        \Illuminate\Support\Facades\Log::shouldHaveReceived('error')
            ->withArgs(fn ($message) => $message === 'Post feed add given up after a day of failures')
            ->once();
        $this->assertCount(0, $this->postFeedRetries());
    }

    public function test_post_feed_connection_failure_is_retried(): void
    {
        $msgId = $this->createLiveOfferForPostFeeds();
        $this->queuePostFeedTask('freebie_alerts_add', ['msgid' => $msgId]);
        $this->configureBothPostFeeds();
        Http::fake([
            'api.freebiealerts.app/*' => Http::failedConnection(),
            'db.yeybu.com/*' => Http::response([], 200),
        ]);

        $this->runBackgroundTasksOnce();

        $retries = $this->postFeedRetries();
        $this->assertCount(1, $retries);
        $this->assertSame('freebie_alerts', json_decode($retries[0]->data, true)['feed']);
    }

    public function test_post_feed_refusal_is_not_retried(): void
    {
        $msgId = $this->createLiveOfferForPostFeeds();
        $this->queuePostFeedTask('freebie_alerts_add', ['msgid' => $msgId]);
        $this->configureBothPostFeeds();
        Http::fake(['*' => Http::response([], 400)]);

        $this->runBackgroundTasksOnce();

        $this->assertCount(0, $this->postFeedRetries());
    }

    public function test_post_feed_remove_of_a_post_the_partner_never_had_is_not_retried(): void
    {
        $this->queuePostFeedTask('freebie_alerts_remove', ['msgid' => 99999]);
        $this->configureBothPostFeeds();
        Http::fake(['*' => Http::response([], 404)]);

        $this->runBackgroundTasksOnce();

        Http::assertSentCount(2);
        $this->assertCount(0, $this->postFeedRetries());
    }
}
