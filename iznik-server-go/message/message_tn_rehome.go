package message

import (
	"fmt"
	"log"
	"math"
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

// TNPoint is a post's coordinates before an edit, so a move can tell a real change of location
// from an edit that resends the same point.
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

// RehomeTNMessages moves a Trash Nothing post whose location has been edited into another
// community's area. TN posts the member did not address to a community are placed on the one
// whose area holds their coordinates (PostSyncer::placement in iznik-batch), and ripple from
// there. A member who posts with an old address and corrects it a minute later (Discourse 10379)
// would otherwise leave the post on the old community and every community it rippled into.
//
// It moves only when all of these hold, so an ordinary edit never moves anything:
//   - the edit changed the coordinates;
//   - the old point lay in the post's home community and the new one lies in another, so the
//     post was where its point said, and Go and the batch agree about the old placement;
//   - the member did not choose the home community (its copy allows moderator messages only
//     when they did), and no moderator is holding it, has sent it back, or turned it away;
//   - the post has no outcome, the member is not moderated on the old community or banned on
//     the new one, and the new community has not already removed or turned away a copy.
//
// A move withdraws the post and posts it again. The copies rippling made, and the old home copy,
// are deleted outright rather than marked removed, so the post can ripple back to them from its
// new home; copies a moderator removed keep their rows and so stay blocked. The reach row and the
// browse index row go. The new community gets a Pending home copy, which the content check
// approves as it does any new TN post (or, when the post had already rippled there, that copy
// becomes the home copy), and the member gets the membership ingestion would have written.
//
// One TN post can be several of our posts: the email path made one per community it was sent to.
// If another of them is already live on the new community, this one is withdrawn instead, so the
// community does not get the item twice.
//
// Returns the ids of the posts moved.
func RehomeTNMessages(db *gorm.DB, msgIDs []uint64, before map[uint64]TNPoint, lat, lng float64) []uint64 {
	target := closestGroupID(lat, lng)
	if target == 0 {
		return nil
	}

	var liveOnTarget int64
	db.Clauses(dbresolver.Write).Table("messages_groups").
		Where("msgid IN ? AND groupid = ? AND deleted = 0 AND collection IN ?", msgIDs, target,
			[]string{utils.COLLECTION_APPROVED, utils.COLLECTION_PENDING}).
		Count(&liveOnTarget)
	covered := liveOnTarget > 0

	var moved []uint64
	for _, id := range msgIDs {
		old, ok := before[id]
		if !ok || (math.Abs(old.Lat-lat) < 1e-6 && math.Abs(old.Lng-lng) < 1e-6) {
			continue
		}
		home, fromuser, ok := movableHome(db, id, closestGroupID(old.Lat, old.Lng), target)
		if !ok {
			continue
		}
		if rehomeOne(db, id, fromuser, home, target, !covered) && !covered {
			covered = true
			moved = append(moved, id)
		}
	}
	return moved
}

// movableHome returns the post's home community and poster when the post may be moved from
// oldTarget, where its old point lay, to target.
func movableHome(db *gorm.DB, msgID, oldTarget, target uint64) (uint64, uint64, bool) {
	if oldTarget == 0 || oldTarget == target {
		return 0, 0, false
	}
	// A fresh statement per query: one *gorm.DB carried across queries keeps each query's
	// Where clauses and adds them to the next.
	w := func() *gorm.DB { return db.Clauses(dbresolver.Write) }

	type copyRow struct {
		Groupid             uint64
		Collection          string
		Deleted             int
		Heldby              *uint64
		NeedsModerator      int
		ModMessagingAllowed int
		RippledIn           int
	}
	var rows []copyRow
	w().Table("messages_groups").
		Select("groupid, COALESCE(collection, '') AS collection, deleted, heldby, needs_moderator, mod_messaging_allowed, rippled_in").
		Where("msgid = ?", msgID).Scan(&rows)

	var homes []copyRow
	var onTarget *copyRow
	for i, r := range rows {
		if r.RippledIn == 0 && r.Deleted == 0 {
			homes = append(homes, r)
		}
		if r.Groupid == target {
			onTarget = &rows[i]
		}
	}
	if len(homes) != 1 || homes[0].Groupid != oldTarget {
		return 0, 0, false
	}
	home := homes[0]
	if home.ModMessagingAllowed == 1 || home.Heldby != nil || home.NeedsModerator == 1 ||
		(home.Collection != utils.COLLECTION_APPROVED && home.Collection != utils.COLLECTION_PENDING) {
		return 0, 0, false
	}
	if onTarget != nil && (onTarget.Deleted == 1 || onTarget.Heldby != nil || onTarget.NeedsModerator == 1 ||
		onTarget.Collection != utils.COLLECTION_APPROVED) {
		return 0, 0, false
	}

	var outcomes int64
	w().Table("messages_outcomes").Where("msgid = ?", msgID).Count(&outcomes)
	if outcomes > 0 {
		return 0, 0, false
	}

	var fromuser uint64
	w().Table("messages").Select("COALESCE(fromuser, 0)").Where("id = ?", msgID).Scan(&fromuser)
	if fromuser == 0 {
		return 0, 0, false
	}

	var banned int64
	w().Table("users_banned").Where("userid = ? AND groupid = ?", fromuser, target).Count(&banned)
	if banned > 0 {
		return 0, 0, false
	}

	var status *string
	w().Table("memberships").Select("ourPostingStatus").Where("userid = ? AND groupid = ?", fromuser, home.Groupid).Scan(&status)
	if status != nil && (strings.EqualFold(*status, utils.POSTING_STATUS_MODERATED) || strings.EqualFold(*status, utils.POSTING_STATUS_PROHIBITED)) {
		return 0, 0, false
	}

	return home.Groupid, fromuser, true
}

// rehomeOne withdraws one post from home and, when postAgain is set, posts it again on target.
func rehomeOne(db *gorm.DB, msgID, fromuser, home, target uint64, postAgain bool) bool {
	err := db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Table("rippling_reach").Where("msgid = ?", msgID).Delete(nil).Error; err != nil {
			return err
		}
		if err := tx.Table("messages_spatial").Where("msgid = ?", msgID).Delete(nil).Error; err != nil {
			return err
		}

		if !postAgain {
			// The new community already has this item from another of the member's posts.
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

		// The old home copy and the copies rippling made go entirely, so the post can ripple
		// back to them from its new home. Copies a moderator removed keep their rows.
		if err := tx.Table("messages_groups").
			Where("msgid = ? AND groupid <> ? AND deleted = 0", msgID, target).
			Delete(nil).Error; err != nil {
			return err
		}

		// A copy that had already rippled into the new community becomes its home copy. Otherwise
		// the post arrives there Pending, for the content check, like any new TN post.
		if err := tx.Table("messages_groups").Clauses(clause.OnConflict{
			DoUpdates: clause.Assignments(map[string]interface{}{"rippled_in": 0}),
		}).Create(map[string]interface{}{
			"msgid":      msgID,
			"groupid":    target,
			"collection": utils.COLLECTION_PENDING,
			"arrival":    gorm.Expr("NOW()"),
			// Denormalised copy of messages.type, as every other insert writes it.
			"msgtype":    gorm.Expr("(SELECT type FROM messages WHERE id = ?)", msgID),
			"rippled_in": 0,
			// A community the member did not choose: no consent to moderator messages.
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

		return tx.Table("logs").Create(map[string]interface{}{
			"timestamp": gorm.Expr("NOW()"), "type": flog.LOG_TYPE_MESSAGE, "subtype": flog.LOG_SUBTYPE_REPOST,
			"msgid": msgID, "groupid": target, "user": fromuser,
			"text": fmt.Sprintf("Moved here from community %d by a Trash Nothing location edit", home),
		}).Error
	})
	if err != nil {
		log.Printf("TN rehome: msgid=%d from %d to %d failed: %v", msgID, home, target, err)
		return false
	}

	log.Printf("TN rehome: msgid=%d from %d to %d (posted again: %v)", msgID, home, target, postAgain)
	return true
}

// writeTNUnaddressedMembership gives a TN member the membership ingestion writes on a community
// they did not choose (GroupPostIngestionService::writeMembership): approved, implicit, mail off,
// with its history row and join log. An existing membership is left as it is.
func writeTNUnaddressedMembership(tx *gorm.DB, userid, groupid uint64) error {
	origin := addedorigin.ForInsert("message.RehomeTNMessages", userid, groupid, addedorigin.TNUnaddressed)
	res := tx.Table("memberships").Clauses(clause.Insert{Modifier: "IGNORE"}).Create(map[string]interface{}{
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
	})
	if res.Error != nil || res.RowsAffected == 0 {
		return res.Error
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
