---
last_reviewed: 2026-12-27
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
  - discourse-frontline/src/llm/factcheck.mjs
  - discourse-frontline/src/kb/index.mjs
  - discourse-frontline/src/kb/code.mjs
  - discourse-frontline/src/run-loop.mjs
  - discourse-frontline/README.md
  - discourse-frontline/test/fixtures/reply_texts.json
  - discourse-frontline/bin/frontline.mjs
  - discourse-frontline/eval/**
  - iznik-server-go/forumreply/**
  - iznik-server-go/test/forumreply_test.go
  - iznik-nuxt3/modtools/components/ModSupportForumReplies.vue
  - iznik-nuxt3/modtools/components/ModSupportForumReply.vue
  - iznik-nuxt3/modtools/components/ModSupportAskHelperModal.vue
  - iznik-nuxt3/modtools/components/ModSupportFaultReply.vue
  - iznik-nuxt3/modtools/components/ModSupportForumReplyResult.vue
  - iznik-nuxt3/modtools/composables/useForumReplySend.js
  - iznik-nuxt3/modtools/composables/useSuggestedReply.js
  - iznik-nuxt3/api/ForumReplyAPI.js
  - iznik-batch/app/Console/Commands/Discourse/PurgeSuggestionsCommand.php
  - iznik-batch/database/migrations/2026_12_09_000001_create_forum_reply_suggestions_table.php
---

# Suggested replies on the volunteer forum (discourse-frontline)

A small service reads new posts on the volunteer forum and drafts a friendly, humble reply for a
few of them. The drafts appear in ModTools, in the **Discourse** tab of the Support page. A
support volunteer reads each one, edits it, and sends or discards it. How to run it and its
settings are in [`discourse-frontline/README.md`](../../../discourse-frontline/README.md). This page
explains how the pieces fit and what must not change.

## What it does and does not do

It does:

- Reply from context: the thread, related posts from the last month, the wiki, the guides in
  `docs/` and a copy of the code.
- Ask a question when a report lacks something, and follow a conversation when the writer answers.
- Say why Freegle does something when volunteers object to it and nobody has given the reason: what it is
  for and what was measured, from [ux-experiments.md](ux-experiments.md) and the guides. It gives the facts and
  does not argue for or against.
- Steer towards a resolution. When a problem needs someone who can see an account, point at the
  support mailbox.
- Raise a fault that nobody has taken up, as a private card for the support volunteers. It carries a
  question to put to the AI Support Helper, which can look at live data.
- Stay silent when a reply would not help: chatter, thanks, a vote, a question meant for other
  volunteers, a topic already answered.

It does not:

- Post to the forum. Only the Go API posts, and only when a person presses Send, or **Post to Discourse** for a fault.
- Keep cases or promises. It is not a ticketing system, and it never says it will come back. A fault
  card has no owner and no history, and is deleted after a month like a suggested reply.
- Reach the production database, logs, error tracking, mail or any member's account.
- Point a writer on the support team or the Geeks at the support mailbox, because they answer it.
  It may still reply to them: they may be asking as the moderator of their own community, or may
  have something wrong.

## The boundary

The service holds no live data. What it does hold is a month of forum posts, and those can name members
and give their id numbers. Email addresses, other than Freegle's own, and phone numbers are masked as a
post is read (`maskContacts` in `src/text.mjs`), so they reach neither the store, the model nor MySQL.
A picture cannot be masked: the model is shown it as it was posted, and it is not kept.
The forum itself is private to volunteers and may hold such details, so the helper never asks for them to
be taken out.

| It can reach | It cannot reach |
|---|---|
| The forum, read only, in categories anybody may read | Private messages and restricted categories |
| The wiki's public API | The database, logs, error tracking, mail |
| A copy of the code and guides exported from the public repository | A repository checkout or any `.env` file |
| Its own SQLite file | Members' accounts, posts and chats |
| The Go API's `/forumreply` routes, through `src/sink.mjs` | Any other Freegle route |

The model works as an agent with read-only tools: `forum_search`, `forum_topic` and `kb_search`
(`src/tools.mjs`), plus `Read`, `Grep` and `Glob` on the exported code tree. A hook in
`src/llm/agent.mjs` confines reads to that tree and refuses `.git` and `.env` paths. The Agent SDK
also attaches any file named as `@path` in what it is given, with no tool call for the hook to see.
`agentEnv` switches that off, and `buildUserMessage` puts a space after each `@` in forum text. The
agent's child process gets a named list of environment variables, never the forum key or the API key.
`test/boundary.test.mjs` fails if the service gains a way to post to the forum, to reach a
database, to call another Freegle route, or to start a program outside `src/kb/code.mjs`.

The question on a fault card is written from forum text and may end up in the AI Support Helper, which
can read live data. So it keeps to the same text rules as a reply and tags nobody, a person reads it on
the card, and nothing is asked until that person presses **Ask the AI Support Helper**.

The container holds the service and nothing else (`discourse-frontline/Dockerfile`): no repository
checkout, no `.env`, a non-root user. The code tree is exported into the state volume at run time.

## How a post flows

The lap is in `src/pipeline.mjs`, and the README lists its steps. In short:

1. The forum's own category list decides what may be read. Only categories the forum does not
   restrict are read, less `FRONTLINE_SKIP_CATEGORIES`.
2. The first lap reads back the last month (`FRONTLINE_RETENTION_DAYS`) and keeps it as context,
   so the helper knows what was said before it started. It looks at none of it.
3. Each new post is kept or set aside by rule (`src/prefilter.mjs`). Only regular, visible posts
   are kept: private messages, posts in categories that are not allowed, whispers, small actions
   such as closing a topic, and posts the forum has hidden or deleted are never stored. A post can
   stop being public after it was read, so once a day the month is listed again and the store
   follows it: what the forum no longer shows to everybody is forgotten, and a suggestion that
   quotes it is withdrawn.
4. A thread is looked at once its newest post has settled (`FRONTLINE_SETTLE_MINUTES`), so a burst
   of replies is read as one, and volunteers have time to answer each other. When the helper's own question
   still stands there, waiting to be sent or sent, it looks after `FRONTLINE_ANSWER_MINUTES` instead at a post by the
   person who was asked, or by the only person to have posted since (`answersTheHelper` in `src/pipeline.mjs`). First the thread is refreshed from the forum: a topic that is gone or
   no longer readable is forgotten, a closed topic is left alone, edited posts are updated, and a post the forum no longer lists
   is deleted if it is gone or hidden. If the forum cannot be reached, or anything unexpected goes
   wrong with the thread, the post counts as an attempt, the error is logged and the lap goes on to
   the next thread. Then a suggestion the service has already deposited for the thread is deposited
   again, unchanged, to learn its state at the API. A reply a volunteer has sent or discarded is
   therefore closed locally and is not shown to the model as still waiting. When the newest
   suggestion the API holds for the thread was discarded by a volunteer, the model is shown it as
   discarded and is told not to offer the same thing again.
5. The writer is classified as support or not: the settings, then the forum's staff flag, then the
   API. If nobody can say, the writer counts as support for that draft, so an unknown writer is
   never sent to the mailbox.
6. One agent run builds the reply from the thread and what the tools find (`src/context.mjs`,
   `src/llm/prompt.mjs`). What a post quotes from another topic is shown above it, marked as quoted, so
   the helper does not repeat what somebody has just pointed out. The pictures in the thread come after
   the words, up to six of them (`src/pictures.mjs`), because a screenshot often holds the post number or the
   error that nobody typed out. The model says which post in the thread its reply answers, so the quote,
   the writer and the support-side check follow that post. It may also decide that a reply already
   waiting for a volunteer should stay, in which case that suggestion is refreshed rather than
   replaced.
   Beside the reply the model may raise a fault. See [Faults](#faults).
7. `src/checks.mjs` tests the draft. Hard failures drop it. Soft ones become warnings the volunteer
   sees.
8. A second agent run tries to prove the draft wrong (`src/llm/factcheck.mjs`). It sees the thread and the draft,
   and not the author's reasons, because somebody who is told why a thing is true tends to agree. A
   statement that is wrong, or that it can find no evidence for, or a draft that would mislead,
   goes back to the author, twice at most. If the last version fails too, no volunteer sees it and what was found
   is kept with the post. The notes beside a reply say how many statements were looked up. A fault is not
   checked: it is a question, and it is never posted. `eval/claims.mjs` measures this check on made-up replies.
9. The suggestion is deposited with the API. A newer one for the same topic replaces an older one of
   the same sort, and a post that is looked at again replaces its own earlier suggestion. When the
   helper account posts in the topic, or the model decides there is nothing to say, an open reply is
   withdrawn. When it decides to say nothing, its reason is kept with the post (`note`) and the
   replay output shows it, so a silence can be judged.

Daily limits on tokens, drafts, and drafts for one topic stop a bad day getting expensive.

In the service a suggestion is `held` (not yet at the API), `deposited`, `closing` (to be
withdrawn, and the API could not be reached, so each lap tries again), `withdrawn`, `replaced` or
`refused` (the API will never take it). The README describes each.

The API's answer to a deposit decides the local state. `Pending` means `deposited`. Any other
state (`Sent`, `Discarded`, `Superseded`, `Sending`) closes the local row as `withdrawn`, with the
API's state as the reason. A permanent refusal of a repeat deposit leaves a `deposited` row as it
is. With an API set up, a `held` row that has not reached it within a day becomes `withdrawn`. With
`FRONTLINE_MODE=off` the process stays up and idle, so a restart policy does not loop, and it
still stops promptly on SIGTERM.

## Faults

Nobody is certain to be reading the forum for faults, so the prompt does not assume that anybody is.
Volunteers often report a problem without saying which member or post it is ("a TN member"). Nobody can
look into that, so the first reply is always a question. It asks which, and for everything else that is
missing, in one go and with a screenshot if there is one. That goes for writers on the support side too.
A fault is not raised until the thread has a particular example.

When a thread reports something going wrong in Freegle, with an example to look at, and nobody in it
has found the cause or passed it to the Geeks, the model raises a fault. It sets `fault` to a question
that makes sense on its own, and `fault_post` to the post that reports it.

- A fault is a row of kind `Fault`, and its `suggestion` is the question. It quotes nothing.
- It has a place of its own. A topic can have one reply and one fault waiting, one post can have both,
  and a newer reply, a withdrawn reply or a post by the helper account leaves the fault alone. In MySQL
  the unique key is the post and `isfault`, which MySQL works out from the kind, so one post can never
  have two replies to send. In the service's store it is the post and `fault`.
- The model is shown a waiting fault and says whether it stays (`keep_fault`). It is taken back when
  somebody in the thread finds the cause or passes it on.
- The API never posts the question. Send on a fault is refused with a 400. A volunteer marks it `Done`,
  discards it, or posts an answer. Each way the model is shown it as settled and does not raise it again.
- **Ask the AI Support Helper** on the card opens a pop-up (`ModSupportAskHelperModal.vue`) and asks the question
  there, as the volunteer has edited it, with a link to the post. No member is chosen, because the question says
  for itself what it is about. The volunteer can ask more in the same conversation or refer it to the Geeks.
  Closing the pop-up keeps the conversation, and the button goes back to it.
- The question also asks for a suggested reply to the person who posted. When an answer has one, **Edit and post**
  appears under it (`ModSupportFaultReply.vue`). It opens the reply in a box, tagged for that person and without the
  sign-off of an email. **Post to Discourse** sends the volunteer's text with the action `Reply`.
- `Reply` goes through the same steps as Send, with these differences. The text must be given, because the
  fault's own text is a question. Nothing is quoted. A topic that has been quiet for two days gives a warning that the
  volunteer can go past, because looking into a fault can take longer than that. The row ends as `Done` and not
  `Sent`, with the reply and its post id, because `Done` is what the service reads as settled.
  As with any post by the helper account, a suggested reply still waiting in the topic is then withdrawn.
- The reply is taken only from a blockquote straight after a **Suggested reply** heading (`useSuggestedReply.js`). The
  rest of an answer is analysis for the volunteer and may hold member details, so anything else gets no button.

A reply is only for a thread that is still going. The prompt tells the model to stay quiet once the moment
has passed, such as an event that is over. The service takes a waiting reply back once its thread has been
quiet for `FRONTLINE_FRESH_HOURS`. The API refuses to send a suggested reply to a thread quiet for two days, in case the
service is not running. A fault stays, because it still needs looking into.

A post that has waited longer than `FRONTLINE_FRESH_HOURS`, because the model could not be reached, gets
no reply. A fault in it is still raised.

## Where suggestions live and for how long

- **MySQL:** the `forum_reply_suggestions` table, written only by the Go API
  ([`iznik-server-go/forumreply`](../../../iznik-server-go/forumreply/forumreply.go)). One row per
  post looked at, kept 31 days. Its status is `Pending` (waiting for a person), `Sending` (a send
  has started, or its outcome is unknown), `Sent`, `Discarded` (by a person), `Done` (a fault a person
  has dealt with) or `Superseded`
  (replaced by a newer suggestion for the topic, or withdrawn because the conversation moved on).
  The batch command `discourse:purge-suggestions` deletes older rows daily
  (`PurgeSuggestionsCommand.php`, retention in the `forum_helper` block of `config/freegle.php`).
- **The service's SQLite file** in the state volume: the last month of posts, its suggestions and
  its token use. `FRONTLINE_RETENTION_DAYS` bounds it, and the service prunes it once a day.

Nothing is kept longer than 31 days in either place.

## The text rules

The same rules run in the service (`src/checks.mjs`) when it drafts, in the API
(`iznik-server-go/forumreply/rules.go`) when it keeps a suggestion, and again when a person presses
Send. The text is normalised first: line endings, invisible characters and odd space characters
are tidied and the ends are trimmed, and the tidied text is what is stored and posted. Then the
first failing rule refuses it. In words, the text must not be empty or too long, hold HTML, a
character written as a code (`&#64;`), forum markup, images or reference-style links, or link anywhere but the forum, the wiki, the Freegle and
ModTools sites and the project's repository. That covers links with or without a scheme, bare
domains, and protocol-relative links. It must not name an email address other than a Freegle one,
hold a phone number, or tag anybody with `@` who has not posted in the topic. The patterns are in the two source
files. They are tested against one shared set of cases, `reply_texts.json`, kept as a copy in
`discourse-frontline/test/fixtures` and another in `iznik-server-go/forumreply/testdata`. Both
sides must pass every case, and `test/boundary.test.mjs` fails if the copies differ.

## Who a reply tags

A tag (`@` and a forum name) is what tells somebody that they have been answered, so a reply starts with one
for the writer it answers. It tags anybody else in the thread that it speaks to, and nobody that it only
mentions. The prompt asks for this. If the model leaves out the writer, `tagWriter` in `src/checks.mjs` puts the
tag in.

A tag for a group would reach everybody in it, so only people who have posted in the topic can be tagged:

- The service allows the writers of the posts it holds from the topic, less the helper and the forum's own
  accounts. It sends that list with the suggestion, as `people`.
- At deposit the API allows those and the writer of the post answered. An older service that sends no list can
  still tag the writer.
- At Send the API allows the writer, anybody the suggestion tagged, and everybody the forum shows in the
  topic when it is checked. So a volunteer can add a tag for one of them.

A fault tags nobody.

## How Send works, and why a reply is never posted twice

ModTools calls `PATCH /forumreply` with the volunteer's text. The Go API, in order:

1. Checks the volunteer has the Support or Admin role.
2. Normalises the text and checks it with the rules above. Text that fails is not posted. Who it tags is
   judged after step 4, once the forum has said who is in the topic.
3. Checks the forum is set up for posting. If not, the volunteer is told to copy the text.
4. Asks the forum about the topic, as the helper account. If it cannot tell, nothing is posted
   (a volunteer may send anyway on a first attempt, but never on an unconfirmed one). If the topic
   is closed or archived, nothing is posted. If newer posts have arrived since the suggestion was
   made, nothing is posted and the volunteer is told how many. If nobody has posted for two days
   (`maxQuiet`), nothing is posted and there is no way round it. They can send over new posts, which covers
   that many new posts and no more: if others have arrived meanwhile, they are told again.
5. Claims the row with a single conditional update, `Pending` to `Sending`. Only one request wins.
6. Posts to the forum as the helper account, quoting the post it answers. The forum gives all our keys one
   allowance of requests, so it may answer 429 and say how many seconds to wait. It has then done nothing, so
   the API waits and asks again, for up to 12 seconds (`askForum`), and after that says Discourse is busy. Then it marks the row
   `Sent` with the forum's post id. If the forum refuses with a 4xx, the row goes back to `Pending`
   and the reason is shown, and logged. If the forum accepts the reply but holds it for a moderator to approve,
   the row is `Sent` with no post id and a reason that says so, because sending it again would leave
   two to approve.

If the outcome is unknown (the connection dropped, the forum answered 5xx), the row stays in
`Sending` and ModTools says so. Send is not offered again for a minute. After that the API looks in
the topic for a post by the helper account made after the suggestion's last post and no earlier
than the attempt, that no other row has already recorded. While another row of the topic has no post recorded, because
it is being sent or the forum held it for approval, nothing is decided. If it finds one, the row is marked
`Sent` with that post's id and nothing is posted. If the topic cannot be read, nothing is posted.
A second volunteer pressing Send on a row already `Sent` or being sent is told who got there
first.

## The support-team-or-Geeks rule

A writer who is on the support team or the Geeks is never pointed at the support mailbox. It is
enforced three times, because the model may ignore the prompt:

- The prompt tells the model who the writer is.
- `src/checks.mjs` drops a draft for such a writer that names the mailbox, in the address or in
  words that send someone to the support team.
- The Go API refuses the same text at deposit and at Send.

When the reply answers a post by someone other than the post looked at, either writer being on the
support side keeps the mailbox out.

Who counts is decided by `FRONTLINE_TEAM` in the service, then the forum's own staff flag, then the
API's answer to `GET /forumreply/poster`. The API links the forum user to the Freegle account and
says yes for the Support and Admin roles and for members of the Freegle teams named in
`FORUM_HELPER_TEAMS` (default: Support and Geeks). It says "unknown" when it cannot tell.

The API makes the same lookup when a suggestion is deposited, from the writer's forum id, and keeps the
Freegle account in `authorid`. The list never shows the account. It only says `mine` when the person
looking wrote the post, since most of the people who can send a reply also write on the forum.

## What the ModTools tab shows

The number waiting shows as a blue count beside **Support** in the ModTools menu, for Support and Admin
(`forumreplies` in the session's work counts), so nobody has to open the tab to find out. It is not part
of the total that asks for a moderator's attention.

`ModSupportForumReplies.vue` lists suggestions waiting, or the last month, 50 at a time, and says
when the helper last looked at the forum, with a warning after half an hour of silence. Each
card (`ModSupportForumReply.vue`) shows the topic, the writer and an extract of the post, the
short quote that the reply will carry, how many later posts there were when it was written, the
reply in a box to edit, the helper's note, its sources and any warnings. It offers Send (when the
API can post), Discard and Copy. A reply to the volunteer's own post says so and offers no Send, which
is left to somebody else. A fault offers Ask the AI Support Helper, Done, Discard and Copy, and its pop-up offers
Edit and post.

A card leaves the Waiting list as soon as it is finished with, and the waiting count drops by one. A line above
the list says that a reply was sent, with a link to it. The same happens if the API refuses a Send or Discard because another volunteer
has already sent or discarded the suggestion, or it has been replaced or is gone: the line then gives
the API's message. The card tells those
refusals by the opening words of the message (`conflictMessage` in `forumreply.go`). Any other
refusal, such as one saying someone is sending it at that moment, shows the message and leaves the
card as it is.

## Running and evaluating it

- Unit tests: `discourse-frontline/check.sh`. No network, no model and nothing installed.
- The Go routes: `iznik-server-go/test/forumreply_test.go`, run through the status API.
- The made-up threads in `eval/golden.mjs` go through the real model with
  `node bin/frontline.mjs eval`. It costs tokens, so it is run by hand.
- `replay` runs an archive of past posts through the same lap on a simulated clock, with no API
  and no live forum, then `eval/cases.mjs` turns the output into cases a person can judge.
- In a container it is the `discourse-frontline` service in `docker-compose.yml`, profile
  `forum-helper`, which is never part of a development or CI stack. With the profile on and
  `FRONTLINE_MODE=off` it syncs nothing, reads nothing and drafts nothing. It is given two minutes
  to stop so that a lap in progress finishes. The environment names are in
  [deployment-switches.md](deployment-switches.md).
- The settings live in two places on live, because the Go API runs on the database nodes and the
  service runs on the Docker host. The API's (`FORUM_HELPER_KEY`, the `DISCOURSE_*` settings and
  `FORUM_HELPER_TEAMS`) go in each node's API `.env`. The service's (`FRONTLINE_*`,
  `FORUM_HELPER_KEY` and `DISCOURSE_HELPER_USERNAME`) go in the Docker host's `.env`. The key
  must be the same in both. The service reaches the API at `FREEGLE_API_URL`, the address the AI
  Support Helper already uses, unless `FRONTLINE_API_URL` says otherwise.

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
  `reply_texts.json` in both places; the boundary test compares the copies byte for byte, and the
  Go tests and the service tests each run every case.
- **The service and the API must name the same forum account.** `FRONTLINE_BOT_USERNAME` (the
  service) and `DISCOURSE_HELPER_USERNAME` (the API) are set in two places. The service knows the
  helper's own posts only by the first, and the API posts as the second. If they differ, a sent
  reply is stored as an ordinary waiting post, may be answered, and does not withdraw open
  suggestions. Compose lets the first follow the second when it is left blank.
- **Never repeat an attempt whose outcome is unknown** until the topic has been checked.
- **Keep the 31 days.** A new table or file for this feature needs a purge, and a test of it.
- **Do not turn it into a ticketing system.** No case ids, no owners, no follow-up promises, no reminders.
- **Do not tell the model that somebody reads the forum for faults.** It stays silent on every clear
  report if it believes that.
- **A fault and a reply never end each other.** Anything that closes or replaces a suggestion says which
  sort it means (`only` on the withdraw route, `fault` in the store).
- **Swagger.** The six routes are described in `iznik-server-go/swagger/swagger.go`; regenerate
  `swagger.json` from a current build, not from an older container image.
