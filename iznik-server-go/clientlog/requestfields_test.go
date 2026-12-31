package clientlog

import (
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The entries are written after the response has gone, when fasthttp may already have reused
// the request's buffer for the next request on the connection. The values must be copies.
func TestRequestFieldsOutliveTheRequestBuffer(t *testing.T) {
	app := fiber.New(fiber.Config{ProxyHeader: "X-Forwarded-For"})
	var traceID, sessionID, clientIP string
	app.Post("/clientlog", func(c *fiber.Ctx) error {
		traceID, sessionID, clientIP = requestFields(c)
		for _, h := range []string{"X-Trace-ID", "X-Session-ID", "X-Forwarded-For"} {
			b := c.Request().Header.Peek(h)
			for i := range b {
				b[i] = 'z'
			}
		}
		return c.SendStatus(fiber.StatusNoContent)
	})

	req := httptest.NewRequest("POST", "/clientlog", nil)
	req.Header.Set("X-Trace-ID", "trace-abc")
	req.Header.Set("X-Session-ID", "session-def")
	req.Header.Set("X-Forwarded-For", "192.0.2.20")
	resp, err := app.Test(req)
	require.NoError(t, err)
	assert.Equal(t, fiber.StatusNoContent, resp.StatusCode)

	assert.Equal(t, "trace-abc", traceID)
	assert.Equal(t, "session-def", sessionID)
	assert.Equal(t, "192.0.2.20", clientIP)
}
