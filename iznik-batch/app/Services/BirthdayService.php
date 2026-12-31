<?php

namespace App\Services;

use App\Models\Membership;
use App\Mail\Birthday\BirthdayMail;
use App\Models\User;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Mail;

class BirthdayService
{
    /**
     * Send birthday emails to members of groups founded on today's date.
     *
     * @param  string|null  $emailOverride  Send test email to this address and stop after one
     * @param  int[]|null  $groupIds  Only process these specific group IDs
     */
    public function sendBirthdayEmails(?string $emailOverride = null, ?array $groupIds = null, bool $dryRun = false): int
    {
        $query = DB::table('groups')
            ->whereMonth('founded', now()->month)
            ->whereDay('founded', now()->day)
            ->where('type', 'Freegle')
            ->where('publish', 1)
            ->where('onmap', 1)
            ->whereYear('founded', '<', now()->year)
            ->select(['id', 'nameshort', 'namefull', 'contactmail', 'founded']);

        if ($groupIds !== null) {
            $query->whereIn('id', $groupIds);
        }

        $groups = $query->orderBy('nameshort')->get()->each(function ($group) {
            $group->age = now()->year - \Illuminate\Support\Carbon::parse($group->founded)->year;
        });

        $count = 0;

        foreach ($groups as $group) {
            $fromEmail = $group->contactmail
                ? $group->contactmail
                : ($group->nameshort . '-volunteers@' . config('freegle.mail.group_domain'));

            $fromName = $group->namefull ?? $group->nameshort;

            $volunteers = $this->getActiveVolunteers($group->id);

            $members = DB::table('users')
                ->join('memberships', 'users.id', '=', 'memberships.userid')
                ->where('memberships.groupid', $group->id)
                ->where('memberships.collection', 'Approved')
                // Exclude Rippling Out auto-joins and TrashNothing posters placed on a group they did
                // not pick: a birthday appeal must never appear to come "from" a community the
                // member never knowingly joined. rippled goes when Phase 5 moves this to implicit.
                ->where('memberships.rippled', 0)
                ->where('memberships.implicit', 0)
                ->whereNull('users.deleted')
                ->where('users.marketingconsent', 1)
                ->select('users.id', 'users.settings')
                ->distinct()
                ->get();

            foreach ($members as $member) {
                $recipientEmail = $emailOverride ?? $this->getPreferredEmail($member->id);

                if (!$recipientEmail) {
                    continue;
                }

                if (!$emailOverride && !$this->canReceiveOurMails($member->id)) {
                    continue;
                }

                if (!$emailOverride && $this->sentBirthdayAppealRecently($member->settings)) {
                    continue;
                }

                // The birthday mail is a donation appeal.
                if (!$emailOverride && !User::settingsAllowDonationAsks($member->settings)) {
                    continue;
                }

                if (!$dryRun) {
                    app(\App\Services\EmailSpoolerService::class)->spool(new BirthdayMail(
                        groupName: $fromName,
                        groupNameShort: $group->nameshort,
                        groupAge: (int) $group->age,
                        groupId: $group->id,
                        recipientEmail: $recipientEmail,
                        fromEmail: $fromEmail,
                        fromName: $fromName,
                        volunteers: $volunteers,
                    ));

                    if (!$emailOverride) {
                        $this->recordBirthdayAppealSent($member->id, $member->settings);
                    }
                }

                $count++;

                if ($emailOverride) {
                    return $count;
                }
            }
        }

        return $count;
    }

    private function getActiveVolunteers(int $groupId): array
    {
        $oneYearAgo = now()->subYear()->format('Y-m-d H:i:s');

        // Match the source of truth used by the modtools "Show me as a volunteer"
        // toggle, the Go API's group volunteer list (iznik-server-go
        // group/groupVolunteer.go:45), and every other on-site volunteer display:
        // users.settings.showmod, default true when the JSON key is missing.
        // V1's birthday script (and SendAdminCommand below until recently) read
        // users.publishconsent which is a *different* consent ("republish my
        // posts to non-members"), and which defaults to 0 — so anyone who never
        // explicitly set publishconsent (i.e. nearly everyone, because the UI
        // toggle is wired to showmod, not publishconsent) was silently excluded
        // from the volunteer line in the birthday email even though their UI
        // showed "Show me". V1 papered over this with a periodic
        // fix_list_birthday_moderators.php back-fill; this avoids the divergence.
        $mods = DB::table('memberships')
            ->join('users', 'users.id', '=', 'memberships.userid')
            ->where('memberships.groupid', $groupId)
            ->where('memberships.collection', 'Approved')
            ->whereIn('memberships.role', [Membership::ROLE_MODERATOR, Membership::ROLE_OWNER])
            ->whereNull('users.deleted')
            ->where('users.lastaccess', '>=', $oneYearAgo)
            ->where(function ($q) {
                $q->whereJsonDoesntContainKey('users.settings->showmod')
                    ->orWhere('users.settings->showmod', true);
            })
            ->select(['users.id', 'users.fullname', 'users.firstname'])
            ->get();

        return $mods->map(function ($mod) {
            $displayName = User::nameWithoutAddress($mod->fullname ?? $mod->firstname) ?: 'Volunteer';
            $firstName = explode(' ', $displayName)[0];
            return ['firstname' => $firstName, 'displayname' => $displayName];
        })->toArray();
    }

    private function getPreferredEmail(int $userId): ?string
    {
        // V1 parity: pick the best external email (preferred DESC, validated DESC),
        // excluding our own per-user-alias domains so the mail can't loop back as chat.
        return \App\Models\User::find($userId)?->email_preferred;
    }

    private function canReceiveOurMails(int $userId): bool
    {
        $user = DB::table('users')
            ->where('id', $userId)
            ->select(['deleted', 'settings', 'bouncing', 'onholidaytill', 'lastaccess'])
            ->first();

        if (!$user || $user->deleted) {
            return false;
        }

        if ($user->bouncing) {
            return false;
        }

        if ($user->onholidaytill && strtotime($user->onholidaytill) > time()) {
            return false;
        }

        // Skip users inactive for more than User::USER_INACTIVE_DAYS days
        // (matches V1 Engage::USER_INACTIVE). Single source of truth on the
        // User model so this stays in step with the bulk-mail digests.
        if (!$user->lastaccess
            || (time() - strtotime($user->lastaccess)) > User::USER_INACTIVE_DAYS * 24 * 60 * 60) {
            return false;
        }

        // Email level Off, or "Encouragement emails" off, which is the category this mail's
        // Unsubscribe turns off.
        if (!User::settingsAllowEngagementMail($user->settings)) {
            return false;
        }

        $settings = $user->settings ? json_decode($user->settings, true) : [];

        return $settings['notifications']['email'] ?? true;
    }

    private function sentBirthdayAppealRecently(?string $settingsJson): bool
    {
        $settings = $settingsJson ? json_decode($settingsJson, true) : [];
        $last = $settings['lastbirthdayappeal'] ?? null;

        if (!$last) {
            return false;
        }

        return (time() - strtotime($last)) < 31 * 24 * 60 * 60;
    }

    private function recordBirthdayAppealSent(int $userId, ?string $settingsJson): void
    {
        $settings = $settingsJson ? json_decode($settingsJson, true) : [];
        $settings['lastbirthdayappeal'] = now()->format('Y-m-d H:i:s');

        DB::table('users')
            ->where('id', $userId)
            ->update(['settings' => json_encode($settings)]);
    }
}
