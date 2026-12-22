<?php

use Illuminate\Support\Facades\Schedule;

/**
 * Define the application's command schedule.
 *
 * IMPORTANT: Most commands are disabled for now. Only enable when ready to go live.
 * Commands are gradually being enabled as we migrate from the legacy V1 PHP crontab.
 */

// Helper to build a per-command log path for output capture.
$cronLogDir = storage_path('logs/cron');
if (!is_dir($cronLogDir)) {
    mkdir($cronLogDir, 0755, true);
}

if (!function_exists('cronLog')) {
    function cronLog(string $command): string
    {
        $safe = str_replace([':', ' ', '/', '--'], ['_', '_', '_', '_'], $command);

        return storage_path('logs/cron/'.$safe.'.log');
    }
}

// Point the withoutOverlapping() mutexes below at the configured store. Under the
// default LOCK_STORE=flock this is a no-op (FlockEventMutex handles locking); under
// LOCK_STORE=redis it backs overlap protection with a redis TTL lock that survives
// across the per-tick schedule:run processes and is independent of the primary DB —
// the resilient path for our all-runInBackground jobs. See App\Console\SchedulerMutex.
\App\Console\SchedulerMutex::apply(app(\Illuminate\Console\Scheduling\Schedule::class));

// =============================================================================
// DEPLOYMENT SWITCHES (see docs/developers/reference/deployment-switches.md)
// =============================================================================
// Another deployment of this codebase adds its own jobs in an overlay file that
// Freegle does not ship, and can choose to run ONLY those. Both default to how
// Freegle runs today: no overlay, the full schedule below.
$scheduleOverlay = (string) config('freegle.schedule.overlay', '');
if ($scheduleOverlay !== '') {
    if (! str_starts_with($scheduleOverlay, '/')) {
        $scheduleOverlay = base_path($scheduleOverlay);
    }
    if (is_file($scheduleOverlay)) {
        require $scheduleOverlay;
    }
}
if (config('freegle.schedule.profile', 'full') === 'overlay-only') {
    return;
}

// =============================================================================
// ACTIVE SCHEDULED COMMANDS
// =============================================================================

// Deployment watch - disabled (not used in Docker environment).
// Was: detect code updates via version.txt and auto-refresh application.
// Schedule::command('deploy:watch')
//     ->everyMinute()
//     ->withoutOverlapping()
//     ->appendOutputTo(cronLog('deploy:watch'))
//     ->runInBackground();

// Welcome mail processing - check for pending welcome mails every minute.
// Uses PreventsOverlapping trait for flock-based locking (released on process death).
// Uses runInBackground() so it doesn't block other scheduled commands.
// Uses --spool to write to file for resilient async processing.
Schedule::command('mail:welcome:send --limit=100 --spool')
    ->everyMinute()
    ->appendOutputTo(cronLog('mail:welcome:send'))
    ->runInBackground();

// =============================================================================
// IMAGE OBJECT STORE (docs/ops/runbooks/images-to-object-storage.md)
// =============================================================================
// tusd writes uploads to a local spool; this moves each completed one to the
// bucket. Inert until IMAGE_STORE_ENABLED, which waits for
// images:object-store-check to pass against the real bucket. withoutOverlapping
// because a slow bucket must queue the next minute's pass, not double it.
Schedule::command('images:push-spool')
    ->everyMinute()
    ->withoutOverlapping(10)
    ->when(fn () => (bool) config('freegle.image_store.enabled', false))
    ->appendOutputTo(cronLog('images:push-spool'))
    ->runInBackground();

// Proves the bucket is still writable and, above all, still PUBLICLY readable:
// the read chain in frontend-nginx ends at the bucket, so a bucket that stops
// answering (public read switched off, key revoked, service disabled) shows up
// only as every image not in the spool going missing. --report raises
// ObjectStoreUnavailable in Sentry.
Schedule::command('images:object-store-check --report')
    ->everyTenMinutes()
    ->withoutOverlapping(10)
    ->when(fn () => (bool) config('freegle.image_store.enabled', false))
    ->appendOutputTo(cronLog('images:object-store-check'))
    ->runInBackground();

// =============================================================================
// AZURE ARCHIVE COPY (docs/ops/runbooks/azure-archive-migration.md)
// =============================================================================
// Copies V1's archived images off Azure inside the free egress. The copy is
// inert until AZURE_ARCHIVE_ENABLED, and even then fetches nothing unless the
// read-only Azure app shows room under the ceiling. The status check watches
// the Azure bill from the moment that app is set up, copy or no copy.
Schedule::command('azure-archive:copy')
    ->everyFifteenMinutes()
    ->withoutOverlapping(60)
    ->when(fn () => (bool) config('freegle.azure_archive.enabled', false))
    ->appendOutputTo(cronLog('azure-archive:copy'))
    ->runInBackground();

Schedule::command('azure-archive:status --report')
    ->hourlyAt(23)
    ->withoutOverlapping(30)
    ->when(fn () => \App\Services\AzureArchive\AzureClient::fromConfig()->configured())
    ->appendOutputTo(cronLog('azure-archive:status'))
    ->runInBackground();

Schedule::command('azure-archive:check-serving --report')
    ->dailyAt('06:40')
    ->withoutOverlapping(30)
    ->when(fn () => (bool) config('freegle.azure_archive.enabled', false))
    ->appendOutputTo(cronLog('azure-archive:check-serving'))
    ->runInBackground();

// Record the deployed Laravel commit so /api/version reports the live build
// (the monitor-fsm "verified-live" reply gate compares it against merged PRs).
// Lightweight (just a config upsert) — safe to run frequently; deploy:watch is
// disabled and deploy:refresh is too heavy to schedule.
Schedule::command('deploy:record-commit')
    ->everyFifteenMinutes()
    ->withoutOverlapping(30)
    ->appendOutputTo(cronLog('deploy:record-commit'))
    ->runInBackground();

// Code Deployed row on the Cron Jobs tab: overdue when green master has waited more than a
// week to be deployed. Reads the production branch on GitHub (anonymous, two calls an hour).
Schedule::command('deploy:check-lag')
    ->hourlyAt(17)
    ->withoutOverlapping(30)
    ->appendOutputTo(cronLog('deploy:check-lag'))
    ->runInBackground();

// Chat notifications - run continuously with internal looping.
// Uses PreventsOverlapping trait for flock-based locking (released on process death).
// User2User notifications.
Schedule::command('mail:chat:user2user --max-iterations=60 --spool')
    ->everyMinute()
    ->appendOutputTo(cronLog('mail:chat:user2user'))
    ->runInBackground();

// Mod2Mod notifications.
Schedule::command('mail:chat:mod2mod --max-iterations=60 --spool')
    ->everyMinute()
    ->appendOutputTo(cronLog('mail:chat:mod2mod'))
    ->runInBackground();

// User2Mod notifications.
Schedule::command('mail:chat:user2mod --max-iterations=60 --spool')
    ->everyMinute()
    ->appendOutputTo(cronLog('mail:chat:user2mod'))
    ->runInBackground();


// Fetch UK CPI inflation data from ONS - runs monthly.
// Used to inflation-adjust the "benefit of reuse" value from the 2011 WRAP report.
// Sends alert email to GeekAlerts if fetch fails.
Schedule::command('data:update-cpi')
    ->monthly()
    ->withoutOverlapping(360)
    ->appendOutputTo(cronLog('data:update-cpi'))
    ->runInBackground();

// Refresh UK mobile-carrier IP ranges (from RIPEstat) into spam_whitelist_ips so
// CGNAT shared-egress IPs stay exempt from the IP-abuse check (Discourse #9768).
Schedule::command('spam:refresh-mobile-cidrs')
    ->monthly()
    ->withoutOverlapping(360)
    ->appendOutputTo(cronLog('spam:refresh-mobile-cidrs'))
    ->runInBackground();

// Content check — run all content checks on unprocessed pending messages.
// Promotes clean messages from non-moderated users to Approved; keeps others
// in Pending with failure reasons stored, then notifies group mods.
Schedule::command('messages:contentcheck')
    ->everyMinute()
    ->withoutOverlapping(15)
    ->appendOutputTo(cronLog('messages:contentcheck'))
    ->runInBackground();

// Maintain rippling-out reach (rippling_reach) for active posts.
// Computes per-post reach via the routing server and advances it over time per
// the hazard schedule. Dark until browse/digest/reply-eligibility read it.
//
// Gated by the master activation switch: while ripple.enabled is false the cron is not scheduled at
// all, so no reach is computed, nothing is rippled into new groups, and every reach consumer stays
// inert. This lets the whole feature ship dark and be turned on later with just RIPPLE_ENABLED=true.
if (config('freegle.ripple.enabled')) {
    // --limit=500: the ExpandCommand default is 50 (a conservative memory-pressure floor). Running
    // network-wide the reach population reaches ~11k expanding rows generating ~185 due-advances per
    // tick; initialiseNew and advanceDue each take the full limit, so 500 clears steady-state advances
    // with headroom and drains any initialisation backlog quickly, while staying well under the
    // routing-server load the rollout sustained. Tune via historical due-rate if the routing host strains.
    Schedule::command('ripple:expand', ['--limit' => 500])
        ->everyMinute()
        ->withoutOverlapping(15)
        ->appendOutputTo(cronLog('ripple:expand'))
        ->runInBackground();
}

// Group experiment (per-group before/after): when RIPPLE_WITHIN_GROUPS lists group ids, ripple ONLY
// those groups' posts - even while the global switch above is OFF. The scoped run bypasses the global
// gate in ExpandService::process(), so the rest of the network stays dark. During the experiment you
// run with RIPPLE_ENABLED=false and RIPPLE_WITHIN_GROUPS set, so only this scoped cron is active.
$rippleWithinGroups = (array) config('freegle.ripple.within_groups', []);
if (!empty($rippleWithinGroups)) {
    // --limit=200: at scoped-experiment scale the reach population is ~3.6k expanding rows generating
    // ~60 due-advances per tick, so the default 50 budget is fully consumed advancing and starves new
    // initialisation (the new-group backlog stops draining). 200 leaves headroom for both advances and
    // new inits without over-driving the routing server. Tune up if due-advances approach the limit.
    Schedule::command('ripple:expand', ['--within-group' => implode(',', $rippleWithinGroups), '--limit' => 200])
        ->everyMinute()
        ->withoutOverlapping(15)
        ->appendOutputTo(cronLog('ripple:expand-experiment'))
        ->runInBackground();
}

// Release/expire held external (email/TN) replies as posts ripple out (#3).
// Inert until the reach engine is live -- nothing to release until a reply is held.
Schedule::command('ripple:release-replies')
    ->everyMinute()
    ->withoutOverlapping(15)
    ->appendOutputTo(cronLog('ripple:release-replies'))
    ->runInBackground();

// A ripple-created membership becomes ordinary once the member has posted on the
// community, replied to one of its posts, or written back to one of its members about
// their rippled post, so its moderators can write to them (Discourse 10239).
Schedule::command('ripple:clear-engaged')
    ->everyFiveMinutes()
    ->withoutOverlapping(30)
    ->appendOutputTo(cronLog('ripple:clear-engaged'))
    ->runInBackground();

// Keep every member on the travel-time budget their own surroundings justify.
//
// settings.browseReachMaxDistance is what holds each member to their own density band. Posts
// ripple out to the widest budget any band earns ON THE UNDERSTANDING that each recipient is
// then held back to theirs, so a member without it receives posts from up to 45 minutes away -
// exactly what the banding exists to prevent. This command is the only thing that writes it.
//
// Two passes, because they answer different questions.
//
// The full pass: it gives a band default to members who have none, and RECONCILES the ones who
// already have a value - following a member who moves from a village to a city, and an area
// that has grown denser since its members were measured. It walks every user (~2.9M rows) and
// makes a routing call per distinct location, but the memos make that far cheaper than the row
// count suggests: measured on live 2026-09-01, 132,228 members scanned in 2h33m (02:40 to
// 05:12). That fits inside a night, so it runs nightly rather than monthly - a member who joins
// today should not wait weeks for the band that holds them to the distance their own
// surroundings justify, and a stale band is the difference between a rural member seeing their
// nearest town's posts and not.
//
// This replaces a separate daily --missing-only pass, which existed only because the full one
// was thought too heavy to run often. The option is still there for a quick manual catch-up;
// scheduling it alongside a nightly full pass would just do the same work twice.
Schedule::command('browse:backfill-max-distance')
    ->dailyAt('02:40')
    // 12h, not the 24h default: a killed run's lock has to self-heal well inside a day
    // (SchedulerResilienceTest, incident 2026-07-02), and with a nightly schedule a longer
    // lock would cost a night's run for nothing.
    ->withoutOverlapping(720)
    ->appendOutputTo(cronLog('browse:backfill-max-distance-full'))
    ->runInBackground();

// First reply: getting one in quickly, and making the wait bearable when there isn't one.
// All three are gated by freegle.firstreply.* and are no-ops until those are switched on.
if (config('freegle.firstreply.enabled')) {
    // Fill in each rippling post's EVENTUAL reach. Kept out of ripple:expand because that is
    // the hot single-writer loop and this occasionally has to call the routing server.
    Schedule::command('firstreply:maxreach')
        ->everyMinute()
        ->withoutOverlapping(15)
        ->appendOutputTo(cronLog('firstreply:maxreach'))
        ->runInBackground();

    // Mail the people whose own open post or saved search matches a new post. Every
    // minute, because the whole point is speed and a post is matched as soon as it is
    // seen (matchmail.quiet_minutes = 0). Cheap in steady state: a post is only ever
    // matched once, so each run only does real work for whatever arrived in the last
    // minute.
    Schedule::command('firstreply:matchmail')
        ->everyMinute()
        ->withoutOverlapping(15)
        ->appendOutputTo(cronLog('firstreply:matchmail'))
        ->runInBackground();

    // Freegle's own messages to the poster. Nothing here is due sooner than an hour after
    // posting, so five minutes is as often as it could possibly matter.
    //
    // Gated on the chat switch as well as the master one: the chat is currently OFF
    // (see config/freegle.php), EngagementService returns immediately when it is, and a
    // cron whose only job is to rediscover that is a process spawn every five minutes for
    // nothing. Switching the flag back on brings the schedule entry back with it.
    if (config('freegle.firstreply.chat.enabled')) {
        Schedule::command('firstreply:engage')
            ->everyFiveMinutes()
            ->withoutOverlapping(15)
            ->appendOutputTo(cronLog('firstreply:engage'))
            ->runInBackground();
    }
}

// Best-effort "quicker to get to" moderator notes for rippled-in posts, computed out of the hot
// ripple:expand cron so its routing/KNN calls can't slow rippling (freegle.ripple.proximity_notes
// gates it; withoutOverlapping keeps a slow run from stacking).
Schedule::command('ripple:proximity-notes')
    ->everyFiveMinutes()
    ->withoutOverlapping(15)
    ->appendOutputTo(cronLog('ripple:proximity-notes'))
    ->runInBackground();

// Walk Pending posts in shadow/approve-trial groups (FREEGLE_AUTOMOD_SHADOW_GROUPS,
// FREEGLE_AUTOAPPROVE_TRIAL_GROUPS) through the automod chart once their content check has
// run, and record the verdict on messages_automod. Runs every minute, before
// messages:auto-approve-clean, so that command's "clean" check has a fresh row to read.
// Dark by default: AutomodMode::eligibleGroupIds() gates it inside the service. Overlap
// expiry bounded (minutes) so a killed run can't leave a mutex behind indefinitely.
Schedule::command('messages:automod')
    ->everyMinute()
    ->withoutOverlapping(15)
    ->appendOutputTo(cronLog('messages:automod'))
    ->runInBackground();

// Auto-approve content-check-clean posts from NULL-status ("auto-moderated") members
// after the configured delay (default 20 min), unless danger signals are present and
// excluding a quality-check sample. Runs every minute so the window is honoured tightly.
// Dark by default: FREEGLE_AUTOAPPROVE_ENABLED / FREEGLE_AUTOAPPROVE_TRIAL_GROUPS gate it
// inside the service. Overlap expiry bounded (minutes) so a killed run can't leave a
// mutex behind that stalls auto-approval for the default 24h.
Schedule::command('messages:auto-approve-clean')
    ->everyMinute()
    ->withoutOverlapping(15)
    ->appendOutputTo(cronLog('messages:auto-approve-clean'))
    ->runInBackground();

// Update UK spatial data - runs monthly.
// Downloads UK OSM PBF file and rebuilds deprivation quintile CSV for spatial server.
// Signals Go spatial server to reload after update.
Schedule::command('spatial:update-data')
    ->weeklyOn(3, '03:00')
    ->withoutOverlapping(360)
    ->appendOutputTo(cronLog('spatial:update-data'))
    ->runInBackground();

// Classify newly-approved OFFERs as electrical or not, with Gemini Flash.
//
// Feeds the /electricals page. Hourly rather than more often because the page reports
// rolling twelve-month figures, so freshness inside the day buys nothing.
//
// --limit=1000 is comfortably above the real arrival rate: live runs ~1,560 distinct
// OFFERs a day, i.e. ~65 an hour. (Counting messages_groups suggests 5-6k a day, but that
// is the rippling fan-out - one row per group a post reaches - not distinct posts.) The
// limit is a backstop against a backlog after an outage flooding the API in one pass, and
// the command tracks its own high-water mark, so a capped run simply resumes next hour.
Schedule::command('eee:classify-new --limit=1000')
    ->hourly()
    ->withoutOverlapping(120)
    ->appendOutputTo(cronLog('eee:classify-new'))
    ->runInBackground();

// Regenerate the public /electricals page payload.
//
// Daily, not hourly: every figure is a rolling twelve-month aggregate, so intra-day
// freshness would cost a heavy pass over messages joined to messages_eee, messages_items
// and messages_outcomes and change nothing a reader could see. Runs after
// eee:classify-new has had the night to catch up. 05:50, after the hold the data-node
// maintenance puts on the scheduler (BackupDrainWindowTest).
Schedule::command('electricals:stats')
    ->dailyAt('05:50')
    ->withoutOverlapping(240)
    ->appendOutputTo(cronLog('electricals:stats'))
    ->runInBackground();

// Score newly-approved OFFERs for item desirability.
//
// A quiet no-op (single EXISTS query) until an operator imports an artifact with
// desirability:import-artifact, so scheduling it is free on hosts without one.
// Hourly like eee:classify-new and for the same reason: it tracks a high-water
// mark over the approval clock, and ~65 distinct OFFERs arrive an hour, so
// --limit=2000 only matters when catching up after an outage. Most posts score
// with a single indexed lookup; only never-seen titles touch the embedding
// sidecar (soft dependency - scoring falls back to 'default' without it).
Schedule::command('desirability:score-new --limit=2000')
    ->hourly()
    ->withoutOverlapping(120)
    ->appendOutputTo(cronLog('desirability:score-new'))
    ->runInBackground();

// Recompute items.popularity from messages_items.
//
// ItemService maintains this forwards now, but a weekly reconciliation keeps it honest:
// the column had drifted to near-zero because the increment was missing altogether, and
// it feeds the popularity-weighted mean item weight in AuthorityStatsService,
// StatsGenerationService and the Go item/impact endpoint. Sets rather than adds, so it
// simply corrects any drift.
Schedule::command('items:backfill-popularity')
    ->weeklyOn(0, '03:40')
    ->withoutOverlapping(240)
    ->appendOutputTo(cronLog('items:backfill-popularity'))
    ->runInBackground();

// Look at the web domains in active members' email addresses for the Krystal hosting ad. A few
// hundred a night, one page fetch each, outside the backup drain window.
Schedule::command('hosting:scan-domains --limit=300')
    ->dailyAt('02:20')
    ->withoutOverlapping(180)
    ->appendOutputTo(cronLog('hosting:scan-domains'))
    ->runInBackground();

// Link accounts that gave the same mobile number or street address in chat, so they show up
// in ModTools Related Members. Daily rather than hourly: nothing here is urgent, and a
// duplicate account that has sat unnoticed for years does not need spotting within the hour.
// The scan window overlaps the gap between runs so a slow day never drops anything.
Schedule::command('users:detect-related --days=3')
    ->dailyAt('04:40')
    ->withoutOverlapping(120)
    ->appendOutputTo(cronLog('users:detect-related'))
    ->runInBackground();

// Auto-approve pending messages after 48 hours.
// V1: cron/autoapprove.php
Schedule::command('messages:auto-approve')
    ->hourly()
    ->withoutOverlapping(120)
    ->appendOutputTo(cronLog('messages:auto-approve'))
    ->runInBackground();

// Auto-repost messages based on group repost settings.
// V1: cron/autorepost.php
Schedule::command('messages:auto-repost')
    ->hourly()
    ->withoutOverlapping(120)
    ->appendOutputTo(cronLog('messages:auto-repost'))
    ->runInBackground();

// Chase up messages with replies but no outcome.
// V1: cron/chaseup.php
//
// Without --skip-languishing this also scanned for languishing posts every hour. That
// scan finds the same ~1,840 posts each time, and notifyLanguishing will only raise one
// notification per person per day regardless, so 23 of the 24 daily scans could never
// do anything. It has its own schedule below.
Schedule::command('messages:chase-up --skip-languishing')
    ->hourly()
    ->withoutOverlapping(120)
    ->appendOutputTo(cronLog('messages:chase-up'))
    ->runInBackground();

// The languishing-posts scan, once a day. It raises an in-app notification rather than
// sending mail, so the time only needs to be somewhere sensible in the member's day.
Schedule::command('messages:chase-up --languishing-only')
    ->dailyAt('09:00')
    ->withoutOverlapping(120)
    ->appendOutputTo(cronLog('messages:chase-up-languishing'))
    ->runInBackground();

// Deduplicate searches.
// V1: cron/searchdups.php
Schedule::command('cleanup:search-duplicates')
    ->hourly()
    ->withoutOverlapping(120)
    ->appendOutputTo(cronLog('cleanup:search-duplicates'))
    ->runInBackground();

// Deduplicate chat messages.
// V1: cron/chatdups.php
Schedule::command('cleanup:chat-duplicates')
    ->everyTwoHours()
    ->withoutOverlapping(120)
    ->appendOutputTo(cronLog('cleanup:chat-duplicates'))
    ->runInBackground();

// Archive old duplicate profile images, keeping latest per user.
// V1: cron/archive_attachments.php — disabled pending sign-off
Schedule::command('cleanup:archive-profile-images')
    ->dailyAt('22:30')
    ->withoutOverlapping(360)
    ->appendOutputTo(cronLog('cleanup:archive-profile-images'))
    ->runInBackground();

// Clean up old sessions.
// V1: cron/purge_sessions.php
Schedule::command('cleanup:sessions')
    ->dailyAt('03:00')
    ->withoutOverlapping(360)
    ->appendOutputTo(cronLog('cleanup:sessions'))
    ->runInBackground();

// Compress rotated batch log files and prune those older than the retention
// window (default 7 days). The Monolog 'daily' channel rotates app logs but
// does not compress them, and supervisor's scheduler/worker/spooler logs are
// not Monolog-managed at all - this keeps storage/logs bounded.
Schedule::command('logs:rotate')
    ->dailyAt('00:30')
    ->withoutOverlapping(360)
    ->appendOutputTo(cronLog('logs:rotate'))
    ->runInBackground();

// Remove spam members from groups and clean up their content.
// V1: cron/check_spammers.php (every 5 minutes)
Schedule::command('users:remove-spammers')
    ->everyFiveMinutes()
    ->withoutOverlapping(15)
    ->appendOutputTo(cronLog('users:remove-spammers'))
    ->runInBackground();

// Process bounced emails — mark as invalid.
// V1: cron/bounce.php + bounce_users.php
// Turn digest opens/clicks into per-member 'seen' markers so the digest and browse
// feed stop re-showing posts a member has already had a chance to see.
Schedule::command('mail:digest:mark-seen')
    ->hourly()
    ->withoutOverlapping(30)
    ->appendOutputTo(cronLog('mail:digest:mark-seen'));

// Apply the email tracking journal (image loads and pixel opens, appended by the Go delivery
// handlers instead of locking each email's tracking row on every hit) to email_tracking and
// email_tracking_images, then mark the posts of the digests it shows were opened as seen.
// 01:35 UTC: inside the 21:00-05:00 trough, after the 01:00 job and well clear of the 03:00 spatial
// rebuild cluster and the 03:50-04:35 backup drain window. A day of events is ~2.2M rows,
// folded in 5,000-row transactions; runInBackground so it cannot hold up the minute scheduler.
Schedule::command('mail:tracking:fold')
    ->dailyAt('01:35')
    ->withoutOverlapping(180)
    ->appendOutputTo(cronLog('mail:tracking:fold'))
    ->runInBackground();

Schedule::command('mail:bounced')
    ->hourly()
    ->withoutOverlapping(120)
    ->appendOutputTo(cronLog('mail:bounced'))
    ->runInBackground();

// Charity Partner signup monitor — emails geeks about new entries in the
// charities table (which would otherwise sit Pending, unwatched).
Schedule::command('charity:notify-signups')
    ->hourly()
    ->withoutOverlapping(120)
    ->appendOutputTo(cronLog('charity:notify-signups'))
    ->runInBackground();

// CookieYes watchdog — banner live, GDPR on, every cookie categorised, scan recent;
// starts a scan when the last is a month old. Result in housekeeper_tasks (the ModTools
// housekeeping badge), failures emailed to geeks. Needs a one-off `cookieyes:authorize`
// per environment; until then every run fails and says so.
Schedule::command('cookieyes:check')
    ->weeklyOn(1, '10:30')
    ->when(fn () => config('freegle.cookieyes.enabled', true))
    ->withoutOverlapping(60)
    ->appendOutputTo(cronLog('cookieyes:check'))
    ->runInBackground();

// Google housekeeping: Search Console sitemap/indexing problems and Google Ads (Ad Grants)
// policy and compliance problems. Results in housekeeper_tasks, failures emailed to geeks.
// Until the credentials are set up every run fails and says exactly what is missing.
Schedule::command('google:search-console-check')
    ->weeklyOn(1, '10:40')
    ->when(fn () => config('freegle.google.search_console_enabled', true))
    ->withoutOverlapping(60)
    ->appendOutputTo(cronLog('google:search-console-check'))
    ->runInBackground();

Schedule::command('google:ads-check')
    ->weeklyOn(1, '10:50')
    ->when(fn () => config('freegle.google.ads_enabled', true))
    ->withoutOverlapping(60)
    ->appendOutputTo(cronLog('google:ads-check'))
    ->runInBackground();

// Moderator work notifications — tells mods about pending messages, events, etc.
// Only runs 08:00–21:00; deduplicates against last sent summary.
// V1: cron/mod_notifs.php (hourly)
Schedule::command('mail:mod-notifs')
    ->hourly()
    ->withoutOverlapping(120)
    ->appendOutputTo(cronLog('mail:mod-notifs'))
    ->runInBackground();

// Site-wide / per-group alerts to mods — processes incomplete rows in the
// `alerts` table (broadcasts from the central team, with read receipts and
// escalation). Batches 50 groups per pass via groupprogress, so the 10-min
// cadence lets a Freegle-wide alert work through every group over a few ticks.
// V1: cron/alerts.php (every 10 minutes). Cut over 2026-06-11; V1 disabled
// in the bulk3-internal crontab at the same time to avoid double-sending.
Schedule::command('mail:alerts:send')
    ->everyTenMinutes()
    ->withoutOverlapping(30)
    ->appendOutputTo(cronLog('mail:alerts:send'))
    ->runInBackground();

// Scheduler heartbeat → Sentry Crons. The one failure mode no per-job guard
// can cover is the scheduler itself dying — the host `while true; schedule:run;
// sleep 60` loop exiting, a container recreate, an OOM — which silently stops
// EVERY scheduled job until it restarts (Laravel's scheduler has no catch-up).
// This no-op task checks in to Sentry every 5 minutes; if the loop stops,
// Sentry sees the missed check-in and alerts. Sentry is free for us on the
// open-source plan, so the check-in volume is a non-issue. The check-in is
// deliberately lax to avoid occasional false alarms from the loop's natural
// drift: checkInMargin=15 gives generous grace before a check-in counts as
// missed, and failureIssueThreshold=2 means a single sporadic miss won't raise
// an issue — it takes two consecutive misses — with recoveryThreshold=1
// clearing it on the next good check-in.
// Do NOT add ->sentryMonitor() to windowed (->between()) or ->withoutOverlapping() jobs.
// sentryMonitor() derives its expected check-in cadence from the *raw* cron expression, so
// e.g. everyThirtyMinutes()->between('7:00','12:00') reports '*/30 * * * *' to Sentry — a
// full-day cadence — and Sentry then raises a missed-check-in issue for every tick outside
// the window. withoutOverlapping() skips are likewise invisible to Sentry and look like
// missed check-ins. For those jobs use outcome-based monitoring (monitor:scheduled-outcomes
// + ScheduledOutcomeRegistry), which asserts on the job's side effects regardless of when it
// ran. ->sentryMonitor() is only safe on fixed-cadence, always-running tasks — currently just
// this heartbeat and the outcome monitor itself.
Schedule::call(fn () => null)
    ->everyFiveMinutes()
    ->name('scheduler-heartbeat')
    // sentryMonitor(slug, checkInMargin, maxRuntime, updateMonitorConfig, failureIssueThreshold, recoveryThreshold)
    ->sentryMonitor('scheduler-heartbeat', 15, null, true, 2, 1);

// Email health monitor — alerts if incoming or outgoing email flow drops below
// configurable thresholds during daytime hours.
Schedule::command('monitor:email-health')
    ->everyFifteenMinutes()
    ->withoutOverlapping(30)
    ->appendOutputTo(cronLog('monitor:email-health'))
    ->runInBackground();

// Automated review health: fails when a review has been unavailable for a quarter of an hour,
// or an approve-mode post is past the publish delay with no decision at all. Quiet while both
// automod lists are empty.
Schedule::command('monitor:automod-health')
    ->everyFifteenMinutes()
    ->withoutOverlapping(30)
    ->appendOutputTo(cronLog('monitor:automod-health'))
    ->runInBackground();

// Deprecated-endpoint retirement report: once daily, early, so the team sees it
// with the morning's mail. Only emails when an endpoint is past its x-sunset date.
Schedule::command('monitor:deprecated-endpoints')
    ->dailyAt('06:20')
    ->withoutOverlapping(30)
    ->appendOutputTo(cronLog('monitor:deprecated-endpoints'))
    ->runInBackground();

// UX telemetry: roll yesterday's client events (Loki, 7 days) and regret signals (MySQL) into the
// ux_* tables, so a step can be compared with last month. 02:20 UTC is after the Loki day is
// complete and clear of the backup drain window. It also backfills any of the five days before that
// with no health rows, which is why a missed night is not a hole. A Loki outage exits non-zero.
Schedule::command('ux:rollup-daily')
    ->dailyAt('02:20')
    ->withoutOverlapping(120)
    ->appendOutputTo(cronLog('ux:rollup-daily'))
    ->runInBackground();

// Views per post for the ModTools dashboard's Popular Posts (messages_viewcounts). Early in the
// UTC day because the dashboard counts live from the start of the day this last ran: the earlier
// it runs, the less it counts live. Reads the replica, about a minute of index reads.
Schedule::command('messages:count-views')
    ->dailyAt('01:10')
    ->withoutOverlapping(120)
    ->appendOutputTo(cronLog('messages:count-views'))
    ->runInBackground();

// Digest click-through by post position: roll the last 14 days (clicks keep arriving after a digest
// goes out) into email_digest_positions_daily, which the ModTools SysAdmin chart sums. 05:35 UTC is
// after the backup drain window (03:50 for 45 minutes) and after the morning digests have gone.
Schedule::command('email:digest-positions-rollup')
    ->dailyAt('05:35')
    ->withoutOverlapping(120)
    ->appendOutputTo(cronLog('email:digest-positions-rollup'))
    ->runInBackground();

// Hourly: read every running UX experiment from Loki by arm, move traffic towards the arm that
// is winning, and decide within 24 hours. Off the hour so it never queues behind the rollup.
Schedule::command('ux:experiments-tick')
    ->hourlyAt(17)
    ->withoutOverlapping(50)
    ->appendOutputTo(cronLog('ux:experiments-tick'))
    ->runInBackground();

// Monday morning: the five biggest week-on-week changes in step conversion, friction and regret,
// led by any telemetry that looks broken, mailed to geeks@ with a link to the ModTools UX tab.
Schedule::command('ux:weekly-report')
    ->weeklyOn(1, '07:40')
    ->withoutOverlapping(30)
    ->appendOutputTo(cronLog('ux:weekly-report'))
    ->runInBackground();

// Hourly upkeep of the member surveys: close a prompt that has collected its answers, weigh the
// follow-up picks, and blank member words after 90 days. Off the hour so it never queues behind the
// rollup. It is not in the backup-drain always_run list: a skipped hour only delays closing a full
// prompt, and the API already refuses an answer past the cap.
Schedule::command('ux:prompts-tick')
    ->hourlyAt(23)
    ->withoutOverlapping(50)
    ->appendOutputTo(cronLog('ux:prompts-tick'))
    ->runInBackground();

// Backup apiv2 node serving members: overnight, over the whole previous day, so
// that hours of clients kept on a backup after a daytime failover reach Sentry.
Schedule::command('monitor:api-backup-traffic')
    ->dailyAt('05:40')
    ->withoutOverlapping(30)
    ->appendOutputTo(cronLog('monitor:api-backup-traffic'))
    ->runInBackground();

// Chat participants with no roster row are never emailed, silently. Overnight,
// over chats with a message in the last two days.
Schedule::command('monitor:chat-roster')
    ->dailyAt('05:45')
    ->withoutOverlapping(30)
    ->appendOutputTo(cronLog('monitor:chat-roster'))
    ->runInBackground();

// Outcome-based monitoring — asserts that scheduled tasks actually DID their
// work (rows written, cursor advanced), not just that the scheduler is alive.
// Breaches escalate to Sentry. Runs inline (it's just a few aggregate queries)
// and is itself heartbeated to Sentry Crons, so a stalled monitor — or a dead
// scheduler — is visible even when no individual job has breached yet.
// See docs/scheduled-outcome-monitoring.md.
// Same lax thresholds as the scheduler heartbeat (generous margin + two
// consecutive misses before an issue) so the monitor's own check-in doesn't
// false-alarm on occasional scheduler drift.
Schedule::command('monitor:scheduled-outcomes')
    ->everyTenMinutes()
    ->name('scheduled-outcomes-monitor')
    ->withoutOverlapping(30)
    // sentryMonitor(slug, checkInMargin, maxRuntime, updateMonitorConfig, failureIssueThreshold, recoveryThreshold)
    ->sentryMonitor('scheduled-outcomes-monitor', 20, null, true, 2, 1)
    ->appendOutputTo(cronLog('monitor:scheduled-outcomes'));

// Notification chaseup - send emails for unseen, unmailed site notifications.
// V1: cron/notification_chaseup.php (every 5 minutes)
Schedule::command('mail:notifications:chaseup')
    ->everyFiveMinutes()
    ->withoutOverlapping(15)
    ->appendOutputTo(cronLog('mail:notifications:chaseup'))
    ->runInBackground();

// Daily purge of spam chat messages, empty rooms, orphaned chat images.
// V1: cron/purge_chats.php
Schedule::command('purge:chats')
    ->dailyAt('02:00')
    ->withoutOverlapping(360)
    ->appendOutputTo(cronLog('purge:chats'))
    ->runInBackground();

// Referrals to Support: runs the AI first pass for each referred chat and mails Support. Every
// minute, because the queued task is all there is and a referral should reach Support promptly. A run
// stops taking referrals after ten minutes, but the last one can wait up to 510 seconds for the helper,
// so withoutOverlapping (25 minutes) is longer than the longest run.
Schedule::command('support:first-pass')
    ->everyMinute()
    ->withoutOverlapping(25)
    ->appendOutputTo(cronLog('support:first-pass'))
    ->runInBackground();

// Retention for first pass runs: what a run found is cleared after a year. 02:40 is clear of the
// backup drain window.
Schedule::command('support:purge-runs')
    ->dailyAt('02:40')
    ->withoutOverlapping(60)
    ->appendOutputTo(cronLog('support:purge-runs'))
    ->runInBackground();

// Daily log/bounce/likes purge.
// V1: cron/purge_logs.php
Schedule::command('purge:logs')
    ->dailyAt('03:30')
    ->withoutOverlapping(360)
    ->appendOutputTo(cronLog('purge:logs'))
    ->runInBackground();

// Daily syntactic email validation (last 30 days only).
// V1: cron/email_validate.php
// 05:30, after the data-node maintenance gives the scheduler back (see
// BackupDrainWindowTest::test_no_once_a_day_job_fires_while_data_node_maintenance_holds_the_scheduler).
Schedule::command('emails:validate')
    ->dailyAt('05:30')
    ->withoutOverlapping(360)
    ->appendOutputTo(cronLog('emails:validate'))
    ->runInBackground();

// Hourly group member/mod count refresh.
// V1: cron/membercounts.php
Schedule::command('groups:update-counts')
    ->hourly()
    ->withoutOverlapping(120)
    ->appendOutputTo(cronLog('groups:update-counts'))
    ->runInBackground();

// Hourly chat-room message count refresh + reopen User2Mod chats with mod
// replies that the user closed before seeing.
// V1: cron/chat_latestmessage.php
Schedule::command('chats:update-counts')
    ->hourly()
    ->withoutOverlapping(120)
    ->appendOutputTo(cronLog('chats:update-counts'))
    ->runInBackground();

// Sync recent mod actions into users_modmails and prune old entries.
// V1: cron/users_modmails.php (every 5 minutes)
Schedule::command('users:update-modmails')
    ->everyFiveMinutes()
    ->withoutOverlapping(15)
    ->appendOutputTo(cronLog('users:update-modmails'))
    ->runInBackground();

// Hourly fallback users.lastaccess update from chat / membership activity.
// V1: cron/lastaccess.php
//
// Hourly, this only looks at activity since the last run. Unbounded it joined users
// against the whole history of chat_messages and the 4.96M-row memberships table with
// a predicate no index can help, costing ~4,145 seconds of database time a day to find
// about 37 users.
Schedule::command('users:update-lastaccess')
    ->hourly()
    ->withoutOverlapping(120)
    ->appendOutputTo(cronLog('users:update-lastaccess'))
    ->runInBackground();

// The nightly unbounded pass. Not optional: narrowing the hourly one is only safe
// because this still covers activity written with a timestamp older than the window.
// 03:45 is clear of the purge and stats cluster and of db1's 04:00-04:17 backup.
Schedule::command('users:update-lastaccess --full')
    ->dailyAt('03:45')
    ->withoutOverlapping(120)
    ->appendOutputTo(cronLog('users:update-lastaccess-full'))
    ->runInBackground();

// Update chat reply-expectation tracking and per-user reply-time metrics.
// V1: cron/chat_expected.php (every 5 minutes)
//
// Every five minutes this only looks at chats that have had a new message, or a
// rippling-held reply released, since the last run - a waiting message cannot stop
// waiting otherwise. It used to re-ask about all ~1,925 waiting messages each time and
// rewrite the same answer back, which is where ~550k no-op writes a day came from.
Schedule::command('chats:update-expected')
    ->everyFiveMinutes()
    ->withoutOverlapping(15)
    ->appendOutputTo(cronLog('chats:update-expected'))
    ->runInBackground();

// The nightly backstop: re-check every waiting message, catching anything the two
// triggers above cannot see. 05:35 is clear of the backup drain window and of the hold
// the data-node maintenance puts on the scheduler (BackupDrainWindowTest keeps
// it out of both).
Schedule::command('chats:update-expected --full')
    ->dailyAt('05:35')
    ->withoutOverlapping(60)
    ->appendOutputTo(cronLog('chats:update-expected-full'))
    ->runInBackground();

// Send calendar invites and chat reminders for arranged handover trysts.
// V1: cron/tryst.php (every 1 minute)
Schedule::command('chats:send-tryst-reminders')
    ->everyMinute()
    ->withoutOverlapping(15)
    ->appendOutputTo(cronLog('chats:send-tryst-reminders'))
    ->runInBackground();

// Chase up mods about User2Mod chats with no mod reply older than 6.55 days.
// V1: cron/chat_chaseupmods.php (daily 15:30)
Schedule::command('chats:chaseup-mods')
    ->dailyAt('15:30')
    ->withoutOverlapping(360)
    ->appendOutputTo(cronLog('chats:chaseup-mods'))
    ->runInBackground();

// Email users who are expected to reply in a User2User chat but have not (WAITING FOR REPLY).
// V1: cron/chat_chaseup_expected.php (daily 06:00)
// Capped at 500 a run, oldest first, so a backlog drains over days rather than going out at once.
Schedule::command('chats:chaseup-expected', ['--limit=500'])
    ->dailyAt('06:00')
    ->withoutOverlapping(360)
    ->appendOutputTo(cronLog('chats:chaseup-expected'))
    ->runInBackground();

// Warn innocent users who chatted with spammers; auto-mark spam chat messages.
// V1: cron/chat_spam.php (every 5 minutes)
Schedule::command('chats:process-spam')
    ->everyFiveMinutes()
    ->withoutOverlapping(15)
    ->appendOutputTo(cronLog('chats:process-spam'))
    ->runInBackground();

// Sync data from TrashNothing (ratings, user changes and posts) every ten seconds, so a post
// reaches Freegle seconds after it is posted on TN. /posts/all lists every post TN has,
// including the ones it holds until a Freegle community approves them.
//
// A run takes three to five seconds, mostly its three requests (four once
// FREEGLE_TN_READ_CHAT_FEED reads /chat-messages) that TrashNothingRateLimiter spaces 750ms
// apart, so ten seconds leaves a gap between runs and uses about a fifth of the two requests a
// second TN allows a key. The limiter's state is a file, so the chat parity and coverage checks,
// which read the feed in processes of their own, wait their turn behind tn:sync. The command's own limits are in minutes, not runs
// (TNSyncCommand::FEED_HOLD_*_MINUTES, TnUserProvisioner::LOOKUP_*_MINUTES), so they do not
// change with this. TN can also call the "kick" API for an immediate run, for example after
// sending a chat message.
//
// No withoutOverlapping() here. Under FlockEventMutex the scheduler's overlap lock is held by
// the schedule:run process, which lives for the whole minute when a task repeats, and
// schedule:finish runs in another process and cannot release it: the repeats would all be
// skipped and tn:sync would run once a minute. The command's own lock (PreventsOverlapping, a
// flock held by the tn:sync process) keeps runs one at a time instead: a run that starts while
// another is going exits at once.
Schedule::command('tn:sync')
    ->everyTenSeconds()
    ->runInBackground();

// Check that TN posts which arrived by email were also ingested via the API,
// using the incoming email archive as an independent inventory. See
// plans/tn-api-post-ingestion.md section S.
//
// Hourly, matching the default one-hour window so consecutive runs tile the
// timeline. Runs ~8h behind real time; the archive's 48h retention
// (mail:cleanup-archive) is the hard upper bound on that lag.
//
// Only meaningful once the email path has stopped writing — until then both
// paths stamp messages.tnpostid and "covered" proves nothing, which is why the
// command refuses to run without --force and the schedule is gated the same way.
// FREEGLE_TN_INGEST_POSTS_VIA_API is that switch: on, the API path ingests and
// TnEmailRoutingGate stops the email path routing TN posts.
Schedule::command('tn:verify-email-coverage')
    ->hourly()
    ->withoutOverlapping(120)
    ->when(fn () => (bool) config('freegle.trashnothing.ingest_posts_via_api', false))
    ->appendOutputTo(cronLog('tn:verify-email-coverage'))
    ->runInBackground();

// The same check every ten minutes over the last 70, ingesting what it finds missing. It is
// the second chance for a post the sync skipped as "try later" (TN could not be asked about
// its poster, or rejected the key) and for anything else the feed missed. The posts TN holds
// until a Freegle community approves them are listed by /posts/all, so the sync takes those
// in and a normal run here finds nothing. TN's email still arrives, so this fetches each
// missing post by id and ingests it, closed ones with their outcome. The last five minutes
// are left to the sync. The cap is raised for this run: it allows for the backlog after the
// nightly backup window, which holds this job too.
Schedule::command('tn:verify-email-coverage --recent=70 --auto-ingest --ingest-closed --max=100')
    ->cron('3-53/10 * * * *')
    ->withoutOverlapping(30)
    ->when(fn () => (bool) config('freegle.trashnothing.ingest_posts_via_api', false))
    ->appendOutputTo(cronLog('tn:verify-email-coverage-recent'))
    ->runInBackground();

// Compare TN chat messages the email path wrote with what the API path would write from TN's
// chat-messages feed, over the hour ending an hour ago, so both paths and chats:process-incoming
// have settled. See plans/2026-11-12-tn-api-chat-ingestion.md 5.3. Only during the parallel run:
// once the API path writes, the email path no longer routes TN chat mail and there is nothing to
// compare, and tn:verify-chat-coverage takes over.
Schedule::command('tn:chat-parity-check')
    ->hourlyAt(17)
    ->withoutOverlapping(60)
    ->when(fn () => (bool) config('freegle.trashnothing.read_chat_feed', false)
        && ! (bool) config('freegle.trashnothing.ingest_chat_via_api', false))
    ->appendOutputTo(cronLog('tn:chat-parity-check'))
    ->runInBackground();

// After the chat cutover: every archived TN chat email of a kind the cutover moved must have been
// written from the feed or skipped on purpose. The email path no longer routes it, so a miss is a
// message nobody received, and the run fails. See plans/2026-11-12-tn-api-chat-ingestion.md 5.4.
Schedule::command('tn:verify-chat-coverage')
    ->hourlyAt(23)
    ->withoutOverlapping(60)
    ->when(fn () => (bool) config('freegle.trashnothing.ingest_chat_via_api', false))
    ->appendOutputTo(cronLog('tn:verify-chat-coverage'))
    ->runInBackground();

// Give a recent TN API post's poster the membership ingestion failed to write. Each repair is
// reported to Sentry, since it means a write failed. Only TN API posts are read, so it is gated
// on the same switch as the API path.
Schedule::command('tn:reconcile-memberships')
    ->hourly()
    ->withoutOverlapping(60)
    ->when(fn () => (bool) config('freegle.trashnothing.ingest_posts_via_api', false))
    ->appendOutputTo(cronLog('tn:reconcile-memberships'))
    ->runInBackground();

// =============================================================================
// UNIFIED DIGEST (daily "What's New" + immediate notifications)
// =============================================================================

// Daily digest is still owned by V1 (cron/digest.php -i 24 on
// bulk3-internal). This unified-digest daily run is SAFE to leave enabled
// because it is gated by FREEGLE_DIGEST_DAILY_ALLOWLIST, which defaults to
// empty = send to nobody (see UnifiedDigestService::getDailyAllowlist). To
// pilot the new "What's New" format, set that env var to one or more
// addresses: those users receive the new daily digest IN ADDITION to V1's,
// for a tracked side-by-side comparison. Set it to '*' for the full cutover.
// 07:00 UK local, with morning catch-up. The app runs in UTC, so pin to the
// configured local zone (FREEGLE_TIMEZONE, default Europe/London) and let
// Laravel resolve BST/GMT.
//
// Laravel's scheduler has no catch-up: a plain dailyAt('07:00') has one due
// minute, so if schedule:run isn't ticking at exactly 07:00 (container
// restart, deploy, crash, a long previous tick) the whole day's digest is
// silently skipped. The once-per-London-day guard in UnifiedDigestService
// makes repeat runs safe no-ops, so instead of firing once we tick every
// 30 min across the morning: the first live tick at/after 07:00 sends, the
// guard turns every later tick into a no-op, and withoutOverlapping stops a
// second start while the multi-hour run is still going. A missed 07:00 thus
// self-heals at 07:30/08:00/… instead of being lost for the day.
// Sharded (full cutover, allowlist '*'). A single worker reaches only a fraction of the
// ~78k daily members inside the 5-hour 07:00-12:00 window, so the rest perpetually
// backlog. Partition users across parallel workers by CRC32(users.id) % shards — a HASH,
// not MOD(id): under Galera the auto-increment stride equals the cluster size so raw ids
// skew a MOD-based split (see UnifiedDigestService). Same disjoint-partition model
// immediate mode uses, sharded by user instead of group. Each shard has its own flock via
// lockKeySuffix() (mode+shard keyed), so a still-running multi-hour shard self-bounces the
// next 30-min tick and shards never block each other or the immediate/reach shards.
// Per-shard memory is bounded by DIGEST_LOAD_CAP. Profiling the workers (2026-07-03, 8-core
// box) showed each shard runs at only ~42% of a core — the per-user cost is PHP compute +
// several REMOTE-prod-DB round trips (getPostsForUser/reach-gate/scoring), so a worker spends
// ~58% of its time waiting on the DB, not on any shared local service (it does NOT call the
// routing server; MJML is the in-process mrml engine). That makes it embarrassingly parallel:
// extra shards mostly overlap DB latency for near-free, and the box sits ~60% idle with 4.
// So 8 (matches immediate) to drain the catch-up ~2x faster; safe to raise further while CPU
// idle stays high. (The earlier load-40 "saturation" at 8 was the post-reboot boot storm —
// spatial graph rebuild + immediate backlog — not steady state.)
$dailyShardCount = 8;
foreach (range(0, $dailyShardCount - 1) as $dailyShard) {
    Schedule::command("mail:digest:unified --mode=daily --shard={$dailyShard} --shards={$dailyShardCount}")
        ->timezone(config('freegle.timezone'))
        // everyMinute (not everyThirtyMinutes): a daily sweep of a shard's eligible
        // users takes as long as it takes; when it finishes, the very next tick
        // relaunches it so residual backlog / newly-due users drain within ~60s
        // instead of idling up to 30 minutes. Overlap is prevented by the command's
        // own flock (PreventsOverlapping, keyed per mode+shard) — a tick that fires
        // while the previous sweep is still running just logs "Already running,
        // exiting." (verified live 2026-07-03). The once-per-London-day guard makes
        // every post-send tick a cheap no-op, so this is safe to run continuously.
        ->everyMinute()
        // 07:00–12:00 UK local time (Europe/London, so BST-correct). This is the intended
        // member-facing window — digests arrive in the morning. The daily population (~79k,
        // ~tripled by rippling) can't fully clear in 4h at current throughput, so the run is
        // ordered MOST-OVERDUE-FIRST (see streamDailyOverdueFirst): the window sends as many
        // of the most-lagged recipients as it can each morning and the lag rotates fairly
        // across everyone — no one is permanently starved, and as throughput rises the window
        // reaches further until it completes daily. A 13:00 "still lagging" check
        // (mail:digest:daily-lag-check below) alerts if a large backlog remains after the window.
        ->between('7:00', '12:00')
        ->appendOutputTo(cronLog("mail:digest:unified.daily.shard{$dailyShard}"))
        ->runInBackground();
}

// "Still lagging" alert — one hour after the 07:00-12:00 daily window closes, check whether the
// morning run kept up. Counts daily recipients who did NOT get today's digest. In steady state
// the morning window clears them and this is ~0; a large count means we're under capacity — the
// signal to add throughput/hardware. Logged at error level so it reaches Sentry; fires daily
// until capacity catches up, which is the intended KPI, not noise.
//
// This used to count only people whose last digest was within seven days, to leave out the
// permanently-inactive and the never-sent. That also left out anyone who had fallen more than a
// week behind, which is the group the alert most needs to report: measured on production
// 2026-08-17, 2,003 members who are still using the site, are not bouncing, and still have a
// community set to a daily digest had not had one for over a week, and 384 of them had not had
// one for over a month. None of them appeared in this number. The claim that the lag rotates
// fairly and nobody is permanently starved was not true, and this was the reason nobody could
// see that.
//
// So the seven-day window is gone, and dormancy is excluded by asking whether the member has
// used the site rather than by how long ago we last managed to mail them. Never-sent recipients
// still have no row here, so they are still out of scope. Neither are TrashNothing accounts,
// bouncing addresses or members with no community on a daily digest any more: the digest never
// mails them, so counting them made a backlog nothing could clear (DailyDigestLagService).
//
// The same slot also asks whether the mail we sent actually arrived, per receiving domain. That
// is not the same question and the lag figures cannot answer it. On 2026-08-16 every Yahoo-run
// domain - yahoo.co.uk, yahoo.com, aol.com, sky.com, ymail.com, rocketmail.com - went from a
// steady 16-36% open rate to zero and stayed there, following a send five times the normal daily
// volume on 14 August. That is roughly 35,000 emails a day going nowhere. Nothing alerted,
// because from our side every one of them was handed to the smarthost and accepted. Run against
// production on 18 August the check below flags those six domains and nothing else. See
// DeliveryHealthService.
Schedule::call(function () {
    // Only members the digest would mail are counted; see DailyDigestLagService. over_a_week is
    // the part more than a week old: if it rises, the backlog is settling on the same people
    // rather than rotating.
    ['lagging' => $lagging, 'over_a_week' => $overAWeek] = app(\App\Services\Mail\DailyDigestLagService::class)->measure();

    $threshold = (int) env('FREEGLE_DIGEST_DAILY_LAG_ALERT_THRESHOLD', 5000);
    if ($lagging > $threshold) {
        \Illuminate\Support\Facades\Log::error('Daily digest still lagging after the 07:00-12:00 window', [
            'lagging_active_recipients' => $lagging,
            'of_which_over_a_week_behind' => $overAWeek,
            'threshold' => $threshold,
            'checked_at' => 'London 13:00',
        ]);
    } else {
        \Illuminate\Support\Facades\Log::info('Daily digest kept up with the morning window', [
            'lagging_active_recipients' => $lagging,
            'of_which_over_a_week_behind' => $overAWeek,
        ]);
    }

    // Whether the mail we did send actually arrived is a separate question, and the figures
    // above cannot answer it: they say we sent, not that anybody received. A provider that
    // starts binning our mail leaves the lag looking perfectly healthy. Reported as its own
    // log line rather than folded into the one above, so the two problems stay two Sentry
    // issues - "we are short of capacity" and "a provider has stopped taking our mail" have
    // nothing to do with each other and want different people.
    $collapsed = app(\App\Services\Mail\DeliveryHealthService::class)->collapsedDomains();

    if ($collapsed) {
        \Illuminate\Support\Facades\Log::error('Email delivery has collapsed at one or more domains', [
            'domains' => $collapsed,
            'affected_recipients' => array_sum(array_column($collapsed, 'recent_sent')),
            'checked_at' => 'London 13:00',
        ]);
    } else {
        \Illuminate\Support\Facades\Log::info('Email delivery looks normal across domains');
    }

    // Carryover health, measured right after the window that writes it.
    //
    // users_digests.carryover holds the posts a member's last digest could not fit under
    // DIGEST_POST_CAP; the next run offers them again, below that run's new posts. Every id
    // on it is also a DIGEST_LOAD_CAP slot a new post does not get, so the list is bounded
    // three ways (age, already-seen, size) in UnifiedDigestService::carryoverFrom(). Those
    // bounds are the thing this line exists to check: if the mean or the max climbs run over
    // run, they are not holding and members are being fed their backlog instead of today's
    // posts. A steady mean well under the cap is what healthy looks like. No threshold and
    // no alert - there is no measured normal to compare against yet, and inventing one from
    // a single day's figure would be worse than reading the trend.
    $carryover = \Illuminate\Support\Facades\DB::table('users_digests')
        ->where('mode', 'daily')
        ->whereNotNull('carryover')
        ->selectRaw('COUNT(*) AS members, ROUND(AVG(JSON_LENGTH(carryover)), 1) AS mean_len, MAX(JSON_LENGTH(carryover)) AS max_len')
        ->first();

    \Illuminate\Support\Facades\Log::info('Daily digest carryover', [
        'members_carrying' => (int) ($carryover->members ?? 0),
        'mean_posts_carried' => (float) ($carryover->mean_len ?? 0),
        'max_posts_carried' => (int) ($carryover->max_len ?? 0),
        'cap' => \App\Mail\Digest\DigestStyle::DIGEST_POST_CAP,
        'max_age_days' => \App\Services\UnifiedDigestService::CARRYOVER_MAX_AGE_DAYS,
    ]);
})
    ->name('mail:digest:daily-lag-check')
    ->timezone(config('freegle.timezone'))
    ->dailyAt('13:00')
    ->withoutOverlapping(60);

// Daily new-posts push notification (push:daily-posts).
//
// Trails the daily email digest (07:00) by 30 minutes so users who open
// the email aren't also hit by a push in the same moment. The
// once-per-London-day guard inside the command turns every later tick into
// a no-op, so this is safe to leave scheduled even before the allowlist is
// configured — it exits immediately when FREEGLE_POSTS_PUSH_ALLOWLIST is ''.
//
// Sharded 4-way, partitioned by CRC32(users.id) as the daily digest is. As one
// process it took about four hours for ~18,800 members and finished half an
// hour inside the window; on 2026-10-15 it ran a fifth slower and the last 812
// pushes went after 12:00. Four shards rather than the digest's eight because
// they share the read node with it, and four already brings the run to about
// an hour.
$pushShardCount = 4;
foreach (range(0, $pushShardCount - 1) as $pushShard) {
    Schedule::command("push:daily-posts --shard={$pushShard} --shards={$pushShardCount}")
        ->timezone(config('freegle.timezone'))
        ->everyThirtyMinutes()
        ->between('7:30', '12:00')
        ->withoutOverlapping(60)
        ->appendOutputTo(cronLog("push:daily-posts.shard{$pushShard}"))
        ->runInBackground();
}

// Immediate mode - V1-parity per-group iteration, sharded 8-way.
//
// A single worker manages ~250 emails/min; arrival rate × avg
// immediate-frequency members per group is ~308/min, so one worker
// falls ~60/min behind permanently. 8 shards (groups partitioned by
// MOD(groupid, 8)) give substantial headroom with no group ever
// touched by more than one worker — disjoint partitions mean no
// advisory locking needed between shards. Each shard has its own
// flock file via the lockKeySuffix() hook on the command.
//
// Container has 6 cores; 8 shards slightly oversubscribes but each
// shard spends significant time in SMTP I/O so the extra concurrency
// still buys throughput. Raise further if backlog persists; lower if
// CPU saturates.
//
// Walks V1's groups_digests cursor and defers messages whose AI-
// generated attachment hasn't arrived yet (up to
// ATTACHMENT_WAIT_DEADLINE_MINUTES, then falls back to the type-
// specific placeholder).
//
// (Daily mode is scheduled above, gated by FREEGLE_DIGEST_DAILY_ALLOWLIST;
// V1's bulk3 `digest.php -i 24` cron still owns daily for everyone else.)
$immediateShardCount = 8;
foreach (range(0, $immediateShardCount - 1) as $shardIndex) {
    // --max-iterations=60 keeps the worker iterating internally for up to
    // ~one minute so we don't sit idle between cron ticks (a single pass
    // takes ~25s and the cron is every-minute, which left ~35s of dead
    // time per cycle — observed as procs=0 in mid-tick samples). The
    // flock self-bounces overlap so we can't double-up if a tick fires
    // before the previous one's loop has exited.
    Schedule::command("mail:digest:unified --mode=immediate --shard={$shardIndex} --shards={$immediateShardCount} --max-iterations=60")
        ->everyMinute()
        ->appendOutputTo(cronLog("mail:digest:unified.shard{$shardIndex}"))
        ->runInBackground();
}

// Reach mail - rippling reach notifications, decoupled from ExpandService's serial Phase-2
// loop (which no longer mails inline; see ExpandService::initialiseNew). Mails members newly
// inside a rippling post's reach, sharded by MOD(msgid, N) exactly as immediate mode shards by
// MOD(groupid, N) - disjoint partitions, per-shard flock (lockKeySuffix), no locking between
// shards. Scheduled unconditionally like ripple:release-replies above: sendReachDigests' window
// query self-idles when no reach rows changed recently, so it costs nothing while rippling is
// dark AND it covers both the global cron and the scoped group experiment (the old inline mail
// ran in both paths). Each invocation drains the whole window in one pass, so no --max-iterations.
$reachMailShardCount = 4;
foreach (range(0, $reachMailShardCount - 1) as $reachShard) {
    Schedule::command("mail:digest:unified --mode=reach --shard={$reachShard} --shards={$reachMailShardCount}")
        ->everyMinute()
        ->appendOutputTo(cronLog("mail:digest:unified.reach.shard{$reachShard}"))
        ->runInBackground();
}

// The daily backstop for reach mail's member queue: re-queue anyone whose join or postcode
// change since yesterday was not followed by reach mail, so a hook that is missed or wrong
// costs a day rather than the mail. Two indexed queries over the last day; the reach pass's
// drain does the containment work.
//
// It re-queues about 1,650 members a day, and the reach shards then spend 30 to 36 minutes
// mailing them (about 3,000 CPU-seconds on the batch host and a burst on db2). At 05:23 UTC that
// ran into the start of the 07:00 London daily digest in summer. 04:36 is the first minute after
// the backup drain ends (a once-a-day job inside it is skipped), in the overnight trough, and
// leaves the pass finished about 45 minutes before the digest. ReachCatchUpScheduleTest holds
// both bounds.
Schedule::command('ripple:reconcile-reach-members')
    ->dailyAt('04:36')
    ->withoutOverlapping(360)
    ->appendOutputTo(cronLog('ripple:reconcile-reach-members'))
    ->runInBackground();

// Donation-related commands. V1 equivalents on bulk3 disabled 2026-05-12.
Schedule::command('mail:donations:thank')
    ->dailyAt('09:00')
    ->withoutOverlapping(360)
    ->appendOutputTo(cronLog('mail:donations:thank'))
    ->runInBackground();

Schedule::command('mail:donations:ask')
    ->dailyAt('17:00')
    ->withoutOverlapping(360)
    ->appendOutputTo(cronLog('mail:donations:ask'))
    ->runInBackground();

// Hourly donation status email to fundraising — running total of today's
// donations as a simple table. V1 (cron/donations_email.php) ran hourly
// 06:00-22:00 so the team gets intraday visibility; matching that here.
// This is the *status* mail — it tells the team what's landed in the bank.
// The complementary mail:donations:thank-prep below is a separate concern
// (composing thank-you replies); they intentionally share neither content
// nor recipient list.
Schedule::command('mail:donations:summary')
    ->hourly()
    ->between('06:00', '22:00')
    ->withoutOverlapping(120)
    ->appendOutputTo(cronLog('mail:donations:summary'))
    ->runInBackground();

// Daily thank-prep digest — card-per-donation context for whoever composes
// thank-you replies. Dedup is a config-table high-water-mark
// (donation_thank_prep_last_id): each run shows only donations with id above
// the stored mark, then advances the mark — so every donation appears in
// exactly one digest and is never re-notified (it does NOT filter on the
// users_donations.thanked column). Runs once a day in the evening, after the
// last status mail; recipient is freegle.mail.thanks_addr.
Schedule::command('mail:donations:thank-prep')
    ->dailyAt('20:30')
    ->withoutOverlapping(360)
    ->appendOutputTo(cronLog('mail:donations:thank-prep'))
    ->runInBackground();

// Reconcile donation userids: backfill donations never linked to an account and
// re-point donations stranded on a since-deleted account (the donate/leave/rejoin
// gap) onto the live account that now owns the payer email. The IPN handlers match
// new donations at receipt, but new strandings appear whenever an account holding
// donations is deleted without its donations being reassigned, so this runs as a
// weekly safety net. Donations already on a live account (duplicate-account case)
// are left for a human merge. Weekly, off-peak.
Schedule::command('donations:correct-userids')
    ->weeklyOn(2, '02:20')
    ->withoutOverlapping(360)
    ->appendOutputTo(cronLog('donations:correct-userids'))
    ->runInBackground();

// "Don't ask me to donate" lasts a year: date old opt-outs, switch off lapsed ones.
Schedule::command('donations:lapse-optouts')
    ->dailyAt('03:15')
    ->withoutOverlapping(60)
    ->appendOutputTo(cronLog('donations:lapse-optouts'))
    ->runInBackground();

// User management: Yahoo Groups removal, inactive-user forget, GDPR grace-period
// forget, and hard delete of fully forgotten users with no messages left.
// V1: cron/users_retention.php (User::userRetention + User::processForgets).
//
// No --limit: the phases run serially within a single invocation (guarded by
// withoutOverlapping), so the whole backlog is worked through steadily rather
// than in parallel. The service-level caps (50k forgets, 100k hard deletes)
// remain as a backstop.
Schedule::command('users:cleanup')
    ->dailyAt('06:00')
    ->withoutOverlapping(360)
    ->appendOutputTo(cronLog('users:cleanup'))
    ->runInBackground();

// Matched-posts email: for each recently-arrived Offer/Wanted, email the owner
// (and the owners of posts it matches) the opposite-type posts near them via
// apiv2's vector store. Resurrects V1 cron/relevant.php ("Any of these take your
// fancy?") with vector matching. Every 10 min so matches surface promptly; the
// per-(msgid,userid) ledger + per-user cooldown stop repeat mailing.
Schedule::command('matches:notify')
    ->everyTenMinutes()
    ->withoutOverlapping(20)
    ->appendOutputTo(cronLog('matches:notify'))
    ->runInBackground();

// Remind members of open posts they marked "I'm interested" in a day ago and have not replied to: one email
// per member, each mark named once. Hourly is plenty (the reminder is a day late by design); it is not a
// fixed-time job, so BackupDrain only delays it.
Schedule::command('messages:interested-chaseup')
    ->hourlyAt(37)
    ->withoutOverlapping(60)
    ->appendOutputTo(cronLog('messages:interested-chaseup'))
    ->runInBackground();

// New posts from people a member has chatted with. Hourly so a post is still fresh; each member is reached at
// most once a day.
Schedule::command('messages:familiar-posts')
    ->hourlyAt(43)
    ->withoutOverlapping(60)
    ->appendOutputTo(cronLog('messages:familiar-posts'))
    ->runInBackground();

// Email spool processing - runs continuously in daemon mode via supervisor.
// See docker/supervisor.conf for the mail-spooler program.

// Background task queue - processes tasks queued by Go API server.
// Runs continuously with internal looping. Handles push notifications and emails.
Schedule::command('queue:background-tasks --max-iterations=60 --spool')
    ->everyMinute()
    ->appendOutputTo(cronLog('queue:background-tasks'))
    ->runInBackground();

// Royal Mail address data (PAF) requested from the PAF update on SysAdmin Housekeeping. Usually finds
// nothing to do. When there is a request it runs for hours, holding its own lock, and a run
// stopped part way carries on the next minute. docs/ops/runbooks/paf-address-data.md.
Schedule::command('paf:import-run')
    ->everyMinute()
    ->appendOutputTo(cronLog('paf:import-run'))
    ->runInBackground();

// Which PAF release is at the top of AFD's site, for the PAF update on SysAdmin Housekeeping to show. One SFTP
// directory listing an hour. docs/ops/runbooks/paf-address-data.md.
Schedule::command('paf:check-latest')
    ->hourlyAt(23)
    ->appendOutputTo(cronLog('paf:check-latest'))
    ->runInBackground();

// Deferral-aware mail suppression.
//
// Our relay 250-accepts mail and only afterwards finds out that the receiving
// provider will not take it, so nothing in the sending path can see a
// deferral. This reads the relay's own queue, suppresses generation for
// providers that have stopped accepting us, releases when they recover, and
// alerts on the way in. Gated on config so it is not even scheduled where the
// relay is unreachable (dev, CI), matching how ripple/firstreply are gated.
//
// Fifteen minutes is chosen against the incident it exists for: the queue was
// growing by about 1,300 an hour, so this bounds what we can generate into a
// blocked provider at roughly 300 messages. Deliberately no ->sentryMonitor():
// it uses withoutOverlapping(), and Sentry derives its expected cadence from
// the raw cron expression, so a blocked run would page as a missed check-in.
if (config('freegle.mail.deferrals.enabled')) {
    Schedule::command('mail:deferrals:scan')
        ->everyFifteenMinutes()
        ->withoutOverlapping(30)
        ->appendOutputTo(cronLog('mail:deferrals:scan'))
        ->runInBackground();
}

// Read the relay's maillog into logs_emails, so we can tell a member whether
// we actually sent them something. Replaces V1's eximlogs.php, which ran from
// root's crontab on the relay itself. Same ten-minute cadence, because that is
// what the offset and the slice cap were sized against - about 5MB a run.
//
// Gated on config so it is not scheduled where the relay is unreachable (dev,
// CI). No ->sentryMonitor() for the same reason as the deferral scan: it uses
// withoutOverlapping(), and a skipped run would page as a missed check-in.
if (config('freegle.mail.relay_logs.enabled') && config('freegle.mail.relay_logs.host') !== '') {
    Schedule::command('mail:relay-logs:ingest')
        ->everyTenMinutes()
        ->withoutOverlapping(20)
        ->appendOutputTo(cronLog('mail:relay-logs:ingest'))
        ->runInBackground();
}

// Clean up old sent emails - run daily.
Schedule::command('mail:spool:process --cleanup --cleanup-days=7')
    ->dailyAt('04:40')
    ->withoutOverlapping(360)
    ->appendOutputTo(cronLog('mail:spool:process'))
    ->runInBackground();

// Clean up incoming email archives older than 48 hours.
Schedule::command('mail:cleanup-archive')
    ->hourly()
    ->withoutOverlapping(120)
    ->appendOutputTo(cronLog('mail:cleanup-archive'))
    ->runInBackground();

// Send birthday emails to members of groups founded on today's date.
// V1: cron/birthday.php (daily 12:00)
Schedule::command('birthday:send-emails')
    ->dailyAt('12:00')
    ->withoutOverlapping(360)
    ->appendOutputTo(cronLog('birthday:send-emails'))
    ->runInBackground();

// Check for inactive mods and notify group owners / mentors.
// V1: cron/mod_active.php (Monday 15:00)
Schedule::command('groups:check-mod-welfare')
    ->weeklyOn(1, '15:00')
    ->withoutOverlapping(360)
    ->appendOutputTo(cronLog('groups:check-mod-welfare'))
    ->runInBackground();

// Send a copy of each group's welcome mail to mods once a year for review.
// V1: cron/group_welcomereview.php (daily 15:00; service dedupes by
// groups.welcomereview timestamp so each group only fires on its anniversary).
// V1 had a second identical crontab entry at 01:00 — likely accidental
// duplicate; not preserved here since the service is idempotent across runs
// on the same day.
Schedule::command('groups:welcome-review')
    ->dailyAt('15:00')
    ->withoutOverlapping(360)
    ->appendOutputTo(cronLog('groups:welcome-review'))
    ->runInBackground();

// Calculate and send the monthly LoveJunk/TrashNothing invoice split to TN.
// V1: cron/lovejunk_tn_invoice.php (1st of month at 15:00)
Schedule::command('lovejunk:send-tn-invoice')
    ->monthlyOn(1, '15:00')
    ->withoutOverlapping(360)
    ->appendOutputTo(cronLog('lovejunk:send-tn-invoice'))
    ->runInBackground();

// Engagement emails to at-risk and inactive users.
// V1: cron/engage.php (daily 16:00). Slow by design — pulls every user with
// engagement='Inactive' and runs per-user eligibility queries.
Schedule::command('mail:engage')
    ->dailyAt('16:00')
    ->withoutOverlapping(360)
    ->appendOutputTo(cronLog('mail:engage'))
    ->runInBackground();

// First-week onboarding tip sequence for new members: one short tip a day for
// the first five days, after the welcome mail. Dark by default: inert unless
// FREEGLE_REENGAGE_ALLOWLIST is set AND "Reengage" is in
// FREEGLE_MAIL_ENABLED_TYPES. Runs daily so members get the next due tip as they
// cross each day threshold; one-a-day spacing is enforced in the service, and
// TrashNothing/LoveJunk accounts are excluded there.
Schedule::command('mail:reengage')
    ->dailyAt('15:30')
    ->withoutOverlapping(60)
    ->appendOutputTo(cronLog('mail:reengage'))
    ->runInBackground();

// Record whether a tip drove a real action (login/reply/post within the window)
// for onboarding sends, so per-tip/arm/segment effectiveness and control-arm
// lift can be graphed in the sysadmin dashboard. Runs after the day's sends.
// Moved off 16:30, which stacked it onto the tail of the day's engagement sends at the
// busiest hour on the read node, for no reason: it sends nothing and only records
// whether a tip drove an action. Each check queries the full outcome window anchored at
// the send, so it is complete whenever it runs - an eleven-hour shift can delay a row's
// first check but cannot lose an outcome, and the row is re-checked daily for 74 days.
// 02:50 rather than 02:45 leaves the AI image recount that slot to itself.
Schedule::command('mail:reengage-outcomes')
    ->dailyAt('02:50')
    ->withoutOverlapping(60)
    ->appendOutputTo(cronLog('mail:reengage-outcomes'))
    ->runInBackground();

// Ask eligible users with outcomes/offers to share their Freegle story.
// V1: cron/stories.php (weekly Saturday 11:00)
Schedule::command('stories:ask')
    ->weeklyOn(6, '11:00')
    ->withoutOverlapping(360)
    ->appendOutputTo(cronLog('stories:ask'))
    ->runInBackground();

// =============================================================================
// ADMIN EMAILS
// =============================================================================

// Copy suggested admins to per-group copies and clean up old pending admins.
// Creates per-group copies (pending=1) for moderator approval,
// then marks the suggested admin as complete.
Schedule::command('mail:admin:copy')
    ->everyMinute()
    ->withoutOverlapping(15)
    ->appendOutputTo(cronLog('mail:admin:copy'))
    ->runInBackground();

// Send approved admin emails to group members.
// Only processes admins that are approved (pending=0) and not yet complete.
Schedule::command('mail:admin:send --spool')
    ->everyMinute()
    ->withoutOverlapping(15)
    ->appendOutputTo(cronLog('mail:admin:send'))
    ->runInBackground();

// Chase moderators about pending suggested admins.
// Sends reminder emails after 48h, once per day, up to 7 days.
Schedule::command('mail:admin:chase')
    ->hourly()
    ->withoutOverlapping(120)
    ->appendOutputTo(cronLog('mail:admin:chase'))
    ->runInBackground();


// =============================================================================
// NOT YET ENABLED — enable individually after testing
// =============================================================================

// Process pending chat messages (processingrequired=1): spam check, roster update, reopen closed chats.
// V1: cron/chat_process.php (continuous daemon, restarted by cron every 2 minutes)
// IncomingMailService creates messages with processingrequired=1; this makes them visible to notifications.
Schedule::command('chats:process-incoming')
    ->everyMinute()
    ->withoutOverlapping(15)
    ->appendOutputTo(cronLog('chats:process-incoming'))
    ->runInBackground();

// Process pending membership history entries: send per-group welcome emails, flag reviewed members.
// V1: cron/memberships_processing.php (every 1 minute)
// Go API creates memberships_history with processingrequired=1; this sends welcome emails + review flags.
Schedule::command('memberships:process')
    ->everyMinute()
    ->withoutOverlapping(15)
    ->appendOutputTo(cronLog('memberships:process'))
    ->runInBackground();

// Process pending GDPR data export requests and purge old completed data.
// V1: cron/exports.php (every 1 minute)
Schedule::command('users:process-exports')
    ->everyMinute()
    ->withoutOverlapping(15)
    ->appendOutputTo(cronLog('users:process-exports'))
    ->runInBackground();

// Update user engagement classifications based on activity.
// V1: cron/engage_update.php (daily at 03:00)
Schedule::command('users:update-engagement')
    ->dailyAt('03:00')
    ->withoutOverlapping(360)
    ->appendOutputTo(cronLog('users:update-engagement'))
    ->runInBackground();

// Refresh users_approxlocs, the blurred point cloud of active members. It is the driving table
// of the rippling reach query, so while it is not being written new members are invisible to
// reach - which is what happened between V1's removal and this port (34% of active members were
// missing by 2026-08-10).
// V1: cron/nearby.php -> Nearby::updateLocations() (daily)
Schedule::command('users:update-approx-locs')
    ->dailyAt('04:45')
    ->withoutOverlapping(360)
    ->appendOutputTo(cronLog('users:update-approx-locs'))
    ->runInBackground();

// Score microvolunteering actions and promote accurate users to Moderate trust.
// V1: cron/microactions_score.php (daily at 23:00)
// Note: Laravel uses correct SUM() aggregation in promote() — V1 had a longstanding aggregation
// bug (bare score_positive/_negative under GROUP BY userid) that masked promotions. First Laravel
// run after migration may bulk-promote backlog (catch-up).
Schedule::command('microvolunteering:score')
    ->dailyAt('23:00')
    ->withoutOverlapping(360)
    ->appendOutputTo(cronLog('microvolunteering:score'))
    ->runInBackground();

// Notify Moderate+ members of pending messages awaiting microvolunteering review,
// and Basic members of approved messages eligible for rating/thanks.
// V1: cron/microvolunteering.php (every 5 minutes).
Schedule::command('microvolunteering:notify')
    ->everyFiveMinutes()
    ->withoutOverlapping(15)
    ->appendOutputTo(cronLog('microvolunteering:notify'))
    ->runInBackground();

// Exhort recently-active established users with an on-site notification nudge
// (default: "Tell us your Freegle story!"). V1 ran it every minute over a 5-minute window, which
// scans all of users each time (about 1.7 s on db2, no index serves lastaccess). Every five
// minutes over a 6-minute window sees the same users, a few minutes later, with the 90-day
// per-user cooldown absorbing the one minute of overlap.
// V1: cron/user_exhort.php (every minute).
Schedule::command('notifications:exhort')
    ->everyFiveMinutes()
    ->withoutOverlapping(15)
    ->appendOutputTo(cronLog('notifications:exhort'))
    ->runInBackground();

// Refresh UK postcodes (add new, update moved lat/lng) from the ONS Postcode Directory.
// Finds and downloads the newest quarterly release itself. V1: cron/doogal (daily at 03:00).
Schedule::command('locations:update-postcodes')
    ->dailyAt('03:00')
    ->withoutOverlapping(360)
    ->appendOutputTo(cronLog('locations:update-postcodes'))
    ->runInBackground();

// Fallback downloader for PayPal donations the IPN missed (last 30 days).
// V1: cron/paypal_download.php (every 4 hours at :30). Skips if PayPal creds unset.
Schedule::command('donations:paypal-download')
    ->cron('30 */4 * * *')
    ->withoutOverlapping(240)
    ->appendOutputTo(cronLog('donations:paypal-download'))
    ->runInBackground();

// Report Freegle groups not represented by an active mod on Discourse + mods not
// signed up. V1: cron/discourse_not_signed_up.php (daily at 03:23). Skips if key unset.
Schedule::command('discourse:not-signed-up')
    ->dailyAt('03:23')
    ->withoutOverlapping(360)
    ->appendOutputTo(cronLog('discourse:not-signed-up'))
    ->runInBackground();

// Update cached location names in user settings when the canonical name has changed.
// V1: cron/users_remap.php (daily at 05:00). 05:55 here, after the hold the data-node
// maintenance puts on the scheduler (BackupDrainWindowTest).
Schedule::command('users:remap-locations')
    ->dailyAt('05:55')
    ->withoutOverlapping(360)
    ->appendOutputTo(cronLog('users:remap-locations'))
    ->runInBackground();

// V1: cron/tn_names.php — fix display names for TN users whose email encodes their name.
Schedule::command('users:fix-tn-names')
    ->dailyAt('06:30')
    ->withoutOverlapping(360)
    ->appendOutputTo(cronLog('users:fix-tn-names'))
    ->runInBackground();

// Update message subjects when associated location names have changed.
// V1: cron/messages_remap.php (every 5 minutes)
Schedule::command('messages:remap-subjects')
    ->everyFiveMinutes()
    ->withoutOverlapping(15)
    ->appendOutputTo(cronLog('messages:remap-subjects'))
    ->runInBackground();

// Record giver/taker visualise pairs for offers with photos (distance ≤ 30 km).
// V1: cron/visualise.php (every 5 minutes) — disabled pending sign-off
// Note: V1 called ensureAvatar() as a side effect to refresh TN user avatars; omitted here
//       since it involved external HTTP calls and is unrelated to the visualise insert.
Schedule::command('messages:update-visualise')
    ->everyFiveMinutes()
    ->withoutOverlapping(15)
    ->appendOutputTo(cronLog('messages:update-visualise'))
    ->runInBackground();

// Update messages_spatial with recent messages, outcomes, and remove stale entries.
// V1: cron/message_spatial.php (every 5 minutes)
// Note: V1 also pushed freebie-alert jobs to Pheanstalk — that mechanism is retired in the new stack.
Schedule::command('messages:update-spatial-index')
    ->everyFiveMinutes()
    ->withoutOverlapping(15)
    ->appendOutputTo(cronLog('messages:update-spatial-index'))
    ->runInBackground();

// Update common email domains table (domains used by > 1000 users).
// V1: cron/domains_common.php (weekly, Friday 07:00)
Schedule::command('domains:update-common')
    ->weeklyOn(5, '07:00')
    ->withoutOverlapping(360)
    ->appendOutputTo(cronLog('domains:update-common'))
    ->runInBackground();

// Generate AI illustrations for messages with no photos.
// V1: cron/messages_illustrations.php (every 1 minute) — V1 cron already disabled on bulk3.
Schedule::command('messages:generate-illustrations')
    ->everyMinute()
    ->withoutOverlapping(15)
    ->appendOutputTo(cronLog('messages:generate-illustrations'))
    ->runInBackground();

// Generate AI illustrations for canonical job categories (pre-caching).
// V1: cron/jobs_illustrations.php (every 30 minutes) — V1 cron already disabled on bulk3.
Schedule::command('jobs:generate-illustrations')
    ->everyThirtyMinutes()
    ->withoutOverlapping(60)
    ->appendOutputTo(cronLog('jobs:generate-illustrations'))
    ->runInBackground();

// Rebuilds the SysAdmin Cron Jobs tab's list from this schedule (also run at container start).
// Hourly, so a ->when() condition switched on or off shows within the hour.
Schedule::command('cron:publish-tab')
    ->hourlyAt(7)
    ->withoutOverlapping(30)
    ->appendOutputTo(cronLog('cron:publish-tab'));

// Fetch app versions from iOS App Store and Google Play - runs every 6 hours.
// V1: cron/get_app_release_versions.php
Schedule::command('data:fetch-app-versions')
    ->everySixHours()
    ->withoutOverlapping(240)
    ->appendOutputTo(cronLog('data:fetch-app-versions'))
    ->runInBackground();

// Fails when an app has had no public store release for more than 14 days, which turns the
// SysAdmin Cron Jobs tab red. Every CI job looked green while the weekly promotion stalled
// for four weeks from 4 November 2026 (emulator tests failing, an App Store version Apple
// would not accept), and nobody noticed until members on old builds hit a real problem.
Schedule::command('data:check-app-releases')
    ->hourly()
    ->withoutOverlapping(30)
    ->appendOutputTo(cronLog('data:check-app-releases'));

// Sync WhatJobs job listings from XML feeds into the jobs table.
// V1: cron/whatjobs.php (hourly 08:00-22:00). With the Photon geocoder now
// wired up, a cold-cache run hits Photon for ~60k unique (city,state,country)
// tuples and can take hours; even warm runs comfortably exceed an hour. Run
// every 3 hours instead of hourly so a long run doesn't queue up overlapping
// scheduled invocations (the in-command Cache::lock TTL is matched to this).
Schedule::command('integrations:sync-whatjobs')
    ->cron('0 */3 * * *')
    ->between('08:00', '22:00')
    ->withoutOverlapping(240)
    ->appendOutputTo(cronLog('integrations:sync-whatjobs'))
    ->runInBackground();

// Early-morning sync ahead of the 07:00 UK daily digest. The every-3h UTC
// schedule above starts at 09:00 UTC, so the morning digest would otherwise
// ship jobs last synced ~21:00 the night before (9-10h stale -> closed
// postings -> clicks don't convert to billable). Runs at 04:40 UTC, on the
// same clock as the backup drain window (03:50-04:35 UTC), so it starts just
// after batch work resumes in both BST and GMT: 05:40 or 04:40 London, and
// the run takes about 15 minutes, well before the digest. It used to be pinned
// to 05:00 London, which is 04:00 UTC in summer, inside the window, and the
// drain skipped it. Shares the command mutex with the run above via
// withoutOverlapping.
Schedule::command('integrations:sync-whatjobs')
    ->dailyAt('04:40')
    ->withoutOverlapping(240)
    ->appendOutputTo(cronLog('integrations:sync-whatjobs'))
    ->runInBackground();

// Fails when the newest WhatJobs job is more than 48 hours old, which turns the SysAdmin Cron
// Jobs tab red. The sync's own check only proves the sync ran, and it ran happily on a feed
// WhatJobs had stopped updating (20 October 2026, noticed days later when every job looked old).
Schedule::command('integrations:check-whatjobs-freshness')
    ->hourly()
    ->withoutOverlapping(30)
    ->appendOutputTo(cronLog('integrations:check-whatjobs-freshness'));

// WhatJobs click figures from their partner dashboard, beside our own, with an alert mail on a
// sudden change. WhatJobs update the dashboard at 00:00 UTC; this runs well after that and
// clear of the backup drain window (03:50-04:35 UTC).
Schedule::command('integrations:whatjobs-clicks')
    ->dailyAt('07:10')
    ->withoutOverlapping(60)
    ->appendOutputTo(cronLog('integrations:whatjobs-clicks'));

// The weekly WhatJobs clicks summary with the trend chart. Wednesday, because WhatJobs publish a
// day at midnight and take 48 hours more to finalise it, so the Sunday before is final by then.
Schedule::command('integrations:whatjobs-clicks-weekly')
    ->weeklyOn(3, '07:40')
    ->withoutOverlapping(30)
    ->appendOutputTo(cronLog('integrations:whatjobs-clicks-weekly'));

// Weekly full re-geocode of the jobs feed. Each sync seeds its geocoding from
// the previous run's jobs table, so a tuple that was ever resolved wrongly
// stays wrong forever (measured 2026-08-31: 2,341 jobs pinned on Glasgow
// under a Belfast district name; 7.9% of the table >25km from its own city's
// best match). The in-sync UK-bbox guard rejects out-of-UK poison at write
// time; this clears the in-UK kind by re-resolving every tuple from scratch
// against our own places geocoder (local, ~20ms a lookup). Sunday small
// hours, clear of the 05:00 digest-prep sync; the command's own lock
// serialises any overlap.
Schedule::command('integrations:sync-whatjobs', ['--refresh-geocode'])
    ->timezone(config('freegle.timezone'))
    ->weeklyOn(0, '02:30')
    ->appendOutputTo(cronLog('integrations:sync-whatjobs.refresh'))
    ->runInBackground();

// Sync Freegle offers with LoveJunk - runs every minute.
// V1: cron/lovejunk.php
Schedule::command('integrations:sync-lovejunk')
    ->everyMinute()
    ->withoutOverlapping(15)
    ->appendOutputTo(cronLog('integrations:sync-lovejunk'))
    ->runInBackground();

// Sync upcoming Restart Project repair events into group events.
// V1: cron/restartproject.php (23:00 daily)
Schedule::command('integrations:sync-restartproject')
    ->dailyAt('23:00')
    ->withoutOverlapping(360)
    ->appendOutputTo(cronLog('integrations:sync-restartproject'))
    ->runInBackground();

// Sync upcoming Repair Cafe Wales events into group events.
// V1: cron/repaircafewales.php (23:00 daily)
Schedule::command('integrations:sync-repaircafewales')
    ->dailyAt('23:00')
    ->withoutOverlapping(360)
    ->appendOutputTo(cronLog('integrations:sync-repaircafewales'))
    ->runInBackground();

// Message expiry - process deadline-expired messages and spatial index expiry.
// V1: cron/messages_expired.php (was hourly; daily is sufficient since deadline < CURDATE() only changes daily).
// Fixed: clears messages_outcomes_intended before creating outcome (matches V1 mark()).
// The age pass mirrors V1 Message::processExpiry(): it withdraws a post that has aged past its community's
// threshold, or whose Expired outcome was written on an earlier day.
// An Expired outcome is withdrawn by the first run after the day it was written ends, so with the nightly run
// a member has about a day to use the Extend link.
Schedule::command('messages:process-expired --spatial')
    ->dailyAt('03:00')
    ->withoutOverlapping(360)
    ->appendOutputTo(cronLog('messages:process-expired'))
    ->runInBackground();

// V1: cron/purge_messages.php
// Fixed: messages_history default corrected to 31 days (matches V1 MessageCollection::RECENTPOSTS).
Schedule::command('purge:messages')
    ->dailyAt('02:30')
    ->withoutOverlapping(360)
    ->appendOutputTo(cronLog('purge:messages'))
    ->runInBackground();

// V1: cron/locations_skewwhiff.php. 05:50, after the hold the data-node maintenance puts
// on the scheduler (BackupDrainWindowTest).
Schedule::command('locations:fix-skewed')
    ->dailyAt('05:50')
    ->withoutOverlapping(360)
    ->appendOutputTo(cronLog('locations:fix-skewed'))
    ->runInBackground();

// Nightly full postcode -> nearest-area remap, via the spatial server (MySQL
// locations_spatial + iznik-spatial-go KNN). No PostgreSQL. PostcodeDirectoryService-imported
// postcodes rely on this pass to be mapped onto group areas.
Schedule::command('locations:remap-postcodes')
    ->dailyAt('01:00')
    ->withoutOverlapping(360)
    ->appendOutputTo(cronLog('locations:remap-postcodes'))
    ->runInBackground();

// V1: cron/user_ratings.php
Schedule::command('users:update-ratings')
    ->everyTenMinutes()
    ->withoutOverlapping(30)
    ->appendOutputTo(cronLog('users:update-ratings'))
    ->runInBackground();

// V1: cron/supporttools.php
// Note: safer than V1 — never downgrades Admin users, only Support.
Schedule::command('users:update-support-roles')
    ->hourly()
    ->withoutOverlapping(120)
    ->appendOutputTo(cronLog('users:update-support-roles'))
    ->runInBackground();

// Validate group boundary geometry (CGA/DPA polygons).
// V1: cron/check_cgas.php (every 5 minutes) — disabled pending sign-off
Schedule::command('groups:check-boundaries')
    ->everyFiveMinutes()
    ->withoutOverlapping(15)
    ->appendOutputTo(cronLog('groups:check-boundaries'))
    ->runInBackground();

// Update group stats: fix repost settings, polyindex, activity/funding, mod counts, stats_outcomes.
// V1: cron/group_stats.php (daily at 02:00) — metadata-maintenance portion only.
// The per-day per-type Stats::generate() rows come from stats:generate-daily below.
// TrashNothing group sync is intentionally not migrated (V1 keyed off TNKEY constant).
Schedule::command('groups:update-stats')
    ->dailyAt('02:00')
    ->withoutOverlapping(360)
    ->appendOutputTo(cronLog('groups:update-stats'))
    ->runInBackground();

// Per-group daily stats (Outcomes, Approved/Spam counts, feedback, breakdowns, replies, weight, ...).
// V1: cron/group_stats.php Stats::generate(yesterday) loop. Runs after groups:update-stats so the
// activity/funding rollup it does in the 02:00 job uses today's freshly-written ApprovedMessageCount
// rows on the NEXT day's run (V1 had the same one-day-stale property).
Schedule::command('stats:generate-daily')
    ->dailyAt('02:30')
    ->withoutOverlapping(360)
    ->appendOutputTo(cronLog('stats:generate-daily'))
    ->runInBackground();

// V1: cron/groups_closed.php
Schedule::command('groups:remind-closed')
    ->weeklyOn(1, '09:00')
    ->withoutOverlapping(360)
    ->appendOutputTo(cronLog('groups:remind-closed'))
    ->runInBackground();

// V1: cron/group_customisation.php — script existed in scripts/cron/ but no
// crontab entry, so it never ran in V1. RETIRED 2026-06-02: the "ways to make
// {group} more welcoming" customisation reminder is no longer sent (it was never
// sent in V1 either). The command remains for manual/ad-hoc use only; it is no
// longer scheduled.
// Schedule::command('groups:remind-customisation')
//     ->monthlyOn(1, '08:00')
//     ->withoutOverlapping()
//     ->appendOutputTo(cronLog('groups:remind-customisation'))
//     ->runInBackground();

// V1: cron/donations_ads_target.php
Schedule::command('donations:update-ads-target')
    ->everyMinute()
    ->withoutOverlapping(15)
    ->appendOutputTo(cronLog('donations:update-ads-target'))
    ->runInBackground();

// =============================================================================
// AI IMAGE REVIEW
// =============================================================================

// Update usage counts for AI images (how many posts use each image).
//
// Hourly, this only counts attachments added since the last run - a primary-key range
// over the last hour's rows. The full JSON_EXTRACT scan of all 31.6M messages_attachments
// rows (and the ~50k single-row UPDATEs that followed it) runs once overnight instead of
// 24 times a day, on a counter whose measured net change is ~8 rows an hour.
Schedule::command('ai:usage-counts:update')
    ->hourly()
    ->withoutOverlapping(120)
    ->appendOutputTo(cronLog('ai:usage-counts:update'))
    ->runInBackground();

// The nightly ground truth: rebuilds every count, which is also what corrects the
// decrements the hourly delta cannot see (purged messages, rotated images).
// 02:45 rather than 02:30 keeps it clear of the purge/stats cluster that occupies
// 02:00-02:34.
Schedule::command('ai:usage-counts:update --full')
    ->dailyAt('02:45')
    ->withoutOverlapping(120)
    ->appendOutputTo(cronLog('ai:usage-counts:update-full'))
    ->runInBackground();

// Gives existing AI item pictures their item key, 500 names a run, most-used first. About 30k
// names, so it is through in a day; after that each run is one count.
Schedule::command('ai:images:backfill-items')
    ->everyThirtyMinutes()
    ->withoutOverlapping(30)
    ->appendOutputTo(cronLog('ai:images:backfill-items'))
    ->runInBackground();

// The single item each new or live post is about, for pictures, matched posts and search. New
// posts get theirs within the minute, ahead of the illustrations job's next pass; live posts from
// before this get theirs 1,000 a run.
Schedule::command('messages:clean-items')
    ->everyMinute()
    ->withoutOverlapping(10)
    ->appendOutputTo(cronLog('messages:clean-items'))
    ->runInBackground();

// Turn new posts of several items into item lists, with each photo on its item. Off unless
// AUTOSPLIT_MODE is shadow or on. docs/developers/reference/auto-split.md.
Schedule::command('messages:auto-split')
    ->everyMinute()
    ->withoutOverlapping(10)
    ->appendOutputTo(cronLog('messages:auto-split'))
    ->runInBackground();


// =============================================================================
// GIFT AID
// =============================================================================

// Update gift aid data: identify postcodes, houses, consented donations.
// Also sends one-off chase-up emails to eligible donors (2-30 days ago, PayPal/Stripe).
// V1: cron/donations_giftaid.php (every 10 minutes)
Schedule::command('donations:update-giftaid')
    ->everyTenMinutes()
    ->withoutOverlapping(30)
    ->appendOutputTo(cronLog('donations:update-giftaid'))
    ->runInBackground();

// =============================================================================
// VECTOR SEARCH EMBEDDINGS
// =============================================================================

// Generate vector embeddings for new messages (for semantic search).
Schedule::command('embeddings:generate')
    ->everyFiveMinutes()
    ->withoutOverlapping(15)
    ->appendOutputTo(cronLog('embeddings:generate'))
    ->runInBackground();

// The same for saved search terms, so the scout "search" signal can match them
// by vector at the matched-posts threshold rather than by keyword. Hourly, not
// every five minutes: a saved search is created far less often than a post, and
// nothing downstream is time-critical to the minute.
Schedule::command('embeddings:searches')
    ->hourly()
    ->withoutOverlapping(30)
    ->appendOutputTo(cronLog('embeddings:searches'))
    ->runInBackground();

// =============================================================================
// NOT YET ENABLED - pending review / sign-off
// Remove confirmed spammers from groups.
// V1: cron/check_spammers.php
// Schedule::command('users:remove-spammers')
//     ->everyFiveMinutes()
//     ->withoutOverlapping()
//     ->appendOutputTo(cronLog('users:remove-spammers'))
//     ->runInBackground();

// Process chat spam messages.
// V1: cron/chat_spam.php
// Schedule::command('chats:process-spam')
//     ->hourly()
//     ->withoutOverlapping()
//     ->appendOutputTo(cronLog('chats:process-spam'))
//     ->runInBackground();

// Send mod notifications.
// V1: cron/mod_notifs.php
// Schedule::command('mail:mod-notifs')
//     ->everyFiveMinutes()
//     ->withoutOverlapping()
//     ->appendOutputTo(cronLog('mail:mod-notifs'))
//     ->runInBackground();

// Update GiftAid donations.
// V1: cron/donations_giftaid.php
// Schedule::command('donations:update-giftaid')
//     ->hourly()
//     ->withoutOverlapping()
//     ->appendOutputTo(cronLog('donations:update-giftaid'))
//     ->runInBackground();

// Volunteering opportunity maintenance — daily. Asks owners of dateless
// opportunities approaching expiry whether they are still active (renewal
// reminder), then expires opportunities whose dates have all passed or which
// were never renewed within EXPIRE_AGE (31) days. Runs before the weekly
// digest below so freshly-expired opportunities drop out of that run.
// V1: cron/volunteering.php ran askRenew()+expire() weekly before emailing;
// that cron was disabled 2026-05-12 when Laravel took over the digest, but the
// renewal+expiry maintenance was never migrated — nothing renewed or expired
// dateless opportunities since. Daily (vs V1 weekly) is safe because askRenew()
// now stamps askedtorenew and won't re-ask within a renewal cycle.
Schedule::command('volunteering:maintain')
    ->dailyAt('22:00')
    ->withoutOverlapping(360)
    ->appendOutputTo(cronLog('volunteering:maintain'))
    ->runInBackground();

// Volunteering opportunity roundup — weekly, ONE combined email per user
// covering every volunteering-enabled group they belong to (plus global
// opportunities), deduplicated. A per-user cadence guard (users_digests
// mode='volunteering', 3-day minimum) makes a same-week re-run a no-op.
// V1: cron/volunteering.php (weekly Mon 23:00, two mod-2 shards on bulk3 —
// disabled there 2026-05-12 when this Laravel command took over).
Schedule::command('mail:volunteering-digest')
    ->weeklyOn(1, '23:00')  // Monday at 11pm
    ->withoutOverlapping(360)
    ->appendOutputTo(cronLog('mail:volunteering-digest'))
    ->runInBackground();

// Community events roundup — weekly, ONE combined email per user covering
// every event-enabled group they belong to, deduplicated (an event
// cross-posted to several of the user's groups appears once). A per-user
// cadence guard (users_digests mode='events', 3-day minimum) makes a
// same-week re-run a no-op.
// V1: cron/events.php (weekly Thu 23:00, two mod-2 shards on bulk3 —
// disabled there 2026-05-12). Single-threaded here; the streaming /
// activity-filtered query keeps the working set well below V1's count.
Schedule::command('mail:events-digest')
    ->weeklyOn(4, '23:00')  // Thursday at 11pm
    ->withoutOverlapping(360)
    ->appendOutputTo(cronLog('mail:events-digest'))
    ->runInBackground();

// Notify group mods about recent chitchat (newsfeed) posts from their members.
// V1: cron/newsfeed_modnotif.php (daily 13:30)
Schedule::command('mail:newsfeed-mod-notif')
    ->dailyAt('13:30')
    ->withoutOverlapping(360)
    ->appendOutputTo(cronLog('mail:newsfeed-mod-notif'))
    ->runInBackground();

// =============================================================================
// NEWSFEED
// =============================================================================

// Fetch and cache link previews for URLs found in recent newsfeed posts.
// V1: cron/newsfeed_link_previews.php (every 1 minute)
Schedule::command('newsfeed:generate-link-previews')
    ->everyMinute()
    ->withoutOverlapping(15)
    ->appendOutputTo(cronLog('newsfeed:generate-link-previews'))
    ->runInBackground();

// =============================================================================
// STORIES
// =============================================================================

// Send unreviewed stories to central team for newsletter voting.
// V1: cron/stories_tocentral.php (weekly, Friday 14:00)
Schedule::command('stories:send-to-central')
    ->weeklyOn(5, '14:00')
    ->withoutOverlapping(360)
    ->appendOutputTo(cronLog('stories:send-to-central'))
    ->runInBackground();

// Send the stories newsletter to all eligible Freegle members.
// V1: cron/stories_newsletter.php (monthly, 12th 23:00)
Schedule::command('stories:newsletter')
    ->monthlyOn(12, '23:00')
    ->withoutOverlapping(360)
    ->appendOutputTo(cronLog('stories:newsletter'))
    ->runInBackground();

// =============================================================================
// GIT SUMMARY
// =============================================================================

// Git summary - weekly on Wednesday at 6pm UTC.
// Sends AI-powered summary of code changes to Discourse.
Schedule::command('data:git-summary')
    ->weeklyOn(3, '18:00')  // Wednesday at 6pm UTC
    ->withoutOverlapping(360)
    ->appendOutputTo(cronLog('data:git-summary'))
    ->runInBackground();

// Note: App release classification is now handled directly in CircleCI.
// The check-hotfix-promote job runs after beta builds and triggers
// immediate promotion if the commit message has hotfix: prefix.
// See iznik-nuxt3/.circleci/config.yml

// Auto-reject chat messages stuck in review for 7+ days; notify group mods
// about messages pending review for 48+ hours; send mentors a daily summary.
// V1: cron/chat_review.php (daily)
Schedule::command('chats:review-pending')
    ->dailyAt('09:00')
    ->withoutOverlapping(360)
    ->appendOutputTo(cronLog('chats:review-pending'))
    ->runInBackground();

// Alert geeks about Freegle groups that have not received messages in 7+ days.
// V1: cron/groups_nomessages.php — script existed in scripts/cron/ but no
// crontab entry, so it never ran in V1. Migrating to Laravel adds the schedule.
Schedule::command('groups:alert-no-messages')
    ->dailyAt('07:00')
    ->withoutOverlapping(360)
    ->appendOutputTo(cronLog('groups:alert-no-messages'))
    ->runInBackground();

// Sync Reach Volunteering opportunities.
// V1: cron/reachvolunteering.php (daily at 21:00)
Schedule::command('integrations:sync-reachvolunteering')
    ->dailyAt('21:00')
    ->withoutOverlapping(360)
    ->appendOutputTo(cronLog('integrations:sync-reachvolunteering'))
    ->runInBackground();

// Sync EEELabel micro-volunteering rows to the eee-browser labels DB so
// volunteer labels show up on the model-accuracy dashboard. Idempotent
// (upserts) and uses an incremental cursor, so frequent runs are safe.
Schedule::command('eee:sync-mv-labels')
    ->everyTenMinutes()
    ->withoutOverlapping(30)
    ->appendOutputTo(cronLog('eee:sync-mv-labels'))
    ->runInBackground();

// ripple:monitor command exists but is not yet scheduled - pending decision
// on production rollout.  See plans/reference/ripple-curve-evaluation.md.
//
// ripple:tune (§16 self-tuning: rollup + geographic hotspots + advisory param
// proposals) also exists but is left unscheduled for now. It is advisory only
// (nothing it writes changes the engine until a proposal is promoted), and is
// intended to run weekly once the production rollout decision is made.

// ─── Community News ──────────────────────────────────────────────────────────
// Area-based local-news digest: a ChitChat engagement trial + a weekly branded
// email (docs/COMMUNITY-NEWS.md).
//
// Research auth on live: CLAUDE_CODE_OAUTH_TOKEN is set in .env.background
// (subscription token — wins when present); ANTHROPIC_API_KEY is the metered
// fallback. The ->when() gate keeps the schedule inert until ops sets
// COMMUNITY_NEWS_ENABLED=true, and per-community opt-in is the `communitynews`
// group setting (off by default).
//
// Both channels are scheduled: the daily ChitChat drip and the weekly email
// (Fridays). The email additionally needs 'CommunityNews' in
// FREEGLE_MAIL_ENABLED_TYPES (feature-flag gated on top of the kill switch).
//
// Manual runs (work regardless of the schedule and kill switch):
//     php artisan community-news:research  --area=<id>            (or all enabled)
//     php artisan community-news:post-chitchat --area=<id> --force [--count=N]
//     php artisan community-news:engagement

// Hourly, not daily: the commands self-gate per area (research and the drip
// each skip areas acted on within their cadence), so the steady-state cost of
// an hourly run is a few queries — but a group that enables Community News
// gets researched within the hour and its first ChitChat post shortly after,
// instead of waiting for tomorrow's run. Posts are kept to waking hours.
Schedule::command('community-news:research')
    ->hourlyAt(30)
    ->when(fn () => config('freegle.communitynews.enabled', false))
    ->withoutOverlapping(120)
    ->appendOutputTo(cronLog('community-news:research'))
    ->runInBackground();

Schedule::command('community-news:post-chitchat')
    ->hourlyAt(45)
    ->between('08:00', '21:00')
    ->when(fn () => config('freegle.communitynews.enabled', false))
    ->withoutOverlapping(30)
    ->appendOutputTo(cronLog('community-news:post-chitchat'))
    ->runInBackground();

// Weekly email — live since 2026-07-31, Fridays. Needs 'CommunityNews' in
// FREEGLE_MAIL_ENABLED_TYPES as well as the kill switch. email_min_days is 6
// on live so a Friday send can never make the next Friday's cron skip.
Schedule::command('community-news:email')
    ->weeklyOn(5, '11:00')
    ->when(fn () => config('freegle.communitynews.enabled', false))
    ->withoutOverlapping(120)
    ->appendOutputTo(cronLog('community-news:email'))
    ->runInBackground();

// Curated source store: health-check + discover new local feeds (~quarterly;
// the command self-gates per place on source_discovery_days).
Schedule::command('community-news:discover-sources')
    ->quarterly()
    ->when(fn () => config('freegle.communitynews.enabled', false))
    ->withoutOverlapping(240)
    ->appendOutputTo(cronLog('community-news:discover-sources'))
    ->runInBackground();

// Render the authority statistics spreadsheets the Partnerships page has queued. Each run
// takes one job so a long report never blocks the next request for minutes on end.
Schedule::command('partnerships:stats:run')
    ->everyMinute()
    ->withoutOverlapping(60)
    ->appendOutputTo(cronLog('partnerships:stats:run'))
    ->runInBackground();

// Chase council sponsorships three months out from expiry. Daily, but each partnership is
// only ever chased once per window, so this is a no-op on most days.
Schedule::command('partnerships:reminders')
    ->dailyAt('08:00')
    ->withoutOverlapping(30)
    ->appendOutputTo(cronLog('partnerships:reminders'))
    ->runInBackground();

// And chase the ones that ended without a renewal, when the council should have paid for the
// next year.
Schedule::command('partnerships:reminders --ended --days=30 --type=ended')
    ->dailyAt('08:05')
    ->withoutOverlapping(30)
    ->appendOutputTo(cronLog('partnerships:reminders-ended'))
    ->runInBackground();

// Keep each live deal's communities in line with the council boundary, so a community set up
// inside it later is covered and shows the sponsor without anyone having to add it.
Schedule::command('partnerships:sync-groups')
    ->dailyAt('07:40')
    ->withoutOverlapping(60)
    ->appendOutputTo(cronLog('partnerships:sync-groups'))
    ->runInBackground();

// Nightly physical database backup. OFF unless BACKUP_DB_ENABLED is set; until then the
// shell script on the database node is still what runs. Scheduled inside the drain window
// on purpose: BackupDrain never holds "backup:" commands off.
//
// Nothing ELSE that fires once a day may sit inside that window (03:50-04:35 by default):
// the drain skips a due job, it does not delay it, so a dailyAt() in the window never
// runs. BackupDrainWindowTest fails the build if one is added.
Schedule::command('backup:database')
    ->dailyAt('04:00')
    ->when(fn () => config('freegle.backup.database.enabled', false))
    ->withoutOverlapping(480)
    ->appendOutputTo(cronLog('backup:database'))
    ->runInBackground();

// Lockdown switch (plans/active/2026-09-27-lockdown-switch.md, section 11.11): announces
// any lockdowns row not yet announced, records what this incident holds, and releases
// ChitChat holds once ChitChat is lifted. A no-op (bar the announce check) when
// nothing has ever been pressed, so this is safe to leave running always-on.
Schedule::command('lockdown:tick')
    ->everyMinute()
    ->withoutOverlapping(5)
    ->appendOutputTo(cronLog('lockdown:tick'))
    ->runInBackground();

// Hourly stats mail to geeks@ while a lockdown is active; a no-op once it is closed
// (the closing summary is sent explicitly, with --closing, from lockdown:off's own
// runbook step, not from this schedule).
Schedule::command('lockdown:report')
    ->hourly()
    ->withoutOverlapping(15)
    ->appendOutputTo(cronLog('lockdown:report'))
    ->runInBackground();

// Chat scam-wave detector (docs/ops/runbooks/chat-scam-wave.md): looks at the last 30
// minutes of delivered chat for the same text coming from many senders, and mails geeks@
// the text when it finds a cluster. Read-only. Each run overlaps the one before, so a
// wave is reported twice rather than missed at a boundary.
Schedule::command('chat:scam-wave-detect')
    ->everyFifteenMinutes()
    ->withoutOverlapping(10)
    ->appendOutputTo(cronLog('chat:scam-wave-detect'))
    ->runInBackground();

// =============================================================================
// SERVER SIZING (docs/ops/runbooks/server-right-sizing.md)
// =============================================================================

// A reading of load, processor time, memory and disk from each monitored host. The hosts keep no
// history of their own, so these rows are the only record the weekly report has to work from.
Schedule::command('servers:sample')
    ->everyFifteenMinutes()
    ->withoutOverlapping(10)
    ->appendOutputTo(cronLog('servers:sample'))
    ->runInBackground();

// Monday morning: whether each rented server is the right size, mailed to SERVERS_REPORT_TO.
// 07:50 is clear of the backup drain window and of the Tuesday data-node maintenance hold.
Schedule::command('servers:rightsize-report')
    ->weeklyOn(1, '07:50')
    ->withoutOverlapping(30)
    ->appendOutputTo(cronLog('servers:rightsize-report'))
    ->runInBackground();

// =============================================================================
// BACKUP DRAIN (see App\Console\BackupDrain)
// =============================================================================
// Last, so it covers every command defined above and a new job cannot be forgotten.
// Off unless BACKUP_DRAIN_ENABLED is set; the window is re-checked on each tick.
\App\Console\BackupDrain::apply(app(\Illuminate\Console\Scheduling\Schedule::class));
