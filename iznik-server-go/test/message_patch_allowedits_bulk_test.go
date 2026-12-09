package test

import (
	"fmt"
	"net/http/httptest"
	"strings"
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

// A signed-in owner who calls the TrashNothing route without a partner key is an ordinary member, so the rule applies.
func TestPatchMessageByTNWithoutAPartnerKeyIsRefusedForAModeratedMember(t *testing.T) {
	db := database.DBConn
	msgID, token, _, _, _ := partnerEditFixture(t, "allowedits_tnjwt")
	tnPostID := fmt.Sprintf("tn-allowedits-%d", msgID)
	db.Exec("UPDATE messages SET tnpostid = ?, textbody = 'original text' WHERE id = ?", tnPostID, msgID)

	body := strings.NewReader(`{"textbody":"edited text"}`)
	req := httptest.NewRequest("PATCH", "/api/message/tn/"+tnPostID+"?jwt="+token, body)
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, -1)
	require.NoError(t, err)
	assert.Equal(t, 403, resp.StatusCode)

	var text string
	db.Raw("SELECT textbody FROM messages WHERE id = ?", msgID).Scan(&text)
	assert.Equal(t, "original text", text, "the post is unchanged")
}

// The real partner call on the same route is not refused.
func TestPatchMessageByTNWithAPartnerKeyIsNotRefusedForAModeratedMember(t *testing.T) {
	db := database.DBConn
	msgID, _, key, email, tnID := partnerEditFixture(t, "allowedits_tnkey")
	tnPostID := fmt.Sprintf("tn-allowedits-key-%d", msgID)
	db.Exec("UPDATE messages SET tnpostid = ? WHERE id = ?", tnPostID, msgID)

	body := strings.NewReader(`{"textbody":"edited text"}`)
	url := fmt.Sprintf("/api/message/tn/%s?partner=%s&tnuserid=%d&email=%s", tnPostID, key, tnID, email)
	req := httptest.NewRequest("PATCH", url, body)
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, -1)
	require.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)
}

// Two locations can share a name. When the stored location is not the first of them, a form that carries the stored
// location's own name is not a change of location.
func TestPatchMessageFullFormWithANameSharedByTwoLocationsIsNotAChange(t *testing.T) {
	db := database.DBConn
	msgID, token, form := editFormFixture(t, "allowedits_dupname")
	locName := form["location"].(string)

	require.NoError(t, db.Exec("INSERT INTO locations (name, type, lat, lng) VALUES (?, 'Postcode', 55.0, -1.0)", locName).Error)
	var dupID uint64
	db.Raw("SELECT id FROM locations WHERE name = ? ORDER BY id DESC LIMIT 1", locName).Scan(&dupID)
	var firstID uint64
	db.Raw("SELECT id FROM locations WHERE name = ? ORDER BY id ASC LIMIT 1", locName).Scan(&firstID)
	require.NotEqual(t, firstID, dupID)
	t.Cleanup(func() { db.Exec("DELETE FROM locations WHERE id = ?", dupID) })
	db.Exec("UPDATE messages SET locationid = ? WHERE id = ?", dupID, msgID)

	assert.Equal(t, 200, patchForm(t, token, form), "the unchanged location is not refused")
}
