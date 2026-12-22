# Support tooling improvements

Status (2026-12-22, checked against master): about half of this has been built. Anything not marked built still needs a decision first. The live figures below are from October and have not been measured again.

## Where each step stands

These are the six steps of the revised order in the review of 2026-10-22, further down.

| Step | State |
|---|---|
| 1. Quota failures | **Built.** The helper goes through the five-account broker (#1849). When no account is free it now fails in seconds rather than three minutes, and a follow-up question survives the helper being recreated (#2001). Not built: a message that says when the limit resets. |
| 2. Panel with sign-in method and linked accounts | **Half there.** Sign-in methods show on the member card, in member review and in the Support user view (`ModMemberLogins`). Linked accounts still show only in Members > Related, which since #2154 lists only pairs the moderator is allowed to merge. A panel on the member needs a new API for one member's `users_related` rows. |
| 3. App version | **Built (#2030).** The app sends its version on `GET /session` and the API stores it in `users_builddates`. Only app builds made since then send it, and no app release went out between 2026-11-04 and the fix in #2153 (2026-12-19), so expect few rows until members update. |
| 4. Part-email and phone search in the helper | **Built (#2029).** |
| 5. Reply shape, calm openings, hand-over advice, a playbook the team can edit | **Partly built.** Replies are friendlier and each claim is checked (#1911), and they follow the length and shape of the replies volunteers write (#2087). Not built: openings for angry messages, advice on when to hand over or close, and a playbook that can be changed without a developer. |
| 6. Two weeks of use and rating, with a prompt to rate | Not started. The thumbs up and down are under each answer, but nothing prompts for them. |

Also built since, and not in the plan:

- A referral from a moderator is one mail to Support, and the helper can look into it first (#1998, reshaped by #2061). The first look is off unless `SUPPORT_FIRST_PASS_ENABLED` is set. #1998 added support cases and #2061 removed them again.
- The helper can read a member's past mail with support@ and info@ (#2076), when it is given the mailbox passwords.
- Screenshots can be attached to a question, and referrals about one member stay in one thread (#1911).
- A member who joined with Google or Facebook and uses Forgot password is told to sign in with that button, and is given it (#2129). Before, they saw "Something went wrong". Volunteers said this was the most common password problem.
- Accepting or rejecting a merge offer works again (#2103, merged 2026-12-03). See the note under the figures below.

## Problems raised by the support team

- Password and login questions are constant, and "reinstall the app" is now a stock answer.
- Finding a member's other email address when they have two accounts takes many emails.
- A thread of conversation with moderators through chat is hard to follow.
- Small disagreements inside the support team go unresolved.
- Questions arrive at random (gift aid, for example) with no single route to an answer.
- Bewildered, angry or confused members are hard to reply to well.

## Live measurements (read-only, 2026-10-19)

| Measure | Value |
|---|---|
| Support assistant runs since 2026-10-04 | 10 runs, 3 people, 3 errors, 0 ratings |
| Members active in the last 7 days who sign in only with Google or Facebook | about 2,600 of 20,000 |
| Members active in the last 14 days on a build older than 30 days | 724 of 30,000 |
| `users_builddates.appversion` filled in | 0 rows of 490,712 (before #2030) |
| Merge offers in the last year | 957 offered, 100 accepted, 18 rejected, 839 unanswered |
| `users_related` rows in the last 90 days | 1,672, of which 1,349 never notified |
| User2Mod chats active in the last 30 days | 3,383 chats, 2.4 messages each |
| Mod2Mod chats active in the last 30 days | 5 chats |
| Gift aid declarations awaiting review | 170 |

**The merge figures are not a fair test of merge offers.** From about 2 April to November 2026 the API refused both Accept and Reject on the page the email links to, so no offer made in that time could be answered. Many of the 839 unanswered offers will be from that time. Measure again once the fix has been live for a few weeks, before deciding whether a one-link merge is needed. `merges:complete-accepted` and `merges:remind` finish and re-send the offers that were caught; see `docs/developers/reference/account-merge.md`.

## Options

### 1. Logins

- **Built (#2030).** Record the app version.
- **Built on the member card, member review and the Support user view.** Show the sign-in method, for example "signs in with Google, no password".
- Open: show a gentle "please update" prompt in the app for builds older than a few weeks. The forced-update switches stay as they are: `app_min_webversion` refuses an old build at the API, and `app_fd_version_*_required` makes the app ask for an update.

### 2. Duplicate accounts

- Open: show a linked-accounts panel on the ModTools member page, built from `users_related`.
- **Mostly built.** The Support search already finds part of an email, a name, or a postcode or postcode district. The helper finds part of an email and a phone number (#2029). Open: a phone number in the Support search, and a name and postcode sector together.
- Open: make merging easier for the member: one link sent to both addresses, which merges once either is clicked. This needs a data-protection decision. TrashNothing accounts stay excluded from merging.

### 3. Threads with moderators

- **Tried and removed.** A support case that holds the member, the support emails, the moderator chat and private notes. #1998 built cases for referrals. #2061 replaced them with one mail, which Support answers by email and the community's moderators receive as a chat.
- For other threads, a convention: one chat per case, opened with the member number and a one-line summary.

### 4. Team decisions

- Open: ask the team to rate the support assistant's answers, which gives a low-conflict way to disagree.
- Keep a short page of settled answers. Each one becomes the assistant's default reply.

### 5. Random questions

- Sort each question into one of four outcomes: answered from docs, answered from the member's data, needs a named owner to decide, or a bug.
- Group the assistant's questions weekly so a new wave of problems shows up within days.

### 6. Difficult conversations

- **Built (#1911, #2087).** Have the assistant draft replies in a fixed shape. The shape is the one volunteers use: the answer first, what to do, 30 to 80 words.
- Open: for angry messages, draft a calm opening and suggest when to hand over or close.
- Open: let support see a screenshot of what the member sees. Volunteers can attach one the member has sent (#1911).

## Suggested order

Replaced by the revised order in the review below.

1. Record the app version and show the sign-in method.
2. Add the linked-accounts panel.
3. Two weeks of the team using and rating the assistant, with a settled-answers page started at the team call.

The one-click merge is a larger decision for the team call.

## Review against the AI support helper (2026-10-22)

As written on 22 October. The table at the top says what has changed since.

The AI support helper (ModTools /support, `claude-agent-sdk/`) already covers much of this plan. Its problem is reliability and use, not missing data.

### What the helper already does

- It reads `users_logins` and `users_related` in its member dump, so it already knows the sign-in method and linked accounts. Its playbook in `prompt.js` covers logins, duplicate chats, merge prompts and Apple relay addresses.
- Its device panel shows browser, OS and app version, read from Loki, with no AI call. The database did not store the app version then.
- It writes a suggested reply and can refer a case to geeks with an `SR-` reference.
- Rating is built: thumbs up or down, a comment, and a review list under SysAdmin → AI Helper.
- The `prompt.js` playbook is already a settled-answers list, but only developers can edit it.

### Live use, read-only, 4 to 20 Oct 2026

- 13 questions from 3 Support volunteers. Use is falling: one volunteer last week.
- 5 of the 13 failed at once with "You have hit your limit" (the subscription quota). All five came before the helper moved to the five-account broker, at about 19:14 UTC on 20 Oct (PR #1849); the last was at 16:40 that day. No question has been asked since, so the broker is not yet proven in use.
- 1 of 13 answers was rated. Answers took 1.5 to 11 minutes.
- Questions: email not arriving 4, posts not showing or erroring 4, reactivation reminders 2, login 1, event submit 1, who sent an email 1, rules 1.

### Revised order

1. Prove the quota failures have stopped since the broker, and show "limit reached, resets at ..." instead of a bare error.
2. A plain member-page panel with sign-in method and linked accounts, like the device panel, with no AI call.
3. Store the app version in the database.
4. Partial-email and phone search in `identify_user`.
5. Prompt work: the reply shape, a calm opening for angry messages, and hand-over advice. Let the team propose playbook entries without a code change.
6. Then two weeks of use and rating, with a "rate this" nudge and a weekly look at the review list.

### Dropped

- "Rate the assistant" as new work, because it exists.
- New tools that give the helper sign-in or linked-account data, because it has them.

### Still for the team call

- One-link merge, which needs a data-protection decision.
- A "please update" prompt in the app, and screenshots of what the member sees.
- Who owns questions such as gift aid.

### Missing from the plan

- Email delivery is the biggest question type and has no item.
- There is no speed target. #2001 made answers faster, but the only figures from live use are from before it: 38 seconds to 11 minutes, about 2.5 minutes in the middle (4 October to 6 November).
- Only 3 volunteers use the helper, so adoption and training are open.
