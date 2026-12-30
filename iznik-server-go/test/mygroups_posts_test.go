package test

import (
	"fmt"
	"sort"
	"testing"

	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/message"
	"github.com/freegle/iznik-server-go/utils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// postInGroup makes a live post in a group, written and approved so many days ago.
func postInGroup(t *testing.T, poster, group uint64, name string, days int) uint64 {
	db := database.DBConn
	id := CreateTestMessage(t, poster, group, name, 55.9533, -3.1883)
	require.NoError(t, db.Exec("UPDATE messages SET arrival = NOW() - INTERVAL ? DAY WHERE id = ?", days, id).Error)
	require.NoError(t, db.Exec("UPDATE messages_groups SET arrival = NOW() - INTERVAL ? DAY WHERE msgid = ?", days, id).Error)
	require.NoError(t, db.Exec("UPDATE messages_spatial SET successful = 0 WHERE msgid = ?", id).Error)
	return id
}

func copyInGroup(t *testing.T, post, group uint64, days int, collection string, deleted int) {
	require.NoError(t, database.DBConn.Exec("INSERT INTO messages_groups (msgid, groupid, arrival, collection, deleted) "+
		"VALUES (?, ?, NOW() - INTERVAL ? DAY, ?, ?)", post, group, days, collection, deleted).Error)
}

// myPosts is the posts the member is shown, in id order.
func myPosts(t *testing.T, db *gorm.DB, userid uint64) []uint64 {
	from, where, args := message.MyGroupsPosts(db, "ms", userid)
	ids := []uint64{}
	require.NoError(t, db.Table(from).Select("ms.msgid").Where(where, args...).Scan(&ids).Error)
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

// theSplit makes a post on the day the split between old and recent posts is read from, so that the test runs
// with both halves in use, and gives the id it falls on.
func theSplit(t *testing.T, poster, group uint64) uint64 {
	db := database.DBConn
	id := postInGroup(t, poster, group, uniquePrefix("split"), 0)
	require.NoError(t, db.Exec("UPDATE messages SET arrival = NOW() - INTERVAL 1 HOUR - INTERVAL 97 DAY WHERE id = ?", id).Error)
	message.ForgetOldPostCut()
	t.Cleanup(message.ForgetOldPostCut)
	return id
}

func TestMyGroupsPostsFindsEveryLiveCopyAndNothingElse(t *testing.T) {
	prefix := uniquePrefix("mygroupsposts")
	poster := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	viewer := CreateTestUser(t, prefix+"_viewer", utils.SYSTEMROLE_USER)
	mine, alsoMine, other := CreateTestGroup(t, prefix+"_a"), CreateTestGroup(t, prefix+"_b"), CreateTestGroup(t, prefix+"_c")
	CreateTestMembership(t, viewer, mine, utils.ROLE_MEMBER)
	CreateTestMembership(t, viewer, alsoMine, utils.ROLE_MEMBER)

	// Kept alive by a repost next door: the copy in my group is older than anything the first half reads.
	reposted := postInGroup(t, poster, mine, prefix+" reposted", 130)
	copyInGroup(t, reposted, other, 5, "Approved", 0)
	oldElsewhere := postInGroup(t, poster, other, prefix+" old elsewhere", 130)
	split := theSplit(t, poster, other)

	recent := postInGroup(t, poster, mine, prefix+" recent", 3)
	inBoth := postInGroup(t, poster, mine, prefix+" in both", 3)
	copyInGroup(t, inBoth, alsoMine, 2, "Approved", 0)
	rippledIn := postInGroup(t, poster, other, prefix+" rippled in", 3)
	copyInGroup(t, rippledIn, mine, 1, "Approved", 0)

	elsewhere := postInGroup(t, poster, other, prefix+" elsewhere", 3)
	pendingHere := postInGroup(t, poster, other, prefix+" pending here", 3)
	copyInGroup(t, pendingHere, mine, 1, "Pending", 0)
	removedHere := postInGroup(t, poster, other, prefix+" removed here", 3)
	copyInGroup(t, removedHere, mine, 1, "Approved", 1)

	require.Less(t, reposted, split, "the reposted one has to be on the old side of the split")
	require.Greater(t, recent, split)

	assert.Equal(t, []uint64{reposted, recent, inBoth, rippledIn}, myPosts(t, database.DBConn, viewer), "each once")
	for _, id := range []uint64{oldElsewhere, elsewhere, pendingHere, removedHere} {
		assert.NotContains(t, myPosts(t, database.DBConn, viewer), id)
	}

	// The same answer when there is nothing to split on, as on a site nobody posted to that day.
	require.NoError(t, database.DBConn.Exec("UPDATE messages SET arrival = NOW() WHERE id = ?", split).Error)
	message.ForgetOldPostCut()
	assert.Equal(t, []uint64{reposted, recent, inBoth, rippledIn}, myPosts(t, database.DBConn, viewer))
}

func TestMyGroupsPostsForSomebodyInNoGroupsOrVeryMany(t *testing.T) {
	prefix := uniquePrefix("mygroupsmany")
	poster := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	viewer := CreateTestUser(t, prefix+"_viewer", utils.SYSTEMROLE_USER)
	group := CreateTestGroup(t, prefix)
	post := postInGroup(t, poster, group, prefix, 3)

	assert.Empty(t, myPosts(t, database.DBConn, viewer))

	CreateTestMembership(t, viewer, group, utils.ROLE_MEMBER)
	assert.Equal(t, []uint64{post}, myPosts(t, database.DBConn, viewer))

	for i := 0; i < 51; i++ {
		CreateTestMembership(t, viewer, CreateTestGroup(t, fmt.Sprintf("%s_%d", prefix, i)), utils.ROLE_MEMBER)
	}
	assert.Equal(t, []uint64{post}, myPosts(t, database.DBConn, viewer))
}

// rowsRead runs f on one connection and gives how many rows MySQL read for it.
// Rows that MySQL skips inside an index are not counted, unless f turns index_condition_pushdown off first.
func rowsRead(t *testing.T, f func(db *gorm.DB)) (n int64) {
	require.NoError(t, database.DBConn.Connection(func(conn *gorm.DB) error {
		// A clean start for each query, as database.DBConn gives: conn itself would carry the conditions of one
		// into the next.
		tx := conn.Session(&gorm.Session{NewDB: true})
		read := func() (total int64) {
			var rows []struct {
				Name  string `gorm:"column:Variable_name"`
				Value int64  `gorm:"column:Value"`
			}
			require.NoError(t, tx.Raw("SHOW SESSION STATUS LIKE 'Handler_read%'").Scan(&rows).Error)
			for _, r := range rows {
				total += r.Value
			}
			return total
		}
		before := read()
		f(tx)
		n = read() - before
		return nil
	}))
	return n
}

func TestMyGroupsPostsReadsNeitherTheWholeCountryNorAWholeHistory(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("mygroupscost")
	poster := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	viewer := CreateTestUser(t, prefix+"_viewer", utils.SYSTEMROLE_USER)
	other, mine := CreateTestGroup(t, prefix+"_other"), CreateTestGroup(t, prefix+"_mine")
	CreateTestMembership(t, viewer, mine, utils.ROLE_MEMBER)
	theSplit(t, poster, other)
	post := postInGroup(t, poster, mine, prefix+" mine", 3)

	cost := func() int64 {
		var found []uint64
		n := rowsRead(t, func(tx *gorm.DB) { found = myPosts(t, tx, viewer) })
		require.Equal(t, []uint64{post}, found)
		return n
	}
	cost() // works out the split, which is then kept
	before := cost()

	// Live posts in somebody else's community, and posts in mine that finished long ago. A query that starts
	// from the live posts reads the first lot, and one that starts from my community's copies the second.
	for i := 0; i < 150; i++ {
		postInGroup(t, poster, other, fmt.Sprintf("%s other %d", prefix, i), 3)
		finished := postInGroup(t, poster, mine, fmt.Sprintf("%s finished %d", prefix, i), 200)
		require.NoError(t, db.Exec("DELETE FROM messages_spatial WHERE msgid = ?", finished).Error)
	}
	require.NoError(t, db.Exec("ANALYZE TABLE messages_groups, messages_spatial").Error)

	// Either would be 150 more. A few more are allowed for, because MySQL may look things up differently in
	// fuller tables.
	assert.Less(t, cost()-before, int64(50))
}
