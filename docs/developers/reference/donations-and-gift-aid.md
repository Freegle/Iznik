---
last_reviewed: 2026-12-31
owner: Freegle dev team
covers:
  - iznik-nuxt3/composables/useMe.js
  - iznik-nuxt3/modtools/components/ModSupportUser.vue
  - iznik-nuxt3/modtools/pages/giftaid.vue
  - iznik-nuxt3/modtools/components/ModGiftAidNoResponse.vue
  - iznik-nuxt3/modtools/components/ModGiftAid.vue
  - iznik-nuxt3/api/GiftAidAPI.js
  - iznik-server-go/donations/**
  - iznik-server-go/user/user.go
  - iznik-batch/app/Services/DonationService.php
  - iznik-batch/app/Services/GiftAidClaimService.php
  - iznik-batch/app/Services/DonationThankPrepService.php
  - iznik-batch/resources/views/emails/mjml/donation/thank-prep.blade.php
  - iznik-batch/app/Services/PaypalDownloadService.php
  - iznik-batch/app/Console/Commands/Donation/**
  - iznik-batch/app/Console/Commands/Mail/SendAdminCommand.php
  - iznik-nuxt3/pages/marketing-optout.vue
---

# Donations and Gift Aid

Freegle is a registered charity. Members donate; the charity claims Gift Aid on the
donations of UK taxpayers who have said it may. This page covers how money is taken,
recorded and claimed. It does not cover the charity's finances, which are not documented
in this repository.

**Gift Aid**, in plain terms: if a UK taxpayer donates and confirms they are a taxpayer,
the charity can claim back the basic-rate tax already paid on that money from HMRC, adding
25p to every pound at no cost to the donor. To claim it we need the donor's name and the
first line and postcode of their home address, and a declaration from them.

## Taking the money

| Route | Where the code is |
|---|---|
| Card, one-off | `iznik-server-go/donations/stripe.go` - `POST /stripecreateintent` |
| Card, monthly | `POST /stripecreatesubscription` |
| Confirmation from Stripe | `iznik-server-go/donations/stripeipn.go` - `POST /stripeipn` |
| PayPal | `iznik-server-go/donations/paypalipn.go`, plus a nightly reconciliation download (`PaypalDownloadService`) |

The Stripe webhook handles **`charge.succeeded` only**. That is deliberate and worth
knowing: other Stripe event types are ignored, so if a donation is missing from the
database, check which event Stripe actually sent before looking for a bug in our code.

When `STRIPE_WEBHOOK_SECRET` (live) or `STRIPE_WEBHOOK_SECRET_TEST` (test) is set, the webhook
checks the `Stripe-Signature` header and refuses an event with a missing or wrong signature.
With neither set it does not use what was posted: it fetches the event from Stripe by its id with
`STRIPE_SECRET_KEY` and uses Stripe's copy. Only a `charge.succeeded` event is looked up, because
nothing is done with the others. An id Stripe does not know is refused; when Stripe
cannot be reached the webhook answers 500 and Stripe sends the event again. A test-mode event
(`livemode` false) is only recorded when it was signed with the test secret, so that secret
belongs on test set-ups, never on live.

A member may start 100 one-off payments and 20 monthly ones an hour (`donations/createlimit.go`),
counted in memory on each API server. The app starts a one-off payment a second after the amount
on the My Posts slider stops changing, and a monthly one only when the member presses pay
(`components/StripeDonate.vue`). Past the limit the routes answer 429, and the app tells the member
to try again later. On the website a monthly ask that cannot be set up shows the PayPal button instead.

Every PayPal IPN is sent back to PayPal, byte for byte after `cmd=_notify-validate`, before
anything is stored. `VERIFIED` carries on. `INVALID` is answered 200, stored nowhere, and logged as
an error with the `txn_id` (and sent to Sentry) so that a genuine one can be added by hand. When
PayPal cannot be reached the handler answers 500 and PayPal resends for up to four days. With
`PAYPAL_RECEIVER_EMAIL` set, a payment to any other PayPal account is not stored, and is reported to
Sentry in the same way. Take the address from `receiver_email` in the API's log of recent notifications.
An instant payment is stored when it arrives, even marked `Pending`: every PayPal gift made on the
website arrives like that, PayPal completes it within moments, and no second IPN comes. An uncleared
eCheque (`Pending` with `payment_type=echeck`) is not stored; PayPal sends another IPN when it clears.
Refunds and reversals (`Refunded`, `Reversed`, `Canceled_Reversal`) are stored
as before, as a row of their own with the amount PayPal gives, negative for a refund. The
currency is not checked: `mc_gross` is stored as it comes. The four-hourly download
(`PaypalDownloadService`) stores only transactions whose `L_STATUS` is `Completed`, and never a
refund or other amount of zero or less.

At most five notifications are checked with PayPal or Stripe at once on each API server
(`donations/providerchecks.go`). One that finds no free slot within 10 seconds is answered 500 and
sent again.

PayPal resends an IPN until it gets a 200. The handler acknowledges a `txn_id` that is
already in `users_donations` without touching it, so a resend never records a donation twice.

Donations made through PayPal Giving Fund, eBay sellers' included, come from the Housekeeper Chrome
plugin (its own repository, `freegle-housekeeper`). Once a day it fetches the list from PayPal, which
has no API for it, and sends it to `POST /donations/bulk`. That takes one copy of each, by its
transaction number, so the same three months are sent every day. The answer counts what was `inserted`,
`updated` and `skipped` (not a donation we record, or nothing to change), and what `failed`: a date we
cannot read, or a row the database turned down. The plugin reports a run with any `failed` as a failure.
A donation keeps the member it is linked to when it is sent again and no longer finds one. The date
stored is the day of the gift, not the day PayPal paid it out. The monthly payouts themselves reach us
as ordinary PayPal payments and are left out of the totals (`DONATIONS_EXCLUDE`).

`PUT /donations` with an amount of 0 gives the Supporter badge. A Gift Aid volunteer may record
one for anyone, on the date they give; any other member only for themselves, and it is dated now
whatever date was sent (`pages/JustGivingThankYou.vue` is that caller).

Donations land in `users_donations`. Asks (the prompts we show) are recorded separately in
`users_donations_asks`, so how often we ask can be measured against what we raise. What
appears in email is described in
[donation-asks-in-email.md](donation-asks-in-email.md).

## The end-to-end picture

```mermaid
flowchart LR
    A[Member donates<br/>Stripe or PayPal] --> B[IPN/webhook<br/>Go API]
    B --> C[(users_donations)]
    P[donations:paypal-download<br/>every 4h, IPN misses] --> C
    X[Bank, cheque<br/>recorded in ModTools] --> C
    Y[PayPal Giving Fund, eBay for Charity<br/>Housekeeper plugin, daily] --> C
    C --> D[donations:update-ads-target<br/>ads off once the day's target is met]
    C --> E[donations:thank<br/>thank-you mail, daily]
    C --> E2[donations:thank-prep<br/>one card per gift needing a personal reply]
    C --> E3[donations:summary<br/>hourly running total]
    C --> F[donations:update-giftaid<br/>every 10 min: match, chase]
    F --> G[(giftaid)]
    G --> H[donations:giftaid-claim<br/>CSV for HMRC]
```

There is also a drawn overview of the donor journey, including the people's steps and the
bank flow agreed with the finance team in May 2026 that is not yet built:
[freegle-donor-process.html](../../freegle-donor-process.html).

## Gift Aid

`GiftAidClaimService` (`iznik-batch/app/Services/GiftAidClaimService.php`) does the work,
driven by `donations:giftaid-claim` and `donations:update-giftaid`.

- **`GIFT_AID_EARLIEST_DATE = '2016-04-06'`** - claims cannot reach back further than this,
  so any date arithmetic must clamp to it.
- `identifyPostcodes()` and `identifyHouseNumbers()` recover the address parts HMRC
  requires from what the member has already given us, falling back to saved addresses.
- `identifyGiftAidedDonations()` matches donations to declarations.
- `generateClaim()` writes the **CSV in HMRC's required format**. HMRC rejects the whole
  file on a formatting error, so it is generated, never hand-edited, and there is a
  `--dry-run`.
- `sendGiftAidChaseUps()` emails members who donated and have not yet made a declaration.
- Names go into the claim file, which is opened in a spreadsheet. `SetGiftAid` and `EditGiftAid`
  refuse a name starting with `=`, `+`, `-`, `@`, a tab or a carriage return, which a spreadsheet
  reads as a formula. The review card in ModTools (`ModGiftAid.vue`) shows the full name when the
  first and last names are empty, and will not let such a name through. The file itself is
  not changed: a quote added there would end up in what is copied into HMRC's sheet.
- `splitName()` exists because HMRC wants first and last name separately and members type
  a single name field. It is a heuristic; the `firstname`/`lastname` columns on `giftaid`
  were added so a corrected split can be stored.

Claims are submitted to HMRC by a person, not by this code. Who does that is in
[../../getting-started/who-does-what.md](../../getting-started/who-does-what.md).

## Thanking donors

`donations:thank` and `donations:thank-prep` send thank-you mail; `thanked` on
`users_donations` stops anyone being thanked twice. A separate daily summary
(`donations:summary`) reports the day's takings to the people who need to see it.

## Three answers: given, declined, no response

A donor's Gift Aid answer is one of three things, and the records keep them apart:

| Answer | Where it is recorded |
|---|---|
| Consent given | a `giftaid` row with a period other than `Declined` |
| Consent declined | a `giftaid` row with period `Declined` |
| Asked, no response | no answer in `giftaid`, and one or more rows in `giftaid_asks` |

A `giftaid` row that was given up in review (deleted, and not `Declined`) is not an answer.

- **`giftaid_asks`** has one row per time we asked and heard nothing, so a donor can have many.
  `askedby` is the volunteer who asked, or NULL for the chase-up mail, which writes a row each
  time it sends (`sendGiftAidChaseUps`). The migration backfilled each donor's first
  `users_donations.giftaidchaseup` as one row.
- **`giftaid.recordedby`** is the volunteer who recorded an answer for the donor. It is NULL when
  the donor filled in the form themselves, and the donor's own declaration or withdrawal clears it.
  A donor's own `GET /giftaid` leaves it out.
- **`POST /giftaid/record`** (Gift Aid permission) takes `{userid, outcome}`. `Declined` writes or
  replaces the declaration as Declined, dated now and keeping any name and address already there.
  `NoResponse` adds an ask, and answers 409 once the donor has answered. Volunteers used to sign in
  as the donor to decline; this replaces that.
- **`GET /giftaid?noresponse=true`** lists donors with asks and no answer, with the number of asks,
  the latest, who made it, and what they have given. The ModTools page shows it
  (`ModGiftAidNoResponse.vue`), with the buttons that call `POST /giftaid/record`.

The Gift Aid status on each thank-prep card follows the same three answers: Active, Just declared,
On file: Declined (with "recorded by a volunteer" when `recordedby` is set), and, with no
declaration, "Asked on <date>, no reply" or "Asked 3 times, last on <date>, no reply" from
`giftaid_asks`, otherwise "Never asked / not on file".

## Donors who ask not to be asked

Anyone who has ever donated (`me.donated`, the latest `users_donations` timestamp) gets a
**Donation requests** switch in Settings (`components/settings/OtherSettingsSection.vue`).
Turning it off sets `users.settings.nodonationasks = true`, and the opt-out lasts a year.
The server owns the end date, `users.settings.nodonationasksuntil` (UTC, RFC 3339): settings saves
go through `applyDonationAskLapse` in `iznik-server-go/user/donationasks.go`, which dates a new
opt-out a year ahead, keeps the date of a running one (clients send the whole settings object on
unrelated saves), clears it when asks go back on, and lets a lapsed opt-out lapse when a client
echoes it back with its old date. Every reader treats a passed date as lapsed: `DonationAsksPaused`
in Go, `User::settingsAllowDonationAsks` in batch and `composables/useDonationAsks.js` on the
client. An opt-out with no date predates the lapse and still holds. The daily
`donations:lapse-optouts` command dates those a year from its run, and switches off the ones
whose date has passed, so app builds that read only the switch catch up. Settings shows "We won't
ask you to donate until <date>" while one runs. Support can see and change the
same switch in the ModTools support view (`ModSupportUser.vue`), which saves through
`PATCH /user`. Support needs to know whether the member has donated to show it, but the
donation list needs Gift Aid permission, and Admin or Support who do not moderate the member's
communities do not get their full settings. So `GET /user/:id` also returns two yes/no fields to
Admin and Support (and to the member themselves): `donor` and `nodonationasks`, which is false
once the opt-out has lapsed, plus `nodonationasksuntil` while it runs. No amounts, donation dates
or other settings go with them. The switch is shown to people who have never donated only if the flag is
already set, so it cannot be left stranded.

The flag stops every ask:

- **On the site:** `useMe().askForDonations` is false, and every ask checks it: the
  post-outcome modal (`useDonationAskModal`), the My Posts ask, the group birthday modal, the
  donate banner in ad slots, "Hate ads? Donate", and the "please donate £1" after adding an
  event or volunteering opportunity.
- **By email:** `User::wantsDonationAsks()` is false. The ask email
  (`DonationService::askForDonations`), the birthday appeal and Newsletter ADMINs
  (`SendAdminCommand`) skip the member, and the
  digest, chat notification and volunteering digest get a null `donateUrl`, which leaves out
  every donate button. See [Donation asks in email](donation-asks-in-email.md).

Links to `/donate` in footers and menus stay; they are not asks.

## Marketing consent

Fundraising and newsletter email needs the member's yes, held in `users.marketingconsent`
(default 0). The server owns it.

- **Giving it at sign-up or login.** The box under the form (`LoginModal.vue`) starts ticked
  the first time the form is shown, and the member can untick it. `marketingConsentTicked` in the
  misc store holds it (null until the form is shown, and not persisted), and the next `fetchUser`
  in `stores/auth.js` saves a tick. A member who never sees the form is not opted in. The box can
  only give consent; it never withdraws it.
- **Changing it.** **Freegle updates** in Settings (`OtherSettingsSection.vue`) shows and saves the
  server value. The opt-out link in a Newsletter ADMIN (`pages/marketing-optout.vue`) sets it
  to 0, and `relevantallowed` to 0 as well. A link that names no member, as in a moderator's test
  copy, points to email settings instead.
- **Other places that set it.** Microvolunteering and the Gift Aid form, from their own wording.
- **Readers.** The birthday appeal (`BirthdayService`) and Newsletter ADMINs
  (`SendAdminCommand`). A Newsletter ADMIN also skips members with donation requests off, and
  memberships that Rippling or TrashNothing made (`memberships.rippled`, `memberships.implicit`).
  Essential ADMINs ignore all three.

## Things to be careful about

- **Never test against live payment credentials.** Stripe and PayPal both have test modes.
- **`correctUserIdInDonations()` exists because donations can arrive without a matching
  member** (a donor pays from an address we do not know). Do not assume every row in
  `users_donations` has a valid `userid`.
- Some payers are deliberately excluded from the ads target calculation
  (`getExcludedPayersCondition`), so totals in the database and totals in that job will not
  always agree.

## Finding a donor from the support search

The ModTools support user search (`GET /api/user/search`, Admin and Support only) also finds
people through donation and Gift Aid data, and says why each result matched:

- An email matches `users_donations.Payer`, so a donor who paid with an address that is not on
  their account can still be found (`donation_payer`).
- A UK postcode or district matches the member's last location (`postcode`) and the Gift Aid
  declaration postcode (`giftaid_postcode`).

This is personal data and stays in the support-only endpoint. Ordinary moderators get a 403.
