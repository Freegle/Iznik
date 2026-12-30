package test

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/location"
	"github.com/freegle/iznik-server-go/message"
	"github.com/freegle/iznik-server-go/utils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ModTools says that when "Moderated members can edit?" is No, moderated members cannot edit.
// A moderated member's edit of their live post is then refused and the post is unchanged.
func TestPatchMessageRefusedWhenGroupStopsModeratedMembersEditing(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("allowedits_mod")

	groupID := CreateTestGroup(t, prefix)
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)
	_, ownerToken := CreateTestSession(t, ownerID)
	db.Exec("UPDATE memberships SET ourPostingStatus = 'MODERATED' WHERE userid = ? AND groupid = ?", ownerID, groupID)
	db.Exec("UPDATE `groups` SET settings = JSON_OBJECT('allowedits', JSON_OBJECT('moderated', 0, 'group', 1)) WHERE id = ?", groupID)

	msgID := CreateTestMessage(t, ownerID, groupID, "OFFER: Table "+prefix, 55.0, -1.0)
	db.Exec("UPDATE messages SET textbody = 'original text' WHERE id = ?", msgID)

	body := fmt.Sprintf(`{"id":%d,"textbody":"edited text"}`, msgID)
	req := httptest.NewRequest("PATCH", "/api/message?jwt="+ownerToken, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req)
	assert.Equal(t, 403, resp.StatusCode, "the group has switched editing off for moderated members")

	var text string
	db.Raw("SELECT textbody FROM messages WHERE id = ?", msgID).Scan(&text)
	assert.Equal(t, "original text", text, "the post is unchanged")
}

// "Moderated" means what it means when the post is submitted: a community that moderates
// everything holds even a member whose own posting status is DEFAULT.
func TestPatchMessageRefusedForMemberOnModeratedCommunityWhenEditingOff(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("allowedits_grpmod")

	groupID := CreateTestGroup(t, prefix)
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)
	_, ownerToken := CreateTestSession(t, ownerID)
	db.Exec("UPDATE memberships SET ourPostingStatus = 'DEFAULT' WHERE userid = ? AND groupid = ?", ownerID, groupID)
	db.Exec("UPDATE `groups` SET settings = JSON_OBJECT('moderated', 1, 'allowedits', JSON_OBJECT('moderated', 0, 'group', 1)) WHERE id = ?", groupID)

	msgID := CreateTestMessage(t, ownerID, groupID, "OFFER: Chair "+prefix, 55.0, -1.0)
	db.Exec("UPDATE messages SET textbody = 'original text' WHERE id = ?", msgID)

	body := fmt.Sprintf(`{"id":%d,"textbody":"edited text"}`, msgID)
	req := httptest.NewRequest("PATCH", "/api/message?jwt="+ownerToken, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req)
	assert.Equal(t, 403, resp.StatusCode, "the community moderates everything, so its member is moderated")

	var text string
	db.Raw("SELECT textbody FROM messages WHERE id = ?", msgID).Scan(&text)
	assert.Equal(t, "original text", text, "the post is unchanged")
}

// The setting stops a moderated member changing what their post says, not keeping it alive:
// extending the deadline is not an edit of the post's content.
func TestPatchMessageAllowsModeratedMemberToExtendDeadline(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("allowedits_deadline")

	groupID := CreateTestGroup(t, prefix)
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)
	_, ownerToken := CreateTestSession(t, ownerID)
	db.Exec("UPDATE memberships SET ourPostingStatus = 'MODERATED' WHERE userid = ? AND groupid = ?", ownerID, groupID)
	db.Exec("UPDATE `groups` SET settings = JSON_OBJECT('allowedits', JSON_OBJECT('moderated', 0, 'group', 1)) WHERE id = ?", groupID)

	msgID := CreateTestMessage(t, ownerID, groupID, "OFFER: Lamp "+prefix, 55.0, -1.0)

	body := fmt.Sprintf(`{"id":%d,"deadline":"2037-01-01"}`, msgID)
	req := httptest.NewRequest("PATCH", "/api/message?jwt="+ownerToken, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req)
	assert.Equal(t, 200, resp.StatusCode, "extending the deadline is allowed")

	var deadline string
	db.Raw("SELECT COALESCE(DATE_FORMAT(deadline, '%Y-%m-%d'), '') FROM messages WHERE id = ?", msgID).Scan(&deadline)
	assert.Equal(t, "2037-01-01", deadline)
}

// editFormFixture is a live post by a moderated member on a community with editing off, and the
// body the edit form sends for it: every field, each carrying the stored value.
func editFormFixture(t *testing.T, name string) (msgID uint64, token string, form map[string]interface{}) {
	db := database.DBConn
	prefix := uniquePrefix(name)

	groupID := CreateTestGroup(t, prefix)
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)
	_, token = CreateTestSession(t, ownerID)
	db.Exec("UPDATE memberships SET ourPostingStatus = 'MODERATED' WHERE userid = ? AND groupid = ?", ownerID, groupID)
	db.Exec("UPDATE `groups` SET settings = JSON_OBJECT('allowedits', JSON_OBJECT('moderated', 0, 'group', 1)) WHERE id = ?", groupID)

	itemName := "Kettle " + prefix
	msgID = CreateTestMessage(t, ownerID, groupID, "OFFER: "+itemName+" (Somewhere)", 55.0, -1.0)
	CreateTestMessageItem(t, msgID, CreateTestItem(t, itemName))
	db.Exec("UPDATE messages SET textbody = 'original text' WHERE id = ?", msgID)

	var locName string
	db.Raw("SELECT l.name FROM messages m JOIN locations l ON l.id = m.locationid WHERE m.id = ?", msgID).Scan(&locName)

	form = map[string]interface{}{
		"id":                 msgID,
		"groupid":            groupID,
		"msgtype":            "Offer",
		"item":               itemName,
		"location":           locName,
		"textbody":           "original text",
		"attachments":        []uint64{},
		"availablenow":       1,
		"availableinitially": 1,
		"deadline":           "2037-01-01",
	}
	return
}

func patchForm(t *testing.T, token string, form map[string]interface{}) int {
	body, _ := json.Marshal(form)
	req := httptest.NewRequest("PATCH", "/api/message?jwt="+token, strings.NewReader(string(body)))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req)
	return resp.StatusCode
}

// The Extend link opens the edit form, which sends every field. A moderated member who changes
// only the deadline is not changing the post's content, so the edit goes through.
func TestPatchMessageAllowsModeratedMemberToExtendDeadlineWithFullEditForm(t *testing.T) {
	db := database.DBConn
	msgID, token, form := editFormFixture(t, "allowedits_fullform")

	assert.Equal(t, 200, patchForm(t, token, form), "the unchanged form with a new deadline is allowed")

	var deadline string
	db.Raw("SELECT COALESCE(DATE_FORMAT(deadline, '%Y-%m-%d'), '') FROM messages WHERE id = ?", msgID).Scan(&deadline)
	assert.Equal(t, "2037-01-01", deadline)

	var subject, text string
	var edits int64
	db.Raw("SELECT subject FROM messages WHERE id = ?", msgID).Scan(&subject)
	db.Raw("SELECT textbody FROM messages WHERE id = ?", msgID).Scan(&text)
	db.Raw("SELECT COUNT(*) FROM messages_edits WHERE msgid = ?", msgID).Scan(&edits)
	assert.Contains(t, subject, "(Somewhere)", "the subject is not rebuilt")
	assert.Equal(t, "original text", text)
	assert.Equal(t, int64(0), edits, "no edit is recorded when nothing differs")
}

// The same form with the text changed is an edit of the content, and is refused.
func TestPatchMessageRefusesModeratedMemberChangingTextInFullEditForm(t *testing.T) {
	db := database.DBConn
	msgID, token, form := editFormFixture(t, "allowedits_fullform_text")
	form["textbody"] = "edited text"

	assert.Equal(t, 403, patchForm(t, token, form))

	var text, deadline string
	db.Raw("SELECT textbody FROM messages WHERE id = ?", msgID).Scan(&text)
	db.Raw("SELECT COALESCE(DATE_FORMAT(deadline, '%Y-%m-%d'), '') FROM messages WHERE id = ?", msgID).Scan(&deadline)
	assert.Equal(t, "original text", text, "the text is unchanged")
	assert.Equal(t, "", deadline, "and nothing else was written")
}

// Only communities the post was posted to are asked. A copy that rippled in to a neighbour has
// no posting status for the poster there, so it never counts, whatever the neighbour's setting.
func TestPatchMessageAllowedOnHomeCommunityWhenRippledInCommunityIsStricter(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("allowedits_rippled")

	groupID := CreateTestGroup(t, prefix)
	neighbour := CreateTestGroup(t, prefix+"_nb")
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)
	_, ownerToken := CreateTestSession(t, ownerID)
	db.Exec("UPDATE memberships SET ourPostingStatus = 'DEFAULT' WHERE userid = ? AND groupid = ?", ownerID, groupID)
	db.Exec("UPDATE `groups` SET settings = JSON_OBJECT('allowedits', JSON_OBJECT('moderated', 1, 'group', 1)) WHERE id = ?", groupID)
	db.Exec("UPDATE `groups` SET settings = JSON_OBJECT('allowedits', JSON_OBJECT('moderated', 0, 'group', 1)) WHERE id = ?", neighbour)

	msgID := CreateTestMessage(t, ownerID, groupID, "OFFER: Shelf "+prefix, 55.0, -1.0)
	db.Exec("UPDATE messages SET textbody = 'original text' WHERE id = ?", msgID)
	db.Exec("INSERT INTO messages_groups (msgid, groupid, arrival, collection, autoreposts, rippled_in) "+
		"VALUES (?, ?, NOW() + INTERVAL 1 HOUR, 'Approved', 0, 1)", msgID, neighbour)

	body := fmt.Sprintf(`{"id":%d,"textbody":"edited text"}`, msgID)
	req := httptest.NewRequest("PATCH", "/api/message?jwt="+ownerToken, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req)
	assert.Equal(t, 200, resp.StatusCode, "the community the post was posted to allows the edit")

	var text string
	db.Raw("SELECT textbody FROM messages WHERE id = ?", msgID).Scan(&text)
	assert.Equal(t, "edited text", text)
}

// An auto-split post keeps a crop row per item beside its photos. The edit form lists only the
// photos the member sees, so an unchanged form is not a change of photos.
func TestPatchMessageFullFormOnSplitPostWithCropIsNotAChange(t *testing.T) {
	db := database.DBConn
	msgID, token, form := editFormFixture(t, "allowedits_crop")
	db.Exec("INSERT INTO messages_attachments (msgid, externaluid, externalmods) VALUES (?, ?, ?)",
		msgID, "freegletusd-"+uniquePrefix("photo"), "{}")
	var photoID uint64
	db.Raw("SELECT id FROM messages_attachments WHERE msgid = ? ORDER BY id DESC LIMIT 1", msgID).Scan(&photoID)
	db.Exec("INSERT INTO messages_attachments (msgid, externaluid, externalmods) VALUES (?, ?, ?)",
		msgID, "freegletusd-"+uniquePrefix("crop"), `{"cx":10,"cy":20,"cw":300,"ch":200,"fw":800,"fh":600,"precrop":true}`)
	form["attachments"] = []uint64{photoID}

	assert.Equal(t, 200, patchForm(t, token, form), "the crop row is not one of the member's photos")
}

// A post with no stored location id shows the postcode nearest its coordinates, and the form
// sends that name back. The name the member was shown is not a change of location.
func TestPatchMessageFullFormWithPostcodeFromCoordinatesIsNotAChange(t *testing.T) {
	db := database.DBConn
	msgID, token, form := editFormFixture(t, "allowedits_coordloc")

	var lat, lng float64
	db.Raw("SELECT l.lat, l.lng FROM messages m JOIN locations l ON l.id = m.locationid WHERE m.id = ?", msgID).Row().Scan(&lat, &lng)
	db.Exec("UPDATE messages SET locationid = NULL, lat = ?, lng = ? WHERE id = ?", lat, lng, msgID)
	shown := location.ClosestPostcode(float32(lat), float32(lng))
	require.NotEmpty(t, shown.Name, "the postcode index must answer for the stored coordinates")
	form["location"] = shown.Name
	form["lat"] = lat
	form["lng"] = lng

	assert.Equal(t, 200, patchForm(t, token, form), "the postcode shown is not a change")
}

// A post with no item row shows the item parsed from its subject, and the form sends that back.
func TestPatchMessageFullFormWithItemFromSubjectIsNotAChange(t *testing.T) {
	db := database.DBConn
	msgID, token, form := editFormFixture(t, "allowedits_subjitem")
	db.Exec("DELETE FROM messages_items WHERE msgid = ?", msgID)
	var subject string
	db.Raw("SELECT subject FROM messages WHERE id = ?", msgID).Scan(&subject)
	form["item"] = strings.TrimSuffix(strings.TrimPrefix(subject, "OFFER: "), " (Somewhere)")

	assert.Equal(t, 200, patchForm(t, token, form), "the item parsed from the subject is not a change")
}

// partnerEditFixture is a post by a TrashNothing member who is moderated on a community with
// editing off, and a partner key for the TrashNothing domain.
func partnerEditFixture(t *testing.T, name string) (msgID uint64, ownerToken, key, tnEmail string, tnID int) {
	db := database.DBConn
	prefix := uniquePrefix(name)

	groupID := CreateTestGroup(t, prefix)
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)
	_, ownerToken = CreateTestSession(t, ownerID)
	db.Exec("UPDATE memberships SET ourPostingStatus = 'MODERATED' WHERE userid = ? AND groupid = ?", ownerID, groupID)
	db.Exec("UPDATE `groups` SET settings = JSON_OBJECT('allowedits', JSON_OBJECT('moderated', 0, 'group', 1)) WHERE id = ?", groupID)
	tnID = 66000 + int(ownerID%1000)
	db.Exec("UPDATE users SET tnuserid = ? WHERE id = ?", tnID, ownerID)

	msgID = CreateTestMessage(t, ownerID, groupID, "OFFER: Mirror "+prefix, 55.0, -1.0)
	key = insertTestPartnerKeyMsg(t, prefix, "user.trashnothing.com")
	tnEmail = prefix + "@user.trashnothing.com"
	return
}

func patchSubject(t *testing.T, url string, msgID uint64) int {
	body, _ := json.Marshal(map[string]interface{}{"id": msgID, "subject": "Changed by caller"})
	req := httptest.NewRequest("PATCH", url, strings.NewReader(string(body)))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req, -1)
	return resp.StatusCode
}

// An edit that passed partner authentication is TrashNothing's own copy of the member's edit, so
// the setting does not refuse it.
func TestPatchMessagePartnerEditNotRefusedForModeratedMember(t *testing.T) {
	db := database.DBConn
	msgID, _, key, email, tnID := partnerEditFixture(t, "allowedits_partner")

	url := fmt.Sprintf("/api/message?partner=%s&tnuserid=%d&email=%s", key, tnID, email)
	assert.Equal(t, 200, patchSubject(t, url, msgID), "a real partner call is not refused")

	var subject string
	db.Raw("SELECT subject FROM messages WHERE id = ?", msgID).Scan(&subject)
	assert.Equal(t, "Changed by caller", subject)
}

// A partner parameter that is not a real key is refused as an invalid key before the rule is reached, so it cannot be
// used to skip the rule. The rule's own exemption is tested by the real partner call above.
func TestPatchMessageMadeUpPartnerParameterIsRefusedAsAnInvalidKey(t *testing.T) {
	db := database.DBConn
	msgID, token, _, _, _ := partnerEditFixture(t, "allowedits_fakepartner")

	body, _ := json.Marshal(map[string]interface{}{"id": msgID, "subject": "Changed by caller"})
	req := httptest.NewRequest("PATCH", "/api/message?jwt="+token+"&partner=not-a-real-key", strings.NewReader(string(body)))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req, -1)
	assert.Equal(t, 403, resp.StatusCode)
	assert.Contains(t, string(rsp(resp)), "Invalid partner key")

	var subject string
	db.Raw("SELECT subject FROM messages WHERE id = ?", msgID).Scan(&subject)
	assert.NotEqual(t, "Changed by caller", subject, "the post is unchanged")
}

// A community whose settings hold moderated as the JSON value true moderates everything, the way
// one holding 1 does.
func TestPatchMessageRefusedForMemberOnCommunityModeratedAsJSONTrue(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("allowedits_grpmod_true")

	groupID := CreateTestGroup(t, prefix)
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)
	_, ownerToken := CreateTestSession(t, ownerID)
	db.Exec("UPDATE memberships SET ourPostingStatus = 'DEFAULT' WHERE userid = ? AND groupid = ?", ownerID, groupID)
	db.Exec("UPDATE `groups` SET settings = JSON_OBJECT('moderated', true, 'allowedits', JSON_OBJECT('moderated', 0, 'group', 1)) WHERE id = ?", groupID)

	msgID := CreateTestMessage(t, ownerID, groupID, "OFFER: Bench "+prefix, 55.0, -1.0)
	db.Exec("UPDATE messages SET textbody = 'original text' WHERE id = ?", msgID)

	body := fmt.Sprintf(`{"id":%d,"textbody":"edited text"}`, msgID)
	req := httptest.NewRequest("PATCH", "/api/message?jwt="+ownerToken, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req)
	assert.Equal(t, 403, resp.StatusCode, "moderated true holds every member")
}

// Where a post for a member is worked out as going to Pending, a community holding moderated as
// the JSON value true holds the member, as one holding 1 does.
func TestOnBehalfPostingModeratedWhenCommunitySettingIsJSONTrue(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("allowedits_obo_true")
	groupID := CreateTestGroup(t, prefix)
	uid := createUserWithStaleMylocation(t, prefix+"_fd", false)
	CreateTestMembership(t, uid, groupID, utils.ROLE_MEMBER)
	db.Exec("UPDATE memberships SET ourPostingStatus = 'DEFAULT' WHERE userid = ? AND groupid = ?", uid, groupID)

	db.Exec("UPDATE `groups` SET settings = JSON_OBJECT('moderated', 0) WHERE id = ?", groupID)
	posting, err := message.ResolveOnBehalfPosting(uid)
	require.NoError(t, err)
	require.Equal(t, groupID, posting.Groupid)
	assert.False(t, posting.Moderated, "not moderated with the setting off")

	db.Exec("UPDATE `groups` SET settings = JSON_OBJECT('moderated', true) WHERE id = ?", groupID)
	posting, err = message.ResolveOnBehalfPosting(uid)
	require.NoError(t, err)
	assert.True(t, posting.Moderated, "moderated with the setting true")
}

// A post that is not live on the community can still be edited by a moderated member: that is how
// a rejected post is fixed. A Rejected copy goes back to Pending for review.
func TestPatchMessageAllowsModeratedMemberToEditRejectedOrPendingCopy(t *testing.T) {
	db := database.DBConn
	for _, collection := range []string{utils.COLLECTION_REJECTED, utils.COLLECTION_PENDING} {
		msgID, token, form := editFormFixture(t, "allowedits_"+strings.ToLower(collection))
		db.Exec("UPDATE messages_groups SET collection = ? WHERE msgid = ?", collection, msgID)
		form["textbody"] = "edited text"

		assert.Equal(t, 200, patchForm(t, token, form), "a %s copy can be edited", collection)

		var text, now string
		db.Raw("SELECT textbody FROM messages WHERE id = ?", msgID).Scan(&text)
		db.Raw("SELECT collection FROM messages_groups WHERE msgid = ?", msgID).Scan(&now)
		assert.Equal(t, "edited text", text, collection)
		assert.Equal(t, utils.COLLECTION_PENDING, now, "%s goes to or stays in Pending", collection)
	}
}

// A member who is not moderated can edit on a community with the setting off.
func TestPatchMessageAllowsUnmoderatedMemberToEditWhenSettingOff(t *testing.T) {
	db := database.DBConn
	for _, status := range []string{"UNMODERATED", "DEFAULT"} {
		msgID, token, form := editFormFixture(t, "allowedits_free_"+strings.ToLower(status))
		db.Exec("UPDATE memberships SET ourPostingStatus = ? WHERE userid = (SELECT fromuser FROM messages WHERE id = ?)", status, msgID)
		form["textbody"] = "edited text"

		assert.Equal(t, 200, patchForm(t, token, form), "posting status %s", status)

		var text string
		db.Raw("SELECT textbody FROM messages WHERE id = ?", msgID).Scan(&text)
		assert.Equal(t, "edited text", text, status)
	}
}

// Changing the photos alone is a change of the post's content.
func TestPatchMessageRefusesModeratedMemberChangingOnlyPhotos(t *testing.T) {
	db := database.DBConn
	msgID, token, form := editFormFixture(t, "allowedits_photos")
	db.Exec("INSERT INTO messages_attachments (msgid, externaluid, externalmods) VALUES (?, ?, ?)",
		msgID, "freegletusd-"+uniquePrefix("ph"), "{}")
	var photoID uint64
	db.Raw("SELECT id FROM messages_attachments WHERE msgid = ? ORDER BY id DESC LIMIT 1", msgID).Scan(&photoID)

	form["attachments"] = []uint64{photoID}
	assert.Equal(t, 200, patchForm(t, token, form), "the photo the post has, sent back, is not a change")

	form["attachments"] = []uint64{}
	assert.Equal(t, 403, patchForm(t, token, form), "taking the photo off is a change")

	var n int64
	db.Raw("SELECT COUNT(*) FROM messages_attachments WHERE msgid = ?", msgID).Scan(&n)
	assert.Equal(t, int64(1), n, "the photo is still there")
}
