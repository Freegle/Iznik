package systemlogs

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestKnownSourceListKeepsKnownNamesOnce(t *testing.T) {
	assert.Equal(t, []string{"api", "client"}, knownSourceList("api,client,api,client"))
	assert.Equal(t, []string{"batch", "email"}, knownSourceList("batch,nonsense,email"))
	assert.Empty(t, knownSourceList("nonsense,other"))

	long := strings.TrimSuffix(strings.Repeat("api,", 2000), ",")
	assert.Equal(t, []string{"api"}, knownSourceList(long))
}

func TestKnownSourceListCoversWhatModToolsAsksFor(t *testing.T) {
	for _, s := range []string{"api", "api_headers", "batch", "batch_event", "bounce", "client", "email", "incoming_mail", "logs_table"} {
		assert.Equal(t, []string{s}, knownSourceList(s), s)
	}
}
