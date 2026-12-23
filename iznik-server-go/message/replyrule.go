package message

import (
	"gorm.io/gorm"
)

// The rule for a reply to a post, in one place so the send and the reply button cannot disagree.
//
// A ban is one site-wide column on the user, so a reply is refused when the replier is banned, whatever the post.
// ReplyRefused answers for one post. ReplyRefusedAmong answers for a list of posts with the same single read.

// ReplyRefused is true when a reply by userid to the post msgid is refused by the rule above.
func ReplyRefused(db *gorm.DB, userid uint64, msgid uint64) bool {
	return userBanned(db, userid)
}

// ReplyRefusedAmong returns the posts of msgids that a reply by userid is refused for.
func ReplyRefusedAmong(db *gorm.DB, userid uint64, msgids []uint64) map[uint64]bool {
	refused := map[uint64]bool{}
	if len(msgids) == 0 || !userBanned(db, userid) {
		return refused
	}

	for _, id := range msgids {
		refused[id] = true
	}

	return refused
}

func userBanned(db *gorm.DB, userid uint64) bool {
	var banned int64
	db.Table("users").Where("id = ? AND banned IS NOT NULL", userid).Count(&banned)
	return banned > 0
}
