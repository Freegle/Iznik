<?php

namespace Tests\Unit\Support;

use App\Support\EmailAddressText;
use PHPUnit\Framework\TestCase;

/** user.SameEmailAddress in the Go API has the same rule and the same examples. */
class EmailAddressTextTest extends TestCase
{
    public function test_capitals_spaces_and_invisible_characters_make_no_difference(): void
    {
        foreach ([
            'member@example.com',
            'Member@Example.COM',
            ' member@example.com ',
            "member@example.com\u{200f}",
            "mem\u{00ad}ber@example.com",
            "\u{00a0}member@example.com",
        ] as $written) {
            $this->assertTrue(EmailAddressText::same($written, 'member@example.com'), $written);
            $this->assertSame('member@example.com', strtolower(EmailAddressText::clean($written)));
        }
    }

    public function test_same_domain(): void
    {
        $this->assertTrue(EmailAddressText::sameDomain('a@Example.com', 'b@example.com'));
        $this->assertTrue(EmailAddressText::sameDomain('a@gmail.com', 'b@googlemail.com'));
        $this->assertFalse(EmailAddressText::sameDomain('a@example.co.uk', 'a@exampleco.uk'));
        $this->assertFalse(EmailAddressText::sameDomain('a@notgooglemail.com', 'a@notgmail.com'));
        $this->assertFalse(EmailAddressText::sameDomain('a@exámple.com', 'a@example.com'));
        $this->assertFalse(EmailAddressText::sameDomain('nobody', 'nobody'));
    }

    public function test_addresses_the_database_treats_as_equal_can_be_different(): void
    {
        foreach ([
            ['member@example.com', "member@ex\u{00e1}mple.com"],
            ['member@example.com', "m\u{00e9}mber@example.com"],
            ['strasse@example.com', "stra\u{00df}e@example.com"],
            ['kelvin@example.com', "\u{212a}elvin@example.com"],
            ['mem.ber@example.com', 'member@example.com'],
            ['member@example.com', 'member@examplecom'],
            ['', ''],
        ] as [$a, $b]) {
            $this->assertFalse(EmailAddressText::same($a, $b), "{$a} and {$b}");
            $this->assertFalse(EmailAddressText::same($b, $a), "{$b} and {$a}");
        }
    }
}
