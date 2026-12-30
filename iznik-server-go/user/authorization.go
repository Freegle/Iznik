package user

import (
	"log"

	"github.com/freegle/iznik-server-go/addedorigin"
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

// IsModOfUser checks if myid is Admin/Support or an approved Moderator/Owner of a community that
// gives them a say over targetid (see ModeratesUserSQL).
func IsModOfUser(myid, targetid uint64) bool {
	if auth.IsAdminOrSupport(myid) {
		return true
	}
	cond, args := ModeratesUserSQL(myid, "t.id")
	return moderates(myid, targetid, cond, args)
}

// IsModOfMember is IsModOfUser for what moderators see only of people who are in a community now, such as their chats: a ban
// from it does not count. With any collections named, nor does a membership in another, such as somebody waiting to join.
func IsModOfMember(myid, targetid uint64, collections ...string) bool {
	if auth.IsAdminOrSupport(myid) {
		return true
	}
	cond, args := moderatesSQL(myid, "t.id", false, collections)
	return moderates(myid, targetid, cond, args)
}

func moderates(myid, targetid uint64, cond string, args []interface{}) bool {
	var count int64
	result := database.DBConn.Table("users t").Where("t.id = ?", targetid).Where(cond, args...).Count(&count)
	if result.Error != nil {
		log.Printf("Failed to check whether user %d moderates %d: %v", myid, targetid, result.Error)
		return false
	}
	return count > 0
}

// ModeratesUserSQL is the condition, on the SQL expression target that names a user id, for myid
// moderating that user: myid is an approved Moderator or Owner of a community the user belongs to,
// or was banned from. It does not cover Admin or Support, which callers check first.
//
// A moderator can add anybody, and ban anybody, so neither of those alone gives them a say over the
// person. A membership a moderator added counts once the person has used that community, and a ban
// counts if they had used it before. Using it means posting there, replying to a post there, doing
// something there that is logged as theirs, such as approving a post once they are a volunteer, or a
// membership of it that came about some other way (memberships_history; 'unknown' is from before the
// origin was recorded and counts). Being made a volunteer does not count, because somebody else does
// that. Every other membership counts, rippled and implicit ones included.
//
// The ordinary case is decided by the first test on the member's own row, so it stays two index
// lookups. IsModOfUser, IsModOfMember and MayMergeSidesSQL all use this rule.
func ModeratesUserSQL(myid uint64, target string) (string, []interface{}) {
	return moderatesSQL(myid, target, true, nil)
}

func moderatesSQL(myid uint64, target string, bans bool, collections []string) (string, []interface{}) {
	used := "(EXISTS (SELECT 1 FROM memberships_history usedh WHERE usedh.userid = " + target +
		" AND usedh.groupid = mym.groupid AND usedh.added_origin <> ?)" +
		" OR EXISTS (SELECT 1 FROM messages usedm INNER JOIN messages_groups usedmg ON usedmg.msgid = usedm.id" +
		" WHERE usedm.fromuser = " + target + " AND usedmg.groupid = mym.groupid)" +
		" OR EXISTS (SELECT 1 FROM chat_messages usedc INNER JOIN messages_groups usedcg ON usedcg.msgid = usedc.refmsgid" +
		" WHERE usedc.userid = " + target + " AND usedcg.groupid = mym.groupid)" +
		" OR EXISTS (SELECT 1 FROM logs usedl WHERE usedl.byuser = " + target + " AND usedl.groupid = mym.groupid))"
	args := []interface{}{myid, utils.ROLE_MODERATOR, utils.ROLE_OWNER, utils.COLLECTION_APPROVED}

	theirs := "EXISTS (SELECT 1 FROM memberships theirm WHERE theirm.userid = " + target + " AND theirm.groupid = mym.groupid"
	if len(collections) > 0 {
		theirs += " AND theirm.collection IN ?"
		args = append(args, collections)
	}
	theirs += " AND (theirm.added_origin <> ? OR " + used + "))"
	args = append(args, addedorigin.Moderator, addedorigin.Moderator)

	if bans {
		theirs += " OR EXISTS (SELECT 1 FROM users_banned theirb WHERE theirb.userid = " + target +
			" AND theirb.groupid = mym.groupid AND " + used + ")"
		args = append(args, addedorigin.Moderator)
	}

	return "EXISTS (SELECT 1 FROM memberships mym WHERE mym.userid = ? AND mym.role IN (?, ?) AND mym.collection = ? AND (" + theirs + "))", args
}

// ModMaySeeChatSQL is the condition under which myid may read a chat message as a moderator,
// for a query that names the message cm and its chat cr. It holds when they moderate the chat's
// community, or a community either person in the chat is in now (the rule in IsModOfMember), or the
// message is waiting in their wider chat review. Admin and Support always may. A participant is not
// covered: callers that allow the two people in the chat say so themselves.
func ModMaySeeChatSQL(myid uint64) (string, []interface{}) {
	if auth.IsAdminOrSupport(myid) {
		return "1 = 1", nil
	}

	sql := "(cr.groupid IN (SELECT mm.groupid FROM memberships mm WHERE mm.userid = ? AND mm.role IN (?, ?) AND mm.collection = ?)"
	args := []interface{}{myid, utils.ROLE_MODERATOR, utils.ROLE_OWNER, utils.COLLECTION_APPROVED}
	for _, person := range []string{"cr.user1", "cr.user2"} {
		cond, condArgs := moderatesSQL(myid, person, false, nil)
		sql += " OR " + cond
		args = append(args, condArgs...)
	}

	if HasWiderReview(myid) {
		sql += " OR (cm.reviewrequired = 1 AND EXISTS (SELECT 1 FROM memberships mw" +
			" INNER JOIN `groups` gw ON gw.id = mw.groupid AND gw.type = ?" +
			" WHERE mw.userid = (CASE WHEN cm.userid = cr.user1 THEN cr.user2 ELSE cr.user1 END)" +
			" AND JSON_EXTRACT(gw.settings, '$.widerchatreview') = 1))"
		args = append(args, utils.GROUP_TYPE_FREEGLE)
	}

	return sql + ")", args
}
