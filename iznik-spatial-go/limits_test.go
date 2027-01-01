package main

import (
	"bytes"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v2"
	fiberrecover "github.com/gofiber/fiber/v2/middleware/recover"
)

func TestValidLngLat(t *testing.T) {
	for _, c := range []struct {
		lng, lat string
		ok       bool
	}{
		{"-2.58", "51.45", true},
		{"NaN", "51.45", false},
		{"-2.58", "NaN", false},
		{"Inf", "51.45", false},
		{"-2.58", "-Inf", false},
		{"200", "51.45", false},
		{"-2.58", "95", false},
	} {
		app := fiber.New()
		var ok bool
		app.Get("/q", func(ctx *fiber.Ctx) error {
			_, _, ok = queryLngLat(ctx)
			return nil
		})
		if _, err := app.Test(httptest.NewRequest("GET", "/q?lng="+c.lng+"&lat="+c.lat, nil)); err != nil {
			t.Fatal(err)
		}
		if ok != c.ok {
			t.Errorf("lng=%s lat=%s: ok=%v, want %v", c.lng, c.lat, ok, c.ok)
		}
	}
}

func TestVectorizeRefusesNonFiniteTolerance(t *testing.T) {
	app := buildPublicApp(newServer(nil, t.TempDir(), nil))
	cells, err := rasterizeWKT("POLYGON((0 0,0.003 0,0.003 0.003,0 0.003,0 0))")
	if err != nil {
		t.Fatal(err)
	}
	for tol, want := range map[string]int{"0": 200, "NaN": 400, "Inf": 400} {
		req := httptest.NewRequest("POST", "/v1/reach/vectorize?tolerance="+tol, bytes.NewReader(cells))
		resp, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != want {
			t.Errorf("tolerance=%s: status %d, want %d", tol, resp.StatusCode, want)
		}
	}
}

// A handler that panics answers 500 and the server carries on, on both apps.
func TestPanickingHandlerAnswers500(t *testing.T) {
	srv := newServer(nil, t.TempDir(), nil)
	for name, app := range map[string]*fiber.App{"public": buildPublicApp(srv), "admin": buildAdminApp(srv)} {
		app.Get("/boom", func(c *fiber.Ctx) error { panic("boom") })
		resp, err := app.Test(httptest.NewRequest("GET", "/boom", nil))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if resp.StatusCode != 500 {
			t.Errorf("%s: status %d, want 500", name, resp.StatusCode)
		}
	}
}

// A form body whose key carries a huge slice index is refused by the parser
// rather than making it allocate the slice.
func TestFormBodyWithHugeIndexDoesNotPanic(t *testing.T) {
	app := fiber.New()
	app.Use(fiberrecover.New())
	app.Post("/form", func(c *fiber.Ctx) error {
		var req struct {
			Items []struct {
				Name string `form:"name"`
			} `form:"items"`
		}
		_ = c.BodyParser(&req)
		return c.SendStatus(200)
	})
	for _, body := range []string{"items[1099511627776][name]=x", "items.1099511627776.name=x"} {
		req := httptest.NewRequest("POST", "/form", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp, err := app.Test(req)
		if err != nil {
			t.Fatalf("%s: %v", body, err)
		}
		if resp.StatusCode != 200 {
			t.Errorf("%s: status %d, want 200", body, resp.StatusCode)
		}
	}
}
