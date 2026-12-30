package misc

import (
	"encoding/base64"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

const testKey = "0123456789abcdef0123456789abcdef"

func TestRedactSecretsLoginLink(t *testing.T) {
	in := "https://www.example.com/settings?u=42&k=" + testKey + "&src=digest&utm_source=mail"
	out := RedactSecrets(in)
	assert.NotContains(t, out, testKey)
	assert.Equal(t, "https://www.example.com/settings?u=42&k=[redacted]&src=digest&utm_source=mail", out)
}

func TestRedactSecretsKeyFirstInQuery(t *testing.T) {
	out := RedactSecrets("/unsubscribe?k=" + testKey + "&u=42")
	assert.Equal(t, "/unsubscribe?k=[redacted]&u=42", out)
}

func TestRedactSecretsHtmlAndJsonEscapedAmpersands(t *testing.T) {
	out := RedactSecrets(`<a href="https://example.com/?u=42&amp;k=` + testKey + `&amp;src=x">`)
	assert.NotContains(t, out, testKey)
	assert.Contains(t, out, "src=x")

	line, _ := json.Marshal(map[string]string{"url": "https://example.com/?u=42&k=" + testKey + "&src=x"})
	assert.Contains(t, string(line), `\u0026k=`)
	out = RedactSecrets(string(line))
	assert.NotContains(t, out, testKey)
	assert.Contains(t, out, `\u0026src=x`)
	var back map[string]string
	assert.NoError(t, json.Unmarshal([]byte(out), &back), "the line must still be valid JSON")
}

func TestRedactSecretsPercentEncodedInsideAnotherAddress(t *testing.T) {
	inner := "https://www.example.com/settings?u=42&k=" + testKey + "&src=chat"
	outer := "https://api.example.com/e/d/r/1?dest=" + url.QueryEscape(inner)
	out := RedactSecrets(outer)
	assert.NotContains(t, out, testKey)
	assert.Contains(t, out, "src%3Dchat")

	twice := "https://x.example.com/?next=" + url.QueryEscape(outer)
	assert.NotContains(t, RedactSecrets(twice), testKey)
}

func TestRedactSecretsOtherQueryNames(t *testing.T) {
	for _, name := range []string{"jwt", "token", "persistent", "sso", "sig", "uid", "partner", "key", "edittoken", "proof", "newpassword", "password", "secret", "rt", "validatekey", "confirmkey"} {
		out := RedactSecrets("https://example.com/path?id=7&" + name + "=" + testKey + "&src=x")
		assert.NotContains(t, out, testKey, name)
		assert.Contains(t, out, "id=7", name)
		assert.Contains(t, out, "src=x", name)
	}
	// Names are matched case-insensitively.
	assert.NotContains(t, RedactSecrets("/x?K="+testKey), testKey)
}

// Every secret, after every way of writing the character before it and the equals sign.
func TestRedactSecretsEveryWayOfWritingIt(t *testing.T) {
	for _, sep := range []string{"?", "&", "&amp;", `\u0026`, "%3F", "%3f", "%26", "%253F", "%253f", "%2526"} {
		for _, eq := range []string{"=", "%3D", "%3d", "%253D"} {
			for name := range redactParamNames {
				in := "https://www.example.com/x?url=https%3A%2F%2Fwww.example.com%2Fsettings" + sep + name + eq + testKey
				assert.NotContains(t, RedactSecrets(in), testKey, in)
			}
		}
	}
}

func TestRedactSecretsKeysInPaths(t *testing.T) {
	cases := []string{
		"https://www.example.com/settings/confirmmail/" + testKey,
		"https://www.example.com/clearance/update/" + testKey + "?src=x",
		"/api/bulkoffer/update/" + testKey,
		"https://www.example.com/one-click-unsubscribe/42/" + testKey + "?confirm=1",
		"unsubscribe-42-" + testKey + "-digest@users.example.com",
		"mailto:unsubscribe-42-" + testKey + "-all@users.example.com?subject=x",
		"https://x.example.com/?next=" + url.QueryEscape("https://www.example.com/settings/confirmmail/"+testKey),
	}
	for _, c := range cases {
		out := RedactSecrets(c)
		assert.NotContains(t, out, testKey, c)
	}
	assert.Equal(t, "unsubscribe-42-[redacted]-digest@users.example.com",
		RedactSecrets("unsubscribe-42-"+testKey+"-digest@users.example.com"))
	assert.Equal(t, "/api/bulkoffer/update/[redacted]", RedactSecrets("/api/bulkoffer/update/"+testKey))
}

func TestRedactSecretsLeavesOrdinaryTextAlone(t *testing.T) {
	cases := []string{
		"https://www.example.com/browse?rank=3&walk=1&link=abc&u=42&src=digest",
		"https://www.example.com/message/123?utm_campaign=x&utm_medium=email",
		"I'd like the sofa, can I collect on Tuesday? k=fine by me",
		"Keep the key under the mat",
		"/api/message/123",
		"/unsubscribe/42",
		"",
	}
	for _, c := range cases {
		// "k=fine by me" has no ? or & before it, so it is a sentence, not a query.
		assert.Equal(t, c, RedactSecrets(c), c)
	}
}

func TestRedactSecretsIdempotent(t *testing.T) {
	once := RedactSecrets("/x?u=1&k=" + testKey)
	assert.Equal(t, once, RedactSecrets(once))
}

func TestTruncateStringCleansBeforeCutting(t *testing.T) {
	// A key that straddles the cut must not leave its first half behind.
	prefix := strings.Repeat("a", maxStringLength-10) + "?k="
	out := truncateString(prefix + testKey)
	assert.NotContains(t, out, testKey[:7])
}

func TestTruncateMapRedactsNewPassword(t *testing.T) {
	out := truncateMap(map[string]interface{}{"newpassword": "abcd1234", "haspassword": true})
	assert.Equal(t, redactedValue, out["newpassword"])
	assert.Equal(t, true, out["haspassword"])
}

func BenchmarkRedactSecretsNoCandidate(b *testing.B) {
	line := `{"endpoint":"/api/message/123","duration_ms":12,"user_id":42,"query_params":{"id":"123","modtools":"false"},"response_body":{"subject":"OFFER: Sofa (Town AB1)","textbody":"` + strings.Repeat("A nice sofa, collect soon. ", 40) + `"}}`
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		RedactSecrets(line)
	}
}

func BenchmarkRedactSecretsWithKey(b *testing.B) {
	line := `{"endpoint":"/api/clientlog","entry":{"url":"https://www.example.com/settings?u=42\u0026k=` + testKey + `\u0026src=digest"},"text":"` + strings.Repeat("ordinary words ", 60) + `"}`
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		RedactSecrets(line)
	}
}

// Every writer to the log store goes through RedactSecrets: browser entries, request and
// response bodies, query parameters and response headers.
func TestLoggedLinesHoldNoSecrets(t *testing.T) {
	dir := t.TempDir()
	l := newDirectEnabledClient(dir)
	link := "https://www.example.com/settings?u=42&k=" + testKey + "&src=digest"

	l.LogClientEntry("info", "page_view", map[string]interface{}{
		"url":      link,
		"referrer": "https://mail.example.com/?next=" + url.QueryEscape(link),
		"message":  strings.Repeat("x", 9000),
	})
	l.LogApiRequestFull("v2", "GET", "/api/e/d/r/abc", 302, 1, nil, nil,
		map[string]string{"url": base64.StdEncoding.EncodeToString([]byte(link)), "p": "button"},
		nil, map[string]interface{}{"url": link, "newpassword": "plainpass99"})
	l.LogApiHeaders("v2", "GET", "/api/bulkoffer/update/"+testKey, nil,
		map[string]string{"Location": link, "Content-Type": "text/html"}, nil, "r1")
	l.Close()

	files, _ := filepath.Glob(filepath.Join(dir, "*.log"))
	assert.Len(t, files, 1)
	raw, _ := os.ReadFile(files[0])
	text := string(raw)
	assert.NotContains(t, text, testKey)
	assert.NotContains(t, text, "plainpass99")
	// The tracked link's destination is logged readable, without its key.
	assert.Contains(t, text, `settings?u=42\u0026k=[redacted]\u0026src=digest`)
	for _, line := range strings.Split(strings.TrimSpace(text), "\n") {
		var v map[string]interface{}
		assert.NoError(t, json.Unmarshal([]byte(line), &v), line)
	}
}

// A secret is hidden by the name of its field too, in the query, in what was sent and in the answer.
func TestLoggedFieldsHoldNoSecrets(t *testing.T) {
	names := []string{"partnerkey", "tnkey", "signinproof", "loginlink"}
	for name := range redactParamNames {
		names = append(names, name)
	}
	dir := t.TempDir()
	l := newDirectEnabledClient(dir)
	for _, name := range names {
		body := map[string]interface{}{"id": 7, name: testKey, "inner": map[string]interface{}{name: testKey}}
		l.LogApiRequestFull("v2", "GET", "/api/amp/chat/5", 200, 1, nil, nil, map[string]string{"exp": "1999999999", name: testKey}, body, body)
	}
	l.Close()

	files, _ := filepath.Glob(filepath.Join(dir, "*.log"))
	assert.Len(t, files, 1)
	raw, _ := os.ReadFile(files[0])
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		assert.NotContains(t, line, testKey)
	}
	assert.Contains(t, string(raw), "1999999999", "the other values are still there")
}

// A simple timing, since every API request's log line goes through RedactSecrets. The
// bound is loose so a busy test machine does not fail it; the figures are in the test output.
func TestRedactSecretsTiming(t *testing.T) {
	for _, c := range []struct {
		name string
		run  func(*testing.B)
	}{
		{"no candidate", BenchmarkRedactSecretsNoCandidate},
		{"with key", BenchmarkRedactSecretsWithKey},
	} {
		r := testing.Benchmark(c.run)
		t.Logf("RedactSecrets %s: %d ns/op, %d allocs/op, %d B/op", c.name, r.NsPerOp(), r.AllocsPerOp(), r.AllocedBytesPerOp())
		assert.Less(t, r.NsPerOp(), int64(500000), c.name)
	}
}

func TestMayHoldSecretParam(t *testing.T) {
	assert.True(t, mayHoldSecretParam("/x?u=1&k=abc"))
	assert.True(t, mayHoldSecretParam("x%26K%3Dabc"))
	assert.True(t, mayHoldSecretParam("x%2526k%253Dabc"))
	assert.False(t, mayHoldSecretParam("/x?rank=1&walk=2 a=b"))
	assert.False(t, mayHoldSecretParam("no equals here"))
}
