# TrashNothing chat messages by API instead of email

Replace the email path that brings TrashNothing (TN) members' chat messages into Freegle with a
poll of a new TN partner endpoint, `https://trashnothing.com/fd/api/chat-messages`, run from
`tn:sync` in the same way as ratings, user changes and posts.

**Scope: inbound only.** Messages Freegle sends to TN members (chat notifications, moderator
mail) stay on email for now and are replaced later. Subscribe/unsubscribe mail, bounces and
group posts are not chat and are not touched here.

The approach is the one the posts work took ([tn-api-post-ingestion.md](tn-api-post-ingestion.md),
PR #1013 and its follow-ups): the email path stays frozen, the API path is additive, a parity job
compares the two on real traffic until they agree, one flag does the cutover, and a coverage
check uses the incoming-mail archive as an independent witness afterwards.

**Status, 2 December: TN has built the endpoint** (Andrew's reply, 7.1). Its records differ from
the contract this plan first asked for:

- **TN keeps no kinds, chat ids or community ids.** Instead the feed will give the address TN
  mailed, and we work those out from it as `route()` does (3.2).
- **The feed's id is TN's own chat message id, and nothing on TN's emails matches it yet.** The
  `X-Trash-Nothing-Log-Id` header is not a correct key, and what TN will add to its emails is still
  to be decided with Andrew. Until then, testing matches on the subject (5.2).
- **TN's notices to volunteers make no chat message at TN**, so the feed never carries them (row 9).

Sections 3.2, 5.2, 7 and 8 have been updated for this. The code on `tn-chat-api` now reads the
feed TN built, and has been run read-only against it (7.1, "What the live feed shows").

**8 December: TN has added `to_email`** (7.1, "8 December"). Every record but about one a day
carries it, and `TnChatAddress` reads each one. **The subject and the text are still redacted** for
our key, on the list and on `GET /chat-messages/{id}`. That blocks the parallel run: the subject
match pairs nothing and the text cannot be compared. The API path now refuses to write a record
TN withheld the text of (`tn-redacted`), and the parity and coverage checks refuse a redacted feed.

**8 December, later: Andrew's answers settle the API** (7.1, "Andrew's answers"). TN's chat mail
now carries `X-trash-nothing-Message-ID`, equal to the record's `tn_chat_message_id`, so the parity
and coverage checks join exactly (`HeaderChatEmailMatcher`, 5.2; decision 8 resolved), with the
subject match kept for older mail. The redaction is deliberate, for privacy: only TN's test accounts
and our test account come through whole. So the parity check no longer refuses a redacted feed: a
withheld record takes its subject and text from its own email and everything else is compared. **The
one open question is the cutover itself:** a withheld record has nothing to write, so the API path
can only replace email if TN serves our production sync the text (7.1, "Still to ask").

**9 December: the first record seen whole** (7.1, "The first records seen whole"), from a TN test
account to ours, with a photo. **TN leaves the photo out of `content` and gives its address in
`photos`**, so the API path now lists the photos' own links after the text (`TnChatMessage::body()`), in
place of the email's one link to a page on TN (decision 10).

**9 December, later: Andrew has explained what we found** (7.1, "Andrew's answers (9 December)").
Senders the feed does not name have removed their TN accounts, and the id log was leaving out one
kind of mail, now fixed. What is left before the cutover is the unredacted text, to be asked for when
we are ready to deploy.

**10 December: TN no longer withholds the text**, and two days of it have been compared on yesterday
(7.1, "What the unredacted feed shows"). 5,378 of 5,392 TN chat emails agree with their records. **Four
changes were needed before the cutover, and are made** (section 6, "Changed before the cutover"). The
first blocked it: some TN chat mail is never in the feed, and the gate would have stopped routing it.

---

## 1. What TN sends us by email today

Every TN chat message reaches Freegle as an email from the member's TN address. Which handler
picks it up depends only on the address TN sends it to.

| # | What the TN member did | Address TN mails | Handler (`IncomingMailService`) | What it writes |
|---|---|---|---|---|
| 1 | Replied in an existing chat | `notify-{chatid}-{userid}[-{chatmsgid}]@users.ilovefreegle.org`, the Reply-To of our chat notification | `handleChatNotificationReply` (:1893), reached from `route()` Phase 2 (:121) | A `Default` message in that chat. User2User, or User2Mod when a moderator wrote to the member |
| 2 | First reply to a Freegle member's post | The poster's address `*-{uid}@users.ilovefreegle.org`, with an `X-FD-MsgId` header naming the post | `handleDirectMail` (:3619), Phase 6 | Finds or creates the User2User chat, writes an `Interested` message with `refmsgid`, applies the rippling reply hold (`holdReplyIfOutsideReach`, source `tn`) |
| 3 | Wrote to a Freegle member, not about a post | Same address, no `X-FD-MsgId` | `handleDirectMail` | `findRefMessage` (:3748) tries a fuzzy subject match on the recipient's posts from the last 90 days; failing that, a `Default` message with the subject put in front of the body |
| 4 | Wrote to a community's volunteers | `{nameshort}-volunteers@groups.ilovefreegle.org` | `handleVolunteersMessage` (:2529), Phase 4 | A message in the member's User2Mod chat with that community |
| 5 | Reported a member or a post | Same as 4, subject `Reporting member "…"` / `Reporting …` | `handleVolunteersMessage` | As 4, but quoted text is kept because the body carries TN's conversation transcript. The feed carries reports of members only, so reports of posts stay on email for good (7.1, 10 December) |
| 6 | TN sent an automated response on the poster's behalf | Arrives as 1 or 2 | As 1 or 2 | Usually dropped. TN's note `[Note: This is an automated response from trashnothing.com on behalf of the post author]` matches the `Automated response` body pattern in `ParsedEmail::isAutoReply()`, which is tested on the raw text before any stripping. As 2, `route()` drops it (:155). As 1, `handleChatNotificationReply` drops it when the chat had a message in the last 5 hours (:1954). Only an older row 1 chat keeps it, and there `StripQuotedService` removes the note. Q2 and Q9 found none in two days |
| 7 | Replied to a digest | `replyto-{msgid}-{uid}@…` | `handleReplyToAddress` (:1624) | Only the digest sets this Reply-To, and digests skip TN members. Q1 found none, so the feed does not need it |
| 8 | Replied to our notification's From instead of its Reply-To | `noreply@ilovefreegle.org` | `handleDigestReply` | Nothing: the member gets the "we can't tell which post" auto-reply and the message is lost. #790 tried to recover these and was closed. The feed gives only the address TN mailed (3.2), so the API path cannot name the chat either and drops these the same way. `to_fd_user_id` might find the User2User chat; that would be an improvement on both paths, not parity |
| 9 | Nobody: TN itself sent a notice to a community's volunteers | `{nameshort}-volunteers@groups.ilovefreegle.org`, From `noreply@trashnothing.com`, signed with TN's secret | `handleVolunteersMessage` | A message in a User2Mod chat from TN's own account on Freegle: the account holding `noreply@trashnothing.com`, named for Trash Nothing, made from that address in December 2020 and holding a TN user id. It has 34 User2Mod chats and has sent 23,818 messages since June 2021 (Q12, Q12b). A notice makes no chat message at TN, so the feed never carries it (Andrew, 2 December). These stay on email for good |
| 10 | Nobody: TN sent an automated message from a member's address, such as how to reply on Freegle, marked `[This is an automated message]` | As 1 | `handleChatNotificationReply` | A `Default` message in that chat, from that member. About one a day. Not in the feed, so these stay on email for good (7.1, 10 December) |

### Results so far

Q1 and Q7, run on yesterday's snapshot of 18 November 2026. The snapshot's chat mail runs from
about 02:30 on 16 November, where the purge cut it off (below), to about 04:00 on 18 November, when
the backup was taken: about 49 hours. Q1's rows add up to 5,468, the same as Q7's days, so every TN
chat mail falls into one of the rows.

| Row | Messages | Senders | Chats |
|---|---|---|---|
| 1, reply in a User2User chat | 3,643 | 1,434 | 1,654 |
| 1, reply in a User2Mod chat | 9 | 4 | 4 |
| 2, first reply to a post | 1,788 | 1,354 | 1,611 |
| 3, message not about a post | 1 | 1 | 1 |
| 4, to the volunteers | 17 | 7 | 14 |
| 5, report | 10 | 10 | 10 |
| 7, digest reply-to | 0 | | |

| Day (Q7) | TN chat mails | Busiest hour | Hours with mail |
|---|---|---|---|
| Mon 16 Nov (from about 02:30) | 2,800 | 218 | 22 |
| Tue 17 Nov | 2,629 | 209 | 24 |
| Wed 18 Nov (to about 04:00) | 39 | 21 | 4 |

What this settles:

- **Volume.** About 2,650 messages a day: 2,629 on Tuesday 17 November, the one whole day in the
  snapshot. Two thirds are replies in existing chats and one third first replies to posts. Mail to
  the volunteers and reports together are about half a per cent.
- **Load on the sync is small.** The busiest hour had 218 messages, about one every 16 seconds. A
  `tn:sync` run every ten seconds will usually see none, one or two, and one page of 100 covers
  about half an hour even at the peak. A feed held for its full hour (`FEED_HOLD_MAX_MINUTES`)
  re-reads at most about three pages a run. The cost is the fourth request a run, not the volume.
- **It agrees with the earlier count.** [trashnothing.md](../docs/developers/reference/trashnothing.md)
  records 28,051 TN replies to Freegle posts in the 30 days to 3 November. 1,788 in 49 hours is
  about 26,000 in 30 days.
- **Row 3 is almost nothing.** TN names the post on nearly every first reply. That supports dropping
  the fuzzy subject match (3.2). Q2's `has_fd_msgid` shows whether `X-FD-MsgId` is on every row 2
  mail.
- **Row 7 is not a TN route.** The feed needs no kind for it, and the gate need not cover
  `replyto-` addresses.
- **Row 4 is mostly TN itself.** 17 messages from 7 senders landed in 14 chats. 11 of them were
  TN's own notices to volunteers, from `noreply@trashnothing.com` (Q4, Q11), which section 1 now
  lists as row 9. That leaves about 6 messages from members to the volunteers in two days. On the
  second snapshot it was 3, beside 10 of TN's notices (Q8, Q11).
- **No member's message to the volunteers goes to several communities.** Q8, on the second
  snapshot, found 13 mails to the volunteers with 13 different texts, and 8 reports with 8. Each
  member message reaches one community's volunteers.
- **Rows 4-5 are rare but handled differently**: different spam checks, and the transcript is kept.
  From members they are about 7 a day: 16 on the first snapshot, 11 on the second, 27 in about 97
  hours. So the parity gate (5.3) must run long enough to see enough of them; fourteen days gives
  about 90.

Q2, on the same snapshot: the headers on TN chat mail.

| Route | Mails | Secret | TN user id | `X-FD-MsgId` | TN message id header | Image part | HTML part |
|---|---|---|---|---|---|---|---|
| 1 notify | 3,652 | 0 | 3,650 | 2,841 | 0 | 0 | 3,650 |
| 2-3 direct | 1,789 | 0 | 1,789 | 1,788 | 0 | 0 | 1,789 |
| 4-5 volunteers | 27 | 11 | 16 | 1 | 0 | 0 | 8 |

What this settles:

- **TN does not put its secret on reply mail.** None of the 5,441 replies carries
  `X-Trash-Nothing-Secret`, while 11 of the 27 mails to the volunteers do. Nothing on our side
  strips it: nothing in the app touches the header, and the only `header_checks` is on the outbound
  relay. So the gate cannot rely on the secret (4.3).
- **The TN user id is on almost every reply.** All but 2 of the 5,441 replies carry it, but only 16
  of the 27 mails to the volunteers. Without the secret anyone could write it, so it is fit for
  measuring (Q4) and for nothing that decides who someone is (conventions).
- **TN names the post on most chat replies too.** `X-FD-MsgId` is on 2,841 of the 3,652 replies in a
  chat. The email path ignores it there and writes no `refmsgid` on a chat reply. The API path does
  the same, for parity (7.1). Using it could be an improvement later, made on both paths.
- **Every first reply but one names the post.** 1,788 of 1,789 do. The one without is Q1's single
  row 3 message, so the fuzzy subject match decided nothing in the window.
- **TN attaches no images to chat mail.** None of the 5,468 has an image part, so `addPhotosToChat`
  never runs for TN mail and the API path need not mirror it for parity. Photos arrive as links in
  the text instead (Q9, below). The feed gives them in `photos` instead (7.1).
- **Q2 missed TN's per-mail id.** It tested only for header names with "message", "chat" or "reply"
  in them. The header scan (below) found `X-Trash-Nothing-Log-Id` on every mail.
- **Nearly every reply is multipart with an HTML part.** The email path uses the text part. Q2's
  `automated` count was 0, but it searched the encoded raw mail, which can hide a phrase. Q9 reads
  the decoded text instead.

Q9, on the second snapshot: what is in the decoded text part the email path stores.

| Route | Mails | No text part | Automated note | Photo links | Any TN link | TN signature | "Collection times" | Quoted lines | Stripped over 20% | Avg kept / text chars |
|---|---|---|---|---|---|---|---|---|---|---|
| 1 notify | 3,577 | 0 | 0 | 35 | 35 | 0 | 5 | 0 | 0 | 80 / 80 |
| 2-3 direct | 1,691 | 0 | 0 | 14 | 15 | 0 | 1,528 | 0 | 4 | 137 / 135 |
| 4-5 volunteers | 21 | 0 | 0 | 7 | 17 | 0 | 3 | 10 | 3 | 739 / 805 |

What this settles:

- **TN's text is already clean.** Every mail has a text part. Replies carry no quoted history and
  no TN signature, and the email path keeps nearly all of it: 80 of 80 characters on average for a
  chat reply, 137 for 135 on a first reply. Only mail to the volunteers loses much, because reports
  carry transcripts. So the feed's `text` should be the text part TN sends today, and the parity
  job's text comparison has little to normalise (5.3).
- **First replies carry TN's "Possible collection times:".** 1,528 of 1,691 do, about 90%. It is
  part of the text the email path stores, so the feed's `text` must include it the same way (7.1).
- **Photos arrive as links in the text.** 56 of the 5,289 mails carry a `trashnothing.com/pics/`
  link, about 1%, to a page with all the photos. The email path stores it as text. The API path has no
  such link, so it lists each photo's own, from the feed's `photos` (7.1, decision 10). Fetching them as attachments would be a later improvement, made on both paths.
- **No automated responses in two days.** Q9 found none in the decoded text, as Q2 found none in
  the raw mail. Row 6 may no longer be in use. The feed keeps the `automated` flag anyway, since it
  costs nothing and the email path still handles the note.

Q3: the Message-IDs on TN chat mail, over the two-day window.

| Message-ID domain | Mails |
|---|---|
| `m2.trashnothing.com` | 2,082 |
| `s2.trashnothing.com` | 1,966 |
| `w5.trashnothing.com` | 1,410 |

All three have the shape `{yymmddhhmm}.{32 hex}@{host}.trashnothing.com`.

What this settles:

- **Every TN chat mail carries a Message-ID TN made.** There is no row with no Message-ID, or with
  the one the email path makes up when a mail has none. Each is the send time (`yymmddhhmm`), a
  32-character hex string, and one of three TN hosts.
- **The Message-ID is a possible key.** If TN adds no id to its emails (5.2), each record could
  carry this Message-ID instead, which the email path already stores in `messages.messageid`.

The header scan, on the same two days: every `X-` header on TN chat mail. It shows the shape of
TN's values, never the values.

| Header | Mails | Value shape |
|---|---|---|
| `X-Trash-Nothing-Log-Id` | 5,468 | UUID |
| `X-Trash-Nothing-User-Id` | 5,455 | 5 to 8 digits |
| `X-Trash-Nothing-Ip-Hash` | 5,447 | 40 hex characters (a SHA-1) |
| `X-FD-MsgId` | 4,630 | 9 digits |
| `X-Trash-Nothing-Meta` | 21 | 11 or 18 characters |
| `X-Trash-Nothing-Secret` | 11 | not shown |
| `X-Spam` | 1 | not TN's |

What this settles:

- **`X-Trash-Nothing-Log-Id` is on every mail, but it is not a key we can use.** It is on all
  5,468, is a UUID, and Q10 found no two mails sharing one, on two snapshots. The plan took it for
  the key of a log TN keeps of what it sends, and asked for the feed's `id` to be it. That was
  wrong: the header is not a correct match for TN's chat messages, and Andrew could find nothing in
  TN that sets or uses it (2 December). The feed's id is TN's own `tn_chat_message_id`. What TN
  will add to its emails to match them is still to be decided, and testing matches on the subject
  meanwhile (5.2).
- **TN has offered a chat log to compare against.** The posts parity check reads `fd-post-log.csv`,
  TN's log of the post mail it sent, which has the same `X-Trash-Nothing-Ip-Hash` column. Andrew
  offers a log of chat message ids instead, which with the header would list every chat message TN
  sent, including any we dropped or never received (7.2).
- **The counts agree with Q2.** `X-FD-MsgId` on 4,630 is 2,841 + 1,788 + 1. The TN user id on
  5,455 is 3,650 + 1,789 + 16.
- **`X-Trash-Nothing-Meta` is a list of TN's servers, and the feed does not need it.** Q10 on the
  second snapshot found 18 mails with it, with values like `w1|w4|w5|w2` and `localhost|w1|w2|w4`:
  TN host names in varying order, most likely the hosts that handled the mail. 17 of the 18 were
  to the volunteers (10) or reports (7). So it marks TN's path for that mail, not anything about
  the message.
- **`X-Trash-Nothing-Ip-Hash` is not needed.** The spam check skips IP checks for TN mail
  (section 2).

Q4: would the API path's rule, the account holding the TN user id (3.1), pick the account the email
path used? Read off the `X-Trash-Nothing-User-Id` header, over the two days.

| Case | Route | Messages | Senders |
|---|---|---|---|
| a. no TN user id header | 1 notify | 2 | 2 |
| a. no TN user id header | 4-5 volunteers | 11 | 1 |
| b. same account: it holds the TN id | 1 notify | 3,639 | 1,429 |
| b. same account: it holds the TN id | 2-3 direct | 1,781 | 1,351 |
| b. same account: it holds the TN id | 4-5 volunteers | 16 | 16 |
| c. no account holds the TN id, sender has none | any | 0 | |
| d. another account holds the TN id, sender has none | any | 0 | |
| e. sender holds a different TN id | 1 notify | 5 | 3 |
| e. sender holds a different TN id | 2-3 direct | 4 | 3 |

What this settles:

- **99.6% need no decision.** 5,436 of 5,458 messages went to the account that holds the sender's
  TN id, so the two paths agree on the sender.
- **Every account the email path used holds a TN id.** Cases c and d are empty: no message came
  from an account with no TN id at all.
- **9 messages, about 4 a day, went to an account holding a different TN id.** These look like
  accounts two TN members share, the case `tn:split-shared-account` exists for. They are the only
  messages the API path would handle differently from the email path.

Q4b: what the API path would do with those 9.

| Route | Account holding the header's TN id | Messages | Accounts used | Chats |
|---|---|---|---|---|
| 1 notify | none | 5 | 3 | 3 |
| 2-3 direct | none | 3 | 2 | 2 |
| 2-3 direct | exists, not in the chat | 1 | 1 | 1 |

What this settles:

- **8 would be skipped.** For each, no account holds the TN id in the header, and the account the
  email path used holds another, so `TnMemberMatch` finds no account and 3.1 skips the message
  (`tn-sender-unknown`). This is the "no account at all" case, and it does occur: about 4 a day.
- **1 would go to the right account.** A first reply whose TN id is held by another account would
  be filed on that account, in a new chat with the poster, instead of on the shared one.
- **The skips come from at most 5 accounts.** Each is an account a second TN member uses but was
  never split out of, so their messages land on the first member's account. Splitting those
  accounts before cutover (`tn:split-shared-account`) gives the second member their own account,
  with their TN id, and their messages then go through. Q4c lists the accounts, from the TN ids
  alone. Run it on several snapshots, since each holds about two days.

Q4c, on the next snapshot (its rows run to the evening of 18 November), found 7 mismatched
messages on 6 accounts. The account ids are kept out of this plan, because it is committed and they
name members. By kind:

| Kind | Accounts | Messages | API path | What fixes it |
|---|---|---|---|---|
| No account holds the header's TN id | 3 | 4 | skips | Split each account: the second member gets an account of their own with their TN id |
| The member has an account, but replied in a chat on the shared one | 1 | 1 | skips (`tn-sender-not-in-chat`) | Split it: when the member already has an account, `tn:split-shared-account` moves their chats and the rest onto it |
| A first reply filed on the wrong account, the right one existing | 2 | 2 | files it on the right account | Nothing for the API path. The email path's address lookup chose the wrong account. Splitting only tidies the history |

What this adds:

- **The skips run at about 2 to 4 a day** across the two snapshots: 8 in Q4b's 49 hours, 5 in
  Q4c's two days.
- **Two kinds of mismatch need different handling.** A shared account that was never split makes
  the API path skip, and is fixed by splitting. An address sitting on the wrong account makes the
  email path misfile, and the API path files those correctly by itself.
- **The pre-cutover split list is short**: 4 accounts on this snapshot. Repeat Q4c on a few more
  snapshots and split what they list, on production.
- **11 mails to the volunteers came from one account with no TN user id.** Q11 shows who.

Q11, on the second snapshot: the TN mail with no TN user id header.

| Route | From | Account holds a TN id | TN's secret | Mails | Communities |
|---|---|---|---|---|---|
| 4-5 volunteers | `noreply@trashnothing.com` | yes | yes | 10 | 10 |
| 1 notify | a member address | yes | no | 1 | |

What this settles:

- **These are TN's own notices, not members' messages.** All 10 come from
  `noreply@trashnothing.com`, carry TN's secret and its server-list header, and went to 10
  communities' volunteers, one mail each. This is row 9 of section 1, about 5 a day.
- **The email path files them under an account with a TN user id.** `handleVolunteersMessage`
  looks the sender up by address, and the account holding `noreply@trashnothing.com` also holds a
  TN user id. So moderators see TN's notices as messages from that account.

Q12: the accounts holding a TN address that is not a member's.

- **One account holds `noreply@trashnothing.com`,** as its preferred address, added on 28 December
  2020. It holds a TN user id, has no member TN address (`@user.trashnothing.com`), and is not
  deleted.
- **It is TN's own account on Freegle (Q12b).** It was made in the same second its address was
  added, which is its only address. Its name says Trash Nothing, and its role is an ordinary `User`.
  It has 9 memberships, 34 User2Mod chats and no User2User chats, and has sent 23,818 chat messages
  since June 2021, about 12 a day on average. Its `messages` rows are only the 10 notices in Q11's
  window, so it has no posts. `addEmailToUser` did not put the address there, so Q13 is not needed.
- **So moderators see TN's notices as coming from Trash Nothing,** which is right, and there is
  nothing to fix. The one open question is whose TN user id it holds. No member's mail in Q4c named
  it as the holder of their id. If it is TN's own system id, notices in the feed would carry that id
  and file on this account under the ordinary rule (3.1).
- **The other six rows are members' own addresses mistyped with a TN domain,** such as a personal
  address with `user.trashnothing.com` run onto the end. They are not TN's. The first version of
  Q12 printed them; it now prints only known system names. They are left out of this plan.
- **They stay on email.** The gate matches only mail From `user.trashnothing.com` (4.3), so these
  keep routing as today. Andrew says a notice makes no chat message at TN, so the feed will never
  carry them (decision 7, resolved).

**A snapshot keeps about two days of chat mail.** `purge:messages` (daily at 02:30) runs
`PurgeService::purgeStrandedMessages`. That deletes a `messages` row more than two days old that
has no `messages_groups` row, is not a `refmsgid` and is not a draft. It does not count
`chat_messages_byemail` as a reference, so it takes every chat email's raw row, and the link row
goes with it (cascade). Q7 shows the cut: the first day in the snapshot starts at about 02:30, two
days before the purge that ran shortly before the backup. Two consequences:

- For this plan, the database only answers for about the last two days of each snapshot. For a
  longer sample, run the queries on several of the seven LVM snapshots. For 30-day volumes, use
  Loki.
- Separately, moderators lose "View original email" in chat review after two days, for all email
  chat, not only TN. That may not be intended; raise it on its own.

### Measure before building, on yesterday

The yesterday server restores production's database and its Loki every night, so most of what
this plan needs to know can be answered before TN builds anything. It has two sources, and they
see different mail.

**The database** has, for about two days, every TN chat mail that became a chat message. The raw
mail is kept in `messages` and linked through `chat_messages_byemail`, with the address it was
sent to, its From and its headers. The queries are in
[2026-11-12-tn-api-chat-ingestion-queries.sql](2026-11-12-tn-api-chat-ingestion-queries.sql):

| Query | Answers |
|---|---|
| Q1 | Volume per row of the table above, by chat type and message type |
| Q2 | Which headers TN chat mail carries: the secret, the TN user id, `X-FD-MsgId`, any per-message TN id. Also how many are automated, carry images, or carry HTML |
| Q3 | The shape of TN's Message-IDs, which is the parity join key (5.2) |
| Q4 | How often the API path's identity rule (3.1) would pick a different account from the email path's, or none |
| Q4b | For Q4's mismatches: whether the API path would file each on the account holding the TN id, or skip it |
| Q4c | The accounts behind those mismatches, by id, for a person to split before cutover |
| Q5 | How many TN chat messages carry images. Not needed: Q2 found no image parts |
| Q6 | Whether `chats:process-incoming` overwrites the review flags set on arrival (it no longer does; end of section 2) |
| Q7 | Messages a day and in the busiest hour, and how far back the snapshot's chat mail really goes |
| Q8 | Whether one message to the volunteers goes to several communities (none does) |
| Q9 | What TN puts in the decoded text: the automated note, photo links, TN links and signatures, quoted history, and how much the email path strips (clean text; photos as links) |
| Q10 | Whether `X-Trash-Nothing-Log-Id` is unique to one mail (it is), and what `X-Trash-Nothing-Meta` holds, by route (TN host names) |
| Q11 | Who sends the TN mail that has no TN user id header: the From domain, and TN's secret and meta headers |
| Q12 | Which accounts hold a TN address that is not a member's, such as `noreply@trashnothing.com`, and since when |
| Q12b | What the account holding `noreply@trashnothing.com` looks like: when it was made, its memberships, posts and chats (TN's own account) |
| Q13 | The envelope-from on TN chat mail, which `addEmailToUser` attaches to an account. Not needed after Q12b |

**Loki** has the mail the email path dropped, which left no rows. Each inbound email has one routed
entry (`source="incoming_mail"`, `type="routed"`, written by `IncomingMailController` after
`route()`) with `envelope_to`, `from_address`, `routing_outcome` and `routing_reason`. Count TN mail
by row and by outcome, and the drops by reason, with something like:

```logql
sum by (subtype) (count_over_time({app="freegle",source="incoming_mail",type="routed"}
  |= "trashnothing.com" |~ "\"envelope_to\":\"notify-" [1d]))
```

Repeat it with each of these filters in place of the notify one:

- Rows 2-3: `|~ "\"envelope_to\":\"[^\"]*-[0-9]+@users\\." !~ "\"envelope_to\":\"(notify|replyto|bounce|readreceipt|handover|digestoff|eventsoff|newslettersoff|relevantoff|volunteeringoff|notificationmailsoff|unsubscribe)-"`.
  The exclusion is needed because notify addresses and the command addresses `route()` handles
  first end in digits too. Without it, local Loki counted `digestoff-` and `bounce-` mail as
  direct mail.
- Rows 4-5: `|= "-volunteers@"`.
- Row 7: `|= "replyto-"`.
- Row 8: `|= "noreply@"`. Only Loki can show these, because they made no rows.

These filters have been run against the local Loki. The line is the entry's message JSON with no
space after the colons, and `| json` exposes `routing_reason` for `sum by`. Production TN mail
was not available to test them on, so check a few raw lines on yesterday first. Run a day at a
time, at the snapshot's time rather than now. A day's `ToUser` plus `ToVolunteers` count should
match Q7 for the same day.

Q2 can only test for header names we already know. The header scan lists every `X-` header name on
TN chat mail, using the parser the email path uses. For TN's own headers it also prints the shape
of each value, such as `digits(8)` or `hex(32)`, to show which could be an id. It never prints a
value, and it skips the secret. Run it from `/var/www/FreegleDocker` on yesterday; the one-off
container skips the batch entrypoint (5.7):

```bash
cd /var/www/FreegleDocker && docker compose run --rm --no-deps -T --entrypoint php batch artisan tinker --execute='
$until = DB::table("messages")->max("arrival");
$parser = app(\App\Services\Mail\Incoming\MailParserService::class);
$names = []; $shapes = []; $mails = 0;
DB::table("messages as m")->join("chat_messages_byemail as cme", "cme.msgid", "=", "m.id")
    ->where("m.arrival", ">=", \Carbon\Carbon::parse($until)->subDays(3))
    ->where("m.fromaddr", "like", "%trashnothing.com")
    ->whereRaw("LENGTH(m.message) > 0")
    ->select("m.id", "m.message", "m.envelopefrom", "m.envelopeto")
    ->orderBy("m.id")
    ->chunk(500, function ($rows) use ($parser, &$names, &$shapes, &$mails) {
        foreach ($rows as $r) {
            $mails++;
            $p = $parser->parse($r->message, (string) $r->envelopefrom, (string) $r->envelopeto);
            foreach ($p->getHeaders() as $name => $value) {
                if (!str_starts_with($name, "x-")) continue;
                $names[$name] = ($names[$name] ?? 0) + 1;
                if ($name === "x-trash-nothing-secret") continue;
                if (str_starts_with($name, "x-trash-nothing-") || str_starts_with($name, "x-fd-")) {
                    $v = trim((string) $value);
                    $shape = ctype_digit($v) ? "digits(" . strlen($v) . ")" : (preg_match("/^[0-9a-f]+$/i", $v) ? "hex(" . strlen($v) . ")" : (preg_match("/^[0-9a-f-]{36}$/i", $v) ? "uuid" : "other(" . strlen($v) . ")"));
                    $shapes["$name $shape"] = ($shapes["$name $shape"] ?? 0) + 1;
                }
            }
        }
    });
arsort($names); ksort($shapes);
echo "TN chat mails scanned: $mails\n\nX- headers (mails carrying each):\n";
foreach ($names as $n => $c) echo str_pad($c, 7, " ", STR_PAD_LEFT), "  $n\n";
echo "\nTN header value shapes (no values shown):\n";
foreach ($shapes as $s => $c) echo str_pad($c, 7, " ", STR_PAD_LEFT), "  $s\n";
'
```

The parsing and value shapes were tested locally on the TN fixture email in a one-off container of
the same form. That doesn't show whether yesterday's `replicas: 0` stops `docker compose run`.

The answers decide:

- which rows the feed must carry;
- which questions in 7.2 we can answer ourselves;
- the baseline the parity job is judged against.

Every drop reason Loki shows needs an equivalent on the API path, or a stated reason why not.
5.7 says how to run all of this safely.

---

## 2. What the email path does, and what the API path does instead

Each item below is either **mirrored** (the API path does the same), **replaced** (the API path
does it by a different rule, deliberately), or **not applicable** (no email, so nothing to do).

### Shared by every row: `createChatMessageFromEmail` (:2122) and `addPhotosToChat` (:2357)

| Email path | API path |
|---|---|
| Body is the text part, or the HTML part converted to text | Not applicable: TN sends text |
| Subject put in front of the body when a direct message is not tied to a post (row 3) | Mirrored, from the feed's `subject` |
| `StripQuotedService` strips quoted history and signatures, including TN's own ("Sent from the trash nothing! Mobile App", "Sent from my account on trashnothing.com", the automated-response note). Skipped for TN reports | TN's `content`, which should be the text part it sends today (to confirm, 7.1). Q9 found that carries no quoted history or TN signature, and the email path keeps nearly all of it. Run the same stripping anyway, so anything TN adds is treated alike, and row 6 reads the same |
| Spam check at ingestion: `SpamCheckService::checkMessage(forChatReply: true)`. For TN mail the IP and country checks are already skipped (`isFromTrashNothing()`), so what runs is content only: our domain in the From name, mention of a known spammer, spam and review keywords on the body | Mirrored, with `from_tn_username` as the From name and `content` as the body |
| `checkReview($body)`, then the "last message in this chat is held, so hold this one" rule, then `mapReportReason` | Mirrored |
| `ChatMessage::create` with `platform = 0`, `processingrequired = 1`, `date = now()` | Mirrored. `platform = 0` matters: `ChatProcessService::updateSenderRoster` treats it as "came by email" and marks the message seen and mailed for its sender. `date` must be the time of ingestion, not TN's date (see 3.5) |
| `spamscore` from SpamAssassin over the raw mail (row 2-3 only) | Not applicable, left null. It is stored, not acted on |
| `storeChatEmailMessage` (:2277) keeps the raw mail in `messages` and links it in `chat_messages_byemail`, which is what ModTools chat review shows as the original email (`cme.msgid` in `chat/chatmessage.go`). Only for two days: `purge:messages` then deletes both (section 1, Results so far) | Not applicable. The message has no original email, like a message written in the app |
| Each image attachment becomes its own `Image` message: uploaded to tusd, a `chat_images` row, the Freegle logo hashes suppressed, held for review as `SameImage` when the hash was used more than 20 times in 24 hours | Not needed for parity: TN chat mail carries no image attachments (Q2), and the email path stores photos as links in the text. The feed leaves them out of the text and gives each photo's own link in `photos` (7.1), so the API path lists those after the text (decision 10). Fetching them as `Image` messages is a later improvement on both paths; `photos` gives one address for each, with no sizes to choose from |
| `users.lastaccess` set to now | Mirrored. `UserManagementService::forgetInactiveUsers` reads it (for accounts with no memberships and no recent logs), so leaving it stale would change who that sweep takes |
| `trackEmailReply` marks our last chat notification to this member as replied, `replied_via = 'email'` | Mirrored with `replied_via = 'tn_api'` (a `varchar(50)`) |
| `addEmailToUser($email->envelopeFrom)` attaches the sending address to the account | **Replaced: not done.** On row 1 the account comes from the notify address and is never looked up, so this attaches whatever address sent the mail to whichever account the address names. That is the address-decides-identity behaviour `.claude/rules/conventions.md` says the replacement must not repeat |
| One routed Loki entry per mail, written by the caller | Mirrored: one entry per feed record, same file and schema, `source="tn_api"` (see 4.4) |

### Per row

**Row 1, reply in a chat** (`handleChatNotificationReply`)

- Misdirected read receipts, bounces and auto-replies are dropped. Not applicable, except for an
  automated response (row 6). The feed has no flag for one, so the API path tests `content` against
  the email path's `Automated response` pattern, and drops a match as the email path does: when the
  chat had a message in the last 5 hours.
- The chat is found by id, following `chat_room_redirects` for merged rooms. **Mirrored**, from the
  chat id in the notify address TN gives as `to_email` (3.2).
- The message gets no `refmsgid`, although TN names the post in `X-FD-MsgId` on 78% of these
  replies (Q2). **Mirrored.**
- A chat whose last message is more than 84 days old (`STALE_CHAT_DAYS`) drops a reply from an
  address not belonging to a chat member. **Replaced**: the sender is decided by TN user id, and
  must be a member of the chat.
- The sender must be in the chat (the two users of a User2User chat, the roster for others).
  **Mirrored.**
- `chatIsClosedToModerator` refuses a moderator writing into a User2Mod chat closed to them. Never
  fires for a TN sender (TN accounts cannot be moderators), but mirror it so the rule lives in one
  shape on both paths.

**Rows 2-3, direct message** (`handleDirectMail`)

- The recipient comes from the uid in the address; the sender by looking up the From address.
  **Replaced** for the sender, by TN user id (3.1). **Mirrored** for the recipient: the uid in
  `to_email`, as the email path takes it, with `to_fd_user_id` as a check (3.2).
- Mail from `noreply@` and mail to oneself are dropped. Self is mirrored; noreply is not applicable.
- `getOrCreateUserChat` (:3902) finds the User2User room in either user order, or creates it with
  both roster rows. **Mirrored.**
- The post comes from `X-FD-MsgId`, else from fuzzy subject matching. **Replaced**: from
  `fd_message_id` only. Keep the subject match only if the parity run shows TN cannot always name the post.
- `Interested` with `refmsgid` when the post is known, `Default` otherwise; the rippling hold when
  the post is known. **Mirrored.**
- No join to the group. TN joins its members to a community before they can reply, and a reply
  never makes a placement ordinary (conventions, "A replier is already a member"). **Mirrored**: the
  API path must not join anyone either.

**Rows 4-5, to the volunteers** (`handleVolunteersMessage`)

- Unknown community, unknown sender, deleted sender: dropped. **Mirrored**, with the community from
  the nameshort in `to_email`, looked up as `findGroup` does, and the sender by TN user id.
- A report is told from other mail to the volunteers by its subject starting `Reporting `, the test
  `handleVolunteersMessage` makes. **Mirrored**, on the feed's `subject`: TN keeps no kind for it.
- Spam detection flags for review and never rejects, because members report spam to volunteers.
  This handler runs `checkMessage` **without** `forChatReply`, so the subject checks (subject reuse,
  bulk volunteer mail, greeting spam) apply too, plus SpamAssassin. **Mirrored** except SpamAssassin.
- `ChatRoom::getOrCreateUser2Mod`. **Mirrored.**
- Quoted text kept for a TN report. **Mirrored**: a report carries its transcript in the text, or in
  a structured field we render the same way.

**Row 7, digest reply-to** (`handleReplyToAddress`) also drops replies to posts more than 42 days
old and to posts on closed communities (and mails the sender about it), and stops the poster being
mailed when the post already has an outcome. `handleDirectMail` does none of this. Mirror the
handler each message would have reached; do not quietly give row 2 row 7's checks. Applying them to
every post reply is a sensible improvement to make on both paths later, not during the switch.

### Downstream, shared, not touched

`chats:process-incoming` (`ChatProcessService`) runs on every chat message whatever its source:
the spammer check, banned-in-common, `chatmodstatus`, block keywords, the review chain, the sender's
roster, the push task and `latestmessage`. Then `ChatNotificationService` mails the other side. The
API path writes rows of the same shape and leaves the rest to these.

**Review flags set on arrival survive processing.** Until 12 November,
`ChatProcessService::processMessage` wrote `reviewrequired` and `reportreason` from its own
decision, starting from 0. So a hold the email path set on arrival (spam check, `checkReview`, the
"last held" rule) was cleared a minute later. Edward fixed that in c5f270ece5: a message that arrives
held stays held with its reason, and processing can add a hold but never clear one.

Q6 confirms the fix in the data, on the 19 November snapshot. 3 processed email-path rows still
carry "Known spam keyword", a reason only the email path writes on arrival. The API path mirrors the
arrival holds, and processing then treats both paths' rows alike. This also lets the parity job
compare holds from the stored rows (5.3).

---

## 3. Rules the API path follows that the email path does not

These are deliberate. Each must be documented in [trashnothing.md](../docs/developers/reference/trashnothing.md)
and explained by the parity job rather than counted as a mismatch.

### 3.1 The sender is decided by TN user id

`.claude/rules/conventions.md`: only `users.tnuserid` says who a TN member is, the email
integration breaks this deliberately, and "its replacement goes by TN user id". So the API path's
sender is the account holding the TN id. When none holds it, TN's public API is asked who the
member is and an account is made for them, exactly as the posts path does
(`TnUserProvisioner::resolveOrCreate`). The account TN names in `from_fd_user_id` is never used:
falling back to it, as `TnMemberMatch` does for ratings and user changes, would let something
other than the TN id say who the member is. A read-only run asks TN but makes no account. TN not
answering holds the sync; a final answer skips the record.

- **Row 1:** the account found must be the one the chat is for. If it is not (TN's id is on a
  different account from the one the notify address named), skip with `tn-sender-not-in-chat` and
  report it once a day to Sentry, like a skipped removal. Never write the message as the named
  account. Q4 found 5 such replies in two days, from 3 accounts. In all 5, Q4b found that no
  account held the TN id, so they fall under the next case.
- **No account at all:** provision one from TN's answer, as the posts path does. If TN does not
  know the member, skip with `tn-sender-unknown`, noted for the coverage check. A member known only
  by an old unstamped account gets a new account of their own, which is in none of the old one's
  chats, so their replies there are skipped as `tn-sender-not-in-chat`. That is accepted: the two
  accounts are never linked or merged. Q4b found 8 in two days, all from accounts that hold another
  TN member's id (section 1, Results so far).

The parity job reports every case where the email path's account and the API path's differ. That
list is useful in itself: each entry is a message the email path filed on an account that does not
hold the sender's TN id. Q4 in the yesterday queries measures this now, from the TN user id header
on the mail. It shows how often each case occurs before anything is built. The header carries no
secret on chat mail (Q2), so it is used here only to measure.

### 3.2 The kind, chat, recipient and community come from the address TN mailed

TN keeps no kinds and no Freegle chat or community ids (Andrew, 2 December). So the feed gives the
address TN mailed, `to_email`, and the API path reads it as `route()` reads the envelope-to:

| `to_email` | Kind | Row | What it gives |
|---|---|---|---|
| `notify-{chatid}-{userid}[-{chatmsgid}]@users.…` | `chat_reply` | 1 | The chat |
| `{nameshort}-volunteers@groups.…`, subject starting `Reporting ` | `report` | 5 | The community |
| `{nameshort}-volunteers@groups.…`, any other subject | `volunteers` | 4 | The community |
| `*-{uid}@users.…` with `fd_message_id` | `post_reply` | 2 | The recipient; the post from `fd_message_id` |
| `*-{uid}@users.…` without | `user_message` | 3 | The recipient |
| Anything else, such as `noreply@` (row 8) | none | | Dropped with the email path's reason, and counted |

The patterns must be the ones `route()` and `ParsedEmail` use, in the same order, so the drift test
(4.3) covers them. That gives parity on the kind by construction.

Reading the address does not bring back the address-decides-identity problem (3.3). The address
says where the message goes, as on the email path, never who sent it. The sender is still decided
by TN user id (3.1), and the address comes from TN's authenticated response, not a mail header.
Where `to_fd_user_id` disagrees with the recipient a member address gives, the address wins, as on
the email path, and the parity job lists the case.

Fuzzy subject matching goes (row 3 keeps the subject in the body when there is no post). Q1 found
one row 3 message in about two days against 1,788 that named a post, so dropping the match costs
almost nothing. On 8 to 10 December it was five in two days, and the email path tied two of them to a
post by subject. The parity check accepts that (section 6, change 4).

### 3.3 No address is attached to the account

See the `addEmailToUser` row in section 2.

### 3.4 Idempotent on TN's message id

The sync re-reads overlapping windows (10s overlap, and whole windows while a feed is held), so the
same record arrives more than once. A new table, `chat_messages_tn`:

| column | |
|---|---|
| `id` | surrogate key (conventions: every table gets one) |
| `chatmsgid` | FK to `chat_messages.id`: the message written for the record. Nullable, and set null on delete (section 6, change 2), so the row outlives the message |
| `tnmessageid` | TN's `tn_chat_message_id`, **unique**. The coverage check joins it to whatever TN adds to its chat mail (5.2, 5.4) |
| `tndate` | TN's date for the message |
| `created` | |

If what TN adds to its emails is something other than its chat message id, add a nullable,
indexed column for that value, filled from the feed while TN still emails, and join on that
instead.

A new table rather than a column on `chat_messages`, which is very large and would need a
node-by-node ALTER. The message and this row are written in one transaction, and the unique key
decides a race. The feed's photos are links in the text (7.1). If they are later stored as photos,
their `Image` messages join the same transaction and `chatmsgid` names the first message written. The uploads to tusd then happen before
the transaction, and a lost race orphans those blobs, which is acceptable.

### 3.5 `date` is the time of ingestion

`ChatNotificationService::getUnmailedMessages` admits messages by `chat_messages.date` inside a
four-hour look-back (`.claude/rules/laravel-batch-traps.md`, "Anything that holds a chat message and
releases it later..."). If the sync falls behind and we wrote TN's date, a message read more than
four hours late would never be mailed to the Freegle member, with no error. So `date = now()`, as
on the email path, and TN's date goes in `chat_messages_tn.tndate`.

### 3.6 Order within a chat

The review chain (`ChatProcessService`, "the previous message is held") and the chat display both
go by `chat_messages.id`. TN documents no order for its other feeds, so sort each window's records
by `(date, id)` before writing. A message read late, after a later one in the same chat, still lands
after it; that is the same as the email path when mail arrives out of order.

---

## 4. Architecture

```
TNSyncCommand (every 10s, PreventsOverlapping)
  ├── RatingsSyncer
  ├── UserChangesSyncer
  ├── PostSyncer          → GroupPostIngestionService
  └── ChatMessageSyncer   → ChatMessageIngestionService      (new)
```

### 4.1 `ChatMessageSyncer` (`app/Services/TrashNothing/Sync/`)

Built like `UserChangesSyncer`, which reads the same partner API:

- `GET {api_base_url}/chat-messages?key=…&page=…&per_page=100&date_min=…&date_max=…`, with the
  partner key `FREEGLE_TN_API_KEY` (not the developer key the posts sync uses). TN's response is a
  list of records (7.1); whether it is a bare array or wrapped, and the largest `per_page`, are to
  confirm from a sample.
- `ReadsTnFeedByDay` for windows longer than a day; the shared `TrashNothingRateLimiter` (750ms
  between requests, about a sixth of TN's 2 a second). A fourth request adds under a second to each
  run.
- `fetchFailed()` joins the existing stored-date hold (`FEED_HOLD_*` in `TNSyncCommand`): a page that
  cannot be read holds the date for up to an hour, then gives up with a Sentry alert. Re-reading is
  safe because of 3.4.
- `--local-testing` reads `tests/fixtures/tn_sync/chat_messages_page_{n}.json`; `--dry-run` writes
  nothing and traces each would-be write as `TN-SYNC-TRACE [CHAT-WRITE]`, as the other syncers do.
- A response is never logged whole: the records are private conversations.

### 4.2 `ChatMessageIngestionService` (`app/Services/TrashNothing/Ingestion/`)

A TN-only reimplementation of the four handlers in section 2 plus `createChatMessageFromEmail`,
working on a DTO instead of `ParsedEmail`. `addPhotosToChat` is left out, because TN chat mail
carries no images (Q2): the email path has the photos as links in the text, and so does this one, from
the feed's `photos` (7.1). Same structure as
`GroupPostIngestionService`: it decides the outcome and never touches Loki; it keeps a routing
context with the email path's `dropped()` / `getLastRoutingContext()` semantics; drop reasons use the
email path's exact strings where there is an equivalent (`Reply to non-existent chat`,
`User not part of chat`, `Volunteers message to unknown group`, …) and their own documented strings
otherwise.

One structural change from the posts service: split it into

- `plan(TnChatMessage $record): ChatIngestPlan`, read-only and deterministic: chat, sender,
  recipient, chat type, message type, `refmsgid`, final text, review decision and reason, or a drop
  with its reason; and
- `apply(ChatIngestPlan $plan)`, which writes.

The parity job (section 5) then calls `plan()` against production without any write, which is safer
than the posts approach of running both paths in rolled-back transactions, and does not need the
email path replayed at all.

### 4.3 Flag and gate

- **`FREEGLE_TN_INGEST_CHAT_VIA_API`**, `freegle.trashnothing.ingest_chat_via_api`, default off. Its
  own flag, not the posts one: the two cut over at different times and roll back independently. Like
  the posts flag, it is one switch for the whole cutover, because neither half is safe alone (API on
  with email still routing writes every message twice; email off with the API off loses them). On,
  it:
  - lets `ChatMessageSyncer` write;
  - makes `TnEmailRoutingGate` skip routing TN chat mail (still archived, outcome `SkippedTnApi`);
  - schedules `tn:verify-chat-coverage` (5.4) and makes the `tn:sync (chat)` scheduled-outcome check
    live.
- **The gate predicate must stay narrow.** A new `isTrashNothingChatMessage()` beside
  `isTrashNothingGroupPost()` matches mail that meets all three conditions:
  - It comes from a TN sender: From at `user.trashnothing.com`, envelope-from at TN's domain as
    `ParsedEmail::isFromTrashNothing()` reads it.
  - It goes to an address `route()` would hand to one of the handlers the feed covers. This mirrors
    `route()`'s phase order, as `claimedByAnEarlierPhase()` does.
  - It carries `X-trash-nothing-Message-ID`, so the feed has a record of it (section 6, change 1).

  It must not take what those handlers drop or treat differently before writing anything: bounces,
  read receipts and auto-replies. Gate each row of section 1 separately, so a kind of message the
  feed does not carry keeps arriving by email. Skipping too widely loses real members' mail with no
  error.

  The gate cannot use TN's secret, which Q2 found on none of the 5,441 replies. The sender's domain
  is enough here, because of which way a mistake goes:
  - A Freegle member's mail never comes from a TN address, so it cannot be skipped by mistake.
  - A forged mail from a TN address would be skipped, and so not delivered. That is safer than
    today, when a reply to a notify address is written as whoever the address names, without
    checking the sender unless the chat is more than 84 days old.

  The parity job's layer 1 then shows that every mail the predicate matches has a feed record.

  TN's own notices to volunteers (row 9) come From `noreply@trashnothing.com`, not from
  `user.trashnothing.com`, so the predicate does not match them and they keep routing by email.
  That is permanent: they make no chat message at TN, so the feed never carries them (decision 7).
- **Drift guard.** Add the chat handlers, `createChatMessageFromEmail`, `findRefMessage` and the
  envelope-to parsing the API path copies (3.2) to `EmailPathMirrorDriftTest`, so an edit to the email side forces a decision about the API side. Add
  `addPhotosToChat` too if the API path comes to store photos rather than link to them.

### 4.4 Loki

`LokiService::logIngestedChatMessage()`, built on the same private `buildRoutedMessage()` /
`buildRoutedEntry()` as `logIncomingEmail()`: file `incoming_mail.log`, labels identical except
`source="tn_api"`, subtype from `RoutingResult` (`ToUser`, `ToVolunteers`, `Dropped`, `Failure`),
`routing_reason` byte-identical where an equivalent exists, plus `tn_message_id` on the API side. One
entry per record, emitted by `ChatMessageSyncer` after `apply()` returns, exactly once per record as
`PostSyncer::processPost()` does. Run-level events (`failed`, `completed`) go to the batch stream.

---

## 5. Comparing the two paths

### 5.1 How this differs from posts

The posts parity check replayed TN's post-log CSV through the email path and ran both paths in
rolled-back transactions on a database with the groups. Chat cannot be replayed sensibly: a reply
needs the real chat room, the real users and the real state of the chat. It does not need to be.
Until cutover the email path is live on production and has already written the real result. So the
parity job compares the API path's `plan()` with what the email path actually wrote, read-only, on
production.

Because it reads production chats, it runs only on batch-prod or on yesterday's copy (5.6). Either
way it prints ids, outcomes and hashes of the text, never the text itself.

### 5.2 The correlation key

For posts it was `tnpostid`. For chat, the feed's id is `tn_chat_message_id`, and TN's mail does not
carry it today.

**Decided, 8 December: `X-trash-nothing-Message-ID`.** Andrew added the header to TN's chat mail,
equal to the record's `tn_chat_message_id`. `ChatEmailInventory` reads it, and `HeaderChatEmailMatcher`
joins on it. The subject match below, its fallback for mail sent before the header, has been removed
(section 6, change 1). The paragraphs below are the history of the choice.

**Was undecided: what TN's chat emails will carry to match them to API records.** The plan first
assumed `X-Trash-Nothing-Log-Id` could be that key. It cannot: the header is not a correct match
for TN's chat messages, and Andrew could find nothing in TN that sets or uses it. Andrew has offered
to add something to the emails. What he adds, and so what the parity job, the coverage check and
`tn:verify-chat-coverage` join on, is still to be agreed (section 7). The preferred option is
`tn_chat_message_id` in a header on every chat email, which would make three joins exact, with no
change to the frozen email path:
- **the parity job** would join each email's header to the record's `tn_chat_message_id`;
- **the coverage check after cutover** would join an archived email's header to
  `chat_messages_tn.tnmessageid` (5.4);
- **a miss** would be looked up at TN by that id, with `GET /fd/api/chat-messages/{id}` (7.1).

Whatever TN adds, only mail sent after it ships can be joined exactly. So the fourteen days of the
parallel run (5.3) count from then.

**For now, match on the subject.** The feed has the email's `subject`, so testing can start before
TN adds anything, and that includes trying an implementation against the real feed. The subject is
not unique: every reply in a chat repeats it (`Re: …`). So match an email to a record:
- on the subject;
- narrowed by the sender (the email's `X-Trash-Nothing-User-Id` header against
  `from_tn_user_id`) and by the address mailed (envelope-to against `to_email`);
- taking the nearest in time where several still match.

A tie that is still left is reported as "not matched", not guessed. This is a testing aid, not
the key for the cutover gate. Keep the matching behind one interface, so the exact key replaces it
when TN's emails carry one.

Other options, if TN cannot add an id:
- the feed carries each email's Message-ID, which the email path already stores in
  `messages.messageid` (Q3);
- a join on (chat or sender/recipient pair, normalised text hash, time within ten minutes). That
  works but makes every layer noisier.

### 5.3 `tn:chat-parity-check`

Hourly on batch-prod during the parallel run, and on demand with `--date-min` / `--date-max`. The
window runs about an hour behind real time, so both paths and `chats:process-incoming` have
settled, and well inside the 48-hour archive retention.

- **Email side**: the incoming-mail archive for the window (through `IncomingArchiveReader`, as
  `ArchiveInventoryService` does), keeping the TN chat mail the gate predicate matches (called
  without the flag), with each email's `Message-ID`, its `routing_outcome`, and for those that made
  a message, the `chat_messages` row and its image messages.
- **API side**: the feed for the same window, each record through `plan()`.
- **State is read as it was when the message arrived.** By the time the job runs, the email path
  has written its own copy of the message, and maybe later ones. Without care, `plan()` would take
  that copy as "the last message in this chat" for the review chain, and judge staleness from a
  later `latestmessage`. So `plan()` takes an optional "as of" chat message id, the email copy's,
  and those reads look only at messages before it. A message the email path dropped has no copy,
  so the current state is used.

Layers, modelled on the posts check:

1. **Coverage (fails the run).** Every TN chat email has an API record. A miss is listed with its
   Message-ID and the email path's outcome, after asking TN about it by its chat message id, once the
   emails carry one (deleted, or sent to us by email only).
2. **Extras (reported).** API records with no email. Some are expected and each kind is named:
   row 8's misrouted replies, which the email path loses. Anything between two TN members fails the
   run, because it should never be in the feed.
3. **Outcome (fails the run).** Both paths made a message, or both dropped it for an equivalent
   reason. Differences that 3.1 explains are reported in their own section, not failed.
4. **Content (fails the run)**, where both made a message: chat id, sender, chat type, message
   type, `refmsgid`, normalised text, number of images and their hashes, and the hold set on arrival.
   The email side's hold is read from the stored row, since processing keeps it (section 2). A stored
   hold whose reason only processing writes (`Last`, `Spam`, or one of its content checks) is
   processing's own, and is left out of the comparison. Text needs little normalising: Q9 found the
   email path keeps nearly all of TN's text part, which has no quoted history or signature. Compare
   after trimming whitespace and line endings, and tune only if the parity run shows a need, as the
   posts work did with `OFFERED:` and `OFFER:`. "The email had extra text" is reported apart from
   "the API is missing text", which fails.
5. **Loki (fails the run).** The two routed entries have the same labels apart from `source`, the
   same keys, and the same outcome and reason where layer 3 agreed.

The run ends with `logBatchJob('tn:chat-parity-check', …)` and a non-zero exit on any failing layer,
so a failure alerts through the scheduled-outcome checks.

**Cutover gate:** fourteen consecutive days with layers 1, 3, 4 and 5 clean, apart from documented
divergences, and every extra in layer 2 explained. At the rate Q1 and Q7 found, that is about
37,000 messages, but only about 90 from members to the volunteers and reports. TN's own notices
(row 9) stay on email and are not counted. Check that each of rows 4 and 5 has been seen clean
before cutting over.

### 5.4 After cutover: `tn:verify-chat-coverage`

Ask TN to keep emailing chat messages for a soak period after cutover. The gate skips routing them
but the archive keeps them, as for posts. The hourly check reads the key TN adds (5.2, still to be agreed)
from each archived TN chat email and expects a `chat_messages_tn` row with that `tnmessageid`. A miss is
looked up at TN by that id and classified. Backfilling a genuine miss goes through the same `plan()`/`apply()`, behind
the rails the posts verifier uses (a per-run cap that alerts instead of backfilling en masse, an age
guard, escalation when a backfilled message is still missing) and starts report-only.

### 5.5 Rollback

Turn the flag off and the email path routes TN chat mail again at once, which is why TN must still be
sending it. A message read by the API just before the switch and emailed just after could be
delivered twice; the email path cannot see `chat_messages_tn`. Accept that, and say so in the
runbook, rather than teach the frozen email path about it.

### 5.6 Rehearsing on yesterday

Run the same job on yesterday against a past day's snapshot: first, before anything runs on
batch-prod, and then daily through the parallel run. Yesterday has three advantages:

- Nothing it does can touch production.
- It can look further back. Each snapshot holds about two days of chat mail in `messages` (section
  1, Results so far), and there are seven snapshots, so together they cover about a week. Loki
  keeps 31 days. The archive keeps 48 hours.
- It can be run again on any of those snapshots.

What to run there:

- **Take the email side from the database, not the archive** (`--email-side=db`). TN chat mail
  comes from `messages` and `chat_messages_byemail` for the window, matched to the feed on the subject
  for now, and on the key TN adds to its emails once agreed (5.2). Drops come from yesterday's Loki and are compared
  as counts per reason, because a dropped mail left no row and so no log id behind. Choose windows that end before the snapshot was
  taken (`MAX(messages.arrival)`).
- **Read TN's feed for the same window.** Reading is safe; the feed only answers GETs. It does need
  the partner key on yesterday. Agree that with Edward first, and keep the key out of any PR.
- **`--apply`, on yesterday only.** Yesterday's clone is discarded at the next switch, so the API
  path can write its messages for real there. The job then compares written rows with the email
  path's rows, images and `chat_messages_tn` included, instead of comparing plans with rows.
  - The command refuses `--apply` unless `FREEGLE_TN_PARITY_ALLOW_WRITES` is set, and only a
    yesterday run sets it.
  - Before an `--apply` run, check that `TUS_UPLOADER` in the container is the local tusd. The
    yesterday override points the API and the dev sites at `uploads.ilovefreegle.org`, and an image
    upload there writes to production storage. The API path uploads nothing, photos being links in the
    text, so this only matters if it comes to store them.
  - Running `chats:process-incoming` on the clone afterwards also compares the state after
    processing. It queues push tasks, but nothing on yesterday sends them while batch is off.
- **Test the gate predicate on real mail.** Run `isTrashNothingChatMessage()` and the existing
  `isTrashNothingGroupPost()` over every raw mail a snapshot holds: about two days of chat mail,
  and 30 days of group posts. The chat predicate must match exactly the TN chat mail Q1 counts, row
  by row, and nothing from anyone else. A false match is a member's mail the cutover would silently
  stop routing. Repeat on several snapshots.
- **Check query plans.** Run `EXPLAIN` on production-sized tables for each query the ingestion
  service and the parity job run: the "last message in the chat" read and the `chat_messages_tn`
  lookups, plus the `SameImage` count over `chat_images` if photos come to be stored. Run the `chat_messages_tn` migration on the
  clone to time it.
- **Rehearse the cutover and the rollback.**
  1. In a one-off container on the clone, with the flag on, read a past day of the feed and write it.
  2. Run the coverage check over that day, joined on the Message-ID, with the raw mail in `messages`
     standing in for the archive. Confirm it finds every message.
  3. Turn the flag off and re-read the day. Confirm nothing is written twice.

### 5.7 Running things on yesterday safely

- **Use a one-off container.** The batch container is off on yesterday on purpose (`replicas: 0`):
  the scheduler must not run against the snapshot. Its entrypoint runs `artisan migrate` and then
  starts supervisor, so skip it, for example
  `docker compose run --rm --no-deps --entrypoint php batch artisan …`.
- **Run branch code from its own checkout.** The yesterday containers and scripts run from
  `/var/www/FreegleDocker`, and the VM is deployed by hand, so switching that checkout's branch
  changes yesterday for everyone using it.
- **Anchor windows on the snapshot.** `NOW()` there is today, not the snapshot, so use
  `MAX(messages.arrival)`.
- **Finish long jobs before anyone switches days.** Switching with `switch-backup.sh` discards
  anything written to the clone. That is what makes `--apply` safe there, and also why a long
  comparison must finish before a switch.
- **Print counts and ids, never message text.** The snapshot is production data, and these are
  private conversations.
- **Watch image uploads.** Mail goes to Mailhog, but images go to production storage unless
  `TUS_UPLOADER` says otherwise (5.6).

---

## 6. Phases

| Phase | What | Writes chat messages on production? |
|---|---|---|
| 0 | Run the section 1 queries and the header scan on yesterday. Agree the contract in section 7 with Andrew, cut down to what yesterday could not answer. TN built the endpoint by 2 December; the questions left are in 7.1 | No |
| 1 | PR: `ChatMessageSyncer` (read-only), the DTO, fixtures, `ChatMessageIngestionService::plan()`, `tn:chat-parity-check` with both email sides (archive and `db`), the migration for `chat_messages_tn`, docs. Rehearse on yesterday first (5.6), then deploy and run the parity job hourly on batch-prod | No |
| 2 | Parallel run: hourly on batch-prod, plus daily on yesterday over the previous day, with `--apply`. Fix what either finds, on the API side, and adjust the contract with TN if needed | No |
| 3 | PR: `apply()`, the flag, the gate, `logIngestedChatMessage`, `tn:verify-chat-coverage`, the drift test, docs. Ships with the flag off. Rehearse the cutover and the rollback on yesterday, and run the gate over 30 days of real mail there. Split the shared accounts Q4c lists, on production, so the identity rule rarely skips | No (flag off) |
| 4 | Cutover: turn the flag on. TN keeps emailing; the coverage check runs | Yes |
| 5 | After the soak, TN stops emailing chat messages. Later, outbound | Yes |

### Implementation status (19 November)

The code for phases 1 and 3 is on branch `tn-chat-api`, against the contract this plan first
proposed, and tested on fixtures only. Both flags are off. TN has since built the endpoint to a
different shape (7.1); see "To change for the endpoint TN built", below.

Built: `chat_messages_tn`; `TnChatMessage`; `ChatMessageIngestionService::plan()` and `apply()`;
`ChatMessageSyncer` in `tn:sync`; `TnEmailRoutingGate::trashNothingChatKind()` and the skip;
`LokiService::logIngestedChatMessage`; `tn:chat-parity-check` (archive and `db` sides, `--apply`);
`tn:verify-chat-coverage`; the `tn:sync (chat)` scheduled-outcome check; the drift test; docs.

Decided while building, for review:

- **A read-only flag of its own, `FREEGLE_TN_READ_CHAT_FEED`.** Reading the feed in `tn:sync` before
  TN serves it would ask for a missing endpoint every ten seconds. While only reading, an unreadable
  page does not hold the stored date (the email path still writes the messages); after the cutover
  it does.
- **Per-kind cutover (decision 3) is `FREEGLE_TN_INGEST_CHAT_KINDS`**, read by both the gate and the
  syncer.
- **`email_tracking.replied_via` is `enum('amp','website','email')`, not a varchar**, so `tn_api`
  needed a migration (appending an enum value, `ALGORITHM=INSTANT`).
- **The gate leaves every auto-reply to email**, as 4.3 says, although the email path drops a chat
  reply's auto-reply only when the chat had a message in the last five hours. A message that reads
  like an auto-reply, in an older chat, would be written by both paths. The parity run will show
  whether that happens.
- **Records not written are noted in `DeliberateSkips`** (`chat:{id}`), which also keeps a re-read
  window from logging them twice and tells the coverage check they were decided.
- **Layer 5 is a test, not part of the parity job.** `TnChatApiParityTest` runs one message through
  `route()` and through the syncer and asserts the same rows and the same routed Loki entry, by row of
  section 1. On real traffic the API path writes no entries until the cutover, so there is nothing for
  the hourly job to compare before then.
- **The gate over real mail is `tn:chat-gate-check`** (5.6): it fails on any match the email path did
  not make a chat message of, and lists TN chat it leaves to email, with why.
- **`--feed=email`** on the parity job builds each record from its email (`SyntheticChatFeed`), to test
  our side on yesterday before TN serves the feed. First run, 17 November: 2,529 of 2,550 agree.
  Second, 24 November: 2,626 of 2,654 agree, and the gate check matched all 2,654 and nothing else
  (it left TN's 11 notices to email). What differed: 7 TN id rule skips, as expected; one first reply
  to an account merged away since (now sent to the post's poster, as the email path does); 15 holds
  that only the API path made, which look like arrival holds a moderator has since approved; 4 texts
  forgetting the sender cleared since; one hold a block keyword cleared since, by rejecting the
  message when it was processed, with no reviewer; and one text that differs from its first
  character. That last is a chat message written two and a half hours after the raw mail it is
  linked to arrived: a later mail with the same Message-ID, linked to the stored copy, whose own chat
  message is no longer linked to it. The check now lists the approved holds, the rejected one and the
  forgotten senders as explained, and the later mail as not comparable. Rerun, 24 November: no
  failures in any layer, 2,649 agree, 26 explained, 1 not comparable. 23 November: no failures,
  2,896 of 2,917 agree, 21 explained. The gate check over both days listed 3 mails with no chat
  message, none a post: the duplicate purge had deleted each since, one a second send of the same
  text, two a forgotten member's, whose cleared texts all repeat each other. It now counts a raw
  copy with no link and no post type as matched, chat message deleted since.
- **Built 3 December:** the `db` side's drop counts from Loki (`ChatEmailDrops`), compared per
  reason with what `plan()` drops among the records with no email. Tested on fixtures; it needs the
  real feed, with `to_email`, to mean anything. Photos were built on 9 December, as links (7.1).

**Changed for the endpoint TN built** (7.1, 2 December). Done on `tn-chat-api`, each item as its own
commit, all tested:

- `TnChatMessage::fromArray` reads TN's field names: `tn_chat_message_id`, `from_tn_user_id`,
  `from_fd_user_id`, `from_tn_username`, `to_fd_user_id`, `content`, `fd_message_id`, `to_email`.
- The DTO loses `kind`, `fdChatId`, `fdGroupId`, `reportedFdUserId`, `reportedFdMsgid`, `automated`
  and `emailLogId`, and `KIND_TN_NOTICE` goes. Kind, chat, recipient and community come from
  `to_email` and the subject (3.2), parsed with the patterns `route()` uses. An address that fits
  none is dropped and counted.
- The recipient on rows 2-3 comes from the uid in `to_email`, not from the post's poster. The parity
  job lists any record where `to_fd_user_id` disagrees.
- An automated response is found by testing `content` against the email path's pattern, not by a
  flag.
- The correlation key: `logId()` and every read of `X-Trash-Nothing-Log-Id` go, in the parity job
  (both sides), the gate check and `tn:verify-chat-coverage`. The header is not a correct key. Put
  the matching behind one interface. For now, implement the subject match (5.2) so it can be tested.
  Swap in the exact key once Andrew has said what TN's emails will carry. Done 8 December:
  `HeaderChatEmailMatcher` on `X-trash-nothing-Message-ID`, the subject match its fallback.
- `ChatMessageSyncer` reads the response's real shape, `{"messages": [...]}`. The fixtures are in
  that shape, with made-up values: the live sample names members.
- Also done: `TnChatAddress` reads `to_email` with `MailParserService` itself and `route()`'s
  phase order; the recipient is found as `findUserByEmail()` finds it (uid, then whoever holds the
  address, then canon), which replaces the "post's poster" fallback; automated responses are dropped
  as the email path drops them; the subject match is `SubjectChatEmailMatcher` behind
  `ChatEmailMatcher`, used by the parity check and `tn:verify-chat-coverage`, which now reads the
  feed for its window instead of asking TN for each miss by id (that endpoint is not built, below);
  the parity check lists a `to_fd_user_id` that differs from the address's recipient.
- `SyntheticChatFeed` (`--feed=email`) builds records in TN's shape, with `to_email` from the
  envelope-to, so it tests the address parsing too.
- `EmailPathMirrorDriftTest` gains the envelope-to parsing (4.3).

**Q13 settles the gate's envelope test.** Every TN member's chat mail on the second snapshot has the
member's own `@user.trashnothing.com` address as its envelope-from: 3,577 replies in a chat, 1,691
first and other replies, 11 to the volunteers. So `ParsedEmail::isFromTrashNothing()` is true for all
of it and the gate matches it. TN's 10 notices come from `noreply@trashnothing.com`, envelope and
From, and the gate leaves them alone because their From is not a member's address.

**Tests**, for each PR: the ingestion service per row of section 1 and per drop reason; the
syncer's paging, day windows, ordering, `fetchFailed()` and the stored-date hold; idempotency on a
re-read window; a test that feeds the same message through `route()` and through the API path and
compares the rows and the Loki entries (the chat version of `TnApiLokiParityTest`); the parity job
per layer, with fixtures as in `EmailApiParityTest`; and the gate, one test per phase of `route()`
it must not swallow. Run the Laravel and Go suites through the status container.

**Docs**, same PR as each change (`scripts/check-docs-freshness.mjs` enforces it, since
[trashnothing.md](../docs/developers/reference/trashnothing.md) covers `IncomingMailService.php` and
`app/Services/TrashNothing/**`): a "Chat messages via the API" section in trashnothing.md, its
moderator-visible effect (no "original email" in chat review for TN messages), and the note in
[tn-api-post-ingestion.md](tn-api-post-ingestion.md) section E that "the TN API exposes no chat
messages endpoint", which will no longer be true.

### Changed before the cutover (10 December)

From the run on yesterday (7.1, "What the unredacted feed shows"). All made on `tn-chat-api`, and none
run on yesterday again yet.

1. **The gate leaves mail with no `X-trash-nothing-Message-ID` to the email path. This blocks the
   cutover.** That mail has no feed record, so the gate would have stopped routing messages nothing
   else writes: 7 in two days, 5 of them reports.
   - `TnEmailRoutingGate::trashNothingChatKind()` returns null when the header is missing. The
     parity and coverage checks find their mail with the same function, so their misses go too.
   - If TN ever drops the header, chat would be written twice rather than lost. So such mail has its
     own reason in `tn:chat-gate-check` (`no-feed-record`), and `tn:verify-chat-coverage` counts and
     prints it. Neither raises an alert.
   - `SubjectChatEmailMatcher` is gone, as no mail reaches it.
2. **A `chat_messages_tn` row must outlive its chat message.** `cleanup:chat-duplicates` runs every two
   hours and deletes a repeat of the message before it, and the cascade took the `chat_messages_tn`
   row as well. The coverage check would then have reported that message missing, and with auto-ingest
   on would have written it again.
   - `chatmsgid` is nullable with `ON DELETE SET NULL`, in `2026_11_19_000001` and its
     `_migration.sql`. The 10 December snapshot shows production does not have the table yet, so the
     migration was edited in place. A dev database that has the old table needs it dropped first.
   - The parity check lists a record whose written message has since been deleted as not comparable
     (`api-row-gone`).
3. **A record with no `to_email` is reported, not noted as decided.** `ChatMessageSyncer::writePlan()`
   noted `tn-no-address` in `DeliberateSkips`, so the coverage check passed over a message nobody got.
   - It is left out of the notes, as `tn-redacted` is, and goes to Sentry once a day with the other
     reported skips. With no note, a re-read window logs it again, which is acceptable for something
     this rare.
   - The coverage check's backfill leaves such a message missing (`no-address`), not decided.
4. **The parity check accepts a post the email path found by subject (3.2).** When the record is a
   `user_message` and the email path's row is `Interested` with a `refmsgid`, the type, the post
   and the subject in front are listed as explained (`post-found-by-subject`). Any other difference
   still fails. Without this, layer 4 failed about once a day and the fourteen clean days would never
   have finished.

Smaller, and made too:

- `ChatEmailDrops` read an empty Loki as no drops, so the drop comparison passed on yesterday, whose
  Loki has no mail entries. It now returns null when the window has no routed entries at all. The rest is
  still compared, but **the run fails**, so on yesterday `--email-side=db` with TN's feed always exits 1:
  read its layers, not its exit code.
- The comment on `read_chat_feed` in `config/freegle.php`, which still said records carry no `to_email`.

### Deployment order on production

The phase table plans two PRs, but phases 1 and 3 are built on one branch, so production takes one
deploy with every flag off, and the phases then become flag changes. Nothing writes a chat message
from the feed until step 6. Everything runs on batch-prod, which also routes inbound mail
(`BATCH_URL`), so the gate and the syncer read the same flags.

1. **Before merging**, on yesterday (one-off container, 5.7), with the four changes above:
   - `tn:chat-parity-check --email-side=db --feed=email` over a few snapshot days. Done for 17, 23
     and 24 November, clean.
   - `tn:chat-gate-check --source=db` over several snapshots: it must match exactly the TN chat
     mail and nothing else.
   - Run the `chat_messages_tn` migration on the clone to time it, and `EXPLAIN` the ingestion and
     parity queries (5.6).
2. **Migrations**, before or with the deploy. Each has a `_migration.sql` beside it for running by
   hand:
   - `2026_11_19_000001_create_chat_messages_tn_table`: a new, empty table, and nothing alters
     `chat_messages`.
   - `2026_11_19_000002_add_tn_api_to_email_tracking_replied_via`: appends `tn_api` to the enum,
     `ALGORITHM=INSTANT`. Must be in before `FREEGLE_TN_INGEST_CHAT_VIA_API` is turned on.
3. **Deploy with every flag at its default.** Behaviour does not change: `tn:sync` does not read the
   chat feed, and neither new scheduled command runs.

   | Flag | Default | Set on production |
   |---|---|---|
   | `FREEGLE_TN_READ_CHAT_FEED` | off | Step 5 |
   | `FREEGLE_TN_INGEST_CHAT_VIA_API` | off | Step 6 |
   | `FREEGLE_TN_INGEST_CHAT_KINDS` | all five kinds | Never: every kind at once (decision 3) |
   | `FREEGLE_TN_VERIFY_CHAT_AUTO_INGEST` | off | After step 6, if misses should be backfilled |
   | `FREEGLE_TN_PARITY_ALLOW_WRITES` | off | Never: yesterday only |

4. **Split the shared accounts**, any time before cutover. Repeat Q4c on a few more snapshots, then
   on production, for each account it lists, run `tn:split-shared-account {userid} {username}
   {tnuserid}` once without and once with `--commit`. On 8 and 9 December three chat replies, on two
   accounts, would have been skipped. One of those accounts holds no TN id, and the sender's is on
   another account, so check that Q4c lists it. Two accounts of one member are not merged (conventions).
5. **Parallel run.** TN's chat mail carries the key from 8 December (5.2) and the code reads the
   endpoint TN built. Check that `FREEGLE_TN_API_KEY` is on batch-prod,
   then turn on **`FREEGLE_TN_READ_CHAT_FEED`**. `tn:sync` then reads and plans each record and writes
   nothing, and `tn:chat-parity-check` runs hourly at :17. Alongside it:
   - Every day, on yesterday, run `tn:chat-parity-check --email-side=db --apply` with
     `FREEGLE_TN_PARITY_ALLOW_WRITES` set, after checking `TUS_UPLOADER` (5.6).
   - Rehearse the cutover and the rollback on yesterday (5.6).
   - Wait for the cutover gate (5.3): fourteen clean days, every extra explained, and rows 4 and 5
     each seen clean.
   - ~~Last, ask Andrew for unredacted results and run the comparison on yesterday with TN's own
     text~~: done 10 December (7.1). Go on to step 6 only if they will stay unredacted.
6. **Cutover.** All kinds at once (decision 3). Turn on
   **`FREEGLE_TN_INGEST_CHAT_VIA_API`**. That flag:
   - lets `tn:sync` write;
   - makes the gate skip routing TN chat mail of those kinds (it is still archived);
   - stops `tn:chat-parity-check`;
   - starts `tn:verify-chat-coverage` hourly at :23, which reports only;
   - makes the `tn:sync (chat)` scheduled-outcome check live.
7. **Soak.** TN keeps emailing. Turn on `FREEGLE_TN_VERIFY_CHAT_AUTO_INGEST` once the misses it
   reports are understood. To roll back, turn `FREEGLE_TN_INGEST_CHAT_VIA_API` off (5.5).
8. **After the soak**, ask TN to stop emailing chat messages that are in the feed. It must go on emailing
   the rest: reports of posts (row 5), its notices (row 9) and its automated messages (row 10).
   Rollback is no longer possible from then on.

---

## 7. What we need from TN (Andrew)

### 7.1 The endpoint, as TN has built it

Andrew's reply of 2 December, to the request this section first made. TN had already built
`GET /fd/api/chat-messages`, with the partner key as `?key=`, `date_min`, `date_max`, `page` and
`per_page`. The response is a list of records:

| TN field | What it is | What we use it for |
|---|---|---|
| `tn_chat_message_id` | TN's id for the message, unique | Idempotency (`chat_messages_tn.tnmessageid`, 3.4), and the correlation key: TN's chat mail carries it as `X-trash-nothing-Message-ID` (5.2) |
| `date` | When TN sent it | The window, and `chat_messages_tn.tndate`. Never the message's own date (3.5) |
| `from_tn_user_id` | The sender's TN id | The sender, by `TnMemberMatch` (3.1) |
| `from_fd_user_id` | Our id for the sender, if TN has it | As above, when no account holds the TN id |
| `from_tn_username` | The sender's TN username | The From name the spam check reads (section 2) |
| `to_fd_user_id` | The Freegle member written to | A check on the recipient the address gives (3.2) |
| `subject` | | Row 3's body prefix, and what tells a report from other mail to the volunteers (3.2) |
| `content` | The text | The message text |
| `photos` | An array of addresses, one a photo, or `null`. They need no login | Listed after the text as links, in place of the email's one link to a page on TN (Q9, decision 10) |
| `fd_message_id` | The Freegle post, as `X-FD-MsgId` today | `refmsgid` on a post reply (row 2). Ignored on a chat reply, as the email path does |
| `to_email` | The address TN mailed (live by 8 December), such as a notify address, `{nameshort}-volunteers@groups.…` or `*-{uid}@users.…` | The kind, the chat, the recipient and the community (3.2) |

What the first request asked for that TN does not have, and how we do without:

| Asked for | Andrew | We use instead |
|---|---|---|
| `kind` | TN keeps none | The address and the subject, as `route()` does (3.2) |
| `fd_chat_id` | TN does not use Freegle chat ids | The chat id in the notify address |
| `fd_group_id` | TN does not track it | The nameshort in the volunteers address |
| `fd_recipient_user_id` | | The uid in the member address, checked against `to_fd_user_id` |
| `reported_fd_user_id`, `reported_fd_msgid` | In the subject, `Reporting member "…" (#id)`; TN could parse it out | Nothing: the email path never reads them, and the subject reaches moderators as today |
| `display_name` | `from_tn_username` may cover it | `from_tn_username` |
| `automated` | Not mentioned | `content` tested against the email path's `Automated response` pattern (section 2, row 1). Q9 found none in two days |
| `tn_notice` kind (row 9) | A notice makes no chat message at TN, so is never in the feed | Nothing: notices stay on email for good (decision 7) |
| `id` equal to `X-Trash-Nothing-Log-Id` | TN does not set or use that header, as far as Andrew can tell, and it is not a correct key | `X-trash-nothing-Message-ID`, added 8 December (5.2) |

#### What the live feed shows (2 December)

Read with the partner key over 14:41-15:40 UTC on 30 November, and over the last quarter hour on
2 December. Subject and content are redacted for now (`[redacted-for-privacy]`).

- **Shape.** `{"messages": [...]}`, nothing else: no total and no next page. A page past the end
  is `{"messages": []}`. 181 records in that hour came as 100 and 81.
- **Order.** Newest first by `date`. Within a second, ids are not in order. The syncer sorts by
  `(date, id)` anyway (3.6).
- **Dates** are UTC, with no zone mark. `date_min` and `date_max` take the same, with or without a
  trailing `Z`. A window of more than a day is a 400, as for the other feeds, so `ReadsTnFeedByDay`
  applies. The feed is near real time: the newest record was 35 seconds old.
- **Limits.** `per_page` above 100 is a 400 (`Parameter per_page must be >= 1 and <= 100.`), and
  so is a missing key. Errors are plain text.
- **Fields.** Every record has all ten fields of 7.1 and no `to_email` yet. `from_fd_user_id`
  is `0` on 2 and `null` on 1 of the 181; the record reads both as none. `fd_message_id` is on
  180 of 181, so TN names the post on chat replies too, as `X-FD-MsgId` does (Q2). `photos` was
  `null` on all.
- **Ids** are integers, unique in the sample (`tn_chat_message_id` around 58,500,000).
- **`GET /fd/api/chat-messages/{id}`** answers a 303 redirect: not built.
- **Volume.** 181 in an hour on a Monday afternoon, and 37 in a quarter hour on a Wednesday
  evening. That is in line with Q7's busiest hour of 218.
- **Through the code.** `ChatMessageSyncer::sync()` in a dry run over the same hour read both pages
  in 1.2 seconds and skipped all 181 as `tn-no-address`, as it should.

#### What the live feed shows (8 December)

Read with the partner key from the dev environment, over the day to 18:45 UTC, and through
`ChatMessageSyncer` in a dry run.

- **`to_email`** is on 2,930 of 2,931 records in the day. `TnChatAddress` reads every one: 1,996
  chat replies, 930 post replies, 3 to volunteers, 1 member message, and the one with no address.
  No report and no `noreply@` reply that day.
- **`to_fd_user_id` agrees with the uid in the address** on all 45 direct mails in an hour.
- **Subject and content are `[redacted-for-privacy]`** on every record, on the list and on the
  single record. The response carries no header about it.
- **`photos` is null** on all of them (but see "The first records seen whole", below).
- **`GET /chat-messages/{id}`** now answers 200 with the same fields as the list.
- **Volume.** 2,931 in the day, against the 2,729 a day the email path handled in Q1. Busiest hours
  about 200, at 17:00 to 20:00 UTC.
- **Stable.** No id twice in the day, and the same hour read twice five seconds apart gave the same
  175 ids with the same dates.
- **Retention.** An hour 60 days back still has 169 records.
- **Through the code.** `ChatMessageSyncer::sync()` read and planned 197 records in an hour in 2.9
  seconds with no error. On the dev database every one drops (no such chat, or no such member), as
  it should with none of production's data.

#### Andrew's answers (8 December)

- **The correlation key**: `X-trash-nothing-Message-ID` on chat emails to Freegle, matching
  `tn_chat_message_id`. Built into the checks (5.2).
- **Redaction is deliberate**, for privacy: Andrew has concerns about making members' messages
  available for testing. The API returns unredacted data for TN's test accounts and for our test
  account's `@users.ilovefreegle.org` address. He offers test subjects if we cannot build cases with
  those accounts.
- **`to_email`** and **`GET /fd/api/chat-messages/{id}`** are live.
- **The id log** is at `https://trashnothing.com/cimg/fd-chat-message-log.csv?timestamp=…`.
- **The reported member** can be parsed from the subject on our side; we do not need it (row 7).
- **`from_tn_username`** stays.

What we found with them, the same evening:

- **The id log has ids only**, one a line, no header and no dates, not in order, and it grows: it
  started at the same id on 8 and 9 December (12,331 ids, then 14,119). Every id in it is in the
  feed. **It left out mail TN sent**: 84 feed records in its range were not in it on 9 December,
  all post replies to Freegle members, 4 to 9 December (0.6%), and 83 of the 86 by then came from a
  member who had already written about the post. Yesterday (snapshot 9 December 04:08) has a chat
  message on the post, in a chat with the recipient, within 15 minutes, for 80 of the 81 sent before
  the snapshot. The one not found is 58592041. Both are explained below.
- **Senders the feed does not name.** On 7 December, 55 of 3,250 records had no `from_fd_user_id`,
  and 21 had no `from_tn_username` either. 20 of those 21 came from two TN members who do have
  Freegle accounts, with no `tnuserid`: TN 9582105 is 43894364 (19 records, one afternoon's
  conversation in chat 21684342) and TN 11085495 is 44065623 (1). The email path delivered 15 of the
  20. Read late, the API path skips all 20 as `tn-sender-unknown`. Explained below.
  On yesterday (7 to 9 December, 04:00 to 04:00): 21 of 6,031 TN chat emails (0.35%) came from an
  account with no `tnuserid`, 3 accounts in all.
- **No unredacted record in a week of feed** (19,882 records, 1 to 8 December): neither test
  account sent any chat in that time. The first came on 9 December (below).
- **TN resets about one connection in seventy** on the chat feed (3 in about 200 requests). The
  /fd/api syncers now count that as a page not read instead of failing the whole `tn:sync`, and
  the error is logged without the key.

#### Andrew's answers (9 December)

- **A sender with no `from_fd_user_id` and no `from_tn_username` has removed their TN account**, and TN
  no longer has either. So the 20 records above were sent before their senders left, and TN cleared the
  fields afterwards. The missing `tnuserid` fits: TN tells us of a removal, and `User::forget()` clears
  it. To confirm, `users.forgotten` should be set on 43894364 and 44065623. **The cutover would not have
  lost them**, as this section first said: `tn:sync` reads a message within seconds, while the account
  is still there. The parity check reads an hour late, so it will go on finding some, and lists them
  as explained. Records with a username and no Freegle id (34 of the 55) are members TN has not
  linked, and are still placed by TN user id.
- **58592041 was never emailed.** It is an automatic "I'm no longer interested in this item", which TN
  sends for a member after a short delay. The member had removed their account by then, so it failed.
  Andrew expects the API to improve this case, but it will not: its sender has no TN id on any account
  here and no Freegle id in the feed, so the API path skips it. Nothing is lost that email delivers.
- **The records missing from the id log are all "post interest change" notices** (the same kind), and
  Andrew has fixed the log. Read at 21:23 UTC on 9 December, 4 of the 1,019 records since 15:00 were
  missing, the last from 18:14, and none of the 314 since 19:00. The older ids are still missing. Once
  a few days bear it out, the log can be a witness for layer 1, over mail from 10 December on.
- **The unredacted text.** Testing until then uses the test accounts. When we are ready to deploy we
  ask for unredacted results, run the comparison against yesterday, and go live. Andrew has not yet
  said yes. It has to cover three things: `photos` as well as the subject and text, the two days of
  messages yesterday still has mail for, and **every message from then on**, since `tn:sync` stops at
  the first one withheld.

So a skipped sender who has left TN no longer goes to Sentry (`TnChatMessage::senderLeftTn()`): there
is nothing to do about one, and it would use up the day's report of one a person can fix.

#### The first records seen whole (9 December)

58627701, from a TN test account to our test account at 19:30:55 UTC, given whole on the list and by id:

| Field | Value |
|---|---|
| `to_email` | Our member's own address, `*-{uid}@users.…` |
| `fd_message_id` | `null` |
| `subject` | `TN test (Stockbridge EH3)` |
| `content` | `test photo TN --> FD` |
| `photos` | `["https://trashnothing.com/img/2026-12-09/PXtCooW-aCSKiM5-azul.1200x785.jpg"]` |

- **Photos are not in `content`.** They are plain strings, one address a photo, with no smaller
  sizes. The address answers with the image and no login. Since the API path kept only `content`, the
  photo would have been lost. It now stores the text, a blank line, then one address a line
  (`TnChatMessage::body()`), and the spam and review checks read the same, as they read the link in
  TN's email. A photo sent with nothing written is just its link.
- **The stored text differs from the email's on purpose** (decision 10). The email ends with one
  `Photos: https://trashnothing.com/pics/…` link, to a page with all the photos, which the feed does not
  give: 61 of the 64 chat mails with a TN photo link on yesterday (9 December), 17 of them with nothing
  else. The other 3 have a link with no label and more text after it, and what they are was not looked at. The parity check
  lists such a message (`photo_links`) when nothing else in the text differs, and fails if anything
  does.
- **TN seems to withhold `photos` with the text.** Of 5,026 records on 8 and 9 December, this is the
  only one with any. At Q9's 1% about 50 should have some. So the text Andrew is asked to serve to
  batch-prod has to come with `photos`.
- **A second with photos, 58629582** (22:24:59 UTC), is a reply in the chat: `to_email` is a notify
  address, `content` is an empty string and `photos` has two addresses. It is stored as the two links,
  one a line, and nothing else. TN keeps a record with nothing written, as it sends a mail for one.
- **58627701 is a row 3 message:** to a member, naming no post. The email path may still have tied it to
  one by its fuzzy subject match, which the API path leaves out (3.2). It would then be an `Interested`
  message there and a `Default` one with the subject in front here. What was stored for 58627701 shows which.

#### What the unredacted feed shows (10 December)

Run on yesterday against the snapshot of 10 December, which ends at 04:06 UTC.

**TN's feed against the email path**, 8 December 04:10 to 10 December 00:00, joined on the header: 5,392
emails.

| Result | Emails |
|---|---|
| Agree | 5,378 |
| No feed record | 7 |
| Sender skipped by the TN id rule, or has left TN since | 5 |
| No `to_email` on the record | 1 |
| Post found by subject on the email path only | 1 |

- **No record is withheld**, in this window or back to 1 December.
- **The header is exact.** Every one of the 5,452 emails carrying it, to 10 December 04:00, has a
  record. All 7 without it have none.
- **TN's feed leaves out reports of posts.** The 5 report emails have subjects starting "Reporting
  post", "spam" or "illegal". All 11 reports in the feed, 1 to 7 December, are "Reporting member". This
  probably explains the missing reports of 2 December.
- **It leaves out TN's automated messages** (row 10): the other 2 emails.
- **`to_email` is missing where the recipient's account has been merged.** All 17 records without one
  since 1 December are to one member, whose account was merged on 8 December at 07:27. Most were sent
  before that and lost it afterwards. 58609144 was sent five hours after, and TN's email of it was
  delivered. Those records have no `to_fd_user_id` or `fd_message_id` either.
- **Photos match.** 58 messages have photos in both. All 78 photo links open without a login.
- **`content` is the text of TN's email**, collection times included.
- **The feed keeps up with the sync.** Over 40 minutes, 83 new records each appeared within 5.3 seconds
  of their `date`, inside the sync's 10 second overlap, and none changed afterwards.

**The other checks:**

- **The gate** matched no mail that is not chat.
- **`--apply`**, 9 December 14:00 to 18:00: all 680 records written. Of the 625 emails, the only
  differences were 2 reports and the post found by subject.
- **Cutover rehearsal**, on the 1,968 records newer than the snapshot: 1,575 written at 176 ms each, oldest
  first. Of the 392 not written, 389 are for chats or members newer than the snapshot. The other 3 are
  from TN members no account here belongs to, to be looked at on a later snapshot.
- **Rollback:** the same records read with the flag off wrote nothing. Read again with the flag on, they
  wrote one more. That may be because the rehearsal's new chats took ids production has since given to
  other chats, but it was not traced.

Not run: the archive side, which needs batch-prod.

#### Replies to Andrew's questions

- **The log id header**. `X-Trash-Nothing-Log-Id` is not a correct key, so the question is still
  open: what TN will add to its chat emails to match each to its API record. Preferred: a header
  carrying `tn_chat_message_id` on every chat email, from now until TN stops emailing them. Until
  it is agreed, we match on the subject for testing (5.2).
- **The address the message was sent to**. Yes, please. The envelope recipient exactly as
  TN mails it today; we parse it as our email path does (3.2).
- **Kinds**. Agreed: we work them out from the address and the subject.
- **TN notices**. Agreed: they stay on email. Please keep emailing them after chat messages
  stop coming by email.
- **Reported member and post**. No need to parse them: our email path does not use them, and
  the subject goes to moderators as it does today.
- **`from_tn_username`**. Keep it: our spam check reads the sender's name. Confirm it is the
  same name TN puts in the From of the email.
- **`GET /fd/api/chat-messages/{id}`**. Yes, please.
- **A log of chat message ids**. Yes, with the date beside each id so we can take a window. It
  is useful once TN's mail carries the id; until then it cannot be joined to anything.

#### Still to ask

- ~~**`to_email`**~~: added by 8 December.
- **Mail the feed leaves out** (10 December, above): will TN go on emailing reports of posts and its
  automated messages for good? We need both to keep coming after chat messages stop.
- **`to_email` after a merge**: can it stay as TN mailed it when the recipient's Freegle account has been
  merged (58609144)?
- **The text for the production sync**: unredacted on 10 December. Confirm it stays so. The rest of
  this item is why it matters ("Andrew's answers (9 December)", above).
  Testing does not need it: pairing is by header, and the parity check takes a withheld
  record's text from its email. **The cutover does**: a record without its text has nothing to write,
  and the API path would replace the email TN sends today, which carries that text. So TN has to serve
  it to `tn:sync` on batch-prod for good, with `photos`. Without that, chat stays on email.
- ~~**The id log leaves out mail TN sent**~~: fixed 9 December (above).
- ~~**Why `from_fd_user_id` and `from_tn_username` are empty**~~, and whether 58592041 was emailed:
  answered 9 December (above).
- ~~**Dates in the id log**~~: not needed. Each id's date is in the feed.
- **Test traffic.** Messages to a member, a reply in the chat, and photos with and without text have
  come (9 December, above). Still wanted, from a TN test account to our test account: a reply to a
  post, a long one, one to the volunteers and a report.
- ~~**A sample covering each kind of address**~~: seen in real traffic, 1 to 10 December.
- ~~**Is `content` the text part of the email TN sends today?**~~ Yes, "Possible collection times:"
  included (10 December, above). Photo links are not in it: they are in `photos`, and we put them back.
- **`date` must not change after the fact.** `/posts/all` filters on a `date` that moves when a post
  is edited or reposted, which pushed real posts out of every window (posts plan, section Q).
- **The same set of messages TN emails us today, no more and no fewer**, and one record per email.
  Nothing between two TN members (conventions: those stay on TN). Q8 found no member message sent to
  several communities' volunteers.
- **Replies TN sent to `noreply@`** (row 8): are they in the feed? With `to_email` naming
  `noreply@`, the API path drops them as the email path does.
- ~~**What `photos` holds**~~: one address a photo, which needs no login (9 December, above).
- The same record on every read of a window. Seen on 8 December for one hour read twice; TN to
  confirm it holds.
- ~~How far back the feed goes~~: at least 60 days, seen on 8 December.
- Whether TN members can edit or delete a chat message after sending, and if so what the feed shows.
  The email path never learns of either; the API path will do the same unless we decide otherwise.
- The existing kick to start `tn:sync` straight away when a chat message is sent, if TN would like
  lower latency than the ten-second schedule.
- Same rate limit as the other feeds (2 requests a second per key), shared across the four.

### 7.2 For testing and the switch

- ~~**Something on TN's chat mail that matches each email to its API record**~~: added 8 December,
  `X-trash-nothing-Message-ID` (5.2). The parallel run's fourteen days count from mail carrying it.
- **The chat message id log** (7.1): delivered 8 December, and fixed on 9 December to list every kind
  of chat mail. Layer 1 of the parity job (5.3) can use it as a witness, for mail from 10 December on.
- **Not needed: the secret on chat mail.** Q2 found it on none of the 5,441 replies, and the gate
  does without it (4.3). The TN user id header is on all but two replies, which is enough for
  measuring.
- **Keep emailing chat messages** through the parallel run and the soak after cutover, until we say
  stop. Rollback (5.5) depends on it. TN's notices to volunteers keep coming by email after that.
- **Test accounts.** Two TN test members joined to a Freegle test community, so each row of section 1
  can be driven end to end and seen arrive both by email and in the feed: reply to a test post, reply
  in the chat, write to the volunteers, report a member, send a photo (it arrives as a link, Q9),
  and trigger an automated response if TN still sends them.
  Say whether TN has a staging environment that can point at a Freegle dev server; if not, this
  happens on production with test accounts.
- What TN does today when Freegle drops a message (the chat no longer exists, the member is not in
  it). The email path drops silently, so TN probably does nothing; with an API there is no bounce
  either. Whether TN wants to hear about refusals can wait for the outbound work.
- The feed carries private conversations, as the email does. Confirm nothing about the agreement
  between us needs to change for an API carrying the same data.

---

## 8. Decisions needed

1. **Decided 9 December: a sender the TN id puts on another account, or on none, is skipped and
   reported (3.1).** Both reasons go to Sentry once a day (`ChatMessageSyncer::reportOncePerDay`),
   except for a sender who has left TN, where there is nothing to fix.
   The alternative for an unknown sender, provisioning a new user as the posts path does, would
   split a member known only by address from their chats. Q4 and Q4b show how little is at stake:
   - 5,436 of 5,458 messages in two days need no decision;
   - 8, about 4 a day, would be skipped: their TN id is held by no account, and they arrive today on
     an account holding another TN member's id;
   - 1 would be filed on the account holding its TN id instead of the shared one.

   The skips come from a handful of shared accounts: 4 on the second snapshot Q4c ran on. So split
   those before cutover (`tn:split-shared-account`, from Q4c's list). After cutover each skip is
   reported, so a person can split any new one the same way. First replies the email path filed on
   the wrong account need nothing: the API path files them on the right one.
2. **Done: a separate cutover flag (4.3).** `FREEGLE_TN_INGEST_CHAT_VIA_API`, apart from
   `FREEGLE_TN_INGEST_POSTS_VIA_API`.
3. **Decided 9 December: every kind switches at once (4.3).** `FREEGLE_TN_INGEST_CHAT_KINDS` stays,
   already built, at its default of all five kinds, and is not set on production. This covers what the
   feed carries: mail with no `X-trash-nothing-Message-ID` stays on email whatever its kind (section 6,
   change 1).
4. **Decided 9 December: automated responses do exactly what the email path does (row 6).** It
   drops most of them:
   always on row 2, and on row 1 when the chat had a message in the last 5 hours. Only an older
   row 1 chat keeps one, with TN's note stripped. Q2 and Q9 found none in two days, so this may
   never arise. The API path does the same, by the same text patterns, with one gap it cannot close:
   the email path also drops any reply in a chat carrying an `Auto-Submitted` header, and the feed
   carries no headers. Whether TN ever sets that header on chat mail is to be measured on yesterday.
5. **Decided 9 December: no check the email path lacks** (post more than 42 days old, closed
   community, post with an outcome). The API path does what direct mail does, exactly, and adds
   nothing.
6. **Resolved: the review flags set on arrival.** `ChatProcessService` used to clear them; Edward
   fixed that on 12 November (c5f270ece5), and Q6 confirms it (end of section 2).
7. **Resolved: TN's own notices to volunteers (row 9) stay on email.** A notice makes no chat
   message at TN, so the feed never carries one (Andrew, 2 December). The gate already leaves them
   to email. TN must keep sending them by email after chat messages stop (7.2). The same goes for reports of
   posts (row 5) and TN's automated messages (row 10), found on 10 December.
8. **Resolved: the correlation key (5.2).** TN's chat mail carries `X-trash-nothing-Message-ID`,
   equal to `tn_chat_message_id`, from 8 December. The checks join on it. The parallel run's fourteen days start from mail that carries it.
9. **Decided 9 December: kind and target from the address TN mailed (3.2).** TN will not add a
   kind. It sends our ids for the sender, the recipient and the post, but has no chat or community
   id, so those come from the address. Parse `to_email` with the
   email path's own patterns, rather than ask TN to keep kinds and Freegle ids it does not have. It
   matches the email path by construction. The address never decides who the sender is, so the TN
   user id rule (3.1) is untouched.
10. **Decided 9 December: photos are listed as their own links after the text (7.1).** Each opens the
   photo itself. The email's link to a page on TN with all of them goes, which is an accepted
   difference between the two paths.

## 9. Found along the way, outside this work

Each of these turned up while measuring, affects more than TN chat, and needs its own decision:

- **Raw chat mail lasts two days** (section 1, Results so far). `purgeStrandedMessages` does not
  count `chat_messages_byemail` as a reference, so moderators lose "View original email" in chat
  review after two days, for all email chat.
- **TN's own account on Freegle holds a TN user id** (Q12, Q12b). It is the account TN's notices to
  volunteers come from, named for Trash Nothing, and that is as it should be. Confirm with Andrew
  that the id is TN's own system id. If it is a member's, that member's partner calls and API posts
  would resolve to this account.
