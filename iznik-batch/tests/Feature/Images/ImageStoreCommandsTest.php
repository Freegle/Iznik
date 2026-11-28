<?php

namespace Tests\Feature\Images;

use App\Services\ImageStore\ObjectStoreUnavailable;
use Aws\Command;
use Aws\S3\Exception\S3Exception;
use GuzzleHttp\Psr7\Response;
use Illuminate\Filesystem\FilesystemAdapter;
use Illuminate\Support\Facades\Exceptions;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Sleep;
use Illuminate\Support\Facades\Storage;
use League\Flysystem\Config;
use League\Flysystem\FileAttributes;
use League\Flysystem\Filesystem as Flysystem;
use League\Flysystem\Local\LocalFilesystemAdapter;
use League\Flysystem\UnableToDeleteFile;
use League\Flysystem\UnableToRetrieveMetadata;
use League\Flysystem\UnableToWriteFile;
use Tests\TestCase;

/**
 * The two artisan commands are thin: they hand options to the services and
 * report. What is pinned here is the wiring, the exit codes and the one check
 * that has to fail loudly - a bucket that is not actually public.
 */
class ImageStoreCommandsTest extends TestCase
{
    private const JPEG = "\xFF\xD8\xFF\xE0\x00\x10JFIF\x00\x01\x01\x00\x00\x01\x00\x01\x00\x00";

    protected function setUp(): void
    {
        parent::setUp();
        // The object store check pauses before its second try.
        Sleep::fake();
        Storage::fake('tusd-spool');
        Storage::fake('images');
        config(['filesystems.disks.images.url' => 'http://store.test/images/']);
        // The command checks the configured spool root exists before touching
        // the disk, so point it at the fake's directory.
        config(['filesystems.disks.tusd-spool.root' => Storage::disk('tusd-spool')->path('')]);
    }

    private function spool(string $id, int $ageSeconds = 120): void
    {
        $disk = Storage::disk('tusd-spool');
        $disk->put($id, self::JPEG);
        $disk->put($id . '.info', json_encode(['ID' => $id, 'Size' => strlen(self::JPEG), 'MetaData' => ['filetype' => 'image/jpeg']]));
        touch($disk->path($id), time() - $ageSeconds);
        touch($disk->path($id . '.info'), time() - $ageSeconds);
    }

    public function test_push_spool_pushes_and_reports(): void
    {
        $this->spool('p1');

        $this->artisan('images:push-spool')
            ->expectsOutputToContain('Pushed')
            ->assertExitCode(0);

        Storage::disk('images')->assertExists('p1');
        Storage::disk('tusd-spool')->assertMissing('p1');
    }

    public function test_push_spool_dry_run_touches_nothing(): void
    {
        $this->spool('p2');

        $this->artisan('images:push-spool --dry-run')->assertExitCode(0);

        Storage::disk('images')->assertMissing('p2');
        Storage::disk('tusd-spool')->assertExists('p2');
    }

    public function test_push_spool_fails_when_the_spool_is_absent(): void
    {
        // Somewhere that cannot be created either: resolving a local disk
        // makes its root, and the batch container runs as root.
        config(['filesystems.disks.tusd-spool.root' => '/proc/nonexistent/spool']);

        $this->artisan('images:push-spool')
            ->expectsOutputToContain('not a directory')
            ->assertExitCode(1);
    }

    public function test_object_store_check_passes_when_the_probe_is_publicly_readable(): void
    {
        Http::fake(function ($request) {
            $key = basename(parse_url($request->url(), PHP_URL_PATH));

            return Storage::disk('images')->exists($key)
                ? Http::response(Storage::disk('images')->get($key), 200, ['Content-Type' => 'text/plain'])
                : Http::response('', 404);
        });

        $this->artisan('images:object-store-check')
            ->expectsOutputToContain('OK')
            ->assertExitCode(0);

        // The probe is cleaned up.
        $this->assertSame([], Storage::disk('images')->files());
    }

    public function test_object_store_check_fails_when_anonymous_reads_are_refused(): void
    {
        // A private bucket answers 403. nginx passes that straight back and
        // every image not in the spool breaks with nothing in any log naming
        // the cause, so this is the check that must be loud.
        Http::fake(['http://store.test/images/*' => Http::response('AccessDenied', 403)]);

        $this->artisan('images:object-store-check')
            ->expectsOutputToContain('403')
            ->assertExitCode(1);

        $this->assertSame([], Storage::disk('images')->files());
    }

    /**
     * One connection reset from the store is a blip, not a dark bucket: the check is tried once
     * more before anything is reported (Sentry BATCH-AT). Two failures in a row still are.
     */
    public function test_object_store_check_tries_again_after_one_failure(): void
    {
        Exceptions::fake();
        $gets = 0;
        Http::fake(function ($request) use (&$gets) {
            $gets++;
            if ($gets === 1) {
                throw new \Illuminate\Http\Client\ConnectionException('cURL error 56: Recv failure: Connection reset by peer');
            }
            $key = basename(parse_url($request->url(), PHP_URL_PATH));

            return Http::response(Storage::disk('images')->get($key), 200);
        });

        $this->artisan('images:object-store-check --report')
            ->expectsOutputToContain('OK')
            ->assertExitCode(0);
        Exceptions::assertNothingReported();
        $this->assertSame(2, $gets);
        $this->assertSame([], Storage::disk('images')->files(), 'both probes are cleaned up');
    }

    public function test_object_store_check_reports_two_failures_in_a_row(): void
    {
        Exceptions::fake();
        Http::fake(fn () => throw new \Illuminate\Http\Client\ConnectionException('cURL error 56: Recv failure: Connection reset by peer'));

        $this->artisan('images:object-store-check --report')
            ->expectsOutputToContain('Connection reset')
            ->assertExitCode(1);
        Exceptions::assertReported(ObjectStoreUnavailable::class);
    }

    /** A refusal is reported the first time, even if the bucket only refuses now and then. */
    public function test_object_store_check_does_not_retry_a_refusal(): void
    {
        Exceptions::fake();
        $gets = 0;
        Http::fake(function () use (&$gets) {
            $gets++;

            return Http::response('AccessDenied', 403);
        });

        $this->artisan('images:object-store-check --report')
            ->expectsOutputToContain('403')
            ->assertExitCode(1);
        $this->assertSame(1, $gets);
        Exceptions::assertReported(ObjectStoreUnavailable::class);
    }

    public function test_object_store_check_fails_when_no_public_url_is_configured(): void
    {
        config(['filesystems.disks.images.url' => null]);

        $this->artisan('images:object-store-check')
            ->expectsOutputToContain('IMAGE_STORE_PUBLIC_URL')
            ->assertExitCode(1);
    }
    /**
     * An images disk whose every request the bucket refuses with the given
     * status, wrapped the way flysystem wraps the real S3 driver. 403 is what
     * the bucket answered when its public read and key were both revoked.
     * Built on the fake disk, so nothing touches the network.
     */
    private function bucketThatAnswers(int $status): void
    {
        $refused = fn (string $operation) => new S3Exception(
            "{$operation} refused", new Command($operation), ['response' => new Response($status)]
        );

        $adapter = new class(Storage::disk('images')->path(''), $refused) extends LocalFilesystemAdapter {
            public function __construct(string $root, private \Closure $refused)
            {
                parent::__construct($root);
            }

            public function fileSize(string $path): FileAttributes
            {
                throw UnableToRetrieveMetadata::fileSize($path, '', ($this->refused)('HeadObject'));
            }

            public function write(string $path, string $contents, Config $config): void
            {
                throw UnableToWriteFile::atLocation($path, '', ($this->refused)('PutObject'));
            }

            public function writeStream(string $path, $contents, Config $config): void
            {
                throw UnableToWriteFile::atLocation($path, '', ($this->refused)('PutObject'));
            }

            public function delete(string $path): void
            {
                throw UnableToDeleteFile::atLocation($path, '', ($this->refused)('DeleteObject'));
            }
        };

        Storage::set('images', new FilesystemAdapter(new Flysystem($adapter), $adapter, ['throw' => true]));
    }

    public function test_push_spool_stops_and_reports_when_the_store_is_unavailable(): void
    {
        Exceptions::fake();
        $this->spool('aaaa');
        $this->spool('bbbb');
        $this->bucketThatAnswers(403);

        $this->artisan('images:push-spool')
            ->expectsOutputToContain('unavailable')
            ->assertExitCode(1);

        Storage::disk('tusd-spool')->assertExists('aaaa');
        Storage::disk('tusd-spool')->assertExists('bbbb');
        Exceptions::assertReported(ObjectStoreUnavailable::class);
    }

    public function test_object_store_check_reports_to_sentry_only_when_asked(): void
    {
        Exceptions::fake();
        $this->bucketThatAnswers(403);

        // By hand, before the cutover, a failing bucket is the operator's to see.
        $this->artisan('images:object-store-check')
            ->expectsOutputToContain('403')
            ->assertExitCode(1);
        Exceptions::assertNothingReported();

        // On the schedule it must reach Sentry.
        $this->artisan('images:object-store-check --report')
            ->assertExitCode(1);
        Exceptions::assertReported(ObjectStoreUnavailable::class);
    }
}
