---
paths:
  - "iznik-nuxt3/modtools/**"
  - "iznik-server-go/user/**"
  - "iznik-server-go/chat/**"
---

# Traps in ModTools

Most of these reach us as a moderator saying something "isn't showing". The cause is almost
never the thing they point at.

## A moderator sees nothing, and the data is fine

- **A pending post the content check has not reached.** The pending list only shows a Pending
  post once `messages_groups.contentcheck_checked_at` is set, or after 30 minutes
  (`message_list.go`). Anything that makes `messages:contentcheck` skip a post hides it from
  moderators for that half hour, with no error. The lockdown hit this: skipping held posts meant
  the moderators who could still approve them could not see them. Check without acting instead.
- **Email history for a member in no communities.** The endpoint is gated on the moderator and
  the member sharing an active membership, so a member who has left everything returns a refusal
  and the tab looks empty. The emails were in the log the whole time. Support reports this as
  "ModTools isn't showing this email as being sent, or any others".
- **The pending list disagrees with the menu count.** A remembered community filter can hide the
  work while the count still includes it. The tell is that changing community and changing back
  fixes it permanently, and the phone is fine.
- **Another moderator's hold never appears.** The pending list's auto-refresh drops, rather than
  parks, a change that leaves the total the same, and a hold never changes the total. Two
  moderators then act on the same post half an hour apart with no clash.

When triaging any of these, get the timing from production logs before reading code. Each of
these was root-caused from logs and the live database, and in one case an earlier diagnosis from
code alone was simply wrong.

## Member search only ever covers the searcher's own communities

Every member search - by name, by email, by id, with a community chosen or with
"-- Please choose --" - is scoped to the communities the searcher moderates. A member who
has only joined communities they do not moderate is invisible to them, and the search
correctly returns nothing. Rippling makes this common: a post reaches a community from
somebody who is not on it, so the moderator handling the report has no way to see the
account.

This reads as a broken search, and it has been reported as one. Two moderators on the same
thread concluded the search had stopped working across communities, when it had never
looked outside their own. Support access is what crosses that line; there is no moderator
route to it and there should not be.

Before treating "the search finds nobody" as a bug, check which communities the member is
actually on and which the searcher moderates. Both are one query away.

## A member id typed with its "#" used to search for nothing at all

The members list shows a member's id after a hash icon, so moderators read it as "#123" and
type it back that way. The search term goes into the URL, where a "#" starts a fragment, so
the term never became a route parameter: the page fell back to its "choose a community"
prompt and ran no search whatsoever. No error, and it looks exactly like the search being
ignored. The term is now stripped of a leading "#" and encoded, which also fixes names
containing a "/".

Any search term that travels as a path segment needs the same treatment.

## A rare name is the slow search, a common one is fast

The name search is a leading-wildcard LIKE, so no index answers it and the optimiser is
free to choose how it walks the memberships. Given a small LIMIT ordered by membership id
it walks the primary key backwards, betting on filling the page early. A common term does
fill it - an email domain search comes back in tens of milliseconds. A rare one, which is
what somebody looking for one person types, never does, so it walks the whole table.

Measured on production: one community, two matches, 13.0s; the same query driven from the
group index, 0.9s; a term matching nobody, 13.7s. The access path is now pinned with
FORCE INDEX, which makes the index name load-bearing - rename or drop it and name search
500s rather than slowing down.

The ordering is not the lever and must not be "fixed" back: searches order by membership id
because the pagination cursor is a membership id, and they were made to agree deliberately.

The same trap wore a different coat on "find posts by member" (`/modtools/messages`
`subaction=searchmemb`). That one scanned the community's posts newest-first, testing each
poster's name against the term, and stopped once it had a page of matches. It never had a
page: a moderator looking for one person names somebody with fewer posts in the community
than the page size, so the scan ran to the end of the community every time, joining each
approved row to `messages`, `users` and `users_emails` on the way. On a community of 47k
approved rows that was 14-20s whether the term matched a recent poster or nobody, so every
member search there hit `MAX_EXECUTION_TIME` and answered 500 - 16 a day - and the query's
`SELECT DISTINCT` looked like the culprit while merely making it worse. The fix is v1's
shape: find the matching members first (driven from the group index, as above), then their
posts through the `fromuser` index. Any "search for a person, newest-first, stop when the
page is full" plan over a big table has this problem; the person is rare by construction.

## Queued per group, addressed per person

Push notifications are queued **per group**, but the payload is built **per user**: it is the
aggregate work summary across every community that moderator covers. A post touching several of
one moderator's communities therefore sends several byte-identical banners at the same instant.
Any repeat is pure duplication and never carries extra information.

## "Mark all read" is not scoped to moderator chats

The mark-all-seen action updates the whole roster with no chat-type scoping, so a moderator
using it in the ModTools chat list, which only *shows* moderator chats, also marks their
personal member chats read. Their member-side unread badge then never appears.

When a moderator reports a missing unread badge, look for a mark-all-seen call made from
ModTools shortly before.

## Holds are advisory in most places

Only a couple of the surfaces that show a hold actually enforce it, and several never clear it.
A held post can therefore still be acted on elsewhere, and a stale hold can pin a row after the
post was rejected. The hold flag also leaks across communities, so counts, notifications and
chase-ups under-report.

Do not assume a hold blocks anything unless you have checked that specific path.

The badge has its own version of this: it required a content check to have been recorded, so
held posts that had never been checked were missing from the count entirely.

## The all-communities list is one row per post

Unlike the per-community queues, the all-communities message list is keyed by the message, so a
post in several communities appears once. That is deliberate. A moderator asking why a post
"only shows once" there and several times elsewhere is seeing two different lists, not a bug.

## Rippled-in copies leak into per-group queues

A post that rippled **into** a group has an approved row there. Queues that filter on the
collection are fine; a queue that joins on the message id **without** excluding rippled-in rows
shows the receiving group work belonging to somebody else's community. That is what put other
communities' posts in a moderator's Edit queue, and an earlier diagnosis blamed backup-moderator
access, which was wrong.

Any per-group moderation query needs to say what it wants about rippled-in rows.

## Things that look broken because they are not wired up

- **Community boundary editing on the map page does nothing**: the editing bodies are commented
  out, so the page loads and saves nothing.
- **A newly drawn area looks unsaved.** The remap runs some seconds after the write, and the
  page reads before it lands.
- **A moderator route is a redirect shim that is load-bearing.** Links in moderator emails go
  through it, so removing it breaks those mails rather than tidying a route.
- **A post that vanishes after editing** is a server-side effect of editing a pending post, not
  the member's browser.
- **A rejected post can stay pinned** by a hold that the reject never cleared, and a reported
  post below the quorum stays live in browse and digests.

## Keyword lists replaced in name only

Concern keywords were meant to replace worry words, but the old per-community setting is still
consulted, so both lists are live and they disagree. Changing one does not change behaviour the
way you expect.

The Freegle-wide lists did the same for months. `concern_keywords` replaced `spam_keywords` and
`worrywords`, ModTools wrote only to the new table, and three separate pieces of incoming-mail code
went on reading the old ones, each found and fixed on its own. Both old tables are now gone. When a
table is replaced, find every reader and drop the old table in the same piece of work: a reader left
behind gives no error, only an answer that never changes.

Separately, TrashNothing re-subscribes its members by mail, which can reinstate someone who was
banned.

## See also

- `.claude/rules/rippling.md` - one post, many group rows.
- `docs/moderators/` - what moderators are told these screens do.

## The roster date is not when anything happened

`chat_roster.date` is rewritten to now by **every** roster call: mark-as-read, Away or Offline
presence, and Closed all bump it, not just the status change you are looking for. A Blocked row
dated today may have been blocked months ago and merely opened today. Counting "blocks made
today" from it overstated a day by a third.

The moment a member pressed Block is in the API request log, not the table:
`{api_version="v2"} |= "/apiv2/chatrooms" |= "\"status\":\"Blocked\""` in Loki, one per distinct
member and room. The same applies to any "when did they do X" question answered from a roster
watermark: `lastmsgseen` and friends move forward on ordinary viewing.

## The sender's address is not in the database

`chat_roster.lastip` is written only by the roster-status call (`chatroom.go`, the Blocked /
Online / mark-as-read path). A member, or a script, that only sends messages never touches it,
so for those senders every roster row is NULL, `logs_events` has nothing, and
`messages.fromip` only covers posts. A "which addresses did these accounts use" query returns
an empty set with no error.

The record is the apiv2 request log in Loki: `{app="freegle",source="api"}`, JSON fields `ip`,
`user_id`, `endpoint`, `session_id` and `request_id`. The `api_headers` stream, kept seven
days, has the request headers under `request_headers` and joins on `request_id`. Pull with
`query_range`, `direction=forward`, at most 5000 lines per call; a line filter over the whole
retention is slow and a paged pull across the busy hours will time out silently, so bound each
call to a day or an hour.

## A Mod2Mod chat has no user1 or user2

A moderators' chat (`chattype = 'Mod2Mod'`) belongs to its group and has `user1` and `user2`
NULL. Any check that treats "no user1 and no user2" as "the chat does not exist" returns 404 to
every moderator, with the room and the access rules both fine. `GET /chat/:id/message` did this
from 2026-03-20 (fd3a6c755), and posting from 2026-03-28 (70bdee1f4). Test existence by the row's
`id`, then gate with `canSeeChatRoom` plus `mod2ModAllowed` (active moderators only, as
`listChats`).

## A chat that "never arrived" may sit on a merged-away account

An account merge has to move chat rooms *and* their `chat_roster` rows. Before July 2026 the
email-verify merge did neither reliably: the room update failed outright when the survivor
already had a room with the same person (the unique key on user1, user2, chattype), leaving
every room in that column on the soft-deleted loser, and roster rows were never moved at all.
The member sees a conversation vanish, or sees messages arrive in the chat but is never
emailed. No error is logged anywhere.

Until October 2026 the Go API had two merges: the moderator merge, `user.MergeUsersTx`, and a
cut-down copy for the email-verify case in `session/merge.go`, which moved fewer tables, wrote
nothing to `logs` and soft-deleted the loser. There is now one. Confirming an email that
belongs to another account calls `user.MergeUsersTx`, so it moves the same tables, deletes the
loser outright and writes the same `User`/`Merged` pair of log rows, one per account with
`byuser` the member. Do not add a second merge path; the cut-down one is how chats got stranded.
`docs/developers/reference/account-merge.md` says what a merge does. The PHP `User::merge()`
in iznik-batch is a separate copy that nothing in `app/` calls now that `tn:sync` no longer
merges, and nothing checks it against the Go one.

For merges before October 2026 the loser is not findable from `logs` by name. Two traces
survive: the loser's `users.deleted` is the same second as the survivor's
`users_emails.validated` for the email that moved, and the loser's messages were re-attributed
to the survivor, so a stranded room holds messages from someone who is neither participant.
The second also matches support accounts that write into members' chats, so use it only to
confirm the first. `chat:repair-merged-rooms` finishes such a merge from a loser,survivor file;
`user/merge.go` `mergeChatRooms` is what a merge does now.

To a partner such as TrashNothing this looks like the poster changing account mid-chat: a member
posts with one email, signs in with Google under another (two accounts), then confirms the first
address, and the poster's Freegle id changes under the conversation. That is the member joining
their own accounts, not misrouted mail.
## A rejected post's text is often not what the moderator rejected

Members edit a post after it is rejected, usually to take out the words that got it
rejected ("a wrench I could lend or be donated" becomes "to be donated", "£60" becomes
"collection only"). So `messages.subject` and `messages.textbody` today are not what the
moderator judged. Any analysis of moderation decisions against post text, including
evaluating automated review, must first walk the post back through `messages_edits`
(`oldsubject`, `oldtext`) to its text before the first edit after the decision. In one
sample, 52 of 516 decided posts had changed, and reading today's text halved the apparent
catch rate on borrowing and money.

## "A freegler" on screen does not mean the account has no name

`user/namevalidation.go` (`SanitizeDisplayName`, Discourse 9587) rewrites a non-volunteer's
display name to "A freegler" when it trades on the Freegle brand ("freegle", "ilovefreegle",
"freecycle"), pairs "freegler" with an authority word, or is made only of authority words
("Admin", "Support Team"). `iznik-batch/app/Support/NameSanitiser.php` is the copy the mail
uses. The rewrite happens on every read; `users.fullname` is untouched and nothing on the
account records that it was rewritten, so the API, ModTools, chat and the spam warning email
all show "A freegler" with no sign that a name was ever set. `utils.TidyName` produces the same
string for an empty name, so the two cases are indistinguishable on screen.

Every place that shows a member's name has to apply the rewrite itself; nothing does it centrally.
The member-site chat list and chat header (`chat/chatroom.go` `listChats`, which `GetChatRoom`
reuses) built the name from `users.fullname` directly until October 2026, so the scam accounts
showed as "ilovefreegle" in Chats beside a profile saying "A freegler" (Discourse 10173/52).
A new name path needs `SanitizeDisplayName` with `IsNameExempt`, and a test with a brand name.

Read the stored name before saying what a member chose. On 2026-09-20 the scam that mailed the
group forwarders created 4,580 accounts from its own From header, every one stored as
"ilovefreegle"; members, moderators and the warning email all saw "A freegler", and a reply on
Discourse (10174/40) then said the scammer might have picked that name. They had picked
"ilovefreegle"; "A freegler" was the sanitiser.
