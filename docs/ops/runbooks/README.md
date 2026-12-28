---
last_reviewed: 2026-12-28
owner: Freegle dev team
---

# Runbooks

Short, non-sensitive summaries of what to do for recurring operational events. The
detailed, host-specific steps (which reference internal hosts and are therefore not
public) are maintained in the ops team's operational notes; these summaries describe the
shape so anyone can understand the impact.

## Background-host reboot

The background host runs the batch (Laravel) scheduled jobs, log aggregation, and the
local spatial, routing, geocoding and email-rendering (MJML) services.

- **Stays up during the reboot:** the member site, the database and the application APIs,
  which are hosted separately. Members and moderators keep using Freegle.
- **Pauses during the reboot:** the batch crons (digests, notifications, reposts), and the
  locally hosted spatial, routing, geocoder and MJML services.
- **After the reboot:** work through the verification checklist - confirm the batch
  scheduler is running, the spatial and routing services have finished their in-memory
  rebuild (several minutes), and email rendering and log shipping are flowing again.

Because the spatial and routing services rebuild their graph on start, expect a few
minutes before rippling, browse ordering and the digest are fully back.

## Edge-tier change

Changes to the production-facing "edge" services (map tiles, wiki, image delivery) are
being brought into the same Compose stack as batch processing, one step at a time.

- Each step (adopting a container into the stack, retiring a superseded service, removing
  a stale reverse-proxy entry) is designed to be **independently reversible** and
  **human-gated**.
- Roll changes forward one at a time and verify each before the next, so any single step
  can be undone cleanly.

## Images: the upload spool and the object store

Uploaded photos go to a local spool and on to an S3-compatible object store within a
minute or two. [The runbook](images-to-object-storage.md) covers how reads are answered,
the bucket check, and what happens if the bucket is unreachable.

## Archived images off Azure

The photos V1 archived to Azure are copied into our bucket a little at a time, never faster
than Azure's free monthly transfer allows, measured from Azure's own figures. Any charge stops
the copy until a person looks. [The runbook](azure-archive-migration.md) covers setting it up,
watching it, and closing the account at the end.

## Deployment spend optimisation

A recurring, mostly disk-focused sweep to keep hosting spend down: reclaim wasted space,
right-size volumes, and move data to a cheaper storage class. It covers the estate-wide
audit, the waste patterns that keep recurring, the storage cost model, and the safety
gates (Galera rules, the "do not full-prune the edge host" trap, and verifying the mail
host after any change).

- Full steps: **[deployment-spend-optimisation.md](deployment-spend-optimisation.md)**.
- Run roughly monthly, or when a host crosses ~75% disk use.

## Quarterly Royal Mail address data (PAF)

Every three months AFD email the board an unlock key for the new Royal Mail address release.
An Admin opens the PAF Database Update row on SysAdmin, Housekeeping, and pastes it in. The
server downloads, unlocks and applies the release in the background; the pop-up shows its
progress.

- Full steps: **[paf-address-data.md](paf-address-data.md)**.

## Annual AGM category on Discourse

Once a year the AGM gets its own Discourse category, which every user is put on
"Watching" so the announcements reach them. Set up, announced and closed with the
`discourse:agm` artisan command, run by hand in three separate steps.

- Full steps: **[agm-category.md](agm-category.md)**.
- The steps are separate on purpose: switching Watching on before the information
  posts exist means every draft notifies the whole forum.

## Outbound relay throttled by a provider

A large receiving provider (Yahoo's estate is the usual one) starts answering
`421 4.7.0 temporarily deferred` to one of the relay's sending addresses. Mail to that
provider queues on the relay; the batch side notices and pauses generation for it.

- The relay warms its other sending addresses against that provider and routes the
  provider's mail to whichever one is being accepted, automatically and per provider.
- Full description: **[outbound-relay-ip-warmup.md](outbound-relay-ip-warmup.md)**.
- If you are not yet sure the relay is the problem, start with
  **[how an email gets sent](../reference/outbound-mail.md)** - it separates our own
  delay from a provider throttling us, which call for opposite responses.
- Pause the every-minute automation before touching its state by hand, and judge an
  address on sustained deliveries, never on a one-off probe.

## Restarting a database node, or rejoining one to the cluster

The database is a Galera cluster of two data nodes and an arbitrator. A node that is stopped cleanly rejoins by
itself on the next start, catching up incrementally if the others' write-set cache still
covers its downtime and by a full copy from a donor otherwise. The service wrapper does the
position recovery and refuses two unsafe automatic starts; nearly every manual step beyond
stop and start makes a rejoin slower.

- Full steps: **[database-node-restart-and-rejoin.md](database-node-restart-and-rejoin.md)**.
- Stop with the service, never a kill; do not remove the data directory or touch the state
  file; a joining node refusing connections for 10 to 18 minutes is a full copy in
  progress, not a hang.

## Weekly OS patching and reboots

`freegle-maint` patches each production machine and reboots it when the patching needs
it: one machine per night on a weekly rotation, never two at once. Around a reboot it
moves traffic and work off the machine first and verifies everything on it before moving
them back. It ships as dry runs until a person names each machine as live.

- Full description, schedule, gates and how to turn it on:
  **[automated-host-maintenance.md](automated-host-maintenance.md)**.
- `freegle-maint status` shows the state; `freegle-maint pause` stops all of it.
- The load balancer has no standby, so its reboot is a short outage, accepted at 04:00 UK
  time on Monday.

## CookieYes watchdog says the login is lost

The weekly `cookieyes:check` job (see
[the developer page](../../developers/reference/cookieyes-watchdog.md)) emails Geeks and
fails the `cookieyes` housekeeping task when its CookieYes login has expired or been
revoked. Nothing member-facing is affected: the cookie banner keeps working. Only the
weekly checks and monthly scans stop until someone logs in again.

- The CookieYes account owner runs `php artisan cookieyes:authorize` on the batch host,
  opens the link it prints, clicks Allow, and then runs it again with `--callback` set to
  the address the browser landed on.
- To verify, run `php artisan cookieyes:check`, which should record a result for the
  `cookieyes` task on the ModTools Sysadmin housekeeping list.

## A spam wave is going out: lockdown

The lockdown switch stops anything members write from reaching anyone else while Freegle
stays up. Any Support user presses it from the Lockdown tab in Support tools, or on the
batch host with `lockdown:on`. Nothing lifts on its own; lifting is a sequence of switches.

- Full steps: **[lockdown.md](lockdown.md)**.
- Check the "Taking effect" list after pressing: every batch job should tick within
  seconds, and "Sent since the press" should stay at 0.

## A "possible chat scam wave" mail arrives

`chat:scam-wave-detect` runs every 15 minutes and mails geeks@ when the same chat text
comes from many senders. The mail quotes the text, so read that first: it is often members
saying the same ordinary thing.

- How to read it and what to do: **[chat-scam-wave.md](chat-scam-wave.md)**.

## The weekly "Server sizing" mail

`servers:rightsize-report` mails it every Monday. It says whether each rented server is the
right size and which disks are filling. It only reads; a resize is yours to do.

- How to read it and what to check before acting: **[server-right-sizing.md](server-right-sizing.md)**.

## Claude broker on the docker host

The AI support helper and Community News reach Freegle's Claude accounts through a broker
container, `claude-broker`, rather than holding a token themselves.

- Full steps: **[claude-broker.md](claude-broker.md)**.

## The map is out of date, or needs loading again

The map on the site is brought up to date every Monday. **Map Data Update** or **Map File** on
the SysAdmin Cron Jobs tab goes red when that fails.

- To go back to the picture tiles at once: `scripts/maintenance/freegle-map-file off`.
- Weekly update, loading a map from scratch, and switching to it: **[map-data.md](map-data.md)**.

## Adding a runbook

Keep summaries here **non-confidential**: describe impact, what pauses, what stays up, and
the verification shape. Put host names, IPs and credentials in the internal operational
notes, never here.
