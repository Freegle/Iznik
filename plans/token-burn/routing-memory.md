# Candidate: Shrink the routing server's memory

Status: running (#2137, #2138, #2139, #2140 open)
Last reviewed: 2026-12-09

## Goal

The routing server holds the UK road graph and the reach engine in memory on each database
node. When this is done the live heap is about 1.2 to 1.3 GB instead of about 2.6 to 3.4 GB,
with the same answers and no slower requests. The memory goes back to the database.

The busy node, db3, runs with `GOGC` at 100 and no memory limit, so its heap grows to about
twice what is live before a collection. There, each MB of live heap saved is worth about 2 MB
of resident memory. This is for the database nodes and the members whose requests they serve,
not for any one screen.

The figures below come from a heap profile of the production router taken on 2026-11-03 and
from the code. "Estimate" marks anything not measured. Where an open PR has measured a figure
on the full UK graph, the measured figure is given with the PR number. MB are decimal.

## Why it qualifies

- Token-heavy because: it changes the graph, grid, overlay and snapshot format in
  `iznik-routing-go`, with parity tests on a 57-million-node graph at each step. The 5 to 12
  weeks of an engineer's time is quoted in a 2026-11-03 analysis that is not in the repo, so
  it cannot be checked. Four of the eight tasks are open PRs; the four left include the
  three that carry the risk.
- Unattended because: tasks 4, 5, 7 and 8 build and are checked locally up to merge, from the UK
  map extract and reach artifacts kept on the dev machine. Task 6 stops at the label sample and
  the rehearsal on a copy of the 7.39 GB production table, and Edward deploys it.
- Worth it because (weak): no incident is recorded for db3; the value is headroom only. The
  router sits inside a 4 GB reservation on each database node (`docs/ops/domains-services-and-
  runbooks.md:38-45`), and the same page records that an unprotected standby router went to swap
  and made the first reach checks after a failover too slow. A map refresh holds a second graph
  beside the first (`iznik-routing-go/README.md:24`). About 2 GB less on db3 means less risk of
  swap or slow reach checks. Task 3 gives about half its planned saving, so the target needs
  re-checking before tasks 7 and 8 (see the open questions).

## What exists today

The profile showed 2,788 MB in use, plus 425 MB of Go slack. Rows marked with PR counts use the
counts #2137 measured on current artifacts; the other figures are from the 2026-11-03 profile.

| Structure | MB | Defined at |
|---|---|---|
| Base edges, 70,162,825 x 8 bytes | 561 | `graph.go:58-61` (`To uint32`, `Secs uint16`, padded to 8) |
| Nodes, 57,658,699 x 8 bytes | 461 | `graph.go:40-42` (two `float32`) |
| Grid | 234 | `graph.go:123-130`, built at `graph.go:162-202` |
| Overlay `Ref` | 228 | `reach_overlay.go:71-86` |
| Overlay `ChainEndB` | 228 | `reach_overlay.go:90-95` |
| Base `EdgeStart` | 228 | `graph.go:212` (`int32` per node) |
| Overlay `OffFromA` and `OffFromB` | 227 | `reach_overlay.go:96-97` |
| Overlay edges, 21.1M x 8 bytes | 169 | `reach_overlay.go:88-89` |
| Overlay `BaseNode` and `EdgeStart` | 103 | `reach_overlay.go:70`, `:88` |
| Quintile | 57 | `graph.go:211` |
| Partition, matrices, boundary index | 74 | unknown split |
| Decoded label cache and maps (up to 20,000 labels) | about 210 | `reach_eval.go:24-30`, `:66` |

- About 38% of nodes have no drive edge (22,174,856 of 57,658,699, 38.5%, counted by `reach
  stats` in #2137) but still cost 25 bytes each across the per-node arrays. 70% of edges sit
  inside chains. About 46% of the chain-table slots are used.
- `dijkstra.go:239-243` - `hasDriveEdge` (function at `:241`) is "has any edge", read through
  `EdgesFrom`, which slices `Edges` by `EdgeStart` (`graph.go:243-245`).
- `graph.go:802-854` - `computeDriveSnappable` builds a `parent` array and a separate `size`
  array, one entry per node each, at boot.
- `main.go:39-46` - boot from the prebuilt artifacts when `REACH_DIR` is set; the build from
  the PBF is the fallback and the only path when it is not.
- `reach_snapshot.go:37` - snapshot format version 2. A version mismatch is refused and sends
  the caller down the rebuild path (`reach_snapshot.go:33-36`).
- `reach_labels.go:16-45` - the stored label format "FRL2". It carries `originChain`, a base
  node id, so renumbering nodes changes what stored labels mean.
- `reach_server.go:352-356` and `README.md:24` - `REACH_DIR_PREV` loads the previous build as
  well, so a map refresh is a rolling label migration. The README puts the second build at
  about 5 GB.
- `reach_server.go:650-719` - `roadBlurPoint`. It sorts candidate road nodes by node id
  (`reach_server.go:706`) and picks one from a seed, so a renumbering moves every blur.
  Members see it: `iznik-server-go/message/matches.go:110` and `postmatches.go:189` call it
  through `iznik-server-go/roadblur`, which caches only in memory (`roadblur.go:78-103`).
- `reach_isochrone.go:20` - `ReachedNodes`, which scans the chain tables on every catchment and
  fairness call.
- `debug_listener.go:44-59` - `/debug/memsummary` prints heap figures, the memory limit and
  `GOGC`.
- `reach_cli.go:27`, `:106` - `reach stats`, which prints junction and absorbed counts on master.
  #2137 (open, not in master) adds dead nodes, the out-degree, the one-way share and histograms.
- `debug.FreeOSMemory` is not called in `main.go` on master. #2138 adds one call after boot, and
  #2140 relies on it.
- `docker-compose.yml:982-991` - the local `spatial` container (built from `iznik-routing-go`)
  sets `GOMEMLIMIT` 9GiB and `GOGC` 50, and `REACH_DIR` is empty by default
  (`docker-compose.yml:1000`). Local dev and CI (the Bristol extract,
  `.circleci/orb/freegle-tests.yml:502-505`) boot without the reach engine.
- Production, read on 2026-11-03 and not re-read since, so the figures now are unknown. Both
  nodes ran the same binary and the same 3 September artifacts:
  - db2 (the standby): the `iznik-routing-go` systemd unit, `MemoryMin` 4G, `GOGC` 50,
    `GOMEMLIMIT` 5GiB. Booted that day: 2.57 GB of heap in use, 2.8 GB resident.
  - db3: no systemd unit, `GOGC` unset (so 100) and no memory limit. Up since 22 October:
    6.66 GB of heap in use, 7.1 GB resident. Its heap profile showed about 3.36 GB live at the
    last collection; the rest was garbage waiting for a collection at twice the live heap. The
    live heap is above db2's because of request-time caches: leaf subgraphs (362 MB) and
    region tables (125 MB).
  - `REACH_DIR_PREV` was set on neither. Binary deploys keep a dated
    `iznik-routing-go.bak-predeploy-*` copy; how the artifacts were copied is not recorded.
- Not on master yet: `reach_stats.go` (#2137), `drive_snappable_test.go` (#2138) and the compact
  chain tables (#2140). `graph.go:46-60` (edge, 8 bytes) and `graph.go:212` (`EdgeStart`, `int32`)
  are unchanged on master.
- Tests that guard the change: `reach_snapshot_test.go`, `grid_test.go`,
  `drive_snapping_test.go`, `ripple_nearestfix_test.go`, `reach_overlay_test.go`,
  `reach_query_test.go`, `ripple_eval_engine_test.go`, and the parity sweep in
  `reach_parity.go`. Their DeepEqual checks on the arrays will have to move to accessors.
- Measured by the open PRs, each on the full UK graph booted from master's artifacts, with
  `GOGC` 50 and `GOMEMLIMIT` 5GiB, on a shared host. None is deployed, so db3's busy-hour effect
  is not known:
  - #2137: 38.5% dead nodes. Every base edge fits 14-bit seconds (largest 6,381 deciseconds).
    Largest out-degree 14. One-way edges 4.2%. 57.0% of absorbed chain nodes have a usable
    offset. In today's node order 28,297,170 base edges (40.33%) need 19 to 26 bits of id step,
    so the 4-byte edge (task 7) cannot start before the renumbering (task 6).
  - #2138: resident memory after boot 2,957 to 2,502 MB (455 MB less); 2,750 to 2,502 MB after
    5 minutes (250 MB less). Heap in use unchanged at about 2,546 MB. The plan said about 145 MB.
  - #2139: about 55 to 60 MB at production's mean label blob of 2,487 bytes (20,000 posts,
    measured 2026-12-08; largest 5,631), against 125 to 130 MB planned. 35 MB at 1.2 KB, 93 MB
    at 5.2 KB. Request time unchanged.
  - #2140: heap 2,547 to 2,300 MB (247 MB less; 235 MB planned). Resident 2,970 to 2,269 MB with
    task 2's collection. 800 requests across 8 endpoints gave identical answers. Boot about
    0.4 s slower.
  - Resident memory after task 2 is about 2,500 MB, not the 2,960 MB estimated. Tasks 2 and 5
    together are about 2,270 MB on db2's settings.
- Issue #2058: `scripts/deploy-prod.sh` starts the router with `nohup` after unmonitoring it, so
  after a deploy db2's router runs outside the `MemoryMin` unit its monit start program uses
  (`ops/hosts/monit/db-node/conf.d/routing.conf:8`). A busy-hour measurement taken after a deploy
  may not reflect the unit. Check how the router was started before reading a db2 figure.

## Decisions settled

- **No memory-mapped snapshot.** It saves about nothing on a node serving traffic.
  `ReachedNodes` scans the chain tables on every catchment and fairness call, the grid build
  at boot touches every node, and a cold leaf build faults 1,000 to 20,000 pages. A file
  rewritten in place under a mapping gives a crash or a silently mixed graph.
- **No dropping the snapshot from the page cache (fadvise).** It saves no resident memory and
  makes every restart read 2.3 GB cold. Go's scavenger already returns the boot scratch within
  minutes. The parts that hold up (one union-find array, `FreeOSMemory` after boot) are task 2.
- **No `GOMEMLIMIT` with `GOGC` off.** It cannot lower resident memory. It turns off the
  forced collection every 2 minutes; a safe limit sits above today's figure, and a tight one
  adds collection work on the request path.
- **One format change, not two.** Dropping dead nodes and any new node order go into the same
  snapshot version, because each change of format means rewriting the stored labels.
- **The dense-live-ids idea is not shipped on its own.** It is a subset of dropping dead nodes.
- **A chain node is kept only if it is absorbed and has a usable offset.** Offsets alone also
  count junctions and halve the saving.
- **The compact `EdgeStart` comes with `hasDriveEdge` reading the degree directly.** Without
  that, snapping is 7 to 26% slower (estimate).
- **Sink nodes stay out of the main grid,** so the snap loops need no check per candidate.
- **No request may get slower and no answer may change,** apart from the one blur move in the
  open questions. Memory is not worth a slower or different result.
- **The version 2 snapshot reader is kept for one release,** so a map refresh across the
  change still loads. Task 6's deploy copies new artifacts to a temporary name and renames
  them, because a snapshot overwritten while it loads gives a mixed graph.

## Open questions for Edward

The 2026-11-03 analysis records rulings from Edward on the first four items. His words are not
in the repo, so each is asked again here.

- Is db3's busy-hour peak the aim, with db3's router keeping its current settings (no `GOGC` 50,
  no `GOMEMLIMIT`, no systemd unit)? Recommended: yes. The build then does not change those
  settings, and acceptance is read on db3 as it runs. The db2 standby already fits its 4 GB
  reservation, so task 2, which mostly helps an idle node, ships as ordinary work.
- Do the blur change and the label rewrite ship in the same release as task 6? Recommended: yes.
  The new node order reorders every blur list, so every blurred location a member sees moves once
  whatever is done; picking by each point's coordinates instead of its number means it never moves
  again because of numbering. The moved point gives the same level of privacy as before. Keeping the old order costs about 140 MB (estimate). The stored labels are then
  translated, not rebuilt, once, through the `REACH_DIR_PREV` rolling migration (set for the
  change, unset afterwards), rehearsed on a copy of the 7.39 GB table first.
- When do you take the db3 busy-hour heap profile and `/debug/memsummary`? Recommended: before
  any merge, so acceptance has a baseline. Not known to be taken; db3 was profiled once on
  2026-11-03, outside its busiest hour.
- Merge #2139 for about 55 to 60 MB? Recommended: yes, it is small and reviewed; no request is
  slower.
- Is the 1.2 to 1.3 GB target still wanted, and is Phase 4 (tasks 7 and 8) still funded? Phase 4
  was funded on 2026-11-03 on the old estimates. It also removes `Graph.Edges` and with it the
  fallback route search used when the reach engine is not loaded, so local dev and CI must first
  boot with the engine. Recommended: keep the target for now. Tasks 7 and 8 save about 670 MB
  (estimate) and carry the risk, so they wait on a db3 busy-hour measurement taken after tasks 2,
  4, 5 and 3 land.

## External prerequisites

- [ ] A session with production access: a heap profile and `/debug/memsummary` from db3 at its
      busiest hour, as the baseline (see the open question on who takes it and when). Read only.
- [ ] Edward or a session with production log access: a day of sampled routing requests exported
      from Loki to a file, so speed can be compared locally. Not available yet (#2139 used a
      seeded random set instead).
- [x] Reach artifacts built from master for the full UK graph: kept on the dev machine, with a
      `/debug/memsummary` of a boot from them (from #2137). Delete them when task 8 is done.
- [x] Production label blob size: measured 2026-12-08 (mean 2,487 bytes, largest 5,631), from
      #2139.
- [ ] Edward, before task 6: a sample of stored label rows, for the check that labels read the
      same.

## Tasks

One PR each. Tasks sharing a letter touch the same files and run in sequence. The open PRs'
descriptions use the earlier numbering: #2140 is task 5 here (task 6 there), and the combined
task 4 here was tasks 4 and 5 there.

| # | Task | Depends on | Parallel track | Touches |
|---|------|-----------|----------------|---------|
| 1 | More `reach stats` output on dead nodes and degrees (#2137, open, green) | - | A | `reach_cli.go`, `reach_stats.go` |
| 2 | Boot uses one array and returns memory (#2138, open, green; 455 MB less resident) | - | B | `graph.go`, `main.go`, `reach_server.go`, `reach_snapshot.go` |
| 3 | Label cache holds the stored blob (#2139, open, green; 55 to 60 MB) | - | C | `reach_eval.go`, `reach_labels.go`, `reach_query.go`, `reach_server.go` |
| 4 | Smaller grid and smaller edge index, 372 MB together (180 MB and 192 MB; not started) | 2 | B | `graph.go`, `dijkstra.go` |
| 5 | Chain tables only where the drive graph uses them (#2140, open, green; 247 MB) | 2 | B | `reach_overlay.go`, `reach_isochrone.go`, `reach_snapshot.go` and others in #2140 |
| 6 | Snapshot version 3: no dead nodes, spatial node order, blur by coordinates, labels translated; version 2 still loads (about 295 MB; not started) | 1, 4, 5 | B | `reach_snapshot.go`, `reach_overlay.go`, `reach_labels.go`, `reach_server.go` |
| 7 | Edges packed into 4 bytes (277 MB; not started) | 1, 6 | B | `graph.go`, `dijkstra.go`, `reach_snapshot.go` |
| 8 | Phase 4: chain interiors next to each other, fallback search removed, dev and CI boot with the engine first (about 390 MB; not started) | 7 | B | `reach_overlay.go`, `reach_isochrone.go`, `graph.go`, `main.go`, `docker-compose.yml`, `.circleci` |

Resident memory on db2's settings: measured about 2,500 MB after task 2 and about 2,270 MB with
tasks 2 and 5 together. The plan's later estimates (about 2,060 MB after task 6, 1,780 MB after
task 7, 1,400 MB after task 8) were built on 2,960 MB after task 2 and are not re-derived. They
are likely a little high, since the measured start is lower. Task 4 is not measured. On db3 the
saving in resident memory is about twice the saving in live heap.

What can be built next with nobody there: task 4, stacked on the #2138 branch, tested against the
UK artifacts kept on the dev machine. What waits:

- Merge order: #2138, then #2140 (both add a `FreeOSMemory` call; only one should exist after
  the merge, and #2140 leaves resident memory about 200 MB above master without #2138). #2137
  and #2139 can merge in any order.
- Task 6 needs tasks 1, 4 and 5 merged or stacked, a sample of stored label rows, and a deploy
  by Edward, including the `REACH_DIR_PREV` rolling migration.
- Tasks 7 and 8 follow task 6.

## Acceptance

Per PR, checked locally:

- Each PR states heap in use and resident memory from `/debug/memsummary` after a boot on the
  full UK graph, before and after. The saving is near the figure in this file, or the PR says
  why not.
- Every PR shows, on the full UK map, the same answers as master for 800 or more requests
  across the reach, isochrone, catchment, fairness and blur endpoints. Blurred locations are the
  same too, except for the one move in task 6.
- No request is slower than two master runs differ, at the median and the 99th percentile.
  Boot time is no slower beyond that spread.
- A map built with the old snapshot still loads while the version 3 one is new.
- Task 6 is accepted only when the production label sample reads the same under version 3 as
  under version 2.
- The old and new drive-snappable sets match on the Bristol fixture and on a graph made of
  many small fragments.

After deploy, not a gate for any PR:

- Edward takes the db3 busy-hour heap profile and `/debug/memsummary` again and compares it with
  the baseline. The live heap should be near 1.2 to 1.3 GB once all tasks have shipped.

## Review burden

- PRs: 8, of which 4 are open and green (#2137 to #2140) and 4 are not started. Tasks 6, 7 and 8
  carry the risk.
- Each UI PR carries: none. No screen changes, so `PR_NO_SCREENSHOT=1` with that reason.
- Each migration PR carries: none in the database schema. Task 6's PR carries the deploy
  steps: the order of artifacts and API, the label rewrite and how to roll it back.
- Docs page(s) to add or update, with `covers:`: `docs/developers/reference/spatial-servers.md`
  in every PR that touches a file it covers (`graph.go`, `dijkstra.go`, `reach_overlay.go`,
  `reach_query.go`, `reach_server.go` and more), and `iznik-routing-go/README.md` for the
  format change.

## Out of scope

- The approaches under "Decisions settled" that did not hold up.
- A new partition. The current one is kept and translated.
- `iznik-spatial-go`, the separate search server.
- Moving the router off the database nodes.

## Related plans

- None. The 2026-11-03 analysis behind this is not in the repo, and neither is its raw heap
  profile.
