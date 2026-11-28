package rippling

import (
	"context"
	"testing"
	"time"

	"github.com/getsentry/sentry-go"
	"github.com/stretchr/testify/assert"
)

type reportRecorder struct{ events []*sentry.Event }

func (r *reportRecorder) Configure(sentry.ClientOptions)        {}
func (r *reportRecorder) SendEvent(e *sentry.Event)             { r.events = append(r.events, e) }
func (r *reportRecorder) Flush(time.Duration) bool              { return true }
func (r *reportRecorder) FlushWithContext(context.Context) bool { return true }
func (r *reportRecorder) Close()                                {}

func recordSentry(t *testing.T) *reportRecorder {
	rec := &reportRecorder{}
	client, err := sentry.NewClient(sentry.ClientOptions{Transport: rec})
	assert.NoError(t, err)
	hub := sentry.CurrentHub()
	old := hub.Client()
	hub.BindClient(client)
	resetReachAlerts()
	t.Cleanup(func() {
		hub.BindClient(old)
		resetReachAlerts()
		reachNow = time.Now
	})
	return rec
}

func resetReachAlerts() {
	reachAlertMu.Lock()
	reachAlertLast = time.Time{}
	reachOutageSince = time.Time{}
	reachLastFailure = time.Time{}
	reachAlertMu.Unlock()
}

// clockAt makes reachNow return *now, so a test can move time on.
func clockAt(now *time.Time) {
	reachNow = func() time.Time { return *now }
}

// failingFor reports one failure at the start of an outage and moves the clock on by d, so the
// next report is d into it.
func failingFor(now *time.Time, d time.Duration) {
	reportEvalUnavailable("routing server unreachable: connection refused")
	*now = now.Add(d)
}

// How long the call took and how many ids it carried travel as extras, not in the message, so
// reports of the same failure keep grouping together.
func TestReportEvalUnavailableCarriesElapsedAndCountAsExtras(t *testing.T) {
	rec := recordSentry(t)
	now := time.Now()
	clockAt(&now)
	failingFor(&now, reachOutageGrace)

	reportEvalUnavailableAfter("routing server unreachable: timeout", 3010*time.Millisecond, 412)

	if assert.Len(t, rec.events, 1) {
		ev := rec.events[0]
		assert.Equal(t, "Rippling reach evaluation unavailable: routing server unreachable: timeout", ev.Message)
		assert.EqualValues(t, 3010, ev.Extra["elapsed_ms"])
		assert.EqualValues(t, 412, ev.Extra["msgids"])
	}
}

func TestReportEvalUnavailableStillRateLimited(t *testing.T) {
	rec := recordSentry(t)
	now := time.Now()
	clockAt(&now)
	failingFor(&now, reachOutageGrace)

	reportEvalUnavailable("one")
	reportEvalUnavailable("two")

	assert.Len(t, rec.events, 1)
}

// A routing server restarting (the nightly road map refresh, a deploy) is unreachable for a few
// seconds. That is not an outage, and was most of Sentry GO-85.
func TestReachUnavailableForLessThanARestartIsNotReported(t *testing.T) {
	rec := recordSentry(t)
	now := time.Now()
	clockAt(&now)

	failingFor(&now, 10*time.Second)
	failingFor(&now, 10*time.Second)
	reportEvalUnavailable("routing breaker open")

	assert.Empty(t, rec.events)
}

// Still unreachable after the grace is an outage, reported as before, with how long it has lasted.
func TestReachUnavailableForLongerThanARestartIsReported(t *testing.T) {
	rec := recordSentry(t)
	now := time.Now()
	clockAt(&now)

	failingFor(&now, 20*time.Second)
	failingFor(&now, 15*time.Second)
	reportEvalUnavailable("routing breaker open")

	if assert.Len(t, rec.events, 1) {
		assert.Equal(t, "Rippling reach evaluation unavailable: routing breaker open", rec.events[0].Message)
		assert.EqualValues(t, 35, rec.events[0].Extra["unavailable_for_s"])
	}
}

// An answer in between ends the outage: two short blips are two restarts, not one long outage.
func TestReachAnswerInBetweenStartsTheGraceAgain(t *testing.T) {
	rec := recordSentry(t)
	now := time.Now()
	clockAt(&now)

	failingFor(&now, 20*time.Second)
	noteEvalAnswered()
	failingFor(&now, 20*time.Second)
	reportEvalUnavailable("routing server unreachable: connection refused")

	assert.Empty(t, rec.events)
}

// With no traffic there is no answer to end an outage, so a failure long after the last one is
// the start of a new one rather than the continuation of an old one.
func TestReachFailureLongAfterTheLastStartsANewOutage(t *testing.T) {
	rec := recordSentry(t)
	now := time.Now()
	clockAt(&now)

	failingFor(&now, time.Hour)
	reportEvalUnavailable("routing server unreachable: connection refused")

	assert.Empty(t, rec.events)
}

// A routing server with no reach engine is a configuration, not a restart: reported at once.
func TestReachNoEngineIsReportedAtOnce(t *testing.T) {
	rec := recordSentry(t)
	now := time.Now()
	clockAt(&now)

	reportEvalUnavailableNow("routing server has no reach engine (HTTP 501)")

	assert.Len(t, rec.events, 1)
}
