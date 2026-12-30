<?php

namespace Tests\Unit\Services\Merge;

use App\Services\Merge\MergeOfferKeys;
use Tests\TestCase;

class MergeOfferKeysTest extends TestCase
{
    // The same worked example is in iznik-server-go's TestLinkKeyWorkedExample: PHP makes these
    // keys and Go checks them, so the two must agree exactly.
    public function test_worked_example_matches_the_go_api(): void
    {
        $secret = '0123456789abcdef0123456789abcdef';

        $this->assertSame('ca5a18f2aef6f1c269074e34e1bfb172', MergeOfferKeys::forAccount($secret, 42, 1001));
        $this->assertSame('7e68158edd72c15d2371561dfdb78d15', MergeOfferKeys::forAccount($secret, 42, 1002));
        $this->assertSame('46efe27eb15321fbfc9cc31eb4fb9a80', MergeOfferKeys::forBatch($secret, 42));
    }

    public function test_each_account_link_carries_its_own_key_and_never_the_secret(): void
    {
        $secret = '0123456789abcdef0123456789abcdef';

        $link = MergeOfferKeys::link(42, $secret, 1001);

        $this->assertSame(config('freegle.sites.user') . '/merge?id=42&uid=ca5a18f2aef6f1c269074e34e1bfb172', $link);
        $this->assertStringNotContainsString($secret, $link);
        $this->assertNotSame($link, MergeOfferKeys::link(42, $secret, 1002));
    }
}
