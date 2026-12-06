package test

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/freegle/iznik-server-go/database"
	"github.com/stretchr/testify/assert"
)

func TestShortlinkRedirect_ValidName(t *testing.T) {
	prefix := uniquePrefix("shortlnk")
	db := database.DBConn

	// Create a shortlink with a direct URL.
	linkName := "test_" + prefix
	linkURL := "https://example.com/test-redirect"
	db.Exec("INSERT INTO shortlinks (name, type, url) VALUES (?, 'Other', ?)", linkName, linkURL)

	var linkID uint64
	db.Raw("SELECT id FROM shortlinks WHERE name = ?", linkName).Scan(&linkID)
	assert.NotZero(t, linkID, "Shortlink should be created")

	// Request the redirect endpoint.
	req := httptest.NewRequest("GET", "/shortlink?name="+linkName, nil)
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 302, resp.StatusCode)
	assert.Equal(t, linkURL, resp.Header.Get("Location"))

	// Verify click was recorded.
	var clicks int64
	db.Raw("SELECT clicks FROM shortlinks WHERE id = ?", linkID).Scan(&clicks)
	assert.Equal(t, int64(1), clicks, "Click should be recorded")

	// Clean up.
	db.Exec("DELETE FROM shortlink_clicks WHERE shortlinkid = ?", linkID)
	db.Exec("DELETE FROM shortlinks WHERE id = ?", linkID)
}

func TestShortlinkRedirect_UnknownName(t *testing.T) {
	// Unknown name should redirect to user site.
	req := httptest.NewRequest("GET", "/shortlink?name=nonexistent_xyz_999", nil)
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 302, resp.StatusCode)

	location := resp.Header.Get("Location")
	assert.Contains(t, location, "ilovefreegle.org", "Should redirect to user site")
}

func TestShortlinkRedirect_MissingName(t *testing.T) {
	// Missing name parameter should redirect to user site.
	req := httptest.NewRequest("GET", "/shortlink", nil)
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 302, resp.StatusCode)

	location := resp.Header.Get("Location")
	assert.Contains(t, location, "ilovefreegle.org", "Should redirect to user site")
}

// A shortlink tapped on Facebook arrives with Facebook's tracking tag, and the load balancer's
// rewrite (freegle.in/<name> to /shortlink?name=<name>) keeps the visitor's own query after it,
// so the name reads "<name>?fbclid=...". A trailing slash or space comes through the same way.
// Each must still reach the shortlink, not the home page.
func TestShortlinkRedirect_IgnoresWhatFollowsTheName(t *testing.T) {
	prefix := uniquePrefix("shortlnkfb")
	db := database.DBConn

	linkName := "test_" + prefix
	linkURL := "https://example.com/test-redirect-fb"
	db.Exec("INSERT INTO shortlinks (name, type, url) VALUES (?, 'Other', ?)", linkName, linkURL)
	var linkID uint64
	db.Raw("SELECT id FROM shortlinks WHERE name = ?", linkName).Scan(&linkID)
	assert.NotZero(t, linkID, "Shortlink should be created")
	defer func() {
		db.Exec("DELETE FROM shortlink_clicks WHERE shortlinkid = ?", linkID)
		db.Exec("DELETE FROM shortlinks WHERE id = ?", linkID)
	}()

	for _, tail := range []string{"?fbclid=IwAR0abcdef", "/", "%20", "/?fbclid=IwAR0abcdef", "%23top"} {
		req := httptest.NewRequest("GET", "/shortlink?name="+linkName+tail, nil)
		resp, err := getApp().Test(req)
		assert.NoError(t, err)
		assert.Equal(t, 302, resp.StatusCode, tail)
		assert.Equal(t, linkURL, resp.Header.Get("Location"), "name followed by "+tail)
	}
}

// A stored name with a space inside (such names exist from before names were checked) still
// works, with or without Facebook's tag.
func TestShortlinkRedirect_NameWithASpaceInside(t *testing.T) {
	prefix := uniquePrefix("shortlnksp")
	db := database.DBConn

	linkName := "test " + prefix
	linkURL := "https://example.com/test-redirect-space"
	db.Exec("INSERT INTO shortlinks (name, type, url) VALUES (?, 'Other', ?)", linkName, linkURL)
	var linkID uint64
	db.Raw("SELECT id FROM shortlinks WHERE name = ?", linkName).Scan(&linkID)
	assert.NotZero(t, linkID)
	defer func() {
		db.Exec("DELETE FROM shortlink_clicks WHERE shortlinkid = ?", linkID)
		db.Exec("DELETE FROM shortlinks WHERE id = ?", linkID)
	}()

	for _, tail := range []string{"", "?fbclid=IwAR0abcdef"} {
		req := httptest.NewRequest("GET", "/shortlink?name=test%20"+prefix+tail, nil)
		resp, err := getApp().Test(req)
		assert.NoError(t, err)
		assert.Equal(t, linkURL, resp.Header.Get("Location"), "with "+tail)
	}
}

// A name is found whatever its case, underscores included ("luton" finds "Luton").
func TestShortlinkRedirect_AnyCaseWithUnderscore(t *testing.T) {
	prefix := uniquePrefix("shortlnkcase")
	db := database.DBConn

	linkName := "Test_Case_" + prefix
	linkURL := "https://example.com/test-redirect-case"
	db.Exec("INSERT INTO shortlinks (name, type, url) VALUES (?, 'Other', ?)", linkName, linkURL)
	var linkID uint64
	db.Raw("SELECT id FROM shortlinks WHERE name = ?", linkName).Scan(&linkID)
	assert.NotZero(t, linkID)
	defer func() {
		db.Exec("DELETE FROM shortlink_clicks WHERE shortlinkid = ?", linkID)
		db.Exec("DELETE FROM shortlinks WHERE id = ?", linkID)
	}()

	req := httptest.NewRequest("GET", "/shortlink?name="+strings.ToLower(linkName), nil)
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, linkURL, resp.Header.Get("Location"))
}

// A % or _ typed into a link is a character, not a wildcard: it must not reach another
// shortlink (and count a click on it).
func TestShortlinkRedirect_WildcardsMatchNothingElse(t *testing.T) {
	prefix := uniquePrefix("shortlnkwc")
	db := database.DBConn

	linkName := "testX" + prefix
	db.Exec("INSERT INTO shortlinks (name, type, url) VALUES (?, 'Other', ?)", linkName, "https://example.com/wildcard")
	var linkID uint64
	db.Raw("SELECT id FROM shortlinks WHERE name = ?", linkName).Scan(&linkID)
	assert.NotZero(t, linkID)
	defer func() {
		db.Exec("DELETE FROM shortlink_clicks WHERE shortlinkid = ?", linkID)
		db.Exec("DELETE FROM shortlinks WHERE id = ?", linkID)
	}()

	for _, name := range []string{"test_" + prefix, "%25", "testX%25"} {
		req := httptest.NewRequest("GET", "/shortlink?name="+name, nil)
		resp, err := getApp().Test(req)
		assert.NoError(t, err)
		assert.NotEqual(t, "https://example.com/wildcard", resp.Header.Get("Location"), name)
	}

	var clicks int64
	db.Raw("SELECT clicks FROM shortlinks WHERE id = ?", linkID).Scan(&clicks)
	assert.Equal(t, int64(0), clicks, "no click counted on a link that was not asked for")
}
