package message

import (
	"github.com/freegle/iznik-server-go/utils"
	"gorm.io/gorm"
)

// The rule for a reply to a post, in one place so the send and the reply button cannot disagree.
//
// The communities of a post are the ones it has a live copy on: messages_groups rows with deleted = 0, in any
// collection, rippled-in copies included. A reply by a member is refused when both are true:
//   - they are banned from at least one of those communities, and
//   - they are not an Approved member of any of those communities that has not banned them.
// Otherwise it is allowed: a member banned from none, a member of none, replies and is joined. A post with no live
// copy is not refused by this rule.
//
// ReplyRefused answers for one post. ReplyRefusedAmong answers for a list of posts in one query. Both count the same
// two things per post: its communities that have banned the member, and its communities that have not banned them and
// where they are Approved. Refused means the first is above zero and the second is zero.

// ReplyRefused is true when a reply by userid to the post msgid is refused by the rule above.
func ReplyRefused(db *gorm.DB, userid uint64, msgid uint64) bool {
	var banned, memberElsewhere int64

	// Two aggregates are read with Row().Scan: a chain Scan into a struct can leave both at zero.
	err := replyRuleCounts(db, userid).
		Where("mg.msgid = ? AND mg.deleted = 0", msgid).
		Row().Scan(&banned, &memberElsewhere)

	return err == nil && banned > 0 && memberElsewhere == 0
}

// ReplyRefusedAmong returns the posts of msgids that a reply by userid is refused for.
func ReplyRefusedAmong(db *gorm.DB, userid uint64, msgids []uint64) map[uint64]bool {
	refused := map[uint64]bool{}
	if len(msgids) == 0 {
		return refused
	}

	rows, err := replyRuleCounts(db, userid).
		Select("mg.msgid, "+replyRuleBannedCount+", "+replyRuleMemberCount).
		Where("mg.msgid IN (?) AND mg.deleted = 0", msgids).
		Group("mg.msgid").
		Rows()
	if err != nil {
		return refused
	}
	defer rows.Close()

	for rows.Next() {
		var msgid uint64
		var banned, memberElsewhere int64
		if rows.Scan(&msgid, &banned, &memberElsewhere) == nil && banned > 0 && memberElsewhere == 0 {
			refused[msgid] = true
		}
	}

	return refused
}

const replyRuleBannedCount = "COUNT(DISTINCT CASE WHEN ub.userid IS NOT NULL THEN mg.groupid END)"
const replyRuleMemberCount = "COUNT(DISTINCT CASE WHEN ub.userid IS NULL AND m.userid IS NOT NULL THEN mg.groupid END)"

func replyRuleCounts(db *gorm.DB, userid uint64) *gorm.DB {
	return db.Table("messages_groups mg").
		Select(replyRuleBannedCount+", "+replyRuleMemberCount).
		Joins("LEFT JOIN users_banned ub ON ub.groupid = mg.groupid AND ub.userid = ?", userid).
		Joins("LEFT JOIN memberships m ON m.groupid = mg.groupid AND m.userid = ? AND m.collection = ?", userid, utils.COLLECTION_APPROVED)
}
