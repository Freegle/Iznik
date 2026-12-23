package test

import (
	"bytes"
	json2 "encoding/json"
	"fmt"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/freegle/iznik-server-go/amp"
	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/microvolunteering"
	"github.com/freegle/iznik-server-go/utils"
	"github.com/stretchr/testify/assert"
)

// Fixes from the adversarial review of the no-communities branch (2026-12-22). Each test is named
// TestRF_ so the set can be run with one filter.

func rfRequest(t *testing.T, method, path, token string, body interface{}) (int, map[string]interface{}) {
	t.Helper()
	var buf *bytes.Buffer
	if body != nil {
		j, _ := json2.Marshal(body)
		buf = bytes.NewBuffer(j)
	} else {
		buf = bytes.NewBuffer(nil)
	}
	sep := "?"
	if strings.Contains(path, "?") {
		sep = "&"
	}
	req := httptest.NewRequest(method, path+sep+"jwt="+token, buf)
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	var out map[string]interface{}
	json2.Unmarshal(rsp(resp), &out)
	return resp.StatusCode, out
}

// --- 1. A national ADMIN, and an approved ADMIN, cannot be rewritten after it was approved ---

func TestRF_AdminNationalNeedsSupportToEdit(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("rf_admnat")
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)
	supportID := CreateTestUser(t, prefix+"_sup", utils.SYSTEMROLE_SUPPORT)
	_, supportToken := CreateTestSession(t, supportID)

	id := createTestAdmin(t, supportID, "National "+prefix)
	t.Cleanup(func() { db.Exec("DELETE FROM admins WHERE id = ?", id) })
	db.Exec("UPDATE admins SET national = 1, lat = NULL, lng = NULL, pending = 0 WHERE id = ?", id)

	status := patchAdmin(t, modToken, fmt.Sprintf(`{"id":%d,"subject":"Rewritten","ctalink":"https://example.com/x"}`, id))
	assert.Equal(t, 403, status, "a plain moderator cannot edit a national ADMIN")
	var subject string
	db.Raw("SELECT subject FROM admins WHERE id = ?", id).Scan(&subject)
	assert.Equal(t, "National "+prefix, subject)

	status = patchAdmin(t, supportToken, fmt.Sprintf(`{"id":%d,"subject":"Corrected %s"}`, id, prefix))
	assert.Equal(t, 200, status)
	var pending int
	db.Raw("SELECT pending FROM admins WHERE id = ?", id).Scan(&pending)
	assert.Equal(t, 1, pending, "an approved ADMIN whose content changes goes back to pending")
}

func TestRF_AdminApprovedEditGoesBackToPending(t *testing.T) {
	db := database.DBConn
	stubRouting(t, false)
	prefix := uniquePrefix("rf_admpend")
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	id := createTestAdmin(t, modID, "Local "+prefix)
	t.Cleanup(func() { db.Exec("DELETE FROM admins WHERE id = ?", id) })
	db.Exec("UPDATE admins SET pending = 0 WHERE id = ?", id)

	readPending := func() int {
		var p int
		db.Raw("SELECT pending FROM admins WHERE id = ?", id).Scan(&p)
		return p
	}

	// Something that is not the content, the link, the audience or the send time leaves it approved.
	assert.Equal(t, 200, patchAdmin(t, modToken, fmt.Sprintf(`{"id":%d,"editprotected":true}`, id)))
	assert.Equal(t, 0, readPending())

	assert.Equal(t, 200, patchAdmin(t, modToken, fmt.Sprintf(`{"id":%d,"ctalink":"https://example.com/new"}`, id)))
	assert.Equal(t, 1, readPending(), "a new link needs approving again")

	db.Exec("UPDATE admins SET pending = 0 WHERE id = ?", id)
	assert.Equal(t, 200, patchAdmin(t, modToken, fmt.Sprintf(`{"id":%d,"sendafter":"2030-01-01 10:00:00"}`, id)))
	assert.Equal(t, 1, readPending(), "a new send time needs approving again")

	db.Exec("UPDATE admins SET pending = 0 WHERE id = ?", id)
	assert.Equal(t, 200, patchAdmin(t, modToken, fmt.Sprintf(`{"id":%d,"reachminutes":10}`, id)))
	assert.Equal(t, 1, readPending(), "a new audience needs approving again")

	// An approved ADMIN with a designed version needs a fresh test after a change.
	db.Exec("UPDATE admins SET pending = 0, mjml = '<mjml><mj-body><mj-section><mj-column><mj-text>Hi</mj-text></mj-column></mj-section></mj-body></mjml>' WHERE id = ?", id)
	assert.Equal(t, 400, patchAdmin(t, modToken, fmt.Sprintf(`{"id":%d,"text":"Changed again","pending":false}`, id)),
		"approving changed content still needs a test")
}

// --- 2. Moderator actions on members and posts are refused while moderation is locked down ---

func TestRF_MemberAndPostActionsGatedWhenModsHeld(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("rf_gate")
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)
	memberID := CreateTestUser(t, prefix+"_member", utils.SYSTEMROLE_USER)
	_, memberToken := CreateTestSession(t, memberID)
	msgID := CreateTestMessage(t, memberID, "OFFER: gated "+prefix, 55.9533, -3.1883)
	ownID := CreateTestMessage(t, memberID, "OFFER: own "+prefix, 55.9533, -3.1883)

	restore := modsHeld()
	defer restore()

	s, _ := rfRequest(t, "POST", fmt.Sprintf("/api/modtools/members/%d/ban", memberID), modToken, map[string]interface{}{})
	assert.Equal(t, 409, s, "ban")
	var banned int64
	db.Raw("SELECT COUNT(*) FROM users WHERE id = ? AND banned IS NOT NULL", memberID).Scan(&banned)
	assert.Equal(t, int64(0), banned)

	db.Exec("UPDATE users SET banned = NOW(), bannedby = ? WHERE id = ?", modID, memberID)
	s, _ = rfRequest(t, "DELETE", fmt.Sprintf("/api/modtools/members/%d/ban", memberID), modToken, nil)
	assert.Equal(t, 409, s, "unban")
	db.Exec("UPDATE users SET banned = NULL, bannedby = NULL WHERE id = ?", memberID)

	s, _ = rfRequest(t, "PATCH", fmt.Sprintf("/api/modtools/members/%d", memberID), modToken, map[string]interface{}{"postingstatus": utils.POSTINGSTATUS_PROHIBITED})
	assert.Equal(t, 409, s, "posting status")

	s, _ = rfRequest(t, "PATCH", "/api/message", modToken, map[string]interface{}{"id": msgID, "action": "TakeDown"})
	assert.Equal(t, 409, s, "take down")

	s, _ = rfRequest(t, "PATCH", "/api/message", modToken, map[string]interface{}{"id": msgID, "action": "Restore"})
	assert.Equal(t, 409, s, "restore")

	s, _ = rfRequest(t, "DELETE", fmt.Sprintf("/api/message/%d", msgID), modToken, nil)
	assert.Equal(t, 409, s, "a moderator deleting someone else's post")
	var deleted int64
	db.Raw("SELECT COUNT(*) FROM messages WHERE id = ? AND deleted IS NOT NULL", msgID).Scan(&deleted)
	assert.Equal(t, int64(0), deleted)

	s, _ = rfRequest(t, "DELETE", fmt.Sprintf("/api/message/%d", ownID), memberToken, nil)
	assert.Equal(t, 200, s, "a poster deleting their own post is not a moderator action")
}

// --- 3. Unban and posting status follow the ban rules ---

func TestRF_UnbanFollowsTheBanRules(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("rf_unban")
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)
	adminID := CreateTestUser(t, prefix+"_adm", utils.SYSTEMROLE_ADMIN)
	_, adminToken := CreateTestSession(t, adminID)
	otherModID := CreateTestUser(t, prefix+"_mod2", utils.SYSTEMROLE_MODERATOR)
	memberID := CreateTestUser(t, prefix+"_member", utils.SYSTEMROLE_USER)

	isBanned := func(id uint64) bool {
		var n int64
		db.Raw("SELECT COUNT(*) FROM users WHERE id = ? AND banned IS NOT NULL", id).Scan(&n)
		return n == 1
	}
	unban := func(token string, id uint64) int {
		s, _ := rfRequest(t, "DELETE", fmt.Sprintf("/api/modtools/members/%d/ban", id), token, nil)
		return s
	}

	db.Exec("UPDATE users SET banned = NOW(), bannedby = ? WHERE id = ?", adminID, modID)
	assert.Equal(t, 400, unban(modToken, modID), "nobody lifts their own ban")
	assert.True(t, isBanned(modID))

	db.Exec("UPDATE users SET banned = NOW(), bannedby = ? WHERE id = ?", adminID, otherModID)
	assert.Equal(t, 403, unban(modToken, otherModID), "only an Admin acts on a moderator account")
	assert.True(t, isBanned(otherModID))

	db.Exec("UPDATE users SET banned = NOW(), bannedby = ? WHERE id = ?", adminID, memberID)
	assert.Equal(t, 403, unban(modToken, memberID), "a ban an Admin made is lifted only by an Admin")
	assert.True(t, isBanned(memberID))
	assert.Equal(t, 200, unban(adminToken, memberID))
	assert.False(t, isBanned(memberID))

	db.Exec("UPDATE users SET banned = NOW(), bannedby = ? WHERE id = ?", otherModID, memberID)
	assert.Equal(t, 200, unban(modToken, memberID), "a moderator lifts a moderator's ban on a member")
	assert.False(t, isBanned(memberID))
}

func TestRF_PostingStatusFollowsTheBanRules(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("rf_pstat")
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)
	supportID := CreateTestUser(t, prefix+"_sup", utils.SYSTEMROLE_SUPPORT)
	memberID := CreateTestUser(t, prefix+"_member", utils.SYSTEMROLE_USER)

	patch := func(id uint64) int {
		s, _ := rfRequest(t, "PATCH", fmt.Sprintf("/api/modtools/members/%d", id), modToken,
			map[string]interface{}{"postingstatus": utils.POSTINGSTATUS_PROHIBITED})
		return s
	}
	status := func(id uint64) string {
		var s *string
		db.Raw("SELECT postingstatus FROM users WHERE id = ?", id).Scan(&s)
		if s == nil {
			return ""
		}
		return *s
	}

	assert.Equal(t, 400, patch(modID), "not on yourself")
	assert.NotEqual(t, utils.POSTINGSTATUS_PROHIBITED, status(modID))
	assert.Equal(t, 403, patch(supportID), "only an Admin acts on a Support account")
	assert.NotEqual(t, utils.POSTINGSTATUS_PROHIBITED, status(supportID))
	assert.Equal(t, 404, patch(999999999), "the member must exist")
	assert.Equal(t, 200, patch(memberID))
	assert.Equal(t, utils.POSTINGSTATUS_PROHIBITED, status(memberID))
}

// --- 4. Restore only brings back a post that was taken down ---

func TestRF_RestoreOnlyATakenDownPost(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("rf_restore")
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)

	takeDown := func(id uint64) {
		s, _ := rfRequest(t, "PATCH", "/api/message", modToken, map[string]interface{}{"id": id, "action": "TakeDown"})
		assert.Equal(t, 200, s)
	}
	restore := func(id uint64) int {
		s, _ := rfRequest(t, "PATCH", "/api/message", modToken, map[string]interface{}{"id": id, "action": "Restore"})
		return s
	}
	isLive := func(id uint64) bool {
		var n int64
		db.Raw("SELECT COUNT(*) FROM messages WHERE id = ? AND deleted IS NULL AND collection = ?", id, utils.COLLECTION_APPROVED).Scan(&n)
		return n == 1
	}

	// Taken down, then restored.
	down := CreateTestMessage(t, posterID, "OFFER: down "+prefix, 55.9533, -3.1883)
	takeDown(down)
	var collection string
	db.Raw("SELECT collection FROM messages WHERE id = ?", down).Scan(&collection)
	assert.Equal(t, utils.COLLECTION_REJECTED, collection, "a take-down marks the post Rejected, as the batch does")
	assert.Equal(t, 200, restore(down))
	assert.True(t, isLive(down))

	// Deleted by its poster: stays gone.
	own := CreateTestMessage(t, posterID, "OFFER: own delete "+prefix, 55.9533, -3.1883)
	db.Exec("UPDATE messages SET deleted = NOW() WHERE id = ?", own)
	assert.Equal(t, 400, restore(own))
	assert.False(t, isLive(own))

	// Taken down, then the poster banned: stays gone.
	banned := CreateTestMessage(t, posterID, "OFFER: banned "+prefix, 55.9533, -3.1883)
	takeDown(banned)
	db.Exec("UPDATE users SET banned = NOW() WHERE id = ?", posterID)
	assert.Equal(t, 400, restore(banned))
	assert.False(t, isLive(banned))
	db.Exec("UPDATE users SET banned = NULL WHERE id = ?", posterID)

	// Taken down, then the poster deleted their account: stays gone.
	gone := CreateTestMessage(t, posterID, "OFFER: gone "+prefix, 55.9533, -3.1883)
	takeDown(gone)
	db.Exec("UPDATE users SET deleted = NOW() WHERE id = ?", posterID)
	assert.Equal(t, 400, restore(gone))
	assert.False(t, isLive(gone))
}

// --- 5. Declined does not switch the reply gate off ---

func TestRF_ReplyGateStillAppliesToADeclinedMember(t *testing.T) {
	t.Setenv("REPLY_GATE_AFTER", "2")
	prefix := uniquePrefix("rf_gatedecl")
	f := setupReplyGate(t, prefix)
	for i := 0; i < 2; i++ {
		priorReply(t, f, prefix, i)
	}
	settled := settledPost(t, f, prefix, "Approve", microvolunteering.ApprovalQuorum)
	database.DBConn.Exec("UPDATE users SET trustlevel = 'Declined' WHERE id = ?", f.replierID)

	msgID, chatID := postAndRoom(t, f, prefix, 99)
	assert.Equal(t, 428, sendInterested(t, f, chatID, msgID), "declining to volunteer does not switch the gate off")

	// The gate's check is served to a Declined member when the gate asks for it.
	resp, _ := getApp().Test(httptest.NewRequest("GET", "/api/microvolunteering?jwt="+f.token+"&graded=1", nil), -1)
	var challenge map[string]interface{}
	json2.NewDecoder(resp.Body).Decode(&challenge)
	assert.Equal(t, "CheckMessage", challenge["type"])
	assert.Equal(t, float64(settled), challenge["msgid"])

	// But they are still not asked to volunteer.
	resp, _ = getApp().Test(httptest.NewRequest("GET", "/api/microvolunteering?jwt="+f.token, nil), -1)
	var plain map[string]interface{}
	json2.NewDecoder(resp.Body).Decode(&plain)
	assert.Nil(t, plain["type"])

	recordVerdict(t, f, settled, "Approve")
	assert.Equal(t, 200, sendInterested(t, f, chatID, msgID))
}

// --- 6. The gate and the ban rule cover bulk interest and the AMP digest reply ---

func rfBulkInterest(t *testing.T, token string, msgID, itemID uint64) int {
	s, _ := rfRequest(t, "POST", "/api/message", token, map[string]interface{}{
		"action": "BulkInterest", "id": msgID,
		"bulkinterest": []map[string]interface{}{{"bulkitemid": itemID, "quantity": 1}},
	})
	return s
}

func TestRF_BulkInterestIsGated(t *testing.T) {
	t.Setenv("REPLY_GATE_AFTER", "2")
	prefix := uniquePrefix("rf_bulkgate")
	f := setupReplyGate(t, prefix)
	for i := 0; i < 2; i++ {
		priorReply(t, f, prefix, i)
	}
	settledPost(t, f, prefix, "Approve", microvolunteering.ApprovalQuorum)

	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	msgID := CreateTestMessage(t, ownerID, prefix+" Office Clearance", 55.95, -3.18)
	itemID := addBulkItem(t, msgID, "Chair", 5, "Used")

	assert.Equal(t, 428, rfBulkInterest(t, f.token, msgID, itemID), "a frequent replier needs a pass first")
	var n int64
	database.DBConn.Raw("SELECT COUNT(*) FROM messages_bulk_items_interest WHERE bulkitemid = ? AND userid = ?", itemID, f.replierID).Scan(&n)
	assert.Equal(t, int64(0), n, "a refused interest writes nothing")
}

func rfAmpDigestReply(t *testing.T, userID, msgID uint64, text string) (int, amp.ReplyResponse) {
	secret := os.Getenv("AMP_SECRET")
	if secret == "" {
		secret = os.Getenv("FREEGLE_AMP_SECRET")
	}
	if secret == "" {
		t.Skip("AMP_SECRET not set")
	}
	exp := time.Now().Unix() + 3600
	token := generateAMPToken(userID, msgID, exp, secret)
	form := url.Values{}
	form.Set("mid", strconv.FormatUint(msgID, 10))
	form.Set("rt", token)
	form.Set("uid", strconv.FormatUint(userID, 10))
	form.Set("exp", strconv.FormatInt(exp, 10))
	form.Set("message", text)
	req := httptest.NewRequest("POST", "/amp/digest/reply", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	var out amp.ReplyResponse
	json2.Unmarshal(rsp(resp), &out)
	return resp.StatusCode, out
}

func TestRF_AmpDigestReplyFollowsTheReplyRules(t *testing.T) {
	t.Setenv("REPLY_GATE_AFTER", "2")
	db := database.DBConn
	prefix := uniquePrefix("rf_ampgate")
	f := setupReplyGate(t, prefix)
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	msgID := CreateTestMessage(t, posterID, "OFFER: amp "+prefix, 55.9533, -3.1883)

	countReplies := func() int64 {
		var n int64
		db.Raw("SELECT COUNT(*) FROM chat_messages WHERE userid = ? AND refmsgid = ?", f.replierID, msgID).Scan(&n)
		return n
	}

	db.Exec("UPDATE users SET banned = NOW() WHERE id = ?", f.replierID)
	status, out := rfAmpDigestReply(t, f.replierID, msgID, "Yes please")
	assert.NotEqual(t, 200, status, "a banned member cannot reply from the digest")
	assert.False(t, out.Success)
	assert.NotEmpty(t, out.Message, "the form shows the message")
	assert.Equal(t, int64(0), countReplies())
	db.Exec("UPDATE users SET banned = NULL WHERE id = ?", f.replierID)

	for i := 0; i < 2; i++ {
		priorReply(t, f, prefix, i)
	}
	settledPost(t, f, prefix, "Approve", microvolunteering.ApprovalQuorum)
	status, out = rfAmpDigestReply(t, f.replierID, msgID, "Yes please")
	assert.NotEqual(t, 200, status, "a frequent replier needs a pass first")
	assert.False(t, out.Success)
	assert.NotEmpty(t, out.Message)
	assert.Equal(t, int64(0), countReplies())
}

// --- 7. Only eligible voters settle a post ---

func TestRF_SettledVerdictCountsOnlyEligibleVoters(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("rf_settle")
	answererID := CreateTestUser(t, prefix+"_answerer", utils.SYSTEMROLE_USER)
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	msgID := CreateTestMessage(t, posterID, "OFFER: settle "+prefix, 55.9533, -3.1883)

	var voters []uint64
	for i := 0; i < microvolunteering.ApprovalQuorum; i++ {
		v := CreateTestUser(t, fmt.Sprintf("%s_v%d", prefix, i), utils.SYSTEMROLE_USER)
		voters = append(voters, v)
		db.Exec("INSERT INTO microactions (actiontype, userid, msgid, result, timestamp, score_negative) VALUES ('CheckMessage', ?, ?, 'Approve', NOW(), 0)", v, msgID)
	}
	assert.Equal(t, "Approve", microvolunteering.SettledVerdict(db, msgID, answererID))

	db.Exec("UPDATE users SET banned = NOW() WHERE id = ?", voters[0])
	assert.Equal(t, "", microvolunteering.SettledVerdict(db, msgID, answererID), "a banned voter does not count")
	db.Exec("UPDATE users SET banned = NULL WHERE id = ?", voters[0])

	db.Exec("UPDATE users SET deleted = NOW() WHERE id = ?", voters[0])
	assert.Equal(t, "", microvolunteering.SettledVerdict(db, msgID, answererID), "a deleted voter does not count")
	db.Exec("UPDATE users SET deleted = NULL WHERE id = ?", voters[0])

	db.Exec("INSERT INTO users_related (user1, user2, notified) VALUES (?, ?, 0)", answererID, voters[0])
	assert.Equal(t, "", microvolunteering.SettledVerdict(db, msgID, answererID), "another account of the person answering does not count")
	db.Exec("DELETE FROM users_related WHERE user1 = ? AND user2 = ?", answererID, voters[0])

	db.Exec("INSERT INTO users_related (user1, user2, notified) VALUES (?, ?, 0)", voters[0], posterID)
	assert.Equal(t, "", microvolunteering.SettledVerdict(db, msgID, answererID), "another account of the poster does not count")
	db.Exec("DELETE FROM users_related WHERE user1 = ? AND user2 = ?", voters[0], posterID)

	assert.Equal(t, "Approve", microvolunteering.SettledVerdict(db, msgID, answererID))
}

// --- 8. An owner's change to an approved event or volunteering item is checked again ---

func TestRF_OwnerEditOfApprovedEventIsCheckedAgain(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("rf_evedit")
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, ownerID)
	eventID := CreateTestCommunityEvent(t, ownerID)

	pending := func() int {
		var p int
		db.Raw("SELECT pending FROM communityevents WHERE id = ?", eventID).Scan(&p)
		return p
	}

	s, _ := rfRequest(t, "PATCH", "/api/communityevent", token, map[string]interface{}{"id": eventID, "title": "Test Event"})
	assert.Equal(t, 200, s)
	assert.Equal(t, 0, pending(), "a change that alters nothing keeps it approved")

	s, _ = rfRequest(t, "PATCH", "/api/communityevent", token, map[string]interface{}{"id": eventID, "contacturl": "https://example.com/new"})
	assert.Equal(t, 200, s)
	assert.Equal(t, 1, pending(), "a new link is checked again")
}

func TestRF_OwnerEditOfApprovedVolunteeringIsCheckedAgain(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("rf_voledit")
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, ownerID)
	volID := CreateTestVolunteering(t, ownerID)

	pending := func() int {
		var p int
		db.Raw("SELECT pending FROM volunteering WHERE id = ?", volID).Scan(&p)
		return p
	}

	s, _ := rfRequest(t, "PATCH", "/api/volunteering", token, map[string]interface{}{"id": volID, "description": "Test volunteering opportunity"})
	assert.Equal(t, 200, s)
	assert.Equal(t, 0, pending(), "a change that alters nothing keeps it approved")

	s, _ = rfRequest(t, "PATCH", "/api/volunteering", token, map[string]interface{}{"id": volID, "description": "Now with different words"})
	assert.Equal(t, 200, s)
	assert.Equal(t, 1, pending(), "new words are checked again")
}

// --- 9. A repeat report after a restore counts ---

func TestRF_RepeatReportRefreshesItsTime(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("rf_rereport")
	reporterID := CreateTestUser(t, prefix+"_reporter", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, reporterID)
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	msgID := CreateTestMessage(t, posterID, "OFFER: rereport "+prefix, 55.9533, -3.1883)

	db.Exec("INSERT INTO microactions (actiontype, userid, msgid, result, comments, timestamp, score_negative) "+
		"VALUES ('CheckMessage', ?, ?, 'Reject', 'first report', DATE_SUB(NOW(), INTERVAL 3 DAY), 0)", reporterID, msgID)

	s, _ := rfRequest(t, "POST", "/api/microvolunteering", token, map[string]interface{}{
		"msgid": msgID, "response": "Reject", "comments": "still wrong",
	})
	assert.Equal(t, 200, s)

	var recent int64
	db.Raw("SELECT COUNT(*) FROM microactions WHERE userid = ? AND msgid = ? AND timestamp > DATE_SUB(NOW(), INTERVAL 1 HOUR)", reporterID, msgID).Scan(&recent)
	assert.Equal(t, int64(1), recent, "the repeat report carries the time it was made")
}

// --- 10. ChitChat: two eligible reports hide a post ---

func rfReportNewsfeed(t *testing.T, token string, nfID uint64) {
	s, _ := rfRequest(t, "POST", "/api/newsfeed", token, map[string]interface{}{"id": nfID, "action": "Report", "reason": "Not nice"})
	assert.Equal(t, 200, s)
}

func TestRF_NewsfeedHiddenOnTwoEligibleReports(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("rf_nfrep")
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	nfID := CreateTestNewsfeed(t, posterID, 52.2, -0.1, "Reported "+prefix)

	hidden := func() int {
		var r int
		db.Raw("SELECT reviewrequired FROM newsfeed WHERE id = ?", nfID).Scan(&r)
		return r
	}
	told := func() int64 {
		var n int64
		db.Raw("SELECT COUNT(*) FROM background_tasks WHERE task_type = 'tell_newsfeed_poster' AND JSON_EXTRACT(data, '$.newsfeedid') = ?", nfID).Scan(&n)
		return n
	}
	reporter := func(name string) (uint64, string) {
		id := CreateTestUser(t, prefix+"_"+name, utils.SYSTEMROLE_USER)
		_, tok := CreateTestSession(t, id)
		return id, tok
	}

	_, tok1 := reporter("r1")
	rfReportNewsfeed(t, tok1, nfID)
	assert.Equal(t, 0, hidden(), "one report does not hide a post")
	var reports int64
	db.Raw("SELECT COUNT(*) FROM newsfeed_reports WHERE newsfeedid = ?", nfID).Scan(&reports)
	assert.Equal(t, int64(1), reports, "every report is still recorded")

	linkedID, tokLinked := reporter("linked")
	db.Exec("INSERT INTO users_related (user1, user2, notified) VALUES (?, ?, 0)", posterID, linkedID)
	rfReportNewsfeed(t, tokLinked, nfID)
	assert.Equal(t, 0, hidden(), "another account of the poster does not count")

	bannedID, tokBanned := reporter("banned")
	db.Exec("UPDATE users SET banned = NOW() WHERE id = ?", bannedID)
	rfReportNewsfeed(t, tokBanned, nfID)
	assert.Equal(t, 0, hidden(), "a banned reporter does not count")

	_, tok2 := reporter("r2")
	rfReportNewsfeed(t, tok2, nfID)
	assert.Equal(t, 1, hidden(), "two eligible reports hide it")
	assert.Equal(t, int64(1), told(), "the poster is told once")

	_, tok3 := reporter("r3")
	rfReportNewsfeed(t, tok3, nfID)
	assert.Equal(t, int64(1), told(), "a later report does not tell them again")
}

func TestRF_NewsfeedModeratorReportHidesAtOnce(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("rf_nfmod")
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	nfID := CreateTestNewsfeed(t, posterID, 52.2, -0.1, "Mod reported "+prefix)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	rfReportNewsfeed(t, modToken, nfID)
	var r int
	db.Raw("SELECT reviewrequired FROM newsfeed WHERE id = ?", nfID).Scan(&r)
	assert.Equal(t, 1, r)
}

// --- 11. A banned LoveJunk replier gets the same refusal text as everybody else ---

func TestRF_LoveJunkBannedRefusalText(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("rf_ljban")
	key := prefix + "_key"
	db.Exec("INSERT INTO partners_keys (partner, `key`) VALUES (?, ?)", "lovejunk_"+prefix, key)
	t.Cleanup(func() { db.Exec("DELETE FROM partners_keys WHERE `key` = ?", key) })

	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	msgID := CreateTestMessage(t, posterID, "OFFER: lovejunk item "+prefix, 55.9533, -3.1883)
	ljuserid := uint64(time.Now().UnixNano())
	replierID := CreateTestUser(t, prefix+"_lj", utils.SYSTEMROLE_USER)
	db.Exec("UPDATE users SET ljuserid = ?, banned = NOW() WHERE id = ?", ljuserid, replierID)

	body, _ := json2.Marshal(map[string]interface{}{
		"ljuserid": ljuserid, "partnerkey": key, "refmsgid": msgID, "message": "Can I have it?",
	})
	req := httptest.NewRequest("POST", "/api/chat/lovejunk", bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 403, resp.StatusCode)
	assert.Contains(t, string(rsp(resp)), "User banned from group")
}

// An owner cannot approve their own event, lockdown or not.
func TestRF_OwnerCannotApproveTheirOwnEvent(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("rf_evself")
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, ownerID)
	eventID := CreateTestCommunityEvent(t, ownerID)
	db.Exec("UPDATE communityevents SET pending = 1 WHERE id = ?", eventID)

	s, _ := rfRequest(t, "PATCH", "/api/communityevent", token, map[string]interface{}{"id": eventID, "pending": false, "title": "Mine"})
	assert.Equal(t, 200, s)
	var p int
	db.Raw("SELECT pending FROM communityevents WHERE id = ?", eventID).Scan(&p)
	assert.Equal(t, 1, p)
}

// --- A report names nobody to the poster ---

func TestRF_AReportIsNotAReply(t *testing.T) {
	prefix := uniquePrefix("rf_report")
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	_, posterToken := CreateTestSession(t, posterID)
	reporterID := CreateTestUser(t, prefix+"_reporter", utils.SYSTEMROLE_USER)
	_, reporterToken := CreateTestSession(t, reporterID)
	msgID := CreateTestMessage(t, posterID, "OFFER: reported "+prefix, 55.9533, -3.1883)

	chatID := CreateTestChatRoom(t, reporterID, nil, utils.CHAT_TYPE_USER2MOD)
	s, _ := rfRequest(t, "POST", fmt.Sprintf("/api/chat/%d/message", chatID), reporterToken,
		map[string]interface{}{"message": "I'm reporting this post: possible scam", "refmsgid": msgID})
	assert.Equal(t, 200, s)

	m := fetchMessage(t, posterToken, msgID)
	assert.Empty(t, m.MessageReply, "the poster must not see who reported the post")
	assert.Zero(t, m.Replycount)
	assert.Empty(t, m.Refchatids, "nor that a chat with the volunteers is about it")
}

// --- What Freegle tells a member is not news for the volunteers ---

func TestRF_FreegleNoticesAreNotUnreadForModerators(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("rf_notice")
	freegleID := ensureFreegleUser(t)
	memberID := CreateTestUser(t, prefix+"_member", utils.SYSTEMROLE_USER)
	_, memberToken := CreateTestSession(t, memberID)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)
	chatID := CreateTestChatRoom(t, memberID, nil, utils.CHAT_TYPE_USER2MOD)

	say := func(from uint64, text string) {
		db.Exec("INSERT INTO chat_messages (chatid, userid, message, type, date, reviewrequired, reviewrejected, processingrequired, processingsuccessful) "+
			"VALUES (?, ?, ?, ?, NOW(), 0, 0, 0, 1)", chatID, from, text, utils.CHAT_MESSAGE_DEFAULT)
	}
	count := func() float64 {
		s, out := rfRequest(t, "GET", "/api/chatrooms?count=true&chattypes="+utils.CHAT_TYPE_USER2MOD, modToken, nil)
		assert.Equal(t, 200, s)
		n, _ := out["count"].(float64)
		return n
	}
	unseenFor := func(token string) float64 {
		req := httptest.NewRequest("GET", fmt.Sprintf("/api/chat/%d?jwt=%s", chatID, token), nil)
		resp, err := getApp().Test(req, -1)
		assert.NoError(t, err)
		var out map[string]interface{}
		json2.Unmarshal(rsp(resp), &out)
		n, _ := out["unseen"].(float64)
		return n
	}

	before := count()
	say(freegleID, "Your post is live again.")
	assert.Equal(t, before, count(), "a notice to the member is not unread for a volunteer")
	assert.Equal(t, float64(0), unseenFor(modToken))
	assert.Equal(t, float64(1), unseenFor(memberToken), "but it is unread for the member")

	say(memberID, "I think that was wrong.")
	assert.Equal(t, before+1, count(), "what the member writes is")
	assert.Equal(t, float64(1), unseenFor(modToken))
}

// --- A take-down keeps what the content check recorded ---

func TestRF_TakeDownKeepsTheContentCheckRecord(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("rf_reasons")
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)
	msgID := CreateTestMessage(t, posterID, "OFFER: reasons "+prefix, 55.9533, -3.1883)
	db.Exec("UPDATE messages SET contentcheck_reasons = ? WHERE id = ?", `[{"check":"Judge","detail":"Unavailable"}]`, msgID)

	s, _ := rfRequest(t, "PATCH", "/api/message", modToken, map[string]interface{}{"id": msgID, "action": "TakeDown", "reason": "Not allowed here"})
	assert.Equal(t, 200, s)

	var raw string
	db.Raw("SELECT contentcheck_reasons FROM messages WHERE id = ?", msgID).Scan(&raw)
	var reasons []interface{}
	assert.NoError(t, json2.Unmarshal([]byte(raw), &reasons))
	if assert.Len(t, reasons, 2) {
		first, _ := reasons[0].(map[string]interface{})
		assert.Equal(t, "Judge", first["check"])
		assert.Equal(t, "Not allowed here", reasons[1])
	}
}

// --- Two accounts of one person are one voice ---

func TestRF_LinkedAccountsAreOneVoice(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("rf_onevoice")
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	first := CreateTestUser(t, prefix+"_a", utils.SYSTEMROLE_USER)
	_, firstToken := CreateTestSession(t, first)
	second := CreateTestUser(t, prefix+"_b", utils.SYSTEMROLE_USER)
	_, secondToken := CreateTestSession(t, second)
	db.Exec("INSERT INTO users_related (user1, user2, notified) VALUES (?, ?, 0)", second, first)
	other := CreateTestUser(t, prefix+"_c", utils.SYSTEMROLE_USER)
	_, otherToken := CreateTestSession(t, other)

	// A ChitChat post.
	nfID := CreateTestNewsfeed(t, posterID, 52.2, -0.1, "One voice "+prefix)
	hidden := func() int {
		var r int
		db.Raw("SELECT reviewrequired FROM newsfeed WHERE id = ?", nfID).Scan(&r)
		return r
	}
	rfReportNewsfeed(t, firstToken, nfID)
	rfReportNewsfeed(t, secondToken, nfID)
	assert.Equal(t, 0, hidden())
	rfReportNewsfeed(t, otherToken, nfID)
	assert.Equal(t, 1, hidden())

	// The answer behind the reply gate's check.
	msgID := CreateTestMessage(t, posterID, "OFFER: one voice "+prefix, 55.9533, -3.1883)
	vote := func(userid uint64) {
		db.Exec("INSERT INTO microactions (actiontype, userid, msgid, result, version, comments) VALUES (?, ?, ?, 'Approve', 4, '')",
			microvolunteering.ChallengeCheckMessage, userid, msgID)
	}
	asked := CreateTestUser(t, prefix+"_asked", utils.SYSTEMROLE_USER)
	vote(first)
	vote(second)
	assert.Equal(t, "", microvolunteering.SettledVerdict(db, msgID, asked))
	vote(other)
	assert.Equal(t, "Approve", microvolunteering.SettledVerdict(db, msgID, asked))
}

// --- Second review ---

// A moderator deleting somebody else's post takes it down: a reason, the poster told, and a way back.
func TestRF_ModeratorDeleteIsATakeDown(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("rf_moddel")
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	_, posterToken := CreateTestSession(t, posterID)
	msgID := CreateTestMessage(t, posterID, "OFFER: moddel "+prefix, 55.9533, -3.1883)

	s, _ := rfRequest(t, "DELETE", fmt.Sprintf("/api/message/%d", msgID), modToken, nil)
	assert.Equal(t, 200, s)

	var row struct {
		Collection          string
		ContentcheckReasons *string
	}
	db.Raw("SELECT collection, contentcheck_reasons FROM messages WHERE id = ?", msgID).Scan(&row)
	assert.Equal(t, utils.COLLECTION_REJECTED, row.Collection)
	assert.NotNil(t, row.ContentcheckReasons)

	var told int64
	db.Raw("SELECT COUNT(*) FROM background_tasks WHERE task_type = 'tell_poster' AND JSON_EXTRACT(data, '$.msgid') = ? AND JSON_UNQUOTE(JSON_EXTRACT(data, '$.action')) = 'TakeDown'", msgID).Scan(&told)
	assert.Equal(t, int64(1), told, "the poster is told")

	s, _ = rfRequest(t, "PATCH", "/api/message", modToken, map[string]interface{}{"id": msgID, "action": "Restore"})
	assert.Equal(t, 200, s, "and it can be restored")

	// A poster deleting their own post is not a take-down.
	own := CreateTestMessage(t, posterID, "OFFER: own "+prefix, 55.9533, -3.1883)
	s, _ = rfRequest(t, "DELETE", fmt.Sprintf("/api/message/%d", own), posterToken, nil)
	assert.Equal(t, 200, s)
	var c string
	db.Raw("SELECT collection FROM messages WHERE id = ?", own).Scan(&c)
	assert.Equal(t, utils.COLLECTION_APPROVED, c)
}

// Restore also puts a held (Pending) post up early, but not one that is deleted.
func TestRF_RestorePutsAPendingPostUp(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("rf_restpend")
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)

	held := CreateTestMessage(t, posterID, "OFFER: held "+prefix, 55.9533, -3.1883)
	db.Exec("UPDATE messages SET collection = ? WHERE id = ?", utils.COLLECTION_PENDING, held)
	s, _ := rfRequest(t, "PATCH", "/api/message", modToken, map[string]interface{}{"id": held, "action": "Restore"})
	assert.Equal(t, 200, s)
	var c string
	db.Raw("SELECT collection FROM messages WHERE id = ?", held).Scan(&c)
	assert.Equal(t, utils.COLLECTION_APPROVED, c)

	gone := CreateTestMessage(t, posterID, "OFFER: gone "+prefix, 55.9533, -3.1883)
	db.Exec("UPDATE messages SET collection = ?, deleted = NOW() WHERE id = ?", utils.COLLECTION_PENDING, gone)
	s, _ = rfRequest(t, "PATCH", "/api/message", modToken, map[string]interface{}{"id": gone, "action": "Restore"})
	assert.Equal(t, 400, s)
}

// The Taken down list holds only posts that were taken down.
func TestRF_TakenDownListIsOnlyTakeDowns(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("rf_tdlist")
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)

	down := CreateTestMessage(t, posterID, "OFFER: down "+prefix, 55.9533, -3.1883)
	s, _ := rfRequest(t, "PATCH", "/api/message", modToken, map[string]interface{}{"id": down, "action": "TakeDown"})
	assert.Equal(t, 200, s)
	own := CreateTestMessage(t, posterID, "OFFER: own "+prefix, 55.9533, -3.1883)
	db.Exec("UPDATE messages SET deleted = NOW() WHERE id = ?", own)

	s, out := rfRequest(t, "GET", "/api/modtools/messages?filter=takendown&since=1", modToken, nil)
	assert.Equal(t, 200, s)
	ids := map[uint64]bool{}
	if list, ok := out["messages"].([]interface{}); ok {
		for _, m := range list {
			ids[uint64(m.(map[string]interface{})["id"].(float64))] = true
		}
	}
	assert.True(t, ids[down], "a taken-down post is listed")
	assert.False(t, ids[own], "a post its owner deleted is not")
}

// Linked accounts count as one person however the links run, including through an account that
// is not itself in the list.
func TestRF_DistinctPeopleFollowsChains(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("rf_people")
	a := CreateTestUser(t, prefix+"_a", utils.SYSTEMROLE_USER)
	b := CreateTestUser(t, prefix+"_b", utils.SYSTEMROLE_USER)
	c := CreateTestUser(t, prefix+"_c", utils.SYSTEMROLE_USER)
	x := CreateTestUser(t, prefix+"_x", utils.SYSTEMROLE_USER)
	d := CreateTestUser(t, prefix+"_d", utils.SYSTEMROLE_USER)
	link := func(u, v uint64) {
		db.Exec("INSERT INTO users_related (user1, user2, notified) VALUES (?, ?, 0)", u, v)
	}

	link(a, b)
	link(b, c)
	assert.Equal(t, 1, microvolunteering.DistinctPeople(db, []uint64{a, b, c}))
	assert.Equal(t, 1, microvolunteering.DistinctPeople(db, []uint64{a, c, b}))
	assert.Equal(t, 2, microvolunteering.DistinctPeople(db, []uint64{a, c, d}), "a and c are linked through b")

	link(d, x)
	link(x, a)
	assert.Equal(t, 1, microvolunteering.DistinctPeople(db, []uint64{d, a}), "linked through an account outside the list")
}

// An approval carries what the approver saw: the ADMIN's editedat as GET returned it.
func TestRF_AdminApprovalMustMatchWhatWasRead(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("rf_admsaw")
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	id := createTestAdmin(t, modID, "Saw "+prefix)
	t.Cleanup(func() { db.Exec("DELETE FROM admins WHERE id = ?", id) })
	db.Exec("UPDATE admins SET pending = 1 WHERE id = ?", id)

	pending := func() int {
		var p int
		db.Raw("SELECT pending FROM admins WHERE id = ?", id).Scan(&p)
		return p
	}
	readEditedat := func() interface{} {
		s, out := rfRequest(t, "GET", fmt.Sprintf("/api/modtools/admin/%d", id), modToken, nil)
		assert.Equal(t, 200, s)
		if a, ok := out["admin"].(map[string]interface{}); ok {
			return a["editedat"]
		}
		return out["editedat"]
	}

	// Never edited: approval without editedat still works.
	s, _ := rfRequest(t, "PATCH", "/api/modtools/admin", modToken, map[string]interface{}{"id": id, "pending": false})
	assert.Equal(t, 200, s)
	db.Exec("UPDATE admins SET pending = 1, editedat = NULL WHERE id = ?", id)

	// Somebody edits it after the approver read it.
	seen := readEditedat()
	assert.Nil(t, seen)
	s, _ = rfRequest(t, "PATCH", "/api/modtools/admin", modToken, map[string]interface{}{"id": id, "text": "Changed behind their back"})
	assert.Equal(t, 200, s)

	s, out := rfRequest(t, "PATCH", "/api/modtools/admin", modToken, map[string]interface{}{"id": id, "pending": false, "editedat": seen})
	assert.Equal(t, 409, s, "the approver read an older version")
	assert.Equal(t, "This ADMIN has been changed. Please read it again before you approve it.", out["message"])
	assert.Equal(t, 1, pending())

	s, _ = rfRequest(t, "PATCH", "/api/modtools/admin", modToken, map[string]interface{}{"id": id, "pending": false})
	assert.Equal(t, 409, s, "an edited ADMIN needs editedat to be approved")

	current := readEditedat()
	assert.NotNil(t, current)
	s, _ = rfRequest(t, "PATCH", "/api/modtools/admin", modToken, map[string]interface{}{"id": id, "pending": false, "editedat": current})
	assert.Equal(t, 200, s)
	assert.Equal(t, 0, pending())
}

// Replying again to a post already replied to today does not ask the question again.
func TestRF_ReplyGateIsAboutNewPosts(t *testing.T) {
	t.Setenv("REPLY_GATE_AFTER", "2")
	prefix := uniquePrefix("rf_gatesame")
	f := setupReplyGate(t, prefix)
	priorReply(t, f, prefix, 0)
	settledPost(t, f, prefix, "Approve", microvolunteering.ApprovalQuorum)

	msgID, chatID := postAndRoom(t, f, prefix, 1)
	assert.Equal(t, 200, sendInterested(t, f, chatID, msgID), "the second post of the day is free")
	assert.Equal(t, 200, sendInterested(t, f, chatID, msgID), "a second message about the same post is not a new reply")

	other, otherChat := postAndRoom(t, f, prefix, 2)
	assert.Equal(t, 428, sendInterested(t, f, otherChat, other), "a third post needs a pass")
}

// The poster is told who hid their ChitChat post.
func TestRF_NewsfeedTellSaysWhoHidIt(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("rf_nfby")
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	byMembers := CreateTestNewsfeed(t, posterID, 52.2, -0.1, "Members "+prefix)
	byVolunteer := CreateTestNewsfeed(t, posterID, 52.2, -0.1, "Volunteer "+prefix)

	for _, n := range []string{"r1", "r2"} {
		id := CreateTestUser(t, prefix+"_"+n, utils.SYSTEMROLE_USER)
		_, tok := CreateTestSession(t, id)
		rfReportNewsfeed(t, tok, byMembers)
	}
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)
	rfReportNewsfeed(t, modToken, byVolunteer)

	by := func(nf uint64) string {
		var s string
		db.Raw("SELECT JSON_UNQUOTE(JSON_EXTRACT(data, '$.by')) FROM background_tasks WHERE task_type = 'tell_newsfeed_poster' AND JSON_EXTRACT(data, '$.newsfeedid') = ?", nf).Scan(&s)
		return s
	}
	assert.Equal(t, "members", by(byMembers))
	assert.Equal(t, "volunteer", by(byVolunteer))
}
