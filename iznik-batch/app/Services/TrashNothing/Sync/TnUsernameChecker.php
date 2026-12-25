<?php

namespace App\Services\TrashNothing\Sync;

use App\Database\Expressions\Comparison;
use App\Database\Expressions\Count;
use App\Models\User;
use App\Services\TrashNothing\Ingestion\TnUserProvisioner;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Log;

/**
 * Puts right the members Freegle still calls by a TN username they have given up.
 *
 * tn:sync learns of a rename from TN's user-changes feed, and that is not enough. The feed does not
 * mention every member who renames, and a rename the sync could not apply comes round again only with
 * the member's next change. On 2026-12-23, 177 of the 345 accounts holding two usernames were still
 * under the one their member had given up.
 *
 * What gives such a member away is the account itself: it holds addresses for two usernames. So each
 * of those is looked up at TN by the TN user id it holds, which is the only thing that says who the
 * member is, and the username TN gives is applied as the sync would have applied it.
 */
class TnUsernameChecker
{
    /** With this many unanswered together, TN is down or has asked us to wait: leave the rest to the next run. */
    private const MAX_UNANSWERED_IN_A_ROW = 5;

    public function __construct(
        private readonly TnUserProvisioner $tn,
        private readonly UserChangesSyncer $changes,
    ) {}

    /** @return array<string, int> how many accounts came to each outcome */
    public function check(): array
    {
        $counts = [
            'already-right' => 0,
            'applied'       => 0,
            'blocked'       => 0,
            'not-on-tn'     => 0,
            'not-tn-now'    => 0,
            'unanswered'    => 0,
            'failed'        => 0,
            'not-reached'   => 0,
        ];

        $ids = $this->accountsWithTwoUsernames();
        $inARow = 0;

        foreach ($ids as $i => $id) {
            if ($inARow === self::MAX_UNANSWERED_IN_A_ROW) {
                $counts['not-reached'] = count($ids) - $i;
                break;
            }

            try {
                $outcome = $this->checkOne($id);
            } catch (\Exception $e) {
                Log::error("TN username check failed for FD #{$id}", ['error' => $e->getMessage()]);
                \Sentry\captureException($e);
                $outcome = 'failed';
            }

            $inARow = $outcome === 'unanswered' ? $inARow + 1 : 0;
            $counts[$outcome]++;
        }

        return $counts;
    }

    /** @return string the outcome, as a key of check()'s counts */
    private function checkOne(int $id): string
    {
        $user = User::find($id);
        if ($user === null || $user->tnuserid === null || !$user->isTN()) {
            // Gone since the query ran, or a member who now uses their own address here.
            return 'not-tn-now';
        }

        $askedAt = now();
        $username = $this->tn->currentUsername((int) $user->tnuserid);

        if ($username === null) {
            $answered = in_array(
                $this->tn->lastFailureReason(),
                [TnUserProvisioner::REASON_NOT_FOUND, TnUserProvisioner::REASON_LOOKUP_REFUSED],
                true,
            );

            return $answered ? 'not-on-tn' : 'unanswered';
        }

        return $this->changes->applyCurrentUsername($user, $username, $askedAt);
    }

    /**
     * The canon of a TN address drops its group suffix, so an account with two of them holds two
     * usernames. The members seen most recently come first, in case a run is cut short.
     *
     * @return list<int>
     */
    private function accountsWithTwoUsernames(): array
    {
        return DB::table('users')
            ->join('users_emails', 'users_emails.userid', '=', 'users.id')
            ->whereNotNull('users.tnuserid')
            ->whereNull('users.deleted')
            ->where('users_emails.email', 'like', '%' . User::TN_EMAIL_SUFFIX)
            ->groupBy('users.id', 'users.lastaccess')
            ->having(new Comparison(new Count('users_emails.canon', distinct: true), '>', 1))
            ->orderByDesc('users.lastaccess')
            ->pluck('users.id')
            ->map(fn ($id) => (int) $id)
            ->all();
    }
}
