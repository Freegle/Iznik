package user

import (
	"strings"
	"unicode"

	"gorm.io/gorm"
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

// AddressRefusal says why a member can't add an address, in words to show them, or "" when a confirmation
// can be sent to it. address has been through CleanEmailAddress.
func AddressRefusal(db *gorm.DB, address string) string {
	// A TrashNothing address belongs to the account holding the TN id TrashNothing names for it, so
	// nobody adds one.
	if IsTNAddress(address) {
		return MsgTNAddressRefused
	}

	// The database's comparison ignores accents, so it can find a stored address for one that is a
	// different mailbox. The batch sends no confirmation to that.
	var stored string
	db.Table("users_emails").Select("email").Where("email = ?", address).Limit(1).Scan(&stored)
	if stored != "" && !SameEmailAddress(stored, address) {
		return MsgEmailResemblesAnother
	}

	return ""
}

// MsgEmailResemblesAnother is what a member is told when the address they add differs from one
// already on Freegle only by an accent, so no confirmation can be sent to it.
const MsgEmailResemblesAnother = "That address is too like another one on Freegle (only an accent is different), so it can't be added. Please check it, or use another address."
