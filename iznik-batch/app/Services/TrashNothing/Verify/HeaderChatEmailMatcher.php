<?php

namespace App\Services\TrashNothing\Verify;

use App\Services\TrashNothing\Ingestion\TnChatMessage;

/**
 * Joins TN's chat emails to the records of TN's chat-messages feed for the same messages, for the
 * parity check and the coverage check (plans/2026-11-12-tn-api-chat-ingestion.md, 5.2). TN's chat
 * mail carries the feed's tn_chat_message_id in its X-Trash-Nothing-Message-ID header, so an email
 * and a record are the same message when the ids are equal. Nothing else is compared, so it holds
 * when TN withholds the subject and text.
 */
final class HeaderChatEmailMatcher
{
    /**
     * @param  array<string, array>  $emails  ChatEmailInventory entries, keyed by the email's own id
     * @param  list<TnChatMessage>  $records
     * @return array<string, TnChatMessage>  Each email that has a record, with it
     */
    public function pair(array $emails, array $records): array
    {
        $byId = [];
        foreach ($records as $record) {
            $byId[$record->id] = $record;
        }

        $pairs = [];
        foreach ($emails as $key => $email) {
            $id = (string) $email['tn_chat_message_id'];
            if (isset($byId[$id])) {
                $pairs[(string) $key] = $byId[$id];
                // A record pairs with one email only.
                unset($byId[$id]);
            }
        }

        return $pairs;
    }
}
