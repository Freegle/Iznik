package test

import (
	"fmt"
	"testing"

	"github.com/freegle/iznik-server-go/database"
	log2 "github.com/freegle/iznik-server-go/log"
	"github.com/freegle/iznik-server-go/user"
	"github.com/freegle/iznik-server-go/utils"
	"github.com/stretchr/testify/assert"
)

// A member who changes their postcode many times in a day is flagged for review, and the reason is
// what volunteers read in ModTools. It says what happened in plain words.
func TestRapidLocationChangeFlagsTheMemberWithAPlainReason(t *testing.T) {
	prefix := uniquePrefix("loc_velocity")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	member := CreateTestUser(t, prefix+"_member", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, member, groupID, utils.ROLE_MEMBER)
	t.Cleanup(func() { db.Exec("DELETE FROM logs WHERE user = ?", member) })

	for i := 0; i < user.RapidLocationChangeThreshold; i++ {
		db.Exec("INSERT INTO logs (timestamp, type, subtype, user, byuser, text) VALUES (NOW(), ?, ?, ?, ?, ?)",
			log2.LOG_TYPE_USER, log2.LOG_SUBTYPE_POSTCODECHANGE, member, member, fmt.Sprintf("%s-postcode-%d", prefix, i))
	}

	user.CheckLocationChangeVelocity(db, member)

	var reason *string
	db.Raw("SELECT reviewreason FROM memberships WHERE userid = ? AND groupid = ?", member, groupID).Scan(&reason)
	if assert.NotNil(t, reason, "the member is flagged for review") {
		assert.Equal(t, fmt.Sprintf("Changed location %d times in 24h", user.RapidLocationChangeThreshold), *reason)
	}
}
