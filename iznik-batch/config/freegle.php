<?php

use App\Support\EnvSetting;

return [
    /*
    |--------------------------------------------------------------------------
    | Freegle Configuration
    |--------------------------------------------------------------------------
    |
    | Configuration for Freegle-specific settings. These can be overridden
    | via environment variables to support deployment on different domains.
    |
    */

    'sites' => [
        'user' => EnvSetting::env('FREEGLE_USER_SITE', 'https://www.ilovefreegle.org'),
        'mod' => EnvSetting::env('FREEGLE_MOD_SITE', 'https://modtools.org'),
    ],

    // Local timezone for member-facing scheduling (e.g. the daily digest's
    // 07:00 send). The app itself runs in UTC; scheduled tasks that should
    // track UK wall-clock pin to this zone so Laravel resolves BST/GMT.
    'timezone' => EnvSetting::env('FREEGLE_TIMEZONE', 'Europe/London'),

    'api' => [
        'base_url' => EnvSetting::env('FREEGLE_API_BASE_URL', 'https://api.ilovefreegle.org'),
        'v2_url' => EnvSetting::env('FREEGLE_API_V2_URL', 'https://api.ilovefreegle.org/apiv2'),
    ],

    // Matched-posts email (matches:notify): emails a member the opposite-type
    // posts near them that match their own open Offer/Wanted, resurrected with
    // vector matching. Killswitch FREEGLE_MATCHED_ENABLED=false stops all sends
    // without a deploy (apiv2 has its own FEATURE_MATCHED_POSTS killswitch for
    // the vector endpoint).
    'matched' => [
        'enabled' => EnvSetting::env('FREEGLE_MATCHED_ENABLED', true),
        // How far back to treat a post as "fresh" each run. Wider than the 10-min
        // schedule so a post embedded a few minutes after arrival is still caught;
        // the per-(msgid,userid) ledger stops the overlap re-mailing anything.
        'fresh_window_minutes' => EnvSetting::env('FREEGLE_MATCHED_FRESH_WINDOW_MINUTES', 20),
        // Matches requested from apiv2 per fresh post.
        'match_limit_per_post' => EnvSetting::env('FREEGLE_MATCHED_LIMIT_PER_POST', 10),
        // Max matched posts shown in one email (rest wait for a later run / the site).
        'max_items_per_email' => EnvSetting::env('FREEGLE_MATCHED_MAX_ITEMS', 10),
        // Minimum apiv2 vector-similarity score for a match to be shown. apiv2
        // returns the nearest neighbours regardless of similarity, and the scores
        // are only weakly discriminative (a relevant "bicycle inner tube" ~0.668
        // barely beats an irrelevant "pot pourri" ~0.656 for "bicycle pump"), so
        // this is a coarse tail-trim, not a quality guarantee — tune per corpus,
        // and treat the underlying embedding quality as the real lever.
        'match_min_score' => (float) EnvSetting::env('FREEGLE_MATCHED_MIN_SCORE', 0.66),
        // Don't email the same member more often than this (hours). Uses
        // users.lastrelevantcheck, on top of the never-mail-the-same-post ledger.
        'cooldown_hours' => EnvSetting::env('FREEGLE_MATCHED_COOLDOWN_HOURS', 4),
        // Don't email members who haven't visited in this many days.
        'min_lastaccess_days' => EnvSetting::env('FREEGLE_MATCHED_MIN_LASTACCESS_DAYS', 90),
    ],

    // The "I'm interested" chase-up (messages:interested-chaseup): a mark that has stood this long with no reply,
    // on a post that is still open, is named once in an email. Marks older than max_age_days are left alone.
    'interested' => [
        'chaseup_after_hours' => (int) EnvSetting::env('FREEGLE_INTERESTED_CHASEUP_AFTER_HOURS', 24),
        'max_age_days' => (int) EnvSetting::env('FREEGLE_INTERESTED_MAX_AGE_DAYS', 7),
        // Members handled per round, so one run never holds every member's rows at once.
        'chunk' => (int) EnvSetting::env('FREEGLE_INTERESTED_CHUNK', 200),
    ],

    // New posts from people a member has chatted with (messages:familiar-posts).
    // docs/developers/reference/familiar-posts-email.md.
    'familiar_posts' => [
        // Off, the command sends nothing.
        'enabled' => filter_var(EnvSetting::env('FREEGLE_FAMILIAR_POSTS_ENABLED', true), FILTER_VALIDATE_BOOLEAN),
        // A chat counts when each of the two wrote in it within this many days.
        'lookback_days' => (int) EnvSetting::env('FREEGLE_FAMILIAR_POSTS_LOOKBACK_DAYS', 90),
        // At most this many members are told about one post, those chatted with most recently first.
        'max_recipients_per_post' => (int) EnvSetting::env('FREEGLE_FAMILIAR_POSTS_MAX_RECIPIENTS_PER_POST', 20),
        // At most this many posts in one email.
        'max_posts_per_email' => (int) EnvSetting::env('FREEGLE_FAMILIAR_POSTS_MAX_POSTS_PER_EMAIL', 3),
        // A member is reached at most once in this many hours...
        'min_gap_hours' => (int) EnvSetting::env('FREEGLE_FAMILIAR_POSTS_MIN_GAP_HOURS', 24),
        // ...and on at most this many of the last seven days.
        'max_days_per_week' => (int) EnvSetting::env('FREEGLE_FAMILIAR_POSTS_MAX_DAYS_PER_WEEK', 2),
        // A run never reads posts older than this, however long since the last run.
        'window_hours' => (int) EnvSetting::env('FREEGLE_FAMILIAR_POSTS_WINDOW_HOURS', 6),
    ],

    'avatar_server_url' => EnvSetting::env('FREEGLE_AVATAR_SERVER_URL', 'https://api.ilovefreegle.org/avatar'),

    'donations' => [
        // One-off donations below this amount (£) don't warrant a manual
        // thank-you (V1 Donations::MANUAL_THANKS). Recurring donations are
        // thanked once, on the first payment, regardless of amount.
        'manual_thanks' => (float) EnvSetting::env('FREEGLE_MANUAL_THANKS', 20),

        // Payer emails that must never trigger a thank-you (PayPal Giving Fund,
        // Tipalti). Comma-separated; mirrors the Go DONATIONS_EXCLUDE so both
        // sides share one source of truth.
        'excluded_payers' => EnvSetting::env('DONATIONS_EXCLUDE', 'ppgfukpay@paypalgivingfund.org,paypal.msb@tipalti.com'),
    ],

    // Where the "donate" buttons in emails send people.
    //
    // Historically every one of them went straight to the PayPal shortlink,
    // which meant email donors could only pay by PayPal — no Apple Pay, no
    // Google Pay, no Link, no card. Our own /donate page runs the Stripe
    // Express Checkout Element, which offers all of those (and PayPal), so
    // that is the default destination now. See DonateLinkService.
    'donate' => [
        // Path on the user site that renders the Stripe donate page.
        'path' => EnvSetting::env('FREEGLE_DONATE_PATH', '/donate'),

        // Suggested amounts (£) offered as one-tap buttons in emails. The
        // first is used where there is only room for a single button.
        'amounts' => array_values(array_filter(array_map(
            'intval',
            explode(',', (string) EnvSetting::env('FREEGLE_DONATE_AMOUNTS', '2,3,5'))
        ))),

        // Set to the PayPal shortlink to revert email donate buttons to the
        // old PayPal-only behaviour without a code change.
        'override_url' => EnvSetting::env('FREEGLE_DONATE_OVERRIDE_URL'),

        // Kept so the PayPal route is still reachable where we want it
        // explicitly (e.g. "prefer PayPal?" links).
        'paypal_url' => EnvSetting::env('FREEGLE_DONATE_PAYPAL_URL', 'https://freegle.in/paypal1510'),
    ],

    // Deployment switches. Each one defaults to how Freegle behaves today, so
    // leaving them unset changes nothing; another deployment built on this
    // codebase sets them instead of carrying its own edits to shared files.
    // See docs/developers/reference/deployment-switches.md.
    'auth' => [
        // Passwordless sign-in. When true, the "forgot password" request sends a
        // sign-in link email (App\Mail\Session\LoginLinkMail) that lands on
        // login_link_path with ?u=&k=, which the web app consumes to sign the
        // member in - instead of the "set a new password" email.
        'passwordless' => filter_var(EnvSetting::env('FREEGLE_PASSWORDLESS_LOGIN', false), FILTER_VALIDATE_BOOLEAN),
        'login_link_path' => EnvSetting::env('FREEGLE_LOGIN_LINK_PATH', '/'),
    ],
    'schedule' => [
        // 'full' (default) runs everything in routes/console.php. 'overlay-only'
        // runs nothing from that file except what the overlay below schedules,
        // for deployments that want a small hand-picked set of jobs. Any other
        // value behaves as 'full', so a typo can never silently stop the schedule.
        'profile' => EnvSetting::env('FREEGLE_SCHEDULE_PROFILE', 'full'),
        // Optional extra schedule file, loaded if it exists (path relative to the
        // app root unless absolute). Freegle ships no such file; a deployment
        // adds its own jobs there instead of editing routes/console.php.
        'overlay' => EnvSetting::env('FREEGLE_SCHEDULE_OVERLAY', 'routes/console.deployment.php'),
    ],

    // Daily rollup of digest click-through by post position (email:digest-positions-rollup), which the
    // ModTools SysAdmin chart sums. Clicks keep arriving for days after a digest goes out, so each run
    // recomputes this many days ending yesterday.
    'digest_positions_rollup' => [
        'days' => (int) EnvSetting::env('DIGEST_POSITIONS_ROLLUP_DAYS', 14),
    ],

    'backup' => [
        // Batch work is held off while the nightly database backup runs, because the
        // backup desyncs a node and that node is the one serving bulk reads under the
        // two-node topology. See App\Console\BackupDrain.
        //
        // OFF by default: this does nothing until BACKUP_DRAIN_ENABLED is set on the
        // batch host. A malformed start time or a duration of zero also leaves it off,
        // so a typo can never hold the whole schedule back.
        'drain' => [
            'enabled' => (bool) EnvSetting::env('BACKUP_DRAIN_ENABLED', false),
            // HH:MM in the app timezone. Set this EARLIER than the backup's own cron so
            // jobs already running have time to finish: that gap is the drain, the rest
            // of the window is the delay.
            'start' => EnvSetting::env('BACKUP_DRAIN_START', '03:50'),
            // Long enough to cover the pre-roll plus the backup, with headroom. The
            // backup itself measured about 18 minutes on 18 September 2026.
            'minutes' => (int) EnvSetting::env('BACKUP_DRAIN_MINUTES', 45),
            // Artisan command names that run anyway, matched without their arguments.
            // Keep this short: anything here is competing with the backup.
            //
            // lockdown:tick and lockdown:report default to always running: a lockdown
            // is a live security incident, and the announce mail, holding and releasing,
            // and the hourly report must not wait out a 45-minute backup window on top of whatever
            // is actually happening. Override via BACKUP_DRAIN_ALWAYS_RUN if that default
            // is ever wrong for a specific deployment.
            //
            // ux:experiments-tick also runs through the window: it only reads Loki and writes a
            // few small rows, and it is the clock a 24-hour experiment is decided by. An hourly
            // job inside the window is skipped, not delayed, so holding it would leave an
            // experiment that ends in the window decided an hour late, on more than a day of
            // data, and would leave the early-revert guardrails unchecked for two hours.
            'always_run' => array_values(array_filter(array_map(
                'trim',
                explode(',', (string) EnvSetting::env('BACKUP_DRAIN_ALWAYS_RUN', 'lockdown:tick,lockdown:report,ux:experiments-tick'))
            ))),
        ],

        // Taking the nightly physical backup. OFF by default: until this is switched on,
        // the shell script on the database node remains the thing that runs, and this
        // command refuses to do anything.
        'database' => [
            'enabled' => (bool) EnvSetting::env('BACKUP_DB_ENABLED', false),
            // The node being backed up. xtrabackup copies a local data directory, so the
            // whole pipeline runs there and only control flow crosses ssh.
            'host' => EnvSetting::env('BACKUP_DB_HOST', ''),
            // The key AppServiceProvider hands this command's ssh runner. docker-compose mounts
            // the monitoring key at this path; the backup needs the same root shell on the
            // node (xtrabackup reads the data directory, mysql sets wsrep_desync), so it is
            // the default rather than a path nothing mounts.
            'ssh_key' => EnvSetting::env('BACKUP_DB_SSH_KEY', '/etc/monitoring-ssh-key'),
            // The backup measured about 18 minutes; allow generously for a bad night. The
            // monitoring runner's 30 seconds would kill it partway.
            'ssh_timeout_seconds' => (int) EnvSetting::env('BACKUP_DB_SSH_TIMEOUT', 7200),
            'xtrabackup' => EnvSetting::env('BACKUP_DB_XTRABACKUP', '/usr/bin/xtrabackup'),
            // xtrabackup's scratch directory on the node. Streaming writes nothing of size
            // there, but the shell script always gave one and the default would otherwise be
            // a directory under the ssh user's home.
            'target_dir' => EnvSetting::env('BACKUP_DB_TARGET_DIR', '/backup'),
            'gsutil' => EnvSetting::env('BACKUP_DB_GSUTIL', '/usr/lib/google-cloud-sdk/platform/gsutil/gsutil'),
            'bucket' => EnvSetting::env('BACKUP_DB_BUCKET', 'gs://freegle_backup_uk'),
            'compress_threads' => (int) EnvSetting::env('BACKUP_DB_COMPRESS_THREADS', 4),
            'alert_email' => EnvSetting::env('BACKUP_DB_ALERT_EMAIL', 'geek-alerts@ilovefreegle.org'),
        ],
    ],

    'branding' => [
        'name' => EnvSetting::env('FREEGLE_SITE_NAME', 'Freegle'),
        'logo_url' => EnvSetting::env('FREEGLE_LOGO_URL', 'https://www.ilovefreegle.org/icon.png'),
        'modtools_logo_url' => EnvSetting::env('MODTOOLS_LOGO_URL', 'https://modtools.org/icon_modtools.png'),
        'registered_address' => EnvSetting::env('FREEGLE_REGISTERED_ADDRESS', '64a North Road, Ormesby, Great Yarmouth, Norfolk NR29 3LE'),
    ],

    'mail' => [
        'noreply_addr' => EnvSetting::env('FREEGLE_NOREPLY_ADDR', 'noreply@ilovefreegle.org'),
        'user_domain' => EnvSetting::env('FREEGLE_USER_DOMAIN', 'users.ilovefreegle.org'),
        'group_domain' => EnvSetting::env('FREEGLE_GROUP_DOMAIN', 'groups.ilovefreegle.org'),
        // Internal domains that should be excluded when selecting a user's preferred email.
        // These are Freegle-internal addresses that can't receive external mail.
        // Matches the legacy V1 PHP implementation's Mail::ourDomain() + GROUP_DOMAIN + yahoogroups.
        'internal_domains' => [
            'users.ilovefreegle.org',
            'groups.ilovefreegle.org',
            'direct.ilovefreegle.org',
            'republisher.freegle.in',
            // Our own ModTools site. It has no MX and its A record is a static
            // web host, so postfix falls back to that per RFC, tries port 25
            // against a web server and times out - a transient failure by SMTP
            // rules, so it retried for the full queue lifetime and expired
            // without ever marking anyone bouncing. The 112 accounts here are
            // synthetic (modbot, confirmmod-*, modconfirm-*) and not one has
            // another address, so nobody loses mail they could have received.
            'modtools.org',
        ],
        'excluded_domain_patterns' => [
            '@yahoogroups.',
        ],
        // Email logging - send BCC copies of specific email types for debugging/monitoring.
        // Format: comma-separated list of email types to log (e.g., "Welcome,ChatNotification").
        'log_types' => EnvSetting::env('FREEGLE_MAIL_LOG_TYPES', ''),
        'log_address' => EnvSetting::env('FREEGLE_MAIL_LOG_ADDRESS', ''),
        // Email types enabled for sending from iznik-batch.
        // Comma-separated list of email type names that this system should send.
        // Email types: Welcome, ChatNotification, etc.
        // If empty, NO emails will be sent (fail-safe default).
        'enabled_types' => EnvSetting::env('FREEGLE_MAIL_ENABLED_TYPES', ''),
        // Open/click tracking (the email_tracking row, tracked links, the pixel).
        // Off, every mailable's tracked*() helpers hand back the plain destination
        // URL and no email_tracking row is written - for deployments whose API
        // does not serve the tracking redirect/pixel endpoints.
        'tracking_enabled' => filter_var(EnvSetting::env('FREEGLE_MAIL_TRACKING_ENABLED', true), FILTER_VALIDATE_BOOLEAN),
        // GeekAlerts email for system alerts and failure notifications.
        'geek_alerts_addr' => EnvSetting::env('FREEGLE_GEEK_ALERTS_ADDR', 'geek-alerts@ilovefreegle.org'),
        // Geeks address for system emails (FROM address for reports etc).
        'geeks_addr' => EnvSetting::env('FREEGLE_GEEKS_ADDR', 'geeks@ilovefreegle.org'),
        // Support address for user-facing support.
        'support_addr' => EnvSetting::env('FREEGLE_SUPPORT_ADDR', 'support@ilovefreegle.org'),
        // ChitChat support - receives newsfeed report emails.
        'chitchat_support_addr' => EnvSetting::env('FREEGLE_CHITCHAT_SUPPORT_ADDR', 'support@ilovefreegle.org'),
        // Spam team - receives chat reports where the two users share no group.
        'spam_addr' => EnvSetting::env('FREEGLE_SPAM_ADDR', EnvSetting::env('FREEGLE_SUPPORT_ADDR', 'support@ilovefreegle.org')),
        // Partnerships address for charity partner signups.
        'partnerships_addr' => EnvSetting::env('FREEGLE_PARTNERSHIPS_ADDR', 'partnerships@ilovefreegle.org'),
        // Info address for donation notifications and general admin emails.
        'info_addr' => EnvSetting::env('FREEGLE_INFO_ADDR', 'info@ilovefreegle.org'),
        // Fundraising address — receives the daily donation summary email.
        'fundraising_addr' => EnvSetting::env('FREEGLE_FUNDRAISING_ADDR', 'info@ilovefreegle.org'),
        // Thanks address — receives the daily thank-prep digest (rich per-donor
        // cards aimed at composing thank-you replies). Defaults to the
        // fundraising address; override to route the digest elsewhere
        // (e.g. directly to Jacky).
        'thanks_addr' => EnvSetting::env('FREEGLE_THANKS_ADDR', EnvSetting::env('FREEGLE_FUNDRAISING_ADDR', 'info@ilovefreegle.org')),
        // Mentors address — volunteer support team who handle escalations.
        'mentors_addr' => EnvSetting::env('FREEGLE_MENTORS_ADDR', 'mentors@ilovefreegle.org'),
        // Central mods / Volunteer Support address — receives the Discourse
        // checkuser / not-signed-up reports (V1 CENTRALMODS_ADDR).
        'centralmods_addr' => EnvSetting::env('FREEGLE_CENTRALMODS_ADDR', 'volunteersupport@ilovefreegle.org'),
        // CC address for donation notification emails (legacy logging).
        'donation_cc_addr' => EnvSetting::env('FREEGLE_DONATION_CC_ADDR', 'log@ehibbert.org.uk'),
        // TrashNothing contact that receives the monthly LoveJunk invoice request
        // (V1 TN_ADDR). Held in env as it's a partner contact; no committed default.
        'tn_invoice_addr' => EnvSetting::env('FREEGLE_TN_INVOICE_ADDR', ''),
        // Treasurer address quoted in the invoice body — where TN should send the
        // PDF invoice (V1 TREASURER_ADDR).
        'treasurer_addr' => EnvSetting::env('FREEGLE_TREASURER_ADDR', 'treasurer@ilovefreegle.org'),
        // Modbot email — the automated moderator account; excluded from mod-welfare checks.
        'moderator_email' => EnvSetting::env('FREEGLE_MODERATOR_EMAIL', 'modbot@users.ilovefreegle.org'),
        // Trash Nothing domain for incoming mail detection
        'trashnothing_domain' => EnvSetting::env('FREEGLE_TRASHNOTHING_DOMAIN', 'trashnothing.com'),
        // Trash Nothing shared secret for mail authentication (skips spam check)
        'trashnothing_secret' => EnvSetting::env('FREEGLE_TRASHNOTHING_SECRET', ''),

        // Deferral-aware suppression (mail:deferrals:scan).
        //
        // Our relay 250-accepts a message and only later finds the receiving
        // provider will not take it, so nothing in the sending path can see a
        // deferral. This block configures the probe that reads the relay's
        // own queue and the thresholds that decide when to stop generating.
        'deferrals' => [
            // Master switch. Off means the command no-ops and is not even
            // scheduled, matching how ripple/firstreply are gated.
            'enabled' => (bool) EnvSetting::env('FREEGLE_MAIL_DEFERRALS_ENABLED', true),

            // ssh target for the outbound relay, e.g. "deferrals@10.0.0.1".
            // As with FREEGLE_MONITORING_HOSTS the estate's topology lives
            // ONLY in the environment (.env.background on the batch host),
            // never in committed code. Empty = disabled (dev/CI).
            'host' => EnvSetting::env('FREEGLE_MAIL_DEFERRALS_HOST', ''),

            // Private key path INSIDE the container, bind-mounted from
            // MAIL_DEFERRALS_SSH_KEY_HOST_PATH. Deliberately its own key
            // rather than the monitoring one: that key is a root shell across
            // the whole estate, whereas this only ever needs to read a queue.
            // Ops restricts it with a forced command in authorized_keys.
            'ssh_key' => EnvSetting::env('FREEGLE_MAIL_DEFERRALS_SSH_KEY', '/etc/mail-deferrals-ssh-key'),

            // Longer than the monitoring probe's 30s: during an incident the
            // queue listing is the bulk of the payload, and a timeout here
            // means flying blind for another cycle.
            'ssh_timeout_seconds' => (int) EnvSetting::env('FREEGLE_MAIL_DEFERRALS_SSH_TIMEOUT', 120),

            // Cap on the queue listing we will pull back, so a runaway queue
            // cannot exhaust PHP's memory. Truncation is reported and only
            // ever understates the counts, which is safe against thresholds
            // that are themselves lower bounds.
            'max_queue_bytes' => (int) EnvSetting::env('FREEGLE_MAIL_DEFERRALS_MAX_QUEUE_BYTES', 64 * 1024 * 1024),

            // MX-group tier. Suppress a relay family once this many of its
            // messages are deferred AND deliveries to it have all but
            // stopped. During the 2026-08-15 Yahoo incident the ratio was
            // about one delivery an hour against tens of thousands of
            // deferral events, so this is not a close call in practice.
            'mxgroup_min_deferred' => (int) EnvSetting::env('FREEGLE_MAIL_DEFERRALS_MXGROUP_MIN', 500),
            'mxgroup_max_delivered_per_hour' => (int) EnvSetting::env('FREEGLE_MAIL_DEFERRALS_MXGROUP_MAX_DELIVERED', 10),

            // Per-address tier. Catches "452 4.2.2 ... over quota", which is
            // one person's mailbox rather than our reputation, so it wants a
            // slower and more forgiving trigger.
            'address_min_deferred' => (int) EnvSetting::env('FREEGLE_MAIL_DEFERRALS_ADDRESS_MIN', 5),
            'address_min_hours' => (int) EnvSetting::env('FREEGLE_MAIL_DEFERRALS_ADDRESS_HOURS', 24),

            // Release. Deliveries must have resumed and the deferred count
            // must have fallen below this for two consecutive scans, so a
            // single quiet scan inside a backoff window cannot reopen the
            // floodgates.
            'release_max_deferred' => (int) EnvSetting::env('FREEGLE_MAIL_DEFERRALS_RELEASE_MAX', 100),
            'release_clear_scans' => (int) EnvSetting::env('FREEGLE_MAIL_DEFERRALS_RELEASE_SCANS', 2),

            // How long a suppression may stand without the scan confirming it
            // still applies. If the probe breaks we must fail open rather
            // than silently stop mailing a provider for ever.
            'stale_after_hours' => (int) EnvSetting::env('FREEGLE_MAIL_DEFERRALS_STALE_HOURS', 24),
        ],

        // What the delayed view shows about the queue itself, as opposed to
        // which providers are refusing us. Mail waiting behind our own rate
        // limits is not a fault and raises no alarm anywhere, so without this
        // a backlog hours deep is invisible.
        'relay_queue' => [
            // Two ways in, because depth and age catch different failures:
            // a domain qualifies on either.
            'min_queued' => (int) EnvSetting::env('FREEGLE_MAIL_RELAY_QUEUE_MIN', 25),
            'min_age_minutes' => (int) EnvSetting::env('FREEGLE_MAIL_RELAY_QUEUE_MIN_AGE', 120),
            // An estate-wide episode names thousands of domains and nobody
            // reads the hundredth.
            'max_rows' => (int) EnvSetting::env('FREEGLE_MAIL_RELAY_QUEUE_MAX_ROWS', 500),
        ],

        // Reading the relay's maillog into logs_emails, so a member can be
        // told whether we actually sent them something. Replaces V1's
        // scripts/cron/eximlogs.php, which ran from root's crontab on the
        // relay itself.
        'relay_logs' => [
            'enabled' => (bool) EnvSetting::env('FREEGLE_MAIL_RELAY_LOGS_ENABLED', true),

            // ssh target, same shape and same restricted account as the
            // deferral probe - it needs only to read a file the `adm` group
            // can already read. Topology lives ONLY in the environment.
            // Empty = disabled (dev/CI).
            'host' => EnvSetting::env('FREEGLE_MAIL_RELAY_LOGS_HOST', EnvSetting::env('FREEGLE_MAIL_DEFERRALS_HOST', '')),

            // Same restricted key as the deferral probe: this only reads a log
            // file the relay account can already read.
            'ssh_key' => EnvSetting::env('FREEGLE_MAIL_RELAY_LOGS_SSH_KEY', EnvSetting::env('FREEGLE_MAIL_DEFERRALS_SSH_KEY', '/etc/mail-deferrals-ssh-key')),
            'ssh_timeout_seconds' => (int) EnvSetting::env('FREEGLE_MAIL_RELAY_LOGS_SSH_TIMEOUT', 120),

            'path' => EnvSetting::env('FREEGLE_MAIL_RELAY_LOGS_PATH', '/var/log/mail.log'),

            // We keep a byte offset and fetch only what was appended, which is
            // about 5MB a run. The cap is for the case where the offset is
            // lost: without it the first run afterwards would pull the whole
            // multi-gigabyte log through ssh and into PHP's memory, every run,
            // for ever. Skipping ahead loses some history, which is the better
            // of the two failures.
            // A ten-minute slice is about 5MB, so this is generous headroom
            // rather than a target. It has to cross ssh and be held in memory,
            // so it is not sized in tens of megabytes.
            'max_slice_bytes' => (int) EnvSetting::env('FREEGLE_MAIL_RELAY_LOGS_MAX_SLICE_BYTES', 16 * 1024 * 1024),

            // The relay hands paced providers to a second postfix instance
            // over a loopback hop. That hop logs exactly like a delivery, so
            // it must not be recorded as one. Two independent signals, so that
            // one going stale on its own cannot quietly turn hops back into
            // "sent". Keep in step with scripts/bulk2/ip-warmup.sh.
            'handover_port' => (int) EnvSetting::env('FREEGLE_MAIL_RELAY_LOGS_HANDOVER_PORT', 10026),
            'handover_transport' => EnvSetting::env('FREEGLE_MAIL_RELAY_LOGS_HANDOVER_TRANSPORT', 'relaywarm'),
        ],
    ],

    'mod_welfare' => [
        // Paused 2026-08-03: mentors asked us to stop the weekly "X does not
        // have an active owner" alerts for now. Set to true to resume.
        'notify_no_owner' => EnvSetting::env('FREEGLE_MOD_WELFARE_NOTIFY_NO_OWNER', false),
    ],

    'trashnothing' => [
        // Two TrashNothing APIs, two keys. api_key is the PARTNER key for the
        // /fd/api endpoints (ratings, user-changes; sent as ?key=). The posts
        // sync reads the PUBLIC developer API (trashnothing.com/api/v1.4, sent
        // as ?api_key=), which accepts only a key issued at
        // trashnothing.com/app/developer: the partner key gets "Invalid api_key
        // parameter", and the partner endpoints reject a developer key in turn.
        // public_api_key falls back to api_key only so a dev environment with a
        // single key still runs; production needs both set.
        'api_key' => EnvSetting::env('FREEGLE_TN_API_KEY', ''),
        'public_api_key' => EnvSetting::env('FREEGLE_TN_PUBLIC_API_KEY', EnvSetting::env('FREEGLE_TN_API_KEY', '')),
        'api_base_url' => EnvSetting::env('FREEGLE_TN_API_BASE_URL', 'https://trashnothing.com/fd/api'),
        'sync_date_file' => EnvSetting::env('FREEGLE_TN_SYNC_DATE_FILE', '/etc/tn_sync_last_date.txt'),
        // MASTER CUTOVER SWITCH for TN group posts. Default false (disabled) so the
        // email path stays authoritative until parity is confirmed. Flipping it to
        // true moves the whole post pipeline over in one step:
        //
        //   - tn:sync runs PostSyncer, so posts are ingested from the TN API
        //     (TNSyncCommand).
        //   - The email path STOPS routing TN group posts — they are still archived,
        //     which is what makes the archive an independent witness
        //     (TnEmailRoutingGate; callers IncomingMailController/IncomingMailCommand).
        //   - tn:verify-email-coverage starts running hourly, checking the archive
        //     against what the API path ingested (routes/console.php).
        //   - TN posts become eligible for rippling, because the API path ingests only
        //     the source post and discards TN's per-group copies, so the post now lives
        //     on ONE group and Freegle's own rippling does the cross-posting
        //     (Ripple\ExpandService::rippleIntoNewGroups).
        //   - The tn:sync (posts) scheduled-outcome check becomes live
        //     (ScheduledOutcomeRegistry).
        //
        // Deliberately ONE flag rather than the staged pair the plan first envisaged:
        // API-on-with-email-still-routing double-writes the same post, and
        // email-off-with-API-off drops TN posts entirely. Neither half is safe alone,
        // and pre-cutover comparison is done with `tn:sync --dry-run` / tn:parity-check
        // instead, neither of which needs the email path switched off.
        'ingest_posts_via_api' => EnvSetting::env('FREEGLE_TN_INGEST_POSTS_VIA_API', false),

        // Read TN's chat-messages feed in tn:sync (plans/2026-11-12-tn-api-chat-ingestion.md).
        // Read-only: each record is planned and traced, and nothing is written, because the
        // email path still writes these messages. Also runs tn:chat-parity-check hourly. Off until
        // the parallel run starts.
        'read_chat_feed' => EnvSetting::env('FREEGLE_TN_READ_CHAT_FEED', false),

        // CUTOVER SWITCH for TN members' chat messages, separate from the posts one so the two
        // cut over and roll back on their own. One switch for both halves, because neither is safe
        // alone: on, tn:sync writes what the chat feed carries (ChatMessageSyncer), the email path
        // stops routing the same mail (TnEmailRoutingGate; still archived), tn:verify-chat-coverage
        // runs, and the tn:sync (chat) scheduled-outcome check is live. Off again, the email path
        // routes TN chat mail at once, which is why TN keeps emailing through the soak.
        'ingest_chat_via_api' => EnvSetting::env('FREEGLE_TN_INGEST_CHAT_VIA_API', false),

        // Which kinds of TN chat message the cutover moves (TnChatMessage::KINDS, comma separated),
        // so it can start with some rows of the plan's section 1 and leave the rest on email. Both
        // halves of the switch read this one list.
        'ingest_chat_kinds' => EnvSetting::env('FREEGLE_TN_INGEST_CHAT_KINDS', 'chat_reply,post_reply,user_message,volunteers,report'),

        // Lets tn:chat-parity-check --apply write the API path's messages for real, to compare
        // written rows with the email path's. Only a run on yesterday's discardable clone sets it.
        'parity_allow_writes' => EnvSetting::env('FREEGLE_TN_PARITY_ALLOW_WRITES', false),

        // After the chat cutover, tn:verify-chat-coverage: every TN chat email the archive kept, of a
        // kind the cutover moved, must have been written from the feed. A chat message is written
        // seconds after it is sent, so the window runs an hour behind, well inside the archive's
        // 48 hours. Backfilling a miss is off until the misses seen are understood.
        'verify_chat_coverage' => [
            'lag_minutes' => (int) EnvSetting::env('FREEGLE_TN_VERIFY_CHAT_LAG_MINUTES', 60),
            'window_minutes' => (int) EnvSetting::env('FREEGLE_TN_VERIFY_CHAT_WINDOW_MINUTES', 60),
            'overlap_minutes' => (int) EnvSetting::env('FREEGLE_TN_VERIFY_CHAT_OVERLAP_MINUTES', 15),
            'auto_ingest' => EnvSetting::env('FREEGLE_TN_VERIFY_CHAT_AUTO_INGEST', false),
            // Above this many misses in one run, write none and alert: a mass miss means the sync
            // is broken, and hours-late messages in bulk are worse than paging a person.
            'auto_ingest_max' => (int) EnvSetting::env('FREEGLE_TN_VERIFY_CHAT_AUTO_INGEST_MAX', 20),
            // A message TN dates further back than this is not written late.
            'max_age_hours' => (int) EnvSetting::env('FREEGLE_TN_VERIFY_CHAT_MAX_AGE_HOURS', 24),
        ],

        // Minimum gap between ANY two Trash Nothing API requests, in
        // microseconds. TN allows 2 requests/second and rate-limits per API
        // key, so this is enforced once for the whole run by
        // TrashNothingRateLimiter rather than per endpoint. Set to 0 to
        // disable (the test suite does, via phpunit.xml — Http::fake() never
        // reaches TN, and 750ms per faked request would add minutes).
        'min_request_interval_us' => (int) EnvSetting::env('FREEGLE_TN_MIN_REQUEST_INTERVAL_US', 750000),

        // After a 429, TrashNothingRateLimiter holds every TN request back, in every process, for
        // the response's Retry-After, or back_off_seconds when it has none, and never longer than
        // max_back_off_seconds.
        'back_off_seconds' => (int) EnvSetting::env('FREEGLE_TN_BACK_OFF_SECONDS', 60),
        'max_back_off_seconds' => (int) EnvSetting::env('FREEGLE_TN_MAX_BACK_OFF_SECONDS', 600),

        // Post-cutover coverage verification — tn:verify-email-coverage.
        // See plans/tn-api-post-ingestion.md section S.
        'verify_coverage' => [
            // How far behind real time the verification window runs. Bounded
            // above by the incoming-archive retention (mail:cleanup-archive,
            // 48h): lag + window + headroom for a missed run must stay well
            // inside it, or files are deleted before they are ever checked.
            'lag_hours' => (int) EnvSetting::env('FREEGLE_TN_VERIFY_LAG_HOURS', 8),

            // Window length. Matches the schedule interval so consecutive runs
            // tile the timeline with no gap.
            'window_hours' => (int) EnvSetting::env('FREEGLE_TN_VERIFY_WINDOW_HOURS', 1),

            // Backward overlap, so a post landing on a window boundary is never
            // lost between two runs. Re-checking an already-covered post is
            // free and idempotent, so this errs generous — same reasoning as
            // the sync's own overlap (section B).
            'overlap_minutes' => (int) EnvSetting::env('FREEGLE_TN_VERIFY_OVERLAP_MINUTES', 15),

            // Write genuinely-missing posts back via the API path (section
            // S.5). Defaults FALSE deliberately: ship the verifier
            // report-only until the observed miss population matches what
            // section S.4 predicts, then enable writes.
            'auto_ingest' => EnvSetting::env('FREEGLE_TN_VERIFY_AUTO_INGEST', false),

            // Rail 4. Above this many genuine misses in one run, ingest
            // NOTHING and alert instead: a mass miss means the sync is broken,
            // and quietly backfilling hundreds of hours-late posts is worse
            // than paging a human.
            'auto_ingest_max' => (int) EnvSetting::env('FREEGLE_TN_VERIFY_AUTO_INGEST_MAX', 20),

            // Rail 5. Refuse to backfill a post whose TN date is older than
            // this — a very stale post surfacing suddenly is more likely a data
            // problem than a real miss.
            'max_age_hours' => (int) EnvSetting::env('FREEGLE_TN_VERIFY_MAX_AGE_HOURS', 72),
        ],
    ],

    // Discourse forum REST API (V1 discourse_not_signed_up.php).
    // When api_key is empty the Discourse cron commands skip with a warning.
    'discourse' => [
        'url' => EnvSetting::env('DISCOURSE_URL', 'https://discourse.ilovefreegle.org'),
        'api_key' => EnvSetting::env('DISCOURSE_APIKEY', ''),
        'api_username' => EnvSetting::env('DISCOURSE_API_USERNAME', 'system'),
        // Per-user pacing between Discourse API calls (V1 used usleep(250000)).
        'throttle_us' => (int) EnvSetting::env('DISCOURSE_THROTTLE_US', 250000),
        // Rate-limit retry policy (V1 Utils::curlWithRetry: 60 retries, 1s delay).
        'max_retries' => (int) EnvSetting::env('DISCOURSE_MAX_RETRIES', 60),
        'retry_delay_s' => (int) EnvSetting::env('DISCOURSE_RETRY_DELAY_S', 1),

        // The annual AGM category (discourse:agm). Only staff and this group
        // may start topics in it; everyone else may read and reply.
        'agm' => [
            'announcers_group' => EnvSetting::env('DISCOURSE_AGM_ANNOUNCERS_GROUP', 'Announcers'),
            'colour' => EnvSetting::env('DISCOURSE_AGM_COLOUR', '0088CC'),
            'text_colour' => EnvSetting::env('DISCOURSE_AGM_TEXT_COLOUR', 'FFFFFF'),
            // Seeds the "About the ... category" topic. :name is the category name.
            'description' => EnvSetting::env(
                'DISCOURSE_AGM_DESCRIPTION',
                'All users of Discourse have been put on settings so that they are watching this group. '
                .'You can switch this off, if you wish, by clicking on the user-cog icon at the top of the page '
                .'and then select "+ Tracking" then remove ":name" from your Watched list.'
            ),
        ],
    ],

    // PayPal NVP/SOAP API (V1 paypal_download.php fallback transaction downloader).
    // When username is empty the donations:paypal-download command skips with a warning.
    'paypal' => [
        'username' => EnvSetting::env('PAYPAL_USERNAME', ''),
        'password' => EnvSetting::env('PAYPAL_PASSWORD', ''),
        'signature' => EnvSetting::env('PAYPAL_SIGNATURE', ''),
        // Live NVP endpoint; sandbox is https://api-3t.sandbox.paypal.com/nvp
        'nvp_endpoint' => EnvSetting::env('PAYPAL_NVP_ENDPOINT', 'https://api-3t.paypal.com/nvp'),
        // How many days back to scan for missed transactions.
        'download_days' => (int) EnvSetting::env('PAYPAL_DOWNLOAD_DAYS', 30),
    ],

    // ONS Postcode Directory, for locations:update-postcodes. Blank finds the newest
    // quarterly release on the ONS ArcGIS portal; set it to pin one release's zip.
    'postcodes' => [
        'zip_url' => EnvSetting::env('POSTCODES_ZIP_URL', ''),
    ],

    // First-week ONBOARDING tip sequence (mail:reengage). One short tip a day
    // for a new member's first five days, after the welcome mail. Kept under the
    // "reengage" key/table/dashboard name; the trigger and content are onboarding.
    'reengage' => [
        // Dark-ship gate (mirrors FREEGLE_DIGEST_DAILY_ALLOWLIST):
        //   ''            → send to nobody (default — feature is dark)
        //   '*'           → send to everyone eligible
        //   'a@x,b@y'     → only these recipient addresses (rollout pilot)
        'allowlist' => EnvSetting::env('FREEGLE_REENGAGE_ALLOWLIST', ''),
        // Day the FIRST tip lands (account age in days). 1 leaves day 0 for the
        // welcome mail, so tip 1 arrives the day after joining.
        'start_day' => (int) EnvSetting::env('FREEGLE_ONBOARD_START_DAY', 1),
        // Gap between tips — one a day. Tip N lands on day start_day+(N-1)*gap,
        // i.e. days 1..5 with the defaults.
        'stage_gap_days' => (int) EnvSetting::env('FREEGLE_ONBOARD_STAGE_GAP_DAYS', 1),
        // Never START the sequence for an account already older than this. Stops
        // a first enable from back-blasting everyone who joined recently; a member
        // mid-sequence keeps getting the rest regardless.
        'max_start_days' => (int) EnvSetting::env('FREEGLE_ONBOARD_MAX_START_DAYS', 7),

        // A/B experiment layer. Stays inert by default: rollout_pct=0 means
        // nobody is in the experiment, everyone eligible falls through to the
        // single current 'a' template with NO control holdout — i.e. exactly the
        // pre-experiment behaviour. Ramp with FREEGLE_REENGAGE_EXPERIMENT_ROLLOUT_PCT
        // (0 → 10 → 50 → 100) *on top of* the allowlist gate above, so two
        // independent knobs must both be opened.
        'experiment' => [
            // Salts the deterministic per-user bucket; bump to reshuffle arms
            // for a brand-new experiment (do NOT bump mid-experiment).
            'name' => EnvSetting::env('FREEGLE_REENGAGE_EXPERIMENT', 'reengage-v1'),
            // Fraction of eligible users pulled into the experiment (0-100).
            // Those outside it get the default 'a' arm with no holdout.
            'rollout_pct' => (int) EnvSetting::env('FREEGLE_REENGAGE_EXPERIMENT_ROLLOUT_PCT', 0),
            // Arm split over the 0-99 bucket space (inclusive, must tile 0-99).
            // 'control' is a REAL holdout: recorded but never mailed, so lift is
            // measurable. 'a' = current copy, 'b' = alternate copy variant.
            'arms' => [
                'control' => ['from' => 0, 'to' => 19],   // 20% holdout
                'a' => ['from' => 20, 'to' => 59],        // 40% current copy
                'b' => ['from' => 60, 'to' => 99],        // 40% alternate copy
            ],
            // Window (days after a send) in which a login/reply/post counts as
            // re-engagement caused by the mail, written by mail:reengage-outcomes.
            'outcome_window_days' => (int) EnvSetting::env('FREEGLE_REENGAGE_OUTCOME_WINDOW_DAYS', 14),
        ],
    ],

    'digest' => [
        // Safety gate for the unified-digest IMMEDIATE mode.
        //   ''  or '*'      → allow all users (the normal production state)
        //   'a@x.com,b@y'   → restrict immediate emails to those addresses
        //
        // Default is '*' (everyone) — V1's bulk3 `digest.php -i -1` cron was
        // disabled on 2026-05-27 so this is the only source of immediate
        // notifications. Set FREEGLE_DIGEST_IMMEDIATE_ALLOWLIST in env to
        // restrict (e.g. a comma-separated list for a re-pilot).
        'immediate_allowlist' => EnvSetting::env('FREEGLE_DIGEST_IMMEDIATE_ALLOWLIST', '*'),

        // Safety gate for the unified-digest DAILY mode ("What's New").
        //   ''              → send to NOBODY (the default). V1's bulk3
        //                     `digest.php -i 24` cron still owns daily, so an
        //                     unconfigured deploy can't double-mail everyone.
        //   'a@x.com,b@y'   → send the new-format daily digest to those pilot
        //                     addresses IN ADDITION to V1's daily mail, so we
        //                     can compare formats (and exercise tracking) on a
        //                     single recipient before any cutover.
        //   '*'             → everyone (the eventual full cutover switch).
        // The scheduled `mail:digest:unified --mode=daily` is inert until this
        // is set; an explicit `--user=` bypasses the gate for manual sampling.
        'daily_allowlist' => EnvSetting::env('FREEGLE_DIGEST_DAILY_ALLOWLIST', ''),

        // Score multiplier for a daily-digest post the recipient has already had a
        // chance to see (an in-app view, or an opened/clicked digest that contained
        // it). Below 1 sinks seen posts beneath fresh ones without hard-dropping them.
        //
        // Lived in a SECOND 'digest' key earlier in this file until 2026-08-14. PHP
        // keeps only the last duplicate, so that block was discarded wholesale and
        // FREEGLE_DIGEST_SEEN_PENALTY did nothing at all — UnifiedDigestService only
        // behaved because config()'s own default (the same 0.15) covered the gap.
        // Keep every digest setting in this one array.
        'seen_penalty' => (float) EnvSetting::env('FREEGLE_DIGEST_SEEN_PENALTY', 0.15),
    ],

    // Firebase Cloud Messaging for push notifications
    'firebase' => [
        'credentials_path' => EnvSetting::env('FIREBASE_CREDENTIALS_PATH', '/etc/firebase.json'),
    ],

    // Safety gate for the daily new-posts push notification (push:daily-posts).
    //   ''   → send to NOBODY (the default). Safe to deploy — no pushes are
    //          sent until an operator explicitly enables via env.
    //   '*'  → all eligible users (FD-app token + opted-in).
    //   'a@x.com,b@y' → comma-separated email list for pilot testing.
    // An explicit --user= on the command bypasses this gate for manual sampling.
    'posts_push_allowlist' => EnvSetting::env('FREEGLE_POSTS_PUSH_ALLOWLIST', ''),

    'images' => [
        // Image domain for user profile images
        'domain' => EnvSetting::env('FREEGLE_IMAGES_DOMAIN', 'https://images.ilovefreegle.org'),
        // Where images V1 archived are served from: Azure's container until the cut-over, then
        // https://images.ilovefreegle.org/archive (docs/ops/runbooks/azure-archive-migration.md).
        // The Go API reads IMAGE_ARCHIVED_DOMAIN, without the scheme; the two must name the same place.
        'archived_domain' => EnvSetting::env('FREEGLE_IMAGES_ARCHIVED_DOMAIN', 'https://freegle.blob.core.windows.net/images'),

        // Base URLs for source images
        'welcome1' => EnvSetting::env('FREEGLE_WELCOME_IMAGE1', 'https://www.ilovefreegle.org/images/welcome1.jpg'),
        'welcome2' => EnvSetting::env('FREEGLE_WELCOME_IMAGE2', 'https://www.ilovefreegle.org/images/welcome2.jpg'),
        'welcome3' => EnvSetting::env('FREEGLE_WELCOME_IMAGE3', 'https://www.ilovefreegle.org/images/welcome3.jpg'),
        // Email assets (icons and small graphics for email templates)
        'email_assets' => EnvSetting::env('FREEGLE_EMAIL_ASSETS_URL', 'https://www.ilovefreegle.org/emailimages'),

        // Rule images for welcome emails (from email_assets folder)
        // Payment marks shown under donate buttons (Apple Pay / Google Pay /
        // PayPal / card), so the low-friction options are visible before the
        // click rather than only after it.
        'paymethods' => EnvSetting::env('FREEGLE_PAYMETHODS_IMAGE', 'https://www.ilovefreegle.org/emailimages/paymethods.png'),

        'rule_free' => EnvSetting::env('FREEGLE_RULE_FREE_IMAGE', 'https://www.ilovefreegle.org/emailimages/rule-free.png'),
        'rule_nice' => EnvSetting::env('FREEGLE_RULE_NICE_IMAGE', 'https://www.ilovefreegle.org/emailimages/rule-nice.png'),
        'rule_safe' => EnvSetting::env('FREEGLE_RULE_SAFE_IMAGE', 'https://www.ilovefreegle.org/emailimages/rule-safe.png'),

        // Placeholder images for posts without photos (digest emails).
        // Type-specific: green OFFER / blue WANTED, matching the in-app
        // MessagePhotoPlaceholder gradients. Served from the user site
        // (iznik-nuxt3/public/placeholder-offer.png / placeholder-wanted.png).
        'offer_placeholder' => EnvSetting::env('FREEGLE_OFFER_PLACEHOLDER', 'https://www.ilovefreegle.org/placeholder-offer.png'),
        'wanted_placeholder' => EnvSetting::env('FREEGLE_WANTED_PLACEHOLDER', 'https://www.ilovefreegle.org/placeholder-wanted.png'),
    ],

    // GeoIP database for IP country lookups. Defaults to the copy bundled in
    // the repo (resources/geoip) so the lookup works out of the box wherever
    // the app is deployed - no separately-provisioned mmdb file required.
    // GEOIP_MMDB_PATH can point at a system-managed/fresher database.
    'geoip' => [
        'mmdb_path' => EnvSetting::env('GEOIP_MMDB_PATH', base_path('resources/geoip/GeoLite2-Country.mmdb')),
    ],

    // The image object store. Uploads keep going through tusd; what changes is
    // where a finished upload is kept. Off by default: the schedule only runs
    // the pusher and the bucket check when this is on, and it is turned on in
    // production once images:object-store-check has passed against the real
    // bucket (docs/ops/runbooks/images-to-object-storage.md).
    'image_store' => [
        'enabled' => (bool) EnvSetting::env('IMAGE_STORE_ENABLED', false),
        // A completed upload is pushed only after it has been unchanged this
        // long, so a client that is still reading its own upload back through
        // the delivery cache never sees a gap.
        'push_grace_seconds' => (int) EnvSetting::env('IMAGE_STORE_PUSH_GRACE_SECONDS', 60),
        'push_limit' => (int) EnvSetting::env('IMAGE_STORE_PUSH_LIMIT', 500),
        // An upload that never reaches its declared length is deleted after this.
        'abandon_hours' => (int) EnvSetting::env('IMAGE_STORE_ABANDON_HOURS', 24),
    ],

    // Copy of V1's archived images off Azure into the images bucket, paced to the free egress
    // (docs/ops/runbooks/azure-archive-migration.md). Nothing is fetched unless `enabled` is on AND
    // the read-only Azure app below can show Azure's own egress and cost figures.
    'azure_archive' => [
        // Only true or 1 turns it on.
        'enabled' => EnvSetting::flag(EnvSetting::env('AZURE_ARCHIVE_ENABLED', false)),
        // Where the blobs are read from: the public container, no key needed.
        'source_url' => EnvSetting::env('AZURE_ARCHIVE_SOURCE_URL', 'https://freegle.blob.core.windows.net/images'),
        // Key prefix in the images bucket.
        'key_prefix' => EnvSetting::env('AZURE_ARCHIVE_KEY_PREFIX', 'archive/'),
        // The read-only app registration: Monitoring Reader on the storage account, Cost
        // Management Reader and Billing Reader on the subscription.
        'tenant_id' => EnvSetting::env('AZURE_ARCHIVE_TENANT_ID', ''),
        'client_id' => EnvSetting::env('AZURE_ARCHIVE_CLIENT_ID', ''),
        'client_secret' => EnvSetting::env('AZURE_ARCHIVE_CLIENT_SECRET', ''),
        'subscription_id' => EnvSetting::env('AZURE_ARCHIVE_SUBSCRIPTION_ID', ''),
        // Full resource id of the storage account. Blank: found by name in the subscription.
        'storage_account_id' => EnvSetting::env('AZURE_ARCHIVE_STORAGE_ACCOUNT_ID', ''),
        'storage_account_name' => EnvSetting::env('AZURE_ARCHIVE_STORAGE_ACCOUNT_NAME', 'freegle'),
        // Azure's free internet egress is 100 GB a month. Any trailing 31 days of egress, members'
        // views included, is kept under this, so every billing month is too, whatever day it
        // starts on. The gap to 100 is the margin for error.
        'ceiling_gb' => (float) EnvSetting::env('AZURE_ARCHIVE_CEILING_GB', 80),
        // Members' own views are assumed to grow by this factor when reserving room for them.
        'site_growth' => (float) EnvSetting::env('AZURE_ARCHIVE_SITE_GROWTH', 1.25),
        // Most one run may fetch, so a run stays short and the figures are re-read often.
        'run_max_mb' => (int) EnvSetting::env('AZURE_ARCHIVE_RUN_MAX_MB', 1024),
        // Longest one run may take, well inside the copy command's hour-long lock.
        'run_max_minutes' => (int) EnvSetting::env('AZURE_ARCHIVE_RUN_MAX_MINUTES', 40),
        // Azure's metrics are refused as stale when their newest point is older than this.
        'metrics_max_age_minutes' => (int) EnvSetting::env('AZURE_ARCHIVE_METRICS_MAX_AGE_MINUTES', 180),
        // Our own fetches this recent are added on top of Azure's figure, which may not have them yet.
        'metrics_lag_minutes' => (int) EnvSetting::env('AZURE_ARCHIVE_METRICS_LAG_MINUTES', 120),
        // The cost check can only be skipped by setting this false on purpose: some offers do not
        // support Cost Management. Then the bill must be read in the portal instead.
        // Turning it off also turns off the stop on a bandwidth charge, because the charge cannot be
        // seen. Only false or 0 turns it off.
        'require_cost_check' => \App\Services\AzureArchive\ArchiveSwitch::onUnlessFalse(EnvSetting::env('AZURE_ARCHIVE_REQUIRE_COST_CHECK', true)),
        // Store the lossless jpegtran optimisation when it is smaller and decodes to the same pixels.
        'optimise' => \App\Services\AzureArchive\ArchiveSwitch::onUnlessFalse(EnvSetting::env('AZURE_ARCHIVE_OPTIMISE', true)),
        // The public address the archived images are served from (the frontend-nginx chain), used
        // by azure-archive:check-serving. Blank: the check is skipped.
        'serving_url' => EnvSetting::env('AZURE_ARCHIVE_SERVING_URL', 'https://images.ilovefreegle.org/archive'),
    ],

    // TUS uploader for AI-generated images
    // Cloudflare Workers AI, which draws the post and job illustrations (Flux Schnell). The same
    // account and token the Go API uses for its on-demand images.
    'cloudflare_ai' => [
        'account_id' => EnvSetting::env('CLOUDFLARE_ACCOUNT_ID'),
        'token' => EnvSetting::env('CLOUDFLARE_AI_TOKEN'),
        'base' => EnvSetting::env('CLOUDFLARE_API_BASE', 'https://api.cloudflare.com'),
    ],

    'tus_uploader' => EnvSetting::env('TUS_UPLOADER', 'https://uploads.ilovefreegle.org:8080'),

    /*
    |--------------------------------------------------------------------------
    | Image Delivery Service
    |--------------------------------------------------------------------------
    |
    | Configuration for the image delivery/resizing service (weserv/images).
    | All email images should use this service for optimal sizing.
    |
    */

    'delivery' => [
        'base_url' => EnvSetting::env('FREEGLE_DELIVERY_URL', 'https://delivery.ilovefreegle.org'),
    ],

    /*
    |--------------------------------------------------------------------------
    | Geospatial Settings
    |--------------------------------------------------------------------------
    |
    | SRID 3857 is the Web Mercator projection used for geospatial data.
    |
    */

    'srid' => EnvSetting::env('FREEGLE_SRID', 3857),

    /*
    |--------------------------------------------------------------------------
    | Community News
    |--------------------------------------------------------------------------
    |
    | The area-based local-news digest: a weekly Freegle-branded email plus a
    | ChitChat (newsfeed) engagement trial. See docs/COMMUNITY-NEWS.md.
    |
    */
    'communitynews' => [
        // Global kill switch for the SCHEDULED runs (manual artisan invocation
        // always works). Off by default so nothing fires until ops opts in.
        'enabled' => (bool) EnvSetting::env('COMMUNITY_NEWS_ENABLED', false),

        // Anthropic key (shared with the eee reference labeller) + model for the
        // research-and-write call. Defaults to Opus; override for cost/latency.
        'anthropic_api_key' => EnvSetting::env('ANTHROPIC_API_KEY', ''),
        'model'             => EnvSetting::env('COMMUNITY_NEWS_MODEL', 'claude-opus-4-8'),

        // Run the research on a Claude SUBSCRIPTION instead of a metered API key:
        // set CLAUDE_CODE_OAUTH_TOKEN (from `claude setup-token`). When present it
        // takes precedence over anthropic_api_key, and research shells out to the
        // `claude` CLI (WebSearch tool) rather than the raw Messages API — a raw
        // OAuth Bearer call to /v1/messages is not supported by Anthropic. Needs
        // the `claude` CLI in the container (the batch image installs it).
        'oauth_token' => EnvSetting::env('COMMUNITY_NEWS_OAUTH_TOKEN', EnvSetting::env('CLAUDE_CODE_OAUTH_TOKEN', '')),
        // Override the CLI binary / its config dir (blank => a clean per-run temp
        // dir, so this repo's Claude hooks/skills/settings don't load into the job).
        'claude_bin'        => EnvSetting::env('COMMUNITY_NEWS_CLAUDE_BIN', 'claude'),
        'claude_config_dir' => EnvSetting::env('COMMUNITY_NEWS_CLAUDE_CONFIG_DIR', ''),

        // Post to ChitChat / send the digest AS this account ("Freegle").
        'system_user_email' => EnvSetting::env('COMMUNITY_NEWS_SYSTEM_USER_EMAIL', EnvSetting::env('FREEGLE_NOREPLY_ADDR', 'noreply@ilovefreegle.org')),

        // Anchor radius: an enabled group is anchored on a town within this many miles
        // (the town names the area - the searchable unit); with none, the group stands
        // alone as its own area. Candidates are the curated towns and the places
        // gazetteer; CommunityNewsAreaService::anchorFor says which wins.
        'area_cluster_miles' => (float) EnvSetting::env('COMMUNITY_NEWS_AREA_MILES', 20),

        // A curated town this close wins outright. Failing that, the closest place of at
        // least this population within this many miles - so an area is named after a
        // town people know, not the village or neighbourhood nearest the group's point.
        'anchor_town_miles' => (float) EnvSetting::env('COMMUNITY_NEWS_ANCHOR_TOWN_MILES', 3),
        'anchor_place_min_population' => (int) EnvSetting::env('COMMUNITY_NEWS_ANCHOR_PLACE_POPULATION', 10000),
        'anchor_place_miles' => (float) EnvSetting::env('COMMUNITY_NEWS_ANCHOR_PLACE_MILES', 6),

        // How many of an area's places to name in the research prompt, biggest
        // first. Areas hold a median of 6 and a p90 of 14, so this covers most
        // of them whole; past that the list crowds out the instructions without
        // telling the model anything it will use.
        'places_per_area' => (int) EnvSetting::env('COMMUNITY_NEWS_PLACES_PER_AREA', 8),

        // How many nuggets the researcher aims to produce per area.
        'items_per_area' => (int) EnvSetting::env('COMMUNITY_NEWS_ITEMS_PER_AREA', 6),

        // ChitChat drip trial: items per post, and the minimum days between
        // posts for one area.
        'chitchat_items_per_post' => (int) EnvSetting::env('COMMUNITY_NEWS_CHITCHAT_ITEMS', 1),
        'chitchat_min_days'       => (int) EnvSetting::env('COMMUNITY_NEWS_CHITCHAT_MIN_DAYS', 3),
        // Areas researched per hourly run, oldest first. 461 areas every 3 days is about 6.4 an hour, so 7
        // keeps up while never sending them all in one run (the subscription is shared with the AI support helper).
        'research_max_per_run'    => (int) EnvSetting::env('COMMUNITY_NEWS_RESEARCH_MAX_PER_RUN', 7),

        // Weekly email: minimum days between digests for one area, and how many
        // items to include.
        'email_min_days'  => (int) EnvSetting::env('COMMUNITY_NEWS_EMAIL_MIN_DAYS', 7),
        'email_max_items' => (int) EnvSetting::env('COMMUNITY_NEWS_EMAIL_MAX_ITEMS', 6),

        // Safety bound on the Anthropic server-tool (web_search) loop.
        'max_search_iterations' => (int) EnvSetting::env('COMMUNITY_NEWS_MAX_SEARCH_ITER', 8),

        // How many days a researched item stays eligible for posting/emailing.
        'item_freshness_days' => (int) EnvSetting::env('COMMUNITY_NEWS_ITEM_FRESHNESS_DAYS', 10),

        // Staleness guards (SourceFreshness): stop the research model dressing up
        // an old source as something happening now.
        //
        // How old a dated news ARTICLE may be and still be announcing a current
        // event. Only applied to og:type=article pages carrying an explicit
        // article:published_time - on an evergreen page that date is just when
        // the page was created, and trusting it rejects live events.
        'source_max_age_days' => (int) EnvSetting::env('COMMUNITY_NEWS_SOURCE_MAX_AGE_DAYS', 365),

        // How long the same URL stays deduped within one area, so repeated
        // research runs don't write up the same story again and again.
        'source_dedup_days' => (int) EnvSetting::env('COMMUNITY_NEWS_SOURCE_DEDUP_DAYS', 180),

        // Read the year off the source's own picture and drop the item when the
        // picture advertises an earlier one (the 2014 RiverFest poster). Needs
        // anthropic_api_key; silently skipped without it.
        'check_image_year' => (bool) EnvSetting::env('COMMUNITY_NEWS_CHECK_IMAGE_YEAR', true),
        // Deliberately a small, fast model: this is short OCR-shaped work run
        // once per researched item, not the research itself. Override to raise it.
        'vision_model' => EnvSetting::env('COMMUNITY_NEWS_VISION_MODEL', 'claude-haiku-4-5'),

        // Curated per-place source store (JSON files). Research seeds the model
        // with these known-good local feeds, health-checks them each run, and
        // re-discovers new ones roughly quarterly. See
        // data/community-news-sources/README.md.
        'sources_path' => EnvSetting::env('COMMUNITY_NEWS_SOURCES_PATH', base_path('data/community-news-sources')),
        'source_recheck_hours' => (int) EnvSetting::env('COMMUNITY_NEWS_SOURCE_RECHECK_HOURS', 24),
        'source_dead_after' => (int) EnvSetting::env('COMMUNITY_NEWS_SOURCE_DEAD_AFTER', 3),
        'source_discovery_days' => (int) EnvSetting::env('COMMUNITY_NEWS_SOURCE_DISCOVERY_DAYS', 90),
    ],

    // The spatial-knn "finder" service (iznik-spatial-go). SPATIAL_KNN_URL is the
    // canonical name (also used by the Go client). NB: SPATIAL_SERVER_URL is taken
    // by the routing/isochrone server elsewhere, so it must NOT be relied on here —
    // it's only a last-resort legacy fallback. The admin (rebuild/remove/upsert)
    // API is the same host on the next port; derive it from SPATIAL_KNN_URL so any
    // container that sets SPATIAL_KNN_URL gets a working admin URL for free.
    'spatial_server_url' => EnvSetting::env('SPATIAL_KNN_URL', EnvSetting::env('SPATIAL_SERVER_URL', 'http://localhost:8194')),
    'spatial_admin_url' => EnvSetting::env('SPATIAL_KNN_ADMIN_URL', EnvSetting::env('SPATIAL_ADMIN_URL', str_replace(
        ':8194',
        ':8195',
        EnvSetting::env('SPATIAL_KNN_URL', 'http://localhost:8194')
    ))),
    'spatial_data_dir' => EnvSetting::env('SPATIAL_DATA_DIR', '/data'),

    // The routing/isochrone server (iznik-routing-go) — DISTINCT from the KNN
    // finder above. Hosts GET /v1/ripple-schedule and /v1/fairness, called over
    // HTTP by the ripple:expand reach engine from inside the existing batch
    // container (no new container).
    //
    // The routing server listens on TWO ports: the external port (SPATIAL_PORT,
    // 8196) requires a moderator JWT, while the internal port (SPATIAL_INTERNAL_PORT,
    // 8194) is unauthenticated and intended for trusted backend services — which is
    // exactly this engine (it has no user JWT). So we target the internal port.
    // Set ROUTING_SERVER_URL in any environment whose routing server is not reachable
    // at the default below (it must point at the routing server's INTERNAL/no-auth
    // port, NOT the KNN finder and NOT the JWT-guarded external port).
    'routing_server_url' => EnvSetting::env('ROUTING_SERVER_URL', 'http://spatial:8194'),

    // The Browse window (MessageSpatialService::RECENT_DAYS) went from 31 to 90 days. It
    // grows one day a day from this date, so posts that had already left Browse do not all
    // come back at once. Before this date it stays at 31 days. Set BROWSE_WINDOW_GROW_FROM to
    // the deploy date if the deploy is later than the default. Cast to a string because env()
    // reads the text "null" as null, which (tests only) means the full window at once.
    'browse_window' => [
        'grow_from' => (string) EnvSetting::env('BROWSE_WINDOW_GROW_FROM', '2026-12-09'),
    ],

    // Rippling-out reach engine parameters (ripple:expand / ReachService).
    'ripple' => [
        // Master activation switch for the whole rippling-out feature. Ships DARK (false) so all the
        // server + app code can deploy (and clear the app stores) ahead of go-live; flip
        // RIPPLE_ENABLED=true to turn rippling on with no code change. When false the ripple:expand
        // cron is not scheduled, so no reach is ever computed and every reach consumer stays inert.
        'enabled' => (bool) EnvSetting::env('RIPPLE_ENABLED', true),
        // How far back reach mail looks for a member who has just become eligible (joined,
        // moved, returned, or switched to immediate mail): they are told about posts whose
        // reach changed in this many minutes, not about every open post that covers them.
        'reach_member_window_minutes' => (int) EnvSetting::env('RIPPLE_REACH_MEMBER_WINDOW_MINUTES', 60),
        // Arrival cutoff (server local time). Only posts that arrived on or after this
        // instant ever START rippling; older pending posts are left alone. This is the
        // flood guard: when rippling first turns on, every historical pending post would
        // otherwise become eligible at once and fan out a wall of mail. With the cutoff,
        // only recent posts ripple, so turn-on is a trickle. It applies to the scoped
        // group experiment too (an area run still ripples only post-cutoff posts inside
        // the polygon), so for a clean before/after boundary set RIPPLE_ENABLED_AT in
        // .env.background to the day you switch the experiment on, alongside
        // RIPPLE_WITHIN_GROUPS - otherwise the first run back-fills the gap to this date.
        // Empty string disables the cutoff (ripple everything, e.g. in tests).
        'enabled_at' => EnvSetting::env('RIPPLE_ENABLED_AT', '2026-06-23'),
        // Group experiment scope: comma-separated group ids that ripple even while the global
        // RIPPLE_ENABLED switch is OFF. When non-empty, the scheduled ripple:expand cron runs SCOPED
        // to these groups' polygons, so ONLY these groups' posts ripple (origin-in-polygon) and
        // everyone else stays dark - this is the per-group before/after experiment. Empty = no
        // experiment. RIPPLE_ENABLED remains the network-wide kill switch for the unscoped rollout.
        'within_groups' => array_values(array_filter(array_map(
            'intval',
            explode(',', (string) EnvSetting::env('RIPPLE_WITHIN_GROUPS', ''))
        ))),
        // Density curve passed to /v1/ripple-schedule (see iznik-routing-go ripple.go).
        'curve' => EnvSetting::env('RIPPLE_CURVE', 'step-70'),
        // Travel mode for the reach isochrone.
        'mode' => EnvSetting::env('RIPPLE_MODE', 'drive'),
        // Maximum drive-time (minutes) the reach may grow to. This is the FLAT cap, used
        // when the density-conditional cap below is off or cannot measure.
        'max_minutes' => (float) EnvSetting::env('RIPPLE_MAX_MINUTES', 30),

        // How long one ripple:expand run may keep taking rows before it stops cleanly
        // and lets the next tick resume. MUST stay below ExpandCommand's single-instance
        // lock TTL (3600s) - a run that outlives the lock lets the every-minute schedule
        // stack another run at each expiry, which is the 2026-08-30 gate-saturation
        // collapse. 0 disables (tests / operator one-offs).
        'expand_time_box_seconds' => (int) EnvSetting::env('RIPPLE_EXPAND_TIME_BOX_SECONDS', 2700),
        // Density-conditional cap. Measured on 887 posts split by local freegler
        // density, the chance a replier goes on to collect collapses past ~20-25
        // minutes in dense areas and does not fall at all out to 45 in sparse ones, so
        // no single flat cap fits both. See App\Services\Ripple\DensityService.
        //
        // Bands are terciles of "radius of the circle holding the nearest k freeglers".
        // enabled=false puts every post back on the flat max_minutes above.
        'density' => [
            'enabled' => filter_var(EnvSetting::env('RIPPLE_DENSITY_ENABLED', true), FILTER_VALIDATE_BOOLEAN),
            'k' => (int) EnvSetting::env('RIPPLE_DENSITY_K', 400),
            'dense_max_miles' => (float) EnvSetting::env('RIPPLE_DENSITY_DENSE_MAX_MILES', 1.6),
            'medium_max_miles' => (float) EnvSetting::env('RIPPLE_DENSITY_MEDIUM_MAX_MILES', 3.1),
            'timeout' => (int) EnvSetting::env('RIPPLE_DENSITY_TIMEOUT', 5),
            'max_minutes' => [
                // Dense: 25-30 min converts at 7%, and 30-45 no better. The last third of
                // a 30-minute budget buys almost nothing here but costs mail and crossposts.
                'dense' => (float) EnvSetting::env('RIPPLE_DENSITY_MAX_MINUTES_DENSE', 20),
                // Medium: unchanged, which is what makes it the comparison arm.
                'medium' => (float) EnvSetting::env('RIPPLE_DENSITY_MAX_MINUTES_MEDIUM', 30),
                // Sparse: 30-45 min converts at 20% against 18% for 0-10 min, and rural
                // takers routinely drive 20-30. Cutting at 30 drops willing takers where
                // the audience is thinnest to begin with.
                'sparse' => (float) EnvSetting::env('RIPPLE_DENSITY_MAX_MINUTES_SPARSE', 45),
            ],
        ],
        // How many reach schedules to compute CONCURRENTLY (Http::pool fan-out in
        // ExpandService::initialiseNew). Each /v1/ripple-schedule request is CPU-bound on the
        // routing host (one Dijkstra + polygon rasterisations), so cap this near the routing
        // host's core count; exceeding it just queues on the routing server. DB writes stay
        // serial regardless. 1 = sequential (the old behaviour).
        'compute_concurrency' => (int) EnvSetting::env('RIPPLE_COMPUTE_CONCURRENCY', 8),
        // Reuse an already-computed reach when another live post shares the SAME blurred origin,
        // instead of hitting the routing server again. The reach schedule is a deterministic
        // function of the blurred origin (4dp) + the ripple config here, so this is exact and it
        // removes the bulk of routing calls on the recompute drain (co-located posts, repeat posters
        // from home). Set false for one full recompute after changing curve/max_minutes/extent so
        // reaches computed under the OLD config are not reused. true = on.
        'reuse_reach' => filter_var(EnvSetting::env('RIPPLE_REUSE_REACH', true), FILTER_VALIDATE_BOOLEAN),
        // Per-request timeout (seconds) for a /v1/ripple-schedule call. A dense-origin post can
        // take tens of seconds; the pool path uses this so one slow post does not abort the chunk.
        'request_timeout' => (int) EnvSetting::env('RIPPLE_REQUEST_TIMEOUT', 60),
        // ripple:proximity-notes (moderator "quicker to get to" note) — computed out of the hot
        // ripple:expand cron, so a slacker timeout is fine. Slow calls (> proximity_slow_ms) and
        // failures are reported to Sentry. proximity_notes gates the whole feature (kill switch
        // independent of RIPPLE_ENABLED).
        'proximity_notes' => filter_var(EnvSetting::env('RIPPLE_PROXIMITY_NOTES', true), FILTER_VALIDATE_BOOLEAN),
        'proximity_timeout' => (int) EnvSetting::env('RIPPLE_PROXIMITY_TIMEOUT', 15),
        // reachable_gate: ripple targeting is gated on the routing server's
        // reachable-group signal - a group is targeted only when an active member
        // living inside the group's own polygon has a road-reachable street node,
        // so a post never crosses an uncrossable barrier. Default ON; set
        // RIPPLE_REACHABLE_GATE=false as the killswitch (reverts targeting and
        // retraction to polygon-overlap only). Independent of RIPPLE_ENABLED; an
        // empty/absent list falls back to polygon-only for that post.
        'reachable_gate' => filter_var(EnvSetting::env('RIPPLE_REACHABLE_GATE', true), FILTER_VALIDATE_BOOLEAN),
        // coarse_tick_geometry: fetch each tick's catchment in the routing server's
        // region-scale form rather than at road resolution. Expansion only asks
        // region-scale questions of it (sandwich bounds, origin-group union, which
        // groups the reach touches), and the full-resolution form costs seconds and
        // megabytes at the large budgets late ticks use - on eight shared compute
        // slots. Only applied where the reachable gate makes the group answer exact
        // regardless (ExpandService::coarseTickGeometryOk). Default ON; set
        // RIPPLE_COARSE_TICK_GEOMETRY=false as the killswitch.
        'coarse_tick_geometry' => filter_var(EnvSetting::env('RIPPLE_COARSE_TICK_GEOMETRY', true), FILTER_VALIDATE_BOOLEAN),
        'proximity_slow_ms' => (int) EnvSetting::env('RIPPLE_PROXIMITY_SLOW_MS', 3000),
        // Reply-saturation stop (extent-governor design T1.1): a post with at least this many
        // DISTINCT repliers (distinct users with an Interested chat reply on the post,
        // chat_messages.refmsgid = msgid) stops expanding - it already has plenty of interest, so
        // further reach is wasted. Applies both at init (an already-saturated post never starts
        // rippling) and per tick (a post that becomes saturated stops fanning out). 0 disables.
        // 5 = the figure from the Discourse rippling thread.
        'reply_saturation_stop' => (int) EnvSetting::env('RIPPLE_REPLY_SATURATION_STOP', 5),
        // A member's own repost drops the reach row; its replacement starts from when the post
        // first went live, not from the re-approval, provided the post had been live within this
        // many days before the repost. After a longer gap the reach starts afresh. 0 disables.
        'repost_keeps_reach_days' => (int) EnvSetting::env('RIPPLE_REPOST_KEEPS_REACH_DAYS', 7),
        // EARNED-REACH GATE (auto-approve x rippling). Ships DARK: when false, ExpandService
        // behaves exactly as before - no 1h hold, no exposure cap, no await-review
        // instrumentation. Go-live is a deliberate env flip, exactly like RIPPLE_ENABLED.
        // On only for "true" or "1" (App\Support\EnvSetting::flag), the rule every post-moderation
        // switch uses and the Go API applies to this same variable (utils.EnvSwitch): a bare
        // (bool) cast would read "off" and "no" as on here while Go read them as off.
        'earned_reach_enabled' => EnvSetting::flag(EnvSetting::env('RIPPLE_EARNED_REACH_ENABLED', false)),
        // When the gate is on: minimum age (seconds) an auto-published, unreviewed post must
        // reach before it may start rippling. A post with approvedby or checkedat set (a mod
        // approved or checked it) skips the hold. Default 3600 (1h); 0 disables just the hold.
        // This and the next two are whole numbers where 0 is a real setting, read by
        // EnvSetting::wholeNumber: a blank value (docker-compose passes an unset `${NAME:-}` as
        // "") is the default, not 0, and a typo ("1h") is the default too. Only an explicit "0"
        // turns the hold, or the cap below, off.
        'autoapprove_hold_seconds' => EnvSetting::wholeNumber(EnvSetting::env('RIPPLE_AUTOAPPROVE_HOLD_SECONDS'), 3600),
        // When the gate is on: distinct clean VIEWS required per community an auto-published
        // post ripples into. Reach is earned by exposure without complaint - members seeing
        // the post and nobody flagging it - not by active reviewer sign-off (a per-community
        // reviewer requirement could never keep up with post volume). Any flag (member report
        // to the mods referencing the post, or a microvolunteer Reject) pauses further spread
        // until a moderator look (approvedby/checkedat) clears it. 0 disables just the cap.
        'clean_views_per_group' => EnvSetting::wholeNumber(EnvSetting::env('RIPPLE_CLEAN_VIEWS_PER_GROUP'), 5),
        // Hours a rippled-in (messages_groups.rippled_in=1) post, already Approved on its
        // origin group, waits before it is approved onto the rippled-in group (it was already
        // vetted on origin). Default 0 = approve AT ripple-in time, so it never even flickers
        // into the Pending mod queue - this keeps the moderation load of rippling off the
        // receiving groups, since the post was already moderated on its origin group. >0 leaves
        // it Pending for AutoApproveService to approve after the window (a mod-veto window for
        // groups that want to eyeball rippled-in posts before they appear). The Go countdown
        // reads the same variable (message/autoapproveat.go), so a typo is the default here, as
        // it is there, not the leading digits.
        'rippled_in_pending_hours' => EnvSetting::wholeNumber(EnvSetting::env('RIPPLE_RIPPLED_IN_PENDING_HOURS'), 0),
        // Wall-clock hazard schedule (hours since arrival) at which the reach
        // expands one tick. One schedule tick is requested per entry, so the
        // number of ticks equals the length of this array.
        'hazard_hours' => [1, 3, 6, 12, 24, 48, 72, 120, 168],
        // Only expand during active hours (server local time): inclusive start,
        // exclusive end. Outside this window, due expansions wait.
        'active_start_hour' => (int) EnvSetting::env('RIPPLE_ACTIVE_START_HOUR', 6),
        'active_end_hour' => (int) EnvSetting::env('RIPPLE_ACTIVE_END_HOUR', 23),

        // Held replies are DELAYED: every hold has a due time of base + per_mile x
        // miles from the item, capped at max_minutes.
        //
        // The hold gives people near the item first go, and a bounded delay is all
        // that takes. Waiting for coverage instead is not a delay at all for most
        // repliers: three in four of them live somewhere the reach NEVER covers, even
        // fully grown, so their only exit is the max-reach backstop days later - and a
        // quarter to a third of the time the item has gone by then. In 30 days 1,684
        // posts had their FIRST reply held that way, so the poster saw silence while a
        // willing taker sat in a queue.
        //
        // Distance is measured from the post's (blurred) origin to the replier - the
        // only distance both rows already carry exactly, and the one the poster cares
        // about (how far this person is coming). Everyone held is by definition outside
        // the current reach, so among them "further from the item" is the right
        // ordering: someone just past the boundary waits a little, someone two counties
        // away waits longer, and nobody waits more than max_minutes.
        //
        // Coverage still wins: if the ripple reaches them before the due time they are
        // released then. enabled=false makes coverage the only exit again.
        'reply_delay' => [
            'enabled' => filter_var(EnvSetting::env('RIPPLE_REPLY_DELAY_ENABLED', true), FILTER_VALIDATE_BOOLEAN),
            'base_minutes' => (float) EnvSetting::env('RIPPLE_REPLY_DELAY_BASE_MINUTES', 15),
            'per_mile_minutes' => (float) EnvSetting::env('RIPPLE_REPLY_DELAY_PER_MILE_MINUTES', 3),
            'max_minutes' => (float) EnvSetting::env('RIPPLE_REPLY_DELAY_MAX_MINUTES', 180),
        ],
        // Audience-budget extent governor — Stage A (feed-forward). Caps reach at
        // the ~target_users NEAREST freeglers instead of letting a fixed drive-time
        // sweep density-blind: in dense areas (London) the cap binds at a small
        // radius; where the reachable pool is already below target_users it never
        // binds (rural unchanged). The cap is applied in the routing server
        // (/v1/ripple-schedule target_users), so ExpandService is untouched. Ships
        // DARK: with enabled=false ReachService sends no target_users and reach is
        // identical to before. See plans/2026-06-28-ripple-extent-governor-mvp.md.
        // (Per-RU-class stratification — target_by_ru — is the planned Stage-A
        // refinement and is not yet wired; this first cut is a single global cap.)
        'extent' => [
            'enabled' => (bool) EnvSetting::env('RIPPLE_EXTENT_ENABLED', true),
            'target_users' => (int) EnvSetting::env('RIPPLE_EXTENT_TARGET_USERS', 4000),
        ],
        // Rural-access overflow. The extent cap above sizes a post's audience by the NEAREST
        // N members, which in a dense area binds long before the travel-time ceiling: measured
        // on live, a post outside Birmingham stopped at 28.0 minutes on exactly 4,000 members
        // while a sparse-band moderator 31.4 minutes away, whose own slider was already at the
        // 45-minute maximum, was shut out. This asks the routing server for one ring per band
        // ceiling alongside the capped reach, so that member can find the post - on browse and
        // in the newly-reached mail, since a member who cannot be told about the post is barely
        // less shut out than one who cannot see it. It does NOT add the post to a group's copy:
        // the mail path stays members-only, so this reaches people who have already joined a
        // group the post is on, never a cold recipient.
        'rural_access' => [
            'enabled' => filter_var(EnvSetting::env('RIPPLE_RURAL_ACCESS_ENABLED', true), FILTER_VALIDATE_BOOLEAN),
        ],
        // Cluster-anchor overflow. A different miss from rural-access above: that lane covers a
        // post whose audience cap bound short of the travel-time budget; this one covers a post
        // whose cap did NOT bind (small enough pool that the reach ran its full drive-time
        // budget) and which still leaves a dense pocket of freeglers stranded just past the
        // isochrone edge - typically a village or estate the road network routes around. The
        // routing server looks for one qualifying cell (audience >= cluster_k, only when the
        // post's own pool is still under cluster_floor) and, if found, draws up to
        // cluster_max_wedges wedge polygons out to it, bounded by cluster_max_minutes overall.
        //
        // Pull-only surface: browse/search/banner/reply read the stored wedges unconditionally
        // (no band gate, unlike rural_access), but this lane is mailed on the same terms as the others: a member a wedge
        // UnifiedDigestService::overflowBranch, which reads only 'rural'/'fairness', and the
        // daily digest / daily-posts push reach gate, which consults the rural ring only.
        'cluster' => [
            'enabled' => filter_var(EnvSetting::env('RIPPLE_CLUSTER_ANCHOR_ENABLED', true), FILTER_VALIDATE_BOOLEAN), // live-by-default, Edward's convention
            // Defaults to the AUDIENCE CAP, not to a number of its own, so the two
            // lanes meet rather than leaving a gap between them. Rural fires when the
            // cap BOUND; cluster fires when it did not and the post is still under
            // this floor. With an independent floor of 1,000 against a cap of 4,000,
            // a post reaching 1,000-3,999 people qualified for neither - measured
            // 2026-08-21 over three days of live reaches, that was 1,879 posts, a
            // THIRD of everything posted, and it is exactly the semi-rural case both
            // lanes were written for. 341 live posts across the Yorkshire Dales
            // carried no ring of any kind; one sampled at 1,896.
            'floor' => (int) EnvSetting::env('RIPPLE_CLUSTER_FLOOR', (int) EnvSetting::env('RIPPLE_EXTENT_TARGET_USERS', 4000)),
            'cell_k' => (int) EnvSetting::env('RIPPLE_CLUSTER_CELL_K', 150),
            'max_wedges' => (int) EnvSetting::env('RIPPLE_CLUSTER_MAX_WEDGES', 3),
            'max_minutes' => (float) EnvSetting::env('RIPPLE_CLUSTER_MAX_MINUTES', 60),
        ],
        // Demographic-fairness overflow. Measured on live: members in the most deprived fifth
        // are reached by ~457 posts per 30 days against ~574 for every other fifth, while
        // membership is flat across fifths. That shortfall is NOT caused by the extent cap
        // (capped reaches are at parity); it sits in the reaches that run to the ceiling, which
        // are mostly rural-origin, because rural areas are rarely classed as most-deprived.
        // So this stretches the budget for deprived RECIPIENTS on exactly those reaches.
        //
        // max_quintile defaults to 1 because the shortfall is a knee at the most deprived
        // fifth rather than a gradient, and because one fifth needs one traced ring rather
        // than four. Raising it buys the full linear gradient at proportionate cost.
        'fairness' => [
            'enabled' => filter_var(EnvSetting::env('RIPPLE_FAIRNESS_ENABLED', false), FILTER_VALIDATE_BOOLEAN),
            'weight' => (float) EnvSetting::env('RIPPLE_FAIRNESS_WEIGHT', 0.0),
            'max_quintile' => (int) EnvSetting::env('RIPPLE_FAIRNESS_MAX_QUINTILE', 1),
        ],
        // Unified-digest score-ordering (see App\Services\Ripple\DigestPostScorer).
        // Mirrors the /rippling "Digest preview" weights. Tunable via env without a deploy.
        'score' => [
            'weights' => [
                'close'  => (float) EnvSetting::env('RIPPLE_DIGEST_W_CLOSE', 1.0),
                'fresh'  => (float) EnvSetting::env('RIPPLE_DIGEST_W_FRESH', 0.0),
                'budget' => (float) EnvSetting::env('RIPPLE_DIGEST_W_BUDGET', 1.0),
                'anchor' => (float) EnvSetting::env('RIPPLE_DIGEST_W_ANCHOR', 0.0),
            ],
            'window_hours' => (float) EnvSetting::env('RIPPLE_DIGEST_WINDOW_HOURS', 24),
            'budget_decay' => (float) EnvSetting::env('RIPPLE_DIGEST_BUDGET_DECAY', 25),
            // The reference close term's horizon (1 - driveMin/max_minutes):
            // defaults to the ripple max_minutes knob, the same value the
            // /rippling digest preview defaults to.
            'max_minutes' => (float) EnvSetting::env('RIPPLE_DIGEST_SCORE_MAX_MINUTES', EnvSetting::env('RIPPLE_MAX_MINUTES', 30)),
            // ~30km, the 30-min drive-isochrone analogue. Used for posts with no
            // rippling_reach row (the dominant case while rippling is dark, and for
            // all backlog posts after go-live).
            'default_reach_metres' => (float) EnvSetting::env('RIPPLE_DIGEST_DEFAULT_REACH_M', 30000),
        ],

        // Email distance-preference filter (Nearby browse's distance slider, extended
        // to member-facing emails) — see App\Services\Ripple\DistancePreferenceFilter and
        // docs/superpowers/specs/2026-07-01-distance-preference-email-filtering-design.md.
        // Narrows the daily digest / immediate cursor / reach-mail pipelines to posts
        // within a member's settings.browseMaxDistance (miles); absent or the sentinel
        // (Number.MAX_SAFE_INTEGER) means "no limit" — the default for every member who
        // has never touched the slider, so the feature is inherently opt-in and safe on
        // its own. This flag is an EXTRA emergency kill-switch on top of that: default
        // true (filtering active for members who set a limit); set to false to fall back
        // to today's fully-unfiltered behaviour for EVERY member (including those with a
        // configured limit) with no deploy, if a bug is ever found in the filter itself.
        'distance_filter' => [
            'enabled' => filter_var(EnvSetting::env('RIPPLE_DISTANCE_FILTER_ENABLED', true), FILTER_VALIDATE_BOOLEAN),
        ],
    ],

    /*
    |--------------------------------------------------------------------------
    | First Reply
    |--------------------------------------------------------------------------
    |
    | Getting a first reply in quickly, and making the wait bearable when there
    | isn't one. 44% of rippled posts get no reply at all, and a poster who hears
    | nothing has no way to tell "nobody wants it" from "it isn't working".
    |
    | Four levers, each independently switchable:
    |   passthrough - never hold a post's FIRST reply if the replier is somewhere
    |                 the post's reach will eventually get to anyway.
    |   matchmail   - mail the people whose own open post or saved search matches
    |                 a new post, instead of leaving them to wait for their digest
    |                 or for the ripple to arrive.
    |   chat        - Freegle talks to the poster: asks the questions that make a
    |                 post more likely to succeed, and says what is happening.
    |
    | Ships DARK. Every lever is off until switched on, so deploying this changes
    | nothing.
    |
    */

    'firstreply' => [
        // Master switch. Off means none of the below runs, whatever they say.
        'enabled' => filter_var(EnvSetting::env('FIRSTREPLY_ENABLED', true), FILTER_VALIDATE_BOOLEAN),

        // Share of POSTS in the trial, 0-100. A post is in or out for its whole
        // life and across all three levers at once, so the arms never overlap and
        // an effect can actually be attributed. See App\Services\FirstReply\Rollout.
        //
        // DEFAULTS TO 0: switching a lever on does nothing until a percentage is
        // set too. Forgetting the percentage then costs a quiet run that says so
        // in the cron log, where the opposite default would cost an unplanned
        // full-network rollout of something that sends mail.
        'rollout_percent' => (int) EnvSetting::env('FIRSTREPLY_ROLLOUT_PERCENT', 0),

        // Let a post's first reply through even when the replier is outside the
        // reach the post has RIGHT NOW, as long as they are inside the reach it
        // will eventually have. Holding them buys nothing - they were always
        // going to be allowed - so the hold only turns a fast reply into a slow
        // one, on exactly the posts that can least afford it.
        'passthrough' => [
            'enabled' => filter_var(EnvSetting::env('FIRSTREPLY_PASSTHROUGH_ENABLED', true), FILTER_VALIDATE_BOOLEAN),
            // How many distinct repliers a post may already have and still get the
            // passthrough. 1 = only the very first reply. Raise to soften the cliff
            // for posts where the first replier goes quiet.
            'max_existing_repliers' => (int) EnvSetting::env('FIRSTREPLY_PASSTHROUGH_MAX_REPLIERS', 1),
        ],

        // How old a saved search may be and still earn its holder mail or an
        // embedding. Mirrors the Go side's FIRSTREPLY_SEARCH_MAX_AGE_MONTHS
        // (searchmatches.go) - the two must agree or the embedder covers a
        // different population than the matcher reads.
        'search_max_age_months' => (int) EnvSetting::env('FIRSTREPLY_SEARCH_MAX_AGE_MONTHS', 6),

        // Mail the people whose own open post or saved search matches a new post,
        // individually, about that one item. Matches both ways round: a new OFFER
        // finds the people with open WANTEDs for it, and a new WANTED finds the
        // people sitting on open OFFERs. See App\Services\FirstReply\MatchMailService.
        'matchmail' => [
            'enabled' => filter_var(EnvSetting::env('FIRSTREPLY_MATCHMAIL_ENABLED', false), FILTER_VALIDATE_BOOLEAN),
            // How long a post gets to attract a reply on its own first. ZERO: mail
            // the matches as soon as the post is seen. Whatever holding back saves
            // in mail is dwarfed by how long the recipient then takes to read it,
            // so the wait adds itself to every reply and removes nothing. Kept as a
            // knob because it is the natural lever if the mail ever needs rationing.
            'quiet_minutes' => (int) EnvSetting::env('FIRSTREPLY_MATCHMAIL_QUIET_MINUTES', 0),
            // Give up after this: a day-old post is a job for reposting, not for
            // more mail.
            'max_age_hours' => (int) EnvSetting::env('FIRSTREPLY_MATCHMAIL_MAX_AGE_HOURS', 24),
            // Backstop on how many matches one post may mail. Everyone eligible
            // asked for this item, so there is no good reason to tell the first ten
            // and not the eleventh - this is a guard against something pathological
            // and should essentially never bind. It is counted when it does.
            //
            // OVERRIDABLE AT RUNTIME: a `firstreply_matchmail_max_per_post` row in
            // the `config` table wins over this, so the mail bill can be turned
            // down (or off, with 0) without waiting for a deploy. This env value is
            // the default when that row is absent. See MatchMailService::matchConfig().
            'max_per_post' => (int) EnvSetting::env('FIRSTREPLY_MATCHMAIL_MAX_PER_POST', 50),
            // Nobody should become Freegle's unpaid alerting service. A member is
            // not mailed again within this many hours...
            'user_cooldown_hours' => (int) EnvSetting::env('FIRSTREPLY_MATCHMAIL_USER_COOLDOWN_HOURS', 24),
            // ...nor more than this many times in a rolling week.
            'user_max_per_week' => (int) EnvSetting::env('FIRSTREPLY_MATCHMAIL_USER_MAX_PER_WEEK', 5),
            // Minimum score to be worth mailing at all. A post with no good match
            // should mail nobody rather than pad the list out to max_per_post.
            'min_score' => (float) EnvSetting::env('FIRSTREPLY_MATCHMAIL_MIN_SCORE', 1.0),
            // Candidate pool size before scoring. Bounds the cost of the geo query.
            'candidate_limit' => (int) EnvSetting::env('FIRSTREPLY_MATCHMAIL_CANDIDATE_LIMIT', 500),
            // Posts examined per run. Small on purpose: each post costs seconds, and
            // a run must comfortably finish inside the DB's wait_timeout or its idle
            // write connection is closed under it. The every-minute cadence means
            // throughput is 25/min, far above the arrival rate of in-trial posts.
            'posts_per_run' => (int) EnvSetting::env('FIRSTREPLY_MATCHMAIL_POSTS_PER_RUN', 25),
        ],

        // The Freegle chat: Freegle itself talks to the poster.
        //
        // SWITCHED OFF (2026-08-11), and deliberately no longer env-controlled, so it
        // cannot come back on from a stale FIRSTREPLY_CHAT_ENABLED in a deployed
        // environment file. Everything that implements it is left intact -
        // EngagementService, PromptService, FreegleUserService, the firstreply:engage
        // command, the Go answer handler and the chat-prompt UI - so turning it back on
        // means restoring the env read here:
        //     filter_var(EnvSetting::env('FIRSTREPLY_CHAT_ENABLED', false), FILTER_VALIDATE_BOOLEAN)
        // Sending is the only thing this stops: EngagementService is the single writer
        // and returns immediately when it is off. Answering deliberately stays live, so
        // prompts already sent are not left with dead buttons.
        'chat' => [
            'enabled' => false,
            // The account the messages come from. Resolved by email, created on
            // first use if absent, so there is nothing to seed by hand.
            'system_user_email' => EnvSetting::env('FIRSTREPLY_SYSTEM_USER_EMAIL', 'freegle@ilovefreegle.org'),
            'system_user_name' => EnvSetting::env('FIRSTREPLY_SYSTEM_USER_NAME', 'Freegle'),

            // Minimum gap between two Freegle messages to the same member. With
            // grouping this is a backstop rather than the main control - one
            // message already covers everything they have outstanding.
            'user_gap_hours' => (int) EnvSetting::env('FIRSTREPLY_CHAT_USER_GAP_HOURS', 6),
            // How long before the same question can be asked again. The unit is
            // the MEMBER, not the post: one message covers everything they have
            // outstanding, so "have they been asked this lately" is a question
            // about them. Long, because these are nudges, not a conversation.
            'kind_cooldown_days' => (int) EnvSetting::env('FIRSTREPLY_CHAT_KIND_COOLDOWN_DAYS', 14),
            // Prompts stop being answerable after this - a week-old "could you
            // deliver?" on a long-gone item should not still have live buttons.
            'expiry_days' => (int) EnvSetting::env('FIRSTREPLY_CHAT_EXPIRY_DAYS', 7),

            // When each prompt becomes due, in hours after the post arrived. The
            // order here is the order they are considered; the first one that is
            // due and applicable wins, and only one is sent per run per post.
            'schedule' => [
                // Ask early, while editing still feels like part of posting.
                'photo' => (float) EnvSetting::env('FIRSTREPLY_CHAT_PHOTO_HOURS', 1.5),
                // Offering delivery is the single biggest thing a poster can
                // change about a silent post, so it comes before anything else
                // that is merely informative.
                'delivery' => (float) EnvSetting::env('FIRSTREPLY_CHAT_DELIVERY_HOURS', 3),
                // "People are looking" only reassures once there is something to
                // report, hence later than the asks.
                'views' => (float) EnvSetting::env('FIRSTREPLY_CHAT_VIEWS_HOURS', 8),
                // A deadline is what turns "someday" into "this weekend", and it
                // only makes sense once the easy wins have not worked.
                'deadline' => (float) EnvSetting::env('FIRSTREPLY_CHAT_DEADLINE_HOURS', 24),
            ],

            // Do not claim people are looking until enough of them have. One
            // curious visitor is not encouraging, it is depressing.
            'views_min' => (int) EnvSetting::env('FIRSTREPLY_CHAT_VIEWS_MIN', 5),

            // Posts older than this are past the point where a nudge helps.
            'max_age_hours' => (int) EnvSetting::env('FIRSTREPLY_CHAT_MAX_AGE_HOURS', 72),

            // How many posts one run of the cadence engine will consider.
            'batch_limit' => (int) EnvSetting::env('FIRSTREPLY_CHAT_BATCH_LIMIT', 200),
        ],
    ],

    /*
    |--------------------------------------------------------------------------
    | Loki Logging
    |--------------------------------------------------------------------------
    |
    | Configuration for Grafana Loki logging. Logs are written to JSON files
    | that Alloy ships to Loki.
    |
    */

    'loki' => [
        'enabled' => EnvSetting::env('LOKI_ENABLED', false) || EnvSetting::env('LOKI_JSON_FILE', false),
        'log_path' => EnvSetting::env('LOKI_JSON_PATH', '/var/log/freegle'),
        // Read side: Loki's HTTP query API, for monitor:deprecated-endpoints.
        'query_url' => EnvSetting::env('LOKI_URL', 'http://loki:3100'),
    ],

    // monitor:api-backup-traffic - members' API requests should all reach the
    // active apiv2 node; a backup serves them only while the active node is down.
    'api_backup_traffic' => [
        // Look back a whole day: clients pinned to a backup after a daytime
        // deploy drift off overnight, so a night-only window would miss them.
        'window_hours' => 24,
        // A backup's share of an hour's requests above which that hour counts.
        // A deploy's failover is a minute or two, under 5% of an hour; clients
        // pinned to the backup on 2026-10-11 were 18-25% of every hour for four.
        'max_hourly_share' => 0.10,
        // Hours quieter than this are not judged, so a handful of requests
        // cannot make a share. The quietest hours carry well over 100,000.
        'min_hourly_requests' => 1000,
    ],

    // monitor:chat-roster - chats with a message in this many hours are checked
    // for participants with no roster row. Two days, so a nightly run overlaps
    // the previous one and a late run misses nothing.
    'chat_roster_monitor' => [
        'window_hours' => 48,
    ],

    // apiv2's deprecated-endpoint registry for monitor:deprecated-endpoints — the
    // single source of truth for which routes are deprecated + their sunset dates
    // (served from the same deprecation.Marker() calls that log the hits, so the
    // set and the logging can't drift). NOT the OpenAPI spec: go-swagger's
    // swagger:route form can't carry an x-sunset extension. The Go API serves it
    // at /deprecated on port 8192; inside the compose network the batch container
    // reaches it as http://apiv2:8192 (NOT port 80). PROD must set
    // APIV2_DEPRECATED_URL for its network (batch-prod isn't in this compose
    // network); if the fetch fails the command warns and exits non-zero.
    'apiv2_deprecated_url' => EnvSetting::env('APIV2_DEPRECATED_URL', 'http://apiv2:8192/apiv2/deprecated'),

    // The routing-backed town/near endpoint browse:backfill-max-distance uses to
    // recompute the mile radius a travel-time budget reaches - the same source the
    // frontend slider uses, so the derived cap matches what a member re-dragging
    // the slider would get. Same reachability note as apiv2_deprecated_url: inside
    // this compose network the batch container reaches apiv2 on port 8192, and
    // batch-prod must set BROWSE_TOWN_NEAR_URL for its own network.
    'town_near_url' => EnvSetting::env('BROWSE_TOWN_NEAR_URL', 'http://apiv2:8192/api/town/near'),

    // The Go API's merge endpoint, which merges:complete-accepted calls so that a late Accept goes
    // through the same code as one made on the /merge page. Same reachability note as above:
    // PROD must set APIV2_MERGE_URL for its network.
    'apiv2_merge_url' => EnvSetting::env('APIV2_MERGE_URL', 'http://apiv2:8192/api/merge'),

    // monitor:deprecated-endpoints observation window (days). Bounded under Loki's
    // max_query_length (~30d) — a longer since-sunset range 400s; this many days of
    // post-sunset silence is enough to call an endpoint retirable.
    'deprecated_endpoints' => [
        'observation_window_days' => (int) EnvSetting::env('DEPRECATED_ENDPOINTS_WINDOW_DAYS', 29),
    ],

    /*
    |--------------------------------------------------------------------------
    | Spam Checking
    |--------------------------------------------------------------------------
    |
    | Configuration for spam checking emails during testing.
    | When enabled, emails are checked against SpamAssassin and Rspamd
    | and the scores are added as headers.
    |
    */

    'spam_check' => [
        'enabled' => EnvSetting::env('SPAM_CHECK_ENABLED', false),
        'spamassassin_host' => EnvSetting::env('SPAMASSASSIN_HOST', 'spamassassin-app'),
        'spamassassin_port' => EnvSetting::env('SPAMASSASSIN_PORT', 783),
        'rspamd_host' => EnvSetting::env('RSPAMD_HOST', 'rspamd'),
        'rspamd_port' => EnvSetting::env('RSPAMD_PORT', 11334),
        'fail_threshold' => EnvSetting::env('SPAM_FAIL_THRESHOLD', 5.0),
    ],

    /*
    |--------------------------------------------------------------------------
    | AMP for Email
    |--------------------------------------------------------------------------
    |
    | Configuration for AMP (Accelerated Mobile Pages) email support.
    | AMP emails allow dynamic content and inline actions like replying
    | to messages directly from the email client.
    |
    */

    'amp' => [
        // Enable/disable AMP email generation
        'enabled' => EnvSetting::env('AMP_EMAIL_ENABLED', true),

        // Secret key for HMAC token generation
        'secret' => EnvSetting::env('AMP_SECRET', EnvSetting::env('FREEGLE_AMP_SECRET', '')),

        // API endpoint for AMP requests
        'api_url' => EnvSetting::env('AMP_API_URL', 'https://api.ilovefreegle.org/amp'),

        // Token expiry (single token used for both read and write)
        'token_expiry_hours' => EnvSetting::env('AMP_TOKEN_EXPIRY', 168), // 7 days

        // Note: AMP CORS validation checks domain suffix, not specific sender.
        // Allowed domains are configured in the Go API: @ilovefreegle.org,
        // @users.ilovefreegle.org, @mail.ilovefreegle.org
        // Per-recipient FROM addresses like notify-xxx@users.ilovefreegle.org work fine.
    ],

    /*
    |--------------------------------------------------------------------------
    | Git Summary (Weekly Code Review)
    |--------------------------------------------------------------------------
    |
    | Configuration for AI-powered weekly git summaries sent to Discourse.
    | Uses Gemini API to summarize code changes across repositories.
    |
    */

    'git_summary' => [
        'gemini_api_key' => EnvSetting::env('GOOGLE_GEMINI_API_KEY', ''),
        'github_token' => EnvSetting::env('GIT_SUMMARY_GITHUB_TOKEN', ''),
        'from_address' => EnvSetting::env('GIT_SUMMARY_FROM_ADDRESS', 'geeks@ilovefreegle.org'),
        'from_name' => EnvSetting::env('GIT_SUMMARY_FROM_NAME', 'Freegle Geeks'),
        'repositories' => [
            [
                'name' => 'Freegle Direct & ModTools (Frontend)',
                'url' => 'https://github.com/Freegle/iznik-nuxt3.git',
                'branch' => 'production',
                'category' => 'FD',
            ],
            [
                'name' => 'PHP API (iznik-server)',
                'url' => 'https://github.com/Freegle/iznik-server.git',
                'branch' => 'master',
                'category' => 'API',
            ],
            [
                'name' => 'Go API (iznik-server-go)',
                'url' => 'https://github.com/Freegle/iznik-server-go.git',
                'branch' => 'master',
                'category' => 'API',
            ],
            [
                'name' => 'Batch Jobs (iznik-batch)',
                'url' => 'https://github.com/Freegle/iznik-batch.git',
                'branch' => 'master',
                'category' => 'BE',
            ],
            [
                'name' => 'Docker Infrastructure (FreegleDocker)',
                'url' => 'https://github.com/Freegle/FreegleDocker.git',
                'branch' => 'master',
                'category' => 'BE',
            ],
        ],
        'max_days_back' => 7,
        'discourse_email' => EnvSetting::env('FREEGLE_DISCOURSE_TECH_EMAIL', ''),
    ],

    // Note: App release classification (hotfix: detection) is handled directly
    // in CircleCI via the check-hotfix-promote job. See iznik-nuxt3/.circleci/config.yml

    /*
    |--------------------------------------------------------------------------
    | Netlify SSL Certificate Upload
    |--------------------------------------------------------------------------
    |
    | Configuration for uploading renewed Let's Encrypt certificates to Netlify.
    | Used by the ssl:netlify-upload artisan command.
    |
    */

    'netlify' => [
        'token' => EnvSetting::env('NETLIFY_TOKEN', ''),
        'site_id' => EnvSetting::env('NETLIFY_SITE_ID', '75fa22f1-3d32-4474-a3fc-65afbd7f4f43'),
        'cert_path' => EnvSetting::env('LETSENCRYPT_CERT_PATH', '/etc/letsencrypt/live/ilovefreegle.org'),
    ],

    /*
    |--------------------------------------------------------------------------
    | Email Health Monitoring
    |--------------------------------------------------------------------------
    |
    | Thresholds for the monitor:email-health cron job.
    | The monitor only runs during daytime hours.
    |
    */

    /*
    |--------------------------------------------------------------------------
    | Freebie Alerts Integration
    |--------------------------------------------------------------------------
    |
    | API key and endpoint for freebiealerts.app — a third-party aggregator
    | that lists Freegle Offer posts. Posts are added when approved and
    | removed when taken, withdrawn, or deleted.
    |
    */

    'freebie_alerts' => [
        'api_url' => EnvSetting::env('FREEBIE_ALERTS_API_URL', 'https://api.freebiealerts.app'),
        'api_key' => EnvSetting::env('FREEBIE_ALERTS_KEY', ''),
    ],

    /*
    |--------------------------------------------------------------------------
    | Yeybu Integration
    |--------------------------------------------------------------------------
    |
    | yeybu.com takes the same Offer feed as freebiealerts.app, through the
    | same create/delete API. Blank key = not sent.
    |
    */

    'yeybu' => [
        'api_url' => EnvSetting::env('YEYBU_API_URL', 'https://db.yeybu.com/feeds/v1'),
        'api_key' => EnvSetting::env('YEYBU_KEY', ''),
    ],

    /*
    |--------------------------------------------------------------------------
    | Auto-approve (delayed) for NULL-status ("auto-moderated") members
    |--------------------------------------------------------------------------
    |
    | Site-wide settings for messages:auto-approve-clean. The delay and the
    | quality-check sample are the same for every community; neither has a
    | per-group override.
    |
    | - enabled:                master switch for the clean-path auto-approve.
    |                           DEFAULT OFF: merging/deploying this code changes
    |                           nothing until the switch is deliberately flipped.
    | - trial_group_ids:        comma-separated group ids for a phased trial while
    |                           the master switch is off (mirrors the rippling
    |                           group experiment: RIPPLE_WITHIN_GROUPS with
    |                           RIPPLE_ENABLED false). Ignored when enabled=true.
    | - delay_minutes:          how long a content-check-clean post stays in
    |                           Pending before auto-approval, giving mods and
    |                           microvolunteers a chance to intervene. Site-wide;
    |                           the Go countdown reads the same env variable.
    | - quality_check_percent:  percentage of otherwise-eligible posts held back
    |                           in Pending for a manual mod quality check (0 = none).
    |                           Site-wide; the Go countdown reads the same env variable.
    | - danger_log_days:        how far back to look for negative moderation log
    |                           entries that veto auto-approval.
    | - max_per_run:            the most posts one run of the clean cron publishes. A
    |                           fault that makes many posts due at once then publishes
    |                           them over several minutes, not in one go (default 20).
    |
    | These are the RAW environment values, read through App\Support\EnvSetting at the
    | point of use, because the Go API applies the same rule to the same variables and
    | the two must agree: a switch is on only for "true" or "1", a number is a positive
    | whole number or the default, a group list keeps only plain-digit tokens. docker-
    | compose passes unset variables through as empty strings, which all mean "default".
    |
    */
    'autoapprove' => [
        'enabled'               => EnvSetting::env('FREEGLE_AUTOAPPROVE_ENABLED', ''),
        'trial_group_ids'       => EnvSetting::env('FREEGLE_AUTOAPPROVE_TRIAL_GROUPS', ''),
        'delay_minutes'         => EnvSetting::env('FREEGLE_AUTOAPPROVE_DELAY_MINUTES', ''),
        'quality_check_percent' => EnvSetting::env('FREEGLE_AUTOAPPROVE_QUALITY_CHECK_PCT', ''),
        'danger_log_days'       => EnvSetting::env('FREEGLE_AUTOAPPROVE_DANGER_LOG_DAYS', ''),
        'max_per_run'           => EnvSetting::env('FREEGLE_AUTOAPPROVE_MAX_PER_RUN', ''),
    ],

    /*
    |--------------------------------------------------------------------------
    | Automated review flowchart (#639 follow-on)
    |--------------------------------------------------------------------------
    |
    | Settings for the messages:automod command and AutomodService, which send
    | facts about a Pending post to the automod Node microservice, walk the
    | flowchart in automod/chart.json, and store the verdict on
    | messages_automod. Two independent group lists gate the rollout:
    |
    | - shadow_group_ids: the chart runs and the verdict is recorded, but
    |                      nothing about moderation changes. Purely for
    |                      gathering agreement numbers before trusting a
    |                      community's flow.
    | - (approve mode has no separate list here: it reuses
    |    AutoApproveCleanService::enabledGroupIds(), i.e.
    |    FREEGLE_AUTOAPPROVE_ENABLED / FREEGLE_AUTOAPPROVE_TRIAL_GROUPS. A
    |    chart "approve" there feeds #639's clean-approve path; the chart
    |    never auto-rejects.)
    |
    | - url:     base URL of the automod Node service (internal network only,
    |            not routed through Traefik). Blank means http://automod:8090.
    | - timeout: HTTP timeout in seconds for the /review call (a positive whole
    |            number, else 60: a zero timeout would wait for ever). A timeout or
    |            any other failure is treated as "unavailable", not a hold:
    |            AutomodService records end_node=UNAVAILABLE and leaves the
    |            post to ordinary moderation.
    |
    | Raw environment values, read through App\Support\EnvSetting (see above).
    |
    */
    'automod' => [
        'url'              => EnvSetting::env('AUTOMOD_URL', ''),
        'shadow_group_ids' => EnvSetting::env('FREEGLE_AUTOMOD_SHADOW_GROUPS', ''),
        // One call answers every question about a post; the frontier model takes 10 to 20 seconds.
        'timeout'          => EnvSetting::env('AUTOMOD_TIMEOUT', ''),
    ],

    'email_health' => [
        'incoming_window_hours' => EnvSetting::env('FREEGLE_EMAIL_HEALTH_INCOMING_WINDOW_HOURS', 2),
        'outgoing_min_per_hour' => EnvSetting::env('FREEGLE_EMAIL_HEALTH_OUTGOING_MIN_PER_HOUR', 10),
        'daytime_start' => EnvSetting::env('FREEGLE_EMAIL_HEALTH_DAYTIME_START', 7),
        'daytime_end' => EnvSetting::env('FREEGLE_EMAIL_HEALTH_DAYTIME_END', 22),
        // Hard outgoing-stall check window. Runs 24/7: zero outgoing emails
        // across this window is a near-certain smarthost/spooler stall at any
        // hour, so it catches night-time outages the daytime-only volume floor
        // would miss.
        'outgoing_stall_window_hours' => EnvSetting::env('FREEGLE_EMAIL_HEALTH_OUTGOING_STALL_WINDOW_HOURS', 1),
        // Alert (24/7) when at least this many SpoolMail durable-retry jobs have
        // exhausted their 24h window and parked in failed_jobs. A non-zero
        // count almost always means a render bug is dropping a whole class of
        // email; deploy the fix then run `php artisan mail:retry-failed`.
        'failed_mail_retry_threshold' => EnvSetting::env('FREEGLE_EMAIL_HEALTH_FAILED_MAIL_RETRY_THRESHOLD', 1),
    ],

    /*
    |--------------------------------------------------------------------------
    | Server sizing
    |--------------------------------------------------------------------------
    |
    | servers:sample records load, processor time, memory and disk for each host
    | in FREEGLE_MONITORING_HOSTS every fifteen minutes. servers:rightsize-report
    | mails a weekly report on whether each rented server is the right size. See
    | docs/ops/runbooks/server-right-sizing.md.
    |
    */

    'servers' => [
        // Read-only access to what we rent and what is on offer. Empty: no report.
        'katapult_token' => EnvSetting::env('KATAPULT_API_TOKEN', ''),
        'katapult_api' => EnvSetting::env('KATAPULT_API_URL', 'https://api.katapult.io/core/v1'),
        // Who the weekly report goes to: one address, or several separated by commas. Empty: no report.
        'report_to' => EnvSetting::env('SERVERS_REPORT_TO', ''),
        // More ssh targets to sample, beside FREEGLE_MONITORING_HOSTS: hosts whose size we want to
        // know but which the patch and monit checks do not cover. Comma-separated, environment only.
        'extra_hosts' => EnvSetting::env('SERVERS_EXTRA_HOSTS', ''),
        // What the rules should know about particular servers, which no reading can tell them.
        // "name=role|explanation" entries separated by semicolons. Roles: "bulk" for a server that
        // does background work and is meant to run flat out, judged on whether jobs keep up and not
        // on its load; "keep" for one kept on purpose, which is shown with its explanation and not
        // judged. They name servers, so they live in the environment only.
        'host_notes' => EnvSetting::env('SERVERS_HOST_NOTES', ''),
        // The expected invoice: VAT is added, and so is what Katapult's API does not show, such as
        // object storage (a monthly figure before the discount, read off an invoice).
        'vat_rate' => (float) EnvSetting::env('SERVERS_VAT_RATE', 0.2),
        'other_monthly_cost' => (float) EnvSetting::env('SERVERS_OTHER_MONTHLY_COST', 0),
        // The share taken off Katapult's prices for our account, 0 to 1 (0.5 is half price).
        'price_discount' => (float) EnvSetting::env('SERVERS_PRICE_DISCOUNT', 0),
        // Days of readings needed before a size change is suggested, so a normal fortnight has been seen.
        'min_history_days' => (int) EnvSetting::env('SERVERS_MIN_HISTORY_DAYS', 14),
        // How long readings are kept. Over a year, so this month can be set against the same month last year.
        'sample_retention_days' => (int) EnvSetting::env('SERVERS_SAMPLE_RETENTION_DAYS', 400),
        // The review at the top of the report is written by Claude on the subscription, through the
        // claude CLI and a setup token, as the Community News research is. Empty token: no review.
        'oauth_token' => EnvSetting::env('COMMUNITY_NEWS_OAUTH_TOKEN', EnvSetting::env('CLAUDE_CODE_OAUTH_TOKEN', '')),
        'model' => EnvSetting::env('SERVERS_REPORT_MODEL', 'opus'),
        'claude_bin' => EnvSetting::env('COMMUNITY_NEWS_CLAUDE_BIN', 'claude'),
        'claude_config_dir' => EnvSetting::env('SERVERS_CLAUDE_CONFIG_DIR', ''),
    ],

    /*
    |--------------------------------------------------------------------------
    | Scheduled-task Outcome Monitoring
    |--------------------------------------------------------------------------
    |
    | Thresholds for the monitor:scheduled-outcomes cron job, which asserts that
    | scheduled tasks actually did their work (not just that the scheduler is
    | alive). Breaches escalate to Sentry. See docs/scheduled-outcome-monitoring.md.
    |
    */

    'monitoring' => [
        // Master kill-switch. When false, monitor:scheduled-outcomes no-ops.
        'enabled' => EnvSetting::env('FREEGLE_MONITORING_ENABLED', true),

        // Host-level OS/service checks (HostHealthCheck — V1 status.php
        // parity: security patches, reboot-required, monit). Comma-separated
        // ssh targets, e.g. "root@10.0.0.1,root@10.0.0.2". The estate's
        // topology must live ONLY in the environment (.env.background on the
        // batch host), never in committed code. Empty = disabled (dev/CI).
        'hosts' => EnvSetting::env('FREEGLE_MONITORING_HOSTS', ''),
        // Private key path INSIDE the container. docker-compose bind-mounts
        // the real key from MONITORING_SSH_KEY_HOST_PATH (host-side var, same
        // split-name pattern as FIREBASE_HOST_PATH so the host path never
        // leaks into the container environment).
        'host_ssh_key' => EnvSetting::env('FREEGLE_MONITORING_SSH_KEY', '/etc/monitoring-ssh-key'),
        // How long security updates or a required reboot may stay pending on a
        // host before it is a red number on the SysAdmin Cron Jobs tab (see
        // HostPatchTracker). The default is for the weekly hosts: freegle-maint
        // patches each one every 7 days, plus 2 days of grace. db2 and db3 are
        // patched in alternate weeks, so each is done every 14 days: set those
        // to 16 in the overrides ("db2=16,db3=16", bare host names). The
        // overrides name hosts, so like FREEGLE_MONITORING_HOSTS they live in
        // .env.background, not here.
        'patch_max_age_days' => (int) EnvSetting::env('FREEGLE_MONITORING_PATCH_MAX_AGE_DAYS', 9),
        'patch_max_age_overrides' => EnvSetting::env('FREEGLE_MONITORING_PATCH_MAX_AGE_OVERRIDES', ''),
        // Per-host probe timeout. ConnectTimeout is 10s inside this budget.
        'host_ssh_timeout_seconds' => (int) EnvSetting::env('FREEGLE_MONITORING_SSH_TIMEOUT', 30),

        // stats:generate-daily — minimum per-group stats rows expected for
        // yesterday once the day's 02:30 run has had time to complete.
        'stats_daily_min_expected' => (int) EnvSetting::env('FREEGLE_MONITORING_STATS_DAILY_MIN', 1),

        // mail:digest:unified --mode=daily — minimum daily-digest sends expected
        // once the daily pilot is enabled (FREEGLE_DIGEST_DAILY_ALLOWLIST set).
        'digest_daily_min_expected' => (int) EnvSetting::env('FREEGLE_MONITORING_DIGEST_DAILY_MIN', 1),

        // queue:background-tasks — a pending task (unprocessed, unfailed, under
        // the retry cap) older than this many minutes signals a stuck worker.
        'background_tasks_max_age_minutes' => (int) EnvSetting::env('FREEGLE_MONITORING_BG_TASKS_MAX_AGE_MIN', 10),
        // Number of such stale-pending tasks tolerated before breaching.
        'background_tasks_backlog_threshold' => (int) EnvSetting::env('FREEGLE_MONITORING_BG_TASKS_BACKLOG', 0),

        // tn:sync — alert if no TrashNothing post has been ingested into
        // `messages` (tnpostid set) within this many hours. TN is a high-volume
        // feed, so a gap this long means TN is down or our ingestion is failing
        // every cycle. Only evaluated when FREEGLE_TN_INGEST_POSTS_VIA_API is on.
        'tn_posts_max_age_hours' => (int) EnvSetting::env('FREEGLE_MONITORING_TN_POSTS_MAX_AGE_HOURS', 6),
        // Minimum TN posts expected within that window.
        'tn_posts_min_expected' => (int) EnvSetting::env('FREEGLE_MONITORING_TN_POSTS_MIN', 1),

        // The same for TN chat messages written from the chat feed (chat_messages_tn). About 2,600
        // a day, with mail in every hour of a whole day measured. Only evaluated when
        // FREEGLE_TN_INGEST_CHAT_VIA_API is on.
        'tn_chat_max_age_hours' => (int) EnvSetting::env('FREEGLE_MONITORING_TN_CHAT_MAX_AGE_HOURS', 6),
        'tn_chat_min_expected' => (int) EnvSetting::env('FREEGLE_MONITORING_TN_CHAT_MIN', 1),

        // spam:refresh-mobile-cidrs — alert if the monthly UK-mobile CIDR
        // refresh hasn't written a row within this many days.
        'mobile_cidrs_max_age_days' => (int) EnvSetting::env('FREEGLE_MONITORING_MOBILE_CIDRS_MAX_AGE_DAYS', 40),

        // Shared backlog window for the per-minute processing queues
        // (messages:contentcheck, chats:process-incoming, memberships:process):
        // a row left unprocessed longer than this signals a stuck worker.
        'processing_backlog_max_age_minutes' => (int) EnvSetting::env('FREEGLE_MONITORING_PROCESSING_BACKLOG_MAX_AGE_MIN', 15),

        // users:process-exports — exports are heavier, so a larger window.
        'exports_backlog_max_age_minutes' => (int) EnvSetting::env('FREEGLE_MONITORING_EXPORTS_BACKLOG_MAX_AGE_MIN', 30),

        // embeddings:generate — a live post that arrived more than this many minutes ago (but
        // within the lookback below) and still has no embedding was passed over by several
        // runs. More than the threshold of them breaches.
        'embeddings_lag_max_age_minutes' => (int) EnvSetting::env('FREEGLE_MONITORING_EMBEDDINGS_LAG_MAX_AGE_MIN', 30),
        // Posts older than this are ignored by the lag check, so the few that can never be
        // embedded do not hold it red.
        'embeddings_lag_lookback_hours' => (int) EnvSetting::env('FREEGLE_MONITORING_EMBEDDINGS_LAG_LOOKBACK_HOURS', 6),
        'embeddings_lag_threshold' => (int) EnvSetting::env('FREEGLE_MONITORING_EMBEDDINGS_LAG_THRESHOLD', 5),
        // Minimum percentage of live posts in messages_spatial that must carry an embedding.
        // Healthy is about 99%.
        'embeddings_min_coverage_percent' => (float) EnvSetting::env('FREEGLE_MONITORING_EMBEDDINGS_MIN_COVERAGE', 97),

        // integrations:sync-whatjobs — alert if jobs.seenat hasn't advanced
        // within this many hours (tolerates the overnight gap + slow cold runs).
        'whatjobs_max_age_hours' => (int) EnvSetting::env('FREEGLE_MONITORING_WHATJOBS_MAX_AGE_HOURS', 24),

        // ripple:expand — alert when more than the threshold of 'expanding'
        // rows are further than max_age past next_expansion_at. A day is far
        // beyond the deliberate overnight pause plus the morning catch-up, so
        // rows that late mean the expander is wedged (2026-08-31: ~10k rows
        // sat days overdue for days, unnoticed). The threshold tolerates a few
        // individually-stuck rows without masking a stalled pipeline.
        'ripple_backlog_max_age_minutes' => (int) EnvSetting::env('FREEGLE_MONITORING_RIPPLE_BACKLOG_MAX_AGE_MIN', 1440),
        'ripple_backlog_threshold' => (int) EnvSetting::env('FREEGLE_MONITORING_RIPPLE_BACKLOG_THRESHOLD', 50),

        // data:git-summary (weekly) — alert if its config timestamp is older
        // than this many days.
        'git_summary_max_age_days' => (int) EnvSetting::env('FREEGLE_MONITORING_GIT_SUMMARY_MAX_AGE_DAYS', 10),

        // data:update-cpi (monthly) — alert if its config timestamp is older
        // than this many days.
        'cpi_max_age_days' => (int) EnvSetting::env('FREEGLE_MONITORING_CPI_MAX_AGE_DAYS', 40),
    ],

    // CookieYes watchdog (cookieyes:check): talks to CookieYes's MCP server over
    // OAuth. The login itself is stored in the `config` table by
    // cookieyes:authorize, not here. See docs/developers/reference/cookieyes-watchdog.md.
    'cookieyes' => [
        // Off stops the weekly schedule, for a deployment with no CookieYes account.
        'enabled' => (bool) EnvSetting::env('COOKIEYES_ENABLED', true),
        'base_url' => EnvSetting::env('COOKIEYES_BASE_URL', 'https://app.cookieyes.com'),
        // Trigger a new scan once the latest is this old.
        'rescan_after_days' => (int) EnvSetting::env('COOKIEYES_RESCAN_AFTER_DAYS', 30),
        // Fail the check once the latest scan is this old.
        'stale_after_days' => (int) EnvSetting::env('COOKIEYES_STALE_AFTER_DAYS', 45),
    ],

    // Google housekeeping (google:search-console-check, google:ads-check). Credentials come from
    // the environment, nothing is stored in the database. See
    // docs/developers/reference/google-housekeeping.md for how to create them.
    'google' => [
        'search_console_enabled' => (bool) EnvSetting::env('GOOGLE_SEARCH_CONSOLE_CHECK_ENABLED', true),
        'ads_enabled' => (bool) EnvSetting::env('GOOGLE_ADS_CHECK_ENABLED', true),
        // The service account's JSON key, base64 encoded (preferred) or as a file path.
        'service_account_b64' => EnvSetting::env('GOOGLE_SERVICE_ACCOUNT_B64', ''),
        'service_account_file' => EnvSetting::env('GOOGLE_SERVICE_ACCOUNT_FILE', ''),
        'search_console' => [
            // Comma separated property URLs to check. Empty means every property the service account can see.
            'sites' => EnvSetting::env('GOOGLE_SEARCH_CONSOLE_SITES', ''),
            'sitemap_url' => EnvSetting::env('GOOGLE_SEARCH_CONSOLE_SITEMAP', 'https://www.ilovefreegle.org/sitemap.xml'),
            // Only properties whose URL contains this are expected to have that sitemap.
            'sitemap_site_match' => 'ilovefreegle.org',
            'max_sitemap_age_days' => (int) EnvSetting::env('GOOGLE_SEARCH_CONSOLE_MAX_SITEMAP_AGE_DAYS', 14),
            // Live posts to ask Google about each week, as well as the home page. 0 turns it off.
            'inspect_posts' => (int) EnvSetting::env('GOOGLE_SEARCH_CONSOLE_INSPECT_POSTS', 3),
        ],
        'ads' => [
            // Optional. Google now grants Ads API access to the Cloud project (Explorer or Basic level in
            // the Cloud console), and a project with that access needs no developer token. Sent when set.
            'developer_token' => EnvSetting::env('GOOGLE_ADS_DEVELOPER_TOKEN', ''),
            'customer_id' => EnvSetting::env('GOOGLE_ADS_CUSTOMER_ID', ''),
            // Only needed when the account is reached through a manager account.
            'login_customer_id' => EnvSetting::env('GOOGLE_ADS_LOGIN_CUSTOMER_ID', ''),
            'client_id' => EnvSetting::env('GOOGLE_ADS_CLIENT_ID', ''),
            'client_secret' => EnvSetting::env('GOOGLE_ADS_CLIENT_SECRET', ''),
            'refresh_token' => EnvSetting::env('GOOGLE_ADS_REFRESH_TOKEN', ''),
            // Google retires old API versions about a year after release; bump when it does. v21 was
            // already gone (404) and v22 refused as deprecated on 2026-10-24.
            'api_version' => EnvSetting::env('GOOGLE_ADS_API_VERSION', 'v26'),
            // The Ad Grants click-through floor. 0 turns the check off.
            'min_ctr' => (float) EnvSetting::env('GOOGLE_ADS_MIN_CTR', 0.05),
        ],
    ],

    'lovejunk' => [
        'api' => EnvSetting::env('LOVE_JUNK_API', 'https://elmer.api-lovejunk.com/elmer/v1'),
        'secret' => EnvSetting::env('LOVE_JUNK_SECRET', ''),
    ],

    // Default matches V1's hardcoded GEOCODER constant (iznik.conf.php). The
    // Laravel migration parameterised this via env, but .env.background was
    // never updated — so for months WhatJobsService::geocodeAddress() silently
    // returned null on the first line, leaving the live jobs table pinned at
    // ~400 rows (only DB cache + UK postcode fallback could ever match).
    'geocoder' => EnvSetting::env('FREEGLE_GEOCODER_URL', 'https://geocode.ilovefreegle.org'),

    // The newest public store release of each app may be at most this old before
    // data:check-app-releases fails and the SysAdmin Cron Jobs tab goes red. Releases are
    // weekly, so 14 days is two missed releases.
    'app_release' => [
        'max_age_days' => (int) EnvSetting::env('APP_RELEASE_MAX_AGE_DAYS', 14),
    ],

    'whatjobs' => [
        'feed1' => EnvSetting::env('WHATJOBS_FEED1', ''),
        'feed2' => EnvSetting::env('WHATJOBS_FEED2', ''),
        // The newest job may be at most this old before integrations:check-whatjobs-freshness
        // fails and the SysAdmin Cron Jobs tab goes red.
        'max_feed_age_hours' => (int) EnvSetting::env('WHATJOBS_MAX_FEED_AGE_HOURS', 48),
        // ...and when WhatJobs published a newer feed than the jobs table holds this long ago.
        'max_unloaded_feed_hours' => (int) EnvSetting::env('WHATJOBS_MAX_UNLOADED_FEED_HOURS', 9),
        // integrations:sync-whatjobs refuses to replace the jobs table with a feed that keeps
        // fewer jobs than this (WhatJobsService::MIN_SWAP_JOBS explains the number).
        'min_swap_jobs' => (int) EnvSetting::env('WHATJOBS_MIN_SWAP_JOBS', 10000),
        // The partner dashboard login, read daily by integrations:whatjobs-clicks. Unset, the
        // command does nothing.
        'partner_url' => EnvSetting::env('WHATJOBS_PARTNER_URL', 'https://partner.whatjobs.com'),
        'partner_username' => EnvSetting::env('WHATJOBS_PARTNER_USERNAME', ''),
        'partner_password' => EnvSetting::env('WHATJOBS_PARTNER_PASSWORD', ''),
        // Who gets the sudden-change alerts and the weekly summary.
        'clicks_report_to' => EnvSetting::env('WHATJOBS_CLICKS_REPORT_TO', 'cto@ilovefreegle.org'),
    ],

    'reach_volunteering' => [
        'feed_url' => EnvSetting::env('REACH_VOLUNTEERING_FEED_URL', ''),
        'username' => EnvSetting::env('REACH_VOLUNTEERING_USER', ''),
        'password' => EnvSetting::env('REACH_VOLUNTEERING_PASSWORD', ''),
        // Reach's Drupal feed periodically returns a PHP fatal-error page
        // (max_execution_time exceeded) with HTTP 200 instead of JSON. Retry
        // a few times before giving up, since the timeout is load-related.
        'fetch_attempts'      => (int) EnvSetting::env('REACH_VOLUNTEERING_FETCH_ATTEMPTS', 3),
        'retry_delay_seconds' => (int) EnvSetting::env('REACH_VOLUNTEERING_RETRY_DELAY_SECONDS', 30),
    ],

    /*
    |--------------------------------------------------------------------------
    | AI item pictures
    |--------------------------------------------------------------------------
    |
    | Before a picture is generated for a new item name, Gemini says which item the
    | name means, so variants share one picture. A fixed model, because the reuse
    | rate and the judged quality were measured on this one: a "latest" alias would
    | change the answers underneath. No key means no cleaning: names are generated
    | as they were. docs/developers/reference/ai-item-images.md.
    |
    */
    'ai_images' => [
        'gemini_api_key' => EnvSetting::env('GOOGLE_GEMINI_API_KEY', ''),
        'clean_model' => EnvSetting::env('AI_IMAGE_CLEAN_MODEL', 'gemini-3.5-flash-lite'),
    ],

    /*
    |--------------------------------------------------------------------------
    | Auto-split of multi-item posts
    |--------------------------------------------------------------------------
    |
    | A new native OFFER that lists several separate things becomes a multi-item post: the
    | text splitter lists the items, the photo splitter gives each photo to the item it shows
    | and crops photos of several items. docs/developers/reference/auto-split.md.
    |
    | mode: "off" does nothing, "shadow" records what it would do in messages_autosplit
    | without changing the post, "on" splits. Anything else is off. The model is pinned,
    | because the prompts were tuned and backtested on it: a "latest" alias would change the
    | answers underneath.
    |
    */
    'autosplit' => [
        'mode' => EnvSetting::env('AUTOSPLIT_MODE', 'off'),
        'gemini_api_key' => EnvSetting::env('GOOGLE_GEMINI_API_KEY', ''),
        'model' => EnvSetting::env('AUTOSPLIT_MODEL', 'gemini-3.8-flash'),
        // Posts older than this when the job first sees them are left alone.
        'window_minutes' => (int) EnvSetting::env('AUTOSPLIT_WINDOW_MINUTES', 120),
        // Photos looked at per post; the rest stay shared post photos.
        'max_photos' => (int) EnvSetting::env('AUTOSPLIT_MAX_PHOTOS', 8),
    ],

    /*
    |--------------------------------------------------------------------------
    | EEE (Electrical and Electronic Equipment) Identification
    |--------------------------------------------------------------------------
    |
    | AI-powered classification of EEE items from Freegle post photos.
    | Results stored in SQLite to avoid MySQL schema churn.
    |
    | model options: 'claude' (reference), 'gemini', 'openai', 'together', 'ollama'
    |
    */
    'eee' => [
        'sqlite_path'     => EnvSetting::env('EEE_SQLITE_PATH', storage_path('eee/classifications.sqlite')),
        'model'           => EnvSetting::env('EEE_MODEL', 'gemini'),

        // Anthropic (Claude) — reference labeller.
        'anthropic_api_key' => EnvSetting::env('ANTHROPIC_API_KEY', ''),
        'claude_model'      => EnvSetting::env('EEE_CLAUDE_MODEL', 'claude-sonnet-4-6'),

        // Google Gemini. The default must be a model that still exists: the gemini-2.0
        // family is retired, and a retired default means every call 404s — which the
        // driver treats as a soft failure, so the hourly job "succeeds" classifying
        // nothing on any host that has not set EEE_GEMINI_MODEL.
        'gemini_api_key'  => EnvSetting::env('GOOGLE_GEMINI_API_KEY', ''),
        'gemini_model'    => EnvSetting::env('EEE_GEMINI_MODEL', 'gemini-3.5-flash-lite'),

        // OpenAI.
        'openai_api_key'  => EnvSetting::env('OPENAI_API_KEY', ''),
        'openai_model'    => EnvSetting::env('EEE_OPENAI_MODEL', 'gpt-4o'),

        // Together.ai — for multi-model comparison (Llama, Qwen etc.).
        'together_api_key' => EnvSetting::env('TOGETHER_API_KEY', ''),
        'together_model'   => EnvSetting::env('EEE_TOGETHER_MODEL', 'meta-llama/Llama-3.2-90B-Vision-Instruct-Turbo'),

        // Ollama — runs on Windows host; accessible from WSL/Docker via host.docker.internal.
        'ollama_base_url' => EnvSetting::env('EEE_OLLAMA_BASE_URL', 'http://host.docker.internal:11434'),
        'ollama_model'    => EnvSetting::env('EEE_OLLAMA_MODEL', 'llama3.2-vision'),

        // Claude subscription bridge — file-based IPC so Claude Code processes
        // images using the subscription rather than the pay-per-token API.
        // PHP writes job files here; Claude Code reads them and writes results.
        // Path must be visible to both the PHP container and the host Claude session.
        'bridge_path'            => EnvSetting::env('EEE_BRIDGE_PATH', storage_path('eee/bridge')),
        'bridge_timeout_seconds' => EnvSetting::env('EEE_BRIDGE_TIMEOUT', 300),

        // Whether to include follow-on chat as classification context.
        // Off by default — chat messages are private between users.
        'use_chat_data'   => EnvSetting::env('EEE_USE_CHAT_DATA', false),

        // Stats page: toggle each attribute on only after model comparison
        // confirms high inter-model agreement for that attribute.
        'publish_weight'    => EnvSetting::env('EEE_PUBLISH_WEIGHT', false),
        'publish_brands'    => EnvSetting::env('EEE_PUBLISH_BRANDS', false),
        'publish_category'  => EnvSetting::env('EEE_PUBLISH_CATEGORY', true),
        'publish_condition' => EnvSetting::env('EEE_PUBLISH_CONDITION', true),
    ],

    /*
    |--------------------------------------------------------------------------
    | Item Desirability
    |--------------------------------------------------------------------------
    |
    | Scoring of OFFER posts by expected demand for the item type, from the
    | offline-built artifact in item_desirability (see desirability:import-artifact).
    | The kNN settings govern cold-start scoring of never-seen titles via the
    | embedding sidecar; thresholds are calibrated by the analysis, not tunable
    | folklore - change them only alongside an artifact rebuild.
    |
    */
    'desirability' => [
        'model_version'  => EnvSetting::env('DESIRABILITY_MODEL_VERSION', 'desir-2026-08'),
        // Same sidecar the batch container already has wired for moderation checks.
        'sidecar_url'    => EnvSetting::env('EMBEDDING_SIDECAR_URL', ''),
        // Cold-start kNN over the artifact's reference embeddings (query-space,
        // the sidecar's own space on both sides).
        'knn_k'          => EnvSetting::env('DESIRABILITY_KNN_K', 10),
        'knn_min_cos'    => EnvSetting::env('DESIRABILITY_KNN_MIN_COS', 0.80),
        'knn_strong_cos' => EnvSetting::env('DESIRABILITY_KNN_STRONG_COS', 0.90),
        'knn_gamma'      => EnvSetting::env('DESIRABILITY_KNN_GAMMA', 8),
        // Bucket bounds for INFERRED (kNN) scores only; exact matches carry the
        // posterior-derived bucket computed at artifact build time.
        'bucket_low_max'  => EnvSetting::env('DESIRABILITY_BUCKET_LOW_MAX', 0.6),
        'bucket_high_min' => EnvSetting::env('DESIRABILITY_BUCKET_HIGH_MIN', 1.6),
    ],

    /*
    |--------------------------------------------------------------------------
    | Electricals page
    |--------------------------------------------------------------------------
    |
    | Grouping for the item lists on /electricals. Item names are folded to a
    | canonical type so brands and spellings of the same thing count once, and a
    | rare item is dropped when it is really a version of a common one.
    |
    | The near-identity threshold is high on purpose. Measured on live titles,
    | similarity scores "fridge freezer" against "freezer" at 0.93 and "cd
    | player" against "dvd player" at 0.85, so anything looser stops meaning
    | "the same item with an extra word" and starts meaning "a related thing".
    |
    */
    'electricals' => [
        // Same sidecar as everything else; empty means the word test runs alone.
        'sidecar_url'                => EnvSetting::env('EMBEDDING_SIDECAR_URL', ''),
        'variant_identical_cos'      => EnvSetting::env('ELECTRICALS_VARIANT_IDENTICAL_COS', 0.90),
        // How much commoner a rival has to be before a rare item counts as a
        // version of it, and the floor below which nothing counts as common.
        'variant_popularity_ratio'   => EnvSetting::env('ELECTRICALS_VARIANT_POPULARITY_RATIO', 3),
        'variant_min_popular_count'  => EnvSetting::env('ELECTRICALS_VARIANT_MIN_POPULAR_COUNT', 10),
    ],

    /*
    |--------------------------------------------------------------------------
    | Referrals to Support: the AI first pass
    |--------------------------------------------------------------------------
    |
    | When a moderator refers a chat to Support, support:first-pass runs one bounded AI pass over
    | the member's data and writes a brief, which the one mail to Support carries. The helper's address
    | and shared secret are the UX helper's (freegle.ux.prompts). Off unless
    | SUPPORT_FIRST_PASS_ENABLED is 1 or true; while off, the referral mail goes out without a brief.
    |
    | timeout: the helper's own deadline is 480 seconds (FIRST_PASS_DEADLINE_MS); this wait is 30 longer.
    | per_referrer_per_day: model passes one moderator may use a day, so one person cannot spend the pool.
    | max_age_minutes: a referral still waiting this long is mailed without a brief and is never run late.
    | run_minutes: one support:first-pass run stops taking new referrals after this long.
    |
    */
    'support' => [
        'first_pass' => [
            'enabled' => EnvSetting::flag(EnvSetting::env('SUPPORT_FIRST_PASS_ENABLED', false)),
            'timeout' => (int) EnvSetting::env('SUPPORT_FIRST_PASS_TIMEOUT', 510),
            'per_referrer_per_day' => (int) EnvSetting::env('SUPPORT_FIRST_PASS_PER_REFERRER_PER_DAY', 10),
            'max_age_minutes' => (int) EnvSetting::env('SUPPORT_FIRST_PASS_MAX_AGE_MINUTES', 60),
            'run_minutes' => (int) EnvSetting::env('SUPPORT_FIRST_PASS_RUN_MINUTES', 10),
            // Where the batch fetches chat images from, the way the Go API builds them.
            'uploads_url' => EnvSetting::env('UPLOADS', 'https://uploads.ilovefreegle.org:8080/'),
        ],
    ],


    /*
    |--------------------------------------------------------------------------
    | UX telemetry
    |--------------------------------------------------------------------------
    |
    | Read by ux:rollup-daily and ux:weekly-report. Contract:
    | docs/developers/reference/ux-telemetry.md.
    |
    | features: feature key => Vue route NAMES (Nuxt names nested routes with a hyphen, so
    | pages/volunteering/[[id]].vue is "volunteering-id"). A feature counts as used on a day
    | when a page_view carries one of them. Add a line when a feature ships.
    |
    | flow_entry_routes: flow => the route names whose page_view is "someone arrived at the
    | flow", the denominator the data-health check holds flow_start events against.
    |
    */
    'ux' => [
        'features' => [
            'volunteering'    => ['volunteering', 'volunteering-id', 'volunteerings'],
            'communityevents' => ['communityevents', 'communityevents-groupid', 'communityevent-id'],
            'stories'         => ['stories', 'stories-groupid', 'story-id'],
            'chitchat'        => ['chitchat', 'chitchat-id'],
            'settings'        => ['settings', 'settings-confirmmail'],
            'myposts'         => ['myposts', 'mypost-id'],
            'chats'           => ['chats', 'chats-id', 'chats-reply'],
            'browse'          => ['browse', 'browse-term'],
            'promote'         => ['promote'],
            'donate'          => ['donate'],
            'mydata'          => ['mydata'],
        ],
        'flow_entry_routes' => [
            'give'     => ['give', 'give-mobile'],
            'ask'      => ['ask', 'ask-mobile'],
            'reply'    => ['message-id'],
            'settings' => ['settings'],
        ],
        // health_change_points: event metric => first full day it was collected the way it is
        // today. The data-health check builds its baseline only from days on or after this, so a
        // change in sampling (scroll and impressions went to 10% of sessions on 13 October 2026)
        // or in what is sent (flow lines began that day) is not read as a fall or a rise.
        'health_change_points' => [
            'event:interaction' => '2026-10-14',
            'event:impressions' => '2026-10-14',
            'event:flow'        => '2026-10-14',
        ],
        // The member surveys (ux:prompt, ux:prompts-tick). See
        // docs/developers/reference/ux-member-surveys.md.
        'prompts' => [
            'helper_url' => EnvSetting::env('UX_HELPER_URL', 'http://ai-support-helper:3000'),
            // Coding a prompt's answers into problems uses no tools, but writing 300 answers out as
            // JSON can take several minutes. This wait must be LONGER than the helper's own limit
            // (10 minutes, UX_THEMES_TIMEOUT_MS in claude-agent-sdk/ux-themes.js), or the batch
            // hangs up first, the helper aborts on the disconnect and every retry fails the same way.
            'themes_timeout' => (int) EnvSetting::env('UX_THEMES_TIMEOUT', 660),
            // Shared secret the helper's /internal/ux-themes and /internal/ux-groups routes require in
            // the X-Freegle-Internal-Secret header, on top of its private-address check. Unset, the
            // helper refuses everything and the batch does not try.
            'internal_secret' => EnvSetting::env('UX_INTERNAL_SECRET', ''),
            // Free-text answers go to an AI service for coding. Only 1 and true open this gate, set by
            // a person after the public privacy wording has been checked to cover that. A bare (bool)
            // cast would read "off" and "no" as true.
            'privacy_cleared' => EnvSetting::flag(EnvSetting::env('UX_PRIVACY_CLEARED', false)),
        ],
        'report_to'       => EnvSetting::env('UX_REPORT_TO', EnvSetting::env('FREEGLE_GEEKS_ADDR', 'geeks@ilovefreegle.org')),
        'sample_per_step' => 20,

        // The automated experiment loop (ux:experiments-tick). Caps and thresholds are settings
        // so the loop can be tuned without a deploy of the batch code. See
        // docs/developers/reference/ux-experiments.md.
        'experiments' => [
            // No more than this many running at once, and none for longer than this.
            'max_concurrent' => (int) EnvSetting::env('UX_EXPERIMENTS_MAX_CONCURRENT', 5),
            'max_hours' => (int) EnvSetting::env('UX_EXPERIMENTS_MAX_HOURS', 24),
            // Only flows that started at least this long ago are counted (what they did is counted
            // up to now): a flow started later has not had time to finish, and the arm getting
            // more traffic would look worse for it.
            'settle_minutes' => (int) EnvSetting::env('UX_EXPERIMENTS_SETTLE_MINUTES', 45),
            // Each arm needs this many flow starts before a decision at the end. An early stop
            // and any re-weighting of the traffic need the larger figure (every hourly look is
            // another chance to be fooled by noise, so they ask for much more).
            'min_starts_per_arm' => (int) EnvSetting::env('UX_EXPERIMENTS_MIN_STARTS', 50),
            'early_min_starts_per_arm' => (int) EnvSetting::env('UX_EXPERIMENTS_EARLY_MIN_STARTS', 300),
            // At the end: adopt at or above this probability the change is better AND when the
            // expected loss, if it is not, is under this many points; revert at or below one minus
            // the probability; inconclusive (and off) otherwise.
            'adopt_probability' => (float) EnvSetting::env('UX_EXPERIMENTS_ADOPT_P', 0.80),
            'max_expected_loss_points' => (float) EnvSetting::env('UX_EXPERIMENTS_MAX_LOSS_POINTS', 0.5),
            // On any hourly read, once both arms have early_min_starts_per_arm.
            'early_adopt_probability' => (float) EnvSetting::env('UX_EXPERIMENTS_EARLY_ADOPT_P', 0.99),
            'early_revert_probability' => (float) EnvSetting::env('UX_EXPERIMENTS_EARLY_REVERT_P', 0.02),
            // A guardrail trips only when the arm is worse by more than this many points. The
            // chance of a false alarm across ALL of an experiment's k guardrails together is split
            // between them: at the end the change is blocked when one is worse with probability
            // 1 - guardrail_error / k, and reverted at once on any read at 1 - early_guardrail_error / k
            // (and only once both arms have early_min_starts_per_arm starts). Each is read once
            // this many events are behind it across both arms.
            'guardrail_margin_points' => (float) EnvSetting::env('UX_EXPERIMENTS_GUARDRAIL_MARGIN', 2.0),
            'guardrail_error' => (float) EnvSetting::env('UX_EXPERIMENTS_GUARDRAIL_ERROR', 0.10),
            'early_guardrail_error' => (float) EnvSetting::env('UX_EXPERIMENTS_EARLY_GUARDRAIL_ERROR', 0.03),
            'guardrail_min_events' => (int) EnvSetting::env('UX_EXPERIMENTS_GUARDRAIL_MIN', 100),
            // Thompson sampling moves traffic towards the arm that is winning each hour, inside a
            // band: control keeps at least this share and no variant takes more than the cap, so
            // the comparison keeps enough people on both sides to be read in a day.
            'bandit' => EnvSetting::env('UX_EXPERIMENTS_BANDIT', true),
            'min_control_share' => (int) EnvSetting::env('UX_EXPERIMENTS_MIN_CONTROL', 35),
            'max_variant_share' => (int) EnvSetting::env('UX_EXPERIMENTS_MAX_VARIANT', 65),
            // A variant whose share of starts is further than this many points (and more than chance
            // allows) from the share it was served is never adopted: the completion rate is among
            // those who started, so a change that loses people before the start event can look
            // better while fewer people finish.
            'sample_ratio_points' => (float) EnvSetting::env('UX_EXPERIMENTS_SAMPLE_RATIO_POINTS', 5.0),
            // An adopted experiment whose switch has not been cleaned out of the code after this
            // many days is reported as overdue.
            'cleanup_days' => (int) EnvSetting::env('UX_EXPERIMENTS_CLEANUP_DAYS', 7),
            // start() refuses an experiment whose expected effect a day of its flow would adopt
            // with less than this probability (0 turns the check off); the expected effect is
            // the design's expected_points, or default_expected_points when the design has none.
            'min_power' => (float) EnvSetting::env('UX_EXPERIMENTS_MIN_POWER', 0.30),
            'default_expected_points' => (float) EnvSetting::env('UX_EXPERIMENTS_DEFAULT_EXPECTED_POINTS', 5.0),
            // A stored read older than this many hours is never used to adopt; past the end the
            // tick waits up to stale_wait_hours for Loki and then marks the experiment inconclusive.
            'stale_read_hours' => (int) EnvSetting::env('UX_EXPERIMENTS_STALE_READ_HOURS', 2),
            'stale_wait_hours' => (int) EnvSetting::env('UX_EXPERIMENTS_STALE_WAIT_HOURS', 6),
            // After adoption this percentage of members keeps the old version, and for holdout_days
            // the tick compares it once a day with the adopted arm and reverts a gain that decayed.
            'holdout_share' => (int) EnvSetting::env('UX_EXPERIMENTS_HOLDOUT_SHARE', 10),
            'holdout_days' => (int) EnvSetting::env('UX_EXPERIMENTS_HOLDOUT_DAYS', 14),
            // High, and needed on this many daily looks in a row: with up to 14 looks a loose bar
            // would undo good changes by chance.
            'holdout_revert_probability' => (float) EnvSetting::env('UX_EXPERIMENTS_HOLDOUT_REVERT_P', 0.99),
            'holdout_revert_looks' => (int) EnvSetting::env('UX_EXPERIMENTS_HOLDOUT_REVERT_LOOKS', 2),
        ],

        // The run length of an experiment decided on the server (mail, push, server code), per
        // channel. ceiling_hours is the longest run (max_hours) a start is allowed. intake_hours is how
        // long arms are served by default, and the rest of the run is the window members have to
        // convert in. A web experiment keeps the global max_hours above. docs/developers/reference/
        // ux-experiments.md, "Experiments in mail, push and the server".
        'channels' => [
            'push' => ['ceiling_hours' => 48, 'intake_hours' => 24],
            'email' => ['ceiling_hours' => 168, 'intake_hours' => 24],
            'server' => ['ceiling_hours' => 336, 'intake_hours' => 168],
        ],

        // Metric sources: the name an experiment gives in design.source => the class that counts it
        // from the database instead of from Loki (App\Services\Ux\UxMetricSource).
        'sources' => [
            'email_click' => \App\Services\Ux\Sources\EmailClickSource::class,
            'active_after' => \App\Services\Ux\Sources\ActiveAfterSource::class,
            'hosting_ad_click' => \App\Services\Ux\Sources\HostingAdClickSource::class,
        ],
    ],

    // Royal Mail address data (PAF): paf:import-run, from the PAF update on SysAdmin Housekeeping. The
    // extractor sidecar (paf-extractor/) holds the AFD SFTP login itself. See
    // docs/ops/runbooks/paf-address-data.md.
    'paf' => [
        'extractor_url' => EnvSetting::env('PAF_EXTRACTOR_URL', 'http://paf-extractor:8080'),
        // Lines per batch, and a pause between batches to leave the database room.
        'batch_size' => (int) EnvSetting::env('PAF_BATCH_SIZE', 1000),
        'pause_ms' => (int) EnvSetting::env('PAF_PAUSE_MS', 0),
    ],
];
