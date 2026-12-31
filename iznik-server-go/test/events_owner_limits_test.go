package test

import (
	"bytes"
	json2 "encoding/json"
	"fmt"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/freegle/iznik-server-go/database"
	newsfeed2 "github.com/freegle/iznik-server-go/newsfeed"
	"github.com/freegle/iznik-server-go/utils"
	"github.com/stretchr/testify/assert"
)

func patchEventsJSON(t *testing.T, path string, token string, body string) int {
	req := httptest.NewRequest("PATCH", path+"?jwt="+token, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	return resp.StatusCode
}

func TestCommunityEventOwnerSavePendingFalseStaysPending(t *testing.T) {
	prefix := uniquePrefix("ce_ownpend")
	ownerID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)
	eventID := CreateTestCommunityEvent(t, ownerID, groupID)
	_, token := CreateTestSession(t, ownerID)
	db := database.DBConn
	db.Exec("UPDATE communityevents SET pending = 1 WHERE id = ?", eventID)

	// The website sends the whole event, pending included: the save still works.
	status := patchEventsJSON(t, "/api/communityevent", token, fmt.Sprintf(`{"id":%d,"pending":false,"title":"Edited title"}`, eventID))
	assert.Equal(t, 200, status)
	status = patchEventsJSON(t, "/api/communityevent", token, fmt.Sprintf(`{"id":%d,"pending":false}`, eventID))
	assert.Equal(t, 200, status)

	var pending int
	var title string
	db.Raw("SELECT pending FROM communityevents WHERE id = ?", eventID).Scan(&pending)
	db.Raw("SELECT title FROM communityevents WHERE id = ?", eventID).Scan(&title)
	assert.Equal(t, 1, pending, "the owner's save must not approve the event")
	assert.Equal(t, "Edited title", title)
}

func TestVolunteeringOwnerSavePendingFalseStaysPending(t *testing.T) {
	prefix := uniquePrefix("vol_ownpend")
	ownerID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)
	volID := CreateTestVolunteering(t, ownerID, groupID)
	_, token := CreateTestSession(t, ownerID)
	db := database.DBConn
	db.Exec("UPDATE volunteering SET pending = 1 WHERE id = ?", volID)

	status := patchEventsJSON(t, "/api/volunteering", token, fmt.Sprintf(`{"id":%d,"pending":false,"title":"Edited title"}`, volID))
	assert.Equal(t, 200, status)
	status = patchEventsJSON(t, "/api/volunteering", token, fmt.Sprintf(`{"id":%d,"pending":false}`, volID))
	assert.Equal(t, 200, status)

	var pending int
	db.Raw("SELECT pending FROM volunteering WHERE id = ?", volID).Scan(&pending)
	assert.Equal(t, 1, pending, "the owner's save must not approve the opportunity")
}

func TestVolunteeringNationalReviewerApprovesGrouplessOpportunity(t *testing.T) {
	prefix := uniquePrefix("vol_natappr")
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	reviewerID := CreateTestUser(t, prefix+"_rev", utils.SYSTEMROLE_MODERATOR)
	db := database.DBConn
	db.Exec("INSERT INTO volunteering (userid, title, description, location, pending, deleted, expired) VALUES (?, 'National op', 'desc', '', 1, 0, 0)", ownerID)
	var volID uint64
	db.Raw("SELECT id FROM volunteering WHERE userid = ? ORDER BY id DESC LIMIT 1", ownerID).Scan(&volID)
	db.Exec("UPDATE users SET permissions = 'NationalVolunteers' WHERE id = ?", reviewerID)
	defer db.Exec("UPDATE users SET permissions = NULL WHERE id = ?", reviewerID)
	_, token := CreateTestSession(t, reviewerID)

	status := patchEventsJSON(t, "/api/volunteering", token, fmt.Sprintf(`{"id":%d,"pending":false}`, volID))
	assert.Equal(t, 200, status)

	var pending int
	db.Raw("SELECT pending FROM volunteering WHERE id = ?", volID).Scan(&pending)
	assert.Equal(t, 0, pending, "a national reviewer approves a groupless opportunity")
}

func TestCommunityEventRemoveDateOnlyTouchesOwnEvent(t *testing.T) {
	prefix := uniquePrefix("ce_remdo")
	ownerID := CreateTestUser(t, prefix+"_a", utils.SYSTEMROLE_USER)
	otherID := CreateTestUser(t, prefix+"_b", utils.SYSTEMROLE_USER)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, otherID, groupID, utils.ROLE_MEMBER)
	mine := CreateTestCommunityEvent(t, ownerID, groupID)
	theirs := CreateTestCommunityEvent(t, otherID, groupID)
	_, token := CreateTestSession(t, ownerID)
	db := database.DBConn
	var theirDate, myDate uint64
	db.Raw("SELECT id FROM communityevents_dates WHERE eventid = ? LIMIT 1", theirs).Scan(&theirDate)
	db.Raw("SELECT id FROM communityevents_dates WHERE eventid = ? LIMIT 1", mine).Scan(&myDate)
	assert.Greater(t, theirDate, uint64(0))

	patchEventsJSON(t, "/api/communityevent", token, fmt.Sprintf(`{"id":%d,"action":"RemoveDate","dateid":%d}`, mine, theirDate))
	var n int64
	db.Raw("SELECT COUNT(*) FROM communityevents_dates WHERE id = ?", theirDate).Scan(&n)
	assert.Equal(t, int64(1), n, "another event's date is left alone")

	patchEventsJSON(t, "/api/communityevent", token, fmt.Sprintf(`{"id":%d,"action":"RemoveDate","dateid":%d}`, mine, myDate))
	db.Raw("SELECT COUNT(*) FROM communityevents_dates WHERE id = ?", myDate).Scan(&n)
	assert.Equal(t, int64(0), n, "the event's own date is removed")
}

func TestVolunteeringRemoveDateOnlyTouchesOwnOpportunity(t *testing.T) {
	prefix := uniquePrefix("vol_remdo")
	ownerID := CreateTestUser(t, prefix+"_a", utils.SYSTEMROLE_USER)
	otherID := CreateTestUser(t, prefix+"_b", utils.SYSTEMROLE_USER)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, otherID, groupID, utils.ROLE_MEMBER)
	mine := CreateTestVolunteering(t, ownerID, groupID)
	theirs := CreateTestVolunteering(t, otherID, groupID)
	_, token := CreateTestSession(t, ownerID)
	db := database.DBConn
	var theirDate, myDate uint64
	db.Raw("SELECT id FROM volunteering_dates WHERE volunteeringid = ? LIMIT 1", theirs).Scan(&theirDate)
	db.Raw("SELECT id FROM volunteering_dates WHERE volunteeringid = ? LIMIT 1", mine).Scan(&myDate)
	assert.Greater(t, theirDate, uint64(0))

	patchEventsJSON(t, "/api/volunteering", token, fmt.Sprintf(`{"id":%d,"action":"RemoveDate","dateid":%d}`, mine, theirDate))
	var n int64
	db.Raw("SELECT COUNT(*) FROM volunteering_dates WHERE id = ?", theirDate).Scan(&n)
	assert.Equal(t, int64(1), n, "another opportunity's date is left alone")

	patchEventsJSON(t, "/api/volunteering", token, fmt.Sprintf(`{"id":%d,"action":"RemoveDate","dateid":%d}`, mine, myDate))
	db.Raw("SELECT COUNT(*) FROM volunteering_dates WHERE id = ?", myDate).Scan(&n)
	assert.Equal(t, int64(0), n, "the opportunity's own date is removed")
}

func getNewsfeedSingle(t *testing.T, id uint64, token string) (int, newsfeed2.Newsfeed) {
	url := "/api/newsfeed/" + strconv.FormatUint(id, 10)
	if token != "" {
		url += "?jwt=" + token
	}
	resp, _ := getApp().Test(httptest.NewRequest("GET", url, nil))
	var single newsfeed2.Newsfeed
	if resp.StatusCode == 200 {
		json2.Unmarshal(rsp(resp), &single)
	}
	return resp.StatusCode, single
}

func TestNewsfeedSingleHidesRemovedPostsFromOthers(t *testing.T) {
	prefix := uniquePrefix("nf_removed")
	authorID, authorToken := CreateFullTestUser(t, prefix+"_a")
	_, otherToken := CreateFullTestUser(t, prefix+"_b")
	modID := CreateTestUser(t, prefix+"_m", utils.SYSTEMROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)
	db := database.DBConn

	deletedID := CreateTestNewsfeed(t, authorID, 55.95, -3.18, "Deleted post "+prefix)
	db.Exec("UPDATE newsfeed SET deleted = NOW() WHERE id = ?", deletedID)
	hiddenID := CreateTestNewsfeed(t, authorID, 55.95, -3.18, "Hidden post "+prefix)
	db.Exec("UPDATE newsfeed SET hidden = NOW(), hiddenby = ? WHERE id = ?", modID, hiddenID)
	reviewID := CreateTestNewsfeed(t, authorID, 55.95, -3.18, "Reported post "+prefix)
	db.Exec("UPDATE newsfeed SET reviewrequired = 1 WHERE id = ?", reviewID)

	for _, id := range []uint64{deletedID, hiddenID} {
		status, _ := getNewsfeedSingle(t, id, "")
		assert.Equal(t, 404, status, "anonymous, post %d", id)
		status, _ = getNewsfeedSingle(t, id, otherToken)
		assert.Equal(t, 404, status, "another member, post %d", id)
		status, _ = getNewsfeedSingle(t, id, modToken)
		assert.Equal(t, 200, status, "moderator, post %d", id)
	}

	// A reported post waits for a moderator and stays open to everyone until then.
	for _, token := range []string{"", otherToken, authorToken, modToken} {
		status, _ := getNewsfeedSingle(t, reviewID, token)
		assert.Equal(t, 200, status, "reported post")
	}

	// The author still sees their own hidden post, without who hid it.
	status, single := getNewsfeedSingle(t, hiddenID, authorToken)
	assert.Equal(t, 200, status)
	assert.Equal(t, uint64(0), single.Hiddenby)

	// A moderator still sees who hid it.
	_, single = getNewsfeedSingle(t, hiddenID, modToken)
	assert.Equal(t, modID, single.Hiddenby)

	// An ordinary post is unchanged for everyone.
	liveID := CreateTestNewsfeed(t, authorID, 55.95, -3.18, "Live post "+prefix)
	status, _ = getNewsfeedSingle(t, liveID, "")
	assert.Equal(t, 200, status)
}

func TestNewsfeedSingleSuppressedAuthorSeesOwnPost(t *testing.T) {
	prefix := uniquePrefix("nf_suppr")
	authorID, authorToken := CreateFullTestUser(t, prefix)
	db := database.DBConn
	id := CreateTestNewsfeed(t, authorID, 55.95, -3.18, "Suppressed author post "+prefix)
	db.Exec("UPDATE users SET newsfeedmodstatus = ? WHERE id = ?", utils.NEWSFEED_MODSTATUS_SUPPRESSED, authorID)
	defer db.Exec("UPDATE users SET newsfeedmodstatus = NULL WHERE id = ?", authorID)

	status, _ := getNewsfeedSingle(t, id, authorToken)
	assert.Equal(t, 200, status)
	status, _ = getNewsfeedSingle(t, id, "")
	assert.Equal(t, 404, status)
}

func TestNewsfeedSinglePreviewsRepeatedLinksOnce(t *testing.T) {
	prefix := uniquePrefix("nf_prev")
	authorID, _ := CreateFullTestUser(t, prefix)
	db := database.DBConn
	url1 := "https://" + prefix + "-one.example.com/page"
	url2 := "https://" + prefix + "-two.example.com/page"
	db.Exec("INSERT INTO link_previews (url, title) VALUES (?, 'One'), (?, 'Two')", url1, url2)
	defer db.Exec("DELETE FROM link_previews WHERE url IN (?, ?)", url1, url2)

	msg := strings.Repeat(url1+" ", 50) + url2
	id := CreateTestNewsfeed(t, authorID, 55.95, -3.18, msg)
	status, single := getNewsfeedSingle(t, id, "")
	assert.Equal(t, 200, status)
	assert.Len(t, single.Previews, 2)
	if len(single.Previews) == 2 {
		assert.Equal(t, url1, single.Previews[0].Url)
		assert.Equal(t, url2, single.Previews[1].Url)
	}

	// Only the first five different links are looked up.
	var many []string
	for i := 0; i < 8; i++ {
		u := fmt.Sprintf("https://%s-%d.example.com/", prefix, i)
		many = append(many, u)
		db.Exec("INSERT INTO link_previews (url, title) VALUES (?, 'x')", u)
		defer db.Exec("DELETE FROM link_previews WHERE url = ?", u)
	}
	id2 := CreateTestNewsfeed(t, authorID, 55.95, -3.18, strings.Join(many, " "))
	_, single2 := getNewsfeedSingle(t, id2, "")
	assert.Len(t, single2.Previews, 5)
}
