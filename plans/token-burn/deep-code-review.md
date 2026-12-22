# Candidate: a deep review of the whole codebase, with every finding proved by a test

Status: running (round 1 merged: #2046, #2102, #2103; round 2 open: #2131 to #2136)
Last reviewed: 2026-12-09

## Goal

Read every area of the running code adversarially, against what the code is supposed to do for the
member, and prove each finding with a failing test before anyone is asked to look at it. The
output is a ranked list of verified bugs and worthwhile improvements, each with its reproduction,
and small fix PRs for the ones that are clearly right. The review idea came from the chase-up mail
read of 2026-10-29, when a session found real faults in those mails (see the Calibration section
of the triage page).

Two rounds have run. Round 3 finishes what they left: the fixes Edward decided on 2026-11-29
(in #2143), the confirmed bugs that still have no test, the one open item from #2101,
and the areas nobody has read.

## Why it qualifies

- Token-heavy because: it is a sweep over the Go API, the Laravel batch and the Nuxt web and ModTools code, with a failing test for each finding.
- Unattended because: the inputs are code and docs, but each finding needs a live data check and Edward decides behaviour changes, so this test is only partly met.
- Worth it because: members lose chat messages and mail to faults they do not report; round 1 fixed 59 and round 2 fixed 31 in chat, sign-in, mail and TrashNothing sync.

## What exists today

Round 1 and its follow-ups (merged):

- #2046 (merged 2026-11-12): the first round. Five areas (scheduled mail, chat, moderation, member
  flows, API permissions), each read by two readers and a verifier. Counts from the triage page
  (its header table, read 2026-12-09): 59 bugs fixed with a test, 10 with a test and no fix,
  117 confirmed by the verifier with no test written, 13 hypotheses rejected, 627 improvements.
  About 400 further hypotheses were never verified.
- #2051 (closed 2026-11-28): the follow-up that was split in two. Its body lists the bugs #2046
  left open and 16 items "Not fixed here" that needed a decision.
- #2102 (merged 2026-11-28): the simple half, about 30 small fixes that change no mail recipients
  and need no deploy order.
- #2103 (merged 2026-12-03): the behaviour half of #2051. It adds three schema changes and two
  commands that are not scheduled. Its body has the raw SQL and a "Fixed after the review" list.
- #2101 (open): 38 numbered items, checked against master and the PR bodies on 2026-12-09 (the
  result is in a comment on the issue). Edward answered on 2026-11-29. #2103 built items 7, 9,
  14 to 17, 20 and 21. Items 1, 3 to 6, 8, 11 to 13, 18, 19, 26 and 31 were decided as no change.
  Item 2 (a burst on the first run of late chat mail) has no decision. Item 10 (a sign-in check in the session code) is not confirmed either way.
- Items 22 to 37 of #2101 are the 16 "Not fixed here" items of #2051. On 2026-11-29 Edward decided
  each one and wrote that they are "fixed test first in a separate pull request". Twelve of the
  13 fixes (items 22 to 24, 27 to 30 and 32 to 36) were built on the branch
  `fix/deep-review-carried` on 2026-11-29 and 30, and no pull request was opened. #2143, opened
  on 2026-12-09, brings that branch up to master, adds item 37 and fixes what a fresh review of
  it found. None of the 13 is on master until #2143 merges. Item 25 asks for research on mail scanner
  clicks before any change, which needs production data. Items 26 and 31 are no change.
- Item 38 is new (2026-11-29): a chat message sometimes skips review in a rare case (item 38 of #2101). Live data for 7 days showed
  21 cases; about 10 are expected, about 8 are real, and the count is rough. Cause unknown; no PR
  found.
- How many of the 117 those PRs dealt with: unknown. #2102 and #2103 say "each fix from #2051 has
  a test that failed in CI before the fix", and #2051 says "the bugs #2046 left open", but none of
  the three bodies gives a count or a list that maps to the 117. Reconciling them is the first
  step of task 2. The round-1 branches `review/<area>-2` and `review/<area>-2-repro` on origin were
  the source of #2051 and have no PR of their own.

Round 2 (six open PRs, all opened 2026-12-08; each has a tests-first commit):

- #2131 push and chat processing: 3 faults fixed, 4 decisions listed in its body.
- #2132 member chat frontend (`iznik-nuxt3` chat components and `stores/chat.js`): 6 fixed, 3
  decisions.
- #2133 Go session and groups: 7 fixed, 3 decisions.
- #2134 TrashNothing sync and ingestion: 3 fixed, 3 decisions. Conflicts with master.
- #2135 incoming mail: 7 fixed, 7 decisions. Conflicts with master. One finding: 36 replies were
  dropped as expired in 30 days.
- #2136 Go message paths: 5 fixed, 2 decisions.
- Together: 31 fixes by the counts in the six bodies (3, 6, 7, 3, 7, 5). Decisions listed under
  "Needs a decision" in the six bodies: 4, 3, 3, 3, 7 and 2, 22 in all. Each body also has its own
  "Not read" list and an improvements list.

Where the unread-area lists live:

- The triage page is `plans/reports/2026-11-12-deep-code-review-triage.md`. It is not in this
  repository, because it lists faults that are not fixed. Whoever starts the run supplies a copy at the
  start of the run. It has a "Not read" list for each of the five round-1 areas.
- The earlier tooling is unchanged: the `code-review` skill, `migration-parity-audit`,
  `ast-behavior-audit`, and the house rule that a fix is proved by a failing test first
  (`docs/developers/reference/coding-standards.md`).
- The chase-up calibration run (recall 4 of 9 on the faults fixed between 2026-10-29 and
  2026-11-02, read from the triage page's Calibration section) found the faults that sit in one
  query area and missed the mail wording faults. The five chase-up command files still exist
  under `iznik-batch/app/Console/Commands/`.

Areas no round has read, counted on master on 2026-12-09 (non-test source files; counted with `find`,
`node_modules` excluded):

- `iznik-nuxt3/modtools/components` 237 files and `iznik-nuxt3/modtools/pages` 37 files: touched
  only in passing.
- Member pages in `iznik-nuxt3`: `components` 357 (round 2 read about 12 chat files), `pages` 91,
  `stores` 34, `composables` 118, `api` 65. Round 1 read the member-flow files it named.
- Places where the frontend shows member text as HTML: 41 `v-html` uses in 21 `.vue` files under
  `iznik-nuxt3` (counted with `grep -o`), 8 of those files in `modtools/components`. None has
  been read as a group.
- Go packages in `iznik-server-go`, none read by either round (non-test `.go` files): `newsfeed` 5,
  `story` 1, `address` 1, `volunteering` 3, `communityevent` 3, `donations` 5, `job` 3, `alert` 2,
  `lockdown` 2, `partnerships` 3, `merge` 1, `location` 1, `image` 1, `microvolunteering` 2,
  `ux` 8, `dashboard` 3, `systemlogs` 1, `userdump` 6, `sso` 2, `tryst` 1, `admin` 2, `modconfig`
  1, `stdmsg` 1, `notification` 1, `queue` 1, `embedding` 5, `isochrone` 8, `utils` 9, `misc` 10.
  `user` has 18 files, of which the read functions in `user/user.go` are unread. `rippling` has 15
  files. Parts of `message/message.go` (about lines 2200 to 3830), `bulkEdit.go`,
  `attachments.go` and `messageSummary.go` are unread.
- Laravel batch: `app/Services/EmailSpoolerService.php`, the photo helpers of
  `PushNotificationService.php`, the donation, charity, housekeeper, partnerships, LoveJunk and
  stories services and their commands, and `app/Services/Ripple` (20 files) with
  `app/Console/Commands/Ripple` (17 files). Totals for context: `Models` 74, `Console` 311,
  `Mail` 80, `Services` 354 `.php` files, and `database` 706 files of every type; how much of each
  is unread: unknown.
- Never reviewed this way: `iznik-routing-go` (52 non-test `.go` files), `iznik-spatial-go` (26),
  `monitor-fsm` (219 files), `status-nuxt` (60), `scripts` (106), and the `docs/` pages
  themselves.
- Round 2's own "Not read" lists (in the six PR bodies): chat reply handlers in the incoming mail
  service, the merge branch of `session/session.go` and the rest of `auth/`, `EmailReplaySyncer`,
  `SharedAccountSplitter` and `Verify/**` in the TrashNothing code, and the email tracking
  reports.

## Decisions settled

- **No finding without a failing test.** Edward, 2026-11-12: "a finding with no failing test is
  unfinished work." On the 117 untested bugs, 2026-11-12: "117 bugs - you've failed to complete the
  work if you didn't do tdd." Style, naming and "could be simpler" are improvements, listed
  separately and never mixed with bugs.
- **Check a diagnosis against live data before calling it a bug.** Edward, 2026-11-12. Round 2
  PR bodies carry counts from live data for this reason. The builder has no production access,
  so see the prerequisites for who supplies the data.
- **Two independent reads per area, then a verifier.** A second reviewer who has not seen the
  first's output reads the same area; the verifier takes the union and tries to break each item.
  Round 1 used this and rejected 13 hypotheses (#2046), so it keeps the list honest.
- **Read against the documented behaviour, not against taste.** The docs page for the area, the
  rules in `.claude/rules` and the member-facing copy define correct; where they disagree with
  the code, the disagreement is the finding and a person decides which is right.
- **Split every batch into a safe PR and a behaviour PR.** Edward, 2026-11-28: split the fixes into
  a simple, safe PR and one for fixes that change behaviour; "You shouldn't be making fixes without
  tests." #2102 and #2103 are the pattern. A behaviour change that needs his judgement goes in a
  "Needs a decision" list in the behaviour PR body, not in the safe PR.
- **Tests first, in commits.** Edward, 2026-11-29: the commit with the failing test comes first,
  then the commit with the fix. Database-backed test runs go on the second machine (the test
  server), not the main one. Edward, 2026-12-07: run only the touched tests locally with a filter,
  prove each new test can fail, and let CI run the full suites.
- **Combine PRs where possible.** Edward, 2026-11-12. One safe PR and one behaviour PR per batch.
- **Edward's decisions of 2026-11-29 on #2101 stand.** The answers are recorded on the issue.
  Example: on late chat mail, "Send the email anyway. No change to #2103." For items 22 to 37 the
  issue gives the wanted behaviour of each in a line, so task 1 has nothing left to decide.
- **Mail and anything timed first, as in round 1.** Code that runs on a schedule and that nobody
  watches keeps a fault longest; the round 1 areas started with scheduled mail for this reason.
- **The triage page stays out of the public repository.** It lists faults that are not fixed.
  Fixes and counts go in PRs; the list of unfixed faults stays out until each has a test and a
  fix.

## Open questions for Edward

- How many review PRs may be open at once? Recommended: 6, because that is how rounds 1 and 2
  ran and you have 22 open PRs.
- The 22 decisions listed in #2131 to #2136: answer them on the PRs. Recommended: answer before
  task 2 starts, because tasks 2 and 4 reuse the same code areas. Task 1 does not wait for them.
- Build any of the 627 improvements? Recommended: no, list only, to keep PRs few. Both rounds
  listed them and built none.
- Should the roughly 400 unverified round-1 hypotheses be verified? Recommended: no, only the 40
  most serious per area, because round 1 rejected 13 of those it did verify and the rest is low
  yield.
- Are `iznik-routing-go`, `iznik-spatial-go`, `monitor-fsm`, `status-nuxt` and `scripts` in
  scope? Recommended: no, they are not on the member path.
- Do the 117 confirmed bugs get fixes or only tests? Recommended: fixes where the answer is
  clear, with the rest in a "Needs a decision" list, as in #2103.
- Which findings need live counts, and who runs them? Recommended: you or ops run one read-only
  check per finding on request, or supply a batch of counts once per task.

## External prerequisites

- [ ] Edward's answers to the 22 round 2 decisions (hard dependency for task 2; task 1 does not
  need them). Waiting.
- [ ] A read-only live data check per finding, run by Edward or ops on request, or a batch of
  counts supplied once per task. Item 38 needs it before its cause can be found. Not arranged.
- [ ] A copy of the triage page, supplied by whoever starts the run. Tick when
  supplied.
- [ ] Whether the #2103 schema changes and deploy steps have run on production: unknown.

## Tasks

One PR each, or one pair (a safe PR and a behaviour PR) for a batch. Every batch follows the
Decisions above. Task 1 needs no decision and no answer from anyone: it can start on the day
Edward says go. Tasks 1 and 3 run at the same time. Task 2 follows task 1 and task 4 follows
task 2, because they touch the same code.

| # | Task | PRs | Depends on | Parallel track | Touches |
|---|------|-----|-----------|----------------|---------|
| 1 | In #2143. The 13 fixes Edward decided on 2026-11-29: #2101 items 22 to 24, 27 to 30 and 32 to 37, each with its failing test first. Item 34 (what a reach row holds when a clip empties it) is in its own commits and is called out in the PR body, because he called it a delicate area. Item 25 is left out: it is research that needs production data | 1 | - | A | iznik-batch, iznik-server-go, iznik-nuxt3 |
| 2 | Count-only reconcile of the 117 round-1 confirmed bugs against #2051, #2102 and #2103, then a failing test for each still untested, then the fixes (safe PR and behaviour PR) | 2 | 1, round 2 decisions | A | iznik-batch, iznik-server-go, iznik-nuxt3 |
| 3 | #2101 item 38: reproduce the held-chat-message fault in a test, then fix. Look at item 10 and say in the PR whether it needs a change. Keep #2101 open until items 2, 10, 25 and 38 are settled | 1 | live data check | B | iznik-batch (chat processing), iznik-server-go/session |
| 4 | One sweep of the unread areas on the member path: ModTools components and pages, member pages, every `v-html` use that shows member text, the unread Go packages and parts of `message`, `user` and `auth`, and the unread batch services. Docs pages the review found missing or wrong are fixed in the same PRs (safe PR and behaviour PR) | 2 | 2 | A | iznik-nuxt3, iznik-server-go, iznik-batch, docs |

## Acceptance

- The PR for task 1 lists the 13 items by their #2101 number. Each has a test that fails on master
  and passes with the fix, and the behaviour matches the words of the decision on the issue.
- The count of round-1 confirmed bugs still without a test is stated in the PR for task 2, with how
  it was counted, and is zero by the end of that task or each leftover is listed with its reason.
- Each PR body gives, for every fixed bug, the test name and the commit where it fails on master.
- Each PR names the areas read and not read.
- Each behaviour PR has a "Needs a decision" list that Edward can answer in a line each.
- Item 38 has a test that fails on master and passes with the fix.
- Safe fixes and behaviour changes are in separate PRs.
- Improvements are listed apart from bugs, with a one-line reason each.
- A docs page changes in the same PR as any behaviour it covers.

## Review burden

- PRs: 6 in all (1 for task 1, 2 for task 2, 1 for task 3, 2 for task 4). Expect 2 to 3 at a time.
- Each UI PR carries: a screenshot where the fix is visible.
- Each migration PR carries: raw production SQL in the description (rare; a review fix should not
  need schema changes, but #2103 had three).
- Docs page(s) to add or update, with `covers:`: the page that covers each area changed, for
  example `docs/developers/reference/account-merge.md` if merges change.

## Out of scope

- Rewrites, refactors for their own sake, and dependency upgrades.
- Anything another candidate owns (support, incidents, the read model).
- Security findings beyond what the permission pass turns up; a separate security review is its own thing.
- Building the listed improvements.
- Verifying the full set of unverified hypotheses, unless Edward answers yes above.

## Related plans

- `monitor-fsm/README.md` - read for the evidence pattern only; the monitor is not used to run
  this review.
- `plans/2026-09-29-perf-backlog.md` - performance improvements found by measurement live there, not here.
