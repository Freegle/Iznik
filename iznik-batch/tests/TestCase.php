<?php

namespace Tests;

use App\Models\ChatMessage;
use App\Models\ChatRoom;
use App\Models\Group;
use App\Models\Membership;
use App\Models\Message;
use App\Models\MessageGroup;
use App\Models\User;
use App\Models\UserEmail;
use App\Services\EmailSpoolerService;
use App\Services\LokiService;
use App\Services\Mail\Incoming\SpamhausDblLookup;
use Illuminate\Contracts\Console\Kernel;
use Illuminate\Foundation\Application;
use Illuminate\Foundation\Bootstrap\LoadEnvironmentVariables;
use Illuminate\Foundation\Testing\CachedState;
use Illuminate\Foundation\Testing\DatabaseTransactions;
use Illuminate\Foundation\Testing\TestCase as BaseTestCase;
use Illuminate\Foundation\Testing\WithCachedConfig;
use Illuminate\Mail\Mailable;

abstract class TestCase extends BaseTestCase
{
    // Use DatabaseTransactions for serial PHPUnit execution.
    // This rolls back each test's changes, ensuring test isolation.
    use DatabaseTransactions;

    // Every test boots a fresh application. Without this each boot re-reads the
    // .env file and all 36 config files (ours and the framework's defaults they
    // merge with). The config is the same on every boot: phpunit.xml fixes the
    // environment before the first test and nothing changes it afterwards, and
    // the tests that do alter the environment require the config file directly
    // rather than going through the application. So the first boot's config is
    // kept and handed to every later boot. A test's config([...]) changes still
    // apply to that test's own application only, as before.
    use WithCachedConfig;

    /**
     * Whether a boot in this process has already read the environment file.
     */
    private static bool $environmentLoaded = false;

    /**
     * Boot an application for a test, as the framework does, except that only
     * the first boot in the process reads .env.testing.
     *
     * Dotenv writes what it reads into the process environment ($_ENV, $_SERVER
     * and putenv) and never overwrites a value already there, so every boot
     * after the first parsed the file to change nothing, about 0.65ms a time
     * over 7,000-odd tests. From the second boot on, the bootstrapper that
     * reads it is replaced with one that does nothing. phpunit.xml's own <env>
     * values are in the environment before the first boot either way, and a
     * test's config([...]) changes still apply to its own application only.
     *
     * The body mirrors the framework's createApplication(), keeping its
     * WithCachedConfig handling. WithCachedRoutes is not supported here.
     *
     * @return \Illuminate\Foundation\Application
     */
    public function createApplication()
    {
        $app = require Application::inferBasePath().'/bootstrap/app.php';

        $this->traitsUsedByTest = array_flip(class_uses_recursive(static::class));

        if (isset(CachedState::$cachedConfig) &&
            isset($this->traitsUsedByTest[WithCachedConfig::class])) {
            $this->markConfigCached($app);
        }

        if (self::$environmentLoaded) {
            $app->bind(LoadEnvironmentVariables::class, fn () => new class
            {
                public function bootstrap(): void
                {
                }
            });
        }
        self::$environmentLoaded = true;

        $app->make(Kernel::class)->bootstrap();

        return $app;
    }

    /**
     * Saved PHPUnit error/exception handler stack from before Laravel's setUp.
     *
     * @var list<callable>|null
     */
    private ?array $phpunitErrorHandlers = null;
    private ?array $phpunitExceptionHandlers = null;

    /**
     * The process environment as this test found it, after its boot.
     *
     * .env.testing is read once per process (see createApplication), so a test
     * that changes an environment variable and does not put it back changes it for
     * every test after it in the process. Before, the next boot healed it; now
     * nothing would, and the leak would show up somewhere unrelated, or nowhere.
     *
     * @var array<string, string>|null
     */
    private ?array $environmentAtStart = null;

    /**
     * Prevent PHPUnit from marking tests as risky due to Laravel's handler cleanup.
     *
     * PHPUnit 11+ snapshots the error/exception handler stack before setUp and
     * compares it after tearDown. Laravel's HandleExceptions::flushHandlersState()
     * pops ALL handlers and re-enables PHPUnit's ErrorHandler with a new closure
     * instance, causing a strict comparison mismatch (→ risky test).
     *
     * Fix: capture the exact handler stack before Laravel modifies it, then
     * restore that exact stack after Laravel's tearDown wipes everything.
     *
     * @see https://github.com/Freegle/FreegleDocker/issues/34
     */
    protected function setUp(): void
    {
        // Capture PHPUnit's handler stack BEFORE Laravel boots and modifies it.
        $this->phpunitErrorHandlers = $this->captureHandlerStack('error');
        $this->phpunitExceptionHandlers = $this->captureHandlerStack('exception');

        parent::setUp();

        $this->environmentAtStart = getenv();

        // A tripped drive-metrics or reach-eval circuit breaker (static,
        // process-wide) must not leak from one test into the next.
        \App\Services\Ripple\ReachService::resetDriveMetricsBreaker();
        \App\Services\Ripple\ReachService::resetLabelEvalBreaker();

        // MailSuppressionService is a singleton that caches the active
        // suppression set in-process for a minute, which is right in a batch
        // job over tens of thousands of members and wrong here: a test that
        // inserts a suppression would leave it visible to the next test in
        // the same process, long after its transaction rolled back, and mail
        // in an unrelated test would silently stop being generated.
        app(\App\Services\Mail\MailSuppressionService::class)->flushCache();
        // LockdownService caches the active lockdown row in a static,
        // process-wide property for up to 5 seconds (section 11.6, so a
        // long-running batch command doesn't hit the DB on every count()
        // call). A test that presses a lockdown leaves that cache populated
        // after its own DB transaction rolls back, which would otherwise
        // leak an "active" lockdown into whatever test runs next in the same
        // process, whether or not that test mentions Lockdown at all.
        \App\Services\Lockdown\LockdownService::flushCache();
        // The Browse window grows from 31 to 90 days from freegle.browse_window.grow_from, a
        // real calendar date. Tests use the full window, so their results do not change as
        // that date passes; the growth itself is tested with its own dates.
        config(['freegle.browse_window.grow_from' => null]);
        // Force mail driver to 'array' for testing.
        // Docker's MAIL_MAILER=smtp would otherwise override phpunit.xml's setting.
        config(['mail.default' => 'array']);
        \Illuminate\Support\Facades\Mail::forgetMailers();

        // Route EmailSpoolerService::spool() through Mail::send() in Unit/Feature tests
        // so Mail::fake() + Mail::assertSent(MailableClass::class) works correctly.
        // Integration tests that set mail.default = 'smtp' (Mailpit) fall back to real
        // file-based spooling via the parent implementation.
        $this->app->bind(EmailSpoolerService::class, function ($app) {
            return new class ($app->make(LokiService::class)) extends EmailSpoolerService {
                public function spool(Mailable $mailable, string|array|null $to = null, ?string $emailType = null, bool $autoRetry = true): string
                {
                    if (config('mail.default') === 'smtp') {
                        // Integration tests (Mailpit): use real file spooling.
                        return parent::spool($mailable, $to, $emailType, $autoRetry);
                    }
                    // Unit/Feature tests: route through Mail facade so Mail::assertSent() works.
                    $toArr = is_string($to) ? [$to] : (is_array($to) ? array_filter($to) : []);
                    if (!empty($toArr)) {
                        \Illuminate\Support\Facades\Mail::to($toArr)->send($mailable);
                    } else {
                        \Illuminate\Support\Facades\Mail::send($mailable);
                    }
                    return 'test-spooled-id';
                }
            };
        });

        // The spam checks ask the Spamhaus DBL about every URL in a message, by
        // DNS. Not from the test suite: the answer would come from the network,
        // slowly, and say nothing about the code. Nothing is listed unless a
        // test binds a lookup of its own.
        $this->app->instance(SpamhausDblLookup::class, new SpamhausDblLookup(listed: []));

        // Force cache driver to 'array' and flush it, so rate-limit / throttle
        // entries (e.g. bounce_autoreply:<hash>) don't leak between tests.
        // DatabaseTransactions only isolates the DB; the cache store is shared
        // process-wide, so a cache entry set by one test would otherwise be
        // visible to the next and cause order-dependent failures.
        config(['cache.default' => 'array']);
        \Illuminate\Support\Facades\Cache::flush();

        // Hard check: verify we are connected to the test database, not production.
        // This runs AFTER Laravel boots, so it checks the real PDO connection.
        $dbName = \DB::connection()->getDatabaseName();
        if ($dbName !== 'iznik_batch_test') {
            fwrite(STDERR, "\n\n");
            fwrite(STDERR, "╔════════════════════════════════════════════════════════════════════╗\n");
            fwrite(STDERR, "║  FATAL: Tests are connected to '{$dbName}', not 'iznik_batch_test'! ║\n");
            fwrite(STDERR, "║                                                                    ║\n");
            fwrite(STDERR, "║  Running tests against the production database would corrupt data.  ║\n");
            fwrite(STDERR, "║  This check cannot be bypassed.                                     ║\n");
            fwrite(STDERR, "╚════════════════════════════════════════════════════════════════════╝\n");
            fwrite(STDERR, "\n");
            exit(1);
        }
    }

    protected function tearDown(): void
    {
        // By now the test's own tearDown has run, so whatever it changed and meant
        // to put back has been put back.
        $leaked = $this->environmentAtStart === null ? [] : $this->environmentChanges($this->environmentAtStart);

        parent::tearDown();

        // Counters a MySQL parity fixture moved (a no-op for any other test). The test's transaction has ended.
        \Tests\Support\OrmHarness\EngineParity::resetAutoIncrement();

        // After Laravel's flushHandlersState() wiped and re-created handlers,
        // restore the exact stack PHPUnit snapshotted before this test.
        if ($this->phpunitErrorHandlers !== null) {
            // Pop whatever's there now.
            while (set_error_handler(fn () => false) !== null) {
                restore_error_handler();
                restore_error_handler();
            }
            restore_error_handler(); // Remove our probe.

            // Push back the original handlers in order.
            foreach ($this->phpunitErrorHandlers as $handler) {
                set_error_handler($handler);
            }
        }

        if ($this->phpunitExceptionHandlers !== null) {
            while (set_exception_handler(fn () => false) !== null) {
                restore_exception_handler();
                restore_exception_handler();
            }
            restore_exception_handler();

            foreach ($this->phpunitExceptionHandlers as $handler) {
                set_exception_handler($handler);
            }
        }

        if ($leaked !== []) {
            $this->fail(
                'This test left the process environment changed for every test after it: '
                .implode(', ', $leaked).'. Put it back in the test (it has been restored here).'
            );
        }
    }

    /**
     * Capture the current handler stack (error or exception) non-destructively.
     *
     * @return list<callable>
     */
    private function captureHandlerStack(string $type): array
    {
        $handlers = [];

        if ($type === 'error') {
            while (true) {
                $prev = set_error_handler(fn () => false);
                restore_error_handler();
                if ($prev === null) {
                    break;
                }
                $handlers[] = $prev;
                restore_error_handler();
            }
            // Re-push in reverse to restore original stack.
            foreach (array_reverse($handlers) as $h) {
                set_error_handler($h);
            }
        } else {
            while (true) {
                $prev = set_exception_handler(fn () => false);
                restore_exception_handler();
                if ($prev === null) {
                    break;
                }
                $handlers[] = $prev;
                restore_exception_handler();
            }
            foreach (array_reverse($handlers) as $h) {
                set_exception_handler($h);
            }
        }

        return $handlers;
    }

    /**
     * Ensure tests are run via the status container, not directly.
     *
     * This prevents accidentally running tests with `docker exec` instead
     * of via the status container API which manages test isolation and reporting.
     */
    /**
     * What differs between the environment now and $before, as "NAME (what
     * happened)" strings, after putting $before back so the next test starts clean.
     *
     * @param  array<string, string>  $before
     * @return list<string>
     */
    private function environmentChanges(array $before): array
    {
        $now = getenv();
        $changes = [];

        foreach ($now as $name => $value) {
            if (! array_key_exists($name, $before)) {
                $changes[] = "{$name} (set)";
                putenv($name);
            } elseif ($before[$name] !== $value) {
                $changes[] = "{$name} (changed)";
                putenv("{$name}={$before[$name]}");
            }
        }

        foreach ($before as $name => $value) {
            if (! array_key_exists($name, $now)) {
                $changes[] = "{$name} (unset)";
                putenv("{$name}={$value}");
            }
        }

        return $changes;
    }

    public static function setUpBeforeClass(): void
    {
        parent::setUpBeforeClass();

        if (! getenv('VIA_STATUS_CONTAINER')) {
            fwrite(STDERR, "\n\n");
            fwrite(STDERR, "╔════════════════════════════════════════════════════════════════╗\n");
            fwrite(STDERR, "║  ERROR: Tests must be run via the status container!            ║\n");
            fwrite(STDERR, "║                                                                ║\n");
            fwrite(STDERR, "║  Use: curl -X POST http://localhost:8081/api/tests/php         ║\n");
            fwrite(STDERR, "║  Or:  curl -X POST http://localhost:8081/api/tests/laravel     ║\n");
            fwrite(STDERR, "║                                                                ║\n");
            fwrite(STDERR, "║  DO NOT run: docker exec freegle-batch php artisan test        ║\n");
            fwrite(STDERR, "╚════════════════════════════════════════════════════════════════╝\n");
            fwrite(STDERR, "\n");
            exit(1);
        }
    }

    /**
     * Create a test user with an email address.
     *
     * @param array $attributes User attributes. Can include:
     *   - email_preferred: Custom email address (default: test{id}@test.com)
     *   - Any other User model attributes
     */
    protected function createTestUser(array $attributes = []): User
    {
        // Extract email_preferred if provided (not a User model attribute)
        $customEmail = $attributes['email_preferred'] ?? null;
        unset($attributes['email_preferred']);

        $user = User::create(array_merge([
            'firstname' => 'Test',
            'lastname' => 'User',
            'fullname' => 'Test User',
            'added' => now(),
        ], $attributes));

        // Create email for user - use custom email if provided.
        $email = $customEmail ?? 'test'.$user->id.'@test.com';
        UserEmail::create([
            'userid' => $user->id,
            'email' => $email,
            'preferred' => 1,
            'added' => now(),
        ]);

        return $user->fresh();
    }

    /** Whether the suite is running on PostgreSQL. */
    protected function onPostgres(): bool
    {
        return \DB::connection()->getDriverName() === 'pgsql';
    }

    /**
     * For a test, or the last part of one, whose subject exists on MySQL alone: a MySQL optimiser hint, a state
     * only MySQL can store, a migration that only ever runs on MySQL. Returns true on MySQL. On PostgreSQL it
     * returns false and the test must return: there is nothing to run, and the MySQL run of the same pipeline
     * runs it. The test passes and is never reported as skipped, so a skip in a report always means something
     * to look at. Say what the MySQL-only thing is.
     *
     * Before using this, ask whether the intention holds on PostgreSQL too. If it does, write the test for
     * both engines instead.
     */
    protected function mySqlOnly(string $why): bool
    {
        return $this->engineOnly(! $this->onPostgres(), $why);
    }

    /** As mySqlOnly(), for a subject that exists on PostgreSQL alone. */
    protected function postgresOnly(string $why): bool
    {
        return $this->engineOnly($this->onPostgres(), $why);
    }

    private function engineOnly(bool $here, string $why): bool
    {
        if (trim($why) === '') {
            $this->fail('Say what the single-engine subject is.');
        }
        if (! $here) {
            // Counted so that a test with nothing else to assert on this engine is not reported as risky.
            $this->addToAssertionCount(1);
        }

        return $here;
    }

    /**
     * Create a test Freegle group with auto-generated unique name.
     *
     * IMPORTANT: Do NOT pass 'nameshort' or 'namefull' - these are auto-generated
     * to ensure uniqueness in parallel test runs. Use $group->nameshort in assertions.
     *
     * @throws \InvalidArgumentException if nameshort or namefull is provided
     */
    protected function createTestGroup(array $attributes = []): Group
    {
        // Fail fast if caller tries to use hardcoded names - these cause collisions in parallel tests.
        if (isset($attributes['nameshort'])) {
            throw new \InvalidArgumentException(
                "Do not pass 'nameshort' to createTestGroup() - it causes collisions in parallel tests. ".
                'Use the auto-generated name and reference $group->nameshort in assertions.'
            );
        }
        if (isset($attributes['namefull'])) {
            throw new \InvalidArgumentException(
                "Do not pass 'namefull' to createTestGroup() - it causes collisions in parallel tests. ".
                'Use the auto-generated name and reference $group->namefull in assertions.'
            );
        }

        $uniqueId = uniqid('', true);

        return Group::create(array_merge([
            'nameshort' => 'TestGroup_'.$uniqueId,
            'namefull' => 'Test Freegle Group '.$uniqueId,
            'type' => Group::TYPE_FREEGLE,
            'region' => 'South East',
            'lat' => 51.5074,
            'lng' => -0.1278,
            'onhere' => 1,
            'publish' => 1,
        ], $attributes));
    }

    /**
     * Create a membership for a user in a group.
     */
    protected function createMembership(User $user, Group $group, array $attributes = []): Membership
    {
        return Membership::create(array_merge([
            'userid' => $user->id,
            'groupid' => $group->id,
            'role' => Membership::ROLE_MEMBER,
            'collection' => Membership::COLLECTION_APPROVED,
            'emailfrequency' => Membership::EMAIL_FREQUENCY_IMMEDIATE,
            'added' => now(),
        ], $attributes));
    }

    /**
     * Create a test message (offer/wanted).
     */
    protected function createTestMessage(User $user, Group $group, array $attributes = []): Message
    {
        $message = Message::create(array_merge([
            'type' => Message::TYPE_OFFER,
            'fromuser' => $user->id,
            'subject' => 'OFFER: Test Item (TestLocation)',
            'textbody' => 'This is a test offer message.',
            'source' => 'Platform',
            'date' => now(),
            'arrival' => now(),
            'lat' => $group->lat,
            'lng' => $group->lng,
        ], $attributes));

        // Create messages_groups entry.
        MessageGroup::create([
            'msgid' => $message->id,
            'groupid' => $group->id,
            'collection' => MessageGroup::COLLECTION_APPROVED,
            'arrival' => $attributes['arrival'] ?? now(),
        ]);

        return $message->fresh();
    }

    /**
     * Create multiple test messages.
     */
    protected function createTestMessages(User $user, Group $group, int $count = 3): array
    {
        $messages = [];
        for ($i = 0; $i < $count; $i++) {
            $messages[] = $this->createTestMessage($user, $group, [
                'subject' => 'OFFER: Test Item '.($i + 1).' (TestLocation)',
                'type' => $i % 2 === 0 ? Message::TYPE_OFFER : Message::TYPE_WANTED,
            ]);
        }

        return $messages;
    }

    /**
     * Create a test chat room between two users.
     */
    protected function createTestChatRoom(User $user1, User $user2, array $attributes = []): ChatRoom
    {
        return ChatRoom::create(array_merge([
            'chattype' => ChatRoom::TYPE_USER2USER,
            'user1' => $user1->id,
            'user2' => $user2->id,
            'created' => now(),
        ], $attributes));
    }

    /**
     * Create a test chat message.
     */
    protected function createTestChatMessage(ChatRoom $room, User $user, array $attributes = []): ChatMessage
    {
        return ChatMessage::create(array_merge([
            'chatid' => $room->id,
            'userid' => $user->id,
            'message' => 'Test message',
            'type' => ChatMessage::TYPE_DEFAULT,
            'date' => now(),
            'reviewrequired' => 0,
            'processingrequired' => 0,
            'processingsuccessful' => 1,
            'mailedtoall' => 0,
            'seenbyall' => 0,
            'reviewrejected' => 0,
            'platform' => 1,
        ], $attributes));
    }

    /**
     * Generate a unique email address for testing.
     *
     * Use this instead of hardcoding email addresses which cause collisions in parallel tests.
     *
     * @param  string  $prefix  Optional prefix for the email (e.g., 'bounced', 'validated')
     * @param  string  $domain  Optional domain for the email (default: 'test.com')
     * @return string A unique email address
     */
    protected function uniqueEmail(string $prefix = 'test', string $domain = 'test.com'): string
    {
        return $prefix.'_'.uniqid('', true).'@'.$domain;
    }

    /**
     * Create a UserEmail record with a unique email address.
     *
     * IMPORTANT: Do NOT pass 'email' - use the returned object's email property.
     *
     * @throws \InvalidArgumentException if email is provided
     */
    protected function createTestUserEmail(User $user, array $attributes = []): UserEmail
    {
        if (isset($attributes['email'])) {
            throw new \InvalidArgumentException(
                "Do not pass 'email' to createTestUserEmail() - it causes collisions in parallel tests. ".
                'Use the auto-generated email and reference $userEmail->email in assertions.'
            );
        }

        return UserEmail::create(array_merge([
            'userid' => $user->id,
            'email' => $this->uniqueEmail(),
            'preferred' => 0,
            'added' => now(),
        ], $attributes));
    }
}
