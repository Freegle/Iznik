package misc

import (
	"bytes"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// scribble overwrites bytes the request holds, in place, as fasthttp does when it reuses the
// buffer for the next request on the connection.
func scribble(b []byte) {
	for i := range b {
		b[i] = 'z'
	}
}

func TestNewLokiMiddleware_LineKeepsValuesAfterTheBufferIsReused(t *testing.T) {
	dir := t.TempDir()
	app := newTraceHeaderApp(t, dir)
	app.Get("/hello", func(c *fiber.Ctx) error {
		scribble(c.Request().Header.Peek("X-Forwarded-For"))
		scribble(c.Request().URI().PathOriginal())
		scribble(c.Request().URI().Path())
		return c.SendString("world")
	})

	req := httptest.NewRequest("GET", "/hello", nil)
	req.Header.Set("X-Forwarded-For", "192.0.2.10")
	resp, err := app.Test(req)
	require.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	GetLoki().Flush()
	entry := findEntryBySource(t, dir, "api")
	msg := messageOf(t, entry)
	assert.Equal(t, "192.0.2.10", msg["ip"])
	assert.Equal(t, "/hello", msg["endpoint"])
}

func TestNewLokiMiddleware_GiftAidLineLeavesOutWhatWasSentAndAnswered(t *testing.T) {
	dir := t.TempDir()
	app := newTraceHeaderApp(t, dir)
	app.Post("/api/giftaid", func(c *fiber.Ctx) error {
		return c.JSON(fiber.Map{"fullname": "Alex Example", "postcode": "ZZ99 9ZZ"})
	})

	req := httptest.NewRequest("POST", "/api/giftaid?search=Alex", bytes.NewBufferString(`{"fullname":"Alex Example","homeaddress":"1 Example Street"}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err := app.Test(req)
	require.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	GetLoki().Flush()
	entry := findEntryBySource(t, dir, "api")
	msg := messageOf(t, entry)
	assert.Equal(t, "/api/giftaid", msg["endpoint"])
	assert.NotContains(t, msg, "request_body")
	assert.NotContains(t, msg, "response_body")
	assert.NotContains(t, msg, "query_params")
}

func TestGiftAidPathsLeaveOutBodies(t *testing.T) {
	for _, p := range []string{"/api/giftaid", "/apiv2/giftaid", "/api/giftaid/record", "/apiv2/GiftAid/record", "/api/giftaid/"} {
		assert.True(t, omitBodiesFromLog(p), p)
	}
	for _, p := range []string{"/api/donations", "/api/giftaidx", "/api/user"} {
		assert.False(t, omitBodiesFromLog(p), p)
	}
}
