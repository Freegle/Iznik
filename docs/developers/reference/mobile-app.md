---
last_reviewed: 2026-12-28
owner: Freegle dev team
covers:
  - iznik-batch/app/Console/Commands/Data/FetchAppVersionsCommand.php
  - iznik-batch/app/Console/Commands/Data/CheckAppReleasesCommand.php
  - iznik-nuxt3/capacitor.config.ts
  - iznik-nuxt3/fastlane/Fastfile
  - iznik-nuxt3/fastlane/apple_agreements.rb
  - iznik-nuxt3/fastlane/altool_upload.rb
  - iznik-nuxt3/README-APP.md
  - iznik-nuxt3/android/app/build.gradle
  - iznik-nuxt3/tests/e2e/app
  - iznik-nuxt3/pages/child-safety.vue
  - iznik-nuxt3/tests/e2e/test-child-safety.spec.js
  - scripts/app-e2e
---

# Mobile apps

New to this and taking it on? Start with
[../../getting-started/mobile-track.md](../../getting-started/mobile-track.md), which is
the day 1, week 1, month 1 version of this page.

The Freegle app is the **Capacitor build of the Nuxt site**: `iznik-nuxt3/`
(`capacitor.config.ts`, `android/`, `ios/`, `fastlane/`). There is no separate native app.

There is also a `freegle-mobile/` directory on some machines. It is **not in git** and is
local scratch. Ignore it.

## The app that ships

Capacitor wraps the same Nuxt code that runs the website into native Android and iOS apps.
There is no separate app codebase: a fix to a Vue component fixes the website and both
apps.

**The manual is [`iznik-nuxt3/README-APP.md`](../../../iznik-nuxt3/README-APP.md)** - 1,200
lines covering build configuration, native plugins, push notifications, photo handling,
signing and release. This page is orientation only; go there to do the work.

Facts worth carrying in your head:

- Built from the **`production` branch**, the same branch Netlify deploys, so web and app
  ship the same code.
- `ISAPP=true` switches the build to static generation instead of server rendering.
- **Four store listings**, not two: Freegle and ModTools, each on Android and iOS.
  The member app is `org.ilovefreegle.direct` on Android; the iOS bundle id differs
  (`org.ilovefreegle.iphone`), selected in `capacitor.config.ts` by the `USE_COOKIES`
  environment variable.
- **Minimum OS** is Android 8.0 and iOS 15.0.
- Native plugins are on a **per-platform allowlist** (`includePlugins`) in
  `capacitor.config.ts`. A plugin that is installed but not listed is silently absent at
  runtime.
- The Android build **throws at config time** unless the four keystore variables are set
  (`FREEGLE_NUXT3_KEYSTORE_PATH`, `..._PASSWORD`, `..._ALIAS`, `FREEGLE_NUXT3_KEYALIAS_PASSWORD`).
  That is deliberate: an unsigned build is worse than no build.

Adverts in the app: no ad network runs without cookie consent, so every ad slot shows the
job listings, with the donate banner while there are none. See
[ads.md](ads.md#the-mobile-app) before changing that path.

## Releasing

Releases are automated with **fastlane** (`iznik-nuxt3/fastlane/Fastfile`), driven by
CircleCI jobs (`build-android`, `build-ios`, and the ModTools and debug variants). Android
builds run only on the `production` branch.

```mermaid
flowchart LR
    A[master tests pass] --> B[auto-merge to production]
    B --> C[CircleCI builds Android + iOS]
    C --> D[beta / TestFlight]
    D -->|auto_promote after 24h| E[Play production]
    D -->|auto_submit then auto_release| F[App Store]
```

Lanes you will meet: `beta`, `promote_beta`, `auto_promote` (waits 24 hours before
promoting), `auto_submit` and `auto_release` for iOS review, `expire_test_versions` (the
99.x.x test builds), `check_release_divergence`, which alerts when the live Play and
App Store versions have been different for over a week, and `check_apple_agreements`.

### A release that stops reaching the stores

Builds reach TestFlight and the Play beta track on every push, so the CI jobs that build them
stay green when the public release stops. Getting a build to the public stores needs the
weekly `manual-promote-submit` run to pass its emulator tests (they gate both platforms) and
Apple to accept the submission. From 4 November 2026 neither happened for four weeks, and
members stayed on builds from before automatic splitting. Those builds showed every split
post as a clearance.

- `data:check-app-releases` (batch, hourly) fails when the newest public release of
  Freegle or ModTools, on either store, is 15 or more days old (`APP_RELEASE_MAX_AGE_DAYS`,
  default 14). It reads the release dates `data:fetch-app-versions` records in `config`. A
  failure turns its row on the SysAdmin Cron Jobs tab red, and its log names the store.
- `data:fetch-app-versions` fails when it has not been able to read a store for 24 hours
  (`app_*_version_*_fetched` in `config` records each successful read), because the old date
  stays in `config`. One failed request only warns. A red fetch row means the store page or
  API changed, not that a release stalled.
- Both show on the tab through the `OnCronJobsTab` trait on their commands; see
  [cron-jobs-tab.md](cron-jobs-tab.md).
- When Apple will not accept a version, the version page in App Store Connect often says
  nothing. The reason is in the error a review submission returns. In November 2026 it was a
  new age rating question (`socialMedia`) left unanswered.

### Xcode version

Every Mac job uses the Xcode version in `macos-executor` in the CircleCI orb. From April 2027 the App Store takes
only apps built with the iOS 27 SDK.

- Use a released Xcode. TestFlight takes a build made with a pre-release one, and App Review refuses it.
- From Xcode 27.2, Apple's uploader logs an `ERROR` line after an upload that worked, and our version of fastlane
  took that for a failure. `fastlane/altool_upload.rb` puts that right. Delete it once fastlane is 2.240.0 or later.
- To go back to an older Xcode, for instance if App Review refuses a build, pin the last orb that had it in
  `.circleci/continue-config.yml` (1.1.426 for Xcode 26.6) and merge that. The next production build uses it. A
  refused version can stay in "Prepare for submission" in App Store Connect, and the weekly release then stops until
  somebody clears it there.

### Apple agreements

Apple refuses every App Store request while an agreement, such as an updated Program
License Agreement, waits for the Account Holder. Only the Account Holder can accept it,
signed in at <https://developer.apple.com/account>; there is no API. On 29 and 30 October
2026 this stopped every production deploy at the iOS build until it was accepted.

- `check_apple_agreements` makes the two kinds of request the deploys make, and fails if
  either is refused. The CircleCI schedule `daily-apple-agreement-check` runs it each day
  on `master` (pipeline parameter `run_apple_agreement_check`), so the failure notice
  arrives before a deploy is blocked.
- Any iOS lane that is refused for an agreement says what to do at the end of its log. The
  wordings Apple uses are in `fastlane/apple_agreements.rb`, with tests beside it in
  `fastlane/test/`.

Two traps that have bitten before:

- **Google Play's target-API requirement spans every track.** A stale build sitting in the
  test track can block a production release. Expire old test versions.
- **The orb version is pinned deliberately.** In August 2026 it was rolled back because a
  newer version moved the Android executor to a machine size that is not in our plan. Check
  the comments in `.circleci/continue-config.yml` before bumping it.

App JavaScript is baked into the package at build time, so when a member reports an old
bug, check the build date in the app rather than assuming they have the current code.

### Google Play policy declarations

Google Play can refuse a build because of what the Play Console holds, with nothing wrong in
the code. The CI job that uploaded the build stays green, because Google reviews it
afterwards. On 9 December 2026 a routine Freegle beta build was rejected under the Child
Safety Standards policy: the declaration for it had never been filled in.

- **The declaration** is the *Child safety standards* form in the app's App content. For an
  app outside the Social and Dating categories it was not in the list there, so open it by its
  own address: the app's App content address with `child-safety` in place of the last part.
  It holds the address of our published standards, a contact address for Google, and two
  statements: that members can report concerns in the app, and that we follow child safety
  law and report to the authorities.
- **The published standards** are `https://www.ilovefreegle.org/child-safety`
  (`iznik-nuxt3/pages/child-safety.vue`). Google needs the page to load without signing in,
  to say that child sexual abuse and exploitation (CSAE) is not allowed, and to name the app
  and the developer as the store listing shows them: "Freegle" and "Freegle UK". Do not
  rename or remove the page without changing the declaration first.
- **The page is rendered on the server**, unlike the other policy pages, so that a fetch
  without a browser gets the words. `tests/e2e/test-child-safety.spec.js` reads the reply
  the server sends. `tests/unit/pages/child-safety.spec.js` checks that the buttons the
  page tells members to press still exist in the app under those names.
- **A rejection** shows under Policy status for the app, and Google emails the developer
  account. After fixing it, send the changes for review from Publishing overview.
- Declarations that have a deadline are listed in App content, in the tab for those that
  need attention.

### The emulator gate

The browser suite never runs the app itself, which is how a plugin missing from
`includePlugins` once shipped unnoticed. Before the promote workflow moves the Freegle app
to a live store track, `freegle/app-emulator-tests` builds the Android app from the checkout
(the `e2e` build type: the release configuration, R8 included, signed with the debug key,
reporting to no Sentry project), boots a headless emulator on CircleCI's Android machine
image (the Hetzner runners have no `/dev/kvm`) and runs the Playwright `app` project through
the app's WebView against the local stack brought up on the same machine, split across four
such machines. The machines have four cores, the most the CircleCI plan allows, so the
emulator disables the Google apps the tests do not use to leave the CPU to the app. ModTools' submission does not wait for it. It checks the native plugin set, push notification
delivery and routing (an FCM data message injected on the device, no Firebase servers
involved), deep links, photos from the system camera and the photo picker, images shared into
the app from another app (with the app in the background and not running), and the post and
reply flows on a phone-sized screen. It runs in
`manual-promote-submit` and on demand with the `run_app_emulator_test` pipeline parameter,
not on every push. The scripts, the run's anatomy and its traps are in
[`scripts/app-e2e/README.md`](../../../scripts/app-e2e/README.md); the specs are in
`iznik-nuxt3/tests/e2e/app/`. There is no iOS equivalent: the simulator needs a macOS
host, where the Docker stack cannot run.

## Tracked email links opened in the app

The iOS universal-link association hands every site path except `/api/*` to the app, so a
tapped email link arrives as the tracker's own URL (`/e/d/r/...`), not the page it points to,
and the tap never reaches the server that would have recorded the click. Until 2026-09 the app
pushed that path into its router, which has no such page: the member landed on the error page
and then their home page - a chat notification's Reply button once put a member's reply into
ChitChat that way. `stores/mobile.js` `resolveTrackedLink()` now asks apiv2 for the
destination (`?format=json` on the same tracked path, served at the API origin; the click is
recorded exactly as a 302 would) and routes there, falling back to `/`.
