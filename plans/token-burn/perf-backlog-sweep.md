# Candidate: clear the performance backlog, each fix proved by a count

Status: draft
Last reviewed: 2026-12-29

## Goal

The 14 rows listed under "What exists today" are fixed, each pinned by a test that counts the cost
without production. Rows left out are named under the exclusions section. A test counts the
statements a request makes, the rows a query examines on a seeded test database (EXPLAIN), how
often a client polls, or how many times a scheduled job works when there is nothing to do. Each
test fails before its fix. It is for the volunteers and members who wait on the busiest database
node, and for the money spent on its headroom. It ends in four PRs.

## Why it qualifies

- Token-heavy because: 14 backlog rows (counted from the kept list below) across Laravel jobs, Go
  handlers, the spatial server, the Nuxt chat store and one migration, each needing a failing test,
  a fix and a counting harness; mostly one-file fixes, so about two weeks of coding and debugging
  (weak on size: the rows are small).
- Unattended because: every test runs on a dev stack or the test server; the only step that needs
  a person with production access is the re-measurement after the merge (weak: the claim that it
  got faster can only be shown there).
- Worth it because: members and volunteers wait less on the busiest node and the db2 headroom
  costs less, for example the chat list poll (D6) was 10.1% of db3 statement time, the digest
  ticks (D8) 28.1% of db2 threads for 3.4 hours, and the held-replies scan (D12) 3.0% of db2
  threads (backlog, 2026-10-03; old figures, see the next section).

## Measured on production, 29 December 2026

Edward gave the night of 28 to 29 December to this. The shares are of the main database (db3), 15 to 29
December: 736 hours in the statement report, and 79 more in prepared statements, which that report leaves out.
Read them with `events_statements_summary_global_by_event_name` (`statement/com/Execute`) and, by table, with
`table_io_waits_summary_by_table`. The routing and spatial services use prepared statements for everything.

| What | Hours | PR |
|---|---|---|
| "My communities" lists and unseen count started from every live post in the country | about 100 | #2199 |
| ChitChat feed read the whole table to find one pinned alert | 75 | #2200 |
| Chat list read every message of every chat to show the last one (D6, server side) | 63 | #2203 |
| Expected replies looked up every one ever expected of the member (part of D7) | 23 | #2204 |
| Posts that reach an area: the index lacked a column | 22 | #2207 |
| National volunteering list had no index to use (D15) | 18 | #2201 |
| Search index sent 31,000 ids every two minutes (D3) | 7 | #2202 |
| Routing server read each post's stored travel times again every minute | unknown, prepared | #2205 |
| Spatial service read 16,819 stored grids in London for 29 that count | none, but most of a processor | #2206 |

Open after this:

- **The second database (db2) is nearly all batch work, and the statement report misses it.** The batch uses
  prepared statements for everything. From 19 to 30 December they took 2,071 hours there, against 12.5 in the
  report, and MySQL used 5.6 processors on average. In half a minute of samples on 30 December at 04:45, two
  statements were 92% of what was running: `messages_groups` joined to `messages` for one community, by arrival.
- **Pages left open and unused (D6).** Over four minutes of the evening of 28 December, 261 of 624 open pages
  made only their regular calls. Those were 48% of the requests from pages and 39% of all the API's time, three
  quarters of it the count of unseen posts. The logs cannot tell a hidden tab from one that somebody is reading.
- **The unseen count is remembered for 30 seconds and asked for every 60**, so a page's own next call never
  finds it. Remembering it for 90 would halve the work, and a new post would show in the count up to a minute later.
- The author's distance check in the nearby count is 15% quicker if it first looks for the setting's name in the
  text: 47 to 40 ms, median of 36 runs each. That is about 1% of db3.
- An index on `users_related (notified, user1, user2)` would save about 40% of the related-members counts, which
  take 15 hours.

Tried, and not worth doing:

- Keeping each member's summary in memory (D7): only 16% of requests are for a member asked for in the last
  minute, and 33% in the last five (11,867 requests in 20 minutes).
- Filtering a member's own posts before working out their outcomes: 330 rows read and not 341.
- Starting the volunteers' unread chat count from the last message they saw: no difference. It had looked ten
  times quicker, because the old query ran first and left the data in memory. When comparing two queries on
  production, swap which goes first.

## What exists today

Row count: D1 to D17 and H1 to H14 in the backlog tables, 30 rows, H7 absent. Line numbers are
from master at 1b8abd8e32. In `iznik-server-go/user/userInfo.go`, `grep -c wg.Add` gives 8 and
`grep -cE 'db\.(Table|Raw|Exec)'` gives 11.

- `plans/2026-09-29-perf-backlog.md` - the 30 rows with their shares. The shares were measured on
  2026-10-03 over a 24-hour watch. They are old: the Browse window has grown from 31 to 90 days
  since (#2111, `iznik-batch/config/freegle.php`), so browse and spatial load are higher, and
  the October fixes moved other shares. Treat every "before" figure as a guide, not a baseline.
- `analysis/2026-10-02-perf-watch/` holds only its README. The watch scripts it describes are not
  in the repository, and the README says the data files must not be committed.
- Kept (14 rows, plus one piece of D17 raised as a question), code opened and still as described:
  - D8 `iznik-batch/routes/console.php:974-994` (8 daily shards, `everyMinute()`, comment calls a
    post-send tick "a cheap no-op"); `UnifiedDigestService.php:3921` stamps `lastsent` only when
    posts were sent, so a member with nothing to send is eligible again each tick. The scan
    `streamDailyOverdueFirst` is at line 2103.
  - H3 (shards polling for nothing) is the same code as D8.
  - D14 `iznik-batch/app/Services/Ripple/ExpandService.php:777`
    `retractCopiesOrphanedByOriginRemoval` runs unscoped every run unless `--msgid` is given.
  - D13 `iznik-batch/app/Services/MicrovolunteeringNotifyService.php:277` one member scan per
    group, cached only within a run.
  - H1 `iznik-batch/routes/console.php:149` and `app/Console/Commands/Chat/NotifyUser2UserCommand.php`
    (loop at line 97, `sleep(1)` at line 126): `getUnmailedMessages` in
    `app/Services/ChatNotificationService.php:140` re-selects every candidate each second.
  - D12 `ChatNotificationService.php:159` selects released holds by `status` and `releasedat`.
    `rippling_held_replies` has single-column indexes on msgid, chatid and status (migration
    `2026_06_16_000003_create_rippling_held_replies_table.php`, lines 40-42), none on
    `releasedat`. The table is about 24,000 rows (backlog, 2026-10-03), so the PR says whether the
    index is worth a migration.
  - D10 `iznik-spatial-go/server.go:290-300`: every instance rebuilds at 03:00 UTC with no offset;
    `routes/console.php` has four `dailyAt('03:00')` jobs (lines 473, 1512, 1563, 1771).
    `server.go` has no instance identity, so a per-instance setting is needed.
  - D6 `iznik-nuxt3/stores/chat.js:689-712` polls the full chat list every 30 s with no
    `document.hidden` check; the moderator poll at line 165 already asks a count first.
    `tests/unit/stores/chat.spec.js:1210` has the poll tests to extend.
  - D7 `iznik-server-go/user/userInfo.go:49` `GetUserInfo` runs 8 goroutines and 11 statements per
    user (counts above); `newsfeed/newsfeed.go:886` calls it once per feed item.
  - D15 `iznik-server-go/volunteering/volunteering.go:130-136` the national list runs a
    `SELECT DISTINCT` with three LEFT JOINs (volunteering_groups, volunteering_dates, users) on
    every call. A second DISTINCT list is at lines 205-208.
  - D2 `iznik-server-go/group/group.go:557-580` three aggregates (the `logs` count scans the
    most) on every support group-list load, with no cache. `dashboard/cache.go` holds a TTL
    cache with single-flight for the moderator dashboard that it could reuse.
  - D3 `iznik-server-go/embedding/store.go:185-203` `fetchGroupIDs`, called with every open
    message id at the refresh (line 299) and with new ids at line 118.
  - D9 `iznik-batch/app/Console/Commands/Browse/BackfillBrowseMaxDistanceCommand.php:626` one
    `Http::get` per rounded location per night; the memo lives only inside one run.
  - H12 `iznik-batch/app/Services/PostcodeRemapService.php:91-152` one KNN call per postcode.
  - D17 (one piece, not kept, see questions) `app/Services/PurgeService.php:733-740`:
    `messages_likes.timestamp` is unindexed; the code reads distinct old ids and deletes by
    `(msgid, type)` on purpose, to avoid gap locks on the cluster.
- Dropped, because the code has moved on: D1 (feedback count now an indexed column,
  `2026_10_09_000001_add_messages_outcomes_feedback_index.php`); both "decisions needed first"
  (jobs index `2026_10_08_000002_add_jobs_visible_cpc_index.php`; purge watermark in
  `PurgeService.php`); H2 (`iznik-batch/docker/php-cli-opcache.ini` exists); H13 (queue workers
  now sleep during the backup window: `app/Providers/AppServiceProvider.php:152-165`); D11
  (`dashboard/dashboard.go:628` forces the index and `dashboard/cache.go` caches and
  single-flights it); D5 (the located newsfeed arm already has the 365-day bound,
  `newsfeed.go:433`, so the backlog's premise is wrong; a tighter bound changes what members see).
- D16: the named `EXISTS(messages_outcomes)` now sits in the My Posts select
  (`message/message.go:1613`), not a spatial list. The call the row described was not found.
  Dropped.

## Decisions settled

- **A test pins each cost without production.** Reason: Edward, 2026-11-12, "a finding with no
  failing test is unfinished work"; 2026-11-29: failing test commit first, fix commit second.
- **Safe fixes and behaviour changes are separate PRs.** Reason: Edward, 2026-11-28, split fixes
  into a simple, safe PR and a PR for fixes that change behaviour. Each behaviour PR lists its
  changes under "Needs a decision" in the body and is not merged into a safe PR.
- **The first fix for D8 is to stop re-scanning, not to add an index.** Reason: the backlog's own
  note says to fix D8 before sizing an index, and the `users (deleted, lastaccess)` index was
  dropped in October (`dfaebe40eb`).
- **D8 uses a per-run watermark.** Reason: it also covers a member who becomes due after the main
  pass; the same members are mailed either way, so a member sees no change.
- **The D2 cache reuses `dashboard/cache.go`, with a TTL of 10 minutes.** Reason: support sees
  31-day counts that are at most 10 minutes old, which does not matter for a 31-day figure; the
  file already holds the TTL and single-flight shape. It still goes under "Needs a decision".
- **Schema changes carry raw production SQL, short lock wait.** Reason: standing rule for
  migration PRs.
- **Database-backed runs go on the test server; run only touched tests.** Reason: Edward,
  2026-11-29 and 2026-12-07.
- **Each PR states the October figure it rests on and that it was not rechecked on production.**
  Reason: the 2026-11-12 ruling says to check a diagnosis against live data, and a builder cannot;
  the shares are from 2026-10-03.

## Open questions for Edward

- Skip a member or postcode whose routing and area inputs have not changed since the last night
  (D9, H12)? Recommended: yes, keyed on a stored stamp (a new table with an `id`, per
  `.claude/rules/conventions.md`), because each night repeats about 156,000 and 1,990,000 calls
  for about 1,000 changes and none (backlog, 2026-10-03). Where the data version lives: unknown,
  the builder finds it first.
- Skip the chat list poll while the tab is hidden (D6)? Recommended: yes, and fetch once on
  return, because the moderator poll already works this way (`chat.js:165`). Unread badges in a
  background tab then update on return, not every 30 s.
- Add an index on `messages_likes(timestamp)` (D17)? Recommended: no, keep the read-then-delete
  design, because the code already avoids the scan and an index build on a large table of unknown
  row count is costly on the cluster and hard to undo.
- Is a fresh production measurement of the kept rows wanted before the build, to pick the rows
  worth the CI time? Recommended: yes, one read-only pass by a person with production access.

## External prerequisites

- [x] A dev stack and the test server for database-backed tests (CLAUDE.md, 2026-11-29 ruling).
- [ ] After the build, a person with production access measures the kept rows again. The October
  watch scripts are not in the repository, so that person first rebuilds the measurement. Not a
  task for the build.

## Tasks

| # | Task | Depends on | Parallel track | Touches |
|---|------|-----------|----------------|---------|
| 1 | Safe, Laravel: D8 with H3, D14, D13, H1, D12 index (raw SQL). A second run with nothing new makes no scan | - | A | iznik-batch, docs |
| 2 | Safe, Go: D7 newsfeed user info batched, D15, D3 chunked lookup, D10 spatial start offset per instance (set by the deploy) | - | B | iznik-server-go, iznik-spatial-go, docs |
| 3 | Behaviour: D6 hidden-tab poll skip, D2 cached counts, each under "Needs a decision" | answers to question 2 | C | iznik-nuxt3, iznik-server-go |
| 4 | Behaviour: D9 and H12 stamps | answer to question 1 | D | iznik-batch |

## Acceptance

- Each kept row has a test that fails on master and passes after, named in the PR by row number.
- Each PR states the October figure it rests on and that it was not rechecked on production; the
  post-merge measurement is how the gain is shown.
- Task 1: with nothing to send, a second daily-digest tick runs no member scan; chat mailers do
  not re-select messages they already decided in the same run. EXPLAIN on the seeded test
  database names the new index for the D12 query (the PR says a small table can mislead the
  optimiser, and whether the index is worth a migration).
- Task 2: a feed of 30 items by 10 users makes a fixed number of user-info statements, not 11 per
  item; the national volunteering list returns the same ids as before; no two spatial instances
  start a rebuild in the same minute.
- Task 3: with the tab hidden the chat store makes zero list calls and fetches once on return; two
  group-list loads run the aggregates once.
- Task 4: a second run with unchanged inputs makes no routing or KNN calls.
- A docs page is updated in the same PR as each behaviour change it covers.

## Review burden

- PRs: 4. Tasks 1 and 2 are safe and return the same results; tasks 3 and 4 change behaviour and
  carry a "Needs a decision" list. Task 1 needs a careful read (one migration).
- The migration PR carries raw production SQL in the description, with a short lock wait.
- Task 2 Deploy section: each spatial instance gets a start offset from a setting; the deploy sets
  it per instance.
- Docs to update (confirm each `covers:` list; where behaviour does not change, bump
  `last_reviewed:`): task 1 `docs/developers/reference/daily-digest.md`,
  `chat-email-notifications.md`, `deployment-switches.md` (covers `routes/console.php`) and
  `docs/members/rippling-out.md` (covers `ExpandService.php`); task 2 `spatial-servers.md` and
  `message-items.md` (covers `embedding/store.go`).
- After the build, a person with production access measures the kept rows again. The October watch
  scripts are not in the repository (`analysis/2026-10-02-perf-watch/` holds only its README), so
  that person first rebuilds the measurement, and compares knowing the Browse window is now 90
  days.

## Out of scope

- Making db2 an active weighted server, and dropping the 2.3 million daily email tracking image
  rows: both need Edward's decision (backlog, "Worth a design look").
- Rows that only a different design fixes: the rest of the hot reads belong to
  `plans/token-burn/active-snapshot-read-model.md`.
- D6 server side (the `ROW_NUMBER` derived table, a count endpoint, the moderator room list in
  `iznik-server-go/chat/chatroom.go`): not done here because it rewrites the busiest read and
  overlaps the snapshot plan above; only the client poll is changed.
- Not opened or not testable by counting: D4 (the backlog says profile first), the rest of D17,
  H4, H5, H6 (connection reuse is not countable in a test), H8 (needs the sidecar's model checked
  against the node model: unknown), H9, H10, H11, H14, and batch priority on db3.

## Related plans

- `plans/2026-09-29-perf-backlog.md` - absorbed: the source of every row. The build marks each
  fixed row done there.
- `plans/token-burn/active-snapshot-read-model.md` - linked (overlap on D6 and D7; this candidate
  is the cheaper in-place step and does not preclude it).
