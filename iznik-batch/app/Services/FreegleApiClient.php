<?php

namespace App\Services;

use Illuminate\Support\Facades\Log;

/**
 * HTTP client for the Freegle Go API (apiv2).
 *
 * Handles authentication via Link-based login and provides
 * methods for message creation and image upload.
 */
class FreegleApiClient
{
    private string $baseUrl;

    private ?string $jwt = null;

    /**
     * Mock responses for testing. When set, real HTTP calls are bypassed.
     *
     * @var array|null Array of ['status' => int, 'body' => array]
     */
    private static ?array $mockResponses = null;

    private static int $mockIndex = 0;

    /** Whether the missing search-matches key has been logged by this process. */
    private static bool $warnedNoSearchMatchesKey = false;

    /** The extra headers of the last request, for tests. */
    private static array $lastExtraHeaders = [];

    public function __construct(?string $baseUrl = null)
    {
        $this->baseUrl = rtrim($baseUrl ?? config('freegle.api.v2_url'), '/');
    }

    /**
     * Set mock responses for testing.
     */
    public static function fake(array $responses): void
    {
        self::$mockResponses = $responses;
        self::$mockIndex = 0;
    }

    /**
     * Clear mock responses.
     */
    public static function clearFake(): void
    {
        self::$mockResponses = null;
        self::$mockIndex = 0;
        self::$lastExtraHeaders = [];
        self::$warnedNoSearchMatchesKey = false;
    }

    /**
     * The extra headers sent with the last request, for tests.
     */
    public static function lastExtraHeaders(): array
    {
        return self::$lastExtraHeaders;
    }

    /**
     * Authenticate to the API using a Link login key.
     *
     * @param  int  $userId  User ID
     * @param  string  $linkKey  Link login key from users_logins
     * @return bool True if authentication succeeded
     */
    public function authenticate(int $userId, string $linkKey): bool
    {
        $response = $this->post('/session', [
            'u' => $userId,
            'k' => $linkKey,
        ]);

        if ($response && ($response['ret'] ?? -1) === 0 && ! empty($response['jwt'])) {
            $this->jwt = $response['jwt'];

            return true;
        }

        Log::warning('FreegleApiClient: authentication failed', [
            'userId' => $userId,
            'response' => $response,
        ]);

        return false;
    }

    /**
     * Create a message attachment from a TUS upload.
     *
     * @param  string  $externalUid  TUS external UID (e.g. "freegletusd-abc123")
     * @return int|null Attachment ID, or null on failure
     */
    public function createImageAttachment(string $externalUid): ?int
    {
        $response = $this->post('/image', [
            'externaluid' => $externalUid,
            'type' => 'Message',
        ]);

        if ($response && ($response['ret'] ?? -1) === 0 && ! empty($response['id'])) {
            return (int) $response['id'];
        }

        Log::warning('FreegleApiClient: create image attachment failed', [
            'externalUid' => $externalUid,
            'response' => $response,
        ]);

        return null;
    }

    /**
     * Create a draft message.
     *
     * @return int|null Message ID, or null on failure
     */
    public function createMessage(array $params): ?int
    {
        $response = $this->put('/message', $params);

        if ($response && ($response['ret'] ?? -1) === 0 && ! empty($response['id'])) {
            return (int) $response['id'];
        }

        Log::warning('FreegleApiClient: create message failed', [
            'params' => $params,
            'response' => $response,
        ]);

        return null;
    }

    /**
     * Publish a draft message via JoinAndPost action.
     *
     * @param  bool  $forcePending  Force the message to Pending regardless of moderation status
     * @return bool True on success
     */
    public function publishMessage(int $messageId, int $groupId, bool $forcePending = false): bool
    {
        $params = [
            'id' => $messageId,
            'action' => 'JoinAndPost',
            'groupid' => $groupId,
        ];

        if ($forcePending) {
            $params['forcepending'] = true;
        }

        $response = $this->post('/message', $params);

        if ($response && ($response['ret'] ?? -1) === 0) {
            return true;
        }

        Log::warning('FreegleApiClient: publish message failed', [
            'messageId' => $messageId,
            'groupId' => $groupId,
            'response' => $response,
        ]);

        return false;
    }

    /**
     * Patch a message (e.g. to set deadline).
     *
     * @return bool True on success
     */
    public function patchMessage(int $messageId, array $params): bool
    {
        $params['id'] = $messageId;
        $response = $this->patch('/message', $params);

        return $response && ($response['ret'] ?? -1) === 0;
    }

    /**
     * Opposite-type posts matching a given post, from the apiv2 in-memory vector
     * store (GET /message/{id}/matches). Returns a list of matched-post rows
     * (['id', 'groupid', 'score', 'lat', 'lng']); empty on any failure so the
     * matched-posts mail degrades to "no matches" rather than erroring.
     *
     * @return array<int, array<string, mixed>>
     */
    public function matchesForPost(int $msgid, int $limit = 10): array
    {
        $response = $this->get('/message/'.$msgid.'/matches', ['limit' => $limit]);

        // The endpoint returns a bare JSON array (not the {ret,...} envelope).
        if (is_array($response) && ! isset($response['ret'])) {
            return $response;
        }

        return [];
    }

    /**
     * Members whose saved search matches this post, at the matched-posts
     * threshold. Same shape and same bar as matchesForPost - both compare stored
     * document embeddings, so a score means the same thing from either.
     *
     * @return array<int,array{userid:int,searchid:int,term:string,score:float}>
     */
    public function searchMatchesForPost(int $msgid, int $limit = 10): array
    {
        // The endpoint answers only the batch, which proves itself with a shared key.
        $key = (string) config('freegle.api.search_matches_key', '');
        if ($key === '') {
            if (! self::$warnedNoSearchMatchesKey) {
                self::$warnedNoSearchMatchesKey = true;
                Log::warning('FreegleApiClient: SEARCH_MATCHES_KEY is not set, so saved searches match nothing');
            }

            return [];
        }

        $response = $this->get('/message/'.$msgid.'/searchmatches', ['limit' => $limit], ['X-Search-Matches-Key: '.$key]);

        if (is_array($response) && ! isset($response['ret'])) {
            return $response;
        }

        return [];
    }

    private function get(string $path, array $query = [], array $headers = []): mixed
    {
        if ($query) {
            $path .= '?'.http_build_query($query);
        }

        return $this->request('GET', $path, [], $headers);
    }

    private function patch(string $path, array $data): ?array
    {
        return $this->request('PATCH', $path, $data);
    }

    private function post(string $path, array $data): ?array
    {
        return $this->request('POST', $path, $data);
    }

    private function put(string $path, array $data): ?array
    {
        return $this->request('PUT', $path, $data);
    }

    private function request(string $method, string $path, array $data, array $extraHeaders = []): ?array
    {
        self::$lastExtraHeaders = $extraHeaders;

        if (self::$mockResponses !== null) {
            if (isset(self::$mockResponses[self::$mockIndex])) {
                $mock = self::$mockResponses[self::$mockIndex++];

                return $mock['body'] ?? null;
            }

            return null;
        }

        $url = $this->baseUrl.$path;

        $headers = array_merge(['Content-Type: application/json'], $extraHeaders);
        if ($this->jwt) {
            $headers[] = 'Authorization: '.$this->jwt;
        }

        $ch = curl_init();
        curl_setopt($ch, CURLOPT_URL, $url);
        curl_setopt($ch, CURLOPT_CUSTOMREQUEST, $method);
        curl_setopt($ch, CURLOPT_RETURNTRANSFER, true);
        if ($method !== 'GET') {
            curl_setopt($ch, CURLOPT_POSTFIELDS, json_encode($data));
        }
        curl_setopt($ch, CURLOPT_HTTPHEADER, $headers);
        curl_setopt($ch, CURLOPT_TIMEOUT, 30);

        $result = curl_exec($ch);
        $errno = curl_errno($ch);
        $httpCode = curl_getinfo($ch, CURLINFO_HTTP_CODE);
        curl_close($ch);

        if ($errno) {
            Log::error('FreegleApiClient: curl error', [
                'method' => $method,
                'url' => $url,
                'errno' => $errno,
            ]);

            return null;
        }

        $decoded = json_decode($result, true);

        if ($decoded === null) {
            Log::error('FreegleApiClient: invalid JSON response', [
                'method' => $method,
                'url' => $url,
                'httpCode' => $httpCode,
                'body' => substr($result, 0, 500),
            ]);

            return null;
        }

        return $decoded;
    }

    /**
     * Check if the client has a valid JWT.
     */
    public function isAuthenticated(): bool
    {
        return $this->jwt !== null;
    }
}
