package utils

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestCleanVolunteerHTMLKeepsFormatting(t *testing.T) {
	kept := []string{
		`<p>Welcome to <b>Exampletown</b> Freegle.</p>`,
		`<h2>Rules</h2><ol><li data-list="ordered">Be nice</li><li data-list="bullet">No selling</li></ol>`,
		`<p><strong>Bold</strong> <em>italic</em> <u>underlined</u> <i>i</i><br>next line</p>`,
		`<p><a href="https://www.example.com/page" target="_blank" rel="noopener noreferrer">a link</a></p>`,
		`<p><a href="mailto:volunteers@example.com">mail us</a> or <a href="/give">give</a></p>`,
		`<p><img src="https://www.example.com/logo.png" alt="logo"></p>`,
		`<p class="ql-align-center">centred</p>`,
	}
	for _, in := range kept {
		assert.Equal(t, in, CleanVolunteerHTML(in), in)
	}
}

func TestCleanVolunteerHTMLKeepsSimpleStyles(t *testing.T) {
	in := `<p style="color: rgb(0, 0, 255); background-color: #ffeeaa; font-size: 14pt; font-family: Arial, sans-serif; ` +
		`font-weight: bold; font-style: italic; line-height: 1.5; text-align: center; text-decoration: underline; ` +
		`text-indent: 10px; margin: 0px 0px 10px; padding-left: 4px">x</p>`
	out := CleanVolunteerHTML(in)
	for _, prop := range []string{"color: rgb(0, 0, 255)", "background-color: #ffeeaa", "font-size: 14pt",
		"font-family: Arial, sans-serif", "font-weight: bold", "font-style: italic", "line-height: 1.5",
		"text-align: center", "text-decoration: underline", "text-indent: 10px", "margin: 0px 0px 10px",
		"padding-left: 4px"} {
		assert.Contains(t, out, prop)
	}
}

// Text pasted from a word processor keeps its spacing this way, and often has a plain white background.
func TestCleanVolunteerHTMLKeepsSpacingAndPlainBackground(t *testing.T) {
	assert.Equal(t, `<span style="white-space: pre-wrap">a  b</span>`, CleanVolunteerHTML(`<span style="white-space: pre-wrap;">a  b</span>`))
	assert.Equal(t, `<p style="background: white">a</p>`, CleanVolunteerHTML(`<p style="background: white">a</p>`))
	assert.Equal(t, `<p>a</p>`, CleanVolunteerHTML(`<p style="background: url(https://www.example.com/x.png)">a</p>`))
	assert.Equal(t, `<p>a</p>`, CleanVolunteerHTML(`<p style="background: white url(https://www.example.com/x.png)">a</p>`))
}

// Classes can do what the styles may not, such as covering the page, so only those for text, colour and spacing stay.
func TestCleanVolunteerHTMLKeepsTextClassesOnly(t *testing.T) {
	for _, kept := range []string{"ql-align-center", "MsoNormal", "text-center text-danger", "fw-bold mt-3", "list-unstyled", "alert alert-info"} {
		in := `<p class="` + kept + `">a</p>`
		assert.Equal(t, in, CleanVolunteerHTML(in))
	}
	for _, dropped := range []string{"position-fixed", "fixed-top", "sticky-top", "text-center position-absolute", "w-100", "vh-100", "stretched-link", "z-3", "modal", "d-none"} {
		assert.Equal(t, `<p>a</p>`, CleanVolunteerHTML(`<p class="`+dropped+`">a</p>`), dropped)
	}
}

func TestCleanVolunteerHTMLDropsActiveContent(t *testing.T) {
	cases := map[string]string{
		`<p>Hi<script>alert(1)</script></p>`:                              `<p>Hi</p>`,
		`<img src="https://www.example.com/x.png" onerror="alert(1)">`:    `<img src="https://www.example.com/x.png">`,
		`<a href="javascript:alert(1)">x</a>`:                             `x`,
		`<iframe src="https://www.example.com/"></iframe><p>a</p>`:        `<p>a</p>`,
		`<img src="http://www.example.com/x.png">`:                        ``,
		`<p onclick="x()">a</p>`:                                          `<p>a</p>`,
		`<form action="https://www.example.com/"><input name="p"></form>`: ``,
		`<svg onload="alert(1)"></svg>`:                                   ``,
		`<a href="data:text/html,x">x</a>`:                                `x`,
	}
	for in, want := range cases {
		assert.Equal(t, want, CleanVolunteerHTML(in), in)
	}
}

func TestCleanVolunteerHTMLDropsUnsafeStyles(t *testing.T) {
	in := `<div style="position: fixed; display: block; width: 100%; height: 100%; z-index: 9999; ` +
		`transform: scale(2); background-image: url(https://www.example.com/x.png); color: red; mso-bidi-font-weight: normal">a</div>`
	out := CleanVolunteerHTML(in)
	assert.Contains(t, out, "color: red")
	for _, gone := range []string{"position", "display", "width", "height", "z-index", "transform", "url(", "mso-"} {
		assert.False(t, strings.Contains(out, gone), "%s should be gone from %s", gone, out)
	}
	assert.NotContains(t, CleanVolunteerHTML(`<p style="color: expression(alert(1))">a</p>`), "expression")
	assert.NotContains(t, CleanVolunteerHTML(`<p style="background-color: url(x)">a</p>`), "url")
}

func TestCleanVolunteerHTMLEmpty(t *testing.T) {
	assert.Equal(t, "", CleanVolunteerHTML(""))
	assert.Equal(t, "Plain text, no tags", CleanVolunteerHTML("Plain text, no tags"))
}
