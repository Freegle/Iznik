package test

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"testing"

	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/utils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A reply held with two photos has three rows, one for the reply and one for each photo, so that the photos are
// withheld and released with it. The summary counts the reply once.
func TestRipplingMetricsHeldReplyWithPhotosCountsOnce(t *testing.T) {
	prefix := uniquePrefix("rippleheldphoto")
	adminID := CreateTestUser(t, prefix+"_admin", utils.SYSTEMROLE_SUPPORT)
	_, token := CreateTestSession(t, adminID)
	db := database.DBConn

	heldCount := func() float64 {
		resp, _ := getApp().Test(httptest.NewRequest("GET", fmt.Sprintf("/api/rippling/metrics?jwt=%s", token), nil))
		assert.Equal(t, 200, resp.StatusCode)
		var result map[string]interface{}
		json.Unmarshal(rsp(resp), &result)
		rows, _ := result["held_reply_summary"].([]interface{})
		for _, row := range rows {
			if m, ok := row.(map[string]interface{}); ok && m["status"].(string) == "held" {
				return m["count"].(float64)
			}
		}
		return 0
	}

	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	replierID := CreateTestUser(t, prefix+"_replier", utils.SYSTEMROLE_USER)
	msgID := CreateTestMessage(t, posterID, "OFFER: held photo count test", 51.5, -0.1)
	chatID := CreateTestChatRoom(t, replierID, &posterID, "User2User")
	makeChatMsg := func(msgType string) uint64 {
		db.Exec("INSERT INTO chat_messages (chatid, userid, message, type, date, reviewrequired, processingrequired, processingsuccessful) "+
			"VALUES (?, ?, 'held', ?, NOW(), 0, 0, 1)", chatID, replierID, msgType)
		var id uint64
		db.Raw("SELECT id FROM chat_messages WHERE chatid = ? ORDER BY id DESC LIMIT 1", chatID).Scan(&id)
		return id
	}
	reply, photo1, photo2 := makeChatMsg("Interested"), makeChatMsg("Image"), makeChatMsg("Image")
	defer db.Exec("DELETE FROM chat_messages WHERE id IN (?, ?, ?)", reply, photo1, photo2)

	before := heldCount()

	db.Exec("INSERT INTO rippling_held_replies (chatid, chatmsgid, msgid, replieruserid, status) VALUES "+
		"(?, ?, ?, ?, 'held'), (?, ?, ?, ?, 'held'), (?, ?, ?, ?, 'held')",
		chatID, reply, msgID, replierID,
		chatID, photo1, msgID, replierID,
		chatID, photo2, msgID, replierID)
	defer db.Exec("DELETE FROM rippling_held_replies WHERE chatmsgid IN (?, ?, ?)", reply, photo1, photo2)

	assert.Equal(t, before+1, heldCount(), "a reply with two photos is one held reply")
}

// holdReplyWithTwoPhotos files a held reply on msgID with two photos, each with its own chat message and held row, and
// returns the three chat message ids. The held rows are backdated so they sit inside every window the reports read.
func holdReplyWithTwoPhotos(t *testing.T, msgID, posterID, replierID uint64, source string) []uint64 {
	t.Helper()
	db := database.DBConn

	chatID := CreateTestChatRoom(t, replierID, &posterID, "User2User")
	ids := []uint64{replyInRoom(t, chatID, msgID, replierID, heldMinutesAgo)}
	for i := 0; i < 2; i++ {
		db.Exec("INSERT INTO chat_messages (chatid, userid, message, type, date, reviewrequired, processingrequired, processingsuccessful) "+
			"VALUES (?, ?, 'photo', 'Image', NOW() - INTERVAL ? MINUTE, 0, 0, 1)", chatID, replierID, heldMinutesAgo)
		var id uint64
		db.Raw("SELECT id FROM chat_messages WHERE chatid = ? ORDER BY id DESC LIMIT 1", chatID).Scan(&id)
		ids = append(ids, id)
	}

	for _, id := range ids {
		res := db.Exec("INSERT INTO rippling_held_replies (chatid, chatmsgid, msgid, replieruserid, source, status, created_at) "+
			"VALUES (?, ?, ?, ?, ?, 'held', NOW() - INTERVAL ? MINUTE)", chatID, id, msgID, replierID, source, heldMinutesAgo)
		require.NoError(t, res.Error)
	}
	t.Cleanup(func() {
		db.Exec("DELETE FROM rippling_held_replies WHERE msgid = ?", msgID)
		db.Exec("DELETE FROM chat_messages WHERE id IN (?, ?, ?)", ids[0], ids[1], ids[2])
	})

	return ids
}

// The density report counts a held reply with two photos once.
func TestRipplingDensityHeldReplyWithPhotosCountsOnce(t *testing.T) {
	prefix := uniquePrefix("densityphoto")
	adminID := CreateTestUser(t, prefix+"_admin", utils.SYSTEMROLE_SUPPORT)
	_, token := CreateTestSession(t, adminID)
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	replierID := CreateTestUser(t, prefix+"_replier", utils.SYSTEMROLE_USER)
	msgID := CreateTestMessage(t, posterID, prefix+" shelf", 51.5, -0.1)

	const band = "tdphoto"
	db := database.DBConn
	db.Exec("DELETE FROM rippling_reach WHERE density_band = ?", band)
	t.Cleanup(func() { db.Exec("DELETE FROM rippling_reach WHERE density_band = ?", band) })
	mustExec(t, reachInsert, msgID, 4000, 19, band, 1.25, 20, insideWindow())

	holdReplyWithTwoPhotos(t, msgID, posterID, replierID, "web")

	row := bandRow(t, token, band)
	if assert.NotNil(t, row, "the band must appear") {
		assert.Equal(t, float64(1), row["held"], "a reply with two photos is one held reply")
	}
}

// The analytics report counts a held reply with two photos once.
func TestRipplingAnalyticsHeldReplyWithPhotosCountsOnce(t *testing.T) {
	prefix := uniquePrefix("analyticsphoto")
	adminID := CreateTestUser(t, prefix+"_admin", utils.SYSTEMROLE_SUPPORT)
	_, token := CreateTestSession(t, adminID)
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	replierID := CreateTestUser(t, prefix+"_replier", utils.SYSTEMROLE_USER)

	heldReplies := func() float64 {
		resp, err := getApp().Test(httptest.NewRequest("GET", fmt.Sprintf("/api/rippling/analytics?jwt=%s&stratum=rural", token), nil), 30000)
		require.NoError(t, err)
		var body map[string]interface{}
		json.Unmarshal(rsp(resp), &body)
		return body["section1"].(map[string]interface{})["held_replies"].(float64)
	}

	msgID := seedRippledOfferForAnalytics(t, posterID, "OFFER: analytics held photo")
	t.Cleanup(func() { database.DBConn.Exec("DELETE FROM rippling_reach WHERE msgid = ?", msgID) })
	before := heldReplies()

	holdReplyWithTwoPhotos(t, msgID, posterID, replierID, "web")

	assert.Equal(t, before+1, heldReplies(), "a reply with two photos is one held reply")
}

// The by-source breakdown counts a held reply with two photos once.
func TestRipplingMetricsHeldBySourceWithPhotosCountsOnce(t *testing.T) {
	prefix := uniquePrefix("sourcephoto")
	adminID := CreateTestUser(t, prefix+"_admin", utils.SYSTEMROLE_SUPPORT)
	_, token := CreateTestSession(t, adminID)
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	replierID := CreateTestUser(t, prefix+"_replier", utils.SYSTEMROLE_USER)
	msgID := CreateTestMessage(t, posterID, "OFFER: by source photo", 51.5, -0.1)

	heldFrom := func() float64 {
		resp, _ := getApp().Test(httptest.NewRequest("GET", fmt.Sprintf("/api/rippling/metrics?jwt=%s", token), nil))
		var result map[string]interface{}
		json.Unmarshal(rsp(resp), &result)
		rows, _ := result["held_reply_by_source"].([]interface{})
		for _, row := range rows {
			m, ok := row.(map[string]interface{})
			if ok && m["source"] == "tn" && m["status"] == "held" {
				return m["count"].(float64)
			}
		}
		return 0
	}

	before := heldFrom()
	holdReplyWithTwoPhotos(t, msgID, posterID, replierID, "tn")

	assert.Equal(t, before+1, heldFrom(), "a reply with two photos is one held reply")
}

// seedRippledOfferForAnalytics creates an Offer with a reach row inside the analytics window and returns its id. Every
// post with a reach row counts as rippled. total_freeglers must be above 0 to join, and below 1700 to fall in the
// 'rural' stratum the test asks for.
func seedRippledOfferForAnalytics(t *testing.T, posterID uint64, subject string) uint64 {
	t.Helper()
	db := database.DBConn

	msgID := CreateTestMessage(t, posterID, subject, 51.5, -0.1)

	db.Exec("DELETE FROM rippling_reach WHERE msgid = ?", msgID)
	res := db.Exec("INSERT INTO rippling_reach "+
		"(msgid, lat, lng, outer_bound, arrival, mode, tick, total_ticks, total_freeglers, "+
		" max_drive_min, schedule, next_expansion_at, status, created_at, updated_at) "+
		"VALUES (?, 51.5, -0.1, ST_Envelope(ST_GeomFromText(?, 3857)), "+
		" NOW(), 'drive', 1, 3, 100, 30, NULL, NOW(), 'expanding', NOW(), NOW())",
		msgID, "POLYGON((-11150 6712000,-11050 6712000,-11050 6712100,-11150 6712100,-11150 6712000))")
	if res.Error != nil {
		t.Fatalf("could not seed reach: %v", res.Error)
	}
	return msgID
}
