<?php

namespace App\Services\TrashNothing\Ingestion;

use Illuminate\Support\Facades\Cache;

/**
 * Why TN chat ingestion skipped a feed record, remembered so that tn:verify-chat-coverage can
 * show the reason beside each record it reports.
 *
 * Ingestion decided about each of these records, so no chat message is made for it. A failure to
 * ask TN who the sender is leaves no note: nothing was decided, and the record stays a miss.
 *
 * It is a cache entry rather than a table. It only has to outlive the verifier's view of the
 * record, and losing it (a cache flush) costs nothing worse than the record being reported as a
 * miss again.
 */
class DeliberateSkips
{
    private const KEY_PREFIX = 'tn-ingest:deliberate-skip:';

    /**
     * The verifier can look no further back than the incoming mail archive is kept (48 hours,
     * mail:cleanup-archive), so a skip is kept for longer than that.
     */
    public const TTL_DAYS = 3;

    public static function record(string $key, string $reason): void
    {
        Cache::put(self::KEY_PREFIX . $key, $reason, now()->addDays(self::TTL_DAYS));
    }

    /**
     * Why ingestion skipped this record, or null if it left no note.
     */
    public static function reasonFor(string $key): ?string
    {
        $reason = Cache::get(self::KEY_PREFIX . $key);

        return is_string($reason) && $reason !== '' ? $reason : null;
    }
}
