package test

import (
	"testing"

	"github.com/freegle/iznik-server-go/chat"
	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/utils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

const volunteerChatsSince = "2020-01-01"

func TestVolunteerSeesTheRightMemberChats(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("volchats")

	volunteer := CreateTestUser(t, prefix+"_vol", utils.SYSTEMROLE_MODERATOR)
	member := CreateTestUser(t, prefix+"_member", utils.SYSTEMROLE_USER)
	moderates, owns, backup, belongs, elsewhere := CreateTestGroup(t, prefix+"_a"), CreateTestGroup(t, prefix+"_b"),
		CreateTestGroup(t, prefix+"_c"), CreateTestGroup(t, prefix+"_d"), CreateTestGroup(t, prefix+"_e")
	CreateTestMembership(t, volunteer, moderates, utils.ROLE_MODERATOR)
	CreateTestMembership(t, volunteer, owns, utils.ROLE_OWNER)
	CreateTestMembership(t, volunteer, belongs, utils.ROLE_MEMBER)
	backupMembership := CreateTestMembership(t, volunteer, backup, utils.ROLE_MODERATOR)
	require.NoError(t, db.Exec("UPDATE memberships SET settings = ? WHERE id = ?", `{"active":0}`, backupMembership).Error)

	chatIn := func(user uint64, group uint64) uint64 { return CreateTestChatRoom(t, user, nil, &group, "User2Mod") }
	inModerated, inOwned, inBackup := chatIn(member, moderates), chatIn(member, owns), chatIn(member, backup)
	ownInModerated, ownWhereMember := chatIn(volunteer, moderates), chatIn(volunteer, belongs)

	// None of these should be found.
	chatIn(member, belongs)
	chatIn(volunteer, elsewhere)
	CreateTestChatRoom(t, volunteer, nil, &moderates, "Mod2Mod")
	old := chatIn(member, moderates)
	require.NoError(t, db.Exec("UPDATE chat_rooms SET latestmessage = '2019-12-31' WHERE id = ?", old).Error)
	for _, closed := range []uint64{chatIn(member, moderates), chatIn(volunteer, belongs)} {
		require.NoError(t, db.Exec("INSERT INTO chat_roster (chatid, userid, status, date) VALUES (?, ?, ?, NOW())",
			closed, volunteer, utils.CHAT_STATUS_CLOSED).Error)
	}
	// The member closing a chat makes no difference to the volunteer.
	require.NoError(t, db.Exec("INSERT INTO chat_roster (chatid, userid, status, date) VALUES (?, ?, ?, NOW())",
		inOwned, member, utils.CHAT_STATUS_CLOSED).Error)

	expected := []uint64{inModerated, inOwned, ownInModerated, ownWhereMember}
	assert.ElementsMatch(t, expected, chat.ModeratorUser2ModChatIDs(db, volunteer, true, volunteerChatsSince))
	assert.ElementsMatch(t, append(expected, inBackup),
		chat.ModeratorUser2ModChatIDs(db, volunteer, false, volunteerChatsSince))

	assert.Empty(t, chat.ModeratorUser2ModChatIDs(db, CreateTestUser(t, prefix+"_none", utils.SYSTEMROLE_USER), true,
		volunteerChatsSince))
}

// The ModTools badge asks this all day. It should cost what the volunteer's own recent chats cost, not every
// community's recent chats, nor the whole history of the volunteer's community.
func TestVolunteerChatLookupReadsNeitherEverybodysChatsNorAWholeHistory(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("volchatcost")

	volunteer := CreateTestUser(t, prefix+"_vol", utils.SYSTEMROLE_MODERATOR)
	member := CreateTestUser(t, prefix+"_member", utils.SYSTEMROLE_USER)
	mine, other := CreateTestGroup(t, prefix+"_mine"), CreateTestGroup(t, prefix+"_other")
	CreateTestMembership(t, volunteer, mine, utils.ROLE_MODERATOR)
	wanted := CreateTestChatRoom(t, member, nil, &mine, "User2Mod")

	const many = 3000
	defer db.Exec("DELETE FROM chat_rooms WHERE groupid IN (?, ?)", mine, other)
	addChats := func(group uint64, latest string) {
		require.NoError(t, db.Exec("INSERT INTO chat_rooms (chattype, user1, groupid, latestmessage) "+
			"WITH RECURSIVE n (i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 1000) "+
			"SELECT 'User2Mod', ?, ?, ? FROM n CROSS JOIN (SELECT 1 UNION ALL SELECT 2 UNION ALL SELECT 3) three",
			member, group, latest).Error)
	}
	addChats(mine, "2015-06-01")
	addChats(other, "2026-06-01")

	var found []uint64
	n := rowsRead(t, func(tx *gorm.DB) {
		// Rows skipped inside an index are not counted unless this is off.
		require.NoError(t, tx.Exec("SET SESSION optimizer_switch = 'index_condition_pushdown=off'").Error)
		defer tx.Exec("SET SESSION optimizer_switch = 'index_condition_pushdown=default'")
		found = chat.ModeratorUser2ModChatIDs(tx, volunteer, true, volunteerChatsSince)
	})
	assert.Equal(t, []uint64{wanted}, found)
	assert.Less(t, n, int64(many/10), "rows read to find one chat")
}
