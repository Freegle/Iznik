package test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/freegle/iznik-server-go/addedorigin"
	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/message"
	"github.com/freegle/iznik-server-go/utils"
	"github.com/gofiber/fiber/v2"
	"github.com/stretchr/testify/assert"
)

func TestPutMembershipsNotLoggedIn(t *testing.T) {
	body := map[string]interface{}{"groupid": 1}
	bodyBytes, _ := json.Marshal(body)
	req := httptest.NewRequest("PUT", "/api/memberships", bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req)
	assert.Equal(t, 401, resp.StatusCode)
}

func TestPutMembershipsJoinGroup(t *testing.T) {
	prefix := uniquePrefix("mem_join")
	db := database.DBConn

	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)
	groupID := CreateTestGroup(t, prefix)

	// Join the group.
	body := map[string]interface{}{
		"userid":  userID,
		"groupid": groupID,
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/memberships?jwt=%s", token)
	req := httptest.NewRequest("PUT", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	assert.Equal(t, float64(0), result["ret"])
	assert.Equal(t, "Approved", result["addedto"])

	// Verify membership exists in DB.
	var count int64
	db.Raw("SELECT COUNT(*) FROM memberships WHERE userid = ? AND groupid = ? AND collection = 'Approved'",
		userID, groupID).Scan(&count)
	assert.Equal(t, int64(1), count)

	// Verify a Joined log entry was created.
	var logCount int64
	db.Raw("SELECT COUNT(*) FROM logs WHERE type = 'Group' AND subtype = 'Joined' AND groupid = ? AND user = ?",
		groupID, userID).Scan(&logCount)
	assert.Equal(t, int64(1), logCount, "PUT /memberships should log a Joined event")
}

// TestPutMembershipsJoinGroupQueuesWelcome verifies that a new JWT-authed join
// inserts a memberships_history row with processingrequired=1, which is what
// the Laravel batch (memberships:process) picks up to send the per-group
// welcome email, run spam checks, and apply review flags.
//
// Regression: between the memberships_processing cron's PHP→Laravel migration
// (2026-05-08) and the membership.go fix (2026-05-16), addMemberToGroup
// inserted into memberships but not memberships_history, so the cron found
// 0 rows every minute and no group welcomes went out for ~8 days.
func TestPutMembershipsJoinGroupQueuesWelcome(t *testing.T) {
	prefix := uniquePrefix("mem_join_welcome")
	db := database.DBConn

	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)
	groupID := CreateTestGroup(t, prefix)

	body := map[string]interface{}{
		"userid":  userID,
		"groupid": groupID,
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/memberships?jwt=%s", token)
	req := httptest.NewRequest("PUT", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// memberships_history row exists with processingrequired=1.
	var pendingCount int64
	db.Raw("SELECT COUNT(*) FROM memberships_history WHERE userid = ? AND groupid = ? AND collection = 'Approved' AND processingrequired = 1",
		userID, groupID).Scan(&pendingCount)
	assert.Equal(t, int64(1), pendingCount, "join must queue a memberships_history row with processingrequired=1 so the batch sends the welcome email")
}

func TestPutMembershipsGoBannedCannotRejoin(t *testing.T) {
	// Regression: banned member should not be able to rejoin via PUT /memberships.
	// V1 approach: ban is stored in users_banned only (no memberships row).
	prefix := uniquePrefix("mem_gobanned")
	db := database.DBConn

	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)
	groupID := CreateTestGroup(t, prefix)
	createBannedMember(t, userID, groupID)

	body := map[string]interface{}{
		"userid":  userID,
		"groupid": groupID,
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/memberships?jwt=%s", token)
	req := httptest.NewRequest("PUT", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	// Discourse #9961: a banned join must be a real failure, not a fake "Success"
	// that silently drops the request with nothing for a moderator to find.
	assert.Equal(t, 403, resp.StatusCode, "Banned member rejoin should fail, not fake-succeed")

	// Verify user is NOT added to Approved membership.
	var approvedCount int64
	db.Raw("SELECT COUNT(*) FROM memberships WHERE userid = ? AND groupid = ? AND collection = 'Approved'",
		userID, groupID).Scan(&approvedCount)
	assert.Equal(t, int64(0), approvedCount, "Banned member should not be added to Approved")

	// Verify users_banned record still exists.
	var bannedCount int64
	db.Raw("SELECT COUNT(*) FROM users_banned WHERE userid = ? AND groupid = ?",
		userID, groupID).Scan(&bannedCount)
	assert.Equal(t, int64(1), bannedCount, "users_banned record should remain after failed rejoin")
}

func TestPutMembershipsV1BannedCannotRejoin(t *testing.T) {
	// Regression: V1-style ban stores only in users_banned (no memberships row).
	// Bug: PutMemberships did not check users_banned, so V1-banned users could freely rejoin.
	prefix := uniquePrefix("mem_v1banned")
	db := database.DBConn

	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)
	groupID := CreateTestGroup(t, prefix)

	// V1-style ban: add to users_banned only, no memberships row.
	result := db.Exec("INSERT INTO users_banned (userid, groupid, byuser) VALUES (?, ?, ?)",
		userID, groupID, userID)
	if result.Error != nil {
		t.Fatalf("ERROR: Failed to insert users_banned: %v", result.Error)
	}

	body := map[string]interface{}{
		"userid":  userID,
		"groupid": groupID,
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/memberships?jwt=%s", token)
	req := httptest.NewRequest("PUT", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	// Discourse #9961: banned rejoin is a real failure, not a fake "Success".
	assert.Equal(t, 403, resp.StatusCode, "V1-banned member rejoin should fail, not fake-succeed")

	// Verify user is NOT added to Approved membership.
	var approvedCount int64
	db.Raw("SELECT COUNT(*) FROM memberships WHERE userid = ? AND groupid = ? AND collection = 'Approved'",
		userID, groupID).Scan(&approvedCount)
	assert.Equal(t, int64(0), approvedCount, "V1-banned member should not be added to Approved")
}

func TestPutMembershipsAlreadyMember(t *testing.T) {
	prefix := uniquePrefix("mem_already")

	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)

	// Join again - should succeed (idempotent).
	body := map[string]interface{}{
		"userid":  userID,
		"groupid": groupID,
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/memberships?jwt=%s", token)
	req := httptest.NewRequest("PUT", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)
}

func TestPutMembershipsGroupNotFound(t *testing.T) {
	prefix := uniquePrefix("mem_nogrp")

	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)

	body := map[string]interface{}{
		"userid":  userID,
		"groupid": 999999999,
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/memberships?jwt=%s", token)
	req := httptest.NewRequest("PUT", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 404, resp.StatusCode)
}

func TestPutMembershipsCannotAddOther(t *testing.T) {
	prefix := uniquePrefix("mem_other")

	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	otherID := CreateTestUser(t, prefix+"_other", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)
	groupID := CreateTestGroup(t, prefix)

	body := map[string]interface{}{
		"userid":  otherID,
		"groupid": groupID,
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/memberships?jwt=%s", token)
	req := httptest.NewRequest("PUT", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 403, resp.StatusCode)
}

func TestDeleteMembershipsNotLoggedIn(t *testing.T) {
	body := map[string]interface{}{"groupid": 1}
	bodyBytes, _ := json.Marshal(body)
	req := httptest.NewRequest("DELETE", "/api/memberships", bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req)
	assert.Equal(t, 401, resp.StatusCode)
}

func TestDeleteMembershipsLeaveGroup(t *testing.T) {
	prefix := uniquePrefix("mem_leave")
	db := database.DBConn

	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)

	// Leave the group.
	body := map[string]interface{}{
		"userid":  userID,
		"groupid": groupID,
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/memberships?jwt=%s", token)
	req := httptest.NewRequest("DELETE", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	assert.Equal(t, float64(0), result["ret"])

	// Verify membership is gone.
	var count int64
	db.Raw("SELECT COUNT(*) FROM memberships WHERE userid = ? AND groupid = ? AND collection = 'Approved'",
		userID, groupID).Scan(&count)
	assert.Equal(t, int64(0), count)

	// V1 parity: User::removeMembership logs Group/Left whenever the DELETE
	// affects rows. Without this log, moderator audit views (which query
	// type=Group/subtype=Left) lose every voluntary leave.
	leftLog := findLog(db, "Group", "Left", userID)
	assert.NotNil(t, leftLog, "self-leave must log Group/Left so audit/stats can see it")
	if leftLog != nil {
		assert.Equal(t, groupID, *leftLog.Groupid)
	}
}

// An Owner or Moderator cannot drop their own role by leaving: the membership is one
// they hold by choice, and a self-leave threw it away with no warning (Discourse 10148,
// an owner "de-rippling" herself out of the groups she ran came back as a plain member).
func TestDeleteMembershipsSelfLeaveRefusedForModeratorRoles(t *testing.T) {
	db := database.DBConn

	for _, role := range []string{utils.ROLE_OWNER, utils.ROLE_MODERATOR} {
		prefix := uniquePrefix("mem_selfleave_" + role)
		userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
		_, token := CreateTestSession(t, userID)
		groupID := CreateTestGroup(t, prefix)
		CreateTestMembership(t, userID, groupID, role)

		body := map[string]interface{}{"userid": userID, "groupid": groupID}
		bodyBytes, _ := json.Marshal(body)
		req := httptest.NewRequest("DELETE", fmt.Sprintf("/api/memberships?jwt=%s", token), bytes.NewBuffer(bodyBytes))
		req.Header.Set("Content-Type", "application/json")
		resp, err := getApp().Test(req)
		assert.NoError(t, err)
		assert.Equal(t, 403, resp.StatusCode, role+" self-leave must be refused")

		// The refusal has to tell a moderator how to get out: they can change their own role
		// to Member in ModTools (Discourse 10242, "Hotel California for mods").
		rawBody, _ := io.ReadAll(resp.Body)
		msg := string(rawBody)
		assert.Contains(t, msg, "change your own role to Member first", role+" refusal must say how to leave")
		assert.NotContains(t, msg, "Ask another owner to change your role first")

		var stillRole string
		db.Raw("SELECT role FROM memberships WHERE userid = ? AND groupid = ? AND collection = 'Approved'",
			userID, groupID).Scan(&stillRole)
		assert.Equal(t, role, stillRole, role+" membership must survive a refused self-leave")

		assert.Nil(t, findLog(db, "Group", "Left", userID), "a refused self-leave must not log Group/Left")
	}
}

// A membership that rippling created (rippled = 1) is the member's to drop whatever it
// says: that is how a poster stops a rippled post reaching a group. Only chosen
// moderator roles are protected.
func TestDeleteMembershipsSelfLeaveAllowedForRippledRow(t *testing.T) {
	prefix := uniquePrefix("mem_selfleave_rippled")
	db := database.DBConn

	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)
	groupID := CreateTestGroup(t, prefix)
	membershipID := CreateTestMembership(t, userID, groupID, utils.ROLE_MODERATOR)
	db.Exec("UPDATE memberships SET rippled = 1 WHERE id = ?", membershipID)

	body := map[string]interface{}{"userid": userID, "groupid": groupID}
	bodyBytes, _ := json.Marshal(body)
	req := httptest.NewRequest("DELETE", fmt.Sprintf("/api/memberships?jwt=%s", token), bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var count int64
	db.Raw("SELECT COUNT(*) FROM memberships WHERE userid = ? AND groupid = ? AND collection = 'Approved'",
		userID, groupID).Scan(&count)
	assert.Equal(t, int64(0), count, "a rippling-created membership can always be left")
}

func TestDeleteMembershipsNotMember(t *testing.T) {
	prefix := uniquePrefix("mem_notmem")

	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)
	groupID := CreateTestGroup(t, prefix)

	// Leave a group we're not in - should succeed (idempotent).
	body := map[string]interface{}{
		"userid":  userID,
		"groupid": groupID,
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/memberships?jwt=%s", token)
	req := httptest.NewRequest("DELETE", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)
}

func TestDeleteMembershipsCannotRemoveOther(t *testing.T) {
	prefix := uniquePrefix("mem_rmoth")

	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	otherID := CreateTestUser(t, prefix+"_other", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, otherID, groupID, utils.ROLE_MEMBER)

	body := map[string]interface{}{
		"userid":  otherID,
		"groupid": groupID,
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/memberships?jwt=%s", token)
	req := httptest.NewRequest("DELETE", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 403, resp.StatusCode)
}

func TestDeleteMembershipsModRemovesMember(t *testing.T) {
	prefix := uniquePrefix("mem_modrm")
	db := database.DBConn

	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	memberID := CreateTestUser(t, prefix+"_member", utils.SYSTEMROLE_USER)
	_, modToken := CreateTestSession(t, modID)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, modID, groupID, utils.ROLE_OWNER)
	CreateTestMembership(t, memberID, groupID, utils.ROLE_MEMBER)

	// Mod removes member — should succeed (not 403).
	body := map[string]interface{}{
		"userid":  memberID,
		"groupid": groupID,
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/memberships?jwt=%s", modToken)
	req := httptest.NewRequest("DELETE", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	assert.Equal(t, float64(0), result["ret"])

	// Verify membership is gone.
	var count int64
	db.Raw("SELECT COUNT(*) FROM memberships WHERE userid = ? AND groupid = ? AND collection = 'Approved'",
		memberID, groupID).Scan(&count)
	assert.Equal(t, int64(0), count)

	// Verify log entry.
	assert.NotNil(t, findLog(db, "User", "Deleted", memberID), "Mod removing member should create a Deleted log entry")

	// V1 parity: User::removeMembership also logs Group/Left for the removed
	// user when the DELETE affects rows. Mod audit views key off Group/Left,
	// so the User/Deleted entry alone is not enough.
	leftLog := findLog(db, "Group", "Left", memberID)
	assert.NotNil(t, leftLog, "Mod removing member must also log Group/Left for audit parity with V1")
}

// TestMemberAuditLogLeaveGroupByuser — AssertFlip regression guard.
//
// The diagnosis for issue #9678: Group/Left log entries written by the Go API
// leave path were missing the byuser field (who performed the removal).
// Mod-tools audit views display the leaver's name via the byuser column, so a
// nil byuser makes leavers appear anonymous even after commit 0d342ced6 ensured
// the row is written at all.
//
// AssertFlip protocol (fix already in master via 0d342ced6):
//
//	Step 1 — Assert CORRECT behaviour (passes on fixed master):
//	  Group/Left log exists AND byuser is non-nil AND byuser equals the acting user.
//	Step 2 — Invert (would fail on fixed master, proves assertion is meaningful):
//	  assert byuser IS nil — fails because fix sets it.
//
// Self-leave: byuser must equal the leaving user's own ID.
// Mod-removes: byuser must equal the moderator's ID (not the removed member's).
func TestMemberAuditLogLeaveGroupByuser(t *testing.T) {
	t.Run("self-leave sets byuser to own ID", func(t *testing.T) {
		prefix := uniquePrefix("audit_byuser_self")
		db := database.DBConn

		userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
		_, token := CreateTestSession(t, userID)
		groupID := CreateTestGroup(t, prefix)
		CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)

		body := map[string]interface{}{"userid": userID, "groupid": groupID}
		bodyBytes, _ := json.Marshal(body)
		url := fmt.Sprintf("/api/memberships?jwt=%s", token)
		req := httptest.NewRequest("DELETE", url, bytes.NewBuffer(bodyBytes))
		req.Header.Set("Content-Type", "application/json")
		resp, err := getApp().Test(req)
		assert.NoError(t, err)
		assert.Equal(t, 200, resp.StatusCode)

		// Step 2 (correct-behaviour assertion — FAILS on pre-fix code, PASSES after fix):
		// The Group/Left log must exist and byuser must be the leaving user's own ID.
		// Without this, mod-tools audit views show an anonymous leaver.
		leftLog := findLog(db, "Group", "Left", userID)
		assert.NotNil(t, leftLog, "self-leave must write Group/Left log")
		if leftLog != nil {
			assert.NotNil(t, leftLog.Byuser, "Group/Left byuser must not be nil for self-leave")
			if leftLog.Byuser != nil {
				assert.Equal(t, userID, *leftLog.Byuser, "Group/Left byuser must be the leaving user's own ID")
			}
		}
	})

	t.Run("mod-removes sets byuser to mod ID", func(t *testing.T) {
		prefix := uniquePrefix("audit_byuser_mod")
		db := database.DBConn

		modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
		memberID := CreateTestUser(t, prefix+"_member", utils.SYSTEMROLE_USER)
		_, modToken := CreateTestSession(t, modID)
		groupID := CreateTestGroup(t, prefix)
		CreateTestMembership(t, modID, groupID, utils.ROLE_OWNER)
		CreateTestMembership(t, memberID, groupID, utils.ROLE_MEMBER)

		body := map[string]interface{}{"userid": memberID, "groupid": groupID}
		bodyBytes, _ := json.Marshal(body)
		url := fmt.Sprintf("/api/memberships?jwt=%s", modToken)
		req := httptest.NewRequest("DELETE", url, bytes.NewBuffer(bodyBytes))
		req.Header.Set("Content-Type", "application/json")
		resp, err := getApp().Test(req)
		assert.NoError(t, err)
		assert.Equal(t, 200, resp.StatusCode)

		// Step 2 (correct-behaviour assertion — FAILS on pre-fix code, PASSES after fix):
		// byuser must be the moderator's ID so the audit log shows who removed the member.
		leftLog := findLog(db, "Group", "Left", memberID)
		assert.NotNil(t, leftLog, "mod-removes must write Group/Left log for the removed member")
		if leftLog != nil {
			assert.NotNil(t, leftLog.Byuser, "Group/Left byuser must not be nil for mod-removes")
			if leftLog.Byuser != nil {
				assert.Equal(t, modID, *leftLog.Byuser, "Group/Left byuser must be the moderator's ID, not the removed member's")
			}
		}
	})
}

func TestPatchMembershipsNotLoggedIn(t *testing.T) {
	body := map[string]interface{}{"groupid": 1}
	bodyBytes, _ := json.Marshal(body)
	req := httptest.NewRequest("PATCH", "/api/memberships", bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req)
	assert.Equal(t, 401, resp.StatusCode)
}

func TestPatchMembershipsEmailFrequency(t *testing.T) {
	prefix := uniquePrefix("mem_ef")
	db := database.DBConn

	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)

	// Update email frequency to 0 (never).
	body := map[string]interface{}{
		"userid":         userID,
		"groupid":        groupID,
		"emailfrequency": 0,
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/memberships?jwt=%s", token)
	req := httptest.NewRequest("PATCH", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	assert.Equal(t, float64(0), result["ret"])

	// Verify in DB.
	var ef int
	db.Raw("SELECT emailfrequency FROM memberships WHERE userid = ? AND groupid = ?",
		userID, groupID).Scan(&ef)
	assert.Equal(t, 0, ef)

	// Verify log entry was created. OurEmailFrequency was added to the logs.subtype enum
	// via migration; query by type+text without pinning subtype so it works regardless.
	var logText string
	db.Raw("SELECT text FROM logs WHERE type = 'User' AND user = ? AND byuser = ? AND text LIKE 'emailfrequency=%' ORDER BY id DESC LIMIT 1",
		userID, userID).Scan(&logText)
	assert.Equal(t, "emailfrequency=0", logText, "Log should record emailfrequency change")

	// Update back to 24.
	body["emailfrequency"] = 24
	bodyBytes, _ = json.Marshal(body)
	req = httptest.NewRequest("PATCH", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err = getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	db.Raw("SELECT emailfrequency FROM memberships WHERE userid = ? AND groupid = ?",
		userID, groupID).Scan(&ef)
	assert.Equal(t, 24, ef)

	db.Raw("SELECT text FROM logs WHERE type = 'User' AND user = ? AND byuser = ? AND text LIKE 'emailfrequency=%' ORDER BY id DESC LIMIT 1",
		userID, userID).Scan(&logText)
	assert.Equal(t, "emailfrequency=24", logText, "Log should record updated emailfrequency value")
}

func TestPatchMembershipsSettings(t *testing.T) {
	prefix := uniquePrefix("mem_settings")
	db := database.DBConn

	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)

	// Set active=1 via settings (same as ModSettingsGroup toggle).
	body := map[string]interface{}{
		"userid":  userID,
		"groupid": groupID,
		"settings": map[string]interface{}{
			"active":   1,
			"configid": 42,
		},
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/memberships?jwt=%s", token)
	req := httptest.NewRequest("PATCH", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// Verify settings saved in DB.
	var settingsJSON string
	db.Raw("SELECT settings FROM memberships WHERE userid = ? AND groupid = ?",
		userID, groupID).Scan(&settingsJSON)
	assert.Contains(t, settingsJSON, `"active"`)
	assert.NotContains(t, settingsJSON, `"configid"`)

	// Toggle active to 0 (backup).
	body["settings"] = map[string]interface{}{
		"active":   0,
		"configid": 42,
	}
	bodyBytes, _ = json.Marshal(body)
	req = httptest.NewRequest("PATCH", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err = getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	db.Raw("SELECT settings FROM memberships WHERE userid = ? AND groupid = ?",
		userID, groupID).Scan(&settingsJSON)
	assert.Contains(t, settingsJSON, `"active":0`)
	assert.NotContains(t, settingsJSON, `"configid"`)
}

// TestPatchMembershipsStringEmailFrequency verifies that sending emailfrequency
// as a JSON string (as HTML select elements emit) succeeds — FlexInt handles
// both string and numeric JSON values.
func TestPatchMembershipsStringEmailFrequency(t *testing.T) {
	prefix := uniquePrefix("mem_sef")
	db := database.DBConn

	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)

	// Send emailfrequency as a string "0" (the "Never" value) — this is
	// exactly what the frontend sends from an HTML <select>.
	rawJSON := fmt.Sprintf(`{"userid":%d,"groupid":%d,"emailfrequency":"0"}`, userID, groupID)
	url := fmt.Sprintf("/api/memberships?jwt=%s", token)
	req := httptest.NewRequest("PATCH", url, bytes.NewBufferString(rawJSON))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode, "String emailfrequency should succeed via FlexInt")

	// Verify the value was actually persisted.
	var freq int
	db.Raw("SELECT emailfrequency FROM memberships WHERE userid = ? AND groupid = ?",
		userID, groupID).Scan(&freq)
	assert.Equal(t, 0, freq, "emailfrequency should be 0 (Never)")
}

func TestPatchMembershipsEventsAllowed(t *testing.T) {
	prefix := uniquePrefix("mem_ev")
	db := database.DBConn

	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)

	// Disable events.
	body := map[string]interface{}{
		"userid":        userID,
		"groupid":       groupID,
		"eventsallowed": 0,
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/memberships?jwt=%s", token)
	req := httptest.NewRequest("PATCH", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var ea int
	db.Raw("SELECT eventsallowed FROM memberships WHERE userid = ? AND groupid = ?",
		userID, groupID).Scan(&ea)
	assert.Equal(t, 0, ea)
}

func TestPatchMembershipsVolunteeringAllowed(t *testing.T) {
	prefix := uniquePrefix("mem_vol")
	db := database.DBConn

	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)

	// Disable volunteering.
	body := map[string]interface{}{
		"userid":              userID,
		"groupid":             groupID,
		"volunteeringallowed": 0,
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/memberships?jwt=%s", token)
	req := httptest.NewRequest("PATCH", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var va int
	db.Raw("SELECT volunteeringallowed FROM memberships WHERE userid = ? AND groupid = ?",
		userID, groupID).Scan(&va)
	assert.Equal(t, 0, va)
}

func TestPatchMembershipsNotMember(t *testing.T) {
	prefix := uniquePrefix("mem_pnm")

	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)
	groupID := CreateTestGroup(t, prefix)

	body := map[string]interface{}{
		"userid":         userID,
		"groupid":        groupID,
		"emailfrequency": 0,
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/memberships?jwt=%s", token)
	req := httptest.NewRequest("PATCH", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 404, resp.StatusCode)
}

func TestPatchMembershipsCannotModifyOther(t *testing.T) {
	prefix := uniquePrefix("mem_poth")

	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	otherID := CreateTestUser(t, prefix+"_other", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, otherID, groupID, utils.ROLE_MEMBER)

	body := map[string]interface{}{
		"userid":         otherID,
		"groupid":        groupID,
		"emailfrequency": 0,
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/memberships?jwt=%s", token)
	req := httptest.NewRequest("PATCH", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 403, resp.StatusCode)
}

// TestPatchMembershipsOurPostingStatusModOnly verifies that a regular user
// cannot change their own ourPostingStatus (mod-only field).
func TestPatchMembershipsOurPostingStatusModOnly(t *testing.T) {
	prefix := uniquePrefix("mem_ops_no")
	db := database.DBConn

	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)

	// Regular user tries to set their own ourPostingStatus.
	body := map[string]interface{}{
		"userid":           userID,
		"groupid":          groupID,
		"ourPostingStatus": "DEFAULT",
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/memberships?jwt=%s", token)
	req := httptest.NewRequest("PATCH", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 403, resp.StatusCode, "Regular user should not be able to change ourPostingStatus")

	// Verify it was NOT updated in DB.
	var ops *string
	db.Raw("SELECT ourPostingStatus FROM memberships WHERE userid = ? AND groupid = ?", userID, groupID).Scan(&ops)
	// Should still be NULL or whatever it was before — not "DEFAULT".
	if ops != nil {
		assert.NotEqual(t, "DEFAULT", *ops)
	}
}

// TestPatchMembershipsOurPostingStatusByMod verifies that a moderator
// CAN change a member's ourPostingStatus.
func TestPatchMembershipsOurPostingStatusByMod(t *testing.T) {
	prefix := uniquePrefix("mem_ops_mod")
	db := database.DBConn

	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	memberID := CreateTestUser(t, prefix+"_member", utils.SYSTEMROLE_USER)
	_, modToken := CreateTestSession(t, modID)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	CreateTestMembership(t, memberID, groupID, utils.ROLE_MEMBER)

	// Mod changes member's ourPostingStatus.
	body := map[string]interface{}{
		"userid":           memberID,
		"groupid":          groupID,
		"ourPostingStatus": "MODERATED",
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/memberships?jwt=%s", modToken)
	req := httptest.NewRequest("PATCH", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode, "Moderator should be able to change ourPostingStatus")

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	assert.Equal(t, float64(0), result["ret"])

	// Verify it was updated in DB.
	var ops string
	db.Raw("SELECT ourPostingStatus FROM memberships WHERE userid = ? AND groupid = ?", memberID, groupID).Scan(&ops)
	assert.Equal(t, "MODERATED", ops)

	// Verify log entry was created with just the status value (not prefixed).
	log := findLog(db, "User", "OurPostingStatus", memberID)
	if assert.NotNil(t, log, "OurPostingStatus log entry should exist") {
		assert.Equal(t, "MODERATED", *log.Text, "Log text should be just the status value for frontend display")
	}
}

// createPendingMember inserts a membership with collection='Pending' for testing.
func createPendingMember(t *testing.T, userID uint64, groupID uint64) {
	db := database.DBConn
	result := db.Exec("INSERT INTO memberships (userid, groupid, role, collection) VALUES (?, ?, ?, 'Pending')",
		userID, groupID, utils.ROLE_MEMBER)
	if result.Error != nil {
		t.Fatalf("ERROR: Failed to create pending membership: %v", result.Error)
	}
}

// createBannedMember sets up a V1-style ban: inserts into users_banned and deletes any memberships row.
// V1's removeMembership($ban=true) does INSERT users_banned + DELETE memberships — no collection='Banned'.
func createBannedMember(t *testing.T, userID uint64, groupID uint64) {
	db := database.DBConn
	db.Exec("DELETE FROM memberships WHERE userid = ? AND groupid = ?", userID, groupID)
	result := db.Exec("INSERT IGNORE INTO users_banned (userid, groupid, byuser) VALUES (?, ?, ?)",
		userID, groupID, userID)
	if result.Error != nil {
		t.Fatalf("ERROR: Failed to create users_banned record: %v", result.Error)
	}
}

// --- PATCH /memberships role changes ---

func patchMembershipRole(t *testing.T, token string, groupID, targetID uint64, role string) *http.Response {
	body, _ := json.Marshal(map[string]interface{}{
		"userid":  targetID,
		"groupid": groupID,
		"role":    role,
	})
	req := httptest.NewRequest("PATCH", fmt.Sprintf("/api/memberships?jwt=%s", token), bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	return resp
}

func getActualRole(groupID, userID uint64) string {
	db := database.DBConn
	var role string
	db.Raw("SELECT role FROM memberships WHERE userid = ? AND groupid = ? AND collection = 'Approved'",
		userID, groupID).Scan(&role)
	return role
}

func getActualSystemrole(userID uint64) string {
	db := database.DBConn
	var systemrole string
	db.Raw("SELECT systemrole FROM users WHERE id = ?", userID).Scan(&systemrole)
	return systemrole
}

func TestPatchMembershipsOwnerPromotesMemberToModerator(t *testing.T) {
	prefix := uniquePrefix("role_own2mod")
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	memberID := CreateTestUser(t, prefix+"_member", utils.SYSTEMROLE_USER)
	_, ownerToken := CreateTestSession(t, ownerID)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_OWNER)
	CreateTestMembership(t, memberID, groupID, utils.ROLE_MEMBER)

	resp := patchMembershipRole(t, ownerToken, groupID, memberID, utils.ROLE_MODERATOR)
	assert.Equal(t, 200, resp.StatusCode)
	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	assert.Equal(t, float64(0), result["ret"])
	assert.Equal(t, utils.ROLE_MODERATOR, getActualRole(groupID, memberID))

	// Verify log entry.
	db := database.DBConn
	assert.NotNil(t, findLog(db, "User", "RoleChange", memberID), "Role change should create a RoleChange log entry")
}

/*
V1 parity (User::updateSystemRole, legacy V1 PHP implementation).
A per-group Member→Moderator/Owner promotion must propagate to users.systemrole
so the frontend crown gate (ModLogUser.vue's check that systemrole is not the plain user role) renders
correctly. Without this, a Trainee mod showed the crown on the members page
(per-group role read) but the plain User icon in the group logs (global
systemrole read) — Discourse #9481 post 545.
*/

func TestPatchMembershipsPromoteSetsSystemroleModerator(t *testing.T) {
	prefix := uniquePrefix("role_sysmod_pm")
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	memberID := CreateTestUser(t, prefix+"_member", utils.SYSTEMROLE_USER)
	_, ownerToken := CreateTestSession(t, ownerID)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_OWNER)
	CreateTestMembership(t, memberID, groupID, utils.ROLE_MEMBER)

	assert.Equal(t, utils.SYSTEMROLE_USER, getActualSystemrole(memberID), "baseline")

	resp := patchMembershipRole(t, ownerToken, groupID, memberID, utils.ROLE_MODERATOR)
	assert.Equal(t, 200, resp.StatusCode)
	assert.Equal(t, utils.SYSTEMROLE_MODERATOR, getActualSystemrole(memberID),
		"Member→Moderator must flip users.systemrole to Moderator (V1 parity)")
}

func TestPatchMembershipsPromoteToOwnerSetsSystemroleModerator(t *testing.T) {
	// V1 set systemrole='Moderator' for both ROLE_MODERATOR and ROLE_OWNER promotions.
	prefix := uniquePrefix("role_sysmod_po")
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	memberID := CreateTestUser(t, prefix+"_member", utils.SYSTEMROLE_USER)
	_, ownerToken := CreateTestSession(t, ownerID)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_OWNER)
	CreateTestMembership(t, memberID, groupID, utils.ROLE_MEMBER)

	resp := patchMembershipRole(t, ownerToken, groupID, memberID, utils.ROLE_OWNER)
	assert.Equal(t, 200, resp.StatusCode)
	assert.Equal(t, utils.SYSTEMROLE_MODERATOR, getActualSystemrole(memberID),
		"Member→Owner must still flip users.systemrole to Moderator (V1 parity)")
}

func TestPatchMembershipsPromoteDoesNotDemoteSupportOrAdmin(t *testing.T) {
	// V1 guards the promote UPDATE with `WHERE systemrole = 'User'` so Support
	// and Admin are never silently downgraded to Moderator on a per-group role change.
	prefix := uniquePrefix("role_sysmod_admin")
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	adminID := CreateTestUser(t, prefix+"_admin", utils.SYSTEMROLE_ADMIN)
	_, ownerToken := CreateTestSession(t, ownerID)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_OWNER)
	CreateTestMembership(t, adminID, groupID, utils.ROLE_MEMBER)

	resp := patchMembershipRole(t, ownerToken, groupID, adminID, utils.ROLE_MODERATOR)
	assert.Equal(t, 200, resp.StatusCode)
	assert.Equal(t, utils.SYSTEMROLE_ADMIN, getActualSystemrole(adminID),
		"Admin systemrole must NOT be overwritten by a per-group promotion (V1 guard)")
}

func TestPatchMembershipsDemoteToMemberClearsSystemroleWhenLastModGroup(t *testing.T) {
	prefix := uniquePrefix("role_sysmod_dm1")
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
	_, ownerToken := CreateTestSession(t, ownerID)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_OWNER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)

	resp := patchMembershipRole(t, ownerToken, groupID, modID, utils.ROLE_MEMBER)
	assert.Equal(t, 200, resp.StatusCode)
	assert.Equal(t, utils.SYSTEMROLE_USER, getActualSystemrole(modID),
		"demoting the user's last Mod/Owner group must revert systemrole to User (V1 parity)")
}

func TestPatchMembershipsDemoteKeepsSystemroleWhenStillModElsewhere(t *testing.T) {
	prefix := uniquePrefix("role_sysmod_dm2")
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
	_, ownerToken := CreateTestSession(t, ownerID)

	groupID1 := CreateTestGroup(t, prefix+"_g1")
	groupID2 := CreateTestGroup(t, prefix+"_g2")
	CreateTestMembership(t, ownerID, groupID1, utils.ROLE_OWNER)
	CreateTestMembership(t, ownerID, groupID2, utils.ROLE_OWNER)
	CreateTestMembership(t, modID, groupID1, utils.ROLE_MODERATOR)
	CreateTestMembership(t, modID, groupID2, utils.ROLE_MODERATOR)

	// Demote on group 1 only — user is still a Moderator on group 2.
	resp := patchMembershipRole(t, ownerToken, groupID1, modID, utils.ROLE_MEMBER)
	assert.Equal(t, 200, resp.StatusCode)
	assert.Equal(t, utils.SYSTEMROLE_MODERATOR, getActualSystemrole(modID),
		"systemrole must stay Moderator while the user still holds Mod/Owner on another group (V1 parity)")
}

func TestPatchMembershipsDemoteDoesNotTouchSupportSystemrole(t *testing.T) {
	// Symmetric to the promote-guard test: a per-group demote must never
	// rewrite Support/Admin systemrole down to User. V1's demote UPDATE only
	// triggers when the user's CURRENT systemrole is exactly 'Moderator'.
	prefix := uniquePrefix("role_sysmod_dm_admin")
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	adminID := CreateTestUser(t, prefix+"_admin", utils.SYSTEMROLE_ADMIN)
	_, ownerToken := CreateTestSession(t, ownerID)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_OWNER)
	CreateTestMembership(t, adminID, groupID, utils.ROLE_MODERATOR)

	resp := patchMembershipRole(t, ownerToken, groupID, adminID, utils.ROLE_MEMBER)
	assert.Equal(t, 200, resp.StatusCode)
	assert.Equal(t, utils.SYSTEMROLE_ADMIN, getActualSystemrole(adminID),
		"Admin systemrole must survive a per-group demote (V1 demote runs only when current=Moderator)")
}

func TestPatchMembershipsOwnerPromotesMemberToOwner(t *testing.T) {
	prefix := uniquePrefix("role_own2own")
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	memberID := CreateTestUser(t, prefix+"_member", utils.SYSTEMROLE_USER)
	_, ownerToken := CreateTestSession(t, ownerID)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_OWNER)
	CreateTestMembership(t, memberID, groupID, utils.ROLE_MEMBER)

	resp := patchMembershipRole(t, ownerToken, groupID, memberID, utils.ROLE_OWNER)
	assert.Equal(t, 200, resp.StatusCode)
	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	assert.Equal(t, float64(0), result["ret"])
	assert.Equal(t, utils.ROLE_OWNER, getActualRole(groupID, memberID))
}

func TestPatchMembershipsOwnerDemotesModeratorToMember(t *testing.T) {
	prefix := uniquePrefix("role_own_dem")
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	_, ownerToken := CreateTestSession(t, ownerID)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_OWNER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)

	resp := patchMembershipRole(t, ownerToken, groupID, modID, utils.ROLE_MEMBER)
	assert.Equal(t, 200, resp.StatusCode)
	assert.Equal(t, utils.ROLE_MEMBER, getActualRole(groupID, modID))
}

func TestPatchMembershipsModeratorCannotPromoteToModerator(t *testing.T) {
	prefix := uniquePrefix("role_mod2mod")
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	memberID := CreateTestUser(t, prefix+"_member", utils.SYSTEMROLE_USER)
	_, modToken := CreateTestSession(t, modID)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	CreateTestMembership(t, memberID, groupID, utils.ROLE_MEMBER)

	resp := patchMembershipRole(t, modToken, groupID, memberID, utils.ROLE_MODERATOR)
	assert.Equal(t, 403, resp.StatusCode)
	// Role must not have changed.
	assert.Equal(t, utils.ROLE_MEMBER, getActualRole(groupID, memberID))
}

func TestPatchMembershipsModeratorCannotPromoteToOwner(t *testing.T) {
	prefix := uniquePrefix("role_mod2own")
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	memberID := CreateTestUser(t, prefix+"_member", utils.SYSTEMROLE_USER)
	_, modToken := CreateTestSession(t, modID)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	CreateTestMembership(t, memberID, groupID, utils.ROLE_MEMBER)

	resp := patchMembershipRole(t, modToken, groupID, memberID, utils.ROLE_OWNER)
	assert.Equal(t, 403, resp.StatusCode)
	assert.Equal(t, utils.ROLE_MEMBER, getActualRole(groupID, memberID))
}

func TestPatchMembershipsModeratorCanDemoteToMember(t *testing.T) {
	// Moderators CAN demote another moderator to member (not a promotion).
	prefix := uniquePrefix("role_mod_dem")
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	mod2ID := CreateTestUser(t, prefix+"_mod2", utils.SYSTEMROLE_USER)
	_, modToken := CreateTestSession(t, modID)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	CreateTestMembership(t, mod2ID, groupID, utils.ROLE_MODERATOR)

	resp := patchMembershipRole(t, modToken, groupID, mod2ID, utils.ROLE_MEMBER)
	assert.Equal(t, 200, resp.StatusCode)
	assert.Equal(t, utils.ROLE_MEMBER, getActualRole(groupID, mod2ID))
}

func TestPatchMembershipsInvalidRole(t *testing.T) {
	prefix := uniquePrefix("role_invalid")
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	memberID := CreateTestUser(t, prefix+"_member", utils.SYSTEMROLE_USER)
	_, ownerToken := CreateTestSession(t, ownerID)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_OWNER)
	CreateTestMembership(t, memberID, groupID, utils.ROLE_MEMBER)

	resp := patchMembershipRole(t, ownerToken, groupID, memberID, "Superman")
	assert.Equal(t, 400, resp.StatusCode)
}

func TestPatchMembershipsNonModCannotChangeRole(t *testing.T) {
	prefix := uniquePrefix("role_nonmod")
	memberID := CreateTestUser(t, prefix+"_member", utils.SYSTEMROLE_USER)
	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	_, memberToken := CreateTestSession(t, memberID)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, memberID, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, targetID, groupID, utils.ROLE_MEMBER)

	resp := patchMembershipRole(t, memberToken, groupID, targetID, utils.ROLE_MODERATOR)
	assert.Equal(t, 403, resp.StatusCode)
}

// A TrashNothing account is a partner's member, not a volunteer, so it must never
// be made a moderator or owner. Recognised by the tnuserid stamp or by a
// preferred @user.trashnothing.com address.
func TestPatchMembershipsTNAccountCannotBePromoted(t *testing.T) {
	db := database.DBConn

	for _, mark := range []string{"tnuserid", "tnemail"} {
		for _, target := range []string{utils.ROLE_MODERATOR, utils.ROLE_OWNER} {
			prefix := uniquePrefix("role_tn_" + mark + "_" + target)
			ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
			tnID := CreateTestUser(t, prefix+"_tn", utils.SYSTEMROLE_USER)
			_, ownerToken := CreateTestSession(t, ownerID)
			groupID := CreateTestGroup(t, prefix)
			CreateTestMembership(t, ownerID, groupID, utils.ROLE_OWNER)
			CreateTestMembership(t, tnID, groupID, utils.ROLE_MEMBER)

			if mark == "tnuserid" {
				db.Exec("UPDATE users SET tnuserid = ? WHERE id = ?", tnID+900000000, tnID)
			} else {
				db.Exec("UPDATE users_emails SET preferred = 0 WHERE userid = ?", tnID)
				db.Exec("INSERT INTO users_emails (userid, email, preferred) VALUES (?, ?, 1)",
					tnID, prefix+"-g1@user.trashnothing.com")
			}

			resp := patchMembershipRole(t, ownerToken, groupID, tnID, target)
			assert.Equal(t, 400, resp.StatusCode, "%s promote to %s", mark, target)
			assert.Equal(t, utils.ROLE_MEMBER, getActualRole(groupID, tnID), "%s promote to %s", mark, target)
			assert.Equal(t, utils.SYSTEMROLE_USER, getActualSystemrole(tnID), "%s promote to %s", mark, target)
		}
	}
}

// Demoting a TrashNothing account that already holds a mod role must still work,
// so stale roles can be cleared.
func TestPatchMembershipsTNAccountCanBeDemoted(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("role_tn_demote")
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	tnID := CreateTestUser(t, prefix+"_tn", utils.SYSTEMROLE_MODERATOR)
	_, ownerToken := CreateTestSession(t, ownerID)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_OWNER)
	CreateTestMembership(t, tnID, groupID, utils.ROLE_MODERATOR)
	db.Exec("UPDATE users SET tnuserid = ? WHERE id = ?", tnID+900000000, tnID)

	resp := patchMembershipRole(t, ownerToken, groupID, tnID, utils.ROLE_MEMBER)
	assert.Equal(t, 200, resp.StatusCode)
	assert.Equal(t, utils.ROLE_MEMBER, getActualRole(groupID, tnID))
}

// A TrashNothing address that is not the preferred one does not make the account a
// TrashNothing account: Freegle volunteers who also use TrashNothing keep those.
func TestPatchMembershipsNonPreferredTNEmailCanBePromoted(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("role_tn_nonpref")
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	memberID := CreateTestUser(t, prefix+"_member", utils.SYSTEMROLE_USER)
	_, ownerToken := CreateTestSession(t, ownerID)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_OWNER)
	CreateTestMembership(t, memberID, groupID, utils.ROLE_MEMBER)
	db.Exec("INSERT INTO users_emails (userid, email, preferred) VALUES (?, ?, 0)",
		memberID, prefix+"-g1@user.trashnothing.com")

	resp := patchMembershipRole(t, ownerToken, groupID, memberID, utils.ROLE_MODERATOR)
	assert.Equal(t, 200, resp.StatusCode)
	assert.Equal(t, utils.ROLE_MODERATOR, getActualRole(groupID, memberID))
}

// --- POST /memberships (mod actions) ---

func TestPostMembershipsNotLoggedIn(t *testing.T) {
	body := map[string]interface{}{
		"userid":  1,
		"groupid": 1,
		"action":  "Hold",
	}
	bodyBytes, _ := json.Marshal(body)
	req := httptest.NewRequest("POST", "/api/memberships", bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req, -1)
	assert.Equal(t, 401, resp.StatusCode)
}

func TestPostMembershipsNotMod(t *testing.T) {
	prefix := uniquePrefix("mod_notmod")
	groupID := CreateTestGroup(t, prefix)
	// Regular member, not a mod.
	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)
	_, token := CreateTestSession(t, userID)

	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	createPendingMember(t, targetID, groupID)

	body := map[string]interface{}{
		"userid":  targetID,
		"groupid": groupID,
		"action":  "Hold",
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/memberships?jwt=%s", token)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 403, resp.StatusCode)
}

func TestPostMembershipsHold(t *testing.T) {
	prefix := uniquePrefix("mod_hold")
	db := database.DBConn
	groupID := CreateTestGroup(t, prefix)

	// Create mod user.
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, token := CreateTestSession(t, modID)

	// Create target pending member.
	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	createPendingMember(t, targetID, groupID)

	body := map[string]interface{}{
		"userid":  targetID,
		"groupid": groupID,
		"action":  "Hold",
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/memberships?jwt=%s", token)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	assert.Equal(t, float64(0), result["ret"])

	// Verify heldby is set in DB.
	var heldby uint64
	db.Raw("SELECT COALESCE(heldby, 0) FROM memberships WHERE userid = ? AND groupid = ?",
		targetID, groupID).Scan(&heldby)
	assert.Equal(t, modID, heldby)

	// Verify log entry.
	assert.NotNil(t, findLog(db, "User", "Hold", targetID), "Hold action should create a log entry")
}

func TestPostMembershipsRelease(t *testing.T) {
	prefix := uniquePrefix("mod_release")
	db := database.DBConn
	groupID := CreateTestGroup(t, prefix)

	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, token := CreateTestSession(t, modID)

	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	createPendingMember(t, targetID, groupID)

	// Hold first.
	db.Exec("UPDATE memberships SET heldby = ? WHERE userid = ? AND groupid = ?",
		modID, targetID, groupID)

	body := map[string]interface{}{
		"userid":  targetID,
		"groupid": groupID,
		"action":  "Release",
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/memberships?jwt=%s", token)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	assert.Equal(t, float64(0), result["ret"])

	// Verify heldby is NULL.
	var heldby uint64
	db.Raw("SELECT COALESCE(heldby, 0) FROM memberships WHERE userid = ? AND groupid = ?",
		targetID, groupID).Scan(&heldby)
	assert.Equal(t, uint64(0), heldby)

	// Verify log entry.
	assert.NotNil(t, findLog(db, "User", "Release", targetID), "Release action should create a log entry")
}

func TestPostMembershipsApprove(t *testing.T) {
	prefix := uniquePrefix("mod_approve")
	db := database.DBConn
	groupID := CreateTestGroup(t, prefix)

	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, token := CreateTestSession(t, modID)

	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	createPendingMember(t, targetID, groupID)

	body := map[string]interface{}{
		"userid":  targetID,
		"groupid": groupID,
		"action":  "Approve",
		"subject": "Welcome!",
		"body":    "Welcome to the group.",
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/memberships?jwt=%s", token)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	assert.Equal(t, float64(0), result["ret"])

	// Verify collection changed to Approved.
	var collection string
	db.Raw("SELECT collection FROM memberships WHERE userid = ? AND groupid = ?",
		targetID, groupID).Scan(&collection)
	assert.Equal(t, "Approved", collection)

	// Verify heldby is NULL.
	var heldby uint64
	db.Raw("SELECT COALESCE(heldby, 0) FROM memberships WHERE userid = ? AND groupid = ?",
		targetID, groupID).Scan(&heldby)
	assert.Equal(t, uint64(0), heldby)

	// Membership approve with subject queues email_mod_stdmsg with action field.
	var taskCount int64
	db.Raw("SELECT COUNT(*) FROM background_tasks WHERE task_type = 'email_mod_stdmsg' AND data LIKE ?",
		fmt.Sprintf("%%\"userid\": %d%%", targetID)).Scan(&taskCount)
	assert.Greater(t, taskCount, int64(0), "Approve with subject should queue email_mod_stdmsg task")
	var taskData string
	db.Raw("SELECT data FROM background_tasks WHERE task_type = 'email_mod_stdmsg' AND data LIKE ? ORDER BY id DESC LIMIT 1",
		fmt.Sprintf("%%\"userid\": %d%%", targetID)).Scan(&taskData)
	assert.Contains(t, taskData, "\"action\": \"Approve Member\"", "Approve should include action field for BCC lookup")
}

func TestPostMembershipsReject(t *testing.T) {
	prefix := uniquePrefix("mod_reject")
	db := database.DBConn
	groupID := CreateTestGroup(t, prefix)

	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, token := CreateTestSession(t, modID)

	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	createPendingMember(t, targetID, groupID)

	body := map[string]interface{}{
		"userid":  targetID,
		"groupid": groupID,
		"action":  "Reject",
		"subject": "Sorry",
		"body":    "Your request was rejected.",
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/memberships?jwt=%s", token)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	assert.Equal(t, float64(0), result["ret"])

	// Verify membership deleted.
	var count int64
	db.Raw("SELECT COUNT(*) FROM memberships WHERE userid = ? AND groupid = ? AND collection IN ('Pending', 'Approved')",
		targetID, groupID).Scan(&count)
	assert.Equal(t, int64(0), count)

	// Membership reject with subject queues email_mod_stdmsg with action field.
	var taskCount int64
	db.Raw("SELECT COUNT(*) FROM background_tasks WHERE task_type = 'email_mod_stdmsg' AND data LIKE ?",
		fmt.Sprintf("%%\"userid\": %d%%", targetID)).Scan(&taskCount)
	assert.Greater(t, taskCount, int64(0), "Reject with subject should queue email_mod_stdmsg task")
	var taskData string
	db.Raw("SELECT data FROM background_tasks WHERE task_type = 'email_mod_stdmsg' AND data LIKE ? ORDER BY id DESC LIMIT 1",
		fmt.Sprintf("%%\"userid\": %d%%", targetID)).Scan(&taskData)
	assert.Contains(t, taskData, "\"action\": \"Reject\"", "Reject should include action field for BCC lookup")
}

func TestPostMembershipsBan(t *testing.T) {
	prefix := uniquePrefix("mod_ban")
	db := database.DBConn
	groupID := CreateTestGroup(t, prefix)

	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, token := CreateTestSession(t, modID)

	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, targetID, groupID, utils.ROLE_MEMBER)

	body := map[string]interface{}{
		"userid":  targetID,
		"groupid": groupID,
		"action":  "Ban",
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/memberships?jwt=%s", token)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	assert.Equal(t, float64(0), result["ret"])

	// Verify no memberships row at all (V1 deletes it on ban).
	var memberCount int64
	db.Raw("SELECT COUNT(*) FROM memberships WHERE userid = ? AND groupid = ?",
		targetID, groupID).Scan(&memberCount)
	assert.Equal(t, int64(0), memberCount, "Ban should delete the memberships row entirely")

	// Verify users_banned record exists.
	var ubCount int64
	db.Raw("SELECT COUNT(*) FROM users_banned WHERE userid = ? AND groupid = ?",
		targetID, groupID).Scan(&ubCount)
	assert.Equal(t, int64(1), ubCount, "users_banned record should exist after ban")

	// Verify log entry: V1 parity — removeMembership($ban=true) logs type=Group/subtype=Left/text="via ban".
	logEntry := findLog(db, "Group", "Left", targetID)
	if assert.NotNil(t, logEntry, "Ban action should create a Group/Left log entry") {
		assert.Equal(t, "via ban", *logEntry.Text, "Ban log text should be 'via ban'")
	}
}

func TestPostMembershipsUnban(t *testing.T) {
	prefix := uniquePrefix("mod_unban")
	db := database.DBConn
	groupID := CreateTestGroup(t, prefix)

	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, token := CreateTestSession(t, modID)

	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	createBannedMember(t, targetID, groupID)

	body := map[string]interface{}{
		"userid":  targetID,
		"groupid": groupID,
		"action":  "Unban",
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/memberships?jwt=%s", token)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	assert.Equal(t, float64(0), result["ret"])

	// Verify users_banned record removed.
	var bannedCount int64
	db.Raw("SELECT COUNT(*) FROM users_banned WHERE userid = ? AND groupid = ?",
		targetID, groupID).Scan(&bannedCount)
	assert.Equal(t, int64(0), bannedCount)
	// V1 parity: unban() does not create a log entry.
}

func TestPostMembershipsUnbanClearsV1Ban(t *testing.T) {
	// Regression: Unban must also clear users_banned so that V1-banned users can rejoin after being unbanned.
	prefix := uniquePrefix("mod_unbanv1")
	db := database.DBConn
	groupID := CreateTestGroup(t, prefix)

	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	_, targetToken := CreateTestSession(t, targetID)
	// V1-style ban: only in users_banned, no memberships row.
	result := db.Exec("INSERT INTO users_banned (userid, groupid, byuser) VALUES (?, ?, ?)",
		targetID, groupID, modID)
	if result.Error != nil {
		t.Fatalf("ERROR: Failed to insert users_banned: %v", result.Error)
	}

	// Mod unbans the user.
	body := map[string]interface{}{
		"userid":  targetID,
		"groupid": groupID,
		"action":  "Unban",
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/memberships?jwt=%s", modToken)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// Verify users_banned record is cleared.
	var v1BannedCount int64
	db.Raw("SELECT COUNT(*) FROM users_banned WHERE userid = ? AND groupid = ?",
		targetID, groupID).Scan(&v1BannedCount)
	assert.Equal(t, int64(0), v1BannedCount, "Unban should clear users_banned record")

	// Verify unbanned user can now rejoin.
	joinBody := map[string]interface{}{
		"userid":  targetID,
		"groupid": groupID,
	}
	joinBytes, _ := json.Marshal(joinBody)
	joinURL := fmt.Sprintf("/api/memberships?jwt=%s", targetToken)
	joinReq := httptest.NewRequest("PUT", joinURL, bytes.NewBuffer(joinBytes))
	joinReq.Header.Set("Content-Type", "application/json")
	joinResp, err := getApp().Test(joinReq, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, joinResp.StatusCode)

	var approvedCount int64
	db.Raw("SELECT COUNT(*) FROM memberships WHERE userid = ? AND groupid = ? AND collection = 'Approved'",
		targetID, groupID).Scan(&approvedCount)
	assert.Equal(t, int64(1), approvedCount, "Unbanned user should be able to rejoin as Approved")
}

func TestPostMembershipsReviewHold(t *testing.T) {
	prefix := uniquePrefix("mod_rvhold")
	db := database.DBConn
	groupID := CreateTestGroup(t, prefix)

	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, token := CreateTestSession(t, modID)

	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, targetID, groupID, utils.ROLE_MEMBER)

	body := map[string]interface{}{
		"userid":  targetID,
		"groupid": groupID,
		"action":  "ReviewHold",
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/memberships?jwt=%s", token)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	assert.Equal(t, float64(0), result["ret"])

	// ReviewHold sets heldby on the membership (same column as Hold, different context).
	var heldby uint64
	db.Raw("SELECT COALESCE(heldby, 0) FROM memberships WHERE userid = ? AND groupid = ?",
		targetID, groupID).Scan(&heldby)
	assert.Equal(t, modID, heldby)
}

func TestPostMembershipsReviewRelease(t *testing.T) {
	prefix := uniquePrefix("mod_rvrel")
	db := database.DBConn
	groupID := CreateTestGroup(t, prefix)

	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, token := CreateTestSession(t, modID)

	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, targetID, groupID, utils.ROLE_MEMBER)

	// Set up as held first (simulating a ReviewHold).
	db.Exec("UPDATE memberships SET heldby = ? WHERE userid = ? AND groupid = ?",
		modID, targetID, groupID)

	body := map[string]interface{}{
		"userid":  targetID,
		"groupid": groupID,
		"action":  "ReviewRelease",
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/memberships?jwt=%s", token)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	assert.Equal(t, float64(0), result["ret"])

	// ReviewRelease clears heldby on the membership.
	var heldby uint64
	db.Raw("SELECT COALESCE(heldby, 0) FROM memberships WHERE userid = ? AND groupid = ?",
		targetID, groupID).Scan(&heldby)
	assert.Equal(t, uint64(0), heldby)
}

func TestPostMembershipsReviewIgnore(t *testing.T) {
	prefix := uniquePrefix("mod_rvign")
	db := database.DBConn
	groupID := CreateTestGroup(t, prefix)

	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, token := CreateTestSession(t, modID)

	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, targetID, groupID, utils.ROLE_MEMBER)

	// Flag member for review (simulates spam detection — only reviewrequestedat, not heldby).
	db.Exec("UPDATE memberships SET reviewrequestedat = NOW() WHERE userid = ? AND groupid = ?",
		targetID, groupID)

	// Verify member appears in spam members list before ignore.
	req := httptest.NewRequest("GET", fmt.Sprintf("/api/memberships?collection=Spam&groupid=%d&jwt=%s", groupID, token), nil)
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)
	var members []map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&members)
	found := false
	for _, m := range members {
		if uint64(m["userid"].(float64)) == targetID {
			found = true
		}
	}
	assert.True(t, found, "Target should appear in spam members before ignore")

	// Call ReviewIgnore.
	body := map[string]interface{}{
		"userid":  targetID,
		"groupid": groupID,
		"action":  "ReviewIgnore",
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/memberships?jwt=%s", token)
	req = httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err = getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	assert.Equal(t, float64(0), result["ret"])

	// Verify reviewedat is set (ReviewIgnore does not touch heldby).
	var reviewedat *string
	db.Raw("SELECT reviewedat FROM memberships WHERE userid = ? AND groupid = ?",
		targetID, groupID).Row().Scan(&reviewedat)
	assert.NotNil(t, reviewedat, "reviewedat should be set after ReviewIgnore")

	// Verify member no longer appears in spam members list.
	req = httptest.NewRequest("GET", fmt.Sprintf("/api/memberships?collection=Spam&groupid=%d&jwt=%s", groupID, token), nil)
	resp, err = getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)
	var membersAfter []map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&membersAfter)
	found = false
	for _, m := range membersAfter {
		if uint64(m["userid"].(float64)) == targetID {
			found = true
		}
	}
	assert.False(t, found, "Target should NOT appear in spam members after ignore")
}

// TestReviewIgnoreMultiGroupMod verifies that Ignore on a member only clears the flag
// for the specific group clicked — it does not affect the member's flags on other groups.
// Per-group behaviour lets mods make independent decisions per community (Discourse 9618 #8).
func TestReviewIgnoreMultiGroupMod(t *testing.T) {
	prefix := uniquePrefix("rvign_multi")
	db := database.DBConn

	group1ID := CreateTestGroup(t, prefix+"_g1")
	group2ID := CreateTestGroup(t, prefix+"_g2")

	// Mod moderates BOTH groups.
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, group1ID, utils.ROLE_MODERATOR)
	CreateTestMembership(t, modID, group2ID, utils.ROLE_MODERATOR)
	_, token := CreateTestSession(t, modID)

	// Target user is a member of both groups, flagged for review on both.
	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, targetID, group1ID, utils.ROLE_MEMBER)
	CreateTestMembership(t, targetID, group2ID, utils.ROLE_MEMBER)
	db.Exec(
		"UPDATE memberships SET reviewrequestedat = NOW(), reviewreason = 'Seen on many groups' WHERE userid = ? AND groupid IN ?",
		targetID, []uint64{group1ID, group2ID},
	)

	// Verify target appears for BOTH groups before Ignore.
	req := httptest.NewRequest("GET", fmt.Sprintf("/api/memberships?collection=Spam&limit=50&jwt=%s", token), nil)
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)
	var membersBefore []map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&membersBefore)
	foundG1Before, foundG2Before := false, false
	for _, m := range membersBefore {
		if uint64(m["userid"].(float64)) == targetID {
			gid := uint64(m["groupid"].(float64))
			if gid == group1ID {
				foundG1Before = true
			}
			if gid == group2ID {
				foundG2Before = true
			}
		}
	}
	assert.True(t, foundG1Before, "Target should appear on group1 before Ignore")
	assert.True(t, foundG2Before, "Target should appear on group2 before Ignore")

	// Mod clicks Ignore on group1 only.
	body := map[string]interface{}{
		"userid":  targetID,
		"groupid": group1ID,
		"action":  "ReviewIgnore",
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/memberships?jwt=%s", token)
	req = httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err = getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)
	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	assert.Equal(t, float64(0), result["ret"])

	// After Ignore on group1: group1 clears, group2 remains — per-group behaviour.
	req = httptest.NewRequest("GET", fmt.Sprintf("/api/memberships?collection=Spam&limit=50&jwt=%s", token), nil)
	resp, err = getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)
	var membersAfter []map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&membersAfter)
	foundG1After, foundG2After := false, false
	for _, m := range membersAfter {
		if uint64(m["userid"].(float64)) == targetID {
			gid := uint64(m["groupid"].(float64))
			if gid == group1ID {
				foundG1After = true
			}
			if gid == group2ID {
				foundG2After = true
			}
		}
	}
	assert.False(t, foundG1After, "Target should NOT appear on group1 after Ignore")
	assert.True(t, foundG2After, "Target should still appear on group2 — Ignore only affects the clicked group")
}

// TestReviewIgnoreSkipsHeldMembers verifies that Ignore on one group does not affect
// a held membership on a different group, and does not touch heldby on any group.
func TestReviewIgnoreSkipsHeldMembers(t *testing.T) {
	prefix := uniquePrefix("rvign_held")
	db := database.DBConn

	group1ID := CreateTestGroup(t, prefix+"_g1")
	group2ID := CreateTestGroup(t, prefix+"_g2")

	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, group1ID, utils.ROLE_MODERATOR)
	CreateTestMembership(t, modID, group2ID, utils.ROLE_MODERATOR)
	_, token := CreateTestSession(t, modID)

	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, targetID, group1ID, utils.ROLE_MEMBER)
	CreateTestMembership(t, targetID, group2ID, utils.ROLE_MEMBER)

	// Both memberships flagged for review (stale enough to appear in Spam list).
	db.Exec(
		"UPDATE memberships SET reviewrequestedat = DATE_SUB(NOW(), INTERVAL 40 DAY), reviewreason = 'flagged' WHERE userid = ? AND groupid IN ?",
		targetID, []uint64{group1ID, group2ID},
	)

	// group2 is held — a mod explicitly held this member there.
	db.Exec("UPDATE memberships SET heldby = ? WHERE userid = ? AND groupid = ?",
		modID, targetID, group2ID)

	// Verify both appear before Ignore.
	req := httptest.NewRequest("GET", fmt.Sprintf("/api/memberships?collection=Spam&limit=50&jwt=%s", token), nil)
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)
	var membersBefore []map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&membersBefore)
	foundG1Before, foundG2Before := false, false
	for _, m := range membersBefore {
		if uint64(m["userid"].(float64)) == targetID {
			gid := uint64(m["groupid"].(float64))
			if gid == group1ID {
				foundG1Before = true
			}
			if gid == group2ID {
				foundG2Before = true
			}
		}
	}
	assert.True(t, foundG1Before, "Target should appear on group1 before Ignore")
	assert.True(t, foundG2Before, "Target should appear on group2 (held) before Ignore")

	// Mod clicks Ignore on group1.
	body := map[string]interface{}{
		"userid":  targetID,
		"groupid": group1ID,
		"action":  "ReviewIgnore",
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/memberships?jwt=%s", token)
	req = httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err = getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)
	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	assert.Equal(t, float64(0), result["ret"])

	// After Ignore: group1 (not held) cleared; group2 (held) must remain.
	req = httptest.NewRequest("GET", fmt.Sprintf("/api/memberships?collection=Spam&limit=50&jwt=%s", token), nil)
	resp, err = getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)
	var membersAfter []map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&membersAfter)
	foundG1After, foundG2After := false, false
	for _, m := range membersAfter {
		if uint64(m["userid"].(float64)) == targetID {
			gid := uint64(m["groupid"].(float64))
			if gid == group1ID {
				foundG1After = true
			}
			if gid == group2ID {
				foundG2After = true
			}
		}
	}
	assert.False(t, foundG1After, "group1 (not held) should be cleared by Ignore")
	assert.True(t, foundG2After, "group2 (held) should remain in review after Ignore")

	// ReviewIgnore must not touch heldby on the held membership.
	var heldby *uint64
	db.Raw("SELECT heldby FROM memberships WHERE userid = ? AND groupid = ?", targetID, group2ID).Scan(&heldby)
	assert.NotNil(t, heldby, "heldby should still be set on held membership after ReviewIgnore")
}

func TestPostMembershipsHappinessReviewed(t *testing.T) {
	prefix := uniquePrefix("mod_happy")
	db := database.DBConn
	groupID := CreateTestGroup(t, prefix)

	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, token := CreateTestSession(t, modID)

	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, targetID, groupID, utils.ROLE_MEMBER)

	// Create a message and outcome to review.
	msgID := CreateTestMessage(t, targetID, groupID, prefix+" item", 55.9533, -3.1883)
	db.Exec("INSERT INTO messages_outcomes (msgid, outcome, happiness) VALUES (?, 'Taken', 'Happy')",
		msgID)

	var outcomeID uint64
	db.Raw("SELECT id FROM messages_outcomes WHERE msgid = ? ORDER BY id DESC LIMIT 1", msgID).Scan(&outcomeID)
	assert.NotZero(t, outcomeID)

	happinessStr := fmt.Sprintf("%d", outcomeID)
	body := map[string]interface{}{
		"userid":    targetID,
		"groupid":   groupID,
		"action":    "HappinessReviewed",
		"happiness": happinessStr,
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/memberships?jwt=%s", token)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	assert.Equal(t, float64(0), result["ret"])

	// Verify outcome was marked as reviewed.
	var reviewed int
	db.Raw("SELECT reviewed FROM messages_outcomes WHERE id = ?", outcomeID).Scan(&reviewed)
	assert.Equal(t, 1, reviewed)
}

func TestPostMembershipsUnknownAction(t *testing.T) {
	prefix := uniquePrefix("mod_unkact")
	groupID := CreateTestGroup(t, prefix)

	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, token := CreateTestSession(t, modID)

	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, targetID, groupID, utils.ROLE_MEMBER)

	body := map[string]interface{}{
		"userid":  targetID,
		"groupid": groupID,
		"action":  "BogusAction",
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/memberships?jwt=%s", token)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 400, resp.StatusCode)
}

func TestPostMembershipsAdminBypass(t *testing.T) {
	// Admin users should be able to perform mod actions on any group.
	prefix := uniquePrefix("mod_admin")
	db := database.DBConn
	groupID := CreateTestGroup(t, prefix)

	// Create admin user (not a member of the group).
	adminID := CreateTestUser(t, prefix+"_admin", utils.SYSTEMROLE_ADMIN)
	_, token := CreateTestSession(t, adminID)

	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	createPendingMember(t, targetID, groupID)

	body := map[string]interface{}{
		"userid":  targetID,
		"groupid": groupID,
		"action":  "Hold",
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/memberships?jwt=%s", token)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// Verify heldby set.
	var heldby uint64
	db.Raw("SELECT COALESCE(heldby, 0) FROM memberships WHERE userid = ? AND groupid = ?",
		targetID, groupID).Scan(&heldby)
	assert.Equal(t, adminID, heldby)
}

// --- GET /memberships (mod list) ---

func TestGetMemberships(t *testing.T) {
	prefix := uniquePrefix("mod_getmem")
	groupID := CreateTestGroup(t, prefix)

	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, token := CreateTestSession(t, modID)

	// Create a couple of regular members.
	member1ID := CreateTestUser(t, prefix+"_m1", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, member1ID, groupID, utils.ROLE_MEMBER)
	member2ID := CreateTestUser(t, prefix+"_m2", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, member2ID, groupID, utils.ROLE_MEMBER)

	url := fmt.Sprintf("/api/memberships?groupid=%d&jwt=%s", groupID, token)
	req := httptest.NewRequest("GET", url, nil)
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var response map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&response)
	membersRaw, _ := response["members"].([]interface{})
	// Should have at least 3 members (mod + 2 regular members).
	assert.GreaterOrEqual(t, len(membersRaw), 3)

	// Check that member IDs are present.
	foundMember1 := false
	foundMember2 := false
	for _, raw := range membersRaw {
		m := raw.(map[string]interface{})
		uid := uint64(m["userid"].(float64))
		if uid == member1ID {
			foundMember1 = true
		}
		if uid == member2ID {
			foundMember2 = true
		}
	}
	assert.True(t, foundMember1, "member1 should be in the list")
	assert.True(t, foundMember2, "member2 should be in the list")
}

func TestGetMembershipsNotMod(t *testing.T) {
	prefix := uniquePrefix("mod_getnmod")
	groupID := CreateTestGroup(t, prefix)

	// Regular member, not mod.
	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)
	_, token := CreateTestSession(t, userID)

	url := fmt.Sprintf("/api/memberships?groupid=%d&jwt=%s", groupID, token)
	req := httptest.NewRequest("GET", url, nil)
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 403, resp.StatusCode)
}

func TestGetMembershipsNotLoggedIn(t *testing.T) {
	url := fmt.Sprintf("/api/memberships?groupid=%d", 1)
	req := httptest.NewRequest("GET", url, nil)
	resp, _ := getApp().Test(req, -1)
	assert.Equal(t, 401, resp.StatusCode)
}

func TestGetMembershipsSearch(t *testing.T) {
	prefix := uniquePrefix("mod_search")
	groupID := CreateTestGroup(t, prefix)

	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, token := CreateTestSession(t, modID)

	// Create a member with a distinct name.
	targetID := CreateTestUser(t, prefix+"_findme", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, targetID, groupID, utils.ROLE_MEMBER)

	// Search by the unique part of the name.
	url := fmt.Sprintf("/api/memberships?groupid=%d&search=%s&jwt=%s", groupID, prefix+"_findme", token)
	req := httptest.NewRequest("GET", url, nil)
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var response map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&response)
	membersRaw, _ := response["members"].([]interface{})
	assert.GreaterOrEqual(t, len(membersRaw), 1)

	// The target should be in the results.
	found := false
	for _, raw := range membersRaw {
		m := raw.(map[string]interface{})
		uid := uint64(m["userid"].(float64))
		if uid == targetID {
			found = true
			break
		}
	}
	assert.True(t, found, "searched member should be in results")
}

// A LoveJunk member is created with fullname=NULL and a name only in firstname/lastname.
// Name search must still find them (Discourse 9518/371) - previously the WHERE clause only
// matched u.fullname, so NULL LIKE '%term%' silently excluded them while ID search worked.
func TestGetMembershipsSearchNullFullname(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("lj_search")
	groupID := CreateTestGroup(t, prefix)

	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, token := CreateTestSession(t, modID)

	// Simulate a LoveJunk member: fullname NULL, name in firstname/lastname only.
	lastname := prefix + "_findme"
	settings := `{"mylocation": {"lat": 55.9533, "lng": -3.1883}}`
	res := db.Exec("INSERT INTO users (firstname, lastname, fullname, systemrole, lastlocation, settings) "+
		"VALUES ('Lj', ?, NULL, ?, NULL, ?)", lastname, utils.SYSTEMROLE_USER, settings)
	assert.NoError(t, res.Error)
	var targetID uint64
	db.Raw("SELECT id FROM users WHERE lastname = ? AND fullname IS NULL ORDER BY id DESC LIMIT 1", lastname).Scan(&targetID)
	assert.NotZero(t, targetID, "LoveJunk-style user should have been created")
	CreateTestMembership(t, targetID, groupID, utils.ROLE_MEMBER)

	url := fmt.Sprintf("/api/memberships?groupid=%d&search=%s&jwt=%s", groupID, prefix+"_findme", token)
	req := httptest.NewRequest("GET", url, nil)
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var response map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&response)
	membersRaw, _ := response["members"].([]interface{})

	found := false
	for _, raw := range membersRaw {
		m := raw.(map[string]interface{})
		uid := uint64(m["userid"].(float64))
		if uid == targetID {
			found = true
			break
		}
	}
	assert.True(t, found, "member with NULL fullname should be found by lastname search")
}

// A LoveJunk member's full displayed name ("firstname lastname", the string ModTools
// actually shows a mod and the one they will type/paste back into search) matches no
// single column, so even after 9518/371 (firstname/lastname LIKE) a mod searching by
// the full name still gets nothing, while searching by numeric ID works. Reproduces
// the Hackney Freegle reports for users 43506372/43428022 (Discourse 9518/379).
func TestGetMembershipsSearchFullNameLoveJunk(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("lj_fullname")
	groupID := CreateTestGroup(t, prefix)

	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, token := CreateTestSession(t, modID)

	// Simulate a LoveJunk member: fullname NULL, name split across firstname/lastname.
	firstname := prefix + "_First"
	lastname := prefix + "_Last"
	settings := `{"mylocation": {"lat": 55.9533, "lng": -3.1883}}`
	res := db.Exec("INSERT INTO users (firstname, lastname, fullname, systemrole, lastlocation, settings) "+
		"VALUES (?, ?, NULL, ?, NULL, ?)", firstname, lastname, utils.SYSTEMROLE_USER, settings)
	assert.NoError(t, res.Error)
	var targetID uint64
	db.Raw("SELECT id FROM users WHERE firstname = ? AND lastname = ? AND fullname IS NULL ORDER BY id DESC LIMIT 1", firstname, lastname).Scan(&targetID)
	assert.NotZero(t, targetID, "LoveJunk-style user should have been created")
	CreateTestMembership(t, targetID, groupID, utils.ROLE_MEMBER)

	// Numeric-ID search works today - confirms the reported asymmetry.
	idURL := fmt.Sprintf("/api/memberships?groupid=%d&search=%d&jwt=%s", groupID, targetID, token)
	idReq := httptest.NewRequest("GET", idURL, nil)
	idResp, err := getApp().Test(idReq, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, idResp.StatusCode)
	var idResponse map[string]interface{}
	json.NewDecoder(idResp.Body).Decode(&idResponse)
	idMembersRaw, _ := idResponse["members"].([]interface{})
	foundByID := false
	for _, raw := range idMembersRaw {
		m := raw.(map[string]interface{})
		if uint64(m["userid"].(float64)) == targetID {
			foundByID = true
			break
		}
	}
	assert.True(t, foundByID, "member should be found by numeric ID search")

	// Search using the full displayed name, exactly as ModTools shows it and as a
	// mod would type/paste it back in - "firstname lastname".
	fullName := firstname + " " + lastname
	reqURL := fmt.Sprintf("/api/memberships?groupid=%d&search=%s&jwt=%s", groupID, url.QueryEscape(fullName), token)
	req := httptest.NewRequest("GET", reqURL, nil)
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var response map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&response)
	membersRaw, _ := response["members"].([]interface{})

	found := false
	for _, raw := range membersRaw {
		m := raw.(map[string]interface{})
		uid := uint64(m["userid"].(float64))
		if uid == targetID {
			found = true
			break
		}
	}
	assert.True(t, found, "member with NULL fullname should be found by full 'firstname lastname' search")
}

func TestGetMembershipsPendingCollection(t *testing.T) {
	prefix := uniquePrefix("mod_getpend")
	groupID := CreateTestGroup(t, prefix)

	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, token := CreateTestSession(t, modID)

	// Create a pending member.
	targetID := CreateTestUser(t, prefix+"_pend", utils.SYSTEMROLE_USER)
	createPendingMember(t, targetID, groupID)

	url := fmt.Sprintf("/api/memberships?groupid=%d&collection=Pending&jwt=%s", groupID, token)
	req := httptest.NewRequest("GET", url, nil)
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var response map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&response)
	membersRaw, _ := response["members"].([]interface{})
	assert.GreaterOrEqual(t, len(membersRaw), 1)

	found := false
	for _, raw := range membersRaw {
		m := raw.(map[string]interface{})
		uid := uint64(m["userid"].(float64))
		if uid == targetID {
			found = true
			assert.Equal(t, "Pending", m["collection"])
			break
		}
	}
	assert.True(t, found, "pending member should be in results")
}

func TestGetMembershipsMissingGroupid(t *testing.T) {
	prefix := uniquePrefix("mod_nogrp")
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, modID)

	url := fmt.Sprintf("/api/memberships?jwt=%s", token)
	req := httptest.NewRequest("GET", url, nil)
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	// Without groupid, GET returns empty list (graceful degradation).
	assert.Equal(t, 200, resp.StatusCode)
}

func TestGetMembershipsPagination(t *testing.T) {
	prefix := uniquePrefix("mod_page")
	groupID := CreateTestGroup(t, prefix)

	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, token := CreateTestSession(t, modID)

	// Create 5 members so we can paginate with limit=3.
	memberIDs := make([]uint64, 5)
	for i := 0; i < 5; i++ {
		memberIDs[i] = CreateTestUser(t, fmt.Sprintf("%s_m%d", prefix, i), utils.SYSTEMROLE_USER)
		CreateTestMembership(t, memberIDs[i], groupID, utils.ROLE_MEMBER)
	}

	// Fetch first page (limit=3).
	url := fmt.Sprintf("/api/memberships?groupid=%d&limit=3&jwt=%s", groupID, token)
	req := httptest.NewRequest("GET", url, nil)
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var page1 map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&page1)
	page1Members, _ := page1["members"].([]interface{})
	assert.Equal(t, 3, len(page1Members), "first page should return exactly limit members")

	// Context should be set (cursor for second page).
	cursor, hasCursor := page1["context"]
	assert.True(t, hasCursor, "response should include context cursor")
	assert.NotNil(t, cursor, "context should not be nil when a full page is returned")

	// Fetch second page using the cursor.
	cursorID := uint64(cursor.(float64))
	url2 := fmt.Sprintf("/api/memberships?groupid=%d&limit=3&context=%d&jwt=%s", groupID, cursorID, token)
	req2 := httptest.NewRequest("GET", url2, nil)
	resp2, err := getApp().Test(req2, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp2.StatusCode)

	var page2 map[string]interface{}
	json.NewDecoder(resp2.Body).Decode(&page2)
	page2Members, _ := page2["members"].([]interface{})
	assert.GreaterOrEqual(t, len(page2Members), 1, "second page should return at least one member")

	// No member should appear on both pages.
	page1IDs := map[uint64]bool{}
	for _, raw := range page1Members {
		m := raw.(map[string]interface{})
		page1IDs[uint64(m["id"].(float64))] = true
	}
	for _, raw := range page2Members {
		m := raw.(map[string]interface{})
		id := uint64(m["id"].(float64))
		assert.False(t, page1IDs[id], "member id %d should not appear on both pages", id)
	}
}

// GetMemberships hands the caller a context cursor whenever it returns a full page,
// including for searches. The search branches must therefore honour that cursor the same
// way the non-search branch does (TestGetMembershipsPagination above) - otherwise a client
// paging through search results sends the cursor back and is served the same top-N rows
// forever, so the list never advances past page one.
func TestGetMembershipsSearchPagination(t *testing.T) {
	prefix := uniquePrefix("mod_srchpage")
	groupID := CreateTestGroup(t, prefix)

	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, token := CreateTestSession(t, modID)

	// Create 5 members that all match the same search term, so we can paginate with limit=3.
	memberIDs := make([]uint64, 5)
	for i := 0; i < 5; i++ {
		memberIDs[i] = CreateTestUser(t, fmt.Sprintf("%s_findme_%d", prefix, i), utils.SYSTEMROLE_USER)
		CreateTestMembership(t, memberIDs[i], groupID, utils.ROLE_MEMBER)
	}

	// Fetch first page (limit=3).
	url := fmt.Sprintf("/api/memberships?groupid=%d&search=%s_findme&limit=3&jwt=%s", groupID, prefix, token)
	req := httptest.NewRequest("GET", url, nil)
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var page1 map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&page1)
	page1Members, _ := page1["members"].([]interface{})
	assert.Equal(t, 3, len(page1Members), "first page should return exactly limit members")

	cursor, hasCursor := page1["context"]
	assert.True(t, hasCursor, "response should include context cursor")
	assert.NotNil(t, cursor, "context should not be nil when a full page is returned")

	// Fetch second page using the cursor, same search term.
	cursorID := uint64(cursor.(float64))
	url2 := fmt.Sprintf("/api/memberships?groupid=%d&search=%s_findme&limit=3&context=%d&jwt=%s", groupID, prefix, cursorID, token)
	req2 := httptest.NewRequest("GET", url2, nil)
	resp2, err := getApp().Test(req2, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp2.StatusCode)

	var page2 map[string]interface{}
	json.NewDecoder(resp2.Body).Decode(&page2)
	page2Members, _ := page2["members"].([]interface{})
	assert.GreaterOrEqual(t, len(page2Members), 1, "second page should return at least one member")

	// No member may appear on both pages - if this fails, the search branch is ignoring
	// the context cursor and just re-returning the first page.
	page1IDs := map[uint64]bool{}
	for _, raw := range page1Members {
		m := raw.(map[string]interface{})
		page1IDs[uint64(m["id"].(float64))] = true
	}
	for _, raw := range page2Members {
		m := raw.(map[string]interface{})
		id := uint64(m["id"].(float64))
		assert.False(t, page1IDs[id], "member id %d should not appear on both search pages", id)
	}
}

// The numeric branch of the search - where the term is a bare userid - honours the cursor
// too. It matches a single membership, so asking for the page after that member's own id
// must come back empty rather than handing the same row out again.
func TestGetMembershipsNumericSearchPagination(t *testing.T) {
	prefix := uniquePrefix("mod_numsrch")
	groupID := CreateTestGroup(t, prefix)

	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, token := CreateTestSession(t, modID)

	memberID := CreateTestUser(t, prefix+"_member", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, memberID, groupID, utils.ROLE_MEMBER)

	// Searching the bare userid finds that one membership.
	url := fmt.Sprintf("/api/memberships?groupid=%d&search=%d&limit=10&jwt=%s", groupID, memberID, token)
	req := httptest.NewRequest("GET", url, nil)
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var page1 map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&page1)
	page1Members, _ := page1["members"].([]interface{})
	assert.Equal(t, 1, len(page1Members), "the numeric search finds the one membership")

	found := page1Members[0].(map[string]interface{})
	membershipID := uint64(found["id"].(float64))

	// Ask for what comes after it. m.id < membershipID excludes the only match, so there
	// is nothing left - without the cursor the same row would be returned again.
	url2 := fmt.Sprintf("/api/memberships?groupid=%d&search=%d&limit=10&context=%d&jwt=%s", groupID, memberID, membershipID, token)
	req2 := httptest.NewRequest("GET", url2, nil)
	resp2, err := getApp().Test(req2, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp2.StatusCode)

	var page2 map[string]interface{}
	json.NewDecoder(resp2.Body).Decode(&page2)
	page2Members, _ := page2["members"].([]interface{})
	assert.Equal(t, 0, len(page2Members), "nothing follows the only match")
}

// --- GET /memberships?collection=Happiness ---

// parseHappinessResponse decodes the happiness response wrapper and returns the members and ratings arrays.
func parseHappinessResponse(t *testing.T, resp *http.Response) ([]map[string]interface{}, []map[string]interface{}) {
	var wrapper map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&wrapper)

	var members []map[string]interface{}
	if membersRaw, ok := wrapper["members"].([]interface{}); ok {
		members = make([]map[string]interface{}, len(membersRaw))
		for i, m := range membersRaw {
			members[i] = m.(map[string]interface{})
		}
	}

	var ratings []map[string]interface{}
	if ratingsRaw, ok := wrapper["ratings"].([]interface{}); ok {
		ratings = make([]map[string]interface{}, len(ratingsRaw))
		for i, r := range ratingsRaw {
			ratings[i] = r.(map[string]interface{})
		}
	}

	return members, ratings
}

// createHappinessOutcome inserts a messages_outcomes row and returns its ID.
func createHappinessOutcome(t *testing.T, msgID uint64, happiness string, comments string) uint64 {
	db := database.DBConn
	result := db.Exec("INSERT INTO messages_outcomes (msgid, outcome, happiness, comments, reviewed) VALUES (?, 'Taken', ?, ?, 0)",
		msgID, happiness, comments)
	if result.Error != nil {
		t.Fatalf("ERROR: Failed to create happiness outcome: %v", result.Error)
	}
	var id uint64
	db.Raw("SELECT id FROM messages_outcomes WHERE msgid = ? ORDER BY id DESC LIMIT 1", msgID).Scan(&id)
	return id
}

func TestGetHappinessBasic(t *testing.T) {
	prefix := uniquePrefix("happy_basic")
	db := database.DBConn
	groupID := CreateTestGroup(t, prefix)

	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, token := CreateTestSession(t, modID)

	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, posterID, groupID, utils.ROLE_MEMBER)
	msgID := CreateTestMessage(t, posterID, groupID, prefix+" offer item", 55.95, -3.19)

	outcomeID := createHappinessOutcome(t, msgID, "Happy", "Great experience!")

	url := fmt.Sprintf("/api/memberships?groupid=%d&collection=Happiness&jwt=%s", groupID, token)
	req := httptest.NewRequest("GET", url, nil)
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	results, _ := parseHappinessResponse(t, resp)
	assert.GreaterOrEqual(t, len(results), 1)

	// Find our outcome.
	found := false
	for _, r := range results {
		if uint64(r["id"].(float64)) == outcomeID {
			found = true
			assert.Equal(t, "Happy", r["happiness"])
			assert.Equal(t, "Great experience!", r["comments"])
			assert.Equal(t, float64(0), r["reviewed"])
			assert.Equal(t, float64(groupID), r["groupid"])

			// Check nested user object.
			u, ok := r["user"].(map[string]interface{})
			assert.True(t, ok)
			assert.Equal(t, float64(posterID), u["id"])

			// Check nested message object.
			m, ok := r["message"].(map[string]interface{})
			assert.True(t, ok)
			assert.Equal(t, float64(msgID), m["id"])
			break
		}
	}
	assert.True(t, found, "happiness outcome should be in results")

	// Cleanup.
	db.Exec("DELETE FROM messages_outcomes WHERE id = ?", outcomeID)
}

// A post that rippled INTO a group must NOT appear in that group's Feedback
// (Happiness) list — only the group where it ORIGINATED should show it. The
// rippled-in copy has an Approved messages_groups row with rippled_in = 1, and
// getHappinessMembers filters those out. Discourse 9808/633 (Neville).
func TestGetHappinessExcludesRippledInCopies(t *testing.T) {
	prefix := uniquePrefix("happy_ripple")
	db := database.DBConn

	originGroup := CreateTestGroup(t, prefix+"_origin")
	rippledGroup := CreateTestGroup(t, prefix+"_rippled")

	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, posterID, originGroup, utils.ROLE_MEMBER)

	// Native post on originGroup (origin messages_groups row, rippled_in = 0).
	msgID := CreateTestMessage(t, posterID, originGroup, prefix+" offer item", 55.95, -3.19)
	outcomeID := createHappinessOutcome(t, msgID, "Happy", "Great experience!")

	// The SAME post ripples INTO rippledGroup: an Approved copy, rippled_in = 1.
	db.Exec("INSERT INTO messages_groups (msgid, groupid, collection, arrival, rippled_in) "+
		"VALUES (?, ?, 'Approved', NOW(), 1)", msgID, rippledGroup)

	// A moderator of the RIPPLED-INTO group must NOT see the item in Feedback.
	rippledModID := CreateTestUser(t, prefix+"_rmod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, rippledModID, rippledGroup, utils.ROLE_MODERATOR)
	_, rippledToken := CreateTestSession(t, rippledModID)

	resp, err := getApp().Test(httptest.NewRequest("GET",
		fmt.Sprintf("/api/memberships?groupid=%d&collection=Happiness&jwt=%s", rippledGroup, rippledToken), nil), -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)
	rippledResults, _ := parseHappinessResponse(t, resp)
	for _, r := range rippledResults {
		assert.NotEqual(t, float64(outcomeID), r["id"], "rippled-in item must not show in the rippled-into group's Feedback")
	}

	// The ORIGIN group's moderator still sees it.
	originModID := CreateTestUser(t, prefix+"_omod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, originModID, originGroup, utils.ROLE_MODERATOR)
	_, originToken := CreateTestSession(t, originModID)

	resp2, err := getApp().Test(httptest.NewRequest("GET",
		fmt.Sprintf("/api/memberships?groupid=%d&collection=Happiness&jwt=%s", originGroup, originToken), nil), -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp2.StatusCode)
	originResults, _ := parseHappinessResponse(t, resp2)
	foundInOrigin := false
	for _, r := range originResults {
		if uint64(r["id"].(float64)) == outcomeID {
			foundInOrigin = true
			break
		}
	}
	assert.True(t, foundInOrigin, "origin group's Feedback should still include the item")

	// Cleanup.
	db.Exec("DELETE FROM messages_outcomes WHERE id = ?", outcomeID)
}

func TestGetHappinessFilterHappy(t *testing.T) {
	prefix := uniquePrefix("happy_filt")
	db := database.DBConn
	groupID := CreateTestGroup(t, prefix)

	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, token := CreateTestSession(t, modID)

	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, posterID, groupID, utils.ROLE_MEMBER)
	msgID1 := CreateTestMessage(t, posterID, groupID, prefix+" happy item", 55.95, -3.19)
	msgID2 := CreateTestMessage(t, posterID, groupID, prefix+" unhappy item", 55.95, -3.19)

	happyID := createHappinessOutcome(t, msgID1, "Happy", "Loved it!")
	unhappyID := createHappinessOutcome(t, msgID2, "Unhappy", "Bad experience")

	// Filter=Happy should only return happy outcomes.
	url := fmt.Sprintf("/api/memberships?groupid=%d&collection=Happiness&filter=Happy&jwt=%s", groupID, token)
	req := httptest.NewRequest("GET", url, nil)
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	results, _ := parseHappinessResponse(t, resp)

	foundHappy := false
	foundUnhappy := false
	for _, r := range results {
		id := uint64(r["id"].(float64))
		if id == happyID {
			foundHappy = true
		}
		if id == unhappyID {
			foundUnhappy = true
		}
	}
	assert.True(t, foundHappy, "happy outcome should be present with Happy filter")
	assert.False(t, foundUnhappy, "unhappy outcome should NOT be present with Happy filter")

	db.Exec("DELETE FROM messages_outcomes WHERE id IN (?, ?)", happyID, unhappyID)
}

func TestGetHappinessFilterUnhappy(t *testing.T) {
	prefix := uniquePrefix("happy_unhy")
	db := database.DBConn
	groupID := CreateTestGroup(t, prefix)

	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, token := CreateTestSession(t, modID)

	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, posterID, groupID, utils.ROLE_MEMBER)
	msgID1 := CreateTestMessage(t, posterID, groupID, prefix+" happy item", 55.95, -3.19)
	msgID2 := CreateTestMessage(t, posterID, groupID, prefix+" unhappy item", 55.95, -3.19)

	happyID := createHappinessOutcome(t, msgID1, "Happy", "Good stuff")
	unhappyID := createHappinessOutcome(t, msgID2, "Unhappy", "Terrible")

	url := fmt.Sprintf("/api/memberships?groupid=%d&collection=Happiness&filter=Unhappy&jwt=%s", groupID, token)
	req := httptest.NewRequest("GET", url, nil)
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	results, _ := parseHappinessResponse(t, resp)

	foundHappy := false
	foundUnhappy := false
	for _, r := range results {
		id := uint64(r["id"].(float64))
		if id == happyID {
			foundHappy = true
		}
		if id == unhappyID {
			foundUnhappy = true
		}
	}
	assert.False(t, foundHappy, "happy outcome should NOT be present with Unhappy filter")
	assert.True(t, foundUnhappy, "unhappy outcome should be present with Unhappy filter")

	db.Exec("DELETE FROM messages_outcomes WHERE id IN (?, ?)", happyID, unhappyID)
}

func TestGetHappinessAutoCommentFiltered(t *testing.T) {
	prefix := uniquePrefix("happy_auto")
	db := database.DBConn
	groupID := CreateTestGroup(t, prefix)

	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, token := CreateTestSession(t, modID)

	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, posterID, groupID, utils.ROLE_MEMBER)
	msgID := CreateTestMessage(t, posterID, groupID, prefix+" auto item", 55.95, -3.19)

	// Auto-generated comment should be filtered out.
	autoID := createHappinessOutcome(t, msgID, "Happy", "Thanks, this has now been taken.")

	url := fmt.Sprintf("/api/memberships?groupid=%d&collection=Happiness&jwt=%s", groupID, token)
	req := httptest.NewRequest("GET", url, nil)
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	results, _ := parseHappinessResponse(t, resp)

	for _, r := range results {
		id := uint64(r["id"].(float64))
		assert.NotEqual(t, autoID, id, "auto-generated comment should be filtered out")
	}

	db.Exec("DELETE FROM messages_outcomes WHERE id = ?", autoID)
}

func TestGetHappinessAllGroups(t *testing.T) {
	prefix := uniquePrefix("happy_all")
	db := database.DBConn
	groupID := CreateTestGroup(t, prefix)

	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, token := CreateTestSession(t, modID)

	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, posterID, groupID, utils.ROLE_MEMBER)
	msgID := CreateTestMessage(t, posterID, groupID, prefix+" all groups item", 55.95, -3.19)

	outcomeID := createHappinessOutcome(t, msgID, "Happy", "All groups test!")

	// groupid=0 should return results across all mod groups.
	url := fmt.Sprintf("/api/memberships?groupid=0&collection=Happiness&jwt=%s", token)
	req := httptest.NewRequest("GET", url, nil)
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	results, _ := parseHappinessResponse(t, resp)

	found := false
	for _, r := range results {
		if uint64(r["id"].(float64)) == outcomeID {
			found = true
			break
		}
	}
	assert.True(t, found, "outcome should be found when querying all groups")

	db.Exec("DELETE FROM messages_outcomes WHERE id = ?", outcomeID)
}

func TestGetHappinessNotMod(t *testing.T) {
	prefix := uniquePrefix("happy_nmod")
	groupID := CreateTestGroup(t, prefix)

	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)
	_, token := CreateTestSession(t, userID)

	url := fmt.Sprintf("/api/memberships?groupid=%d&collection=Happiness&jwt=%s", groupID, token)
	req := httptest.NewRequest("GET", url, nil)
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 403, resp.StatusCode)
}

func TestGetHappinessNotLoggedIn(t *testing.T) {
	url := "/api/memberships?groupid=1&collection=Happiness"
	req := httptest.NewRequest("GET", url, nil)
	resp, _ := getApp().Test(req, -1)
	assert.Equal(t, 401, resp.StatusCode)
}

func TestGetHappinessOrdering(t *testing.T) {
	prefix := uniquePrefix("happy_ord")
	db := database.DBConn
	groupID := CreateTestGroup(t, prefix)

	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, token := CreateTestSession(t, modID)

	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, posterID, groupID, utils.ROLE_MEMBER)
	msgID1 := CreateTestMessage(t, posterID, groupID, prefix+" reviewed item", 55.95, -3.19)
	msgID2 := CreateTestMessage(t, posterID, groupID, prefix+" unreviewed item", 55.95, -3.19)

	reviewedID := createHappinessOutcome(t, msgID1, "Happy", "Reviewed feedback")
	unrevID := createHappinessOutcome(t, msgID2, "Happy", "Unreviewed feedback")

	// Mark one as reviewed.
	db.Exec("UPDATE messages_outcomes SET reviewed = 1 WHERE id = ?", reviewedID)

	url := fmt.Sprintf("/api/memberships?groupid=%d&collection=Happiness&jwt=%s", groupID, token)
	req := httptest.NewRequest("GET", url, nil)
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	results, _ := parseHappinessResponse(t, resp)

	// Find positions of our two outcomes.
	unrevPos := -1
	revPos := -1
	for i, r := range results {
		id := uint64(r["id"].(float64))
		if id == unrevID {
			unrevPos = i
		}
		if id == reviewedID {
			revPos = i
		}
	}

	// Unreviewed should come before reviewed (reviewed ASC).
	if unrevPos >= 0 && revPos >= 0 {
		assert.Less(t, unrevPos, revPos, "unreviewed items should come before reviewed items")
	}

	db.Exec("DELETE FROM messages_outcomes WHERE id IN (?, ?)", reviewedID, unrevID)
}

// --- Ratings in Happiness response ---

func TestGetHappinessRatingsIncluded(t *testing.T) {
	prefix := uniquePrefix("happy_rate")
	db := database.DBConn
	groupID := CreateTestGroup(t, prefix)

	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, token := CreateTestSession(t, modID)

	raterID := CreateTestUser(t, prefix+"_rater", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, raterID, groupID, utils.ROLE_MEMBER)

	rateeID := CreateTestUser(t, prefix+"_ratee", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, rateeID, groupID, utils.ROLE_MEMBER)

	// Insert a rating.
	db.Exec("INSERT INTO ratings (rater, ratee, rating, reason, text, timestamp, reviewrequired) VALUES (?, ?, 'Down', 'NoShow', 'Did not show up', NOW(), 1)",
		raterID, rateeID)

	var ratingID uint64
	db.Raw("SELECT id FROM ratings WHERE rater = ? AND ratee = ? ORDER BY id DESC LIMIT 1", raterID, rateeID).Scan(&ratingID)
	assert.NotZero(t, ratingID)

	url := fmt.Sprintf("/api/memberships?groupid=%d&collection=Happiness&jwt=%s", groupID, token)
	req := httptest.NewRequest("GET", url, nil)
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	_, ratings := parseHappinessResponse(t, resp)

	// Find our rating.
	found := false
	for _, r := range ratings {
		if uint64(r["id"].(float64)) == ratingID {
			found = true
			assert.Equal(t, float64(raterID), r["rater"])
			assert.Equal(t, float64(rateeID), r["ratee"])
			assert.Equal(t, "Down", r["rating"])
			assert.Equal(t, "NoShow", r["reason"])
			assert.Equal(t, "Did not show up", r["text"])
			assert.Equal(t, float64(1), r["reviewrequired"])
			assert.Equal(t, float64(groupID), r["groupid"])
			assert.NotEmpty(t, r["raterdisplayname"])
			assert.NotEmpty(t, r["rateedisplayname"])
			break
		}
	}
	assert.True(t, found, "rating should be in response")

	// Cleanup.
	db.Exec("DELETE FROM ratings WHERE id = ?", ratingID)
}

func TestGetHappinessRatingsRequireSameGroup(t *testing.T) {
	prefix := uniquePrefix("happy_rgrp")
	db := database.DBConn
	groupID1 := CreateTestGroup(t, prefix+"1")
	groupID2 := CreateTestGroup(t, prefix+"2")

	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID1, utils.ROLE_MODERATOR)
	_, token := CreateTestSession(t, modID)

	// Rater in group1, ratee in group2 only - should not be visible.
	raterID := CreateTestUser(t, prefix+"_rater", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, raterID, groupID1, utils.ROLE_MEMBER)

	rateeID := CreateTestUser(t, prefix+"_ratee", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, rateeID, groupID2, utils.ROLE_MEMBER)

	db.Exec("INSERT INTO ratings (rater, ratee, rating, timestamp) VALUES (?, ?, 'Up', NOW())",
		raterID, rateeID)

	var ratingID uint64
	db.Raw("SELECT id FROM ratings WHERE rater = ? AND ratee = ? ORDER BY id DESC LIMIT 1", raterID, rateeID).Scan(&ratingID)

	url := fmt.Sprintf("/api/memberships?groupid=%d&collection=Happiness&jwt=%s", groupID1, token)
	req := httptest.NewRequest("GET", url, nil)
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	_, ratings := parseHappinessResponse(t, resp)

	// Should not find the rating since rater/ratee are in different groups.
	for _, r := range ratings {
		if uint64(r["id"].(float64)) == ratingID {
			t.Error("rating should not be visible when rater and ratee are in different groups")
		}
	}

	// Cleanup.
	db.Exec("DELETE FROM ratings WHERE id = ?", ratingID)
}

// --- Member filter tests ---

func TestGetMembershipsFilterModerators(t *testing.T) {
	prefix := uniquePrefix("mf_mod")
	groupID := CreateTestGroup(t, prefix)

	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, token := CreateTestSession(t, modID)

	memberID := CreateTestUser(t, prefix+"_member", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, memberID, groupID, utils.ROLE_MEMBER)

	// Filter=2 (Moderators) returns wrapped response with members + filtercount.
	url := fmt.Sprintf("/api/memberships?groupid=%d&collection=Approved&filter=2&jwt=%s", groupID, token)
	req := httptest.NewRequest("GET", url, nil)
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)

	membersRaw := result["members"].([]interface{})

	// Should have at least the mod but not the regular member.
	found := false
	for _, raw := range membersRaw {
		m := raw.(map[string]interface{})
		uid := uint64(m["userid"].(float64))
		assert.NotEqual(t, memberID, uid, "regular member should not appear with filter=2")
		if uid == modID {
			found = true
		}
	}
	assert.True(t, found, "moderator should appear with filter=2")
}

func TestGetMembershipsFilterBouncing(t *testing.T) {
	prefix := uniquePrefix("mf_bnc")
	db := database.DBConn
	groupID := CreateTestGroup(t, prefix)

	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, token := CreateTestSession(t, modID)

	bouncingID := CreateTestUser(t, prefix+"_bounce", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, bouncingID, groupID, utils.ROLE_MEMBER)
	db.Exec("UPDATE users SET bouncing = 1 WHERE id = ?", bouncingID)

	normalID := CreateTestUser(t, prefix+"_normal", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, normalID, groupID, utils.ROLE_MEMBER)

	// Filter=3 (Bouncing) returns wrapped response with members + filtercount.
	url := fmt.Sprintf("/api/memberships?groupid=%d&collection=Approved&filter=3&jwt=%s", groupID, token)
	req := httptest.NewRequest("GET", url, nil)
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)

	// Should have filtercount.
	filtercount, ok := result["filtercount"]
	assert.True(t, ok, "response should include filtercount")
	assert.Equal(t, float64(1), filtercount, "filtercount should be 1 (one bouncing member)")

	// Should have members array.
	membersRaw, ok := result["members"]
	assert.True(t, ok, "response should include members")
	members := membersRaw.([]interface{})
	assert.Equal(t, 1, len(members), "should return exactly one bouncing member")

	m := members[0].(map[string]interface{})
	uid := uint64(m["userid"].(float64))
	assert.Equal(t, bouncingID, uid, "only bouncing member should appear with filter=3")
	assert.Equal(t, true, m["bouncing"], "bouncing field should be true")
}

func TestGetMembershipsFilterBanned(t *testing.T) {
	prefix := uniquePrefix("mf_ban")
	db := database.DBConn
	groupID := CreateTestGroup(t, prefix)

	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, token := CreateTestSession(t, modID)

	bannedID := CreateTestUser(t, prefix+"_banned", utils.SYSTEMROLE_USER)
	// V1 approach: ban stored in users_banned only, no memberships row.
	db.Exec("INSERT INTO users_banned (userid, groupid, byuser) VALUES (?, ?, ?)",
		bannedID, groupID, modID)

	// Filter=5 (Banned) should return the banned member.
	url := fmt.Sprintf("/api/memberships?groupid=%d&collection=Approved&filter=5&jwt=%s", groupID, token)
	req := httptest.NewRequest("GET", url, nil)
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var wrapper map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&wrapper)
	members, _ := wrapper["members"].([]interface{})

	found := false
	for _, raw := range members {
		m := raw.(map[string]interface{})
		uid := uint64(m["userid"].(float64))
		if uid == bannedID {
			found = true
		}
	}
	assert.True(t, found, "banned member should appear with filter=5")
}

func TestGetMembershipsBannedPaginationMissing(t *testing.T) {
	// Regression: filter=5 (Banned members list) returns a raw JSON array with no
	// pagination cursor. When a group has more banned members than the page limit, the
	// excess members are permanently unreachable. The fix must return
	// {"members":[...],"context":<cursor>} like other collections so the caller can
	// iterate through all pages.
	//
	// This test FAILS on the current code because the filter=5 branch does
	// `return c.JSON(members)` which emits a raw JSON array, not a paginated object.
	prefix := uniquePrefix("mem_banned_nopaging")
	db := database.DBConn

	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, modID)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)

	const totalBanned = 15
	const pageLimit = 10

	for i := 0; i < totalBanned; i++ {
		bannedID := CreateTestUser(t, fmt.Sprintf("%s_b%02d", prefix, i), utils.SYSTEMROLE_USER)
		createBannedMember(t, bannedID, groupID)
	}

	// Confirm setup: 15 rows in users_banned for this group.
	var dbCount int64
	db.Raw("SELECT COUNT(*) FROM users_banned WHERE groupid = ?", groupID).Scan(&dbCount)
	assert.Equal(t, int64(totalBanned), dbCount, "setup: expected %d banned rows in users_banned", totalBanned)

	// Request page 1 with limit=10 (less than totalBanned so pagination is needed).
	url := fmt.Sprintf("/api/memberships?groupid=%d&filter=5&limit=%d&jwt=%s", groupID, pageLimit, token)
	req := httptest.NewRequest("GET", url, nil)
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// BUG: filter=5 currently returns a raw JSON array via c.JSON(members), not a
	// paginated object {"members":[...],"context":<cursor>}. Decoding the raw array
	// into a map[string]interface{} produces an unmarshal error — proving the response
	// format is wrong and the caller has no cursor with which to fetch the next page.
	var result map[string]interface{}
	decodeErr := json.NewDecoder(resp.Body).Decode(&result)
	assert.NoError(t, decodeErr,
		"Banned filter (filter=5) must return a JSON object with 'members' and 'context' keys, not a raw array")

	// When the response IS a proper object, it must contain members and a context cursor.
	members, hasMembersKey := result["members"]
	assert.True(t, hasMembersKey, "response must have a 'members' key")
	if hasMembersKey {
		memberSlice, ok := members.([]interface{})
		assert.True(t, ok)
		assert.Len(t, memberSlice, pageLimit,
			"first page should contain exactly %d members (limit param)", pageLimit)
	}

	ctx, hasContextKey := result["context"]
	assert.True(t, hasContextKey, "response must have a 'context' key for pagination")
	assert.NotNil(t, ctx,
		"context must be non-nil when totalBanned (%d) > pageLimit (%d)", totalBanned, pageLimit)
}

func TestGetMembershipsBannedPaginationPage2(t *testing.T) {
	// Covers the contextID > 0 branch: when a caller passes &context=<cursor> the
	// second page should return the remaining banned members and a nil context.
	prefix := uniquePrefix("mem_banned_p2")

	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, modID)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)

	const totalBanned = 15
	const pageLimit = 10

	for i := 0; i < totalBanned; i++ {
		bannedID := CreateTestUser(t, fmt.Sprintf("%s_b%02d", prefix, i), utils.SYSTEMROLE_USER)
		createBannedMember(t, bannedID, groupID)
	}

	// Page 1 — get the cursor from the last member returned.
	url1 := fmt.Sprintf("/api/memberships?groupid=%d&filter=5&limit=%d&jwt=%s", groupID, pageLimit, token)
	req1 := httptest.NewRequest("GET", url1, nil)
	resp1, err := getApp().Test(req1, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp1.StatusCode)

	var page1 map[string]interface{}
	json.NewDecoder(resp1.Body).Decode(&page1)
	ctx1 := page1["context"]
	assert.NotNil(t, ctx1, "page 1 must return a non-nil context cursor")
	cursor := uint64(ctx1.(float64))

	// Page 2 — pass the cursor to exercise the contextID > 0 branch.
	url2 := fmt.Sprintf("/api/memberships?groupid=%d&filter=5&limit=%d&context=%d&jwt=%s",
		groupID, pageLimit, cursor, token)
	req2 := httptest.NewRequest("GET", url2, nil)
	resp2, err := getApp().Test(req2, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp2.StatusCode)

	var page2 map[string]interface{}
	json.NewDecoder(resp2.Body).Decode(&page2)

	members2, hasMembersKey := page2["members"]
	assert.True(t, hasMembersKey, "page 2 response must have a 'members' key")
	if hasMembersKey {
		memberSlice, ok := members2.([]interface{})
		assert.True(t, ok)
		remaining := totalBanned - pageLimit
		assert.Len(t, memberSlice, remaining,
			"page 2 should contain the remaining %d banned members", remaining)
	}

	// When len(members) < limit the context must be nil (no further pages).
	ctx2, hasCtx2 := page2["context"]
	assert.True(t, hasCtx2, "page 2 response must have a 'context' key")
	assert.Nil(t, ctx2, "page 2 context must be nil when all members have been returned")
}

// TestBannedListShowsV1StyleBan verifies that a V1-style ban (only in users_banned,
// no memberships row) appears in the banned list via filter=5.
func TestBannedListShowsV1StyleBan(t *testing.T) {
	prefix := uniquePrefix("ban_v1")
	db := database.DBConn
	groupID := CreateTestGroup(t, prefix)

	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, token := CreateTestSession(t, modID)

	bannedID := CreateTestUser(t, prefix+"_banned", utils.SYSTEMROLE_USER)
	// V1-style ban: only writes to users_banned, no memberships row.
	db.Exec("INSERT INTO users_banned (userid, groupid, byuser) VALUES (?, ?, ?)",
		bannedID, groupID, modID)

	url := fmt.Sprintf("/api/memberships?groupid=%d&collection=Approved&filter=5&jwt=%s", groupID, token)
	req := httptest.NewRequest("GET", url, nil)
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var wrapper map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&wrapper)
	members, _ := wrapper["members"].([]interface{})

	found := false
	for _, raw := range members {
		m := raw.(map[string]interface{})
		uid := uint64(m["userid"].(float64))
		if uid == bannedID {
			found = true
		}
	}
	assert.True(t, found, "V1-style ban (users_banned only) should appear in filter=5 list")
}

// TestBannedListMultipleUsersHaveUniqueIDs verifies that multiple banned users each get
// a unique id (userid) so the frontend can store them distinctly.
func TestBannedListMultipleUsersHaveUniqueIDs(t *testing.T) {
	prefix := uniquePrefix("ban_multi")
	db := database.DBConn
	groupID := CreateTestGroup(t, prefix)

	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, token := CreateTestSession(t, modID)

	// Ban 3 users
	var bannedIDs []uint64
	for i := 0; i < 3; i++ {
		uid := CreateTestUser(t, fmt.Sprintf("%s_banned%d", prefix, i), utils.SYSTEMROLE_USER)
		bannedIDs = append(bannedIDs, uid)
		db.Exec("INSERT INTO users_banned (userid, groupid, byuser) VALUES (?, ?, ?)",
			uid, groupID, modID)
	}

	url := fmt.Sprintf("/api/memberships?groupid=%d&collection=Approved&filter=5&jwt=%s", groupID, token)
	req := httptest.NewRequest("GET", url, nil)
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var wrapper map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&wrapper)
	membersRaw, _ := wrapper["members"].([]interface{})

	// All 3 banned users should appear.
	foundIDs := map[uint64]bool{}
	for _, raw := range membersRaw {
		m := raw.(map[string]interface{})
		uid := uint64(m["userid"].(float64))
		foundIDs[uid] = true
		// id should equal userid for banned members (no real membership row).
		id := uint64(m["id"].(float64))
		assert.Equal(t, uid, id, "banned member id should equal userid")
	}
	for _, bid := range bannedIDs {
		assert.True(t, foundIDs[bid], "banned user %d should appear in list", bid)
	}
}

// TestBannedListIsolatedByGroup verifies that a banned member in group A does NOT appear
// in group B's banned list — guards against cross-group leakage from global bans.
func TestBannedListIsolatedByGroup(t *testing.T) {
	prefix := uniquePrefix("ban_iso")
	db := database.DBConn
	groupA := CreateTestGroup(t, prefix+"_A")
	groupB := CreateTestGroup(t, prefix+"_B")

	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupA, utils.ROLE_MODERATOR)
	CreateTestMembership(t, modID, groupB, utils.ROLE_MODERATOR)
	_, token := CreateTestSession(t, modID)

	bannedID := CreateTestUser(t, prefix+"_banned", utils.SYSTEMROLE_USER)
	// Ban only in group A (V1-style, users_banned only).
	db.Exec("INSERT INTO users_banned (userid, groupid, byuser) VALUES (?, ?, ?)",
		bannedID, groupA, modID)

	// Query group B's banned list — should NOT include the user banned in group A.
	url := fmt.Sprintf("/api/memberships?groupid=%d&collection=Approved&filter=5&jwt=%s", groupB, token)
	req := httptest.NewRequest("GET", url, nil)
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var wrapper map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&wrapper)
	members, _ := wrapper["members"].([]interface{})

	for _, raw := range members {
		m := raw.(map[string]interface{})
		uid := uint64(m["userid"].(float64))
		assert.NotEqual(t, bannedID, uid, "banned member from group A must not appear in group B's list")
	}
}

// TestBanActionWritesUsersBanned verifies that banning via the API writes to both
// memberships and users_banned, so the ban appears in the filter=5 list with ban details.
func TestBanActionWritesUsersBanned(t *testing.T) {
	prefix := uniquePrefix("ban_write")
	db := database.DBConn
	groupID := CreateTestGroup(t, prefix)

	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, targetID, groupID, utils.ROLE_MEMBER)

	// Ban via API.
	body, _ := json.Marshal(map[string]interface{}{
		"action":  "Ban",
		"userid":  targetID,
		"groupid": groupID,
	})
	req := httptest.NewRequest("POST", fmt.Sprintf("/api/memberships?jwt=%s", modToken),
		bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// Verify users_banned row was created.
	var count int64
	db.Raw("SELECT COUNT(*) FROM users_banned WHERE userid = ? AND groupid = ?",
		targetID, groupID).Scan(&count)
	assert.Equal(t, int64(1), count, "Ban action should write to users_banned")

	// Verify banned member appears in filter=5 with ban date.
	url := fmt.Sprintf("/api/memberships?groupid=%d&collection=Approved&filter=5&jwt=%s", groupID, modToken)
	req2 := httptest.NewRequest("GET", url, nil)
	resp2, _ := getApp().Test(req2, -1)
	var wrapper map[string]interface{}
	json.NewDecoder(resp2.Body).Decode(&wrapper)
	members, _ := wrapper["members"].([]interface{})

	found := false
	for _, raw := range members {
		m := raw.(map[string]interface{})
		uid := uint64(m["userid"].(float64))
		if uid == targetID {
			found = true
			assert.NotNil(t, m["bandate"], "bandate should be set for Go-API ban")
		}
	}
	assert.True(t, found, "banned member should appear in filter=5 after Ban action")
}

func TestGetSpamMembersReflaggedAfterReview(t *testing.T) {
	// Member is flagged, reviewed, then flagged again after the review.
	// The second flag (reviewrequestedat) is newer than reviewedat, so they should appear.
	prefix := uniquePrefix("spam_reflag")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, targetID, groupID, utils.ROLE_MEMBER)

	// Reviewed at the same instant as the flag — flag is not newer than review, should not show.
	db.Exec("UPDATE memberships SET reviewrequestedat = NOW(), reviewedat = NOW() WHERE userid = ? AND groupid = ?",
		targetID, groupID)

	resp, _ := getApp().Test(httptest.NewRequest("GET",
		fmt.Sprintf("/api/memberships?collection=Spam&limit=50&jwt=%s", modToken), nil))
	assert.Equal(t, 200, resp.StatusCode)
	var members1 []map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&members1)
	found1 := false
	for _, m := range members1 {
		if uint64(m["userid"].(float64)) == targetID {
			found1 = true
		}
	}
	assert.False(t, found1, "Member reviewed at same time as flag should NOT appear")

	// Old reviewedat makes the flag (NOW()) newer — should now appear.
	db.Exec("UPDATE memberships SET reviewedat = DATE_SUB(NOW(), INTERVAL 60 DAY) WHERE userid = ? AND groupid = ?",
		targetID, groupID)

	resp2, _ := getApp().Test(httptest.NewRequest("GET",
		fmt.Sprintf("/api/memberships?collection=Spam&limit=50&jwt=%s", modToken), nil))
	assert.Equal(t, 200, resp2.StatusCode)
	var members2 []map[string]interface{}
	json.NewDecoder(resp2.Body).Decode(&members2)
	found2 := false
	for _, m := range members2 {
		if uint64(m["userid"].(float64)) == targetID {
			found2 = true
		}
	}
	assert.True(t, found2, "Member whose flag is newer than review should appear in spam list")
}

func TestGetSpamMembersNoButtonsBug(t *testing.T) {
	// Regression: member has reviewrequestedat set but reviewedat is more recent.
	// This means the member was reviewed after the flag — they should NOT appear in
	// the spam list. Previously the 31-day rule incorrectly returned them, but the
	// frontend's needsReview check said "already reviewed" causing blank action cards.
	prefix := uniquePrefix("spam_nobtns")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, targetID, groupID, utils.ROLE_MEMBER)

	// Flag set 60 days ago; reviewed 40 days ago (after the flag).
	// reviewedat > reviewrequestedat — member was reviewed after being flagged.
	// Both dates are old, so the previous 31-day rule would have returned this member.
	db.Exec("UPDATE memberships SET reviewrequestedat = DATE_SUB(NOW(), INTERVAL 60 DAY), reviewedat = DATE_SUB(NOW(), INTERVAL 40 DAY) WHERE userid = ? AND groupid = ?",
		targetID, groupID)

	resp, _ := getApp().Test(httptest.NewRequest("GET",
		fmt.Sprintf("/api/memberships?collection=Spam&limit=50&jwt=%s", modToken), nil))
	assert.Equal(t, 200, resp.StatusCode)
	var members []map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&members)
	found := false
	for _, m := range members {
		if uint64(m["userid"].(float64)) == targetID {
			found = true
		}
	}
	assert.False(t, found, "Member reviewed after flag (reviewedat > reviewrequestedat) should NOT appear — no buttons bug")
}

func TestGetSpamMembersStaleFlag(t *testing.T) {
	prefix := uniquePrefix("spam_stale")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, targetID, groupID, utils.ROLE_MEMBER)

	// flagged 60 days ago, never reviewed — should show
	// (reviewedat IS NULL means never reviewed, regardless of how old the flag is).
	db.Exec("UPDATE memberships SET reviewrequestedat = DATE_SUB(NOW(), INTERVAL 60 DAY), reviewedat = NULL WHERE userid = ? AND groupid = ?",
		targetID, groupID)

	resp, _ := getApp().Test(httptest.NewRequest("GET",
		fmt.Sprintf("/api/memberships?collection=Spam&limit=50&jwt=%s", modToken), nil))
	assert.Equal(t, 200, resp.StatusCode)
	var members []map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&members)
	found := false
	for _, m := range members {
		if uint64(m["userid"].(float64)) == targetID {
			found = true
		}
	}
	assert.True(t, found, "Never-reviewed flagged member should appear regardless of flag age")
}

func TestGetSpamMembersCrossGroup(t *testing.T) {
	prefix := uniquePrefix("spam_crossgrp")
	db := database.DBConn

	// Create two groups. Mod only moderates group1.
	group1ID := CreateTestGroup(t, prefix+"_g1")
	group2ID := CreateTestGroup(t, prefix+"_g2")
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, group1ID, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	// Target user is on both groups.
	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, targetID, group1ID, utils.ROLE_MEMBER)
	CreateTestMembership(t, targetID, group2ID, utils.ROLE_MEMBER)

	// Flag target for review on BOTH groups.
	db.Exec("UPDATE memberships SET reviewrequestedat = NOW(), reviewreason = 'Test cross-group' WHERE userid = ? AND groupid IN ?",
		targetID, []uint64{group1ID, group2ID})

	// mod should only see flagged memberships on groups they moderate.
	resp, _ := getApp().Test(httptest.NewRequest("GET",
		fmt.Sprintf("/api/memberships?collection=Spam&limit=50&jwt=%s", modToken), nil))
	assert.Equal(t, 200, resp.StatusCode)

	var members []map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&members)

	foundGroup1 := false
	foundGroup2 := false
	for _, m := range members {
		if uint64(m["userid"].(float64)) == targetID {
			gid := uint64(m["groupid"].(float64))
			if gid == group1ID {
				foundGroup1 = true
			}
			if gid == group2ID {
				foundGroup2 = true
			}
		}
	}

	assert.True(t, foundGroup1, "Should see flagged membership on mod's own group")
	assert.False(t, foundGroup2, "Should NOT see flagged membership on group mod doesn't moderate")
}

func TestMemberSearchWithoutGroup(t *testing.T) {
	// searching memberships with groupid=0 should search across all
	// of the mod's groups.
	prefix := uniquePrefix("memsearch_nogrp")

	groupID := CreateTestGroup(t, prefix)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, token := CreateTestSession(t, modID)

	// Create a member with a distinct name on this group.
	targetID := CreateTestUser(t, prefix+"_findable", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, targetID, groupID, utils.ROLE_MEMBER)

	// Search WITHOUT specifying groupid — should fall through to cross-group search.
	url := fmt.Sprintf("/api/memberships?collection=Approved&search=%s&jwt=%s", prefix+"_findable", token)
	req := httptest.NewRequest("GET", url, nil)
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var response map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&response)
	membersRaw, _ := response["members"].([]interface{})
	assert.GreaterOrEqual(t, len(membersRaw), 1, "Should find at least one member")

	found := false
	for _, raw := range membersRaw {
		m := raw.(map[string]interface{})
		uid := uint64(m["userid"].(float64))
		if uid == targetID {
			found = true
			break
		}
	}
	assert.True(t, found, "Should find member across mod's groups when groupid=0")
}

func TestGetMembershipsReturnsEngagement(t *testing.T) {
	prefix := uniquePrefix("mem_engage")
	db := database.DBConn

	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	_, modToken := CreateTestSession(t, modID)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)

	memberID := CreateTestUser(t, prefix+"_member", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, memberID, groupID, utils.ROLE_MEMBER)

	// Set engagement value directly in users table.
	db.Exec("UPDATE users SET engagement = 'Frequent' WHERE id = ?", memberID)

	// Fetch members as mod.
	url := fmt.Sprintf("/api/memberships?groupid=%d&collection=Approved&jwt=%s", groupID, modToken)
	req := httptest.NewRequest("GET", url, nil)
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var response map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&response)
	membersRaw, _ := response["members"].([]interface{})

	found := false
	for _, raw := range membersRaw {
		m := raw.(map[string]interface{})
		uid := uint64(m["userid"].(float64))
		if uid == memberID {
			found = true
			assert.Equal(t, "Frequent", m["engagement"], "Should return engagement field")
			break
		}
	}
	assert.True(t, found, "Should find member in results")
}

func TestLeaveApprovedMemberQueuesModmail(t *testing.T) {
	// "Leave Approved Member" should send modmail without changing membership.
	// PHP memberships.php line 291-294 calls $u->mail() only.
	prefix := uniquePrefix("LeaveMail")
	db := database.DBConn

	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	memberID := CreateTestUser(t, prefix+"_member", utils.SYSTEMROLE_USER)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	CreateTestMembership(t, memberID, groupID, utils.ROLE_MEMBER)
	_, modToken := CreateTestSession(t, modID)

	// Verify member is Approved before
	var collBefore string
	db.Raw("SELECT collection FROM memberships WHERE userid = ? AND groupid = ?", memberID, groupID).Scan(&collBefore)
	assert.Equal(t, "Approved", collBefore)

	// Send "Leave Approved Member" with a subject/body
	body := fmt.Sprintf(`{"action":"Leave Approved Member","userid":%d,"groupid":%d,"subject":"Test modmail","body":"Hello member"}`, memberID, groupID)
	req := httptest.NewRequest("POST", "/api/memberships?jwt="+modToken, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req)
	assert.Equal(t, 200, resp.StatusCode)

	// Membership should still be Approved (not changed)
	var collAfter string
	db.Raw("SELECT collection FROM memberships WHERE userid = ? AND groupid = ?", memberID, groupID).Scan(&collAfter)
	assert.Equal(t, "Approved", collAfter, "Leave Approved Member should NOT change membership collection")

	// A background task should have been queued
	var taskCount int64
	db.Raw("SELECT COUNT(*) FROM background_tasks WHERE task_type = 'email_mod_stdmsg' AND JSON_EXTRACT(data, '$.userid') = ? AND JSON_EXTRACT(data, '$.action') = 'Leave Approved Member'",
		memberID).Scan(&taskCount)
	assert.Greater(t, taskCount, int64(0), "Should queue a background task for modmail")
	// V1 parity: Leave Approved Member only calls $u->mail(), no log entry is written.
}

func TestGetRelatedMembers(t *testing.T) {
	prefix := uniquePrefix("mem_related")
	db := database.DBConn

	// Create a mod with a group.
	groupID := CreateTestGroup(t, prefix)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	// Create two regular users in the group.
	user1ID := CreateTestUser(t, prefix+"_u1", utils.SYSTEMROLE_USER)
	user2ID := CreateTestUser(t, prefix+"_u2", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, user1ID, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, user2ID, groupID, utils.ROLE_MEMBER)

	// Add logins so they pass the filter.
	db.Exec("INSERT INTO users_logins (userid, type, uid) VALUES (?, 'Native', ?)", user1ID, prefix+"_u1_login")
	db.Exec("INSERT INTO users_logins (userid, type, uid) VALUES (?, 'Native', ?)", user2ID, prefix+"_u2_login")
	defer db.Exec("DELETE FROM users_logins WHERE uid IN (?, ?)", prefix+"_u1_login", prefix+"_u2_login")

	// Ensure canonical ordering.
	u1, u2 := user1ID, user2ID
	if u1 > u2 {
		u1, u2 = u2, u1
	}

	db.Exec("INSERT INTO users_related (user1, user2, notified) VALUES (?, ?, 0)", u1, u2)
	defer db.Exec("DELETE FROM users_related WHERE user1 = ? AND user2 = ?", u1, u2)

	// Fetch related members.
	url := fmt.Sprintf("/api/memberships?collection=Related&jwt=%s", modToken)
	req := httptest.NewRequest("GET", url, nil)
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var result []map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	assert.GreaterOrEqual(t, len(result), 1, "Should return at least one related pair")

	// Find our specific pair — API returns {id, user1, user2, reason}.
	var found bool
	for _, entry := range result {
		entryU1 := uint64(entry["user1"].(float64))
		entryU2 := uint64(entry["user2"].(float64))

		if entryU1 == u1 && entryU2 == u2 {
			found = true
			assert.NotNil(t, entry["id"], "Should have id")
			break
		}
	}
	assert.True(t, found, "Should find our specific related pair")
}

// The moderator card shows why a pair was flagged, so the detector's note has to survive
// the trip through the API. Rows written by the browser-session detector have no note and
// must come back as null rather than breaking the response.
func TestGetRelatedMembersReturnsReason(t *testing.T) {
	prefix := uniquePrefix("mem_related_reason")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	user1ID := CreateTestUser(t, prefix+"_u1", utils.SYSTEMROLE_USER)
	user2ID := CreateTestUser(t, prefix+"_u2", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, user1ID, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, user2ID, groupID, utils.ROLE_MEMBER)

	db.Exec("INSERT INTO users_logins (userid, type, uid) VALUES (?, 'Native', ?)", user1ID, prefix+"_u1_login")
	db.Exec("INSERT INTO users_logins (userid, type, uid) VALUES (?, 'Native', ?)", user2ID, prefix+"_u2_login")
	defer db.Exec("DELETE FROM users_logins WHERE uid IN (?, ?)", prefix+"_u1_login", prefix+"_u2_login")

	u1, u2 := user1ID, user2ID
	if u1 > u2 {
		u1, u2 = u2, u1
	}

	reason := "Both accounts gave the same mobile number (ending 0373) in chat. " +
		"#1: 2 messages, 14 May 2026 to 25 Jul 2026. #2: 1 message on 29 Aug 2026."
	db.Exec("INSERT INTO users_related (user1, user2, notified, reason) VALUES (?, ?, 0, ?)", u1, u2, reason)
	defer db.Exec("DELETE FROM users_related WHERE user1 = ? AND user2 = ?", u1, u2)

	url := fmt.Sprintf("/api/memberships?collection=Related&jwt=%s", modToken)
	req := httptest.NewRequest("GET", url, nil)
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var result []map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)

	var found bool
	for _, entry := range result {
		if uint64(entry["user1"].(float64)) == u1 && uint64(entry["user2"].(float64)) == u2 {
			found = true
			assert.Equal(t, reason, entry["reason"], "The detector's note should reach the mod")
			break
		}
	}
	assert.True(t, found, "Should find the pair we inserted")
}

func TestGetRelatedMembersFiltersByGroup(t *testing.T) {
	prefix := uniquePrefix("mem_rel_grp")
	db := database.DBConn

	// Create two groups.
	group1ID := CreateTestGroup(t, prefix+"_g1")
	group2ID := CreateTestGroup(t, prefix+"_g2")

	// Mod only moderates group1.
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, group1ID, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	// Create users in group2 only.
	user1ID := CreateTestUser(t, prefix+"_u1", utils.SYSTEMROLE_USER)
	user2ID := CreateTestUser(t, prefix+"_u2", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, user1ID, group2ID, utils.ROLE_MEMBER)
	CreateTestMembership(t, user2ID, group2ID, utils.ROLE_MEMBER)

	db.Exec("INSERT INTO users_logins (userid, type, uid) VALUES (?, 'Native', ?)", user1ID, prefix+"_u1_login")
	db.Exec("INSERT INTO users_logins (userid, type, uid) VALUES (?, 'Native', ?)", user2ID, prefix+"_u2_login")
	defer db.Exec("DELETE FROM users_logins WHERE uid IN (?, ?)", prefix+"_u1_login", prefix+"_u2_login")

	u1, u2 := user1ID, user2ID
	if u1 > u2 {
		u1, u2 = u2, u1
	}
	db.Exec("INSERT INTO users_related (user1, user2, notified) VALUES (?, ?, 0)", u1, u2)
	defer db.Exec("DELETE FROM users_related WHERE user1 = ? AND user2 = ?", u1, u2)

	// Fetch with group1 filter — should NOT find the pair since users are in group2.
	url := fmt.Sprintf("/api/memberships?collection=Related&groupid=%d&jwt=%s", group1ID, modToken)
	req := httptest.NewRequest("GET", url, nil)
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var result []map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)

	// Should not find our pair in group1 — API returns {id, user1, user2}.
	for _, entry := range result {
		entryU1 := uint64(entry["user1"].(float64))
		entryU2 := uint64(entry["user2"].(float64))
		assert.False(t,
			entryU1 == u1 && entryU2 == u2,
			"Should NOT find related pair in wrong group")
	}
}

func TestGetRelatedMembersExcludesDeletedUser(t *testing.T) {
	prefix := uniquePrefix("mem_rel_del")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	user1ID := CreateTestUser(t, prefix+"_u1", utils.SYSTEMROLE_USER)
	user2ID := CreateTestUser(t, prefix+"_u2", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, user1ID, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, user2ID, groupID, utils.ROLE_MEMBER)

	db.Exec("INSERT INTO users_logins (userid, type, uid) VALUES (?, 'Native', ?)", user1ID, prefix+"_u1_login")
	db.Exec("INSERT INTO users_logins (userid, type, uid) VALUES (?, 'Native', ?)", user2ID, prefix+"_u2_login")
	defer db.Exec("DELETE FROM users_logins WHERE uid IN (?, ?)", prefix+"_u1_login", prefix+"_u2_login")

	u1, u2 := user1ID, user2ID
	if u1 > u2 {
		u1, u2 = u2, u1
	}

	db.Exec("INSERT INTO users_related (user1, user2, notified) VALUES (?, ?, 0)", u1, u2)
	defer db.Exec("DELETE FROM users_related WHERE user1 = ? AND user2 = ?", u1, u2)

	// Soft-delete u2 — simulates the user being deleted but still in users_related.
	db.Exec("UPDATE users SET deleted = NOW() WHERE id = ?", u2)
	defer db.Exec("UPDATE users SET deleted = NULL WHERE id = ?", u2)

	url := fmt.Sprintf("/api/memberships?collection=Related&jwt=%s", modToken)
	req := httptest.NewRequest("GET", url, nil)
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var result []map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)

	for _, entry := range result {
		entryU1 := uint64(entry["user1"].(float64))
		entryU2 := uint64(entry["user2"].(float64))
		assert.False(t,
			entryU1 == u1 && entryU2 == u2,
			"Should be false — Deleted user (u2=%d) must not appear in Related Members list", u2)
	}
}

func TestGetRelatedMembersExcludesDeletedUser1(t *testing.T) {
	prefix := uniquePrefix("mem_rel_del1")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	user1ID := CreateTestUser(t, prefix+"_u1", utils.SYSTEMROLE_USER)
	user2ID := CreateTestUser(t, prefix+"_u2", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, user1ID, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, user2ID, groupID, utils.ROLE_MEMBER)

	db.Exec("INSERT INTO users_logins (userid, type, uid) VALUES (?, 'Native', ?)", user1ID, prefix+"_u1_login")
	db.Exec("INSERT INTO users_logins (userid, type, uid) VALUES (?, 'Native', ?)", user2ID, prefix+"_u2_login")
	defer db.Exec("DELETE FROM users_logins WHERE uid IN (?, ?)", prefix+"_u1_login", prefix+"_u2_login")

	u1, u2 := user1ID, user2ID
	if u1 > u2 {
		u1, u2 = u2, u1
	}

	db.Exec("INSERT INTO users_related (user1, user2, notified) VALUES (?, ?, 0)", u1, u2)
	defer db.Exec("DELETE FROM users_related WHERE user1 = ? AND user2 = ?", u1, u2)

	// Soft-delete u1 (the left-hand user) — exercises the NEW second-side join:
	// INNER JOIN users u1 ON users_related.user1 = u1.id AND u1.deleted IS NULL
	db.Exec("UPDATE users SET deleted = NOW() WHERE id = ?", u1)
	defer db.Exec("UPDATE users SET deleted = NULL WHERE id = ?", u1)

	url := fmt.Sprintf("/api/memberships?collection=Related&jwt=%s", modToken)
	req := httptest.NewRequest("GET", url, nil)
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var result []map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)

	for _, entry := range result {
		entryU1 := uint64(entry["user1"].(float64))
		entryU2 := uint64(entry["user2"].(float64))
		assert.False(t,
			entryU1 == u1 && entryU2 == u2,
			"Should be false — Deleted user (u1=%d) must not appear in Related Members list", u1)
	}
}

func TestDeleteMembershipsModBansMember(t *testing.T) {
	prefix := uniquePrefix("mem_ban")
	db := database.DBConn

	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	memberID := CreateTestUser(t, prefix+"_member", utils.SYSTEMROLE_USER)
	_, modToken := CreateTestSession(t, modID)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, modID, groupID, utils.ROLE_OWNER)
	CreateTestMembership(t, memberID, groupID, utils.ROLE_MEMBER)

	// Mod bans member — DELETE /memberships with ban: true.
	body := map[string]interface{}{
		"userid":  memberID,
		"groupid": groupID,
		"ban":     true,
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/memberships?jwt=%s", modToken)
	req := httptest.NewRequest("DELETE", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// Verify no memberships row at all (V1 deletes it on ban).
	var memberCount int64
	db.Raw("SELECT COUNT(*) FROM memberships WHERE userid = ? AND groupid = ?",
		memberID, groupID).Scan(&memberCount)
	assert.Equal(t, int64(0), memberCount, "Ban should delete the memberships row entirely")

	// Verify users_banned record exists.
	var ubCount int64
	db.Raw("SELECT COUNT(*) FROM users_banned WHERE userid = ? AND groupid = ?",
		memberID, groupID).Scan(&ubCount)
	assert.Equal(t, int64(1), ubCount, "users_banned record should exist")

	// Verify banned member appears in filter=5 list.
	listURL := fmt.Sprintf("/api/memberships?groupid=%d&filter=5&jwt=%s", groupID, modToken)
	listReq := httptest.NewRequest("GET", listURL, nil)
	listResp, err := getApp().Test(listReq)
	assert.NoError(t, err)
	assert.Equal(t, 200, listResp.StatusCode)

	var listWrapper map[string]interface{}
	json.NewDecoder(listResp.Body).Decode(&listWrapper)
	bannedMembers, _ := listWrapper["members"].([]interface{})
	found := false
	for _, raw := range bannedMembers {
		m := raw.(map[string]interface{})
		if uint64(m["userid"].(float64)) == memberID {
			found = true
		}
	}
	assert.True(t, found, "Banned member should appear in filter=5 (Banned) list")

	// Verify ban log entry exists with correct text.
	logEntry := findLog(db, "Group", "Left", memberID)
	if assert.NotNil(t, logEntry, "Ban should create a Group/Left log entry") {
		assert.Equal(t, "via ban", *logEntry.Text, "Ban log text should be 'via ban'")
	}
}

func TestGetMembershipsFilterModmails(t *testing.T) {
	prefix := uniquePrefix("mf_mm")
	db := database.DBConn
	groupID := CreateTestGroup(t, prefix)

	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, token := CreateTestSession(t, modID)

	// Create two regular members; backdate member1 so member2 is unambiguously the newer joiner.
	member1ID := CreateTestUser(t, prefix+"_m1", utils.SYSTEMROLE_USER)
	m1ship := CreateTestMembership(t, member1ID, groupID, utils.ROLE_MEMBER)
	db.Exec("UPDATE memberships SET added = DATE_SUB(NOW(), INTERVAL 2 HOUR) WHERE id = ?", m1ship)
	member2ID := CreateTestUser(t, prefix+"_m2", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, member2ID, groupID, utils.ROLE_MEMBER)
	member3ID := CreateTestUser(t, prefix+"_m3", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, member3ID, groupID, utils.ROLE_MEMBER)

	// Insert modmail records via logs (the authoritative source; users_modmails is pruned at 30 days).
	// member3 has no log entry and must be excluded by the filter.
	db.Exec("INSERT INTO logs (type, subtype, groupid, user, byuser, timestamp, text) VALUES ('User', 'Mailed', ?, ?, ?, '2026-01-01 10:00:00', 'test modmail')", groupID, member1ID, modID)
	db.Exec("INSERT INTO logs (type, subtype, groupid, user, byuser, timestamp, text) VALUES ('User', 'Mailed', ?, ?, ?, '2026-03-01 10:00:00', 'test modmail')", groupID, member2ID, modID)

	url := fmt.Sprintf("/api/memberships?groupid=%d&filter=6&jwt=%s", groupID, token)
	req := httptest.NewRequest("GET", url, nil)
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var members []map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&members)

	// Should contain only the two members who have modmails (not member3).
	assert.Equal(t, 2, len(members), "filter=6 should return only members with modmails")

	// Results are ordered by join date DESC (newest joiner first).
	// member2 joined more recently than member1 (member1 was backdated 2h).
	assert.Equal(t, float64(member2ID), members[0]["userid"].(float64), "member2 should be first (most recently joined)")
	assert.Equal(t, float64(member1ID), members[1]["userid"].(float64), "member1 should be second (older join date)")

	// Both should have lastmodmail populated.
	assert.NotNil(t, members[0]["lastmodmail"], "lastmodmail should be populated")
	assert.NotNil(t, members[1]["lastmodmail"], "lastmodmail should be populated")
}

func TestGetMembershipsModmailFilterOrderAndLimit(t *testing.T) {
	// Regression test for bug in topic 9518 post 239:
	// filter=6 (Received mod mails) returns results ordered by mod-mail timestamp
	// (lastmodmail DESC) instead of by join date (m.added DESC), and previously
	// capped results at the caller's limit even when more members exist.
	//
	// Anti-correlation setup (25 members):
	//   memberIDs[0]  joined 1h ago  (newest joiner) → modmail 25h ago (oldest mail)
	//   memberIDs[24] joined 25h ago (oldest joiner)  → modmail  1h ago (newest mail)
	//
	// Correct result (by join date DESC): memberIDs[0] first, memberIDs[24] last.
	// Buggy  result (by lastmodmail DESC): memberIDs[24] first, memberIDs[0] last.
	prefix := uniquePrefix("mf_ord")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, token := CreateTestSession(t, modID)

	const memberCount = 25
	memberIDs := make([]uint64, memberCount)

	for i := 0; i < memberCount; i++ {
		uid := CreateTestUser(t, fmt.Sprintf("%s_m%d", prefix, i), utils.SYSTEMROLE_USER)
		memberIDs[i] = uid

		// Back-date the membership so memberIDs[0] (i=0) joined most recently.
		membershipID := CreateTestMembership(t, uid, groupID, utils.ROLE_MEMBER)
		joinHoursAgo := i + 1
		db.Exec("UPDATE memberships SET added = DATE_SUB(NOW(), INTERVAL ? HOUR) WHERE id = ?",
			joinHoursAgo, membershipID)

		// Anti-correlated modmail: oldest joiner (i=24) gets newest modmail (1h ago).
		// Insert via logs (the authoritative source; users_modmails is pruned at 30 days).
		mailHoursAgo := memberCount - i
		db.Exec(
			"INSERT INTO logs (type, subtype, groupid, user, byuser, timestamp, text) VALUES ('User', 'Mailed', ?, ?, ?, DATE_SUB(NOW(), INTERVAL ? HOUR), 'test modmail')",
			groupID, uid, modID, mailHoursAgo,
		)
	}

	url := fmt.Sprintf("/api/memberships?groupid=%d&filter=6&limit=50&jwt=%s", groupID, token)
	req := httptest.NewRequest("GET", url, nil)
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var members []map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&members)

	// (a) All 25 members must be returned — limit=50 should not be overridden to 20.
	assert.GreaterOrEqual(t, len(members), memberCount,
		"filter=6 with limit=50 should return all %d members with modmails", memberCount)

	// (b) Results must be ordered by join date (m.added) DESC — newest joiner first.
	// With the bug the order is lastmodmail DESC, so memberIDs[24] (oldest joiner,
	// newest modmail) appears first instead of memberIDs[0] (newest joiner, oldest modmail).
	if len(members) >= 1 {
		firstUserID := uint64(members[0]["userid"].(float64))
		assert.Equal(t, memberIDs[0], firstUserID,
			"first result should be the most-recently-joined member (join-date DESC order); "+
				"got userid %d but expected %d — endpoint is sorting by mod-mail timestamp instead of join date",
			firstUserID, memberIDs[0])
	}
	if len(members) >= memberCount {
		lastUserID := uint64(members[memberCount-1]["userid"].(float64))
		assert.Equal(t, memberIDs[memberCount-1], lastUserID,
			"last result should be the oldest-joined member (join-date DESC order)")
	}
}

// TestGetMembershipsFilter6OldModmailPruned is an AssertFlip failing test for issue 9518.
//
// Bug: filter=6 (Received mod mails) omits members whose only modmails are older than
// ~30 days.  The root cause is that users_modmails entries are pruned at 30 days by the
// users:update-modmails cron, and the filter=6 query uses INNER JOIN users_modmails
// (no date guard).  Members with no surviving users_modmails row are silently excluded.
//
// AssertFlip Step 2 (inverted): asserts the correct behaviour — the member MUST appear —
// and therefore FAILS on the current buggy code, proving the regression exists.
//
// Fix: replace the INNER JOIN users_modmails with a join on the logs table, which is not
// pruned, using the same type/subtype criteria as UserModMailsService.
func TestGetMembershipsFilter6OldModmailPruned(t *testing.T) {
	prefix := uniquePrefix("mf_pruned")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)

	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, token := CreateTestSession(t, modID)

	memberID := CreateTestUser(t, prefix+"_member", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, memberID, groupID, utils.ROLE_MEMBER)

	// Seed a logs entry representing a modmail (User/Mailed) from 35 days ago.
	// This simulates a real modmail action whose users_modmails entry has since been
	// pruned by the 30-day cron.  We deliberately do NOT insert into users_modmails.
	result := db.Exec(
		"INSERT INTO logs (type, subtype, groupid, user, byuser, timestamp, text) "+
			"VALUES ('User', 'Mailed', ?, ?, ?, DATE_SUB(NOW(), INTERVAL 35 DAY), 'test modmail')",
		groupID, memberID, modID,
	)
	if result.Error != nil {
		t.Fatalf("ERROR: Failed to insert logs entry: %v", result.Error)
	}

	url := fmt.Sprintf("/api/memberships?groupid=%d&filter=6&jwt=%s", groupID, token)
	req := httptest.NewRequest("GET", url, nil)
	resp, err := getApp().Test(req, -1)
	if !assert.NoError(t, err) {
		return
	}
	assert.Equal(t, 200, resp.StatusCode)

	var members []map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&members)

	// STEP 2 (inverted — this is the failing assertion that proves the bug):
	// The member received a modmail 35 days ago.  Even though the users_modmails row
	// has been pruned, the log entry still exists.  The correct behaviour is for the
	// member to appear in the filter=6 listing; the current code omits them.
	found := false
	for _, m := range members {
		if uid, ok := m["userid"].(float64); ok && uint64(uid) == memberID {
			found = true
			break
		}
	}
	assert.True(t, found,
		"member with a 35-day-old modmail log entry (users_modmails pruned) must appear in filter=6 results")
}

// --- Partner auth tests ---

func insertTestPartnerKey(t *testing.T, prefix string, domain string) string {
	db := database.DBConn
	key := prefix + "_key"
	result := db.Exec("INSERT INTO partners_keys (partner, `key`, domain) VALUES (?, ?, ?)",
		prefix+"_partner", key, domain)
	if result.Error != nil {
		t.Fatalf("ERROR: Failed to insert partner key: %v", result.Error)
	}
	return key
}

func TestPutMembershipsPartnerSubscribe(t *testing.T) {
	prefix := uniquePrefix("mem_partsub")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	email := prefix + "@user.trashnothing.com"
	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)

	// Set tnuserid on the user. It is UNIQUE in production, so release it from
	// any user left by an earlier run first.
	db.Exec("UPDATE users SET tnuserid = NULL WHERE tnuserid = ?", 12345)
	db.Exec("UPDATE users SET tnuserid = ? WHERE id = ?", 12345, userID)

	key := insertTestPartnerKey(t, prefix, "user.trashnothing.com")

	url := fmt.Sprintf("/api/memberships?partner=%s&tnuserid=12345&email=%s&groupid=%d", key, email, groupID)
	req := httptest.NewRequest("PUT", url, nil)
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	assert.Equal(t, float64(0), result["ret"])
	assert.Equal(t, "Success", result["status"])
	assert.NotNil(t, result["fduserid"], "Should return fduserid")

	// Verify membership.
	var count int64
	db.Raw("SELECT COUNT(*) FROM memberships WHERE userid = ? AND groupid = ? AND collection = 'Approved'",
		userID, groupID).Scan(&count)
	assert.Equal(t, int64(1), count)
}

func TestPutMembershipsPartnerAutoCreate(t *testing.T) {
	prefix := uniquePrefix("mem_partcreate")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	key := insertTestPartnerKey(t, prefix, "user.trashnothing.com")
	email := prefix + "-gtest@user.trashnothing.com"

	// tnuserid is UNIQUE in production. 99998 keeps this distinct from
	// apple_login_test, which claims 99999. Release it from any user left by an
	// earlier run so the auto-create below can take it.
	db.Exec("UPDATE users SET tnuserid = NULL WHERE tnuserid = ?", 99998)

	url := fmt.Sprintf("/api/memberships?partner=%s&tnuserid=99998&email=%s&groupid=%d", key, email, groupID)
	req := httptest.NewRequest("PUT", url, nil)
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	assert.Equal(t, float64(0), result["ret"])
	fduserid := result["fduserid"]
	assert.NotNil(t, fduserid, "Should return fduserid for auto-created user")

	// Verify user was created with tnuserid.
	var tnuserid uint64
	db.Raw("SELECT COALESCE(tnuserid, 0) FROM users WHERE id = ?", uint64(fduserid.(float64))).Scan(&tnuserid)
	assert.Equal(t, uint64(99998), tnuserid)

	// Verify membership.
	var count int64
	db.Raw("SELECT COUNT(*) FROM memberships WHERE userid = ? AND groupid = ? AND collection = 'Approved'",
		uint64(fduserid.(float64)), groupID).Scan(&count)
	assert.Equal(t, int64(1), count)

	// memberships_history row exists with processingrequired=1 so the batch
	// will send the welcome email — same regression as the JWT-join path.
	var pendingCount int64
	db.Raw("SELECT COUNT(*) FROM memberships_history WHERE userid = ? AND groupid = ? AND collection = 'Approved' AND processingrequired = 1",
		uint64(fduserid.(float64)), groupID).Scan(&pendingCount)
	assert.Equal(t, int64(1), pendingCount, "partner join must queue a memberships_history row with processingrequired=1")
}

func TestPutMembershipsPartnerWrongDomain(t *testing.T) {
	prefix := uniquePrefix("mem_partdom")

	groupID := CreateTestGroup(t, prefix)
	key := insertTestPartnerKey(t, prefix, "partner.com")

	url := fmt.Sprintf("/api/memberships?partner=%s&tnuserid=1&email=user@wrong.com&groupid=%d", key, groupID)
	req := httptest.NewRequest("PUT", url, nil)
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 403, resp.StatusCode)
}

func TestPutMembershipsPartnerInvalidKey(t *testing.T) {
	prefix := uniquePrefix("mem_partbad")

	groupID := CreateTestGroup(t, prefix)

	url := fmt.Sprintf("/api/memberships?partner=invalid_key&tnuserid=1&email=user@test.com&groupid=%d", groupID)
	req := httptest.NewRequest("PUT", url, nil)
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 403, resp.StatusCode)
}

// Discourse #9961: TrashNothing reported a member's join request as stuck
// "pending" because it never reached a Freegle moderator. V1 parity check
// (User::addMembership/isBanned via the legacy PHP partner handler) shows the
// original behaviour: a banned member's partner join returned ret=4 "Failed -
// likely ban", a genuine failure the partner could act on. The V2 Go port
// (putMembershipsPartner) dropped that and unconditionally returns ret=0
// "Success" for a banned member instead - no membership row, no
// memberships_history row, no log entry, nothing anywhere for a moderator to
// find, while telling the partner the join worked. Production data confirms
// this path is reachable: thousands of TN-linked (userid, groupid) pairs are
// currently banned with no corresponding membership row.
func TestPutMembershipsPartnerBannedNotFakeSuccess(t *testing.T) {
	prefix := uniquePrefix("mem_partbanned")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	email := prefix + "@user.trashnothing.com"
	tnuserid := uint64(7654322)

	db.Exec("UPDATE users SET tnuserid = NULL WHERE tnuserid = ?", tnuserid)

	key := insertTestPartnerKey(t, prefix, "user.trashnothing.com")

	// First request auto-creates the TN-linked user via the normal partner join.
	url := fmt.Sprintf("/api/memberships?partner=%s&tnuserid=%d&email=%s&groupid=%d", key, tnuserid, email, groupID)
	req := httptest.NewRequest("PUT", url, nil)
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var userID uint64
	db.Raw("SELECT id FROM users WHERE tnuserid = ?", tnuserid).Scan(&userID)
	assert.NotZero(t, userID)

	// Simulate a member who was previously banned from this group (e.g. by a
	// moderator, independently of TN) then has TN retry the join on their
	// behalf - TN has no visibility into Freegle-side bans.
	db.Exec("DELETE FROM memberships WHERE userid = ? AND groupid = ?", userID, groupID)
	db.Exec("INSERT INTO users_banned (userid, groupid, byuser) VALUES (?, ?, ?)", userID, groupID, userID)

	req2 := httptest.NewRequest("PUT", url, nil)
	resp2, err := getApp().Test(req2, -1)
	assert.NoError(t, err)

	// Inverted (correct) assertion: a banned member's join attempt must be
	// reported as a failure, not a fake Success, so the partner and the member
	// both know it did not happen.
	assert.Equal(t, fiber.StatusForbidden, resp2.StatusCode,
		"a banned member's join attempt must not be reported as Success to the partner")

	var count int64
	db.Raw("SELECT COUNT(*) FROM memberships WHERE userid = ? AND groupid = ?", userID, groupID).Scan(&count)
	assert.Equal(t, int64(0), count, "a banned member must not gain a membership row via the partner path")
}

func TestDeleteMembershipsPartnerUnsubscribe(t *testing.T) {
	prefix := uniquePrefix("mem_partunsub")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)

	// tnuserid is UNIQUE in production. Release it from any user left by an
	// earlier run before claiming it here (same pattern as
	// TestPutMembershipsPartnerSubscribe/AutoCreate) - without this, a stale row
	// left by a prior run of this test collides on this fixed value.
	tnuserid := 54321
	db.Exec("UPDATE users SET tnuserid = NULL WHERE tnuserid = ?", tnuserid)
	db.Exec("UPDATE users SET tnuserid = ? WHERE id = ?", tnuserid, userID)

	key := insertTestPartnerKey(t, prefix, "user.trashnothing.com")
	email := prefix + "_user@user.trashnothing.com"

	url := fmt.Sprintf("/api/memberships?partner=%s&tnuserid=%d&email=%s&groupid=%d", key, tnuserid, email, groupID)
	req := httptest.NewRequest("DELETE", url, nil)
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	assert.Equal(t, float64(0), result["ret"])
	assert.NotNil(t, result["fduserid"])

	// Verify membership removed.
	var count int64
	db.Raw("SELECT COUNT(*) FROM memberships WHERE userid = ? AND groupid = ?",
		userID, groupID).Scan(&count)
	assert.Equal(t, int64(0), count)

	// V1 parity: partner-driven unsubscribe must also log Group/Left.
	leftLog := findLog(db, "Group", "Left", userID)
	assert.NotNil(t, leftLog, "partner unsubscribe must log Group/Left for audit parity with V1")
	if leftLog != nil {
		assert.NotNil(t, leftLog.Text)
		if leftLog.Text != nil {
			assert.Equal(t, "via partner", *leftLog.Text)
		}
	}
}

func TestDeleteMembershipsPartnerUserNotFound(t *testing.T) {
	prefix := uniquePrefix("mem_partnotfound")

	groupID := CreateTestGroup(t, prefix)
	key := insertTestPartnerKey(t, prefix, "test.com")

	url := fmt.Sprintf("/api/memberships?partner=%s&tnuserid=0&email=nonexistent@test.com&groupid=%d", key, groupID)
	req := httptest.NewRequest("DELETE", url, nil)
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 404, resp.StatusCode)
}

func TestDeleteMembershipsPartnerWrongDomain(t *testing.T) {
	prefix := uniquePrefix("mem_partdomdel")

	groupID := CreateTestGroup(t, prefix)
	key := insertTestPartnerKey(t, prefix, "partner.com")

	url := fmt.Sprintf("/api/memberships?partner=%s&tnuserid=1&email=user@wrong.com&groupid=%d", key, groupID)
	req := httptest.NewRequest("DELETE", url, nil)
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 403, resp.StatusCode)
}

// --- Mod-add-member tests ---

func TestPutMembershipsModAddsMember(t *testing.T) {
	prefix := uniquePrefix("mem_modadd")
	db := database.DBConn

	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	memberID := CreateTestUser(t, prefix+"_member", utils.SYSTEMROLE_USER)
	_, modToken := CreateTestSession(t, modID)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, modID, groupID, utils.ROLE_OWNER)

	body := map[string]interface{}{
		"userid":  memberID,
		"groupid": groupID,
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/memberships?jwt=%s", modToken)
	req := httptest.NewRequest("PUT", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	assert.Equal(t, float64(0), result["ret"])
	assert.Equal(t, "Approved", result["addedto"])

	// Verify membership exists.
	var count int64
	db.Raw("SELECT COUNT(*) FROM memberships WHERE userid = ? AND groupid = ? AND collection = 'Approved'",
		memberID, groupID).Scan(&count)
	assert.Equal(t, int64(1), count)
}

// A moderator cannot add a TrashNothing member: they join through TrashNothing, and an add on an
// existing TrashNothing placement would turn it into a membership they never chose. Recognised
// by the tnuserid stamp or a preferred @user.trashnothing.com address.
func TestPutMembershipsModCannotAddTNMember(t *testing.T) {
	db := database.DBConn

	for _, mark := range []string{"tnuserid", "tnemail"} {
		for _, placed := range []bool{false, true} {
			prefix := uniquePrefix(fmt.Sprintf("mem_modadd_tn_%s_%v", mark, placed))
			modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
			tnID := CreateTestUser(t, prefix+"_tn", utils.SYSTEMROLE_USER)
			_, modToken := CreateTestSession(t, modID)
			groupID := CreateTestGroup(t, prefix)
			CreateTestMembership(t, modID, groupID, utils.ROLE_OWNER)

			if mark == "tnuserid" {
				db.Exec("UPDATE users SET tnuserid = ? WHERE id = ?", tnID+900000000, tnID)
			} else {
				db.Exec("UPDATE users_emails SET preferred = 0 WHERE userid = ?", tnID)
				db.Exec("INSERT INTO users_emails (userid, email, preferred) VALUES (?, ?, 1)",
					tnID, prefix+"-g1@user.trashnothing.com")
			}
			if placed {
				CreateTestMembership(t, tnID, groupID, utils.ROLE_MEMBER)
				db.Exec("UPDATE memberships SET implicit = 1, added_origin = 'tn_unaddressed' WHERE userid = ? AND groupid = ?",
					tnID, groupID)
			}

			bodyBytes, _ := json.Marshal(map[string]interface{}{"userid": tnID, "groupid": groupID})
			req := httptest.NewRequest("PUT", fmt.Sprintf("/api/memberships?jwt=%s", modToken), bytes.NewBuffer(bodyBytes))
			req.Header.Set("Content-Type", "application/json")
			resp, err := getApp().Test(req, -1)
			assert.NoError(t, err)
			assert.Equal(t, 403, resp.StatusCode, "%s placed=%v", mark, placed)

			var rows, implicit int64
			db.Raw("SELECT COUNT(*), COALESCE(MAX(implicit), 0) FROM memberships WHERE userid = ? AND groupid = ?",
				tnID, groupID).Row().Scan(&rows, &implicit)
			if placed {
				assert.Equal(t, int64(1), rows, "%s placement kept", mark)
				assert.Equal(t, int64(1), implicit, "%s placement still implicit", mark)
			} else {
				assert.Equal(t, int64(0), rows, "%s not added", mark)
			}
		}
	}
}

// TestPatchMembershipsConfigidInSettings verifies that when the frontend sends
// configid nested inside the settings object (as ModSettingsGroup.vue does),
// the memberships.configid column is updated and configid is stripped from
// the settings JSON blob.
func TestPatchMembershipsConfigidInSettings(t *testing.T) {
	prefix := uniquePrefix("mem_cfginsettings")
	db := database.DBConn

	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	_, modToken := CreateTestSession(t, modID)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, modID, groupID, utils.ROLE_OWNER)

	cfgID := createTestModConfig(t, prefix+"_cfg", modID)

	// Send configid inside settings (frontend's actual payload shape).
	body := map[string]interface{}{
		"userid":  modID,
		"groupid": groupID,
		"settings": map[string]interface{}{
			"active":   1,
			"configid": cfgID,
		},
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/memberships?jwt=%s", modToken)
	req := httptest.NewRequest("PATCH", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// memberships.configid column must be updated.
	var storedConfigID uint64
	db.Raw("SELECT configid FROM memberships WHERE userid = ? AND groupid = ?",
		modID, groupID).Scan(&storedConfigID)
	assert.Equal(t, cfgID, storedConfigID)

	// configid must be stripped from the settings JSON blob.
	var settingsJSON string
	db.Raw("SELECT settings FROM memberships WHERE userid = ? AND groupid = ?",
		modID, groupID).Scan(&settingsJSON)
	assert.NotContains(t, settingsJSON, `"configid"`)
	assert.Contains(t, settingsJSON, `"active"`)
}

func TestPatchMembershipsConfigChange(t *testing.T) {
	prefix := uniquePrefix("mem_configchange")
	db := database.DBConn

	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	_, modToken := CreateTestSession(t, modID)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, modID, groupID, utils.ROLE_OWNER)

	// Create two configs
	cfgID1 := createTestModConfig(t, prefix+"_cfg1", modID)
	cfgID2 := createTestModConfig(t, prefix+"_cfg2", modID)

	// Update membership to use first config
	body := map[string]interface{}{
		"groupid":  groupID,
		"configid": cfgID1,
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/memberships?jwt=%s", modToken)
	req := httptest.NewRequest("PATCH", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// Verify first config is set
	var configID1 uint64
	db.Raw("SELECT configid FROM memberships WHERE userid = ? AND groupid = ?",
		modID, groupID).Scan(&configID1)
	assert.Equal(t, cfgID1, configID1)

	// Change to second config
	body = map[string]interface{}{
		"groupid":  groupID,
		"configid": cfgID2,
	}
	bodyBytes, _ = json.Marshal(body)
	req = httptest.NewRequest("PATCH", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err = getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// Verify second config is now set (persistence check)
	var configID2 uint64
	db.Raw("SELECT configid FROM memberships WHERE userid = ? AND groupid = ?",
		modID, groupID).Scan(&configID2)
	assert.Equal(t, cfgID2, configID2)
}

// TestMembersWithNotesFilterNoDuplicates is an AssertFlip test for the membership filter=1
// (Members with Notes) regression.
//
// Bug: GET /membership?filter=1 uses INNER JOIN users_comments without DISTINCT, so a member
// with N notes in a group appears N times in the raw API response instead of once.
// When combined with a LIMIT, this means real members can be "pushed off" the page by
// duplicate rows for a single heavy-note member -- the consumer deduplicates by membership
// ID but the LIMIT is consumed before all distinct members are reached.
//
// STEP 2 (inverted) -- FAILS on unfixed code, PASSES after fix:
// Assert that GET /membership?filter=1 returns exactly 1 distinct member entry for a group
// where only 1 member has notes (even when that member has 6 distinct notes).
func TestMembersWithNotesFilterNoDuplicates(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("members_notes_filter")

	// Moderator who will view the members list.
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	// Target member who has 6 notes.
	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)

	groupID := CreateTestGroup(t, prefix)

	// Moderator has role in this group.
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)

	// Target is an approved member of the group.
	CreateTestMembership(t, targetID, groupID, utils.ROLE_MEMBER)

	// Insert 6 distinct notes for the target member in this group.
	for i := 1; i <= 6; i++ {
		db.Exec(
			"INSERT INTO users_comments (userid, groupid, byuserid, user1, date) VALUES (?, ?, ?, ?, NOW())",
			targetID, groupID, modID, fmt.Sprintf("Note #%d for filter test", i),
		)
	}

	// Call the memberships endpoint with filter=1 (Members with Notes).
	url := fmt.Sprintf("/api/memberships?groupid=%d&collection=Approved&filter=1&limit=20&jwt=%s",
		groupID, modToken)
	resp, err := getApp().Test(httptest.NewRequest("GET", url, nil))
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	err = json.NewDecoder(resp.Body).Decode(&result)
	assert.NoError(t, err)

	members, ok := result["members"].([]interface{})
	assert.True(t, ok, "response must have a members array")

	// STEP 2 (inverted) -- asserts CORRECT behaviour; FAILS on unfixed code:
	// Only 1 distinct member should be returned regardless of note count.
	// BUG: INNER JOIN users_comments without DISTINCT returns 6 rows (one per note),
	// so len(members) == 6 on unfixed code instead of 1.
	assert.Equal(t, 1, len(members),
		"filter=1 must return 1 distinct member entry even when that member has 6 notes "+
			"(bug: INNER JOIN without DISTINCT returns N rows per N notes, consuming the LIMIT)")

	// Each member ID must be unique (no duplicate membership rows in the response).
	if len(members) > 0 {
		seen := make(map[float64]bool)
		for _, m := range members {
			mm, isMap := m.(map[string]interface{})
			if !isMap {
				continue
			}
			mid, _ := mm["id"].(float64)
			assert.False(t, seen[mid],
				"duplicate membership ID %.0f in filter=1 response -- INNER JOIN without DISTINCT", mid)
			seen[mid] = true
		}
	}
}

// TestNotesFilterAllCommunitiesReturnsMembersWithNotes verifies that GET /memberships?filter=1
// with groupid=0 (All my communities) returns members who have notes, rather than an empty list.
//
// Bug: groupid=0 + no search returns [] immediately before even checking the filter parameter.
// Members with notes across any of the mod's groups should be returned.
func TestNotesFilterAllCommunitiesReturnsMembersWithNotes(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("notes_all_communities")

	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	memberID := CreateTestUser(t, prefix+"_member", utils.SYSTEMROLE_USER)

	groupID := CreateTestGroup(t, prefix)

	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	CreateTestMembership(t, memberID, groupID, utils.ROLE_MEMBER)

	db.Exec(
		"INSERT INTO users_comments (userid, groupid, byuserid, user1, date) VALUES (?, ?, ?, ?, NOW())",
		memberID, groupID, modID, "Note from mod",
	)

	// groupid=0 = All my communities
	url := fmt.Sprintf("/api/memberships?groupid=0&collection=Approved&filter=1&limit=20&jwt=%s", modToken)
	resp, err := getApp().Test(httptest.NewRequest("GET", url, nil))
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	err = json.NewDecoder(resp.Body).Decode(&result)
	assert.NoError(t, err)

	members, ok := result["members"].([]interface{})
	assert.True(t, ok, "response must have a members array")
	assert.Equal(t, 1, len(members),
		"filter=1 with groupid=0 must return members who have notes across all mod groups (got empty list — groupid=0 early-return bug)")
}

// TestNotesFilterAllCommunitiesExcludesNonModGroups verifies that filter=1 with groupid=0
// does not return members from groups the requester does not moderate.
func TestNotesFilterAllCommunitiesExcludesNonModGroups(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("notes_all_excl")

	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	// Member in a group the mod moderates — should appear.
	memberInModGroup := CreateTestUser(t, prefix+"_mine", utils.SYSTEMROLE_USER)
	modGroupID := CreateTestGroup(t, prefix+"_mod_group")
	CreateTestMembership(t, modID, modGroupID, utils.ROLE_MODERATOR)
	CreateTestMembership(t, memberInModGroup, modGroupID, utils.ROLE_MEMBER)
	db.Exec(
		"INSERT INTO users_comments (userid, groupid, byuserid, user1, date) VALUES (?, ?, ?, ?, NOW())",
		memberInModGroup, modGroupID, modID, "Note in mod group",
	)

	// Member in a group the mod does NOT moderate — must not appear.
	otherMod := CreateTestUser(t, prefix+"_othermod", "OtherMod")
	memberInOtherGroup := CreateTestUser(t, prefix+"_other", utils.SYSTEMROLE_USER)
	otherGroupID := CreateTestGroup(t, prefix+"_other_group")
	CreateTestMembership(t, otherMod, otherGroupID, utils.ROLE_MODERATOR)
	CreateTestMembership(t, memberInOtherGroup, otherGroupID, utils.ROLE_MEMBER)
	db.Exec(
		"INSERT INTO users_comments (userid, groupid, byuserid, user1, date) VALUES (?, ?, ?, ?, NOW())",
		memberInOtherGroup, otherGroupID, otherMod, "Note in other group",
	)

	url := fmt.Sprintf("/api/memberships?groupid=0&collection=Approved&filter=1&limit=20&jwt=%s", modToken)
	resp, err := getApp().Test(httptest.NewRequest("GET", url, nil))
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	err = json.NewDecoder(resp.Body).Decode(&result)
	assert.NoError(t, err)

	members, ok := result["members"].([]interface{})
	assert.True(t, ok, "response must have a members array")
	assert.Equal(t, 1, len(members),
		"filter=1 with groupid=0 must only return members from groups this mod moderates")

	if len(members) == 1 {
		mm, _ := members[0].(map[string]interface{})
		uid, _ := mm["userid"].(float64)
		assert.Equal(t, float64(memberInModGroup), uid,
			"returned member must be from the mod's own group, not another group")
	}
}

// TestNotesFilterAllCommunitiesPagination verifies that cursor-based pagination works for
// filter=1 with groupid=0 (All my communities).
func TestNotesFilterAllCommunitiesPagination(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("notes_all_page")

	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)

	// Create 5 members each with a note.
	var memberIDs []uint64
	for i := 0; i < 5; i++ {
		mid := CreateTestUser(t, fmt.Sprintf("%s_m%d", prefix, i), utils.SYSTEMROLE_USER)
		memberIDs = append(memberIDs, mid)
		CreateTestMembership(t, mid, groupID, utils.ROLE_MEMBER)
		db.Exec(
			"INSERT INTO users_comments (userid, groupid, byuserid, user1, date) VALUES (?, ?, ?, ?, NOW())",
			mid, groupID, modID, fmt.Sprintf("Note %d", i),
		)
	}

	// Page 1: limit=3
	url1 := fmt.Sprintf("/api/memberships?groupid=0&collection=Approved&filter=1&limit=3&jwt=%s", modToken)
	resp1, err := getApp().Test(httptest.NewRequest("GET", url1, nil))
	assert.NoError(t, err)
	assert.Equal(t, 200, resp1.StatusCode)

	var page1 map[string]interface{}
	json.NewDecoder(resp1.Body).Decode(&page1)

	members1, _ := page1["members"].([]interface{})
	assert.Equal(t, 3, len(members1), "first page must have 3 members")

	cursor, hasCursor := page1["context"]
	assert.True(t, hasCursor && cursor != nil, "first page must return a pagination cursor")

	// Page 2: use cursor
	url2 := fmt.Sprintf("/api/memberships?groupid=0&collection=Approved&filter=1&limit=3&context=%.0f&jwt=%s",
		cursor.(float64), modToken)
	resp2, err := getApp().Test(httptest.NewRequest("GET", url2, nil))
	assert.NoError(t, err)
	assert.Equal(t, 200, resp2.StatusCode)

	var page2 map[string]interface{}
	json.NewDecoder(resp2.Body).Decode(&page2)

	members2, _ := page2["members"].([]interface{})
	assert.Equal(t, 2, len(members2), "second page must have the remaining 2 members")
}

// TestDeleteMembershipsDemotesStaleModeratorSystemRole covers the systemrole
// reconciliation wired into DeleteMemberships: when a user leaves their only
// Owner/Moderator group, their now-stale Moderator systemrole must drop to User
// (user.SyncSystemRole, V1 updateSystemRole parity). Regression guard for the
// gap that left ~800 ex-mods with elevated systemrole.
func TestDeleteMembershipsDemotesStaleModeratorSystemRole(t *testing.T) {
	prefix := uniquePrefix("del_demote")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_MODERATOR)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MODERATOR) // their only mod role

	// A moderator cannot leave a group they run themselves (see
	// TestDeleteMembershipsSelfLeaveRefusedForModeratorRoles), so the removal that
	// drops their last mod role comes from an owner of the group.
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_OWNER)
	token := getToken(t, ownerID)

	body, _ := json.Marshal(map[string]interface{}{"groupid": groupID, "userid": userID})
	req := httptest.NewRequest("DELETE", "/api/memberships?jwt="+token, bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req)
	assert.Equal(t, http.StatusOK, resp.StatusCode)

	var systemrole string
	database.DBConn.Raw("SELECT systemrole FROM users WHERE id = ?", userID).Scan(&systemrole)
	assert.Equal(t, utils.SYSTEMROLE_USER, systemrole, "losing the only mod role must demote systemrole to User")
}

// TestGetMembershipsMailDelayed covers the deferral-aware suppression fields.
//
// These exist because "email delayed" and "bouncing" mean different things and
// moderators act on them differently: bouncing means the member's address is
// bad, whereas delayed means a provider has stopped accepting mail from OUR
// servers and there is nothing anyone can do but wait.
func TestGetMembershipsMailDelayed(t *testing.T) {
	prefix := uniquePrefix("mf_delay")
	db := database.DBConn
	groupID := CreateTestGroup(t, prefix)

	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, token := CreateTestSession(t, modID)

	delayedID := CreateTestUser(t, prefix+"_delayed", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, delayedID, groupID, utils.ROLE_MEMBER)

	normalID := CreateTestUser(t, prefix+"_normal", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, normalID, groupID, utils.ROLE_MEMBER)

	var suppressionID uint64
	db.Exec("INSERT INTO mail_suppressions (scope, value, provider, reason, deferred_since, first_seen, last_seen) "+
		"VALUES ('domain', ?, 'Yahoo', '421 4.7.0 [TSS04] temporarily deferred', ?, NOW(), NOW())",
		prefix+".example", "2026-08-15 16:38:00")
	db.Raw("SELECT id FROM mail_suppressions WHERE value = ?", prefix+".example").Scan(&suppressionID)

	db.Exec("INSERT INTO mail_suppressed_counts (userid, emailtype, suppressionid, count, firstat, lastat) "+
		"VALUES (?, 'digest_immediate', ?, 7, ?, NOW())",
		delayedID, suppressionID, "2026-08-15 16:38:00")
	db.Exec("INSERT INTO mail_suppressed_counts (userid, emailtype, suppressionid, count, firstat, lastat) "+
		"VALUES (?, 'chat', ?, 2, ?, NOW())",
		delayedID, suppressionID, "2026-08-16 09:00:00")

	defer func() {
		db.Exec("DELETE FROM mail_suppressed_counts WHERE userid IN (?, ?)", delayedID, normalID)
		db.Exec("DELETE FROM mail_suppressions WHERE value = ?", prefix+".example")
	}()

	url := fmt.Sprintf("/api/memberships?groupid=%d&collection=Approved&jwt=%s", groupID, token)
	req := httptest.NewRequest("GET", url, nil)
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)

	membersRaw, ok := result["members"]
	assert.True(t, ok, "response should include members")
	members := membersRaw.([]interface{})

	var sawDelayed, sawNormal bool
	for _, raw := range members {
		m := raw.(map[string]interface{})
		uid := uint64(m["userid"].(float64))

		if uid == delayedID {
			sawDelayed = true
			assert.NotNil(t, m["maildelayedsince"], "delayed member should carry a since date")
			assert.Contains(t, m["maildelayedsince"], "2026-08-15",
				"since must be when we first held mail, not when we noticed")
			assert.Equal(t, "Yahoo", m["maildelayedprovider"],
				"moderators should read the provider's name, not a piece of DNS")
			// 7 digests plus 2 chat notifications, summed across types.
			assert.Equal(t, float64(9), m["maildelayedcount"])
			// Delayed is NOT bouncing - their address is fine.
			assert.Equal(t, false, m["bouncing"])
		}

		if uid == normalID {
			sawNormal = true
			assert.Nil(t, m["maildelayedsince"], "an unaffected member must not look delayed")
			assert.Nil(t, m["maildelayedcount"])
		}
	}

	assert.True(t, sawDelayed, "the delayed member should be in the list")
	assert.True(t, sawNormal, "the unaffected member should be in the list")
}

// TestGetMembershipsMailDelayedClearedOnCatchUp proves the notice goes away
// once the catch-up has been sent, rather than sticking around for ever the
// way the legacy bouncing flag did.
func TestGetMembershipsMailDelayedClearedOnCatchUp(t *testing.T) {
	prefix := uniquePrefix("mf_dlyclr")
	db := database.DBConn
	groupID := CreateTestGroup(t, prefix)

	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, token := CreateTestSession(t, modID)

	memberID := CreateTestUser(t, prefix+"_m", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, memberID, groupID, utils.ROLE_MEMBER)

	db.Exec("INSERT INTO mail_suppressed_counts (userid, emailtype, count, firstat, lastat, caughtup_at) "+
		"VALUES (?, 'chat', 3, NOW(), NOW(), NOW())", memberID)

	defer db.Exec("DELETE FROM mail_suppressed_counts WHERE userid = ?", memberID)

	url := fmt.Sprintf("/api/memberships?groupid=%d&collection=Approved&jwt=%s", groupID, token)
	req := httptest.NewRequest("GET", url, nil)
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)

	for _, raw := range result["members"].([]interface{}) {
		m := raw.(map[string]interface{})
		if uint64(m["userid"].(float64)) == memberID {
			assert.Nil(t, m["maildelayedsince"], "a caught-up member is no longer delayed")
			return
		}
	}

	t.Fatal("member not found in list")
}

// The name-search branch pins its access path with FORCE INDEX, so these tests are
// also the guard that the named index still exists: MySQL refuses a FORCE INDEX
// naming an index it cannot find, and the endpoint would 500 on every name search.
// A behaviour test cannot read the query plan, but it can prove the hinted SQL runs.
//
// Left to itself the optimiser reads the LIMIT with ORDER BY m.id and walks the
// primary key backwards hoping to fill a page quickly. For a rare name it never
// does, so it walks the whole table: a two-hit search of one community measured
// 13.0s on production against 0.9s with the group index pinned. The searches
// moderators actually run are the rare ones. (Discourse 10179)
func TestGetMembershipsSearchAllMyCommunities(t *testing.T) {
	prefix := uniquePrefix("mod_allcomm")

	// Two communities, both moderated by the same person - the "-- Please choose --"
	// case, where the search fans out across every community they moderate.
	groupA := CreateTestGroup(t, prefix+"_a")
	groupB := CreateTestGroup(t, prefix+"_b")

	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupA, utils.ROLE_MODERATOR)
	CreateTestMembership(t, modID, groupB, utils.ROLE_MODERATOR)
	_, token := CreateTestSession(t, modID)

	// The member is only on the second community, so a search of the first alone
	// would miss them.
	targetID := CreateTestUser(t, prefix+"_findme", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, targetID, groupB, utils.ROLE_MEMBER)

	// No groupid: search every community this moderator covers.
	url := fmt.Sprintf("/api/memberships?search=%s_findme&jwt=%s", prefix, token)
	req := httptest.NewRequest("GET", url, nil)
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var response map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&response)
	membersRaw, _ := response["members"].([]interface{})

	found := false
	for _, raw := range membersRaw {
		m := raw.(map[string]interface{})
		if uint64(m["userid"].(float64)) == targetID {
			found = true
			assert.Equal(t, float64(groupB), m["groupid"], "should be found on the community they are actually on")
		}
	}
	assert.True(t, found, "a name search with no community should reach every community the mod covers")
}

// A member on a community the searcher does not moderate stays invisible to them,
// however they search. This is the behaviour behind Discourse 10179 - the report
// reads as a broken search, and it is the rule working.
func TestGetMembershipsSearchExcludesUnmoderatedCommunity(t *testing.T) {
	prefix := uniquePrefix("mod_notmine")

	mine := CreateTestGroup(t, prefix+"_mine")
	theirs := CreateTestGroup(t, prefix+"_theirs")

	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, mine, utils.ROLE_MODERATOR)
	_, token := CreateTestSession(t, modID)

	// Member of a community our moderator has nothing to do with.
	strangerID := CreateTestUser(t, prefix+"_findme", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, strangerID, theirs, utils.ROLE_MEMBER)

	// By name, across all my communities.
	byName := fmt.Sprintf("/api/memberships?search=%s_findme&jwt=%s", prefix, token)
	req := httptest.NewRequest("GET", byName, nil)
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)
	var nameResponse map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&nameResponse)
	nameMembers, _ := nameResponse["members"].([]interface{})
	for _, raw := range nameMembers {
		m := raw.(map[string]interface{})
		assert.NotEqual(t, float64(strangerID), m["userid"], "name search must not cross into a community the mod does not moderate")
	}

	// And by id, which is how a reported member usually arrives.
	byID := fmt.Sprintf("/api/memberships?search=%d&jwt=%s", strangerID, token)
	idReq := httptest.NewRequest("GET", byID, nil)
	idResp, err := getApp().Test(idReq, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, idResp.StatusCode)
	var idResponse map[string]interface{}
	json.NewDecoder(idResp.Body).Decode(&idResponse)
	idMembers, _ := idResponse["members"].([]interface{})
	assert.Equal(t, 0, len(idMembers), "id search must not reveal a member of a community the mod does not moderate")
}

// The filtered name search goes through the same hinted SQL with an extra WHERE
// fragment spliced in, so it needs its own run to prove that shape is valid too.
func TestGetMembershipsSearchWithFilterUsesHintedPath(t *testing.T) {
	prefix := uniquePrefix("mod_srchfilt")
	groupID := CreateTestGroup(t, prefix)

	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, token := CreateTestSession(t, modID)

	memberID := CreateTestUser(t, prefix+"_findme", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, memberID, groupID, utils.ROLE_MEMBER)

	// filter=2 is the moderation team, so the member must drop out and the
	// moderator (whose name also carries the prefix) must remain.
	url := fmt.Sprintf("/api/memberships?groupid=%d&search=%s&filter=2&jwt=%s", groupID, prefix, token)
	req := httptest.NewRequest("GET", url, nil)
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var response map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&response)
	membersRaw, _ := response["members"].([]interface{})
	for _, raw := range membersRaw {
		m := raw.(map[string]interface{})
		assert.NotEqual(t, float64(memberID), m["userid"], "plain member must not survive the moderation-team filter")
	}
}

// Discourse 10238: ModTools suggested merging a LoveJunk account with a TrashNothing
// account. TrashNothing accounts are never merged, with each other or with a Freegle
// account, so a pair with one in it must not be listed, or counted on the moderator's badge.
func TestGetRelatedMembersLeavesOutPairsWithATrashNothingAccount(t *testing.T) {
	prefix := uniquePrefix("mem_rel_tn")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	ordered := func(a, b uint64) (uint64, uint64) {
		if a > b {
			return b, a
		}
		return a, b
	}
	member := func(name string) uint64 {
		id := CreateTestUser(t, prefix+"_"+name, utils.SYSTEMROLE_USER)
		CreateTestMembership(t, id, groupID, utils.ROLE_MEMBER)
		db.Exec("INSERT INTO users_logins (userid, type, uid) VALUES (?, 'Native', ?)", id, prefix+"_"+name+"_login")
		return id
	}
	defer db.Exec("DELETE FROM users_logins WHERE uid LIKE ?", prefix+"_%_login")

	freegler := member("fd")
	otherFreegler := member("fd2")
	tnA := member("tna")
	tnB := member("tnb")
	db.Exec("UPDATE users SET tnuserid = ? WHERE id = ?", 900000000+tnA%1000000, tnA)
	// The other TrashNothing account is recognised by its preferred address, not a stamp.
	db.Exec("UPDATE users_emails SET preferred = 0 WHERE userid = ?", tnB)
	db.Exec("INSERT INTO users_emails (userid, email, preferred) VALUES (?, ?, 1)", tnB, prefix+"_tnb@user.trashnothing.com")

	cross1, cross2 := ordered(freegler, tnA)
	same1, same2 := ordered(tnA, tnB)
	fd1, fd2 := ordered(freegler, otherFreegler)
	db.Exec("INSERT INTO users_related (user1, user2, notified) VALUES (?, ?, 0)", cross1, cross2)
	db.Exec("INSERT INTO users_related (user1, user2, notified) VALUES (?, ?, 0)", same1, same2)
	db.Exec("INSERT INTO users_related (user1, user2, notified) VALUES (?, ?, 0)", fd1, fd2)
	defer db.Exec("DELETE FROM users_related WHERE (user1 = ? AND user2 = ?) OR (user1 = ? AND user2 = ?) OR (user1 = ? AND user2 = ?)",
		cross1, cross2, same1, same2, fd1, fd2)

	req := httptest.NewRequest("GET", fmt.Sprintf("/api/memberships?collection=Related&groupid=%d&jwt=%s", groupID, modToken), nil)
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var result []map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)

	listed := map[[2]uint64]bool{}
	for _, entry := range result {
		listed[[2]uint64{uint64(entry["user1"].(float64)), uint64(entry["user2"].(float64))}] = true
	}
	assert.False(t, listed[[2]uint64{cross1, cross2}], "a Freegle account and a TrashNothing account must not be suggested for merging")
	assert.False(t, listed[[2]uint64{same1, same2}], "two TrashNothing accounts are never merged either")
	assert.True(t, listed[[2]uint64{fd1, fd2}], "two Freegle accounts can be merged, so their pair is listed")

	work := getSessionWork(t, modToken)
	assert.Equal(t, float64(1), work["relatedmembers"].(float64), "only the mergeable pair is counted")
}

// A ban takes the member's open posts on the community down, as V1's removeMembership($ban)
// did. That matters most for a TrashNothing placement: the membership goes with the ban, so
// without this the post would stay up with nobody it could be talked to about.
func TestBanWithdrawsTheMembersOpenPostsOnTheCommunity(t *testing.T) {
	prefix := uniquePrefix("mod_ban_posts")
	db := database.DBConn
	groupID := CreateTestGroup(t, prefix)
	otherGroup := CreateTestGroup(t, prefix+"_other")

	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, token := CreateTestSession(t, modID)

	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	db.Exec("UPDATE users SET tnuserid = ? WHERE id = ?", 800000000+targetID, targetID)
	CreateTestMembership(t, targetID, groupID, utils.ROLE_MEMBER)
	db.Exec("UPDATE memberships SET implicit = 1, added_origin = ? WHERE userid = ? AND groupid = ?", addedorigin.TNUnaddressed, targetID, groupID)

	live := CreateTestMessage(t, targetID, groupID, "OFFER: ban live "+prefix, 51.5, -0.1)
	pending := CreateTestMessage(t, targetID, groupID, "OFFER: ban pending "+prefix, 51.5, -0.1)
	db.Exec("UPDATE messages_groups SET collection = ? WHERE msgid = ?", utils.COLLECTION_PENDING, pending)
	taken := CreateTestMessage(t, targetID, groupID, "OFFER: ban taken "+prefix, 51.5, -0.1)
	db.Exec("INSERT INTO messages_outcomes (msgid, outcome) VALUES (?, ?)", taken, utils.OUTCOME_TAKEN)
	elsewhere := CreateTestMessage(t, targetID, otherGroup, "OFFER: ban elsewhere "+prefix, 51.5, -0.1)

	// A post that rippled in from a neighbour belongs to the neighbour.
	rippledIn := CreateTestMessage(t, targetID, otherGroup, "OFFER: ban rippled "+prefix, 51.5, -0.1)
	db.Exec("INSERT INTO messages_groups (msgid, groupid, arrival, collection, rippled_in) VALUES (?, ?, NOW(), ?, 1)", rippledIn, groupID, utils.COLLECTION_APPROVED)

	bodyBytes, _ := json.Marshal(map[string]interface{}{"userid": targetID, "groupid": groupID, "action": "Ban"})
	req := httptest.NewRequest("POST", fmt.Sprintf("/api/memberships?jwt=%s", token), bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	outcome := func(msgid uint64) string {
		var o string
		db.Raw("SELECT COALESCE(MAX(outcome), '') FROM messages_outcomes WHERE msgid = ?", msgid).Scan(&o)
		return o
	}
	deleted := func(msgid uint64) bool {
		var n int64
		db.Raw("SELECT COUNT(*) FROM messages WHERE id = ? AND deleted IS NOT NULL", msgid).Scan(&n)
		return n > 0
	}

	assert.Equal(t, utils.OUTCOME_WITHDRAWN, outcome(live), "the live post is withdrawn")
	var comment string
	db.Raw("SELECT COALESCE(comments, '') FROM messages_outcomes WHERE msgid = ?", live).Scan(&comment)
	assert.Equal(t, message.BanWithdrawnText, comment)
	assert.False(t, deleted(live))

	assert.True(t, deleted(pending), "a post still pending is deleted, so it is never approved later")
	assert.Equal(t, "", outcome(pending))

	assert.Equal(t, utils.OUTCOME_TAKEN, outcome(taken), "a post with an outcome is left alone")
	assert.Equal(t, "", outcome(elsewhere), "a post on another community is left alone")
	assert.False(t, deleted(elsewhere))
	assert.Equal(t, "", outcome(rippledIn), "a post that rippled in from a neighbour is left alone")
}

// ModTools bans through DELETE /memberships with ban set, so that path withdraws the posts
// too. A post that also rippled into a neighbour and is pending there is retired there,
// so the neighbour never approves it later.
func TestBanFromModToolsWithdrawsPostsAndRetiresPendingCopies(t *testing.T) {
	prefix := uniquePrefix("mod_ban_delete")
	db := database.DBConn
	groupID := CreateTestGroup(t, prefix)
	neighbour := CreateTestGroup(t, prefix+"_n")

	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, token := CreateTestSession(t, modID)

	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, targetID, groupID, utils.ROLE_MEMBER)
	live := CreateTestMessage(t, targetID, groupID, "OFFER: ban delete "+prefix, 51.5, -0.1)
	db.Exec("INSERT INTO messages_groups (msgid, groupid, arrival, collection, rippled_in) VALUES (?, ?, NOW(), ?, 1)", live, neighbour, utils.COLLECTION_PENDING)

	bodyBytes, _ := json.Marshal(map[string]interface{}{"userid": targetID, "groupid": groupID, "ban": true})
	req := httptest.NewRequest("DELETE", fmt.Sprintf("/api/memberships?jwt=%s", token), bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var banned int64
	db.Raw("SELECT COUNT(*) FROM users_banned WHERE userid = ? AND groupid = ?", targetID, groupID).Scan(&banned)
	assert.Equal(t, int64(1), banned)

	var outcome string
	db.Raw("SELECT COALESCE(MAX(outcome), '') FROM messages_outcomes WHERE msgid = ?", live).Scan(&outcome)
	assert.Equal(t, utils.OUTCOME_WITHDRAWN, outcome, "the ModTools ban withdraws the open post")

	var pendingLeft int64
	db.Raw("SELECT COUNT(*) FROM messages_groups WHERE msgid = ? AND groupid = ? AND deleted = 0", live, neighbour).Scan(&pendingLeft)
	assert.Equal(t, int64(0), pendingLeft, "the copy pending on the neighbour is retired")

	var logGroup uint64
	db.Raw("SELECT COALESCE(MAX(groupid), 0) FROM logs WHERE msgid = ? AND type = 'Message' AND subtype = 'Outcome'", live).Scan(&logGroup)
	assert.Equal(t, groupID, logGroup, "the withdrawal shows in the community's log")
}
