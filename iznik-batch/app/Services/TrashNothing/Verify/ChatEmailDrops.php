<?php

namespace App\Services\TrashNothing\Verify;

use App\Services\LokiService;
use App\Services\Mail\Incoming\RoutingResult;
use App\Services\TrashNothing\Ingestion\TnChatAddress;
use Carbon\Carbon;
use Carbon\CarbonImmutable;

/**
 * How many TN members' chat emails the email path dropped in a window, by routing_reason, read
 * from its routed Loki entries. The database side of tn:chat-parity-check needs this because a
 * dropped mail leaves no row behind (plans/2026-11-12-tn-api-chat-ingestion.md, 5.6).
 *
 * A routed entry is TN chat mail when it came from a TN member's own address (Q13: every TN
 * member's chat mail has it as the envelope-from) to an address the API path would read as a chat
 * kind. The address is read by TnChatAddress, as the API path reads to_email, so both sides count
 * the same mail.
 */
class ChatEmailDrops
{
    /** More lines than this in one window cannot be counted from one query. */
    public const LINE_LIMIT = 5000;

    private const TN_MEMBER_DOMAIN = '@user.trashnothing.com';

    public function __construct(private readonly LokiService $loki) {}

    /**
     * @return array<string, int>|null  Drops per routing_reason, or null when Loki could not be
     *                                  read in full, or holds no routed mail at all in the window
     *                                  (yesterday's has none), which is not the same as no drops.
     */
    public function fromLoki(CarbonImmutable $from, CarbonImmutable $to): ?array
    {
        $routed = 'source="' . LokiService::SOURCE_INCOMING_MAIL . '", type="routed"';
        $logql = '{' . $routed . ', subtype="' . RoutingResult::DROPPED->value . '"} |= "' . self::TN_MEMBER_DOMAIN . '"';

        $lines = $this->loki->queryRange($logql, Carbon::instance($from), Carbon::instance($to), self::LINE_LIMIT);
        if ($lines === null || count($lines) >= self::LINE_LIMIT) {
            return null;
        }
        if ($lines === [] && ! $this->loki->queryRange('{' . $routed . '}', Carbon::instance($from), Carbon::instance($to), 1)) {
            return null;
        }

        $counts = [];
        foreach ($lines as $line) {
            if (self::isTnChatMail($line)) {
                $reason = (string) ($line['routing_reason'] ?? 'unknown');
                $counts[$reason] = ($counts[$reason] ?? 0) + 1;
            }
        }
        ksort($counts);

        return $counts;
    }

    /** Whether a routed entry is a TN member's mail to an address the API path reads as chat. */
    public static function isTnChatMail(array $line): bool
    {
        $from = strtolower(trim((string) ($line['envelope_from'] ?? '')));
        if (!str_ends_with($from, self::TN_MEMBER_DOMAIN)) {
            return false;
        }

        $to = (string) ($line['envelope_to'] ?? '');
        $subject = isset($line['subject']) ? (string) $line['subject'] : null;

        return TnChatAddress::read($to, $subject, null)->kind !== null;
    }
}
