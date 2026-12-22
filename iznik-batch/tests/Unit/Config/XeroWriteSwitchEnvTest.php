<?php

namespace Tests\Unit\Config;

use Tests\TestCase;

/**
 * XERO_WRITE_DONATIONS puts money into users_donations, so only the value 1 or the word true turns
 * it on. The docs say to leave it "off", and a bare (bool) cast reads the word "off" as true. Other
 * tests set the config directly and cannot catch a wrong cast; this one loads config/freegle.php
 * with the variable set where Laravel's env() reads it, and puts every one back afterwards.
 */
class XeroWriteSwitchEnvTest extends TestCase
{
    private const NAME = 'XERO_WRITE_DONATIONS';

    /** The switch as config/freegle.php resolves it with the variable set to $value, or removed when null. */
    private function switchWith(?string $value): mixed
    {
        $saved = [$_ENV[self::NAME] ?? null, $_SERVER[self::NAME] ?? null, getenv(self::NAME)];

        try {
            $this->setVariable($value, $value, $value ?? false);

            return (require base_path('config/freegle.php'))['xero']['write_donations'];
        } finally {
            $this->setVariable(...$saved);
        }
    }

    private function setVariable(?string $env, ?string $server, string|false $getenv): void
    {
        $getenv === false ? putenv(self::NAME) : putenv(self::NAME . '=' . $getenv);
        unset($_ENV[self::NAME], $_SERVER[self::NAME]);
        if ($env !== null) {
            $_ENV[self::NAME] = $env;
        }
        if ($server !== null) {
            $_SERVER[self::NAME] = $server;
        }
    }

    public function test_only_one_or_true_turns_writing_on(): void
    {
        foreach (['1', 'true', 'TRUE'] as $on) {
            $this->assertTrue($this->switchWith($on), "'$on' turns it on");
        }
        foreach (['off', 'no', '0', 'false', '', '   ', 'yes', 'on', '2'] as $off) {
            $this->assertFalse($this->switchWith($off), "'$off' leaves it off");
        }
        $this->assertFalse($this->switchWith(null), 'unset leaves it off');
    }
}
