<?php

namespace App\Services\Merge;

use Illuminate\Support\Facades\DB;

/**
 * The keys in merge offer links. Each account of an offer gets its own key, so the link alone says
 * which account is answering. The batch has a key of its own for finishing an offer after the
 * week. A key is the first 32 hex characters of HMAC-SHA256, keyed with the offer's secret
 * (merges.secret), of "<offer id>:<account id>" or "<offer id>:complete". The Go API
 * (merge.LinkKey) checks them.
 *
 * The secret never leaves the server: anybody who had it could answer for both accounts. An older
 * offer has none until it first needs one. Its emails carried merges.uid, the same for both
 * accounts, so nothing is made from that.
 */
final class MergeOfferKeys
{
    public static function key(string $secret, int $offerId, string $who): string
    {
        return substr(hash_hmac('sha256', $offerId . ':' . $who, $secret), 0, 32);
    }

    public static function forAccount(int $offerId, int $userId): string
    {
        return self::key(self::secret($offerId), $offerId, (string) $userId);
    }

    public static function forBatch(int $offerId): string
    {
        return self::key(self::secret($offerId), $offerId, 'complete');
    }

    /**
     * The /merge page link for one account of an offer.
     */
    public static function link(int $offerId, int $userId): string
    {
        return config('freegle.sites.user') . '/merge?id=' . $offerId . '&uid=' . self::forAccount($offerId, $userId);
    }

    private static function secret(int $offerId): string
    {
        // From the write node, because the row may have been written a moment ago.
        $stored = fn () => DB::table('merges')->useWritePdo()->where('id', $offerId)->value('secret');
        $secret = $stored();

        if (!$secret) {
            DB::table('merges')->where('id', $offerId)->whereNull('secret')->update(['secret' => bin2hex(random_bytes(16))]);
            $secret = $stored();
        }

        if (!$secret) {
            throw new \RuntimeException("Merge offer {$offerId} does not exist");
        }

        return $secret;
    }
}
