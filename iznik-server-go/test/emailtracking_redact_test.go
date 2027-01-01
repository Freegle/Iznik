package test

import (
	"encoding/base64"
	json2 "encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/emailtracking"
	"github.com/freegle/iznik-server-go/utils"
	"github.com/stretchr/testify/assert"
)

const clickKey = "feedfacefeedfacefeedfacefeedface"

// A click on a keyed link goes to the address as sent, but the statistics store it without the key.
func TestEmailTrackingClickStoresLinkWithoutLoginKey(t *testing.T) {
	tracking := createTestTrackingRecord(t)
	defer cleanupTestTracking(t, tracking.TrackingID)

	destinationURL := getTestUserSite() + "/settings?u=42&k=" + clickKey + "&src=digest"
	encodedURL := base64.StdEncoding.EncodeToString([]byte(destinationURL))

	resp, err := getApp().Test(httptest.NewRequest("GET", "/e/d/r/"+tracking.TrackingID+"?url="+encodedURL+"&p=cta_button", nil), -1)
	assert.NoError(t, err)
	assert.Equal(t, http.StatusFound, resp.StatusCode)
	assert.Equal(t, destinationURL, resp.Header.Get("Location"), "the link must still log the member in")

	db := database.DBConn
	var updated emailtracking.EmailTracking
	db.Where("tracking_id = ?", tracking.TrackingID).First(&updated)
	assert.NotNil(t, updated.ClickedLink)
	assert.NotContains(t, *updated.ClickedLink, clickKey)
	assert.Contains(t, *updated.ClickedLink, "u=42")
	assert.Contains(t, *updated.ClickedLink, "src=digest")

	var clicks []emailtracking.EmailTrackingClick
	db.Where("email_tracking_id = ?", updated.ID).Find(&clicks)
	assert.Equal(t, 1, len(clicks))
	assert.NotContains(t, clicks[0].LinkURL, clickKey)
	assert.Contains(t, clicks[0].LinkURL, "/settings?u=42")
}

// Rows stored before the key was left out are cleaned as they are read.
func TestTopClickedLinksAndUserEmailsHideStoredLoginKeys(t *testing.T) {
	prefix := uniquePrefix("tclredact")
	supportID := CreateTestUser(t, prefix, utils.SYSTEMROLE_SUPPORT)
	_, token := CreateTestSession(t, supportID)

	now := time.Now()
	trackingID := createTestTrackingRecordWithType(t, "digest", now, false, true)
	base := "https://www.example.com/redacttest" + prefix + "?u=42&src=digest&k="
	c1 := createTestClickRecord(t, trackingID, base+clickKey, now)
	c2 := createTestClickRecord(t, trackingID, base+"aaaabbbbccccddddaaaabbbbccccdddd", now)
	db := database.DBConn
	db.Exec("UPDATE email_tracking SET clicked_link = ?, userid = ? WHERE id = ?", base+clickKey, supportID, trackingID)
	defer func() {
		db.Exec("DELETE FROM email_tracking_clicks WHERE id IN (?, ?)", c1, c2)
		cleanupTestTrackingByID([]uint64{trackingID})
	}()

	start := now.AddDate(0, 0, -1).Format("2006-01-02")
	end := now.AddDate(0, 0, 1).Format("2006-01-02")

	for _, agg := range []string{"true", "false"} {
		resp, _ := getApp().Test(httptest.NewRequest("GET", "/api/modtools/email/stats/clicks?jwt="+token+"&start="+start+"&end="+end+"&limit=0&aggregate="+agg, nil))
		assert.Equal(t, 200, resp.StatusCode)
		body := string(rsp(resp))
		assert.NotContains(t, body, clickKey, agg)
		assert.NotContains(t, body, "aaaabbbbccccdddd", agg)

		if agg == "false" {
			// The two links differ only in their key, so they are one link once it is gone.
			var result struct {
				Data []emailtracking.ClickedLinkStats `json:"data"`
			}
			json2.Unmarshal([]byte(body), &result)
			n := 0
			for _, r := range result.Data {
				if r.URL == "https://www.example.com/redacttest"+prefix+"?u=42&src=digest&k=[redacted]" {
					n++
					assert.Equal(t, int64(2), r.ClickCount)
				}
			}
			assert.Equal(t, 1, n)
		}
	}

	resp, _ := getApp().Test(httptest.NewRequest("GET", "/api/modtools/email/user/"+strconv.FormatUint(supportID, 10)+"?jwt="+token, nil))
	assert.Equal(t, 200, resp.StatusCode)
	assert.NotContains(t, string(rsp(resp)), clickKey)
}
