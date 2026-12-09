package test

import (
	"fmt"
	"testing"

	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/utils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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
		})
	}
}
