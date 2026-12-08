package test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/emailtracking"
	"github.com/stretchr/testify/assert"
)

// The unified digest uses compact tracking links. A HEAD to one is a link checker or a mail scanner
// probing the link, exactly as for the long form (see emailtracking_head_test.go), so it must be
// answered and must record nothing: no open, no click, no clicks row.
func TestEmailTrackingHeadCompactClickNotRecorded(t *testing.T) {
	tracking := createTestTrackingRecord(t)
	defer cleanupTestTracking(t, tracking.TrackingID)
	ref := tracking.TrackingID[:12]

	req := httptest.NewRequest("HEAD", "/e/d/r/"+ref+"/m/"+encodeCompactID(120345)+"/c1", nil)
	resp, err := getApp().Test(req, -1)

	assert.NoError(t, err)
	// The probe still learns where the link goes.
	assert.Equal(t, http.StatusFound, resp.StatusCode)
	assert.Contains(t, resp.Header.Get("Location"), "/message/120345")

	db := database.DBConn
	var updated emailtracking.EmailTracking
	db.Where("tracking_id = ?", tracking.TrackingID).First(&updated)
	assert.Nil(t, updated.OpenedAt)
	assert.Nil(t, updated.ClickedAt)
	assert.Equal(t, uint16(0), updated.LinksClicked)

	var clicks []emailtracking.EmailTrackingClick
	db.Where("email_tracking_id = ?", updated.ID).Find(&clicks)
	assert.Equal(t, 0, len(clicks))
}

func TestEmailTrackingHeadCompactImageNotJournalled(t *testing.T) {
	journalOn(t)
	tracking := createTestTrackingRecord(t)
	defer cleanupTestTracking(t, tracking.TrackingID)
	ref := tracking.TrackingID[:12]
	defer cleanupJournal(ref)

	req := httptest.NewRequest("HEAD", "/e/d/i/"+ref+"/t/"+encodeCompactID(120345)+"/1/i1", nil)
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, http.StatusFound, resp.StatusCode)

	emailtracking.FlushJournal()
	assert.Len(t, journalRowsFor(ref), 0, "a HEAD probe is not an image load")
}
