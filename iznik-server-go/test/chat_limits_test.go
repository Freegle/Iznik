package test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/utils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func postChatJSON(t *testing.T, token string, chatID uint64, body map[string]interface{}) int {
	t.Helper()
	s, _ := json.Marshal(body)
	req := httptest.NewRequest("POST", "/api/chat/"+fmt.Sprint(chatID)+"/message?jwt="+token, bytes.NewBuffer(s))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, 60000)
	require.NoError(t, err)
	return resp.StatusCode
}

// A reply can name a post by one of the two members, but not a draft or somebody else's post.
func TestChatLimitsReplyRefmsgidMustBeAPostOfAChatMember(t *testing.T) {
	prefix := uniquePrefix("refmsg_member")
	groupID := CreateTestGroup(t, prefix)
	poster := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	replier := CreateTestUser(t, prefix+"_replier", utils.SYSTEMROLE_USER)
	other := CreateTestUser(t, prefix+"_other", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, poster, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, other, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, replier, groupID, utils.ROLE_MEMBER)

	ownPost := CreateTestMessage(t, poster, groupID, prefix+" OFFER: Chair (Town)", 52.2, -0.1)
	othersPost := CreateTestMessage(t, other, groupID, prefix+" OFFER: Desk (Town)", 52.2, -0.1)
	draft := CreateTestMessageWithoutGroup(t, poster, prefix+" a draft")

	chatID := CreateTestChatRoom(t, replier, &poster, nil, "User2User")
	_, token := CreateTestSession(t, replier)

	assert.Equal(t, 200, postChatJSON(t, token, chatID, map[string]interface{}{"message": "Is it available?", "refmsgid": ownPost}))
	assert.Equal(t, int64(1), refRows(chatID, "Is it available?", &ownPost, utils.CHAT_MESSAGE_INTERESTED))

	// Anything else is not linked, but the message itself still goes.
	assert.Equal(t, 200, postChatJSON(t, token, chatID, map[string]interface{}{"message": prefix + " Hello one", "refmsgid": othersPost}))
	assert.Equal(t, int64(1), refRows(chatID, prefix+" Hello one", nil, utils.CHAT_MESSAGE_DEFAULT))
	assert.Equal(t, 200, postChatJSON(t, token, chatID, map[string]interface{}{"message": prefix + " Hello two", "refmsgid": draft}))
	assert.Equal(t, int64(1), refRows(chatID, prefix+" Hello two", nil, utils.CHAT_MESSAGE_DEFAULT))

	// A report to the volunteers names somebody else's post, which is fine.
	modChat := CreateTestChatRoom(t, replier, nil, &groupID, "User2Mod")
	assert.Equal(t, 200, postChatJSON(t, token, modChat, map[string]interface{}{"message": "Please look at this", "refmsgid": othersPost}))
	assert.Equal(t, int64(1), refRows(modChat, "Please look at this", &othersPost, utils.CHAT_MESSAGE_INTERESTED))
	assert.Equal(t, 200, postChatJSON(t, token, modChat, map[string]interface{}{"message": prefix + " Look again", "refmsgid": draft}))
	assert.Equal(t, int64(1), refRows(modChat, prefix+" Look again", nil, utils.CHAT_MESSAGE_DEFAULT))
}

// refRows counts the stored messages in a chat with this text, reference and type.
func refRows(chatID uint64, text string, refmsgid *uint64, msgType string) int64 {
	var n int64
	q := database.DBConn.Table("chat_messages").Where("chatid = ? AND message = ? AND type = ?", chatID, text, msgType)
	if refmsgid == nil {
		q = q.Where("refmsgid IS NULL")
	} else {
		q = q.Where("refmsgid = ?", *refmsgid)
	}
	q.Count(&n)
	return n
}

func listChatsWithSearch(t *testing.T, token string, search string) []map[string]interface{} {
	t.Helper()
	req := httptest.NewRequest("GET", "/api/chat?search="+search+"&jwt="+token, nil)
	resp, err := getApp().Test(req, 60000)
	require.NoError(t, err)
	require.Equal(t, 200, resp.StatusCode)
	var chats []map[string]interface{}
	json.Unmarshal(rsp(resp), &chats)
	return chats
}

// chatListHas says whether the chat came back as a search match.
func chatListHas(chats []map[string]interface{}, chatID uint64) bool {
	for _, c := range chats {
		if id, ok := c["id"].(float64); ok && uint64(id) == chatID {
			return c["search"] == true
		}
	}
	return false
}

// Members find a chat by the other person's name, not by their email address. Volunteers still can.
func TestChatLimitsSearchMatchesEmailOnlyForVolunteers(t *testing.T) {
	prefix := uniquePrefix("chatsearch_email")
	member := CreateTestUser(t, prefix+"_member", utils.SYSTEMROLE_USER)
	email := prefix + "hiddenaddr@example.com"
	other := CreateTestUserWithEmail(t, prefix+"_other", email)
	chatID := CreateTestChatRoom(t, member, &other, nil, "User2User")
	_, token := CreateTestSession(t, member)

	assert.False(t, chatListHas(listChatsWithSearch(t, token, prefix+"hiddenaddr"), chatID), "a member must not match the other person's address")

	mod := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_SUPPORT)
	modChat := CreateTestChatRoom(t, mod, &other, nil, "User2User")
	_, modToken := CreateTestSession(t, mod)
	assert.True(t, chatListHas(listChatsWithSearch(t, modToken, prefix+"hiddenaddr"), modChat), "Support still finds a chat by address")

	// A wildcard in the term matches only itself.
	assert.False(t, chatListHas(listChatsWithSearch(t, token, "%25"), chatID))
}

// A member sees their own roster row in the reply, not the volunteers' or the other person's.
func TestChatLimitsRosterOnlyOwnRowForMember(t *testing.T) {
	prefix := uniquePrefix("roster_own")
	groupID := CreateTestGroup(t, prefix)
	member := CreateTestUser(t, prefix+"_member", utils.SYSTEMROLE_USER)
	mod := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, member, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, mod, groupID, utils.ROLE_MODERATOR)
	chatID := CreateTestChatRoom(t, member, nil, &groupID, "User2Mod")
	CreateTestChatRoster(t, chatID, mod)
	_, token := CreateTestSession(t, member)
	_, modToken := CreateTestSession(t, mod)

	_, result := postChatroomAction(t, map[string]interface{}{"id": chatID, "status": "Online"}, token)
	roster, _ := result["roster"].([]interface{})
	require.Len(t, roster, 1)
	assert.Equal(t, float64(member), roster[0].(map[string]interface{})["userid"])

	_, result = postChatroomAction(t, map[string]interface{}{"id": chatID, "status": "Online"}, modToken)
	roster, _ = result["roster"].([]interface{})
	assert.Len(t, roster, 2, "the community's moderators see the whole roster")
}

func nudgeCount(chatID uint64) int64 {
	var n int64
	database.DBConn.Table("chat_messages").Where("chatid = ? AND type = ?", chatID, utils.CHAT_MESSAGE_NUDGE).Count(&n)
	return n
}

func TestChatLimitsNudgeNotWrittenForSpammerBlockedOrHeld(t *testing.T) {
	prefix := uniquePrefix("nudge_refused")
	db := database.DBConn

	// On the spammer list.
	spammer := CreateTestUser(t, prefix+"_spammer", utils.SYSTEMROLE_USER)
	victim := CreateTestUser(t, prefix+"_victim", utils.SYSTEMROLE_USER)
	db.Exec("INSERT INTO spam_users (userid, collection, reason) VALUES (?, 'Spammer', 'Test')", spammer)
	chat1 := CreateTestChatRoom(t, spammer, &victim, nil, "User2User")
	_, token := CreateTestSession(t, spammer)
	status, _ := postChatroomAction(t, map[string]interface{}{"id": chat1, "action": "Nudge"}, token)
	assert.Equal(t, 200, status)
	assert.Equal(t, int64(0), nudgeCount(chat1))

	// Blocked by the other member.
	sender := CreateTestUser(t, prefix+"_sender", utils.SYSTEMROLE_USER)
	chat2 := CreateTestChatRoom(t, sender, &victim, nil, "User2User")
	db.Exec("INSERT INTO chat_roster (chatid, userid, status) VALUES (?, ?, 'Blocked')", chat2, victim)
	_, token = CreateTestSession(t, sender)
	postChatroomAction(t, map[string]interface{}{"id": chat2, "action": "Nudge"}, token)
	assert.Equal(t, int64(0), nudgeCount(chat2))

	// A message of the sender's still waiting for review.
	held := CreateTestUser(t, prefix+"_held", utils.SYSTEMROLE_USER)
	chat3 := CreateTestChatRoom(t, held, &victim, nil, "User2User")
	msg := CreateTestChatMessage(t, chat3, held, "waiting")
	db.Exec("UPDATE chat_messages SET reviewrequired = 1 WHERE id = ?", msg)
	_, token = CreateTestSession(t, held)
	postChatroomAction(t, map[string]interface{}{"id": chat3, "action": "Nudge"}, token)
	assert.Equal(t, int64(0), nudgeCount(chat3))

	// An ordinary nudge still goes.
	ok := CreateTestUser(t, prefix+"_ok", utils.SYSTEMROLE_USER)
	chat4 := CreateTestChatRoom(t, ok, &victim, nil, "User2User")
	_, token = CreateTestSession(t, ok)
	postChatroomAction(t, map[string]interface{}{"id": chat4, "action": "Nudge"}, token)
	assert.Equal(t, int64(1), nudgeCount(chat4))
}

func putTryst(t *testing.T, token string, user1, user2 uint64, when string) {
	t.Helper()
	s, _ := json.Marshal(map[string]interface{}{"user1": user1, "user2": user2, "arrangedfor": when})
	req := httptest.NewRequest("PUT", "/api/tryst?jwt="+token, bytes.NewBuffer(s))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, 60000)
	require.NoError(t, err)
	require.Equal(t, 200, resp.StatusCode)
}

func trystCount(user1, user2 uint64) int64 {
	var n int64
	database.DBConn.Table("trysts").Where("user1 = ? AND user2 = ?", user1, user2).Count(&n)
	return n
}

func TestChatLimitsCreateTrystRefusedWhenBlockedAndCappedPerPair(t *testing.T) {
	prefix := uniquePrefix("tryst_limits")
	a := CreateTestUser(t, prefix+"_a", utils.SYSTEMROLE_USER)
	b := CreateTestUser(t, prefix+"_b", utils.SYSTEMROLE_USER)
	chatID := CreateTestChatRoom(t, a, &b, nil, "User2User")
	_, token := CreateTestSession(t, a)

	day := func(n int) string { return time.Now().AddDate(0, 0, n).UTC().Format("2006-01-02") + " 14:00:00" }

	for i := 1; i <= 5; i++ {
		putTryst(t, token, a, b, day(i))
	}
	assert.Equal(t, int64(3), trystCount(a, b), "no more than three future handovers for a pair")

	// The same time again is still fine.
	putTryst(t, token, a, b, day(1))
	assert.Equal(t, int64(3), trystCount(a, b))

	c := CreateTestUser(t, prefix+"_c", utils.SYSTEMROLE_USER)
	chat2 := CreateTestChatRoom(t, a, &c, nil, "User2User")
	database.DBConn.Exec("INSERT INTO chat_roster (chatid, userid, status) VALUES (?, ?, 'Blocked')", chat2, c)
	putTryst(t, token, a, c, day(1))
	assert.Equal(t, int64(0), trystCount(a, c), "no handover in a blocked chat")
	_ = chatID
}
