package forumreply

import (
	"net/url"
	"regexp"
	"strings"
	"unicode/utf8"
)

// MaxReplyRunes is the longest reply the API accepts, in characters. The service drops anything over
// 1,500 itself, so a person has room to add a little before sending.
const MaxReplyRunes = 2000

// MaxQuoteRunes is the longest quote of the post being replied to.
const MaxQuoteRunes = 400

// DefaultForumHost and DefaultSupportAddr apply when the environment does not say otherwise.
const (
	DefaultForumHost   = "discourse.ilovefreegle.org"
	DefaultSupportAddr = "support@ilovefreegle.org"
)

var (
	htmlRe        = regexp.MustCompile(`<[A-Za-z/!]`)
	bbcodeRe      = regexp.MustCompile(`(?i)\[/?(quote|details|poll|wrap|spoiler|code|date|img|url|email|b|i|u|s|size|color|center|right|left|list|table|tr|td)\b[^\]]*\]`)
	mdTargetRe    = regexp.MustCompile(`\]\(\s*([^)\s]*)`)
	schemeRe      = regexp.MustCompile(`(?i)\b(javascript|data|vbscript|file|mailto):`)
	urlRe         = regexp.MustCompile(`(?i)\b[a-z][a-z0-9+.-]*://[^\s<>\[\]"']+`)
	wwwRe         = regexp.MustCompile(`(?i)\bwww\.[^\s<>\[\]"']+`)
	emailRe       = regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}`)
	mentionRe     = regexp.MustCompile(`(^|[^A-Za-z0-9._%+-])@[A-Za-z0-9_]`)
	phoneRe       = regexp.MustCompile(`(?:\+44[\s-]?|\b0)\d(?:[\s-]?\d){8,10}\b`)
	supportAskRe  = regexp.MustCompile(`(?i)\b(e-?mail|contact|write to|get in touch with|ask)\s+(the\s+)?support\b`)
	supportTeamRe = regexp.MustCompile(`(?i)\bsupport\s+(mailbox|team)\b`)
	quoteStripRe  = regexp.MustCompile("[\\[\\]<>`]")
	quoteSchemeRe = regexp.MustCompile(`(?i)\b[a-z][a-z0-9+.-]*://`)
)

// allowedHosts are the hosts a reply may link to, besides the forum itself.
var allowedHosts = map[string]bool{
	"wiki.ilovefreegle.org": true,
	"www.ilovefreegle.org":  true,
	"ilovefreegle.org":      true,
	"modtools.org":          true,
	"www.modtools.org":      true,
}

// AllowedURL says whether a reply may link to raw: http or https, no user info, and a host that is the
// forum, the wiki, the member site, ModTools, or the Freegle code on GitHub.
func AllowedURL(raw string, forumHost string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}

	scheme := strings.ToLower(u.Scheme)
	if scheme != "https" && scheme != "http" {
		return false
	}
	if u.User != nil {
		return false
	}
	// A port names a different service on the same machine, which nobody has vouched for.
	if u.Port() != "" {
		return false
	}

	host := strings.ToLower(u.Hostname())
	if host == "" {
		return false
	}
	if fh := strings.ToLower(forumHost); fh != "" && host == fh {
		return true
	}
	if allowedHosts[host] {
		return true
	}
	return host == "github.com" && strings.HasPrefix(u.Path, "/Freegle/")
}

// CheckReplyText applies the hard rules to a reply before it is stored or posted. It returns false and
// a short reason on the first rule broken. authorTeam is true when the post being answered was
// written by someone on the support team or the Geeks, who must never be pointed at the support
// mailbox. The same rules, with the same verdicts, are in discourse-frontline/src/checks.mjs, and
// testdata/reply_texts.json pins both.
func CheckReplyText(text string, authorTeam bool, forumHost string, supportAddr string) (bool, string) {
	text = strings.TrimSpace(text)

	n := utf8.RuneCountInString(text)
	if n < 1 {
		return false, "The reply is empty"
	}
	if n > MaxReplyRunes {
		return false, "The reply is too long"
	}

	if htmlRe.MatchString(text) {
		return false, "The reply contains HTML"
	}
	if bbcodeRe.MatchString(text) {
		return false, "The reply contains forum markup"
	}
	if strings.Contains(text, "![") {
		return false, "The reply contains an image"
	}

	for _, m := range mdTargetRe.FindAllStringSubmatch(text, -1) {
		target := m[1]
		lower := strings.ToLower(target)
		if !strings.HasPrefix(lower, "http://") && !strings.HasPrefix(lower, "https://") {
			return false, "A link goes somewhere that is not allowed"
		}
		if !AllowedURL(target, forumHost) {
			return false, "A link goes to a site that is not allowed"
		}
	}

	if schemeRe.MatchString(text) {
		return false, "The reply contains a link type that is not allowed"
	}

	for _, m := range urlRe.FindAllString(text, -1) {
		m = strings.TrimRight(m, ".,;:!?)")
		lower := strings.ToLower(m)
		if !strings.HasPrefix(lower, "http://") && !strings.HasPrefix(lower, "https://") {
			return false, "A link uses a type that is not allowed"
		}
		if !AllowedURL(m, forumHost) {
			return false, "A link goes to a site that is not allowed"
		}
	}
	for _, m := range wwwRe.FindAllString(text, -1) {
		m = strings.TrimRight(m, ".,;:!?)")
		if !AllowedURL("https://"+m, forumHost) {
			return false, "A link goes to a site that is not allowed"
		}
	}

	for _, m := range emailRe.FindAllString(text, -1) {
		domain := strings.ToLower(m[strings.LastIndex(m, "@")+1:])
		if domain != "ilovefreegle.org" {
			return false, "The reply contains an email address that is not a Freegle one"
		}
	}

	if mentionRe.MatchString(text) {
		return false, "The reply mentions someone with @"
	}
	if phoneRe.MatchString(text) {
		return false, "The reply contains a phone number"
	}

	if authorTeam {
		if supportAddr != "" && strings.Contains(strings.ToLower(text), strings.ToLower(supportAddr)) {
			return false, "The reply points a support volunteer at the support mailbox"
		}
		if supportAskRe.MatchString(text) || supportTeamRe.MatchString(text) {
			return false, "The reply points a support volunteer at the support team"
		}
	}

	return true, ""
}

// NeutraliseQuote makes a copy of someone's post safe to put inside a quote block: whitespace is
// collapsed, brackets, angle brackets and backticks are removed, a zero-width space follows every @
// so it cannot notify anyone, link schemes are removed so nothing becomes a link, and the result is
// clipped to MaxQuoteRunes. The author is checked separately.
func NeutraliseQuote(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	s = quoteStripRe.ReplaceAllString(s, "")
	s = quoteSchemeRe.ReplaceAllString(s, "")
	s = strings.ReplaceAll(s, "@", "@​")
	s = clipRunes(s, MaxQuoteRunes)
	return strings.TrimSpace(s)
}

// clipRunes cuts s to at most max characters.
func clipRunes(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	return string([]rune(s)[:max])
}
