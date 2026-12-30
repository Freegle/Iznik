package misc

import (
	"bytes"
	"compress/gzip"
	"compress/zlib"
	"io"
	"strings"

	"github.com/andybalholm/brotli"
	"github.com/gofiber/fiber/v2"
)

// NewRequestDecodeMiddleware undoes the compression of a request body before
// anything reads it. Fiber would otherwise expand any number of layers with no
// limit on the result, so a small request could take gigabytes of memory.
//
// It accepts one layer of gzip, deflate or br, decodes it to at most limit
// bytes (the body limit) and passes on the decoded body without the
// Content-Encoding header, so nothing after it decodes again. A body over the
// limit once decoded gets 413; more than one layer, or any other encoding, 415.
func NewRequestDecodeMiddleware(limit int) fiber.Handler {
	return func(c *fiber.Ctx) error {
		req := c.Request()
		enc := strings.ToLower(strings.TrimSpace(string(req.Header.Peek(fiber.HeaderContentEncoding))))
		if enc == "" {
			return c.Next()
		}

		if enc == "identity" {
			req.Header.Del(fiber.HeaderContentEncoding)
			return c.Next()
		}

		body := req.Body()
		var r io.Reader
		var err error
		switch enc {
		case "gzip", "x-gzip":
			r, err = gzip.NewReader(bytes.NewReader(body))
		case "deflate":
			r, err = zlib.NewReader(bytes.NewReader(body))
		case "br":
			r = brotli.NewReader(bytes.NewReader(body))
		default:
			return fiber.NewError(fiber.StatusUnsupportedMediaType, "Unsupported Content-Encoding")
		}
		if err != nil {
			return fiber.NewError(fiber.StatusBadRequest, "Could not decode request body")
		}

		// Read one byte past the limit to tell "at the limit" from "over it".
		decoded, err := io.ReadAll(io.LimitReader(r, int64(limit)+1))
		if len(decoded) > limit {
			return fiber.NewError(fiber.StatusRequestEntityTooLarge, "Request body too large")
		}
		if err != nil {
			return fiber.NewError(fiber.StatusBadRequest, "Could not decode request body")
		}

		req.Header.Del(fiber.HeaderContentEncoding)
		req.SetBodyRaw(decoded)
		req.Header.SetContentLength(len(decoded))
		return c.Next()
	}
}
