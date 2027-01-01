package misc

import (
	"io"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/stretchr/testify/assert"
)

func TestLoggedURLHidesSecrets(t *testing.T) {
	app := fiber.New()
	var got string
	app.Get("/api/user", func(c *fiber.Ctx) error {
		got = LoggedURL(c)
		return nil
	})

	resp, err := app.Test(httptest.NewRequest("GET", "/api/user?id=7&jwt="+testKey+"&partner="+testKey, nil))
	assert.NoError(t, err)
	io.Copy(io.Discard, resp.Body)

	assert.NotContains(t, got, testKey)
	assert.Contains(t, got, "/api/user?id=7")
}
