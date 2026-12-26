package test

import (
	json2 "encoding/json"
	"fmt"
	"math"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/message"
	"github.com/freegle/iznik-server-go/utils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const shownKey = "a key for the tests"

// Every test here runs with a key, as the live servers do. One that is about having none unsets it.
func init() { os.Setenv(utils.BlurKeyEnv, shownKey) }

type shownAt struct {
	ID       uint64  `json:"id"`
	Lat      float64 `json:"lat"`
	Lng      float64 `json:"lng"`
	Fromlat  float64 `json:"fromlat"`
	Fromlng  float64 `json:"fromlng"`
	Tolat    float64 `json:"tolat"`
	Tolng    float64 `json:"tolng"`
	Distance int     `json:"-"`
}

func getJSON(t *testing.T, url string, into interface{}) {
	t.Helper()
	resp, err := getApp().Test(httptest.NewRequest("GET", url, nil), 20000)
	require.NoError(t, err)
	require.Equal(t, 200, resp.StatusCode, url)
	require.NoError(t, json2.Unmarshal(rsp(resp), into))
}

// around is a small area centred on a point, as query parameters.
func around(lat, lng, by float64) string {
	return fmt.Sprintf("swlat=%f&swlng=%f&nelat=%f&nelng=%f", lat-by, lng-by, lat+by, lng+by)
}

func TestVisualiseWorksFromTheShownPoints(t *testing.T) {
	t.Setenv(utils.BlurKeyEnv, shownKey)
	visID, fromID, toID := createTestVisualiseData(t, uniquePrefix("VisShown"))
	shownLat, shownLng := utils.ShownPoint(fromID, 55.957, -3.205)
	toLat, toLng := utils.ShownPoint(toID, 55.960, -3.200)

	find := func(query string) map[string]interface{} {
		var r struct {
			List []map[string]interface{} `json:"list"`
		}
		getJSON(t, "/api/visualise?limit=100&"+query, &r)
		for _, x := range r.List {
			if uint64(x["id"].(float64)) == visID {
				return x
			}
		}
		return nil
	}

	entry := find(around(shownLat, shownLng, 0.0004))
	require.NotNil(t, entry, "an area round the shown point has the entry")
	assert.Equal(t, shownLat, entry["fromlat"])
	assert.Equal(t, shownLng, entry["fromlng"])
	want := math.Round(utils.Haversine(shownLat, shownLng, toLat, toLng) * 1609.344)
	assert.Equal(t, want, entry["distance"], "the distance is between the shown points, not the stored 500")

	assert.Nil(t, find(around(55.957, -3.205, 0.0004)), "an area that does not hold the shown point does not have the entry")
}

func TestVisualisePagesThroughEntriesShownElsewhere(t *testing.T) {
	t.Setenv(utils.BlurKeyEnv, shownKey)
	db := database.DBConn
	prefix := uniquePrefix("VisPages")
	wanted, fromID, _ := createTestVisualiseData(t, prefix)
	lat, lng := utils.ShownPoint(fromID, 55.957, -3.205)
	// More than one page of newer entries that are read but shown outside the area.
	newer := prefix + " newer"
	for i := 0; i < 120; i++ {
		require.NoError(t, db.Exec("INSERT INTO messages (fromuser, subject, textbody, message, type) VALUES (?, ?, 'x', 'x', 'Offer')", fromID, newer).Error)
	}
	added := db.Exec("INSERT INTO visualise (msgid, attid, fromuser, touser, fromlat, fromlng, tolat, tolng, distance) "+
		"SELECT m.id, v.attid, v.fromuser, v.touser, ?, ?, v.tolat, v.tolng, v.distance FROM messages m JOIN visualise v ON v.id = ? "+
		"WHERE m.fromuser = ? AND m.subject = ?", lat+0.0079, lng+0.0149, wanted, fromID, newer)
	require.NoError(t, added.Error)
	require.EqualValues(t, 120, added.RowsAffected)
	var r struct {
		List    []shownAt `json:"list"`
		Context uint64    `json:"context"`
	}
	getJSON(t, "/api/visualise?limit=3&"+around(lat, lng, 0.0004), &r)
	ids := []uint64{}
	for _, x := range r.List {
		ids = append(ids, x.ID)
	}
	assert.Contains(t, ids, wanted)
	assert.Equal(t, ids[len(ids)-1], r.Context, "the next page starts after the last entry given, not the last one read")
}

func TestInboundsHoldsThePostsShownThere(t *testing.T) {
	t.Setenv(utils.BlurKeyEnv, shownKey)
	prefix := uniquePrefix("InShown")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	const lat, lng = 55.9533, -3.1883
	msgID := CreateTestMessage(t, userID, CreateTestGroup(t, prefix), "OFFER: Lamp "+prefix, lat, lng)
	require.NoError(t, database.DBConn.Exec("UPDATE messages SET lat = ?, lng = ? WHERE id = ?", lat, lng, msgID).Error)

	find := func(query string) *shownAt {
		var list []shownAt
		getJSON(t, "/api/message/inbounds?"+query, &list)
		for i := range list {
			if list[i].ID == msgID {
				return &list[i]
			}
		}
		return nil
	}
	wide := find(around(lat, lng, 0.2))
	require.NotNil(t, wide)
	assert.NotEqual(t, lat, wide.Lat)

	near := find(around(wide.Lat, wide.Lng, 0.0004))
	require.NotNil(t, near, "an area round the shown point has the post")
	assert.Equal(t, *wide, *near, "at the same point as before")
	assert.Nil(t, find(around(lat, lng, 0.0004)), "an area that does not hold the shown point does not have the post")

	// Its own page, and the search by number, show it at the same point.
	var one shownAt
	getJSON(t, fmt.Sprintf("/api/message/%d", msgID), &one)
	assert.Equal(t, [2]float64{wide.Lat, wide.Lng}, [2]float64{one.Lat, one.Lng}, "the post's own page")
	byID := message.SearchByMsgID(database.DBConn, msgID, nil)
	require.Len(t, byID, 1)
	assert.Equal(t, [2]float64{wide.Lat, wide.Lng}, [2]float64{byID[0].Lat, byID[0].Lng}, "the search by number")
}

func TestACouncilAreaListsThePostsShownInIt(t *testing.T) {
	t.Setenv(utils.BlurKeyEnv, shownKey)
	db := database.DBConn
	prefix := uniquePrefix("AuthShown")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	const lat, lng = 55.9533, -3.1883
	msgID := CreateTestMessage(t, userID, CreateTestGroup(t, prefix), "OFFER: Lamp "+prefix, lat, lng)
	shownLat, shownLng := utils.ShownPoint(userID, lat, lng)

	// A square with a notch in it, so that the outline is used and not only the box round it.
	area := func(name string, lat, lng float64) *shownAt {
		const by = 0.0004
		wkt := fmt.Sprintf("POLYGON((%f %f, %f %f, %f %f, %f %f, %f %f, %f %f))",
			lng-by, lat-by, lng+by, lat-by, lng+by, lat+by, lng, lat+by/2, lng-by, lat+by, lng-by, lat-by)
		require.NoError(t, db.Exec("INSERT INTO authorities (name, polygon) VALUES (?, ST_GeomFromText(?, ?))", prefix+name, wkt, utils.SRID).Error)
		var id uint64
		db.Raw("SELECT id FROM authorities WHERE name = ?", prefix+name).Scan(&id)
		t.Cleanup(func() { db.Exec("DELETE FROM authorities WHERE id = ?", id) })
		var list []shownAt
		getJSON(t, fmt.Sprintf("/api/authority/%d/message", id), &list)
		for i := range list {
			if list[i].ID == msgID {
				return &list[i]
			}
		}
		return nil
	}
	got := area(" shown", shownLat, shownLng)
	require.NotNil(t, got, "the area with the shown point in it has the post")
	assert.Equal(t, [2]float64{shownLat, shownLng}, [2]float64{got.Lat, got.Lng})
	assert.Nil(t, area(" stored", lat, lng), "the area with only the stored location in it does not")
	assert.Nil(t, area(" notch", shownLat-0.0003, shownLng), "nor does one that has the shown point in its box and not in its outline")
}

func TestChitChatIsKeptAtTheWritersShownPoint(t *testing.T) {
	prefix := uniquePrefix("NfShown")
	userID, token := CreateFullTestUser(t, prefix)
	db := database.DBConn
	const lat, lng = 55.9533, -3.1883
	require.NoError(t, db.Exec("UPDATE users SET settings = JSON_SET(COALESCE(settings, '{}'), '$.mylocation', JSON_OBJECT('lat', ?, 'lng', ?)) WHERE id = ?", lat, lng, userID).Error)

	req := httptest.NewRequest("POST", "/api/newsfeed?jwt="+token, strings.NewReader(fmt.Sprintf(`{"message":"Hello from %s"}`, prefix)))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, 20000)
	require.NoError(t, err)
	require.Equal(t, 200, resp.StatusCode)

	var at struct{ Lat, Lng float64 }
	db.Raw("SELECT ST_Y(position) AS lat, ST_X(position) AS lng FROM newsfeed WHERE userid = ? AND type = 'Message' ORDER BY id DESC LIMIT 1", userID).Scan(&at)
	wantLat, wantLng := utils.ShownPoint(userID, lat, lng)
	assert.InDelta(t, wantLat, at.Lat, 1e-6)
	assert.InDelta(t, wantLng, at.Lng, 1e-6)
}

func TestEverythingWrittenToChitChatUsesTheShownPoint(t *testing.T) {
	for _, f := range []string{"../newsfeed/newsfeed.go", "../newsfeed/create.go", "../story/story.go"} {
		src, err := os.ReadFile(f)
		require.NoError(t, err)
		// Each place that writes a thread works out the shown point first, once.
		assert.Equal(t, strings.Count(string(src), "Table(\"newsfeed\").Create("), strings.Count(string(src), "utils.ShownPoint("), f)
	}
}

func TestVisualiseDoesNotReadForEver(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("VisCap")
	wanted, fromID, _ := createTestVisualiseData(t, prefix)
	lat, lng := utils.ShownPoint(fromID, 55.957, -3.205)
	newer := prefix + " newer"
	values := strings.TrimSuffix(strings.Repeat(fmt.Sprintf("(%d, '%s', 'x', 'x', 'Offer'),", fromID, newer), 1001), ",")
	require.NoError(t, db.Exec("INSERT INTO messages (fromuser, subject, textbody, message, type) VALUES "+values).Error)
	require.NoError(t, db.Exec("INSERT INTO visualise (msgid, attid, fromuser, touser, fromlat, fromlng, tolat, tolng, distance) "+
		"SELECT m.id, v.attid, v.fromuser, v.touser, ?, ?, v.tolat, v.tolng, v.distance FROM messages m JOIN visualise v ON v.id = ? "+
		"WHERE m.fromuser = ? AND m.subject = ?", lat+0.0079, lng+0.0149, wanted, fromID, newer).Error)
	defer db.Exec("DELETE FROM visualise WHERE fromuser = ?", fromID)
	var r struct {
		List []shownAt `json:"list"`
	}
	getJSON(t, "/api/visualise?limit=3&"+around(lat, lng, 0.0004), &r)
	for _, x := range r.List {
		assert.NotEqual(t, wanted, x.ID, "it is behind more than 1,000 others that are shown elsewhere")
	}
}

func TestEveryCountKnowsWhosePostItIs(t *testing.T) {
	// The badge and the feed measure from the shown point, so every query that feeds a distance needs the owner.
	src, err := os.ReadFile("../isochrone/message.go")
	require.NoError(t, err)
	for i, line := range strings.Split(string(src), "\n") {
		if strings.Contains(line, "ST_Y(ms.point) AS lat") && strings.Contains(line, "ms.msgid AS id") && !strings.Contains(line, "ReachCellsExpr") {
			assert.Contains(t, line, "fromuser", "isochrone/message.go:%d", i+1)
		}
	}
}
