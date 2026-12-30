<?php

namespace Tests\Unit\Support;

use App\Support\EmailConfirmKey;
use PHPUnit\Framework\TestCase;

/** The Go API parses these keys: TestParseEmailConfirmKey in iznik-server-go/user has the same examples. */
class EmailConfirmKeyTest extends TestCase
{
    public function test_a_key_is_the_member_the_purpose_and_random_text(): void
    {
        foreach ([7, 48291234, 4294967295] as $id) {
            foreach ([[false, 'a'], [true, 'j']] as [$mayJoin, $letter]) {
                $key = EmailConfirmKey::make($id, $mayJoin);

                $this->assertMatchesRegularExpression("/^{$id}{$letter}[0-9a-f]{20,}$/", $key);
                $this->assertSame(EmailConfirmKey::LENGTH, strlen($key));
                $this->assertNotSame($key, EmailConfirmKey::make($id, $mayJoin));
            }
        }
    }

    public function test_a_key_is_only_for_the_member_and_purpose_it_was_made_for(): void
    {
        $adds = '48291234a0123456789abcdef0123456';
        $joins = '48291234j0123456789abcdef0123456';

        $this->assertTrue(EmailConfirmKey::isFor($adds, 48291234, false));
        $this->assertTrue(EmailConfirmKey::isFor($joins, 48291234, true));
        $this->assertFalse(EmailConfirmKey::isFor($adds, 48291234, true));
        $this->assertFalse(EmailConfirmKey::isFor($joins, 48291234, false));
        $this->assertFalse(EmailConfirmKey::isFor($adds, 4829123, false));
        $this->assertFalse(EmailConfirmKey::isFor($adds, 482912341, false));
        $this->assertFalse(EmailConfirmKey::isFor('0123456789abcdef0123456789abcdef', 48291234, false));
    }
}
