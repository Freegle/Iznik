package donations

import "time"

// Anybody can post to the PayPal and Stripe webhooks, and checking a notification is a request to the
// provider. So only a few are checked at once, on each server. One that finds no free slot in time is
// answered 500, and the provider sends it again.
var (
	providerChecks    = make(chan struct{}, 5)
	providerCheckWait = 10 * time.Second
)

// withProviderCheck runs check in one of the slots. It returns false, without running it, when none
// came free in time.
func withProviderCheck(check func()) bool {
	timer := time.NewTimer(providerCheckWait)
	defer timer.Stop()

	select {
	case providerChecks <- struct{}{}:
		defer func() { <-providerChecks }()
		check()
		return true
	case <-timer.C:
		return false
	}
}
