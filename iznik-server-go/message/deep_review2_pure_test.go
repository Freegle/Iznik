package message

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestOnlyRejectedOrSpam(t *testing.T) {
	rows := func(collections ...string) []MessageGroup {
		out := make([]MessageGroup, 0, len(collections))
		for _, c := range collections {
			out = append(out, MessageGroup{Collection: c})
		}
		return out
	}

	assert.False(t, onlyRejectedOrSpam(nil), "no group rows is a different case, handled by the caller")
	assert.True(t, onlyRejectedOrSpam(rows("Rejected")))
	assert.True(t, onlyRejectedOrSpam(rows("Spam")))
	assert.True(t, onlyRejectedOrSpam(rows("Rejected", "Spam")))
	assert.False(t, onlyRejectedOrSpam(rows("Pending")), "a post waiting for approval stays readable by link")
	assert.False(t, onlyRejectedOrSpam(rows("Approved")))
	assert.False(t, onlyRejectedOrSpam(rows("Rejected", "Approved")), "live on one community means public")
	assert.False(t, onlyRejectedOrSpam(rows("Spam", "Pending")))
}
