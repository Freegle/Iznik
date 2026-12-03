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
 * Also registered as a container singleton (see AppServiceProvider), which keeps the fallback
 * shared by every syncer in a run.
 */
class TrashNothingRateLimiter
{
    /** TN allows 2 requests/second; a 750ms floor keeps us comfortably inside it. */
    public const DEFAULT_MIN_REQUEST_INTERVAL_US = 750_000;

    private float $lastRequestTime = 0.0;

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
     */
    public function await(): void
    {
        if ($this->minIntervalUs <= 0) {
            $this->lastRequestTime = microtime(true);

            return;
        }

        $fp = @fopen($this->stateFile, 'c+');
        if ($fp === false || !flock($fp, LOCK_EX)) {
            if ($fp !== false) {
                fclose($fp);
            }
            $this->waitSince($this->lastRequestTime);
            $this->lastRequestTime = microtime(true);

            return;
        }

        try {
            $stored = (float) stream_get_contents($fp);
            $this->waitSince(max($stored, $this->lastRequestTime));
            $this->lastRequestTime = microtime(true);

            ftruncate($fp, 0);
            rewind($fp);
            fwrite($fp, sprintf('%.6F', $this->lastRequestTime));
            fflush($fp);
        } finally {
            flock($fp, LOCK_UN);
            fclose($fp);
        }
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
}
