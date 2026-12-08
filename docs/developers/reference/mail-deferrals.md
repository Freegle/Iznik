---
last_reviewed: 2026-12-02
owner: Freegle dev team
covers:
  - iznik-batch/app/Services/Mail/Deferrals/*.php
  - iznik-batch/app/Services/Mail/MailSuppressionService.php
  - iznik-batch/app/Services/Mail/DeliveryHealthService.php
  - iznik-batch/tests/Unit/Services/Mail/DeliveryHealthServiceTest.php
  - iznik-batch/app/Console/Commands/Mail/ScanDeferralsCommand.php
  - iznik-batch/app/Mail/Deferrals/UnreadChatCatchUpMail.php
  - iznik-batch/database/migrations/2026_08_18_000001_create_mail_suppressions_tables.php
  - iznik-batch/database/migrations/2026_09_15_000001_create_mail_relay_queue.php
  - iznik-batch/tests/Unit/Services/Mail/Deferrals/*.php
  - iznik-batch/tests/Feature/Mail/DeferralScanServiceTest.php
  - iznik-batch/tests/Feature/Mail/MailSuppressionServiceTest.php
  - iznik-batch/tests/Feature/Mail/DeferralCatchUpServiceTest.php
  - iznik-batch/tests/Feature/Mail/ScanDeferralsCommandTest.php
  - iznik-batch/tests/Feature/Mail/RelayQueueRecorderTest.php
  - iznik-server-go/emailtracking/deferrals.go
  - iznik-server-go/maildeferral/maildeferral.go
  - iznik-nuxt3/modtools/components/ModMailDelayed.vue
  - iznik-nuxt3/modtools/components/ModSupportMailDeferrals.vue
  - iznik-nuxt3/modtools/components/ModSupportMailHeldTable.vue
  - iznik-nuxt3/tests/unit/components/modtools/ModSupportMailHeldTable.spec.js
  - iznik-nuxt3/tests/unit/components/modtools/ModMailDelayed.spec.js
  - iznik-nuxt3/tests/unit/components/modtools/ModSupportMailDeferrals.spec.js
---

# Mail deferrals and suppression

## The problem this solves

We hand our outbound mail to a relay over SMTP. The relay accepts each message
with a `250` and takes responsibility for delivering it onward. Everything
after that - the actual conversation with Gmail, Yahoo, Microsoft - happens on
the relay, out of sight of any code in this repo.

That is fine until a provider stops accepting us. Then the relay keeps taking
our mail, keeps answering `250`, and quietly stacks it up in a queue that
cannot drain. Nothing in `EmailSpoolerService`, nothing in
`SmtpFailureClassifier`, nothing in `monitor:email-health` can see it: they all
measure whether we successfully handed mail over, which we did.

On 2026-08-15 at 16:38 UTC Yahoo began returning
`421 4.7.0 [TSS04] ... temporarily deferred due to unexpected volume or user
complaints` to every message from the relay's IP, triggered by a Community
News send that tripled the relay's normal volume for two days running. Three
days later nobody had noticed. The deferred queue held 85,537 messages and was
growing by around 1,300 an hour. About 9,400 people had received nothing.

Two things were broken, and this feature fixes both.

**We could not see it.** Nothing in our code was capable of observing a
deferral, so no alert could ever have fired.

**We kept generating into it.** Roughly 67,000 digests a day plus per-post
immediate mail continued to render - the expensive MJML and AMP compile - for
addresses that provably could not receive any of it. The 85k backlog was 61%
`[Group] OFFER:` immediate mail, 25% digests, and the rest chat notifications,
WeMissYou and Community News.

## How detection works

`mail:deferrals:scan` runs every fifteen minutes and reads the relay's own
Postfix queue.

It reaches the relay with `App\Monitoring\HostCommandRunner`, the same
ssh-and-parse-stdout mechanism the host health probes already use. The probe is
read-only and runs in one round trip. It uses `postqueue -j` rather than
`mailq`, because `mailq` takes minutes over a queue this size and `postqueue -j`
emits one JSON object per line, which we can cap and stream.

The relay's topology is not in this repo and must not be: the ssh target lives
only in the environment. See "Configuration" below.

**It reads every postfix instance on the relay, not just the default one.** The
relay runs a second instance that owns delivery to the providers we pace, so a
bare `postqueue -j` returns a queue without the providers this scan exists to
watch: a handful of deferrals for everyone else, while tens of thousands of
messages to a blocked provider sit unseen and nothing suppresses. Queue ids are
unique only within an instance, so the snapshot records which instance each came
from and `postsuper` is always told which one to delete from.

### Refused, and merely waiting

A queue entry a provider has refused carries a `delay_reason` - their 4xx, in
their words. That is a deferral, and everything above is about those.

An entry with no `delay_reason` has not been refused by anyone. It is waiting
its turn, because we send to that provider at a deliberately limited rate. On a
relay that paces an address, this is where a provider's entire backlog lives:
thousands of messages, hours old, with no error anywhere because nothing has
gone wrong.

The two need opposite responses - one wants us to stop generating mail and wait
for our reputation to recover, the other wants more sending capacity or less
mail - but they are the same experience for the member, who simply has not had
their email. So both are counted, and they are counted separately.

Waiting mail is bucketed by **recipient domain** rather than by relay family,
because an entry nothing has attempted has no relay host to name. Deliveries
are counted per domain as well as per family for the same reason: depth on its
own cannot be acted on, since 3,000 queued is an ordinary evening at 3,000 an
hour and a two-day outage at 60.

`RelayQueueRecorder` writes the result to `mail_relay_queue`, one row per
domain, rewritten by every scan. It is a snapshot, not a history: a domain that
has cleared loses its row rather than being left at zero for someone to misread
as current. A domain qualifies on depth **or** age, because a handful of
messages stuck for a day would never clear a depth threshold and is exactly the
shape nobody notices.

This half is reporting only. Nothing suppresses on it, and it is deliberately
recorded by a different service from the one that decides suppressions, so a
widened view can never reach the gate.

### Two tiers, and the first is the one that matters

**MX group (primary).** Deferrals are grouped by the *relay host* Postfix
blamed, not by the recipient's domain. This matters more than it looks.
Providers block per sending-IP-to-receiving-infrastructure pair. When Yahoo
blocked us, that single block took out `yahoo.co.uk`, `yahoo.com`, `ymail.com`,
`rocketmail.com`, `aol.com`, `aol.co.uk`, `aim.com` **and `sky.com`** - Sky's
mail is Yahoo-hosted, which nothing about the domain name would tell you. All
of them relay through `*.am0.yahoodns.net`. Group by relay and you catch all
eight; group by domain and you are playing whack-a-mole with a list you will
never finish.

A relay family is suppressed when its deferred backlog is over threshold *and*
deliveries to it have all but stopped. Both halves are needed: a big backlog
alone can be a slow evening, and a quiet hour alone can be a quiet hour. During
the incident the ratio was roughly one delivery an hour against tens of
thousands of deferral events, so in practice this is not a close call.

**Per address (secondary).** An individual mailbox with enough deferrals over
enough hours. This catches `452 4.2.2 Recipient mailbox quota exceeded`, which
is present in the queue independently of any incident. It is deliberately
slower and more forgiving than the MX-group tier, because a mailbox that is
full today is often fine tomorrow.

### Where the domain list comes from

When a relay family is suppressed we also write a child `domain` row for every
recipient domain we actually saw deferring behind it. That is what keeps the
sending-loop check to a plain indexed lookup with no DNS in the hot path - and
it is better evidence than an MX lookup would be, because it is a record of
what actually happened to our mail rather than what DNS says should have.

### Alerting

Any new MX-group suppression raises a Sentry alert, as does a relay we cannot
reach at all. The entire reason this ran for three days is that nothing
shouted.

### The other half: mail that is accepted and then binned

Everything above catches a provider that *refuses* us. The refusal leaves the message in the
relay's queue, where it can be counted.

A provider can fail us the opposite way: accept every message and then quietly do nothing with
it. That leaves no queue entry at all, so the scan cannot see it, and from our side everything
looks perfect. On 2026-08-16 every Yahoo-run domain - `yahoo.co.uk`, `yahoo.com`, `aol.com`,
`sky.com`, `ymail.com`, `rocketmail.com` - went from a steady 16-36% open rate to zero and
stayed there, following a send five times the normal daily volume two days earlier. That is
about 35,000 emails a day going nowhere, and nothing alerted.

`DeliveryHealthService` watches for that shape by comparing each domain's open rate against its
own recent history, once a day. It compares a domain against itself rather than against a fixed
figure or against other domains, because open rates differ hugely and legitimately between
providers - `icloud.com` opens at 56% where `gmail.com` opens at 23% on the same mail - so any
absolute threshold would either miss real outages at the top or cry wolf at the bottom.
Domains that never report opens drop out by themselves, because their baseline is already zero.

Opens reach `email_tracking.opened_at` via the overnight [tracking journal fold](./email-tracking-journal.md),
so the window ends at the oldest unfolded journal event when that is earlier than six hours ago.
Mail sent after it has had no chance to show an open yet and would otherwise read as a collapse.

The two are reported as separate alerts on purpose. "A provider has stopped taking our mail"
and "we are short of capacity" are different problems for different people. When the scan
suppresses a provider, expect the open-rate check to name the same domains a day or so later:
that is the two agreeing, not a duplicate.

## How suppression works

`App\Services\Mail\MailSuppressionService::isSuppressed()` is the gate. It is
called from inside each sending job's per-recipient loop, **before the render**
rather than at spool or send time, because the render is where the cost is.

Gated paths, all of which skip before a `Mailable` is constructed:

| Mail | Where the gate sits |
|------|---------------------|
| Immediate `[Group] OFFER:` / `WANTED:` | `UnifiedDigestService::processGroupImmediate()`, after the `email_preferred` guard |
| Reach and match mail | `UnifiedDigestService::spoolPostToRecipients()`, same place |
| Daily digest | `UnifiedDigestService::sendDigestToUser()`, before the digest tracker is read |
| Chat notifications | `ChatNotificationService::processMessage()`, after the `email_preferred` guard |
| WeMissYou / engagement | `EngageEmailService::sendToUsers()` |
| Community News | `CommunityNewsEmailService::sendWeekly()` |
| Stories newsletter | `StoriesNewsletterService::generateAndSend()`, after the `email_preferred` guard |

There is a final backstop inside `EmailSpoolerService::spool()` itself, above
the render call. It catches anything that does not gate earlier, including any
new send path somebody adds later without knowing this exists. It returns `''`
rather than throwing, matching the existing permanent-failure contract, because
callers key off the truthiness of the returned id.

### Two deliberate asymmetries

The `EmailSpoolerService::spool()` backstop **logs but does not count**. The
per-recipient gates do the counting, because they are the only ones that know
whose mail it is; a `Mailable` at spool time may not carry a member id at all.
Anything the backstop catches is therefore something no gate covered, which is
a gap to close in the gate rather than a number to record - and it shows up in
the log so that it can be.

Freegle's own addresses are **never** suppressed, at any scope. The volume is
trivial - alerts, reports, mod notifications to team addresses - so nothing is
saved by holding them, and the failure mode is absurd: the alert saying a
provider has stopped accepting our mail is exactly the message that would be
dropped.

And the `BounceService` ignore patterns are unconditional rather than scoped
to a live suppression, on purpose. A queue-expiry DSN turns up as much as five
days after the deferral that caused it, by which time the suppression has
usually been released. Scoping the patterns to active suppressions would miss
exactly the DSNs they exist to catch.
### What the gate does not catch

Mail already sitting in the file spool when a suppression starts still goes
out, and will be deferred like the rest. That is deliberate. Holding it at
send time instead would need a per-message backoff that the spool format does
not have today, and `ProcessSpoolCommand --daemon` retries transient
failures on its next tick about a second later - so a send-time hold would hot
loop against a provider that is already unhappy with our volume. The spool
drains in minutes, so the tail is minutes of mail against days of it.

### Why not `users.bouncing`

Because it means something else. `bouncing` means *this address is bad*. It is
shown to moderators as such, they act on it, and historically it was never
reset. A deferral is our sending reputation with a provider; the member's
address is fine and there is nothing they can do. Conflating the two would get
members chased for our problem.

## Release, and what happens to the backlog

A suppression is released when deliveries to the relay have resumed *and* its
deferred count has stayed below threshold for two consecutive scans. Release is
deliberately harder than suppression, so a single quiet moment inside a
provider's own backoff window cannot reopen the floodgates.

"Deliveries have resumed" is answered by asking the provider directly from the
relay (`DeferralProbe::providerAccepting`: EHLO, MAIL FROM, QUIT - an aborted
transaction that delivers nothing), and a refusal from that probe outranks
every other signal. The relay has several sending addresses and routes a
throttled provider to whichever one it is warming, so the probe resolves the
domain through the relay's own `transport_maps`, reads that transport's
`smtp_bind_address`, and binds it. An unbound probe leaves from the default
address - the one the provider blocked - and would keep answering "still
refusing" for a provider that another address is delivering to at full rate,
with no way out because the refusal also cancels the fail-open below. That
held a Yahoo suppression over 10,000 members for 33 hours on 2026-09-02/03.
The log line `Mail deferral probe: provider is still refusing` names the
address it asked from.

That resolution crosses **postfix instances**. A paced provider is not delivered
by the relay's primary instance: it is handed over a loopback hop to a second
instance (`postfix-warm`) that owns the warmed addresses, so the primary
resolves the domain to a relay transport with no `smtp_bind_address` of its
own. Stopping there falls back to the global default, which is the address the
provider is refusing, so the probe walks every instance (`postmulti -l`) and
takes the first that yields a transport with a real bind address. A host with
one instance, and a group that is not paced, both resolve on the first pass.
See the [outbound relay runbook](../../ops/runbooks/outbound-relay-ip-warmup.md).

There is also a fail-open: if the probe has not been able to confirm a
suppression for `stale_after_hours`, it is released and alerted on. Quietly not
mailing an entire provider for ever, because our own probe broke, would be
worse than the problem this feature was written to solve.

This applies to a whole provider only. A single address that has left the queue is
released by the ordinary two clear scans and is not alerted on: its row stops being
refreshed once its backlog drops under the suppression threshold, so by the time the relay
gives up on its mail (five days) the row is old, and that is routine.

We never store the mail we declined to render - storing it would defeat the
point - so the backlog policy is per type:

| Type | On release |
|------|------------|
| `[Group] OFFER:` / `WANTED:` | Dropped. A three-day-old post is taken or gone. The immediate-mail cursor is per group rather than per member, so it has moved on regardless. |
| Community News, WeMissYou, volunteering | Dropped. All periodic; the next one along is a better email than a stale one. |
| Daily digest | One catch-up covering the whole window. This needs no code: the gate returns *before* the digest tracker is advanced, so the next daily run naturally spans the gap and sends exactly one. |
| Chat notifications | One "you have unread messages" summary. Never replayed individually - a stack of days-old notifications arriving at once is its own harm, and is the behaviour that gets a sender deferred in the first place. |

The chat summary counts what arrived while we were holding this member's mail
and is still unread. It counts only what the member can open and read: not held for review or
unprocessed, not deleted, not from a deleted sender, not held by rippling, and not in a chat they
blocked or closed. Those are the notifier's rules, so the figure matches what the site shows. The one
unprocessed message it does count is an open question Freegle asks this member about their reply
(`confirm_reply`): it is theirs to answer, the site counts it as unread, and if nobody tells them it
expires and their reply is dropped. It is
split in two halves that are read in different places: chats
with other members (the member site) and a moderator's chats on the
volunteers' side of their groups, plus mod-to-mod chats (ModTools - the
member site does not list those at all). Each half gets its own button and a
half with nothing in it is left out. The "stopped accepting our emails on"
date is the suppression's `deferred_since` - when the provider started
refusing us - not the first time we happened to hold something for this
member, which can be a day later and reads as nonsense next to the send date.

`mail_suppressed_counts` records, per member and per type, what we declined to
generate. That is what lets the catch-up say something true about the size of
the gap, and it is what ModTools shows moderators.

Release is evaluated per tier, because the two tiers are different scales. A
relay family always has a tail of stragglers, so it clears when the backlog is
back to a normal level and the provider is visibly taking our mail again. One
mailbox holds single figures, so applying the relay-sized threshold to it would
call a still-full mailbox clear on the very next scan; an address clears only
when the queue holds nothing for it at all.

Any scan that is not clear resets the counter, so the two clear scans have to
be consecutive. Targets the same scan has just re-confirmed as deferring are
kept out of the release pass entirely, since it reads a snapshot taken before
those confirmations were written.

One known gap: a domain served by two suppressed relay families gets a single
child row, under whichever family claimed it first. Releasing that family
releases the row even though the other is still blocking. The next scan
re-creates it under the remaining family, so the exposure is one scan interval.

## Queue hygiene

`mail:deferrals:scan --purge` deletes the queued backlog for a suppressed
relay. It is dry-run unless `--force` is also given.

This is not tidying. Postfix retries a deferred message until
`maximal_queue_lifetime` and then emits **one bounce per message**, each
carrying the provider's original 4xx text, each landing back in our own bounce
processing. With around nine queued messages per affected member, that would
push essentially every one of them past the five-soft-bounces-in-fourteen-days
threshold in `BounceService::checkAndSuspendUser()` and suspend them for a
problem that was ours.

`postsuper -d` removes messages silently with no DSN at all, which is the only
thing that stops that cascade.

As a second line of defence, `BounceService::IGNORE_PATTERNS` now matches
`temporarily deferred`, `[TSS04]` and `delivery time expired`, so a queue-expiry
DSN that does reach us never counts toward suspension. Note that VERP does not
save us here: bulk mail carries a plain `noreply@` envelope sender, but
`processBounce()` falls back to the DSN's `Original-Recipient` header, so
attribution still lands on the member.

Only ever purge after a dry run against a verified id list. Ids are filtered
against a queue-id shape before they reach the relay's shell.

## What moderators see

`ModMailDelayed.vue` renders next to the existing bouncing treatment in
`ModMember.vue`:

> **Email delayed since 15 August** - Yahoo is not currently accepting our mail.

It is deliberately `info` rather than `danger`, and deliberately worded so it
cannot be mistaken for bouncing. The only correct action is to wait.

The apiv2 `/memberships` payload carries `maildelayedsince`,
`maildelayedprovider` and `maildelayedcount`.

All three read from `mail_suppressed_counts`, which the batch side writes -
including which suppression was in force - at the moment it declines to
generate each email. That is deliberate. Working out later which provider is
refusing a given member would mean resolving their send address the way the
mailer does (a ranking over `users_emails`, not a flag) and then matching it
by domain: not something a reporting query should be reimplementing, not
indexable, and wrong by the time the suppression has been released anyway.

The consequence worth knowing is that a member shows as delayed once we have
actually held something back for them, rather than from the instant their
provider is suppressed. In practice that is the next digest or post
notification they were due. "Delayed since" therefore means "since we started
holding your mail", which is also the date the count belongs to.

They are correlated subqueries rather than joins, because a member has one row
per type of mail held and a join would multiply member rows; each is keyed on
`msc.userid`, the leading column of that table's unique index. They are
pointers in Go so a query branch that does not select them reads as *unknown*
rather than as a confident "not delayed".

**Delayed view** (Admin only): sysadmin > Mail > Delayed
(`GET /modtools/email/deferrals`) answers the question people actually arrive
with - is mail to this member late? - which has the two different causes above.

It shows the queue first: one row per recipient domain, with what is waiting on
our own pacing, what a provider has refused, the age of the oldest waiting
message, the rate it is draining at and the two divided into a time to clear.
Where there is nothing to divide by it says "not draining" rather than invent a
number, because that is the row worth acting on.

The rate is an average over the probe's sample, which covers a couple of hours,
not the rate at this instant. For a queue that takes hours to clear that is the
more useful divisor, but it lags a step change: when a sending address spends
its daily allowance and drops to a trickle, the rate reads high, and so the
time to clear reads short, until the sample moves past the fast part.

Two things that made that rate wrong before they were fixed, both of which read
as perfectly plausible numbers. The loopback hop between the relay's two
postfix instances logs `to=<the real recipient>` and `status=sent`, one line
per message, so counting it roughly doubled the rate for exactly the providers
being paced; it is excluded on two independent signals, and if neither signal
matches anything on a relay that has two instances the probe refuses to give a
rate at all rather than give a reassuring one. And the sample was taken with
`tail -n`, which is a number of lines, not a length of time - on the live relay
200,000 lines covered 2h15m, so every "per hour" figure was inflated by more
than double. The relay now reports how many seconds its sample actually spans.

Then the suppressions, and then the members we are not generating mail for.
Only a suppression stops us generating; mail queued behind our sending rate has
already been generated and is waiting to go out, so it is in the queue table
and not in the member list. The list is capped at 1,000 rows with the cap
stated rather than silently applied.

Those members are split into two tables, because they are two different
problems. **Waiting on a provider** is our reputation and our job to fix.
**Their own mailbox is the problem** is a full inbox or an address that does
not resolve, and it is the larger group by far: of 193 members on 2026-09-16,
156 were their own mailbox and 37 were waiting on us.

Keeping them together is what made this page contradict itself. The suppression
table above excludes per-mailbox reasons deliberately - a full inbox says
nothing about whether a provider is accepting our mail - but the member list
applied no such filter. So a day with no domain suppression at all showed
"Nothing is being deferred. Every provider is accepting our mail" immediately
above 194 members described as having mail held, with no entry above to explain
any of them. The two halves now apply the same test, and the all-clear message
requires the member list to be empty too.

The count beside each member is headed **emails not generated**, not "held". It
counts the times we declined to generate something, and an immediate digest is
generated per matching post, so an active member on several communities reaches
thousands within days: one had 11,694 over five. Read as a number of emails
waiting in a queue somewhere - which "held" invited - the figure is nonsense,
and a nonsense figure discredits the whole table. The kinds of mail are listed
beside it so a large number is explicable rather than alarming.

The provider column is replaced by **Why**, in words: "Their inbox is full",
"That mailbox no longer exists", "We can't reach their mail server", or
"<provider> is refusing our mail". `provider` is only ever populated on mxgroup
and domain rows, so on an address-scope suppression the old column was empty
and rendered "Unknown" on every row - the table said nothing whatever about why
the mail was not getting through. The provider's own words are kept as the
hover text; the phrase is derived from them.

Both tables sit under wording that says this is not a punishment or a setting
anyone chose: when mail to someone cannot be delivered we stop generating more
rather than pile up email that cannot arrive, and a catch-up goes out when it
clears. "Held" implied a deliberate withholding, and a queue of emails sitting
somewhere, and it is neither.

The all-clear message requires both halves to be clear. Before the queue was
recorded it read "every provider is accepting our mail", which was true, and
sat on the same page as a provider whose members were twelve hours behind.

**Member view**: the banner in `MailDelayed.vue` fires for both, from
`me.emaildeferred`. The wording blames the receiving end either way and carries
no field saying which case it is. That is not a simplification for members'
benefit: we pace a provider precisely because it will not take our mail any
faster, so our rate limit is their limit enforced at our end. Only domains
whose oldest waiting message is older than `maildeferral.pacedMinAge` qualify -
a paced address always has something queued, so a shorter threshold would put a
permanent banner in front of every member at a paced provider, which is the
same as having no banner at all.

## Lockdown

A lockdown holds member mail through the same gate a suppression uses:
`MailSuppressionService::isSuppressed()` also checks lockdown state before the
render, for the same reason, so the expensive digest and immediate-mail work
is not done while a security incident is in progress. Because the check sits
before the cursor is read, nothing moves while email is held: the daily
digest cursor, the immediate-mail cursor and the chat notification tracker
only advance once a mail is actually generated, so lifting the lockdown
catches everyone up from where they stopped, the same as a provider
suppression.

Only account-critical mail keeps going to the spool during a lockdown:
sign-in, password reset, email verification, unsubscribe and account
deletion. Everything else waits.

When email is resumed, the send queue is filtered against whatever was
marked as spam and removed while it was held, before anything goes out, so
nobody receives mail about a post or message that has since been taken down.
See the [lockdown runbook](../../ops/runbooks/lockdown.md) for the full
lift sequence.

## Configuration

Everything lives under `freegle.mail.deferrals` in `iznik-batch/config/freegle.php`.

The feature is **off by default** (`FREEGLE_MAIL_DEFERRALS_ENABLED`) and the
schedule entry is wrapped in that config check, so it is not even registered in
dev or CI.

The relay's ssh target (`FREEGLE_MAIL_DEFERRALS_HOST`) and its key
(`MAIL_DEFERRALS_SSH_KEY_HOST_PATH`, bind-mounted read-only into the container)
live only in the uncommitted environment on the batch host, following the same
rule as `FREEGLE_MONITORING_HOSTS`. The topology never enters committed code.

The key is deliberately separate from the monitoring key. That one is a root
shell across the whole estate; this one only ever needs to read a mail queue,
and should be restricted with a forced command in `authorized_keys` on the
relay. That restriction is an ops action outside this repo.

Thresholds (backlog size, delivery rate, release window, staleness) are all
env-overridable - see the comments in `config/freegle.php`, which explain what
each was set against.

The queue view has its own block, `freegle.mail.relay_queue`: `min_queued` and
`min_age_minutes` are the two ways a domain earns a row, and `max_rows` caps
the table, because an estate-wide episode names thousands of domains and nobody
reads the five hundredth.

## Schema

Three tables, each created by a migration with the paired idempotent production
SQL alongside it - `2026_08_18_000001_create_mail_suppressions_tables.php` for
the first two, `2026_09_15_000001_create_mail_relay_queue.php` for the third.

`mail_suppressions` - one row per suppression, scoped `mxgroup`, `domain` or
`address`. Domain rows hang off their mxgroup row via `parentid`, so releasing
a provider cascades. Rows are kept after release; the active set is
`released_at IS NULL`.

`mail_suppressed_counts` - per member and per type, what we declined to
generate, plus the `suppressionid` that was in force at the time. Claimed by
`caughtup_at` before the catch-up sends, so a crash cannot send it twice.

**It counts mails, not attempts at a mail.** A suppressed chat recipient does not
have `chat_roster.lastmsgemailed` advanced - deliberately, so the catch-up can
still see there are unread messages - so every notifier run re-processes the same
backlog. Counting per call therefore multiplied one member's handful of unread
messages by how often the notifier ran, and the support screen's "Held" column
reached 21,016 for a single member. `recordSuppressed()` takes an optional
per-mail identity (`$mailKey`; for chat, the message id) and increments only when
it is above `lastkey`, the highest already counted - so replaying a backlog cannot
count twice, while a genuinely new message does. Callers with no natural identity
(the once-per-run mailers) pass none and keep counting per call, which is right for
them: each call really is a separate mail. `lastkey` ships as a migration applied by
hand on production, so the service checks once per process whether the column is
there (`hasLastKey`) and falls back to the older statement while it is not. Rows
written before the change keep their inflated totals - an attempt count cannot be
converted back into a mail count.
`mail_relay_queue` - one row per recipient domain: `waiting`, `deferred`, the
`oldest` waiting arrival, the `deliveredperhour` it is draining at, and the
postfix `instance` holding it (queue ids are unique only within one, so an
operator reaching for `postsuper` needs to know which). Rewritten by every
scan, so it is the current state and nothing has to interpret a stale row.

## Tests

- `tests/Unit/Services/Mail/Deferrals/MxGrouperTest.php` - relay grouping,
  including the public-suffix and shared-platform cases that would otherwise
  suppress far too much.
- `tests/Unit/Services/Mail/Deferrals/DeferralProbeTest.php` - parsing real
  `postqueue -j` shapes, truncation, unattributable deferrals, and the purge
  input filter.
- `tests/Feature/Mail/DeferralScanServiceTest.php` - the suppress/release
  decisions, including "busy is not blocked" and the two-clear-scan rule.
- `tests/Feature/Mail/MailSuppressionServiceTest.php` - the gate itself.
- `tests/Feature/Mail/DeferralCatchUpServiceTest.php` - one catch-up, not a
  replay.
- `tests/Feature/Mail/ScanDeferralsCommandTest.php` - the acceptance test:
  replaying the incident queue, one scan suppresses Yahoo and every domain
  behind it while Gmail keeps getting mail, and purge refuses to run without
  `--force`.
- `tests/Unit/Services/Mail/Incoming/BounceServiceTest.php` - the deferral
  ignore patterns.
- `iznik-server-go/test/membership_test.go` - the delayed fields on the
  memberships payload, including that they clear after catch-up.
- `iznik-nuxt3/tests/unit/components/modtools/ModMailDelayed.spec.js` - the
  moderator wording, and that it reads as information rather than as a fault.
