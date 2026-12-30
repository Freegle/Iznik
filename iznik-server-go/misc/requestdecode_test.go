package misc

import (
	"bytes"
	"compress/gzip"
	"compress/zlib"
	"io"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/andybalholm/brotli"
	"github.com/gofiber/fiber/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testDecodeLimit = 1 << 20

func gzipBytes(t *testing.T, in []byte) []byte {
	t.Helper()
	var b bytes.Buffer
	w := gzip.NewWriter(&b)
	_, err := w.Write(in)
	require.NoError(t, err)
	require.NoError(t, w.Close())
	return b.Bytes()
}

// newDecodeApp answers with the length of the body the handler sees and the
// Content-Encoding it is left with.
func newDecodeApp() *fiber.App {
	app := fiber.New()
	app.Use(NewRequestDecodeMiddleware(testDecodeLimit))
	app.Post("/echo", func(c *fiber.Ctx) error {
		c.Set("X-Seen-Encoding", c.Get(fiber.HeaderContentEncoding))
		var body map[string]interface{}
		_ = c.BodyParser(&body)
		c.Set("X-Parsed", strconv.Itoa(len(body)))
		return c.SendString(strconv.Itoa(len(c.Body())))
	})
	return app
}

func post(t *testing.T, app *fiber.App, body []byte, encoding string) (int, string, string) {
	t.Helper()
	req := httptest.NewRequest("POST", "/echo", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if encoding != "" {
		req.Header.Set("Content-Encoding", encoding)
	}
	resp, err := app.Test(req, 10000)
	require.NoError(t, err)
	out, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(out), resp.Header.Get("X-Seen-Encoding")
}

func TestRequestDecodePlainBodyUnchanged(t *testing.T) {
	code, out, enc := post(t, newDecodeApp(), []byte(`{"a":1}`), "")
	assert.Equal(t, 200, code)
	assert.Equal(t, "7", out)
	assert.Equal(t, "", enc)
}

func TestRequestDecodeOneLayerOfEachKind(t *testing.T) {
	plain := []byte(`{"a":1,"b":"two"}`)

	var z bytes.Buffer
	zw := zlib.NewWriter(&z)
	zw.Write(plain)
	zw.Close()

	var br bytes.Buffer
	bw := brotli.NewWriter(&br)
	bw.Write(plain)
	bw.Close()

	for name, tc := range map[string]struct {
		body []byte
		enc  string
	}{
		"gzip":    {gzipBytes(t, plain), "gzip"},
		"GZIP":    {gzipBytes(t, plain), "GZIP"},
		"deflate": {z.Bytes(), "deflate"},
		"br":      {br.Bytes(), "br"},
	} {
		app := newDecodeApp()
		req := httptest.NewRequest("POST", "/echo", bytes.NewReader(tc.body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Content-Encoding", tc.enc)
		resp, err := app.Test(req, 10000)
		require.NoError(t, err)
		out, _ := io.ReadAll(resp.Body)
		assert.Equal(t, 200, resp.StatusCode, name)
		assert.Equal(t, strconv.Itoa(len(plain)), string(out), name)
		assert.Equal(t, "", resp.Header.Get("X-Seen-Encoding"), name)
		assert.Equal(t, "2", resp.Header.Get("X-Parsed"), name)
	}
}

func TestRequestDecodeRefusesMoreThanOneLayer(t *testing.T) {
	// A few kilobytes that expand to 64 MB once both layers are undone.
	body := gzipBytes(t, gzipBytes(t, make([]byte, 64<<20)))
	require.Less(t, len(body), 1<<20)

	code, out, _ := post(t, newDecodeApp(), body, "gzip, gzip")
	assert.Equal(t, fiber.StatusUnsupportedMediaType, code, out)
}

func TestRequestDecodeRefusesABodyOverTheLimitOnceDecoded(t *testing.T) {
	body := gzipBytes(t, make([]byte, testDecodeLimit+1))
	code, out, _ := post(t, newDecodeApp(), body, "gzip")
	assert.Equal(t, fiber.StatusRequestEntityTooLarge, code, out)

	// Exactly at the limit is accepted.
	body = gzipBytes(t, make([]byte, testDecodeLimit))
	code, out, _ = post(t, newDecodeApp(), body, "gzip")
	assert.Equal(t, 200, code)
	assert.Equal(t, strconv.Itoa(testDecodeLimit), out)
}

func TestRequestDecodeRefusesUnknownEncodings(t *testing.T) {
	for _, enc := range []string{"compress", "zstd", "x-gzip-custom", "gzip;q=1"} {
		code, _, _ := post(t, newDecodeApp(), []byte("abc"), enc)
		assert.Equal(t, fiber.StatusUnsupportedMediaType, code, enc)
	}
}

func TestRequestDecodeIdentityIsPlain(t *testing.T) {
	code, out, enc := post(t, newDecodeApp(), []byte(`{"a":1}`), "identity")
	assert.Equal(t, 200, code)
	assert.Equal(t, "7", out)
	assert.Equal(t, "", enc)
}

func TestRequestDecodeBrokenBodyIsABadRequest(t *testing.T) {
	code, _, _ := post(t, newDecodeApp(), []byte("not gzip at all"), "gzip")
	assert.Equal(t, fiber.StatusBadRequest, code)
}

func TestRequestDecodeRunsBeforeTheRequestLog(t *testing.T) {
	// The request log reads the body, so it must see the decoded one.
	dir := t.TempDir()
	resetLokiSingleton()
	t.Cleanup(resetLokiSingleton)
	t.Setenv("LOKI_ENABLED", "true")
	t.Setenv("LOKI_JSON_PATH", dir)
	t.Cleanup(func() { GetLoki().Drain(); GetLoki().Close() })

	app := fiber.New()
	app.Use(NewRequestDecodeMiddleware(testDecodeLimit))
	app.Use(NewLokiMiddleware(LokiMiddlewareConfig{}))
	app.Post("/echo", func(c *fiber.Ctx) error { return c.SendString(strconv.Itoa(len(c.Body()))) })

	body := gzipBytes(t, gzipBytes(t, make([]byte, 8<<20)))
	code, _, _ := post(t, app, body, "gzip, gzip")
	assert.Equal(t, fiber.StatusUnsupportedMediaType, code)
}
