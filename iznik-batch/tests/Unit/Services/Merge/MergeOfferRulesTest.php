<?php

namespace Tests\Unit\Services\Merge;

use App\Models\User;
use App\Services\Merge\MergeOfferRules;
use Tests\TestCase;

class MergeOfferRulesTest extends TestCase
{
    public function test_a_join_never_leaves_an_account_with_a_higher_system_role_than_the_member_doing_it(): void
    {
        $rules = new MergeOfferRules;
        $roles = [User::SYSTEMROLE_USER, User::SYSTEMROLE_MODERATOR, User::SYSTEMROLE_SUPPORT, User::SYSTEMROLE_ADMIN];

        foreach ($roles as $i => $mine) {
            foreach ($roles as $j => $theirs) {
                $me = $this->createTestUser(['systemrole' => $mine]);
                $other = $this->createTestUser(['systemrole' => $theirs]);

                $refusal = $rules->accountsRefusal($other->id, $me->id, $me->id);

                if ($j > $i) {
                    $this->assertSame('an account has a higher system role than the member joining them', $refusal, "{$mine} with {$theirs}");
                } else {
                    $this->assertNull($refusal, "{$mine} with {$theirs}");
                }

                // Without somebody doing it, as for an offer both members agree to, roles do not matter here.
                $this->assertNull($rules->accountsRefusal($other->id, $me->id));
            }
        }
    }
}
