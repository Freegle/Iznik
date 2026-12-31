package message

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/freegle/iznik-server-go/aiimage"
	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/queue"
	"github.com/freegle/iznik-server-go/utils"
	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// BulkItem is one catalogue item within a bulk-offer ("clearance") message.
// A message is a bulk offer when it has rows in messages_bulk_items; the message
// itself stays a normal Offer. See plans/active/bulk-offer-clearance-design.md.
type BulkItem struct {
	ID       uint64 `json:"id" gorm:"primary_key"`
	Msgid    uint64 `json:"-"`
	Position uint   `json:"position"`
	Name     string `json:"name"`
	Quantity uint   `json:"quantity"`
	// Available is the owner's per-item on-offer flag: false once they mark the
	// item taken/gone (here or via the logged-out secret-link update page).
	Available   bool    `json:"available"`
	Condition   string  `json:"condition"`
	Dimensions  *string `json:"dimensions"`
	Photourl    *string `json:"photourl,omitempty"`
	Description *string `json:"description"`
	// Photos for this item, grouped from the message's attachments by bulkitemid.
	Attachments []MessageAttachment `json:"attachments" gorm:"-"`
	// Interest summary (visible to everyone).
	Interestcount      int `json:"interestcount" gorm:"-"`
	Interestedquantity int `json:"interestedquantity" gorm:"-"`
	// The calling user's own interest in this item, if any.
	Yourinterest *BulkItemInterest `json:"yourinterest,omitempty" gorm:"-"`
	// The full interest list — only populated for the offerer / a moderator.
	Interest []BulkItemInterest `json:"interest,omitempty" gorm:"-"`
}

func (BulkItem) TableName() string {
	return "messages_bulk_items"
}

// BulkItemInterest is one user's interest in one catalogue item.
type BulkItemInterest struct {
	ID         uint64  `json:"id" gorm:"primary_key"`
	Bulkitemid uint64  `json:"bulkitemid"`
	Msgid      uint64  `json:"-"`
	Userid     uint64  `json:"userid"`
	Quantity   uint    `json:"quantity"`
	Cancollect *string `json:"cancollect"`
	State      string  `json:"state"`
	Chatid     *uint64 `json:"chatid,omitempty"`
}

func (BulkItemInterest) TableName() string {
	return "messages_bulk_items_interest"
}

// interestIsActive reports whether an interest state counts towards the public
// interest summary (everything except explicit withdrawal/rejection).
func interestIsActive(state string) bool {
	return state != "Withdrawn" && state != "Rejected"
}

// linkBulkItemAttachment maps an existing message attachment to a bulk-offer
// catalogue item. This replaces the former messages_attachments.bulkitemid
// column with a separate join table so the core attachments table is untouched.
// One attachment belongs to at most one item (unique attachmentid).
func linkBulkItemAttachment(db *gorm.DB, bulkitemid uint64, attachmentid uint64) {
	db.Table("messages_bulk_item_attachments").Clauses(clause.OnConflict{
		DoUpdates: clause.Set{
			{Column: clause.Column{Name: "bulkitemid"}, Value: clause.Column{Table: "excluded", Name: "bulkitemid"}},
		},
	}).Create(map[string]interface{}{
		"bulkitemid":   bulkitemid,
		"attachmentid": attachmentid,
	})
}

// loadAccessInstructions / saveAccessInstructions replace the former
// messages.accessinstructions column with a separate per-offer table, keeping the
// core messages table untouched.
func loadAccessInstructions(db *gorm.DB, msgid uint64) string {
	var ai string
	db.Table("messages_bulk_access").Select("COALESCE(accessinstructions, '')").Where("msgid = ?", msgid).Scan(&ai)
	return ai
}

func saveAccessInstructions(db *gorm.DB, msgid uint64, instructions string) {
	db.Table("messages_bulk_access").Clauses(clause.OnConflict{
		DoUpdates: clause.Set{
			{Column: clause.Column{Name: "accessinstructions"}, Value: clause.Column{Table: "excluded", Name: "accessinstructions"}},
		},
	}).Create(map[string]interface{}{
		"msgid":              msgid,
		"accessinstructions": instructions,
	})
}

// LoadBulkItems returns the catalogue for a message, grouping the supplied
// (already path-resolved) attachments by bulkitemid and computing per-item
// interest. The full per-user interest list is only included when
// canSeeInterest is true (the offerer or a moderator). Returns nil for a
// non-bulk message so the JSON field is omitted.
func LoadBulkItems(db *gorm.DB, msgid uint64, myid uint64, canSeeInterest bool, attachments []MessageAttachment) []BulkItem {
	var items []BulkItem
	db.Table("messages_bulk_items").
		Select("id, msgid, position, name, quantity, available, `condition`, dimensions, photourl, description").
		Where("msgid = ?", msgid).
		Order("position ASC, id ASC").
		Scan(&items)

	if len(items) == 0 {
		return nil
	}

	var interest []BulkItemInterest
	db.Table("messages_bulk_items_interest").
		Select("id, bulkitemid, msgid, userid, quantity, cancollect, state, chatid").
		Where("msgid = ?", msgid).
		Scan(&interest)

	// Index interest by bulk item id.
	byItem := map[uint64][]BulkItemInterest{}
	for _, in := range interest {
		byItem[in.Bulkitemid] = append(byItem[in.Bulkitemid], in)
	}

	for i := range items {
		item := &items[i]

		// Group photos belonging to this item.
		for _, a := range attachments {
			if a.Bulkitemid != nil && *a.Bulkitemid == item.ID {
				item.Attachments = append(item.Attachments, a)
			}
		}

		// Summarise interest and pick out the caller's own row.
		for _, in := range byItem[item.ID] {
			if interestIsActive(in.State) {
				item.Interestcount++
				item.Interestedquantity += int(in.Quantity)
			}
			if in.Userid == myid {
				row := in
				item.Yourinterest = &row
			}
			if canSeeInterest {
				item.Interest = append(item.Interest, in)
			}
		}
	}

	return items
}

// handleBulkInterest records the calling user's interest in one or more catalogue
// items of a bulk offer, and posts a single consolidated "Interested" chat reply
// to the offerer summarising the selection. Re-expressing interest updates the
// existing rows; a quantity of 0 withdraws interest in that item.
func handleBulkInterest(c *fiber.Ctx, myid uint64, req PostMessageRequest) error {
	db := database.DBConn

	if len(req.BulkInterest) == 0 {
		return fiber.NewError(fiber.StatusBadRequest, "bulkinterest is required")
	}

	var fromuser uint64
	db.Table("messages").Select("fromuser").Where("id = ? AND deleted IS NULL", req.ID).Scan(&fromuser)
	if fromuser == 0 {
		return fiber.NewError(fiber.StatusNotFound, "Message not found")
	}

	// Whose interest are we recording? By default the caller's own. The offerer
	// may record a replier's interest on their behalf (e.g. the replier asked
	// for an extra item in free-text chat) by passing interestuserid.
	target := myid
	if req.Interestuserid != nil && *req.Interestuserid != myid {
		if myid != fromuser {
			return fiber.NewError(fiber.StatusForbidden, "Only the giver can record interest for another freegler")
		}
		target = *req.Interestuserid
	}
	if target == fromuser {
		return fiber.NewError(fiber.StatusBadRequest, "Cannot register interest in your own post")
	}

	// The giver changes only the items of someone who has already replied, by registering
	// interest or in chat. What that member wrote, and where they can collect from, stay theirs.
	forOther := target != myid
	if forOther {
		var replied int64
		db.Table("messages_bulk_items_interest").Where("msgid = ? AND userid = ?", req.ID, target).Count(&replied)
		if replied == 0 {
			db.Table("chat_messages").
				Joins("JOIN chat_rooms ON chat_rooms.id = chat_messages.chatid").
				Where("chat_messages.refmsgid = ? AND chat_messages.userid = ? AND chat_rooms.chattype = ? AND ? IN (chat_rooms.user1, chat_rooms.user2)",
					req.ID, target, utils.CHAT_TYPE_USER2USER, fromuser).
				Count(&replied)
		}
		if replied == 0 {
			return fiber.NewError(fiber.StatusForbidden, "That freegler has not replied to this post")
		}
		req.Comment = nil
		for i := range req.BulkInterest {
			req.BulkInterest[i].Cancollect = nil
		}
	}

	// What the person had asked for before the giver's change, for the note to them. When the person
	// changes their own request, their own message says what they want, so a note still waiting is dropped.
	var before map[string]uint
	if forOther {
		before = activeInterest(db, req.ID, target)
	} else {
		dropGiverChangeNotes(db, req.ID, target)
	}

	// Validate each item belongs to this message, then split into active picks
	// and withdrawals. Withdrawals don't need a chat room.
	type selected struct {
		bulkitemid uint64
		name       string
		qty        uint
		cancollect *string
	}
	var picked []selected
	var withdraw []uint64

	for _, in := range req.BulkInterest {
		var itemName string
		var available uint
		var itemMsgid uint64
		db.Table("messages_bulk_items").Select("name, quantity, msgid").Where("id = ?", in.Bulkitemid).
			Row().Scan(&itemName, &available, &itemMsgid)
		if itemMsgid != req.ID {
			// Unknown item or item from another post — ignore it.
			continue
		}
		if in.Quantity <= 0 {
			withdraw = append(withdraw, in.Bulkitemid)
			continue
		}
		qty := uint(in.Quantity)
		if available > 0 && qty > available {
			qty = available
		}
		picked = append(picked, selected{bulkitemid: in.Bulkitemid, name: itemName, qty: qty, cancollect: in.Cancollect})
	}

	// A member registering their own interest is replying, so the reply rule applies and a refused member writes no
	// interest row. A withdrawal and a giver recording interest for someone else are not replies.
	if len(picked) > 0 && target == myid && ReplyRefused(db, target, req.ID) {
		return fiber.NewError(fiber.StatusForbidden, "User banned from group")
	}

	// Withdraw interest (keep the row for history). No chat room needed.
	for _, id := range withdraw {
		db.Table("messages_bulk_items_interest").Where("bulkitemid = ? AND userid = ?", id, target).
			Updates(map[string]interface{}{"state": gorm.Expr("'Withdrawn'"), "quantity": gorm.Expr("0")})
	}

	var chatid uint64
	if len(picked) > 0 {
		// Only now do we need a conversation between the replier and the offerer.
		chatid = findOrCreateUser2UserRoom(db, target, fromuser)

		for _, p := range picked {
			// Preserve an offerer-set state (Reserved/Collected/Rejected) — a
			// replier re-expressing interest must not reset their allocation.
			updates := clause.Set{
				{Column: clause.Column{Name: "quantity"}, Value: clause.Column{Table: "excluded", Name: "quantity"}},
				{Column: clause.Column{Name: "chatid"}, Value: clause.Column{Table: "excluded", Name: "chatid"}},
				{Column: clause.Column{Name: "state"}, Value: gorm.Expr("IF(state IN ('Reserved','Collected','Rejected'), state, 'Interested')")},
			}
			if !forOther {
				updates = append(updates, clause.Assignment{Column: clause.Column{Name: "cancollect"}, Value: clause.Column{Table: "excluded", Name: "cancollect"}})
			}
			db.Table("messages_bulk_items_interest").Clauses(clause.OnConflict{
				DoUpdates: updates,
			}).Create(map[string]interface{}{
				"bulkitemid": p.bulkitemid,
				"msgid":      req.ID,
				"userid":     target,
				"quantity":   p.qty,
				"cancollect": p.cancollect,
				"chatid":     chatid,
				"state":      gorm.Expr("'Interested'"),
			})
		}

		// Map each item to its catalogue reference number (1-based, in catalogue
		// order) — the same #n the offer body and the on-site catalogue show.
		// Including it makes the reply unambiguous even when two items share a
		// name (e.g. two swivel chairs of different colours), so a human or the
		// Freegle Helper / AI can map each line straight back to the offer.
		type orderedItem struct{ ID uint64 }
		var ordered []orderedItem
		db.Table("messages_bulk_items").Select("id").Where("msgid = ?", req.ID).
			Order("position ASC, id ASC").Scan(&ordered)
		refByItem := make(map[uint64]int, len(ordered))
		for i, o := range ordered {
			refByItem[o.ID] = i + 1
		}

		// List the picks in catalogue order so the reply reads top-to-bottom.
		sort.SliceStable(picked, func(i, j int) bool {
			return refByItem[picked[i].bulkitemid] < refByItem[picked[j].bulkitemid]
		})

		// The chat is the replier's own words, so the giver's change writes nothing in it.
		if forOther {
			queueGiverChangeNote(db, req.ID, fromuser, target, before)
			return c.JSON(fiber.Map{"ret": 0, "status": "Success", "chatid": chatid})
		}

		// One consolidated Interested chat reply: insert the first time, update
		// it on re-express (so the thread isn't spammed with duplicates).
		// Structured one-item-per-line with the reference number, quantity and
		// name; newline-separated so it stays machine-parseable. Names are
		// flattened to a single line to keep the format predictable.
		var lines []string
		for _, p := range picked {
			name := strings.Join(strings.Fields(p.name), " ")
			lines = append(lines, fmt.Sprintf("#%d %s × %d", refByItem[p.bulkitemid], name, p.qty))
		}
		body := "I'd like these items from your offer:\n" + strings.Join(lines, "\n")
		for _, p := range picked {
			if p.cancollect != nil && strings.TrimSpace(*p.cancollect) != "" {
				body += "\nI can collect: " + strings.TrimSpace(*p.cancollect)
				break
			}
		}
		// The recipient's own free-text message to the giver, if they added one.
		if req.Comment != nil && strings.TrimSpace(*req.Comment) != "" {
			body += "\n\n" + strings.TrimSpace(*req.Comment)
		}
		var existingID uint64
		db.Table("chat_messages").Select("id").
			Where("chatid = ? AND userid = ? AND refmsgid = ? AND type = ?", chatid, target, req.ID, utils.CHAT_MESSAGE_INTERESTED).
			Order("id DESC").Limit(1).Scan(&existingID)
		if existingID > 0 {
			db.Table("chat_messages").Where("id = ?", existingID).
				Updates(map[string]interface{}{
					"message": body, "date": time.Now(),
					// New text is checked again before anyone is shown it, as a new message is. The giver
					// was told when it first arrived, so the batch does not push it or reopen the chat again.
					// A message held for review or rejected by a moderator stays so.
					"processingrequired": 1, "processingsuccessful": 0,
					"processingfailreason": "TextChanged",
				})
		} else {
			// Identical to 54b1921a63a5
			// (sendAccessInstructions, below); converted together per gate (h).
			db.Table("chat_messages").Create(map[string]interface{}{
				"chatid": chatid, "userid": target, "type": utils.CHAT_MESSAGE_INTERESTED,
				"refmsgid": req.ID, "date": time.Now(), "message": body,
				"processingrequired": gorm.Expr("1"),
			})
		}
		db.Table("chat_rooms").Where("id = ?", chatid).Update("latestmessage", gorm.Expr("NOW()"))
	}

	if forOther {
		queueGiverChangeNote(db, req.ID, fromuser, target, before)
	}

	return c.JSON(fiber.Map{"ret": 0, "status": "Success", "chatid": chatid})
}

// giverChangeNoteDelay is how long the note about a giver's change waits before it goes, so that
// several changes in a row (tapping + and - a few times) make one line.
const giverChangeNoteDelay = 60

// activeInterest is what someone has asked for on a post: item id to quantity.
func activeInterest(db *gorm.DB, msgid uint64, userid uint64) map[string]uint {
	var rows []struct {
		Bulkitemid uint64
		Quantity   uint
	}
	db.Table("messages_bulk_items_interest").Select("bulkitemid, quantity").
		Where("msgid = ? AND userid = ? AND state NOT IN (?, ?) AND quantity > 0", msgid, userid, "Withdrawn", "Rejected").
		Scan(&rows)
	ret := make(map[string]uint, len(rows))
	for _, r := range rows {
		ret[strconv.FormatUint(r.Bulkitemid, 10)] = r.Quantity
	}
	return ret
}

// queueGiverChangeNote queues the line that tells the person what the giver changed. The batch sends
// it from the giver once a minute has passed with no further change, comparing what the person asked
// for before the first change with what they have then, and sends nothing if that is the same.
// Deploy the batch before this API: a batch that does not know bulk_interest_changed fails the task
// three times and gives up, so a note queued before it is updated is never sent.
func queueGiverChangeNote(db *gorm.DB, msgid uint64, giver uint64, userid uint64, before map[string]uint) {
	data, err := json.Marshal(map[string]interface{}{"msgid": msgid, "giverid": giver, "userid": userid, "before": before})
	if err != nil {
		return
	}
	db.Table("background_tasks").Create(map[string]interface{}{
		"task_type":  queue.TaskBulkInterestChanged,
		"data":       string(data),
		"created_at": gorm.Expr("DATE_ADD(NOW(), INTERVAL ? SECOND)", giverChangeNoteDelay),
	})
}

// dropGiverChangeNotes marks any note about a giver's change to this person's request as done
// without sending it.
func dropGiverChangeNotes(db *gorm.DB, msgid uint64, userid uint64) {
	db.Table("background_tasks").
		Where("task_type = ? AND processed_at IS NULL AND failed_at IS NULL AND JSON_EXTRACT(data, '$.msgid') = ? AND JSON_EXTRACT(data, '$.userid') = ?",
			queue.TaskBulkInterestChanged, msgid, userid).
		Update("processed_at", gorm.Expr("NOW()"))
}

// handleBulkInterestState lets the offerer (or a moderator) move a single
// interest row through its lifecycle: Interested → Reserved → Collected, or
// Rejected/Withdrawn. Repliers cannot change state via this action.
func handleBulkInterestState(c *fiber.Ctx, myid uint64, req PostMessageRequest) error {
	db := database.DBConn

	if req.Bulkitemid == nil || *req.Bulkitemid == 0 || req.Userid == nil || *req.Userid == 0 || req.State == nil {
		return fiber.NewError(fiber.StatusBadRequest, "bulkitemid, userid and state are required")
	}

	switch *req.State {
	case "Interested", "Reserved", "Collected", "Withdrawn", "Rejected":
		// ok
	default:
		return fiber.NewError(fiber.StatusBadRequest, "Invalid state")
	}

	// Resolve the owning message and check permission.
	var msgid, fromuser uint64
	db.Table("messages_bulk_items bi").
		Select("bi.msgid, m.fromuser").
		Joins("INNER JOIN messages m ON m.id = bi.msgid").
		Where("bi.id = ?", *req.Bulkitemid).
		Row().Scan(&msgid, &fromuser)
	if msgid == 0 {
		return fiber.NewError(fiber.StatusNotFound, "Item not found")
	}
	if fromuser != myid && !isModForMessage(db, myid, msgid) {
		return fiber.NewError(fiber.StatusForbidden, "Not your post")
	}

	var priorState string
	db.Table("messages_bulk_items_interest").Select("COALESCE(state, '')").
		Where("bulkitemid = ? AND userid = ?", *req.Bulkitemid, *req.Userid).Scan(&priorState)

	result := db.Table("messages_bulk_items_interest").Where("bulkitemid = ? AND userid = ?", *req.Bulkitemid, *req.Userid).
		Update("state", *req.State)
	if result.RowsAffected == 0 {
		return fiber.NewError(fiber.StatusNotFound, "Interest row not found")
	}

	// Promising an item (moving it to Reserved) reveals the offer's private
	// access instructions to that replier — once, via chat.
	if *req.State == "Reserved" && priorState != "Reserved" {
		sendAccessInstructions(db, msgid, fromuser, *req.Userid)
	}

	// Collected: record who collected the item (messages_by) and update the
	// post's available count via a full recompute. Using recomputeBulkAvailableNow
	// instead of a raw decrement prevents a double-deduction when the external-owner
	// toggle (PostBulkEditOffer) has already marked this item available=0 and
	// recomputed: a second recompute from the same source table is a no-op rather
	// than a further subtraction. Reducing the item's quantity first ensures the
	// recompute reflects the collected units.
	if *req.State == "Collected" && priorState != "Collected" {
		var qty int
		db.Table("messages_bulk_items_interest").Select("COALESCE(quantity, 1)").
			Where("bulkitemid = ? AND userid = ?", *req.Bulkitemid, *req.Userid).Scan(&qty)
		if qty < 1 {
			qty = 1
		}
		db.Table("messages_by").Clauses(clause.OnConflict{
			DoUpdates: clause.Assignments(map[string]interface{}{
				"count": gorm.Expr("count + VALUES(count)"),
			}),
		}).Create(map[string]interface{}{
			"msgid":  msgid,
			"userid": *req.Userid,
			"count":  qty,
		})
		db.Table("messages_bulk_items").Where("id = ?", *req.Bulkitemid).
			Update("quantity", gorm.Expr("GREATEST(0, quantity - ?)", qty))
		// If collecting cleared the remaining stock, mark the line unavailable so
		// the external-owner page reflects it and updated_at bumps for flip-day arms.
		db.Table("messages_bulk_items").Where("id = ? AND quantity = 0", *req.Bulkitemid).
			Update("available", gorm.Expr("0"))
		recomputeBulkAvailableNow(db, msgid)
		recordBulkOutcomeIfComplete(db, msgid)
	}

	return c.JSON(fiber.Map{"ret": 0, "status": "Success"})
}

// handleBulkEditLink mints (or returns the existing) secret token that lets an
// external item-owner update this bulk offer's item availability/counts from a
// logged-out page, without a Freegle login. Owner or moderator only. The token
// authorises ONLY availability/count edits to this one offer (see bulkEdit.go).
func handleBulkEditLink(c *fiber.Ctx, myid uint64, req PostMessageRequest) error {
	db := database.DBConn

	if req.ID == 0 {
		return fiber.NewError(fiber.StatusBadRequest, "id is required")
	}

	var fromuser uint64
	db.Table("messages").Select("fromuser").Where("id = ? AND deleted IS NULL", req.ID).Scan(&fromuser)
	if fromuser == 0 {
		return fiber.NewError(fiber.StatusNotFound, "Message not found")
	}
	if fromuser != myid && !isModForMessage(db, myid, req.ID) {
		return fiber.NewError(fiber.StatusForbidden, "Not your post")
	}

	// Only a bulk offer (one with catalogue items) can have an update link.
	var items int64
	db.Table("messages_bulk_items").Where("msgid = ?", req.ID).Count(&items)
	if items == 0 {
		return fiber.NewError(fiber.StatusBadRequest, "Not a bulk offer")
	}

	token := ensureBulkEditToken(db, req.ID)
	if token == "" {
		return fiber.NewError(fiber.StatusInternalServerError, "Could not create link")
	}

	return c.JSON(fiber.Map{"ret": 0, "status": "Success", "token": token})
}

// sendAccessInstructions delivers the offer's private access instructions to a
// replier via chat, once the offerer has promised (Reserved) them an item. It's
// a no-op when the offer has no instructions set. Exposed (via the var below)
// for tests.
func sendAccessInstructions(db *gorm.DB, msgid uint64, fromuser uint64, touser uint64) {
	ai := strings.TrimSpace(loadAccessInstructions(db, msgid))
	if ai == "" {
		return
	}
	chatid := findOrCreateUser2UserRoom(db, fromuser, touser)
	if chatid == 0 {
		return
	}
	body := "Access instructions for collection:\n" + ai
	// Identical to 1fec19922ea6
	// (handleBulkInterest); converted together per gate (h).
	db.Table("chat_messages").Create(map[string]interface{}{
		"chatid": chatid, "userid": fromuser, "type": utils.CHAT_MESSAGE_DEFAULT,
		"refmsgid": msgid, "date": time.Now(), "message": body,
		"processingrequired": gorm.Expr("1"),
	})
	db.Table("chat_rooms").Where("id = ?", chatid).Update("latestmessage", gorm.Expr("NOW()"))
}

// findOrCreateUser2UserRoom returns the id of the User2User chat room between
// two users, creating it if necessary.
func findOrCreateUser2UserRoom(db *gorm.DB, a uint64, b uint64) uint64 {
	var chatID uint64
	db.Table("chat_rooms").Select("id").
		Where("chattype = ? AND ((user1 = ? AND user2 = ?) OR (user1 = ? AND user2 = ?))", utils.CHAT_TYPE_USER2USER, a, b, b, a).
		Limit(1).Scan(&chatID)

	if chatID == 0 {
		res := gorm.WithResult()
		tx := db.Table("chat_rooms").Clauses(res, clause.OnConflict{
			DoUpdates: clause.Set{
				{Column: clause.Column{Name: "id"}, Value: gorm.Expr("LAST_INSERT_ID(id)")},
				{Column: clause.Column{Name: "latestmessage"}, Value: gorm.Expr("NOW()")},
			},
		}).Create(map[string]interface{}{
			"user1": a, "user2": b, "chattype": utils.CHAT_TYPE_USER2USER, "latestmessage": gorm.Expr("NOW()"),
		})
		if tx.Error != nil || res.Result == nil {
			return 0
		}
		id, err := res.Result.LastInsertId()
		if err != nil {
			return 0
		}
		chatID = uint64(id)
	}

	if chatID == 0 {
		return 0
	}

	// Ensure BOTH participants have a chat_roster row. Without one the chat has no
	// seen-pointer for that user, so it shows permanently unread to the offerer and
	// "mark all read" (handleAllSeen) can never clear it — handleAllSeen UPDATEs
	// existing roster rows only and has no INSERT fallback for User2User chats.
	// GetOrCreateChatRoom (the normal reply path) already creates both roster rows;
	// this bulk-offer-interest path previously created the room WITHOUT them, which
	// stranded the offerer's reply as un-clearable unread. Idempotent
	// (ON DUPLICATE KEY UPDATE no-op) so it also heals a pre-existing roster-less room.
	db.Table("chat_roster").Clauses(clause.OnConflict{
		DoUpdates: clause.Set{
			{Column: clause.Column{Name: "date"}, Value: clause.Column{Name: "date"}},
		},
	}).Create(map[string]interface{}{
		"chatid": chatID,
		"userid": a,
		"status": utils.CHAT_STATUS_ONLINE,
		"date":   gorm.Expr("NOW()"),
	})
	db.Table("chat_roster").Clauses(clause.OnConflict{
		DoUpdates: clause.Set{
			{Column: clause.Column{Name: "date"}, Value: clause.Column{Name: "date"}},
		},
	}).Create(map[string]interface{}{
		"chatid": chatID,
		"userid": b,
		"status": utils.CHAT_STATUS_ONLINE,
		"date":   gorm.Expr("NOW()"),
	})

	return chatID
}

// upsertBulkItems replaces the catalogue for a message from the supplied input.
// Existing items are matched by id; items not present in the input are removed
// (their interest cascades). Returns the total quantity across all items, used
// to keep messages.availableinitially in sync.
func upsertBulkItems(db *gorm.DB, msgid uint64, items []BulkItemInput) int {
	keepIDs := []uint64{}
	total := 0

	for pos, in := range items {
		name := strings.TrimSpace(in.Name)
		if name == "" {
			continue
		}
		qty := in.Quantity
		if qty < 1 {
			qty = 1
		}
		condition := in.Condition
		switch condition {
		case "New", "LikeNew", "Good", "Used", "Poor", "Unknown":
		default:
			condition = "Unknown"
		}

		var itemID uint64
		if in.ID > 0 {
			// Only this post's own items. An id from another post would otherwise be
			// kept, and have this post's photos linked to it.
			var owned int64
			db.Table("messages_bulk_items").Where("id = ? AND msgid = ?", in.ID, msgid).Count(&owned)
			if owned == 0 {
				continue
			}
			itemID = in.ID
			db.Table("messages_bulk_items").Where("id = ? AND msgid = ?", itemID, msgid).
				Updates(map[string]interface{}{
					"position": pos, "name": name, "quantity": qty, "condition": condition,
					"dimensions": in.Dimensions, "photourl": in.Photourl, "description": in.Description,
				})
		} else {
			// Table()+map
			// Create reads the generated id back from the same sql.Result
			// the INSERT returned, under the map key "@id" - see
			// test/insertid_gorm_writeback_test.go.
			row := map[string]interface{}{
				"msgid":       msgid,
				"position":    pos,
				"name":        name,
				"quantity":    qty,
				"condition":   condition,
				"dimensions":  in.Dimensions,
				"photourl":    in.Photourl,
				"description": in.Description,
			}
			if err := db.Table("messages_bulk_items").Create(row).Error; err == nil {
				if id, ok := row["@id"].(int64); ok {
					itemID = uint64(id)
				}
			}
		}

		if itemID > 0 {
			total += qty
			keepIDs = append(keepIDs, itemID)
			// Claim this item's photos for the message (freshly uploaded
			// attachments have no msgid yet; msgid is an existing core column).
			// The (msgid IS NULL OR msgid = ?) guard prevents stealing an
			// attachment that already belongs to a different message. The
			// item linkage lives in the separate messages_bulk_item_attachments
			// table (no schema change to messages_attachments).
			for _, attID := range in.Attachments {
				db.Table("messages_attachments").Where("id = ? AND (msgid IS NULL OR msgid = ?)", attID, msgid).
					Update("msgid", msgid)
				// Link only a photo that is now this post's: the link is an upsert on
				// the attachment, so linking another post's photo would take it off
				// that post's item.
				var mine int64
				db.Table("messages_attachments").Where("id = ? AND msgid = ?", attID, msgid).Count(&mine)
				if mine > 0 {
					linkBulkItemAttachment(db, itemID, attID)
				}
			}
		}
	}

	// Remove items no longer present.
	if len(keepIDs) > 0 {
		db.Table("messages_bulk_items").Where("msgid = ? AND id NOT IN (?)", msgid, keepIDs).Delete(nil)
	} else {
		db.Table("messages_bulk_items").Where("msgid = ?", msgid).Delete(nil)
	}

	return total
}

// BulkItemInput is the create/edit payload for one catalogue item (PUT/PATCH).
type BulkItemInput struct {
	ID          uint64   `json:"id"`
	Name        string   `json:"name"`
	Quantity    int      `json:"quantity"`
	Condition   string   `json:"condition"`
	Dimensions  *string  `json:"dimensions"`
	Photourl    *string  `json:"photourl"`
	Description *string  `json:"description"`
	Attachments []uint64 `json:"attachments"`
}

// buildBulkSummary returns a human-readable textbody summary of a catalogue and
// the collection windows, so consumers with no structured-data channel (Trash
// Nothing, email replies, search, the V1 digest) still see the items and times
// in plain text. Repliers on those channels answer in free text; the Freegle
// Helper later turns that into structured interest.
func buildBulkSummary(items []BulkItemInput, slots []string) string {
	var lines []string
	n := 0
	for _, in := range items {
		name := strings.TrimSpace(in.Name)
		if name == "" {
			continue
		}
		n++
		qty := in.Quantity
		if qty < 1 {
			qty = 1
		}
		// Reference number disambiguates similar items (same name, different
		// condition) for free-text repliers and the Freegle Helper.
		line := fmt.Sprintf("%d) %d× %s", n, qty, name)
		if in.Condition != "" && in.Condition != "Unknown" {
			line += " (" + in.Condition + ")"
		}
		lines = append(lines, line)
	}
	if len(lines) == 0 {
		return ""
	}
	out := "Items available in this offer:\n" + strings.Join(lines, "\n")

	var windows []string
	for _, s := range slots {
		if s = strings.TrimSpace(s); s != "" {
			windows = append(windows, "- "+s)
		}
	}
	if len(windows) > 0 {
		out += "\n\nCollection times (let us know which suits you):\n" + strings.Join(windows, "\n")
	}

	return out
}

// fetchRemoteImage downloads an image from an http(s) URL, returning its bytes
// and MIME type. Bounded size/time; verifies the content is an image.
// isDisallowedIP reports whether an IP is one a user-supplied fetch must never reach: loopback,
// private (RFC1918), link-local (incl. the 169.254.169.254 cloud-metadata endpoint), unspecified
// or multicast.
// allowLoopbackFetch relaxes the SSRF dialer to permit loopback/private targets. It exists solely so
// unit tests can fetch from a local httptest server (which listens on 127.0.0.1); it stays false in
// production, where the dialer must block every internal address.
var allowLoopbackFetch = false

func isDisallowedIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() || ip.IsUnspecified() || ip.IsMulticast()
}

// ssrfSafeDialContext resolves the target host and refuses to connect to any non-public address,
// checked on the ACTUAL resolved IP. http.Transport calls this for every connection including each
// redirect hop, so it also defeats DNS rebinding and redirects to internal hosts.
func ssrfSafeDialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, err
	}
	d := &net.Dialer{Timeout: 10 * time.Second}
	var lastErr error = fmt.Errorf("no usable address for %s", host)
	for _, ipa := range ips {
		if !allowLoopbackFetch && isDisallowedIP(ipa.IP) {
			return nil, fmt.Errorf("refusing to connect to non-public address %s", ipa.IP)
		}
		conn, derr := d.DialContext(ctx, network, net.JoinHostPort(ipa.IP.String(), port))
		if derr == nil {
			return conn, nil
		}
		lastErr = derr
	}
	return nil, lastErr
}

func fetchRemoteImage(url string) ([]byte, string, error) {
	if !strings.HasPrefix(url, "http://") && !strings.HasPrefix(url, "https://") {
		return nil, "", fmt.Errorf("not an http(s) url")
	}
	// SECURITY: this fetches an attacker-supplied bulk-offer photo URL server-side. Use an SSRF-safe
	// dialer that blocks internal/private targets, and cap redirects.
	client := &http.Client{
		Timeout:   20 * time.Second,
		Transport: &http.Transport{DialContext: ssrfSafeDialContext},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 {
				return fmt.Errorf("too many redirects")
			}
			return nil
		},
	}
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("User-Agent", "Freegle bulk-offer photo fetcher")
	resp, err := client.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("status %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 25<<20)) // 25 MB cap
	if err != nil {
		return nil, "", err
	}
	mime := resp.Header.Get("Content-Type")
	if mime == "" || !strings.HasPrefix(mime, "image/") {
		mime = http.DetectContentType(data)
	}
	if !strings.HasPrefix(mime, "image/") {
		return nil, "", fmt.Errorf("not an image: %s", mime)
	}
	return data, mime, nil
}

// BulkPhotoFetcher is injectable for tests.
var BulkPhotoFetcher = fetchRemoteImage

// ingestBulkItemPhotos downloads any per-item photo URLs that don't yet have an
// uploaded attachment, stores them in image storage (TUS) and links them to the
// item. This is how a spreadsheet's "photo" links become real Freegle photos.
// Run in a goroutine — downloads are slow; the photourl stays as an immediate
// fallback until the attachment lands. Errors are logged only.
func ingestBulkItemPhotos(db *gorm.DB, msgid uint64) {
	type prow struct {
		ID       uint64
		Photourl string
	}
	var rows []prow
	db.Table("messages_bulk_items bi").
		Select("bi.id, bi.photourl").
		Where("bi.msgid = ? AND bi.photourl IS NOT NULL AND bi.photourl != '' AND NOT EXISTS (SELECT 1 FROM messages_bulk_item_attachments x WHERE x.bulkitemid = bi.id)", msgid).
		Scan(&rows)

	for _, r := range rows {
		data, mime, err := BulkPhotoFetcher(r.Photourl)
		if err != nil {
			log.Printf("bulk photo ingest: download %s failed: %v", r.Photourl, err)
			continue
		}
		uid, err := aiimage.ImageUploader(data, mime)
		if err != nil {
			log.Printf("bulk photo ingest: upload failed for %s: %v", r.Photourl, err)
			continue
		}
		row := map[string]interface{}{"msgid": msgid, "externaluid": uid}
		if err := db.Table("messages_attachments").Create(row).Error; err != nil {
			log.Printf("bulk photo ingest: attachment insert failed for %s: %v", r.Photourl, err)
			continue
		}
		if attID, ok := row["@id"].(int64); ok {
			linkBulkItemAttachment(db, r.ID, uint64(attID))
		}
	}
}

// IngestBulkItemPhotosSync is the synchronous variant, exposed for tests.
var IngestBulkItemPhotosSync = ingestBulkItemPhotos

// LoadBulkSlots returns the offerer's collection date/time windows for a message,
// in display order. Returns nil when none are set.
func LoadBulkSlots(db *gorm.DB, msgid uint64) []string {
	var slots []string
	db.Table("messages_bulk_slots").Select("slot").Where("msgid = ?", msgid).
		Order("position ASC, id ASC").Scan(&slots)
	if len(slots) == 0 {
		return nil
	}
	return slots
}

// upsertBulkSlots replaces the collection windows for a message from the supplied
// list (blank entries ignored). An empty/nil slice clears them.
func upsertBulkSlots(db *gorm.DB, msgid uint64, slots []string) {
	db.Table("messages_bulk_slots").Where("msgid = ?", msgid).Delete(nil)
	pos := 0
	for _, s := range slots {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		db.Table("messages_bulk_slots").Create(map[string]interface{}{
			"msgid":    msgid,
			"position": pos,
			"slot":     s,
		})
		pos++
	}
}
