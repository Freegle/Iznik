<?php

namespace App\Services\Xero;

use Carbon\Carbon;
use Carbon\CarbonInterface;
use Illuminate\Http\Client\ConnectionException;
use Illuminate\Http\Client\Response;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Sleep;
use Illuminate\Support\Str;

/**
 * Read-only calls to Xero's accounting API for Freegle's organisation.
 */
class XeroClient
{
    // Xero's page size for BankTransactions when none is asked for.
    public const PAGE_SIZE = 100;

    // Contacts asked for in one call. Keeps the URL well under any length limit.
    private const CONTACTS_PER_CALL = 50;

    // Xero allows 60 calls a minute and says how many seconds to wait when that is used up, so a
    // long read can carry on. The daily limit asks for hours, and is left for the next run.
    private const RATE_LIMIT_ATTEMPTS = 5;

    private const RATE_LIMIT_MAX_WAIT_SECONDS = 60;

    public function __construct(private readonly XeroOAuth $oauth)
    {
    }

    /**
     * Received money changed since $since.
     *
     * A bank feed line becomes a BankTransaction when the treasurer reconciles it in
     * Xero. One the treasurer enters by hand is here before it is reconciled, with
     * IsReconciled false.
     *
     * Read in order of Xero's id, which never changes. In order of UpdatedDateUTC, a
     * transaction edited while the pages are being read moves to the end and pulls the
     * first one on the next page back on to a page already read, so it is never seen.
     *
     * @return \Generator<array>
     */
    public function receivedBankTransactions(CarbonInterface $since): \Generator
    {
        $page = 1;
        do {
            $batch = $this->get('/BankTransactions', [
                'where' => 'Type=="RECEIVE"',
                'order' => 'BankTransactionID ASC',
                'page' => $page,
            ], ['If-Modified-Since' => $since->copy()->utc()->format('Y-m-d\TH:i:s')])['BankTransactions'] ?? [];

            foreach ($batch as $transaction) {
                yield $transaction;
            }
            $page++;
        } while (count($batch) >= self::PAGE_SIZE);
    }

    /**
     * Contacts by id, for their email addresses.
     *
     * @param  string[]  $ids
     * @return array<string, array> keyed by ContactID
     */
    public function contacts(array $ids): array
    {
        $found = [];
        foreach (array_chunk(array_values(array_unique(array_filter($ids))), self::CONTACTS_PER_CALL) as $chunk) {
            foreach ($this->get('/Contacts', ['IDs' => implode(',', $chunk)])['Contacts'] ?? [] as $contact) {
                if (! empty($contact['ContactID'])) {
                    $found[$contact['ContactID']] = $contact;
                }
            }
        }

        return $found;
    }

    /**
     * Xero's JSON dates look like "/Date(1573755038314+0000)/".
     */
    public static function parseDate(?string $value): ?Carbon
    {
        if ($value === null || ! preg_match('#/Date\((-?\d+)([+-]\d{4})?\)/#', $value, $m)) {
            return null;
        }

        return Carbon::createFromTimestampMs((int) $m[1], 'UTC');
    }

    private function send(string $path, array $query, array $headers): Response
    {
        try {
            return Http::withToken($this->oauth->accessToken())
                ->withHeaders(['xero-tenant-id' => $this->oauth->tenantId()] + $headers)
                ->acceptJson()
                ->timeout(60)
                ->get(rtrim((string) config('freegle.xero.api_url'), '/') . $path, $query);
        } catch (ConnectionException $e) {
            throw new XeroException("Could not reach Xero for {$path}: " . $e->getMessage(), 0, $e);
        }
    }

    /**
     * How many seconds Xero asks us to wait, or null when it did not refuse for
     * calling too often or wants longer than this run should wait.
     */
    private function rateLimitWait(Response $response): ?int
    {
        if ($response->status() !== 429) {
            return null;
        }

        $asked = $response->header('Retry-After');
        $seconds = is_numeric($asked) ? max(1, (int) $asked) : 5;

        return $seconds <= self::RATE_LIMIT_MAX_WAIT_SECONDS ? $seconds : null;
    }

    private function get(string $path, array $query, array $headers = []): array
    {
        $response = $this->send($path, $query, $headers);
        for ($attempt = 1; $attempt < self::RATE_LIMIT_ATTEMPTS && ($wait = $this->rateLimitWait($response)) !== null; $attempt++) {
            Sleep::for($wait)->seconds();
            $response = $this->send($path, $query, $headers);
        }

        // 304: nothing changed since If-Modified-Since.
        if ($response->status() === 304) {
            return [];
        }

        if ($response->status() === 401 || $response->status() === 403) {
            throw new XeroAuthException("Xero refused {$path} (HTTP {$response->status()}). The approval may lack a scope or have been withdrawn; run php artisan xero:connect --status.");
        }

        if (! $response->successful()) {
            throw new XeroException("Xero returned HTTP {$response->status()} for {$path}: " . Str::limit($response->body(), 200));
        }

        $json = $response->json();
        if (! is_array($json)) {
            throw new XeroException("Xero returned something other than JSON for {$path}");
        }

        return $json;
    }
}
