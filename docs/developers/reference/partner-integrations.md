---
last_reviewed: 2026-12-02
owner: Freegle dev team
covers:
  - iznik-batch/app/Console/Commands/Integrations
  - iznik-batch/app/Services/ReachVolunteeringService.php
  - iznik-batch/app/Services/WhatJobsService.php
  - iznik-batch/app/Services/LoveJunkService.php
  - iznik-server-go/queue/queue.go
  - iznik-batch/app/Console/Commands/Queue/ProcessBackgroundTasksCommand.php
---

# Partner integrations

Freegle does not stand alone. Other reuse and volunteering organisations either send us
content, take our content, or both. This page is the inventory: who they are, which
direction the data flows, and what breaks.

Every one of these is **someone else's system**. When one stops working, the first question
is not "what did we change" but "what did they change".

```mermaid
flowchart LR
    subgraph IN[Content coming in]
      RV[Reach Volunteering] --> V[(volunteering)]
      WJ[WhatJobs] --> J[(jobs)]
      RCW[Repair Cafe Wales] --> E[(community events)]
      RP[The Restart Project] --> E
    end
    subgraph BOTH[Members and posts both ways]
      TN[TrashNothing]
    end
    subgraph OUT[Our posts going out]
      LJ[LoveJunk]
      FA[freebiealerts.app]
      YB[yeybu.com]
    end
    TN <--> F[Freegle]
    F --> LJ
    F --> FA
    F --> YB
```

## TrashNothing

By far the biggest and the most important. TrashNothing is a separate reuse site whose
members use Freegle as one national site (the community model was removed in this experiment;
only `partner_areas` remains, which is how TrashNothing still addresses its members). Their members appear in our database as real members with
addresses at `*@user.trashnothing.com`, so a great deal of Freegle traffic is theirs.

Because it is large and long-standing it has its own page:
[trashnothing.md](trashnothing.md). Read that before touching anything that touches
posting, replying or member email, because a change that works for a Freegle member can
easily break for a TrashNothing one - their posts and replies arrive by **email**, not
through our website.

A promise made on TrashNothing reaches us naming nobody, so the "promised to someone else"
notice to other repliers is not sent for it (`handleMessagePromised`).

Config: `freegle.trashnothing_domain`, `freegle.trashnothing.api_base_url`.

## LoveJunk

LoveJunk is a paid-for junk collection marketplace. Freegle Offers are syndicated to it so
that an item nobody freegles has a route other than landfill; a member can accept a paid
collection quote.

- Command: `integrations:sync-lovejunk`
- Config: `freegle.lovejunk.api`, `freegle.lovejunk.secret`
- Clearances are not sent: LoveJunk takes one item per post. A post Freegle split into items
  automatically is sent as the one post it was written as, with the member's own photos and not
  the per-item crops ([auto-split.md](auto-split.md)).
- The syndication path is described in [trashnothing.md](trashnothing.md), since TN
  brokered it.

## freebiealerts.app and yeybu.com

Two third-party sites that list free items. They take the same feed through the same API,
so one set of tasks serves both. We push post events to them rather than letting them poll
us.

This one is **event-driven from the Go API**, not a scheduled sync. `iznik-server-go`
queues a background task when a post's state changes:

| Task | When |
|---|---|
| `freebie_alerts_add` | An Offer is approved and live |
| `freebie_alerts_remove` | The post is taken, withdrawn or deleted |

The tasks go into `background_tasks` (see `iznik-server-go/queue/queue.go`) and are
processed by the batch tier. Config: `freegle.freebie_alerts.api_url`
(`https://api.freebiealerts.app`) and `freegle.freebie_alerts.api_key`; `freegle.yeybu.api_url`
(`https://db.yeybu.com/feeds/v1`) and `freegle.yeybu.api_key`. The keys live in
`.env.background` on the batch host (`FREEBIE_ALERTS_KEY`, `YEYBU_KEY`). A partner with no key
is skipped, and one partner failing does not stop the other getting the post.

What is sent: Offers only, approved, with a location, no outcome yet, not clearances, and not
posts that came from TrashNothing (TN feeds both partners itself). A post Freegle split into
items automatically is not a clearance and is sent like any Offer, without the per-item crops
of its photos ([auto-split.md](auto-split.md)). The create body is `id`,
`title`, `description`, `latitude`, `longitude`, `images` (comma-separated URLs) and
`created_at`. Delete has no body. Create is an upsert on their side and a delete for an unknown
id succeeds, so a repeat is harmless. Edits after a post goes live are not pushed.

A timeout, connection failure, 408, 429 or 5xx from a partner is retried for that partner alone:
a new task row carrying `feed`, `first_failed_at`, `retries` and `alerted`, with `created_at` set
to when it falls due (the queue only takes rows that are due). The delay doubles from a minute to
a cap of half an hour. Partner outages are usually short, so each failure is a warning until it
has gone on for an hour, then one error to the log and Sentry, and another when it is given up
after a day. Any other refusal means our request is wrong, so it goes to Sentry at once and is
not retried; a 404 on a delete means they never had the post.

A retry can fall due after the post has changed. A retried create works out what to send when it
runs, so a post taken, withdrawn or deleted in the meantime sends nothing. A retried delete is
skipped if the post is live again, since a fresh create has gone out since. A first delete is not
checked, because it is queued as the post goes and the change may not be readable yet.

Because removal is a queued task, a post that has gone can briefly still be advertised
elsewhere. That is expected; if it persists, look at whether the queue is being drained.

## Reach Volunteering

Reach Volunteering lists volunteering opportunities for charities. We pull their
opportunities into our `volunteering` table so they appear alongside Freegle's own
volunteering listings.

- Command: `integrations:sync-reachvolunteering` (has `--dry-run`)
- Service: `ReachVolunteeringService`
- Config: `freegle.reach_volunteering.feed_url`, `username`, `password`,
  `fetch_attempts` (3), `retry_delay_seconds` (30)
- Each opportunity is shown around its postcode. The batch does not route, so its reach is
  the fallback radius, `freegle.local_reach.fallback_miles` (15 miles), rather than a drive
  time. Members add their own with a drive-time slider; see `iznik-server-go/localreach`.

**Known fragility, already handled in code:** their Drupal feed intermittently returns a
PHP fatal-error page (execution time exceeded) with an HTTP 200 status instead of JSON. The
service retries rather than treating that as an empty feed. If you are debugging, do not
trust the status code.

**Status:** the Freegle team's understanding is that this integration is being wound down
at Reach's end. Confirm with the team before investing effort in it - the code and the
scheduled sync are still live, so there is nothing in the repository that tells you it is
ending.

## WhatJobs

A job-listing feed, shown on Freegle as a small revenue stream (see
[ads.md](ads.md)).

- Command: `integrations:sync-whatjobs`, service `WhatJobsService`
- Config: `freegle.whatjobs.feed1`, `feed2`; geocoding via `freegle.geocoder`
- Monitoring: `freegle.monitoring.whatjobs_max_age_hours` (24) alerts if `jobs.seenat`
  stops advancing, which proves the sync ran. It stays quiet when WhatJobs stops publishing,
  because the sync still rebuilds from the old file. `integrations:check-whatjobs-freshness`
  (hourly) covers that: it fails when the newest job is more than
  `freegle.whatjobs.max_feed_age_hours` (48) old, which turns the SysAdmin Cron Jobs tab red, and
  its message gives the date WhatJobs last changed the feed. The feed stopped on 20 October 2026
  and nobody noticed for days.
  It also fails when WhatJobs published a newer feed than the table holds more than
  `freegle.whatjobs.max_unloaded_feed_hours` (9) ago, comparing the feed's Last-Modified with the
  one stored at the last rebuild. That is the case the age check misses: on 26 November 2026 the
  sync refused five newer feeds while the newest job in the table was a day old.
- Clicks: `integrations:whatjobs-clicks` (daily) copies the billed clicks from the WhatJobs
  partner dashboard and mails an alert on a sudden change; `integrations:whatjobs-clicks-weekly`
  mails the weekly trend. See [ads.md](ads.md#watching-the-job-clicks).
- A feed file that will not open is logged as a warning and skipped, so one bad feed
  does not stop the other one

**The cautionary tale.** The geocoder URL was parameterised into an env var that
`.env.background` never set, so `geocodeAddress()` silently returned null and the live
`jobs` table sat at roughly 400 rows for months. Nothing failed loudly. When you move a
hardcoded value into configuration, check the environment that actually runs it.

Related: the `jobs` table doubles as the geocode cache, so a wrongly placed job never
heals itself.

## Repair Cafe Wales and The Restart Project

Both publish repair events, which we import as community events so members can find a
repair option instead of freegling a broken item.

- `integrations:sync-repaircafewales`
- `integrations:sync-restartproject`

**Duplicates in repair events are usually upstream.** The Restart Project publishes more
than one record per occurrence, so two identical events in our list is normally their data,
not our importer. Check the feed before writing de-duplication logic.

## Adding an integration

Follow the shape the existing ones use:

1. A **service** class holding the fetch and the mapping, with a `sync(bool $dryRun)`.
2. A **command** in `iznik-batch/app/Console/Commands/Integrations/` that takes a cache
   lock so two runs cannot overlap, supports `--dry-run`, and reports added/updated/deleted.
3. **Config in `iznik-batch/config/freegle.php`** reading from env, with the key added to
   `.env.background.example`. Never a hardcoded URL or key.
4. A **monitoring age check** so a feed that quietly stops is noticed, following
   `whatjobs_max_age_hours`.
5. A note on this page.
