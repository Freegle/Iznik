---
last_reviewed: 2026-12-22
owner: Freegle dev team
covers:
  - .env.example
  - .env.background.example
  - iznik-batch/config/freegle.php
  - iznik-nuxt3/nuxt.config.ts
  - iznik-server-go/utils/geoip.go
  - iznik-server-go/utils/geoip_asn.go
  - scripts/geoip-update.sh
  - automod/Dockerfile
  - automod/chart.json
  - automod/src/prompt.js
  - automod/src/backend.js
  - automod/src/server.js
---

# External services

Everything Freegle depends on that is not our code. If one of these fails, part of Freegle
fails, so it is worth knowing what they are and how badly each one matters.

Two rules apply throughout:

- **No key, id or secret is ever written in code or in these docs.** They come from
  environment variables. Where they are actually held is in
  [../../getting-started/accounts-and-access.md](../../getting-started/accounts-and-access.md).
- **We prefer to self-host** where a dependency is heavily used, for cost and for control.
  The reasoning is in
  [../../getting-started/decisions-and-rationale.md](../../getting-started/decisions-and-rationale.md).

The settings that let another service run on this codebase without editing it (passwordless
sign-in, mail tracking, the schedule overlay) are not external services; they are in
[./deployment-switches.md](./deployment-switches.md).

## What would break the site

These are load-bearing. A failure here is visible to members within minutes.

| Service | What it does for us | If it fails |
|---|---|---|
| **Netlify** | Hosts and deploys the two frontends (ilovefreegle.org, modtools.org) | The websites go down; the API and mail keep running |
| **Our own servers** | Database cluster, API, batch, mail, spatial, routing | See [../../ops/production.md](../../ops/production.md) |
| **Google OAuth** | "Sign in with Google", the most used sign-in route | Those members cannot sign in; email/password still works |
| **Facebook and Apple sign-in** | The other two social sign-in routes (`LoginModal.vue`) | As above, per provider. When `APPLE_CLIENT_IDS` or `FACEBOOK_APP_ID` is set, the API refuses a token issued to another app |
| **Stripe** | Card donations | Donations stop; ads stay on ([donations-and-gift-aid.md](donations-and-gift-aid.md)) |
| **PayPal** | The other donation route | As above |
| **Microsoft Azure Blob Storage** | Holds the photos V1 archived (rows with `archived = 1`) until they are copied into our object store, and serves the ones not yet copied through `images.ilovefreegle.org/archive` ([runbook](../../ops/runbooks/azure-archive-migration.md)) | Old photos not yet copied stop showing; nothing else is affected. The copy pauses itself, because it can no longer read Azure's figures |
| **Google Cloud Storage** | Where the nightly database backup is streamed (`gs://freegle_backup_uk`), and where the Yesterday system reads it back from | Nothing breaks that day, but there is no backup and no Yesterday environment until it returns. Worth noticing quickly, because the Yesterday restore is also the only thing that proves a backup is restorable |

## What would degrade the site

Visible, annoying, not fatal.

| Service | What it does |
|---|---|
| **Google Maps / Places** | Address and place lookup in parts of the frontend |
| **Google Cloud Vision** | Checks uploaded photos for unsuitable images |
| **Google Perspective** | Scores text for abuse, feeding moderation |
| **Google Gemini** | The AI features (support helper, classification experiments), and the cleaned item of each post that AI item pictures, matched posts and search use (`message-items.md`), and splitting posts of several items into item lists, photos included (`auto-split.md`) |
| **Anthropic (Claude)** | Answers automated review's questions about the words of a post, normally one call per post, only on trial communities (`automod/`). It is sent the post's type, subject and text, what the content check found in it, and the ids, subjects and first 120 characters of the member's other open posts on that community. Freegle adds no name, email address or member id, but whatever the member typed goes as it is, a phone number included. Photos are not sent. Reached either with a metered key (`ANTHROPIC_API_KEY`) or, without one, through the pinned `claude` CLI on a subscription token (`CLAUDE_CODE_OAUTH_TOKEN`, the one Community News uses, so the two share one rate limit; on live that is the [claude-broker](../../ops/runbooks/claude-broker.md) gateway, found through `CLAUDE_BROKER_URL`). The service reads the key or token once, when its container is created: change it, then recreate the `automod` container (a plain restart keeps the old environment). Down, every post it would have reviewed waits for a moderator, the service's `/health` turns 503 after `AUTOMOD_UNHEALTHY_AFTER` failures in a row with the last error in it, and each review is one JSON line in the container log with the model, tokens and cost. The service's other settings are in [deployment-switches.md](deployment-switches.md) |
| **Firebase Cloud Messaging** | Push notifications to the apps (`GOOGLE_PUSH_KEY`) |
| **MaxMind** | Two free GeoLite2 databases, read from files so a lookup never calls out. **GeoLite2-Country** turns an IP address into a country, used in anti-abuse and by the email job page (the Go API embeds a copy, and iznik-batch carries its own). **GeoLite2-ASN** names the network an address belongs to, and the Go API embeds it too: with the country it decides whether the email job page opens the advert at once ([ads.md](ads.md)). An embedded copy is only as new as the committed file (Country built 13 Oct 2026, ASN 15 Oct 2026), and rebuilding does not refresh it. `scripts/geoip-update.sh` refreshes a system copy (`GEOIP_EDITION=GeoLite2-ASN` for the network database), and `GEOIP_MMDB_PATH` and `GEOIP_ASN_MMDB_PATH` point the Go API at it without a rebuild. This product includes GeoLite Data created by MaxMind, available from https://www.maxmind.com. |
| **Playwire** | Advert delivery ([ads.md](ads.md)) |
| **WhatJobs** | The job listings that fill some advert slots, and the partner dashboard the clicks they bill are read from daily by `integrations:whatjobs-clicks` ([ads.md](ads.md)) |
| **CookieYes** | The cookie consent banner, checked weekly by `cookieyes:check` ([cookieyes-watchdog.md](cookieyes-watchdog.md)) |
| **Katapult API** | Read weekly by `servers:rightsize-report` for the servers we rent, the packages on offer and their prices (`KATAPULT_API_TOKEN`). If it fails, that week's sizing report is not sent ([runbook](../../ops/runbooks/server-right-sizing.md)) |
| **Google Search Console and Ads** | Checked weekly by `google:search-console-check` and `google:ads-check` ([google-housekeeping.md](google-housekeeping.md)) |
| **Google Tag Manager** | Analytics tags, only when `GTM_ID` is set |
| **Trustpilot** | Review link |
| **ONS Postcode Directory** | The UK postcodes and their coordinates in `locations`, refreshed nightly by `locations:update-postcodes` from the newest quarterly release on the ONS ArcGIS portal (`POSTCODES_ZIP_URL` pins one). If the download fails, existing postcodes keep working; new ones stop arriving, and PAF addresses in them wait ([paf-address-data.md](../../ops/runbooks/paf-address-data.md)) |

## Self-hosted rather than bought

These look like external services on other sites. We run them.

| Service | Instead of | Where |
|---|---|---|
| **Place search** | A paid geocoding API | Part of the spatial service. An index of named UK places built from OpenStreetMap data, held in memory and reloaded without a restart |
| **OSM tile server** | A paid map tile service | Edge tier (`tile-server` container) |
| **tusd** | An upload service | Edge tier. Uploads are resumable; identifiers look like `freegletusd-*`. tusd writes to a local spool; the batch scheduler moves completed uploads to the object store below |
| **Object store** (Katapult / any S3-compatible bucket) | S3 | Where finished uploads live, read anonymously by the edge nginx (`IMAGE_STORE_PUBLIC_URL`) and written by batch (`IMAGE_STORE_*` in the batch secrets). The dev `edge` stack uses RustFS as a stand-in - [runbook](../../ops/runbooks/images-to-object-storage.md) |
| **weserv** | Cloudinary or similar | Image resizing and delivery (`IMAGE_DELIVERY`) |
| **Loki + Grafana** | A hosted log service | [../../ops/monitoring-and-logging.md](../../ops/monitoring-and-logging.md) |
| **Discourse** | A hosted forum | `discourse.ilovefreegle.org`, the volunteers' forum |
| **Postfix** | A bulk mail provider | About 200,000 messages a day; see [how an email gets sent](../../ops/reference/outbound-mail.md). Its queue depth per recipient domain is read back into `mail_relay_queue` - see [mail deferrals](mail-deferrals.md) |
| **Embedding sidecar** | A paid embeddings API | `embedding-sidecar` container (`EMBEDDING_SIDECAR_URL`). Turns text into vectors for moderation checks, for the item grouping on [electricals.md](electricals.md), and for scoring a title we have never seen before on [item-desirability.md](item-desirability.md). Every caller treats it as optional and falls back when it is absent |

## In the code but not in use

These have not been removed from the tree, so their presence proves nothing. Do not read
a key in `.env.example`, or a component that still compiles, as evidence that we pay for
something or that a route works.

| Thing | Status |
|---|---|
| **Mapbox** | Not used. Travel times and isochrones are computed in-house and map tiles come from our own tile server. The code and `MAPBOX_KEY` remain |
| **Google AdSense** | Not used. `OurGoogleDa.vue` is still in the tree and `GOOGLE_ADSENSE_ID` is still read, but the AdSense module is commented out in `nuxt.config.ts`, so the component cannot render |
| **Yahoo sign-in** | Not used. Sign-in is Google, Facebook, Apple, or email and password |
| **Uploadcare** | Retired. Image handling is purely tusd plus weserv; any Uploadcare branch you find is dead |

## Development and delivery


| Service | What it does |
|---|---|
| **GitHub** | Code, pull requests, issues |
| **CircleCI** | Runs the test suites; auto-merges master to `production` on success |
| **Coveralls** | Test coverage reporting (`COVERALLS_REPO_TOKEN`) |
| **Sentry** | Error tracking, and the input to monitor-fsm |
| **Google Play, Apple App Store** | Four app listings; see [mobile-app.md](mobile-app.md). Google Play fetches `/child-safety` on the member site when it reviews the apps |
| **1Password** | Where the credentials for all of the above live |

## Partner organisations

Feeds and syndication with other reuse and volunteering organisations are a separate
subject: [partner-integrations.md](partner-integrations.md). Trash Nothing is much the
largest of them and has its own page, [trashnothing.md](trashnothing.md); its settings sit
under `trashnothing` in `iznik-batch/config/freegle.php`, and the ones that change
behaviour rather than name an endpoint are listed in
[deployment-switches.md](deployment-switches.md).

## Configuration, in one place

Frontend values that reach the browser are declared in `runtimeConfig.public` in
`iznik-nuxt3/nuxt.config.ts`. Anything there is **public by definition** - it is served to
every visitor - so only publishable keys belong in it (a Stripe *publishable* key, an
advert publisher id). One of them, `ENVIRONMENT`, is what the browser and app report to
Sentry as the environment: an explicit `ENVIRONMENT` build variable wins, otherwise CI
builds are `ci`, production builds (including the app) are `production` and the dev
server is `dev`. Server-side secrets go in `.env` (development, see `.env.example`) and
`.env.background` (production batch, see `.env.background.example`), and in the batch tier
are read through `iznik-batch/config/freegle.php` rather than `env()` at the point of use.
`.env.example` also holds settings for the local stack itself that are not services, such
as `PERCONA_STORAGE`, which keeps the development database in memory or on disk.
