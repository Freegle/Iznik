package utils

import (
	"io"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/stretchr/testify/assert"
)

func pathParamVia(t *testing.T, target string) string {
	app := fiber.New()
	app.Get("/x/:email", func(c *fiber.Ctx) error {
		return c.SendString(PathParam(c, "email"))
	})

	resp, err := app.Test(httptest.NewRequest("GET", target, nil))
	assert.NoError(t, err)
	body, _ := io.ReadAll(resp.Body)
	return string(body)
}

func TestPathParamDecodesPercentEncoding(t *testing.T) {
	assert.Equal(t, "a#b?c%d/e\\f@example.com", pathParamVia(t, "/x/a%23b%3Fc%25d%2Fe%5Cf@example.com"))
}

func TestPathParamLeavesOrdinaryTextAlone(t *testing.T) {
	assert.Equal(t, "jo.bloggs+fridge@example.com", pathParamVia(t, "/x/jo.bloggs+fridge@example.com"))
}
