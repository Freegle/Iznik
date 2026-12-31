package donations

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	stripe "github.com/stripe/stripe-go/v82"
)

// fakeStripeEvent points the Stripe library at a server that knows one charge.
func fakeStripeEvent(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"id":"evt_1","object":"event","type":"charge.succeeded","livemode":true,"data":{"object":{"id":"ch_1"}}}`)
	}))
	stripe.SetBackend(stripe.APIBackend, stripe.GetBackendWithConfig(stripe.APIBackend, &stripe.BackendConfig{
		URL:               stripe.String(srv.URL),
		MaxNetworkRetries: stripe.Int64(0),
	}))
	t.Setenv("STRIPE_SECRET_KEY", "sk_test_not_real")
	t.Setenv("STRIPE_WEBHOOK_SECRET", "")
	t.Setenv("STRIPE_WEBHOOK_SECRET_TEST", "")
	t.Cleanup(func() {
		stripe.SetBackend(stripe.APIBackend, nil)
		srv.Close()
	})
}

// A donor's payment holds stripeMu while it talks to Stripe. What the webhooks look up neither waits for
// that nor makes a donor wait.
func TestWebhookLookupsDoNotTakeThePaymentLock(t *testing.T) {
	fakeStripeEvent(t)
	stripeMu.Lock()
	defer stripeMu.Unlock()

	lookups := map[string]func() error{
		"event": func() error { _, err := webhookEvent("sk_test_not_real", "evt_1"); return err },
		"customer": func() error {
			_, err := webhookCustomer("sk_test_not_real", "cus_1")
			return err
		},
		"payment": func() error {
			_, err := webhookPaymentIntent("sk_test_not_real", "pi_1")
			return err
		},
	}
	for name, lookup := range lookups {
		done := make(chan error, 1)
		go func() { done <- lookup() }()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("%s: %v", name, err)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: the lookup waited for the payment lock", name)
		}
	}
}

// With every slot taken, a notification is not checked now: the answer makes the provider send it again.
func TestProviderChecksRunAFewAtATime(t *testing.T) {
	fakeStripeEvent(t)
	wait := providerCheckWait
	providerCheckWait = 20 * time.Millisecond
	for i := 0; i < cap(providerChecks); i++ {
		providerChecks <- struct{}{}
	}
	t.Cleanup(func() {
		providerCheckWait = wait
		for len(providerChecks) > 0 {
			<-providerChecks
		}
	})

	if withProviderCheck(func() { t.Error("ran without a slot") }) {
		t.Error("said it had run")
	}
	if _, _, status := trustedStripeEvent([]byte(`{"id":"evt_1","type":"charge.succeeded"}`), ""); status != 500 {
		t.Errorf("Stripe should be asked to send the event again, got status %d", status)
	}
	if _, err := verifyWithPayPal([]byte("txn_id=1")); err == nil {
		t.Error("PayPal should be asked to send the notification again")
	}

	<-providerChecks
	if !withProviderCheck(func() {}) {
		t.Error("a free slot should be used")
	}
}
