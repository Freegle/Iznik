package test

import (
	"testing"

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
