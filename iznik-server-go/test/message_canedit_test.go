package test

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/message"
	"github.com/freegle/iznik-server-go/utils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// caneditFixture is a live post by a member on a community with the given settings JSON, with the
// given posting status. It returns the post, its poster and the community.
func caneditFixture(t *testing.T, name, postingStatus, settingsJSON string) (msgID, posterID, groupID uint64) {
	db := database.DBConn
	prefix := uniquePrefix(name)
	groupID = CreateTestGroup(t, prefix)
	posterID = CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, posterID, groupID, utils.ROLE_MEMBER)
	db.Exec("UPDATE memberships SET ourPostingStatus = ? WHERE userid = ? AND groupid = ?", postingStatus, posterID, groupID)
	if settingsJSON != "" {
		db.Exec("UPDATE `groups` SET settings = "+settingsJSON+" WHERE id = ?", groupID)
	}
	msgID = CreateTestMessage(t, posterID, groupID, "OFFER: Stool "+prefix, 55.0, -1.0)
	return
}

// caneditAsSeenBy is the "canedit" member of the JSON the viewer is served for the post, and
// whether the member is there at all.
func caneditAsSeenBy(t *testing.T, viewerID, msgID uint64) (value interface{}, present bool) {
	msgs := message.GetMessagesByIds(viewerID, []string{fmt.Sprint(msgID)}, false)
	require.Len(t, msgs, 1)
	raw, err := json.Marshal(msgs[0])
	require.NoError(t, err)
	var m map[string]interface{}
	require.NoError(t, json.Unmarshal(raw, &m))
	value, present = m["canedit"]
	return
}

const editingOffSettings = "JSON_OBJECT('allowedits', JSON_OBJECT('moderated', 0, 'group', 1))"

// The poster is told when a change to their post's content would be refused.
func TestMessageCaneditFalseForModeratedPosterWithEditingOff(t *testing.T) {
	msgID, posterID, _ := caneditFixture(t, "canedit_off", "MODERATED", editingOffSettings)

	v, present := caneditAsSeenBy(t, posterID, msgID)
	require.True(t, present, "the poster is told")
	assert.Equal(t, false, v)
}

// Nobody else is told: the field is for the poster.
func TestMessageCaneditAbsentForAnotherViewer(t *testing.T) {
	msgID, _, _ := caneditFixture(t, "canedit_other", "MODERATED", editingOffSettings)
	other := CreateTestUser(t, uniquePrefix("canedit_other_v"), utils.SYSTEMROLE_USER)

	_, present := caneditAsSeenBy(t, other, msgID)
	assert.False(t, present)
	_, present = caneditAsSeenBy(t, 0, msgID)
	assert.False(t, present, "nor a viewer who is not logged in")
}

// A moderator of the post's community who is also its poster is not refused, so is not told.
func TestMessageCaneditAbsentForPosterWhoModeratesTheCommunity(t *testing.T) {
	db := database.DBConn
	msgID, posterID, groupID := caneditFixture(t, "canedit_mod", "MODERATED", editingOffSettings)
	db.Exec("UPDATE memberships SET role = ? WHERE userid = ? AND groupid = ?", utils.ROLE_MODERATOR, posterID, groupID)

	_, present := caneditAsSeenBy(t, posterID, msgID)
	assert.False(t, present)
}

// A poster who is not moderated is never refused.
func TestMessageCaneditAbsentForPosterWhoIsNotModerated(t *testing.T) {
	for _, status := range []string{"UNMODERATED", "DEFAULT"} {
		msgID, posterID, _ := caneditFixture(t, "canedit_free", status, editingOffSettings)
		_, present := caneditAsSeenBy(t, posterID, msgID)
		assert.False(t, present, "posting status %s", status)
	}
}

// Editing on, or no setting at all, means yes: the field stays out.
func TestMessageCaneditAbsentWhenSettingIsOnOrMissing(t *testing.T) {
	on := "JSON_OBJECT('allowedits', JSON_OBJECT('moderated', 1, 'group', 1))"
	msgID, posterID, _ := caneditFixture(t, "canedit_on", "MODERATED", on)
	_, present := caneditAsSeenBy(t, posterID, msgID)
	assert.False(t, present, "setting on")

	msgID, posterID, _ = caneditFixture(t, "canedit_none", "MODERATED", "JSON_OBJECT('other', 1)")
	_, present = caneditAsSeenBy(t, posterID, msgID)
	assert.False(t, present, "setting missing")
}

// A page of the poster's own posts is answered together: only the posts whose community stops moderated members
// editing are told, and not the posts on a community that allows it, one the poster moderates, or another member's.
func TestMessageCaneditForSeveralOwnedPostsTellsOnlyTheLockedOnes(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("canedit_many")
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	otherID := CreateTestUser(t, prefix+"_other", utils.SYSTEMROLE_USER)

	post := func(name, settingsJSON string, role string, owner uint64) uint64 {
		gid := CreateTestGroup(t, prefix+name)
		CreateTestMembership(t, owner, gid, role)
		db.Exec("UPDATE memberships SET ourPostingStatus = 'MODERATED' WHERE userid = ? AND groupid = ?", owner, gid)
		db.Exec("UPDATE `groups` SET settings = "+settingsJSON+" WHERE id = ?", gid)
		return CreateTestMessage(t, owner, gid, "OFFER: Stool "+prefix+name, 55.0, -1.0)
	}
	lockedA := post("_a", editingOffSettings, utils.ROLE_MEMBER, posterID)
	lockedB := post("_b", editingOffSettings, utils.ROLE_MEMBER, posterID)
	allowed := post("_c", "JSON_OBJECT('allowedits', JSON_OBJECT('moderated', 1, 'group', 1))", utils.ROLE_MEMBER, posterID)
	modded := post("_d", editingOffSettings, utils.ROLE_MODERATOR, posterID)
	others := post("_e", editingOffSettings, utils.ROLE_MEMBER, otherID)

	ids := []string{fmt.Sprint(lockedA), fmt.Sprint(lockedB), fmt.Sprint(allowed), fmt.Sprint(modded), fmt.Sprint(others)}
	msgs := message.GetMessagesByIds(posterID, ids, false)
	require.Len(t, msgs, 5)

	for _, m := range msgs {
		switch m.ID {
		case lockedA, lockedB:
			if assert.NotNil(t, m.Canedit, "post %d is locked", m.ID) {
				assert.False(t, *m.Canedit)
			}
		default:
			assert.Nil(t, m.Canedit, "post %d is not locked for the viewer", m.ID)
		}
	}
}

// Only the Approved copy counts: a post still waiting in Pending on the community can be edited.
func TestMessageCaneditAbsentForAPendingCopy(t *testing.T) {
	msgID, posterID, groupID := caneditFixture(t, "canedit_pending", "MODERATED", editingOffSettings)
	database.DBConn.Exec("UPDATE messages_groups SET collection = 'Pending' WHERE msgid = ? AND groupid = ?", msgID, groupID)

	_, present := caneditAsSeenBy(t, posterID, msgID)
	assert.False(t, present)
}

// Only a community the post was posted to counts: a rippled-in copy on a neighbour that stops moderated members
// editing, where the poster is moderated, does not lock the post at home.
func TestMessageCaneditAbsentForAStricterRippledInNeighbour(t *testing.T) {
	db := database.DBConn
	msgID, posterID, _ := caneditFixture(t, "canedit_rippled", "MODERATED", "")
	neighbourID := CreateTestGroup(t, uniquePrefix("canedit_rippled_n"))
	CreateTestMembership(t, posterID, neighbourID, utils.ROLE_MEMBER)
	db.Exec("UPDATE memberships SET ourPostingStatus = 'MODERATED' WHERE userid = ? AND groupid = ?", posterID, neighbourID)
	db.Exec("UPDATE `groups` SET settings = "+editingOffSettings+" WHERE id = ?", neighbourID)
	db.Exec("INSERT INTO messages_groups (msgid, groupid, arrival, collection, autoreposts, rippled_in) "+
		"VALUES (?, ?, NOW(), 'Approved', 0, 1)", msgID, neighbourID)

	_, present := caneditAsSeenBy(t, posterID, msgID)
	assert.False(t, present)
}

// A poster with no membership of the community counts as moderated, as for a new post: while the community stops
// moderated members editing, their live post is locked, in the field and in a PATCH of its text.
func TestMessageCaneditFalseForPosterWithNoMembershipOfTheCommunity(t *testing.T) {
	db := database.DBConn
	msgID, posterID, groupID := caneditFixture(t, "canedit_nomember", "UNMODERATED", editingOffSettings)
	db.Exec("DELETE FROM memberships WHERE userid = ? AND groupid = ?", posterID, groupID)

	v, present := caneditAsSeenBy(t, posterID, msgID)
	require.True(t, present)
	assert.Equal(t, false, v)

	body := fmt.Sprintf(`{"id":%d,"textbody":"edited text"}`, msgID)
	req := httptest.NewRequest("PATCH", "/api/message?jwt="+getToken(t, posterID), strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req)
	assert.Equal(t, 403, resp.StatusCode)
}

// Every home copy of a post counts, each with its own setting and the poster's own posting status there: one copy on a
// community that allows editing, one that stops it but where the poster is not moderated, and one that stops it where the
// poster is moderated. The post is locked.
func TestMessageCaneditFalseWhenOneOfSeveralHomeCopiesLocksThePoster(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("canedit_copies")
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)

	copyOn := func(name, settingsJSON, postingStatus string) uint64 {
		gid := CreateTestGroup(t, prefix+name)
		CreateTestMembership(t, posterID, gid, utils.ROLE_MEMBER)
		db.Exec("UPDATE memberships SET ourPostingStatus = ? WHERE userid = ? AND groupid = ?", postingStatus, posterID, gid)
		db.Exec("UPDATE `groups` SET settings = "+settingsJSON+" WHERE id = ?", gid)
		return gid
	}
	allowedGroup := copyOn("_a", "JSON_OBJECT('allowedits', JSON_OBJECT('moderated', 1, 'group', 1))", "MODERATED")
	unmoderatedGroup := copyOn("_b", editingOffSettings, "UNMODERATED")
	lockedGroup := copyOn("_c", editingOffSettings, "MODERATED")

	msgID := CreateTestMessage(t, posterID, allowedGroup, "OFFER: Stool "+prefix, 55.0, -1.0)
	for _, gid := range []uint64{unmoderatedGroup, lockedGroup} {
		db.Exec("INSERT INTO messages_groups (msgid, groupid, arrival, collection, autoreposts, rippled_in) "+
			"VALUES (?, ?, NOW(), 'Approved', 0, 0)", msgID, gid)
	}

	v, present := caneditAsSeenBy(t, posterID, msgID)
	require.True(t, present, "the poster is told")
	assert.Equal(t, false, v)
}

// The setting can be stored as the JSON number 0, the JSON false, or the text "0" or "false". Each stops a moderated
// member editing.
func TestMessageCaneditFalseForEachStoredFormOfTheSetting(t *testing.T) {
	forms := map[string]string{
		"number": "JSON_OBJECT('allowedits', JSON_OBJECT('moderated', 0))",
		"false":  "JSON_OBJECT('allowedits', JSON_OBJECT('moderated', CAST('false' AS JSON)))",
		"text0":  "JSON_OBJECT('allowedits', JSON_OBJECT('moderated', '0'))",
		"textfl": "JSON_OBJECT('allowedits', JSON_OBJECT('moderated', 'false'))",
	}
	for name, settings := range forms {
		t.Run(name, func(t *testing.T) {
			msgID, posterID, _ := caneditFixture(t, "canedit_form_"+name, "MODERATED", settings)

			v, present := caneditAsSeenBy(t, posterID, msgID)
			require.True(t, present, "the poster is told")
			assert.Equal(t, false, v)
		})
	}
}
