package test

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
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

// moveLogTexts is the text of every Message/Edit row for the post in the community's Messages
// log (logtype=messages), as the community's moderator is served it.
func moveLogTexts(t *testing.T, token string, gid, msgID uint64) []string {
	req := httptest.NewRequest("GET", fmt.Sprintf("/api/modtools/logs?logtype=messages&groupid=%d&jwt=%s", gid, token), nil)
	resp, err := getApp().Test(req)
	require.NoError(t, err)
	require.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	require.NoError(t, json.Unmarshal(rsp(resp), &result))
	var texts []string
	logs, _ := result["logs"].([]interface{})
	for _, entry := range logs {
		e, _ := entry.(map[string]interface{})
		id, _ := e["msgid"].(float64)
		if e["type"] == "Message" && e["subtype"] == "Edit" && uint64(id) == msgID {
			text, _ := e["text"].(string)
			texts = append(texts, text)
		}
	}
	return texts
}

// A moderator reads the move in the Messages log of the community it left and of the one it went
// to. An ordinary edit by the poster is logged with no community and stays out of those lists.
func TestMoveAppearsInMessagesLogOfBothCommunities(t *testing.T) {
	f := newHomeLockFixture(t, "move_log_view")
	target := addModCommunity(t, "move_log_view_target")
	CreateTestMembership(t, f.modHome, target.gid, utils.ROLE_MODERATOR)
	db := database.DBConn

	var posterID uint64
	db.Raw("SELECT fromuser FROM messages WHERE id = ?", f.msgID).Scan(&posterID)
	db.Exec("INSERT INTO logs (timestamp, type, subtype, groupid, user, byuser, msgid, text) VALUES (NOW(), 'Message', 'Edit', 0, ?, ?, ?, 'Message edited')",
		posterID, posterID, f.msgID)

	status, body := postModAction(t, f.tokHome, f.msgID, "Move", target.gid)
	require.Equal(t, 200, status, body)

	fromTexts := moveLogTexts(t, f.tokHome, f.home, f.msgID)
	if assert.Len(t, fromTexts, 1, "only the move is in the community it left") {
		assert.True(t, strings.HasPrefix(fromTexts[0], "Moved from "), fromTexts[0])
	}
	toTexts := moveLogTexts(t, f.tokHome, target.gid, f.msgID)
	if assert.Len(t, toTexts, 1, "and in the one it went to") {
		assert.True(t, strings.HasPrefix(toTexts[0], "Moved to "), toTexts[0])
	}
}

// An admin who asks for the Messages log with no community chosen is served the Moved rows, which belong to
// communities, and not the ordinary edit a member makes, which is logged against none.
func TestMessagesLogWithNoCommunityListsAMoveAndNotAMembersEdit(t *testing.T) {
	f := newHomeLockFixture(t, "move_log_all")
	target := addModCommunity(t, "move_log_all_target")
	CreateTestMembership(t, f.modHome, target.gid, utils.ROLE_MODERATOR)
	db := database.DBConn

	var posterID uint64
	db.Raw("SELECT fromuser FROM messages WHERE id = ?", f.msgID).Scan(&posterID)
	db.Exec("INSERT INTO logs (timestamp, type, subtype, groupid, user, byuser, msgid, text) VALUES (NOW(), 'Message', 'Edit', 0, ?, ?, ?, 'Message edited')",
		posterID, posterID, f.msgID)

	status, body := postModAction(t, f.tokHome, f.msgID, "Move", target.gid)
	require.Equal(t, 200, status, body)

	adminID := CreateTestUser(t, uniquePrefix("move_log_all_admin"), utils.SYSTEMROLE_ADMIN)
	texts := moveLogTexts(t, getToken(t, adminID), 0, f.msgID)

	moved := 0
	for _, text := range texts {
		assert.NotEqual(t, "Message edited", text, "a member's edit belongs to no community")
		if strings.HasPrefix(text, "Moved ") {
			moved++
		}
	}
	assert.Equal(t, 2, moved, "both Moved rows are listed")
}
