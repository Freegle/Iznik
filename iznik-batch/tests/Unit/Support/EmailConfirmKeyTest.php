<?php

namespace Tests\Unit\Support;

use App\Support\EmailConfirmKey;
use PHPUnit\Framework\TestCase;

/** The Go API parses these keys: TestParseEmailConfirmKey in iznik-server-go/user has the same examples. */
class EmailConfirmKeyTest extends TestCase
{
    public function test_a_key_is_the_member_the_account_with_the_address_and_random_text(): void
    {
        foreach ([[7, 0, false, 'a'], [48291234, 0, false, 'a'], [48291234, 51234567, true, 'j'], [48291234, 51234567, false, 'a'],
            [999999999, 999999999, true, 'j'], [4294967295, 0, false, 'a']] as [$id, $holder, $joins, $letter]) {
            $key = EmailConfirmKey::make($id, $holder, $joins);

            $this->assertMatchesRegularExpression("/^{$id}{$letter}{$holder}-[0-9a-z]{12,}$/", $key);
            $this->assertSame(EmailConfirmKey::LENGTH, strlen($key));
            $this->assertNotSame($key, EmailConfirmKey::make($id, $holder, $joins));
        }
    }

    public function test_a_key_with_nobody_holding_the_address_never_joins(): void
    {
        $this->assertStringStartsWith('7a0-', EmailConfirmKey::make(7, 0, true));
    }

    public function test_a_key_with_too_little_random_text_is_not_made(): void
    {
        $this->expectException(\LengthException::class);
        EmailConfirmKey::make(4294967295, 4294967295, true);
    }

    public function test_a_key_is_only_for_the_member_and_account_it_was_made_for(): void
    {
        $adds = '48291234a0-0123456789abcdefghijk';
        $joins = '48291234j51234567-0123456789abcd';
        $moves = '48291234a51234567-0123456789abcd';

        $this->assertTrue(EmailConfirmKey::isFor($moves, 48291234, 51234567, false));
        $this->assertFalse(EmailConfirmKey::isFor($moves, 48291234, 51234567, true));
        $this->assertFalse(EmailConfirmKey::isFor($joins, 48291234, 51234567, false));
        $this->assertTrue(EmailConfirmKey::isFor($adds, 48291234, 0, false));
        $this->assertTrue(EmailConfirmKey::isFor($joins, 48291234, 51234567, true));
        $this->assertFalse(EmailConfirmKey::isFor($adds, 48291234, 51234567, false));
        $this->assertFalse(EmailConfirmKey::isFor($joins, 48291234, 0, true));
        $this->assertFalse(EmailConfirmKey::isFor($joins, 48291234, 5123456, true));
        $this->assertFalse(EmailConfirmKey::isFor($joins, 48291234, 512345678, true));
        $this->assertFalse(EmailConfirmKey::isFor($adds, 4829123, 0, false));
        $this->assertFalse(EmailConfirmKey::isFor($adds, 482912341, 0, false));
        $this->assertFalse(EmailConfirmKey::isFor('0123456789abcdef0123456789abcdef', 48291234, 0, false));
    }
}
