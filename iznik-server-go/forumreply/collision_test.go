package forumreply

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/stretchr/testify/assert"
	"gorm.io/gorm"
)

func TestADepositThatCollidesIsTriedAgain(t *testing.T) {
	duplicate := &mysql.MySQLError{Number: 1062}
	deadlock := fmt.Errorf("insert: %w", &mysql.MySQLError{Number: 1213})
	other := errors.New("the disk is full")
	for name, c := range map[string]struct {
		answers []error
		want    error
	}{
		"stored at once":                 {[]error{nil}, nil},
		"a duplicate, then stored":       {[]error{duplicate, nil}, nil},
		"a deadlock, then stored":        {[]error{deadlock, nil}, nil},
		"gorm names the duplicate":       {[]error{gorm.ErrDuplicatedKey, nil}, nil},
		"another fault is not retried":   {[]error{other}, other},
		"a full list is not retried":     {[]error{errTooManyPending}, errTooManyPending},
		"it gives up after four tries":   {[]error{duplicate, duplicate, duplicate, deadlock}, deadlock},
		"another fault ends the retries": {[]error{duplicate, other}, other},
	} {
		t.Run(name, func(t *testing.T) {
			tries := 0
			var pauses []time.Duration
			err := whileColliding(func(d time.Duration) { pauses = append(pauses, d) }, func() error {
				tries++
				return c.answers[tries-1]
			})
			assert.Equal(t, c.want, err)
			assert.Equal(t, len(c.answers), tries, "every answer is used and no more are asked for")
			assert.Len(t, pauses, tries-1, "a pause before each further try, and none before the first")
			for i, d := range pauses {
				least := time.Duration(i+1) * 10 * time.Millisecond
				assert.True(t, d >= least && d < least+20*time.Millisecond, "pause %d was %v", i+1, d)
			}
		})
	}
}
