package donations

import (
	"sync"
	"time"
)

// How many payments one member may start an hour. Each payment a member starts gives them a
// client secret that a card can be tried against, so the number is limited. The app makes a new
// payment intent each time the amount on the My Posts slider changes, up to 19 in one sweep, so
// the intent limit leaves room for a member who moves it about. A monthly donation is started
// from fixed amounts, and each one creates a customer, a product and a subscription in Stripe.
const (
	intentsPerHour       = 100
	subscriptionsPerHour = 20
)

// maxTrackedMembers bounds the limiter's memory. Past it, the oldest hours are dropped first and,
// if every entry is current, a new member is let through uncounted rather than refused.
const maxTrackedMembers = 50000

type memberHour struct {
	hour  int64
	count int
}

// hourlyLimiter counts calls per member in fixed clock hours, in memory on this server.
type hourlyLimiter struct {
	mu      sync.Mutex
	limit   int
	counts  map[uint64]*memberHour
	swept   int64
	maxSize int
}

func newHourlyLimiter(limit int) *hourlyLimiter {
	return &hourlyLimiter{limit: limit, counts: map[uint64]*memberHour{}, maxSize: maxTrackedMembers}
}

// allow counts one call for the member and says whether it is within the limit.
func (l *hourlyLimiter) allow(userid uint64, now time.Time) bool {
	hour := now.Unix() / 3600

	l.mu.Lock()
	defer l.mu.Unlock()

	m, ok := l.counts[userid]
	if !ok {
		if len(l.counts) >= l.maxSize && l.swept != hour {
			l.swept = hour
			for id, old := range l.counts {
				if old.hour != hour {
					delete(l.counts, id)
				}
			}
		}
		if len(l.counts) >= l.maxSize {
			return true
		}
		m = &memberHour{hour: hour}
		l.counts[userid] = m
	} else if m.hour != hour {
		m.hour, m.count = hour, 0
	}

	if m.count >= l.limit {
		return false
	}
	m.count++
	return true
}

var (
	intentLimiter       = newHourlyLimiter(intentsPerHour)
	subscriptionLimiter = newHourlyLimiter(subscriptionsPerHour)
)
