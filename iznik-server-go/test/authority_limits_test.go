package test

import (
	json2 "encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/freegle/iznik-server-go/authority"
	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/utils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Someone who is not a moderator can ask for at most five years of an authority's stats. A longer
// range is refused, because figures for part of it would look like figures for all of it.
func TestAuthorityStatsPublicRangeIsAtMostFiveYears(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("authrange")

	// Location 1000001 ("EH3 6SS") is seeded by setupLocationTestData; this
	// polygon contains it (see TestBulkOfferAuthorityStats).
	const locID = uint64(1000001)
	const partialPostcode = "EH3 6"
	authName := "TestAuth_" + prefix
	db.Exec("INSERT INTO authorities (name, polygon) VALUES (?, ST_GeomFromText('POLYGON((-4 55, -3 55, -3 57, -4 57, -4 55))', 3857))", authName)
	var authorityID uint64
	db.Raw("SELECT id FROM authorities WHERE name = ? ORDER BY id DESC LIMIT 1", authName).Scan(&authorityID)
	require.NotZero(t, authorityID)
	t.Cleanup(func() { db.Exec("DELETE FROM authorities WHERE id = ?", authorityID) })

	groupID := CreateTestGroup(t, prefix)
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, posterID, groupID, utils.ROLE_MEMBER)
	msgID := CreateTestMessage(t, posterID, groupID, prefix+" old offer", 55.957571, -3.205333)
	db.Exec("UPDATE messages SET locationid = ?, type = 'Offer', arrival = DATE_SUB(NOW(), INTERVAL 7 YEAR) WHERE id = ?", locID, msgID)

	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	start := time.Now().AddDate(-8, 0, 0).Format("2006-01-02")
	ask := func(from, query string) *http.Response {
		resp, err := getApp().Test(httptest.NewRequest("GET",
			fmt.Sprintf("/api/authority/%d?stats=true&start=%s&end=today%s", authorityID, from, query), nil), 60000)
		require.NoError(t, err)
		return resp
	}
	offers := func(query string) int {
		resp := ask(start, query)
		require.Equal(t, 200, resp.StatusCode)
		var body struct {
			Stats map[string]struct {
				Offer int `json:"Offer"`
			} `json:"stats"`
		}
		require.NoError(t, json2.Unmarshal(rsp(resp), &body))
		return body.Stats[partialPostcode].Offer
	}

	assert.Equal(t, 400, ask(start, "").StatusCode, "eight years is refused")
	assert.Equal(t, 200, ask(time.Now().AddDate(-4, 0, 0).Format("2006-01-02"), "").StatusCode, "four years is fine")
	assert.GreaterOrEqual(t, offers("&jwt="+modToken), 1, "a moderator gets the whole range")
}

// When the stats cannot be worked out now, the answer says so. Leaving them out of a 200 would read
// as "nothing happened here".
func TestAuthorityStatsBusyIsSaidSo(t *testing.T) {
	db := database.DBConn
	name := "TestAuth_" + uniquePrefix("authbusy")
	db.Exec("INSERT INTO authorities (name, polygon) VALUES (?, ST_GeomFromText('POLYGON((-4 55, -3 55, -3 57, -4 57, -4 55))', 3857))", name)
	var authorityID uint64
	db.Raw("SELECT id FROM authorities WHERE name = ? ORDER BY id DESC LIMIT 1", name).Scan(&authorityID)
	require.NotZero(t, authorityID)
	t.Cleanup(func() { db.Exec("DELETE FROM authorities WHERE id = ?", authorityID) })

	letGo := authority.HoldPublicStatsSlotsForTest(50 * time.Millisecond)
	defer letGo()

	resp, err := getApp().Test(httptest.NewRequest("GET", fmt.Sprintf("/api/authority/%d?stats=true", authorityID), nil), 60000)
	require.NoError(t, err)
	assert.Equal(t, 503, resp.StatusCode)

	// The authority itself is still there for a page that does not need the stats.
	resp, err = getApp().Test(httptest.NewRequest("GET", fmt.Sprintf("/api/authority/%d", authorityID), nil), 60000)
	require.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)
}
