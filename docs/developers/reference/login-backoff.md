---
last_reviewed: 2026-12-31
owner: Freegle dev team
covers:
  - iznik-server-go/loginbackoff/loginbackoff.go
  - iznik-server-go/loginbackoff/loginbackoff_test.go
  - iznik-server-go/test/login_backoff_test.go
---

# Waiting after failed logins

After repeated failed logins the next attempt has to wait, and the wait doubles with each further
failure. It makes guessing a password slow. Nobody is locked out for good.

The code is `iznik-server-go/loginbackoff/loginbackoff.go`. The numbers below are constants there.
It is used by password login and link login (`session/session.go`) and by signing up with an
address that already has an account and its password, which signs in (`PutUser` in `user/user.go`).

## What is counted

A failed login is a wrong password (at login or at signup), an email address we do not know, a
wrong link key, or a link login for a member id that does not exist. Each one is counted against
the address. A wrong password is also counted against the member; a link failure is not, because
a link key is long and random, and counting it against the member would let anybody keep a member
out, Forgot password link included, by sending wrong keys:

| Counted against | Failures that cost nothing | Why |
|---|---|---|
| The member being tried. All of a member's email addresses share one count. | 5 | Stops many addresses guessing at one member. |
| The address trying. For IPv6 that is the /64, since one customer can pick any address in it. | 20 | Stops one address trying one password on many members. A school or library is many members behind one address, so it gets more room. |

Past the free failures, the next attempt waits 30 seconds. Each further failure doubles the wait,
up to 15 minutes. A count is forgotten an hour after its last failure. A successful login forgets
the member's count, and leaves the address's count alone.

## What a held login gets

HTTP 403, a `Retry-After` header, and a body with `ret: 13`, `retryafter` in seconds and a
`status` the login box shows as it is:

> Too many failed attempts. Please wait 30 seconds and try again, or use Forgot password.

It is a 403, like a wrong password, and not a 429. The website and the app builds already
released retry a 429 by themselves for minutes (`iznik-nuxt3/composables/useFetchRetry.js`) and
then show nothing, where they show a 403's `status` to the member.

A signup that is held gets the ordinary answer for an address in use (409), so the signup form
is unchanged.

The check comes before the password is looked at, so the right password is held too. Otherwise a
guesser could tell a right guess from a wrong one. A held attempt is not itself counted, so
waiting always works.

## What is not held

- "Forgot password", and login with Google, Facebook or Apple. A member who is stuck has those.
- A right link key. A held address waits only for a further wrong key.
- An address that is not public. The address comes from `misc.ClientAddress` (the `X-Real-IP`
  header haproxy sets, believed only from the addresses in `TRUSTED_PROXY_ADDRESSES` when that is
  set). A private address is a proxy or an internal caller, never one client. If
  haproxy ever stopped passing the header, every member would arrive from the proxy's address, and
  counting that would hold everyone back because of one guesser.

## Limits to know about

- Two logins sent at the same moment are both checked before either failure is counted, so a
  burst gets a few more tries than the table says.
- The table of counts is bounded. When it is full it drops counts over an hour old, then single
  failures, and after that leaves new keys uncounted until there is room.
- The counts are in memory. A restart of the API forgets them, and API processes do not share
  them, so with N processes a guesser gets N times the allowance.
- Someone who knows a member's email address can make that member wait, for up to 15 minutes at a
  time, by failing on purpose. The member can still use "Forgot password" or a social login.

## Mails a member asks for

The same package limits the mails anybody can ask Freegle to send to a member: the Forgot
password link, the unsubscribe link and the check for a new email address (`MailAllowed`). Each
goes at most three times in ten minutes for one member, and the address check also at most three
times for one address. More than one is allowed because a first mail can be slow and the member
may ask again. A request past the limit gets the same answer as one that sent a mail. The counts
are in memory, like the login counts.
