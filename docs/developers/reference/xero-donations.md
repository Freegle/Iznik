---
last_reviewed: 2026-12-22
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
thank-you and running-total jobs already look. Until then they had to be keyed in, or pasted
in as a CSV, by hand in ModTools.

The Gift Aid claim (`donations:giftaid-claim`) covers PayPal and Stripe gifts only. A bank
transfer is left out of it, whether it came from Xero or was keyed in.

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
   24 hours. A second approval through the same link is refused.
3. They log in, choose Freegle and click Allow. Xero sends their browser to the Go API's
   `GET /xero/callback`, which checks the link's state and saves Xero's code in the
   `config` table. The page tells them it worked. The request log keeps neither the state
   nor the code.
4. `xero:finish-connect`, every minute, swaps the code for a login and keeps it,
   encrypted, in `config` (`xero.oauth`). Xero's codes last five minutes.
   `php artisan xero:connect --status` says whether it is connected, and to which
   organisation id.

The organisation is pinned. Set `XERO_TENANT_ID` to Freegle's organisation id and an approval
for any other is refused; left blank, the first organisation connected is kept and an approval
for a different one is refused, leaving the working connection alone. So set it as soon as the
first connection is made, after checking that `--status` names Freegle. Either way, someone who
gets hold of a link cannot point the import at an organisation of their own. For the same
reason the `xero.*` and `cookieyes.*` rows in `config` cannot be written through the
Support/Admin `PATCH /config/admin` endpoint.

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
is read and dropped, not stored. With the setting blank, nothing counts. After adding a code to
it, run `xero:import-donations --since=YYYY-MM-DD`: gifts already coded to that account have been
read and dropped, and are not read again on their own.

Only reconciled transactions count. Xero creates a BankTransaction when a feed line is
reconciled, so a gift appears here the morning after the treasurer reconciles it, not the
morning after it reaches the bank. One the treasurer enters by hand is there before it is
reconciled: the import leaves it alone, says how many are waiting, and reads it again every
day until it is reconciled.

Only pounds count. A gift in another currency is stored as `foreign_currency` with the amount as
Xero has it, and a person records it in ModTools in pounds.

Money paid back to a donor is not seen at all, because it is a payment out (`Type` SPEND). The
donation stays until a person removes it.

Payments from `XERO_EXCLUDED_CONTACTS` (PayPal and Stripe payouts, PayPal Giving Fund by
default) are skipped: those gifts are already recorded one by one from the payment
providers.

## Matching a gift to a member

In order:

1. **The Xero contact.** If earlier gifts from the same contact were all matched to one
   member, this one goes to that member. A contact matched to two members teaches nothing.
2. **The contact's email address**, the way the PayPal and Stripe handlers match
   (`DonationUserIdBackfillService::resolve`): the address or its canonical form on a live
   account, then an earlier donation from the same payer.

Anything else is left for a person. `xero:import-donations --unmatched` lists them, with the
gifts in other currencies, and `php artisan xero:link <Xero id> <member id>` matches one; later
gifts from that contact then match on their own.

Two tracking options on a line change this:

- **CAF** (`XERO_CAF_TAG`): the gift came through the Charities Aid Foundation, which has
  claimed Gift Aid on it already. It is never matched or recorded, so it can never be
  claimed twice.
- **Unidentified** (`XERO_UNIDENTIFIED_TAG`): the treasurer could not say who it was from,
  so its contact is a placeholder: it is not used for matching, and is not stored, so a
  hand link on that gift does not spread to later ones.

A gift that is already recorded is linked to that donation, not recorded again: the nearest
BankTransfer donation for the same member and amount, within `XERO_DUPLICATE_WINDOW_DAYS`
days, that no live row holds. That covers one keyed in by hand, and one recorded from a Xero
transaction the treasurer has since voided and entered again. The check is repeated just
before each write, so a gift keyed in while writes were off is still caught. It does not work the
other way round: a gift keyed in after the import has recorded it is a second donation. Nor does
it see one keyed in for a different account of the same person.

## Switching writes on

Every gift gets a row in `xero_bank_transactions` saying what became of it: `matched`,
`unmatched`, `already_recorded`, `caf`, `foreign_currency`, `recorded`, `voided` or
`not_donation` (recoded away from the donation accounts, or moved to an excluded contact). With
`XERO_WRITE_DONATIONS` off, the default, that table is all it writes. Only `1` or `true` turns it
on. Turning it on records every `matched` row as a BankTransfer donation (`TransactionID`
`Xero <id>`), including the ones matched before, and stops anyone needing to key bank transfers in
by hand. A donor recorded this way is asked about Gift Aid, as one keyed in through ModTools is.

The donation is recorded under the address on the Xero contact, or the member's own when it has
none, or else `Xero <id>`. It is never the payer's name: donations are matched to members by that
field, and two donors can share a name.

A member who was matched while writes were off may have gone by the time the gift is recorded. The
gift follows a merged account; otherwise it is matched again, or left unmatched. A gift the
database refuses is reported and tried again the next day, and does not stop the others.

### When a recorded gift changes in Xero

A recorded gift, or one linked to a donation keyed in by hand, that is then voided, recoded away,
tagged CAF, or given a different amount, date or contact is reported to Sentry once, with the Xero
id and the donation id and no names. Its donation is left for a person to put right. The CAF tag
always wins, even over a hand link.

A contact changed after the member was settled is not stored on the row, so the new contact's
later gifts do not go to the old member.

## Settings

All in `config/freegle.php` under `xero`, read from `.env.background`:
`XERO_CLIENT_ID`, `XERO_CLIENT_SECRET`, `XERO_TENANT_ID`, `XERO_REDIRECT_URI`, `XERO_SCOPES`,
`XERO_DONATION_ACCOUNT_CODES`, `XERO_CAF_TAG`, `XERO_UNIDENTIFIED_TAG`,
`XERO_EXCLUDED_CONTACTS`, `XERO_WRITE_DONATIONS`, `XERO_FIRST_RUN_DAYS` (how far back the
first run reads, default 30) and `XERO_DUPLICATE_WINDOW_DAYS` (default 7).

`xero:import-donations --since=YYYY-MM-DD` re-reads from a date. It only moves the saved
position when it starts at or before it, so a later `--since` cannot skip anything. Xero allows
60 calls a minute; a long read waits when it runs out. The daily limit (1,000 calls for a free
app) fails the run, and the next one starts from the same place.

`xero_bank_transactions` holds the payer's name, address and reference for every gift, members or
not, and nothing deletes them. A member's rows are in their data dump and move when their account
is merged.

## Trying it against Xero's demo company

Xero gives every developer a free demo company. Register a second app with the redirect URI
`http://localhost:<your apiv2 port>/apiv2/xero/callback`, set its id, secret and
`XERO_REDIRECT_URI` in `iznik-batch/.env` (the batch container is not given them from the
top-level `.env`), run `xero:connect`, open the link yourself and
choose the demo company. Set `XERO_DONATION_ACCOUNT_CODES` to one of its income accounts
(`200` is Sales there) and run `xero:import-donations --dry-run --since=2020-01-01`.
