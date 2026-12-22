package test

import (
	"bytes"
	"encoding/json"
	json2 "encoding/json"
	"fmt"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/freegle/iznik-server-go/aiimage"
	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/embedding"
	"github.com/freegle/iznik-server-go/log"
	"github.com/freegle/iznik-server-go/message"
	"github.com/freegle/iznik-server-go/queue"
	user2 "github.com/freegle/iznik-server-go/user"
	"github.com/freegle/iznik-server-go/utils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMessages(t *testing.T) {
	// Create test group with messages
	prefix := uniquePrefix("msg")
	groupID := CreateTestGroup(t, prefix)
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)

	// Create two messages for the test
	mid := CreateTestMessage(t, userID, groupID, "Test Offer Item 1", 55.9533, -3.1883)
	mid2 := CreateTestMessage(t, userID, groupID, "Test Offer Item 2", 55.9533, -3.1883)

	// Get messages on the group
	resp, _ := getApp().Test(httptest.NewRequest("GET", "/api/group/"+fmt.Sprint(groupID)+"/message", nil))
	assert.Equal(t, 200, resp.StatusCode)

	var mids []uint64
	json2.Unmarshal(rsp(resp), &mids)
	assert.Greater(t, len(mids), 0)

	// Get the message
	resp, _ = getApp().Test(httptest.NewRequest("GET", "/api/message/"+fmt.Sprint(mid), nil))
	assert.Equal(t, 200, resp.StatusCode)

	var msg message.Message
	json2.Unmarshal(rsp(resp), &msg)
	assert.Equal(t, mid, msg.ID)

	// Get the same message multiple times to test the array variant
	resp, _ = getApp().Test(httptest.NewRequest("GET", "/api/message/"+fmt.Sprint(mid)+","+fmt.Sprint(mid2), nil))
	assert.Equal(t, 200, resp.StatusCode)

	messages := []message.Message{}
	json2.Unmarshal(rsp(resp), &messages)
	assert.Equal(t, 2, len(messages))
	assert.True(t, (messages[0].ID == mid && messages[1].ID == mid2) || (messages[0].ID == mid2 && messages[1].ID == mid))

	// Test too many
	url := "/api/message/"
	for i := 0; i < 30; i++ {
		url += fmt.Sprint(mid) + ","
	}
	resp, _ = getApp().Test(httptest.NewRequest("GET", url, nil))
	assert.Equal(t, 400, resp.StatusCode)

	// Get the user
	resp, _ = getApp().Test(httptest.NewRequest("GET", "/api/user/"+fmt.Sprint(userID), nil))
	assert.Equal(t, 200, resp.StatusCode)

	var u user2.User
	json2.Unmarshal(rsp(resp), &u)
	assert.Equal(t, userID, u.ID)
	assert.Greater(t, len(u.Displayname), 0)

	// Shouldn't see memberships without auth
	assert.Equal(t, len(u.Memberships), 0)

	// Get invalid message/user - use very high IDs guaranteed not to exist
	resp, _ = getApp().Test(httptest.NewRequest("GET", "/api/message/999999999", nil))
	assert.Equal(t, 404, resp.StatusCode)
	resp, _ = getApp().Test(httptest.NewRequest("GET", "/api/user/999999999", nil))
	assert.Equal(t, 404, resp.StatusCode)

	// Get the message as the sender
	midArray := []string{fmt.Sprint(mid)}
	msgDetails := message.GetMessagesByIds(userID, midArray, false)[0]
	assert.Equal(t, mid, msgDetails.ID)
}

func TestBounds(t *testing.T) {
	// Create a message in specific bounds for this test
	prefix := uniquePrefix("bounds")
	groupID := CreateTestGroup(t, prefix)
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)
	CreateTestMessage(t, userID, groupID, "Test Bounds Item", 55.9533, -3.1883)

	// Get within the bounds
	resp, _ := getApp().Test(httptest.NewRequest("GET", "/api/message/inbounds?swlat=55&swlng=-3.5&nelat=56&nelng=-3", nil))
	assert.Equal(t, 200, resp.StatusCode)

	var msgs []message.MessageSummary
	json2.Unmarshal(rsp(resp), &msgs)
	assert.Greater(t, len(msgs), 0)

	// Repeat but logged in
	_, token := CreateFullTestUser(t, prefix+"_auth")
	resp, _ = getApp().Test(httptest.NewRequest("GET", "/api/message/inbounds?swlat=55&swlng=-3.5&nelat=56&nelng=-3&jwt="+token, nil))
	assert.Equal(t, 200, resp.StatusCode)
	json2.Unmarshal(rsp(resp), &msgs)
	assert.Greater(t, len(msgs), 0)

	// Get outside bounds
	resp, _ = getApp().Test(httptest.NewRequest("GET", "/api/message/inbounds?swlng=55&swlat=-3.5&nelng=56&nelat=-3", nil))
	assert.Equal(t, 200, resp.StatusCode)
	json2.Unmarshal(rsp(resp), &msgs)
	assert.Equal(t, len(msgs), 0)
}

// TestBoundsDedupsMultiGroup verifies that a message cross-posted to two groups
// shows as a single pin on the public map, even though messages_spatial now holds
// one row per group (both within the viewport).
func TestBoundsDedupsMultiGroup(t *testing.T) {
	db := database.DBConn

	prefix := uniquePrefix("bounds_dedup")
	groupA := CreateTestGroup(t, prefix+"_a")
	groupB := CreateTestGroup(t, prefix+"_b")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	CreateTestMembership(t, userID, groupA, utils.ROLE_MEMBER)

	lat, lng := 55.9533, -3.1883
	msgID := CreateTestMessage(t, userID, groupA, "Test MultiGroup Bounds Item", lat, lng)
	db.Exec("INSERT INTO messages_groups (msgid, groupid, arrival, collection, autoreposts) "+
		"VALUES (?, ?, NOW(), 'Approved', 0)", msgID, groupB)
	db.Exec(fmt.Sprintf("INSERT INTO messages_spatial (msgid, point, successful, groupid, arrival, msgtype) "+
		"VALUES (?, ST_GeomFromText(?, %d), 0, ?, NOW(), 'Offer')", utils.SRID),
		msgID, fmt.Sprintf("POINT(%f %f)", lng, lat), groupB)

	// Logged out: only the spatial subquery contributes, so a missing dedup would
	// surface the message twice (one row per group).
	resp, _ := getApp().Test(httptest.NewRequest("GET", "/api/message/inbounds?swlat=55&swlng=-3.5&nelat=56&nelng=-3", nil))
	assert.Equal(t, 200, resp.StatusCode)

	var msgs []message.MessageSummary
	json2.Unmarshal(rsp(resp), &msgs)

	count := 0
	for _, m := range msgs {
		if m.ID == msgID {
			count++
		}
	}
	assert.Equal(t, 1, count, "cross-posted message should appear once on the map, not once per group")
}

func TestMyGroups(t *testing.T) {
	// Get logged out - should return 401
	resp, _ := getApp().Test(httptest.NewRequest("GET", "/api/message/mygroups", nil))
	assert.Equal(t, 401, resp.StatusCode)

	// Create a full test user with group membership and message
	prefix := uniquePrefix("mygroups")
	userID, token := CreateFullTestUser(t, prefix)

	// Create a group the user is in with a message
	groupID := CreateTestGroup(t, prefix+"_grp")
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)
	CreateTestMessage(t, userID, groupID, "Test MyGroups Item", 55.9533, -3.1883)

	// Should be able to fetch messages in our groups
	resp, _ = getApp().Test(httptest.NewRequest("GET", "/api/message/mygroups?jwt="+token, nil))
	assert.Equal(t, 200, resp.StatusCode)

	var msgs []message.MessageSummary
	json2.Unmarshal(rsp(resp), &msgs)
	// We expect at least some messages (could be from other tests too)
}

// TestMyGroupsDedupsMultiGroup verifies that a message cross-posted to two groups
// the viewer is a member of appears exactly once in the mygroups browse, even
// though messages_spatial now holds one row per group.
func TestMyGroupsDedupsMultiGroup(t *testing.T) {
	db := database.DBConn

	prefix := uniquePrefix("mygroups_dedup")
	viewerID, token := CreateFullTestUser(t, prefix+"_viewer")
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)

	groupA := CreateTestGroup(t, prefix+"_a")
	groupB := CreateTestGroup(t, prefix+"_b")
	CreateTestMembership(t, viewerID, groupA, utils.ROLE_MEMBER)
	CreateTestMembership(t, viewerID, groupB, utils.ROLE_MEMBER)
	CreateTestMembership(t, posterID, groupA, utils.ROLE_MEMBER)
	CreateTestMembership(t, posterID, groupB, utils.ROLE_MEMBER)

	// Message posted on group A (CreateTestMessage adds the messages_groups +
	// messages_spatial rows for A), then cross-posted to group B.
	lat, lng := 55.9533, -3.1883
	msgID := CreateTestMessage(t, posterID, groupA, "Test MultiGroup MyGroups Item", lat, lng)
	db.Exec("INSERT INTO messages_groups (msgid, groupid, arrival, collection, autoreposts) "+
		"VALUES (?, ?, NOW(), 'Approved', 0)", msgID, groupB)
	db.Exec(fmt.Sprintf("INSERT INTO messages_spatial (msgid, point, successful, groupid, arrival, msgtype) "+
		"VALUES (?, ST_GeomFromText(?, %d), 0, ?, NOW(), 'Offer')", utils.SRID),
		msgID, fmt.Sprintf("POINT(%f %f)", lng, lat), groupB)

	resp, _ := getApp().Test(httptest.NewRequest("GET", "/api/message/mygroups?jwt="+token, nil))
	assert.Equal(t, 200, resp.StatusCode)

	var msgs []message.MessageSummary
	json2.Unmarshal(rsp(resp), &msgs)

	count := 0
	for _, m := range msgs {
		if m.ID == msgID {
			count++
		}
	}
	assert.Equal(t, 1, count, "cross-posted message should appear exactly once in mygroups, not once per group")
}

// TestCrossPost_FullReadSurface threads a single message cross-posted to two groups
// through the whole public + mod read surface, asserting it is visible on BOTH groups
// (the messages_spatial per-group fix, audit §G1/H1) and deduplicated to exactly one
// row everywhere it should collapse. End-to-end companion to the per-component unit
// tests (multi-group plan §I).
func TestCrossPost_FullReadSurface(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("crosspost_readsurface")

	groupA := CreateTestGroup(t, prefix+"_a")
	groupB := CreateTestGroup(t, prefix+"_b")

	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	viewerID, viewerToken := CreateFullTestUser(t, prefix+"_viewer")
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, posterID, groupA, utils.ROLE_MEMBER)
	CreateTestMembership(t, posterID, groupB, utils.ROLE_MEMBER)
	CreateTestMembership(t, viewerID, groupA, utils.ROLE_MEMBER)
	CreateTestMembership(t, viewerID, groupB, utils.ROLE_MEMBER)
	CreateTestMembership(t, modID, groupA, utils.ROLE_MODERATOR)
	CreateTestMembership(t, modID, groupB, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	// Rare, short (<=10 char) coined word so the search index hit is deterministic and
	// our message stays within the SEARCH_LIMIT top results in the shared test DB.
	searchWord := fmt.Sprintf("zq%d", time.Now().UnixNano()%100000)
	subject := fmt.Sprintf("OFFER: %s sofa (EH1)", searchWord)
	lat, lng := 55.9533, -3.1883

	// Posted + approved on group A (helper adds messages_groups/spatial/index for A).
	msgID := CreateTestMessage(t, posterID, groupA, subject, lat, lng)

	// Cross-post to group B. Under the one-row spatial model messages_spatial keeps
	// a single row per message (UNIQUE(msgid)); the cross-post's group membership
	// lives in messages_groups, which browse/search join through.
	db.Exec("INSERT INTO messages_groups (msgid, groupid, arrival, collection, autoreposts) VALUES (?, ?, NOW(), 'Approved', 0)", msgID, groupB)

	// Seed the embedding store so the pure-vector search can find the post. The
	// store holds one entry per message keyed to its single spatial group (A) —
	// search is spatial-reach based, so the post is found via group A's area, not
	// via its group-B cross-post membership.
	embedding.ResetQueryCache()
	crossVec := makeTestVec(1.0)
	embedding.Global.SetEntries([]embedding.Entry{
		{Msgid: msgID, Groupid: groupA, Msgtype: "Offer", Lat: lat, Lng: lng,
			Subject: subject, Arrival: time.Now(), SubjectVec: crossVec},
	})
	crossSidecar := mockSidecarReturning(t, crossVec[:])
	embedding.SetSidecarURL(crossSidecar.URL)
	t.Cleanup(func() {
		embedding.Global.SetEntries(nil)
		embedding.SetSidecarURL("")
		embedding.ResetQueryCache()
		crossSidecar.Close()
	})

	defer func() {
		db.Exec("DELETE FROM messages_spatial WHERE msgid = ?", msgID)
		db.Exec("DELETE FROM messages_groups WHERE msgid = ?", msgID)
		db.Exec("DELETE FROM messages WHERE id = ?", msgID)
	}()

	// 1. One-row spatial: a cross-post keeps a single messages_spatial row; both groups'
	//    membership is recorded in messages_groups (which the read queries join through).
	var spatialCount, approvedGroups int64
	db.Raw("SELECT COUNT(*) FROM messages_spatial WHERE msgid = ?", msgID).Scan(&spatialCount)
	db.Raw("SELECT COUNT(*) FROM messages_groups WHERE msgid = ? AND collection = 'Approved'", msgID).Scan(&approvedGroups)
	assert.Equal(t, int64(1), spatialCount, "one-row spatial: a cross-post has a single messages_spatial row")
	assert.Equal(t, int64(2), approvedGroups, "cross-post is approved on both groups (messages_groups)")

	// 2. Combined ModTools list (groupid=0, covers all the mod's groups) returns the
	//    cross-post exactly once, not once per group.
	mtURL := fmt.Sprintf("/api/modtools/messages?collection=Approved&fromuser=%d&jwt=%s", posterID, modToken)
	resp, err := getApp().Test(httptest.NewRequest("GET", mtURL, nil))
	require.NoError(t, err)
	require.Equal(t, 200, resp.StatusCode)
	var mtBody map[string]interface{}
	json2.NewDecoder(resp.Body).Decode(&mtBody)
	mtCount := 0
	if ids, ok := mtBody["messages"].([]interface{}); ok {
		for _, id := range ids {
			if uint64(id.(float64)) == msgID {
				mtCount++
			}
		}
	}
	assert.Equal(t, 1, mtCount, "cross-post should appear once in the combined mod queue")

	// 3. mygroups browse for a viewer in BOTH groups: exactly once (read-side dedup).
	resp, _ = getApp().Test(httptest.NewRequest("GET", "/api/message/mygroups?jwt="+viewerToken, nil))
	assert.Equal(t, 200, resp.StatusCode)
	var browse []message.MessageSummary
	json2.Unmarshal(rsp(resp), &browse)
	browseCount := 0
	for _, m := range browse {
		if m.ID == msgID {
			browseCount++
		}
	}
	assert.Equal(t, 1, browseCount, "cross-post should appear once in mygroups browse")

	// 4. Search is spatial-reach based (Edward, 2026-07): a post is found via the
	//    area of its single spatial group, not on every group it was cross-posted
	//    or rippled into. The store holds one entry keyed to group A (the spatial
	//    group), so a search filtered to group A finds it exactly once, and a
	//    search filtered to group B (a non-spatial cross-post membership) does not.
	//    This replaces the retired keyword index's per-(msgid,groupid) behaviour.
	searchCount := func(groupid uint64) int {
		u := fmt.Sprintf("/api/message/search/%s?groupids=%d&jwt=%s", searchWord, groupid, viewerToken)
		r, e := getApp().Test(httptest.NewRequest("GET", u, nil))
		require.NoError(t, e)
		require.Equal(t, 200, r.StatusCode)
		var results []message.SearchResult
		json2.Unmarshal(rsp(r), &results)
		c := 0
		for _, res := range results {
			if res.Msgid == msgID {
				c++
			}
		}
		return c
	}
	assert.Equal(t, 1, searchCount(groupA), "cross-post is searchable on its spatial group A exactly once")
	assert.Equal(t, 0, searchCount(groupB), "cross-post is NOT searchable on the non-spatial group B (spatial-reach search)")
}

// TestCrossPost_SingleGroupBrowse verifies a message cross-posted to group B still appears in
// group B's single-group browse (/message/mygroups/:id, the gid>0 path) even though its single
// messages_spatial row stores group A. Group membership is resolved via the messages_groups
// EXISTS join, not messages_spatial.groupid.
func TestCrossPost_SingleGroupBrowse(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("crosspost_singlegroup")

	groupA := CreateTestGroup(t, prefix+"_a")
	groupB := CreateTestGroup(t, prefix+"_b")
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, posterID, groupA, utils.ROLE_MEMBER)
	CreateTestMembership(t, posterID, groupB, utils.ROLE_MEMBER)
	viewerID, viewerToken := CreateFullTestUser(t, prefix+"_viewer")
	CreateTestMembership(t, viewerID, groupB, utils.ROLE_MEMBER)

	lat, lng := 55.9533, -3.1883
	// Approved on A (helper writes the single messages_spatial row, groupid=A); cross-posted
	// to B via messages_groups only (one-row spatial keeps A's row).
	msgID := CreateTestMessage(t, posterID, groupA, "OFFER cross-post single-group browse", lat, lng)
	db.Exec("INSERT INTO messages_groups (msgid, groupid, arrival, collection, autoreposts) VALUES (?, ?, NOW(), 'Approved', 0)", msgID, groupB)
	defer func() {
		db.Exec("DELETE FROM messages_spatial WHERE msgid = ?", msgID)
		db.Exec("DELETE FROM messages_groups WHERE msgid = ?", msgID)
		db.Exec("DELETE FROM messages WHERE id = ?", msgID)
	}()

	resp, _ := getApp().Test(httptest.NewRequest("GET", fmt.Sprintf("/api/message/mygroups/%d?jwt=%s", groupB, viewerToken), nil))
	assert.Equal(t, 200, resp.StatusCode)

	var browse []message.MessageSummary
	json2.Unmarshal(rsp(resp), &browse)
	found := 0
	for _, m := range browse {
		if m.ID == msgID {
			found++
		}
	}
	assert.Equal(t, 1, found, "cross-post appears in group B's single-group browse via the messages_groups join, though its spatial row stores group A")
}

// TestCrossPost_HeldOnOneGroupReadSurface holds a pending cross-post on one group only
// via the real Hold endpoint, then asserts the mod read surface reflects it per-group:
// held on A, still plain-pending on B, and deduplicated to one row in the combined
// queue. Exercises the write->read path through the live HTTP handlers (multi-group
// plan §I), unlike the unit tests that pre-seed heldby in SQL.
func TestCrossPost_HeldOnOneGroupReadSurface(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("crosspost_held")

	groupA := CreateTestGroup(t, prefix+"_a")
	groupB := CreateTestGroup(t, prefix+"_b")
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, posterID, groupA, utils.ROLE_MEMBER)
	CreateTestMembership(t, posterID, groupB, utils.ROLE_MEMBER)
	CreateTestMembership(t, modID, groupA, utils.ROLE_MODERATOR)
	CreateTestMembership(t, modID, groupB, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	// Pending cross-post on both groups.
	msgID := createPendingMessage(t, posterID, groupA, prefix)
	db.Exec("INSERT INTO messages_groups (msgid, groupid, arrival, collection, autoreposts, contentcheck_checked_at) VALUES (?, ?, NOW(), 'Pending', 0, NOW())",
		msgID, groupB)
	defer func() {
		db.Exec("DELETE FROM messages_groups WHERE msgid = ?", msgID)
		db.Exec("DELETE FROM messages WHERE id = ?", msgID)
	}()

	// Hold on group A only, via the real endpoint.
	holdBody, _ := json.Marshal(map[string]interface{}{"id": msgID, "action": "Hold", "groupid": groupA})
	holdReq := httptest.NewRequest("POST", fmt.Sprintf("/api/message?jwt=%s", modToken), bytes.NewBuffer(holdBody))
	holdReq.Header.Set("Content-Type", "application/json")
	holdResp, err := getApp().Test(holdReq)
	require.NoError(t, err)
	require.Equal(t, 200, holdResp.StatusCode)

	// 1. Hold is per-group: A held by the mod, B untouched.
	var heldByA *uint64
	var heldByB *uint64
	db.Raw("SELECT heldby FROM messages_groups WHERE msgid = ? AND groupid = ?", msgID, groupA).Scan(&heldByA)
	db.Raw("SELECT heldby FROM messages_groups WHERE msgid = ? AND groupid = ?", msgID, groupB).Scan(&heldByB)
	require.NotNil(t, heldByA, "group A copy should be held")
	assert.Equal(t, modID, *heldByA, "group A copy should be held by the acting mod")
	assert.Nil(t, heldByB, "group B copy must NOT be held (per-group hold)")

	// 2. group/work splits it correctly: A counts it as held (pendingother), B as plain
	//    pending. Fresh groups, so these counts are isolated to our message.
	resp, _ := getApp().Test(httptest.NewRequest("GET", "/api/group/work?jwt="+modToken, nil))
	assert.Equal(t, 200, resp.StatusCode)
	var work []struct {
		Groupid      uint64 `json:"groupid"`
		Pending      int64  `json:"pending"`
		Pendingother int64  `json:"pendingother"`
	}
	json2.Unmarshal(rsp(resp), &work)
	var gA, gB *struct {
		Groupid      uint64 `json:"groupid"`
		Pending      int64  `json:"pending"`
		Pendingother int64  `json:"pendingother"`
	}
	for i := range work {
		if work[i].Groupid == groupA {
			gA = &work[i]
		}
		if work[i].Groupid == groupB {
			gB = &work[i]
		}
	}
	require.NotNil(t, gA, "group A should be in group/work results")
	require.NotNil(t, gB, "group B should be in group/work results")
	assert.Equal(t, int64(0), gA.Pending, "held-on-A copy must not be in group A 'pending'")
	assert.GreaterOrEqual(t, gA.Pendingother, int64(1), "held-on-A copy must be in group A 'pendingother'")
	assert.GreaterOrEqual(t, gB.Pending, int64(1), "unheld-on-B copy must be in group B 'pending'")
	assert.Equal(t, int64(0), gB.Pendingother, "unheld-on-B copy must not be in group B 'pendingother'")

	// 3. The combined Pending mod queue still returns the cross-post exactly once.
	mtURL := fmt.Sprintf("/api/modtools/messages?collection=Pending&fromuser=%d&jwt=%s", posterID, modToken)
	mtResp, err := getApp().Test(httptest.NewRequest("GET", mtURL, nil))
	require.NoError(t, err)
	require.Equal(t, 200, mtResp.StatusCode)
	var mtBody map[string]interface{}
	json2.NewDecoder(mtResp.Body).Decode(&mtBody)
	mtCount := 0
	if ids, ok := mtBody["messages"].([]interface{}); ok {
		for _, id := range ids {
			if uint64(id.(float64)) == msgID {
				mtCount++
			}
		}
	}
	assert.Equal(t, 1, mtCount, "held cross-post should appear once in the combined pending queue")
}

// A hold belongs to a (message, group) pair, so groups[].heldby carries the truth: there
// is no correct message-wide value for a post that reached several groups. A mod of BOTH
// groups is the case no message-wide value can serve - the old field said "held" while she
// was administering the unheld copy, which hid every action button on it (Discourse 9970/2).
// Up-to-date consumers read groups[].heldby for the group they are acting on.
//
// The message-level heldby remains in the payload for BUNDLED APP CLIENTS ONLY - see
// TestMessagePayloadKeepsMessageLevelHeldbyForBundledApps. This test pins the per-group
// truth, which is what the 9970/2 fix depends on.
func TestMessagePayloadCarriesHoldPerGroupNotMessageWide(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("heldpayload")

	groupHeld := CreateTestGroup(t, prefix+"_held")
	groupUnheld := CreateTestGroup(t, prefix+"_unheld")
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, posterID, groupHeld, utils.ROLE_MEMBER)
	CreateTestMembership(t, posterID, groupUnheld, utils.ROLE_MEMBER)
	// The mod moderates BOTH groups — the multi-group mod this bug is about.
	CreateTestMembership(t, modID, groupHeld, utils.ROLE_MODERATOR)
	CreateTestMembership(t, modID, groupUnheld, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	msgID := createPendingMessage(t, posterID, groupHeld, prefix)
	db.Exec("INSERT INTO messages_groups (msgid, groupid, arrival, collection, autoreposts, contentcheck_checked_at) VALUES (?, ?, NOW(), 'Pending', 0, NOW())",
		msgID, groupUnheld)
	defer func() {
		db.Exec("DELETE FROM messages_groups WHERE msgid = ?", msgID)
		db.Exec("DELETE FROM messages WHERE id = ?", msgID)
	}()

	// Hold on one group only, through the real endpoint.
	holdBody, _ := json.Marshal(map[string]interface{}{"id": msgID, "action": "Hold", "groupid": groupHeld})
	holdReq := httptest.NewRequest("POST", fmt.Sprintf("/api/message?jwt=%s", modToken), bytes.NewBuffer(holdBody))
	holdReq.Header.Set("Content-Type", "application/json")
	holdResp, err := getApp().Test(holdReq)
	require.NoError(t, err)
	require.Equal(t, 200, holdResp.StatusCode)

	resp, err := getApp().Test(httptest.NewRequest("GET",
		fmt.Sprintf("/api/message/%d?jwt=%s", msgID, modToken), nil))
	require.NoError(t, err)
	require.Equal(t, 200, resp.StatusCode)

	var payload map[string]interface{}
	require.NoError(t, json2.Unmarshal(rsp(resp), &payload))

	// The per-group rows carry the truth, and only the held group is held.
	groups, ok := payload["groups"].([]interface{})
	require.True(t, ok, "payload should carry groups[]")
	seen := map[uint64]interface{}{}
	for _, g := range groups {
		gm := g.(map[string]interface{})
		seen[uint64(gm["groupid"].(float64))] = gm["heldby"]
	}
	require.Contains(t, seen, groupHeld)
	require.Contains(t, seen, groupUnheld)
	assert.NotNil(t, seen[groupHeld], "the group the hold was placed on reports the holder")
	assert.Nil(t, seen[groupUnheld], "the group with no hold must not report one")
}

// The ModTools app bundles its web build into the binary (capacitor.config.modtools.js
// sets webDir with no server.url), and the production APK ships on a weekly-at-best
// cadence, so an installed app runs frontend code that is days or weeks old. That code
// renders held state from the MESSAGE-level heldby: `v-if="message.heldby"` for the
// "Held by X" notice and `v-if="!message.heldby"` for the Hold button.
//
// When the message-level field was dropped, every installed app stopped showing holds at
// all, and Hold appeared to do nothing: the POST succeeded, the client re-fetched, and
// with no heldby in the payload the button never became Release (Discourse 9481/636 -
// "I press the button, it whirls for a few seconds and doesn't hold").
//
// So the field stays, computed from the per-group rows, until the app floor has moved
// past the per-group frontend. Removing it again breaks every un-updated app.
func TestMessagePayloadKeepsMessageLevelHeldbyForBundledApps(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("heldcompat")

	groupID := CreateTestGroup(t, prefix)
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, posterID, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	msgID := createPendingMessage(t, posterID, groupID, prefix)
	defer func() {
		db.Exec("DELETE FROM messages_groups WHERE msgid = ?", msgID)
		db.Exec("DELETE FROM messages WHERE id = ?", msgID)
	}()

	fetch := func() map[string]interface{} {
		resp, err := getApp().Test(httptest.NewRequest("GET",
			fmt.Sprintf("/api/message/%d?jwt=%s", msgID, modToken), nil))
		require.NoError(t, err)
		require.Equal(t, 200, resp.StatusCode)
		var payload map[string]interface{}
		require.NoError(t, json2.Unmarshal(rsp(resp), &payload))
		return payload
	}

	// Before the hold the app must see an unheld post, so the Hold button shows.
	before := fetch()
	_, present := before["heldby"]
	require.True(t, present, "message payload must carry a message-level heldby for bundled apps")
	assert.Nil(t, before["heldby"], "an unheld post reports no holder")

	holdBody, _ := json.Marshal(map[string]interface{}{"id": msgID, "action": "Hold", "groupid": groupID})
	holdReq := httptest.NewRequest("POST", fmt.Sprintf("/api/message?jwt=%s", modToken), bytes.NewBuffer(holdBody))
	holdReq.Header.Set("Content-Type", "application/json")
	holdResp, err := getApp().Test(holdReq)
	require.NoError(t, err)
	require.Equal(t, 200, holdResp.StatusCode)

	// This is the re-fetch the client does straight after a successful hold. Without a
	// message-level heldby here the app's UI is byte-identical to before the hold.
	after := fetch()
	require.NotNil(t, after["heldby"], "after a hold the app must see the post as held")
	assert.Equal(t, float64(modID), after["heldby"], "the message-level heldby names the holder")

	// Releasing clears it again, so the app returns to showing Hold.
	releaseBody, _ := json.Marshal(map[string]interface{}{"id": msgID, "action": "Release", "groupid": groupID})
	releaseReq := httptest.NewRequest("POST", fmt.Sprintf("/api/message?jwt=%s", modToken), bytes.NewBuffer(releaseBody))
	releaseReq.Header.Set("Content-Type", "application/json")
	releaseResp, err := getApp().Test(releaseReq)
	require.NoError(t, err)
	require.Equal(t, 200, releaseResp.StatusCode)

	assert.Nil(t, fetch()["heldby"], "after a release the app must see the post as unheld again")
}

func TestMessagesByUser(t *testing.T) {
	// Create a user with a message
	prefix := uniquePrefix("usermsg")
	groupID := CreateTestGroup(t, prefix)
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)
	CreateTestMessage(t, userID, groupID, "Test User Message", 55.9533, -3.1883)

	resp, _ := getApp().Test(httptest.NewRequest("GET", "/api/user/"+fmt.Sprint(userID)+"/message", nil))
	assert.Equal(t, 200, resp.StatusCode)

	var msgs []message.MessageSummary
	json2.Unmarshal(rsp(resp), &msgs)
	assert.Greater(t, len(msgs), 0)

	resp, _ = getApp().Test(httptest.NewRequest("GET", "/api/user/"+fmt.Sprint(userID)+"/message?active=true", nil))
	assert.Equal(t, 200, resp.StatusCode)

	json2.Unmarshal(rsp(resp), &msgs)
	assert.Greater(t, len(msgs), 0)

	// Invalid user
	resp, _ = getApp().Test(httptest.NewRequest("GET", "/api/user/z/message", nil))
	assert.Equal(t, 404, resp.StatusCode)
}

// Regression: rippling-out writes a messages_groups row (rippled_in=1) per group a post ripples
// into, so the same post has many messages_groups rows. My Posts must still show the post ONCE
// (at its origin group), not once per group — the join must restrict to the origin (rippled_in=0)
// membership. Before the fix this returned the post once per group.
func TestMyPostsRippledMessageAppearsOnce(t *testing.T) {
	prefix := uniquePrefix("ripplededup")
	originGroup := CreateTestGroup(t, prefix+"orig")
	rippledGroupA := CreateTestGroup(t, prefix+"ripA")
	rippledGroupB := CreateTestGroup(t, prefix+"ripB")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	CreateTestMembership(t, userID, originGroup, utils.ROLE_MEMBER)
	msgID := CreateTestMessage(t, userID, originGroup, "OFFER: Rippled Downlighter", 51.5, -0.1)

	// Simulate ExpandService::rippleIntoNewGroups: the post gains a messages_groups row
	// (rippled_in=1) in each rippled-into group, exactly as the live rippler does.
	db := database.DBConn
	for _, g := range []uint64{rippledGroupA, rippledGroupB} {
		db.Exec("INSERT INTO messages_groups (msgid, groupid, arrival, collection, autoreposts, rippled_in) "+
			"VALUES (?, ?, NOW(), 'Approved', 0, 1)", msgID, g)
	}

	_, token := CreateTestSession(t, userID)

	resp, _ := getApp().Test(httptest.NewRequest("GET", "/api/user/"+fmt.Sprint(userID)+"/message?active=true&jwt="+token, nil))
	require.Equal(t, 200, resp.StatusCode)

	var msgs []message.MessageSummary
	json2.Unmarshal(rsp(resp), &msgs)

	count := 0
	for _, m := range msgs {
		if m.ID == msgID {
			count++
		}
	}
	assert.Equal(t, 1, count, "a post rippled into multiple groups must appear exactly once in My Posts")
}

func TestActiveQueryExcludesExpiredMessages(t *testing.T) {
	prefix := uniquePrefix("expire")
	groupID := CreateTestGroup(t, prefix)
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)
	_, token := CreateTestSession(t, userID)

	// Recent message (1 day old) — should appear in active.
	recentID := CreateTestMessageWithArrival(t, userID, groupID, "OFFER: Fresh Sofa", 55.9533, -3.1883, 1)

	// Old message (200 days old, well past default 90-day Offer expiry) — should NOT appear in active.
	oldID := CreateTestMessageWithArrival(t, userID, groupID, "OFFER: Ancient Chair", 55.9533, -3.1883, 200)

	// Active query should include recent, exclude old.
	resp, _ := getApp().Test(httptest.NewRequest("GET", "/api/user/"+fmt.Sprint(userID)+"/message?active=true&jwt="+token, nil))
	assert.Equal(t, 200, resp.StatusCode)

	var msgs []message.MessageSummary
	json2.Unmarshal(rsp(resp), &msgs)

	foundRecent := false
	foundOld := false
	for _, m := range msgs {
		if m.ID == recentID {
			foundRecent = true
		}
		if m.ID == oldID {
			foundOld = true
		}
	}
	assert.True(t, foundRecent, "Recent message should appear in active query")
	assert.False(t, foundOld, "Expired message should be excluded from active query")

	// Non-active query should return both, with old marked as hasoutcome=true.
	resp, _ = getApp().Test(httptest.NewRequest("GET", "/api/user/"+fmt.Sprint(userID)+"/message?active=false&jwt="+token, nil))
	assert.Equal(t, 200, resp.StatusCode)

	json2.Unmarshal(rsp(resp), &msgs)

	for _, m := range msgs {
		if m.ID == recentID {
			assert.False(t, m.Hasoutcome, "Recent message should not have hasoutcome set")
		}
		if m.ID == oldID {
			assert.True(t, m.Hasoutcome, "Expired message should have hasoutcome=true in non-active query")
		}
	}
}

// A returned/rejected post is aged against the same expiry as any other post
// (maxagetoshow / EXPIRE_TIME, 90 days for the default group — matching V1's
// own-posts age cap), but by its ORIGINAL date rather than arrival. A rejected
// post's arrival can be recent while the post itself is years old, which would
// otherwise keep a long-dead rejected message in the member's active posts.
// Reporter: Discourse topic 9481/561.
func TestOldRejectedMessageClassifiedAsOld(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("oldrej")
	groupID := CreateTestGroup(t, prefix)
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)
	_, token := CreateTestSession(t, userID)

	var locationID uint64
	db.Raw("SELECT id FROM locations LIMIT 1").Scan(&locationID)

	// createRejected inserts a Rejected post (no spatial row, as rejected posts
	// aren't public) with a given original date and a RECENT arrival.
	createRejected := func(subject string, dateDaysAgo int) uint64 {
		db.Exec("INSERT INTO messages (fromuser, subject, textbody, message, type, locationid, arrival, date) "+
			"VALUES (?, ?, 'body', 'body', 'Offer', ?, DATE_SUB(NOW(), INTERVAL 1 DAY), DATE_SUB(NOW(), INTERVAL ? DAY))",
			userID, subject, locationID, dateDaysAgo)
		var id uint64
		db.Raw("SELECT id FROM messages WHERE fromuser = ? AND subject = ? ORDER BY id DESC LIMIT 1",
			userID, subject).Scan(&id)
		require.NotZero(t, id)
		db.Exec("INSERT INTO messages_groups (msgid, groupid, arrival, collection, autoreposts) "+
			"VALUES (?, ?, DATE_SUB(NOW(), INTERVAL 1 DAY), 'Rejected', 0)", id, groupID)
		t.Cleanup(func() {
			db.Exec("DELETE FROM messages_groups WHERE msgid = ?", id)
			db.Exec("DELETE FROM messages WHERE id = ?", id)
		})
		return id
	}

	oldRejID := createRejected("OFFER: Ancient Rejected Lamp", 400) // years-old → Old
	// 60 days: past the reporter's "month" suggestion but within the 90-day
	// expiry — under V1 parity this is still active (not a separate shorter rule).
	midRejID := createRejected("OFFER: Two-Month Rejected Chair", 60)

	// active=true: old rejected excluded, mid-age (within expiry) still present.
	resp, _ := getApp().Test(httptest.NewRequest("GET", "/api/user/"+fmt.Sprint(userID)+"/message?active=true&jwt="+token, nil))
	assert.Equal(t, 200, resp.StatusCode)
	var msgs []message.MessageSummary
	json2.Unmarshal(rsp(resp), &msgs)

	foundOld, foundMid := false, false
	for _, m := range msgs {
		if m.ID == oldRejID {
			foundOld = true
		}
		if m.ID == midRejID {
			foundMid = true
		}
	}
	assert.False(t, foundOld, "Years-old rejected post should NOT appear in active")
	assert.True(t, foundMid, "Rejected post within the 90-day expiry should still appear in active (V1 parity)")

	// active=false: old rejected marked hasoutcome=true (Old); mid one not.
	resp, _ = getApp().Test(httptest.NewRequest("GET", "/api/user/"+fmt.Sprint(userID)+"/message?active=false&jwt="+token, nil))
	assert.Equal(t, 200, resp.StatusCode)
	json2.Unmarshal(rsp(resp), &msgs)
	for _, m := range msgs {
		if m.ID == oldRejID {
			assert.True(t, m.Hasoutcome, "Years-old rejected post should be hasoutcome=true (Old) in non-active query")
		}
		if m.ID == midRejID {
			assert.False(t, m.Hasoutcome, "Rejected post within expiry should not be marked Old")
		}
	}
}

func TestExpiredPromisedMessageExcludedFromActive(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("exprms")
	groupID := CreateTestGroup(t, prefix)
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	promiserID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)
	_, token := CreateTestSession(t, userID)

	// Old message (200 days) with a promise — should be excluded from active
	// because it's past the expiry age. Promises don't prevent expiry.
	msgID := CreateTestMessageWithArrival(t, userID, groupID, "OFFER: Promised Table", 55.9533, -3.1883, 200)
	db.Exec("INSERT INTO messages_promises (msgid, userid) VALUES (?, ?)", msgID, promiserID)
	t.Cleanup(func() {
		db.Exec("DELETE FROM messages_promises WHERE msgid = ?", msgID)
	})

	resp, _ := getApp().Test(httptest.NewRequest("GET", "/api/user/"+fmt.Sprint(userID)+"/message?active=true&jwt="+token, nil))
	assert.Equal(t, 200, resp.StatusCode)

	var msgs []message.MessageSummary
	json2.Unmarshal(rsp(resp), &msgs)

	found := false
	for _, m := range msgs {
		if m.ID == msgID {
			found = true
		}
	}
	assert.False(t, found, "Expired promised message should NOT appear in active query")
}

func TestExpiredMessageWithRecentChatKeptActive(t *testing.T) {
	// An old message past expiry age should remain active if there's recent
	// chat activity referencing it (ongoing conversation).
	db := database.DBConn
	prefix := uniquePrefix("exprchat")
	groupID := CreateTestGroup(t, prefix)
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	otherID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)
	_, token := CreateTestSession(t, userID)

	// Old message (200 days) — would normally expire.
	msgID := CreateTestMessageWithArrival(t, userID, groupID, "OFFER: "+prefix+" chat item", 55.9533, -3.1883, 200)

	// Create a chat room between the two users and a recent chat message
	// referencing the old message.
	var chatID uint64
	db.Exec("INSERT INTO chat_rooms (user1, user2, chattype, latestmessage) VALUES (?, ?, 'User2User', NOW())", userID, otherID)
	db.Raw("SELECT id FROM chat_rooms WHERE user1 = ? AND user2 = ? AND chattype = 'User2User'", userID, otherID).Scan(&chatID)
	db.Exec("INSERT INTO chat_messages (chatid, userid, message, type, refmsgid, date, processingsuccessful, reviewrequired, reviewrejected) VALUES (?, ?, 'Is this still available?', 'Default', ?, NOW(), 1, 0, 0)",
		chatID, otherID, msgID)
	t.Cleanup(func() {
		db.Exec("DELETE FROM chat_messages WHERE chatid = ?", chatID)
		db.Exec("DELETE FROM chat_rooms WHERE id = ?", chatID)
	})

	resp, _ := getApp().Test(httptest.NewRequest("GET", "/api/user/"+fmt.Sprint(userID)+"/message?active=true&jwt="+token, nil))
	assert.Equal(t, 200, resp.StatusCode)

	var msgs []message.MessageSummary
	json2.Unmarshal(rsp(resp), &msgs)

	found := false
	for _, m := range msgs {
		if m.ID == msgID {
			found = true
		}
	}
	assert.True(t, found, "Old message with recent chat should remain active")
}

func TestExpiredMessageHeldActiveByUnrelatedRoomChatAgedOut(t *testing.T) {
	// An old post must NOT be kept in active My Posts merely because the chat ROOM
	// that once referenced it has had recent UNRELATED activity. Freegle user-to-user
	// rooms are one long-lived room per pair of people, so chat_rooms.latestmessage
	// tracks any conversation between them. Recency must be judged by the chat message
	// that actually references the post (refmsgid), not the room's overall last
	// message — otherwise old posts get pinned active whenever the two users chat
	// about anything else (Discourse 9481/583). Companion to
	// TestExpiredMessageWithRecentChatKeptActive: same shape, but the reference is OLD
	// while the room is recent, so this one must age out.
	db := database.DBConn
	prefix := uniquePrefix("roomchat")
	groupID := CreateTestGroup(t, prefix)
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	otherID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)
	_, token := CreateTestSession(t, userID)

	// Old message (200 days) — past expiry.
	msgID := CreateTestMessageWithArrival(t, userID, groupID, "OFFER: "+prefix+" stale shared-room item", 55.9533, -3.1883, 200)

	// Long-lived room whose LATEST message is recent (unrelated chat), but the chat
	// message that references THIS post is old — the discussion of this post ended
	// long ago.
	var chatID uint64
	db.Exec("INSERT INTO chat_rooms (user1, user2, chattype, latestmessage) VALUES (?, ?, 'User2User', NOW())", userID, otherID)
	db.Raw("SELECT id FROM chat_rooms WHERE user1 = ? AND user2 = ? AND chattype = 'User2User'", userID, otherID).Scan(&chatID)
	db.Exec("INSERT INTO chat_messages (chatid, userid, message, type, refmsgid, date, processingsuccessful, reviewrequired, reviewrejected) VALUES (?, ?, 'interested long ago', 'Default', ?, DATE_SUB(NOW(), INTERVAL 200 DAY), 1, 0, 0)",
		chatID, otherID, msgID)
	t.Cleanup(func() {
		db.Exec("DELETE FROM chat_messages WHERE chatid = ?", chatID)
		db.Exec("DELETE FROM chat_rooms WHERE id = ?", chatID)
	})

	resp, _ := getApp().Test(httptest.NewRequest("GET", "/api/user/"+fmt.Sprint(userID)+"/message?active=true&jwt="+token, nil))
	assert.Equal(t, 200, resp.StatusCode)

	var msgs []message.MessageSummary
	json2.Unmarshal(rsp(resp), &msgs)

	found := false
	for _, m := range msgs {
		if m.ID == msgID {
			found = true
		}
	}
	assert.False(t, found, "Old post must age out of active My Posts despite recent UNRELATED chat in the shared room (Discourse 9481/583)")
}

func TestNonSpatialMessageMarkedOldInInactiveQuery(t *testing.T) {
	// Messages without a spatial entry (not publicly visible) should be marked
	// hasoutcome=true in the active=false response so the client's old/active
	// split matches the active=true HAVING clause.
	db := database.DBConn
	prefix := uniquePrefix("nonspatial")
	groupID := CreateTestGroup(t, prefix)
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)
	_, token := CreateTestSession(t, userID)

	// Create a message and remove its spatial entry to simulate a post that
	// was removed from the index (e.g. by the V1 expiry cron).
	msgID := CreateTestMessageWithArrival(t, userID, groupID, "OFFER: No Spatial", 55.9533, -3.1883, 10)
	db.Exec("DELETE FROM messages_spatial WHERE msgid = ?", msgID)

	// active=true: should NOT include it (HAVING requires spatialid IS NOT NULL).
	resp, _ := getApp().Test(httptest.NewRequest("GET", "/api/user/"+fmt.Sprint(userID)+"/message?active=true&jwt="+token, nil))
	assert.Equal(t, 200, resp.StatusCode)
	var activeMsgs []message.MessageSummary
	json2.Unmarshal(rsp(resp), &activeMsgs)
	for _, m := range activeMsgs {
		assert.NotEqual(t, msgID, m.ID, "Non-spatial message should not appear in active=true")
	}

	// active=false: should include it with hasoutcome=true.
	resp, _ = getApp().Test(httptest.NewRequest("GET", "/api/user/"+fmt.Sprint(userID)+"/message?active=false&jwt="+token, nil))
	assert.Equal(t, 200, resp.StatusCode)
	var allMsgs []message.MessageSummary
	json2.Unmarshal(rsp(resp), &allMsgs)
	found := false
	for _, m := range allMsgs {
		if m.ID == msgID {
			found = true
			assert.True(t, m.Hasoutcome, "Non-spatial message should have hasoutcome=true in active=false response")
		}
	}
	assert.True(t, found, "Non-spatial message should appear in active=false response")
}

func TestRejectedMessageInActiveQuery(t *testing.T) {
	// Rejected messages should appear in the active query for own messages
	// so users can see them on My Posts and edit/resend them.
	prefix := uniquePrefix("rjctmsg")
	groupID := CreateTestGroup(t, prefix)
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)
	_, token := CreateTestSession(t, userID)

	db := database.DBConn

	// Create a message and set it to Rejected (no spatial index entry).
	msgID := CreateTestMessage(t, userID, groupID, "OFFER: Rejected Chair", 55.9533, -3.1883)
	db.Exec("UPDATE messages_groups SET collection = 'Rejected' WHERE msgid = ?", msgID)
	db.Exec("DELETE FROM messages_spatial WHERE msgid = ?", msgID)

	// Active query for own user should include the rejected message.
	resp, _ := getApp().Test(httptest.NewRequest("GET", "/api/user/"+fmt.Sprint(userID)+"/message?active=true&jwt="+token, nil))
	assert.Equal(t, 200, resp.StatusCode)

	var msgs []message.MessageSummary
	json2.Unmarshal(rsp(resp), &msgs)

	found := false
	for _, m := range msgs {
		if m.ID == msgID {
			found = true
			break
		}
	}
	assert.True(t, found, "Rejected message should appear in active query for own user")
}

// A rejected message may end up in the DB with locationid=0 (e.g. if the
// MailRouter never resolved a location before the message was rejected).
// The owner still needs to see both `item` and `location` on GET /message/:id
// so the frontend can render the "Edit & Resend" button (v-if="location && item").
// Regression: prior to the fix in message.go, item and location were both
// gated on `locationid > 0`, so a rejected message with locationid=0 came
// back with item=null AND location=null, hiding Edit & Resend entirely.
func TestRejectedMessageWithoutLocationidReturnsItemAndLocation(t *testing.T) {
	prefix := uniquePrefix("rjctnoloc")
	groupID := CreateTestGroup(t, prefix)
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)
	_, token := CreateTestSession(t, userID)

	db := database.DBConn

	// Create a message with a real locationid, then clear it to simulate the
	// failure mode where the fixture / MailRouter leaves locationid=0.
	// Lat/lng remain set (as they normally would be for a routed message).
	// Use FOREIGN_KEY_CHECKS=0 because messages.locationid has a FK to
	// locations.id; we're simulating the DB state directly.
	msgID := CreateTestMessage(t, userID, groupID, "OFFER: Rejected NoLoc Chair", 55.9533, -3.1883)
	// CreateTestMessage doesn't populate messages.lat/lng, only the spatial
	// index — set them explicitly so Go falls into the lat/lng-fallback path.
	db.Exec("SET FOREIGN_KEY_CHECKS = 0")
	db.Exec("UPDATE messages SET locationid = 0, lat = ?, lng = ? WHERE id = ?", 55.9533, -3.1883, msgID)
	db.Exec("SET FOREIGN_KEY_CHECKS = 1")
	db.Exec("UPDATE messages_groups SET collection = 'Rejected' WHERE msgid = ?", msgID)
	db.Exec("DELETE FROM messages_spatial WHERE msgid = ?", msgID)

	// Give the message an item (lives in messages_items, independent of location).
	itemID := CreateTestItem(t, prefix+" Chair")
	CreateTestMessageItem(t, msgID, itemID)

	// Owner fetches the message detail.
	resp, _ := getApp().Test(httptest.NewRequest("GET", "/api/message/"+fmt.Sprint(msgID)+"?jwt="+token, nil))
	assert.Equal(t, 200, resp.StatusCode)

	var msg message.Message
	json2.Unmarshal(rsp(resp), &msg)

	assert.Equal(t, msgID, msg.ID)
	assert.NotNil(t, msg.Item, "Owner must get item on rejected message without locationid (Edit & Resend requires it)")
	assert.NotNil(t, msg.Location, "Owner must get a location (from lat/lng fallback) on rejected message without locationid (Edit & Resend requires it)")
	// Repost flow needs msg.location.name — MyMessage.repost() calls
	// locationStore.typeahead(msg.location.name). If Name is empty the
	// compose store's postcode is never set and the /give/whereami
	// group dropdown fails to render.
	assert.NotEmpty(t, msg.Location.Name, "Location must carry a Name so the repost flow can set composeStore.postcode via typeahead")
}

func TestCount(t *testing.T) {
	// Create a full test user for count endpoint
	prefix := uniquePrefix("count")
	_, token := CreateFullTestUser(t, prefix)

	var count int

	resp, _ := getApp().Test(httptest.NewRequest("GET", "/api/message/count?browseView=mygroups&jwt="+token, nil))
	assert.Equal(t, 200, resp.StatusCode)
	json2.Unmarshal(rsp(resp), &count)
	// Count can be 0 for a new user

	resp, _ = getApp().Test(httptest.NewRequest("GET", "/api/message/count?browseView=nearby&jwt="+token, nil))
	assert.Equal(t, 200, resp.StatusCode)
	json2.Unmarshal(rsp(resp), &count)
	// Count can be 0 for a new user
}

func TestMessageUnseenStatus(t *testing.T) {
	// Test that messages are correctly marked as unseen/seen based on messages_likes View entries
	prefix := uniquePrefix("unseen")
	groupID := CreateTestGroup(t, prefix)

	// Create message owner
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)

	// Create a viewer who will mark the message as seen
	viewerID := CreateTestUser(t, prefix+"_viewer", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, viewerID, groupID, utils.ROLE_MEMBER)
	_, viewerToken := CreateTestSession(t, viewerID)

	// Create a message
	msgID := CreateTestMessage(t, ownerID, groupID, "Test Unseen Item", 55.9533, -3.1883)

	// Get owner's messages as viewer - should show unseen=true (no View record exists)
	resp, _ := getApp().Test(httptest.NewRequest("GET", "/api/user/"+fmt.Sprint(ownerID)+"/message?jwt="+viewerToken, nil))
	assert.Equal(t, 200, resp.StatusCode)

	type MessageWithUnseen struct {
		ID     uint64 `json:"id"`
		Unseen bool   `json:"unseen"`
	}

	var msgs []MessageWithUnseen
	json2.Unmarshal(rsp(resp), &msgs)

	// Find our message
	var foundMsg *MessageWithUnseen
	for i, m := range msgs {
		if m.ID == msgID {
			foundMsg = &msgs[i]
			break
		}
	}
	assert.NotNil(t, foundMsg, "Message should be found in user's messages")
	assert.True(t, foundMsg.Unseen, "Message should be unseen before viewing")

	// Mark the message as viewed by the viewer
	MarkMessageAsViewed(t, viewerID, msgID)

	// Get owner's messages again as viewer - should now show unseen=false
	resp, _ = getApp().Test(httptest.NewRequest("GET", "/api/user/"+fmt.Sprint(ownerID)+"/message?jwt="+viewerToken, nil))
	assert.Equal(t, 200, resp.StatusCode)

	json2.Unmarshal(rsp(resp), &msgs)

	// Find our message again
	foundMsg = nil
	for i, m := range msgs {
		if m.ID == msgID {
			foundMsg = &msgs[i]
			break
		}
	}
	assert.NotNil(t, foundMsg, "Message should still be found in user's messages")
	assert.False(t, foundMsg.Unseen, "Message should be seen after viewing")
}

// =============================================================================
// Additional auth & error tests for partial-coverage endpoints
// =============================================================================

func TestGroupMessages_WithAuth(t *testing.T) {
	// Test that authenticated user sees their own pending messages in group
	prefix := uniquePrefix("grpmsgauth")
	groupID := CreateTestGroup(t, prefix)
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)
	_, token := CreateTestSession(t, userID)

	// Create a message (will be approved in test setup)
	CreateTestMessage(t, userID, groupID, "Test Auth Group Msg", 55.9533, -3.1883)

	// With auth - should include own messages
	resp, _ := getApp().Test(httptest.NewRequest("GET", "/api/group/"+fmt.Sprint(groupID)+"/message?jwt="+token, nil))
	assert.Equal(t, 200, resp.StatusCode)

	var mids []uint64
	json2.Unmarshal(rsp(resp), &mids)
	assert.Greater(t, len(mids), 0)
}

func TestGroupMessages_InvalidGroupID(t *testing.T) {
	// Non-integer group ID should return empty array (handler parses 0)
	resp, _ := getApp().Test(httptest.NewRequest("GET", "/api/group/notanint/message", nil))
	assert.Equal(t, 200, resp.StatusCode)

	var mids []uint64
	json2.Unmarshal(rsp(resp), &mids)
	assert.Equal(t, 0, len(mids))
}

func TestBounds_MissingParams(t *testing.T) {
	// Missing all required bounds params - should return empty (defaults to 0,0,0,0)
	resp, _ := getApp().Test(httptest.NewRequest("GET", "/api/message/inbounds", nil))
	assert.Equal(t, 200, resp.StatusCode)

	var msgs []message.MessageSummary
	json2.Unmarshal(rsp(resp), &msgs)
	assert.Equal(t, 0, len(msgs))
}

func TestBounds_PartialParams(t *testing.T) {
	// Only some bounds params provided
	resp, _ := getApp().Test(httptest.NewRequest("GET", "/api/message/inbounds?swlat=55", nil))
	assert.Equal(t, 200, resp.StatusCode)
}

func TestMessagesByUser_NonExistentUser(t *testing.T) {
	// User ID that doesn't exist should return 200 with empty array
	resp, _ := getApp().Test(httptest.NewRequest("GET", "/api/user/999999999/message", nil))
	assert.Equal(t, 200, resp.StatusCode)
}

func TestMessageWithoutGroupNotAccessible(t *testing.T) {
	// Test that messages without an entry in messages_groups cannot be fetched via the public API
	// This prevents internal messages (like chat messages) from being exposed publicly
	prefix := uniquePrefix("nogroup")

	// Create a user
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)

	// Create a message WITHOUT a messages_groups entry
	msgID := CreateTestMessageWithoutGroup(t, userID, "Private Chat Message")

	// Try to fetch the message - should return 404 since it has no group association
	resp, _ := getApp().Test(httptest.NewRequest("GET", "/api/message/"+fmt.Sprint(msgID), nil))
	assert.Equal(t, 404, resp.StatusCode, "Message without messages_groups entry should not be accessible")
}

func TestMessageModOnlyFields(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("msg_modfields")

	// Create group, regular user, and mod user.
	groupID := CreateTestGroup(t, prefix)
	regularUserID := CreateTestUser(t, prefix+"_reg", utils.SYSTEMROLE_USER)
	modUserID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
	CreateTestMembership(t, regularUserID, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, modUserID, groupID, utils.ROLE_MODERATOR)
	_, regularToken := CreateTestSession(t, regularUserID)
	_, modToken := CreateTestSession(t, modUserID)

	// Create a message with source/fromip/fromcountry set.
	msgID := CreateTestMessage(t, regularUserID, groupID, "Test Mod Fields Item", 55.9533, -3.1883)
	db.Exec("UPDATE messages SET source = 'Platform', sourceheader = 'Freegle App', fromaddr = 'test@users.ilovefreegle.org', fromip = '1.2.3.4', fromcountry = 'GB' WHERE id = ?", msgID)

	// Fetch as mod — should see source/fromip/fromcountry.
	resp, err := getApp().Test(httptest.NewRequest("GET", fmt.Sprintf("/api/message/%d?jwt=%s", msgID, modToken), nil))
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var modMsg message.Message
	json2.Unmarshal(rsp(resp), &modMsg)
	assert.NotNil(t, modMsg.Source, "Mod should see source")
	assert.Equal(t, "Platform", *modMsg.Source)
	assert.NotNil(t, modMsg.Fromip, "Mod should see fromip")
	assert.Equal(t, "1.2.3.4", *modMsg.Fromip)
	assert.NotNil(t, modMsg.Fromcountry, "Mod should see fromcountry")

	// Fetch as regular user — should NOT see source/fromip/fromcountry.
	resp, err = getApp().Test(httptest.NewRequest("GET", fmt.Sprintf("/api/message/%d?jwt=%s", msgID, regularToken), nil))
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var regMsg message.Message
	json2.Unmarshal(rsp(resp), &regMsg)
	assert.Nil(t, regMsg.Source, "Regular user should NOT see source")
	assert.Nil(t, regMsg.Fromip, "Regular user should NOT see fromip")
	assert.Nil(t, regMsg.Fromcountry, "Regular user should NOT see fromcountry")
	assert.Nil(t, regMsg.Fromaddr, "Regular user should NOT see fromaddr")

	// Fetch without auth — should NOT see source/fromip/fromcountry.
	resp, err = getApp().Test(httptest.NewRequest("GET", fmt.Sprintf("/api/message/%d", msgID), nil))
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var anonMsg message.Message
	json2.Unmarshal(rsp(resp), &anonMsg)
	assert.Nil(t, anonMsg.Source, "Anonymous user should NOT see source")
	assert.Nil(t, anonMsg.Fromip, "Anonymous user should NOT see fromip")
	assert.Nil(t, anonMsg.Fromcountry, "Anonymous user should NOT see fromcountry")
}

// Why a post was held names the keyword that flagged it, which tells a spammer
// exactly what to avoid next time. It is moderator information (Discourse #9988).
func TestMessageContentCheckReasonsAreModOnly(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("msg_ccreasons")

	groupID := CreateTestGroup(t, prefix)
	regularUserID := CreateTestUser(t, prefix+"_reg", utils.SYSTEMROLE_USER)
	modUserID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
	CreateTestMembership(t, regularUserID, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, modUserID, groupID, utils.ROLE_MODERATOR)
	_, regularToken := CreateTestSession(t, regularUserID)
	_, modToken := CreateTestSession(t, modUserID)

	msgID := CreateTestMessage(t, regularUserID, groupID, "Test ContentCheck Reasons Item", 55.9533, -3.1883)
	db.Exec("UPDATE messages_groups SET contentcheck_checked_at = NOW(), contentcheck_reasons = ? WHERE msgid = ?",
		`[{"check":"ConcernKeyword","category":"substance_medicine","action":"flag","keyword":"mineral","detail":"Matched concern keyword 'mineral'"}]`,
		msgID)

	resp, err := getApp().Test(httptest.NewRequest("GET", fmt.Sprintf("/api/message/%d?jwt=%s", msgID, modToken), nil))
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var modMsg message.Message
	json2.Unmarshal(rsp(resp), &modMsg)
	assert.NotEmpty(t, modMsg.MessageGroups, "mod should get the groups block")
	foundReasons := false
	for _, mg := range modMsg.MessageGroups {
		if mg.ContentcheckReasons != nil {
			foundReasons = true
			assert.Contains(t, string(*mg.ContentcheckReasons), "mineral",
				"a mod needs the word that flagged the post")
		}
	}
	assert.True(t, foundReasons, "mod should see contentcheck_reasons")

	resp, err = getApp().Test(httptest.NewRequest("GET", fmt.Sprintf("/api/message/%d?jwt=%s", msgID, regularToken), nil))
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var regMsg message.Message
	json2.Unmarshal(rsp(resp), &regMsg)
	for _, mg := range regMsg.MessageGroups {
		assert.Nil(t, mg.ContentcheckReasons, "a member must NOT see why their post was held")
		assert.Nil(t, mg.ContentcheckCheckedAt, "nor when it was checked")
	}

	resp, err = getApp().Test(httptest.NewRequest("GET", fmt.Sprintf("/api/message/%d", msgID), nil))
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var anonMsg2 message.Message
	json2.Unmarshal(rsp(resp), &anonMsg2)
	for _, mg := range anonMsg2.MessageGroups {
		assert.Nil(t, mg.ContentcheckReasons, "logged out must NOT see why a post was held")
	}
}

// --- Mod action helpers ---

// createPendingMessage creates a message in Pending collection for mod tests.
func createPendingMessage(t *testing.T, userID uint64, groupID uint64, prefix string) uint64 {
	db := database.DBConn

	var locationID uint64
	db.Raw("SELECT id FROM locations LIMIT 1").Scan(&locationID)

	db.Exec("INSERT INTO messages (fromuser, subject, textbody, message, type, locationid, arrival, date) VALUES (?, ?, 'Test body', 'Test body', 'Offer', ?, NOW(), NOW())",
		userID, prefix+" pending offer", locationID)

	var msgID uint64
	db.Raw("SELECT id FROM messages WHERE fromuser = ? AND subject = ? ORDER BY id DESC LIMIT 1",
		userID, prefix+" pending offer").Scan(&msgID)

	if msgID == 0 {
		t.Fatalf("ERROR: Pending message was created but ID not found")
	}

	db.Exec("INSERT INTO messages_groups (msgid, groupid, arrival, collection, autoreposts, contentcheck_checked_at) VALUES (?, ?, NOW(), 'Pending', 0, NOW())",
		msgID, groupID)

	return msgID
}

// --- Test: Approve ---

func TestPostMessageApprove(t *testing.T) {
	prefix := uniquePrefix("msgmod_appr")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, posterID, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	msgID := createPendingMessage(t, posterID, groupID, prefix)

	body := map[string]interface{}{
		"id":     msgID,
		"action": "Approve",
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message?jwt=%s", modToken)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	assert.Equal(t, float64(0), result["ret"])

	// Verify collection changed to Approved.
	var collection string
	db.Raw("SELECT collection FROM messages_groups WHERE msgid = ? AND groupid = ?", msgID, groupID).Scan(&collection)
	assert.Equal(t, "Approved", collection)

	// Verify approvedby set.
	var approvedby uint64
	db.Raw("SELECT COALESCE(approvedby, 0) FROM messages_groups WHERE msgid = ? AND groupid = ?", msgID, groupID).Scan(&approvedby)
	assert.Equal(t, modID, approvedby)

	// Verify the hold on this group's copy is cleared (holds are per-group).
	var heldby *uint64
	db.Raw("SELECT heldby FROM messages_groups WHERE msgid = ? AND groupid = ?", msgID, groupID).Scan(&heldby)
	assert.Nil(t, heldby)

	// Verify background task queued.
	var taskCount int64
	db.Raw("SELECT COUNT(*) FROM background_tasks WHERE task_type = 'email_message_approved' AND data LIKE ?",
		fmt.Sprintf("%%\"msgid\": %d%%", msgID)).Scan(&taskCount)
	assert.Equal(t, int64(1), taskCount)

	// Log creation and push notifications are now handled by the batch processor
	// (not synchronously in the Go API), so no log or push_notify_group_mods assertions here.
}

// TestApproveAddsApprovedMessageToSpatial verifies that a Pending message with a
// location is not in messages_spatial, and that approving it adds it (so it then
// shows in the public browse) with the correct coordinates.
func TestApproveAddsApprovedMessageToSpatial(t *testing.T) {
	prefix := uniquePrefix("msgmod_appr_spatial")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, posterID, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	// A location with non-zero lat/lng for the spatial point.
	var locLat, locLng float64
	db.Raw("SELECT lat, lng FROM locations WHERE lat != 0 AND lng != 0 LIMIT 1").Row().Scan(&locLat, &locLng)
	if locLat == 0 && locLng == 0 {
		t.Fatal("No locations with non-zero lat/lng in test database")
	}

	// Pending message with a location.
	db.Exec("INSERT INTO messages (fromuser, subject, textbody, message, type, lat, lng, arrival, date) VALUES (?, ?, 'Body', 'Body', 'Offer', ?, ?, NOW(), NOW())",
		posterID, prefix+" spatial offer", locLat, locLng)
	var msgID uint64
	db.Raw("SELECT id FROM messages WHERE fromuser = ? AND subject = ? ORDER BY id DESC LIMIT 1", posterID, prefix+" spatial offer").Scan(&msgID)
	require.NotZero(t, msgID)
	db.Exec("INSERT INTO messages_groups (msgid, groupid, arrival, collection, contentcheck_checked_at) VALUES (?, ?, NOW(), 'Pending', NOW())", msgID, groupID)

	// Pending → must not be in the spatial index.
	var spatialCount int64
	db.Raw("SELECT COUNT(*) FROM messages_spatial WHERE msgid = ?", msgID).Scan(&spatialCount)
	assert.Equal(t, int64(0), spatialCount, "Pending message must not be in messages_spatial")

	// Approve as the moderator.
	body, _ := json.Marshal(map[string]interface{}{"id": msgID, "action": "Approve"})
	req := httptest.NewRequest("POST", fmt.Sprintf("/api/message?jwt=%s", modToken), bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// Approved → now in the spatial index with matching coordinates.
	db.Raw("SELECT COUNT(*) FROM messages_spatial WHERE msgid = ?", msgID).Scan(&spatialCount)
	assert.Equal(t, int64(1), spatialCount, "approved message should be in messages_spatial")

	var spatialLat, spatialLng float64
	db.Raw("SELECT ST_Y(point), ST_X(point) FROM messages_spatial WHERE msgid = ?", msgID).Row().Scan(&spatialLat, &spatialLng)
	assert.InDelta(t, locLat, spatialLat, 0.001, "spatial lat should match location")
	assert.InDelta(t, locLng, spatialLng, 0.001, "spatial lng should match location")

	// Clean up the spatial entry so it does not affect other tests.
	db.Exec("DELETE FROM messages_spatial WHERE msgid = ?", msgID)
}

func TestPostMessageApproveWithStdMsg(t *testing.T) {
	prefix := uniquePrefix("msgmod_appr_std")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	CreateTestMembership(t, posterID, groupID, utils.ROLE_MEMBER)
	_, modToken := CreateTestSession(t, modID)

	msgID := createPendingMessage(t, posterID, groupID, prefix)

	body := map[string]interface{}{
		"id":       msgID,
		"action":   "Approve",
		"groupid":  groupID,
		"subject":  "Welcome to Freegle!",
		"body":     "Thanks for your post.",
		"stdmsgid": 42,
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message?jwt=%s", modToken)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// Verify background task includes stdmsg fields and action.
	var taskData string
	db.Raw("SELECT data FROM background_tasks WHERE task_type = 'email_message_approved' AND data LIKE ? ORDER BY id DESC LIMIT 1",
		fmt.Sprintf("%%\"msgid\": %d%%", msgID)).Scan(&taskData)
	assert.Contains(t, taskData, "Welcome to Freegle!", "Task should include subject")
	assert.Contains(t, taskData, "Thanks for your post.", "Task should include body")
	assert.Contains(t, taskData, "42", "Task should include stdmsgid")
	assert.Contains(t, taskData, "\"action\": \"Approve\"", "Task should include action field for BCC lookup")

	// Log creation is now handled by the batch processor (not synchronously in the Go API).
}

func TestPostMessageRejectCreatesLog(t *testing.T) {
	prefix := uniquePrefix("msgmod_rej_log")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	CreateTestMembership(t, posterID, groupID, utils.ROLE_MEMBER)
	_, modToken := CreateTestSession(t, modID)

	msgID := createPendingMessage(t, posterID, groupID, prefix)

	body := map[string]interface{}{
		"id":      msgID,
		"action":  "Reject",
		"groupid": groupID,
		"subject": "Sorry",
		"body":    "Not suitable for this group.",
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message?jwt=%s", modToken)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// Verify task includes groupid and action.
	var taskData string
	db.Raw("SELECT data FROM background_tasks WHERE task_type = 'email_message_rejected' AND data LIKE ? ORDER BY id DESC LIMIT 1",
		fmt.Sprintf("%%\"msgid\": %d%%", msgID)).Scan(&taskData)
	assert.Contains(t, taskData, fmt.Sprintf("\"groupid\": %d", groupID), "Task should include groupid")
	assert.Contains(t, taskData, "\"action\": \"Reject\"", "Task should include action field for BCC lookup")

	// V1 behavior: reject with subject moves to Rejected collection (not deleted).
	var collection string
	db.Raw("SELECT collection FROM messages_groups WHERE msgid = ? AND groupid = ?", msgID, groupID).Scan(&collection)
	assert.Equal(t, "Rejected", collection, "Reject with stdmsg should move to Rejected collection")

	// Log creation is now handled by the batch processor (not synchronously in the Go API).
}

// A mod reply must write its "Replied" log synchronously, exactly once. Previously the log
// was written only by the batch, whose unconditional INSERT re-ran on task retry and
// duplicated the row in the mod history (Discourse 9672/6). The batch now skips it.
func TestPostMessageReplyCreatesLogSynchronously(t *testing.T) {
	prefix := uniquePrefix("msgmod_reply_log")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	CreateTestMembership(t, posterID, groupID, utils.ROLE_MEMBER)
	_, modToken := CreateTestSession(t, modID)

	msgID := createPendingMessage(t, posterID, groupID, prefix)

	body := map[string]interface{}{
		"id":      msgID,
		"action":  "Reply",
		"groupid": groupID,
		"subject": "Re: your post",
		"body":    "Thanks for posting!",
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message?jwt=%s", modToken)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// Exactly one Replied log, written synchronously by the Go handler.
	var logCount int
	db.Raw("SELECT COUNT(*) FROM logs WHERE type = 'Message' AND subtype = 'Replied' AND msgid = ? AND byuser = ?",
		msgID, modID).Scan(&logCount)
	assert.Equal(t, 1, logCount, "Reply should create exactly one Replied log synchronously")

	// The reply email is still queued via the background task.
	var taskCount int
	db.Raw("SELECT COUNT(*) FROM background_tasks WHERE task_type = 'email_message_reply' AND data LIKE ?",
		fmt.Sprintf("%%\"msgid\": %d%%", msgID)).Scan(&taskCount)
	assert.GreaterOrEqual(t, taskCount, 1, "Reply should still queue the email task")
}

// A reject that lands on a message which is no longer Pending (e.g. it was
// re-approved/promoted to live before the mod's click arrived) must NOT silently
// queue a rejection email/log nor claim success - otherwise the mod and the poster
// both get told it was rejected while the post stays live (Discourse 9815).
func TestPostMessageRejectNonPendingDoesNotEmailOrLog(t *testing.T) {
	prefix := uniquePrefix("msgmod_rej_nonpending")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	CreateTestMembership(t, posterID, groupID, utils.ROLE_MEMBER)
	_, modToken := CreateTestSession(t, modID)

	msgID := createPendingMessage(t, posterID, groupID, prefix)
	// The message is live (Approved) by the time the reject lands.
	db.Exec("UPDATE messages_groups SET collection = 'Approved' WHERE msgid = ? AND groupid = ?", msgID, groupID)

	body := map[string]interface{}{
		"id":      msgID,
		"action":  "Reject",
		"groupid": groupID,
		"subject": "Sorry",
		"body":    "Not suitable for this group.",
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message?jwt=%s", modToken)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// No rejection email/log task must be queued — nothing was actually rejected.
	var taskCount int64
	db.Raw("SELECT COUNT(*) FROM background_tasks WHERE task_type = 'email_message_rejected' AND data LIKE ?",
		fmt.Sprintf("%%\"msgid\": %d%%", msgID)).Scan(&taskCount)
	assert.Equal(t, int64(0), taskCount, "Must not queue a rejection email when the message was not Pending")

	// Collection must be unchanged (still live), not falsely Rejected.
	var collection string
	db.Raw("SELECT collection FROM messages_groups WHERE msgid = ? AND groupid = ?", msgID, groupID).Scan(&collection)
	assert.Equal(t, "Approved", collection, "A non-pending message must not be silently rejected")
}

// A plain Delete (a Reject with no standard message) on a copy that is no longer pending
// is refused in the same words as a Reject with one, instead of answering Success while
// touching nothing. ModTools showed the Pending buttons on an Approved copy whenever ANY
// other group's copy was still Pending, so moderators clicked Delete on a live post and
// were told it had worked (Discourse 10102).
func TestPostMessageRejectNoSubjectOnApprovedCopyIsRefused(t *testing.T) {
	prefix := uniquePrefix("msgmod_del_approved")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	otherGroup := CreateTestGroup(t, prefix+"_other")
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	CreateTestMembership(t, posterID, groupID, utils.ROLE_MEMBER)
	_, modToken := CreateTestSession(t, modID)

	msgID := createPendingMessage(t, posterID, groupID, prefix)
	db.Exec("UPDATE messages_groups SET collection = 'Approved' WHERE msgid = ? AND groupid = ?", msgID, groupID)
	// Still Pending on a group this moderator does not moderate - the situation that
	// made ModTools offer Delete on the Approved copy.
	db.Exec("INSERT INTO messages_groups (msgid, groupid, collection, arrival, msgtype, rippled_in) VALUES (?, ?, 'Pending', NOW(), 'Offer', 1)", msgID, otherGroup)

	body := map[string]interface{}{
		"id":      msgID,
		"action":  "Reject",
		"groupid": groupID,
	}
	bodyBytes, _ := json.Marshal(body)
	req := httptest.NewRequest("POST", fmt.Sprintf("/api/message?jwt=%s", modToken), bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	assert.Equal(t, float64(1), result["ret"], "a plain delete on a copy that is not pending is refused, not reported as done")
	assert.Contains(t, result["status"], "no longer pending")

	var collection string
	var deleted int
	db.Raw("SELECT collection FROM messages_groups WHERE msgid = ? AND groupid = ?", msgID, groupID).Scan(&collection)
	db.Raw("SELECT deleted FROM messages_groups WHERE msgid = ? AND groupid = ?", msgID, groupID).Scan(&deleted)
	assert.Equal(t, "Approved", collection, "the live copy is left alone")
	assert.Equal(t, 0, deleted, "the live copy is not soft-deleted")

	var msgDeleted *string
	db.Raw("SELECT deleted FROM messages WHERE id = ?", msgID).Scan(&msgDeleted)
	assert.Nil(t, msgDeleted, "the post itself is untouched")
}

func TestPostMessageRejectNoSubjectDeletes(t *testing.T) {
	prefix := uniquePrefix("msgmod_rej_del")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	CreateTestMembership(t, posterID, groupID, utils.ROLE_MEMBER)
	_, modToken := CreateTestSession(t, modID)

	msgID := createPendingMessage(t, posterID, groupID, prefix)

	body := map[string]interface{}{
		"id":      msgID,
		"action":  "Reject",
		"groupid": groupID,
		// No subject or body — plain delete.
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message?jwt=%s", modToken)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// V1 behavior: reject without subject deletes (sets deleted=1), not Rejected collection.
	var deleted int
	db.Raw("SELECT COALESCE(deleted, 0) FROM messages_groups WHERE msgid = ? AND groupid = ?", msgID, groupID).Scan(&deleted)
	assert.Equal(t, 1, deleted, "Reject without stdmsg should mark as deleted")
}

func TestPostMessageApproveMarksHam(t *testing.T) {
	prefix := uniquePrefix("msgmod_appr_ham")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	CreateTestMembership(t, posterID, groupID, utils.ROLE_MEMBER)
	_, modToken := CreateTestSession(t, modID)

	msgID := createPendingMessage(t, posterID, groupID, prefix)

	// Set spamtype on message to simulate it being flagged. Must be a value from
	// the production ENUM - 'Spam' is not one of them, and only worked while the
	// migrations declared this column as a varchar.
	db.Exec("UPDATE messages SET spamtype = 'SpamAssassin' WHERE id = ?", msgID)

	body := map[string]interface{}{
		"id":     msgID,
		"action": "Approve",
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message?jwt=%s", modToken)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// Verify message marked as Ham (matching V1 notSpam behavior).
	var spamham string
	db.Raw("SELECT spamham FROM messages_spamham WHERE msgid = ?", msgID).Scan(&spamham)
	assert.Equal(t, "Ham", spamham, "Approve should mark spam-flagged message as Ham")
}

func TestPostMessageApproveNoSpamham(t *testing.T) {
	prefix := uniquePrefix("msgmod_appr_nosh")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	CreateTestMembership(t, posterID, groupID, utils.ROLE_MEMBER)
	_, modToken := CreateTestSession(t, modID)

	msgID := createPendingMessage(t, posterID, groupID, prefix)
	// Don't set spamtype — message was not flagged as spam.

	body := map[string]interface{}{
		"id":     msgID,
		"action": "Approve",
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message?jwt=%s", modToken)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// No spamham entry should be created for non-spam messages.
	var count int64
	db.Raw("SELECT COUNT(*) FROM messages_spamham WHERE msgid = ?", msgID).Scan(&count)
	assert.Equal(t, int64(0), count, "Non-spam message should not create spamham entry")
}

func TestPostMessageApproveNotMod(t *testing.T) {
	prefix := uniquePrefix("msgmod_appr_nm")

	groupID := CreateTestGroup(t, prefix)
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	regularID := CreateTestUser(t, prefix+"_regular", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, posterID, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, regularID, groupID, utils.ROLE_MEMBER)
	_, regularToken := CreateTestSession(t, regularID)

	msgID := createPendingMessage(t, posterID, groupID, prefix)

	body := map[string]interface{}{
		"id":     msgID,
		"action": "Approve",
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message?jwt=%s", regularToken)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 403, resp.StatusCode)
}

// --- Test: Reject ---

func TestPostMessageReject(t *testing.T) {
	prefix := uniquePrefix("msgmod_rej")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, posterID, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	msgID := createPendingMessage(t, posterID, groupID, prefix)

	body := map[string]interface{}{
		"id":      msgID,
		"action":  "Reject",
		"subject": "Rejection reason",
		"body":    "Please fix your post",
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message?jwt=%s", modToken)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// Verify pending message_groups entry removed.
	var mgCount int64
	db.Raw("SELECT COUNT(*) FROM messages_groups WHERE msgid = ? AND collection = 'Pending'", msgID).Scan(&mgCount)
	assert.Equal(t, int64(0), mgCount)

	// Verify background task queued.
	var taskCount int64
	db.Raw("SELECT COUNT(*) FROM background_tasks WHERE task_type = 'email_message_rejected' AND data LIKE ?",
		fmt.Sprintf("%%\"msgid\": %d%%", msgID)).Scan(&taskCount)
	assert.Equal(t, int64(1), taskCount)

	// Push notifications are now queued by the batch processor, not synchronously by the Go API.
}

func TestPostMessageRejectAfterMemberDeletes(t *testing.T) {
	prefix := uniquePrefix("msgmod_rej_del")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, posterID, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	// Create a pending message
	msgID := createPendingMessage(t, posterID, groupID, prefix)

	// Simulate member deleting their own message (via DELETE /message/:id)
	// This sets messages.deleted = NOW() but does NOT change messages_groups
	db.Exec("UPDATE messages SET deleted = NOW() WHERE id = ?", msgID)

	// Now mod should still be able to reject the message, even though the poster deleted it
	body := map[string]interface{}{
		"id":      msgID,
		"action":  "Reject",
		"subject": "Rejection reason",
		"body":    "Please fix your post",
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message?jwt=%s", modToken)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err, "Request should not error")
	assert.Equal(t, 200, resp.StatusCode, "Mod should be able to reject message even after member deletes it (messages.deleted IS NOT NULL)")

	// Verify the message was moved to Rejected collection
	var collection string
	db.Raw("SELECT collection FROM messages_groups WHERE msgid = ? AND groupid = ?", msgID, groupID).Scan(&collection)
	assert.Equal(t, "Rejected", collection, "Message should be in Rejected collection after mod rejects")
}

func TestPostMessageRejectAfterMemberWithdrawsPending(t *testing.T) {
	prefix := uniquePrefix("msgmod_rej_wdraw")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, posterID, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, posterToken := CreateTestSession(t, posterID)
	_, modToken := CreateTestSession(t, modID)

	// Create a pending WANTED message
	var locationID uint64
	db.Raw("SELECT id FROM locations LIMIT 1").Scan(&locationID)
	db.Exec("INSERT INTO messages (fromuser, subject, textbody, message, type, locationid, arrival, date) VALUES (?, ?, 'Test body', 'Test body', 'Wanted', ?, NOW(), NOW())",
		posterID, prefix+" pending wanted", locationID)
	var msgID uint64
	db.Raw("SELECT id FROM messages WHERE fromuser = ? AND subject = ? ORDER BY id DESC LIMIT 1",
		posterID, prefix+" pending wanted").Scan(&msgID)
	if msgID == 0 {
		t.Fatal("Failed to create pending message")
	}
	db.Exec("INSERT INTO messages_groups (msgid, groupid, arrival, collection, autoreposts) VALUES (?, ?, NOW(), 'Pending', 0)",
		msgID, groupID)

	// Member withdraws their pending message via the API
	withdrawBody := map[string]interface{}{
		"id":      msgID,
		"action":  "Outcome",
		"outcome": "Withdrawn",
	}
	withdrawBytes, _ := json.Marshal(withdrawBody)
	withdrawURL := fmt.Sprintf("/api/message?jwt=%s", posterToken)
	wreq := httptest.NewRequest("POST", withdrawURL, bytes.NewBuffer(withdrawBytes))
	wreq.Header.Set("Content-Type", "application/json")
	wresp, err := getApp().Test(wreq)
	assert.NoError(t, err)
	assert.Equal(t, 200, wresp.StatusCode, "Member should be able to withdraw their pending message")

	// Verify the message was marked as deleted (soft delete), not hard deleted
	var msgDeleted *string
	db.Raw("SELECT deleted FROM messages WHERE id = ?", msgID).Scan(&msgDeleted)
	assert.NotNil(t, msgDeleted, "Message should be soft-deleted (deleted IS NOT NULL), not hard-deleted")

	// Mod should still be able to reject the message even though the member withdrew it.
	// Before fix: handleOutcome hard-deleted messages row, leaving orphaned messages_groups →
	// isModForMessage returned true (orphaned row) but getMessageModContext scan failed → 403.
	// After fix: soft delete → getMessageModContext scans successfully → 200.
	rejectBody := map[string]interface{}{
		"id":      msgID,
		"action":  "Reject",
		"subject": "Duplicate post",
		"body":    "Please do not post duplicates",
	}
	rejectBytes, _ := json.Marshal(rejectBody)
	rejectURL := fmt.Sprintf("/api/message?jwt=%s", modToken)
	rreq := httptest.NewRequest("POST", rejectURL, bytes.NewBuffer(rejectBytes))
	rreq.Header.Set("Content-Type", "application/json")
	rresp, err := getApp().Test(rreq)
	assert.NoError(t, err)
	assert.Equal(t, 200, rresp.StatusCode, "Mod should be able to reject message after member withdraws it (no 403)")
}

// --- Test: Delete (mod action) ---

func TestPostMessageDelete(t *testing.T) {
	prefix := uniquePrefix("msgmod_del")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, posterID, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	msgID := CreateTestMessage(t, posterID, groupID, prefix+" offer item", 52.5, -1.8)

	body := map[string]interface{}{
		"id":     msgID,
		"action": "Delete",
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message?jwt=%s", modToken)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// Verify messages_groups row was deleted.
	var mgCount int64
	db.Raw("SELECT COUNT(*) FROM messages_groups WHERE msgid = ?", msgID).Scan(&mgCount)
	assert.Equal(t, int64(0), mgCount)

	// Verify message marked as deleted.
	var deleted *string
	db.Raw("SELECT deleted FROM messages WHERE id = ?", msgID).Scan(&deleted)
	assert.NotNil(t, deleted)

	// Verify background task queued with action field (for log+push+BCC in batch processor).
	var taskCount int64
	db.Raw("SELECT COUNT(*) FROM background_tasks WHERE task_type = 'email_message_rejected' AND data LIKE ?",
		fmt.Sprintf("%%\"msgid\": %d%%", msgID)).Scan(&taskCount)
	assert.Equal(t, int64(1), taskCount, "Delete should queue background task for logging and push")
	var taskData string
	db.Raw("SELECT data FROM background_tasks WHERE task_type = 'email_message_rejected' AND data LIKE ? ORDER BY id DESC LIMIT 1",
		fmt.Sprintf("%%\"msgid\": %d%%", msgID)).Scan(&taskData)
	assert.Contains(t, taskData, "\"action\": \"Delete Approved Message\"", "Delete should include action field for BCC lookup")
}

// TestPostMessageDeleteNoDuplicateLog asserts that POST /message?action=Delete does NOT
// synchronously write a Message/Deleted row to the logs table.  The batch processor
// (ProcessBackgroundTasksCommand) is the sole writer: it inserts the row when it picks up
// the email_message_rejected background task.  Adding a second synchronous write in the Go
// handler creates an identical duplicate in production (one from Go, one from PHP).
//
// handleDeleteMessage was temporarily broken to add a logAndNotifyMods() call (bug: duplicate
// logs).  The fix removed that call; this test guards against regression by asserting count==0.
func TestPostMessageDeleteNoDuplicateLog(t *testing.T) {
	prefix := uniquePrefix("msgmod_del_duplog")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, posterID, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	msgID := CreateTestMessage(t, posterID, groupID, prefix+" offer item", 52.5, -1.8)

	body := map[string]interface{}{
		"id":     msgID,
		"action": "Delete",
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message?jwt=%s", modToken)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// The Go handler must NOT write a Message/Deleted log entry directly.
	// The batch processor writes it when processing the email_message_rejected task.
	// A sync write here produces a duplicate in production (Go + PHP = 2 identical rows).
	var logCount int64
	db.Raw("SELECT COUNT(*) FROM logs WHERE type = ? AND subtype = ? AND msgid = ?",
		log.LOG_TYPE_MESSAGE, log.LOG_SUBTYPE_DELETED, msgID).Scan(&logCount)
	assert.Equal(t, int64(0), logCount,
		"handleDeleteMessage must not sync-write a logs row: count expected 0, batch processor is the sole writer")
}

// --- Test: Spam ---

func TestPostMessageSpam(t *testing.T) {
	prefix := uniquePrefix("msgmod_spam")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, posterID, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	msgID := createPendingMessage(t, posterID, groupID, prefix)

	body := map[string]interface{}{
		"id":     msgID,
		"action": "Spam",
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message?jwt=%s", modToken)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// Verify recorded as spam in messages_spamham.
	var spamham string
	db.Raw("SELECT spamham FROM messages_spamham WHERE msgid = ?", msgID).Scan(&spamham)
	assert.Equal(t, "Spam", spamham)

	// Verify message marked as deleted (spam calls delete in PHP).
	var deleted *string
	db.Raw("SELECT deleted FROM messages WHERE id = ?", msgID).Scan(&deleted)
	assert.NotNil(t, deleted)
}

// --- Test: Hold ---

func TestPostMessageHold(t *testing.T) {
	prefix := uniquePrefix("msgmod_hold")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, posterID, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	msgID := createPendingMessage(t, posterID, groupID, prefix)

	body := map[string]interface{}{
		"id":     msgID,
		"action": "Hold",
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message?jwt=%s", modToken)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// Verify this group's copy is held by the mod (holds are per-group).
	var heldby uint64
	db.Raw("SELECT COALESCE(heldby, 0) FROM messages_groups WHERE msgid = ? AND groupid = ?", msgID, groupID).Scan(&heldby)
	assert.Equal(t, modID, heldby)

	// Verify push_notify_group_mods background task was queued.
	var pushTaskCount int64
	db.Raw("SELECT COUNT(*) FROM background_tasks WHERE task_type = ? AND processed_at IS NULL AND data LIKE ?",
		queue.TaskPushNotifyGroupMods, fmt.Sprintf("%%group_id%%%d%%", groupID)).Scan(&pushTaskCount)
	assert.Equal(t, int64(1), pushTaskCount, "Hold should queue push_notify_group_mods task")
}

// --- Test: Release ---

func TestPostMessageRelease(t *testing.T) {
	prefix := uniquePrefix("msgmod_rel")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, posterID, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	msgID := createPendingMessage(t, posterID, groupID, prefix)

	// First hold the message.

	body := map[string]interface{}{
		"id":     msgID,
		"action": "Release",
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message?jwt=%s", modToken)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// Verify the hold on this group's copy is cleared (holds are per-group).
	var heldby *uint64
	db.Raw("SELECT heldby FROM messages_groups WHERE msgid = ? AND groupid = ?", msgID, groupID).Scan(&heldby)
	assert.Nil(t, heldby)

	// Verify push_notify_group_mods background task was queued.
	var pushTaskCount int64
	db.Raw("SELECT COUNT(*) FROM background_tasks WHERE task_type = ? AND processed_at IS NULL AND data LIKE ?",
		queue.TaskPushNotifyGroupMods, fmt.Sprintf("%%group_id%%%d%%", groupID)).Scan(&pushTaskCount)
	assert.Equal(t, int64(1), pushTaskCount, "Release should queue push_notify_group_mods task")
}

// --- Test: ApproveEdits ---

func TestPostMessageApproveEdits(t *testing.T) {
	prefix := uniquePrefix("msgmod_aped")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, posterID, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	msgID := CreateTestMessage(t, posterID, groupID, prefix+" offer item", 52.5, -1.8)

	// Mark as edited.
	db.Exec("UPDATE messages SET editedby = ? WHERE id = ?", posterID, msgID)

	// Create a pending edit.
	newSubject := prefix + " updated subject"
	newText := "Updated body text"
	db.Exec("INSERT INTO messages_edits (msgid, byuser, oldsubject, newsubject, oldtext, newtext, reviewrequired) VALUES (?, ?, ?, ?, 'Old text', ?, 1)",
		msgID, posterID, prefix+" offer item", newSubject, newText)

	body := map[string]interface{}{
		"id":     msgID,
		"action": "ApproveEdits",
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message?jwt=%s", modToken)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// Verify editedby cleared.
	var editedby *uint64
	db.Raw("SELECT editedby FROM messages WHERE id = ?", msgID).Scan(&editedby)
	assert.Nil(t, editedby)

	// Verify subject and textbody updated.
	var subject, textbody string
	db.Raw("SELECT subject, COALESCE(textbody, '') FROM messages WHERE id = ?", msgID).Row().Scan(&subject, &textbody)
	assert.Equal(t, newSubject, subject)
	assert.Equal(t, newText, textbody)

	// Verify edit marked as approved with reviewrequired = 0.
	var approvedCount int64
	db.Raw("SELECT COUNT(*) FROM messages_edits WHERE msgid = ? AND approvedat IS NOT NULL AND reviewrequired = 0", msgID).Scan(&approvedCount)
	assert.Equal(t, int64(1), approvedCount)

	// Verify it no longer appears in the V1-style count query (which only checks reviewrequired).
	var pendingEditCount int64
	db.Raw("SELECT COUNT(*) FROM messages_edits WHERE msgid = ? AND reviewrequired = 1", msgID).Scan(&pendingEditCount)
	assert.Equal(t, int64(0), pendingEditCount, "Approved edit should not appear in V1 count query")
}

// --- Test: RevertEdits ---

func TestPostMessageRevertEdits(t *testing.T) {
	prefix := uniquePrefix("msgmod_rved")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, posterID, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	msgID := CreateTestMessage(t, posterID, groupID, prefix+" offer item", 52.5, -1.8)

	// Simulate the real edit flow: PATCH immediately updates messages with the new text,
	// then records old/new in messages_edits for mod review.
	db.Exec("UPDATE messages SET subject = ?, textbody = ?, editedby = ? WHERE id = ?",
		prefix+" changed subject", "New text", posterID, msgID)
	db.Exec("INSERT INTO messages_edits (msgid, byuser, oldsubject, newsubject, oldtext, newtext, reviewrequired) VALUES (?, ?, ?, ?, 'Old text', 'New text', 1)",
		msgID, posterID, prefix+" offer item", prefix+" changed subject")

	body := map[string]interface{}{
		"id":     msgID,
		"action": "RevertEdits",
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message?jwt=%s", modToken)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// Verify editedby cleared.
	var editedby *uint64
	db.Raw("SELECT editedby FROM messages WHERE id = ?", msgID).Scan(&editedby)
	assert.Nil(t, editedby)

	// Verify subject restored to original (not the edited value).
	var subject string
	db.Raw("SELECT subject FROM messages WHERE id = ?", msgID).Scan(&subject)
	assert.Equal(t, prefix+" offer item", subject)

	// Verify textbody restored to original.
	var textbody string
	db.Raw("SELECT COALESCE(textbody, '') FROM messages WHERE id = ?", msgID).Scan(&textbody)
	assert.Equal(t, "Old text", textbody)

	// Verify edit marked as reverted with reviewrequired = 0.
	var revertedCount int64
	db.Raw("SELECT COUNT(*) FROM messages_edits WHERE msgid = ? AND revertedat IS NOT NULL AND reviewrequired = 0", msgID).Scan(&revertedCount)
	assert.Equal(t, int64(1), revertedCount)

	// Verify it no longer appears in the V1-style count query.
	var pendingEditCount int64
	db.Raw("SELECT COUNT(*) FROM messages_edits WHERE msgid = ? AND reviewrequired = 1", msgID).Scan(&pendingEditCount)
	assert.Equal(t, int64(0), pendingEditCount, "Reverted edit should not appear in V1 count query")
}

// --- Test: PartnerConsent ---

func TestPostMessagePartnerConsent(t *testing.T) {
	prefix := uniquePrefix("msgmod_pc")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, posterID, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	msgID := CreateTestMessage(t, posterID, groupID, prefix+" offer item", 52.5, -1.8)

	// Create a test partner.
	partnerName := prefix + "_partner"
	db.Exec("INSERT INTO partners_keys (partner, `key`) VALUES (?, ?)", partnerName, prefix+"_key")
	defer db.Exec("DELETE FROM partners_keys WHERE partner = ?", partnerName)

	body := map[string]interface{}{
		"id":      msgID,
		"action":  "PartnerConsent",
		"partner": partnerName,
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message?jwt=%s", modToken)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// Verify partners_messages record created.
	var pmCount int64
	db.Raw("SELECT COUNT(*) FROM partners_messages WHERE msgid = ?", msgID).Scan(&pmCount)
	assert.Equal(t, int64(1), pmCount)
	defer db.Exec("DELETE FROM partners_messages WHERE msgid = ?", msgID)
}

// --- Test: Reply ---

func TestPostMessageReply(t *testing.T) {
	prefix := uniquePrefix("msgmod_repl")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, posterID, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	msgID := createPendingMessage(t, posterID, groupID, prefix)

	body := map[string]interface{}{
		"id":      msgID,
		"action":  "Reply",
		"subject": "Quick note",
		"body":    "Please update your listing",
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message?jwt=%s", modToken)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// Verify background task queued with action field.
	var taskCount int64
	db.Raw("SELECT COUNT(*) FROM background_tasks WHERE task_type = 'email_message_reply' AND data LIKE ?",
		fmt.Sprintf("%%\"msgid\": %d%%", msgID)).Scan(&taskCount)
	assert.Equal(t, int64(1), taskCount)
	var taskData string
	db.Raw("SELECT data FROM background_tasks WHERE task_type = 'email_message_reply' AND data LIKE ? ORDER BY id DESC LIMIT 1",
		fmt.Sprintf("%%\"msgid\": %d%%", msgID)).Scan(&taskData)
	assert.Contains(t, taskData, "\"action\": \"Leave Approved Message\"", "Reply should include action field for BCC lookup")
}

// --- Test: JoinAndPost ---

func TestPostMessageJoinAndPost(t *testing.T) {
	prefix := uniquePrefix("msgmod_jap")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)

	// User is NOT a member yet.

	// Step 1: Create a draft message and store it in messages_drafts.
	// JoinAndPost submits an existing draft (matching the client PUT→POST flow).
	db.Exec("INSERT INTO messages (fromuser, type, subject, textbody, message, arrival, date, source) VALUES (?, 'Offer', 'Offer: Test chair', 'A nice chair for free', 'A nice chair for free', NOW(), NOW(), 'Platform')",
		userID)
	var msgID uint64
	db.Raw("SELECT id FROM messages WHERE fromuser = ? ORDER BY id DESC LIMIT 1", userID).Scan(&msgID)
	require.NotZero(t, msgID, "Failed to create test message")
	db.Exec("INSERT INTO messages_drafts (msgid, groupid, userid) VALUES (?, ?, ?)", msgID, groupID, userID)

	// Step 2: Call JoinAndPost to submit the draft.
	body := map[string]interface{}{
		"id":     msgID,
		"action": "JoinAndPost",
	}

	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message?jwt=%s", token)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	assert.Equal(t, float64(0), result["ret"])
	assert.NotNil(t, result["id"])
	assert.Equal(t, float64(msgID), result["id"])

	// Verify user joined the group.
	var memberCount int64
	db.Raw("SELECT COUNT(*) FROM memberships WHERE userid = ? AND groupid = ?", userID, groupID).Scan(&memberCount)
	assert.Equal(t, int64(1), memberCount)

	// Verify message added to group as Pending.
	var mgCount int64
	db.Raw("SELECT COUNT(*) FROM messages_groups WHERE msgid = ? AND groupid = ? AND collection = 'Pending'", msgID, groupID).Scan(&mgCount)
	assert.Equal(t, int64(1), mgCount)

	// Verify draft was cleaned up.
	var draftCount int64
	db.Raw("SELECT COUNT(*) FROM messages_drafts WHERE msgid = ?", msgID).Scan(&draftCount)
	assert.Equal(t, int64(0), draftCount)

	// Verify membership join was logged.
	var logCount int64
	db.Raw("SELECT COUNT(*) FROM logs WHERE type = 'Group' AND subtype = 'Joined' AND user = ? AND groupid = ?", userID, groupID).Scan(&logCount)
	assert.Equal(t, int64(1), logCount, "JoinAndPost should create a Joined log entry")
}

// A web/app Offer created without a locationid must still get a discoverable
// location: the create path falls back to the user's last known location and
// denormalises lat/lng onto the message. Otherwise the post has NULL lat/lng and
// is invisible in browse/search (which read messages.lat/lng directly) — the
// Discourse 9865 "why is this outside the UK?" bug, where NULL lat/lng blurred to
// Null Island (0.004, 0). Live: 4+ Platform Offers reached this state.
func TestPutMessageBackfillsLocationFromUserWhenNoLocationid(t *testing.T) {
	prefix := uniquePrefix("msg_noloc_backfill")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)

	// Give the user a last known location (a real postcode with lat/lng).
	var locID uint64
	var locLat, locLng float64
	db.Raw("SELECT id, lat, lng FROM locations WHERE lat IS NOT NULL AND lng IS NOT NULL AND lat <> 0 LIMIT 1").
		Row().Scan(&locID, &locLat, &locLng)
	require.NotZero(t, locID, "test DB needs a location with lat/lng")
	db.Exec("UPDATE users SET lastlocation = ? WHERE id = ?", locID, userID)

	// Create a draft WITHOUT a locationid — the client omitted it (the 9865 bug).
	body := map[string]interface{}{
		"messagetype": "Offer",
		"item":        "Located Chair",
		"collection":  "Draft",
		"groupid":     groupID,
	}
	bb, _ := json.Marshal(body)
	req := httptest.NewRequest("PUT", "/api/message?jwt="+token, bytes.NewBuffer(bb))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, 10000)
	require.NoError(t, err)
	require.Equal(t, 200, resp.StatusCode)
	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	msgID := uint64(result["id"].(float64))
	require.NotZero(t, msgID)

	// The post must be discoverable: lat/lng backfilled from the user's lastlocation.
	var gotLat, gotLng *float64
	db.Raw("SELECT lat, lng FROM messages WHERE id = ?", msgID).Row().Scan(&gotLat, &gotLng)
	require.NotNil(t, gotLat, "message lat must be backfilled from user location, not left NULL (9865)")
	require.NotNil(t, gotLng, "message lng must be backfilled from user location, not left NULL (9865)")
	assert.InDelta(t, locLat, *gotLat, 0.0001)
	assert.InDelta(t, locLng, *gotLng, 0.0001)
}

// A location-only edit (client sends locationid but no lat/lng) must denormalise
// lat/lng from the chosen location, not leave them stale/NULL. Otherwise the post
// becomes undiscoverable - browse/search read messages.lat/lng directly. This is
// the live msg 119554658 shape: a valid locationid, but NULL lat/lng (Discourse 9865).
func TestPatchMessageLocationOnlyEditDenormalisesLatLng(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("patch_locdenorm")
	groupID := CreateTestGroup(t, prefix)
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)
	token := getToken(t, ownerID)

	msgID := CreateTestMessage(t, ownerID, groupID, prefix+" chair", 55.95, -3.18)

	// A real location (postcode) with its own lat/lng.
	var locID uint64
	var locLat, locLng float64
	db.Raw("SELECT id, lat, lng FROM locations WHERE lat IS NOT NULL AND lng IS NOT NULL AND lat <> 0 LIMIT 1").
		Row().Scan(&locID, &locLat, &locLng)
	require.NotZero(t, locID, "test DB needs a location with lat/lng")

	// Edit ONLY the location - send locationid, deliberately no lat/lng.
	body := map[string]interface{}{"id": msgID, "locationid": locID}
	bb, _ := json.Marshal(body)
	req := httptest.NewRequest("PATCH", "/api/message?jwt="+token, bytes.NewBuffer(bb))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, 10000)
	require.NoError(t, err)
	require.Equal(t, 200, resp.StatusCode)

	// lat/lng must now match the chosen location, derived server-side.
	var gotLat, gotLng *float64
	var gotLoc *uint64
	db.Raw("SELECT lat, lng, locationid FROM messages WHERE id = ?", msgID).Row().Scan(&gotLat, &gotLng, &gotLoc)
	require.NotNil(t, gotLoc)
	assert.Equal(t, locID, *gotLoc)
	require.NotNil(t, gotLat, "location-only edit must derive lat from the location, not leave it NULL (9865)")
	require.NotNil(t, gotLng, "location-only edit must derive lng from the location, not leave it NULL (9865)")
	assert.InDelta(t, locLat, *gotLat, 0.0001)
	assert.InDelta(t, locLng, *gotLng, 0.0001)
}

func TestJoinAndPostSavesDeadline(t *testing.T) {
	prefix := uniquePrefix("msgmod_jap_dl")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)

	// Create a draft message.
	db.Exec("INSERT INTO messages (fromuser, type, subject, textbody, message, arrival, date, source) VALUES (?, 'Offer', 'Offer: Deadline test', 'Item with deadline', 'Item with deadline', NOW(), NOW(), 'Platform')",
		userID)
	var msgID uint64
	db.Raw("SELECT id FROM messages WHERE fromuser = ? ORDER BY id DESC LIMIT 1", userID).Scan(&msgID)
	require.NotZero(t, msgID)
	db.Exec("INSERT INTO messages_drafts (msgid, groupid, userid) VALUES (?, ?, ?)", msgID, groupID, userID)

	// JoinAndPost with deadline.
	body := map[string]interface{}{
		"id":       msgID,
		"action":   "JoinAndPost",
		"deadline": "2026-07-15",
	}
	bodyBytes, _ := json.Marshal(body)
	req := httptest.NewRequest("POST", fmt.Sprintf("/api/message?jwt=%s", token), bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// Verify deadline was saved.
	var deadline *string
	db.Raw("SELECT DATE_FORMAT(deadline, '%Y-%m-%d') FROM messages WHERE id = ?", msgID).Scan(&deadline)
	assert.NotNil(t, deadline, "Deadline should be saved during JoinAndPost")
	assert.Equal(t, "2026-07-15", *deadline)
}

// Bundled apps (pre-fix webview bundles) send the deadline as a full ISO
// datetime. messages.deadline is a DATE column: under STRICT_TRANS_TABLES the
// datetime literal is rejected outright and, with the Exec error unchecked,
// the deadline was silently lost (Discourse #9481). The handler must
// normalise to the date part so both client generations save correctly.
func TestJoinAndPostSavesDeadlineISODatetime(t *testing.T) {
	prefix := uniquePrefix("msgmod_jap_dliso")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)

	// Create a draft message.
	db.Exec("INSERT INTO messages (fromuser, type, subject, textbody, message, arrival, date, source) VALUES (?, 'Offer', 'Offer: Deadline ISO test', 'Item with deadline', 'Item with deadline', NOW(), NOW(), 'Platform')",
		userID)
	var msgID uint64
	db.Raw("SELECT id FROM messages WHERE fromuser = ? ORDER BY id DESC LIMIT 1", userID).Scan(&msgID)
	require.NotZero(t, msgID)
	db.Exec("INSERT INTO messages_drafts (msgid, groupid, userid) VALUES (?, ?, ?)", msgID, groupID, userID)

	// JoinAndPost with an ISO datetime deadline, as bundled apps send it.
	body := map[string]interface{}{
		"id":       msgID,
		"action":   "JoinAndPost",
		"deadline": "2026-07-15T00:00:00.000Z",
	}
	bodyBytes, _ := json.Marshal(body)
	req := httptest.NewRequest("POST", fmt.Sprintf("/api/message?jwt=%s", token), bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var deadline *string
	db.Raw("SELECT DATE_FORMAT(deadline, '%Y-%m-%d') FROM messages WHERE id = ?", msgID).Scan(&deadline)
	require.NotNil(t, deadline, "ISO datetime deadline must not be silently lost")
	assert.Equal(t, "2026-07-15", *deadline)
}

// TestJoinAndPostNewUserPassword verifies that when a new user (no password)
// posts via JoinAndPost, the generated password can be used to log in.
func TestJoinAndPostNewUserPassword(t *testing.T) {
	prefix := uniquePrefix("msgmod_jap_pw")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)

	// Create a user WITHOUT a password (simulates findOrCreateUserForDraft creating a bare user).
	email := prefix + "_new@test.com"
	userID := CreateTestUserWithEmail(t, prefix+"_new", email)
	_, token := CreateTestSession(t, userID)

	// Ensure user has NO Native login (no password).
	db.Exec("DELETE FROM users_logins WHERE userid = ? AND type = 'Native'", userID)

	// Create a draft message.
	db.Exec("INSERT INTO messages (fromuser, type, subject, textbody, message, arrival, date, source) VALUES (?, 'Offer', 'Offer: Test table', 'A free table', 'A free table', NOW(), NOW(), 'Platform')", userID)
	var msgID uint64
	db.Raw("SELECT id FROM messages WHERE fromuser = ? ORDER BY id DESC LIMIT 1", userID).Scan(&msgID)
	require.NotZero(t, msgID)
	db.Exec("INSERT INTO messages_drafts (msgid, groupid, userid) VALUES (?, ?, ?)", msgID, groupID, userID)

	// Call JoinAndPost.
	body := map[string]interface{}{
		"id":     msgID,
		"action": "JoinAndPost",
	}
	bodyBytes, _ := json.Marshal(body)
	req := httptest.NewRequest("POST", fmt.Sprintf("/api/message?jwt=%s", token), bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	require.NoError(t, err)
	require.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	assert.Equal(t, true, result["newuser"])
	assert.NotEmpty(t, result["newpassword"])

	newPassword := result["newpassword"].(string)

	// Verify the generated password works for login via POST /session.
	loginBody := map[string]interface{}{
		"email":    email,
		"password": newPassword,
	}
	loginBytes, _ := json.Marshal(loginBody)
	loginReq := httptest.NewRequest("POST", "/api/session", bytes.NewBuffer(loginBytes))
	loginReq.Header.Set("Content-Type", "application/json")
	loginResp, err := getApp().Test(loginReq)
	require.NoError(t, err)
	assert.Equal(t, 200, loginResp.StatusCode, "Login with generated password should succeed")

	var loginResult map[string]interface{}
	json.NewDecoder(loginResp.Body).Decode(&loginResult)
	assert.NotEmpty(t, loginResult["jwt"], "Login should return a JWT")
	assert.NotNil(t, loginResult["persistent"], "Login should return persistent token")
}

// TestJoinAndPostModeratedUserGoesToPending verifies that when a user has
// ourPostingStatus='MODERATED', their message goes to Pending instead of Approved.
func TestJoinAndPostModeratedUserGoesToPending(t *testing.T) {
	prefix := uniquePrefix("msgmod_jap_mod")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)

	// Pre-create membership with MODERATED posting status.
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)
	db.Exec("UPDATE memberships SET ourPostingStatus = 'MODERATED' WHERE userid = ? AND groupid = ?", userID, groupID)

	// Create a draft message.
	db.Exec("INSERT INTO messages (fromuser, type, subject, textbody, message, arrival, date, source) VALUES (?, 'Offer', 'Offer: Moderated chair', 'A chair', 'A chair', NOW(), NOW(), 'Platform')", userID)
	var msgID uint64
	db.Raw("SELECT id FROM messages WHERE fromuser = ? ORDER BY id DESC LIMIT 1", userID).Scan(&msgID)
	require.NotZero(t, msgID)
	db.Exec("INSERT INTO messages_drafts (msgid, groupid, userid) VALUES (?, ?, ?)", msgID, groupID, userID)

	body := map[string]interface{}{
		"id":     msgID,
		"action": "JoinAndPost",
	}
	bodyBytes, _ := json.Marshal(body)
	req := httptest.NewRequest("POST", fmt.Sprintf("/api/message?jwt=%s", token), bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	require.NoError(t, err)
	require.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	assert.Equal(t, float64(0), result["ret"])

	// Message should be in Pending, not Approved.
	var collection string
	db.Raw("SELECT collection FROM messages_groups WHERE msgid = ? AND groupid = ?", msgID, groupID).Scan(&collection)
	assert.Equal(t, "Pending", collection, "MODERATED user's message should go to Pending")
}

// TestJoinAndPostBannedUserReturns403 verifies that a banned user cannot post.
// V1 parity: a ban deletes the memberships row and inserts into users_banned —
// there is no memberships.collection='Banned' row. The check must consult users_banned.
func TestJoinAndPostBannedUserReturns403(t *testing.T) {
	prefix := uniquePrefix("msgmod_jap_ban")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)

	// Real ban state: no memberships row, row in users_banned.
	db.Exec("INSERT INTO users_banned (userid, groupid, byuser) VALUES (?, ?, ?)", userID, groupID, userID)

	// Create a draft message.
	db.Exec("INSERT INTO messages (fromuser, type, subject, textbody, message, arrival, date, source) VALUES (?, 'Offer', 'Offer: Banned chair', 'A chair', 'A chair', NOW(), NOW(), 'Platform')", userID)
	var msgID uint64
	db.Raw("SELECT id FROM messages WHERE fromuser = ? ORDER BY id DESC LIMIT 1", userID).Scan(&msgID)
	require.NotZero(t, msgID)
	db.Exec("INSERT INTO messages_drafts (msgid, groupid, userid) VALUES (?, ?, ?)", msgID, groupID, userID)

	body := map[string]interface{}{
		"id":     msgID,
		"action": "JoinAndPost",
	}
	bodyBytes, _ := json.Marshal(body)
	req := httptest.NewRequest("POST", fmt.Sprintf("/api/message?jwt=%s", token), bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	require.NoError(t, err)
	assert.Equal(t, 403, resp.StatusCode, "Banned user should get 403")

	// The bypass also re-created the membership and the message_groups row —
	// guard against regression by asserting neither was created.
	var membershipCount int64
	db.Raw("SELECT COUNT(*) FROM memberships WHERE userid = ? AND groupid = ?", userID, groupID).Scan(&membershipCount)
	assert.Equal(t, int64(0), membershipCount, "Banned user must not get a memberships row from JoinAndPost")

	var msgGroupCount int64
	db.Raw("SELECT COUNT(*) FROM messages_groups WHERE msgid = ? AND groupid = ?", msgID, groupID).Scan(&msgGroupCount)
	assert.Equal(t, int64(0), msgGroupCount, "Banned user's message must not be routed to the group")
}

// TestJoinAndPostProhibitedUserReturns403 verifies that a PROHIBITED user cannot post.
func TestJoinAndPostProhibitedUserReturns403(t *testing.T) {
	prefix := uniquePrefix("msgmod_jap_proh")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)

	// Create membership with PROHIBITED posting status.
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)
	db.Exec("UPDATE memberships SET ourPostingStatus = 'PROHIBITED' WHERE userid = ? AND groupid = ?", userID, groupID)

	// Create a draft message.
	db.Exec("INSERT INTO messages (fromuser, type, subject, textbody, message, arrival, date, source) VALUES (?, 'Offer', 'Offer: Prohibited chair', 'A chair', 'A chair', NOW(), NOW(), 'Platform')", userID)
	var msgID uint64
	db.Raw("SELECT id FROM messages WHERE fromuser = ? ORDER BY id DESC LIMIT 1", userID).Scan(&msgID)
	require.NotZero(t, msgID)
	db.Exec("INSERT INTO messages_drafts (msgid, groupid, userid) VALUES (?, ?, ?)", msgID, groupID, userID)

	body := map[string]interface{}{
		"id":     msgID,
		"action": "JoinAndPost",
	}
	bodyBytes, _ := json.Marshal(body)
	req := httptest.NewRequest("POST", fmt.Sprintf("/api/message?jwt=%s", token), bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	require.NoError(t, err)
	assert.Equal(t, 403, resp.StatusCode, "PROHIBITED user should get 403")
}

// TestJoinAndPostGroupDefaultModerated verifies that when a group has
// defaultpostingstatus=MODERATED and user has no explicit posting status,
// the message goes to Pending.
func TestJoinAndPostGroupDefaultModerated(t *testing.T) {
	prefix := uniquePrefix("msgmod_jap_gmod")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)

	// Set the group's default posting status to MODERATED.
	db.Exec("UPDATE `groups` SET settings = JSON_SET(COALESCE(settings, '{}'), '$.defaultpostingstatus', 'MODERATED') WHERE id = ?", groupID)

	// User is NOT a member yet (JoinAndPost will create the membership).

	// Create a draft message.
	db.Exec("INSERT INTO messages (fromuser, type, subject, textbody, message, arrival, date, source) VALUES (?, 'Offer', 'Offer: GroupMod chair', 'A chair', 'A chair', NOW(), NOW(), 'Platform')", userID)
	var msgID uint64
	db.Raw("SELECT id FROM messages WHERE fromuser = ? ORDER BY id DESC LIMIT 1", userID).Scan(&msgID)
	require.NotZero(t, msgID)
	db.Exec("INSERT INTO messages_drafts (msgid, groupid, userid) VALUES (?, ?, ?)", msgID, groupID, userID)

	body := map[string]interface{}{
		"id":     msgID,
		"action": "JoinAndPost",
	}
	bodyBytes, _ := json.Marshal(body)
	req := httptest.NewRequest("POST", fmt.Sprintf("/api/message?jwt=%s", token), bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	require.NoError(t, err)
	require.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	assert.Equal(t, float64(0), result["ret"])

	// Message should be in Pending because group default is MODERATED.
	var collection string
	db.Raw("SELECT collection FROM messages_groups WHERE msgid = ? AND groupid = ?", msgID, groupID).Scan(&collection)
	assert.Equal(t, "Pending", collection, "Group default MODERATED should send message to Pending")
}

// TestJoinAndPostForcePendingOverridesApproved verifies that forcepending=true
// results in a Pending message. All messages now start Pending regardless, so
// forcepending is a no-op but must not cause errors.
func TestJoinAndPostForcePendingOverridesApproved(t *testing.T) {
	prefix := uniquePrefix("msgmod_jap_fp")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)

	// User has unmoderated posting status — all messages start Pending regardless.
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)

	// Create a draft message.
	db.Exec("INSERT INTO messages (fromuser, type, subject, textbody, message, arrival, date, source) VALUES (?, 'Offer', 'Offer: Forced pending sofa', 'A sofa', 'A sofa', NOW(), NOW(), 'Platform')", userID)
	var msgID uint64
	db.Raw("SELECT id FROM messages WHERE fromuser = ? ORDER BY id DESC LIMIT 1", userID).Scan(&msgID)
	require.NotZero(t, msgID)
	db.Exec("INSERT INTO messages_drafts (msgid, groupid, userid) VALUES (?, ?, ?)", msgID, groupID, userID)

	body := map[string]interface{}{
		"id":           msgID,
		"action":       "JoinAndPost",
		"forcepending": true,
	}
	bodyBytes, _ := json.Marshal(body)
	req := httptest.NewRequest("POST", fmt.Sprintf("/api/message?jwt=%s", token), bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	require.NoError(t, err)
	require.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	assert.Equal(t, float64(0), result["ret"])

	// Message should be in Pending despite user being unmoderated.
	var collection string
	db.Raw("SELECT collection FROM messages_groups WHERE msgid = ? AND groupid = ?", msgID, groupID).Scan(&collection)
	assert.Equal(t, "Pending", collection, "forcepending=true should send message to Pending")
}

// TestJoinAndPostForcePendingFalseDoesNotOverride verifies that forcepending=false
// does not bypass moderation — a MODERATED user still goes to Pending.
func TestJoinAndPostForcePendingFalseDoesNotOverride(t *testing.T) {
	prefix := uniquePrefix("msgmod_jap_fpf")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)

	// User is explicitly MODERATED.
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)
	db.Exec("UPDATE memberships SET ourPostingStatus = 'MODERATED' WHERE userid = ? AND groupid = ?", userID, groupID)

	// Create a draft message.
	db.Exec("INSERT INTO messages (fromuser, type, subject, textbody, message, arrival, date, source) VALUES (?, 'Offer', 'Offer: Still pending desk', 'A desk', 'A desk', NOW(), NOW(), 'Platform')", userID)
	var msgID uint64
	db.Raw("SELECT id FROM messages WHERE fromuser = ? ORDER BY id DESC LIMIT 1", userID).Scan(&msgID)
	require.NotZero(t, msgID)
	db.Exec("INSERT INTO messages_drafts (msgid, groupid, userid) VALUES (?, ?, ?)", msgID, groupID, userID)

	body := map[string]interface{}{
		"id":           msgID,
		"action":       "JoinAndPost",
		"forcepending": false,
	}
	bodyBytes, _ := json.Marshal(body)
	req := httptest.NewRequest("POST", fmt.Sprintf("/api/message?jwt=%s", token), bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	require.NoError(t, err)
	require.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	assert.Equal(t, float64(0), result["ret"])

	// Message should still be Pending — forcepending=false cannot override moderation.
	var collection string
	db.Raw("SELECT collection FROM messages_groups WHERE msgid = ? AND groupid = ?", msgID, groupID).Scan(&collection)
	assert.Equal(t, "Pending", collection, "forcepending=false must not override MODERATED status")
}

// TestJoinAndPostRejectsEmptyDraft verifies that a draft with no item, no
// subject and no body — possible for drafts created before PUT /message
// required item — is rejected at submit time rather than landing in the
// group as an empty Pending Offer.
func TestJoinAndPostRejectsEmptyDraft(t *testing.T) {
	prefix := uniquePrefix("msgmod_jap_empty")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)
	_, token := CreateTestSession(t, userID)

	// Simulate a stale pre-validation draft: empty subject, empty textbody,
	// no row in messages_items, no locationid.
	db.Exec("INSERT INTO messages (fromuser, type, subject, textbody, message, arrival, date, source) VALUES (?, 'Offer', '', '', '', NOW(), NOW(), 'Platform')", userID)
	var msgID uint64
	db.Raw("SELECT id FROM messages WHERE fromuser = ? ORDER BY id DESC LIMIT 1", userID).Scan(&msgID)
	require.NotZero(t, msgID)
	db.Exec("INSERT INTO messages_drafts (msgid, groupid, userid) VALUES (?, ?, ?)", msgID, groupID, userID)

	body := map[string]interface{}{
		"id":     msgID,
		"action": "JoinAndPost",
	}
	bodyBytes, _ := json.Marshal(body)
	req := httptest.NewRequest("POST", fmt.Sprintf("/api/message?jwt=%s", token), bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	require.NoError(t, err)
	assert.Equal(t, 400, resp.StatusCode, "Empty draft must not be promotable")

	// Confirm the draft was NOT routed to the group.
	var msgGroupCount int64
	db.Raw("SELECT COUNT(*) FROM messages_groups WHERE msgid = ? AND groupid = ?", msgID, groupID).Scan(&msgGroupCount)
	assert.Equal(t, int64(0), msgGroupCount, "Empty draft must not produce a messages_groups row")
}

// --- Test: PatchMessage ---

func TestPatchMessage(t *testing.T) {
	prefix := uniquePrefix("msgmod_patch")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)
	_, ownerToken := CreateTestSession(t, ownerID)

	msgID := createPendingMessage(t, ownerID, groupID, prefix)

	body := map[string]interface{}{
		"id":      msgID,
		"subject": "Updated Subject",
	}
	bodyBytes, _ := json.Marshal(body)
	req := httptest.NewRequest("PATCH", "/api/message?jwt="+ownerToken, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	assert.Equal(t, float64(0), result["ret"])

	// Verify subject was updated.
	var subject string
	db.Raw("SELECT subject FROM messages WHERE id = ?", msgID).Scan(&subject)
	assert.Equal(t, "Updated Subject", subject)

	// Owner edit should create a review record.
	var editCount int64
	db.Raw("SELECT COUNT(*) FROM messages_edits WHERE msgid = ? AND byuser = ?", msgID, ownerID).Scan(&editCount)
	assert.Equal(t, int64(1), editCount)
}

func TestPatchMessageAsMod(t *testing.T) {
	prefix := uniquePrefix("msgmod_patchmod")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, posterID, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	msgID := createPendingMessage(t, posterID, groupID, prefix)

	body := map[string]interface{}{
		"id":      msgID,
		"subject": "Mod Updated Subject",
	}
	bodyBytes, _ := json.Marshal(body)
	req := httptest.NewRequest("PATCH", "/api/message?jwt="+modToken, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// Mod edits create an edit record like an owner's, attributed to the mod, but must not
	// queue the mod's own edit for review.
	var editCount int64
	db.Raw("SELECT COUNT(*) FROM messages_edits WHERE msgid = ? AND byuser = ?", msgID, modID).Scan(&editCount)
	assert.Equal(t, int64(1), editCount)

	var reviewRequired int
	db.Raw("SELECT reviewrequired FROM messages_edits WHERE msgid = ? AND byuser = ? ORDER BY id DESC LIMIT 1", msgID, modID).Scan(&reviewRequired)
	assert.Equal(t, 0, reviewRequired)
}

func TestGetMessageReturnsEditsForMod(t *testing.T) {
	prefix := uniquePrefix("msg_get_edits")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, posterID, groupID, utils.ROLE_MEMBER)

	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	// Non-mod user (systemrole User, group role Member)
	otherID := CreateTestUser(t, prefix+"_other", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, otherID, groupID, utils.ROLE_MEMBER)
	_, otherToken := CreateTestSession(t, otherID)

	msgID := CreateTestMessage(t, posterID, groupID, prefix+" item", 52.5, -1.8)

	// Create a pending edit with oldtext and newtext.
	db.Exec("INSERT INTO messages_edits (msgid, byuser, oldtext, newtext, reviewrequired, timestamp) VALUES (?, ?, 'Old body text', 'New body text', 1, NOW())",
		msgID, posterID)

	// Fetch as mod — should see edits with oldtext/newtext.
	resp, _ := getApp().Test(httptest.NewRequest("GET",
		fmt.Sprintf("/api/message/%d?jwt=%s", msgID, modToken), nil))
	assert.Equal(t, 200, resp.StatusCode)

	var msg map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&msg)

	edits, hasEdits := msg["edits"]
	assert.True(t, hasEdits, "Mod should see edits field")

	editList := edits.([]interface{})
	assert.Equal(t, 1, len(editList), "Should have 1 pending edit")

	edit := editList[0].(map[string]interface{})
	assert.Equal(t, "Old body text", edit["oldtext"])
	assert.Equal(t, "New body text", edit["newtext"])

	// Fetch as non-mod — should NOT see edits.
	resp2, _ := getApp().Test(httptest.NewRequest("GET",
		fmt.Sprintf("/api/message/%d?jwt=%s", msgID, otherToken), nil))
	assert.Equal(t, 200, resp2.StatusCode)

	var msg2 map[string]interface{}
	json.NewDecoder(resp2.Body).Decode(&msg2)

	_, hasEdits2 := msg2["edits"]
	assert.False(t, hasEdits2, "Non-mod should NOT see edits field")

	// Cleanup
	db.Exec("DELETE FROM messages_edits WHERE msgid = ?", msgID)
}

func TestGetMessageReturnsLocationForMod(t *testing.T) {
	prefix := uniquePrefix("msg_get_loc")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, posterID, groupID, utils.ROLE_MEMBER)

	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	msgID := CreateTestMessage(t, posterID, groupID, prefix+" item", 52.5, -1.8)

	// Create a location and assign it to the message.
	db.Exec("INSERT INTO locations (name, type, lat, lng) VALUES (?, 'Postcode', 52.5, -1.8)", prefix+"_PC")
	var locID uint64
	db.Raw("SELECT id FROM locations WHERE name = ? ORDER BY id DESC LIMIT 1", prefix+"_PC").Scan(&locID)
	assert.Greater(t, locID, uint64(0), "Location should be created")
	db.Exec("UPDATE messages SET locationid = ? WHERE id = ?", locID, msgID)

	// Fetch as mod — location should have correct lat/lng from the location record.
	resp, _ := getApp().Test(httptest.NewRequest("GET",
		fmt.Sprintf("/api/message/%d?jwt=%s", msgID, modToken), nil))
	assert.Equal(t, 200, resp.StatusCode)

	var msg map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&msg)

	loc, hasLoc := msg["location"]
	assert.True(t, hasLoc, "Mod should see location")

	locMap := loc.(map[string]interface{})
	assert.NotEqual(t, float64(0), locMap["lat"], "Location lat should not be 0")
	assert.NotEqual(t, float64(0), locMap["lng"], "Location lng should not be 0")
	assert.InDelta(t, 52.5, locMap["lat"].(float64), 0.01, "Location lat should match")
	assert.InDelta(t, -1.8, locMap["lng"].(float64), 0.01, "Location lng should match")

	// Fetch as non-mod — should NOT see precise location (privacy).
	otherID := CreateTestUser(t, prefix+"_other", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, otherID, groupID, utils.ROLE_MEMBER)
	_, otherToken := CreateTestSession(t, otherID)

	resp2, _ := getApp().Test(httptest.NewRequest("GET",
		fmt.Sprintf("/api/message/%d?jwt=%s", msgID, otherToken), nil))
	assert.Equal(t, 200, resp2.StatusCode)

	var msg2 map[string]interface{}
	json.NewDecoder(resp2.Body).Decode(&msg2)

	_, hasLoc2 := msg2["location"]
	assert.False(t, hasLoc2, "Non-mod should NOT see precise location")
}

func TestPatchMessageRejectedToPending(t *testing.T) {
	prefix := uniquePrefix("msgmod_patchrej")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)
	_, ownerToken := CreateTestSession(t, ownerID)

	// Create a message in Rejected collection (simulates a mod-rejected message).
	msgID := createPendingMessage(t, ownerID, groupID, prefix)
	db.Exec("UPDATE messages_groups SET collection = 'Rejected', rejectedat = NOW() WHERE msgid = ? AND groupid = ?", msgID, groupID)

	// Verify it's Rejected before the PATCH.
	var collBefore string
	db.Raw("SELECT collection FROM messages_groups WHERE msgid = ? AND groupid = ?", msgID, groupID).Scan(&collBefore)
	require.Equal(t, "Rejected", collBefore, "Setup: message should be Rejected")

	body := map[string]interface{}{
		"id":      msgID,
		"subject": "Edited After Rejection",
	}
	bodyBytes, _ := json.Marshal(body)
	req := httptest.NewRequest("PATCH", "/api/message?jwt="+ownerToken, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	assert.Equal(t, float64(0), result["ret"])

	// Issue 1: After PATCH on a rejected message, collection should become Pending.
	var collAfter string
	db.Raw("SELECT collection FROM messages_groups WHERE msgid = ? AND groupid = ?", msgID, groupID).Scan(&collAfter)
	assert.Equal(t, "Pending", collAfter, "Editing a rejected message should move it back to Pending")
}

func TestPatchMessageLogEntry(t *testing.T) {
	prefix := uniquePrefix("msgmod_patchlog")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)
	_, ownerToken := CreateTestSession(t, ownerID)

	msgID := createPendingMessage(t, ownerID, groupID, prefix)

	body := map[string]interface{}{
		"id":      msgID,
		"subject": "Log Entry Test Subject",
	}
	bodyBytes, _ := json.Marshal(body)
	req := httptest.NewRequest("PATCH", "/api/message?jwt="+ownerToken, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	assert.Equal(t, float64(0), result["ret"])

	// Issue 2: After PATCH, a log entry should exist with type='Message', subtype='Edit'.
	var logCount int64
	db.Raw("SELECT COUNT(*) FROM logs WHERE type = ? AND subtype = ? AND msgid = ? AND byuser = ?",
		log.LOG_TYPE_MESSAGE, log.LOG_SUBTYPE_EDIT, msgID, ownerID).Scan(&logCount)
	assert.Equal(t, int64(1), logCount, "PATCH should create a log entry with type='Message', subtype='Edit'")
}

// --- Test: DELETE /message/:id ---

func TestPatchMessageSubjectUsesContextualGroupKeyword(t *testing.T) {
	// When a multi-group message's subject is rebuilt during an edit, the
	// keyword prefix (OFFER vs a group-specific override) must come from the
	// group supplied in the request, not an arbitrary first group.
	prefix := uniquePrefix("msgpatch_kw")
	db := database.DBConn

	groupA := CreateTestGroup(t, prefix+"_a")
	groupB := CreateTestGroup(t, prefix+"_b")
	// Different OFFER keyword per group.
	db.Exec("UPDATE `groups` SET settings = JSON_OBJECT('keywords', JSON_OBJECT('OFFER', 'GIVING')) WHERE id = ?", groupA)
	db.Exec("UPDATE `groups` SET settings = JSON_OBJECT('keywords', JSON_OBJECT('OFFER', 'FREEBIE')) WHERE id = ?", groupB)

	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, ownerID, groupA, utils.ROLE_MEMBER)
	CreateTestMembership(t, ownerID, groupB, utils.ROLE_MEMBER)
	_, ownerToken := CreateTestSession(t, ownerID)

	msgID := CreateTestMessage(t, ownerID, groupA, prefix+" Test Item", 53.0, -1.0)
	db.Exec("INSERT INTO messages_groups (msgid, groupid, arrival, collection, autoreposts) VALUES (?, ?, NOW(), 'Approved', 0)", msgID, groupB)

	// Edit supplying an item name (triggers subject rebuild) and groupB context.
	body, _ := json.Marshal(map[string]interface{}{
		"id":      msgID,
		"item":    "Wooden Chair",
		"groupid": groupB,
	})
	req := httptest.NewRequest("PATCH", "/api/message?jwt="+ownerToken, bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var subject string
	db.Raw("SELECT subject FROM messages WHERE id = ?", msgID).Scan(&subject)
	assert.True(t, strings.HasPrefix(subject, "FREEBIE:"), "Subject should use groupB's keyword, got: "+subject)
	assert.False(t, strings.HasPrefix(subject, "GIVING:"), "Subject must not use groupA's keyword")

	// Now edit with groupA context — keyword should switch to GIVING.
	body2, _ := json.Marshal(map[string]interface{}{
		"id":      msgID,
		"item":    "Wooden Chair",
		"groupid": groupA,
	})
	req2 := httptest.NewRequest("PATCH", "/api/message?jwt="+ownerToken, bytes.NewBuffer(body2))
	req2.Header.Set("Content-Type", "application/json")
	resp2, err := getApp().Test(req2)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp2.StatusCode)

	db.Raw("SELECT subject FROM messages WHERE id = ?", msgID).Scan(&subject)
	assert.True(t, strings.HasPrefix(subject, "GIVING:"), "Subject should use groupA's keyword, got: "+subject)
}

func TestPatchMessageLocationName(t *testing.T) {
	prefix := uniquePrefix("msgmod_patchloc")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)
	msgID := CreateTestMessage(t, userID, groupID, prefix+" Test Item", 53.0, -1.0)

	// Find a location name to use.
	var locName string
	var locID uint64
	db.Raw("SELECT id, name FROM locations WHERE name LIKE '% %' LIMIT 1").Row().Scan(&locID, &locName)
	if locID == 0 {
		t.Fatal("No locations in test database")
	}

	// PATCH with location name (not locationid) — should resolve to locationid.
	body, _ := json.Marshal(map[string]interface{}{
		"id":       msgID,
		"subject":  prefix + " Edited Subject",
		"location": locName,
	})
	req := httptest.NewRequest("PATCH", "/api/message?jwt="+modToken, bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// Verify subject was updated.
	var subject string
	db.Raw("SELECT subject FROM messages WHERE id = ?", msgID).Scan(&subject)
	assert.Equal(t, prefix+" Edited Subject", subject)

	// Verify locationid was set from the location name.
	var msgLocID uint64
	db.Raw("SELECT COALESCE(locationid, 0) FROM messages WHERE id = ?", msgID).Scan(&msgLocID)
	assert.Equal(t, locID, msgLocID, "locationid should be resolved from location name")
}

// A moderator editing a Pending post must not lose it. The content check has to run
// again on the new text, but the stamp that records the last check is also what makes
// the post visible to mods at all - the Pending list and the work counts both hide
// rows that have never been checked. Clearing it on edit therefore took the post out
// of the queue of the moderator who had just edited it, list and badge together, until
// the batch re-stamped it half a minute later (Discourse 10001). The edit now stamps
// messages.editedat instead (the batch re-checks rows whose editedat is newer than
// their check stamp), and leaves the stamp alone.
func TestPatchMessageEditKeepsPendingVisibleAndQueuesRecheck(t *testing.T) {
	prefix := uniquePrefix("msgpatch_recheck")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	msgID := createPendingMessage(t, ownerID, groupID, prefix)

	// The content check has run: stamped (in the past, so a fresh edit is strictly
	// newer even at TIMESTAMP's one-second resolution), with a reason recorded.
	db.Exec("UPDATE messages_groups SET contentcheck_checked_at = NOW() - INTERVAL 5 MINUTE, contentcheck_reasons = ? WHERE msgid = ? AND groupid = ?",
		`["worryword"]`, msgID, groupID)

	body, _ := json.Marshal(map[string]interface{}{
		"id":       msgID,
		"textbody": "Edited by the moderator to take the worrying bit out",
	})
	req := httptest.NewRequest("PATCH", "/api/message?jwt="+modToken, bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var stillChecked, recheckQueued, staleReasons int64
	db.Raw("SELECT COUNT(*) FROM messages_groups WHERE msgid = ? AND groupid = ? AND contentcheck_checked_at IS NOT NULL", msgID, groupID).Scan(&stillChecked)
	db.Raw("SELECT COUNT(*) FROM messages m JOIN messages_groups mg ON mg.msgid = m.id WHERE m.id = ? AND mg.groupid = ? AND m.editedat > mg.contentcheck_checked_at", msgID, groupID).Scan(&recheckQueued)
	db.Raw("SELECT COUNT(*) FROM messages_groups WHERE msgid = ? AND groupid = ? AND contentcheck_reasons IS NOT NULL", msgID, groupID).Scan(&staleReasons)
	assert.EqualValues(t, 1, stillChecked, "Editing must not clear the check stamp - that is what makes the post visible")
	assert.EqualValues(t, 1, recheckQueued, "Editing must stamp editedat past the check, queueing a fresh content check")
	assert.EqualValues(t, 0, staleReasons, "The reason the mod has just edited out must not stay on the card")

	// The point of all that: the moderator can still see the post they just edited.
	url := fmt.Sprintf("/api/modtools/messages?collection=Pending&jwt=%s", modToken)
	listResp, err := getApp().Test(httptest.NewRequest("GET", url, nil))
	assert.NoError(t, err)
	assert.Equal(t, 200, listResp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(listResp.Body).Decode(&result)
	found := false
	for _, id := range result["messages"].([]interface{}) {
		if uint64(id.(float64)) == msgID {
			found = true
		}
	}
	assert.True(t, found, "An edited Pending message must stay in the mod's Pending list")
}

func TestPatchMessageExtendDeadlineClearsExpiredOutcome(t *testing.T) {
	prefix := uniquePrefix("msgpatch_extend")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)
	_, ownerToken := CreateTestSession(t, ownerID)

	msgID := CreateTestMessage(t, ownerID, groupID, prefix+" Test Item", 53.0, -1.0)

	// Simulate batch job: set a past deadline and insert an Expired outcome.
	db.Exec("UPDATE messages SET deadline = '2026-01-01' WHERE id = ?", msgID)
	db.Exec("INSERT INTO messages_outcomes (msgid, outcome, comments, timestamp) VALUES (?, 'Expired', 'Reached deadline', NOW())", msgID)
	// Simulate an in-progress intended outcome (e.g. user started marking post Taken).
	db.Exec("INSERT INTO messages_outcomes_intended (msgid, outcome) VALUES (?, 'Taken') ON DUPLICATE KEY UPDATE outcome = VALUES(outcome)", msgID)

	// Confirm message currently has an Expired outcome.
	var outcomeCount int64
	db.Raw("SELECT COUNT(*) FROM messages_outcomes WHERE msgid = ? AND outcome = 'Expired'", msgID).Scan(&outcomeCount)
	assert.Equal(t, int64(1), outcomeCount, "message should have Expired outcome before patch")
	var intendedCount int64
	db.Raw("SELECT COUNT(*) FROM messages_outcomes_intended WHERE msgid = ?", msgID).Scan(&intendedCount)
	assert.Equal(t, int64(1), intendedCount, "intended outcome should exist before patch")

	// PATCH with a future deadline — should clear only the Expired outcome.
	futureDeadline := "2027-01-01"
	body, _ := json.Marshal(map[string]interface{}{
		"id":       msgID,
		"deadline": futureDeadline,
	})
	req := httptest.NewRequest("PATCH", "/api/message?jwt="+ownerToken, bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// Expired outcome should be cleared so the post becomes active again.
	db.Raw("SELECT COUNT(*) FROM messages_outcomes WHERE msgid = ? AND outcome = 'Expired'", msgID).Scan(&outcomeCount)
	assert.Equal(t, int64(0), outcomeCount, "Expired outcome should be cleared after patching with future deadline")
	// In-progress intended outcome must NOT be cleared — it is unrelated to deadline extension.
	db.Raw("SELECT COUNT(*) FROM messages_outcomes_intended WHERE msgid = ?", msgID).Scan(&intendedCount)
	assert.Equal(t, int64(1), intendedCount, "intended outcome should be preserved after deadline extension")
}

func TestDeleteMessageOwner(t *testing.T) {
	prefix := uniquePrefix("msgmod_delown")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)
	_, ownerToken := CreateTestSession(t, ownerID)

	msgID := createPendingMessage(t, ownerID, groupID, prefix)

	req := httptest.NewRequest("DELETE", fmt.Sprintf("/api/message/%d?jwt=%s", msgID, ownerToken), nil)
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// Verify message is soft-deleted.
	var deleted *string
	db.Raw("SELECT deleted FROM messages WHERE id = ?", msgID).Scan(&deleted)
	assert.NotNil(t, deleted, "Message should be soft-deleted")
}

func TestDeleteMessageMod(t *testing.T) {
	prefix := uniquePrefix("msgmod_delmod")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, posterID, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	msgID := createPendingMessage(t, posterID, groupID, prefix)

	req := httptest.NewRequest("DELETE", fmt.Sprintf("/api/message/%d?jwt=%s", msgID, modToken), nil)
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var deleted *string
	db.Raw("SELECT deleted FROM messages WHERE id = ?", msgID).Scan(&deleted)
	assert.NotNil(t, deleted, "Message should be soft-deleted by mod")
}

// TestDeleteMessageModCreatesAuditLog asserts that deleting a message via the DELETE
// /message/:id endpoint as a moderator produces an audit-log entry in the logs table.
// AssertFlip step 2: this assertion is INVERTED — it will FAIL on the buggy code because
// DeleteMessageEndpoint does not call logModAction, leaving no logs row.
func TestDeleteMessageModCreatesAuditLog(t *testing.T) {
	prefix := uniquePrefix("msgmod_del_log")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, posterID, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	msgID := createPendingMessage(t, posterID, groupID, prefix)

	req := httptest.NewRequest("DELETE", fmt.Sprintf("/api/message/%d?jwt=%s", msgID, modToken), nil)
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// A mod deletion must create an audit-log row so volunteers' actions are traceable.
	// On the buggy code DeleteMessageEndpoint never calls logModAction, so this fails.
	var logCount int64
	db.Raw("SELECT COUNT(*) FROM logs WHERE type = ? AND subtype = ? AND msgid = ? AND byuser = ?",
		log.LOG_TYPE_MESSAGE, log.LOG_SUBTYPE_DELETED, msgID, modID).Scan(&logCount)
	assert.GreaterOrEqual(t, logCount, int64(1), "DeleteMessage by a moderator must write an audit-log entry (type=Message, subtype=Deleted)")
}

func TestDeleteMessageNotOwnerNotMod(t *testing.T) {
	prefix := uniquePrefix("msgmod_delfail")

	groupID := CreateTestGroup(t, prefix)
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	otherID := CreateTestUser(t, prefix+"_other", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, posterID, groupID, utils.ROLE_MEMBER)
	_, otherToken := CreateTestSession(t, otherID)

	msgID := createPendingMessage(t, posterID, groupID, prefix)

	req := httptest.NewRequest("DELETE", fmt.Sprintf("/api/message/%d?jwt=%s", msgID, otherToken), nil)
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 403, resp.StatusCode)
}

// Deleting is per community. A moderator who only runs a community the post rippled into
// removes the post from that community alone; the home copy and the shared post stay.
func TestDeleteMessageModOfRippledCopyKeepsHomeCopy(t *testing.T) {
	prefix := uniquePrefix("msgmod_delripple")
	db := database.DBConn

	homeGroup := CreateTestGroup(t, prefix+"_home")
	rippledGroup := CreateTestGroup(t, prefix+"_rippled")
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, posterID, homeGroup, utils.ROLE_MEMBER)
	CreateTestMembership(t, modID, rippledGroup, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	msgID := CreateTestMessage(t, posterID, homeGroup, prefix+" OFFER: rippled item", 51.5, -0.1)
	db.Exec("INSERT INTO messages_groups (msgid, groupid, collection, arrival, rippled_in) VALUES (?, ?, 'Approved', NOW(), 1)",
		msgID, rippledGroup)

	req := httptest.NewRequest("DELETE", fmt.Sprintf("/api/message/%d?jwt=%s", msgID, modToken), nil)
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var homeCopies int64
	db.Raw("SELECT COUNT(*) FROM messages_groups WHERE msgid = ? AND groupid = ? AND deleted = 0", msgID, homeGroup).Scan(&homeCopies)
	assert.Equal(t, int64(1), homeCopies, "the home community's copy is not deleted by a moderator of another community")

	var sharedDeleted *string
	db.Raw("SELECT deleted FROM messages WHERE id = ?", msgID).Scan(&sharedDeleted)
	assert.Nil(t, sharedDeleted, "the shared post stays while an undeleted community copy remains")

	var rippledCopies int64
	db.Raw("SELECT COUNT(*) FROM messages_groups WHERE msgid = ? AND groupid = ?", msgID, rippledGroup).Scan(&rippledCopies)
	assert.Equal(t, int64(0), rippledCopies, "the moderator's own community's copy is removed, as the POST Delete action removes it")
}

// A post another moderator is holding cannot be deleted from under them, here as in the
// POST Delete action.
func TestDeleteMessageModRefusedWhileHeldByAnotherMod(t *testing.T) {
	prefix := uniquePrefix("msgmod_delheld")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	holderID := CreateTestUser(t, prefix+"_holder", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, posterID, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	CreateTestMembership(t, holderID, groupID, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	msgID := createPendingMessage(t, posterID, groupID, prefix)
	db.Exec("UPDATE messages_groups SET heldby = ? WHERE msgid = ? AND groupid = ?", holderID, msgID, groupID)

	req := httptest.NewRequest("DELETE", fmt.Sprintf("/api/message/%d?jwt=%s", msgID, modToken), nil)
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 409, resp.StatusCode, "a post held by another moderator is not deleted")

	var deleted *string
	db.Raw("SELECT deleted FROM messages WHERE id = ?", msgID).Scan(&deleted)
	assert.Nil(t, deleted, "the held post is still there")
}

// --- Test: PUT /message ---

func TestPutMessage(t *testing.T) {
	prefix := uniquePrefix("msgmod_put")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)
	_, token := CreateTestSession(t, userID)

	body := map[string]interface{}{
		"groupid":  groupID,
		"type":     "Offer",
		"subject":  prefix + " Test Offer",
		"textbody": "A test offer message",
		"item":     "Test Item",
	}
	bodyBytes, _ := json.Marshal(body)
	req := httptest.NewRequest("PUT", "/api/message?jwt="+token, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	assert.Equal(t, float64(0), result["ret"])
	assert.Greater(t, result["id"], float64(0))

	// Verify the message was created.
	newID := uint64(result["id"].(float64))
	var subject string
	db.Raw("SELECT subject FROM messages WHERE id = ?", newID).Scan(&subject)
	assert.Equal(t, prefix+" Test Offer", subject)
}

func TestPutMessageRecordsFromIP(t *testing.T) {
	prefix := uniquePrefix("msgput_ip")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)
	_, token := CreateTestSession(t, userID)

	body := map[string]interface{}{
		"groupid":  groupID,
		"type":     "Offer",
		"subject":  prefix + " IP Test",
		"textbody": "Testing fromip",
		"item":     "Test Item",
	}
	bodyBytes, _ := json.Marshal(body)
	req := httptest.NewRequest("PUT", "/api/message?jwt="+token, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	newID := uint64(result["id"].(float64))

	// Verify fromip was recorded.
	var fromip *string
	db.Raw("SELECT fromip FROM messages WHERE id = ?", newID).Scan(&fromip)
	assert.NotNil(t, fromip, "fromip should be recorded")
}

// TestPutMessageGeneratesSyntheticMessageID verifies that PUT /message
// populates messages.messageid with a synthetic value in the form
// "<microtime>@users.ilovefreegle.org-<groupid>" (V1 parity — see
// the legacy V1 PHP Message implementation).
// Before this fix, Go left messageid NULL, breaking dedupe and
// cross-reference lookups that rely on the column being populated.
func TestPutMessageGeneratesSyntheticMessageID(t *testing.T) {
	prefix := uniquePrefix("msgput_msgid")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)
	_, token := CreateTestSession(t, userID)

	body := map[string]interface{}{
		"groupid":    groupID,
		"type":       "Offer",
		"subject":    prefix + " MessageID Test",
		"textbody":   "Testing synthetic messageid",
		"item":       "Test Item",
		"collection": "Pending",
	}
	bodyBytes, _ := json.Marshal(body)
	req := httptest.NewRequest("PUT", "/api/message?jwt="+token, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	newID := uint64(result["id"].(float64))
	require.NotZero(t, newID)

	var messageid *string
	db.Raw("SELECT messageid FROM messages WHERE id = ?", newID).Scan(&messageid)
	require.NotNil(t, messageid, "messageid must not be NULL — V1 parity")
	assert.NotEmpty(t, *messageid, "messageid must be a non-empty synthetic value")
	assert.Contains(t, *messageid, "@"+utils.USER_DOMAIN, "messageid must use users.ilovefreegle.org domain")
	assert.Contains(t, *messageid, fmt.Sprintf("-%d", groupID), "messageid must have -{groupid} suffix")
}

// TestPutMessageUnmoderatedMemberGoesDirectToApproved verifies that a trusted
// (unmoderated, DEFAULT ourPostingStatus) member's direct PUT /message submission
// on a non-moderated, non-closed group goes straight to Approved, not Pending.
// This pins down a real bug found while testing the lockdown switch: the
// ourPostingStatus lookup used to Scan into a throwaway one-field struct whose
// field name ("OurPostingStatus" -> GORM's default "our_posting_status") never
// matched the raw "ourPostingStatus" column actually selected, so the value was
// silently always nil and every direct-submit member was forced through Pending
// regardless of their real posting status - with no error surfaced beyond a
// TRACE-level GORM scan warning. Fixed by scanning directly into *string, the
// same pattern already used by every other ourPostingStatus read in this file.
func TestPutMessageUnmoderatedMemberGoesDirectToApproved(t *testing.T) {
	prefix := uniquePrefix("msgput_directapprove")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)
	_, token := CreateTestSession(t, userID)

	db.Exec("UPDATE memberships SET ourPostingStatus = 'DEFAULT' WHERE userid = ? AND groupid = ?", userID, groupID)
	db.Exec("UPDATE `groups` SET settings = JSON_SET(COALESCE(settings, '{}'), '$.moderated', 0, '$.closed', 0) WHERE id = ?", groupID)

	body := map[string]interface{}{
		"groupid":    groupID,
		"type":       "Offer",
		"subject":    prefix + " Test Offer",
		"textbody":   "A test offer message",
		"item":       "Test Item",
		"collection": "Pending",
	}
	bodyBytes, _ := json.Marshal(body)
	req := httptest.NewRequest("PUT", "/api/message?jwt="+token, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	newID := uint64(result["id"].(float64))

	var collection string
	db.Raw("SELECT collection FROM messages_groups WHERE msgid = ? AND groupid = ?", newID, groupID).Scan(&collection)
	assert.Equal(t, "Approved", collection, "a trusted (unmoderated) member's direct post must go straight to Approved")
}

// TestPutMessageAvailableNowSetsInitially verifies: sending only
// availablenow sets both availableinitially and availablenow to that value.
func TestPutMessageAvailableNowSetsInitially(t *testing.T) {
	prefix := uniquePrefix("msgput_avail")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)
	_, token := CreateTestSession(t, userID)

	body := map[string]interface{}{
		"groupid":      groupID,
		"type":         "Offer",
		"item":         "Chairs",
		"textbody":     "Some chairs",
		"availablenow": 6,
	}
	bodyBytes, _ := json.Marshal(body)
	req := httptest.NewRequest("PUT", "/api/message?jwt="+token, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	require.NoError(t, err)
	require.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	require.Equal(t, float64(0), result["ret"])
	newID := uint64(result["id"].(float64))

	var availInit, availNow int
	db.Raw("SELECT availableinitially, availablenow FROM messages WHERE id = ?", newID).Row().Scan(&availInit, &availNow)
	assert.Equal(t, 6, availInit, "availableinitially should mirror availablenow when not explicitly set")
	assert.Equal(t, 6, availNow)
}

func TestPutMessageSetsLatLngFromLocation(t *testing.T) {
	prefix := uniquePrefix("msgput_loc")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)
	_, token := CreateTestSession(t, userID)

	// Find a location with non-zero lat/lng.
	var locID uint64
	var locLat, locLng float64
	db.Raw("SELECT id, lat, lng FROM locations WHERE lat != 0 AND lng != 0 LIMIT 1").Row().Scan(&locID, &locLat, &locLng)
	if locID == 0 {
		t.Fatal("No locations with non-zero lat/lng in test database")
	}

	body := map[string]interface{}{
		"groupid":    groupID,
		"type":       "Offer",
		"subject":    prefix + " Located Offer",
		"textbody":   "A test offer with location",
		"item":       "Located Item",
		"locationid": locID,
	}
	bodyBytes, _ := json.Marshal(body)
	req := httptest.NewRequest("PUT", "/api/message?jwt="+token, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	newID := uint64(result["id"].(float64))

	// Verify lat/lng were set from the location.
	var msgLat, msgLng float64
	db.Raw("SELECT lat, lng FROM messages WHERE id = ?", newID).Row().Scan(&msgLat, &msgLng)
	assert.InDelta(t, locLat, msgLat, 0.001, "message lat should match location lat")
	assert.InDelta(t, locLng, msgLng, 0.001, "message lng should match location lng")

	// Verify locationid was set.
	var msgLocID uint64
	db.Raw("SELECT COALESCE(locationid, 0) FROM messages WHERE id = ?", newID).Scan(&msgLocID)
	assert.Equal(t, locID, msgLocID, "message locationid should be set")

	// Draft should NOT be in messages_spatial.
	var spatialCount int64
	db.Raw("SELECT COUNT(*) FROM messages_spatial WHERE msgid = ?", newID).Scan(&spatialCount)
	assert.Equal(t, int64(0), spatialCount, "draft should not be in messages_spatial")

	// Now submit via JoinAndPost. Every post starts Pending, and messages_spatial
	// backs the public browse — so a Pending post must NOT enter it. It is added to
	// the spatial index only when approved (see TestApproveAddsApprovedMessageToSpatial).
	postBody, _ := json.Marshal(map[string]interface{}{
		"id":     newID,
		"email":  fmt.Sprintf("%s@test.com", prefix+"_user"),
		"action": "JoinAndPost",
	})
	postReq := httptest.NewRequest("POST", "/api/message?jwt="+token, bytes.NewBuffer(postBody))
	postReq.Header.Set("Content-Type", "application/json")
	postResp, postErr := getApp().Test(postReq)
	assert.NoError(t, postErr)
	assert.Equal(t, 200, postResp.StatusCode)

	// Submitted message is Pending.
	var collection string
	db.Raw("SELECT collection FROM messages_groups WHERE msgid = ?", newID).Scan(&collection)
	assert.Equal(t, "Pending", collection, "submitted message should start Pending")

	// Pending message must NOT be in messages_spatial (would leak to the public browse).
	db.Raw("SELECT COUNT(*) FROM messages_spatial WHERE msgid = ?", newID).Scan(&spatialCount)
	assert.Equal(t, int64(0), spatialCount, "Pending message must not be in messages_spatial")
}

func TestPutMessageNotMemberDraft(t *testing.T) {
	prefix := uniquePrefix("msgmod_putnm")

	groupID := CreateTestGroup(t, prefix)
	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	// NOT a member of the group — but drafts don't require membership.
	_, token := CreateTestSession(t, userID)

	body := map[string]interface{}{
		"groupid":  groupID,
		"type":     "Offer",
		"item":     "Test item",
		"subject":  "Draft by non-member",
		"textbody": "Should succeed as draft",
	}
	bodyBytes, _ := json.Marshal(body)
	req := httptest.NewRequest("PUT", "/api/message?jwt="+token, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)
}

func TestPutMessageNotMemberNonDraft(t *testing.T) {
	prefix := uniquePrefix("msgmod_putnmd")

	groupID := CreateTestGroup(t, prefix)
	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	// NOT a member — non-Draft collection should be rejected.
	_, token := CreateTestSession(t, userID)

	body := map[string]interface{}{
		"groupid":    groupID,
		"type":       "Offer",
		"item":       "Test item",
		"subject":    "Should fail",
		"textbody":   "Not a member",
		"collection": "Pending",
	}
	bodyBytes, _ := json.Marshal(body)
	req := httptest.NewRequest("PUT", "/api/message?jwt="+token, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 403, resp.StatusCode)
}

func TestPutMessageInvalidType(t *testing.T) {
	prefix := uniquePrefix("msgmod_putbad")

	groupID := CreateTestGroup(t, prefix)
	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)
	_, token := CreateTestSession(t, userID)

	body := map[string]interface{}{
		"groupid":  groupID,
		"type":     "Invalid",
		"subject":  "Bad type",
		"textbody": "Invalid type",
	}
	bodyBytes, _ := json.Marshal(body)
	req := httptest.NewRequest("PUT", "/api/message?jwt="+token, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 400, resp.StatusCode)
}

// TestPutMessageEmptyItemRejected verifies that PUT /message rejects requests
// with an empty item, matching PHP behaviour ("Item is required").
func TestPutMessageEmptyItemRejected(t *testing.T) {
	prefix := uniquePrefix("msgmod_noitem")

	groupID := CreateTestGroup(t, prefix)
	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)
	_, token := CreateTestSession(t, userID)

	body := map[string]interface{}{
		"groupid":  groupID,
		"type":     "Offer",
		"textbody": "A message body",
		// item and subject intentionally omitted
	}
	bodyBytes, _ := json.Marshal(body)
	req := httptest.NewRequest("PUT", "/api/message?jwt="+token, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 400, resp.StatusCode)
}

// --- Test: System Admin can act as mod ---

func TestPostMessageApproveAsAdmin(t *testing.T) {
	prefix := uniquePrefix("msgmod_appr_adm")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	adminID := CreateTestUser(t, prefix+"_admin", utils.SYSTEMROLE_ADMIN)
	CreateTestMembership(t, posterID, groupID, utils.ROLE_MEMBER)
	// Admin does NOT need to be a member of the group.
	_, adminToken := CreateTestSession(t, adminID)

	msgID := createPendingMessage(t, posterID, groupID, prefix)

	body := map[string]interface{}{
		"id":     msgID,
		"action": "Approve",
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message?jwt=%s", adminToken)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// Verify collection changed to Approved.
	var collection string
	db.Raw("SELECT collection FROM messages_groups WHERE msgid = ? AND groupid = ?", msgID, groupID).Scan(&collection)
	assert.Equal(t, "Approved", collection)
}

func TestPutMessageExistingEmailNoJWT(t *testing.T) {
	// Security test: PutMessage with an existing user's email must NOT return a JWT.
	// Knowing an email address must not grant authentication.
	prefix := uniquePrefix("msgmod_nojwt")

	// Create a user with a known email.
	email := prefix + "@test.com"
	existingUID := CreateTestUserWithEmail(t, prefix+"_existing", email)
	assert.Greater(t, existingUID, uint64(0))

	groupID := CreateTestGroup(t, prefix)

	// Unauthenticated PUT with that user's email.
	body := map[string]interface{}{
		"type":    "Offer",
		"subject": "Test offer",
		"item":    "Test item",
		"email":   email,
		"groupid": groupID,
	}
	bodyBytes, _ := json.Marshal(body)
	req := httptest.NewRequest("PUT", "/api/message", bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 401, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)

	// CRITICAL: The response must NOT contain a JWT or persistent session.
	_, hasJWT := result["jwt"]
	assert.False(t, hasJWT, "Response must not contain JWT for existing user email")
	_, hasPersistent := result["persistent"]
	assert.False(t, hasPersistent, "Response must not contain persistent session for existing user email")
}

// An unauthenticated PUT /message that names an existing member's email must be
// refused: knowing an email address is not a login. No post may be made for that
// member, whether the caller asks for a draft or a direct submission.
func TestPutMessageExistingEmailLoggedOutPostsNothing(t *testing.T) {
	prefix := uniquePrefix("msgmod_noimpersonate")
	db := database.DBConn

	email := prefix + "@test.com"
	existingUID := CreateTestUserWithEmail(t, prefix+"_existing", email)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, existingUID, groupID, utils.ROLE_MEMBER)

	for _, collection := range []string{"Pending", "Draft"} {
		body := map[string]interface{}{
			"type":       "Offer",
			"item":       "Impersonated sofa",
			"email":      email,
			"groupid":    groupID,
			"collection": collection,
		}
		bodyBytes, _ := json.Marshal(body)
		req := httptest.NewRequest("PUT", "/api/message", bytes.NewBuffer(bodyBytes))
		req.Header.Set("Content-Type", "application/json")
		resp, err := getApp().Test(req)
		assert.NoError(t, err)
		assert.Equal(t, 401, resp.StatusCode, "logged-out PUT with an existing email must be refused (%s)", collection)
	}

	var msgCount int64
	db.Table("messages").Where("fromuser = ?", existingUID).Count(&msgCount)
	assert.Equal(t, int64(0), msgCount, "no message may be created for the existing member")

	var groupCount int64
	db.Table("messages_groups").Where("groupid = ?", groupID).Count(&groupCount)
	assert.Equal(t, int64(0), groupCount, "nothing may be posted to the group on the member's behalf")
}

func TestPutMessageNewEmailGetsJWT(t *testing.T) {
	// For a brand-new email, PutMessage should create a user and return a JWT.
	prefix := uniquePrefix("msgmod_newjwt")

	groupID := CreateTestGroup(t, prefix)
	email := prefix + "_brand_new@test.com"

	body := map[string]interface{}{
		"type":    "Offer",
		"subject": "Test offer",
		"item":    "Test item",
		"email":   email,
		"groupid": groupID,
	}
	bodyBytes, _ := json.Marshal(body)
	req := httptest.NewRequest("PUT", "/api/message", bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	assert.Equal(t, float64(0), result["ret"])

	// New user SHOULD get a JWT.
	_, hasJWT := result["jwt"]
	assert.True(t, hasJWT, "Response should contain JWT for new user")
}

// --- Test: BackToPending ---

func TestPostMessageBackToPending(t *testing.T) {
	prefix := uniquePrefix("msgmod_btp")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, posterID, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	// Create and approve a message first.
	msgID := createPendingMessage(t, posterID, groupID, prefix)
	db.Exec("UPDATE messages_groups SET collection = 'Approved', approvedby = ?, approvedat = NOW() WHERE msgid = ?",
		modID, msgID)

	// Verify it's Approved.
	var collection string
	db.Raw("SELECT collection FROM messages_groups WHERE msgid = ? AND groupid = ?", msgID, groupID).Scan(&collection)
	assert.Equal(t, "Approved", collection)

	// Now send BackToPending.
	body := map[string]interface{}{
		"id":     msgID,
		"action": "BackToPending",
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message?jwt=%s", modToken)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	assert.Equal(t, float64(0), result["ret"])

	// Verify collection changed back to Pending.
	db.Raw("SELECT collection FROM messages_groups WHERE msgid = ? AND groupid = ?", msgID, groupID).Scan(&collection)
	assert.Equal(t, "Pending", collection)

	// Verify approvedby cleared.
	var approvedby *uint64
	db.Raw("SELECT approvedby FROM messages_groups WHERE msgid = ? AND groupid = ?", msgID, groupID).Scan(&approvedby)
	assert.Nil(t, approvedby)

	// Verify this group's copy is held by the mod before moving to Pending.
	var heldby uint64
	db.Raw("SELECT COALESCE(heldby, 0) FROM messages_groups WHERE msgid = ? AND groupid = ?", msgID, groupID).Scan(&heldby)
	assert.Equal(t, modID, heldby, "BackToPending should set heldby to the mod on this group's copy")

	// Verify a log entry was created.
	var logCount int64
	db.Raw("SELECT COUNT(*) FROM logs WHERE type = ? AND subtype = ? AND msgid = ? AND byuser = ?",
		log.LOG_TYPE_MESSAGE, log.LOG_SUBTYPE_HOLD, msgID, modID).Scan(&logCount)
	assert.Equal(t, int64(1), logCount, "BackToPending should create a Hold log entry")

	// Verify push_notify_group_mods background task was queued.
	var pushTaskCount int64
	db.Raw("SELECT COUNT(*) FROM background_tasks WHERE task_type = ? AND processed_at IS NULL AND data LIKE ?",
		queue.TaskPushNotifyGroupMods, fmt.Sprintf("%%group_id%%%d%%", groupID)).Scan(&pushTaskCount)
	assert.GreaterOrEqual(t, pushTaskCount, int64(1), "BackToPending should queue push_notify_group_mods task")
}

func TestPostMessageBackToPendingNotMod(t *testing.T) {
	prefix := uniquePrefix("msgmod_btp_nm")

	groupID := CreateTestGroup(t, prefix)
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	regularID := CreateTestUser(t, prefix+"_regular", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, posterID, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, regularID, groupID, utils.ROLE_MEMBER)
	_, regularToken := CreateTestSession(t, regularID)

	msgID := createPendingMessage(t, posterID, groupID, prefix)
	db := database.DBConn
	db.Exec("UPDATE messages_groups SET collection = 'Approved' WHERE msgid = ?", msgID)

	body := map[string]interface{}{
		"id":     msgID,
		"action": "BackToPending",
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message?jwt=%s", regularToken)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 403, resp.StatusCode)

	// Verify collection unchanged.
	var collection string
	db.Raw("SELECT collection FROM messages_groups WHERE msgid = ? AND groupid = ?", msgID, groupID).Scan(&collection)
	assert.Equal(t, "Approved", collection)
}

// TestApproveCrossPostOnlyAffectsOneGroup verifies that approving a cross-posted message
// with a specific groupid only approves for that group, leaving other groups Pending.
func TestApproveCrossPostOnlyAffectsOneGroup(t *testing.T) {
	prefix := uniquePrefix("msgmod_xpost")
	db := database.DBConn

	group1ID := CreateTestGroup(t, prefix+"_g1")
	group2ID := CreateTestGroup(t, prefix+"_g2")
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, posterID, group1ID, utils.ROLE_MEMBER)
	CreateTestMembership(t, posterID, group2ID, utils.ROLE_MEMBER)
	CreateTestMembership(t, modID, group1ID, utils.ROLE_MODERATOR)
	CreateTestMembership(t, modID, group2ID, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	// Create message pending on both groups (cross-post).
	msgID := createPendingMessage(t, posterID, group1ID, prefix)
	db.Exec("INSERT INTO messages_groups (msgid, groupid, arrival, collection, autoreposts) VALUES (?, ?, NOW(), 'Pending', 0)",
		msgID, group2ID)

	// Approve only for group1.
	body := map[string]interface{}{
		"id":      msgID,
		"action":  "Approve",
		"groupid": group1ID,
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message?jwt=%s", modToken)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	require.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// Group1 should be Approved.
	var collection1 string
	db.Raw("SELECT collection FROM messages_groups WHERE msgid = ? AND groupid = ?", msgID, group1ID).Scan(&collection1)
	assert.Equal(t, "Approved", collection1)

	// Group2 should still be Pending.
	var collection2 string
	db.Raw("SELECT collection FROM messages_groups WHERE msgid = ? AND groupid = ?", msgID, group2ID).Scan(&collection2)
	assert.Equal(t, "Pending", collection2)
}

func TestPostMessageNotLoggedIn(t *testing.T) {
	body := map[string]interface{}{"id": 1, "action": "Promise"}
	bodyBytes, _ := json.Marshal(body)
	req := httptest.NewRequest("POST", "/api/message", bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req)
	assert.Equal(t, 401, resp.StatusCode)
}

func TestPostMessageNoID(t *testing.T) {
	prefix := uniquePrefix("msgw_noid")
	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)

	body := map[string]interface{}{"action": "Promise"}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message?jwt=%s", token)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 400, resp.StatusCode)
}

func TestPostMessageUnknownAction(t *testing.T) {
	prefix := uniquePrefix("msgw_unk")
	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)

	body := map[string]interface{}{"id": 1, "action": "Bogus"}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message?jwt=%s", token)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 400, resp.StatusCode)
}

func TestPostMessagePromise(t *testing.T) {
	prefix := uniquePrefix("msgw_promise")
	db := database.DBConn

	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	_, ownerToken := CreateTestSession(t, ownerID)
	otherID := CreateTestUser(t, prefix+"_other", utils.SYSTEMROLE_USER)
	groupID := CreateTestGroup(t, prefix)
	msgID := CreateTestMessage(t, ownerID, groupID, prefix+" offer item", 52.5, -1.8)

	// Create a chat room between the users for the system message.
	CreateTestChatRoom(t, ownerID, &otherID, nil, "User2User")

	// Promise the item to the other user.
	body := map[string]interface{}{
		"id":     msgID,
		"action": "Promise",
		"userid": otherID,
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message?jwt=%s", ownerToken)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	assert.Equal(t, float64(0), result["ret"])

	// Verify promise recorded in DB.
	var count int64
	db.Raw("SELECT COUNT(*) FROM messages_promises WHERE msgid = ? AND userid = ?", msgID, otherID).Scan(&count)
	assert.Equal(t, int64(1), count)

	// Verify chat message created.
	var chatMsgCount int64
	db.Raw("SELECT COUNT(*) FROM chat_messages WHERE refmsgid = ? AND type = 'Promised'", msgID).Scan(&chatMsgCount)
	assert.Equal(t, int64(1), chatMsgCount)
}

func TestPostMessagePromiseNotYourMessage(t *testing.T) {
	prefix := uniquePrefix("msgw_prm_notmine")

	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	otherID := CreateTestUser(t, prefix+"_other", utils.SYSTEMROLE_USER)
	_, otherToken := CreateTestSession(t, otherID)
	groupID := CreateTestGroup(t, prefix)
	msgID := CreateTestMessage(t, ownerID, groupID, prefix+" offer item", 52.5, -1.8)

	body := map[string]interface{}{
		"id":     msgID,
		"action": "Promise",
		"userid": otherID,
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message?jwt=%s", otherToken)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 403, resp.StatusCode)
}

func TestPostMessagePromiseMessageNotFound(t *testing.T) {
	prefix := uniquePrefix("msgw_prm_nf")

	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)

	body := map[string]interface{}{
		"id":     999999999,
		"action": "Promise",
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message?jwt=%s", token)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 404, resp.StatusCode)
}

func TestPostMessageRenege(t *testing.T) {
	prefix := uniquePrefix("msgw_renege")
	db := database.DBConn

	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	_, ownerToken := CreateTestSession(t, ownerID)
	otherID := CreateTestUser(t, prefix+"_other", utils.SYSTEMROLE_USER)
	groupID := CreateTestGroup(t, prefix)
	msgID := CreateTestMessage(t, ownerID, groupID, prefix+" offer item", 52.5, -1.8)

	// Create a chat room and a promise first.
	CreateTestChatRoom(t, ownerID, &otherID, nil, "User2User")
	db.Exec("REPLACE INTO messages_promises (msgid, userid) VALUES (?, ?)", msgID, otherID)

	// Renege on the promise.
	body := map[string]interface{}{
		"id":     msgID,
		"action": "Renege",
		"userid": otherID,
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message?jwt=%s", ownerToken)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// Verify promise deleted.
	var promiseCount int64
	db.Raw("SELECT COUNT(*) FROM messages_promises WHERE msgid = ? AND userid = ?", msgID, otherID).Scan(&promiseCount)
	assert.Equal(t, int64(0), promiseCount)

	// Verify renege recorded.
	var renegeCount int64
	db.Raw("SELECT COUNT(*) FROM messages_reneged WHERE msgid = ? AND userid = ?", msgID, otherID).Scan(&renegeCount)
	assert.Equal(t, int64(1), renegeCount)

	// Verify chat message created.
	var chatMsgCount int64
	db.Raw("SELECT COUNT(*) FROM chat_messages WHERE refmsgid = ? AND type = 'Reneged'", msgID).Scan(&chatMsgCount)
	assert.Equal(t, int64(1), chatMsgCount)
}

func TestPostMessageOutcomeIntended(t *testing.T) {
	prefix := uniquePrefix("msgw_intended")
	db := database.DBConn

	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)
	groupID := CreateTestGroup(t, prefix)
	msgID := CreateTestMessage(t, userID, groupID, prefix+" offer item", 52.5, -1.8)

	body := map[string]interface{}{
		"id":      msgID,
		"action":  "OutcomeIntended",
		"outcome": "Taken",
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message?jwt=%s", token)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// Verify intended outcome recorded.
	var outcome string
	db.Raw("SELECT outcome FROM messages_outcomes_intended WHERE msgid = ?", msgID).Scan(&outcome)
	assert.Equal(t, "Taken", outcome)
}

// TestPostMessageOutcomeIntendedRepost verifies that "Repost" is a valid
// intended outcome. The frontend sends this when a user clicks the repost
// link from the notification email.
func TestPostMessageOutcomeIntendedRepost(t *testing.T) {
	prefix := uniquePrefix("msgw_int_rep")
	db := database.DBConn

	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)
	groupID := CreateTestGroup(t, prefix)
	msgID := CreateTestMessage(t, userID, groupID, prefix+" offer item", 52.5, -1.8)

	body := map[string]interface{}{
		"id":      msgID,
		"action":  "OutcomeIntended",
		"outcome": "Repost",
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message?jwt=%s", token)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// Verify intended outcome recorded.
	var outcome string
	db.Raw("SELECT outcome FROM messages_outcomes_intended WHERE msgid = ?", msgID).Scan(&outcome)
	assert.Equal(t, "Repost", outcome)
}

func TestPostMessageOutcomeIntendedInvalid(t *testing.T) {
	prefix := uniquePrefix("msgw_int_inv")

	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)
	groupID := CreateTestGroup(t, prefix)
	msgID := CreateTestMessage(t, userID, groupID, prefix+" offer item", 52.5, -1.8)

	body := map[string]interface{}{
		"id":      msgID,
		"action":  "OutcomeIntended",
		"outcome": "Invalid",
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message?jwt=%s", token)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 400, resp.StatusCode)
}

func TestPostMessageOutcome(t *testing.T) {
	prefix := uniquePrefix("msgw_outcome")
	db := database.DBConn

	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)
	groupID := CreateTestGroup(t, prefix)
	msgID := CreateTestMessage(t, userID, groupID, prefix+" offer item", 52.5, -1.8)

	happiness := "Happy"
	comment := "Great transaction"
	body := map[string]interface{}{
		"id":        msgID,
		"action":    "Outcome",
		"outcome":   "Taken",
		"happiness": happiness,
		"comment":   comment,
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message?jwt=%s", token)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// Verify outcome recorded.
	var dbOutcome string
	var dbHappiness string
	var dbComments string
	db.Raw("SELECT outcome, happiness, comments FROM messages_outcomes WHERE msgid = ?", msgID).Row().Scan(&dbOutcome, &dbHappiness, &dbComments)
	assert.Equal(t, "Taken", dbOutcome)
	assert.Equal(t, "Happy", dbHappiness)
	assert.Equal(t, "Great transaction", dbComments)
}

func TestPostMessageOutcomeDuplicate(t *testing.T) {
	prefix := uniquePrefix("msgw_out_dup")
	db := database.DBConn

	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)
	groupID := CreateTestGroup(t, prefix)
	msgID := CreateTestMessage(t, userID, groupID, prefix+" offer item", 52.5, -1.8)

	// Insert an existing outcome.
	db.Exec("INSERT INTO messages_outcomes (msgid, outcome) VALUES (?, 'Taken')", msgID)

	body := map[string]interface{}{
		"id":      msgID,
		"action":  "Outcome",
		"outcome": "Withdrawn",
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message?jwt=%s", token)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 409, resp.StatusCode)
}

// Regression: a message with multiple rows in messages_outcomes (Expired left
// by the deadline-expiry batch plus Withdrawn "Auto-expired" left by the
// spatial-index expiry batch, which historically appended instead of
// replacing) must still allow the owner to mark Taken — the user-visible
// failure that took the owner to the "something went wrong" page.
func TestPostMessageOutcomeAllowsTakenOverExpiredPlusAutoWithdrawn(t *testing.T) {
	prefix := uniquePrefix("msgw_out_dup_expauto")
	db := database.DBConn

	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)
	groupID := CreateTestGroup(t, prefix)
	msgID := CreateTestMessage(t, userID, groupID, prefix+" offer item", 52.5, -1.8)

	// Stale duplicate rows from before the batch fix: same shape as the prod
	// data that produced the 409.
	db.Exec("INSERT INTO messages_outcomes (msgid, outcome, comments) VALUES (?, 'Expired', 'Reached deadline')", msgID)
	db.Exec("INSERT INTO messages_outcomes (msgid, outcome, comments) VALUES (?, 'Withdrawn', 'Auto-expired')", msgID)

	body := map[string]interface{}{
		"id":      msgID,
		"action":  "Outcome",
		"outcome": "Taken",
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message?jwt=%s", token)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode, "owner must be able to mark Taken even when stale duplicate auto-expiry rows exist")

	// Existing rows replaced with a single Taken row.
	var count int64
	db.Raw("SELECT COUNT(*) FROM messages_outcomes WHERE msgid = ?", msgID).Scan(&count)
	assert.Equal(t, int64(1), count, "stale outcome rows should be replaced, not stacked")
	var dbOutcome string
	db.Raw("SELECT outcome FROM messages_outcomes WHERE msgid = ?", msgID).Scan(&dbOutcome)
	assert.Equal(t, "Taken", dbOutcome)
}

// The owner clicks a chase-up-email "Taken" link after the spatial-index
// expiry batch has already auto-withdrawn the post. The Auto-expired
// Withdrawn row is system-generated, so the deliberate user action should
// override it.
func TestPostMessageOutcomeAllowsTakenOverAutoExpiredWithdrawn(t *testing.T) {
	prefix := uniquePrefix("msgw_out_autoexp")
	db := database.DBConn

	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)
	groupID := CreateTestGroup(t, prefix)
	msgID := CreateTestMessage(t, userID, groupID, prefix+" offer item", 52.5, -1.8)

	db.Exec("INSERT INTO messages_outcomes (msgid, outcome, comments) VALUES (?, 'Withdrawn', 'Auto-expired')", msgID)

	body := map[string]interface{}{
		"id":      msgID,
		"action":  "Outcome",
		"outcome": "Taken",
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message?jwt=%s", token)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode, "owner clicking Taken from an earlier chase-up after auto-expiry must succeed")

	var count int64
	db.Raw("SELECT COUNT(*) FROM messages_outcomes WHERE msgid = ?", msgID).Scan(&count)
	assert.Equal(t, int64(1), count)
	var dbOutcome string
	db.Raw("SELECT outcome FROM messages_outcomes WHERE msgid = ?", msgID).Scan(&dbOutcome)
	assert.Equal(t, "Taken", dbOutcome)
}

// Real Withdrawn (no Auto-expired marker, no Expired sibling) is still a
// genuine conflict — the user already deliberately withdrew the post.
func TestPostMessageOutcomeRejectsTakenOverRealWithdrawn(t *testing.T) {
	prefix := uniquePrefix("msgw_out_dup_realw")
	db := database.DBConn

	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)
	groupID := CreateTestGroup(t, prefix)
	msgID := CreateTestMessage(t, userID, groupID, prefix+" offer item", 52.5, -1.8)

	db.Exec("INSERT INTO messages_outcomes (msgid, outcome) VALUES (?, 'Withdrawn')", msgID)

	body := map[string]interface{}{
		"id":      msgID,
		"action":  "Outcome",
		"outcome": "Taken",
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message?jwt=%s", token)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 409, resp.StatusCode)
}

func TestPostMessageOutcomeMessageNotFound(t *testing.T) {
	prefix := uniquePrefix("msgw_out_nf")

	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)

	body := map[string]interface{}{
		"id":      999999999,
		"action":  "Outcome",
		"outcome": "Taken",
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message?jwt=%s", token)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 404, resp.StatusCode)
}

func TestPostMessageAddBy(t *testing.T) {
	prefix := uniquePrefix("msgw_addby")
	db := database.DBConn

	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	_, ownerToken := CreateTestSession(t, ownerID)
	takerID := CreateTestUser(t, prefix+"_taker", utils.SYSTEMROLE_USER)
	groupID := CreateTestGroup(t, prefix)
	msgID := CreateTestMessage(t, ownerID, groupID, prefix+" offer item", 52.5, -1.8)

	// Set initial availability.
	db.Exec("UPDATE messages SET availableinitially = 5, availablenow = 5 WHERE id = ?", msgID)

	body := map[string]interface{}{
		"id":     msgID,
		"action": "AddBy",
		"userid": takerID,
		"count":  2,
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message?jwt=%s", ownerToken)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// Verify messages_by entry.
	var byCount int
	db.Raw("SELECT count FROM messages_by WHERE msgid = ? AND userid = ?", msgID, takerID).Scan(&byCount)
	assert.Equal(t, 2, byCount)

	// Verify available count reduced.
	var availNow int
	db.Raw("SELECT availablenow FROM messages WHERE id = ?", msgID).Scan(&availNow)
	assert.Equal(t, 3, availNow)
}

// The chase-up email link records an intended Taken outcome as soon as the page opens, so
// that a member who walks away is assumed to have meant it. A member who then saves with
// some left has finished, and their post stays up: the intended outcome must go, or the
// chase-up batch closes the whole post as Taken 31 minutes later.
func TestPostMessageAddByClearsTheIntendedTakenOutcome(t *testing.T) {
	prefix := uniquePrefix("msgw_addby_intended")
	db := database.DBConn

	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	_, ownerToken := CreateTestSession(t, ownerID)
	takerID := CreateTestUser(t, prefix+"_taker", utils.SYSTEMROLE_USER)
	groupID := CreateTestGroup(t, prefix)
	msgID := CreateTestMessage(t, ownerID, groupID, prefix+" offer item", 52.5, -1.8)

	db.Exec("UPDATE messages SET availableinitially = 3, availablenow = 3 WHERE id = ?", msgID)
	db.Exec("INSERT INTO messages_outcomes_intended (msgid, outcome) VALUES (?, 'Taken')", msgID)

	body := map[string]interface{}{
		"id":     msgID,
		"action": "AddBy",
		"userid": takerID,
	}
	bodyBytes, _ := json.Marshal(body)
	req := httptest.NewRequest("POST", fmt.Sprintf("/api/message?jwt=%s", ownerToken), bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var intended int64
	db.Raw("SELECT COUNT(*) FROM messages_outcomes_intended WHERE msgid = ?", msgID).Scan(&intended)
	assert.Equal(t, int64(0), intended, "a partial save must not leave an intended Taken outcome for the batch to apply")
}

// When a counted take leaves nothing, the member goes on to mark the post Taken. If that
// call fails, the intended outcome must still be there for the chase-up batch to apply.
func TestPostMessageAddByWithNoneLeftKeepsTheIntendedTakenOutcome(t *testing.T) {
	prefix := uniquePrefix("msgw_addby_noneleft")
	db := database.DBConn

	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	_, ownerToken := CreateTestSession(t, ownerID)
	takerID := CreateTestUser(t, prefix+"_taker", utils.SYSTEMROLE_USER)
	groupID := CreateTestGroup(t, prefix)
	msgID := CreateTestMessage(t, ownerID, groupID, prefix+" offer item", 52.5, -1.8)

	db.Exec("UPDATE messages SET availableinitially = 2, availablenow = 2 WHERE id = ?", msgID)
	db.Exec("INSERT INTO messages_outcomes_intended (msgid, outcome) VALUES (?, 'Taken')", msgID)

	body := map[string]interface{}{
		"id":     msgID,
		"action": "AddBy",
		"userid": takerID,
		"count":  2,
	}
	bodyBytes, _ := json.Marshal(body)
	req := httptest.NewRequest("POST", fmt.Sprintf("/api/message?jwt=%s", ownerToken), bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var intended int64
	db.Raw("SELECT COUNT(*) FROM messages_outcomes_intended WHERE msgid = ?", msgID).Scan(&intended)
	assert.Equal(t, int64(1), intended, "taking the last items leaves the intent for the Outcome call to clear")
}

// An ordinary post no longer asks how many each person took, so AddBy arrives with no
// count. Recording a taker must not invent one: the old default of 1 decremented
// availablenow per taker, which drifted away from reality one person at a time and was
// invisible because the badge stopped showing the number.
func TestPostMessageAddByWithoutCountLeavesTheNumberAlone(t *testing.T) {
	prefix := uniquePrefix("msgw_addby_nocount")
	db := database.DBConn

	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	_, ownerToken := CreateTestSession(t, ownerID)
	takerID := CreateTestUser(t, prefix+"_taker", utils.SYSTEMROLE_USER)
	groupID := CreateTestGroup(t, prefix)
	msgID := CreateTestMessage(t, ownerID, groupID, prefix+" offer item", 52.5, -1.8)

	db.Exec("UPDATE messages SET availableinitially = 5, availablenow = 5 WHERE id = ?", msgID)

	body := map[string]interface{}{
		"id":     msgID,
		"action": "AddBy",
		"userid": takerID,
	}
	bodyBytes, _ := json.Marshal(body)
	req := httptest.NewRequest("POST", fmt.Sprintf("/api/message?jwt=%s", ownerToken), bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var availNow int
	db.Raw("SELECT availablenow FROM messages WHERE id = ?", msgID).Scan(&availNow)
	assert.Equal(t, 5, availNow, "an uncounted taker must not change the number left")

	var rows int
	db.Raw("SELECT COUNT(*) FROM messages_by WHERE msgid = ? AND userid = ?", msgID, takerID).Scan(&rows)
	assert.Equal(t, 1, rows, "the taker is still recorded")
}

// A post part-taken under the old flow carries a count somebody entered deliberately.
// Recording that person again without a count must not rewrite it to nothing.
func TestPostMessageAddByWithoutCountKeepsAnEarlierCount(t *testing.T) {
	prefix := uniquePrefix("msgw_addby_keep")
	db := database.DBConn

	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	_, ownerToken := CreateTestSession(t, ownerID)
	takerID := CreateTestUser(t, prefix+"_taker", utils.SYSTEMROLE_USER)
	groupID := CreateTestGroup(t, prefix)
	msgID := CreateTestMessage(t, ownerID, groupID, prefix+" offer item", 52.5, -1.8)

	db.Exec("UPDATE messages SET availableinitially = 5, availablenow = 3 WHERE id = ?", msgID)
	db.Exec("INSERT INTO messages_by (userid, msgid, count) VALUES (?, ?, 2)", takerID, msgID)

	body := map[string]interface{}{
		"id":     msgID,
		"action": "AddBy",
		"userid": takerID,
	}
	bodyBytes, _ := json.Marshal(body)
	req := httptest.NewRequest("POST", fmt.Sprintf("/api/message?jwt=%s", ownerToken), bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var byCount int
	db.Raw("SELECT count FROM messages_by WHERE msgid = ? AND userid = ?", msgID, takerID).Scan(&byCount)
	assert.Equal(t, 2, byCount, "a count entered under the old flow is left as it was")

	var availNow int
	db.Raw("SELECT availablenow FROM messages WHERE id = ?", msgID).Scan(&availNow)
	assert.Equal(t, 3, availNow, "and the number left is untouched")
}

func TestPostMessageAddByUpdate(t *testing.T) {
	prefix := uniquePrefix("msgw_addby_upd")
	db := database.DBConn

	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	_, ownerToken := CreateTestSession(t, ownerID)
	takerID := CreateTestUser(t, prefix+"_taker", utils.SYSTEMROLE_USER)
	groupID := CreateTestGroup(t, prefix)
	msgID := CreateTestMessage(t, ownerID, groupID, prefix+" offer item", 52.5, -1.8)

	// Set initial availability and add an existing entry.
	db.Exec("UPDATE messages SET availableinitially = 5, availablenow = 3 WHERE id = ?", msgID)
	db.Exec("INSERT INTO messages_by (userid, msgid, count) VALUES (?, ?, 2)", takerID, msgID)

	// Update the count to 3.
	body := map[string]interface{}{
		"id":     msgID,
		"action": "AddBy",
		"userid": takerID,
		"count":  3,
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message?jwt=%s", ownerToken)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// Verify updated count.
	var byCount int
	db.Raw("SELECT count FROM messages_by WHERE msgid = ? AND userid = ?", msgID, takerID).Scan(&byCount)
	assert.Equal(t, 3, byCount)

	// Old count was 2, restored to 5, then reduced by 3 = 2.
	var availNow int
	db.Raw("SELECT availablenow FROM messages WHERE id = ?", msgID).Scan(&availNow)
	assert.Equal(t, 2, availNow)
}

func TestPostMessageRemoveBy(t *testing.T) {
	prefix := uniquePrefix("msgw_rmby")
	db := database.DBConn

	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	_, ownerToken := CreateTestSession(t, ownerID)
	takerID := CreateTestUser(t, prefix+"_taker", utils.SYSTEMROLE_USER)
	groupID := CreateTestGroup(t, prefix)
	msgID := CreateTestMessage(t, ownerID, groupID, prefix+" offer item", 52.5, -1.8)

	// Set availability and add an entry.
	db.Exec("UPDATE messages SET availableinitially = 5, availablenow = 3 WHERE id = ?", msgID)
	db.Exec("INSERT INTO messages_by (userid, msgid, count) VALUES (?, ?, 2)", takerID, msgID)

	body := map[string]interface{}{
		"id":     msgID,
		"action": "RemoveBy",
		"userid": takerID,
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message?jwt=%s", ownerToken)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// Verify entry removed.
	var byCount int64
	db.Raw("SELECT COUNT(*) FROM messages_by WHERE msgid = ? AND userid = ?", msgID, takerID).Scan(&byCount)
	assert.Equal(t, int64(0), byCount)

	// Verify availability restored.
	var availNow int
	db.Raw("SELECT availablenow FROM messages WHERE id = ?", msgID).Scan(&availNow)
	assert.Equal(t, 5, availNow)
}

// Removing a taker is a member saving the takers list again, so, as with AddBy, it must not
// leave an intended Taken outcome behind for the chase-up batch to apply.
func TestPostMessageRemoveByClearsTheIntendedTakenOutcome(t *testing.T) {
	prefix := uniquePrefix("msgw_rmby_intended")
	db := database.DBConn

	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	_, ownerToken := CreateTestSession(t, ownerID)
	takerID := CreateTestUser(t, prefix+"_taker", utils.SYSTEMROLE_USER)
	groupID := CreateTestGroup(t, prefix)
	msgID := CreateTestMessage(t, ownerID, groupID, prefix+" offer item", 52.5, -1.8)

	db.Exec("UPDATE messages SET availableinitially = 5, availablenow = 3 WHERE id = ?", msgID)
	db.Exec("INSERT INTO messages_by (userid, msgid, count) VALUES (?, ?, 2)", takerID, msgID)
	db.Exec("INSERT INTO messages_outcomes_intended (msgid, outcome) VALUES (?, 'Taken')", msgID)

	body := map[string]interface{}{
		"id":     msgID,
		"action": "RemoveBy",
		"userid": takerID,
	}
	bodyBytes, _ := json.Marshal(body)
	req := httptest.NewRequest("POST", fmt.Sprintf("/api/message?jwt=%s", ownerToken), bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var intended int64
	db.Raw("SELECT COUNT(*) FROM messages_outcomes_intended WHERE msgid = ?", msgID).Scan(&intended)
	assert.Equal(t, int64(0), intended, "removing a taker must not leave an intended Taken outcome for the batch to apply")
}

func TestPostMessageOutcomeTakenOnWanted(t *testing.T) {
	prefix := uniquePrefix("msgw_tak_wnt")
	db := database.DBConn

	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)
	groupID := CreateTestGroup(t, prefix)
	msgID := CreateTestMessage(t, userID, groupID, prefix+" wanted item", 52.5, -1.8)

	// Change type to Wanted.
	db.Exec("UPDATE messages SET type = 'Wanted' WHERE id = ?", msgID)

	body := map[string]interface{}{
		"id":      msgID,
		"action":  "Outcome",
		"outcome": "Taken",
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message?jwt=%s", token)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 400, resp.StatusCode, "Taken outcome should be rejected on Wanted message")
}

func TestPostMessageOutcomeReceivedOnOffer(t *testing.T) {
	prefix := uniquePrefix("msgw_rcv_ofr")

	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)
	groupID := CreateTestGroup(t, prefix)
	msgID := CreateTestMessage(t, userID, groupID, prefix+" offer item", 52.5, -1.8)

	// Message is already Offer type from CreateTestMessage.
	body := map[string]interface{}{
		"id":      msgID,
		"action":  "Outcome",
		"outcome": "Received",
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message?jwt=%s", token)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 400, resp.StatusCode, "Received outcome should be rejected on Offer message")
}

func TestPostMessageAddByNotYourMessage(t *testing.T) {
	prefix := uniquePrefix("msgw_addby_ny")
	db := database.DBConn

	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	otherID := CreateTestUser(t, prefix+"_other", utils.SYSTEMROLE_USER)
	_, otherToken := CreateTestSession(t, otherID)
	groupID := CreateTestGroup(t, prefix)
	msgID := CreateTestMessage(t, ownerID, groupID, prefix+" offer item", 52.5, -1.8)

	db.Exec("UPDATE messages SET availableinitially = 5, availablenow = 5 WHERE id = ?", msgID)

	body := map[string]interface{}{
		"id":     msgID,
		"action": "AddBy",
		"userid": otherID,
		"count":  1,
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message?jwt=%s", otherToken)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 403, resp.StatusCode, "Non-owner should not be able to AddBy")
}

func TestPostMessageRemoveByNotYourMessage(t *testing.T) {
	prefix := uniquePrefix("msgw_rmby_ny")
	db := database.DBConn

	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	otherID := CreateTestUser(t, prefix+"_other", utils.SYSTEMROLE_USER)
	_, otherToken := CreateTestSession(t, otherID)
	groupID := CreateTestGroup(t, prefix)
	msgID := CreateTestMessage(t, ownerID, groupID, prefix+" offer item", 52.5, -1.8)

	db.Exec("UPDATE messages SET availableinitially = 5, availablenow = 3 WHERE id = ?", msgID)
	db.Exec("INSERT INTO messages_by (userid, msgid, count) VALUES (?, ?, 2)", otherID, msgID)

	body := map[string]interface{}{
		"id":     msgID,
		"action": "RemoveBy",
		"userid": otherID,
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message?jwt=%s", otherToken)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 403, resp.StatusCode, "Non-owner should not be able to RemoveBy")
}

func TestPostMessagePromiseRefusedWithoutChat(t *testing.T) {
	// Promising needs an existing chat between the poster and the person: nothing is recorded
	// and no chat is created for a stranger.
	prefix := uniquePrefix("msgw_prm_nochat")
	db := database.DBConn

	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	_, ownerToken := CreateTestSession(t, ownerID)
	otherID := CreateTestUser(t, prefix+"_other", utils.SYSTEMROLE_USER)
	groupID := CreateTestGroup(t, prefix)
	msgID := CreateTestMessage(t, ownerID, groupID, prefix+" offer item", 52.5, -1.8)

	bodyBytes, _ := json.Marshal(map[string]interface{}{"id": msgID, "action": "Promise", "userid": otherID})
	req := httptest.NewRequest("POST", fmt.Sprintf("/api/message?jwt=%s", ownerToken), bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 400, resp.StatusCode)

	var promises, chats int64
	db.Raw("SELECT COUNT(*) FROM messages_promises WHERE msgid = ? AND userid = ?", msgID, otherID).Scan(&promises)
	assert.Equal(t, int64(0), promises)
	db.Raw("SELECT COUNT(*) FROM chat_rooms WHERE (user1 = ? AND user2 = ?) OR (user1 = ? AND user2 = ?)",
		ownerID, otherID, otherID, ownerID).Scan(&chats)
	assert.Equal(t, int64(0), chats)
}

func TestPostMessagePromiseWithChatPostsPromisedMessage(t *testing.T) {
	// A chat about some other post is enough: the promise goes into that chat.
	prefix := uniquePrefix("msgw_prm_chat")
	db := database.DBConn

	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	_, ownerToken := CreateTestSession(t, ownerID)
	otherID := CreateTestUser(t, prefix+"_other", utils.SYSTEMROLE_USER)
	groupID := CreateTestGroup(t, prefix)
	msgID := CreateTestMessage(t, ownerID, groupID, prefix+" offer item", 52.5, -1.8)
	chatID := CreateTestChatRoom(t, ownerID, &otherID, nil, "User2User")

	bodyBytes, _ := json.Marshal(map[string]interface{}{"id": msgID, "action": "Promise", "userid": otherID})
	req := httptest.NewRequest("POST", fmt.Sprintf("/api/message?jwt=%s", ownerToken), bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var chatMsgCount int64
	db.Raw("SELECT COUNT(*) FROM chat_messages WHERE chatid = ? AND refmsgid = ? AND type = 'Promised'", chatID, msgID).Scan(&chatMsgCount)
	assert.Equal(t, int64(1), chatMsgCount)
}

func promiseNoticeTasks(msgID uint64) (count int64, promisee int64) {
	db := database.DBConn
	db.Raw("SELECT COUNT(*) FROM background_tasks WHERE task_type = 'message_promised' AND JSON_EXTRACT(data, '$.msgid') = ?", msgID).Scan(&count)
	db.Raw("SELECT COALESCE(MAX(JSON_EXTRACT(data, '$.userid')), -1) FROM background_tasks WHERE task_type = 'message_promised' AND JSON_EXTRACT(data, '$.msgid') = ?", msgID).Scan(&promisee)
	return
}

func postPromiseAction(t *testing.T, token string, body map[string]interface{}) {
	bodyBytes, _ := json.Marshal(body)
	req := httptest.NewRequest("POST", fmt.Sprintf("/api/message?jwt=%s", token), bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)
}

func TestPostMessagePromiseQueuesNoticeForOtherRepliers(t *testing.T) {
	prefix := uniquePrefix("msgw_prm_notice")

	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	_, ownerToken := CreateTestSession(t, ownerID)
	otherID := CreateTestUser(t, prefix+"_other", utils.SYSTEMROLE_USER)
	groupID := CreateTestGroup(t, prefix)
	msgID := CreateTestMessage(t, ownerID, groupID, prefix+" offer item", 52.5, -1.8)
	CreateTestChatRoom(t, ownerID, &otherID, nil, "User2User")

	postPromiseAction(t, ownerToken, map[string]interface{}{"id": msgID, "action": "Promise", "userid": otherID})

	count, promisee := promiseNoticeTasks(msgID)
	assert.Equal(t, int64(1), count, "a promise queues one task to tell the other repliers")
	assert.Equal(t, int64(otherID), promisee, "the task names the promisee so they are not told")
}

func TestPostMessageRenegeQueuesNoPromiseNotice(t *testing.T) {
	prefix := uniquePrefix("msgw_prm_cancel")

	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	_, ownerToken := CreateTestSession(t, ownerID)
	otherID := CreateTestUser(t, prefix+"_other", utils.SYSTEMROLE_USER)
	groupID := CreateTestGroup(t, prefix)
	msgID := CreateTestMessage(t, ownerID, groupID, prefix+" offer item", 52.5, -1.8)
	CreateTestChatRoom(t, ownerID, &otherID, nil, "User2User")

	postPromiseAction(t, ownerToken, map[string]interface{}{"id": msgID, "action": "Promise", "userid": otherID})
	postPromiseAction(t, ownerToken, map[string]interface{}{"id": msgID, "action": "Renege", "userid": otherID})

	count, _ := promiseNoticeTasks(msgID)
	assert.Equal(t, int64(1), count, "cancelling the promise queues nothing further")
}

func TestPostMessageOutcomeTakenWithUserRecordsBy(t *testing.T) {
	// H3: Outcome Taken/Received with userid should insert into messages_by.
	prefix := uniquePrefix("msgw_out_by")
	db := database.DBConn

	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)
	takerID := CreateTestUser(t, prefix+"_taker", utils.SYSTEMROLE_USER)
	groupID := CreateTestGroup(t, prefix)
	msgID := CreateTestMessage(t, userID, groupID, prefix+" offer item", 52.5, -1.8)

	// Set availability.
	db.Exec("UPDATE messages SET availableinitially = 3, availablenow = 3 WHERE id = ?", msgID)

	body := map[string]interface{}{
		"id":      msgID,
		"action":  "Outcome",
		"outcome": "Taken",
		"userid":  takerID,
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message?jwt=%s", token)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// Verify messages_by entry created with availablenow count.
	var byCount int
	db.Raw("SELECT count FROM messages_by WHERE msgid = ? AND userid = ?", msgID, takerID).Scan(&byCount)
	assert.Equal(t, 3, byCount, "messages_by should record availablenow count for the taker")
}

func TestPostMessageOutcomeMarksSpatialSuccessful(t *testing.T) {
	// When a message is marked Taken or Received, messages_spatial.successful
	// must be set to 1 so that:
	// - isochrone queries exclude it (they filter on successful = 0)
	// - dashboard heatmap includes it (it filters on successful = 1)
	// This is V1 parity with markSuccessfulInSpatial().
	prefix := uniquePrefix("msgw_out_sp")
	db := database.DBConn

	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)
	groupID := CreateTestGroup(t, prefix)
	msgID := CreateTestMessage(t, userID, groupID, prefix+" offer item", 52.5, -1.8)

	// CreateTestMessage sets successful=1 for convenience; reset to 0 to
	// simulate a real message that hasn't had an outcome yet.
	db.Exec("UPDATE messages_spatial SET successful = 0 WHERE msgid = ?", msgID)

	// Verify it really is 0 before the outcome.
	var beforeSuccessful int
	db.Raw("SELECT successful FROM messages_spatial WHERE msgid = ?", msgID).Scan(&beforeSuccessful)
	assert.Equal(t, 0, beforeSuccessful, "spatial successful should be 0 before outcome")

	body := map[string]interface{}{
		"id":      msgID,
		"action":  "Outcome",
		"outcome": "Taken",
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message?jwt=%s", token)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// Verify messages_spatial.successful was set to 1.
	var afterSuccessful int
	db.Raw("SELECT successful FROM messages_spatial WHERE msgid = ?", msgID).Scan(&afterSuccessful)
	assert.Equal(t, 1, afterSuccessful, "spatial successful should be 1 after Taken outcome")
}

func TestPostMessageOutcomeReceivedMarksSpatialSuccessful(t *testing.T) {
	// Same as above but for Received outcome on a Wanted message.
	prefix := uniquePrefix("msgw_out_sp_r")
	db := database.DBConn

	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)
	groupID := CreateTestGroup(t, prefix)

	// Create a Wanted message (need to insert directly since CreateTestMessage creates Offer).
	var locationID uint64
	db.Raw("SELECT id FROM locations LIMIT 1").Scan(&locationID)
	db.Exec("INSERT INTO messages (fromuser, subject, textbody, message, type, locationid, arrival) "+
		"VALUES (?, ?, 'Test message body', 'Test message body', 'Wanted', ?, NOW())",
		userID, prefix+" wanted item", locationID)
	var msgID uint64
	db.Raw("SELECT id FROM messages WHERE fromuser = ? AND subject = ? ORDER BY id DESC LIMIT 1",
		userID, prefix+" wanted item").Scan(&msgID)
	db.Exec("INSERT INTO messages_groups (msgid, groupid, arrival, collection, autoreposts) "+
		"VALUES (?, ?, NOW(), 'Approved', 0)", msgID, groupID)
	db.Exec(fmt.Sprintf("INSERT INTO messages_spatial (msgid, point, successful, groupid, arrival, msgtype) "+
		"VALUES (?, ST_GeomFromText(?, %d), 0, ?, NOW(), 'Wanted')", utils.SRID),
		msgID, fmt.Sprintf("POINT(%f %f)", -1.8, 52.5), groupID)

	body := map[string]interface{}{
		"id":      msgID,
		"action":  "Outcome",
		"outcome": "Received",
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message?jwt=%s", token)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// Verify messages_spatial.successful was set to 1.
	var afterSuccessful int
	db.Raw("SELECT successful FROM messages_spatial WHERE msgid = ?", msgID).Scan(&afterSuccessful)
	assert.Equal(t, 1, afterSuccessful, "spatial successful should be 1 after Received outcome")
}

func TestPostMessageOutcomeWithdrawnDoesNotMarkSpatialSuccessful(t *testing.T) {
	// Withdrawn should NOT set successful=1 — only Taken/Received are "successful".
	prefix := uniquePrefix("msgw_out_sp_w")
	db := database.DBConn

	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)
	groupID := CreateTestGroup(t, prefix)
	msgID := CreateTestMessage(t, userID, groupID, prefix+" offer item", 52.5, -1.8)

	// Reset spatial successful to 0.
	db.Exec("UPDATE messages_spatial SET successful = 0 WHERE msgid = ?", msgID)

	body := map[string]interface{}{
		"id":      msgID,
		"action":  "Outcome",
		"outcome": "Withdrawn",
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message?jwt=%s", token)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// Verify messages_spatial.successful is still 0.
	var afterSuccessful int
	db.Raw("SELECT successful FROM messages_spatial WHERE msgid = ?", msgID).Scan(&afterSuccessful)
	assert.Equal(t, 0, afterSuccessful, "spatial successful should remain 0 after Withdrawn outcome")
}

func TestPostMessageWithdrawnPending(t *testing.T) {
	// Withdrawn on a pending message should soft-delete it (V1 parity: Message::delete() uses
	// UPDATE messages SET deleted = NOW(), not a hard DELETE).  Soft delete allows a moderator
	// who already loaded the pending queue to still reject the message (see
	// TestPostMessageRejectAfterMemberWithdrawsPending).
	prefix := uniquePrefix("msgw_wdr_pnd")
	db := database.DBConn

	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)
	groupID := CreateTestGroup(t, prefix)
	msgID := CreateTestMessage(t, userID, groupID, prefix+" offer item", 52.5, -1.8)

	// Set the message as Pending on the group.
	db.Exec("UPDATE messages_groups SET collection = 'Pending' WHERE msgid = ? AND groupid = ?", msgID, groupID)

	body := map[string]interface{}{
		"id":      msgID,
		"action":  "Outcome",
		"outcome": "Withdrawn",
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message?jwt=%s", token)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	assert.Equal(t, true, result["deleted"], "Pending message should be flagged as deleted in the response")

	// Verify soft delete: messages row still present but with deleted timestamp.
	var msgDeleted *string
	db.Raw("SELECT deleted FROM messages WHERE id = ?", msgID).Scan(&msgDeleted)
	assert.NotNil(t, msgDeleted, "Message should be soft-deleted (deleted IS NOT NULL), not hard-deleted")

	// V1 parity: messages_groups.deleted must also be set to 1 so the orphaned
	// Pending row doesn't get picked up by AutoApproveService 48 hours later and
	// auto-approved as if the member never withdrew it.
	var mgDeleted int
	db.Raw("SELECT deleted FROM messages_groups WHERE msgid = ? AND groupid = ?", msgID, groupID).Scan(&mgDeleted)
	assert.Equal(t, 1, mgDeleted, "messages_groups.deleted must be 1 after withdrawing a pending message (V1 parity)")
}

func TestPostMessageWithdrawnPendingLogsDeleted(t *testing.T) {
	// V1 parity (Message::delete() logs SUBTYPE_DELETED per group): withdrawing a
	// still-pending post must leave a Message/Deleted audit-log entry.  Without it the
	// post silently vanishes from the mod pending queue while its "Posted"/Received log
	// remains, so mods see "logs say posted but there's no post and it's not in pending"
	// (Discourse #9703).
	prefix := uniquePrefix("msgw_wdr_log")
	db := database.DBConn

	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)
	groupID := CreateTestGroup(t, prefix)
	msgID := CreateTestMessage(t, userID, groupID, prefix+" offer item", 52.5, -1.8)

	// Set the message as Pending on the group.
	db.Exec("UPDATE messages_groups SET collection = 'Pending' WHERE msgid = ? AND groupid = ?", msgID, groupID)

	// Clean slate so the assertion only sees the log written by this withdrawal.
	db.Exec("DELETE FROM logs WHERE msgid = ? AND subtype = ?", msgID, "Deleted")

	body := map[string]interface{}{
		"id":      msgID,
		"action":  "Outcome",
		"outcome": "Withdrawn",
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message?jwt=%s", token)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// A Message/Deleted log must have been written for this group.
	var logCount int64
	db.Raw("SELECT COUNT(*) FROM logs WHERE msgid = ? AND groupid = ? AND type = ? AND subtype = ?",
		msgID, groupID, "Message", "Deleted").Scan(&logCount)
	assert.Equal(t, int64(1), logCount,
		"a Message/Deleted log must be written when a pending post is withdrawn (V1 parity, Discourse #9703)")

	// Attributed to the member: user = author, byuser = the actor who withdrew it,
	// text = "Withdrawn" so mods can tell it apart from a mod-initiated delete.
	var logUser, logByuser uint64
	var logText string
	db.Raw("SELECT `user`, byuser, COALESCE(text, '') FROM logs "+
		"WHERE msgid = ? AND groupid = ? AND type = ? AND subtype = ? LIMIT 1",
		msgID, groupID, "Message", "Deleted").Row().Scan(&logUser, &logByuser, &logText)
	assert.Equal(t, userID, logUser, "log.user should be the message author")
	assert.Equal(t, userID, logByuser, "log.byuser should be the member who withdrew the post")
	assert.Equal(t, "Withdrawn", logText, "log.text should note the withdrawal")
}

// A post live on its own group, with a copy still Pending on a group it rippled into,
// is withdrawn like any other live post: the outcome is recorded and the post stays.
// The rippled-in copy is retired with a per-group log, as Taken and Received already
// do. Before this the pending copy sent the request down the "still pending, so
// delete it" path and the whole post was soft-deleted (Discourse 10102).
func TestPostMessageWithdrawnWithRippledCopyPendingRecordsOutcome(t *testing.T) {
	prefix := uniquePrefix("msgw_wdr_rip")
	db := database.DBConn

	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)
	homeGroup := CreateTestGroup(t, prefix+"_home")
	nearbyGroup := CreateTestGroup(t, prefix+"_near")
	msgID := CreateTestMessage(t, userID, homeGroup, prefix+" offer item", 52.5, -1.8)

	db.Exec("INSERT INTO messages_groups (msgid, groupid, collection, arrival, msgtype, rippled_in) VALUES (?, ?, 'Pending', NOW(), 'Offer', 1)", msgID, nearbyGroup)
	db.Exec("DELETE FROM logs WHERE msgid = ?", msgID)

	body := map[string]interface{}{
		"id":      msgID,
		"action":  "Outcome",
		"outcome": "Withdrawn",
	}
	bodyBytes, _ := json.Marshal(body)
	req := httptest.NewRequest("POST", fmt.Sprintf("/api/message?jwt=%s", token), bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	assert.Nil(t, result["deleted"], "a live post is withdrawn, not deleted")

	var msgDeleted *string
	db.Raw("SELECT deleted FROM messages WHERE id = ?", msgID).Scan(&msgDeleted)
	assert.Nil(t, msgDeleted, "the post itself must not be soft-deleted")

	var outcome string
	db.Raw("SELECT outcome FROM messages_outcomes WHERE msgid = ?", msgID).Scan(&outcome)
	assert.Equal(t, "Withdrawn", outcome, "the outcome is recorded")

	var homeDeleted, nearbyDeleted int
	db.Raw("SELECT deleted FROM messages_groups WHERE msgid = ? AND groupid = ?", msgID, homeGroup).Scan(&homeDeleted)
	db.Raw("SELECT deleted FROM messages_groups WHERE msgid = ? AND groupid = ?", msgID, nearbyGroup).Scan(&nearbyDeleted)
	assert.Equal(t, 0, homeDeleted, "the home copy is left alone")
	assert.Equal(t, 1, nearbyDeleted, "the pending rippled-in copy is retired")

	var logCount int64
	db.Raw("SELECT COUNT(*) FROM logs WHERE msgid = ? AND groupid = ? AND type = 'Message' AND subtype = 'Deleted' AND text = 'Withdrawn'",
		msgID, nearbyGroup).Scan(&logCount)
	assert.Equal(t, int64(1), logCount, "retiring the rippled-in copy is logged on that group")
}

// A Pending row that is already soft-deleted is not "still pending". It must not turn a
// withdrawal of a live post into a soft-delete of the whole post.
func TestPostMessageWithdrawnIgnoresDeletedPendingRows(t *testing.T) {
	prefix := uniquePrefix("msgw_wdr_del")
	db := database.DBConn

	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)
	homeGroup := CreateTestGroup(t, prefix+"_home")
	otherGroup := CreateTestGroup(t, prefix+"_other")
	msgID := CreateTestMessage(t, userID, homeGroup, prefix+" offer item", 52.5, -1.8)

	db.Exec("INSERT INTO messages_groups (msgid, groupid, collection, arrival, msgtype, deleted) VALUES (?, ?, 'Pending', NOW(), 'Offer', 1)", msgID, otherGroup)

	body := map[string]interface{}{
		"id":      msgID,
		"action":  "Outcome",
		"outcome": "Withdrawn",
	}
	bodyBytes, _ := json.Marshal(body)
	req := httptest.NewRequest("POST", fmt.Sprintf("/api/message?jwt=%s", token), bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var msgDeleted *string
	db.Raw("SELECT deleted FROM messages WHERE id = ?", msgID).Scan(&msgDeleted)
	assert.Nil(t, msgDeleted, "a deleted pending row must not make the withdrawal delete the post")

	var outcome string
	db.Raw("SELECT outcome FROM messages_outcomes WHERE msgid = ?", msgID).Scan(&outcome)
	assert.Equal(t, "Withdrawn", outcome, "the outcome is recorded")
}

// Outcomes are facts about the whole post. A moderator whose only connection to the post
// is a copy that rippled into their group cannot record one; a moderator of the group it
// was posted on can.
func TestPostMessageOutcomeRefusedForRippledInModerator(t *testing.T) {
	prefix := uniquePrefix("msgw_out_rip")
	db := database.DBConn

	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	homeGroup := CreateTestGroup(t, prefix+"_home")
	nearbyGroup := CreateTestGroup(t, prefix+"_near")
	msgID := CreateTestMessage(t, posterID, homeGroup, prefix+" offer item", 52.5, -1.8)
	db.Exec("INSERT INTO messages_groups (msgid, groupid, collection, arrival, msgtype, rippled_in) VALUES (?, ?, 'Approved', NOW(), 'Offer', 1)", msgID, nearbyGroup)

	nearbyModID := CreateTestUser(t, prefix+"_nearmod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, nearbyModID, nearbyGroup, utils.ROLE_MODERATOR)
	_, nearbyToken := CreateTestSession(t, nearbyModID)

	homeModID := CreateTestUser(t, prefix+"_homemod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, homeModID, homeGroup, utils.ROLE_MODERATOR)
	_, homeToken := CreateTestSession(t, homeModID)

	post := func(token string) int {
		body := map[string]interface{}{
			"id":      msgID,
			"action":  "Outcome",
			"outcome": "Withdrawn",
		}
		bodyBytes, _ := json.Marshal(body)
		req := httptest.NewRequest("POST", fmt.Sprintf("/api/message?jwt=%s", token), bytes.NewBuffer(bodyBytes))
		req.Header.Set("Content-Type", "application/json")
		resp, err := getApp().Test(req)
		assert.NoError(t, err)
		return resp.StatusCode
	}

	assert.Equal(t, 403, post(nearbyToken), "a moderator of a rippled-in group cannot withdraw the post")
	assert.Equal(t, 200, post(homeToken), "a moderator of the home group can")
}

func TestPostMessageWithdrawnApproved(t *testing.T) {
	// Withdrawn on an approved message should record the outcome normally (not delete).
	prefix := uniquePrefix("msgw_wdr_app")
	db := database.DBConn

	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)
	groupID := CreateTestGroup(t, prefix)
	msgID := CreateTestMessage(t, userID, groupID, prefix+" offer item", 52.5, -1.8)

	// Message is already Approved by default from CreateTestMessage.
	body := map[string]interface{}{
		"id":      msgID,
		"action":  "Outcome",
		"outcome": "Withdrawn",
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message?jwt=%s", token)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// Verify outcome was recorded (not deleted).
	var dbOutcome string
	db.Raw("SELECT outcome FROM messages_outcomes WHERE msgid = ?", msgID).Scan(&dbOutcome)
	assert.Equal(t, "Withdrawn", dbOutcome)

	// Verify message still exists.
	var msgCount int64
	db.Raw("SELECT COUNT(*) FROM messages WHERE id = ?", msgID).Scan(&msgCount)
	assert.Equal(t, int64(1), msgCount, "Approved message should NOT be deleted")
}

func TestPostMessageOutcomeQueuesFreebieAlertsRemove(t *testing.T) {
	// When a message gets a Taken outcome, a freebie_alerts_remove background task should be queued.
	prefix := uniquePrefix("msgw_fa_rem")
	db := database.DBConn

	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)
	groupID := CreateTestGroup(t, prefix)
	msgID := CreateTestMessage(t, userID, groupID, prefix+" offer item", 52.5, -1.8)

	// Clean any pre-existing tasks for this message.
	db.Exec("DELETE FROM background_tasks WHERE task_type = 'freebie_alerts_remove' AND JSON_EXTRACT(data, '$.msgid') = ?", msgID)

	body := map[string]interface{}{
		"id":      msgID,
		"action":  "Outcome",
		"outcome": "Taken",
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message?jwt=%s", token)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// Verify freebie_alerts_remove task was queued.
	var taskCount int64
	db.Raw("SELECT COUNT(*) FROM background_tasks WHERE task_type = 'freebie_alerts_remove' AND JSON_EXTRACT(data, '$.msgid') = ?", msgID).Scan(&taskCount)
	assert.Equal(t, int64(1), taskCount, "freebie_alerts_remove task should be queued on Taken outcome")
}

func TestPostMessageOutcomeWithdrawnQueuesFreebieAlertsRemove(t *testing.T) {
	// Withdrawn outcomes should also queue freebie_alerts_remove.
	prefix := uniquePrefix("msgw_fa_rem_w")
	db := database.DBConn

	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)
	groupID := CreateTestGroup(t, prefix)
	msgID := CreateTestMessage(t, userID, groupID, prefix+" offer item", 52.5, -1.8)

	db.Exec("DELETE FROM background_tasks WHERE task_type = 'freebie_alerts_remove' AND JSON_EXTRACT(data, '$.msgid') = ?", msgID)

	body := map[string]interface{}{
		"id":      msgID,
		"action":  "Outcome",
		"outcome": "Withdrawn",
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message?jwt=%s", token)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var taskCount int64
	db.Raw("SELECT COUNT(*) FROM background_tasks WHERE task_type = 'freebie_alerts_remove' AND JSON_EXTRACT(data, '$.msgid') = ?", msgID).Scan(&taskCount)
	assert.Equal(t, int64(1), taskCount, "freebie_alerts_remove task should be queued on Withdrawn outcome")
}

func TestApproveMessageQueuesFreebieAlertsAdd(t *testing.T) {
	// Approving an Offer message should queue a freebie_alerts_add task.
	prefix := uniquePrefix("msgw_fa_add")
	db := database.DBConn

	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)
	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	groupID := CreateTestGroup(t, prefix)

	// Add mod as moderator of the group.
	db.Exec("INSERT INTO memberships (userid, groupid, role, collection) VALUES (?, ?, ?, 'Approved')", modID, groupID, utils.ROLE_MODERATOR)
	defer db.Exec("DELETE FROM memberships WHERE userid = ? AND groupid = ?", modID, groupID)

	// Create a pending Offer message.
	msgID := CreateTestMessage(t, userID, groupID, prefix+" offer item", 52.5, -1.8)
	db.Exec("UPDATE messages_groups SET collection = 'Pending' WHERE msgid = ? AND groupid = ?", msgID, groupID)

	db.Exec("DELETE FROM background_tasks WHERE task_type = 'freebie_alerts_add' AND JSON_EXTRACT(data, '$.msgid') = ?", msgID)

	body := map[string]interface{}{
		"id":     msgID,
		"action": "Approve",
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message?jwt=%s", modToken)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var taskCount int64
	db.Raw("SELECT COUNT(*) FROM background_tasks WHERE task_type = 'freebie_alerts_add' AND JSON_EXTRACT(data, '$.msgid') = ?", msgID).Scan(&taskCount)
	assert.Equal(t, int64(1), taskCount, "freebie_alerts_add task should be queued when Offer is approved")
}

func TestApproveMessageClearanceDoesNotQueueFreebieAlertsAdd(t *testing.T) {
	// Approving a clearance (bulk-offer) Offer must NOT queue a freebie_alerts_add task —
	// the concierge manages those posts and freebiealerts.app is not the right channel.
	prefix := uniquePrefix("msgw_fa_clr")
	db := database.DBConn

	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)
	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	groupID := CreateTestGroup(t, prefix)

	// Add mod as moderator of the group.
	db.Exec("INSERT INTO memberships (userid, groupid, role, collection) VALUES (?, ?, ?, 'Approved')", modID, groupID, utils.ROLE_MODERATOR)
	defer db.Exec("DELETE FROM memberships WHERE userid = ? AND groupid = ?", modID, groupID)

	// Create a pending Offer and mark it as a clearance via messages_bulk_items.
	msgID := CreateTestMessage(t, userID, groupID, prefix+" clearance offer", 52.5, -1.8)
	db.Exec("UPDATE messages_groups SET collection = 'Pending' WHERE msgid = ? AND groupid = ?", msgID, groupID)
	db.Exec("INSERT INTO messages_bulk_items (msgid, position, name, quantity, `condition`) VALUES (?, 0, 'Office desk', 1, 'Good')", msgID)
	defer db.Exec("DELETE FROM messages_bulk_items WHERE msgid = ?", msgID)

	// Clean any pre-existing freebie_alerts_add tasks for this message.
	db.Exec("DELETE FROM background_tasks WHERE task_type = 'freebie_alerts_add' AND JSON_EXTRACT(data, '$.msgid') = ?", msgID)

	body := map[string]interface{}{
		"id":     msgID,
		"action": "Approve",
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message?jwt=%s", modToken)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var taskCount int64
	db.Raw("SELECT COUNT(*) FROM background_tasks WHERE task_type = 'freebie_alerts_add' AND JSON_EXTRACT(data, '$.msgid') = ?", msgID).Scan(&taskCount)
	assert.Equal(t, int64(0), taskCount, "freebie_alerts_add must NOT be queued when the approved Offer is a clearance")
}

func TestDeleteMessageQueuesFreebieAlertsRemove(t *testing.T) {
	// User-deleting a message should queue freebie_alerts_remove.
	prefix := uniquePrefix("msgw_fa_del")
	db := database.DBConn

	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)
	groupID := CreateTestGroup(t, prefix)
	msgID := CreateTestMessage(t, userID, groupID, prefix+" offer item", 52.5, -1.8)

	db.Exec("DELETE FROM background_tasks WHERE task_type = 'freebie_alerts_remove' AND JSON_EXTRACT(data, '$.msgid') = ?", msgID)

	url := fmt.Sprintf("/api/message/%d?jwt=%s", msgID, token)
	req := httptest.NewRequest("DELETE", url, nil)
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var taskCount int64
	db.Raw("SELECT COUNT(*) FROM background_tasks WHERE task_type = 'freebie_alerts_remove' AND JSON_EXTRACT(data, '$.msgid') = ?", msgID).Scan(&taskCount)
	assert.Equal(t, int64(1), taskCount, "freebie_alerts_remove task should be queued when message is deleted")
}

func TestPostMessageView(t *testing.T) {
	prefix := uniquePrefix("msgw_view")
	db := database.DBConn

	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)
	groupID := CreateTestGroup(t, prefix)
	msgID := CreateTestMessage(t, userID, groupID, prefix+" offer item", 52.5, -1.8)

	body := map[string]interface{}{
		"id":     msgID,
		"action": "View",
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message?jwt=%s", token)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// Verify view recorded.
	var viewCount int64
	db.Raw("SELECT COUNT(*) FROM messages_likes WHERE msgid = ? AND userid = ? AND type = 'View'", msgID, userID).Scan(&viewCount)
	assert.Equal(t, int64(1), viewCount)
}

func TestPostMessageViewDedup(t *testing.T) {
	prefix := uniquePrefix("msgw_view_dup")
	db := database.DBConn

	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)
	groupID := CreateTestGroup(t, prefix)
	msgID := CreateTestMessage(t, userID, groupID, prefix+" offer item", 52.5, -1.8)

	// Insert a recent view.
	db.Exec("INSERT INTO messages_likes (msgid, userid, type) VALUES (?, ?, 'View')", msgID, userID)

	// View again - should be de-duplicated (count stays at 1).
	body := map[string]interface{}{
		"id":     msgID,
		"action": "View",
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message?jwt=%s", token)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// Should still be just 1 view (de-duplicated within 30 min).
	var viewCount int
	db.Raw("SELECT count FROM messages_likes WHERE msgid = ? AND userid = ? AND type = 'View'", msgID, userID).Scan(&viewCount)
	assert.Equal(t, 1, viewCount)
}

// TestMessagePageviewSemantics verifies the pageview flag distinguishes a genuine
// page-open (handleView => 1) from a list-scroll impression (MarkSeen => 0), that a
// scroll-then-open is upgraded to 1, and that an open-then-scroll is never downgraded.
func TestMessagePageviewSemantics(t *testing.T) {
	db := database.DBConn

	// Returns (exists, pageview) where pageview is -1 for NULL (legacy/unknown).
	getPageview := func(msgID, userID uint64) (bool, int) {
		var cnt int
		db.Raw("SELECT COUNT(*) FROM messages_likes WHERE msgid = ? AND userid = ? AND type = 'View'", msgID, userID).Scan(&cnt)
		if cnt == 0 {
			return false, -1
		}
		var pv int
		db.Raw("SELECT COALESCE(pageview, -1) FROM messages_likes WHERE msgid = ? AND userid = ? AND type = 'View'", msgID, userID).Scan(&pv)
		return true, pv
	}
	doView := func(token string, msgID uint64) {
		body, _ := json.Marshal(map[string]interface{}{"id": msgID, "action": "View"})
		req := httptest.NewRequest("POST", "/api/message?jwt="+token, bytes.NewBuffer(body))
		req.Header.Set("Content-Type", "application/json")
		resp, err := getApp().Test(req)
		assert.NoError(t, err)
		assert.Equal(t, 200, resp.StatusCode)
	}
	doMarkSeen := func(token string, msgID uint64) {
		req := httptest.NewRequest("POST", "/api/messages/markseen?jwt="+token, bytes.NewBufferString(fmt.Sprintf(`{"ids": [%d]}`, msgID)))
		req.Header.Set("Content-Type", "application/json")
		resp, err := getApp().Test(req)
		assert.NoError(t, err)
		assert.Equal(t, 200, resp.StatusCode)
	}
	// Distinct viewer (not the owner) so MarkSeen records against a real recipient.
	setup := func(label string) (msgID uint64, token string, viewerID uint64) {
		prefix := uniquePrefix(label)
		groupID := CreateTestGroup(t, prefix)
		ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
		CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)
		viewerID = CreateTestUser(t, prefix+"_viewer", utils.SYSTEMROLE_USER)
		CreateTestMembership(t, viewerID, groupID, utils.ROLE_MEMBER)
		_, token = CreateTestSession(t, viewerID)
		msgID = CreateTestMessage(t, ownerID, groupID, prefix+" item", 55.9533, -3.1883)
		return
	}

	// genuine page-open => pageview = 1
	msgID, token, viewerID := setup("pv_open")
	doView(token, msgID)
	exists, pv := getPageview(msgID, viewerID)
	assert.True(t, exists, "page-open should create a View row")
	assert.Equal(t, 1, pv, "page-open => pageview=1")

	// list-scroll impression => pageview = 0
	msgID, token, viewerID = setup("pv_seen")
	doMarkSeen(token, msgID)
	exists, pv = getPageview(msgID, viewerID)
	assert.True(t, exists, "impression should create a View row")
	assert.Equal(t, 0, pv, "scroll impression => pageview=0")

	// scroll THEN open => upgraded to 1
	msgID, token, viewerID = setup("pv_seen_open")
	doMarkSeen(token, msgID)
	doView(token, msgID)
	_, pv = getPageview(msgID, viewerID)
	assert.Equal(t, 1, pv, "open after scroll => upgraded to pageview=1")

	// open THEN scroll => stays 1 (never downgraded)
	msgID, token, viewerID = setup("pv_open_seen")
	doView(token, msgID)
	doMarkSeen(token, msgID)
	_, pv = getPageview(msgID, viewerID)
	assert.Equal(t, 1, pv, "scroll after open must not downgrade pageview")
}

// TestMessagePageviewSource verifies a notification-tagged page-open records its source
// (e.g. ripple_notify), and that a later untagged (organic) open never clears that
// attribution - the key property for distinguishing notification-click from organic browse.
func TestMessagePageviewSource(t *testing.T) {
	db := database.DBConn

	getSource := func(msgID, userID uint64) string {
		var s string
		db.Raw("SELECT COALESCE(source, '') FROM messages_likes WHERE msgid = ? AND userid = ? AND type = 'View'", msgID, userID).Scan(&s)
		return s
	}
	doView := func(token string, msgID uint64, source string) {
		body := map[string]interface{}{"id": msgID, "action": "View"}
		if source != "" {
			body["source"] = source
		}
		b, _ := json.Marshal(body)
		req := httptest.NewRequest("POST", "/api/message?jwt="+token, bytes.NewBuffer(b))
		req.Header.Set("Content-Type", "application/json")
		resp, err := getApp().Test(req)
		assert.NoError(t, err)
		assert.Equal(t, 200, resp.StatusCode)
	}

	// notification-tagged open records the source; a later organic open does not clear it
	{
		prefix := uniquePrefix("pv_src_notify")
		userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
		_, token := CreateTestSession(t, userID)
		groupID := CreateTestGroup(t, prefix)
		msgID := CreateTestMessage(t, userID, groupID, prefix+" item", 52.5, -1.8)

		doView(token, msgID, "ripple_notify")
		assert.Equal(t, "ripple_notify", getSource(msgID, userID), "tagged open records source")
		doView(token, msgID, "") // organic, within dedup window -> UPDATE path
		assert.Equal(t, "ripple_notify", getSource(msgID, userID), "organic open must not clear notification source")
	}

	// organic-only open leaves source unset (NULL)
	{
		prefix := uniquePrefix("pv_src_organic")
		userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
		_, token := CreateTestSession(t, userID)
		groupID := CreateTestGroup(t, prefix)
		msgID := CreateTestMessage(t, userID, groupID, prefix+" item", 52.5, -1.8)

		doView(token, msgID, "")
		assert.Equal(t, "", getSource(msgID, userID), "organic open leaves source NULL")
	}
}

// TestMarkSeenSource verifies a source-tagged impression (MarkSeen with a source,
// e.g. from a recommendation widget) records pageview=0 + the source on the
// fresh row, that a later genuine open upgrades pageview to 1 while PRESERVING
// the source, and that a subsequent differently-tagged impression does not
// overwrite the first-touch source.
func TestMarkSeenSource(t *testing.T) {
	db := database.DBConn

	get := func(msgID, userID uint64) (pv int, source string) {
		db.Raw("SELECT COALESCE(pageview, -1), COALESCE(source, '') FROM messages_likes "+
			"WHERE msgid = ? AND userid = ? AND type = 'View'", msgID, userID).Row().Scan(&pv, &source)
		return
	}
	doMarkSeen := func(token string, msgID uint64, source string) {
		var body string
		if source != "" {
			body = fmt.Sprintf(`{"ids": [%d], "source": "%s"}`, msgID, source)
		} else {
			body = fmt.Sprintf(`{"ids": [%d]}`, msgID)
		}
		req := httptest.NewRequest("POST", "/api/messages/markseen?jwt="+token, bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		resp, err := getApp().Test(req)
		assert.NoError(t, err)
		assert.Equal(t, 200, resp.StatusCode)
	}
	doView := func(token string, msgID uint64) {
		b, _ := json.Marshal(map[string]interface{}{"id": msgID, "action": "View"})
		req := httptest.NewRequest("POST", "/api/message?jwt="+token, bytes.NewBuffer(b))
		req.Header.Set("Content-Type", "application/json")
		resp, err := getApp().Test(req)
		assert.NoError(t, err)
		assert.Equal(t, 200, resp.StatusCode)
	}

	prefix := uniquePrefix("markseen_src")
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)
	viewerID := CreateTestUser(t, prefix+"_viewer", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, viewerID, groupID, utils.ROLE_MEMBER)
	_, token := CreateTestSession(t, viewerID)
	msgID := CreateTestMessage(t, ownerID, groupID, prefix+" item", 55.9533, -3.1883)

	// Source-tagged impression: pageview=0 + source recorded.
	doMarkSeen(token, msgID, "first_widget")
	pv, src := get(msgID, viewerID)
	assert.Equal(t, 0, pv, "impression => pageview=0")
	assert.Equal(t, "first_widget", src, "impression records its source")

	// Genuine open (untagged): pageview upgraded to 1, source preserved.
	doView(token, msgID)
	pv, src = get(msgID, viewerID)
	assert.Equal(t, 1, pv, "open after impression => pageview upgraded to 1")
	assert.Equal(t, "first_widget", src, "genuine open must not clear the impression source")

	// A later differently-tagged impression must not overwrite first-touch source.
	doMarkSeen(token, msgID, "wanted_match")
	_, src = get(msgID, viewerID)
	assert.Equal(t, "first_widget", src, "first-touch source wins; later impressions do not overwrite")
}

// --- Adversarial tests ---

func TestPostMessageAddByNegativeCount(t *testing.T) {
	// Negative count should not corrupt availablenow.
	prefix := uniquePrefix("msgw_addby_neg")
	db := database.DBConn

	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	_, ownerToken := CreateTestSession(t, ownerID)
	takerID := CreateTestUser(t, prefix+"_taker", utils.SYSTEMROLE_USER)
	groupID := CreateTestGroup(t, prefix)
	msgID := CreateTestMessage(t, ownerID, groupID, prefix+" offer item", 52.5, -1.8)

	db.Exec("UPDATE messages SET availableinitially = 5, availablenow = 5 WHERE id = ?", msgID)

	body := map[string]interface{}{
		"id":     msgID,
		"action": "AddBy",
		"userid": takerID,
		"count":  -3,
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message?jwt=%s", ownerToken)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// availablenow should not exceed availableinitially (LEAST guard protects).
	var availNow int
	db.Raw("SELECT availablenow FROM messages WHERE id = ?", msgID).Scan(&availNow)
	assert.LessOrEqual(t, availNow, 5, "availablenow should not exceed availableinitially")
}

func TestPostMessageAddByHugeCount(t *testing.T) {
	// Very large count should not make availablenow negative (GREATEST guard protects).
	prefix := uniquePrefix("msgw_addby_huge")
	db := database.DBConn

	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	_, ownerToken := CreateTestSession(t, ownerID)
	takerID := CreateTestUser(t, prefix+"_taker", utils.SYSTEMROLE_USER)
	groupID := CreateTestGroup(t, prefix)
	msgID := CreateTestMessage(t, ownerID, groupID, prefix+" offer item", 52.5, -1.8)

	db.Exec("UPDATE messages SET availableinitially = 2, availablenow = 2 WHERE id = ?", msgID)

	body := map[string]interface{}{
		"id":     msgID,
		"action": "AddBy",
		"userid": takerID,
		"count":  99999,
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message?jwt=%s", ownerToken)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// availablenow should be 0, not negative (GREATEST(0) guard).
	var availNow int
	db.Raw("SELECT availablenow FROM messages WHERE id = ?", msgID).Scan(&availNow)
	assert.GreaterOrEqual(t, availNow, 0, "availablenow should never go negative")
}

func TestPostMessageAddBySomeoneElse(t *testing.T) {
	// AddBy with no userid means "someone else" (not a known Freegle user).
	prefix := uniquePrefix("msgw_addby_else")
	db := database.DBConn

	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	_, ownerToken := CreateTestSession(t, ownerID)
	groupID := CreateTestGroup(t, prefix)
	msgID := CreateTestMessage(t, ownerID, groupID, prefix+" offer item", 52.5, -1.8)

	db.Exec("UPDATE messages SET availableinitially = 3, availablenow = 3 WHERE id = ?", msgID)

	// AddBy with no userid — represents "someone else".
	body := map[string]interface{}{
		"id":     msgID,
		"action": "AddBy",
		"count":  1,
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message?jwt=%s", ownerToken)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// Verify messages_by entry with userid=NULL.
	var byCount int
	db.Raw("SELECT count FROM messages_by WHERE msgid = ? AND userid IS NULL", msgID).Scan(&byCount)
	assert.Equal(t, 1, byCount)

	// Verify available count reduced.
	var availNow int
	db.Raw("SELECT availablenow FROM messages WHERE id = ?", msgID).Scan(&availNow)
	assert.Equal(t, 2, availNow)
}

func TestPostMessagePromiseToSelfNoUserid(t *testing.T) {
	// Promise without userid should promise to self (no chat message).
	prefix := uniquePrefix("msgw_prm_self")
	db := database.DBConn

	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	_, ownerToken := CreateTestSession(t, ownerID)
	groupID := CreateTestGroup(t, prefix)
	msgID := CreateTestMessage(t, ownerID, groupID, prefix+" offer item", 52.5, -1.8)

	body := map[string]interface{}{
		"id":     msgID,
		"action": "Promise",
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message?jwt=%s", ownerToken)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// Promise should be recorded with self as userid.
	var count int64
	db.Raw("SELECT COUNT(*) FROM messages_promises WHERE msgid = ? AND userid = ?", msgID, ownerID).Scan(&count)
	assert.Equal(t, int64(1), count)

	// No chat message should be created (promising to self).
	var chatMsgCount int64
	db.Raw("SELECT COUNT(*) FROM chat_messages WHERE refmsgid = ? AND type = 'Promised'", msgID).Scan(&chatMsgCount)
	assert.Equal(t, int64(0), chatMsgCount)
}

func TestPostMessageDoublePromise(t *testing.T) {
	// Double Promise should be idempotent (REPLACE INTO).
	prefix := uniquePrefix("msgw_prm_dbl")
	db := database.DBConn

	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	_, ownerToken := CreateTestSession(t, ownerID)
	otherID := CreateTestUser(t, prefix+"_other", utils.SYSTEMROLE_USER)
	groupID := CreateTestGroup(t, prefix)
	msgID := CreateTestMessage(t, ownerID, groupID, prefix+" offer item", 52.5, -1.8)
	CreateTestChatRoom(t, ownerID, &otherID, nil, "User2User")

	body := map[string]interface{}{
		"id":     msgID,
		"action": "Promise",
		"userid": otherID,
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message?jwt=%s", ownerToken)

	// First promise.
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// Second promise (same user, same message) - should not error.
	bodyBytes, _ = json.Marshal(body)
	req = httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err = getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// Still only one promise record (REPLACE INTO is idempotent).
	var count int64
	db.Raw("SELECT COUNT(*) FROM messages_promises WHERE msgid = ? AND userid = ?", msgID, otherID).Scan(&count)
	assert.Equal(t, int64(1), count)
}

func TestPostMessageRenegeWithoutPromise(t *testing.T) {
	// Renege when no promise exists succeeds but changes nothing: no reliability record against
	// the user and no chat message to them.
	prefix := uniquePrefix("msgw_rng_nop")
	db := database.DBConn

	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	_, ownerToken := CreateTestSession(t, ownerID)
	otherID := CreateTestUser(t, prefix+"_other", utils.SYSTEMROLE_USER)
	groupID := CreateTestGroup(t, prefix)
	msgID := CreateTestMessage(t, ownerID, groupID, prefix+" offer item", 52.5, -1.8)

	body := map[string]interface{}{
		"id":     msgID,
		"action": "Renege",
		"userid": otherID,
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message?jwt=%s", ownerToken)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode, "Renege without existing promise should succeed gracefully")

	var renegeCount int64
	db.Raw("SELECT COUNT(*) FROM messages_reneged WHERE msgid = ? AND userid = ?", msgID, otherID).Scan(&renegeCount)
	assert.Equal(t, int64(0), renegeCount, "No renege record without a promise")

	var chatMsgCount int64
	db.Raw("SELECT COUNT(*) FROM chat_messages WHERE refmsgid = ? AND type = 'Reneged'", msgID).Scan(&chatMsgCount)
	assert.Equal(t, int64(0), chatMsgCount, "No Reneged chat message without a promise")
}

func TestPostMessageRenegeTwiceRecordsOnce(t *testing.T) {
	prefix := uniquePrefix("msgw_rng_twice")
	db := database.DBConn

	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	_, ownerToken := CreateTestSession(t, ownerID)
	otherID := CreateTestUser(t, prefix+"_other", utils.SYSTEMROLE_USER)
	groupID := CreateTestGroup(t, prefix)
	msgID := CreateTestMessage(t, ownerID, groupID, prefix+" offer item", 52.5, -1.8)
	CreateTestChatRoom(t, ownerID, &otherID, nil, "User2User")
	db.Exec("REPLACE INTO messages_promises (msgid, userid) VALUES (?, ?)", msgID, otherID)

	for i := 0; i < 2; i++ {
		bodyBytes, _ := json.Marshal(map[string]interface{}{"id": msgID, "action": "Renege", "userid": otherID})
		req := httptest.NewRequest("POST", fmt.Sprintf("/api/message?jwt=%s", ownerToken), bytes.NewBuffer(bodyBytes))
		req.Header.Set("Content-Type", "application/json")
		resp, err := getApp().Test(req)
		assert.NoError(t, err)
		assert.Equal(t, 200, resp.StatusCode)
	}

	var renegeCount int64
	db.Raw("SELECT COUNT(*) FROM messages_reneged WHERE msgid = ? AND userid = ?", msgID, otherID).Scan(&renegeCount)
	assert.Equal(t, int64(1), renegeCount)
}

func TestPostMessageOutcomeNoHappiness(t *testing.T) {
	// Outcome without happiness should succeed (happiness is optional).
	prefix := uniquePrefix("msgw_out_noh")
	db := database.DBConn

	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)
	groupID := CreateTestGroup(t, prefix)
	msgID := CreateTestMessage(t, userID, groupID, prefix+" offer item", 52.5, -1.8)

	body := map[string]interface{}{
		"id":      msgID,
		"action":  "Outcome",
		"outcome": "Taken",
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message?jwt=%s", token)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// Verify outcome recorded without happiness.
	var dbOutcome string
	db.Raw("SELECT outcome FROM messages_outcomes WHERE msgid = ?", msgID).Scan(&dbOutcome)
	assert.Equal(t, "Taken", dbOutcome)
}

func TestPostMessageOutcomeHappyNoComment(t *testing.T) {
	// Rating without comment should store NULL comments, not empty string.
	// This ensures the feedback badge only counts outcomes with real comments.
	prefix := uniquePrefix("msgw_out_nocomm")
	db := database.DBConn

	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)
	groupID := CreateTestGroup(t, prefix)
	msgID := CreateTestMessage(t, userID, groupID, prefix+" offer item", 52.5, -1.8)

	body := map[string]interface{}{
		"id":        msgID,
		"action":    "Outcome",
		"outcome":   "Taken",
		"happiness": "Happy",
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message?jwt=%s", token)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// comments should be NULL, not empty string.
	var dbComments *string
	db.Raw("SELECT comments FROM messages_outcomes WHERE msgid = ?", msgID).Scan(&dbComments)
	assert.Nil(t, dbComments, "comments should be NULL when no comment provided")
}

func TestPostMessageEmptyBody(t *testing.T) {
	prefix := uniquePrefix("msgw_empty")
	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)

	// Empty JSON body - should return 400 (missing id).
	url := fmt.Sprintf("/api/message?jwt=%s", token)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer([]byte("{}")))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 400, resp.StatusCode)
}

func TestPostMessageInvalidJSON(t *testing.T) {
	prefix := uniquePrefix("msgw_badjson")
	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)

	url := fmt.Sprintf("/api/message?jwt=%s", token)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer([]byte("not json")))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 400, resp.StatusCode)
}

// =============================================================================
// Message List Tests (GET /messages)
// =============================================================================

func TestListMessagesMT_DeletedMessageNotReturned(t *testing.T) {
	// Regression test: messages with messages.deleted set should not appear in
	// /api/modtools/messages even when messages_groups.collection = 'Pending'.
	// V1 filters with messages.deleted IS NULL; the Go API was missing this check.
	prefix := uniquePrefix("lstmt_del")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, posterID, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	// Create a message that is marked deleted but still has a Pending entry in messages_groups.
	db.Exec("INSERT INTO messages (fromuser, subject, textbody, message, type, arrival, date, deleted) VALUES (?, ?, 'Test body', 'Test body', 'Offer', NOW(), NOW(), NOW())",
		posterID, prefix+" deleted pending item")
	var deletedMsgID uint64
	db.Raw("SELECT id FROM messages WHERE fromuser = ? AND subject = ? ORDER BY id DESC LIMIT 1",
		posterID, prefix+" deleted pending item").Scan(&deletedMsgID)
	assert.Greater(t, deletedMsgID, uint64(0))
	db.Exec("INSERT INTO messages_groups (msgid, groupid, arrival, collection, autoreposts) VALUES (?, ?, NOW(), 'Pending', 0)",
		deletedMsgID, groupID)

	resp, err := getApp().Test(httptest.NewRequest("GET",
		fmt.Sprintf("/api/modtools/messages?groupid=%d&collection=Pending&jwt=%s", groupID, modToken), nil))
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var body map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&body)
	msgs, _ := body["messages"].([]interface{})
	for _, id := range msgs {
		assert.NotEqual(t, float64(deletedMsgID), id, "Deleted message should not appear in modtools pending list")
	}

	// Clean up.
	db.Exec("DELETE FROM messages_groups WHERE msgid = ?", deletedMsgID)
	db.Exec("DELETE FROM messages WHERE id = ?", deletedMsgID)
}

func TestListMessagesMT_LimboUserMessageNotReturned(t *testing.T) {
	// Regression test: messages from limbo (soft-deleted) users should not appear in
	// /api/modtools/messages. The user's messages.deleted may be NULL (limbo only sets
	// users.deleted), but the list query should filter on users.deleted IS NULL.
	prefix := uniquePrefix("lstmt_limbo")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, posterID, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	// Create a pending message from the poster.
	msgID := CreateTestMessage(t, posterID, groupID, prefix+" limbo test item", 52.0, -1.0)
	db.Exec("UPDATE messages_groups SET collection = 'Pending', contentcheck_checked_at = NOW() WHERE msgid = ?", msgID)

	// Verify it appears in listing before limbo.
	resp, err := getApp().Test(httptest.NewRequest("GET",
		fmt.Sprintf("/api/modtools/messages?groupid=%d&collection=Pending&jwt=%s", groupID, modToken), nil))
	assert.NoError(t, err)
	var body map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&body)
	msgs, _ := body["messages"].([]interface{})
	found := false
	for _, id := range msgs {
		if id == float64(msgID) {
			found = true
		}
	}
	assert.True(t, found, "Message should appear before user is limbo'd")

	// Limbo the poster (soft-delete).
	db.Exec("UPDATE users SET deleted = NOW() WHERE id = ?", posterID)

	// Verify it no longer appears in listing.
	resp2, err := getApp().Test(httptest.NewRequest("GET",
		fmt.Sprintf("/api/modtools/messages?groupid=%d&collection=Pending&jwt=%s", groupID, modToken), nil))
	assert.NoError(t, err)
	var body2 map[string]interface{}
	json.NewDecoder(resp2.Body).Decode(&body2)
	msgs2, _ := body2["messages"].([]interface{})
	for _, id := range msgs2 {
		assert.NotEqual(t, float64(msgID), id, "Limbo user's message should not appear in modtools pending list")
	}

	// Clean up.
	db.Exec("DELETE FROM messages_groups WHERE msgid = ?", msgID)
	db.Exec("DELETE FROM messages WHERE id = ?", msgID)
	db.Exec("UPDATE users SET deleted = NULL WHERE id = ?", posterID)
}

func TestListMessagesMT_FilterChecked(t *testing.T) {
	// filter=checked returns live posts auto-approved (approvedby IS NULL) from
	// auto-moderated (NULL posting status) members — not trusted-member posts and
	// not mod-approved posts.
	prefix := uniquePrefix("lstmt_checked")
	db := database.DBConn
	clearPostModerationEnv(t)

	groupID := CreateTestGroup(t, prefix)
	// The Check queue exists only on communities in the post-moderation trial.
	t.Setenv("FREEGLE_AUTOAPPROVE_TRIAL_GROUPS", fmt.Sprintf("%d", groupID))
	nullPoster := CreateTestUser(t, prefix+"_null", utils.SYSTEMROLE_USER)
	defaultPoster := CreateTestUser(t, prefix+"_default", utils.SYSTEMROLE_USER)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, nullPoster, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, defaultPoster, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	db.Exec("UPDATE memberships SET ourPostingStatus = NULL WHERE userid = ? AND groupid = ?", nullPoster, groupID)
	db.Exec("UPDATE memberships SET ourPostingStatus = 'DEFAULT' WHERE userid = ? AND groupid = ?", defaultPoster, groupID)
	_, modToken := CreateTestSession(t, modID)

	checkedMsg := CreateTestMessage(t, nullPoster, groupID, prefix+" auto checked", 52.0, -1.0)
	trustedMsg := CreateTestMessage(t, defaultPoster, groupID, prefix+" trusted live", 52.0, -1.0)
	modApprovedMsg := CreateTestMessage(t, nullPoster, groupID, prefix+" mod approved", 52.0, -1.0)
	// A post a mod has already marked checked must drop off the queue.
	alreadyCheckedMsg := CreateTestMessage(t, nullPoster, groupID, prefix+" already checked", 52.0, -1.0)
	db.Exec("UPDATE messages_groups SET collection='Approved', approvedby=NULL WHERE msgid IN (?, ?, ?)", checkedMsg, trustedMsg, alreadyCheckedMsg)
	db.Exec("UPDATE messages_groups SET collection='Approved', approvedby=? WHERE msgid=?", modID, modApprovedMsg)
	db.Exec("UPDATE messages_groups SET checkedat=NOW(), checkedby=? WHERE msgid=?", modID, alreadyCheckedMsg)

	resp, err := getApp().Test(httptest.NewRequest("GET",
		fmt.Sprintf("/api/modtools/messages?groupid=%d&collection=Approved&filter=checked&jwt=%s", groupID, modToken), nil))
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var body map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&body)
	msgs, _ := body["messages"].([]interface{})
	foundChecked, foundTrusted, foundMod, foundAlready := false, false, false, false
	for _, id := range msgs {
		switch id {
		case float64(checkedMsg):
			foundChecked = true
		case float64(trustedMsg):
			foundTrusted = true
		case float64(modApprovedMsg):
			foundMod = true
		case float64(alreadyCheckedMsg):
			foundAlready = true
		}
	}
	assert.True(t, foundChecked, "auto-approved post from NULL member should appear under checked")
	assert.False(t, foundTrusted, "trusted-member post should not appear under checked")
	assert.False(t, foundMod, "mod-approved post should not appear under checked")
	assert.False(t, foundAlready, "a post already marked checked should not appear under checked")

	// Outside the trial the same community has no Check queue at all.
	t.Setenv("FREEGLE_AUTOAPPROVE_TRIAL_GROUPS", "")
	resp, err = getApp().Test(httptest.NewRequest("GET",
		fmt.Sprintf("/api/modtools/messages?groupid=%d&collection=Approved&filter=checked&jwt=%s", groupID, modToken), nil))
	assert.NoError(t, err)
	var outside map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&outside)
	outsideMsgs, _ := outside["messages"].([]interface{})
	assert.Empty(t, outsideMsgs, "a community outside the trial has an empty Check queue")

	db.Exec("DELETE FROM messages_groups WHERE msgid IN (?, ?, ?, ?)", checkedMsg, trustedMsg, modApprovedMsg, alreadyCheckedMsg)
	db.Exec("DELETE FROM messages WHERE id IN (?, ?, ?, ?)", checkedMsg, trustedMsg, modApprovedMsg, alreadyCheckedMsg)
}

func TestListMessagesMT_MarkChecked(t *testing.T) {
	// Marking the checked bucket sets checkedat/checkedby and removes the posts
	// from the checked oversight queue.
	prefix := uniquePrefix("lstmt_markchk")
	db := database.DBConn
	clearPostModerationEnv(t)

	groupID := CreateTestGroup(t, prefix)
	// The Check queue exists only on communities in the post-moderation trial.
	t.Setenv("FREEGLE_AUTOAPPROVE_TRIAL_GROUPS", fmt.Sprintf("%d", groupID))
	nullPoster := CreateTestUser(t, prefix+"_null", utils.SYSTEMROLE_USER)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, nullPoster, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	db.Exec("UPDATE memberships SET ourPostingStatus = NULL WHERE userid = ? AND groupid = ?", nullPoster, groupID)
	_, modToken := CreateTestSession(t, modID)

	msg1 := CreateTestMessage(t, nullPoster, groupID, prefix+" auto checked 1", 52.0, -1.0)
	msg2 := CreateTestMessage(t, nullPoster, groupID, prefix+" auto checked 2", 52.0, -1.0)
	db.Exec("UPDATE messages_groups SET collection='Approved', approvedby=NULL WHERE msgid IN (?, ?)", msg1, msg2)

	listURL := fmt.Sprintf("/api/modtools/messages?groupid=%d&collection=Approved&filter=checked&jwt=%s", groupID, modToken)
	resp, _ := getApp().Test(httptest.NewRequest("GET", listURL, nil))
	var before map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&before)
	beforeMsgs, _ := before["messages"].([]interface{})
	assert.GreaterOrEqual(t, len(beforeMsgs), 2, "both posts should be in the checked queue before marking")

	// Mark the whole checked bucket for this group checked.
	markBody := fmt.Sprintf(`{"groupid": %d, "filter": "checked"}`, groupID)
	markReq := httptest.NewRequest("POST",
		fmt.Sprintf("/api/modtools/messages/markchecked?jwt=%s", modToken), strings.NewReader(markBody))
	markReq.Header.Set("Content-Type", "application/json")
	markResp, err := getApp().Test(markReq)
	assert.NoError(t, err)
	assert.Equal(t, 200, markResp.StatusCode)

	// checkedat/checkedby are now set.
	var checkedCount int64
	db.Raw("SELECT COUNT(*) FROM messages_groups WHERE msgid IN (?, ?) AND checkedat IS NOT NULL AND checkedby = ?",
		msg1, msg2, modID).Scan(&checkedCount)
	assert.Equal(t, int64(2), checkedCount, "both posts should be marked checked")

	// They no longer appear under the checked queue.
	resp2, _ := getApp().Test(httptest.NewRequest("GET", listURL, nil))
	var after map[string]interface{}
	json.NewDecoder(resp2.Body).Decode(&after)
	afterMsgs, _ := after["messages"].([]interface{})
	for _, id := range afterMsgs {
		assert.NotEqual(t, float64(msg1), id, "checked post should leave the queue")
		assert.NotEqual(t, float64(msg2), id, "checked post should leave the queue")
	}

	db.Exec("DELETE FROM messages_groups WHERE msgid IN (?, ?)", msg1, msg2)
	db.Exec("DELETE FROM messages WHERE id IN (?, ?)", msg1, msg2)
}

func TestMarkCheckedUnauthorized(t *testing.T) {
	// Non-mods can't mark posts checked.
	prefix := uniquePrefix("markchk_unauth")
	groupID := CreateTestGroup(t, prefix)
	regularID := CreateTestUser(t, prefix+"_regular", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, regularID, groupID, utils.ROLE_MEMBER)
	_, regularToken := CreateTestSession(t, regularID)

	markBody := fmt.Sprintf(`{"groupid": %d, "filter": "checked"}`, groupID)
	markReq := httptest.NewRequest("POST",
		fmt.Sprintf("/api/modtools/messages/markchecked?jwt=%s", regularToken), strings.NewReader(markBody))
	markReq.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(markReq)
	assert.NoError(t, err)
	assert.Equal(t, 403, resp.StatusCode)
}

func TestGetMessageWithoutHistory(t *testing.T) {
	// Verify that regular GET /message/:id still works without messagehistory param.
	prefix := uniquePrefix("msgnohist")

	groupID := CreateTestGroup(t, prefix)
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, posterID, groupID, utils.ROLE_MEMBER)

	msgID := CreateTestMessage(t, posterID, groupID, prefix+" Normal Message", 55.9533, -3.1883)

	resp, err := getApp().Test(httptest.NewRequest("GET",
		fmt.Sprintf("/api/message/%d", msgID), nil))
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var result message.Message
	json.NewDecoder(resp.Body).Decode(&result)
	assert.Equal(t, msgID, result.ID)
}

func TestGetMultipleMessagesStillWorks(t *testing.T) {
	// Verify that GET /message/id1,id2 still works with the new handler.
	prefix := uniquePrefix("msgmulti")

	groupID := CreateTestGroup(t, prefix)
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, posterID, groupID, utils.ROLE_MEMBER)

	mid1 := CreateTestMessage(t, posterID, groupID, prefix+" Multi 1", 55.9533, -3.1883)
	mid2 := CreateTestMessage(t, posterID, groupID, prefix+" Multi 2", 55.9533, -3.1883)

	resp, err := getApp().Test(httptest.NewRequest("GET",
		fmt.Sprintf("/api/message/%d,%d", mid1, mid2), nil))
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var messages []message.Message
	json.NewDecoder(resp.Body).Decode(&messages)
	assert.Equal(t, 2, len(messages))
}

// =============================================================================
// Helper functions
// =============================================================================

func containsSubstring(s, substr string) bool {
	return strings.Contains(strings.ToLower(s), strings.ToLower(substr))
}

func TestMessagesMarkSeen(t *testing.T) {
	prefix := uniquePrefix("markseen")
	groupID := CreateTestGroup(t, prefix)

	// Create message owner and viewer
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)

	viewerID := CreateTestUser(t, prefix+"_viewer", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, viewerID, groupID, utils.ROLE_MEMBER)
	_, viewerToken := CreateTestSession(t, viewerID)

	// Create messages
	msgID1 := CreateTestMessage(t, ownerID, groupID, "Test Item 1", 55.9533, -3.1883)
	msgID2 := CreateTestMessage(t, ownerID, groupID, "Test Item 2", 55.9533, -3.1883)

	// Mark both messages as seen via POST
	body := fmt.Sprintf(`{"ids": [%d, %d]}`, msgID1, msgID2)
	req := httptest.NewRequest("POST", "/api/messages/markseen?jwt="+viewerToken, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json2.Unmarshal(rsp(resp), &result)
	assert.Equal(t, true, result["success"])

	// Verify messages are now marked as seen by checking the user message endpoint
	resp, _ = getApp().Test(httptest.NewRequest("GET", "/api/user/"+fmt.Sprint(ownerID)+"/message?jwt="+viewerToken, nil))
	assert.Equal(t, 200, resp.StatusCode)

	type MessageWithUnseen struct {
		ID     uint64 `json:"id"`
		Unseen bool   `json:"unseen"`
	}

	var msgs []MessageWithUnseen
	json2.Unmarshal(rsp(resp), &msgs)

	for _, m := range msgs {
		if m.ID == msgID1 || m.ID == msgID2 {
			assert.False(t, m.Unseen, "Message %d should be seen after MarkSeen", m.ID)
		}
	}
}

func TestMessagesMarkSeenUnauthorized(t *testing.T) {
	// Test without token - should fail
	body := `{"ids": [1]}`
	req := httptest.NewRequest("POST", "/api/messages/markseen", bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req)
	assert.Equal(t, 401, resp.StatusCode)
}

func TestMessagesMarkSeenEmptyIds(t *testing.T) {
	prefix := uniquePrefix("markseen_empty")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)

	// Test with empty IDs array
	body := `{"ids": []}`
	req := httptest.NewRequest("POST", "/api/messages/markseen?jwt="+token, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req)
	assert.Equal(t, 400, resp.StatusCode)
}

func TestMessagesMarkSeenInvalidBody(t *testing.T) {
	prefix := uniquePrefix("markseen_invalid")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)

	// Test with missing IDs field
	body := `{}`
	req := httptest.NewRequest("POST", "/api/messages/markseen?jwt="+token, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req)
	assert.Equal(t, 400, resp.StatusCode)
}

func TestMessagesMarkSeenInvalidJSON(t *testing.T) {
	prefix := uniquePrefix("markseen_json")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)

	req := httptest.NewRequest("POST", "/api/messages/markseen?jwt="+token, bytes.NewBufferString("not json"))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req)
	assert.Equal(t, 400, resp.StatusCode)
}

func TestMessagesMarkSeenNonExistentIDs(t *testing.T) {
	// Marking non-existent message IDs should succeed (inserts orphaned View records
	// but doesn't crash). This matches PHP behaviour.
	prefix := uniquePrefix("markseen_ghost")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)

	body := `{"ids": [999999998, 999999999]}`
	req := httptest.NewRequest("POST", "/api/messages/markseen?jwt="+token, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req)
	assert.Equal(t, 200, resp.StatusCode)
}

func TestMessagesMarkSeenIdempotent(t *testing.T) {
	// Marking the same message as seen twice should succeed (ON DUPLICATE KEY UPDATE)
	prefix := uniquePrefix("markseen_idem")
	groupID := CreateTestGroup(t, prefix)

	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)

	viewerID := CreateTestUser(t, prefix+"_viewer", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, viewerID, groupID, utils.ROLE_MEMBER)
	_, viewerToken := CreateTestSession(t, viewerID)

	msgID := CreateTestMessage(t, ownerID, groupID, "Test Idempotent", 55.9533, -3.1883)

	body := fmt.Sprintf(`{"ids": [%d]}`, msgID)

	// First mark
	req := httptest.NewRequest("POST", "/api/messages/markseen?jwt="+viewerToken, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req)
	assert.Equal(t, 200, resp.StatusCode)

	// Second mark (should also succeed)
	req = httptest.NewRequest("POST", "/api/messages/markseen?jwt="+viewerToken, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	resp, _ = getApp().Test(req)
	assert.Equal(t, 200, resp.StatusCode)
}

// TestMessagesMarkSeenBatchPreservesSemantics marks MANY messages in a single call (the batched
// multi-row INSERT path that replaced the per-id loop) and verifies the per-message semantics are
// unchanged: every message ends up with a View row (seen), a brand-new one gets pageview=0 (a
// scroll impression), and a message that already has a genuine page-open (pageview=1) keeps
// pageview=1 and has its count incremented - i.e. batching never downgrades an existing view.
func TestMessagesMarkSeenBatchPreservesSemantics(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("markseen_batch")
	groupID := CreateTestGroup(t, prefix)

	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)
	viewerID := CreateTestUser(t, prefix+"_viewer", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, viewerID, groupID, utils.ROLE_MEMBER)
	_, viewerToken := CreateTestSession(t, viewerID)

	// A batch of messages (enough to exercise the multi-row INSERT).
	const n = 12
	ids := make([]uint64, n)
	for i := 0; i < n; i++ {
		ids[i] = CreateTestMessage(t, ownerID, groupID, fmt.Sprintf("%s item %d", prefix, i), 55.9533, -3.1883)
	}

	// Give the FIRST message a genuine page-open first (pageview=1), so we can prove the batch
	// mark-seen does not downgrade it.
	openBody, _ := json.Marshal(map[string]interface{}{"id": ids[0], "action": "View"})
	openReq := httptest.NewRequest("POST", "/api/message?jwt="+viewerToken, bytes.NewBuffer(openBody))
	openReq.Header.Set("Content-Type", "application/json")
	openResp, _ := getApp().Test(openReq)
	assert.Equal(t, 200, openResp.StatusCode)

	var pvBefore, countBefore int
	db.Raw("SELECT COALESCE(pageview, -1), count FROM messages_likes WHERE msgid = ? AND userid = ? AND type = 'View'",
		ids[0], viewerID).Row().Scan(&pvBefore, &countBefore)
	assert.Equal(t, 1, pvBefore, "page-open should set pageview=1 before the batch mark-seen")

	// Mark ALL of them seen in one batched call.
	idParts := make([]string, n)
	for i, id := range ids {
		idParts[i] = fmt.Sprint(id)
	}
	body := fmt.Sprintf(`{"ids": [%s]}`, strings.Join(idParts, ","))
	req := httptest.NewRequest("POST", "/api/messages/markseen?jwt="+viewerToken, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req)
	assert.Equal(t, 200, resp.StatusCode)

	// Every message now has a View row.
	var seenCount int
	placeholders := make([]string, n)
	args := make([]interface{}, 0, n+2)
	for i, id := range ids {
		placeholders[i] = "?"
		args = append(args, id)
	}
	args = append(args, viewerID)
	db.Raw("SELECT COUNT(*) FROM messages_likes WHERE msgid IN ("+strings.Join(placeholders, ",")+
		") AND userid = ? AND type = 'View'", args...).Scan(&seenCount)
	assert.Equal(t, n, seenCount, "every message in the batch has a View row")

	// A brand-new message (ids[1]) got pageview=0 (scroll impression).
	var pvNew int
	db.Raw("SELECT COALESCE(pageview, -1) FROM messages_likes WHERE msgid = ? AND userid = ? AND type = 'View'",
		ids[1], viewerID).Scan(&pvNew)
	assert.Equal(t, 0, pvNew, "a newly-seen message gets pageview=0")

	// The pre-opened message (ids[0]) keeps pageview=1 (NOT downgraded) and its count incremented.
	var pvAfter, countAfter int
	db.Raw("SELECT COALESCE(pageview, -1), count FROM messages_likes WHERE msgid = ? AND userid = ? AND type = 'View'",
		ids[0], viewerID).Row().Scan(&pvAfter, &countAfter)
	assert.Equal(t, 1, pvAfter, "batch mark-seen must not downgrade an existing genuine view")
	assert.Greater(t, countAfter, countBefore, "the ON DUPLICATE KEY UPDATE increments count on the existing row")
}

// --- Tests: Subject reconstruction from item + location ---

func TestPatchMessageReconstructsSubjectFromItemLocation(t *testing.T) {
	// Bug #209: When a mod edits item/location in ModTools, the Go PATCH handler
	// should reconstruct the subject using area + vague postcode.
	prefix := uniquePrefix("msgmod_subj_recon")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	CreateTestMembership(t, posterID, groupID, utils.ROLE_MEMBER)
	_, modToken := CreateTestSession(t, modID)

	// Create a message.
	msgID := CreateTestMessage(t, posterID, groupID, "OFFER: Old item (Old Location)", 52.5, -1.8)

	// Create an area location.
	db.Exec("INSERT INTO locations (name, type, lat, lng) VALUES (?, 'Point', 52.5, -1.8)", prefix+"_Village")
	var areaID uint64
	db.Raw("SELECT id FROM locations WHERE name = ? ORDER BY id DESC LIMIT 1", prefix+"_Village").Scan(&areaID)
	require.NotZero(t, areaID)

	// Create a postcode location with areaid pointing to the area.
	db.Exec("INSERT INTO locations (name, type, lat, lng, areaid) VALUES (?, 'Postcode', 52.5, -1.8, ?)", prefix+"_CB22 3AA", areaID)
	var pcID uint64
	db.Raw("SELECT id FROM locations WHERE name = ? ORDER BY id DESC LIMIT 1", prefix+"_CB22 3AA").Scan(&pcID)
	require.NotZero(t, pcID)

	// Assign the postcode location to the message.
	db.Exec("UPDATE messages SET locationid = ? WHERE id = ?", pcID, msgID)

	// Create an item for the message.
	db.Exec("INSERT INTO items (name) VALUES (?)", prefix+"_Kitchen table")
	var itemID uint64
	db.Raw("SELECT id FROM items WHERE name = ? ORDER BY id DESC LIMIT 1", prefix+"_Kitchen table").Scan(&itemID)
	require.NotZero(t, itemID)
	db.Exec("DELETE FROM messages_items WHERE msgid = ?", msgID)
	db.Exec("INSERT INTO messages_items (msgid, itemid) VALUES (?, ?)", msgID, itemID)

	// PATCH with a new item and location name.
	body, _ := json.Marshal(map[string]interface{}{
		"id":       msgID,
		"item":     prefix + "_Dining table",
		"location": prefix + "_CB22 3AA",
	})
	req := httptest.NewRequest("PATCH", "/api/message?jwt="+modToken, bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// Verify subject was reconstructed with area + vague postcode.
	var subject string
	db.Raw("SELECT subject FROM messages WHERE id = ?", msgID).Scan(&subject)

	// Should be "OFFER: <item> (<area> <vague_pc>)" — area name + outward code only.
	assert.Contains(t, subject, prefix+"_Dining table")
	assert.Contains(t, subject, prefix+"_Village")
	assert.Contains(t, subject, prefix+"_CB22")
	// Should NOT contain the full postcode (inward code).
	assert.NotContains(t, subject, "3AA")
}

func TestPatchMessageItemCaseCorrection(t *testing.T) {
	// Bug: Discourse #9518 post #18 — "Correct Case" standard message lowercases the
	// subject visually but the Go API finds the existing item via case-insensitive MySQL
	// lookup and reconstructs the subject using the original capitalized DB name, so the
	// lowercase edit never saves.
	prefix := uniquePrefix("msgmod_case")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	CreateTestMembership(t, posterID, groupID, utils.ROLE_MEMBER)
	_, modToken := CreateTestSession(t, modID)

	// Create an area and postcode location.
	db.Exec("INSERT INTO locations (name, type, lat, lng) VALUES (?, 'Point', 52.5, -1.8)", prefix+"_Town")
	var areaID uint64
	db.Raw("SELECT id FROM locations WHERE name = ? ORDER BY id DESC LIMIT 1", prefix+"_Town").Scan(&areaID)
	require.NotZero(t, areaID)
	db.Exec("INSERT INTO locations (name, type, lat, lng, areaid) VALUES (?, 'Postcode', 52.5, -1.8, ?)", prefix+"_CB22 3AA", areaID)
	var pcID uint64
	db.Raw("SELECT id FROM locations WHERE name = ? ORDER BY id DESC LIMIT 1", prefix+"_CB22 3AA").Scan(&pcID)
	require.NotZero(t, pcID)

	// Create a message with the item in UPPERCASE.
	msgID := CreateTestMessage(t, posterID, groupID, "OFFER: KITCHEN TABLE (Location)", 52.5, -1.8)
	db.Exec("UPDATE messages SET locationid = ? WHERE id = ?", pcID, msgID)

	// Create item with UPPERCASE name.
	db.Exec("INSERT INTO items (name) VALUES (?)", prefix+"_KITCHEN TABLE")
	var itemID uint64
	db.Raw("SELECT id FROM items WHERE name = ? ORDER BY id DESC LIMIT 1", prefix+"_KITCHEN TABLE").Scan(&itemID)
	require.NotZero(t, itemID)
	db.Exec("DELETE FROM messages_items WHERE msgid = ?", msgID)
	db.Exec("INSERT INTO messages_items (msgid, itemid) VALUES (?, ?)", msgID, itemID)

	// PATCH with lowercase item name (simulating "Correct Case" action).
	body, _ := json.Marshal(map[string]interface{}{
		"id":   msgID,
		"item": prefix + "_kitchen table",
	})
	req := httptest.NewRequest("PATCH", "/api/message?jwt="+modToken, bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// The subject should use the lowercase item name the moderator submitted.
	var subject string
	db.Raw("SELECT subject FROM messages WHERE id = ?", msgID).Scan(&subject)
	assert.Contains(t, subject, prefix+"_kitchen table", "subject should contain the submitted lowercase item name")
	assert.NotContains(t, subject, prefix+"_KITCHEN TABLE", "subject should NOT contain the old uppercase name")

	// The items table canonical name must NOT be changed — it is shared across all
	// messages using this item. Modifying it from a single message edit would cause
	// flip-flopping if different mods use different casings.
	var storedName string
	db.Raw("SELECT name FROM items WHERE id = ?", itemID).Scan(&storedName)
	assert.Equal(t, prefix+"_KITCHEN TABLE", storedName, "items canonical name should NOT be mutated by a message edit")
}

func TestPatchMessageTypeChangeCreatesEditRecord(t *testing.T) {
	// When a message owner changes the type (e.g. Offer→Wanted), the edit record should
	// capture oldtype/newtype and the reconstructed subject change.
	prefix := uniquePrefix("msgmod_typeedit")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)
	_, ownerToken := CreateTestSession(t, ownerID)

	// Create a message via createPendingMessage (handles required DB columns).
	msgID := createPendingMessage(t, ownerID, groupID, prefix)

	// Create area + postcode locations and item for subject reconstruction.
	db.Exec("INSERT INTO locations (name, type, lat, lng) VALUES (?, 'Point', 52.5, -1.8)", prefix+"_Area")
	var areaID uint64
	db.Raw("SELECT id FROM locations WHERE name = ? ORDER BY id DESC LIMIT 1", prefix+"_Area").Scan(&areaID)
	db.Exec("INSERT INTO locations (name, type, lat, lng, areaid) VALUES (?, 'Postcode', 52.5, -1.8, ?)", prefix+"_B25 8FF", areaID)
	var pcID uint64
	db.Raw("SELECT id FROM locations WHERE name = ? ORDER BY id DESC LIMIT 1", prefix+"_B25 8FF").Scan(&pcID)
	db.Exec("UPDATE messages SET locationid = ? WHERE id = ?", pcID, msgID)
	db.Exec("INSERT INTO items (name) VALUES (?)", prefix+"_Widget")
	var itemID uint64
	db.Raw("SELECT id FROM items WHERE name = ? ORDER BY id DESC LIMIT 1", prefix+"_Widget").Scan(&itemID)
	db.Exec("DELETE FROM messages_items WHERE msgid = ?", msgID)
	db.Exec("INSERT INTO messages_items (msgid, itemid) VALUES (?, ?)", msgID, itemID)

	// Set the subject to match what reconstruction would produce for type=Offer.
	db.Exec("UPDATE messages SET subject = ?, type = 'Offer' WHERE id = ?",
		"OFFER: "+prefix+"_Widget ("+prefix+"_Area "+prefix+"_B25)", msgID)

	// Owner changes type to Wanted (no explicit subject in request).
	body, _ := json.Marshal(map[string]interface{}{
		"id":   msgID,
		"type": "Wanted",
	})
	req := httptest.NewRequest("PATCH", "/api/message?jwt="+ownerToken, bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// Verify edit record was created with correct oldtype/newtype.
	var editID uint64
	var oldType, newType, oldSubject, newSubject *string
	db.Raw("SELECT id, oldtype, newtype, oldsubject, newsubject FROM messages_edits WHERE msgid = ? AND byuser = ? ORDER BY id DESC LIMIT 1",
		msgID, ownerID).Row().Scan(&editID, &oldType, &newType, &oldSubject, &newSubject)
	assert.NotZero(t, editID, "Edit record should be created for type change")
	assert.NotNil(t, oldType)
	assert.NotNil(t, newType)
	assert.Equal(t, "Offer", *oldType)
	assert.Equal(t, "Wanted", *newType)

	// Verify the reconstructed subject is captured.
	assert.NotNil(t, oldSubject)
	assert.NotNil(t, newSubject)
	assert.Contains(t, *oldSubject, "OFFER")
	assert.Contains(t, *newSubject, "WANTED")
}

func TestPatchMessageTypeChangeModCreatesEditRecord(t *testing.T) {
	// A moderator's type change must create an edit record, same as an owner's, so the
	// change is attributed (byuser) and the pre-edit value survives for the mod log's
	// historical reconstruction (buildGetLogsQuery in logs.go). Previously the write was
	// gated on "!isMod", so a moderator edit left no trace at all: the mod log's own
	// "original post" entry silently showed the post-edit value, and there was no way to
	// tell which moderator had made the change (Discourse 10162).
	prefix := uniquePrefix("msgmod_typemod")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, posterID, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	msgID := createPendingMessage(t, posterID, groupID, prefix)

	body, _ := json.Marshal(map[string]interface{}{
		"id":   msgID,
		"type": "Wanted",
	})
	req := httptest.NewRequest("PATCH", "/api/message?jwt="+modToken, bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var editCount int64
	db.Raw("SELECT COUNT(*) FROM messages_edits WHERE msgid = ? AND byuser = ?", msgID, modID).Scan(&editCount)
	assert.Equal(t, int64(1), editCount, "Mod type change should create an edit record attributed to the mod")
}

func TestPatchMessageSubjectChangeModCreatesEditRecordWithAttribution(t *testing.T) {
	// Reproduces Discourse 10162 post 10: a moderator edits a message's subject (e.g. to
	// strip flagged wording) and the mod log loses all trace of the pre-edit subject and
	// of who made the change. applyPatchMessageCore only wrote a messages_edits row
	// (which both drives logs.go's historical subject reconstruction and carries the
	// editor's user id) when the editor was the owner, never for a moderator.
	prefix := uniquePrefix("msgmod_subjmod")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, posterID, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	msgID := createPendingMessage(t, posterID, groupID, prefix)

	// Use a neutral placeholder for the pre-edit subject rather than any real flagged
	// wording - the test only needs to prove the pre-edit value is preserved and
	// attributed, not exercise any particular word.
	origSubject := prefix + " origsubject FLAGGEDWORD"
	cleanedSubject := prefix + " origsubject cleaned"
	db.Exec("UPDATE messages SET subject = ? WHERE id = ?", origSubject, msgID)

	body, _ := json.Marshal(map[string]interface{}{
		"id":      msgID,
		"subject": cleanedSubject,
	})
	req := httptest.NewRequest("PATCH", "/api/message?jwt="+modToken, bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var editID uint64
	var byuser uint64
	var oldSubject, newSubject *string
	var reviewRequired int
	db.Raw("SELECT id, byuser, oldsubject, newsubject, reviewrequired FROM messages_edits WHERE msgid = ? ORDER BY id DESC LIMIT 1", msgID).
		Row().Scan(&editID, &byuser, &oldSubject, &newSubject, &reviewRequired)

	assert.NotZero(t, editID, "Mod subject change should create an edit record")
	assert.Equal(t, modID, byuser, "Edit record should attribute the change to the editing moderator")
	require.NotNil(t, oldSubject)
	require.NotNil(t, newSubject)
	assert.Equal(t, origSubject, *oldSubject, "oldsubject should preserve the pre-edit wording")
	assert.Equal(t, cleanedSubject, *newSubject)
	assert.Equal(t, 0, reviewRequired, "A moderator's own edit should never be queued for mod review")
}

// --- Tests: RejectToDraft / BackToDraft ---

func TestRejectToDraftOwner(t *testing.T) {
	prefix := uniquePrefix("msg_r2d_own")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)
	_, token := CreateTestSession(t, userID)

	// Create an approved message.
	msgID := CreateTestMessage(t, userID, groupID, prefix+" item", 52.5, -1.8)

	// Verify it's in messages_groups.
	var mgCount int64
	db.Raw("SELECT COUNT(*) FROM messages_groups WHERE msgid = ?", msgID).Scan(&mgCount)
	require.Equal(t, int64(1), mgCount, "Message should be in messages_groups")

	// Call RejectToDraft as the message owner.
	body, _ := json.Marshal(map[string]interface{}{
		"id":     msgID,
		"action": "RejectToDraft",
	})
	req := httptest.NewRequest("POST", "/api/message?jwt="+token, bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	assert.Equal(t, float64(0), result["ret"])
	assert.Equal(t, "Offer", result["messagetype"])

	// Verify message is now in messages_drafts.
	var draftCount int64
	db.Raw("SELECT COUNT(*) FROM messages_drafts WHERE msgid = ?", msgID).Scan(&draftCount)
	assert.Equal(t, int64(1), draftCount, "Message should be in messages_drafts")

	// Verify message is no longer in messages_groups at all (hard-deleted; any
	// mod-applied hold was captured into messages_drafts.heldby instead - see
	// TestRejectToDraftPreservesModHold).
	db.Raw("SELECT COUNT(*) FROM messages_groups WHERE msgid = ?", msgID).Scan(&mgCount)
	assert.Equal(t, int64(0), mgCount, "Message should be removed from messages_groups")

	// Verify repost log entry was created.
	var logCount int64
	db.Raw("SELECT COUNT(*) FROM logs WHERE msgid = ? AND type = 'Message' AND subtype = 'Repost'", msgID).Scan(&logCount)
	assert.Equal(t, int64(1), logCount, "Repost log entry should exist")
}

func TestRejectToDraftPerGroup(t *testing.T) {
	prefix := uniquePrefix("msg_r2d_pg")
	db := database.DBConn

	groupA := CreateTestGroup(t, prefix+"_a")
	groupB := CreateTestGroup(t, prefix+"_b")
	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, userID, groupA, utils.ROLE_MEMBER)
	CreateTestMembership(t, userID, groupB, utils.ROLE_MEMBER)
	_, token := CreateTestSession(t, userID)

	// Message on both groups (groupA via CreateTestMessage, groupB added).
	msgID := CreateTestMessage(t, userID, groupA, prefix+" item", 52.5, -1.8)
	db.Exec("INSERT INTO messages_groups (msgid, groupid, arrival, collection, autoreposts) VALUES (?, ?, NOW(), 'Approved', 0)", msgID, groupB)

	// Give it global state we can check is preserved while still live elsewhere.
	db.Exec("UPDATE messages SET availableinitially = 3, availablenow = 1 WHERE id = ?", msgID)
	db.Exec("INSERT INTO messages_outcomes (msgid, outcome, timestamp) VALUES (?, 'Taken', NOW())", msgID)

	// RejectToDraft on groupA only.
	body, _ := json.Marshal(map[string]interface{}{
		"id":      msgID,
		"action":  "RejectToDraft",
		"groupid": groupA,
	})
	req := httptest.NewRequest("POST", "/api/message?jwt="+token, bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// groupA row gone (hard-deleted), groupB row untouched and still live.
	var countA, countB int64
	db.Raw("SELECT COUNT(*) FROM messages_groups WHERE msgid = ? AND groupid = ?", msgID, groupA).Scan(&countA)
	db.Raw("SELECT COUNT(*) FROM messages_groups WHERE msgid = ? AND groupid = ?", msgID, groupB).Scan(&countB)
	assert.Equal(t, int64(0), countA, "groupA row should be removed")
	assert.Equal(t, int64(1), countB, "groupB row should remain live")

	// Draft created for groupA.
	var draftCount int64
	db.Raw("SELECT COUNT(*) FROM messages_drafts WHERE msgid = ? AND groupid = ?", msgID, groupA).Scan(&draftCount)
	assert.Equal(t, int64(1), draftCount, "Draft should be created for groupA")

	// Global state must be UNTOUCHED while the message is still live on groupB.
	var outcomeCount int64
	db.Raw("SELECT COUNT(*) FROM messages_outcomes WHERE msgid = ?", msgID).Scan(&outcomeCount)
	assert.Equal(t, int64(1), outcomeCount, "Outcomes must not be cleared while still live on another group")
	var availablenow int
	db.Raw("SELECT availablenow FROM messages WHERE id = ?", msgID).Scan(&availablenow)
	assert.Equal(t, 1, availablenow, "availablenow must not be reset while still live on another group")

	// Now RejectToDraft on groupB — the last group. The message becomes a
	// fresh draft and its global state is reset.
	body2, _ := json.Marshal(map[string]interface{}{
		"id":      msgID,
		"action":  "RejectToDraft",
		"groupid": groupB,
	})
	req2 := httptest.NewRequest("POST", "/api/message?jwt="+token, bytes.NewBuffer(body2))
	req2.Header.Set("Content-Type", "application/json")
	resp2, err := getApp().Test(req2)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp2.StatusCode)

	db.Raw("SELECT COUNT(*) FROM messages_groups WHERE msgid = ?", msgID).Scan(&countB)
	assert.Equal(t, int64(0), countB, "No groups should remain")

	db.Raw("SELECT COUNT(*) FROM messages_outcomes WHERE msgid = ?", msgID).Scan(&outcomeCount)
	assert.Equal(t, int64(0), outcomeCount, "Outcomes should be cleared once fully redrafted")
	db.Raw("SELECT availablenow FROM messages WHERE id = ?", msgID).Scan(&availablenow)
	assert.Equal(t, 3, availablenow, "availablenow should reset to availableinitially once fully redrafted")
}

func TestRejectToDraftOwnerWithdrawsAllGroups(t *testing.T) {
	// When the owner withdraws their own message and no groupid is given, the
	// message is taken back to draft for ALL groups it's on.
	prefix := uniquePrefix("msg_r2d_all")
	db := database.DBConn

	groupA := CreateTestGroup(t, prefix+"_a")
	groupB := CreateTestGroup(t, prefix+"_b")
	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, userID, groupA, utils.ROLE_MEMBER)
	CreateTestMembership(t, userID, groupB, utils.ROLE_MEMBER)
	_, token := CreateTestSession(t, userID)

	msgID := CreateTestMessage(t, userID, groupA, prefix+" item", 52.5, -1.8)
	db.Exec("INSERT INTO messages_groups (msgid, groupid, arrival, collection, autoreposts) VALUES (?, ?, NOW(), 'Approved', 0)", msgID, groupB)
	db.Exec("UPDATE messages SET availableinitially = 2, availablenow = 1 WHERE id = ?", msgID)
	db.Exec("INSERT INTO messages_outcomes (msgid, outcome, timestamp) VALUES (?, 'Taken', NOW())", msgID)

	// RejectToDraft with NO groupid — owner withdrawing the whole message.
	body, _ := json.Marshal(map[string]interface{}{
		"id":     msgID,
		"action": "RejectToDraft",
	})
	req := httptest.NewRequest("POST", "/api/message?jwt="+token, bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// All groups removed (hard-deleted).
	var mgCount int64
	db.Raw("SELECT COUNT(*) FROM messages_groups WHERE msgid = ?", msgID).Scan(&mgCount)
	assert.Equal(t, int64(0), mgCount, "All groups should be removed when withdrawing without a groupid")

	// messages_drafts is unique per msgid, so exactly one draft row results.
	var draftCount int64
	db.Raw("SELECT COUNT(*) FROM messages_drafts WHERE msgid = ?", msgID).Scan(&draftCount)
	assert.Equal(t, int64(1), draftCount, "Exactly one draft row should exist (unique per msgid)")

	// Global state reset, since the message is no longer live anywhere.
	var outcomeCount int64
	db.Raw("SELECT COUNT(*) FROM messages_outcomes WHERE msgid = ?", msgID).Scan(&outcomeCount)
	assert.Equal(t, int64(0), outcomeCount, "Outcomes cleared on full withdrawal")
	var availablenow int
	db.Raw("SELECT availablenow FROM messages WHERE id = ?", msgID).Scan(&availablenow)
	assert.Equal(t, 2, availablenow, "availablenow reset to availableinitially on full withdrawal")
}

func TestRejectToDraftClearsExpiredDeadline(t *testing.T) {
	prefix := uniquePrefix("msg_r2d_dl")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)
	_, token := CreateTestSession(t, userID)

	msgID := CreateTestMessage(t, userID, groupID, prefix+" item", 52.5, -1.8)

	// Set an expired deadline.
	db.Exec("UPDATE messages SET deadline = '2020-01-01' WHERE id = ?", msgID)

	// Call RejectToDraft.
	body, _ := json.Marshal(map[string]interface{}{
		"id":     msgID,
		"action": "RejectToDraft",
	})
	req := httptest.NewRequest("POST", "/api/message?jwt="+token, bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// Verify deadline was cleared.
	var deadline *string
	db.Raw("SELECT deadline FROM messages WHERE id = ?", msgID).Scan(&deadline)
	assert.Nil(t, deadline, "Expired deadline should be cleared")
}

func TestRejectToDraftKeepsFutureDeadline(t *testing.T) {
	prefix := uniquePrefix("msg_r2d_futuredl")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)
	_, token := CreateTestSession(t, userID)

	msgID := CreateTestMessage(t, userID, groupID, prefix+" item", 52.5, -1.8)

	// Set a future deadline — should be preserved.
	futureDeadline := time.Now().AddDate(0, 0, 30).Format("2006-01-02")
	db.Exec("UPDATE messages SET deadline = ? WHERE id = ?", futureDeadline, msgID)

	body, _ := json.Marshal(map[string]interface{}{
		"id":     msgID,
		"action": "RejectToDraft",
	})
	req := httptest.NewRequest("POST", "/api/message?jwt="+token, bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var deadline *string
	db.Raw("SELECT DATE_FORMAT(deadline, '%Y-%m-%d') FROM messages WHERE id = ?", msgID).Scan(&deadline)
	require.NotNil(t, deadline, "Future deadline should be preserved")
	assert.Equal(t, futureDeadline, *deadline, "Future deadline value should be unchanged")
}

func TestRejectToDraftForbiddenForOtherUser(t *testing.T) {
	prefix := uniquePrefix("msg_r2d_forbid")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)

	otherID := CreateTestUser(t, prefix+"_other", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, otherID, groupID, utils.ROLE_MEMBER)
	_, otherToken := CreateTestSession(t, otherID)

	msgID := CreateTestMessage(t, ownerID, groupID, prefix+" item", 52.5, -1.8)

	// Another user (not owner, not mod) should be forbidden.
	body, _ := json.Marshal(map[string]interface{}{
		"id":     msgID,
		"action": "RejectToDraft",
	})
	req := httptest.NewRequest("POST", "/api/message?jwt="+otherToken, bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 403, resp.StatusCode)

	// Verify message is still in messages_groups.
	var mgCount int64
	db.Raw("SELECT COUNT(*) FROM messages_groups WHERE msgid = ?", msgID).Scan(&mgCount)
	assert.Equal(t, int64(1), mgCount, "Message should still be in messages_groups")
}

func TestBackToDraftAlias(t *testing.T) {
	prefix := uniquePrefix("msg_b2d_alias")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)
	_, token := CreateTestSession(t, userID)

	msgID := CreateTestMessage(t, userID, groupID, prefix+" item", 52.5, -1.8)

	// BackToDraft should work the same as RejectToDraft.
	body, _ := json.Marshal(map[string]interface{}{
		"id":     msgID,
		"action": "BackToDraft",
	})
	req := httptest.NewRequest("POST", "/api/message?jwt="+token, bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	assert.Equal(t, float64(0), result["ret"])

	// Verify message is now a draft.
	var draftCount int64
	db.Raw("SELECT COUNT(*) FROM messages_drafts WHERE msgid = ?", msgID).Scan(&draftCount)
	assert.Equal(t, int64(1), draftCount, "Message should be in messages_drafts")
}

func TestRejectToDraftFullRepostFlow(t *testing.T) {
	// This tests the complete repost flow: RejectToDraft → PATCH → JoinAndPost.
	prefix := uniquePrefix("msg_r2d_flow")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)
	_, token := CreateTestSession(t, userID)

	// Create an approved message with an old arrival.
	msgID := CreateTestMessage(t, userID, groupID, prefix+" item", 52.5, -1.8)
	db.Exec("UPDATE messages_groups SET arrival = DATE_SUB(NOW(), INTERVAL 30 DAY) WHERE msgid = ?", msgID)

	// Step 1: RejectToDraft.
	body1, _ := json.Marshal(map[string]interface{}{
		"id":     msgID,
		"action": "RejectToDraft",
	})
	req := httptest.NewRequest("POST", "/api/message?jwt="+token, bytes.NewBuffer(body1))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// Step 2: PATCH to update the message (simulating client edit).
	patchBody, _ := json.Marshal(map[string]interface{}{
		"id":       msgID,
		"textbody": "Updated description for repost",
	})
	req = httptest.NewRequest("PATCH", "/api/message?jwt="+token, bytes.NewBuffer(patchBody))
	req.Header.Set("Content-Type", "application/json")
	resp, err = getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// Step 3: JoinAndPost to resubmit.
	body3, _ := json.Marshal(map[string]interface{}{
		"id":     msgID,
		"action": "JoinAndPost",
	})
	req = httptest.NewRequest("POST", "/api/message?jwt="+token, bytes.NewBuffer(body3))
	req.Header.Set("Content-Type", "application/json")
	resp, err = getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	assert.Equal(t, float64(0), result["ret"])
	assert.Equal(t, float64(msgID), result["id"])

	// Verify message is back in messages_groups as Pending.
	var collection string
	db.Raw("SELECT collection FROM messages_groups WHERE msgid = ? AND groupid = ?", msgID, groupID).Scan(&collection)
	assert.Equal(t, "Pending", collection)

	// Verify draft was cleaned up.
	var draftCount int64
	db.Raw("SELECT COUNT(*) FROM messages_drafts WHERE msgid = ?", msgID).Scan(&draftCount)
	assert.Equal(t, int64(0), draftCount, "Draft should be cleaned up after resubmit")

	// Verify text was updated.
	var textbody string
	db.Raw("SELECT textbody FROM messages WHERE id = ?", msgID).Scan(&textbody)
	assert.Equal(t, "Updated description for repost", textbody)
}

func TestRejectToDraftPreservesModHold(t *testing.T) {
	// Discourse 9946/8: a moderator holds a pending post and mod-mails the
	// member asking them to improve it. The member edits and reposts the
	// same message (RejectToDraft -> PATCH -> JoinAndPost) without any mod
	// releasing the hold. The repost must not clear the mod's hold — the
	// post should still be Held, not visible in the queue as a fresh Pending
	// post no mod has looked at.
	prefix := uniquePrefix("r2d_hold")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, posterID, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, posterToken := CreateTestSession(t, posterID)
	_, modToken := CreateTestSession(t, modID)

	msgID := createPendingMessage(t, posterID, groupID, prefix)

	// Mod holds the message.
	holdBody, _ := json.Marshal(map[string]interface{}{
		"id":     msgID,
		"action": "Hold",
	})
	req := httptest.NewRequest("POST", "/api/message?jwt="+modToken, bytes.NewBuffer(holdBody))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var heldby uint64
	db.Raw("SELECT COALESCE(heldby, 0) FROM messages_groups WHERE msgid = ? AND groupid = ?", msgID, groupID).Scan(&heldby)
	require.Equal(t, modID, heldby, "message should be held by the mod before the member reposts")

	// Poster (owner, not a mod) edits and reposts their own held message.
	rtdBody, _ := json.Marshal(map[string]interface{}{
		"id":     msgID,
		"action": "RejectToDraft",
	})
	req = httptest.NewRequest("POST", "/api/message?jwt="+posterToken, bytes.NewBuffer(rtdBody))
	req.Header.Set("Content-Type", "application/json")
	resp, err = getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	patchBody, _ := json.Marshal(map[string]interface{}{
		"id":       msgID,
		"textbody": "Improved description after mod feedback",
	})
	req = httptest.NewRequest("PATCH", "/api/message?jwt="+posterToken, bytes.NewBuffer(patchBody))
	req.Header.Set("Content-Type", "application/json")
	resp, err = getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	joinBody, _ := json.Marshal(map[string]interface{}{
		"id":     msgID,
		"action": "JoinAndPost",
	})
	req = httptest.NewRequest("POST", "/api/message?jwt="+posterToken, bytes.NewBuffer(joinBody))
	req.Header.Set("Content-Type", "application/json")
	resp, err = getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// The repost must still be Pending (not silently Approved) and, critically,
	// must still be held by the same mod - a member edit must not clear a
	// mod-applied hold.
	var collection string
	db.Raw("SELECT collection FROM messages_groups WHERE msgid = ? AND groupid = ?", msgID, groupID).Scan(&collection)
	assert.Equal(t, "Pending", collection)

	db.Raw("SELECT COALESCE(heldby, 0) FROM messages_groups WHERE msgid = ? AND groupid = ?", msgID, groupID).Scan(&heldby)
	assert.Equal(t, modID, heldby, "hold must survive the member's edit-and-repost")
}

func TestRejectToDraftClearsOutcome(t *testing.T) {
	// When a message is moved back to draft for reposting, any existing outcome
	// (e.g. "Withdrawn") must be cleared so the reposted message starts fresh.
	prefix := uniquePrefix("r2d_outcome")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)
	_, token := CreateTestSession(t, userID)

	msgID := CreateTestMessage(t, userID, groupID, prefix+" item", 52.5, -1.8)

	// Set a previous outcome.
	db.Exec("INSERT INTO messages_outcomes (msgid, outcome) VALUES (?, 'Withdrawn')", msgID)
	db.Exec("INSERT INTO messages_outcomes_intended (msgid, outcome) VALUES (?, 'Repost') ON DUPLICATE KEY UPDATE outcome = VALUES(outcome)", msgID)

	var outcomeCount int64
	db.Raw("SELECT COUNT(*) FROM messages_outcomes WHERE msgid = ?", msgID).Scan(&outcomeCount)
	require.Equal(t, int64(1), outcomeCount, "Outcome should exist before RejectToDraft")

	// Call RejectToDraft.
	body, _ := json.Marshal(map[string]interface{}{
		"id":     msgID,
		"action": "RejectToDraft",
	})
	req := httptest.NewRequest("POST", "/api/message?jwt="+token, bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// Outcome should be cleared.
	db.Raw("SELECT COUNT(*) FROM messages_outcomes WHERE msgid = ?", msgID).Scan(&outcomeCount)
	assert.Equal(t, int64(0), outcomeCount, "Outcome should be cleared after RejectToDraft")

	var intendedCount int64
	db.Raw("SELECT COUNT(*) FROM messages_outcomes_intended WHERE msgid = ?", msgID).Scan(&intendedCount)
	assert.Equal(t, int64(0), intendedCount, "Intended outcome should be cleared after RejectToDraft")
}

func TestRejectToDraftResetsAvailablenow(t *testing.T) {
	// When a message is moved back to draft, availablenow is reset to
	// availableinitially and messages_by is cleared.
	prefix := uniquePrefix("r2d_avail")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	otherID := CreateTestUser(t, prefix+"_other", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, otherID, groupID, utils.ROLE_MEMBER)
	_, token := CreateTestSession(t, userID)

	msgID := CreateTestMessage(t, userID, groupID, prefix+" item", 52.5, -1.8)

	// Simulate the item being promised: set availablenow=0 and add a messages_by row.
	db.Exec("UPDATE messages SET availableinitially = 2, availablenow = 0 WHERE id = ?", msgID)
	db.Exec("INSERT INTO messages_by (msgid, userid, count) VALUES (?, ?, 2)", msgID, otherID)

	// Call RejectToDraft.
	body, _ := json.Marshal(map[string]interface{}{
		"id":     msgID,
		"action": "RejectToDraft",
	})
	req := httptest.NewRequest("POST", "/api/message?jwt="+token, bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// availablenow should be reset to availableinitially.
	var availnow int
	db.Raw("SELECT availablenow FROM messages WHERE id = ?", msgID).Scan(&availnow)
	assert.Equal(t, 2, availnow, "availablenow should be reset to availableinitially")

	// messages_by should be cleared.
	var byCount int64
	db.Raw("SELECT COUNT(*) FROM messages_by WHERE msgid = ?", msgID).Scan(&byCount)
	assert.Equal(t, int64(0), byCount, "messages_by should be cleared after RejectToDraft")
}

func TestJoinAndPostClearsOutcomeAndRecordsPosting(t *testing.T) {
	// When a message is submitted via JoinAndPost, any stale outcome is cleared
	// and a messages_postings row is inserted (V1 parity).
	prefix := uniquePrefix("jap_outcome")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)
	_, token := CreateTestSession(t, userID)

	msgID := CreateTestMessage(t, userID, groupID, prefix+" item", 52.5, -1.8)

	// Manually put the message into draft state (bypassing RejectToDraft).
	db.Exec("INSERT IGNORE INTO messages_drafts (msgid, groupid, userid) VALUES (?, ?, ?)", msgID, groupID, userID)
	db.Exec("DELETE FROM messages_groups WHERE msgid = ?", msgID)

	// Add a stale outcome that should be cleared on resubmit.
	db.Exec("INSERT INTO messages_outcomes (msgid, outcome) VALUES (?, 'Withdrawn')", msgID)

	// Call JoinAndPost.
	body, _ := json.Marshal(map[string]interface{}{
		"id":     msgID,
		"action": "JoinAndPost",
	})
	req := httptest.NewRequest("POST", "/api/message?jwt="+token, bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// Outcome should be cleared.
	var outcomeCount int64
	db.Raw("SELECT COUNT(*) FROM messages_outcomes WHERE msgid = ?", msgID).Scan(&outcomeCount)
	assert.Equal(t, int64(0), outcomeCount, "Outcome should be cleared by JoinAndPost")

	// messages_postings row should be inserted.
	var postingCount int64
	db.Raw("SELECT COUNT(*) FROM messages_postings WHERE msgid = ? AND groupid = ?", msgID, groupID).Scan(&postingCount)
	assert.Equal(t, int64(1), postingCount, "messages_postings row should be inserted by JoinAndPost")
}

func TestJoinAndPostSetsFromaddr(t *testing.T) {
	// V1 parity: submit() sets messages.fromaddr to the user's @users.ilovefreegle.org
	// proxy email. This is checked by auto-repost, chase-up, and other cron jobs via
	// Mail::ourDomain(). Go's JoinAndPost must do the same.
	prefix := uniquePrefix("jap_fromaddr")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)

	// Give the user a @users.ilovefreegle.org email (simulating V1's inventEmail).
	userEmail := prefix + "-" + fmt.Sprintf("%d", userID) + "@users.ilovefreegle.org"
	db.Exec("INSERT INTO users_emails (userid, email, preferred, added, validatetime) VALUES (?, ?, 0, NOW(), NOW())",
		userID, userEmail)

	// Create a draft message.
	db.Exec("INSERT INTO messages (fromuser, type, subject, textbody, message, arrival, date, source) VALUES (?, 'Offer', ?, 'Free chair', 'Free chair', NOW(), NOW(), 'Platform')",
		userID, prefix+" chair")
	var msgID uint64
	db.Raw("SELECT id FROM messages WHERE fromuser = ? ORDER BY id DESC LIMIT 1", userID).Scan(&msgID)
	require.NotZero(t, msgID)
	db.Exec("INSERT INTO messages_drafts (msgid, groupid, userid) VALUES (?, ?, ?)", msgID, groupID, userID)

	// Verify fromaddr is NULL before submit.
	var beforeAddr *string
	db.Raw("SELECT fromaddr FROM messages WHERE id = ?", msgID).Scan(&beforeAddr)
	assert.Nil(t, beforeAddr, "fromaddr should be NULL before JoinAndPost")

	// Submit via JoinAndPost.
	body, _ := json.Marshal(map[string]interface{}{
		"id":     msgID,
		"action": "JoinAndPost",
	})
	req := httptest.NewRequest("POST", "/api/message?jwt="+token, bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// Verify fromaddr is now set to the @users.ilovefreegle.org email.
	var afterAddr string
	db.Raw("SELECT COALESCE(fromaddr, '') FROM messages WHERE id = ?", msgID).Scan(&afterAddr)
	assert.Equal(t, userEmail, afterAddr, "fromaddr should be set to @users.ilovefreegle.org email after JoinAndPost")

	// Verify messages_history also uses the @users.ilovefreegle.org email.
	var histAddr string
	db.Raw("SELECT COALESCE(fromaddr, '') FROM messages_history WHERE msgid = ?", msgID).Scan(&histAddr)
	assert.Equal(t, userEmail, histAddr, "messages_history.fromaddr should use @users.ilovefreegle.org email")
}

func TestJoinAndPostInventsEmailWhenMissing(t *testing.T) {
	// V1 parity: when a user has no @users.ilovefreegle.org email, submit()
	// calls inventEmail() to create one. Go should do the same.
	prefix := uniquePrefix("jap_invent")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)

	// Ensure the user has NO @users.ilovefreegle.org email — only a regular one.
	db.Exec("DELETE FROM users_emails WHERE userid = ? AND email LIKE '%@users.ilovefreegle.org'", userID)

	// Create a draft message.
	db.Exec("INSERT INTO messages (fromuser, type, subject, textbody, message, arrival, date, source) VALUES (?, 'Offer', ?, 'Free table', 'Free table', NOW(), NOW(), 'Platform')",
		userID, prefix+" table")
	var msgID uint64
	db.Raw("SELECT id FROM messages WHERE fromuser = ? ORDER BY id DESC LIMIT 1", userID).Scan(&msgID)
	require.NotZero(t, msgID)
	db.Exec("INSERT INTO messages_drafts (msgid, groupid, userid) VALUES (?, ?, ?)", msgID, groupID, userID)

	// Submit via JoinAndPost.
	body, _ := json.Marshal(map[string]interface{}{
		"id":     msgID,
		"action": "JoinAndPost",
	})
	req := httptest.NewRequest("POST", "/api/message?jwt="+token, bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// Verify fromaddr was set and is on our domain.
	var afterAddr string
	db.Raw("SELECT COALESCE(fromaddr, '') FROM messages WHERE id = ?", msgID).Scan(&afterAddr)
	assert.Contains(t, afterAddr, "@users.ilovefreegle.org", "fromaddr should be on our domain")
	assert.Contains(t, afterAddr, fmt.Sprintf("-%d@", userID), "fromaddr should contain user ID")

	// Verify the invented email was also saved to users_emails.
	var emailCount int64
	db.Raw("SELECT COUNT(*) FROM users_emails WHERE userid = ? AND email = ?", userID, afterAddr).Scan(&emailCount)
	assert.Equal(t, int64(1), emailCount, "Invented email should be saved to users_emails")
}

func TestGetMessageItemLocationForMod(t *testing.T) {
	// When a mod views a message posted by another user, the API should
	// return item and location data (needed for the structured edit UI).
	prefix := uniquePrefix("MsgItemLoc")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)
	_, modToken := CreateTestSession(t, modID)

	// Create a message from the user with a location and item
	var locationID uint64
	db.Exec("INSERT INTO locations (name, type, lat, lng) VALUES (?, 'Postcode', 51.5, -0.1)",
		"PW_"+prefix+"_PC")
	db.Raw("SELECT id FROM locations WHERE name = ? ORDER BY id DESC LIMIT 1", "PW_"+prefix+"_PC").Scan(&locationID)
	assert.NotZero(t, locationID, "Location should be created")
	defer db.Exec("DELETE FROM locations WHERE id = ?", locationID)

	var msgID uint64
	db.Exec("INSERT INTO messages (fromuser, subject, textbody, message, type, source, locationid, sourceheader) VALUES (?, ?, ?, ?, ?, 'Platform', ?, 'Platform')",
		userID, "OFFER: Test Item ("+prefix+")", "Test body", "Test body", "Offer", locationID)
	db.Raw("SELECT id FROM messages WHERE fromuser = ? ORDER BY id DESC LIMIT 1", userID).Scan(&msgID)
	defer db.Exec("DELETE FROM messages WHERE id = ?", msgID)

	// Add to group
	db.Exec("INSERT INTO messages_groups (msgid, groupid, collection, arrival) VALUES (?, ?, 'Approved', NOW())", msgID, groupID)
	defer db.Exec("DELETE FROM messages_groups WHERE msgid = ?", msgID)

	// Create an item for the message
	itemName := "Test Item " + prefix
	var itemID uint64
	db.Exec("INSERT INTO items (name) VALUES (?)", itemName)
	db.Raw("SELECT id FROM items WHERE name = ? ORDER BY id DESC LIMIT 1", itemName).Scan(&itemID)
	db.Exec("INSERT INTO messages_items (msgid, itemid) VALUES (?, ?)", msgID, itemID)
	defer db.Exec("DELETE FROM messages_items WHERE msgid = ?", msgID)
	defer db.Exec("DELETE FROM items WHERE id = ?", itemID)

	// Fetch the message as the mod (not the owner)
	req := httptest.NewRequest("GET", fmt.Sprintf("/apiv2/message/%d?jwt=%s", msgID, modToken), nil)
	resp, _ := getApp().Test(req)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json2.Unmarshal(rsp(resp), &result)

	// Item should be present for mod viewing another user's message
	assert.NotNil(t, result["item"], "Item should be returned for mod viewing message")
	if result["item"] != nil {
		itemData := result["item"].(map[string]interface{})
		assert.Equal(t, itemName, itemData["name"])
	}

	// Location should be present for mod (precise postcode visible to mods)
	assert.NotNil(t, result["location"], "Location should be returned for mod viewing message")
}

func TestGetMessageWorryWords(t *testing.T) {
	prefix := uniquePrefix("msg_worry")
	db := database.DBConn

	// Create group and users.
	groupID := CreateTestGroup(t, prefix)
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, posterID, groupID, utils.ROLE_MEMBER)

	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	otherID := CreateTestUser(t, prefix+"_other", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, otherID, groupID, utils.ROLE_MEMBER)
	_, otherToken := CreateTestSession(t, otherID)

	// Insert a global worry word (use a simple word without special chars,
	// matching real worry words like "cocaine", "heroin" etc.).
	worryKeyword := "dangertest" + fmt.Sprintf("%d", time.Now().UnixNano()%100000)
	db.Exec("INSERT INTO concern_keywords (keyword, category, match_mode, scope, action) VALUES (?, 'substance_regulated', 'fuzzy', 'global', 'flag')", worryKeyword)
	defer db.Exec("DELETE FROM concern_keywords WHERE keyword = ?", worryKeyword)

	// Create a message whose subject contains the worry word.
	msgID := CreateTestMessage(t, posterID, groupID, "OFFER: "+worryKeyword+" near town", 52.5, -1.8)

	// 1. Fetch as mod — should see worry matches.
	resp, _ := getApp().Test(httptest.NewRequest("GET",
		fmt.Sprintf("/api/message/%d?jwt=%s", msgID, modToken), nil))
	assert.Equal(t, 200, resp.StatusCode)

	var msg map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&msg)

	worry, hasWorry := msg["worry"]
	assert.True(t, hasWorry, "Mod should see worry field")
	worryList := worry.([]interface{})
	assert.GreaterOrEqual(t, len(worryList), 1, "Should have at least 1 worry match")

	wm := worryList[0].(map[string]interface{})
	assert.Equal(t, worryKeyword, wm["word"])
	ww := wm["worryword"].(map[string]interface{})
	assert.Equal(t, worryKeyword, ww["keyword"])
	assert.Equal(t, "Regulated", ww["type"])

	// 2. Fetch as non-mod — should NOT see worry.
	resp2, _ := getApp().Test(httptest.NewRequest("GET",
		fmt.Sprintf("/api/message/%d?jwt=%s", msgID, otherToken), nil))
	assert.Equal(t, 200, resp2.StatusCode)

	var msg2 map[string]interface{}
	json.NewDecoder(resp2.Body).Decode(&msg2)

	_, hasWorry2 := msg2["worry"]
	assert.False(t, hasWorry2, "Non-mod should NOT see worry field")

	// 3. Test worry word in textbody (not subject).
	worryKeyword2 := "bodytest" + fmt.Sprintf("%d", time.Now().UnixNano()%100000)
	db.Exec("INSERT INTO concern_keywords (keyword, category, match_mode, scope, action) VALUES (?, 'substance_medicine', 'fuzzy', 'global', 'flag')", worryKeyword2)
	defer db.Exec("DELETE FROM concern_keywords WHERE keyword = ?", worryKeyword2)

	// Create message with clean subject but worry word in body.
	msgID2 := CreateTestMessage(t, posterID, groupID, "OFFER: harmless item", 52.5, -1.8)
	db.Exec("UPDATE messages SET textbody = ? WHERE id = ?",
		"This is a test body containing "+worryKeyword2+" in the text.", msgID2)

	resp3, _ := getApp().Test(httptest.NewRequest("GET",
		fmt.Sprintf("/api/message/%d?jwt=%s", msgID2, modToken), nil))
	assert.Equal(t, 200, resp3.StatusCode)

	var msg3 map[string]interface{}
	json.NewDecoder(resp3.Body).Decode(&msg3)

	worry3, hasWorry3 := msg3["worry"]
	assert.True(t, hasWorry3, "Mod should see worry for body match")
	worryList3 := worry3.([]interface{})
	assert.GreaterOrEqual(t, len(worryList3), 1)
	wm3 := worryList3[0].(map[string]interface{})
	assert.Equal(t, worryKeyword2, wm3["word"])
	ww3 := wm3["worryword"].(map[string]interface{})
	assert.Equal(t, "Medicine", ww3["type"])

	// 4. Test group-specific worry words via group settings.
	groupWorry := "grouptest" + fmt.Sprintf("%d", time.Now().UnixNano()%100000)
	db.Exec("UPDATE `groups` SET settings = JSON_SET(COALESCE(settings, '{}'), '$.spammers', JSON_OBJECT('worrywords', ?)) WHERE id = ?",
		groupWorry, groupID)
	defer db.Exec("UPDATE `groups` SET settings = JSON_REMOVE(settings, '$.spammers') WHERE id = ?", groupID)

	msgID3 := CreateTestMessage(t, posterID, groupID, "OFFER: "+groupWorry+" here", 52.5, -1.8)

	resp4, _ := getApp().Test(httptest.NewRequest("GET",
		fmt.Sprintf("/api/message/%d?jwt=%s", msgID3, modToken), nil))
	assert.Equal(t, 200, resp4.StatusCode)

	var msg4 map[string]interface{}
	json.NewDecoder(resp4.Body).Decode(&msg4)

	worry4, hasWorry4 := msg4["worry"]
	assert.True(t, hasWorry4, "Mod should see group-specific worry match")
	worryList4 := worry4.([]interface{})
	assert.GreaterOrEqual(t, len(worryList4), 1)
	wm4 := worryList4[0].(map[string]interface{})
	assert.Equal(t, strings.ToLower(groupWorry), wm4["word"])
	ww4 := wm4["worryword"].(map[string]interface{})
	assert.Equal(t, "Review", ww4["type"])

	// 5. Test Allowed words are excluded.
	allowedWord := "allowtest" + fmt.Sprintf("%d", time.Now().UnixNano()%100000)
	db.Exec("INSERT INTO concern_keywords (keyword, category, match_mode, scope, action) VALUES (?, 'allowed', 'fuzzy', 'global', 'flag')", allowedWord)
	db.Exec("INSERT INTO concern_keywords (keyword, category, match_mode, scope, action) VALUES (?, 'substance_regulated', 'fuzzy', 'global', 'flag')", allowedWord+"x")
	defer db.Exec("DELETE FROM concern_keywords WHERE keyword IN (?, ?)", allowedWord, allowedWord+"x")

	// Create message with just the allowed word — should NOT trigger worry.
	msgID4 := CreateTestMessage(t, posterID, groupID, "OFFER: "+allowedWord+" only", 52.5, -1.8)
	db.Exec("UPDATE messages SET textbody = ? WHERE id = ?", "Just "+allowedWord+" nothing else", msgID4)

	resp5, _ := getApp().Test(httptest.NewRequest("GET",
		fmt.Sprintf("/api/message/%d?jwt=%s", msgID4, modToken), nil))
	assert.Equal(t, 200, resp5.StatusCode)

	var msg5 map[string]interface{}
	json.NewDecoder(resp5.Body).Decode(&msg5)

	// The allowed word itself should not appear as a worry match.
	if worry5, hasWorry5 := msg5["worry"]; hasWorry5 {
		worryList5 := worry5.([]interface{})
		for _, w := range worryList5 {
			wm5 := w.(map[string]interface{})
			assert.NotEqual(t, allowedWord, wm5["word"], "Allowed word should not be a worry match")
		}
	}

	// 6. Test case-insensitive matching.
	msgID5 := CreateTestMessage(t, posterID, groupID, "OFFER: "+strings.ToUpper(worryKeyword)+" HERE", 52.5, -1.8)

	resp6, _ := getApp().Test(httptest.NewRequest("GET",
		fmt.Sprintf("/api/message/%d?jwt=%s", msgID5, modToken), nil))
	assert.Equal(t, 200, resp6.StatusCode)

	var msg6 map[string]interface{}
	json.NewDecoder(resp6.Body).Decode(&msg6)

	_, hasWorry6 := msg6["worry"]
	assert.True(t, hasWorry6, "Case-insensitive match should trigger worry")
}

// A whitelist phrase is stored as a LITERAL allowed row (place names like a district), not a
// fuzzy one. The display check used to load only fuzzy rows, so such a phrase did nothing and
// the flag word inside it kept flagging the post.
func TestGetMessageWorryWordsLiteralAllowedPhrase(t *testing.T) {
	prefix := uniquePrefix("msg_worry_lit")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, posterID, groupID, utils.ROLE_MEMBER)

	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	suffix := fmt.Sprintf("%d", time.Now().UnixNano()%100000)
	flagWord := "zorbtest" + suffix
	phrase := flagWord + " Quarter"
	db.Exec("INSERT INTO concern_keywords (keyword, category, match_mode, scope, action) VALUES (?, 'review', 'fuzzy', 'global', 'flag')", flagWord)
	db.Exec("INSERT INTO concern_keywords (keyword, category, match_mode, scope, action) VALUES (?, 'allowed', 'literal', 'global', 'flag')", phrase)
	defer db.Exec("DELETE FROM concern_keywords WHERE keyword IN (?, ?)", flagWord, phrase)

	worryFor := func(subject string) []interface{} {
		msgID := CreateTestMessage(t, posterID, groupID, subject, 52.5, -1.8)
		resp, _ := getApp().Test(httptest.NewRequest("GET",
			fmt.Sprintf("/api/message/%d?jwt=%s", msgID, modToken), nil))
		assert.Equal(t, 200, resp.StatusCode)
		var msg map[string]interface{}
		json.NewDecoder(resp.Body).Decode(&msg)
		if w, ok := msg["worry"]; ok {
			return w.([]interface{})
		}
		return nil
	}

	assert.Empty(t, worryFor("OFFER: Lamp ("+phrase+" B4)"), "A literal allowed phrase must silence the flag word inside it")
	assert.NotEmpty(t, worryFor("OFFER: Lamp ("+flagWord+" B4)"), "The flag word on its own must still flag")
}

func TestPatchMessageDeadline(t *testing.T) {
	prefix := uniquePrefix("msgmod_deadline")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)
	_, ownerToken := CreateTestSession(t, ownerID)

	msgID := createPendingMessage(t, ownerID, groupID, prefix)

	// Set a deadline.
	body := map[string]interface{}{
		"id":       msgID,
		"deadline": "2026-06-01",
	}
	bodyBytes, _ := json.Marshal(body)
	req := httptest.NewRequest("PATCH", "/api/message?jwt="+ownerToken, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// Verify deadline was saved.
	var deadline *string
	db.Raw("SELECT DATE_FORMAT(deadline, '%Y-%m-%d') FROM messages WHERE id = ?", msgID).Scan(&deadline)
	assert.NotNil(t, deadline)
	assert.Equal(t, "2026-06-01", *deadline)

	// Clear the deadline by setting to empty string.
	body2 := map[string]interface{}{
		"id":       msgID,
		"deadline": "",
	}
	bodyBytes2, _ := json.Marshal(body2)
	req2 := httptest.NewRequest("PATCH", "/api/message?jwt="+ownerToken, bytes.NewBuffer(bodyBytes2))
	req2.Header.Set("Content-Type", "application/json")
	resp2, err2 := getApp().Test(req2)
	assert.NoError(t, err2)
	assert.Equal(t, 200, resp2.StatusCode)

	// Verify deadline is now NULL.
	var deadline2 *string
	db.Raw("SELECT deadline FROM messages WHERE id = ?", msgID).Scan(&deadline2)
	assert.Nil(t, deadline2, "Deadline should be NULL after clearing")
}

func TestGetMessageWorryWordsGroupMod(t *testing.T) {
	// Verify that a group-level moderator (systemrole=User, membership role=Moderator)
	// can see worry words. This tests the fix where worry words are shown
	// to any group mod, not just system-level mods.
	prefix := uniquePrefix("msg_worry_grpmod")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, posterID, groupID, utils.ROLE_MEMBER)

	// Create a group-level mod: systemrole='User' but membership role='Moderator'.
	groupModID := CreateTestUser(t, prefix+"_grpmod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, groupModID, groupID, utils.ROLE_MODERATOR)
	_, groupModToken := CreateTestSession(t, groupModID)

	// Insert a unique worry word.
	worryKeyword := "grpmodworry" + fmt.Sprintf("%d", time.Now().UnixNano()%100000)
	db.Exec("INSERT INTO concern_keywords (keyword, category, match_mode, scope, action) VALUES (?, 'substance_regulated', 'fuzzy', 'global', 'flag')", worryKeyword)
	defer db.Exec("DELETE FROM concern_keywords WHERE keyword = ?", worryKeyword)

	// Create message containing the worry word.
	msgID := CreateTestMessage(t, posterID, groupID, "OFFER: "+worryKeyword+" near here", 52.5, -1.8)

	// Fetch as group-level mod — should see worry words.
	resp, _ := getApp().Test(httptest.NewRequest("GET",
		fmt.Sprintf("/api/message/%d?jwt=%s", msgID, groupModToken), nil))
	assert.Equal(t, 200, resp.StatusCode)

	var msg map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&msg)

	worry, hasWorry := msg["worry"]
	assert.True(t, hasWorry, "Group-level mod (systemrole=User) should see worry field")
	worryList := worry.([]interface{})
	assert.GreaterOrEqual(t, len(worryList), 1, "Should have at least 1 worry match")

	wm := worryList[0].(map[string]interface{})
	assert.Equal(t, worryKeyword, wm["word"])
	ww := wm["worryword"].(map[string]interface{})
	assert.Equal(t, worryKeyword, ww["keyword"])
	assert.Equal(t, "Regulated", ww["type"])
}

// TestMessagePostWritesHistory verifies that the JoinAndPost submit path writes a messages_history row.
// V1 parity: Message::save() does INSERT IGNORE INTO messages_history when a message is posted.
func TestMessagePostWritesHistory(t *testing.T) {
	prefix := uniquePrefix("msg_hist")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)

	// Create a draft message.
	db.Exec("INSERT INTO messages (fromuser, type, subject, textbody, message, arrival, date, source) VALUES (?, 'Offer', 'Offer: History test chair', 'A free chair', 'A free chair', NOW(), NOW(), 'Platform')", userID)
	var msgID uint64
	db.Raw("SELECT id FROM messages WHERE fromuser = ? ORDER BY id DESC LIMIT 1", userID).Scan(&msgID)
	require.NotZero(t, msgID, "Failed to create draft message")
	db.Exec("INSERT INTO messages_drafts (msgid, groupid, userid) VALUES (?, ?, ?)", msgID, groupID, userID)

	// Submit via JoinAndPost.
	body, _ := json.Marshal(map[string]interface{}{
		"id":     msgID,
		"action": "JoinAndPost",
	})
	req := httptest.NewRequest("POST", fmt.Sprintf("/api/message?jwt=%s", token), bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// Verify a messages_history row was created for this message+group.
	var histCount int64
	db.Raw("SELECT COUNT(*) FROM messages_history WHERE msgid = ? AND groupid = ? AND source = 'Platform' AND fromuser = ?",
		msgID, groupID, userID).Scan(&histCount)
	assert.Equal(t, int64(1), histCount, "JoinAndPost should insert a messages_history row")

	// Verify the subject was recorded.
	var histSubject *string
	db.Raw("SELECT subject FROM messages_history WHERE msgid = ? AND groupid = ?", msgID, groupID).Scan(&histSubject)
	assert.NotNil(t, histSubject)
	assert.Equal(t, "Offer: History test chair", *histSubject)

	// Verify fromip was recorded in messages_history.
	var histFromip *string
	db.Raw("SELECT fromip FROM messages_history WHERE msgid = ? AND groupid = ?", msgID, groupID).Scan(&histFromip)
	assert.NotNil(t, histFromip, "JoinAndPost should record fromip in messages_history")
}

// TestJoinAndPostLogsReceived verifies that JoinAndPost writes a Received log entry
// with V1 parity: byuser is NULL and text is the RFC822 Message-Id header.
func TestJoinAndPostLogsReceived(t *testing.T) {
	prefix := uniquePrefix("jap_rcvd")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)

	// Create draft with a messageid so we can assert text==messageid.
	wantMessageID := fmt.Sprintf("<%s@test.freegle.local>", prefix)
	db.Exec("INSERT INTO messages (fromuser, type, subject, textbody, message, arrival, date, source, messageid) VALUES (?, 'Offer', 'Offer: Test sofa', 'Free sofa', 'Free sofa', NOW(), NOW(), 'Platform', ?)",
		userID, wantMessageID)
	var msgID uint64
	db.Raw("SELECT id FROM messages WHERE fromuser = ? ORDER BY id DESC LIMIT 1", userID).Scan(&msgID)
	require.NotZero(t, msgID)
	db.Exec("INSERT INTO messages_drafts (msgid, groupid, userid) VALUES (?, ?, ?)", msgID, groupID, userID)

	// Submit via JoinAndPost.
	body, _ := json.Marshal(map[string]interface{}{
		"id":     msgID,
		"action": "JoinAndPost",
	})
	req := httptest.NewRequest("POST", "/api/message?jwt="+token, bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// Verify a Received log entry was written with V1-parity fields.
	type logRow struct {
		Byuser *uint64
		Text   string
	}
	var rows []logRow
	db.Raw("SELECT byuser, text FROM logs WHERE type = ? AND subtype = ? AND `user` = ? AND msgid = ? AND groupid = ?",
		log.LOG_TYPE_MESSAGE, log.LOG_SUBTYPE_RECEIVED, userID, msgID, groupID).Scan(&rows)
	require.Equal(t, 1, len(rows), "JoinAndPost should create exactly one Message/Received log")
	assert.Nil(t, rows[0].Byuser, "Received log should have byuser=NULL (V1 parity)")
	assert.Equal(t, wantMessageID, rows[0].Text, "Received log text should be the RFC822 Message-Id (V1 parity)")
}

// TestMessageEditRecordsAllColumns verifies that the PATCH /message edit path records
// olditems, newitems, oldimages, newimages, oldlocation, newlocation in messages_edits.
// V1 parity: Message::save() inserts all 15 columns into messages_edits.
func TestMessageEditRecordsAllColumns(t *testing.T) {
	prefix := uniquePrefix("msg_edit_full")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)
	_, ownerToken := CreateTestSession(t, ownerID)

	// Create a message with an item and a known locationid.
	db.Exec("INSERT INTO locations (name, type, lat, lng) VALUES (?, 'Point', 52.5, -1.8)", prefix+"_Area")
	var areaID uint64
	db.Raw("SELECT id FROM locations WHERE name = ? ORDER BY id DESC LIMIT 1", prefix+"_Area").Scan(&areaID)
	db.Exec("INSERT INTO locations (name, type, lat, lng, areaid) VALUES (?, 'Postcode', 52.5, -1.8, ?)", prefix+"_B25 8FF", areaID)
	var pcID uint64
	db.Raw("SELECT id FROM locations WHERE name = ? ORDER BY id DESC LIMIT 1", prefix+"_B25 8FF").Scan(&pcID)

	db.Exec("INSERT INTO items (name) VALUES (?)", prefix+"_Sofa")
	var itemID uint64
	db.Raw("SELECT id FROM items WHERE name = ? ORDER BY id DESC LIMIT 1", prefix+"_Sofa").Scan(&itemID)
	require.NotZero(t, itemID)

	msgID := createPendingMessage(t, ownerID, groupID, prefix)
	db.Exec("UPDATE messages SET locationid = ? WHERE id = ?", pcID, msgID)
	db.Exec("INSERT IGNORE INTO messages_items (msgid, itemid) VALUES (?, ?)", msgID, itemID)

	// Create a new item to edit to (so items change).
	db.Exec("INSERT INTO items (name) VALUES (?)", prefix+"_Chair")
	var newItemID uint64
	db.Raw("SELECT id FROM items WHERE name = ? ORDER BY id DESC LIMIT 1", prefix+"_Chair").Scan(&newItemID)
	require.NotZero(t, newItemID)

	// Create a new location to edit to.
	db.Exec("INSERT INTO locations (name, type, lat, lng) VALUES (?, 'Point', 53.0, -2.0)", prefix+"_NewArea")
	var newAreaID uint64
	db.Raw("SELECT id FROM locations WHERE name = ? ORDER BY id DESC LIMIT 1", prefix+"_NewArea").Scan(&newAreaID)
	db.Exec("INSERT INTO locations (name, type, lat, lng, areaid) VALUES (?, 'Postcode', 53.0, -2.0, ?)", prefix+"_M1 1AA", newAreaID)
	var newPcID uint64
	db.Raw("SELECT id FROM locations WHERE name = ? ORDER BY id DESC LIMIT 1", prefix+"_M1 1AA").Scan(&newPcID)

	// PATCH the message: change item and location.
	body, _ := json.Marshal(map[string]interface{}{
		"id":         msgID,
		"item":       prefix + "_Chair",
		"locationid": newPcID,
	})
	req := httptest.NewRequest("PATCH", fmt.Sprintf("/api/message?jwt=%s", ownerToken), bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// Verify edit record was created.
	var editID uint64
	var oldItems, newItems, oldLocation, newLocation *string
	row := db.Raw("SELECT id, olditems, newitems, CAST(oldlocation AS CHAR), CAST(newlocation AS CHAR) FROM messages_edits WHERE msgid = ? AND byuser = ? ORDER BY id DESC LIMIT 1",
		msgID, ownerID).Row()
	err = row.Scan(&editID, &oldItems, &newItems, &oldLocation, &newLocation)
	assert.NoError(t, err)
	assert.NotZero(t, editID, "Edit record should be created")

	// Verify items were recorded.
	assert.NotNil(t, oldItems, "olditems should be set")
	assert.NotNil(t, newItems, "newitems should be set")
	assert.Contains(t, *oldItems, fmt.Sprintf("%d", itemID), "olditems should contain original item ID")
	assert.Contains(t, *newItems, fmt.Sprintf("%d", newItemID), "newitems should contain new item ID")

	// Verify location was recorded.
	assert.NotNil(t, oldLocation, "oldlocation should be set")
	assert.NotNil(t, newLocation, "newlocation should be set")
	assert.Equal(t, fmt.Sprintf("%d", pcID), *oldLocation, "oldlocation should be original postcode location ID")
	assert.Equal(t, fmt.Sprintf("%d", newPcID), *newLocation, "newlocation should be new postcode location ID")
}

// TestMessageAiDeclinedWritesTable is a gap documentation test.
// V1 line 3999: INSERT IGNORE INTO messages_ai_declined (msgid) when AI check declines a message.
// Go V2 has NO AI service integration in the web post path — this functionality is entirely absent.
// This test verifies the table exists and is writable (documents the gap without requiring AI).
func TestMessageAiDeclinedWritesTable(t *testing.T) {
	prefix := uniquePrefix("msg_ai_dec")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)
	msgID := CreateTestMessage(t, userID, groupID, prefix+" AI declined item", 55.9533, -3.1883)

	// Directly insert into messages_ai_declined to verify the table is writable.
	// In V1, this is done by the AI spam check when it declines a message.
	// In V2 Go, there is no AI check integration — this is a known parity gap.
	result := db.Exec("INSERT IGNORE INTO messages_ai_declined (msgid) VALUES (?)", msgID)
	assert.NoError(t, result.Error, "messages_ai_declined table should accept inserts")

	// Verify the row was written.
	var count int64
	db.Raw("SELECT COUNT(*) FROM messages_ai_declined WHERE msgid = ?", msgID).Scan(&count)
	assert.Equal(t, int64(1), count, "messages_ai_declined should have a row for the message")

	// NOTE: Gap — Go V2 never calls an AI service for web-posted messages.
	// V1 checks messages against an AI model and inserts into messages_ai_declined when declined.
	// The Go implementation would need to call an AI service and insert here when the AI declines.
}

func TestGetMessagePostings(t *testing.T) {
	prefix := uniquePrefix("MsgPostings")
	db := database.DBConn

	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	_, modToken := CreateTestSession(t, modID)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)

	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)

	msgID := CreateTestMessage(t, userID, groupID, "OFFER: Test Postings Item", 55.9533, -3.1883)

	// Add a posting record.
	db.Exec("INSERT INTO messages_postings (msgid, groupid, date) VALUES (?, ?, NOW() - INTERVAL 2 DAY)", msgID, groupID)

	// Mod fetches the message — should include postings.
	url := fmt.Sprintf("/api/message/%d?jwt=%s", msgID, modToken)
	req := httptest.NewRequest("GET", url, nil)
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var msg map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&msg)

	postings, ok := msg["postings"].([]interface{})
	assert.True(t, ok, "postings should be an array")
	assert.GreaterOrEqual(t, len(postings), 1, "should have at least one posting")

	posting := postings[0].(map[string]interface{})
	assert.Equal(t, float64(msgID), posting["msgid"])
	assert.Equal(t, float64(groupID), posting["groupid"])
	assert.NotEmpty(t, posting["date"])
	assert.NotEmpty(t, posting["namedisplay"])
}

func TestPatchMessageEditReviewRequiredModeratedMember(t *testing.T) {
	// V1 parity: moderated member editing an APPROVED message → edit succeeds
	// but reviewrequired=1 in messages_edits (mod gets notified to review).
	prefix := uniquePrefix("msgedit_review_mod")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)
	_, ownerToken := CreateTestSession(t, ownerID)

	// Set member to moderated posting status.
	db.Exec("UPDATE memberships SET ourPostingStatus = 'MODERATED' WHERE userid = ? AND groupid = ?", ownerID, groupID)

	// Create an APPROVED message (edits of approved messages by moderated members need review).
	msgID := createPendingMessage(t, ownerID, groupID, prefix)
	db.Exec("UPDATE messages_groups SET collection = 'Approved' WHERE msgid = ? AND groupid = ?", msgID, groupID)

	// Clean up any prior edits for this message.
	db.Exec("DELETE FROM messages_edits WHERE msgid = ?", msgID)

	body := map[string]interface{}{
		"id":      msgID,
		"subject": prefix + " edited subject",
	}
	bodyBytes, _ := json.Marshal(body)
	req := httptest.NewRequest("PATCH", "/api/message?jwt="+ownerToken, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode, "Edit should succeed (not blocked)")

	// Verify reviewrequired=1 was set in messages_edits.
	var reviewRequired int
	db.Raw("SELECT reviewrequired FROM messages_edits WHERE msgid = ? ORDER BY id DESC LIMIT 1", msgID).Scan(&reviewRequired)
	assert.Equal(t, 1, reviewRequired, "Moderated member editing approved message should set reviewrequired=1")
}

func TestPatchMessageEditNoReviewUnmoderatedMember(t *testing.T) {
	// V1 parity: unmoderated (DEFAULT) member editing an APPROVED message → edit succeeds
	// and reviewrequired=0 (no mod notification needed).
	prefix := uniquePrefix("msgedit_noreview_unmod")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)
	_, ownerToken := CreateTestSession(t, ownerID)

	// Set member to DEFAULT posting status (unmoderated).
	db.Exec("UPDATE memberships SET ourPostingStatus = 'DEFAULT' WHERE userid = ? AND groupid = ?", ownerID, groupID)

	// Ensure the group is NOT moderated.
	db.Exec("UPDATE `groups` SET settings = JSON_SET(COALESCE(settings, '{}'), '$.moderated', 0, '$.closed', 0) WHERE id = ?", groupID)

	// Create an APPROVED message.
	msgID := createPendingMessage(t, ownerID, groupID, prefix)
	db.Exec("UPDATE messages_groups SET collection = 'Approved' WHERE msgid = ? AND groupid = ?", msgID, groupID)

	// Clean up any prior edits.
	db.Exec("DELETE FROM messages_edits WHERE msgid = ?", msgID)

	body := map[string]interface{}{
		"id":      msgID,
		"subject": prefix + " edited subject",
	}
	bodyBytes, _ := json.Marshal(body)
	req := httptest.NewRequest("PATCH", "/api/message?jwt="+ownerToken, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode, "Edit should succeed")

	// Verify reviewrequired=0 (no review needed for unmoderated member).
	var reviewRequired int
	db.Raw("SELECT reviewrequired FROM messages_edits WHERE msgid = ? ORDER BY id DESC LIMIT 1", msgID).Scan(&reviewRequired)
	assert.Equal(t, 0, reviewRequired, "Unmoderated member editing approved message should set reviewrequired=0")
}

func TestPatchMessageEditNoReviewPendingMessage(t *testing.T) {
	// V1 parity: moderated member editing a PENDING message → edit succeeds
	// and reviewrequired=0 (message isn't approved yet, so no retrospective review needed).
	prefix := uniquePrefix("msgedit_noreview_pend")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)
	_, ownerToken := CreateTestSession(t, ownerID)

	// Set member to moderated posting status.
	db.Exec("UPDATE memberships SET ourPostingStatus = 'MODERATED' WHERE userid = ? AND groupid = ?", ownerID, groupID)

	// Create a PENDING message (stays as Pending from createPendingMessage).
	msgID := createPendingMessage(t, ownerID, groupID, prefix)

	// Clean up any prior edits.
	db.Exec("DELETE FROM messages_edits WHERE msgid = ?", msgID)

	body := map[string]interface{}{
		"id":      msgID,
		"subject": prefix + " edited subject",
	}
	bodyBytes, _ := json.Marshal(body)
	req := httptest.NewRequest("PATCH", "/api/message?jwt="+ownerToken, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode, "Edit should succeed")

	// Verify reviewrequired=0 (pending messages don't need review — they're already pending).
	var reviewRequired int
	db.Raw("SELECT reviewrequired FROM messages_edits WHERE msgid = ? ORDER BY id DESC LIMIT 1", msgID).Scan(&reviewRequired)
	assert.Equal(t, 0, reviewRequired, "Moderated member editing pending message should set reviewrequired=0")
}

func TestPatchMessageEditReviewRequiredGroupModerated(t *testing.T) {
	// V1 parity: when the GROUP is set to moderate all posts, even a DEFAULT-status
	// member's edit of an approved message should set reviewrequired=1.
	prefix := uniquePrefix("msgedit_review_grpmod")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)
	_, ownerToken := CreateTestSession(t, ownerID)

	// Member has DEFAULT posting status (normally unmoderated).
	db.Exec("UPDATE memberships SET ourPostingStatus = 'DEFAULT' WHERE userid = ? AND groupid = ?", ownerID, groupID)

	// But the group itself is set to moderate all posts.
	db.Exec("UPDATE `groups` SET settings = JSON_SET(COALESCE(settings, '{}'), '$.moderated', 1) WHERE id = ?", groupID)

	// Create an APPROVED message.
	msgID := createPendingMessage(t, ownerID, groupID, prefix)
	db.Exec("UPDATE messages_groups SET collection = 'Approved' WHERE msgid = ? AND groupid = ?", msgID, groupID)

	// Clean up any prior edits.
	db.Exec("DELETE FROM messages_edits WHERE msgid = ?", msgID)

	body := map[string]interface{}{
		"id":      msgID,
		"subject": prefix + " edited subject",
	}
	bodyBytes, _ := json.Marshal(body)
	req := httptest.NewRequest("PATCH", "/api/message?jwt="+ownerToken, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode, "Edit should succeed")

	// Verify reviewrequired=1 (group-level moderation overrides individual status).
	var reviewRequired int
	db.Raw("SELECT reviewrequired FROM messages_edits WHERE msgid = ? ORDER BY id DESC LIMIT 1", msgID).Scan(&reviewRequired)
	assert.Equal(t, 1, reviewRequired, "Group-moderated edit of approved message should set reviewrequired=1")
}

// TestPatchMessageTextEditResetsContentCheck: a message that has already passed the
// automated content-check (contentcheck_checked_at stamped, e.g. because it was
// approved) must be re-queued for a fresh check when the owner edits its textbody.
// Without this, content added via an edit (worry words, phone numbers, banned
// keywords, ...) is never scanned by ContentCheckService.processUnprocessed() and
// the automated moderation filters silently skip edited content forever, catchable
// only by a mod noticing it manually.
//
// The re-queue is a stamp on messages.editedat, not a wipe of the check stamp,
// which is what it used to be. The check stamp is also what makes a Pending post
// visible to moderators, so clearing it took a post out of the queue of the
// moderator who had just edited it until the batch pass re-stamped it (Discourse
// 10001). What the batch picks up is now "never checked OR edited since checked"
// (editedat > contentcheck_checked_at), so the re-check still happens.
func TestPatchMessageTextEditResetsContentCheck(t *testing.T) {
	prefix := uniquePrefix("msgedit_recheck_text")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)
	_, ownerToken := CreateTestSession(t, ownerID)

	msgID := createPendingMessage(t, ownerID, groupID, prefix)
	// Stamped in the past, so the edit is strictly newer even at TIMESTAMP's
	// one-second resolution.
	db.Exec("UPDATE messages_groups SET collection = 'Approved', contentcheck_checked_at = NOW() - INTERVAL 5 MINUTE, contentcheck_reasons = ? WHERE msgid = ? AND groupid = ?",
		`[{"check":"Vague","detail":"stale reason from the original check"}]`, msgID, groupID)

	var checkedAtSet bool
	db.Raw("SELECT contentcheck_checked_at IS NOT NULL FROM messages_groups WHERE msgid = ? AND groupid = ?", msgID, groupID).Scan(&checkedAtSet)
	require.True(t, checkedAtSet, "test setup: message should start already content-checked")

	body := map[string]interface{}{
		"id":       msgID,
		"textbody": prefix + " edited body with newly added content",
	}
	bodyBytes, _ := json.Marshal(body)
	req := httptest.NewRequest("PATCH", "/api/message?jwt="+ownerToken, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode, "Edit should succeed")

	var checkedAtStillSet, recheckQueued bool
	var reasons *string
	db.Raw("SELECT mg.contentcheck_checked_at IS NOT NULL, m.editedat > mg.contentcheck_checked_at, mg.contentcheck_reasons FROM messages m JOIN messages_groups mg ON mg.msgid = m.id WHERE m.id = ? AND mg.groupid = ?", msgID, groupID).
		Row().Scan(&checkedAtStillSet, &recheckQueued, &reasons)
	assert.True(t, recheckQueued, "editing the textbody should stamp editedat past the check so the batch job re-checks the new content")
	assert.True(t, checkedAtStillSet, "the check stamp must survive the edit - it is what keeps a Pending post visible to mods")
	assert.Nil(t, reasons, "stale contentcheck_reasons from the pre-edit check should be cleared too")
}

// TestPatchMessageSubjectEditResetsContentCheck mirrors the textbody case for the
// subject field, which checkMessage() also scans (Vague/NotAnItem/SubjectRepeat).
func TestPatchMessageSubjectEditResetsContentCheck(t *testing.T) {
	prefix := uniquePrefix("msgedit_recheck_subj")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)
	_, ownerToken := CreateTestSession(t, ownerID)

	msgID := createPendingMessage(t, ownerID, groupID, prefix)
	db.Exec("UPDATE messages_groups SET collection = 'Approved', contentcheck_checked_at = NOW() - INTERVAL 5 MINUTE WHERE msgid = ? AND groupid = ?", msgID, groupID)

	body := map[string]interface{}{
		"id":      msgID,
		"subject": prefix + " edited subject",
	}
	bodyBytes, _ := json.Marshal(body)
	req := httptest.NewRequest("PATCH", "/api/message?jwt="+ownerToken, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode, "Edit should succeed")

	var checkedAtStillSet, recheckQueued bool
	db.Raw("SELECT mg.contentcheck_checked_at IS NOT NULL, m.editedat > mg.contentcheck_checked_at FROM messages m JOIN messages_groups mg ON mg.msgid = m.id WHERE m.id = ? AND mg.groupid = ?", msgID, groupID).
		Row().Scan(&checkedAtStillSet, &recheckQueued)
	assert.True(t, recheckQueued, "editing the subject should stamp editedat past the check so the batch job re-checks the new content")
	assert.True(t, checkedAtStillSet, "the check stamp must survive the edit - it is what keeps a Pending post visible to mods")
}

// TestPatchMessageNonContentEditKeepsContentCheck: editing a field that
// ContentCheckService::checkMessage() never inspects (availablenow) must NOT
// discard the existing content-check stamp — only subject/textbody/item edits
// should trigger a re-check.
func TestPatchMessageNonContentEditKeepsContentCheck(t *testing.T) {
	prefix := uniquePrefix("msgedit_recheck_noop")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)
	_, ownerToken := CreateTestSession(t, ownerID)

	msgID := createPendingMessage(t, ownerID, groupID, prefix)
	db.Exec("UPDATE messages_groups SET collection = 'Approved', contentcheck_checked_at = NOW() - INTERVAL 5 MINUTE WHERE msgid = ? AND groupid = ?", msgID, groupID)

	body := map[string]interface{}{
		"id":           msgID,
		"availablenow": 1,
	}
	bodyBytes, _ := json.Marshal(body)
	req := httptest.NewRequest("PATCH", "/api/message?jwt="+ownerToken, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode, "Edit should succeed")

	var checkedAtStillSet, recheckQueued bool
	db.Raw("SELECT mg.contentcheck_checked_at IS NOT NULL, COALESCE(m.editedat > mg.contentcheck_checked_at, FALSE) FROM messages m JOIN messages_groups mg ON mg.msgid = m.id WHERE m.id = ? AND mg.groupid = ?", msgID, groupID).
		Row().Scan(&checkedAtStillSet, &recheckQueued)
	assert.True(t, checkedAtStillSet, "a non-content edit should not discard the existing content-check stamp")
	assert.False(t, recheckQueued, "a non-content edit should not stamp editedat either - nothing it changed is scanned")
}

// --- tnpostid and expiresat tests ---

func TestGetMessageTnpostid(t *testing.T) {
	prefix := uniquePrefix("msg_tnpostid")
	db := database.DBConn

	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)
	msgID := CreateTestMessage(t, userID, groupID, prefix+" Offer", 55.9533, -3.1883)

	// Set tnpostid.
	db.Exec("UPDATE messages SET tnpostid = ? WHERE id = ?", "tn-12345", msgID)

	url := fmt.Sprintf("/api/message/%d?jwt=%s", msgID, token)
	req := httptest.NewRequest("GET", url, nil)
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	assert.Equal(t, "tn-12345", result["tnpostid"])
}

func TestGetMessageTnpostidNull(t *testing.T) {
	prefix := uniquePrefix("msg_tnpostidnull")

	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)
	msgID := CreateTestMessage(t, userID, groupID, prefix+" Offer", 55.9533, -3.1883)

	url := fmt.Sprintf("/api/message/%d?jwt=%s", msgID, token)
	req := httptest.NewRequest("GET", url, nil)
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	assert.Nil(t, result["tnpostid"])
}

func TestGetMessageExpiresat(t *testing.T) {
	prefix := uniquePrefix("msg_expiresat")
	db := database.DBConn

	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)
	msgID := CreateTestMessage(t, userID, groupID, prefix+" Offer", 55.9533, -3.1883)

	url := fmt.Sprintf("/api/message/%d?jwt=%s", msgID, token)
	req := httptest.NewRequest("GET", url, nil)
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	assert.NotNil(t, result["expiresat"], "expiresat should be present")

	// Verify it's a string (ISO 8601 format).
	_, ok := result["expiresat"].(string)
	assert.True(t, ok, "expiresat should be a string")

	// Verify the arrival exists.
	var arrival string
	db.Raw("SELECT arrival FROM messages_groups WHERE msgid = ? LIMIT 1", msgID).Scan(&arrival)
	assert.NotEmpty(t, arrival)
}

// V1 expiretime = max(maxagetoshow, repostDays * (max+1)) where repostDays
// comes from reposts.offer or reposts.wanted depending on message type.
// V1 honours an explicit maxagetoshow=0. Earlier Go code looked for
// non-existent "wantedreposts" and "reposts.interval" keys and treated 0
// as "missing" — both regressions are covered here.
func TestExpiresatRespectsRepostsOfferKey(t *testing.T) {
	prefix := uniquePrefix("msg_expiresat_offer")
	db := database.DBConn

	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)

	// maxagetoshow explicitly 0 means reposts alone govern expiry.
	// Offer: 4 * (5+1) = 24 days.
	db.Exec("UPDATE `groups` SET settings = JSON_SET(COALESCE(settings, '{}'), "+
		"'$.maxagetoshow', 0, '$.reposts', JSON_OBJECT('offer', 4, 'wanted', 7, 'max', 5)) "+
		"WHERE id = ?", groupID)

	msgID := CreateTestMessage(t, userID, groupID, prefix+" Offer", 55.9533, -3.1883)

	var arrival time.Time
	db.Raw("SELECT arrival FROM messages_groups WHERE msgid = ? LIMIT 1", msgID).Scan(&arrival)
	require.False(t, arrival.IsZero(), "arrival must be set")

	url := fmt.Sprintf("/api/message/%d?jwt=%s", msgID, token)
	req := httptest.NewRequest("GET", url, nil)
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)

	expiresatStr, _ := result["expiresat"].(string)
	expiresat, perr := time.Parse(time.RFC3339, expiresatStr)
	assert.NoError(t, perr)

	want := arrival.Add(24 * 24 * time.Hour)
	assert.WithinDuration(t, want, expiresat, time.Minute,
		"Offer expiresat should be arrival + 24d (offer=4, max=5, maxagetoshow=0)")
}

func TestExpiresatRespectsRepostsWantedKey(t *testing.T) {
	prefix := uniquePrefix("msg_expiresat_wanted")
	db := database.DBConn

	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)

	db.Exec("UPDATE `groups` SET settings = JSON_SET(COALESCE(settings, '{}'), "+
		"'$.maxagetoshow', 0, '$.reposts', JSON_OBJECT('offer', 4, 'wanted', 7, 'max', 5)) "+
		"WHERE id = ?", groupID)

	msgID := CreateTestMessage(t, userID, groupID, prefix+" Offer", 55.9533, -3.1883)
	db.Exec("UPDATE messages SET type = 'Wanted' WHERE id = ?", msgID)
	db.Exec("UPDATE messages_groups SET msgtype = 'Wanted' WHERE msgid = ?", msgID)

	var arrival time.Time
	db.Raw("SELECT arrival FROM messages_groups WHERE msgid = ? LIMIT 1", msgID).Scan(&arrival)
	require.False(t, arrival.IsZero(), "arrival must be set")

	url := fmt.Sprintf("/api/message/%d?jwt=%s", msgID, token)
	req := httptest.NewRequest("GET", url, nil)
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)

	expiresatStr, _ := result["expiresat"].(string)
	expiresat, perr := time.Parse(time.RFC3339, expiresatStr)
	assert.NoError(t, perr)

	want := arrival.Add(42 * 24 * time.Hour)
	assert.WithinDuration(t, want, expiresat, time.Minute,
		"Wanted expiresat should be arrival + 42d (wanted=7, max=5, maxagetoshow=0)")
}

func TestExpiresatMaxagetoshowWins(t *testing.T) {
	prefix := uniquePrefix("msg_expiresat_maxage")
	db := database.DBConn

	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)

	// maxagetoshow=60 beats repost lifetime of 3*(5+1)=18 for Offer.
	db.Exec("UPDATE `groups` SET settings = JSON_SET(COALESCE(settings, '{}'), "+
		"'$.maxagetoshow', 60, '$.reposts', JSON_OBJECT('offer', 3, 'wanted', 7, 'max', 5)) "+
		"WHERE id = ?", groupID)

	msgID := CreateTestMessage(t, userID, groupID, prefix+" Offer", 55.9533, -3.1883)

	var arrival time.Time
	db.Raw("SELECT arrival FROM messages_groups WHERE msgid = ? LIMIT 1", msgID).Scan(&arrival)
	require.False(t, arrival.IsZero(), "arrival must be set")

	url := fmt.Sprintf("/api/message/%d?jwt=%s", msgID, token)
	req := httptest.NewRequest("GET", url, nil)
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)

	expiresatStr, _ := result["expiresat"].(string)
	expiresat, perr := time.Parse(time.RFC3339, expiresatStr)
	assert.NoError(t, perr)

	want := arrival.Add(60 * 24 * time.Hour)
	assert.WithinDuration(t, want, expiresat, time.Minute,
		"expiresat should be arrival + 60d when maxagetoshow > repost lifetime")
}

// --- Partner auth PATCH /message tests ---

func insertTestPartnerKeyMsg(t *testing.T, prefix string, domain string) string {
	db := database.DBConn
	key := prefix + "_key"
	result := db.Exec("INSERT INTO partners_keys (partner, `key`, domain) VALUES (?, ?, ?)",
		prefix+"_partner", key, domain)
	if result.Error != nil {
		t.Fatalf("ERROR: Failed to insert partner key: %v", result.Error)
	}
	return key
}

func TestPatchMessagePartnerAuth(t *testing.T) {
	prefix := uniquePrefix("msg_partpatch")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)
	db.Exec("UPDATE users SET tnuserid = ? WHERE id = ?", 44444, ownerID)

	msgID := CreateTestMessage(t, ownerID, groupID, prefix+" Offer", 55.9533, -3.1883)
	key := insertTestPartnerKeyMsg(t, prefix, "test.com")

	// Partner edits the message subject.
	body := map[string]interface{}{
		"id":      msgID,
		"subject": "Partner Updated Subject",
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message?partner=%s&tnuserid=44444&email=%s@test.com", key, prefix)
	req := httptest.NewRequest("PATCH", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	assert.Equal(t, float64(0), result["ret"])

	// Verify subject was updated.
	var subject string
	db.Raw("SELECT subject FROM messages WHERE id = ?", msgID).Scan(&subject)
	assert.Equal(t, "Partner Updated Subject", subject)
}

func TestPatchMessagePartnerWrongDomain(t *testing.T) {
	prefix := uniquePrefix("msg_partpatchdom")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)
	db.Exec("UPDATE users SET tnuserid = ? WHERE id = ?", 55555, ownerID)

	msgID := CreateTestMessage(t, ownerID, groupID, prefix+" Offer", 55.9533, -3.1883)
	key := insertTestPartnerKeyMsg(t, prefix, "partner.com")

	body := map[string]interface{}{
		"id":      msgID,
		"subject": "Should Not Work",
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message?partner=%s&tnuserid=55555&email=user@wrong.com", key)
	req := httptest.NewRequest("PATCH", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 403, resp.StatusCode)
}

func TestPatchMessagePartnerInvalidKey(t *testing.T) {
	prefix := uniquePrefix("msg_partpatchbad")

	groupID := CreateTestGroup(t, prefix)
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)

	msgID := CreateTestMessage(t, ownerID, groupID, prefix+" Offer", 55.9533, -3.1883)

	body := map[string]interface{}{
		"id":      msgID,
		"subject": "Should Not Work",
	}
	bodyBytes, _ := json.Marshal(body)
	req := httptest.NewRequest("PATCH", "/api/message?partner=bad_key&tnuserid=1&email=x@test.com", bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 403, resp.StatusCode)
}

func TestPatchMessagePartnerNotOwner(t *testing.T) {
	prefix := uniquePrefix("msg_partpatchnotown")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	otherID := CreateTestUser(t, prefix+"_other", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)
	db.Exec("UPDATE users SET tnuserid = ? WHERE id = ?", 66666, otherID)

	msgID := CreateTestMessage(t, ownerID, groupID, prefix+" Offer", 55.9533, -3.1883)
	key := insertTestPartnerKeyMsg(t, prefix, "test.com")

	// Try to edit as a different user (not the message owner).
	body := map[string]interface{}{
		"id":      msgID,
		"subject": "Should Not Work",
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message?partner=%s&tnuserid=66666&email=%s@test.com", key, prefix+"_other")
	req := httptest.NewRequest("PATCH", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 403, resp.StatusCode)
}

func TestPatchMessagePartnerLatLng(t *testing.T) {
	prefix := uniquePrefix("msg_partlatlng")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)
	// tnuserid is UNIQUE in production. 77710 is not used by any other test -
	// 77701-77704, 77801-77804 and 77901-77903 all are. Release it from any user
	// left by an earlier run before claiming it.
	db.Exec("UPDATE users SET tnuserid = NULL WHERE tnuserid = ?", 77710)
	db.Exec("UPDATE users SET tnuserid = ? WHERE id = ?", 77710, ownerID)

	// Create message at original lat/lng.
	msgID := CreateTestMessage(t, ownerID, groupID, prefix+" Offer", 55.9533, -3.1883)
	key := insertTestPartnerKeyMsg(t, prefix, "test.com")

	newLat := 56.953346
	newLng := -2.188375

	body := map[string]interface{}{
		"id":  msgID,
		"lat": newLat,
		"lng": newLng,
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message?partner=%s&tnuserid=77710&email=%s@test.com", key, prefix)
	req := httptest.NewRequest("PATCH", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	assert.Equal(t, float64(0), result["ret"])

	// Verify lat/lng were written to messages table.
	var lat, lng float64
	db.Raw("SELECT lat, lng FROM messages WHERE id = ?", msgID).Row().Scan(&lat, &lng)
	assert.InDelta(t, newLat, lat, 0.0001, "lat should be updated in messages table")
	assert.InDelta(t, newLng, lng, 0.0001, "lng should be updated in messages table")
}

// --- Per-Group Moderation Tests ---

func TestPostMessageHoldPerGroup(t *testing.T) {
	prefix := uniquePrefix("hold_pg")
	db := database.DBConn

	groupA := CreateTestGroup(t, prefix+"_a")
	groupB := CreateTestGroup(t, prefix+"_b")
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, posterID, groupA, utils.ROLE_MEMBER)
	CreateTestMembership(t, posterID, groupB, utils.ROLE_MEMBER)
	CreateTestMembership(t, modID, groupA, utils.ROLE_MODERATOR)
	CreateTestMembership(t, modID, groupB, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	// Create a message and add it to both groups.
	msgID := createPendingMessage(t, posterID, groupA, prefix)
	db.Exec("INSERT INTO messages_groups (msgid, groupid, arrival, collection, autoreposts) VALUES (?, ?, NOW(), 'Pending', 0)", msgID, groupB)

	// Hold on group A only.
	body := map[string]interface{}{
		"id":      msgID,
		"action":  "Hold",
		"groupid": groupA,
	}
	bodyBytes, _ := json.Marshal(body)
	url2 := fmt.Sprintf("/api/message?jwt=%s", modToken)
	req2 := httptest.NewRequest("POST", url2, bytes.NewBuffer(bodyBytes))
	req2.Header.Set("Content-Type", "application/json")
	resp2, err2 := getApp().Test(req2)
	assert.NoError(t, err2)
	assert.Equal(t, 200, resp2.StatusCode)

	// Verify heldby set on group A's messages_groups row.
	var heldbyA *uint64
	db.Raw("SELECT heldby FROM messages_groups WHERE msgid = ? AND groupid = ?", msgID, groupA).Scan(&heldbyA)
	assert.NotNil(t, heldbyA)
	assert.Equal(t, modID, *heldbyA)

	// Verify heldby NOT set on group B's messages_groups row.
	var heldbyB *uint64
	db.Raw("SELECT heldby FROM messages_groups WHERE msgid = ? AND groupid = ?", msgID, groupB).Scan(&heldbyB)
	assert.Nil(t, heldbyB)
}

func TestPostMessageReleasePerGroup(t *testing.T) {
	prefix := uniquePrefix("rel_pg")
	db := database.DBConn

	groupA := CreateTestGroup(t, prefix+"_a")
	groupB := CreateTestGroup(t, prefix+"_b")
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, posterID, groupA, utils.ROLE_MEMBER)
	CreateTestMembership(t, posterID, groupB, utils.ROLE_MEMBER)
	CreateTestMembership(t, modID, groupA, utils.ROLE_MODERATOR)
	CreateTestMembership(t, modID, groupB, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	// Create message on both groups, held on both.
	msgID := createPendingMessage(t, posterID, groupA, prefix)
	db.Exec("INSERT INTO messages_groups (msgid, groupid, arrival, collection, autoreposts) VALUES (?, ?, NOW(), 'Pending', 0)", msgID, groupB)
	db.Exec("UPDATE messages_groups SET heldby = ? WHERE msgid = ?", modID, msgID)

	// Release on group A only.
	body := map[string]interface{}{
		"id":      msgID,
		"action":  "Release",
		"groupid": groupA,
	}
	bodyBytes, _ := json.Marshal(body)
	url2 := fmt.Sprintf("/api/message?jwt=%s", modToken)
	req2 := httptest.NewRequest("POST", url2, bytes.NewBuffer(bodyBytes))
	req2.Header.Set("Content-Type", "application/json")
	resp2, err2 := getApp().Test(req2)
	assert.NoError(t, err2)
	assert.Equal(t, 200, resp2.StatusCode)

	// Group A should be released.
	var heldbyA *uint64
	db.Raw("SELECT heldby FROM messages_groups WHERE msgid = ? AND groupid = ?", msgID, groupA).Scan(&heldbyA)
	assert.Nil(t, heldbyA)

	// Group B should still be held.
	var heldbyB *uint64
	db.Raw("SELECT heldby FROM messages_groups WHERE msgid = ? AND groupid = ?", msgID, groupB).Scan(&heldbyB)
	assert.NotNil(t, heldbyB)
	assert.Equal(t, modID, *heldbyB)

	// Group A's copy is released; B's stays held. There is no message-wide hold to
	// check - that is the point: releasing A cannot describe B.
	var heldbyAAfter *uint64
	db.Raw("SELECT heldby FROM messages_groups WHERE msgid = ? AND groupid = ?", msgID, groupA).Scan(&heldbyAAfter)
	assert.Nil(t, heldbyAAfter)
}

func TestPostMessageReleasePerGroupClearsMessageWhenLastGroup(t *testing.T) {
	prefix := uniquePrefix("rel_pg_last")
	db := database.DBConn

	groupA := CreateTestGroup(t, prefix+"_a")
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, posterID, groupA, utils.ROLE_MEMBER)
	CreateTestMembership(t, modID, groupA, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	msgID := createPendingMessage(t, posterID, groupA, prefix)
	db.Exec("UPDATE messages_groups SET heldby = ? WHERE msgid = ?", modID, msgID)

	// Release on the only group.
	body := map[string]interface{}{
		"id":      msgID,
		"action":  "Release",
		"groupid": groupA,
	}
	bodyBytes, _ := json.Marshal(body)
	url2 := fmt.Sprintf("/api/message?jwt=%s", modToken)
	req2 := httptest.NewRequest("POST", url2, bytes.NewBuffer(bodyBytes))
	req2.Header.Set("Content-Type", "application/json")
	resp2, err2 := getApp().Test(req2)
	assert.NoError(t, err2)
	assert.Equal(t, 200, resp2.StatusCode)

	// The released group's copy is no longer held.
	var msgHeldby *uint64
	db.Raw("SELECT heldby FROM messages_groups WHERE msgid = ? AND groupid = ?", msgID, groupA).Scan(&msgHeldby)
	assert.Nil(t, msgHeldby)
}

// Regression: a soft-deleted crosspost copy that still carries a stale heldby (e.g. the
// member withdrew the message from another group while it was held there) must not stop
// the live group being released. Originally the stale row pinned a message-wide hold, so
// Release returned Success but the message stayed stuck showing "Held" and no number of
// retries could clear it (prod msg 120888286, "Fob Watch"). Holds are now per-group, so
// the deleted row cannot reach the live copy at all - pinned here so it stays that way.
func TestPostMessageReleaseIgnoresDeletedGroupHold(t *testing.T) {
	prefix := uniquePrefix("rel_deleted_hold")
	db := database.DBConn

	groupA := CreateTestGroup(t, prefix+"_a") // live group the mod moderates
	groupB := CreateTestGroup(t, prefix+"_b") // withdrawn crosspost copy, still held
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	otherModID := CreateTestUser(t, prefix+"_othermod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, posterID, groupA, utils.ROLE_MEMBER)
	CreateTestMembership(t, modID, groupA, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	msgID := createPendingMessage(t, posterID, groupA, prefix)

	// Orphaned hold: a soft-deleted messages_groups row on groupB still carrying heldby,
	// set by a mod (otherModID) on a group our releasing mod has no rights to.
	db.Exec("INSERT INTO messages_groups (msgid, groupid, arrival, collection, autoreposts, heldby, deleted) VALUES (?, ?, NOW(), 'Pending', 0, ?, 1)", msgID, groupB, otherModID)

	// Release on the live group.
	body := map[string]interface{}{
		"id":      msgID,
		"action":  "Release",
		"groupid": groupA,
	}
	bodyBytes, _ := json.Marshal(body)
	url2 := fmt.Sprintf("/api/message?jwt=%s", modToken)
	req2 := httptest.NewRequest("POST", url2, bytes.NewBuffer(bodyBytes))
	req2.Header.Set("Content-Type", "application/json")
	resp2, err2 := getApp().Test(req2)
	assert.NoError(t, err2)
	assert.Equal(t, 200, resp2.StatusCode)

	// The live group's copy is released. A stale hold on the soft-deleted row cannot
	// affect it: holds are per-group, so there is nothing for it to pin.
	var msgHeldby *uint64
	db.Raw("SELECT heldby FROM messages_groups WHERE msgid = ? AND groupid = ?", msgID, groupA).Scan(&msgHeldby)
	assert.Nil(t, msgHeldby, "the live group's copy must be released")
}

func TestPostMessageDeletePerGroup(t *testing.T) {
	prefix := uniquePrefix("del_pg")
	db := database.DBConn

	groupA := CreateTestGroup(t, prefix+"_a")
	groupB := CreateTestGroup(t, prefix+"_b")
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, posterID, groupA, utils.ROLE_MEMBER)
	CreateTestMembership(t, posterID, groupB, utils.ROLE_MEMBER)
	CreateTestMembership(t, modID, groupA, utils.ROLE_MODERATOR)
	CreateTestMembership(t, modID, groupB, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	msgID := createPendingMessage(t, posterID, groupA, prefix)
	db.Exec("INSERT INTO messages_groups (msgid, groupid, arrival, collection, autoreposts) VALUES (?, ?, NOW(), 'Approved', 0)", msgID, groupB)

	// Delete from group A only.
	body := map[string]interface{}{
		"id":      msgID,
		"action":  "Delete",
		"groupid": groupA,
	}
	bodyBytes, _ := json.Marshal(body)
	url2 := fmt.Sprintf("/api/message?jwt=%s", modToken)
	req2 := httptest.NewRequest("POST", url2, bytes.NewBuffer(bodyBytes))
	req2.Header.Set("Content-Type", "application/json")
	resp2, err2 := getApp().Test(req2)
	assert.NoError(t, err2)
	assert.Equal(t, 200, resp2.StatusCode)

	// Group A's row should be deleted.
	var countA int64
	db.Raw("SELECT COUNT(*) FROM messages_groups WHERE msgid = ? AND groupid = ?", msgID, groupA).Scan(&countA)
	assert.Equal(t, int64(0), countA)

	// Group B's row should still exist.
	var countB int64
	db.Raw("SELECT COUNT(*) FROM messages_groups WHERE msgid = ? AND groupid = ?", msgID, groupB).Scan(&countB)
	assert.Equal(t, int64(1), countB)

	// Message should NOT be soft-deleted (still on group B).
	var isDeleted int
	db.Raw("SELECT CASE WHEN deleted IS NOT NULL AND deleted > '2000-01-01' THEN 1 ELSE 0 END FROM messages WHERE id = ?", msgID).Scan(&isDeleted)
	assert.Equal(t, 0, isDeleted, "Message should not be soft-deleted when still on another group")
}

func TestPostMessageDeletePerGroupLastGroupSoftDeletes(t *testing.T) {
	prefix := uniquePrefix("del_pg_last")
	db := database.DBConn

	groupA := CreateTestGroup(t, prefix+"_a")
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, posterID, groupA, utils.ROLE_MEMBER)
	CreateTestMembership(t, modID, groupA, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	msgID := createPendingMessage(t, posterID, groupA, prefix)

	// Delete from the only group.
	body := map[string]interface{}{
		"id":      msgID,
		"action":  "Delete",
		"groupid": groupA,
	}
	bodyBytes, _ := json.Marshal(body)
	url2 := fmt.Sprintf("/api/message?jwt=%s", modToken)
	req2 := httptest.NewRequest("POST", url2, bytes.NewBuffer(bodyBytes))
	req2.Header.Set("Content-Type", "application/json")
	resp2, err2 := getApp().Test(req2)
	assert.NoError(t, err2)
	assert.Equal(t, 200, resp2.StatusCode)

	// Message should be soft-deleted (was the last group).
	var isDeleted int
	db.Raw("SELECT CASE WHEN deleted IS NOT NULL AND deleted > '2000-01-01' THEN 1 ELSE 0 END FROM messages WHERE id = ?", msgID).Scan(&isDeleted)
	assert.Equal(t, 1, isDeleted, "Message should be soft-deleted when removed from last group")
}

func TestPostMessageSpamPerGroup(t *testing.T) {
	prefix := uniquePrefix("spam_pg")
	db := database.DBConn

	groupA := CreateTestGroup(t, prefix+"_a")
	groupB := CreateTestGroup(t, prefix+"_b")
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, posterID, groupA, utils.ROLE_MEMBER)
	CreateTestMembership(t, posterID, groupB, utils.ROLE_MEMBER)
	CreateTestMembership(t, modID, groupA, utils.ROLE_MODERATOR)
	CreateTestMembership(t, modID, groupB, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	msgID := createPendingMessage(t, posterID, groupA, prefix)
	db.Exec("INSERT INTO messages_groups (msgid, groupid, arrival, collection, autoreposts) VALUES (?, ?, NOW(), 'Pending', 0)", msgID, groupB)

	// Spam on group A only.
	body := map[string]interface{}{
		"id":      msgID,
		"action":  "Spam",
		"groupid": groupA,
	}
	bodyBytes, _ := json.Marshal(body)
	url2 := fmt.Sprintf("/api/message?jwt=%s", modToken)
	req2 := httptest.NewRequest("POST", url2, bytes.NewBuffer(bodyBytes))
	req2.Header.Set("Content-Type", "application/json")
	resp2, err2 := getApp().Test(req2)
	assert.NoError(t, err2)
	assert.Equal(t, 200, resp2.StatusCode)

	// Group A's row should be soft-deleted.
	var deletedA int
	db.Raw("SELECT deleted FROM messages_groups WHERE msgid = ? AND groupid = ?", msgID, groupA).Scan(&deletedA)
	assert.Equal(t, 1, deletedA)

	// Group B's row should NOT be deleted.
	var deletedB int
	db.Raw("SELECT deleted FROM messages_groups WHERE msgid = ? AND groupid = ?", msgID, groupB).Scan(&deletedB)
	assert.Equal(t, 0, deletedB)

	// Message should NOT be globally soft-deleted (still on group B).
	var isDeleted int
	db.Raw("SELECT CASE WHEN deleted IS NOT NULL AND deleted > '2000-01-01' THEN 1 ELSE 0 END FROM messages WHERE id = ?", msgID).Scan(&isDeleted)
	assert.Equal(t, 0, isDeleted, "Message should not be soft-deleted when still on another group")
}

func TestPostMessageBackToPendingPullsAllGroups(t *testing.T) {
	prefix := uniquePrefix("btp_pg")
	db := database.DBConn

	groupA := CreateTestGroup(t, prefix+"_a")
	groupB := CreateTestGroup(t, prefix+"_b")
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, posterID, groupA, utils.ROLE_MEMBER)
	CreateTestMembership(t, posterID, groupB, utils.ROLE_MEMBER)
	CreateTestMembership(t, modID, groupA, utils.ROLE_MODERATOR)
	CreateTestMembership(t, modID, groupB, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	// Create message approved on both groups.
	msgID := createPendingMessage(t, posterID, groupA, prefix)
	db.Exec("UPDATE messages_groups SET collection = 'Approved' WHERE msgid = ? AND groupid = ?", msgID, groupA)
	db.Exec("INSERT INTO messages_groups (msgid, groupid, arrival, collection, autoreposts) VALUES (?, ?, NOW(), 'Approved', 0)", msgID, groupB)

	// BackToPending on group A now pulls the WHOLE post back to Pending (every group it
	// is on), so a rippled post is never left stranded and still visible elsewhere. The
	// acting mod holds their acted-on group (A); other groups go Pending awaiting their
	// own mods.
	body := map[string]interface{}{
		"id":      msgID,
		"action":  "BackToPending",
		"groupid": groupA,
	}
	bodyBytes, _ := json.Marshal(body)
	url2 := fmt.Sprintf("/api/message?jwt=%s", modToken)
	req2 := httptest.NewRequest("POST", url2, bytes.NewBuffer(bodyBytes))
	req2.Header.Set("Content-Type", "application/json")
	resp2, err2 := getApp().Test(req2)
	assert.NoError(t, err2)
	assert.Equal(t, 200, resp2.StatusCode)

	// Group A should be Pending and held.
	var collectionA string
	db.Raw("SELECT collection FROM messages_groups WHERE msgid = ? AND groupid = ?", msgID, groupA).Scan(&collectionA)
	assert.Equal(t, "Pending", collectionA)

	var heldbyA *uint64
	db.Raw("SELECT heldby FROM messages_groups WHERE msgid = ? AND groupid = ?", msgID, groupA).Scan(&heldbyA)
	assert.NotNil(t, heldbyA)
	assert.Equal(t, modID, *heldbyA)

	// Group B is ALSO pulled to Pending (the whole post is taken off the board), but is
	// NOT held by this mod — they acted on group A, so only A carries their heldby.
	var collectionB string
	db.Raw("SELECT collection FROM messages_groups WHERE msgid = ? AND groupid = ?", msgID, groupB).Scan(&collectionB)
	assert.Equal(t, "Pending", collectionB)

	var heldbyB *uint64
	db.Raw("SELECT heldby FROM messages_groups WHERE msgid = ? AND groupid = ?", msgID, groupB).Scan(&heldbyB)
	assert.Nil(t, heldbyB)

	// Both groups' moderators can see in the logs why the post is back in their queue,
	// and who did it: one Hold row each, no duplicate on the group the mod acted from
	// (Discourse 10102).
	for _, gid := range []uint64{groupA, groupB} {
		var holdLogs int64
		db.Raw("SELECT COUNT(*) FROM logs WHERE msgid = ? AND groupid = ? AND type = 'Message' AND subtype = 'Hold' AND byuser = ?",
			msgID, gid, modID).Scan(&holdLogs)
		assert.Equal(t, int64(1), holdLogs, "group %d should carry exactly one Hold log for the back to pending", gid)
	}

	// Every copy pulled back waits for a moderator: the flag stops the content check and
	// auto-approve putting it back live (122011064, 121796333).
	for _, gid := range []uint64{groupA, groupB} {
		var needs int
		db.Raw("SELECT needs_moderator FROM messages_groups WHERE msgid = ? AND groupid = ?", msgID, gid).Scan(&needs)
		assert.Equal(t, 1, needs, "group %d copy should need a moderator after back to pending", gid)
	}

	// A moderator approving a copy clears its flag, and only that copy's.
	approveBody, _ := json.Marshal(map[string]interface{}{"id": msgID, "action": "Approve", "groupid": groupB})
	req3 := httptest.NewRequest("POST", url2, bytes.NewBuffer(approveBody))
	req3.Header.Set("Content-Type", "application/json")
	resp3, err3 := getApp().Test(req3)
	assert.NoError(t, err3)
	assert.Equal(t, 200, resp3.StatusCode)

	var needsA, needsB int
	db.Raw("SELECT needs_moderator FROM messages_groups WHERE msgid = ? AND groupid = ?", msgID, groupA).Scan(&needsA)
	db.Raw("SELECT needs_moderator FROM messages_groups WHERE msgid = ? AND groupid = ?", msgID, groupB).Scan(&needsB)
	assert.Equal(t, 1, needsA, "group A still waits for its own moderator")
	assert.Equal(t, 0, needsB, "approving group B clears its flag")
}

func TestPostMessageHoldPerGroupLogsCorrectGroup(t *testing.T) {
	prefix := uniquePrefix("hold_log")
	db := database.DBConn

	groupA := CreateTestGroup(t, prefix+"_a")
	groupB := CreateTestGroup(t, prefix+"_b")
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, posterID, groupA, utils.ROLE_MEMBER)
	CreateTestMembership(t, posterID, groupB, utils.ROLE_MEMBER)
	CreateTestMembership(t, modID, groupA, utils.ROLE_MODERATOR)
	CreateTestMembership(t, modID, groupB, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	// Create a message on both groups (groupA is primary since it's first).
	msgID := createPendingMessage(t, posterID, groupA, prefix)
	db.Exec("INSERT INTO messages_groups (msgid, groupid, arrival, collection, autoreposts) VALUES (?, ?, NOW(), 'Pending', 0)", msgID, groupB)

	// Hold on group B (NOT the primary group).
	body := map[string]interface{}{
		"id":      msgID,
		"action":  "Hold",
		"groupid": groupB,
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message?jwt=%s", modToken)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// The log entry should record groupB, not groupA (the primary group).
	var logGroupid uint64
	db.Raw("SELECT groupid FROM logs WHERE msgid = ? AND type = 'Message' AND subtype = 'Hold' AND byuser = ? ORDER BY id DESC LIMIT 1",
		msgID, modID).Scan(&logGroupid)
	assert.Equal(t, groupB, logGroupid, "Log should record the target group, not the primary group")
}

func TestPostMessageApproveAllGroupsReleasesAllHolds(t *testing.T) {
	prefix := uniquePrefix("apr_all_hld")
	db := database.DBConn

	groupA := CreateTestGroup(t, prefix+"_a")
	groupB := CreateTestGroup(t, prefix+"_b")
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, posterID, groupA, utils.ROLE_MEMBER)
	CreateTestMembership(t, posterID, groupB, utils.ROLE_MEMBER)
	CreateTestMembership(t, modID, groupA, utils.ROLE_MODERATOR)
	CreateTestMembership(t, modID, groupB, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	// Create message on both groups, held on both.
	msgID := createPendingMessage(t, posterID, groupA, prefix)
	db.Exec("INSERT INTO messages_groups (msgid, groupid, arrival, collection, autoreposts) VALUES (?, ?, NOW(), 'Pending', 0)", msgID, groupB)
	db.Exec("UPDATE messages_groups SET heldby = ? WHERE msgid = ?", modID, msgID)

	// Approve WITHOUT specifying a groupid (global approve).
	body := map[string]interface{}{
		"id":     msgID,
		"action": "Approve",
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message?jwt=%s", modToken)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// Both groups should have heldby cleared.
	var heldbyA *uint64
	db.Raw("SELECT heldby FROM messages_groups WHERE msgid = ? AND groupid = ?", msgID, groupA).Scan(&heldbyA)
	assert.Nil(t, heldbyA, "Group A hold should be released on global approve")

	var heldbyB *uint64
	db.Raw("SELECT heldby FROM messages_groups WHERE msgid = ? AND groupid = ?", msgID, groupB).Scan(&heldbyB)
	assert.Nil(t, heldbyB, "Group B hold should be released on global approve")
}

func TestPostMessageDeleteAfterSpamExcludesSoftDeleted(t *testing.T) {
	prefix := uniquePrefix("del_after_spam")
	db := database.DBConn

	groupA := CreateTestGroup(t, prefix+"_a")
	groupB := CreateTestGroup(t, prefix+"_b")
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, posterID, groupA, utils.ROLE_MEMBER)
	CreateTestMembership(t, posterID, groupB, utils.ROLE_MEMBER)
	CreateTestMembership(t, modID, groupA, utils.ROLE_MODERATOR)
	CreateTestMembership(t, modID, groupB, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	msgID := createPendingMessage(t, posterID, groupA, prefix)
	db.Exec("INSERT INTO messages_groups (msgid, groupid, arrival, collection, autoreposts) VALUES (?, ?, NOW(), 'Approved', 0)", msgID, groupB)

	// Spam on group B (soft-deletes its row).
	body := map[string]interface{}{
		"id":      msgID,
		"action":  "Spam",
		"groupid": groupB,
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message?jwt=%s", modToken)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// Verify group B is soft-deleted.
	var deletedB int
	db.Raw("SELECT deleted FROM messages_groups WHERE msgid = ? AND groupid = ?", msgID, groupB).Scan(&deletedB)
	assert.Equal(t, 1, deletedB)

	// Message should NOT be globally deleted yet (group A still active).
	var isDeleted1 int
	db.Raw("SELECT CASE WHEN deleted IS NOT NULL AND deleted > '2000-01-01' THEN 1 ELSE 0 END FROM messages WHERE id = ?", msgID).Scan(&isDeleted1)
	assert.Equal(t, 0, isDeleted1)

	// Now delete from group A (hard-deletes its row).
	body2 := map[string]interface{}{
		"id":      msgID,
		"action":  "Delete",
		"groupid": groupA,
	}
	bodyBytes2, _ := json.Marshal(body2)
	req2 := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes2))
	req2.Header.Set("Content-Type", "application/json")
	resp2, err2 := getApp().Test(req2)
	assert.NoError(t, err2)
	assert.Equal(t, 200, resp2.StatusCode)

	// Group A row should be gone.
	var countA int64
	db.Raw("SELECT COUNT(*) FROM messages_groups WHERE msgid = ? AND groupid = ?", msgID, groupA).Scan(&countA)
	assert.Equal(t, int64(0), countA)

	// Message SHOULD be globally soft-deleted now — group B is only soft-deleted (deleted=1),
	// so no non-deleted groups remain.
	var isDeleted2 int
	db.Raw("SELECT CASE WHEN deleted IS NOT NULL AND deleted > '2000-01-01' THEN 1 ELSE 0 END FROM messages WHERE id = ?", msgID).Scan(&isDeleted2)
	assert.Equal(t, 1, isDeleted2, "Message should be soft-deleted when only soft-deleted groups remain")
}

func TestMessageRepostPerGroupArrival(t *testing.T) {
	// Repost eligibility is per-group and ORed across groups, matching V1
	// (Message::canRepost): the message is repostable as soon as ANY group has
	// passed its own repost interval, measured from that group's own arrival.
	// repostAt is the earliest per-group repost time: when the message first
	// becomes repostable.
	prefix := uniquePrefix("repost_pg")
	db := database.DBConn

	groupA := CreateTestGroup(t, prefix+"_a")
	groupB := CreateTestGroup(t, prefix+"_b")
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, posterID, groupA, utils.ROLE_MEMBER)
	CreateTestMembership(t, posterID, groupB, utils.ROLE_MEMBER)
	_, token := CreateTestSession(t, posterID)

	// Give both groups a real reposts config (offer interval 3 days).
	db.Exec("UPDATE `groups` SET settings = JSON_OBJECT('reposts', JSON_OBJECT('offer', 3, 'wanted', 7, 'max', 5, 'chaseups', 5)) WHERE id IN (?, ?)", groupA, groupB)

	// CreateTestMessage adds the message to groupA with arrival NOW.
	msgID := CreateTestMessage(t, posterID, groupA, "OFFER: Repost per-group test", 55.9533, -3.1883)

	// Add groupB with an arrival 30 days in the past — eligible for repost.
	db.Exec("INSERT INTO messages_groups (msgid, groupid, arrival, collection, autoreposts) VALUES (?, ?, DATE_SUB(NOW(), INTERVAL 30 DAY), 'Approved', 0)", msgID, groupB)

	// groupA arrived now (not yet eligible), groupB 30 days ago (eligible).
	// One eligible group is enough, so the message IS repostable, and repostAt
	// is groupB's time, which is in the past.
	url := fmt.Sprintf("/api/message/%d?jwt=%s", msgID, token)
	resp, err := getApp().Test(httptest.NewRequest("GET", url, nil))
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var msg message.Message
	json2.Unmarshal(rsp(resp), &msg)

	assert.True(t, msg.Canrepost, "Message should be repostable when groupB is past its repost interval, even though groupA is not")
	assert.NotNil(t, msg.Repostat, "Repostat should be set")
	if msg.Repostat != nil {
		assert.True(t, msg.Repostat.Before(time.Now()), "Earliest repost time should be in the past (groupB is eligible)")
	}

	// Now bring groupB's arrival forward too, so NO group has passed its
	// interval. Only then is the message not repostable, and repostAt is the
	// earliest of the two future times.
	db.Exec("UPDATE messages_groups SET arrival = NOW() WHERE msgid = ? AND groupid = ?", msgID, groupB)

	resp, err = getApp().Test(httptest.NewRequest("GET", url, nil))
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	json2.Unmarshal(rsp(resp), &msg)

	assert.False(t, msg.Canrepost, "Message should not be repostable when no group has passed its repost interval")
	assert.NotNil(t, msg.Repostat, "Repostat should be set")
	if msg.Repostat != nil {
		assert.True(t, msg.Repostat.After(time.Now()), "Earliest repost time should be in the future when no group is eligible")
	}
}

func TestMessageRepostNotBlockedByLaterRippledGroup(t *testing.T) {
	// Regression: a post that ripples out to a new group gets a fresh
	// messages_groups row with arrival=NOW(). That must not reset the repost
	// gate for the whole post: the member's own group passed its interval days
	// ago and the Repost button has to stay available. Real case: msg 121232945
	// sat on Croydon from 2026-07-29 (4-day interval, eligible 08-02) but
	// rippled into Lewisham on 08-03, which hid the button until 08-07.
	prefix := uniquePrefix("repost_ripple")
	db := database.DBConn

	homeGroup := CreateTestGroup(t, prefix+"_home")
	rippledGroup := CreateTestGroup(t, prefix+"_rippled")
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, posterID, homeGroup, utils.ROLE_MEMBER)
	_, token := CreateTestSession(t, posterID)

	// Both groups use a 4-day offer interval, as the London groups do.
	db.Exec("UPDATE `groups` SET settings = JSON_OBJECT('reposts', JSON_OBJECT('offer', 4, 'wanted', 4, 'max', 3, 'chaseups', 6)) WHERE id IN (?, ?)", homeGroup, rippledGroup)

	msgID := CreateTestMessage(t, posterID, homeGroup, "OFFER: Repost ripple test", 55.9533, -3.1883)

	// Home group: posted 7 days ago, so past its 4-day interval.
	db.Exec("UPDATE messages_groups SET arrival = DATE_SUB(NOW(), INTERVAL 7 DAY) WHERE msgid = ? AND groupid = ?", msgID, homeGroup)

	// Rippled in 2 days ago, still inside its own 4-day interval.
	db.Exec("INSERT INTO messages_groups (msgid, groupid, arrival, collection, autoreposts, rippled_in) VALUES (?, ?, DATE_SUB(NOW(), INTERVAL 2 DAY), 'Approved', 0, 1)", msgID, rippledGroup)

	url := fmt.Sprintf("/api/message/%d?jwt=%s", msgID, token)
	resp, err := getApp().Test(httptest.NewRequest("GET", url, nil))
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var msg message.Message
	json2.Unmarshal(rsp(resp), &msg)

	assert.Len(t, msg.MessageGroups, 2, "Message should be on both groups")
	assert.True(t, msg.Canrepost, "A later ripple into another group must not hide the Repost option on the home group")
}

func TestMessageRepostDisabledOnOneGroupDoesNotBlockOthers(t *testing.T) {
	// A group can turn reposting off by setting a very high interval (>= 365).
	// V1 treats that as "this group never becomes eligible", not "nobody can
	// repost this post".
	prefix := uniquePrefix("repost_off")
	db := database.DBConn

	openGroup := CreateTestGroup(t, prefix+"_open")
	disabledGroup := CreateTestGroup(t, prefix+"_disabled")
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, posterID, openGroup, utils.ROLE_MEMBER)
	_, token := CreateTestSession(t, posterID)

	db.Exec("UPDATE `groups` SET settings = JSON_OBJECT('reposts', JSON_OBJECT('offer', 3, 'wanted', 7, 'max', 5, 'chaseups', 5)) WHERE id = ?", openGroup)
	db.Exec("UPDATE `groups` SET settings = JSON_OBJECT('reposts', JSON_OBJECT('offer', 3650, 'wanted', 3650, 'max', 5, 'chaseups', 5)) WHERE id = ?", disabledGroup)

	msgID := CreateTestMessage(t, posterID, openGroup, "OFFER: Repost disabled-group test", 55.9533, -3.1883)
	db.Exec("UPDATE messages_groups SET arrival = DATE_SUB(NOW(), INTERVAL 30 DAY) WHERE msgid = ? AND groupid = ?", msgID, openGroup)
	db.Exec("INSERT INTO messages_groups (msgid, groupid, arrival, collection, autoreposts) VALUES (?, ?, DATE_SUB(NOW(), INTERVAL 30 DAY), 'Approved', 0)", msgID, disabledGroup)

	url := fmt.Sprintf("/api/message/%d?jwt=%s", msgID, token)
	resp, err := getApp().Test(httptest.NewRequest("GET", url, nil))
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var msg message.Message
	json2.Unmarshal(rsp(resp), &msg)

	assert.True(t, msg.Canrepost, "A group with reposting disabled must not block reposting on the other groups")
}

func TestMessageRepostDefaultsWhenGroupHasNoRepostSettings(t *testing.T) {
	// A group with no `reposts` entry falls back to V1's defaults
	// (offer 3 / wanted 7). Previously the SQL fallback emitted a PHP hash
	// literal that failed to parse as JSON, giving interval 0 and making every
	// such group instantly eligible.
	prefix := uniquePrefix("repost_def")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix+"_nosettings")
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, posterID, groupID, utils.ROLE_MEMBER)
	_, token := CreateTestSession(t, posterID)

	// No reposts key at all.
	db.Exec("UPDATE `groups` SET settings = JSON_OBJECT() WHERE id = ?", groupID)

	// Arrival now, inside the 3-day default offer interval.
	msgID := CreateTestMessage(t, posterID, groupID, "OFFER: Repost default settings test", 55.9533, -3.1883)

	url := fmt.Sprintf("/api/message/%d?jwt=%s", msgID, token)
	resp, err := getApp().Test(httptest.NewRequest("GET", url, nil))
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var msg message.Message
	json2.Unmarshal(rsp(resp), &msg)

	assert.False(t, msg.Canrepost, "A just-posted message should not be repostable under the default 3-day offer interval")
	assert.NotNil(t, msg.Repostat, "Repostat should be set")
	if msg.Repostat != nil {
		assert.True(t, msg.Repostat.After(time.Now()), "Default repost time should be 3 days after arrival")
	}

	// Age it past the default interval and it becomes repostable.
	db.Exec("UPDATE messages_groups SET arrival = DATE_SUB(NOW(), INTERVAL 5 DAY) WHERE msgid = ?", msgID)

	resp, err = getApp().Test(httptest.NewRequest("GET", url, nil))
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	json2.Unmarshal(rsp(resp), &msg)
	assert.True(t, msg.Canrepost, "Message older than the default 3-day offer interval should be repostable")
}

func TestPostMessageSpamLastGroupSoftDeletesMessage(t *testing.T) {
	prefix := uniquePrefix("spam_pg_last")
	db := database.DBConn

	groupA := CreateTestGroup(t, prefix+"_a")
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, posterID, groupA, utils.ROLE_MEMBER)
	CreateTestMembership(t, modID, groupA, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	msgID := createPendingMessage(t, posterID, groupA, prefix)

	// Spam on the only group.
	body := map[string]interface{}{
		"id":      msgID,
		"action":  "Spam",
		"groupid": groupA,
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message?jwt=%s", modToken)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// Group A's row should be soft-deleted.
	var deletedA int
	db.Raw("SELECT deleted FROM messages_groups WHERE msgid = ? AND groupid = ?", msgID, groupA).Scan(&deletedA)
	assert.Equal(t, 1, deletedA)

	// Message should be globally soft-deleted (was the last group).
	var isDeleted int
	db.Raw("SELECT CASE WHEN deleted IS NOT NULL AND deleted > '2000-01-01' THEN 1 ELSE 0 END FROM messages WHERE id = ?", msgID).Scan(&isDeleted)
	assert.Equal(t, 1, isDeleted, "Message should be soft-deleted when spammed from last group")
}

func TestPostMessageApprovePerGroupSpamtype(t *testing.T) {
	prefix := uniquePrefix("appr_pg_spam")
	db := database.DBConn

	groupA := CreateTestGroup(t, prefix+"_a")
	groupB := CreateTestGroup(t, prefix+"_b")
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, posterID, groupA, utils.ROLE_MEMBER)
	CreateTestMembership(t, posterID, groupB, utils.ROLE_MEMBER)
	CreateTestMembership(t, modID, groupA, utils.ROLE_MODERATOR)
	CreateTestMembership(t, modID, groupB, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	// Create a message on both groups flagged as spam via per-group spamtype.
	msgID := createPendingMessage(t, posterID, groupA, prefix)
	db.Exec("INSERT INTO messages_groups (msgid, groupid, arrival, collection, autoreposts) VALUES (?, ?, NOW(), 'Pending', 0)", msgID, groupB)
	db.Exec("UPDATE messages_groups SET spamtype = 'Whitelisted' WHERE msgid = ? AND groupid = ?", msgID, groupA)

	// Approve on group A — should check per-group spamtype and record ham.
	body := map[string]interface{}{
		"id":      msgID,
		"action":  "Approve",
		"groupid": groupA,
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message?jwt=%s", modToken)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// Should have created a messages_spamham record for Ham.
	var spamham string
	db.Raw("SELECT spamham FROM messages_spamham WHERE msgid = ?", msgID).Scan(&spamham)
	assert.Equal(t, "Ham", spamham, "Approving a per-group spam-flagged message should record Ham")
}

func TestListMessagesMTMultiGroupNoDuplicates(t *testing.T) {
	prefix := uniquePrefix("listmt_dedup")
	db := database.DBConn

	groupA := CreateTestGroup(t, prefix+"_a")
	groupB := CreateTestGroup(t, prefix+"_b")
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, posterID, groupA, utils.ROLE_MEMBER)
	CreateTestMembership(t, posterID, groupB, utils.ROLE_MEMBER)
	CreateTestMembership(t, modID, groupA, utils.ROLE_MODERATOR)
	CreateTestMembership(t, modID, groupB, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	// Create a message on both groups as Pending.
	msgID := createPendingMessage(t, posterID, groupA, prefix)
	db.Exec("INSERT INTO messages_groups (msgid, groupid, arrival, collection, autoreposts, contentcheck_checked_at) VALUES (?, ?, NOW(), 'Pending', 0, NOW())", msgID, groupB)

	// List Pending messages via ModTools endpoint (no groupid filter).
	url := fmt.Sprintf("/api/modtools/messages?collection=Pending&jwt=%s", modToken)
	req := httptest.NewRequest("GET", url, nil)
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	msgs := result["messages"].([]interface{})

	// Count how many times our msgID appears — should be exactly 1.
	// /api/modtools/messages returns message IDs only (float64 via JSON), not full objects.
	count := 0
	for _, id := range msgs {
		if uint64(id.(float64)) == msgID {
			count++
		}
	}
	assert.Equal(t, 1, count, "Multi-group message should appear exactly once in MT list")
}

// TestListMessagesMT_MultiGroupGlobalArrivalOrder verifies that when a mod
// covers multiple groups and queries with groupid=0, results come back in
// global arrival DESC order (not grouped by groupid), and that the
// pagination context correctly returns the next page.  Regression test for
// the UNION ALL rewrite that replaced `WHERE mg.groupid IN (list)`.
func TestListMessagesMT_MultiGroupGlobalArrivalOrder(t *testing.T) {
	prefix := uniquePrefix("listmt_globalorder")
	db := database.DBConn

	groupA := CreateTestGroup(t, prefix+"_a")
	groupB := CreateTestGroup(t, prefix+"_b")
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, posterID, groupA, utils.ROLE_MEMBER)
	CreateTestMembership(t, posterID, groupB, utils.ROLE_MEMBER)
	CreateTestMembership(t, modID, groupA, utils.ROLE_MODERATOR)
	CreateTestMembership(t, modID, groupB, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	// Interleave arrival ages across the two groups so any per-group
	// ordering in results is obvious.  ages are days ago (older = larger).
	ages := []int{10, 8, 6, 4, 2}
	groups := []uint64{groupA, groupB, groupA, groupB, groupA}
	msgIDs := make([]uint64, len(ages))
	for i := range msgIDs {
		msgIDs[i] = CreateTestMessageWithArrival(t, posterID, groups[i],
			fmt.Sprintf("%s item %d", prefix, i), 52.0, -1.0, ages[i])
	}
	defer func() {
		for _, id := range msgIDs {
			db.Exec("DELETE FROM messages_groups WHERE msgid = ?", id)
			db.Exec("DELETE FROM messages_spatial WHERE msgid = ?", id)
			db.Exec("DELETE FROM messages WHERE id = ?", id)
		}
	}()

	// Expected order newest -> oldest (ages ascending => reverse of creation).
	expectedDesc := []uint64{msgIDs[4], msgIDs[3], msgIDs[2], msgIDs[1], msgIDs[0]}

	// Page 1: limit 3 newest, spanning both groups.  fromuser filter keeps
	// the assertion independent of unrelated messages in the shared DB.
	page1URL := fmt.Sprintf("/api/modtools/messages?collection=Approved&fromuser=%d&limit=3&jwt=%s",
		posterID, modToken)
	resp, err := getApp().Test(httptest.NewRequest("GET", page1URL, nil))
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var body1 map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&body1)
	page1 := body1["messages"].([]interface{})
	require.Equal(t, 3, len(page1), "First page should have 3 messages")

	got1 := make([]uint64, len(page1))
	for i, id := range page1 {
		got1[i] = uint64(id.(float64))
	}
	assert.Equal(t, expectedDesc[:3], got1,
		"First page must be in global arrival DESC order, not grouped by groupid")

	// Page 2 via pagination context.
	ctxObj, _ := body1["context"].(map[string]interface{})
	require.NotNil(t, ctxObj, "Pagination context should be present when page is full")
	ctxBytes, _ := json.Marshal(ctxObj)
	page2URL := fmt.Sprintf("/api/modtools/messages?collection=Approved&fromuser=%d&limit=3&context=%s&jwt=%s",
		posterID, url.QueryEscape(string(ctxBytes)), modToken)
	resp2, err := getApp().Test(httptest.NewRequest("GET", page2URL, nil))
	assert.NoError(t, err)
	assert.Equal(t, 200, resp2.StatusCode)

	var body2 map[string]interface{}
	json.NewDecoder(resp2.Body).Decode(&body2)
	page2 := body2["messages"].([]interface{})
	require.Equal(t, 2, len(page2), "Second page should have the remaining 2 messages")

	got2 := make([]uint64, len(page2))
	for i, id := range page2 {
		got2[i] = uint64(id.(float64))
	}
	assert.Equal(t, expectedDesc[3:], got2,
		"Second page must continue the global arrival DESC ordering")
}

// TestListMessagesMT_PaginationCursorUsesMaxArrival verifies that when the last
// message of a page is cross-posted to several queried groups, the pagination
// cursor uses its MAX(arrival) across those groups — matching the list's
// MAX(arrival) ordering — rather than an arbitrary group's arrival.
func TestListMessagesMT_PaginationCursorUsesMaxArrival(t *testing.T) {
	prefix := uniquePrefix("listmt_cursor")
	db := database.DBConn

	groupA := CreateTestGroup(t, prefix+"_a")
	groupB := CreateTestGroup(t, prefix+"_b")
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, posterID, groupA, utils.ROLE_MEMBER)
	CreateTestMembership(t, posterID, groupB, utils.ROLE_MEMBER)
	CreateTestMembership(t, modID, groupA, utils.ROLE_MODERATOR)
	CreateTestMembership(t, modID, groupB, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	// Two single-group messages (newest), then a cross-posted message whose two
	// group arrivals straddle: older on A (10d), newer on B (6d). Its sort key is
	// MAX(arrival) = the 6-day-ago B arrival, so it is the oldest of the three.
	m0 := CreateTestMessageWithArrival(t, posterID, groupA, prefix+" m0", 52.0, -1.0, 2)
	m1 := CreateTestMessageWithArrival(t, posterID, groupA, prefix+" m1", 52.0, -1.0, 4)
	m2 := CreateTestMessageWithArrival(t, posterID, groupA, prefix+" m2", 52.0, -1.0, 10)
	db.Exec("INSERT INTO messages_groups (msgid, groupid, collection, deleted, arrival, autoreposts) "+
		"VALUES (?, ?, 'Approved', 0, DATE_SUB(NOW(), INTERVAL 6 DAY), 0)", m2, groupB)
	defer func() {
		for _, id := range []uint64{m0, m1, m2} {
			db.Exec("DELETE FROM messages_groups WHERE msgid = ?", id)
			db.Exec("DELETE FROM messages_spatial WHERE msgid = ?", id)
			db.Exec("DELETE FROM messages WHERE id = ?", id)
		}
	}()

	// Full page of 3 (all mod groups, fromuser-isolated) → cursor present, last = m2.
	pageURL := fmt.Sprintf("/api/modtools/messages?collection=Approved&fromuser=%d&limit=3&jwt=%s",
		posterID, modToken)
	resp, err := getApp().Test(httptest.NewRequest("GET", pageURL, nil))
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var body map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&body)
	page := body["messages"].([]interface{})
	require.Equal(t, 3, len(page))
	assert.Equal(t, m2, uint64(page[2].(float64)), "cross-posted message sorts last by MAX(arrival)")

	ctxObj, ok := body["context"].(map[string]interface{})
	require.True(t, ok, "pagination context should be present on a full page")

	// Cursor must equal m2's MAX(arrival) across the queried groups (the 6-day B
	// arrival), not the older 10-day A arrival.
	var maxArr, minArr time.Time
	db.Raw("SELECT MAX(arrival) FROM messages_groups WHERE msgid = ? AND groupid IN (?) AND deleted = 0",
		m2, []uint64{groupA, groupB}).Scan(&maxArr)
	db.Raw("SELECT MIN(arrival) FROM messages_groups WHERE msgid = ? AND groupid IN (?) AND deleted = 0",
		m2, []uint64{groupA, groupB}).Scan(&minArr)
	assert.Equal(t, maxArr.Unix(), int64(ctxObj["Date"].(float64)), "cursor should be MAX(arrival)")
	assert.NotEqual(t, minArr.Unix(), int64(ctxObj["Date"].(float64)), "cursor must not be the older group's arrival")
}

// Cross-group authorization tests: a mod of group A must not be able to
// perform moderation actions on a message that's only on group B, even
// though the message is visible to them (because they mod one of its groups).

func TestPostMessageApproveCrossGroupAttack403(t *testing.T) {
	prefix := uniquePrefix("attack_approve")
	db := database.DBConn

	groupA := CreateTestGroup(t, prefix+"_a")
	groupB := CreateTestGroup(t, prefix+"_b")
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	modAID := CreateTestUser(t, prefix+"_moda", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, posterID, groupA, utils.ROLE_MEMBER)
	CreateTestMembership(t, posterID, groupB, utils.ROLE_MEMBER)
	CreateTestMembership(t, modAID, groupA, utils.ROLE_MODERATOR)
	// modAID is NOT a mod of groupB.
	_, modAToken := CreateTestSession(t, modAID)

	// Message on both groups.
	msgID := createPendingMessage(t, posterID, groupA, prefix)
	db.Exec("INSERT INTO messages_groups (msgid, groupid, arrival, collection, autoreposts) VALUES (?, ?, NOW(), 'Pending', 0)", msgID, groupB)

	// Mod A attempts to approve on group B — must be rejected.
	body := map[string]interface{}{
		"id":      msgID,
		"action":  "Approve",
		"groupid": groupB,
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message?jwt=%s", modAToken)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 403, resp.StatusCode, "Mod of group A must not approve on group B")

	// Group B row should still be Pending.
	var collection string
	db.Raw("SELECT collection FROM messages_groups WHERE msgid = ? AND groupid = ?", msgID, groupB).Scan(&collection)
	assert.Equal(t, "Pending", collection, "Group B should remain Pending")
}

func TestPostMessageGlobalApproveNarrowsToAuthorizedGroups(t *testing.T) {
	// A mod of only group A performing a global approve must approve only on group A,
	// leaving group B's row untouched.
	prefix := uniquePrefix("narrow_approve")
	db := database.DBConn

	groupA := CreateTestGroup(t, prefix+"_a")
	groupB := CreateTestGroup(t, prefix+"_b")
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	modAID := CreateTestUser(t, prefix+"_moda", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, posterID, groupA, utils.ROLE_MEMBER)
	CreateTestMembership(t, posterID, groupB, utils.ROLE_MEMBER)
	CreateTestMembership(t, modAID, groupA, utils.ROLE_MODERATOR)
	_, modAToken := CreateTestSession(t, modAID)

	msgID := createPendingMessage(t, posterID, groupA, prefix)
	db.Exec("INSERT INTO messages_groups (msgid, groupid, arrival, collection, autoreposts) VALUES (?, ?, NOW(), 'Pending', 0)", msgID, groupB)

	// Global approve (no groupid).
	body := map[string]interface{}{
		"id":     msgID,
		"action": "Approve",
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message?jwt=%s", modAToken)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var collA, collB string
	db.Raw("SELECT collection FROM messages_groups WHERE msgid = ? AND groupid = ?", msgID, groupA).Scan(&collA)
	db.Raw("SELECT collection FROM messages_groups WHERE msgid = ? AND groupid = ?", msgID, groupB).Scan(&collB)
	assert.Equal(t, "Approved", collA, "Group A should be approved")
	assert.Equal(t, "Pending", collB, "Group B must stay Pending — mod A isn't authorized")
}

func TestPostMessageRejectCrossGroupAttack403(t *testing.T) {
	prefix := uniquePrefix("attack_reject")
	db := database.DBConn

	groupA := CreateTestGroup(t, prefix+"_a")
	groupB := CreateTestGroup(t, prefix+"_b")
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	modAID := CreateTestUser(t, prefix+"_moda", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, posterID, groupA, utils.ROLE_MEMBER)
	CreateTestMembership(t, posterID, groupB, utils.ROLE_MEMBER)
	CreateTestMembership(t, modAID, groupA, utils.ROLE_MODERATOR)
	_, modAToken := CreateTestSession(t, modAID)

	msgID := createPendingMessage(t, posterID, groupA, prefix)
	db.Exec("INSERT INTO messages_groups (msgid, groupid, arrival, collection, autoreposts) VALUES (?, ?, NOW(), 'Pending', 0)", msgID, groupB)

	body := map[string]interface{}{
		"id":      msgID,
		"action":  "Reject",
		"groupid": groupB,
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message?jwt=%s", modAToken)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 403, resp.StatusCode, "Mod of group A must not reject on group B")
}

func TestPostMessageHoldCrossGroupAttack403(t *testing.T) {
	prefix := uniquePrefix("attack_hold")
	db := database.DBConn

	groupA := CreateTestGroup(t, prefix+"_a")
	groupB := CreateTestGroup(t, prefix+"_b")
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	modAID := CreateTestUser(t, prefix+"_moda", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, posterID, groupA, utils.ROLE_MEMBER)
	CreateTestMembership(t, posterID, groupB, utils.ROLE_MEMBER)
	CreateTestMembership(t, modAID, groupA, utils.ROLE_MODERATOR)
	_, modAToken := CreateTestSession(t, modAID)

	msgID := createPendingMessage(t, posterID, groupA, prefix)
	db.Exec("INSERT INTO messages_groups (msgid, groupid, arrival, collection, autoreposts) VALUES (?, ?, NOW(), 'Pending', 0)", msgID, groupB)

	body := map[string]interface{}{
		"id":      msgID,
		"action":  "Hold",
		"groupid": groupB,
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message?jwt=%s", modAToken)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 403, resp.StatusCode, "Mod of group A must not hold on group B")

	var heldby *uint64
	db.Raw("SELECT heldby FROM messages_groups WHERE msgid = ? AND groupid = ?", msgID, groupB).Scan(&heldby)
	assert.Nil(t, heldby, "Group B heldby must remain NULL")
}

func TestPostMessageSpamCrossGroupAttack403(t *testing.T) {
	prefix := uniquePrefix("attack_spam")
	db := database.DBConn

	groupA := CreateTestGroup(t, prefix+"_a")
	groupB := CreateTestGroup(t, prefix+"_b")
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	modAID := CreateTestUser(t, prefix+"_moda", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, posterID, groupA, utils.ROLE_MEMBER)
	CreateTestMembership(t, posterID, groupB, utils.ROLE_MEMBER)
	CreateTestMembership(t, modAID, groupA, utils.ROLE_MODERATOR)
	_, modAToken := CreateTestSession(t, modAID)

	msgID := createPendingMessage(t, posterID, groupA, prefix)
	db.Exec("INSERT INTO messages_groups (msgid, groupid, arrival, collection, autoreposts) VALUES (?, ?, NOW(), 'Pending', 0)", msgID, groupB)

	body := map[string]interface{}{
		"id":      msgID,
		"action":  "Spam",
		"groupid": groupB,
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message?jwt=%s", modAToken)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 403, resp.StatusCode, "Mod of group A must not mark spam on group B")

	var deleted int
	db.Raw("SELECT deleted FROM messages_groups WHERE msgid = ? AND groupid = ?", msgID, groupB).Scan(&deleted)
	assert.Equal(t, 0, deleted, "Group B row must not be soft-deleted by unauthorized spam")
}

func TestPostMessageDeleteCrossGroupAttack403(t *testing.T) {
	prefix := uniquePrefix("attack_del")
	db := database.DBConn

	groupA := CreateTestGroup(t, prefix+"_a")
	groupB := CreateTestGroup(t, prefix+"_b")
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	modAID := CreateTestUser(t, prefix+"_moda", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, posterID, groupA, utils.ROLE_MEMBER)
	CreateTestMembership(t, posterID, groupB, utils.ROLE_MEMBER)
	CreateTestMembership(t, modAID, groupA, utils.ROLE_MODERATOR)
	_, modAToken := CreateTestSession(t, modAID)

	msgID := createPendingMessage(t, posterID, groupA, prefix)
	db.Exec("INSERT INTO messages_groups (msgid, groupid, arrival, collection, autoreposts) VALUES (?, ?, NOW(), 'Approved', 0)", msgID, groupB)

	body := map[string]interface{}{
		"id":      msgID,
		"action":  "Delete",
		"groupid": groupB,
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message?jwt=%s", modAToken)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 403, resp.StatusCode, "Mod of group A must not delete on group B")

	var count int64
	db.Raw("SELECT COUNT(*) FROM messages_groups WHERE msgid = ? AND groupid = ?", msgID, groupB).Scan(&count)
	assert.Equal(t, int64(1), count, "Group B row must still exist")
}

// =============================================================================
// GET /message/:id — postings visibility (V1 returns postings to all callers)
// =============================================================================

func TestMessagePostingsVisibleToRegularUser(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("msgpostings")

	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	viewerID := CreateTestUser(t, prefix+"_viewer", utils.SYSTEMROLE_USER)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, posterID, groupID, utils.ROLE_MEMBER)
	_, viewerToken := CreateTestSession(t, viewerID)

	msgID := CreateTestMessage(t, posterID, groupID, prefix+" offer item", 55.9533, -3.1883)

	// Ensure a messages_postings row exists (CreateTestMessage may not insert one).
	var postingCount int64
	db.Raw("SELECT COUNT(*) FROM messages_postings WHERE msgid = ?", msgID).Scan(&postingCount)
	if postingCount == 0 {
		var gname string
		db.Raw("SELECT COALESCE(namefull, nameshort) FROM `groups` WHERE id = ?", groupID).Scan(&gname)
		db.Exec("INSERT INTO messages_postings (msgid, groupid, date) VALUES (?, ?, NOW())", msgID, groupID)
	}

	resp, err := getApp().Test(httptest.NewRequest("GET",
		fmt.Sprintf("/api/message/%d?jwt=%s", msgID, viewerToken), nil))
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var msg message.Message
	json.NewDecoder(resp.Body).Decode(&msg)
	assert.NotEmpty(t, msg.Postings, "postings should be visible to regular authenticated users (V1 parity)")
}

func TestMessagePostingsVisibleUnauthenticated(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("msgpostingsanon")

	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, posterID, groupID, utils.ROLE_MEMBER)

	msgID := CreateTestMessage(t, posterID, groupID, prefix+" offer item", 55.9533, -3.1883)

	var postingCount int64
	db.Raw("SELECT COUNT(*) FROM messages_postings WHERE msgid = ?", msgID).Scan(&postingCount)
	if postingCount == 0 {
		db.Exec("INSERT INTO messages_postings (msgid, groupid, date) VALUES (?, ?, NOW())", msgID, groupID)
	}

	resp, err := getApp().Test(httptest.NewRequest("GET",
		fmt.Sprintf("/api/message/%d", msgID), nil))
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var msg message.Message
	json.NewDecoder(resp.Body).Decode(&msg)
	assert.NotEmpty(t, msg.Postings, "postings should be visible to unauthenticated callers (V1 parity)")
}

// TestPatchMessageGroupidUpdatesDraft verifies the repost flow bug:
// PATCH /message with groupid must persist the new group to messages_drafts
// so that the subsequent JoinAndPost (which reads messages_drafts.groupid)
// posts to the user's chosen group, not the original one.
//
// PHP parity: message.php:371-372 does this explicitly after every PATCH.
// The Go handler accepted groupid in PatchMessageRequest but never wrote it.
func TestPatchMessageGroupidUpdatesDraft(t *testing.T) {
	prefix := uniquePrefix("patch_groupid_draft")
	db := database.DBConn

	group1ID := CreateTestGroup(t, prefix+"_g1")
	group2ID := CreateTestGroup(t, prefix+"_g2")
	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, userID, group1ID, utils.ROLE_MEMBER)
	_, token := CreateTestSession(t, userID)

	// Create message on group1, then move to draft (simulating user pressing "Repost").
	msgID := createPendingMessage(t, userID, group1ID, prefix)

	rejectBody := map[string]interface{}{"id": msgID, "action": "RejectToDraft"}
	rejectBytes, _ := json.Marshal(rejectBody)
	req := httptest.NewRequest("POST", "/api/message?jwt="+token, bytes.NewBuffer(rejectBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// Baseline: draft should record the original group.
	var draftGroupid uint64
	db.Raw("SELECT groupid FROM messages_drafts WHERE msgid = ?", msgID).Scan(&draftGroupid)
	assert.Equal(t, group1ID, draftGroupid, "draft should initially record the original group")

	// User changes group selection via PATCH.
	patchBody := map[string]interface{}{"id": msgID, "groupid": group2ID}
	patchBytes, _ := json.Marshal(patchBody)
	req2 := httptest.NewRequest("PATCH", "/api/message?jwt="+token, bytes.NewBuffer(patchBytes))
	req2.Header.Set("Content-Type", "application/json")
	resp2, err := getApp().Test(req2)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp2.StatusCode)

	// messages_drafts.groupid must be updated — this is the key assertion.
	db.Raw("SELECT groupid FROM messages_drafts WHERE msgid = ?", msgID).Scan(&draftGroupid)
	assert.Equal(t, group2ID, draftGroupid, "PATCH with groupid must update messages_drafts.groupid")

	// JoinAndPost without explicit groupid — must read from messages_drafts and land on group2.
	joinBody := map[string]interface{}{"id": msgID, "action": "JoinAndPost"}
	joinBytes, _ := json.Marshal(joinBody)
	req3 := httptest.NewRequest("POST", "/api/message?jwt="+token, bytes.NewBuffer(joinBytes))
	req3.Header.Set("Content-Type", "application/json")
	resp3, err := getApp().Test(req3)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp3.StatusCode)

	var joinResult map[string]interface{}
	json.NewDecoder(resp3.Body).Decode(&joinResult)
	assert.Equal(t, float64(group2ID), joinResult["groupid"], "JoinAndPost should use the new group, not the original")

	// Message must be in group2 only (group1's row was hard-deleted by
	// RejectToDraft, so this checks it's genuinely gone, not just not live).
	var mgCount1 int64
	db.Raw("SELECT COUNT(*) FROM messages_groups WHERE msgid = ? AND groupid = ?", msgID, group1ID).Scan(&mgCount1)
	assert.Equal(t, int64(0), mgCount1, "message must not land on original group1")

	var mgCount2 int64
	db.Raw("SELECT COUNT(*) FROM messages_groups WHERE msgid = ? AND groupid = ?", msgID, group2ID).Scan(&mgCount2)
	assert.Equal(t, int64(1), mgCount2, "message must land on the user-selected group2")
}

// --- Partner key auth for POST /message (actions) ---

func TestPostMessagePartnerAuthPromise(t *testing.T) {
	prefix := uniquePrefix("msg_postpartner")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)
	// tnuserid is UNIQUE in production, so release it from any user left by an
	// earlier run before claiming it.
	db.Exec("UPDATE users SET tnuserid = NULL WHERE tnuserid = ?", 77701)
	db.Exec("UPDATE users SET tnuserid = ? WHERE id = ?", 77701, ownerID)

	msgID := CreateTestMessage(t, ownerID, groupID, prefix+" Offer", 55.9533, -3.1883)
	key := insertTestPartnerKeyMsg(t, prefix, "tn.com")
	defer db.Exec("DELETE FROM partners_keys WHERE partner = ?", prefix+"_partner")

	body := map[string]interface{}{
		"id":     msgID,
		"action": "Promise",
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message?partner=%s&tnuserid=77701&email=%s@tn.com", key, prefix+"_owner")
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)
}

func TestPostMessagePartnerAuthByTnPostid(t *testing.T) {
	prefix := uniquePrefix("msg_postpartnertn")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)
	// tnuserid is UNIQUE in production, so release it from any user left by an
	// earlier run before claiming it.
	db.Exec("UPDATE users SET tnuserid = NULL WHERE tnuserid = ?", 77702)
	db.Exec("UPDATE users SET tnuserid = ? WHERE id = ?", 77702, ownerID)

	msgID := CreateTestMessage(t, ownerID, groupID, prefix+" Offer", 55.9533, -3.1883)
	tnpostid := fmt.Sprintf("tn-%d", msgID)
	db.Exec("UPDATE messages SET tnpostid = ? WHERE id = ?", tnpostid, msgID)

	key := insertTestPartnerKeyMsg(t, prefix, "tn.com")
	defer db.Exec("DELETE FROM partners_keys WHERE partner = ?", prefix+"_partner")

	// Send action with tnpostid instead of id.
	body := map[string]interface{}{
		"tnpostid": tnpostid,
		"action":   "Promise",
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message?partner=%s&tnuserid=77702&email=%s@tn.com", key, prefix+"_owner")
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)
}

func TestPostMessagePartnerInvalidKey(t *testing.T) {
	prefix := uniquePrefix("msg_postpartbad")

	groupID := CreateTestGroup(t, prefix)
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)
	msgID := CreateTestMessage(t, ownerID, groupID, prefix+" Offer", 55.9533, -3.1883)

	body := map[string]interface{}{
		"id":     msgID,
		"action": "Promise",
	}
	bodyBytes, _ := json.Marshal(body)
	req := httptest.NewRequest("POST", "/api/message?partner=bad_key&tnuserid=1&email=x@tn.com", bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 403, resp.StatusCode)
}

// --- PATCH /message/tn/:tnpostid (edit by TN post ID) ---

func TestPatchMessageByTnPostid(t *testing.T) {
	prefix := uniquePrefix("msg_patchtn")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)
	db.Exec("UPDATE users SET tnuserid = ? WHERE id = ?", 77703, ownerID)

	msgID := CreateTestMessage(t, ownerID, groupID, prefix+" Offer", 55.9533, -3.1883)
	tnpostid := fmt.Sprintf("tn-%d", msgID)
	db.Exec("UPDATE messages SET tnpostid = ? WHERE id = ?", tnpostid, msgID)

	key := insertTestPartnerKeyMsg(t, prefix, "tn.com")
	defer db.Exec("DELETE FROM partners_keys WHERE partner = ?", prefix+"_partner")

	body := map[string]interface{}{
		"subject": "TN Updated Subject",
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message/tn/%s?partner=%s&tnuserid=77703&email=%s@tn.com", tnpostid, key, prefix+"_owner")
	req := httptest.NewRequest("PATCH", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var subject string
	db.Raw("SELECT subject FROM messages WHERE id = ?", msgID).Scan(&subject)
	assert.Equal(t, "TN Updated Subject", subject)
}

func TestPatchMessageByTnPostidNotFound(t *testing.T) {
	prefix := uniquePrefix("msg_patchtn404")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)
	db.Exec("UPDATE users SET tnuserid = ? WHERE id = ?", 77704, ownerID)

	key := insertTestPartnerKeyMsg(t, prefix, "tn.com")
	defer db.Exec("DELETE FROM partners_keys WHERE partner = ?", prefix+"_partner")

	body := map[string]interface{}{
		"subject": "Should Not Work",
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message/tn/nonexistent-tn-id?partner=%s&tnuserid=77704&email=%s@tn.com", key, prefix+"_owner")
	req := httptest.NewRequest("PATCH", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 404, resp.StatusCode)
}

// TestPatchMessageByTnPostidUpdatesLocationFromCoordinates verifies that a TN edit
// carrying fresh lat/lng but no Freegle location/locationid (TN only ever knows GPS
// coordinates for a post, never Freegle's internal location rows) re-derives
// locationid from the new coordinates instead of leaving it pinned to whatever it was
// before the edit. The subject keeps the member's own words.
// Regression test for Discourse 9908: a TN post's postcode could never be corrected
// because locationid never followed a coordinates-only edit.
func TestPatchMessageByTnPostidUpdatesLocationFromCoordinates(t *testing.T) {
	prefix := uniquePrefix("msg_patchtn_loc")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)
	db.Exec("UPDATE users SET tnuserid = ? WHERE id = ?", 77705, ownerID)

	msgID := CreateTestMessage(t, ownerID, groupID, prefix+" Offer", 52.006292, -4.939858)
	tnpostid := fmt.Sprintf("tn-loc-%d", msgID)

	// Give the message a matched item (as every TN message has - confirmed against
	// production), and pin it to the OLD test-fixture postcode/coords (SA65 9ET) so
	// locationid and lat/lng agree before the edit, as a real pre-edit message would.
	itemName := prefix + " Item"
	db.Exec("INSERT INTO items (name) VALUES (?) ON DUPLICATE KEY UPDATE id = LAST_INSERT_ID(id)", itemName)
	var itemID uint64
	db.Raw("SELECT id FROM items WHERE name = ?", itemName).Scan(&itemID)
	db.Exec("INSERT INTO messages_items (msgid, itemid) VALUES (?, ?)", msgID, itemID)
	db.Exec("UPDATE messages SET tnpostid = ?, locationid = ?, lat = ?, lng = ? WHERE id = ?",
		tnpostid, 1687412, 52.006292, -4.939858, msgID)

	key := insertTestPartnerKeyMsg(t, prefix, "tn.com")
	defer db.Exec("DELETE FROM partners_keys WHERE partner = ?", prefix+"_partner")

	// TN edits the post with new coordinates only - no location/locationid, since TN
	// doesn't know Freegle's internal location rows.
	body := map[string]interface{}{
		"lat": 55.957571,
		"lng": -3.205333,
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message/tn/%s?partner=%s&tnuserid=77705&email=%s@tn.com", tnpostid, key, prefix+"_owner")
	req := httptest.NewRequest("PATCH", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var locationID uint64
	var subject string
	db.Raw("SELECT locationid FROM messages WHERE id = ?", msgID).Scan(&locationID)
	db.Raw("SELECT subject FROM messages WHERE id = ?", msgID).Scan(&subject)

	assert.Equal(t, uint64(1000001), locationID, "locationid should follow the new coordinates, not stay pinned to the old postcode")
	// The place in a TN subject is the member's own words, which Trash Nothing asked us not to
	// change; when the member edits it, Trash Nothing sends the new subject with the edit.
	assert.Equal(t, prefix+" Offer", subject, "a Trash Nothing edit must not rewrite the member's subject")
}

// TestPatchMessageByTnPostidUpdatesAllMessages verifies that PATCH /message/tn/:tnpostid
// updates ALL Freegle messages sharing the same tnpostid (not just the first one).
func TestPatchMessageByTnPostidUpdatesAllMessages(t *testing.T) {
	prefix := uniquePrefix("patchtn_multi")
	db := database.DBConn

	group1ID := CreateTestGroup(t, prefix+"_g1")
	group2ID := CreateTestGroup(t, prefix+"_g2")
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, ownerID, group1ID, utils.ROLE_MEMBER)
	CreateTestMembership(t, ownerID, group2ID, utils.ROLE_MEMBER)
	db.Exec("UPDATE users SET tnuserid = ? WHERE id = ?", 88801, ownerID)

	tnpostid := fmt.Sprintf("tn-multi-%s", prefix)
	msg1ID := CreateTestMessage(t, ownerID, group1ID, prefix+" Offer G1", 55.9533, -3.1883)
	msg2ID := CreateTestMessage(t, ownerID, group2ID, prefix+" Offer G2", 55.9533, -3.1883)
	db.Exec("UPDATE messages SET tnpostid = ? WHERE id IN (?, ?)", tnpostid, msg1ID, msg2ID)

	key := insertTestPartnerKeyMsg(t, prefix, "tn.com")
	defer db.Exec("DELETE FROM partners_keys WHERE partner = ?", prefix+"_partner")

	body := map[string]interface{}{"subject": "TN Multi Updated Subject"}
	bodyBytes, _ := json.Marshal(body)
	reqURL := fmt.Sprintf("/api/message/tn/%s?partner=%s&tnuserid=88801&email=%s@tn.com", tnpostid, key, prefix+"_owner")
	req := httptest.NewRequest("PATCH", reqURL, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var subject1, subject2 string
	db.Raw("SELECT subject FROM messages WHERE id = ?", msg1ID).Scan(&subject1)
	db.Raw("SELECT subject FROM messages WHERE id = ?", msg2ID).Scan(&subject2)
	assert.Equal(t, "TN Multi Updated Subject", subject1, "first message should be updated")
	assert.Equal(t, "TN Multi Updated Subject", subject2, "second message should also be updated")
}

// TestPatchMessageByTnPostidScrapesPhotosForAllMessages verifies that when a tnpostid
// maps to several crossposted FD messages, the TN photo scrape runs for EVERY copy, not
// just the first.  Regression test: the pic-link extraction used to strip req.Textbody
// inside the per-message loop, so the second copy read an already-stripped body, found no
// links, had its attachments deleted but never re-scraped, and ended up with no photo.
func TestPatchMessageByTnPostidScrapesPhotosForAllMessages(t *testing.T) {
	prefix := uniquePrefix("patchtn_multiscrape")
	db := database.DBConn

	group1ID := CreateTestGroup(t, prefix+"_g1")
	group2ID := CreateTestGroup(t, prefix+"_g2")
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, ownerID, group1ID, utils.ROLE_MEMBER)
	CreateTestMembership(t, ownerID, group2ID, utils.ROLE_MEMBER)
	db.Exec("UPDATE users SET tnuserid = ? WHERE id = ?", 88811, ownerID)

	tnpostid := fmt.Sprintf("tn-multiscrape-%s", prefix)
	msg1ID := CreateTestMessage(t, ownerID, group1ID, prefix+" Offer G1", 55.9533, -3.1883)
	msg2ID := CreateTestMessage(t, ownerID, group2ID, prefix+" Offer G2", 55.9533, -3.1883)
	db.Exec("UPDATE messages SET tnpostid = ? WHERE id IN (?, ?)", tnpostid, msg1ID, msg2ID)

	key := insertTestPartnerKeyMsg(t, prefix, "tn.com")
	defer db.Exec("DELETE FROM partners_keys WHERE partner = ?", prefix+"_partner")

	// Stub out the network steps so the scrape is deterministic.
	origFetcher := message.TNPageFetcher
	message.TNPageFetcher = func(pageURL string) []string {
		return []string{"https://img.trashnothing.com/fake/photo.jpg"}
	}
	defer func() { message.TNPageFetcher = origFetcher }()

	origImageFetcher := message.TNImageFetcher
	message.TNImageFetcher = func(imageURL string) ([]byte, string, error) {
		return []byte("fake-image-data"), "image/jpeg", nil
	}
	defer func() { message.TNImageFetcher = origImageFetcher }()

	// Distinct externaluid per upload so both rows survive INSERT IGNORE.
	uploadCount := 0
	origUploader := aiimage.ImageUploader
	aiimage.ImageUploader = func(data []byte, mime string) (string, error) {
		uploadCount++
		return fmt.Sprintf("freegletusd-multiscrape-%s-%d", prefix, uploadCount), nil
	}
	defer func() { aiimage.ImageUploader = origUploader }()

	origScrapeRunner := message.TNPhotoScrapeRunner
	message.TNPhotoScrapeRunner = message.ScrapeTNPhotosSync
	defer func() { message.TNPhotoScrapeRunner = origScrapeRunner }()

	textbody := "I have a sofa to give away.\n\nCheck out the pictures at:\nhttps://trashnothing.com/pics/abc123\n"
	body := map[string]interface{}{"textbody": textbody}
	bodyBytes, _ := json.Marshal(body)
	reqURL := fmt.Sprintf("/api/message/tn/%s?partner=%s&tnuserid=88811&email=%s@tn.com", tnpostid, key, prefix+"_owner")
	req := httptest.NewRequest("PATCH", reqURL, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// BOTH crossposted copies must have a scraped photo.
	var count1, count2 int64
	db.Raw("SELECT COUNT(*) FROM messages_attachments WHERE msgid = ?", msg1ID).Scan(&count1)
	db.Raw("SELECT COUNT(*) FROM messages_attachments WHERE msgid = ?", msg2ID).Scan(&count2)
	assert.Equal(t, int64(1), count1, "first crossposted copy should have the scraped photo")
	assert.Equal(t, int64(1), count2, "second crossposted copy should also have the scraped photo")
}

// TestPostMessageByTnPostidUpdatesAllMessages verifies that POST /message with tnpostid
// applies the action to ALL Freegle messages sharing the same tnpostid.
func TestPostMessageByTnPostidUpdatesAllMessages(t *testing.T) {
	prefix := uniquePrefix("posttn_multi")
	db := database.DBConn

	group1ID := CreateTestGroup(t, prefix+"_g1")
	group2ID := CreateTestGroup(t, prefix+"_g2")
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, ownerID, group1ID, utils.ROLE_MEMBER)
	CreateTestMembership(t, ownerID, group2ID, utils.ROLE_MEMBER)
	db.Exec("UPDATE users SET tnuserid = ? WHERE id = ?", 88802, ownerID)

	tnpostid := fmt.Sprintf("tn-post-multi-%s", prefix)
	msg1ID := CreateTestMessage(t, ownerID, group1ID, "OFFER: "+prefix+" Item1", 55.9533, -3.1883)
	msg2ID := CreateTestMessage(t, ownerID, group2ID, "OFFER: "+prefix+" Item2", 55.9533, -3.1883)
	db.Exec("UPDATE messages SET tnpostid = ? WHERE id IN (?, ?)", tnpostid, msg1ID, msg2ID)

	key := insertTestPartnerKeyMsg(t, prefix, "tn.com")
	defer db.Exec("DELETE FROM partners_keys WHERE partner = ?", prefix+"_partner")

	body := map[string]interface{}{
		"tnpostid": tnpostid,
		"action":   "OutcomeIntended",
		"outcome":  "Taken",
	}
	bodyBytes, _ := json.Marshal(body)
	reqURL := fmt.Sprintf("/api/message?partner=%s&tnuserid=88802&email=%s@tn.com", key, prefix+"_owner")
	req := httptest.NewRequest("POST", reqURL, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var count1, count2 int64
	db.Raw("SELECT COUNT(*) FROM messages_outcomes_intended WHERE msgid = ? AND outcome = 'Taken'", msg1ID).Scan(&count1)
	db.Raw("SELECT COUNT(*) FROM messages_outcomes_intended WHERE msgid = ? AND outcome = 'Taken'", msg2ID).Scan(&count2)
	assert.Equal(t, int64(1), count1, "first message should have outcome intended")
	assert.Equal(t, int64(1), count2, "second message should also have outcome intended")
}

// TestPatchMessageByTnPostidProtectsAllMessagesFromAIReinjection verifies that when
// a TN user removes an AI attachment via PATCH /message/tn/:tnpostid, ALL Freegle messages
// sharing that tnpostid get a messages_ai_declined row (preventing the cron from
// re-adding an AI illustration to any of them).
func TestPatchMessageByTnPostidProtectsAllMessagesFromAIReinjection(t *testing.T) {
	prefix := uniquePrefix("patchtn_ai_multi")
	db := database.DBConn

	group1ID := CreateTestGroup(t, prefix+"_g1")
	group2ID := CreateTestGroup(t, prefix+"_g2")
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, ownerID, group1ID, utils.ROLE_MEMBER)
	CreateTestMembership(t, ownerID, group2ID, utils.ROLE_MEMBER)
	db.Exec("UPDATE users SET tnuserid = ? WHERE id = ?", 88803, ownerID)

	tnpostid := fmt.Sprintf("tn-ai-multi-%s", prefix)
	msg1ID := CreateTestMessage(t, ownerID, group1ID, prefix+" AI Msg1", 55.0, -3.0)
	msg2ID := CreateTestMessage(t, ownerID, group2ID, prefix+" AI Msg2", 55.0, -3.0)
	db.Exec("UPDATE messages SET tnpostid = ? WHERE id IN (?, ?)", tnpostid, msg1ID, msg2ID)

	aiUID1 := "freegletusd-ai-m1-" + prefix
	aiUID2 := "freegletusd-ai-m2-" + prefix
	db.Exec("INSERT INTO messages_attachments (msgid, externaluid, externalmods, `primary`) VALUES (?, ?, '{\"ai\":true}', 1)", msg1ID, aiUID1)
	db.Exec("INSERT INTO messages_attachments (msgid, externaluid, externalmods, `primary`) VALUES (?, ?, '{\"ai\":true}', 1)", msg2ID, aiUID2)

	t.Cleanup(func() {
		db.Exec("DELETE FROM messages_attachments WHERE msgid IN (?, ?)", msg1ID, msg2ID)
		db.Exec("DELETE FROM messages_ai_declined WHERE msgid IN (?, ?)", msg1ID, msg2ID)
	})

	key := insertTestPartnerKeyMsg(t, prefix, "tn.com")
	defer db.Exec("DELETE FROM partners_keys WHERE partner = ?", prefix+"_partner")

	body := map[string]interface{}{"attachments": []uint64{}}
	bodyBytes, _ := json.Marshal(body)
	reqURL := fmt.Sprintf("/api/message/tn/%s?partner=%s&tnuserid=88803&email=%s@tn.com", tnpostid, key, prefix+"_owner")
	req := httptest.NewRequest("PATCH", reqURL, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var dec1, dec2 int64
	db.Raw("SELECT COUNT(*) FROM messages_ai_declined WHERE msgid = ?", msg1ID).Scan(&dec1)
	db.Raw("SELECT COUNT(*) FROM messages_ai_declined WHERE msgid = ?", msg2ID).Scan(&dec2)
	assert.Equal(t, int64(1), dec1, "first message should be protected from AI re-injection")
	assert.Equal(t, int64(1), dec2, "second message should also be protected from AI re-injection")

	var att1, att2 int64
	db.Raw("SELECT COUNT(*) FROM messages_attachments WHERE msgid = ?", msg1ID).Scan(&att1)
	db.Raw("SELECT COUNT(*) FROM messages_attachments WHERE msgid = ?", msg2ID).Scan(&att2)
	assert.Equal(t, int64(0), att1, "first message should have no attachments")
	assert.Equal(t, int64(0), att2, "second message should have no attachments")
}

// TestMessageAttachmentHasAIField verifies that the API returns an "ai" boolean field
// on each attachment so that TN can determine which attachments were AI-generated.
func TestMessageAttachmentHasAIField(t *testing.T) {
	prefix := uniquePrefix("attach_ai_field")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)
	_, token := CreateTestSession(t, userID)

	msgID := CreateTestMessage(t, userID, groupID, prefix+" AI Field Test", 55.0, -3.0)
	aiUID := "freegletusd-test-ai-field-" + prefix
	db.Exec("INSERT INTO messages_attachments (msgid, externaluid, externalmods, `primary`) VALUES (?, ?, '{\"ai\":true}', 1)", msgID, aiUID)

	t.Cleanup(func() {
		db.Exec("DELETE FROM messages_attachments WHERE msgid = ?", msgID)
	})

	reqURL := fmt.Sprintf("/api/message/%d?jwt=%s", msgID, token)
	req := httptest.NewRequest("GET", reqURL, nil)
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)

	attachments, ok := result["attachments"].([]interface{})
	assert.True(t, ok, "response should have attachments array")
	assert.Equal(t, 1, len(attachments), "should have one attachment")
	firstAttach, ok := attachments[0].(map[string]interface{})
	assert.True(t, ok)
	assert.Equal(t, true, firstAttach["ai"], "AI attachment should have ai:true field")
}

// Anonymous GET /api/message/:id masks 4+ digit sequences and email addresses
// in the body (defence against scraping phone numbers / contacts). A valid
// partner key is a trusted integration (e.g. Trash Nothing) and must see the
// full body so messages can be round-tripped between platforms.
func TestMessagePartnerKeyBypassesBodyMasking(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("msg_partner_mask")

	groupID := CreateTestGroup(t, prefix)
	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	msgID := CreateTestMessage(t, userID, groupID, prefix+" Mask Test", 55.0, -3.0)

	// Set a body that exercises both masking rules — a phone-like 11-digit
	// number and an email address.
	body := "Call me on 07700900123 or email someone@example.com"
	db.Exec("UPDATE messages SET textbody = ?, message = ? WHERE id = ?", body, body, msgID)

	// Register a partner key.
	partnerKey := prefix + "_key"
	db.Exec("INSERT INTO partners_keys (partner, `key`) VALUES (?, ?)", prefix+"_partner", partnerKey)
	t.Cleanup(func() {
		db.Exec("DELETE FROM partners_keys WHERE partner = ?", prefix+"_partner")
	})

	// 1. Anonymous request: body must be masked.
	resp, err := getApp().Test(httptest.NewRequest("GET", "/api/message/"+fmt.Sprint(msgID), nil), -1)
	require.NoError(t, err)
	require.Equal(t, 200, resp.StatusCode)
	var anon map[string]interface{}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&anon))
	anonBody, _ := anon["textbody"].(string)
	assert.Contains(t, anonBody, "***",
		"Anonymous caller must see masked digits/emails")
	assert.NotContains(t, anonBody, "07700900123",
		"Anonymous caller must not see raw phone number")
	assert.NotContains(t, anonBody, "someone@example.com",
		"Anonymous caller must not see raw email address")

	// 2. Partner request: body must be returned unmasked.
	resp, err = getApp().Test(httptest.NewRequest("GET",
		fmt.Sprintf("/api/message/%d?partner=%s", msgID, partnerKey), nil), -1)
	require.NoError(t, err)
	require.Equal(t, 200, resp.StatusCode)
	var partner map[string]interface{}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&partner))
	partnerBody, _ := partner["textbody"].(string)
	assert.Equal(t, body, partnerBody,
		"Valid partner key must return the textbody verbatim — no masking")

	// 3. Invalid partner key: must still mask (we don't fail the request,
	// we just treat the caller as anonymous).
	resp, err = getApp().Test(httptest.NewRequest("GET",
		"/api/message/"+fmt.Sprint(msgID)+"?partner=not_a_real_key_xyz", nil), -1)
	require.NoError(t, err)
	require.Equal(t, 200, resp.StatusCode)
	var bogus map[string]interface{}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&bogus))
	bogusBody, _ := bogus["textbody"].(string)
	assert.NotContains(t, bogusBody, "07700900123",
		"Invalid partner key must not bypass masking")
}

// --- Content check pipeline tests ---

// TestJoinAndPostUnmoderatedUserStartsPending verifies that even a user with
// an explicit non-moderated posting status starts in Pending (awaiting contentcheck).
func TestJoinAndPostUnmoderatedUserStartsPending(t *testing.T) {
	prefix := uniquePrefix("msgcc_jap_unmod")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)

	// Explicitly non-moderated posting status — previously this caused Approved.
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)
	db.Exec("UPDATE memberships SET ourPostingStatus = 'DEFAULT' WHERE userid = ? AND groupid = ?", userID, groupID)

	db.Exec("INSERT INTO messages (fromuser, type, subject, textbody, message, arrival, date, source) VALUES (?, 'Offer', 'Offer: Unmod chair', 'A chair', 'A chair', NOW(), NOW(), 'Platform')", userID)
	var msgID uint64
	db.Raw("SELECT id FROM messages WHERE fromuser = ? ORDER BY id DESC LIMIT 1", userID).Scan(&msgID)
	require.NotZero(t, msgID)
	db.Exec("INSERT INTO messages_drafts (msgid, groupid, userid) VALUES (?, ?, ?)", msgID, groupID, userID)

	body := map[string]interface{}{"id": msgID, "action": "JoinAndPost"}
	bodyBytes, _ := json.Marshal(body)
	req := httptest.NewRequest("POST", fmt.Sprintf("/api/message?jwt=%s", token), bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	require.NoError(t, err)
	require.Equal(t, 200, resp.StatusCode)

	// Must start Pending — contentcheck batch job promotes to Approved after checking.
	var collection string
	db.Raw("SELECT collection FROM messages_groups WHERE msgid = ? AND groupid = ?", msgID, groupID).Scan(&collection)
	assert.Equal(t, "Pending", collection, "all submissions must start Pending for content check processing")

	// No push_notify_group_mods task should be queued at submit time.
	var taskCount int64
	db.Raw("SELECT COUNT(*) FROM background_tasks WHERE task_type = 'push_notify_group_mods' AND processed_at IS NULL AND data LIKE ?",
		fmt.Sprintf(`%%"group_id":%d%%`, groupID)).Scan(&taskCount)
	assert.Equal(t, int64(0), taskCount, "push notification must not be queued at submit time — contentcheck batch job does that")
}

// TestContentcheckUnprocessedHiddenFromPendingQueue verifies that a message with
// contentcheck_checked_at IS NULL does not appear in the pending mod queue.
func TestContentcheckUnprocessedHiddenFromPendingQueue(t *testing.T) {
	prefix := uniquePrefix("msgcc_hidden")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)

	// Create a Pending message with contentcheck_checked_at IS NULL (unprocessed).
	db.Exec("INSERT INTO messages (fromuser, type, subject, textbody, message, arrival, date, source) VALUES (?, 'Offer', 'Offer: Hidden chair', 'A chair', 'A chair', NOW(), NOW(), 'Platform')", userID)
	var msgID uint64
	db.Raw("SELECT id FROM messages WHERE fromuser = ? ORDER BY id DESC LIMIT 1", userID).Scan(&msgID)
	require.NotZero(t, msgID)
	db.Exec("INSERT INTO messages_groups (msgid, groupid, collection, arrival, deleted) VALUES (?, ?, 'Pending', NOW(), 0)", msgID, groupID)
	// contentcheck_checked_at is NULL — should be hidden.

	req := httptest.NewRequest("GET", fmt.Sprintf("/api/modtools/messages?groupid=%d&collection=Pending&jwt=%s", groupID, modToken), nil)
	resp, err := getApp().Test(req)
	require.NoError(t, err)
	require.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	messages, _ := result["messages"].([]interface{})
	for _, m := range messages {
		assert.NotEqual(t, float64(msgID), m, "unprocessed message must not appear in pending queue")
	}
}

// TestContentcheckProcessedVisibleInPendingQueue verifies that a message with
// contentcheck_checked_at set IS visible in the pending mod queue.
func TestContentcheckProcessedVisibleInPendingQueue(t *testing.T) {
	prefix := uniquePrefix("msgcc_visible")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)

	db.Exec("INSERT INTO messages (fromuser, type, subject, textbody, message, arrival, date, source) VALUES (?, 'Offer', 'Offer: Visible chair', 'A chair', 'A chair', NOW(), NOW(), 'Platform')", userID)
	var msgID uint64
	db.Raw("SELECT id FROM messages WHERE fromuser = ? ORDER BY id DESC LIMIT 1", userID).Scan(&msgID)
	require.NotZero(t, msgID)
	// contentcheck_checked_at IS SET — should be visible.
	db.Exec("INSERT INTO messages_groups (msgid, groupid, collection, arrival, contentcheck_checked_at, deleted) VALUES (?, ?, 'Pending', NOW(), NOW(), 0)", msgID, groupID)

	req := httptest.NewRequest("GET", fmt.Sprintf("/api/modtools/messages?groupid=%d&collection=Pending&jwt=%s", groupID, modToken), nil)
	resp, err := getApp().Test(req)
	require.NoError(t, err)
	require.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	messages, _ := result["messages"].([]interface{})
	found := false
	for _, m := range messages {
		if m == float64(msgID) {
			found = true
		}
	}
	assert.True(t, found, "processed message must appear in pending queue")
}

// TestContentcheckFallbackVisibleAfter30Minutes verifies the safety-net: a message
// with contentcheck_checked_at IS NULL but arrival > 30 minutes ago IS shown.
func TestContentcheckFallbackVisibleAfter30Minutes(t *testing.T) {
	prefix := uniquePrefix("msgcc_fallback")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)

	db.Exec("INSERT INTO messages (fromuser, type, subject, textbody, message, arrival, date, source) VALUES (?, 'Offer', 'Offer: Old unprocessed chair', 'A chair', 'A chair', NOW() - INTERVAL 35 MINUTE, NOW() - INTERVAL 35 MINUTE, 'Platform')", userID)
	var msgID uint64
	db.Raw("SELECT id FROM messages WHERE fromuser = ? ORDER BY id DESC LIMIT 1", userID).Scan(&msgID)
	require.NotZero(t, msgID)
	// contentcheck_checked_at IS NULL but arrival is 35 minutes ago — safety fallback should show it.
	db.Exec("INSERT INTO messages_groups (msgid, groupid, collection, arrival, deleted) VALUES (?, ?, 'Pending', NOW() - INTERVAL 35 MINUTE, 0)", msgID, groupID)

	req := httptest.NewRequest("GET", fmt.Sprintf("/api/modtools/messages?groupid=%d&collection=Pending&jwt=%s", groupID, modToken), nil)
	resp, err := getApp().Test(req)
	require.NoError(t, err)
	require.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	messages, _ := result["messages"].([]interface{})
	found := false
	for _, m := range messages {
		if m == float64(msgID) {
			found = true
		}
	}
	assert.True(t, found, "unprocessed message older than 30 minutes must appear in pending queue as safety fallback")
}

// TestPatchMessageByTnPostid_RemovesAIPhotoWhenTextbodyHasNoPhotoLinks verifies that
// when a TN user edits their post to remove all photos (textbody has no TN photo links),
// the AI-generated attachment is deleted and the message is flagged as AI-declined so the
// illustrations cron cannot re-inject it.
func TestPatchMessageByTnPostid_RemovesAIPhotoWhenTextbodyHasNoPhotoLinks(t *testing.T) {
	prefix := uniquePrefix("patchtn_ai_photo")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)
	db.Exec("UPDATE users SET tnuserid = ? WHERE id = ?", 77801, ownerID)

	msgID := CreateTestMessage(t, ownerID, groupID, prefix+" Offer", 55.9533, -3.1883)
	tnpostid := fmt.Sprintf("tn-ai-%d", msgID)
	db.Exec("UPDATE messages SET tnpostid = ? WHERE id = ?", tnpostid, msgID)

	// Insert an AI-generated attachment on the message.
	externalUID := fmt.Sprintf("ai-uid-%d", msgID)
	db.Exec("INSERT INTO messages_attachments (msgid, externaluid, externalmods, `primary`) VALUES (?, ?, ?, 1)",
		msgID, externalUID, `{"ai":true}`)

	key := insertTestPartnerKeyMsg(t, prefix, "tn.com")
	defer db.Exec("DELETE FROM partners_keys WHERE partner = ?", prefix+"_partner")

	// PATCH with a textbody that contains no TN photo links — simulates TN user deleting their photo.
	body := map[string]interface{}{
		"textbody": "I have a sofa to give away. No photos.",
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message/tn/%s?partner=%s&tnuserid=77801&email=%s@tn.com", tnpostid, key, prefix+"_owner")
	req := httptest.NewRequest("PATCH", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// AI attachment must be gone.
	var aiCount int64
	db.Raw("SELECT COUNT(*) FROM messages_attachments WHERE msgid = ? AND externalmods LIKE ?", msgID, `%"ai":true%`).Scan(&aiCount)
	assert.Equal(t, int64(0), aiCount, "AI attachment should be removed when TN textbody has no photo links")

	// messages_ai_declined must be set so the cron cannot re-inject.
	var declinedCount int64
	db.Raw("SELECT COUNT(*) FROM messages_ai_declined WHERE msgid = ?", msgID).Scan(&declinedCount)
	assert.Equal(t, int64(1), declinedCount, "messages_ai_declined must be set to prevent cron re-injection")

	// Cleanup.
	db.Exec("DELETE FROM messages_ai_declined WHERE msgid = ?", msgID)
	db.Exec("DELETE FROM messages_attachments WHERE msgid = ?", msgID)
}

// TestPatchMessageByTnPostid_RemovesAIAndScrapesTNPhotosWhenLinksPresent verifies that
// when a TN user edits their post and the textbody contains trashnothing.com/pics/ links:
//   - The AI-generated attachment is removed and messages_ai_declined is set
//   - The pic-link block is stripped from the stored textbody
//   - The TN page fetcher is invoked and its returned image URLs are stored as attachments
func TestPatchMessageByTnPostid_RemovesAIAndScrapesTNPhotosWhenLinksPresent(t *testing.T) {
	prefix := uniquePrefix("patchtn_scrape")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)
	db.Exec("UPDATE users SET tnuserid = ? WHERE id = ?", 77802, ownerID)

	msgID := CreateTestMessage(t, ownerID, groupID, prefix+" Offer", 55.9533, -3.1883)
	tnpostid := fmt.Sprintf("tn-scrape-%d", msgID)
	db.Exec("UPDATE messages SET tnpostid = ? WHERE id = ?", tnpostid, msgID)

	// Insert an AI-generated attachment.
	aiExternalUID := fmt.Sprintf("ai-uid-scrape-%d", msgID)
	db.Exec("INSERT INTO messages_attachments (msgid, externaluid, externalmods, `primary`) VALUES (?, ?, ?, 1)",
		msgID, aiExternalUID, `{"ai":true}`)

	key := insertTestPartnerKeyMsg(t, prefix, "tn.com")
	defer db.Exec("DELETE FROM partners_keys WHERE partner = ?", prefix+"_partner")

	// Inject a fake TNPageFetcher that returns a stable image URL without real HTTP.
	fakeImageURL := "https://img.trashnothing.com/fake/photo.jpg"
	origFetcher := message.TNPageFetcher
	message.TNPageFetcher = func(pageURL string) []string {
		return []string{fakeImageURL}
	}
	defer func() { message.TNPageFetcher = origFetcher }()

	// Inject a fake TNImageFetcher that returns stub image data without real HTTP.
	origImageFetcher := message.TNImageFetcher
	message.TNImageFetcher = func(imageURL string) ([]byte, string, error) {
		return []byte("fake-image-data"), "image/jpeg", nil
	}
	defer func() { message.TNImageFetcher = origImageFetcher }()

	// Inject a fake ImageUploader that returns a stable externaluid without real TUS.
	fakeExternalUID := fmt.Sprintf("freegletusd-tn-fake-%d", msgID)
	origUploader := aiimage.ImageUploader
	aiimage.ImageUploader = func(data []byte, mime string) (string, error) {
		return fakeExternalUID, nil
	}
	defer func() { aiimage.ImageUploader = origUploader }()

	// Run scraping synchronously so the test doesn't need to sleep.
	origScrapeRunner := message.TNPhotoScrapeRunner
	message.TNPhotoScrapeRunner = message.ScrapeTNPhotosSync
	defer func() { message.TNPhotoScrapeRunner = origScrapeRunner }()

	// PATCH with a textbody containing a TN photo link block.
	textbody := "I have a sofa to give away.\n\nCheck out the pictures at:\nhttps://trashnothing.com/pics/abc123\n"
	body := map[string]interface{}{
		"textbody": textbody,
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message/tn/%s?partner=%s&tnuserid=77802&email=%s@tn.com", tnpostid, key, prefix+"_owner")
	req := httptest.NewRequest("PATCH", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// AI attachment must be gone.
	var aiCount int64
	db.Raw("SELECT COUNT(*) FROM messages_attachments WHERE msgid = ? AND externalmods LIKE ?", msgID, `%"ai":true%`).Scan(&aiCount)
	assert.Equal(t, int64(0), aiCount, "AI attachment should be removed when TN textbody has photo links")

	// messages_ai_declined must be set.
	var declinedCount int64
	db.Raw("SELECT COUNT(*) FROM messages_ai_declined WHERE msgid = ?", msgID).Scan(&declinedCount)
	assert.Equal(t, int64(1), declinedCount, "messages_ai_declined must be set to prevent cron re-injection")

	// The pic-link block should be stripped from the stored textbody.
	var storedTextbody string
	db.Raw("SELECT textbody FROM messages WHERE id = ?", msgID).Scan(&storedTextbody)
	assert.NotContains(t, storedTextbody, "trashnothing.com/pics/", "pic links should be stripped from stored textbody")
	assert.NotContains(t, storedTextbody, "Check out the pictures", "pic block header should be stripped from stored textbody")
	assert.Contains(t, storedTextbody, "sofa", "non-photo content should be preserved in textbody")

	// Verify the scraped TN photo was stored as an attachment.
	var tnCount int64
	db.Raw("SELECT COUNT(*) FROM messages_attachments WHERE msgid = ? AND externaluid = ?", msgID, fakeExternalUID).Scan(&tnCount)
	assert.Equal(t, int64(1), tnCount, "scraped TN photo should be stored as attachment")

	// Cleanup.
	db.Exec("DELETE FROM messages_ai_declined WHERE msgid = ?", msgID)
	db.Exec("DELETE FROM messages_attachments WHERE msgid = ?", msgID)
}

// TestPatchMessageByTN_ChangeSignalNotWrittenUntilPhotosScraped verifies the fix for the
// TN multi-photo race.  TN polls /api/changes, which reports a message as "Edited" based
// on the existence of a messages_edits row.  TN then fetches the full message to read its
// attachments.  If the messages_edits row (the change signal) is written BEFORE the TN
// photos have been scraped into messages_attachments, TN can fetch in the gap and get a
// partial photo set — the reported "only 1 photo back, all of them on a forced re-fetch" bug.
//
// The fix scrapes TN photos SYNCHRONOUSLY and BEFORE applyPatchMessageCore (which writes
// messages_edits), matching V1 (http/api/message.php scrapes + saves attachments before
// calling Message::edit()).  So the change signal only becomes visible once every photo is in.
//
// This test deliberately does NOT swap TNPhotoScrapeRunner: it exercises the real production
// runner, so an asynchronous or wrong-order implementation fails it.
func TestPatchMessageByTN_ChangeSignalNotWrittenUntilPhotosScraped(t *testing.T) {
	prefix := uniquePrefix("patchtn_signalorder")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)
	db.Exec("UPDATE users SET tnuserid = ? WHERE id = ?", 77804, ownerID)

	msgID := CreateTestMessage(t, ownerID, groupID, prefix+" Offer", 55.9533, -3.1883)
	tnpostid := fmt.Sprintf("tn-signalorder-%d", msgID)
	db.Exec("UPDATE messages SET tnpostid = ? WHERE id = ?", tnpostid, msgID)

	// Set up a clean slate for the change signal and attachments we assert on.
	db.Exec("DELETE FROM messages_edits WHERE msgid = ?", msgID)
	db.Exec("DELETE FROM messages_attachments WHERE msgid = ?", msgID)

	key := insertTestPartnerKeyMsg(t, prefix, "tn.com")
	defer db.Exec("DELETE FROM partners_keys WHERE partner = ?", prefix+"_partner")

	// Fake the TN fetch chain so no real HTTP happens.
	fakeImageURL := "https://img.trashnothing.com/fake/signalorder.jpg"
	origFetcher := message.TNPageFetcher
	message.TNPageFetcher = func(pageURL string) []string { return []string{fakeImageURL} }
	defer func() { message.TNPageFetcher = origFetcher }()

	origImageFetcher := message.TNImageFetcher
	message.TNImageFetcher = func(imageURL string) ([]byte, string, error) {
		return []byte("fake-image-data"), "image/jpeg", nil
	}
	defer func() { message.TNImageFetcher = origImageFetcher }()

	// The uploader runs at the moment a photo is about to be stored.  Capture how many
	// messages_edits rows (the /api/changes signal) exist AT THAT MOMENT.  With the fix
	// this must be 0: the signal is only written after every photo is in.
	fakeExternalUID := fmt.Sprintf("freegletusd-tn-signalorder-%d", msgID)
	editsAtUploadTime := int64(-1)
	uploaded := make(chan struct{}, 1)
	origUploader := aiimage.ImageUploader
	aiimage.ImageUploader = func(data []byte, mime string) (string, error) {
		db.Raw("SELECT COUNT(*) FROM messages_edits WHERE msgid = ?", msgID).Scan(&editsAtUploadTime)
		select {
		case uploaded <- struct{}{}:
		default:
		}
		return fakeExternalUID, nil
	}
	defer func() { aiimage.ImageUploader = origUploader }()

	textbody := "Sofa for collection.\n\nCheck out the pictures at:\nhttps://trashnothing.com/pics/sigorder1\n"
	bodyBytes, _ := json.Marshal(map[string]interface{}{"textbody": textbody})
	reqURL := fmt.Sprintf("/api/message/tn/%s?partner=%s&tnuserid=77804&email=%s@tn.com", tnpostid, key, prefix+"_owner")
	req := httptest.NewRequest("PATCH", reqURL, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// Wait for the upload to have happened (covers a still-asynchronous implementation).
	// The channel receive synchronises with the uploader goroutine, so the subsequent read
	// of editsAtUploadTime is race-free.
	select {
	case <-uploaded:
	case <-time.After(10 * time.Second):
		t.Fatal("TN photo was never uploaded/scraped")
	}

	// Core assertion: the change signal must NOT have existed while the photo was being stored.
	assert.Equal(t, int64(0), editsAtUploadTime,
		"messages_edits (the /api/changes signal) must not be written until all TN photos are scraped — otherwise TN can fetch a partial photo set")

	// After the handler completes, both the photo and the change signal must exist.
	var tnCount int64
	db.Raw("SELECT COUNT(*) FROM messages_attachments WHERE msgid = ? AND externaluid = ?", msgID, fakeExternalUID).Scan(&tnCount)
	assert.Equal(t, int64(1), tnCount, "scraped TN photo should be stored as attachment")

	var editsCount int64
	db.Raw("SELECT COUNT(*) FROM messages_edits WHERE msgid = ?", msgID).Scan(&editsCount)
	assert.True(t, editsCount >= 1, "an edit (change signal) should be recorded after the photos are in")

	// Cleanup.
	db.Exec("DELETE FROM messages_edits WHERE msgid = ?", msgID)
	db.Exec("DELETE FROM messages_attachments WHERE msgid = ?", msgID)
	db.Exec("DELETE FROM messages_ai_declined WHERE msgid = ?", msgID)
}

// TestPatchMessageByTnPostid_NonAIAttachmentRemovedOnTextEdit verifies that when a
// TN user edits a post by sending a textbody (even with no pic links), ALL existing
// attachments — including non-AI ones — are deleted.  TN's textbody is the authoritative
// photo set: if TN sends no pic links, the correct state is zero attachments.
//
// This test was formerly named TestPatchMessageByTnPostid_NonAIAttachmentPreservedOnTextOnlyEdit
// and asserted the opposite (preservation).  That was the bug: fix #2 corrects it.
func TestPatchMessageByTnPostid_NonAIAttachmentRemovedOnTextEdit(t *testing.T) {
	prefix := uniquePrefix("patchtn_noai")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)
	db.Exec("UPDATE users SET tnuserid = ? WHERE id = ?", 77803, ownerID)

	msgID := CreateTestMessage(t, ownerID, groupID, prefix+" Offer", 55.9533, -3.1883)
	tnpostid := fmt.Sprintf("tn-noai-%d", msgID)
	db.Exec("UPDATE messages SET tnpostid = ? WHERE id = ?", tnpostid, msgID)

	// Insert a regular (non-AI) attachment — the one that must be removed.
	realAttachID := CreateTestAttachment(t, msgID)

	key := insertTestPartnerKeyMsg(t, prefix, "tn.com")
	defer db.Exec("DELETE FROM partners_keys WHERE partner = ?", prefix+"_partner")

	// PATCH with textbody containing no TN pic links.
	body := map[string]interface{}{
		"textbody": "Updated description with no photos.",
	}
	bodyBytes, _ := json.Marshal(body)
	reqURL := fmt.Sprintf("/api/message/tn/%s?partner=%s&tnuserid=77803&email=%s@tn.com", tnpostid, key, prefix+"_owner")
	req := httptest.NewRequest("PATCH", reqURL, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// BUG #2 FIX: the non-AI attachment must be gone — textbody with no pic links
	// means TN is asserting "no photos", so we clear all existing attachments.
	var attachCount int64
	db.Raw("SELECT COUNT(*) FROM messages_attachments WHERE id = ?", realAttachID).Scan(&attachCount)
	assert.Equal(t, int64(0), attachCount, "non-AI attachment must be deleted when TN sends textbody with no pic links (fix #2)")

	// Cleanup.
	db.Exec("DELETE FROM messages_attachments WHERE msgid = ?", msgID)
}

// --- BUG FIX REGRESSION TESTS (must FAIL on master, PASS with fix) ---

// TestPatchMessageByTN_ExplicitSubjectWinsOverMsgtype verifies that when a caller sends
// both an explicit subject AND a msgtype, the explicit subject is persisted and NOT
// overwritten by the "reconstruct from type+item+location" block.
// Bug #1: passing msgtype set req.Type, which triggered reconstruction that clobbered
// the caller's subject.
func TestPatchMessageByTN_ExplicitSubjectWinsOverMsgtype(t *testing.T) {
	prefix := uniquePrefix("patchtn_subjfix")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)
	db.Exec("UPDATE users SET tnuserid = ? WHERE id = ?", 77901, ownerID)

	// Create a message that already has an item and location so reconstruction is possible.
	msgID := CreateTestMessage(t, ownerID, groupID, "OFFER: old item (old location)", 55.9533, -3.1883)
	tnpostid := fmt.Sprintf("tn-subjfix-%d", msgID)
	db.Exec("UPDATE messages SET tnpostid = ?, type = 'Offer' WHERE id = ?", tnpostid, msgID)

	// Wire up an item and a location so that subject reconstruction would produce a
	// different string if it fires.
	db.Exec("INSERT INTO items (name) VALUES (?) ON DUPLICATE KEY UPDATE name=name", prefix+"_widget")
	var itemID uint64
	db.Raw("SELECT id FROM items WHERE name = ?", prefix+"_widget").Scan(&itemID)
	if itemID > 0 {
		db.Exec("DELETE FROM messages_items WHERE msgid = ?", msgID)
		db.Exec("INSERT INTO messages_items (msgid, itemid) VALUES (?, ?)", msgID, itemID)
	}

	key := insertTestPartnerKeyMsg(t, prefix, "tn.com")
	defer db.Exec("DELETE FROM partners_keys WHERE partner = ?", prefix+"_partner")

	// PATCH with explicit subject AND msgtype — the explicit subject must win.
	wantSubject := "WANTED: new title 3 (location 3)"
	body := map[string]interface{}{
		"subject": wantSubject,
		"msgtype": "Wanted",
	}
	bodyBytes, _ := json.Marshal(body)
	reqURL := fmt.Sprintf("/api/message/tn/%s?partner=%s&tnuserid=77901&email=%s@tn.com", tnpostid, key, prefix+"_owner")
	httpReq := httptest.NewRequest("PATCH", reqURL, bytes.NewBuffer(bodyBytes))
	httpReq.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(httpReq, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var gotSubject string
	db.Raw("SELECT subject FROM messages WHERE id = ?", msgID).Scan(&gotSubject)
	assert.Equal(t, wantSubject, gotSubject,
		"explicit subject must not be overwritten by reconstruct-from-type block (bug #1)")
}

// TestPatchMessageByTN_EmptyTextbodyRemovesAllAttachments verifies that PATCH with
// textbody="" (empty string, i.e. a non-nil *string pointer to "") deletes all
// existing attachments (including non-AI ones) because TN is asserting "no photos".
// Bug #2: only AI attachments were deleted; non-AI TN-scraped photos survived.
func TestPatchMessageByTN_EmptyTextbodyRemovesAllAttachments(t *testing.T) {
	prefix := uniquePrefix("patchtn_emptytb")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)
	db.Exec("UPDATE users SET tnuserid = ? WHERE id = ?", 77902, ownerID)

	msgID := CreateTestMessage(t, ownerID, groupID, prefix+" Offer", 55.9533, -3.1883)
	tnpostid := fmt.Sprintf("tn-emptytb-%d", msgID)
	db.Exec("UPDATE messages SET tnpostid = ? WHERE id = ?", tnpostid, msgID)

	// Insert a regular (non-AI) attachment to simulate a previously-scraped TN photo.
	attach1ID := CreateTestAttachment(t, msgID)
	attach2ID := CreateTestAttachment(t, msgID)

	key := insertTestPartnerKeyMsg(t, prefix, "tn.com")
	defer db.Exec("DELETE FROM partners_keys WHERE partner = ?", prefix+"_partner")

	// PATCH with textbody="" — no pic links, TN is asserting "no photos".
	emptyBody := ""
	body := map[string]interface{}{
		"textbody": emptyBody,
	}
	bodyBytes, _ := json.Marshal(body)
	reqURL := fmt.Sprintf("/api/message/tn/%s?partner=%s&tnuserid=77902&email=%s@tn.com", tnpostid, key, prefix+"_owner")
	httpReq := httptest.NewRequest("PATCH", reqURL, bytes.NewBuffer(bodyBytes))
	httpReq.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(httpReq, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// Both non-AI attachments must be gone (fix #2).
	var count1, count2 int64
	db.Raw("SELECT COUNT(*) FROM messages_attachments WHERE id = ?", attach1ID).Scan(&count1)
	db.Raw("SELECT COUNT(*) FROM messages_attachments WHERE id = ?", attach2ID).Scan(&count2)
	assert.Equal(t, int64(0), count1, "first non-AI attachment must be deleted when textbody='' (fix #2)")
	assert.Equal(t, int64(0), count2, "second non-AI attachment must be deleted when textbody='' (fix #2)")

	// Cleanup.
	db.Exec("DELETE FROM messages_attachments WHERE msgid = ?", msgID)
}

// TestPatchMessageByTN_NewPicLinkReplacesOldAttachments verifies that PATCH with a
// textbody containing new trashnothing.com/pics/ links removes OLD non-AI attachments
// before adding the newly-scraped ones.
// Bug #3: old non-AI photos survived alongside newly-scraped ones.
func TestPatchMessageByTN_NewPicLinkReplacesOldAttachments(t *testing.T) {
	prefix := uniquePrefix("patchtn_replace")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)
	db.Exec("UPDATE users SET tnuserid = ? WHERE id = ?", 77903, ownerID)

	msgID := CreateTestMessage(t, ownerID, groupID, prefix+" Offer", 55.9533, -3.1883)
	tnpostid := fmt.Sprintf("tn-replace-%d", msgID)
	db.Exec("UPDATE messages SET tnpostid = ? WHERE id = ?", tnpostid, msgID)

	// Insert two old non-AI attachments (simulating previously-scraped TN photos).
	oldAttach1 := CreateTestAttachment(t, msgID)
	oldAttach2 := CreateTestAttachment(t, msgID)

	key := insertTestPartnerKeyMsg(t, prefix, "tn.com")
	defer db.Exec("DELETE FROM partners_keys WHERE partner = ?", prefix+"_partner")

	// Inject fake fetchers so we don't do real HTTP.
	origFetcher := message.TNPageFetcher
	message.TNPageFetcher = func(pageURL string) []string {
		return []string{"https://img.trashnothing.com/fake/new-photo.jpg"}
	}
	defer func() { message.TNPageFetcher = origFetcher }()

	origImageFetcher := message.TNImageFetcher
	message.TNImageFetcher = func(imageURL string) ([]byte, string, error) {
		return []byte("fake-image-data"), "image/jpeg", nil
	}
	defer func() { message.TNImageFetcher = origImageFetcher }()

	fakeExternalUID := fmt.Sprintf("freegletusd-tn-replace-%d", msgID)
	origUploader := aiimage.ImageUploader
	aiimage.ImageUploader = func(data []byte, mime string) (string, error) {
		return fakeExternalUID, nil
	}
	defer func() { aiimage.ImageUploader = origUploader }()

	origScrapeRunner := message.TNPhotoScrapeRunner
	message.TNPhotoScrapeRunner = message.ScrapeTNPhotosSync
	defer func() { message.TNPhotoScrapeRunner = origScrapeRunner }()

	// PATCH with textbody containing one new TN pic link.
	textbody := "Nice sofa.\n\nCheck out the pictures at:\nhttps://trashnothing.com/pics/newxyz\n"
	body := map[string]interface{}{
		"textbody": textbody,
	}
	bodyBytes, _ := json.Marshal(body)
	reqURL := fmt.Sprintf("/api/message/tn/%s?partner=%s&tnuserid=77903&email=%s@tn.com", tnpostid, key, prefix+"_owner")
	httpReq := httptest.NewRequest("PATCH", reqURL, bytes.NewBuffer(bodyBytes))
	httpReq.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(httpReq, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// Both OLD non-AI attachments must be gone (fix #3).
	var old1, old2 int64
	db.Raw("SELECT COUNT(*) FROM messages_attachments WHERE id = ?", oldAttach1).Scan(&old1)
	db.Raw("SELECT COUNT(*) FROM messages_attachments WHERE id = ?", oldAttach2).Scan(&old2)
	assert.Equal(t, int64(0), old1, "first old non-AI attachment must be deleted when new pic links are present (fix #3)")
	assert.Equal(t, int64(0), old2, "second old non-AI attachment must be deleted when new pic links are present (fix #3)")

	// The new scraped attachment must be present.
	var newCount int64
	db.Raw("SELECT COUNT(*) FROM messages_attachments WHERE msgid = ? AND externaluid = ?", msgID, fakeExternalUID).Scan(&newCount)
	assert.Equal(t, int64(1), newCount, "newly-scraped TN photo must be stored as attachment (fix #3)")

	// Cleanup.
	db.Exec("DELETE FROM messages_ai_declined WHERE msgid = ?", msgID)
	db.Exec("DELETE FROM messages_attachments WHERE msgid = ?", msgID)
}

// TestListMessagesMT_SpamInPendingList verifies that Spam-collection messages
// are returned by the /modtools/messages?collection=Pending endpoint.
//
// Root cause (Discourse #9654): the badge work-count includes spam messages
// but the ModTools Pending review list filtered only mg.collection = 'Pending',
// so the spam message was counted in the badge but had no visible home in the
// UI — a spurious "+1 over visible".  V1 parity: V1 included Spam messages in
// the review queue alongside Pending.
func TestListMessagesMT_SpamInPendingList(t *testing.T) {
	prefix := uniquePrefix("lstmt_spam")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, posterID, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	// Create a message in the Spam collection (as the spam handler would do).
	msgID := CreateTestMessage(t, posterID, groupID, prefix+" spam item", 52.0, -1.0)
	db.Exec("UPDATE messages_groups SET collection = 'Spam' WHERE msgid = ? AND groupid = ?", msgID, groupID)

	// The Pending review endpoint should return the Spam-collection message.
	resp, err := getApp().Test(httptest.NewRequest("GET",
		fmt.Sprintf("/api/modtools/messages?groupid=%d&collection=Pending&jwt=%s", groupID, modToken), nil))
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var body map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&body)
	msgs, _ := body["messages"].([]interface{})

	found := false
	for _, id := range msgs {
		if id == float64(msgID) {
			found = true
		}
	}
	assert.True(t, found, "Spam-collection message should appear in modtools Pending review list (Discourse #9654)")

	// Cleanup.
	db.Exec("DELETE FROM messages_groups WHERE msgid = ?", msgID)
	db.Exec("DELETE FROM messages WHERE id = ?", msgID)
}

// TestListMessagesMT_OldSpamExcludedFromPendingList verifies that Spam-collection
// messages older than 30 days are NOT returned by the Pending review endpoint.
// Spam shown in the Pending queue should age out rather than accumulate forever;
// Pending-collection messages are never aged out this way.
func TestListMessagesMT_OldSpamExcludedFromPendingList(t *testing.T) {
	prefix := uniquePrefix("lstmt_oldspam")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, posterID, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	// Recent spam (within 30 days) — should appear in the queue.
	recentID := CreateTestMessage(t, posterID, groupID, prefix+" recent spam", 52.0, -1.0)
	db.Exec("UPDATE messages_groups SET collection = 'Spam', arrival = NOW() - INTERVAL 5 DAY WHERE msgid = ? AND groupid = ?", recentID, groupID)

	// Old spam (older than 30 days) — should be excluded.
	oldID := CreateTestMessage(t, posterID, groupID, prefix+" old spam", 52.0, -1.0)
	db.Exec("UPDATE messages_groups SET collection = 'Spam', arrival = NOW() - INTERVAL 40 DAY WHERE msgid = ? AND groupid = ?", oldID, groupID)

	resp, err := getApp().Test(httptest.NewRequest("GET",
		fmt.Sprintf("/api/modtools/messages?groupid=%d&collection=Pending&jwt=%s", groupID, modToken), nil))
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var body map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&body)
	msgs, _ := body["messages"].([]interface{})

	foundRecent, foundOld := false, false
	for _, id := range msgs {
		if id == float64(recentID) {
			foundRecent = true
		}
		if id == float64(oldID) {
			foundOld = true
		}
	}
	assert.True(t, foundRecent, "Recent (<30d) Spam-collection message should appear in the Pending review list")
	assert.False(t, foundOld, "Old (>30d) Spam-collection message should be excluded from the Pending review list")

	// Cleanup.
	db.Exec("DELETE FROM messages_groups WHERE msgid IN (?, ?)", recentID, oldID)
	db.Exec("DELETE FROM messages WHERE id IN (?, ?)", recentID, oldID)
}

func TestPostMessagePromisePartner(t *testing.T) {
	// Partner Promise should work with only a partner key (no email/tnuserid),
	// acting as the message's fromuser when fromaddr is in the partner domain.
	prefix := uniquePrefix("msgp_prm_ptnr")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)
	otherID := CreateTestUser(t, prefix+"_other", utils.SYSTEMROLE_USER)
	msgID := CreateTestMessage(t, ownerID, groupID, prefix+" offer item", 52.5, -1.8)
	CreateTestChatRoom(t, ownerID, &otherID, nil, "User2User")
	db.Exec("UPDATE messages SET fromaddr = ? WHERE id = ?", prefix+"_owner@test.com", msgID)

	key := insertTestPartnerKeyMsg(t, prefix, "test.com")
	defer db.Exec("DELETE FROM partners_keys WHERE partner = ?", prefix+"_partner")

	body := map[string]interface{}{
		"id":     msgID,
		"action": "Promise",
		"userid": otherID,
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message?partner=%s", key)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode, "Partner Promise should succeed without email/tnuserid")

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	assert.Equal(t, float64(0), result["ret"])

	var count int64
	db.Raw("SELECT COUNT(*) FROM messages_promises WHERE msgid = ? AND userid = ?", msgID, otherID).Scan(&count)
	assert.Equal(t, int64(1), count)
}

func TestPostMessageRenegePartner(t *testing.T) {
	// Partner Renege should work with only a partner key (no email/tnuserid).
	prefix := uniquePrefix("msgp_rng_ptnr")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)
	otherID := CreateTestUser(t, prefix+"_other", utils.SYSTEMROLE_USER)
	msgID := CreateTestMessage(t, ownerID, groupID, prefix+" offer item", 52.5, -1.8)
	db.Exec("UPDATE messages SET fromaddr = ? WHERE id = ?", prefix+"_owner@test.com", msgID)
	db.Exec("REPLACE INTO messages_promises (msgid, userid) VALUES (?, ?)", msgID, otherID)

	key := insertTestPartnerKeyMsg(t, prefix, "test.com")
	defer db.Exec("DELETE FROM partners_keys WHERE partner = ?", prefix+"_partner")

	body := map[string]interface{}{
		"id":     msgID,
		"action": "Renege",
		"userid": otherID,
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message?partner=%s", key)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode, "Partner Renege should succeed without email/tnuserid")

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	assert.Equal(t, float64(0), result["ret"])

	var count int64
	db.Raw("SELECT COUNT(*) FROM messages_promises WHERE msgid = ? AND userid = ?", msgID, otherID).Scan(&count)
	assert.Equal(t, int64(0), count, "Promise should be deleted after Renege")
}

func TestPostMessagePromiseRenegePromisePartner(t *testing.T) {
	// Reproduces the TN bug: Promise -> Renege -> Promise should all succeed.
	// The 2nd Promise was previously failing with 403 when using only a partner key.
	prefix := uniquePrefix("msgp_prp_ptnr")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)
	otherID := CreateTestUser(t, prefix+"_other", utils.SYSTEMROLE_USER)
	msgID := CreateTestMessage(t, ownerID, groupID, prefix+" offer item", 52.5, -1.8)
	CreateTestChatRoom(t, ownerID, &otherID, nil, "User2User")
	db.Exec("UPDATE messages SET fromaddr = ? WHERE id = ?", prefix+"_owner@test.com", msgID)

	key := insertTestPartnerKeyMsg(t, prefix, "test.com")
	defer db.Exec("DELETE FROM partners_keys WHERE partner = ?", prefix+"_partner")

	postAction := func(action string) int {
		body := map[string]interface{}{
			"id":     msgID,
			"action": action,
			"userid": otherID,
		}
		bodyBytes, _ := json.Marshal(body)
		postURL := fmt.Sprintf("/api/message?partner=%s", key)
		postReq := httptest.NewRequest("POST", postURL, bytes.NewBuffer(bodyBytes))
		postReq.Header.Set("Content-Type", "application/json")
		postResp, postErr := getApp().Test(postReq, -1)
		assert.NoError(t, postErr)
		return postResp.StatusCode
	}

	assert.Equal(t, 200, postAction("Promise"), "1st Promise should succeed")
	assert.Equal(t, 200, postAction("Renege"), "Renege should succeed")
	assert.Equal(t, 200, postAction("Promise"), "2nd Promise after Renege should succeed")

	var count int64
	db.Raw("SELECT COUNT(*) FROM messages_promises WHERE msgid = ? AND userid = ?", msgID, otherID).Scan(&count)
	assert.Equal(t, int64(1), count, "Promise should be recorded after 2nd Promise")
}

func TestPostMessagePromisePartnerWrongDomain(t *testing.T) {
	// Partner Promise should fail if message fromaddr is not in the partner domain.
	prefix := uniquePrefix("msgp_prm_wdom")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)
	otherID := CreateTestUser(t, prefix+"_other", utils.SYSTEMROLE_USER)
	msgID := CreateTestMessage(t, ownerID, groupID, prefix+" offer item", 52.5, -1.8)
	db.Exec("UPDATE messages SET fromaddr = ? WHERE id = ?", prefix+"_owner@other-domain.com", msgID)

	key := insertTestPartnerKeyMsg(t, prefix, "test.com")
	defer db.Exec("DELETE FROM partners_keys WHERE partner = ?", prefix+"_partner")

	body := map[string]interface{}{
		"id":     msgID,
		"action": "Promise",
		"userid": otherID,
	}
	bodyBytes, _ := json.Marshal(body)
	url := fmt.Sprintf("/api/message?partner=%s", key)
	req := httptest.NewRequest("POST", url, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 403, resp.StatusCode, "Partner Promise should fail if fromaddr not in partner domain")
}

// A moderator holding a message is only advisory in the UI, which hides the
// Approve/Reject buttons - but the UI can be arbitrarily stale (Discourse #9946:
// a mod rejected a post 27 minutes after another mod held it, off a list his
// browser had fetched 90 minutes earlier). Enforce the hold server-side so it
// means something regardless of what any client believes.
func heldByOtherSetup(t *testing.T, prefix string) (uint64, uint64, uint64, string, string) {
	db := database.DBConn
	group := CreateTestGroup(t, prefix+"_g")
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	modA := CreateTestUser(t, prefix+"_moda", utils.SYSTEMROLE_USER)
	modB := CreateTestUser(t, prefix+"_modb", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, posterID, group, utils.ROLE_MEMBER)
	CreateTestMembership(t, modA, group, utils.ROLE_MODERATOR)
	CreateTestMembership(t, modB, group, utils.ROLE_MODERATOR)
	_, tokenA := CreateTestSession(t, modA)
	_, tokenB := CreateTestSession(t, modB)

	msgID := createPendingMessage(t, posterID, group, prefix)

	// Mod A holds it.
	db.Exec("UPDATE messages_groups SET heldby = ? WHERE msgid = ? AND groupid = ?", modA, msgID, group)

	return group, msgID, modA, tokenA, tokenB
}

func postMessageAction(t *testing.T, token string, body map[string]interface{}) int {
	bodyBytes, _ := json.Marshal(body)
	req := httptest.NewRequest("POST", fmt.Sprintf("/api/message?jwt=%s", token), bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	return resp.StatusCode
}

func TestModerationBlockedWhenHeldByAnotherMod(t *testing.T) {
	db := database.DBConn

	// Every moderation action that changes moderation state must be refused.
	for _, action := range []string{
		"Approve", "Reject", "Delete", "Spam", "Hold",
		"ApproveEdits", "RevertEdits", "BackToPending",
	} {
		t.Run(action, func(t *testing.T) {
			group, msgID, _, _, tokenB := heldByOtherSetup(t, uniquePrefix("heldother"))

			status := postMessageAction(t, tokenB, map[string]interface{}{
				"id":      msgID,
				"action":  action,
				"groupid": group,
			})
			assert.Equal(t, 409, status, action+" by another mod must be refused while held")

			// The hold and the collection must both be untouched.
			var heldby *uint64
			db.Raw("SELECT heldby FROM messages_groups WHERE msgid = ? AND groupid = ?", msgID, group).Scan(&heldby)
			assert.NotNil(t, heldby, action+" must not clear another mod's hold")

			var collection string
			db.Raw("SELECT collection FROM messages_groups WHERE msgid = ? AND groupid = ?", msgID, group).Scan(&collection)
			assert.Equal(t, utils.COLLECTION_PENDING, collection, action+" must leave the message pending")

			// Reject and Delete without a subject take a soft-delete branch that
			// leaves the collection alone, so check deleted too or those two would
			// pass whether or not the block worked.
			var deleted int
			db.Raw("SELECT deleted FROM messages_groups WHERE msgid = ? AND groupid = ?", msgID, group).Scan(&deleted)
			assert.Equal(t, 0, deleted, action+" must not soft-delete the message")
		})
	}
}

func TestReleaseAllowedWhenHeldByAnotherMod(t *testing.T) {
	db := database.DBConn
	group, msgID, _, _, tokenB := heldByOtherSetup(t, uniquePrefix("heldrel"))

	// Release is the designed escape hatch - it must stay available, otherwise a
	// post is stranded when the holding mod goes away.
	status := postMessageAction(t, tokenB, map[string]interface{}{
		"id":      msgID,
		"action":  "Release",
		"groupid": group,
	})
	assert.Equal(t, 200, status, "Release must remain allowed against another mod's hold")

	var heldby *uint64
	db.Raw("SELECT heldby FROM messages_groups WHERE msgid = ? AND groupid = ?", msgID, group).Scan(&heldby)
	assert.Nil(t, heldby, "Release must clear the hold")
}

func TestModerationAllowedWhenHeldBySelf(t *testing.T) {
	db := database.DBConn
	group, msgID, _, tokenA, _ := heldByOtherSetup(t, uniquePrefix("heldself"))

	// Holding then acting yourself is the normal flow and must not be blocked. Send
	// a subject so this takes the reject-with-explanation branch (the no-subject
	// branch is a soft delete, which leaves the collection alone).
	status := postMessageAction(t, tokenA, map[string]interface{}{
		"id":      msgID,
		"action":  "Reject",
		"groupid": group,
		"subject": "MODERATOR MESSAGE -: test",
		"body":    "Please repost with more detail.",
	})
	assert.Equal(t, 200, status, "the holding mod must still be able to act")

	var collection string
	db.Raw("SELECT collection FROM messages_groups WHERE msgid = ? AND groupid = ?", msgID, group).Scan(&collection)
	assert.Equal(t, utils.COLLECTION_REJECTED, collection)
}

// A Hold that lands on a copy already Approved (auto-approval or another mod got
// there first, or an admin/support hold fans out over every group on the post) must
// not leave the live post showing "Held by" someone, and must not hold a copy on a
// group where the holder is not a moderator (Discourse 10102/14).
func TestPostMessageHoldIgnoresApprovedCopy(t *testing.T) {
	prefix := uniquePrefix("hold_appr")
	db := database.DBConn

	groupA := CreateTestGroup(t, prefix+"_a")
	groupB := CreateTestGroup(t, prefix+"_b")
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	supportID := CreateTestUser(t, prefix+"_support", utils.SYSTEMROLE_SUPPORT)
	CreateTestMembership(t, posterID, groupA, utils.ROLE_MEMBER)
	CreateTestMembership(t, posterID, groupB, utils.ROLE_MEMBER)
	_, supportToken := CreateTestSession(t, supportID)

	// Pending on A, already Approved on B.
	msgID := createPendingMessage(t, posterID, groupA, prefix)
	db.Exec("INSERT INTO messages_groups (msgid, groupid, arrival, collection, autoreposts) VALUES (?, ?, NOW(), 'Approved', 0)", msgID, groupB)

	bodyBytes, _ := json.Marshal(map[string]interface{}{"id": msgID, "action": "Hold"})
	req := httptest.NewRequest("POST", fmt.Sprintf("/api/message?jwt=%s", supportToken), bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var heldA, heldB *uint64
	db.Raw("SELECT heldby FROM messages_groups WHERE msgid = ? AND groupid = ?", msgID, groupA).Scan(&heldA)
	db.Raw("SELECT heldby FROM messages_groups WHERE msgid = ? AND groupid = ?", msgID, groupB).Scan(&heldB)
	assert.NotNil(t, heldA, "the pending copy is held")
	assert.Nil(t, heldB, "the approved copy must not be held")
}

// Discourse 10102/14: a Support user who moderates some of the communities a post rippled
// into pressed Hold to stop it there. With no community in the request, Support access made
// the hold land on every copy of the post, so another community saw it "Held by" someone who
// does not moderate it. A Hold with no community holds only the copies on communities the
// holder moderates; Support's every-copy reach is a fallback for when they moderate none.
func TestPostMessageHoldWithoutGroupStaysOnHoldersOwnGroups(t *testing.T) {
	prefix := uniquePrefix("hold_own")
	db := database.DBConn

	groupA := CreateTestGroup(t, prefix+"_a")
	groupB := CreateTestGroup(t, prefix+"_b")
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	supportID := CreateTestUser(t, prefix+"_support", utils.SYSTEMROLE_SUPPORT)
	CreateTestMembership(t, posterID, groupA, utils.ROLE_MEMBER)
	CreateTestMembership(t, posterID, groupB, utils.ROLE_MEMBER)
	CreateTestMembership(t, supportID, groupA, utils.ROLE_MODERATOR)
	_, supportToken := CreateTestSession(t, supportID)

	// Pending on both; the holder moderates A only.
	msgID := createPendingMessage(t, posterID, groupA, prefix)
	db.Exec("INSERT INTO messages_groups (msgid, groupid, arrival, collection, autoreposts) VALUES (?, ?, NOW(), 'Pending', 0)", msgID, groupB)

	bodyBytes, _ := json.Marshal(map[string]interface{}{"id": msgID, "action": "Hold"})
	req := httptest.NewRequest("POST", fmt.Sprintf("/api/message?jwt=%s", supportToken), bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var heldA, heldB *uint64
	db.Raw("SELECT heldby FROM messages_groups WHERE msgid = ? AND groupid = ?", msgID, groupA).Scan(&heldA)
	db.Raw("SELECT heldby FROM messages_groups WHERE msgid = ? AND groupid = ?", msgID, groupB).Scan(&heldB)
	assert.NotNil(t, heldA, "the copy on the holder's own community is held")
	assert.Nil(t, heldB, "the copy on a community the holder does not moderate is not held")
}

// PATCH /message/tn/:tnpostid accepts an ordinary logged-in session as well as a partner key,
// and only the owner, a moderator or the owning partner may change a post's photos. A member who
// does not own the post is refused, and the refusal must leave the post's photos alone.
func TestPatchMessageByTnPostidRefusedForNonOwnerKeepsPhotos(t *testing.T) {
	prefix := uniquePrefix("patchtn_nonowner")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	otherID := CreateTestUser(t, prefix+"_other", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, otherID, groupID, utils.ROLE_MEMBER)
	_, otherToken := CreateTestSession(t, otherID)

	msgID := CreateTestMessage(t, ownerID, groupID, prefix+" Offer", 55.0, -3.0)
	tnpostid := fmt.Sprintf("tn-nonowner-%s", prefix)
	db.Exec("UPDATE messages SET tnpostid = ? WHERE id = ?", tnpostid, msgID)

	plainUID := "freegletusd-plain-" + prefix
	aiUID := "freegletusd-ai-" + prefix
	db.Exec("INSERT INTO messages_attachments (msgid, externaluid, externalmods, `primary`) VALUES (?, ?, '{}', 1)", msgID, plainUID)
	db.Exec("INSERT INTO messages_attachments (msgid, externaluid, externalmods, `primary`) VALUES (?, ?, '{\"ai\":true}', 0)", msgID, aiUID)

	t.Cleanup(func() {
		db.Exec("DELETE FROM messages_attachments WHERE msgid = ?", msgID)
		db.Exec("DELETE FROM messages_ai_declined WHERE msgid = ?", msgID)
	})

	bodyBytes, _ := json.Marshal(map[string]interface{}{"textbody": "Changed by someone else"})
	reqURL := fmt.Sprintf("/api/message/tn/%s?jwt=%s", tnpostid, otherToken)
	req := httptest.NewRequest("PATCH", reqURL, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 403, resp.StatusCode)

	var attachments int64
	db.Raw("SELECT COUNT(*) FROM messages_attachments WHERE msgid = ?", msgID).Scan(&attachments)
	assert.Equal(t, int64(2), attachments, "a refused edit must not delete the post's photos")

	var declined int64
	db.Raw("SELECT COUNT(*) FROM messages_ai_declined WHERE msgid = ?", msgID).Scan(&declined)
	assert.Equal(t, int64(0), declined, "a refused edit must not record an AI image as declined")

	var textbody string
	db.Raw("SELECT COALESCE(textbody, '') FROM messages WHERE id = ?", msgID).Scan(&textbody)
	assert.NotEqual(t, "Changed by someone else", textbody)
}

// A TN post crossposted to several communities is several messages with one tnpostid. A member who
// owns only some of them is refused before any copy is touched, so the copies they do own keep
// their photos.
func TestPatchMessageByTnPostidRefusalOnLaterCopyChangesNoCopy(t *testing.T) {
	prefix := uniquePrefix("patchtn_cross")
	db := database.DBConn

	groupA := CreateTestGroup(t, prefix+"_a")
	groupB := CreateTestGroup(t, prefix+"_b")
	callerID := CreateTestUser(t, prefix+"_caller", utils.SYSTEMROLE_USER)
	otherID := CreateTestUser(t, prefix+"_other", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, callerID, groupA, utils.ROLE_MEMBER)
	CreateTestMembership(t, otherID, groupB, utils.ROLE_MEMBER)
	_, callerToken := CreateTestSession(t, callerID)

	// The caller's copy is created first, so it has the lower id and is reached first.
	ownedMsg := CreateTestMessage(t, callerID, groupA, prefix+" Offer A", 55.0, -3.0)
	otherMsg := CreateTestMessage(t, otherID, groupB, prefix+" Offer B", 55.0, -3.0)
	tnpostid := fmt.Sprintf("tn-cross-%s", prefix)
	db.Exec("UPDATE messages SET tnpostid = ? WHERE id IN (?, ?)", tnpostid, ownedMsg, otherMsg)

	ownedPhoto := CreateTestAttachment(t, ownedMsg)
	otherPhoto := CreateTestAttachment(t, otherMsg)
	t.Cleanup(func() {
		db.Exec("DELETE FROM messages_attachments WHERE id IN (?, ?)", ownedPhoto, otherPhoto)
	})

	bodyBytes, _ := json.Marshal(map[string]interface{}{"textbody": "Changed by someone who owns one copy"})
	reqURL := fmt.Sprintf("/api/message/tn/%s?jwt=%s", tnpostid, callerToken)
	req := httptest.NewRequest("PATCH", reqURL, bytes.NewBuffer(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 403, resp.StatusCode)

	var photos int64
	db.Raw("SELECT COUNT(*) FROM messages_attachments WHERE id IN (?, ?)", ownedPhoto, otherPhoto).Scan(&photos)
	assert.Equal(t, int64(2), photos, "a refused edit must not delete the photos of the copies the caller owns")

	var textbody string
	db.Raw("SELECT COALESCE(textbody, '') FROM messages WHERE id = ?", ownedMsg).Scan(&textbody)
	assert.NotEqual(t, "Changed by someone who owns one copy", textbody, "the caller's own copy is not edited either")
}
