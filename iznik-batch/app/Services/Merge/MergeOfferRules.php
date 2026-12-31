<?php

namespace App\Services\Merge;

use App\Models\User;

/**
 * Who may be merged by an offer. The Go API's merge Accept is the authority and enforces
 * these itself; merges:remind checks them first so it can say why an offer was left alone.
 */
class MergeOfferRules
{
    /**
     * Why the two accounts must not be merged, or null when they may be. $doneBy is the member who would
     * join them, when it is one member's doing (confirming an address another account has): a join
     * keeps the higher system role, so neither account may have a higher one than theirs, as in the Go
     * API's MayMergeAccounts. An offer has no such member, because both accounts must agree.
     */
    public function accountsRefusal(int $id1, int $id2, ?int $doneBy = null): ?string
    {
        if ($id1 === $id2) {
            return 'the two accounts are the same';
        }

        $u1 = User::find($id1);
        $u2 = User::find($id2);

        if (!$u1 || !$u2) {
            return 'one of the accounts no longer exists';
        }

        if ($u1->isTrashNothingAccount() || $u2->isTrashNothingAccount()) {
            return 'a TrashNothing account is never merged';
        }

        // Neither is a TrashNothing account, but either can hold a TrashNothing address that is
        // not its preferred one. MergeUsersTx refuses two different usernames, so this does too.
        if (count(array_unique(array_merge($u1->tnUsernames(), $u2->tnUsernames()))) > 1) {
            return 'the accounts hold two different TrashNothing usernames';
        }

        if ($this->optedOutOfMerging($u1) || $this->optedOutOfMerging($u2)) {
            return 'an account has opted out of merging';
        }

        if ($doneBy !== null) {
            $doer = User::find($doneBy);

            if (!$doer || max(self::systemRoleRank($u1), self::systemRoleRank($u2)) > self::systemRoleRank($doer)) {
                return 'an account has a higher system role than the member joining them';
            }
        }

        return null;
    }

    /** How much access a system role gives, lowest first, as systemRoleRank in the Go API. */
    public static function systemRoleRank(User $user): int
    {
        return (int) array_search($user->systemrole, [User::SYSTEMROLE_USER, User::SYSTEMROLE_MODERATOR, User::SYSTEMROLE_SUPPORT, User::SYSTEMROLE_ADMIN], true);
    }

    /**
     * Same reading as the Go API: only an explicit falsy canmerge opts out.
     */
    public function optedOutOfMerging(User $user): bool
    {
        $value = ($user->settings ?? [])['canmerge'] ?? true;

        if (is_string($value)) {
            return in_array($value, ['', '0', 'false'], true);
        }

        return $value === false || $value === 0 || $value === 0.0;
    }

    /**
     * Whether we must not email the member: email turned off, bouncing, or the account deleted.
     */
    public function emailOff(User $user): bool
    {
        $simple = ($user->settings ?? [])['simplemail'] ?? null;

        return $simple === User::SIMPLE_MAIL_NONE || (int) $user->bouncing !== 0 || $user->deleted !== null;
    }
}
