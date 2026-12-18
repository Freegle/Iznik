# Candidate: help an offerer with many replies choose, and tell the others

Status: draft
Last reviewed: 2026-12-09

## Goal

On an Offer with four or more replies, the offerer sees a plain summary of each replier and can send
one holding message to the repliers they have not answered. When a promise has sat for some days
with no collection, the offerer is asked whether to offer the item to the next replier. Every fact
shown is one the site already holds, and no model reads a chat. It runs as an experiment decided on
the server (each offerer is placed in a group that sees the change, or in a group that does not),
so it can be switched on and off without an app release. It is for offerers who are buried in
replies, and for the repliers who today hear nothing.

## Why it qualifies

- Token-heavy because: it crosses the Go chat and message code, the batch (reminder mail and the
  experiment's metric source) and the post views, and each layer needs tests and a docs page. That
  is several weeks of coding, though the diff is mostly small.
- Unattended because: once Edward approves the two texts and answers the questions below, nothing in
  the build needs production or an outside party. Acceptance is checked in the build with test data.
  The effect on members is read after deploy and is not part of the build.
- Worth it because: on busy posts most repliers hear nothing, and the offerer read the message in
  nearly every such case, so one tap lets more repliers hear back. This is the weakest test. The
  plan's own data says the post is taken about 92% of the time anyway, so the gain for members is
  courtesy, not a better outcome. The plan calls the effect of a summary "untested", and a holding
  message would raise a reply count by itself, so the metric needs care (see the open questions).

## What exists today

Evidence is from `plans/active/2026-09-05-chat-ai-intervention-candidates.md` (a restore of chats
from March to July 2026; aggregate counts only). Sections are named, not numbered by line.

- Section B, the table of posts by number of replies. The rows for 4 or more replies sum to 13,803
  posts (9,310 + 2,952 + 1,255 + 260 + 26). Plan item B1 says 13,400 posts in five months. The two
  are different counts (the table covers the March to July restore) and are not reconciled here. This
  file uses the plan's 13,400.
- Same table: the offerer answered 59.2% of repliers on 4 to 6 reply posts, 45.6% on 7 to 10, 34.4%
  on 11 to 20 and 11.3% on 41 or more. 1,541 posts have 11 or more replies (the rows for 11 to 20,
  21 to 40 and 41 or more: 1,255 + 260 + 26). The paragraph after the table says 70% of repliers on
  those posts hear nothing, and that 857 such posts left 9,992 repliers unanswered.
- Same paragraph and section I.1: of 56,164 silent chats the offerer had read the message in 84.3%,
  and in 98% on busy posts. Silence is a choice made after reading, not an unread inbox. The same
  paragraph says the post is taken about 92% of the time regardless.
- Section E: median 21 hours from promise to collection, 83% within three days. Median 36 hours to
  renege, 70% within three days. A promise still open at day 3 is a real signal. After a renege, a
  sibling was later promised 54% of the time (2,868 posts). Of about 1,068 reneged chats a month, about 94% get no
  proactive handling.
- Section H: governance owed before anything that reads chat text ships. Its delivery rail bullet
  says the `chat_prompts` rail has never sent in production. That is out of date:
  `docs/developers/reference/chat-prompts.md` shows `confirm_reply` (#2092) uses it. Whether it has
  live rows is unknown.

Code:

- `iznik-server-go/chat/chatprompt.go` - Freegle's tappable question in a chat, stored in
  `chat_prompts`; `applyPromptAnswer` (line 411) patches a post only for delivery and deadline.
  Prompt kinds are in `iznik-server-go/utils/utils.go` (lines 168-176). There is no kind for choosing
  among replies or for a holding message.
- `iznik-server-go/chat/replyconfirm.go` - the question to a replier about a damaged or bulky offer.
  It holds the reply and sends nothing to other repliers.
- `iznik-server-go/user/userInfo.go` (lines 34-36 and 44) - per member counts `Taken`, `Reneged`,
  `Collected` and `Replytime` (read from `users_replytime`, line 180). This is the source for record
  of collecting and for how fast a member replies.
- Distance and the replier's own chosen time: no distance field found in `chatroom.go`. Collection
  times exist as structured data only for bulk offers (`iznik-server-go/message/bulkItem.go`,
  `LoadBulkSlots`, line 816). Ordinary replies state a time in free text, so a rules-only summary
  cannot show it. Plan item A1 (structured time chips at reply time) is not built.
- `iznik-batch/app/Console/Commands/Queue/ProcessBackgroundTasksCommand.php` (notice constant at
  line 74, `handleMessagePromised` from line 1148, insert at lines 1191-1200) - built by #1943: when
  an Offer is promised, each other replier gets one chat message written as the giver, with the line
  "This is an automated message." It sends automatically. No tap-to-send route exists.
- `iznik-batch/app/Console/Commands/Chat/ChaseupExpectedCommand.php` and
  `iznik-batch/app/Services/ChatChaseupExpectedService.php` - a "waiting for reply" email to a member
  who owes a reply, once per message, after 5 days. It does not summarise or offer the next replier.
- `iznik-batch/app/Console/Commands/Chat/SendTrystRemindersCommand.php` - reminders for arranged
  handovers only. Not for an open promise.
- `iznik-batch/app/Console/Commands/Message/InterestedChaseUpCommand.php` - a reminder mail to a
  member who marked interest and did not reply. An example of a mail the batch already sends.
- `iznik-server-go/ux/serverarm.go` and `iznik-batch/app/Services/Ux/Sources/InterestedReplySource.php`
  - a server-decided arm and a source that counts exposures from the database. The pattern to reuse.
- `docs/developers/reference/ux-experiments.md` - how an experiment runs: one PR, one switch, one
  row; at most five at once and one per funnel. Server experiments are in the section "Experiments
  in mail, push and the server".
- `docs/developers/reference/first-reply.md` (line 23) - the Freegle chat (lever 3) is switched OFF,
  hard `false` in `config/freegle.php`. The page does not say why. Unknown.

Merged work that overlaps:

- #1943 "Tell other repliers when an Offer is promised": the "tell the others" half for a promise
  that has happened. It does not cover an offer that is still open, or a promise that stalls.
- #2015 "confirm-reply-post: ask before passing on a reply, judged per poster": the pattern for an
  experiment counted per poster, once, on the first eligible post.
- #2092 "Ask every replier about an offer that looks damaged or too big to carry": adopted on
  2026-11-24 and the switch removed. It shows the server-arm lifecycle end to end.

## Decisions settled

- **The experiment is decided on the server and counted once per offerer, on their first exposure.**
  `.claude/rules/conventions.md` ("An experiment counts a member once, on their first exposure"): do
  not count every exposure, or the latest. #2015 counted per poster for the same reason.
- **No experiment switch in the app build.** `.claude/rules/conventions.md` ("No experiment code in
  the app build"): an app release takes days to weeks. The arm is chosen by the Go API or the batch,
  and the app only draws what the server returns. Server-decided behaviour reaching app members is
  allowed; the rule is about where the switch lives.
- **The summary shows only facts that are stored.** Distance, record of collecting (`userInfo.go`)
  and how soon the member replies. It does not parse free text for times. A builder's choice: it
  changes nothing for members beyond leaving a line out, and a parsed time would be a guess shown
  as a fact.
- **A UI PR carries screenshots.** Standing rule.

## Open questions for Edward

- Rules only: no model reads chat text? Recommended: yes, because the data protection sign-off in
  the plan's section H has not been given, and every fact shown is already visible to the offerer.
  This drops the plan's other proposals that need a model.
- Does a summary built by rules need the data protection assessment and member explanation that
  section H asks for? Recommended: write a short member explanation of what the panel shows and
  where each fact comes from, and do no assessment, because no model reads a chat.
- Who sends the holding message, and in whose name? Recommended: the offerer taps, and the message
  goes in the offerer's name with the automated line, because #1943 already writes as the giver. The
  tap route is new work. Freegle as a third person in the chat is not recommended: the plan says how
  that renders is unresolved.
- Who gets the holding message? Recommended: only repliers the offerer has not answered and not
  promised, and the text says they may still be chosen. The text is approved once. This is hard to
  undo once sent.
- What does the holding message say? Recommended: Edward approves one text, once, in plain words,
  for example "Thank you for replying. I have had several replies. I will be in touch if it works
  out." The text is a draft for him to change.
- Nudge the offerer after 3 days with no collection? Recommended: 3 days, because 83% of collections
  and 70% of reneges happen within 3 days (plan section E). The nudge goes by the offerer's reminder
  email, linking to the post, because that is the channel the plan says has sent before. The number
  is also a parameter of the experiment.
- What counts as a reply for the metric (share of repliers who got a reply within 7 days)?
  Recommended: a chat message the offerer typed, excluding the holding message and the #1943 notice,
  because otherwise the gain is built in. Guardrail: posts taken must not fall.
- Show the panel from 4 replies, and how long does the run last? Recommended: 4 replies (plan item
  B1 and the section B table), and the run length the power check allows on the day. The Replying
  funnel may not be free, and about 2,900 posts a month may not give enough power in the time allowed.
- Was the first-reply Freegle chat (lever 3) switched off because members objected to automated
  messages in their chats? Recommended: say if you know. The holding message uses the offerer's own
  name and carries the automated line, which differs from lever 3. This is a risk, not a gate.
- Should "when they can collect" appear at all? Recommended: no, until structured time chips exist at
  reply time (plan item A1), because ordinary replies hold the time only as free text. Say so in the
  member explanation. Building A1 here would double the work.

## External prerequisites

- [ ] Edward's answers to the ten questions above.
- [ ] Approved wording for the holding message and the member explanation.
- [ ] A free experiment slot on the Replying funnel at start time. `ux-experiments.md` allows one
  experiment per funnel and five at once. Check the SysAdmin UX tab on the day.
- [x] Evidence: `plans/active/2026-09-05-chat-ai-intervention-candidates.md` is in the repository.
  The restore it was built from is gone, so a new count needs a new measurement on live.

## Tasks

Three PRs. Unattended once Edward approves the two texts.

| # | Task | Depends on | Parallel track | Touches |
|---|------|-----------|----------------|---------|
| 1 | Summary of replies on a post with four or more, from stored facts; server arm and exposure row per offerer; metric source with the guardrail | - | A | iznik-server-go, iznik-batch |
| 2 | Offerer panel and one-tap holding message; docs page with `covers:` | 1, answers to the questions on the holding message | A | iznik-nuxt3, iznik-server-go |
| 3 | Promise nudge after three days: reminder mail offering the next replier | 1, answer on the nudge | B | iznik-batch |

## Acceptance

- On a post with four or more replies, an offerer in the arm sees one line per replier with only
  stored facts, and an offerer in the other group sees nothing new.
- One tap sends the holding message to every replier the offerer has not answered or promised, once.
  A replier sees it once, in the chat with the offerer, with the automated line. An offerer who has
  tapped it sees no second prompt for the same post.
- A promise with no collection after three days produces one nudge, and none after a collection, a
  renege or an arranged date in the future.
- Each offerer is counted once, on their first exposure. The metric does not count the holding
  message or the #1943 notice as a reply, and posts taken do not fall in the arm.
- The experiment page and the member explanation say what is shown and where each fact comes from.

## Review burden

- PRs: 3.
- Each UI PR carries: screenshots of the panel and of the holding message as a replier sees it.
- Each migration PR carries: raw production SQL in the description. No migration is expected, since
  experiments need none (`ux-experiments.md`).
- Docs page(s) to add or update, with `covers:`: `docs/developers/reference/ux-experiments.md`, and a
  new page for the panel and nudge covering the Go and batch files they touch.

## Out of scope

- Any model reading chat text, and the plan's other proposals that need one (items A2, B2, C1, D1).
- Freegle speaking in a chat as a third person.
- A summary of Wanted posts, and moderator views.
- Structured collection-time chips at reply time (plan item A1).

## Related plans

- `plans/active/2026-09-05-chat-ai-intervention-candidates.md` - linked: the evidence, items B1, B3,
  E1 and sections H and I.1.
- `plans/active/2026-10-14-automated-ux-experiments.md` - linked: how experiments are chosen and
  counted.
