// Package loginbackoff holds back repeated failed logins, wherever a password or key is checked.
package loginbackoff

import (
	"fmt"
	"net/netip"
	"sync"
	"time"

	"github.com/freegle/iznik-server-go/misc"
	"github.com/gofiber/fiber/v2"
)

// After repeated failed logins the next attempt has to wait, and the wait doubles with each further
// failure. That makes guessing a password slow without locking anyone out for good: the longest wait
// is loginBackoffMaxWait, and a member who is stuck can still use "Forgot password", a login link or
// a social login, none of which are held back by a wrong password.
//
// Password failures are counted twice, against the member being tried and against the address
// trying. Login link failures are counted against the address only (see handleLinkLogin). The
// member count stops many addresses guessing at one member; the address count stops one address
// trying one password on many members. An address gets more room than a member because a school
// or library is many members behind one address.
//
// The refusal is a 403, like a wrong password, not a 429: the website and the apps already out
// there retry a 429 by themselves for minutes and then show nothing, and they show a 403's status
// text to the member as it is.
//
// The counts are held in memory, like the client log limiter. They are lost on a restart and are
// not shared between API processes, so with N processes a guesser gets N times the allowance. That
// is still a few guesses an hour instead of thousands.
const (
	loginBackoffAccountFree = 5
	loginBackoffAddressFree = 20
	loginBackoffFirstWait   = 30 * time.Second
	loginBackoffMaxWait     = 15 * time.Minute
	// A count is forgotten once this long has passed with no further failure.
	loginBackoffForget = time.Hour
	// Bounds the table however many accounts or addresses are thrown at it.
	loginBackoffMaxKeys = 50000

	// RetLoginBackoff is the ret value of a login refused because of earlier failures.
	RetLoginBackoff = 13
)

type loginFailures struct {
	count     int
	first     time.Time
	last      time.Time
	notBefore time.Time
}

type loginBackoff struct {
	mu        sync.Mutex
	keys      map[string]*loginFailures
	maxKeys   int
	lastSweep time.Time
	now       func() time.Time
	// waitAfter is how long the next attempt waits after the count-th one; forget is how long a
	// count lasts with nothing added to it.
	waitAfter func(count int, free int) time.Duration
	forget    time.Duration
	// fromFirst makes forget run from the first attempt in the count instead of the last, so the
	// count is a fixed window rather than one that each attempt keeps open.
	fromFirst bool
}

func newLoginBackoff() *loginBackoff {
	return &loginBackoff{keys: map[string]*loginFailures{}, maxKeys: loginBackoffMaxKeys, now: time.Now,
		waitAfter: loginBackoffWait, forget: loginBackoffForget}
}

var defaultLoginBackoff = newLoginBackoff()

// Mails a member asks for themselves (a Forgot password link, an unsubscribe link, an address
// check) are sent at most mailSendsFree times in mailSendsWindow for one member or one address.
// More than one is allowed because a first mail can be slow and a member may ask again.
const (
	mailSendsFree   = 3
	mailSendsWindow = 10 * time.Minute
)

func newMailSends() *loginBackoff {
	b := newLoginBackoff()
	b.waitAfter = func(count int, free int) time.Duration {
		if count >= free {
			return mailSendsWindow
		}
		return 0
	}
	b.forget = mailSendsWindow
	b.fromFirst = true
	return b
}

var defaultMailSends = newMailSends()

// MailAllowed says whether a mail of this kind may be sent now to all of keys (a member, an
// address), and counts it against each when it may. The caller gives the same answer either way,
// so that nobody can tell from it whether a mail went.
func MailAllowed(kind string, keys ...string) bool {
	for _, k := range keys {
		if defaultMailSends.wait(kind+":"+k) > 0 {
			return false
		}
	}
	for _, k := range keys {
		defaultMailSends.fail(kind+":"+k, mailSendsFree)
	}
	return true
}

// Reset forgets every count. For tests.
func Reset() {
	for _, b := range []*loginBackoff{defaultLoginBackoff, defaultMailSends} {
		b.mu.Lock()
		b.keys = map[string]*loginFailures{}
		b.mu.Unlock()
	}
}

// loginBackoffWait is how long the next attempt waits after the count-th failure in a row, given
// free failures that cost nothing.
func loginBackoffWait(count int, free int) time.Duration {
	over := count - free
	if over <= 0 {
		return 0
	}
	wait := loginBackoffFirstWait
	for i := 1; i < over; i++ {
		wait *= 2
		if wait >= loginBackoffMaxWait {
			return loginBackoffMaxWait
		}
	}
	return wait
}

// wait returns how long key still has to wait before another attempt, or zero.
func (b *loginBackoff) wait(key string) time.Duration {
	if key == "" {
		return 0
	}
	now := b.now()

	b.mu.Lock()
	defer b.mu.Unlock()

	f, ok := b.keys[key]
	if !ok {
		return 0
	}
	if b.expired(f, now) {
		delete(b.keys, key)
		return 0
	}
	if f.notBefore.After(now) {
		return f.notBefore.Sub(now)
	}
	return 0
}

// fail records one failed attempt for key.
func (b *loginBackoff) fail(key string, free int) {
	if key == "" {
		return
	}
	now := b.now()

	b.mu.Lock()
	defer b.mu.Unlock()

	f, ok := b.keys[key]
	if ok && b.expired(f, now) {
		f.count = 0
	}
	if !ok {
		if len(b.keys) >= b.maxKeys && now.Sub(b.lastSweep) >= time.Minute {
			// Drop counts that have run their course. At most one scan a minute, so a full
			// table cannot make every new key pay for a walk under the lock.
			b.lastSweep = now
			for k, old := range b.keys {
				if b.expired(old, now) {
					delete(b.keys, k)
				}
			}
		}
		if len(b.keys) >= b.maxKeys && b.lastSweep.Equal(now) {
			// Still full after the sweep: drop the single failures, so a flood of them cannot crowd
			// out the keys that matter. A count that is part way to a wait is kept.
			for k, old := range b.keys {
				if old.count <= 1 && !old.notBefore.After(now) {
					delete(b.keys, k)
				}
			}
		}
		if len(b.keys) >= b.maxKeys {
			// Full of counts that are waiting or part way there. Leave this one uncounted rather
			// than grow without bound.
			return
		}
		f = &loginFailures{}
		b.keys[key] = f
	}
	if f.count == 0 {
		f.first = now
	}
	f.count++
	f.last = now
	if b.fromFirst {
		f.notBefore = time.Time{}
		if b.waitAfter(f.count, free) > 0 {
			f.notBefore = f.first.Add(b.forget)
		}
	} else {
		f.notBefore = now.Add(b.waitAfter(f.count, free))
	}
}

// expired says whether f's count has run its course and should be forgotten.
func (b *loginBackoff) expired(f *loginFailures, now time.Time) bool {
	from := f.last
	if b.fromFirst {
		from = f.first
	}
	return now.Sub(from) >= b.forget
}

// clear forgets key, after a successful login.
func (b *loginBackoff) clear(key string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.keys, key)
}

// UserKey is the count for the member a login is trying.
func UserKey(uid uint64) string {
	return fmt.Sprintf("user:%d", uid)
}

// AddressKey is the count for the address making the attempt, or "" when it is not counted.
// Only a public address is counted. Anything else is a proxy or an internal caller, never one
// client: if haproxy ever stopped passing X-Real-IP, every member would arrive from the proxy's
// private address, and counting that would hold back everyone because of one guesser.
func AddressKey(c *fiber.Ctx) string {
	addr, err := netip.ParseAddr(misc.ClientAddress(c))
	if err != nil {
		return ""
	}
	addr = addr.Unmap()
	if !addr.IsGlobalUnicast() || addr.IsPrivate() {
		return ""
	}
	if addr.Is6() {
		// One IPv6 customer has a whole /64 to pick addresses from, so that is what is counted.
		if prefix, err := addr.Prefix(64); err == nil {
			return "addr:" + prefix.String()
		}
	}
	return "addr:" + addr.String()
}

// HeldBack answers the request with a refusal when the member (accountKey, or "" when not yet
// known) or the address has to wait, and reports whether it did. A refused attempt is not itself
// counted as a failure, so waiting out the time always works.
func HeldBack(c *fiber.Ctx, accountKey string) (bool, error) {
	wait := heldFor(c, accountKey)
	if wait <= 0 {
		return false, nil
	}

	seconds := int((wait + time.Second - 1) / time.Second)
	c.Set(fiber.HeaderRetryAfter, fmt.Sprint(seconds))

	return true, c.Status(fiber.StatusForbidden).JSON(fiber.Map{
		"ret":        RetLoginBackoff,
		"status":     "Too many failed attempts. Please wait " + loginWaitWords(seconds) + " and try again, or use Forgot password.",
		"retryafter": seconds,
	})
}

// IsHeld says whether the member (accountKey) or the address has to wait, without answering the
// request, for callers that refuse in their own words.
func IsHeld(c *fiber.Ctx, accountKey string) bool {
	return heldFor(c, accountKey) > 0
}

func heldFor(c *fiber.Ctx, accountKey string) time.Duration {
	wait := defaultLoginBackoff.wait(accountKey)
	if w := defaultLoginBackoff.wait(AddressKey(c)); w > wait {
		wait = w
	}
	return wait
}

// loginWaitWords says a wait in the words a member reads: seconds under a minute, else whole minutes
// rounded up.
func loginWaitWords(seconds int) string {
	if seconds < 60 {
		if seconds == 1 {
			return "1 second"
		}
		return fmt.Sprintf("%d seconds", seconds)
	}
	minutes := (seconds + 59) / 60
	if minutes == 1 {
		return "1 minute"
	}
	return fmt.Sprintf("%d minutes", minutes)
}

// Failed counts a failed attempt against the member, when there is one, and the address.
func Failed(c *fiber.Ctx, accountKey string) {
	defaultLoginBackoff.fail(accountKey, loginBackoffAccountFree)
	defaultLoginBackoff.fail(AddressKey(c), loginBackoffAddressFree)
}

// Succeeded forgets the member's failures. The address keeps its count: one member getting in
// does not vouch for everything else that address has tried.
func Succeeded(accountKey string) {
	defaultLoginBackoff.clear(accountKey)
}
