<?php

namespace App\Services\Promise;

class DatasetExtractor
{
    private PiiNormaliser $normaliser;

    public function __construct()
    {
        $this->normaliser = new PiiNormaliser();
    }

    /**
     * Extract windowed training rows from a room's messages.
     *
     * @param int $roomId The chat_rooms.id
     * @param string $postType 'Offer' or 'Wanted'
     * @param array $messages Array of ['type'=>..., 'role'=>'GIVER'|'TAKER', 'text'=>...]
     * @param array $opts Options: window (default 8), tolerance (default 1), negativesPerRoom (default null)
     * @return array Array of rows with keys: room_id, post_type, end_turn, promise_turn, label, span
     */
    public function extractRoom(
        int $roomId,
        string $postType,
        array $messages,
        array $opts = []
    ): array {
        $window = $opts['window'] ?? 8;
        $tolerance = $opts['tolerance'] ?? 1;
        $negativesPerRoom = $opts['negativesPerRoom'] ?? null;

        if ($negativesPerRoom !== null && $negativesPerRoom < 1) {
            throw new \InvalidArgumentException('negativesPerRoom must be at least 1 when given');
        }

        $eventTypes = ['Promised', 'Address', 'Reneged', 'Completed', 'System', 'Nudge', 'Reminder', 'Schedule', 'ModMail'];
        $realTextTypes = ['Default', 'Interested', 'Image'];

        // Filter to real-text turns and normalize text
        $realTextTurns = [];
        foreach ($messages as $msg) {
            if (!in_array($msg['type'], $realTextTypes, true)) {
                continue;
            }

            $normalizedText = $this->normaliser->normalise($msg['text']);
            if (trim($normalizedText) === '') {
                continue;
            }

            $realTextTurns[] = [
                'role' => $msg['role'],
                'text' => $normalizedText,
            ];
        }

        // Find promise_turn: index of the last real-text turn before the Promised event
        $promiseTurn = -1;
        $realTextIndex = 0;
        foreach ($messages as $msg) {
            if (in_array($msg['type'], $eventTypes, true)) {
                if ($msg['type'] === 'Promised') {
                    // A promise before anyone wrote anything has no turn to point at. -1 means "no
                    // promise", so the rows would be labelled 0 although all of them follow one.
                    if ($realTextIndex === 0) {
                        return [];
                    }

                    // Promise occurred after realTextIndex-1 (the last turn we processed)
                    $promiseTurn = $realTextIndex - 1;
                    break;
                }
            } elseif (in_array($msg['type'], $realTextTypes, true)) {
                $normalizedText = $this->normaliser->normalise($msg['text']);
                if (trim($normalizedText) !== '') {
                    $realTextIndex++;
                }
            }
        }

        // Generate rows for each real-text turn
        $rows = [];
        $lastJ = count($realTextTurns) - 1;
        foreach (array_keys($realTextTurns) as $j) {
            // Build span: last <= window turns up to and including j
            $spanStart = max(0, $j - $window + 1);
            $spanTurns = array_slice($realTextTurns, $spanStart, $j - $spanStart + 1);
            $spanParts = [];
            foreach ($spanTurns as $turn) {
                $spanParts[] = "[{$turn['role']}] {$turn['text']}";
            }
            $span = implode(' ', $spanParts);

            // Determine label
            $label = 0;
            if ($promiseTurn >= 0 && $j >= $promiseTurn) {
                $label = 1;
            }

            // Drop if within tolerance of promise_turn, with two exceptions:
            //   1. Never drop j=0 (always keep the first real-text turn).
            //   2. Never drop the last turn unless it IS the promise turn.
            if ($promiseTurn >= 0 && abs($j - $promiseTurn) <= $tolerance) {
                if ($j !== 0 && !($j === $lastJ && $j !== $promiseTurn)) {
                    continue;
                }
            }

            $rows[] = [
                'room_id' => $roomId,
                'post_type' => $postType,
                'end_turn' => $j,
                'promise_turn' => $promiseTurn,
                'label' => $label,
                'span' => $span,
            ];
        }

        // Apply negativesPerRoom cap
        if ($negativesPerRoom !== null) {
            $positives = array_filter($rows, fn($r) => $r['label'] === 1);
            $negatives = array_filter($rows, fn($r) => $r['label'] === 0);

            // Keep all positives
            $kept = $positives;

            // Cap negatives. With a promise, keep the ones nearest it (the hard cases);
            // with none, sample evenly across the room.
            $negatives = array_values($negatives);
            if (count($negatives) > $negativesPerRoom) {
                if ($promiseTurn >= 0) {
                    $negatives = array_slice($negatives, -$negativesPerRoom);
                } else {
                    $total = count($negatives);
                    $picked = [];
                    for ($k = 0; $k < $negativesPerRoom; $k++) {
                        $picked[] = $negatives[intdiv($k * $total, $negativesPerRoom)];
                    }
                    $negatives = $picked;
                }
            }

            $rows = array_merge($kept, $negatives);
            usort($rows, fn($a, $b) => $a['end_turn'] <=> $b['end_turn']);
        }

        return array_reverse($rows);
    }
}
