# Token burn candidates

Large, token-heavy builds written up so they can run flat out, with nobody there, during a
period when Claude tokens are abundant. The `token-burn` skill in `.claude/skills/token-burn/`
says what qualifies and how to write one; `candidate-template.md` beside it is the shape.

The point of this folder is to spend the cheap time now on the parts that are expensive
later: decisions with reasons, external access, and a task split that fits parallel
tracks. Implementation plans are not written here; they are regenerated when a build
starts. `infrastructure.md` is not a candidate: it records how a window has actually run, what
limits it, and the builder VM option.

Reviewed in full on 2026-12-09. Every file was checked against master and revised.

## Where to start

Tokens are not the limit. There is one CI runner, and Edward had 22 open PRs to read on
2026-12-09. So three or four tracks run at once, and a candidate that ends in a few PRs with
clear proof comes before one that ends in many.

No candidate is marked `ready`, because each still has questions that are Edward's to answer.
Every question carries a recommended answer. Saying "go with the recommended answers" for a
candidate settles them and makes it ready, as happened for the split of posts with several items
on 2026-11-07.

Suggested order, from the 2026-12-09 review:

| # | Candidate | What it needs before it starts | PRs |
|---|-----------|--------------------------------|-----|
| 1 | [Deep review](deep-code-review.md), task 1: the 13 fixes decided on 2026-11-29 (#2101 items 22 to 24, 27 to 30, 32 to 37) and never built | Nothing. Each fix was decided on the issue | 1 |
| 2 | [Every Go API route says who may call it](api-access-matrix.md) | 4 questions | 4 |
| 3 | [What V1 did that V2 does not](v1-parity-audit.md) | 3 questions | 4 |
| 4 | [Rehearse server maintenance and deploys](maintenance-rehearsal-rig.md) | 2 questions | 3 or 4 |
| 5 | [Simulate a month of mail](mail-delivery-simulator.md) | 5 questions. The first defines what correct means, and task 1 waits on it | 2 to 4 |
| 6 | [Tests for the Laravel code that has none](laravel-coverage-sweep.md) | 3 questions | 4 |
| 7 | [A renamed field or a changed rule fails a test on the other side](cross-stack-contracts.md) | 4 questions | 3 |
| 8 | [Clear the performance backlog](perf-backlog-sweep.md) | 4 questions | 4 |
| 9 | [Every browser and app error in Sentry](client-sentry-burn-down.md) | 5 questions, and an export of the open issues | 3 or 4 |
| 10 | [Routing memory](routing-memory.md), task 4 (the smaller grid and edge index) | #2138 reviewed, a busy-hour measurement on the data node, 5 questions | 1 |

The rest of the deep review (the round 1 bugs that still have no test) waits on the 22 decisions
listed in #2131 to #2136.

## Index

| Candidate | Status | Open questions | PRs | Parallel tracks | Last reviewed |
|-----------|--------|----------------|-----|-----------------|---------------|
| [Deep code review, every finding proved by a test](deep-code-review.md) | running (#2131 to #2136 open; round 3 task 1 can start) | 7 | 6 | 2 (A: 1, 2, 4, B: 3) | 2026-12-09 |
| [Shrink the routing server's memory](routing-memory.md) | running (#2137 to #2140 open) | 5 | 8 (4 open) | 3 (A: 1, B: 2, 4-8, C: 3) | 2026-12-09 |
| [Make the code run on PostgreSQL as well as MySQL](postgresql-migration.md) | running (#2053 open, conflicts with master) | 7 | 1, plus 1 for the benchmark | 3 (A: 1, B: 2, C: 3) | 2026-12-09 |
| [A Discourse reply bot and suggested replies in ModTools](discourse-reply-bot.md) | running (draft #2049, being reworked) | 9 | 3 after #2049 | 3 (A: 1, B: 2, C: 3) | 2026-12-09 |
| [Every Go API route says who may call it, and a test proves it](api-access-matrix.md) | draft | 4 | 4 | 3 (A: 1, 4, B: 2, C: 3) | 2026-12-09 |
| [What V1 did that V2 does not, proved by tests](v1-parity-audit.md) | draft | 3 | 4 | 3 (A: 1-2, B: 3, C: 4) | 2026-12-09 |
| [Rehearse server maintenance and deploys against a simulated estate](maintenance-rehearsal-rig.md) | draft | 2 | 3, plus an optional fourth | 4 (A: 1, B: 2, C: 3, D: 4) | 2026-12-09 |
| [Simulate a month of mail to prove nobody is flooded and nothing is lost](mail-delivery-simulator.md) | draft | 5 | 2 to 4 | 2 (A: 1, 3-4, B: 2) | 2026-12-09 |
| [Tests for the Laravel code that has none, each shown to fail](laravel-coverage-sweep.md) | draft | 3 | 4 | 4 (A: 1, B: 2, C: 3, D: 4) | 2026-12-09 |
| [A renamed field or a changed rule on one side fails a test on the other](cross-stack-contracts.md) | draft | 4 | 3 | 2 (A: 2-3, B: 1) | 2026-12-09 |
| [Clear the performance backlog, each fix proved by a count](perf-backlog-sweep.md) | draft | 4 | 4 | 4 (A: 1, B: 2, C: 3, D: 4) | 2026-12-09 |
| [Every browser and app error in Sentry is fixed with a test, or shown to be noise](client-sentry-burn-down.md) | draft | 5 | 3 or 4 | 3 (A: 1, B: 2-3, C: 4) | 2026-12-09 |
| [An accessibility check in CI, and the fixes that make it pass](accessibility-sweep.md) | draft | 4 | 3 or 4 | 4 (A: 1, B: 2, C: 3, D: 4) | 2026-12-09 |
| [Move the Go services and the batch code onto supported versions](supported-toolchains.md) | draft | 2 | 4 to 6 | 2 (A: 1-3 and 6, B: 4-5) | 2026-12-09 |
| [Repair the monitor so it needs less watching](monitor-repair.md) | draft | 8 | 3 | 2 (A: 1, 3, B: 2) | 2026-12-09 |
| [Help an offerer with many replies choose, and tell the others](busy-post-reply-organiser.md) | draft | 10 | 3 | 2 (A: 1-2, B: 3) | 2026-12-09 |
| [Deploy steps that a check can read and a record can show as done](deploy-steps-as-data.md) | draft | 5 | 3 | 2 (A: 1-2, B: 3) | 2026-12-09 |
| [Income dashboard in ModTools SysAdmin](finance-dashboard.md) | draft | 8 | 2, a third after #2128 | 3 (A: 1, B: 2, C: 3) | 2026-12-09 |
| [ModTools organised by role, most urgent first, nearest first](modtools-by-role.md) | draft | 6 | 5 | 4 (A: 1, B: 2 then 5, C: 3, D: 4) | 2026-12-09 |
| [Incident response with nobody awake](incident-response-automation.md) | draft | 9 | 4 | 3 (A: 1-2, B: 3, C: 4) | 2026-12-09 |
| [A command log in front of the database](command-log-availability.md) | draft | 3 | 9 | 5 (A: 2, 4, 6, 7, B: 3, 9, C: 5, D: 8, E: 1) | 2026-12-09 |
| [An active snapshot served instead of the big tables](active-snapshot-read-model.md) | draft | 11 | 6 | 4 (A: 1-2, 5, B: 3, C: 4, D: 6) | 2026-12-09 |
| [Make ChitChat useful, and tell local from national](chitchat-local-voice.md) | draft | 9 | 5 | 4 (A: 1 then 5, B: 2, C: 3, D: 4) | 2026-12-09 |
| [User backup index and self-service restore](user-backup-self-service.md) | draft | 6 | 3 | 2 (A: 1-2, B: 3) | 2026-12-09 |
| [Automated review inside the no-communities experiment (thought experiment)](automated-review-with-no-communities.md) | draft | 7 | 3 | 3 (A: 1, B: 2, C: 3) | 2026-12-09 |
| [Understand the three mailboxes from recorded mail](geeks-mailbox-fsm.md) | draft; its own first question asks whether to drop it | 4 | 1 | 1 (A: 1) | 2026-12-09 |
| [Builder VMs for a token-burn window](infrastructure.md) | not a candidate: the method page and an unused option | 5 | 1 | 2 (A: 1, B: 2-3) | 2026-12-09 |

Status: `draft` (open questions remain), `ready` (none remain, prerequisites in hand),
`running` (a build is under way: the PRs are named), `done` (the file is deleted; git keeps it).

## Done since the last review

The files are deleted, as `plans/README.md` asks. What each left behind is named.

| Candidate | Outcome | What is left |
|-----------|---------|--------------|
| Role values only through constants | Built in #2026, merged 2026-11-11 | Issue #2023: Go tests still create users with roles that do not exist |
| Posts of several items become item lists | Built in #2002, merged 2026-11-09. Decisions are now in `docs/developers/reference/auto-split.md` | Off until `AUTOSPLIT_MODE` is set in production: shadow first, then on |
| Move the archived images off Azure | Built in #2031, merged 2026-11-11 | Every switch is off. The rollout in `docs/ops/runbooks/azure-archive-migration.md` waits on a read-only Azure app registration. `plans/active/2026-11-11-azure-archive-migration.md` tracks it |
| Support helper runs first on a referral | Built in #1998, reshaped by #2061, #2076 and #2087 | `SUPPORT_FIRST_PASS_ENABLED` is off by default. See `docs/developers/reference/refer-to-support.md` |

## Lifecycle

1. Harvest and screen with the skill; write the file from the template.
2. Batch the open questions to Edward; record the answers as decisions with reasons.
3. Start external prerequisites as soon as they are known.
4. Mark `ready`. When Edward says go: one shared clone for each track (the method is in
   `infrastructure.md`, under "What exists today"), a fresh plan from the candidate file, the
   build, then push and let CI run the suites. Database-backed tests run in CI or on the second
   machine.
