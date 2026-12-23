package message

import (
	"errors"
	"fmt"
	"testing"

	"github.com/go-sql-driver/mysql"
	"github.com/stretchr/testify/assert"
)

func TestIsMissingParentError(t *testing.T) {
	assert.True(t, isMissingParentError(&mysql.MySQLError{Number: 1452}))
	assert.True(t, isMissingParentError(fmt.Errorf("insert: %w", &mysql.MySQLError{Number: 1452})))
	assert.False(t, isMissingParentError(&mysql.MySQLError{Number: 1213}))
	assert.False(t, isMissingParentError(errors.New("other")))
	assert.False(t, isMissingParentError(nil))
}
