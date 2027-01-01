package user

import (
	"regexp"
	"strconv"

	"github.com/freegle/iznik-server-go/database"
)

// EmailConfirmKey is what the key in an email confirmation link says about itself.
type EmailConfirmKey struct {
	// RequesterID is the member who asked to add the address. The key is good for nobody else.
	RequesterID uint64
	// HolderID is the account that had the address when the email was written, or 0 for none. The
	// key is good only while the address is on that account, the requester's or none.
	HolderID uint64
	// MayJoin is whether confirming may join the account that has the address into the requester's.
	// The batch sets it only when the email it sent said that would happen. Without it, confirming
	// moves the address to the requester and joins nothing.
	MayJoin bool
}

// The batch writes the key into users_emails.validatekey (App\Support\EmailConfirmKey in
// iznik-batch): the requester's id, "a" to add or move the address or "j" to join the accounts too,
// the id of the account that had the address (0 for none, never with "j"), a dash, then at least 12 random lower-case
// letters and digits. Keep the two sides, and the examples in their tests, in step.
var emailConfirmKey = regexp.MustCompile(`^([1-9][0-9]{0,9})(a0|[aj][1-9][0-9]{0,9})-[0-9a-z]{12,}$`)

// ParseEmailConfirmKey reads a stored key. Parse the stored key, not the one in the request: the
// database matches the two without regard to capitals or accents. ok is false for anything else,
// including keys in an older format.
func ParseEmailConfirmKey(stored string) (key EmailConfirmKey, ok bool) {
	m := emailConfirmKey.FindStringSubmatch(stored)
	if m == nil {
		return EmailConfirmKey{}, false
	}
	id, err := strconv.ParseUint(m[1], 10, 64)
	if err != nil {
		return EmailConfirmKey{}, false
	}
	holder, err := strconv.ParseUint(m[2][1:], 10, 64)
	if err != nil {
		return EmailConfirmKey{}, false
	}
	return EmailConfirmKey{RequesterID: id, HolderID: holder, MayJoin: m[2][0] == 'j'}, true
}

// StillHolds is whether the address is where the key expects it: on no account, on the requester's,
// or on the account the email named.
func (k EmailConfirmKey) StillHolds(holderNow uint64) bool {
	return holderNow == 0 || holderNow == k.RequesterID || holderNow == k.HolderID
}

// MsgConfirmKeyOtherAccount is shown on the confirm page to somebody signed in to another account
// than the one that asked for the link.
const MsgConfirmKeyOtherAccount = "A different Freegle account asked for this link. If that account is yours too, sign in to it and click the link again. If it isn't, you can ignore the email."

// MsgConfirmKeyOutOfDate is shown on the confirm page for a link that exists but can no longer be
// used, so the address was not added.
const MsgConfirmKeyOutOfDate = "This link is out of date, so the email address hasn't been added. Please add it again in Settings and we'll send you a new link."

// MayJoinByConfirm is whether confirming an address may join the holder's account into myid's. A
// join keeps the higher system role, so, as in MayMergeAccounts, it must not give anyone a higher one
// than the member doing it. The batch checks the same before it offers the join (MergeOfferRules).
func MayJoinByConfirm(myid, holder uint64) bool {
	var roles []struct {
		ID         uint64
		Systemrole string
	}
	database.DBConn.Table("users").Select("id, systemrole").Where("id IN (?, ?)", myid, holder).Scan(&roles)

	rank := map[uint64]int{}
	for _, r := range roles {
		rank[r.ID] = systemRoleRank(r.Systemrole)
	}

	mine, ok1 := rank[myid]
	theirs, ok2 := rank[holder]

	return ok1 && ok2 && theirs <= mine
}
