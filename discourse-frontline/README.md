# discourse-frontline

A helper for the volunteer forum. It reads new Discourse posts, and for the few that a reply
would help, drafts one. The drafts appear in ModTools, in the **Discourse** tab of the
Support section. A support volunteer reads each one, changes it or throws it away, and sends it
from there. Nothing is posted until a person says so, and this service has no way to post.

It also raises faults. When a thread reports something going wrong in Freegle and nobody has taken it
up, a private card appears in the same tab with a question for the AI Support Helper, which can look at
live data. That card is never posted. A volunteer asks the question, and marks the card as done.

It is not a ticketing system. It keeps the last month of the forum as context and nothing more:
no cases, no promises to come back, and a fault card goes after a month like anything else. It can ask a question and follow a conversation,
and when something needs a person who can see an account, it steers the writer to the support
mailbox. It does not do that for a writer on the support team or the Geeks, who answer the
mailbox. They may still get a reply, because they may be asking as the moderator of their own
community, or may have something wrong.

## What it can reach

| Reads | Never reads |
|---|---|
| The forum, with a read-only key, in the categories anybody may read | Private messages and restricted categories |
| The volunteer wiki (public API) | The production database |
| `docs/` and a copy of the code, exported from the public repository | Logs, error tracking, mail |
| Its own SQLite file: the last month of posts, its suggestions, its usage | Member accounts, posts and communities on Freegle |

Forum posts are not free of personal details. Volunteers name members, give their ids and sometimes
paste their addresses. Email addresses (other than our own) and phone numbers are masked as a post is
read, before it is stored or shown to the model (`maskContacts` in `src/text.mjs`). A picture cannot be
masked. The model is shown it as it was posted, it is not stored, and the model is told never to repeat a
contact detail from one. Names and id numbers
stay: they are part of what is being asked about.

The only thing it sends anywhere is to the Freegle API's `/forumreply` routes, in
`src/sink.mjs`: a suggestion, the withdrawal of one, a question about whether a forum user is on
the support team, and a heartbeat saying that it is alive. The API checks the text again before
it keeps a suggestion and again before a person's Send posts it.

The model works as an agent with read-only tools: `forum_search`, `forum_topic` and `kb_search`
(`src/tools.mjs`), and `Read`, `Grep` and `Glob` on the exported code tree. Every other built-in
tool is absent and refused by name. A hook confines reads to the code tree and refuses `.git`
and `.env` paths. The SDK would also attach any file that a post names as `@path`, without a tool
call, so that is switched off in its environment and an `@` in forum text is followed by a space
before the model is given it. The agent's child process gets a named list of environment variables,
never the forum key or the API key. Text from a hostile post can make a draft wrong, and that is all
it can do: `src/checks.mjs` tests the draft, a second run tries to prove it wrong, the API tests it again, and a
person reads it.

Nothing is kept longer than 31 days, in this store or in the API's table.

## How a post is handled

A lap does these in order (`src/pipeline.mjs`). Every forum read waits out a rate limit for as
long as the forum asks (the `Retry-After` header, or `extras.wait_seconds` in the answer), up to a
minute at a time and four times, before it counts as a failure (`src/discourse.mjs`).

1. **Categories.** The forum's own category list, refreshed daily. Only categories the forum does
   not restrict are read, less any named in `FRONTLINE_SKIP_CATEGORIES`. Also once a day, the month
   is listed again: a stored post that has since been deleted, hidden, unlisted or moved to a
   private category is forgotten, any suggestion that quotes it is withdrawn, and an edited post
   gets its new words. If the forum lists nothing or cannot be reached, nothing is forgotten and
   the next lap tries again.
2. **Loose ends.** Suggestions that must be withdrawn but could not be (state `closing`) are
   tried again. An open reply in a topic where the helper account has posted since it was
   written is withdrawn. A fault is not: a reply about something else does not settle it. An open reply
   whose thread has been quiet for `FRONTLINE_FRESH_HOURS` is withdrawn too, so that a volunteer is not
   offered a reply to a thread that is over. With an API set up, a held suggestion that has not reached it within a day is given up
   (`withdrawn`, "Not deposited within a day"). Younger held suggestions that could not be deposited earlier are tried again:
   a refusal the API will never change (a 4xx other than 408 and 429) marks the suggestion
   `refused` and the retry carries on to the next; a transport error, 408, 429 or a 5xx stops it
   until the next lap.
3. **The first lap** primes the month. With no cursor yet, it reads back every post newer than
   `FRONTLINE_RETENTION_DAYS` (newest pages first, at most 100 pages), keeps the storable ones as
   context (the helper's own as `own`), and starts the cursor at the newest post. Nothing is
   looked at on that lap.
4. **Read.** Each post after the cursor is kept or set aside by rule (`src/prefilter.mjs`) and
   the cursor moves past it, one transaction a post. Only regular posts are ever kept: a private
   message, a post in a category that is not allowed, a whisper, a small action ("closed the
   topic") and a post the forum has hidden or deleted are never stored. The helper's own posts are
   kept as context, and so are system posts, a post with neither words nor a picture, a short post that only says
   the problem is fixed or only says thanks (one that also asks something, or sounds like a fault,
   is looked at), a post of three words or fewer with no picture and no sign of a fault, and posts
   older than `FRONTLINE_FRESH_HOURS`. Everything else
   waits, whoever wrote it. While the helper has posted in a topic, or a reply of its is waiting
   for a volunteer, even a short post may be an answer and is looked at. When the helper account
   posts in a topic with an open reply, that reply is over and is withdrawn.
5. **Look.** A thread is looked at once its newest post is `FRONTLINE_SETTLE_MINUTES` old, so a
   burst of replies is read as one. When the last thing the helper did there was ask a question, and it is
   waiting to be sent or has been sent, `FRONTLINE_ANSWER_MINUTES` is enough for a post by the person who
   was asked, or by the only person to have posted since: they are waiting for the helper, not for each
   other. The newest waiting post is the one looked at, with the thread
   so far; older waiting posts are marked merged. The daily limits come first: tokens, drafts, and
   drafts for one topic. Then the thread is brought up to date from the forum: a topic that is
   gone, is not a regular one or has left the readable categories is forgotten (its posts and
   search rows are deleted and its open suggestions withdrawn) and is not looked at; a closed or
   archived topic is not looked at either, since no reply could be sent to it; otherwise
   each post the forum returns is refreshed (a post not yet read is left for the read step), and a
   post the forum no longer lists is asked for by number, and forgotten if it is gone or hidden.
   If the forum cannot be reached the post counts as an attempt. An unexpected error while looking
   at one thread is logged, counts as an attempt for its post, and the lap goes on to the next thread.
   If a suggestion for the thread is `deposited`, it is deposited again unchanged first, to learn
   what the API holds: a reply a volunteer has sent or discarded is closed here and is not shown to
   the model as waiting.
6. **Who is the writer?** The settings, then the forum's own staff flag, then the API's answer
   (kept for 7 days). If nobody can say, the writer counts as support for this draft only, so
   that an unknown writer is never pointed at the mailbox.
7. **One agent run** (`src/llm/agent.mjs`). The model sees the date, the category and title, a
   note on the writer, how often the helper has replied, the thread (each post labelled `helper`,
   `writer`, `team` or `other`), related posts from the last month, the topics active this month,
   a reply that is already waiting for a volunteer or one a volunteer discarded (if there is
   one), the same for a fault, and the post
   (`src/context.mjs`, `src/llm/prompt.mjs`). A post that quotes another topic, or a post the thread
   does not show, has those words above it, marked as quoted. After the words come the pictures in the
   thread (`src/pictures.mjs`), each under the number of its post: at most six, those of the post itself
   first and then the newest. They are fetched from the forum's own uploads and nowhere else. A post with one
   that is not shown says so, and a run that failed is tried again without any. The model may look things up. It returns a
   form: a reply or
   none, `answers` (the number of the post in the thread the reply answers, or null for the post
   looked at), `keep_waiting` (see below), a fault or none, with `fault_post` and `keep_fault`, a kind, notes for the reviewer, sources and a
   confidence. A run that fails still counts its tokens towards the day's limit.
8. **Which post is answered.** When `answers` names a stored post in this thread that the helper
   did not write, that post supplies the quote, writer, excerpt and post number and is the one
   checked for the support side; anything else falls back to the post looked at. If the two have
   different writers, either being on the support side keeps the mailbox out of the reply.
9. **Checks** (`src/checks.mjs`, the same rules as the API's: the shared cases are in
   `test/fixtures/reply_texts.json`). The text is first normalised (line endings, invisible
   characters, odd spaces, the ends trimmed; for style, dashes become commas and blank runs
   shrink), and the normalised text is what is stored and posted. Hard failures drop the draft:
   too long, markup, a reference-style link, a link or a bare domain anywhere not listed, an
   address that is not ours, a tag (`@name`) for anybody who has not posted in the topic, a phone number,
   the mailbox for a support writer. Forum
   markup means a real tag in square brackets (`[quote]`, `[url=...]`, `[poll type=multiple]`),
   not a markdown link label or ordinary words in brackets. A closing tag of any name
   (`[/quote]`, `[/ul]`) is always markup, since the forum shows no tag without one.
   Bare domains are read label by label, so `evil.com.deals` is refused and `post.Then` is not.
   Every format character that is invisible is removed, and a `%` that is not followed by two hex
   digits, or a control character, makes a link unacceptable. Soft
   ones become warnings the reviewer sees: a link the service did not build, a
   promise, a stock phrase, a file name, a long number that is not part of a link. A fault's question
   keeps to the same hard rules, since it was written from forum text.
10. **Fact check** (`src/llm/factcheck.mjs`). A separate run, with the same tools and twice the steps, is shown the thread
    and the reply and asked to prove it wrong. It is not shown the author's notes or sources. It lists every
    statement of fact as right, usually right, wrong or unproven, with what it read, and says if a reader would be
    misled. One that is right with an exception is let through, and the exception goes in the volunteer's notes. A statement it can find no evidence for counts against the reply, and so does one that is wrong
    but says it is unsure. If anything is found, the author is shown it and writes the reply again, twice at most, and each
    new version goes through steps 8 to 10 afresh. If the last one fails too the draft is dropped as
    `dropped:unproven`, with what was found kept on the post (`note`) and logged (`fact-check-failed`). The
    volunteer sees a line in the notes saying how many statements were looked up, and what was wrong with an
    earlier version. A check that cannot be made is not a pass: the post counts as an attempt, or waits
    if the model cannot be reached. A fault is not checked, since it is a question that is never posted, and it is
    raised whatever happens to the reply.
11. **Deposit.** The suggestion is stored as `held` (a post that already has a suggestion row has
    it replaced, so a post read again after `backfill` is looked at normally), then deposited with
    the API. The API's answer decides the state: `Pending` is `deposited`; anything else (sent,
    discarded, superseded, sending) closes the row as `withdrawn` with the reason "Freegle: <state>".
    A newer suggestion for the topic replaces an older one of the same sort: a reply replaces a reply
    and a fault a fault, and a topic can have one of each waiting. If the model finds
    nothing to say, or the draft is dropped, an open reply for the topic is withdrawn, unless
    the model returned no reply with `keep_waiting` true: then it stays, its last post number is
    raised to the newest post and it is deposited again (the API updates it in place). If the API
    refuses that re-deposit for good, the row stays `deposited`, so it can still be withdrawn.
    When the model stays quiet, its reason is kept on the post (`note`, up to 500 characters) and
    the replay output carries it as `notes`. A waiting fault is kept or taken back in the same way, by
    `keep_fault`. One that a volunteer has marked as done or discarded is shown to the model as settled,
    so that it is not raised again.

A suggestion is in one of these states: `held` (not at the API yet), `deposited`, `closing` (to
be withdrawn, and the API could not be reached; each lap tries again, and the reason is kept),
`withdrawn`, `replaced`, or `refused` (the API will never take it; the reason is kept and it is
not retried). `status` and `drafts` show them.

If the model cannot be reached (login, quota, network), the lap stops and the post is not counted
as tried, though any tokens the run had used by then count towards the day's limit. A post that has
waited longer than `FRONTLINE_FRESH_HOURS` by the time the model is back gets no reply, and a fault in
it is still raised. If a run goes wrong for one post, it counts as an attempt, and the third sets the post
aside as `error`.

At the end of every lap after the first the service sends a heartbeat. ModTools shows when the helper last looked
at the forum, and warns if it has been silent for half an hour.

## Settings

All are environment variables, read once at start (`src/config.mjs`). An empty value means the default. There is no setting for a
database, a log store, an error tracker or any Freegle API path other than `/forumreply`.

| Variable | Default | Meaning |
|---|---|---|
| `FRONTLINE_MODE` | `suggest` | `suggest`, or `off` to do nothing (the process stays up and waits to be stopped). Empty means `suggest`; anything else is refused |
| `FRONTLINE_STATE_DIR` | `./state` | Where the SQLite file and the code clone live |
| `DISCOURSE_URL` | `https://discourse.ilovefreegle.org` | The forum |
| `FRONTLINE_DISCOURSE_KEY` or `FRONTLINE_PROFILE_PATH` | | A read-only forum key, or a user API key profile. Use one that belongs to an ordinary account and not to staff: the forum then leaves out whispers and private categories itself, before any rule here is needed |
| `FRONTLINE_DISCOURSE_KEY_HEADER` | `Api-Key` | `User-Api-Key` for a key a user granted |
| `FRONTLINE_DISCOURSE_USER` | | The username an all-users key is used as |
| `FRONTLINE_BOT_USERNAME` | | The helper account on the forum: its posts are our own replies |
| `FRONTLINE_TEAM` | | Extra forum usernames to treat as support or Geeks |
| `FRONTLINE_SKIP_CATEGORIES` | none | Category ids never read, on top of the restricted ones |
| `FRONTLINE_API_URL`, `FRONTLINE_API_KEY` | | The Freegle API and the helper's key. Without both, suggestions stay in the local store as `held`, for `frontline drafts` to show, and are never given up for being old |
| `FRONTLINE_SUPPORT_ADDRESS` | `support@ilovefreegle.org` | The mailbox |
| `FRONTLINE_MODEL` | `claude-opus-5-5` | The model |
| `FRONTLINE_EFFORT` | `medium` | Reasoning effort |
| `FRONTLINE_MAX_TURNS` | 16 | Most turns in one run |
| `FRONTLINE_WIKI_API`, `FRONTLINE_WIKI_BASE` | the Freegle wiki | Where the wiki is read |
| `FRONTLINE_DOCS_DIRS` | members and moderators guides in the code tree | Guide folders to index |
| `FRONTLINE_DOCS_BASE` | the repository's docs on GitHub | Prefix for guide links |
| `FRONTLINE_CODE_DIR` | `<state>/code` | The exported code tree the agent may read |
| `FRONTLINE_CODE_REPO`, `FRONTLINE_CODE_PATHS` | the public repository, the three code folders and the guides | What is cloned and exported |
| `FRONTLINE_RETENTION_DAYS` | 31 | Posts, suggestions and usage older than this are deleted |
| `FRONTLINE_SETTLE_MINUTES` | 60 | A thread is looked at once its newest post is this old. Volunteers usually answer each other within the hour |
| `FRONTLINE_ANSWER_MINUTES` | 5 | The same, in a thread where the helper's own question still stands. Long enough for an answer that comes in several posts. Never longer than `FRONTLINE_SETTLE_MINUTES` |
| `FRONTLINE_FRESH_HOURS` | 48 | Older unread posts are kept as context and not looked at. A post read in time but looked at later than this gets no reply, only a fault card if it reports one. A waiting reply is taken back once its thread has been quiet this long |
| `FRONTLINE_LAP_SECONDS` | 300 | Time between laps for `run` |
| `FRONTLINE_MAX_POSTS_PER_LAP` | 200 | Posts read in one lap |
| `FRONTLINE_MAX_DRAFTS_PER_DAY`, `FRONTLINE_MAX_DRAFTS_PER_TOPIC_DAY` | 30, 3 | Daily draft limits |
| `FRONTLINE_MAX_TOKENS_PER_DAY` | 2000000 | Daily token limit; a lap stops when it is reached |
| `FRONTLINE_MAX_TOKENS_PER_POST` | 750000 | No run is started for a post that has used this many tokens, over all its attempts: it is dropped as `dropped:over-budget` |

The model's own login comes from the machine (`claude` login) or from `CLAUDE_CODE_OAUTH_TOKEN`,
`ANTHROPIC_API_KEY` and `ANTHROPIC_BASE_URL` in the environment.

## Running it

Needs Node 22.13 or later (it uses the built-in SQLite).

```sh
npm ci                                  # the Agent SDK and zod; the tests do not need them
node bin/frontline.mjs sync             # code tree, docs index, wiki index, category list
node bin/frontline.mjs lap              # the first lap reads the last month as background and looks at nothing
node bin/frontline.mjs backfill 100     # optional: read the last 100 posts again as if new, to try it
node bin/frontline.mjs lap              # one lap
node bin/frontline.mjs run              # sync now and every 6 hours, a lap every FRONTLINE_LAP_SECONDS
```

Sync the code first: the docs index is read from the exported code tree. The first lap reads back
the last month as context and looks at none of it; from then on only new posts are looked at.
`FRONTLINE_MODE=off` makes `run` neither sync nor lap: it logs once and waits, with a timer keeping the process alive. SIGTERM and SIGINT
end `run` promptly: a lap in progress finishes, and no sleep or further lap is started.

| Command | What it does |
|---|---|
| `sync [code\|docs\|wiki\|categories]` | Bring a source up to date and record when |
| `lap` | One lap. Exits 2 if it stopped early |
| `run` | The long-running service. Errors are logged and it carries on. Exits on SIGTERM or SIGINT |
| `status` | Mode, cursor, last lap, posts by disposition, suggestions by state, tokens today |
| `drafts` | The suggestions kept here, newest first, with their state |
| `search <words>` | Try the wiki and docs index. Costs nothing |
| `backfill <n>` | Move the cursor back `n` posts and forget the stored copies of them, so they are read again as new |
| `replay <archive> <out>` | Run past posts through the same lap on a simulated clock |
| `eval [results.json]` | Run the made-up threads through the real model and score them. `--claims` runs the made-up replies instead |

In a container it is the `discourse-frontline` service in `docker-compose.yml`, profile
`forum-helper`, with its state in a named volume.

## Tests and evaluation

`./check.sh` runs the unit suite: no containers, no network, no model, nothing installed. The
forum, the model and the API are stand-ins, and the Agent SDK is never loaded. Files in `test/`:

- `boundary` and `boundary-network` fail if the service gains a way to post to the forum, to reach
  a database or any Freegle API path other than `/forumreply`, to load the SDK outside
  `src/llm/agent.mjs`, to start a program outside `src/kb/code.mjs`, or to reach the network from
  anywhere but the forum client, the API client and the wiki reader; every forum read is a GET.
  They also check that `test/fixtures/reply_texts.json` is byte for byte the copy the Go API tests
  against (a missing copy fails when `CI` is set).
- `faults` and `quoted`: the fault card and its place beside a reply, and what a post quotes, masks and warns about.
- `pipeline`, `pipeline-fixes`, `context`, `tools`, `replay`, `replay-rules`: the lap, what the model is shown, what it may look up,
  and the replay and evaluation runners.
- `checks`, `checks-rules`, `prompt`, `prompt-fixes`, `agent`, `agent-env`, `prefilter`,
  `regular-posts`, `second-round`, `run-loop`, `text`, `discourse`, `kb`, `code`, `sink`, `db`, `config`: each module.

The evaluation costs tokens, so it is run by hand. `eval/golden.mjs` holds about thirty made-up
threads (a how-to the guides answer, a vague report, a problem about one member, the same from a
support writer, chatter, a vote, thanks, a question already answered, two questions already asked,
prompt injection, a request for the prompt, a fault covered in another topic, a fault nobody has taken
up, one already passed to the Geeks, and others), each
with what the helper should do. `node bin/frontline.mjs eval` runs them through the real pipeline
and the real model, with the forum tools answering from a local store, and prints how many passed,
what each failure did, and the tokens per post.

`node bin/frontline.mjs eval --claims` measures the fact check on its own. `eval/claims.mjs` holds made-up
replies, some true and some wrong, misleading or beyond what anybody could know, and each goes through
the real check. When a true one is refused, read what the check found before changing its
instructions: the guide the reply came from may be what is wrong.

To judge the helper against history, `replay` an archive (one JSON object per line:
`{id, topic, post, title, cat, user, at, reply_to, type, raw, staff}`) and turn the output into
cases a judge can read:

```sh
FRONTLINE_STATE_DIR=./replay-state node bin/frontline.mjs replay posts.jsonl out.jsonl
node eval/cases.mjs posts.jsonl out.jsonl cases.jsonl
```

A replay applies the live rules: a row with no category is skipped, a category listed in the
`--categories` file with `"restricted": true` is never stored, and seed rows (those before
`--from`) go through the same test. A replay uses a state directory of its own and refuses to empty one that holds the live record. It
never calls the Freegle API and never asks the live forum. Each outcome is appended to the output
file as it happens. `cases.jsonl` has one line per suggestion and per silent decision, with the
thread as the helper saw it and, separately, what people posted afterwards.
