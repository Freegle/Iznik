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

func TestGetDashboardLegacy(t *testing.T) {
	prefix := uniquePrefix("Dashboard")
	_, token := CreateFullTestUser(t, prefix)

	req := httptest.NewRequest("GET", fmt.Sprintf("/api/dashboard?jwt=%s", token), nil)
	resp, _ := getApp().Test(req)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json2.Unmarshal(rsp(resp), &result)
	assert.Equal(t, float64(0), result["ret"])
	assert.Contains(t, result, "dashboard")
	assert.Contains(t, result, "start")
	assert.Contains(t, result, "end")
}

func TestGetDashboardComponents(t *testing.T) {
	prefix := uniquePrefix("DashComp")
	_, token := CreateFullTestUser(t, prefix)

	req := httptest.NewRequest("GET", fmt.Sprintf("/api/dashboard?components=RecentCounts,PopularPosts&jwt=%s", token), nil)
	resp, _ := getApp().Test(req)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json2.Unmarshal(rsp(resp), &result)
	assert.Equal(t, float64(0), result["ret"])
	assert.Contains(t, result, "components")

	comps := result["components"].(map[string]interface{})
	assert.Contains(t, comps, "RecentCounts")
	assert.Contains(t, comps, "PopularPosts")
}

func TestGetDashboardRecentCounts(t *testing.T) {
	prefix := uniquePrefix("DashRC")
	_, token := CreateFullTestUser(t, prefix)

	// RecentCounts is for moderators: a member gets nothing.
	req := httptest.NewRequest("GET", fmt.Sprintf("/api/dashboard?components=RecentCounts&jwt=%s", token), nil)
	resp, _ := getApp().Test(req)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json2.Unmarshal(rsp(resp), &result)

	comps := result["components"].(map[string]interface{})
	assert.Nil(t, comps["RecentCounts"])

	groupID, _, modToken := createModDashboardFixtures(t, prefix+"_m")
	req = httptest.NewRequest("GET", fmt.Sprintf("/api/dashboard?components=RecentCounts&group=%d&jwt=%s", groupID, modToken), nil)
	resp, _ = getApp().Test(req)
	assert.Equal(t, 200, resp.StatusCode)

	json2.Unmarshal(rsp(resp), &result)
	comps = result["components"].(map[string]interface{})
	rc, ok := comps["RecentCounts"].(map[string]interface{})
	require.True(t, ok)
	assert.Contains(t, rc, "newmembers")
	assert.Contains(t, rc, "newmessages")
}

func TestGetDashboardModOnlyNotMod(t *testing.T) {
	prefix := uniquePrefix("DashModOnly")
	_, token := CreateFullTestUser(t, prefix)

	// UsersPosting requires moderator - regular user should get nil.
	req := httptest.NewRequest("GET", fmt.Sprintf("/api/dashboard?components=UsersPosting&jwt=%s", token), nil)
	resp, _ := getApp().Test(req)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json2.Unmarshal(rsp(resp), &result)

	comps := result["components"].(map[string]interface{})
	assert.Nil(t, comps["UsersPosting"])
}

func TestGetDashboardTimeSeries(t *testing.T) {
	prefix := uniquePrefix("DashTS")
	_, token := CreateFullTestUser(t, prefix)

	// Activity reads from stats table - may return empty array for test groups.
	req := httptest.NewRequest("GET", fmt.Sprintf("/api/dashboard?components=Activity&jwt=%s", token), nil)
	resp, _ := getApp().Test(req)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json2.Unmarshal(rsp(resp), &result)
	assert.Equal(t, float64(0), result["ret"])

	comps := result["components"].(map[string]interface{})
	// Activity should be an array (possibly empty for test data).
	_, ok := comps["Activity"].([]interface{})
	assert.True(t, ok, "Activity should be an array")
}

// TestGetDashboardApprovedMemberCountPublic verifies that member counts are public:
// a non-moderator gets the ApprovedMemberCount time-series (not nil), while the
// genuinely mod-only ActiveUsers stays withheld. (Authority stats page #member-counts.)
func TestGetDashboardApprovedMemberCountPublic(t *testing.T) {
	prefix := uniquePrefix("DashAMC")
	_, token := CreateFullTestUser(t, prefix)

	req := httptest.NewRequest("GET", fmt.Sprintf("/api/dashboard?components=ApprovedMemberCount&jwt=%s", token), nil)
	resp, _ := getApp().Test(req)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json2.Unmarshal(rsp(resp), &result)
	assert.Equal(t, float64(0), result["ret"])

	comps := result["components"].(map[string]interface{})
	_, ok := comps["ApprovedMemberCount"].([]interface{})
	assert.True(t, ok, "ApprovedMemberCount must be a public array for non-moderators")

	// ActiveUsers must remain moderator-only (a non-mod gets nil).
	req2 := httptest.NewRequest("GET", fmt.Sprintf("/api/dashboard?components=ActiveUsers&jwt=%s", token), nil)
	resp2, _ := getApp().Test(req2)
	var result2 map[string]interface{}
	json2.Unmarshal(rsp(resp2), &result2)
	comps2 := result2["components"].(map[string]interface{})
	assert.Nil(t, comps2["ActiveUsers"], "ActiveUsers must remain moderator-only")
}

func TestGetDashboardNoAuth(t *testing.T) {
	// Without auth, should still return success but with limited data.
	req := httptest.NewRequest("GET", "/api/dashboard?components=RecentCounts", nil)
	resp, _ := getApp().Test(req)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json2.Unmarshal(rsp(resp), &result)
	assert.Equal(t, float64(0), result["ret"])
}

func TestGetDashboardDiscourseTopicsNotMod(t *testing.T) {
	prefix := uniquePrefix("DashDiscNM")
	_, token := CreateFullTestUser(t, prefix)

	// Non-moderator should get nil for DiscourseTopics.
	req := httptest.NewRequest("GET", fmt.Sprintf("/api/dashboard?components=DiscourseTopics&jwt=%s", token), nil)
	resp, _ := getApp().Test(req)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json2.Unmarshal(rsp(resp), &result)

	comps := result["components"].(map[string]interface{})
	assert.Nil(t, comps["DiscourseTopics"])
}

func TestGetDashboardDiscourseTopicsNoConfig(t *testing.T) {
	// A moderator gets nil when DISCOURSE_API/DISCOURSE_APIKEY are not set.
	prefix := uniquePrefix("DashDiscNC")
	groupID := CreateTestGroup(t, prefix)
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MODERATOR)
	_, token := CreateTestSession(t, userID)

	req := httptest.NewRequest("GET", fmt.Sprintf("/api/dashboard?components=DiscourseTopics&group=%d&jwt=%s", groupID, token), nil)
	resp, _ := getApp().Test(req)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json2.Unmarshal(rsp(resp), &result)

	comps := result["components"].(map[string]interface{})
	// Without DISCOURSE_API env var, should return nil.
	assert.Nil(t, comps["DiscourseTopics"])
}

func TestDashboardNewMessagesNoDoubleCount(t *testing.T) {
	// A message on two groups should be counted once, not twice.
	prefix := uniquePrefix("DashNoDup")
	groupA := CreateTestGroup(t, prefix+"A")
	groupB := CreateTestGroup(t, prefix+"B")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	CreateTestMembership(t, userID, groupA, utils.ROLE_MODERATOR)
	CreateTestMembership(t, userID, groupB, utils.ROLE_MODERATOR)
	_, token := CreateTestSession(t, userID)

	db := database.DBConn

	// Create a message on groupA using the helper.
	msgID := CreateTestMessage(t, userID, groupA, prefix+" Test", 55.9533, -3.1883)

	// Add the same message to groupB (multi-group).
	db.Exec("INSERT INTO messages_groups (msgid, groupid, collection, arrival, autoreposts) "+
		"VALUES (?, ?, 'Approved', NOW(), 0)", msgID, groupB)

	// Legacy dashboard with allgroups should count this message once.
	req := httptest.NewRequest("GET", fmt.Sprintf("/api/dashboard?allgroups=true&jwt=%s", token), nil)
	resp, _ := getApp().Test(req)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json2.Unmarshal(rsp(resp), &result)
	dash := result["dashboard"].(map[string]interface{})
	assert.Equal(t, float64(1), dash["newmessages"], "Multi-group message should be counted once, not twice")

	// RecentCounts component should also count once.
	req2 := httptest.NewRequest("GET", fmt.Sprintf("/api/dashboard?components=RecentCounts&allgroups=true&jwt=%s", token), nil)
	resp2, _ := getApp().Test(req2)
	assert.Equal(t, 200, resp2.StatusCode)

	var result2 map[string]interface{}
	json2.Unmarshal(rsp(resp2), &result2)
	comps := result2["components"].(map[string]interface{})
	rc := comps["RecentCounts"].(map[string]interface{})
	assert.Equal(t, float64(1), rc["newmessages"], "RecentCounts should not double-count multi-group messages")
}

// A wide date range (the admin "back to 2015" case that used to run as one 70-81s statement)
// must walk multiple bounded windows and still produce the same answers: the legacy and
// RecentCounts newmessages counts find the message, count its crosspost once, and UsersPosting
// still surfaces the poster.
func TestDashboardWideRangeBoundedWalk(t *testing.T) {
	prefix := uniquePrefix("DashWide")
	groupA := CreateTestGroup(t, prefix+"A")
	groupB := CreateTestGroup(t, prefix+"B")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	CreateTestMembership(t, userID, groupA, utils.ROLE_MODERATOR)
	CreateTestMembership(t, userID, groupB, utils.ROLE_MODERATOR)
	_, token := CreateTestSession(t, userID)

	db := database.DBConn

	msgID := CreateTestMessage(t, userID, groupA, prefix+" Test", 55.9533, -3.1883)
	// Crosspost to groupB: the windowed walk must still count this message once.
	db.Exec("INSERT INTO messages_groups (msgid, groupid, collection, arrival, autoreposts) "+
		"VALUES (?, ?, 'Approved', NOW(), 0)", msgID, groupB)

	wideRange := "start=2024-01-01&end=today"

	// Legacy dashboard.
	req := httptest.NewRequest("GET", fmt.Sprintf("/api/dashboard?allgroups=true&%s&jwt=%s", wideRange, token), nil)
	resp, _ := getApp().Test(req, 60000)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json2.Unmarshal(rsp(resp), &result)
	dash := result["dashboard"].(map[string]interface{})
	assert.Equal(t, float64(1), dash["newmessages"], "wide-range legacy count should find the message exactly once")

	// RecentCounts and UsersPosting components over the same wide range.
	req2 := httptest.NewRequest("GET", fmt.Sprintf("/api/dashboard?components=RecentCounts,UsersPosting&allgroups=true&%s&jwt=%s", wideRange, token), nil)
	resp2, _ := getApp().Test(req2, 60000)
	assert.Equal(t, 200, resp2.StatusCode)

	var result2 map[string]interface{}
	json2.Unmarshal(rsp(resp2), &result2)
	comps := result2["components"].(map[string]interface{})

	rc := comps["RecentCounts"].(map[string]interface{})
	assert.Equal(t, float64(1), rc["newmessages"], "wide-range RecentCounts should find the message exactly once")

	up, ok := comps["UsersPosting"].([]interface{})
	assert.True(t, ok, "UsersPosting should be an array for a moderator")
	found := false
	for _, u := range up {
		row := u.(map[string]interface{})
		if row["id"] == float64(userID) {
			found = true
			assert.Equal(t, float64(1), row["posts"], "crossposted message should count once for its poster")
		}
	}
	assert.True(t, found, "wide-range UsersPosting should include the poster")
}

func TestGetDashboardV2Path(t *testing.T) {
	req := httptest.NewRequest("GET", "/apiv2/dashboard", nil)
	resp, _ := getApp().Test(req)
	assert.Equal(t, 200, resp.StatusCode)
}

func TestGetDashboardHeatmap(t *testing.T) {
	prefix := uniquePrefix("DashHeat")
	_, token := CreateFullTestUser(t, prefix)

	req := httptest.NewRequest("GET", fmt.Sprintf("/api/dashboard?heatmap=true&jwt=%s", token), nil)
	resp, _ := getApp().Test(req)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json2.Unmarshal(rsp(resp), &result)
	assert.Equal(t, float64(0), result["ret"])
	assert.Contains(t, result, "heatmap")
	// Heatmap should be an array (possibly empty).
	_, ok := result["heatmap"].([]interface{})
	assert.True(t, ok, "heatmap should be an array")
}

// createModDashboardFixtures creates a moderator with a group, message,
// membership and chat data suitable for testing dashboard components.
func createModDashboardFixtures(t *testing.T, prefix string) (uint64, uint64, string) {
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	userID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MODERATOR)
	_, token := CreateTestSession(t, userID)

	// Create a message in the group so components have data.
	msgID := CreateTestMessage(t, userID, groupID, prefix+" OFFER: test item", 52.5, -1.8)

	// Approve the message so it shows in approved queries.
	db.Exec("UPDATE messages_groups SET collection = 'Approved', approvedby = ?, approvedat = NOW() WHERE msgid = ? AND groupid = ?",
		userID, msgID, groupID)

	// Create a chat reply referencing the message.
	poster := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, poster, groupID, utils.ROLE_MEMBER)
	var chatID uint64
	db.Exec("INSERT INTO chat_rooms (user1, user2, chattype) VALUES (?, ?, 'User2User')", userID, poster)
	db.Raw("SELECT LAST_INSERT_ID()").Scan(&chatID)
	db.Exec("INSERT INTO chat_messages (chatid, userid, message, type, refmsgid, date) VALUES (?, ?, 'interested', 'Interested', ?, NOW())",
		chatID, poster, msgID)
	t.Cleanup(func() {
		db.Exec("DELETE FROM chat_messages WHERE chatid = ?", chatID)
		db.Exec("DELETE FROM chat_rooms WHERE id = ?", chatID)
	})

	return groupID, userID, token
}

func TestGetDashboardUsersPosting(t *testing.T) {
	prefix := uniquePrefix("DashUP")
	groupID, _, token := createModDashboardFixtures(t, prefix)

	req := httptest.NewRequest("GET", fmt.Sprintf("/api/dashboard?components=UsersPosting&group=%d&jwt=%s", groupID, token), nil)
	resp, _ := getApp().Test(req)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json2.Unmarshal(rsp(resp), &result)
	comps := result["components"].(map[string]interface{})
	up := comps["UsersPosting"]
	assert.NotNil(t, up, "UsersPosting should not be nil for moderator")

	users, ok := up.([]interface{})
	assert.True(t, ok, "UsersPosting should be an array")
	assert.Greater(t, len(users), 0, "Should have at least one posting user")
}

func TestGetDashboardUsersReplying(t *testing.T) {
	prefix := uniquePrefix("DashUR")
	groupID, _, token := createModDashboardFixtures(t, prefix)

	req := httptest.NewRequest("GET", fmt.Sprintf("/api/dashboard?components=UsersReplying&group=%d&jwt=%s", groupID, token), nil)
	resp, _ := getApp().Test(req)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json2.Unmarshal(rsp(resp), &result)
	comps := result["components"].(map[string]interface{})
	ur := comps["UsersReplying"]
	assert.NotNil(t, ur, "UsersReplying should not be nil for moderator")

	users, ok := ur.([]interface{})
	assert.True(t, ok, "UsersReplying should be an array")
	assert.Greater(t, len(users), 0, "Should have at least one replying user")
}

// A reply counts once, however many of the selected communities the post reached. Rippling puts
// a post on several communities, and counting a reply once per community inflated Freeglers
// Replying about sevenfold across all communities (#2104).
func TestGetDashboardUsersReplyingCountsAReplyOnceAcrossCommunities(t *testing.T) {
	prefix := uniquePrefix("DashUROnce")
	db := database.DBConn

	groupA := CreateTestGroup(t, prefix+"A")
	groupB := CreateTestGroup(t, prefix+"B")
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupA, utils.ROLE_MODERATOR)
	CreateTestMembership(t, modID, groupB, utils.ROLE_MODERATOR)
	_, token := CreateTestSession(t, modID)

	// One post on both communities. Checked, because with the post on one community the old
	// count was 1 as well and the test would prove nothing.
	msgID := CreateTestMessage(t, modID, groupA, prefix+" OFFER: test item", 52.5, -1.8)
	insert := db.Exec("INSERT INTO messages_groups (msgid, groupid, collection, arrival, autoreposts) "+
		"VALUES (?, ?, 'Approved', NOW(), 0)", msgID, groupB)
	assert.NoError(t, insert.Error)
	var onCommunities int64
	db.Raw("SELECT COUNT(*) FROM messages_groups WHERE msgid = ? AND groupid IN (?, ?)", msgID, groupA, groupB).Scan(&onCommunities)
	assert.Equal(t, int64(2), onCommunities, "the post is on both communities")

	// One reply to it.
	replier := CreateTestUser(t, prefix+"_replier", utils.SYSTEMROLE_USER)
	// The room is looked up by its two members rather than by LAST_INSERT_ID(), which a pooled
	// connection can answer for another test's insert.
	var chatID uint64
	db.Exec("INSERT INTO chat_rooms (user1, user2, chattype) VALUES (?, ?, 'User2User')", modID, replier)
	db.Raw("SELECT id FROM chat_rooms WHERE user1 = ? AND user2 = ?", modID, replier).Scan(&chatID)
	if !assert.NotZero(t, chatID) {
		return
	}
	db.Exec("INSERT INTO chat_messages (chatid, userid, message, type, refmsgid, date) VALUES (?, ?, 'interested', 'Interested', ?, NOW())",
		chatID, replier, msgID)
	t.Cleanup(func() {
		db.Exec("DELETE FROM chat_messages WHERE chatid = ?", chatID)
		db.Exec("DELETE FROM chat_rooms WHERE id = ?", chatID)
	})

	req := httptest.NewRequest("GET", fmt.Sprintf("/api/dashboard?components=UsersReplying&allgroups=true&jwt=%s", token), nil)
	resp, _ := getApp().Test(req)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json2.Unmarshal(rsp(resp), &result)
	users, ok := result["components"].(map[string]interface{})["UsersReplying"].([]interface{})
	if assert.True(t, ok, "UsersReplying should be an array") && assert.Len(t, users, 1) {
		user := users[0].(map[string]interface{})
		assert.Equal(t, float64(replier), user["id"])
		assert.Equal(t, float64(1), user["replies"], "one reply, on a post both communities had")
	}
}

func TestGetDashboardModeratorsActive(t *testing.T) {
	prefix := uniquePrefix("DashMA")
	groupID, _, token := createModDashboardFixtures(t, prefix)

	req := httptest.NewRequest("GET", fmt.Sprintf("/api/dashboard?components=ModeratorsActive&group=%d&jwt=%s", groupID, token), nil)
	resp, _ := getApp().Test(req)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json2.Unmarshal(rsp(resp), &result)
	comps := result["components"].(map[string]interface{})
	ma := comps["ModeratorsActive"]
	assert.NotNil(t, ma, "ModeratorsActive should not be nil for moderator")

	mods, ok := ma.([]interface{})
	assert.True(t, ok, "ModeratorsActive should be an array")
	// The moderator approved a message, so should appear.
	assert.Greater(t, len(mods), 0, "Should have at least one active moderator")
}

func TestGetDashboardMessageBreakdown(t *testing.T) {
	prefix := uniquePrefix("DashMB")
	db := database.DBConn
	groupID, _, token := createModDashboardFixtures(t, prefix)

	// Insert a stats row for MessageBreakdown.
	today := time.Now().Format("2006-01-02")
	db.Exec("INSERT INTO stats (type, groupid, date, end, count, breakdown) VALUES ('MessageBreakdown', ?, ?, ?, 1, ?)",
		groupID, today, today, `{"Offer":3,"Wanted":1}`)
	t.Cleanup(func() {
		db.Exec("DELETE FROM stats WHERE type = 'MessageBreakdown' AND groupid = ?", groupID)
	})

	req := httptest.NewRequest("GET", fmt.Sprintf("/api/dashboard?components=MessageBreakdown&group=%d&jwt=%s", groupID, token), nil)
	resp, _ := getApp().Test(req)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json2.Unmarshal(rsp(resp), &result)
	comps := result["components"].(map[string]interface{})
	mb := comps["MessageBreakdown"].(map[string]interface{})
	assert.Equal(t, float64(3), mb["Offer"])
	assert.Equal(t, float64(1), mb["Wanted"])
}

func TestGetDashboardDonations(t *testing.T) {
	prefix := uniquePrefix("DashDon")
	db := database.DBConn
	groupID, userID, token := createModDashboardFixtures(t, prefix)

	// Insert a test donation.
	db.Exec("INSERT INTO users_donations (userid, Payer, PayerDisplayName, GrossAmount, timestamp, TransactionID) VALUES (?, ?, ?, 5.00, NOW(), ?)",
		userID, prefix+"@test.com", prefix+" Donor", prefix+"_txn")
	t.Cleanup(func() {
		db.Exec("DELETE FROM users_donations WHERE TransactionID = ?", prefix+"_txn")
	})

	req := httptest.NewRequest("GET", fmt.Sprintf("/api/dashboard?components=Donations&group=%d&jwt=%s", groupID, token), nil)
	resp, _ := getApp().Test(req)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json2.Unmarshal(rsp(resp), &result)
	comps := result["components"].(map[string]interface{})
	don, ok := comps["Donations"].([]interface{})
	assert.True(t, ok, "Donations should be an array")
	assert.Greater(t, len(don), 0, "Should have at least one donation row")
}

func TestGetDashboardDonationsSystemwide(t *testing.T) {
	prefix := uniquePrefix("DashDonSW")
	db := database.DBConn
	_, userID, token := createModDashboardFixtures(t, prefix)

	// Insert a donation for systemwide query using the test user (FK constraint).
	db.Exec("INSERT INTO users_donations (userid, Payer, PayerDisplayName, GrossAmount, timestamp, TransactionID) VALUES (?, ?, ?, 10.00, NOW(), ?)",
		userID, prefix+"@test.com", prefix+" Donor", prefix+"_txn_sw")
	t.Cleanup(func() {
		db.Exec("DELETE FROM users_donations WHERE TransactionID = ?", prefix+"_txn_sw")
	})

	req := httptest.NewRequest("GET", fmt.Sprintf("/api/dashboard?components=Donations&systemwide=true&jwt=%s", token), nil)
	resp, _ := getApp().Test(req)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json2.Unmarshal(rsp(resp), &result)
	comps := result["components"].(map[string]interface{})
	don, ok := comps["Donations"].([]interface{})
	assert.True(t, ok, "Donations should be an array")
	assert.Greater(t, len(don), 0, "Should have at least one donation row systemwide")
}

func TestGetDashboardHappiness(t *testing.T) {
	prefix := uniquePrefix("DashHappy")
	db := database.DBConn
	groupID, _, token := createModDashboardFixtures(t, prefix)

	// Get the message ID from the fixture.
	var msgID uint64
	db.Raw("SELECT msgid FROM messages_groups WHERE groupid = ? LIMIT 1", groupID).Scan(&msgID)

	// Insert a happiness outcome.
	db.Exec("INSERT INTO messages_outcomes (msgid, outcome, happiness, timestamp) VALUES (?, 'Taken', 'Happy', NOW())", msgID)
	t.Cleanup(func() {
		db.Exec("DELETE FROM messages_outcomes WHERE msgid = ?", msgID)
	})

	req := httptest.NewRequest("GET", fmt.Sprintf("/api/dashboard?components=Happiness&group=%d&jwt=%s", groupID, token), nil)
	resp, _ := getApp().Test(req)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json2.Unmarshal(rsp(resp), &result)
	comps := result["components"].(map[string]interface{})
	happy, ok := comps["Happiness"].([]interface{})
	assert.True(t, ok, "Happiness should be an array")
	assert.Greater(t, len(happy), 0, "Should have at least one happiness entry")
}

// A rating is one member's view of how their post went, so it counts ONCE however many
// groups the post is on. The query this replaced counted join rows against
// messages_groups, so a post that had rippled outwards had its rating counted again for
// every group it reached - measured at more than four times the real total on
// production.
func TestGetDashboardHappinessCountsOneVotePerRating(t *testing.T) {
	prefix := uniquePrefix("DashHappyOneVote")
	db := database.DBConn
	groupID, userID, token := createModDashboardFixtures(t, prefix)

	var msgID uint64
	db.Raw("SELECT msgid FROM messages_groups WHERE groupid = ? LIMIT 1", groupID).Scan(&msgID)

	// The same post also sits on a second group the moderator runs, and has rippled
	// into a third. Neither may make the one rating count again.
	groupB := CreateTestGroup(t, prefix+"B")
	CreateTestMembership(t, userID, groupB, utils.ROLE_MODERATOR)
	groupC := CreateTestGroup(t, prefix+"C")
	CreateTestMembership(t, userID, groupC, utils.ROLE_MODERATOR)

	db.Exec("INSERT INTO messages_groups (msgid, groupid, collection, arrival, autoreposts, rippled_in) "+
		"VALUES (?, ?, 'Approved', NOW(), 0, 0)", msgID, groupB)
	db.Exec("INSERT INTO messages_groups (msgid, groupid, collection, arrival, autoreposts, rippled_in) "+
		"VALUES (?, ?, 'Approved', NOW(), 0, 1)", msgID, groupC)

	db.Exec("INSERT INTO messages_outcomes (msgid, outcome, happiness, timestamp) VALUES (?, 'Taken', 'Happy', NOW())", msgID)

	t.Cleanup(func() {
		db.Exec("DELETE FROM messages_outcomes WHERE msgid = ?", msgID)
		db.Exec("DELETE FROM messages_groups WHERE msgid = ? AND groupid IN (?, ?)", msgID, groupB, groupC)
	})

	req := httptest.NewRequest("GET", fmt.Sprintf("/api/dashboard?components=Happiness&allgroups=true&jwt=%s", token), nil)
	resp, _ := getApp().Test(req)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json2.Unmarshal(rsp(resp), &result)
	comps := result["components"].(map[string]interface{})
	rows, ok := comps["Happiness"].([]interface{})
	assert.True(t, ok, "Happiness should be an array")

	counts := map[string]float64{}
	for _, r := range rows {
		row := r.(map[string]interface{})
		counts[row["happiness"].(string)] = row["count"].(float64)
	}

	assert.Equal(t, float64(1), counts["Happy"],
		"one rating on a post spanning three groups is still one vote")
}

func TestGetDashboardPopularPostsWithGroup(t *testing.T) {
	prefix := uniquePrefix("DashPP")
	groupID, _, token := createModDashboardFixtures(t, prefix)

	req := httptest.NewRequest("GET", fmt.Sprintf("/api/dashboard?components=PopularPosts&group=%d&jwt=%s", groupID, token), nil)
	resp, _ := getApp().Test(req)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json2.Unmarshal(rsp(resp), &result)
	comps := result["components"].(map[string]interface{})
	pp, ok := comps["PopularPosts"].([]interface{})
	assert.True(t, ok, "PopularPosts should be an array")
	// Should have the test message.
	assert.Greater(t, len(pp), 0, "Should have at least one popular post")
}

// TestGetDashboardPopularPostsNoDuplicateAcrossRippledGroups verifies that a post
// which has been rippled into several of a moderator's groups is shown ONCE in the
// Popular Posts list, not once per group it reached. Rippling-out adds a
// messages_groups row (rippled_in=1) per group a post ripples to; without a
// rippled_in filter / dedup the allgroups query returns one identical row per group.
func TestGetDashboardPopularPostsNoDuplicateAcrossRippledGroups(t *testing.T) {
	prefix := uniquePrefix("DashPPDup")
	db := database.DBConn

	groupA := CreateTestGroup(t, prefix+"A")
	groupB := CreateTestGroup(t, prefix+"B")
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupA, utils.ROLE_MODERATOR)
	CreateTestMembership(t, modID, groupB, utils.ROLE_MODERATOR)
	_, token := CreateTestSession(t, modID)

	// Native post on groupA (origin row, rippled_in defaults to 0).
	msgID := CreateTestMessage(t, modID, groupA, prefix+" OFFER: rippled item", 52.5, -1.8)

	// Ripple the SAME post into groupB — an Approved copy marked rippled_in = 1.
	db.Exec("INSERT INTO messages_groups (msgid, groupid, collection, arrival, autoreposts, rippled_in) "+
		"VALUES (?, ?, 'Approved', NOW(), 0, 1)", msgID, groupB)

	// Give it a couple of views so it ranks.
	viewer1 := CreateTestUser(t, prefix+"_v1", utils.SYSTEMROLE_USER)
	viewer2 := CreateTestUser(t, prefix+"_v2", utils.SYSTEMROLE_USER)
	db.Exec("INSERT INTO messages_likes (msgid, userid, type) VALUES (?, ?, 'View')", msgID, viewer1)
	db.Exec("INSERT INTO messages_likes (msgid, userid, type) VALUES (?, ?, 'View')", msgID, viewer2)
	t.Cleanup(func() {
		db.Exec("DELETE FROM messages_likes WHERE msgid = ?", msgID)
		db.Exec("DELETE FROM messages_groups WHERE msgid = ? AND groupid = ?", msgID, groupB)
	})

	req := httptest.NewRequest("GET", fmt.Sprintf("/api/dashboard?components=PopularPosts&allgroups=true&jwt=%s", token), nil)
	resp, _ := getApp().Test(req)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json2.Unmarshal(rsp(resp), &result)
	comps := result["components"].(map[string]interface{})
	pp, ok := comps["PopularPosts"].([]interface{})
	assert.True(t, ok, "PopularPosts should be an array")

	occurrences := 0
	for _, row := range pp {
		post := row.(map[string]interface{})
		if uint64(post["id"].(float64)) == msgID {
			occurrences++
		}
	}
	assert.Equal(t, 1, occurrences, "A rippled post must appear once, not once per group it reached")
}

// TestGetDashboardPopularPostsExcludesRippledIn verifies that a post which only
// rippled INTO a group (it is not native to it) is not listed among that group's
// Popular Posts. Popular Posts on a group means that group's own posts, matching the
// per-group native-only semantics used elsewhere (stats, IP-abuse, edit queue).
func TestGetDashboardPopularPostsExcludesRippledIn(t *testing.T) {
	prefix := uniquePrefix("DashPPRin")
	db := database.DBConn

	origin := CreateTestGroup(t, prefix+"Origin")
	rippledTo := CreateTestGroup(t, prefix+"RippledTo")
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, rippledTo, utils.ROLE_MODERATOR)
	_, token := CreateTestSession(t, modID)

	// Native post on the origin group (mod does not moderate it).
	msgID := CreateTestMessage(t, posterID, origin, prefix+" OFFER: not mine", 52.5, -1.8)

	// The post ripples INTO rippledTo — an Approved copy marked rippled_in = 1.
	db.Exec("INSERT INTO messages_groups (msgid, groupid, collection, arrival, autoreposts, rippled_in) "+
		"VALUES (?, ?, 'Approved', NOW(), 0, 1)", msgID, rippledTo)

	viewer := CreateTestUser(t, prefix+"_v", utils.SYSTEMROLE_USER)
	db.Exec("INSERT INTO messages_likes (msgid, userid, type) VALUES (?, ?, 'View')", msgID, viewer)
	t.Cleanup(func() {
		db.Exec("DELETE FROM messages_likes WHERE msgid = ?", msgID)
		db.Exec("DELETE FROM messages_groups WHERE msgid = ? AND groupid = ?", msgID, rippledTo)
	})

	// Dashboard for rippledTo only — the rippled-in copy must not be listed.
	req := httptest.NewRequest("GET", fmt.Sprintf("/api/dashboard?components=PopularPosts&group=%d&jwt=%s", rippledTo, token), nil)
	resp, _ := getApp().Test(req)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json2.Unmarshal(rsp(resp), &result)
	comps := result["components"].(map[string]interface{})
	pp, ok := comps["PopularPosts"].([]interface{})
	assert.True(t, ok, "PopularPosts should be an array")

	for _, row := range pp {
		post := row.(map[string]interface{})
		assert.NotEqual(t, msgID, uint64(post["id"].(float64)),
			"A post only rippled into the group must not be shown as its own popular post")
	}
}

func TestGetDashboardPopularPostsSystemwide(t *testing.T) {
	prefix := uniquePrefix("DashPPSW")
	_, _, token := createModDashboardFixtures(t, prefix)

	req := httptest.NewRequest("GET", fmt.Sprintf("/api/dashboard?components=PopularPosts&systemwide=true&jwt=%s", token), nil)
	resp, _ := getApp().Test(req)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json2.Unmarshal(rsp(resp), &result)
	comps := result["components"].(map[string]interface{})
	_, ok := comps["PopularPosts"].([]interface{})
	assert.True(t, ok, "PopularPosts should be an array")
}

func TestGetDashboardMultipleTimeSeriesComponents(t *testing.T) {
	prefix := uniquePrefix("DashMTS")
	db := database.DBConn
	groupID, _, token := createModDashboardFixtures(t, prefix)

	// Insert stats rows for several time series types.
	today := time.Now().Format("2006-01-02")
	for _, stype := range []string{"Activity", "Replies", "Weight", "Outcomes"} {
		db.Exec("INSERT INTO stats (type, groupid, date, end, count) VALUES (?, ?, ?, ?, 5)",
			stype, groupID, today, today)
	}
	t.Cleanup(func() {
		db.Exec("DELETE FROM stats WHERE groupid = ?", groupID)
	})

	req := httptest.NewRequest("GET", fmt.Sprintf("/api/dashboard?components=Activity,Replies,Weight,Outcomes&group=%d&jwt=%s", groupID, token), nil)
	resp, _ := getApp().Test(req)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json2.Unmarshal(rsp(resp), &result)
	comps := result["components"].(map[string]interface{})

	for _, comp := range []string{"Activity", "Replies", "Weight", "Outcomes"} {
		arr, ok := comps[comp].([]interface{})
		assert.True(t, ok, comp+" should be an array")
		assert.Greater(t, len(arr), 0, comp+" should have at least one entry")
		entry := arr[0].(map[string]interface{})
		assert.Contains(t, entry["date"], today, comp+" date should contain today")
		assert.Equal(t, float64(5), entry["count"])
	}
}

func TestGetDashboardComponentsArrayStyle(t *testing.T) {
	prefix := uniquePrefix("DashArr")
	_, token := CreateFullTestUser(t, prefix)

	// Test the components[]=X&components[]=Y query style.
	req := httptest.NewRequest("GET", fmt.Sprintf("/api/dashboard?components[]=RecentCounts&components[]=PopularPosts&jwt=%s", token), nil)
	resp, _ := getApp().Test(req)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json2.Unmarshal(rsp(resp), &result)
	comps := result["components"].(map[string]interface{})
	assert.Contains(t, comps, "RecentCounts")
	assert.Contains(t, comps, "PopularPosts")
}

func TestGetDashboardParseRelativeDate(t *testing.T) {
	prefix := uniquePrefix("DashPRD")
	_, token := CreateFullTestUser(t, prefix)

	// Test various date formats — URL-encode spaces.
	for _, dateStr := range []string{"today", "7+days+ago", "90+days+ago", "1+year+ago", "2026-01-01"} {
		req := httptest.NewRequest("GET", fmt.Sprintf("/api/dashboard?start=%s&jwt=%s", dateStr, token), nil)
		resp, _ := getApp().Test(req)
		assert.Equal(t, 200, resp.StatusCode, "Should handle start=%s", dateStr)
	}
}

func TestGetDashboardLegacyWithGroup(t *testing.T) {
	prefix := uniquePrefix("DashLG")
	groupID, _, token := createModDashboardFixtures(t, prefix)

	req := httptest.NewRequest("GET", fmt.Sprintf("/api/dashboard?group=%d&jwt=%s", groupID, token), nil)
	resp, _ := getApp().Test(req)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json2.Unmarshal(rsp(resp), &result)
	dash := result["dashboard"].(map[string]interface{})
	// Should have counts (may be 0 or more).
	assert.Contains(t, dash, "newmembers")
	assert.Contains(t, dash, "newmessages")
}

func TestGetDashboardUnknownComponent(t *testing.T) {
	prefix := uniquePrefix("DashUnk")
	_, token := CreateFullTestUser(t, prefix)

	req := httptest.NewRequest("GET", fmt.Sprintf("/api/dashboard?components=NonExistent&jwt=%s", token), nil)
	resp, _ := getApp().Test(req)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json2.Unmarshal(rsp(resp), &result)
	comps := result["components"].(map[string]interface{})
	assert.Nil(t, comps["NonExistent"])
}

// The active volunteers list is one row per person, most recent first, however many
// communities they moderate. It was one row per membership in whatever order the scan
// returned, so a moderator of several communities appeared once per community with a
// different time on each, and the ten rows the page shows first were arbitrary.
func TestGetDashboardModeratorsActiveOnePerModeratorMostRecentFirst(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("DashMAOrder")
	groupA := CreateTestGroup(t, prefix+"_a")
	groupB := CreateTestGroup(t, prefix+"_b")

	// The viewer moderates both, so allgroups=true spans A and B. They approved nothing.
	viewer := CreateTestUser(t, prefix+"_viewer", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, viewer, groupA, utils.ROLE_MODERATOR)
	CreateTestMembership(t, viewer, groupB, utils.ROLE_MODERATOR)
	_, token := CreateTestSession(t, viewer)

	// Moderates both: last approved ten days ago in A and an hour ago in B.
	twoGroups := CreateTestUser(t, prefix+"_two", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, twoGroups, groupA, utils.ROLE_MODERATOR)
	CreateTestMembership(t, twoGroups, groupB, utils.ROLE_MODERATOR)

	// Moderates A only: last approved five days ago.
	oneGroup := CreateTestUser(t, prefix+"_one", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, oneGroup, groupA, utils.ROLE_MODERATOR)

	approve := func(mod, group uint64, hoursAgo int, subject string) {
		msg := CreateTestMessage(t, mod, group, subject, 52.5, -1.8)
		db.Exec("UPDATE messages_groups SET collection = 'Approved', approvedby = ?, approvedat = NOW(), arrival = DATE_SUB(NOW(), INTERVAL ? HOUR) WHERE msgid = ? AND groupid = ?",
			mod, hoursAgo, msg, group)
	}
	approve(twoGroups, groupA, 10*24, prefix+" OFFER: ten days ago in A")
	approve(twoGroups, groupB, 1, prefix+" OFFER: an hour ago in B")
	approve(oneGroup, groupA, 5*24, prefix+" OFFER: five days ago in A")

	req := httptest.NewRequest("GET", fmt.Sprintf("/api/dashboard?components=ModeratorsActive&allgroups=true&jwt=%s", token), nil)
	resp, _ := getApp().Test(req)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json2.Unmarshal(rsp(resp), &result)
	mods, ok := result["components"].(map[string]interface{})["ModeratorsActive"].([]interface{})
	assert.True(t, ok, "ModeratorsActive should be an array")

	ids := []uint64{}
	for _, m := range mods {
		ids = append(ids, uint64(m.(map[string]interface{})["id"].(float64)))
	}
	assert.Equal(t, []uint64{twoGroups, oneGroup}, ids, "one row per moderator, most recent first, nobody who approved nothing")

	if len(mods) == 2 {
		first := mods[0].(map[string]interface{})["lastactive"].(string)
		second := mods[1].(map[string]interface{})["lastactive"].(string)
		assert.Greater(t, first, second, "the time shown is the most recent across their communities")
	}
}

// popularPostsSystemwide asks for the network-wide Popular Posts from startDaysAgo to today. Each
// test passes a different start so it is not served another test's cached answer.
func popularPostsSystemwide(t *testing.T, token string, startDaysAgo int) map[uint64]int {
	start := time.Now().AddDate(0, 0, -startDaysAgo).Format("2006-01-02")
	req := httptest.NewRequest("GET", fmt.Sprintf("/api/dashboard?components=PopularPosts&systemwide=true&start=%s&end=today&jwt=%s", start, token), nil)
	resp, _ := getApp().Test(req, 60000)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json2.Unmarshal(rsp(resp), &result)
	pp, ok := result["components"].(map[string]interface{})["PopularPosts"].([]interface{})
	assert.True(t, ok, "PopularPosts should be an array")

	views := map[uint64]int{}
	for _, row := range pp {
		post := row.(map[string]interface{})
		views[uint64(post["id"].(float64))] = int(post["views"].(float64))
	}
	return views
}

func storeViewCount(t *testing.T, msgID uint64, arrivalDaysAgo int, views int, countedDaysAgo int) {
	db := database.DBConn
	db.Table("messages_viewcounts").Create(map[string]interface{}{
		"msgid":      msgID,
		"arrival":    time.Now().AddDate(0, 0, -arrivalDaysAgo),
		"views":      views,
		"counted_at": time.Now().AddDate(0, 0, -countedDaysAgo),
	})
	t.Cleanup(func() { db.Table("messages_viewcounts").Where("msgid = ?", msgID).Delete(nil) })
}

func setArrival(msgID uint64, daysAgo int) {
	database.DBConn.Table("messages").Where("id = ?", msgID).Update("arrival", time.Now().AddDate(0, 0, -daysAgo))
}

// The network-wide list reads the counts messages:count-views stored, rather than counting
// tens of millions of messages_likes rows live (Sentry 7821578277), and drops a stored post that
// has since been deleted.
func TestGetDashboardPopularPostsSystemwideReadsStoredCounts(t *testing.T) {
	prefix := uniquePrefix("DashPPStored")
	groupID, modID, token := createModDashboardFixtures(t, prefix)

	stored := CreateTestMessage(t, modID, groupID, prefix+" OFFER: counted overnight", 52.5, -1.8)
	setArrival(stored, 5)
	storeViewCount(t, stored, 5, 2000000000, 0)

	deleted := CreateTestMessage(t, modID, groupID, prefix+" OFFER: deleted since", 52.5, -1.8)
	setArrival(deleted, 5)
	storeViewCount(t, deleted, 5, 2100000000, 0)
	database.DBConn.Table("messages").Where("id = ?", deleted).Update("deleted", time.Now())

	views := popularPostsSystemwide(t, token, 20)
	assert.Equal(t, 2000000000, views[stored], "the stored count is used for a post counted overnight")
	assert.NotContains(t, views, deleted, "a post deleted since it was counted is not listed")
}

// Posts that arrived on or after the day the batch last ran are counted live, so a stored count
// for one of them is not used.
func TestGetDashboardPopularPostsSystemwideCountsSinceTheLastRunLive(t *testing.T) {
	prefix := uniquePrefix("DashPPTail")
	groupID, modID, token := createModDashboardFixtures(t, prefix)
	db := database.DBConn

	// The batch last ran two days ago and covered up to then.
	older := CreateTestMessage(t, modID, groupID, prefix+" OFFER: older", 52.5, -1.8)
	setArrival(older, 6)
	storeViewCount(t, older, 6, 1, 2)

	// A post from yesterday with three real views and a stale stored count that must be ignored.
	recent := CreateTestMessage(t, modID, groupID, prefix+" OFFER: since the run", 52.5, -1.8)
	setArrival(recent, 1)
	storeViewCount(t, recent, 1, 2000000000, 2)
	for i := 0; i < 3; i++ {
		viewer := CreateTestUser(t, fmt.Sprintf("%s_v%d", prefix, i), utils.SYSTEMROLE_USER)
		db.Table("messages_likes").Create(map[string]interface{}{"msgid": recent, "userid": viewer, "type": "View"})
	}
	t.Cleanup(func() { db.Table("messages_likes").Where("msgid = ?", recent).Delete(nil) })

	views := popularPostsSystemwide(t, token, 21)
	assert.Equal(t, 3, views[recent], "a post since the last run is counted live, not read from the stored row")
}
