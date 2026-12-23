<?php

namespace Tests\Unit\Services\Xero;

use App\Services\ConfigTableStore;
use App\Services\Xero\XeroAuthException;
use App\Services\Xero\XeroException;
use App\Services\Xero\XeroOAuth;
use Illuminate\Http\Client\Request;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Sleep;
use Tests\TestCase;

class XeroOAuthTest extends TestCase
{
    private ConfigTableStore $config;

    private XeroOAuth $oauth;

    protected function setUp(): void
    {
        parent::setUp();
        config([
            'freegle.xero.client_id' => 'client-1',
            'freegle.xero.client_secret' => 'secret-1',
            'freegle.xero.redirect_uri' => 'https://api.example.org/apiv2/xero/callback',
        ]);
        $this->config = new ConfigTableStore();
        foreach ([XeroOAuth::KEY, XeroOAuth::STATE_KEY, XeroOAuth::CALLBACK_KEY] as $key) {
            $this->config->forget($key);
        }
        $this->oauth = new XeroOAuth($this->config);
    }

    /**
     * One fake for Xero's identity server and connections list, keyed on the
     * request, because Http::fake() merges and the first stub wins.
     *
     * @param  callable(Request): mixed  $token
     */
    private function fakeXero(callable $token, ?array $connections = null): void
    {
        Http::fake(function (Request $request) use ($token, $connections) {
            if (str_contains($request->url(), 'identity.xero.com/connect/token')) {
                return $token($request);
            }
            if (str_contains($request->url(), 'api.xero.com/connections')) {
                return Http::response($connections ?? [
                    ['id' => 'c1', 'tenantId' => 'tenant-1', 'tenantType' => 'ORGANISATION', 'tenantName' => 'Freegle Ltd', 'createdDateUtc' => '2026-12-07T10:00:00'],
                ]);
            }

            return Http::response('unexpected ' . $request->url(), 500);
        });
    }

    private function approve(string $code = 'code-1', ?string $state = null, ?string $error = null): void
    {
        $state ??= $this->config->readPlain(XeroOAuth::STATE_KEY)['state'];
        $this->config->writePlain(XeroOAuth::CALLBACK_KEY, array_filter([
            'state' => $state, 'code' => $error ? null : $code, 'error' => $error, 'received_at' => now()->timestamp,
        ]));
    }

    public function test_connect_link_points_at_xero_with_a_fresh_state(): void
    {
        $url = $this->oauth->connectLink();

        parse_str((string) parse_url($url, PHP_URL_QUERY), $query);
        $this->assertStringStartsWith('https://login.xero.com/identity/connect/authorize?', $url);
        $this->assertSame('code', $query['response_type']);
        $this->assertSame('client-1', $query['client_id']);
        $this->assertSame('https://api.example.org/apiv2/xero/callback', $query['redirect_uri']);
        $this->assertStringContainsString('offline_access', $query['scope']);
        $this->assertStringContainsString('accounting.banktransactions.read', $query['scope']);
        $this->assertSame($this->config->readPlain(XeroOAuth::STATE_KEY)['state'], $query['state']);
        $this->assertSame(40, strlen($query['state']));
    }

    public function test_connect_link_clears_an_old_approval(): void
    {
        $this->config->writePlain(XeroOAuth::CALLBACK_KEY, ['state' => 'old', 'code' => 'old']);

        $this->oauth->connectLink();

        $this->assertNull($this->config->readPlain(XeroOAuth::CALLBACK_KEY));
    }

    public function test_connect_link_needs_the_app_credentials(): void
    {
        config(['freegle.xero.client_secret' => '']);

        $this->expectException(XeroException::class);
        $this->expectExceptionMessage('XERO_CLIENT_SECRET');
        $this->oauth->connectLink();
    }

    public function test_finish_connect_with_nothing_waiting_does_nothing(): void
    {
        Http::fake();

        $this->assertNull($this->oauth->finishConnect());
        Http::assertNothingSent();
    }

    public function test_finish_connect_swaps_the_code_and_saves_the_organisation(): void
    {
        $this->oauth->connectLink();
        $this->approve('code-1');
        $sent = null;
        $this->fakeXero(function (Request $request) use (&$sent) {
            $sent = $request;

            return Http::response(['access_token' => 'access-1', 'refresh_token' => 'refresh-1', 'expires_in' => 1800]);
        });

        $this->assertSame('Freegle Ltd', $this->oauth->finishConnect());

        $this->assertSame('authorization_code', $sent['grant_type']);
        $this->assertSame('code-1', $sent['code']);
        $this->assertSame('https://api.example.org/apiv2/xero/callback', $sent['redirect_uri']);
        $this->assertSame('Basic ' . base64_encode('client-1:secret-1'), $sent->header('Authorization')[0]);

        $saved = $this->config->readEncrypted(XeroOAuth::KEY);
        $this->assertSame('refresh-1', $saved['refresh_token']);
        $this->assertSame('tenant-1', $saved['tenant_id']);
        $this->assertNull($this->config->readPlain(XeroOAuth::STATE_KEY));
        $this->assertNull($this->config->readPlain(XeroOAuth::CALLBACK_KEY));
        $this->assertTrue($this->oauth->status()['connected']);
        $this->assertSame('tenant-1', $this->oauth->tenantId());
    }

    public function test_finish_connect_keeps_the_login_encrypted(): void
    {
        $this->oauth->connectLink();
        $this->approve();
        $this->fakeXero(fn () => Http::response(['access_token' => 'access-1', 'refresh_token' => 'refresh-1']));

        $this->oauth->finishConnect();

        $raw = \DB::table('config')->where('key', XeroOAuth::KEY)->value('value');
        $this->assertStringNotContainsString('refresh-1', $raw);
    }

    public function test_finish_connect_takes_the_newest_organisation(): void
    {
        $this->oauth->connectLink();
        $this->approve();
        $this->fakeXero(fn () => Http::response(['access_token' => 'a', 'refresh_token' => 'r']), [
            ['tenantId' => 'old', 'tenantType' => 'ORGANISATION', 'tenantName' => 'Old', 'createdDateUtc' => '2026-01-01T00:00:00'],
            ['tenantId' => 'practice', 'tenantType' => 'PRACTICE', 'tenantName' => 'Practice', 'createdDateUtc' => '2026-12-31T00:00:00'],
            ['tenantId' => 'new', 'tenantType' => 'ORGANISATION', 'tenantName' => 'New', 'createdDateUtc' => '2026-12-07T00:00:00'],
        ]);

        $this->assertSame('New', $this->oauth->finishConnect());
    }

    public function test_finish_connect_refuses_an_approval_for_another_link(): void
    {
        $this->oauth->connectLink();
        $this->approve('code-1', 'not-the-state');
        Http::fake();

        try {
            $this->oauth->finishConnect();
            $this->fail('expected a refusal');
        } catch (XeroException $e) {
            $this->assertStringContainsString('does not match', $e->getMessage());
        }
        Http::assertNothingSent();
        // The code is single-use: it is not left to be tried again.
        $this->assertNull($this->config->readPlain(XeroOAuth::CALLBACK_KEY));
    }

    public function test_finish_connect_reports_a_decline(): void
    {
        $this->oauth->connectLink();
        $this->approve(error: 'access_denied');
        Http::fake();

        $this->expectExceptionMessage('access_denied');
        $this->oauth->finishConnect();
    }

    public function test_finish_connect_needs_a_refresh_token(): void
    {
        $this->oauth->connectLink();
        $this->approve();
        $this->fakeXero(fn () => Http::response(['access_token' => 'a']));

        $this->expectExceptionMessage('offline_access');
        $this->oauth->finishConnect();
    }

    public function test_finish_connect_reports_a_failed_swap(): void
    {
        $this->oauth->connectLink();
        $this->approve();
        $this->fakeXero(fn () => Http::response(['error' => 'invalid_grant'], 400));

        $this->expectExceptionMessage('HTTP 400');
        $this->oauth->finishConnect();
    }

    public function test_finish_connect_needs_an_organisation(): void
    {
        $this->oauth->connectLink();
        $this->approve();
        $this->fakeXero(fn () => Http::response(['access_token' => 'a', 'refresh_token' => 'r']), []);

        $this->expectExceptionMessage('did not include an organisation');
        $this->oauth->finishConnect();
    }

    public function test_access_token_is_reused_while_valid(): void
    {
        $this->config->writeEncrypted(XeroOAuth::KEY, [
            'refresh_token' => 'r', 'tenant_id' => 't', 'access_token' => 'still-good', 'access_expires_at' => now()->addMinutes(20)->timestamp,
        ]);
        Http::fake();

        $this->assertSame('still-good', $this->oauth->accessToken());
        Http::assertNothingSent();
    }

    public function test_access_token_refresh_saves_the_rotated_refresh_token(): void
    {
        $this->config->writeEncrypted(XeroOAuth::KEY, [
            'refresh_token' => 'refresh-old', 'tenant_id' => 't', 'access_token' => 'expired', 'access_expires_at' => now()->subMinute()->timestamp,
        ]);
        $sent = null;
        $this->fakeXero(function (Request $request) use (&$sent) {
            $sent = $request;

            return Http::response(['access_token' => 'access-new', 'refresh_token' => 'refresh-new', 'expires_in' => 1800]);
        });

        $this->assertSame('access-new', $this->oauth->accessToken());

        $this->assertSame('refresh_token', $sent['grant_type']);
        $this->assertSame('refresh-old', $sent['refresh_token']);
        $saved = $this->config->readEncrypted(XeroOAuth::KEY);
        $this->assertSame('refresh-new', $saved['refresh_token']);
        $this->assertSame('t', $saved['tenant_id']);
    }

    public function test_a_dead_refresh_token_says_to_connect_again(): void
    {
        $this->config->writeEncrypted(XeroOAuth::KEY, [
            'refresh_token' => 'dead', 'tenant_id' => 't', 'access_expires_at' => 0,
        ]);
        $this->fakeXero(fn () => Http::response(['error' => 'invalid_grant'], 400));

        try {
            $this->oauth->accessToken();
            $this->fail('expected XeroAuthException');
        } catch (XeroAuthException $e) {
            $this->assertStringContainsString('xero:connect', $e->getMessage());
        }
        // Still counted as connected, so the daily import reports it as a failure.
        $this->assertTrue($this->oauth->status()['connected']);
    }

    public function test_a_server_error_on_refresh_is_not_a_lost_connection(): void
    {
        $this->config->writeEncrypted(XeroOAuth::KEY, ['refresh_token' => 'r', 'tenant_id' => 't', 'access_expires_at' => 0]);
        $this->fakeXero(fn () => Http::response('down', 503));

        try {
            $this->oauth->accessToken();
            $this->fail('expected XeroException');
        } catch (XeroAuthException) {
            $this->fail('a 503 is not a lost connection');
        } catch (XeroException $e) {
            $this->assertStringContainsString('HTTP 503', $e->getMessage());
        }
    }

    public function test_not_connected_says_so(): void
    {
        $this->expectException(XeroAuthException::class);
        $this->expectExceptionMessage('not connected');
        $this->oauth->accessToken();
    }

    public function test_status_reports_a_waiting_link_and_approval(): void
    {
        $this->assertFalse($this->oauth->status()['link_waiting']);

        $this->oauth->connectLink();
        $this->assertTrue($this->oauth->status()['link_waiting']);
        $this->assertFalse($this->oauth->status()['approval_waiting']);

        $this->approve();
        $this->assertTrue($this->oauth->status()['approval_waiting']);
        $this->assertFalse($this->oauth->status()['connected']);
    }

    public function test_status_treats_an_old_link_as_gone(): void
    {
        $this->config->writePlain(XeroOAuth::STATE_KEY, ['state' => 's', 'created_at' => now()->subHours(XeroOAuth::STATE_TTL_HOURS + 1)->timestamp]);

        $this->assertFalse($this->oauth->status()['link_waiting']);
    }

    public function test_an_approval_for_another_organisation_leaves_the_working_connection_alone(): void
    {
        $this->config->writeEncrypted(XeroOAuth::KEY, [
            'refresh_token' => 'freegle-refresh', 'tenant_id' => 'freegle-tenant', 'tenant_name' => 'Freegle Ltd',
        ]);
        $this->oauth->connectLink();
        $this->approve();
        $this->fakeXero(fn () => Http::response(['access_token' => 'a', 'refresh_token' => 'theirs']), [
            ['tenantId' => 'their-tenant', 'tenantType' => 'ORGANISATION', 'tenantName' => 'Not Freegle'],
        ]);

        try {
            $this->oauth->finishConnect();
            $this->fail('expected a refusal');
        } catch (XeroException $e) {
            $this->assertStringContainsString('different Xero organisation', $e->getMessage());
        }

        $saved = $this->config->readEncrypted(XeroOAuth::KEY);
        $this->assertSame('freegle-refresh', $saved['refresh_token']);
        $this->assertSame('freegle-tenant', $saved['tenant_id']);
    }

    public function test_reconnecting_the_same_organisation_replaces_a_dead_login(): void
    {
        $this->config->writeEncrypted(XeroOAuth::KEY, ['refresh_token' => 'dead', 'tenant_id' => 'tenant-1', 'tenant_name' => 'Freegle Ltd']);
        $this->oauth->connectLink();
        $this->approve();
        $this->fakeXero(fn () => Http::response(['access_token' => 'a', 'refresh_token' => 'fresh']));

        $this->assertSame('Freegle Ltd', $this->oauth->finishConnect());
        $this->assertSame('fresh', $this->config->readEncrypted(XeroOAuth::KEY)['refresh_token']);
    }

    public function test_a_new_connection_is_not_overwritten_by_a_refresh_of_the_old_one(): void
    {
        $this->config->writeEncrypted(XeroOAuth::KEY, ['refresh_token' => 'old', 'tenant_id' => 'tenant-1', 'tenant_name' => 'Freegle Ltd']);
        $this->oauth->connectLink();
        $this->approve();
        $this->fakeXero(fn () => Http::response(['access_token' => 'a', 'refresh_token' => 'new']));

        // An import is half way through refreshing the old login. It saves its tokens and lets go
        // of the lock while the new connection waits.
        $refreshing = Cache::lock('xero-oauth-refresh', 90);
        $this->assertTrue($refreshing->get());
        $refreshed = false;
        Sleep::fake();
        Sleep::whenFakingSleep(function () use ($refreshing, &$refreshed) {
            if (! $refreshed) {
                $refreshed = true;
                $this->config->writeEncrypted(XeroOAuth::KEY, ['refresh_token' => 'old-refreshed', 'tenant_id' => 'tenant-1', 'tenant_name' => 'Freegle Ltd']);
                $refreshing->release();
            }
        });

        $this->oauth->finishConnect();

        $this->assertTrue($refreshed, 'the new connection waits for the refresh to finish');
        $this->assertSame('new', $this->config->readEncrypted(XeroOAuth::KEY)['refresh_token']);
    }

    public function test_the_configured_organisation_is_the_only_one_accepted(): void
    {
        config(['freegle.xero.tenant_id' => 'freegle-tenant']);
        $this->oauth->connectLink();
        $this->approve();
        $this->fakeXero(fn () => Http::response(['access_token' => 'a', 'refresh_token' => 'r']), [
            ['tenantId' => 'their-tenant', 'tenantType' => 'ORGANISATION', 'tenantName' => 'Not Freegle', 'createdDateUtc' => '2026-12-31T00:00:00'],
            ['tenantId' => 'freegle-tenant', 'tenantType' => 'ORGANISATION', 'tenantName' => 'Freegle Ltd', 'createdDateUtc' => '2026-01-01T00:00:00'],
        ]);

        $this->assertSame('Freegle Ltd', $this->oauth->finishConnect());
    }

    public function test_the_configured_organisation_refuses_a_first_connection_to_another(): void
    {
        config(['freegle.xero.tenant_id' => 'freegle-tenant']);
        $this->oauth->connectLink();
        $this->approve();
        $this->fakeXero(fn () => Http::response(['access_token' => 'a', 'refresh_token' => 'r']), [
            ['tenantId' => 'their-tenant', 'tenantType' => 'ORGANISATION', 'tenantName' => 'Not Freegle'],
        ]);

        $this->expectExceptionMessage('different Xero organisation');
        $this->oauth->finishConnect();
    }
}
