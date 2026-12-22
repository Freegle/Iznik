<?php

namespace App\Services\Xero;

use App\Services\ConfigTableStore;
use Illuminate\Http\Client\ConnectionException;
use Illuminate\Http\Client\PendingRequest;
use Illuminate\Http\Client\Response;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Facades\Log;
use Illuminate\Support\Str;

/**
 * The login for Freegle's own Xero app (an ordinary OAuth 2 web app, not a paid
 * custom connection).
 *
 * Connecting takes one click from someone with access to Freegle's Xero:
 *
 * 1. xero:connect saves a random state (plain, so the Go API can read it) and
 *    prints a link to Xero's consent page.
 * 2. The treasurer opens it, logs in and clicks Allow. Xero sends their browser
 *    to the Go API's /xero/callback, which checks the state and saves the code.
 * 3. xero:finish-connect, every minute, swaps the code for tokens. Xero's codes
 *    last five minutes, so the code is used well inside that.
 *
 * After that it runs unattended. Xero rotates the refresh token on every use and
 * a refresh token unused for 60 days dies, so the daily import keeps it alive.
 * The new token is saved before anything else happens, and refreshing is done
 * under a lock so two processes can never spend the same token.
 */
class XeroOAuth
{
    // Login: refresh token, cached access token, the organisation it reaches.
    public const KEY = 'xero.oauth';

    // A connect link that has been handed out. Plain JSON: the Go API reads it.
    public const STATE_KEY = 'xero.oauth_state';

    // What Xero sent back to the Go API's callback. Plain JSON: the Go API writes it.
    public const CALLBACK_KEY = 'xero.oauth_callback';

    // How long a connect link stays usable. The Go API applies the same limit.
    public const STATE_TTL_HOURS = 24;

    private const EXPIRY_MARGIN_SECONDS = 60;

    private const LOCK = 'xero-oauth-refresh';

    // Longer than a refresh can take: two attempts of 30 seconds, 5 seconds apart, then the save.
    private const LOCK_SECONDS = 90;

    public function __construct(private readonly ConfigTableStore $config)
    {
    }

    /**
     * Start a connection and return the link for the treasurer to open.
     */
    public function connectLink(): string
    {
        $this->requireAppCredentials();

        $state = Str::random(40);
        $this->config->writePlain(self::STATE_KEY, ['state' => $state, 'created_at' => now()->timestamp]);
        $this->config->forget(self::CALLBACK_KEY);

        return config('freegle.xero.authorize_url') . '?' . http_build_query([
            'response_type' => 'code',
            'client_id' => config('freegle.xero.client_id'),
            'redirect_uri' => config('freegle.xero.redirect_uri'),
            'scope' => config('freegle.xero.scopes'),
            'state' => $state,
        ], '', '&', PHP_QUERY_RFC3986);
    }

    /**
     * Finish a connection whose approval the Go API has received.
     *
     * @return string|null the organisation now connected, or null when nothing is waiting
     */
    public function finishConnect(): ?string
    {
        $callback = $this->config->readPlain(self::CALLBACK_KEY);
        if ($callback === null) {
            return null;
        }

        // A code is single-use. Whatever happens next, it is not tried twice.
        $this->config->forget(self::CALLBACK_KEY);
        $pending = $this->config->readPlain(self::STATE_KEY);
        $this->config->forget(self::STATE_KEY);

        if ($pending === null || ! hash_equals((string) $pending['state'], (string) ($callback['state'] ?? ''))) {
            throw new XeroException('An approval arrived that does not match the latest connect link. Run php artisan xero:connect and send the new link.');
        }

        if (! empty($callback['error'])) {
            throw new XeroException('Xero did not connect: ' . $callback['error'] . '. Run php artisan xero:connect and send the new link.');
        }

        if (empty($callback['code'])) {
            throw new XeroException('The approval from Xero carried no code. Run php artisan xero:connect and send the new link.');
        }

        $tokens = $this->tokenRequest([
            'grant_type' => 'authorization_code',
            'code' => $callback['code'],
            'redirect_uri' => config('freegle.xero.redirect_uri'),
        ], 'finishing the connection');

        if (empty($tokens['refresh_token'])) {
            throw new XeroException('Xero issued no refresh token, so the import could not run unattended. Check XERO_SCOPES includes offline_access.');
        }

        // The organisation is pinned: to XERO_TENANT_ID when set, else to the one
        // already connected. An approval for any other is refused and the working
        // connection is left alone, so someone holding a link cannot switch the
        // import to an organisation of their own.
        $pinned = (string) config('freegle.xero.tenant_id') ?: ($this->config->readEncrypted(self::KEY)['tenant_id'] ?? '');

        $credentials = $this->withTokens([], $tokens);
        $tenant = $this->organisation($credentials['access_token'], (string) $pinned);

        $credentials['tenant_id'] = $tenant['tenantId'];
        $credentials['tenant_name'] = $tenant['tenantName'] ?? '';
        $credentials['connected_at'] = now()->toIso8601String();
        // Under the refresh lock, or an import refreshing the login this one replaces could save its
        // own tokens over these. The wait outlasts the lock, because tokens that are not saved can
        // only be had again by asking the treasurer.
        Cache::lock(self::LOCK, self::LOCK_SECONDS)->block(
            self::LOCK_SECONDS + 5,
            fn () => $this->config->writeEncrypted(self::KEY, $credentials),
        );

        Log::info('Xero connected', ['tenant' => $credentials['tenant_name']]);

        return $credentials['tenant_name'];
    }

    /**
     * A usable access token, refreshing it if it has expired.
     */
    public function accessToken(): string
    {
        $credentials = $this->credentials();
        if ($this->stillValid($credentials)) {
            return $credentials['access_token'];
        }

        return Cache::lock(self::LOCK, self::LOCK_SECONDS)->block(30, function () {
            // Another process may have refreshed while we waited for the lock.
            $credentials = $this->credentials();
            if ($this->stillValid($credentials)) {
                return $credentials['access_token'];
            }

            return $this->refresh($credentials);
        });
    }

    public function tenantId(): string
    {
        return (string) $this->credentials()['tenant_id'];
    }

    /**
     * What a person needs to know about the connection, for xero:connect --status.
     *
     * @return array{connected:bool, organisation:?string, organisation_id:?string, connected_at:?string, link_waiting:bool, approval_waiting:bool}
     */
    public function status(): array
    {
        $credentials = $this->config->readEncrypted(self::KEY);
        $pending = $this->config->readPlain(self::STATE_KEY);

        return [
            'connected' => ! empty($credentials['refresh_token']),
            'organisation' => $credentials['tenant_name'] ?? null,
            'organisation_id' => $credentials['tenant_id'] ?? null,
            'connected_at' => $credentials['connected_at'] ?? null,
            'link_waiting' => $pending !== null && now()->timestamp - (int) $pending['created_at'] < self::STATE_TTL_HOURS * 3600,
            'approval_waiting' => $this->config->readPlain(self::CALLBACK_KEY) !== null,
        ];
    }

    private function refresh(array $credentials): string
    {
        // Xero may have rotated the token even when its answer never arrived. It keeps
        // accepting the old one for a short grace period, so try again at once rather
        // than leaving it until tomorrow's run, when it would be dead.
        try {
            $response = retry(2, fn () => $this->tokenClient()->post(config('freegle.xero.token_url'), [
                'grant_type' => 'refresh_token',
                'refresh_token' => $credentials['refresh_token'],
            ]), 5000, fn ($e) => $e instanceof ConnectionException);
        } catch (ConnectionException $e) {
            throw new XeroException('Could not reach Xero to refresh the login: ' . $e->getMessage(), 0, $e);
        }

        // invalid_grant: the refresh token expired (60 days unused), was revoked, or
        // the person who approved it lost access. Anything else is worth another go.
        if (in_array($response->status(), [400, 401], true)) {
            throw new XeroAuthException('The Xero connection has been lost (' . ($response->json('error') ?? $response->status()) . '). Run php artisan xero:connect and ask the treasurer to approve it again.');
        }

        // The old refresh token is spent: losing the new one to a failed write would
        // mean asking the treasurer again, so the save is retried.
        $credentials = $this->withTokens($credentials, $this->json($response, 'refreshing the login'));
        retry(3, fn () => $this->config->writeEncrypted(self::KEY, $credentials), 500);

        return $credentials['access_token'];
    }

    /**
     * The organisation the approval reached. The consent page lets the person pick
     * one, so normally there is exactly one; if they connected more than one, the
     * newest wins.
     */
    private function organisation(string $accessToken, string $pinned): array
    {
        try {
            $response = Http::withToken($accessToken)->acceptJson()->timeout(30)->get(config('freegle.xero.connections_url'));
        } catch (ConnectionException $e) {
            throw new XeroException('Could not reach Xero to read the connected organisation: ' . $e->getMessage(), 0, $e);
        }

        $organisations = collect($this->json($response, 'reading the connected organisation'))
            ->filter(fn ($c) => is_array($c) && ($c['tenantType'] ?? '') === 'ORGANISATION' && ! empty($c['tenantId']))
            ->sortByDesc(fn ($c) => (string) ($c['createdDateUtc'] ?? ''))
            ->values();

        if ($pinned !== '') {
            $organisations = $organisations->where('tenantId', $pinned)->values();
            if ($organisations->isEmpty()) {
                throw new XeroException("The approval was for a different Xero organisation, not {$pinned}. Nothing was changed. Run php artisan xero:connect and choose Freegle on the Xero page.");
            }
        }

        if ($organisations->isEmpty()) {
            throw new XeroException('The approval did not include an organisation. Run php artisan xero:connect and choose Freegle on the Xero page.');
        }

        return $organisations->first();
    }

    private function credentials(): array
    {
        $credentials = $this->config->readEncrypted(self::KEY);
        if (empty($credentials['refresh_token']) || empty($credentials['tenant_id'])) {
            throw new XeroAuthException('Xero is not connected. Run php artisan xero:connect and send the link to the treasurer.');
        }

        return $credentials;
    }

    private function stillValid(array $credentials): bool
    {
        return ! empty($credentials['access_token'])
            && (int) ($credentials['access_expires_at'] ?? 0) - self::EXPIRY_MARGIN_SECONDS > now()->timestamp;
    }

    private function withTokens(array $credentials, array $tokens): array
    {
        if (empty($tokens['access_token'])) {
            throw new XeroException('Xero returned no access token');
        }

        $credentials['access_token'] = $tokens['access_token'];
        $credentials['access_expires_at'] = now()->timestamp + (int) ($tokens['expires_in'] ?? 1800);
        if (! empty($tokens['refresh_token'])) {
            $credentials['refresh_token'] = $tokens['refresh_token'];
        }

        return $credentials;
    }

    private function tokenRequest(array $form, string $doing): array
    {
        try {
            $response = $this->tokenClient()->post(config('freegle.xero.token_url'), $form);
        } catch (ConnectionException $e) {
            throw new XeroException("Could not reach Xero when {$doing}: " . $e->getMessage(), 0, $e);
        }

        return $this->json($response, $doing);
    }

    private function tokenClient(): PendingRequest
    {
        $this->requireAppCredentials();

        return Http::asForm()->acceptJson()->timeout(30)
            ->withBasicAuth((string) config('freegle.xero.client_id'), (string) config('freegle.xero.client_secret'));
    }

    private function requireAppCredentials(): void
    {
        if ((string) config('freegle.xero.client_id') === '' || (string) config('freegle.xero.client_secret') === '') {
            throw new XeroException('XERO_CLIENT_ID and XERO_CLIENT_SECRET are not set. Register the app at developer.xero.com first.');
        }
    }

    private function json(Response $response, string $doing): array
    {
        if (! $response->successful()) {
            throw new XeroException("Xero returned HTTP {$response->status()} when {$doing}: " . Str::limit($response->body(), 200));
        }

        $json = $response->json();
        if (! is_array($json)) {
            throw new XeroException("Xero returned something other than JSON when {$doing}");
        }

        return $json;
    }
}
