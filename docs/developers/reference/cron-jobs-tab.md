---
last_reviewed: 2026-12-27
owner: Freegle dev team
covers:
  - iznik-batch/app/Console/Concerns/OnCronJobsTab.php
  - iznik-batch/app/Monitoring/CronTabRegistry.php
  - iznik-batch/app/Console/Commands/Cron/PublishTabCommand.php
  - iznik-batch/config/cron_tab.php
  - iznik-server-go/housekeeper/housekeeper.go
---

# The SysAdmin Cron Jobs tab

The **Cron Jobs** tab on the ModTools SysAdmin page lists every scheduled job with its last run,
and goes red when one fails, has never run, or is overdue. The list comes from the code that
schedules the jobs, so a new job shows without anyone remembering to add it.

## Where the list comes from

- **Scheduled commands.** Every command in `iznik-batch/routes/console.php` uses the
  `OnCronJobsTab` trait (`app/Console/Concerns/OnCronJobsTab.php`) and sets its tab name and
  category as constants. The trait's comment says which constants. A test
  (`tests/Feature/Monitoring/CronTabRegistryTest.php`) reads every command `routes/console.php`
  names, including ones scheduled only when a feature is on, and fails when one lacks it. One
  that slips through is still listed, under its command name, with a warning in the log.
- **Other jobs.** The host maintenance timers, the two weekly map jobs, patch freshness and "Code Deployed" are not
  scheduled commands. They are in `iznik-batch/config/cron_tab.php`, and record their own runs
  (`artisan cron:record`, `HostPatchTracker`, `deploy:check-lag`).
- **Publishing.** `cron:publish-tab` writes both into `cron_job_registry`. It runs when the
  batch container starts, so a deploy publishes its own schedule, and hourly. The Go API
  (`housekeeper.go`, `loadCronJobs`) reads that table for the tab and the SysAdmin badge. If the
  table is empty or missing, the tab shows one red entry, "Cron Jobs Tab", rather than nothing.

## Schedule, interval and active

These are worked out from the schedule, not written by hand (`app/Monitoring/CronTabRegistry.php`):

- **Interval:** the longest gap between real runs over the coming week, or half a year for rarer
  jobs, checking each run against the event's conditions. A job that runs between 8am and 10pm
  is allowed its overnight gap. The tab calls a job overdue after its interval plus a grace of
  up to an hour.
- **Active:** a job whose `->when()` condition is off at every run is shown "switched off" and
  never goes red.
- A job whose runs last longer than its schedule (a loop with `--max-iterations`, or shards)
  does not start every time it is due. Set `CRON_TAB_MIN_INTERVAL` on it, or it will show
  overdue between runs.

## Traps

- `->between()` captures the time when the schedule is defined, so moving the clock does not
  move it. The registry reads the window out of the condition instead. `->withoutOverlapping()`
  adds a "lock is held" skip, which the registry ignores, or a long-running job would look
  switched off.
- A status row is matched to its entry by command name, with or without arguments, and the
  latest start wins. One command scheduled several ways is one entry.
- **Known limit:** a command scheduled several ways (a frequent run and a rare `--full` run,
  say) is one entry, and shows the latest start. A rare variant that fails is hidden until the
  frequent one fails too.
