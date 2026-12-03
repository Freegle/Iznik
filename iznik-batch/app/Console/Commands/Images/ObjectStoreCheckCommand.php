<?php

namespace App\Console\Commands\Images;

use App\Services\ImageStore\ObjectStore;
use App\Services\ImageStore\ObjectStoreUnavailable;
use Illuminate\Console\Command;
use Illuminate\Http\Client\ConnectionException;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Sleep;
use Symfony\Component\Console\Attribute\AsCommand;
use App\Console\Concerns\OnCronJobsTab;

/**
 * Prove the object store works the way the edge relies on it: we can write,
 * the store reports the right length, and an ANONYMOUS reader can fetch the
 * object at IMAGE_STORE_PUBLIC_URL.
 *
 * The last part is the one that matters. frontend-nginx asks the bucket for
 * every image the spool no longer holds. A bucket that is not public answers
 * 401 or 403, which nginx passes straight back, and every image the spool
 * no longer holds breaks with nothing anywhere naming the cause. Run this
 * after any change to the bucket or its keys. The schedule runs it every ten minutes with --report while the store
 * is enabled, so a bucket that goes dark (2026-09-28: public read and the key
 * both revoked at once, provider side) raises a Sentry error within minutes
 * instead of being found on a status question an hour later.
 */
#[AsCommand(name: 'images:object-store-check')]
class ObjectStoreCheckCommand extends Command
{
    use OnCronJobsTab;

    const CRON_TAB_NAME = 'Image Store Probe';

    const CRON_TAB_CATEGORY = 'Monitoring';

    protected $signature = 'images:object-store-check
                            {--report : Report a failure to Sentry as well as printing it (used by the schedule)}';

    protected $description = 'Write, read back anonymously and delete a probe object in the image store';

    public function handle(): int
    {
        $failure = $this->check();

        if ($failure !== null && $this->connectionFailed) {
            // One connection reset from the store is a blip, not a dark bucket (2026-11-26).
            // Only the connection itself is tried again: a refusal (401, 403), wrong bytes or
            // missing configuration is reported the first time, even if it comes and goes.
            $this->warn("First try failed, trying once more: {$failure}");
            Sleep::sleep(5);
            $failure = $this->check();
        }

        if ($failure === null) {
            return Command::SUCCESS;
        }

        $this->error($failure);

        if ($this->option('report')) {
            report(new ObjectStoreUnavailable('images:object-store-check failed: ' . $failure));
        }

        return Command::FAILURE;
    }

    /** Whether the last check() failed because the connection did, rather than on an answer. */
    private bool $connectionFailed = false;

    /** The reason the check failed, or null when it passed. */
    private function check(): ?string
    {
        $this->connectionFailed = false;
        // Built here rather than injected: the container would hand ObjectStore
        // the DEFAULT disk, and the check would pass against local storage.
        $store = new ObjectStore();
        $key = 'probe-' . bin2hex(random_bytes(8));
        $url = $store->publicUrl($key);

        if ($url === null) {
            return 'IMAGE_STORE_PUBLIC_URL is not set, so nginx would have nowhere to read from.';
        }

        $body = 'freegle image store probe ' . now()->toIso8601String();

        try {
            $store->put($key, $body, 'text/plain');
        } catch (\Throwable $e) {
            $this->connectionFailed = self::isConnectionFailure($e);

            return "Could not write {$key}: " . $e->getMessage();
        }

        try {
            $size = $store->sizeOf($key);
            if ($size !== strlen($body)) {
                return "The store reports {$key} as " . var_export($size, true) . ' bytes, expected ' . strlen($body) . '.';
            }

            $response = Http::timeout(15)->get($url);

            if (! $response->ok()) {
                return "Anonymous GET {$url} returned HTTP {$response->status()}. The bucket is not publicly readable; do not enable the store until it is.";
            }

            if ($response->body() !== $body) {
                return "Anonymous GET {$url} returned different bytes from what was written.";
            }
        } catch (\Throwable $e) {
            $this->connectionFailed = self::isConnectionFailure($e);

            return 'Check failed: ' . $e->getMessage();
        } finally {
            try {
                $store->delete($key);
            } catch (\Throwable $e) {
                $this->warn("Could not delete the probe {$key}: " . $e->getMessage());
            }
        }

        $this->info("OK: wrote {$key}, the store reports its length, an anonymous GET at {$url} returned it, and it is deleted.");

        return null;
    }

    /**
     * A failure of the connection rather than an answer: a reset, a timeout, a refused connection. The HTTP
     * client raises ConnectionException; the S3 client carries the same cURL error in its message.
     */
    private static function isConnectionFailure(\Throwable $e): bool
    {
        for ($t = $e; $t !== null; $t = $t->getPrevious()) {
            if ($t instanceof ConnectionException || str_contains($t->getMessage(), 'cURL error')) {
                return true;
            }
        }

        return false;
    }
}
