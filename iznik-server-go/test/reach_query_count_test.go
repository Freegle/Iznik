package test

import (
	"fmt"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/freegle/iznik-server-go/browsecount"
	"github.com/freegle/iznik-server-go/database"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// queryCounter counts the statements run while it is on: all of them, and those that read an
// author's distance limit.
type queryCounter struct {
	mu    sync.Mutex
	on    bool
	total int
	limit int
}

func newQueryCounter(t *testing.T) *queryCounter {
	db := database.DBConn
	qc := &queryCounter{}
	name := uniquePrefix("count_queries")
	cb := func(tx *gorm.DB) {
		qc.mu.Lock()
		defer qc.mu.Unlock()
		// A dry run only builds the SQL of a subquery; nothing is sent to the database.
		if !qc.on || tx.DryRun {
			return
		}
		qc.total++
		if strings.Contains(tx.Statement.SQL.String(), "myPostsMaxDistance") {
			qc.limit++
		}
	}
	require.NoError(t, db.Callback().Query().After("gorm:query").Register(name, cb))
	require.NoError(t, db.Callback().Row().After("gorm:row").Register(name, cb))
	t.Cleanup(func() {
		_ = db.Callback().Query().Remove(name)
		_ = db.Callback().Row().Remove(name)
	})
	return qc
}

func (qc *queryCounter) run(fn func()) (total, limit int) {
	qc.mu.Lock()
	qc.on, qc.total, qc.limit = true, 0, 0
	qc.mu.Unlock()
	fn()
	qc.mu.Lock()
	defer qc.mu.Unlock()
	qc.on = false
	return qc.total, qc.limit
}

// A post far from the edge of its author's distance limit costs the feed and the unread count no
// more queries than a post with no limit at all. Only a post near the edge costs one more, small,
// query, which reads that post by its id.
func TestDistanceLimitCostsAQueryOnlyNearTheEdge(t *testing.T) {
	db := database.DBConn
	db.Exec(`CREATE TABLE IF NOT EXISTS rippling_reach (
		msgid BIGINT UNSIGNED NOT NULL PRIMARY KEY,
		lat DOUBLE NOT NULL, lng DOUBLE NOT NULL,
		polygon_cells MEDIUMBLOB NULL,
		outer_bound GEOMETRY NULL,
		status VARCHAR(16) NOT NULL DEFAULT 'expanding'
	) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`)

	prefix := uniquePrefix("rq_edge")
	group := CreateTestGroup(t, prefix)
	posterID := CreateTestUser(t, prefix+"_poster", "Poster")
	msgID := CreateTestMessage(t, posterID, group, "OFFER: lamp (rq_edge)", 51.5, -0.1)
	db.Exec("UPDATE messages_spatial SET successful = 0 WHERE msgid = ?", msgID)
	defer db.Exec("DELETE FROM rippling_reach WHERE msgid = ?", msgID)
	db.Exec("INSERT INTO rippling_reach (msgid, lat, lng, polygon_cells, outer_bound, status) VALUES (?, 51.5, -0.1, ?, "+
		"ST_Envelope(ST_GeomFromText('POLYGON((-0.2 51.4, 0.0 51.4, 0.0 51.6, -0.2 51.6, -0.2 51.4))', 3857)), 'expanding') "+
		"ON DUPLICATE KEY UPDATE polygon_cells = VALUES(polygon_cells)", msgID,
		mustRasterize(t, "POLYGON((-0.2 51.4, 0.0 51.4, 0.0 51.6, -0.2 51.6, -0.2 51.4))"))

	viewerID, token := CreateFullTestUser(t, prefix+"_viewer")
	db.Exec("UPDATE users SET settings = JSON_SET(COALESCE(settings,'{}'), '$.mylocation', "+
		"JSON_OBJECT('lat', 51.5, 'lng', -0.1)) WHERE id = ?", viewerID)
	stubReachIndexFromDB(t, false)

	qc := newQueryCounter(t)
	feed := func() {
		resp, err := getApp().Test(httptest.NewRequest("GET", "/api/isochrone/message?jwt="+token, nil), 60000)
		require.NoError(t, err)
		require.Equal(t, 200, resp.StatusCode)
	}
	count := func(query string) func() {
		return func() {
			browsecount.Invalidate(viewerID)
			countFor(t, token, query)
		}
	}
	calls := []struct {
		name string
		fn   func()
	}{
		{"feed", feed},
		{"count", count("")},
		{"count within 10 miles", count("&maxDistance=10")},
	}

	setLimit := func(miles float64) {
		require.NoError(t, db.Exec(fmt.Sprintf(`UPDATE users SET settings = '{"myPostsMaxDistance":%g}' WHERE id = ?`, miles), posterID).Error)
	}

	// The viewer is at the post's stored point, so a limit of 20 miles is nowhere near the edge.
	setLimit(20)
	far := map[string][2]int{}
	for _, c := range calls {
		total, limit := qc.run(c.fn)
		far[c.name] = [2]int{total, limit}
		t.Logf("far from the edge, %s: %d queries, %d reading a distance limit", c.name, total, limit)
		assert.Equal(t, 1, limit, "%s reads the distance limit once", c.name)
	}

	// A limit of 0.45 miles puts the post near the edge, so it is read once more by id. Its shown
	// point is still within the limit, so it is in the feed and the counts as before.
	setLimit(0.45)
	for _, c := range calls {
		total, limit := qc.run(c.fn)
		t.Logf("near the edge, %s: %d queries, %d reading a distance limit", c.name, total, limit)
		assert.Equal(t, far[c.name][0]+1, total, "%s costs one more query near the edge", c.name)
		assert.Equal(t, 2, limit, "%s reads the post near the edge by id", c.name)
	}
}
