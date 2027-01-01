---
last_reviewed: 2026-12-31
owner: Freegle dev team
covers:
  - iznik-server-go/user/merge.go
  - iznik-server-go/merge/merge.go
  - iznik-server-go/user/email_confirm_key.go
  - iznik-batch/app/Support/EmailConfirmKey.php
  - iznik-server-go/sso/relink.go
  - iznik-server-go/test/user_merge_test.go
  - iznik-batch/app/Console/Commands/Merge/CompleteAgreedMergesCommand.php
  - iznik-batch/app/Console/Commands/Merge/RemindMergeOffersCommand.php
  - iznik-batch/app/Services/Merge/MergeOfferMailer.php
  - iznik-batch/app/Services/Merge/MergeOfferRules.php
  - iznik-batch/app/Services/Merge/MergeOfferKeys.php
  - iznik-batch/app/Mail/Session/MergeOfferMail.php
  - iznik-batch/app/Mail/Session/MergeCheckMail.php
  - iznik-batch/app/Mail/Session/MergeDoneMail.php
  - iznik-batch/app/Mail/Session/MergeReferMail.php
  - iznik-nuxt3/modtools/components/ModRelatedMember.vue
  - iznik-server-go/test/merge_offer_test.go
  - iznik-batch/app/Services/ChatMergedRoomRepairService.php
  - iznik-batch/app/Console/Commands/Chat/RepairMergedRoomsCommand.php
---

# Merging two accounts

One member, two accounts. A merge moves everything from the account being discarded to the
account being kept, then deletes the discarded one. It happens in four ways:

| Who starts it | Where | Who is recorded as doing it |
|---|---|---|
| A moderator or Support, in ModTools | `handleMerge` in `iznik-server-go/user/user.go` (`POST /api/user`, action `Merge`) | the moderator |
| The member, by confirming an email address that belongs to their other account | the `key` branch of `PatchSession` in `iznik-server-go/session/session.go` | the member |
| The member, by accepting a merge offer on the `/merge` page, where they choose which account to keep. The first yes waits for the other account (see Merge offers) | `PostMerge` in `iznik-server-go/merge/merge.go` (`POST /api/merge`, action `Accept`, or `Complete` from the batch a week later; `user1` is kept, `user2` is merged into it) | the kept account |
| The TrashNothing sync, when it finds a member's twin accounts | `HealTNDivergence` in `iznik-server-go/user/partner.go` | the kept account |

Admin can merge any two accounts. Support can merge any two accounts except an Admin account. A
moderator can merge two accounts of communities they moderate (`user.IsModOfUser`), but not their own. A merge
keeps the higher system role, so neither account may hold a higher system role than the person
merging: a merge never raises anyone above the person doing it. A moderator cannot absorb a Support
or Admin account, and Support cannot absorb an Admin account, as source or target. Two Moderator
accounts may be merged. Logins, emails and memberships move across, which is why
the system role is the limit.
The same rules apply when a moderator offers a merge (`CreateMerge`, `PUT /api/merge`), because
accepting the offer merges the accounts. Any community moderator may offer a merge, whatever their own
system role says; the rules decide which accounts.

Only owners act on owners: if either account is an Owner of a community, only an Owner of that
community, Support or Admin may merge it or offer to (`user.OwnersOutOfReach`, message
`MsgOnlyOwnersMergeOwners`). An offer is checked again when it is answered or finished after the week:
if whoever made it (`offeredby`) may not offer it now, it is closed. A volunteer deciding a referred
offer is checked in their own right. Keeping two accounts apart does not need it. Related Members sends
`mayask: false` and `whynot` for a pair this volunteer may not ask about, and `offer.whynot` when
`maycombine` is false.

`MayMergeAccounts` in `iznik-server-go/user/user.go` holds the rules, and `MayStartMerge` adds the owner rule and the one about
the moderator's own account. Merging in ModTools (`handleMerge`), offering, and combining an offer that
waits for a volunteer (`Approve`) all need `MayStartMerge`; keeping two accounts apart needs only
`MayMergeAccounts`. A moderator is told what to do about their own second account: add its address in
Settings on the website and confirm it, which shows that it is theirs and joins the two.

The `/merge` page sends the offer's `id` as a JSON string, because it comes from the link's query
string. `PostMerge` reads `id`, `user1` and `user2` as `utils.FlexUint64`, so a string or a
number both work. Do not type them as plain integers: the whole body then fails to parse, the
request is refused as missing parameters, and neither Accept nor Reject is recorded. That was the
case from April to November 2026. Accepting also refuses a TrashNothing account on either side and
a member who has set `canmerge` to false.

All four call the same function, `MergeUsersTx` in `iznik-server-go/user/user.go`. Its first
argument is the account to discard and its second the account to keep. V1 had a single
`User::merge()`, and `MergeUsersTx` is its port. **Do not write a second merge path.** The Go
API had a cut-down one for the email-verify case until October 2026, and it is how chats went
missing (see below).

## Joining accounts by confirming an address

A member adds an address in Settings, and we email that address a link to confirm it. If another
account has the address, confirming joins that account into the member's own.

The key in the link (`users_emails.validatekey`) says who asked, which account had the address when
the email was written, and what it may do: `<user id>a0-<random>` adds an address nobody else had,
`<user id>a<other account id>-<random>` moves it from that account, and
`<user id>j<other account id>-<random>` may also join the two accounts. The random part is at least 12
lower-case letters and digits. The batch
makes it (`App\Support\EmailConfirmKey`) and `PatchSession` reads it
(`user.ParseEmailConfirmKey`). A key lasts 7 days. A link whose key is older than that, undated or
in an older format gets a 403 saying it is out of date, which the confirm page shows; only a key that
matches nothing (unknown, or spent by confirming) gets ret 11. And:

- **It is only good for the member who asked.** Anybody else who opens the link gets a 403 with the
  reason, which the confirm page shows. Being able to read mail at an address does not say which
  account it should go on.
- **Only a "j" key joins accounts.** The batch makes one when another account has the address as the
  email is sent. That email names both accounts, says which one will be closed, and has no login in
  its link: the person reading it may be the member with the other account, so confirming needs the
  member who asked to be signed in already.
- **It is only good while the address is where the email said.** If the address has gone to an
  account the key does not name since the email was sent (somebody else took it after an "a" key, or
  a moderator merged the named account into a third), the link gets a 403 saying it is out of date,
  and nothing is joined or moved.
- **An ordinary link does sign the member in** (`?u=&k=`), because people often open it on another
  device: about one in seven of those who confirm an address were not signed in there.

The email goes only to the address its key is stored against. `users_emails.email` is unique under a
comparison that ignores accents, so looking an address up can find the row of one that only
resembles it. The batch compares the two as written (`App\Support\EmailAddressText`) and sends
nothing when they differ. The API makes the same check before it queues the email
(`user.AddressRefusal`), and gives the reason instead of saying a mail is on its way: `PatchSession`
answers ret 12 with it, which Settings shows, and `PatchUser` answers 400.

If the two accounts may not be joined (see Refusals), the email says that the address will move, and
confirming moves only the address. That includes an account with a higher system role than the member who
asked: a join keeps the higher role, so, as in `MayMergeAccounts`, it would raise the member above
their own. The batch checks this before it writes the key (`MergeOfferRules::accountsRefusal` with the
member as the one doing it), and `PatchSession` checks it again (`user.MayJoinByConfirm`) before it
joins anything, so a "j" key written before the check does not join such an account either.

## Merge offers

A moderator who thinks two accounts are one member can offer to merge them from the Related
Members list (`CreateMerge`, `PUT /api/merge`). Nothing merges until the accounts answer. The
other account always gets a say, because the two accounts may belong to two people.

### The states

| State | merges columns | What happens next |
|---|---|---|
| Offered | `agreed`, `accepted`, `rejected` all NULL | Either account can say yes or no. |
| One account said yes | `agreed` set, `agreedby` the account (NULL when not known), `keepuser` the account it chose to keep, then `asked` when the other account has been emailed | A yes from the other account merges at once. A no from either is final. If nobody has said no 7 days after `asked`, the batch merges. |
| With a volunteer | `agreed` and `referred` set, `asked` empty | An account that should have been asked can't be emailed. The batch never merges it. A moderator who may merge the two accounts combines them or closes the offer. A yes or a no from the other account still counts. |
| Merged | `accepted` set | Nothing. Asking again answers 409. |
| Closed | `rejected` set | Somebody said no, or the API found the accounts could no longer be merged. Nothing ever merges. Accept and Complete answer 400 with `closed: true` and "This offer is closed, so the accounts will stay separate." The page reads `closed`, not the wording, and does not say that a person said no. |

### The keys in the links

Which account is answering is decided by the link and nothing else, never by who is signed in:
two people may share a computer.

- Each account's link carries its own key in the `uid` parameter: the first 32 hex characters of
  HMAC-SHA256 with the offer's secret (`merges.secret`) as the key and `"<offer id>:<account id>"`
  as the message.
  `App\Services\Merge\MergeOfferKeys` makes them and `merge.LinkKey` in Go checks them, with a
  constant-time compare. Both have the same worked example in a test (`MergeOfferKeysTest`,
  `TestLinkKeyWorkedExample`): with secret `0123456789abcdef0123456789abcdef` and offer 42,
  account 1001's key is `ca5a18f2aef6f1c269074e34e1bfb172`.
- The batch's key for finishing an offer is made the same way from `"<offer id>:complete"`.
- The secret never leaves the server: not in an email, not by the API (`GET /merge` returns in `uid`
  the key it was called with), and not in a member's data export (`userdump` withholds it). Anybody who
  had it could answer for both accounts.
- Emails sent before the keys carried `merges.uid`, the same for both accounts. Those links still work,
  and count as "one of the two accounts, we do not know which". **Never make a key from `merges.uid`**:
  both accounts have it. Such an offer has no secret until it first needs one, when the first yes comes
  or a reminder is sent. An offer made now has a secret and no `uid`.

### The API

`iznik-server-go/merge/merge.go`.

`GET /merge?id=&uid=` returns the offer as the link's account sees it: `you` (the account this
link belongs to, or 0 for an old link), `agreed`, `mergeon` (when the merge will happen if
nobody says no), `referred` (true when a volunteer will decide instead, and then `mergeon` is
null), `agreedby` (`"you"`, `"other"`, `"unknown"`, or null before any yes; `"unknown"`
when the first yes or this link does not say which account), `accepted`, `rejected`, and for each
account its name, address with stars and `logins` (only each login's `type`).

`POST /merge`, action `Accept`, with `user1` the account to keep and `user2` the other:

- Refused straight away, as before and at the first yes too: missing parameters (400), an
  account that has gone (404), a TrashNothing account or two different TrashNothing usernames
  (400), a member who opted out of merging (400), an offer already merged (409), and an offer
  that is closed (400, with `closed: true`; not 409, which an older page takes to mean that the
  accounts are already combined). An account its owner has deleted counts as gone,
  even before it is forgotten. `user.MergeRefusal` holds the account checks that `MergeUsersTx`
  makes.
- The first yes sets `agreed`, `agreedby` and `keepuser` in one guarded UPDATE (only while
  nobody has agreed, accepted or rejected) and queues `email_merge_check` to the other account,
  or to both when the side is not known, in the same transaction, then answers
  `{ret: 0, waiting: true, mergeon}`. If the email cannot be queued, no yes is kept and the
  answer is 500.
- The same account saying yes again changes nothing and sends nothing, and gets the same answer.
- The page sends `waits: true` to say that it knows a yes can wait. An older page, or the page in an
  older version of the app, takes any success to mean that the accounts are merged. Without `waits` a
  yes that is waiting is still recorded, but the answer is a 400 with words the page shows as they are:
  we have to check first, and when it will happen if nobody says no, or that a volunteer will decide.
- The other account's yes merges at once with `MergeUsersTx`, keeping the account that person
  chose, and answers `{ret: 0, status: "Success"}` with no `waiting`, as a merge always did.
- After a first yes from an old link, a yes from an account's own link fills in `agreedby` and
  does not merge; the date stays. Another yes from an old link changes nothing.

Action `Reject`, from either link, at any time before the merge, sets `rejected`. It is final.

Actions `Approve` and `Decline` are a volunteer's decision on an offer that was passed to one
(`referred`). They carry the offer's `id` and nothing else: no link key is read, and who may decide
goes by who is signed in. It is anybody who could merge the two accounts directly
(`MayMergeAccounts`). `Approve` merges,
keeping `keepuser`, after every refusal above is checked again; `Decline` sets `rejected`. An offer that
was not passed to a volunteer answers 409.

`getRelatedMembers` lists these pairs first, to anybody who may merge the two accounts, and to Support
and Admin whatever they moderate. Each carries `offer`: its `id`, who said yes (`saidyes`, 0 when not
known), which account is kept (`keep`) and whether this volunteer may combine them (`maycombine`,
from `MayStartMerge`; when not, the card offers only **Keep them separate**). Unlike other pairs they stay on the list when an account has
no login, because nothing else would settle them. The card (`ModRelatedMember`) shows all that with
**Combine them** and **Keep them separate**. The badge counts only pairs whose accounts both have a login.
Ignoring such a pair, or asking about it again, closes the offer that was waiting.

Action `Complete` is for the batch only, with the batch's key. It merges an offer whose other account
was asked at least 7 days ago (`asked`) and that nobody has turned down, keeping `keepuser`, after
every refusal above is checked again. The API checks all of it against the database's clock, not the
caller's.
When the accounts can no longer be merged it sets `rejected`, so the offer is not tried again.

Two requests at once cannot merge twice, lose a no, or send two emails. Each change is a guarded
UPDATE, and the merge marks the offer `accepted` inside its own transaction
(`MergeUsersTxClaiming`), only while the offer is still open, so a no that arrives first stops
the merge and a second yes finds it done.

After a merge through the second yes or `Complete`, the API queues `email_merge_done`. A merge
a moderator does sends nothing.

### The emails

`App\Services\Merge\MergeOfferMailer`, from the queued tasks in `ProcessBackgroundTasksCommand`.
None is a link that acts when opened, because mail scanners open links: the page asks for a
press.

- **The offer** (`MergeOfferMail`, task `email_merge`): to both accounts, each with its own link.
  It says they can ignore it if they would rather keep separate accounts, and that we will not
  join them without telling them first. The footer names the recipient's own address.
- **The check** (`MergeCheckMail`, task `email_merge_check`): after the first yes, to the other
  account. It says who asked, with the address in stars, that we will combine them on the date
  unless told the accounts are not both theirs, that it cannot easily be undone, and that whoever
  uses either account will be able to use the combined one. When the side is not known, both
  accounts get a version that does not say who asked. It goes even to a member who has turned
  other mail off, because it is about their own account. It is not sent once the offer has been
  merged or closed. The task then sets `asked`, which starts the week. If the email fails on our side
  `asked` stays empty, the task is tried again, and nothing merges until it has gone out. After three
  failures `merges:complete-agreed` queues it again, at most once a day and never while one is waiting to
  go. An account that has been asked is not asked again. While a lockdown holds email the task
  waits with the rest, so the week does not start.
- **The referral** (`MergeReferMail`, from the same task): instead of the check, when an account that
  should be asked can't be emailed because it has no address of its own or its address bounces
  (`MergeOfferMailer::cannotEmail`). When the side is not known, one such account is enough, and neither
  is asked. It goes to the moderator who made the offer (`offeredby`), or to Support when they can't be
  emailed or could not merge the two accounts directly: one of them is the moderator's own, or the rules
  of `MayMergeAccounts` say no (`MergeOfferMailer::mayMerge`, the same rule as `MayMergeDirectly`). The
  task then sets `referred` and puts the pair
  back on the Related Members list (`users_related.notified = 0`). A deleted account is not passed on:
  `asked` is set as usual, and the API closes the offer after the week.
- **Done** (`MergeDoneMail`, task `email_merge_done`): to the kept account and to the address the
  other account had, saying which name and address the account is now under and to write to
  Support if that is wrong.

### The batch

- `merges:complete-agreed`, hourly, finds offers whose other account was asked 7 days ago or more,
  with nobody having said no, and posts `Complete` for each to the Go API at
  `config('freegle.api.v2_url') . '/merge'`. A failed call (no answer, or a 5xx) is tried again
  next hour, and one failure does not stop the rest. Only the API closes an offer: when the
  accounts can no longer be merged it sets `rejected`, so the offer drops out and is not tried
  every hour. Any other refusal, such as a request the API could not read, leaves the offer open,
  counts as a failure and is tried again next hour. `--dry-run` counts the offers that are due.
- `merges:remind` re-sends the offer email (the same mailer, each account with its own link, and
  a plain opening line saying the earlier link did not work) for offers since `--since` (default
  2026-04-02) that nobody has answered, where both accounts exist, neither is a TrashNothing
  account, neither has opted out of merging or turned email off or is bouncing. It records
  `merges.reminded` before it sends, so an offer is reminded at most once. It is a dry run that
  prints counts unless given `--apply`.

## What a merge does

Everything runs in one transaction. In order:

1. **Emails.** The kept account's preferred address stays preferred. The discarded account's
   addresses move across with their preferred flag cleared.
2. **Memberships.** Where only one account is a member, the membership moves. Where both are,
   the kept account takes the higher role and the older join date, with that older row's
   `added_origin`. The flags follow `MergedMembershipFlags` (`iznik-server-go/user/user.go`; the
   PHP merge uses `User::mergedMembershipFlags`): an ordinary row on either side makes the result
   ordinary, since either account having chosen the community is enough. If both rows are
   implicit and either is a TrashNothing placement, the result is a placement (`implicit = 1`,
   `rippled = 0`, `tn_unaddressed`), never a ripple join, because a ripple join is later cleared
   and a placement is not. Two ripple joins keep the older row's flags together. When one row
   was placed (by rippling or TrashNothing) and the other chosen, the merge writes the "became
   ordinary" Group/Joined log for the kept account, worded from the placed row's `added_origin`,
   with the reason `merged with an account that chose this community`.
3. **Posts, post history and membership history** move.
4. **Existing log rows** about or by the discarded account are re-pointed at the kept one.
5. **Chat rooms.** `mergeChatRooms` in `iznik-server-go/user/merge.go`. A room between the two
   accounts is deleted, because it would be a chat with oneself. Where both accounts have a room
   with the same other person, or the same community's moderators, the two rooms are folded into
   one: messages, references to the room, roster rows and the latest-message time move, then the
   spare room is deleted. The rest are handed to the kept account. Roster rows follow.
6. **Sessions and logins** move, so the member stays signed in.
7. **Name, system role, join date.** Blank fields on the kept account are filled from the
   discarded one. The higher system role and the older join date win. A TrashNothing id never
   moves, because an account holding one is never merged (see Refusals).
8. **About forty other tables** that reference a user: addresses, donations, images, stories,
   ratings, notifications, volunteering, events and so on. The list is in `MergeUsersTx`; the
   V1 comment there says how it was found. One of them, `ux_experiment_exposures` (which experiment
   arm a send used), is analytics, so it is moved only if the table exists: a merge must not depend
   on it, and a row that clashes with one the kept account already has stays where it is.
9. **Bans** move, and the kept account is removed from any community it is now banned from.
   Both the bans on the discarded account and the bans it made as a moderator keep their
   original dates; `users_banned.date` updates itself on any change, so the merge sets it
   explicitly.
10. **Gift Aid.** The most generous declaration is kept. Every row in `giftaid_asks` (each time
    the donor was asked and did not answer) moves to the kept account.
11. **Two log rows** are written, type `User`, subtype `Merged`, text `Merged <discarded> into
    <kept>`, one against each account, with `byuser` set to whoever started the merge.

After the transaction commits, the discarded account's `users` row is deleted outright. That is
what V1 did, and it is what every table without an explicit move relies on: their rows go with
the foreign key.

## Refusals

A TrashNothing account (one holding a TrashNothing id, or with a TrashNothing address as its
preferred email) is never merged, with another TrashNothing account or with a Freegle account.
`MergeUsersTx` refuses it, so the moderator merge and the email-verify merge both do. That includes
a member who renamed on TrashNothing and so has two accounts: only a TrashNothing id says who
someone is, and `users.tnuserid` is unique, so no two accounts can hold the same one. Their
TrashNothing address goes to the account holding the id TrashNothing names for it, and the other
account keeps its posts and chats (`moveTNAlias`, see "Database Linking" in `trashnothing.md`). See
`.claude/rules/conventions.md`.

An account that is not a TrashNothing account can still hold a TrashNothing address that is not its
preferred one. Two accounts holding two different TrashNothing usernames may be two people, and a
merge can only be undone from a backup taken before it (`user:demerge`), so `MergeUsersTx` refuses that too.

The Related Members list and its counts leave out a pair with a TrashNothing account in it
(`MergeableSidesSQL`), and `users:detect-related` does not link one, since the merge would be
refused. They also leave out a pair the moderator may not merge (`MayMergeSidesSQL`, the SQL twin
of `MayMergeAccounts`; a test keeps the two in step). Before that, a pair showed when either account
was on one of the moderator's communities, and asking about it answered 403 (SR-45GNT). The refusal
(`MsgMayNotMerge`) says what the rule is and that Support can do it.

A member can set `canmerge` to false in their settings. If either account has, the merge is
refused.

In the email-verify case a refusal is logged and the confirmation still succeeds: the address
moves to the member's current account and the other account is left as it was.

A TrashNothing address (`@user.trashnothing.com`, bare or a per-group alias) is the exception,
because it belongs to the account holding the TN id TrashNothing names for it. A member cannot
add one: `PatchSession` answers `ret: 12` with the reason and sends no mail, and the batch's
`email_verify` task skips one queued before that. A key already mailed for one is refused when
it is confirmed (403 with the reason, the key spent), with nothing merged and nothing moved.

## The PHP copy

`iznik-batch/app/Models/User.php` has `merge()`, a second port of the V1 function in PHP.
Nothing in `app/` calls it now that `tn:sync` no longer merges. Nothing checks it against
`MergeUsersTx`, so when you add a table to one, add it to the other. Compared on 2026-10-15,
column by column:

- **Tables.** The same, except that the PHP merge never moves `volunteering` or
  `communityevents`. `volunteering` has no foreign key, so after a PHP merge its rows point at
  a user id that no longer exists.
- **Preferred email.** When the kept account has no preferred address, PHP makes the discarded
  account's preferred address the preferred one. Go promotes the kept account's own oldest
  address instead. The Go behaviour is deliberate: the kept account is the one the member, or
  the moderator, chose, and its address should not be displaced by a flag inherited from the
  other account.
- **Membership settings** when both accounts are in the same community. PHP overwrites the kept
  membership's `configid`, `settings` and `heldby` with the discarded one's. Go keeps the kept
  membership's values and only fills blanks, for the same reason.
- **Chat rooms.** PHP has the logic Go had before October 2026: a room between the two accounts
  is left as a chat with oneself, messages that refer to a folded room are not updated, and the
  other person's roster row is lost when rooms are folded.
- **Refusals.** Both refuse a TrashNothing account, two different TrashNothing usernames and
  either account's settings saying `canmerge` is false. PHP reports the first two as a
  `TnUserIdMergeConflict`. Forcing a PHP merge passes `canmerge` and nothing else.
- **Log text.** PHP appends the reason in brackets.

Everything else is the same: one transaction, deletion of the discarded account after commit,
highest role and oldest join date, system role, join date, bans, the best Gift
Aid declaration, the two log rows.

## A moderator's Discourse account

Discourse knows a moderator by their Freegle user id. A merge keeps one of the two accounts, and
if the one that goes is the one Discourse was linked to, Discourse no longer knows the moderator.
Their email and name stop updating, and their next sign-in would make them a new, empty Discourse
account. This is not rare: the email-verify merge keeps the account the member is logged in as,
which is often the new one.

`sso.RelinkMerged` repairs it. It finds the Discourse account linked to an account merged into
the kept one, using the merge log rows, which travel with the kept account. Then it links that
Discourse account to the kept id with a `sync_sso` carrying the email Discourse already has, so
Discourse matches it by email. A second `sync_sso` brings the email, name and avatar up to date.
The moderator does not need to sign out of ModTools or Discourse.

It runs in three places:

- **After every merge** whose kept account is a moderator, in the background (`MergeUsersTx`).
- **When a moderator signs in to Discourse**, before the sign-in is answered (`DiscourseSSO`), so a
  merge from before this existed is repaired the next time they use Discourse.
- **On request**, `POST /api/discourse/relink` with `{"userid": <kept id>}`, for Support and Admin.

All three need `DISCOURSE_API`, `DISCOURSE_APIKEY` and `DISCOURSE_SECRET` in the Go API, and do
nothing without them.

## Finding a merge afterwards

Search `logs` for type `User`, subtype `Merged`. The text names both ids, so a search on the
discarded id finds it even though that account no longer exists. Merges done by email
verification before October 2026 wrote no log row; the only traces are the discarded account's
`users.deleted` time matching the kept account's `users_emails.validated` time, and posts
re-attributed to the kept account.

## Repairing an old merge

Email-verify merges before July 2026 could strand chat rooms on the discarded account.
`chat:repair-merged-rooms` in iznik-batch finishes such a merge from a file of
discarded,kept pairs. `ChatMergedRoomRepairService` does what `mergeChatRooms` now does, in the
same order.
