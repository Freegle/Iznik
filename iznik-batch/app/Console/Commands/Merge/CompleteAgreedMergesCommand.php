<?php

namespace App\Console\Commands\Merge;

use App\Console\Concerns\OnCronJobsTab;
use App\Models\BackgroundTask;
use App\Services\Merge\MergeOfferKeys;
use Illuminate\Console\Command;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Http;
use Symfony\Component\Console\Attribute\AsCommand;

/**
 * Finishes merge offers whose other account was asked a week ago or more, and that nobody has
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
 * It also asks again, at most once a day, about an offer whose other account has still not been emailed
 * a day after the yes (merges.asked is empty), because the week cannot start until it has.
 *
 * --dry-run lists how many are due and changes nothing.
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

    protected $description = 'Combine accounts a week after asking the second one about a merge offer, unless somebody said no';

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
            ->where('asked', '<=', DB::raw('NOW() - INTERVAL 7 DAY'))
            ->orderBy('id')
            ->limit(max(1, (int) $this->option('limit')))
            ->pluck('id');

        $counts = ['due' => $due->count(), 'merged' => 0, 'refused' => 0, 'failed' => 0];

        if (!$dryRun) {
            foreach ($due as $id) {
                $counts[$this->completeOffer($url, (int) $id)]++;
            }
        }

        $this->info(sprintf(
            'Offers due: %d, merged: %d, refused: %d, failed: %d, %s: %d',
            $counts['due'],
            $counts['merged'],
            $counts['refused'],
            $counts['failed'],
            $dryRun ? 'to ask again' : 'asked again',
            $this->askAgain($dryRun)
        ));

        return $counts['failed'] > 0 ? self::FAILURE : self::SUCCESS;
    }

    /**
     * Queues the check email again for each offer whose other account should have been emailed by now.
     *
     * @return int how many
     */
    private function askAgain(bool $dryRun): int
    {
        $waiting = DB::table('merges')
            ->whereNull('asked')
            ->whereNull('referred')
            ->whereNull('accepted')
            ->whereNull('rejected')
            ->where('agreed', '<=', DB::raw('NOW() - INTERVAL 1 DAY'))
            ->orderBy('id')
            ->get(['id', 'user1', 'user2', 'agreedby']);
        $asked = 0;

        foreach ($waiting as $offer) {
            // Not twice in a day, and not while one is still waiting to go.
            $recent = DB::table('background_tasks')
                ->where('task_type', BackgroundTask::TASK_EMAIL_MERGE_CHECK)
                ->where('data->merge_id', $offer->id)
                ->where(fn ($q) => $q->where('created_at', '>', DB::raw('NOW() - INTERVAL 1 DAY'))
                    ->orWhere(fn ($waiting) => $waiting->whereNull('processed_at')->whereNull('failed_at')))
                ->exists();

            if ($recent) {
                continue;
            }

            $asked++;

            if (!$dryRun) {
                // As the API does at the first yes: both accounts when it did not say which one it was.
                DB::table('background_tasks')->insert([
                    'task_type' => BackgroundTask::TASK_EMAIL_MERGE_CHECK,
                    'data' => json_encode([
                        'merge_id' => (int) $offer->id,
                        'to' => array_values(array_diff([(int) $offer->user1, (int) $offer->user2], [(int) $offer->agreedby])),
                        'asker' => (int) $offer->agreedby,
                    ]),
                ]);
            }
        }

        return $asked;
    }

    private function completeOffer(string $url, int $id): string
    {
        try {
            $response = Http::asJson()->timeout(120)->post($url, [
                'id' => $id,
                'uid' => MergeOfferKeys::forBatch($id),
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
