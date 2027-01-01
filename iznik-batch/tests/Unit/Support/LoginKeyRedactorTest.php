<?php

namespace Tests\Unit\Support;

use App\Support\LoginKeyRedactor;
use PHPUnit\Framework\TestCase;

class LoginKeyRedactorTest extends TestCase
{
    public function test_the_key_in_an_unsubscribe_address_is_hidden(): void
    {
        $this->assertSame(
            'unsubscribe-12345-[redacted]-digest@users.ilovefreegle.org',
            LoginKeyRedactor::text('unsubscribe-12345-0123456789abcdef0123456789abcdef-digest@users.ilovefreegle.org'),
        );
        $this->assertSame(
            '<UNSUBSCRIBE-7-[redacted]-all@users.ilovefreegle.org>',
            LoginKeyRedactor::text('<UNSUBSCRIBE-7-ABCDEF0123-all@users.ilovefreegle.org>'),
        );
    }

    public function test_the_key_in_a_login_link_is_hidden(): void
    {
        $this->assertSame(
            'https://www.ilovefreegle.org/settings?u=11&k=[redacted]&src=forgotpass',
            LoginKeyRedactor::text('https://www.ilovefreegle.org/settings?u=11&k=abc123&src=forgotpass'),
        );
        $this->assertSame(
            'see /unsubscribe/22?k=[redacted] and /x?a=1&amp;k=[redacted]#top',
            LoginKeyRedactor::text('see /unsubscribe/22?k=def456 and /x?a=1&amp;k=ghi789#top'),
        );
        $this->assertSame(
            'https%3A%2F%2Fexample.com%2F%3Fu%3D1%26k%3D[redacted]%26src%3Dx',
            LoginKeyRedactor::text('https%3A%2F%2Fexample.com%2F%3Fu%3D1%26k%3Dabc%26src%3Dx'),
        );
    }

    public function test_the_same_links_as_the_api_hides_in_its_logs(): void
    {
        $key = '0123456789abcdef0123456789abcdef';
        foreach (['k', 'jwt', 'token', 'persistent', 'sso', 'sig', 'uid', 'partner', 'key', 'edittoken', 'proof', 'secret',
            'password', 'newpassword', 'rt', 'validatekey', 'confirmkey', 'api_key', 'apikey'] as $name) {
            $this->assertSame(
                "https://example.com/p?id=7&{$name}=[redacted]&src=x",
                LoginKeyRedactor::text("https://example.com/p?id=7&{$name}={$key}&src=x"),
            );
        }
        foreach (['settings/confirmmail', 'clearance/update', 'bulkoffer/update', 'one-click-unsubscribe/42'] as $path) {
            $this->assertSame(
                "see https://example.com/{$path}/[redacted]?src=x",
                LoginKeyRedactor::text("see https://example.com/{$path}/{$key}?src=x"),
            );
        }
    }

    public function test_a_secret_is_hidden_however_the_address_is_written(): void
    {
        $key = '0123456789abcdef0123456789abcdef';
        foreach (['?', '&', '&amp;', '\\u0026', '%3F', '%3f', '%26', '%253F', '%253f', '%2526'] as $sep) {
            foreach (['=', '%3D', '%3d', '%253D'] as $eq) {
                foreach (['k', 'uid', 'rt', 'jwt', 'newpassword'] as $name) {
                    $text = "https://example.com/x{$sep}{$name}{$eq}{$key}";
                    $this->assertStringNotContainsString($key, LoginKeyRedactor::text($text), $text);
                }
            }
        }
    }

    public function test_other_text_is_left_alone(): void
    {
        foreach ([
            'somegroup@groups.ilovefreegle.org',
            'unsubscribe-somegroup@groups.ilovefreegle.org',
            'https://www.ilovefreegle.org/browse?keyword=sofa&kind=offer',
            'https://www.ilovefreegle.org/browse?rank=3&walk=1&link=abc&sort=new',
            'OFFER: Sofa (Kendal)',
            '',
        ] as $text) {
            $this->assertSame($text, LoginKeyRedactor::text($text));
        }
    }

    public function test_every_string_in_nested_values_is_hidden_and_others_are_kept(): void
    {
        $this->assertSame(
            ['to' => 'unsubscribe-1-[redacted]-all@example.com', 'n' => 3, 'ok' => true, 'none' => null,
                'inner' => ['url' => 'https://example.com/?k=[redacted]']],
            LoginKeyRedactor::values(['to' => 'unsubscribe-1-abc-all@example.com', 'n' => 3, 'ok' => true, 'none' => null,
                'inner' => ['url' => 'https://example.com/?k=xyz']]),
        );
    }
}
