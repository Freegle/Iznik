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
	var homeName, targetName string
	db.Raw("SELECT nameshort FROM `groups` WHERE id = ?", f.home).Scan(&homeName)
	db.Raw("SELECT nameshort FROM `groups` WHERE id = ?", target.gid).Scan(&targetName)
	wantText := map[uint64]string{
		f.home:     "Moved from " + homeName + " to " + targetName,
		target.gid: "Moved to " + targetName,
	}
	for _, gid := range []uint64{f.home, target.gid} {
		var rows []logRow
		db.Raw("SELECT groupid, byuser, `user`, text FROM logs WHERE type = 'Message' AND subtype = 'Edit' AND msgid = ? AND groupid = ? AND text LIKE 'Moved%'",
			f.msgID, gid).Scan(&rows)
		if assert.Len(t, rows, 1, "the move is logged on community %d", gid) {
			assert.Equal(t, f.modHome, rows[0].Byuser, "naming the moderator")
			assert.Equal(t, posterID, rows[0].User, "and the poster")
			assert.Equal(t, wantText[gid], rows[0].Text, "with the exact text")
		}
	}

	// The community the moderator does not run keeps its copy, so the post was not moved from it
	// and it gets no row.
	var recvRows int64
	db.Raw("SELECT COUNT(*) FROM logs WHERE type = 'Message' AND subtype = 'Edit' AND msgid = ? AND groupid = ? AND text LIKE 'Moved%'",
		f.msgID, f.recv).Scan(&recvRows)
	assert.Equal(t, int64(0), recvRows, "no Move row on a community whose copy stays")
	assert.Equal(t, int64(1), groupRowCount(f.msgID, f.recv), "and that copy is still there")
}

// A community that had already deleted its copy is not one the post was moved from, so it gets
// no Move log row, while the rippled-in copy that was live and that the moderator runs does.
func TestMoveLogSkipsDeletedCopy(t *testing.T) {
	f := newHomeLockFixture(t, "move_log_del")
	target := addModCommunity(t, "move_log_del_target")
	gone := addModCommunity(t, "move_log_del_gone")
	CreateTestMembership(t, f.modHome, target.gid, utils.ROLE_MODERATOR)
	CreateTestMembership(t, f.modHome, f.recv, utils.ROLE_MODERATOR)
	CreateTestMembership(t, f.modHome, gone.gid, utils.ROLE_MODERATOR)
	db := database.DBConn
	db.Exec("INSERT INTO messages_groups (msgid, groupid, arrival, collection, autoreposts, rippled_in, deleted) VALUES (?, ?, NOW(), 'Approved', 0, 1, 1)",
		f.msgID, gone.gid)

	status, body := postModAction(t, f.tokHome, f.msgID, "Move", target.gid)
	require.Equal(t, 200, status, body)

	count := func(gid uint64) int64 {
		var n int64
		db.Raw("SELECT COUNT(*) FROM logs WHERE type = 'Message' AND subtype = 'Edit' AND msgid = ? AND groupid = ? AND text LIKE 'Moved%'",
			f.msgID, gid).Scan(&n)
		return n
	}
	assert.Equal(t, int64(1), count(f.recv), "the live rippled-in copy's community is told")
	assert.Equal(t, int64(0), count(gone.gid), "the community whose copy was deleted is not")
}
