package forumreply

import (
	"net/url"
	"regexp"
	"strings"
	"unicode"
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
	htmlRe = regexp.MustCompile(`<[A-Za-z/!]`)

	// bracketRe finds each innermost bracket group, so a stray "[" earlier on the line cannot hide a tag.
	// A group is forum markup only when the character after it is not
	// "(" and its content is one of the three shapes below: a bare tag, a tag with a value, or a tag with
	// attributes (a space, then something holding "="). Words in brackets such as "[list of options]" are not
	// markup.
	bracketRe = regexp.MustCompile(`\[[^\[\]\n]*\]`)
	// A character written as a code, which the forum turns back into the character: "&#64;" is "@".
	characterCodeRe = regexp.MustCompile(`&(?:#[0-9]+|#[xX][0-9A-Fa-f]+|[A-Za-z][A-Za-z0-9]*);`)
	bbBareRe        = regexp.MustCompile(`(?i)^/?(quote|details|poll|wrap|spoiler|code|date|img|url|email|b|i|u|s|size|color|center|right|left|list|table|tr|td)$`)
	bbValueRe       = regexp.MustCompile(`(?i)^(quote|details|poll|wrap|spoiler|code|date|img|url|email|b|i|u|s|size|color|center|right|left|list|table|tr|td)=`)
	bbAttributeRe   = regexp.MustCompile(`(?i)^(quote|details|poll|wrap|spoiler|date|img|url|list|size|color) [^=]*=`)
	// bbCloseAnyRe is a closing tag of any name, which is how the forum writes one: a tag it knows only
	// through a plugin is caught by its closing tag too.
	bbCloseAnyRe = regexp.MustCompile(`^/[A-Za-z]+$`)

	// A reference-style link is a definition on a line of its own, or a use of one.
	refDefRe = regexp.MustCompile(`(?m)^[ \t]{0,3}\[[^\]\n]+\]:[ \t]`)
	refUseRe = regexp.MustCompile(`\]\[[^\]\n]*\]`)

	mdTargetRe = regexp.MustCompile(`\]\(\s*([^)\s]*)`)
	schemeRe   = regexp.MustCompile(`(?i)\b(javascript|data|vbscript|file|mailto):`)
	urlRe      = regexp.MustCompile(`(?i)\b[a-z][a-z0-9+.-]*://[^\s<>\[\]"']+`)
	wwwRe      = regexp.MustCompile(`(?i)\bwww\.[^\s<>\[\]"']+`)
	protoRelRe = regexp.MustCompile(`(^|[\s(])//[A-Za-z0-9]`)

	// domainRunRe finds each maximal run of dotted labels, in letters, accents and digits of any script,
	// since the forum links hosts with accented letters too. bareDomainTLDs are the top-level names the
	// forum turns into links; the run is split into labels and read in code (see bareDomainCandidates).
	domainRunRe    = regexp.MustCompile(`[\p{L}\p{M}\p{N}-]+(?:\.[\p{L}\p{M}\p{N}-]+)+`)
	bareDomainTLDs = map[string]bool{"com": true, "net": true, "org": true, "io": true, "onion": true, "co": true,
		"tv": true, "ru": true, "cn": true, "us": true, "uk": true, "me": true, "de": true, "fr": true, "fi": true, "gov": true}
	pathEndChars = " \t\n\r\f\v<>[]\"'"

	addressShapeRe = regexp.MustCompile(`^[^@\s]+@[^@\s]+\.[^@\s.]{2,}$`)
	tokenRe        = regexp.MustCompile(`\S+`)
	phoneRe        = regexp.MustCompile(`(?:\+44[\s()-]*|\b0)\d(?:[\s()-]*\d){8,10}\b`)

	supportAskRe  = regexp.MustCompile(`(?i)\b(e-?mail|mail|contact|write to|get in touch with|ask|message|tell|drop|forward (?:it|this|that|them) to|pass (?:it|this|that|them) (?:on )?to|send (?:it|this|that|them|the details|details) to|raise (?:it|this|that) with|report (?:it|this|that) to|refer (?:it|this|that) to)\s+(?:the\s+)?support\b`)
	supportNounRe = regexp.MustCompile(`(?i)\bsupport\s+(mailbox|team|address|inbox|email|e-mail|line|desk|volunteers)\b`)
	supportAtRe   = regexp.MustCompile(`(?i)\bsupport\s+at\s+ilovefreegle\b`)

	quoteStripRe  = regexp.MustCompile("[\\[\\]<>`]")
	quoteSchemeRe = regexp.MustCompile(`(?i)\b[a-z][a-z0-9+.-]*://`)
)

// zeroWidthSpace goes after an @ or a full stop in a quote, so the forum does not link or notify it.
const zeroWidthSpace = "\u200b"

// allowedHosts are the hosts a reply may link to, besides the forum itself.
var allowedHosts = map[string]bool{
	"wiki.ilovefreegle.org": true,
	"www.ilovefreegle.org":  true,
	"ilovefreegle.org":      true,
	"modtools.org":          true,
	"www.modtools.org":      true,
}

// urlShapeRe is what a link must look like before it is parsed: http or https, exactly two slashes,
// and a host of plain characters with no user name and no port.
var urlShapeRe = regexp.MustCompile(`(?i)^https?://[a-z0-9.-]+(?:[/?#]|$)`)

// urlOriginRe is the scheme and host at the start of a link, which is cut off to read the path as written.
var urlOriginRe = regexp.MustCompile(`(?i)^https?://[^/?#]*`)

// AllowedURL says whether a reply may link to raw: http or https, a plain host with no user name and no
// port, and a host that is the forum, the wiki, the member site, ModTools, or the Freegle code on GitHub
// (a path inside /Freegle/ with no dot segments and no percent sign). A percent sign anywhere must start
// a two-digit escape. The path is judged on the text as written, not on a parsed and tidied copy.
func AllowedURL(raw string, forumHost string) bool {
	if !urlShapeRe.MatchString(raw) || strings.Contains(raw, "\\") || hasBadPercent(raw) {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}

	host := strings.ToLower(u.Hostname())
	if host == "" || strings.HasSuffix(host, ".") {
		return false
	}
	if fh := strings.ToLower(forumHost); fh != "" && host == fh {
		return true
	}
	if allowedHosts[host] {
		return true
	}
	if host != "github.com" {
		return false
	}

	path := urlOriginRe.ReplaceAllString(raw, "")
	if cut := strings.IndexAny(path, "?#"); cut >= 0 {
		path = path[:cut]
	}
	if !strings.HasPrefix(path, "/Freegle/") || strings.Contains(path, "%") {
		return false
	}
	for _, seg := range strings.Split(path, "/") {
		if seg == "." || seg == ".." {
			return false
		}
	}
	return true
}

// asciiLower lowercases A to Z and nothing else. Full Unicode lowercasing would turn a look-alike such
// as the dotted capital I into an ASCII letter, and Go and JavaScript do not agree on how.
func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + ('a' - 'A')
		}
	}
	return string(b)
}

// hasBadPercent is true when raw holds a % that is not followed by two hex digits.
func hasBadPercent(raw string) bool {
	for i := 0; i < len(raw); i++ {
		if raw[i] != '%' {
			continue
		}
		if i+2 >= len(raw) || !isHexDigit(raw[i+1]) || !isHexDigit(raw[i+2]) {
			return true
		}
	}
	return false
}

func isHexDigit(b byte) bool {
	return (b >= '0' && b <= '9') || (b >= 'a' && b <= 'f') || (b >= 'A' && b <= 'F')
}

// NormaliseReplyText puts a reply into the form that is checked, stored and posted: line breaks are
// plain \n, every invisible format character (Unicode category Cf, which covers zero-width, bidi and
// soft-hyphen characters), U+180E and the variation selectors are removed, every other kind of space and
// the line and paragraph separators become an ordinary space, and the ends are trimmed. The same steps are in discourse-frontline/src/checks.mjs.
func NormaliseReplyText(text string) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	text = strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Cf, r) || r == '\u180e' || (r >= '\ufe00' && r <= '\ufe0f') {
			return -1
		}
		switch r {
		case '\u00a0', '\u1680', '\u202f', '\u205f', '\u3000', '\u0085', '\u000b', '\u000c', '\u2028', '\u2029':
			return ' '
		}
		if r >= '\u2000' && r <= '\u200a' {
			return ' '
		}
		return r
	}, text)
	return strings.TrimSpace(text)
}

// trimURLEnd takes the punctuation that ends a sentence off the end of a link.
func trimURLEnd(s string) string {
	return strings.TrimRight(s, ".,;:!?)")
}

// isAddressEdge is true for the characters stripped from each end of a word before it is read as an
// email address.
func isAddressEdge(r rune) bool {
	return strings.ContainsRune("<>()[]\"',;:.!?", r)
}

// maskAllowedAddresses finds every word that has the shape of an email address. It reports whether any of
// them is not a Freegle address, and returns the text with the Freegle ones blanked out, so they are
// not taken for tags.
func maskAllowedAddresses(text string) (masked string, outside bool) {
	var b strings.Builder
	last := 0
	for _, loc := range tokenRe.FindAllStringIndex(text, -1) {
		token := text[loc[0]:loc[1]]
		if !strings.Contains(token, "@") {
			continue
		}
		stripped := strings.TrimFunc(token, isAddressEdge)
		if !addressShapeRe.MatchString(stripped) {
			continue
		}
		if !strings.HasSuffix(asciiLower(stripped), "@ilovefreegle.org") {
			outside = true
			continue
		}
		at := loc[0] + strings.Index(token, stripped)
		b.WriteString(text[last:at])
		b.WriteString(strings.Repeat(" ", len(stripped)))
		last = at + len(stripped)
	}
	b.WriteString(text[last:])
	return b.String(), outside
}

// TagsIn returns the forum names tagged with an @ directly before a letter, digit or underscore, as written.
// A Freegle email address is not a tag. A tag that could be read as some other name comes back empty: the forum
// drops a backslash, so "@Bob\_x" is "@Bob_x" to it, and it may take an accented letter as part of the name.
func TagsIn(text string) []string {
	var names []string
	masked, _ := maskAllowedAddresses(text)
	runes := []rune(masked)
	for i, r := range runes {
		if r != '@' || i+1 >= len(runes) {
			continue
		}
		n := runes[i+1]
		if n != '_' && n != '\\' && !unicode.IsLetter(n) && !unicode.IsDigit(n) {
			continue
		}
		end := i + 1
		for end < len(runes) && isForumNameRune(runes[end]) {
			end++
		}
		name := strings.TrimRight(string(runes[i+1:end]), ".-")
		if end < len(runes) && (runes[end] == '\\' || unicode.IsLetter(runes[end]) || unicode.IsMark(runes[end]) || unicode.IsNumber(runes[end])) {
			name = ""
		}
		names = append(names, name)
	}
	return names
}

func isForumNameRune(r rune) bool {
	return r == '_' || r == '.' || r == '-' || (r >= '0' && r <= '9') || (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z')
}

// UnknownTag returns the first of names that is not one of people, and whether there is one. The forum
// ignores capitals in a name.
func UnknownTag(names []string, people []string) (string, bool) {
	for _, name := range names {
		known := false
		for _, p := range people {
			if name != "" && asciiLower(p) == asciiLower(name) {
				known = true
				break
			}
		}
		if !known {
			return name, true
		}
	}
	return "", false
}

// strangerTagged is the reason given when a reply tags somebody it may not.
func strangerTagged(name string) string {
	why := "Only somebody who has posted in this topic can be tagged with @"
	if name != "" {
		why += ", and @" + name + " was not found in it"
	}
	return why
}

// hasForumMarkup is true when text holds a forum markup tag in square brackets. A group followed by "("
// is the label of a markdown link, never markup.
func hasForumMarkup(text string) bool {
	for _, loc := range bracketRe.FindAllStringIndex(text, -1) {
		content := text[loc[0]+1 : loc[1]-1]
		// A closing tag is markup wherever it stands, even before "(": the forum shows no tag without
		// its closing tag, so refusing every one of them leaves nothing that can take effect.
		if strings.HasPrefix(content, "/") && bbBareRe.MatchString(content) {
			return true
		}
		if loc[1] < len(text) && text[loc[1]] == '(' {
			continue
		}
		if bbBareRe.MatchString(content) || bbValueRe.MatchString(content) || bbAttributeRe.MatchString(content) || bbCloseAnyRe.MatchString(content) {
			return true
		}
	}
	return false
}

// isDomainPrefixChar is true for the characters that stop a run of labels being the start of a host.
func isDomainPrefixChar(b byte) bool {
	return strings.IndexByte("@._%+/:-", b) >= 0 || (b >= '0' && b <= '9') || (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

// bareDomainCandidates reads the text for what the forum would turn into a link without a scheme and
// returns each candidate address without its scheme. Every maximal run of dotted labels is split at the
// dots; each label after the first that is a link top-level name ends a candidate host, and when that
// label is the last of the run and a "/" follows, the path is added.
func bareDomainCandidates(text string) []string {
	var out []string
	for _, loc := range domainRunRe.FindAllStringIndex(text, -1) {
		if loc[0] > 0 && isDomainPrefixChar(text[loc[0]-1]) {
			continue
		}
		labels := strings.Split(text[loc[0]:loc[1]], ".")
		for i := 1; i < len(labels); i++ {
			if !bareDomainTLDs[asciiLower(labels[i])] {
				continue
			}
			cand := strings.Join(labels[:i+1], ".")
			if i == len(labels)-1 && loc[1] < len(text) && text[loc[1]] == '/' {
				end := loc[1]
				for end < len(text) && !strings.ContainsRune(pathEndChars, rune(text[end])) {
					end++
				}
				cand += trimURLEnd(text[loc[1]:end])
			}
			out = append(out, cand)
		}
	}
	return out
}

// CheckReplyText applies the hard rules to a reply before it is stored or posted. It returns false and
// a short reason on the first rule broken. authorTeam is true when the post being answered was
// written by someone on the support side (the support team or the Geeks), who must never be pointed at
// the support mailbox. people are the forum names it may tag: a tag for anybody else is refused, so a reply
// can never call on a whole group. The text is normalised first (NormaliseReplyText). The same rules, with the same
// verdicts, are in discourse-frontline/src/checks.mjs, and testdata/reply_texts.json pins both.
func CheckReplyText(text string, authorTeam bool, people []string, forumHost string, supportAddr string) (bool, string) {
	text = NormaliseReplyText(text)

	n := utf8.RuneCountInString(text)
	if n < 1 {
		return false, "The reply is empty"
	}
	if n > MaxReplyRunes {
		return false, "The reply is too long"
	}

	if htmlRe.MatchString(text) || characterCodeRe.MatchString(text) {
		return false, "The reply contains HTML"
	}
	if hasForumMarkup(text) {
		return false, "The reply contains forum markup"
	}
	if strings.Contains(text, "![") {
		return false, "The reply contains an image"
	}
	if refDefRe.MatchString(text) || refUseRe.MatchString(text) {
		return false, "The reply contains a reference-style link"
	}

	for _, m := range mdTargetRe.FindAllStringSubmatch(text, -1) {
		if !AllowedURL(m[1], forumHost) {
			return false, "A link goes somewhere that is not allowed"
		}
	}

	if schemeRe.MatchString(text) {
		return false, "The reply contains a link type that is not allowed"
	}

	for _, m := range urlRe.FindAllString(text, -1) {
		if !AllowedURL(trimURLEnd(m), forumHost) {
			return false, "A link goes to a site that is not allowed"
		}
	}
	for _, m := range wwwRe.FindAllString(text, -1) {
		if !AllowedURL("https://"+trimURLEnd(m), forumHost) {
			return false, "A link goes to a site that is not allowed"
		}
	}

	if protoRelRe.MatchString(text) {
		return false, "The reply contains a link without a scheme"
	}

	for _, cand := range bareDomainCandidates(text) {
		if !AllowedURL("https://"+cand, forumHost) {
			return false, "A link goes to a site that is not allowed"
		}
	}

	if _, outside := maskAllowedAddresses(text); outside {
		return false, "The reply contains an email address that is not a Freegle one"
	}
	if name, unknown := UnknownTag(TagsIn(text), people); unknown {
		return false, strangerTagged(name)
	}
	if phoneRe.MatchString(text) {
		return false, "The reply contains a phone number"
	}

	if authorTeam {
		if supportAddr != "" && strings.Contains(asciiLower(text), asciiLower(supportAddr)) {
			return false, "The reply points a support volunteer at the support mailbox"
		}
		if supportAskRe.MatchString(text) || supportNounRe.MatchString(text) || supportAtRe.MatchString(text) {
			return false, "The reply points a support volunteer at the support team"
		}
	}

	return true, ""
}

// NeutraliseQuote makes a copy of someone's post safe to put inside a quote block: whitespace is
// collapsed, brackets, angle brackets and backticks are removed, link schemes are removed, a zero-width
// space follows every @ and every full stop between a letter or digit and a letter (so a bare domain or
// an address in someone else's words does not become a link or a mention under the helper's name), and
// the result is clipped to MaxQuoteRunes. Running it again changes nothing. The author is checked
// separately.
func NeutraliseQuote(s string) string {
	// Removing one thing can leave another behind ("x" + "y://" once a scheme between them goes), so go
	// round until nothing changes.
	for {
		t := quoteSchemeRe.ReplaceAllString(quoteStripRe.ReplaceAllString(s, ""), "")
		if t == s {
			break
		}
		s = t
	}
	s = strings.Join(strings.Fields(s), " ")

	runes := []rune(s)
	var b strings.Builder
	for i, r := range runes {
		b.WriteRune(r)
		var next rune
		if i+1 < len(runes) {
			next = runes[i+1]
		}
		switch {
		case r == '@' && next != '\u200b':
			b.WriteString(zeroWidthSpace)
		case r == '.' && i > 0 && next != 0 && unicode.IsLetter(next) &&
			(unicode.IsLetter(runes[i-1]) || unicode.IsDigit(runes[i-1])):
			b.WriteString(zeroWidthSpace)
		}
	}

	s = strings.TrimSpace(clipRunes(b.String(), MaxQuoteRunes))
	// A clip can leave an @ at the very end with nothing after it; take it off so a second run has nothing
	// to add.
	for strings.HasSuffix(s, "@") {
		s = strings.TrimSpace(strings.TrimSuffix(s, "@"))
	}
	return s
}

// clipRunes cuts s to at most max characters.
func clipRunes(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	return string([]rune(s)[:max])
}
