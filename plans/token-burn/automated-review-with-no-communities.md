# Candidate: automated review inside the no-communities experiment (thought experiment)

Status: draft
Last reviewed: 2026-12-09

> This is a thought experiment, like the two branches it builds on. Nothing here is agreed or
> planned, and nothing from it merges. It asks what the two experiments look like together.

## Goal

One experiment branch that runs PR #639's automated review on PR #1576's branch, to measure what
members see and how long posts wait. PR #639 is post-moderation with a flowchart review, in shadow
and approve-only modes. PR #1576 removes the community model and reviews posts with rules as
questions. Today they answer two halves of one question. Together they can say how long a member
waits for a post to appear, which posts automated review holds, and why. This was raised as a candidate for the token window on 2026-10-28 (the request itself is not recorded; see the open questions).

## Why it qualifies

- Token-heavy because: #1576 changes 1724 files and must be merged with master again, and
  porting #639 onto it touches Go, Laravel, ModTools and the e2e suite, and the measurement is a
  backtest over months of past decisions.
- Unattended because: all code and tests run without anyone, but the backtest and the preview need
  the latest backup and a model budget from Edward before tasks 2 and 3 (weak).
- Worth it because: it shows, with real cases, how long members wait for a post and which posts
  automated review holds, which tells us whether the review rules are fair to members.

## What exists today

- PR #639 `feature/autoapprove-delay` (open, 192 files, checked 2026-12-09 with `gh pr view`):
  automated review for pending posts, off by default, two central lists
  (`FREEGLE_AUTOMOD_SHADOW_GROUPS`, `FREEGLE_AUTOAPPROVE_TRIAL_GROUPS`), a 20-minute wait before
  an approved post goes live, and it never rejects. Held posts wait for a moderator with the
  reason shown. CircleCI passes; the only failing check is the deliberate blocked-label.
- The same PR body reports a backtest against past moderator decisions (516 posts, then 159
  rejections and 400 approvals), run with `automod/scripts/adjudicate.mjs`, and says it treats
  nobody as ground truth. The script is on the branch only. Unknown: whether it can be reused.
- PR #1576 `experiment/self-moderating-community` (open draft, 1724 files, checked 2026-12-09):
  the community model removed from schema, spatial, routing and API, settings frozen at the live
  majority, rules as questions a model answers, TrashNothing still served through partner areas.
  It conflicts with master again on 2026-12-09. Master was merged in on 2026-12-08 (928 commits,
  per its PR body). Coverage is down (Go about 5 points, Laravel about 2, not traced).
- Unknown: whether #1576 has a short wait or a take-down. Its PR body does not describe either.
  Check the branch before task 1.
- Plan files `plans/active/automod-flowchart.md`, `plans/active/2026-09-19-self-moderating-community.md`
  and `plans/active/self-moderating-merge-decisions.md` exist on the two PR branches only.
  Their contents on master are unknown, because they are not on master.
- None of the combining work was found: no shared port of #639, no backtest on the combined
  branch, no preview stack and no one-page ModTools home. This was checked from the two PR bodies
  and file lists on 2026-12-09, not from the branch trees.

## Decisions settled

- **It stays a thought experiment, in public, with the same header as both PRs.** Do-not-merge,
  no release path, no switch in production. The point is the measurement and the walkthrough.
- **Automated review is measured by backtest before anyone looks at screens.** Run it in shadow
  over past posts and compare with what moderators did, with the disagreements counted. Nobody is
  ground truth, moderators included (the PR #639 body: "treating nobody as ground truth"), so the
  output is agreement and disagreement, not accuracy.
- **No per-community anything.** There are no communities on the branch. #639's two central lists
  become one site-wide mode switch for the experiment.
- **Nothing taken from the backup is published.** The backtest report in the PR gives counts and
  post ids removed. Examples are rewritten or synthetic. Screenshots and video use scrubbed or
  synthetic data. Any preview is for Edward only, behind a gate. Reason: the repository is public
  and `.claude/rules/conventions.md` and `CLAUDE.md` forbid member details in a PR.
- **The ModTools home is the one-page list only.** It is what the walkthrough needs. The fuller
  redesign is `plans/token-burn/modtools-by-role.md`.
- **Lost coverage is recovered where cheap.** Trace which files lost it and recover what is
  cheap, so the suites stay a usable signal. This changes no behaviour, and a coverage gap hides
  real regressions.
- **Issue #1934 is read as an input only.** It asks what a community is outside Freegle's
  hosting. It changes no scope here and needs no decision.

## Open questions for Edward

- Is the combined branch still wanted beside the two PRs? Recommended: yes, but only if Edward
  wants the end to end numbers, because #639 and #1576 each already stand alone.
- May the combined branch take a post down automatically? Recommended: no, keep #639's rule: held
  posts stay held with the reason shown, because Edward ruled that automated review never
  auto-rejects.
- How long does an approved post wait before it goes live? Recommended: 20 minutes as in #639,
  because it is built and tested; the reason is shown to the poster.
- What is the most the backtest may cost? Recommended: a figure set by Edward, with the sample
  sized to fit, because without one the builder has to guess.
- How far back does the backtest go? Recommended: six months, every post that had a moderator
  decision, sampled down only to fit the cost cap.
- Should a preview of the branch be built, and may it use a real backup? Recommended: yes, for
  Edward's eyes only, with no published output, because real posts are the only honest test.
  The 2026-10-28 request is not quoted in any record found, so this is not yet agreed.
- If a preview is built, which of yesterday's decisions are reset on it? Recommended: all of one
  day, on the copy only and never production, with a filter by area in the ModTools home.

## External prerequisites

- [ ] Model budget for the backtest. Owner: Edward. Needed before task 3.
- [ ] Access to the latest backup on the build machine. Owner: Edward. Needed before tasks 2 and 3.

## Tasks

| # | Task | Depends on | Parallel track | Touches |
|---|------|-----------|----------------|---------|
| 1 | One update to #1576: merge master again with suites green, recover cheap coverage, port #639's review with one site-wide mode (a held post stays held, reason shown in ModTools), and add the one-page ModTools home list | - | A | all four trees |
| 2 | A Yesterday-style preview of the branch, gated, repeatable, for Edward only | 1 | B | docker-compose override, scripts, docs/ops |
| 3 | The backtest report and the walkthrough, with counts only and scrubbed or synthetic examples | 1, 2 | C | iznik-batch, docs, PR text |

## Acceptance

- The branch builds and all four suites pass. Coverage on the branch is no lower than at the start
  of the work, or each file that lost coverage is listed with the reason.
- An approved post goes live after the one agreed wait. A held post stays held with the reason
  shown.
- The backtest report lists, per rule question, how often automated review agreed with the
  moderator decision, and gives counts of disagreements. It contains no member data.
- A volunteer opening ModTools sees what automated review did, and one action per row.
- The preview comes up on the branch from a cold start, isolated the way Yesterday is, behind a
  gate. Screenshots and video use scrubbed or synthetic data.
- The PR header says thought experiment, do not merge, and nothing in the branch changes
  production when deployed with the mode off.

## Review burden

- PRs: 3. (1) one update to #1576 holding task 1, (2) the preview stack, (3) the backtest report
  and walkthrough. Each carries screenshots. None carries member data.
- Each UI PR carries: screenshots or a walkthrough video
- Each migration PR carries: raw production SQL in the description (the branch already carries
  the removal SQL; this adds none unless the mode switch needs a column)
- Docs page(s) to add or update, with `covers:`: none in `docs/` for a thought experiment, except
  a runbook page for the preview if it is built. The PR description is the record.

## Out of scope

- Any release, trial community, or production switch.
- The full ModTools redesign (`plans/token-burn/modtools-by-role.md`).

## Related plans

- PR #639 and PR #1576 - built on.
- `plans/active/2026-10-27-self-hosted-group-instance.md` and issue #1934 (open) - linked.
- `docker-compose.override.yesterday.yml` and `docs/ops` on Yesterday - the preview copies that
  shape.
