<?php

namespace App\Console\Commands\Merge;

use App\Console\Concerns\OnCronJobsTab;
use App\Services\Merge\MergeOfferKeys;
use Illuminate\Console\Command;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Http;
use Symfony\Component\Console\Attribute\AsCommand;

/**
 * Finishes merge offers that one account said yes to a week ago or more, and that nobody has
 * turned down. For each, it asks the Go API to complete the offer (POST /merge, action Complete,
 * with the batch's key for the offer), so the merge is the API's own MergeUsersTx merge and the
 * API checks every condition again against the database's clock.
 *
 * - A failed call (no answer, or a 5xx) is left as it is and tried again next hour.
 * - Only the API closes an offer. When the accounts can no longer be merged it sets
 *   merges.rejected and refuses, so the offer drops out of the list and is not tried every hour
 *   for ever. A 409 means the offer changed (answered, or not yet due), so it drops out of the
 *   list by itself or comes back when it is due.
 * - Any other refusal (for example a request the API could not read) leaves the offer open and
 *   counts as a failure, so it is tried again next hour and the run is marked failed.
 *
 * --dry-run lists how many are due and calls nothing.
 */
#[AsCommand(name: 'merges:complete-agreed')]
class CompleteAgreedMergesCommand extends Command
{
    use OnCronJobsTab;

    const CRON_TAB_NAME = 'Finish Merge Offers';

    const CRON_TAB_CATEGORY = 'User Management';

    protected $signature = 'merges:complete-agreed
                            {--dry-run : Count the offers that are due and change nothing}
                            {--limit=200 : Handle at most this many offers in one run}';

    protected $description = 'Combine accounts a week after one said yes to a merge offer, unless somebody said no';

    public function handle(): int
    {
        $dryRun = (bool) $this->option('dry-run');
        $url = rtrim((string) config('freegle.api.v2_url'), '/') . '/merge';

        if ($dryRun) {
            $this->info('DRY RUN - nothing is changed');
        }

        $due = DB::table('merges')
            ->whereNotNull('agreed')
            ->whereNotNull('keepuser')
            ->whereNull('accepted')
            ->whereNull('rejected')
            ->whereRaw('agreed <= NOW() - INTERVAL 7 DAY')
            ->orderBy('id')
            ->limit(max(1, (int) $this->option('limit')))
            ->get(['id', 'uid']);

        $counts = ['due' => $due->count(), 'merged' => 0, 'refused' => 0, 'failed' => 0];

        if (!$dryRun) {
            foreach ($due as $offer) {
                $counts[$this->completeOffer($url, (int) $offer->id, (string) $offer->uid)]++;
            }
        }

        $this->info(sprintf(
            'Offers due: %d, merged: %d, refused: %d, failed: %d',
            $counts['due'],
            $counts['merged'],
            $counts['refused'],
            $counts['failed']
        ));

        return $counts['failed'] > 0 ? self::FAILURE : self::SUCCESS;
    }

    private function completeOffer(string $url, int $id, string $uid): string
    {
        try {
            $response = Http::asJson()->timeout(120)->post($url, [
                'id' => $id,
                'uid' => MergeOfferKeys::forBatch($uid, $id),
                'action' => 'Complete',
            ]);
        } catch (\Throwable $e) {
            $this->error("Offer {$id}: could not reach the API: " . $e->getMessage());

            return 'failed';
        }

        if ($response->successful()) {
            $this->line("Offer {$id}: merged");

            return 'merged';
        }

        $message = substr(trim((string) ($response->json('message') ?? $response->body())), 0, 200);

        if (!$response->clientError()) {
            $this->error("Offer {$id}: the API failed ({$response->status()}): {$message}");

            return 'failed';
        }

        $closed = DB::table('merges')->where('id', $id)
            ->where(fn ($q) => $q->whereNotNull('accepted')->orWhereNotNull('rejected'))
            ->exists();

        if (!$closed && $response->status() !== 409) {
            $this->error("Offer {$id}: the API refused ({$response->status()}) and left it open: {$message}");

            return 'failed';
        }

        $this->warn("Offer {$id}: refused ({$response->status()}): {$message}");

        return 'refused';
    }
}
