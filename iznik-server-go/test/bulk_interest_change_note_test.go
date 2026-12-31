package test

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/queue"
	"github.com/freegle/iznik-server-go/utils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type pendingChangeNote struct {
	Data    string
	Waiting bool
}

func pendingChangeNotes(msgid, userid uint64) []pendingChangeNote {
	var rows []pendingChangeNote
	database.DBConn.Raw("SELECT data, created_at > NOW() AS waiting FROM background_tasks WHERE task_type = ? AND processed_at IS NULL "+
		"AND JSON_EXTRACT(data, '$.msgid') = ? AND JSON_EXTRACT(data, '$.userid') = ? ORDER BY id",
		queue.TaskBulkInterestChanged, msgid, userid).Scan(&rows)
	return rows
}

// When the giver changes what somebody asked for, a note to them is queued to go a
// minute later, holding what they had asked for before the change.
func TestGiverChangeQueuesANoteToThePerson(t *testing.T) {
	prefix := uniquePrefix("bulknote")
	groupID := CreateTestGroup(t, prefix)
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	wanterID := CreateTestUser(t, prefix+"_wanter", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)
	msgID := CreateTestMessage(t, ownerID, groupID, prefix+" Clearance", 55.95, -3.18)
	chairID := addBulkItem(t, msgID, "Chair", 6, "Good")
	deskID := addBulkItem(t, msgID, "Desk", 2, "Good")

	post := func(asUser, forUser uint64, picks map[uint64]int) {
		var bi []map[string]interface{}
		for id, q := range picks {
			bi = append(bi, map[string]interface{}{"bulkitemid": id, "quantity": q})
		}
		body := map[string]interface{}{"action": "BulkInterest", "id": msgID, "interestuserid": forUser, "bulkinterest": bi}
		bb, _ := json.Marshal(body)
		req := httptest.NewRequest("POST", "/api/message?jwt="+getToken(t, asUser), bytes.NewBuffer(bb))
		req.Header.Set("Content-Type", "application/json")
		resp, err := getApp().Test(req, 10000)
		require.NoError(t, err)
		require.Equal(t, 200, resp.StatusCode)
	}

	post(wanterID, wanterID, map[uint64]int{chairID: 4, deskID: 1})
	assert.Empty(t, pendingChangeNotes(msgID, wanterID), "the person's own request queues no note")

	post(ownerID, wanterID, map[uint64]int{chairID: 2})
	notes := pendingChangeNotes(msgID, wanterID)
	require.Len(t, notes, 1)
	assert.True(t, notes[0].Waiting, "the note waits a little before it goes")
	var data struct {
		Msgid   uint64            `json:"msgid"`
		Userid  uint64            `json:"userid"`
		Giverid uint64            `json:"giverid"`
		Before  map[string]uint64 `json:"before"`
	}
	require.NoError(t, json.Unmarshal([]byte(notes[0].Data), &data))
	assert.Equal(t, ownerID, data.Giverid)
	assert.Equal(t, uint64(4), data.Before[strconv.FormatUint(chairID, 10)])
	assert.Equal(t, uint64(1), data.Before[strconv.FormatUint(deskID, 10)])

	// Taking an item away altogether queues a note too.
	post(ownerID, wanterID, map[uint64]int{deskID: 0})
	assert.Len(t, pendingChangeNotes(msgID, wanterID), 2)

	// When the person then changes their own request, the giver's notes are not sent:
	// their own message says what they want.
	post(wanterID, wanterID, map[uint64]int{chairID: 3})
	assert.Empty(t, pendingChangeNotes(msgID, wanterID))
}
