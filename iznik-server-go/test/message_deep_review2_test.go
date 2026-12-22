package test

import (
	"bytes"
	"fmt"
	"net/http/httptest"
	"testing"

	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/utils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Deep review round 2, message read and write paths. Each test below fails on the code it was
// written against and describes what a member, moderator or partner should see.

func cleanUpMessage(msgID uint64) {
	db := database.DBConn
	db.Exec("DELETE FROM messages_spatial WHERE msgid = ?", msgID)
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

// A post in Rejected or Spam is moderation state, not a public post: My Posts and Browse already
// leave it out for everyone but its poster. Fetching it by id handed its text, photos and poster
// to anybody, signed in or not, and ids are sequential. Pending posts stay readable by link, so
// that a shared link works before approval.
func TestGetMessageRejectedAndSpamCopiesAreNotPublic(t *testing.T) {
	for _, collection := range []string{utils.COLLECTION_REJECTED, utils.COLLECTION_SPAM} {
		collection := collection
		t.Run(collection, func(t *testing.T) {
			db := database.DBConn
			prefix := uniquePrefix("dr2_pub_" + collection)

			posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
			_, posterToken := CreateTestSession(t, posterID)
			otherID := CreateTestUser(t, prefix+"_other", utils.SYSTEMROLE_USER)
			_, otherToken := CreateTestSession(t, otherID)
			modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
			_, modToken := CreateTestSession(t, modID)

			msgID := CreateTestMessage(t, posterID, "OFFER: dr2 "+collection+" lamp (EH1)", 55.9533, -3.1883)
			defer cleanUpMessage(msgID)
			db.Exec("UPDATE messages SET collection = ? WHERE id = ?", collection, msgID)

			assert.Equal(t, 404, getMessageStatus(t, msgID, ""), "anonymous visitors must not read a %s post", collection)
			assert.Equal(t, 404, getMessageStatus(t, msgID, otherToken), "another member must not read a %s post", collection)
			assert.Equal(t, 200, getMessageStatus(t, msgID, posterToken), "the poster still reads their own %s post", collection)
			assert.Equal(t, 200, getMessageStatus(t, msgID, modToken), "a moderator still reads a %s post", collection)

			// The same post waiting for approval is readable by link.
			db.Exec("UPDATE messages SET collection = ? WHERE id = ?", utils.COLLECTION_PENDING, msgID)
			assert.Equal(t, 200, getMessageStatus(t, msgID, ""), "a Pending post stays readable by link")
		})
	}
}

// Mark seen sends up to a hundred ids in one statement. The table has a foreign key to messages,
// so one id that no longer exists (a post purged while the member's page was open) made the whole
// statement fail, and nothing else in the batch was marked. The failure was not a deadlock, so
// the per-row fallback never ran, and the answer was still success.
func TestMarkSeenOneUnknownIdDoesNotLoseTheRest(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("dr2_markseen")

	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	viewerID := CreateTestUser(t, prefix+"_viewer", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, viewerID)
	msgID := CreateTestMessage(t, posterID, prefix+" item", 55.9533, -3.1883)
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
