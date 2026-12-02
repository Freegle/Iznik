<?php

namespace App\Services\TrashNothing\Verify;

use App\Services\TrashNothing\Ingestion\TnChatMessage;

/**
 * Joins TN's chat emails to the records of TN's chat-messages feed for the same messages, for the
 * parity check and the coverage check. Section 5.2 of plans/2026-11-12-tn-api-chat-ingestion.md:
 * nothing on TN's mail carries the feed's id yet, and what TN will add is still to be agreed. Each
 * way of joining is one of these, so the exact key can replace the subject match when it comes.
 */
interface ChatEmailMatcher
{
    /**
     * @param  array<string, array>  $emails  ChatEmailInventory entries, keyed by the email's own id
     * @param  list<TnChatMessage>  $records
     * @return array{pairs: array<string, TnChatMessage>, ambiguous: list<string>}  Each email paired
     *                                                                              with its record, and
     *                                                                              the emails left unpaired
     *                                                                              because more than one
     *                                                                              record fitted equally
     */
    public function pair(array $emails, array $records): array;
}
