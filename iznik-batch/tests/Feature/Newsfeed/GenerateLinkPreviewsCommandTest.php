<?php

namespace Tests\Feature\Newsfeed;

use App\Services\NewsfeedLinkPreviewService;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Http;
use Tests\TestCase;

class GenerateLinkPreviewsCommandTest extends TestCase
{
    protected function setUp(): void
    {
        parent::setUp();
        // The command resolves the service from the container; bind one whose host resolution is
        // deterministic (there is no external DNS in tests) so the SSRF check runs for real against a
        // public IP rather than failing to resolve the test hostnames.
        $this->app->bind(NewsfeedLinkPreviewService::class, fn () => new class extends NewsfeedLinkPreviewService {
            protected function resolveHostIps(string $host): array
            {
                return filter_var($host, FILTER_VALIDATE_IP) ? [$host] : ['93.184.216.34'];
            }
        });
    }

    private function insertNewsfeed(array $attrs): void
    {
        DB::table('newsfeed')->insert(array_merge([
            'type'      => 'Message',
            'timestamp' => now(),
            'added'     => now(),
            'position'  => DB::raw("ST_GeomFromText('POINT(0 0)', 3857)"),
        ], $attrs));
    }

    public function test_runs_cleanly_with_empty_newsfeed(): void
    {
        Http::fake();

        $this->artisan('newsfeed:generate-link-previews')
            ->assertExitCode(0);

        Http::assertNothingSent();
    }

    public function test_skips_posts_without_urls(): void
    {
        Http::fake();

        $this->insertNewsfeed(['message' => 'No URLs in this post']);

        $this->artisan('newsfeed:generate-link-previews')
            ->assertExitCode(0);

        Http::assertNothingSent();
        $this->assertEquals(0, DB::table('link_previews')->count());
    }

    public function test_creates_preview_for_new_url(): void
    {
        $html = '<html><head>'
            . '<meta property="og:title" content="Test Title">'
            . '<meta property="og:description" content="Test Description">'
            . '<meta property="og:image" content="https://example.com/img.jpg">'
            . '</head><body></body></html>';

        Http::fake([
            'https://example.com/article' => Http::response($html, 200),
        ]);

        $this->insertNewsfeed(['message' => 'Check this out https://example.com/article']);

        $this->artisan('newsfeed:generate-link-previews')
            ->assertExitCode(0);

        $this->assertDatabaseHas('link_previews', [
            'url'         => 'https://example.com/article',
            'title'       => 'Test Title',
            'description' => 'Test Description',
            'image'       => 'https://example.com/img.jpg',
            'invalid'     => 0,
        ]);
    }

    public function test_skips_url_with_fresh_cache(): void
    {
        DB::table('link_previews')->insert([
            'url'       => 'https://cached.com/',
            'title'     => 'Cached',
            'retrieved' => now()->subDays(3),
            'invalid'   => 0,
        ]);

        Http::fake();

        $this->insertNewsfeed(['message' => 'Check https://cached.com/']);

        $this->artisan('newsfeed:generate-link-previews')
            ->assertExitCode(0);

        Http::assertNothingSent();
    }

    public function test_refreshes_expired_cache(): void
    {
        DB::table('link_previews')->insert([
            'url'       => 'https://stale.com/',
            'title'     => 'Old Title',
            'retrieved' => now()->subDays(8),
            'invalid'   => 0,
        ]);

        $html = '<html><head><meta property="og:title" content="New Title"></head><body></body></html>';
        Http::fake(['https://stale.com/' => Http::response($html, 200)]);

        $this->insertNewsfeed(['message' => 'Check https://stale.com/']);

        $this->artisan('newsfeed:generate-link-previews')
            ->assertExitCode(0);

        Http::assertSentCount(1);
    }

    public function test_marks_invalid_on_http_failure(): void
    {
        Http::fake(['https://broken.com/*' => Http::response('', 404)]);

        $this->insertNewsfeed(['message' => 'Check https://broken.com/page']);

        $this->artisan('newsfeed:generate-link-previews')
            ->assertExitCode(0);

        $this->assertDatabaseHas('link_previews', [
            'url'     => 'https://broken.com/page',
            'invalid' => 1,
        ]);
    }

    public function test_deduplicates_same_url_across_posts(): void
    {
        $html = '<html><head><title>Dedup Test</title></head><body></body></html>';
        Http::fake(['https://example.com/dup' => Http::response($html, 200)]);

        $this->insertNewsfeed(['message' => 'Post 1 https://example.com/dup']);
        $this->insertNewsfeed(['message' => 'Post 2 https://example.com/dup']);

        $this->artisan('newsfeed:generate-link-previews')
            ->assertExitCode(0);

        Http::assertSentCount(1);
        $this->assertEquals(1, DB::table('link_previews')->where('url', 'https://example.com/dup')->count());
    }

    public function test_ignores_newsfeed_posts_older_than_2_days(): void
    {
        Http::fake();

        $this->insertNewsfeed([
            'message'   => 'Old post https://old.example.com/',
            'timestamp' => now()->subDays(3),
            'added'     => now()->subDays(3),
        ]);

        $this->artisan('newsfeed:generate-link-previews')
            ->assertExitCode(0);

        Http::assertNothingSent();
        $this->assertEquals(0, DB::table('link_previews')->count());
    }

    public function test_dry_run_does_not_fetch_or_write(): void
    {
        Http::fake();

        $this->insertNewsfeed(['message' => 'Check this https://dryrun.example.com/page']);

        $this->artisan('newsfeed:generate-link-previews', ['--dry-run' => true])
            ->expectsOutputToContain('DRY RUN')
            ->assertExitCode(0);

        Http::assertNothingSent();
        $this->assertEquals(0, DB::table('link_previews')->count());
    }

    public function test_dry_run_skips_cached_urls(): void
    {
        Http::fake();

        DB::table('link_previews')->insert([
            'url'       => 'https://cached.com/',
            'title'     => 'Cached',
            'retrieved' => now()->subDays(2),
            'invalid'   => 0,
        ]);

        $this->insertNewsfeed(['message' => 'Check https://cached.com/']);

        $this->artisan('newsfeed:generate-link-previews', ['--dry-run' => true])
            ->expectsOutputToContain('Would fetch 0 link preview(s)')
            ->assertExitCode(0);

        Http::assertNothingSent();
    }

    public function test_upgrades_http_urls_to_https(): void
    {
        $html = '<html><head><meta property="og:title" content="HTTPS Test"></head><body></body></html>';
        Http::fake(['https://example.com/page' => Http::response($html, 200)]);

        $this->insertNewsfeed(['message' => 'Check http://example.com/page']);

        $this->artisan('newsfeed:generate-link-previews')
            ->assertExitCode(0);

        Http::assertSent(fn ($req) => $req->url() === 'https://example.com/page');
        $this->assertDatabaseHas('link_previews', [
            'url' => 'http://example.com/page',
        ]);
    }

    public function test_fetches_only_the_first_few_links_in_a_post(): void
    {
        Http::fake(['*' => Http::response('<html><head><title>T</title></head></html>', 200)]);

        $links = [];
        for ($i = 0; $i < 10; $i++) {
            $links[] = "https://site{$i}.example.com/";
        }
        $this->insertNewsfeed(['message' => implode(' ', $links)]);

        $this->artisan('newsfeed:generate-link-previews')->assertExitCode(0);

        Http::assertSentCount(NewsfeedLinkPreviewService::MAX_LINKS_PER_POST);
        $this->assertDatabaseHas('link_previews', ['url' => 'https://site0.example.com/']);
        $this->assertDatabaseMissing('link_previews', ['url' => 'https://site9.example.com/']);
    }

    public function test_stops_fetching_after_the_per_run_limit(): void
    {
        Http::fake(['*' => Http::response('<html><head><title>T</title></head></html>', 200)]);

        $perPost = NewsfeedLinkPreviewService::MAX_LINKS_PER_POST;
        $posts = intdiv(NewsfeedLinkPreviewService::MAX_FETCHES_PER_RUN, $perPost) + 2;
        for ($p = 0; $p < $posts; $p++) {
            $links = [];
            for ($i = 0; $i < $perPost; $i++) {
                $links[] = "https://p{$p}-l{$i}.example.com/";
            }
            $this->insertNewsfeed(['message' => implode(' ', $links)]);
        }

        $this->artisan('newsfeed:generate-link-previews')->assertExitCode(0);

        Http::assertSentCount(NewsfeedLinkPreviewService::MAX_FETCHES_PER_RUN);
    }
}
