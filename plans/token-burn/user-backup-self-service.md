# Candidate: user backup index and self-service restore

Status: draft
Last reviewed: 2026-12-09

## Goal

Support can find which retained backup date holds a member in the state they want and ask for a
restore from ModTools, instead of a developer trying dates one at a time. A snapshot index is
built after each nightly refresh on Yesterday, exposed through the yesterday-api, with a signed
request queue that ends at a ready dump of that one member, and a ModTools lookup. The earlier
design is `plans/2026-03-30-user-backup-index-design.md` (March 2026); nothing of it is built.

## Why it qualifies

- Token-heavy because: an indexer in Laravel, signed endpoints and a queue in the Node yesterday-api (which has no tests yet) and a ModTools page. This is the weakest of the three tests: it is a few PRs on one Node file and one artisan command.
- Unattended because: once the open questions are answered, the build runs on a local Yesterday stack with a seeded backup; the route through the gateway and the secret on live are set at deploy.
- Worth it because: Support can find the right backup date for a member without a developer; weak, because a switch now takes about a minute and the number of restore requests is unknown.

## What exists today

- `plans/2026-03-30-user-backup-index-design.md` - the design: index after each restore, users active in the last 90 days, SQLite at `/data/user-snapshots.db` on a host-mounted volume, schema and retention in its section 1, endpoints in 2, queue in 3, shared-secret signing and authorisation in 4. It assumes a load of 1 to 2 hours and 90 days of snapshots, and hooks the index into `restore-backup.sh`. Nothing in it is built.
- `iznik-batch/app/Console/Commands/User/` - holds `DumpUserCommand.php` and `RestoreUserCommand.php` and no `user:index-snapshot` command (listed 2026-12-09).
- `iznik-batch/app/Console/Commands/User/RestoreUserCommand.php` - the manual restore. Since #2063 (merged 2026-11-13) it restores `users_banned` rows (line 35 and the ban handling near line 291), and it re-creates `messages_groups` rows (line 143). The restore step is a developer action.
- `yesterday/api/server.js` (lines 83 to 130) - `GET /api/backups` lists the backup files and marks each date `instant` when it is in `/data/lvm-snapshots.json`. A comment there says an instant date is a switch of about 1 minute and any other date is a full restore of 1 to 2 hours. There are no snapshot-lookup or restore-request routes. `yesterday/api` holds only `server.js`, `Dockerfile` and `package.json`: there is no test setup.
- `yesterday/scripts/nightly-refresh-lvm.sh` - the nightly path. Its header says it replaces the wipe-and-extract path in `restore-backup.sh`; it refreshes the datadir in place and takes a dated snapshot. `restore-backup.sh` in the same folder is the legacy full restore. The design hooks the index into the legacy script; the build hooks it into the nightly refresh. Whether the index can run inside the refresh's downtime window is untested.
- `yesterday/scripts/lib-yesterday-lvm.sh` - the LVM thin-snapshot library: one read-only snapshot per day, `YLVM_KEEP` ceiling of 7 days (line 21), never fewer than `YLVM_KEEP_MIN` of 2 (line 30), pruned when the thin pool fills (lines 253 to 293). `switch-backup.sh` and `setup-lvm-thin.sh` sit beside it. Today a switch to a retained date takes about 1 minute, and only up to 7 dates are kept as snapshots. How many are kept on the live host now is unknown.
- `yesterday/docker-compose.override.yml` (lines 158 and 184, comments) - the yesterday-api has no direct external access, only through the `yesterday-2fa` gateway; `yesterday/Security.md` exists. The ModTools backend has no route to it today.
- `docs/ops/domains-services-and-runbooks.md` (lines 100 to 122) - the only Yesterday text under `docs/ops`, a section with no page of its own, plus `yesterday/README.md`. Developers and the nightly freshness check use the one shared Yesterday database.
- GCS backup retention: unknown (the design says 90 days; not checked in code).
- Whether Support ever asks for restores, and how often, is unknown: no request counts were found in the repository.

## Decisions settled

- **The index holds member email and name, on Yesterday only, for 90 days of backup dates.** Never a copy of member data elsewhere. It is built from the member's own row and kept on its own volume, so it survives the nightly refresh.
- **Sequential queue.** One request at a time, because `switch-backup.sh` changes the one shared database, so two restores cannot overlap.
- **The index is the lookup from email to backup date.** The design's list of fields is the scope; nothing more is captured.

## Open questions for Edward

- Does a request end in a live restore with nobody involved, or in a ready dump that a developer applies? Recommended: the dump, because a live restore of a member cannot be undone and Support cannot check it.
- Should the index leave out email and name for members who have been forgotten, and should Support be able to request a restore of a forgotten member? Recommended: no to both. Index them with the user id only, and the restore request refuses them, because forgetting is a promise to the member.
- Is an HMAC shared secret between ModTools and yesterday-api, with Support and Admin only and 10 requests an hour per person, acceptable? Recommended: yes, it is the March design's; Yesterday has no sessions.
- May a Support request switch the shared Yesterday database to an older date? Recommended: yes for instant dates only, outside the nightly refresh window, and a request for a non-instant date stays a developer job, because a 1 to 2 hour reload takes Yesterday away from everyone.
- Ninety days of `lastaccess` for the index, or everyone? Recommended: 90 days as designed; the rare older case stays manual. Check first how long GCS keeps backups.
- Should the index also note merged and deleted accounts, so a "where did this member go" question is answerable? Recommended: yes, most support questions are that shape. It is a scope change: the design has `deleted` and `forgotten` columns but no merge field, so it needs a merged-into column and a read of the merges table.

## External prerequisites

- [ ] A route from the ModTools backend to yesterday-api through the 2FA gateway and whitelist (Edward).
- [ ] The shared secret set on live and on the Yesterday host (Edward, at deploy).

Neither is needed to build Tasks 1 to 3 against a local Yesterday stack; both are needed before Task 3 can be used. Put the live pieces in the PR Deploy sections.

## Tasks

| # | Task | Depends on | Parallel track | Touches |
|---|------|-----------|----------------|---------|
| 1 | Indexer command and schema; retention; hooked into the nightly refresh; tests on a seeded backup; docs | - | A | iznik-batch, yesterday scripts, docs |
| 2 | yesterday-api lookup by email, signed restore request, status and list; sequential queue that ends at a ready dump; first test setup for yesterday/api; docs | 1 | A | yesterday/api, docs |
| 3 | ModTools User Backup Lookup page for Support; request and status; screenshots; docs | 2 | B | iznik-nuxt3/modtools, iznik-server-go (signing proxy if needed), docs |

Job steps use `switch-backup.sh` for instant dates and leave other dates to a developer, unless the
open question on shared-database switching is answered otherwise.

## Acceptance

- After a nightly refresh, searching the index for the email of a member who was active in the last 90 days returns that backup date, with name, deleted or forgotten state, last access, role and counts of posts, chats and memberships. A member idle for over 90 days is not found. A forgotten member shows no email or name.
- The index keeps rows for 90 days of backup dates, whatever the LVM snapshots hold.
- A Support volunteer in ModTools enters an email and sees which backups hold that member and in what state.
- A request without a valid signature, older than 5 minutes, or from a member who is not Support or Admin is refused and nothing is queued.
- A valid request is queued and visible with its status. The queue processes one at a time, and the job shows done when the dump is ready.
- The only member data that leaves Yesterday is the lookup result, and, once a request is done, that one member's dump.

## Review burden

- PRs: 3
- Each UI PR carries: screenshots of the lookup page
- Each migration PR carries: none expected (SQLite on Yesterday, not production MySQL)
- Docs page(s) to add or update, with `covers:`: `docs/ops/domains-services-and-runbooks.md` (Yesterday section; add `yesterday/api/server.js` and `yesterday/scripts/` to its `covers:` in the task 1 PR); a new `docs/developers/reference` page for the index; a moderators page for Support, covers `iznik-nuxt3/modtools/pages`. Each rides in the PR that changes the behaviour.

## Out of scope

- Restoring anything other than a member account.
- Restoring a member's messages, chats or images beyond what `user:restore` already does.
- Searching by name or user id (email only).
- A live restore with nobody involved, in the first release.
- Changing how backups are taken.

## Related plans

- `plans/2026-03-30-user-backup-index-design.md` - absorbed; where it differs from this file (hook point, load time, retention) this file wins.
