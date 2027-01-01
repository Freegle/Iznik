package clientlog

import (
	"encoding/json"
	"testing"

	"github.com/freegle/iznik-server-go/misc"
	"github.com/stretchr/testify/assert"
)

func TestProcessLogsSkipsEntriesThatAreNotObjects(t *testing.T) {
	loki := misc.NewFileLoki(t.TempDir())
	uid := uint64(7)
	logs := []json.RawMessage{
		json.RawMessage("null"),
		json.RawMessage("42"),
		json.RawMessage(`"text"`),
		json.RawMessage("[1,2]"),
		json.RawMessage(`{"level":"info","message":"kept"}`),
	}
	assert.NotPanics(t, func() {
		processLogs(loki, logs, "trace-1", "session-1", &uid, "192.0.2.1")
	})
}
