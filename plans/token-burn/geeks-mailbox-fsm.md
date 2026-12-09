# Candidate: understand the three mailboxes from recorded mail (geeks@, support@, info@)

Status: draft
Last reviewed: 2026-12-09

## Goal

We know what arrives in support@ and info@ (@ilovefreegle.org), who answers it and how fast, and
we have a classifier that sorts a mail into a known kind. geeks@ is added only if Edward agrees
(see the open questions). All of it is built from recorded mail, read-only. The scan report says
how much mail arrives, of what kinds, and how quickly a person answers it today. The classifier
and a replay over the recorded mail show how well each kind can be told apart.

Briefs from Edward: 2026-10-29, handle geeks@ conversationally where required and escalate to the
CTO as appropriate; 2026-11-01, "scan info mailbox, build an FSM for queries", then "ditto
support@ - same task". Both are Edward's words as recorded in the two earlier candidates (since deleted); they were not re-checked. This file replaces them.

## Why it qualifies

- Token-heavy because: weak. A scan script, an anonymised fixture set and a classifier replay are
  a week or two of work, and the parked live-mail work (see the exclusions section) would carry
  the weight.
- Unattended because: it is not, as written. The recorded mail holds personal data and the
  read-only credentials sit in a local `.env`. A subagent cannot read that mail. A person's
  session has to pull and anonymise the corpus first, so that step is a prerequisite Edward does.
- Worth it because: weak. Nothing changes for members or volunteers until drafting exists, and
  the monitor is not fit to run alone. This looks like ordinary work (one scan script and a
  report), not a token-burn candidate. The first open question asks Edward.

## What exists today

- `claude-agent-sdk/mail-history.js:40-47` - reads the support@ and info@ mailboxes read-only from
  `SUPPORT_MAIL_*` and `INFO_MAIL_*`, for a member's known addresses. Built in #2076 (merged
  2026-11-16). geeks@ is not read by it. `YEARS_BACK = 2` is at line 18.
- `claude-agent-sdk/first-pass-prompt.js:220` - the past-mail slot says "Not available" only when
  mail history is not set up. `claude-agent-sdk/prompt.js:117` and
  `docs/developers/reference/ai-support-helper.md:119-123` describe the `support_mail_history`
  tool and the past-mail section.
- `docs/developers/reference/ai-support-helper.md:309-312` - the helper's reply length was tuned
  from a sample of sent mail in both mailboxes (#2087, merged 2026-11-19), with the method to
  measure again.
- `claude-agent-sdk/referral-email.js:88-103` and `claude-agent-sdk/server.js:422` - the endpoint
  `POST /api/refer-to-geeks` mails geeks@ with Reply-To support@. It is still called:
  `iznik-nuxt3/modtools/components/ModSupportAIAssistant.vue:1153` posts to it, so geeks@ still
  receives AI helper referrals alongside the Refer to Support mail described in
  `docs/developers/reference/refer-to-support.md` (#2061, merged 2026-11-13).
- `monitor-fsm/src` - has Discourse, Sentry-side and CI code and a `discourse_draft` table
  (`monitor-fsm/src/db/schema.ts:275`). A search for IMAP in `monitor-fsm/src` finds nothing, so it
  reads no mail. The last commit touching `monitor-fsm` is dated 2026-10-31 (`git log`).
  `run-loop.sh` runs it from a laptop.
- `iznik-batch/config/freegle.php:281-288` - info@ is the default for `info_addr`,
  `fundraising_addr` and `thanks_addr`, so the donation summary and the thank-prep digest go to it.
  `iznik-server-go/queue/queue.go:21` names the notice sent to info@ for each external donation
  (`DonateExternalMail.php` in `iznik-batch/app/Mail/Donation/`). That mail is automatic and each
  one has a copy kept in the database.
- `iznik-server-go/user/namevalidation.go:55` - "info" is a reserved name, so members cannot use it.
- `plans/token-burn/finance-dashboard.md` (exclusions, and `plans/future/finance-donations-automation.md`) - a donor thanks log with mailbox history is wanted there; the reader from #2076 exists, the thanks log does not.
- `docker-compose.yml:694-697` - passes `SUPPORT_MAIL_USER`, `SUPPORT_MAIL_PASS`, `INFO_MAIL_USER`
  and `INFO_MAIL_PASS` into the helper service, empty by default. Whether the live host sets them:
  unknown.
- Credentials: Edward reports read-only IMAP for support@ and info@ (2026-11-16, local `.env`, not in the repository); not checkable here. geeks@ read-only IMAP was set up 2026-10-27.
- Mailbox profile for geeks@ (an earlier measurement over the 180 days to October 2026, not
  re-measured and not reproduced here): about 26 messages a day, mostly automatic mail (app store
  and Play release mail, Sentry, CircleCI), about one support forward a day. Treat the share as
  unknown until task 1. Volume and mix for support@ and info@: unknown until task 1.
- Who answers today (Edward, 2026-11-01, quoted from the earlier candidate, not re-checked): the
  support team reads support@ and info@.
- No scan report, corpus or classifier exists in the repository (searched `plans/` and
  `monitor-fsm/`).

## Decisions settled

- **The scan reads recorded mail only, and raw mail stays local.** Reason: these mailboxes hold
  members' and donors' personal data, and the repository is public (`CLAUDE.md`, never put member
  details in GitHub; `.claude/rules/conventions.md`). Only counts, kinds and synthetic or fully
  anonymised examples are written to the repository.
- **Scan before building.** The kinds come from the measured mailboxes, not from a guess, so the
  scan report decides the class list. Reason: a class list guessed first would be tuned to the
  guess.
- **The scan window is two years.** Builder's choice, matching the past-mail reader window in
  `claude-agent-sdk/mail-history.js:18`. Reason: two years catches seasonal mail. The earlier
  candidate quoted Edward on 2026-11-01 for this, not re-checked.
- **The rule "support@ and info@ only, two years back" applies to the past-mail reader** (Edward,
  2026-10-28 and 2026-11-07, quoted from the earlier candidate, not re-checked). It is not a bar
  on the scan; whether the scan may read more is an open question below.
- **Nothing is sent without a person approving it** (Edward, 2026-11-01, quoted from the earlier
  candidate, not re-checked). This candidate sends nothing.
- **The monitor is not relied on to run by itself** (Edward, 2026-09-27: not fit for unattended
  use, heavy oversight needed). Reason: this work needs no live monitor.

## Open questions for Edward

- Is this a token-burn candidate at all? Recommended: no. Do it as ordinary work, one scan script
  and one report, when Edward has the time to pull the corpus himself, and take it out of the
  candidate list. Reason: it fails the unattended test, and nothing uses the classifier until
  drafting is built.
- Does the scan read geeks@ and other volunteer mail, which holds volunteers' own messages?
  Recommended: support@ and info@ only first, with counts and kinds only, because volunteers did
  not write to a research corpus. If yes, geeks@ is added for the same two years.
- Where do the classifier and the corpus live? Recommended: a local script folder outside
  `monitor-fsm`, with only anonymised fixtures committed, because the monitor is not relied on and
  the raw corpus stays local.
- Which automatic mail may be archived without a person seeing it? Recommended: none. The scan
  only counts it, and the classifier output is a report, not an action.

## External prerequisites

- [x] Read-only IMAP for support@ and info@ (2026-11-16), held in the local `.env`. Owner: Edward.
- [x] Read-only IMAP for geeks@ (2026-10-27), held in the local `.env`. Owner: Edward.
- [ ] A recorded corpus pulled and anonymised in a person's session, because a subagent cannot read
  the mail. Owner: Edward.

## Tasks

One PR. It cannot start until Edward answers the first two open questions and the corpus exists.

| # | Task | Depends on | Parallel track | Touches |
|---|------|-----------|----------------|---------|
| 1 | Scan report in `plans/reports/` (volume per day, sender kinds, query kinds, reply rate and time to a human reply, who replied by role only, overlap between mailboxes), anonymised fixtures, and a classifier with a replay over the corpus, kept as a local tool | - | A | plans, a local script folder |

## Acceptance

- The report gives, per mailbox, the share of mail by kind and the median and 90th-percentile
  time to a human reply. It names no member or volunteer.
- The classifier replay gives the share of a hand-labelled sample of 200 mails that it sorts
  correctly, per kind, and names the kinds under 80 per cent.
- A reviewer reads ten anonymised examples per kind and agrees with the label.
- No raw mail, address or name is in any committed file.

## Review burden

- PRs: 1 (report, fixtures and classifier replay).
- Each UI PR carries: none, there is no UI.
- Each migration PR carries: none, there is no migration.
- Docs page(s) to add or update, with `covers:`: none beyond the report.

## Out of scope

- Live mail intake, drafts, an approval page and moving the monitor to the docker host: not
  planned until Edward judges the monitor fit to run alone. Questions for those are asked when
  they are unparked. If they are, one question to ask then: should a person's answer suppress a
  draft? Recommended: yes, because the team still reads the mailboxes.
- Refer to Support referrals are handled by the helper (#1998, #2076, #2061); this candidate does
  not change them.
- Writing to members from geeks@.
- Replacing the Sentry and CI integrations with their mail.
- The donor thanks log with mailbox history (see `plans/future/finance-donations-automation.md`); it would use the reader built in #2076.
- Showing past mail in the ModTools case page: not built, and not part of this candidate.
- Answering thanks or Gift Aid questions automatically.

## Related plans

- `plans/token-burn/discourse-reply-bot.md` - linked; live-mail work, if unparked, would share its
  dialogue engine.
- `plans/token-burn/incident-response-automation.md` - linked; where incident triggers from mail
  would go.
- `plans/token-burn/finance-dashboard.md` - linked; donation and thanks mail (its exclusions section).
- `plans/reports/Multi source support intake design.md` - linked; research on a shared support
  intake, not built.
- #1998 (referral first pass), #2076 (past-mail reader) and #2087 (reply tuning) - built; the
  helper side of the support mailboxes. `docs/developers/reference/ai-support-helper.md` and
  `docs/developers/reference/refer-to-support.md` describe them.
