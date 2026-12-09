# Candidate: simulate a month of mail to prove nobody is flooded and nothing is lost

Status: draft
Last reviewed: 2026-12-09

## Goal

A test harness builds a generated month of posts, members, communities, reach growth and settings
changes. It runs the real digest, reach mail and roundup code over that month and checks rules
that must always hold: nobody is mailed the same post twice, nobody is mailed a post from before
their settings change, an eligible post is not silently lost, and a daily digest cursor never
falls days behind. A cap on mail per member per hour is added where all mail passes. Each past
incident becomes a generated case. It is for members, who today meet these faults as a flood or
as a missing post, and for volunteers, who answer the complaints. A generated month checks only
the rules the author writes, so a wrong rule gives a green test. The cap is the part that
protects against shapes nobody has thought of.

## Why it qualifies

- Token-heavy because: a data generator, the rules, and the debugging of each violation across
  `UnifiedDigestService` (4,018 lines), two roundup services and the spooler are weeks of
  coding. Most of the cost is working out why a generated month breaks a rule. Tasks 3 and 4 are
  of unknown size and may be empty.
- Unattended because: it runs on generated data in the batch test database, with no production
  and no person. Weak point: what counts as correct, the cap and what happens over it are
  product decisions, so it waits on the answers from Edward below. After those it needs nobody.
- Worth it because: each incident in the last month was found by a member complaint and fixed
  for one path. A member got 1,395 mails in three minutes (#2085) and a moderator's digest held
  4 posts while Browse showed 35 (#2141). The simulator is the only check that covers all paths.
  It may also copy the shape of known incidents and miss the next new one.

## What exists today

Each line comes from the files named, on master at 1b8abd8e32. Counts were made with `wc -l`, `grep -c` or
`grep -rl` over `iznik-batch`, as stated.

- `iznik-batch/app/Services/UnifiedDigestService.php`: 4,018 lines (`wc -l`). Holds the daily
  digest, the immediate digest and the reach mail. `DIGEST_LOAD_CAP = 500` (line 101),
  `DIGEST_SKIP_AHEAD_HOURS = 24` (line 110, added by #2141), `CARRYOVER_MAX_AGE_DAYS = 3` (line 123).
  The immediate path advances a group cursor in `processGroupImmediate` (line 346), including on
  "nothing to send" (lines 374 to 428). `sendReachDigests` is at line 715 and
  `drainMemberQueue` at line 851, which reads `freegle.ripple.reach_member_window_minutes`
  (default 60). The daily cursor is a per-member tracker, `updateDigestTracker()`.
- `iznik-batch/app/Services/EventsDigestService.php` (274 lines) and
  `VolunteeringDigestService.php` (268 lines): the two roundups. Both use
  `app/Services/Concerns/BuildsUserRoundups.php` (205 lines), which holds the three-day interval
  (`MIN_INTERVAL_DAYS`) and the folding of one event posted on several communities (#2054).
- `iznik-batch/app/Services/ReachVolunteeringService.php`: not reach mail. It imports an outside
  volunteering feed (`fetchFeedData`).
- `iznik-batch/app/Services/EmailSpoolerService.php`: 1,596 lines. `spool()` (line 129) is
  where mail is written. `grep -rl "spool(" app` finds 67 files that call it. There is no
  per-recipient limit: `grep -i` for "per hour", "rate" and "throttle" finds none. The only gates
  are the lockdown hold (`isBlockedForLockdown`, defined at line 1571 and used at line 806, which
  puts a file back in `pending/` at no cost) and `isSuppressedForDeferral` (line 1500, which makes
  `spool()` return `''`). `processSpool` (line 709) sends in priority bands. The urgent band is
  chat, welcome, session, donation and alert, chosen by type or mailable namespace. Immediate
  digests are high, daily digests default, events and newsletters low (lines 1242 to 1272).
- `EmailSpoolerService.php` near line 1236: a comment says `processSpool` orders tens of
  thousands of pending files by the band in the filename and does not open them. A per-recipient
  cap must read the recipient from the file, or carry it in the filename. Which is affordable is
  unknown.
- `iznik-batch/tests/Unit/Services/UnifiedDigestServiceTest.php`: 6,010 lines, 233 `function`
  lines. Test names with "reach": 40. With "cursor": 20 (`grep -c` on `function test_`).
  `tests/Unit/Services/Ripple/ResumedReachTest.php` and
  `tests/Feature/Mail/UnifiedDigestServiceLockdownTest.php` also drive the reach pass. Each test
  builds a few rows by hand with `createTestUser`, `createTestGroup` and `createMembership`
  (`tests/TestCase.php`). No test was found that generates many members over many days, and no
  other test mentions "simulat" for mail.
- `iznik-batch/tests/Feature/Mail/EventsDigestCommandTest.php` and
  `VolunteeringDigestCommandTest.php`: cover the roundup commands. Not checked for repeats
  across communities beyond #2054's own tests.
- `docs/developers/reference/daily-digest.md`: describes the cursor, the reach gate, the held
  back list and the skip-ahead. Its `covers:` lists `UnifiedDigestService.php`. No docs page
  covers the spooler as a whole: `mail-deferrals.md` covers the deferral gate only.
- `.claude/rules/mail-and-data.md` (lines 15 to 24): a digest cursor must advance over what was
  sent, not over what was looked at. A cap that drops mail would break this rule.
- Incidents, from `gh pr view`: #2085 (merged) bounds a newly eligible member to the last 60
  minutes. #2086 (merged) adds `rippling_reach_member_since` so a post from before the member's
  change is not mailed. #2054 (merged) folds one event posted to 8 communities into one. #2141
  (merged) skips a backlogged daily digest ahead to the last 24 hours. Pre-fix commits are found
  with `git log` on each PR. #2086 adds a table, so the harness must set up its own tables: the
  effort is unknown.
- Churn: 24 commits to `UnifiedDigestService.php` since 2026-11-09 (`git log --oneline --since`),
  so the code moves fast.

## Decisions settled

- **Edward asked for the rule about older posts.** Edward, in a session summarised on 2026-11-18:
  "surely the issue here is that posts older than an email settings change shouldn't be mailed?"
  It is the first rule below. Reason: it is Edward's own statement, and #2085 and #2086
  implemented it path by path.
- **Each past incident becomes a generated case that fails before its fix.** The four fixes are
  already on master, so the proof is to run the case against the commit before each fix. Reason:
  2026-11-12, "a finding with no failing test is unfinished work", and 2026-11-29, test first.
- **Fixes that change what members receive go in their own PR with a "Needs a decision" list.**
  Reason: 2026-11-28 ruling, and #2141 was written that way.
- **The cap sits where files leave `pending/`, in `processSpool`, not in `spool()`.** Reason: a
  `spool()` that refuses returns `''`, and digest callers advance their cursor after it. That
  would lose the post, which `mail-and-data.md` forbids. `processSpool` can put a file back at
  no cost, as the lockdown hold does at line 806. This is a design choice, not a behaviour one.
  How it learns the recipient is the builder's choice, to be settled by measuring.
- **Database-backed runs go on the second machine.** Reason: 2026-11-29 ruling. Local runs use a
  filter and prove each new test can fail (2026-12-07).

## Open questions for Edward

- What defines correct? Recommended: each eligible post reaches each member once, within 24
  hours of becoming eligible, and nothing from before a settings change is mailed. A post is
  eligible from its arrival, or from the member's join or setting change if later. Reason: it
  matches #2085, #2086 and #2141 and the 24 hours already in the code. Without it, the rules
  are the author's guess. Task 1 waits on this.
- Mail only, or push and chat digests too? Recommended: mail only. The incidents and the cap are
  about mail. The daily push shares the digest code (per the #2141 body, which says the daily push shares the digest code), so
  the digest rules already cover it.
- What is the cap, and who is capped? Recommended: 20 mails an hour per member, counted in mails
  and not posts, with the urgent band exempt (chat, welcome, session, donation, alert;
  `EmailSpoolerService.php` lines 1242 to 1272). Reason: the heaviest real case was 1,395 in
  three minutes, 20 an hour is far above a normal day, a digest is one mail however many posts
  it holds, and the urgent band is mail a person is waiting for.
- What happens to mail over the cap? Recommended: hold it, and discard a held mail once it is
  over 24 hours old, counting each discard. Reason: the 1,395 case would drain at 20 an hour,
  about 70 hours, and a post a day old is not news (the digest skip-ahead treats it so). The
  rule for the simulator is then: no post is lost except by this counted discard. In that case
  480 would be sent and about 915 discarded.
- How is held mail reported? Recommended: a count in the existing mail monitor output, with no
  new mail and no table. Reason: a new recipient or report is a separate decision.

## External prerequisites

- [x] The batch test database and the second machine for database-backed runs. In hand: the
  2026-11-29 ruling names it.
- [ ] Edward's answers to the five questions above. Start now: they are one line each.
- [ ] Production counts for the generator's shape (members per community, posts a day,
  communities per member). Not needed to start: take them from the incident PR bodies, and have
  Edward or a volunteer with live access supply the real figures later. No other outside party.

## Tasks

| # | Task | Depends on | Parallel track | Touches |
|---|------|-----------|----------------|---------|
| 1 | Generator and rules harness: build a month, run the digest, reach mail and roundups, check the rules, report violations. Incident cases run against the pre-fix commits. | Answer to question 1 | A | iznik-batch tests |
| 2 | Spool cap and its held-mail count, with a docs page for the spooler | Answers to questions 3 to 5; 1 (for its flood cases) | B | iznik-batch |
| 3 | Safe fixes for violations that change no member-visible behaviour | 1 | A | iznik-batch |
| 4 | Fixes that change what members receive, each with its failing seed, and a "Needs a decision" list | 1, 3 | A | iznik-batch |

Task 2 can start with the cap alone while task 1 runs, and adds its flood cases when task 1
lands. Tasks 1, 3 and 4 share the digest code, so they run in sequence. Tasks 3 and 4 exist only
if the harness finds violations on master. If it finds none, the build is 2 PRs.

## Acceptance

- The harness runs a generated month with a fixed seed and reports, per rule, how many members
  or posts broke it. The same seed gives the same result.
- Each of the four incidents is a case. Run against the commit before its fix, the case fails.
  Run against master, it passes.
- Each rule has a recorded example: a one-line change to the code that makes the harness report a
  violation, listed in the PR body.
- With the cap on, the 1,395-in-three-minutes shape sends the agreed cap in the first hour and
  the rest later, and none are lost except by the counted discard. Urgent band mail is never held.
- A mail that is held leaves no cursor moved past it.
- Every violation the harness finds is either fixed with a failing seed or listed in the
  "Needs a decision" list. None is left unrecorded.
- The new docs page covers the cap and the rules, and `check-docs-freshness` passes.

## Review burden

- PRs: 2 to 4. Task 1 carries the rules, how the generator was shaped, and the violation counts
  on master. Task 2 carries the docs page with `covers:` and the cap's measured effect on the
  1,395 case. Task 3 carries a failing-then-passing seed per fix. Task 4 carries the "Needs a
  decision" list in the body and no change that is not in it.
- No UI. No migration is planned.
- Docs: a new spooler page, and `daily-digest.md` updated for any digest change.

## Out of scope

- Push and chat digests, and the inbound side of mail (unless question 2 is answered otherwise).
- Campaign mail and any other mail that does not pass through the spooler.
- Changing the reach schedule or the 60 minute look-back, unless a rule shows them wrong.
- Running anything against production data.

## Related plans

- `docs/developers/reference/daily-digest.md`: linked. The rules in the simulator extend it.
- `docs/developers/reference/mail-deferrals.md`: linked. A held-over-cap mail must not collide
  with the deferral gate.
