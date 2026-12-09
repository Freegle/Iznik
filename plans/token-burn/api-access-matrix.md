# Candidate: every Go API route says who may call it, and a test proves it

Status: draft
Last reviewed: 2026-12-09

## Goal

A table in the Go code gives every route registered in `iznik-server-go/router/routes.go` an
access class: public, signed in, the owner of the data, a moderator of that community, Support or
Admin, or a partner key. A guard test fails when a route has no entry, so a new route cannot ship
without saying who may call it. Generated tests call each route as eight kinds of caller. These
are: signed out, a member, the owner of the data, another member, a moderator of that community,
a moderator of another community, Support or Admin, and a partner key. The fixture data holds marker values in its
private fields. Each call must be refused, or the markers must be absent from the answer. Each
fault found gets a failing test first, then the fix. A later task adds field allowlists for the
response objects many routes share (user, membership, chat, team), so a new private field cannot
reach a response by accident. It is for members, whose data it protects, and for the volunteers
who answer for that data.

## Why it qualifies

- Token-heavy because: about 300 handlers (counted below) across the Go packages (the package count is
  taken in Task 1) must be read to fill the table, a fixture set built for eight kinds of caller,
  and every fault fixed with a test first.
  Part of the table is mechanical, so this is the weakest of the three tests.
- Unattended because: the inputs are the handler code, the docs and the Go suite in CI. Which routes are
  public on purpose is policy, so it is an open question below; once Edward answers, no task
  waits on him, production or a partner. Weak until then.
- Worth it because: two rounds of deep review found access faults by reading, fixed or being fixed in
  #2133 and #2136. This makes that check repeatable on every later change, for the members
  whose data is held and the volunteers who answer for it.

## What exists today

- `iznik-server-go/router/routes.go` (2,430 lines) registers routes. Counted with
  `rg -c "^\s*rg\.(Get|Post|Put|Patch|Delete)\("` (line 100 to 2249 is the loop over the `/api`
  and `/apiv2` prefixes, and no such line lies outside it): 288 (155 GET, 69 POST, 13 PUT,
  28 PATCH, 23 DELETE). 58 of those paths start with `/modtools`. Add 12 registered on three
  sub-groups in the same loop (6 `/rippling`, 4 `/config/admin`, 2 `/modtools/systemlogs`): 300
  handlers, each served under both prefixes, 600 URLs. Outside the loop: 5 `/e/d` delivery
  routes (lines 2263 to 2314), `/shortlink`, `/avatar/:name`, `/donateipn`, `/discourse_sso`, and
  4 `/amp` routes. Total 313 registrations. Both prefixes call the same handler, so the table
  has one row per method and path, not per prefix.
- Route-level middleware that decides access: 12 routes. `config.RequireSupportOrAdminMiddleware`
  (`config/config.go:51`) guards the 10 under `/rippling` and `/config/admin`
  (`routes.go:572`, `:582`). `systemlogs.RequireModeratorMiddleware` (`systemlogs/systemlogs.go:87`)
  guards 2 (`routes.go:2228`). The 4 `/amp` routes carry a CORS middleware only (`routes.go:2367`).
  `main.go:115` adds `user.NewAuthMiddleware` to everything, and it only works out who the caller
  is. So about 290 of 300 handlers check access inside the handler, or not at all.
- `iznik-server-go/user/authMiddleware.go` and `user/auth.go`: `WhoAmI` returns the caller or 0;
  `SessionUserRole` (`authMiddleware.go:188`) returns the role. `API-GUIDE.md` (lines 58 to 80,
  292 to 330) sets the pattern: 401 for no login, 403 for no right, owner and moderator checks.
- `iznik-server-go/user/authorization.go`: `IsModOfGroup`, `IsModOfAnyGroup`, `IsModOfUser`
  (line 31, a shared membership row with a Moderator or Owner role). Five callers outside the file, all in `user/user.go` (counted with a search for `IsModOfUser(` in non-test files).
- `iznik-server-go/user/partner.go:51`: `ValidatePartnerKey` looks the key up in
  `partners_keys`. It is called in 6 places (membership 2, message 3, user 1, counted by searching for
  `ValidatePartnerKey(` and leaving out the definition and the tests),
  so a partner is a real caller kind with a key in the database, and the fixture can create one.
- `iznik-server-go/test/testUtils.go`: fixture helpers for a user, a session, a persistent
  token, a group, a membership with a role, a chat room, a message and an attachment. No helper
  makes a partner key or a placement-only membership: unknown how much is needed.
- `iznik-server-go/test/` holds 317 files and 3,383 test functions (5,531 in the whole Go tree).
  No test walks the route list. Test names say nothing about which route is covered. `test/route_middleware_auth2_test.go` is the nearest thing to a guard test and it covers two routes.
- `.claude/rules/go-api-traps.md` (first entry): a helper that writes a refusal returns nil, so a
  handler can send 401 with a full body. A status-only check passes while the body leaks. The
  harness must read the body.
- Faults the two rounds found are tracked in #2133 (Go session and groups) and #2136 (Go message paths). Both PRs are open, so Task 1 marks those cases
  "covered by #2133/#2136" without waiting for them to merge, and they are not fixed again here.
  #2133 also lists three behaviour questions for Edward: they are decided there, not here.
- Lead one: a moderator-access finding is tracked in `plans/2026-10-30-pr-1935-review-findings.md` (first finding). It was still open on master on 2026-12-09, with no issue carrying it.
- Lead two: a photo finding on post edits, listed in the body of #2002 as not fixed there. Unknown whether #2133 or #2136 covers
  it: the first task checks.
- Lead three, routes that need no login: `GET /config/:key` limits itself to a short allowlist
  (`config/config.go:76`), a good model. The other public routes are not listed anywhere: unknown.
- Shared response objects: `user/user.go`, `session/session.go`, `team/team.go`,
  `chat/chatmessage.go`. An earlier search counted about 120 JSON tags for email, phone, last IP and
  similar fields. That count was not repeated here. Task 4 recounts it.

## Decisions settled

- **Both prefixes share one row.** Both call the same handler, so one row per method and path. The
  harness calls each row once under `/api` and once under `/apiv2` only for a small sample, to
  prove the two stay joined. Reason: `routes.go` loops over both with one handler list.
- **Partners are their own caller kind, with a fixture key.** `ValidatePartnerKey` makes them one in
  the code, and a fixture key row needs no outside party. Reason: `user/partner.go:51`.
- **Tests first, then fixes, in separate commits.** Edward, 2026-11-29: "test first: the commit
  with the failing test, then the commit with the fix." And, 2026-11-12: "a finding with no
  failing test is unfinished work."
- **Fixes split by effect.** Edward, 2026-11-28: a simple, safe PR, and another for fixes that
  change behaviour. As a builder rule, a fix is safe when it only refuses a call
  that its own handler comment or a docs page already says is refused, or hides a field that
  `.claude/rules/go-api-traps.md` or a docs page already calls private. Reason: a fix that is
  not that clear is a change of behaviour for someone. Anything not clearly in that class, and
  anything that changes what a caller can do in another community, goes in a "Needs a decision"
  list in the PR body and is not merged into the safe PR.
- **Round 2 PRs own their routes.** Where #2131 to #2136 fix a route, the table marks the case as
  covered by that PR. The harness skips it with the PR number, and runs it once that PR merges. Reason: Edward
  asked to combine PRs and not fix a thing twice (2026-11-12).
- **Assert on the body, not only the status.** Reason: the first entry in `.claude/rules/go-api-traps.md`.
- **Only the database-backed run counts.** Tests run on CI or the second machine, with a filter
  and each new test shown to fail (Edward, 2026-11-29 and 2026-12-07).
- **No member data in a test name, PR or fixture.** Markers are invented strings. Reason:
  standing rule on member details in GitHub.

## Open questions for Edward

- Which routes may be called with no login? Recommended: only those the web and app call signed
  out today, taken from the client code, plus `/config/:key` with its allowlist, because the guard
  needs a settled list and a wrong public entry hides a real fault. Edward answers by editing a
  list of about 20 lines that Task 1 proposes.
- Does a route that is more open than its handler comment says count as a fault or as policy?
  Recommended: a fault, listed in "Needs a decision", never fixed in the safe PR.
- Should a route with no table entry fail CI for every PR? Recommended: yes, because a guard that
  only warns is ignored, and the fix for a missing row is one line.
- May Task 4 remove a field the web does not read but a shipped app version or a partner might?
  Recommended: no. Hide only fields that the web, ModTools and partner docs do not use and that
  the mobile app source does not read; list the rest in "Needs a decision", because app releases
  lag and a removed field cannot be restored to an old build.

## External prerequisites

- [x] A fixture key for the partner caller: made inside the test database by the harness, so
  nothing outside is needed (`user/partner.go:51`).
- [x] The second machine for database-backed Go runs (Edward, 2026-11-29: "the test server"), or
  CI. Either is in hand.

## Tasks

| # | Task | Depends on | Parallel track | Touches |
|---|------|-----------|----------------|---------|
| 1 | Harness, table generated from `routes.go`, guard, the proposed public list; a docs page | - | A | iznik-server-go (router, test), docs |
| 2 | Safe fixes found by the write routes and the read routes, each with a failing test first | 1 | B | iznik-server-go |
| 3 | Fixes that change what a caller can do in another community, with a "Needs a decision" list | 1 | C | iznik-server-go |
| 4 | Field allowlists for the shared user, membership, chat and team response objects, with snapshot tests | 2 | A | iznik-server-go |

Tasks 2 and 3 run at once, in separate clones. Task 4 edits the same structs, so it starts when
Task 2 is pushed. It does not wait for Edward to answer Task 3's list, and it leaves those fields
untouched.

## Acceptance

- Every handler registered in `routes.go` has a table entry. Deleting one entry makes the guard
  fail with the route's name.
- Every public-on-purpose route is in one list, with a one-line reason, and the list is short
  enough to read in one sitting.
- The marker values appear in no answer to a caller who may not see them, and each case reads the
  body as well as the status.
- Every fault has a test that fails on master and passes after the fix, in two commits. A case
  covered by an open round 2 PR is marked with that PR number and has no second fix.
- The "Needs a decision" list names each change of behaviour, who is affected, and a recommended
  answer. None of them is in the safe PR.
- The docs page `api-access.md` lists every class, the public list and the route total, and the
  total equals what the guard counts.
- Adding an invented private field to a shared response makes CI fail with the field name.
- The PR bodies give the number of faults found, fixed and listed for a decision.

## Review burden

- PRs: 4 (Edward's reading time is the limit: 22 open PRs on 2026-12-09)
- PR 1 carries: the table generated from `routes.go`, reviewed as a diff of classes only. Edward
  reads the public-on-purpose list and the rows marked uncertain, not every row. The public list
  is a table at the top of the description, with the route counts, how they were taken, and the
  cases marked covered by other PRs.
- PR 2 carries: each fault in one line, who it hurt, and the test name.
- PR 3 carries: the "Needs a decision" list, each item with a recommendation.
- PR 4 carries: the fields removed or hidden, and the web, ModTools and mobile app source read to
  show each is unused.
- No UI, no migration, so no screenshots and no SQL.
- Docs page to add: `docs/developers/reference/api-access.md`, with `covers:` for the table file
  and the guard test.

## Out of scope

- The PHP v1 API, the Laravel batch and the front end, except where Task 4 reads client code.
- Faults that are not about who may see or change something. The deep code review owns them.
- Rate limits, fraud checks and the content check.
- Switching off any route. A route that looks unused is listed, not removed.

## Related plans

- `plans/token-burn/deep-code-review.md` - linked, not superseded. The deep code review reads areas
  by hand. Its task 4 sweeps the unread Go packages.
  This candidate is separate: it starts from the route list and leaves a table and a guard. Where
  a fault found here is already a deep-review finding, the first PR to carry it owns it.
- `plans/2026-10-30-pr-1935-review-findings.md` - linked, source of lead one.
- `plans/token-burn/modtools-by-role.md` - linked: it gives ModTools views by role. Its role names must match the table, so Task 1 reads it before fixing the classes.
