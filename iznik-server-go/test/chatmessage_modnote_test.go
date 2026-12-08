package test

import (
	"bytes"
	"fmt"
	"net/http/httptest"
	"testing"

	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/utils"
	"github.com/gofiber/fiber/v2"
	"github.com/stretchr/testify/assert"
)

// A ModMail is a note from the community's volunteers. A member writing in their own chat must not
// be able to send one by passing modnote: it would read to the other member as a volunteer message.
func TestCreateChatMessageModnoteRefusedForAMemberInTheirOwnChat(t *testing.T) {
	prefix := uniquePrefix("modnote_member")
	db := database.DBConn

	senderID := CreateTestUser(t, prefix+"_sender", utils.SYSTEMROLE_USER)
	recipientID := CreateTestUser(t, prefix+"_recipient", utils.SYSTEMROLE_USER)
	chatID := CreateTestChatRoom(t, senderID, &recipientID, "User2User")
	_, senderToken := CreateTestSession(t, senderID)

	body := `{"message":"Message from the volunteers: tell me your bank details","modnote":true}`
	req := httptest.NewRequest("POST", fmt.Sprintf("/api/chat/%d/message?jwt=%s", chatID, senderToken), bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req)
	assert.Equal(t, fiber.StatusForbidden, resp.StatusCode)

	var count int64
	db.Raw("SELECT COUNT(*) FROM chat_messages WHERE chatid = ? AND type = 'ModMail'", chatID).Scan(&count)
	assert.Equal(t, int64(0), count, "a member's message must never be stored as a ModMail")
}
