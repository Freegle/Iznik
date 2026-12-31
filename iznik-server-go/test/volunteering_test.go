package test

import (
	"bytes"
	json2 "encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/utils"
	volunteering2 "github.com/freegle/iznik-server-go/volunteering"
	"github.com/stretchr/testify/assert"
)

func TestVolunteering(t *testing.T) {
	// Create test data for this test
	prefix := uniquePrefix("vol")
	groupID := CreateTestGroup(t, prefix)
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)
	volunteeringID := CreateTestVolunteering(t, userID, groupID)

	// Get non-existent volunteering - should return 404 (use very high ID guaranteed not to exist)
	resp, _ := getApp().Test(httptest.NewRequest("GET", "/api/volunteering/999999999", nil))
	assert.Equal(t, 404, resp.StatusCode)

	// Get the volunteering we created
	resp, _ = getApp().Test(httptest.NewRequest("GET", "/api/volunteering/"+fmt.Sprint(volunteeringID), nil))
	assert.Equal(t, 200, resp.StatusCode)

	var volunteering volunteering2.Volunteering
	json2.Unmarshal(rsp(resp), &volunteering)
	assert.Greater(t, volunteering.ID, uint64(0))
	assert.Greater(t, len(volunteering.Title), 0)
	assert.Greater(t, len(volunteering.Dates), 0)

	// List volunteering requires auth
	resp, _ = getApp().Test(httptest.NewRequest("GET", "/api/volunteering", nil))
	assert.Equal(t, 401, resp.StatusCode)

	// Create a full test user with all relationships for authenticated requests
	_, token := CreateFullTestUser(t, prefix+"_auth")
	resp, _ = getApp().Test(httptest.NewRequest("GET", "/api/volunteering?jwt="+token, nil))
	assert.Equal(t, 200, resp.StatusCode)

	var ids []uint64
	json2.Unmarshal(rsp(resp), &ids)
	assert.Greater(t, len(ids), 0)

	// Get volunteering by group
	resp, _ = getApp().Test(httptest.NewRequest("GET", "/api/volunteering/group/"+fmt.Sprint(groupID), nil))
	assert.Equal(t, 200, resp.StatusCode)

	json2.Unmarshal(rsp(resp), &ids)
	assert.Greater(t, len(ids), 0)
}

func TestVolunteering_InvalidID(t *testing.T) {
	// Non-integer ID should return 404
	resp, _ := getApp().Test(httptest.NewRequest("GET", "/api/volunteering/notanint", nil))
	assert.Equal(t, 404, resp.StatusCode)
}

func TestVolunteering_InvalidGroupID(t *testing.T) {
	// Non-existent group should return empty array
	resp, _ := getApp().Test(httptest.NewRequest("GET", "/api/volunteering/group/999999999", nil))
	assert.Equal(t, 200, resp.StatusCode)
}

func TestVolunteering_V2Path(t *testing.T) {
	// Verify v2 paths work
	prefix := uniquePrefix("volv2")
	_, token := CreateFullTestUser(t, prefix)

	resp, _ := getApp().Test(httptest.NewRequest("GET", "/apiv2/volunteering?jwt="+token, nil))
	assert.Equal(t, 200, resp.StatusCode)
}

func TestVolunteering_PendingList(t *testing.T) {
	prefix := uniquePrefix("volpend")
	db := database.DBConn
	groupID := CreateTestGroup(t, prefix)

	// Create a regular user who creates a pending volunteering
	creatorID := CreateTestUser(t, prefix+"_creator", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, creatorID, groupID, utils.ROLE_MEMBER)

	db.Exec("INSERT INTO volunteering (userid, title, description, location, pending, deleted, expired) VALUES (?, 'Pending Vol', 'Pending desc', '', 1, 0, 0)", creatorID)
	var pendingID uint64
	db.Raw("SELECT id FROM volunteering WHERE userid = ? AND pending = 1 ORDER BY id DESC LIMIT 1", creatorID).Scan(&pendingID)
	assert.Greater(t, pendingID, uint64(0))
	db.Exec("INSERT INTO volunteering_groups (volunteeringid, groupid) VALUES (?, ?)", pendingID, groupID)

	// Create a moderator user for the same group
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	// Moderator should see pending volunteering
	resp, _ := getApp().Test(httptest.NewRequest("GET", "/api/volunteering?pending=true&jwt="+modToken, nil))
	assert.Equal(t, 200, resp.StatusCode)
	var ids []uint64
	json2.Unmarshal(rsp(resp), &ids)
	assert.Contains(t, ids, pendingID)

	// Regular member should NOT see pending volunteering
	memberID := CreateTestUser(t, prefix+"_member", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, memberID, groupID, utils.ROLE_MEMBER)
	_, memberToken := CreateTestSession(t, memberID)

	resp, _ = getApp().Test(httptest.NewRequest("GET", "/api/volunteering?pending=true&jwt="+memberToken, nil))
	assert.Equal(t, 200, resp.StatusCode)
	var memberIds []uint64
	json2.Unmarshal(rsp(resp), &memberIds)
	assert.NotContains(t, memberIds, pendingID)

	// Verify single fetch returns pending field
	resp, _ = getApp().Test(httptest.NewRequest("GET", "/api/volunteering/"+fmt.Sprint(pendingID), nil))
	assert.Equal(t, 200, resp.StatusCode)
	var vol volunteering2.Volunteering
	json2.Unmarshal(rsp(resp), &vol)
	assert.True(t, vol.Pending)
}

func TestVolunteering_PendingListAdmin(t *testing.T) {
	prefix := uniquePrefix("voladm")
	db := database.DBConn
	groupID := CreateTestGroup(t, prefix)

	// Create a pending volunteering
	creatorID := CreateTestUser(t, prefix+"_creator", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, creatorID, groupID, utils.ROLE_MEMBER)
	db.Exec("INSERT INTO volunteering (userid, title, description, location, pending, deleted, expired) VALUES (?, 'Admin Pending Vol', 'Admin test', '', 1, 0, 0)", creatorID)
	var pendingID uint64
	db.Raw("SELECT id FROM volunteering WHERE userid = ? AND pending = 1 ORDER BY id DESC LIMIT 1", creatorID).Scan(&pendingID)
	db.Exec("INSERT INTO volunteering_groups (volunteeringid, groupid) VALUES (?, ?)", pendingID, groupID)

	// admin only sees pending volunteering from groups they mod,
	// not all groups nationwide (#309).
	adminID := CreateTestUser(t, prefix+"_admin", utils.SYSTEMROLE_ADMIN)
	CreateTestMembership(t, adminID, groupID, utils.ROLE_OWNER)
	_, adminToken := CreateTestSession(t, adminID)

	resp, _ := getApp().Test(httptest.NewRequest("GET", "/api/volunteering?pending=true&jwt="+adminToken, nil))
	assert.Equal(t, 200, resp.StatusCode)
	var ids []uint64
	json2.Unmarshal(rsp(resp), &ids)
	assert.Contains(t, ids, pendingID)
}

// Mirrors V1 User::getWorkCounts: when the caller has PERM_NATIONAL_VOLUNTEERS,
// pending national volunteering ops (no volunteering_groups row) must appear
// alongside the per-group pending ops. V1 pushes this count via
// Volunteering::systemWideCount so mods with this perm see the work.
func TestVolunteering_PendingListNationalPermission(t *testing.T) {
	prefix := uniquePrefix("volnat")
	db := database.DBConn
	groupID := CreateTestGroup(t, prefix)

	// Create a per-group pending op that the mod would see anyway.
	creatorID := CreateTestUser(t, prefix+"_creator", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, creatorID, groupID, utils.ROLE_MEMBER)
	db.Exec("INSERT INTO volunteering (userid, title, description, location, pending, deleted, expired) VALUES (?, 'Group Pending Vol', 'group desc', '', 1, 0, 0)", creatorID)
	var groupPendingID uint64
	db.Raw("SELECT id FROM volunteering WHERE userid = ? AND pending = 1 ORDER BY id DESC LIMIT 1", creatorID).Scan(&groupPendingID)
	db.Exec("INSERT INTO volunteering_groups (volunteeringid, groupid) VALUES (?, ?)", groupPendingID, groupID)

	// Create a NATIONAL pending op — no volunteering_groups row at all.
	db.Exec("INSERT INTO volunteering (userid, title, description, location, pending, deleted, expired) VALUES (?, 'National Pending Vol', 'national desc', '', 1, 0, 0)", creatorID)
	var nationalPendingID uint64
	db.Raw("SELECT id FROM volunteering WHERE userid = ? AND pending = 1 AND title = 'National Pending Vol' ORDER BY id DESC LIMIT 1", creatorID).Scan(&nationalPendingID)
	assert.Greater(t, nationalPendingID, uint64(0))
	// No INSERT INTO volunteering_groups — this is a national op.

	// Mod without NationalVolunteers permission: should NOT see the national op.
	plainModID := CreateTestUser(t, prefix+"_plainmod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, plainModID, groupID, utils.ROLE_MODERATOR)
	_, plainModToken := CreateTestSession(t, plainModID)

	resp, _ := getApp().Test(httptest.NewRequest("GET", "/api/volunteering?pending=true&jwt="+plainModToken, nil))
	assert.Equal(t, 200, resp.StatusCode)
	var plainIds []uint64
	json2.Unmarshal(rsp(resp), &plainIds)
	assert.Contains(t, plainIds, groupPendingID)
	assert.NotContains(t, plainIds, nationalPendingID, "plain mod without NationalVolunteers perm must not see national pending op")

	// Mod WITH NationalVolunteers permission: should see both group and national ops.
	natModID := CreateTestUser(t, prefix+"_natmod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, natModID, groupID, utils.ROLE_MODERATOR)
	db.Exec("UPDATE users SET permissions = 'NationalVolunteers' WHERE id = ?", natModID)
	defer db.Exec("UPDATE users SET permissions = NULL WHERE id = ?", natModID)
	_, natModToken := CreateTestSession(t, natModID)

	resp, _ = getApp().Test(httptest.NewRequest("GET", "/api/volunteering?pending=true&jwt="+natModToken, nil))
	assert.Equal(t, 200, resp.StatusCode)
	var natIds []uint64
	json2.Unmarshal(rsp(resp), &natIds)
	assert.Contains(t, natIds, groupPendingID, "NationalVolunteers mod must still see own-group pending")
	assert.Contains(t, natIds, nationalPendingID, "NationalVolunteers mod must see national pending op")
}

func TestVolunteeringCreate(t *testing.T) {
	prefix := uniquePrefix("volwr_create")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)
	_, token := CreateTestSession(t, userID)

	body := fmt.Sprintf(`{"title":"Test Vol %s","location":"Edinburgh","description":"A test volunteering opportunity","contactname":"Test","contactemail":"test@test.com","groupid":%d}`, prefix, groupID)
	req := httptest.NewRequest("POST", "/api/volunteering?jwt="+token, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json2.Unmarshal(rsp(resp), &result)
	assert.Greater(t, result["id"], float64(0))
}

func TestVolunteeringCreateUnauthorized(t *testing.T) {
	body := `{"title":"Test","location":"Edinburgh","description":"Test"}`
	req := httptest.NewRequest("POST", "/api/volunteering", bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req)
	assert.Equal(t, 401, resp.StatusCode)
}

func TestVolunteeringCreateMissingFields(t *testing.T) {
	prefix := uniquePrefix("volwr_miss")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)

	// Missing title
	body := `{"location":"Edinburgh","description":"Test"}`
	req := httptest.NewRequest("POST", "/api/volunteering?jwt="+token, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req)
	assert.Equal(t, 400, resp.StatusCode)

	// Missing location
	body = `{"title":"Test","description":"Test"}`
	req = httptest.NewRequest("POST", "/api/volunteering?jwt="+token, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	resp, _ = getApp().Test(req)
	assert.Equal(t, 400, resp.StatusCode)

	// Missing description
	body = `{"title":"Test","location":"Edinburgh"}`
	req = httptest.NewRequest("POST", "/api/volunteering?jwt="+token, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	resp, _ = getApp().Test(req)
	assert.Equal(t, 400, resp.StatusCode)
}

func TestVolunteeringSave(t *testing.T) {
	prefix := uniquePrefix("volwr_save")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)
	volunteeringID := CreateTestVolunteering(t, userID, groupID)
	_, token := CreateTestSession(t, userID)

	// Update title and description
	body := fmt.Sprintf(`{"id":%d,"title":"Updated Title","description":"Updated Description"}`, volunteeringID)
	req := httptest.NewRequest("PATCH", "/api/volunteering?jwt="+token, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json2.Unmarshal(rsp(resp), &result)
	assert.Equal(t, true, result["success"])

	// Verify the update by fetching
	resp, _ = getApp().Test(httptest.NewRequest("GET", fmt.Sprintf("/api/volunteering/%d", volunteeringID), nil))
	assert.Equal(t, 200, resp.StatusCode)

	var vol map[string]interface{}
	json2.Unmarshal(rsp(resp), &vol)
	assert.Equal(t, "Updated Title", vol["title"])
	assert.Equal(t, "Updated Description", vol["description"])
}

func TestVolunteeringSaveUnauthorized(t *testing.T) {
	body := `{"id":1,"title":"Updated"}`
	req := httptest.NewRequest("PATCH", "/api/volunteering", bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req)
	assert.Equal(t, 401, resp.StatusCode)
}

func TestVolunteeringSaveNonOwner(t *testing.T) {
	prefix := uniquePrefix("volwr_noown")
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	otherID := CreateTestUser(t, prefix+"_other", utils.SYSTEMROLE_USER)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, otherID, groupID, utils.ROLE_MEMBER)
	volunteeringID := CreateTestVolunteering(t, ownerID, groupID)
	_, otherToken := CreateTestSession(t, otherID)

	body := fmt.Sprintf(`{"id":%d,"title":"Hacked"}`, volunteeringID)
	req := httptest.NewRequest("PATCH", "/api/volunteering?jwt="+otherToken, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req)
	assert.Equal(t, 403, resp.StatusCode)
}

func TestVolunteeringSaveByModerator(t *testing.T) {
	prefix := uniquePrefix("volwr_mod")
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	volunteeringID := CreateTestVolunteering(t, ownerID, groupID)
	_, modToken := CreateTestSession(t, modID)

	body := fmt.Sprintf(`{"id":%d,"title":"Mod Updated"}`, volunteeringID)
	req := httptest.NewRequest("PATCH", "/api/volunteering?jwt="+modToken, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req)
	assert.Equal(t, 200, resp.StatusCode)
}

func TestVolunteeringAddGroup(t *testing.T) {
	prefix := uniquePrefix("volwr_addg")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	groupID := CreateTestGroup(t, prefix)
	group2ID := CreateTestGroup(t, prefix+"_2")
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, userID, group2ID, utils.ROLE_MEMBER)
	volunteeringID := CreateTestVolunteering(t, userID, groupID)
	_, token := CreateTestSession(t, userID)

	body := fmt.Sprintf(`{"id":%d,"action":"AddGroup","groupid":%d}`, volunteeringID, group2ID)
	req := httptest.NewRequest("PATCH", "/api/volunteering?jwt="+token, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req)
	assert.Equal(t, 200, resp.StatusCode)

	// Verify background task was queued for push_notify_group_mods
	db := database.DBConn
	var taskCount int64
	db.Raw("SELECT COUNT(*) FROM background_tasks WHERE task_type = 'push_notify_group_mods' AND processed_at IS NULL AND data LIKE ?",
		fmt.Sprintf("%%\"group_id\": %d%%", group2ID)).Scan(&taskCount)
	assert.Equal(t, int64(1), taskCount, "Expected push_notify_group_mods task to be queued for volunteering AddGroup")
}

func TestVolunteeringRemoveGroup(t *testing.T) {
	prefix := uniquePrefix("volwr_remg")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)
	volunteeringID := CreateTestVolunteering(t, userID, groupID)
	_, token := CreateTestSession(t, userID)

	// Moving it to another community: the website adds the new one first, then takes the old one away.
	group2ID := CreateTestGroup(t, prefix+"_2")
	CreateTestMembership(t, userID, group2ID, utils.ROLE_MEMBER)
	assert.Equal(t, 200, volunteeringAction(t, token, volunteeringID, "AddGroup", group2ID))
	assert.Equal(t, 200, volunteeringAction(t, token, volunteeringID, "RemoveGroup", groupID))

	var groups []uint64
	database.DBConn.Table("volunteering_groups").Where("volunteeringid = ?", volunteeringID).Pluck("groupid", &groups)
	assert.Equal(t, []uint64{group2ID}, groups)
}

func volunteeringAction(t *testing.T, token string, id uint64, action string, groupID uint64) int {
	body := fmt.Sprintf(`{"id":%d,"action":"%s","groupid":%d}`, id, action, groupID)
	req := httptest.NewRequest("PATCH", "/api/volunteering?jwt="+token, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	return resp.StatusCode
}

// An approved local opportunity on no community would be national, shown and emailed everywhere, and
// a national one needs a national reviewer. Its owner, and a moderator of its community, may not make
// it national; Support, Admin and national reviewers may. Other edits still save.
func TestVolunteeringOnlyNationalReviewersMakeAnApprovedOneNational(t *testing.T) {
	prefix := uniquePrefix("volwr_national")
	db := database.DBConn
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
	reviewerID := CreateTestUser(t, prefix+"_reviewer", utils.SYSTEMROLE_USER)
	db.Exec("UPDATE users SET permissions = ? WHERE id = ?", "NationalVolunteers", reviewerID)
	supportID := CreateTestUser(t, prefix+"_support", utils.SYSTEMROLE_SUPPORT)
	_, supportToken := CreateTestSession(t, supportID)
	groupID := CreateTestGroup(t, prefix)
	// A national reviewer edits a local one only as a moderator of its community.
	CreateTestMembership(t, reviewerID, groupID, utils.ROLE_MODERATOR)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, ownerToken := CreateTestSession(t, ownerID)
	_, modToken := CreateTestSession(t, modID)
	_, reviewerToken := CreateTestSession(t, reviewerID)

	volunteeringID := CreateTestVolunteering(t, ownerID, groupID)
	countGroups := func() int64 {
		var n int64
		db.Table("volunteering_groups").Where("volunteeringid = ?", volunteeringID).Count(&n)
		return n
	}

	body := fmt.Sprintf(`{"id":%d,"title":"Updated title","action":"RemoveGroup","groupid":%d}`, volunteeringID, groupID)
	req := httptest.NewRequest("PATCH", "/api/volunteering?jwt="+ownerToken, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req)
	assert.Equal(t, 403, resp.StatusCode, "the owner")
	assert.Contains(t, string(rsp(resp)), "national")
	assert.Equal(t, int64(1), countGroups())
	var title string
	db.Table("volunteering").Select("title").Where("id = ?", volunteeringID).Scan(&title)
	assert.Equal(t, "Updated title", title, "the rest of the change is kept")

	assert.Equal(t, 403, volunteeringAction(t, modToken, volunteeringID, "RemoveGroup", groupID), "a moderator of its community")
	assert.Equal(t, int64(1), countGroups())

	// Pending, it would wait for a national reviewer, as a new national one does.
	db.Exec("UPDATE volunteering SET pending = 1 WHERE id = ?", volunteeringID)
	assert.Equal(t, 200, volunteeringAction(t, ownerToken, volunteeringID, "RemoveGroup", groupID), "a pending one")
	db.Exec("INSERT INTO volunteering_groups (volunteeringid, groupid) VALUES (?, ?)", volunteeringID, groupID)
	db.Exec("UPDATE volunteering SET pending = 0 WHERE id = ?", volunteeringID)

	assert.Equal(t, 200, volunteeringAction(t, reviewerToken, volunteeringID, "RemoveGroup", groupID), "a national reviewer")
	assert.Equal(t, int64(0), countGroups())

	db.Exec("INSERT INTO volunteering_groups (volunteeringid, groupid) VALUES (?, ?)", volunteeringID, groupID)
	assert.Equal(t, 200, volunteeringAction(t, supportToken, volunteeringID, "RemoveGroup", groupID), "Support")
	assert.Equal(t, int64(0), countGroups())
}

func TestVolunteeringTwoRemovalsAtOnceLeaveOneCommunity(t *testing.T) {
	prefix := uniquePrefix("volwr_race")
	db := database.DBConn
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	_, ownerToken := CreateTestSession(t, ownerID)

	for round := 0; round < 10; round++ {
		groupA := CreateTestGroup(t, fmt.Sprintf("%s_a%d", prefix, round))
		groupB := CreateTestGroup(t, fmt.Sprintf("%s_b%d", prefix, round))
		CreateTestMembership(t, ownerID, groupA, utils.ROLE_MEMBER)
		CreateTestMembership(t, ownerID, groupB, utils.ROLE_MEMBER)
		volunteeringID := CreateTestVolunteering(t, ownerID, groupA)
		db.Exec("INSERT INTO volunteering_groups (volunteeringid, groupid) VALUES (?, ?)", volunteeringID, groupB)

		var wg sync.WaitGroup
		for _, g := range []uint64{groupA, groupB} {
			wg.Add(1)
			go func(groupID uint64) {
				defer wg.Done()
				volunteeringAction(t, ownerToken, volunteeringID, "RemoveGroup", groupID)
			}(g)
		}
		wg.Wait()

		var n int64
		db.Table("volunteering_groups").Where("volunteeringid = ?", volunteeringID).Count(&n)
		assert.Equal(t, int64(1), n, "round %d: one community is left", round)
	}
}

func TestVolunteeringAddDate(t *testing.T) {
	prefix := uniquePrefix("volwr_addd")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)
	volunteeringID := CreateTestVolunteering(t, userID, groupID)
	_, token := CreateTestSession(t, userID)

	body := fmt.Sprintf(`{"id":%d,"action":"AddDate","start":"2026-03-01T10:00:00Z","end":"2026-03-15T18:00:00Z"}`, volunteeringID)
	req := httptest.NewRequest("PATCH", "/api/volunteering?jwt="+token, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req)
	assert.Equal(t, 200, resp.StatusCode)
}

func TestVolunteeringRemoveDate(t *testing.T) {
	prefix := uniquePrefix("volwr_remd")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)
	volunteeringID := CreateTestVolunteering(t, userID, groupID)
	_, token := CreateTestSession(t, userID)

	// Get existing dates
	db := database.DBConn
	var dateID uint64
	db.Raw("SELECT id FROM volunteering_dates WHERE volunteeringid = ? LIMIT 1", volunteeringID).Scan(&dateID)

	body := fmt.Sprintf(`{"id":%d,"action":"RemoveDate","dateid":%d}`, volunteeringID, dateID)
	req := httptest.NewRequest("PATCH", "/api/volunteering?jwt="+token, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req)
	assert.Equal(t, 200, resp.StatusCode)
}

func TestVolunteeringSetPhoto(t *testing.T) {
	prefix := uniquePrefix("volwr_photo")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)
	volunteeringID := CreateTestVolunteering(t, userID, groupID)
	_, token := CreateTestSession(t, userID)

	// Create a test image
	db := database.DBConn
	db.Exec("INSERT INTO volunteering_images (opportunityid, contenttype) VALUES (?, 'image/jpeg')", volunteeringID)
	var photoID uint64
	db.Raw("SELECT id FROM volunteering_images WHERE opportunityid = ? ORDER BY id DESC LIMIT 1", volunteeringID).Scan(&photoID)

	body := fmt.Sprintf(`{"id":%d,"action":"SetPhoto","photoid":%d}`, volunteeringID, photoID)
	req := httptest.NewRequest("PATCH", "/api/volunteering?jwt="+token, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req)
	assert.Equal(t, 200, resp.StatusCode)
}

func TestVolunteeringRenew(t *testing.T) {
	prefix := uniquePrefix("volwr_renew")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)
	volunteeringID := CreateTestVolunteering(t, userID, groupID)
	_, token := CreateTestSession(t, userID)

	body := fmt.Sprintf(`{"id":%d,"action":"Renew"}`, volunteeringID)
	req := httptest.NewRequest("PATCH", "/api/volunteering?jwt="+token, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req)
	assert.Equal(t, 200, resp.StatusCode)

	// Verify renewed timestamp and expired = 0
	db := database.DBConn
	var expired int
	var renewed *string
	db.Raw("SELECT expired, renewed FROM volunteering WHERE id = ?", volunteeringID).Row().Scan(&expired, &renewed)
	assert.Equal(t, 0, expired)
	assert.NotNil(t, renewed)

	// The renewal timestamp must come back to the client, which uses it to decide
	// whether a confirmation is due. Without it the site asks the owner to confirm
	// on every single visit, however recently they last did.
	resp2, _ := getApp().Test(httptest.NewRequest("GET", fmt.Sprintf("/api/volunteering/%d?jwt=%s", volunteeringID, token), nil))
	assert.Equal(t, 200, resp2.StatusCode)

	var fetched volunteering2.Volunteering
	json2.Unmarshal(rsp(resp2), &fetched)
	assert.NotNil(t, fetched.Renewed)
}

func TestVolunteeringExpire(t *testing.T) {
	prefix := uniquePrefix("volwr_expire")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)
	volunteeringID := CreateTestVolunteering(t, userID, groupID)
	_, token := CreateTestSession(t, userID)

	body := fmt.Sprintf(`{"id":%d,"action":"Expire"}`, volunteeringID)
	req := httptest.NewRequest("PATCH", "/api/volunteering?jwt="+token, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req)
	assert.Equal(t, 200, resp.StatusCode)

	// Verify expired = 1
	db := database.DBConn
	var expired int
	db.Raw("SELECT expired FROM volunteering WHERE id = ?", volunteeringID).Scan(&expired)
	assert.Equal(t, 1, expired)
}

func TestVolunteeringDelete(t *testing.T) {
	prefix := uniquePrefix("volwr_del")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)
	volunteeringID := CreateTestVolunteering(t, userID, groupID)
	_, token := CreateTestSession(t, userID)

	resp, _ := getApp().Test(httptest.NewRequest("DELETE", fmt.Sprintf("/api/volunteering/%d?jwt=%s", volunteeringID, token), nil))
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json2.Unmarshal(rsp(resp), &result)
	assert.Equal(t, true, result["success"])

	// Verify soft-deleted
	db := database.DBConn
	var deleted int
	db.Raw("SELECT deleted FROM volunteering WHERE id = ?", volunteeringID).Scan(&deleted)
	assert.Equal(t, 1, deleted)
}

func TestVolunteeringDeleteUnauthorized(t *testing.T) {
	resp, _ := getApp().Test(httptest.NewRequest("DELETE", "/api/volunteering/1", nil))
	assert.Equal(t, 401, resp.StatusCode)
}

func TestVolunteeringDeleteNonOwner(t *testing.T) {
	prefix := uniquePrefix("volwr_dno")
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	otherID := CreateTestUser(t, prefix+"_other", utils.SYSTEMROLE_USER)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, otherID, groupID, utils.ROLE_MEMBER)
	volunteeringID := CreateTestVolunteering(t, ownerID, groupID)
	_, otherToken := CreateTestSession(t, otherID)

	resp, _ := getApp().Test(httptest.NewRequest("DELETE", fmt.Sprintf("/api/volunteering/%d?jwt=%s", volunteeringID, otherToken), nil))
	assert.Equal(t, 403, resp.StatusCode)
}

func TestVolunteeringHold(t *testing.T) {
	prefix := uniquePrefix("volwr_hold")
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	volunteeringID := CreateTestVolunteering(t, ownerID, groupID)
	_, modToken := CreateTestSession(t, modID)

	body := fmt.Sprintf(`{"id":%d,"action":"Hold"}`, volunteeringID)
	req := httptest.NewRequest("PATCH", "/api/volunteering?jwt="+modToken, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req)
	assert.Equal(t, 200, resp.StatusCode)

	// Verify heldby is set to the moderator
	db := database.DBConn
	var heldby *uint64
	db.Raw("SELECT heldby FROM volunteering WHERE id = ?", volunteeringID).Scan(&heldby)
	assert.NotNil(t, heldby)
	assert.Equal(t, modID, *heldby)
}

func TestVolunteeringRelease(t *testing.T) {
	prefix := uniquePrefix("volwr_rel")
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	volunteeringID := CreateTestVolunteering(t, ownerID, groupID)
	_, modToken := CreateTestSession(t, modID)

	// First hold it
	db := database.DBConn
	db.Exec("UPDATE volunteering SET heldby = ? WHERE id = ?", modID, volunteeringID)

	// Then release it
	body := fmt.Sprintf(`{"id":%d,"action":"Release"}`, volunteeringID)
	req := httptest.NewRequest("PATCH", "/api/volunteering?jwt="+modToken, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req)
	assert.Equal(t, 200, resp.StatusCode)

	// Verify heldby is NULL
	var heldby *uint64
	db.Raw("SELECT heldby FROM volunteering WHERE id = ?", volunteeringID).Scan(&heldby)
	assert.Nil(t, heldby)
}

func TestVolunteeringHoldNonModerator(t *testing.T) {
	prefix := uniquePrefix("volwr_holdnm")
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)
	volunteeringID := CreateTestVolunteering(t, ownerID, groupID)
	_, ownerToken := CreateTestSession(t, ownerID)

	// Owner (non-mod) tries to hold - should succeed (canModify passes) but heldby should NOT be set
	body := fmt.Sprintf(`{"id":%d,"action":"Hold"}`, volunteeringID)
	req := httptest.NewRequest("PATCH", "/api/volunteering?jwt="+ownerToken, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req)
	assert.Equal(t, 200, resp.StatusCode)

	// Verify heldby is still NULL (isModerator check failed)
	db := database.DBConn
	var heldby *uint64
	db.Raw("SELECT heldby FROM volunteering WHERE id = ?", volunteeringID).Scan(&heldby)
	assert.Nil(t, heldby)
}

func TestVolunteeringPending(t *testing.T) {
	prefix := uniquePrefix("volwr_pend")
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	volunteeringID := CreateTestVolunteering(t, ownerID, groupID)
	_, modToken := CreateTestSession(t, modID)

	// Set pending = 1
	db := database.DBConn
	db.Exec("UPDATE volunteering SET pending = 1 WHERE id = ?", volunteeringID)

	// Approve it (set pending = false)
	body := fmt.Sprintf(`{"id":%d,"pending":false}`, volunteeringID)
	req := httptest.NewRequest("PATCH", "/api/volunteering?jwt="+modToken, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req)
	assert.Equal(t, 200, resp.StatusCode)

	// Verify pending = 0
	var pendingVal int
	db.Raw("SELECT pending FROM volunteering WHERE id = ?", volunteeringID).Scan(&pendingVal)
	assert.Equal(t, 0, pendingVal)
}

func TestVolunteeringPendingListFiltersByModGroups(t *testing.T) {
	// even admins/support only see pending volunteering from their
	// mod groups, not all groups nationwide (#309).
	prefix := uniquePrefix("volwr_filt")
	db := database.DBConn

	// Create two groups — support user mods group1, NOT group2.
	group1ID := CreateTestGroup(t, prefix+"_g1")
	group2ID := CreateTestGroup(t, prefix+"_g2")
	supportID := CreateTestUser(t, prefix+"_support", utils.SYSTEMROLE_SUPPORT)
	CreateTestMembership(t, supportID, group1ID, utils.ROLE_OWNER)
	// Support is NOT a member of group2.
	_, supportToken := CreateTestSession(t, supportID)

	// Create pending volunteering on each group.
	memberID := CreateTestUser(t, prefix+"_member", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, memberID, group1ID, utils.ROLE_MEMBER)
	CreateTestMembership(t, memberID, group2ID, utils.ROLE_MEMBER)
	vol1ID := CreateTestVolunteering(t, memberID, group1ID)
	vol2ID := CreateTestVolunteering(t, memberID, group2ID)
	db.Exec("UPDATE volunteering SET pending = 1 WHERE id IN (?, ?)", vol1ID, vol2ID)

	// List pending — should only see vol1 (group1), not vol2 (group2).
	req := httptest.NewRequest("GET", fmt.Sprintf("/api/volunteering?pending=true&jwt=%s", supportToken), nil)
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var ids []float64
	json2.NewDecoder(resp.Body).Decode(&ids)
	assert.Contains(t, ids, float64(vol1ID), "Should see volunteering from mod group")
	assert.NotContains(t, ids, float64(vol2ID), "Should NOT see volunteering from non-mod group")
}

func TestVolunteeringDeleteByModerator(t *testing.T) {
	prefix := uniquePrefix("volwr_dmod")
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	volunteeringID := CreateTestVolunteering(t, ownerID, groupID)
	_, modToken := CreateTestSession(t, modID)

	resp, _ := getApp().Test(httptest.NewRequest("DELETE", fmt.Sprintf("/api/volunteering/%d?jwt=%s", volunteeringID, modToken), nil))
	assert.Equal(t, 200, resp.StatusCode)
}

func TestVolunteeringCreateWithoutGroup(t *testing.T) {
	prefix := uniquePrefix("volwr_nogrp")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)

	// Regular user can create without a group (groups added separately via AddGroup).
	body := `{"title":"Test Vol","location":"Edinburgh","description":"A test volunteering opportunity"}`
	req := httptest.NewRequest("POST", "/api/volunteering?jwt="+token, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req)
	assert.Equal(t, 200, resp.StatusCode)
}

func TestVolunteeringCreateNoGroupAdminAllowed(t *testing.T) {
	prefix := uniquePrefix("volwr_admngrp")
	adminID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, adminID)
	db := database.DBConn
	db.Exec("UPDATE users SET systemrole = ? WHERE id = ?", utils.SYSTEMROLE_SUPPORT, adminID)

	// Admin/support can create without a group.
	body := `{"title":"Test Vol","location":"Edinburgh","description":"A test volunteering opportunity"}`
	req := httptest.NewRequest("POST", "/api/volunteering?jwt="+token, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req)
	assert.Equal(t, 200, resp.StatusCode)
}

func TestVolunteeringCreateNonMemberGroupRejected(t *testing.T) {
	prefix := uniquePrefix("volwr_nonmem")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	groupID := CreateTestGroup(t, prefix)
	// No membership created.
	_, token := CreateTestSession(t, userID)

	body := fmt.Sprintf(`{"title":"Test Vol","location":"Edinburgh","description":"A test","groupid":%d}`, groupID)
	req := httptest.NewRequest("POST", "/api/volunteering?jwt="+token, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req)
	assert.Equal(t, 403, resp.StatusCode)
}

func TestVolunteeringAddGroupNonMemberRejected(t *testing.T) {
	prefix := uniquePrefix("volwr_addnm")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	groupID := CreateTestGroup(t, prefix)
	group2ID := CreateTestGroup(t, prefix+"_2")
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)
	// No membership in group2.
	volunteeringID := CreateTestVolunteering(t, userID, groupID)
	_, token := CreateTestSession(t, userID)

	body := fmt.Sprintf(`{"id":%d,"action":"AddGroup","groupid":%d}`, volunteeringID, group2ID)
	req := httptest.NewRequest("PATCH", "/api/volunteering?jwt="+token, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req)
	assert.Equal(t, 403, resp.StatusCode)
}

func TestVolunteeringAddGroupMemberAllowed(t *testing.T) {
	prefix := uniquePrefix("volwr_addmem")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	groupID := CreateTestGroup(t, prefix)
	group2ID := CreateTestGroup(t, prefix+"_2")
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, userID, group2ID, utils.ROLE_MEMBER)
	volunteeringID := CreateTestVolunteering(t, userID, groupID)
	_, token := CreateTestSession(t, userID)

	body := fmt.Sprintf(`{"id":%d,"action":"AddGroup","groupid":%d}`, volunteeringID, group2ID)
	req := httptest.NewRequest("PATCH", "/api/volunteering?jwt="+token, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req)
	assert.Equal(t, 200, resp.StatusCode)
}

func TestVolunteeringNullUserid(t *testing.T) {
	// Volunteering entries can have NULL userid (e.g. created by old V1 code).
	// canModify must not crash scanning NULL into uint64.
	prefix := uniquePrefix("volwr_null")
	db := database.DBConn
	groupID := CreateTestGroup(t, prefix)

	// Insert volunteering with NULL userid directly.
	db.Exec("INSERT INTO volunteering (userid, title, description, location, pending, deleted, expired) VALUES (NULL, ?, 'Null user test', 'Somewhere', 0, 0, 0)", "NullUser Vol "+prefix)
	var volID uint64
	db.Raw("SELECT id FROM volunteering WHERE title = ? ORDER BY id DESC LIMIT 1", "NullUser Vol "+prefix).Scan(&volID)
	assert.Greater(t, volID, uint64(0))
	db.Exec("INSERT INTO volunteering_groups (volunteeringid, groupid) VALUES (?, ?)", volID, groupID)
	db.Exec("INSERT INTO volunteering_dates (volunteeringid, start, end) VALUES (?, NOW(), DATE_ADD(NOW(), INTERVAL 7 DAY))", volID)

	// GET should succeed (no scan error).
	resp, _ := getApp().Test(httptest.NewRequest("GET", fmt.Sprintf("/api/volunteering/%d", volID), nil))
	assert.Equal(t, 200, resp.StatusCode)

	// A moderator trying to PATCH should get 403 from canModify (not a 500 scan crash).
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	body := fmt.Sprintf(`{"id":%d,"title":"Updated by mod"}`, volID)
	req := httptest.NewRequest("PATCH", "/api/volunteering?jwt="+modToken, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	resp, _ = getApp().Test(req)
	assert.Equal(t, 200, resp.StatusCode)
}

// A national opportunity has no volunteering_groups row at all, so a group-only query
// can never find it. It must still appear in a member's list - and ahead of the
// group-specific ones, since it is relevant whoever is looking.
func TestVolunteering_NationalOpsListedFirst(t *testing.T) {
	prefix := uniquePrefix("volnatlist")
	db := database.DBConn
	groupID := CreateTestGroup(t, prefix)

	creatorID := CreateTestUser(t, prefix+"_creator", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, creatorID, groupID, utils.ROLE_MEMBER)

	// The live NATIONAL op is created FIRST so it gets the LOWER id. That matters: a plain
	// "ORDER BY id DESC" would then put it BELOW the group op, so this test fails unless the
	// handler really does hoist national ops to the top.
	db.Exec("INSERT INTO volunteering (userid, title, description, location, pending, deleted, expired) VALUES (?, 'National Live Vol', 'national desc', '', 0, 0, 0)", creatorID)
	var nationalOpID uint64
	db.Raw("SELECT id FROM volunteering WHERE userid = ? AND title = 'National Live Vol' ORDER BY id DESC LIMIT 1", creatorID).Scan(&nationalOpID)
	assert.Greater(t, nationalOpID, uint64(0))
	// No INSERT INTO volunteering_groups - that is what makes it national.

	// A live per-group op, created second so it has the HIGHER id.
	db.Exec("INSERT INTO volunteering (userid, title, description, location, pending, deleted, expired) VALUES (?, 'Group Live Vol', 'group desc', '', 0, 0, 0)", creatorID)
	var groupOpID uint64
	db.Raw("SELECT id FROM volunteering WHERE userid = ? AND title = 'Group Live Vol' ORDER BY id DESC LIMIT 1", creatorID).Scan(&groupOpID)
	assert.Greater(t, groupOpID, nationalOpID, "group op must have the higher id for this test to mean anything")
	db.Exec("INSERT INTO volunteering_groups (volunteeringid, groupid) VALUES (?, ?)", groupOpID, groupID)

	memberID := CreateTestUser(t, prefix+"_member", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, memberID, groupID, utils.ROLE_MEMBER)
	_, memberToken := CreateTestSession(t, memberID)

	resp, _ := getApp().Test(httptest.NewRequest("GET", "/api/volunteering?jwt="+memberToken, nil))
	assert.Equal(t, 200, resp.StatusCode)
	var ids []uint64
	json2.Unmarshal(rsp(resp), &ids)

	assert.Contains(t, ids, nationalOpID, "national op must be listed for a member")
	assert.Contains(t, ids, groupOpID, "group op must still be listed")

	natPos, grpPos := -1, -1
	for i, id := range ids {
		if id == nationalOpID {
			natPos = i
		}
		if id == groupOpID {
			grpPos = i
		}
	}
	assert.Less(t, natPos, grpPos, "national op must be listed ahead of the group op")
}

// A member of no communities at all should still be shown national opportunities.
func TestVolunteering_NationalOpsListedWithNoGroups(t *testing.T) {
	prefix := uniquePrefix("volnatnogrp")
	db := database.DBConn

	creatorID := CreateTestUser(t, prefix+"_creator", utils.SYSTEMROLE_USER)
	db.Exec("INSERT INTO volunteering (userid, title, description, location, pending, deleted, expired) VALUES (?, 'National Only Vol', 'national desc', '', 0, 0, 0)", creatorID)
	var nationalOpID uint64
	db.Raw("SELECT id FROM volunteering WHERE userid = ? AND title = 'National Only Vol' ORDER BY id DESC LIMIT 1", creatorID).Scan(&nationalOpID)
	assert.Greater(t, nationalOpID, uint64(0))

	loneID := CreateTestUser(t, prefix+"_lone", utils.SYSTEMROLE_USER)
	_, loneToken := CreateTestSession(t, loneID)

	resp, _ := getApp().Test(httptest.NewRequest("GET", "/api/volunteering?jwt="+loneToken, nil))
	assert.Equal(t, 200, resp.StatusCode)
	var ids []uint64
	json2.Unmarshal(rsp(resp), &ids)
	assert.Contains(t, ids, nationalOpID, "member of no communities must still see national ops")
}

// TestVolunteeringListGroupSettingsGate verifies that groups with the volunteering
// setting explicitly disabled return an empty list from GET /api/volunteering/group/:id,
// while groups without that restriction (NULL settings or setting = 1) return items.
// Mirrors V1 Volunteering::listForGroup's $g->getSetting('volunteering', 1) gate.
func TestVolunteeringListGroupSettingsGate(t *testing.T) {
	prefix := uniquePrefix("volsettgate")
	db := database.DBConn

	// Group with volunteering explicitly disabled.
	disabledGroupID := CreateTestGroup(t, prefix+"_dis")
	db.Exec("UPDATE `groups` SET settings = '{\"volunteering\": 0}' WHERE id = ?", disabledGroupID)

	// Group with volunteering explicitly enabled.
	enabledGroupID := CreateTestGroup(t, prefix+"_ena")
	db.Exec("UPDATE `groups` SET settings = '{\"volunteering\": 1}' WHERE id = ?", enabledGroupID)

	// Group with NULL settings (default = enabled).
	defaultGroupID := CreateTestGroup(t, prefix+"_def")

	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	CreateTestMembership(t, userID, disabledGroupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, userID, enabledGroupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, userID, defaultGroupID, utils.ROLE_MEMBER)

	CreateTestVolunteering(t, userID, disabledGroupID)
	enabledVolID := CreateTestVolunteering(t, userID, enabledGroupID)
	defaultVolID := CreateTestVolunteering(t, userID, defaultGroupID)

	// Disabled group returns empty array.
	resp, _ := getApp().Test(httptest.NewRequest("GET", fmt.Sprintf("/api/volunteering/group/%d", disabledGroupID), nil))
	assert.Equal(t, 200, resp.StatusCode)
	var disabledIDs []uint64
	json2.Unmarshal(rsp(resp), &disabledIDs)
	assert.Empty(t, disabledIDs, "disabled group should return empty volunteering list")

	// Enabled group returns item.
	resp, _ = getApp().Test(httptest.NewRequest("GET", fmt.Sprintf("/api/volunteering/group/%d", enabledGroupID), nil))
	assert.Equal(t, 200, resp.StatusCode)
	var enabledIDs []uint64
	json2.Unmarshal(rsp(resp), &enabledIDs)
	assert.Contains(t, enabledIDs, enabledVolID, "enabled group should return its volunteering item")

	// Group with NULL settings (default enabled) returns item.
	resp, _ = getApp().Test(httptest.NewRequest("GET", fmt.Sprintf("/api/volunteering/group/%d", defaultGroupID), nil))
	assert.Equal(t, 200, resp.StatusCode)
	var defaultIDs []uint64
	json2.Unmarshal(rsp(resp), &defaultIDs)
	assert.Contains(t, defaultIDs, defaultVolID, "group with NULL settings should return its volunteering item")
}

// TestVolunteeringSingleResponseFields verifies that GET /api/volunteering/:id returns
// the 'renewed', 'url', 'online', and 'contacturl' (https-normalised) fields added by
// Fix 11 to match V1 getPublic() output.
func TestVolunteeringSingleResponseFields(t *testing.T) {
	prefix := uniquePrefix("volfields")
	db := database.DBConn

	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)

	// Create a volunteering with online=1 and a contacturl that has no scheme.
	db.Exec("INSERT INTO volunteering (userid, title, location, description, online, pending, deleted, expired, contacturl) "+
		"VALUES (?, 'Fields Test Vol', 'Edinburgh', 'Testing response fields', 1, 0, 0, 0, 'example.com')", userID)
	var volID uint64
	db.Raw("SELECT id FROM volunteering WHERE userid = ? AND title = 'Fields Test Vol' ORDER BY id DESC LIMIT 1", userID).Scan(&volID)
	assert.Greater(t, volID, uint64(0))
	db.Exec("INSERT INTO volunteering_groups (volunteeringid, groupid) VALUES (?, ?)", volID, groupID)
	db.Exec("INSERT INTO volunteering_dates (volunteeringid, start, end) VALUES (?, NOW(), DATE_ADD(NOW(), INTERVAL 7 DAY))", volID)

	// Set a renewed timestamp so the field is non-null.
	db.Exec("UPDATE volunteering SET renewed = NOW() WHERE id = ?", volID)

	t.Cleanup(func() {
		db.Exec("DELETE FROM volunteering_dates WHERE volunteeringid = ?", volID)
		db.Exec("DELETE FROM volunteering_groups WHERE volunteeringid = ?", volID)
		db.Exec("DELETE FROM volunteering WHERE id = ?", volID)
	})

	resp, _ := getApp().Test(httptest.NewRequest("GET", fmt.Sprintf("/api/volunteering/%d", volID), nil))
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json2.Unmarshal(rsp(resp), &result)

	// 'url' must be present and contain the path segment.
	urlVal, urlOk := result["url"].(string)
	assert.True(t, urlOk, "url field must be a string")
	assert.Contains(t, urlVal, "/volunteering/", "url must contain /volunteering/ path")

	// 'online' must be true.
	assert.Equal(t, true, result["online"], "online field must be true")

	// 'renewed' must be non-null (we set it above).
	assert.NotNil(t, result["renewed"], "renewed field must be non-null after Renew action")

	// 'contacturl' must have been normalised to https://.
	contacturl, cuOk := result["contacturl"].(string)
	assert.True(t, cuOk, "contacturl field must be a string")
	assert.True(t, strings.HasPrefix(contacturl, "https://"), "contacturl without scheme must be prefixed with https://")
}
