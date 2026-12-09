# Candidate: repair the monitor so it needs less watching

Status: draft
Last reviewed: 2026-12-09

## Goal

The monitor (`monitor-fsm/`) is the loop that reads the volunteer forum and Sentry, opens fix PRs
and posts replies. When this is done, the monitor's known faults are fixed in stages. Each stage
is proved by replaying recorded laps through the old code and the new code and comparing what
each would have done. This candidate covers the first three stages, which need nothing from
outside: a replay harness with switches and caps, a locked dashboard, and a sensible gap between
laps. The remaining stages are listed under "Later, after the answers" and are not part of this
build. The aim is less watching by Edward. This candidate builds fixes. It does not run the
monitor unattended and nothing in it may assume that it does.

Edward, 2026-09-27: the monitor is not fit for unattended use and needs heavy oversight.
Edward, 2026-11-11: "What we're trying to establish is whether the process works in terms of
detecting, replying to and resolving problems." Two reviews of that day answer him: a code review
and an outcome audit from the forum. Neither is in the repository, because they describe
weaknesses. This file gives their counts and the names of the fixes only.

## Why it qualifies

- Token-heavy because: the fixes cut across the driver, the 5,000-line action file, the
  dashboard and the shell loop, and each needs a replay and tests.
- Unattended because: PRs 1 to 3 use only synthetic fixtures and the code in the repository, so
  they need nobody once the decisions are settled. The later stages need answers and accounts
  from Edward and are not part of this build.
- Worth it because: the review found 86% of 5,325 laps idle, which is about 161 wasted lap-hours,
  and found the monitor acting on Edward's own PRs; stopping the back-to-back laps removes most of
  that waste, and volunteers get fewer wrong or duplicate forum posts. Weak: the outcome audit's
  figures (recall 60%, 1 in 8 problems confirmed fixed) are about the monitor's reach, and only
  the later stages can raise them.

## What exists today

Counts were taken on master as of 2026-12-09. The last commit under `monitor-fsm/` is 6f95fecb30 of
2026-10-31, so nothing has changed there since the reviews. No fix has been built.

- `monitor-fsm/src/driver.ts` (965 lines) - the lap driver. Lines 96 and 113 list PRs with
  `--author @me` (fix 9 changes this).
- `monitor-fsm/src/actions/index.ts` (4,985 lines) - every action. Three places start a model
  process with `spawn(` (lines 639, 3168, 3430). The only stop for posting today is an
  environment variable read at start (lines 737 to 741); fix 2 replaces it.
- `monitor-fsm/workflow.json` (447 lines) - the state machine. Line 183 describes the gate that
  can reach `WRITE_COVERAGE`.
- `monitor-fsm/run-loop.sh` (164 lines) - the shell loop. `red_pr_numbers` (line 97) skips the
  sleep when a PR is red. Line 43 unsets `ANTHROPIC_API_KEY` on purpose, so it uses a login.
- `monitor-fsm/src/dashboard-server.ts` (648 lines) - the local dashboard. It lists PRs with
  `--author "@me"` (line 153). Its access rules are the subject of fix 3 (see Tasks).
- `monitor-fsm/src/db/schema.ts` - tables `discourse_bug`, `sentry_issue`, `pr`, `iteration`,
  `discourse_draft`, `reviewer_feedback`, `kv`, `topic_cursor`. Whether `sentry_issue` has rows in
  live use: unknown (needs the live database, not read here).
- `monitor-fsm/src/actions/index.ts:4658` - the router reads `ctx._action_check_sentry.issues`.
  The action `check_sentry` (line 2417) is not listed by any state in `workflow.json`, so nothing
  writes that key. The router tests (`actions.work_router.test.ts:166`) pass only because they
  hand-feed that shape.
- `monitor-fsm/src/__tests__/` - 48 test files (`ls *.test.ts | wc -l`). None named for the
  dashboard or the shell loop. No recorded-lap or forum fixtures exist in the tree (searched for
  "fixture"; only code that uses the word).
- `.circleci/orb/freegle-tests.yml:1831` - the `run-monitor-fsm-tests` job runs the unit tests with
  no containers. A replay that needs no database fits there.
- Review of 2026-11-11 (not in the repository; from a copy of `monitor.db` ending 2026-10-31, not
  re-checked): 82 faults confirmed, 8 refuted, 62 not verified. 5,325 laps, 86% idle. The review
  reports that 182 of 188 laps in its sample started within 60 seconds of the one before.
- Outcome audit of the same day (read from the forum, not re-checked): recall about 60%, a useful
  bot reply to about 57% of real problems, about 1 in 8 confirmed fixed. 11 real problems got no
  reply.

## Decisions settled

- **PRs are built in the order the Tasks table gives.** Reason: a guard exists before the action
  it guards (the kill switch comes before any widening of what the monitor may do).
- **New Sentry PR actions start in shadow, as the review sets (at least a week, rows and
  dashboard only). Edward widens them.** Reason: Edward, 2026-09-27, and the oversight stance
  above. The general rule for every other new action is an open question below.
- **Proof is replay.** Recorded laps and stored forum and Sentry pulls run through master's code
  and the new code, with the model stubbed to its recorded answers and `gh` faked. The PR shows
  what each would have done. Reason: Edward, 2026-11-12, "a finding with no failing test is
  unfinished work". Limit, said plainly: replay proves the code around the model, not a changed
  prompt, so prompt changes also wait for a shadow lap. PRs 1 to 3 replay synthetic laps only.
- **Safe fixes and behaviour changes are separate.** PR 1 ships the switches defaulting to
  today's behaviour. Anything that changes what the monitor posts goes in a "Needs a decision"
  list in the PR. Reason: Edward's standing instruction that safe fixes and behaviour changes are reviewed separately.
- **Test first, then the fix, in two commits; only touched tests run locally.** Reason: Edward,
  2026-11-29 and 2026-12-07.
- **Recorded data stays out of the repository.** Fixtures in the tree are synthetic or rewritten
  to roles. Reason: the repository is public and must hold no member details; forum text carries
  them.
- **A new table has an `id`.** Reason: `.claude/rules/conventions.md` ("Every table gets an
  `id`"). It applies to the later stage that rebuilds a table.
- **The geeks mailbox work stays a separate candidate.** Reason: it is its own product with its
  own untrusted input (`plans/token-burn/geeks-mailbox-fsm.md`).

## Open questions for Edward

- Should the dashboard keep its merge action? Recommended: no, because `CLAUDE.md` says only people merge and GitHub's own button does the same job. Until answered, PR 2 locks the dashboard.
- What daily caps? Recommended: start low (for example 5 forum posts, 2 PRs and 1 push per day
  per class, lap interval 30 minutes with a 2 minute floor), all as `kv` settings Edward can
  change without a release. Until answered, PR 1 ships the caps off and PR 3 ships the floor at
  2 minutes.
- Does it keep writing coverage tests when idle? Recommended: no. Remove that state, because CI
  has one runner, 22 PRs already wait for Edward, and 79 of the 129 PRs closed unmerged were
  closed by the monitor's own gate, not by Edward (review count). Only fix 1b waits on this.
- Shadow period for every new kind of action other than the Sentry path, and who widens it?
  Recommended: one week, and Edward.
- Which identity does it act under on GitHub and the forum? Recommended: a machine user for
  GitHub with a ruleset that refuses merges and pushes to master and production, and a separate
  forum bot account. Reason: a GitHub App needs a service to host, and a machine user needs none.
  Needed only for the later stages.
- How does it sign in to the model? Recommended: a metered API key with a daily token cap, because
  Anthropic's terms (read 2026-11-05) say services should use API keys, and `run-loop.sh` unsets
  the key today. Settle it before any always-on use. Needed only for the later stages.
- Where does the loop run? Recommended: an always-on host, not the dev machine, because the dev
  machine stops when no session is open. The status API and the helpers' modules exist only on the
  dev host today. Only for the later stages.
- Where do alerts go? Recommended: mail, plus a check from outside the host that reads a pushed
  heartbeat, because mail reaches a phone. Only for the later stages.

## External prerequisites

- [ ] The answers above that are not marked "only for the later stages". Blocks only the parts
  named in each answer, not the rest of PRs 1 to 3.
- [ ] Node 22 on the build host (the loop needs it; the dev machine's default may be older).
- Needed for the later stages only, not for PRs 1 to 3:
  - [ ] A GitHub machine user and a forum bot account (Edward's console steps).
  - [ ] A host for the loop and a way to stop and restart it there.
  - [ ] A read-only copy of the live `monitor.db`, a stored forum pull and a Sentry pull, kept
    outside the repository. Needed for the dated baseline export only. The copy the review used
    ends 2026-10-31; the forum data behind its outcome figures may have been wiped (unknown).

## Tasks

Tracks share `actions/index.ts` and `driver.ts`, so tasks on one letter run in sequence.

| # | Task | Depends on | Parallel track | Touches |
|---|------|-----------|----------------|---------|
| 1 | Replay harness over synthetic laps and fixtures written to roles; kill switch, caps, dry-run, fail-closed readers, spawn error handling (fixes 1a harness only, 2, 6) | - | A | monitor-fsm scripts, tests, actions, driver |
| 2 | Lock the dashboard; leave the merge route until the question is answered (fix 3) | - | B | dashboard-server |
| 3 | Run-loop cadence: use the `SCHEDULE_NEXT` delay with a floor, stop the back-to-back laps, report a lap after a `gh` failure as failed (fix 1c) | 1 | A | run-loop, driver |

PR 1 also adds the monitor docs page (see Review burden).

### Later, after the answers

These are not part of this build. They become a second candidate once the answers and accounts
exist, and each needs about a week of shadow running.

- Dated baseline export from a live read-only copy of `monitor.db` (fix 1a, baseline step; run by
  Edward or on his go) and the coverage gate (fix 1b, behind the coverage question).
- Supervisor: heartbeat, lock and stop handling, spend limit, alert, no model call on idle laps
  (fixes 4, 5, 12).
- One outbound gate and record for forum posts; verdicts that say fixed only when the reporter
  does (fixes 7, 8, 13). This rebuilds a SQLite table in `monitor.db`, so the PR carries raw SQL
  and a backup step.
- Own accounts and a rule for which PRs are its own; host checks of what helpers claim (fixes 9,
  10).
- Narrow what helpers see and reach; a pinned self-updating runner copy (fixes 11, 14).
- Close reasons, one human queue, a read-only weekly scorecard (fix 15), and the Sentry reader
  behind guards, shadow first (part of fix 16).

The 16 fixes, by what each delivers: 1 a dated baseline, the back-to-back laps stopped, and a
coverage decision; 2 a kill switch, caps and dry-run; 3 a locked dashboard; 4 a heartbeat, crash
clean-up and an alert from off the machine; 5 one supervisor with locks, back-off and a spend
limit; 6 readers that report failure as failure; 7 one gate and one record for forum posts; 8
verdicts that say fixed only when the reporter does; 9 its own accounts and a rule for which PRs
are its own; 10 helper claims checked against git and GitHub; 11 helpers given less to see and
reach; 12 no model call on idle laps; 13 hand-offs and the forum cursor in code; 14 a pinned copy
the loop runs from; 15 close reasons, a human queue and a scorecard; 16 the Sentry fix path back
on, behind guards.

## Acceptance

PRs 1 to 3:

- In replay over synthetic laps, no run posts twice or acts on a PR not in the monitor's own
  list. The comparison with master's code is in each PR.
- With the stop file present, every write path refuses (post, push, PR, label, close, rebase),
  one test each.
- A lap after a `gh` failure is reported as failed, never as clean.
- With the shell loop's test double, the gap between laps is at least the floor and follows the
  `SCHEDULE_NEXT` delay when one is given.
- The dashboard is locked, and a test shows it refuses what it should.

Later PRs:

- A killed lap is marked crashed on the next start and one alert reaches Edward, from off the host.
- Fixed means merged, deployed and, for forum reports, confirmed by the reporter. The weekly
  scorecard reads the forum, not the monitor's records, and reports recall, time to first reply,
  share left hanging and share confirmed. It is read-only.
- Over 48 hours the median gap between laps is at least the interval and idle laps call no model.
- Edward's own count of stops, restarts and reopened reports falls over a month. That is the
  real test; code review cannot show it.

## Review burden

- PRs: 3. Each PR carries its replay output (old against new) and a "Needs a decision" list for
  any change to what the monitor posts.
- PR 2 carries a screenshot of the dashboard.
- No migration in PRs 1 to 3. The later table rebuild in `monitor.db` carries its exact statement
  and a backup step.
- Docs: add a page under `docs/developers/reference/` for the monitor, `covers:`
  `monitor-fsm/src/**`, `monitor-fsm/run-loop.sh`. None exists today (docs mention it only in
  `docs/ops/deployment-and-ci.md` and two reference pages).

## Out of scope

- Reading the geeks, support or info mailboxes (`plans/token-burn/geeks-mailbox-fsm.md`).
- Switching the monitor to run unattended. Edward decides that after the numbers fall.
- Replacing the monitor's forum intake with `discourse-frontline`.
- The later stages above, until the answers exist.

## Related plans

- #2049 (draft PR, `discourse-frontline`) and issue #2048 overlap fixes 7, 8 and 13. Re-check the later
  posting stage against them before building it. PRs 1 to 3 do not touch that code.
- `plans/token-burn/geeks-mailbox-fsm.md` - linked: its live group needs fixes 7 and 9.
- `docs/developers/reference/ai-support-helper.md` - linked: the other support service.
