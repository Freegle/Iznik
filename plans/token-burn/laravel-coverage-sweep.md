# Candidate: tests for the Laravel code that has none, each shown to fail

Status: draft
Last reviewed: 2026-12-09

## Goal

The Laravel files with the lowest coverage (scheduled commands, services, mail classes, two models
and one controller) get tests, so that each file on a fixed sweep list ends above 80% of its lines
or has a written reason. Every new test is shown to fail when the line it covers is broken, and
the PR records how. Code that calls a paid model is tested with a fake client and never calls the
real one. No command is deleted. It is for whoever changes the scheduled jobs next: they get a
failing test instead of hearing about the fault from members.

## Why it qualifies

- Token-heavy because: 62 files (44 commands and 18 other files) each need fixtures, a test and a
  break-it check, and the break-it check is a separate filtered run per file, on a suite that
  needs a database.
- Unattended because: no task needs Edward, production or an outside party once the open
  questions are answered. The break-it step needs database-backed runs on the second machine or
  in CI, and the live Coveralls figures are an outside service.
- Worth it because: a person changing a scheduled job gets a failing test instead of hearing from
  members. Nothing changes for members on merge, so this is the weakest of the three tests. Line
  coverage alone can be bought with tests that assert nothing; the break-it check is what makes
  the work worth its price, so it is not optional.

## What exists today

Counts below were made on 2026-12-09 from master and from Coveralls.

- `.circleci/orb/freegle-tests.yml` (step "Run Laravel tests and upload coverage", about line
  2036 to 2150): the Laravel suite runs through the status API. The coverage file is
  `/tmp/laravel-coverage.xml` in the batch container, in Clover format. `php-coveralls` uploads
  it with `COVERALLS_REPO_TOKEN`. The upload is skipped on a known Coveralls outage. The
  `upload-coverage` command (about line 2300) can make a missing report a failure.
- `iznik-batch/phpunit.xml`: three suites (Unit, Feature, Integration). `source` includes `app`
  and excludes the generated TrashNothing client. `failOnRisky` is on and the default time limit
  is 30 seconds. Coverage is measured with pcov (`pcov.directory` is `app`).
- `README.md` line 1: a Coveralls badge for `Freegle/Iznik`. No `.coveralls.yml` and no codecov
  file exists on master (searched at the top level).
- Coveralls is public for this repository. Confirmed 2026-12-09 by reading, without logging in,
  the master build 83575519 (commit `ff95850`, 2026-12-09) at
  `https://coveralls.io/builds/83575519/source_files.json?page=N&per_page=100`. It gives 2,052
  files in 3 pages. Each has relevant, covered and missed line counts and a percentage. A builder
  reads per-file figures the same way. `.claude/rules/tests-and-ci.md` names the
  `coveralls.io/jobs/<id>/source_files.json` form for comparing two jobs. "Relevant lines" below
  means the Coveralls count of lines that can be covered, which is lower than the file length.
- Figures from that build for `iznik-batch/app` (880 files, 72,505 relevant lines, 81.9%):
  Console 311 files, 17,902 lines, 68.3%; Services 302 files, 45,254 lines, 87.3%; Mail 80 files,
  80.4%; Models 74 files, 75.7%.
- The sweep list: files under `app` with under 50% coverage and at least 30 relevant lines. There
  are 62 (44 under Console, 10 Services, 5 Mail, 2 Models, 1 Http). Together they hold 7,188
  lines and 6,135 are missed. 133 files are under 50% at any size; the 71 smaller ones are not on
  the list.
- Commands: `find iznik-batch/app/Console/Commands -name '*.php'` gives 302 files. Two are
  helpers, not commands: `Authority/ReportColumnFilter.php` and
  `Google/AbstractGoogleCheckCommand.php`.
- A command counts as untested when no file under `iznik-batch/tests` contains its class name
  (word match) or its `$signature` name (fixed-string match, taken after joining lines). 64 have
  no match, 2026-12-09. The match errs both ways: a test could name a class and assert nothing.
  A signature match on one line fails on multi-line signatures, so `Mail/SendAdminCommand.php` and `Mail/ChaseAdminCommand.php` can look untested; they have `tests/Feature/Mail/SendAdminCommandTest.php` and `ChaseAdminCommandTest.php`. The 64 may therefore include those two, and the builder reads line totals for the untested commands from Coveralls when the first PR starts.
- Of the 64, 20 appear in `iznik-batch/routes/console.php` on an uncommented line (matched by
  signature text) and 44 do not (2 have no parseable signature). Not scheduled does not mean
  dead: some run by hand.
- Large files with no test naming them, by relevant lines (Coveralls): `Eee/EeeScoreModelsCommand.php`
  (278 relevant lines, 508 in the file, 0.7% covered); `FixMisroutedBouncesCommand.php` (154
  relevant, 0%); `Eee/EeeCompareModelsCommand.php` and `Mail/ValidateMailParsingCommand.php` (127
  relevant each, 1.6% and 2.4%). The list was not recounted with the two admin commands removed.
- The most missed lines on the list are in files that do have tests: `Services/EeeVisionService.php`
  (675 missed, 19.7%), `Console/Commands/Mail/TestMailCommand.php` (623, 28.7%),
  `Services/EeeClassificationService.php` (398, 12.1%), `Models/Group.php` (270, 22.0%),
  `Services/GitSummaryService.php` (224, 41.4%).
- `iznik-batch/tests/Unit/Services/EeeVisionServiceTest.php`: 255 lines, 17 tests, already uses
  `Http::fake`. `app/Services/EeeVisionService.php` has callers for gemini, openai, claude,
  together and ollama (header comment, lines 12 to 20). The paid-model code is therefore reachable
  with a fake HTTP layer. The keys are read with `config('freegle.eee.*_api_key')`.
- Seven commands under `Console/Commands/Eee/` contain a model call by a text search (a match on
  claude, an API host or `Http::`): classify-item-types, compare-models, feature-experiment,
  judge-experiment, retry-completeness, score-vs-human, sync-classifications.
- `iznik-batch/tests/Feature/Console/TestMailCommandTest.php` (lines 55 to 70): mocks
  `MjmlCompilerService` because the pool holds one slot, so the compiled-mail paths may be untested; this is likely but not confirmed. A builder must decide per file whether to cover the rest or write the reason.
- `app/Services/Concierge/ConciergeEngine.php` (131 relevant lines, 273 in the file, 0%), `Extractor.php` and `Drafter.php`:
  no test under `iznik-batch/tests` names the Concierge by class. The class comment says the
  engine is pure logic with no I/O, so it is the cheapest large file on the list.
- Backfill and repair commands under `Console/Commands` (name contains Backfill, Fix, Recover or
  Replay): 25 files by `find iznik-batch/app/Console/Commands -name '*.php' | grep -iE
  'Backfill|Fix|Recover|Replay'`. Examples: `Eee/EeeBackfillCommand.php`, `FixMisroutedBouncesCommand.php`
  (its comment says it repairs a routing fault of a past date), `Mail/RecoverMissedWelcomeMailsCommand.php`.
  Whether any has run on production is unknown from the repository.
- Precedent: merged #1962 covered 20 untested API client classes in one spec file, with a
  before and after figure and a table of tests by function and file line. It did not show tests
  failing, which is the part this candidate adds.
- No mutation tool is in `iznik-batch/composer.json` (searched for mutation and infection).

## Decisions settled

- **Coverage is never skipped or made optional.** `CLAUDE.md` says so; a failed upload is fixed
  at its cause.
- **Each new test is shown to fail.** Edward, 2026-12-07: "prove each new test can fail". The
  method is by hand: break the covered line, run the one filtered test, see it fail, restore. The
  PR table records the line broken and the failing test name. No mutation tool is added; that is
  a separate idea.
- **Paid models are never called.** The test replaces the HTTP layer (`Http::fake`, with the
  merge trap in `.claude/rules/laravel-batch-traps.md`: build the second response inside the first
  closure) or the client object. A test that needs a real key is a failed test.
- **Behaviour is not changed.** If a test shows a real fault, the fix goes in its own PR with a
  "Needs a decision" entry, as Edward ruled on 2026-11-28 ("You shouldn't be making fixes without
  tests") and 2026-11-12 ("a finding with no failing test is unfinished work").
- **Database-backed runs go on the second machine or in CI.** Edward, 2026-11-29. Runs are
  filtered to the touched tests (2026-12-07); CI runs the whole suite.

## Open questions for Edward

- Is 80% of lines per file, on the 62-file list, the bar, with a written reason allowed for code
  that needs ssh or a network host? Recommended: yes, because it lifts Console from 68.3% to about
  84.8% for about 2,953 lines, and 85% adds only 207 more for far more effort. The 62 comes from
  a cut-off of under 50% covered and at least 30 relevant lines, which is also a scope choice.
- Test the backfill and repair commands, or skip them until you say keep? Recommended: test and
  keep, with the PR listing each (name, last commit date from `git log`, scheduled or not),
  because nobody can tell from the repository whether they have run, and deleting is hard to undo.
- Four PRs by area, each capped at about 15 files? Recommended: yes, because you read each as a
  unit. `Models/Group.php` alone has 270 missed lines and `IncomingMailController` is the only
  Http file, so the four will be uneven. If a test finds a real fault halfway, the recommended
  handling is to stop that file, note it in the PR, and put the fix in its own PR.

## External prerequisites

- [x] The second machine ("the test server") for database-backed filtered runs, per Edward
  2026-11-29, or CI: if it is off, the builder uses CI and does not wait.
- [x] Coveralls read access for per-file figures: public, confirmed 2026-12-09.
- [x] No API keys needed, by the decision above.

## Tasks

A scratchpad clone cannot run database-backed Laravel tests. Those run on the second machine or in
CI. Pure-logic tests (the Concierge engine, parsers, mail classes that need no database) can run
in a clone. Each PR starts by reading the Coveralls list again, because the list moves.

| # | Task | Depends on | Parallel track | Touches |
|---|------|-----------|----------------|---------|
| 1 | EEE: the `eee:*` commands and EEE services on the sweep list, with fake model clients | - | A | iznik-batch |
| 2 | Mail commands and bounce repair: TestMail, SendAdmin, ChaseAdmin, FixMisroutedBounces, Recover, Replay, Validate, spool and the Mail classes | - | B | iznik-batch |
| 3 | Ripple, user, donation, bulk-offer, community-news, Concierge and other scheduled commands | - | C | iznik-batch |
| 4 | Models and services: Group, ChatMessage, GitSummary, Gmail, IncomingArchive, CommunityNews image, IncomingMailController | - | D | iznik-batch |

Each PR holds only tests. A production change needed to reach a file goes in its own small PR
with the test that needs it. Each PR covers about 15 files; the four will be uneven, and a fifth PR is allowed if the list does not fit.

## Acceptance

- Every file on the sweep list is at or above 80% of its lines on the Coveralls figure after the
  PR's CI run, or has a written reason in the PR table (for example, needs a live ssh host). If
  Coveralls is down, the builder reports the per-file figure from the local filtered pcov run and
  says so.
- Each PR shows per file: tests added, tests broken by hand, tests that failed. The full log of
  each broken line, failing test and restored pass is a PR comment. The reviewer samples five
  rows per PR.
- No test calls a paid model or reads a key; a reviewer can search the diff for the key names
  and a real host.
- Each PR holds only tests. Any production change, including one that only makes a file
  reachable, is in its own small PR. Any fix for a fault is in a separate PR with a "Needs a
  decision" entry.
- Each PR shows a before and after per-file table from Coveralls, and the PR that adds backfill
  tests lists those commands for keep or delete.
- The full Laravel suite is green in CI and the coverage upload still runs.

## Review burden

- PRs: 4, each about 15 files at most. Each carries the per-file before and after table and the
  short break-it summary (log in a PR comment). The PRs that hold backfill commands (2 and 3, and
  1 for the EEE backfills) carry the keep-or-delete list, if the second open question is answered
  yes.
- Each UI PR carries: not applicable, no UI.
- Each migration PR carries: not applicable, no migration.
- Docs page(s) to add or update, with `covers:`: none expected. If a test helper is added, one
  line in `docs/developers/testing.md`.

## Out of scope

- Mutation testing tools. A separate idea.
- Go, frontend and Playwright coverage.
- Deleting any command. Raising the coverage figure of `IncomingMailService` and the other large
  files that are already above 80%.

## Related plans

- `plans/token-burn/deep-code-review.md` - linked. Round 2 touches batch code; check open
  PRs #2131 to #2136 for the same files before starting a PR here.
