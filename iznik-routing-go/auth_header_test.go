package main

import (
	"io"
	"net/http/httptest"
	"strings"
	"testing"
)

// ModTools sends the session token in the Authorization header, so a browser on another origin
// must be told in the preflight that it may send it, and the /v1 routes must accept it there.
func TestTokenInAuthorizationHeader(t *testing.T) {
	app := newExternalApp(t)

	pre := httptest.NewRequest("OPTIONS", "/v1/isochrone", nil)
	pre.Header.Set("Origin", "https://modtools.example.com")
	pre.Header.Set("Access-Control-Request-Method", "GET")
	pre.Header.Set("Access-Control-Request-Headers", "authorization")
	resp, err := app.Test(pre)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode >= 300 {
		t.Fatalf("preflight status %d", resp.StatusCode)
	}
	if got := strings.ToLower(resp.Header.Get("Access-Control-Allow-Headers")); !strings.Contains(got, "authorization") {
		t.Fatalf("preflight allows headers %q, want authorization", got)
	}

	tok := makeJWT(t, "12345", "67890")
	for _, value := range []string{tok, `"` + tok + `"`} {
		req := httptest.NewRequest("GET", "/v1/isochrone?lat=51.4545&lng=-2.5879&minutes=5", nil)
		req.Header.Set("Authorization", value)
		resp, err := app.Test(req, 30000)
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != 200 {
			body, _ := io.ReadAll(resp.Body)
			t.Errorf("token in the header (%q): status %d: %s", value[:1], resp.StatusCode, body)
		}
	}
}
