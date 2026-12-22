# Candidate: Income dashboard in ModTools SysAdmin

Status: draft
Last reviewed: 2026-12-09

## Goal

A SysAdmin tab in ModTools showing Freegle's non-grant income as time series: donations by
channel (Stripe, PayPal, PayPal Giving Fund, bank transfer and the rest) and job ad clicks with
an estimated value. It shows trends, a comparison against a trailing baseline, and the effect of
dated campaigns (a mailing, an appeal, a change to where an ad sits) on each series. It is for
the board, the finance volunteers and the CTO. Xero stays the book of record. This dashboard
holds the series Xero cannot, and is read-only. It shows totals by day and channel and never
identifies a donor.

## Why it qualifies

- Token-heavy because: it spans a batch job that builds daily rollups, a Go API for the series and a Vue tab with charts. This is a modest build, about two or three weeks for a person, and the trend maths is a simple baseline comparison, so this test is the weakest of the three.
- Unattended because: tasks 1 and 2 use tables already on master and need nobody once the questions below are answered. Task 3, the Xero tie-out, waits on the treasurer's agreement and on #2128 being merged, so it is a later step and not part of the unattended run.
- Worth it because: today nobody can see donations and job clicks side by side, so the effect of an appeal or a layout change on income is guessed and not measured.

## What exists today

- `iznik-batch/database/migrations/2025_12_10_094529_create_users_donations_table.php` - donations: type (PayPal, External, Other, Stripe), source (DonateWithPayPal, PayPalGivingFund, Facebook, eBay, BankTransfer, Stripe), GrossAmount, timestamp, Gift Aid fields. This covers all the donation channels in one table.
- `iznik-batch/database/migrations/2026_02_25_000001_add_thanked_to_users_donations_table.php` - a nullable `thanked` timestamp on `users_donations`. Not used by this candidate.
- `iznik-server-go/donations/donations.go` - the donations API (list, add, bulk upload). Also `giftaid.go`, `paypalipn.go`, `stripeipn.go`, `stripe.go` for the inbound feeds. Listed the folder on 2026-12-09: no aggregate or time-series endpoint, and no rollup table in the migrations.
- `iznik-batch/database/migrations/2025_12_10_094529_create_logs_jobs_table.php` - job ad clicks: userid, link, timestamp, jobid. No amount is stored per click.
- `iznik-batch/database/migrations/2025_12_10_094529_create_jobs_table.php` - jobs carry `cpc` (cost per click, decimal 4,4). Whether job rows are kept after expiry, which decides if a click can be valued later, is unknown.
- `iznik-batch/database/migrations/2026_06_29_000002_add_page_to_logs_jobs.php` - adds which page a click came from, so clicks can be split by placement.
- `iznik-nuxt3/components/OurPlaywireDa.vue` - fires the `playwire_ad_click` telemetry action. Clicks are detected by window blur, so the count is an estimate. Each click records the ad unit path and type. No revenue figure comes from this.
- Playwire clicks: no table holds them on master (searched `iznik-batch/database/migrations` and `iznik-server-go`). They are sent only as the `playwire_ad_click` telemetry action from `iznik-nuxt3/components/OurPlaywireDa.vue`. No table holds them on master. Whether and where the action is stored (Loki or the UX telemetry tables) was not traced.
- `iznik-server-go/ux/experiments.go` - treats `job_ad_click` as a primary event for experiments. Linked, not changed.
- `iznik-nuxt3/modtools/pages/sysadmin/index.vue` - the tabbed SysAdmin page, with sub-tabs and one `ModSysAdmin*.vue` component per view. A new tab follows this pattern. None of the `ModSysAdmin*.vue` components in `iznik-nuxt3/modtools/components/` (listed 2026-12-09) is a finance or income view.
- `iznik-nuxt3/modtools/components/ModIncomingEmailCharts.vue` - an existing charting component in ModTools. Whether it is reusable for this is unknown.
- Open PR #2128 (not merged, held) adds the Xero import: `iznik-batch/app/Services/Xero/XeroDonationImportService.php`, `iznik-batch/app/Console/Commands/Xero/ImportDonationsCommand.php` (`xero:import-donations`, daily 06:15), the `xero_bank_transactions` table (one row per bank transaction, with its outcome and the donation it became) and `docs/developers/reference/xero-donations.md`. It is a free read-only Xero app of Freegle's own. It writes to `users_donations` only when `XERO_WRITE_DONATIONS` is on, and that is off by default. These files are on the PR branch, not on master.
- `docs/developers/reference/donations-and-gift-aid.md` - covers `iznik-server-go/donations/**` in its front matter, so a PR that touches the Go donations code must update this page or bump its `last_reviewed`.
- Campaigns: no table of dated campaigns was found in the migrations. Campaign mailings sent through Mailchimp are not visible to our tracking, so campaign dates would have to be entered by hand.

From the finance discussions (treasurer and CTO, March to July 2026; `plans/future/finance-donations-automation.md` holds the agreed actions):

- The May 2026 finance meeting set "more frequent, near real-time financial information" as a goal in its own right, because the treasurer's figures are reliable but lag the manual process. This candidate answers that goal.
- Bank donations will reach us through a Unity to Xero feed and a pull from the Xero API, with standard Xero tags for unidentified and CAF donations. The Xero pull is built in open PR #2128, held until the treasurer agrees in writing. It is the agreed route for bank actuals, so the tie-out reuses it and does not add a second import.
- PayPal Giving Fund has no API. It is a manual download that does not always happen, donors are often anonymous and Gift Aid is already claimed. Its series will have gaps and must be labelled as such.
- A volunteer asked for one place for a donor's record. That is donor-level work and is in the finance plan, not here.

## Decisions settled

- **The dashboard lives in ModTools SysAdmin, read-only.** Xero cannot hold non-financial series such as clicks, and Xero stays the book of record for money.
- **Linked, not rewritten: the donation alerts and donor lookup stay in the finance plan.** `plans/future/finance-donations-automation.md` already covers the donations-plummet alert (0b), donor lookup (0e) and the thank-you log. This candidate reads the same table and must not duplicate them.
- **A new table gets a surrogate `id`.** Convention in `.claude/rules/conventions.md`, even for a daily rollup keyed by date and series.
- **No member-level data on the dashboard.** It shows totals by day and channel only. `.claude/rules/conventions.md` says moderators see members to moderate them, not to take the list away, and a finance page must not become a way to list donors.
- **Xero actuals come through the Xero pull in #2128, not a second integration.** The May 2026 meeting agreed the Unity to Xero feed and an API pull as the route for bank donations. The tie-out reads what that pull stores (`xero_bank_transactions`, and `users_donations` once its write switch is on).
- **The Xero pull is not built here.** It is built in #2128, as a free read-only Xero app of Freegle's own, not the paid custom connection (Edward, 2026-12-07). It is held (Edward, 2026-12-08: wait for the treasurer first), meaning no merge, app registration or deploy until the treasurer agrees in writing. This candidate does not unblock it and tasks 1 and 2 do not wait on it.
- **v1 values job clicks at `jobs.cpc` and labels the figure an estimate.** No revenue is stored per click, so nothing better exists. Real revenue replaces it if WhatJobs reports arrive. The builder's first step is to check on a restored copy of the database whether job rows survive long enough to value old clicks. If they do not, the rollup stores the cpc going forward and says when that started.
- **Playwire has no revenue figure in v1.** Whatever is shown is a click count, labelled as an estimate. Real revenue replaces it if Playwire reports are confirmed.

## Open questions for Edward

None of these has been answered as of 2026-12-09.

- Who sees the dashboard? Recommended: SysAdmin role only, because donation totals by channel are commercially sensitive and SysAdmin is the existing gate. `plans/token-burn/modtools-by-role.md` may change role gating later.
- Rollup Playwire clicks from Loki, or drop them from v1? Recommended: drop from v1, because Loki retention is unknown and the counts are blur-based estimates.
- Are estimated and actual figures always shown apart? Recommended: yes, because estimates (job clicks at cpc, PayPal Giving Fund before download) and bank or Stripe actuals mean different things, and a mixed total would hide that.
- Are past days recomputed when a donation is edited? Recommended: yes, recompute the last 90 days nightly and show a "last computed" date, because late bank and PayPal Giving Fund rows arrive weeks after the day.
- How are campaigns recorded? Recommended: a small table of campaign name, start, end and channel, filled in from a form on the dashboard, because Mailchimp sends are invisible to us. The alternative is to detect effects from the series alone, with no campaign labels.
- How far back must history go? Recommended: from the start of the donations table, with job clicks from when each was first logged, and gaps shown and not filled.
- What counts as a campaign effect? Recommended: compare the window after the start with the same weekdays in the prior four weeks, and show the difference with its uncertainty, not a verdict, because attribution from a single series is weak.
- Should PayPal Giving Fund donations be shown gross, given their Gift Aid is claimed by PayPal? Recommended: show gross as recorded, with a flag, matching the finance plan's treatment.

## External prerequisites

- [ ] WhatJobs: whether per-click or daily revenue reports can be obtained, to replace the cpc estimate. Owner: Edward, via the partner contact. Optional for v1. Not in hand.
- [ ] Playwire: whether revenue reports or an API are available on our account tier. Owner: whoever holds the Playwire login. Optional for v1. Not in hand.
- [ ] A list of past campaign dates (appeals, mailings, placement changes) from the treasurer or the fundraising volunteers, to seed the campaign table and test the effect view. Not in hand.
- [ ] Xero (task 3 only): the treasurer's written agreement that a read-only app may read Freegle's Xero, then the app is registered at developer.xero.com and connected by the treasurer, as in the deploy steps of #2128 and `docs/developers/reference/xero-donations.md` (on the #2128 branch, not on master). No custom connection or £5 a month is needed. Owner: the treasurer, with Edward. Not in hand: held by Edward since 2026-12-08.
- [ ] Treasurer (task 3 only): the standard Xero tags for unidentified and CAF donations are in use, so the pull can separate them. #2128 skips CAF-tagged gifts and never matches Unidentified ones, so it relies on them. Not in hand.

## Tasks

| # | Task | Depends on | Parallel track | Touches |
|---|------|-----------|----------------|---------|
| 1 | Rollups for donations by channel, job clicks with estimated value, and the campaign table, with backfill, fixture tests and the migration | - | A | iznik-batch |
| 2 | Go API for series, baseline comparison and campaign effect, plus the SysAdmin tab with charts and campaign form, and the docs page | 1 | B | iznik-server-go, iznik-nuxt3/modtools, docs |
| 3 | Xero tie-out panel: daily actuals per channel from the data #2128 stores, beside the rollup, differences listed. Starts only once #2128 is merged and connected | 2, and #2128 merged | C | iznik-batch, iznik-server-go, iznik-nuxt3/modtools |

Task 2 can start against fixtures before task 1 merges, but its PR is opened only after the rollup
tables are on master.

## Acceptance

- For a month of known data, each daily total on the dashboard equals a hand sum of the source rows, per channel.
- Days with no data show as gaps, not zero, and the page says which source starts when and when it was last computed.
- Job click value is labelled as an estimate and the page says how it was calculated.
- Adding a campaign shows its window on the charts. The campaign comparison shows the two averages, the difference, and the sentence "not a proof".
- A user without the SysAdmin role gets nothing from the API and no tab.
- Nothing on the dashboard page or its API response identifies a donor.
- Task 3: a day where the tie-out differs from the rollup is listed with both figures, and a day with no Xero data is shown as missing.

## Review burden

- PRs: 2, a third once #2128 is merged
- Each UI PR carries: screenshots or a walkthrough video
- Each migration PR carries: raw production SQL in the description (task 1: the rollup and campaign tables, one block for each new table)
- Docs page(s) to add or update, with `covers:`: a new page `docs/developers/reference/income-dashboard.md` covering the rollup command, the Go handlers and the SysAdmin tab, in the task 2 PR. Bump `last_reviewed` on `docs/developers/reference/donations-and-gift-aid.md`, which covers `iznik-server-go/donations/**`.

## Out of scope

- Writing anything back to Xero, or replacing the Xero import in #2128.
- Donor-level search, Gift Aid claims, matching unmatched donations, and a donor thanks log with mailbox history. These stay in the finance plan or a separate candidate.
- Forecasting beyond a simple baseline comparison.
- Changing how ads or job links are shown.

## Related plans

- `plans/future/finance-donations-automation.md` - linked. Its alert (0b) could later read the rollup this builds, and its thank-you log and donor lookup (0d.ii, 0e) are the donor-level work kept out of here. Its Phase 1 (Xero pull) is built in open PR #2128.
- `plans/token-burn/modtools-by-role.md` - linked. It may change how ModTools gates areas by role.
- A reader of the support mailboxes may already exist: check `docs/developers/reference/ai-support-helper.md` and `docs/developers/reference/refer-to-support.md` before building a second one for any later thanks work.
