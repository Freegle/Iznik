package test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"testing"

	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/utils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A report of a post is stored as an Interested message in the reporter's chat with the volunteers,
// because it refers to the post. It must never reach the poster as a reply: that would show them
// the name of the member who reported them.
func TestMessageReplies_AReportIsNotAReply(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("reportnotreply")

	groupID := CreateTestGroup(t, prefix)
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	reporterID := CreateTestUser(t, prefix+"_reporter", utils.SYSTEMROLE_USER)
	replierID := CreateTestUser(t, prefix+"_replier", utils.SYSTEMROLE_USER)
	for _, id := range []uint64{posterID, reporterID, replierID} {
		CreateTestMembership(t, id, groupID, utils.ROLE_MEMBER)
	}
	msgID := CreateTestMessage(t, posterID, groupID, "OFFER: report is not a reply", 51.5, -0.1)

	// The report, sent the way the site sends one.
	volunteersChat := CreateTestChatRoom(t, reporterID, nil, &groupID, utils.CHAT_TYPE_USER2MOD)
	_, reporterToken := CreateTestSession(t, reporterID)
	body, err := json.Marshal(map[string]interface{}{"message": "I'm reporting this post: possible scam", "refmsgid": msgID})
	require.NoError(t, err)
	req := httptest.NewRequest("POST", fmt.Sprintf("/api/chat/%d/message?jwt=%s", volunteersChat, reporterToken), bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, 10000)
	require.NoError(t, err)
	require.Equal(t, 200, resp.StatusCode)
	var stored int64
	db.Raw("SELECT COUNT(*) FROM chat_messages WHERE chatid = ? AND refmsgid = ? AND type = ? AND reviewrequired = 0 AND reviewrejected = 0",
		volunteersChat, msgID, utils.CHAT_MESSAGE_INTERESTED).Scan(&stored)
	require.Equal(t, int64(1), stored, "the report is stored as an Interested message about the post, and is not held")

	_, posterToken := CreateTestSession(t, posterID)
	m := fetchMessage(t, posterToken, msgID)
	assert.Empty(t, m.MessageReply, "the poster must not see who reported the post")
	assert.Zero(t, m.Replycount, "a report is not counted as a reply")
	assert.Empty(t, m.Refchatids, "nor is the poster told that a chat with the volunteers is about it")

	// Nor does anybody else see the count go up.
	assert.Zero(t, fetchMessage(t, reporterToken, msgID).Replycount)

	// Real replies still show, including one from the member who also reported the post, and the row
	// listed is the reply and not the report.
	reply := func(from uint64) uint64 {
		chat := CreateTestChatRoom(t, from, &posterID, nil, utils.CHAT_TYPE_USER2USER)
		db.Exec("INSERT INTO chat_messages (chatid, userid, message, type, date, refmsgid, reviewrequired, reviewrejected, processingrequired, processingsuccessful) "+
			"VALUES (?, ?, 'Could I collect this?', ?, NOW(), ?, 0, 0, 0, 1)", chat, from, utils.CHAT_MESSAGE_INTERESTED, msgID)
		var id uint64
		db.Raw("SELECT id FROM chat_messages WHERE chatid = ? ORDER BY id DESC LIMIT 1", chat).Scan(&id)
		return id
	}
	want := map[uint64]uint64{replierID: reply(replierID), reporterID: reply(reporterID)}
	m = fetchMessage(t, posterToken, msgID)
	assert.Len(t, m.Refchatids, 2)
	got := map[uint64]uint64{}
	for _, r := range m.MessageReply {
		got[r.Userid] = r.ID
	}
	assert.Equal(t, want, got)
}
