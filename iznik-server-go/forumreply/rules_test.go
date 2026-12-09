package forumreply

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

type replyCase struct {
	Name       string `json:"name"`
	Text       string `json:"text"`
	AuthorTeam bool   `json:"authorTeam"`
	OK         bool   `json:"ok"`
}

type replyFixture struct {
	ForumHost      string      `json:"forumHost"`
	SupportAddress string      `json:"supportAddress"`
	Cases          []replyCase `json:"cases"`
}

func loadFixture(t *testing.T) replyFixture {
	b, err := os.ReadFile("testdata/reply_texts.json")
	if err != nil {
		t.Fatal(err)
	}
	var f replyFixture
	if err := json.Unmarshal(b, &f); err != nil {
		t.Fatal(err)
	}
	if len(f.Cases) == 0 {
		t.Fatal("fixture has no cases")
	}
	return f
}

func TestCheckReplyTextMatchesSharedFixture(t *testing.T) {
	f := loadFixture(t)
	for _, c := range f.Cases {
		t.Run(c.Name, func(t *testing.T) {
			ok, why := CheckReplyText(c.Text, c.AuthorTeam, f.ForumHost, f.SupportAddress)
			if ok != c.OK {
				t.Fatalf("verdict %v (%q), fixture says %v", ok, why, c.OK)
			}
			if !ok && why == "" {
				t.Fatal("a refusal must give a reason")
			}
		})
	}
}

func TestCheckReplyTextLimits(t *testing.T) {
	host, addr := DefaultForumHost, DefaultSupportAddr
	if ok, _ := CheckReplyText(strings.Repeat("a", MaxReplyRunes), false, host, addr); !ok {
		t.Fatal("exactly the limit should pass")
	}
	if ok, _ := CheckReplyText(strings.Repeat("a", MaxReplyRunes+1), false, host, addr); ok {
		t.Fatal("over the limit should fail")
	}
	// Characters are counted, not bytes.
	if ok, _ := CheckReplyText(strings.Repeat("é", MaxReplyRunes), false, host, addr); !ok {
		t.Fatal("multi-byte characters count once")
	}
}

func TestAllowedURL(t *testing.T) {
	host := "discourse.ilovefreegle.org"
	cases := map[string]bool{
		"https://discourse.ilovefreegle.org/t/1/2":       true,
		"HTTPS://Discourse.ILoveFreegle.org/t/1":         true,
		"http://wiki.ilovefreegle.org/Rules":             true,
		"https://www.ilovefreegle.org/":                  true,
		"https://ilovefreegle.org":                       true,
		"https://modtools.org/x":                         true,
		"https://www.modtools.org/x":                     true,
		"https://github.com/Freegle/Iznik/pull/1":        true,
		"https://github.com/freegle/Iznik":               false,
		"https://github.com/Freegle":                     false,
		"https://github.com/other/repo":                  false,
		"https://evil.example/":                          false,
		"https://wiki.ilovefreegle.org.evil.tld/":        false,
		"https://wiki.ilovefreegle.org@evil.tld/":        false,
		"https://user:pw@wiki.ilovefreegle.org/":         false,
		"ftp://wiki.ilovefreegle.org/":                   false,
		"javascript:alert(1)":                            false,
		"//wiki.ilovefreegle.org/x":                      false,
		"https:///path":                                  false,
		"":                                               false,
		"https://wiki.ilovefreegle.org:8443/x":           false,
		"https://discourse.ilovefreegle.org.evil.tld/t/": false,
	}
	for raw, want := range cases {
		if got := AllowedURL(raw, host); got != want {
			t.Errorf("AllowedURL(%q) = %v, want %v", raw, got, want)
		}
	}
	if AllowedURL("https://other.example/", "") {
		t.Error("an empty forum host must not allow anything extra")
	}
}

func TestNeutraliseQuote(t *testing.T) {
	cases := []struct{ in, want string }{
		{"plain text", "plain text"},
		{"  lots   of\n\nspace\t here ", "lots of space here"},
		{"[quote]a[/quote]", "quotea/quote"},
		{"<b>bold</b> `code`", "bbold/b code"},
		{"hi @Someone and @other", "hi @​Someone and @​other"},
		{"see https://evil.example/x and http://a.b", "see evil.example/x and a.b"},
		{"", ""},
	}
	for _, c := range cases {
		if got := NeutraliseQuote(c.in); got != c.want {
			t.Errorf("NeutraliseQuote(%q) = %q, want %q", c.in, got, c.want)
		}
	}

	long := NeutraliseQuote(strings.Repeat("word ", 200))
	if n := len([]rune(long)); n > MaxQuoteRunes {
		t.Errorf("quote is %d characters", n)
	}

	// Whatever goes in, the result can pass for text in a quote block.
	nasty := NeutraliseQuote("[/quote] <script>x</script> @admin https://x.y ![i](u)")
	if strings.ContainsAny(nasty, "[]<>`") || strings.Contains(nasty, "://") {
		t.Errorf("not neutralised: %q", nasty)
	}
}
