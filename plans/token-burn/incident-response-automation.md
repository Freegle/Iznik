# Candidate: incident response with nobody awake

Status: draft
Last reviewed: 2026-12-09

## Goal

When a spam or phishing wave or an outage hits, the site raises the alarm and tells members and
volunteers in one place. The existing lockdown can be pressed or lifted from a page by a person
on call. This candidate takes the parts that can be code: detect, record, communicate and page.
It adds automatic triggers to the lockdown that already exists. It leaves people the decisions:
what to hold, when to lift, and what to do when the first response is not enough. There is no 24/7
rota and no paging today (`docs/ops/reference/sysadmin-duties.md` line 26). The paging route is a
rota of people who can be paged.

## Why it qualifies

- Token-heavy because: it layers detection rules, automatic triggers, an incident record, a status
  page, member and volunteer notices and paging, with tests at every layer.
- Unattended because: tasks 1 and 2 need nothing from outside once the questions are answered.
  Tasks 3 and 4 wait on a status page domain and a paging route from Edward, so they are built
  last and proved against a stub until those exist. This test is partly weak.
- Worth it because: a spam wave at 3 am now runs until someone presses the lockdown, and an outage
  is found by members. A rule that holds writes and a page that pages a person shortens both.

## What exists today

Nothing in the four tasks is built. Checked in the files below on master (2026-12-09).

- `docs/ops/runbooks/lockdown.md`: the lockdown switch (shipped September 2026). It stops anything
  a member writes from reaching anyone else while the site stays up. A person presses it from
  ModTools or with `lockdown:on` on the batch host. The runbook says nothing lifts on its own and
  gives an order for lifting ("Lifting", from line 80): moderator actions first, then chat, posts,
  ChitChat and events. Every change mails geeks@ and raises a Sentry event.
- `iznik-batch/app/Services/Lockdown/LockdownService.php` line 32: `SURFACES` defines eight
  surfaces (mods, chat, posts, chitchat, events, push, email, export). They are held and lifted
  one at a time from the ModTools Lockdown tab.
- `iznik-batch/app/Console/Commands/Lockdown/LockdownTickCommand.php`: scheduled every minute
  (`iznik-batch/routes/console.php` line 2239; the docblock at lines 17-24 says it matters while
  a lockdown exists). It announces changes to geeks@ and Sentry, writes holds, releases held
  ChitChat and counts waiting mail. It reacts to a person's press. No rule or signal presses or
  lifts a surface.
- `monitor-fsm/README.md`: watches Discourse and Sentry, fixes bugs by PR, repairs master CI when
  it is red. A first responder for code faults, not for operational incidents. Edward ruled on
  2026-09-27 that it is not fit for unattended use, so nothing here relies on it running alone.
- `iznik-batch/app/Console/Commands/Monitor/MonitorScheduledOutcomesCommand.php`: every 10 minutes
  checks that scheduled jobs produced their results, not only that they ran. An error-level breach
  goes to Sentry and turns the Cron Jobs tab red. A warning-level breach only colours the ModTools
  status dot amber. It is the main ready-made detection signal. It is itself sent to Sentry Crons
  (`iznik-batch/routes/console.php` near line 706).
- `iznik-batch/routes/console.php` (near line 580): the scheduler heartbeat, a no-op task that
  checks in to Sentry Crons every 5 minutes, so a stopped scheduler raises a missed check-in.
- `iznik-batch/app/Console/Commands/Monitor/EmailHealthCommand.php`: `monitor:email-health` fails
  and escalates to Sentry when no mail has gone out across the stall window (any hour), or when
  incoming or outgoing volume drops below a floor in the daytime.
- `iznik-batch/app/Monitoring/Checks/HostHealthCheck.php`: reads monit on each host over ssh, and
  whether a host is unreachable. Pending patches and reboots are tracked separately by
  `HostPatchTracker` and are red only once past the host's limit.
- `docs/ops/runbooks/automated-host-maintenance.md`: `freegle-maint` patches and reboots one
  machine a night. It ships switched off, so every run is a dry run until a person names a machine
  as live. It is maintenance, not incident response.
- `docs/developers/reference/cron-jobs-tab.md` (#2112): the SysAdmin Cron Jobs tab is built from the
  scheduling code, so every scheduled job shows with its last run and goes red when it fails, has
  never run or is overdue. It is the one place that shows all the signals above.
- `iznik-batch/app/Console/Commands/Data/CheckAppReleasesCommand.php` (#2110): fails when an app has
  had no public store release for 14 days, so the Cron Jobs tab goes red.
- `iznik-batch/app/Console/Commands/Integrations/CheckWhatJobsFreshnessCommand.php` (#2108): fails
  when the newest WhatJobs job is over 48 hours old, or a newer feed has waited over 9 hours.
- `docs/ops/reference/sysadmin-duties.md`: lists what nothing reports today: a failed nightly
  backup restore (the ModTools panel only helps if someone looks), mail deferrals building for one
  provider, a warning-level outcome breach, a monit configuration that fails to load, certificates
  near expiry, and one Galera node leaving the cluster.
- Issue #315 (comments of 2026-10-11 and 2026-12-09) records the scheduled outcomes, heartbeats,
  mail volume and host health as done. It leaves four gaps open, unchanged on 2026-12-09: an
  unhealthy Docker container alerts nobody, the shell mail handler has no route to Sentry, there
  are no log-volume floor rules in Loki, and monit cover of Go API and database liveness is not
  confirmed.
- `docker-compose.yml` has 27 `healthcheck:` entries (counted with grep), for example lines 56, 85
  and 104. Whether production containers have any, and whether anything alerts on an unhealthy
  one: unknown.
- Sentry, Loki and the status container (`status-nuxt/`) give signals and a place to show a status
  page. There is still no public status page and no paging.
- The CI runner reaper and the Hetzner and Katapult scripts show the house pattern for automatic
  actions with an audit trail.
- Unknown: the last twelve months of incidents by kind and time of day. Unknown: whether monit on
  live watches the Go API and database, and whether any Loki floor rule exists.

## Decisions settled

- **One incident record and one status page.** The record is written by the system first and
  amended by people. The status page is the one place members and volunteers are told.
  Reason: two places to look is how a notice gets missed, and the lockdown already announces
  through one mail and one Sentry event.
- **A rule that presses a surface records why.** Every automatic press or lift writes an audit
  record that says which rule fired and on what reading. Reason: the lockdown already mails
  geeks@ and raises a Sentry event on every change, and an automatic press must be no less
  visible.
- **Thresholds are configuration.** Detection rules ship with default thresholds in config, tuned
  later from live data. Reason: the incident history is unknown and needs production access, which
  a build does not have.
- **A page for a person carries the record and the state of each surface.** Reason: the person
  paged needs both to decide, and a bare alert sends them to find it.

## Open questions for Edward

- Which signals count as triggers for the first release? Recommended: spam-report rate and
  content-check block rate, with default thresholds in config, because both already exist as
  counts. Add the Sentry error rate on the API only after task 1 shows what a normal rate is.
- Should a rule press the lockdown with nobody there? Recommended: yes for writes-out only, and
  the lift stays a person, because the runbook says nothing lifts on its own and lifting releases
  held content through the checks.
- Which surfaces may a rule press by itself? Recommended: writes-out only for the first release
  (chat, posts, ChitChat and events), because those stop a wave and are the cheapest to release.
- Do we add "new accounts" and "read-only" as surfaces? Recommended: no, until an incident needs
  them, because the eight existing surfaces already cover what a member writes.
- If a rule does press, should it lift after a set time? Recommended: no automatic lift. A rule
  pages a person when its trigger has cleared for 30 minutes, and the person lifts.
- May the page link hold or lift without a ModTools login? Recommended: no, the link opens
  ModTools, because a lift releases held content.
- Who approves the member notice wording? Recommended: Edward approves the templates once, in
  task 3's PR, because member wording is policy.
- What is the paging budget? Recommended: a push to the app, at no cost, until a paid route is
  shown to be needed.
- Where does the status page live? Recommended: the status container's host or a static page on
  object storage, on its own domain, with nothing in common with the API path, so it is up when
  the stack is not.

## External prerequisites

- [ ] Paging route and who is on it. Recommended: Edward by phone first, a second person when one
  exists. Owner: Edward. Needed before task 4 can send a real page.
- [ ] A domain for the status page. Owner: Edward. Needed before task 3 can go live.
- [ ] Incident history by kind and hour from Sentry and Loki, to tune thresholds. Owner: Edward,
  before the build starts. Not blocking: the build ships default thresholds.

## Tasks

| # | Task | Depends on | Parallel track | Touches |
|---|------|-----------|----------------|---------|
| 1 | Automatic triggers and lift: let a rule press the existing lockdown surfaces, with an audit record and the person on call able to hold or lift from ModTools; add new accounts and read-only only if the open question says so. Includes docs | - | A | iznik-server-go/lockdown, iznik-batch, iznik-nuxt3/modtools, docs/ops |
| 2 | Detection: rules and default thresholds in config, built from the repository's own tests and logged events. They use the signals above, the four gaps on #315 and the things `sysadmin-duties.md` says nothing reports, and open an incident record. Includes docs | 1 | A | iznik-batch, docs/ops |
| 3 | Status page and notices: a page outside the stack, templated member and volunteer messages, the record shown. Includes docs | 1 | B | status-nuxt or static, docs |
| 4 | Paging and drills: the rota, the page with record and surface state, a harness that replays a spam wave and an API error storm on a dev stack. Proved against a stub until the paging route exists. Includes docs | 1, 2 | C | iznik-batch, scripts, tests, docs/ops |

## Acceptance

- A reviewer presses a test spam wave on a dev stack and sees: writes held within two minutes of the trigger, the status page text changed, a test page
  sent, and the record showing which rule fired.
- When the wave stops, a person is paged and can lift from ModTools, and the record shows who and
  why.
- Stopping the API and the database leaves the status page readable.
- A person can hold or lift any surface from ModTools, and the record shows who and why.
- A failed drill shows as red on the Cron Jobs tab.

## Review burden

- PRs: 4 (switches and triggers, detection, status page and notices, paging and drills)
- Each UI PR carries: screenshots of the surface state and the status page
- Each migration PR carries: raw production SQL in the description (the incident record and
  trigger audit tables)
- Docs page(s) to add or update, with `covers:`: the lockdown runbook, a new incident runbook,
  and a developer reference page. Each PR updates its own pages.

## Out of scope

- 24x7 paid cover.
- Scheduled quiet periods for the site.
- Security incident forensics; this contains and tells, it does not investigate.

## Related plans

- `docs/ops/runbooks/lockdown.md` - built on.
- `docs/developers/reference/cron-jobs-tab.md` - the existing view of the signals.
- `monitor-fsm/README.md` - the code-fault responder; detection reuses its signals.
- `docs/ops/reference/sysadmin-duties.md` and issue #315 - absorbed as inputs to task 2, not
  separate tasks.
- `plans/token-burn/command-log-availability.md` - the availability work makes a degraded state
  real rather than a banner.
