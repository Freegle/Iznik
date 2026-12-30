<?php

namespace App\Services\Merge;

use App\Mail\Session\MergeCheckMail;
use App\Mail\Session\MergeDoneMail;
use App\Mail\Session\MergeOfferMail;
use App\Mail\Session\MergeReferMail;
use App\Models\Membership;
use App\Models\User;
use App\Services\EmailSpoolerService;
use Carbon\Carbon;
use Illuminate\Support\Facades\DB;

/**
 * The emails about a merge offer (docs/developers/reference/account-merge.md):
 *
 * - send(): the offer, to both accounts. Used for the first email and for the reminder.
 * - sendCheck(): after the first yes, to the account that has not answered, or to both when we do
 *   not know which account said yes.
 * - sendReferral(): instead of sendCheck(), to a volunteer, when an account that should be asked
 *   can't be emailed.
 * - sendDone(): once the offer has combined the accounts.
 *
 * Each account's link carries its own key (MergeOfferKeys), never the offer's secret. No link acts by
 * itself when opened, because mail scanners open links: the page asks for a press.
 */
class MergeOfferMailer
{
    public const WAIT_DAYS = 7;

    /**
     * @return int how many emails were spooled
     */
    public function send(
        int $mergeId,
        User $u1,
        User $u2,
        EmailSpoolerService $spooler,
        ?string $intro = null,
    ): int {
        $name1 = $u1->fullname ?: 'Freegle User';
        $name2 = $u2->fullname ?: 'Freegle User';
        $email1 = $this->obfuscateEmail($u1->email_preferred ?? '');
        $email2 = $this->obfuscateEmail($u2->email_preferred ?? '');
        $sent = 0;

        foreach ([$u1, $u2] as $recipient) {
            $recipientEmail = $recipient->email_preferred;

            if (!$recipientEmail) {
                continue;
            }

            $mail = new MergeOfferMail(
                recipientUserId: $recipient->id,
                recipientName: $recipient->fullname ?: 'Freegle User',
                recipientEmail: $recipientEmail,
                name1: $name1,
                email1: $email1,
                name2: $name2,
                email2: $email2,
                mergeUrl: MergeOfferKeys::link($mergeId, (int) $recipient->id),
                intro: $intro,
            );

            $spooler->spool($mail, $recipientEmail);
            $sent++;
        }

        return $sent;
    }

    /**
     * Asks the accounts in $to whether they agree, after the first yes. $askerId is the account
     * that said yes, or 0 when the link did not say which.
     *
     * This goes even to a member who has turned other mail off, because it is about their own
     * account. The caller has checked that each account can be emailed (see cannotEmail), and starts
     * the week, in merges.asked, once this returns.
     *
     * @param array<int> $to
     * @return int how many emails were spooled
     */
    public function sendCheck(object $offer, array $to, int $askerId, EmailSpoolerService $spooler): int
    {
        $mergeOn = $this->mergeOn((string) now());
        $sent = 0;

        foreach ($to as $recipientId) {
            $recipient = User::find((int) $recipientId);
            $otherId = (int) $recipientId === (int) $offer->user1 ? (int) $offer->user2 : (int) $offer->user1;
            $other = User::find($otherId);

            if (!$recipient || !$other || $recipient->deleted !== null || $this->cannotEmail($recipient)) {
                continue;
            }

            $mail = new MergeCheckMail(
                recipientUserId: $recipient->id,
                recipientEmail: $recipient->email_preferred,
                yourName: $recipient->fullname ?: 'Freegle User',
                yourEmail: $this->obfuscateEmail($recipient->email_preferred),
                otherName: $other->fullname ?: 'Freegle User',
                otherEmail: $this->obfuscateEmail($other->email_preferred ?? ''),
                askerKnown: $askerId !== 0 && $askerId === $otherId,
                mergeOn: $mergeOn,
                mergeUrl: MergeOfferKeys::link((int) $offer->id, (int) $recipient->id),
            );

            $spooler->spool($mail, $recipient->email_preferred);
            $sent++;
        }

        return $sent;
    }

    /**
     * Whether mail would not reach this account: it has no address of its own, or the address bounces.
     */
    public function cannotEmail(User $user): bool
    {
        return !$user->email_preferred || (int) $user->bouncing !== 0;
    }

    /**
     * Asks a volunteer to decide instead, because an account that should be asked can't be emailed.
     * It goes to the volunteer who made the offer, or to Support if they may no longer merge these two
     * or can't be emailed either. $askerId is the account that said yes, or 0 when that is not known.
     */
    public function sendReferral(object $offer, int $askerId, EmailSpoolerService $spooler): void
    {
        $accounts = array_map(fn ($id) => User::findOrFail((int) $id), [$offer->user1, $offer->user2]);
        $name = fn (User $u) => $u->fullname ?: 'Freegle User';
        $asker = collect($accounts)->firstWhere('id', $askerId);
        $cannotEmail = array_filter($accounts, fn (User $u) => (int) $u->id !== $askerId && $this->cannotEmail($u));

        $volunteer = User::find((int) $offer->offeredby);
        $canAsk = $volunteer && $volunteer->deleted === null && !$this->cannotEmail($volunteer) && $this->mayMerge($volunteer, $accounts);
        $to = $canAsk ? $volunteer->email_preferred : config('freegle.mail.support_addr');

        $spooler->spool(new MergeReferMail(
            recipientUserId: $canAsk ? (int) $volunteer->id : null,
            recipientEmail: $to,
            accounts: array_map(fn (User $u) => ['id' => (int) $u->id, 'name' => $name($u)], $accounts),
            saysYes: $asker ? $name($asker) : null,
            cannotEmail: array_values(array_map($name, $cannotEmail)),
        ), $to);
    }

    /**
     * Whether this volunteer may decide on merging the two accounts themselves: neither account has more
     * access than they do, and they have Support access, or they moderate a community that each account
     * is on, neither account is their own, and where either account is a volunteer they are an Owner of
     * that community, or a Moderator of it when both accounts are too: a merge passes the role on, and only
     * an Owner may give one. The API decides for certain (user.MayMergeDirectly).
     *
     * @param array<User> $accounts
     */
    private function mayMerge(User $volunteer, array $accounts): bool
    {
        $ids = array_map(fn (User $u) => (int) $u->id, $accounts);
        $level = fn (User $u) => MergeOfferRules::systemRoleRank($u);

        if (max(array_map($level, $accounts)) > $level($volunteer)) {
            return false;
        }

        if (in_array($volunteer->systemrole, [User::SYSTEMROLE_SUPPORT, User::SYSTEMROLE_ADMIN], true)) {
            return true;
        }

        if ($volunteer->systemrole !== User::SYSTEMROLE_MODERATOR || in_array((int) $volunteer->id, $ids, true)) {
            return false;
        }

        $notTheirsToGive = DB::table('memberships as theirs')
            ->leftJoin('memberships as mine', function ($join) use ($volunteer) {
                $join->on('mine.groupid', '=', 'theirs.groupid')
                    ->where('mine.userid', $volunteer->id)
                    ->where('mine.collection', Membership::COLLECTION_APPROVED);
            })
            ->leftJoin('memberships as pair', function ($join) use ($ids) {
                $join->on('pair.groupid', '=', 'theirs.groupid')
                    ->on('pair.userid', '!=', 'theirs.userid')
                    ->whereIn('pair.userid', $ids);
            })
            ->whereIn('theirs.userid', $ids)
            ->whereIn('theirs.role', [Membership::ROLE_MODERATOR, Membership::ROLE_OWNER])
            ->where(function ($q) {
                $q->whereNull('mine.id')
                    ->orWhere('mine.role', Membership::ROLE_MEMBER)
                    ->orWhere(fn ($q) => $q->where('mine.role', Membership::ROLE_MODERATOR)->where(
                        fn ($q) => $q->where('theirs.role', Membership::ROLE_OWNER)
                            ->orWhereNull('pair.id')
                            ->orWhereColumn('pair.role', '!=', 'theirs.role')
                    ));
            })
            ->exists();

        return !$notTheirsToGive
            && DB::table('memberships as mine')
                ->join('memberships as theirs', 'theirs.groupid', '=', 'mine.groupid')
                ->where('mine.userid', $volunteer->id)
                ->whereIn('mine.role', [Membership::ROLE_MODERATOR, Membership::ROLE_OWNER])
                ->whereIn('theirs.userid', $ids)
                ->distinct()
                ->count('theirs.userid') === 2;
    }

    /**
     * Tells the member the offer has combined their accounts: at the kept account's address, and
     * at the address the other account had, which is now on the kept account too.
     *
     * @return int how many emails were spooled
     */
    public function sendDone(User $kept, string $discardedEmail, EmailSpoolerService $spooler): int
    {
        $keptEmail = $kept->email_preferred ?? '';
        $addresses = array_values(array_unique(array_filter([$keptEmail, $discardedEmail])));
        $sent = 0;

        foreach ($addresses as $address) {
            $mail = new MergeDoneMail(
                recipientUserId: $kept->id,
                recipientEmail: $address,
                keptName: $kept->fullname ?: 'Freegle User',
                keptEmail: $this->obfuscateEmail($keptEmail),
            );

            $spooler->spool($mail, $address);
            $sent++;
        }

        return $sent;
    }

    /**
     * The day the merge happens if nobody says no, as members read it: "Wednesday 6 January".
     */
    public function mergeOn(string $asked): string
    {
        return Carbon::parse($asked)->addDays(self::WAIT_DAYS)
            ->setTimezone('Europe/London')
            ->format('l j F');
    }

    public function obfuscateEmail(string $email): string
    {
        if (!$email || !str_contains($email, '@')) {
            return $email;
        }

        [$local, $domain] = explode('@', $email, 2);

        if (strlen($local) <= 1) {
            return '*@' . $domain;
        }

        return $local[0] . str_repeat('*', strlen($local) - 1) . '@' . $domain;
    }
}
