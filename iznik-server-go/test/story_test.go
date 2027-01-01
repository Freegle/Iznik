package test

import (
	"bytes"
	json2 "encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/utils"
	"github.com/stretchr/testify/assert"
)

func createTestStory(t *testing.T, userID uint64) uint64 {
	db := database.DBConn

	result := db.Exec("INSERT INTO users_stories (userid, date, public, headline, story, reviewed) "+
		"VALUES (?, NOW(), 1, 'Test Headline', 'Test story text', 1)", userID)

	if result.Error != nil {
		t.Fatalf("ERROR: Failed to create story: %v", result.Error)
	}

	var storyID uint64
	db.Raw("SELECT id FROM users_stories WHERE userid = ? ORDER BY id DESC LIMIT 1", userID).Scan(&storyID)

	if storyID == 0 {
		t.Fatalf("ERROR: Story was created but ID not found")
	}

	return storyID
}

func TestStory(t *testing.T) {
	// Get non-existent story - should return 404.
	// Use a high ID to avoid collision with fixture data from testenv.php.
	resp, _ := getApp().Test(httptest.NewRequest("GET", "/api/story/999999999", nil))
	assert.Equal(t, 404, resp.StatusCode)
}

func TestStory_ValidStory(t *testing.T) {
	prefix := uniquePrefix("storyval")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	storyID := createTestStory(t, userID)

	resp, _ := getApp().Test(httptest.NewRequest("GET", "/api/story/"+fmt.Sprint(storyID), nil))
	assert.Equal(t, 200, resp.StatusCode)

	type StoryResponse struct {
		ID       uint64 `json:"id"`
		Headline string `json:"headline"`
	}
	var story StoryResponse
	json2.Unmarshal(rsp(resp), &story)
	assert.Equal(t, storyID, story.ID)
	assert.Equal(t, "Test Headline", story.Headline)
}

func TestStory_InvalidID(t *testing.T) {
	// Non-integer ID
	resp, _ := getApp().Test(httptest.NewRequest("GET", "/api/story/notanint", nil))
	assert.Equal(t, 404, resp.StatusCode)
}

// TestStory_UnreviewedHiddenFromAnon verifies GET /story/:id gates unreviewed /
// non-public stories: anonymous callers get 404, the author still sees it.
func TestStory_UnreviewedHiddenFromAnon(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("storyunrev")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)

	// public=1 but reviewed=0 — not yet approved, so it must not be world-readable.
	db.Exec("INSERT INTO users_stories (userid, date, public, headline, story, reviewed) "+
		"VALUES (?, NOW(), 1, 'Secret Headline', 'Secret text', 0)", userID)
	var storyID uint64
	db.Raw("SELECT id FROM users_stories WHERE userid = ? ORDER BY id DESC LIMIT 1", userID).Scan(&storyID)
	defer db.Exec("DELETE FROM users_stories WHERE id = ?", storyID)

	// Anonymous: hidden.
	resp, _ := getApp().Test(httptest.NewRequest("GET", "/api/story/"+fmt.Sprint(storyID), nil))
	assert.Equal(t, 404, resp.StatusCode)

	// Author: can still see their own unreviewed story.
	_, token := CreateTestSession(t, userID)
	resp2, _ := getApp().Test(httptest.NewRequest("GET", "/api/story/"+fmt.Sprint(storyID)+"?jwt="+token, nil))
	assert.Equal(t, 200, resp2.StatusCode)
}

func TestListStory(t *testing.T) {
	resp, _ := getApp().Test(httptest.NewRequest("GET", "/api/story", nil))
	assert.Equal(t, 200, resp.StatusCode)

	var ids []uint64
	json2.Unmarshal(rsp(resp), &ids)
}

func TestGroupStory(t *testing.T) {
	// Group 0 - should return empty
	resp, _ := getApp().Test(httptest.NewRequest("GET", "/api/story/group/0", nil))
	assert.Equal(t, 200, resp.StatusCode)

	var ids []uint64
	json2.Unmarshal(rsp(resp), &ids)
}

func TestGroupStory_WithData(t *testing.T) {
	// Story is linked to group via user's membership, not a separate table
	prefix := uniquePrefix("storygrp")
	groupID := CreateTestGroup(t, prefix)
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)
	createTestStory(t, userID)

	resp, _ := getApp().Test(httptest.NewRequest("GET", "/api/story/group/"+fmt.Sprint(groupID), nil))
	assert.Equal(t, 200, resp.StatusCode)

	var ids []uint64
	json2.Unmarshal(rsp(resp), &ids)
	assert.Greater(t, len(ids), 0)
}

func TestStory_V2Path(t *testing.T) {
	resp, _ := getApp().Test(httptest.NewRequest("GET", "/apiv2/story", nil))
	assert.Equal(t, 200, resp.StatusCode)
}

func TestListStoryReviewedFilter(t *testing.T) {
	prefix := uniquePrefix("story_reviewed")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)

	// Create one reviewed+public story and one unreviewed story
	reviewedID := CreateTestStory(t, userID, "Reviewed Story "+prefix, "A reviewed story", true, true)
	unreviewedID := CreateTestStory(t, userID, "Unreviewed Story "+prefix, "An unreviewed story", false, true)

	// Default list (no params) should return only reviewed stories
	resp, _ := getApp().Test(httptest.NewRequest("GET", "/api/story?limit=1000", nil))
	assert.Equal(t, 200, resp.StatusCode)
	var defaultIDs []uint64
	json2.Unmarshal(rsp(resp), &defaultIDs)
	assert.Contains(t, defaultIDs, reviewedID, "Default list should include reviewed stories")
	assert.NotContains(t, defaultIDs, unreviewedID, "Default list should exclude unreviewed stories")

	// With reviewed=0 should return only unreviewed stories
	resp, _ = getApp().Test(httptest.NewRequest("GET", "/api/story?reviewed=0&limit=1000", nil))
	assert.Equal(t, 200, resp.StatusCode)
	var unreviewedIDs []uint64
	json2.Unmarshal(rsp(resp), &unreviewedIDs)
	assert.Contains(t, unreviewedIDs, unreviewedID, "reviewed=0 should include unreviewed stories")
	assert.NotContains(t, unreviewedIDs, reviewedID, "reviewed=0 should exclude reviewed stories")

	// With reviewed=1 should return only reviewed stories (explicit)
	resp, _ = getApp().Test(httptest.NewRequest("GET", "/api/story?reviewed=1&limit=1000", nil))
	assert.Equal(t, 200, resp.StatusCode)
	var reviewedIDs []uint64
	json2.Unmarshal(rsp(resp), &reviewedIDs)
	assert.Contains(t, reviewedIDs, reviewedID, "reviewed=1 should include reviewed stories")
	assert.NotContains(t, reviewedIDs, unreviewedID, "reviewed=1 should exclude unreviewed stories")
}

func TestListStoryPublicFilter(t *testing.T) {
	prefix := uniquePrefix("story_public")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)

	// Create one public and one non-public story (both reviewed)
	publicID := CreateTestStory(t, userID, "Public Story "+prefix, "A public story", true, true)
	privateID := CreateTestStory(t, userID, "Private Story "+prefix, "A private story", true, false)

	// Default list should return only public stories
	resp, _ := getApp().Test(httptest.NewRequest("GET", "/api/story?limit=1000", nil))
	assert.Equal(t, 200, resp.StatusCode)
	var defaultIDs []uint64
	json2.Unmarshal(rsp(resp), &defaultIDs)
	assert.Contains(t, defaultIDs, publicID, "Default list should include public stories")
	assert.NotContains(t, defaultIDs, privateID, "Default list should exclude private stories")

	// With public=0 should return non-public stories
	resp, _ = getApp().Test(httptest.NewRequest("GET", "/api/story?public=0&limit=1000", nil))
	assert.Equal(t, 200, resp.StatusCode)
	var privateIDs []uint64
	json2.Unmarshal(rsp(resp), &privateIDs)
	assert.Contains(t, privateIDs, privateID, "public=0 should include private stories")
	assert.NotContains(t, privateIDs, publicID, "public=0 should exclude public stories")
}

func TestListStoryGroupReviewedFilter(t *testing.T) {
	prefix := uniquePrefix("story_group_rev")
	groupID := CreateTestGroup(t, prefix)
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)

	// Create reviewed and unreviewed stories for this group member
	reviewedID := CreateTestStory(t, userID, "Group Reviewed "+prefix, "reviewed", true, true)
	unreviewedID := CreateTestStory(t, userID, "Group Unreviewed "+prefix, "unreviewed", false, true)

	// Default group list should return only reviewed
	url := fmt.Sprintf("/api/story/group/%d?limit=1000", groupID)
	resp, _ := getApp().Test(httptest.NewRequest("GET", url, nil))
	assert.Equal(t, 200, resp.StatusCode)
	var defaultIDs []uint64
	json2.Unmarshal(rsp(resp), &defaultIDs)
	assert.Contains(t, defaultIDs, reviewedID)
	assert.NotContains(t, defaultIDs, unreviewedID)

	// reviewed=0 should return unreviewed
	url = fmt.Sprintf("/api/story/group/%d?reviewed=0&limit=1000", groupID)
	resp, _ = getApp().Test(httptest.NewRequest("GET", url, nil))
	assert.Equal(t, 200, resp.StatusCode)
	var unreviewedIDs []uint64
	json2.Unmarshal(rsp(resp), &unreviewedIDs)
	assert.Contains(t, unreviewedIDs, unreviewedID)
	assert.NotContains(t, unreviewedIDs, reviewedID)
}

// TestGroupStory_ExcludesRippleOnlyMembership verifies that a membership created purely as a
// side effect of rippling (memberships.rippled = 1) does not attribute a member's story to that
// group's public Stories feed. A ripple-only membership is not a relationship with the
// community - it exists only so a post
// that rippled there can be moderated - so it must not decide which group's Stories page shows
// somebody's story either.
func TestGroupStory_ExcludesRippleOnlyMembership(t *testing.T) {
	prefix := uniquePrefix("story_rippled")
	db := database.DBConn
	groupID := CreateTestGroup(t, prefix)
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)

	// Downgrade the membership to ripple-only: the user's sole tie to this group is a post of
	// theirs that rippled in, not anything they did themselves.
	db.Exec("UPDATE memberships SET rippled = 1 WHERE userid = ? AND groupid = ?", userID, groupID)

	storyID := CreateTestStory(t, userID, "Rippled Membership "+prefix, "story text", true, true)

	url := fmt.Sprintf("/api/story/group/%d?limit=1000", groupID)
	resp, _ := getApp().Test(httptest.NewRequest("GET", url, nil))
	assert.Equal(t, 200, resp.StatusCode)

	var ids []uint64
	json2.Unmarshal(rsp(resp), &ids)
	assert.NotContains(t, ids, storyID, "A ripple-only membership must not attribute a story to that group's feed")
}

// A TrashNothing poster placed on a group they did not choose (implicit = 1, rippled = 0) has no
// more of a relationship with it than a ripple-only member does.
func TestGroupStory_ExcludesTrashNothingImplicitMembership(t *testing.T) {
	prefix := uniquePrefix("story_tnimplicit")
	db := database.DBConn
	groupID := CreateTestGroup(t, prefix)
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)
	db.Exec("UPDATE memberships SET rippled = 0, implicit = 1, added_origin = 'tn_unaddressed' WHERE userid = ? AND groupid = ?",
		userID, groupID)

	storyID := CreateTestStory(t, userID, "TN Implicit Membership "+prefix, "story text", true, true)

	resp, _ := getApp().Test(httptest.NewRequest("GET", fmt.Sprintf("/api/story/group/%d?limit=1000", groupID), nil))
	assert.Equal(t, 200, resp.StatusCode)

	var ids []uint64
	json2.Unmarshal(rsp(resp), &ids)
	assert.NotContains(t, ids, storyID, "an implicit membership must not attribute a story to that group's feed")
}

func TestListStoryNewsletterReviewedFilter(t *testing.T) {
	prefix := uniquePrefix("story_nlrev")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	db := database.DBConn

	// Create two reviewed+public stories
	nlReviewedID := CreateTestStory(t, userID, "NL Reviewed "+prefix, "newsletter reviewed story", true, true)
	nlNotReviewedID := CreateTestStory(t, userID, "NL Not Reviewed "+prefix, "not newsletter reviewed", true, true)

	// Mark one as newsletter-reviewed
	db.Exec("UPDATE users_stories SET newsletterreviewed = 1 WHERE id = ?", nlReviewedID)

	// Default list (no newsletterreviewed param) should return both
	resp, _ := getApp().Test(httptest.NewRequest("GET", "/api/story?limit=1000", nil))
	assert.Equal(t, 200, resp.StatusCode)
	var allIDs []uint64
	json2.Unmarshal(rsp(resp), &allIDs)
	assert.Contains(t, allIDs, nlReviewedID, "Default should include newsletter-reviewed")
	assert.Contains(t, allIDs, nlNotReviewedID, "Default should include non-newsletter-reviewed")

	// newsletterreviewed=1 should return only newsletter-reviewed stories
	resp, _ = getApp().Test(httptest.NewRequest("GET", "/api/story?newsletterreviewed=1&limit=1000", nil))
	assert.Equal(t, 200, resp.StatusCode)
	var nlRevIDs []uint64
	json2.Unmarshal(rsp(resp), &nlRevIDs)
	assert.Contains(t, nlRevIDs, nlReviewedID, "newsletterreviewed=1 should include newsletter-reviewed")
	assert.NotContains(t, nlRevIDs, nlNotReviewedID, "newsletterreviewed=1 should exclude non-newsletter-reviewed")

	// newsletterreviewed=0 should return only non-newsletter-reviewed stories
	resp, _ = getApp().Test(httptest.NewRequest("GET", "/api/story?newsletterreviewed=0&limit=1000", nil))
	assert.Equal(t, 200, resp.StatusCode)
	var nlNotRevIDs []uint64
	json2.Unmarshal(rsp(resp), &nlNotRevIDs)
	assert.Contains(t, nlNotRevIDs, nlNotReviewedID, "newsletterreviewed=0 should include non-newsletter-reviewed")
	assert.NotContains(t, nlNotRevIDs, nlReviewedID, "newsletterreviewed=0 should exclude newsletter-reviewed")
}

func TestPutStory(t *testing.T) {
	prefix := uniquePrefix("stwr_put")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)

	body := `{"public":true,"headline":"My Test Headline","story":"This is my test story about freegling."}`
	req := httptest.NewRequest("PUT", "/api/story?jwt="+token, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json2.Unmarshal(rsp(resp), &result)
	assert.Equal(t, float64(0), result["ret"])
	assert.Equal(t, "Success", result["status"])
	assert.Greater(t, result["id"], float64(0))

	// Verify in DB
	db := database.DBConn
	storyID := uint64(result["id"].(float64))
	var headline string
	var storyText string
	var public int
	var userid uint64
	db.Raw("SELECT headline, story, public, userid FROM users_stories WHERE id = ?", storyID).Row().Scan(&headline, &storyText, &public, &userid)
	assert.Equal(t, "My Test Headline", headline)
	assert.Equal(t, "This is my test story about freegling.", storyText)
	assert.Equal(t, 1, public)
	assert.Equal(t, userID, userid)
}

func TestPutStoryNotLoggedIn(t *testing.T) {
	body := `{"public":true,"headline":"Test","story":"Test story"}`
	req := httptest.NewRequest("PUT", "/api/story", bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req)
	assert.Equal(t, 401, resp.StatusCode)
}

func TestPostStoryLike(t *testing.T) {
	prefix := uniquePrefix("stwr_like")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)
	storyID := CreateTestStory(t, userID, "Like Test "+prefix, "A story to like", true, true)

	body := fmt.Sprintf(`{"id":%d}`, storyID)
	req := httptest.NewRequest("POST", "/api/story/like?jwt="+token, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json2.Unmarshal(rsp(resp), &result)
	assert.Equal(t, float64(0), result["ret"])
	assert.Equal(t, "Success", result["status"])

	// Verify like exists in DB
	db := database.DBConn
	var count int64
	db.Raw("SELECT COUNT(*) FROM users_stories_likes WHERE storyid = ? AND userid = ?", storyID, userID).Scan(&count)
	assert.Equal(t, int64(1), count)
}

func TestPostStoryUnlike(t *testing.T) {
	prefix := uniquePrefix("stwr_unlike")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)
	storyID := CreateTestStory(t, userID, "Unlike Test "+prefix, "A story to unlike", true, true)

	// First like the story
	db := database.DBConn
	db.Exec("INSERT INTO users_stories_likes (storyid, userid) VALUES (?, ?)", storyID, userID)

	// Verify the like exists
	var countBefore int64
	db.Raw("SELECT COUNT(*) FROM users_stories_likes WHERE storyid = ? AND userid = ?", storyID, userID).Scan(&countBefore)
	assert.Equal(t, int64(1), countBefore)

	// Unlike
	body := fmt.Sprintf(`{"id":%d}`, storyID)
	req := httptest.NewRequest("POST", "/api/story/unlike?jwt="+token, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json2.Unmarshal(rsp(resp), &result)
	assert.Equal(t, float64(0), result["ret"])

	// Verify like removed from DB
	var countAfter int64
	db.Raw("SELECT COUNT(*) FROM users_stories_likes WHERE storyid = ? AND userid = ?", storyID, userID).Scan(&countAfter)
	assert.Equal(t, int64(0), countAfter)
}

func TestPatchStory(t *testing.T) {
	prefix := uniquePrefix("stwr_patch")
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	storyID := CreateTestStory(t, ownerID, "Patch Test "+prefix, "A story to patch", false, false)

	// Update headline and story text
	body := fmt.Sprintf(`{"id":%d,"headline":"Updated Headline","story":"Updated story text"}`, storyID)
	req := httptest.NewRequest("PATCH", "/api/story?jwt="+modToken, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json2.Unmarshal(rsp(resp), &result)
	assert.Equal(t, float64(0), result["ret"])
	assert.Equal(t, "Success", result["status"])

	// Verify updates in DB
	db := database.DBConn
	var headline string
	var storyText string
	db.Raw("SELECT headline, story FROM users_stories WHERE id = ?", storyID).Row().Scan(&headline, &storyText)
	assert.Equal(t, "Updated Headline", headline)
	assert.Equal(t, "Updated story text", storyText)
}

func TestPatchStoryNotMod(t *testing.T) {
	prefix := uniquePrefix("stwr_patchnm")
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	otherID := CreateTestUser(t, prefix+"_other", utils.SYSTEMROLE_USER)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)
	// other user is NOT a mod and NOT in the same group
	_, otherToken := CreateTestSession(t, otherID)

	storyID := CreateTestStory(t, ownerID, "NoMod Test "+prefix, "Should not be editable", true, true)

	body := fmt.Sprintf(`{"id":%d,"headline":"Hacked"}`, storyID)
	req := httptest.NewRequest("PATCH", "/api/story?jwt="+otherToken, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req)
	assert.Equal(t, 403, resp.StatusCode)

	// Verify headline was NOT changed
	db := database.DBConn
	var headline string
	db.Raw("SELECT headline FROM users_stories WHERE id = ?", storyID).Scan(&headline)
	assert.Equal(t, "NoMod Test "+prefix, headline)
}

func TestPatchStoryMakesPublic(t *testing.T) {
	prefix := uniquePrefix("stwr_patchpub")
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	// Set a location on the owner so the newsfeed entry can be created with a position
	db := database.DBConn
	var locationID uint64
	db.Raw("SELECT id FROM locations LIMIT 1").Scan(&locationID)
	if locationID > 0 {
		db.Exec("UPDATE users SET lastlocation = ? WHERE id = ?", locationID, ownerID)
	}

	// Create story that is NOT reviewed and NOT public
	storyID := CreateTestStory(t, ownerID, "Going Public "+prefix, "A story becoming public", false, false)

	// Set both reviewed and public to true in one PATCH
	body := fmt.Sprintf(`{"id":%d,"reviewed":true,"public":true}`, storyID)
	req := httptest.NewRequest("PATCH", "/api/story?jwt="+modToken, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req)
	assert.Equal(t, 200, resp.StatusCode)

	// Verify a newsfeed entry of type 'Story' was created for this story
	var nfCount int64
	db.Raw("SELECT COUNT(*) FROM newsfeed WHERE type = 'Story' AND storyid = ? AND userid = ?", storyID, ownerID).Scan(&nfCount)
	assert.Equal(t, int64(1), nfCount, "Expected a newsfeed entry to be created when story becomes reviewed+public")

	// It is kept at the member's shown point, like anything else in ChitChat.
	var home, at struct{ Lat, Lng float64 }
	db.Raw("SELECT l.lat, l.lng FROM users u JOIN locations l ON l.id = u.lastlocation WHERE u.id = ?", ownerID).Scan(&home)
	db.Raw("SELECT ST_Y(position) AS lat, ST_X(position) AS lng FROM newsfeed WHERE type = 'Story' AND storyid = ?", storyID).Scan(&at)
	wantLat, wantLng := utils.ShownPoint(ownerID, home.Lat, home.Lng)
	assert.InDelta(t, wantLat, at.Lat, 1e-6)
	assert.InDelta(t, wantLng, at.Lng, 1e-6)
}

func TestPatchStoryMakesPublicNotFromNewsfeed(t *testing.T) {
	prefix := uniquePrefix("stwr_patchnf")
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	// Create story that came from newsfeed (fromnewsfeed = 1)
	db := database.DBConn
	db.Exec("INSERT INTO users_stories (userid, headline, story, reviewed, public, date, fromnewsfeed) "+
		"VALUES (?, ?, ?, 0, 0, NOW(), 1)",
		ownerID, "From NF "+prefix, "Originally from newsfeed")

	var storyID uint64
	db.Raw("SELECT id FROM users_stories WHERE userid = ? AND headline = ? ORDER BY id DESC LIMIT 1",
		ownerID, "From NF "+prefix).Scan(&storyID)
	assert.NotZero(t, storyID)

	// Set reviewed and public to true
	body := fmt.Sprintf(`{"id":%d,"reviewed":true,"public":true}`, storyID)
	req := httptest.NewRequest("PATCH", "/api/story?jwt="+modToken, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req)
	assert.Equal(t, 200, resp.StatusCode)

	// Verify NO newsfeed entry was created (since fromnewsfeed is set)
	var nfCount int64
	db.Raw("SELECT COUNT(*) FROM newsfeed WHERE type = 'Story' AND storyid = ? AND userid = ?", storyID, ownerID).Scan(&nfCount)
	assert.Equal(t, int64(0), nfCount, "Should NOT create newsfeed entry for story that came from newsfeed")
}

func TestDeleteStory(t *testing.T) {
	prefix := uniquePrefix("stwr_del")
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	storyID := CreateTestStory(t, ownerID, "Delete Test "+prefix, "A story to delete", true, true)

	resp, _ := getApp().Test(httptest.NewRequest("DELETE", fmt.Sprintf("/api/story/%d?jwt=%s", storyID, modToken), nil))
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json2.Unmarshal(rsp(resp), &result)
	assert.Equal(t, float64(0), result["ret"])
	assert.Equal(t, "Success", result["status"])

	// Verify deleted from DB
	db := database.DBConn
	var count int64
	db.Raw("SELECT COUNT(*) FROM users_stories WHERE id = ?", storyID).Scan(&count)
	assert.Equal(t, int64(0), count)
}

func TestDeleteStoryNotMod(t *testing.T) {
	prefix := uniquePrefix("stwr_delnm")
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	otherID := CreateTestUser(t, prefix+"_other", utils.SYSTEMROLE_USER)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)
	// other user is NOT a mod and NOT in the same group
	_, otherToken := CreateTestSession(t, otherID)

	storyID := CreateTestStory(t, ownerID, "NodeleteMod Test "+prefix, "Should not be deletable", true, true)

	resp, _ := getApp().Test(httptest.NewRequest("DELETE", fmt.Sprintf("/api/story/%d?jwt=%s", storyID, otherToken), nil))
	assert.Equal(t, 403, resp.StatusCode)

	// Verify NOT deleted
	db := database.DBConn
	var count int64
	db.Raw("SELECT COUNT(*) FROM users_stories WHERE id = ?", storyID).Scan(&count)
	assert.Equal(t, int64(1), count)
}

func TestDeleteStoryUnauthorized(t *testing.T) {
	prefix := uniquePrefix("stwr_delua")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	storyID := CreateTestStory(t, userID, "Unauth Del "+prefix, "Should not be deletable", true, true)

	resp, _ := getApp().Test(httptest.NewRequest("DELETE", fmt.Sprintf("/api/story/%d", storyID), nil))
	assert.Equal(t, 401, resp.StatusCode)
}

func TestPostStoryLikeNotLoggedIn(t *testing.T) {
	body := `{"id":1,"action":"Like"}`
	req := httptest.NewRequest("POST", "/api/story/like", bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req)
	assert.Equal(t, 401, resp.StatusCode)
}

func TestPatchStoryUnauthorized(t *testing.T) {
	body := `{"id":1,"headline":"Hacked"}`
	req := httptest.NewRequest("PATCH", "/api/story", bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req)
	assert.Equal(t, 401, resp.StatusCode)
}

func TestStoryReviewListIgnoresPublicFlag(t *testing.T) {
	// the review listing should return unreviewed stories regardless
	// of the public flag. The count query (session work) should also match.
	prefix := uniquePrefix("StoryRevPub")
	db := database.DBConn
	groupID := CreateTestGroup(t, prefix)

	memberID := CreateTestUser(t, prefix+"_member", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, memberID, groupID, utils.ROLE_MEMBER)

	// Create an unreviewed story with public=true (the common case).
	storyID := CreateTestStory(t, memberID, prefix+"_headline", "My story", false, true)

	// Create a mod who can see stories for this group.
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	// The review listing (reviewed=0) should include this story regardless of public flag.
	req := httptest.NewRequest("GET", fmt.Sprintf("/api/story?reviewed=0&dontzapfalsey=true&jwt=%s", modToken), nil)
	resp, _ := getApp().Test(req)
	assert.Equal(t, 200, resp.StatusCode)

	var ids []uint64
	json2.Unmarshal(rsp(resp), &ids)

	found := false
	for _, id := range ids {
		if id == storyID {
			found = true
		}
	}
	assert.True(t, found, "Review listing should include unreviewed public story")

	// Cleanup.
	db.Exec("DELETE FROM users_stories WHERE id = ?", storyID)
}

// TestReviewStory_ExcludesRippleOnlyMembership is the moderator-facing half of
// TestGroupStory_ExcludesRippleOnlyMembership. The review listing picks stories by the author's
// membership of a group the viewer moderates, so without the same rippled = 0 condition a story
// by somebody whose only tie to that group is a post that rippled there lands in its review
// queue. The public feed and the review queue have to agree about what a membership means.
func TestReviewStory_ExcludesRippleOnlyMembership(t *testing.T) {
	prefix := uniquePrefix("story_rev_rippled")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, token := CreateTestSession(t, modID)

	authorID := CreateTestUser(t, prefix+"_author", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, authorID, groupID, utils.ROLE_MEMBER)
	// The author's only tie to this group is a post of theirs that rippled in.
	db.Exec("UPDATE memberships SET rippled = 1 WHERE userid = ? AND groupid = ?", authorID, groupID)

	storyID := CreateTestStory(t, authorID, "Rippled Review "+prefix, "story text", false, true)

	resp, _ := getApp().Test(httptest.NewRequest("GET", "/api/story?reviewed=0&limit=1000&jwt="+token, nil))
	assert.Equal(t, 200, resp.StatusCode)

	var ids []uint64
	json2.Unmarshal(rsp(resp), &ids)
	assert.NotContains(t, ids, storyID,
		"a ripple-only membership must not put a story in that group's review queue")
}

func TestReviewStory_ExcludesTrashNothingImplicitMembership(t *testing.T) {
	prefix := uniquePrefix("story_rev_tnimplicit")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, token := CreateTestSession(t, modID)

	authorID := CreateTestUser(t, prefix+"_author", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, authorID, groupID, utils.ROLE_MEMBER)
	// TrashNothing placed the author's post on this group; they did not choose it.
	db.Exec("UPDATE memberships SET rippled = 0, implicit = 1, added_origin = 'tn_unaddressed' WHERE userid = ? AND groupid = ?",
		authorID, groupID)

	storyID := CreateTestStory(t, authorID, "TN Implicit Review "+prefix, "story text", false, true)

	resp, _ := getApp().Test(httptest.NewRequest("GET", "/api/story?reviewed=0&limit=1000&jwt="+token, nil))
	assert.Equal(t, 200, resp.StatusCode)

	var ids []uint64
	json2.Unmarshal(rsp(resp), &ids)
	assert.NotContains(t, ids, storyID,
		"an implicit membership must not put a story in that group's review queue")
}

func TestPatchStoryAuthorCannotApprove(t *testing.T) {
	prefix := uniquePrefix("stwr_patchself")
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)
	_, ownerToken := CreateTestSession(t, ownerID)

	storyID := CreateTestStory(t, ownerID, "Self Approve "+prefix, "My story", false, true)

	for _, body := range []string{
		fmt.Sprintf(`{"id":%d,"reviewed":1,"public":1}`, storyID),
		fmt.Sprintf(`{"id":%d,"newsletterreviewed":1,"newsletter":1}`, storyID),
		fmt.Sprintf(`{"id":%d,"headline":"Changed"}`, storyID),
		fmt.Sprintf(`{"id":%d,"story":"Changed"}`, storyID),
	} {
		req := httptest.NewRequest("PATCH", "/api/story?jwt="+ownerToken, bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		resp, _ := getApp().Test(req)
		assert.Equal(t, 403, resp.StatusCode, body)
	}

	db := database.DBConn
	var reviewed, newsletter int
	var headline, storyText string
	db.Raw("SELECT reviewed, newsletter, headline, story FROM users_stories WHERE id = ?", storyID).
		Row().Scan(&reviewed, &newsletter, &headline, &storyText)
	assert.Equal(t, 0, reviewed)
	assert.Equal(t, 0, newsletter)
	assert.Equal(t, "Self Approve "+prefix, headline)
	assert.Equal(t, "My story", storyText)
}

func TestPatchStoryAuthorCanWithdraw(t *testing.T) {
	prefix := uniquePrefix("stwr_patchwd")
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)
	_, ownerToken := CreateTestSession(t, ownerID)

	storyID := CreateTestStory(t, ownerID, "Withdraw "+prefix, "My story", true, true)

	body := fmt.Sprintf(`{"id":%d,"public":0}`, storyID)
	req := httptest.NewRequest("PATCH", "/api/story?jwt="+ownerToken, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req)
	assert.Equal(t, 200, resp.StatusCode)

	var public int
	database.DBConn.Raw("SELECT public FROM users_stories WHERE id = ?", storyID).Scan(&public)
	assert.Equal(t, 0, public)
}

func createUnreviewedStory(t *testing.T, userID uint64) uint64 {
	db := database.DBConn
	db.Exec("INSERT INTO users_stories (userid, date, public, headline, story, reviewed) "+
		"VALUES (?, NOW(), 1, 'Waiting Headline', 'Waiting text', 0)", userID)
	var storyID uint64
	db.Raw("SELECT id FROM users_stories WHERE userid = ? ORDER BY id DESC LIMIT 1", userID).Scan(&storyID)
	if storyID == 0 {
		t.Fatalf("ERROR: unreviewed story not created")
	}
	return storyID
}

type multiStory struct {
	ID             uint64 `json:"id"`
	Userid         uint64 `json:"userid"`
	Headline       string `json:"headline"`
	Publiclocation *struct {
		Location  string `json:"location"`
		Groupname string `json:"groupname"`
		Groupid   uint64 `json:"groupid"`
		Display   string `json:"display"`
	} `json:"publiclocation"`
}

func getStories(t *testing.T, ids []uint64, token string) (int, []multiStory) {
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = fmt.Sprint(id)
	}
	url := "/api/story/" + strings.Join(parts, ",")
	if token != "" {
		url += "?jwt=" + token
	}
	resp, _ := getApp().Test(httptest.NewRequest("GET", url, nil))
	var stories []multiStory
	if resp.StatusCode == 200 {
		body := rsp(resp)
		if err := json2.Unmarshal(body, &stories); err != nil {
			t.Fatalf("expected an array, got %s", string(body))
		}
	}
	return resp.StatusCode, stories
}

func TestStoryMultipleOrderKept(t *testing.T) {
	prefix := uniquePrefix("storymord")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	a := createTestStory(t, userID)
	b := createTestStory(t, userID)
	c := createTestStory(t, userID)

	status, stories := getStories(t, []uint64{b, c, a}, "")
	assert.Equal(t, 200, status)
	assert.Equal(t, 3, len(stories))
	if len(stories) == 3 {
		assert.Equal(t, b, stories[0].ID)
		assert.Equal(t, c, stories[1].ID)
		assert.Equal(t, a, stories[2].ID)
	}
}

func TestStoryMultipleDropsHidden(t *testing.T) {
	prefix := uniquePrefix("storymhid")
	groupID := CreateTestGroup(t, prefix)
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)

	a := createTestStory(t, userID)
	hidden := createUnreviewedStory(t, userID)
	b := createTestStory(t, userID)
	ids := []uint64{a, hidden, b}

	status, stories := getStories(t, ids, "")
	assert.Equal(t, 200, status)
	assert.Equal(t, 2, len(stories))
	for _, s := range stories {
		assert.NotEqual(t, hidden, s.ID)
	}

	_, modToken := CreateTestSession(t, modID)
	status, stories = getStories(t, ids, modToken)
	assert.Equal(t, 200, status)
	assert.Equal(t, 3, len(stories))

	_, authorToken := CreateTestSession(t, userID)
	status, stories = getStories(t, ids, authorToken)
	assert.Equal(t, 200, status)
	assert.Equal(t, 3, len(stories))
}

func TestStoryMultipleMissingDropped(t *testing.T) {
	prefix := uniquePrefix("storymmis")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	a := createTestStory(t, userID)
	b := createTestStory(t, userID)

	status, stories := getStories(t, []uint64{a, 999999999, b}, "")
	assert.Equal(t, 200, status)
	assert.Equal(t, 2, len(stories))
}

func TestStoryMultipleCap(t *testing.T) {
	ids := make([]uint64, 21)
	for i := range ids {
		ids[i] = uint64(999999000 + i)
	}
	status, _ := getStories(t, ids, "")
	assert.Equal(t, 400, status)

	resp, _ := getApp().Test(httptest.NewRequest("GET", "/api/story/abc,def", nil))
	assert.Equal(t, 400, resp.StatusCode)

	// Exactly 20 is allowed.
	status, stories := getStories(t, ids[:20], "")
	assert.Equal(t, 200, status)
	assert.Equal(t, 0, len(stories))
}

func TestStoryMultiplePublicLocation(t *testing.T) {
	prefix := uniquePrefix("storymloc")
	groupID := CreateTestGroup(t, prefix)
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)
	a := createTestStory(t, userID)
	b := createTestStory(t, userID)

	resp, _ := getApp().Test(httptest.NewRequest("GET", "/api/user/"+fmt.Sprint(userID)+"/publiclocation", nil))
	assert.Equal(t, 200, resp.StatusCode)
	var single struct {
		Display string `json:"display"`
	}
	json2.Unmarshal(rsp(resp), &single)

	status, stories := getStories(t, []uint64{a, b}, "")
	assert.Equal(t, 200, status)
	assert.Equal(t, 2, len(stories))
	for _, s := range stories {
		if assert.NotNil(t, s.Publiclocation) {
			assert.Equal(t, single.Display, s.Publiclocation.Display)
		}
	}
}

func TestStorySingleUnchanged(t *testing.T) {
	prefix := uniquePrefix("storysing")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	a := createTestStory(t, userID)
	hidden := createUnreviewedStory(t, userID)

	resp, _ := getApp().Test(httptest.NewRequest("GET", "/api/story/"+fmt.Sprint(a), nil))
	assert.Equal(t, 200, resp.StatusCode)
	var obj map[string]interface{}
	assert.NoError(t, json2.Unmarshal(rsp(resp), &obj))
	assert.Equal(t, float64(a), obj["id"])
	_, has := obj["publiclocation"]
	assert.False(t, has)

	resp, _ = getApp().Test(httptest.NewRequest("GET", "/api/story/"+fmt.Sprint(hidden), nil))
	assert.Equal(t, 404, resp.StatusCode)
}

func TestStoryMultipleRepeatedIDOnce(t *testing.T) {
	prefix := uniquePrefix("storymrep")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	a := createTestStory(t, userID)
	b := createTestStory(t, userID)
	c := createTestStory(t, userID)

	status, stories := getStories(t, []uint64{a, b, a, c, b}, "")
	assert.Equal(t, 200, status)
	assert.Equal(t, 3, len(stories))
	if len(stories) == 3 {
		assert.Equal(t, a, stories[0].ID)
		assert.Equal(t, b, stories[1].ID)
		assert.Equal(t, c, stories[2].ID)
	}
}

func TestStorySingleMalformedIDNotFound(t *testing.T) {
	prefix := uniquePrefix("storymalf")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	a := createTestStory(t, userID)

	resp, _ := getApp().Test(httptest.NewRequest("GET", "/api/story/"+fmt.Sprint(a)+"abc", nil))
	assert.Equal(t, 404, resp.StatusCode)
}
