package test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"testing"

	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/utils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A member TrashNothing knows by id, on a community, with a post there.
func tnMemberFixture(t *testing.T, prefix string, tnuserid uint64) (userID, groupID, msgID uint64) {
	db := database.DBConn
	groupID = CreateTestGroup(t, prefix)
	userID = CreateTestUser(t, prefix+"_tn", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)
	db.Exec("UPDATE users SET tnuserid = NULL WHERE tnuserid = ?", tnuserid)
	db.Exec("UPDATE users SET tnuserid = ? WHERE id = ?", tnuserid, userID)
	msgID = CreateTestMessage(t, userID, groupID, prefix+" Offer", 55.9533, -3.1883)
	return
}

func partnerCall(t *testing.T, method, url string, body map[string]interface{}) int {
	var buf *bytes.Buffer
	if body != nil {
		b, _ := json.Marshal(body)
		buf = bytes.NewBuffer(b)
	} else {
		buf = bytes.NewBuffer(nil)
	}
	req := httptest.NewRequest(method, url, buf)
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, -1)
	require.NoError(t, err)
	return resp.StatusCode
}

func TestOtherPartnerCannotNameTNMember(t *testing.T) {
	prefix := uniquePrefix("pscope_other")
	db := database.DBConn
	userID, groupID, msgID := tnMemberFixture(t, prefix, 77811)
	key := insertTestPartnerKey(t, prefix, "partner.example.com")
	defer db.Exec("DELETE FROM partners_keys WHERE partner = ?", prefix+"_partner")

	other := CreateTestGroup(t, prefix+"_other")
	assert.Equal(t, 403, partnerCall(t, "PUT", fmt.Sprintf("/api/memberships?partner=%s&tnuserid=77811&groupid=%d", key, other), nil))
	assert.Equal(t, 403, partnerCall(t, "DELETE", fmt.Sprintf("/api/memberships?partner=%s&tnuserid=77811&groupid=%d", key, groupID), nil))
	assert.Equal(t, 403, partnerCall(t, "POST", fmt.Sprintf("/api/message?partner=%s&tnuserid=77811", key),
		map[string]interface{}{"id": msgID, "action": "Promise"}))
	assert.Equal(t, 403, partnerCall(t, "PATCH", fmt.Sprintf("/api/message?partner=%s&tnuserid=77811", key),
		map[string]interface{}{"id": msgID, "subject": "Changed"}))

	var joined, stillMember int64
	db.Raw("SELECT COUNT(*) FROM memberships WHERE userid = ? AND groupid = ?", userID, other).Scan(&joined)
	db.Raw("SELECT COUNT(*) FROM memberships WHERE userid = ? AND groupid = ?", userID, groupID).Scan(&stillMember)
	assert.Zero(t, joined)
	assert.Equal(t, int64(1), stillMember)

	var subject string
	db.Raw("SELECT subject FROM messages WHERE id = ?", msgID).Scan(&subject)
	assert.NotEqual(t, "Changed", subject)
}

func TestPartnerKeyWithNoDomainOnlyReads(t *testing.T) {
	prefix := uniquePrefix("pscope_nodomain")
	db := database.DBConn
	userID := CreateTestUser(t, prefix+"_u", utils.SYSTEMROLE_USER)
	email := prefix + "@example.com"
	db.Exec("INSERT INTO users_emails (userid, email, preferred, added) VALUES (?, ?, 1, NOW())", userID, email)
	groupID := CreateTestGroup(t, prefix)
	msgID := CreateTestMessage(t, userID, groupID, prefix+" Offer", 55.9533, -3.1883)

	key := prefix + "_key"
	db.Exec("INSERT INTO partners_keys (partner, `key`) VALUES (?, ?)", prefix+"_partner", key)
	defer db.Exec("DELETE FROM partners_keys WHERE partner = ?", prefix+"_partner")

	assert.Equal(t, 403, partnerCall(t, "PUT", fmt.Sprintf("/api/memberships?partner=%s&email=%s&groupid=%d", key, email, groupID), nil))
	assert.Equal(t, 403, partnerCall(t, "PATCH", fmt.Sprintf("/api/message?partner=%s&email=%s", key, email),
		map[string]interface{}{"id": msgID, "subject": "Changed"}))

	var joined int64
	db.Raw("SELECT COUNT(*) FROM memberships WHERE userid = ? AND groupid = ?", userID, groupID).Scan(&joined)
	assert.Zero(t, joined)

	// Reading goes on working.
	assert.Equal(t, 200, partnerCall(t, "GET", fmt.Sprintf("/api/message/%d?partner=%s", msgID, key), nil))
}

func TestTNPartnerStillActsForItsMember(t *testing.T) {
	prefix := uniquePrefix("pscope_tn")
	db := database.DBConn
	userID, _, msgID := tnMemberFixture(t, prefix, 77812)
	key := insertTestPartnerKey(t, prefix, "user.trashnothing.com")
	defer db.Exec("DELETE FROM partners_keys WHERE partner = ?", prefix+"_partner")

	other := CreateTestGroup(t, prefix+"_other")
	assert.Equal(t, 200, partnerCall(t, "PUT", fmt.Sprintf("/api/memberships?partner=%s&tnuserid=77812&groupid=%d", key, other), nil))
	assert.Equal(t, 200, partnerCall(t, "PATCH", fmt.Sprintf("/api/message?partner=%s&tnuserid=77812", key),
		map[string]interface{}{"id": msgID, "subject": "Changed by TN"}))

	var joined int64
	db.Raw("SELECT COUNT(*) FROM memberships WHERE userid = ? AND groupid = ?", userID, other).Scan(&joined)
	assert.Equal(t, int64(1), joined)
}

func TestPartnerJoinAndPostReturnsNoPassword(t *testing.T) {
	prefix := uniquePrefix("pscope_nopw")
	db := database.DBConn
	userID, groupID, _ := tnMemberFixture(t, prefix, 77813)
	db.Exec("DELETE FROM users_logins WHERE userid = ? AND type = 'Native'", userID)
	key := insertTestPartnerKey(t, prefix, "user.trashnothing.com")
	defer db.Exec("DELETE FROM partners_keys WHERE partner = ?", prefix+"_partner")

	db.Exec("INSERT INTO messages (fromuser, type, subject, textbody, message, arrival, date, source) VALUES (?, 'Offer', 'Offer: Test lamp', 'A lamp', 'A lamp', NOW(), NOW(), 'Platform')", userID)
	var draftID uint64
	db.Raw("SELECT id FROM messages WHERE fromuser = ? ORDER BY id DESC LIMIT 1", userID).Scan(&draftID)
	db.Exec("INSERT INTO messages_drafts (msgid, groupid, userid) VALUES (?, ?, ?)", draftID, groupID, userID)

	b, _ := json.Marshal(map[string]interface{}{"id": draftID, "action": "JoinAndPost"})
	req := httptest.NewRequest("POST", fmt.Sprintf("/api/message?partner=%s&tnuserid=77813", key), bytes.NewBuffer(b))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, -1)
	require.NoError(t, err)
	require.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	assert.Nil(t, result["newpassword"], "a password is never handed to a partner")

	var logins int64
	db.Raw("SELECT COUNT(*) FROM users_logins WHERE userid = ? AND type = 'Native'", userID).Scan(&logins)
	assert.Zero(t, logins)
}
