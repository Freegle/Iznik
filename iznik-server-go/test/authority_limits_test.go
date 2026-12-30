package test

import (
	json2 "encoding/json"
	"fmt"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/utils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// An authority's stats for someone who is not a moderator cover at most five
// years: an earlier start is moved forward.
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
	offers := func(query string) int {
		resp, err := getApp().Test(httptest.NewRequest("GET",
			fmt.Sprintf("/api/authority/%d?stats=true&start=%s&end=today%s", authorityID, start, query), nil), 60000)
		require.NoError(t, err)
		require.Equal(t, 200, resp.StatusCode)
		var body struct {
			Stats map[string]struct {
				Offer int `json:"Offer"`
			} `json:"stats"`
		}
		require.NoError(t, json2.Unmarshal(rsp(resp), &body))
		return body.Stats[partialPostcode].Offer
	}

	assert.Equal(t, 0, offers(""), "a seven-year-old post is outside the public range")
	assert.GreaterOrEqual(t, offers("&jwt="+modToken), 1, "a moderator gets the whole range")
}
