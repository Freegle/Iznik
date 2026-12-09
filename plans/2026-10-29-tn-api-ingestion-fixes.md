# TrashNothing API post ingestion: fixes before it goes live

Status (2026-12-09): all seven items went into #1976 (merged 2026-11-03), whose description is the
item-by-item record. The issue copy of this plan, #1949, was combined into it, and the switch-on
checklist, #1975, was closed the same day. The switch-on checklist #1975 closed on
2026-11-03. The repository default is still off (`iznik-batch/.env.example:169`).

- Done: items 1, 3, 6 and 7.
- Changed by decision, with two leftovers (see Open): item 2 (a closed existing chat was built, then reversed on 2026-11-08,
  #2004) and item 4 (a TN replier is a member, and no report path to TN is built).
- Open: item 2 (the email path still applies the reversed rule, and the developer page still describes
  the closed chat) and item 5 (one end-to-end check is not recorded).
- The parent plan's last step, #1947 (drop the membership columns the new ones replace), is still open.

Follow-up to [2026-10-21-membership-implicit-and-origin.md](2026-10-21-membership-implicit-and-origin.md).
Its own PR, started once that work is done: every phase shipped, including the PR that moves the
reads onto `implicit` / `added_origin` and drops the obsolete columns. TN API ingestion stays
off until this plan has shipped (row 6 of that plan's production sequence).

After that plan, a TN poster who didn't opt in to a group has an implicit membership of it
(`implicit = 1`, `added_origin = 'tn_unaddressed'`). Contact and post ownership are worked out
per group from that membership, and moderators cannot contact any implicit member. What is left
is the TN-only behaviour.

The decisions are in that plan's Phase 0. Line numbers in the asks below date from 2026-10-21 to
2026-10-29 and have moved. The lines under "In place" and "Left" were checked on 2026-12-09 against
master (1b8abd8e32).

---

## 1 - TN user ID used as a Freegle user ID ([#1697](https://github.com/Freegle/Iznik/pull/1697))

- [x] Rewrite #1697 against master once the parent plan's PRs are merged, then get it merged.
  Ingestion read TN's `user_id` as a Freegle user id, both to look up the poster and to create
  one. #1697 as it stands looks posters up by `users.tnuserid`, creates new ones from TN's users
  endpoint as `<username>@user.trashnothing.com`, and stops the TN sync merging accounts with
  different TN ids. The parent plan's branch already contains its fix commit `1c7ac72deb`, so
  much of it will be obsolete; keep only what master still lacks.
  - In place: #1697, a draft by the partner's developer, was closed unmerged on 2026-11-03 as
    superseded. Its work was redone in #1976 and in #1994 (merged 2026-11-13).
  - Poster lookup: `iznik-batch/app/Services/TrashNothing/Ingestion/GroupPostIngestionService.php:311-318`
    calls `TnUserProvisioner::resolveOrCreate()` (same folder, `TnUserProvisioner.php:180`, lookup by
    `users.tnuserid` at `:281`). An unknown poster is created from TN's users endpoint.
  - Two accounts with different TN ids are never merged. `iznik-batch/app/Models/User.php:1487-1501`
    refuses the merge, and `iznik-batch/app/Console/Commands/TrashNothing/TNSyncCommand.php:572`
    (`flagDuplicateTNUsers()`) only flags a shared username.
- [x] #1697's TODO, repairing users and posts hit by the bug: Q14, Q14b and Q14c (the SQL is in the
  description of #1975) found none on production on 2026-10-29 (every API post has a linked poster,
  and no `fromuser` is another account's `tnuserid`). Re-run them just before ingestion goes back on,
  and record the result on #1697.
  - In place: no repair was needed. The queries were re-run on production, read only, on 2026-11-02
    (recorded on #1697) and on 2026-11-03 before the switch-on (recorded on #1975), with the same
    answer: all 208 API posts from 2026-09-25 and 2026-09-26 have a linked poster, and Q14b and Q14c
    return no rows. What is left from the bug is old log rows and a "TN User" name on 151 posts from
    2026-09-25, which nobody sees (closing comment on #1697).

## 2 - A TN member who leaves a group can no longer be contacted by its moderators

- [x] Today a moderator can open a chat to anyone, member or not
  ([chatroom.go:402](../iznik-server-go/chat/chatroom.go#L402) checks only that the moderator moderates the group).
  Add: a moderator-started chat to a TN account needs an Approved, non-implicit membership.
  The same applies to standard messages and mail.
  - In place: `modmessaging.MayContact` (`iznik-server-go/modmessaging/modmessaging.go:76`) decides per
    community, from a membership the member chose: Approved, not implicit, not rippled (`:82`). It
    refuses a new chat (`iznik-server-go/chat/chatroom.go:417`), Mail and standard messages
    (`iznik-server-go/membership/membership.go:213`) and a reply about a post
    (`iznik-server-go/message/message.go:3914`). The batch asks again when it sends
    (`iznik-batch/app/Console/Commands/Queue/ProcessBackgroundTasksCommand.php:738` and `:891-895`,
    through `User::modsMayContact`, `iznik-batch/app/Models/User.php:1049`). Support and Admin are not
    bound by it. Tests: `iznik-server-go/test/modmessaging_test.go:83`, `:419`, `:471` and `:513`.
- [x] An **existing** chat room closes to the group's moderators once the member leaves (decided
  2026-10-29), so an old chat can't get round the rule. Today that room is returned before any
  check runs.
  - Changed by decision: built in #1976, then reversed on 2026-11-08 (#2004). A moderator can always
    reply in a chat a member opened, which the moderator guide now says
    (`docs/moderators/managing-members.md:286-290`). The room is returned before any check
    (`iznik-server-go/chat/chatroom.go:405-412`) and the write is not refused
    (`iznik-server-go/chat/chatmessage.go:746-749`). Test: `iznik-server-go/test/modmessaging_test.go:447`.
    A new chat to such a member is still refused, as in the ask above.
  - [ ] Left: the email path still applies the old rule.
    `iznik-batch/app/Services/Mail/Incoming/IncomingMailService.php:1986` drops a moderator's emailed
    reply to a chat whose TN member has no chosen membership (`chatIsClosedToModerator()`, `:2029`), and
    `iznik-batch/tests/Unit/Services/Mail/Incoming/IncomingMailServiceTest.php:1915-1970` pins that.
    #2004 did not change it, and its docblock (`:2026-2027`) still says the Go API refuses the same
    write.
  - [ ] Left: `docs/developers/reference/trashnothing.md:742-752` still says a chat closes when the
    member leaves, and that the chat payload carries `modsclosed`.

## 3 - A signature on every moderator message to a TN member

- [x] TN shows the message as coming from the Freegle user, and our "{Group} Volunteers" sender
  name ([ChatNotification.php:165-188](../iznik-batch/app/Mail/Chat/ChatNotification.php#L165)) is
  lost, so the member can't tell a moderator's message from another member's. Append a sign-off to
  the body for TN recipients (`User::isTN()`, plus a `tnuserid` check) on: User2Mod chat
  notifications, standard messages
  ([ProcessBackgroundTasksCommand.php](../iznik-batch/app/Console/Commands/Queue/ProcessBackgroundTasksCommand.php)),
  and moderator replies about a post. No existing signature mechanism was found, so this is new.
  - In place: `iznik-batch/app/Support/TrashNothingSignOff.php` adds "From the volunteers who run
    {group}". A chat notification signs only the new message
    (`iznik-batch/app/Mail/Chat/ChatNotification.php:819-823`). A standard message and a reply about
    a post are signed in `iznik-batch/app/Mail/Message/ModStdMessageMail.php:65-72`, sent from
    `ProcessBackgroundTasksCommand.php:794` and `:943`. The recipient test is
    `User::isTrashNothingAccount()` (`iznik-batch/app/Models/User.php:1031`). Tests:
    `iznik-batch/tests/Unit/Mail/ChatNotificationTest.php` and
    `iznik-batch/tests/Unit/Mail/Message/ModStdMessageMailSignOffTest.php`.

## 4 - A reply never makes a TN placement ordinary

Changed by decision on 2026-11-03 (`.claude/rules/conventions.md:117-136`). TN joins its members to a
community before they can reply to its posts, so a TN replier already has a membership, and a TN
account replying on Freegle itself is joined like anyone. Moderators deal with a TN replier through
that membership (ban, chat review). No report path to TN will be built, so nothing is needed from the
partner's developer. What stays from the original ask is that a reply never makes a placement ordinary.

- [x] A reply must not make an implicit membership ordinary.
  - Skip TN users in `clearForReplies` and `clearForWriteBacks`. In place:
    `iznik-batch/app/Services/Ripple/RippleEngagementService.php:252-264` (`notByTrashNothing()`),
    used at `:269` and `:301`.
  - Check every path a TN user's reply can come in by. In place: the Go join-to-reply joins a TN
    replier like anyone, and joins nobody who already has a membership of one of the post's
    communities (`iznik-server-go/chat/chatmessage.go:1098-1117` and `:1151`). A `replied` join
    through `PUT /memberships` leaves a TN member's existing membership as it is
    (`iznik-server-go/membership/membership.go:1444-1454`).
  - Tests: `iznik-server-go/test/chatmessage_reply_joins_test.go:249`, and
    `iznik-batch/tests/Feature/Ripple/ClearEngagedMembershipsCommandTest.php:170` and `:218`.
- [x] ~~Moderators report a TN replier through TN's report API: ping the partner's developer, add a TN
  API client method, a Go endpoint or task, and a "Report to TrashNothing" action in ModTools.~~
  Dropped by the decision above. None of it was built.

## 5 - Ensure the mixed-poster rule is gone

The rule let moderators of **any** group contact a TN user as long as one of their posts had
consented to some group. The parent plan's Phase 5 removes it, along with
`UserIsUnaddressedOnly`. Before ingestion goes live:

- [x] Grep for anything that still decides contact from a person's posts or other memberships.
  - In place: `UserIsUnaddressedOnly` and `UsersUnaddressedOnly` no longer exist. Contact is decided
    from the membership of the community in question: `iznik-server-go/modmessaging/modmessaging.go:62-93`
    and, for a note between two members, `:99-115`. The batch has the same rule
    (`iznik-batch/app/Models/User.php:1049`). The post's own flag is read only to treat an unaddressed
    post (`modmessaging.go:36`).
- [ ] An end-to-end check with a TN poster who consented to group A and was cross-posted to group
  B: A's moderators can chat, send standard messages and mail, and edit and get reports on the
  post; B's can do none of these, and B's ModTools member list hides the buttons.
  - Half done: the mixed poster (chose A, placed on B) is pinned in Go tests, in
    `iznik-server-go/test/modmessaging_test.go`: who can be contacted at `:83-134`, a new chat at
    `:419`, mail at `:471`, a reply about a post at `:513`, no Edit or Blank Reply on an unaddressed post
    at `:370`, and the members list at `:557`. ModTools hides the buttons in
    `iznik-nuxt3/tests/unit/components/modtools/ModMember.spec.js:1007` and
    `ModMemberButtons.spec.js:699` (same folder).
  - Left: one run that follows a poster from ingestion to both communities' ModTools. None is recorded.

## 6 - A banned poster can't post to the group

Decided 2026-10-29: an FD member banned from a group can't post to it, and neither can a TN one.

- [x] Ingestion skips a group the poster is banned from (`users_banned`), for the post as well as
  the membership. Today it skips only the membership
  ([GroupPostIngestionService.php:492](../iznik-batch/app/Services/TrashNothing/Ingestion/GroupPostIngestionService.php#L492))
  and still places the post, which the group's moderators then own (the parent plan's Phase 5
  rule). Skip with a reason, as for an unknown user. If every group is skipped, the post is not
  ingested at all.
  - In place: `iznik-batch/app/Services/TrashNothing/Ingestion/GroupPostIngestionService.php:341-355`
    checks `users_banned` before anything is written and skips with `REASON_BANNED` (`:106`), so there
    is no message and no membership. `:583-587` keeps the membership from being put back. Each post
    goes to one community (`PostSyncer::placement()`), so a poster banned from it loses the post:
    sending it to a neighbour would get round the ban (decided 2026-11-02, recorded on #1975).
    `tn:verify-email-coverage` counts this skip as on purpose
    (`iznik-batch/app/Services/TrashNothing/Ingestion/DeliberateSkips.php:43-46`).
- [x] A test: a poster banned from one of two groups gets the post on the other group only.
  - In place: `iznik-batch/tests/Unit/Services/TrashNothing/GroupPostIngestionServiceTest.php:2045`,
    and `:2025` for the single community.

## 7 - Side effects of TN memberships

- [x] Banning a TN implicit member deletes the row, so their posts on the group pass to its
  moderators (the parent plan's Phase 5 rule). Check that the ban also takes the posts down.
  - In place: `WithdrawPostsOnBan` (`iznik-server-go/message/withdraw_on_ban.go:25`) withdraws the
    member's open OFFER and WANTED posts whose home is the community, for every member and not only
    TN ones. Both ban paths call it: `iznik-server-go/membership/membership.go:335` (the `Ban` action)
    and `:1790` (`DELETE /memberships` with a ban). Tests:
    `iznik-server-go/test/membership_test.go:5082` and `:5144`.
- [x] TN re-subscribes its members by mail (see [modtools.md](../.claude/rules/modtools.md)). Check that
  doesn't turn an implicit membership into an ordinary one.
  - In place: `iznik-batch/app/Services/Mail/Incoming/IncomingMailService.php:1264-1275` leaves an
    existing membership exactly as it is. Test:
    `iznik-batch/tests/Unit/Services/Mail/Incoming/IncomingMailServiceTest.php:279`.

---

## Throughout

- **Deploy order.** Go API, then batch, then frontend, as in the parent plan.
- **Tests.** For every change, a test with a TN implicit member, a TN member with an ordinary
  membership, and a TN member who has left the group. Run the Go, Laravel, Vitest and Playwright
  suites through the status container.
- **Docs, in the same PR as each change:** [trashnothing.md](../docs/developers/reference/trashnothing.md)
  and the moderator docs on contacting members. `scripts/check-docs-freshness.mjs` enforces this.
