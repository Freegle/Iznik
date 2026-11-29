package test

import (
	"testing"

	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/utils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Moving a post is a moderator action, so it is logged on both communities involved, naming
// the moderator and the poster.
func TestMoveLogsOnBothCommunities(t *testing.T) {
	f := newHomeLockFixture(t, "move_log")
	target := addModCommunity(t, "move_log_target")
	CreateTestMembership(t, f.modHome, target.gid, utils.ROLE_MODERATOR)
	db := database.DBConn

	var posterID uint64
	db.Raw("SELECT fromuser FROM messages WHERE id = ?", f.msgID).Scan(&posterID)

	status, body := postModAction(t, f.tokHome, f.msgID, "Move", target.gid)
	require.Equal(t, 200, status, body)

	type logRow struct {
		Groupid uint64
		Byuser  uint64
		User    uint64
		Text    string
	}
	for _, gid := range []uint64{f.home, target.gid} {
		var rows []logRow
		db.Raw("SELECT groupid, byuser, `user`, text FROM logs WHERE type = 'Message' AND subtype = 'Edit' AND msgid = ? AND groupid = ? AND text LIKE 'Moved%'",
			f.msgID, gid).Scan(&rows)
		if assert.Len(t, rows, 1, "the move is logged on community %d", gid) {
			assert.Equal(t, f.modHome, rows[0].Byuser, "naming the moderator")
			assert.Equal(t, posterID, rows[0].User, "and the poster")
		}
	}
}
