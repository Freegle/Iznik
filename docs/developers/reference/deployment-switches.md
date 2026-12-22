---
last_reviewed: 2026-12-19
owner: Freegle dev team
covers:
  - iznik-batch/app/Support/EnvSetting.php
  - iznik-batch/tests/Unit/Config/BlankEnvMeansDefaultTest.php
  - iznik-batch/config/freegle.php
  - iznik-batch/app/Services/Ux/UxPromptService.php
  - iznik-batch/routes/console.php
  - iznik-batch/app/Console/Commands/Queue/ProcessBackgroundTasksCommand.php
  - iznik-batch/app/Mail/Session/LoginLinkMail.php
  - iznik-batch/resources/views/emails/mjml/session/login-link.blade.php
  - iznik-batch/app/Mail/Traits/TrackableEmail.php
  - iznik-batch/app/Mail/Traits/FeatureFlags.php
  - iznik-batch/tests/Unit/Mail/UnsubscribeCategoryCoverageTest.php
  - iznik-batch/tests/Unit/Console/ScheduleProfileTest.php
  - iznik-batch/tests/Fixtures/console.deployment.php
  - iznik-batch/database/migrations/2026_09_06_000001_add_agreement_columns_to_messages_promises.php
  - iznik-server-go/message/messageOutcome.go
  - iznik-server-go/test/message_agreement_test.go
  - iznik-server-go/utils/autoapprovetrial.go
  - iznik-server-go/utils/envsetting.go
  - iznik-nuxt3/eslint.config.mjs
  - .env.background.example
  - iznik-batch/app/Support/EnvSetting.php
  - iznik-batch/app/Services/Automod/AutomodService.php
  - iznik-batch/app/Console/Commands/Monitor/AutomodHealthCommand.php
  - automod/src/backend.js
  - automod/src/server.js
  - iznik-batch/app/Services/Ux/UxExperimentService.php
---

# Deployment switches

Freegle's code is also the base for other, separate services (the first is a garden-sharing
site, built as a Nuxt layer on top of `iznik-nuxt3` with its own database and its own copy
of the Go API and the batch jobs). A separate service like that wants to keep pulling
Freegle's fixes and improvements. It can only do that cheaply if it never has to edit the
files it shares with Freegle.

So the things such a service needs to do differently are **switches in the shared code**,
not edits to it. Every switch here defaults to how Freegle already behaves. Leave them all
unset and nothing changes. A deployment sets the ones it needs in its environment, keeps
its own code in files Freegle does not ship, and merges from Freegle whenever it likes.

## The switches

All of these are read through `config('freegle.*')`, so they are set with environment
variables like every other Freegle setting.

| Setting | Env var | Freegle default | What it changes when set |
|---|---|---|---|
| `auth.passwordless` | `FREEGLE_PASSWORDLESS_LOGIN` | `false` | A "forgot password" request sends a **sign-in link** email (`LoginLinkMail`) instead of the "set a new password" one. |
| `auth.login_link_path` | `FREEGLE_LOGIN_LINK_PATH` | `/` | Where that sign-in link lands on the site. The page there must consume `?u=&k=` to sign the member in; the root app already does. |
| `freebie_alerts.api_key`, `yeybu.api_key` | `FREEBIE_ALERTS_KEY`, `YEYBU_KEY` | blank | Set, approved Offers are pushed to that partner's post feed (see [partner-integrations.md](partner-integrations.md)). Blank, nothing is sent, so a separate deployment never pushes its posts as Freegle's. |
| `mail.tracking_enabled` | `FREEGLE_MAIL_TRACKING_ENABLED` | `true` | Off, no `email_tracking` row is written and every tracked link, image and pixel helper returns the plain destination. For a deployment whose API does not serve the tracking redirect and pixel. |
| `mail.enabled_types` | `FREEGLE_MAIL_ENABLED_TYPES` | (as before) | New: a `*` in the list enables every type, so a deployment with its own mailables need not re-list Freegle's whole catalogue. |
| `mail.relay_logs.enabled` | `FREEGLE_MAIL_RELAY_LOGS_ENABLED` | `true` | Off, or with no relay host set, nothing reads the outbound relay's maillog into `logs_emails` and the job is not even scheduled. A deployment whose relay it cannot reach - and any dev or CI environment - wants this off. |
| `mail.relay_logs.host` | `FREEGLE_MAIL_RELAY_LOGS_HOST` | falls back to `FREEGLE_MAIL_DEFERRALS_HOST` | The ssh target for that read. It defaults to the deferral probe's target because it is the same relay and the same restricted account; set it only if they differ. Empty disables the job. |
| `mail.relay_logs.ssh_key` | `FREEGLE_MAIL_RELAY_LOGS_SSH_KEY` | falls back to `FREEGLE_MAIL_DEFERRALS_SSH_KEY` | The key for that read, defaulting to the deferral probe's restricted one. Reading a log file needs no more rights than that account already has, so it deliberately does not use the monitoring key. |
| `mail.relay_queue.min_queued` | `FREEGLE_MAIL_RELAY_QUEUE_MIN` | `25` | How many messages a recipient domain needs in the relay queue before the delayed view shows it. Lower and every paced provider is listed permanently, because a sending address on a rate delay always has something queued. |
| `mail.relay_queue.min_age_minutes` | `FREEGLE_MAIL_RELAY_QUEUE_MIN_AGE` | `120` | The other way a domain earns a row. A handful of messages stuck for a day never reaches the size threshold and is the shape nobody notices, so age qualifies on its own. |
| `mail.relay_queue.max_rows` | `FREEGLE_MAIL_RELAY_QUEUE_MAX_ROWS` | `500` | Most rows kept. An estate-wide episode names thousands of domains; the worst are kept and the rest dropped. |
| `ai_images.gemini_api_key`, `ai_images.clean_model` | `GOOGLE_GEMINI_API_KEY`, `AI_IMAGE_CLEAN_MODEL` | blank, `gemini-3.5-flash-lite` | With a key, `messages:clean-items` works out each post's item, and AI item pictures, matched posts and search use it (see [message-items.md](message-items.md)). Blank, nothing is cleaned and all three behave as before. The model is fixed because the results were measured on it. |
| `autosplit.mode`, `autosplit.model`, `autosplit.window_minutes`, `autosplit.max_photos` | `AUTOSPLIT_MODE`, `AUTOSPLIT_MODEL`, `AUTOSPLIT_WINDOW_MINUTES`, `AUTOSPLIT_MAX_PHOTOS` | `off`, `gemini-3.8-flash`, `120`, `8` | `on` turns new posts of several items into item lists, photos included; `shadow` records what it would do in `messages_autosplit` without changing posts; anything else is off. It also needs `GOOGLE_GEMINI_API_KEY`. The model is fixed because the prompts were backtested on it. See [auto-split.md](auto-split.md). |
| `schedule.profile` | `FREEGLE_SCHEDULE_PROFILE` | `full` | `overlay-only` runs nothing from `routes/console.php` except what the overlay file below schedules. Any other value behaves as `full`, so a typo can never quietly stop the schedule. |
| `schedule.overlay` | `FREEGLE_SCHEDULE_OVERLAY` | `routes/console.deployment.php` | A schedule file loaded **if it exists** (relative to the app root, or absolute). Freegle ships none. A deployment puts its own jobs there. |
| `autoapprove.enabled`, `autoapprove.trial_group_ids` | `FREEGLE_AUTOAPPROVE_ENABLED`, `FREEGLE_AUTOAPPROVE_TRIAL_GROUPS` | `false`, empty | The approve-mode communities: the comma-separated list, or every community when the switch is on. There a post automated review approves publishes itself after the wait (`messages:auto-approve-clean`). **These two and the shadow list are fixed when each container is created, by both the Go API (the countdown, the Check queue, what moderators see) and the batch container (what actually publishes). Change them in both environments and recreate both together** (`docker compose up -d <service>`; a plain restart keeps the old environment); one recreated without the other shows a countdown the cron never honours, or publishes posts no countdown announced. See [../../moderators/post-moderation.md](../../moderators/post-moderation.md). |
| `automod.shadow_group_ids` | `FREEGLE_AUTOMOD_SHADOW_GROUPS` | empty | Comma-separated community ids where automated review runs every minute (`messages:automod`) and records its decision without acting on it. Shadow wins: a community in this list stays shadow even when it is also in the approve list or `FREEGLE_AUTOAPPROVE_ENABLED` is on, so the global switch can never silently promote a community still being watched (`AutomodMode`). Neither list set, the command does nothing. |
| `automod.url` | `AUTOMOD_URL` | `http://automod:8090` | The internal automated review service. Unreachable, every review is recorded as unavailable and the post waits for a moderator, so nothing publishes by default. `monitor:automod-health` (every 15 minutes) fails, and so reaches Sentry, when a post has waited behind an unavailable review for a quarter of an hour or through three tries, or an approve-mode post is past the delay with no decision at all. |
| `automod.timeout` | `AUTOMOD_TIMEOUT` | `60` | Seconds to wait for one decision; blank, zero or anything that is not a positive whole number means 60. One call answers every question about a post, and the frontier model takes 10 to 20 seconds. The service is told to stop two seconds before this (`deadline_ms`) and answers with a hold and the reason. A review that still does not come back in time is recorded as unavailable, which leaves the post waiting for a moderator, and is tried again after five minutes. A service that says it is busy (503) is different: nothing is written and the post is tried again on the next run. A run of `messages:automod` stops taking posts when its time budget is spent (`RUN_BUDGET_SECONDS`, 40 seconds) or after three reviews in a row get no answer (`MAX_CONSECUTIVE_FAILURES`), and the next minute carries on, so a slow model builds a visible backlog (the per-run Loki line's `candidates_waiting`) rather than overlapping runs. |
| `autoapprove.delay_minutes`, `autoapprove.danger_log_days` | `FREEGLE_AUTOAPPROVE_DELAY_MINUTES`, `FREEGLE_AUTOAPPROVE_DANGER_LOG_DAYS` | `20`, `90` | Blank or zero means the default, because docker-compose passes an unset variable as an empty string. The wait runs from the later of the post's arrival and its decision, so a decision that lands late still gives moderators the full window. |
| `autoapprove.max_per_run` | `FREEGLE_AUTOAPPROVE_MAX_PER_RUN` | `20` | The most posts one run of `messages:auto-approve-clean` publishes. When many fall due at once (a community moving from shadow to approve, an outage ending) they go out over several minutes instead of all together. Blank or zero means 20. |
| `autoapprove.quality_check_percent` | `FREEGLE_AUTOAPPROVE_QUALITY_CHECK_PCT` | `0` | Share of approved posts held back in Pending for a moderator's verdict, decided (and stamped on the copy) the moment automated review records the approve, so the card can say so. The 48-hour sweep remains the backstop for a sample nobody looks at. A whole number from 0 to 100; blank, a typo or anything else means 0 (no sample), and more than 100 means 100. |
| `ripple.earned_reach_enabled` | `RIPPLE_EARNED_REACH_ENABLED` | `false` | The earned-reach gate on rippling (hold, then spread earned by clean exposure; [rippling-algorithm.md](rippling-algorithm.md) §5). It applies only to a post on an approve-mode community that published itself, so outside the trial it changes nothing even when on. |
| `ripple.autoapprove_hold_seconds` | `RIPPLE_AUTOAPPROVE_HOLD_SECONDS` | `3600` | With the gate on, how old a post that published itself must be before it may start rippling. A moderator's approve or check lifts the hold. `0` turns the hold off. Leave the variable unset to get the default. |
| `ripple.clean_views_per_group` | `RIPPLE_CLEAN_VIEWS_PER_GROUP` | `5` | With the gate on, how many different members other than the poster must have seen a post that published itself, with nobody flagging it, for each community it would then be on. A member's report to the moderators, or a microvolunteer's Reject, pauses further spread until a moderator looks. `0` turns the cap off. Leave the variable unset to get the default. |
| `ripple.rippled_in_pending_hours` | `RIPPLE_RIPPLED_IN_PENDING_HOURS` | `0` | Hours a rippled-in copy, already approved on its origin community, waits in the receiving community's Pending queue before it is approved there. `0` approves it the moment it ripples in. The ModTools countdown on such a copy reads the same figure (`iznik-server-go/message/autoapproveat.go`), so set it in the Go environment too. |
| `cookieyes.enabled` | `COOKIEYES_ENABLED` | `true` | Off, the weekly `cookieyes:check` is not scheduled. For a deployment with no CookieYes account, which would otherwise fail and email every week. See [cookieyes-watchdog.md](cookieyes-watchdog.md). |
| `google.search_console_enabled` | `GOOGLE_SEARCH_CONSOLE_CHECK_ENABLED` | `true` | Off, the weekly `google:search-console-check` is not scheduled. See [google-housekeeping.md](google-housekeeping.md). |
| `google.ads_enabled` | `GOOGLE_ADS_CHECK_ENABLED` | `true` | Off, the weekly `google:ads-check` is not scheduled. See [google-housekeeping.md](google-housekeeping.md). |
| `image_store.enabled` | `IMAGE_STORE_ENABLED` | `false` | On, `images:push-spool` runs every minute, moving completed tusd uploads from the local spool to the `images` S3 disk. Off, uploads stay in the spool and are served from there, which is how a deployment without a bucket runs. Turn on only after `images:object-store-check` passes; see [the runbook](../../ops/runbooks/images-to-object-storage.md). |
| `azure_archive.enabled` | `AZURE_ARCHIVE_ENABLED` | `false` | On, `azure-archive:copy` runs every 15 minutes, copying V1's archived images from Azure into the images bucket, but only as far as the free Azure egress allows, which it reads from Azure with the `AZURE_ARCHIVE_TENANT_ID` app. Freegle-only: a deployment has no Azure archive and leaves it off. The hourly `azure-archive:status --report` runs whenever that app is set up, copy or no copy. See [the runbook](../../ops/runbooks/azure-archive-migration.md). |
| `browse_window.grow_from` | `BROWSE_WINDOW_GROW_FROM` | `2026-12-09` | The day the Browse window starts growing from 31 days to 90, one day a day, so posts that had already left Browse do not come back at once. Before it the window is 31 days. Set it to the deploy date if that is later. Anything that is not a valid `YYYY-MM-DD` keeps 31 days. A new deployment has no old posts and can set any past date. |
| `backup.drain.enabled` | `BACKUP_DRAIN_ENABLED` | `false` | Holds batch work off while the nightly database backup runs. Off ships as a no-op. See below. |
| `backup.drain.start` | `BACKUP_DRAIN_START` | `03:50` | When the hold starts, `HH:MM` in the app timezone. Anything that is not a valid `HH:MM` leaves the drain off rather than holding the schedule back for ever. |
| `backup.drain.minutes` | `BACKUP_DRAIN_MINUTES` | `45` | How long the hold lasts. Zero or negative leaves it off, on the same reasoning. |
| `backup.drain.always_run` | `BACKUP_DRAIN_ALWAYS_RUN` | `lockdown:tick,lockdown:report,ux:experiments-tick` | Comma-separated artisan command names that run anyway, matched without their arguments. Anything listed is competing with the backup, so keep it short. Set it starting from this list, not from the lockdown pair alone, or the experiment tick is held off again. |
| `backup.database.enabled` | `BACKUP_DB_ENABLED` | `false` | Takes the nightly physical backup from Laravel instead of the shell script on the database node. Off ships as a no-op: the command refuses and the scheduled entry does not fire. |
| `backup.database.host` | `BACKUP_DB_HOST` | empty | The node being backed up. xtrabackup copies a local data directory, so the pipeline runs there and only control flow crosses ssh. Empty is a configuration error rather than a default. |
| `backup.database.ssh_key` | `BACKUP_DB_SSH_KEY` | `/etc/monitoring-ssh-key` | The private key the batch container uses to reach the node, at its path inside the container. The default is the monitoring key, which docker-compose already mounts and which is the root shell the backup needs anyway. |
| `backup.database.ssh_timeout_seconds` | `BACKUP_DB_SSH_TIMEOUT` | `7200` | How long the ssh session may run. The backup measured eighteen minutes; the monitoring probe's thirty seconds would kill it partway. |
| `backup.database.target_dir` | `BACKUP_DB_TARGET_DIR` | `/backup` | xtrabackup's scratch directory on the node. Streaming writes nothing of size there. |
| `backup.database.bucket` | `BACKUP_DB_BUCKET` | `gs://freegle_backup_uk` | Where the compressed stream goes. |
| `backup.database.compress_threads` | `BACKUP_DB_COMPRESS_THREADS` | `4` | xtrabackup compression threads. More finishes sooner and competes harder. |
| `servers.katapult_token` | `KATAPULT_API_TOKEN` | empty | A Katapult API token, used read-only by `servers:rightsize-report` to list the servers we rent, the packages on offer and their prices. Empty: no report. See [server-right-sizing.md](../../ops/runbooks/server-right-sizing.md). |
| `servers.report_to` | `SERVERS_REPORT_TO` | empty | Who gets the weekly server sizing report: one address, or several separated by commas. Empty: no report. |
| `servers.extra_hosts` | `SERVERS_EXTRA_HOSTS` | empty | More ssh targets for `servers:sample`, beside `FREEGLE_MONITORING_HOSTS`: hosts to size that the patch and monit checks do not cover. |
| `servers.host_notes` | `SERVERS_HOST_NOTES` | empty | What the sizing rules are told about particular servers: `name=bulk\|why` for one meant to run flat out, judged on late jobs and not load; `name=keep\|why` for one kept on purpose and not judged. Entries separated by semicolons. |
| `servers.other_monthly_cost` | `SERVERS_OTHER_MONTHLY_COST` | `0` | Monthly charges Katapult's API does not show, such as object storage, before the discount. Added to the expected invoice in the sizing report. |
| `servers.vat_rate` | `SERVERS_VAT_RATE` | `0.2` | VAT added to the expected invoice in the sizing report. |
| `servers.price_discount` | `SERVERS_PRICE_DISCOUNT` | `0` | The share taken off Katapult's prices in the sizing report, 0 to 1. Set it to the discount on the account. |
| `servers.min_history_days` | `SERVERS_MIN_HISTORY_DAYS` | `14` | Days of readings needed before the sizing report suggests a change of package. |
| `servers.sample_retention_days` | `SERVERS_SAMPLE_RETENTION_DAYS` | `400` | How long `servers:sample` keeps its readings. |
| `servers.model` | `SERVERS_REPORT_MODEL` | `opus` | The Claude model that writes the review at the top of the sizing report. It runs on the same setup token as Community News. |
| `ux.report_to` | `UX_REPORT_TO` | falls back to `FREEGLE_GEEKS_ADDR` | Where `ux:weekly-report` sends the Monday summary of the biggest week-on-week UX changes. See [ux-telemetry.md](ux-telemetry.md). |
| `ux.experiments.max_concurrent` | `UX_EXPERIMENTS_MAX_CONCURRENT` | `5` | Most UX experiments running at once. `ux:experiment start` refuses one more. The Go API reads the same variable from its own environment to report the cap, and `docker-compose.yml` does not pass it to `apiv2`: set it on both sides or on neither, or the experiment routes report a cap that the batch does not use. The whole loop is in [ux-experiments.md](ux-experiments.md). |
| `ux.experiments.max_hours` | `UX_EXPERIMENTS_MAX_HOURS` | `24` | How long a UX experiment may run before `ux:experiments-tick` must decide it. |
| `ux.experiments.settle_minutes` | `UX_EXPERIMENTS_SETTLE_MINUTES` | `45` | Only flows that started at least this many minutes before now (or the end) are counted, with everything they did up to then, so flows that have not had time to finish do not count against the arm that got more traffic. |
| `ux.experiments.min_starts_per_arm` | `UX_EXPERIMENTS_MIN_STARTS` | `50` | Flow starts each arm needs before any decision at the end. Fewer is inconclusive. |
| `ux.experiments.early_min_starts_per_arm` | `UX_EXPERIMENTS_EARLY_MIN_STARTS` | `300` | Flow starts each arm needs before an early stop or any re-weighting of traffic. Every hourly look is another chance to be fooled by noise, so these ask for far more than a decision at the end. |
| `ux.experiments.adopt_probability` | `UX_EXPERIMENTS_ADOPT_P` | `0.80` | At the end, adopt at or above this probability the change is better (and the expected loss is small enough), revert at or below one minus it, and call it inconclusive between. |
| `ux.experiments.max_expected_loss_points` | `UX_EXPERIMENTS_MAX_LOSS_POINTS` | `0.5` | Adoption also needs the expected loss of choosing the change, if it turns out worse, to be at most this many points of completion. Stops a near-zero effect being adopted on a lucky probability. |
| `ux.experiments.early_adopt_probability` | `UX_EXPERIMENTS_EARLY_ADOPT_P` | `0.99` | On any hourly read, once both arms have `early_min_starts_per_arm`, adopt at once at this probability (and the same loss bar, and no guardrail blocking). |
| `ux.experiments.early_revert_probability` | `UX_EXPERIMENTS_EARLY_REVERT_P` | `0.02` | On any hourly read, once both arms have `early_min_starts_per_arm`, revert at once at or below this probability the change is better. |
| `ux.experiments.guardrail_margin_points` | `UX_EXPERIMENTS_GUARDRAIL_MARGIN` | `2.0` | A guardrail (submit failures, validation failures, help sought, another touched flow's completion) trips only when the change is worse by more than this many points. A null change read every hour would otherwise trip one by chance. |
| `ux.experiments.guardrail_error` | `UX_EXPERIMENTS_GUARDRAIL_ERROR` | `0.10` | The chance of a false alarm across all of an experiment's guardrails together at the end, split between the `k` guardrails: one blocks adoption at probability `1 - 0.10 / k`. Replaces `UX_EXPERIMENTS_GUARDRAIL_P`, which no longer does anything. |
| `ux.experiments.early_guardrail_error` | `UX_EXPERIMENTS_EARLY_GUARDRAIL_ERROR` | `0.03` | The same for the early revert on any hourly read: probability `1 - 0.03 / k`. Replaces `UX_EXPERIMENTS_EARLY_HARM_P`, which no longer does anything. |
| `ux.experiments.guardrail_min_events` | `UX_EXPERIMENTS_GUARDRAIL_MIN` | `100` | Events needed behind a guardrail, across both arms, before it is read at all. |
| `ux.experiments.bandit` | `UX_EXPERIMENTS_BANDIT` | `true` | Each hourly read moves traffic towards the winning arm by Thompson sampling, once both arms have `early_min_starts_per_arm`. Off keeps the opening split. |
| `ux.experiments.min_control_share` | `UX_EXPERIMENTS_MIN_CONTROL` | `35` | Percent of traffic control always keeps, so the comparison never stops being one. Every variant keeps the same floor (scaled by 2/k for k arms), so no arm is starved or emptied. |
| `ux.experiments.max_variant_share` | `UX_EXPERIMENTS_MAX_VARIANT` | `65` | Percent of traffic one variant can take. |
| `ux.experiments.cleanup_days` | `UX_EXPERIMENTS_CLEANUP_DAYS` | `7` | Days after an experiment is adopted before its switch still being in the code is reported as overdue. The Go API reads this variable too (for the overdue flag), so set it on both sides or on neither. |
| `ux.experiments.min_power` | `UX_EXPERIMENTS_MIN_POWER` | `0.30` | `ux:experiment start` refuses an experiment whose expected effect a day of its flow would adopt less often than this. `0` turns the check off. Only applies where the daily rollup already has figures for the flow. |
| `ux.experiments.default_expected_points` | `UX_EXPERIMENTS_DEFAULT_EXPECTED_POINTS` | `5.0` | The effect, in points of completion, the power check assumes when the experiment's design does not say. |
| `ux.experiments.stale_read_hours` | `UX_EXPERIMENTS_STALE_READ_HOURS` | `2` | When Loki is down, the tick may carry on from its last stored read only if it is younger than this. |
| `ux.experiments.stale_wait_hours` | `UX_EXPERIMENTS_STALE_WAIT_HOURS` | `6` | Past an experiment's end with no usable read, the tick waits this long for Loki and then marks the experiment inconclusive. |
| `ux.experiments.sample_ratio_points` | `UX_EXPERIMENTS_SAMPLE_RATIO_POINTS` | `5` | A variant whose share of starts is further than this many points (and over 3.5 standard errors) from the share it was served is never adopted. A change that loses people before the flow starts looks better on the rate among starters while fewer finish. |
| `ux.experiments.holdout_share` | `UX_EXPERIMENTS_HOLDOUT_SHARE` | `10` | After adoption this percent of members keep the old version until the experiment is closed. `0` turns the holdout, and the decay check that needs it, off. The Go API reads this variable too (to report whether a holdout runs), so set it on both sides or on neither. |
| `ux.experiments.holdout_days` | `UX_EXPERIMENTS_HOLDOUT_DAYS` | `14` | How many days after adoption the tick compares the holdout with the adopted arm, once a day. The Go API reads this variable too (to report when the holdout ends), so set it on both sides or on neither. |
| `ux.experiments.holdout_revert_probability` | `UX_EXPERIMENTS_HOLDOUT_REVERT_P` | `0.99` | The holdout check reverts an adopted change when the old version is this likely to be better on `holdout_revert_looks` looks in a row (both sides need `early_min_starts_per_arm`). High because there are up to 14 daily looks. |
| `ux.experiments.holdout_revert_looks` | `UX_EXPERIMENTS_HOLDOUT_REVERT_LOOKS` | `2` | How many daily looks in a row must be against an adopted change before it is reverted. |
| `ux_server_arms` | none: a row in the `config` table, set with `PATCH /config/admin` and `{"ux_server_arms":"1"}` | unset, which is off | The one switch for every server arm. Only `1` serves arms. Missing or anything else makes every sender in the batch and the Go API act as control within a minute and stop writing exposure rows, with no deploy. `ux:experiment start` refuses a mail, push or server experiment while it is off. See [Experiments in mail, push and the server](ux-experiments.md#experiments-in-mail-push-and-the-server). |
| `ux.channels.<channel>.ceiling_hours`, `.intake_hours` | none, set in `config/freegle.php` | push `48` and `24`, email `168` and `24`, server `336` and `168` | For an experiment decided on the server: the longest run `start` accepts, and the hours members are reached by default (the rest of the run is the window they have to convert in). A web experiment keeps `ux.experiments.max_hours`. |
| `ux.sources.<name>` | none, set in `config/freegle.php` | `email_click`, `active_after`, `hosting_ad_click` | The metric sources an experiment can name in `design.source`, each a class that counts from the database instead of Loki. A new source is a class and a line here. |
| `interested.chaseup_after_hours` | `FREEGLE_INTERESTED_CHASEUP_AFTER_HOURS` | `24` | How old an I'm interested mark must be before `messages:interested-chaseup` emails a reminder about it. See [An I'm interested button](ux-experiments.md#an-im-interested-button). |
| `interested.max_age_days` | `FREEGLE_INTERESTED_MAX_AGE_DAYS` | `7` | Marks older than this are never chased. |
| `interested.chunk` | `FREEGLE_INTERESTED_CHUNK` | `200` | Members the chase-up handles per round. |
| `familiar_posts.enabled` | `FREEGLE_FAMILIAR_POSTS_ENABLED` | `true` | Off, `messages:familiar-posts` sends nothing. See [familiar-posts-email.md](familiar-posts-email.md). |
| `familiar_posts.lookback_days` | `FREEGLE_FAMILIAR_POSTS_LOOKBACK_DAYS` | `90` | How recent a chat must be for `messages:familiar-posts` to treat two members as knowing each other. See [familiar-posts-email.md](familiar-posts-email.md). |
| `familiar_posts.max_recipients_per_post` | `FREEGLE_FAMILIAR_POSTS_MAX_RECIPIENTS_PER_POST` | `20` | Members told about one new post, those chatted with most recently first. |
| `familiar_posts.max_posts_per_email` | `FREEGLE_FAMILIAR_POSTS_MAX_POSTS_PER_EMAIL` | `3` | Posts in one familiar-posts email. |
| `familiar_posts.min_gap_hours` | `FREEGLE_FAMILIAR_POSTS_MIN_GAP_HOURS` | `24` | A member is reached about familiar posts at most once in this many hours. |
| `familiar_posts.max_days_per_week` | `FREEGLE_FAMILIAR_POSTS_MAX_DAYS_PER_WEEK` | `2` | And on at most this many of the last seven days. The email says how often it can come from this number. |
| `familiar_posts.window_hours` | `FREEGLE_FAMILIAR_POSTS_WINDOW_HOURS` | `6` | A familiar-posts run never reads posts older than this. |
| `ux.prompts.helper_url` | `UX_HELPER_URL` | `http://ai-support-helper:3000` | Where `ux:prompt analyse` and `regroup` reach the helper. See [ux-member-surveys.md](ux-member-surveys.md). |
| `ux.prompts.themes_timeout` | `UX_THEMES_TIMEOUT` | `660` | Seconds the batch waits for the coder. It must be longer than the helper's own limit of 10 minutes (`UX_THEMES_TIMEOUT_MS`), or the batch hangs up first, the helper stops at the disconnect and every retry fails the same way. |
| `ux.prompts.internal_secret` | `UX_INTERNAL_SECRET` | empty | The shared secret the helper's internal routes ask for. Empty, `ux:prompt analyse` and `regroup` stop with "UX_INTERNAL_SECRET is not set" and the helper refuses every call. The same value must be in the helper's environment: see [ai-support-helper.md](ai-support-helper.md). |
| `support.first_pass.enabled` | `SUPPORT_FIRST_PASS_ENABLED` | off | On, `support:first-pass` runs the AI first pass for each chat a moderator refers to Support and puts the brief in the mail to Support. Off, the mail goes out at once without a brief and says "The first pass is turned off". See [refer-to-support.md](refer-to-support.md). Turning it on needs `UX_INTERNAL_SECRET` set on both the batch and the helper (as above), and `USERDUMP_INTERNAL_KEY` set to the same value on the helper and the Go API (`apiv2` and `apiv2-live`). A pass about a member fails with `DUMP_AUTH` when the key is missing, and stops with `DUMP_AUTH` when the Go API refuses it or `DUMP_LOCKDOWN` during a lockdown. The agent does not work round either by other means; the mail gives a plain reason. |
| `support.first_pass.timeout` | `SUPPORT_FIRST_PASS_TIMEOUT` | `510` | Seconds the batch waits for the helper. The helper's own deadline (`FIRST_PASS_DEADLINE_MS`, default 480000) must stay shorter. |
| (helper) | `FIRST_PASS_MAX_TURNS` | `30` | Most turns the helper's agent may take on one first pass. Hitting it fails the pass with `TOO_MANY_STEPS` ("The first pass ran out of steps before it could answer"). Set in the helper's `environment:` block. |
| (helper) | `FIRST_PASS_DEADLINE_MS` | `480000` | One deadline, in milliseconds, over a whole first pass. Set in the helper's `environment:` block. |
| (helper) | `SUPPORT_MAIL_USER`, `SUPPORT_MAIL_PASS`, `INFO_MAIL_USER`, `INFO_MAIL_PASS` | empty | Google app passwords for reading a member's past mail with support@ and info@, read only. Set, the first pass shows that mail in its prompt and the interactive helper gets the `support_mail_history` tool. Empty, the first pass says the past mail is not set up. info@ signs in as its own account's address, not info@. See [ai-support-helper.md](ai-support-helper.md#past-mail-with-support). |
| `support.first_pass.per_referrer_per_day` | `SUPPORT_FIRST_PASS_PER_REFERRER_PER_DAY` | `10` | Model passes one moderator can use a day. Beyond it the referral is mailed without a first pass. |
| `support.first_pass.max_age_minutes` | `SUPPORT_FIRST_PASS_MAX_AGE_MINUTES` | `60` | A referral still waiting this long is never run late. It is mailed without a first pass. |
| `support.first_pass.run_minutes` | `SUPPORT_FIRST_PASS_RUN_MINUTES` | `10` | One `support:first-pass` run stops taking new referrals after this long. |
| `ux.prompts.privacy_cleared` | `UX_PRIVACY_CLEARED` | off | Only `1` or `true` opens it. Closed, `ux:prompt analyse` and `regroup` refuse to run, because members' written answers go to an AI service for coding. A person sets it, after checking that the public privacy wording covers that. See [ux-member-surveys.md](ux-member-surveys.md). |
| `backup.database.alert_email` | `BACKUP_DB_ALERT_EMAIL` | `geek-alerts@ilovefreegle.org` | Where a failure is mailed. Plain text, no template, because this has to work when the database is unhappy. |
| `trashnothing.read_chat_feed` | `FREEGLE_TN_READ_CHAT_FEED` | off | On, `tn:sync` reads TrashNothing's chat-messages feed and traces what it would write, writing nothing, and `tn:chat-parity-check` runs hourly against the incoming archive. Turn it on to start the parallel run before the cutover. See [trashnothing.md](trashnothing.md#chat-messages-via-the-api). |
| `trashnothing.ingest_chat_via_api` | `FREEGLE_TN_INGEST_CHAT_VIA_API` | off | The chat cutover. On, `tn:sync` writes TN members' chat messages from the feed, the email path stops routing the same mail (it is still archived), `tn:verify-chat-coverage` runs hourly and the `tn:sync (chat)` scheduled-outcome check is live. Off again, the email path routes it at once. Run `2026_11_19_000002_add_tn_api_to_email_tracking_replied_via_migration.sql` first. See [trashnothing.md](trashnothing.md#chat-messages-via-the-api). |
| `trashnothing.ingest_chat_kinds` | `FREEGLE_TN_INGEST_CHAT_KINDS` | `chat_reply,post_reply,user_message,volunteers,report` | Which kinds of TN chat message the cutover moves. Both halves of the switch read it, so a kind left out stays on email. |
| `trashnothing.verify_chat_coverage.*` | `FREEGLE_TN_VERIFY_CHAT_LAG_MINUTES`, `_WINDOW_MINUTES`, `_OVERLAP_MINUTES`, `_AUTO_INGEST`, `_AUTO_INGEST_MAX`, `_MAX_AGE_HOURS` | `60`, `60`, `15`, off, `20`, `24` | `tn:verify-chat-coverage`: how far behind real time it checks, over what window, and whether it writes a miss TN still has (none above the cap in one run, none older than the age limit). |
| `trashnothing.parity_allow_writes` | `FREEGLE_TN_PARITY_ALLOW_WRITES` | off | Lets `tn:chat-parity-check --apply` write chat messages. Set only on yesterday's discardable clone. |
| `monitoring.tn_chat_max_age_hours`, `monitoring.tn_chat_min_expected` | `FREEGLE_MONITORING_TN_CHAT_MAX_AGE_HOURS`, `FREEGLE_MONITORING_TN_CHAT_MIN` | `6`, `1` | The `tn:sync (chat)` check: fewer than this many TN chat messages written from the feed in this many hours alerts, once the chat cutover is on. |

Every setting in `config/freegle.php` is read through `EnvSetting::env`, which is Laravel's
`env()` with one change: a variable that is unset, empty or only spaces is the default.
docker-compose passes a variable nobody set as an empty string, and `env()` returns that
instead of the default, so a bare `(int)` or `(bool)` cast turned a default of `30` into `0`
and a switch that is on by default into off, with no error anywhere. Anything that is not
blank comes back exactly as `env()` gives it, so `false` is still false and `0` is still `0`.
`BlankEnvMeansDefaultTest` loads the file with every variable it names removed, then with every
one blank, and fails if the two results differ, so a new bare `env()` read cannot slip in.

### How the post-moderation settings are read

The batch reads the post-moderation switches, group lists and numbers above through
`App\Support\EnvSetting`, and the Go API applies the same rule
(`iznik-server-go/utils/envsetting.go`, tested against the same cases), so the cron and the
countdown cannot disagree about a community. A switch is on only for `true` or `1`, in any
case: `yes`, `on`, `off` and `no` are all off, so a word that merely looks like a value cannot
turn on something that publishes posts. The earned-reach gate is read the same way. A number is
a positive whole number or the default; blank, zero, negative, fractional and non-numeric all
mean the default. A group list keeps only plain-digit ids, so `12abc` is not community 12. The
two earned-reach numbers (`RIPPLE_AUTOAPPROVE_HOLD_SECONDS` and `RIPPLE_CLEAN_VIEWS_PER_GROUP`)
are counts where `0` is a real setting (hold off, cap off): blank or unset means the default,
and only an explicit `0` turns them off. `RIPPLE_RIPPLED_IN_PENDING_HOURS` is read the same way on
both sides (`EnvWholeNumber` in Go), so a typo or a number of more than nine digits is the default
`0` for the cron and for the countdown alike.

### The automated review service's own settings

The `automod` service (`automod/`, a Node container) is not Laravel, so these are not
`config('freegle.*')` settings. It reads them from its own environment, which docker-compose
fills for the `automod` service, and a value is fixed when the container is created: change
one, then recreate the container (a plain restart keeps the old environment). The Anthropic key
or subscription token is read the same way (`ANTHROPIC_API_KEY`, else
`CLAUDE_CODE_OAUTH_TOKEN`; see [external-services.md](external-services.md)). Blank means the
default.

| Env var | Default | What it changes |
|---|---|---|
| `AUTOMOD_BACKEND` | `claude` | Which backend answers a question when neither the request nor the chart node names one. `claude` is the frontier model, through the API when `ANTHROPIC_API_KEY` is set and otherwise through the `claude` CLI on `CLAUDE_CODE_OAUTH_TOKEN`. The others are `nli` (the local model), `jev` (TypeSafe's) and `fake` (deterministic, for tests and local runs). No chart node names a backend today, so this chooses for all of them. |
| `AUTOMOD_CLAUDE_MODEL` | `claude-opus-5-5` | The model the API backend asks for. docker-compose supplies this default; the service on its own falls back to the same `claude-opus-5-5`. The model that answered each step is stored with it and shown by Why? in ModTools. |
| `AUTOMOD_CLAUDE_EFFORT` | `medium` | The effort the API backend asks the model to put in (`output_config.effort`). The CLI backend does not use it. |
| `AUTOMOD_CLAUDE_CLI_MODEL` | `opus` | The model alias the CLI backend asks for. The model the CLI reports having used is what gets recorded, not the alias. |
| `AUTOMOD_CLAUDE_BIN` | `claude` | The CLI binary the CLI backend runs. |
| `AUTOMOD_CONCURRENCY` | `2` | Reviews the service runs at once. |
| `AUTOMOD_QUEUE_MAX` | `10` | Reviews that may wait for a free slot. Past that the service answers 503, which the batch treats as busy: nothing is written and the post is tried again on the next run. `0` means none wait. |
| `AUTOMOD_UNHEALTHY_AFTER` | `20` | Reviews in a row the backend can fail to answer before `/health` answers 503 and the container reports unhealthy. The last error and the time of the last success are in `/health`. |
| `TYPESAFE_API_KEY`, `TYPESAFE_BASE_URL`, `AUTOMOD_JEV_MODEL` | empty, `https://api.typesafe.ai`, `jev-latest` | TypeSafe's Jev backend, a comparison backend for `automod/src/evaluate.js` that makes live decisions only if `AUTOMOD_BACKEND` names it. The base URL points it at a compatible server. |

docker-compose passes the container every name above except `AUTOMOD_CLAUDE_EFFORT`,
`AUTOMOD_CLAUDE_BIN` and `AUTOMOD_JEV_MODEL`. The service reads those three but nothing sets
them yet, so to use one, name it in the `automod` service's `environment` first.

### The backup drain

The nightly backup takes a physical copy with `wsrep_desync = ON`. Desync is not
replication lag: Galera is virtually synchronous, and desync deliberately takes the node
out of flow control so the cluster stops waiting for it and it falls behind for the
duration, which measured about eighteen minutes on 18 September 2026.

While the backup ran on a node nothing reads from, that did not matter. Under the two-node
topology it moves to the node serving bulk reads, so batch work has to be held off: partly
for I/O, and partly because `wsrep_sync_wait` is 0, so nothing makes a reader on the
desynced node wait for it to catch up.

Two halves, both driven by the settings above:

- **The schedule.** `App\Console\BackupDrain::apply()` runs at the end of
  `routes/console.php`, after every command is defined, so a new job cannot be forgotten.
  It gives each one a filter that is re-checked on every tick.
- **The queues.** `AppServiceProvider` registers a `Queue::looping` listener that makes
  workers sleep rather than reserve a job. Nothing is lost: jobs stay queued and are picked
  up when the window closes.

A job already running when the window opens is left to finish, which is why `start` is set
earlier than the backup's own cron. That gap is the drain; the rest is the delay.

**A job that fires once a day inside the window is skipped, not delayed.** Laravel's
scheduler has no catch-up: a `dailyAt()` that falls in the window simply does not run that
day. Every-minute jobs and anything with a second slot later in the day are only delayed.
So nothing once-a-day may be scheduled inside the window, and
`BackupDrainWindowTest` fails the build if something is. Move the job, or move the window
and the backup together; the same test checks that the backup itself still sits inside it.
The window is fixed in the app timezone (UTC). A job pinned to London time moves against it
by an hour twice a year, so the test takes each job's firing time in the job's own timezone
on a summer date and a winter date. A job that must run just after the window is best
scheduled in UTC, as the WhatJobs digest-prep sync is at 04:40.

`php artisan backup:drain-status` reports whether the hold is in force and exits 0 if it
is, for the backup script to check before it desyncs. It deliberately does not stop a
backup: a backup that did not run is worse than one that ran alongside some batch work.

`backup:` commands are never held off, structurally rather than through `always_run`. The
window exists for the backup, so holding the backup back inside it would mean it never ran,
and leaving that to a config entry would be a way to stop backups silently. The scheduler
heartbeat and `monitor:scheduled-outcomes` are structural exemptions for a different
reason: both carry Sentry Crons check-ins, and two consecutive misses raise an issue, so a
45-minute hold would page every night about a scheduler that is fine. Their cursor-staleness
checks (`BacklogCheck`) report *skipped* rather than a breach once the hold has lasted longer
than the check's own maximum age, and for up to fifteen minutes after the window while the
workers catch up, because a backlog then is the drain doing its job. A check whose maximum
age is longer than the window, such as the 24-hour rippling backlog check, is never skipped:
a 45-minute hold cannot explain a day-old row.
`always_run` matches an artisan command name or, for a scheduled closure, its `->name()`.

**`lockdown:tick` and `lockdown:report` are in the default `always_run` list** because a
lockdown is a live security incident, not routine batch work: the announce mail, holding
and releasing, and the hourly report cannot wait out a 45-minute backup drain
window while a spam wave is still going out. See the [lockdown runbook](../../ops/runbooks/lockdown.md).

**`ux:experiments-tick` is in the default list too.** It only reads Loki and writes a few small rows, and
it is the clock a 24-hour experiment is decided by. An hourly job that falls inside the window is skipped,
not delayed, so holding it would leave an experiment that ends in the window decided an hour late, on more
than a day of data, and the early-revert guardrails unchecked for two hours. See
[the hourly tick](ux-experiments.md#the-hourly-tick).

### Taking the backup from Laravel

`php artisan backup:database` is a port of the shell script that has lived on the database
node at `/var/www/iznik/scripts/backup`. It is off until `backup.database.enabled` is set,
and the shell script remains what actually runs until then. `--dry-run` prints the script it
would run on the node without running anything, which is the way to review it before
switching over.

The command reaches the node with its own ssh runner, bound in `AppServiceProvider` with the
key and timeout above and injected through the command's constructor. That is deliberate: a
contextual binding only applies while the container is building a class, so a runner asked
for as a `handle()` parameter would be the monitoring one, with its thirty-second timeout.

The node reports back with three markers on its output, and the command treats a missing
one as failure: `FREEGLE_BACKUP_ABORT=` when it stopped before desyncing (a tool that is
not executable, or a desync that did not take), `FREEGLE_BACKUP_RESULT=` with the
pipeline's exit status, and `FREEGLE_BACKUP_RESYNC=` from the exit trap, saying whether
the node rejoined flow control. A good backup on a node that is still desynced alerts too.
The alert carries the last forty lines the node printed.

Deliberate differences from the script:

- **`set -o pipefail`.** The script ran `xtrabackup ... | gsutil cp -` and then tested `$?`,
  which in bash is the status of the last command in the pipeline. An xtrabackup that died
  halfway still left gsutil uploading the truncated stream and exiting 0, so the script
  mailed "BACKUP SUCCESS" for an incomplete backup. Only the nightly Yesterday restore would
  have caught it.
- **The desync is released from a trap on EXIT**, not from the last line, so a kill, a
  timeout or a failure anywhere above it cannot leave the node desynced.
- **The tools are checked before the desync, and a desync that does not take is fatal.**
  A backup taken on a node still inside flow control stalls every node's writes for the
  duration, which is worse than no backup.

The `/etc` and crontab sweep at the end of the shell script is a separate concern and has
not moved; that part of the script still runs.

### Sign-in links

The Go API already mints a one-click `u`/`k` credential pair whenever someone asks to
reset their password; the batch job then emails a link carrying it. With
`auth.passwordless` on, the same job sends `LoginLinkMail` instead, pointing the same
credentials at `auth.login_link_path` on the configured `sites.user` host rather than at
the settings page. Nothing about how the credentials are made or checked changes. The
email is transactional (no unsubscribe link), like the password one it replaces.

### The schedule overlay and profile

`routes/console.php` is one long file, and a deployment that wants six jobs out of a
hundred used to have to edit it. Now it drops a file at `routes/console.deployment.php`
(or wherever `schedule.overlay` points) written exactly like the main file, and that is
loaded first. With the default `full` profile the overlay simply adds to Freegle's
schedule. With `overlay-only` the rest of the file is skipped, so only the overlay runs.

## Promises that become agreements

A Freegle promise is one-sided: the item's owner promises it to someone, and that is the
whole story. A deployment may need a two-sided version, where the owner proposes terms and
the other person accepts them. That is now available to any client, and unused by Freegle:

- The `Promise` action on `POST /api/message` accepts an optional `terms` field (any JSON),
  stored on `messages_promises.terms`.
- A new `AcceptAgreement` action lets the person a message was promised **to** accept it,
  which stamps `acceptedat` and `acceptedby` on their promise row. Only they can accept,
  only once, and only while the promise exists; anything else is a 404 and writes nothing.
- The message's `promises` array carries `terms`, `acceptedat` and `acceptedby` **only when
  set**, so a plain Freegle promise serialises exactly as it always did.
- Two further nullable JSON columns, `checkins` and `checkin_reminders_sent`, are there for
  a deployment's own follow-up jobs after an agreement. The Go API does not touch them.

All five columns are nullable and added with an instant (metadata-only) `ALTER`.

## Two more things a deployment gets for free

- **Unsubscribe categories for its own mailables.** `UnsubscribeCategoryCoverageTest`
  refuses any mailable that has not declared its unsubscribe category. A deployment lists
  its own in `iznik-batch/tests/Unit/Mail/unsubscribe-categories.deployment.php`, a file
  Freegle does not ship, returning the same `class => category` array. Freegle's own
  entries always win.
- **Lint for its Nuxt layer.** The ESLint rule that allows single-word page and layout
  names now matches `*/layouts/*.vue` and `*/pages/**/*.vue`, so any layer directory is
  covered, not just `modtools/`.

## What a deployment should never do

Edit a file Freegle ships. If it needs a behaviour Freegle does not have, the right move is
another switch here, defaulting to Freegle's current behaviour, with a test that pins that
default. That is what keeps the merge cheap in both directions.
