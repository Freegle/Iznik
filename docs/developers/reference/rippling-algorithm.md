---
last_reviewed: 2026-12-19
covers:
  - iznik-batch/app/Services/Ripple/**
  - iznik-batch/tests/Unit/Services/Ripple/ResumedReachTest.php
  - iznik-batch/app/Console/Commands/Ripple/**
  - iznik-batch/app/Console/Commands/Browse/**
  - iznik-batch/app/Services/MembershipOriginBackfillService.php
  - iznik-batch/app/Console/Commands/Membership/BackfillOriginCommand.php
  - iznik-server-go/rippling/**
  - iznik-server-go/addedorigin/**
  - iznik-server-go/membership/membership.go
  - iznik-server-go/story/story.go
  - iznik-batch/app/Models/Membership.php
  - iznik-batch/app/Services/MembershipsProcessingService.php
  - iznik-batch/app/Services/BirthdayService.php
  - iznik-batch/app/Services/ReengageContentService.php
  - iznik-nuxt3/composables/rippleStatus.js
  - iznik-server-go/density/**
  - iznik-spatial-go/cellset/**
  - iznik-spatial-go/dataset_reachoverflow.go
  - iznik-nuxt3/composables/useReachDistance.js
  - iznik-nuxt3/composables/useReachOverlay.js
  - iznik-nuxt3/components/PostMap.vue
  - iznik-routing-go/displaypolygon.go
  - iznik-server-go/town/**
  - iznik-nuxt3/modtools/components/ModSysAdminRipplingDensity.vue
  - iznik-nuxt3/modtools/components/ModSysAdminRipplingAnalytics.vue
---

# How Rippling Works - Technical Reference

The technical companion to [../../moderators/rippling-out.md](../../moderators/rippling-out.md)
(the non-technical guide). This describes how the algorithm computes and spreads a post's
reach, including the approaches that were tried and rejected, and why.

Rippling lets an OFFER or WANTED posted on one community also appear on neighbouring
communities, so a giver and a taker who are close on the ground but in different Freegle
groups can still find each other, without spamming distant communities. Every design choice
below serves one rule: **show a post to the people who could realistically get to it, and no
further.**

## 1. The reach: an expanding drive-time area

Each live post has a **reach**: the area from which someone could travel to the post within a
time budget. It is not a circle. It is an **isochrone** - the set of places you can get to
from a point within a given travel time using the real road network. Ten minutes' drive gets
you a long way down a motorway and not far down a farm track, so an isochrone is an irregular
blob that follows the roads, stops at rivers with no crossing, and skips tolled crossings.

The reach **grows over time** rather than appearing at full size:

- A fresh post reaches only its immediate neighbourhood. Most replies come from very close by
  - measured across 23,738 replies since rippling went live, conversion falls smoothly and
  monotonically with distance, with the median reply about 2km away - so nearby people get
  first chance, and most posts complete without ever travelling far.
- If the item is still available later, the reach steps outwards: a wider audience is now
  worth the extra travel.

The growth steps follow a **hazard schedule** of hours since the post arrived:
`[1, 3, 6, 12, 24, 48, 72, 120, 168]` (`freegle.ripple.hazard_hours`). The shape mirrors when
interest actually arrives: a burst in the first hour or so (people online right now), a bump
each time a daily digest email lands, then a long tail. It also respects a practical limit:
each digest a post sits in unanswered makes the offerer a little less likely to still respond
- interest goes stale, and hand-overs arranged late fail ("ghosting") more often - so most of
the spreading happens early, while the offerer is still engaged. (We have clear figures for
distance decay; the time-decay effect is observed but not separately quantified.)

Those hours are **elapsed time, not wall-clock guarantees**: expansion only runs during
active hours (`active_start_hour` 6 to `active_end_hour` 23, server local time - see
`ExpandService::run`, which gates `advanceDue` on `inActiveHours()`). A tick falling
overnight waits until 06:00, so a post made late in the evening does its 6h and 12h steps
in the morning rather than at 02:00 and 08:00. Only expansion is gated - `initialiseNew`
runs at any hour, so a post still gets its initial reach immediately whenever it is made.

State lives in one row per active post in `rippling_reach` (msgid, origin lat/lng, current
polygon, cached per-tick schedule, tick, status). `ripple:expand` runs every minute, so a new
post starts spreading almost immediately (roughly 70% of its initial audience at tick 0), not
on an hourly boundary.

## 2. Computing the reach (the routing server)

`iznik-routing-go` (the `spatial` container) loads the UK OpenStreetMap road network (~57M
road points) into memory, with a travel time for every road segment in each mode (walk /
cycle / drive). Segments unusable in a mode carry no time; toll links (e.g. the Dartford
Crossing) carry no drive time at all, so the algorithm never routes a car across them.

From the post's location it runs **Dijkstra's algorithm** - the classic shortest-path method
(Dijkstra, 1959): repeatedly take the not-yet-visited road point with the smallest known
travel time, and relax its neighbours' times through it. Stopping when the smallest time
exceeds the budget yields every road point reachable within the budget, each with its exact
travel time: `IsochroneResult.ReachedNodes`. Two properties of this set carry the whole
design:

1. **A reached point has a real route.** It is only in the set because Dijkstra found a
   drivable path to it within budget. Nothing in the set is across an uncrossable river or an
   excluded toll.
2. **Each reached point has an exact travel time**, so "who is reachable within X minutes" is
   a lookup, not a new computation.

### The map has edges, and a post outside them gets no reach

The road network is built from Geofabrik extracts by
`iznik-routing-go/scripts/build-osm-pbf.sh`. Great Britain and Ireland are separate
downloads, and so are the Crown Dependencies (Isle of Man, Jersey, Guernsey), which are
constitutionally not part of the UK and so appear in neither. The script probes every
region it merges for a road network before installing the file, because a missing region
does not look like an error at run time.

An origin with no road within snapping range (about 11km) used to produce an empty reach
with nothing logged, which reads exactly like "nowhere is reachable from here". Isle of
Man Freegle, a live group with 825 members, got no reach on any post for a year that way.
`IsochroneResult` now carries `OriginFound`, `/v1/isochrone` and `/v1/catchment` return
`onGraph`, both handlers log the miss, and `ReachService` logs "origin is outside the
routing map" from both its single and pooled catchment paths instead of the general
empty-reach warning.

### 2a. Drawing the reach: reached points into a polygon

Consumers need an area, not 5 million points: the map draws it, and browse/digest ask "is
this member inside the reach?" (`ST_Contains`). The conversion (`polygon.go`,
`IsochronePolygon`) works on a grid:

1. **Cell size from the road network itself.** `NetworkResolution` sets the grid cell to the
   75th-percentile length of the reached road segments (floor ~33m, cap ~330m). Where roads
   are dense (a town) cells are small, so a river between two banks of streets is resolved;
   on open motorway cells are bigger, where there is nothing narrow to represent. There is no
   fixed magic cell size to tune wrong.
2. **Stamp what is reached.** Every reached point's cell is filled, and every reached road
   segment's line of cells is filled (Bresenham line walk between its endpoints), so the
   road network stays continuous however long individual segments are. Water carries no road,
   so it is never stamped: the filled area stops at the near bank.
3. **Grow by one cell.** Roads in a settlement are usually only a cell or two apart, so one
   cell of growth merges them into the solid area a person can actually be in, and covers a
   member whose postcode centre sits a little back from their road. This is a pragmatic
   compromise, not a guarantee: one cell of growth could still bridge a barrier that is both
   narrower than one cell and separately reachable on each side (a regression test,
   `TestIsochronePolygon_DoesNotBridgeRiver`, guards the case we know about), and genuinely
   sparse road areas keep their holes - which is accurate, since nobody lives in them.
4. **Trace the boundary - and stop.** The filled cells' outline becomes the polygon, with
   only exactly-collinear points removed (lossless). The reach polygon gets **no shape
   smoothing**: not server-side simplification, not client-side corner-rounding. The
   displayed boundary is exactly the computed one.

Why so strict about smoothing: the drawn reach is how moderators and developers debug
rippling. Any smoothing step (server-side line simplification, client-side corner-rounding)
moves the boundary by design - and where the boundary hugs a river bank, the rounded curve
bulges across the water, showing the reach touching a far bank it cannot actually reach. A
display that does not match the computation cannot be debugged against it.

#### The one exception: the browse map's coverage overlay

The browse map shades **the member's own travel-time reach** (see 7c), which is a different
object from a post's reach: nothing is decided by it, nobody debugs rippling against it, and
it has to cross the wire on every slider change. That one consumer asks for a **simplified**
polygon, via `polygon_simplify_m` on `/v1/ripple-eval` (`displaypolygon.go`, `DisplayRing`):
Douglas-Peucker at a caller-chosen tolerance, then coordinates rounded to 5dp (~1m).

The saving is why it exists. A 45-minute drive reach traces ~27,000 vertices and ~1.2MB of
GeoJSON; at 100m it is ~2,000 vertices and ~40KB, under 10KB gzipped.

The cost is that the boundary moves, which is exactly the objection above - so the tolerance
was measured rather than picked. Against the exact polygon for a 45-minute reach around
Edinburgh, the simplified shape disagrees over 0.96% of its area at 50m, 1.66% at 100m, 2.84%
at 200m, 4.85% at 400m; past 200m it also starts systematically inflating (area ratio 1.012 at
400m) instead of just wobbling either side. `/town/near` uses **100m**.

This is opt-in and off by default at every level - the request field, the `?polygon=1` query
parameter, and the `withPolygon` option on `useReachDistance` - so nothing that needs the exact
boundary can pick it up by accident.

### 2b. Rejected polygon approaches

- **Convex hull of the reached points.** A convex hull fills every concavity, so it always
  spans water and bays.
- **Budget-scaled grid cells** (cell size grows with the time budget, capped ~1.1km for a
  30-min drive). The Thames at Gravesend is ~700m wide - narrower than one cell - so the
  grid could not represent the river at all and the drawn reach always crossed it somewhere.
  No amount of post-processing can fix a raster whose cells are wider than the barrier.
- **Uniformly fine cells everywhere.** Memory and CPU proportional to the bounding box, almost
  all of it open country with nothing to resolve.
- **Node-fill without segment stamping.** At fine cell sizes, long motorway segments leave
  multi-cell gaps, fragmenting the reach into disconnected islands.
- **Heuristic hole-filling** ("skip a gap whose only filled neighbours are opposite",
  "bridge only within a grid component"). Grid adjacency is not road connectivity: both
  fragmented genuinely-connected reaches. The information about what is connected lives in
  the road graph, not the raster.
- **Douglas-Peucker simplification + client corner-smoothing.** Rejected as above: any
  approximating step can move the boundary across a barrier. The cost of removing them is a
  larger polygon (~4x the vertices), paid knowingly. (Still rejected for the reach polygon.
  The browse coverage overlay does simplify, deliberately and separately - see the exception
  above.)

## 3. Sizing the reach: the extent governor

A fixed drive-time over-reaches in cities (thousands of people in 10 minutes) and
under-reaches in the countryside. The **extent governor** normalises by audience, not
distance: each post targets roughly a fixed number of nearby freeglers (`target_users`,
`freegle.ripple.extent.*`). Because every reached road point carries its exact travel time,
the server can compute each nearby freegler's drive-time and cap the schedule at the
~`target_users` nearest. Where the reachable pool is already below the target, the drive-time
ceiling applies unchanged. Two further stops:

- **Reply saturation.** A post with `reply_saturation_stop` (default **5**) distinct
  Interested repliers stops expanding - it has plenty of interest already.
- **Outcome.** A taken, withdrawn or received post stops immediately.

### 3a. The time budget belongs to the traveller, not to the post

The governor normalises the AUDIENCE. The drive-time ceiling on top of it is the other half,
and a single national figure for it is wrong in both directions.

Measured on live, conversion by drive-time behaves completely differently by place: in dense
areas it collapses past about 20-25 minutes, and in sparse ones it does not fall at all out to
45. A flat 30 is therefore too generous in cities - buying mail to people who will not come -
and too tight in the country, where the people who would come are still outside it.

`App\Services\Ripple\DensityService` measures the density directly rather than inferring it
from the group or a population dataset: it asks the spatial KNN service for the **nearest K
freeglers** (`RIPPLE_DENSITY_K`, default 400) to a point and takes the radius that contains
them. That is the quantity the reach actually cares about - how far you have to go to find
people - rather than a proxy for it.

| Band | Nearest 400 within | Travel-time budget |
|---|---|---|
| `dense` | ≤ 1.6 mi | 20 |
| `medium` | ≤ 3.1 mi | 30 |
| `sparse` | > 3.1 mi | 45 |

The thresholds are the terciles of the live distribution, so the bands are roughly equal in
posts to begin with. Per-band caps live in `freegle.ripple.density.max_minutes`.

**Whose density decides.** Read the measurement again and it is about the person who would
make the journey, not the item: it is the REPLIER's drive-time and the REPLIER's surroundings
that predict a collection. Applying the cap at the post's origin gets that right only when both
ends sit in the same kind of place, and where they differ it fails exactly backwards - on the
commonest case there is. A rural member's nearest town is the town they already drive to, and
its posts are the ones they most want. Measured on live for a member outside Spalding (nearest
400 freeglers 16.1 miles out, so definitively sparse):

- Peterborough, their nearest big town, is `medium` and so would cap at 30 minutes. They are
  **38 minutes** from it, so sizing at the origin means the town's posts could never reach them
  however far they were willing to go.
- Of 191 posts within 21.6 miles of them over 14 days, **2** were inside a 30-minute drive.
  **110** are inside 45 minutes. Their local supply sits almost entirely in the band a flat or
  origin-sized cap cuts off.

So the cap is applied to the RECIPIENT:

1. **Every ripple grows to `DensityService::ceiling()`** - the widest budget any band earns
   (45 by default; taken as the max over the configured bands so re-tuning one cannot leave the
   ripple too small to serve it). A post cannot know which bands the members around it fall in,
   only that the sparse ones travel furthest.
2. **Each member is admitted on their own band**, through the travel-time preference that
   already gates browse and mail - `settings.browseMaxMinutes` and the radius derived from it,
   `browseMaxDistance` (§8). Their band is the DEFAULT for that preference, so a city member is
   still not shown or mailed a post 40 minutes away, while the rural member finally gets the
   town.

The dense saving is therefore preserved while the rural gap closes: what changed is which end
of the journey the number describes.

Two edge cases, both of which would otherwise size a member wrongly and silently:

- **Fewer than K found** inside the KNN service's search ceiling is *definitively* sparse -
  there genuinely are not 400 freeglers within reach - so the band is `sparse`, not unknown.
- **Zero found**, or the service unreachable, is `unknown`, which keeps the flat cap and leaves
  a member's stored preference untouched. An empty or broken index must not stretch a London
  member to 45 minutes.

The origin's own band is still measured and stored on the post - `rippling_reach.density_band`
and `density_radius_miles` - because it is what the density analytics read rows back by. It is
a description of where the post is, not a limit on where it goes; `max_minutes_cap` records the
ceiling the schedule was built under, and schedule reuse is cap-aware, so changing the ceiling
takes effect everywhere rather than only where nobody had posted before.

Killswitch `RIPPLE_DENSITY_ENABLED=false` reverts every post and every member to the flat cap.

**Instrumentation, because a lever nobody can read is a lever nobody can turn back.**
`GET /rippling/density` (Support/Admin, `iznik-server-go/rippling/density.go`) reports per band:
posts, cap asked for against drive time actually reached, the measured radius, audience,
replies, rehomes, and held replies. It is surfaced as the top panel of ModTools → SysAdmin →
Rippling.

Read it as four separate questions, because a band can move on one and not the others:

| Column | Question |
|---|---|
| Cap asked vs drive time reached | did the cap bind at all? A band well under its cap was never constrained by it |
| Got a reply | what a SHORTER cap risks - fewer people told, so fewer replies |
| Rehomed | the only one that matters on its own. More replies without more rehoming has bought mail, not reuse |
| Replies held | the cost side. A cap that is too short shows here first |

One caveat travels with those numbers: a withdrawn or deleted post loses its reach row and
drops out of every column, so the rehome rate is an overestimate in all bands. The rows are
safe to compare with each other, not to read individually - and only for as long as nothing
makes withdrawal differ by band.

## 3b. Overflow lanes: admitting people the sizing rules left out

Three lanes widen who a post admits, stored together as WKT in
`rippling_reach.overflow_bounds` alongside a single `bbox` covering all of them (the cheap
prefilter every read does before parsing a polygon).

| Lane | Fires when | Shape | Admission |
|---|---|---|---|
| `rural` | the audience cap bound | one ring per density band, sliced from the already-computed isochrone | the member's OWN band's ring |
| `fairness` | the cap did not bind | one ring per deprivation fifth | unconditional within the fifth; off by default |
| `cluster` | the cap did not bind AND the whole reachable pool is under `cluster.floor` | up to three bearing WEDGES aimed at member clusters in the shell beyond the ceiling | unconditional |

`rural` is exclusive with the other two, because it needs the cap to have bound and they need
it not to have. `fairness` and `cluster` can both be present on one post.

**The two lanes meet at the cap, and that is deliberate.** `cluster.floor` defaults to
`extent.target_users` rather than to a number of its own, so every post the cap did not bind
is a cluster candidate. When the floor was an independent 1,000 against a cap of 4,000, a post
reaching 1,000–3,999 people qualified for neither lane — measured over three days of live
reaches on 2026-08-21, **1,879 posts, a third of everything posted**, and precisely the
semi-rural case both lanes exist for. 341 live posts across the Yorkshire Dales carried no
ring of any kind; one sampled at a pool of 1,896. Five dead-zone posts sampled after the
change all drew wedges (one to three each).

It is not free: the lane pays for its own second isochrone out to `cluster.max_minutes` plus a
spatial round trip, which roughly doubles a schedule call — measured 2.9→6.1s, 1.2→3.0s,
0.7→1.5s. That is per post, on the expansion pass, for the posts newly brought into the lane
(~700/day).

**Cluster wedges exist because a ring is the wrong shape for a remote post.** Growing the whole
circle out to catch one town also claims a large area of empty ground. Measured: a Hawes post
reaches ~427 members at the 45-minute ceiling while Kendal sits at ~47 minutes; including it
takes the pool to ~941. Clusters, never a centroid - a two-town community averages to a point
in a field between them.

**Every lane is honoured identically on every surface**, and this is the property to preserve:

Every one of them asks the SAME service, and none of them tests ring geometry
itself. That is the only arrangement in which they cannot drift apart:

| Surface | Where | Asks |
|---|---|---|
| Browse feed, unread badge | `isochrone/reachbounds.go`, `reachspatial.go` | `rippling.AdmittedMsgids` |
| Browse-scoped search | `message/search.go` | `rippling.AdmittedMsgids` |
| Message page banner, reply eligibility | `message/reach.go` | `rippling.AdmittedMsgids` |
| Web reply gate | `chat/chatmessage.go` | `rippling.AdmittedMsgids` |
| Email and TN reply hold | `Ripple/ReachQueryService.php` | `RingIndex::admits` |
| Immediate mail, reach mail | `UnifiedDigestService::keepRingAdmitted` | `RingIndex::admits` |
| Daily digest, daily-posts push | `UnifiedDigestService::ringRescueIds` | `RingIndex::admittedFor` |
| First-reply match mail (excludes the already-admitted) | `FirstReply/MatchMailService` | `RingIndex::admits` |

Both clients call `iznik-spatial-go`'s `reachoverflow` dataset: `/containing`
for "which posts admit this member" (browse's direction) and `/admits` for
"which of these members does this post admit" (the mail's). One index, one
answer, asked from both ends.

The read side decides which paths apply in one place, `rippling/overflowviewer.go`
(`ViewerOverflowPaths`). Every lane needs a VIEWER: a caller without one is asking whether a
post reached another POST's location (`message/postmatches.go`, which feeds the matched-posts
email), and a ring cannot admit somebody who is not standing anywhere.

### Stored labels decide membership (labels-truth)

Where a post has stored reach-engine labels (`rippling_reach.reach_labels`, written at
ripple-in and by `ripple:backfill-reach-labels`), the label's exact road-network verdict at
the post's current tick budget is the DECIDING membership record; the cell grid is the
prefilter and the verdict only for unlabelled posts (and for everything when routing is
unavailable - fail-soft, so the cutover self-activates per post as the backfill progresses).

The one authority is routing `POST /v1/reach-eval` (`iznik-routing-go/reach_eval.go`):
member point + candidate msgids in, `in`/`out`/`nolabels` per candidate out. It also honours
`rejected_groups` (a member inside a rejected group's area is `out` whatever the label says -
the durable record of a per-group mod retraction; POLYGON and MULTIPOLYGON areas alike),
evaluates at `budget:"max"` for eventual-reach questions, and with `discover:true` returns
label-admitted posts the caller's candidate list MISSED (from `rippling_reach_leaves` - the
band where grids under-cover the true road reach; the candidate list may be empty, and held
posts are never discovered). Since the grids retired (2026-08-28) discovery is the ONLY way a
post reaches the nearby feed and badge, so it must never trim the wrong end: a region inside
a city's 45-minute maximum reach holds thousands of live posts (682 regions exceed 1,000,
the densest ~5,100), and when discovery shared the caller-chunk cap of 1,000 it kept the
oldest thousand in id order - members in those regions saw no post from the last week
(Bath, ChitChat 2026-08-31). Candidates are now evaluated newest-first under a separate
valve (`discoverMaxItems`, 10,000, logged when reached), so any trim drops the oldest posts.
An `out` for a member standing in the post's ORIGIN group's
area carries `origin_area: true`: the stored reach deliberately unions that area in once the
isochrone covers most of it (`ExpandService::unionWithOriginGroupArea`), so both clients
treat out+origin_area as NO verdict and let the cell grid - which holds the union - decide.
A member point that does not snap to the road network answers all-`nolabels` (200), and the
Go client trips the shared routing breaker only on 5xx faults (404/503 are expected states);
the PHP client carries the same 5-minute breaker the drive-metrics path uses, because the
digest asks once per recipient. The Go breaker reads its clock through a package variable
(`driveTimeNow` in `iznik-server-go/rippling/drivetime.go`), which is how
`drivetime_test.go` proves the breaker closes again after the cooloff without waiting 30
seconds: the test swaps in a clock it moves by hand, so the cooloff itself stays at its
real value and no sleep is involved.

**No verdict is not a refusal.** A gate only refuses somebody the labels have actually
ruled `out`. `nolabels`, a routing server that cannot be reached, a 503, a 4xx or an
unreadable body all leave the row UNDECIDED, and every gate lets an undecided row through:
the reply is sent rather than held, and no "hasn't reached your area yet" notice is shown.
`rippling.ReachRowInfo.Decided` carries that distinction in Go, `ReachQueryService::reachVerdict`
in PHP. Mail is the one exception (see below).

**A finished reach is not "on its way".** An `out` on a row whose `status` is `done` (the
schedule ran out, or the extent governor stopped it) is permanent, so the message page says
so (`reachfinished`, `message/reach.go` `ReachOrigin.Finished`) instead of dating an
arrival: the only date `CoverageAt` could give is the final tick's, already in the past,
which the client rendered as "any moment now" about a reach that had ended weeks earlier
(Discourse 9808/797). The reply is still held and `ripple:release-replies` releases it on
its next pass through the `done` branch, so "straight away" is what the member is told.

That direction was chosen after 2026-09-02, when the reach engine was down for sixteen hours
and the gates failed the other way. A member 13 minutes' drive from a post, in the post's own
community since 2009, was told it had not reached her - beside an ETA, computed on a lane
that still worked, saying she had been in reach from the first tick. Nothing else showed the
outage, so it ran overnight.

Failing open means an outage is now invisible from the outside, so it has to be visible from
the inside instead: `reportEvalUnavailable` (Go `rippling/labelverdicts.go`, PHP
`ReachService`) raises a Sentry event, at most one a minute per process, carrying the reason.
That alert is the only sign of a reach outage while it is happening. Treat it as one. On the Go
side a failed connection or the open breaker is reported only once the run of failures has lasted
30 seconds, because the routing server restarts for the nightly road map refresh and for deploys
and is unreachable for a few seconds each time; the first failure of each run is still logged. A
run ends only when the server has answered and nothing has failed for two minutes, so failures
that keep coming between answers are still reported, and so is a quiet process that fails rarely.
Every other failure (an HTTP error, an unreadable answer, no reach engine at all) is reported at
once.

The unread badge is the one surface that must NOT fail open, because for it "open" is a
number. Since the grids retired, discovery is the badge's only source of posts, so an
unanswered evaluation leaves it nothing to count - and nothing to count is not nothing to
see. On 2026-09-05 the routing server's two label-store reads (`reach_eval.go`
`leafRowLoader` and `evalRowLoader`) swallowed a dropped MySQL connection and answered 200
with `discovered: null` or a truncated region; apiv2 counted that as zero, cached it for 30
seconds, and members watched their badge flick 2, 0, 2 at every poll (153 members in three
hours). Now: the routing server's discover fails CLOSED with a 503 and logs the error text;
apiv2 retries one 503 (`labelEvalAttempts`) before reporting; `LabelVerdictsWithDiscover`
returns an `ok` flag; and `nearbyCount` answers 503 on `!ok` and caches nothing, so the
client keeps the number it has. A routing server with no reach engine at all (no `REACH_DIR`:
dev, CI) answers every reach endpoint 501, which apiv2 treats as answered-with-nothing and fails
open on - only a configured engine's 503 is retried and then refused. The shared routing breaker
(`roadblur.MarkRoutingFailureFor`) opens only on a server fault (5xx other than 501/503): blur,
drive-metrics, leaves and labels all apply that one rule, because a 503 from drive-metrics in an
engine-less environment used to open it and the badge then refused for 30 seconds after every feed load. The feed keeps its degraded empty page on the same failure
(the client's in-flight guard cannot recover from a rejected fetch until reload).

The badge's spatial arm (`isochrone/reachspatial.go` `fromIDsWhere`) also carries the
member's mark-all-seen watermark (`browse_cleared`), as every other unseen count and the
feed's own `unseen` column do. It was written without it, so a member who had cleared their
feed kept a badge counting posts below the clear - posts the feed already rendered as seen -
which nothing they viewed could drain.

Client wiring: apiv2 `rippling/labelverdicts.go` (`LabelVerdicts`,
`LabelVerdictsWithDiscover`, `DropLabelOut`) feeds `rippling.ReachMembership` (reply gate)
and `isochrone/reachbounds.go`'s `labelNarrowAndDiscover` - the ONE transform (narrow grid
admissions, union discoveries) both the feed's containment list and the badge count go
through, so they cannot disagree - plus `message/search.go` (same narrowing and union) and
`firstreply/passthrough.go` (labels at max budget first). Batch
`Ripple/ReachService::labelVerdicts` / `labelVerdictsWithDiscover` / `reachArrivalBatch`
feed the daily digest's containment universe (same narrowing + union),
`MaxReachService::isWithinMaxReach` and `MatchMailService::applyCellBand` (one
reach-arrival call bands every candidate by seconds past the current edge).

### A post is not live until its reach exists

A post reaches the browse feeds the moment it is approved, but its `rippling_reach` row is
written a beat later. In that gap the feeds have no reach to consult, so the post shows to
everybody within the raw distance search - the wide audience the ripple exists to avoid.
On live the gap is short: of 1,347 posts in a day, 788 had their row inside a minute and
1,204 inside two, but 41 took longer than ten minutes.

So the feeds hide a post that has no `rippling_reach` row for the first
`rippling.ReachPendingGraceMinutes` (10) after `messages.arrival`, and show it regardless
afterwards. The grace period is not a requirement because 132 browsable posts have no row
and never will - their origin cannot snap to the road graph, the Isle of Man being the
clearest case - and those posts must still be seen.

- One shared SQL fragment, `rippling.ReachPendingFilter`, so no surface can drift: the
  my-communities feed and its two counts (`isochrone/message.go`), the map-bounds feed
  (`message/bounds.go`) and the groups feed (`message/groups.go`). Nearby and both search
  arms already INNER JOIN `rippling_reach`, so they were never affected.
- The clock is `messages.arrival`, NOT `messages_spatial.arrival`, which the reach engine
  bumps on every tick - a post gated on that would keep restarting its own grace period.
- A member always sees their own post, whatever its reach says.
- `RIPPLE_HIDE_PENDING=0` turns the whole thing off without a deploy.

Read-side, not write-side: `messages_spatial` has four writers, and a gate in each of them
is four chances to disagree.

### The grid-removal endgame

Once a post has BOTH its stored label and its road-native union threshold, the label
evaluator answers everything the current-reach grid did, and the grid retires per row:

- **Road-native origin-group union**: the geometric rule ("include the origin group's whole
  area once the isochrone covers >=90% of it", `ExpandService::unionWithOriginGroupArea`)
  becomes ONE number per post - `rippling_reach.origin_union_secs`, the smallest budget at
  which the stored label reaches 90% of the group area's road nodes (`reach_union.go`;
  computed at label store via `/v1/reach-labels?msgid=`, backfilled via `POST
  /v1/reach-union` in `ripple:backfill-reach-labels`'s second pass). Eval then gives the
  DEFINITIVE verdict: below the threshold the area is not union-admitted, at or above it a
  member standing there is in. NULL (not yet computed) keeps the transitional
  `origin_area`-flag behaviour where the cells decide; -1 = never activates. The group
  area's partition regions are merged into `rippling_reach_leaves` so union-admitted
  members DISCOVER the post.
- **Per-row grid retirement**: the `ripple:expand` writers stop materialising
  `polygon_cells` (and skip the rasterise round trip) for union-ready rows;
  `ripple:drop-cell-grids` drains the max grid for any labelled row and the current grid
  for union-ready ones (covering done/stopped rows no writer touches). The spatial reach
  containment index treats a labelled row with drained cells as REMOVE - containment for
  it is served by the routing server's discover arm - never as skip, which would have left
  the previous tick's smaller reach serving stale answers.
- **Dual-build engine**: labels embed their partition build's fingerprint, and a routing
  server started with `REACH_DIR_PREV` alongside `REACH_DIR` holds both builds, routing
  each blob to the build that can read it (`decodeLabelsAnyBuild`; `rippling_reach_leaves.fp`
  scopes leaf candidates per build, NULL matching loosely). A map refresh thus becomes a
  rolling label migration instead of a site-wide nolabels window.
- **Routing is a dependency**: reach verdicts come from the stored labels and nowhere
  else - the cell fallbacks were removed (2026-08-28, "assume availability is fine...
  remove any fallback code"). Routing down therefore decides nothing, and since 2026-09-03
  deciding nothing lets members through: replies send, no not-reached notice appears, and
  browse keeps serving whatever the prefilter found. Reach MAIL still skips, because a held
  reply arrives late while a wrong email cannot be recalled (`ReachBlockedSetForMail`,
  and PHP's `isWithinReach`, both stay strict). Breakers stop the callers paying timeouts
  meanwhile, and Sentry carries the outage.
 The grids' one remaining role is the candidate prefilter (the
  spatial containment index) until each post's discover arm replaces it. The moderator
  reach-map overlay draws the engine's drive isochrone for drained rows.

A surface that consults a lane the others do not is the defect this structure exists to
prevent, in either direction: mailing someone a post the site then hides from them, or showing
someone a post they are never told about.

### How a read surface must ask the ring question

**Through `rippling.AdmittedMsgids`, which asks the spatial server - never by
parsing the ring JSON.** The rings are WKT inside `rippling_reach.overflow_bounds`
and they are big: **37,000 vertices on average** (measured on prod). The read
question is "which of these posts admit me", so it needs hundreds of them at
once. Measured at one real viewer point: 836 candidate rings, **4.8s**, almost
all of it `ST_GeomFromText`. Narrowing does not rescue it - 558 of those 836
genuinely admitted, so the parses were real work, not waste. Simplifying the
stored rings buys about 6x, which is not enough either.

The mail path is different in kind, not degree: one post, one member, one parse
(~6ms). That asymmetry is why the lanes looked healthy for weeks and then took
the site down twice in one day the moment they reached browse.

#### Ring coordinate precision (changed 2026-08-23)

`overflow_bounds` was **half of `rippling_reach`** - 860KB a row against a 47.7GB
table - and most of that was noise rather than geometry. PHP renders a float with
14 significant digits, so `ReachService::polygonToWkt` wrote every vertex as
`-2.012234405899 52.537323913574`: a position to roughly a tenth of a micrometre.

The rings do not have that precision and never did. They are traced from a raster,
so **every vertex sits on an exact 0.0003 degree lattice (~33 m)** - the steps
between consecutive vertices are exactly 0.0003, 0.0006, 0.0009, 0.0012 and nothing
else. Nine orders of magnitude of the stored digits described nothing.

`ReachService::coord()` now writes **4 decimal places** (~11 m of resolution), which
moves a vertex by at most **5.3 m**. That is 16% of the 33 m cell the vertex already
sits on, and a few percent of the ~130 m cell the ring gets rasterised into for
reading, so it is inside the noise the data already carries. It cannot merge two
neighbours either - lattice points are three whole units apart at 0.0001 resolution
and rounding moves each by at most half a unit (checked over 632,152 consecutive
pairs; none collapsed). Measured **1.70x** on its own. Rows written before that
were rewritten by `ripple:shrink-overflow-bounds` (removed with `overflow_bounds`
itself in §9c's follow-up), which was bounded, resumable, held `updated_at` still
so the reach mailer did not reconsider the row, and checked every coordinate
before writing. Dry-run over production rows: **1.70x**, nothing refused.

**Precision is the small lever; compression is the big one.** Measured on real rows:

| setting | size | worst vertex move | as % of the 33 m cell |
|---|---|---|---|
| 6dp | 1.37x | 5.0 cm | 0.2% |
| **4dp** | **1.70x** | **5.3 m** | **16%** |
| 3dp | 1.94x | 55 m | 167% - past the cell, would move the boundary |
| compression alone | 10.60x | none | - |
| **4dp + compression** | **12.68x** | 5.3 m | 16% |

Going finer than 4dp buys very little; going coarser than 4dp starts moving the ring
rather than just describing it more cheaply. The binary geometry columns compress
about **4.6x** too, so table-level compression is worth far more than any rounding -
but it costs CPU on every page read, and db3 is the only active apiv2 backend, so
measure it somewhere else first.

The backfill will not converge on its own, because **`ExpandService` reuses a stored
schedule and its rings verbatim** when the blurred origin and config match. Legacy
rings therefore keep propagating into brand-new rows until the rows they are copied
from have been rewritten; after that, reuse carries the small version forward. Run it
repeatedly until it reports nothing left.

This is deliberately **not** simplification. Collapsing the staircase to its
diagonal is worth about 4.7x rather than 1.6x, but it moves the ring boundary by up
to half a cell, which changes who a post admits. That is a decision about reach and
would need measuring across the whole distribution, not an encoding change.

The geometry columns (`polygon`, `max_polygon`, `outer_bound`) are unaffected in
size: MySQL stores those as binary at 16 bytes a vertex whatever precision the WKT
we hand it carries.

So the rings are rasterised, exactly as reach polygons already are for the
unread badge:

| Step | Where | Cost |
|---|---|---|
| Which rings cover this point | `iznik-spatial-go` `reachoverflow` dataset, `/v1/reachoverflow/containing` | one localhost call; RAM, O(1) per ring |
| Is the reach still live | the calling query's own `status != 'held'` | already being read |
| Boundary band | NOT resolved - see below | nothing |

The spatial ids are **packed**: `msgid << 4 | lane code`, because one index has
to answer a per-lane question - the same post admits a sparse-band member and
refuses a dense-band one, on different rings. The code table is duplicated
deliberately in `dataset_reachoverflow.go` and `rippling/overflowlanes.go`, with
a test on each side asserting the ten pairs verbatim.

**The lookup does no database work at all**, and that is the second lesson of
2026-08-21. The first version resolved the raster's boundary band against the
ring JSON - bounded to a handful of msgids by primary key, which sounded cheap.
It was not: a viewer's band carries up to four lanes, so each row in the band
parses a ring per lane. On the read node that ran 4-14 concurrent, 1-6s each,
and load went 8.5 to 45 within five minutes of the deploy. Rolled back.

So a point the raster is unsure about is **not admitted**. The raster only calls
a cell "in" when the whole cell is inside the ring, so this can never admit
someone a ring does not; what it costs is a strip about one cell wide (~300-500m)
just inside each ring's edge, where the mail may invite a member the site does
not show. That is a genuine surface split, accepted knowingly as the smallest one
on offer - the alternatives were seconds per page load - and it narrows with the
raster's resolution (`ringRasterDim`), not by asking the database.

Status is enforced by each surface's own query, not by the ring lookup: the feed
and search already test `rr.status != 'held'` on a row they are reading anyway,
and the badge's ring arm carries the same `EXISTS` its raster arms do. The index
drops held reaches too, but on a two-minute delta - too slow to be what stands
between a held post and a reader.

**What a surface must never do** is put the ring test in the same query as an
indexed predicate. ORed against the feed's spatial containment it removed the
index (`key=rippling_reach_polygon rows=1` became `key=NULL rows=62,534` over a
17GB table); as an `EXISTS` beside the badge's raster id lists it unbounded the
scan (`type=ALL rows=58,348`, on a poll running twice a second). Neither failed.
Both returned correct answers, by scanning.

When the spatial server cannot answer - dataset not built, server down - the read
surfaces show the committed reach only, and say so in the log. Ring members lose
their extra posts until it recovers.

**Moderators can see the rings.** `/message/{id}/reach` returns them alongside the
reach polygon, keyed by lane, each simplified to ~150m (a stored ring averages 37,000
vertices; at that tolerance one is ~1,000 points and ~20KB, against the 300KB the reach
polygon already costs). The reach map draws them as dashed outlines over the reach, one
colour per lane family. Without them the map under-reports where a post went, for
exactly the rural posts a moderator is most likely to be checking: a Hawes post's
outline stops in the dale while two wedges carry it to Penrith and Lancaster.

**Backfilling rings** was `ripple:backfill-rings` (paced by
`scripts/ring-backfill-drain.sh`; removed with `overflow_bounds` in §9c's follow-up),
visiting posts with no rings yet. It skipped sub-cap posts ONLY when rural is the sole lane
running - with cluster on, sub-cap posts are precisely what earns a wedge, and filtering
them out would let a drain report "nothing left" without asking about a single
semi-rural post.

**Flags** (`config/freegle.php`): `ripple.rural_access.enabled` and `ripple.cluster.enabled`
default ON, `ripple.fairness.enabled` defaults OFF. The Go side reads the same names from the
environment and must default the same way - shipping the two halves with opposite defaults is
what produced a live split where the mail invited members the website refused.

---

## 4. Targeting: which groups receive the post

A group receives a rippled copy only if **at least one active freegler who lives in that
group's area can actually travel to the post**. Concretely, a group is a target iff all of:

- it is a live Freegle group (`publish=1`, `listable=1`, not a playground), and
- it has at least one member who is **active** (Approved membership, used Freegle in the last
  90 days - the same definition the Rippling Explorer shows), and **lives inside the group's
  own polygon**, and whose **street is road-reachable** from the post within the current
  budget - their nearest road point is in the Dijkstra reached set,
- and the poster is not re-joining a group they previously opted out of (below).

Each condition kills a distinct real failure:

- **Road-reachable street** kills geometry errors: no member's street is across severed water
  or a tolled crossing, however the drawn polygon behaves - reached points cannot be (the
  canonical case: a Corringham offer can no longer target Gravesend across the Thames).
- **Lives inside the group's polygon** kills membership noise: someone who is a member of
  Gravesend_Freegle but lives in Essex (common for previously-rippled memberships) does not
  make Gravesend "reachable".
- **At least one active member** kills empty targeting: touching an inhabited-by-nobody
  corner of a group's area no longer ripples a copy nobody will see.

The member location used is their **postcode centre** (`users.lastlocation`), not the
privacy-blurred point used for display (~0.06% of active members lack one and fall back to
the blurred point). The blur matters here: a blurred point can land in a river channel, where
the nearest road is on the wrong bank - a postcode centre sits on its own street. Postcodes
are assumed not to span rivers or similar barriers. This is all server-side; only group ids
ever leave the server.

**The candidate members come from `users_approxlocs`** - the query in
`iznik-routing-go/reachable_groups.go` drives off that table's spatial index and joins
outwards, so a member with no row there is invisible to targeting whatever their postcode
says. That table is a cache, refreshed nightly by `users:update-approx-locs`
(`UserApproxLocService`), holding one ~400m-blurred point per member active in the last six
months. Nothing else notices when the refresh stops: reach still computes, still looks
plausible, and just quietly stops seeing newer members. It went unwritten from V1's removal
until 2026-08-10, by which point 38,325 of 112,548 active members (34%) had no row. If reach
ever looks like it is under-targeting, check `MAX(timestamp)` on that table first - and the
job's row on the SysAdmin cron dashboard, where a missed run shows as overdue.

The same decision is computed **per tick**: every entry in the ripple schedule carries
`reachable_group_ids` for its drive-time (a threshold over the already-computed member
drive-times - no extra routing). The Rippling Explorer tints groups from exactly this field,
so the animation you watch is the targeting decision at each step, not a geometric
approximation of it. On by default; `RIPPLE_REACHABLE_GATE=false` is the killswitch, reverting
targeting and retraction to the polygon-overlap test.

### 4a. Communities that never ripple: phantom and training

Some communities exist to hold moderator practice posts rather than real items, and their
posts must not travel. That is a per-community switch in `groups.settings`, resolved by
[`GroupRippleOptOut`](../../../iznik-batch/app/Services/Ripple/GroupRippleOptOut.php) and
enforced by `ExpandService`:

```json
{ "rippling": { "out": 0, "in": 0 } }
```

- **`out` off** - a post made on the community never gets a `rippling_reach` row, so it is
  never crossposted and never surfaces in anyone's nearby feed (both read paths hang off that
  table). Enforced in `initialiseNew`, and unlike the arrival cutoff and the saturation stop it
  applies to `--msgid` and area-scoped runs too: this is community policy, not a rollout guard.
- **`in` off** - the community is never a crosspost target. Enforced in `rippleIntoNewGroups`.

**Absent means on**, so every community ripples both ways unless it has been switched off, and
anything unexpected in the value is read as on. That fail-safe direction is deliberate: wrongly
on ripples a phantom post, which is visible and a moderator can reject the copy, whereas
wrongly off would silently stop a real community rippling and nobody would notice for weeks.

**Deliberately not a moderator setting.** Which communities are phantom is a central decision,
so the only way to change it is `php artisan ripple:opt-out` (`--direction=out|in|both`,
`--on` to switch back on, `--list`, `--dry-run`). Switching a direction back on removes the key
rather than storing a truthy value.

Switching `out` off also stops what is already in flight: `retractOptedOutCommunities` drops the
reach row and pulls the copies already delivered, on the same footing as a post that has left
the browsable set (§6). Without it, the deploy that first opts a training community out would
leave every live practice post there expanding for the rest of its life.

The older `nameshort NOT LIKE '%playground%'` test in the target query predates this and stays
as belt-and-braces for a playground community created before anyone gives it the setting. It
only ever covered ripple-in, and only communities named that way - `FreeglePlayground` places
its practice posts at a real Edinburgh postcode, so before this change a practice post there
crossposted into the live Lothians communities.

### 4b. Posts that sit out: an item still held as several messages

A post whose TrashNothing post id is also held by another **live** (not deleted) message does
not ripple into new groups. Such a set is one physical item existing as more than one Freegle
message, and each would otherwise ripple on its own account, so the item would reach people
once per copy. Enforced in `rippleIntoNewGroups`.

**There is no blanket TN exclusion any more, and no feature flag on what is left.** It used to
be a standing exclusion on every TN post while TN posts arrived by email - TN cross-posted an
item itself, emailing a separate copy per group, so rippling on top of that spread one item
much further than either system intended. What replaced it is the rule above, which asks what
the database holds rather than which era we are in. `FREEGLE_TN_INGEST_POSTS_VIA_API` is what
stopped new such sets being created (the API path takes only TN's *source* post and discards
the per-group copies -
[`GroupPostIngestionService::REASON_CROSSPOST`](../../../iznik-batch/app/Services/TrashNothing/Ingestion/GroupPostIngestionService.php)),
but `ExpandService` never reads it, and flipping it releases nothing on its own.

That distinction matters during the cutover, where the two eras coexist: an API-ingested
message can land beside unmerged email-era copies of the same item, and it then sits out
like any other member of such a set - the flag being on does not release it. **Collapsing the
set does**: once `php artisan tn:merge-crossposts` has merged it onto one message there is no
other live message to match, and the post ripples like any other. So the exclusion is
self-limiting rather than permanent, but it is only as short-lived as the merge backlog - and
the merge is run by hand on the batch host, not scheduled.

### 4c. A TrashNothing poster who never chose the community is not joined

A TN post placed on a community its poster never addressed (the origin row's
`messages_groups.mod_messaging_allowed = 0`, see `MessageGroup::postIsUnaddressed`) ripples
like any other post, but `addPosterMembershipToRippledGroups` does not join the poster to the
communities it reaches and sends no intro email. The poster has not opted in to hearing from
Freegle communities, and a membership is what Freegle's mail goes by.

Because a post sitting out is otherwise invisible, each one is counted as
`tn_duplicate_sat_out` in the run stats, which `ripple:expand complete` logs. A cutover window
where posts are being held back at volume shows up there; the remedy is to run
`tn:merge-crossposts`, not to touch the flag. See
[trashnothing.md](trashnothing.md#cross-posts-and-reposts).

### Rejected targeting approaches

- **Polygon overlap** (`ST_Intersects(group polygon, reach polygon)`). Inherits every raster
  artifact of the drawn reach, and counts groups whose overlapping sliver contains no people.
- **"A reached road point inside the group's polygon."** Better (the point itself is genuinely
  reachable), but group polygons are catchments that can straddle a river: a reachable
  north-bank point inside Gravesend's polygon would count Gravesend without any Gravesend
  resident being reachable. And it still ignores whether anyone lives there.
- **Counting roads inside `reach ∩ group`, or roads crossing the boundary.** Needs a threshold,
  and re-consumes the overshooting polygon. Reachability is decided by facts only the road
  graph knows (severance, tolls); no geometric test sees them.
- **Blurred-location member test.** The privacy blur can push a member's point across mid-river,
  where its nearest road is the wrong bank's - producing exactly the false positive the member
  test exists to kill. Hence postcode centres.
- **"Verify the route from the member lies within the reach polygon."** Redundant when the
  member's street is honestly identified (being in the reached set already proves a route),
  and defeated when it is not: a wrongly-snapped far-bank member yields a genuine near-bank
  route that passes the check. The fix belongs at the snap (postcode centre), not the route.

## 5. Spreading mechanics

For each due post, `ripple:expand`:

- **`initialiseNew`** (tick 0) fetches the post's schedule in slim form (per-tick drive-time,
  audience count and reached-group ids - no polygons, which kept a dense-city schedule call
  to a few KB instead of ~24MB), fetches the first tick's polygon as a single catchment
  call, creates the `rippling_reach` row and does the first ripple-in. It also stores the
  post's reach-engine labels (`ReachService::storeReachLabels`): one `/v1/reach-labels`
  fetch at the post's maximum budget, written transactionally to
  `rippling_reach.reach_labels` plus the reached region ids in `rippling_reach_leaves`.
  Best-effort - a routing server without the engine is a quiet no-op, every reader still
  answers from the stored cells, and `ripple:backfill-reach-labels` retries later (with
  `--all` after a partition rebuild, which renumbers the region ids the labels refer to).
  The reach's `arrival` is the post's earliest live `messages_spatial.arrival`, and the
  starting tick is whatever that much elapsed time earns, so an older post starts wide.
  **A member's own repost** is the exception: turning the post back into a draft
  (`handleRejectToDraft`) removes every copy, so `removeStaleAndRetract` drops the reach row
  and re-approval arrives here as a new post. `repostCarriedArrivals` reads the post's
  `logs` instead and dates the reach from when the post first went live (its first
  Approved/Autoapproved, else its first Received on a community that logs no approval), so it
  resumes at the tick it had earned and people it had reached are not told "not yet"
  (Discourse 9808/827). That holds only while the post was live within
  `repost_keeps_reach_days` (7) before each repost; after a longer gap it starts afresh.
  Autoreposts never need this: they keep the row and its stamp.
- **`advanceDue`** advances to the next hazard tick: one catchment call materialises that
  tick's polygon, and the stored per-tick reached-group ids drive the ripple-in - no
  schedule recomputation. The target is normally elapsed time alone, but
  `rippling_reach.min_tick` raises a floor under it (capped at the post's schedule length):
  a matched member who replies was outside the reach when we mailed them, so their reply is evidence
  the item is wanted that far out and the people around them should get the same chance
  rather than waiting on the clock. See
  [first-reply.md](first-reply.md#a-matched-member-who-replies-pulls-the-reach-out-to-them).
- **`rippleIntoNewGroups`** resolves target groups with a non-locking snapshot `SELECT`, then
  inserts each `messages_groups` membership as its own `INSERT IGNORE` (Galera-safe; avoids
  the lock-wait storms a single `INSERT ... SELECT` caused). Rippled copies carry the post's
  `msgtype` and are approved at ripple-in by default (`rippled_in_pending_hours = 0`): the
  post was already vetted on its home group, so copies never flicker through Pending.

**Rejoin suppression.** If a freegler's most recent Group/Joined log for a group is a
ripple-join (`logs.text = 'Rippled'`) and they then left, rippling does not re-add them: they
opted out of a rippled membership. A later ordinary join-then-leave does not block rippling.

**Email settings for a ripple-join.** The new membership copies the poster's settings from
their home group on the post, except immediate (-1) becomes daily (24) so an unrequested
membership never starts a flood. If they have left every group the post is on, the settings
come from any membership they still hold, preferring ones they joined themselves so an
earlier ripple's guess cannot propagate itself forward. A poster holding no membership at
all is in no community, and defaults to no email rather than to the daily digest: that
member has done the one thing that most clearly says they want none.

## 5a. Frozen reaches (`status = 'held'`)

A freeze cannot be the only thing that stops an unapproved post going out: it does nothing to a
post whose reach row does not exist yet, and `messages_spatial` keeps a post for up to five
minutes after it leaves Approved. So `initialiseNew` only starts a reach, and
`rippleIntoNewGroups` only writes a copy, when the post has a live Approved copy on a group it
was posted to directly. `advanceDue` writes its status with `status <> 'held'`, so a freeze made
while a run is in flight survives it.

`FreezeReachIfOriginPending` (`iznik-server-go/microvolunteering`) sets `status='held'` when a
post's origin copy stops being live-Approved: Back to pending, a Check pull-back or a report
quorum. A home community's Back to pending freezes unconditionally (`FreezeReach`), because a
hand-approved copy on a second home community can leave the origin Approved. The third writer is
`modmessaging.RemoveUnaddressedPost`, which takes an unaddressed post off the platform on a
report quorum: every copy is soft-deleted and the reach frozen directly. Those are the only
writers of `held`.

A held reach is a pause. A moderator's Approve of the post's home copy (`handleApprove`, acting on
a group the post was posted to directly) calls `ResumeReachIfHeld` in the same package, the
counterpart of `FreezeReachIfOriginPending`. It sets `held` back to `expanding` with
`next_expansion_at` now, so the engine's next run carries on from the tick the reach had got to,
caught up with the clock since the post arrived, and members already told about the post are not
told again (`rippling_reach_notified`). It writes nothing else: `updated_at`, the reach mailer's
signal, stays as it is until the engine next advances the row. Approving only a rippled-in copy
resumes nothing, because it says nothing about the post's own community. Three things are not
resumed:

- a post in `rippling_blocked` (a home community's Back to pending, below), which never ripples
  again, and whose block is also what stops a repost starting a new reach;
- a post with no live home copy, such as a removed unaddressed post, because the engine
  retracts the rippled copies of an `expanding` reach whose origin is not live (the check is in
  the same statement as the write, so a send-back landing in between cannot be undone by it);
- a reach that is not `held`: an `expanding` one keeps its schedule, and `done` and `stopped`
  are left as they are.

On the batch side a resumed reach is an ordinary due row; nothing in the engine knows it was
frozen. `advanceDue` takes it on from the stored tick, schedule and polygon, never through
`initialiseNew` (which needs a post with no reach row): to the tick the clock is at, back on the
hazard schedule if the clock has not moved on, or back to `done` if it had finished. The clock is
the post's own arrival, so a reach held for hours takes every step it missed in one run and ripples
into the communities of all those steps together. The reach mailer picks the row up once the
engine has written `updated_at`, and `mailNewlyReachedForPost` mails only members who are inside
the reach at the row's current tick, are absent from `rippling_reach_notified`, and are on a
community where the post is Approved and not deleted. So everyone newly inside the reach is told
in one pass, each member once, however many steps that run covered. A copy withdrawn before the
freeze (`deleted = 1`) is not recreated, its members are not mailed and its poster is not joined
to it again (`addPosterMembershipToRippledGroups` ignores deleted copies), and a copy pulled back
to Pending stays Pending and its members are not mailed. `ResumedReachTest` pins this against the
exact row `ResumeReachIfHeld` leaves.

A Reject or Delete at home ends the reach instead (§6).

Freezing governs what we SEND, not who has been reached:

- **Not sent**: reach mail, daily digest and the daily-posts push all exclude a frozen post. It
  is under review, so advertising it is the one thing we should not do.
- **Not browsable**: the feed, badge and search filter `status != 'held'`.
- **Unchanged**: a member outside the polygon is still told the post has not reached them, and
  a reply from them is still held. They have not been reached, and freezing does not alter that;
  the answer is the same one they would get on a post still expanding.

The first two end when the reach resumes.

### Back to pending spares hand-approved and checked copies elsewhere

`handleBackToPending` first lists the copies a moderator has looked at on communities other
than the ones the acting moderator is acting on (`moderatorApprovedElsewhere`: live, Approved,
`approvedby IS NOT NULL` or `checkedby IS NOT NULL`). Only `handleApprove` sets `approvedby`
and only a moderator's check sets `checkedby`; the content check, auto-approve, the ripple
insert and a microvolunteer check leave both NULL. Those copies are left exactly as they are:
Approved, `approvedby`/`approvedat` kept, no `needs_moderator`, no log. Every other live copy has
its approval cleared and goes to Pending through `SendForReviewGroupsExcept`, and the acting
moderator's own copies always do. The member-report quorum and a moderator's report call
`SendForReviewAllGroups`, which spares nothing.

### Home Back to pending withdraws the copies (`rippling_blocked`)

`handleBackToPending` (`iznik-server-go/message`) calls `withdrawRippledCopiesAndBlock` when the
acting moderator moderates a group the post was posted to directly (`HomeGroups`,
`rippled_in = 0`). Each rippled-in copy, other than a spared hand-approved one, is retracted the
way `retractRippledCopyInGroup` retracts one: soft-deleted, a Message/Deleted log to that group,
and the poster's ripple-join membership (`rippled = 1`) removed when they have no other live post
there, with no Group/Left. The post is then recorded in `rippling_blocked` (one row per post),
the home copies go to Pending, and the reach is frozen. Back to pending from a receiving
community's moderator, or the member-report quorum (`SendForReviewAllGroups`), withdraws nothing.
`SendForReviewAllGroups` moves only live copies (Approved, not deleted) to Pending, so a withdrawn
copy stays withdrawn and gets no Hold log. The Check queue's Pull back is not this: it is a
moderator pulling back their own community's self-published copy for a look, so it neither
withdraws copies nor writes `rippling_blocked`.

A spared rippled-in copy survives the ripple engine while the home copy is Pending: the reach is
`held`, so `retractOutOfReachCopies` and the opt-out retraction skip it, and
`retractCopiesOrphanedByOriginRemoval` and `removeStaleAndRetract` spare a held reach whose home
row is still Pending. Once the home copy is deleted or rejected, those retract it like any other
copy. While the reach is held the post is out of the nearby feed, so a spared copy shows on its
own community's listings (which filter on that community's `messages_groups` row), not nearby.

When a receiving community sends a post back and the home copy is spared, the origin is still
Approved, so the reach is not frozen and keeps expanding. When the home copy goes back to Pending
too, the reach is held until the home community approves it again.

`initialiseNew` never starts a reach for a post in `rippling_blocked`, and an Approve does not
resume a blocked post's held reach (§5a). That is what makes the block durable: a repost removes
the reach row, and without the block the next approval would start a new one.

`messages_groups.locked_by_home` is still honoured where set (`handleApprove` refuses a locked
copy while the home row is not Approved; auto-approve, the content check, incoming mail and
TrashNothing ingestion skip it; approving a home group clears it), but nothing sets it.

---

### The earned-reach gate (`RIPPLE_EARNED_REACH_ENABLED`, dark by default)

With post-moderation (see
[../../moderators/post-moderation.md](../../moderators/post-moderation.md)) a post can be
live without any human look (origin `approvedby` NULL, no `checkedat` anywhere). The gate
stops such posts spreading ahead of scrutiny. It applies only where a post can have
published itself: an origin on an approve-mode community (`AutomodMode`: the
`FREEGLE_AUTOAPPROVE_TRIAL_GROUPS` list, or every community when
`FREEGLE_AUTOAPPROVE_ENABLED` is on, never one in the shadow list). Everywhere else
`approvedby` NULL is the content check's ordinary promotion of a trusted member's post, and
the gate leaves it alone, so switching `RIPPLE_EARNED_REACH_ENABLED` on changes nothing
outside the trial. The scout gate in `firstreply` match mail is scoped the same way.

- **Hold**: `initialiseNew` skips an unreviewed post until it is
  `RIPPLE_AUTOAPPROVE_HOLD_SECONDS` (default 1h) old. No reach row exists during the hold,
  so the post is absent from every reach consumer (§7). A mod look (approve/check) lifts
  it; `--msgid` runs bypass it like the arrival cutoff.
- **Exposure cap**: before `advanceDue` persists a tick's polygon, the gate requires
  `RIPPLE_CLEAN_VIEWS_PER_GROUP` (default 5) distinct non-poster viewers
  (`messages_likes` type View) per community the post would then be on (already rippled-in
  + this tick's candidates), and no flag - a flag being any `User2Mod` chat message
  referencing the post from a non-poster, or a microvolunteer Reject. A capped tick is
  **not consumed**: the polygon, `tick` and `status` stay put (so every §7 consumer of the
  polygon freezes with it), `awaiting_review_since` is stamped, and `next_expansion_at` is
  pushed a few minutes out for re-evaluation. When exposure catches up, a mod looks, or
  the gate is switched off, the paused time is banked into `awaiting_review_seconds`, the
  stamp cleared, and the advance proceeds from the tick where it stopped. The same
  verdict gates the tick-0 ripple-in inside `rippleIntoNewGroups`.
- **Consumers must respect the pause**: anything that pushes a post to people beyond its
  current polygon has to check the gate itself. `firstreply` match mail does this by
  skipping unreviewed posts entirely while the gate is on (match mail can reach someone
  beyond the current edge, and a matched member's reply raises `min_tick`).
- Pull back from the **Check** queue (Go `markchecked.go`) is a pull-back, not a home
  decision. The origin goes Pending, held by the moderator and marked `needs_moderator`;
  every unreviewed copy elsewhere goes back to its own Pending queue with the neutral "moved
  this post back to pending" text; a copy another community's moderator approved or checked
  stays live. Nothing is withdrawn and nothing is written to `rippling_blocked` (that is a
  home community's Back to pending, below). The reach is paused (`status = 'held'`, §5a) and
  the await stamp settled. A later Approve of the home copy resumes it (`held` goes back to
  `expanding`) and, being a moderator's look, lifts the gate for good; a Reject ends it (§6).

## 6. Retraction

As a capped reach shrinks or the reachable set changes, `retractOutOfReachCopies`
soft-deletes rippled-in copies no longer in reach, and removes the ripple-join membership
when the poster has no other live post there. A **held** reach (from a report, a Check
pull-back or Back-to-Pending) is paused: while the home copy still exists, its copies persist for
per-group moderation and are not retracted, so re-approval restores the copy without re-rippling.
Once the home copy is deleted or rejected there is nothing left to moderate against, so the pause
no longer protects the copies: `retractCopiesOrphanedByOriginRemoval` retracts them whatever the
reach status. A held reach is spared only while the home row is still Pending; once the home copy
is approved the reach has resumed (§5a) and is an ordinary one again (a blocked post's stays held).
The same applies to `removeStaleAndRetract`, and to a reject at home.

A community switching ripple-out off retracts the same way - see §4a.

When a post genuinely leaves the browsable set - deleted, withdrawn, expired, rejected on its
origin group, or aged out (90 days after its last live arrival, `MessageSpatialService::RECENT_DAYS`) - `removeStaleAndRetract` drops its reach row and retracts every
rippled-in copy. Absence from `messages_spatial` alone does not trigger this: a live post can
be absent while the index job is down or mid-run, so the expander asks the source tables
whether each absent post still belongs in the index (`stillQualifyForIndex`, which shares its
conditions with the index's add pass). Ageing out counts only live approved memberships: a
dead membership (such as a retracted-copy tombstone) can neither age a post out of the index
nor keep it in, and a repost makes a post fresh. Where a post carries conflicting outcome
rows, its latest row states its outcome.

## 7. Consumers of the reach

- **Browse / Nearby feed:** members see rippled-in posts via
  `ST_Contains(rippling_reach.polygon, member point)`, filtered by the member's own distance
  preference (`browseMaxDistance`), which also filters their mail. `browseMaxDistance` is
  applied in **both directions**: INBOUND (the viewer only sees/receives posts within their
  own distance) and OUTBOUND (a post is only shown/mailed to people within the *poster's*
  distance of it - the author-side cap in `isochrone/message.go`'s `authorReachCapWhere` and
  the digest's `DistancePreferenceFilter::passesBothPreferences`).

  Since the ripple grows to the ceiling rather than to the origin's band (§3a), **this
  preference is what holds each member to their own band** - it is no longer only a narrowing
  the member opted into. A member who has never touched the slider must therefore still have
  one, which is what `browse:backfill-max-distance` materialises: their band's cap in
  `browseMaxMinutes`, and the routing-derived radius for it in `browseReachMaxDistance`. On
  live only 2,900 of 121,000 recently-active members had ever set one, so without that pass
  the wider ripple would reach a city member with everything inside 45 minutes of a post.

  The same pass records the band NAME in `settings.browseDensityBand`, because the budget it
  derives cannot be read backwards to recover it: 20 minutes means either a dense member on
  their cap or a sparse member who asked for less, and the two are the same number. Anything
  that has to admit a member
  against something chosen per band - the rural overflow lane, when enabled, picks one ring
  per band - needs the band itself. It is stamped for members whose budget needs no correction as well,
  which is most of them: a value written only alongside a correction would be missing for the
  bulk of the membership, which is the same shape of silent near-inertness as the two failure
  modes below.

  **That pass is the single writer of `browseReachMaxDistance`, and it has three failure modes
  worth knowing, because each was live for weeks and none was visible.**

  *It can be pointed nowhere.* The radius comes from a `/town/near` call, and a member whose
  lookup fails is deliberately left alone rather than given a wrong cap - which means left with
  NO band limit. So a broken endpoint does not shrink the pass, it voids it. Measured
  2026-08-15: `BROWSE_TOWN_NEAR_URL` was unset on the batch host, so every call went to the
  compose-internal default, which does not resolve there. 1,018 of 2,260 scanned members
  failed, and across 202,837 active members not one held a band radius: 147,891 had nothing
  and 54,951 held the unlimited sentinel (sparse members, who return it before needing a
  lookup). The banding was therefore inert in production while the command reported success.
  It now fails when a quarter of lookups fail AND at least 20 have failed, so the config error
  is loud. `batch-prod` must set `BROWSE_TOWN_NEAR_URL`; the compose default is unreachable
  from its network.

  *It can be silenced by the towns table.* `/town/near` sizes a candidate box off the travel
  time asked for - about 12 miles at the narrow end of the slider - and the towns table holds
  only ~234 major places, so for much of the country that box is empty. The town names are
  display material for the "Near: ..." hint, but the same response carries
  `reach_radius_miles` (the isochrone road frontier) and `reach_polygon` (its shape), and the
  handler used to return before its routing call when the box came back empty. A member whose
  nearest curated town lay outside the box therefore got no radius at all, and both readers
  treat a missing radius as a failed derivation: the backfill leaves them with no band limit,
  and the slider stores the "no limit" sentinel - so dragging to "Nearer" switched every
  distance filter off, on browse, on the unread-count badge, in search and in post emails.
  Measured 2026-09-02: 91 members held the sentinel beside a budget below their own cap, 16%
  of everyone sitting on the 5-minute stop; the reporter (Hastings, nearest curated town Lewes
  at 27 miles) was being mailed Eastbourne posts 16 miles away. The routing call now runs
  whether or not there are candidate towns, and `useReachDistance.loadCap` repairs the stored
  pair on sight - the sentinel below a member's own cap cannot be a choice, because only the
  top stop means "no limit" and only at the ceiling does it store the sentinel.

  The hint's place names no longer come from `towns` at all. They come from the `places`
  gazetteer (GeoNames, places of 3,000+ people), because with `towns` a Wellingborough member
  at the 5-minute stop read "Max 1-2 miles by road. Close to Northampton": Wellingborough,
  Kettering and Rushden are not curated towns, so the nearest one was 12 miles away. The
  examples are the biggest places in the outer half of the reach, so they move outwards as the
  slider widens. When nothing is in reach, the nearest place comes back with its
  road distance (`closer_miles`, from the drive-metrics lookup, omitted rather than replaced by a straight line when routing cannot say), shown as "Nearest town: X, N miles by road". The reach itself is one
  figure, "Up to about N miles by road", the median frontier. `towns` still anchors Community
  News areas, which is now its only reader.

  *It decays.* Nothing else writes the key, so a member who joins after a run has no band
  limit, ever - and a member who moves, or an area that grows denser, drifts away from the band
  they are held to. The full pass runs NIGHTLY (02:40) and closes both: it gives new joiners a
  default and reconciles everyone else. Measured on live 2026-09-01 it scanned 132,228 members
  in 2h33m, which is what makes a nightly schedule affordable; a separate cheap `--missing-only`
  pass is no longer scheduled, because a nightly full pass already covers what it covered.

  **`browseReachMaxDistance` is a separate key from `browseMaxDistance`, and the split is
  load-bearing.** `browseMaxDistance` is the member's own choice and applies in BOTH
  directions unless they have separated them, so writing a band default into it would silently
  cap how far away other people see that member's posts: a city member's band radius is ~4.8
  miles, so their giveaways would stop travelling almost immediately - the exact opposite of
  growing the ripple to the ceiling. How far someone will travel to collect is not the same
  question as how far their own post should travel to find a taker.

  Because those really are two questions, the member can answer them separately: the "How far
  away" control is one slider by default, with a "Set separately" action that reveals a second
  one ("Who sees my posts") on the same scale. That writes `myPostsMaxMinutes` /
  `myPostsMaxDistance`, and **their absence is what "linked" means** - every outbound reader
  falls back to `browseMaxDistance`, which is the pre-split behaviour exactly. Merely revealing
  the second slider writes nothing; only dragging it does, so a member who never touches it is
  unaffected. "Link them again" patches both keys to `null`, and they are **stored as JSON null**:
  `PATCH /session` replaces the settings blob wholesale (`JSON_MERGE_PATCH`, which would delete
  them, is `PatchUser`). So "JSON null means unset" is a contract every outbound reader honours,
  not a transient state.

  | Key | Set by | Inbound | Outbound |
  |---|---|---|---|
  | `browseMaxDistance` | the member, via the slider | yes | yes, unless `myPostsMaxDistance` is set |
  | `myPostsMaxDistance` | the member, via the second slider (absent until they use it) | **never** | yes, wins over `browseMaxDistance` |
  | `browseReachMaxDistance` | the backfill, from their band | yes (only when the member has not chosen) | **never** |

  The two sliders do NOT share a maximum. The inbound one tops out at the member's own band cap
  (`town/near cap_minutes`), because that is as far as the reach engine will admit them; the
  outbound one tops out at `DensityService::ceiling()` for everyone, because a post's reach grows
  to the ceiling whatever band its origin is in. Band-capping the outbound slider would tell a
  city member their posts reach 20 minutes when they already reach 45. On the shared scale the
  inbound track is greyed past its cap rather than being drawn short.

  Readers: `DistancePreferenceFilter::maxDistanceMiles` (inbound, falls back to the band default)
  and `authorMaxDistanceMiles` (outbound, `myPostsMaxDistance` then `browseMaxDistance`, never the
  band default); Go `isochrone.resolveMaxDistance` (inbound, same fallback) and
  `utils.AuthorReachCapWhere` (outbound, the same two keys in SQL). The Go and PHP outbound
  resolvers must agree exactly: absent, JSON null and `<= 0` all fall through to
  `browseMaxDistance`, while the sentinel stops there and means "no limit". Note
  `JSON_EXTRACT(...) IS NULL` is **false** for a JSON null, so "unset" is tested through the
  `NULLIF`/`COALESCE` chain, and the cast is `DECIMAL(30,6)` because the 16-digit sentinel does
  not fit in `DECIMAL(20,6)`.

  An explicit choice is carried across as the travel time it says, clamped to the member's band
  cap; only the derived radius is recomputed. A member who never chose is put ON their band cap
  every run: their stored `browseMaxMinutes` is the pass's own output rather than a preference,
  so it is re-derived rather than read back. Holding `browseMaxDistance` is what "chose" means
  here, because the slider has always written both keys in the same save. No location, or a
  failed density or routing lookup, means the member is skipped and left untouched.

  **Everything the pass does has to be idempotent, because it runs over the whole membership
  on a schedule.** It used to read a stored budget as a FRACTION of the old fixed 5-30 slider
  and stretch it onto the member's 5-45 band range. That is the right thing to do exactly once,
  on the day the slider changes. Re-applied on every run it is a ratchet: the pass reads its own
  output as if it were still an old-scale value, so each run walks the member's chosen travel
  time further in whichever direction their band points - a sparse member goes 15 → 20 → 30 →
  45, and 45 for a band that earns the ceiling is the "no limit" sentinel, while a dense member
  goes 20 → 15 → 10 down onto the narrowest stop. The 2026-09-01 run put 1,185 members on the
  sentinel in one night, and the standing shape of the data is the same story: 31,916 sparse
  members piled on 45 and 7,747 dense members on 10. A future scale change belongs in a one-off
  command, not in the reconciler.

  Dropping the rescale stopped the ratchet but did not undo it. The budget rule kept whatever it
  read, so every member the ratchet had already moved stayed where it left them and nothing ever
  widened them again. The narrowest went silent: a dense member on 10 minutes has a ~1.5 mile
  radius, which empties their digest candidate set every morning, and the digest then stamps
  `lastsent` and sends nothing, so the once-a-day guard blocks every later tick. No bounce, no
  suppression, no `email_tracking` row - the member simply stops hearing from us (SR-8BWZ3). The
  2026-09-01 run left 17,584 dense members below their 20-minute cap, and 11.8% of them had had
  no daily digest since, against a 2.19% baseline. That is why a member who never chose is
  re-derived rather than preserved: it puts about 21,300 of them back on their band cap through
  the ordinary nightly pass, and it cannot freeze a future drift the same way.

  **The unlimited sentinel is no longer safe below the ceiling.** It means "defer to the
  server's own reach", and the server's own reach is now the ceiling - so it only says "as far
  as my band goes" for a member whose band earns it. A medium-band member left on the sentinel
  would silently gain the widest band's reach (measured on live: a 33-mile radius around
  Peterborough against the 30-minute band they should have). Below the ceiling, both the
  backfill and the slider store a real derived radius at the top stop; only at the ceiling is
  the sentinel written.

  **The viewer's own posts always come first.** A member's own open posts are included in the
  feed regardless of reach (`isochrone/message.go` own-posts arm) and flagged with `mine`
  (`MessageSummary.Mine`, set when `messages.fromuser` = the viewer). The client
  (`composables/useMessageSort.js`) floats `mine` posts to the top of *every* sort order (New
  to you / Newest / Closest), newest-first, just below any paid pinned clearance. Without this,
  members lost their own posts among the reach-ordered feed and assumed they were not showing
  (Discourse 9933).

  The containment test itself is served through **sandwich bounds**
  (section 11): the exact polygons are grid-fill
  isochrones averaging ~11k vertices / 178 KB, so the hot queries first consult two small
  derived polygons stored as SAME-ROW columns on `rippling_reach` — `outer_bound` (a
  verified superset, NOT NULL and spatially indexed: outside it = definitely out) and
  `inner_bound` (a verified subset, nullable: inside it = definitely in) — and only fetch
  the exact polygon for the thin band between them, always via a correlated `EXISTS`
  (MySQL's lazy BLOB fetch does not cross OR items). The browse feed and count DRIVE
  their R-tree from the small `outer_bound` index rather than the polygon's, so completed
  posts are pruned by the index itself. Same-row storage means every polygon write sets
  the bounds in the SAME statement (`ExpandService`, all four write paths) — no timing
  window can exist between polygon and bounds. One exception: MySQL error 1713 ("Undo
  log record is too big") is raised from the OLD values of the updated columns — both
  `polygon` and `outer_bound` are SPATIAL-indexed, so their previous geometries are
  undo-logged in full and can jointly overflow the 16KB undo page even when each alone
  fits. When that happens the advance is split into two statements — polygon+scalar
  fields first, bounds second (`ExpandService::advanceSplitForUndoLog`) — accepting a
  one-statement bounds lag for a post that otherwise never advances at all. A separate
  degree-scale `ST_Simplify` ladder (`storeWithUndoLogShrink`, with a `ST_Buffer(…,0)`
  repair) remains as a last-resort backstop; note the geometry columns hold lon/lat
  degrees despite their SRID 3857 tag, so simplify tolerances must be degree-scale.

  The `outer_bound` sentinel ladder every reader relies on: a real bound (cheap
  reject/accept work) > `ST_Envelope(polygon)` (derivation failed — the MBR still finds
  the row and the exact polygon decides) > a degenerate POINT (completed posts ONLY —
  pruned from the browse R-tree; consumers that still serve completed posts, i.e. the
  digest's "came and went" section and held replies, treat POINT as "no bounds info" and
  use the exact test). The bounds preferentially come from the routing server
  (`iznik-routing-go/bounds.go`): derived on the same rasterisation grid the exact
  polygon is traced from (morphological dilate/erode + simplification budgeted inside
  that margin, so superset/subset hold by construction), shipped as
  `catchment_outer`/`catchment_inner` on point-form `/v1/catchment`, and verified against
  the stored polygon on write (`Ripple\ReachBoundsService`); otherwise derived in SQL
  (`ST_Buffer(ST_Simplify(polygon, tol), ±tol)`, tol 0.002°). A provided inner is held to
  a **usefulness** bar as well as a correctness one
  (`ReachBoundsService::ensureUsefulInner`, `INNER_MIN_AREA_RATIO`): the routing grid's
  erosion disintegrates ribbon-shaped rural reaches and ships a town-core fragment
  covering 1–2% of the polygon, which verifies as a subset yet sends nearly every
  in-outer viewer to the full polygon test (the Aug 2026 db3 saturation — the band ran
  at ~58% against the designed 7–19%). An inner covering less than half the polygon's
  area — or missing altogether — is replaced by the SQL derivation from the stored
  polygon (~90% coverage); `ripple:backfill-inner-bounds` repairs rows written before
  this guard existed. A rejection clip that shrinks the polygon NULLs `inner_bound` in
  the same statement (`ClipReachForRejectedGroup`, `reapplyClips`), since a stale inner
  bound would keep showing the post in the just-rejected area; the sync that follows the
  clip then re-derives a safe inner from the clipped polygon.

  The single-point gates consult the same sandwich: `ReachQueryService::isWithinReach`
  (browse Nearby / reply-eligibility / held-reply release in batch), the message-list
  replyeligible probe and the chat reply hold (shared Go fragments in
  `rippling/reachbounds.go`). Being PK lookups they skip the MBR conjunct, and they
  treat POINT bounds as absent so completed posts still resolve against the exact
  polygon.

  Production migration: a plain ALTER cannot deliver this schema on the ~10 GB hot table
  (NOT NULL + SPATIAL index = tablespace rebuild under Galera TOI; verified on Percona
  8.0.43 that ALGORITHM=INSTANT refuses both), so `ripple:migrate-reach-bounds-schema`
  does a pt-online-schema-change-style shadow copy: full-schema shadow table, chunked
  resumable copy deriving bounds per row (completed posts get the POINT sentinel),
  `updated_at` delta catch-up, then an atomic RENAME swap. Dev/CI just run the Laravel
  migration (small tables).
- **Unified digest distance scoring:** the reach polygon feeds each post's closeness score.
- **Reach mail:** the join notification when a post ripples to within reach. Two change feeds
  drive it, one per direction. The post side resumes from a mark; the member side looks back
  60 minutes:
  - *The post's reach moved.* `UnifiedDigestService::sendReachDigests` resumes from a per-shard
    mark on `rippling_reach.updated_at` (`config` key `reach_mail_mark_shard{N}`), stored as the
    time the pass started so a row written in the same second is caught next tick. A dry run
    or a pass stopped early leaves the mark alone. So does a pass in which the routing service
    was unreachable or returned a retryable error (`RoutingRetryableException`), but only for
    15 minutes (`REACH_MARK_MAX_HOLD_MINUTES`): after that the mark moves to the pass and one
    error is logged. A post that fails for any other reason is logged and does not hold the mark. A cold start reads
    the last hour. A repost of a Taken or Received post bumps `updated_at` (`JoinAndPostAs` in
    iznik-server-go), since its reach row survives with its old stamp.
  - *The member changed.* Joining a group, changing postcode, returning after 90 days away, or
    switching to immediate mail queues the member in `rippling_reach_member_pending` (written
    through iznik-server-go's `reachqueue` package by `authMiddleware`, `ProcessSettingsUpdate`, `addMemberToGroup`,
    `putMembershipsPartner`, `PutUser`, `PatchMemberships`; and by `ExpandService`'s ripple
    auto-join and `user:add-membership` in PHP - see `ReachMemberQueueService`). The same pass
    drains the queue oldest first, partitioned by `MOD(userid, shards)`. A row that fails for its own
    reasons goes to the back of the queue; a routing outage stops the drain and keeps the rows.
    It asks `mailNewlyReachedForPost`
    about each candidate post scoped to that one member. A candidate is a post whose reach last
    changed no earlier than `freegle.ripple.reach_member_window_minutes` (60, `RIPPLE_REACH_MEMBER_WINDOW_MINUTES`)
    before the member was queued, so a member who joins or switches to immediate mail is told
    about the last hour's posts and not about every open post that covers them. A drain that
    runs late covers the same posts, up to twice the setting back from the drain. `ripple:reconcile-reach-members` runs
    daily at 04:36 UTC (after the backup drain, so the pass it sets off finishes before the digest) and re-queues anyone whose join or postcode change since yesterday has no ledger row
    after it. A re-queued join is measured from the re-queue, so a missed hook costs the posts
    of that day and they hear about the hour before the re-queue.
  The `rippling_reach_notified` ledger dedupes both feeds, so their overlap is harmless.
  Neither feed tells a member about a post that arrived on their community before they became
  eligible, measured against the copy's `messages_groups.arrival` plus the look-back, in
  `mailNewlyReachedForPost`. A join is per community and is read from `memberships.added`. A move,
  a return and a switch to immediate mail are about the member: the drain records the time from
  the queue row in `rippling_reach_member_since` (the latest wins), and a waiting queue row counts
  the same way until then. A queue row keeps a move, a return or a switch when a join follows it,
  and its time only moves forward. A member with no row is not limited. Arrival is per community, so a
  post that ripples into another of their communities later is new to them. The daily re-queue
  of a missed move carries the time of the move.
- **Held replies:** a reply from outside the post's current reach is parked in
  `rippling_held_replies` rather than delivered, so local people keep first chance. Every hold
  is a **delay with a due time** rather than an open-ended wait - see §7a. One exception: a
  post's FIRST reply is not held at all when the replier is inside the reach the post will
  eventually have (`rippling_reach.max_polygon`). They were always going to be allowed to
  reply once the ripple got there, so holding them delays a poster who currently has nothing
  without protecting local-first ordering in any lasting way. See
  [first-reply.md](first-reply.md); gated by `freegle.firstreply.passthrough.enabled`, off by
  default.
- **Rippling Explorer (ModTools `/rippling`):** draws the exact polygon and tints groups from
  the per-tick `reachable_group_ids`.

### 7a. A held reply is delayed, not withheld

Holding out-of-reach replies protects local-first ordering. The failure was in the exit: a hold
ended when the ripple covered the replier, when the post's reach reached `done`, or when the
post went. Measured on live, **three in four held repliers live somewhere the ripple will never
reach**, so for them the only exit was the backstop - days later, by which time a quarter to a
third of items have already gone. In practice their reply was not delayed, it was discarded.

Only a decided `out` holds anything. If the routing server cannot answer, the reply is sent,
and the pass-through is counted as `reply_undecided_passthrough` in `rippling_event_metrics`
so the cost of an outage can be read afterwards.

So every hold now carries a due time, computed at hold time from how far the replier is from
the item:

```
delay = clamp(base_minutes + per_mile_minutes × milesFromOrigin, base_minutes, max_minutes)
```

Defaults (`freegle.ripple.reply_delay.*`): base **15** minutes, **3** minutes per mile, ceiling
**180** minutes. A typical held replier sits about 18 miles out and so waits about an hour;
nobody waits more than three. Somebody just past the boundary is delivered a little after the
locals, which is the whole intent - they are not competing with people who have not been told
yet, they are simply second.

Distance is measured from the **nearest point on the reach boundary**, not from the item. The
band is meant to hug the isochrone: a reply from just outside the line is in practice one of
the locals, because the line is a modelled drive-time contour rather than a fact about who can
collect. "How far past the edge are you" is what separates a near-miss from someone genuinely
distant.

Measuring from the item, which this did until 2026-08-12, ranks held repliers consistently at
one instant but is the wrong input for a timer, because the reach moves and the distance to the
item does not. It also scaled the wait with something irrelevant: on live rows a replier 0.36
miles outside the boundary was charged 55 minutes because the item was 13.2 miles off, and one
1.47 miles outside was charged 42 for an item 8.9 miles away.

Measured over 566 held replies across two days, the change takes the mean wait from 50.8 to
29.2 minutes. Nearly half of them (269) sit within two miles of the boundary, and those go from
37.5 minutes to 17.1 - about the base wait, which is the point. Five get marginally longer,
because their reach polygon does not contain its own origin.

The boundary distance is `ST_Distance` on the reach polygon, but only after re-tagging it:
`rippling_reach.polygon` is declared SRID 3857 and stores raw lng/lat degrees, so as stored the
result is in coordinate degrees, which are anisotropic and cannot be turned into minutes.
`ST_SRID(polygon, 4326)` against `ST_SRID(POINT(lng, lat), 4326)` gives real metres.

**No `ST_SwapXY`**, despite 4326 being nominally latitude-first. Measured on our server,
`ST_Distance` under 4326 reads X as longitude and Y as latitude, which is the order the rows
already store. The control is London to Birmingham: 101.2 miles untouched, 138.7 with the axes
swapped, against a true 101.6. Swapping "to be correct" reinterprets UK coordinates as sitting
near the equator, and the resulting error is the wrong size to look obviously wrong - it cost a
round of this work before a unit test with hand-computed geometry caught it.

About 12ms per row against polygons averaging a megabyte, which is affordable because it runs
once at hold time and once per sweep for rows still waiting. Recomputing each sweep is the
point: the distance past the edge shrinks as the isochrone advances on the replier.

Coverage still wins. `ripple:release-replies` runs `releaseCovered()` first and `releaseDue()`
second, so a replier the ripple reaches early is released then rather than waiting out their
timer.

**PHP decides the wait; the API only quotes it.** The Go and web hold paths leave `dueat`
NULL, and the every-minute sweep stamps it, so the rule is enforced in exactly one place and
the pre-existing backlog gets a due time on the first sweep instead of staying stuck.

The site does have to say the number **before** the member presses Send, though - that is the
point of the delay, and an open-ended "we'll pass it on as soon as it reaches you" is the
wording it replaces. So `ripple:expand` publishes the policy into `config` under
`ripple.reply_delay`, and the Go read path computes the estimate from it
(`rippling.LoadReplyDelayPolicy` / `ReplyDelayPolicy.DelayMinutes`), returning it as
`replydelayminutes` alongside `replyeligible=false`. Published rather than restated as env
vars on the API host precisely because the two ends must not drift: a member told "about 40
minutes" whose reply then waits three hours is worse off than one who was told nothing.

The estimate costs no extra query. `ReachBlockedOrigins` already reads the blocked rows for
the containment test, so it carries `rippling_reach.lat/lng` off them and the delay is then
arithmetic. Only the minutes cross the wire - the blurred origin the distance is measured from
stays server-side, like every other reach geometry.

Two things make it an estimate rather than an appointment, and the wording reflects both. The
covered release can free a reply early, so the UI says "within about", not "in". And the Go
side measures with a WGS84 geodesic where PHP uses a spherical haversine, which differs by
under a tenth of a mile at UK distances; the display rounds to five minutes, well outside that.

Releases are counted by reason - `released_covered`, `released_delayed`, `released_maxed`,
`released_backfill` - in `rippling_event_metrics`. Without the split, the delay would be
invisible: every release looks the same in a single counter, so there would be no way to tell
whether the new exit is doing anything.

A release also queues the chat push for the reply (`push_notify_chat_message`). The push queued when the
reply was processed was dropped while it was held, so without this the poster was emailed but not pushed.
It also reopens a chat the poster had closed: while the reply is held the chat stays closed, because there is
nothing new to show, and a hold that is dropped reopens nothing.

### 7b. Relevance ranking (browse feed AND digest - same engine)

The browse/Nearby feed is **not** reverse-chronological. Both it and the unified digest order
posts by a **rippling relevance score**, computed by one shared function
(`isochrone/score.go` `Score()`; the Laravel `DigestPostScorer` mirrors it for mass mail and is
unit-tested against the Go reference values).

**Score** (per post, all terms in `[0,1]`):

    Total = W_close·close + W_fresh·fresh + W_budget·budget + W_anchor·anchor

- `close = 1 − distance/reachRadius` (clamped ≥0) - closeness. Uses the **blurred** great-circle
  distance, the *same* figure the card's distance badge and the unread-count distance filter use,
  so the viewer's slider and the server's ordering can't disagree. (Digest approximates drive-time
  as haversine÷reach because a per-recipient isochrone on mass mail is infeasible; the `/rippling`
  "Digest preview" uses real drive-time.)
- `fresh = 1 − ageHours/windowHours` (clamped ≥0).
- `budget = exp(−engagement / (budgetDecay/12))`, where `engagement = (views + 3·replies)/max(ageH,1)`
  - an **engagement-decay** term: the more a post has already been seen/replied to, the lower it
  ranks, spreading attention across posts.
- `anchor = 1` for a home-group post, else 0.

**Final browse order** (`isochrone/message.go`, `sort.SliceStable`): **pinned first** (a
`messages_pinned` row - paid bulk-offer clearances floated to the top), **then Score descending**,
**then arrival (newest)** as the tiebreak. The score is exposed as `MessageSummary.Score` and the
`nearby` store preserves that server order.

**One clock on every browse feed.** The client re-sorts the list it is given
(`composables/useMessageSort.js`: "New to you" = unseen by score then seen newest-first,
"Newest posted", "Closest"), and every summary it sorts carries two dates: `posted` (when the
post was written, `messages.arrival`) and `visibleSince` (the oldest live `messages_groups.arrival`,
which a repost or an onward ripple moves forward). "Newest posted" orders by `visibleSince` and
each card's age badge reads the same field (adding "first posted N days" from `posted`), so the
order can never contradict the ages printed on it. The list locks its order at first paint, so a
feed that omits the field is not repaired when the full records load: all three feeds the list
is built from must carry it - the reach feed and `browseView=mygroups` (`isochrone/message.go`),
`/message/mygroups` behind "All my communities" and a single community (`message/groups.go`),
and `/message/inbounds` after a map move (`message/bounds.go`). The last two shipped a zero
until 2026-09-07, and "All my communities" on Newest posted read 27, 7, 3, 28 days
(Discourse 9808/801). Search results (`message/search.go` `SearchResult`) carry the same two
dates, stamped by the Search handler, and its server-side "Newest" order uses `visibleSince` too.

**Weights are per-consumer and env-tunable without a deploy** (defaults `close=1, fresh=0,
budget=1, anchor=0` for both today - closeness × engagement-decay):
- Browse: `RIPPLE_BROWSE_W_{CLOSE,FRESH,BUDGET,ANCHOR}`, `RIPPLE_BROWSE_WINDOW_HOURS`
  (`isochrone/score.go` `LoadScoreWeights`).
- Digest: `ripple.score.weights.*` / `RIPPLE_DIGEST_W_*`, `RIPPLE_DIGEST_WINDOW_HOURS`
  (`config/freegle.php`).

Design spec: `docs/superpowers/specs/2026-06-22-digest-rippling-score-ordering-design.md`.

### 7c. The browse map's shaded area

The browse map shades the area the distance slider describes: **the member's own drive-time
reach**, traced over the road network from their location for the minutes the slider is set to.

It comes back from `/town/near?polygon=1` as `reach_polygon`, and it is free. That endpoint
already runs the routing pass - it is how the slider converts minutes into the mile radius it
stores in `browseMaxDistance` (§7) - so asking for the shape as well costs only the boundary
trace, never a second Dijkstra. Measured on the UK graph for Edinburgh: `/town/near` takes
69ms / 109ms / 264ms at 20 / 30 / 45 minutes today, and 153ms / 337ms / 837ms with the shape.

`useReachDistance({ withPolygon: true })` publishes it through `useReachOverlay`, a small piece
of shared state, and `PostMap` subscribes. That indirection exists so the map does not route the
reach a second time; the alternative was the map making its own identical call. `PostFilters`
(browse) sets the flag. The Feed settings slider does not, and so pays nothing for a map it has
not got. A sequence number in `useReachOverlay` drops out-of-order responses, so dragging the
slider leaves the map showing the travel time the member settled on rather than whichever
response landed last.

**What it does NOT mean.** It is an illustration of how far the *member* can travel, not the set
of posts they can see. A post ripples out from its OWN origin with its own budget (§3a), so a
post can reach a member who could not have reached it in the same time - and at the no-limit stop
the server's own reach governs, which is wider still. The list itself stays filtered by
`browseMaxDistance`, the crow-flies radius, so the shading and the list are close but not
identical. Never use `reach_polygon` for containment; it is also simplified (§2a).

`PostMap` falls back to a convex hull of the posts currently shown whenever no reach has been
published - pages with no slider (explore, the landing pages), a member with no known location,
or a routing failure. That hull is what the overlay used to be in all cases. It answered "where
did the posts we happen to have land", which drifts with whatever is on offer and says nothing
about travel time, so the reach wins wherever we have it.

## 8. Kill switches and key config (`config/freegle.php` `ripple.*`)

- `enabled` (`RIPPLE_ENABLED`) - master switch.
- `reachable_gate` - member-based reachability targeting (else polygon-only).
- `proximity_notes` - the "quicker to get to" moderator note (independent).
- `extent.*` (`target_users`, ...) - the audience governor.
- `density.*` (`RIPPLE_DENSITY_ENABLED`, `k`, band thresholds, `max_minutes` per band) - the
  per-post drive-time budget (§3a). Off reverts every post to the flat cap.
- `reply_delay.*` (`RIPPLE_REPLY_DELAY_ENABLED`, `base_minutes`, `per_mile_minutes`,
  `max_minutes`) - how long an out-of-reach reply waits (§7a). Off reverts to release on
  coverage or backstop alone.
- `reply_saturation_stop` (5), `hazard_hours`, `rippled_in_pending_hours` (0).
- `repost_keeps_reach_days` (`RIPPLE_REPOST_KEEPS_REACH_DAYS`, 7) - how recently a post must
  have been live for a member's repost to resume its reach rather than restart it (§5). 0 disables.
- `RIPPLE_HIDE_PENDING` (apiv2 env, on by default) - hide a post that has no
  `rippling_reach` row yet for its first ten minutes. Set to `0` to show every post at once.
- `earned_reach_enabled` (`RIPPLE_EARNED_REACH_ENABLED`), `autoapprove_hold_seconds`
  (`RIPPLE_AUTOAPPROVE_HOLD_SECONDS`, 3600), `clean_views_per_group`
  (`RIPPLE_CLEAN_VIEWS_PER_GROUP`, 5) - the earned-reach gate (§5), approve-mode
  communities only.

Per-community rather than config: `groups.settings.rippling.{out,in}` switches rippling off for
one community in either direction (§4a), set only via `php artisan ripple:opt-out`.

## 9. Data model

- `rippling_reach` - one row per active post: origin, current `polygon` (SRID 3857), the
  `outer_bound` / `inner_bound` sandwich columns the hot read queries consult before the
  exact polygon (see §7; `outer_bound` is NOT NULL + spatially indexed and drives the
  browse R-tree), cached slim `schedule` (per-tick drive-time / audience / reached-group
  ids, no geometry), `tick`, `status` (expanding / stopped / done / held),
  `reachable_group_ids` (the current tick's set, used by retraction), the sizing decision
  the post was built under - `density_band`, `density_radius_miles`, `max_minutes_cap` (§3a)
  - and the earned-reach instrumentation `awaiting_review_since` / `awaiting_review_seconds`
  (§5: stamp while cap-paused, lifetime accumulator once resumed or settled). Bounds
  maintained in the same statements as the polygon writes; prod schema migrated via
  `ripple:migrate-reach-bounds-schema` (shadow copy + swap).
- `rippling_held_replies` - one row per reply held for being outside the reach, and one for
  each photo sent with a held reply, which carries the reply's hold time so it is released or
  dropped with it. Each row has `dueat` (§7a) and `releasedat`, two similar names one letter
  apart: `dueat` is when it becomes due, `releasedat` is when it actually went. A count of held
  replies leaves out rows whose chat message is an Image.
- `messages_groups.rippled_in = 1` - marks a rippled-in copy (vs the origin membership).
  It is also how the post's **home groups** are identified, and they are a SET: `HomeGroups`
  (`iznik-server-go/message/message.go`) is every `rippled_in = 0` row, and
  `NotifyPosterFlag` relays a moderation action to the poster only from one of them. The
  client's `isHomeGroupRow` (`composables/rippleStatus.js`) reads the same column per row;
  `homeGroupId` still picks the earliest of them where ONE anchor is needed (which chat a
  Blank Reply joins). A TrashNothing cross-post is one post sent directly to several
  communities, whose mails arrive a second apart, and every one of those copies is home -
  modelling home as the single earliest row told the others they were rejecting a
  rippled-in copy and dropped their mail to the member (Discourse 10115).
  Identify home from this column and nothing else. In particular an arrival window
  (`messages_groups.arrival` close to `messages.arrival`) does not work: approving
  re-stamps `messages_groups.arrival` to the approval time while `messages.arrival` keeps
  the time the post was received, so any post moderated slowly has no row inside the
  window and reads as having no origin at all - which silently opens everything gated on
  "is this the home group?".
- `rippling_proximity` - cached "quicker to get to" P/Q points per (msgid, groupid).
- `logs` `text='Rippled'` - the ripple-join marker used for rejoin suppression.
- `memberships.rippled = 1` - marks a membership rippling created, when the member's own post
  rippled into that group and we auto-joined them (§5). Every statistic that asks "were they
  already a member?" must exclude these - see §10a. The flag is cleared, and a Group/Joined
  log row written with the text `Ripple-created membership became ordinary: <reason>`
  (`TrashNothing-placed membership became ordinary: <reason>` when the row's `added_origin` is
  `tn_unaddressed`), once the member has something to do with the community: they join it or
  move into its area
  (`rippling.ClearRippledMembership` in iznik-server-go), or they post on it, reply to a post
  posted on it, or write back to one of its ordinary members about their rippled post
  (`ripple:clear-engaged`, `RippleEngagementService`, every five minutes). A reply or write-back
  from a TrashNothing member clears nothing: they join communities through TrashNothing, and a
  `replied` join through `PUT /memberships` or the reply join in `CreateChatMessage` skips them
  too. Its first run looks back
  30 days; `ripple:clear-engaged --since=2026-06-23`, run once, checks every membership rippling
  has made without moving the scheduled run's saved positions. The clear counts
  towards the "Seen on many groups" spam check like any join. `memberships_history` keeps
  its flag. An account merge that keeps a membership one account was placed on and the other
  chose writes the same log, with the reason `merged with an account that chose this
  community`. `ripple:backfill-memberships` flags a membership only when the `Rippled` log is the
  latest Group/Joined row for it, so it leaves alone a cleared membership and one the member
  left and joined again themselves.
- `memberships.implicit` is taking over the changing half of `rippled`: 1 while the member has
  not knowingly joined, copied from `rippled` when the column was added. Every write of
  `rippled` writes `implicit` with it: a ripple join sets both, and both clears (`ClearRippledMembership`
  and `RippleEngagementService::clear`) set both to 0. The clears also take a row with
  `implicit = 1` alone, which is a TrashNothing poster placed on a group they never chose (see
  the TrashNothing reference). A TrashNothing implicit membership starts with mail off, not
  with the ripple-join settings below: that poster is never told. The readers that ask "is this
  an ordinary member?" now read `rippled = 0 AND implicit = 0`, so a TrashNothing placement is
  not one: the established-member test (`rippling/attribution.go`, `metrics.go`, `analytics.go`,
  `ReplyAttributionBackfillService`), `PosterMessagingGroups`, the chat reach check in
  `chat/chatmessage.go`, the story feeds, the birthday appeal, the volunteers named in the onboarding tips and the
  "seen on many groups" check. `rippled` itself is still written alongside `implicit` until it is retired.
- `memberships.added_origin` (also on `memberships_history`) takes over the fixed half: how the
  row was created (`rippled` for a ripple join, `tn_unaddressed` for a TrashNothing placement,
  `partner` for a TrashNothing add, and so on; the list is in `iznik-server-go/addedorigin` and
  `Membership::ADDED_ORIGINS`), set once at insert. Mostly nothing decides on it, the readers use
  `implicit`. The exceptions are the per-group welcome and the "seen on many groups" check in
  `MembershipsProcessingService`, which skip a `tn_unaddressed` join, and the spread check in
  `iznik-server-go/user/user.go`, which ignores history rows with that origin. The member-list API
  reports it, and the join log text follows it.
- Rows older than the column read `unknown` until `memberships:backfill-origin` fills them from
  the join logs (`MembershipOriginBackfillService`; dry run unless `--send`, and it only reads
  and writes rows still `unknown`, so it can be stopped and run again). A membership takes its
  latest Group/Joined log, ignoring the "became ordinary" rows, and `rippled = 1` is `rippled`
  whatever the logs say. A history row takes the join log for its user and group nearest its
  `added`, within a minute. A join by someone other than the member is `moderator`; one by the
  system with no reason, or by the legacy placeholder user 0, stays `unknown`; the member's own
  join with no reason (and `Auto`) is `posted` when a post of theirs reached the group from 5
  minutes before to 30 after, otherwise `Auto` is `replied` and no reason stays `unknown`. It
  prints counts by origin and by reason for `unknown`, and reports, without acting on them,
  memberships whose flag, latest join and history disagree about rippling, and those whose latest
  join was logged over a day after the row was added (usually carried over by a merge).
- Every insert into either table sets `added_origin` through one helper per codebase,
  `addedorigin.ForInsert` in Go and `Membership::addedOriginForInsert` in the batch. A new row
  that would be `unknown` is still created, and reported to Sentry as an error naming the
  insert, so a new join path that forgot its origin shows up. `PUT /memberships` and `PUT /user`
  take an `origin` (`manual`, `posted`, `replied` or `signup`; anything else is a 400 on a
  member's own join). A moderator adding someone else is always `moderator`, whatever origin the
  request carries, and a client that sends only the old `manual` flag gets `manual` for true and
  `replied` for false. An email sign-up on a community's join page (`/explore/join/<id>`, where
  every logged-out Join lands) sends that `groupid` with `signup`, so the account is created on
  the community.
- A community a post rippled into may write to the poster about it once the poster is an
  ordinary member there (`PosterMessagingGroups`: an Approved membership with `rippled = 0`
  and `implicit = 0`, so neither a ripple join nor a TrashNothing placement counts). Whether an action turns the post away,
  which stops it rippling back, still goes by `HomeGroups`.

### 9a. Shared geometry (`rippling_reach_geom`) - RETIRED

**This layer is GONE**: the drop (§9c) removed the shared table, the hash columns and, once
production had dropped them, the `GeomShareService` / `rippling/geomshare.go` code itself.
This section stays as the design record for the interim it served.

`polygon` was byte-for-byte a function of (origin, tick), so posts from the same origin stored
identical multi-hundred-KB blobs - measured 42% redundant across the table, which is the
estate's binding disk constraint (design: `plans/2026-08-23-rippling-reach-polygon-dedup.md`, shipped in PR #1402 and removed from `plans/` on 2026-10-28; git history at `3e65b6af25`).
Each distinct geometry is therefore stored once in `rippling_reach_geom`, keyed by the MD5 of
its WKB, and reach rows point at it via nullable `polygon_hash` / `max_polygon_hash` columns
(FK RESTRICT, so deleting a still-referenced geometry physically fails).

The contract, defined once per language in `GeomShareService` (PHP) and
`rippling/geomshare.go` (Go):

- **Readers** never assume the shared row: `LEFT JOIN` + `COALESCE(g.geom, blob)`, correct
  before the backfill, during it, and after the drain. A NULL hash always means "read the
  blob".
- **Writers** upsert the geom row first (no-op `ON DUPLICATE KEY UPDATE`, idempotent under
  the concurrent backfill shards / maxreach cron / Go clip), then write blob + hash in one
  statement - single-table UPDATEs hash the polygon column AFTER assigning it, so the hash
  always matches the stored bytes.
- **The clips** (`ExpandService::reapplyClips`, Go `ClipReachForRejectedGroup`) mutate the
  blob in place, so they NULL the hash in that same statement and re-point afterwards - a
  shared geom row is never mutated, because up to 261 posts share one.
- **No reference counter, deliberately.** The `messages` FK cascade and four explicit delete
  paths bypass any counter, so on Galera it could only drift. `ripple:gc-reach-geometry`
  instead PROVES a geometry unreferenced: age grace, two passes agreeing across at least the
  grace interval, an anti-join re-checked inside the DELETE itself, and the FK as backstop.

It existed to shrink the polygons, and the polygons went entirely (§9c) - so deduplicating
them became wasted work and the shared table pure overhead. Its four operator commands
(`ripple:dedup-geometry`, `ripple:verify-geometry-dedup`, `ripple:drain-deduped-blobs`,
`ripple:gc-reach-geometry`) were deleted first, and the scheduling PR that would have kept
them running (#1403) was closed as obsolete. The read path (`COALESCE` over the shared row)
survived only until production dropped the columns, and was then removed with the other
legacy branches. `overflow_bounds` was never deduplicated here anyway: it was JSON-of-WKT
rather than a GEOMETRY.

### 9b. Cell-set (raster) storage (stacked on §9a)

Sharing identical polygons (§9a) is one order of magnitude; the next is to stop storing a
*vector tracing* of the reach at all and store the *membership grid* directly instead
(the raster storage plan, shipped in PR #1406 and removed from `plans/` on 2026-10-28; git history at `3e65b6af25`). `polygon`/`max_polygon` are ~11k-vertex
boundary tracings of an area the routing server itself computes as a grid fill and discards
immediately after tracing (`iznik-routing-go`'s `buildIsochroneGrid`/`traceBoundary`); this
stores that grid, RLE-compressed, on a fixed 0.0003-degree lattice (the same one the
overflow rings already use).

Measured 2026-08-25 on six REAL PRODUCTION polygons (read-only over the live tunnel), 7,787
to 33,819 vertices: **19.5x to 22.0x, 20.2x overall**. That is the figure to use. Eight
Bristol-sized routed isochrones measured 36.2x to 43.7x and one earlier production polygon
measured 45x; both are the top of the range rather than the middle, because the ratio rises
with boundary detail per unit area.

**Whole-table sizes, not a sample of rows.** Two earlier attempts at this figure were both
wrong in the same direction and are worth knowing about, because either mistake is easy to
repeat: sampling the 200-500 *newest* rows oversamples rows that are still expanding, and
reading the `polygon` column directly misses that **82% of rows have already been drained by
§9a** - their `polygon` holds a sentinel and the real bytes live in `rippling_reach_geom`.
Measured through the column, a row looks like 69KB; measured through the join every reader
actually uses, it is 342KB.

Measured 2026-08-25 from `information_schema`, which cannot be sampled wrongly:
`rippling_reach` 19.1GB + `rippling_reach_geom` 21.5GB = **40.6GB a node**. After the drop
(§9c) that becomes ~3.5GB, and ~11GB at the steady state once every row carries grids -
about **12x**, freeing ~37GB a node, and the whole shared table goes with it. `outer_bound`
is then 64% of what each row holds, so the geometry that **stays** is where any further
saving would have to come from, not the grids.

The ratio is shape-dependent, so treat 45x as that polygon's number rather than the
column's: grid bytes scale with area and boundary complexity, WKT bytes scale with vertex
count, and the win comes precisely from production storing tens of thousands of vertices
to describe an area a grid describes cheaply.

**Rings measure the same, and are now measured rather than inferred.** `overflow_bounds` is
a JSON column, not a geometry one - `{bbox, rural: {lane: WKT}}` - so each lane's ring is its
own polygon inside it. Four real production rings pulled from two rows (2026-08-25),
9,001 to 42,643 vertices across both the `medium` and `sparse` lanes: **21.5x, 21.6x, 22.7x,
23.7x**. That sits squarely on the 19.5-22.0x measured for reach polygons, which is the
expected result - a ring is boundary-dense in the same way a reach is. Ring blobs are the
table's largest: 11,303 rows carry one, mean 604KB, max 1,788KB.

**Turning a polygon into cells happens in exactly one place** - `iznik-spatial-go`'s
`POST /v1/reach/rasterize` (its `cellset` package) - the same discipline `GeomShareService`
established for content-hash canonicalisation: two independently-written rasterisers could
disagree at a boundary cell in ways nothing would catch; one writer cannot disagree with
itself. **Everything else about a cell set is duplicated deliberately.** Decoding, testing
a point, serialising an already-computed grid, and subtracting one grid from another are
all deterministic arithmetic on a fixed versioned format with nothing to canonicalise, so
`App\Services\Ripple\CellSetService` (PHP) and `iznik-server-go/rippling`'s own port (Go;
not a shared module - see below) both do them directly, proven identical via a golden
vector generated by the real encoder rather than hand-written. That is what lets a reader
on a hot path answer "is this point inside" without a network round trip.

**The three rules that define the format**, stated here because each is a decision someone
will otherwise have to reverse-engineer from the encoder, and getting any of them wrong is
silent:

1. **A cell is set if and only if its CENTRE lies inside the polygon** (even-odd rule). This
   is the boundary convention, and it is deliberate rather than incidental: a cell the
   boundary merely clips is *out*. So the stored area can differ from the polygon by up to
   half a cell either way along the edge - at most ~33m N-S, ~19-25m E-W at UK latitudes.
   That is the entire accuracy claim, and §9c measures it against real polygons. The
   alternative rules (any-overlap, which only ever grows the area; majority-coverage, which
   needs the clipped area computed per cell) were rejected for being respectively biased and
   expensive, not because centre-in is more accurate.
2. **Each blob is scoped to its own reach's extent, not to the global lattice.** The header
   carries `MinCol`/`MinRow`/`Cols`/`Rows`, so a Bristol-sized reach stores a Bristol-sized
   grid whose cells happen to be *aligned* to the global lattice. Only the alignment is
   global. This is what keeps a decode proportional to one reach's area rather than the
   country's, and why two reaches can be compared cell-for-cell with no resampling.
3. **The format version lives in the magic** (`"CCS1"`), not in a separate field. A change of
   lattice or layout becomes `CCS2` with its own magic, so a v1 reader hands back "bad magic"
   on v2 bytes instead of misreading them - which is what makes a future format change a
   gradual, detectable migration rather than a stop-the-world rewrite.

**Three columns, one per geometry the table stores.** All nullable, all unindexed -
nothing ever queries the bytes in SQL; they are opaque to MySQL and decoded in application
code. They began as purely additive mirrors, so that a deploy ahead of a backfill was a
no-op with every reader falling back to the geometry or its §9a hash. **They are now the
only stored GRID form (§9c)** - and under labels-truth the stored LABEL supersedes the grid
per row (the grid-removal endgame section above), so for a retired row `reach_labels` is
the only stored reach at all.

| Column | Mirrors | Written by | Read by | Backfill |
|---|---|---|---|---|
| `max_polygon_cells` | `max_polygon` | `MaxReachService::storeMaxPolygon` | `isWithinMaxReach`, Go `firstreply.ShouldPassThrough` | `ripple:backfill-max-reach-cells` |
| `polygon_cells` | `polygon` | all four `ExpandService` polygon writes | `ReachQueryService::isWithinReach` | `ripple:backfill-reach-cells` |
| `overflow_cells` | `overflow_bounds` | both `ExpandService` ring writes | `iznik-spatial-go`'s ring index build | `ripple:backfill-ring-cells` |

**The rejection clips subtract, they do not re-rasterise.** When a secondary group
rejects a post, `ExpandService::reapplyClips` and the Go `ClipReachForRejectedGroup` both
shrink `polygon` with `ST_Difference` - and shrink `polygon_cells` by rasterising the
*rejecting group's own area* and subtracting it. That way round because after the
difference the surviving reach is frequently bigger than the group that clipped it, so
re-rasterising the result would cost more than the write it is meant to make cheap.
Subtraction is a bitwise AND-NOT: `CellDegrees` is fixed rather than per-blob, so both
grids are already on the same lattice - no resampling, no reprojection, and no ambiguity
for two implementations to disagree about. If anything about the cell path fails, the
column is set NULL and the reader falls back; it is never left holding a stale grid,
because a stale grid is *more* permissive than the polygon it disagrees with.
A reach wholly inside the rejecting group, on a post that is still live, is kept as an empty grid
with its `rejected_groups` rather than deleted, so the expander does not start a fresh reach that
ripples back into the refusing community.

**`outer_bound` and `inner_bound` survive the drop** - still GEOMETRY, still spatially
indexed, still derived MySQL-side in the same statement that writes the reach. They are
buffered simplifications rather than envelopes (`ST_Buffer(ST_Simplify(reach, 0.002),
±0.002)`), about 19KB a row, and they are the R-tree access path every SQL-side prefilter
drives from. At that size they are noise against what is being removed, and losing the
index would be the 2026-08-21 outage again. Post-drop they are derived from the grid traced
back to a boundary (`/v1/reach/vectorize`, exact at tolerance 0), falling back to the
grid's own bounding box.

**The rings are the biggest win, and the shape that made it easy.** Measured 2026-08-23,
`overflow_bounds` was *half the table* at 860KB a row, with rings averaging 37,000
vertices - and every one of those vertices already sits on the 0.0003-degree lattice,
because the rings are traced from a routing-server raster. The read path then downsamples
that tracing into a ~130m coarse raster anyway (§How a read surface must ask the ring
question), so the stored precision is parsed once and thrown away. `overflow_cells`
mirrors `overflow_bounds`' nesting and JSON paths exactly, with each ring's WKT replaced
by base64 cell bytes, so `iznik-spatial-go` asks for a lane with the identical
`JSON_EXTRACT` it always used. It builds that lane's coarse raster from the cells when
they are there and parses the WKT when they are not - **per lane**, so a partly-converted
table is a normal state rather than a migration window. The coarse raster itself is
unchanged at 192 cells and ~9KB a ring: the cells replace the *parse*, not the
accelerator, and a fine cell set held in the index instead would be megabytes per ring.
`overflow_bounds` was the authority for three things, and §9c moves all three onto the
cells: the map overlay now draws rings traced back from the grid, the "which lanes does
this post carry" test is a `JSON_CONTAINS_PATH` against `overflow_cells` (whose lane paths
are identical by design), and `has_overflow` is regenerated from `overflow_cells IS NOT
NULL` with the same index shape. The cells document then also carries the two scalars
(`fairness_budget_min`, `bbox`) that previously lived only in `overflow_bounds`, because
after the drop it is the only place they can live.

There is no shared Go module between `iznik-server-go` and `iznik-spatial-go` for this: this
repo's dev/test containers and Docker build contexts each sync only their own top-level
directory, so a cross-module dependency cannot resolve inside either. iznik-server-go
carries its own small port; iznik-spatial-go - the only service that ever needed the actual
rasteriser - carries the whole `cellset` package as an ordinary internal package of its own
module.

**Deploy order matters for the rings.** `dataset_reachoverflow.go` queries
`overflow_cells` unconditionally, following the stance `dataset_reach.go` already
documents for `polygon_hash` (this module has no `information_schema` readiness gate).
Run the migration before redeploying the spatial servers.

**The ring conversion is all-or-nothing per row, and that is load-bearing.** A post can
carry several rings (a rural ring per band, plus cluster wedges), each needing its own
rasterise call. `ripple:backfill-ring-cells` therefore converts a row completely or leaves
it untouched: storing the rings that succeeded and dropping one that failed would write
`overflow_cells` NOT NULL, and from there nothing can tell. The sweep's own
compare-and-swap only revisits rows where `overflow_cells IS NULL`; the §9c drop
migration's third guard tests that same condition; and `ripple:verify-cells-parity` has
eight read cases, **none of which reads ring cells at all**. So one transient failure from
the rasterise endpoint would lose one lane's ring permanently, and after the drop there is
no WKT left to rebuild it from - that lane would admit nobody, silently, for the life of
the row. Failing the whole row instead makes the drop migration refuse, which is the
outcome worth having. The command reports any failed rings and tells you to re-run with
`--reset-mark`, because the resume mark advances past a skipped row.

### 9c. Storing ONLY the cells

§9b put a grid beside every geometry, which made the table slightly *bigger*: the 36-44x is
the ratio between two representations, and it only becomes disk when the geometry stops
being stored. §9c is that step. `polygon`, `max_polygon` and `overflow_bounds` are dropped,
along with the whole §9a dedup layer (hash columns, their indexes and FKs, and
`rippling_reach_geom`). Measured against the whole-table sizes in §9b: **40.6GB a node
today, ~3.5GB immediately after the drop and ~11GB at the steady state** - about 12x.

**During the transition every reader was two-era, and the schema decided which era it was
in**: `LegacyGeometry` (PHP), `rippling.LegacyPolygonReady`/`LegacyOverflowReady` (Go) and
`reachLegacyForm()` (the spatial server) each asked `information_schema` once per process.
Nothing was feature-flagged, because a flag can disagree with the schema and that cannot.
Once production dropped the columns, the guards and every legacy branch were deleted (the
follow-up PR to #1406), the transition-era commands with them, and the drop migration was
turned on by default so dev/CI schemas match production. A straggler database that still
carries legacy rows needs a checkout from before the removal (or
`RIPPLE_DROP_LEGACY_GEOMETRY=0` to hold the drop while it backfills there).

Where each question is answered once the columns are gone:

| Question | Answered by |
|---|---|
| Point-in-reach: reply gate, feed, badge, search, digest recipients | The spatial index's id list, or a run-stream probe of `polygon_cells`. `partial` ceases to exist: a 33m lattice has no ambiguous boundary cell to defer on |
| Point-in-max-reach (first-reply passthrough) | A probe of `max_polygon_cells` |
| Feed / search / badge universe | `spatial.ReachContaining` id lists; degraded mode is the `outer_bound` superset in SQL, refined by probing each returned row's cells in Go |
| Digest recipient selection | `outer_bound` narrows in SQL, then the message's grid is fetched ONCE and every candidate's point probed against it |
| Digest unmailed gate | A pure id comparison against the spatial index, fail-closed like `RingIndex::admits` |
| Reach radius (digest score denominator) | A streaming walk of the grid's run endpoints |
| Distance outside the reach (held replies) | Streaming distance to the nearest covered cell |
| Reach extent shipped to the feed | `ST_Envelope(outer_bound)` - 223m/side wider than the polygon's envelope, and consumed only as an over-estimate |
| Map overlay, reach and rings | `POST /v1/reach/vectorize` - the grid traced back to a boundary, at a display tolerance |
| Sandwich bounds after a write or clip | Derived from the traced grid; fallback is the grid's header bbox |
| Which groups a reach touches (clip, retraction, crosspost count) | `POST /v1/groups/intersecting` - grid-vs-grid `Intersects`/`Within` on the shared lattice |
| The rejection clip | `Subtract` on two grids; when nothing is left the row stays with an empty grid while the post is live, and is deleted once it is not |

**Tracing is the inverse valve, and lives in one place** for the same reason rasterising
does. `cellset.ToMultiPolygonWKT` walks the grid's boundary edges, taking the left turn at
a diagonal pinch so two regions touching at a corner come out as separate simple rings
rather than one self-touching figure-eight, and nests holes under the shell that contains
them. At tolerance 0 it is exact in the only sense that matters: rasterising its output
through the production rasteriser reproduces the same covered cells. It is not
byte-identical, and must not be asserted to be - the stored grid's header records the
source polygon's envelope, which is legitimately wider than the covered extent a trace
reproduces.

**Writes fail rather than degrade - for rows the grid still serves.** While the polygon
existed, a failed rasterise left `polygon_cells` NULL and readers fell back. With the grid
as the only stored form for an UNLABELLED row, a failed rasterise fails the tick: the post
keeps its previous reach and is retried next sweep. A RETIRED row (label + union threshold
stored) is the deliberate exception: its writers bind NULL by design and skip the rasterise
entirely - the label is its reach record.

**Verification.** `ripple:verify-cells-parity` asks the OLD question and the NEW question
of the same row at the same points, per read case, and reports where they differ and by how
much - deliberately sampling the boundary band (the polygon's own vertices, jittered by
fractions of a cell) because uniform points over a bounding box are dominated by cases
where a lattice and a boundary cannot disagree. It fails on a containment difference more
than one cell from the edge, a radius more than a configurable percentage out, a trace that
changes coverage, or a difference it cannot measure. Run it BEFORE the drop, on a database
that still has both forms.

The group-relations case measures how much a group and a reach actually share by
inclusion-exclusion - `|A| + |B| - ST_Area(ST_Union(A, B))` - rather than by
`ST_Area(ST_Intersection(A, B))`. Two polygons that meet along a boundary as well as
(or instead of) an area intersect to a `LINESTRING` or a `GEOMETRYCOLLECTION`, and
`ST_Area` rejects those outright with `ERROR 3516 ... unexpected type GEOMCOLLECTION`;
real group boundaries follow shared edges, so on production data that is the common case,
not a corner. `ST_Union` of two areal geometries is always areal, so the arithmetic is
always defined.

That one-off parity command has since been removed. The same `ERROR 3516` hazard is
guarded in the live code by a different route: `unionWithOriginGroupArea()` in
[`ExpandService.php`](../../../iznik-batch/app/Services/Ripple/ExpandService.php) wraps
the coverage fraction in a `CASE WHEN ST_GeometryType(inter) IN ('POLYGON',
'MULTIPOLYGON')` guard, so `ST_Area` only ever sees polygonal input and a
`GEOMETRYCOLLECTION` yields a NULL fraction instead of an exception.

Measured on eight real isochrones (2026-08-25): 640 containment probes, 88 differences -
87 boundary probes at *exactly* 0.000m from the edge and one interior probe at 7.98m, none
beyond a cell, exterior 0/80. The 87 are `ST_Contains` excluding a point lying ON the
boundary while the grid includes the cell whose centre is inside; the one is the opposite
direction, so the grid does occasionally miss a point the polygon covered - by eight
metres, against a 33m lattice and the ~400m of location blur every origin carries. Reach
radius worst 0.63%. Traced coverage identical on all eight. Group intersects/within agreed
15/15 both ways. And the clip - `ST_Difference` then rasterise against grid `Subtract` -
came out with **zero** cells of symmetric difference, so the two implementations of the
shrink agree exactly rather than approximately.

**Operator order (as run, completed on production 2026-08-26).** Deploy, then the three
backfills to completion (`ripple:backfill-reach-cells`, `-max-reach-cells`, `-ring-cells`),
then `ripple:verify-cells-parity` read by a human, then the drop DDL - **with the table's
writers silenced estate-wide first**; see the rollout procedure in §9c below, learned the
hard way. The backfill and parity commands (and their scheduled mop-up sweeps) were removed
with the legacy branches once the transition completed - run them from a checkout predating
the removal if a straggler database needs them.

**Two production lessons from the run, kept for the next migration of this shape:**

- **"Completion" regrows until the drop.** `ripple:backfill-reach-cells` deliberately
  skipped `status='expanding'` rows - ExpandService rewrites their cells on every tick -
  but a post's *final* tick flips it to `done` without writing cells (nothing left to
  expand to), so a pre-cells expander whose only remaining step was "finish" landed in
  `done` with `polygon_cells` still NULL, invisible to ticks and already behind the sweep's
  resume mark. Measured: 155 such rows three hours after the one-off backfill finished.
  Nightly `--reset-mark` sweeps converged the population. The drop guards themselves are
  full-table scans (the ring guard alone took 42s on production), so quiet minutes before
  the first DDL statement are the guards working, not a hang.
- **`--include-expanding` finished it at sweep speed**: lifting the expanding-rows skip
  converted the stragglers directly (safe: the write was the same compare-and-swap, a tick
  landing mid-flight won). Run on production 2026-08-26: 5,721 rows in ten minutes, 70
  harmless CAS losses to live ticks, and all three drop guards read zero.

**Run `ripple:verify-ring-cells-parity` as well - the other one does not cover the rings.**
`ripple:verify-cells-parity` has eight read cases, seven over `polygon_cells` and one over
`max_polygon_cells`; none of them reads `overflow_cells`. Without the ring command the rings
convert with their *presence* guarded by the drop migration and their *correctness* guarded by
nothing, which is a poor position from which to run an irreversible DDL. It compares each
stored ring grid against a fresh rasterise of the WKT it replaced, and catches the three
things the migration cannot see for itself: a ring with no grid (that lane admits nobody once
the WKT is gone), a grid with no ring behind it (that lane admits people no ring covered), and
a grid whose covered cells have moved. Read-only, so it is safe against production - which is
the only place the real rings exist.

**FIVE schema operations in total, and only ONE of them does real work.** Every statement is a
separate pass under RSU on a ~50GB table, so the count is a real cost rather than a tidiness
question. It was nineteen.

| # | When | Statement | Cost |
|---|---|---|---|
| 1 | Deploy | add `polygon_cells`, `max_polygon_cells`, `overflow_cells`, `has_max_reach`, `ALGORITHM=INSTANT` | metadata only, seconds |
| 2 | Deploy | add `rippling_reach_maxreach_candidates`, `ALGORITHM=INPLACE, LOCK=NONE` | online index build |
| 3 | Drop | drop both generated columns and their indexes | metadata only |
| 4 | Drop | drop both dedup FKs and all five legacy columns, `ALGORITHM=INPLACE, LOCK=SHARED` | **the rebuild; blocks writes** |
| 5 | Drop | restore both generated columns and both indexes | no rebuild |

Plus `DROP TABLE rippling_reach_geom`, which is not an ALTER and takes ~21.5GB a node with it.

**FEWER STATEMENTS IS NOT AUTOMATICALLY LESS WORK, which is why this is five and not fewer.**
1 and 2 look mergeable and must not be: measured, folding the `INSTANT` column adds into the
index build resets `TOTAL_ROW_VERSIONS` to 0, meaning it **rebuilt the whole table** - and that
form cannot be `LOCK=NONE` either, so it would block writes for the length of a 50GB rebuild.
Two cheap passes beat one expensive one. 3 and 5 cannot merge into 4 at all: a virtual
generated column may not be added or dropped in the same ALTER as anything else.

Two things that used to cost a statement each and are now implicit, verified rather than
assumed: **single-column indexes** go automatically when their column is dropped (so
`rippling_reach_polygon`, `_polygon_hash` and `_max_polygon_hash` need no statement), and the
**foreign keys** ride along inside statement 4. Only the two dedup FKs are named there;
`rippling_reach_shadow_msgid_foreign` also exists and must survive.

**How long the backfill takes, and how to make it shorter.** The defaults
(`--limit=100 --sleep-ms=50`) are cron-shaped: deliberately slow, so a sweep running
alongside normal traffic cannot saturate the rasterise endpoint. For a one-off migration they
are the wrong shape, and the sleep dominates - measured 2026-08-25, rasterising the largest
realistic input (a 373KB, 23,665-vertex production polygon) takes **22ms**, so a 50ms pause
is more than twice the actual work.

| Setting | Rate | 47,927 rows (of 56,317; the rest are `expanding` and skipped) |
|---|---|---|
| Defaults | ~13 rows/s | ~1 hour per backfill, ~3 hours for all three |
| `--limit=1000000 --sleep-ms=0` | ~40 rows/s | ~20 min per backfill, ~1 hour for all three |
| ...plus 4 shards on `--after` | ~160 rows/s | ~5 min per backfill |

Sharding is what the `--after` ceiling is for: give each worker a disjoint msgid range and
they never contend, because each row is one independent statement. Past about four shards the
limit stops being the rasteriser and becomes MySQL egress - the sweep ships ~1.1MB of WKT per
row (`polygon` 297KB + `max_polygon` 416KB + `overflow_bounds` 366KB), so all three backfills
move roughly **53GB** out of the database and into the spatial server. That transfer, not the
rasterising, is the real floor.

Two things that look like speedups and are not. **Sending WKB instead of WKT** buys nothing:
measured on the same polygon, the text is 15.8 bytes a vertex against 16 as binary doubles,
because these coordinates only carry 4-6 decimals - WKB is very slightly *larger*.
(`cellset.FromGeometry` accepts WKB anyway, for the groups index.) And **raising `--limit`
alone** does not help without dropping the sleep, since the sleep is per row, not per run. The
migration and the production SQL both REFUSE while any live row has no `polygon_cells`,
because such a row would simply stop having a reach. The drop is not reversible: `down()`
throws rather than re-adding empty columns, since every reader would then find NULL where
it expects a reach and quietly decide nobody is covered. The rollback is to not run it.
**`ALGORITHM=INSTANT` IS REFUSED ON THIS TABLE, and an earlier version of the DDL that pinned
it failed on its first statement and left every legacy column in place.** In general MySQL 8
would default a `DROP COLUMN` to INSTANT, which edits metadata and leaves the dropped bytes in
every existing row - the columns vanish from `SHOW CREATE TABLE` while `data_length` barely
moves. That much is true and was measured (1,552KB after an instant drop against 16KB after a
rebuild). But it was measured on a *simplified* table, and this one refuses INSTANT twice over:

1. **While any VIRTUAL generated column exists** (`has_overflow`, `has_max_reach`), InnoDB
   refuses to drop *any* column, even one nothing derives from - "INPLACE ADD or DROP of
   virtual columns cannot be combined with other ALTER TABLE actions".
2. **And with those removed, because of the GIS index** on `outer_bound` that the change keeps
   - "Do not support online operation on table with GIS index".

So the shape is: take both generated columns off (each in its own statement, index before
column), then drop **every** legacy column in ONE `ALTER ... ALGORITHM=INPLACE`, then put the
generated columns back over the cell columns. An INPLACE drop rewrites the table by definition,
so that single statement is also the rebuild - measured, a 400-row clone with ~200KB in each fat
column went 91,808KB to 1,696KB with no follow-up. There is deliberately **no** separate
`ALTER TABLE ... FORCE`: it was redundant, and the version that had one could never reach it.

**Index before column, every time** - and not because MySQL would refuse otherwise. It does
not: dropping a generated column **silently rewrites** any index naming it, so
`(status, has_max_reach, updated_at)` becomes `(status, updated_at)` under the same name. A
guard checking only the index name would then skip re-creating it, leaving the wrong index in
place permanently.

The sequence lives in `App\Services\Ripple\LegacyGeometryDrop` rather than inline in the
migration, so `LegacyGeometryDropTest` can run **the real statements** against a
`CREATE TABLE ... LIKE rippling_reach` clone. That is the gap which let the broken version
through: CI never sets `RIPPLE_DROP_LEGACY_GEOMETRY`, and the post-drop tests fake the schema
guard rather than issuing DDL, so nothing executed these ALTERs at all.

That combined drop runs `LOCK=SHARED`, which is **not** a choice: InnoDB refuses `LOCK=NONE` on this table
outright ("Do not support online operation on table with GIS index"), and the GIS index in
question is the one on `outer_bound` that this change deliberately keeps. Reads continue;
writes to `rippling_reach` block for the duration. Afterwards,
check `INFORMATION_SCHEMA.INNODB_TABLES.TOTAL_ROW_VERSIONS` for the table is back to 0 -
that counter, not `data_length`, is the honest signal that no instantly-dropped column is
still lurking in the rows.

**RSU alone is NOT enough - the table's writers must be silenced estate-wide first.**
This page originally said "each block is one RSU pass: desync the node, run it, resync",
and following that took a production node down twice on 2026-08-26. Galera replicates
every write as a full row-image, and those images include even *virtual* generated
columns; an RSU DDL that drops a mid-table or virtual column changes the layout on one
node only, so the next replicated write to the table fails to apply there
(`Replica SQL: Column 29 ... cannot be converted from type 'tinyint' to type
'mediumblob'`), the cluster votes, and the diverged node is expelled and aborts - about
one second after the ALTER returns. Recovery is a full state transfer.

What actually worked, and is the procedure to repeat:

1. The virtual-column drop (statement 1) under plain **TOI** - metadata-only, ~0.1 s,
   applied at the same sequence number on every node, so no divergence window exists.
   TOI is wrong for the big statements only because a long TOI ALTER stalls the whole
   cluster's replication for its duration.
2. **Silence every writer of `rippling_reach` for the whole multi-node rollout** - not
   per node, because mid-rollout the nodes differ from *each other*. Batch writers stop
   with `docker stop freegledocker-batch-prod`; the one api-side writer
   (`ClipReachForRejectedGroup`, the rejection clip) was bounced with a temporary
   env-gated no-op that logged any skipped clip for re-application (none fired).
   Foreign-key CASCADE deletes are safe throughout - each node executes them
   engine-side, so no row-image for this table crosses the wire.
3. Statements 2 and 3 paired, per node, under `SET SESSION wsrep_OSU_method=RSU` -
   **session, not global**: a global RSU left set from an earlier session is what armed
   the first crash. Statement 3's trailing virtual adds would be row-image-tolerant on
   their own, but pairing keeps every finished node at the final schema.
4. `DROP TABLE rippling_reach_geom` under TOI at the end - instant.
5. Restart apiv2 and the spatial servers (including the local `spatial-knn` container):
   apiv2 memoises its schema era per process, and `dataset_reachoverflow.go` memoises at
   startup too (unlike `dataset_reach.go`, which re-asks every delta), so both keep
   naming dropped columns until restarted. Batch CLI commands re-check per invocation.

A node that is down for unrelated maintenance during the window is an opportunity, not a
problem: its rejoin state transfer copies a post-drop donor wholesale, so the DDL never
needs to run on it at all - that is how db3 got its schema.

## 10. The sysadmin analytics tab

One ModTools component (`modtools/components/ModSysAdminRipplingAnalytics.vue`) reads three
apiv2 surfaces, deliberately split so no single request can exceed the production gateway's
timeout:

- `/rippling/analytics` (`rippling/analytics.go`) - the KPIs, trends and "is rippling helping?"
  section. Every query anchors on `rippling_reach` (one row per rippled post, bounded by
  `created_at`), which is what keeps it selective.

  The trend series use **fixed accrual horizons** measured from `rippling_reach.created_at`:
  replies and mean-replies within 36 hours (`ReplyHorizonHours`), taken within 14 days
  (`TakenHorizonDays`). Counting replies/takes *ever* made recent days - which simply hadn't
  finished accruing - draw as a steep mechanical decline (taken outcomes are marked a mean of
  ~19 days after the post enters rippling, so the taken-ever line fell to near zero over the
  trailing fortnight regardless of reality). Each trend row also carries `replied_mature` /
  `taken_mature` flags - false until the day's whole horizon has elapsed - which the component
  renders through a Google Charts `certainty` role, so a still-provisional tail draws dashed
  rather than as a decline. The clock is reach creation, not `messages_groups.arrival`, because
  autorepost bumps `arrival` forward, silently granting older posts longer windows.
- `/rippling/metrics` (`rippling/metrics.go`) - reply attribution channels, geographic hotspots,
  held-reply friction. Small rippling-owned tables only, plus the live-capture boundary date,
  which is cached per process because its query ORs three unindexed nullable columns and so
  full-scans `rippling_reply_attribution`.
- `/rippling/analytics/drivetime[/score|/aggregate]` - the sampled routing pass, driven from the
  client one chunk at a time. `/score` asks `/v1/ripple-eval` for `points_only` (it reads each
  reply's `drive_min` and nothing else), and a points-only eval is answered from the reach engine
  (`rippleEvalPointsFromEngine` in `iznik-routing-go/ripple.go`: one label query for the post, one
  exact arrival per reply) rather than a full-graph 45-minute sweep. Measured on production from
  a city centre: 2.6s per post with the sweep and its rank enumeration, ~10ms cold / ~1ms warm
  from the engine, with identical answers to within the engine's quantisation (~0.3 min).

**A gateway timeout here does not look like a timeout.** The 504 carries no
`Access-Control-Allow-Origin` header, so the browser reports a CORS policy error and the real
cause (slow SQL) is invisible from the console. Two rules follow, both learned the hard way:

1. Never add a query that scans `messages_groups` or `chat_messages` over the dashboard's window
   to these endpoints. Rippling now writes 5-8k `rippled_in` rows a day, so ~75% of a 30-day
   `messages_groups` slice is rippled-in rows: per-day reply-rate / taken-rate / distance KPIs
   built that way measured 40-190s **each** on production. Anchor on `rippling_reach` instead, or
   drive the work from the client in chunks.
2. Bound the DB work with a deadline, not just the request context. fasthttp closes
   `RequestCtx.Done()` only when the **server** shuts down - never on a client disconnect - so a
   browser or gateway that gives up cancels nothing, and each retry stacks another full set of
   queries on top of the ones still running. `/rippling/metrics` therefore wraps the request
   context in a 20s `context.WithTimeout` and names any section that hits it in a `degraded`
   array, so "we gave up" reaches the dashboard instead of rendering as "no data".

The component loads the three surfaces independently: a failure or delay in one fills in its own
panels late (or reports its own error there) rather than blanking the tab.

### 10a. "Was this replier already a member?" - and why ripple-created joins don't count

Almost every effectiveness figure on the tab turns on one test: was the replier an **established
member of an origin group** of the post? If yes the reply is `home` - they'd have seen it anyway,
rippling gets no credit. If no, rippling reached them. That single test drives the rippled-reply
and rippled-taker shares, the reply→take comparison, and the **rescue floor** (posts taken with no
home-group reply at all - the takes that would otherwise have gone nowhere).

The test has three qualifiers, all load-bearing, and it lives in one place -
`rippling.EstablishedOriginMemberExists` in `rippling/attribution.go`:

- **origin groups only** (`messages_groups.rippled_in = 0`) - being in a group the post *rippled
  into* is not being local to it,
- **joined before the post arrived** - the reply flow joins people to groups in order to reply, so
  a join made seconds ago is not evidence of anything,
- **not a ripple-created join or a TrashNothing placement** (`memberships.rippled = 0 AND implicit = 0`) - rippling auto-joins a poster to every
  group their post rippled into (§5), so a frequent poster accumulates memberships of distant
  groups purely as a side-effect of rippling. When one of those groups later hosts a post of its
  own, that member is only there to see it *because* of an earlier ripple.

The third qualifier was missing until August 2026, and it mattered: on production 92k memberships
carry `rippled = 1`, and ~7% of all replies scored `home` were backed by nothing else. Rippling's
own knock-on reach was being counted in the column that means "rippling had nothing to do with
this", so every effectiveness figure on the tab read low.

Those replies now have their own attribution channel, `ripple_join`, one rung below `ripple_group`
in the ladder (`rippling.DeriveAttribution`) - both are membership-level exposure that exists
because of a ripple. It carries no "did this post ripple?" guard, unlike `ripple_reach`: the ripple
that earns the credit already happened, to a different post, and left the membership behind as its
record. The evidence bit is frozen per reply in `rippling_reply_attribution.was_ripple_join`, and
`ripple:backfill-reply-attribution` reconstructs it for older rows - re-reading a frozen
`was_home_member` bit as `ripple_join` where the surviving membership shows that provenance, while
leaving rows whose membership has since decayed away on their original answer.

## 11. Sandwich bounds: the measured facts behind the design

Section 7 describes how `outer_bound` and `inner_bound` serve the containment test. These are the
measurements (prod db3, July 2026) that fixed its shape. They are why the obvious alternatives are
not used.

**Dead ends, do not retry:**

- **A bounding-box or lat/lng prefilter.** The spatial R-tree already is one, and is used. No stored
  box beats the polygon's own MBR.
- **Lossless vertex reduction.** `ST_Simplify` at tolerances from 1e-10 to 1e-5 removes no
  vertices: every vertex of a grid-fill isochrone is a change of direction.
- **Lossy `ST_Simplify` as the stored reach.** Unsafe. At 0.005 degrees it bridges the Thames at
  Gravesend and gains the north bank. The tolerance is in degrees because the coordinates are
  lng/lat labelled SRID 3857, and the Thames there is 0.007-0.012 degrees wide. Simplification may
  only ever produce a bound, never the answer.
- **Asking the routing server per request.** Correct at barriers, but 1.8 s at 30 minutes and 14.7 s
  at 60, against 0.26 s for the whole SQL query.

**MySQL executor facts that dictate the query shape:**

1. `AND` conjuncts run cheap-first, and a BLOB is fetched lazily per stage, so a failing cheap
   conjunct means the polygon is never read.
2. Inside a single `OR`, `CASE` or `IF`, any reference to the polygon column fetches it for every
   evaluated row (2.10 s against 2.3 ms over 8,129 rows). Laziness does not cross expression items.
3. A correlated `EXISTS (... polygon ...)` inside an `OR` is lazy. It is the only safe place for the
   exact polygon.
4. `MBRContains(bound, point)` drives the R-tree from the index alone.

**Rules for anything that writes a reach:**

- Any shrink of the polygon (both `ST_Difference` clip paths) must shrink or NULL `inner_bound` in
  the same statement. A stale inner bound accepts viewers in an area just clipped out, which is the
  same class of error as a Thames leak. A stale outer bound is only loose, which is safe.
- The wholly-within DELETE after a rejected-group clip stays keyed on the exact polygon, not
  `outer_bound`: `ST_Within(outer, G)` is stricter and would stop the secondary clip firing.
- Verify at write time that `ST_Contains(outer, polygon) = 1` and `ST_Contains(polygon, inner) = 1`.
  Anything else, including an error on invalid geometry, falls back to the envelope as outer and
  NULL as inner, which is always correct.

**Do not prune `rippling_reach` rows for completed posts,** either by deleting them or by
degenerating the polygon. A deleted row is recreated by `initialiseNew`'s anti-join on the next
expand, churning and corrupting `created_at`. A degenerate polygon hides "came and went" posts in the
digest, holds every reply to a taken rippled post, and leaves a post that is reopened (which happens
automatically) invisible with no repair path. Completed posts are pruned instead by driving browse
from the `outer_bound` index, whose arms all filter `successful = 0`.
