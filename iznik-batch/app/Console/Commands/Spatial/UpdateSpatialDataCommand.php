<?php

namespace App\Console\Commands\Spatial;

use App\Services\DeprivationDataService;
use Illuminate\Console\Command;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Facades\Log;
use Illuminate\Support\Facades\Process;
use RuntimeException;
use Symfony\Component\Console\Attribute\AsCommand;
use App\Console\Concerns\OnCronJobsTab;

#[AsCommand(name: 'spatial:update-data')]
class UpdateSpatialDataCommand extends Command
{
    use OnCronJobsTab;

    const CRON_TAB_NAME = 'Spatial Data Update';

    const CRON_TAB_CATEGORY = 'Data';

    const CRON_TAB_DESCRIPTION = 'Downloads the OSM extracts for the UK, Ireland and the Crown Dependencies, checks every region has roads, and rebuilds the deprivation quintiles';

    /**
     * The name and signature of the console command.
     */
    protected $signature = 'spatial:update-data {--dry-run : Show what would be done without making changes}';

    /**
     * The console command description.
     */
    protected $description = 'Download UK OSM data and rebuild deprivation quintile CSV for spatial server';

    private const OSM_PBF_MAGIC = "\x00\x00\x00";
    private const CSV_MIN_ROWS = 40000;
    private const CSV_MIN_EW_ROWS = 30000;
    private const CSV_MIN_SCOT_ROWS = 5000;
    private const CSV_MIN_NI_ROWS = 800;
    private const CSV_LAT_MIN = 49.0;
    private const CSV_LAT_MAX = 61.5;
    private const CSV_LNG_MIN = -9.5;
    private const CSV_LNG_MAX = 2.2;
    private const QUINTILE_MIN_PCT = 15;
    private const QUINTILE_MAX_PCT = 30;

    /**
     * The Great Britain extract is about 2.2 GB, and Geofabrik serves it at anything from under
     * 0.5 to about 2 MB/s, so a whole-transfer limit of ten minutes failed most months: on
     * 2026-11-01 it gave up with 286 MB received, and /data still held June's extract. Bound the
     * transfer generously and abort a stall instead: under PBF_STALL_BYTES_PER_SEC for
     * PBF_STALL_SECONDS means the download has stopped, not that it is slow.
     */
    public const PBF_DOWNLOAD_TIMEOUT = 3 * 3600;
    public const PBF_CONNECT_TIMEOUT = 30;
    public const PBF_STALL_BYTES_PER_SEC = 10 * 1024;
    public const PBF_STALL_SECONDS = 300;

    /**
     * Execute the console command.
     */
    public function handle(): int
    {
        $dryRun = $this->option('dry-run');
        $dataDir = config('freegle.spatial_data_dir', '/data');

        if ($dryRun) {
            $this->info('DRY RUN — no changes will be made.');
        }

        try {
            // Step 1: Download GB + Ireland/NI OSM extracts and merge them
            $this->info('Step 1: Downloading + merging UK (GB + Ireland/NI) OSM PBF...');
            $pbfPath = $this->downloadAndMergePbf($dataDir, $dryRun);
            if ($pbfPath) {
                $this->info("  Downloaded to: {$pbfPath}");
            }

            // Step 2: Rebuild UK deprivation quintile CSV (with validation)
            $this->info('Step 2: Rebuilding UK deprivation quintile CSV...');
            $csvPath = $this->buildDeprivationQuintilesCsvAtomic($dataDir, $dryRun);
            if ($csvPath) {
                $this->info("  Written to: {$csvPath}");
            }

            // No reload call: the routing servers serve the reach-engine artifacts, not
            // this PBF. freegle-maint's reach profile rebuilds those from it and switches
            // them in, recreating the routing containers, which also reads this CSV.

            $this->newLine();
            $this->info('Spatial data update complete.');
            Log::info('Spatial data update complete');

            return Command::SUCCESS;
        } catch (RuntimeException $e) {
            $this->error("Error: {$e->getMessage()}");
            Log::error("Spatial data update failed: {$e->getMessage()}");
            $this->reportSentryError("Spatial data update failed", $e);
            return Command::FAILURE;
        }
    }

    /**
     * Geofabrik extracts that, merged, cover the whole Freegle operating area. Four,
     * because the Crown Dependencies are not part of the United Kingdom and so are
     * not in great-britain; the same list as iznik-routing-go/scripts/build-osm-pbf.sh.
     */
    private const OSM_EXTRACTS = [
        'great-britain-latest.osm.pbf'                 => 'https://download.geofabrik.de/europe/great-britain-latest.osm.pbf',
        'ireland-and-northern-ireland-latest.osm.pbf'  => 'https://download.geofabrik.de/europe/ireland-and-northern-ireland-latest.osm.pbf',
        'isle-of-man-latest.osm.pbf'                   => 'https://download.geofabrik.de/europe/isle-of-man-latest.osm.pbf',
        'guernsey-jersey-latest.osm.pbf'               => 'https://download.geofabrik.de/europe/guernsey-jersey-latest.osm.pbf',
    ];

    /**
     * A piece of land only each extract supplies, as [minLng, minLat, maxLng, maxLat],
     * and the fewest highway ways a real road network there has. A missing extract
     * fails nothing on its own: the routing graph simply has no roads there, and every
     * reach result for that island is empty (the Isle of Man went a year like that).
     * Thresholds as build-osm-pbf.sh: far above stray spillover, far below real roads.
     */
    private const ROAD_PROBES = [
        'anglesey-GB' => [[-4.71, 53.13, -4.02, 53.43], 2000],
        'cork-IE'     => [[-8.60, 51.85, -8.35, 51.95], 2000],
        'isle-of-man' => [[-4.85, 54.03, -4.28, 54.42], 2000],
        'jersey-CI'   => [[-2.27, 49.16, -2.00, 49.27], 1000],
        'guernsey-CI' => [[-2.67, 49.42, -2.50, 49.51], 1000],
    ];

    /**
     * Download the OSM extracts and merge them into the single uk-latest.osm.pbf the
     * routing server loads (OSM_PBF_PATH=/data/uk-latest.osm.pbf), refusing a merge
     * that has no road network somewhere it should.
     *
     * Downloads stream straight to disk — the merged file is ~2.5 GB, so buffering
     * a whole extract in memory would OOM the batch container.
     */
    private function downloadAndMergePbf(string $dataDir, bool $dryRun): ?string
    {
        $mergedPath = "{$dataDir}/uk-latest.osm.pbf";

        if ($dryRun) {
            foreach (self::OSM_EXTRACTS as $url) {
                $this->info("  [DRY RUN] Would download: {$url}");
            }
            $this->info("  [DRY RUN] Would merge them into: {$mergedPath} (osmium merge), then check each region has roads");
            return null;
        }

        if (!is_dir($dataDir)) {
            mkdir($dataDir, 0755, true);
        }

        $inputs = [];
        foreach (self::OSM_EXTRACTS as $name => $url) {
            $inputs[] = $this->downloadPbfStreamed($url, "{$dataDir}/{$name}");
        }

        $this->line('  Merging ' . count($inputs) . ' extracts with osmium...');
        $tmpMerged = "{$mergedPath}.tmp";
        // osmium picks the output format from the file name, and ".tmp" names none,
        // so say it: without -f the merge fails with "Could not detect file format".
        $result = Process::timeout(1800)->run(array_merge(
            ['osmium', 'merge', '--overwrite', '-f', 'pbf', '-o', $tmpMerged],
            $inputs,
        ));
        if (!$result->successful()) {
            @unlink($tmpMerged);
            throw new RuntimeException('osmium merge failed: ' . trim($result->errorOutput() ?: $result->output()));
        }
        $this->checkRoadNetworks($tmpMerged, $dataDir);

        // Atomic publish. (Under Process::fake() in tests no temp is produced;
        // guard the rename so the unit tests don't require osmium.)
        if (file_exists($tmpMerged) && !rename($tmpMerged, $mergedPath)) {
            @unlink($tmpMerged);
            throw new RuntimeException("Failed to publish merged PBF to {$mergedPath}");
        }

        Log::info('OSM PBF downloaded and merged', ['path' => $mergedPath, 'inputs' => $inputs]);
        return $mergedPath;
    }

    /**
     * Cut each probe area out of the merged file and count its highway ways. Leaves
     * the existing map in place and throws when any region has too few.
     */
    private function checkRoadNetworks(string $mergedPath, string $dataDir): void
    {
        $this->line('  Checking every region has a road network...');
        $missing = [];
        foreach (self::ROAD_PROBES as $name => [$bbox, $minWays]) {
            $cut = "{$dataDir}/probe-{$name}.osm.pbf";
            $roads = "{$dataDir}/probe-{$name}-highways.osm.pbf";
            // The merged file is still named .tmp, which tells osmium no format: -F says it.
            $steps = [
                ['osmium', 'extract', '-b', implode(',', $bbox), '-F', 'pbf', '-f', 'pbf', '-o', $cut, '--overwrite', $mergedPath],
                ['osmium', 'tags-filter', '-f', 'pbf', '-o', $roads, '--overwrite', $cut, 'w/highway'],
                ['osmium', 'fileinfo', '-e', $roads],
            ];
            foreach ($steps as $step) {
                $info = Process::timeout(900)->run($step);
                if (!$info->successful()) {
                    // A tool failure is not a missing road network: say what failed.
                    @unlink($cut);
                    @unlink($roads);
                    @unlink($mergedPath);
                    throw new RuntimeException("Road check for {$name} failed: osmium {$step[1]}: "
                        . trim($info->errorOutput() ?: $info->output()));
                }
            }
            @unlink($cut);
            @unlink($roads);
            $ways = preg_match('/Number of ways:\s*(\d+)/', $info->output(), $m) ? (int) $m[1] : 0;
            $this->line(sprintf('    %-12s %8d highway ways (need %d)', $name, $ways, $minWays));
            if ($ways < $minWays) {
                $missing[] = "{$name} ({$ways})";
            }
        }
        if ($missing) {
            @unlink($mergedPath);
            throw new RuntimeException('Refusing the merged map, no road network in: ' . implode(', ', $missing));
        }
    }

    /**
     * Download one PBF extract straight to a temp file, validate its OSM-PBF
     * magic bytes, then atomically move it into place. Returns the final path.
     */
    private function downloadPbfStreamed(string $url, string $filePath): string
    {
        $tempPath = "{$filePath}.tmp";
        $this->line("  Downloading {$url} ...");
        try {
            $response = Http::timeout(self::PBF_DOWNLOAD_TIMEOUT)
                ->connectTimeout(self::PBF_CONNECT_TIMEOUT)
                ->withOptions([
                    'verify' => false,
                    'curl' => [
                        CURLOPT_LOW_SPEED_LIMIT => self::PBF_STALL_BYTES_PER_SEC,
                        CURLOPT_LOW_SPEED_TIME => self::PBF_STALL_SECONDS,
                    ],
                ])
                ->sink($tempPath)
                ->get($url);

            if (!$response->successful()) {
                throw new RuntimeException("HTTP {$response->status()}");
            }

            $head = '';
            if ($fh = @fopen($tempPath, 'rb')) {
                $head = (string) fread($fh, 8);
                fclose($fh);
            }
            if (strpos($head, self::OSM_PBF_MAGIC) !== 0) {
                throw new RuntimeException('downloaded file does not start with OSM PBF magic bytes (possible corruption)');
            }

            if (!rename($tempPath, $filePath)) {
                throw new RuntimeException('could not move temp file into place');
            }
            $this->line('  Downloaded ' . $this->formatBytes((int) filesize($filePath)));

            return $filePath;
        } catch (\Throwable $e) {
            if (file_exists($tempPath)) {
                @unlink($tempPath);
            }
            throw new RuntimeException("OSM PBF download failed ({$url}): {$e->getMessage()}");
        }
    }

    /**
     * Build UK deprivation quintile CSV using DeprivationDataService (pure PHP).
     * Validates the output CSV before atomic rename.
     */
    private function buildDeprivationQuintilesCsvAtomic(string $dataDir, bool $dryRun): ?string
    {
        $csvPath     = "{$dataDir}/uk_lsoa_quintile.csv";
        $tempCsvPath = "{$csvPath}.tmp";

        if ($dryRun) {
            $this->info("  [DRY RUN] Would run: DeprivationDataService");
            $this->info("  [DRY RUN] To: {$csvPath}");
            return null;
        }

        if (!is_dir($dataDir)) {
            mkdir($dataDir, 0755, true);
        }

        try {
            $this->line("  Building UK deprivation CSV...");

            app(DeprivationDataService::class)->build($tempCsvPath);

            if (!file_exists($tempCsvPath)) {
                throw new RuntimeException("DeprivationDataService did not create output file");
            }

            // Validate CSV
            $this->line("  Validating CSV...");
            $stats = $this->validateDeprivationCsv($tempCsvPath);

            $this->line("  Validation passed:");
            $this->line("    Total rows: {$stats['total_rows']}");
            $this->line("    E&W rows: {$stats['ew_rows']}");
            $this->line("    Scotland rows: {$stats['scot_rows']}");
            $this->line("    NI rows: {$stats['ni_rows']}");
            $this->line("    Quintile distribution: " . json_encode($stats['quintile_dist']));

            // Atomic rename
            if (!rename($tempCsvPath, $csvPath)) {
                @unlink($tempCsvPath);
                throw new RuntimeException("Failed to rename temp CSV file to production");
            }

            $fileSize = filesize($csvPath);
            $this->line("  Wrote " . $this->formatBytes($fileSize));

            Log::info('UK deprivation quintile CSV rebuilt', [
                'path' => $csvPath,
                'rows' => $stats['total_rows'],
                'size' => $fileSize,
                'ew_rows' => $stats['ew_rows'],
                'scot_rows' => $stats['scot_rows'],
                'ni_rows' => $stats['ni_rows'],
                'quintile_dist' => $stats['quintile_dist'],
            ]);

            return $csvPath;
        } catch (\Exception $e) {
            @unlink($tempCsvPath);
            throw new RuntimeException("Deprivation CSV build failed: {$e->getMessage()}");
        }
    }

    /**
     * Validate deprivation quintile CSV for data quality issues.
     * Returns stats array on success, throws RuntimeException on validation failure.
     */
    private function validateDeprivationCsv(string $csvPath): array
    {
        $handle = fopen($csvPath, 'r');
        if (!$handle) {
            throw new RuntimeException("Could not open CSV for validation");
        }

        try {
            // The escape argument is passed explicitly (as its long-standing
            // default) because PHP 8.4 raises a deprecation on every call that
            // relies on the default. Reading a 40,000-row file that way raised
            // 40,000 deprecations, each routed through the error handler, which
            // took four times longer than the parsing itself.
            // Read header
            $header = fgetcsv($handle, escape: '\\');
            if (!$header || count($header) < 3) {
                throw new RuntimeException("CSV header invalid or missing");
            }

            if ($header[0] !== 'lat' || $header[1] !== 'lng' || $header[2] !== 'quintile') {
                throw new RuntimeException("CSV header columns incorrect: " . implode(',', $header));
            }

            // Count rows and validate data
            $rowCount = 0;
            $quintileCounts = [1 => 0, 2 => 0, 3 => 0, 4 => 0, 5 => 0];
            $ewRows = 0;
            $scotRows = 0;
            $niRows = 0;
            $outOfBounds = 0;

            while (($row = fgetcsv($handle, escape: '\\')) !== false) {
                if (count($row) < 3) {
                    continue;
                }

                $lat = (float) $row[0];
                $lng = (float) $row[1];
                $quintile = (int) $row[2];

                // Bounds check
                if ($lat < self::CSV_LAT_MIN || $lat > self::CSV_LAT_MAX ||
                    $lng < self::CSV_LNG_MIN || $lng > self::CSV_LNG_MAX) {
                    $outOfBounds++;
                    continue;
                }

                // Regional classification, rough by design: the minimums below are loose
                // enough that the few areas near the Scottish border landing on the wrong side
                // do not matter. Northern Ireland first, because its box overlaps the England
                // box between 6 and 5.3 degrees west; then Scotland, from 55.3 degrees north,
                // so that Glasgow and Edinburgh (about 55.9) count as Scotland.
                if ($lat >= 54 && $lat <= 55.3 && $lng >= -8.5 && $lng <= -5.3) {
                    $niRows++;
                } elseif ($lat > 55.3 && $lng < 0) {
                    $scotRows++;
                } elseif ($lat >= 49 && $lat <= 55.3 && $lng >= -6 && $lng <= 2) {
                    $ewRows++;
                }

                // Quintile validation
                if ($quintile < 1 || $quintile > 5) {
                    throw new RuntimeException("Invalid quintile value: {$quintile}");
                }
                $quintileCounts[$quintile]++;

                $rowCount++;
            }

            // Validate counts
            if ($rowCount < self::CSV_MIN_ROWS) {
                throw new RuntimeException("Too few total rows: {$rowCount} (expected >= " . self::CSV_MIN_ROWS . ")");
            }

            if ($outOfBounds > 0) {
                throw new RuntimeException("Found {$outOfBounds} rows outside UK bounds");
            }

            if ($ewRows < self::CSV_MIN_EW_ROWS) {
                throw new RuntimeException("Too few E&W rows: {$ewRows} (expected >= " . self::CSV_MIN_EW_ROWS . ")");
            }

            if ($scotRows < self::CSV_MIN_SCOT_ROWS) {
                throw new RuntimeException("Too few Scotland rows: {$scotRows} (expected >= " . self::CSV_MIN_SCOT_ROWS . ")");
            }

            if ($niRows < self::CSV_MIN_NI_ROWS) {
                throw new RuntimeException("Too few NI rows: {$niRows} (expected >= " . self::CSV_MIN_NI_ROWS . ")");
            }

            // Quintile distribution check
            $quintileDist = [];
            foreach ($quintileCounts as $q => $count) {
                $pct = ($rowCount > 0) ? ($count / $rowCount) * 100 : 0;
                $quintileDist[$q] = round($pct, 1);

                if ($pct < self::QUINTILE_MIN_PCT || $pct > self::QUINTILE_MAX_PCT) {
                    throw new RuntimeException(
                        "Quintile {$q} has unusual distribution: {$pct}% (expected 15-30%)"
                    );
                }
            }

            return [
                'total_rows' => $rowCount,
                'ew_rows' => $ewRows,
                'scot_rows' => $scotRows,
                'ni_rows' => $niRows,
                'quintile_dist' => $quintileDist,
            ];
        } finally {
            fclose($handle);
        }
    }

    /**
     * Report error to Sentry if available.
     */
    private function reportSentryError(string $message, \Exception $e): void
    {
        if (app()->bound('sentry')) {
            app('sentry')->captureException($e);
        }
    }

    /**
     * Helper to format bytes as human-readable string.
     */
    private function formatBytes(int $bytes): string
    {
        $units = ['B', 'KB', 'MB', 'GB'];
        $bytes = max($bytes, 0);
        $pow = floor(($bytes ? log($bytes) : 0) / log(1024));
        $pow = min($pow, count($units) - 1);
        $bytes /= (1 << (10 * $pow));

        return round($bytes, 2) . ' ' . $units[$pow];
    }
}
