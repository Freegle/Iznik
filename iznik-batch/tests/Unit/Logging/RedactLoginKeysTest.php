<?php

namespace Tests\Unit\Logging;

use App\Logging\RedactLoginKeys;
use Illuminate\Support\Facades\Log;
use Monolog\Handler\TestHandler;
use Tests\TestCase;

class RedactLoginKeysTest extends TestCase
{
    public function test_every_channel_that_writes_somewhere_hides_login_keys(): void
    {
        foreach (['stack', 'single', 'daily', 'slack', 'papertrail', 'stderr', 'syslog', 'errorlog', 'incoming_mail'] as $channel) {
            $this->assertContains(RedactLoginKeys::class, config("logging.channels.{$channel}.tap", []), $channel);
        }
    }

    public function test_a_logged_message_and_its_context_lose_the_key(): void
    {
        $handler = new TestHandler;
        Log::channel('single')->getLogger()->pushHandler($handler);

        Log::channel('single')->info('Mail for unsubscribe-5-abcdef0123-all@users.ilovefreegle.org', [
            'recipient' => 'unsubscribe-5-abcdef0123-all@users.ilovefreegle.org',
            'link' => ['url' => 'https://www.ilovefreegle.org/settings?u=5&k=abcdef0123'],
        ]);

        $record = $handler->getRecords()[0];
        $this->assertSame('Mail for unsubscribe-5-[redacted]-all@users.ilovefreegle.org', $record->message);
        $this->assertSame('unsubscribe-5-[redacted]-all@users.ilovefreegle.org', $record->context['recipient']);
        $this->assertSame('https://www.ilovefreegle.org/settings?u=5&k=[redacted]', $record->context['link']['url']);
    }
}
