package roadblur

import (
	"fmt"
	"testing"
)

func cleanState(t *testing.T) {
	t.Helper()
	ResetRoutingBreaker()
	t.Cleanup(ResetRoutingBreaker)
}

func TestCovRoutingURL(t *testing.T) {
	tests := []struct {
		name, env, want string
	}{
		{"set", "http://example.test:1234", "http://example.test:1234"},
		{"unset", "", "http://spatial:8194"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("ROUTING_EVAL_URL", tc.env)
			if got := RoutingURL(); got != tc.want {
				t.Fatalf("got %q want %q", got, tc.want)
			}
		})
	}
}

func TestCovBreakerLifecycle(t *testing.T) {
	cleanState(t)
	if !RoutingHealthy() {
		t.Fatal("should be healthy by default")
	}
	MarkRoutingFailure()
	if RoutingHealthy() {
		t.Fatal("should be unhealthy within cooldown")
	}
	ResetRoutingBreaker()
	if !RoutingHealthy() {
		t.Fatal("should be healthy after reset")
	}
}

func TestCovMarkRoutingFailureForTable(t *testing.T) {
	tests := []struct {
		status int
		opens  bool
	}{
		{400, false}, {401, false}, {404, false},
		{500, true}, {501, false}, {502, true}, {503, false},
	}
	for _, tc := range tests {
		t.Run(fmt.Sprint(tc.status), func(t *testing.T) {
			cleanState(t)
			MarkRoutingFailureFor(tc.status)
			if RoutingHealthy() == tc.opens {
				t.Fatalf("status %d: opens=%v but healthy=%v", tc.status, tc.opens, RoutingHealthy())
			}
		})
	}
}
