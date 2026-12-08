<?php

namespace App\Services\TrashNothing\Verify;

use App\Services\TrashNothing\Ingestion\TnChatMessage;

/**
 * The join for TN's chat mail from before it carried the feed's id (plan 5.2), and the fallback
 * HeaderChatEmailMatcher uses for it: an email and a record are the same message when they have
 * the same subject, the same sender by TN user id where the email names one, and the same address
 * where the record gives one, and were sent within MAX_GAP_SECONDS of each other. Every reply in a
 * chat repeats its subject, so where several fit, the nearest in time wins, and an email whose
 * nearest candidates are equally near is left unpaired rather than guessed.
 *
 * A testing aid, not the key for the cutover gate: two replies with the same subject from the same
 * member to the same address a few seconds apart can still be swapped.
 */
final class SubjectChatEmailMatcher implements ChatEmailMatcher
{
    /** TN's date for a message and our arrival time for its email are seconds apart; Q3's ids say minutes at most. */
    public const MAX_GAP_SECONDS = 600;

    public function pair(array $emails, array $records): array
    {
        $bySubject = [];
        foreach ($records as $i => $record) {
            $bySubject[self::subject($record->subject)][] = $i;
        }

        // Every fitting (email, record) pair, nearest first, and each email's own.
        $candidates = [];
        $perEmail = [];
        foreach ($emails as $key => $email) {
            $key = (string) $key;
            foreach ($bySubject[self::subject($email['subject'] ?? null)] ?? [] as $i) {
                $gap = $this->gap($email, $records[$i]);
                if ($gap !== null) {
                    $candidates[] = [$gap, $key, $i];
                    $perEmail[$key][] = [$gap, $i];
                }
            }
        }
        usort($candidates, fn ($a, $b) => $a[0] <=> $b[0] ?: strcmp($a[1], $b[1]) ?: $a[2] <=> $b[2]);

        $pairs = [];
        $taken = [];
        $ambiguous = [];
        foreach ($candidates as [$gap, $key, $i]) {
            if (isset($pairs[$key]) || isset($ambiguous[$key]) || isset($taken[$i])) {
                continue;
            }

            // Another record free for this email at the same distance: not guessed.
            foreach ($perEmail[$key] as [$otherGap, $otherI]) {
                if ($otherGap === $gap && $otherI !== $i && !isset($taken[$otherI])) {
                    $ambiguous[$key] = true;
                    continue 2;
                }
            }

            $pairs[$key] = $records[$i];
            $taken[$i] = true;
        }

        return ['pairs' => $pairs, 'ambiguous' => array_keys($ambiguous)];
    }

    /** Seconds between the two when they fit, else null. The subjects already agree. */
    private function gap(array $email, TnChatMessage $record): ?int
    {
        $tnUserId = $email['tn_user_id'] ?? null;
        if ($tnUserId !== null && $record->tnUserId !== (int) $tnUserId) {
            return null;
        }

        if ($record->toEmail !== null && strtolower(trim($record->toEmail)) !== strtolower(trim((string) ($email['envelope_to'] ?? '')))) {
            return null;
        }

        if ($record->date === null) {
            return null;
        }
        $gap = abs(strtotime($record->date . (str_ends_with($record->date, 'Z') ? '' : 'Z')) - strtotime((string) $email['timestamp']));

        return $gap <= self::MAX_GAP_SECONDS ? $gap : null;
    }

    private static function subject(?string $subject): string
    {
        return trim((string) preg_replace('/\s+/u', ' ', (string) $subject));
    }
}
