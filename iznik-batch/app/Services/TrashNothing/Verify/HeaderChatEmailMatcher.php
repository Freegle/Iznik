<?php

namespace App\Services\TrashNothing\Verify;

/**
 * The exact join (plan 5.2): TN's chat mail carries the feed's tn_chat_message_id in its
 * X-Trash-Nothing-Message-ID header, so an email and a record are the same message when the ids
 * are equal. Nothing else is compared, so it holds when TN withholds the subject and text.
 *
 * Mail from before TN added the header has no id, and is left to the subject match over the
 * records no header claimed.
 */
final class HeaderChatEmailMatcher implements ChatEmailMatcher
{
    public function __construct(private readonly ChatEmailMatcher $fallback = new SubjectChatEmailMatcher) {}

    public function pair(array $emails, array $records): array
    {
        $byId = [];
        foreach ($records as $i => $record) {
            $byId[$record->id] = $i;
        }

        $pairs = [];
        $taken = [];
        $unkeyed = [];
        foreach ($emails as $key => $email) {
            $id = $email['tn_chat_message_id'] ?? null;
            if ($id === null) {
                $unkeyed[$key] = $email;
                continue;
            }

            // An id the feed does not have is an email with no record: not guessed at by subject.
            $i = $byId[(string) $id] ?? null;
            if ($i !== null && !isset($taken[$i])) {
                $pairs[(string) $key] = $records[$i];
                $taken[$i] = true;
            }
        }

        if ($unkeyed === []) {
            return ['pairs' => $pairs, 'ambiguous' => []];
        }

        $rest = array_values(array_diff_key($records, $taken));
        $fallback = $this->fallback->pair($unkeyed, $rest);

        return ['pairs' => $pairs + $fallback['pairs'], 'ambiguous' => $fallback['ambiguous']];
    }
}
