package test

import (
	"testing"

	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/utils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Delete as Spam is a recorded moderator action: the member's log names the moderator and the
// community. The post keeps its RFC822 id: that id is unique, so the same spam mail arriving
// again fails as a duplicate and is dropped instead of coming back into the pending queue.
func TestSpamLeavesLogEntryAndKeepsMessageId(t *testing.T) {
	prefix := uniquePrefix("spam_log")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	poster := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	mod := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, poster, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, mod, groupID, utils.ROLE_MODERATOR)
	_, token := CreateTestSession(t, mod)

	msgID := createPendingMessage(t, poster, groupID, prefix)
	db.Exec("UPDATE messages SET messageid = ? WHERE id = ?", prefix+"@test.invalid", msgID)

	status, body := postModAction(t, token, msgID, "Spam", groupID)
	require.Equal(t, 200, status, body)

	var logs int64
	db.Raw("SELECT COUNT(*) FROM logs WHERE type = 'Message' AND msgid = ? AND groupid = ? AND byuser = ? AND user = ?",
		msgID, groupID, mod, poster).Scan(&logs)
	assert.Equal(t, int64(1), logs, "the moderator's Delete as Spam is logged against the member")

	var messageid *string
	db.Raw("SELECT messageid FROM messages WHERE id = ?", msgID).Scan(&messageid)
	if assert.NotNil(t, messageid, "the spam post keeps its message id") {
		assert.Equal(t, prefix+"@test.invalid", *messageid, "so the same mail arriving again is refused as a duplicate")
	}
}
