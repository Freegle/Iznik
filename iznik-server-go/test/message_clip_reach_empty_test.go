package test

import (
	"testing"

	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/message"
	"github.com/freegle/iznik-server-go/rippling"
	"github.com/freegle/iznik-server-go/spatial"
	"github.com/freegle/iznik-server-go/utils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// clipEmptyFixture is a post whose reach lies wholly inside the area of a community that rejects
// it. The reach is seeded as a grid, so the clip has something to subtract.
func clipEmptyFixture(t *testing.T, name string) (mid, rejecting, home uint64) {
	db := database.DBConn

	prefix := uniquePrefix(name)
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	home = CreateTestGroup(t, prefix+"a")
	rejecting = CreateTestGroup(t, prefix+"b")
	mid = CreateTestMessage(t, userID, home, "OFFER: clip empty test item", 51.5, -0.1)
	db.Exec("INSERT INTO messages_groups (msgid, groupid, arrival, collection, autoreposts, rippled_in) "+
		"VALUES (?, ?, NOW() + INTERVAL 1 HOUR, 'Approved', 0, 1)", mid, rejecting)

	// The rejecting community's area is much bigger than the reach, which lies wholly inside it.
	db.Exec("UPDATE `groups` SET polyindex = ST_GeomFromText("+
		"'POLYGON((0.0 51.4,0.3 51.4,0.3 51.6,0.0 51.6,0.0 51.4))', 3857) WHERE id = ?", rejecting)
	const reachWKT = "POLYGON((0.1 51.45,0.15 51.45,0.15 51.55,0.1 51.55,0.1 51.45))"
	seeded, err := spatial.RasterizeWKT(reachWKT)
	require.NoError(t, err, "the rasteriser must answer - check spatial-knn is up")
	db.Exec("INSERT INTO rippling_reach (msgid, lat, lng, polygon_cells, outer_bound, status) VALUES (?, 51.5, 0.12, ?, "+
		"ST_Envelope(ST_GeomFromText(?, 3857)), 'expanding')", mid, seeded, reachWKT)
	return
}

func reachRowCount(mid uint64) int64 {
	var rows int64
	database.DBConn.Raw("SELECT COUNT(*) FROM rippling_reach WHERE msgid = ?", mid).Scan(&rows)
	return rows
}

func rejectedRecorded(mid, gid uint64) int {
	var recorded int
	database.DBConn.Raw("SELECT COALESCE(JSON_CONTAINS(rejected_groups, CAST(? AS JSON)), 0) FROM rippling_reach WHERE msgid = ?", gid, mid).Scan(&recorded)
	return recorded
}

// A rejecting community must stay recorded against a post that is still live. When the whole
// reach lies inside that community's area the clip leaves nothing, but the reach row, and the
// rejected_groups on it, stay so the expander does not start a second reach for the live post.
// The grid on that row is empty: the post no longer reaches anybody there.
func TestClipReachForRejectedGroupKeepsRowWhenReachIsEmptied(t *testing.T) {
	db := database.DBConn
	mid, rejecting, _ := clipEmptyFixture(t, "clipempty")

	message.ClipReachForRejectedGroup(db, mid, rejecting)

	require.Equal(t, int64(1), reachRowCount(mid), "the reach row stays while the post is live on its home community")
	assert.Equal(t, 1, rejectedRecorded(mid, rejecting), "and the rejecting community is still recorded on it")

	var cells []byte
	require.NoError(t, db.Raw("SELECT polygon_cells FROM rippling_reach WHERE msgid = ?", mid).Row().Scan(&cells))
	grid, err := rippling.DecodeCellSet(cells)
	require.NoError(t, err)
	assert.Equal(t, 0, grid.SetCellCount(), "the grid is empty after the clip")
	assert.False(t, grid.Contains(0.12, 51.5), "and no longer covers where the reach was")
}

// Once the post is no longer live on any community it was posted to, there is no reach to keep
// and the clip deletes the row.
func TestClipReachForRejectedGroupDeletesRowWhenReachIsEmptiedAndPostIsGone(t *testing.T) {
	db := database.DBConn
	mid, rejecting, _ := clipEmptyFixture(t, "clipempty_gone")
	db.Exec("UPDATE messages_groups SET deleted = 1 WHERE msgid = ? AND rippled_in = 0", mid)

	message.ClipReachForRejectedGroup(db, mid, rejecting)

	assert.Equal(t, int64(0), reachRowCount(mid), "no live copy, so no reach row")
}

// A post waiting in Pending on its home community is still live, so its row and the rejecting
// community stay recorded.
func TestClipReachForRejectedGroupKeepsRowWhenHomeCopyIsPending(t *testing.T) {
	db := database.DBConn
	mid, rejecting, _ := clipEmptyFixture(t, "clipempty_pending")
	db.Exec("UPDATE messages_groups SET collection = 'Pending' WHERE msgid = ? AND rippled_in = 0", mid)

	message.ClipReachForRejectedGroup(db, mid, rejecting)

	require.Equal(t, int64(1), reachRowCount(mid), "a Pending home copy is still a live post")
	assert.Equal(t, 1, rejectedRecorded(mid, rejecting), "and the rejecting community stays recorded")
}

// A home copy in the Rejected collection that is not deleted counts as live, since the poster can edit and resend
// it, so the reach row and the rejecting community stay recorded.
func TestClipReachForRejectedGroupKeepsRowWhenHomeCopyIsInTheRejectedCollection(t *testing.T) {
	db := database.DBConn
	mid, rejecting, _ := clipEmptyFixture(t, "clipempty_rejected")
	db.Exec("UPDATE messages_groups SET collection = 'Rejected' WHERE msgid = ? AND rippled_in = 0", mid)

	message.ClipReachForRejectedGroup(db, mid, rejecting)

	require.Equal(t, int64(1), reachRowCount(mid), "a Rejected home copy that is not deleted is a live post")
	assert.Equal(t, 1, rejectedRecorded(mid, rejecting), "and the rejecting community stays recorded")
}
