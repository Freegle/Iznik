package message

import (
	"errors"
	"fmt"
	"testing"

	"github.com/go-sql-driver/mysql"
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

func TestIsMissingParentError(t *testing.T) {
	assert.True(t, isMissingParentError(&mysql.MySQLError{Number: 1452}))
	assert.True(t, isMissingParentError(fmt.Errorf("insert: %w", &mysql.MySQLError{Number: 1452})))
	assert.False(t, isMissingParentError(&mysql.MySQLError{Number: 1213}))
	assert.False(t, isMissingParentError(errors.New("other")))
	assert.False(t, isMissingParentError(nil))
}
