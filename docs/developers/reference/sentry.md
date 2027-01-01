---
last_reviewed: 2027-01-01
owner: Freegle dev team
covers:
  - iznik-nuxt3/plugins/sentry.client.ts
  - iznik-server-go/sentrylog/sentrylog.go
  - iznik-server-go/sentrylog/report.go
  - iznik-nuxt3/composables/useSuppressException.js
  - iznik-batch/app/Console/ScheduledCommandFailure.php
  - iznik-batch/config/sentry.php
---

# Sentry: what belongs there

Sentry is for faults a person should act on. If an event reaches Sentry, somebody is expected to
read it and do one of three things: fix the bug, add the data that would explain it next time, or
prove it is not ours and stop it being sent. On a typical day the number of new issues should be
zero, so that the first one is noticed.

That only works if everything else stays out. In November 2026 there were 2,200 open issues and
104,000 events a fortnight, and nobody was reading them: two thirds of the volume was our own
layout-shift measurement, and much of the rest was the app labelled `ci`, our own test stacks,
crawlers, and API answers that were working as designed.

## What goes where

| It is... | Where it goes |
|---|---|
| A bug in our code, or a failure we can do something about | Sentry, as an error |
| A measurement or a rate (layout shift, slow uploads, images a member's network cannot reach) | Loki, through `useClientLog` on the client, so it can be counted and charted |
| Something the member chose (cancelled a sign-in, refused the camera) | Loki at most |
| An answer the API meant to give (401, 403, 404, 409, 429) | Loki at most; the caller handles it |
| The rule working as designed, with nothing for anyone to do (a TN address moving to the member TN names) | The log only |
| Not ours (a vendor script, a browser extension, a crawler, a link scanner, a local or CI stack) | Dropped on the client, with the proof in a comment beside the rule |

A failure that is only meaningful as a rate, such as members being unable to reach the API, is
one grouped issue with an alert on how often it fires, not one issue per endpoint.

## Where the client filters live

- `iznik-nuxt3/plugins/sentry.client.ts`: `ignoreErrors` (messages), `beforeSend` and
  `beforeSendTransaction`. Both drop anything from automation (`navigator.webdriver`) and from a
  page served by a local or CI stack (`isLocalStack`); `beforeSend` logs the
  `[Exception for Sentry]` console line first, which the Playwright fixtures allow.
- `iznik-nuxt3/composables/useSuppressException.js`: rules that look at frames.
  `thrownByThirdParty` drops an error thrown inside a vendor script (Google sign-in, ad scripts,
  extensions, in-app browser bridges). It tests only the frame the error itself was thrown from,
  not any cause it wraps, so an error in our code that passes through or wraps a vendor error is
  still reported.

On the Go API, `iznik-server-go/sentrylog` reports every failed database statement except three:
a deadlock or lock wait timeout, which is routine on Galera; a duplicate on the one unique
key that a statement's context names with `ExpectDuplicate`; and, on a statement marked with
`ExpectMemberGone`, a foreign key failure on a `userid` referencing `users`. `ExpectDuplicate`
is for an insert that tries first and treats a duplicate as its answer, such as sign-up's address
insert. `ExpectMemberGone` is for a write on behalf of the signed-in member that can run just after
their account is deleted, such as ChitChat's seen marker and the push subscription (GO-9G, GO-9H).
All three are printed to the API log, not reported, and the expected duplicate is printed as one
line with the value removed. A duplicate on any other key, a foreign key to any other table, and
any other error from a marked statement, is still reported.

On batch, the scheduler's own report that a command exited non-zero ("Scheduled command [...] failed
with exit code") is not sent for the commands in `App\Console\SelfReportedFailures`, which send
each failure to Sentry themselves and exit non-zero only to show red in the cron tab
(`monitor:scheduled-outcomes`, BATCH-2V). The scheduler raises the same exception from the same place
for every command, so Sentry used to put them all in one issue; `App\Console\ScheduledCommandFailure`,
which `config/sentry.php` runs as `before_send`, gives each failing command an issue of its own.

Every rule carries the Sentry issue it answers and the evidence that it is not ours. A rule
without that evidence is how a real fault gets hidden: do not add one on a hunch.

The environment comes from `sentryEnvironment` in `iznik-nuxt3/config.js`. The store builds of
the app are made on CircleCI, so `APP_ENV` is read before `CIRCLECI`; otherwise the app in
members' hands reports itself as `ci`.

## Trace headers

`tracePropagationTargets` in `sentry.client.ts` says which requests carry Sentry's trace headers: ours, but not those to
`tiles.ilovefreegle.org`. A header on a request to another site makes the browser ask that site for permission first.
The map server refuses that, so the drawn map would never show.

## The drawn map

When the drawn map cannot be had, people see the picture tiles and would not know. `report` in
`composables/useMapLayer.js` sends an error named "Drawn map did not load:" and the kind of fault, once in a visit for
each kind. Sentry only starts once the cookie banner has been dealt with, so the error is kept until then, for ten
minutes at most. What each one means: [Map data](../../ops/runbooks/map-data.md).

## Working an issue

1. Read the breadcrumbs and the trace in Loki (the event's `trace_id` and `session_id` tags)
   before deciding anything. The exception is the symptom.
2. Check who it affects: release, environment, URL host, device, user count, and whether the
   events cluster in time. Thousands of events from one device or one test stack are a different
   problem from ten events from ten members.
3. Decide: fix, add diagnostics, or prove it is not ours. A frequent "not ours" can still be a
   real problem (an outage shows up as network failures), so say why it is not.
4. Resolve the issue in Sentry once the change is live. If it comes back, Sentry marks it as a
   regression, which is the signal you want.

Issues that have not fired for two weeks can be resolved in bulk; any that fires again reopens.
