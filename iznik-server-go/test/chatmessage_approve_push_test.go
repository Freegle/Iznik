package test

import (
	"testing"

	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/utils"
	"github.com/stretchr/testify/assert"
)

// A message held for review was never pushed: the batch chat processor queues the push only for a message that
// passes its checks, and skips it for a held one. When a moderator approves it the recipients must be pushed then,
// as they are emailed (the "Chat message N approved" log row), or they hear nothing until they next open the app.
func TestApproveChatMessageQueuesThePushForTheRecipients(t *testing.T) {
	_, _, _, _, msgID, modToken := setupModerationData(t)

	assert.Equal(t, int64(0), pushesQueuedFor(msgID), "a held message has no push queued")

	resp := postChatmessages(t, "/api/chatmessages", map[string]interface{}{
		"id":     msgID,
		"action": "Approve",
	}, modToken)
	assert.Equal(t, 200, resp.StatusCode)

	assert.Equal(t, int64(1), pushesQueuedFor(msgID), "approving the message queues its push once")
}

// Rejecting a held message must not push it.
func TestRejectChatMessageDoesNotQueueAPush(t *testing.T) {
	_, _, _, _, msgID, modToken := setupModerationData(t)

	resp := postChatmessages(t, "/api/chatmessages", map[string]interface{}{
		"id":     msgID,
		"action": "Reject",
	}, modToken)
	assert.Equal(t, 200, resp.StatusCode)

	assert.Equal(t, int64(0), pushesQueuedFor(msgID))
}

// A held message must not reopen a chat the recipient had closed: nothing has been delivered yet. Approving it
// delivers it, so the chat reopens then. Rejecting it reopens nothing.
func TestApproveChatMessageReopensAClosedChat(t *testing.T) {
	_, userID, _, chatID, msgID, modToken := setupModerationData(t)
	db := database.DBConn

	db.Exec("INSERT INTO chat_roster (chatid, userid, status, date) VALUES (?, ?, ?, NOW()) "+
		"ON DUPLICATE KEY UPDATE status = VALUES(status)", chatID, userID, utils.CHAT_STATUS_CLOSED)

	resp := postChatmessages(t, "/api/chatmessages", map[string]interface{}{
		"id":     msgID,
		"action": "Approve",
	}, modToken)
	assert.Equal(t, 200, resp.StatusCode)

	var status string
	db.Raw("SELECT status FROM chat_roster WHERE chatid = ? AND userid = ?", chatID, userID).Scan(&status)
	assert.Equal(t, utils.CHAT_STATUS_OFFLINE, status, "approving the message reopens the closed chat")
}

func TestRejectChatMessageDoesNotReopenAClosedChat(t *testing.T) {
	_, userID, _, chatID, msgID, modToken := setupModerationData(t)
	db := database.DBConn

	db.Exec("INSERT INTO chat_roster (chatid, userid, status, date) VALUES (?, ?, ?, NOW()) "+
		"ON DUPLICATE KEY UPDATE status = VALUES(status)", chatID, userID, utils.CHAT_STATUS_CLOSED)

	resp := postChatmessages(t, "/api/chatmessages", map[string]interface{}{
		"id":     msgID,
		"action": "Reject",
	}, modToken)
	assert.Equal(t, 200, resp.StatusCode)

	var status string
	db.Raw("SELECT status FROM chat_roster WHERE chatid = ? AND userid = ?", chatID, userID).Scan(&status)
	assert.Equal(t, utils.CHAT_STATUS_CLOSED, status, "a rejected message delivers nothing, so the chat stays closed")
}

// Approving a reply that rippling still holds delivers nothing to the poster, so a chat the poster closed stays
// closed until the batch releases the reply.
func TestApproveChatMessageHeldByRipplingDoesNotReopenAClosedChat(t *testing.T) {
	_, userID, groupID, chatID, msgID, modToken := setupModerationData(t)
	db := database.DBConn
	postID := CreateTestMessage(t, userID, groupID, "OFFER: ripple held approve test", 51.5, -0.1)

	db.Exec("INSERT INTO chat_roster (chatid, userid, status, date) VALUES (?, ?, ?, NOW()) "+
		"ON DUPLICATE KEY UPDATE status = VALUES(status)", chatID, userID, utils.CHAT_STATUS_CLOSED)
	db.Exec("INSERT INTO rippling_held_replies (chatid, chatmsgid, msgid, replieruserid, status) "+
		"VALUES (?, ?, ?, ?, 'held')", chatID, msgID, postID, userID)
	defer db.Exec("DELETE FROM rippling_held_replies WHERE chatmsgid = ?", msgID)

	resp := postChatmessages(t, "/api/chatmessages", map[string]interface{}{
		"id":     msgID,
		"action": "Approve",
	}, modToken)
	assert.Equal(t, 200, resp.StatusCode)

	var status string
	db.Raw("SELECT status FROM chat_roster WHERE chatid = ? AND userid = ?", chatID, userID).Scan(&status)
	assert.Equal(t, utils.CHAT_STATUS_CLOSED, status)
}
