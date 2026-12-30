package misc

import (
	"encoding/base64"
	"regexp"
	"strings"
)

// The secrets our own links carry, in the query or in the path. Each is a login or a
// permission in its own right, so none of them may be stored in a log or a statistic.
//
//   - k (with u): the login key in login, unsubscribe and one-click unsubscribe links.
//   - jwt, token, persistent: session tokens.
//   - sso, sig: Discourse sign-in.
//   - uid: the per-account key in a merge offer link (?id=&uid=).
//   - partner, key: partner keys.
//   - edittoken, proof, secret, password, newpassword: other credentials sent as fields.
//   - /settings/confirmmail/KEY: confirming an email address.
//   - /clearance/update/TOKEN and /bulkoffer/update/TOKEN: editing a bulk offer.
//   - unsubscribe-ID-KEY-TYPE@: the List-Unsubscribe address.
//
// They are recognised in a plain address, after &amp; or \u0026, and percent-encoded (once
// or more) inside another address. The user id, src, utm_* and everything else stay.

// A separator before a query name: ? & ; (which also covers &amp;), JSON's \u0026, or a
// percent-encoded ? or &.
const redactSep = `(?:[?&;]|\\u0026|%(?:25)*(?:3[Ff]|26))`

// An = sign, plain or percent-encoded.
const redactEq = `(?:=|%(?:25)*3[Dd])`

// A value runs until the next separator. A percent escape is part of the value unless it
// encodes & or # (or a further level of %).
const redactValue = `(?:[^&#"'\\\s<>%;]|%(?:25)*(?:[013-9A-Fa-f][0-9A-Fa-f]|2[0-247-9A-Fa-f]))+`

// A slash, plain or percent-encoded.
const redactSlash = `(?:/|%(?:25)*2[Ff])`

var (
	redactQueryRe = regexp.MustCompile(`(` + redactSep +
		`(?i:k|jwt|token|persistent|sso|sig|uid|partner|key|edittoken|proof|secret|password|newpassword)` +
		redactEq + `)` + redactValue)

	redactPathRe = regexp.MustCompile(`(` + redactSlash +
		`(?:settings` + redactSlash + `confirmmail|clearance` + redactSlash + `update|bulkoffer` + redactSlash + `update)` +
		redactSlash + `)[^/?&#"'\\\s<>%]+`)

	redactUnsubscribeRe = regexp.MustCompile(`(unsubscribe-[0-9]+-)[A-Za-z0-9]+(-)`)
)

// redactHints are the fixed strings at least one of which any secret above contains, so text
// that holds none of them is returned untouched without running a regular expression.
var redactHints = []string{"=", "%3D", "%3d", "confirmmail", "update", "unsubscribe-"}

// RedactSecrets returns text with the secrets carried by our own links replaced by
// [redacted]. Everything else in the text is left as it was. It is safe to run on a JSON
// line: it never touches a quote or a backslash.
func RedactSecrets(s string) string {
	if !mayHoldSecret(s) {
		return s
	}
	s = redactQueryRe.ReplaceAllString(s, "${1}"+redactedValue)
	s = redactPathRe.ReplaceAllString(s, "${1}"+redactedValue)
	s = redactUnsubscribeRe.ReplaceAllString(s, "${1}"+redactedValue+"${2}")
	return s
}

func mayHoldSecret(s string) bool {
	for _, h := range redactHints {
		if strings.Contains(s, h) {
			return true
		}
	}
	return false
}

// RedactEncodedURL cleans the destination of a tracked link, which arrives base64-encoded
// in its url parameter, and returns the cleaned address in plain text. A value that does
// not decode to an address is cleaned as it stands.
func RedactEncodedURL(encoded string) string {
	decoded, err := base64.StdEncoding.DecodeString(encoded)
	if err == nil {
		d := string(decoded)
		if strings.HasPrefix(d, "http") || strings.HasPrefix(d, "/") {
			return RedactSecrets(d)
		}
	}
	return RedactSecrets(encoded)
}
