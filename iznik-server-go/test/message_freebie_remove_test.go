package test

import (
	"fmt"
	"regexp"
	"testing"

	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/utils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func freebieRemoveTasks(msgID uint64) int64 {
	var n int64
	database.DBConn.Raw("SELECT COUNT(*) FROM background_tasks WHERE task_type = 'freebie_alerts_remove' AND JSON_EXTRACT(data, '$.msgid') = ?", msgID).Scan(&n)
	return n
}

// A post that is no longer Approved anywhere is not publicly available, so it is taken off
// freebiealerts.app, as Delete, Spam and Withdrawn already do.
func TestBackToPendingQueuesFreebieAlertsRemove(t *testing.T) {
	prefix := uniquePrefix("fb_btp")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	poster := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	mod := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, poster, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, mod, groupID, utils.ROLE_MODERATOR)
	_, token := CreateTestSession(t, mod)

	msgID := CreateTestMessage(t, poster, groupID, prefix+" offer", 51.5, -0.1)
	db.Exec("DELETE FROM background_tasks WHERE task_type = 'freebie_alerts_remove' AND JSON_EXTRACT(data, '$.msgid') = ?", msgID)

	status, body := postModAction(t, token, msgID, "BackToPending", groupID)
	require.Equal(t, 200, status, body)

	assert.Equal(t, int64(1), freebieRemoveTasks(msgID), "pulling the only live copy back to pending takes the post off the external site")
}

func TestRejectToDraftQueuesFreebieAlertsRemove(t *testing.T) {
	prefix := uniquePrefix("fb_rtd")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	poster := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	mod := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, poster, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, mod, groupID, utils.ROLE_MODERATOR)
	_, token := CreateTestSession(t, mod)

	msgID := CreateTestMessage(t, poster, groupID, prefix+" offer", 51.5, -0.1)
	db.Exec("DELETE FROM background_tasks WHERE task_type = 'freebie_alerts_remove' AND JSON_EXTRACT(data, '$.msgid') = ?", msgID)

	status, body := postModAction(t, token, msgID, "RejectToDraft", groupID)
	require.Equal(t, 200, status, body)

	assert.Equal(t, int64(1), freebieRemoveTasks(msgID), "sending the only live copy back to draft takes the post off the external site")
}

var liveCopyCountSQL = regexp.MustCompile(`collection = (\?|\$\d+) AND deleted = 0`)

// failLiveCopyCount makes the count of a post's live copies fail, as a lock wait or a dropped
// connection would. Only that count is touched: a COUNT on messages_groups for Approved copies
// that are not deleted. Another test running at the same time would see it, so a test that
// uses it must not run in parallel with anything.
func failLiveCopyCount(t *testing.T) {
	t.Helper()
	name := "freebie:test:failcount:" + t.Name()
	db := database.DBConn
	fail := func(tx *gorm.DB) {
		if _, isCount := tx.Statement.Dest.(*int64); !isCount || tx.Statement.Table != "messages_groups" {
			return
		}
		// The statement text holds ? on MySQL and $n on PostgreSQL.
		if !liveCopyCountSQL.MatchString(tx.Statement.SQL.String()) {
			return
		}
		for _, v := range tx.Statement.Vars {
			if s, ok := v.(string); ok && s == utils.COLLECTION_APPROVED {
				_ = tx.AddError(fmt.Errorf("injected: lock wait timeout exceeded"))
				return
			}
		}
	}
	require.NoError(t, db.Callback().Query().After("gorm:query").Register(name, fail))
	t.Cleanup(func() { _ = db.Callback().Query().Remove(name) })
}

// When the count of live copies fails, nothing is known about whether the post is still live, so
// it is not taken out of browse or off freebiealerts.app on a guess. The reconciler sorts it out.
func TestFailedLiveCopyCountLeavesThePostInBrowseAndOnFreebieAlerts(t *testing.T) {
	prefix := uniquePrefix("fb_failcount")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	poster := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	mod := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, poster, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, mod, groupID, utils.ROLE_MODERATOR)
	_, token := CreateTestSession(t, mod)

	msgID := CreateTestMessage(t, poster, groupID, prefix+" offer", 51.5, -0.1)
	require.Equal(t, int64(1), spatialRowCount(msgID))
	db.Exec("DELETE FROM background_tasks WHERE task_type = 'freebie_alerts_remove' AND JSON_EXTRACT(data, '$.msgid') = ?", msgID)

	failLiveCopyCount(t)

	status, body := postModAction(t, token, msgID, "BackToPending", groupID)
	require.Equal(t, 200, status, body)

	assert.Equal(t, int64(1), spatialRowCount(msgID), "a failed count does not take the post out of browse")
	assert.Equal(t, int64(0), freebieRemoveTasks(msgID), "a failed count does not take the post off freebiealerts.app")
}
