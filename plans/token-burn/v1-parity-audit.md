# Candidate: what V1 did that V2 does not, found from git history and proved by tests

Status: draft
Last reviewed: 2026-12-09

## Goal

A ledger, one row per behaviour, of what the retired V1 PHP system (the API, the include classes,
the cron scripts and the incoming-mail scripts) did, read from git history. Each row is marked: V2
matches, V2 changed it on purpose, V2 lacks it, or the feature is retired. Each behaviour V2 lacks
gets a test that fails on master. Where V2's own docs or code say the behaviour was meant to
survive, a small fix follows. Where a fix would change what members or volunteers see, it goes on
a "Needs a decision" list with the check a person runs against live data. Retired features are
listed and nothing is rebuilt. It is for members, moderators and mail recipients who lost
something in the move without anyone noticing. It is also for maintainers, who now find these one
report at a time.

## Why it qualifies

- Token-heavy because: V1 at its last commit is 59 API files, 82 include classes, 116 PHP cron
  scripts and 6 incoming-mail files (about 263 files) to read, trace into Go and Laravel, and
  prove one test at a time; nearly all of it is reading and test writing.
- Unattended because: V1 is read with `git show` and its own code is the oracle, so the build
  needs no production access and no person. Weak point: a gap that would change behaviour cannot
  be called a bug without live data (Edward, 2026-11-12), so those are listed with a check and
  built after Edward answers, not in this window.
- Worth it because: the one earlier audit (`iznik-batch/docs/cron-mail-migration-parity.md`, #592)
  found 2 gaps in 4 scripts, one of which stopped group contact mail, so unaudited crons may hide
  more. Honest limit: the rate for the other 112 cron scripts is unknown, and a test only proves
  what the auditor thought to look for.

## What exists today

Counted with `git ls-tree -r --name-only c14a7125bf^ iznik-server`, filtered by path and `.php`
ending.

- Commit `c14a7125bf` (2026-07-09, "Remove the iznik-server (V1 PHP) directory and its adjuncts")
  deleted 1166 files and changed 2 (`git show --name-status c14a7125bf`). Four earlier, smaller
  deletion commits are listed by `git log --diff-filter=D -- iznik-server` (`8f64fe2ce4`,
  `a2db6fb125`, `0a4a69a751`, `99da4f29e6`) and were not opened. Read V1 at the parent,
  `c14a7125bf^`.
- V1 API: 59 files in `iznik-server/http/api/` (`message.php`, `chatrooms.php`, `session.php`,
  `memberships.php`, `donations.php` and so on).
- V1 include classes: 82 PHP files under `iznik-server/include/`. By folder: `misc` 21, `user` 15, `mail` 7, `message` 6, `group` 6, `session` 5, `integrations` 5, `config` 3, `chat` 2, `ai` 2, `spam` 1, `noticeboard` 1, and 8 files directly in `include/`.
- V1 cron: 122 files in `iznik-server/scripts/cron/`, of which 116 are `.php`. The other 6 are
  `doogal`, `locations_pgsql`, `maildefer`, `pflogsumm`, `sa_train` and one `.sh`.
- V1 also has `iznik-server/scripts/incoming/` (6 files: `bounce`, `bounce.php`, `bouncepf.php`,
  `eximscript`, `incoming.php`, `incomingerr.php`), 19 PHP files under `iznik-server/http/`
  outside `api` (for example Facebook and tracking pages), and 94 files under
  `iznik-server/mailtemplates/` (all file types). Incoming mail routing and the web pages are
  where side effects can hide. None of them is in the counts above.
- Other V1 scripts (`fix` 216, `cli` 151, `migrate` 28: 395 files) are one-off or manual tools.
- V2 Laravel: 302 PHP files under `iznik-batch/app/Console/Commands/`, run from
  `iznik-batch/routes/console.php`. V2 Go: 88 top-level directories under `iznik-server-go/`
  (`ls -d iznik-server-go/*/`) and 317 files in `iznik-server-go/test/` (`find -type f`).
- `iznik-batch/docs/cron-mail-migration-parity.md` (113 lines, PR #592): the only parity audit
  found. It covers four crons (`alerts.php`, `user_exhort.php`, `chat_chaseup_expected.php`,
  `newsfeed_digest.php`), one table per script, each V1 operation marked Match, Changed, Fixed or
  Deferred. It lists the side effects of each script, for example the `alerts_tracking` rows and
  the open-tracking pixel. It found two gaps: alerts ignored `groupid`, and the group contact mail
  was missing. It is the format to extend. Searching `docs/` and `iznik-batch/docs/` for "parity"
  found no other audit of V1.
- `.claude/skills/migration-parity-audit/SKILL.md` (194 lines): line-by-line comparison, one
  endpoint at a time, tracing side effects. `.claude/skills/ast-behavior-audit/SKILL.md` (270
  lines): extractor, coverage checker and gap analyser for migrations of 50+ endpoints, with PHP
  examples. Neither skill left a report in `docs/` or `plans/` (searched with grep for
  "parity"). Whether either was run elsewhere: unknown.
- `plans/token-burn/deep-code-review.md`: reads running V2 code for faults with a failing test
  each, but without V1 as the reference. This plan asks "what was lost", that one asks "what is
  wrong".
- `docs/developers/reference/external-services.md` line 93: "Yahoo sign-in: Not used." One
  confirmed retired item. `docs/developers/reference/trashnothing.md` line 1495 says V1's TN
  logic is retired and where it went.
- V1 integrations (`include/integrations/`: `FreebieAlerts`, `LoveJunk`, `ReachVolunteering`,
  `RepairCafeWales`, `RestartProject`). V2 has services for `ReachVolunteering` and
  `RepairCafeWales` (`iznik-batch/app/Services/`) and code mentioning LoveJunk and
  FreebieAlerts; `RestartProject` has `RestartProjectService.php` and `SyncRestartProjectCommand.php` in `iznik-batch`. Whether each is matched or retired:
  unknown.
- Four V1 cron scripts (`spiralling_analysis`, `spiralling_curve_analysis`,
  `spiralling_response_time_analysis`, `spiralling_transport_categorise`) and six in
  `scripts/cli` share the name `spiralling_`. No file in `iznik-batch`, `iznik-server-go`, `docs`
  or `plans` mentions them. By name they are analysis tools. The retired list names them for
  Edward.

Edward, 2026-06-09: "v1 is no longer in use and we've migrated to v2, but when we did that we
introduced lots of bugs where you cut corners, so v1 is a useful source of reference about
intended function." On 2026-07-09 he asked for it to be deleted "as though that code had never
existed so you don't get confused about it in future." So V1 is read from history to learn what
was intended, and never cited as what the system does now.

## Decisions settled

- **V1 is read only from git history, at `c14a7125bf^`; ledger rows cite file and line there.**
  Edward, 2026-07-09, above. The directory is gone from the tree.
- **A row that says what V2 does now is answered from V2 code, not from V1.** Edward, 2026-07-09,
  above: V1 is not cited as what the system does now.
- **A finding without a failing test is not reported as finished.** Edward, 2026-11-12: "a finding
  with no failing test is unfinished work."
- **A gap that would change behaviour is not fixed in the safe PR.** Edward, 2026-11-28, split
  fixes into a safe PR and a behaviour PR, and 2026-11-12 asked for a diagnosis to be checked
  against live data first. So each safe PR carries a "Needs a decision" list in its body, with
  the live check for each gap.
- **Behaviour fixes are built after Edward answers the list, as ordinary work, not in this
  window.** They need a live-data check and his decision first (2026-11-12, 2026-11-28).
- **Tests go first, as their own commit, then the fix.** Edward, 2026-11-29. Database-backed runs
  go to the second machine. 2026-12-07: run only touched tests with a filter and prove each can
  fail; CI runs the rest.
- **"Changed on purpose" is a ledger entry only, with no code change.** Reason: V1 had faults
  too, and `.claude/rules/conventions.md` holds the settled product rules.
- **"Retired" is a ledger label only.** The build marks a feature retired only when V2 docs or
  code say so (`external-services.md` line 93 for Yahoo). Every other missing feature is marked
  "V2 lacks it" and goes on the "Needs a decision" list. Nothing waits on Edward. Reason: the
  audit cannot make a product call from code alone.

## Open questions for Edward

- Are incoming mail routing, the non-API web pages and the mail templates in the ledger?
  Recommended: yes for incoming mail (`scripts/incoming`) and the web pages, because side effects
  hide there; no for templates, because a template is copy, not behaviour.
- Where does the ledger live, and what does it cover? Recommended: one page in
  `docs/developers/reference/`, with `covers:` limited to the Laravel commands and Go packages
  that have a row marked "V2 lacks it", because covering everything fails the docs freshness
  check on almost any V2 change. Folding `iznik-batch/docs/cron-mail-migration-parity.md` into it
  is the builder's choice, only if its four tables stay unchanged.
- What size of fix is allowed without Edward? Recommended: only a missing side effect, filter or
  log row inside a V2 file that already does the job. A missing command or route goes on the
  "Needs a decision" list, because it is new behaviour and hard to undo.

## External prerequisites

- [x] V1 source: in git history of the repo (`c14a7125bf^`). No access needed.
- [x] Skills: `.claude/skills/migration-parity-audit` and `.claude/skills/ast-behavior-audit`.
- [ ] Second machine for database-backed test runs (Edward, 2026-11-29). Edward confirms it is
  free when the window starts.

## Tasks

One PR each. Task 1 is the ledger page only: every V1 behaviour listed from the counts in this
file, with the V2 home or none. No code.

| # | Task | Depends on | Parallel track | Touches |
|---|------|-----------|----------------|---------|
| 1 | Ledger page listing every V1 API file, include class, cron script and incoming-mail script, each row marked; retired list for Edward | - | A | docs |
| 2 | Cron and mail group: failing tests and safe fixes (missing side effects, wrong filters, log rows), with the Needs a decision list | 1 | A | iznik-batch |
| 3 | Chat, messages, users and memberships: failing tests and safe fixes, with the Needs a decision list | 1 | B | iznik-server-go, iznik-batch |
| 4 | Groups, moderation, donations and the rest: failing tests and safe fixes, with the Needs a decision list | 1 | C | iznik-server-go, iznik-batch |

Crons go first (track A) because 116 of the scripts are where V1 side effects hid, and the four
already audited show the pattern. Fixes that change behaviour wait for Edward's answers and are
not tasks here: each PR lists them under Needs a decision.

## Acceptance

- The ledger lists every V1 file counted in this plan, so a reviewer can run the two git commands
  and compare totals.
- Every "V2 lacks it" row has a test that fails on master and passes after its fix, or sits on the
  Needs a decision list with the live check written out. No row is left as "probably".
- Every fix traces to a line in V2's docs or code showing the behaviour was meant to exist; the
  PR says which.
- A reviewer picks 10 rows marked Match, reads the V1 file and line and the V2 file and line, and
  agrees with the mark in at least 9. This is the weak point: the audit can only miss a
  behaviour it did not extract.
- The retired list names each feature and says why it is retired, and nothing on it is rebuilt.

## Review burden

- PRs: 4. Task 1 is the ledger only (no code). Tasks 2, 3 and 4 each add failing tests beside
  safe fixes for one group. The ledger is the biggest read, as it is a table of several hundred
  rows.
- Each PR with a fix: the commit with the failing test first, then the fix (Edward, 2026-11-29).
- Each safe-fix PR carries: a "Needs a decision" list in its body, with the live check for each
  gap. A person runs each check after the build.
- No UI change and no migration unless a fix needs one, in which case it carries the raw
  production SQL.
- Docs page to add: the ledger, in `docs/developers/reference/`, with `covers:` as the open
  question above settles.

## Out of scope

- Rebuilding any retired feature or any V1 integration with no V2 successor.
- V1's one-off tools (`scripts/fix`, `cli`, `migrate`: 395 files, counted with `git ls-tree`),
  unless a cron or an API file calls one.
- Fixing a behaviour gap on the strength of V1 alone. V1 is the reference for intent, not
  permission.
- Reviewing V2 for faults V1 never had; that is `deep-code-review.md`.
- The behaviour fixes themselves, which are built after Edward answers the "Needs a decision"
  lists.

## Related plans

- `plans/token-burn/deep-code-review.md` - linked (same method, different oracle).
