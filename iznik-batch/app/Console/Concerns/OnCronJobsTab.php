<?php

namespace App\Console\Concerns;

/**
 * What the ModTools SysAdmin Cron Jobs tab shows for a scheduled command. Every command in
 * routes/console.php uses it, and CronTabRegistryTest fails when one does not, because a
 * scheduled command missing from the tab can fail every run without anyone seeing.
 *
 * The using class sets:
 *   const CRON_TAB_NAME = 'Short name shown in the tab';
 *   const CRON_TAB_CATEGORY = 'Data';  // one of CronTabRegistry::CATEGORIES
 * and, only when the tab should say more than the command's $description:
 *   const CRON_TAB_DESCRIPTION = '...';
 * and, only for a job whose runs last longer than its schedule (a loop with --max-iterations,
 * or shards that each run for a while), so a new run does not start every time it is due:
 *   const CRON_TAB_MIN_INTERVAL = 15;  // minutes before the tab calls it overdue, at least
 *
 * The schedule, the overdue interval and whether the job is active come from the schedule
 * itself (cron:publish-tab), so they cannot drift from routes/console.php.
 */
trait OnCronJobsTab
{
    /** @return array{name: string, category: string, description: string, min_interval: ?int} */
    public function cronJobsTab(): array
    {
        return [
            'name' => static::CRON_TAB_NAME,
            'category' => static::CRON_TAB_CATEGORY,
            'description' => defined(static::class.'::CRON_TAB_DESCRIPTION')
                ? static::CRON_TAB_DESCRIPTION
                : $this->getDescription(),
            'min_interval' => defined(static::class.'::CRON_TAB_MIN_INTERVAL')
                ? (int) static::CRON_TAB_MIN_INTERVAL
                : null,
        ];
    }
}
