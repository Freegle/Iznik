<?php

namespace App\Services\Merge;

/**
 * The keys in merge offer links. Each account of an offer gets its own key, so the link alone says
 * which account is answering. The batch has a key of its own for finishing an offer after the
 * week. A key is the first 32 hex characters of HMAC-SHA256, keyed with merges.uid, of
 * "<offer id>:<account id>" or "<offer id>:complete". The Go API (merge.LinkKey) checks them.
 *
 * merges.uid itself is never sent out.
 */
final class MergeOfferKeys
{
    public static function key(string $secret, int $offerId, string $who): string
    {
        return substr(hash_hmac('sha256', $offerId . ':' . $who, $secret), 0, 32);
    }

    public static function forAccount(string $secret, int $offerId, int $userId): string
    {
        return self::key($secret, $offerId, (string) $userId);
    }

    public static function forBatch(string $secret, int $offerId): string
    {
        return self::key($secret, $offerId, 'complete');
    }

    /**
     * The /merge page link for one account of an offer.
     */
    public static function link(int $offerId, string $secret, int $userId): string
    {
        return config('freegle.sites.user') . '/merge?id=' . $offerId . '&uid=' . self::forAccount($secret, $offerId, $userId);
    }
}
