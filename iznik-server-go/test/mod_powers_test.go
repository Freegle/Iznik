package test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/microvolunteering"
	"github.com/freegle/iznik-server-go/utils"
	"github.com/stretchr/testify/assert"
)

// modPowersSend sends a JSON body to the API as the given token and returns the status code.
func modPowersSend(t *testing.T, method string, path string, token string, body interface{}) int {
	t.Helper()
	b, _ := json.Marshal(body)
	sep := "?"
	if strings.Contains(path, "?") {
		sep = "&"
	}
	req := httptest.NewRequest(method, path+sep+"jwt="+token, bytes.NewBuffer(b))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	return resp.StatusCode
}

// --- Removing a moderator through a standard message, and unsubscribing, drop the Moderator system role.

func TestModPowersDeleteApprovedMemberDropsModeratorRole(t *testing.T) {
	for _, action := range []string{"Delete Approved Member", "Ban"} {
		prefix := uniquePrefix("mp_rm")
		groupID := CreateTestGroup(t, prefix)
		ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_MODERATOR)
		CreateTestMembership(t, ownerID, groupID, utils.ROLE_OWNER)
		modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
		CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
		_, token := CreateTestSession(t, ownerID)

		code := modPowersSend(t, "POST", "/api/memberships", token, map[string]interface{}{
			"action": action, "userid": modID, "groupid": groupID,
		})
		assert.Equal(t, 200, code, action)
		assert.Equal(t, utils.SYSTEMROLE_USER, readSystemrole(modID), "%s of their only community leaves them an ordinary member", action)
	}
}

func TestModPowersDeleteApprovedMemberKeepsRoleElsewhere(t *testing.T) {
	prefix := uniquePrefix("mp_rmkeep")
	groupID := CreateTestGroup(t, prefix)
	otherID := CreateTestGroup(t, prefix+"_other")
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_MODERATOR)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_OWNER)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	CreateTestMembership(t, modID, otherID, utils.ROLE_MODERATOR)
	_, token := CreateTestSession(t, ownerID)

	code := modPowersSend(t, "POST", "/api/memberships", token, map[string]interface{}{
		"action": "Delete Approved Member", "userid": modID, "groupid": groupID,
	})
	assert.Equal(t, 200, code)
	assert.Equal(t, utils.SYSTEMROLE_MODERATOR, readSystemrole(modID))
}

func TestModPowersSelfUnsubscribeDropsModeratorRole(t *testing.T) {
	prefix := uniquePrefix("mp_unsub")
	groupID := CreateTestGroup(t, prefix)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, token := CreateTestSession(t, modID)

	code := modPowersSend(t, "POST", "/api/user", token, map[string]interface{}{"id": modID, "action": "Unsubscribe"})
	assert.Equal(t, 200, code, "a moderator may still unsubscribe themselves")
	assert.Equal(t, utils.SYSTEMROLE_USER, readSystemrole(modID))
}

// --- A moderator's report only skips the quorum for a post on their own community.

func TestModPowersReportOfPostElsewhereCountsOnce(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("mp_rep")
	poster := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	theirs := CreateTestGroup(t, prefix+"_theirs")
	mine := CreateTestGroup(t, prefix+"_mine")
	mod := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
	CreateTestMembership(t, mod, mine, utils.ROLE_MODERATOR)
	msgid := CreateTestMessage(t, poster, theirs, "OFFER: mp report", 51.5, -0.1)

	microvolunteering.RecordReportVerdict(db, mod, msgid, mine, "not ok")

	assert.Equal(t, utils.COLLECTION_APPROVED, collectionOf(msgid, theirs), "a post that is not on the moderator's community needs the quorum")
	var n int64
	db.Raw("SELECT COUNT(*) FROM microactions WHERE msgid = ? AND userid = ? AND result = 'Reject'", msgid, mod).Scan(&n)
	assert.Equal(t, int64(1), n, "the report still counts as one ordinary verdict")
}

func TestModPowersReportOnOwnCommunityNamesTheModerator(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("mp_repown")
	poster := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	groupID := CreateTestGroup(t, prefix)
	mod := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
	CreateTestMembership(t, mod, groupID, utils.ROLE_MODERATOR)
	msgid := CreateTestMessage(t, poster, groupID, "OFFER: mp report own", 51.5, -0.1)

	microvolunteering.RecordReportVerdict(db, mod, msgid, groupID, "not ok")

	assert.Equal(t, utils.COLLECTION_PENDING, collectionOf(msgid, groupID))
	var n int64
	db.Raw("SELECT COUNT(*) FROM logs WHERE msgid = ? AND groupid = ? AND subtype = 'Hold' AND byuser = ?", msgid, groupID, mod).Scan(&n)
	assert.Equal(t, int64(1), n, "the log says which moderator sent it back")
}

// --- A moderator can only choose a config they can already see.

func TestModPowersMembershipConfigMustBeVisible(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("mp_cfg")
	groupID := CreateTestGroup(t, prefix)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, token := CreateTestSession(t, modID)

	// Another team's config, used only on their own community.
	otherGroup := CreateTestGroup(t, prefix+"_other")
	otherMod := CreateTestUser(t, prefix+"_othermod", utils.SYSTEMROLE_MODERATOR)
	CreateTestMembership(t, otherMod, otherGroup, utils.ROLE_MODERATOR)
	theirCfg := createTestModConfig(t, prefix+"_theirs", otherMod)
	db.Exec("UPDATE memberships SET configid = ? WHERE userid = ? AND groupid = ?", theirCfg, otherMod, otherGroup)

	code := modPowersSend(t, "PATCH", "/api/memberships", token, map[string]interface{}{"groupid": groupID, "configid": theirCfg})
	assert.Equal(t, 403, code)
	code = modPowersSend(t, "PATCH", "/api/memberships", token, map[string]interface{}{
		"userid": modID, "groupid": groupID, "settings": map[string]interface{}{"active": 1, "configid": theirCfg},
	})
	assert.Equal(t, 403, code)

	var cfg *uint64
	db.Raw("SELECT configid FROM memberships WHERE userid = ? AND groupid = ?", modID, groupID).Scan(&cfg)
	assert.True(t, cfg == nil || *cfg != theirCfg, "their config is not attached")

	// A config shared by a co-moderator of the same community can be chosen, as now.
	coMod := CreateTestUser(t, prefix+"_comod", utils.SYSTEMROLE_MODERATOR)
	CreateTestMembership(t, coMod, groupID, utils.ROLE_MODERATOR)
	sharedCfg := createTestModConfig(t, prefix+"_shared", coMod)
	db.Exec("UPDATE memberships SET configid = ? WHERE userid = ? AND groupid = ?", sharedCfg, coMod, groupID)
	code = modPowersSend(t, "PATCH", "/api/memberships", token, map[string]interface{}{"groupid": groupID, "configid": sharedCfg})
	assert.Equal(t, 200, code)
}

// --- A default config is changed only by its creator, Support or Admin.

func TestModPowersDefaultConfigOnlyCreatorOrSupport(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("mp_defcfg")
	creator := CreateTestUser(t, prefix+"_creator", utils.SYSTEMROLE_MODERATOR)
	cfgID := createTestDefaultModConfig(t, prefix+"_cfg", creator)

	groupID := CreateTestGroup(t, prefix)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	code := modPowersSend(t, "PATCH", "/api/modtools/modconfig", modToken, map[string]interface{}{"id": cfgID, "ccrejectaddr": "someone@example.com"})
	assert.Equal(t, 403, code)
	var addr string
	db.Raw("SELECT ccrejectaddr FROM mod_configs WHERE id = ?", cfgID).Scan(&addr)
	assert.Equal(t, "", addr)

	CreateTestMembership(t, creator, groupID, utils.ROLE_MODERATOR)
	_, creatorToken := CreateTestSession(t, creator)
	assert.Equal(t, 200, modPowersSend(t, "PATCH", "/api/modtools/modconfig", creatorToken, map[string]interface{}{"id": cfgID, "fromname": "Groupname Moderators"}))

	support := CreateTestUser(t, prefix+"_support", utils.SYSTEMROLE_SUPPORT)
	_, supportToken := CreateTestSession(t, support)
	assert.Equal(t, 200, modPowersSend(t, "PATCH", "/api/modtools/modconfig", supportToken, map[string]interface{}{"id": cfgID, "fromname": "Groupname Volunteers"}))
}

// --- Group settings must be JSON the database accepts.

func TestModPowersPatchGroupRefusesUnreadableSettings(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("mp_gset")
	groupID := CreateTestGroup(t, prefix)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
	CreateTestMembership(t, modID, groupID, utils.ROLE_OWNER)
	_, token := CreateTestSession(t, modID)

	req := httptest.NewRequest("PATCH", "/api/group?jwt="+token,
		strings.NewReader(fmt.Sprintf(`{"id":%d,"settings":{"showjoin":1e999}}`, groupID)))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req, -1)
	assert.Equal(t, 400, resp.StatusCode)

	var settings string
	db.Raw("SELECT COALESCE(settings, '') FROM `groups` WHERE id = ?", groupID).Scan(&settings)
	assert.NotContains(t, settings, "1e999")

	// Ordinary settings still save.
	assert.Equal(t, 200, modPowersSend(t, "PATCH", "/api/group", token, map[string]interface{}{"id": groupID, "settings": map[string]interface{}{"showjoin": 1}}))
	db.Raw("SELECT COALESCE(settings, '') FROM `groups` WHERE id = ?", groupID).Scan(&settings)
	assert.Contains(t, settings, "showjoin")
}

// --- A moderator cannot change canmerge for someone else, nor settings of Support or Admin.

func TestModPowersModeratorCannotChangeCanmerge(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("mp_canmerge")
	groupID := CreateTestGroup(t, prefix)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, token := CreateTestSession(t, modID)
	member := CreateTestUser(t, prefix+"_member", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, member, groupID, utils.ROLE_MEMBER)
	db.Exec("UPDATE users SET settings = '{\"canmerge\": false}' WHERE id = ?", member)

	code := modPowersSend(t, "PATCH", "/api/user", token, map[string]interface{}{
		"id": member, "settings": map[string]interface{}{"canmerge": true, "notificationmails": false},
	})
	assert.Equal(t, 200, code, "the other settings a moderator changes still save")

	var settings string
	db.Raw("SELECT settings FROM users WHERE id = ?", member).Scan(&settings)
	var s map[string]interface{}
	json.Unmarshal([]byte(settings), &s)
	assert.Equal(t, false, s["canmerge"], "the member's choice stands")
	assert.Equal(t, false, s["notificationmails"])

	// The member can still change it themselves.
	_, memberToken := CreateTestSession(t, member)
	assert.Equal(t, 200, modPowersSend(t, "PATCH", "/api/user", memberToken, map[string]interface{}{"settings": map[string]interface{}{"canmerge": true}}))
	db.Raw("SELECT settings FROM users WHERE id = ?", member).Scan(&settings)
	json.Unmarshal([]byte(settings), &s)
	assert.Equal(t, true, s["canmerge"])
}

func TestModPowersModeratorCannotChangeSupportSettings(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("mp_supset")
	groupID := CreateTestGroup(t, prefix)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, token := CreateTestSession(t, modID)
	support := CreateTestUser(t, prefix+"_support", utils.SYSTEMROLE_SUPPORT)
	CreateTestMembership(t, support, groupID, utils.ROLE_MEMBER)

	code := modPowersSend(t, "PATCH", "/api/user", token, map[string]interface{}{
		"id": support, "settings": map[string]interface{}{"notificationmails": false},
	})
	assert.Equal(t, 403, code)
	var settings *string
	db.Raw("SELECT settings FROM users WHERE id = ?", support).Scan(&settings)
	assert.True(t, settings == nil || !strings.Contains(*settings, "notificationmails"))
}

// --- Support cannot erase a Support or Admin account; Admin can.

func TestModPowersSupportCannotPurgeSupportOrAdmin(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("mp_purge")
	support := CreateTestUser(t, prefix+"_support", utils.SYSTEMROLE_SUPPORT)
	_, supportToken := CreateTestSession(t, support)
	admin := CreateTestUser(t, prefix+"_admin", utils.SYSTEMROLE_ADMIN)
	_, adminToken := CreateTestSession(t, admin)
	otherSupport := CreateTestUser(t, prefix+"_support2", utils.SYSTEMROLE_SUPPORT)
	exMod := CreateTestUser(t, prefix+"_exmod", utils.SYSTEMROLE_MODERATOR)

	queued := func(id uint64) int64 {
		var n int64
		db.Raw("SELECT COUNT(*) FROM background_tasks WHERE task_type = 'user_forget' AND JSON_EXTRACT(data, '$.user_id') = ?", id).Scan(&n)
		return n
	}

	assert.Equal(t, 403, modPowersSend(t, "DELETE", "/api/user", supportToken, map[string]interface{}{"id": admin}))
	assert.Equal(t, 403, modPowersSend(t, "DELETE", "/api/user", supportToken, map[string]interface{}{"id": otherSupport}))
	assert.Equal(t, int64(0), queued(admin))
	assert.Equal(t, int64(0), queued(otherSupport))

	// A former moderator with no community is still Support's ordinary work.
	assert.Equal(t, 200, modPowersSend(t, "DELETE", "/api/user", supportToken, map[string]interface{}{"id": exMod}))
	assert.Equal(t, int64(1), queued(exMod))

	// Admin may still remove anybody.
	assert.Equal(t, 200, modPowersSend(t, "DELETE", "/api/user", adminToken, map[string]interface{}{"id": otherSupport}))
	assert.Equal(t, int64(1), queued(otherSupport))
}

// --- A moderator mails someone who has something to do with their community.

func TestModPowersLeaveMessageNeedsATieToTheCommunity(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("mp_leave")
	groupID := CreateTestGroup(t, prefix)
	elsewhere := CreateTestGroup(t, prefix+"_elsewhere")
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, token := CreateTestSession(t, modID)

	mail := func(userid uint64) int {
		return modPowersSend(t, "POST", "/api/memberships", token, map[string]interface{}{
			"action": "Leave Approved Member", "userid": userid, "groupid": groupID, "subject": "Hello", "body": "A note",
		})
	}
	queued := func(userid uint64) int64 {
		var n int64
		db.Raw("SELECT COUNT(*) FROM background_tasks WHERE task_type = 'email_mod_stdmsg' AND JSON_EXTRACT(data, '$.userid') = ?", userid).Scan(&n)
		return n
	}

	stranger := CreateTestUser(t, prefix+"_stranger", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, stranger, elsewhere, utils.ROLE_MEMBER)
	assert.Equal(t, 403, mail(stranger))
	assert.Equal(t, int64(0), queued(stranger))

	formerMember := CreateTestUser(t, prefix+"_former", utils.SYSTEMROLE_USER)
	db.Exec("INSERT INTO memberships_history (userid, groupid, collection) VALUES (?, ?, 'Approved')", formerMember, groupID)
	assert.Equal(t, 200, mail(formerMember))

	banned := CreateTestUser(t, prefix+"_banned", utils.SYSTEMROLE_USER)
	db.Exec("INSERT INTO users_banned (userid, groupid, byuser) VALUES (?, ?, ?)", banned, groupID, modID)
	assert.Equal(t, 200, mail(banned))

	chatter := CreateTestUser(t, prefix+"_chatter", utils.SYSTEMROLE_USER)
	CreateTestChatRoom(t, chatter, nil, &groupID, "User2Mod")
	assert.Equal(t, 200, mail(chatter))

	poster := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	CreateTestMessage(t, poster, groupID, "OFFER: mp leave", 51.5, -0.1)
	assert.Equal(t, 200, mail(poster))

	pending := CreateTestUser(t, prefix+"_pending", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, pending, groupID, utils.ROLE_MEMBER)
	db.Exec("UPDATE memberships SET collection = 'Pending' WHERE userid = ? AND groupid = ?", pending, groupID)
	assert.Equal(t, 200, mail(pending))

	// Support and Admin always may.
	support := CreateTestUser(t, prefix+"_support", utils.SYSTEMROLE_SUPPORT)
	_, supportToken := CreateTestSession(t, support)
	assert.Equal(t, 200, modPowersSend(t, "POST", "/api/memberships", supportToken, map[string]interface{}{
		"action": "Leave Member", "userid": stranger, "groupid": groupID, "subject": "Hello", "body": "A note",
	}))
}

// --- Map areas: a moderator draws areas up to a size, and edits areas only.

const mpSmallArea = "POLYGON((-3.21 55.94, -3.21 55.97, -3.18 55.97, -3.18 55.94, -3.21 55.94))"
const mpHugeArea = "POLYGON((-5 50, -5 55, 1 55, 1 50, -5 50))"

func mpCreateArea(t *testing.T, token string, name string, polygon string) (int, uint64) {
	t.Helper()
	b, _ := json.Marshal(map[string]interface{}{"name": name, "polygon": polygon})
	req := httptest.NewRequest("PUT", "/api/locations?jwt="+token, bytes.NewBuffer(b))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req, -1)
	var result map[string]interface{}
	json.Unmarshal(rsp(resp), &result)
	id, _ := result["id"].(float64)
	if id > 0 {
		t.Cleanup(func() {
			database.DBConn.Exec("DELETE FROM locations_spatial WHERE locationid = ?", uint64(id))
			database.DBConn.Exec("DELETE FROM locations WHERE id = ?", uint64(id))
		})
	}
	return resp.StatusCode, uint64(id)
}

func TestModPowersAreaSizeLimitForModerators(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("mp_area")
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)
	support := CreateTestUser(t, prefix+"_support", utils.SYSTEMROLE_SUPPORT)
	_, supportToken := CreateTestSession(t, support)

	code, _ := mpCreateArea(t, modToken, prefix+" huge", mpHugeArea)
	assert.Equal(t, 400, code)
	var n int64
	db.Raw("SELECT COUNT(*) FROM locations WHERE name = ?", prefix+" huge").Scan(&n)
	assert.Equal(t, int64(0), n)

	code, smallID := mpCreateArea(t, modToken, prefix+" small", mpSmallArea)
	assert.Equal(t, 200, code)

	// Growing an area past the limit is refused too.
	assert.Equal(t, 400, modPowersSend(t, "PATCH", "/api/locations", modToken, map[string]interface{}{"id": smallID, "polygon": mpHugeArea}))

	// Support has no limit.
	code, bigID := mpCreateArea(t, supportToken, prefix+" big", mpHugeArea)
	assert.Equal(t, 200, code)

	// An area that is already bigger can still be renamed by a moderator.
	assert.Equal(t, 200, modPowersSend(t, "PATCH", "/api/locations", modToken, map[string]interface{}{"id": bigID, "name": prefix + " renamed"}))
	var name string
	db.Raw("SELECT name FROM locations WHERE id = ?", bigID).Scan(&name)
	assert.Equal(t, prefix+" renamed", name)

	// ModTools sends the unchanged polygon with the new name, which must also work.
	assert.Equal(t, 200, modPowersSend(t, "PATCH", "/api/locations", modToken, map[string]interface{}{"id": bigID, "name": prefix + " renamed again", "polygon": mpHugeArea}))
	db.Raw("SELECT name FROM locations WHERE id = ?", bigID).Scan(&name)
	assert.Equal(t, prefix+" renamed again", name)
}

func TestModPowersModeratorEditsAreasOnly(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("mp_pc")
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)
	support := CreateTestUser(t, prefix+"_support", utils.SYSTEMROLE_SUPPORT)
	_, supportToken := CreateTestSession(t, support)

	name := "ZZ9 " + prefix
	db.Exec("INSERT INTO locations (name, type, canon, popularity, geometry) VALUES (?, 'Postcode', ?, 0, ST_GeomFromText('POINT(-3.2 55.95)', ?))",
		name, strings.ToLower(name), utils.SRID)
	var pcID uint64
	db.Raw("SELECT id FROM locations WHERE name = ? ORDER BY id DESC LIMIT 1", name).Scan(&pcID)
	t.Cleanup(func() {
		db.Exec("DELETE FROM locations_spatial WHERE locationid = ?", pcID)
		db.Exec("DELETE FROM locations WHERE id = ?", pcID)
	})

	assert.Equal(t, 403, modPowersSend(t, "PATCH", "/api/locations", modToken, map[string]interface{}{"id": pcID, "polygon": mpSmallArea}))
	assert.Equal(t, 403, modPowersSend(t, "PATCH", "/api/locations", modToken, map[string]interface{}{"id": pcID, "name": "Elsewhere"}))
	var typ, got string
	db.Raw("SELECT type, name FROM locations WHERE id = ?", pcID).Row().Scan(&typ, &got)
	assert.Equal(t, "Postcode", typ)
	assert.Equal(t, name, got)

	// Support may.
	assert.Equal(t, 200, modPowersSend(t, "PATCH", "/api/locations", supportToken, map[string]interface{}{"id": pcID, "name": name + " b"}))

	// A moderator still edits an area anywhere.
	_, areaID := mpCreateArea(t, supportToken, prefix+" area", mpSmallArea)
	assert.Equal(t, 200, modPowersSend(t, "PATCH", "/api/locations", modToken, map[string]interface{}{"id": areaID, "name": prefix + " area b"}))
}
