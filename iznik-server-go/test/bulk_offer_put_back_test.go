package test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/utils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// When the last item goes, the Taken outcome is added for the owner. Putting an item back on the
// logged-out update page removes that Taken, so the offer is open again with one item available.
// A clearance that an expiry job had closed before the last item went is open again too, with no
// outcome: it is not given back the expiry marker.
func TestBulkPutBackRemovesTheTakenThatCompletionAdded(t *testing.T) {
	db := database.DBConn

	for _, before := range []struct {
		name, outcome string
		comments      interface{}
	}{
		{"open", "", nil},
		{"expired", utils.OUTCOME_EXPIRED, nil},
		{"autowithdrawn", utils.OUTCOME_WITHDRAWN, "Auto-expired"},
	} {
		t.Run(before.name, func(t *testing.T) {
			prefix := uniquePrefix("bpb" + before.name)
			groupID := CreateTestGroup(t, prefix)
			ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
			CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)

			msgID := CreateTestMessage(t, ownerID, groupID, prefix+" Clearance", 55.95, -3.18)
			deskID := addBulkItem(t, msgID, "Desk", 1, "Good")
			db.Exec("UPDATE messages SET availablenow = 1 WHERE id = ?", msgID)
			if before.outcome != "" {
				db.Exec("INSERT INTO messages_outcomes (msgid, outcome, comments) VALUES (?, ?, ?)", msgID, before.outcome, before.comments)
			}

			token := fmt.Sprintf("edittok_%s_0123456789abcdef", prefix)
			setEditToken(t, msgID, token)

			res := postUpdate(t, token, map[string]interface{}{"itemid": deskID, "available": false})
			require.Equal(t, 200, res.StatusCode)
			var outcomes []string
			db.Raw("SELECT outcome FROM messages_outcomes WHERE msgid = ?", msgID).Scan(&outcomes)
			require.Equal(t, []string{utils.OUTCOME_TAKEN}, outcomes, "completing the offer adds Taken")

			res = postUpdate(t, token, map[string]interface{}{"itemid": deskID, "available": true})
			require.Equal(t, 200, res.StatusCode)

			outcomes = nil
			db.Raw("SELECT outcome FROM messages_outcomes WHERE msgid = ?", msgID).Scan(&outcomes)
			assert.Empty(t, outcomes, "putting the item back removes the Taken that completion added")

			var availablenow int
			db.Raw("SELECT availablenow FROM messages WHERE id = ?", msgID).Scan(&availablenow)
			assert.Equal(t, 1, availablenow, "the offer is open again with its item")
		})
	}
}

// A Taken the member recorded is theirs. Putting an item back afterwards does not remove it,
// whether or not they left a comment with it.
func TestBulkPutBackKeepsATakenTheMemberRecorded(t *testing.T) {
	db := database.DBConn

	for _, recorded := range []struct {
		name     string
		comments interface{}
	}{
		{"nocomment", nil},
		{"comment", "Gone to a good home"},
	} {
		t.Run(recorded.name, func(t *testing.T) {
			prefix := uniquePrefix("bpk" + recorded.name)
			groupID := CreateTestGroup(t, prefix)
			ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
			CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)

			msgID := CreateTestMessage(t, ownerID, groupID, prefix+" Clearance", 55.95, -3.18)
			deskID := addBulkItem(t, msgID, "Desk", 1, "Good")
			db.Exec("UPDATE messages_bulk_items SET available = 0 WHERE id = ?", deskID)
			db.Exec("UPDATE messages SET availablenow = 0 WHERE id = ?", msgID)
			db.Exec("INSERT INTO messages_outcomes (msgid, outcome, comments) VALUES (?, ?, ?)", msgID, utils.OUTCOME_TAKEN, recorded.comments)

			token := fmt.Sprintf("edittok_%s_0123456789abcdef", prefix)
			setEditToken(t, msgID, token)
			res := postUpdate(t, token, map[string]interface{}{"itemid": deskID, "available": true})
			require.Equal(t, 200, res.StatusCode)

			var taken int64
			db.Raw("SELECT COUNT(*) FROM messages_outcomes WHERE msgid = ? AND outcome = ?", msgID, utils.OUTCOME_TAKEN).Scan(&taken)
			assert.Equal(t, int64(1), taken, "the member's Taken stays")

			var available, availablenow int
			db.Raw("SELECT available FROM messages_bulk_items WHERE id = ?", deskID).Scan(&available)
			db.Raw("SELECT availablenow FROM messages WHERE id = ?", msgID).Scan(&availablenow)
			assert.Equal(t, 1, available, "the put-back was applied to the item")
			assert.Equal(t, 1, availablenow, "the put-back was applied to the post")
		})
	}
}

// completeClearanceByItems builds a clearance with one Desk, takes the Desk through the update
// page so the offer completes, and returns the owner's token, the post and the Desk.
func completeClearanceByItems(t *testing.T, prefix string) (token string, msgID, deskID uint64) {
	db := database.DBConn
	groupID := CreateTestGroup(t, prefix)
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)
	grantClearance(t, ownerID)
	token = getToken(t, ownerID)

	msgID = CreateTestMessage(t, ownerID, groupID, prefix+" Clearance", 55.95, -3.18)
	deskID = addBulkItem(t, msgID, "Desk", 1, "Good")
	db.Exec("UPDATE messages SET availablenow = 1 WHERE id = ?", msgID)

	edit := fmt.Sprintf("edittok_%s_0123456789abcdef", prefix)
	setEditToken(t, msgID, edit)
	res := postUpdate(t, edit, map[string]interface{}{"itemid": deskID, "available": false})
	require.Equal(t, 200, res.StatusCode)

	var outcomes []string
	db.Raw("SELECT outcome FROM messages_outcomes WHERE msgid = ?", msgID).Scan(&outcomes)
	require.Equal(t, []string{utils.OUTCOME_TAKEN}, outcomes, "completing the offer adds Taken")
	return token, msgID, deskID
}

func patchBulkItems(t *testing.T, token string, body map[string]interface{}) {
	b, _ := json.Marshal(body)
	req := httptest.NewRequest("PATCH", "/api/message?jwt="+token, bytes.NewBuffer(b))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, 10000)
	require.NoError(t, err)
	require.Equal(t, 200, resp.StatusCode)
}

// Saving a finished clearance with a new item puts something on offer, so the Taken that
// completion added is taken back.
func TestBulkEditAddingAnItemTakesBackTheCompletionTaken(t *testing.T) {
	db := database.DBConn
	token, msgID, deskID := completeClearanceByItems(t, uniquePrefix("bea"))

	patchBulkItems(t, token, map[string]interface{}{
		"id": msgID,
		"bulkitems": []map[string]interface{}{
			{"id": deskID, "name": "Desk", "quantity": 1, "condition": "Good"},
			{"name": "Chair", "quantity": 2, "condition": "Used"},
		},
	})

	var outcomes []string
	db.Raw("SELECT outcome FROM messages_outcomes WHERE msgid = ?", msgID).Scan(&outcomes)
	assert.Empty(t, outcomes, "a new item is on offer, so the Taken goes")
}

// Saving a finished clearance with only a changed description puts nothing back: the Taken stays
// and the item stays gone.
func TestBulkEditThatPutsNothingBackKeepsTheCompletionTaken(t *testing.T) {
	db := database.DBConn
	token, msgID, deskID := completeClearanceByItems(t, uniquePrefix("ben"))

	patchBulkItems(t, token, map[string]interface{}{
		"id": msgID,
		"bulkitems": []map[string]interface{}{
			{"id": deskID, "name": "Desk", "quantity": 1, "condition": "Good", "description": "Oak, with drawers"},
		},
	})

	var outcomes []string
	db.Raw("SELECT outcome FROM messages_outcomes WHERE msgid = ?", msgID).Scan(&outcomes)
	assert.Equal(t, []string{utils.OUTCOME_TAKEN}, outcomes, "nothing was put back, so the Taken stays")

	var available int
	db.Raw("SELECT available FROM messages_bulk_items WHERE id = ?", deskID).Scan(&available)
	assert.Equal(t, 0, available, "the Desk is still gone")
}

// The Taken that completing a clearance adds carries the same mark the expiry jobs write,
// spelled as the feedback column and the happiness lists spell it, so it is never counted or
// shown as a member's words.
func TestBulkCompletionTakenCarriesTheMarkAndIsNotFeedback(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("bmk")
	groupID := CreateTestGroup(t, prefix)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)

	msgID := CreateTestMessage(t, ownerID, groupID, prefix+" Clearance", 55.95, -3.18)
	deskID := addBulkItem(t, msgID, "Desk", 1, "Good")
	db.Exec("UPDATE messages SET availablenow = 1 WHERE id = ?", msgID)
	edit := fmt.Sprintf("edittok_%s_0123456789abcdef", prefix)
	setEditToken(t, msgID, edit)
	res := postUpdate(t, edit, map[string]interface{}{"itemid": deskID, "available": false})
	require.Equal(t, 200, res.StatusCode)

	var row struct {
		Comments *string
		Feedback int
	}
	db.Raw("SELECT comments, feedback FROM messages_outcomes WHERE msgid = ? AND outcome = ?", msgID, utils.OUTCOME_TAKEN).Scan(&row)
	require.NotNil(t, row.Comments)
	assert.Equal(t, "Auto-Expired", *row.Comments, "the mark is spelled as the happiness lists spell it")
	assert.Equal(t, 0, row.Feedback, "the mark is not feedback")

	work := getSessionWork(t, modToken)
	assert.Equal(t, float64(0), work["happiness"].(float64), "the moderator's happiness count leaves the mark out")

	url := fmt.Sprintf("/api/memberships?groupid=%d&collection=Happiness&jwt=%s", groupID, modToken)
	resp, err := getApp().Test(httptest.NewRequest("GET", url, nil), -1)
	require.NoError(t, err)
	require.Equal(t, 200, resp.StatusCode)
	results, _ := parseHappinessResponse(t, resp)
	for _, r := range results {
		m, _ := r["message"].(map[string]interface{})
		if m != nil {
			assert.NotEqual(t, float64(msgID), m["id"], "the Happiness list leaves the post out")
		}
	}
}

// Completion and put-back decide from availablenow. A read outside a transaction goes to the
// read replica in production, which can answer with the value from before the write, and an
// unlocked read lets a completion and a put-back of one post overlap. The test database has no
// replica, so a call cannot show the difference: this reads the source and fails if the read
// of availablenow is not made on the transaction's connection with a lock on the post.
func TestBulkOutcomeReadsAvailableNowInsideTheTransactionWithALock(t *testing.T) {
	body := uxFunctionBody(t, "../message/bulkEdit.go", "recordBulkOutcomeIfComplete")
	txStart := strings.Index(body, "db.Transaction(")
	read := strings.Index(body, `Select("availablenow")`)
	require.GreaterOrEqual(t, txStart, 0, "the transaction was not found")
	require.GreaterOrEqual(t, read, 0, "the read of availablenow was not found")
	assert.Less(t, txStart, read, "the read of availablenow comes after the transaction starts")

	line := body[strings.LastIndex(body[:read], "\n")+1 : read+strings.Index(body[read:], "\n")]
	assert.Contains(t, line, "tx.", "the read is made on the transaction")
	assert.Contains(t, line, "clause.Locking", "the read locks the post's row")
}

// An owner who pressed completed in a chase-up email has an intended Taken. Finishing by items and
// putting one back reopens the offer, so the intent goes too: the hourly job must not close the
// offer again with a Taken nobody can take back.
func TestBulkPutBackClearsTheIntendedTaken(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("bpi")
	groupID := CreateTestGroup(t, prefix)
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)
	msgID := CreateTestMessage(t, ownerID, groupID, prefix+" Clearance", 55.95, -3.18)
	deskID := addBulkItem(t, msgID, "Desk", 1, "Good")
	db.Exec("UPDATE messages SET availablenow = 1 WHERE id = ?", msgID)
	db.Exec("INSERT INTO messages_outcomes_intended (msgid, outcome) VALUES (?, 'Taken') ON DUPLICATE KEY UPDATE outcome = VALUES(outcome)", msgID)

	token := fmt.Sprintf("edittok_%s_0123456789abcdef", prefix)
	setEditToken(t, msgID, token)
	res := postUpdate(t, token, map[string]interface{}{"itemid": deskID, "available": false})
	require.Equal(t, 200, res.StatusCode)
	res = postUpdate(t, token, map[string]interface{}{"itemid": deskID, "available": true})
	require.Equal(t, 200, res.StatusCode)

	var intended int64
	db.Raw("SELECT COUNT(*) FROM messages_outcomes_intended WHERE msgid = ?", msgID).Scan(&intended)
	assert.Zero(t, intended, "the intended Taken goes with the Taken that was taken back")
}

// A Taken the owner recorded is not taken back, so an intended Taken beside it is left alone.
func TestBulkPutBackKeepsTheIntendedTakenWhenTheOwnersTakenStays(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("bpj")
	groupID := CreateTestGroup(t, prefix)
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)
	msgID := CreateTestMessage(t, ownerID, groupID, prefix+" Clearance", 55.95, -3.18)
	deskID := addBulkItem(t, msgID, "Desk", 1, "Good")
	db.Exec("UPDATE messages_bulk_items SET available = 0 WHERE id = ?", deskID)
	db.Exec("UPDATE messages SET availablenow = 0 WHERE id = ?", msgID)
	db.Exec("INSERT INTO messages_outcomes (msgid, outcome) VALUES (?, ?)", msgID, utils.OUTCOME_TAKEN)
	db.Exec("INSERT INTO messages_outcomes_intended (msgid, outcome) VALUES (?, 'Taken') ON DUPLICATE KEY UPDATE outcome = VALUES(outcome)", msgID)

	token := fmt.Sprintf("edittok_%s_0123456789abcdef", prefix)
	setEditToken(t, msgID, token)
	res := postUpdate(t, token, map[string]interface{}{"itemid": deskID, "available": true})
	require.Equal(t, 200, res.StatusCode)

	var intended int64
	db.Raw("SELECT COUNT(*) FROM messages_outcomes_intended WHERE msgid = ?", msgID).Scan(&intended)
	assert.Equal(t, int64(1), intended, "nothing was taken back, so the intent stays")
}

// The completion reads availablenow with a row lock on the post. The statement the database receives is recorded for
// a completion made through the update page: the read selects availablenow from messages for the post's id and ends
// FOR UPDATE.
func TestBulkCompletionReadsAvailableNowWithForUpdateOnThePostsRow(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("bforupdate")
	groupID := CreateTestGroup(t, prefix)
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)
	msgID := CreateTestMessage(t, ownerID, groupID, prefix+" Clearance", 55.95, -3.18)
	deskID := addBulkItem(t, msgID, "Desk", 1, "Good")
	db.Exec("UPDATE messages SET availablenow = 1 WHERE id = ?", msgID)
	token := fmt.Sprintf("edittok_%s_0123456789abcdef", prefix)
	setEditToken(t, msgID, token)

	var queries []string
	database.DBConn = db.Session(&gorm.Session{Logger: &queryRecorder{sql: &queries}})
	res := postUpdate(t, token, map[string]interface{}{"itemid": deskID, "available": false})
	database.DBConn = db
	require.Equal(t, 200, res.StatusCode)

	found := false
	for _, q := range queries {
		if strings.Contains(q, "availablenow") && strings.Contains(q, fmt.Sprintf("WHERE id = %d", msgID)) &&
			strings.HasPrefix(q, "SELECT availablenow FROM") && strings.HasSuffix(strings.TrimSpace(q), "FOR UPDATE") {
			found = true
		}
	}
	assert.True(t, found, "no read of availablenow ending FOR UPDATE on the post's row in: %v", queries)
}
