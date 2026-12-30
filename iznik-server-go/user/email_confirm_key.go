package user

import (
	"regexp"
	"strconv"
)

// EmailConfirmKey is what the key in an email confirmation link says about itself.
type EmailConfirmKey struct {
	// RequesterID is the member who asked to add the address. The key is good for nobody else.
	RequesterID uint64
	// MayJoin is whether confirming may join the account that has the address into the requester's.
	// The batch sets it only when the email it sent said that would happen.
	MayJoin bool
}

// The batch writes the key into users_emails.validatekey (App\Support\EmailConfirmKey in
// iznik-batch): the requester's id, "a" to add the address or "j" to join the accounts too, then
// random hex. Keep the two sides, and the examples in their tests, in step.
var emailConfirmKey = regexp.MustCompile(`^([1-9][0-9]{0,9})([aj])[0-9a-f]{20,}$`)

// ParseEmailConfirmKey reads a stored key. Parse the stored key, not the one in the request: the
// database matches the two without regard to capitals or accents. ok is false for anything else,
// including keys made before they named the requester.
func ParseEmailConfirmKey(stored string) (key EmailConfirmKey, ok bool) {
	m := emailConfirmKey.FindStringSubmatch(stored)
	if m == nil {
		return EmailConfirmKey{}, false
	}
	id, err := strconv.ParseUint(m[1], 10, 64)
	if err != nil {
		return EmailConfirmKey{}, false
	}
	return EmailConfirmKey{RequesterID: id, MayJoin: m[2] == "j"}, true
}

// MsgConfirmKeyOtherAccount is shown on the confirm page to somebody signed in to another account
// than the one that asked for the link.
const MsgConfirmKeyOtherAccount = "A different Freegle account asked for this link. If that account is yours too, sign in to it and click the link again. If it isn't, you can ignore the email."
