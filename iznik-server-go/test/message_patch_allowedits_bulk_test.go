package test

import (
	"testing"

	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/utils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// On an automatic split post the item list can only be recounted or have items taken off, which is the number left, so
// a moderated member on a community that stops moderated members editing can still change it.
func TestPatchMessageSplitPostItemListIsNotContentForAModeratedMember(t *testing.T) {
	db := database.DBConn
	f := newSplitFixture(t, uniquePrefix("allowedits_split"))
	db.Exec("UPDATE memberships SET ourPostingStatus = 'MODERATED' WHERE userid = ? AND groupid = ?", f.ownerID, f.groupID)
	db.Exec("UPDATE `groups` SET settings = JSON_OBJECT('allowedits', JSON_OBJECT('moderated', 0, 'group', 1)) WHERE id = ?", f.groupID)

	status, body := splitPatch(t, f.token, map[string]interface{}{
		"id":        f.msgID,
		"bulkitems": []map[string]interface{}{{"id": f.sofaID, "quantity": 3}, {"id": f.bedID, "quantity": 1}},
	})
	require.Equal(t, 200, status, body)

	var counts struct{ Availableinitially, Availablenow int }
	db.Table("messages").Select("availableinitially, availablenow").Where("id = ?", f.msgID).Scan(&counts)
	assert.Equal(t, 4, counts.Availableinitially)
	assert.Equal(t, 4, counts.Availablenow)
}

// A clearance is not a split: its item list is content, so the same change is refused.
func TestPatchMessageClearanceItemListIsStillContentForAModeratedMember(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("allowedits_clr")
	groupID := CreateTestGroup(t, prefix)
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)
	grantClearance(t, userID)
	db.Exec("UPDATE memberships SET ourPostingStatus = 'MODERATED' WHERE userid = ? AND groupid = ?", userID, groupID)
	db.Exec("UPDATE `groups` SET settings = JSON_OBJECT('allowedits', JSON_OBJECT('moderated', 0, 'group', 1)) WHERE id = ?", groupID)
	msgID := CreateTestMessage(t, userID, groupID, prefix+" clearance", 52.5, -1.8)
	deskID := addBulkItem(t, msgID, "Desk", 1, "Good")

	status, _ := splitPatch(t, getToken(t, userID), map[string]interface{}{
		"id":        msgID,
		"bulkitems": []map[string]interface{}{{"id": deskID, "name": "Desk", "quantity": 5}},
	})
	assert.Equal(t, 403, status)

	var qty int
	db.Table("messages_bulk_items").Select("quantity").Where("id = ?", deskID).Scan(&qty)
	assert.Equal(t, 1, qty)
}
