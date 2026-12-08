package user

import (
	"bytes"
	"context"
	"log"
	"testing"
	"time"

	"github.com/getsentry/sentry-go"
	"github.com/stretchr/testify/assert"
)

type recordingTransport struct{ events []*sentry.Event }

func (r *recordingTransport) Configure(sentry.ClientOptions)        {}
func (r *recordingTransport) SendEvent(e *sentry.Event)             { r.events = append(r.events, e) }
func (r *recordingTransport) Flush(time.Duration) bool              { return true }
func (r *recordingTransport) FlushWithContext(context.Context) bool { return true }
func (r *recordingTransport) Close()                                {}

// A moved TN address is logged and not sent to Sentry: nobody acts on it, and a member with an
// address for each of their communities moved dozens at once (GO-9B, GO-9C, GO-9D).
func TestMovedTNAliasIsLoggedNotSentToSentry(t *testing.T) {
	rec := &recordingTransport{}
	client, err := sentry.NewClient(sentry.ClientOptions{Transport: rec})
	assert.NoError(t, err)
	hub := sentry.CurrentHub()
	old := hub.Client()
	hub.BindClient(client)
	t.Cleanup(func() { hub.BindClient(old) })

	var buf bytes.Buffer
	prev := log.Writer()
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(prev) })

	tnAliasReportMu.RLock()
	report := tnAliasReporter
	tnAliasReportMu.RUnlock()
	report(tnAliasMoveReport(11, 22, 33, 44))

	assert.Empty(t, rec.events, "a moved alias is not a Sentry event")
	assert.Contains(t, buf.String(), "TN alias moved from user 11, which holds another TN user id (22), to user 33")
}
