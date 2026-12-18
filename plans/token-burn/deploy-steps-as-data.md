# Candidate: deploy steps that a check can read and a record can show as done

Status: draft
Last reviewed: 2026-12-09

## Goal

Every PR that needs something done on production states it in one fixed block in its body. A
GitHub Action reads that block and reports a block it cannot parse. The SQL in it is run against a
scratch database before merge, so a statement that cannot run is found by the author, not by Edward
at deploy time.

A small tool prints each step for the person deploying and asks for confirmation. It then records
each step done. It is for Edward, who deploys by hand, and for anyone who later asks "did that PR's
switch ever get turned on?".

## Why it qualifies

- Token-heavy because: weak. About two weeks of human work, mainly the parser and the CI job.
- Unattended because: tasks 1 and 2 are built and proved on the local stack and in CI, and task 3
  too if the record is a file in the repository (question 3). Using the tool is Edward's, later.
- Worth it because: Edward cannot now tell whether a merged PR's deploy steps ran, and a skipped
  or misordered step shows to members as a missing switch or a broken page.

This is a marginal candidate. Edward can read each PR's Deploy section as it lands, so the work is not strictly unattended. It is here because the checks and the record can be built without him.
Shrinking it to tasks 1 and 2 is the honest fit if question 1 is answered no.

## What exists today

Counts below were made on 2026-12-09 with `gh pr list -R Freegle/Iznik --state merged --limit 200
--search "merged:>=2026-11-09" --json number,body,title`, then a script over the bodies.

- The list holds 100 PRs. **42 carry a heading `## Deploy` (40) or `### Deploy` (2)**. 46 mention
  the word "deploy" anywhere.
- 11 of the 42 open with "Nothing to run", "No deploy steps" or "None" (counted by matching the
  first words of the section; a looser match, the word "none" anywhere in the section, gives 14).
- 13 of the 100 bodies hold a fenced `sql` block, and all 13 also have a Deploy heading. In #2002
  the SQL is under a separate `## Raw SQL` heading (line 130 of the body), not inside Deploy
  (line 123).
- The wording of the sections is free text. #2002 has a numbered list: run the SQL, deploy the Go
  API and the batch then the frontend ("it must not go live before the Go API"), set
  `AUTOSPLIT_MODE=shadow` in `.env.background` and restart the batch container, look at a count
  after a day, then set `on`. #2061 gives an order (Go API, then batch and the AI helper together,
  then ModTools) and ends with SQL that drops two tables. #2111 says to set
  `BROWSE_WINDOW_GROW_FROM` first if the deploy is after 2026-12-09. #2126 and #2123 say "Nothing to
  run" and record what already happened on production. So the kinds of step are: SQL, a switch in
  `.env.background`, a command run once, a restart, a wait with a check, and an order between the
  Go API, batch and the frontends. Only these five bodies were read in full; the other 37 were counted, not read.
- `docs/ops/deployment-and-ci.md` (lines 54-61): master green auto-merges to `production`, and
  Netlify builds the member site and ModTools from it. Backend services deploy "through their own
  path". Lines 67-71 ("Backend first") say to deploy the backend before a frontend that depends on
  it. That rule is also in `docs/developers/reference/coding-standards.md` (line 14). Nothing in
  the pipeline enforces the order; the frontends ship on green whether or not the backend step ran.
- `CLAUDE.md` (line 94) says the same: on green, master auto-merges to the production branch.
- `scripts/deploy-prod.sh` (479 lines): deploys the Go services, the local spatial containers, batch
  (verify the schedule parses) and the PAF sidecar to the nodes in `DEPLOY_NODES`, one node at a
  time, with health gates, `--dry-run` and `--only`. It deploys code. It does not run SQL, set
  environment values or read any PR.
- `docs/developers/reference/deployment-switches.md`: lists the switches (env vars read through
  `config('freegle.*')`) and their defaults. It describes the switches, not which are set on
  production.
- `.claude/check-raw-sql.sh` (201 lines): an editor hook plus a `--diff origin/master` CI mode that
  refuse new raw SQL in `iznik-server-go` and `iznik-batch` without a written reason. It reads
  added lines of code. It does not read a PR body, so the SQL in a Deploy section is never checked
  by it. Migration SQL is also not run by it.
- `iznik-batch/database/migrations/`: 702 files (counted with `ls | wc -l`); migrations are the
  source of truth for schema, but a PR that adds a table by hand SQL (as #2002 does) has the
  statement only in its body.
- `.claude/check-pr-text.sh` (wired in `.claude/settings.json` line 158, tests in
  `.claude/check-pr-text.test.sh`): a hook on `gh pr create` that checks PR text, including a
  layout check. It runs on the author's machine, not in CI. Whether it knows about the Deploy
  heading: unknown: the script was not read.
- `.github/workflows/` holds `blocked-label-guard.yml`, `fork-pr-ci.yml` and six others. The
  blocked-label one posts a commit status that master's branch protection requires (its header
  comment says so). That is the pattern for a check that reads PR data without a new token, and
  also for a required check.
- `.circleci/config.yml` line 306 already uses `GITHUB_TOKEN` in a CircleCI job. A CircleCI job
  does not rerun when only the PR body is edited, so a body fix would never re-pass there; a
  GitHub Action on `pull_request` with type `edited` does.
- `.circleci/orb/freegle-tests.yml` (lines 897-972): jobs bring up the `percona` container and run
  `scripts/setup-test-database.sh`, so a MySQL built from the current migrations is available to a
  CircleCI job. A GitHub Action has no such database; it would need its own MySQL service. That is
  unknown beyond what the orb says; neither was run.
- `iznik-nuxt3/modtools/pages/sysadmin/index.vue` with `ModSysAdmin*.vue` components (for example
  `ModSysAdminCronJobs.vue`, `ModSysAdminPaf.vue`): the pattern for a SysAdmin tab, only needed if
  question 3 is answered with a tab.

## Decisions settled

- **Deploy steps stay in the PR body.** Edward's standing rule: "Deploy steps go
  in the PR's Deploy section"; 42 of 100 recent PRs already do.
- **A migration PR keeps its raw production SQL in the body.** Standing rule from Edward; the block
  holds that same SQL, so the check and the rehearsal read what he reads.
- **The scratch database is built from the migrations, never from production.** The tests already
  do this (`CLAUDE.md`, Database Schema), and nothing here may need production access.
- **"Nothing to run" is a valid block.** 11 to 14 of 42 recent Deploy sections say so.
- **Task 1 runs as a GitHub Action on `pull_request`, types opened, edited, synchronize.** It reads
  `github.event.pull_request.body`, so it needs no token and reruns when the body is edited, which
  a CircleCI job does not. This is a builder's choice that changes neither scope nor member
  behaviour.
- **Code deploys are steps with no command.** The order between the Go API, batch and the
  frontends is what nobody can check today (#2002, #2061).
- **Proof is a replay on current migrations.** The 13 SQL-bearing blocks are run against a
  database built from today's migrations; those that need a table made by an earlier step are
  listed. No per-commit checkouts: reproducing 42 historic schemas is a time sink.

## Open questions for Edward

- Will Edward write deploy steps in the fixed block from now on, and use the tool when deploying?
  Recommended: yes. Without that the record is empty and the candidate shrinks to tasks 1 and 2.
- May the tool run SQL on production itself? Recommended: no. It prints each step and asks, you
  run it, and it records that you said done. A tool that holds a production database login is a
  new secret and a new way to damage live data, for a saving of a copy and paste.
- Where is the done-record kept? Recommended: a file in the repository, one line per step,
  committed by you, so there is no production table, no endpoint and no tab. If you want a tab
  instead, say how the server reads PR bodies (it needs GitHub read access) and how the tool
  authenticates; that becomes a separate candidate.
- Should the new check be required on master? Recommended: no, advisory for the first month
  (reports, never fails), then you decide. 42 of 100 recent PRs have free-text sections, and a
  hard fail on a malformed block would stop open PRs, including the 22 now open.
- Is the raw SQL part of the Deploy block or its own heading? Recommended: inside the Deploy
  block, as one fenced `sql` block. #2002 uses a separate `## Raw SQL` heading today.

## External prerequisites

- [x] Merged-PR bodies readable: `gh` against `Freegle/Iznik`, read only, used for the counts above.
- [x] A way for the check to read the PR body: the Action reads the event body, no token needed
  (see Decisions). A token is wanted only if the Action is rejected.
- [ ] Edward's answers to the five questions.

## Tasks

| # | Task | Depends on | Parallel track | Touches |
|---|------|-----------|----------------|---------|
| 1 | The block format, a parser, an advisory GitHub Action check, and the replay report over the 42 historical Deploy sections | - | A | scripts, .github, docs |
| 2 | Run each block's SQL on a scratch database built from current migrations, report statements that cannot run | 1 | A | .github or .circleci, iznik-batch |
| 3 | The print-confirm-record tool, recording each confirmed step to a file in the repository | 1 | B | scripts, docs |

Tasks 2 and 3 can overlap once 1 has settled the format. Task 3 stands only if question 3 is
answered with a file.

## Acceptance

- Replaying the 42 Deploy sections gives, for each, either parsed steps or a stated reason it
  could not be parsed. The count of each is in the PR description.
- A block that lists a frontend step before the backend step it depends on is reported, using the
  rule in `docs/ops/deployment-and-ci.md` (Backend first). SQL that does not run is reported. A
  hand-made example of each is shown reported, then clean once fixed.
- The 13 SQL-bearing blocks are replayed against a database built from current migrations; the
  ones that need an earlier step are listed.
- A PR with "Nothing to run" passes. Editing the PR body reruns the check.
- The tool prints each step of a real historical block (for example #2002's), waits, and writes one
  line per step confirmed. It never opens a production connection and has no place for one.
- The block format is described on a docs page, and the PR-writing rules mention it.

## Review burden

- PRs: 3, one per task, none touching production schema. Task 1 needs the replay report in its
  description. Task 2 carries the run that shows a bad statement reported. Task 3 carries a
  transcript of the tool on a real block.
- Each migration PR carries: none expected, since there is no table.
- Docs: a page under `docs/ops/` for the block and the tool, with `covers:` naming the parser, the
  check and the tool; `docs/ops/deployment-and-ci.md` updated in task 1.

## Out of scope

- Running steps on production from a tool or from CI.
- A production table, endpoint or ModTools SysAdmin tab for the record. A separate candidate if
  question 3 is answered that way.
- Testing old code against a new schema and new code against an old one (skew). It would be the
  most useful part, but it needs a second build of the stack per PR and is a separate candidate.
- Changing how frontends deploy, or holding them until the backend step is recorded. That is a
  change to the pipeline in `docs/ops/deployment-and-ci.md` and needs its own decision.
- Rewriting the Deploy sections of PRs already merged.

## Related plans

- `docs/ops/deployment-and-ci.md` - linked: the rule that the backend goes first.
- `scripts/deploy-prod.sh` - linked: it deploys code; this records the steps around it.
