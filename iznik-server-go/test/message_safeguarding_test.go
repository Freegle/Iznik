package test

import (
	json2 "encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/utils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const safeguardingReasons = `[{"check":"concern_keyword","category":"safeguarding","action":"flag","keyword":"refuge","detail":"Matched concern keyword 'refuge'"}]`

// A post the content check held for safeguarding waits so that a moderator can look at its location.
// Until it is approved, only its poster, its moderators, Support, Admin and partners read it.
func TestPendingSafeguardingPostIsOnlyForPosterModeratorsAndPartners(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("safeguard_read")

	groupID := CreateTestGroup(t, prefix)
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, posterID, groupID, utils.ROLE_MEMBER)
	_, posterToken := CreateTestSession(t, posterID)
	otherID := CreateTestUser(t, prefix+"_other", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, otherID, groupID, utils.ROLE_MEMBER)
	_, otherToken := CreateTestSession(t, otherID)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)
	supportID := CreateTestUser(t, prefix+"_support", utils.SYSTEMROLE_SUPPORT)
	_, supportToken := CreateTestSession(t, supportID)

	partnerKey := prefix + "_key"
	db.Exec("INSERT INTO partners_keys (partner, `key`) VALUES (?, ?)", prefix+"_partner", partnerKey)
	defer db.Exec("DELETE FROM partners_keys WHERE partner = ?", prefix+"_partner")

	msgID := CreateTestMessage(t, posterID, groupID, "OFFER: safeguard sofa (EH1)", 55.9533, -3.1883)
	defer cleanUpMessage(msgID)
	otherMsg := CreateTestMessage(t, otherID, groupID, "OFFER: safeguard lamp (EH1)", 55.9533, -3.1883)
	defer cleanUpMessage(otherMsg)
	db.Exec("UPDATE messages_groups SET collection = 'Pending', contentcheck_reasons = ? WHERE msgid = ?", safeguardingReasons, msgID)

	assert.Equal(t, 404, getMessageStatus(t, msgID, ""), "a visitor who is not signed in")
	assert.Equal(t, 404, getMessageStatus(t, msgID, otherToken), "another member")
	assert.Equal(t, 200, getMessageStatus(t, msgID, posterToken), "the poster")
	assert.Equal(t, 200, getMessageStatus(t, msgID, modToken), "a moderator of the community")
	assert.Equal(t, 200, getMessageStatus(t, msgID, supportToken), "Support")

	resp, err := getApp().Test(httptest.NewRequest("GET", fmt.Sprintf("/api/message/%d?partner=%s", msgID, partnerKey), nil))
	require.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode, "a partner")

	// Asked for with another post, it is left out.
	resp, err = getApp().Test(httptest.NewRequest("GET", fmt.Sprintf("/api/message/%d,%d", msgID, otherMsg), nil))
	require.NoError(t, err)
	var list []map[string]interface{}
	json2.Unmarshal(rsp(resp), &list)
	ids := []uint64{}
	for _, m := range list {
		ids = append(ids, uint64(m["id"].(float64)))
	}
	assert.Equal(t, []uint64{otherMsg}, ids)

	// Its photo is not served by attachment id either.
	attID := insertLegacyRow(t, "INSERT INTO messages_attachments (msgid, externaluid, externalmods) VALUES (?, ?, '{}')",
		msgID, "freegletusd-safeguard"+prefix)
	defer db.Exec("DELETE FROM messages_attachments WHERE id = ?", attID)
	_, loc := legacyImageGet(t, fmt.Sprintf("?id=%d", attID))
	assert.NotContains(t, loc, "safeguard"+prefix)

	// The same rule in SQL, for the lists that hand out pending posts.
	var held int64
	db.Raw("SELECT COUNT(*) FROM messages WHERE id = ? AND "+utils.HeldForSafeguardingSQL("messages.id"), msgID).Scan(&held)
	assert.Equal(t, int64(1), held)
	db.Raw("SELECT COUNT(*) FROM messages WHERE id = ? AND "+utils.HeldForSafeguardingSQL("messages.id"), otherMsg).Scan(&held)
	assert.Equal(t, int64(0), held)

	// Once approved it is an ordinary post, and the shared link works.
	db.Exec("UPDATE messages_groups SET collection = 'Approved' WHERE msgid = ?", msgID)
	assert.Equal(t, 200, getMessageStatus(t, msgID, ""), "approved")
	_, loc = legacyImageGet(t, fmt.Sprintf("?id=%d", attID))
	assert.Contains(t, loc, "safeguard"+prefix)
	db.Raw("SELECT COUNT(*) FROM messages WHERE id = ? AND "+utils.HeldForSafeguardingSQL("messages.id"), msgID).Scan(&held)
	assert.Equal(t, int64(0), held)
}

// Other pending posts stay readable by link, and reasons that are not safeguarding, or are not
// valid, change nothing.
func TestPendingPostWithOtherReasonsStaysReadableByLink(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("safeguard_other")

	groupID := CreateTestGroup(t, prefix)
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, posterID, groupID, utils.ROLE_MEMBER)
	msgID := CreateTestMessage(t, posterID, groupID, "OFFER: safeguard other chair (EH1)", 55.9533, -3.1883)
	defer cleanUpMessage(msgID)

	for _, reasons := range []interface{}{
		nil,
		`[{"check":"concern_keyword","category":"review","keyword":"gun"}]`,
		`[{"check":"per_group_worry","category":null,"keyword":"refuge"}]`,
		`not json`,
	} {
		db.Exec("UPDATE messages_groups SET collection = 'Pending', contentcheck_reasons = ? WHERE msgid = ?", reasons, msgID)
		assert.Equal(t, 200, getMessageStatus(t, msgID, ""), "reasons %v", reasons)
	}
}

func TestReasonsIncludeSafeguarding(t *testing.T) {
	assert.True(t, utils.ReasonsIncludeSafeguarding([]byte(safeguardingReasons)))
	assert.False(t, utils.ReasonsIncludeSafeguarding([]byte(`[{"category":"review"}]`)))
	assert.False(t, utils.ReasonsIncludeSafeguarding([]byte(`{"category":"safeguarding"}`)))
	assert.False(t, utils.ReasonsIncludeSafeguarding([]byte(`nonsense`)))
}

// A reply in chat to a post held for safeguarding is sent without the link, so the chat does not
// show the post to the other member. The poster's own messages keep it.
func TestChatReplyToPostHeldForSafeguardingIsSentWithoutTheLink(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("safeguard_chat")

	groupID := CreateTestGroup(t, prefix)
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, posterID, groupID, utils.ROLE_MEMBER)
	_, posterToken := CreateTestSession(t, posterID)
	replierID := CreateTestUser(t, prefix+"_replier", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, replierID, groupID, utils.ROLE_MEMBER)
	_, replierToken := CreateTestSession(t, replierID)

	msgID := CreateTestMessage(t, posterID, groupID, "OFFER: safeguard chat table (EH1)", 55.9533, -3.1883)
	defer cleanUpMessage(msgID)
	db.Exec("UPDATE messages_groups SET collection = 'Pending', contentcheck_reasons = ? WHERE msgid = ?", safeguardingReasons, msgID)
	chatID := CreateTestChatRoom(t, replierID, &posterID, nil, utils.CHAT_TYPE_USER2USER)

	send := func(token, text string) *uint64 {
		body, _ := json2.Marshal(map[string]interface{}{"message": text, "refmsgid": msgID})
		req := httptest.NewRequest("POST", fmt.Sprintf("/api/chat/%d/message?jwt=%s", chatID, token), strings.NewReader(string(body)))
		req.Header.Set("Content-Type", "application/json")
		resp, err := getApp().Test(req, -1)
		require.NoError(t, err)
		require.Equal(t, 200, resp.StatusCode)
		var ref *uint64
		db.Raw("SELECT refmsgid FROM chat_messages WHERE chatid = ? AND message = ? ORDER BY id DESC LIMIT 1", chatID, text).Scan(&ref)
		return ref
	}

	assert.Nil(t, send(replierToken, prefix+" is it still there?"), "the replier's message does not link the post")
	assert.NotNil(t, send(posterToken, prefix+" yes it is"), "the poster's message still does")

	db.Exec("UPDATE messages_groups SET collection = 'Approved' WHERE msgid = ?", msgID)
	assert.NotNil(t, send(replierToken, prefix+" great, thanks"), "once approved, it is linked")
}
