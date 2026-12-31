package user

import (
	"log"

	"github.com/freegle/iznik-server-go/auth"
	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/utils"
)

// IsAdminOrSupport checks if the user has Admin or Support system role.
// Delegates to auth.IsAdminOrSupport to avoid circular imports.
func IsAdminOrSupport(myid uint64) bool {
	return auth.IsAdminOrSupport(myid)
}

// IsModOfGroup checks if the user is a Moderator or Owner of the given group, or is Admin/Support.
func IsModOfGroup(myid uint64, groupid uint64) bool {
	return auth.IsModOfGroup(myid, groupid)
}

// IsModOfAnyGroup checks if the user is a Moderator or Owner of ANY group, or is Admin/Support.
// For mod-only surfaces that expose no group-scoped member data.
// Delegates to auth.IsModOfAnyGroup to avoid circular imports.
func IsModOfAnyGroup(myid uint64) bool {
	return auth.IsModOfAnyGroup(myid)
}

// IsModOfUser checks if myid is Admin/Support or a Moderator/Owner of any
// group that targetid also belongs to (including groups the target is banned from).
func IsModOfUser(myid, targetid uint64) bool {
	if auth.IsAdminOrSupport(myid) {
		return true
	}
	db := database.DBConn
	var count int64

	// Check active memberships.
	result := db.Table("memberships m1").
		Joins("INNER JOIN memberships m2 ON m2.groupid = m1.groupid").
		Where("m1.userid = ? AND m2.userid = ? AND m1.role IN (?, ?)",
			myid, targetid, utils.ROLE_MODERATOR, utils.ROLE_OWNER).
		Count(&count)
	if result.Error != nil {
		log.Printf("Failed to check IsModOfUser for user %d target %d: %v", myid, targetid, result.Error)
		return false
	}
	if count > 0 {
		return true
	}

	// Also check users_banned — banning deletes the memberships row,
	// so banned users won't appear in the query above.
	result = db.Table("memberships m1").
		Joins("INNER JOIN users_banned b ON b.groupid = m1.groupid").
		Where("m1.userid = ? AND b.userid = ? AND m1.role IN (?, ?)",
			myid, targetid, utils.ROLE_MODERATOR, utils.ROLE_OWNER).
		Count(&count)
	if result.Error != nil {
		log.Printf("Failed to check IsModOfUser (banned) for user %d target %d: %v", myid, targetid, result.Error)
		return false
	}
	return count > 0
}

// ModMaySeeChatSQL is the condition under which myid may read a chat message as a moderator,
// for a query that names the message cm and its chat cr. It holds when they moderate the chat's
// community, or a community either person in the chat belongs to, or the message is waiting in
// their wider chat review. Admin and Support always may. A participant is not covered: callers
// that allow the two people in the chat say so themselves.
func ModMaySeeChatSQL(myid uint64) (string, []interface{}) {
	if auth.IsAdminOrSupport(myid) {
		return "1 = 1", nil
	}

	sql := "(cr.groupid IN (SELECT mm.groupid FROM memberships mm WHERE mm.userid = ? AND mm.role IN (?, ?))" +
		" OR EXISTS (SELECT 1 FROM memberships mm INNER JOIN memberships mp ON mp.groupid = mm.groupid" +
		" WHERE mm.userid = ? AND mm.role IN (?, ?) AND mp.userid IN (cr.user1, cr.user2))"
	args := []interface{}{myid, utils.ROLE_MODERATOR, utils.ROLE_OWNER, myid, utils.ROLE_MODERATOR, utils.ROLE_OWNER}

	if HasWiderReview(myid) {
		sql += " OR (cm.reviewrequired = 1 AND EXISTS (SELECT 1 FROM memberships mw" +
			" INNER JOIN `groups` gw ON gw.id = mw.groupid AND gw.type = ?" +
			" WHERE mw.userid = (CASE WHEN cm.userid = cr.user1 THEN cr.user2 ELSE cr.user1 END)" +
			" AND JSON_EXTRACT(gw.settings, '$.widerchatreview') = 1))"
		args = append(args, utils.GROUP_TYPE_FREEGLE)
	}

	return sql + ")", args
}

// IsListedSpammer says whether the user is on the spammer list itself, not just proposed for it.
func IsListedSpammer(id uint64) bool {
	var n int64
	database.DBConn.Table("spam_users").Where("userid = ? AND collection = ?", id, utils.SPAM_COLLECTION_SPAMMER).Count(&n)
	return n > 0
}
