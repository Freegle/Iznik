# monitor-fsm

An FSM-driven automated bug monitor for Freegle. Each iteration: watches Discourse for reported bugs, classifies them, fixes them via a TDD pipeline (failing test → fix → PR), verifies CI, and posts a "please retest" reply to the reporter once the fix is live. The FSM enforces structural invariants that the LLM cannot reason its way around.

## Grounding (live DB + prod Loki)

Wrong-diagnosis post-mortems (#1103, #1104, #581/582/585) shared one structural cause: the
diagnose loop's only evidence was source code plus a test written FROM its own hypothesis, so
when the real cause lived in production data or runtime behaviour, the FSM shipped the most
plausible code-visible story instead. Two read-only actions (`src/grounding.ts`) now give the
brain ground truth, and the `DIAGNOSE_BUG` / `FIX_SENTRY_ISSUE` prompts require reports to be
grounded before theorising (with a falsification check, and a defer-to-human gate when the
tunnels are down and a data-dependent diagnosis cannot be grounded):

- `query_live_db` - single SELECT/SHOW against the production DB over the local tunnel, using a
  dedicated `iznik_ro` grant (SELECT, SHOW VIEW on iznik.* only; credentials in `../.env` as
  `LIVE_DB_RO_USER` / `LIVE_DB_RO_PASSWORD`, tunnel port `LIVE_DB_PORT`).
- `query_loki` - LogQL against production Loki via the Windows tunnel (WSL gateway:3102, or
  `LOKI_PROD_URL`); falls back to the local dev Loki clearly labelled `local-dev`, which is
  never evidence about production.

Both degrade gracefully to `{available: false}` when a tunnel is down.

The parallel fix agents are separate processes, so they reach the same reads through
`node dist/ground.js db "<SELECT>" "<purpose>" --bug T/P` and `node dist/ground.js loki '<LogQL>' --bug T/P`.

### No production reads, no PR - and no evidence in the PR

Asking for grounding in a prompt was not enough: PRs #1654, #1657, #1658 and #1659 each had a test
written from their own hypothesis and nothing from production.

Production results are full of members' details, and the repository is public, so the evidence
never goes in the PR. `ground.js` records every read made with `--bug T/P`, with its full result,
in a **local evidence record** (`/tmp/freegle-monitor/evidence/T-P.jsonl`, or
`MONITOR_FSM_EVIDENCE_DIR`) that is never committed or published. The agent adds
`ground.js note T/P "<what it showed>"` to the same record. The PR's `## Live evidence` section is
the one line `ground.js evidence-line T/P` prints: how many production reads were made, and that the
results are held locally. A human auditing a diagnosis reads the record.

`create_pr` checks every Discourse bug-fix PR against the record (`src/evidence.ts`, code, not a
model) and refuses it unless:

- the record holds at least one production read that returned something (the `local-dev` Loki and
  failed reads do not count), and a note;
- the Live evidence section is exactly the evidence line, with no queries or results;
- the description holds no member detail: nothing shaped like an email, full postcode, phone number
  or IP, and **nothing identifying taken from the record** - a name, email, user or message id, or
  something a member wrote, in any result column or log field that holds one. A name has no shape a
  pattern can see; a name the agent read and then repeated is caught this way.

A refused PR is closed (its description blanked first if it held personal details), the report is
held as `needs-detail`, and the reporter is asked for what would let the next attempt look it up.
The gate proves reads were made, not that they show the failure: PR #1665 read that nearly every
post ripples and fixed the wrong digest, and #1664's evidence was an absence of errors. So the
adversarial review of a Discourse bug fix is also shown the reporter's own words and the evidence
record (`reviewGroundingSection`, to the review model only), and three findings close the PR rather
than expand it: **misread report** (it fixes something other than what the reporter saw),
**ungrounded diagnosis** (the evidence is context, an absence or a failed read, not the failure
itself), and **false premise** (it claims the system behaves in a way it does not).

Fix agents run `ground.js check-pr <file> T/P` before opening, so a refusal is rare. An agent that
cannot ground its diagnosis because the report names nothing emits `OUTCOME=needs-detail` and
opens no PR. Fixes for Sentry errors and CI failures are not checked this way: they have no
Discourse report.

## How it works

### The engine

The FSM is defined in `workflow.json` (states, transitions, per-state prompts) and driven by `src/driver.ts` using the [ai-flower](https://github.com/Freegle/ai-flower) engine with a `ClaudeCodeAdapter`. The adapter calls the local `claude` CLI using your subscription auth — no API key needed.

Each iteration is a fresh engine instance. The driver runs a step loop (hard cap: **40 steps**) and enforces structural invariants that the LLM cannot bypass:

- **PR gate**: if the LLM reaches `WRAP_UP` or later without having opened or pushed to at least one PR since `iterationStartTs`, the driver force-transitions back to `COVERAGE_GATE`. It checks GitHub (`gh pr list --author @me`) to confirm a real PR exists — the LLM cannot fake this.
- **Red-PR invariant**: if the LLM tries to wrap up while any open PR authored by `@me` has failing CI checks, the driver force-transitions to `CHECK_CI`. The LLM cannot rationalize past this.
- **Driver lock**: `/tmp/freegle-monitor-driver.lock` holds the current PID. If the file exists and the PID is alive, a second driver invocation exits immediately. Stale locks (dead PID) are cleaned automatically.
- **Loop-breakers**: the driver tracks picks and consecutive visits to detect stuck states. If `DIAGNOSE_BUG` runs more than 4 consecutive turns on one bug without producing a brief, the bug is force-deferred and the driver routes on. If the same `(topic, post)` pair is picked twice in one iteration without being recorded in `bugsFixed`, it is force-deferred.

### Reports that are waiting

`chase_waiting_reports` runs in `LOAD_STATE` every lap (`src/chase.ts`).

- **Waiting on the reporter** (`needs-detail`, or deferred because a fix needed detail from them): after 7 quiet days, one reminder is posted under the report, at most 5 a lap and one per person per topic. A report quiet for over 30 days is not chased. With nothing from the reporter 7 days after the reminder, the report closes as `no-reply`.
- **Their replies.** Anything the reporter posts in the topic stops the no-reply close. A report deferred for detail, or closed as `no-reply`, reopens. A `needs-detail` report reopens only when the reply names what was missing. A reply saying it now works closes the report as `confirmed`, however it was fixed.
- **Waiting on us** ("needs a human answer"): never chased on Discourse. After 7 days they are listed under "Needs your answer" in `/tmp/freegle-monitor/summary.md`.

The 7 and 30 days are `MONITOR_CHASE_AFTER_DAYS` and `MONITOR_CHASE_MAX_AGE_DAYS`.

### State flow

```
LOAD_STATE → CHECK_CI → CI_ROUTER
```

**Phase A — CI priority:**
- `FIX_MASTER_CI`: master red → diagnose and direct-push to master
- `FIX_PRODUCTION_CI`: production CI red → fix on master or production branch
- If all green → `PARALLEL_ANALYZE_AND_FIX`

**Phase B — Parallel dispatch:**

`PARALLEL_ANALYZE_AND_FIX` launches (simultaneously via `delegate_parallel_tasks`):
- One triage session per Discourse topic with new posts: classify each post as bug/question/feature-request/off-topic/etc.
- One research session per unanswered question: read the code and the docs, then write a short answer
- The Sentry list, fetched by the driver itself
- At most one PR-fix sub-agent (the "focus PR" — one at a time to avoid flooding the single self-hosted CI runner)

Forum posts, questions and Sentry titles are written by people outside, so no session that reads them
has a shell. The driver fetches them with its own credentials and passes them in marked as data
(`src/analysis-tasks.ts`): triage gets no tools at all, and question research gets Read, Grep and
Glob inside its own worktree. The driver moves the topic cursor, and only once the triage answer has
been read. Every session is started through `src/session-spawn.ts`, which gives it a short list of
environment variables (`SESSION_ENV_KEYS`) and none of the tokens loaded from `.env`. Fix sessions
read pull request comments through `dist/pr-comments.js`, which shows only people with write access.

`COLLATE_RESULTS` merges classifications, answers and Sentry data from all parallel agents, then routes to `WORK_ROUTER`.

**Phase C — Bug fixing:**

`WORK_ROUTER` dispatches to:
- `PARALLEL_FIX_BUGS` (up to 5 bugs in parallel, each a full diagnose→test→fix→PR pipeline)
- Or the single-bug TDD pipeline: `DIAGNOSE_BUG → REPRODUCE_BUG → REVIEW_REPRODUCTION → IMPLEMENT_FIX`
- Or `FIX_SENTRY_ISSUE` for actionable Sentry errors
- Or `COVERAGE_GATE` when the queue is empty

**Phase D — Gate and wrap:**

`COVERAGE_GATE` checks:
- Any red PRs → back to `CI_ROUTER`
- Dirty PRs (need rebase) → `REBASE_DIRTY_PRS`, which force-pushes a rebase onto master. A PR carrying a blocking label is skipped: it is parked on purpose, and the blocked framework PRs are stacked on one another.
- A PR red only on Coveralls (tests green) → `WRITE_COVERAGE` adds coverage to that branch. A PR carrying a blocking label is left alone, coverage dip or not: it is parked on purpose, and often under review.
- No PR created this iteration → `WRITE_COVERAGE` (mandatory coverage PR, rotating Go → Vitest → Laravel)
- Gate passed → `WRAP_UP → SCHEDULE_NEXT → END`

### Answering questions

Not every post is a bug. Triage has always been able to tell a question from a bug report, but a
question was then filed under `deferred` and nobody ever went back to it. Questions are now kept as
`question` and answered.

`list_unanswered_questions` (run in `CHECK_CI`, alongside the topic scan) picks up questions with no
reply waiting and none already sent, and `PARALLEL_ANALYZE_AND_FIX` gives each one a research
sub-agent that runs beside the triage and Sentry agents. The sub-agent reads the thread, then looks
for the answer in `docs/` and in the code that actually runs - Go, Nuxt and Laravel, never the dead
V1 PHP - and writes two to four sentences for somebody reading them once, on a phone. It emits
`ANSWERS=[{topic, post, answer, confidence, link?}]`, or says a human should take it.

`persist_question_answers` (in `COLLATE_RESULTS`) **posts** each answer to Discourse straight away, quoted
and threaded under the question, and records it in the `discourse_draft` table (the same table the fix
replies use) with `approved_at` and `posted_at` set. There is no human approval step. Five things can stop
an answer getting that far:

- the sub-agent says it is not confident, or asks for a human - the question is deferred, with the reason
- the answer or its link holds something shaped like a member's details (an email address other than a
  Freegle one, a full postcode, a phone number or an IP address, by the patterns in `src/evidence.ts`) - the
  question is deferred to a human
- the answer reads like documentation rather than English - it is thrown away and the question is asked
  again next time round. `.claude/pr-complexity.mjs`, the same scorer the Discourse posting hook uses,
  decides this (reading grade 11, sentences of 30 words). Two failures in a row defer it to a human.
- there is nothing to quote, so the reply could not show what it answers
- the post already has a reply on record, so nothing is posted twice

The link is kept only if it is https and goes to a Freegle site (`ilovefreegle.org`, `modtools.org` or a
subdomain) or to `github.com/Freegle`. Any other link is dropped and the answer posted without it.

If Discourse refuses the post, the row stays unposted and `post_pending_discourse_drafts` (in `LOAD_STATE`)
retries it next iteration. `post_discourse_reply_draft` works the same way. Asking for missing detail is
posted too: see below.

To post whatever is still waiting by hand (for example drafts queued before replies were automatic), from
`monitor-fsm`: `npx tsx scripts/post-pending-drafts.ts` (`--dry-run` lists them first).

### Reports that are too vague to act on

The reports that cost the most time are the ones that point at one particular thing without saying
which: "a member says a group deleted her post". Nobody can look that up. Such a report used to go
into the fix pipeline anyway, where the diagnosis had nothing to hold on to and guessed, or it was
parked as deferred and the person who wrote it never heard back.

`assessReportSpecifics` (`src/specifics.ts`) decides this when the report is recorded, not by asking
a model. A report is held when it names **nothing** that can be looked up:

| Counts as something to work from | Comes from |
|---|---|
| a number of five digits or more (member, message or group id) | the text; four digits would match a year |
| an email address | the text |
| a link to ilovefreegle.org | the text |
| a screenshot or attachment | the driver, which looks for a picture before stripping the HTML and passes triage a has_image flag |
| the name of a group | triage, which is told never to guess one |

Unnamed instances count as vague however they are phrased: "a member", "some users", "one of the
members", "two members" (number words as well as digits). A reporter asking what information would
help is held too, and asked when it happened and on what device.

Reports already in the backlog were classified before this check existed, and carry only triage's
paraphrase, which tidies vagueness away. Before dispatching a batch, `work_router_decide` fetches
the reporter's own words for each candidate and holds any that name nothing.

The ask is only ever about what the report itself points at vaguely, so a general report ("chat
notification emails are going out twice") is not held and not asked about. At most three things are
asked for, in one short reply that quotes the report.

A held report is `needs-detail`: out of the fix queue, visible on the dashboard, and waiting. The
question to the reporter is **posted**, like the "fix applied, please retest" reply and for the same
reason - a question nobody sends is a question nobody answers. One per reporting post, recorded so
the same person is not asked the same thing every lap. When a later post in the same thread finally
names something, the held report goes back to `open` and the follow-up does not become a second
report. Edward saying "this is expected" still closes it, as it does for any other state.

`ask_reporter_for_detail` is the same thing from the diagnosis side: when a fix cannot proceed
without something only the reporter knows - which browser, what time, what they saw - it asks, in at
most three short questions, and holds the report until there is an answer.

### TDD pipeline (single-bug path)

`DIAGNOSE_BUG` (two phases on the Opus brain):
1. Phase 1: gather — runs `search_code` and `check_existing_prs` (no LLM output yet, `proposedTransition: null`)
2. Phase 2: diagnose — evaluates V1-obsolete and working-as-designed checks, lists ≥2 hypotheses, picks the best-supported one, writes a structured `diagnosisBrief`

`REPRODUCE_BUG`: a Sonnet delegate writes a failing test using the **AssertFlip** protocol — first asserts the *wrong* (buggy) behaviour passes, then inverts every assertion so the test fails. Pushes the failing test to a branch (no PR yet).

`REVIEW_REPRODUCTION`: Opus reviews whether the failing test actually exercises the reported symptom. Mismatch → back to `DIAGNOSE_BUG` (max 2 retries). Pass → `IMPLEMENT_FIX`.

`IMPLEMENT_FIX`: a Sonnet delegate checks out the branch with the failing test, fixes the production code (not the test), runs the full layer suite, does a pre-commit adversarial review (other call sites, PII, security, duplication), and opens a PR.

`VERIFY_DISCOURSE_BATCH`: adversarial review of the PR diff. Blocks if the diff doesn't touch the evidenced code path or doesn't plausibly fix the symptom.

### Bug lifecycle in monitor.db

```
open → investigating → fix-queued → fixed → (deployed reply auto-posted)
```

Also: `deferred`, `off-topic`, `duplicate`, `feature-request`, `question`, `needs-detail`, `confirmed`.

`check_bug_feedback` (run each `LOAD_STATE`) scans follow-up Discourse posts for reporter confirmations and Edward's "working on it" / "fix applied" / "expected behaviour" replies, updating states automatically.

Once a PR is merged and its fix is confirmed live (by comparing the merge SHA against `/api/version` for Go/Laravel and the Netlify published-deploy commit for the frontend), `queue_deployed_reply_drafts` auto-posts the verbatim "AIdward: possible fix applied, please retest and report back" reply threaded under the specific reporting post. Every such reply ends with a `Technical details:` line linking the change — the PR here, the commit in `reconcile_direct_master_fixes` — so a moderator reading the thread can see what was actually done. Two exceptions: a **tooling-only** fix (no frontend/Go/PHP files — e.g. monitor-fsm, docs, CI) is marked deployed *without* a reply, because there is nothing the reporter could retest; and a **failed post** (e.g. Discourse rate limit) resets the PR's deploy state so the reply is retried next iteration. `reconcile_direct_master_fixes` applies the same two rules to direct-to-master fixes.

### Model assignment

- **FSM brain**: `claude-opus-4-8` (diagnosis, triage, adversarial review)
- **Delegates** (sub-agents): `sonnet` (implementation, reproduction, CI fixes)
- Adversarial PR review always uses Opus regardless of phase

The `MONITOR_PHASE` env var can force `analysis` or `implementation` (the peak-hour downgrade is currently disabled).

### State store — monitor.db

`monitor.db` is a SQLite file in `monitor-fsm/`. Key tables:

| Table | Purpose |
|-------|---------|
| `discourse_bug` | One row per reported bug (primary key: topic+post). Tracks state, PR number, rejection count, symptom tags, code area. |
| `topic_cursor` | Per-topic read position — only new posts are fetched each iteration. |
| `pr` | PRs the monitor has opened. Tracks CI state and deploy state. |
| `discourse_draft` | Discourse replies (queued → posted). A row with `posted_at` set is the record that the post was answered. |
| `reviewer_feedback` | Human rejection notices and bug-reopen instructions. |
| `iteration` | Audit log of every driver run (steps used, outcome, PR count). |
| `kv` | Miscellaneous key-value (last coverage target, etc.). |

The `.bak-*` files alongside `monitor.db` are manual snapshots — keep them if you need to roll back.

### Credential locations

| Credential | Location |
|------------|----------|
| Discourse user API key | `/home/edward/profile.json` → `auth_pairs[0].user_api_key` |
| GitHub CLI | `gh` auth (already configured for the `edwh` account) |
| CircleCI token | `~/.circleci/cli.yml` (delegates read this directly) |
| Sentry auth token | `SENTRY_AUTH_TOKEN` in `/home/edward/FreegleDockerWSL/.env` |
| Claude subscription | Used via the local `claude` CLI — no `ANTHROPIC_API_KEY` needed |

The `run-loop.sh` script sources `../.env` automatically.

## How to use it

**One iteration:**
```bash
cd /home/edward/FreegleDockerWSL/monitor-fsm && npm run run-once
```
(`run-once` = `tsc && node --enable-source-maps dist/driver.js`. The incremental TypeScript build is a no-op when source is unchanged.)

**Continuous loop (30-min default cadence):**
```bash
./run-loop.sh
# or with a custom interval:
./run-loop.sh --interval 600   # 10 minutes
```
`run-loop.sh` holds its own flock at `/tmp/freegle-monitor-run-loop.lock` so two instances can't run concurrently. After each iteration it checks for red CI on open PRs — if any are red it skips the sleep and starts the next iteration immediately.

**Via `/loop`:** The `freegle-monitor` skill invokes `npm run run-once`. The `/loop` mechanism relaunches the skill after each iteration. Because the driver acquires `/tmp/freegle-monitor-driver.lock` at startup, overlapping loops self-exit immediately. The recommended loop cadence from the skill is ≤ 5 minutes.

**Discourse-only parse (no fixing):**
```bash
PARSE_ONLY=1 npm run run-once
```
Stops before any bug-fix or coverage state, useful for checking what the triage found.

**Dashboard:**
```bash
npm run dashboard   # serves on http://localhost:8765
```
Three columns: active bugs (by feature area), live PR status (CI badge, Merge button), and reply queue.

## Things to watch for

### PRs are not auto-merged — always review before merging

Every PR the monitor opens must be human-reviewed before merging. The monitor can produce **plausible-but-wrong fixes**: a PR whose stated root cause doesn't match the actual Discourse report, or that addresses a fabricated mechanism, or that hides a symptom instead of fixing the cause. Recent examples from this project: PRs that mis-diagnosed a perception complaint as a code bug, or "fixed" a count by suppressing it. Before merging, re-read the original Discourse post and verify the PR diff actually addresses what was reported.

The `VERIFY_DISCOURSE_BATCH` state does an adversarial review, but it is itself an LLM call. It adds a bar, but it is not a substitute for human judgment.

One part of it is not a judgement call: if the review says the same defect is still live in a file the PR already edits, that is a partial fix and it blocks, whatever severity the review gave it. The fix is then expanded on the same branch. PR #1559 is why: its own review said `List()` in the file it changed had the identical missing condition, and it passed anyway.

### Rejected PRs — keep them open and push a corrected fix

When you reject a PR (close it without merging), `sync_pr_states` detects the closed state on the next iteration, reopens the bug with a `pr_rejections` counter, and records reviewer feedback. The convention is: **keep the PR open or push a corrected fix to the same branch** rather than closing and starting fresh. If you do close a PR, leave a comment explaining why — the monitor reads `reviewer_feedback` to guide the re-diagnosis.

If the rejection was because there is genuinely no bug (working as designed, feature request, etc.), close the PR with a comment and also mark the bug accordingly in the dashboard.

### CI infrastructure failures vs real failures

PRs' CI runs on Katapult cloud runners. An `infrastructure_fail` with no failed test steps typically means the Katapult VM was OOM-killed or never provisioned — trigger a new pipeline rather than a workflow rerun (rerun doesn't re-provision). Distinguish this from a real test failure (which shows specific failing test output). The monitor's red-PR invariant will keep retrying; if it's a genuine infra issue, let it retry rather than spending tokens force-closing the bug.

### The step cap and driver lock

Each iteration has a hard cap of 40 steps. Real iterations typically use 15–25. If you see `DONE status=... timeout`, the iteration hit the cap — check the debug log (`/tmp/freegle-monitor/debug.log`) to see what was consuming steps. Common causes: an LLM stuck in `DIAGNOSE_BUG` (now guarded with a 4-turn cap), or a series of failed coverage JSON attempts.

The driver lock at `/tmp/freegle-monitor-driver.lock` means only one driver can run at a time. If you see "another iteration is still running" and you know it's stale, remove the file: `rm /tmp/freegle-monitor-driver.lock`.

### When Discourse replies are posted

Post-fix Discourse replies are auto-posted (verbatim "AIdward: possible fix applied, please retest and report back", plus a `Technical details:` link to the PR or commit) only **after the fix is confirmed live in production** — verified by comparing the PR's merge commit against `/api/version` (Go/Laravel) and the Netlify published-deploy SHA (frontend). During the fix pipeline the monitor does not post to Discourse.

Discourse replies are posted as Edward_Hibbert (using the API key from `profile.json`). There is no per-reply human approval, for fix replies, question answers and reporter questions alike - the auto-post behaviour is enabled by design (standing decision, 2026-10-10). Every reply still has to pass its gates (confidence, plain-English scorer, a non-empty quote), and nothing is posted twice. If you want to suppress it in local/dev runs, set `SKIP_DISCOURSE_STATUS=1` for the status post, or `SKIP_DISCOURSE_POSTS=1` to make every reply post fail closed (rows stay unposted and go out on the first run without it).

### V1 PHP is dead code — the monitor knows this

The working-as-designed check in `DIAGNOSE_BUG` explicitly guards against fixes targeting `iznik-server/` (V1 PHP), which is not in production. Bugs in live behaviour can only be in `iznik-server-go` (Go API), `iznik-nuxt3` (frontend), or `iznik-batch` (Laravel). If you see a PR touching `iznik-server/`, reject it.

### monitor.db is local state — back it up

`monitor.db` is not committed to git (listed in `monitor-fsm/.gitignore`). The `.bak-*` files in the directory are manual snapshots. If you're about to do something destructive (schema change, manual SQL edits), take a backup: `cp monitor.db monitor.db.bak-$(date +%H%M%S)`.

### Secrets are redacted in screen output

The driver redacts common credential patterns (tokens, API keys) from anything displayed on screen or stored in FSM context. Raw values are preserved in `/tmp/freegle-monitor/debug.log` only.
