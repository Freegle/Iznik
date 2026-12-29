<?php

namespace Tests\Feature\Integrations;

use App\Services\WhatJobsService;
use Illuminate\Foundation\Testing\DatabaseTransactions;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Http;
use PHPUnit\Framework\Attributes\Test;
use Tests\TestCase;

class SyncWhatJobsCommandTest extends TestCase
{
    use DatabaseTransactions;

    // -----------------------------------------------------------------
    // Helpers
    // -----------------------------------------------------------------

    private function makeIcal(): string
    {
        // Not used — this test uses inline XML, not iCal
        return '';
    }

    private function serviceWithFeeds(string $feed1Xml, string $feed2Xml = ''): WhatJobsService
    {
        $tmp1 = $this->writeTmpXml($feed1Xml);
        $tmp2 = $feed2Xml ? $this->writeTmpXml($feed2Xml) : null;

        return new class($tmp1, $tmp2) extends WhatJobsService {
            public function __construct(private string $file1, private ?string $file2) {}
            protected function downloadFeed(string $url): ?string
            {
                return $url === 'feed1' ? $this->file1 : $this->file2;
            }
            public function sync(bool $dryRun = false): array
            {
                $srid = config('freegle.srid', 3857);
                $geocodeCache = [];
                // Match production sync(): feed1 → format 1, feed2 → format 2.
                // parseFeed is now a generator; stream both feeds through
                // insertJobs() so peak memory is O(BATCH_SIZE) instead of O(all).
                $stream = function () use (&$geocodeCache): \Generator {
                    yield from $this->parseFeed($this->file1, 1, $geocodeCache);
                    if ($this->file2) {
                        yield from $this->parseFeed($this->file2, 2, $geocodeCache);
                    }
                };
                if ($dryRun) {
                    $total = 0;
                    foreach ($stream() as $_) { $total++; }
                    return ['total' => $total, 'inserted' => 0, 'dry_run' => true];
                }
                $this->prepareTempTable();
                $inserted = $this->insertJobs($stream(), $srid);
                $this->swapTables();
                return ['total' => $inserted, 'inserted' => $inserted, 'dry_run' => false];
            }
        };
    }

    private function writeTmpXml(string $xml): string
    {
        $tmp = tempnam(sys_get_temp_dir(), 'whatjobs_test_') . '.xml';
        file_put_contents($tmp, $xml);
        return $tmp;
    }

    /**
     * Seed $count rows into the live jobs table, 500 to a statement.
     */
    private function seedLiveJobs(string $prefix, int $count, string $geom, int $srid): void
    {
        foreach (array_chunk(range(0, $count - 1), 500) as $chunk) {
            $placeholders = implode(',', array_fill(0, count($chunk), '(?,?,ST_GeomFromText(?,?),1,0)'));
            $bindings = [];
            foreach ($chunk as $i) {
                array_push($bindings, "$prefix-$i", 'Test', $geom, $srid);
            }
            DB::statement("INSERT INTO jobs (job_reference,title,geometry,visible,clickability) VALUES $placeholders", $bindings);
        }
    }

    private function makeFeedXml(array $jobs): string
    {
        $nodes = '';
        foreach ($jobs as $j) {
            $ref   = htmlspecialchars($j['job_reference'] ?? 'ref-1');
            $title = htmlspecialchars($j['title'] ?? 'Test Job');
            $city  = htmlspecialchars($j['city'] ?? 'Leeds');
            $state = htmlspecialchars($j['state'] ?? 'West Yorkshire');
            $country = htmlspecialchars($j['country'] ?? 'UK');
            $cpc   = $j['cpc'] ?? '0.50';
            $url   = htmlspecialchars($j['url'] ?? 'https://example.com/job/1');
            $body  = htmlspecialchars($j['body'] ?? 'A test job.');
            $cat   = htmlspecialchars($j['category'] ?? 'IT');
            $posted = $j['posted_at'] ?? date('Y-m-d\TH:i:s', strtotime('-1 day'));
            $nodes .= "<job>
                <job_reference>$ref</job_reference>
                <title>$title</title>
                <city>$city</city>
                <state>$state</state>
                <country>$country</country>
                <cpc>$cpc</cpc>
                <url>$url</url>
                <body>$body</body>
                <category>$cat</category>
                <posted_at>$posted</posted_at>
            </job>";
        }
        return "<?xml version=\"1.0\"?><jobs><listing>$nodes</listing></jobs>";
    }

    // -----------------------------------------------------------------
    // canonicalJobTitle — pure-logic unit tests
    // -----------------------------------------------------------------

    #[Test]
    public function test_canonical_job_title_exact_match(): void
    {
        $svc = new WhatJobsService();
        $this->assertSame('Chef', $svc->canonicalJobTitle('Chef'));
        $this->assertSame('Chef', $svc->canonicalJobTitle('Chef - London'));
    }

    #[Test]
    public function test_canonical_job_title_keyword_match(): void
    {
        $svc = new WhatJobsService();
        $this->assertSame('HGV Class 1 Driver', $svc->canonicalJobTitle('Senior HGV Class 1 Driver needed'));
        $this->assertSame('Software Engineer', $svc->canonicalJobTitle('Graduate Software Engineer'));
    }

    #[Test]
    public function test_canonical_job_title_no_match_returns_null(): void
    {
        $svc = new WhatJobsService();
        $this->assertNull($svc->canonicalJobTitle('Unicorn Wrangler'));
        $this->assertNull($svc->canonicalJobTitle(null));
    }

    // -----------------------------------------------------------------
    // parseFeed — XML parsing
    // -----------------------------------------------------------------

    #[Test]
    public function test_parse_feed_keeps_a_job_that_pays_little(): void
    {
        // There is no minimum cost per click.
        $xml = $this->makeFeedXml([['job_reference' => 'low-cpc', 'cpc' => '0.05']]);
        $tmp = $this->writeTmpXml($xml);
        $cache = [];
        // parseFeed is a Generator — materialise to an array for assertEmpty().
        $jobs = iterator_to_array((new WhatJobsService())->parseFeed($tmp, 2, $cache));
        @unlink($tmp);
        $this->assertSame(['low-cpc'], array_column($jobs, 'job_reference'));
    }

    #[Test]
    public function test_parse_feed_skips_old_jobs(): void
    {
        $xml = $this->makeFeedXml([['job_reference' => 'old', 'posted_at' => date('Y-m-d', strtotime('-30 days'))]]);
        $tmp = $this->writeTmpXml($xml);
        $cache = [];
        $jobs = iterator_to_array((new WhatJobsService())->parseFeed($tmp, 2, $cache));
        @unlink($tmp);
        $this->assertEmpty($jobs);
    }

    #[Test]
    public function test_parse_feed_skips_when_geocode_fails(): void
    {
        // No geocoder configured — all geocodes return null
        config(['freegle.geocoder' => '']);
        $xml   = $this->makeFeedXml([['job_reference' => 'no-geo', 'city' => 'UnknownCity', 'state' => '', 'country' => 'UK']]);
        $tmp   = $this->writeTmpXml($xml);
        $cache = [];
        $jobs  = iterator_to_array((new WhatJobsService())->parseFeed($tmp, 2, $cache));
        @unlink($tmp);
        $this->assertEmpty($jobs);
    }

    // -----------------------------------------------------------------
    // boxPoly helper
    // -----------------------------------------------------------------

    #[Test]
    public function test_box_poly_format(): void
    {
        $wkt = WhatJobsService::boxPoly(51.5, -0.1, 51.6, 0.0);
        $this->assertStringStartsWith('POLYGON((', $wkt);
        $this->assertStringContainsString('-0.1 51.5', $wkt);
    }

    // -----------------------------------------------------------------
    // dry-run mode
    // -----------------------------------------------------------------

    // -----------------------------------------------------------------
    // SyncWhatJobsCommand — artisan command level
    // -----------------------------------------------------------------

    #[Test]
    public function test_command_reports_inserted_jobs(): void
    {
        $this->mock(WhatJobsService::class)
            ->shouldReceive('sync')
            ->with(false)
            ->once()
            ->andReturn(['total' => 5, 'inserted' => 3, 'dry_run' => false]);

        $this->artisan('integrations:sync-whatjobs')
            ->expectsOutputToContain('Inserted 3 of 5 parsed jobs.')
            ->assertExitCode(0);
    }

    #[Test]
    public function test_command_fails_when_the_swap_is_refused(): void
    {
        // A refused swap leaves the site showing the previous feed, so the Cron Jobs tab must go
        // red at once. On 26 November 2026 five refusals in a row exited 0 and nobody saw them.
        $this->mock(WhatJobsService::class)
            ->shouldReceive('sync')
            ->with(false)
            ->once()
            ->andReturn(['total' => 2, 'inserted' => 0, 'skipped_swap' => true, 'existing' => 500]);

        $this->artisan('integrations:sync-whatjobs')
            ->expectsOutputToContain('Refused to replace the jobs table')
            ->assertFailed();
    }

    #[Test]
    public function test_command_says_a_refusal_with_no_jobs_is_a_failed_download(): void
    {
        $this->mock(WhatJobsService::class)
            ->shouldReceive('sync')
            ->with(false)
            ->once()
            ->andReturn(['total' => 0, 'inserted' => 0, 'skipped_swap' => true, 'existing' => 500]);

        $this->artisan('integrations:sync-whatjobs')
            ->expectsOutputToContain('the download failed or the feed was empty')
            ->assertFailed();
    }

    #[Test]
    public function test_command_dry_run_outputs_dry_run_prefix(): void
    {
        // No feeds configured in the test environment, so the real service parses 0 jobs.
        // Verifies that --dry-run mode produces the [DRY RUN] prefix and "Would insert" format.
        $this->artisan('integrations:sync-whatjobs', ['--dry-run' => true])
            ->expectsOutputToContain('[DRY RUN] Parsing WhatJobs feeds')
            ->expectsOutputToContain('[DRY RUN] Would insert')
            ->assertExitCode(0);
    }

    // -----------------------------------------------------------------
    // dry-run mode
    // -----------------------------------------------------------------

    #[Test]
    public function test_dry_run_does_not_create_table(): void
    {
        DB::statement('DROP TABLE IF EXISTS jobs_new');

        // Build a service with pre-geocoded jobs (inject via geocode cache)
        $geom = WhatJobsService::boxPoly(53.8, -1.55, 53.9, -1.45);
        $xml  = $this->makeFeedXml([['job_reference' => 'j1', 'city' => 'Leeds', 'state' => 'West Yorkshire', 'country' => 'UK']]);
        $svc  = new class($xml, $geom) extends WhatJobsService {
            public function __construct(private string $xml, private string $geom) {}
            public function geocodeCityState(string $city, string $state, string $country, array &$cache, string $zip = ''): ?array
            {
                return [53.8, -1.55, 53.9, -1.45, $this->geom];
            }
            public function sync(bool $dryRun = false): array
            {
                $tmp   = tempnam(sys_get_temp_dir(), 'whatjobs_dr_');
                file_put_contents($tmp, $this->xml);
                $cache = [];
                // parseFeed is a Generator; materialise for this single-feed
                // test so we can both count and re-use across dryRun/real paths.
                $jobs  = iterator_to_array($this->parseFeed($tmp, 2, $cache));
                @unlink($tmp);
                if ($dryRun) {
                    return ['total' => count($jobs), 'inserted' => 0, 'dry_run' => true];
                }
                $this->prepareTempTable();
                $inserted = $this->insertJobs($jobs);
                $this->swapTables();
                return ['total' => count($jobs), 'inserted' => $inserted, 'dry_run' => false];
            }
        };

        $result = $svc->sync(true);

        $this->assertTrue($result['dry_run']);
        $this->assertEquals(0, $result['inserted']);
        $this->assertFalse(
            DB::select("SHOW TABLES LIKE 'jobs_new'") !== [],
            'jobs_new should not exist after dry-run'
        );
    }

    #[Test]
    public function test_sync_dry_run_covers_real_sync_method(): void
    {
        $geom = WhatJobsService::boxPoly(53.8, -1.55, 53.9, -1.45);
        $xml  = $this->makeFeedXml([
            ['job_reference' => 'sync-dr-1', 'city' => 'Leeds', 'state' => 'West Yorkshire', 'country' => 'UK'],
            ['job_reference' => 'sync-dr-2', 'city' => 'Leeds', 'state' => 'West Yorkshire', 'country' => 'UK'],
        ]);

        $svc = new class($xml, $geom) extends WhatJobsService {
            public function __construct(private string $xml, private string $geom) {}
            protected function downloadFeed(string $url): ?string
            {
                $tmp = tempnam(sys_get_temp_dir(), 'whatjobs_sdr_');
                file_put_contents($tmp, $this->xml);
                return $tmp;
            }
            public function geocodeCityState(string $city, string $state, string $country, array &$cache, string $zip = ''): ?array
            {
                return [53.8, -1.55, 53.9, -1.45, $this->geom];
            }
        };

        // makeFeedXml produces format-2 (clickcast) XML, so wire it as feed2.
        config(['freegle.whatjobs.feed1' => null, 'freegle.whatjobs.feed2' => 'http://fake-feed2-url']);

        $result = $svc->sync(true);

        $this->assertTrue($result['dry_run']);
        $this->assertEquals(2, $result['total']);
        $this->assertEquals(0, $result['inserted']);
    }

    #[Test]
    public function test_sync_refuses_to_swap_when_zero_jobs_parsed(): void
    {
        // Pre-seed the live jobs table with rows that must not be wiped.
        $srid = config('freegle.srid', 3857);
        $geom = WhatJobsService::boxPoly(53.8, -1.55, 53.9, -1.45);
        $before = DB::table('jobs')->count();
        for ($i = 0; $i < 5; $i++) {
            DB::statement(
                'INSERT INTO jobs (job_reference,title,geometry,visible,clickability)
                 VALUES (?,?,ST_GeomFromText(?,?),1,0)',
                ["guard-zero-$i", 'Test', $geom, $srid]
            );
        }

        $svc = new class extends WhatJobsService {
            protected function downloadFeed(string $url): ?string
            {
                return null; // Simulate 429 / empty
            }
            public function swapTables(): void
            {
                throw new \RuntimeException('swapTables must not be called when 0 jobs parsed');
            }
            public function analyseClickability(): void {}
            public function updateClickability(): void {}
        };

        config(['freegle.whatjobs.feed1' => 'http://fake-feed1', 'freegle.whatjobs.feed2' => 'http://fake-feed2']);

        $result = $svc->sync(false);

        $this->assertSame(0, $result['total']);
        $this->assertTrue($result['skipped_swap'] ?? false);
        $this->assertSame($before + 5, DB::table('jobs')->count(), 'jobs table must not be wiped');

        DB::table('jobs')->where('job_reference', 'like', 'guard-zero-%')->delete();
    }

    #[Test]
    public function test_sync_refuses_to_swap_a_feed_under_the_floor(): void
    {
        // A failed download or a feed that parses to almost nothing must not replace the table.
        config(['freegle.whatjobs.min_swap_jobs' => 5]);
        $srid = config('freegle.srid', 3857);
        $geom = WhatJobsService::boxPoly(53.8, -1.55, 53.9, -1.45);
        $before = DB::table('jobs')->count();
        $this->seedLiveJobs('guard-drop', 10, $geom, $srid);

        $xml = $this->makeFeedXml([
            ['job_reference' => 'guard-new-1', 'city' => 'Leeds', 'state' => 'West Yorkshire', 'country' => 'UK'],
            ['job_reference' => 'guard-new-2', 'city' => 'Leeds', 'state' => 'West Yorkshire', 'country' => 'UK'],
        ]);

        $svc = new class($xml, $geom) extends WhatJobsService {
            public function __construct(private string $xml, private string $geom) {}
            protected function downloadFeed(string $url): ?string
            {
                $tmp = tempnam(sys_get_temp_dir(), 'whatjobs_grd_');
                file_put_contents($tmp, $this->xml);
                return $tmp;
            }
            public function geocodeCityState(string $city, string $state, string $country, array &$cache, string $zip = ''): ?array
            {
                return [53.8, -1.55, 53.9, -1.45, $this->geom];
            }
            public function swapTables(): void
            {
                throw new \RuntimeException('swapTables must not be called for a feed under the floor');
            }
            public function analyseClickability(): void {}
            public function updateClickability(): void {}
        };

        config(['freegle.whatjobs.feed1' => null, 'freegle.whatjobs.feed2' => 'http://fake-feed2']);

        $result = $svc->sync(false);

        $this->assertSame(2, $result['total']);
        $this->assertTrue($result['skipped_swap'] ?? false);
        $this->assertSame($before + 10, DB::table('jobs')->count(), 'jobs table must not be wiped');

        DB::table('jobs')->where('job_reference', 'like', 'guard-drop-%')->delete();
    }

    #[Test]
    public function test_sync_swaps_a_complete_feed_far_smaller_than_the_live_table(): void
    {
        // WhatJobs publishes complete feeds of very different sizes: from 24 November to
        // 2 December 2026 the kept count ran from 45,581 to 894,795, a twentieth. A complete smaller
        // feed is the current one and must replace the table however large the last one was, or
        // the site keeps showing postings WhatJobs no longer pay for. Only a feed under the
        // absolute floor is refused.
        config(['freegle.whatjobs.min_swap_jobs' => 10]);
        Http::fake(['*/v1/jobs/rebuild' => Http::response(['status' => 'rebuilding'], 200)]);
        DB::statement('DROP TABLE IF EXISTS jobs_new');

        $srid = config('freegle.srid', 3857);
        $geom = WhatJobsService::boxPoly(53.8, -1.55, 53.9, -1.45);
        $this->seedLiveJobs('guard-small', 1100, $geom, $srid);
        $liveRows = DB::table('jobs')->count();

        // Under a twentieth of the live table, as on 2 December 2026, and over the floor.
        $feedSize = 20;
        $this->assertLessThan($liveRows / 20, $feedSize);
        $jobs = [];
        for ($i = 0; $i < $feedSize; $i++) {
            $jobs[] = ['job_reference' => "guard-small-new-$i", 'city' => 'Leeds', 'state' => 'West Yorkshire', 'country' => 'UK'];
        }
        $xml = $this->makeFeedXml($jobs);

        $svc = new class($xml, $geom) extends WhatJobsService {
            public bool $swapped = false;
            public function __construct(private string $xml, private string $geom) {}
            protected function downloadFeed(string $url): ?string
            {
                $tmp = tempnam(sys_get_temp_dir(), 'whatjobs_small_');
                file_put_contents($tmp, $this->xml);
                return $tmp;
            }
            public function geocodeCityState(string $city, string $state, string $country, array &$cache, string $zip = ''): ?array
            {
                return [53.8, -1.55, 53.9, -1.45, $this->geom];
            }
            public function swapTables(): void
            {
                $this->swapped = true;
            }
            public function analyseClickability(): void {}
            public function updateClickability(): void {}
        };

        config(['freegle.whatjobs.feed1' => null, 'freegle.whatjobs.feed2' => 'http://fake-feed2']);

        $result = $svc->sync(false);

        $this->assertTrue($svc->swapped, 'a complete feed a twentieth the size of the live table is swapped in');
        $this->assertArrayNotHasKey('skipped_swap', $result);
        $this->assertSame($feedSize, $result['inserted']);

        DB::table('jobs')->where('job_reference', 'like', 'guard-small-%')->delete();
        DB::statement('DROP TABLE IF EXISTS jobs_new');
    }

    #[Test]
    public function test_sync_non_dry_run_inserts_into_jobs_new(): void
    {
        DB::statement('DROP TABLE IF EXISTS jobs_new');

        // A real swap must trigger a KNN "jobs" index rebuild so the spatial
        // index doesn't keep serving stale ids after the table swap.
        Http::fake(['*/v1/jobs/rebuild' => Http::response(['status' => 'rebuilding'], 200)]);

        $geom = WhatJobsService::boxPoly(53.8, -1.55, 53.9, -1.45);
        $xml  = $this->makeFeedXml([
            ['job_reference' => 'sync-e2e-1', 'city' => 'Leeds', 'state' => 'West Yorkshire', 'country' => 'UK'],
        ]);

        $svc = new class($xml, $geom) extends WhatJobsService {
            public function __construct(private string $xml, private string $geom) {}
            protected function downloadFeed(string $url): ?string
            {
                $tmp = tempnam(sys_get_temp_dir(), 'whatjobs_ndr_');
                file_put_contents($tmp, $this->xml);
                return $tmp;
            }
            public function geocodeCityState(string $city, string $state, string $country, array &$cache, string $zip = ''): ?array
            {
                return [53.8, -1.55, 53.9, -1.45, $this->geom];
            }
            // Prevent destructive DDL in tests
            public function swapTables(): void {}
            public function analyseClickability(): void {}
            public function updateClickability(): void {}
        };

        // makeFeedXml produces format-2 (clickcast) XML, so wire it as feed2.
        config(['freegle.whatjobs.feed1' => null, 'freegle.whatjobs.feed2' => 'http://fake-feed2-url']);

        // One job is under the real floor (MIN_SWAP_JOBS); this test is about the insert.
        config(['freegle.whatjobs.min_swap_jobs' => 1]);

        $result = $svc->sync(false);

        $this->assertFalse($result['dry_run']);
        $this->assertEquals(1, $result['total']);
        $this->assertEquals(1, $result['inserted']);
        $this->assertEquals(1, DB::table('jobs_new')->where('job_reference', 'sync-e2e-1')->count());

        Http::assertSent(fn ($request) => str_ends_with($request->url(), '/v1/jobs/rebuild')
            && $request->method() === 'POST');

        DB::statement('DROP TABLE IF EXISTS jobs_new');
    }
}
