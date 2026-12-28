<?php

namespace App\Services;

use App\Mail\Stories\AskMail;
use App\Models\Group;
use App\Models\Message;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Mail;

class StoriesAskService
{
    // Minimum outcome count before we ask for a story
    public const ASK_OUTCOME_THRESHOLD = 3;

    // Minimum offer count before we ask for a story
    public const ASK_OFFER_THRESHOLD = 5;

    // V1 origin date — don't consider messages before this
    public const EARLIEST_DATE = '2016-09-06';

    /**
     * Ask eligible users to share their Freegle story.
     *
     * @return array{asked: int, considered: int}
     */
    public function askForStories(bool $dryRun = false): array
    {
        $earliest = max(
            strtotime(self::EARLIEST_DATE),
            strtotime('midnight 90 days ago')
        );
        $earliestDate = date('Y-m-d', $earliest);

        // Find users who have posted messages since $earliest and haven't been asked yet
        $candidates = DB::table('messages')
            ->leftJoin('users_stories_requested', 'users_stories_requested.userid', '=', 'messages.fromuser')
            ->join('users', 'users.id', '=', 'messages.fromuser')
            ->whereNotNull('messages.fromuser')
            ->whereNull('users_stories_requested.date')
            ->whereNull('users.deleted')
            ->where('messages.arrival', '>=', $earliestDate)
            ->distinct()
            ->select('messages.fromuser');

        $considered = 0;
        $asked = 0;

        // Stream distinct posters in keyset-paginated chunks (by fromuser) rather than
        // pluck()-ing the entire 90-day poster set into memory at once.
        foreach ($candidates->lazyById(1000, 'messages.fromuser', 'fromuser') as $candidate) {
            $userId = $candidate->fromuser;
            $considered++;

            $outcomeCount = (int) DB::table('messages_by')
                ->where('userid', $userId)
                ->count();

            $offerCount = (int) DB::table('messages')
                ->where('fromuser', $userId)
                ->where('type', Message::TYPE_OFFER)
                ->count();

            if ($outcomeCount <= self::ASK_OUTCOME_THRESHOLD && $offerCount <= self::ASK_OFFER_THRESHOLD) {
                continue;
            }

            // Email level Off, or "Encouragement emails" off, which is the category this mail's
            // Unsubscribe turns off. Not recorded below, so they can be asked if they turn it on.
            $member = \App\Models\User::find($userId);
            if ($member && !$member->wantsEngagementMail()) {
                continue;
            }

            // Record that we've considered this user — prevents repeated consideration
            // even if we don't end up sending (e.g. no groups with stories enabled)
            if (!$dryRun) {
                DB::table('users_stories_requested')->insertOrIgnore([
                    'userid' => $userId,
                    'date' => now(),
                ]);
            }

            // Only send if user is a member of at least one Freegle group with stories enabled. For a
            // TrashNothing member it has to be one they chose (User::choseAnyOf), not one their post was
            // placed on or rippled into.
            $storiesGroups = DB::table('memberships')
                ->join('groups', 'groups.id', '=', 'memberships.groupid')
                ->where('memberships.userid', $userId)
                ->where('groups.type', Group::TYPE_FREEGLE)
                ->where('groups.publish', 1)
                ->where(function ($q) {
                    // stories defaults to 1 when not set; only disabled if explicitly 0.
                    // Compare as integers (not strings) to avoid JSON_UNQUOTE type-coercion issues.
                    // keep-raw: COALESCE(JSON_EXTRACT(...), 1) has no builder equivalent - the JSON
                    // where()/whereJsonContains() helpers don't support a default-value fallback.
                    $q->whereNull('groups.settings')
                        ->orWhereRaw("COALESCE(JSON_EXTRACT(groups.settings, '$.stories'), 1) != 0");
                })
                ->pluck('groups.id');

            if ($storiesGroups->isEmpty() || !$member?->choseAnyOf($storiesGroups)) {
                continue;
            }

            $asked++;

            if (!$dryRun) {
                // V1 parity: skip our own per-user-alias domains so the mail can't loop back as chat.
                $userModel = \App\Models\User::find($userId);
                $email = $userModel?->email_preferred;

                $user = DB::table('users')->where('id', $userId)->first();
                $name = $user?->fullname
                    ?? trim(($user?->firstname ?? '') . ' ' . ($user?->lastname ?? ''))
                    ?: 'Freegle User';

                if ($email) {
                    app(\App\Services\EmailSpoolerService::class)->spool(new AskMail(
                        recipientName: $name,
                        recipientEmail: $email,
                        storiesUrl: config('freegle.sites.user') . '/stories',
                        unsubscribeUrl: config('freegle.sites.user') . '/unsubscribe',
                    ));
                }
            }
        }

        return ['asked' => $asked, 'considered' => $considered];
    }
}
