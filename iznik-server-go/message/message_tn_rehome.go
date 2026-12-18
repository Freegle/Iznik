package message

import (
	"fmt"
	"log"

	"github.com/freegle/iznik-server-go/location"
	flog "github.com/freegle/iznik-server-go/log"
	"github.com/freegle/iznik-server-go/utils"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/plugin/dbresolver"
)

// RehomeTNMessage moves a Trash Nothing post whose location has just been edited into another
// community's area. TN posts are placed on the community whose area holds their coordinates
// (PostSyncer::findGroupByLocation in iznik-batch), and ripple from there. A member who posts
// with an old address and corrects it a minute later (Discourse 10379) would otherwise leave the
// post on the old community and every community it rippled into, 100 miles from the item.
//
// So the post is withdrawn and posted again:
//   - every copy, home and rippled, is marked removed. A removed copy keeps its row, which stops
//     the post rippling back into that community (see .claude/rules/rippling.md);
//   - the reach row and the browse index row go, so nothing is left pointing at the old place;
//   - the community that now holds the post gets a Pending home copy. The content check approves
//     it as it does any new TN post, and the reach starts again from there once it is approved.
//
// The membership behind the new home copy is written by tn:reconcile-memberships, as for any TN
// post on a community the member did not choose; the content check does not need it.
//
// One TN post can be several of our posts: the email path made one per community it was
// cross-posted to. Only one of them is posted again on the new community, so it does not get
// the same item twice; the others are withdrawn. If one is already there, none is posted again.
//
// Nothing moves when no community is near the new point, and a post with no live home copy
// (withdrawn, or removed by a moderator) is left alone. Returns the ids of the posts moved to
// the new community (at most one).
func RehomeTNMessages(db *gorm.DB, msgIDs []uint64, lat, lng float64) []uint64 {
	// (0,0) is the codebase-wide "location unknown" sentinel, not a place.
	if lat == 0 && lng == 0 {
		return nil
	}

	near := location.ClosestGroups(lat, lng, location.NEARBY, 1)
	if len(near) == 0 {
		return nil
	}
	target := near[0].ID

	// Read the home copies from the write node: the edit that called this has just written.
	homesOf := map[uint64][]uint64{}
	covered := false
	for _, id := range msgIDs {
		var homes []uint64
		db.Clauses(dbresolver.Write).Table("messages_groups").
			Where("msgid = ? AND rippled_in = 0 AND deleted = 0", id).
			Pluck("groupid", &homes)
		homesOf[id] = homes
		if containsUint64(homes, target) {
			covered = true
		}
	}

	var moved []uint64
	for _, id := range msgIDs {
		homes := homesOf[id]
		if len(homes) == 0 || containsUint64(homes, target) {
			continue
		}
		postAgain := !covered
		if rehomeOne(db, id, homes, target, postAgain) && postAgain {
			covered = true
			moved = append(moved, id)
		}
	}
	return moved
}

// rehomeOne withdraws every copy of one post and, when postAgain is set, posts it again as a
// Pending home copy on target.
func rehomeOne(db *gorm.DB, msgID uint64, homes []uint64, target uint64, postAgain bool) bool {
	err := db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Table("messages_groups").
			Where("msgid = ? AND groupid <> ?", msgID, target).
			Update("deleted", 1).Error; err != nil {
			return err
		}

		if err := tx.Table("rippling_reach").Where("msgid = ?", msgID).Delete(nil).Error; err != nil {
			return err
		}
		if err := tx.Table("messages_spatial").Where("msgid = ?", msgID).Delete(nil).Error; err != nil {
			return err
		}

		if !postAgain {
			// The new community already has this item from another of the member's posts.
			return tx.Table("messages_groups").Where("msgid = ? AND groupid = ?", msgID, target).
				Update("deleted", 1).Error
		}

		// The new community may already have a row: a copy rippled in from the old home, or one
		// removed earlier. Either way it becomes the live home copy, waiting for its check.
		if err := tx.Table("messages_groups").Clauses(clause.OnConflict{
			DoUpdates: clause.Assignments(map[string]interface{}{
				"collection":              utils.COLLECTION_PENDING,
				"arrival":                 gorm.Expr("NOW()"),
				"deleted":                 0,
				"rippled_in":              0,
				"approvedby":              nil,
				"approvedat":              nil,
				"contentcheck_checked_at": nil,
				"contentcheck_reasons":    nil,
				"needs_moderator":         0,
				"locked_by_home":          0,
				"mod_messaging_allowed":   0,
			}),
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

		if err := tx.Table("messages_postings").Create(map[string]interface{}{
			"msgid": msgID, "groupid": target, "repost": 1,
		}).Error; err != nil {
			return err
		}

		return tx.Table("logs").Create(map[string]interface{}{
			"timestamp": gorm.Expr("NOW()"),
			"type":      flog.LOG_TYPE_MESSAGE,
			"subtype":   flog.LOG_SUBTYPE_REPOST,
			"msgid":     msgID,
			"groupid":   target,
			"text":      fmt.Sprintf("Moved by a Trash Nothing location edit from community %v", homes),
		}).Error
	})
	if err != nil {
		log.Printf("TN rehome: msgid=%d to group %d failed: %v", msgID, target, err)
		return false
	}

	if postAgain {
		log.Printf("TN rehome: msgid=%d moved from %v to %d after a location edit", msgID, homes, target)
	} else {
		log.Printf("TN rehome: msgid=%d withdrawn from %v; another post of the same TN post is on %d", msgID, homes, target)
	}
	return true
}
