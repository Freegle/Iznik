---
last_reviewed: 2026-12-07
owner: Freegle dev team
covers:
  - iznik-batch/app/Services/Xero/**
  - iznik-batch/app/Console/Commands/Xero/**
  - iznik-batch/app/Models/XeroBankTransaction.php
  - iznik-batch/app/Services/ConfigTableStore.php
  - iznik-server-go/xero/**
---

# Donations from Xero

Bank transfers to Freegle reach Xero through the Unity Trust bank feed. Once a day,
`php artisan xero:import-donations` reads the ones the treasurer has coded as donations,
works out which member each came from, and records them in `users_donations`, where the
thank-you, Gift Aid and running-total jobs already look. Until then they had to be keyed
in by hand in ModTools.

It uses Freegle's own Xero app: an ordinary, free Xero app, not a paid custom connection.
It can only read. It asks Xero for `accounting.banktransactions.read` and
`accounting.contacts.read`, plus `offline_access` so it keeps working without anyone
logging in. Those cover every bank transaction and contact in Freegle's Xero, because Xero
has nothing narrower; the import keeps only the ones coded to a donation account.

## Connecting it

Someone with Standard or Administrator access to Freegle's Xero approves it once.
Xero's read-only (Viewer) role cannot approve apps.

1. Register the app at developer.xero.com (Web app; redirect URI
   `https://api.ilovefreegle.org/apiv2/xero/callback`) and put its id and secret in
   `.env.background` as `XERO_CLIENT_ID` and `XERO_CLIENT_SECRET`.
2. `php artisan xero:connect` prints a link. Send it to the treasurer; it works once, for
   24 hours.
3. They log in, choose Freegle and click Allow. Xero sends their browser to the Go API's
   `GET /xero/callback`, which checks the link's state and saves Xero's code in the
   `config` table. The page tells them it worked.
4. `xero:finish-connect`, every minute, swaps the code for a login and keeps it,
   encrypted, in `config` (`xero.oauth`). Xero's codes last five minutes.
   `php artisan xero:connect --status` says whether it is connected.

The batch host is not reachable from the internet, which is why the Go API catches the
approval and the batch does the rest. The app's secret never reaches the Go API, and a code
is useless without it.

### What makes it need approving again

- The person who approved it loses their Xero access, or is removed. Before the treasurer
  hands over, someone else should connect it again under their own login.
- It goes unused for 60 days. The daily import refreshes the login each time it runs, even
  with no account codes set, so this only happens if the import stops.
- Someone disconnects it in Xero, under Settings, Connected apps.

A lost connection makes `xero:import-donations` fail every day until it is reconnected.
"Never connected" does not: that is the normal state until the treasurer approves it.

## What counts as a donation

A received bank transaction (`Type` RECEIVE, status AUTHORISED) counts by the total of its
lines coded to an account in `XERO_DONATION_ACCOUNT_CODES`. A transaction with no such lines
is read and dropped, not stored. With the setting blank, nothing counts.

Only reconciled transactions are visible. Xero creates a BankTransaction when a feed line is
reconciled, so a gift appears here the morning after the treasurer reconciles it, not the
morning after it reaches the bank.

Payments from `XERO_EXCLUDED_CONTACTS` (PayPal and Stripe payouts, PayPal Giving Fund by
default) are skipped: those gifts are already recorded one by one from the payment
providers.

## Matching a gift to a member

In order:

1. **The Xero contact.** If an earlier gift from the same contact was matched, this one goes
   to the same member.
2. **The contact's email address**, the way the PayPal and Stripe handlers match
   (`DonationUserIdBackfillService::resolve`): the address or its canonical form on a live
   account, then an earlier donation from the same payer.

Anything else is left for a person. `xero:import-donations --unmatched` lists them and
`php artisan xero:link <Xero id> <member id>` matches one; later gifts from that contact
then match on their own.

Two tracking options on a line change this:

- **CAF** (`XERO_CAF_TAG`): the gift came through the Charities Aid Foundation, which has
  claimed Gift Aid on it already. It is never matched or recorded, so it can never be
  claimed twice.
- **Unidentified** (`XERO_UNIDENTIFIED_TAG`): the treasurer could not say who it was from,
  so its contact is a placeholder and is not used for matching.

A gift already keyed in by hand (a BankTransfer donation for the same member and amount,
within `XERO_DUPLICATE_WINDOW_DAYS` days) is linked to that donation, not recorded again.

## Switching writes on

Every gift gets a row in `xero_bank_transactions` saying what became of it: `matched`,
`unmatched`, `already_recorded`, `caf`, `recorded` or `voided`. With `XERO_WRITE_DONATIONS`
off, the default, that table is all it writes. Turning it on records every `matched` row
as a BankTransfer donation (`TransactionID` `Xero <id>`), including the ones matched before,
and stops anyone needing to key bank transfers in by hand.

A gift deleted or voided in Xero after it was recorded is marked `voided` and logged; its
donation is left for a person to remove, because it may already be in a Gift Aid claim.

## Settings

All in `config/freegle.php` under `xero`, read from `.env.background`:
`XERO_CLIENT_ID`, `XERO_CLIENT_SECRET`, `XERO_REDIRECT_URI`, `XERO_SCOPES`,
`XERO_DONATION_ACCOUNT_CODES`, `XERO_CAF_TAG`, `XERO_UNIDENTIFIED_TAG`,
`XERO_EXCLUDED_CONTACTS`, `XERO_WRITE_DONATIONS`, `XERO_FIRST_RUN_DAYS` (how far back the
first run reads, default 30) and `XERO_DUPLICATE_WINDOW_DAYS` (default 7).

## Trying it against Xero's demo company

Xero gives every developer a free demo company. Register a second app with the redirect URI
`http://localhost:<your apiv2 port>/apiv2/xero/callback`, set its id, secret and
`XERO_REDIRECT_URI` in your local `.env`, run `xero:connect`, open the link yourself and
choose the demo company. Set `XERO_DONATION_ACCOUNT_CODES` to one of its income accounts
(`200` is Sales there) and run `xero:import-donations --dry-run --since=2020-01-01`.
