package utils

import (
	"net/url"
	"regexp"
	"sync"

	"github.com/microcosm-cc/bluemonday"
)

// CleanVolunteerHTML keeps the formatting volunteers use in HTML they write for others to read, such as a
// community's description, and drops everything else: scripts, frames, event handlers, forms, and any
// address that is not http, https or mailto. The website, ModTools and the app all show such text as HTML,
// so the API cleans it when it is saved and again when it is read.
//
// Kept: paragraphs, headings, lists (with the editor's data-list), bold, italic, underline, links, images
// over https, line breaks, tables, class names for text and spacing, and simple values of the style properties in cssValue.
func CleanVolunteerHTML(s string) string {
	if s == "" {
		return s
	}
	volunteerPolicyOnce.Do(buildVolunteerPolicy)
	return volunteerPolicy.Sanitize(s)
}

var (
	volunteerPolicy     *bluemonday.Policy
	volunteerPolicyOnce sync.Once
)

// A size or a gap that a description could really want. Never less than nothing, and never big enough to matter to the
// rest of the page: a negative or a huge one could put the description on top of it.
const cssLength = `(0|[0-9]{0,2}(\.[0-9]+)?(px|pt|mm)?|[0-9]?(\.[0-9]+)?(em|rem|cm|in|ex|ch)|[0-9]{1,3}(\.[0-9]+)?%)`

// Each style property a volunteer may use, and the simple forms its value may take. Nothing here can hold
// url( or an expression.
var cssValue = map[string]*regexp.Regexp{
	"color":            regexp.MustCompile(`(?i)^(#[0-9a-f]{3,8}|rgba?\(\s*[0-9.%]+\s*,\s*[0-9.%]+\s*,\s*[0-9.%]+\s*(,\s*[0-9.%]+\s*)?\)|[a-z]+)$`),
	"background-color": regexp.MustCompile(`(?i)^(#[0-9a-f]{3,8}|rgba?\(\s*[0-9.%]+\s*,\s*[0-9.%]+\s*,\s*[0-9.%]+\s*(,\s*[0-9.%]+\s*)?\)|[a-z]+)$`),
	"font-size":        regexp.MustCompile(`(?i)^(` + cssLength + `|xx-small|x-small|small|medium|large|x-large|xx-large|smaller|larger)$`),
	"font-family":      regexp.MustCompile(`^[A-Za-z0-9 ,'"_-]+$`),
	"font-weight":      regexp.MustCompile(`(?i)^(normal|bold|bolder|lighter|[1-9]00)$`),
	"font-style":       regexp.MustCompile(`(?i)^(normal|italic|oblique)$`),
	"line-height":      regexp.MustCompile(`(?i)^(normal|` + cssLength + `)$`),
	"text-align":       regexp.MustCompile(`(?i)^(left|right|center|justify|start|end)$`),
	"text-decoration":  regexp.MustCompile(`(?i)^(none|underline|line-through|overline)( (underline|line-through|overline))*$`),
	"text-indent":      regexp.MustCompile(`(?i)^` + cssLength + `$`),
	"white-space":      regexp.MustCompile(`(?i)^(normal|nowrap|pre|pre-wrap|pre-line)$`),
}

var cssBox = regexp.MustCompile(`(?i)^(auto|` + cssLength + `)( (auto|` + cssLength + `)){0,3}$`)

// The editor's and a word processor's own classes, and the Bootstrap ones for text, colour, spacing, lists and boxes.
// Not those that place or size things: they could cover the page.
var volunteerClasses = func() *regexp.Regexp {
	const one = `(ql-[a-z-]+|Mso[A-Za-z]+|(text|fw|fst|fs|lh|bg|border|rounded|list|alert|badge|btn|table|[mp][trblxyse]?)(-[a-z0-9]+)*|ql-video|lead|small|h[1-6]|img-fluid)`
	return regexp.MustCompile(`^ *` + one + `( +` + one + `)* *$`)
}()

// A picture the editor put into the text itself. An SVG can hold script, so not that kind.
var embeddedPicture = regexp.MustCompile(`^data:image/(png|jpeg|gif|webp);base64,[A-Za-z0-9+/=]+$`)

func buildVolunteerPolicy() {
	p := bluemonday.NewPolicy()

	p.AllowElements("p", "br", "div", "span", "h1", "h2", "h3", "h4", "h5", "h6",
		"ul", "ol", "li", "b", "strong", "i", "em", "u", "s", "strike", "sub", "sup",
		"blockquote", "pre", "code", "hr", "small", "big", "center", "font",
		"table", "thead", "tbody", "tfoot", "tr", "td", "th", "caption")

	p.AllowAttrs("data-list").Matching(regexp.MustCompile(`^(bullet|ordered|checked|unchecked)$`)).OnElements("li")
	p.AllowAttrs("class").Matching(volunteerClasses).Globally()
	p.AllowAttrs("color").Matching(cssValue["color"]).OnElements("font")
	p.AllowAttrs("face").Matching(cssValue["font-family"]).OnElements("font")
	p.AllowAttrs("size").Matching(regexp.MustCompile(`^[+-]?[1-7]$`)).OnElements("font")
	p.AllowAttrs("align").Matching(cssValue["text-align"]).OnElements("p", "div", "h1", "h2", "h3", "h4", "h5", "h6", "td", "th")
	p.AllowAttrs("colspan", "rowspan").Matching(regexp.MustCompile(`^[0-9]{1,3}$`)).OnElements("td", "th")

	// Links: http, https, mailto, or a link within the site.
	p.AllowURLSchemes("http", "https", "mailto")
	p.AllowRelativeURLs(true)
	p.RequireParseableURLs(true)
	p.AllowAttrs("href").Matching(regexp.MustCompile(`(?i)^(https?:|mailto:|[^:]*$|[/?#])`)).OnElements("a")
	p.AllowAttrs("target").Matching(regexp.MustCompile(`^(_blank|_self|_parent|_top)$`)).OnElements("a")
	p.AllowAttrs("rel").Matching(regexp.MustCompile(`^[a-z ]+$`)).OnElements("a")
	p.AllowAttrs("title").Globally()

	// Images over https, or put in by the editor's own picture button.
	p.AllowAttrs("src").Matching(regexp.MustCompile(`^https://[^\s"'<>]+$`)).OnElements("img")
	p.AllowAttrs("src").Matching(embeddedPicture).OnElements("img")
	p.AllowAttrs("alt").OnElements("img")
	p.AllowAttrs("width", "height").Matching(regexp.MustCompile(`^[0-9]{1,4}(px|%)?$`)).OnElements("img")
	p.AllowElements("img")
	p.AllowURLSchemeWithCustomPolicy("data", func(u *url.URL) bool { return embeddedPicture.MatchString(u.String()) })

	// The editor's own video button, for the two sites it knows.
	p.AllowAttrs("src").Matching(regexp.MustCompile(`^https://(www\.youtube(-nocookie)?\.com/embed/|player\.vimeo\.com/video/)[A-Za-z0-9_-]+(\?[A-Za-z0-9_=&;%-]*)?$`)).OnElements("iframe")
	p.AllowAttrs("frameborder", "allowfullscreen").Matching(regexp.MustCompile(`^[a-z0-9]*$`)).OnElements("iframe")

	for prop, re := range cssValue {
		p.AllowStyles(prop).Matching(re).Globally()
	}
	// The short form is kept only when it is just a colour.
	p.AllowStyles("background").Matching(cssValue["background-color"]).Globally()
	for _, side := range []string{"", "-top", "-right", "-bottom", "-left"} {
		p.AllowStyles("margin" + side).Matching(cssBox).Globally()
		p.AllowStyles("padding" + side).Matching(cssBox).Globally()
	}

	volunteerPolicy = p
}
