# Candidate: a Discourse reply bot (discourse-frontline) and suggested replies in ModTools

Status: running (#2049, a draft, is being reworked)
Last reviewed: 2026-12-09

## Goal

A bot for Freegle's Discourse that helps volunteers with general questions about how Freegle
works: its policies, its rules, what the platform does and why. It reads the code, the docs, the
volunteer wiki and Discourse itself, and nothing else: no database, no member data, no mail,
nothing confidential. It is friendly and humble, and it asks questions until it is sure what the
person means before it answers. Edward asked for this on 2026-10-28.

It overlaps the monitor FSM's question-answering a little, but it is a different thing. The FSM
fixes bugs and answers one-shot factual questions as a side effect. This bot holds a dialogue.

State on 2026-12-09: #2049 (draft, unmerged) builds the intake, dialogue, retrieval, replay and
boundary tests, with every reply held for a person to confirm. Nothing from it is on master or
deployed, and it has posted nothing to the forum. The open work is the ModTools support view, the
Discourse search source, the escalation to the support mailbox and a runbook. Edward asked for
the ModTools view on 2026-12-09 (his words are under Decisions settled).

## Why it qualifies

- Token-heavy because: weak now. #2049 holds most of the build, so what is left is the ModTools
  view with its tables, a Discourse search source and a runbook, about two weeks of work.
- Unattended because: no. Deployment needs Edward's forum key and Claude setup token, and a host.
  The service also needs a person to confirm each reply (Edward, 2026-11-13).
- Worth it because: volunteers get a drafted, cited answer in ModTools support instead of
  waiting for the few people who know. How many questions a month this covers is unknown.

## What exists today

Read from the master clone on 2026-12-09, and from `gh pr view 2049` and `gh issue view 2048`.

- `discourse-frontline/` is not on master. It is the content of draft PR #2049, open since
  2026-11-12, 42 files, 3,829 added lines (`gh pr view 2049`), mergeable.
- The PR's only red check is the deliberate blocked-label guard. Its file list includes
  `docs/ops/deployment-and-ci.md` and two CI files.
- What #2049 does, from its description: it reads new forum posts and writes each problem,
  question or suggestion up as a report. It asks the reporter for what is missing at most twice,
  then hands over. It adds a repeat of an earlier problem to the earlier report.
- It answers a how-to question only when the wiki or `docs/` covers it, and names the page. It
  does not diagnose or fix. Replies are fixed wording with a list chosen by rule.
- #2049 reaches the forum, the public wiki, `docs/members`, `docs/moderators` and the local git
  history. It has no database, log, mail or member API access, and a test fails if a setting for
  one is added. The model has no tools.
- Every public forum category is read. Staff and Discourse Mods are skipped unless
  `FRONTLINE_SKIP_CATEGORIES` is changed. Not built in #2049: Discourse search as a source, and
  the repo at a pinned commit.
- #2049 default mode is `confirm`: every reply is a draft until a person sends it (`review`,
  `send`, `discard` commands). Per its description it has 117 unit tests and 19 golden threads
  (all 19 right on the real model).
- Its replay covered 2,180 posts from ten weeks: 364 settled by rule, 1,816 read by the model,
  7.7 million tokens. Scored against 574 posts that two judges labelled alike, it caught 126 of
  142 real problem posts.
- #2049 adds a developer docs page, `docs/developers/reference/discourse-frontline.md`, in the
  PR branch and not on master. It has no ops runbook and no deployment: the PR says "Nothing to
  deploy. It runs only when someone starts it."
- Issue #2048 (open, no comments): the monitor reads the reports (kind bug, status complete),
  drops its own sorting of posts, and keeps the retest reply. It waits on #2049. The PR says
  "Nothing reads the reports yet, and the monitor is unchanged."
- `monitor-fsm/README.md` "Answering questions" (line 127) and `monitor-fsm/src/actions/index.ts`
  (`list_unanswered_questions`, line 3921): an unanswered question gets a research sub-agent that
  reads `docs/` and the running code and posts two to four sentences, with no approval step.
  `.claude/pr-complexity.mjs` is the reading-grade check on those replies. That path is one-shot:
  it never asks a clarifying question and never follows a thread.
- Discourse access: the PR description says posts go out under the AI_Edward account, with the
  key read from a profile file on Edward's machine. No such profile file is in the repository.
- `docs/` is the canonical "how it works" for members, moderators, developers and ops, with
  `covers:` front matter. `plans/` is scratch and must not be a source.
- The volunteer wiki exists: `docs/moderators/managing-members.md` (line 68) links to its Support
  Tools page. Whether it offers a public MediaWiki API: unknown, not re-checked since 2026-10-28.
- `docs/developers/reference/ai-support-helper.md` is the house pattern for a Claude service with
  tools and a run record. It reads member data on purpose, so this bot must not share its tools.
  `docs/developers/reference/refer-to-support.md` describes the support hand-off.
- `docs/ops/runbooks/claude-broker.md`: how production services reach Claude without holding a
  token. #2049 does not use it (see Decisions).
- Unknown: whether the forum key and a Claude setup token are in place on any host other than
  Edward's machine, and how many Discourse posts a month are general questions.

## Decisions settled

Edward, 2026-11-13 (the PR description of #2049 also states the model and the setup token):

- **Posts go out under the existing AI_Edward key, not a new account.** Reason: Edward's choice;
  it replaces this file's earlier plan for a separate named account.
- **Model access is by a Claude CLI setup token, not the broker pool.** #2049 runs the CLI
  directly.
- **The model is Claude Opus 5.5 (Edward, 2026-11-13).** About 120,000 tokens a day at 30 posts a
  day (PR #2049 description).
- **Replies are drafted for a person to confirm.** Edward asked for a manual confirm mode.
  #2049 makes it the default. Edward, 2026-12-09, moves the confirming into ModTools.
- **Judge it by replaying history, not by a waiting week.** Edward, 2026-11-13, in his own words:
  "What's the point of shadow if you have historical data?" #2049 has `replay` for this.

Edward, 2026-12-09, on #2049: "pr 2049. Complete this work. The idea is there should be something
in the support section of mod tools which shows the suggested replies. This may mean we need
extra tables in the database to store this stuff. It shouldn't build up forever though. The idea
is that this is just something that helpfully replies based on context over the last month. And
it can do searches on discourse, but it's not a ticketing system. It has access to the wiki and
the code. We've probably built that already. It has a remit to ask questions and follow
conversations. So the idea is that it will say something helpful, friendly tone, humble tone,
trying to steer towards a resolution or escalating to the support mailbox."

He added that where the people posting are themselves in the support team or geeks, it should
not suggest that. His words: "that doesn't mean that you can't reply to them because they may be
wearing a different hat or they may be misinformed."

Standing:

- **Separate from the monitor FSM.** Its own service and state. Reason: the FSM is not fit for
  unattended use (Edward, 2026-09-27), so nothing here may rely on it running by itself.
- **Sources are allowlisted, not blocklisted.** `docs/`, the wiki, the code and Discourse. The
  bot holds no read credential for the database, Loki, mail, Sentry or ModTools data. The tests
  built in #2049 prove this for the process it has today.
- **Builder's choice in #2049, reason from its description: at most two clarifying questions,
  and an answer only when it can name the page.** The two-question limit keeps a thread from
  dragging on. The citation rule keeps it from stating policy it cannot source. The two-question limit is open to Edward below.
- **A reply names where it came from.** Reason: a volunteer can check it, and a wrong answer can
  be traced to a page.

## Open questions for Edward

- How do drafts reach ModTools? Recommended: the service posts them to a Go API endpoint with a
  write-only key, and the bot gets no read access to member data. The tables keep one month,
  then a scheduled job deletes them.
- Keep drafts how long? Recommended: 31 days, then delete, matching the one-month context.
- Who posts an approved draft? Recommended: the moderator clicks send, and it posts as AI_Edward.
- How is a poster in the support team or geeks recognised, so no suggestion is made? Recommended:
  by Discourse group.
- Keep the limit of two clarifying questions? Recommended: yes, then escalate to the support
  mailbox, as Edward asked on 2026-12-09.
- Should replies about one member go to the support mailbox? Recommended: yes, with no member
  detail on the forum.
- Build the public open lists page (bugs and suggestions with status) at all? Recommended: no.
  Edward said on 2026-12-09 that this is not a ticketing system. That also means suggestions are
  not routed to the UX ideas generator by this work.
- Do Staff and Discourse Mods stay excluded from what it reads? Recommended: yes, they are
  private categories, and #2049 excludes them by default.
- May it quote the wiki and docs at length, or only link? Recommended: short quotes with the
  link, which is how #2049 names the page.

## External prerequisites

- [ ] The Discourse API key for AI_Edward, read by #2049 from a profile file on Edward's machine.
  Owner: Edward. Whether it is on any other host is unknown.
- [ ] A Claude CLI setup token for the service. Owner: Edward. Same: unknown on any other host.
- [ ] A host to run the service. Owner: Edward. Not chosen.
- [ ] #2049 merged, so the ModTools work builds on it. Owner: Edward (a person merges).

## Tasks

One PR each. Tasks 1 and 2 need #2049 merged. The intake, dialogue, retrieval, replay and
boundary tests are built in #2049 and are not tasks here.

| # | Task | Depends on | Parallel track | Touches |
|---|------|-----------|----------------|---------|
| 1 | ModTools suggested replies: bounded tables and the support view, with send, edit, discard | #2049 merged | A | iznik-server-go, iznik-batch, modtools, discourse-frontline |
| 2 | Discourse search as a source, and the escalation to the support mailbox | #2049 merged | B | discourse-frontline |
| 3 | Ops runbook for running the service | 1, 2 | C | docs |

## Acceptance

- Asked an ambiguous question, the bot asks one clarifying question, and after the answer
  suggests a reply with a citation to a docs page, wiki page or code.
- Asked something it cannot cite, it says so and escalates to the support mailbox.
- Reply wording is fixed text with a chosen list, so a reviewer reads the templates once.
- A moderator opens ModTools support, sees a drafted reply with its source, and can send, edit or
  discard it. Nothing is posted until a person sends it.
- A draft older than 31 days is gone. No draft appears for a post by someone in the support team
  or geeks.
- The bot holds no read credential for the database, mail, Loki, Sentry or ModTools data, and the
  tests fail if one is added.
- A post the service has already written up as a bug report gets no second reply from the
  monitor once #2048 is done.
- The replay over past posts (2,180 posts from ten weeks so far) is run again after the change,
  and the misses are listed.

## Review burden

- PRs: 3 after #2049 merges: ModTools suggested replies, Discourse search plus escalation, and
  the runbook. #2049 itself is one 42-file PR to read first.
- Each UI PR carries: screenshots of the ModTools suggested-replies view.
- Each migration PR carries: raw production SQL in the description (task 1, the bounded tables).
- Docs page(s) to add or update, with `covers:`: `docs/developers/reference/discourse-frontline.md`
  (in #2049); an ops runbook for the service; the moderators docs page for ModTools support.

## Out of scope

- Fixing bugs or opening PRs (the monitor FSM).
- Anything about a specific member or a specific moderation case.
- Replying by email.
- A public list of bugs and suggestions, and any hand-off to the FSM beyond issue #2048.

## Related plans

- `monitor-fsm/README.md` - linked; the question-answering step there stays as it is until issue
  #2048 is done.
- `plans/reports/Multi source support intake design.md` - linked; that is member support, this
  is volunteer questions.
