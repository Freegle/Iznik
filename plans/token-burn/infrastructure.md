# Builder VMs for a token-burn window

Status: draft
Last reviewed: 2026-12-09

## Goal

Two things exist when this is done. First, a page in `docs/developers/reference` that says how a
token-burn window runs and what limits it, so the method does not live in a plan that gets pruned.
Second, if Edward wants them, a fleet of Katapult builder VMs, one per stream, each running Claude
Code on its own branch. The page is for whoever starts the next window. The builder option is for
a track that needs a running stack that subagents in clones cannot give.

## Why it qualifies

This is not a normal candidate. The method page is a docs task and the builder fleet fails two
tests, so the file keeps only the builder option and says so.

- Token-heavy because: it is not. The work is plumbing (scripts, a snapshot, a fleet command) and
  the VMs cost CPU, not tokens.
- Unattended because: a builder would run its task headless, but none has run a real task. Real
  windows ran with the parent session watching, and the first real task needs Edward's input.
- Worth it because: only if a track needs a running stack that clones cannot serve. Scratchpad
  clones plus CI have been enough so far, so the value is unproven.

## What exists today

- `scripts/katapult/provision-builder.sh`, `builder-bootstrap.sh`, `provision-runner.sh`,
  `destroy-vm.sh`, `list.sh`, `lib.sh`, `broker-pool.sh`, `broker-host-setup.sh`: the builder and
  runner scripts (#1961, merged). The proof run took 344 seconds from create to destroyed. The
  bootstrap pins Docker 27.5.1 and sets up swap, cache mirrors, Node 22, Claude Code and a repo
  clone with a `run-task` entrypoint for `ralph.sh`.
- `scripts/katapult/README.md` line 4: links to this file by name.
- `docs/developers/README.md` line 107 and `docs/ops/runbooks/claude-broker.md` line 112 link to
  `docs/developers/reference/cloud-builders.md`. That page does not exist (checked in
  `docs/developers/reference`). Task 1 creates it.
- `scripts/hetzner/cloud-init.yaml`, `provision-runner.sh`, `reap-runner.sh`, `teardown-runner.sh`:
  the Hetzner CI runner scripts. `cloud-init.yaml` sets the 20 GB swap.
- `.circleci/config.yml` lines 164 to 200: the runner provider is chosen by `RUNNER_PROVIDER`
  (default `katapult` when unset). The Hetzner path provisions a `cpx62` in `nbg1` (line 187) and
  caps runners at `MAX_RUNNERS=2` (line 175).
- `docs/ops/runbooks/claude-broker.md` ("The burn pool for cloud builders", line 109): how a
  builder spends the broker's `burn` pool. Whether the pool holds accounts now: unknown.
- Not built, checked in the repo: no `fleet` command in `freegle`, no snapshot script in
  `scripts/katapult`, no ops page for builders.

The method used in windows, to carry into the docs page (from the build notes of 2026-11-10,
2026-11-11 and 2026-12-08, not recounted here):

- One subagent per track, each in its own `git clone --shared` of the monorepo under the
  scratchpad. Not `./freegle` worktrees: the worktree guard allows one sibling worktree per
  session and subagents share the session.
- Setup per clone: a shared clone with no checkout, `origin` set to GitHub, fetch master, point
  local `master` at `origin/master` (the hooks diff against it), then `checkout -b <branch>
  origin/master`. About a minute each.
- One brief file with the rules, scope, checks and PR shape. Each prompt adds only its track.
- A watcher on CI over a CI status script (`ci-status`, project `github/Freegle/Iznik`), reporting terminal
  states only. CI runs the full suites on push. Database-backed suites run in CI or on the second
  machine, never on the main one.
- Three or four tracks at once. There is one CI runner, so more tracks only queue.
- Runs: 2026-11-10 (role constants, six PRs), 2026-11-11 (Sentry noise, #2032 and its siblings),
  2026-12-08 (PR upkeep, deep review round 2, routing memory, #2131 to #2140). Time to green: unknown.

Limits found in use:

- A subagent's final message reaches the parent cut at 16,000 characters, and a hook stops
  subagents writing report files. Ask for the report in parts under 8,000 characters.
- Agents report checks as passed that they ran before committing. Re-run each on the committed
  state.
- The push hook's review record is per clone, `<clone>/.git/adversarial-reviewed`.
- `gh pr create` from a clone can fail the PR-text hook: push, fetch the branch in a worktree and
  create the PR from there.
- A message to an idle subagent resumes it and it edits its branch again.
- "Playwright: false" with no failing test is collateral: CI stops Playwright when Laravel or Go
  fails. The real failures are in the `test-output` artifacts.
- A branch merged with master can fail master's newer rules. Scan every scheduled command.
- Merge every track locally and run the full set once before calling them done.
- CI time and Edward's review time limit a window, not tokens. A run takes about 16 minutes with
  the serial checks overlapped (#1933), 20 to 22 before. Edward had 22 open PRs to read on
  2026-12-09. The Hetzner shared-core cap fits one cpx62 runner (Edward, 2026-10-10), though the
  config asks for two. The current cap: unknown, read it in the Hetzner console.

## Cost of one unit

| Unit | Measured | Source |
|---|---|---|
| One dev stack | about 29 containers, 15 to 19 GiB warm, about 100 GB disk on first build; percona in RAM | `docs/getting-started/developer-track.md`, `.claude/rules/dev-containers.md` |
| One CI run | one `build-and-test` job on a `cpx62`, 16 min with the serial checks overlapped (#1933); the runner's memory is unknown, not in this repo | `.circleci/config.yml` line 187 |
| Runner cost | `cpx62` about €0.21 an hour, billed per started hour (which `reap-runner.sh` exploits); about €66 a month for about 318 server-hours | Edward's CI cost note, 2026-11-23 (a mail, not in this repo) |

Builder options, size 16 vCPU, 64 GB, 200 GB disk:

| Option | Spec | Price | Note |
|---|---|---|---|
| Krystal Cloud (Katapult) C-48 | 16 vCPU, 48 GB, 350 GB | list £0.3185/hr; about £0.16/hr at Freegle's 50% charity discount | billed by the second; production already runs here at that discount; 48 GB is enough for one stack |
| Hetzner CCX43 | 16 dedicated vCPU, 64 GB, 360 GB | €0.44/hr | no preemption; runner scripts exist for Hetzner |
| GCP c3d-standard-16 on demand | 16 vCPU, 64 GB | about $0.76 to 0.86/hr | dearer than Hetzner |
| GCP c3d-standard-16 spot | 16 vCPU, 64 GB | about $0.21/hr in europe-west1 | cheapest, but can stop with 30 seconds' notice; a stopped builder loses its RAM database and takes 20 to 30 minutes to warm again |

Prices are from the provider pages (Google Cloud spot pricing, Katapult pricing, Hetzner price
adjustment of 2026-06-15), not reopened for this review. The 50% discount is on the production
invoices. Whether it applies to Cloud compute lines needs confirming on the next invoice. A card
failure on this account blocked all CI in July 2026, so check the card and spending cap before a
window.

Eight builders for a week at the discount: 8 x £3.80 x 7 = about £215, plus runners about £35.
This is an upper bound: it assumes eight builders and two runners.

## Decisions settled

- **Subagents in scratchpad clones are the method.** Used on three windows, each ending with open
  PRs. Reasons are in What exists today.
- **Database-backed test runs go on the second machine** (Edward, 2026-11-29). Subagents run only
  the touched tests with a filter and CI runs the full suites (Edward, 2026-12-07: "run only the
  touched tests locally, with a filter, prove each new test can fail, and let CI run the full
  suites").
- **Normal CI stays on the Hetzner runners** (Edward, 2026-10-28). The Katapult runner path stays
  dormant behind `RUNNER_PROVIDER`.
- **No GCP spot runner.** Follows from the line above. The 2026-11-23 CI cost note (written by
  Claude, not an Edward ruling) found spot does not pay at this volume.
- **One stack per VM, if builders are used.** Two Compose projects on one host skew timings and
  abort Playwright page loads (`.claude/rules/dev-containers.md`).
- **Docker is pinned to 27.5.1 everywhere.** Docker 28 breaks container-to-container networking
  on the runners (`.circleci` notes, commit `5ec47b823`; also `CLAUDE.md`).
- **Builders spend the broker's `burn` pool, not their own tokens** (Edward, 2026-10-28), over a
  restricted tunnel; `docs/ops/runbooks/claude-broker.md` has the mechanics.
- **Only people merge; the monitor is not used to run a window unattended** (Edward, 2026-09-27:
  the monitor is not fit for unattended use and needs heavy oversight).

## Open questions for Edward

- Are builder VMs wanted at all? Recommended: no. Keep the scripts, build nothing more, and
  revisit only when a candidate needs a running stack that clones cannot give. A no retires tasks
  2 and 3.
- Should the method page move to `docs/developers/reference` and this file shrink to the builder
  option? Recommended: yes, plans get pruned and the method does not go stale. Task 1 does it.
- If builders are used: on demand, no spot? Recommended: yes, because a stopped builder loses its
  RAM database and the saving is small against the lost warm-up.
- If builders are used: what budget ceiling and region? Recommended: £250 a window (the upper
  bound above is £215 plus £35 runners), in the region production uses.
- Is a Hetzner core limit increase worth requesting? Recommended: yes, ask for 64 cores (four
  cpx62), because CI time is the limit on every window. Current cap: unknown.

## External prerequisites

Needed only if builder VMs are used, except the last.

- [ ] Krystal Cloud quota, spending cap and payment card checked; discount confirmed on Cloud
  compute lines. Owner: Edward.
- [x] Katapult token rotated on 2026-10-28 in both places the old one lived (the reaper on the
  cache VM and the CircleCI project variable `KATAPULT_API_TOKEN`).
- [ ] Check the burn pool holds accounts: Edward, on the docker host. Add with
  `scripts/katapult/broker-pool.sh add <id>`. Current contents: unknown.
- [ ] Hetzner shared-core limit increase (applies to CI, not only builders). Owner: Edward.

## Tasks

| # | Task | Depends on | Parallel track | Touches |
|---|------|-----------|----------------|---------|
| 1 | Docs page `cloud-builders.md`: how a window runs, what limits it, the builder option; fixes the two dead links; points `scripts/katapult/README.md` at it | - | A | docs/developers, scripts/katapult |
| 2 | Builder fleet, only if the first question is yes: golden snapshot script, fleet command `./freegle fleet up <track> \| ls \| reap <name>`, ops page with no secrets | 1 | B | scripts/katapult, freegle CLI, docs/ops |
| 3 | Builder on a small agreed real task, timed from create to PR open. Cannot start until the prerequisites marked Owner: Edward are ticked | 2 | B | - |

The provisioning scripts (#1961) are done. Runner work (a GCP spot runner, Katapult runner
concurrency) is dropped: normal CI stays on Hetzner and the cap is one runner.

## Acceptance

- The page exists, passes `scripts/check-docs-freshness.mjs`, and both links to it resolve.
- If builders are built: `scripts/katapult/list.sh` shows every VM with its branch; a builder
  started on a small agreed task has a draft PR open within 30 minutes of the create call; none is
  still running an hour after the PR opens; `git grep` finds no key on any VM image.

## Review burden

- PRs: 1 (the docs page). Builder PRs (2 and 3) are read only if Edward answers yes to the first
  question.
- Docs page to add, with `covers:` on `scripts/katapult`: `docs/developers/reference/cloud-builders.md`.
  An ops page under `docs/ops` if builders run.

## Out of scope

- Running more than one Compose stack on one VM.
- Spot instances for builders.
- A GCP spot runner, or any change to normal CI.

## Related plans

- `plans/token-burn/README.md` - linked; its row and exception sentence need updating.
- `scripts/katapult/README.md` - links here by file name; task 1 repoints it.
