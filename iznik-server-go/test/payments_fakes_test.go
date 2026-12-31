package test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	stripe "github.com/stripe/stripe-go/v82"
)

// fakeStripeEvents holds the events the fake Stripe API knows, by event id. makeChargeEvent adds
// every event it builds, so a webhook test can fetch the event back as the live webhook does.
var fakeStripeEvents sync.Map

func registerStripeEvent(body []byte) {
	var e struct {
		ID string `json:"id"`
	}
	if json.Unmarshal(body, &e) == nil && e.ID != "" {
		fakeStripeEvents.Store(e.ID, body)
	}
}

// fakeStripe is a stand-in for the Stripe API. Set down to make every call fail with a 500.
type fakeStripe struct {
	mu   sync.Mutex
	down bool
	gets []string
}

func (f *fakeStripe) setDown(down bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.down = down
}

func (f *fakeStripe) eventGets() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string{}, f.gets...)
}

// useFakeStripe points the Stripe library at a local fake for the rest of the test and gives the
// API a key, so the webhook can look events up. Events it does not know answer 404, as Stripe does.
func useFakeStripe(t *testing.T) *fakeStripe {
	f := &fakeStripe{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		down := f.down
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if down {
			w.WriteHeader(http.StatusInternalServerError)
			io.WriteString(w, `{"error":{"type":"api_error","message":"unavailable"}}`)
			return
		}
		if r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v1/events/") {
			id := strings.TrimPrefix(r.URL.Path, "/v1/events/")
			f.mu.Lock()
			f.gets = append(f.gets, id)
			f.mu.Unlock()
			if body, ok := fakeStripeEvents.Load(id); ok {
				w.Write(body.([]byte))
				return
			}
		}
		w.WriteHeader(http.StatusNotFound)
		io.WriteString(w, `{"error":{"type":"invalid_request_error","code":"resource_missing","message":"No such object"}}`)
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
	return f
}

// fakePayPal stands in for PayPal's IPN check. answer is what it replies; empty means it is down.
type fakePayPal struct {
	mu     sync.Mutex
	answer string
	bodies []string
}

func (f *fakePayPal) received() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string{}, f.bodies...)
}

// usePayPalVerifier points the IPN handler at a local fake of PayPal's check for the rest of the test.
func usePayPalVerifier(t *testing.T, answer string) *fakePayPal {
	f := &fakePayPal{answer: answer}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.bodies = append(f.bodies, string(body))
		answer := f.answer
		f.mu.Unlock()
		if answer == "" {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		io.WriteString(w, answer)
	}))
	t.Setenv("PAYPAL_IPN_VERIFY_URL", srv.URL)
	t.Cleanup(srv.Close)
	return f
}
