---
paths:
  - "discourse-frontline/**"
  - "iznik-server-go/forumreply/**"
  - "iznik-nuxt3/modtools/components/ModSupportForumRepl*.vue"
---

# Traps in the Discourse helper

What it does is in
[`docs/developers/reference/discourse-frontline.md`](../../docs/developers/reference/discourse-frontline.md).
This page is the behaviour that has surprised people.

## The reply-text rules exist twice and must agree

The service checks a draft before it deposits it (`discourse-frontline/src/checks.mjs`), and the
API checks the text again at deposit and at Send (`iznik-server-go/forumreply/rules.go`). A rule
changed on one side only fails silently. Either the service drafts a reply, pays for the model
run, and the API refuses the deposit; or the API lets through something the service would have
dropped.

`reply_texts.json` is the contract. There are two copies, byte-identical
(`iznik-server-go/forumreply/testdata/` and `discourse-frontline/test/fixtures/`), and each suite
runs every case. Change a rule by adding cases to both copies first, then make both sides pass.

A rule that is loosened goes live on the API first. The service takes a refused deposit as final, so a
new service with an old API loses each such reply after paying for it, and only its log says so. A rule
that is tightened goes live on the service first.

JavaScript and Go disagree in ways that matter here: Go's regular expressions have no lookahead,
its `\s` matches ASCII spaces only, and `url.Parse` and `new URL` give different answers for a bad
percent escape or a control character. A rule written as one regular expression drifted between
the two sides twice. The bare-domain and forum-markup checks are done in plain code on both sides
for that reason; keep them that way.

## The prompt must not say that somebody reads the forum

The prompt once told the model that developers read the forum. It then stayed silent on every clear
fault report and gave that as its reason, while nobody was reading. Nothing failed: a silence looks the
same as a quiet week. The model raises a fault as a private card instead, and the made-up threads in
`eval/golden.mjs` with `fault: true` fail if that stops.

## A fault and a reply are separate, and share a table

A topic can have one of each waiting. A query on open suggestions that forgets `fault` (in the service)
or the kind (in the API) lets a passing reply withdraw a fault, with no error and nothing in the tab to
show that it was ever there.

## The two forum usernames are one account

`FRONTLINE_BOT_USERNAME` (the service) and `DISCOURSE_HELPER_USERNAME` (the API) must name the same
forum account. If they differ nothing errors. A reply sent from ModTools comes back to the service
as an ordinary post, may be answered, and does not close the suggestion it came from.

## The forum says how long to wait in the body

A 429 from the forum often has no `Retry-After` header. The wait is in the JSON body, at
`extras.wait_seconds`. A client that reads only the header retries too soon and then gives up.

## The Agent SDK opens files that a post names, before any hook runs

Give `query()` a prompt holding `@/etc/hostname` and the SDK reads that file and adds it to the
conversation. No tool is called, so a `PreToolUse` hook is never asked, and `tools` and
`disallowedTools` make no difference. Forum text is in our prompt, so any forum user could name a file.
Two things stop it, and either is enough: `CLAUDE_CODE_DISABLE_ATTACHMENTS` in `agentEnv`, and the space
`buildUserMessage` puts after an `@`. The unit tests use a stand-in for the SDK, so they cannot see it
come back. After an SDK upgrade, run the real SDK against a local server in place of the model API and
look at what it was sent.

## The Agent SDK throws after it has reported a failed run

A run that fails gives a `result` message, with its token use, and then the iterator throws. Code that
handles the throw and forgets the result loses the tokens, and the daily limit does not count them.

## A replay empties its store

`frontline replay` deletes the posts, suggestions and usage in the state directory it is given
before it starts, and refuses a directory that holds the live record. Anything an evaluation wants
in the store at the start goes in through the `prepared` callback, not before the call: a row put
in beforehand is silently gone.
