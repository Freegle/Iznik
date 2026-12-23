package message

import (
	"os"
	"strconv"
	"strings"

	"github.com/freegle/iznik-server-go/microvolunteering"
	"github.com/freegle/iznik-server-go/utils"
	"gorm.io/gorm"
)

// Micro-volunteering as the reply gate.
//
// A member can reply to as many posts as they like, but the people who reply to everything
// are the ones most likely to be hoarding, reselling or not people at all. REPLY_GATE_AFTER=N
// makes the (N+1)th reply in a day wait until the member has answered a graded
// micro-volunteering task correctly (see microvolunteering.HasRecentGradedPass). The first
// answer on a post is final, but the gate is a two-way choice: a member who answers settled
// posts one after another passes by chance about every second post. It raises the cost of a
// scripted run of replies; it does not stop one. Nobody has to be there for it to work. A
// member who cannot be given a task (none settled nearby, no known location, excluded by a
// moderator, lockdown) is not gated. Declining to volunteer does not lift it.

// ReplyGateAfter is how many replies a member may send in a day before the gate applies.
// Unset, or anything that isn't a valid non-negative number, defaults to 5. An explicit 0
// turns the gate off.
func ReplyGateAfter() int {
	v := strings.TrimSpace(os.Getenv("REPLY_GATE_AFTER"))
	if v == "" {
		return 5
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		return 5
	}
	return n
}

// ReplyGateStatus is the HTTP status a refused reply gets. 428 Precondition Required: the
// client has something to do first, and it is not a permission problem.
const ReplyGateStatus = 428

// ReplyGateMessage is the error body a refused reply gets, so the client can tell this
// refusal apart from any other.
const ReplyGateMessage = "reply_gate"

// Every way of replying to a post asks the same question here: the chat reply, bulk interest
// and the AMP digest reply.

// repliesToday counts the distinct posts the member has replied to in the last day. Reports
// also carry a refmsgid but live in User2Mod rooms, so the room type keeps them out.
func repliesToday(db *gorm.DB, userid uint64) int64 {
	var n int64
	db.Table("chat_messages").
		Joins("INNER JOIN chat_rooms ON chat_rooms.id = chat_messages.chatid").
		Where("chat_messages.userid = ? AND chat_messages.type = ? AND chat_messages.refmsgid IS NOT NULL "+
			"AND chat_rooms.chattype = ? AND chat_messages.date >= DATE_SUB(NOW(), INTERVAL 24 HOUR)",
			userid, utils.CHAT_MESSAGE_INTERESTED, utils.CHAT_TYPE_USER2USER).
		Distinct("chat_messages.refmsgid").
		Count(&n)
	return n
}

// ReplyGateBlocks says whether this reply to msgid must wait for a graded pass. The gate is
// about new posts: a member who already replied to this post in the window (a second message,
// or changed picks on a bulk offer) is not asked again.
func ReplyGateBlocks(db *gorm.DB, userid uint64, msgid uint64) bool {
	after := ReplyGateAfter()
	if after == 0 {
		return false
	}
	var already int64
	db.Table("chat_messages").
		Joins("INNER JOIN chat_rooms ON chat_rooms.id = chat_messages.chatid").
		Where("chat_messages.userid = ? AND chat_messages.type = ? AND chat_messages.refmsgid = ? "+
			"AND chat_rooms.chattype = ? AND chat_messages.date >= DATE_SUB(NOW(), INTERVAL 24 HOUR)",
			userid, utils.CHAT_MESSAGE_INTERESTED, msgid, utils.CHAT_TYPE_USER2USER).
		Count(&already)
	if already > 0 {
		return false
	}
	if repliesToday(db, userid) < int64(after) {
		return false
	}
	if microvolunteering.HasRecentGradedPass(db, userid) {
		return false
	}
	// A member the endpoint has no task for cannot pass, so the gate would shut them out for
	// a day with nothing they can do. It lets the reply through.
	return microvolunteering.GradedChallengeAvailable(db, userid)
}
