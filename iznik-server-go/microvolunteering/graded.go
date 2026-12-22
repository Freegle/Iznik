package microvolunteering

import (
	"github.com/freegle/iznik-server-go/lockdown"
	"github.com/freegle/iznik-server-go/utils"
	"gorm.io/gorm"
)

// Experiment: graded micro-volunteering.
//
// A graded task is a CheckMessage task on a post whose verdict other members have already
// settled, so the answer can be marked. It is what a frequent replier has to get right
// before the next reply is accepted (see message.ReplyGateAfter). Nobody has to be there: the
// answer key is the quorum that already exists.

// GradedWindowHours is how long a correct answer keeps the reply gate open.
const GradedWindowHours = 24

// SettledVerdict returns "Approve" or "Reject" when at least ApprovalQuorum other eligible
// members agree on the post, or "" when they do not. The member being graded is excluded, so
// their own answer can never settle the post they are answering about. A voter counts only
// when they are not banned or deleted and are not linked to the poster or to the member being
// graded, the same exclusions as the batch's ReportResolutionService::eligibleReporters, so a
// set of linked accounts cannot write the answer key for each other.
func SettledVerdict(db *gorm.DB, msgid uint64, excludeUser uint64) string {
	var fromuser uint64
	db.Table("messages").Select("COALESCE(fromuser, 0)").Where("id = ?", msgid).Scan(&fromuser)

	count := func(result string) int64 {
		var voters []uint64
		db.Table("microactions").
			Joins("INNER JOIN users voter ON voter.id = microactions.userid AND voter.deleted IS NULL AND voter.banned IS NULL").
			Where("microactions.actiontype = ? AND microactions.msgid = ? AND microactions.userid <> ? AND microactions.result = ?",
				ChallengeCheckMessage, msgid, excludeUser, result).
			Where("NOT EXISTS (SELECT 1 FROM users_related ur WHERE "+
				"(ur.user1 = microactions.userid AND ur.user2 IN (?, ?)) OR (ur.user2 = microactions.userid AND ur.user1 IN (?, ?)))",
				fromuser, excludeUser, fromuser, excludeUser).
			Distinct("microactions.userid").Pluck("microactions.userid", &voters)
		return int64(DistinctPeople(db, voters))
	}
	approves := count("Approve")
	rejects := count("Reject")

	quorum := int64(ApprovalQuorum)
	switch {
	case approves >= quorum && rejects < quorum:
		return "Approve"
	case rejects >= quorum && approves < quorum:
		return "Reject"
	default:
		return ""
	}
}

// DistinctPeople counts the people behind a set of accounts: accounts linked to each other as the
// same person count once, so one person with two accounts is one voice. The batch counts post
// reports the same way (ReportResolutionService::distinctPeople).
func DistinctPeople(db *gorm.DB, ids []uint64) int {
	if len(ids) < 2 {
		return len(ids)
	}

	// Every link that touches the list, so two accounts in the list linked only through one
	// account outside it (A-X, X-C) are one person too. Links further out (A-X, X-Y, Y-C) are
	// not followed: that would mean walking the whole link table.
	var pairs []struct {
		User1 uint64
		User2 uint64
	}
	db.Table("users_related").Select("user1, user2").Where("user1 IN ? OR user2 IN ?", ids, ids).Scan(&pairs)

	// Union-find: linked accounts share a root, so the people are the distinct roots.
	parent := map[uint64]uint64{}
	var find func(uint64) uint64
	find = func(x uint64) uint64 {
		p, ok := parent[x]
		if !ok || p == x {
			parent[x] = x
			return x
		}
		r := find(p)
		parent[x] = r
		return r
	}
	for _, p := range pairs {
		parent[find(p.User1)] = find(p.User2)
	}

	roots := map[uint64]bool{}
	for _, id := range ids {
		roots[find(id)] = true
	}
	return len(roots)
}

// Grade says whether a member's answer on a post agrees with the settled verdict. nil when
// the post is not settled, so the answer cannot be marked either way.
func Grade(db *gorm.DB, msgid uint64, userid uint64, result string) *bool {
	settled := SettledVerdict(db, msgid, userid)
	if settled == "" {
		return nil
	}
	ok := settled == result
	return &ok
}

// HasRecentGradedPass reports whether the member has answered a graded task correctly in
// the last GradedWindowHours. It is computed from the rows rather than stored, so a verdict
// that settles later counts too.
func HasRecentGradedPass(db *gorm.DB, userid uint64) bool {
	type row struct {
		Msgid  uint64
		Result string
	}
	var mine []row
	db.Table("microactions").
		Select("msgid, result").
		Where("actiontype = ? AND userid = ? AND msgid IS NOT NULL AND timestamp >= DATE_SUB(NOW(), INTERVAL ? HOUR)",
			ChallengeCheckMessage, userid, GradedWindowHours).
		Order("timestamp DESC").
		Limit(20).
		Scan(&mine)
	for _, m := range mine {
		if g := Grade(db, m.Msgid, userid, m.Result); g != nil && *g {
			return true
		}
	}
	return false
}

// GradedChallengeAvailable says whether the graded endpoint would offer this member a task
// right now. It is false while mods or posts are locked down, for a member a moderator excluded
// from micro-volunteering, and when no settled post is near them. The reply gate lets the reply through in
// those cases: the member has no way to pass it.
func GradedChallengeAvailable(db *gorm.DB, userID uint64) bool {
	if lockdown.Held("mods") || lockdown.Held("posts") {
		return false
	}
	var trustLevel string
	if err := db.Table("users").Select("COALESCE(trustlevel, ?)", TrustBasic).
		Where("id = ?", userID).Scan(&trustLevel).Error; err != nil {
		return false
	}
	// Declining to volunteer does not exempt anybody: the check is the gate's, not volunteering.
	if trustLevel == TrustExcluded {
		return false
	}
	return getGradedMessageChallenge(db, userID) != nil
}

// getGradedMessageChallenge picks a settled post that the member has not answered on and did
// not write. Newest first, so the post is still recognisable.
func getGradedMessageChallenge(db *gorm.DB, userID uint64) *Challenge {
	near, nearArgs, ok := nearMember("m", userID)
	if !ok {
		return nil
	}

	var candidates []uint64
	db.Table("messages AS m").
		Where(near, nearArgs...).
		Select("m.id").
		Where("m.collection = ? AND m.deleted IS NULL "+
			"AND COALESCE(m.fromuser, 0) <> ? "+
			"AND NOT EXISTS (SELECT 1 FROM messages_outcomes mo WHERE mo.msgid = m.id) "+
			"AND NOT EXISTS (SELECT 1 FROM microactions mine WHERE mine.msgid = m.id AND mine.userid = ? AND mine.actiontype = ?) "+
			"AND (SELECT COUNT(*) FROM microactions o WHERE o.msgid = m.id AND o.actiontype = ? AND o.userid <> ?) >= ?",
			utils.COLLECTION_APPROVED, userID, userID, ChallengeCheckMessage, ChallengeCheckMessage, userID, ApprovalQuorum).
		Order("m.arrival DESC, m.id DESC").
		Limit(25).
		Scan(&candidates)

	for _, msgid := range candidates {
		if SettledVerdict(db, msgid, userID) != "" {
			id := msgid
			return &Challenge{Type: ChallengeCheckMessage, Msgid: &id, Graded: true}
		}
	}
	return nil
}
