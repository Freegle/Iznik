package test

import (
	json2 "encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/utils"
	"github.com/stretchr/testify/assert"
)

func createTestSpammer(t *testing.T, userID uint64, collection string, reason string) uint64 {
	db := database.DBConn
	db.Exec("REPLACE INTO spam_users (userid, collection, reason, byuserid) VALUES (?, ?, ?, ?)",
		userID, collection, reason, userID)

	var id uint64
	db.Raw("SELECT id FROM spam_users WHERE userid = ? ORDER BY id DESC LIMIT 1", userID).Scan(&id)
	assert.Greater(t, id, uint64(0))
	return id
}

func TestGetSpammers(t *testing.T) {
	prefix := uniquePrefix("SpamGet")
	groupID := CreateTestGroup(t, prefix)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR) // System-level mod needed for auth.IsSystemMod check
	CreateTestMembership(t, modID, groupID, utils.ROLE_OWNER)
	_, token := CreateTestSession(t, modID)

	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	createTestSpammer(t, targetID, "Spammer", "Test spam reason")

	req := httptest.NewRequest("GET", fmt.Sprintf("/api/modtools/spammers?collection=Spammer&jwt=%s", token), nil)
	resp, _ := getApp().Test(req)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json2.Unmarshal(rsp(resp), &result)
	assert.Equal(t, float64(0), result["ret"])
	assert.Contains(t, result, "spammers")
	assert.Contains(t, result, "context")
}

func TestGetSpammersNotModerator(t *testing.T) {
	prefix := uniquePrefix("SpamNoMod")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)

	req := httptest.NewRequest("GET", fmt.Sprintf("/api/modtools/spammers?jwt=%s", token), nil)
	resp, _ := getApp().Test(req)
	// Non-moderators get empty list (graceful degradation).
	assert.Equal(t, 200, resp.StatusCode)
}

func TestPostSpammer(t *testing.T) {
	prefix := uniquePrefix("SpamPost")
	groupID := CreateTestGroup(t, prefix)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
	CreateTestMembership(t, modID, groupID, utils.ROLE_OWNER)
	_, token := CreateTestSession(t, modID)

	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)

	// A moderator can report as PendingAdd.
	body := fmt.Sprintf(`{"userid":%d,"collection":"PendingAdd","reason":"Looks like spam"}`, targetID)
	req := httptest.NewRequest("POST", fmt.Sprintf("/api/modtools/spammers?jwt=%s", token), strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json2.Unmarshal(rsp(resp), &result)
	assert.Equal(t, float64(0), result["ret"])
	assert.Greater(t, result["id"].(float64), float64(0))
}

func TestPostSpammerAdminOnly(t *testing.T) {
	prefix := uniquePrefix("SpamAdm")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)

	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)

	// Regular user cannot add as Spammer (only PendingAdd).
	body := fmt.Sprintf(`{"userid":%d,"collection":"Spammer","reason":"Spam"}`, targetID)
	req := httptest.NewRequest("POST", fmt.Sprintf("/api/modtools/spammers?jwt=%s", token), strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req)
	assert.Equal(t, 403, resp.StatusCode)
}

func TestPatchSpammer(t *testing.T) {
	prefix := uniquePrefix("SpamPatch")
	adminID := CreateTestUser(t, prefix+"_admin", utils.SYSTEMROLE_ADMIN)
	_, token := CreateTestSession(t, adminID)

	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	spamID := createTestSpammer(t, targetID, "PendingAdd", "Suspicious")

	body := fmt.Sprintf(`{"id":%d,"collection":"Spammer","reason":"Confirmed spam"}`, spamID)
	req := httptest.NewRequest("PATCH", fmt.Sprintf("/api/modtools/spammers?jwt=%s", token), strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json2.Unmarshal(rsp(resp), &result)
	assert.Equal(t, float64(0), result["ret"])
}

func TestPatchSpammerPreservesReporterAndReason(t *testing.T) {
	// V1 parity (Spam::updateSpammer, Discourse #9592): when a moderator Holds
	// (or otherwise PATCHes within non-PENDING_REMOVE states) a spam_users row,
	// the original reporter's byuserid and reason must be preserved. Before the
	// fix, any PATCH overwrote byuserid = myid and reason = req.Reason (which
	// was empty for a Hold action), losing the original reporter's evidence.
	prefix := uniquePrefix("SpamPatchPreserve")
	adminID := CreateTestUser(t, prefix+"_admin", utils.SYSTEMROLE_ADMIN)
	_, token := CreateTestSession(t, adminID)

	reporterID := CreateTestUser(t, prefix+"_reporter", utils.SYSTEMROLE_USER)
	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)

	db := database.DBConn
	db.Exec("REPLACE INTO spam_users (userid, collection, reason, byuserid) VALUES (?, ?, ?, ?)",
		targetID, "PendingAdd", "Original evidence from reporter", reporterID)
	var spamID uint64
	db.Raw("SELECT id FROM spam_users WHERE userid = ? ORDER BY id DESC LIMIT 1", targetID).Scan(&spamID)

	// Hold action: sends collection + heldby, no reason.
	body := fmt.Sprintf(`{"id":%d,"collection":"PendingAdd","heldby":%d}`, spamID, adminID)
	req := httptest.NewRequest("PATCH", fmt.Sprintf("/api/modtools/spammers?jwt=%s", token), strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req)
	assert.Equal(t, 200, resp.StatusCode)

	var row struct {
		Byuserid *uint64
		Reason   string
		Heldby   *uint64
	}
	db.Raw("SELECT byuserid, reason, heldby FROM spam_users WHERE id = ?", spamID).Scan(&row)
	assert.NotNil(t, row.Byuserid, "byuserid must be preserved, not blanked")
	assert.Equal(t, reporterID, *row.Byuserid, "byuserid must remain the original reporter, not the holding mod")
	assert.Equal(t, "Original evidence from reporter", row.Reason, "reason must be preserved when PATCH sends an empty reason")
	assert.NotNil(t, row.Heldby)
	assert.Equal(t, adminID, *row.Heldby)
}

func TestPatchSpammerPendingRemoveTracksRequester(t *testing.T) {
	// V1 parity: moving a confirmed Spammer to PENDING_REMOVE sets byuserid to
	// the mod requesting removal, so the audit trail shows who's asking.
	prefix := uniquePrefix("SpamPatchRemove")
	adminID := CreateTestUser(t, prefix+"_admin", utils.SYSTEMROLE_ADMIN)
	_, token := CreateTestSession(t, adminID)

	originalReporter := CreateTestUser(t, prefix+"_reporter", utils.SYSTEMROLE_USER)
	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)

	db := database.DBConn
	db.Exec("REPLACE INTO spam_users (userid, collection, reason, byuserid) VALUES (?, ?, ?, ?)",
		targetID, "Spammer", "Confirmed bad", originalReporter)
	var spamID uint64
	db.Raw("SELECT id FROM spam_users WHERE userid = ? ORDER BY id DESC LIMIT 1", targetID).Scan(&spamID)

	body := fmt.Sprintf(`{"id":%d,"collection":"PendingRemove","reason":"False positive"}`, spamID)
	req := httptest.NewRequest("PATCH", fmt.Sprintf("/api/modtools/spammers?jwt=%s", token), strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req)
	assert.Equal(t, 200, resp.StatusCode)

	var row struct {
		Byuserid *uint64
		Reason   string
	}
	db.Raw("SELECT byuserid, reason FROM spam_users WHERE id = ?", spamID).Scan(&row)
	assert.NotNil(t, row.Byuserid)
	assert.Equal(t, adminID, *row.Byuserid, "PENDING_REMOVE records the mod requesting removal, not the original reporter")
	assert.Equal(t, "False positive", row.Reason)
}

func TestDeleteSpammer(t *testing.T) {
	prefix := uniquePrefix("SpamDel")
	adminID := CreateTestUser(t, prefix+"_admin", utils.SYSTEMROLE_ADMIN)
	_, token := CreateTestSession(t, adminID)

	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	spamID := createTestSpammer(t, targetID, "Spammer", "Bad actor")

	req := httptest.NewRequest("DELETE", fmt.Sprintf("/api/modtools/spammers?id=%d&jwt=%s", spamID, token), nil)
	resp, _ := getApp().Test(req)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json2.Unmarshal(rsp(resp), &result)
	assert.Equal(t, float64(0), result["ret"])

	// Verify deleted.
	db := database.DBConn
	var count int64
	db.Raw("SELECT COUNT(*) FROM spam_users WHERE id = ?", spamID).Scan(&count)
	assert.Equal(t, int64(0), count)
}

func TestDeleteSpammerJSONBody(t *testing.T) {
	// Frontend sends id in JSON body, not query params.
	prefix := uniquePrefix("SpamDelJ")
	adminID := CreateTestUser(t, prefix+"_admin", utils.SYSTEMROLE_ADMIN)
	_, token := CreateTestSession(t, adminID)

	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	spamID := createTestSpammer(t, targetID, "Spammer", "Bad actor body")

	body := strings.NewReader(fmt.Sprintf(`{"id":%d}`, spamID))
	req := httptest.NewRequest("DELETE", "/api/modtools/spammers?jwt="+token, body)
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req)
	assert.Equal(t, 200, resp.StatusCode)

	db := database.DBConn
	var count int64
	db.Raw("SELECT COUNT(*) FROM spam_users WHERE id = ?", spamID).Scan(&count)
	assert.Equal(t, int64(0), count, "Spammer should be deleted via JSON body")
}

func TestDeleteSpammerNotAdmin(t *testing.T) {
	prefix := uniquePrefix("SpamDelNA")
	groupID := CreateTestGroup(t, prefix)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_OWNER)
	_, token := CreateTestSession(t, modID)

	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	spamID := createTestSpammer(t, targetID, "Spammer", "Test")

	req := httptest.NewRequest("DELETE", fmt.Sprintf("/api/modtools/spammers?id=%d&jwt=%s", spamID, token), nil)
	resp, _ := getApp().Test(req)
	assert.Equal(t, 403, resp.StatusCode)
}

func TestGetSpammersPartnerKey(t *testing.T) {
	prefix := uniquePrefix("SpamPart")
	db := database.DBConn

	// Create a test partner key.
	partnerKey := prefix + "_key"
	db.Exec("INSERT INTO partners_keys (partner, `key`) VALUES (?, ?)", prefix+"_partner", partnerKey)
	defer db.Exec("DELETE FROM partners_keys WHERE partner = ?", prefix+"_partner")

	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	createTestSpammer(t, targetID, "Spammer", "Partner test")

	// Valid partner key should return spammers without a user session.
	req := httptest.NewRequest("GET", fmt.Sprintf("/api/modtools/spammers?partner=%s", partnerKey), nil)
	resp, _ := getApp().Test(req)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json2.Unmarshal(rsp(resp), &result)
	assert.Equal(t, float64(0), result["ret"])
	assert.Contains(t, result, "spammers")
	assert.Contains(t, result, "context")
}

func TestGetSpammersInvalidPartnerKey(t *testing.T) {
	// Invalid partner key should return 403.
	req := httptest.NewRequest("GET", "/api/modtools/spammers?partner=boguskey999", nil)
	resp, _ := getApp().Test(req)
	assert.Equal(t, 403, resp.StatusCode)
}

func TestGetSpammersV2Path(t *testing.T) {
	req := httptest.NewRequest("GET", "/apiv2/modtools/spammers", nil)
	resp, _ := getApp().Test(req)
	assert.Equal(t, 403, resp.StatusCode)
}

// createSpamAdminUser creates a system-level moderator with SpamAdmin permission.
func createSpamAdminUser(t *testing.T, prefix string) (uint64, string) {
	db := database.DBConn
	modID := CreateTestUser(t, prefix, utils.SYSTEMROLE_MODERATOR)
	db.Exec("UPDATE users SET permissions = 'SpamAdmin' WHERE id = ?", modID)
	_, token := CreateTestSession(t, modID)
	return modID, token
}

func TestPatchSpammerHoldBySpamAdmin(t *testing.T) {
	prefix := uniquePrefix("SpamHold")
	modID, token := createSpamAdminUser(t, prefix)

	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	spamID := createTestSpammer(t, targetID, "PendingAdd", "Suspicious")

	// SpamAdmin should be able to hold a PendingAdd entry.
	body := fmt.Sprintf(`{"id":%d,"collection":"PendingAdd","reason":"Suspicious","heldby":%d}`, spamID, modID)
	req := httptest.NewRequest("PATCH", fmt.Sprintf("/api/modtools/spammers?jwt=%s", token), strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json2.Unmarshal(rsp(resp), &result)
	assert.Equal(t, float64(0), result["ret"])

	// Verify heldby was set.
	var heldby *uint64
	db := database.DBConn
	db.Raw("SELECT heldby FROM spam_users WHERE id = ?", spamID).Scan(&heldby)
	assert.NotNil(t, heldby)
	assert.Equal(t, modID, *heldby)
}

func TestPatchSpammerConfirmBySpamAdmin(t *testing.T) {
	prefix := uniquePrefix("SpamConf")
	_, token := createSpamAdminUser(t, prefix)

	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	spamID := createTestSpammer(t, targetID, "PendingAdd", "Suspicious")

	// SpamAdmin should be able to confirm a PendingAdd entry as Spammer.
	body := fmt.Sprintf(`{"id":%d,"collection":"Spammer","reason":"Confirmed spam"}`, spamID)
	req := httptest.NewRequest("PATCH", fmt.Sprintf("/api/modtools/spammers?jwt=%s", token), strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json2.Unmarshal(rsp(resp), &result)
	assert.Equal(t, float64(0), result["ret"])

	// Verify collection updated.
	db := database.DBConn
	var collection string
	db.Raw("SELECT collection FROM spam_users WHERE id = ?", spamID).Scan(&collection)
	assert.Equal(t, "Spammer", collection)
}

func TestDeleteSpammerBySpamAdmin(t *testing.T) {
	prefix := uniquePrefix("SpamDelSA")
	_, token := createSpamAdminUser(t, prefix)

	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	spamID := createTestSpammer(t, targetID, "PendingAdd", "Bad actor")

	req := httptest.NewRequest("DELETE", fmt.Sprintf("/api/modtools/spammers?id=%d&jwt=%s", spamID, token), nil)
	resp, _ := getApp().Test(req)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json2.Unmarshal(rsp(resp), &result)
	assert.Equal(t, float64(0), result["ret"])

	// Verify deleted.
	db := database.DBConn
	var count int64
	db.Raw("SELECT COUNT(*) FROM spam_users WHERE id = ?", spamID).Scan(&count)
	assert.Equal(t, int64(0), count)
}

func TestPostSpammerSafelistBySpamAdmin(t *testing.T) {
	prefix := uniquePrefix("SpamSafe")
	_, token := createSpamAdminUser(t, prefix)

	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)

	// SpamAdmin should be able to add directly as Whitelisted (safelist action).
	body := fmt.Sprintf(`{"userid":%d,"collection":"Whitelisted","reason":"Known good user"}`, targetID)
	req := httptest.NewRequest("POST", fmt.Sprintf("/api/modtools/spammers?jwt=%s", token), strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json2.Unmarshal(rsp(resp), &result)
	assert.Equal(t, float64(0), result["ret"])
	assert.Greater(t, result["id"].(float64), float64(0))

	// Verify collection in DB.
	db := database.DBConn
	var collection string
	db.Raw("SELECT collection FROM spam_users WHERE userid = ? ORDER BY id DESC LIMIT 1", targetID).Scan(&collection)
	assert.Equal(t, "Whitelisted", collection)
}

func TestPatchSpammerModWithoutSpamAdminBlocked(t *testing.T) {
	prefix := uniquePrefix("SpamNoSA")
	// System mod without SpamAdmin permission.
	modID := CreateTestUser(t, prefix, utils.SYSTEMROLE_MODERATOR)
	_, token := CreateTestSession(t, modID)

	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	spamID := createTestSpammer(t, targetID, "PendingAdd", "Suspicious")

	// System mod without SpamAdmin cannot confirm a PendingAdd entry as Spammer.
	body := fmt.Sprintf(`{"id":%d,"collection":"Spammer","reason":"Confirmed spam"}`, spamID)
	req := httptest.NewRequest("PATCH", fmt.Sprintf("/api/modtools/spammers?jwt=%s", token), strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req)
	assert.Equal(t, 403, resp.StatusCode)
}
