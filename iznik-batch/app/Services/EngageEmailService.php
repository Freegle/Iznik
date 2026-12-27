<?php

namespace App\Services;

use App\Mail\Engage\EngageMail;
use App\Models\Group;
use App\Models\User;
use Illuminate\Support\Facades\DB;

class EngageEmailService
{
    // 182.5 days — matches V1's Engage::USER_INACTIVE = 365*24*60*60/2
    public const USER_INACTIVE_SECONDS = 15768000;

    // How many days before inactive threshold to send the "at risk" warning
    public const AT_RISK_WARNING_DAYS = 7;

    // Minimum days between engagement emails to the same user
    public const RESEND_INTERVAL_DAYS = 7;

    public const ENGAGEMENT_AT_RISK = 'AtRisk';
    public const ENGAGEMENT_INACTIVE = 'Inactive';

    /**
     * Process engagement emails: "at risk" warnings and inactive user re-engagement.
     *
     * @return array{at_risk_sent: int, inactive_sent: int}
     */
    public function processEngageEmails(bool $dryRun = false): array
    {
        $atRiskSent = 0;
        $inactiveSent = 0;

        // "At risk" — users who will become inactive in 7 days (sent whatever their individual email settings, unless their email level is Off)
        $atRiskDate = now()->subSeconds(self::USER_INACTIVE_SECONDS)->addDays(self::AT_RISK_WARNING_DAYS)->toDateString();
        $atRiskUserIds = DB::table('users')
            ->whereDate('lastaccess', '=', $atRiskDate)
            ->whereNull('deleted')
            ->pluck('id')
            ->toArray();

        $atRiskSent = $this->sendToUsers(self::ENGAGEMENT_AT_RISK, $atRiskUserIds, true, $dryRun);

        // "Inactive" — users already classified as Inactive in users.engagement
        // Stream the (large) Inactive cohort in keyset-paginated chunks rather than
        // pluck()-ing every id into memory at once — Inactive is the dominant state.
        $inactiveUserIds = DB::table('users')
            ->where('engagement', self::ENGAGEMENT_INACTIVE)
            ->whereNull('deleted')
            ->lazyById(1000)
            ->pluck('id');

        $inactiveSent = $this->sendToUsers(self::ENGAGEMENT_INACTIVE, $inactiveUserIds, false, $dryRun);

        return ['at_risk_sent' => $atRiskSent, 'inactive_sent' => $inactiveSent];
    }

    private function sendToUsers(string $engagement, iterable $userIds, bool $force, bool $dryRun): int
    {
        $count = 0;

        foreach ($userIds as $userId) {
            $user = User::find($userId);
            if (!$user || !$user->email_preferred) {
                continue;
            }

            // Not for TrashNothing members, whatever memberships they hold, and even when
            // forced: TrashNothing keeps in touch with its own members.
            if ($user->isTrashNothingAccount()) {
                continue;
            }

            // Email level Off means no mail from us, even when forced: the at-risk mail
            // says we will stop emailing them, and they have already asked us to.
            $emailLevel = $user->getSimpleMail();
            if ($emailLevel === User::SIMPLE_MAIL_NONE) {
                continue;
            }

            // Settings tells members on Basic that they get no reminders to freegle again.
            if (!$force && $emailLevel === User::SIMPLE_MAIL_BASIC) {
                continue;
            }

            // Provider is refusing our mail. Skipped without writing to the
            // `engage` table, so the RESEND_INTERVAL_DAYS clock does not
            // start: when they recover, this member is a fresh candidate
            // rather than one we have to wait months to try again.
            if (app(\App\Services\Mail\MailSuppressionService::class)
                ->shouldSkip($user->email_preferred, (int) $user->id, 'engage')) {
                continue;
            }

            if (!$force && !$user->relevantallowed) {
                continue;
            }

            // Honour the "Encouragement emails" setting, which is also what the
            // `engagement` unsubscribe category turns off.
            if (!$force && !$user->wantsEngagementMail()) {
                continue;
            }

            // Check the user has a Freegle group membership
            $hasMembership = DB::table('memberships')
                ->join('groups', 'groups.id', '=', 'memberships.groupid')
                ->where('memberships.userid', $userId)
                ->where('groups.type', Group::TYPE_FREEGLE)
                ->exists();

            if (!$hasMembership) {
                continue;
            }

            // Respect group-level engagement setting
            // keep-raw: COALESCE + JSON_UNQUOTE/JSON_EXTRACT under a MAX() aggregate
            // have no query-builder equivalent - both are functions the builder
            // cannot express, layered inside an aliased aggregate.
            $engagementEnabled = DB::table('memberships')
                ->join('groups', 'groups.id', '=', 'memberships.groupid')
                ->where('memberships.userid', $userId)
                ->where('groups.type', Group::TYPE_FREEGLE)
                ->selectRaw('MAX(COALESCE(JSON_UNQUOTE(JSON_EXTRACT(memberships.settings, "$.engagement")), 1)) AS enabled')
                ->value('enabled');

            if ($engagementEnabled === '0' || $engagementEnabled === 0) {
                continue;
            }

            // Don't send within RESEND_INTERVAL_DAYS of last attempt
            $lastSent = DB::table('engage')
                ->where('userid', $userId)
                ->max('timestamp');

            if ($lastSent && now()->diffInDays($lastSent, false) > -self::RESEND_INTERVAL_DAYS) {
                continue;
            }

            // Lockdown holds `email` (plan 2026-09-27-lockdown-switch.md, section 11.7):
            // deliberately after every eligibility check above, for the same reason as the
            // suppression check - a member who was never going to get this mail is not
            // "deferred" by the hold. Skipped without recordAttempt(), so the `engage` table
            // is not written and the RESEND_INTERVAL_DAYS clock does not start: once email
            // resumes this member is picked up on the very next run as if nothing happened.
            $lockdown = app(\App\Services\Lockdown\LockdownService::class);
            $lockdown->ack('mail-loops');
            if ($lockdown->held('email')) {
                $lockdown->count('deferred:engage');
                continue;
            }

            $mail = $this->chooseMail($engagement);
            if (!$mail) {
                continue;
            }

            if (!$dryRun) {
                $engageId = $this->recordAttempt($userId, $mail->id, $engagement);
                $this->incrementShown($mail->id);

                $unsubscribeUrl = config('freegle.sites.user') . '/unsubscribe';

                // Spool the mail rather than sending direct so a transient
                // SMTP blip (e.g. mail-host hangs up between EHLO and MAIL
                // FROM, producing "got empty code") is retried by the
                // background processor instead of escaping to Sentry. The
                // spooler also handles permanent address-rejection failures
                // (non-ASCII local-part etc) by marking the recipient as
                // bouncing — same protection SafeMail provided.
                app(\App\Services\EmailSpoolerService::class)->spool(
                    new EngageMail(
                        recipientName: $user->display_name,
                        recipientEmail: $user->email_preferred,
                        emailSubject: $mail->subject,
                        template: $mail->template,
                        engageId: $engageId,
                        unsubscribeUrl: $unsubscribeUrl,
                    ),
                    $user->email_preferred,
                    'engage',
                );
            }

            $count++;
        }

        return $count;
    }

    private function chooseMail(string $engagement): ?object
    {
        $variants = DB::table('engage_mails')
            ->where('engagement', $engagement)
            ->orderByDesc('rate')
            ->inRandomOrder()
            ->get();

        if ($variants->isEmpty()) {
            return null;
        }

        $r = mt_rand(0, 99) / 100.0;

        if ($r < 0.1 && $variants->count() > 1) {
            return $variants->get(random_int(1, $variants->count() - 1));
        }

        return $variants->first();
    }

    private function recordAttempt(int $userId, int $mailId, string $engagement): int
    {
        // engage.engagement enum doesn't include 'AtRisk' — store NULL for at-risk attempts
        $storedEngagement = in_array($engagement, ['UT', 'New', 'Occasional', 'Frequent', 'Obsessed', 'Inactive', 'Dormant'])
            ? $engagement
            : null;

        return (int) DB::table('engage')->insertGetId([
            'userid' => $userId,
            'mailid' => $mailId,
            'engagement' => $storedEngagement,
            'timestamp' => now(),
        ]);
    }

    private function incrementShown(int $mailId): void
    {
        DB::table('engage_mails')
            ->where('id', $mailId)
            ->increment('shown');

        // keep-raw: COALESCE plus arithmetic (100 * action / shown) over two
        // columns has no query-builder equivalent.
        DB::statement(
            'UPDATE engage_mails SET rate = COALESCE(100 * action / shown, 0) WHERE id = ?',
            [$mailId]
        );
    }
}
