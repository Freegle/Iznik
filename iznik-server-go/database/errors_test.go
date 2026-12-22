package database

import (
	"errors"
	"fmt"
	"testing"

	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
)

// Each recognises its own condition from either driver, wrapped or not, and no other error.
func TestDatabaseErrorsAreRecognisedOnEitherEngine(t *testing.T) {
	my := func(n uint16) error { return fmt.Errorf("wrapped: %w", &mysql.MySQLError{Number: n}) }
	pg := func(code string) error { return fmt.Errorf("wrapped: %w", &pgconn.PgError{Code: code}) }

	for name, c := range map[string]struct {
		is    func(error) bool
		mysql uint16
		pg    string
	}{
		"duplicate key":  {IsDuplicateKey, 1062, "23505"},
		"missing parent": {IsMissingParent, 1452, "23503"},
		"query timeout":  {IsQueryTimeout, 3024, "57014"},
	} {
		assert.True(t, c.is(my(c.mysql)), "%s on MySQL", name)
		assert.True(t, c.is(pg(c.pg)), "%s on PostgreSQL", name)
		assert.False(t, c.is(my(1213)), "%s is not a deadlock on MySQL", name)
		assert.False(t, c.is(pg("40P01")), "%s is not a deadlock on PostgreSQL", name)
		assert.False(t, c.is(errors.New("other")), name)
		assert.False(t, c.is(nil), name)
	}
}
