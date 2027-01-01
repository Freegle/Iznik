---
last_reviewed: 2026-12-31
owner: Freegle dev team
covers:
  - iznik-server-go/changes/**
  - iznik-batch/app/Console/Commands/TrashNothing/**
  - iznik-batch/app/Services/TrashNothing/Verify/**
  - iznik-batch/app/Models/UserDeletion.php
  - iznik-batch/app/Services/Mail/Incoming/IncomingMailService.php
  - iznik-batch/app/Console/Commands/Dedup/**
  - iznik-batch/app/Services/UnifiedDigestService.php
  - iznik-batch/app/Services/TrashNothing/Ingestion/**
  - iznik-batch/app/Services/TrashNothing/Sync/**
  - iznik-batch/app/Services/TrashNothing/SharedAccountSplitter.php
  - iznik-batch/app/Models/ChatMessageTn.php
  - iznik-batch/app/Services/TnMembershipBackfillService.php
  - iznik-batch/app/Console/Commands/Membership/BackfillTnCommand.php
  - iznik-server-go/modmessaging/**
  - iznik-server-go/membership/membership.go
  - iznik-server-go/story/story.go
  - iznik-batch/app/Services/MembershipsProcessingService.php
  - iznik-batch/app/Services/BirthdayService.php
  - iznik-batch/app/Services/ReengageContentService.php
  - iznik-nuxt3/modtools/components/ModMessageTnNotice.vue
  - iznik-batch/app/Support/TrashNothingSignOff.php
  # cross-stack behaviour tests (change when the behaviour changes)
  - iznik-server-go/test/modmessaging_test.go
  - iznik-server-go/user/partner.go
  - iznik-server-go/test/user_tn_location_test.go
  - iznik-server-go/test/user_tn_privacy_test.go
---

# TrashNothing Integration Documentation

This document describes how Freegle integrates with TrashNothing (TN), including technical details, user experience differences, synchronization mechanisms, and areas for improvement.

## Overview

TrashNothing is a partner platform that syndicates with Freegle groups. TN users can post messages to Freegle groups and interact with Freegle members without needing a Freegle account. The integration is primarily **email-based** for message delivery, with **API-based** synchronization for user profiles, ratings, and offer syndication through LoveJunk.

## User Identification

### Email-Based Detection

TN users are identified by their email addresses matching the pattern `*@user.trashnothing.com`.

TN emails follow a specific format:
```
{username}-g{groupid}@user.trashnothing.com
```

Example: `john-g1234@user.trashnothing.com`

The `-g{groupid}` suffix indicates which Freegle group the user joined through TN. This suffix is stripped when displaying user names to avoid confusion.

### Database Linking

Each TN user is linked to Freegle via:
- `users.tnuserid` - The TrashNothing user ID (BIGINT)
- Email address in `users_emails` table

**Only a TN user id says who someone is.** A username or an address never does: TN does not promise
usernames are unique, and an address can sit on the wrong account. A username is used only to refuse
something (`MergeUsersTx`, `User::merge`, the two-username guard in the user-changes sync,
`tn:backfill-user-ids`).

**Inbound mail does not follow this, deliberately.** The email integration, posts and chat alike, is
being replaced, so `IncomingMailService` is left as it is rather than risk breaking it. It looks the
sender up by email address, the exact address first and then its canon at the same domain
(`UserEmail::forMailbox`), and a Subscribe creates a new user if neither matches. A reply to a `notify-` address takes the sender from that address and does
not look them up, except that a reply sent from an address on another account in the same chat is dropped.

Inbound mail adds the sending address to an account in one case only: it is another alias of a TN
username the account already holds (`addTnAliasToUser`). No other address is added, because anybody
can send the mail and any address on an account can be used to sign in to it.

TN's mail carries the member's TN user id in `x-trash-nothing-user-id`, and one thing reads it: a
Subscribe that creates a user gives the new account that id (`stampTnUserId`). Partner calls and API
posts find a member only by the id, so the account would otherwise be split from them at the next
one. It needs TN's secret, because anyone can write the header, so with
`FREEGLE_TRASHNOTHING_SECRET` unset nothing is stamped. It also needs the sender to be a TN address,
since TN subscribes members from theirs: a signed mail from anywhere else stamps nothing and is reported to Sentry. Nobody is matched by the id, so routing is
unchanged, and if another account holds it the new account goes without. Whether TN sends the header
on Subscribe mail needs checking on production: it was measured on posts only.

**Partner calls that change something** (`PUT` and `DELETE /memberships`, the message actions)
pass `user.PartnerMayActFor` first. A key with no domain only reads, only TN's key may name a
`tnuserid` (any other answers 403), and an address must be on the key's own domain. Reads
(`/changes`, `/user/:id`, `/message/:id`, `/group/:id`) work for every key, and a partner call is
never given a new password. On TN's domain a call must name a `tnuserid`, and a TN address alone
answers 400. A call naming one resolves only to the account
holding it (`FindTNCandidates`). If an address it gave is on another account, `HealTNDivergence`
moves that one address to the member and reports the move to Sentry. The other account is never
merged and never given the id, because nothing proves it is this member's, whatever it holds.
Posts and chats already filed stay where they are. The move goes ahead when the other account
holds another TN user id too, because the address is the member's TN names for it, but the
report says so: TN has given the username to someone else, or one of the ids is wrong, and that
member has lost an address TN gave them before (`moveTNAlias`). The accounts stay separate:
`MergeUsersTx` refuses any merge with a TrashNothing account in it, with another TrashNothing
account or with a Freegle account, so neither a moderator nor an email confirmation joins them.

When we have not met the `tnuserid`, a join or a message action on a known address gives the member
their own account and moves the address to it, and a leave answers 404.

While a deleted account holds the `tnuserid`, no new account can have it, because it is unique. A
join answers 403 `Failed - account deleted`, a message action answers 403
`User not found for partner`, and nothing is written. Forgetting the account clears the id. The posts
API skips the post for the same reason (`tn-account-deleted`).

That splits a member from an old account that never got their TN id: its history, memberships and
bans stay behind, and its chats stop sending notifications if it loses its only address.
`tn:backfill-user-ids --from=<date>` settles those accounts first, from the user-changes feed, which
names an account by both ids. It reads the whole window first, stamps an account holding exactly one
TN username, and applies nothing else from the feed. It writes nothing without `--commit`, or if a
page cannot be read. To see what TN is answering, `--log-responses` logs the status, headers and body
of every response; the bodies name members, so it is off by default and `tn:sync` never does it.

TN serves a day per request (see [API Synchronization](#api-synchronization-daily-cron)), so a long
window takes a request for each page of each day, at TN's rate limit, and can run for a long time.
Give it the whole window in one run all the same, and do not loop over days with `--commit`: the
checks below only see what that run read, so a day per run cannot see an id cast into doubt on
another day.

An id is hard to take back, so anything that casts doubt on one leaves the account for a person: the
feed names it with two TN ids (`two-tn-ids`, the clearest sign it is shared), names the id on two
accounts (`two-accounts`), or gives usernames and none is the account's (`username-differs`); or the
account is deleted (`deleted`), or has a Freegle address as its preferred one (`not-a-tn-account`),
which a TN id would make a TN account. It also leaves an id another account already holds
(`held-elsewhere`), and an account holding two TN usernames (`two-usernames`) or none
(`no-tn-address`).

Each account left this way gets a `TN-SYNC-TRACE [BACKFILL-LEFT]` log line with its reason, its
Freegle id and the TN ids the feed named on it, dry run or not, so a person can find it from the
counts. The line holds ids only. It ends by printing how many accounts still have a TN address and
no TN id. How far back the feed goes decides how many it can reach.

TN can act on a post the member's account does not own only by ids (`actAsOwnerCandidate`): the post
has a `tnpostid`, the call names a `tnuserid`, the caller's account holds exactly that id, the
post's account holds none, and another copy of the same TN post is on the caller's account. That copy
is what ties the post to the member; without it a wrong message id in a call would hand them a
stranger's post. A post with no copy on the member's account, or on an account holding a different
TN user id, answers "Not your message" until `tn:split-shared-account` moves it, because no id says
it is this member's.
A call with the partner key alone acts as the owner of TN's own post, found by its `tnpostid`.

### Email Canonicalization

To prevent duplicate user accounts when the same TN user joins multiple groups,
`User::canonMail()` reduces an address to the canon that `users_emails.canon` holds and
the email path's `findUserByEmail` falls back to. Canon has no dots in the domain, so the match
counts only when the domain is the same too (Gmail and Googlemail are one):
1. Strip a per-group `-g{digits}` suffix, and only that: `john-g123@user.trashnothing.com` → `john@user.trashnothing.com`. A bare `john@user.trashnothing.com` and every alias of it share one canon, and a hyphenated username keeps its hyphen (`mary-jane@` is not `mary-g12@`).
2. Strip plus addressing
3. Remove dots (Gmail-style normalization)

`IncomingMailService::canonicalizeEmail()` delegates to `canonMail()`, so the canon looked up
cannot differ from the canon written. Go's `CanonicalizePartnerEmail` is not a copy of it: it
treats a per-group alias and a bare `username@user.trashnothing.com` alike as a TN address
(`user.TNIdentity`), strips the suffix, lowercases and removes the domain's dots, so every
address of one member gets one canon. It lowercases, which `canonMail` does not, and it does not
strip a `+` suffix, which `canonMail` does for any address. Nothing in this repository says
whether a TN username can contain `+`; one that does would get a different canon in the two
stacks. Any other address falls to Go's general `CanonicalizeEmail`, which gives `canonMail`'s answer. The rule used to strip everything after the last hyphen; rows written
then keep their old canon until `users:backfill-email-canon` rewrites them, which is why a
canon match alone is never taken as "same member" (see below). See
[.claude/rules/mail-and-data.md](../../../.claude/rules/mail-and-data.md).

### Identifying the member behind an address

A member's TN identity is the username in their per-group addresses - `bibiana` in
`bibiana-g288@user.trashnothing.com` - and it is the whole of it, not a prefix of it.
`tn:sync`'s duplicate check (`TNSyncCommand::flagDuplicateTNUsers`) finds the accounts that
share one and flags each group for a person. It merges nothing.

Per tick it reads only addresses added since the last run and probes for siblings of each
with `LIKE '<username>-g%@user.trashnothing.com'`; one tick a day regroups the whole table
instead, which is what catches a duplicate made by re-pointing an existing row. That
`LIKE` is an index narrowing and not the test: its `%` runs on past the end of the
username, so `bibiana-g%` also matches `bibiana-gomes-g4840@...`, a different member.
Both passes decide on an exact username from `tnUsernameFromAddress()`, so a longer username
is never grouped with its own prefix.
`tnUsernameFromAddress()` strips only a `-g{digits}` suffix, so a bare `username@` address is
its own group key and is not yet grouped with the aliases of the same username. The
provisioner and the canon fallback in `findUserByEmail` keep the bare and alias forms on one
account at creation time, so this only matters for twins that already exist.

**A shared username is not a shared identity.** TN does not promise usernames are unique, and
a released one can be retaken, so two accounts on one username may be two people. Merging on
the username joined two members on one account more than once (the accounts that were split by
hand in November 2026 were made that way). Only the same TN user id would prove two accounts are
one member, and `users.tnuserid` is unique, so no two accounts can hold the same one. So every
group is left alone and logged (`TN-SYNC-TRACE [MERGE-SKIP]`, Loki `tn-sync`/`user-merge-skip`)
with its reason: `tnuserid-conflict` when the accounts hold different TN user ids, and
`tnuserid-unproven` when fewer than two do. `User::merge` refuses any merge with a TrashNothing
account in it, forced or not, and reports a `TnUserIdMergeConflict` to Sentry.

The three helpers for reading an address are `User::tnUsernameFromEmail()` (bare or alias,
lowercased, `NULL` for a non-TN address), `User::tnEmailForUsername()` and
`User::tnDisplayName()` (`tricia.hayes` becomes `Tricia Hayes`, as Go's `CreatePartnerUser` makes it).

### Finding the addresses: not via the backwards column

Both passes have to narrow to Trash Nothing addresses first. That narrowing is done on the
address, `email LIKE '%@user.trashnothing.com'`, and deliberately **not** on the `backwards`
index, because `backwards` holds three different things for one address:

| Written from | `i9-g4707@user.trashnothing.com` becomes | Production rows |
|---|---|---|
| the address | `moc.gnihtonhsart.resu@7074g-9i` | 450,846 |
| `canon` (suffix and domain dots stripped) | `mocgnihtonhsartresu@9i` | 1,752,575 |
| nothing | `NULL` | 13,772 |

The canon form is the column's definition: V1's `User::addEmail` writes `strrev(canonMail($email))`
at both its insert sites, so the address-shaped rows are the deviation, not the target.

Filtering on one prefix reads a fifth of the table, and nothing reaches the NULLs. That is what
happened between 2026-05-14 and 2026-09: the check reported "roughly zero duplicates a day",
which read like success, while for each split member it could see only one of the two accounts
and so grouped each alone. 96 duplicate pairs accumulated, and the first symptom to surface was
a partner API `403 "Not your message"` when TN acted on a post owned by the account it could
not see.

The index was never earning its incompleteness: EXPLAIN shows the optimiser choosing a full scan
for either filter, because every prefix matches far too much of the table. Measured on
production over 4.2M rows, `backwards` takes 3.3s and finds 94 of the 96, the address takes 5.1s
and finds all 96. The per-tick pass pays neither, since its `id >` range narrows on the primary
key first.

### Listing the groups

```bash
php artisan tn:sync --report-duplicates
```

is read-only. It lists each group of accounts sharing a username with each account's
`tnuserid` and message count, calls out groups whose accounts carry **two different
tnuserids** (a member who re-registered on TN, or a username released and retaken by somebody
else - only a person can tell which), and moves no cursor.

**Key functions**:
- `User::isTN()` - Check if user is from TN
- `User::findByTNId($id)` - Look up user by TN ID
- `User::removeTNGroup($name)` - Remove `-gxxx` suffix from display names
- `users:fix-tn-names` (daily) - Names a member who has no name from the group alias they came in on. It leaves alone any member whose name is already `User::tnDisplayName()` of one of their usernames, and never derives a name from a bare `username@` address, where a hyphen belongs to the username
- `User::canonMail($email)` - Normalize TN email addresses
- `User::tnUsernameFromEmail($email)` - The TN username behind a bare or per-group address

### Splitting an account that holds two members

When one Freegle account turns out to hold two Trash Nothing members (two usernames, and TN's
API gives the second one a different TN user id), `tn:split-shared-account` moves the second
member out onto a new account with their TN user id, or the account they already have:

```bash
php artisan tn:split-shared-account <freegle-user-id> <tn-username> <tn-user-id>          # report only
php artisan tn:split-shared-account <freegle-user-id> <tn-username> <tn-user-id> --commit # write it
```

Without `--commit` it writes nothing and prints, per table, how many rows would move and on
what evidence, plus the chats it cannot attribute and why. It prints ids and counts only.
`SharedAccountSplitter` holds the rules:

- An address moves when it carries the username; a post moves when one of those addresses sent it.
- A member's alias stands for a Freegle community when its posts went there, or when it first
  reached us within `SAME_MOMENT_SECONDS` of the account joining that community (TN added both
  at once). A membership moves when only the moved member's aliases stand for its community, is
  copied (dated when their alias for it first reached us) when both members' do, and stays
  otherwise. Membership history moves on the same join-time match.
- A chat moves when only the moved member could have written in it: the account's own post
  in it was theirs, and every message the account wrote came after their alias for the post's
  community first reached us and before the other member had one. A chat both could have
  written in, or that nothing ties to either, is **undecided** and stays; name it in
  `--move-chats=` to move it after looking.
- Promises, collections and reneges about posts in moved chats move with them, and ratings,
  arrangements and expected replies with people the account now only chats with as the moved
  member. Logs move when they are about a moved post, or are a community log for a moved or
  copied membership at the moved alias's time. Other logs stay.

`--commit` does it in one transaction of single-row updates, each re-asserting the current
owner, so a row that has changed since the report aborts the whole split. Before committing it
writes the SQL that undoes it (under `storage/app/tn-splits/`, or `--rollback-file=`) and logs
`User`/`Split` on both accounts. A second run finds nothing to move. It refuses an account that
does not hold the username, unless the member's own account does; a TN user id held by a deleted
account, or by an account without that username; the account's own TN user id; and an account
whose only TN username it is.

**A member who already has an account.** The posts API makes one at their first post, and a partner
call at their next join, so the second member may hold their TN id before anyone splits them out.
Everything then moves onto that account, which keeps its preferred address. A partner call moves
only the address, so a run can find no addresses left and still move posts and memberships, and the
aliases already moved still count as evidence.

A row that account already has the twin of cannot move, because of the table's unique key, so it
stays and the report lists it (`Already on the account they have`): a membership, a chat with the
same person, a rating, an arrangement, a promise or a collection. A chat left this way cannot be
named in `--move-chats=`, because a person has to read the two.

## Integration Mechanisms

### Message Delivery (Email-Based)

TN sends messages to Freegle via email with special headers:

| Header | Purpose |
|--------|---------|
| `x-trash-nothing-source` | Message source (Facebook, Web, Mobile) |
| `x-trash-nothing-user-id` | TN user identifier |
| `x-trash-nothing-post-id` | Unique TN post ID |
| `x-mailer` | May indicate TN app |

The `sourceheader` field stores the message origin:
- `TN-Facebook` - Posted via TN Facebook integration
- `TN-Web` - Posted via TN website
- `TN-Mobile` - Posted via TN mobile app
- `Platform` - Posted via Freegle directly

### Post Ingestion via API, and the email cutover

Posts are moving from the email path above to the TN public API. `tn:sync`
(`TNSyncCommand`) drives `PostSyncer` → `GroupPostIngestionService`. The email
path (`IncomingMailService`) is deliberately frozen and untouched.

The posts sync talks to a different TrashNothing API from the rest of `tn:sync`, and
it needs its own key. `FREEGLE_TN_API_KEY` is the partner key for the `/fd/api`
endpoints (ratings, user changes), sent as `?key=`. The posts sync reads the public
developer API at `trashnothing.com/api/v1.4`, sent as `?api_key=`, which only accepts
a key issued at `trashnothing.com/app/developer`: that is `FREEGLE_TN_PUBLIC_API_KEY`
(`freegle.trashnothing.public_api_key`). Neither key is accepted by the other API. The
public key falls back to the partner key only so a development environment with one
key still runs; on production the fallback means every posts call answers
`401 Invalid api_key parameter`, which the `tn:sync (posts)` scheduled-outcome check
reports. TN must also enable `freegle_group_ids` on posts for the specific developer
key in use, or every post arrives with moderator messaging disallowed.

**`FREEGLE_TN_INGEST_POSTS_VIA_API` is the single switch for the whole cutover.**
It is one flag rather than a staged pair because neither half is safe alone: the
API on with email still routing double-writes every post, and email off with the
API off drops TN posts entirely. Pre-cutover comparison uses `tn:sync --dry-run`
and `tn:parity-check`, neither of which needs the email path switched off. On, it:

| Effect | Where |
|---|---|
| `tn:sync` ingests posts from the TN API | `TNSyncCommand` |
| `tn:check-usernames` runs daily (it uses the same public API key) | `routes/console.php` |
| The email path stops **routing** TN group posts (it still **archives** them) | `TnEmailRoutingGate`, called by `IncomingMailController` / `IncomingMailCommand` |
| `tn:verify-email-coverage` starts running hourly | `routes/console.php`, and the command's own guard |
| The `tn:sync (posts)` scheduled-outcome check goes live | `ScheduledOutcomeRegistry` |

Five differences from the email path are intentional, not bugs, and all matter
when reading any coverage report:

- **The poster is resolved through `users.tnuserid`.** The API's `user_id` is TN's own
  id, never a Freegle id, and `users.tnuserid` (unique, written by the partner
  membership-add flow) is the only mapping. Treating the number as a Freegle id would hand
  the post to whichever unrelated account holds it. A TN user Freegle has never met is not
  skipped, unlike the email path, which drops the post as `Post from unknown user`:
  `TnUserProvisioner` asks TN who they are and creates them (below).
- **The member chooses the community.** TN's out-of-spec `freegle_group_ids` lists the
  Freegle communities the member picked for this post, and the post goes on one of them:
  the one whose area contains it, otherwise the one whose centre is nearest, wherever the
  post is (`PostSyncer::placement()`). A chosen community that is not published is passed
  over. Only a post that names none is placed by its own lat/lng, via
  `Location::groupsNear()`, on the local community. TN's `group_id` is never used: it is
  TN's internal ID and drifts from Freegle's boundaries.
- **Crossposts collapse.** TN gives every per-group copy of a post its own post
  id and emails each one, so the email path creates N messages for an item
  crossposted to N groups. The API path ingests only the source post (empty
  `group_id`) and discards the copies, letting Freegle's own rippling do the
  cross-posting — see `GroupPostIngestionService::REASON_CROSSPOST`. Note the
  flag does **not** reach into rippling to say so: `ExpandService` never reads
  it, and holds back only a message whose post id another live message still
  carries ([rippling-algorithm.md §4b](rippling-algorithm.md)). So an
  API-ingested post that lands beside unmerged email-era copies of the same item
  sits out until `tn:merge-crossposts` collapses the set, flag or no flag —
  during the cutover, watch `tn_duplicate_sat_out` in the `ripple:expand
  complete` stats, and run the merge (by hand on the batch host, as below) when
  it climbs.
- **The subject's type prefix is normalized.** The email path keeps whatever
  prefix TN put in the email subject, which is what the member typed — `OFFERED:`
  is common. The API path always synthesizes `strtoupper(type) . ': '` from TN's
  own `type` field, so the same post reads `OFFER:`. Both resolve to the same
  `Message::determineType()`, so this is a naming convention rather than a
  content difference, and `ParityComparer` canonicalizes it before comparing
  subjects — otherwise every such post fails parity twice (same-group content
  and Loki entry) and buries the real mismatches.
- **The subject keeps the member's own place text.** TN's `title` ends in the member's
  own words for where they are, in no fixed shape: a town, a street, or the whole postcode
  ("(LE2 3HE)", "(Hilmorton road 101 cv22 5aj)"). Ingestion keeps it as typed. Trash Nothing
  asked us not to change it: members choose the description more reliably than the map point,
  so when the two disagree, moderators raise it with the member and the member edits the post
  on Trash Nothing. The location (`lat`, `lng`, `locationid`) is still mapped from the
  coordinates. `messages:remap-subjects` leaves TN posts (any with a `tnpostid`) alone for the same reason, and
  `ParityComparer` compares subjects without their bracket, because the email path carries the
  bracket TN wrote per group.
- **A TN edit keeps the member's words too.** `applyPatchMessageCore` never rebuilds the subject
  for a partner edit: an edit that only moves the map point updates `lat`, `lng` and
  `locationid`, and leaves the subject. Trash Nothing sends the member's new subject when they
  change the text.
- **An edit that moves a post into another community moves the post.** When a TN edit
  (`PATCH /message/tn/:tnpostid`) changes a post's coordinates from a point in its home
  community to a point that `location.ClosestGroups` places in another, `message.RehomeTNMessages`
  withdraws it and posts it again there. It does nothing when the coordinates did not change, when
  the old point was not in the home community (so Go and the batch might disagree about it), when
  the member chose the home community (its copy allows moderator messages), when a moderator is
  holding the post, has sent it back or turned it away, when it has an outcome, when the member is
  moderated on the old community or banned on the new one, or when the new community already
  removed or turned away a copy. A move deletes the old home copy and the rippled copies no moderator touched, so
  the post can ripple back to them; any other copy is marked removed, which keeps it out. It deletes the
  reach and browse index rows, writes a Pending home copy on the new community (or makes a copy
  already rippled there the home copy) for the content check, and gives the member the
  `tn_unaddressed` membership ingestion would. When another post of the same TN post is already
  live on the new community, the moved one is withdrawn instead.
- **One TN post is one message.** The API path's idempotency guard
  (`GroupPostIngestionService::existingMessage()`) matches the TN post id on any
  group. A post can resolve to a different group on a later read (one on the line
  between two groups, or a member who changes the communities they chose), and the sync
  reads each post more than once, so a check scoped to the resolved group would place it
  twice.
- **A post that fails part-way is taken back.** `createMessage()` has no transaction. If a step
  after the `messages` insert fails, the row is soft-deleted and its `tnpostid` and `messageid`
  cleared, as the email path does for a lost create race, so the next read creates the post
  again and the guard above does not call it a duplicate.
- **Deletion is final.** The same guard counts a *deleted*
  message as already ingested, unlike the email path's `findLiveTnMessage()`,
  which skips deleted ones. Deleting is a decision — a moderator, the member, or
  a user purge — and every overlapping sync window re-fetches the post, so
  ignoring `deleted` here would resurrect it repeatedly. The skip is reported in
  Loki with `existing_deleted` set, so it is distinguishable from a plain
  idempotent skip. To deliberately re-ingest one, clear its `tnpostid` (and
  `messageid`) on the deleted row and re-run the sync for that window — which is
  exactly what the two paths that soft-delete a TN message as a *duplicate*
  (the email path's lost-create-race branch and `TnMergeCrosspostsCommand`)
  already do.
- **`sourceheader` is `TN-API`**, not the email path's `TN-Web` / `TN-Facebook` /
  `TN-Mobile` (the API returns no posting-client field). Only the `TN-` prefix is
  load-bearing, and it has to be there: `LoveJunkInvoiceService` splits the monthly
  TN invoice on `sourceheader LIKE 'TN-%'`, `LoveJunkService` attributes the post's
  source by it, and `ProcessBackgroundTasksCommand` uses it to skip creating
  freebie alerts for TN posts, which TN syndicates itself.
- **The sender is the member's TN address**, as on a post TN emails to the group:
  `fromaddr` and `envelopefrom` on the message and its `messages_history` row, and the
  From line of the synthesized message, come from `User::tnAddress()` (the preferred email
  when it is a TN address, otherwise the newest one). `MessageHistory.vue` says "via
  TrashNothing" only when `fromaddr` is a TN address, and `FindPartnerOwnerForMessage` lets
  TN's partner key act as the owner only of a post whose sender is in TN's domain. Posts
  ingested before this had no sender; `tn:backfill-post-senders` fills them in. A member with
  no TN address at all posts with none.

**Routing matches the email path**, including approval. A post from an unmoderated
poster (`ourPostingStatus` `DEFAULT`/`UNMODERATED`, which is also the fallback used
when the poster isn't a member of the group the post went on) is *not*
approved on arrival: it lands Pending, and `messages:contentcheck` promotes it
within a minute if clean, or holds it for a moderator if a concern keyword or
content rule matches. `GroupPostIngestionService` deliberately does not notify mods
or add such a post to the spatial index — both belong to the content check, so a
clean post makes no mod work and a flagged one is never live in the meantime.
A member whose `ourPostingStatus` is blank is moderated, as on the email path, on the web
and in the content check: the post waits for a moderator, who is notified when it arrives.
Ingestion now gives the poster a membership with `ourPostingStatus` `DEFAULT` (below), but a
post from before that, or from a poster banned from the group, has no membership row, so
`ContentCheckService::isUserModerated()` applies the same `DEFAULT` fallback for a post with a
`tnpostid`; without that they would sit in the mod queue with nothing able to promote them.

**A stale spatial-index location costs the post its location, not the post.** The
spatial server keeps its own R-tree, rebuilt from MySQL on its own schedule, so its
nearest-postcode answer can name a `locations` row that has since been purged or
renumbered. `users.lastlocation` is a foreign key, and both paths can write it *inside*
message creation, so an id that is no longer in `locations` throws there and takes
the whole post down rather than just its location - it routes Pending and creates no
`messages` row at all. `GroupPostIngestionService` and
`IncomingMailService::createGroupPostMessage()` therefore both check the id exists
before trusting it, and log `TN-SYNC-TRACE [LOCATION-STALE]` when it does not.

Photos come from the API's own `photos[].images` array rather than being scraped
out of the post body. TN documents that array as ordered *smallest to largest*
(`PublicApi/docs/Model/Photo.md`), so `GroupPostIngestionService::bestPhotoUrl()`
takes the **last** entry — taking the first ingested a thumbnail where the email
path got the full-size image. The post's text still ends with TN's "Check out the
pictures at:" and a `trashnothing.com/pics/` address, sometimes the address alone;
`App\Support\TrashNothingPicLinks::strip()` takes it out on both paths, since the photos
are already attachments.

`tn:parity-check` reclassifies two families of TN-side mutation rather than
failing on them, because nothing on the Freegle side can prevent either: a post
whose `date` was bumped out of the query window, and a post whose **title** TN
edited after the partner email was sent (the email path records the subject at
send time, the API path records the title as it stands now). Both are detected
the same way — `expiration` is pinned at original-publish + 90 days while `date`
moves on a repost or edit, so `expiration - date != 90 days` means TN mutated the
post. The title check is deliberately narrow: it applies only where the subject
is the *sole* disagreement on every layer, since a subject difference is also
what a genuine truncation or encoding bug would look like.

**Run it against a database that has the groups.** The email side is driven by
TN's post-log CSV, whose `To` is `<nameshort>@groups.ilovefreegle.org` — the
group's Freegle `nameshort`, not TN's numeric `group_id` (that appears only in
the API path's post JSON). `IncomingMailService` resolves it by `nameshort` and
drops the post as "Post to unknown group" if there is no such row, before
writing anything, so on a disposable parity database cloned without those groups
every post vanishes and Layers 3-5 compare zero pairs — a PASS that checked
nothing. `ParityComparer::parseUnknownGroupDrops()` counts those drops per
group, the report lists them, and `tn:parity-check` fails outright when they
account for the whole email side.

### Posters Freegle has never met

`TnUserProvisioner`, called from `GroupPostIngestionService::ingest()`, turns a TN `user_id`
into a Freegle user:

1. A live user with that `users.tnuserid` is used, with no call to TN. A deleted account does
   not count: it is never handed the post, and while it still holds the id the post is skipped
   (`tn-account-deleted`, below).
2. Otherwise it asks TN's public API, `GET /users/{id}`, with the developer key as `?api_key=`
   (a header gets 401), paced by the rate limiter the posts sync shares. TN's errors are
   `text/html`, so the status is read before the body is decoded. The call gives up after 10
   seconds (5 to connect), because it holds up the whole sync. The lookups for an existing
   `tnuserid`, and for the winner of a lost race below, read the primary: a poster created a
   moment ago may not be on the replica yet, and missing them there fails the post on the
   unique index.
3. The username gives `username@user.trashnothing.com`, which TN confirm is deliverable, so a
   reply to the post reaches the member.
4. A user is created: display name from the username, TN's first and last names, `about_me` and
   `reply_time` when given, the bare address as preferred, and no `lastlocation`, so the first
   post goes Pending as an unmapped user. An account holding that username is never linked,
   however closely it matches, because only a TN id says who someone is. If an account holds
   the bare address it moves here, deleted or not, since TN has just said this id has this username, and the move
   is reported to Sentry. The address is taken from whichever account holds it at the moment of the
   move, which may not be the one checked first, and the report flags that account's TN id when
   it holds another (`User::takeTnAddress`).

It writes user data only. The one membership the post needs is written by ingestion, as for
any poster. When no user can be had the post is skipped with a `routing_reason`:

| `routing_reason` | Cause |
|---|---|
| `Post from unknown user` | TN has no such user (404), or no usable username for them. TN answered, so this is final, and the answer is remembered for an hour |
| `tn-user-lookup-failed` | TN could not be asked (network error, timeout, 408, 429, 5xx, Cloudflare challenge). Transient: the sync stops here and the next run asks again, below. Written to Loki only if the post is finally skipped, as `tn-user-lookup-gave-up` |
| `tn-user-lookup-refused` | TN answered with a client error other than 404 (400, 410, 422, 451 and the like). It is about this poster and a retry gets it again, so it is final like a 404, and remembered for an hour like one |
| `tn-user-lookup-gave-up` | TN could not be asked about this post's poster for 30 minutes. The post is skipped so that one poster cannot hold up every post behind it |
| `tn-user-lookup-key-rejected` | TN rejected the public API key (401 or 403 without a Cloudflare challenge). Every lookup fails until the key is fixed, so the sync does not stop: the post is skipped as a miss and the posters Freegle already knows keep coming in. Sentry hears about the key at most once an hour |
| `tn-account-deleted` | A deleted account still holds the `tnuserid`. It is unique, so no live account can be given it, and a post is not handed to a deleted account. Deleting is a decision (the member leaving, or a merge) and the provisioner does not take the id back. Forgetting the account clears it (`User::forget()` and `UserManagementService::forgetUser()` both do), after which the poster's next post finds or makes a live account. Checked before TN is asked |

**A failed lookup stops the sync, for a while; an answered one does not.** A post whose poster
TN would not answer for cannot be judged, and passing over it would put it behind the stored
cursor for good. So `PostSyncer::sync()` stops at the first one (`stalledAt()`), and `tn:sync`
holds the stored date back to the start of the window it stopped in, even when ratings or
user changes saw later dates. That is the stored date less the 10 second overlap on a normal
run, so the date it already had; it is a day boundary only when a backlog is being read.
Nothing is lost by re-reading: ingestion skips a post it already has, and ratings and changes
are idempotent. The same goes for `tn:verify-email-coverage`: a
backfill whose poster lookup failed is neither remembered as backfilled (it would come back as a
repeat miss and fail the run) nor counted as a failure, and is tried again next run.

The date is held at the start of the window, not at the stalled post's own date, to save
re-reading the posts before it. `/posts/all` takes no sort parameter and TN documents it as
sorted by date, newest first, so the posts the run has not reached are older than the one it
stopped on. A date at the stalled post would pass them for good. The cost is a `duplicate`
routed entry for each post already ingested, on each retry, and the retries are bounded by the
give-up count below.

Only a failure to ask is retried: a network error or timeout, 408, 429, 5xx, a Cloudflare
challenge, and a 200 that is not JSON. Any other 4xx is TN's answer about that poster, so it is
`tn-user-lookup-refused` and the sync moves on. It is logged each time, and Sentry hears of each
status once a day. A rejected key (401/403) is neither: it says nothing about the poster and
fails every lookup until it is fixed, so holding the window for it would only hold up the posts
behind. The post is skipped as `tn-user-lookup-key-rejected`, a miss that
`tn:verify-email-coverage` shows and, with auto-ingest on, asks about again on each run until the
key works or the post is too old. In that backfill a rejected key is "try later", like a failed
lookup.

The wait is bounded, because with API ingestion on the email path no longer routes TN posts, so
one poster that always fails would otherwise stop every post behind it for ever.
`TnUserProvisioner` times the failed lookups of each TN poster from the first one, in the cache
(kept 24 hours; a lost race with no winner counts too), so all of one poster's posts share a
clock. After 5 minutes (`LOOKUP_WARN_AFTER_MINUTES`) Sentry hears of each of their posts as the
sync reaches it, so a wedge is seen early. After 30 (`LOOKUP_GIVE_UP_AFTER_MINUTES`) their posts
are skipped as `tn-user-lookup-gave-up`, Sentry hears again for each, and the window moves on.
The limits are minutes, not runs, so they do not change with how often `tn:sync` runs. An
answer, whatever it is, is not a failure: it does not start the clock, so a 404 poster ahead of
a failing one cannot hide it. An answer that settles the poster (an account, a 404 or a refusal)
also clears a running clock, so a poster TN failed for and then answered for starts again from
nothing. A dry run times nothing. A given-up post
is still looked up if it is read again later, and ingested if TN answers by then. A rejected key
is not timed.

A post held for a retry writes no routed Loki entry. The stream carries one entry per post, so
the entry is written when the post is ingested or skipped, whichever reason it ends with.

TN's final answer about a poster is remembered, so the same poster is not asked about again
for each of their posts in each overlapping sync window. A 404, a user with no usable username
and a refusal are each cached for an hour per TN user id (`ANSWER_TTL_MINUTES`), with their
reason kept (`TnUserProvisioner::failFinal()`). It is an hour because the answer can be wrong, as
with a bad base URL, a 404 from an edge, or a member too new to be on TN's replica yet: until it
expires every post by the poster is skipped, and putting the cause right does not bring them back. Nothing else is: a failure to get an answer is asked again,
as above, and a deleted account holding the `tnuserid` is decided from
Freegle's data each time, so one that has been put right takes effect at once. An account that
gets the `tnuserid` meanwhile (the user-changes sync can stamp it) wins over a remembered answer,
because the account lookup comes first. A dry run reads the remembered answers and writes none,
and `--local-testing` does neither. A member who is given a username within the hour is created
on the first post after the answer expires.

`tn:sync` and the hourly `tn:verify-email-coverage`
backfill can provision the same poster at once; the loser of the `tnuserid` unique index takes
the winner's user. In dry-run nothing is written and each would-be write is a
`TN-SYNC-TRACE [WRITE]` line. With `--local-testing` the answer comes from
`tests/fixtures/tn_sync/users/{id}.json`.

Expect API-side Pending against email-side Dropped for the same post when the poster is new.
That is a deliberate difference, like the others above.

A post that could not be saved is reported as `Failure` (a temporary failure) on both paths, not as
Pending or Dropped. `ingest()` returns `failed` for it, with the reason `message-create-failed`. A
post found already saved is `skipped` and counts as Dropped. On the email path a failed save is
rolled back whole (the writes are one transaction) and answered 503 or exit code 75, so Postfix
tries the mail again; the API path writes row by row and does not do that.

### Posts nobody chose: unaddressed TN posts

TN's out-of-spec `freegle_group_ids` field lists the Freegle groups chosen for **this post**
that the poster has consented to posting to (per post, not a list of their memberships: a member of two
communities who posts to one gets only that one, checked against TN on 2026-11-08).
`PostSyncer::placement()` puts a post that names any on one of them, and stores
`messages_groups.mod_messaging_allowed = 1`. A post that names none is placed by its
coordinates on the local community, which the poster never asked for, and stores 0
(default-deny for TN posts, table default 1 for everything else). A post with 0 there is
**unaddressed**: nobody on Freegle has any standing to moderate it in the usual sense,
because the person behind it did not choose that community for it.

The choice is the member's, made on TN for each post. Their memberships play no part in
placing it: a member of one community who posts from inside another's area, naming their
own, goes on their own; one who names none goes on the local community, unaddressed, even
if they are a member there (decided 2026-11-08, Discourse 10315).

The rule is read off the **origin** row (`rippled_in = 0`). The rippling engine inserts
its copies without the column, so they take the table default and would otherwise make
every rippled copy of an unaddressed post read as addressed.

**The poster's membership is moving to carry the same answer.** After routing,
`GroupPostIngestionService::recordMembership()` makes sure every TN post has a membership
behind it. A poster with no membership of the group gets one either way, Member, Approved, with
`ourPostingStatus` `DEFAULT`, not blank, because `isUserModerated()` reads a blank status as
moderated and would hold the poster's posts:

- **Unaddressed:** an **implicit** membership (`implicit = 1`, `added_origin =
  'tn_unaddressed'`) with mail off (`emailfrequency`, `eventsallowed` and `volunteeringallowed`
  all 0), because the poster is told nothing; digests already skip TN
  users, and the events and volunteering roundups would otherwise mail them from a group they
  never chose. When the post ripples they are joined to the communities it reaches in the same
  quiet way, with no intro mail ([rippling-algorithm.md](rippling-algorithm.md)). The join log is `TrashNothing unaddressed`, made by nobody.
- **Addressed:** an ordinary one (`added_origin = 'partner'`) with the column's mail defaults,
  the same as TN's own partner add, logged `via partner` by the member.

Both write a `memberships_history` row with the same origin, in one transaction with the
membership and the log. `memberships:process` sends no per-group welcome for a
`tn_unaddressed` row and leaves those joins out of the "seen on many groups" check, as it does
for a ripple join; birthday appeals, the volunteers named in the onboarding tips and the story feeds leave out
`implicit = 1` memberships, and a TrashNothing member is asked for their story only as a member of a community
they chose (`User::choseAnyOf`). Freegle's own mailings, the Stories newsletter, the engage mails
and Community News, leave out TrashNothing members altogether, whatever memberships they hold
(`User::scopeNotTrashNothing`, `User::isTrashNothingAccount`). A moderator cannot add a
TrashNothing member through `PUT /memberships`: they join through TrashNothing, and the add would
turn a placement into a membership they never chose. An existing membership keeps its `added_origin`. A post that **is**
addressed clears an implicit or ripple membership through `RippleEngagementService::clear`,
logging `TrashNothing-placed membership became ordinary: consented through TrashNothing` for a
`tn_unaddressed` row (a ripple membership gets the `Ripple-created ...` wording); consent
only goes one way, so a later unaddressed post leaves an ordinary membership alone. The membership is also what lets the post auto-approve: `AutoApproveService::shouldApproveOnGroup` releases a
Pending post only for a poster whose membership of the group was added more than 48 hours ago
(`MEMBERSHIP_HOURS`), and it used to hold a TN poster's post for good because there was no
membership to read. So a TN API post flagged by the content check, unaddressed ones included,
now goes live about 49 hours after the placement, like an ordinary member's. That is deliberate.
A moderator can still approve or delete it first.

**A banned poster's post is not placed.** A Freegle member banned from a group can't post to
it, and nor can a TrashNothing one. Ingestion checks `users_banned` before it writes anything
and skips the group with `REASON_BANNED` (`post-skip-banned` in Loki): no message, no
membership. Each post goes to one group, so a post skipped here is not ingested at all. The trace tag is `TN-SYNC-TRACE [MEMBERSHIP]`, which the parity comparison
ignores.

**Leaving a group does not clear a posting restriction.** When the poster has no membership of
the group, ingestion reads the last `OurPostingStatus` log for them there, which ModTools writes
with every change. Can't Post (`PROHIBITED`) drops the post; Moderated holds it for a moderator
and the new membership is written as `MODERATED`. Anything else, or no log, is treated as before.

The membership is written after the post, so a failure there keeps the post and leaves the
poster with no membership. The write is retried on a deadlock, and a failure goes to Sentry.
`tn:reconcile-memberships` (`TnMembershipReconcileService`, hourly while the API path is on)
then writes it for any TN API post from the last seven days whose poster has no membership of
the group, unless they are banned or have left it since; each repair is reported to Sentry
too. A post that fails to ingest at all is reported, and `tn:verify-email-coverage` fetches it
again from the email archive.

Posts that arrived unaddressed before ingestion made memberships have the flag and no
membership. `memberships:backfill-tn` (`TnMembershipBackfillService`; dry run unless `--send`,
safe to run again) reads only their own rows (`rippled_in = 0`, `mod_messaging_allowed = 0`,
live or not) and, for each poster and group, writes the membership ingestion would through
`GroupPostIngestionService::writeMembership`, dated from their earliest such post there. An
earlier addressed post to the group does not stop it: consent lives on the membership, and a
poster with none has left since, so being placed back makes a new implicit row, as ingestion
does. It skips a banned or deleted poster, a poster with no `tnuserid` (the first API posts,
before posters were resolved through it, went to whichever account had TN's id or to a stub
made with it). An addressed TrashNothing post to the group since a membership was added is
consent, as for ingestion: an API post that named the group, or one that came by email, since
TrashNothing emails a post only to groups the poster joined there. An implicit membership (TN
or ripple) is then cleared with the "became ordinary" log. An ordinary Freegle post is not
consent to a placement, because nothing live clears one for it; a ripple membership is cleared
for one by the engagement pass instead. Any other membership is left alone: an ordinary
membership is never made implicit, a `tn_unaddressed` row without `implicit` included (it was cleared, or merged with a membership
the member chose). It lists every pair with its contact
under the old mixed-poster rule (one addressed post on any group opened every group) and per group
(an ordinary membership of that group after the run), and counts the pairs that lose and gain
contact when contact is decided per group.

A post with no `freegle_group_ids` field at all is read as unaddressed, but `PostSyncer`
reports it to Sentry once a run: TN enables the field per API key, and a key without it would
make every poster implicit. An empty list is the poster's choice and is not reported. The
checks below still read `mod_messaging_allowed`.

`iznik-server-go/modmessaging` is the one place that decides this, and everything else
asks it:

| Question | Function |
|---|---|
| Is this post unaddressed? | `PostIsUnaddressed` |
| May this community's moderators contact this person? | `ModsMayContact` (`MembershipAllowsContact` for a row in hand) |
| Which of these people are TrashNothing members? | `TrashNothingMembers` / `IsTrashNothingMember` |
| Take an unaddressed post off the platform | `RemoveUnaddressedPost` |

Contact is decided **per community, from the membership**. Anyone who is not a TrashNothing
member can be contacted. A TrashNothing member can be contacted by a community's moderators
only through a membership of that community they chose: Approved, `implicit = 0` and
`rippled = 0`. A placement, a ripple join, or no membership because they have left all
refuse. Their posts and memberships elsewhere count for nothing; the old "mixed poster" rule,
where one addressed post on any group opened every group's moderators to them, is gone. The
batch has the same rule as `User::modsMayContact()`.

What changes as a result:

- **Reporting never reaches a moderator.** An ordinary report is a User2Mod chat message
  that `CreateChatMessage` turns into a review verdict. For an unaddressed post there is
  no team to send it to, so `MessageReportModal` calls the `Report` action on
  `POST /message` instead, and `CreateChatMessage` intercepts the legacy route (stale app
  bundles) and writes no chat message at all. Either way the verdict is recorded, and at
  the SAME quorum of two distinct reporters (`microvolunteering.ApprovalQuorum`) the post
  is removed rather than sent for review. A reporter counts if their account is more than
  seven days old and belongs to any community (`distinctRejectCount`). The mod-is-quorum shortcut deliberately does not
  apply: a single click must not delete a post network-wide with nobody able to see it.
- **Removal is soft and audited.** `RemoveUnaddressedPost` soft-deletes every
  `messages_groups` row and the message, freezes `rippling_reach` to `held`, queues the
  freebie-alerts removal, and writes one `logs` Message/Deleted row per group with
  `byuser` NULL. Nothing reviewed it, so it has to stay recoverable and visible.
- **Moderators get Approve and Delete, not Edit or Reply.** ModTools hides Edit, Blank
  Reply and every standard message, and forces Reject onto the existing no-message path.
  The server enforces it too: `handleReply` and `PatchMessage` 403, `PutChatRoom` refuses
  a mod opening a chat to such a member, `PostMemberships` refuses `Leave (Approved)
  Member`, and `ProcessBackgroundTasksCommand` sends nothing for a task that reaches it
  anyway.
- **The member is flagged on the members page.** The memberships payload carries
  `mod_messaging_allowed` per member (batched in `enrichMembers`), and `ModMember.vue`
  shows a notice saying this is a Trash Nothing user who did not choose the community and
  cannot be contacted.
- **The post is flagged in the mod queue.** `ModMessageTnNotice.vue` explains the same
  thing about the post, in three variants. On the Edits page it reads "accept or reject
  their edit", matching the two buttons there. Elsewhere it is keyed on whether the copy
  being administered is live: awaiting a decision reads "approve or delete on what you can
  see", live reads what a report will do. Keyed on the CONTEXT copy's collection, not the message-wide `pending`
  - a post can be live on one community while still pending on another.

Members are **not** restricted: an ordinary freegler can still reply to one of these
posts, and the reply relays back to TN as it always has. The restriction is about
moderators, who are the ones with no relationship to the poster.

### Contacting a TrashNothing member

`MayContact` (`ModsMayContact` for one person acting) gates every way a moderator writes to
someone: starting a User2Mod chat (`PutChatRoom`), writing in one (`CreateChatMessage`), Mail and
the member standard messages (`PostMemberships` `Leave (Approved) Member`), and a reply about a
post (`prepareModReply`). Support and Admin act for Freegle as a whole, so the rule does not bind
them: `MayContact` passes them, the members list and the post's `canmessageposter` show them the
buttons, and `ProcessBackgroundTasksCommand` sends a task whose `byuser` is Support or Admin.
`ProcessBackgroundTasksCommand` checks again before it sends a standard message, so a task
queued before the member left sends nothing. `Reject` and `Delete Approved Member` remove the
membership first, so the table can no longer answer by the time the task runs. `PostMemberships`
decides before it deletes and puts the answer in the task as `modsmaycontact`, which the batch
uses in place of the lookup. A task without the key (every other action, and tasks queued before
it existed) still asks the table.

- **A chat closes when they leave.** `PutChatRoom` still hands back an existing room, so the
  moderators can read it, but `CreateChatMessage` refuses their messages in it, so an old chat
  can't get round the rule; only a new chat is refused outright. The member can still write;
  that is how someone banned appeals. The chat payload carries `modsclosed` for the moderators,
  and `ModChatFooter` shows a notice in place of the reply box. A refused new chat comes back as
  a 403 that `stores/chat.js` treats as expected rather than an error, and `ChatButton` says
  why instead of opening anything. A moderator's reply by email to a chat notification is held
  to the same rule: `IncomingMailService::handleChatNotificationReply` drops it before writing
  anything, with the routing reason `Moderator reply to a chat closed to moderators`, so no
  chat message exists and nothing is mailed to the member. The member's own reply, and Support
  or Admin, still go through.
- **Notes in chat review follow the same rule.** A moderator writing into a chat between two
  members (`CreateChatMessage` on a User2User room they are not in) speaks for no one
  community, so `MayContactThroughAnyGroup` needs each TrashNothing member in it to have
  chosen a community the moderator moderates.
- **The post says whether its poster can be written to.** `canmessageposter` on each of the
  post's groups folds the rule in, so ModTools stops offering Blank Reply and the standard
  messages once a TrashNothing poster has left.
- **The members list follows the row.** `mod_messaging_allowed` on each member is
  `MembershipAllowsContact` for that membership, with the TrashNothing check batched for
  the page.
- **Moderators' messages are signed.** TrashNothing shows our mail to its members as coming
  from a Freegle user, so the "{Group} Volunteers" or moderator sender name is lost.
  `TrashNothingSignOff` adds "From the volunteers who run {group}" to the body of a
  moderator's chat message (`ChatNotification`) and of a standard message or reply about a
  post (`ModStdMessageMail`) to a TrashNothing member. A chat mail signs only the new message,
  not the earlier ones it quotes.
- **A replier has a membership.** TrashNothing joins its members to a community before they
  can reply to its posts by email: of 28,051 TN replies to Freegle posts in the 30 days to
  2026-11-03, 28,027 came from someone who had joined a community the post was on before
  replying, 19 from someone who joined just after, and 5 from someone who never joined. So
  moderators deal with a TN replier through that membership (ban, chat review), and there is no
  separate report path to TrashNothing. A TN account replying on Freegle itself is joined like
  anyone (`CreateChatMessage`, and a `replied` join through `PUT /memberships`), but a reply
  never makes an existing placement ordinary: `PUT /memberships` leaves a TN member's existing
  membership as it is, and `RippleEngagementService` does not clear a ripple join for their
  reply or write-back. Only choosing the community through TrashNothing does.
- **A ban takes their posts down.** Banning deletes the membership, so a placed post would
  stay up with nobody able to talk to its poster about it. Both ban paths (`DELETE /memberships`
  with `ban`, which ModTools uses, and the `Ban` action on `POST /memberships`) call
  `message.WithdrawPostsOnBan`. It withdraws the member's open OFFER and WANTED posts whose
  home is the community, as V1's `removeMembership($ban)` did, for every member, not only
  TrashNothing ones, and retires any copy still pending on a neighbour. A post still only
  pending is deleted instead. A post that rippled in from a neighbour is left to it.

### Verifying nothing is dropped after the cutover

Once the email path stops routing, `tn:parity-check` no longer works: it compares
what each path *wrote*, and only one path writes. `tn:verify-email-coverage`
replaces it, checking coverage only.

| Piece | Role |
|---|---|
| `TnEmailRoutingGate` | Decides which inbound mail stops being routed. Narrow by design — a wider predicate silently drops mail. It mirrors `IncomingMailService::route()` phase by phase and matches only what would have reached Phase 5, so chat replies, bounces, digest replies, auto-replies and volunteer mail all keep routing. |
| `ArchiveInventoryService` | Lists the TN posts that arrived in a window — the independent witness. Walks the archive via the shared `IncomingArchiveReader` (also used by `mail:recover-dropped-merged`); only the TN-specific selection and keying live here. |
| `CoverageVerifier` | Checks each against `messages.tnpostid` and classifies the absences. |
| `DeliberateSkips` | Ingestion's note of why it skipped each post for want of a user (TN post id and reason, in the cache), and which reasons are expected and which need a person. The verifier reads it. |
| `TNVerifyEmailCoverageCommand` | Orchestrates, backfills, reports. |

Both mail entry points archive the raw email *before* routing
(`IncomingMailController::receive()`, `IncomingMailCommand`), which is what makes
the archive usable once routing stops. Archive retention is 48h
(`mail:cleanup-archive`) and that is the hard bound on how far behind real time
verification can run — the default lag is 8h.

**Most absences are expected**, and a report that treated them as misses would be
unusable. `CoverageVerifier` separates crosspost copies (the largest category),
posts outside every group boundary, deleted posts, resolved outcomes
(`PostSyncer::RESOLVED_OUTCOMES`) and posts whose TN `date` was bumped out of the
window, from genuine gaps. Distinguishing them needs a single-post
`GET /posts/{id}` per absence — `PostSyncer::lookupPostById()`.

**`/posts/all` lists the posts TN holds until Freegle approves them.** TN emails a post to
the Freegle community the poster chose, but for some posts (a new member's, or one under
moderation) it does not publish it until a Freegle moderator has approved it. TN learns of
the approval from `/api/changes` (`ApprovedOrReposted`), then publishes the post. The feed
lists a held post at the date it was posted, so `tn:sync` ingests it like any other and
Freegle's own moderation takes over, as it did when the post came by email. Once the post is
approved, TN publishes it with a new date, and the sync meets it again and skips it as a
`duplicate`. Until 5 November 2026 the feed left held posts out, so coverage reports from
before then count them as genuine misses, roughly one addressed post in four or five.

The same command also runs every ten minutes over the last 70, stopping five minutes short
of now (`--recent=70 --auto-ingest --ingest-closed --max=100`, `routes/console.php`). It is
the second chance for a post the sync skipped as "try later" (TN could not be asked about
the poster, or rejected the key) and for anything else the feed missed, so a normal run
finds nothing. It ingests each missing post by id, and Freegle's own moderation then takes
over as it did when the post came by email. A post the poster had already closed on TN (`satisfied` or
`withdrawn`, which the check otherwise counts as an expected absence) is ingested too and
given its outcome by `ClosedPostOutcome`, so it still counts in the stats. That class
repeats the rules of `handleOutcome` in `iznik-server-go/message/message.go`, because batch
cannot call the Go API: Taken or Received is recorded and the post keeps its place, and a
post withdrawn while still Pending is deleted. The hourly run stays report-only and still
reports anything that was missed. A post ingestion skips for a reason it notes and a person has to
sort out, such as a TN username another member's account holds, is tried again on each run and
reported as "skipped by ingestion, needs a person", never as a failed backfill.

The out-of-boundary verdict asks `PostSyncer::placement()` the question ingestion asks,
with the **live** post's coordinates and `freegle_group_ids`, so a post that names a
community is never unplaceable. The archived email's
`X-Trash-Nothing-Post-Coordinates` header is only allowed to skip the lookup when the
email was not sent to one of our communities and the header names coordinates that resolve
to no group. An email sent to a community is the member's choice of it, and ingestion
places the post there wherever it is. A header that is missing or
unparseable establishes nothing and must never be read as "unplaceable": that
would file a real coverage gap in a bucket the report labels expected.

A post ingestion skipped for want of a user has no message, so asking only whether
`messages.tnpostid` exists would call it a miss on every run. When ingestion makes a final
decision not to place a post it leaves a note of the post id and the reason (`DeliberateSkips`,
in the cache, kept three days: longer than the 48 hours the archive lasts, which is as far back
as the verifier can look). The verifier reads the note after the `messages` check (a post with a
message is covered whatever a note says). What it does next depends on the reason.

Two reasons are skipped on purpose and are not a miss (`DeliberateSkips::EXPECTED_REASONS`): a
poster banned from the group (`banned`), and a post TN gave no user id for (`no-user-id`). The
verifier does not ask TN about these. It reports them as "skipped on purpose", with a count and
the reasons, in the command output and the `deliberate_skip` field of the Loki run entry. They are
not backfilled, cannot come back as a repeat miss and do not count towards the mass-miss cap.

Every other reason is still a miss. The note is read only to name the reason beside it: the post
is classified like any other, and if nothing explains its absence it is a genuine miss, with
`skip_reason` on the entry, `skipped=<reason>` on its line in the output, the count per reason
after GENUINE MISSES, and `miss_reasons` in the Loki run entry. That keeps these posts where the
backfill can retry them, and where a repeat fails the run:

- `Post from unknown user` and `tn-user-lookup-refused`: TN's answer may have been wrong, or may
  change.
- `tn-account-deleted`
  (`DeliberateSkips::NEEDS_A_HUMAN_REASONS`): only a person can put these right. The first one of
  the day for each reason is sent to Sentry from ingestion. For `tn-account-deleted` the member
  deleted their Freegle account but still posts on TN, and the id is released only when the
  account is forgotten, up to 15 days later, so those posts are lost unless someone acts.

`tn-user-lookup-failed` and `tn-user-lookup-gave-up` leave no note. Nothing was decided on the
first, and a post given up on is still wanted, so both stay misses and the verifier is the second
chance they get. A dry run and a `--local-testing` run write no note, and report nothing to
Sentry. A flushed cache loses the notes: a banned poster's post is a miss, backfilled, skipped
again and noted again.

Genuine misses can be backfilled automatically (`FREEGLE_TN_VERIFY_AUTO_INGEST`,
off by default) via `PostSyncer::ingestFetchedPost()`, which reuses the normal
ingestion path and tags the resulting Loki entry `backfill`. The rails are in the
command: source posts only, a per-run cap that alerts rather than backfilling en
masse, an age guard, and escalation when a post we already backfilled is still
missing. Note a persistent gap between TN's partner email feed and their public
API means a small residue of genuine misses is the expected steady state, so the
command fails only on those escalations, not on any miss at all.

Design rationale and the live evidence behind each rule are in
`plans/tn-api-post-ingestion.md` section S.

### Chat messages via the API

TN members' chat messages reach Freegle by email today: replies in a chat to our `notify-`
address, first replies and other messages to a member's `*-{uid}@users.ilovefreegle.org` address,
and mail and reports to `{community}-volunteers@`. TN serves a partner feed,
`GET /fd/api/chat-messages`, to replace that mail. The plan, with the measurements behind it, is
[`plans/2026-11-12-tn-api-chat-ingestion.md`](../../../plans/2026-11-12-tn-api-chat-ingestion.md).
Messages Freegle sends to TN members stay on email.

It follows the posts work: the email path stays frozen, the API path is added beside it, a parity
check compares the two on real traffic, and one switch moves over.

**The feed.** `?key=` (the partner key), `date_min`, `date_max` (UTC, no more than a day apart),
`page` and `per_page` (at most 100). A page is `{"messages": [...]}`, newest first, and an empty
one ends the window; a bad request is a 400 with a line of text. Each record (`TnChatMessage`) has
`tn_chat_message_id`, `date`, `from_tn_user_id`, `from_fd_user_id` (`0` or `null` when TN
has none), `from_tn_username`, `to_fd_user_id`, `subject`, `content`, `photos` and
`fd_message_id`. TN keeps no kinds and no Freegle chat or community ids, so the record has
`to_email`, the address it mailed, and `TnChatAddress` reads that as `route()` reads an
envelope-to: a `notify-` address is a reply in that chat, `{community}-volunteers@` is mail to the
volunteers (a report when the subject starts `Reporting `), and a member's `*-{uid}@` address is a
direct message, about a post when `fd_message_id` names one. A record has no `to_email` when the
member written to has had their Freegle account merged. It is skipped as `tn-no-address`, and, since
nobody gets it, reported to Sentry once a day and never noted as decided; an address no chat handler takes, such as `noreply@`, is skipped as
`tn-address-not-carried`.

**Reading and deciding.** `ChatMessageSyncer` reads the feed in `tn:sync` with the partner key, a
day at a time, and sorts each window by `(date, id)` before handling it.
`ChatMessageIngestionService::plan()` decides each record as the email handler for the same mail
would (`handleChatNotificationReply`, `handleDirectMail`, `handleVolunteersMessage` and
`createChatMessageFromEmail`), with the same spam and review checks, the same "last message in this
chat is held" rule, the email path's drop reasons, and its auto-reply drops: `content` and
`subject` are tested with `ParsedEmail::isAutoReply()`, which catches TN's own "automated
response" note, and a reply in a chat is dropped for it when the chat had a message in the last
five hours. In a quieter chat the email path writes such a reply, and the gate leaves every chat reply
that reads as automated to it, so this path skips it (`tn-auto-reply-left-to-email`) rather than write
it as well. The recipient of a direct message is found from the address as `findUserByEmail()` finds
it. The only thing it can write is the sender's account, below. On purpose it differs in three ways:

- The sender is the account holding the TN user id, never one found by address, and never the
  account TN names in `from_fd_user_id`. When no account holds the id, TN's public API is asked
  who the member is and an account is made for them, as for a poster (`TnUserProvisioner`, with
  the public key and the shared rate limiter). The plan's context says what TN answered
  (`tn_lookup`: `created`, `would-create`, or the provisioner's failure reason).
  - TN not knowing the member, or another final answer, skips the record as `tn-sender-unknown`,
    and so does a record with no TN id at all.
  - TN not being reachable decides nothing (`tn-sender-lookup-failed`): once writing, the sync stops
    at the record and holds the stored date, as for a write that throws, so the next run asks again,
    up to the feed hold's limit. `tn:verify-chat-coverage` leaves such a message missing
    (`sender-lookup-failed`) rather than noting it as decided.
  - A rejected public key (`tn-sender-lookup-key-rejected`) is not held, as on the posts path, and
    is not noted as decided, so the coverage check lists the message as missing until the key works.
  - A sender not in the chat TN names is skipped (`tn-sender-not-in-chat`). That is usually an
    account two members share, which `tn:split-shared-account` fixes. It is also every reply from a
    member whose only account was one the email path made from their address and nothing stamped:
    the reply makes them a new account, which is in none of the old one's chats. That is accepted;
    the two accounts are not linked or merged (see `.claude/rules/conventions.md`).

  `tn-sender-unknown` and `tn-sender-not-in-chat` are reported to Sentry once a day, except for a
  sender who has left TN. A member who has removed their TN account has neither a username nor our
  id in TN's records, even on messages they sent before, and `User::forget()` has cleared their
  `tnuserid`. `tn:sync` reads a message within seconds, so it meets only what TN sends for a member
  after they go, such as a delayed "no longer interested". A check that reads the feed later finds
  more.
- The post comes from `fd_message_id`, with no fuzzy subject match.
- No address is attached to the sender's account.

Photos are links in the message's text. TN leaves them out of `content` and gives `photos`, an array
of addresses that show each photo without a login (`null` when there are none), so
`TnChatMessage::body()` puts them after the text, one a line, for the stored message and for the spam
and review checks. TN's email ends instead with one link to a page on TN with
all of them, `Photos: https://trashnothing.com/pics/…`. Anything that reads a record's text wants `body()`, not `text`: `text` alone loses
the photo with no error.

TN's own notices to volunteers, from `noreply@trashnothing.com`, make no chat message at TN, so
the feed never carries them, and they stay on email.

TN withholds a record's subject and text from our key, sending `[redacted-for-privacy]` in their
place (`TnChatMessage::REDACTED`), for privacy: in December 2026 only TN's test accounts and our
test account came through whole. Such a record is never written, and is skipped as `tn-redacted`.
Writing, a withheld record of a kind the cutover moved is a message nobody gets: it is logged each
time it is read, Sentry hears once an hour, and `tn:verify-chat-coverage` lists its email as missing
(`text-withheld`). The sync goes on past it, because TN sends it the same each time and holding the
stored date for it would hold every record after it too. It is never noted in `DeliberateSkips`,
because nothing was decided about it.

**Writing.** `ChatMessageIngestionService::apply()` writes the chat if there is none yet, then the
chat message and its `chat_messages_tn` row in one transaction. Before that, `ChatMessageSyncer` asks
`writtenByEmail()` whether the email path already wrote the message: one of the sender's messages in
the chat from the last two days, not written by this path, whose kept raw mail names the record in
`X-trash-nothing-Message-ID`. If so it is a duplicate (`tn-written-by-email`) and nothing is written.
The parity check's `--apply` does not ask, because it writes beside the email copy on purpose. A write
that throws stops the window there, so the stored date stays before it and the next run tries again,
up to the feed hold's limit. That row records which message
each feed record became, by `tn_chat_message_id`; its unique key makes re-reading a window
harmless. The row outlives its message: when the message is deleted, as `cleanup:chat-duplicates` does
to a repeat of the one before it, `chatmsgid` becomes null and the record still counts as written. The message is dated when it is written,
not when TN sent it, so a late one is still mailed to the Freegle member. Then, as the email path
does: the sender's `lastaccess` for a chat reply or mail to volunteers, the rippling hold for a
reply to a post, and the chat notification marked replied, with `replied_via = 'tn_api'`.

**Moderators** see a TN member's message written this way like one written in the app: there is
no "View original email" in chat review, because there is no email.

**The switches.**

- `FREEGLE_TN_READ_CHAT_FEED`: `tn:sync` reads the feed and only plans, tracing each record as
  `TN-SYNC-TRACE [CHAT-PLAN]`. A page it cannot read does not hold the stored date, because the
  email path still writes those messages. `tn:chat-parity-check` runs hourly. Both write nothing,
  not even a sender's account: they still ask TN about a sender no account holds, and the trace's
  `tn_lookup` and the parity check's `sender_lookup` count say how many accounts the cutover would make.
- `FREEGLE_TN_INGEST_CHAT_VIA_API`, the cutover, separate from the posts one. `tn:sync` writes,
  with one routed Loki entry per record (`source="tn_api"`, as each email gets one with
  `source="incoming_mail"`), and an unreadable page holds the stored date like any feed's.
  `TnEmailRoutingGate` stops routing the same mail, which is still archived (outcome
  `SkippedTnApi`). `tn:verify-chat-coverage` runs hourly, and expects a feed row only for archived mail with that
  outcome: mail the email path routed, before the switch, is counted as `routed_by_email`, and the `tn:sync (chat)` scheduled-outcome
  check is live.
- `FREEGLE_TN_INGEST_CHAT_KINDS` lists the kinds the cutover moves (`chat_reply`, `post_reply`,
  `user_message`, `volunteers`, `report`). Both halves read it, so a kind left out keeps arriving,
  and being written, by email.

**Switching over and back.** `chat_messages_tn` knows only what the API path wrote, so each direction
has a way to avoid writing a message twice.

- **On.** The first sync after the flag is turned on reads again from the stored date, less the
  overlap, and meets records whose mail the email path routed just before. `writtenByEmail()` finds
  each of those and it is not written again. A record the read-only sync had already passed, whose
  mail arrives after the switch, is skipped by the gate and never read again by the sync: the next
  `tn:verify-chat-coverage` lists it as missing, and `--auto-ingest` writes it. Run that by hand
  over the first hour after the switch if auto-ingest is not on.
- **Back.** Turn the flag off. The gate routes TN chat mail again, except mail naming a record that
  already has a `chat_messages_tn` row (`writtenFromFeed()`), which it still skips (`SkippedTnApi`).
  The email path itself is not changed. Mail arriving in the seconds before the sync reads its record
  can still be written by both; that is accepted.

**The gate.** `TnEmailRoutingGate::trashNothingChatKind()` says which mail is a TN member's chat the
feed carries, by kind: From at `user.trashnothing.com` with a TN envelope, and an address `route()`
would hand to one of the three handlers, in `route()`'s own phase order. Bounces, read receipts,
auto-replies and the command addresses are left to the email path. TN puts no secret on reply
mail, so the gate goes by the sender's domain: a Freegle member's mail never comes from a TN
address, so it can never be skipped by mistake. The mail must also carry
`X-trash-nothing-Message-ID`, which names its record in the feed. TN mails some chat that is never in
the feed, with no such header: reports of posts (the feed has reports of members only), and
automated messages it sends from a member's address, such as how to reply on Freegle. That mail
stays on email for good, because nothing else would write it.

**Comparing.** `tn:chat-parity-check` compares what the email path wrote with what `plan()` would
write. Each email is paired with its record by `HeaderChatEmailMatcher`: TN's chat mail carries the
feed's `tn_chat_message_id` in `X-Trash-Nothing-Message-ID` (`X-Trash-Nothing-Log-Id` is not that
key), and an email naming an id the feed lacks has no record. Mail that names none is not compared: it
stays on email. A record whose text TN withheld takes its subject and
text from the email paired by header (`SyntheticChatFeed::fillWithheld`), so everything else is
still compared; the run says how many, and their text is the email's, not TN's. Then: every email
has a record, both paths write or neither does, and where
both write, the same chat, sender, type, post, text and hold. A hold only the email row has is
allowed when its reason is one `chats:process-incoming` writes, since processing can add a hold but
never clear one. Differences the TN id rule explains are listed apart, a sender whose account is made
from TN's answer (`sender-account-made-from-tn`) among them, and so are changes to the email
path's row after it was written: a hold a moderator has since approved or rejected (`reviewedby`), and
text cleared when the sender was forgotten. So is a message with photos, where the email has one link
to TN's page of them and the record a link to each (`photo_links`). So is a message that names no post,
which the email path tied to one by its subject (`post-found-by-subject`): the type, the post and the
subject in front then differ, and any other difference still fails. A `to_fd_user_id` that is not the member the address
gives is listed too; the address wins. On batch-prod it reads the
incoming archive (`--email-side=archive`); on yesterday it reads the raw mail kept beside each chat
message (`--email-side=db`), which lasts about two days. That keeps only mail that made a message,
so there the email path's drops are read from its routed Loki entries (`ChatEmailDrops`: a TN
member's own address to one `TnChatAddress` reads as chat) and compared, as counts per reason, with
what `plan()` drops among the records with no email. A count that differs fails the run, apart from
reasons only the API path gives (`tn-*`, `duplicate`) and auto-replies, which the gate leaves to
email; a Loki that cannot be read, or has no mail at all in the window (yesterday's has none), fails
it too, after the rest is compared. `--apply` there writes the API rows
for real to compare them (refused unless `FREEGLE_TN_PARITY_ALLOW_WRITES` is set). `--feed=email`
builds, from each email, the record TN's feed should give for it (`SyntheticChatFeed`), so our side can
be tested on real mail before TN serves the feed. It prints ids,
kinds and field names, never what anyone wrote. It does not yet compare the two paths' Loki entries.

**Checking the gate.** `tn:chat-gate-check` runs the predicate over the real mail a snapshot keeps
(`--source=db`, on yesterday) or the archive (`--source=archive`), and fails on any match the email path
did not make a chat message of: that is a mail the cutover would stop routing. It also lists TN members'
chat the gate leaves to email, with why. Mail that names no feed record is counted apart
(`no-feed-record`): about three a day are expected, and many more mean TN has stopped sending the header.

**After the cutover.** `tn:verify-chat-coverage` checks that every archived TN chat email of a moved
kind has a `chat_messages_tn` row for the record it pairs with, or was skipped on purpose (noted in
`DeliberateSkips` under `chat:` with TN's id and the reason). It reads the feed for the window and
pairs each email by header. Mail that names no feed record stays on
email and is only counted (`no_feed_record`). A miss fails the run, because the email
path no longer delivers it: `absent` when TN has no record of it, `found` when TN has the record and it
was never written, and when `--auto-ingest` could not write it, `text-withheld` if TN withheld its
text or `no-address` if TN gave none. `--auto-ingest` (or `FREEGLE_TN_VERIFY_CHAT_AUTO_INGEST`) writes a miss
TN still has, through the same path as the sync, but none at all above
`FREEGLE_TN_VERIFY_CHAT_AUTO_INGEST_MAX` in one run, and none TN dates more than
`FREEGLE_TN_VERIFY_CHAT_MAX_AGE_HOURS` back.

**Rolling back** is turning the cutover flag off: the email path routes TN chat mail again at once,
which is why TN keeps emailing through the soak. A message the API wrote just before the switch and
whose email arrives just after is delivered twice; the frozen email path cannot see
`chat_messages_tn`, and that is accepted.


### Group Membership (Subscribe Mail)

TN keeps its members' Freegle group list in step by emailing
`<groupname>-subscribe@groups.ilovefreegle.org` from the member's TN address, one mail per
group. `IncomingMailService::handleSubscribe()` handles it: it finds the group by
`nameshort`, finds or creates the user from the envelope-from, and adds an Approved
membership on daily digest.

"Finds or creates the user" reads on the canon, not on the address. TN sends one of these
per group and each comes from a different per-group alias, so matching the address alone
meant the second alias found nothing and created a second Freegle account for the same
member. Every `-gNNNN` alias canonicalises to one value, so the canon lookup finds the
account the member already has; the new alias is then attached to it, and later mail from
it matches outright.

Two things gate and record that join:

- **A ban blocks it.** A row in `users_banned` for that (user, group) means the subscribe
  mail is dropped. TN re-sends these mails routinely, so without the gate a member a
  moderator had banned would simply reappear on the group at the next TN sync.
- **A placement stays a placement.** TN re-sends a subscribe mail for every group its member is
  on, including one ingestion placed them on. An existing membership is left exactly as it is,
  so the mail never makes an implicit membership ordinary.
- **The join is logged.** A `Group`/`Joined` row with text `Subscribed` goes into `logs`,
  so the join shows in the modlog as "Joined by emailing the group's subscribe address"
  and counts toward the "seen on many groups" check in `MembershipsProcessingService`.

Removal is the mirror image: `<groupname>-unsubscribe@` drops the membership, except for
moderators and owners. The sender is found the same way as for a subscribe, through the canon
fallback, so any alias of the member works. The leave is logged as `Group`/`Left`: the modlog
shows it, and `tn:reconcile-memberships` reads that row to see that the member left and must not
be put back.

`membership:remove-banned` clears up any membership held by a member banned from that
group, for the rows written before the gate existed.

### Photo Handling

TN sends photo links as URLs like `https://trashnothing.com/pics/{id}`. Freegle:
1. Detects these URLs in a post that came by email from TN (it has an `X-Trash-Nothing-Post-Id`), at most 10 of them
2. Scrapes and downloads photos locally (10 second timeout)
3. Stores photos in Freegle's image system
4. Replaces TN URLs with local attachments

### API Synchronization (`tn:sync`, every ten seconds)

`tn:sync` runs every ten seconds (`routes/console.php`), so a post reaches Freegle seconds after
it is posted on TN. The command's own lock (`PreventsOverlapping`) keeps runs one at a time: a run
that starts while another is going exits at once. The scheduler's `withoutOverlapping()` is not
used for it, because under `FlockEventMutex` its lock is held by `schedule:run` for the whole
minute and would skip every repeat. A run takes three to five seconds, mostly its three
requests (four once `FREEGLE_TN_READ_CHAT_FEED` reads the chat feed), which
`TrashNothingRateLimiter` spaces 750ms apart; that is about a fifth of the two requests a second
TN allows a key. The limiter keeps the time of the last request in a file under
`storage/framework`, locked with `flock()`, so anything else using the key on the same host
(`tn:chat-parity-check`, `tn:verify-chat-coverage`, `tn:check-usernames`, `tn:backfill-user-ids`) waits its turn
rather than adding to the rate. A 429 from either of TN's APIs holds every TN request on the host
back for the response's `Retry-After`, or `FREEGLE_TN_BACK_OFF_SECONDS` (60) without one, and never
longer than `FREEGLE_TN_MAX_BACK_OFF_SECONDS` (600). That is kept under the 15 minutes after which a
held stored date is reported to Sentry, so one 429 never raises the alert; it takes TN refusing
again after the hold. A hold read back from the file is capped the same way. While held, nothing is sent: a feed read
counts as a page that could not be read, so the stored date does not move, and a member lookup
counts as a failure to ask. A connection TN drops (about one request in seventy on the chat feed,
December 2026) is a page not read too, and the error is logged with the key taken out of the URL
Guzzle quotes. TN can also call the "kick" API for an immediate run. Each
run synchronizes:

**A request covers one day at most.** `/ratings`, `/user-changes` and `/posts/all` answer 400 to a
`date_min` and `date_max` more than a day apart, however recent the dates are. A sync that has fallen
behind, and a backfill, therefore read a day at a time (`ReadsTnFeedByDay`; `PostSyncer` has its own
walk), and stop at the first page TN will not serve. A window that fits goes to TN as it was given.

#### Ratings API
```
https://trashnothing.com/fd/api/ratings?key={TNKEY}&page={page}&per_page=100
```
- Syncs ratings given to Freegle users by TN community members
- Updates `ratings` table with `tn_rating_id`
- Files each rating on the account holding `ratee_tn_user_id`. If no account holds it, the account
  named by `ratee_fd_user_id` is used, unless that account holds a different TN user id: the rating
  is then about another member sharing it, and is skipped (Loki `tn-sync`/`rating-skip`). See
  `RatingsSyncer::resolveRatee`.

#### User Changes API
```
https://trashnothing.com/fd/api/user-changes?key={TNKEY}&page={page}&per_page=100
```
Syncs:
- Reply time statistics
- About me text
- Username changes: the old username is read from the member's preferred TN address, not
  from `fullname`, which is a display name. Every address of the old username, bare and
  per-group alias, moves to the new one with its suffix and preferred flag kept. If another
  member already holds one of the new addresses, or the new username does not make a valid
  address, nothing changes. Every later change event for the member repeats the username, so
  the rename is logged each time and reported to Sentry once per member per day.
- Location updates
- Account removal notifications

**Which account a change is about.** Each change carries TN's id for the member (`tn_user_id`)
and, where TN knows it, ours (`fd_user_id`). TN learns our id only when it adds the member
through the partner API, so a member the posts API provisioned has changes with no `fd_user_id`;
those are matched on `users.tnuserid`, or the member's removal and renames would never reach us.
The same match is used when the `fd_user_id` is out of date: the account it names has been merged
away, holds a different TN user id because `tn:split-shared-account` moved the member out of it, or
holds none because a partner call moved the member's address off it. The account holding the
change's TN user id is the member, whatever account TN names. In that last case the account named
is left alone and logged (Loki `tn-sync`/`user-change-skip`, reason `tn-user-id-held-elsewhere`):
it may be the member's old account, and a removal does not reach it. Sentry hears that the member
was removed from the holder and the named account left only once the removal has been applied to
the holder. Forgetting the holder clears its TN id, so the sync keeps for 24 hours that the member's
removal was applied, and a re-read window does not take the account named for the member and forget
it too.

When the account TN names holds a different TN user id and no account holds the change's, the
change belongs to another TN member sharing that account, and is skipped (reason
`tn-user-id-mismatch`) rather than forgetting or renaming the wrong person. An account with no TN
user id is given the change's, unless it is deleted, which would keep the unique id from any other
account until it is forgotten.

Only a TN account is changed: one with a TN address, or one holding the id with no address left,
because another member can take an address. An account with a Freegle address is left alone, as
leaving TN says nothing about it. When that account holds the change's TN id, the id still says it is
the member, so the change is skipped as `tn-user-id-holder-not-a-tn-account` and a removal is
reported as not applied, for a person to decide. See `UserChangesSyncer::resolveMember`. `TnMemberMatch` holds the
rule this and the ratings feed share, which account TN's two ids mean, and each feed decides what
to do with the answer.

**An account holding two TN usernames.** That is two members sharing it, or one member who renamed,
and the account alone cannot say which. So the sync does not forget it (reason `tn-two-usernames`),
rename its addresses (reported as a blocked rename) or give it a TN user id. A change's other fields
are still applied. One case is settled: when the change is for the account's own TN user id and the
account already holds addresses for the username it gives, those are that member's, so one becomes
the preferred address (the bare one if held, else the newest alias) and the display name follows; no
address is renamed or removed. That is what a member who renamed on TN looks like when their new alias
arrived before the change, and without it their posts and mail kept the old username (eight such
accounts were reported in the week after 25 November 2026).

The account still holds the other username, which may be a second member's, so TN is asked whether it
shows one member behind them all (`TnProfilePicture`). `/api/users/{username}/profile-image` redirects
to that member's picture, and a username they have given up still goes to the same one. When every
username goes to one picture it was a rename, and nothing is reported. Otherwise a person is told once
a month, with what TN showed: another member, or no answer. Tried on 2026-12-23 on 72 pairs TN had
already told us about, it was never wrong: 21 pairs of two members had different pictures, and 42 of
the 43 renames the same one. TN did not know one name in the last. A picture is evidence, not a TN user
id, so it decides only whether a person is told, never what happens to an account. Its address
could be used to recognise the member elsewhere, so it is never logged or stored.

**The feed does not mention every rename.** Two members found in December 2026 had been getting
addresses under a new username for weeks, and the feed held nothing about either. A rename that was
blocked is also met again only with the member's next change. On 2026-12-23, 177 of the 345 accounts
holding two usernames were still under the one their member had given up. So `tn:check-usernames`
(`TnUsernameChecker`, daily while the API path is on) looks up each account holding two usernames by the
TN user id it holds, and applies the username TN gives as the sync would have. An account with no TN
id is not looked up. After five lookups in a row with no answer it leaves the rest to the next day.
`--dry-run` still asks TN, but writes nothing. As with any change of preferred address, an account that
was bouncing starts to get mail again.

**A skipped removal needs a person.** The sync date moves past a skipped change and it is not
retried, so a member who has left TN keeps their data here until someone acts. Each skipped removal
is reported to Sentry once a day, naming the TN user id and the account. Split the account if it
holds two members, then forget the member who left. A `tn-user-id-held-elsewhere` removal is not
skipped: it is reported as having gone ahead on the account holding the id, with the account TN
named left alone, and under its own daily key so that it cannot hide a real skip.

**A feed that cannot be read holds the stored date, for an hour.** `tn:sync` stores one date for
ratings, user changes and posts: the latest any of them saw. When a page of the ratings, user
changes or posts feed fails (any answer that is not a 2xx, or the rate limiter holding every TN
request after a 429 from any process on the host), the syncer stops there and says so
(`fetchFailed()`), and the command leaves the stored date where it was, whatever the other feeds
saw. The changes behind the failed page were not read, and the order of the feed is TN's, so
nothing says how far it got. The next run reads the window again, and what the run did apply is
applied again. The run still exits successfully and the posts sync still runs, so while a feed
is down each run re-reads the posts since the old date and logs the ones already ingested as
`duplicate`. A request that throws (a network error) already ended the run before the date was
stored.

The hold is bounded, because a feed that never recovers would otherwise make every run read a
longer window for ever, with nothing to say so. The hold is timed from its first run, in the
cache (`FEED_HOLD_SINCE_KEY`, cleared by a run that reads every feed). Sentry hears when it has
lasted 15 minutes (`FEED_HOLD_ALERT_MINUTES`). After an hour (`FEED_HOLD_MAX_MINUTES`) the hold is
given up: the date moves on to what the other feeds saw, or to the end of the window
when they saw nothing, Sentry hears again, and what the failed feed held back in that time is
lost. A post sync that has stalled still holds the date, as before.

Reading a window again must not undo a newer change with an older one. The date of the latest
username, location, about-me and reply time applied to each member is kept in the cache for a day
(`UserChangesSyncer`), and a change older than that is skipped, so two renames, moves or about-me edits in
one window are applied once each and not again on every read, which would have flipped the
member between the two, deleting and creating an address, or writing a `PostcodeChange` log row,
each time. The same change coming round again is applied as before and finds nothing to change. A
dry run keeps no date. A change row with no `date` cannot be ordered: it moves no stored date,
and its username, location, about-me and reply time are not applied, but the rest of the feed is read.

**TN is the master for a TN member's location.** A change row's `location` sets
`users.lastlocation` to the nearest postcode. `settings.mylocation` is read before
`lastlocation` for other members, but on TN accounts it is V1-era data from before the
account was linked to TN, so every reader ignores it when `tnuserid` is set:

- Go: `user.GetLatLng`, `GetPublicLocationForUser`, the ModTools location name
  and `ResolveOnBehalfPosting`. The session's own location is left
  alone, as TN members do not log in.
- Batch: `User::chosenLatLng()` for code holding a user, and `AND <alias>.tnuserid IS NULL`
  in the SQL "mylocation else lastlocation" expressions (digests,
  first-reply match mail, the approximate-location map).

The sync also removes the setting when TN sends a location, so the stale data goes as
members are active. For the same reason a TN post (either path) only writes `lastlocation` when it is
empty: the post's coordinates are where the item is, not where the member is.

When the sync moves `lastlocation` it writes a `User`/`PostcodeChange` log row with the
postcode name, the same row a postcode change in Settings writes, so moderators see a TN
member's moves in their logs. The nightly reach reconcile reads those rows and queues the
member for reach mail. Two mails leave TN members (`tnuserid` set) out: the daily digest and reach mail
(a post reaching a member through rippling). Two do not check `tnuserid`: Immediate mail for a community
the member belongs to (a new post is mailed on arrival, before its reach row exists), and the matched-post
mail (first-reply match). Whether those two should leave TN members out is not decided.

Each change row carries the member's *current* state, not the state at that row's
`date`, so re-reading old rows from the feed cannot show what a past sync received;
the batch log's `TN-SYNC-TRACE [LOCATION]` lines are the record of that.

### Changes Feed (TN pulls from Freegle)

The traffic above goes TN to Freegle. The other direction is a single polling endpoint,
`GET /api/changes?partner={key}&since={timestamp}` (Go, `iznik-server-go/changes/`),
authenticated with a row in `partners_keys`. It answers "what has moved since?" with
three arrays: `messages`, `users` and `ratings`. `since` defaults to an hour ago.

**`since` is clamped to at most 90 days ago** (`changes.MaxSinceLookback`). None of the
queries behind the endpoint carry a `LIMIT`: every matching row is materialised into a Go
slice and then into a JSON body, so the cost of one request is set entirely by how far
back the caller asks. On 2026-08-17 a single call with a `since` of 1947 made the six-way
`UNION` examine 17.9M rows over 130s and the OOM killer took apiv2 - and monit with it -
on that node. At 90 days the same request cost about 1GB of apiv2 RSS when measured on
2026-08-18, which the node absorbs without noticing. A partner who asks for more is not
rejected; they are answered from the clamped window, and the response reports which
window that was in `changes.since`, so "I asked for a year and got 90 days" is
detectable rather than silent.

Nothing serialises the endpoint, so that is the per-call cost, not a ceiling: concurrent
catch-ups multiply it, and a dozen at once would be as fatal as the single unclamped call
was. The clamp bounds one request, not the endpoint. Expect a full catch-up to take tens
of seconds and return tens of MB - slow is normal here, and not by itself a fault worth
chasing when a partner reports a timeout.

Each entry in `users` carries a `type`:

| type | Means | What the partner should do |
|------|-------|----------------------------|
| `Modified` | The user's profile has changed (`users.lastupdated` moved) | Re-read the user |
| `Deleted` | The user has been forgotten or hard-deleted | Delete their copy - the `id` is all they get |

`Deleted` entries are read from `users_deletions`, a tombstone table written by every
path that destroys a user:

- `UserManagementService::forgetUser()` - the GDPR wipe, reached from the 14-day limbo
  expiry (`processForgets`), the inactive-user sweep, and support purges queued as
  `user_forget` background tasks.
- `User::forget()` - the Eloquent equivalent, used by the TN sync when TN tells us one
  of their accounts has gone.
- `UserManagementService::deleteFullyForgottenUsers()` and `deleteYahooGroupsUsers()` -
  the hard deletes, where the `users` row itself goes.

The tombstone exists precisely because `users` entries are otherwise derived from
`users.lastupdated`, which needs a row to read. Without it a purged member simply stops
appearing in the feed, and the partner keeps a copy of someone who asked to be gone.
Rows have no foreign key to `users` for the same reason, and are pruned after
`UserManagementService::DELETION_RETENTION_DAYS` (90 days) - deliberately the same window
as the `since` clamp above, so a partner catching up over the longest window the endpoint
will answer still sees every tombstone that survives. Moving either number without the
other opens a gap in which a purged member stops appearing in the feed while the partner
still holds a copy.

Deletions are appended after the modified users, so a partner applying the array in
order ends on the deletion rather than resurrecting a user who was also edited inside
the same window.

### LoveJunk Offer Syndication

LoveJunk acts as a bridge for offer syndication to TN users. When a Freegle OFFER is posted:

1. Creates draft on LoveJunk API: `POST /freegle/drafts`
2. Updates draft: `PUT /freegle/drafts/{draftId}`
3. Tracks in `lovejunk` table with `ljofferid`

Chat messages between Freegle members and TN/LoveJunk users are synced via:
```
POST /freegle/chats/{ljofferid}
```

Group setting `groups.onlovejunk` controls whether offers are syndicated (default: YES).

## Functional Differences for TN Users

### Restrictions

| Feature | Native Freegle | TN User |
|---------|---------------|---------|
| Chat notification settings | Editable | Disabled (managed by TN) |
| Auto-repost messages | Available | Disabled (TN has own reposting) |
| Email notification preferences | Editable | Server-controlled |
| Profile image editing | Direct upload | Via TN profile |

### TN-Specific Behaviors

1. **Removal Notifications**: TN users ALWAYS receive email notification when removed/banned from a group (native users get optional notification). This prevents confusion when users are subscribed on both platforms.

2. **Spam Filtering**: TN email addresses (`@trashnothing.com`) are excluded from some spam checks since messages are already vetted by TN. Spam to the volunteers from an account in no community is dropped, but never for a TN member: theirs is only flagged.

3. **Profile Images**: Retrieved from TN API: `https://trashnothing.com/api/users/{username}/profile-image`

## How TN Users Appear to Members

### On the Freegle Website

TN users appear largely the same as native users:
- Display name shows without `-g{groupid}` suffix
- Profile image loaded from TN if available
- Ratings and reply time synced from TN
- Messages appear with normal formatting

**Logged-out visitors do not see a TN member's name, photo or about-me.** Trash Nothing
asked for this. `GET /user/:id` and the batch `GET /user/:id1,:id2` return
`displayname` "A freegler", no name fields, an empty `profile` and `aboutme`, and
`redacted: true` when the caller is not logged in and the user has a `tnuserid`
(`hideTNIdentityFromAnonymous` in `iznik-server-go/user/user.go`). A call with a valid
partner key is not redacted. Pages are rendered on the server logged out, so the user
store (`iznik-nuxt3/stores/user.js`) refetches a cached `redacted` user once someone is
logged in.

### Differences Members May Notice

- Email addresses may show `@user.trashnothing.com` domain
- Profile links may redirect to TN profile
- Some messages may include TN-specific formatting

## How TN Users Appear to Moderators

### ModTools Display

#### Member View (`ModMember.vue`)

- Shows LoveJunk user ID if present: `LoveJunk user #{ljuserid}`
- Hides chat notification settings section
- Disables auto-repost settings toggle
- Shows warning if attempting to merge accounts with TN emails

#### Message History (`MessageHistory.vue`)

- Source displayed as "TrashNothing" instead of "Email"
- Detects TN messages by checking `fromaddr` for `trashnothing.com`

#### Chat Messages (`ChatMessageText.vue`)

- TN links (`https://trashnothing.com/fd/`) are automatically converted to clickable hyperlinks
- Allows mods to easily access TN posts referenced in chat

### Detection Methods

Mods can identify TN users by:
1. Email domain `@user.trashnothing.com`
2. Message source showing "TN-*" values
3. Presence of `tnuserid` in user data
4. LoveJunk ID displayed in member panel

## Database Schema

### Users Table
```sql
users.tnuserid  BIGINT UNSIGNED  -- TrashNothing user ID
users.ljuserid  BIGINT UNSIGNED  -- LoveJunk user ID
```

### Messages Table
```sql
messages.sourceheader  VARCHAR(80)  -- e.g., "TN-Facebook", "TN-Web"
messages.tnpostid      VARCHAR(80)  -- TN post identifier
```

`messages` holds no TN user id, on purpose. For an API post, the record of who TN said wrote it is
`tn_user_id` on the post's routed Loki entry (`{source="tn_api"}`), kept for Loki's default 31 days.
`users.tnuserid` only says who holds an id now. A post that came by email has it only in the raw mail, which
`PurgeService::purgeMessageSource` empties after 30 days.

## Cross-posts and reposts

TN lets a member send one item to several Freegle groups. That arrives as **one inbound
email per group**, each carrying the same `X-Trash-Nothing-Post-Id`. A **repost** - the
member offering the same thing again days later - is a different thing: TN allocates it a
**new** post id, so the two cannot be told apart by id.

The two are handled at different layers, deliberately.

| Case | Same `tnpostid`? | Handled where | Result |
|------|------------------|---------------|--------|
| Cross-post: one item, N groups, N emails | Yes | Ingestion, `IncomingMailService::createGroupPostMessage` | One `messages` row with N `messages_groups` rows |
| Repost: same item offered again later | No - new id each time | `UnifiedDigestService` content key | One digest card, and one immediate mail, for the set; both remain live posts on the site |

### Cross-posts: one message, many groups

The first email for a post id creates the message as usual. A later email carrying a post
id we already hold does **not** create a second message - `attachGroupToTnMessage()` adds
a `messages_groups` row to the existing one, along with that group's own
`messages_history` and `logs` rows. Per-message work (the `messages_items` link, the TN
image attachments) is not repeated.

This makes a TN cross-post structurally identical to a Freegle-native one, which matters
because everything downstream already collapses on `msgid` - `isochrone/message.go` uses
`DISTINCT ms.msgid` for the browse feed and `COUNT(DISTINCT ms.msgid)` for the navbar
badge. No read-side special-casing is needed, and none should be added.

Two emails for one post id arriving together can both pass the lookup and both create a
message. No lock is used to prevent that. Each insert autocommits, so id order is commit
order: whichever row got the higher id was written after the lower one had committed, and
sees it on the check straight after its own insert. That one is soft-deleted and its group
attached to the winner, so a single message is left. This holds across cluster nodes
because it only reads committed rows - unlike `GET_LOCK`, which Galera does not
replicate and which would only appear to work while writes happen to be pinned to one
node.

There is deliberately no unique index on `messages.tnpostid`. It cannot be added while
duplicates remain, and there are a great many: ~656k sets covering ~1.87M live messages,
up to 30 copies each.

Before this, each email created its own message, so one item became N messages sharing
only a post id - each with its own `messages_spatial` and `rippling_reach` rows, and so
shown once per copy to anyone whose reach or membership covered more than one of the
groups (Discourse 9808/689).

### Reposts: content, not id

`UnifiedDigestService::getDeduplicationKey()` keys on `fromuser` + normalised subject +
location, with an equal `tnpostid` treated as a definitive match in `bodiesMatch()`.
Keying on the post id alone was tried and reverted (`423c6b0e6`): because a repost gets a
fresh id, the digest listed the same item once per posting - "Small lamp" four times,
27 such items in four days (Discourse 9808/#233).

Across digests, a post whose item already went out in an earlier digest is dropped. A post the
digest cap left out is carried over to the next digest and is never dropped this way: nothing
of it was sent, and a copy behind the cursor is not evidence that it was.

The same key now decides the immediate mails too, over a seven-day window
(`UnifiedDigestService::ITEM_DEDUP_DAYS`). Past that, a member re-offering the same thing is
news again and gets a fresh mail.

While a [lockdown](../../ops/runbooks/lockdown.md) holds `email`, both the digest pass and the
immediate-mail pass return before touching their cursor or watermark, so a held pass loses
nothing and the next pass after the hold re-examines the same posts.

Note the deliberate asymmetry: a repost is **not** collapsed on the browse feed. The feed
collapses on `msgid` and nothing else, so each posting is its own card. Two postings days
apart are two real posts, and the member meant to make both. The same is true of a
TrashNothing set that predates the merge above: until `tn:merge-crossposts` collapses it,
each copy is its own card on browse, even though the mail paths now treat the set as one
item.

### Merging copies created before this

`php artisan tn:merge-crossposts` collapses a set onto its lowest-id message. It derives
every `msgid`-bearing column from `information_schema` rather than a hand-written list,
moves what it can onto the canonical message, and deletes rows that cannot move because
the canonical already has an equivalent - notably `messages_spatial`, whose `msgid` is
UNIQUE and which is what the feed reads.

It defaults to `--days=90`. Only recent posts are in `messages_spatial`, so only those
can appear on a feed or ripple; older sets are left alone because merging them would touch
an enormous number of rows to no visible effect. Over 90 days there are ~11k sets and ~24k
messages to merge, against ~656k sets across all time. `--limit` runs it in batches, and
`--dry-run` reports without writing.

**This is a command, not a migration.** Laravel migrations are the source of truth for
dev and CI only - production does not run them - so this is run by hand on the batch host.
Nothing depends on it having been run: until a set is collapsed, its messages are simply
excluded from rippling (below).

### Copies and mail

A member is mailed **once per item**, not once per message. That distinction matters because
one item can exist as several messages: a hand cross-post to two groups, a repost, or a
TrashNothing set that predates the merge above.

The rule is the daily digest's, called rather than restated. `itemSiblingMsgids()` groups
messages using `getDeduplicationKey()` and `bodiesMatch()`, the same two functions
`deduplicatePosts()` uses, so the two cannot drift.

| Path | What it mails | How it knows the member has had it |
|------|---------------|------------------------------------|
| `processGroupImmediate()` - non-rippling posts, per-group cursor | one message | `rippling_reach_notified`, read across every copy of the item |
| `mailNewlyReachedForPost()` - rippling posts, reach-gated | one message | the same ledger, in the recipient query |
| `mailPostToUsers()` - first-reply scouting | one message | the same ledger, in `spoolPostToRecipients()` |
| daily digest and daily push | a roll-up | `deduplicatePosts()` within one send, the member's cursor across sends |

The ledger is written against the message actually mailed, and read across the whole set, so
a member who had the first copy is passed over when a second arrives, whichever path would
have mailed it.

The two daily channels have no per-send ledger, so their across-sends check uses the
member's own cursor: a copy the cursor has already passed is one they were shown. That
stands in closely because copies of an item share a poster and a location, so the two things
that decide whether a post reaches a member at all - it being their own post, and their
distance slider - treat every copy of it alike.

### Copies and rippling

A message sharing its post id with another live message does not ripple into new groups.
Each copy would otherwise ripple on its own account, so one item would reach people once
per copy. The check is self-limiting: once a set is collapsed there is no other live
message to match, and the post ripples like any other.

### Groups Table
```sql
groups.ontn        TINYINT  -- Always 1 for Freegle communities: every community is on TN
groups.onlovejunk  TINYINT  -- Whether offers go to LoveJunk (default: 1)
```

### Ratings Table
```sql
ratings.tn_rating_id  -- TrashNothing rating ID for sync deduplication
```

## GDPR / Account Deletion

When a TN user deletes their account:
1. TN calls Freegle's `/api/session` with `action=Forget`
2. Uses partner authentication key
3. Sets `users.forgotten` timestamp
4. Clears `tnuserid` to NULL

## Maintenance Scripts

The following one-off maintenance scripts existed in the legacy V1 PHP implementation (retired):

| Script | Purpose |
|--------|---------|
| `fix_tn_ids.php` | Map/fix TN user IDs |
| `fix_tn_members.php` | Verify TN user memberships |
| `fix_tn_emails.php` | Correct TN email addresses |
| `fix_tn_multiples.php` | Detect duplicate TN users |
| `fix_tn_renames.php` | Handle TN username changes |
| `fix_tnatts.php` | Fix TN attachment handling |
| `fix_tn_public_locations.php` | Fix location data for TN users |

## Areas for Possible Improvement

### 1. Real-Time Synchronization

**Current State**: Profile and rating sync runs daily via cron.

**Improvement**: Implement webhook-based real-time sync to ensure TN profile changes appear immediately on Freegle.

### 2. Bidirectional Chat Sync Latency

**Current State**: Chat messages to LoveJunk users are synced via API calls, but there may be delays.

**Improvement**: Implement WebSocket or push notification for faster chat delivery.

### 3. User Merge Warning Enhancement

**Current State**: ModTools shows a warning when merging accounts with TN emails.

**Improvement**: Add more detailed guidance about which account should be the primary and what data might be affected.

### 4. Photo Scraping Reliability

**Current State**: Photos are scraped with 120-second timeout; failures result in missing images.

**Improvement**: Implement retry queue for failed photo downloads and provide fallback to TN-hosted images.

### 5. Source Tracking Granularity

**Current State**: Source header shows basic platform (TN-Web, TN-Facebook, etc.).

**Improvement**: Track TN app version and client type for better debugging and analytics.

### 6. TN User Experience Parity

**Current State**: TN users cannot edit chat notifications or auto-repost settings in Freegle.

**Improvement**: Consider API integration to allow these settings to be managed through TN's interface and synced back.

### 7. Duplicate User Detection

**Current State**: Creation is handled - `EnsurePartnerIdentifiers` attaches a member's new
per-group alias to the account they already have, which stopped new duplicates on
2026-08-11. What remains is the backlog created before that. `tn:sync` flags those groups
and merges none (see "Identifying the member behind an address"), because nothing we hold
proves two accounts on one username are one member. The Go partner path meanwhile acts as
whichever of a member's accounts owns the post rather than refusing the action, so a
duplicate that slips through is no longer member-visible.

**Improvement**: A TN user id for every account, so a group can be proved one member or two.

### 8. Error Handling for TN API Failures

**Current State**: API failures logged but may cause incomplete sync.

**Improvement**: Implement alerting for sync failures and automatic retry with backoff.

### 9. Go API Server TN Support

**Current State**: Go API (v2) has minimal TN-specific code, relies on PHP backend.

**Improvement**: Add TN user detection and handling to Go API for future migration.

### 10. TN-Specific Analytics

**Current State**: Basic source tracking in messages.

**Improvement**: Dashboard showing TN vs native user engagement, message volume, response rates.

## Data Flow Summary

```
TrashNothing User Posts Message
            ↓
Email sent to Freegle with TN headers
            ↓
MailRouter processes email
  - Extract TN headers
  - Find/create user with tnuserid
  - Scrape TN photos
  - Store message with sourceheader="TN-*"
            ↓
Message appears on Freegle (website/app)
            ↓
Daily Sync (tn_sync.php)
  - Fetch ratings from TN API
  - Fetch profile changes
  - Handle account removals
            ↓
If OFFER: Syndicate to LoveJunk
  - Create draft on LoveJunk API
  - Track ljofferid for chat sync
            ↓
Responses/Chats synced bidirectionally
```

## Key File References

TN user identification, message parsing, LoveJunk integration, daily sync and the memberships API originally lived in the legacy V1 PHP implementation (retired). Daily sync now runs via `iznik-batch`'s `TrashNothing\TNSyncCommand`; TN-aware routes (message-by-TN-post-id, partner-key auth for group join/leave) live in `iznik-server-go`.

| Component | File Path |
|-----------|-----------|
| ModTools member display | `iznik-nuxt3-modtools/modtools/components/ModMember.vue` |
| Message history | `iznik-nuxt3-modtools/components/MessageHistory.vue` |
| Chat message parsing | `iznik-nuxt3-modtools/components/ChatMessageText.vue` |

## Configuration

### Environment Variables / Constants

```php
define('TNKEY', '...');        // TN API Key (in defines.php)
define('TN_ADDR', '...');      // TN email address
define('LOVE_JUNK_API', '...'); // LoveJunk API endpoint
define('LOVE_JUNK_SECRET', '...'); // LoveJunk API secret
```

### Group Settings

Per-group TN integration can be controlled via:
- `groups.ontn` - Always on for Freegle communities. It is not a moderator setting; PATCH /group ignores it
- `groups.onlovejunk` - Whether offers are sent to LoveJunk
