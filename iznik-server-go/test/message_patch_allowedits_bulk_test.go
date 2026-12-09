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
	db.Exec("INSERT INTO messages_attachments (msgid, externaluid, externalmods) VALUES (?, ?, ?)", msgID, "freegletusd-tn-keep-"+tnPostID, "{}")

	body := strings.NewReader(`{"textbody":"edited text"}`)
	req := httptest.NewRequest("PATCH", "/api/message/tn/"+tnPostID+"?jwt="+token, body)
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, -1)
	require.NoError(t, err)
	assert.Equal(t, 403, resp.StatusCode)

	var text string
	db.Raw("SELECT textbody FROM messages WHERE id = ?", msgID).Scan(&text)
	assert.Equal(t, "original text", text, "the post is unchanged")

	var photos int64
	db.Raw("SELECT COUNT(*) FROM messages_attachments WHERE msgid = ?", msgID).Scan(&photos)
	assert.Equal(t, int64(1), photos, "the photo is still there")
}

// On this route a textbody also sets the photos: they are deleted and fetched again from the links in it. So a
// signed-in owner who may not change content is refused even when the text sent is the text stored, and the photo
// stays.
func TestPatchMessageByTNWithoutAPartnerKeyKeepsThePhotoWhenTheSameTextIsSent(t *testing.T) {
	db := database.DBConn
	msgID, token, _, _, _ := partnerEditFixture(t, "allowedits_tnsame")
	tnPostID := fmt.Sprintf("tn-allowedits-same-%d", msgID)
	db.Exec("UPDATE messages SET tnpostid = ?, textbody = 'original text' WHERE id = ?", tnPostID, msgID)
	db.Exec("INSERT INTO messages_attachments (msgid, externaluid, externalmods) VALUES (?, ?, ?)", msgID, "freegletusd-tn-same-"+tnPostID, "{}")

	body := strings.NewReader(`{"textbody":"original text"}`)
	req := httptest.NewRequest("PATCH", "/api/message/tn/"+tnPostID+"?jwt="+token, body)
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, -1)
	require.NoError(t, err)
	assert.Equal(t, 403, resp.StatusCode)

	var photos int64
	db.Raw("SELECT COUNT(*) FROM messages_attachments WHERE msgid = ?", msgID).Scan(&photos)
	assert.Equal(t, int64(1), photos, "the photo is still there")
}

// A request over several copies of one TrashNothing post changes none of them when the owner may not change one.
func TestPatchMessageByTNWithoutAPartnerKeyChangesNoCopyWhenOneIsLocked(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("allowedits_tncopies")

	freeGroup := CreateTestGroup(t, prefix+"_free")
	lockedGroup := CreateTestGroup(t, prefix+"_locked")
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, ownerID, freeGroup, utils.ROLE_MEMBER)
	CreateTestMembership(t, ownerID, lockedGroup, utils.ROLE_MEMBER)
	_, token := CreateTestSession(t, ownerID)
	db.Exec("UPDATE memberships SET ourPostingStatus = 'MODERATED' WHERE userid = ?", ownerID)
	db.Exec("UPDATE `groups` SET settings = JSON_OBJECT('allowedits', JSON_OBJECT('moderated', 0, 'group', 1)) WHERE id = ?", lockedGroup)

	// The copy the owner may change comes first, so it is the one a request that stopped half way would have changed.
	freeCopy := CreateTestMessage(t, ownerID, freeGroup, "OFFER: Lamp "+prefix, 55.0, -1.0)
	lockedCopy := CreateTestMessage(t, ownerID, lockedGroup, "OFFER: Lamp "+prefix, 55.0, -1.0)
	require.Less(t, freeCopy, lockedCopy)
	tnPostID := fmt.Sprintf("tn-allowedits-copies-%d", freeCopy)
	db.Exec("UPDATE messages SET tnpostid = ? WHERE id IN (?, ?)", tnPostID, freeCopy, lockedCopy)

	var before string
	db.Raw("SELECT subject FROM messages WHERE id = ?", freeCopy).Scan(&before)

	body := strings.NewReader(`{"subject":"Changed by caller"}`)
	req := httptest.NewRequest("PATCH", "/api/message/tn/"+tnPostID+"?jwt="+token, body)
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, -1)
	require.NoError(t, err)
	assert.Equal(t, 403, resp.StatusCode)

	for _, id := range []uint64{freeCopy, lockedCopy} {
		var subject string
		db.Raw("SELECT subject FROM messages WHERE id = ?", id).Scan(&subject)
		assert.Equal(t, before, subject, "copy %d is unchanged", id)
	}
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

// Each field the edit form can change that is content is refused for a moderated member when it differs from what is
// stored, and the stored post is left as it was.
func TestPatchMessageRefusesModeratedMemberChangingEachContentField(t *testing.T) {
	db := database.DBConn
	otherName := uniquePrefix("allowedits_otherloc")
	require.NoError(t, db.Exec("INSERT INTO locations (name, type, lat, lng) VALUES (?, 'Postcode', 51.0, -2.0)", otherName).Error)
	t.Cleanup(func() { db.Exec("DELETE FROM locations WHERE name = ?", otherName) })

	cases := map[string]map[string]interface{}{
		"item":        {"item": "A different item"},
		"type":        {"msgtype": "Wanted"},
		"subject":     {"subject": "OFFER: Something else (Elsewhere)"},
		"location":    {"location": otherName},
		"lat":         {"lat": 56.5},
		"lng":         {"lng": -3.5},
		"bulkitems":   {"bulkitems": []map[string]interface{}{{"name": "Desk", "quantity": 1}}},
		"badAIImages": {"badAIImages": []uint64{1}},
	}
	type stored struct {
		Subject, Textbody, Type string
		Locationid              *uint64
		Lat, Lng                *float64
	}
	for name, change := range cases {
		msgID, token, form := editFormFixture(t, "allowedits_each_"+name)
		var ownerID uint64
		db.Raw("SELECT fromuser FROM messages WHERE id = ?", msgID).Scan(&ownerID)
		// With the permission for a catalogue, only the moderated-members rule can refuse the list.
		grantClearance(t, ownerID)

		var before stored
		db.Table("messages").Select("subject, textbody, type, locationid, lat, lng").Where("id = ?", msgID).Scan(&before)

		for k, v := range change {
			form[k] = v
		}
		assert.Equal(t, 403, patchForm(t, token, form), name)

		var after stored
		db.Table("messages").Select("subject, textbody, type, locationid, lat, lng").Where("id = ?", msgID).Scan(&after)
		assert.Equal(t, before, after, name+": the post is unchanged")
		if name == "bulkitems" {
			var items int64
			db.Table("messages_bulk_items").Where("msgid = ?", msgID).Count(&items)
			assert.Zero(t, items, name+": no item was written")
		}
	}
}
