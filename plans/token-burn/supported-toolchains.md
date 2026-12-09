# Candidate: move the Go services and the batch code onto supported versions

Status: draft
Last reviewed: 2026-12-09

## Goal

The three Go services (the main API, routing and spatial), the Laravel batch code and the
operating system layer of the shared base image run on language and framework versions that
their makers still support and patch. The batch code also has a static analysis check in CI with
a baseline file that can only shrink. Up to five PRs (six if the base image layer is in scope),
merged in order within a track, so a person can decline the risky ones. No member or volunteer
sees a change. It is for Edward and whoever is on call.

## Why it qualifies

- Token-heavy because: the Go toolchain and library bumps touch three modules (899 Go files),
  and a web framework major would change handler signatures in about 165 files with their tests.
  This is weak without the Fiber major: bumps within a major are an afternoon each.
- Unattended because: the existing Go and PHP suites run in CI and judge every PR, and nothing
  needs production access or an outside party until a person deploys afterwards. One catch: the
  service images pull the base image as `:latest` after merge, so task 1 must be proved from the
  PR's own `Dockerfile.base` (see Acceptance).
- Worth it because: the public API and the mail code stop running on versions that no longer
  receive security fixes, and no member sees a change. Weak: no specific vulnerability is named
  here. If no newer supported release exists, drop the candidate and the builder says so.

## What exists today

Counts below were made on master (1b8abd8e32) on 2026-12-09.

- `Dockerfile.base` line 34-35 - comment "GO 1.23"; installs the `go1.23.0` tarball from
  go.dev. Go 1.23 left Go's support window in 2025 (the builder checks go.dev).
- `Dockerfile.base` lines 6 and 40-51 - starts from `ubuntu:22.04` and installs PHP 8.1 (fpm,
  cli and extensions) with nginx and postfix. PHP 8.1 is older than the versions its makers currently support. Which service uses this PHP layer is unknown.
- `iznik-server-go/go.mod` - `go 1.23.0`, `toolchain go1.23.12`; fiber v2.52.5, golang-jwt
  v4.5.0, sentry-go v0.29.0, go-sql-driver/mysql v1.8.1, gorm v1.31.0, x/net v0.26.0, x/text
  v0.22.0, fasthttp v1.55.0, stripe-go v82.5.1, testify v1.10.0.
- `iznik-routing-go/go.mod` - `go 1.23.12`; fiber v2.52.13, golang-jwt v4.5.2, mysql driver
  v1.8.1. No error reporting library and no gorm.
- `iznik-spatial-go/go.mod` - `go 1.23`, `toolchain go1.23.12`; fiber v2.52.5, mysql driver
  v1.8.1. No JWT library.
- The three modules disagree on the Fiber patch version (2.52.5, 2.52.13, 2.52.5) and on the JWT
  patch (4.5.0 against 4.5.2). Read from the three go.mod files.
- `iznik-routing-go/Dockerfile.test` line 1 - `FROM golang:1.23`, a second place that names the
  Go version.
- No `GOTOOLCHAIN` setting found by grep in `Dockerfile.base`, the three service Dockerfiles,
  `docker-compose.yml` or `.circleci`. The base image has Go 1.23.0 while two go.mod files ask
  for toolchain 1.23.12. Whether the build downloads the newer toolchain is unknown.
- Go file counts, by `find <dir> -name '*.go'`: server 740 (502 are `_test.go`), routing 106
  (54 tests), spatial 53 (27 tests).
- Fiber v2 importers, by `grep -rl "gofiber/fiber/v2" --include=*.go`: server 200 files, routing
  and spatial 17 together. Files that use `fiber.Ctx`: server 151 (126 not tests), routing and
  spatial 14 together. `grep -ro "fiber.Ctx"` finds 559 uses in the server. A Fiber major would
  touch about 165 files, from this count.
- Fiber middleware imported, by `grep -rhE` on the import lines: cache, compress and recover
  once each (server), cors twice (`iznik-server-go/main.go` line 19 and
  `iznik-routing-go/server.go` line 14). Whether Fiber's next major supports each is unknown
  until the builder reads its release notes.
- JWT v4 importers, by `grep -rl "golang-jwt/jwt/v4"`: server 13 files (auth, session, user,
  message, test helper), routing and spatial 2.
- sentry-go importers in the server, by `grep -rl "sentry-go"`: 11 files.
- `.github/workflows/build-base-image.yml` - builds `Dockerfile.base` and pushes
  `ghcr.io/freegle/freegle-base:latest` on a push to master that changes `Dockerfile.base`, on
  the 1st of each month, or by hand. No person has to start it. It does not run before merge, so
  CI on a PR still sees the old `:latest` unless the build uses the PR's own file.
- `iznik-server-go/Dockerfile` line 1, `iznik-routing-go/Dockerfile` line 7 and
  `iznik-spatial-go/Dockerfile` line 7 - all start from that `:latest` base image. The service
  images are not rebuilt by the base workflow. A person rebuilds and deploys them (see Review
  burden).
- `iznik-batch/composer.json` - `php ^8.2`, `laravel/framework ^12.0`, `phpunit/phpunit
  ^11.5.3`, `brianium/paratest ^7.8`, `laravel/pint ^1.24`, `sentry/sentry-laravel ^4.20`,
  `kreait/firebase-php ^8.1`.
- `iznik-batch/composer.lock` - locked laravel/framework v12.42.0, phpunit 11.5.46, paratest
  7.8.4, pint v1.26.0.
- `iznik-batch/docker/Dockerfile.base` line 11 - `FROM php:8.4-cli`.
  `iznik-batch/docker/Dockerfile` line 18 builds a Rust PHP extension (mrml) against the same
  `php:8.4-cli`, so a PHP change also means rebuilding that extension.
- `.github/workflows/build-batch-base-image.yml` - the same self-starting build for the batch
  base image, triggered by `iznik-batch/docker/Dockerfile.base`.
- Static analysis for the batch code: none found. `ls -a iznik-batch` shows no phpstan, larastan
  or psalm config, and neither tool is in `composer.json`. Pint (style only) is in require-dev.
  Whether CI runs Pint is unknown: grep of `.circleci/*.yml` and `.circleci/orb/*.yml` found
  nothing.
- Batch size, by `find -name '*.php'`: 932 files under `iznik-batch/app`, 645 `*Test.php` files
  under `iznik-batch/tests`.
- `iznik-server-go/swagger/api-docs.md` and `iznik-server-go/main.go` line 142 - the server
  produces an API description. Routing and spatial produce none that was found.
- `scripts/check-dependency-licences.mjs` and `scripts/dependency-licences.json` - the licence
  check reads go.mod and `composer.lock`, and skips Composer `packages-dev`. So a new dev-only
  analyser is not checked, but a new shipped dependency is.
- `.claude/rules/conventions.md`, "Every shipped dependency has an AGPL-compatible licence" -
  the rule a new dependency must meet.

## Decisions settled

- **Few PRs, so a person can decline the risky ones.** A builder's choice that changes no
  behaviour. Tasks 2 and 3 are stacked on task 1 because they edit the same go.mod files. Task 5
  is stacked on task 4.
- **Go target: the newest release line that Go itself still supports, at its latest patch, found
  from go.dev when the build starts.** Reason: a builder's choice that changes no behaviour for
  members. A line that is about to leave support would repeat this problem. The builder writes
  the chosen version and the date checked in the PR.
- **One Go version everywhere.** `Dockerfile.base`, the three go.mod files and
  `iznik-routing-go/Dockerfile.test` all name it. Reason: they disagree today (see above), and
  a service built on a different toolchain from the one CI tests is a silent difference.
- **No version is stated here as the latest.** The builder reads the official source for each of
  Go, Fiber, golang-jwt, sentry-go, Laravel, PHPUnit and PHP when the build starts.
- **The Fiber major is skipped unless it is released as stable.** It must also have a supported
  equivalent of every middleware used here (cache, compress, cors, recover). Reason: a
  pre-release web framework on the public API is a worse risk than the one being removed. If it
  is skipped, there is no PR for task 3: the reason goes in task 1's description, and the minor
  and patch bumps of v2 go into task 1. Whether to attempt the major at all is an open question.
- **The JWT major is its own PR.** Reason: it touches the login path (auth, session, user), and
  the tests for it are the main check. It must not hide inside a bump of many libraries.
- **The analyser starts at a level the builder picks so that the baseline is large but real.**
  The baseline file may only shrink. CI fails if a new error appears or if the baseline grows.
  Reason: a builder's choice that changes no behaviour. The level is written in the PR.
- **PHPStan and Larastan are dev-only dependencies.** Reason: `composer.json` keeps
  development tools in require-dev, and the licence check skips those. The builder still checks
  each carries an allowed licence in `scripts/dependency-licences.json`.
- **PHP stays on 8.4 unless a newer supported version builds the mrml extension and passes the
  suite.** The extension is built at `iznik-batch/docker/Dockerfile` line 18. Reason: a PHP
  change is a runtime change for the batch host and is hard to undo. The PR says which version
  it chose and why.
- **Pint is not changed.** Reason: style, not support.

## Open questions for Edward

- Attempt the Fiber major (task 3)? Recommended: no, only v2 minors, because it touches about
  165 files on the public API and the gain is small.
- Is the Ubuntu 22.04 and PHP 8.1 layer of `Dockerfile.base` in scope (task 6)? Recommended: yes,
  as its own PR, because PHP 8.1 is the oldest software here that its makers no longer patch, and Ubuntu 22.04 leaves standard support in April 2027.

## External prerequisites

- [x] Network access to go.dev, the Go module proxy, Packagist and the Fiber and Laravel release
  pages, to check current stable versions. The builder has it; `Dockerfile.base` already fetches
  from go.dev.
- [x] CI that runs the Go and batch suites on push. Present: `.circleci/orb/freegle-tests.yml`
  runs go test and artisan test (6 matches by grep).
- [ ] A person to rebuild and deploy the images after merge. Not needed to build or merge.

## Tasks

One PR each. Tasks in a track are merged in order.

| # | Task | Depends on | Parallel track | Touches |
|---|------|-----------|----------------|---------|
| 1 | Go toolchain in `Dockerfile.base`, `Dockerfile.test` and the three go.mod files, plus minor and security bumps (fiber v2, sentry-go, x/net, x/text, fasthttp, mysql driver) | - | A | Dockerfile.base, iznik-server-go, iznik-routing-go, iznik-spatial-go |
| 2 | golang-jwt v4 to the current major, in 15 files | 1 | A | iznik-server-go, iznik-routing-go |
| 3 | Fiber major, only if stable, every middleware is supported and Edward says yes. If skipped, no PR: the reason goes in task 1's description | 1 | A | iznik-server-go, iznik-routing-go, iznik-spatial-go |
| 4 | Laravel and PHPUnit (and PHP if the decision above allows) | - | B | iznik-batch |
| 5 | PHPStan with Larastan, a CI job, and a baseline file that may only shrink | 4 | B | iznik-batch, .circleci |
| 6 | Ubuntu and PHP layer of `Dockerfile.base`, only if Edward says it is in scope | 1 | A | Dockerfile.base |

Tasks 1, 2, 3 and 6 share a letter because they touch the same files and run in sequence. Tasks
4 and 5 run in a second track. Two tracks, and the Go suites are the long CI run.

## Acceptance

- Every Go and batch suite that passed on master before still passes, with the same number of
  tests. The PR states the test count before and after.
- Task 1 is proved by CI building the Go version from the PR's own `Dockerfile.base`, not from
  `:latest`. The builder states how in the PR. If that cannot be done, the PR says so and asks
  whether to merge the base image change first and test the bumps after.
- `Dockerfile.base`, all three go.mod files and `Dockerfile.test` name the same Go version, and
  that version was supported by Go when it was chosen.
- For task 3 (if built), the server's API description is identical before and after. For routing
  and spatial, the builder records a sample of responses before and after and shows they match.
- No route returns a different status code or body for the same request. The login, session and
  user tests are the check for task 2, and the PR says plainly how strong they are: they cover
  the paths in the tests, not every client.
- For task 5, CI runs the analyser, fails on a new error, and fails if the baseline file grows.
  The PR states the error count at the start.
- No new shipped dependency carries a licence outside `scripts/dependency-licences.json`.
- Where a library bump is skipped, the PR says which and why.

## Review burden

- PRs: 4 to 6 (task 3 only if Edward says yes, task 6 only if in scope).
- Each PR carries: test counts before and after; the versions chosen and the date and source
  they were checked from.
- Task 1 and 4 carry the Deploy section: merging changes `Dockerfile.base`, so the base image
  rebuilds by itself, but a person must then rebuild and deploy the three Go service images and
  the batch image. Nothing runs from the base image change alone.
- No UI, so no screenshots. No migration, so no SQL.
- Docs to update: no `docs/developers` page names a Go, Fiber or PHP version (grep of
  `docs/developers` for "go 1.", "php 8." and "fiber"). None to update unless the builder adds
  one.

## Out of scope

- Moving to a different web framework, or off Fiber.
- The Nuxt frontend and its npm dependencies.
- Raising the analyser level beyond the first one. Lowering the baseline is welcome but is not
  required here.
- Rebuilding or deploying any image. A person does that.
- Any change to what an endpoint returns.

## Related plans

- `plans/token-burn/postgresql-migration.md` - linked. It also changes the Go database code
  (gorm drivers), so the two should not both be mid-build on the same files.
- `plans/token-burn/deep-code-review.md` - linked. Same files; whichever is built second
  rebases.
