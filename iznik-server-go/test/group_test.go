package test

import (
	"bytes"
	json2 "encoding/json"
	"encoding/json"
	"fmt"
	"io"
	"net/http/httptest"
	"testing"

	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/group"
	flog "github.com/freegle/iznik-server-go/log"
	"github.com/freegle/iznik-server-go/log"
	"github.com/freegle/iznik-server-go/utils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestListGroups(t *testing.T) {
	// Create test groups with moderators
	prefix1 := uniquePrefix("group1")
	prefix2 := uniquePrefix("group2")

	groupID1 := CreateTestGroup(t, prefix1)
	groupID2 := CreateTestGroup(t, prefix2)

	// Create a moderator for the first group (GroupVolunteers returns Moderator/Owner members)
	userID := CreateTestUser(t, prefix1, utils.SYSTEMROLE_MODERATOR)
	CreateTestMembership(t, userID, groupID1, utils.ROLE_MODERATOR)

	// List groups
	resp, _ := getApp().Test(httptest.NewRequest("GET", "/api/group", nil))
	assert.Equal(t, 200, resp.StatusCode)

	var groups []group.GroupEntry
	json2.Unmarshal(rsp(resp), &groups)

	assert.Greater(t, len(groups), 1)
	assert.Greater(t, groups[0].ID, uint64(0))
	assert.Greater(t, len(groups[0].Nameshort), 0)

	// Get the first group we created
	resp, _ = getApp().Test(httptest.NewRequest("GET", "/api/group/"+fmt.Sprint(groupID1), nil))
	assert.Equal(t, 200, resp.StatusCode)
	var grp group.Group
	json2.Unmarshal(rsp(resp), &grp)

	assert.Greater(t, grp.ID, uint64(0))
	assert.Equal(t, grp.Showjoin, 0)

	// Check that it has volunteers
	assert.Greater(t, len(grp.GroupVolunteers), 0)

	// Get the second group
	resp, _ = getApp().Test(httptest.NewRequest("GET", "/api/group/"+fmt.Sprint(groupID2), nil))
	assert.Equal(t, 200, resp.StatusCode)
	json2.Unmarshal(rsp(resp), &grp)

	assert.Equal(t, grp.ID, groupID2)

	// Get an invalid group - use very high ID guaranteed not to exist
	resp, _ = getApp().Test(httptest.NewRequest("GET", "/api/group/999999999", nil))
	assert.Equal(t, 404, resp.StatusCode)
	resp, _ = getApp().Test(httptest.NewRequest("GET", "/api/group/notanint", nil))
	assert.Equal(t, 404, resp.StatusCode)
}

func TestListGroupsReturnsPlatformFlags(t *testing.T) {
	// The default /api/group list (used by partner integrations) must return the
	// real onhere/ontn/onlovejunk values, not a hardcoded 0 - the SELECT used to
	// omit these columns so they serialised as the zero value for every group.
	prefix := uniquePrefix("grp-flags")
	groupID := CreateTestGroup(t, prefix)
	db := database.DBConn
	db.Exec("UPDATE `groups` SET publish = 1, onhere = 1, ontn = 1, onlovejunk = 1 WHERE id = ?", groupID)

	resp, _ := getApp().Test(httptest.NewRequest("GET", "/api/group", nil))
	assert.Equal(t, 200, resp.StatusCode)

	var groups []group.GroupEntry
	json2.Unmarshal(rsp(resp), &groups)

	var found *group.GroupEntry
	for i := range groups {
		if groups[i].ID == groupID {
			found = &groups[i]
			break
		}
	}
	require.NotNil(t, found, "created group should appear in the default /api/group list")
	assert.Equal(t, 1, found.Onhere, "onhere should reflect the stored value, not default to 0")
	assert.Equal(t, 1, found.Ontn, "ontn should reflect the stored value")
	assert.Equal(t, 1, found.Onlovejunk, "onlovejunk should reflect the stored value")
}

func TestGetGroup_NonFreegleType(t *testing.T) {
	// Groups with non-Freegle types should still be fetchable by ID.
	// V1 returns any group by ID regardless of type.
	prefix := uniquePrefix("nonfreegle")
	db := database.DBConn
	name := fmt.Sprintf("TestGroup_%s", prefix)

	result := db.Exec(fmt.Sprintf("INSERT INTO `groups` (nameshort, namefull, type, onhere, polyindex, lat, lng) "+
		"VALUES (?, ?, 'Other', 1, ST_GeomFromText('POINT(-3.1883 55.9533)', %d), 55.9533, -3.1883)", utils.SRID),
		name, "Non-Freegle "+prefix)
	require.NoError(t, result.Error)

	var groupID uint64
	db.Raw("SELECT id FROM `groups` WHERE nameshort = ? ORDER BY id DESC LIMIT 1", name).Scan(&groupID)
	require.Greater(t, groupID, uint64(0))

	resp, _ := getApp().Test(httptest.NewRequest("GET", "/api/group/"+fmt.Sprint(groupID), nil))
	assert.Equal(t, 200, resp.StatusCode)

	var grp group.Group
	json2.Unmarshal(rsp(resp), &grp)
	assert.Equal(t, groupID, grp.ID)
}

func TestListGroups_WithAuth(t *testing.T) {
	// Auth should not change group listing behavior (public endpoint)
	prefix := uniquePrefix("grpauth")
	_, token := CreateFullTestUser(t, prefix)

	resp, _ := getApp().Test(httptest.NewRequest("GET", "/api/group?jwt="+token, nil))
	assert.Equal(t, 200, resp.StatusCode)

	var groups []group.GroupEntry
	json2.Unmarshal(rsp(resp), &groups)
	assert.Greater(t, len(groups), 0)
}

func TestGetGroup_WithAuth(t *testing.T) {
	// Auth may include additional data for own group (e.g. showjoin)
	prefix := uniquePrefix("grpgetauth")
	groupID := CreateTestGroup(t, prefix)
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)
	_, token := CreateTestSession(t, userID)

	resp, _ := getApp().Test(httptest.NewRequest("GET", "/api/group/"+fmt.Sprint(groupID)+"?jwt="+token, nil))
	assert.Equal(t, 200, resp.StatusCode)

	var grp group.Group
	json2.Unmarshal(rsp(resp), &grp)
	assert.Equal(t, grp.ID, groupID)
}

func TestGetGroup_BatchFetch(t *testing.T) {
	prefix := uniquePrefix("grpbatch")
	group1ID := CreateTestGroup(t, prefix + "_g1")
	group2ID := CreateTestGroup(t, prefix + "_g2")
	group3ID := CreateTestGroup(t, prefix + "_g3")

	// Fetch multiple groups in one request.
	url := fmt.Sprintf("/api/group/%d,%d,%d", group1ID, group2ID, group3ID)
	resp, err := getApp().Test(httptest.NewRequest("GET", url, nil))
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var groups []group.Group
	json2.Unmarshal(rsp(resp), &groups)
	assert.Equal(t, 3, len(groups), "Should return 3 groups")

	// Verify order matches request order.
	assert.Equal(t, group1ID, groups[0].ID)
	assert.Equal(t, group2ID, groups[1].ID)
	assert.Equal(t, group3ID, groups[2].ID)

	// Each group should have basic fields populated.
	for _, g := range groups {
		assert.Greater(t, len(g.Nameshort), 0)
		assert.Greater(t, len(g.Namedisplay), 0)
	}
}

func TestGetGroup_BatchFetchWithAuth(t *testing.T) {
	prefix := uniquePrefix("grpbatchauth")
	group1ID := CreateTestGroup(t, prefix + "_g1")
	group2ID := CreateTestGroup(t, prefix + "_g2")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	CreateTestMembership(t, userID, group1ID, utils.ROLE_MEMBER)
	// Not a member of group2.
	_, token := CreateTestSession(t, userID)

	url := fmt.Sprintf("/api/group/%d,%d?jwt=%s", group1ID, group2ID, token)
	resp, err := getApp().Test(httptest.NewRequest("GET", url, nil))
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var groups []group.Group
	json2.Unmarshal(rsp(resp), &groups)
	assert.Equal(t, 2, len(groups))
	assert.Equal(t, utils.ROLE_MEMBER, groups[0].Myrole)
	assert.Equal(t, "Non-member", groups[1].Myrole)
}

func TestGetGroup_BatchFetchSkipsInvalid(t *testing.T) {
	prefix := uniquePrefix("grpbatchinv")
	groupID := CreateTestGroup(t, prefix)

	// Mix valid and invalid IDs.
	url := fmt.Sprintf("/api/group/%d,999999999", groupID)
	resp, err := getApp().Test(httptest.NewRequest("GET", url, nil))
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var groups []group.Group
	json2.Unmarshal(rsp(resp), &groups)
	assert.Equal(t, 1, len(groups), "Should return only the valid group")
	assert.Equal(t, groupID, groups[0].ID)
}

func TestGetGroup_BatchFetchReturnsPolygon(t *testing.T) {
	// Batch fetch with polygon=true should include poly/polyofficial for each group.
	// Regression test for Discourse #9481 post #421: group boundary missing in Member Review.
	prefix := uniquePrefix("grpbatchpoly")
	db := database.DBConn
	group1ID := CreateTestGroup(t, prefix+"_g1")
	group2ID := CreateTestGroup(t, prefix+"_g2")

	// Set polygon data on both groups.
	poly := "POLYGON((-3.2 56.0, -3.1 56.0, -3.1 55.9, -3.2 55.9, -3.2 56.0))"
	db.Exec("UPDATE `groups` SET poly = ? WHERE id IN ?", poly, []uint64{group1ID, group2ID})

	// Batch fetch with polygon=true.
	url := fmt.Sprintf("/api/group/%d,%d?polygon=true", group1ID, group2ID)
	resp, err := getApp().Test(httptest.NewRequest("GET", url, nil))
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var groups []group.Group
	json2.Unmarshal(rsp(resp), &groups)
	assert.Equal(t, 2, len(groups))

	// Both groups should have polygon data populated.
	for _, g := range groups {
		assert.NotNil(t, g.Poly, "poly should be populated when polygon=true in batch fetch")
	}

	// Without polygon=true the field should be absent.
	url2 := fmt.Sprintf("/api/group/%d,%d", group1ID, group2ID)
	resp2, _ := getApp().Test(httptest.NewRequest("GET", url2, nil))
	var groups2 []group.Group
	json2.Unmarshal(rsp(resp2), &groups2)
	assert.Equal(t, 2, len(groups2))
	for _, g := range groups2 {
		assert.Nil(t, g.Poly, "poly should be absent when polygon not requested")
	}
}

func TestGetGroup_SingleIdStillReturnsObject(t *testing.T) {
	// Single ID should still return a single object (not array) for backwards compat.
	prefix := uniquePrefix("grpsingle")
	groupID := CreateTestGroup(t, prefix)

	resp, _ := getApp().Test(httptest.NewRequest("GET", "/api/group/"+fmt.Sprint(groupID), nil))
	assert.Equal(t, 200, resp.StatusCode)

	var grp group.Group
	json2.Unmarshal(rsp(resp), &grp)
	assert.Equal(t, groupID, grp.ID)
}

func TestGetGroup_WelcomemailModeratorsOnly(t *testing.T) {
	prefix := uniquePrefix("grpwelcome")
	db := database.DBConn
	groupID := CreateTestGroup(t, prefix)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	// Set a welcomemail on the group.
	db.Exec("UPDATE `groups` SET welcomemail = 'Welcome to our group!' WHERE id = ?", groupID)

	// A moderator gets it, whatever the flag says.
	resp, _ := getApp().Test(httptest.NewRequest("GET", fmt.Sprintf("/api/group/%d?jwt=%s", groupID, modToken), nil))
	assert.Equal(t, 200, resp.StatusCode)
	var grp map[string]interface{}
	json2.Unmarshal(rsp(resp), &grp)
	assert.Equal(t, "Welcome to our group!", grp["welcomemail"], "welcomemail should be returned to a moderator")

	// Anonymous, with the flag: empty.
	resp, _ = getApp().Test(httptest.NewRequest("GET", fmt.Sprintf("/api/group/%d?modtools=true", groupID), nil))
	assert.Equal(t, 200, resp.StatusCode)
	grp = map[string]interface{}{}
	json2.Unmarshal(rsp(resp), &grp)
	assert.Empty(t, grp["welcomemail"], "welcomemail should be empty for a visitor, even with modtools=true")
}

func TestGetGroup_BatchWelcomemailModeratorsOnly(t *testing.T) {
	prefix := uniquePrefix("grpbchwelc")
	db := database.DBConn
	groupID := CreateTestGroup(t, prefix)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	db.Exec("UPDATE `groups` SET welcomemail = 'Batch welcome!' WHERE id = ?", groupID)

	// A moderator gets it, whatever the flag says.
	resp, _ := getApp().Test(httptest.NewRequest("GET", fmt.Sprintf("/api/group/%d?jwt=%s", groupID, modToken), nil))
	assert.Equal(t, 200, resp.StatusCode)
	var grp map[string]interface{}
	json2.Unmarshal(rsp(resp), &grp)
	assert.Equal(t, "Batch welcome!", grp["welcomemail"], "welcomemail should be returned to a moderator")

	// Anonymous, with the flag: empty.
	resp, _ = getApp().Test(httptest.NewRequest("GET", fmt.Sprintf("/api/group/%d?modtools=true", groupID), nil))
	assert.Equal(t, 200, resp.StatusCode)
	grp = map[string]interface{}{}
	json2.Unmarshal(rsp(resp), &grp)
	assert.Empty(t, grp["welcomemail"], "welcomemail should be empty for a visitor, even with modtools=true")
}

func TestListGroups_V2Path(t *testing.T) {
	resp, _ := getApp().Test(httptest.NewRequest("GET", "/apiv2/group", nil))
	assert.Equal(t, 200, resp.StatusCode)

	var groups []group.GroupEntry
	json2.Unmarshal(rsp(resp), &groups)
	assert.Greater(t, len(groups), 0)
}

func TestListGroupsWithSupport(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("grpsupp")

	// Create an Admin user so we can pass the systemrole check.
	adminID := CreateTestUser(t, prefix+"_admin", utils.SYSTEMROLE_ADMIN)
	_, token := CreateTestSession(t, adminID)

	// Create a group and set support-specific fields on it.
	groupID := CreateTestGroup(t, prefix)
	db.Exec("UPDATE `groups` SET founded = '2020-01-15', lastmoderated = NOW(), lastmodactive = NOW(), "+
		"lastautoapprove = NOW(), activeownercount = 2, activemodcount = 5, "+
		"backupmodsactive = 1, backupownersactive = 1, "+
		"affiliationconfirmed = '2025-06-01', affiliationconfirmedby = ?, "+
		"publish = 1, onhere = 1 WHERE id = ?", adminID, groupID)

	// Insert a log entry for autoapproved and approved so the counts are non-zero.
	db.Exec("INSERT INTO logs (timestamp, groupid, type, subtype) VALUES (NOW(), ?, ?, ?)", groupID, flog.LOG_TYPE_MESSAGE, flog.LOG_SUBTYPE_AUTO_APPROVED)
	db.Exec("INSERT INTO logs (timestamp, groupid, type, subtype) VALUES (NOW(), ?, ?, ?)", groupID, flog.LOG_TYPE_MESSAGE, flog.LOG_SUBTYPE_APPROVED)
	db.Exec("INSERT INTO logs (timestamp, groupid, type, subtype) VALUES (NOW(), ?, ?, ?)", groupID, flog.LOG_TYPE_MESSAGE, flog.LOG_SUBTYPE_APPROVED)

	// Insert messages_groups rows for the moderated% test:
	// 2 of 3 messages have approvedby set (manually moderated), 1 does not.
	msgID1 := CreateTestMessage(t, adminID, groupID, prefix+"_modmsg1", 51.5074, -0.1278)
	msgID2 := CreateTestMessage(t, adminID, groupID, prefix+"_modmsg2", 51.5074, -0.1278)
	msgID3 := CreateTestMessage(t, adminID, groupID, prefix+"_modmsg3", 51.5074, -0.1278)
	db.Exec("UPDATE messages_groups SET approvedby = ? WHERE msgid IN (?, ?)", adminID, msgID1, msgID2)
	// msgID3 left with approvedby = NULL (not moderated)

	// Request with support=true and admin JWT.
	resp, _ := getApp().Test(httptest.NewRequest("GET", "/api/group?support=true&jwt="+token, nil))
	assert.Equal(t, 200, resp.StatusCode)

	// Decode into raw JSON to check for support-specific keys.
	var rawGroups []map[string]interface{}
	json2.Unmarshal(rsp(resp), &rawGroups)
	assert.Greater(t, len(rawGroups), 0)

	// Find the group we created.
	var found map[string]interface{}
	for _, g := range rawGroups {
		if uint64(g["id"].(float64)) == groupID {
			found = g
			break
		}
	}
	assert.NotNil(t, found, "Created group should appear in support listing")

	// Verify support-only fields are present.
	assert.Contains(t, found, "founded")
	assert.Contains(t, found, "lastmoderated")
	assert.Contains(t, found, "lastmodactive")
	assert.Contains(t, found, "lastautoapprove")
	assert.Contains(t, found, "activeownercount")
	assert.Contains(t, found, "activemodcount")
	assert.Contains(t, found, "backupmodsactive")
	assert.Contains(t, found, "backupownersactive")
	assert.Contains(t, found, "affiliationconfirmed")
	assert.Contains(t, found, "affiliationconfirmedby")
	assert.Contains(t, found, "recentautoapproves")
	assert.Contains(t, found, "recentmanualapproves")
	assert.Contains(t, found, "recentautoapprovespercent")
	assert.Contains(t, found, "recentmoderated")
	assert.Contains(t, found, "recentmoderatedpercent")

	// Verify the approve counts are sensible.
	assert.Equal(t, float64(1), found["recentautoapproves"])
	// Manual = total Approved (2) - auto (1) = 1
	assert.Equal(t, float64(1), found["recentmanualapproves"])
	// Percent = 100*1/(1+1) = 50
	assert.Equal(t, float64(50), found["recentautoapprovespercent"])

	// Verify moderated count: 2 of 3 messages have approvedby set.
	assert.Equal(t, float64(2), found["recentmoderated"])
	// 2/3 * 100 ≈ 66.67
	modPct, ok := found["recentmoderatedpercent"].(float64)
	assert.True(t, ok)
	assert.InDelta(t, 66.67, modPct, 0.5)

	// Verify that activeownercount is returned correctly.
	assert.Equal(t, float64(2), found["activeownercount"])
	assert.Equal(t, float64(5), found["activemodcount"])

	// Now verify that support=true as a regular User does NOT return support fields.
	regularID := CreateTestUser(t, prefix+"_regular", utils.SYSTEMROLE_USER)
	_, regularToken := CreateTestSession(t, regularID)

	resp, _ = getApp().Test(httptest.NewRequest("GET", "/api/group?support=true&jwt="+regularToken, nil))
	assert.Equal(t, 200, resp.StatusCode)

	var regularGroups []map[string]interface{}
	json2.Unmarshal(rsp(resp), &regularGroups)
	assert.Greater(t, len(regularGroups), 0)

	// Find any group and verify support fields are NOT present.
	if len(regularGroups) > 0 {
		assert.NotContains(t, regularGroups[0], "founded")
		assert.NotContains(t, regularGroups[0], "lastmoderated")
		assert.NotContains(t, regularGroups[0], "activeownercount")
		assert.NotContains(t, regularGroups[0], "recentautoapproves")
		assert.NotContains(t, regularGroups[0], "recentmoderated")
		assert.NotContains(t, regularGroups[0], "recentmoderatedpercent")
	}

	// Cleanup test data.
	db.Exec("DELETE FROM logs WHERE groupid = ? AND type = 'Message' AND subtype IN ('Autoapproved', 'Approved')", groupID)
	db.Exec("DELETE FROM messages_groups WHERE msgid IN (?, ?, ?)", msgID1, msgID2, msgID3)
	db.Exec("DELETE FROM messages WHERE id IN (?, ?, ?)", msgID1, msgID2, msgID3)
}

func TestGetGroupWithShowmods(t *testing.T) {
	prefix := uniquePrefix("grpshowmods")

	groupID := CreateTestGroup(t, prefix)

	// Create a moderator with showmod setting defaulting to true.
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)

	// Request with showmods=true.
	resp, _ := getApp().Test(httptest.NewRequest("GET", "/api/group/"+fmt.Sprint(groupID)+"?showmods=true", nil))
	assert.Equal(t, 200, resp.StatusCode)

	var grp group.Group
	json2.Unmarshal(rsp(resp), &grp)
	assert.Equal(t, grp.ID, groupID)

	// Should have at least one volunteer/showmod.
	assert.Greater(t, len(grp.GroupVolunteers), 0)

	// Verify the mod appears in the showmods list.
	foundMod := false
	for _, v := range grp.GroupVolunteers {
		if v.ID == modID {
			foundMod = true
			break
		}
	}
	assert.True(t, foundMod, "Moderator should appear in showmods")

	// Without showmods=true (default behavior) should also include showmods for backward compatibility.
	resp, _ = getApp().Test(httptest.NewRequest("GET", "/api/group/"+fmt.Sprint(groupID), nil))
	assert.Equal(t, 200, resp.StatusCode)

	var grpDefault group.Group
	json2.Unmarshal(rsp(resp), &grpDefault)
	assert.Greater(t, len(grpDefault.GroupVolunteers), 0)
}

func TestGetGroupWithSponsors(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("grpsponsor")

	groupID := CreateTestGroup(t, prefix)

	// Insert a visible, currently-active sponsor.
	db.Exec("INSERT INTO groups_sponsorship (groupid, name, linkurl, imageurl, tagline, startdate, enddate, contactname, contactemail, amount, visible) "+
		"VALUES (?, 'Test Sponsor', 'https://example.com', 'https://example.com/img.png', 'Great sponsor', "+
		"DATE_SUB(NOW(), INTERVAL 30 DAY), DATE_ADD(NOW(), INTERVAL 30 DAY), 'Contact', 'contact@example.com', 100, 1)", groupID)

	// Insert an expired sponsor (should NOT appear with sponsors=true).
	db.Exec("INSERT INTO groups_sponsorship (groupid, name, linkurl, imageurl, tagline, startdate, enddate, contactname, contactemail, amount, visible) "+
		"VALUES (?, 'Expired Sponsor', 'https://expired.com', 'https://expired.com/img.png', 'Old sponsor', "+
		"DATE_SUB(NOW(), INTERVAL 90 DAY), DATE_SUB(NOW(), INTERVAL 1 DAY), 'Old Contact', 'old@example.com', 50, 1)", groupID)

	// Insert an invisible sponsor (should NOT appear with sponsors=true).
	db.Exec("INSERT INTO groups_sponsorship (groupid, name, linkurl, imageurl, tagline, startdate, enddate, contactname, contactemail, amount, visible) "+
		"VALUES (?, 'Hidden Sponsor', 'https://hidden.com', 'https://hidden.com/img.png', 'Secret sponsor', "+
		"DATE_SUB(NOW(), INTERVAL 30 DAY), DATE_ADD(NOW(), INTERVAL 30 DAY), 'Hidden', 'hidden@example.com', 200, 0)", groupID)

	// Request with sponsors=true (filtered by date/visible).
	resp, _ := getApp().Test(httptest.NewRequest("GET", "/api/group/"+fmt.Sprint(groupID)+"?sponsors=true", nil))
	assert.Equal(t, 200, resp.StatusCode)

	var grp group.Group
	json2.Unmarshal(rsp(resp), &grp)
	assert.Equal(t, grp.ID, groupID)

	// Should have exactly 1 active+visible sponsor.
	assert.Equal(t, 1, len(grp.GroupSponsors))
	if len(grp.GroupSponsors) > 0 {
		assert.Equal(t, "Test Sponsor", grp.GroupSponsors[0].Name)
		assert.Equal(t, "https://example.com", grp.GroupSponsors[0].Linkurl)
		assert.Equal(t, "Great sponsor", grp.GroupSponsors[0].Tagline)
	}

	// The member site asks with no params, so the default must drop expired and hidden
	// sponsors too - otherwise a community shows every council that ever sponsored it.
	resp, _ = getApp().Test(httptest.NewRequest("GET", "/api/group/"+fmt.Sprint(groupID), nil))
	assert.Equal(t, 200, resp.StatusCode)

	var grpDefault group.Group
	json2.Unmarshal(rsp(resp), &grpDefault)

	assert.Equal(t, 1, len(grpDefault.GroupSponsors))
	if len(grpDefault.GroupSponsors) > 0 {
		assert.Equal(t, "Test Sponsor", grpDefault.GroupSponsors[0].Name)
	}

	// Same for the batch fetch.
	otherID := CreateTestGroup(t, prefix+"b")
	resp, _ = getApp().Test(httptest.NewRequest("GET", "/api/group/"+fmt.Sprint(groupID)+","+fmt.Sprint(otherID), nil))
	assert.Equal(t, 200, resp.StatusCode)

	var batch []group.Group
	json2.Unmarshal(rsp(resp), &batch)
	assert.Equal(t, 2, len(batch))
	for _, g := range batch {
		if g.ID == groupID {
			assert.Equal(t, 1, len(g.GroupSponsors))
		}
	}

	// sponsors=false leaves them out.
	resp, _ = getApp().Test(httptest.NewRequest("GET", "/api/group/"+fmt.Sprint(groupID)+"?sponsors=false", nil))
	var grpNone group.Group
	json2.Unmarshal(rsp(resp), &grpNone)
	assert.Equal(t, 0, len(grpNone.GroupSponsors))

	// Cleanup.
	db.Exec("DELETE FROM groups_sponsorship WHERE groupid = ?", groupID)
}

func TestGetGroupWithPolygon(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("grppoly")

	groupID := CreateTestGroup(t, prefix)

	// Set polygon data on the group.
	poly := "POLYGON((-0.1 51.5, -0.1 51.6, 0.0 51.6, 0.0 51.5, -0.1 51.5))"
	db.Exec("UPDATE `groups` SET poly = ? WHERE id = ?", poly, groupID)

	// Without polygon param - should not include poly fields.
	resp, _ := getApp().Test(httptest.NewRequest("GET", "/api/group/"+fmt.Sprint(groupID), nil))
	assert.Equal(t, 200, resp.StatusCode)

	var grpNoPoly group.Group
	json2.Unmarshal(rsp(resp), &grpNoPoly)
	assert.Nil(t, grpNoPoly.Poly)

	// With polygon=true - should include poly fields.
	resp, _ = getApp().Test(httptest.NewRequest("GET", "/api/group/"+fmt.Sprint(groupID)+"?polygon=true", nil))
	assert.Equal(t, 200, resp.StatusCode)

	var grpPoly group.Group
	json2.Unmarshal(rsp(resp), &grpPoly)
	assert.NotNil(t, grpPoly.Poly)
	assert.Equal(t, poly, *grpPoly.Poly)
}

func TestGetGroupReturnsBboxAndType(t *testing.T) {
	prefix := uniquePrefix("grpbbox")
	groupID := CreateTestGroup(t, prefix)

	resp, _ := getApp().Test(httptest.NewRequest("GET", "/api/group/"+fmt.Sprint(groupID), nil))
	assert.Equal(t, 200, resp.StatusCode)

	var grp group.Group
	json2.Unmarshal(rsp(resp), &grp)

	// Group should return bbox (computed from polyindex) and type.
	assert.Equal(t, "Freegle", grp.Type)
	assert.NotEmpty(t, grp.Bbox, "bbox should be populated from polyindex")
}

func TestGetGroupReturnsMicrovolunteering(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("grpmicro")
	groupID := CreateTestGroup(t, prefix)

	db.Exec("UPDATE `groups` SET microvolunteering = 1, microvolunteeringoptions = ? WHERE id = ?",
		`{"approvedmessages":true,"wordmatch":true}`, groupID)

	resp, _ := getApp().Test(httptest.NewRequest("GET", "/api/group/"+fmt.Sprint(groupID), nil))
	assert.Equal(t, 200, resp.StatusCode)

	var raw map[string]interface{}
	json2.Unmarshal(rsp(resp), &raw)

	assert.Equal(t, float64(1), raw["microvolunteering"])
	opts, ok := raw["microvolunteeringoptions"].(map[string]interface{})
	assert.True(t, ok, "microvolunteeringoptions should be a JSON object")
	assert.Equal(t, true, opts["approvedmessages"])
	assert.Equal(t, true, opts["wordmatch"])
}

func TestPatchGroupNotLoggedIn(t *testing.T) {
	prefix := uniquePrefix("grpw_noauth")
	groupID := CreateTestGroup(t, prefix)

	body, _ := json.Marshal(map[string]interface{}{
		"id":      groupID,
		"tagline": "New tagline",
	})
	req := httptest.NewRequest("PATCH", "/api/group", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req)
	assert.Equal(t, 401, resp.StatusCode)
}

func TestPatchGroupNotModOrOwner(t *testing.T) {
	prefix := uniquePrefix("grpw_nomem")
	groupID := CreateTestGroup(t, prefix)
	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)

	// Member only, not mod
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)

	body, _ := json.Marshal(map[string]interface{}{
		"id":      groupID,
		"tagline": "New tagline",
	})
	req := httptest.NewRequest("PATCH", fmt.Sprintf("/api/group?jwt=%s", token), bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req)
	assert.Equal(t, 403, resp.StatusCode)
}

func TestPatchGroupNoID(t *testing.T) {
	prefix := uniquePrefix("grpw_noid")
	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)

	body, _ := json.Marshal(map[string]interface{}{
		"tagline": "New tagline",
	})
	req := httptest.NewRequest("PATCH", fmt.Sprintf("/api/group?jwt=%s", token), bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req)
	assert.Equal(t, 400, resp.StatusCode)
}

func TestPatchGroupGroupNotFound(t *testing.T) {
	prefix := uniquePrefix("grpw_notfound")
	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_ADMIN)
	_, token := CreateTestSession(t, userID)

	body, _ := json.Marshal(map[string]interface{}{
		"id":      99999999,
		"tagline": "New tagline",
	})
	req := httptest.NewRequest("PATCH", fmt.Sprintf("/api/group?jwt=%s", token), bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req)
	assert.Equal(t, 404, resp.StatusCode)
}

func TestPatchGroupConfirmAffiliation(t *testing.T) {
	prefix := uniquePrefix("grpw_affil")
	db := database.DBConn
	groupID := CreateTestGroup(t, prefix)
	userID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)

	// Need to be owner
	CreateTestMembership(t, userID, groupID, utils.ROLE_OWNER)

	body, _ := json.Marshal(map[string]interface{}{
		"id":                    groupID,
		"affiliationconfirmed": "2026-02-09T12:00:00Z",
	})
	req := httptest.NewRequest("PATCH", fmt.Sprintf("/api/group?jwt=%s", token), bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, 10000)
	require.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// Verify field was set
	var confirmed string
	var confirmedBy uint64
	db.Raw("SELECT COALESCE(affiliationconfirmed, ''), COALESCE(affiliationconfirmedby, 0) FROM `groups` WHERE id = ?", groupID).Row().Scan(&confirmed, &confirmedBy)
	assert.NotEmpty(t, confirmed)
	assert.Equal(t, userID, confirmedBy)
}

func TestPatchGroupModSettableFields(t *testing.T) {
	prefix := uniquePrefix("grpw_mod")
	db := database.DBConn
	groupID := CreateTestGroup(t, prefix)
	userID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MODERATOR)

	body, _ := json.Marshal(map[string]interface{}{
		"id":      groupID,
		"tagline": "Test Tagline",
		"region":  "London",
		"onhere":  1,
		"publish": 1,
	})
	req := httptest.NewRequest("PATCH", fmt.Sprintf("/api/group?jwt=%s", token), bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, 10000)
	require.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// Verify fields
	var tagline, region string
	var onhere, publish int
	db.Raw("SELECT COALESCE(tagline, ''), COALESCE(region, ''), onhere, publish FROM `groups` WHERE id = ?", groupID).Row().Scan(&tagline, &region, &onhere, &publish)
	assert.Equal(t, "Test Tagline", tagline)
	assert.Equal(t, "London", region)
	assert.Equal(t, 1, onhere)
	assert.Equal(t, 1, publish)
}

func TestPatchGroupIgnoresOntn(t *testing.T) {
	// Every community is on TrashNothing, so PATCH must not switch ontn off.
	prefix := uniquePrefix("grpw_ontn")
	db := database.DBConn
	groupID := CreateTestGroup(t, prefix)
	db.Exec("UPDATE `groups` SET ontn = 1 WHERE id = ?", groupID)
	userID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MODERATOR)

	body, _ := json.Marshal(map[string]interface{}{
		"id":   groupID,
		"ontn": 0,
	})
	req := httptest.NewRequest("PATCH", fmt.Sprintf("/api/group?jwt=%s", token), bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, 10000)
	require.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var ontn int
	db.Raw("SELECT ontn FROM `groups` WHERE id = ?", groupID).Row().Scan(&ontn)
	assert.Equal(t, 1, ontn)
}

func TestPatchGroupAdminOnlyFields(t *testing.T) {
	prefix := uniquePrefix("grpw_admin")
	db := database.DBConn
	groupID := CreateTestGroup(t, prefix)

	// Admin user - not a member of the group
	adminID := CreateTestUser(t, prefix+"_admin", utils.SYSTEMROLE_ADMIN)
	_, token := CreateTestSession(t, adminID)

	newShort := fmt.Sprintf("NS%d", groupID)
	body, _ := json.Marshal(map[string]interface{}{
		"id":              groupID,
		"lat":             51.5074,
		"lng":             -0.1278,
		"nameshort":       newShort,
		"licenserequired": 0,
	})
	req := httptest.NewRequest("PATCH", fmt.Sprintf("/api/group?jwt=%s", token), bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, 10000)
	require.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// Verify fields
	var lat, lng float64
	var nameshort string
	var licenserequired int
	db.Raw("SELECT COALESCE(lat, 0), COALESCE(lng, 0), nameshort, COALESCE(licenserequired, 0) FROM `groups` WHERE id = ?", groupID).Row().Scan(&lat, &lng, &nameshort, &licenserequired)
	assert.InDelta(t, 51.5074, lat, 0.001)
	assert.InDelta(t, -0.1278, lng, 0.001)
	assert.Equal(t, newShort, nameshort)
	assert.Equal(t, 0, licenserequired)
}

func TestPatchGroupAdminOnlyFieldsDeniedForMod(t *testing.T) {
	prefix := uniquePrefix("grpw_admindeny")
	db := database.DBConn
	groupID := CreateTestGroup(t, prefix)
	userID := CreateTestUser(t, prefix+"_modonly", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MODERATOR)

	// Get current lat
	var origLat float64
	db.Raw("SELECT COALESCE(lat, 0) FROM `groups` WHERE id = ?", groupID).Scan(&origLat)

	body, _ := json.Marshal(map[string]interface{}{
		"id":  groupID,
		"lat": 99.0,
	})
	req := httptest.NewRequest("PATCH", fmt.Sprintf("/api/group?jwt=%s", token), bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, 10000)
	require.NoError(t, err)
	// Should succeed overall but lat should NOT be changed (admin-only field silently ignored)
	assert.Equal(t, 200, resp.StatusCode)

	var newLat float64
	db.Raw("SELECT COALESCE(lat, 0) FROM `groups` WHERE id = ?", groupID).Scan(&newLat)
	assert.Equal(t, origLat, newLat)
}

func TestPatchGroupPolygon(t *testing.T) {
	prefix := uniquePrefix("grpw_poly")
	db := database.DBConn
	groupID := CreateTestGroup(t, prefix)

	adminID := CreateTestUser(t, prefix+"_support", utils.SYSTEMROLE_SUPPORT)
	_, token := CreateTestSession(t, adminID)

	poly := "POLYGON((-0.1 51.5, -0.1 51.6, 0.0 51.6, 0.0 51.5, -0.1 51.5))"
	body, _ := json.Marshal(map[string]interface{}{
		"id":   groupID,
		"poly": poly,
	})
	req := httptest.NewRequest("PATCH", fmt.Sprintf("/api/group?jwt=%s", token), bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, 10000)
	require.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// Verify polygon was set
	var storedPoly string
	db.Raw("SELECT COALESCE(poly, '') FROM `groups` WHERE id = ?", groupID).Scan(&storedPoly)
	assert.Equal(t, poly, storedPoly)
}

func TestPatchGroupSettingsAndRules(t *testing.T) {
	prefix := uniquePrefix("grpw_setrules")
	db := database.DBConn
	groupID := CreateTestGroup(t, prefix)
	userID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MODERATOR)

	settings := map[string]interface{}{
		"duplicates":   7,
		"reposts":      map[string]int{"offer": 3, "wanted": 7},
		"moderated":    0,
		"close":        map[string]int{"offer": 30, "wanted": 14},
	}
	rules := map[string]interface{}{
		"offer": "Rules for offers",
		"wanted": "Rules for wanted",
	}

	body, _ := json.Marshal(map[string]interface{}{
		"id":       groupID,
		"settings": settings,
		"rules":    rules,
	})
	req := httptest.NewRequest("PATCH", fmt.Sprintf("/api/group?jwt=%s", token), bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, 10000)
	require.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// Verify settings and rules stored
	var storedSettings, storedRules string
	db.Raw("SELECT COALESCE(settings, ''), COALESCE(rules, '') FROM `groups` WHERE id = ?", groupID).Row().Scan(&storedSettings, &storedRules)
	assert.NotEmpty(t, storedSettings)
	assert.NotEmpty(t, storedRules)
	assert.Contains(t, storedSettings, "duplicates")
	assert.Contains(t, storedRules, "offer")
}

func TestPatchGroupSettingsLogsAuditEntry(t *testing.T) {
	prefix := uniquePrefix("grpw_setlog")
	db := database.DBConn
	groupID := CreateTestGroup(t, prefix)
	userID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MODERATOR)

	// Clean up any pre-existing log entries for this group
	db.Exec("DELETE FROM logs WHERE groupid = ? AND type = ? AND subtype = ?", groupID, log.LOG_TYPE_GROUP, log.LOG_SUBTYPE_EDIT)

	settings := map[string]interface{}{
		"duplicates": 7,
	}
	body, _ := json.Marshal(map[string]interface{}{
		"id":       groupID,
		"settings": settings,
	})
	req := httptest.NewRequest("PATCH", fmt.Sprintf("/api/group?jwt=%s", token), bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, 10000)
	require.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// Verify that a log entry was created with type='Group', subtype='Edit'
	var logCount int64
	db.Raw("SELECT COUNT(*) FROM logs WHERE type = ? AND subtype = ? AND groupid = ? AND byuser = ? AND text = 'Settings'",
		log.LOG_TYPE_GROUP, log.LOG_SUBTYPE_EDIT,
		groupID, userID).Scan(&logCount)
	assert.Equal(t, int64(1), logCount, "Settings change should create a Group/Edit log entry with text='Settings'")
}

func TestPatchGroupRulesLogsAuditEntry(t *testing.T) {
	prefix := uniquePrefix("grpw_rulelog")
	db := database.DBConn
	groupID := CreateTestGroup(t, prefix)
	userID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MODERATOR)

	// Clean up any pre-existing log entries for this group
	db.Exec("DELETE FROM logs WHERE groupid = ? AND type = ? AND subtype = ?", groupID, log.LOG_TYPE_GROUP, log.LOG_SUBTYPE_EDIT)

	rules := map[string]interface{}{
		"offer": "Rules for offers",
	}
	body, _ := json.Marshal(map[string]interface{}{
		"id":    groupID,
		"rules": rules,
	})
	req := httptest.NewRequest("PATCH", fmt.Sprintf("/api/group?jwt=%s", token), bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, 10000)
	require.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// Verify that a log entry was created with type='Group', subtype='Edit'
	var logCount int64
	db.Raw("SELECT COUNT(*) FROM logs WHERE type = ? AND subtype = ? AND groupid = ? AND byuser = ? AND text = 'Rules'",
		log.LOG_TYPE_GROUP, log.LOG_SUBTYPE_EDIT, groupID, userID).Scan(&logCount)
	assert.Equal(t, int64(1), logCount, "Rules change should create a Group/Edit log entry with text='Rules'")
}

func TestPatchGroupSettingsAndRulesLogsBothEntries(t *testing.T) {
	prefix := uniquePrefix("grpw_bothlog")
	db := database.DBConn
	groupID := CreateTestGroup(t, prefix)
	userID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MODERATOR)

	// Clean up any pre-existing log entries for this group
	db.Exec("DELETE FROM logs WHERE groupid = ? AND type = ? AND subtype = ?", groupID, log.LOG_TYPE_GROUP, log.LOG_SUBTYPE_EDIT)

	body, _ := json.Marshal(map[string]interface{}{
		"id":       groupID,
		"settings": map[string]interface{}{"duplicates": 7},
		"rules":    map[string]interface{}{"offer": "New rules"},
	})
	req := httptest.NewRequest("PATCH", fmt.Sprintf("/api/group?jwt=%s", token), bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, 10000)
	require.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// Both a Settings and Rules log entry should exist
	var settingsLogCount, rulesLogCount int64
	db.Raw("SELECT COUNT(*) FROM logs WHERE type = ? AND subtype = ? AND groupid = ? AND byuser = ? AND text = 'Settings'",
		log.LOG_TYPE_GROUP, log.LOG_SUBTYPE_EDIT,
		groupID, userID).Scan(&settingsLogCount)
	db.Raw("SELECT COUNT(*) FROM logs WHERE type = ? AND subtype = ? AND groupid = ? AND byuser = ? AND text = 'Rules'",
		log.LOG_TYPE_GROUP, log.LOG_SUBTYPE_EDIT, groupID, userID).Scan(&rulesLogCount)
	assert.Equal(t, int64(1), settingsLogCount, "Should have Settings log entry")
	assert.Equal(t, int64(1), rulesLogCount, "Should have Rules log entry")
}

func TestPatchGroupInvalidPolyReturnsError(t *testing.T) {
	prefix := uniquePrefix("grpw_badpoly")
	db := database.DBConn
	groupID := CreateTestGroup(t, prefix)

	adminID := CreateTestUser(t, prefix+"_admin", utils.SYSTEMROLE_ADMIN)
	_, token := CreateTestSession(t, adminID)

	// Self-intersecting polygon (bowtie shape) — invalid geometry
	invalidPoly := "POLYGON((0 0, 10 10, 10 0, 0 10, 0 0))"
	body, _ := json.Marshal(map[string]interface{}{
		"id":   groupID,
		"poly": invalidPoly,
	})
	req := httptest.NewRequest("PATCH", fmt.Sprintf("/api/group?jwt=%s", token), bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, 10000)
	require.NoError(t, err)
	assert.Equal(t, 400, resp.StatusCode, "Invalid poly geometry should return 400")

	// Verify the poly was NOT stored
	var storedPoly string
	db.Raw("SELECT COALESCE(poly, '') FROM `groups` WHERE id = ?", groupID).Scan(&storedPoly)
	assert.Empty(t, storedPoly, "Invalid poly should not be stored in the database")
}

func TestPatchGroupInvalidPolyofficialReturnsError(t *testing.T) {
	prefix := uniquePrefix("grpw_badpolyoff")
	db := database.DBConn
	groupID := CreateTestGroup(t, prefix)

	adminID := CreateTestUser(t, prefix+"_admin", utils.SYSTEMROLE_ADMIN)
	_, token := CreateTestSession(t, adminID)

	// Self-intersecting polygon (bowtie shape) — invalid geometry
	invalidPoly := "POLYGON((0 0, 10 10, 10 0, 0 10, 0 0))"
	body, _ := json.Marshal(map[string]interface{}{
		"id":           groupID,
		"polyofficial": invalidPoly,
	})
	req := httptest.NewRequest("PATCH", fmt.Sprintf("/api/group?jwt=%s", token), bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, 10000)
	require.NoError(t, err)
	assert.Equal(t, 400, resp.StatusCode, "Invalid polyofficial geometry should return 400")

	// Verify the polyofficial was NOT stored
	var storedPoly string
	db.Raw("SELECT COALESCE(polyofficial, '') FROM `groups` WHERE id = ?", groupID).Scan(&storedPoly)
	assert.Empty(t, storedPoly, "Invalid polyofficial should not be stored in the database")
}

func TestPatchGroupInvalidPolyNotWKT(t *testing.T) {
	prefix := uniquePrefix("grpw_notwkt")
	groupID := CreateTestGroup(t, prefix)

	adminID := CreateTestUser(t, prefix+"_admin", utils.SYSTEMROLE_ADMIN)
	_, token := CreateTestSession(t, adminID)

	// Completely invalid WKT — not parseable at all
	body, _ := json.Marshal(map[string]interface{}{
		"id":   groupID,
		"poly": "this is not a polygon",
	})
	req := httptest.NewRequest("PATCH", fmt.Sprintf("/api/group?jwt=%s", token), bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, 10000)
	require.NoError(t, err)
	assert.Equal(t, 400, resp.StatusCode, "Non-WKT poly should return 400")
}

func TestPatchGroupValidPolyStillAccepted(t *testing.T) {
	prefix := uniquePrefix("grpw_goodpoly")
	db := database.DBConn
	groupID := CreateTestGroup(t, prefix)

	adminID := CreateTestUser(t, prefix+"_admin", utils.SYSTEMROLE_ADMIN)
	_, token := CreateTestSession(t, adminID)

	// Valid polygon
	validPoly := "POLYGON((-0.1 51.5, -0.1 51.6, 0.0 51.6, 0.0 51.5, -0.1 51.5))"
	body, _ := json.Marshal(map[string]interface{}{
		"id":   groupID,
		"poly": validPoly,
	})
	req := httptest.NewRequest("PATCH", fmt.Sprintf("/api/group?jwt=%s", token), bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, 10000)
	require.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode, "Valid poly should still be accepted")

	// Verify the poly was stored
	var storedPoly string
	db.Raw("SELECT COALESCE(poly, '') FROM `groups` WHERE id = ?", groupID).Scan(&storedPoly)
	assert.Equal(t, validPoly, storedPoly)
}

func TestPatchGroupSupportCanPatchWithoutMembership(t *testing.T) {
	prefix := uniquePrefix("grpw_support")
	db := database.DBConn
	groupID := CreateTestGroup(t, prefix)

	// Support user, no membership in the group
	supportID := CreateTestUser(t, prefix+"_support", utils.SYSTEMROLE_SUPPORT)
	_, token := CreateTestSession(t, supportID)

	body, _ := json.Marshal(map[string]interface{}{
		"id":      groupID,
		"tagline": "Support set this",
	})
	req := httptest.NewRequest("PATCH", fmt.Sprintf("/api/group?jwt=%s", token), bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, 10000)
	require.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var tagline string
	db.Raw("SELECT COALESCE(tagline, '') FROM `groups` WHERE id = ?", groupID).Scan(&tagline)
	assert.Equal(t, "Support set this", tagline)
}

func TestPatchGroupMicrovolunteeringoptions(t *testing.T) {
	prefix := uniquePrefix("grpmv_opts")
	db := database.DBConn
	groupID := CreateTestGroup(t, prefix)
	userID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MODERATOR)

	opts := map[string]interface{}{
		"approvedmessages": true,
		"wordmatch":        true,
		"photorotate":      false,
	}
	body, _ := json.Marshal(map[string]interface{}{
		"id":                     groupID,
		"microvolunteeringoptions": opts,
	})
	req := httptest.NewRequest("PATCH", fmt.Sprintf("/api/group?jwt=%s", token), bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, 10000)
	require.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// Verify microvolunteeringoptions was saved to the DB
	var stored string
	db.Raw("SELECT COALESCE(microvolunteeringoptions, '') FROM `groups` WHERE id = ?", groupID).Scan(&stored)
	assert.NotEmpty(t, stored, "microvolunteeringoptions should be stored after PATCH")
	assert.Contains(t, stored, "approvedmessages", "stored value should contain approvedmessages key")
	assert.Contains(t, stored, "wordmatch", "stored value should contain wordmatch key")

	// Verify it is returned correctly in GET response
	getResp, _ := getApp().Test(httptest.NewRequest("GET", "/api/group/"+fmt.Sprint(groupID), nil))
	assert.Equal(t, 200, getResp.StatusCode)
	var raw map[string]interface{}
	json2.Unmarshal(rsp(getResp), &raw)
	mvOpts, ok := raw["microvolunteeringoptions"].(map[string]interface{})
	assert.True(t, ok, "microvolunteeringoptions should be a JSON object in GET response")
	assert.Equal(t, true, mvOpts["approvedmessages"])
	assert.Equal(t, true, mvOpts["wordmatch"])
}

func TestTnKeyInfoJSONShape(t *testing.T) {
	// Verify that TnKeyInfo serializes as a nested object with "url" and "expires" fields,
	// matching the TN API response shape that the frontend expects (group.tnkey.url).
	info := group.TnKeyInfo{
		Url:     "https://trashnothing.com/modtools/group-settings/mygroup",
		Expires: "2026-04-16T16:26:27",
	}

	grp := group.Group{
		ID:        12345,
		Nameshort: "TestGroup",
		Tnkey:     &info,
	}

	data, err := json.Marshal(grp)
	require.NoError(t, err)

	// Parse back as generic map to verify shape.
	var raw map[string]interface{}
	err = json.Unmarshal(data, &raw)
	require.NoError(t, err)

	// tnkey must be an object, not a flat string.
	tnkeyRaw, ok := raw["tnkey"]
	require.True(t, ok, "tnkey field must be present in JSON")

	tnkeyObj, ok := tnkeyRaw.(map[string]interface{})
	require.True(t, ok, "tnkey must be a JSON object, not a string")

	assert.Equal(t, "https://trashnothing.com/modtools/group-settings/mygroup", tnkeyObj["url"])
	assert.Equal(t, "2026-04-16T16:26:27", tnkeyObj["expires"])
}

func TestTnKeyInfoOmittedWhenNil(t *testing.T) {
	// When Tnkey is nil (not a moderator, or tnkey not requested), it should be omitted from JSON.
	grp := group.Group{
		ID:        12345,
		Nameshort: "TestGroup",
	}

	data, err := json.Marshal(grp)
	require.NoError(t, err)

	var raw map[string]interface{}
	err = json.Unmarshal(data, &raw)
	require.NoError(t, err)

	_, ok := raw["tnkey"]
	assert.False(t, ok, "tnkey should be omitted when nil")
}

// TestPatchGroupProfileImage verifies that PATCH /group persists the profile image ID,
// and that GET /group returns the correct profile URL using groups.profile (not groupid join).
// Before the fix, PatchGroupRequest had no profile field so the update was silently
// dropped — the group picture "briefly appeared" (upload succeeded) but never stuck.
// A second bug: GET used Preload("GroupProfile") joining on groupid, ignoring groups.profile,
// so even after fixing PATCH the correct image was not returned on GET.
func TestPatchGroupProfileImage(t *testing.T) {
	prefix := uniquePrefix("grpw_profile")
	db := database.DBConn
	groupID := CreateTestGroup(t, prefix)
	userID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MODERATOR)

	// Seed a groups_images row with groupid=NULL (simulating OurUploader without groupid prop).
	// groups.profile stores the groups_images.id directly; GET must resolve by id not by groupid.
	result := db.Exec("INSERT INTO groups_images (groupid, contenttype, archived) VALUES (NULL, 'image/jpeg', 0)")
	require.NoError(t, result.Error)
	var imageID uint64
	db.Raw("SELECT LAST_INSERT_ID()").Scan(&imageID)
	require.NotZero(t, imageID, "seed image must be created")

	body, _ := json.Marshal(map[string]interface{}{
		"id":      groupID,
		"profile": imageID,
	})
	req := httptest.NewRequest("PATCH", fmt.Sprintf("/api/group?jwt=%s", token), bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, 10000)
	require.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var savedProfile uint64
	db.Raw("SELECT COALESCE(profile, 0) FROM `groups` WHERE id = ?", groupID).Scan(&savedProfile)
	assert.Equal(t, imageID, savedProfile, "group profile image ID must be persisted after PATCH")

	// Verify GET /group returns the profile URL derived from groups.profile (not groupid join).
	getReq := httptest.NewRequest("GET", fmt.Sprintf("/api/group/%d?jwt=%s", groupID, token), nil)
	getResp, err := getApp().Test(getReq, 10000)
	require.NoError(t, err)
	assert.Equal(t, 200, getResp.StatusCode)

	var getBody map[string]interface{}
	json.NewDecoder(getResp.Body).Decode(&getBody)
	profileStr, _ := getBody["profile"].(string)
	assert.Contains(t, profileStr, fmt.Sprintf("gimg_%d", imageID), "GET must return profile URL for the specific image ID stored in groups.profile")
}

// TestGetGroup_NullSettingsDefaultsToEmptyObject verifies that a group with a NULL
// settings column in the DB is returned with settings == {} (not null) from the API.
//
// Root cause: GORM leaves json.RawMessage as nil when the DB column is NULL. The
// frontend group store checks !group.settings as "not yet loaded" → a null settings
// field triggers an infinite re-fetch loop and crashes any group.settings.X access.
// Applies to both single-group (GET /group/:id) and batch (GET /group/:id1,:id2) paths.
// Mirrors the same nil-guard already present in user/user.go.
func TestGetGroup_NullSettingsDefaultsToEmptyObject(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("grpnullsettings")
	groupID := CreateTestGroup(t, prefix)

	// Force settings and microvolunteeringoptions to NULL, simulating a group
	// row that was created before those columns existed or that was never updated.
	db.Exec("UPDATE `groups` SET settings = NULL, microvolunteeringoptions = NULL WHERE id = ?", groupID)

	// --- Single group path (GET /group/:id) ---
	resp, err := getApp().Test(httptest.NewRequest("GET", fmt.Sprintf("/api/group/%d", groupID), nil))
	require.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var raw map[string]interface{}
	require.NoError(t, json2.Unmarshal(rsp(resp), &raw))

	// settings must be an object ({}), not null.
	settings, settingsPresent := raw["settings"]
	assert.True(t, settingsPresent, "settings field must be present in response")
	assert.NotNil(t, settings, "settings must not be null — null crashes frontend group.settings.X access and triggers infinite store re-fetch")
	_, isObject := settings.(map[string]interface{})
	assert.True(t, isObject, "settings must be a JSON object ({}), not null or a primitive")

	// microvolunteeringoptions must also be an object, not null.
	mvo, mvoPresent := raw["microvolunteeringoptions"]
	assert.True(t, mvoPresent, "microvolunteeringoptions field must be present in response")
	assert.NotNil(t, mvo, "microvolunteeringoptions must not be null")
	_, mvoIsObject := mvo.(map[string]interface{})
	assert.True(t, mvoIsObject, "microvolunteeringoptions must be a JSON object ({}), not null")

	// --- Batch path (GET /group/:id1,:id2) ---
	group2ID := CreateTestGroup(t, prefix+"_g2")
	db.Exec("UPDATE `groups` SET settings = NULL, microvolunteeringoptions = NULL WHERE id = ?", group2ID)

	batchURL := fmt.Sprintf("/api/group/%d,%d", groupID, group2ID)
	batchResp, err := getApp().Test(httptest.NewRequest("GET", batchURL, nil))
	require.NoError(t, err)
	assert.Equal(t, 200, batchResp.StatusCode)

	var batchGroups []map[string]interface{}
	require.NoError(t, json2.Unmarshal(rsp(batchResp), &batchGroups))
	assert.Equal(t, 2, len(batchGroups))

	for _, g := range batchGroups {
		batchSettings, ok := g["settings"]
		assert.True(t, ok, "batch: settings field must be present")
		assert.NotNil(t, batchSettings, "batch: settings must not be null")
		_, batchIsObject := batchSettings.(map[string]interface{})
		assert.True(t, batchIsObject, "batch: settings must be a JSON object ({})")

		batchMvo, mvoOk := g["microvolunteeringoptions"]
		assert.True(t, mvoOk, "batch: microvolunteeringoptions must be present")
		assert.NotNil(t, batchMvo, "batch: microvolunteeringoptions must not be null")
		_, batchMvoIsObject := batchMvo.(map[string]interface{})
		assert.True(t, batchMvoIsObject, "batch: microvolunteeringoptions must be a JSON object")
	}
}

func TestPatchGroupDescriptionIsCleaned(t *testing.T) {
	prefix := uniquePrefix("grpw_desc")
	db := database.DBConn
	groupID := CreateTestGroup(t, prefix)
	userID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MODERATOR)

	body, _ := json.Marshal(map[string]interface{}{
		"id":          groupID,
		"description": `<p style="color: red">Welcome</p><img src="https://www.example.com/x.png" onerror="alert(1)"><script>alert(2)</script>`,
	})
	req := httptest.NewRequest("PATCH", fmt.Sprintf("/api/group?jwt=%s", token), bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, 10000)
	require.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var stored string
	db.Raw("SELECT COALESCE(description, '') FROM `groups` WHERE id = ?", groupID).Row().Scan(&stored)
	assert.Equal(t, `<p style="color: red">Welcome</p><img src="https://www.example.com/x.png">`, stored)
}

func TestGetGroupDescriptionIsCleaned(t *testing.T) {
	// A description stored before cleaning began, or written straight to the database, is cleaned when read.
	prefix := uniquePrefix("grpr_desc")
	db := database.DBConn
	groupID := CreateTestGroup(t, prefix)
	db.Exec("UPDATE `groups` SET description = ? WHERE id = ?", `<p>Hello</p><img src=x onerror="alert(1)">`, groupID)

	for _, url := range []string{fmt.Sprintf("/api/group/%d", groupID), fmt.Sprintf("/api/group/%d,%d", groupID, groupID)} {
		resp, err := getApp().Test(httptest.NewRequest("GET", url, nil), 10000)
		require.NoError(t, err)
		assert.Equal(t, 200, resp.StatusCode, url)
		raw, _ := io.ReadAll(resp.Body)
		var decoded interface{}
		require.NoError(t, json.Unmarshal(raw, &decoded))
		plain := fmt.Sprint(decoded)
		assert.Contains(t, plain, "<p>Hello</p>", url)
		assert.NotContains(t, plain, "onerror", url)
	}
}
