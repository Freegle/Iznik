---
last_reviewed: 2026-12-22
owner: Freegle dev team
covers:
  - iznik-batch/app/Services/ContentCheckService.php
  - iznik-batch/app/Services/AutoApproveService.php
  - iznik-batch/app/Services/Judgement/**
  - iznik-batch/app/Services/TakedownService.php
  - iznik-batch/app/Services/ReportResolutionService.php
  - iznik-batch/app/Services/ChatProcessService.php
  - iznik-batch/app/Services/ChatReviewService.php
  - iznik-server-go/chat/warnnothold.go
  - iznik-server-go/chat/replygate.go
  - iznik-server-go/microvolunteering/graded.go
  - iznik-nuxt3/modtools/pages/index.vue
---

# What used to be a person, and what does it now

This branch is a thought experiment: a Freegle with no communities and no more than ten
national volunteers. The rule behind it is that **humans should be able to add value, but
the system must reach an outcome with nobody there.** This page is the audit of that rule.
For every task a moderator used to do it says what replaced it, how, what can go wrong, and
what limits the damage. It is written from the code and is updated with it.

Two things run through every row:

- **Every automatic outcome is reversible and the member is told.** A post that is taken down
  can be restored with one tap and the poster hears both times. Nothing is silently hidden.
- **Nothing waits for a person.** The only states are live, taken down, and a wait of minutes.
  A volunteer who opens ModTools improves an outcome the system already reached.

## The tasks

| What a person did | What does it now | How | Risk | Mitigation |
|---|---|---|---|---|
| Approved each post in a community's pending queue | The content check and the judge, then the auto-approve wait | `ContentCheckService` runs every minute. Exact checks (phone numbers, links, language, repeats) are code; the site rules are questions the judge answers with a confidence and a reason. Clean and unrestricted is live at once; a wait question is live after `AutoApproveService`'s delay; a takedown question at or above the confidence threshold is a takedown | A rule-breaking post goes live (the judge says no); a fine post is taken down (the judge says yes) | The threshold is high for a takedown and anything below it is only a wait. The poster is told the reason in the judge's words and can fix and repost. ModTools "Just published" and "Taken down" show every judgement with one-tap take down or restore. `judgement:eval` measures accuracy on a fixture set before the questions change |
| Rejected or marked a post as spam, with a standard message | The same takedown, with the reason written by the judge | `TakedownService::takeDown` sets the post state. `tell` sends the poster a message written by the Freegle account in their chat with Freegle, so it is unread for them, and pushed and mailed to them and not to the volunteers. A volunteer's own take-down or restore tells the poster the same way (`tell_poster`) | A confused or angry poster; a wrong reason | The message says which post, why and how to post again. A volunteer can restore; the poster is told again |
| Kept word lists: spam keywords, worry words per community | Questions instead of words | The lists and the code that read them are gone. The questions live in config and are the same everywhere | The judge is unavailable, slow or expensive | Unavailable means the exact checks still run and the post is live after the short wait; nothing is held or removed because the judge was down. Cost is logged per call and per day; the model is a setting |
| Handled reports one by one in a per-community chat | Report resolution in the batch | Go records the report. `ReportResolutionService` runs every minute. Two member reports or one moderator report is quorum, counting only reports made since the post's last take-down, and not those from a banned or deleted account or one linked to the poster. On quorum the post is taken down and the poster and every reporter are told. A report that does not reach quorum in 7 days is answered: the post is staying up. A restored post is not taken down again by the reports that took it down, but the same members can report it again. ChitChat posts follow the same rule of two, and their author is told | Two members collude to remove a post | A report from a banned or linked account does not count. The poster can fix and repost, and a volunteer can restore. There is no judge on this path, and no minimum account age: two ordinary accounts are enough to take a post down |
| Reviewed held chat messages before the recipient could see them | Delivery behind a warning, when `CHAT_WARN_NOT_HOLD` is switched on (the Go API and the batch read the same variable; off, a held message stays hidden) | A message a check or the judge flags for its text is delivered with a warning the recipient taps through, naming the risk (money, a link, abuse). Any other hold stays hidden: the sender being moderated, a blocked source, a reused image, or a message that follows a hidden one. A message that follows one delivered with a warning is not held with it |  A scam reaches the recipient; abuse is seen | The recipient sees the warning first and the reason. The sender is flagged; the existing rule that many rejections mark a sender as spam still applies. A volunteer can reject a delivered message later and it is hidden again |
| Chased members who replied a lot, or spotted "collectors" | The reply gate | After `REPLY_GATE_AFTER` replies in a day (default five) the next reply needs a graded micro-volunteering task answered correctly. Nobody sets it and a wrong answer does not open it | A genuine frequent replier is slowed; the graded task pool is thin | The task is short and the pool is posts other members have already settled. The number is a setting |
| Reviewed members with many postcodes, or flagged notes, before they could post | Advisory flags | Flags are stored on the member and listed in ModTools. They stop nothing | A bad actor keeps posting | Posting status still restricts (`MODERATED`, `PROHIBITED`) and a ban is still one action. The judge sees every post they make |
| Answered "contact the volunteers" messages | An automatic reply, at once | The member's Freegle chat replies with what was received, the help pages and the rules, and says a volunteer may add a reply. No chase mail to moderators | A real problem gets a canned answer | The support mailbox is unchanged for anything that needs a person. ModTools "Messages to Freegle" lists them for a volunteer to add to |
| Welcomed new members per community | One welcome, nationally | Sent once when the member is created | None worth naming | |
| Approved events and volunteering opportunities | The judge and the known-spammer check, then the same wait as a post | Both are created pending. `community:moderate-pending` runs every five minutes: a clean item goes live, a dangerous one is refused, and anything less certain waits 49 hours and then goes live. An owner's change to the words, links, place or reach of an approved item is checked again. The owner is told either way; an import has nobody to tell | A scam event waits its turn and goes live | A volunteer can still remove or hold one. The judge being unavailable only means the wait |
| Set community rules, settings, standard messages | One fixed behaviour per setting, and the rules as the judge's questions | Each of the 123 per-community settings became a constant at the value most of the 496 live communities used, and the code for the other value was deleted; the rules most communities had became the questions. Standard messages are a volunteer's own set, not a community's | Local nuance is lost: a community that chose the minority setting gets the majority one | Accepted for the thought experiment. A rule that matters everywhere is one edit to the questions; the majority values are recorded in the plan so any can be revisited |
| Watched queue counts and answered chase mails | Nothing to chase | Queues, badge counts and chase mails are gone. ModTools' home page lists what a volunteer could add to today | Volunteers do not know where they would help | An optional daily "things you could help with" mail that the site does not depend on being read |
| Micro-volunteering verdicts fed a moderator's decision | Verdicts grade the reply gate | Settled verdicts are the answer key for the graded task | None worth naming | |

A post the wait would not approve gets an answer, not more waiting. An Offer that does not say what the
item is, in its title or its text, or a post with no location, is taken down with what to put right. For a missing location the poster is asked
for a postcode first.

## What can still wait for a person

None of these stops a member giving, asking or replying.

- Anything a volunteer has put on hold: a post, event, opportunity, ADMIN or spammer entry.
- An edit to a live post that was flagged for review. The post stays live.
- A story, and a rating with a comment that was flagged.
- A ChitChat post hidden by reports. Its author is told, and nothing puts it back but a volunteer.
- A request to take somebody off the spammer list. A report to put somebody on it lapses after 7 days.
- Anything held while a lockdown is pressed.
- A member's reply to say a take-down was wrong.

## Risks that are not one row

- **The judge is a third party.** Post text, item names and photos go to the model provider.
  No member identifiers, emails or locations are sent, and chat messages from unmoderated
  members are not sent at all. This is a data-protection decision for people, not the code, and
  would need a privacy policy change before it was more than an experiment.
- **A post can try to talk to the judge.** The questions are the system prompt and the post is
  data in the user turn; answers are yes or no with a schema. Even a fooled judge only reaches a
  reversible outcome with the member told.
- **Bias.** A judge may over-flag posts in Welsh, other languages or dialect. The eval fixture
  set includes them, and a wrong takedown is one tap to reverse and is visible in ModTools.
- **Cost.** Every post, and every chat message from a moderated member, is a model call. Usage
  is logged; the model is a setting; the questions prompt is cached.
- **Fewer eyes.** Ten volunteers cannot read everything. That is the point: they do not have to.
  What they look at is the system's list of what it did, newest first, not a queue of what it
  could not do.
