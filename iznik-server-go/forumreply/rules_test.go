package forumreply

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

type replyCase struct {
	Name       string   `json:"name"`
	Text       string   `json:"text"`
	AuthorTeam bool     `json:"authorTeam"`
	People     []string `json:"people"`
	OK         bool     `json:"ok"`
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
			ok, why := CheckReplyText(c.Text, c.AuthorTeam, c.People, f.ForumHost, f.SupportAddress)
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
	if ok, _ := CheckReplyText(strings.Repeat("a", MaxReplyRunes), false, nil, host, addr); !ok {
		t.Fatal("exactly the limit should pass")
	}
	if ok, _ := CheckReplyText(strings.Repeat("a", MaxReplyRunes+1), false, nil, host, addr); ok {
		t.Fatal("over the limit should fail")
	}
	// Characters are counted, not bytes.
	if ok, _ := CheckReplyText(strings.Repeat("é", MaxReplyRunes), false, nil, host, addr); !ok {
		t.Fatal("multi-byte characters count once")
	}
}

func TestAllowedURL(t *testing.T) {
	host := "discourse.ilovefreegle.org"
	cases := map[string]bool{
		"https://discourse.ilovefreegle.org/t/1/2":       true,
		"HTTPS://Discourse.ILoveFreegle.org/t/1":         true,
		"http://wiki.ilovefreegle.org/Rules":             true,
		"https://wiki.ilovefreegle.org?x=1":              true,
		"https://wiki.ilovefreegle.org#top":              true,
		"https://www.ilovefreegle.org/":                  true,
		"https://ilovefreegle.org":                       true,
		"https://modtools.org/x":                         true,
		"https://www.modtools.org/x":                     true,
		"https://github.com/Freegle/Iznik/pull/1":        true,
		"https://github.com/Freegle/Iznik/a..b":          true,
		"https://github.com/freegle/Iznik":               false,
		"https://github.com/Freegle":                     false,
		"https://github.com/other/repo":                  false,
		"https://github.com/Freegle/../other/repo":       false,
		"https://github.com/Freegle/./Iznik":             false,
		"https://github.com/Freegle/%2e%2e/other":        false,
		"https://github.com/Freegle/%2E%2E/other":        false,
		"https://github.com/Freegle/Iznik%2Fx":           false,
		"https://github.com/Freegle/Iznik%5Cx":           false,
		"https://github.com/Freegle/..":                  false,
		"https://evil.example/":                          false,
		"https://wiki.ilovefreegle.org.evil.tld/":        false,
		"https://wiki.ilovefreegle.org@evil.tld/":        false,
		"https://user:pw@wiki.ilovefreegle.org/":         false,
		"ftp://wiki.ilovefreegle.org/":                   false,
		"javascript:alert(1)":                            false,
		"//wiki.ilovefreegle.org/x":                      false,
		"https:///path":                                  false,
		"https:///wiki.ilovefreegle.org/Rules":           false,
		"https:/wiki.ilovefreegle.org/Rules":             false,
		"":                                               false,
		"https://wiki.ilovefreegle.org:8443/x":           false,
		"https://wiki.ilovefreegle.org:443/x":            false,
		"http://wiki.ilovefreegle.org:80/x":              false,
		"https://wiki.ilovefreegle.org.":                 false,
		"https://wiki.ilovefreegle.org./x":               false,
		"https://wiki.ilovefreegle.org:./x":              false,
		"https://wiki.ilovefreegle.org\\@evil.tld/":      false,
		"https://wiki.ilovefreegle.org/a\\b":             false,
		"https://wiki.ilovefreegle\u3002org/x":           false,
		"https://\uff57iki.ilovefreegle.org/x":           false,
		"https://wi\u00adki.ilovefreegle.org/x":          false,
		"https://wiki.ilovefreegle.org /x":               false,
		"https://wiki_x.ilovefreegle.org/x":              false,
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
	if !AllowedURL("https://Forum.Example/x", "forum.example") {
		t.Error("the forum host is matched without regard to case")
	}
}

func TestNormaliseReplyText(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"plain", "Hello there", "Hello there"},
		{"windows line breaks", "a\r\nb\rc\nd", "a\nb\nc\nd"},
		{"zero-width and soft hyphen removed", "a\u200bb\u200cc\u200dd\u2060e\ufefff\u00adg", "abcdefg"},
		{"other spaces become plain spaces", "a\u00a0b\u1680c\u2000d\u2009e\u200af\u202fg\u205fh\u3000i\u0085j\u000bk\u000cl", "a b c d e f g h i j k l"},
		{"newline and tab are kept", "a\n\tb", "a\n\tb"},
		{"ends trimmed", " \n\t a b \u00a0\u200b\n", "a b"},
		{"only invisible", "\u200b\ufeff\u00a0", ""},
		{"empty", "", ""},
	}
	for _, c := range cases {
		if got := NormaliseReplyText(c.in); got != c.want {
			t.Errorf("%s: NormaliseReplyText(%q) = %q, want %q", c.name, c.in, got, c.want)
		}
		if again := NormaliseReplyText(c.want); again != c.want {
			t.Errorf("%s: not idempotent: %q", c.name, again)
		}
	}
}

func TestCheckReplyTextNormalisesFirst(t *testing.T) {
	host, addr := DefaultForumHost, DefaultSupportAddr
	for _, bad := range []string{
		"Ring 07700\u00a0900123 now",
		"Ring 07700\u202f900123 now",
		"Over to @\u200bsomeone",
		"See https://evil\u200b.example/x",
		"See evil.\u200bcom/x",
	} {
		if ok, _ := CheckReplyText(bad, false, nil, host, addr); ok {
			t.Errorf("%q should be refused", bad)
		}
	}
	if ok, why := CheckReplyText("\u200b  \u00a0 ", false, nil, host, addr); ok || why == "" {
		t.Error("text that is only invisible characters is empty")
	}
}

func TestCheckReplyTextEdges(t *testing.T) {
	host, addr := DefaultForumHost, DefaultSupportAddr
	cases := []struct {
		name string
		text string
		team bool
		ok   bool
	}{
		{"a Freegle address in capitals", "Write to Mentors@ILoveFreegle.ORG please.", false, true},
		{"a Freegle address in brackets", "(mentors@ilovefreegle.org)", false, true},
		{"a Freegle address ending a sentence", "Write to mentors@ilovefreegle.org.", false, true},
		{"a subdomain of the Freegle address", "Write to mentors@mail.ilovefreegle.org.", false, false},
		{"the Freegle address then another", "mentors@ilovefreegle.org,jo@evil.example", false, false},
		{"an at sign with no domain", "mail jo@evil please", false, false},
		{"mention after punctuation", "ok-@moderator", false, false},
		{"mention after a percent sign", "x%@y", false, false},
		{"a mention beside an allowed address", "mentors@ilovefreegle.org @jo", false, false},
		{"a lone at sign", "Meet @ the pub", false, true},
		{"top-level name running into letters", "Open the post.Come back later.", false, true},
		{"top-level name followed by a hyphen", "See evil.com-x for it.", false, true},
		{"bare domain after a bracket", "(evil.com) is bad", false, false},
		{"bare domain with a trailing stop", "Try evil.com.", false, false},
		{"bare domain on the forum host", "See discourse.ilovefreegle.org/t/1.", false, true},
		{"bare domain on the wiki", "See wiki.ilovefreegle.org/Rules.", false, true},
		{"bare domain inside an allowed address", "mentors@ilovefreegle.org", false, true},
		{"a team writer and a support address in capitals", "Use SUPPORT@ilovefreegle.org", true, false},
		{"a team writer told to tell support", "Tell the support what you saw.", true, false},
		{"a team writer told to pass it on to support", "Pass it on to support.", true, false},
		{"the same line for someone outside the team", "Raise it with support, please.", false, true},
		{"a team writer and the support volunteers", "The support volunteers can check.", true, false},
	}
	for _, c := range cases {
		if ok, why := CheckReplyText(c.text, c.team, nil, host, addr); ok != c.ok {
			t.Errorf("%s: %q gave %v (%q), want %v", c.name, c.text, ok, why, c.ok)
		}
	}
}

func TestNeutraliseQuote(t *testing.T) {
	z := "\u200b"
	cases := []struct{ name, in, want string }{
		{"plain text", "plain text", "plain text"},
		{"whitespace collapsed", "  lots   of\n\nspace\t here ", "lots of space here"},
		{"brackets removed", "[quote]a[/quote]", "quotea/quote"},
		{"angle brackets and backticks removed", "<b>bold</b> `code`", "bbold/b code"},
		{"an at sign", "hi @Someone and @other", "hi @" + z + "Someone and @" + z + "other"},
		{"schemes removed and the host broken up", "see https://evil.example/x and http://a.b", "see evil." + z + "example/x and a." + z + "b"},
		{"a bare domain", "buy at cheap-pills.example/x now", "buy at cheap-pills." + z + "example/x now"},
		{"a www link", "go to www.spam.com today", "go to www." + z + "spam." + z + "com today"},
		{"an address", "mail jo@spam.org please", "mail jo@" + z + "spam." + z + "org please"},
		{"a full stop between sentences", "It ended.Then it began. Next one.", "It ended." + z + "Then it began. Next one."},
		{"a full stop after a digit", "3.x is out", "3." + z + "x is out"},
		{"a number with a point", "it cost 3.50 today", "it cost 3.50 today"},
		{"an ellipsis", "wait... what", "wait... what"},
		{"already broken up", "a@" + z + "b.c and x." + z + "y", "a@" + z + "b." + z + "c and x." + z + "y"},
		{"a scheme made by removing another", "x[https://]y://z", "z"},
		{"empty", "", ""},
	}
	for _, c := range cases {
		got := NeutraliseQuote(c.in)
		if got != c.want {
			t.Errorf("%s: NeutraliseQuote(%q) = %q, want %q", c.name, c.in, got, c.want)
		}
		if again := NeutraliseQuote(got); again != got {
			t.Errorf("%s: not idempotent: %q then %q", c.name, got, again)
		}
	}

	long := NeutraliseQuote(strings.Repeat("word ", 200))
	if n := len([]rune(long)); n > MaxQuoteRunes {
		t.Errorf("quote is %d characters", n)
	}

	// Whatever goes in, the result can pass for text in a quote block, and nothing in it links.
	nasty := NeutraliseQuote("[/quote] <script>x</script> @admin https://x.y ![i](u) www.a.com b@c.org")
	if strings.ContainsAny(nasty, "[]<>`") || strings.Contains(nasty, "://") {
		t.Errorf("not neutralised: %q", nasty)
	}
	for _, bare := range []string{"x.y", "a.com", "c.org", "b@c", "@admin"} {
		if strings.Contains(nasty, bare) {
			t.Errorf("%q still reads as a link or a mention in %q", bare, nasty)
		}
	}

	// A clip must not leave a bare @ that a second run would change.
	for pad := 380; pad < 400; pad++ {
		in := strings.Repeat("a", pad) + " @@@@@@@@@@@@@@@@@@@@@@@ x.y"
		once := NeutraliseQuote(in)
		if twice := NeutraliseQuote(once); twice != once {
			t.Errorf("pad %d: not idempotent after a clip", pad)
		}
		if len([]rune(once)) > MaxQuoteRunes {
			t.Errorf("pad %d: %d characters", pad, len([]rune(once)))
		}
	}
}

func TestCheckReplyTextForumMarkup(t *testing.T) {
	host, addr := DefaultForumHost, DefaultSupportAddr
	cases := []struct {
		text string
		ok   bool
	}{
		{"See [Email settings](https://www.ilovefreegle.org/settings).", true},
		{"Read the [Code of conduct](https://wiki.ilovefreegle.org/Code_of_conduct).", true},
		{"a [list of options] here", true},
		{"a stray [x [poll] hides nothing", false},
		{"[b ]bold[/b](https://www.ilovefreegle.org/help)", false},
		{"[/quote](https://www.ilovefreegle.org/help)", false},
		{"[quote ]words with no closing tag", true},
		{"[ul]one[/ul]", false},
		{"[sub]2[/sub]", false},
		{"Go to [/settings](https://www.ilovefreegle.org/settings) for that.", true},
		{"a [/ b] and a [/b ] are not closing tags", true},
		{"[x [quote=\"a\"]hi[x [/quote]", false},
		{"[[b]]hi", false},
		{"[a [b]", false},
		{"See [[1]](https://www.ilovefreegle.org/help) for more.", true},
		{"the [size of the photo] matters", true},
		{"[poll type=multiple results=always]", false},
		{"[quote name=Robin]", false},
		{"a [lists of options] here", true},
		{"a [Right to reply] note", true},
		{"Use [Details] here", false},
		{"[quote=\"a\"]x", false},
		{"[b]x[/b]", false},
		{"x [/quote]", false},
		{"[details=x]", false},
		{"[url=http://x]", false},
		{"[URL=http://x]", false},
		{"[size=5]", false},
		{"[spoiler x]", true},
		{"[spoiler x=1]", false},
		{"[spoiler]", false},
		{"[b](https://wiki.ilovefreegle.org/x)", true},
		{"[bold]", true},
	}
	for _, c := range cases {
		if ok, why := CheckReplyText(c.text, false, nil, host, addr); ok != c.ok {
			t.Errorf("%q gave %v (%q), want %v", c.text, ok, why, c.ok)
		}
	}
}

func TestCheckReplyTextBareDomainLabels(t *testing.T) {
	host, addr := DefaultForumHost, DefaultSupportAddr
	cases := []struct {
		text string
		ok   bool
	}{
		{"see evil.com.deals", false},
		{"see evil.com.coffee", false},
		{"see evil.co.uk-shop", false},
		{"see evil.com.uk1", false},
		{"see wiki.ilovefreegle.org.evil.net/x", false},
		{"Open the app.It then", true},
		{"Open the post.Then choose Edit.", true},
		{"e.g. this", true},
		{"it cost 10.50 today", true},
		{"see wiki.ilovefreegle.org/Rules.", true},
		{"see wiki.ilovefreegle.org/Rules)", true},
		{"see wiki.ilovefreegle.org/x/evil.com", true},
		{"see evil.com/x", false},
		{"see a.evil.org", false},
	}
	for _, c := range cases {
		if ok, why := CheckReplyText(c.text, false, nil, host, addr); ok != c.ok {
			t.Errorf("%q gave %v (%q), want %v", c.text, ok, why, c.ok)
		}
	}
}

func TestCheckReplyTextFoldsOnlyASCIICase(t *testing.T) {
	host, addr := DefaultForumHost, DefaultSupportAddr
	cases := []struct {
		text string
		team bool
		ok   bool
	}{
		// A dotted capital I is not an "i": this is not a link the forum would make, and not our domain.
		{"see evil.\u0130o now", false, true},
		{"Write to helper@\u0130lovefreegle.org", false, false},
		{"Write to HELPER@ILOVEFREEGLE.ORG", false, true},
		{"see evil.COM now", false, false},
		{"visit cafe\u0301.com today", false, false},
		{"You could email SUPPORT@ILOVEFREEGLE.ORG about it.", true, false},
	}
	for _, c := range cases {
		if ok, why := CheckReplyText(c.text, c.team, nil, host, addr); ok != c.ok {
			t.Errorf("%q gave %v (%q), want %v", c.text, ok, why, c.ok)
		}
	}
	if got := asciiLower("ABC-\u0130-xyz"); got != "abc-\u0130-xyz" {
		t.Errorf("asciiLower gave %q", got)
	}
}

func TestAllowedURLPercentEscapes(t *testing.T) {
	host := DefaultForumHost
	cases := map[string]bool{
		"https://wiki.ilovefreegle.org/a%zz":            false,
		"https://wiki.ilovefreegle.org/100%":            false,
		"https://wiki.ilovefreegle.org/a?x=%zz":         false,
		"https://wiki.ilovefreegle.org/a%20b":           true,
		"https://github.com/Freegle/Iznik/a%20b":        false,
		"https://github.com/%46reegle/x":                false,
		"https://github.com/Freegle/Iznik/pull/1?x=%20": true,
	}
	for raw, want := range cases {
		if got := AllowedURL(raw, host); got != want {
			t.Errorf("AllowedURL(%q) = %v, want %v", raw, got, want)
		}
	}
}

func TestNormaliseReplyTextFormatCharacters(t *testing.T) {
	cases := map[string]string{
		"supp\u200eort":        "support",
		"a\u202ab\u202ec":      "abc",
		"a\u2061b\u2064c":      "abc",
		"a\u180eb":             "ab",
		"a\ufe0fb\ufe00c":      "abc",
		"a\u2028b\u2029c":      "a b c",
		"x\u00adyz\u2060":      "xyz",
		"keep\ttabs\nand text": "keep\ttabs\nand text",
	}
	for in, want := range cases {
		if got := NormaliseReplyText(in); got != want {
			t.Errorf("NormaliseReplyText(%q) = %q, want %q", in, got, want)
		}
	}

	host, addr := DefaultForumHost, DefaultSupportAddr
	if ok, _ := CheckReplyText("Tell the supp\u200eort team", true, nil, host, addr); ok {
		t.Error("a bidi mark inside support team must not hide it")
	}
	if ok, _ := CheckReplyText("see evil\u200e.com", false, nil, host, addr); ok {
		t.Error("a bidi mark inside a domain must not hide it")
	}
	if ok, _ := CheckReplyText("x\u2028//evil.com", false, nil, host, addr); ok {
		t.Error("a line separator before // must read as a space")
	}
	if ok, _ := CheckReplyText("ask\u2028support", true, nil, host, addr); ok {
		t.Error("a line separator is a space for the support phrases")
	}
}

func TestTagsIn(t *testing.T) {
	for text, want := range map[string]string{
		"@Derek_Sample, and (@Jo.Smith). Then @jax-":    "Derek_Sample|Jo.Smith|jax",
		"Meet @ the pub, 5 @ 20p":                       "",
		"Write to mentors@ilovefreegle.org about @Jax.": "Jax",
		"@Émilie": "",
	} {
		if got := strings.Join(TagsIn(text), "|"); got != want {
			t.Errorf("%q gave %q, want %q", text, got, want)
		}
	}
	if n := len(TagsIn("@Émilie")); n != 1 {
		t.Errorf("a tag no forum name can match must still count as one, got %d", n)
	}
}

func TestARefusedTagIsNamed(t *testing.T) {
	_, why := CheckReplyText("@Jax and @moderators, can you look?", false, []string{"jax"}, DefaultForumHost, DefaultSupportAddr)
	if !strings.Contains(why, "@moderators") || strings.Contains(why, "@Jax") {
		t.Errorf("the reason should name the tag that was refused: %q", why)
	}
}
