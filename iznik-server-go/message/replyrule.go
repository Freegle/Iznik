package message

import "gorm.io/gorm"

// ReplyRefused is true when a reply to the post is refused.
func ReplyRefused(db *gorm.DB, userid uint64, msgid uint64) bool {
	var total, banned int64

	db.Table("messages_groups mg").
		Select("COUNT(DISTINCT mg.groupid), COUNT(DISTINCT ub.groupid)").
		Joins("LEFT JOIN users_banned ub ON ub.groupid = mg.groupid AND ub.userid = ?", userid).
		Where("mg.msgid = ? AND mg.deleted = 0", msgid).
		Row().Scan(&total, &banned)

	return total > 0 && banned == total
}
