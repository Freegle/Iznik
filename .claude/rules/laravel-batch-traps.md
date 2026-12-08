---
paths:
  - "iznik-batch/**/*.php"
---

# Traps in the Laravel batch code

All of these fail quietly. A green test run does not clear them.

## `Http::fake()` merges - the first stub wins

`Http::fake($closure)` does **not** replace a previous fake. It merges the callback into the
stub list and the first registered callback that returns a response wins. A test helper called a
second time with different data is therefore silently ignored, and the second run re-reads the
first feed.

The tell is a result array that makes no sense for the feed you think you sent, such as an
`updated` count when the new feed contained only an unseen id. Build the second response inside
the original closure, keyed on the request, rather than registering a second fake.

## Never put a Mailable into its own view data

`build()` doing `array_merge(['mail' => $this], $content)` so templates can call
`$mail->trackedUrl()` **segfaults the Blade renderer (exit 139) under PHP 8.4**, before any MJML
compile. The same template renders fine without the object.

Pass plain strings instead: pre-wrap tracked URLs, hand the open pixel over as a ready MJML
string, and guard with `@if(!empty($trackingPixelMjml))`.

Debugging it is its own trap - the crash looks like an MJML problem and it is not. Bisect by
rendering with and without the object. A segfault kills the process, so capture the MJML and
compile it separately to prove the compiler is fine. After template edits run
`php artisan view:clear` and remove `storage/framework/views/*.php`.

## `Schema::hasTable()` / `hasColumn()` guards rot silently

A guard that hard-codes a name becomes permanently false when a migration renames the thing, and
nothing reports it. One guard sat false for months after its table was renamed, harmless only
because the method returned an empty array on the next line anyway.

When you rename a table or column, grep for the old name in `hasTable`/`hasColumn` guards. When
you find a guard whose migration has long since shipped, delete the guard rather than leaving it.

## A dropped table cannot be restored by running migrations

If a table is missing but its create-migration is already recorded as applied, `migrate` will
never recreate it, and a `hasTable` guard inside that migration makes re-running a no-op anyway.
The symptom is a fixture load aborting part-way with the table not existing, leaving the database
half-populated.

Recreate the table explicitly, or roll the migration back before re-running it. Do not expect
`migrate` to notice.

## A migration that converts a list needs a branch for every kind of entry

A conversion of one keyword table into another had no branch for the protected entries, so
protected place and shop names were written out as live matches. Ordinary words then started
flagging posts. When a migration maps one vocabulary onto another, enumerate every category in
the source and decide what happens to each, including the ones that mean "never match".

## Adding a foreign key needs `foreign_key_checks = 0` to stay in place

MySQL 8 supports `ALGORITHM=INPLACE` for adding a FOREIGN KEY **only when the session has
`foreign_key_checks = 0`**. With checks on, the server silently downgrades the ALTER to
`ALGORITHM=COPY`, a full table rebuild, even when the referencing column is freshly added,
indexed and entirely NULL. On a large table under Galera that is an outage-shaped mistake.

For any foreign key added to a big table:

1. `SET SESSION foreign_key_checks = 0;` - safe when the column is all NULL.
2. State `ALGORITHM=INPLACE` explicitly, so anything copy-shaped refuses rather than proceeding.
3. On the production cluster, run it node by node the way index adds are run.
4. Combine index adds and foreign key adds into one ALTER so that dance happens once.

## An index hint on a shared query builder helps one caller and wrecks the other

`MessageSpatialService::qualifyingMemberships()` is deliberately shared: the reconciler
(`upsertRecentMessages`) and `stillQualifyForIndex()` must agree about what belongs in the
spatial index, and one builder is how that is guaranteed. They want opposite plans.

The reconciler scans a whole date window with no id restriction, so it wants
`FORCE INDEX (arrival)` - without it the optimiser drives from `collection`, a column with 21
distinct values, and reads 5.5M rows to keep 6%. `stillQualifyForIndex()` is handed a handful of
msgids and wants the msgid index; force `arrival` on it and every `ripple:expand` call scans the
window instead of doing a keyed lookup.

Nothing fails. Both return correct rows. One of them just quietly becomes a scan.

So the hint lives on the reconciler's own membership source, passed in as an argument, and the
shared builder stays unhinted by default. If you add a caller, decide which it is.
`MessageSpatialServiceTest` asserts that `stillQualifyForIndex` emits no `FORCE INDEX`.

The same shape applies to `IGNORE INDEX`: `NotificationExhortService` needs one because
`deleted IS NULL` matches 95% of `users`, and it is scoped to that one query for the same reason.
Either way the hint names an index, so it rots if the index is renamed - pin the name in a test.

## A schedule filter skips a fixed-time job, it does not delay it

Laravel's scheduler has no catch-up. `$event->skip()` or `->when()` answering "not now" for a
`dailyAt('04:20')` means that job does not run that day, and nothing says so. Every-minute jobs
are only delayed, which is why a filter that holds work off for a window looks harmless in
testing. The backup drain window (`App\Console\BackupDrain`) had four daily jobs inside it on
the day it was written.

When you add a window-shaped filter, list the once-a-day jobs it covers and move them out;
`BackupDrainWindowTest` does that check for the drain. When you add a `dailyAt()`, keep it out
of the window.

Check in the job's own timezone. The window is in UTC; a `->timezone('Europe/London')` job at
05:00 is 04:00 UTC in summer and 05:00 UTC in winter. The WhatJobs digest-prep sync was inside
the window for half the year while a UTC-only check said it was clear, and the first night
the drain ran it was skipped with nothing to catch it up before the digest.

## An excuse that scales with the threshold switches off the big thresholds

When a monitoring check is told to stand down for a known cause, size the stand-down by the
cause, not by the check. `BacklogCheck` first skipped "while the drain was in force, and for
one maximum age after": right for a ten-minute check, but the rippling check allows a day, so
it reported "not assessed" for the 24 hours after every window, which is always. A 45-minute
hold cannot make a row a day late, so it cannot excuse that check at all.

The rule now is that the hold excuses a backlog only once it has lasted longer than the
check's maximum age, plus a short fixed catch-up. When you add a suppression, run it against
the largest threshold that will pass through it and ask whether the cause could produce that.

## A contextual binding does not reach a `handle()` parameter

`$this->app->when(SomeCommand::class)->needs(Runner::class)->give(...)` only applies while the
container is *building* `SomeCommand`. Parameters of `handle()` are resolved by
`Container::call()` with an empty build stack, so they get the plain binding. A command that
asked for its ssh runner in `handle()` received the monitoring runner and its thirty-second
timeout, and would have reported the node unreachable every night.

Inject through the constructor, and assert in a test which runner the built command holds.

## Joining `messages_spatial` quietly means "approved only"

`messages_spatial` holds one row per post for an **approved** membership: the index job's
`removeNonApprovedMessages` pass drops everything else. So an `INNER JOIN messages_spatial`
filters to approved posts whatever the query says elsewhere.

The illustration candidate query read `mg.collection IN ('Approved', 'Pending')` and joined the
index in the same breath. The join won, so a post waiting for a moderator was never a candidate,
and nothing in the query or the logs said so. Both halves arrived together in the May migration,
so the mention of Pending never did anything until PR #1582 split the query in two.

Beware the opposite overstatement as well. A post held for a moderator mostly DID still get its
picture once approved, because its `messages_groups.arrival` moves to approval time and lands
ahead of the job's saved position. Measured on live data, held-then-approved posts ran 8.8 points
behind never-held ones before PR #1556 and 5.3 points behind after it - not the "never
illustrated" that #1556's title claims. Quote a rate here, not an absolute.

If you want a query to cover pending posts, do not reach the spatial index for them.

## A retracted rippled copy still looks Approved

Rippling removes a copy from a group by setting `messages_groups.deleted = 1`. The row keeps
`collection = 'Approved'` and its arrival time. Any query over `messages_groups` that filters on
collection or arrival but not `deleted = 0` treats that copy as live. The microvolunteering
notifier did, and asked members to review posts that were no longer on their communities; every
vote was then refused with a 403 (SR-DYS36). So did the ripple engine's poster membership
backfill, which put a poster back on a community their post had been withdrawn from on every
tick of a resumed reach (`ResumedReachTest`). The same applies in Go.

## DDL inside a test commits, and its rows leak into the rest of the suite

MySQL commits implicitly on `CREATE TABLE`, `TRUNCATE` and other DDL, so a test that runs any
of them after `DatabaseTransactions` has opened its transaction silently loses its rollback.
Every row it wrote stays committed in the test database, and a later test elsewhere in the
full suite picks them up, often through a query with no `WHERE` or `ORDER BY`. The test that
leaks passes; a test in another class fails, and only in the full suite, never filtered.

Three tests did this with a leftover `CREATE TABLE IF NOT EXISTS background_tasks` (the
migration already creates it). Tables come from migrations, never from a test; clean up with
`delete()`, not `truncate()`.

## CookieYes scan results are a snapshot, not the published state

The MCP tool `get_scan_results` reports what the scanner found and how it categorised it
**at scan time**. The AI Cookie Classifier runs a few minutes later and publishes its
placements to the banner, but the scan results never change: the 27 Sep 2026 scan still
said "Uncategorized: 3" ten minutes after the banner was publishing 0 uncategorised of 41.
No MCP tool exposes the published categories or individual cookie names.

Judge anything about categorisation on the banner script visitors actually load,
`https://cdn-cookieyes.com/client_data/<id>/script.js` (address from `get_embed_code`),
which carries `_ckyStore._categories` with a `cookies` list per slug; `other` is the
uncategorised group. `CookieYesPublishedBanner` reads it. The scan results are fine for
scan age and page counts, and as a log line.

## A copied photo hash makes a post look repeated

The content check counts how many posts used a photo's `hash` in the last day and flags a post
over the limit. A derived `messages_attachments` row that copies the original's hash (an
auto-split crop, a duplicate made for any other reason) adds to that count for the member's own
single photo. A post with one group photo cut into three crops is four of the five allowed, with
nothing in the logs. Leave `hash` empty on any row that is not a new upload.

## A schema check on the read connection can miss a table you just created

`DB::select`/`selectOne` go to the read node, and DDL done a moment earlier on the write node
may not have reached it - most of all while db2 donates the nightly 04:00 backup and lags. The
WhatJobs sync checked `information_schema` for `jobs_new.visible_cpc` that way, saw nothing on a
table the write node had just created with the index, and the add failed with 1061, stopping
the 04:40 sync that feeds the morning digest (Sentry BATCH-9V, 2026-10-10).

`Schema::hasIndex`/`hasColumn`/`getIndexes` read through `selectFromWriteConnection`; use them,
or pass `false` as the third argument to `select`, for any check that follows your own DDL.
Making the change itself tolerate "already there" is cheaper still.

`Schema::hasTable` is not on that list. It asks the read node (`Connection::scalar`, read PDO), so
`if (Schema::hasTable('x')) { delete }` skips the delete on a node that is behind, with no error. A
connection in a transaction reads from the write node, which is why a test never sees it. Ask the write
node instead: `UxExperimentExposure::tableExists()` is the example, and `UxExposureTableCheckTest` shows
how to give a test a read node that is behind.

## A blank environment variable is not the default

docker-compose writes a variable nobody set as `${NAME:-}`, which reaches the container as an
empty string. Laravel's `env('NAME', $default)` returns that "" instead of `$default`, and the
cast at the call site turns it into `0`, `0.0` or `false`. A cap of 5 became 0, `RIPPLE_ENABLED`
(default on) read as off and `FREEGLE_SRID` (default 3857) as "". Nothing errors, because 0 and
false are valid settings. It bit the earned-reach counts first, then the whole of
`config/freegle.php`.

In `config/freegle.php` read every variable through `EnvSetting::env($name, $default)`, never a
bare `env()`: blank (unset, empty or only spaces) is the default and anything else comes back as
`env()` would give it. `BlankEnvMeansDefaultTest` loads the file with every variable removed and
then blank and fails on any difference, so a bare read with a non-blank default is caught.

## A numeric LogQL filter on a label it cannot parse is an error, not a skip

`| started_ms <= 1760000000000` on a line whose `started_ms` is not a number (absent, empty, `"abc"`,
`null`, an object) does not leave the line out. It tags the line `__error__="LabelFilterErr"`, and a
metric query that meets even one tagged line comes back as an HTTP 400 for the whole query. Anyone can
post a `/clientlog` line, so one forged line was enough to stop an experiment ever being read again.

- A line filter before the numeric filter (`|= "started_ms"`) only drops lines without that text, and a
  line can carry the text in another field.
- `| __error__=""` placed **before** the numeric filter cannot help, because the filter raises the error
  itself. It has to come **straight after** it, and then the line is skipped.

`UxExperimentService::read` does both; the cost is that a browser that sends no usable `started_ms` is
left out of both arms alike. Each stage that can raise an error needs its own guard after it.

The same query can fail on **how many series it returns**. Loki refuses a metric query with 500 series or
more (`max_query_series`), and a label filled from a line has as many values as lines can be sent.
Group only by labels with a fixed set of values: capture the arm only from the experiment's own arm
names, and rewrite a free label to fixed words with `label_format` (`UxExperimentService::MAX_ARMS` and
`SERIES_PER_ARM_AND_FLOW` keep the total under the limit).

## A range query reads the window ending at a step boundary, not at the end you gave

`query_range` rounds its start **down to a multiple of the step**, counted from 1970. With a 7-day step
the evaluation lands on a Thursday at 00:00 UTC, so `count_over_time(... [7d])` asked for "the week to
Monday" read Thursday to Thursday and gave a plausible, wrong count (`ux:weekly-report`, November 2026).
Use a one-day step with the start equal to the end at a midnight, as `UxRollupService::metricOrThrow`
and `WeeklyReportCommand::frictionDetail` do, and read the last point.

The 500-series cap above also applies **inside** a query: `count(sum by (session_id) (...))` returns one
series, and is still refused once more than 500 sessions match. Treat that refusal as "more than 500"
(`lastMetricStatus` 400 with "maximum of series") rather than as Loki being down.

## Look the experiment arm up before the content is built

A mail or push that varies by an experiment arm (`UxArm::for`) is wrong in four ways that look like a
working experiment:

- **The arm has to be known before the content is built.** A mailable's constructor runs
  `getSubject()` inside `initTracking`, so reading the arm "where the subject is used" is too late for
  the subject. Look it up first and choose with `UxArm::pick($arm, ['control' => $a, 'items' => $b])`.
  `pick` builds both values for every member, so a variant that takes work or can throw is chosen with an
  `if` on the arm name, and the control lines are not edited. `UnifiedDigest::getSubject()` puts the `if` before
  them and returns, so control runs the code it always ran.
  `PushNotificationService::buildDailyNewPostsPayload()` runs its `if` after the control title and replaces that
  title for the arm `lead`. Its arm lookup, `dailyPostsTitleArm`, also builds the lead title once for a member in
  either arm, to check that the push has a lead post with a usable name, so both arms leave out the same pushes.
- **The arm must be a pure function of the member's id.** A retry rebuilds the mailable, and `rand()`
  would send the same member a different arm each time, in both the mail and the count. Never use it.
- **Expose after the tracking row exists** (`UxArm::expose($id, $name, $arm, 'email', $this->tracking->id)`),
  and only when tracking is on. The exposure points at that row, and a mail that was built and never sent is
  an exposure that cannot convert, in both arms alike.
- **Expose a push in the method that sends, before the first device is sent to, never in the one that builds the
  payload.** `buildDailyNewPostsPayload` is also called by `push:daily-posts --dry-run` and by tests, so a row written
  there counts a push that never went. An Android device shows a push the moment it arrives, so a row written after the
  loop can be later than the visit it should precede. Take the row back with `UxArm::retract` when `expose` said it
  wrote it and no device took the push. The exposure is `UxArm::expose($id, $name, $arm, 'push', intdiv(now()->getTimestamp(), 86400))`:
  one row for the member and the day, however many devices or runs.

Keep the arm name out of links, headers and `email_type`, which other code matches exactly. See
`docs/developers/reference/ux-experiments.md`, "Experiments in mail, push and the server".

## Anything that holds a chat message and releases it later must be admitted by its release time

`ChatNotificationService::getUnmailedMessages` selects replies by `chat_messages.date` inside a look-back (4 hours as scheduled, `--since`). A reply
held for longer is outside it when it is released, so the poster is never emailed, with no error. It admits a released
rippling hold by `rippling_held_replies.releasedat`, a released lockdown hold by `lockdown_holds.releasedat`, and a reply
confirmed by its sender by `chat_prompts.answered_at`. A reply held for chat review is admitted by the time of its
`Chat`/`Approved` log row, whose text ("Chat message N approved", `approveChatMessage` in Go) is matched exactly; that one
was missed until 2026-11-10, and replies a moderator approved more than four hours after they were written were never mailed.
A new way to hold a chat message needs its own line in that list and
a test like `test_released_reply_older_than_window_is_delivered_by_releasedat`.

## `processingsuccessful = 1` does not mean the poster gets the message

A message held for review (`reviewrequired = 1`) and one dropped by a block keyword (`reviewrejected = 1`) are
processed and successful too. Whatever shows one message because another was delivered must test all three, as
`ChatMessage::scopeVisible` does: `ChatProcessService::showQuestionWithReply` tested the first alone, and showed and
emailed the confirm-reply question for a reply nobody got. The same goes for anything that looks at the message before the
one being processed, as the review hold chain does: a Freegle question that sits between two messages must be skipped, or
it stands in for the held message before it.

## `u.id IN (a.col, b.col)` in a correlated subquery scans the table

`NOT EXISTS (SELECT 1 FROM users u WHERE u.id IN (cm.userid, m.fromuser) AND ...)` reads as two key
lookups. MySQL plans it as an index scan of `users` (2.96M rows, through `tnuserid`) for every outer row,
so the confirm-reply sizing query ran for over seven minutes on the read node holding the experiments lock.
Write one `NOT EXISTS ... WHERE u.id = <col>` per column: each is `eq_ref` on the primary key. Small test
tables never show the difference; `EXPLAIN` against production does.

## `GET_LOCK` works in every test and fails on the live cluster

Percona XtraDB Cluster runs with `pxc_strict_mode = ENFORCING`, which refuses `GET_LOCK` and
`RELEASE_LOCK` outright (error 1105). The test database is a single server, so the whole suite passes.
The UX experiments engine took its writer lock that way and could not start a single experiment on
production. Use `Cache::lock()`: the live cache store is the database, so it is a row in `cache_locks`,
which the cluster replicates like any other write.

## A cache lock on the split connection is never released

`DatabaseLock::release()` reads the owner back before it deletes the row, and on `mysql` that read goes
to the read host. With `wsrep_sync_wait = 0` the read node may not have the row it was just given, so
`release()` returns false, deletes nothing, and the lock stays held until it expires. The UX experiments
tick took its lock, left it held, and failed on its next lock in the same run in four hours of six on
20 October 2026; `withoutOverlapping` and `SingleInstanceLock` are the same kind of lock. Cache locks use
`mysql_write` (`config/cache.php`), which has the write host only. Anything else that writes a row and
reads it straight back to decide what to do needs the write PDO too.

## A promise that names nobody is mostly a Trash Nothing promise

A promise with no promisee is stored against the poster (`messages_promises.userid = fromuser`, and
`userid: 0` in the `message_promised` task). It reads as "promised to someone outside Freegle", and
Freegle's "Someone else" choice does make it, but in the week after 29 October 2026 it was 1,495 Trash
Nothing promises to 46 of those. Trash Nothing never says who it promised to, so the member it went to is
usually one of the repliers. The "promised to someone else" notice assumed otherwise and told that member
the item had gone, in the giver's name (Discourse 10305). Anything that tells repliers about a promise
must decide what a Trash Nothing promise naming nobody means; `handleMessagePromised` sends nothing.

## A sub-minute task with `withoutOverlapping()` runs once a minute

`everyTenSeconds()` plus `withoutOverlapping()` lists as `10s` in `schedule:list` and runs once a minute.
The scheduler's overlap lock is `FlockEventMutex` (the default `LOCK_STORE`, and what production uses): a
flock taken by the `schedule:run` process. With a repeating task in the schedule, `schedule:run` stays up
until the end of the minute, and `schedule:finish`, which runs in a different process when a background
task ends, cannot release a flock it does not hold. So every repeat finds the lock taken and is skipped
in silence. `tn:sync` was built that way and never repeated, on 5 November 2026. A sub-minute task keeps
itself one at a time with its own lock instead, as `tn:sync` does with `PreventsOverlapping`. Check a
change of cadence by running `schedule:run` for a minute and counting the starts.

## A TN post's `fromaddr` is not the username TN used, since the posts API took over

Posts ingested from the TN posts API (`GroupPostIngestionService`, live since 3 November 2026) get
`fromaddr` from `User::tnAddress()`, the account's own preferred TN address. Only posts that came by
email carry the address TN actually sent from. So "which TN username posted this" read from `messages`
gives back the account's preferred username for every recent post, whoever TN says posted it. To tie a
username to a TN user id, use email-path posts only, or ask TN with `getPost(tnpostid)`, which returns
the poster's `user_id` (older posts return 404).

## A server experiment started with the default arms shows its change to nobody

`ux:experiment create` gives the arms `control` and `b` unless `--arms` says otherwise, and `start`
checks the arms only for mail and push experiments, against `config/ux_switches.php`. A `server`
experiment is listed in Go only (`ux.ServerSwitches`), where the code shows the change to the arm it
names, such as `button` or `ad`. Started with `b`, it runs, counts members in both arms and reads as a
real result, while no member ever sees the change. Pass `--arms` with the Go list's names, and after
starting look for exposure rows in the variant arm.

## A backlog check ages a row from when it was written, not from when it started waiting

`BacklogCheck` counts rows older than its maximum age by one column, usually the row's creation
time. A row can start waiting long after that: a reply held for its sender's answer waits from the
answer (BATCH-61), and a post whose embedding an edit dropped waits from the edit (BATCH-9Z, ten
posts edited at once read as ten posts passed over for five hours). Both raised "worker stuck?"
while the worker was fine. When a row can re-enter the queue, the pending callback takes the
cutoff and leaves out the rows that re-entered after it.

## See also

- `.claude/rules/go-api-traps.md` - the same class of silent wrong answer on the Go side.
- Migrations in `iznik-batch/database/migrations/` are the single source of truth for schema.
