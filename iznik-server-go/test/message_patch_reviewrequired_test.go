package test

import (
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/utils"
	"github.com/stretchr/testify/assert"
)

// editedReviewRequired makes the member edit the text of their Approved post on a community with the given settings
// JSON and posting status, and returns the reviewrequired of the messages_edits row the edit wrote.
func editedReviewRequired(t *testing.T, name, settingsJSON, postingStatus string) int {
	t.Helper()
	db := database.DBConn
	prefix := uniquePrefix(name)

	groupID := CreateTestGroup(t, prefix)
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)
	_, token := CreateTestSession(t, ownerID)
	db.Exec("UPDATE memberships SET ourPostingStatus = ? WHERE userid = ? AND groupid = ?", postingStatus, ownerID, groupID)
	db.Exec("UPDATE `groups` SET settings = ? WHERE id = ?", settingsJSON, groupID)

	msgID := CreateTestMessage(t, ownerID, groupID, "OFFER: Stool "+prefix, 55.0, -1.0)
	db.Exec("UPDATE messages SET textbody = 'original text' WHERE id = ?", msgID)

	req := httptest.NewRequest("PATCH", "/api/message?jwt="+token, strings.NewReader(fmt.Sprintf(`{"id":%d,"textbody":"edited text"}`, msgID)))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req)
	assert.Equal(t, 200, resp.StatusCode)

	var review int
	db.Raw("SELECT reviewrequired FROM messages_edits WHERE msgid = ? ORDER BY id DESC LIMIT 1", msgID).Scan(&review)
	return review
}

// A community whose settings hold moderated as the JSON value true moderates every member, so an edit of an Approved
// post by a member whose own status is DEFAULT is queued for review.
func TestPatchMessageEditNeedsReviewOnACommunityModeratedAsJSONTrue(t *testing.T) {
	assert.Equal(t, 1, editedReviewRequired(t, "review_jsontrue", `{"moderated": true}`, "DEFAULT"))
}

// With the flag unset and an unmoderated member, the edit goes live with no review.
func TestPatchMessageEditNeedsNoReviewForAnUnmoderatedMemberOnAnUnmoderatedCommunity(t *testing.T) {
	assert.Equal(t, 0, editedReviewRequired(t, "review_none", `{}`, "UNMODERATED"))
}
