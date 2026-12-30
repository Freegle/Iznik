package test

import (
	json2 "encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/freegle/iznik-server-go/dashboard"
	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/utils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func getDashboardComponents(t *testing.T, query string) (int, map[string]interface{}) {
	t.Helper()
	resp, err := getApp().Test(httptest.NewRequest("GET", "/api/dashboard?"+query, nil), 60000)
	require.NoError(t, err)
	var result map[string]interface{}
	json2.Unmarshal(rsp(resp), &result)
	comps, _ := result["components"].(map[string]interface{})
	return resp.StatusCode, comps
}

func TestDashboardModeratorComponentsNeedAModerator(t *testing.T) {
	prefix := uniquePrefix("DashPubMod")
	groupID := CreateTestGroup(t, prefix)
	memberID := CreateTestUser(t, prefix+"_member", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, memberID, groupID, utils.ROLE_MEMBER)
	_, memberToken := CreateTestSession(t, memberID)

	for _, q := range []string{
		"components=Donations&systemwide=true",
		fmt.Sprintf("components=Donations&group=%d", groupID),
		"components=RecentCounts&systemwide=true",
		fmt.Sprintf("components=PopularPosts&group=%d", groupID),
		fmt.Sprintf("components=RecentCounts&group=%d&jwt=%s", groupID, memberToken),
	} {
		code, comps := getDashboardComponents(t, q)
		assert.Equal(t, 200, code, q)
		require.NotNil(t, comps, q)
		for name, v := range comps {
			assert.Nil(t, v, "%s: %s", q, name)
		}
	}
}

func TestDashboardLegacyCountsNeedAModerator(t *testing.T) {
	prefix := uniquePrefix("DashLegacyPub")
	groupID := CreateTestGroup(t, prefix)
	memberID := CreateTestUser(t, prefix+"_member", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, memberID, groupID, utils.ROLE_MEMBER)

	resp, err := getApp().Test(httptest.NewRequest("GET", fmt.Sprintf("/api/dashboard?group=%d", groupID), nil))
	require.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)
	var result map[string]interface{}
	json2.Unmarshal(rsp(resp), &result)
	d := result["dashboard"].(map[string]interface{})
	assert.Equal(t, float64(0), d["newmembers"])
	assert.Equal(t, float64(0), d["newmessages"])
}

func TestDashboardRefusesTooManyComponents(t *testing.T) {
	var names []string
	for i := 0; i < 21; i++ {
		names = append(names, fmt.Sprintf("Made%d", i))
	}
	code, _ := getDashboardComponents(t, "systemwide=true&components="+strings.Join(names, ","))
	assert.Equal(t, 400, code)

	// Twenty is fine.
	code, _ = getDashboardComponents(t, "systemwide=true&components="+strings.Join(names[:20], ","))
	assert.Equal(t, 200, code)
}

func TestDashboardRunsARepeatedComponentOnce(t *testing.T) {
	prefix := uniquePrefix("DashRepeat")
	groupID := CreateTestGroup(t, prefix)

	var mu sync.Mutex
	runs := map[string]int{}
	restore := dashboard.SetComponentHookForTest(func(comp string) {
		mu.Lock()
		runs[comp]++
		mu.Unlock()
	})
	defer restore()

	q := fmt.Sprintf("group=%d&start=2001-01-01&components=%s", groupID,
		strings.TrimSuffix(strings.Repeat("Weight,", 15)+strings.Repeat("MessageBreakdown,", 15), ","))
	code, comps := getDashboardComponents(t, q)
	assert.Equal(t, 200, code)
	assert.Len(t, comps, 2)
	assert.Equal(t, 1, runs["Weight"])
	assert.Equal(t, 1, runs["MessageBreakdown"])
}

// weightDates are the dates of the Weight figures in an answer.
func weightDates(t *testing.T, comps map[string]interface{}) []string {
	t.Helper()
	list, ok := comps["Weight"].([]interface{})
	require.True(t, ok, "Weight is a list")
	var out []string
	for _, e := range list {
		out = append(out, e.(map[string]interface{})["date"].(string)[:10])
	}
	return out
}

// seedWeight gives a community one Weight figure on each date.
func seedWeight(t *testing.T, groupID uint64, dates ...string) {
	t.Helper()
	db := database.DBConn
	for _, d := range dates {
		require.NoError(t, db.Exec("INSERT INTO stats (type, groupid, date, end, count) VALUES ('Weight', ?, ?, ?, 7)", groupID, d, d).Error)
	}
	t.Cleanup(func() { db.Exec("DELETE FROM stats WHERE groupid = ?", groupID) })
}

// The authority page adds up one community at a time over dates the visitor picks, and prints
// those dates beside the total. So the figures have to cover all of them.
func TestDashboardPublicOneCommunityGetsTheWholeRange(t *testing.T) {
	groupID := CreateTestGroup(t, uniquePrefix("DashRangeOne"))
	recent := time.Now().AddDate(0, -2, 0).Format("2006-01-02")
	old := time.Now().AddDate(-6, 0, 0).Format("2006-01-02")
	seedWeight(t, groupID, recent, old)

	code, comps := getDashboardComponents(t, fmt.Sprintf("components=Weight&group=%d&start=2001-01-01", groupID))
	require.Equal(t, 200, code)
	assert.ElementsMatch(t, []string{recent, old}, weightDates(t, comps))
}

func TestDashboardPublicWholeNetworkIsAtMostFiveYears(t *testing.T) {
	groupID, _, modToken := createModDashboardFixtures(t, uniquePrefix("DashRangeAll"))
	recent := time.Now().AddDate(0, -2, 0).Format("2006-01-02")
	old := time.Now().AddDate(-6, 0, 0).Format("2006-01-02")
	seedWeight(t, groupID, recent, old)

	// Anyone: the start is moved forward to five years before the end.
	code, comps := getDashboardComponents(t, "components=Weight&systemwide=true&start=2001-01-01")
	require.Equal(t, 200, code)
	assert.Contains(t, weightDates(t, comps), recent)
	assert.NotContains(t, weightDates(t, comps), old)

	// A moderator gets the whole range.
	code, comps = getDashboardComponents(t, "components=Weight&systemwide=true&start=2001-01-01&jwt="+modToken)
	require.Equal(t, 200, code)
	assert.Contains(t, weightDates(t, comps), old)
}

// Support and Admin look at communities they do not moderate.
func TestDashboardSupportAndAdminSeeAnyCommunity(t *testing.T) {
	prefix := uniquePrefix("DashSupport")
	groupID := CreateTestGroup(t, prefix)

	for _, role := range []string{utils.SYSTEMROLE_SUPPORT, utils.SYSTEMROLE_ADMIN} {
		userID := CreateTestUser(t, prefix+"_"+role, role)
		_, token := CreateTestSession(t, userID)

		code, comps := getDashboardComponents(t, fmt.Sprintf("components=RecentCounts,PopularPosts,Donations&group=%d&jwt=%s", groupID, token))
		require.Equal(t, 200, code)
		for _, comp := range []string{"RecentCounts", "PopularPosts", "Donations"} {
			assert.NotNil(t, comps[comp], "%s sees %s", role, comp)
		}
	}
}

// When too many visitors ask at once, one of them is told to try again. That is not an answer: it is
// not kept for the next person, and a moderator is neither held up by it nor given it.
func TestDashboardBusyIsNotAnEmptyAnswer(t *testing.T) {
	groupID, _, modToken := createModDashboardFixtures(t, uniquePrefix("DashBusy"))
	day := time.Now().AddDate(0, -2, 0).Format("2006-01-02")
	seedWeight(t, groupID, day)
	q := fmt.Sprintf("components=Weight&group=%d&start=2020-01-01", groupID)

	letGo := dashboard.HoldPublicSlotsForTest(50 * time.Millisecond)
	released := false
	defer func() {
		if !released {
			letGo()
		}
	}()

	code, _ := getDashboardComponents(t, q)
	assert.Equal(t, 503, code, "a visitor is told it is busy")

	code, comps := getDashboardComponents(t, q+"&jwt="+modToken)
	require.Equal(t, 200, code)
	assert.Equal(t, []string{day}, weightDates(t, comps), "a moderator gets the figures")

	letGo()
	released = true
	code, comps = getDashboardComponents(t, q)
	require.Equal(t, 200, code)
	assert.Equal(t, []string{day}, weightDates(t, comps), "and so does the next visitor")
}

// The load balancer gives a whole request 50 seconds, so a visitor's components share one wait
// rather than having one each.
func TestDashboardVisitorComponentsShareOneWait(t *testing.T) {
	groupID, _, modToken := createModDashboardFixtures(t, uniquePrefix("DashWait"))
	seedWeight(t, groupID, time.Now().AddDate(0, -2, 0).Format("2006-01-02"))
	defer dashboard.SetPublicRequestWaitForTest(150 * time.Millisecond)()
	defer dashboard.SetComponentHookForTest(func(string) { time.Sleep(90 * time.Millisecond) })()
	q := fmt.Sprintf("components=Weight,Outcomes,ApprovedMemberCount&group=%d&start=2020-01-01", groupID)

	code, _ := getDashboardComponents(t, q)
	assert.Equal(t, 503, code, "the third component finds no time left")

	code, comps := getDashboardComponents(t, q+"&jwt="+modToken)
	assert.Equal(t, 200, code, "a moderator is not held to it")
	assert.Len(t, comps, 3)
}

func TestDashboardPublicStatsPageStillGetsItsFigures(t *testing.T) {
	prefix := uniquePrefix("DashPublicPage")
	db := database.DBConn
	groupID := CreateTestGroup(t, prefix)

	day := time.Now().AddDate(0, -1, 0).Format("2006-01-02")
	for _, stype := range []string{"Weight", "Outcomes", "ApprovedMemberCount", "Activity", "Replies", "ApprovedMessageCount"} {
		db.Exec("INSERT INTO stats (type, groupid, date, end, count) VALUES (?, ?, ?, ?, 4)", stype, groupID, day, day)
	}
	db.Exec("INSERT INTO stats (type, groupid, date, end, count, breakdown) VALUES ('MessageBreakdown', ?, ?, ?, 1, ?)",
		groupID, day, day, `{"Offer":3,"Wanted":2}`)
	t.Cleanup(func() { db.Exec("DELETE FROM stats WHERE groupid = ?", groupID) })

	start := time.Now().AddDate(-1, 0, 0).Format("2006-01-02")
	end := time.Now().Format("2006-01-02")
	code, comps := getDashboardComponents(t, fmt.Sprintf(
		"components=Weight,MessageBreakdown,Outcomes,ApprovedMemberCount,Activity,Replies,ApprovedMessageCount&group=%d&start=%s&end=%s",
		groupID, start, end))
	require.Equal(t, 200, code)

	for _, comp := range []string{"Weight", "Outcomes", "ApprovedMemberCount", "Activity", "Replies", "ApprovedMessageCount"} {
		arr, ok := comps[comp].([]interface{})
		require.True(t, ok, comp)
		assert.Len(t, arr, 1, comp)
	}
	mb := comps["MessageBreakdown"].(map[string]interface{})
	assert.Equal(t, float64(3), mb["Offer"])
	assert.Equal(t, float64(2), mb["Wanted"])
}
