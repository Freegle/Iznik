<?php

namespace App\Services;

use App\Database\Expressions\Value;
use App\Database\Expressions\JsonNumber;
use App\Database\Expressions\Comparison;
use App\Database\Expressions\Coalesce;
use App\Mail\Stories\StoriesNewsletterMail;
use App\Mail\Traits\FeatureFlags;
use App\Models\Group;
use App\Models\User;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Log;
use Illuminate\Support\Facades\Mail;

class StoriesNewsletterService
{
    use FeatureFlags;

    public const EMAIL_TYPE = 'StoriesNewsletter';
    public const MIN_STORIES = 3;
    public const MAX_STORIES = 10;

    /**
     * Generate the stories newsletter and send to all eligible members.
     *
     * Mirrors the logic from the legacy V1 PHP Story::generateNewsletter() + Newsletter::send().
     *
     * @return array{stories: int, sent: int}
     */
    public function generateAndSend(bool $dryRun = false): array
    {
        $stats = ['stories' => 0, 'sent' => 0];

        if (!self::isEmailTypeEnabled(self::EMAIL_TYPE)) {
            Log::info('StoriesNewsletter emails disabled via FREEGLE_MAIL_ENABLED_TYPES');
            return $stats;
        }

        // Find the date of the last Stories newsletter — only include stories updated since then.
        $since = DB::table('newsletters')->where('type', 'Stories')->max('created');

        // Get unsent stories ranked by vote count (likes), limited to MAX_STORIES.
        // One row per story however many likes or images it has: the vote count is the number of
        // distinct likes, and a story with images is shown with its first one.
        $rawStories = DB::table('users_stories')
            ->leftJoin('users_stories_likes', 'users_stories_likes.storyid', '=', 'users_stories.id')
            ->leftJoin('users_stories_images', 'users_stories_images.storyid', '=', 'users_stories.id')
            // A story approved for the newsletter can later be hidden, so check it is
            // still reviewed and public as well.
            ->where('users_stories.reviewed', 1)
            ->where('users_stories.public', 1)
            ->where('users_stories.newsletterreviewed', 1)
            ->where('users_stories.newsletter', 1)
            ->where('users_stories.mailedtomembers', 0)
            ->when($since, fn ($q) => $q->where('users_stories.updated', '>', $since))
            ->select(['users_stories.id'])
            // keep-raw: aliased aggregates (the first image, the distinct likes) alongside the story id under GROUP BY.
            ->selectRaw('MIN(users_stories_images.id) AS photoid')
            ->selectRaw('COUNT(DISTINCT users_stories_likes.userid) AS vote_count')
            ->groupBy('users_stories.id')
            ->orderByDesc('vote_count')
            ->limit(self::MAX_STORIES)
            ->get();

        if ($rawStories->count() < self::MIN_STORIES) {
            return $stats;
        }

        // Shuffle for variety — high-voted stories float up first, then we randomise.
        $rawStories = $rawStories->shuffle()->values();

        $imageDomain  = rtrim(config('freegle.images.domain', ''), '/');
        $tusUploader  = rtrim(config('freegle.tus_uploader', ''), '/');
        $userSite     = rtrim(config('freegle.sites.user', 'https://www.ilovefreegle.org'), '/');

        $storyData = [];
        foreach ($rawStories as $row) {
            $story = DB::table('users_stories')->where('id', $row->id)->first();
            if (!$story) {
                continue;
            }

            $groupName = DB::table('memberships')
                ->join('groups', 'groups.id', '=', 'memberships.groupid')
                ->where('memberships.userid', $story->userid)
                ->where('groups.type', Group::TYPE_FREEGLE)
                ->where('groups.onmap', 1)
                // ->value('namedisplay') is positional, not name-lookup: Builder::value()
                // calls first([$column]) then Arr::first() on the resulting row, and since
                // columns are already set by select() above, the passed column name is not
                // used to re-select - it just returns the first (only) selected value.
                // Confirmed live: value('namedisplay') and value('anything-else') return the
                // same result here. So no alias is needed on the Coalesce.
                ->select(new Coalesce('groups.namefull', 'groups.nameshort'))
                ->value('namedisplay');

            $photoUrl = null;
            if ($row->photoid) {
                $image = DB::table('users_stories_images')->where('id', $row->photoid)->first();
                if ($image) {
                    if (!empty($image->externaluid) && str_contains($image->externaluid, 'freegletusd-')) {
                        $suffix   = substr($image->externaluid, strlen('freegletusd-'));
                        $photoUrl = "{$tusUploader}/{$suffix}/";
                    } else {
                        $photoUrl = "{$imageDomain}/simg_{$image->id}.jpg";
                    }
                }
            }

            $userRecord = User::find($story->userid);
            $userName = null;
            if ($userRecord) {
                $userName = $userRecord->fullname
                    ?: trim(($userRecord->firstname ?? '') . ' ' . ($userRecord->lastname ?? ''))
                    ?: null;
            }

            // getProfileImageUrl respects the user's useprofile (anonymous) setting.
            $profileUrl = $userRecord?->getProfileImageUrl();
            if ($profileUrl && str_contains($profileUrl, 'defaultprofile.png')) {
                $profileUrl = null;
            }

            $storyData[] = [
                'id'         => $row->id,
                'headline'   => $story->headline,
                'story'      => $story->story,
                'groupname'  => $groupName,
                'photo'      => $photoUrl,
                'username'   => $userName,
                'profileurl' => $profileUrl,
                'userid'     => (int) $story->userid,
            ];
        }

        $stats['stories'] = count($storyData);

        if ($dryRun) {
            return $stats;
        }

        // Lockdown holds `email` (plan 2026-09-27-lockdown-switch.md, section 11.7):
        // checked here, before the newsletter row is created and stories are marked
        // mailedtomembers, not down in the per-member loop below. This batch's watermark
        // is that commit - once it happens these stories can never be selected again by
        // the `$since`/`mailedtomembers` query above - so a press must stop before it,
        // the same as the "check before each group" rule for a per-group watermark.
        // Checking only per-recipient would still let the batch be consumed with nobody
        // mailed. Counted once for the whole run, not per member - this is one deferred
        // newsletter round, not N deferred recipients.
        $lockdown = app(\App\Services\Lockdown\LockdownService::class);
        $lockdown->ack('mail-loops');
        if ($lockdown->held('email')) {
            $lockdown->count('deferred:stories');
            return $stats;
        }

        // Create the newsletter record before marking stories — so if we crash mid-send,
        // the next run will see a newer $since and skip these stories rather than re-queuing them.
        $preview = "This is a selection of recent stories from other freeglers. " .
            "If you can't read the HTML version, have a look at {$userSite}/stories";

        DB::table('newsletters')->insert([
            'subject'  => 'Lovely stories from other freeglers!',
            'textbody' => $preview,
            'type'     => 'Stories',
            'created'  => now(),
        ]);

        // Mark stories as sent to members.
        foreach ($storyData as $story) {
            DB::table('users_stories')->where('id', $story['id'])->update(['mailedtomembers' => 1]);
        }

        // Random header image (1–5) — matches V1 behaviour.
        $imgNumber       = rand(1, 5);
        $headerImageUrl  = "{$userSite}/images/story{$imgNumber}.png";

        // CTAs with tracking source param.
        $tellUrl = "{$userSite}/stories?src=storynewsletter";
        $giveUrl = "{$userSite}/give?src=storynewsletter";
        $askUrl = "{$userSite}/ask?src=storynewsletter";

        // Find all eligible members:
        //   - in a published Freegle group
        //   - group has not disabled newsletters in its settings
        //   - user has newslettersallowed = 1
        //   - user is someone we should be mailing at all (receivingOurMails:
        //     not deleted, seen within User::USER_INACTIVE_DAYS, simplemail not
        //     'None', not on holiday, not bouncing)
        //
        // That last gate is V1 parity and it matters: V1's Newsletter::send()
        // ran `if (!$u->getPrivate('bouncing') && $u->sendOurMails())` per user,
        // and this port kept only the bouncing half. Without the activity check
        // the monthly newsletter targets every member of every group however
        // dormant - 2.56M addresses on 2026-09-13, of which 2.41M had not
        // logged in for over six months and the median had not been seen for
        // ten years. Mailing decade-old addresses is how you find spam traps,
        // which is exactly what the comment in User::sendOurMails() warns
        // about, and 296k of them queued behind the daily digest. The same
        // mistake was made and fixed in CommunityNewsEmailService.
        $eligibleMembers = User::query()
            ->select(['users.id'])
            ->join('memberships', 'memberships.userid', '=', 'users.id')
            ->join('groups', function ($join) {
                $join->on('groups.id', '=', 'memberships.groupid')
                    ->where('groups.type', Group::TYPE_FREEGLE)
                    ->where('groups.publish', 1);
            })
            ->where('users.newslettersallowed', 1)
            ->receivingOurMails()
            // Not for TrashNothing members, whatever memberships they hold.
            ->notTrashNothing()
            ->where(function ($q) {
                // newsletter defaults to on (1) when not set; only excluded if explicitly set to 0.
                // keep-raw: the COALESCE half could use App\Database\Expressions\Coalesce, but
                // it is fused with JSON_EXTRACT(), for which the Expressions library has no
                // class - converting just the outer COALESCE would still need JSON_EXTRACT
                // nested inside via a raw Expression operand, leaving a raw call at this exact
                // site for no reduction. whereJsonContains()/where('->') also don't support a
                // default-value fallback for a missing key.
                $q->whereNull('groups.settings')
                    ->orWhere(new Comparison(new Coalesce(new JsonNumber('groups.settings', Value::of('$.newsletter')), 1), '!=', 0));
            })
            ->distinct();

        // Stream eligible members in keyset-paginated chunks; pluck()-ing the entire
        // eligible newsletter userbase (hundreds of thousands of ids) at once exhausts memory.
        foreach ($eligibleMembers->lazyById(1000, 'users.id', 'id') as $member) {
            $userId = $member->id;
            $user = DB::table('users')->where('id', $userId)->first();
            if (!$user || $user->bouncing) {
                continue;
            }

            // V1 parity: skip our own per-user-alias domains so the mail can't loop back as chat.
            $email = \App\Models\User::find($userId)?->email_preferred;

            if (!$email) {
                continue;
            }

            // The member's provider is refusing our mail. Generating this one
            // would cost a render and then sit in the spool behind everything
            // else, so skip before the render - the same place Community News
            // and the digests gate. Counted, so ModTools can show the scale of
            // what a member missed; the catch-up policy then drops it rather
            // than replaying it, which is right for a monthly newsletter where
            // next month's issue is a better email than a stale one.
            if (app(\App\Services\Mail\MailSuppressionService::class)
                ->shouldSkip($email, (int) $userId, 'storiesnewsletter')) {
                continue;
            }

            $name = $user->fullname
                ?? trim(($user->firstname ?? '') . ' ' . ($user->lastname ?? ''))
                ?: 'Freegle Member';

            app(\App\Services\EmailSpoolerService::class)->spool(new StoriesNewsletterMail(
                userId: $userId,
                recipientName: $name,
                recipientEmail: $email,
                stories: $storyData,
                headerImageUrl: $headerImageUrl,
                tellUrl: $tellUrl,
                giveUrl: $giveUrl,
                askUrl: $askUrl,
                previewText: $preview,
                unsubscribeUrl: "{$userSite}/unsubscribe",
                settingsUrl: "{$userSite}/settings",
            ));

            $stats['sent']++;
        }

        return $stats;
    }
}
