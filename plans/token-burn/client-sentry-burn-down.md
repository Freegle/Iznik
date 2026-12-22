# Candidate: every browser and app error in Sentry is fixed with a test, or shown to be noise

Status: draft
Last reviewed: 2026-12-09

## Goal

Every open Sentry issue from the member site, the app and ModTools ends in one of three ways. It
gets a test that reproduces it and a fix. Or it gets a filter, with a test that shows the filter
matches that noise and nothing else. Or it gets diagnostics added, or is left open with what was
tried. The server side was done this way in #2105 and #2130, and the first browser filters in
#2042. The remaining browser issues were not. #2042 already covers local and CI stacks, the app
labelled `production`, errors thrown inside Google sign-in, ad scripts, browser extensions and
Facebook's in-app bridge, Microsoft's link scanner, ad video aborts, Safari "Load failed" for
third-party hosts, and failed API calls nobody can act on. The build does not redo those. It is
for members and volunteers on the site, the app and ModTools, and for whoever reads Sentry: a
new issue should again mean something.

## Why it qualifies

- Token-heavy because: each issue means reading a stack and finding the component or filter rule
  it comes from. Then comes a reproducing test and a fix, across 606 component specs under
  `iznik-nuxt3/tests/unit/components` (counted with find), plus the composable, page and store
  specs. The count of issues is unknown (below): if it is near 80 this is weeks of debugging, and
  if it is a handful of causes it may be one or two PRs of noise filters. The size is a guess until the export.
- Unattended because: once the export is in hand (a prerequisite, held by Edward or a session
  with the token) no task needs Sentry, production or a person. This test is weak for causes that
  only make sense with a live event or a real device: those end as diagnostics or "left open",
  and the monitor (monitor-fsm) is not fit to take over that part (Edward, 2026-09-27).
- Worth it because: volunteers and developers who read Sentry see new issues that mean something
  again, and any real fault that breaks a page for some members is found and fixed; the amount of
  real fault is unknown until the export, so this test is probable, not proven.

## What exists today

Each line names a file opened on master (1b8abd8e32).

- `docs/developers/reference/sentry.md` - what belongs in Sentry, a table of where each kind of
  event goes, where the client filters live, and "Working an issue" (four steps: read the
  breadcrumbs, check who it affects, decide fix or add diagnostics or prove it is not ours, resolve
  once live). It says every filter rule carries its Sentry issue and the evidence it is not ours,
  and that issues quiet for two weeks can be resolved in bulk.
- `iznik-nuxt3/plugins/sentry.client.ts` (501 lines) - `Sentry.init` with 17 `ignoreErrors`
  entries (counted by eye), `beforeSend` and `beforeSendTransaction`. `beforeSend` drops events
  during unload, per `applyApiFailurePolicy`, per `suppressSentryEvent`, per `thrownByThirdParty`,
  ModTools 401s, four crawler user agents, headless Chrome and two Vue unmount errors. It reads
  `config.public.SENTRY_DSN`, so a build with no DSN sends nothing.
- `iznik-nuxt3/composables/useSuppressException.js` (204 lines) - the rules that read frames:
  `thrownByThirdParty`, `suppressSentryEvent`, `isLocalStack`.
- `iznik-nuxt3/plugins/leafletTooltipGuard.client.js` - a guard added in #2042 for a map tooltip
  fault, with `tests/unit/plugins/leafletTooltipGuard.spec.js`.
- `iznik-nuxt3/composables/useApiFailurePolicy.js` - decides which failed API calls are reported.
  Its spec is `tests/unit/composables/useApiFailurePolicy.spec.js`.
- `iznik-nuxt3/tests/unit/plugins/sentry.client.spec.js` (11 tests) and
  `tests/unit/composables/useSuppressException.spec.js` (43 tests, counted with grep for `it(`) -
  the existing proof for the filters. New filters extend these.
- `iznik-nuxt3/config.js` lines 98-106 and 5-24 - two DSNs: `SENTRY_DSN` (commented "nuxt3 (web)")
  and `SENTRY_DSN_MT` for ModTools; and `sentryEnvironment`, which labels store builds
  (`APP_ENV=production`) as `production` and other app builds `dev`. The app shares the web DSN
  (`nuxt.config.ts` line 424 selects only on `IS_MT`) and is told apart by environment. Two
  projects: web and ModTools.
- `iznik-nuxt3/composables/useClientLog.js` - the Loki route for measurements, so a "noise" issue
  that is really a rate can be moved there instead of dropped.
- `monitor-fsm/src/actions/index.ts` lines 2417-2440 - the monitor's `check_sentry` asks for
  `is:unresolved` on the `nuxt3` and `go` projects only and keeps the first 10. It does not read
  ModTools, and it is not an export. The reason the real count is unknown.
- `.env.example` lines 91-94 and `monitor-fsm/README.md` line 257 - the setting is
  `SENTRY_AUTH_TOKEN`, held in a developer's local `.env`. Whether that token can only read, and
  whether it can see both projects: unknown. `iznik-nuxt3/config.js` line 102 passes it to the
  build, so it is at least a build-time token; whether it can write: unknown.
- `iznik-nuxt3/tests/unit/modtools/` - ModTools has its own unit test folder, so a ModTools
  reproduction has a place to go.
- Count of open client issues: unknown. Edward reported on 2026-12-08 that there were "at least 80"
  client issues in the last 7 days, with the query capped at 100. `docs/developers/reference/
  sentry.md` gave 2,200 open issues of all kinds in November 2026, before the first clean-up
  (#2042). Nothing in the repository holds a client count.
- Precedent: #2042 (six Sentry PRs in one; each filter row gives the issue, the evidence and
  event counts), #2105 (eight real or false server alarms) and #2130 (seven issues, with "11
  Laravel and 3 Go tests fail with the fixes removed"). All three put the resolve step in a
  Deploy list. Read with `gh pr view`.

## Decisions settled

- **Every fix has a test that fails without it.** Edward, 2026-11-28: "you shouldn't be making
  fixes without tests". And 2026-11-12: "a finding with no failing test is unfinished work". Test
  commit first, then the fix commit (2026-11-29).
- **A filter needs a test showing what it matches and what it does not.** `docs/developers/
  reference/sentry.md`: "A rule without that evidence is how a real fault gets hidden". The
  existing rules test a real stack shape and a look-alike that must still be reported.
- **An issue that cannot be reproduced gets diagnostics added** (`docs/developers/reference/
  sentry.md`, Working an issue, step 3). It is never filtered without the evidence that it is not
  ours. Whether "left open with what was tried" may also be an end is an open question below.
- **The export stays outside the repository, and is reduced before a model reads it.** A stack
  or a URL can hold a member's details. It keeps only short id, title, frames in our code,
  counts, release, environment and URL host: no user, IP, full URL or breadcrumb text (Edward's
  standing rule: no member details in GitHub). PRs and the plan name issues by short id only (for
  example NUXT3-D7B), as `sentry.md` does.
- **Resolving issues in Sentry is a person's step after deploy.** It goes in each PR's Deploy
  section, as in #2130. `sentry.md` step 4 says resolve once live, so a regression reopens.
- **Four PRs, grouped by safe versus behaviour-changing, not by surface or issue.** Noise filters (A), safe and then behaviour-changing fixes with a Needs a decision list (B, in sequence), and ModTools faults (C, only if it has real faults). Edward has 22 open PRs to read on 2026-12-09, and he
  asked for safe and behaviour fixes apart (2026-11-28). Tasks 2 and 3 share files, so they run in
  sequence. App-only faults fold into B or C, grouped by environment.
- **Local test runs are filtered and prove each new test can fail** (Edward, 2026-12-07); CI runs
  the full suites.

## Open questions for Edward

- May the build session resolve issues in Sentry itself, with a write token? Recommended: no.
  Keep it a person's step in the Deploy list, as in #2130, because a regression must reopen the
  issue and a person should see that.
- Which issues are in scope: all unresolved, or only those seen in the last 14 days? Recommended:
  the last 14 days, because `sentry.md` says issues quiet for two weeks are bulk-resolved.
- Do we fix faults that only occur in browsers or WebViews we do not support? Recommended: no;
  filter them only with the evidence `sentry.md` asks for, otherwise leave them open, because each
  costs a PR line and members on them are few. Which minimum versions count as supported:
  unknown, Edward to name.
- If the export shows more than 40 real faults, may the build fix the 40 with most events and
  list the rest in the PR, saying how many were left? Recommended: yes, 40, because Edward cannot
  review dozens of unrelated fixes in one PR.
- May an issue that cannot be reproduced, and where no useful diagnostic can be added, be left
  open with what was tried? Recommended: yes, because filtering it would hide a fault we could not
  understand.

## External prerequisites

- [ ] An export of unresolved client issues (short id, title, frames in our code, counts,
  release, environment, URL host; nothing else) held outside the repository, made by Edward or a
  session with the token, before the build. Pages past the 100 limit.
- [ ] A Sentry token that reads issues and events for the web and ModTools projects, if the
  export is made by a session. The setting `SENTRY_AUTH_TOKEN` exists in a developer's local
  `.env`; its scope is unknown. Edward, before the export. The value never enters a file or PR.

## Tasks

One PR each. Tasks 2 and 3 are both on track B (components and stores), so they run in sequence; A and C touch different code.

| # | Task | Depends on | Parallel track | Touches |
|---|------|-----------|----------------|---------|
| 1 | Noise: filters with proof, plus issues that are really rates moved to the Loki log. States how many issues and how many causes the export held. | export | A | plugins/sentry.client.ts, composables/useSuppressException.js, their specs, docs/developers/reference/sentry.md |
| 2 | Safe fixes: reproduction test, then fix, for each real fault in member pages, stores and the app, grouped by environment. | export | B | iznik-nuxt3 components, stores, composables |
| 3 | Behaviour-changing fixes, with a Needs a decision list. | 2 | B | iznik-nuxt3 components, stores, composables |
| 4 | ModTools faults: the same, only if the export has real ones. | export | C | iznik-nuxt3/modtools |

Each PR lists, per issue: short id, which end it got, the failing test, and the fix or filter.

## Acceptance

- The PR body gives the export's issue count and cause count, and each short id is in one table
  row.
- Each fix has a test that fails on the commit before the fix and passes after; the PR shows both.
- Each filter has a test with a real event shape that it drops, and one look-alike from our code
  that it keeps.
- The "left open" list says what was tried for each issue.
- Each PR's Deploy section lists the issues to resolve in Sentry once live, and after how long a
  quiet period.
- No stack, URL or member detail is in a PR, a test fixture or a commit message.
- After deploy, the number of new client issues in a quiet week is zero to a few, against the
  figure recorded in task 1.

## Review burden

- PRs: 3 to 4 (task 4 only if ModTools has real faults). Edward reads the tables first, then the
  tests.
- Each PR carries: the issue table (short id, cause, end), the failing-test evidence, a Needs a
  decision list for any behaviour change, and the Deploy section.
- If the export shows more than 40 real faults, the build fixes the 40 with most events and lists
  the rest in the PR, saying how many were left (cap awaiting Edward's answer).
- Each UI PR carries a screenshot.
- Migration PRs: none.
- Docs page to update, with `covers:`: `docs/developers/reference/sentry.md`, which already covers
  `iznik-nuxt3/plugins/sentry.client.ts` and `iznik-nuxt3/composables/useSuppressException.js`.

## Out of scope

- The server side (Go and batch), done in #2105 and #2130. The TrashNothing rename fault fixed in #2122.
- Resolving issues in Sentry, which waits for deploy and is a person's step.
- Changing what Sentry is for or adding alert rules.
- Anything that needs a real device or a live session to understand: it gets diagnostics or is
  left open.

## Related plans

- `docs/developers/reference/sentry.md` - linked: the rules this work follows and updates.
- None in `plans/`. The server-side precedent is #2105 and #2130; the first browser filters are
  #2042.
