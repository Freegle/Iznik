package test

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"testing"

	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/utils"
	"github.com/stretchr/testify/assert"
)

// A reply held with two photos has three rows, one for the reply and one for each photo, so that the photos are
// withheld and released with it. The summary counts the reply once.
func TestRipplingMetricsHeldReplyWithPhotosCountsOnce(t *testing.T) {
	prefix := uniquePrefix("rippleheldphoto")
	adminID := CreateTestUser(t, prefix+"_admin", utils.SYSTEMROLE_SUPPORT)
	_, token := CreateTestSession(t, adminID)
	db := database.DBConn

	heldCount := func() float64 {
		resp, _ := getApp().Test(httptest.NewRequest("GET", fmt.Sprintf("/api/rippling/metrics?jwt=%s", token), nil))
		assert.Equal(t, 200, resp.StatusCode)
		var result map[string]interface{}
		json.Unmarshal(rsp(resp), &result)
		rows, _ := result["held_reply_summary"].([]interface{})
		for _, row := range rows {
			if m, ok := row.(map[string]interface{}); ok && m["status"].(string) == "held" {
				return m["count"].(float64)
			}
		}
		return 0
	}

	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	replierID := CreateTestUser(t, prefix+"_replier", utils.SYSTEMROLE_USER)
	groupID := CreateTestGroup(t, prefix)
	msgID := CreateTestMessage(t, posterID, groupID, "OFFER: held photo count test", 51.5, -0.1)
	chatID := CreateTestChatRoom(t, replierID, &posterID, nil, "User2User")
	makeChatMsg := func(msgType string) uint64 {
		db.Exec("INSERT INTO chat_messages (chatid, userid, message, type, date, reviewrequired, processingrequired, processingsuccessful) "+
			"VALUES (?, ?, 'held', ?, NOW(), 0, 0, 1)", chatID, replierID, msgType)
		var id uint64
		db.Raw("SELECT id FROM chat_messages WHERE chatid = ? ORDER BY id DESC LIMIT 1", chatID).Scan(&id)
		return id
	}
	reply, photo1, photo2 := makeChatMsg("Interested"), makeChatMsg("Image"), makeChatMsg("Image")
	defer db.Exec("DELETE FROM chat_messages WHERE id IN (?, ?, ?)", reply, photo1, photo2)

	before := heldCount()

	db.Exec("INSERT INTO rippling_held_replies (chatid, chatmsgid, msgid, replieruserid, status) VALUES "+
		"(?, ?, ?, ?, 'held'), (?, ?, ?, ?, 'held'), (?, ?, ?, ?, 'held')",
		chatID, reply, msgID, replierID,
		chatID, photo1, msgID, replierID,
		chatID, photo2, msgID, replierID)
	defer db.Exec("DELETE FROM rippling_held_replies WHERE chatmsgid IN (?, ?, ?)", reply, photo1, photo2)

	assert.Equal(t, before+1, heldCount(), "a reply with two photos is one held reply")
}
