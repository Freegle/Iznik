package main

import (
	"io"
	"math"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v2"
)

func TestParseLimit(t *testing.T) {
	cases := []struct {
		in   string
		max  float64
		want float64
		ok   bool
	}{
		{"15", 120, 15, true},
		{"12.5", 120, 12.5, true},
		{"120", 120, 120, true},
		{"121", 120, 0, false},
		{"0", 120, 0, false},
		{"-5", 120, 0, false},
		{"NaN", 120, 0, false},
		{"nan", 120, 0, false},
		{"Inf", 120, 0, false},
		{"-Inf", 120, 0, false},
		{"", 120, 0, false},
		{"abc", 120, 0, false},
	}
	for _, tc := range cases {
		got, ok := parseLimit(tc.in, tc.max)
		if ok != tc.ok || (ok && got != tc.want) {
			t.Errorf("parseLimit(%q, %v) = %v, %v; want %v, %v", tc.in, tc.max, got, ok, tc.want, tc.ok)
		}
	}
}

// queryValue runs one request through a tiny app and returns what the
// handler read from the query.
func queryValue(t *testing.T, url string, read func(c *fiber.Ctx) float64) float64 {
	t.Helper()
	app := fiber.New()
	var got float64
	app.Get("/q", func(c *fiber.Ctx) error {
		got = read(c)
		return c.SendStatus(200)
	})
	resp, err := app.Test(httptest.NewRequest("GET", url, nil))
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("%s: err=%v", url, err)
	}
	return got
}

func TestQueryMinutesFallsBackToDefault(t *testing.T) {
	read := func(c *fiber.Ctx) float64 { return queryMinutes(c, "minutes", 15, 120) }
	for url, want := range map[string]float64{
		"/q":                  15,
		"/q?minutes=30":       30,
		"/q?minutes=NaN":      15,
		"/q?minutes=Inf":      15,
		"/q?minutes=200":      15,
		"/q?minutes=-1":       15,
		"/q?minutes=nonsense": 15,
	} {
		if got := queryValue(t, url, read); got != want {
			t.Errorf("%s: got %v, want %v", url, got, want)
		}
	}
}

func TestParseFloatQueryNeverReturnsNonFinite(t *testing.T) {
	read := func(c *fiber.Ctx) float64 { return parseFloatQuery(c, "cap", 65, 1, 1000) }
	for url, want := range map[string]float64{
		"/q?cap=NaN":  65,
		"/q?cap=nan":  65,
		"/q?cap=Inf":  65,
		"/q?cap=-Inf": 65,
		"/q?cap=5000": 1000,
		"/q?cap=0":    1,
		"/q?cap=40":   40,
	} {
		if got := queryValue(t, url, read); got != want {
			t.Errorf("%s: got %v, want %v", url, got, want)
		}
	}
}

func TestSearchesRefuseNonFiniteOrHugeLimits(t *testing.T) {
	g := getTestGraph(t)
	lat, lng := 51.4545, -2.5879
	if n := len(Isochrone(g, lat, lng, 900).ReachedNodes); n == 0 {
		t.Fatal("a 15-minute isochrone reached nothing; the test graph is not loaded")
	}
	origin := nearestDriveNode(g, lat, lng)
	bad := []float32{float32(math.NaN()), float32(math.Inf(1)), maxSearchSeconds * 2}
	for _, lim := range bad {
		if n := len(Isochrone(g, lat, lng, lim).ReachedNodes); n != 0 {
			t.Errorf("Isochrone(%v) reached %d nodes", lim, n)
		}
		if n := len(multiSourceIsochrone(g, []NodeID{origin}, lim).ReachedNodes); n != 0 {
			t.Errorf("multiSourceIsochrone(%v) reached %d nodes", lim, n)
		}
		costs, _ := costToTargets(g, lat, lng, []NodeID{origin}, lim, [4]float64{-90, 90, -180, 180})
		if len(costs) != 0 {
			t.Errorf("costToTargets(%v) returned %d costs", lim, len(costs))
		}
		if r := FairnessIsochrone(g, lat, lng, lim, 0.5); r.FairnessScore != -1 {
			t.Errorf("FairnessIsochrone(%v) ran", lim)
		}
	}
}

// A limit that is not a number falls back to the route's default rather than
// lifting the limit, so the answer matches the default request.
func TestRoutesTreatNaNMinutesAsDefault(t *testing.T) {
	app := newInternalApp(t)
	get := func(url string) string {
		resp, err := app.Test(httptest.NewRequest("GET", url, nil), 30000)
		if err != nil {
			t.Fatalf("%s: %v", url, err)
		}
		b, _ := io.ReadAll(resp.Body)
		return string(b)
	}
	base := "lat=51.4545&lng=-2.5879"
	for _, r := range []struct{ path, param, def string }{
		{"/v1/isochrone", "minutes", "15"},
		{"/v1/fairness", "minutes", "15"},
	} {
		want := get(r.path + "?" + base + "&" + r.param + "=" + r.def)
		for _, v := range []string{"NaN", "Inf"} {
			if got := get(r.path + "?" + base + "&" + r.param + "=" + v); got != want {
				t.Errorf("%s %s=%s differs from the default answer", r.path, r.param, v)
			}
		}
	}
	// fairness=NaN is treated as 0.
	if a, b := get("/v1/fairness?"+base+"&fairness=NaN"), get("/v1/fairness?"+base+"&fairness=0"); a != b {
		t.Error("fairness=NaN differs from fairness=0")
	}
}

// A handler that panics answers 500 and the server carries on.
func TestPanickingHandlerAnswers500(t *testing.T) {
	for _, auth := range []bool{false, true} {
		app := newApp(getTestGraph(t), "", auth)
		app.Get("/boom", func(c *fiber.Ctx) error { panic("boom") })
		resp, err := app.Test(httptest.NewRequest("GET", "/boom", nil))
		if err != nil {
			t.Fatalf("auth=%v: %v", auth, err)
		}
		if resp.StatusCode != 500 {
			t.Errorf("auth=%v: status %d, want 500", auth, resp.StatusCode)
		}
		resp, err = app.Test(httptest.NewRequest("GET", "/health", nil))
		if err != nil || resp.StatusCode != 200 {
			t.Errorf("auth=%v: health after a panic: err=%v", auth, err)
		}
	}
}
