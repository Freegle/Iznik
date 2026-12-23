package message

import (
	"errors"
	"fmt"
	"log"
	"strings"

	"github.com/freegle/iznik-server-go/addedorigin"
	"github.com/freegle/iznik-server-go/location"
	flog "github.com/freegle/iznik-server-go/log"
	"github.com/freegle/iznik-server-go/utils"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/plugin/dbresolver"
)

// tnJoinLogUnaddressed is the text of the Group/Joined log for a membership on a community a TN
// member did not choose. The batch writes the same text
// (GroupPostIngestionService::JOIN_LOG_UNADDRESSED).
const tnJoinLogUnaddressed = "TrashNothing unaddressed"

// errNoMove ends a rehome transaction that found nothing to do. Nothing has been written by then.
var errNoMove = errors.New("no move")

// TNPoint is a post's coordinates before an edit, so a move can tell where the post was.
type TNPoint struct {
	Lat float64
	Lng float64
}

// ReadTNPoints reads the current coordinates of the given posts from the write node, before an
// edit changes them.
func ReadTNPoints(db *gorm.DB, msgIDs []uint64) map[uint64]TNPoint {
	var rows []struct {
		ID  uint64
		Lat *float64
		Lng *float64
	}
	db.Clauses(dbresolver.Write).Table("messages").Select("id, lat, lng").Where("id IN ?", msgIDs).Scan(&rows)
	out := map[uint64]TNPoint{}
	for _, r := range rows {
		if r.Lat != nil && r.Lng != nil {
			out[r.ID] = TNPoint{Lat: *r.Lat, Lng: *r.Lng}
		}
	}
	return out
}

func closestGroupID(lat, lng float64) uint64 {
	if lat == 0 && lng == 0 {
		// The codebase-wide "location unknown" sentinel, not a place.
		return 0
	}
	near := location.ClosestGroups(lat, lng, location.NEARBY, 1)
	if len(near) == 0 {
		return 0
	}
	return near[0].ID
}

// RehomeTNMessages moves a Trash Nothing post whose location an edit has moved into another
// community's area. TN posts the member did not address to a community are placed on the one
// whose area holds their coordinates (PostSyncer::placement in iznik-batch), and ripple from
// there. A member who posts with an old address and corrects it a minute later (Discourse 10379)
// would otherwise leave the post on the old community and every community it rippled into.
//
// It moves only when all of these hold, so an ordinary edit never moves anything:
//   - the point before the edit lay in the post's home community and the point now stored lies in
//     another, so the post was where its point said and Go and the batch agree about it;
//   - the member did not choose the home community (its copy allows moderator messages only when
//     they did), and no moderator is holding it, has sent it back or turned it away;
//   - the post has no outcome, the member is not moderated on the old community, and is not
//     banned or prohibited on the new one;
//   - the new community has not removed, held or turned away a copy that rippled there.
//
// A move withdraws the post and posts it again. The old home copy and the live copies rippling
// made are deleted outright, so the post can ripple back to them from its new home; copies a
// moderator removed, rejected or is holding keep their rows, and so stay out. The reach row and
// the browse index row go. The new community gets a Pending home copy for the content check, or
// a copy that had already rippled there becomes the home copy, and the member gets the membership
// ingestion would have written.
//
// One TN post can be several of our posts: the email path made one per community it was sent to.
// If another of them already has a live home copy on the new community, this one is withdrawn
// instead, so the community does not get the item twice.
//
// Each post is decided and changed in one transaction that locks its rows and reads the point
// stored by the edit, so two quick edits cannot both move it. Returns the ids moved or withdrawn.
func RehomeTNMessages(db *gorm.DB, msgIDs []uint64, before map[uint64]TNPoint) []uint64 {
	var changed []uint64
	for _, id := range msgIDs {
		old, ok := before[id]
		if !ok {
			continue
		}
		if rehomeOne(db, id, old, msgIDs) {
			changed = append(changed, id)
		}
	}
	return changed
}

type tnCopyRow struct {
	Groupid             uint64
	Collection          string
	Deleted             int
	Heldby              *uint64
	NeedsModerator      int
	ModMessagingAllowed int
	RippledIn           int
}

// movable reports whether a post with these copies may go from home to target.
func movable(tx *gorm.DB, msgID, fromuser, oldTarget, target uint64, rows []tnCopyRow) (uint64, bool) {
	var homes []tnCopyRow
	var onTarget *tnCopyRow
	for i, r := range rows {
		if r.RippledIn == 0 && r.Deleted == 0 {
			homes = append(homes, r)
		}
		if r.Groupid == target {
			onTarget = &rows[i]
		}
	}
	if len(homes) != 1 || homes[0].Groupid != oldTarget {
		return 0, false
	}
	home := homes[0]
	if home.ModMessagingAllowed == 1 || home.Heldby != nil || home.NeedsModerator == 1 ||
		(home.Collection != utils.COLLECTION_APPROVED && home.Collection != utils.COLLECTION_PENDING) {
		return 0, false
	}
	if onTarget != nil && (onTarget.Deleted == 1 || onTarget.Heldby != nil || onTarget.NeedsModerator == 1 ||
		onTarget.Collection != utils.COLLECTION_APPROVED) {
		return 0, false
	}

	var outcomes int64
	tx.Table("messages_outcomes").Where("msgid = ?", msgID).Count(&outcomes)
	if outcomes > 0 {
		return 0, false
	}

	var banned int64
	tx.Table("users_banned").Where("userid = ? AND groupid = ?", fromuser, target).Count(&banned)
	if banned > 0 {
		return 0, false
	}

	type mem struct {
		Collection       string
		OurPostingStatus *string `gorm:"column:ourPostingStatus"`
	}
	var onNew mem
	tx.Table("memberships").Select("collection, ourPostingStatus").Where("userid = ? AND groupid = ?", fromuser, target).Scan(&onNew)
	if strings.EqualFold(onNew.Collection, "Banned") ||
		(onNew.OurPostingStatus != nil && strings.EqualFold(*onNew.OurPostingStatus, utils.POSTING_STATUS_PROHIBITED)) {
		return 0, false
	}

	var onOld mem
	tx.Table("memberships").Select("collection, ourPostingStatus").Where("userid = ? AND groupid = ?", fromuser, home.Groupid).Scan(&onOld)
	if onOld.OurPostingStatus != nil && (strings.EqualFold(*onOld.OurPostingStatus, utils.POSTING_STATUS_MODERATED) ||
		strings.EqualFold(*onOld.OurPostingStatus, utils.POSTING_STATUS_PROHIBITED)) {
		return 0, false
	}

	return home.Groupid, true
}

// rehomeOne decides and makes the move for one post. It returns true when the post was moved or
// withdrawn.
func rehomeOne(db *gorm.DB, msgID uint64, old TNPoint, allIDs []uint64) bool {
	var home, target uint64
	var postAgain bool

	err := db.Transaction(func(tx *gorm.DB) error {
		var m struct {
			Lat      *float64
			Lng      *float64
			Fromuser *uint64
		}
		tx.Clauses(clause.Locking{Strength: "UPDATE"}).Table("messages").
			Select("lat, lng, fromuser").Where("id = ?", msgID).Scan(&m)
		if m.Lat == nil || m.Lng == nil || m.Fromuser == nil || *m.Fromuser == 0 {
			return errNoMove
		}

		target = closestGroupID(*m.Lat, *m.Lng)
		oldTarget := closestGroupID(old.Lat, old.Lng)
		if target == 0 || oldTarget == 0 || oldTarget == target {
			return errNoMove
		}

		var rows []tnCopyRow
		tx.Clauses(clause.Locking{Strength: "UPDATE"}).Table("messages_groups").
			Select("groupid, COALESCE(collection, '') AS collection, deleted, heldby, needs_moderator, mod_messaging_allowed, rippled_in").
			Where("msgid = ?", msgID).Scan(&rows)

		var ok bool
		home, ok = movable(tx, msgID, *m.Fromuser, oldTarget, target, rows)
		if !ok {
			return errNoMove
		}

		// Another post of the same TN post already at home on the new community.
		var others int64
		tx.Table("messages_groups").
			Where("msgid IN ? AND msgid <> ? AND groupid = ? AND rippled_in = 0 AND deleted = 0 AND collection IN ?",
				allIDs, msgID, target, []string{utils.COLLECTION_APPROVED, utils.COLLECTION_PENDING}).
			Count(&others)
		postAgain = others == 0

		if err := tx.Table("rippling_reach").Where("msgid = ?", msgID).Delete(nil).Error; err != nil {
			return err
		}
		if err := tx.Table("messages_spatial").Where("msgid = ?", msgID).Delete(nil).Error; err != nil {
			return err
		}

		if !postAgain {
			return withdrawTN(tx, msgID, *m.Fromuser, home, target)
		}
		return postTNAgain(tx, msgID, *m.Fromuser, home, target)
	})
	if errors.Is(err, errNoMove) {
		return false
	}
	if err != nil {
		// The SQL error itself is reported by the database logger.
		log.Printf("TN rehome: msgid=%d from %d to %d failed: %v", msgID, home, target, err)
		return false
	}

	log.Printf("TN rehome: msgid=%d from %d to %d (posted again: %v)", msgID, home, target, postAgain)
	return true
}

// withdrawTN withdraws a post whose item another post of the same TN post already carries on the
// new community.
func withdrawTN(tx *gorm.DB, msgID, fromuser, home, target uint64) error {
	if err := tx.Table("messages_groups").Where("msgid = ? AND deleted = 0", msgID).
		Update("deleted", 1).Error; err != nil {
		return err
	}
	if err := tx.Table("messages").Where("id = ?", msgID).Update("deleted", gorm.Expr("NOW()")).Error; err != nil {
		return err
	}
	return tx.Table("logs").Create(map[string]interface{}{
		"timestamp": gorm.Expr("NOW()"), "type": flog.LOG_TYPE_MESSAGE, "subtype": flog.LOG_SUBTYPE_DELETED,
		"msgid": msgID, "groupid": home, "user": fromuser,
		"text": fmt.Sprintf("Withdrawn by a Trash Nothing location edit: another post of the same item is on community %d", target),
	}).Error
}

// postTNAgain moves a post from home to target.
func postTNAgain(tx *gorm.DB, msgID, fromuser, home, target uint64) error {
	// The old home copy and the copies rippling made untouched (approved, not held, not sent back)
	// go entirely, so the post can ripple back to them. Any other copy is one a moderator dealt
	// with: it is marked removed, so it keeps its row, stays out of that community and leaves its
	// queue. (An owner's edit has already turned a Rejected copy back to Pending by now, see
	// applyPatchMessageCore, so a rejection is recognised by the copy no longer being Approved.)
	if err := tx.Table("messages_groups").Where("msgid = ? AND groupid = ?", msgID, home).Delete(nil).Error; err != nil {
		return err
	}
	if err := tx.Table("messages_groups").
		Where("msgid = ? AND groupid <> ? AND rippled_in = 1 AND deleted = 0 AND collection = ? AND heldby IS NULL AND needs_moderator = 0",
			msgID, target, utils.COLLECTION_APPROVED).
		Delete(nil).Error; err != nil {
		return err
	}
	if err := tx.Table("messages_groups").
		Where("msgid = ? AND groupid <> ? AND deleted = 0", msgID, target).
		Update("deleted", 1).Error; err != nil {
		return err
	}

	// A copy that had already rippled into the new community becomes its home copy. Otherwise
	// the post arrives there Pending, for the content check, like any new TN post. Either way it
	// is a community the member did not choose, so no consent to moderator messages: a rippled
	// copy takes the column default, which reads as "chosen".
	// keep-raw: an insert-or-update through GORM's own clause; on PostgreSQL the translation layer adds the unique key.
	if err := tx.Table("messages_groups").Clauses(clause.OnConflict{
		DoUpdates: clause.Assignments(map[string]interface{}{"rippled_in": 0, "mod_messaging_allowed": 0}),
	}).Create(map[string]interface{}{
		"msgid":      msgID,
		"groupid":    target,
		"collection": utils.COLLECTION_PENDING,
		"arrival":    gorm.Expr("NOW()"),
		// Denormalised copy of messages.type, as every other insert writes it.
		"msgtype":               gorm.Expr("(SELECT type FROM messages WHERE id = ?)", msgID),
		"rippled_in":            0,
		"mod_messaging_allowed": 0,
	}).Error; err != nil {
		return err
	}

	if err := writeTNUnaddressedMembership(tx, fromuser, target); err != nil {
		return err
	}

	if err := tx.Table("messages_postings").Create(map[string]interface{}{
		"msgid": msgID, "groupid": target, "repost": 1,
	}).Error; err != nil {
		return err
	}

	// One log for each community, so the move shows on both in ModTools.
	if err := tx.Table("logs").Create(map[string]interface{}{
		"timestamp": gorm.Expr("NOW()"), "type": flog.LOG_TYPE_MESSAGE, "subtype": flog.LOG_SUBTYPE_DELETED,
		"msgid": msgID, "groupid": home, "user": fromuser,
		"text": fmt.Sprintf("Moved to community %d by a Trash Nothing location edit", target),
	}).Error; err != nil {
		return err
	}
	return tx.Table("logs").Create(map[string]interface{}{
		"timestamp": gorm.Expr("NOW()"), "type": flog.LOG_TYPE_MESSAGE, "subtype": flog.LOG_SUBTYPE_REPOST,
		"msgid": msgID, "groupid": target, "user": fromuser,
		"text": fmt.Sprintf("Moved here from community %d by a Trash Nothing location edit", home),
	}).Error
}

// writeTNUnaddressedMembership gives a TN member the membership ingestion writes on a community
// they did not choose (GroupPostIngestionService::writeMembership): approved, implicit, mail off,
// with its history row and join log. An existing membership is left as it is.
func writeTNUnaddressedMembership(tx *gorm.DB, userid, groupid uint64) error {
	var existing int64
	tx.Table("memberships").Where("userid = ? AND groupid = ?", userid, groupid).Count(&existing)
	if existing > 0 {
		return nil
	}

	origin := addedorigin.ForInsert("message.RehomeTNMessages", userid, groupid, addedorigin.TNUnaddressed)
	if err := tx.Table("memberships").Create(map[string]interface{}{
		"userid":              userid,
		"groupid":             groupid,
		"role":                utils.ROLE_MEMBER,
		"collection":          utils.COLLECTION_APPROVED,
		"ourPostingStatus":    utils.POSTING_STATUS_DEFAULT,
		"added_origin":        origin,
		"added":               gorm.Expr("NOW()"),
		"emailfrequency":      0,
		"eventsallowed":       0,
		"volunteeringallowed": 0,
		"implicit":            1,
	}).Error; err != nil {
		return err
	}

	if err := tx.Table("memberships_history").Create(map[string]interface{}{
		"userid": userid, "groupid": groupid, "collection": utils.COLLECTION_APPROVED,
		"processingrequired": 1, "added_origin": origin, "added": gorm.Expr("NOW()"),
	}).Error; err != nil {
		return err
	}

	return tx.Table("logs").Create(map[string]interface{}{
		"timestamp": gorm.Expr("NOW()"), "type": flog.LOG_TYPE_GROUP, "subtype": flog.LOG_SUBTYPE_JOINED,
		"user": userid, "groupid": groupid, "text": tnJoinLogUnaddressed,
	}).Error
}
