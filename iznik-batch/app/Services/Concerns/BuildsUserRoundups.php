<?php

namespace App\Services\Concerns;

use App\Models\User;
use App\Models\UserDigest;
use App\Support\GreatCircle;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\LazyCollection;

/**
 * Shared plumbing for the user-centric "roundup" digests (community events and
 * volunteering opportunities).
 *
 * The site is national now: there is no group to be eligible for and no group
 * to attribute an item to, so eligibility is just the user's own opt-in flag
 * (users.eventsallowed / users.volunteeringallowed) and email frequency
 * (users.emailfrequency), plus the per-user cadence guard against sending the
 * same roundup twice inside MIN_INTERVAL_DAYS. Both roundups send ONE email
 * per user covering every eligible item, deduplicated by item id.
 */
trait BuildsUserRoundups
{
    /** Minimum days between roundups of a given kind for one user (V1: DATEDIFF >= 3). */
    public const MIN_INTERVAL_DAYS = 3;

    /**
     * Stream users eligible for a roundup: deliverable (active / not on holiday /
     * not bouncing / simplemail != None), opted in via the given flag, a
     * non-zero email frequency, and not already sent this roundup type within
     * MIN_INTERVAL_DAYS.
     *
     * @param  string  $allowedColumn  'eventsallowed' | 'volunteeringallowed'.
     * @param  string  $mode  users_digests.mode ('events' | 'volunteering').
     */
    protected function eligibleUsers(string $allowedColumn, string $mode): LazyCollection
    {
        return User::query()
            ->select(['users.id'])
            ->where("users.$allowedColumn", 1)
            ->where('users.emailfrequency', '!=', 0)
            ->whereNotExists(function ($q) use ($mode) {
                $q->from('users_digests')
                    ->whereColumn('users_digests.userid', 'users.id')
                    ->where('users_digests.mode', $mode)
                    ->where('users_digests.lastsent', '>', now()->subDays(self::MIN_INTERVAL_DAYS));
            })
            ->receivingOurMails()
            ->lazyById(500);
    }

    /**
     * Record that we sent this roundup type to the user, so the next run inside
     * MIN_INTERVAL_DAYS skips them.
     */
    /**
     * Where to measure a member from: the place they chose in their settings, else their
     * last location. Null when we know neither.
     *
     * @return array{0: float, 1: float}|null
     */
    protected function memberLatLng(User $user): ?array
    {
        $chosen = User::chosenLatLng($user->settings, $user->tnuserid);
        if ($chosen) {
            return $chosen;
        }

        [$lat, $lng] = $user->getLatLng();

        return ($lat && $lng) ? [(float) $lat, (float) $lng] : null;
    }

    /**
     * The items whose reach covers a member, nearest first, then the online ones, which
     * reach everyone. Each item is shown around its own centre (lat, lng) as far as its
     * reachmiles, or the fallback radius when routing could not size it. An item with no
     * centre reaches nobody, and neither does anything but an online item reach a member
     * with no location. The Go lists apply the same rule (localreach.Within).
     *
     * @param  array<int,array>  $items  each with lat, lng, reachmiles and optionally online
     * @param  array{0: float, 1: float}|null  $latLng
     * @return array<int,array>
     */
    protected function itemsReaching(array $items, ?array $latLng): array
    {
        $fallback = (float) config('freegle.local_reach.fallback_miles');
        $local = [];
        $online = [];

        foreach ($items as $item) {
            if (! empty($item['online'])) {
                $online[] = $item;

                continue;
            }

            if ($latLng === null || $item['lat'] === null || $item['lng'] === null) {
                continue;
            }

            $miles = GreatCircle::distanceMiles($latLng[0], $latLng[1], $item['lat'], $item['lng']);
            if ($miles <= ($item['reachmiles'] ?? $fallback)) {
                $local[] = [$miles, $item];
            }
        }

        usort($local, fn ($a, $b) => $a[0] <=> $b[0]);

        return array_merge(array_column($local, 1), $online);
    }

    protected function markRoundupSent(int $userId, string $mode, bool $dryRun): void
    {
        if ($dryRun) {
            return;
        }

        UserDigest::updateOrCreate(
            ['userid' => $userId, 'mode' => $mode],
            ['lastsent' => now()]
        );
    }

    /**
     * Key that is equal for two postings of the same thing: the same member
     * posted them with the same title and the same remaining parts (place, and
     * start for an event). Case and spacing are ignored.
     *
     * An organiser who posts to each nearby community creates one row per
     * community, so matching on id alone shows a member of several of them the
     * same entry several times. The poster is part of the key so that the
     * mail's about() still names everyone whose content is in it.
     */
    protected function samePostingKey(?int $userId, ?string ...$parts): string
    {
        $norm = fn (?string $s): string => mb_strtolower(trim(preg_replace('/\s+/u', ' ', $s ?? '')));

        return implode("\x1f", [$userId ?? '', ...array_map($norm, $parts)]);
    }

    /**
     * Fold repeated postings into one entry each and attach the group details.
     *
     * Each item carries a 'samePostingKey' and is paired with the ids of the
     * user's groups it was posted on. Items sharing a key become one entry, at
     * the position of the first seen: the lowest id is the copy kept, so its
     * link is the same in every mail, and it lists the groups of all the copies.
     *
     * @param iterable<array{0: array, 1: array<int>}> $items [item data, group ids] pairs
     * @param array<int,array{name:string,url:string}> $eligibleGroups group id => display name + /explore link
     * @return array<int,array>
     */
    protected function foldSamePostings(iterable $items, array $eligibleGroups): array
    {
        $position = [];
        $groupIdsAt = [];
        $out = [];

        foreach ($items as [$data, $groupIds]) {
            $key = $data['samePostingKey'];
            unset($data['samePostingKey']);

            if (!isset($position[$key])) {
                $position[$key] = count($out);
                $groupIdsAt[$key] = [];
                $out[] = $data;
            } elseif ($data['id'] < $out[$position[$key]]['id']) {
                $out[$position[$key]] = $data;
            }

            $groupIdsAt[$key] = array_values(array_unique(array_merge($groupIdsAt[$key], $groupIds)));
        }

        foreach ($position as $key => $i) {
            $out[$i]['groups'] = array_values(array_filter(array_map(
                fn ($gid) => $eligibleGroups[$gid] ?? null,
                $groupIdsAt[$key]
            )));
        }

        return $out;
    }
}
