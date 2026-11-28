<?php

namespace Tests\Feature\Eee;

use App\Support\EeeAlarm;
use Illuminate\Http\Client\ConnectionException;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Sleep;
use Tests\TestCase;

/**
 * eee:sync-mv-labels posts labels to the EEE browser on fly.dev every ten minutes. The browser
 * sometimes takes longer than the 30-second timeout to answer, and that used to escape as an
 * unhandled exception, a Sentry error each time (BATCH-84). A slow answer is retried; only a
 * browser that stays unreachable run after run raises the EEE alarm.
 */
class EeeSyncMvLabelsCommandTest extends TestCase
{
    private const URL = 'https://eee-browser.test';

    /** @var array<int, string> */
    private array $alarms = [];

    private string|false $secretBefore = false;

    protected function setUp(): void
    {
        parent::setUp();

        Sleep::fake();
        $this->secretBefore = getenv('EEE_SYNC_SECRET');
        Cache::forget('eee:sync-mv-labels:since');
        Cache::forget('eee:sync-mv-labels:unreachable-runs');
        putenv('EEE_SYNC_SECRET=test-secret');

        EeeAlarm::reset();
        EeeAlarm::$captureWith = function (string $message) {
            $this->alarms[] = $message;
        };

        $user = $this->createTestUser();
        $message = $this->createTestMessage($user, $this->createTestGroup());
        $attId = DB::table('messages_attachments')->insertGetId(['msgid' => $message->id, 'contenttype' => 'image/jpeg']);
        DB::table('microactions')->insert([
            'actiontype' => 'EEELabel', 'userid' => $user->id, 'eee_attachment_id' => $attId,
            'eee_condition' => 'Working', 'timestamp' => now()->subMinute(),
        ]);
    }

    protected function tearDown(): void
    {
        putenv($this->secretBefore === false ? 'EEE_SYNC_SECRET' : 'EEE_SYNC_SECRET='.$this->secretBefore);
        EeeAlarm::reset();
        parent::tearDown();
    }

    private function sync(): int
    {
        return $this->artisan('eee:sync-mv-labels', ['--url' => self::URL])->run();
    }

    public function test_a_timeout_is_retried_and_the_sync_completes(): void
    {
        Http::fake([
            self::URL.'/*' => Http::sequence()
                ->pushFailedConnection('cURL error 28: Operation timed out after 30002 milliseconds')
                ->push(['inserted' => 1, 'rejected' => 0]),
        ]);

        $this->assertSame(0, $this->sync());
        Http::assertSentCount(2);
        $this->assertNotSame('1970-01-01 00:00:00', Cache::get('eee:sync-mv-labels:since', '1970-01-01 00:00:00'),
            'the cursor moves on once the labels are in');
        $this->assertSame([], $this->alarms);
    }

    public function test_one_run_that_cannot_reach_the_browser_fails_quietly(): void
    {
        Http::fake(fn () => throw new ConnectionException('cURL error 28: Operation timed out'));

        $this->assertSame(1, $this->sync(), 'the run is marked failed for the cron tab');
        $this->assertSame([], $this->alarms, 'one failed run is not an alarm');
        $this->assertSame('1970-01-01 00:00:00', Cache::get('eee:sync-mv-labels:since', '1970-01-01 00:00:00'),
            'the cursor stays put so the next run sends the same labels');
    }

    public function test_the_alarm_is_raised_when_the_browser_stays_unreachable(): void
    {
        Http::fake(fn () => throw new ConnectionException('cURL error 28: Operation timed out'));

        $this->sync();
        $this->sync();
        $this->assertSame([], $this->alarms);

        $this->sync();
        $this->assertCount(1, $this->alarms);
        $this->assertStringContainsString('3 runs in a row', $this->alarms[0]);
    }

    /** fly.dev answers 502 while the browser's machine is down or starting; that is retried too. */
    public function test_a_server_error_is_retried_and_the_sync_completes(): void
    {
        Http::fake([
            self::URL.'/*' => Http::sequence()
                ->push('Bad Gateway', 502)
                ->push(['inserted' => 1, 'rejected' => 0]),
        ]);

        $this->assertSame(0, $this->sync());
        Http::assertSentCount(2);
        $this->assertSame([], $this->alarms);
    }

    public function test_the_alarm_is_raised_when_the_browser_keeps_answering_with_a_server_error(): void
    {
        Http::fake([self::URL.'/*' => Http::response('Bad Gateway', 502)]);

        $this->sync();
        $this->sync();
        $this->assertSame([], $this->alarms);

        $this->sync();
        $this->assertCount(1, $this->alarms);
        $this->assertStringContainsString('HTTP 502', $this->alarms[0]);
    }

    public function test_a_run_that_gets_through_starts_the_count_again(): void
    {
        $calls = 0;
        Http::fake(function () use (&$calls) {
            $calls++;

            // Runs 1 and 2 fail on every attempt; run 3 succeeds; runs 4 and 5 fail again.
            if ($calls === 7) {
                return Http::response(['inserted' => 1, 'rejected' => 0]);
            }

            throw new ConnectionException('cURL error 28: Operation timed out');
        });

        $this->sync();
        $this->sync();
        $this->assertSame(0, $this->sync());

        // New labels for the next runs to send.
        DB::table('microactions')->update(['timestamp' => now()->addMinute()]);
        $this->sync();
        $this->sync();

        $this->assertSame([], $this->alarms);
    }
}
