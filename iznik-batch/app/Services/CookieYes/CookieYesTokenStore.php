<?php

namespace App\Services\CookieYes;

use App\Services\ConfigTableStore;

/**
 * Keeps the CookieYes OAuth login in the shared `config` table, encrypted with
 * APP_KEY, so it survives redeploys and is never readable as plain text there.
 */
class CookieYesTokenStore
{
    // Client id, token endpoint, refresh token and the cached access token.
    public const KEY = 'cookieyes.oauth';

    // A login started by cookieyes:authorize and not yet completed.
    public const PENDING_KEY = 'cookieyes.oauth_pending';

    private readonly ConfigTableStore $config;

    public function __construct(?ConfigTableStore $config = null)
    {
        $this->config = $config ?? new ConfigTableStore();
    }

    public function credentials(): ?array
    {
        return $this->config->readEncrypted(self::KEY);
    }

    public function saveCredentials(array $credentials): void
    {
        $this->config->writeEncrypted(self::KEY, $credentials);
    }

    public function pending(): ?array
    {
        return $this->config->readEncrypted(self::PENDING_KEY);
    }

    public function savePending(array $pending): void
    {
        $this->config->writeEncrypted(self::PENDING_KEY, $pending);
    }

    public function forgetPending(): void
    {
        $this->config->forget(self::PENDING_KEY);
    }
}
