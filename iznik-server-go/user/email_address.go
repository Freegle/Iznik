package user

import (
	"strings"
	"unicode"
)

// SameEmailAddress says whether two addresses are written the same, ignoring capitals and the
// invisible formatting characters a paste can bring with it.
//
// The database's own comparison (utf8mb4_unicode_ci) also ignores accents, so the row it finds for an
// address can be for a different mailbox. Check the row with this before treating its member as the
// person who has the address.
func SameEmailAddress(a, b string) bool {
	return a != "" && comparableAddress(a) == comparableAddress(b)
}

// CleanEmailAddress is the address without the spaces round it or the invisible formatting
// characters a paste can bring, as the batch cleans it (App\Support\EmailAddressText).
func CleanEmailAddress(email string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, email))
}

func comparableAddress(email string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'A' && r <= 'Z' {
			return r + ('a' - 'A')
		}
		return r
	}, CleanEmailAddress(email))
}

// MsgEmailResemblesAnother is what a member is told when the address they add differs from one
// already on Freegle only by an accent, so no confirmation can be sent to it.
const MsgEmailResemblesAnother = "That address is too like another one on Freegle (only an accent is different), so it can't be added. Please check it, or use another address."
