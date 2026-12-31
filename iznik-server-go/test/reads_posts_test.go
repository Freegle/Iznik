package test

import (
	json2 "encoding/json"
	"fmt"
	"math"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/embedding"
	"github.com/freegle/iznik-server-go/location"
	"github.com/freegle/iznik-server-go/message"
	"github.com/freegle/iznik-server-go/utils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestTheGivenAndTakenMapIsGone(t *testing.T) {
	resp, err := getApp().Test(httptest.NewRequest("GET", "/api/visualise?swlat=50&swlng=-5&nelat=55&nelng=1", nil))
	require.NoError(t, err)
	assert.Equal(t, 404, resp.StatusCode)
}

func TestHoldAndApprovalAreForModeratorsOnly(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("rp_holdfields")
	groupID := CreateTestGroup(t, prefix)
	posterID := CreateTestUser(t, prefix+"_p", utils.SYSTEMROLE_USER)
	modID := CreateTestUser(t, prefix+"_m", utils.SYSTEMROLE_MODERATOR)
	CreateTestMembership(t, posterID, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	msgID := CreateTestMessage(t, posterID, groupID, prefix+" chair", 55.9533, -3.1883)
	require.NoError(t, db.Exec("UPDATE messages_groups SET heldby = ?, approvedby = ?, spamtype = 'Spam', spamreason = 'Looks like a list' WHERE msgid = ?",
		modID, modID, msgID).Error)

	read := func(url string) message.Message {
		resp, err := getApp().Test(httptest.NewRequest("GET", url, nil))
		require.NoError(t, err)
		require.Equal(t, 200, resp.StatusCode)
		var m message.Message
		require.NoError(t, json2.Unmarshal(rsp(resp), &m))
		require.NotEmpty(t, m.MessageGroups)
		return m
	}

	for _, mg := range read(fmt.Sprintf("/api/message/%d", msgID)).MessageGroups {
		assert.Nil(t, mg.Heldby)
		assert.Zero(t, mg.Approvedby)
		assert.Nil(t, mg.Spamtype)
		assert.Nil(t, mg.Spamreason)
	}

	mg := read(fmt.Sprintf("/api/message/%d?jwt=%s", msgID, modToken)).MessageGroups[0]
	require.NotNil(t, mg.Heldby)
	assert.Equal(t, modID, *mg.Heldby)
	assert.Equal(t, modID, mg.Approvedby)
	require.NotNil(t, mg.Spamreason)
	assert.Equal(t, "Looks like a list", *mg.Spamreason)
}

// Whether a viewer is inside a poster's chosen distance is decided from the point the post is shown
// at, so the edge of that distance says nothing about where the post really is.
func TestAuthorCapIsMeasuredFromTheShownPoint(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("rp_capshown")
	groupID := CreateTestGroup(t, prefix)
	posterID := CreateTestUser(t, prefix+"_p", utils.SYSTEMROLE_USER)
	require.NoError(t, db.Exec(`UPDATE users SET settings = '{"myPostsMaxDistance":1}' WHERE id = ?`, posterID).Error)

	const realLat, realLng = 52.2, 0.12
	msgID := CreateTestMessage(t, posterID, groupID, prefix+" lamp", realLat, realLng)
	shownLat, shownLng := utils.ShownPoint(posterID, realLat, realLng)

	// A unit step, in degrees, pointing from the shown point to the real one.
	dLat, dLng := realLat-shownLat, realLng-shownLng
	norm := math.Hypot(dLat, dLng)
	require.NotZero(t, norm)
	dLat, dLng = dLat/norm, dLng/norm

	// along walks from a point in that direction until it is the given number of miles away.
	along := func(lat, lng, sign, miles float64) (float64, float64) {
		step := 0.0
		for utils.Haversine(lat, lng, lat+sign*dLat*step, lng+sign*dLng*step) < miles {
			step += 0.0001
		}
		return lat + sign*dLat*step, lng + sign*dLng*step
	}

	visibleFrom := func(lat, lng float64) bool {
		var rows []struct {
			Msgid   uint64 `gorm:"column:msgid"`
			CapEdge bool   `gorm:"column:cap_edge"`
		}
		db.Table("messages_spatial ms").
			Select("ms.msgid, "+utils.AuthorCapEdgeSQL+" AS cap_edge", lat, lng, lat).
			Joins("INNER JOIN messages m ON m.id = ms.msgid").
			Joins("INNER JOIN users au ON au.id = m.fromuser").
			Where("ms.msgid = ? "+utils.AuthorReachCapWhere, msgID, float64(9007199254740991), lat, lng, lat).
			Scan(&rows)
		if len(rows) != 1 {
			return false
		}
		var edge []uint64
		if rows[0].CapEdge {
			edge = append(edge, msgID)
		}
		return !utils.OutsideShownCap(db, edge, lat, lng)[msgID]
	}

	// Beyond the real point: inside the distance from it, outside it from the shown point.
	lat, lng := along(realLat, realLng, 1, 0.9)
	require.Less(t, utils.Haversine(lat, lng, realLat, realLng), 1.0)
	require.Greater(t, utils.Haversine(lat, lng, shownLat, shownLng), 1.0)
	assert.False(t, visibleFrom(lat, lng), "measured from the shown point this viewer is too far away")

	// Beyond the shown point: the other way round.
	lat, lng = along(shownLat, shownLng, -1, 0.9)
	require.Greater(t, utils.Haversine(lat, lng, realLat, realLng), 1.0)
	assert.True(t, visibleFrom(lat, lng), "measured from the shown point this viewer is close enough")

	// Far away either way.
	lat, lng = along(realLat, realLng, 1, 3)
	assert.False(t, visibleFrom(lat, lng))
}

// A count lists the posts near the edge of their author's distance limit. MySQL cuts that list
// short without an error when it is long, and the count then reads the posts near the edge again
// rather than trusting a list that is missing some, or ends in half an id.
func TestCountReadsTheEdgeAgainWhenTheListIsCutShort(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("rp_edgecut")
	groupID := CreateTestGroup(t, prefix)

	const lat, lng = 52.2, 0.12
	var ids []uint64
	for i, limit := range []string{"0.3", "0.3", "0.3", "20", ""} {
		posterID := CreateTestUser(t, fmt.Sprintf("%s_p%d", prefix, i), utils.SYSTEMROLE_USER)
		settings := "{}"
		if limit != "" {
			settings = `{"myPostsMaxDistance":` + limit + `}`
		}
		require.NoError(t, db.Exec("UPDATE users SET settings = ? WHERE id = ?", settings, posterID).Error)
		ids = append(ids, CreateTestMessage(t, posterID, groupID, fmt.Sprintf("%s item %d", prefix, i), lat, lng))
	}
	edge := ids[:3]

	query := func() *gorm.DB {
		return db.Table("messages_spatial ms").
			Joins("INNER JOIN messages m ON m.id = ms.msgid").
			Joins("INNER JOIN users au ON au.id = m.fromuser").
			Where("ms.msgid IN (?) "+utils.AuthorReachCapWhere, ids, float64(9007199254740991), lat, lng, lat)
	}

	count, got, err := utils.CountWithCapEdge(query(), lat, lng)
	require.NoError(t, err)
	assert.Equal(t, uint64(5), count)
	assert.ElementsMatch(t, edge, got, "the whole list")

	// Cut off the last digit, which leaves as many ids as there should be with the last one wrong,
	// and then inside the first id.
	full := len(edge) - 1
	for _, id := range edge {
		full += len(fmt.Sprint(id))
	}
	for _, cut := range []int{full - 1, 3} {
		utils.EdgeListMaxBytes = cut
		count, got, err = utils.CountWithCapEdge(query(), lat, lng)
		utils.EdgeListMaxBytes = 0
		require.NoError(t, err)
		assert.Equal(t, uint64(5), count)
		assert.ElementsMatch(t, edge, got, "a list cut at %d bytes is read again", cut)
	}
}

// A matched post is chosen by where it is shown, so moving one's own post about says nothing about
// where another poster really is.
func TestPostMatchesBoxesOnTheShownPoint(t *testing.T) {
	base := makeTestVec(0.5)
	near := makeTestVec(0.5001)
	const half = 0.15 + embedding.StoreSlack // the box half-width PostMatches uses

	// edge places a source post half a box from the midpoint of a candidate's stored and shown
	// points, so that the box edge falls between them. With storedInside the source is on the
	// stored point's side of the edge, else on the shown point's side.
	edge := func(owner uint64, lat, lng float64, storedInside bool) (float64, float64) {
		sLat, sLng := utils.ShownPoint(owner, lat, lng)
		require.Greater(t, math.Abs(sLat-lat)+math.Abs(sLng-lng), 0.002)
		place := func(stored, shown float64) float64 {
			mid := (stored + shown) / 2
			toward := stored
			if !storedInside {
				toward = shown
			}
			if toward > mid {
				return mid + half
			}
			return mid - half
		}
		if math.Abs(sLat-lat) >= math.Abs(sLng-lng) {
			return place(lat, sLat), lng
		}
		return lat, place(lng, sLng)
	}

	run := func(srcID, candID uint64, owner uint64, lat, lng float64, storedInside bool) bool {
		srcLat, srcLng := edge(owner, lat, lng, storedInside)
		embedding.Global.SetEntries([]embedding.Entry{
			{Msgid: srcID, Fromuser: 95001, Groupid: 100, Msgtype: "Offer", Lat: srcLat, Lng: srcLng, Subject: "Blue sofa", Arrival: time.Now(), SubjectVec: base},
			{Msgid: candID, Fromuser: owner, Groupid: 100, Msgtype: "Wanted", Lat: lat, Lng: lng, Subject: "Want a sofa", Arrival: time.Now(), SubjectVec: near},
		})
		defer embedding.Global.SetEntries(nil)

		resp, err := getApp().Test(httptest.NewRequest("GET", fmt.Sprintf("/api/message/%d/matches", srcID), nil), 60000)
		require.NoError(t, err)
		require.Equal(t, 200, resp.StatusCode)
		var results []message.SimilarResult
		require.NoError(t, json2.Unmarshal(rsp(resp), &results))
		for _, r := range results {
			if r.Msgid == candID {
				return true
			}
		}
		return false
	}

	assert.False(t, run(853001, 853002, 95002, 52.21, 0.13, true), "stored inside the box but shown outside it")
	assert.True(t, run(853003, 853004, 95003, 52.23, 0.11, false), "stored outside the box but shown inside it")
}

func TestLocationTypeaheadListsAtMostTen(t *testing.T) {
	resp, err := getApp().Test(httptest.NewRequest("GET", "/api/locations?typeahead=EH&groupsnear=false&limit=100", nil))
	require.NoError(t, err)
	require.Equal(t, 200, resp.StatusCode)
	var r struct {
		Locations []location.Location `json:"locations"`
	}
	require.NoError(t, json2.Unmarshal(rsp(resp), &r))
	assert.NotEmpty(t, r.Locations)
	assert.LessOrEqual(t, len(r.Locations), 10)
}

func TestLocationAreasAreOnlyForAStreetLevelBox(t *testing.T) {
	areas := func(swlat, swlng, nelat, nelng float64) []location.BoxLocation {
		resp, err := getApp().Test(httptest.NewRequest("GET", fmt.Sprintf("/api/locations?swlat=%f&swlng=%f&nelat=%f&nelng=%f", swlat, swlng, nelat, nelng), nil))
		require.NoError(t, err)
		require.Equal(t, 200, resp.StatusCode)
		var r struct {
			Locations []location.BoxLocation `json:"locations"`
		}
		require.NoError(t, json2.Unmarshal(rsp(resp), &r))
		require.NotNil(t, r.Locations)
		return r.Locations
	}

	// The whole country gets nothing back; the query is not run.
	assert.Empty(t, areas(49.9, -8, 60.9, 1.8))

	// A street-level box still answers as before (an empty answer is fine where there are no areas).
	areas(55.94, -3.2, 55.96, -3.17)
}

// The area editor asks at zoom 12 or closer. That is about 0.45 degrees of latitude even on a 4K
// screen turned on its side, and about 1.3 degrees of longitude across a 4K screen.
func TestLocationAreaBoxFitsTheAreaEditor(t *testing.T) {
	assert.True(t, location.AreaBoxSmallEnough(55.7, -3.9, 56.2, -2.6), "zoom 12 on a very wide screen")
	assert.True(t, location.AreaBoxSmallEnough(55.94, -3.2, 55.96, -3.17), "street level")
	assert.False(t, location.AreaBoxSmallEnough(55.5, -3.2, 56.5, -3.0), "much taller than any screen at zoom 12")
	assert.False(t, location.AreaBoxSmallEnough(55.9, -4.0, 56.0, -2.2), "much wider than any screen at zoom 12")
	assert.False(t, location.AreaBoxSmallEnough(56.0, -3.2, 55.0, -3.1), "upside down and too tall")
}

// Somebody who is not signed in gets the newest posts in the area, as many as they asked for, and the
// order they come in does not depend on how many there are.
func TestInboundsForSomebodySignedOutIsTheNewestPosts(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("rp_inbounds")
	groupID := CreateTestGroup(t, prefix)
	posterID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)

	// A spot of sea no other test uses, so these are the only posts there.
	const lat, lng = 50.1234, -6.9876
	var ids []uint64
	for i := 0; i < 4; i++ {
		id := CreateTestMessage(t, posterID, groupID, fmt.Sprintf("%s chair %d", prefix, i), lat, lng)
		require.NoError(t, db.Exec("UPDATE messages_spatial SET arrival = DATE_SUB(NOW(), INTERVAL ? HOUR) WHERE msgid = ?", 10-i, id).Error)
		ids = append(ids, id)
	}

	inArea := func(limit string) []uint64 {
		var list []shownAt
		getJSON(t, "/api/message/inbounds?"+around(lat, lng, 0.05)+limit, &list)
		var got []uint64
		for _, m := range list {
			got = append(got, m.ID)
		}
		return got
	}

	assert.Equal(t, []uint64{ids[3], ids[2]}, inArea("&limit=2"))
	assert.Equal(t, []uint64{ids[3], ids[2], ids[1], ids[0]}, inArea(""))
}
