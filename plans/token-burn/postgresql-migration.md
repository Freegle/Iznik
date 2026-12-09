# Candidate: make the code run on PostgreSQL as well as MySQL

Status: running (#2053 holds the build; open, conflicts with master)
Last reviewed: 2026-12-09

## Goal

Every test suite passes on PostgreSQL 18 with PostGIS and on Percona MySQL from the same code, in
CI, on every PR. The schema, the stored functions, the test fixtures, the two spatial sidecars
and the data-migration tooling all exist for both engines. Production stays on MySQL throughout.

What this hands Edward is the engine decision made cheap. A cutover to PostgreSQL becomes an ops
job (cluster, replication, a write-freeze window) and not a code programme. Staying on Percona
costs nothing, because every change is behaviour-neutral on MySQL.

This is the code half of `plans/database-migration-evaluation-2026-07.md`. That evaluation
recommended PostgreSQL 18 with PostGIS on Patroni and estimated 37 to 43 person-weeks, most of
it the port. The ops half (Patroni, etcd, pgBackRest, CDC dual run, cutover) needs production and
is excluded here. The work builds a proof that the code can move. It does not move it.

15 of the 16 tasks in the earlier version of this plan are built in the open PR #2053 (its task list is in the PR body). What is left is to resolve its
conflicts, answer the open questions and, only if wanted, run the spatial benchmark and replace
the translator.

## Why it qualifies

- Token-heavy because: the evaluation put the raw-SQL port at 9 to 11 person-weeks for the
  mechanical sites plus 8 to 12 for the hard ones. That covers Go, Laravel, two sidecars, 702
  migration files and 6,025 raw SQL calls in the Go tests alone. This held while the port was
  unwritten. For what is left it is weak: the build is done in #2053, and the rest is conflict
  resolution, answers and an optional benchmark.
- Unattended because: not met for what is left. The open questions, the production `Email` enum
  change and the polygon extract all need Edward. The built part ran without him, in the dev
  stack and CI.
- Worth it because: schema changes stall writes cluster-wide on today's database. 37 of 117
  changes since December 2025 needed a hand-run runbook (evaluation, line 50). The 8.0 line is at or past end of life (the evaluation lists EOL exposure as a reason). The hosting saving is small (about £1,050 to £1,350 a year) and does not pay
  for the work, as the evaluation says (line 29). The argument is volunteers' and ops' time, not
  money.

This is now a PR hand-off more than a burn candidate. It stays in the folder until #2053 is
merged or closed.

## What exists today

- PR #2053 (`feat/pg-port`, open since 2026-11-13, about 100 commits, 657 files, +57,539 lines,
  merge state conflicting on 2026-12-09, `gh pr view`) holds the build. It absorbs closed #2050.
  Read from the PR body, not from master: none of it is on master. The PR's local runs: Laravel on
  PostgreSQL 10118 pass, 0 fail, 0 skipped (MySQL 10119); Go API on PostgreSQL 5547 pass, 0 fail,
  0 skipped (MySQL 5548); the routing suite last run at 270 pass.
- Built in #2053, not on master: the extractor, manifest and CI ratchet (1,240 sites, baseline
  629, from the PR body and not re-counted here); golden SQL and fixture result parity tests;
  a PostgreSQL 18 with PostGIS dev container; a schema converter and a PostgreSQL baseline;
  portable test fixtures; stored functions in PL/pgSQL; dual-engine CI; the Go translator at the
  connection and Laravel expression classes; routing and spatial sidecar changes; data-migration
  tooling rehearsed on fixtures; a new page `docs/developers/reference/database-engines.md`,
  which does not exist on master.
- Not built: the spatial benchmark (needs the extract). Runbook skeletons for ops were not read.
  The repository layer and the per-package ORM waves were replaced by the translator.
- `plans/database-migration-evaluation-2026-07.md` - the full evaluation: options scored,
  PostgreSQL 18 + PostGIS + Patroni recommended, a raw-SQL-to-ORM process (section 7), an
  eight-phase plan (section 11) and the risks (section 12). Its 37 of 117 figure is at line 50.
- `plans/2026-08-21-frontend-availability-architecture.md` - calls the PostgreSQL move "the
  committed Postgres plan" and makes it Phase 4.
- `plans/token-burn/command-log-availability.md` - lists the database engine as its own
  programme. This file is that programme's code half.
- `iznik-server-go/database/database.go` - GORM on `gorm.io/driver/mysql`, a failover dialector
  (`failover.go`) and `gorm.io/plugin/dbresolver` routing reads to a replica by sniffing the SQL.
  The evaluation flags an unresolved upstream issue for dbresolver on a Postgres dialector
  (go-gorm/gorm#5010).
- `iznik-batch/config/database.php` - Laravel `mysql` connection with a read/write host split,
  `sticky => false`, `strict => FALSE`. A `pgsql` stanza exists at line 140 and is unused on
  master. #2053 uses it.
- `docker-compose.yml:98` - on master the `postgres` service is still image
  `postgis/postgis:13-3.1`, in the `database` profile. #2053 moves it to PostgreSQL 18 with
  PostGIS. That change is not on master.
- `iznik-batch/database/migrations/` - 702 files on master 2026-12-09 (`ls | wc -l`), of which 135
  are `*_migration.sql` hand-run twins for production (`docs/developers/reference/coding-standards.md:45`
  makes those manual by design). 143 files contain `enum(` (`grep -il`, 249 occurrences) and 97
  use `DB::statement` (`grep -l`), both counted 2026-12-09.
  `2026_02_20_000002_create_stored_functions.php` holds four MySQL functions: GetMaxDimension,
  GetMaxDimensionT, haversine, damlevlim. Spatial columns are MySQL GEOMETRY with SPATIAL
  indexes. Every one is labelled SRID 3857 but stores WGS84 degrees (evaluation section 3,
  `iznik-batch/config/freegle.php:794`, `iznik-server-go/utils/utils.go:139`).
- `tools/orm-migration/` on master holds only the older `services/laravel` manifest files. The
  extractor, manifest and ratchet are on the #2053 branch only.
- Raw SQL surface, counted on master 2026-10-30 and not re-counted (production code, no tests or
  vendor): Go `.Raw(` or `.Exec(` 90 calls, with GORM chains carrying raw fragments the larger
  share (backticks in 81 files, `ST_` functions in 27, JSON_EXTRACT in 22, ON DUPLICATE KEY or
  upsert in 14). Laravel: 267 raw-query calls across 190 files, 54 files with `ST_`. The July
  count of about 1,677 Go sites used a wider definition. `grep -rn keep-raw iznik-batch
  --include=*.php` gives 172 lines on 2026-12-09, against 157 annotations counted on 2026-10-30.
  The extractor in #2053 is what settles the number.
- `iznik-server-go/test/` - 6,025 `.Raw(` or `.Exec(` calls of fixture SQL (`grep -rcE`,
  2026-12-09). In #2053 the Go suite runs on PostgreSQL through the connection translator.
- `scripts/test-fixtures.sql` and `test-fixtures-extra.sql` - a mysqldump that seeds the Laravel
  suite. `scripts/setup-test-database.sh` runs `php artisan migrate` and loads them with the
  percona container's mysql client. `iznik-batch/phpunit.xml:61` pins `DB_CONNECTION=mysql`.
- `iznik-routing-go` - uses `database/sql` directly: 83 Query/Exec call sites. `iznik-spatial-go`
  - the KNN sidecar on its own SQLite R-tree, rebuilt from MySQL by `dataset_*.go` loaders: about
  60 call sites (grep of Query, Exec and QueryRow, 2026-12-09). The evaluation keeps the sidecar
  and repoints only its loaders.
- `iznik-server-go/embedding/store.go` - vector search is in memory from BLOB columns, so it has
  no engine dependency beyond reading bytes.
- `.circleci/orb/freegle-tests.yml` - 11 lines mention mysql or percona on a case-sensitive
  `grep -c -E 'mysql|percona'`, 2026-12-09. The suites assume one engine.
- `docs/ops/reference/database-read-write-split.md`,
  `docs/ops/runbooks/database-node-restart-and-rejoin.md`,
  `docs/ops/reference/database-index-hygiene.md` - the MySQL ops pages that a PostgreSQL move
  would need twins of.
- Production: Percona XtraDB Cluster 8.0.45 per `plans/database-migration-evaluation-2026-07.md`
  line 42. Current version unknown.
- Unknown from master: whether dbresolver routes `WITH ... SELECT` and `INSERT ... RETURNING`
  correctly on pgx. The PR's spike result is not read here.

## Decisions settled

- **Translator at the connection, until the switch.** Edward, 2026-11-13: "translator ok until we
  switch". The Go API reaches PostgreSQL through a translator, and Laravel uses expression classes
  and helpers. A MySQL connection never goes through it. The manifest still holds raw and
  keep-raw entries as a result.
- **Keep the lenient MySQL behaviours on the PostgreSQL test databases.** Edward, 2026-11-13:
  "lenient". A column that must have a value gets a default, a string too long is cut, a small
  whole number can stand for true or false. Reason: tests written for MySQL then run unchanged.
- **`messages_history.source` allows `'Email'`.** Edward, 2026-11-13: "check vs php code". The
  old PHP wrote that value too, so it is added. MySQL stored an empty value for it. It is a
  production column change, with the SQL beside the migration (PR Deploy step 1).
- **Combine PRs where possible.** Edward, 2026-11-12. On 2026-11-13 he wrote "pr 2050 and 2053
  need combining", and #2053 absorbed #2050. Whether one PR of this size is reviewable is an open
  question below.
- **Production stays on MySQL for the whole window, and every PR is behaviour-neutral there.**
  Reason: shadow execution against live data and the yesterday replay need production and
  Edward. Parity tests on fixtures run in CI on both engines and are the proof this work gives.
- **The two spatial sidecars stay as they are.** Reason: iznik-spatial-go's SQLite R-tree is
  decoupled from the engine, so only its loaders change. iznik-routing-go changes driver only.
  Retiring either is a separate question (evaluation Phase 5).
- **Both engines run in CI for the duration.** Reason: it is the only way "passes on both" is a
  fact and not a claim. The CI cost is accepted in evaluation section 12.
- **Data tooling is built and rehearsed on fixtures only.** Reason: no production data is needed
  to test a copy tool, and the real run is an ops job.
- **Geometry is relabelled, not reprojected, and made valid.** Reason: the stored values are
  already degrees under a wrong SRID label (see the migrations line above), and PostGIS refuses
  invalid polygons that MySQL tolerates.
- **The work stops at green on both engines plus the copy tooling rehearsed on fixtures.** No
  Patroni cluster in the dev stack.

## Open questions for Edward

Recommended answer first.

- **Is PostgreSQL 18 with PostGIS the agreed target engine?** Recommended: confirm, because
  #2053 already builds on it, and the evaluation sizes the whole move at 37 to 43 person-weeks.
  If not, #2053 should not merge.
- **Merge #2053 as one PR (657 files, +57,539 lines), or split?** Recommended: one PR, after the
  six pre-merge items, because the groundwork and the conversion share one baseline and splitting
  would double CI runs on the single runner.
- **Keep the working choices that #2053 already runs on?** These are ENUM columns as text with a
  CHECK constraint, citext on case-insensitive columns with a length CHECK, JSON columns matched
  with PostgreSQL JSON predicates, no connection pooler, 200 connections per pool,
  `max_connections` 600 and a 50 second lock timeout (the lock timeout matches InnoDB). They are
  listed in the PR body. Recommended: keep, because #2053 already passes 10118 Laravel tests on
  them and a change would redo the baseline.
- **Tables with no primary key (16 on PostgreSQL): may the converter declare each table's
  non-null unique key as its primary key?** Recommended: yes, because each already has such a
  key, PostgreSQL tools and replication work best with a primary key, and the standing rule in
  `.claude/rules/conventions.md` is that every table gets an `id`. The 16 are
  `communityevents_groups`, `groups_facebook_shares`, `locations_grids_touches`,
  `locations_newareas`, `locations_spatial`, `messages_deadlines`, `messages_groups`,
  `messages_items`, `messages_likes`, `newsfeed_likes`, `newsfeed_reports`, `polls_users`,
  `users_banned`, `users_nearby`, `users_stories_likes`, `volunteering_groups`.
- **Tests that only make sense on one engine: pass with a stated reason on the other engine, or
  leave out of that engine's run?** Recommended: pass with a stated reason, because the PR then
  has no skipped test on either engine and a reader sees why.
- **May a polygon-only extract of `rippling_reach`, `groups.polygon` and `locations` be taken from
  the yesterday database for the spatial benchmark?** Recommended: yes, because posts and
  community boundaries are public and the extract carries no member data. Without it the
  benchmark runs on synthetic polygons and cannot answer the go/no-go question the evaluation set.
- **What should happen to the bad data rows (invalid enum values, zero dates, NUL characters) that the checks in #2053 find? (invalid enum values, zero
  dates, NUL characters)?** Recommended: clean them on MySQL first with a reviewed migration that
  carries its production SQL, because the PostgreSQL side refuses these values by design.

## External prerequisites

- [ ] Polygon-only extract from the yesterday database for the spatial benchmark (Edward, when
  the question above is answered; a few GB; stored on the build VM, never committed).
- [x] A PostgreSQL 18 with PostGIS image: in hand, #2053's CI runs on it.
- [ ] Merge conflicts in #2053 resolved against master, and its six pre-merge items (under
  Review burden) fixed or answered.
- [ ] Run the `Email` enum SQL on production (Edward, PR Deploy step 1).

## Tasks

One PR each. Dependencies by task number. `[parallel A]` marks tasks that can run at the same
time in separate worktrees; tasks sharing a letter touch the same area and run in sequence. The
built work is listed under What exists today.

| # | Task | Depends on | Parallel track | Touches |
|---|------|-----------|----------------|---------|
| 1 | Resolve #2053's conflicts against master and fix or answer its six pre-merge items (not a new PR: commits on #2053) | - | A | the #2053 branch |
| 2 | Spatial benchmark harness and report: KNN and containment on PostGIS against the MySQL equivalent, run on the extract | extract, 1 | B | tools/pg-migrate/ (on the #2053 branch) |
| 3 | Optional: replace the Go translator with real dialect code, only if Edward chooses PostgreSQL | 1, engine decision | C | iznik-server-go packages, iznik-batch services |

## Acceptance

What a reviewer checks to pass the work. Plain words.

- #2053 merges clean on master with the Laravel and Go suites green on both engines in CI.
- Production behaviour on MySQL is unchanged.
- The six pre-merge items are each fixed or answered in the PR.
- The benchmark report lists KNN and containment timings on both engines.

## Review burden

- PRs: 1, #2053 (+57,539 lines, 657 files). It carries the raw production SQL for the `Email`
  enum in its Deploy section, no screenshots, and the new page
  `docs/developers/reference/database-engines.md` with `covers:`. The benchmark is a second PR
  only if the extract is approved. Replacing the translator (task 3) would be further PRs, only
  if Edward chooses PostgreSQL.
- Six items the PR body says must be resolved before merge, all open on 2026-12-09: (1) the
  `cache` and `cache_locks` tables are missing from the PostgreSQL baseline; (2) 16 tables have no
  primary key (question above); (3) tests that belong to one engine (question above); (4) the
  routing suite still skips tests in short mode and when profiling data is absent; (5) the
  `user:demerge` `--backup-port` default of 3309 is wrong on PostgreSQL; (6) in
  `iznik-server-go/chat/chatroom.go`, `GetOrCreateUser2ModChat` ignores the error from its locking
  read, unreproduced and the same on master, so a fix belongs on master first.
- Each migration PR carries: raw production SQL in the description. Any cleanup of the audit's
  bad data rows would carry its own.
- Docs page(s) to add or update, with `covers:`: a new page `docs/developers/reference/database-engines.md`
  (created by #2053); `docs/developers/reference/coding-standards.md` (raw SQL and migration
  rules); `docs/ops/reference/database-read-write-split.md` (dbresolver on PostgreSQL).

## Out of scope

- Production cutover, CDC dual run, write-freeze window, and rollback (evaluation Phases 5 to 8).
- Patroni, etcd, vip-manager, pgbouncer and pgBackRest on live, and the restore drill.
- The PXC 8.4 bridge upgrade and the two-node-plus-garbd change: ops work on live.
- Shadow execution in production and the yesterday replay (harness layers 3 and 4).
- Retiring either spatial sidecar.
- The command log (its own candidate) and the active snapshot (its own candidate), both of
  which the evaluation notes would make the cutover safer.

## Related plans

- `plans/database-migration-evaluation-2026-07.md` - linked; the design and the process. This
  file is its Phases 0, 2, 3 and 4 and the tooling of Phase 5.
- `plans/2026-08-21-frontend-availability-architecture.md` - linked; Phase 4 there is this.
- `plans/token-burn/command-log-availability.md` - linked; names this as its own programme.
- `plans/token-burn/active-snapshot-read-model.md` - linked; a change feed from the database is
  engine-specific (binlog today, logical decoding after), so the two should not run in the same
  window without agreeing which engine the feed reads.
