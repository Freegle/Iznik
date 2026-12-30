package test

import (
	"testing"

	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/user"
	"github.com/freegle/iznik-server-go/utils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// askForReply has asker write to member in a new chat, so many hours ago, expecting a reply. It returns the chat
// and the message.
func askForReply(t *testing.T, asker, member uint64, hoursAgo int) (chatid, msgid uint64) {
	db := database.DBConn
	chatid = CreateTestChatRoom(t, asker, &member, nil, utils.CHAT_TYPE_USER2USER)
	msgid = CreateTestChatMessage(t, chatid, asker, "Can you collect today?")
	require.NoError(t, db.Exec("UPDATE chat_messages SET date = NOW() - INTERVAL ? HOUR, replyexpected = 1, replyreceived = 0 WHERE id = ?", hoursAgo, msgid).Error)
	require.NoError(t, db.Exec("INSERT INTO users_expected (expecter, expectee, chatmsgid, value) VALUES (?, ?, ?, -1)", asker, member, msgid).Error)
	return chatid, msgid
}

func TestExpectedRepliesCountsOnlyRecentUnansweredMessages(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("expected")
	member := CreateTestUser(t, prefix+"_member", utils.SYSTEMROLE_USER)
	newAsker := func(name string) uint64 { return CreateTestUser(t, prefix+"_"+name, utils.SYSTEMROLE_USER) }
	require.NoError(t, db.Exec("UPDATE users SET lastaccess = NOW() WHERE id = ?", member).Error)

	askForReply(t, newAsker("old"), member, 32*24)
	yesterday, _ := askForReply(t, newAsker("yesterday"), member, 24)
	monthAgo, _ := askForReply(t, newAsker("month"), member, 30*24)
	_, answered := askForReply(t, newAsker("answered"), member, 24)
	require.NoError(t, db.Exec("UPDATE chat_messages SET replyreceived = 1 WHERE id = ?", answered).Error)
	askForReply(t, newAsker("justnow"), member, 0)
	// Somebody else was asked.
	askForReply(t, member, newAsker("other"), 24)

	assert.ElementsMatch(t, []uint64{yesterday, monthAgo}, user.GetExpectedReplies(member))
	info := user.GetUserInfo(member, 0)
	assert.EqualValues(t, 2, info.Expectedreply)
	assert.EqualValues(t, 2, info.Expectedreplies)

	// Not on the site since, so there has been no chance to reply.
	require.NoError(t, db.Exec("UPDATE users SET lastaccess = NOW() - INTERVAL 2 DAY WHERE id = ?", member).Error)
	assert.Equal(t, []uint64{monthAgo}, user.GetExpectedReplies(member))
}

func TestExpectedRepliesCountsAMessageDatedLaterThanItWasWritten(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("expectedchanged")
	member, asker := CreateTestUser(t, prefix+"_member", utils.SYSTEMROLE_USER), CreateTestUser(t, prefix+"_asker", utils.SYSTEMROLE_USER)
	require.NoError(t, db.Exec("UPDATE users SET lastaccess = NOW() WHERE id = ?", member).Error)
	third := CreateTestUser(t, prefix+"_third", utils.SYSTEMROLE_USER)
	elsewhere := CreateTestChatRoom(t, asker, &third, nil, utils.CHAT_TYPE_USER2USER)
	write := func(messages, hoursAgo int) {
		for i := 0; i < messages; i++ {
			id := CreateTestChatMessage(t, elsewhere, asker, "Hello")
			require.NoError(t, db.Exec("UPDATE chat_messages SET date = NOW() - INTERVAL ? HOUR WHERE id = ?", hoursAgo, id).Error)
		}
	}

	// A reply to a bulk offer, first sent months ago and changed yesterday. Messages written after it have
	// earlier dates, the first of them only just recent enough to count.
	write(20, 120*24)
	changed, _ := askForReply(t, asker, member, 24)
	write(20, 31*24-1)

	assert.Equal(t, []uint64{changed}, user.GetExpectedReplies(member))
}
