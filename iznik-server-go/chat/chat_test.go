package chat

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/utils"
)

// createTestModeratorUser makes a minimal system-role Moderator user directly. The test
// package's CreateTestUser cannot be used here: importing package test from package chat
// would be a cycle, since test imports chat.
func createTestModeratorUser(t *testing.T, prefix string) uint64 {
	db := database.DBConn
	fullname := fmt.Sprintf("Test User %s", prefix)

	result := db.Table("users").Create(map[string]interface{}{
		"firstname":  "Test",
		"lastname":   prefix,
		"fullname":   fullname,
		"systemrole": utils.SYSTEMROLE_MODERATOR,
		"settings":   `{"mylocation": {"lat": 55.9533, "lng": -3.1883}}`,
	})
	if result.Error != nil {
		t.Fatalf("Failed to create moderator user: %v", result.Error)
	}

	var userID uint64
	db.Table("users").Select("id").Where("fullname = ?", fullname).Order("id DESC").Limit(1).Scan(&userID)
	if userID == 0 {
		t.Fatalf("Moderator user created but ID not found for fullname=%s", fullname)
	}

	return userID
}

func init() {
	database.InitDatabase()
}

func TestChatMessageQueryTableName(t *testing.T) {
	// ChatMessageQuery struct should map to correct table
	var cmq ChatMessageQuery
	assert.Equal(t, "chat_messages", cmq.TableName())
}

func TestChatRoomTableName(t *testing.T) {
	// ChatRoom struct should map to correct table
	var cr ChatRoom
	assert.Equal(t, "chat_rooms", cr.TableName())
}

func TestChatRosterEntryTableName(t *testing.T) {
	// ChatRosterEntry struct should map to correct table
	var cre ChatRosterEntry
	assert.Equal(t, "chat_roster", cre.TableName())
}

func TestCanSeeChatRoomSameUser(t *testing.T) {
	// User should be able to see their own chat room
	result := canSeeChatRoom(1, 1, 2)
	assert.True(t, result)
}

func TestCanSeeChatRoomOtherUser(t *testing.T) {
	// User should not be able to see chat room they're not part of, and are not a moderator of
	result := canSeeChatRoom(1, 2, 3)
	assert.False(t, result)
}

func TestCanSeeChatRoomSecondUser(t *testing.T) {
	// Second user should be able to see chat room they're part of
	result := canSeeChatRoom(2, 1, 2)
	assert.True(t, result)
}

func TestCanSeeChatRoomZeroUser(t *testing.T) {
	// User ID 0 means unauthenticated; cannot see any chat room
	result := canSeeChatRoom(0, 1, 2)
	assert.False(t, result)
}

func TestCanSeeChatRoomModerator(t *testing.T) {
	// A moderator is a national pool, never scoped to a community, so they can see
	// any chat room even when they're not a participant.
	modID := createTestModeratorUser(t, fmt.Sprintf("canseechatroommod_%d", time.Now().UnixNano()))
	result := canSeeChatRoom(modID, 1, 2)
	assert.True(t, result)
}

func TestCheckHoldConflictNilMessage(t *testing.T) {
	// Nil message should return false
	result := checkHoldConflict(nil, 1)
	assert.False(t, result)
}

func TestCheckHoldConflictNoHold(t *testing.T) {
	// Message without hold should return false
	msg := &reviewMessage{
		HeldBy: uint64(0),
	}
	result := checkHoldConflict(msg, 1)
	assert.False(t, result)
}

func TestCheckHoldConflictDifferentUser(t *testing.T) {
	// Message held by different user should return true (conflict)
	msg := &reviewMessage{
		HeldBy: uint64(2),
	}
	result := checkHoldConflict(msg, 1)
	assert.True(t, result)
}

func TestCheckHoldConflictSameUser(t *testing.T) {
	// Message held by same user should return false (no conflict)
	msg := &reviewMessage{
		HeldBy: uint64(1),
	}
	result := checkHoldConflict(msg, 1)
	assert.False(t, result)
}

func TestChatRoomJSONMarshal(t *testing.T) {
	// Test ChatRoom marshals/unmarshals correctly (only fields that exist in the struct)
	cr := ChatRoom{
		ID:       1,
		Chattype: "User2User",
		User1:    2,
		User2:    3,
	}

	data, err := json.Marshal(cr)
	require.NoError(t, err)

	var cr2 ChatRoom
	err = json.Unmarshal(data, &cr2)
	require.NoError(t, err)
	assert.Equal(t, cr.ID, cr2.ID)
	assert.Equal(t, cr.User1, cr2.User1)
	assert.Equal(t, cr.User2, cr2.User2)
	assert.Equal(t, cr.Chattype, cr2.Chattype)
}

func TestChatRoomListEntryJSONMarshal(t *testing.T) {
	// Test ChatRoomListEntry (which has Status) marshals/unmarshals correctly
	cr := ChatRoomListEntry{
		ID:     1,
		User1:  2,
		User2:  3,
		Status: "ACTIVE",
	}

	data, err := json.Marshal(cr)
	require.NoError(t, err)

	var cr2 ChatRoomListEntry
	err = json.Unmarshal(data, &cr2)
	require.NoError(t, err)
	assert.Equal(t, cr.ID, cr2.ID)
	assert.Equal(t, cr.User1, cr2.User1)
	assert.Equal(t, cr.User2, cr2.User2)
	assert.Equal(t, cr.Status, cr2.Status)
}

func TestChatMessageJSONMarshal(t *testing.T) {
	// Test ChatMessage marshals/unmarshals correctly
	now := time.Now().Truncate(time.Second)
	msg := ChatMessage{
		ID:      1,
		Chatid:  2,
		Userid:  3,
		Message: "Test message",
		Date:    now,
		Type:    "Default",
	}

	data, err := json.Marshal(msg)
	require.NoError(t, err)

	var msg2 ChatMessage
	err = json.Unmarshal(data, &msg2)
	require.NoError(t, err)
	assert.Equal(t, msg.ID, msg2.ID)
	assert.Equal(t, msg.Chatid, msg2.Chatid)
	assert.Equal(t, msg.Message, msg2.Message)
	assert.Equal(t, msg.Type, msg2.Type)
}

func TestChatMessageQueryJSONMarshal(t *testing.T) {
	// Test ChatMessageQuery marshals/unmarshals correctly (embeds ChatMessage fields)
	now := time.Now().Truncate(time.Second)
	cmq := ChatMessageQuery{
		ChatMessage: ChatMessage{
			ID:      1,
			Chatid:  2,
			Userid:  3,
			Message: "Query message",
			Date:    now,
			Type:    "Default",
		},
	}

	data, err := json.Marshal(cmq)
	require.NoError(t, err)

	var cmq2 ChatMessageQuery
	err = json.Unmarshal(data, &cmq2)
	require.NoError(t, err)
	assert.Equal(t, cmq.ID, cmq2.ID)
	assert.Equal(t, cmq.Chatid, cmq2.Chatid)
	assert.Equal(t, cmq.Message, cmq2.Message)
	assert.Equal(t, cmq.Type, cmq2.Type)
}

func TestChatRosterEntryJSONMarshal(t *testing.T) {
	// Test ChatRosterEntry marshals/unmarshals correctly
	now := time.Now().Truncate(time.Second)
	cre := ChatRosterEntry{
		Id:     1,
		Chatid: 2,
		Userid: 3,
		Date:   &now,
		Status: "Online",
	}

	data, err := json.Marshal(cre)
	require.NoError(t, err)

	var cre2 ChatRosterEntry
	err = json.Unmarshal(data, &cre2)
	require.NoError(t, err)
	assert.Equal(t, cre.Id, cre2.Id)
	assert.Equal(t, cre.Chatid, cre2.Chatid)
	assert.Equal(t, cre.Userid, cre2.Userid)
	assert.Equal(t, cre.Status, cre2.Status)
}

func TestFetchChatMessagesEmpty(t *testing.T) {
	// Fetching messages for non-existent chat should return empty slice
	messages := FetchChatMessages(999999999, 1, 10, 0, false, false)
	assert.NotNil(t, messages)
	assert.Len(t, messages, 0)
}

func TestUpdateMessageCountsEmpty(t *testing.T) {
	db := database.DBConn
	require.NotNil(t, db)

	// Should not error on non-existent chat
	updateMessageCounts(db, 999999999)
	// If we got here without panicking, test passes
	assert.True(t, true)
}

func TestFetchReviewMessageNotFound(t *testing.T) {
	db := database.DBConn
	require.NotNil(t, db)

	// Fetching non-existent message should return nil
	msg := fetchReviewMessage(db, 999999999)
	assert.Nil(t, msg)
}

func TestChatRoomListEntryStatusValues(t *testing.T) {
	// Test common roster status values are strings (Status lives in ChatRoomListEntry, not ChatRoom)
	cr := ChatRoomListEntry{
		Status: "ACTIVE",
	}
	assert.Equal(t, "ACTIVE", cr.Status)

	cr.Status = "LEFT"
	assert.Equal(t, "LEFT", cr.Status)

	cr.Status = "BLOCKED"
	assert.Equal(t, "BLOCKED", cr.Status)
}

func TestChatMessageTypeValues(t *testing.T) {
	// Test common message type values
	msg := ChatMessage{
		Type: "Default",
	}
	assert.Equal(t, "Default", msg.Type)

	msg.Type = "ModMail"
	assert.Equal(t, "ModMail", msg.Type)

	msg.Type = "System"
	assert.Equal(t, "System", msg.Type)

	msg.Type = "Interested"
	assert.Equal(t, "Interested", msg.Type)
}

func TestGetSnippetReportShowsReporterComment(t *testing.T) {
	// Reproduces Discourse #10182/68810: a member reports a post via the app
	// and adds a comment, but the boilerplate report text (which includes a
	// full message URL) pushes the reporter's comment past the snippet's
	// 100-char cutoff, so mods only see the report, never why it was made.
	chatmsg := "I'm reporting this post as inappropriate:\n" +
		"https://www.ilovefreegle.org/message/68810\n\n" +
		"Reason: Possible scam\n\n" +
		"Additional details: \"it may be a medicine, not sure though\""

	snippet := getSnippet(utils.CHAT_MESSAGE_INTERESTED, chatmsg, "")

	assert.Contains(t, snippet, "it may be a medicine, not sure though")
}

func TestChatMessageImageID(t *testing.T) {
	// Message without image has nil Imageid
	msgWithoutImage := ChatMessage{}
	assert.Nil(t, msgWithoutImage.Imageid)

	// Message with image has non-nil Imageid
	imgID := uint64(42)
	msgWithImage := ChatMessage{
		Imageid: &imgID,
	}
	assert.NotNil(t, msgWithImage.Imageid)
	assert.Equal(t, uint64(42), *msgWithImage.Imageid)
}

func TestGetSnippetInterestedWithoutReportBoilerplate(t *testing.T) {
	// A plain "Interested" reply carries no report boilerplate, so it takes
	// the same truncation the default case does: short replies unchanged,
	// long ones cut at 100 characters.
	short := "Is this still available? I could collect tomorrow."
	assert.Equal(t, short, getSnippet(utils.CHAT_MESSAGE_INTERESTED, short, ""))

	long := ""
	for i := 0; i < 15; i++ {
		long += "0123456789"
	}
	snippet := getSnippet(utils.CHAT_MESSAGE_INTERESTED, long, "")
	assert.Equal(t, 100, len(snippet))
	assert.Equal(t, long[:100], snippet)
}

func TestGetSnippetReportTruncatesLongComment(t *testing.T) {
	// A reporter's comment longer than the snippet allows is cut at 100
	// characters, after the "Reported: " prefix.
	comment := ""
	for i := 0; i < 12; i++ {
		comment += "abcdefghij"
	}
	chatmsg := "I'm reporting this post as inappropriate:\n" +
		"https://www.ilovefreegle.org/message/68810\n\n" +
		"Reason: Possible scam\n\n" +
		"Additional details: \"" + comment + "\""

	snippet := getSnippet(utils.CHAT_MESSAGE_INTERESTED, chatmsg, "")
	assert.Equal(t, "Reported: "+comment[:100], snippet)
}

func TestGetSnippetReportWithEmptyCommentFallsThrough(t *testing.T) {
	// The boilerplate with an empty comment has nothing to surface, so the
	// snippet is the ordinary truncation of the whole message.
	chatmsg := "I'm reporting this post as inappropriate:\n" +
		"https://www.ilovefreegle.org/message/68810\n\n" +
		"Reason: Possible scam\n\n" +
		"Additional details: \"\""

	snippet := getSnippet(utils.CHAT_MESSAGE_INTERESTED, chatmsg, "")
	assert.NotContains(t, snippet, "Reported:")
	assert.Equal(t, 100, len(snippet))
	assert.Equal(t, chatmsg[:100], snippet)
}

func TestGetSnippetCompletedWordingFollowsPostType(t *testing.T) {
	// A WANTED that is completed is not "taken": the poster no longer needs it.
	assert.Equal(t, "Item is no longer available", getSnippet(utils.CHAT_MESSAGE_COMPLETED, "", utils.OFFER))
	assert.Equal(t, "No longer looking for this", getSnippet(utils.CHAT_MESSAGE_COMPLETED, "", utils.WANTED))
	assert.Equal(t, "Thanks", getSnippet(utils.CHAT_MESSAGE_COMPLETED, "Thanks", utils.WANTED))
}

// A member whose name is split across firstname and lastname (fullname NULL) still
// gets a chat name, and reading the NULL does not raise a scan error.
func TestGetChatNameFallsBackToFirstAndLastName(t *testing.T) {
	db := database.DBConn

	row := map[string]interface{}{"firstname": "Pat", "lastname": "Example", "added": gorm.Expr("NOW()")}
	require.NoError(t, db.Table("users").Create(row).Error)
	otherID, _ := row["@id"].(int64)
	require.NotZero(t, otherID)
	t.Cleanup(func() { db.Exec("DELETE FROM users WHERE id = ?", otherID) })

	name := getChatName(db, utils.CHAT_TYPE_USER2USER, uint64(otherID), 1, 1)
	assert.Equal(t, "Pat Example", name)

	// An empty fullname is as good as NULL: it also falls back to the split name.
	db.Exec("UPDATE users SET fullname = '' WHERE id = ?", otherID)
	assert.Equal(t, "Pat Example", getChatName(db, utils.CHAT_TYPE_USER2USER, uint64(otherID), 1, 1))
}

// A moderator sees a member-to-mods chat under the member's name. A member with no fullname is
// named from their first and last name, and reading the NULL does not raise a scan error, which
// was Sentry GO-9K from the ModTools chat review queue.
func TestGetChatNameForModsFallsBackToFirstAndLastName(t *testing.T) {
	db := database.DBConn

	row := map[string]interface{}{"firstname": "Pat", "lastname": "Example", "added": gorm.Expr("NOW()")}
	require.NoError(t, db.Table("users").Create(row).Error)
	memberID, _ := row["@id"].(int64)
	require.NotZero(t, memberID)
	t.Cleanup(func() { db.Exec("DELETE FROM users WHERE id = ?", memberID) })

	assert.Equal(t, "Pat Example", getChatName(db, utils.CHAT_TYPE_USER2MOD, uint64(memberID), 0, 1))
}
