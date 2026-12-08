---
last_reviewed: 2026-09-02
owner: Freegle dev team
---

# Developer orientation

This is a **map, not a manual**. The code and the reference docs at the repo root are the
source of truth. These pages exist to help you get oriented quickly and then point you at
the right file, README or reference, rather than restating things that would drift out of
date.

If a page here ever disagrees with the code, the code wins - and the page is a bug to fix.

**Just joined?** Read [../getting-started/README.md](../getting-started/README.md)
first. It covers what Freegle is, why the architecture is the way it is, who the human
teams are, and what to do in your first day, week and month. Come back here once you
have the stack running.

## Start here

1. **[Architecture and codebase map](architecture.md)** - the components, how they fit
   together, and where things live.
2. **[Local development](local-development.md)** - getting a working environment,
   running the stack, and worktrees for parallel work.
3. **[Testing](testing.md)** - the four test suites and how to run them.
4. **[APIs and data](apis-and-data.md)** - the v2 API, how the frontend talks to
   it, the data model, and recipes for common changes.

## Traps worth reading before you start

`.claude/rules/` collects the things in this codebase that fail **silently** - no error, no
warning, a plausible wrong answer, and a green test run. They are ordinary markdown, one file per
area, and they are the fastest way to avoid losing a day to something the team has already lost a
day to.

| File | Area |
|---|---|
| [`.claude/rules/go-api-traps.md`](../../.claude/rules/go-api-traps.md) | The Go API: GORM, Fiber, spatial SQL |
| [`.claude/rules/laravel-batch-traps.md`](../../.claude/rules/laravel-batch-traps.md) | Laravel batch: mail, test fakes, schema guards |
| [`.claude/rules/frontend-traps.md`](../../.claude/rules/frontend-traps.md) | Nuxt frontend: build flags, hanging awaits, iOS |
| [`.claude/rules/tests-and-ci.md`](../../.claude/rules/tests-and-ci.md) | Green results that mean nothing |
| [`.claude/rules/dev-containers.md`](../../.claude/rules/dev-containers.md) | Testing code that is not the code you are looking at |
| [`.claude/rules/rippling.md`](../../.claude/rules/rippling.md) | One post, many group rows, and what that breaks |
| [`.claude/rules/modtools.md`](../../.claude/rules/modtools.md) | "It isn't showing" and what actually causes it |
| [`.claude/rules/browse-and-search.md`](../../.claude/rules/browse-and-search.md) | Three feed endpoints, sorting, stacking |
| [`.claude/rules/mail-and-data.md`](../../.claude/rules/mail-and-data.md) | Digest cursors, unsubscribe, tables with no writer |
| [`.claude/rules/monitor-fsm.md`](../../.claude/rules/monitor-fsm.md) | Why it can look idle when it is broken |
| [`.claude/rules/conventions.md`](../../.claude/rules/conventions.md) | Settled decisions that are easy to re-derive wrongly |

They live under `.claude/` rather than here because they double as Claude Code path-scoped rules:
each declares the globs it applies to, so the right page loads automatically when someone opens a
file in that area. Keeping one copy means they cannot drift apart.

## The authoritative reference docs

Read these directly; the pages above link into them rather than copy them:

| Topic | Doc |
|-------|-----|
| System architecture, containers, profiles | [./reference/architecture.md](./reference/architecture.md) |
| Coding standards | [./reference/coding-standards.md](./reference/coding-standards.md) |
| Adding a Go v2 API endpoint | [../../iznik-server-go/API-GUIDE.md](../../iznik-server-go/API-GUIDE.md) |
| Database read/write split | [../ops/reference/database-read-write-split.md](../ops/reference/database-read-write-split.md) |
| Index hygiene and schema parity | [../ops/reference/database-index-hygiene.md](../ops/reference/database-index-hygiene.md) |
| Logging and observability | [../ops/reference/logging.md](../ops/reference/logging.md) |
| What belongs in Sentry, and the client filters | [./reference/sentry.md](./reference/sentry.md) |
| Spatial services (plain English) | [./reference/spatial-servers.md](./reference/spatial-servers.md) |
| Rippling out algorithm | [./reference/rippling-algorithm.md](./reference/rippling-algorithm.md) |
| Third-party services we depend on | [./reference/external-services.md](./reference/external-services.md) |
| Deployment switches (running another service on this code) | [./reference/deployment-switches.md](./reference/deployment-switches.md) |
| SysAdmin Cron Jobs tab (how a scheduled job gets on it) | [./reference/cron-jobs-tab.md](./reference/cron-jobs-tab.md) |
| Partner integrations (TrashNothing, LoveJunk, and others) | [./reference/partner-integrations.md](./reference/partner-integrations.md) |
| Advertising | [./reference/ads.md](./reference/ads.md) |
| Donations and Gift Aid | [./reference/donations-and-gift-aid.md](./reference/donations-and-gift-aid.md) |
| Merging two accounts | [./reference/account-merge.md](./reference/account-merge.md) |
| Waiting after failed logins | [./reference/login-backoff.md](./reference/login-backoff.md) |
| The mobile apps | [./reference/mobile-app.md](./reference/mobile-app.md) |
| Electricals and reuse reporting | [./reference/electricals.md](./reference/electricals.md) |
| Impact figures on the stats pages (benefit, fly-tipping, inflation) | [./reference/impact-figures.md](./reference/impact-figures.md) |
| Item desirability scoring | [./reference/item-desirability.md](./reference/item-desirability.md) |
| The daily digest: which posts a member is sent | [./reference/daily-digest.md](./reference/daily-digest.md) |
| Matched-posts email | [./reference/matched-posts-email.md](./reference/matched-posts-email.md) |
| New posts from people you have chatted with (experiment) | [./reference/familiar-posts-email.md](./reference/familiar-posts-email.md) |
| AI item images | [./reference/ai-item-images.md](./reference/ai-item-images.md) |
| The cleaned item of a post | [./reference/message-items.md](./reference/message-items.md) |
| Posts of several items become item lists (auto-split) | [./reference/auto-split.md](./reference/auto-split.md) |
| Getting a first reply in | [./reference/first-reply.md](./reference/first-reply.md) |
| Unsubscribing from email (List-Unsubscribe) | [./reference/unsubscribe.md](./reference/unsubscribe.md) |
| Mail deferrals and suppression | [./reference/mail-deferrals.md](./reference/mail-deferrals.md) |
| Email tracking journal (how opens are recorded) | [./reference/email-tracking-journal.md](./reference/email-tracking-journal.md) |
| Donation asks in email (Stripe, wallets) | [./reference/donation-asks-in-email.md](./reference/donation-asks-in-email.md) |
| Notification chase-up email | [./reference/notification-chaseup-email.md](./reference/notification-chaseup-email.md) |
| Volunteering renewal email | [./reference/volunteering-renewal-email.md](./reference/volunteering-renewal-email.md) |
| Browser testing with Chrome DevTools | [./reference/browser-testing.md](./reference/browser-testing.md) |
| Database engines: MySQL and PostgreSQL (baseline, converter, routing spike) | [./reference/database-engines.md](./reference/database-engines.md) |
| Test fixtures: the seeded data, in a format both engines load | [./reference/test-fixtures.md](./reference/test-fixtures.md) |
| The parity harness: proving a raw SQL site still does what it did, on both engines | [./reference/parity-harness.md](./reference/parity-harness.md) |
| Worktrees / parallel instances | [./reference/worktrees.md](./reference/worktrees.md) |
| TrashNothing / LoveJunk integration | [./reference/trashnothing.md](./reference/trashnothing.md) |
| SEO: how posts get found | [./reference/seo.md](./reference/seo.md) |
| ModTools AI Support Helper | [./reference/ai-support-helper.md](./reference/ai-support-helper.md) |
| Refer to Support: the mail and the first pass on a referral | [./reference/refer-to-support.md](./reference/refer-to-support.md) |
| Contacting a community's volunteers (alerts) | [./reference/contact-group-alerts.md](./reference/contact-group-alerts.md) |
| CookieYes watchdog (cookie banner checks) | [./reference/cookieyes-watchdog.md](./reference/cookieyes-watchdog.md) |
| Google housekeeping (Search Console and Ads weekly checks) | [./reference/google-housekeeping.md](./reference/google-housekeeping.md) |
| Chat prompts (Freegle's tappable questions) | [./reference/chat-prompts.md](./reference/chat-prompts.md) |
| Chat notification emails (what is mailed, and late releases) | [./reference/chat-email-notifications.md](./reference/chat-email-notifications.md) |
| Google Play technical quality (DEX, memory, zero-tap) | [./reference/play-technical-quality.md](./reference/play-technical-quality.md) |
| Cloud builders for a token window (Katapult VMs, broker burn pool) | [./reference/cloud-builders.md](./reference/cloud-builders.md) |
| Improving Freegle from what people do and what they care about (the overview of idea farming and experiments) | [./ux-idea-farming-and-experiments.md](./ux-idea-farming-and-experiments.md) |
| Improving Freegle from what people do and what they care about (the overview of idea farming and experiments) | [./ux-idea-farming-and-experiments.md](./ux-idea-farming-and-experiments.md) |
| UX telemetry (the event and rollup contract) | [./reference/ux-telemetry.md](./reference/ux-telemetry.md) |
| The SysAdmin UX tab (sections, address, filters, Biggest loss) | [./reference/ux-sysadmin-tab.md](./reference/ux-sysadmin-tab.md) |
| UX experiments (the engine that runs, reads and decides a change) | [./reference/ux-experiments.md](./reference/ux-experiments.md) |
| Member surveys (short phone questions, coded into grouped problems) | [./reference/ux-member-surveys.md](./reference/ux-member-surveys.md) |

Each component also has its own README (`iznik-nuxt3/README.md`, `iznik-server-go/README.md`,
`iznik-batch/README.md`, `iznik-routing-go/README.md`, `iznik-spatial-go/README.md`), and
per-component `CLAUDE.md` files carry real build and test facts (they are written as
instructions to AI agents, so read them for facts, not prose).
