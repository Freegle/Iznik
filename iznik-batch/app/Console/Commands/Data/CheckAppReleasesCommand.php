<?php

namespace App\Console\Commands\Data;

use App\Console\Concerns\OnCronJobsTab;
use Carbon\Carbon;
use Illuminate\Console\Command;
use Illuminate\Support\Facades\DB;
use Symfony\Component\Console\Attribute\AsCommand;

/**
 * Fails when the newest public store release of either app, on either store, is older than the
 * limit (14 days), so the SysAdmin Cron Jobs tab goes red: the scheduler records the exit code
 * (CronJobStatusListener) and the tab counts a failed last run.
 *
 * The release dates are the ones data:fetch-app-versions reads from the App Store and Google
 * Play. Builds go to TestFlight and the Play beta track on every push; reaching the public
 * stores needs the weekly promote run to pass its emulator tests and Apple to accept the
 * submission. Both stalled for four weeks from 4 November 2026 with every CI job looking
 * green, and members stayed on app builds that could not show split posts.
 */
#[AsCommand(name: 'data:check-app-releases')]
class CheckAppReleasesCommand extends Command
{
    use OnCronJobsTab;

    const CRON_TAB_NAME = 'App Store Releases';

    const CRON_TAB_CATEGORY = 'Data';

    const CRON_TAB_DESCRIPTION = 'Fails when Freegle or ModTools has had no public App Store or Google Play release for more than 14 days: the weekly promotion is stuck (emulator tests failing, or Apple refusing the version). Turns this tab red';

    protected $signature = 'data:check-app-releases';

    protected $description = 'Fail when an app has had no public store release for more than 14 days';

    private const STORES = [
        'app_fd_version_ios_date' => 'Freegle iOS',
        'app_fd_version_android_date' => 'Freegle Android',
        'app_mt_version_ios_date' => 'ModTools iOS',
        'app_mt_version_android_date' => 'ModTools Android',
    ];

    public function handle(): int
    {
        // An empty setting reads as 0, which would fail every run.
        $limitDays = (int) config('freegle.app_release.max_age_days', 14) ?: 14;
        $dates = DB::table('config')->whereIn('key', array_keys(self::STORES))->pluck('value', 'key');

        $problems = [];
        $stalled = false;
        foreach (self::STORES as $key => $label) {
            $raw = $dates[$key] ?? null;
            if ($raw === null || trim($raw) === '') {
                $problems[] = "{$label}: no release date recorded (is data:fetch-app-versions running?)";

                continue;
            }

            try {
                $released = Carbon::parse($raw);
            } catch (\Throwable) {
                $problems[] = "{$label}: cannot read the release date '{$raw}'";

                continue;
            }

            if ($released->isFuture()) {
                // A release date ahead of now is a misread, and would otherwise hide a stall.
                $problems[] = "{$label}: release date '{$raw}' is in the future, so it was misread";

                continue;
            }

            $days = (int) floor($released->diffInDays(now()));
            if ($days > $limitDays) {
                $problems[] = "{$label}: last public release {$released->toDateString()}, {$days} days ago";
                $stalled = true;
            } else {
                $this->info("{$label}: last public release {$released->toDateString()}, {$days} days ago.");
            }
        }

        if ($problems === []) {
            return self::SUCCESS;
        }

        foreach ($problems as $problem) {
            $this->error($problem);
        }
        // Point at the release pipeline only when a release really is too old. A missing,
        // unreadable or future date is a fetch problem.
        if ($stalled) {
            $this->error(
                "No public app release for more than {$limitDays} days. Check the weekly manual-promote-submit "
                .'run in CircleCI (the emulator tests gate Android and iOS), and App Store Connect for a '
                .'version Apple will not accept.'
            );
        } else {
            $this->error('A release date is missing or unreadable: see the data:fetch-app-versions row.');
        }

        return self::FAILURE;
    }
}
