<?php

namespace App\Services\Xero;

use Carbon\Carbon;
use Carbon\CarbonInterface;
use Illuminate\Http\Client\ConnectionException;
use Illuminate\Support\Facades\Http;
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

    public function __construct(private readonly XeroOAuth $oauth)
    {
    }

    /**
     * Received money changed since $since, oldest change first within each page.
     *
     * Only reconciled or manually entered transactions are here. A bank feed line
     * becomes a BankTransaction when the treasurer reconciles it in Xero.
     *
     * @return \Generator<array>
     */
    public function receivedBankTransactions(CarbonInterface $since): \Generator
    {
        $page = 1;
        do {
            $batch = $this->get('/BankTransactions', [
                'where' => 'Type=="RECEIVE"',
                'order' => 'UpdatedDateUTC ASC',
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

    private function get(string $path, array $query, array $headers = []): array
    {
        try {
            $response = Http::withToken($this->oauth->accessToken())
                ->withHeaders(['xero-tenant-id' => $this->oauth->tenantId()] + $headers)
                ->acceptJson()
                ->timeout(60)
                ->get(rtrim((string) config('freegle.xero.api_url'), '/') . $path, $query);
        } catch (ConnectionException $e) {
            throw new XeroException("Could not reach Xero for {$path}: " . $e->getMessage(), 0, $e);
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
