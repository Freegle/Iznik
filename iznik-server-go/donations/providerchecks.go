package donations

import (
	"time"

	stripe "github.com/stripe/stripe-go/v82"
	stripecustomer "github.com/stripe/stripe-go/v82/customer"
	stripeevent "github.com/stripe/stripe-go/v82/event"
	"github.com/stripe/stripe-go/v82/paymentintent"
)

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

// What the webhooks look up at Stripe goes through a client with its own key, not stripe.Key under
// stripeMu: donors' payments wait for that lock, and a request to Stripe can take over a minute.

func webhookEvent(key, id string) (*stripe.Event, error) {
	return stripeevent.Client{B: stripe.GetBackend(stripe.APIBackend), Key: key}.Get(id, nil)
}

func webhookCustomer(key, id string) (*stripe.Customer, error) {
	return stripecustomer.Client{B: stripe.GetBackend(stripe.APIBackend), Key: key}.Get(id, nil)
}

func webhookPaymentIntent(key, id string) (*stripe.PaymentIntent, error) {
	return paymentintent.Client{B: stripe.GetBackend(stripe.APIBackend), Key: key}.Get(id, nil)
}
