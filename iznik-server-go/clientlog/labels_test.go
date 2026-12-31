package clientlog

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/freegle/iznik-server-go/misc"
	"github.com/gofiber/fiber/v2"
	"github.com/golang-jwt/jwt/v4"
	"github.com/stretchr/testify/assert"
)

func clientEntries(t *testing.T, dir string) []map[string]interface{} {
	var out []map[string]interface{}
	for _, e := range readLines(t, dir) {
		if l, _ := e["labels"].(map[string]interface{}); l["source"] == "client" {
			out = append(out, e)
		}
	}
	return out
}

func freshHandler(t *testing.T) (*fiber.App, string) {
	dir := t.TempDir()
	t.Setenv("CLIENTLOG_RATE_PER_MIN", "")
	useLoki(misc.NewFileLoki(dir))
	reset := func() {
		defaultLimiter = newLimiter()
		flowLimiter = newLimiter()
		byteLimiter = newLimiter()
	}
	reset()
	// Every test posts from the same address, so leave the counts empty for the next one.
	t.Cleanup(func() {
		useLoki(nil)
		reset()
	})

	app := fiber.New()
	app.Post("/api/clientlog", ReceiveClientLogs)
	return app, dir
}

func postWith(t *testing.T, app *fiber.App, body string, header map[string]string) {
	req := httptest.NewRequest("POST", "/api/clientlog", bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	for k, v := range header {
		req.Header.Set(k, v)
	}
	resp, err := app.Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 204, resp.StatusCode)
	waitForHandlers()
}

// Stream labels come from a short fixed list, so a client cannot create new Loki streams at will.
// What the client sent is still in the line itself.
func TestClientLabelsComeFromAFixedList(t *testing.T) {
	app, dir := freshHandler(t)
	postWith(t, app, `{"logs":[`+
		`{"level":"info","event_type":"page_view","message":"a"},`+
		`{"level":"warn","event_type":"flow","message":"b"},`+
		`{"level":"catastrophic","event_type":"made-up-type-123","message":"c"},`+
		`{"level":"warning","message":"d"},`+
		`{"level":"ERROR","event_type":"api_request","message":"e"}]}`, nil)

	got := map[string][2]string{}
	for _, e := range clientEntries(t, dir) {
		labels := e["labels"].(map[string]interface{})
		msg := e["message"].(map[string]interface{})
		got[fmt.Sprint(msg["message"])] = [2]string{fmt.Sprint(labels["level"]), fmt.Sprint(labels["event_type"])}
		if msg["message"] == "c" {
			assert.Equal(t, "made-up-type-123", msg["event_type"], "the line keeps what was sent")
			assert.Equal(t, "catastrophic", msg["level"])
		}
	}
	assert.Equal(t, map[string][2]string{
		"a": {"info", "page_view"},
		"b": {"warn", "flow"},
		"c": {"info", "other"},
		"d": {"warn", "log"},
		"e": {"error", "api_request"},
	}, got)
}

// Every event type any version of the website or app has sent keeps its own label, because the
// batch reports and ModTools look lines up by it.
func TestEveryEventTypeTheClientsSendKeepsItsLabel(t *testing.T) {
	for _, et := range []string{
		"log", "session_start", "sentry_error", "page_view", "action", "api_request",
		"viewport_resize", "orientation_change", "modal_open", "modal_close", "flow",
		"interaction", "api_abandoned", "api_failure_dropped", "connection_wait_abandoned",
		"give_posted", "impressions", "microvolunteering", "photo_upload",
		"unhandled_rejection_non_error",
	} {
		assert.Equal(t, et, eventTypeLabel(et), et)
	}
	assert.Equal(t, "log", eventTypeLabel(""))
	assert.Equal(t, "other", eventTypeLabel("Page_View"))
}

func signedToken(t *testing.T, userID string) string {
	t.Setenv("JWT_SECRET", "made-up-test-secret")
	s, err := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"id":        userID,
		"sessionid": "5",
		"exp":       float64(time.Now().Add(time.Hour).Unix()),
	}).SignedString([]byte("made-up-test-secret"))
	assert.NoError(t, err)
	return s
}

// The member on a line comes from the session token when there is one. Old app versions send
// none, so a member named only in the body keeps the label and the line says it was only claimed.
func TestClientUserComesFromTheToken(t *testing.T) {
	app, dir := freshHandler(t)
	tok := signedToken(t, "7")

	postWith(t, app, `{"logs":[{"message":"with token","user_id":42}]}`, map[string]string{"Authorization": `"` + tok + `"`})
	postWith(t, app, `{"logs":[{"message":"without token","user_id":42}]}`, nil)
	postWith(t, app, `{"logs":[{"message":"nobody"}]}`, nil)

	for _, e := range clientEntries(t, dir) {
		labels := e["labels"].(map[string]interface{})
		msg := e["message"].(map[string]interface{})
		switch msg["message"] {
		case "with token":
			assert.Equal(t, "7", labels["user_id"])
			assert.Nil(t, msg["user_id_claimed"])
		case "without token":
			assert.Equal(t, "42", labels["user_id"])
			assert.Equal(t, true, msg["user_id_claimed"])
		case "nobody":
			assert.Nil(t, labels["user_id"])
			assert.Nil(t, msg["user_id_claimed"])
		}
	}
	assert.Len(t, clientEntries(t, dir), 3)
}

// One entry is shortened to the cap when it is over it, and left alone when it is not. An
// api_request line keeps the larger cap every log line has.
func TestOversizedClientEntriesAreShortened(t *testing.T) {
	app, dir := freshHandler(t)
	big := strings.Repeat("x", 100*1024)
	small := strings.Repeat("y", 2000)
	mid := strings.Repeat("z", 50*1024)
	postWith(t, app, `{"logs":[`+
		`{"message":"big","event_type":"action","detail":"`+big+`"},`+
		`{"message":"small","event_type":"action","detail":"`+small+`"},`+
		`{"message":"api","event_type":"api_request","detail":"`+mid+`"}]}`, nil)

	sizes := map[string]int{}
	for _, e := range clientEntries(t, dir) {
		msg := e["message"].(map[string]interface{})
		line, _ := json.Marshal(msg)
		sizes[fmt.Sprint(msg["message"])] = len(line)
		switch msg["message"] {
		case "small":
			assert.Equal(t, small, msg["detail"], "an entry under the cap is unchanged")
		case "api":
			assert.Equal(t, mid, msg["detail"], "an api_request line keeps its own cap")
		}
	}
	assert.Contains(t, sizes, "big", "an oversized entry is written, shortened")
	assert.Less(t, sizes["big"], maxClientEntryBytes+1024)
}

// Each address also has an allowance of bytes a minute, so large entries cannot fill the disk
// within the entry limit.
func TestBytesFromOneAddressAreLimited(t *testing.T) {
	app, dir := freshHandler(t)
	// Flow entries have the largest entry allowance, so they are what could carry the most.
	entry := `{"message":"m","event_type":"flow","detail":"` + strings.Repeat("x", 7*1024) + `"}`
	for i := 0; i < 40; i++ {
		entries := make([]string, 50)
		for j := range entries {
			entries[j] = entry
		}
		postWith(t, app, `{"logs":[`+strings.Join(entries, ",")+`]}`, nil)
	}

	total := 0
	for _, e := range clientEntries(t, dir) {
		line, _ := json.Marshal(e["message"])
		total += len(line)
	}
	assert.Greater(t, total, bytesPerMin/2, "most of the allowance is used")
	assert.LessOrEqual(t, total, bytesPerMin+64*1024)
}

// People behind one IPv6 /64 are one household and are counted together.
func TestOneIPv6PrefixIsCountedOnce(t *testing.T) {
	app := fiber.New()
	var got []string
	app.Get("/", func(c *fiber.Ctx) error { got = append(got, clientKey(c)); return nil })

	for _, ip := range []string{"2001:db8:1:2::1", "2001:db8:1:2:abcd::99", "2001:db8:1:3::1", "203.0.113.9"} {
		req := httptest.NewRequest("GET", "/", nil)
		req.Header.Set("X-Real-IP", ip)
		app.Test(req)
	}
	assert.Equal(t, got[0], got[1])
	assert.NotEqual(t, got[0], got[2])
	assert.Equal(t, "203.0.113.9", got[3])
}

// A table full of live windows counts any further address in one shared window, rather than letting
// it through uncounted.
func TestAFullTableCountsNewAddressesTogether(t *testing.T) {
	l := newLimiter()
	l.maxIPs = 10
	now := time.Date(2026, 10, 12, 10, 0, 0, 0, time.UTC)
	for i := 0; i < 10; i++ {
		l.take(fmt.Sprintf("10.0.0.%d", i), 1, 5, now)
	}

	total := 0
	for i := 0; i < 100; i++ {
		a, _ := l.take(fmt.Sprintf("10.9.0.%d", i), 1, 5, now)
		total += a
	}
	assert.Equal(t, 5, total)
	assert.LessOrEqual(t, l.size(), 11)
}
