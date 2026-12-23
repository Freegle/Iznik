package test

import (
	"testing"

	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/utils"
	"github.com/gofiber/fiber/v2"
	"github.com/stretchr/testify/assert"
)

// A banned member cannot reply to a post in the app, as they cannot through a LoveJunk link. The rule is
// message.ReplyRefused: a ban is site-wide, so it refuses a reply to any post. The batch applies the same rule to the
// chat line.
func TestCreateChatMessage_ReplyRefusedWhenBanned(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("replybanone")

	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	msgID := CreateTestMessage(t, posterID, "OFFER: reply-banned-one test item", 51.5, -0.1)

	bannedID := CreateTestUser(t, prefix+"_banned", utils.SYSTEMROLE_USER)
	db.Exec("UPDATE users SET banned = NOW() WHERE id = ?", bannedID)

	assert.Equal(t, fiber.StatusForbidden, postInterestedReply(t, bannedID, posterID, msgID, ""),
		"a banned replier is refused")

	var written int64
	db.Raw("SELECT COUNT(*) FROM chat_messages WHERE userid = ? AND refmsgid = ?", bannedID, msgID).Scan(&written)
	assert.Equal(t, int64(0), written, "a refused reply writes no chat message")
}
