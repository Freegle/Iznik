package misc

import "github.com/gofiber/fiber/v2"

// LoggedURL is the request's address as it may be printed to a log: login keys, session
// tokens, partner keys and the other secrets RedactSecrets knows are hidden.
func LoggedURL(c *fiber.Ctx) string {
	return RedactSecrets(c.OriginalURL())
}
