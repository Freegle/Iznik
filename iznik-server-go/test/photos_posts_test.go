package test

// Photos, and changes to posts: what a client may store on a photo, who may move or turn one,
// and what a giver or a member may change on a live post.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/utils"
	"github.com/gofiber/fiber/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// asDraft takes a test post off its community, so it is a draft again.
func asDraft(t *testing.T, msgID uint64) {
	t.Helper()
	database.DBConn.Exec("DELETE FROM messages_groups WHERE msgid = ?", msgID)
}

func postImage(t *testing.T, token string, body string) (int, uint64) {
	t.Helper()
	url := "/api/image"
	if token != "" {
		url += "?jwt=" + token
	}
	req := httptest.NewRequest("POST", url, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	require.NoError(t, err)
	var result map[string]interface{}
	json.Unmarshal(rsp(resp), &result)
	id, _ := result["id"].(float64)
	return resp.StatusCode, uint64(id)
}

func storedMods(table string, id uint64) string {
	var mods string
	database.DBConn.Raw("SELECT COALESCE(externalmods, '') FROM `"+table+"` WHERE id = ?", id).Scan(&mods)
	return mods
}

func TestCreateImageKeepsOnlyRotateAndAI(t *testing.T) {
	prefix := uniquePrefix("ImgModsClean")

	status, id := postImage(t, "", fmt.Sprintf(
		`{"externaluid":"freegletusd-mods-%s","imgtype":"Message","externalmods":{"rotate":90,"ai":true,"cw":4000,"ch":3000,"precrop":true,"default":"https://photos.example.com/a.jpg"}}`, prefix))
	require.Equal(t, fiber.StatusOK, status)
	assert.JSONEq(t, `{"rotate":90,"ai":true}`, storedMods("messages_attachments", id))

	// A long value is not stored at all, so it can never be cut short into broken JSON.
	long := `{"rotate":180,"pad":"` + strings.Repeat("x", 70000) + `"}`
	status, id = postImage(t, "", fmt.Sprintf(`{"externaluid":"freegletusd-modslong-%s","imgtype":"Message","externalmods":%s}`, prefix, long))
	require.Equal(t, fiber.StatusOK, status)
	assert.JSONEq(t, `{"rotate":180}`, storedMods("messages_attachments", id))

	// The website's own upload sends no settings.
	status, id = postImage(t, "", fmt.Sprintf(`{"externaluid":"freegletusd-modsnone-%s","imgtype":"Message","externalmods":{}}`, prefix))
	require.Equal(t, fiber.StatusOK, status)
	assert.JSONEq(t, `{}`, storedMods("messages_attachments", id))
}

func TestCreateImageRefusesOtherUploadIDs(t *testing.T) {
	for _, uid := range []string{
		"freegletusd-https://photos.example.com/sofa.jpg",
		"https://photos.example.com/sofa.jpg",
		"freegletusd-../other",
		"freegletusd-",
	} {
		status, _ := postImage(t, "", fmt.Sprintf(`{"externaluid":%q,"imgtype":"Message"}`, uid))
		assert.Equal(t, fiber.StatusBadRequest, status, uid)
	}
}

func submitPost(t *testing.T, token string, groupID uint64, attachments []map[string]interface{}) (int, uint64) {
	t.Helper()
	body, _ := json.Marshal(map[string]interface{}{
		"type": "Offer", "item": "Test Photo Chair", "textbody": "A chair", "groupid": groupID,
		"attachments": attachments,
	})
	req := httptest.NewRequest("PUT", "/api/message/submit?jwt="+token, bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, 10000)
	require.NoError(t, err)
	var result map[string]interface{}
	json.Unmarshal(rsp(resp), &result)
	id, _ := result["id"].(float64)
	return resp.StatusCode, uint64(id)
}

func TestSubmitRefusesOtherUploadIDs(t *testing.T) {
	prefix := uniquePrefix("SubmitForeignUID")
	groupID := CreateTestGroup(t, prefix)
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)

	status, _ := submitPost(t, token, groupID, []map[string]interface{}{
		{"externaluid": "freegletusd-https://photos.example.com/sofa.jpg"},
	})
	assert.Equal(t, fiber.StatusBadRequest, status)
}

func TestSubmitDropsClientCropMods(t *testing.T) {
	prefix := uniquePrefix("SubmitCropMods")
	groupID := CreateTestGroup(t, prefix)
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)

	// An upload already turned while the post was written keeps its turn.
	turnedUID := "freegletusd-turned-" + prefix
	status, turnedID := postImage(t, token, fmt.Sprintf(`{"externaluid":%q,"imgtype":"Message","externalmods":{"rotate":270}}`, turnedUID))
	require.Equal(t, fiber.StatusOK, status)

	status, msgID := submitPost(t, token, groupID, []map[string]interface{}{
		{"externaluid": "freegletusd-crop-" + prefix, "externalmods": map[string]interface{}{"cx": 0, "cy": 0, "cw": 4000, "ch": 3000, "ai": true}},
		{"externaluid": turnedUID, "externalmods": map[string]interface{}{"cw": 10, "ch": 10}},
	})
	require.Equal(t, fiber.StatusOK, status)

	var newID uint64
	database.DBConn.Raw("SELECT id FROM messages_attachments WHERE msgid = ? AND externaluid = ?", msgID, "freegletusd-crop-"+prefix).Scan(&newID)
	require.NotZero(t, newID)
	assert.JSONEq(t, `{"ai":true}`, storedMods("messages_attachments", newID))
	assert.JSONEq(t, `{"rotate":270}`, storedMods("messages_attachments", turnedID))
}

func TestRotateKeepsStoredSettings(t *testing.T) {
	prefix := uniquePrefix("RotateKeeps")
	db := database.DBConn
	status, id := postImage(t, "", fmt.Sprintf(`{"externaluid":"freegletusd-keep-%s","imgtype":"Message","externalmods":{"ai":true}}`, prefix))
	require.Equal(t, fiber.StatusOK, status)

	assert.Equal(t, fiber.StatusOK, rotateImage(t, "", id))
	assert.JSONEq(t, `{"rotate":90,"ai":true}`, storedMods("messages_attachments", id))

	// A crop our batch made turns with the photo rather than being lost.
	db.Exec("UPDATE messages_attachments SET externalmods = ? WHERE id = ?", `{"cx":10,"cy":20,"cw":30,"ch":40,"fw":100,"fh":200,"precrop":true}`, id)
	assert.Equal(t, fiber.StatusOK, rotateImage(t, "", id))
	assert.JSONEq(t, `{"rotate":90,"cx":140,"cy":10,"cw":40,"ch":30,"fw":200,"fh":100,"precrop":true}`, storedMods("messages_attachments", id))
}

func TestOwnerCannotAttachImageToLivePostDirectly(t *testing.T) {
	prefix := uniquePrefix("ImgLivePost")
	groupID := CreateTestGroup(t, prefix)
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, ownerToken := CreateTestSession(t, ownerID)
	_, modToken := CreateTestSession(t, modID)
	msgID := CreateTestMessage(t, ownerID, groupID, "Live photo test "+prefix, 55.9533, -3.1883)

	body := func(n string) string {
		return fmt.Sprintf(`{"externaluid":"freegletusd-live-%s-%s","imgtype":"Message","msgid":%d}`, n, prefix, msgID)
	}

	status, _ := postImage(t, ownerToken, body("owner"))
	assert.Equal(t, fiber.StatusForbidden, status, "the owner adds photos to a live post by editing it")
	var count int64
	database.DBConn.Raw("SELECT COUNT(*) FROM messages_attachments WHERE msgid = ?", msgID).Scan(&count)
	assert.Equal(t, int64(0), count)

	status, _ = postImage(t, modToken, body("mod"))
	assert.Equal(t, fiber.StatusOK, status, "a moderator of the post may")

	asDraft(t, msgID)
	status, _ = postImage(t, ownerToken, body("draft"))
	assert.Equal(t, fiber.StatusOK, status, "the owner may while it is a draft")
}

func rotateNewsfeedImage(t *testing.T, token string, id uint64) int {
	t.Helper()
	url := "/api/image"
	if token != "" {
		url += "?jwt=" + token
	}
	req := httptest.NewRequest("POST", url, strings.NewReader(fmt.Sprintf(`{"id":%d,"rotate":180,"imgtype":"Newsfeed"}`, id)))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	require.NoError(t, err)
	return resp.StatusCode
}

func TestRotateNewsfeedImageOnPublishedPostNeedsOwner(t *testing.T) {
	prefix := uniquePrefix("RotateChitChat")
	db := database.DBConn
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	otherID := CreateTestUser(t, prefix+"_other", utils.SYSTEMROLE_USER)
	_, ownerToken := CreateTestSession(t, ownerID)
	_, otherToken := CreateTestSession(t, otherID)

	// A photo stored the old way: the post names it, the photo row names no post.
	status, imgID := postImage(t, "", fmt.Sprintf(`{"externaluid":"freegletusd-nf-%s","imgtype":"Newsfeed"}`, prefix))
	require.Equal(t, fiber.StatusOK, status)
	nfID := CreateTestNewsfeed(t, ownerID, 55.9533, -3.1883, "ChitChat photo "+prefix)
	db.Exec("UPDATE newsfeed SET imageid = ? WHERE id = ?", imgID, nfID)

	assert.Equal(t, fiber.StatusUnauthorized, rotateNewsfeedImage(t, "", imgID))
	assert.Equal(t, fiber.StatusForbidden, rotateNewsfeedImage(t, otherToken, imgID))
	assert.Equal(t, fiber.StatusOK, rotateNewsfeedImage(t, ownerToken, imgID))

	// A photo still being written can be turned, as before.
	status, loose := postImage(t, "", fmt.Sprintf(`{"externaluid":"freegletusd-nfloose-%s","imgtype":"Newsfeed"}`, prefix))
	require.Equal(t, fiber.StatusOK, status)
	assert.Equal(t, fiber.StatusOK, rotateNewsfeedImage(t, "", loose))
}

func TestNewsfeedPostRecordsItselfOnItsPhoto(t *testing.T) {
	prefix := uniquePrefix("ChitChatPhotoLink")
	db := database.DBConn
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	var locID uint64
	db.Raw("SELECT id FROM locations WHERE lat != 0 AND lng != 0 LIMIT 1").Scan(&locID)
	require.NotZero(t, locID)
	db.Exec("UPDATE users SET lastlocation = ? WHERE id = ?", locID, userID)
	_, token := CreateTestSession(t, userID)

	status, imgID := postImage(t, token, fmt.Sprintf(`{"externaluid":"freegletusd-nflink-%s","imgtype":"Newsfeed"}`, prefix))
	require.Equal(t, fiber.StatusOK, status)

	body, _ := json.Marshal(map[string]interface{}{"message": "A photo " + prefix, "imageid": imgID})
	req := httptest.NewRequest("POST", "/api/newsfeed?jwt="+token, bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	require.NoError(t, err)
	require.Equal(t, 200, resp.StatusCode)
	var result map[string]interface{}
	json.Unmarshal(rsp(resp), &result)
	nfID := uint64(result["id"].(float64))
	require.NotZero(t, nfID)

	var parent uint64
	db.Raw("SELECT COALESCE(newsfeedid, 0) FROM newsfeed_images WHERE id = ?", imgID).Scan(&parent)
	assert.Equal(t, nfID, parent)
}

func TestOwnerBadAIImagesIsOneVoteNotForceReject(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("ownerbadai")
	groupID := CreateTestGroup(t, prefix)
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)
	_, ownerToken := CreateTestSession(t, ownerID)
	msgID := CreateTestMessage(t, ownerID, groupID, "Test item "+prefix, 55.0, -1.0)

	aiName := "ownerbadai-" + prefix
	aiUID := "freegletusd-test-" + aiName
	db.Exec("INSERT INTO ai_images (name, externaluid, usage_count, status) VALUES (?, ?, 1, 'active')", aiName, aiUID)
	var aiImageID uint64
	db.Raw("SELECT id FROM ai_images WHERE name = ? ORDER BY id DESC LIMIT 1", aiName).Scan(&aiImageID)
	require.NotZero(t, aiImageID)
	db.Exec("INSERT INTO messages_attachments (msgid, externaluid, externalmods, `primary`) VALUES (?, ?, '{\"ai\":true}', 1)", msgID, aiUID)
	var attID uint64
	db.Raw("SELECT id FROM messages_attachments WHERE msgid = ? ORDER BY id DESC LIMIT 1", msgID).Scan(&attID)
	t.Cleanup(func() {
		db.Exec("DELETE FROM ai_images WHERE id = ?", aiImageID)
		db.Exec("DELETE FROM messages_attachments WHERE id = ?", attID)
		db.Exec("DELETE FROM microactions WHERE aiimageid = ?", aiImageID)
	})

	body := fmt.Sprintf(`{"id":%d,"attachments":[],"badAIImages":[%d]}`, msgID, attID)
	req := httptest.NewRequest("PATCH", "/api/message?jwt="+ownerToken, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req)
	assert.Equal(t, 200, resp.StatusCode)

	var status string
	db.Raw("SELECT status FROM ai_images WHERE id = ?", aiImageID).Scan(&status)
	assert.Equal(t, "active", status, "an owner's removal is one vote, not a rejection for every post")
	var votes int64
	db.Raw("SELECT COUNT(*) FROM microactions WHERE aiimageid = ?", aiImageID).Scan(&votes)
	assert.Equal(t, int64(1), votes)
}

func TestSubmitDuringPostsLockdownIsPending(t *testing.T) {
	prefix := uniquePrefix("SubmitLockdown")
	db := database.DBConn
	groupID := CreateTestGroup(t, prefix)
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)
	db.Exec("UPDATE memberships SET ourPostingStatus = 'DEFAULT' WHERE userid = ? AND groupid = ?", userID, groupID)
	db.Exec("UPDATE `groups` SET settings = JSON_SET(COALESCE(settings, '{}'), '$.moderated', 0, '$.closed', 0) WHERE id = ?", groupID)
	_, token := CreateTestSession(t, userID)

	restore := postsHeld()
	defer restore()

	status, msgID := submitPost(t, token, groupID, nil)
	require.Equal(t, fiber.StatusOK, status)
	var collection string
	db.Raw("SELECT collection FROM messages_groups WHERE msgid = ? AND groupid = ?", msgID, groupID).Scan(&collection)
	assert.Equal(t, "Pending", collection)
}

func bulkInterest(t *testing.T, token string, body map[string]interface{}) int {
	t.Helper()
	bb, _ := json.Marshal(body)
	req := httptest.NewRequest("POST", "/api/message?jwt="+token, bytes.NewBuffer(bb))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, 10000)
	require.NoError(t, err)
	return resp.StatusCode
}

func TestBulkInterestGiverCannotWriteAsReplier(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("bulkasreplier")
	groupID := CreateTestGroup(t, prefix)
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	replierID := CreateTestUser(t, prefix+"_replier", utils.SYSTEMROLE_USER)
	strangerID := CreateTestUser(t, prefix+"_stranger", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, replierID, groupID, utils.ROLE_MEMBER)
	msgID := CreateTestMessage(t, ownerID, groupID, prefix+" Clearance", 55.95, -3.18)
	deskID := addBulkItem(t, msgID, "Desk", 4, "Good")
	ownerToken := getToken(t, ownerID)

	// Someone who never replied: refused, and nothing is written in their name.
	assert.Equal(t, fiber.StatusForbidden, bulkInterest(t, ownerToken, map[string]interface{}{
		"action": "BulkInterest", "id": msgID, "interestuserid": strangerID, "comment": "Words they never wrote",
		"bulkinterest": []map[string]interface{}{{"bulkitemid": deskID, "quantity": 1}},
	}))
	var count int64
	db.Raw("SELECT COUNT(*) FROM chat_messages WHERE userid = ?", strangerID).Scan(&count)
	assert.Equal(t, int64(0), count)

	// Someone who did reply: their quantity changes, their words and collection time do not.
	require.Equal(t, 200, bulkInterest(t, getToken(t, replierID), map[string]interface{}{
		"action": "BulkInterest", "id": msgID, "comment": "Could I have one please?",
		"bulkinterest": []map[string]interface{}{{"bulkitemid": deskID, "quantity": 1, "cancollect": "Monday"}},
	}))
	var before string
	db.Raw("SELECT message FROM chat_messages WHERE userid = ? AND refmsgid = ?", replierID, msgID).Scan(&before)
	require.Contains(t, before, "Could I have one please?")

	require.Equal(t, 200, bulkInterest(t, ownerToken, map[string]interface{}{
		"action": "BulkInterest", "id": msgID, "interestuserid": replierID, "comment": "Words they never wrote",
		"bulkinterest": []map[string]interface{}{{"bulkitemid": deskID, "quantity": 2, "cancollect": "Never"}},
	}))
	var after string
	db.Raw("SELECT message FROM chat_messages WHERE userid = ? AND refmsgid = ?", replierID, msgID).Scan(&after)
	assert.Equal(t, before, after)
	db.Raw("SELECT COUNT(*) FROM chat_messages WHERE userid = ? AND refmsgid = ?", replierID, msgID).Scan(&count)
	assert.Equal(t, int64(1), count)

	var qty int
	var cancollect string
	db.Raw("SELECT quantity, COALESCE(cancollect, '') FROM messages_bulk_items_interest WHERE bulkitemid = ? AND userid = ?", deskID, replierID).
		Row().Scan(&qty, &cancollect)
	assert.Equal(t, 2, qty)
	assert.Equal(t, "Monday", cancollect)
}

func TestBulkInterestReexpressResetsProcessing(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("bulkreexpress")
	groupID := CreateTestGroup(t, prefix)
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	replierID := CreateTestUser(t, prefix+"_replier", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, replierID, groupID, utils.ROLE_MEMBER)
	msgID := CreateTestMessage(t, ownerID, groupID, prefix+" Clearance", 55.95, -3.18)
	deskID := addBulkItem(t, msgID, "Desk", 4, "Good")
	token := getToken(t, replierID)

	send := func(comment string) {
		require.Equal(t, 200, bulkInterest(t, token, map[string]interface{}{
			"action": "BulkInterest", "id": msgID, "comment": comment,
			"bulkinterest": []map[string]interface{}{{"bulkitemid": deskID, "quantity": 1}},
		}))
	}
	send("")

	// The batch has checked and passed the first version.
	db.Exec("UPDATE chat_messages SET processingrequired = 0, processingsuccessful = 1 WHERE userid = ? AND refmsgid = ?", replierID, msgID)

	send("New words")
	var required, successful int
	db.Raw("SELECT processingrequired, processingsuccessful FROM chat_messages WHERE userid = ? AND refmsgid = ?", replierID, msgID).
		Row().Scan(&required, &successful)
	assert.Equal(t, 1, required, "the new text is checked again")
	assert.Equal(t, 0, successful)
}

func TestSetPhotoLeavesAnotherEventsPhoto(t *testing.T) {
	prefix := uniquePrefix("ce_photo_other")
	db := database.DBConn
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	otherID := CreateTestUser(t, prefix+"_other", utils.SYSTEMROLE_USER)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, otherID, groupID, utils.ROLE_MEMBER)
	mine := CreateTestCommunityEvent(t, userID, groupID)
	theirs := CreateTestCommunityEvent(t, otherID, groupID)
	_, token := CreateTestSession(t, userID)

	db.Exec("INSERT INTO communityevents_images (eventid, contenttype) VALUES (?, 'image/jpeg')", theirs)
	var theirPhoto uint64
	db.Raw("SELECT id FROM communityevents_images WHERE eventid = ? ORDER BY id DESC LIMIT 1", theirs).Scan(&theirPhoto)
	db.Exec("INSERT INTO communityevents_images (eventid, contenttype) VALUES (NULL, 'image/jpeg')")
	var loose uint64
	db.Raw("SELECT id FROM communityevents_images WHERE eventid IS NULL ORDER BY id DESC LIMIT 1").Scan(&loose)

	set := func(photo uint64) {
		req := httptest.NewRequest("PATCH", "/api/communityevent?jwt="+token, bytes.NewBufferString(fmt.Sprintf(`{"id":%d,"action":"SetPhoto","photoid":%d}`, mine, photo)))
		req.Header.Set("Content-Type", "application/json")
		resp, _ := getApp().Test(req)
		assert.Equal(t, 200, resp.StatusCode)
	}
	set(theirPhoto)
	set(loose)

	var parent uint64
	db.Raw("SELECT eventid FROM communityevents_images WHERE id = ?", theirPhoto).Scan(&parent)
	assert.Equal(t, theirs, parent)
	db.Raw("SELECT eventid FROM communityevents_images WHERE id = ?", loose).Scan(&parent)
	assert.Equal(t, mine, parent)
}

func TestSetPhotoLeavesAnotherOpportunitysPhoto(t *testing.T) {
	prefix := uniquePrefix("vol_photo_other")
	db := database.DBConn
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	otherID := CreateTestUser(t, prefix+"_other", utils.SYSTEMROLE_USER)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, otherID, groupID, utils.ROLE_MEMBER)
	mine := CreateTestVolunteering(t, userID, groupID)
	theirs := CreateTestVolunteering(t, otherID, groupID)
	_, token := CreateTestSession(t, userID)

	db.Exec("INSERT INTO volunteering_images (opportunityid, contenttype) VALUES (?, 'image/jpeg')", theirs)
	var theirPhoto uint64
	db.Raw("SELECT id FROM volunteering_images WHERE opportunityid = ? ORDER BY id DESC LIMIT 1", theirs).Scan(&theirPhoto)
	db.Exec("INSERT INTO volunteering_images (opportunityid, contenttype) VALUES (NULL, 'image/jpeg')")
	var loose uint64
	db.Raw("SELECT id FROM volunteering_images WHERE opportunityid IS NULL ORDER BY id DESC LIMIT 1").Scan(&loose)

	set := func(photo uint64) {
		req := httptest.NewRequest("PATCH", "/api/volunteering?jwt="+token, bytes.NewBufferString(fmt.Sprintf(`{"id":%d,"action":"SetPhoto","photoid":%d}`, mine, photo)))
		req.Header.Set("Content-Type", "application/json")
		resp, _ := getApp().Test(req)
		assert.Equal(t, 200, resp.StatusCode)
	}
	set(theirPhoto)
	set(loose)

	var parent uint64
	db.Raw("SELECT opportunityid FROM volunteering_images WHERE id = ?", theirPhoto).Scan(&parent)
	assert.Equal(t, theirs, parent)
	db.Raw("SELECT opportunityid FROM volunteering_images WHERE id = ?", loose).Scan(&parent)
	assert.Equal(t, mine, parent)
}

func TestStoryCreateLeavesAnotherStorysPhoto(t *testing.T) {
	prefix := uniquePrefix("story_photo_other")
	db := database.DBConn
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	otherID := CreateTestUser(t, prefix+"_other", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)

	db.Exec("INSERT INTO users_stories (userid, headline, story) VALUES (?, 'Theirs', 'Their story')", otherID)
	var theirs uint64
	db.Raw("SELECT id FROM users_stories WHERE userid = ? ORDER BY id DESC LIMIT 1", otherID).Scan(&theirs)
	db.Exec("INSERT INTO users_stories_images (storyid, contenttype) VALUES (?, 'image/jpeg')", theirs)
	var theirPhoto uint64
	db.Raw("SELECT id FROM users_stories_images WHERE storyid = ? ORDER BY id DESC LIMIT 1", theirs).Scan(&theirPhoto)

	body := fmt.Sprintf(`{"headline":"Mine %s","story":"My story","public":true,"photo":%d}`, prefix, theirPhoto)
	req := httptest.NewRequest("PUT", "/api/story?jwt="+token, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req)
	assert.Equal(t, 200, resp.StatusCode)

	var parent uint64
	db.Raw("SELECT storyid FROM users_stories_images WHERE id = ?", theirPhoto).Scan(&parent)
	assert.Equal(t, theirs, parent)
}
