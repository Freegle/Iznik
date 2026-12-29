package test

import (
	"fmt"
	"net/http/httptest"
	"testing"

	"github.com/freegle/iznik-server-go/database"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// feedRowsRead is how many rows MySQL reads for the ChitChat feed, from its own record of the feed's query. The
// API answers on a connection that the test does not hold, so the session's counters are no use here.
func feedRowsRead(t *testing.T, token string, distance string) (rows uint64) {
	db := database.DBConn
	const mine = "FROM performance_schema.events_statements_summary_by_digest WHERE SCHEMA_NAME = DATABASE() " +
		"AND DIGEST_TEXT LIKE '( SELECT `newsfeed` . `id` %'"
	var before, after uint64
	require.NoError(t, db.Raw("SELECT COALESCE(SUM(SUM_ROWS_EXAMINED), 0) "+mine).Scan(&before).Error)
	resp, err := getApp().Test(httptest.NewRequest("GET", "/api/newsfeed?distance="+distance+"&jwt="+token, nil), 30000)
	require.NoError(t, err)
	require.Equal(t, 200, resp.StatusCode)
	require.NoError(t, db.Raw("SELECT COALESCE(SUM(SUM_ROWS_EXAMINED), 0) "+mine).Scan(&after).Error)
	require.Greater(t, after, before, "the feed's query was not found")
	return after - before
}

func TestFeedDoesNotReadPostsItCannotShow(t *testing.T) {
	prefix := uniquePrefix("feedcost")
	userID, token := CreateFullTestUser(t, prefix)
	// More than the feed holds, so that nothing older can be in it.
	for i := 0; i < 110; i++ {
		CreateTestNewsfeedWithType(t, userID, 55.9533, -3.1883, fmt.Sprintf("New %s %d", prefix, i), "Message", 1)
	}
	near, everywhere := feedRowsRead(t, token, "nearby"), feedRowsRead(t, token, "anywhere")

	// Far from the member, and older.
	for i := 0; i < 300; i++ {
		CreateTestNewsfeedWithType(t, userID, 51.5074, -0.1278, fmt.Sprintf("Old %s %d", prefix, i), "Message", 300*24)
	}

	assert.Less(t, feedRowsRead(t, token, "nearby"), near+100)
	assert.Less(t, feedRowsRead(t, token, "anywhere"), everywhere+100)
}

func TestFeedEverywherePutsAPinnedPostFirst(t *testing.T) {
	prefix := uniquePrefix("feedpinned")
	userID, token := CreateFullTestUser(t, prefix)
	pinned := CreateTestNewsfeedWithType(t, userID, 55.9533, -3.1883, "Pinned "+prefix, "Message", 30)
	pinNewsfeed(t, pinned)
	// More newer posts than the feed holds: it is still there, and only because it is pinned.
	unpinned := CreateTestNewsfeedWithType(t, userID, 55.9533, -3.1883, "Not pinned "+prefix, "Message", 30)
	for i := 0; i < 101; i++ {
		CreateTestNewsfeedWithType(t, userID, 55.9533, -3.1883, fmt.Sprintf("Newer %s %d", prefix, i), "Message", 0)
	}

	ids := feedIDs(t, token, "anywhere")

	assert.True(t, ids[pinned])
	assert.False(t, ids[unpinned])
	assert.Len(t, ids, 100)
}
