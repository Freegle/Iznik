# Candidate: a renamed field or a changed rule on one side fails a test on the other

Status: draft
Last reviewed: 2026-12-09

## Goal

Two kinds of drift stop reaching members unseen. Track A: the Go tests record the keys and types of
each endpoint's real response into committed contract files, and the frontend's API client and
store tests build their mock payloads from those files. Renaming or dropping a Go field then fails
a named frontend test. Track B: each rule that is written twice, once in Go and once in Laravel,
and is marked in a comment as mirroring the other, gets one shared file of cases that both suites
run, plus a guard that fails when a "mirrors" comment has no case file. It is for developers, and
through them for members, who today get a plausible wrong answer when the two sides disagree.

`.claude/rules` exists because of this shape. `CLAUDE.md` line 31: "They share one shape: **no
error, no warning, a plausible wrong answer.**"

## Why it qualifies

- Token-heavy because: Track A converts 84 unit specs and the Go tests behind 220 swagger paths,
  which is the larger part. Track B (11 pairs) is smaller and is weak alone.
- Unattended because: it runs on the existing Go and Vitest suites and the Laravel unit suite; no
  production, no outside party. The Go recorder needs the Go tests' database, which CI and the
  second machine have.
- Worth it because: a renamed or dropped Go field, or a rule changed on one side only, fails in CI
  instead of showing a member a blank field or a wrong answer. This is a safety net for
  developers. It adds nothing a member can see, and the first PR may find real drift to fix.

## What exists today

- `iznik-server-go/test/swagger_sync_test.go` - a pure-Go test with no database. It parses
  `router/routes.go` and `swagger/swagger.json` and checks that every registered route has a
  swagger entry and the reverse. It never looks at response bodies, so it does not catch a renamed
  field.
- `iznik-server-go/swagger/swagger.json` - 220 path entries and 311 method entries, 115
  definitions (counted with node over `paths` and `definitions`).
- `iznik-nuxt3/api/` - 65 entries. 64 are `.js` files (counted with `ls api/*.js`), of which 56
  match `*API.js`; the rest are helpers such as `bannedFailure.js` and the generated `index.js`.
- `iznik-nuxt3/api/index.generate.js` - generates `api/index.js` and `index.d.ts` from the file
  names only. It holds no response types.
- `iznik-nuxt3/tests/unit/api/` - 22 specs; `iznik-nuxt3/tests/unit/stores/` - 62 specs against 34
  store files in `iznik-nuxt3/stores/` (counted with `ls`).
- ModTools: `iznik-nuxt3/modtools/stores/` holds 17 store files and `iznik-nuxt3/tests/unit/modtools/`
  holds 1 spec plus a `utils` folder with 1 file (counted with `ls`). ModTools is thinly tested
  today, so task 3 is mostly new specs, not conversions.
- Hand-written mock payloads, counted with find and grep over `iznik-nuxt3`: 985 spec or test `.js`
  files outside `e2e` paths; 515 contain `mockResolvedValue` or `mockReturnValue`; 2,843 lines
  contain `mockResolvedValue`. In `tests/unit/api` and `tests/unit/stores`: 84 spec files (22 and
  62), 1,085 lines. A line is not always a payload (many are `mockResolvedValue()` with nothing).
- Pairs written twice (11 listed), from grep over `iznik-batch/app` and `iznik-server-go` for "mirrors", "keep
  in sync", "in step", "must match", "same rule". Many "Mirrors V1" lines point at the retired PHP
  and have no Go twin; only Go and Laravel pairs are listed.

| Laravel | Go |
|---|---|
| `iznik-batch/app/Support/NameSanitiser.php` ("keep the two in sync") | `iznik-server-go/user/namevalidation.go` |
| `iznik-batch/app/Support/ItemName.php` | `iznik-server-go/misc/itemname.go` |
| `iznik-batch/app/Services/TrashNothing/Ingestion/ClosedPostOutcome.php` | `iznik-server-go/message/message.go` (`handleOutcome`) |
| `iznik-batch/app/Services/Ripple/DistancePreferenceFilter.php` ("must stay in step") | `iznik-server-go/utils/reachcap.go`, `isochrone/message.go` |
| `iznik-batch/app/Services/UnsubscribeService.php` | `iznik-server-go/user/unsubscribe.go` |
| `iznik-batch/app/Services/Ripple/DensityService.php` | `iznik-server-go/density/density.go` |
| `iznik-batch/app/Services/PushNotificationService.php` (several) | `session.go`, `utils` notification age |
| `iznik-batch/app/Services/MessageSpatialService.php`, `ProcessBackgroundTasksCommand.php` | `message.PromisedFor` |
| `iznik-batch/app/Services/Ux/UxArm.php` | `iznik-server-go/ux/serverarm.go` |
| `iznik-batch/app/Services/AuthorityStatsService.php` | `iznik-server-go/authority/authority.go` |
| `iznik-batch/config/freegle.php` mail section | `iznik-server-go/user/namevalidation.go:276` (official address list) |

- Existing partial guards, so the pairs are not all unguarded. `scripts/check-unsubscribe-categories.mjs`
  diffs the PHP and Go unsubscribe lists from the host, because neither test container sees the
  other tree; the Go test `TestUnsubscribeTypesMatchBatch` (`iznik-server-go/test/unsubscribe_test.go:242`)
  only pins the Go list as a string. `iznik-server-go/density/density_test.go:16` copies the PHP
  band cases by hand.
- `iznik-batch/app/Support/EnvSetting.php:10-13` and `tests/Unit/Support/EnvSettingTest.php` say the
  Go API applies the same rule in `iznik-server-go/utils/autoapprovetrial.go` and that "the Go
  table test" must be kept in step. That file does not exist on master, and grep finds no
  `EnvSwitch` in Go. So this pair has no Go side to test today. Unknown: when it was removed.
- `iznik-server-go/reachqueue/` (package header) and `ReachMemberQueueService.php` both write one
  shared table. That is a shared table, not a rule written twice, so it is not a pair here.
- No file of cases is shared between a Go test and a PHP test anywhere. `iznik-batch/tests/fixtures/`
  holds partner and vendor JSON only.
- `docker-compose.yml:822` builds apiv2 with context `./iznik-server-go`, and batch mounts
  `./iznik-batch`. Each test container sees only its own tree.

## Decisions settled

- **Keep both implementations and test them; do not make batch call the Go API.** The code states
  why: `UnsubscribeService.php` and `unsubscribe.go` say apiv2 and batch-prod run on different
  hosts and neither can call the other.
- **Contract files hold keys and types only, never values.** The repository is public and rows come
  from test data; keys and types carry what a rename needs. Reason: the public-repository rule (no
  personal data) and `.claude/rules/conventions.md`; it cannot catch a changed value or enum, and
  that is accepted.
- **Do not convert the frontend to TypeScript here.** See the exclusions section.
- **A shared case file is two committed copies, one under `iznik-server-go/` and one under
  `iznik-batch/`, with a host-side guard in the style of `scripts/check-unsubscribe-categories.mjs`
  that fails when they differ.** Reason: each container sees only its own tree
  (`docker-compose.yml:822`); mounting a shared folder would change the compose files and the
  CircleCI orb, and the guard has a working precedent in the repository.
- **A found drift is fixed in the PR that finds it, as its own commit after the failing test.**
  Edward 2026-11-29: "test first: the commit with the failing test, then the commit with the fix."
  A fix that changes behaviour for members goes in a "Needs a decision" list (his ruling of
  2026-11-28).

## Open questions for Edward

- Commit the contract files, or generate them in CI? Recommended: commit, so an API change shows as
  a diff in review and the frontend tests need no Go build.
- Cover ModTools endpoints too (task 3)? Recommended: yes, because the Go user and chat packages
  feed both. Task 3 runs only if the answer is yes.
- Is the post-moderation trial read by the Go API any more? Recommended: no (the Go file is gone
  and grep finds no reader), so remove the stale comments in `EnvSetting.php` and
  `EnvSettingTest.php` and keep no Go case.
- A frontend mock whose endpoint has no Go test: how far to go? Recommended: add the Go test only
  for endpoints a frontend spec already mocks, so task 2 stays bounded. The count of the 64 clients
  without a Go test is unknown until the build lists them.

## External prerequisites

- [x] The Go suite needs its database: CI runs it (`.circleci/orb/freegle-tests.yml`, Go job). The
  Go recorder runs in CI or on the second machine (Edward 2026-11-29: database-backed runs go on
  the test server).
- [x] Laravel unit tests for the pure rules need no database.
- [x] Nothing from outside parties.

## Tasks

One PR each. Task 1 needs nothing but the Laravel unit suite, so it starts the run.

| # | Task | Depends on | Parallel track | Touches |
|---|------|-----------|----------------|---------|
| 1 | Shared case files for the rules written twice (names, item names, density bands, unsubscribe types, distance cap, then the rules that need a database: outcome handling, promised-for, push work total), run by both suites, with the guard for "mirrors" comments | - | B | iznik-batch, iznik-server-go, scripts |
| 2 | Go recorder that writes keys and types per endpoint to committed contract files, a guard that fails when a response differs from its file, and the member-page API client and store specs moved onto those files | - | A | iznik-server-go, iznik-nuxt3 |
| 3 | The same for ModTools, and a guard that fails on a hand-written payload for an endpoint with a contract. Only if the ModTools open question is answered yes | 2 | A | iznik-nuxt3, iznik-server-go |

Tracks A and B touch different trees and run at the same time.

## Acceptance

- Task 1: altering one case in a shared file, and altering one side's rule, each fail the other
  suite or the guard. The PR shows both.
- Task 1: a new "mirrors" comment with no case file fails the guard. A comment about the retired V1
  PHP is excluded by name, so the guard does not demand cases for code that is gone.
- Task 2: renaming one `json` tag, dropping one field, or changing one type each fails the Go
  contract guard, and passes again on revert.
- Task 2: the same three changes each fail a named frontend spec, and pass again on revert.
- Every drift found is listed in its PR with its fix or its "Needs a decision" entry.
- Contract files contain no values from rows.

## Review burden

- PRs: 3. 1: shared case files and guard (Track B). 2: contract recorder and guard, with the
  member-page specs moved (Track A). 3: ModTools (only if question 2 is yes).
- Each PR carries: a break-it demonstration, the mutation and the test that fails, as text.
- No UI PR and no migration PR. Docs: update `docs/developers/reference/unsubscribe.md` (it
  `covers:` the check script), and add one developer page on contract files and case files with
  `covers:` for the folders it names.

## Out of scope

- Converting the frontend to TypeScript. It would touch every api, store and composable file and
  collide with the 22 open PRs. Contract files give the same protection for the tests without it.
- Generating a client from `swagger.json`. The swagger file holds routes; this work records real
  responses.
- Rules that mirror the retired V1 PHP, which has no second copy to test.

## Related plans

- `plans/token-burn/deep-code-review.md` - linked: a drift found here may already be a finding there.
