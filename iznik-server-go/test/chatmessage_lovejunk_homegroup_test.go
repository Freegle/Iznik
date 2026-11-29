package test

import (
	"testing"

	"github.com/freegle/iznik-server-go/database"
	"github.com/gofiber/fiber/v2"
	"github.com/stretchr/testify/assert"
)

// A LoveJunk replier joins the post's home community, the copy with rippled_in = 0, and not a community the post
// rippled into, whichever row is read first.
func TestCreateChatMessageLoveJunkJoinsTheHomeCommunityOfARippledPost(t *testing.T) {
	db := database.DBConn
	_, homeGroupID, msgID, payload := loveJunkFixture(t, "ljhome")

	// The rippled-in copy is the older row, so a read with no order finds it first.
	rippledGroupID := CreateTestGroup(t, uniquePrefix("ljhome_rippled"))
	db.Exec("UPDATE messages_groups SET groupid = ?, rippled_in = 1 WHERE msgid = ? AND groupid = ?", rippledGroupID, msgID, homeGroupID)
	db.Exec("INSERT INTO messages_groups (msgid, groupid, arrival, collection, autoreposts, rippled_in) "+
		"VALUES (?, ?, DATE_SUB(NOW(), INTERVAL 15 MINUTE), 'Approved', 0, 0)", msgID, homeGroupID)

	resp := postLoveJunk(t, payload)
	assert.Equal(t, fiber.StatusOK, resp.StatusCode)

	var ljUserID uint64
	db.Raw("SELECT id FROM users WHERE ljuserid = ?", *payload.Ljuserid).Scan(&ljUserID)
	assert.NotZero(t, ljUserID, "the LoveJunk user exists")

	var inHome, inRippled int64
	db.Raw("SELECT COUNT(*) FROM memberships WHERE userid = ? AND groupid = ?", ljUserID, homeGroupID).Scan(&inHome)
	db.Raw("SELECT COUNT(*) FROM memberships WHERE userid = ? AND groupid = ?", ljUserID, rippledGroupID).Scan(&inRippled)
	assert.Equal(t, int64(1), inHome, "joined to the home community")
	assert.Equal(t, int64(0), inRippled, "not joined to a community the post rippled into")
}
