# Candidate: an active snapshot served instead of the big tables

Status: draft
Last reviewed: 2026-12-09

## Goal

The part of Freegle that members look at, the active set, is kept as a snapshot. It is updated from
a feed of database changes as writes happen and is served directly, so the hot reads (browse,
newsfeed, chat lists, a member's own state) do not touch the big tables. The database stays the
system of record and the place writes go. Edward asked on 2026-10-28 for a broader active
snapshot, updated from changes and served, in place of reads on the large tables (his original
words are not kept in the repository). Task 1 first answers the performance question: how much of
the busiest database node's statement time these reads cost once the browse window is 90 days,
and how much of that a snapshot would remove. If the avoidable share is small, the work is only
worth doing as the read side of the availability work.

## Why it qualifies

- Token-heavy because: it is a feed, a projector and three switched read paths across Go, batch and the frontend, each with a shadow comparison against the database answer.
- Unattended because: only task 1 runs without Edward; tasks 2 to 6 run unattended after he gives a go and confirms the binlog, and the recorded production day, the production watch and the go decision each need him once (a weak test).
- Worth it because: members keep browse, newsfeed and chat lists when the database stalls, and up to 37.1% of db3 statement time (newsfeed, browse, chat list, enrichment; measured 2026-10-02) may go.

## What exists today

- Nothing is built. A search of the Go, PHP and compose files at master 1b8abd8e32 finds no binlog reader, projector, Valkey service or snapshot store. Redis is the only such service (`docker-compose.yml`, service `redis`).
- `plans/2026-09-29-perf-backlog.md` lines 32 and 33: the measured shares of db3 statement time over 24 hours on 2026-10-02/03: newsfeed 10.7%, browse spatial 10.3%, chat list poll 10.1%, per-user enrichment 6.0%, email open tracking 40.7%. The four reads sum to 37.1% (counted by adding the four figures). The queries are in rows D5 to D7 (lines 73 to 75) and the browse spatial bullet (line 107).
- `analysis/2026-10-02-perf-watch/README.md` holds the watch method and log only. The hourly digests are not in the repository (where they are kept is unknown), so task 1 starts from the backlog figures.
- Browse reads a denormalised table, `messages_spatial` (used in `iznik-server-go/message/markseen.go` and others), which is a hand-built read model for one query.
- The browse window is now 90 days, not 31 (#2111; `iznik-batch/config/freegle.php` line 932 onward, growing one day a day from `BROWSE_WINDOW_GROW_FROM`, default 2026-12-09). The PR body says the index grows from about 52,000 rows to 107,000. The 10.3% browse share was measured at 31 days, so it needs measuring again once the window has grown.
- The chat list is still polled every 30 seconds from the client (`iznik-nuxt3/stores/chat.js` line 712, `pollForChatUpdates`).
- `plans/2026-08-21-frontend-availability-architecture.md` section 6 (read side paragraph on line 88) and Phase 3 (line 108): browse and message-page JSON projected to files and served as last-good copies, with Valkey where files are too slow. Phase 4 (line 110) names LISTEN/NOTIFY and SSE for chat delivery after the database change. Not shipped. Its Stage C (line 119), the fully rebuildable projection, is deferred because Laravel writes the same tables directly, so an application-level event stream would miss half the writes.
- Go and Laravel both write `chat_messages`, `messages`, `memberships` and `users`. A feed taken from the database itself sees every writer; a feed from the application does not.
- `plans/token-burn/command-log-availability.md` is also a draft (reviewed 2026-12-09). Its task 8 (line 125) plans the same Phase 3 browse and message files as task 3 here, so one of the two must drop it (question 4).
- Unknown (not answered in the repository): whether the Galera cluster's binary log is available in row format with GTIDs to an external reader, and at what lag.

## Decisions settled

- **The snapshot is rebuildable from scratch at any time.** This is design intent, not a measured fact. A snapshot that cannot be rebuilt is a second database, and rebuild is the fix for every projector bug and every schema change.
- **Shadow before switch.** Each endpoint moved is served from the database and the snapshot side by side and the differences are logged before the snapshot answers. This follows Edward's 2026-11-12 ruling: "a finding with no failing test is unfinished work" and check against live data.
- **Measure first, with a go or no-go.** Task 1 produces the number; no later task starts until Edward has seen it.

## Open questions for Edward

- Which reads go first? Recommended: browse, newsfeed and chat-list polling, in that order, because they are the three 10% shares and all three tolerate seconds of lag.
- What staleness is acceptable? Recommended: five seconds as the target, thirty acceptable, with the lag on the status dashboard. A member's own just-made change is always shown at once, never read late.
- What is the go threshold for task 1? Recommended: an avoidable share of at least a fifth of db3 statement time, or the availability case on its own.
- Which candidate owns the browse and message files? Recommended: this one, and remove task 8 from `command-log-availability.md`, because the two candidates share the feed and the projector and a second plan for the same work is waste.
- Is the feed the database binary log or a change table? Recommended: the binary log if Edward confirms the cluster allows it, because it sees every writer with no change at any write site; otherwise a change table, and the plan says so.
- May a binlog reader run against production Galera? Recommended: only against a node Edward names, read-only and throttled, after the feed has passed on a dev stack, because disturbing flow control on the cluster is hard to undo.
- Is a new Valkey instance on the docker host, plus object storage for the files, approved, and who runs the always-on service? Recommended: yes if task 1 gives a go, because the availability plan already names both; Edward owns the spend.
- Is chat push (SSE) in this build? Recommended: yes for the web, the app later, because polling is the chat list's whole cost and an app release takes days to weeks.
- Does the client-held member slice go to the app first or the web first? Recommended: the app, because it opens cold most often and gains most from showing what it has.
- Does the snapshot also serve ModTools reads? Recommended: not at first, because moderator views need freshness and are a smaller load.
- When does the shadow comparison count as passed? Recommended: seven days with every difference listed and explained, because "zero differences" is a policy choice and may be too strict for writes that land during the comparison.

## External prerequisites

- [ ] Confirmation that the production cluster can expose a row-format binary log with GTIDs to a reader, and the lag measured. Owner: Edward, read-only on a node. If it cannot, the feed is a change table. Not in hand.
- [ ] A fresh production measurement of the browse share at the 90-day window: Edward reruns the performance watch described in `analysis/2026-10-02-perf-watch/README.md`. Not in hand.
- [ ] Object storage for the file side. Owner: Edward; depends on the images object-storage migration (state not checked here). Not in hand.
- [ ] A Valkey instance on the docker host. Owner: Edward. Not in hand.

## Tasks

| # | Task | Depends on | Parallel track | Touches |
|---|------|-----------|----------------|---------|
| 1 | Measure from the backlog figures and a rerun watch, and prototype the feed from a change table on a dev stack, recorded for tests; a go or no-go report | - | A | scripts, new Go service, docs |
| 2 | Feed from the database change log, and the snapshot store and projector: rebuildable from empty, with an active-set definition | 1 (go) | A | new Go service, iznik-batch, `docker-compose.yml` |
| 3 | Browse from the snapshot: per-area files, shadow comparison, switch | 2 | B | iznik-server-go, nginx |
| 4 | Newsfeed and chat lists from the snapshot, own changes visible at once, chat push, shadow comparison, switch | 2 | C | iznik-server-go, iznik-nuxt3 |
| 5 | Backtest of a recorded production day, rebuild command, lag alert, dashboard panel, runbook, developer reference | 3, 4 | A | tests, docs, status-nuxt |
| 6 | Client-held member slice for chat list and own state, behind a switch | 4, 5 | D | iznik-nuxt3, app |

Task 1 is ordinary measurement work first: it is a candidate only once Edward supplies the fresh
browse number, and until then it reports that share as an estimate and says so. The feed prototype
needs no production binlog. Task 2 against a production binlog waits on the prerequisite above.
Task 6 is a separate gated PR and starts only after the server snapshot has proved itself.

## Acceptance

Per PR, in plain words:

- Task 1: the report gives, for the first three endpoints, the statement time they would stop issuing, the share from active-set members, the expected snapshot size, the per-member slice size (median and 99th percentile) and the saving in cores, and ends in a go or no-go against the agreed threshold.
- Task 2: the snapshot rebuilds from an empty store on a dev stack, and the projector keeps within the staleness budget under a recorded day of changes.
- Tasks 3 and 4: a recorded day diffs to a stated count of differences, each listed and explained. With the database read disabled for these endpoints on a dev stack, browse and chat lists still answer. A member's own post, reply or read mark appears in their next read. With push on, a chat client issues no list poll between changes. A member absent for a year gets their chat list within today's response time, and a burst of returning members falls back to database reads, not failures.
- Task 5: the backtest of the recorded day passes, and the runbook rebuilds the snapshot from the command.
- Task 6: reopening the app after a day makes one delta request and shows the chat list first; two devices on one account agree.

Rollout, after the PRs and not part of them: the shadow comparison passes on production (question 11), then database statement time for the moved queries is watched falling to zero on the production watch and matches task 1's estimate within a quarter.

## Review burden

- PRs: 6
- Each UI PR carries: screenshots or a walkthrough video where the frontend changes (own changes visible at once, push)
- Each migration PR carries: raw production SQL in the description (expected: none; the snapshot is outside the database)
- The feed PR carries a Deploy section naming any cluster setting the binlog reader needs (log format, GTID), and the compose change for any new service.
- Docs page(s) to add or update, with `covers:`: a new developer reference page for the feed and projector, an ops runbook under `docs/ops`, `architecture.md`

## Out of scope

- Moving writes; the database stays the system of record.
- ModTools reads, search, and anything needing a synchronous database answer.
- Replacing `messages_spatial` in the first release; it is folded in once browse is served from the snapshot.
- Email open tracking (40.7% of db3 statement time): it is lock wait on writes, which a read snapshot does not touch.

## Related plans

- `plans/token-burn/command-log-availability.md` - linked; the write side, shares the projector, and its task 8 overlaps task 3 here.
- `plans/2026-08-21-frontend-availability-architecture.md` section 6 and Phase 3 - linked; the files design this adopts.
- `plans/2026-09-29-perf-backlog.md` - linked; the measurements that pick the first endpoints.
