<?php

namespace App\Services\TrashNothing\Sync;

/**
 * One throttle in front of every Trash Nothing API request, shared by every process on the host.
 *
 * TN rate-limits per API KEY, not per endpoint. A single `tn:sync` run reads /ratings,
 * /user-changes, /posts/all and /chat-messages with the same key, one after another, and other
 * processes use the key too: `tn:chat-parity-check` and `tn:verify-chat-coverage` read the chat
 * feed hourly, and TnUserProvisioner looks members up wherever it runs. A throttle owned by one
 * syncer, or by one process, paces only its own requests, so two of them overlapping can go past
 * the key's budget and leave the posts sync, the part that matters most, taking 429s.
 *
 * So the time of the last request lives in a file, read and written under flock(). A caller
 * holds the lock while it waits out the interval, which queues the others behind it. Every
 * process that uses the key runs on batch-prod, so one host's file is enough. If the file cannot
 * be opened, the limiter falls back to spacing this process's own requests.
 *
 * A 429 puts every caller on hold: backOff() stores a time before which await() answers false
 * instead of waiting, and the caller treats the request as failed, as it would the 429 itself.
 * The hold is in the same file, so a 429 seen by one process stops the others too. It covers
 * both of TN's keys, partner and public, as the spacing does: holding back the other key for a
 * minute costs little, and nothing says what TN's limits share.
 *
 * Also registered as a container singleton (see AppServiceProvider), which keeps the fallback
 * shared by every syncer in a run.
 */
class TrashNothingRateLimiter
{
    /** TN allows 2 requests/second; a 750ms floor keeps us comfortably inside it. */
    public const DEFAULT_MIN_REQUEST_INTERVAL_US = 750_000;

    /** How long a 429 with no usable Retry-After holds every request back. */
    public const DEFAULT_BACK_OFF_SECONDS = 60;

    /** The longest hold a Retry-After can ask for, so a bad header cannot stop the sync for good. */
    public const DEFAULT_MAX_BACK_OFF_SECONDS = 600;

    private float $lastRequestTime = 0.0;

    private float $notBefore = 0.0;

    private int $minIntervalUs;

    private string $stateFile;

    public function __construct(?int $minIntervalUs = null, ?string $stateFile = null)
    {
        $this->minIntervalUs = $minIntervalUs ?? (int) config(
            'freegle.trashnothing.min_request_interval_us',
            self::DEFAULT_MIN_REQUEST_INTERVAL_US,
        );
        $this->stateFile = $stateFile ?? storage_path('framework/tn-api-rate-limit');
    }

    /**
     * Block until enough time has passed since the previous request from any process, then
     * record this one as the new reference point.
     *
     * @return bool false while TN has asked us to back off: send nothing, and treat the request
     *              as failed. Nothing is recorded, so the hold is not extended.
     */
    public function await(): bool
    {
        if ($this->minIntervalUs <= 0) {
            if (microtime(true) < $this->notBefore) {
                return false;
            }
            $this->lastRequestTime = microtime(true);

            return true;
        }

        return $this->underLock(function (float $last, float $notBefore): ?array {
            if (microtime(true) < $notBefore) {
                return null;
            }

            $this->waitSince($last);
            $this->lastRequestTime = microtime(true);

            return [$this->lastRequestTime, $notBefore];
        });
    }

    /**
     * Hold every request back after a 429. Any other status is ignored, so a caller can pass
     * every response's status here.
     *
     * @param string|null $retryAfter the Retry-After header: seconds, or an HTTP date
     */
    public function noteStatus(int $status, ?string $retryAfter = null): void
    {
        if ($status !== 429) {
            return;
        }

        $this->backOff($this->secondsToWait($retryAfter));
    }

    /**
     * When the hold ends, as a Unix time, or null if there is none.
     */
    public function holdUntil(): ?float
    {
        $notBefore = $this->notBefore;

        if ($this->minIntervalUs > 0) {
            $this->underLock(function (float $last, float $stored) use (&$notBefore): ?array {
                $notBefore = max($notBefore, $stored);

                return null;
            });
        }

        return $notBefore > microtime(true) ? $notBefore : null;
    }

    private function backOff(int $seconds): void
    {
        $until = microtime(true) + $seconds;
        $this->notBefore = max($this->notBefore, $until);

        if ($this->minIntervalUs <= 0) {
            return;
        }

        $this->underLock(fn (float $last, float $notBefore): array => [$last, max($notBefore, $until)]);
    }

    private function secondsToWait(?string $retryAfter): int
    {
        $max = (int) config('freegle.trashnothing.max_back_off_seconds', self::DEFAULT_MAX_BACK_OFF_SECONDS);
        $default = (int) config('freegle.trashnothing.back_off_seconds', self::DEFAULT_BACK_OFF_SECONDS);

        $value = trim((string) $retryAfter);
        if ($value === '') {
            $seconds = $default;
        } elseif (ctype_digit($value)) {
            $seconds = (int) $value;
        } else {
            $at = strtotime($value);
            $seconds = $at === false ? $default : $at - time();
        }

        return max(1, min($seconds, $max));
    }

    /**
     * Run $step with the stored last-request time and hold, under the file's lock. $step returns
     * the pair to store, or null to store nothing. The answer is whether it stored anything.
     * Without the file, the same runs on this process's own values.
     *
     * @param callable(float, float): ?array{float, float} $step
     */
    private function underLock(callable $step): bool
    {
        $fp = @fopen($this->stateFile, 'c+');
        if ($fp === false || !flock($fp, LOCK_EX)) {
            if ($fp !== false) {
                fclose($fp);
            }

            return $this->apply($step($this->lastRequestTime, $this->notBefore));
        }

        try {
            $parts = preg_split('/\s+/', trim((string) stream_get_contents($fp)));
            $last = max((float) ($parts[0] ?? 0), $this->lastRequestTime);
            // The cap is applied when a hold is written, but the file outlives this process: a
            // clock that stepped back, or a bad value, must not hold every TN call on the host
            // past the longest hold this limiter would ever set.
            $longest = microtime(true) + (int) config('freegle.trashnothing.max_back_off_seconds', self::DEFAULT_MAX_BACK_OFF_SECONDS);
            $notBefore = min(max((float) ($parts[1] ?? 0), $this->notBefore), $longest);

            $next = $step($last, $notBefore);
            if ($next !== null) {
                ftruncate($fp, 0);
                rewind($fp);
                fwrite($fp, sprintf('%.6F %.6F', $next[0], $next[1]));
                fflush($fp);
            }

            return $this->apply($next);
        } finally {
            flock($fp, LOCK_UN);
            fclose($fp);
        }
    }

    private function apply(?array $next): bool
    {
        if ($next === null) {
            return false;
        }

        [$this->lastRequestTime, $this->notBefore] = $next;

        return true;
    }

    private function waitSince(float $last): void
    {
        $waitUs = $this->minIntervalUs - (int) ((microtime(true) - $last) * 1_000_000);

        // A stored time in the future (a clock stepped back) never makes a caller wait more than
        // one interval.
        if ($waitUs > 0) {
            usleep(min($waitUs, $this->minIntervalUs));
        }
    }

    /**
     * Strips the key from anything about to be logged: api_key= on the posts API,
     * key= on the /fd/api feeds. Guzzle quotes the full request URL in its exception
     * message, so without this a failed call writes the key into the batch log and Loki.
     */
    public static function redactApiKey(string $text): string
    {
        return preg_replace('/(\b(?:api_)?key=)[^&\s`\'"]+/', '$1<redacted>', $text) ?? $text;
    }
}
