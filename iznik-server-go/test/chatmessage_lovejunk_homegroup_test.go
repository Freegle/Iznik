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
	_, rippledGroupID, msgID, payload := loveJunkFixture(t, "ljhome")

	// The fixture's community becomes the rippled-in copy, and a newer community is the home one. The copy is the
	// older row on the lower community id, so a read with no order, by either, finds it first.
	homeGroupID := CreateTestGroup(t, uniquePrefix("ljhome_home"))
	db.Exec("UPDATE messages_groups SET rippled_in = 1 WHERE msgid = ? AND groupid = ?", msgID, rippledGroupID)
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

// A deleted copy of the post is not a community to join: the replier joins the live home copy.
func TestCreateChatMessageLoveJunkSkipsADeletedHomeCopy(t *testing.T) {
	db := database.DBConn
	_, deletedGroupID, msgID, payload := loveJunkFixture(t, "ljdeleted")

	// The deleted copy is on the lower community id, so a read that ignores deleted finds it first.
	liveGroupID := CreateTestGroup(t, uniquePrefix("ljdeleted_live"))
	db.Exec("UPDATE messages_groups SET deleted = 1 WHERE msgid = ? AND groupid = ?", msgID, deletedGroupID)
	db.Exec("INSERT INTO messages_groups (msgid, groupid, arrival, collection, autoreposts, rippled_in) "+
		"VALUES (?, ?, DATE_SUB(NOW(), INTERVAL 15 MINUTE), 'Approved', 0, 0)", msgID, liveGroupID)

	resp := postLoveJunk(t, payload)
	assert.Equal(t, fiber.StatusOK, resp.StatusCode)

	var ljUserID uint64
	db.Raw("SELECT id FROM users WHERE ljuserid = ?", *payload.Ljuserid).Scan(&ljUserID)
	assert.NotZero(t, ljUserID, "the LoveJunk user exists")

	var inLive, inDeleted int64
	db.Raw("SELECT COUNT(*) FROM memberships WHERE userid = ? AND groupid = ?", ljUserID, liveGroupID).Scan(&inLive)
	db.Raw("SELECT COUNT(*) FROM memberships WHERE userid = ? AND groupid = ?", ljUserID, deletedGroupID).Scan(&inDeleted)
	assert.Equal(t, int64(1), inLive, "joined to the community with the live copy")
	assert.Equal(t, int64(0), inDeleted, "not joined to the community whose copy was deleted")
}
