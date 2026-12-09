---
paths:
  - "discourse-frontline/**"
  - "iznik-server-go/forumreply/**"
  - "iznik-nuxt3/modtools/components/ModSupportForumRepl*.vue"
---

# Traps in the forum helper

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

JavaScript and Go disagree in ways that matter here: Go's regular expressions have no lookahead,
its `\s` matches ASCII spaces only, and `url.Parse` and `new URL` give different answers for a bad
percent escape or a control character. A rule written as one regular expression drifted between
the two sides twice. The bare-domain and forum-markup checks are done in plain code on both sides
for that reason; keep them that way.

## The two forum usernames are one account

`FRONTLINE_BOT_USERNAME` (the service) and `DISCOURSE_HELPER_USERNAME` (the API) must name the same
forum account. If they differ nothing errors. A reply sent from ModTools comes back to the service
as an ordinary post, may be answered, and does not close the suggestion it came from.

## The forum says how long to wait in the body

A 429 from the forum often has no `Retry-After` header. The wait is in the JSON body, at
`extras.wait_seconds`. A client that reads only the header retries too soon and then gives up.

## A replay empties its store

`frontline replay` deletes the posts, suggestions and usage in the state directory it is given
before it starts, and refuses a directory that holds the live record. Anything an evaluation wants
in the store at the start goes in through the `prepared` callback, not before the call: a row put
in beforehand is silently gone.
