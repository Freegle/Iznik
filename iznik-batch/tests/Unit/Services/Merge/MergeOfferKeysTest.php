<?php

namespace Tests\Unit\Services\Merge;

use App\Services\Merge\MergeOfferKeys;
use Illuminate\Support\Facades\DB;
use Tests\TestCase;

class MergeOfferKeysTest extends TestCase
{
    // The same worked example is in iznik-server-go's TestLinkKeyWorkedExample: PHP makes these
    // keys and Go checks them, so the two must agree exactly.
    public function test_worked_example_matches_the_go_api(): void
    {
        $secret = '0123456789abcdef0123456789abcdef';

        $this->assertSame('ca5a18f2aef6f1c269074e34e1bfb172', MergeOfferKeys::key($secret, 42, '1001'));
        $this->assertSame('7e68158edd72c15d2371561dfdb78d15', MergeOfferKeys::key($secret, 42, '1002'));
        $this->assertSame('46efe27eb15321fbfc9cc31eb4fb9a80', MergeOfferKeys::key($secret, 42, 'complete'));
    }

    public function test_each_account_link_carries_its_own_key_and_never_the_secret(): void
    {
        $secret = bin2hex(random_bytes(16));
        $id = $this->offer(['secret' => $secret]);

        $link = MergeOfferKeys::link($id, 1001);

        $this->assertSame(config('freegle.sites.user') . "/merge?id={$id}&uid=" . MergeOfferKeys::key($secret, $id, '1001'), $link);
        $this->assertStringNotContainsString($secret, $link);
        $this->assertNotSame($link, MergeOfferKeys::link($id, 1002));
        $this->assertSame(MergeOfferKeys::key($secret, $id, 'complete'), MergeOfferKeys::forBatch($id));
    }

    // Both accounts of an older offer were sent merges.uid itself, so no key is made from it.
    public function test_an_older_offer_gets_a_secret_of_its_own_the_first_time_it_needs_one(): void
    {
        $uid = bin2hex(random_bytes(16));
        $id = $this->offer(['uid' => $uid]);

        $key = MergeOfferKeys::forAccount($id, 1001);

        $secret = DB::table('merges')->where('id', $id)->value('secret');
        $this->assertSame(32, strlen($secret));
        $this->assertNotSame($uid, $secret);
        $this->assertSame(MergeOfferKeys::key($secret, $id, '1001'), $key);
        $this->assertNotSame(MergeOfferKeys::key($uid, $id, '1001'), $key);
        $this->assertSame($key, MergeOfferKeys::forAccount($id, 1001), 'the secret is made once');
    }

    public function test_there_is_no_key_for_an_offer_that_does_not_exist(): void
    {
        $this->expectException(\RuntimeException::class);

        MergeOfferKeys::forBatch(PHP_INT_MAX);
    }

    private function offer(array $extra): int
    {
        return DB::table('merges')->insertGetId(array_merge(['user1' => 1001, 'user2' => 1002, 'offeredby' => 1001], $extra));
    }
}
