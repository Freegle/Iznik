---
last_reviewed: 2026-12-31
owner: Freegle ops
covers:
  - conf/postfix
  - conf/rspamd
  - iznik-batch/app/Services/Mail/Incoming/SpamCheckService.php
  - iznik-batch/app/Services/ContentCheckService.php
  - iznik-batch/app/Services/ChatSpamService.php
  - iznik-batch/app/Services/SpamCleanupService.php
  - iznik-batch/app/Services/SpamCheck/RspamdService.php
---

# Spam and abuse

Freegle is an open platform that lets strangers post text and photos and then message each
other. That makes it a target. Defence is layered: mail-layer filtering, application-layer
content checks, and human moderators. This page covers the first two and says where the
third is documented.

## The layers, in order

```mermaid
flowchart TD
    A[Incoming mail] --> B{rspamd milter<br/>port 11332}
    B -->|score >= 15| C[SMTP 5xx reject<br/>never enters the queue]
    B -->|score >= 5| D[Accepted, X-Rspamd-* headers added]
    B -->|clean| D
    D --> E[freegle-mail-handler pipe]
    E --> F[batch: IncomingMailService]
    F --> G{SpamAssassin<br/>spamassassin-app:783}
    G --> H[Application content checks]
    H --> I{Clean?}
    I -->|yes| J[Posted / delivered]
    I -->|no| K[Held for a moderator]
```

Posts and chat messages created **through the website or app** skip the mail layer
entirely and enter at the application content checks.

## Mail layer: rspamd

Rspamd runs as a **Postfix milter on port 11332**. Every incoming SMTP connection is
scored.

- **Score >= 15**: rejected with an SMTP 5xx before the message enters the Postfix queue.
  Rejecting at SMTP time is deliberate - the sending server is told, so a legitimate
  sender caught by mistake gets a bounce rather than silence.
- **Score >= 5**: accepted, with `X-Rspamd-*` headers added for later stages to use.
- **`milter_default_action = accept`**: if rspamd is unreachable, Postfix accepts mail
  normally and the SpamAssassin stage still runs. The filter failing does not stop the
  mail.

**Tuning.** Review the score distribution in the rspamd web UI History tab and adjust
`conf/rspamd/local.d/actions.conf`. Start conservative (`reject=15`) and lower gradually.
The web UI is password-protected; set the password as an encrypted hash with
`rspamadm pw --encrypt`, and keep it in the ops password vault, never in the repository.

**Where milter-modified mail actually goes.** Mail to `groups.ilovefreegle.org`,
`users.ilovefreegle.org` and similar is routed by `transport_maps` to the
`freegle-mail-handler` pipe, which POSTs the now-decorated message to the batch
processor's `/api/mail/incoming` endpoint. It does **not** go to mailpit. The pipe
handles one recipient per run (`freegle_destination_recipient_limit = 1`), so a message sent to
several group addresses is delivered once per address. To check
headers and scores, look at the batch logs or the rspamd History tab.

**Relaying.** Postfix passes nothing on to another domain, for any client
(`smtpd_relay_restrictions = reject_unauth_destination`): outgoing mail goes through `mail-host`,
not this server.

**Who is sending.** Nearly half of our mail arrives over IPv6. On the production host the mail server is on
a second Docker network that has IPv6 (`mail-ipv6` in `docker-compose.override.batchprod.yml`), so it sees
each sender's own address and the SPF check and rspamd judge them by it. On a network without IPv6,
Docker passes those connections on from its own gateway's address, which looks like one of our own
containers and skips the SPF check. `conf/postfix/tests/try-senders.sh` checks this in throwaway
containers: run it before changing how port 25 is published, or before a new version of Docker.

## Mail layer: SpamAssassin, in parallel

Rspamd and SpamAssassin both see every non-rejected incoming message, but they run **in
parallel at different layers**, not one inside the other:

1. Postfix's milter calls **rspamd only**. Hard rejects happen here, at SMTP time.
2. Surviving messages reach the batch processor, where `IncomingMailService::checkForSpam()`
   calls **SpamAssassin only**, speaking `SPAMC/1.2` to `spamassassin-app:783`. Chat
   message paths call it too, via `getSpamAssassinScore()`.

**The rspamd `spamassassin` plugin is not used and must not be configured.** It loads
SpamAssassin `.cf` rule files; it does not talk to a remote `spamd` daemon, which is what
we have. That is why there is no `local.d/spamassassin.conf`.

There is also a dormant outgoing-mail equivalent, `RspamdService::checkAll()`, which would
consult both filters in parallel and attach both header sets. It is currently inert
(`SPAM_CHECK_ENABLED=false`).

## Application layer: content checks

Everything that reaches the platform - by mail, website or app - passes through
`ContentCheckService`. Its job is not to decide "spam or not" but to decide **whether a
human should look before this goes live**. The relevant entry points are
`checkMessage()` for posts and `checkChatMessage()` for chat.

A third, `checkGroupOwnRules()`, runs as a post ripples into another community. The post
was already weighed against the rules of the community it was posted on, Freegle-wide
keywords included, and a moderator there may have approved it knowing that. So only the
receiving community's **own** keywords and worry words are asked. A match makes that
community's copy Pending with the reasons recorded in
`messages_groups.contentcheck_reasons`, and auto-approve leaves such a copy for a human
rather than releasing it when the veto window runs out.

The checks never approve a copy a moderator has held, or one marked
`messages_groups.needs_moderator` because a moderator sent the post back to pending. They
record what they found and leave the decision to that community's moderators.

Reference data lives in its own tables, each with a moderator-facing editor in ModTools:

| Table | What it holds |
|---|---|
| `concern_keywords` | Phrases that flag or block a post, a chat message or incoming mail, Freegle-wide (`scope = global`) or for one community. `category = allowed` rows are the whitelist: phrases such as place and shop names that must never feed a match. `category = safeguarding` rows (refuge, domestic abuse, hostel and the like) flag a post that may show where someone escaping abuse lives; a moderator checks the location before approving, and approval then proceeds as for any post |
| `spam_users` | Known bad accounts, shared across communities |
| `spam_countries` | Country-level signals |
| `spam_whitelist_ips`, `spam_whitelist_links`, `spam_whitelist_subjects` | Explicit exemptions, because a blunt keyword list catches real posts |

The whitelists exist because the keyword lists over-match. A migration that moved
keywords without carrying the whitelist branch across once turned thirteen legitimate
place and shop names into flag words. If you change how keyword matching works, check
the whitelist path is still honoured.

Matching is deliberately fuzzy (inflections, Damerau-Levenshtein distance) because
spammers misspell on purpose. That also means it produces false positives, which is why
the outcome for a **flag** keyword is "hold for a moderator", not "delete".

`concern_keywords` is the only Freegle-wide keyword list, and `ContentCheckService` is the only
code that matches it. Anything new that needs keywords calls that service; it does not read the
table, and it does not keep a list of its own.

A community's own words are its **worry words**, in its settings (`spammers.worrywords`), where its
moderators edit them in ModTools. Do not copy them into `concern_keywords`: a copy made in May 2026
went on flagging words communities had since removed. A worry word is matched both as written and
loosely, so "cat" finds "cats" and the "cat" in "cat/dog".

### Keywords in incoming mail

`SpamCheckService` asks `ContentCheckService::checkMailKeywords()` about the text of a mail. It uses
the `scam` keywords, and the `review` keywords matched as written (literal or regex). The loosely
matched `review` words ("cash", "sell") and the substance and safeguarding ones are left out: they
say something about what a post offers, but in a letter they are ordinary words.

What a match does depends on the keyword's action and on where the mail was going:

- **A community's volunteers.** A block keyword drops mail from someone who belongs to no community,
  whether or not they have an account, and so does anything else the spam checks catch from them. A
  member's is delivered and flagged, because members forward spam to their volunteers to report it. So is
  mail from Freegle's own accounts, such as `support@`, which are in no community and quote the spam they
  answer about. A flag keyword only ever flags.
- **A chat reply** goes to Chat Review, for either action.
- **A post** with a block keyword goes to the community's moderators as spam. One with a flag keyword
  is held for them like any other flagged post.

**Choose a block keyword that only the spam uses.** One of ten or more letters also matches with up to
three spaces or symbols between its letters, so `MarksSpencer` matches every post that says "Marks &
Spencer". Preview it first with `content:reject-blocked-keyword --dry-run`.

### Links and addresses in incoming mail

The same check looks up each link's host on the Spamhaus Domain Block List, once per host and for
the first 20 hosts in a mail; any more are not looked up. Addresses in the text are compared with
the addresses of known spammers, the first 20 distinct ones, in one exact-match query. Each lookup
holds up the mail behind it, which is why there is a limit.

### Flag and block keywords

A concern keyword's `action` decides what a match does. The two are not degrees of
the same thing; they are different decisions.

- **flag** holds the content for a human. A post stays Pending; a chat message from a
  Moderated member goes to Chat Review. Before the scan, `allowed` phrases are removed
  from the text, and a match can be waived when the embedding sidecar judges the
  context innocent ("glue gun" against a weapons keyword). Both exist to spare
  ordinary words in ordinary posts.

  A flag keyword is also waived when it sits inside the name of a place within 3 km of
  the post or its poster ("Cock Clarks", "Brightwell-cum-Sotwell"), so a place does not
  have to be whitelisted by hand. The name must be in `locations` as a populated place
  or street (not a shop or amenity) and be longer than the keyword; only that phrase is
  removed, so the same word used elsewhere in the post still flags. Posts only: chat
  messages have no location. 3 km comes from 90 days of flagged posts, where every real
  place name was within 1.6 km and the first look-alike was 4.5 km away.
- **block** is absolute. The keyword is matched against the text as written: allowed
  phrases are not removed first (the whitelist holds everyday words such as "shop",
  and stripping one out of the middle of "ilovefreegle.shop" would leave the keyword
  nothing to match), the innocent-context waiver is not consulted, and a block match
  is reported ahead of any flag match. A post that matches goes to the Spam
  collection. A chat message that matches is dropped: `reviewrequired = 0,
  reviewrejected = 1`, the row a moderator's Reject writes, with the reason kept. It
  is never delivered, never emailed, never pushed, and never enters Chat Review; a
  wave of scam mail must not land thousands of items on the volunteers. This applies
  to Moderated and Fully-moderated senders alike (Unmoderated senders skip content
  checks). `ChatProcessService` logs one line per drop and counts them in the run
  summary.

Literal keywords match whole words, case-insensitively, with Unicode-aware boundaries.

### Text is folded before matching

Scam mail dodges keyword filters by spelling the same letters differently. Both the
text and every literal or fuzzy keyword go through `KeywordTextNormalizer` first, so a
plain ASCII keyword matches every spelling and the keyword list does not have to
enumerate them:

1. **NFKC** folds mathematical alphabets (bold, italic, script, fraktur, double-struck,
   sans, monospace), fullwidth forms, circled letters, superscripts and ligatures to
   plain letters.
2. **Invisible characters** (zero-width space, joiner and non-joiner, word joiner, byte
   order mark, soft hyphen, invisible separator, bidi overrides) and **combining marks**
   are removed. In ordinary chat these occur only inside emoji sequences and phone
   signatures, and removing them there changes nothing.
3. **Dot look-alikes** become `.`: ideographic full stop, middle dots, bullets, `[.]`,
   `(.)` and "dot" spelled out between letters, so `ilovefreegle[.]shop` and
   `ilovefreegle dot shop` are the domain.
4. **Look-alike letters** from Cyrillic, Greek and the small-capital blocks fold to
   ASCII (`іlоvеfrееglе`, `ɪʟᴏᴠᴇꜰʀᴇᴇɢʟᴇ`).
5. Lower-case.

A block keyword whose letters-and-digits skeleton is at least
`ContentCheckService::SKELETON_MIN_LENGTH` (10) characters - a domain, a phrase - also
gets a second pass that accepts its letters in order with up to three other characters
between each pair, and nothing alphanumeric stuck to either end, so
`i l o v e f r e e g l e . s h o p` and `i-l-o-v-e-f-r-e-e-g-l-e[.]s-h-o-p` still match
while `shopping` and `ilovefreegleshopper` do not. Short keywords and flag keywords never
get that pass. The pass is deliberately blind to spacing, so a block domain made of
ordinary words also matches those words written in a row: `ilovefreegle.shop` drops
"I love Freegle. Shop local". Choose block domains with that in mind, or use a flag
keyword, which holds for review instead. Regex keywords are used as written, against
the folded text.

### Backfill when a block keyword is created

A block keyword is usually added in response to a wave that has already landed, so
creating a Freegle-wide one through the Go API (`config.CreateConcernKeyword`) queues a
`concern_keyword_backfill` background task, and `queue:background-tasks` applies the
keyword to the last 24 hours of chat messages and posts. Chat messages that were
delivered and match are rejected as above. Posts that match are removed the way a
moderator's Spam action removes them (`messages_spamham` row, `messages_groups.deleted
= 1`, `messages.deleted` once no live copy remains, `freebie_alerts_remove` queued). A
post here means a `messages` row with a live copy on a community; a mail that never
became one - a member's "Reporting member" mail quoting the scam, an emailed chat reply -
has no `messages_groups` row and is left alone. Every write is a single-row statement
with a short pause after it, and a re-run over the same window changes nothing.

The same pass is available by hand:

```
php artisan content:reject-blocked-keyword --since="2026-09-20 00:00:00" --keyword=3830 --dry-run
```

`--since` widens the window (default 24 hours), `--keyword` (id or text, repeatable)
restricts it to particular keywords, `--limit` caps matches, and `--dry-run` reports
counts per keyword and sample ids without changing anything. Matching goes through
`ContentCheckService::checkBlockKeywords()`, the same test the processor applies.

## Chat spam and cleanup

- **`ChatSpamService`** - `autoMarkSpam()` flags chat spam automatically: a member with more than
  five chat messages a moderator rejected in 31 days, and none approved, has the messages still
  held for them rejected. Only a moderator's rejections count; block keyword drops, the stale
  review clean-up and this check's own rejections have no human reviewer, so they cannot lock a
  member out by themselves;
  `warnInnocentUsers()` emails members who were messaged by an account later found to be
  a spammer. That second half matters: the damage from chat spam is done at the moment it
  is read, so telling the recipient is part of the fix.
- **`SpamCleanupService`** - once an account is confirmed as a spammer, removes the trail:
  memberships, messages, chat messages, newsfeed items, notifications and sessions. It also
  rejects messages sent *to* the spammer that are still waiting in Chat Review, and drops any
  hold on them: there is nobody worth delivering them to, and once the spammer leaves their
  groups the message can move out of the queue of the moderator who held it. Every method
  supports `--dry-run`; use it first.

## Human moderation

Volunteer moderators are the last and most important layer, and for many categories the
only one that can work - "duplicate", "out of area" and "posted too soon" all need context
no filter has. What they see and do is documented for them in
[../../moderators/moderating-posts.md](../../moderators/moderating-posts.md) and
[../../moderators/managing-members.md](../../moderators/managing-members.md).

## Why there is no AI moderator

This was measured rather than assumed. `llm-modbot/` holds a fine-tuning experiment on
production moderation data, and the result was negative for the thing that matters:

- **Approve/reject decisions**: 63.5% accuracy fine-tuned against 63.0% for the base
  model. No meaningful improvement. A small model cannot learn these calls from message
  text alone, because the common rejection reasons depend on facts outside the text.
- **Subject-line correction**: exact match went from 3% to 17%. A real improvement, still
  far from usable.

See [`llm-modbot/RESULTS.md`](../../../llm-modbot/RESULTS.md) before proposing this again.
The useful reading is that AI helps with formatting and spelling, and does not help with
judgement.

## Lockdown

When a wave outruns the layers above, any Support user can press the lockdown switch.
Members can still post, reply and chat, and it all looks sent, but it reaches nobody until
a person lifts it; no member email or push goes out; moderators keep only the basic
Approve button; downloads stop. The lockdown only holds: Support finds and deals with the
accounts behind the wave with the existing tools, then lifts it area by area, and what was
held goes through the usual checks. Pressing, checking it has taken effect, and lifting are
in the [lockdown runbook](../runbooks/lockdown.md).

## Operational notes

- Spam filtering is not the same problem as **deliverability**. If members are not
  receiving Freegle's mail, that is the outbound relay and provider reputation - see
  [`ops/hosts/SERVICES.md`](../../../ops/hosts/SERVICES.md), not this page.
- Mobile network address ranges are refreshed by a scheduled command
  (`Spam/RefreshMobileCidrsCommand`) so that mobile users are not penalised for shared
  addresses.
- Changing a threshold is cheap; changing what happens at a threshold is not. Prefer
  moving a score boundary over adding a new rule.
- The spam and content-check queries use the Laravel query builder; a statement that stays raw carries a written reason in the raw-SQL inventory.
