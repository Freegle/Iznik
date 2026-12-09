package test

import (
	"encoding/json"
	"fmt"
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
