package test

import (
	"bytes"
	json2 "encoding/json"
	"fmt"
	"net/http/httptest"
	"testing"

	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/utils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func nfActionAs(t *testing.T, token string, id uint64, action string) int {
	body := fmt.Sprintf(`{"id":%d,"action":"%s","reason":"Not nice"}`, id, action)
	req := httptest.NewRequest("POST", "/api/newsfeed?jwt="+token, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	require.NoError(t, err)
	return resp.StatusCode
}

func reviewRequired(id uint64) int {
	var r int
	database.DBConn.Raw("SELECT reviewrequired FROM newsfeed WHERE id = ?", id).Scan(&r)
	return r
}

func addToChitChatTeam(t *testing.T, userID uint64) {
	db := database.DBConn
	var teamID uint64
	db.Raw("SELECT id FROM teams WHERE name = 'ChitChat Moderation'").Scan(&teamID)
	if teamID == 0 {
		db.Exec("INSERT INTO teams (name) VALUES ('ChitChat Moderation')")
		db.Raw("SELECT id FROM teams WHERE name = 'ChitChat Moderation'").Scan(&teamID)
	}
	db.Exec("INSERT INTO teams_members (teamid, userid) VALUES (?, ?)", teamID, userID)
}

func singleNewsfeed(t *testing.T, token string, id uint64) map[string]interface{} {
	resp, err := getApp().Test(httptest.NewRequest("GET", fmt.Sprintf("/api/newsfeed/%d?jwt=%s", id, token), nil))
	require.NoError(t, err)
	require.Equal(t, 200, resp.StatusCode)
	var nf map[string]interface{}
	json2.Unmarshal(rsp(resp), &nf)
	return nf
}

// A report still hides a post at once. A ChitChat moderator can put it back; a report by somebody
// else hides it again, and a second report by the same person does not.
func TestNewsfeedReportedPostCanBePutBack(t *testing.T) {
	prefix := uniquePrefix("nf_putback")
	authorID := CreateTestUser(t, prefix+"_author", utils.SYSTEMROLE_USER)
	_, authorToken := CreateTestSession(t, authorID)
	reporterID := CreateTestUser(t, prefix+"_reporter", utils.SYSTEMROLE_USER)
	_, reporterToken := CreateTestSession(t, reporterID)
	otherID := CreateTestUser(t, prefix+"_other", utils.SYSTEMROLE_USER)
	_, otherToken := CreateTestSession(t, otherID)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	addToChitChatTeam(t, modID)
	_, modToken := CreateTestSession(t, modID)
	plainModID := CreateTestUser(t, prefix+"_plainmod", utils.SYSTEMROLE_MODERATOR)
	_, plainModToken := CreateTestSession(t, plainModID)

	nfID := CreateTestNewsfeed(t, authorID, 52.2, -0.1, "Put back "+prefix)

	assert.Equal(t, 200, nfActionAs(t, reporterToken, nfID, "Report"))
	assert.Equal(t, 1, reviewRequired(nfID), "the first report hides it")

	// The moderators who get the report see it marked; nobody else does, the author included.
	assert.Equal(t, true, singleNewsfeed(t, modToken, nfID)["reported"])
	assert.Nil(t, singleNewsfeed(t, authorToken, nfID)["reported"])
	assert.Nil(t, singleNewsfeed(t, plainModToken, nfID)["reported"])

	// Only ChitChat moderators may put it back.
	assert.Equal(t, 403, nfActionAs(t, otherToken, nfID, "PutBack"))
	assert.Equal(t, 403, nfActionAs(t, plainModToken, nfID, "PutBack"))
	assert.Equal(t, 1, reviewRequired(nfID))
	assert.Equal(t, 200, nfActionAs(t, modToken, nfID, "PutBack"))
	assert.Equal(t, 0, reviewRequired(nfID), "put back")
	assert.Nil(t, singleNewsfeed(t, modToken, nfID)["reported"])

	assert.Equal(t, 200, nfActionAs(t, reporterToken, nfID, "Report"))
	assert.Equal(t, 0, reviewRequired(nfID), "the same person reporting again does not hide it")

	var tasks int64
	database.DBConn.Raw("SELECT COUNT(*) FROM background_tasks WHERE task_type = 'email_chitchat_report' AND data LIKE ?",
		fmt.Sprintf("%%\"newsfeed_id\": %d%%", nfID)).Scan(&tasks)
	assert.Equal(t, int64(2), tasks, "both reports reach the moderators")

	assert.Equal(t, 200, nfActionAs(t, otherToken, nfID, "Report"))
	assert.Equal(t, 1, reviewRequired(nfID), "a report by somebody else hides it again")
}

// Pinned posts and Freegle announcements are not hidden by a report, which still reaches the moderators.
func TestNewsfeedReportDoesNotHidePinnedOrAlert(t *testing.T) {
	prefix := uniquePrefix("nf_reportpin")
	authorID := CreateTestUser(t, prefix+"_author", utils.SYSTEMROLE_SUPPORT)
	reporterID := CreateTestUser(t, prefix+"_reporter", utils.SYSTEMROLE_USER)
	_, reporterToken := CreateTestSession(t, reporterID)

	pinned := CreateTestNewsfeed(t, authorID, 52.2, -0.1, "Pinned "+prefix)
	database.DBConn.Exec("UPDATE newsfeed SET pinned = 1 WHERE id = ?", pinned)
	alert := CreateTestNewsfeed(t, authorID, 52.2, -0.1, "Alert "+prefix)
	database.DBConn.Exec("UPDATE newsfeed SET type = ? WHERE id = ?", utils.NEWSFEED_TYPE_ALERT, alert)

	for _, id := range []uint64{pinned, alert} {
		assert.Equal(t, 200, nfActionAs(t, reporterToken, id, "Report"))
		assert.Equal(t, 0, reviewRequired(id))

		var reports int64
		database.DBConn.Raw("SELECT COUNT(*) FROM newsfeed_reports WHERE newsfeedid = ?", id).Scan(&reports)
		assert.Equal(t, int64(1), reports)
	}
}

// ChitChat moderators see a reported post in the feed, marked, so that they can find it. Others do not.
func TestNewsfeedReportedPostInTheFeedForChitChatModerators(t *testing.T) {
	prefix := uniquePrefix("nf_reportfeed")
	authorID := CreateTestUser(t, prefix+"_author", utils.SYSTEMROLE_USER)
	otherID := CreateTestUser(t, prefix+"_other", utils.SYSTEMROLE_USER)
	_, otherToken := CreateTestSession(t, otherID)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	addToChitChatTeam(t, modID)
	_, modToken := CreateTestSession(t, modID)

	nfID := CreateTestNewsfeed(t, authorID, 52.2, -0.1, "In the feed "+prefix)
	database.DBConn.Exec("UPDATE newsfeed SET reviewrequired = 1 WHERE id = ?", nfID)

	feed := func(token string) map[string]interface{} {
		resp, err := getApp().Test(httptest.NewRequest("GET", "/api/newsfeed?distance=anywhere&jwt="+token, nil), 60000)
		require.NoError(t, err)
		var items []map[string]interface{}
		json2.Unmarshal(rsp(resp), &items)
		for _, it := range items {
			if uint64(it["id"].(float64)) == nfID {
				return it
			}
		}
		return nil
	}

	if it := feed(modToken); assert.NotNil(t, it, "a ChitChat moderator") {
		assert.Equal(t, true, it["reported"])
	}
	assert.Nil(t, feed(otherToken), "another member")
}
