# Candidate: a command log in front of the database

Status: draft
Last reviewed: 2026-12-09

## Goal

The member site keeps accepting replies and most member actions while the database cluster is
stalled or down, by writing every deferrable modification to an append-only command log on the
front-door boxes and applying it to the database when it is back. Reads come from live data or
last-good files. The design is in `plans/2026-08-21-frontend-availability-architecture.md`
(merged in #1391); this candidate builds its Phases 0 and 2a to 3.

## Why it qualifies

- Token-heavy because: the plan sizes Phases 2a to 3 at 12 to 17.5 person-weeks (the sum of its
  section 7: 1 to 1.5, 3 to 4, 6 to 9 and 2 to 3). The work spans Go middleware, a projector, four
  composite endpoints, client keys through the Nuxt retry stack, a key-map table, object-storage
  mirroring and read-side snapshot files. Nearly all of it is code and proof, not decision.
- Unattended because: every task is built and proved on a dev stack, so the build needs
  nobody. Running the log in production needs Phase 1 (a production network change that Edward
  does by hand) and a fsync measurement on real Krystal VMs. Both are external prerequisites for
  switch-on, not for the build. This test is weaker than it looks: the build is unattended, the
  switch-on is not.
- Worth it because: the plan (2026-08-21) measured about 9 minutes a day of database flow-control
  stalls; this was not re-measured on 2026-12-09. The plan lists hangs, 75-second sends, blank
  pages and lost typed messages as today's result. After this, members keep reading and their
  replies are not lost. It costs about £50 to £70 a month and delays the PostgreSQL programme by
  the weeks it takes (see the open questions).

## What exists today

- Not built: a search of PR titles and a grep of `iznik-server-go`, `iznik-nuxt3/api` and
  `iznik-nuxt3/layouts` on master 1b8abd8e32 (2026-12-09) found no `command_id`, no idempotency
  key, no `/health` route and no command log. No answer from Edward to the questions below
  appears in what he typed since 2026-11-05.
- The plan: sections 2 (what breaks, with file references), 5 (the 133 modification handlers
  classified A deferrable, B needs a synchronous answer, C must apply synchronously), 6 (the
  architecture and 6a dependent sequences), 7 (roadmap and sizes), 8 (what is deliberately not
  done), 10 (spikes). That is the design record; this file does not repeat it.
- `iznik-server-go/database/pingDB.go` (line 65) still calls `os.Exit(1)` when the reconnect
  fails (the last change to it, 42dda92632, fixed a race only). Context deadlines reaching GORM:
  unknown, taken from the plan, section 2, item 3; a grep finds `WithContext` in only a few files.
- `iznik-nuxt3/api/BaseAPI.js` has no idempotency key (a case-insensitive grep for "idempot" finds
  nothing); `iznik-nuxt3/layouts/default.vue` (line 63) still awaits `bootSession()` before
  rendering content.
- Chat's write path (`iznik-server-go/chat/chatmessage.go`, `CreateChatMessage` at line 666; the
  insert and follow-on writes were not recounted) has one hard-synchronous insert and about eight
  best-effort follow-on writes, which is why the plan proves the log on chat first.
- Phase 1, the Katapult TCP load balancer in front of two HAProxy boxes
  (`plans/2026-07-12-katapult-lb-vs-haproxy.md`, Option C), is a production network change and is
  not built. The two HAProxy boxes are the log's ingest pair, so Phase 1 is a prerequisite for
  running the log in production, not for building and proving it on dev stacks.
- `plans/token-burn/active-snapshot-read-model.md` shares this candidate's projector and says the
  two are decided together. Its design reads the database's binary log; this file's Phase 3
  writes snapshot files from the application projector. Both cannot build the read side.
- The plan (section 5) says Laravel writes `chat_messages` from at least five sites, so the log
  records API-originated commands only.

## Decisions settled

Settled by Edward in #1391 (merged 2026-08-22), which records the three constraints he set:
read-only degraded mode is useless because people read in order to reply; a browser-side queue is
not durability because members close the tab; and the shape wanted is event-source-like, ending
in simple files, generic across all modification operations. Also settled by the plan's section 8
unless another section is named:

- **Log-ahead on every request, not an outage-only queue.** A failure path that only runs in
  failures rots.
- **Files with framing and fsync on the ingest pair, mirrored to object storage; not NATS now.**
  The triggers for swapping the transport are written down in the plan.
- **Idempotency lives in the database** (client-minted UUID per logical action, unique column),
  proven first with no log at all (plan section 6 and Phase 2a in section 7).
- **Composites first for dependent flows, client-assigned keys only where the calls are genuinely
  decoupled**, with the key-map table written by both the synchronous handler and the projector
  (plan section 6a, not section 8).
- **Class B and C handlers stay synchronous.** Login, registration, moderation actions, account
  deletion, payment webhooks (plan section 5).
- **The log is a buffer, not an archive** (plan section 6, GDPR paragraph).
- **Segments are kept 7 days after the projector checkpoint passes them.** A builder's choice:
  it only has to exceed the longest projector stall plus mirror lag, and it changes nothing for
  members. Make it a setting.
- **The dev-stack fsync and two-box dedupe test gates the log writer (task 4).** A builder's
  choice: a builder with no Krystal access must not stall. The real-VM fsync measurement is a
  prerequisite for switch-on.
- **No pure-async projection, no browser outbox as the durability story, no managed database
  move.**

## Open questions for Edward

- Is a running cost of about £50 to £70 a month acceptable, and may this run alongside the
  PostgreSQL port (#2053, open; it replaced the closed #2050)? Recommended: yes to both,
  because the log gives the port a shadow-apply harness and the cost is under the cost of one bad
  outage; if the port must not be delayed, run this on dev stacks only.
- Does Phase 1 (the load balancer and second HAProxy) happen before or after the window?
  Recommended: before, as it is a production change you do by hand and the ingest pair needs to
  exist; if not, the window still builds and proves everything on dev stacks and the switch-on
  waits.
- Does Phase 3 (task 8) stay here or move to the active snapshot candidate? Recommended: it moves
  there, because that candidate already covers last-good read files and only one read side should
  exist. If it moves, task 8 is dropped from this file.

## External prerequisites

- [ ] Phase 1's two HAProxy boxes and the Katapult TCP load balancer, if the log is to run in
  production during the window. Owner: Edward. Needed for switch-on, not for the build.
- [ ] An object-storage bucket for segment mirrors (the images migration account). Owner: Edward.
- [ ] A fsync and two-box dedupe measurement on real Krystal VMs, using the task 3 test. Owner:
  Edward. Needed before switch-on.

## Tasks

One PR each. Spikes 1 and 3 are proved on a dev stack in task 3; 2 in task 2; 4 and 5 in task 4;
6 in task 1; 7 in task 7.

| # | Task | Depends on | Parallel track | Touches |
|---|------|-----------|----------------|---------|
| 1 | Phase 0: no process exit on database loss, a `/health` route that tells slow from down, request deadlines, bounded frontend boot hang; spike 6 as its test. Fixes a live outage amplifier on its own | - | E | iznik-server-go, iznik-nuxt3 |
| 2 | Phase 2a: client-stable UUID per logical send through the retry stack; unique `command_id` on `chat_messages`; `CreateChatMessage` idempotent on replay; spike 2 as its test | - | A | iznik-nuxt3, iznik-server-go, migration |
| 3 | Dev-stack tests of fsync durability and two-box dedupe, with a script that repeats them on a real VM | - | B | scripts, docs |
| 4 | Phase 2b: envelope, framing, fsync writer, rotation, mirroring, mirror-lag alert; minimal projector on chat; Galera-aware catch-up throttle (spike 4); simulated-freeze test | 2, 3 | A | iznik-server-go, iznik-batch |
| 5 | Phase 2c part 1: the four composite endpoints (open-chat-and-send, full create for events, volunteering, noticeboards) and their frontend callers | 2 | C | iznik-server-go, iznik-nuxt3 |
| 6 | Phase 2c part 2a: the clean-CRUD class A handlers wrapped by route annotation; parked-command list | 4 | A | iznik-server-go |
| 7 | Phase 2c part 2b: dispatcher handlers wrapped at sub-action level; client-assigned keys and the key-map table for the decoupled chains; cascade policy (spike 7) | 5, 6 | A | iznik-server-go, iznik-nuxt3, migration |
| 8 | Phase 3: browse and message JSON snapshots to object storage, invalidation and staleness rules, last-good serving in the frontend | - | D | iznik-server-go, iznik-nuxt3, nginx config |
| 9 | Docs: the ops runbook for the log (what to watch, how to drain, how to replay) and the switches | 4, 7, 8 | B | docs |

Tasks 1, 5 and 8 can land independently of the log. Each PR updates the developer reference page it
covers in the same PR.

## Acceptance

- With the database stopped on a dev stack, a chat reply shows as sent within 2 seconds. After the
  process restarts and the database returns, the message is in the database once, within 30
  seconds, and the recipient sees one copy.
- A retry of the same send, including one that lands on the second ingest box, does not double-apply.
- During a simulated flow-control freeze the projector slows and does not deepen the freeze.
- The four composite flows work with the database down and resolve correctly after.
- A rejected head (spam-held post) auto-rejects its dependents with the same reason and the member
  sees today's copy.
- Browse and a message page render from last-good files with the API down, marked stale.
- For each of these on a dev stack: one API node stopped, database frozen for a minute, database
  stopped, schema change in progress, the member sees a sent message or a stale-marked page and
  never a blank page or a hang over 10 seconds. The plan's section 9 rows for the load balancer
  VM dying and an ingest box losing its disk need Phase 1 and are checked after switch-on.

## Review burden

- PRs: 9, in dependency order. Tasks 1, 5 and 8 can land independently of the log.
- Each UI PR carries: screenshots or a walkthrough video of the degraded states
- Each PR that changes behaviour carries the dev-stack freeze demonstration for its scenario.
- Each migration PR carries: raw production SQL in the description (`command_id` on `chat_messages`, the key-map table, both INSTANT where possible)
- Docs page(s) to add or update, with `covers:`: a new developer reference page for the command
  log, the ops runbook, and `docs/developers/architecture.md`

## Out of scope

- Phase 4, the database engine (Postgres and Patroni), its own programme.
- Phase 1's production network change, done by hand.
- Stage C, the fully rebuildable projection.
- Writes made by the batch (mail replies, ripple auto-replies, prompts). The log covers
  API-originated commands only (plan section 5).

## Related plans

- `plans/2026-08-21-frontend-availability-architecture.md` - linked: the design; keep it, this file points at it.
- `plans/2026-07-12-katapult-lb-vs-haproxy.md` - linked: Phase 1, prerequisite for switch-on.
- `plans/database-migration-evaluation-2026-07.md` - linked: Phase 4; the log gives it a shadow-apply harness.
- `plans/token-burn/active-snapshot-read-model.md` - linked: shares the projector and the Phase 3 read side.
