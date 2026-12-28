---
last_reviewed: 2026-12-28
owner: Freegle ops
covers:
  - scripts/maintenance/**
  - iznik-batch/app/Monitoring/**
  - iznik-server-go/housekeeper/housekeeper.go
  - iznik-batch/app/Console/Commands/Cron/**
  - iznik-batch/config/cron_tab.php
---

# Automated host maintenance

`freegle-maint` patches the operating system on each production machine and reboots it
when the patching needs it. It does one machine per night, on a weekly rotation, and only
ever one at a time. Around every reboot it uses the same graceful procedure a person
would: traffic and work move off the machine first, and come back only after everything
on it has been verified.

It is shipped switched off. Every scheduled run is a dry run until a person names a
machine as live (see [Turning it on](#turning-it-on)).

The code is in [`scripts/maintenance/`](../../../scripts/maintenance/). The procedure it
automates for the data nodes is
[Restarting a database node](database-node-restart-and-rejoin.md#cycling-a-data-node-and-both-in-turn).

## Where it runs

Everything starts on the Docker host, which already reaches every other machine over
ssh for deploys. That makes one lock, one log and one alert path for the whole estate.

| Piece | What it is |
|---|---|
| `scripts/maintenance/freegle-maint` | The command. `lib/` holds one file per kind of machine plus the shared checks. |
| `systemd/freegle-maint-<slot>.timer` | One timer per slot, calling `freegle-maint@<slot>.service`. |
| `systemd/freegle-maint-resume.service` | Runs at boot, only after a Docker-host maintenance reboot, to verify the host. |
| `/etc/freegle-maint/freegle-maint.env` | Local settings, not in git. `freegle-maint.env.example` lists them. |
| `/var/lib/freegle-maint/` | The lock, the failure marker, and one directory per run with its summary and ledger. |
| `/var/log/freegle-maint/maint.log` | One JSON line per event, also written to the journal. |

## Schedule

Times are UTC except the load balancer, which is UK time. Each run refuses to start
outside its start window.

| Slot | When | Machine | Why this time |
|---|---|---|---|
| `lb` | Monday 04:00 UK time | the load balancer | The overnight low, when its reboot outage is accepted. |
| `db` | Tuesday 04:40 | the data node patched least recently | After the backup drain and the backup's desync on db2, before the morning digest. Each data node is done every other week, and never both in one week. |
| `mail` | Wednesday 02:15 | bulk2 | The overnight low in outgoing mail, clear of the relay's own 05:00 log rotation. |
| `docker` | Wednesday 23:35 | the Docker host | After the 23:00 jobs and before the 00:30 log rotation and 01:00 postcode remap. Wednesday has no 23:00 digest. |
| `arbitrator` | Friday 04:40 | db1 | Three days clear of the data-node slot. |
| `reach` | Thursday 01:00 (start window 00:30–06:00) | every routing server | The night after `spatial:update-data` downloads the week's map (Wednesday 03:00), and after the Docker host's Wednesday 23:35 slot. See [Road map refresh](#road-map-refresh-reach). |

The map's own weekly jobs (Monday 01:30 and 02:30) are not slots here, because they take nothing
out of service. See [Map data](map-data.md).

Nothing runs at the weekend, the busiest time.
Slots start at least 21 hours apart. A host run refuses when the last live host run
finished less than 20 hours before, so a long run can
push the next slot to the following week; the Cron Jobs tab then shows it failed.

The `db` slot takes the data node whose last live run finished longest ago, so a slot
that was skipped or failed, or a node done by hand on another day, is made up the next
Tuesday rather than a fortnight later. A node that has never had a live run counts as
the oldest. While neither has one, the node goes by the week, counted from the Unix
epoch (db2 in even weeks, db3 in odd; swap with `MAINT_DB_ROTATION`).

When the other data node finished a live run less than 6 days before, nothing is due
that week: the slot starts no run, sends no alert, and the Cron Jobs tab shows a success
that says which node is next. That is the spacing working, not a failure.

## What every run does

1. **Preflight**, read-only. Any failure stops the run before anything changes, and the
   alert says why. See [the gates](#the-gates).
2. **Plan.** Bring the repository signing keys up to date (below), refresh the package
   lists and work out what would be upgraded, minus the
   packages this tool never touches. Decide whether a reboot is needed: the machine
   already says so (`/var/run/reboot-required`), the upgrade includes a kernel, C
   library, systemd, dbus or OpenSSL, or the uptime has reached the optional cadence.
3. **Nothing to do:** stop, with a short summary.
4. **Patch only:** install the upgrades with automatic service restarts switched off, as
   the daily unattended upgrade does. If the machine asks for a reboot afterwards, carry
   on to the reboot path. Otherwise stop.
5. **Reboot path:** drain, stop what depends on the machine, patch, reboot, wait for it,
   verify, give monitoring back, undrain. Each machine's version is below.

Upgrades never restart services by themselves during a run (needrestart is in list
mode). Whatever was running before a reboot must be running after it, checked against
a snapshot of the running systemd services and of `monit summary`. The service snapshot
leaves out services that start only when something asks for them (for example upower,
udisks2 and polkit, all D-Bus activated) and so may not be running after a clean boot;
the list is `MAINT_SVC_IGNORE_RE` in `lib/common.sh`. A service that a socket starts and
that is not enabled itself (ssh on Ubuntu 24.04, which starts with the first login) counts
as back once its socket is listening, because nothing may connect to it within the wait.
Units named `freegle-maint...` are left out too, so a run started from a one-off unit
of its own does not wait for that unit to come back after a Docker host reboot.
Until monit has
completed a check cycle after boot it reports services it has not polled yet as "Does not
exist" or "Initializing", so the check after a reboot keeps looking until every service is
OK, and fails only if one is still not OK after `MAINT_MONIT_TIMEOUT` (300 seconds).

### Repository signing keys

Vendors rotate the keys that sign their repositories. A machine still holding the old one
cannot refresh that repository, `apt-get update` fails, and the run stops before it
patches anything. So before refreshing the package lists, each run fetches the current key
for every keyring in `MAINT_APT_KEYS` (`lib/common.sh`: Google Cloud, NodeSource, Docker)
from the vendor over HTTPS. When it differs from the one on the machine and holds a public
key, it replaces it, keeps the old one beside it as `<keyring>.freegle-maint-prev`, and
puts the undo in the ledger. A keyring the machine does not have is skipped. A key that
cannot be fetched is a warning, not a stop: the package refresh then shows whether it
mattered. Repositories not in the list, such as Launchpad PPAs and Percona's (kept current
by `percona-release`), are not touched.

### Packages left alone

Some upgrades are an operation of their own, so a run never installs them. It lists them
in the summary instead.

| Machine | Excluded | Why |
|---|---|---|
| Data nodes, arbitrator | `percona-*` | A Percona upgrade is a planned cluster change. |
| Docker host | the Docker engine packages | An engine change has broken container networking before. |
| Load balancer | `haproxy` | Its upgrade restarts the only front door. |
| Mail relay | `postfix*`, only while it is serving | Upgraded during the reboot path, while both instances are stopped. |

## Data node (db2, db3)

The [graceful cycle](database-node-restart-and-rejoin.md#cycling-a-data-node-and-both-in-turn),
around a reboot. No step lets writes or reads fail while the node is down.

1. Move the other node's API off this node: change `MYSQL_HOST` or `MYSQL_HOST_READ` in
   its `.env` wherever it names this node, and restart it through monit. The check is a
   new process, 200 on `/api/group`, and the boot line naming the expected database.
2. Move the batch off this node: the same for `DB_HOST_IP` or `DB_HOST_READ_IP` in the
   repo `.env`, then recreate batch-prod. It waits for no `ripple:expand` to be running
   first. Afterwards it checks the container's database aliases, a query, every
   supervisor program RUNNING, and that the schedule parses. It releases an orphaned
   `ripple:expand` lock only when no such process exists. Then it holds the batch
   scheduler until the move-back, so that the digests and other scheduled work do not land
   on the other node while it carries every member request. Jobs still running after 90
   seconds get SIGTERM. The queue workers, mail spoolers and mail receiver keep running.
3. Drain this node's API (`monit unmonitor`, then `SIGQUIT`) and wait for the load
   balancer to mark it DOWN with the other node UP.
4. Unmonitor the spatial, routing and MySQL checks, wait until monit shows them "Not
   monitored", then stop the monit daemon. Monit is off at boot on data nodes, so nothing
   restarts anything against a node that is still resyncing.
5. Patch. Percona stays where it is.
6. Check the other node is Synced and Primary, then `systemctl stop mysql`. Confirm no
   `mysqld` is left and `grastate.dat` says `safe_to_bootstrap: 0`.
7. Reboot and wait for a new boot id.
8. Wait for Synced at full cluster size. One retry of `systemctl start mysql` is allowed
   for the two cases the runbook names: the five-minute reboot gate, and the IST handshake
   that fails with "wrong seqno". The retry waits until the node has been up five and a
   half minutes: a "wrong seqno" failure leaves `seqno: -1`, which the gate refuses before
   then. A full state transfer is left to run. The other node must stay Synced throughout.
9. Start monit, take the API off it at once, and monitor every other service explicitly. The
   API's monit check is `onreboot nostart`, because monit's default starts every service after
   a reboot whatever was unmonitored before it; that put an API in front of members before its
   routing server could answer. The spatial and routing servers are taken off monit in the
   same step. Start them if they are not running, with the start program from their monit
   check but not through monit, so that monit does not check a server that is still starting,
   mail it as failed and restart it.
   Wait for spatial `/health`, routing `/health` and its internal route (monit's grace
   would report a dead routing server as OK), then monitor both. Only then start the API,
   and monitor it once it answers, since
   the load balancer sends members to it as soon as it answers, and an API whose routing
   server is down fails every reach question. Verify the API, its boot line, no panics in
   its log, and monit all OK.

Every API restart, here and in steps 1 and 11, waits until the API has kept one process
for two and a half minutes with monit reporting it OK. monit's check runs its retries back
to back straight after a start, finds the port not yet open, and restarts the API a second
time, so a process that has already answered can still be replaced.
10. Wait for the load balancer to mark the node UP in both backends.
11. Move the batch back, which starts its scheduler again, then the other node's API. The
    order matters: this node's API is already UP, so the load balancer is never left
    without an API server.

The summary says whether the node rejoined by IST or by a full copy (SST). After an SST,
check the donor's write-set cache the next day, as the runbook says.

## Arbitrator (db1)

Its maintenance causes no outage, because it starts only while both data nodes are
Synced at full cluster size and both APIs answer 200: without it they keep quorum with
two votes of three, and writes continue. The run stops `garbd` cleanly before patching, even when
no reboot is needed. A clean leave is one view change, while an arbitrator that stalls
under patching on that small machine can flap and cost the cluster its primary component. After the patch or
reboot it checks `garbd` is active, monit watches it, and both data nodes show the full
cluster size again.

## Load balancer

There is one load balancer and no standby or floating address. Rebooting it is an outage
of everything it fronts: the API, ModTools, uploads and image delivery. No drain avoids
that, so the outage is accepted at 04:00 UK time on Monday, and the slot reboots when
patching needs it. With `MAINT_LB_ALLOW_REBOOT=0` it patches in service only and reports
a pending reboot in the alert. Before a reboot it validates the
configuration on disk with `haproxy -c`, and afterwards checks every backend has a
server UP and the public probe answers 200.

## Docker host

The orchestrator runs here, so it cannot watch its own reboot. The drain stops the batch
scheduler and waits for running scheduled jobs to finish. If they do not finish in time,
it restarts the scheduler and stops without rebooting. Then it stops the queue workers
and mail spoolers, which finish their current work; the mail spool stays on disk. It
patches, writes a resume marker and reboots.

At boot `freegle-maint-resume.service` sees the marker and verifies: every container that
ran before runs again, each health-checked one healthy (the spatial graphs take minutes),
every batch supervisor program RUNNING, the schedule parses, the batch can query its
database, Loki is ready, the status container runs, and monit is all OK. The lock is held
across the reboot. The run refuses to start if the resume unit is not enabled.

While it is down the member site, ModTools, the API and the database stay up. Batch
jobs, incoming reply mail, tiles, geocoding, the wiki, uploads and image delivery pause.

## Mail relay (bulk2)

The relay runs two postfix instances. Every check names its instance, as
[the mail traps](../../../.claude/rules/mail-and-data.md) require. Mail survives a reboot:
both queues are on disk, and while the relay is down the batch's spool keeps what it
could not hand over and retries.

The drain unmonitors the three postfix checks and stops the primary instance first, so
nothing new comes in and nothing more is handed to the warm instance. Then it stops the
warm instance, both through systemd. After the reboot both instances must be running,
and mail must be moving: at least one real delivery from the primary within 15 minutes.
The loopback hop to the warm instance logs like a delivery and is excluded on both its
tag and its address. A warm instance with no delivery yet is reported but is not a
failure, because it carries only the providers we pace.

## Road map refresh (reach)

`spatial:update-data` downloads the map and rebuilds the deprivation file on the Docker
host each week. The routing servers do not read the map: they load a saved road network
and region layout (the reach artifacts), and every post's stored notes are tied to one
layout by its fingerprint ([spatial servers](../../developers/reference/spatial-servers.md#the-artifacts-and-the-stored-notes-are-one-versioned-pair)).
The `reach` profile carries a new map into all of them: the spatial container on the
Docker host, which the batch calls, and the routing servers on db2 and db3, which serve
members. It is the procedure of the 3 September 2026 layout change, automated with the
same gates.

1. **Preflight.** The pairing record (`config.reach_partition_fp`), the Docker host's
   artifacts and every routing server agree on one layout; each node's routing source
   matches the Docker host's checkout (otherwise: deploy routing first); there is room
   for a second artifact set on every machine.
2. **Housekeep the previous refresh.** Copy each staged note into the live column, delete
   the previous layout's leaf rows one post at a time, and drop the kept previous
   artifacts. It refuses within 6 days of a switch (`MAINT_REACH_HOUSEKEEP_MIN_DAYS`; six because a weekly refresh comes back a few minutes short of seven whole days),
   which is how long a cheap rollback stays possible. A run that finds the live layout still inside that window does nothing else and reports success: the schedule waiting, not a failure. It must run before the next
   staging, which overwrites the staged column. A run on an unchanged map does only this.
3. **Build.** Rebuild the spatial image from the checkout, then in a throwaway container
   build the road network from the map and deprivation file, divide it into regions and
   build the region tables, into `iznik-routing-go/data/reach.next`. The new layout's
   fingerprint is read from the tables' header.
4. **Stage.** Work out every post's notes under the new layout (`reach labels-export`)
   and write them beside the live ones (`reach labels-apply`: `reach_labels_next` and
   leaf rows stamped with the new fingerprint), one post per statement. Members see
   nothing yet.
5. **Ship.** Copy the artifacts and the deprivation file to each node, beside the live
   ones, and check the copy carries the new fingerprint.
6. **Switch**, back to back: a top-up export and apply for the posts that arrived since
   step 4; the pairing record set to the new layout; then the Docker host's container (recreated, since the image and settings are unchanged),
   db2, db3, each stopped, swapped (the live artifacts kept as `reach.prev`), started
   through monit and required to serve the new fingerprint, with the reach engine and a
   route answering, before the next is touched.
7. **Strand pass.** Posts labelled by the old engine between the top-up and the switch
   have their note cleared and are labelled again by `ripple:backfill-reach-labels`.

A failure before step 6 changes nothing members see; the next run starts again. A
failure during step 6 stops where it is and holds the lock as FAILED, with the ledger.

To roll back, before the next housekeep: `freegle-maint run reach --rollback --live`. It
sets the pairing record back, swaps `reach.prev` back on every server, restarts them in
the same order, and relabels any post written by the rolled-back layout. Its state is in
`/var/lib/freegle-maint/reach/`.

## The gates

Preflight refuses, and changes nothing, if any of these holds:

- Maintenance is paused, an earlier run failed and was not cleared, or another run holds
  the lock.
- It is outside the slot's start window, or less than 20 hours since the last live run.
- A deploy is running or a deploy log was written in the last 6 hours, a service binary
  on a data node changed in that time, or a hand-run graceful cycle is in progress.
- **Data node:** either data node not Synced (state 4), cluster size not 3, not Primary,
  not ready, desynced, or with flow control paused; `garbd` not active; the node not under
  plain systemd (a hand bootstrap needs a person); inside the backup drain, or a backup
  or state-transfer process running; less than 40 GB free in the data directory, or more
  than 4 write-set cache page files, on either node; the other node with less than 6 GB
  memory free or a write-set cache covering less than 90 minutes at the write rate of the last
  five minutes; any API, spatial or
  routing check not 200 on either node; monit not all OK; the load balancer not showing
  both API servers and the other node's routing server UP; an API or batch database
  setting naming neither node, or batch-prod running with settings that differ from its
  `.env`; batch-prod unhealthy or running a daily digest or a backup; the other data node
  done within 6 days (a manual `run`; the timer reports that week as not due instead).
- **Arbitrator:** either data node unhealthy as above, or its API not answering;
  `garbd` not active or not enabled at boot; monit not enabled at boot.
- **Load balancer:** HAProxy not active or not enabled; `haproxy -c` failing; a backend
  with no server UP; the public probe failing.
- **Docker host:** the Compose unit not active; the resume unit not enabled; the Compose
  configuration not validating; batch-prod unhealthy; the data nodes unhealthy.
- **Mail relay:** an instance not running or failing `postfix check`; a queue large
  enough to mean a bulk send is in progress; the batch spool over 20,000 pending; a bulk
  mail command running in batch-prod.
- Any machine: less than 5 GB free on its root filesystem, or monit not all OK.

Every threshold is a setting in the env file.

## When a run fails

Before the first change, a failure is an abort: the lock is released and the alert says
the run was skipped and why.

After patching in service but before the drain, the machine is still in its normal
shape. The run stops, releases the lock, and the alert lists the patches installed. This
is also what happens when a reboot turns out to be needed but the window has passed or
maintenance was paused meanwhile: the reboot waits for the next slot.

Once the drain has started, the run stops where it is and does not push on. Each step is
ordered so that stopping at any point leaves the service whole. For a data node, for
instance, everything is already on the other node. The lock is kept as `FAILED`, so no
other maintenance starts on top. The alert carries the ledger: every change made, in
order, with the command that undoes it. A run that dies without reaching its own
failure handling leaves its active marker behind. The next run treats that as a failure
too.

After dealing with it, `freegle-maint clear-failed`.

## Alerts and logs

Alerts go the way monit's do: mail through the local mail transfer agent to the address in
monit's `set alert` line, unless `MAINT_ALERT_EMAIL` is set. There is one mail per run:
the outcome, the ledger, and the run's log. Dry runs mail their summary too while
`MAINT_MAIL_DRY_RUN_SUMMARY=1`. A successful data-node run includes the API 5xx count
per node over the run, from Loki.

### In ModTools

Each timer run is also recorded on the **Cron Jobs** tab of the ModTools Sysadmin page,
under Host Maintenance, through `php artisan cron:record` in batch-prod. Each job's
name, schedule and overdue interval are in
[`iznik-batch/config/cron_tab.php`](../../../iznik-batch/config/cron_tab.php), which
`cron:publish-tab` adds to the tab's registry alongside the scheduled commands:

| Job | Shows |
|---|---|
| `freegle-maint <slot>` | The slot's last outcome, with its log when the row is expanded. A run that was skipped, stopped or failed shows as failed. A dry run's log starts with "Dry run:". A slot that has not run for a week and an hour shows overdue. |
| `freegle-maint rollout` | Which hosts are live and which are still dry runs. While any host is still on dry runs it is refreshed only when that set changes, so it shows overdue when no host has been made live for 14 days. Once every host is live it is refreshed on every timer run, so it stays green. |

### Patch freshness

Separately from the timers, the batch monitor probes every host every 10 minutes and
records how long security updates, or a required reboot, have been pending, as a
`host-patch <host>` row under Host Maintenance. It does not matter whether the host's
maintenance is live or still a dry run, and it covers the packages `freegle-maint`
leaves alone (Percona, Docker engine, HAProxy, postfix).

| Row | Shows |
|---|---|
| `host-patch <host>` | Green with "up to date", or with how long something has been pending ("3 security updates pending for 2 days"). Red once it has been pending longer than the host's limit: 9 days by default (7 for the weekly run plus 2), 16 for db2 and db3 (14 plus 2, as they alternate weeks). Overdue when the monitor has not reached the host for over two hours. |

The limits are `FREEGLE_MONITORING_PATCH_MAX_AGE_DAYS` and
`FREEGLE_MONITORING_PATCH_MAX_AGE_OVERRIDES` in `.env.background`. The pending-since time is
kept in the row's own output, on its last line, so no table changed. Pending patches and
reboots no longer turn the ModTools status light amber. That light now shows only monit
failures and hosts that cannot be reached.

### What the red number counts

The red number on the **Cron Jobs** tab counts every active job in the registry whose last
run failed, that has never run, or that is overdue. A job is overdue once it has missed its
next run by more than a grace period: one whole interval, capped at an hour, and at least
two minutes. The server counts it, and the table on the tab applies the same rule, so the
number and the crosses always agree. The Host Maintenance rows are part of that count, so a
patch that is not happening, a reboot nobody did, and a timer that stopped all show there.

Runs started by hand with `freegle-maint run` are not recorded. `freegle-maint report`
refreshes the rollout row straight away, for instance after editing `MAINT_LIVE_HOSTS`.
Recording never fails a run. When batch-prod cannot be reached it logs a warning, and the
mail still goes.

## Turning it on

Each step is deliberate, and each machine is turned on separately.

1. On the Docker host, install the units:
   `cp scripts/maintenance/systemd/* /etc/systemd/system/ && systemctl daemon-reload`.
2. `mkdir -p /etc/freegle-maint` and copy `scripts/maintenance/freegle-maint.env.example`
   to `/etc/freegle-maint/freegle-maint.env`. Leave `MAINT_LIVE_HOSTS` empty.
3. `systemctl enable freegle-maint-resume.service`.
4. Enable the timers:
   `systemctl enable --now freegle-maint-{db,mail,arbitrator,docker,lb,reach}.timer`.
   Every run is now a dry run. Each mails what it would have done.
5. After a week of clean dry runs, add one machine to `MAINT_LIVE_HOSTS`, for example
   `db2-internal` (the read node). Watch its first live run.
6. Add the rest one at a time, a week apart. The names are `db2-internal`,
   `db3-internal`, `db1-internal`, `bulk2-internal`, `ha-internal`, `docker` and
   `reach`. Run the first live `reach` refresh by hand and watch it.

To run one machine by hand, as root on the Docker host:

```
freegle-maint run db2-internal                    # dry run: real preflight, prints every action
freegle-maint run db2-internal --live             # for real, inside the window
freegle-maint run db2-internal --live --force-reboot --ignore-window
```

`--force-reboot` reboots even when patching does not need it. That is the way to clear
a slow leak that only a restart cures. `MAINT_FORCE_REBOOT_DAYS` does the same on a
cadence.

## Operating it

| To | Run |
|---|---|
| See the state: pause, failure, lock, which data node is due, recent runs, timers | `freegle-maint status` |
| Refresh the rollout row in ModTools after changing `MAINT_LIVE_HOSTS` | `freegle-maint report` |
| Stop all maintenance from starting | `freegle-maint pause <reason>` (writes `/etc/freegle-maint/PAUSE`) |
| Allow it again | `freegle-maint unpause` |
| Release a failed run's lock, after dealing with it | `freegle-maint clear-failed` |
| Refresh the road map by hand (dry run first) | `freegle-maint run reach`, then `--live` |
| Make the last road map switch permanent now | `freegle-maint run reach --housekeep-only --live` |
| Put the previous road map back | `freegle-maint run reach --rollback --live` |

A run checks the pause file when it starts, before its first change, and again just
before the drain, so pausing stops a run in progress at the next of those points. Once
the drain has started the run completes its cycle, because stopping half way would leave
the machine drained.

## What it does not do

- Upgrade Percona, the Docker engine or HAProxy.
- Clear a leaking write-set cache. It refuses to run when the page files show one, and
  the [cure](database-node-restart-and-rejoin.md#the-write-set-cache-after-the-node-has-served-an-sst)
  stays a hand procedure.
- Recover a node that will not rejoin, beyond the one retry. It alerts and leaves
  everything on the other node.
- Reboot the load balancer outside its window, or with `MAINT_LB_ALLOW_REBOOT=0`.
