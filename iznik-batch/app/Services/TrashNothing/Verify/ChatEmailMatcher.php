<?php

namespace App\Services\TrashNothing\Verify;

use App\Services\TrashNothing\Ingestion\TnChatMessage;

/**
 * Joins TN's chat emails to the records of TN's chat-messages feed for the same messages, for the
 * parity check and the coverage check. Section 5.2 of plans/2026-11-12-tn-api-chat-ingestion.md.
 * HeaderChatEmailMatcher joins on the feed's id, which TN's mail carries from December 2026, and
 * SubjectChatEmailMatcher on subject, sender and time, for mail from before.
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
