package test

import (
	json2 "encoding/json"
	"fmt"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/utils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A moderator of the given group, with a session.
func scopeMod(t *testing.T, prefix string, groupID uint64) (uint64, string) {
	modID := CreateTestUser(t, prefix, utils.SYSTEMROLE_MODERATOR)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, token := CreateTestSession(t, modID)
	return modID, token
}

func fetchMessageAs(t *testing.T, msgID uint64, token string) (int, map[string]interface{}) {
	resp, err := getApp().Test(httptest.NewRequest("GET", fmt.Sprintf("/api/message/%d?jwt=%s", msgID, token), nil), -1)
	require.NoError(t, err)
	var out map[string]interface{}
	if resp.StatusCode == 200 {
		json2.Unmarshal(rsp(resp), &out)
	}
	return resp.StatusCode, out
}

// Decided by Edward, 31 December 2026: any moderator may see these, whichever community the post is on.
func TestMessageSourceForAnyModerator(t *testing.T) {
	prefix := uniquePrefix("scope_msgsrc")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix+"_g")
	otherGroupID := CreateTestGroup(t, prefix+"_o")
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, posterID, groupID, utils.ROLE_MEMBER)
	msgID := CreateTestMessage(t, posterID, groupID, prefix+" offer", 52.5, -1.8)
	db.Exec("UPDATE messages SET message = 'Raw source', fromaddr = 'poster@example.com', fromip = '192.0.2.1' WHERE id = ?", msgID)

	_, ownToken := scopeMod(t, prefix+"_own", groupID)
	_, otherToken := scopeMod(t, prefix+"_other", otherGroupID)
	for who, token := range map[string]string{"a moderator of its community": ownToken, "a moderator of another": otherToken} {
		code, got := fetchMessageAs(t, msgID, token)
		require.Equal(t, 200, code, who)
		assert.Equal(t, "Raw source", got["message"], who)
		assert.Equal(t, "poster@example.com", got["fromaddr"], who)
		assert.Equal(t, "192.0.2.1", got["fromip"], who)
		assert.NotNil(t, got["location"], who)
	}

	memberID := CreateTestUser(t, prefix+"_member", utils.SYSTEMROLE_USER)
	_, memberToken := CreateTestSession(t, memberID)
	code, member := fetchMessageAs(t, msgID, memberToken)
	require.Equal(t, 200, code, "the post itself is public")
	for _, field := range []string{"message", "fromaddr", "fromip", "location"} {
		assert.Nil(t, member[field], "a member does not get "+field)
	}
}

func TestMessageSourceForModeratorOfCommunityItRippledTo(t *testing.T) {
	prefix := uniquePrefix("scope_msgrip")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix+"_g")
	rippledID := CreateTestGroup(t, prefix+"_r")
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, posterID, groupID, utils.ROLE_MEMBER)
	msgID := CreateTestMessage(t, posterID, groupID, prefix+" offer", 52.5, -1.8)
	db.Exec("UPDATE messages SET message = 'Raw source' WHERE id = ?", msgID)
	db.Exec("INSERT INTO messages_groups (msgid, groupid, collection, arrival, rippled_in) VALUES (?, ?, ?, NOW(), 1)",
		msgID, rippledID, utils.COLLECTION_APPROVED)

	_, token := scopeMod(t, prefix+"_mod", rippledID)
	code, got := fetchMessageAs(t, msgID, token)
	require.Equal(t, 200, code)
	assert.Equal(t, "Raw source", got["message"])
}

// An emailed chat reply is stored as a message on no community, linked to the chat message.
func chatEmailFixture(t *testing.T, prefix string, review bool) (msgID, memberGroupID uint64) {
	db := database.DBConn
	memberGroupID = CreateTestGroup(t, prefix+"_g")
	user1 := CreateTestUser(t, prefix+"_u1", utils.SYSTEMROLE_USER)
	user2 := CreateTestUser(t, prefix+"_u2", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, user1, memberGroupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, user2, memberGroupID, utils.ROLE_MEMBER)
	chatID := CreateTestChatRoom(t, user1, &user2, nil, "User2User")

	reviewRequired := 0
	if review {
		reviewRequired = 1
	}
	db.Exec("INSERT INTO chat_messages (chatid, userid, message, date, reviewrequired, processingsuccessful) VALUES (?, ?, 'Reply', NOW(), ?, 1)",
		chatID, user1, reviewRequired)
	var chatMsgID uint64
	db.Raw("SELECT id FROM chat_messages WHERE chatid = ? ORDER BY id DESC LIMIT 1", chatID).Scan(&chatMsgID)

	msgID = CreateTestMessageWithoutGroup(t, user1, prefix+" reply")
	db.Exec("UPDATE messages SET message = 'Raw email' WHERE id = ?", msgID)
	db.Exec("INSERT INTO chat_messages_byemail (chatmsgid, msgid) VALUES (?, ?)", chatMsgID, msgID)
	return
}

func TestChatEmailOnlyForModeratorsWhoMaySeeTheChat(t *testing.T) {
	prefix := uniquePrefix("scope_chatmail")
	msgID, memberGroupID := chatEmailFixture(t, prefix, false)

	_, ownToken := scopeMod(t, prefix+"_own", memberGroupID)
	unrelated := CreateTestGroup(t, prefix+"_x")
	_, otherToken := scopeMod(t, prefix+"_other", unrelated)

	code, got := fetchMessageAs(t, msgID, ownToken)
	require.Equal(t, 200, code, "a moderator of the members' community may open the email")
	assert.Equal(t, "Raw email", got["message"])

	code, _ = fetchMessageAs(t, msgID, otherToken)
	assert.Equal(t, 404, code, "a moderator of an unrelated community may not")

	supportID := CreateTestUser(t, prefix+"_support", utils.SYSTEMROLE_SUPPORT)
	_, supportToken := CreateTestSession(t, supportID)
	code, _ = fetchMessageAs(t, msgID, supportToken)
	assert.Equal(t, 200, code, "Support may")
}

func TestChatEmailForWiderChatReview(t *testing.T) {
	prefix := uniquePrefix("scope_chatwider")
	db := database.DBConn
	msgID, memberGroupID := chatEmailFixture(t, prefix, true)
	db.Exec("UPDATE `groups` SET settings = JSON_SET(COALESCE(settings, '{}'), '$.widerchatreview', 1) WHERE id = ?", memberGroupID)

	modGroupID := CreateTestGroup(t, prefix+"_m")
	db.Exec("UPDATE `groups` SET settings = JSON_SET(COALESCE(settings, '{}'), '$.widerchatreview', 1) WHERE id = ?", modGroupID)
	modID, token := scopeMod(t, prefix+"_mod", modGroupID)
	db.Exec("UPDATE memberships SET settings = '{\"active\":1}' WHERE userid = ? AND groupid = ?", modID, modGroupID)

	code, got := fetchMessageAs(t, msgID, token)
	require.Equal(t, 200, code, "a wider reviewer may open the email behind a message in their review")
	assert.Equal(t, "Raw email", got["message"])
}

func ownerAddressID(t *testing.T, ownerID uint64) uint64 {
	var id uint64
	database.DBConn.Raw("SELECT id FROM users_addresses WHERE userid = ? LIMIT 1", ownerID).Scan(&id)
	require.NotZero(t, id)
	return id
}

func fetchAddressAs(t *testing.T, id uint64, token string) int {
	resp, err := getApp().Test(httptest.NewRequest("GET", "/api/address/"+strconv.FormatUint(id, 10)+"?jwt="+token, nil), -1)
	require.NoError(t, err)
	return resp.StatusCode
}

func TestAddressNotForModeratorOfUnrelatedCommunity(t *testing.T) {
	prefix := uniquePrefix("scope_addr_unrel")
	ownerID, _ := CreateFullTestUser(t, prefix+"_owner")
	addrID := ownerAddressID(t, ownerID)

	groupID := CreateTestGroup(t, prefix+"_g")
	_, token := scopeMod(t, prefix+"_mod", groupID)
	assert.Equal(t, 404, fetchAddressAs(t, addrID, token))
}

func TestAddressForModeratorWhoMaySeeTheChatItWasSharedIn(t *testing.T) {
	prefix := uniquePrefix("scope_addr_chat")
	db := database.DBConn
	ownerID, _ := CreateFullTestUser(t, prefix+"_owner")
	addrID := ownerAddressID(t, ownerID)

	groupID := CreateTestGroup(t, prefix+"_g")
	otherID := CreateTestUser(t, prefix+"_other", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, otherID, groupID, utils.ROLE_MEMBER)
	chatID := CreateTestChatRoom(t, ownerID, &otherID, nil, "User2User")
	db.Exec("INSERT INTO chat_messages (chatid, userid, type, message, date) VALUES (?, ?, ?, ?, NOW())",
		chatID, ownerID, utils.CHAT_MESSAGE_ADDRESS, strconv.FormatUint(addrID, 10))

	_, otherToken := CreateTestSession(t, otherID)
	assert.Equal(t, 200, fetchAddressAs(t, addrID, otherToken), "the person it was shared with")

	_, modToken := scopeMod(t, prefix+"_mod", groupID)
	assert.Equal(t, 200, fetchAddressAs(t, addrID, modToken), "a moderator of the recipient's community")

	unrelated := CreateTestGroup(t, prefix+"_x")
	_, unrelatedToken := scopeMod(t, prefix+"_unrel", unrelated)
	assert.Equal(t, 404, fetchAddressAs(t, addrID, unrelatedToken), "a moderator with no link to the chat")
}

func TestAddressForWiderChatReview(t *testing.T) {
	prefix := uniquePrefix("scope_addr_wider")
	db := database.DBConn
	ownerID, _ := CreateFullTestUser(t, prefix+"_owner")
	addrID := ownerAddressID(t, ownerID)

	groupID := CreateTestGroup(t, prefix+"_g")
	db.Exec("UPDATE `groups` SET settings = JSON_SET(COALESCE(settings, '{}'), '$.widerchatreview', 1) WHERE id = ?", groupID)
	otherID := CreateTestUser(t, prefix+"_other", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, otherID, groupID, utils.ROLE_MEMBER)
	chatID := CreateTestChatRoom(t, ownerID, &otherID, nil, "User2User")
	db.Exec("INSERT INTO chat_messages (chatid, userid, type, message, date, reviewrequired) VALUES (?, ?, ?, ?, NOW(), 1)",
		chatID, ownerID, utils.CHAT_MESSAGE_ADDRESS, strconv.FormatUint(addrID, 10))

	modGroupID := CreateTestGroup(t, prefix+"_m")
	db.Exec("UPDATE `groups` SET settings = JSON_SET(COALESCE(settings, '{}'), '$.widerchatreview', 1) WHERE id = ?", modGroupID)
	modID, token := scopeMod(t, prefix+"_mod", modGroupID)
	db.Exec("UPDATE memberships SET settings = '{\"active\":1}' WHERE userid = ? AND groupid = ?", modID, modGroupID)

	assert.Equal(t, 200, fetchAddressAs(t, addrID, token))
}
