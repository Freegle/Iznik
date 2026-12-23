---
last_reviewed: 2026-12-23
owner: Freegle dev team
covers:
  - docs/ops/reference/database-read-write-split.md
  - docs/ops/reference/database-index-hygiene.md
  - docs/ops/reference/spam-and-abuse.md
  - docs/ops/reference/sysadmin-duties.md
  - docs/developers/reference/spatial-servers.md
---

# Domains, services, and runbooks

## Public services

| Service | What it is |
|---------|-----------|
| **ilovefreegle.org** | The member site (Nuxt build, served from Netlify). |
| **modtools.org** | The moderator app (Nuxt build from the same repo, `modtools/`). |
| **v2 API (Go)** | The application API. |
| **uploads / delivery** | Image upload (tusd) and resizing/delivery (weserv) - the edge tier. |
| **tiles / geocode / wiki** | Map tiles (OSM), place search (geocoding), and the volunteer wiki. |

Which machine serves each of these, and how requests are routed to them, is in
[Production topology](production.md). The local development equivalents (the
`*.localhost` domains) are listed in the root [../../README.md](../../README.md) and
are development-only.

## Spatial and routing services

The **routing** and **spatial** Go services back rippling, browse and the digests. Useful
operational facts (from their component READMEs and
[../developers/reference/spatial-servers.md](../developers/reference/spatial-servers.md)):

- They hold a graph of the country in memory, so their memory footprint is substantial
  (multiple gigabytes).
- They rebuild that graph on start, which takes several minutes, so a restart is not
  instant.
- Rippling, the daily digest and browse depend on them being up.
- The routing server reads the database through `MYSQL_*` settings. Production stays on MySQL. It can read
  PostgreSQL instead when `DB_ENGINE=postgres` and the `PGSQL_*` settings are set; nothing on live uses
  that, and an unrecognised `DB_ENGINE` makes it run without a database, not on the other engine (see
  [../developers/reference/database-engines.md](../developers/reference/database-engines.md)).
- On the database nodes monit starts the routing server as its own systemd unit with 4 GB of
  memory the kernel may not reclaim or swap, and `system.slice` carries the same 4 GB
  reservation (`systemctl set-property system.slice MemoryMin=4G`), without which the unit's
  reservation has no effect. The standby node's router is idle until a failover; unprotected, its
  graph went to swap within hours, and the first requests after a failover were then slow enough
  to stop reach checks altogether.

Plan restarts of these services with that warm-up time in mind.

### Refreshing the map

The graph is built from an OpenStreetMap extract on disk. Anywhere the extract leaves out
has no roads, so posts from there get no reach at all - that is how the Isle of Man and the
Channel Islands were dark. Build a replacement with
`iznik-routing-go/scripts/build-osm-pbf.sh`, which fetches all four extracts we need and
checks every named region has roads in it before it installs anything.

Each week `spatial:update-data` downloads the same four extracts on the Docker host,
merges them, and publishes the result only when every region has a road network.

Putting the new file on a host is not enough on its own. When `REACH_DIR` is set the
service loads the saved graph and region files and never opens the extract, and every
post's stored notes belong to one region layout. The `reach` profile of `freegle-maint`
carries a new map into every routing server the next night: it builds the files, stages
every post's notes for the new layout, and switches one server at a time
([automated host maintenance](runbooks/automated-host-maintenance.md#road-map-refresh-reach)).
Do not rebuild the saved graph on one host by hand: a host serving a different layout
from the stored notes refuses to answer reach questions.

## Database

Production splits database **reads and writes** across hosts; the application routes
queries accordingly. The reference is
[./reference/database-read-write-split.md](./reference/database-read-write-split.md). The schema is
owned by Laravel migrations (see [../developers/apis-and-data.md](../developers/apis-and-data.md)).

Before adding or removing an index, and to check the migrations still describe the schema
production actually has, see
[./reference/database-index-hygiene.md](./reference/database-index-hygiene.md). Index read
counters must be summed across every cluster node - one node alone makes almost everything
look unused.

## Mail and spam filtering

Incoming mail is processed through a filtering stack: a milter-based spam check at SMTP
time plus an application-layer content check running in parallel, with mail then routed to
the batch processor. The layers, the thresholds and where to tune them are in
[./reference/spam-and-abuse.md](./reference/spam-and-abuse.md), along with the
application-layer content checks, what a block keyword does to chat, posts and incoming mail (including
the backfill that runs when one is created) and the reasons there is no AI moderator. When
a wave outruns those layers, that page also covers the [lockdown](runbooks/lockdown.md)
switch, which holds member content back from everyone until a person lifts it.

## Backups

At an architecture level:

- **Logs** are backed up from Loki to cloud storage with cross-region replication and
  daily snapshots, under tiered retention (short, medium and long term for different log
  categories). See [./reference/logging.md](./reference/logging.md).
- **Database** backups are the "Yesterday" system. A nightly job takes a physical backup
  of the production database (Percona XtraBackup), streams it to a dedicated cloud VM,
  prepares it, and snapshots it. The same VM then **restores that snapshot into a
  complete, running copy of the site**, which volunteers can browse to see what the
  service looked like yesterday.

  This design means the backup and the restore test are the same job. A backup that
  cannot be restored shows up as a Yesterday environment that will not come up, rather
  than during a real incident. That is the main reason Yesterday exists; being able to
  look at yesterday's data is a bonus.

  Two things to know before you rely on it:

  - **ModTools shows a failed restore, but nothing pushes it at anyone.** The ModTools home
    page carries a Yesterday panel that turns to a warning when the copy is stale, the
    restore failed, or the machine cannot be reached. Somebody has to look, which is why it
    is on the daily list in
    [./reference/sysadmin-duties.md](./reference/sysadmin-duties.md).
  - **The useful log is the restore monitor service journal**, not the cron log. The cron
    log reports a bare failure with no cause; the service journal shows which stage broke.

  The mechanics - the snapshot scheme, the sizing, and the scripts - are documented in
  [`yesterday/README.md`](../../yesterday/README.md). Credentials for the VM and the cloud
  project are in the ops password vault; see
  [../getting-started/accounts-and-access.md](../getting-started/accounts-and-access.md).

## Runbooks

Operational runbooks are indexed in [runbooks/](runbooks/README.md). They describe, at a
non-sensitive level, what to do for recurring operational events such as a background-host
reboot or an edge-tier change. The detailed, host-specific steps are maintained in the ops
team's operational notes rather than reproduced here.

Routine OS patching and the reboots it needs are automated, one machine per night on a
weekly rotation, with the graceful drain around every reboot: see
[automated host maintenance](runbooks/automated-host-maintenance.md).
