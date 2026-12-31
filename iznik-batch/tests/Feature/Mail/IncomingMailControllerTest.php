<?php

namespace Tests\Feature\Mail;

use App\Services\Mail\Incoming\IncomingMailService;
use App\Services\Mail\Incoming\RoutingResult;
use Tests\Support\EmailFixtures;
use Tests\TestCase;

/**
 * What the HTTP entry point tells Postfix: 200 when the mail is dealt with, 503 when it should
 * be sent again.
 */
class IncomingMailControllerTest extends TestCase
{
    use EmailFixtures;

    private function deliver(): \Illuminate\Testing\TestResponse
    {
        $raw = $this->createMinimalEmail([
            'From' => 'someone@example.com',
            'To' => 'somegroup@groups.ilovefreegle.org',
            'Subject' => 'OFFER: Something (London)',
        ], 'Body.');

        return $this->call('POST', '/api/mail/incoming', [], [], [], [
            'HTTP_X_ENVELOPE_FROM' => 'someone@example.com',
            'HTTP_X_ENVELOPE_TO' => 'somegroup@groups.ilovefreegle.org',
            'CONTENT_TYPE' => 'message/rfc822',
        ], $raw);
    }

    public function test_a_temporary_failure_is_answered_503_so_postfix_retries(): void
    {
        $service = \Mockery::mock(IncomingMailService::class);
        $service->shouldReceive('route')->andReturn(RoutingResult::FAILURE);
        $service->shouldReceive('getLastRoutingContext')->andReturn([]);
        $this->app->instance(IncomingMailService::class, $service);

        $this->deliver()->assertStatus(503);
    }

    public function test_a_transient_database_error_is_answered_503(): void
    {
        $error = new \PDOException('SQLSTATE[40001]: Deadlock found');
        (new \ReflectionProperty(\Exception::class, 'code'))->setValue($error, '40001');
        $error->errorInfo = ['40001', 1213, 'Deadlock found when trying to get lock'];
        $service = \Mockery::mock(IncomingMailService::class);
        $service->shouldReceive('route')->andThrow($error);
        $this->app->instance(IncomingMailService::class, $service);

        $this->deliver()->assertStatus(503);
    }

    public function test_a_dropped_mail_is_answered_200(): void
    {
        $service = \Mockery::mock(IncomingMailService::class);
        $service->shouldReceive('route')->andReturn(RoutingResult::DROPPED);
        $service->shouldReceive('getLastRoutingContext')->andReturn([]);
        $this->app->instance(IncomingMailService::class, $service);

        $this->deliver()->assertStatus(200);
    }

    public function test_the_key_in_an_unsubscribe_address_is_not_logged(): void
    {
        $handler = new \Monolog\Handler\TestHandler;
        \Illuminate\Support\Facades\Log::getLogger()->pushHandler($handler);

        $service = \Mockery::mock(IncomingMailService::class);
        $service->shouldReceive('route')->andReturn(RoutingResult::DROPPED);
        $service->shouldReceive('getLastRoutingContext')->andReturn([]);
        $this->app->instance(IncomingMailService::class, $service);

        $to = 'unsubscribe-4321-0123456789abcdef0123456789abcdef-digest@users.ilovefreegle.org';
        $this->call('POST', '/api/mail/incoming', [], [], [], [
            'HTTP_X_ENVELOPE_FROM' => 'someone@example.com',
            'HTTP_X_ENVELOPE_TO' => $to,
            'CONTENT_TYPE' => 'message/rfc822',
        ], $this->createMinimalEmail(['From' => 'someone@example.com', 'To' => $to, 'Subject' => 'unsubscribe'], 'Body.'))
            ->assertStatus(200);

        $logged = json_encode(array_map(fn ($r) => [$r->message, $r->context], $handler->getRecords()));
        $this->assertStringContainsString('unsubscribe-4321-[redacted]-digest', $logged);
        $this->assertStringNotContainsString('0123456789abcdef', $logged);
    }
}
