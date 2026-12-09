---
last_reviewed: 2026-12-09
owner: Freegle dev team
covers:
  - discourse-frontline/Dockerfile
  - discourse-frontline/entrypoint.sh
  - discourse-frontline/src/pipeline.mjs
  - discourse-frontline/src/prefilter.mjs
  - discourse-frontline/src/context.mjs
  - discourse-frontline/src/tools.mjs
  - discourse-frontline/src/checks.mjs
  - discourse-frontline/src/sink.mjs
  - discourse-frontline/src/db.mjs
  - discourse-frontline/src/discourse.mjs
  - discourse-frontline/src/config.mjs
  - discourse-frontline/src/llm/agent.mjs
  - discourse-frontline/src/llm/prompt.mjs
  - discourse-frontline/src/kb/index.mjs
  - discourse-frontline/src/kb/code.mjs
  - discourse-frontline/bin/frontline.mjs
  - discourse-frontline/eval/**
  - iznik-server-go/forumreply/**
  - iznik-server-go/test/forumreply_test.go
  - iznik-nuxt3/modtools/components/ModSupportForumReplies.vue
  - iznik-nuxt3/modtools/components/ModSupportForumReply.vue
  - iznik-nuxt3/api/ForumReplyAPI.js
  - iznik-batch/app/Console/Commands/Discourse/PurgeSuggestionsCommand.php
  - iznik-batch/database/migrations/2026_12_09_000001_create_forum_reply_suggestions_table.php
---

# Suggested replies on the volunteer forum (discourse-frontline)

A small service reads new posts on the volunteer forum and drafts a friendly, humble reply for a
few of them. The drafts appear in ModTools, in the **Forum replies** tab of the Support page. A
support volunteer reads each one, edits it, and sends or discards it. How to run it and its
settings are in [`discourse-frontline/README.md`](../../../discourse-frontline/README.md). This page
explains how the pieces fit and what must not change.

## What it does and does not do

It does:

- Reply from context: the thread, related posts from the last month, the wiki, the guides in
  `docs/` and a copy of the code.
- Ask a question when a report lacks something, and follow a conversation when the writer answers.
- Steer towards a resolution. When a problem needs someone who can see an account, point at the
  support mailbox.
- Stay silent when a reply would not help: chatter, thanks, a vote, a question meant for other
  volunteers, a topic already answered.

It does not:

- Post to the forum. Only the Go API posts, and only when a person presses Send.
- Keep cases, reports or promises. It is not a ticketing system, and it never says it will come
  back.
- Reach the production database, logs, error tracking, mail or any member's account.
- Point a writer on the support team or the Geeks at the support mailbox, because they answer it.
  It may still reply to them: they may be asking as the moderator of their own community, or may
  have something wrong.

## The boundary

The service holds no live data, so there is nothing for a hostile post to steal.

| It can reach | It cannot reach |
|---|---|
| The forum, read only, in categories anybody may read | Private messages and restricted categories |
| The wiki's public API | The database, logs, error tracking, mail |
| A copy of the code and guides exported from the public repository | A repository checkout or any `.env` file |
| Its own SQLite file | Member data |
| The Go API's `/forumreply` routes, through `src/sink.mjs` | Any other Freegle route |

The model works as an agent with read-only tools: `forum_search`, `forum_topic` and `kb_search`
(`src/tools.mjs`), plus `Read`, `Grep` and `Glob` on the exported code tree. A hook in
`src/llm/agent.mjs` confines reads to that tree and refuses `.git` and `.env` paths. The agent's
child process gets a named list of environment variables, never the forum key or the API key.
`test/boundary.test.mjs` fails if the service gains a way to post to the forum, to reach a
database, to call another Freegle route, or to start a program outside `src/kb/code.mjs`.

The container holds the service and nothing else (`discourse-frontline/Dockerfile`): no repository
checkout, no `.env`, a non-root user. The code tree is exported into the state volume at run time.

## How a post flows

The lap is in `src/pipeline.mjs`, and the README lists its steps. In short:

1. The forum's own category list decides what may be read. Only categories the forum does not
   restrict are read, less `FRONTLINE_SKIP_CATEGORIES`.
2. Each new post is kept or set aside by rule (`src/prefilter.mjs`). Private messages and posts in
   categories that are not allowed are never stored.
3. A thread is looked at once its newest post has settled (`FRONTLINE_SETTLE_MINUTES`), so a burst
   of replies is read as one.
4. The writer is classified as support or not: the settings, then the forum's staff flag, then the
   API. If nobody can say, the writer counts as support for that draft, so an unknown writer is
   never sent to the mailbox.
5. One agent run builds the reply from the thread and what the tools find (`src/context.mjs`,
   `src/llm/prompt.mjs`).
6. `src/checks.mjs` tests the draft. Hard failures drop it. Soft ones become warnings the volunteer
   sees.
7. The suggestion is deposited with the API. A newer one for the same topic replaces an older one.
   When the helper account posts in the topic, or the model decides there is nothing to say, an
   open suggestion is withdrawn.

Daily limits on tokens, drafts, and drafts for one topic stop a bad day getting expensive.

## Where suggestions live and for how long

- **MySQL:** the `forum_reply_suggestions` table, written only by the Go API
  ([`iznik-server-go/forumreply`](../../../iznik-server-go/forumreply/forumreply.go)). One row per
  post looked at, kept 31 days. The batch command `discourse:purge-suggestions` deletes older rows
  daily (`PurgeSuggestionsCommand.php`, retention in the `forum_helper` block of
  `config/freegle.php`).
- **The service's SQLite file** in the state volume: the last month of posts, its suggestions and
  its token use. `FRONTLINE_RETENTION_DAYS` bounds it, and the service prunes it once a day.

Nothing is kept longer than 31 days in either place.

## How Send works, and why a reply is never posted twice

ModTools calls `PATCH /forumreply` with the volunteer's text. The Go API, in order:

1. Checks the volunteer has the Support or Admin role.
2. Checks the text again with the same rules as the service (`forumreply/rules.go`, and
   `src/checks.mjs`). Both read one shared fixture, `reply_texts.json`, so a draft that passes in
   one passes in the other. Text that fails is refused.
3. Checks the topic is open and that no new posts have arrived since the suggestion was made. If
   some have, nothing is posted and the volunteer is told how many. They can send anyway.
4. Claims the row with a single conditional update, `Pending` to `Sending`. Only one request wins.
5. Posts to the forum as the helper account, then marks the row `Sent` with the forum's post id.

If the outcome is unknown (the connection dropped, the forum answered 5xx), the row stays in
`Sending`, ModTools says so, and the post is not repeated. Before any later attempt the API looks
in the topic for a post by the helper account made after the suggestion was written. If it finds
one, the row is marked `Sent` with that post's id and nothing is posted. A second volunteer pressing Send on a row already `Sent` or being sent is told who
got there first.

## The support-team-or-Geeks rule

A writer who is on the support team or the Geeks is never pointed at the support mailbox. It is
enforced three times, because the model may ignore the prompt:

- The prompt tells the model who the writer is.
- `src/checks.mjs` drops a draft for such a writer that names the mailbox.
- The Go API refuses the same text at deposit and at Send.

Who counts is decided by `FRONTLINE_TEAM` in the service, then the forum's own staff flag, then the
API's answer to `GET /forumreply/poster`. The API links the forum user to the Freegle account and
says yes for the Support and Admin roles and for members of the Freegle teams named in
`FORUM_HELPER_TEAMS` (default: Support and Geeks). It says "unknown" when it cannot tell.

## Running and evaluating it

- Unit tests: `discourse-frontline/check.sh`. No network, no model and nothing installed.
- The Go routes: `iznik-server-go/test/forumreply_test.go`, run through the status API.
- The made-up threads in `eval/golden.mjs` go through the real model with
  `node bin/frontline.mjs eval`. It costs tokens, so it is run by hand.
- `replay` runs an archive of past posts through the same lap on a simulated clock, with no API
  and no live forum, then `eval/cases.mjs` turns the output into cases a person can judge.
- In a container it is the `discourse-frontline` service in `docker-compose.yml`, profile
  `forum-helper`, which is never part of a development or CI stack. With the profile on and
  `FRONTLINE_MODE=off` it does nothing. The environment names are in
  [deployment-switches.md](deployment-switches.md).

## Rules that are easy to break

- **No code in `discourse-frontline/src` or `bin` may send a POST, PUT or DELETE to the forum.**
  Posting belongs to `forumreply.go` alone.
- **The service's only Freegle calls are `/forumreply` routes, in `src/sink.mjs`.** Do not give
  it a database string, a log address or a token for anything else.
- **The model's tools stay read-only.** A new tool needs a test in `test/tools.test.mjs` and
  `test/boundary.test.mjs`.
- **Restricted categories and private messages are never stored.** The allowlist is built from the
  forum's own category list; an empty list is refused rather than treated as "everything".
- **The text rules exist twice, in JavaScript and Go, and must agree.** Change
  `reply_texts.json` in both places and the boundary test compares them byte for byte.
- **Never repeat an attempt whose outcome is unknown** until the topic has been checked.
- **Keep the 31 days.** A new table or file for this feature needs a purge, and a test of it.
- **Do not turn it into a ticketing system.** No case ids, no follow-up promises, no reminders.
- **Swagger.** The six routes are described in `iznik-server-go/swagger/swagger.go`; regenerate
  `swagger.json` from a current build, not from an older container image.
