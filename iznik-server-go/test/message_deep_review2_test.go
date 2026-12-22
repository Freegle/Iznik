package test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"testing"

	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/utils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Deep review round 2, message read, list and write paths. Each test below fails on the code
// it was written against and describes what a member, moderator or partner should see.

func cleanUpMessage(msgID uint64) {
	db := database.DBConn
	db.Exec("DELETE FROM messages_spatial WHERE msgid = ?", msgID)
	db.Exec("DELETE FROM messages_groups WHERE msgid = ?", msgID)
	db.Exec("DELETE FROM messages WHERE id = ?", msgID)
}

func getMessageStatus(t *testing.T, msgID uint64, token string) int {
	t.Helper()
	url := fmt.Sprintf("/api/message/%d", msgID)
	if token != "" {
		url += "?jwt=" + token
	}
	resp, err := getApp().Test(httptest.NewRequest("GET", url, nil))
	require.NoError(t, err)
	return resp.StatusCode
}

// The ModTools "find posts by member" search matches the member's email address. Any signed-in
// member could run it against any community, because only the other collections asked for a
// moderator. The answer is a list of post ids, so a member could learn an address one fragment
// at a time: a post is listed when its poster's email contains the text. Only a moderator of the
// community may search by member.
func TestListMessagesMT_SearchMemberIsForModeratorsOnly(t *testing.T) {
	prefix := uniquePrefix("dr2_srchmemb")

	groupID := CreateTestGroup(t, prefix)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	memberID := CreateTestUser(t, prefix+"_member", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, memberID, groupID, utils.ROLE_MEMBER)
	_, memberToken := CreateTestSession(t, memberID)

	outsiderID := CreateTestUser(t, prefix+"_outsider", utils.SYSTEMROLE_USER)
	_, outsiderToken := CreateTestSession(t, outsiderID)

	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, posterID, groupID, utils.ROLE_MEMBER)
	msgID := CreateTestMessage(t, posterID, groupID, "OFFER: dr2 searchmemb chair (EH1)", 55.9533, -3.1883)
	defer cleanUpMessage(msgID)

	// The poster's email is "<prefix>_poster@test.com" and their name never contains "@test", so
	// this text can only match the address.
	term := prefix + "_poster@test"

	status, ids := mtSearchMemberIDs(t, modToken, groupID, term)
	assert.Equal(t, 200, status)
	assert.True(t, contains(ids, msgID), "a moderator finds the post by email fragment; got %v", ids)

	for name, token := range map[string]string{"member": memberToken, "outsider": outsiderToken} {
		status, ids = mtSearchMemberIDs(t, token, groupID, term)
		assert.Equal(t, 403, status, "a %s must not search members by email", name)
		assert.False(t, contains(ids, msgID), "a %s must not learn which posts match an email fragment; got %v", name, ids)
	}
}

// A post a moderator rejected, or flagged as spam, is moderation state, not a public post:
// My Posts and Browse already leave it out for everyone but its poster. Fetching it by id
// handed its text, photos and poster to anybody, signed in or not, and ids are sequential.
// Pending posts stay readable by link, so that a shared link works before approval.
func TestGetMessageRejectedAndSpamCopiesAreNotPublic(t *testing.T) {
	for _, collection := range []string{"Rejected", "Spam"} {
		collection := collection
		t.Run(collection, func(t *testing.T) {
			db := database.DBConn
			prefix := uniquePrefix("dr2_pub_" + collection)

			groupID := CreateTestGroup(t, prefix)
			posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
			CreateTestMembership(t, posterID, groupID, utils.ROLE_MEMBER)
			_, posterToken := CreateTestSession(t, posterID)
			otherID := CreateTestUser(t, prefix+"_other", utils.SYSTEMROLE_USER)
			CreateTestMembership(t, otherID, groupID, utils.ROLE_MEMBER)
			_, otherToken := CreateTestSession(t, otherID)
			modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
			CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
			_, modToken := CreateTestSession(t, modID)

			msgID := CreateTestMessage(t, posterID, groupID, "OFFER: dr2 "+collection+" lamp (EH1)", 55.9533, -3.1883)
			defer cleanUpMessage(msgID)
			db.Exec("UPDATE messages_groups SET collection = ? WHERE msgid = ?", collection, msgID)

			assert.Equal(t, 404, getMessageStatus(t, msgID, ""), "anonymous visitors must not read a %s post", collection)
			assert.Equal(t, 404, getMessageStatus(t, msgID, otherToken), "another member must not read a %s post", collection)
			assert.Equal(t, 200, getMessageStatus(t, msgID, posterToken), "the poster still reads their own %s post", collection)
			assert.Equal(t, 200, getMessageStatus(t, msgID, modToken), "a moderator of the community still reads a %s post", collection)

			// The same post waiting for approval is readable by link.
			db.Exec("UPDATE messages_groups SET collection = 'Pending' WHERE msgid = ?", msgID)
			assert.Equal(t, 200, getMessageStatus(t, msgID, ""), "a Pending post stays readable by link")
		})
	}
}

// PUT /message with a collection other than Draft posts straight to a community. The member's own
// posting status decides Pending or Approved, but a community that moderates every post, or is
// closed, must hold the post whatever the member's status says: PUT /message/submit does, and so
// does the content check. This path skipped the group setting, so a trusted member's post went
// live on a community that had asked to see every post first.
func TestPutMessageDirectPostOnModeratedOrClosedGroupGoesToPending(t *testing.T) {
	for _, setting := range []string{"moderated", "closed"} {
		setting := setting
		t.Run(setting, func(t *testing.T) {
			db := database.DBConn
			prefix := uniquePrefix("dr2_putmod_" + setting)

			groupID := CreateTestGroup(t, prefix)
			userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
			CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)
			_, token := CreateTestSession(t, userID)
			db.Exec("UPDATE memberships SET ourPostingStatus = 'DEFAULT' WHERE userid = ? AND groupid = ?", userID, groupID)
			db.Exec("UPDATE `groups` SET settings = JSON_SET(COALESCE(settings, '{}'), ?, 1) WHERE id = ?", "$."+setting, groupID)

			body, _ := json.Marshal(map[string]interface{}{
				"groupid":    groupID,
				"type":       "Offer",
				"item":       "Held Chair",
				"textbody":   "A chair",
				"collection": "Pending",
			})
			req := httptest.NewRequest("PUT", "/api/message?jwt="+token, bytes.NewBuffer(body))
			req.Header.Set("Content-Type", "application/json")
			resp, err := getApp().Test(req)
			require.NoError(t, err)
			require.Equal(t, 200, resp.StatusCode)

			var result map[string]interface{}
			require.NoError(t, json.NewDecoder(resp.Body).Decode(&result))
			msgID := uint64(result["id"].(float64))
			defer cleanUpMessage(msgID)

			var collection string
			db.Raw("SELECT collection FROM messages_groups WHERE msgid = ? AND groupid = ?", msgID, groupID).Scan(&collection)
			assert.Equal(t, "Pending", collection, "a %s community holds every post, whatever the member's status", setting)
		})
	}
}

// Move takes an Approved post off the communities the moderator runs and puts it on the target as
// Pending. Where that leaves it live nowhere, it has to leave Browse and the map at once, as
// BackToPending and RejectToDraft do. It stayed in messages_spatial, so everyone could still find
// and reply to a post no community had approved.
func TestMoveTakesAnApprovedPostOutOfBrowse(t *testing.T) {
	prefix := uniquePrefix("dr2_move_spatial")

	groupA := CreateTestGroup(t, prefix+"_a")
	groupB := CreateTestGroup(t, prefix+"_b")
	poster := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, poster, groupA, utils.ROLE_MEMBER)
	mod := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
	CreateTestMembership(t, mod, groupA, utils.ROLE_MODERATOR)
	CreateTestMembership(t, mod, groupB, utils.ROLE_MODERATOR)
	_, token := CreateTestSession(t, mod)

	msgID := CreateTestMessage(t, poster, groupA, prefix+" item", 52.5, -1.8)
	defer cleanUpMessage(msgID)

	status := postMessageAction(t, token, map[string]interface{}{"id": msgID, "action": "Move", "groupid": groupB})
	require.Equal(t, 200, status)

	var spatial int64
	database.DBConn.Raw("SELECT COUNT(*) FROM messages_spatial WHERE msgid = ?", msgID).Scan(&spatial)
	assert.Equal(t, int64(0), spatial, "a post that is Pending on its new community must not stay in Browse")
}

// Mark seen sends up to a hundred ids in one statement. The table has a foreign key to messages,
// so one id that no longer exists (a post purged while the member's page was open) made the whole
// statement fail, and nothing else in the group was marked. The failure was not a deadlock, so
// the per-row fallback never ran, and the answer was still success.
func TestMarkSeenOneUnknownIdDoesNotLoseTheRest(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("dr2_markseen")

	groupID := CreateTestGroup(t, prefix)
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, posterID, groupID, utils.ROLE_MEMBER)
	viewerID := CreateTestUser(t, prefix+"_viewer", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, viewerID, groupID, utils.ROLE_MEMBER)
	_, token := CreateTestSession(t, viewerID)
	msgID := CreateTestMessage(t, posterID, groupID, prefix+" item", 55.9533, -3.1883)
	defer cleanUpMessage(msgID)

	// Ascending order puts the real id first and the unknown one last, in one statement.
	body := fmt.Sprintf(`{"ids": [%d, 9000000000000000]}`, msgID)
	req := httptest.NewRequest("POST", "/api/messages/markseen?jwt="+token, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	require.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var seen int64
	db.Raw("SELECT COUNT(*) FROM messages_likes WHERE msgid = ? AND userid = ? AND type = 'View'", msgID, viewerID).Scan(&seen)
	assert.Equal(t, int64(1), seen, "the post that exists is marked seen")
}

// Where the post is still Approved on a community the moderator does not run, Move leaves it
// live there, and Browse has to show it under that community, not the one it was moved off.
func TestMoveKeepsTheBrowseRowOnTheCommunityThatStillHasThePost(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("dr2_move_group")

	groupA := CreateTestGroup(t, prefix+"_a")
	groupB := CreateTestGroup(t, prefix+"_b")
	groupC := CreateTestGroup(t, prefix+"_c")
	poster := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, poster, groupA, utils.ROLE_MEMBER)
	mod := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
	CreateTestMembership(t, mod, groupA, utils.ROLE_MODERATOR)
	CreateTestMembership(t, mod, groupB, utils.ROLE_MODERATOR)
	_, token := CreateTestSession(t, mod)

	msgID := CreateTestMessage(t, poster, groupA, prefix+" item", 52.5, -1.8)
	defer cleanUpMessage(msgID)
	// The spatial row is rebuilt from the post's own coordinates, which the fixture leaves unset.
	db.Exec("UPDATE messages SET lat = 52.5, lng = -1.8 WHERE id = ?", msgID)
	db.Exec("INSERT INTO messages_groups (msgid, groupid, collection, arrival) VALUES (?, ?, 'Approved', NOW())", msgID, groupC)

	status := postMessageAction(t, token, map[string]interface{}{"id": msgID, "action": "Move", "groupid": groupB})
	require.Equal(t, 200, status)

	var spatialGroup uint64
	db.Raw("SELECT groupid FROM messages_spatial WHERE msgid = ?", msgID).Scan(&spatialGroup)
	assert.Equal(t, groupC, spatialGroup, "Browse shows the post under the community that still has it Approved")
}
