package test

import (
	"bytes"
	json2 "encoding/json"
	"fmt"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/utils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func postNewsfeedReply(t *testing.T, token string, replyto uint64, message string) int {
	t.Helper()
	body := fmt.Sprintf(`{"message":%q,"replyto":%d}`, message, replyto)
	req := httptest.NewRequest("POST", "/api/newsfeed?jwt="+token, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, 5000)
	require.NoError(t, err)
	return resp.StatusCode
}

func TestNewsfeedReplyMustNameAPostThatExists(t *testing.T) {
	prefix := uniquePrefix("nf_thread_missing")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)
	nfID := CreateTestNewsfeed(t, userID, 52.2, -0.1, "Thread start "+prefix)

	assert.Equal(t, 400, postNewsfeedReply(t, token, nfID+1000000, "Reply to nothing "+prefix))

	var count int64
	database.DBConn.Raw("SELECT COUNT(*) FROM newsfeed WHERE message = ?", "Reply to nothing "+prefix).Scan(&count)
	assert.Equal(t, int64(0), count)

	// A deleted parent is still accepted.
	database.DBConn.Exec("UPDATE newsfeed SET deleted = NOW() WHERE id = ?", nfID)
	assert.Equal(t, 200, postNewsfeedReply(t, token, nfID, "Reply to deleted "+prefix))
}

func TestNewsfeedReferMustNameAPostThatExists(t *testing.T) {
	prefix := uniquePrefix("nf_refer_missing")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)
	nfID := CreateTestNewsfeed(t, userID, 52.2, -0.1, "Refer start "+prefix)

	resp := newsfeedAction(t, token, map[string]interface{}{"id": nfID + 1000000, "action": "ReferToWanted"})
	assert.Equal(t, 400, resp.StatusCode)

	var count int64
	database.DBConn.Raw("SELECT COUNT(*) FROM newsfeed WHERE replyto = ?", nfID+1000000).Scan(&count)
	assert.Equal(t, int64(0), count)

	resp = newsfeedAction(t, token, map[string]interface{}{"id": nfID, "action": "ReferToWanted"})
	assert.Equal(t, 200, resp.StatusCode)
}

func TestNewsfeedAttachToThreadRefusesALoop(t *testing.T) {
	prefix := uniquePrefix("nf_attach_loop")
	groupID := CreateTestGroup(t, prefix)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	headID := CreateTestNewsfeed(t, modID, 52.2, -0.1, "Attach head "+prefix)
	replyID := CreateTestNewsfeed(t, modID, 52.2, -0.1, "Attach reply "+prefix)
	otherID := CreateTestNewsfeed(t, modID, 52.2, -0.1, "Attach other "+prefix)
	database.DBConn.Exec("UPDATE newsfeed SET replyto = ? WHERE id = ?", headID, replyID)
	t.Cleanup(func() {
		database.DBConn.Exec("UPDATE newsfeed SET replyto = NULL WHERE id IN (?, ?, ?)", headID, replyID, otherID)
	})

	parentOf := func(id uint64) uint64 {
		var p *uint64
		database.DBConn.Raw("SELECT replyto FROM newsfeed WHERE id = ?", id).Scan(&p)
		if p == nil {
			return 0
		}
		return *p
	}

	// To itself.
	resp := newsfeedAction(t, modToken, map[string]interface{}{"id": headID, "action": "AttachToThread", "replyto": headID})
	assert.Equal(t, 400, resp.StatusCode)
	// To its own reply.
	resp = newsfeedAction(t, modToken, map[string]interface{}{"id": headID, "action": "AttachToThread", "replyto": replyID})
	assert.Equal(t, 400, resp.StatusCode)
	// To a post that does not exist.
	resp = newsfeedAction(t, modToken, map[string]interface{}{"id": otherID, "action": "AttachToThread", "replyto": otherID + 1000000})
	assert.Equal(t, 400, resp.StatusCode)
	assert.Equal(t, uint64(0), parentOf(headID))
	assert.Equal(t, uint64(0), parentOf(otherID))

	// An ordinary attach still works.
	resp = newsfeedAction(t, modToken, map[string]interface{}{"id": otherID, "action": "AttachToThread", "replyto": replyID})
	assert.Equal(t, 200, resp.StatusCode)
	assert.Equal(t, replyID, parentOf(otherID))
}

func TestNewsfeedThreadWithALoopInStoredDataStillLoads(t *testing.T) {
	prefix := uniquePrefix("nf_stored_loop")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)
	aID := CreateTestNewsfeed(t, userID, 52.2, -0.1, "Loop A "+prefix)
	bID := CreateTestNewsfeed(t, userID, 52.2, -0.1, "Loop B "+prefix)
	selfID := CreateTestNewsfeed(t, userID, 52.2, -0.1, "Loop self "+prefix)

	// Clearing replyto first lets any walk still running find nothing and stop.
	t.Cleanup(func() {
		database.DBConn.Exec("UPDATE newsfeed SET replyto = NULL WHERE id IN (?, ?, ?)", aID, bID, selfID)
		database.DBConn.Exec("DELETE FROM newsfeed WHERE replyto IN (?, ?, ?)", aID, bID, selfID)
	})
	database.DBConn.Exec("UPDATE newsfeed SET replyto = ? WHERE id = ?", bID, aID)
	database.DBConn.Exec("UPDATE newsfeed SET replyto = ? WHERE id = ?", aID, bID)
	database.DBConn.Exec("UPDATE newsfeed SET replyto = ? WHERE id = ?", selfID, selfID)

	for _, id := range []uint64{aID, bID, selfID} {
		resp, err := getApp().Test(httptest.NewRequest("GET", "/api/newsfeed/"+strconv.FormatUint(id, 10), nil), 3000)
		require.NoError(t, err, "thread %d should load", id)
		assert.Equal(t, 200, resp.StatusCode)

		var single struct {
			ID      uint64 `json:"id"`
			Replies []struct {
				ID uint64 `json:"id"`
			} `json:"replies"`
		}
		json2.Unmarshal(rsp(resp), &single)
		assert.Equal(t, id, single.ID)
	}

	// A reply bumps the thread up the chain, which must stop too.
	assert.Equal(t, 200, postNewsfeedReply(t, token, aID, "Reply in loop "+prefix))
}

func TestNewsfeedDeepThreadLoadsUpToTheLimit(t *testing.T) {
	prefix := uniquePrefix("nf_deep")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	headID := CreateTestNewsfeed(t, userID, 52.2, -0.1, "Deep head "+prefix)

	// A chain of 30 replies, deeper than any real thread.
	parent := headID
	ids := []uint64{headID}
	for i := 0; i < 30; i++ {
		id := CreateTestNewsfeed(t, userID, 52.2, -0.1, fmt.Sprintf("Deep %d %s", i, prefix))
		database.DBConn.Exec("UPDATE newsfeed SET replyto = ? WHERE id = ?", parent, id)
		ids = append(ids, id)
		parent = id
	}

	resp, err := getApp().Test(httptest.NewRequest("GET", "/api/newsfeed/"+strconv.FormatUint(headID, 10), nil), 5000)
	require.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	type node struct {
		ID      uint64 `json:"id"`
		Replies []json2.RawMessage
	}
	depth := 0
	raw := rsp(resp)
	for {
		var n node
		require.NoError(t, json2.Unmarshal(raw, &n))
		if len(n.Replies) == 0 {
			break
		}
		depth++
		raw = n.Replies[0]
	}
	assert.Equal(t, 30, depth)

	// The deepest reply finds the head of its thread.
	resp, err = getApp().Test(httptest.NewRequest("GET", "/api/newsfeed/"+strconv.FormatUint(ids[30], 10), nil), 5000)
	require.NoError(t, err)
	var leaf struct {
		Threadhead uint64 `json:"threadhead"`
	}
	json2.Unmarshal(rsp(resp), &leaf)
	assert.Equal(t, headID, leaf.Threadhead)
}
