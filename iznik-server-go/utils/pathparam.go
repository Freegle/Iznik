package utils

import (
	"net/url"

	"github.com/gofiber/fiber/v2"
)

// PathParam returns a route parameter with its percent-encoding decoded, for parameters that
// carry text such as an email address. Fiber leaves parameters as they arrived, and the client
// encodes the characters a path cannot hold (# ? % / \). Text that is not valid encoding is
// returned as it arrived.
func PathParam(c *fiber.Ctx, name string) string {
	raw := c.Params(name)

	decoded, err := url.PathUnescape(raw)
	if err != nil {
		return raw
	}

	return decoded
}
