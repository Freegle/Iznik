<?php

namespace App\Console\Commands\Location;

use App\Console\Concerns\PreventsOverlapping;
use App\Services\PostcodeRemapService;
use Illuminate\Console\Command;
use Symfony\Component\Console\Attribute\AsCommand;
use App\Console\Concerns\OnCronJobsTab;

/**
 * Nightly full remap of every Postcode location to its nearest enclosing
 * Freegle area, using the spatial server's KNN queries over the MySQL
 * locations_spatial index. No PostgreSQL — the spatial migration replaced the
 * previous PostGIS copy with the iznik-spatial-go service.
 *
 * Replaces V1 cron/locations_pgsql (locations_pgsql_update.php + locations_pgsql_map.php).
 * PostcodeDirectoryService relies on this nightly pass to map newly-imported postcodes onto
 * group areas (it deliberately does not remap inline).
 */
#[AsCommand(name: 'locations:remap-postcodes')]
class RemapPostcodesCommand extends Command
{
    use OnCronJobsTab;

    const CRON_TAB_NAME = 'Postcode Remap';

    const CRON_TAB_CATEGORY = 'Locations';

    const CRON_TAB_DESCRIPTION = 'Remaps messages/users to their nearest current postcode';

    use PreventsOverlapping;

    protected $signature = 'locations:remap-postcodes';

    protected $description = 'Remap all postcodes to their nearest Freegle area (via the spatial server)';

    public function handle(PostcodeRemapService $service): int
    {
        $remapped = $service->remapPostcodes();

        $this->info("Remapped {$remapped} postcodes.");

        return self::SUCCESS;
    }
}
