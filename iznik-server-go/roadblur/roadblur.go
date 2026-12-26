// Package roadblur says where the routing server is, and whether it is worth asking. Every caller of the routing
// server shares it. It blurs nothing: see utils.ShownPoint.
package roadblur

import (
	"net/http"
	"os"
	"sync/atomic"
	"time"
)

// RoutingURL is the single owner of "where is the routing server" for apiv2
// (deliberately NO SPATIAL_KNN_URL fallback: that variable points at the KNN
// index service, which does not serve drive metrics).
func RoutingURL() string {
	if u := os.Getenv("ROUTING_EVAL_URL"); u != "" {
		return u
	}
	return "http://spatial:8194"
}

// Circuit breaker for the routing server, shared by every road-metrics
// caller in this process.
// After a failed call, further routing requests are skipped for a cooldown
// and everything falls back to crow-flies immediately - a down
// routing server must cost each hot request ZERO added latency, not one
// 3-second timeout per call site.
var routingDownUntil atomic.Int64

const routingCooldown = 30 * time.Second

// RoutingHealthy reports whether routing calls should be attempted.
func RoutingHealthy() bool {
	return time.Now().UnixNano() >= routingDownUntil.Load()
}

// MarkRoutingFailure starts the cooldown after a failed routing call.
func MarkRoutingFailure() {
	routingDownUntil.Store(time.Now().Add(routingCooldown).UnixNano())
}

// MarkRoutingFailureFor applies the ONE rule every routing client shares for a
// non-200 answer: only a server-side fault may open the breaker. 501 = this
// server has no reach engine (dev, CI, a node before the artifacts deploy) -
// a permanent, answered shape, not an outage; 503 = a configured engine could
// not answer THIS request, and the server that said so is up; any 4xx = this
// request's fault. None of those says routing is down, and opening the
// breaker on them is how an engine-less environment came to refuse every
// unread badge for 30 seconds after each feed load (2026-09-05).
func MarkRoutingFailureFor(status int) {
	if status >= 500 && status != http.StatusNotImplemented && status != http.StatusServiceUnavailable {
		MarkRoutingFailure()
	}
}

// ResetRoutingBreaker clears the routing-failure cooldown. Tests only: a
// deliberately-failed call in one test must not open the breaker for the next.
func ResetRoutingBreaker() {
	routingDownUntil.Store(0)
}
