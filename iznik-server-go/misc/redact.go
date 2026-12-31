package misc

import (
	"encoding/base64"
	"regexp"
	"strings"
)

// The secrets our own links carry, in the query or in the path. Each is a login or a
// permission in its own right, so none of them may be stored in a log or a statistic.
//
//   - k (with u): the login key in login and unsubscribe links. rt: the reply links in AMP mail.
//   - jwt, token, persistent: session tokens.
//   - sso, sig: Discourse sign-in.
//   - uid: the per-account key in a merge offer link (?id=&uid=).
//   - partner, key, api_key, apikey: partner keys.
//   - edittoken, proof, secret, password, newpassword, validatekey, confirmkey: other credentials sent as fields.
//   - /settings/confirmmail/KEY: confirming an email address.
//   - /clearance/update/TOKEN and /bulkoffer/update/TOKEN: editing a bulk offer.
//   - /one-click-unsubscribe/ID/KEY and unsubscribe-ID-KEY-TYPE@: the List-Unsubscribe address, which holds the login key.
//
// The website (composables/redactSecrets.js), the AI Support Helper (claude-agent-sdk/redact.js) and the batch
// (App\Support\LoginKeyRedactor) hide the same ones. Their tests share the same cases.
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
		`(?i:k|jwt|token|persistent|sso|sig|uid|partner|key|edittoken|proof|secret|password|newpassword|rt|validatekey|confirmkey|api_key|apikey)` +
		redactEq + `)` + redactValue)

	redactPathRe = regexp.MustCompile(`(` + redactSlash +
		`(?:settings` + redactSlash + `confirmmail|clearance` + redactSlash + `update|bulkoffer` + redactSlash + `update|one-click-unsubscribe` + redactSlash + `[0-9]+)` +
		redactSlash + `)[^/?&#"'\\\s<>%]+`)

	redactUnsubscribeRe = regexp.MustCompile(`(unsubscribe-[0-9]+-)[A-Za-z0-9]+(-)`)
)

// redactParamNames are the query names redactQueryRe matches, lower case.
var redactParamNames = map[string]bool{
	"k": true, "jwt": true, "token": true, "persistent": true, "sso": true, "sig": true, "uid": true,
	"partner": true, "key": true, "edittoken": true, "proof": true, "secret": true, "password": true,
	"newpassword": true, "rt": true, "validatekey": true, "confirmkey": true, "api_key": true, "apikey": true,
}

// mayHoldSecretParam reports whether any = sign (plain or percent-encoded) in s follows one of
// redactParamNames, so that text whose = signs are all something else skips the regular
// expression. It may say yes when the regular expression then finds nothing.
func mayHoldSecretParam(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] != '=' && !isEncodedEquals(s[i:]) {
			continue
		}
		end := i
		start := end
		for start > 0 && start > end-12 && isNameByte(s[start-1]) && !endsEncodedQuestionMark(s[:start]) {
			start--
		}
		if start < end && redactParamNames[strings.ToLower(s[start:end])] {
			return true
		}
	}
	return false
}

// isEncodedEquals reports whether s starts with a percent-encoded = sign, encoded once or more.
func isEncodedEquals(s string) bool {
	if len(s) < 3 || s[0] != '%' {
		return false
	}
	s = s[1:]
	for strings.HasPrefix(s, "25") {
		s = s[2:]
	}
	return len(s) >= 2 && s[0] == '3' && (s[1] == 'D' || s[1] == 'd')
}

// endsEncodedQuestionMark reports whether s ends with a percent-encoded ?, encoded once or more. Its last character is a
// letter, but it is the separator before a name and not part of it.
func endsEncodedQuestionMark(s string) bool {
	n := len(s)
	if n < 3 || (s[n-1] != 'F' && s[n-1] != 'f') || s[n-2] != '3' {
		return false
	}
	s = s[:n-2]
	for strings.HasSuffix(s, "25") {
		s = s[:len(s)-2]
	}
	return strings.HasSuffix(s, "%")
}

func isNameByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || b == '_'
}

// RedactSecrets returns text with the secrets carried by our own links replaced by
// [redacted]. Everything else in the text is left as it was. It is safe to run on a JSON
// line: it never touches a quote or a backslash. Each pattern only runs when the text holds
// a fixed string that pattern needs, so most text is returned after a few substring checks.
func RedactSecrets(s string) string {
	if mayHoldSecretParam(s) {
		s = redactQueryRe.ReplaceAllString(s, "${1}"+redactedValue)
	}
	if strings.Contains(s, "confirmmail") || strings.Contains(s, "update") || strings.Contains(s, "one-click-unsubscribe") {
		s = redactPathRe.ReplaceAllString(s, "${1}"+redactedValue)
	}
	if strings.Contains(s, "unsubscribe-") {
		s = redactUnsubscribeRe.ReplaceAllString(s, "${1}"+redactedValue+"${2}")
	}
	return s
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
