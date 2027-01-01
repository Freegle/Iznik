package chat

import (
	"encoding/json"
	"fmt"
	stdlog "log"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/freegle/iznik-server-go/addedorigin"
	"github.com/freegle/iznik-server-go/auth"
	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/firstreply"
	"github.com/freegle/iznik-server-go/lockdown"
	"github.com/freegle/iznik-server-go/log"
	"github.com/freegle/iznik-server-go/message"
	"github.com/freegle/iznik-server-go/microvolunteering"
	"github.com/freegle/iznik-server-go/misc"
	"github.com/freegle/iznik-server-go/modmessaging"
	"github.com/freegle/iznik-server-go/queue"
	"github.com/freegle/iznik-server-go/rippling"
	"github.com/freegle/iznik-server-go/user"
	"github.com/freegle/iznik-server-go/utils"
	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/plugin/dbresolver"
)

// =============================================================================
// Types
// =============================================================================

type ChatMessage struct {
	ID                   uint64          `json:"id" gorm:"primary_key"`
	Chatid               uint64          `json:"chatid"`
	Userid               uint64          `json:"userid"`
	Type                 string          `json:"type"`
	Refmsgid             *uint64         `json:"refmsgid"`
	Refchatid            *uint64         `json:"refchatid"`
	Imageid              *uint64         `json:"imageid"`
	Image                *ChatAttachment `json:"image" gorm:"-"`
	Date                 time.Time       `json:"date"`
	Message              string          `json:"message"`
	Seenbyall            bool            `json:"seenbyall"`
	Mailedtoall          bool            `json:"mailedtoall"`
	Replyexpected        bool            `json:"replyexpected"`
	Replyreceived        bool            `json:"replyreceived"`
	Reportreason         *string         `json:"reportreason"`
	Reviewrequired       bool            `json:"reviewrequired"`
	Reviewrejected       bool            `json:"reviewrejected"`
	Processingrequired   bool            `json:"processingrequired"`
	Processingsuccessful bool            `json:"processingsuccessful"`
	// Processingfailreason says WHY a message was dropped during processing
	// (processingsuccessful = 0). A dropped message is never notified to the recipient and
	// is filtered out of their chat fetch, so without this a support volunteer sees a
	// message the recipient swears never arrived and has no way to explain it - which is
	// how a run of suppressed replies got put down to a rippling delay. Values come from
	// ChatMessage::PROCESSFAIL_* in the batch app.
	//
	// Read-only here (`gorm:"->"`): only the batch processor ever sets it, and without
	// this GORM adds it to every chat_messages INSERT, which fails outright on a database
	// that has the code but not yet the migration.
	Processingfailreason *string `json:"processingfailreason,omitempty" gorm:"->"`
	// HeldByRippling is true when this message is CURRENTLY held by the rippling reply-hold
	// engine (a rippling_held_replies row with status='held'). Populated for moderators (any
	// message) and for a normal caller on their OWN held reply, so the sender can show a
	// "waiting to send" indicator. It is NOT set on the poster's view (the delivery gate
	// removes held replies from their fetch entirely).
	//
	// Only 'held' counts. 'taken-gone' and 'dropped' are terminal - the reply was never
	// delivered and never will be - so treating them as "held" told a moderator (and the
	// sender) that delivery was still coming when it was not. Use RipplingHold to tell the
	// terminal states apart.
	HeldByRippling bool `json:"heldbyrippling,omitempty" gorm:"-"`
	// RipplingHold is the rippling reply-hold row in whatever state it reached, including one
	// already released or abandoned. Moderators only. HeldByRippling covers a live hold only,
	// so once a hold released it went false and the delay left no trace anywhere in ModTools -
	// which is how a 47-hour rippling hold came to be reported as a mail-system fault
	// (Discourse 10025). Absent when the message was never held.
	RipplingHold *RipplingHold `json:"ripplinghold,omitempty" gorm:"-"`
	// Prompt is the answerable part of a type='Prompt' message - the tappable
	// options, and the answer once one is chosen. Nil on every other message
	// type, which is nearly all of them, so it costs an omitted field rather
	// than a null on the wire.
	Prompt    *ChatPrompt `json:"prompt,omitempty" gorm:"-"`
	Addressid *uint64     `json:"addressid" gorm:"-"`
	Modnote   bool        `json:"modnote" gorm:"-"`
	// Replysource is the client-reported surface an Interested reply came from (browse,
	// search, message_page, notification, ...). Advisory reply-provenance evidence for the
	// rippling attribution capture - sanitised there, stored in rippling_reply_attribution,
	// never a chat_messages column.
	Replysource *string `json:"replysource" gorm:"-"`
	Archived    int     `json:"-" gorm:"-"`
	Deleted     bool    `json:"-"`
}

// RipplingHold describes what the rippling reply-hold engine did to a chat message, so a
// moderator investigating "they say they never got my reply" can see whether it was delayed,
// how long for, and whether it ever arrived at all.
type RipplingHold struct {
	// Status is rippling_held_replies.status verbatim: held | released | dropped | taken-gone.
	Status string `json:"status"`
	// Heldat is when the hold was placed, i.e. when the reply was written.
	Heldat time.Time `json:"heldat"`
	// Releasedat is when the hold ended, whatever the ending. Nil while still held.
	Releasedat *time.Time `json:"releasedat,omitempty"`
	// Heldminutes is how long the reply was undelivered: Heldat to Releasedat, or Heldat to now
	// for a live hold. Computed server-side so a still-open hold does not depend on the
	// client's clock, and so the client need not know that a NULL releasedat means "until now".
	Heldminutes int64 `json:"heldminutes"`
	// Delivered is true only for 'released'. 'taken-gone' (the item went while the reply was
	// held) and 'dropped' never reached the recipient and never will, so the UI must not offer
	// to wait for them.
	Delivered bool `json:"delivered"`
}

// We need a separate struct for the query so that we can return image info in a single query.  If we put the
// fields into the ChatMessage struct, GORM will try to set them when we create a new message.
func (ChatMessageQuery) TableName() string {
	return "chat_messages"
}

type ChatMessageQuery struct {
	ChatMessage
	Imageuid  string          `json:"-"`
	Imagemods json.RawMessage `json:"-"`
}

type ChatAttachment struct {
	ID           uint64          `json:"id" gorm:"-"`
	Path         string          `json:"path"`
	Paththumb    string          `json:"paththumb"`
	Externaluid  string          `json:"externaluid"`
	Ouruid       string          `json:"ouruid"`
	Externalmods json.RawMessage `json:"externalmods"`
}

type ChatMessageLovejunk struct {
	Refmsgid       *uint64 `json:"refmsgid"`
	Partnerkey     string  `json:"partnerkey"`
	Message        string  `json:"message"`
	Ljuserid       *uint64 `json:"ljuserid" gorm:"-"`
	Firstname      *string `json:"firstname" gorm:"-"`
	Lastname       *string `json:"lastname" gorm:"-"`
	Profileurl     *string `json:"profileurl" gorm:"-"`
	Imageid        *uint64 `json:"imageid" gorm:"-"`
	Initialreply   bool    `json:"initialreply" gorm:"-"`
	Offerid        *uint64 `json:"offerid" gorm:"-"`
	PostcodePrefix *string `json:"postcodeprefix" gorm:"-"`
}

type ChatMessageLovejunkResponse struct {
	Id     uint64 `json:"id"`
	Chatid uint64 `json:"chatid"`
	Userid uint64 `json:"userid"`
}

func (ChatRosterEntry) TableName() string {
	return "chat_roster"
}

type ChatRosterEntry struct {
	Id             uint64     `json:"id"`
	Chatid         uint64     `json:"chatid"`
	Userid         uint64     `json:"userid"`
	Date           *time.Time `json:"date"`
	Status         string     `json:"status"`
	Lastmsgseen    *uint64    `json:"lastmsgseen"`
	Lastemailed    *time.Time `json:"lastemailed"`
	Lastmsgemailed *uint64    `json:"lastmsgemailed"`
	Lastip         *string    `json:"lastip"`
}

type PatchChatMessageRequest struct {
	ID            uint64 `json:"id"`
	Roomid        uint64 `json:"roomid"`
	Replyexpected *bool  `json:"replyexpected"`
}

type ModerationRequest struct {
	ID     uint64 `json:"id"`
	Action string `json:"action"`
}

// ReviewChatMessage represents a chat message in the review queue with associated room info.
type ReviewChatMessage struct {
	ID           uint64     `json:"id"`
	Chatid       uint64     `json:"chatid"`
	Userid       uint64     `json:"userid"`
	Type         string     `json:"type"`
	Message      string     `json:"message"`
	Date         *time.Time `json:"date"`
	Refmsgid     *uint64    `json:"refmsgid"`
	Reportreason *string    `json:"reportreason"`
	Chatroom     fiber.Map  `json:"chatroom"`
}

// =============================================================================
// GET handlers
// =============================================================================

// FetchChatMessages retrieves chat messages for a given chat and user.
// This is the core logic shared between the regular chat API and AMP email API.
// Parameters:
// - chatID: the chat room ID
// - userID: the requesting user's ID (for filtering own messages vs reviewed messages)
// - limit: maximum number of messages to return (0 = no limit)
// - excludeID: message ID to exclude (0 = don't exclude any)
// - descending: if true, return newest first; if false, return oldest first
// - modAccess: if true, include messages held for review
func FetchChatMessages(chatID, userID uint64, limit int, excludeID uint64, descending bool, modAccess bool) []ChatMessageQuery {
	db := database.DBConn

	// Build the query - don't return messages:
	// - held for review unless we sent them or we have mod access
	// - for deleted users unless that's us (or we have mod access — mods must
	//   see all messages including from accounts deleted after the fact, e.g.
	//   a phisher who deletes their account immediately after sending spam)
	var reviewFilter string
	if modAccess {
		// Mods can see all messages including those held for review.
		reviewFilter = "(reviewrejected = 0 OR userid = ?)"
	} else {
		// Also gate rippling held replies: an email/TN reply from outside the post's reach is
		// held (rippling_held_replies, status <> 'released') so it doesn't reach the poster early.
		// The PHP notification paths honour this gate; the in-app chat fetch must too, or the
		// poster reads the held reply here once chats:process-incoming flips processingsuccessful.
		// The sender still sees their own message (userid = ? branch); only the poster is gated.
		//
		// A prompt asked of one member (chat_prompts.userid) is written unsuccessful so that
		// nothing delivers it to the other; the member it was asked of sees it here.
		reviewFilter = "(userid = ? OR EXISTS (SELECT 1 FROM chat_prompts cpr WHERE cpr.chatmsgid = chat_messages.id AND cpr.userid = ?) " +
			"OR (reviewrequired = 0 AND reviewrejected = 0 AND processingsuccessful = 1 " +
			"AND NOT EXISTS (SELECT 1 FROM rippling_held_replies rhr WHERE rhr.chatmsgid = chat_messages.id AND rhr.status <> 'released')))"
	}

	// Mods reviewing a chat must see messages from soft-deleted users (V1 parity:
	// the PHP GetMessages query had no users.deleted filter). Regular users only
	// see their own messages when the sender has been deleted.
	//
	// Four independent
	// toggles - modAccess (which also drives the deleted-sender filter),
	// excludeID>0, descending, and limit>0 - give 2x2x2x2 = 16 possible rendered
	// forms, all proven by the retired ormharness (shapes.json /
	// TestTier3Shapes_f557717fbfce, removed in d22ba1d6c). The WHERE is built
	// as a single string and passed to ONE Where() call rather than chained:
	// GORM's clause.Where wraps any fragment containing "AND"/"OR" in an extra
	// paren pair once there is more than one Where expression to combine
	// (clause/where.go buildExprs), which would diverge from the golden.
	whereSQL := "chatid = ? AND " + reviewFilter
	whereArgs := []interface{}{chatID, userID}

	if !modAccess {
		whereArgs = append(whereArgs, userID)
		whereSQL += " AND (users.deleted IS NULL OR users.id = ?)"
		whereArgs = append(whereArgs, userID)
	}

	if excludeID > 0 {
		whereSQL += " AND chat_messages.id != ?"
		whereArgs = append(whereArgs, excludeID)
	}

	tx := db.Table("chat_messages").
		Select("chat_messages.*, chat_images.archived, chat_images.externaluid AS imageuid, chat_images.externalmods AS imagemods").
		Joins("LEFT JOIN chat_images ON chat_images.chatmsgid = chat_messages.id").
		Joins("INNER JOIN users ON users.id = chat_messages.userid").
		Where(whereSQL, whereArgs...)

	if descending {
		tx = tx.Order("date DESC")
	} else {
		tx = tx.Order("date ASC")
	}

	if limit > 0 {
		tx = tx.Limit(limit)
	}

	messages := []ChatMessageQuery{}
	tx.Scan(&messages)

	// Flag messages held by the rippling reply-hold engine (a non-released rippling_held_replies
	// row means the message is delivery-blocked — not a manual mod hold, which is chat_messages_held).
	// Mods see it on any message (review context). A normal caller sees it only on their OWN held
	// reply: the poster never receives a held reply (the delivery gate above strips it from the
	// query), so the sender's own copy is the only held message a non-mod fetch can contain. The
	// sender uses this to show a "waiting to send — we'll deliver it when the item reaches your
	// area" indicator on their out-of-reach reply. Batch lookup to avoid N+1.
	if len(messages) > 0 {
		msgIDs := make([]uint64, 0, len(messages))
		idxByID := make(map[uint64]int, len(messages))
		for ix, m := range messages {
			msgIDs = append(msgIDs, m.ID)
			idxByID[m.ID] = ix
		}
		type ripplingHeld struct {
			Chatmsgid   uint64     `gorm:"column:chatmsgid"`
			Status      string     `gorm:"column:status"`
			CreatedAt   time.Time  `gorm:"column:created_at"`
			Releasedat  *time.Time `gorm:"column:releasedat"`
			Heldminutes int64      `gorm:"column:heldminutes"`
		}
		// Every status, not just the live ones: a released or abandoned hold is exactly what a
		// moderator needs to see when a member reports a reply that arrived days late or never.
		// Heldminutes is computed in SQL against the DB clock (COALESCE(releasedat, NOW()) so a
		// live hold measures up to now), keeping it consistent with created_at/releasedat rather
		// than mixing in the API host's clock.
		//
		// msgIDs is bound directly
		// as a []uint64 slice rather than formatted as decimal text and
		// joined into the SQL string.
		var held []ripplingHeld
		db.Table("rippling_held_replies").
			Select("chatmsgid, status, created_at, releasedat, "+
				"TIMESTAMPDIFF(MINUTE, created_at, COALESCE(releasedat, NOW())) AS heldminutes").
			Where("chatmsgid IN ?", msgIDs).
			Scan(&held)
		for _, h := range held {
			ix, ok := idxByID[h.Chatmsgid]
			if !ok {
				continue
			}
			// Only a live hold is "held" - see HeldByRippling.
			if h.Status == "held" && (modAccess || messages[ix].Userid == userID) {
				messages[ix].HeldByRippling = true
			}
			// The detail is a moderation tool. Members are deliberately not told their own
			// reply is being held (see the notice in ChatMessage.vue), so it stays mod-only.
			if modAccess {
				mins := h.Heldminutes
				if mins < 0 {
					mins = 0
				}
				messages[ix].RipplingHold = &RipplingHold{
					Status:      h.Status,
					Heldat:      h.CreatedAt,
					Releasedat:  h.Releasedat,
					Heldminutes: mins,
					Delivered:   h.Status == "released",
				}
			}
		}
	}

	// Fill in the tappable part of any Freegle prompt in this fetch. No-op (and no
	// query) unless the fetch actually contains one, which is nearly never.
	attachPrompts(db, messages)

	// Process images and deleted messages
	for ix, a := range messages {
		if a.Imageid != nil {
			path, paththumb := misc.BuildChatImageUrl(*a.Imageid, a.Imageuid, string(a.Imagemods), a.Archived)
			messages[ix].Image = &ChatAttachment{
				ID:           *a.Imageid,
				Ouruid:       a.Imageuid,
				Externalmods: a.Imagemods,
				Path:         path,
				Paththumb:    paththumb,
			}
		}

		if a.Deleted {
			messages[ix].Message = "(Message deleted)"
		}

		// strip review/processing fields from non-mod responses.
		if !modAccess {
			messages[ix].Reviewrequired = false
			messages[ix].Reviewrejected = false
			messages[ix].Processingrequired = false
			messages[ix].Processingsuccessful = false
		}
	}

	return messages
}

func GetChatMessages(c *fiber.Ctx) error {
	myid := user.WhoAmI(c)

	id, err := strconv.ParseUint(c.Params("id"), 10, 64)

	if err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "Invalid chat id")
	}

	if myid == 0 {
		return fiber.NewError(fiber.StatusUnauthorized, "Not logged in")
	}

	// Check if user can see this chat and determine mod access.
	// $modaccess is true when user is NOT user1/user2 but has mod/admin access.
	db := database.DBConn
	// Existence is the row, not its participants: a Mod2Mod room has user1 and user2 NULL.
	type roomInfo struct {
		ID       uint64
		User1    uint64
		User2    uint64
		Groupid  uint64
		Chattype string
	}
	var room roomInfo
	db.Table("chat_rooms").Select("id, user1, user2, COALESCE(groupid, 0) AS groupid, chattype").Where("id = ?", id).Scan(&room)

	if room.ID == 0 {
		return fiber.NewError(fiber.StatusNotFound, "Invalid chat id")
	}

	isParticipant := myid == room.User1 || myid == room.User2
	modAccess := false

	if !isParticipant {
		if !canSeeChatRoom(myid, room.User1, room.User2, room.Groupid) || !mod2ModAllowed(myid, room.Chattype, room.Groupid) {
			return fiber.NewError(fiber.StatusNotFound, "Invalid chat id")
		}
		modAccess = true
	}

	messages := FetchChatMessages(id, myid, 0, 0, false, modAccess)
	return c.JSON(messages)
}

// GetReviewChatMessages handles GET /chatmessages for moderator review queue.
// When called without a roomid, returns messages pending review for the moderator's groups.
//
// @Summary Get chat messages for review
// @Tags chat
// @Produce json
// @Param roomid query integer false "Chat room ID (for room-specific messages)"
// @Param limit query integer false "Max messages to return"
// @Param context query integer false "Cursor for pagination (last message ID)"
// @Param groupid query integer false "Filter to specific group"
// @Success 200 {object} map[string]interface{}
// @Router /api/chatmessages [get]
func GetReviewChatMessages(c *fiber.Ctx) error {
	myid := user.WhoAmI(c)
	if myid == 0 {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"ret": 1, "status": "Not logged in"})
	}

	roomid, _ := strconv.ParseUint(c.Query("roomid", "0"), 10, 64)

	// If roomid is provided, return messages for that specific room.
	if roomid > 0 {
		return getChatMessagesForRoom(c, myid, roomid)
	}

	// Otherwise, return the review queue for this moderator.
	return getReviewQueue(c, myid)
}

// =============================================================================
// POST / CREATE handlers
// =============================================================================

// replyReachEvidence carries what the rippling reply gate already computed about the replier's
// location vs the post's reach polygon, so the attribution capture doesn't repeat the spatial
// query. checked distinguishes "gate ran and found no reach row" from "gate couldn't run"
// (no location, or rippling_reach doesn't exist yet).
type replyReachEvidence struct {
	haveLocation bool
	lat, lng     float64
	checked      bool
	reachRows    int
	inReach      int
}

// recordReplyAttribution snapshots, at reply time, the evidence for how the replier came to see
// the post, plus the derived attribution channel (see rippling.DeriveAttribution for the ladder
// and the rippling_reply_attribution migration for column semantics). Snapshotting matters
// because the evidence decays: the Nuxt reply flow joins the replier to the group in order to
// reply (useReplyStateMachine.handleJoinGroup) so a retrospective membership check would
// mis-count every rippling reply as home-group; members leave; locations drift; reach polygons
// grow. INSERT IGNORE = first reply only; frozen so none of that can rewrite history.
// Best-effort throughout: attribution must never break replying, so errors are swallowed, and
// until the graded columns are migrated (production lags dev) it falls back to the legacy
// was_home_member-only insert.
func recordReplyAttribution(db *gorm.DB, myid uint64, refmsgid uint64, reach replyReachEvidence, clientSource *string) {
	// Established member of an ORIGIN (non-rippled-in) group of the post, whose membership
	// predates this reply by more than the join grace (300s)? A join made to reply
	// (added ~ now) is excluded, and so is a membership rippling itself created - see
	// wasRippleJoin below - or one TrashNothing placed them on (implicit = 1). rippled goes
	// when Phase 5 moves this to implicit.
	// BuildClauses
	// override: see amp.go's ValidateToken for the mechanism and
	// the retired ormharness's bareexists_test.go (removed in d22ba1d6c) for
	// the proof.
	var wasHome int
	tx848af7d73bfe := db.Table("messages_groups").Select(
		"EXISTS(SELECT 1 FROM messages_groups mg "+
			"INNER JOIN memberships mem ON mem.groupid = mg.groupid AND mem.userid = ? "+
			"AND mem.collection = ? AND mem.added < NOW() - INTERVAL 300 SECOND AND mem.rippled = 0 AND mem.implicit = 0 "+
			"WHERE mg.msgid = ? AND mg.rippled_in = 0 AND mg.deleted = 0)",
		myid, utils.COLLECTION_APPROVED, refmsgid)
	tx848af7d73bfe.Statement.BuildClauses = []string{"SELECT"}
	tx848af7d73bfe.Scan(&wasHome)

	// Did we send this user the ripple "new post near you" mail for this post? Keyed lookup on
	// the notified ledger - the strongest direct ripple-delivery evidence.
	// Same
	// BuildClauses mechanism as above.
	var wasNotified int
	tx582f5b4bb7ce := db.Table("rippling_reach_notified").Select(
		"EXISTS(SELECT 1 FROM rippling_reach_notified WHERE msgid = ? AND userid = ?)",
		refmsgid, myid)
	tx582f5b4bb7ce.Statement.BuildClauses = []string{"SELECT"}
	tx582f5b4bb7ce.Scan(&wasNotified)

	// Established member of a group the post rippled INTO: added before the rippled copy
	// arrived, so they were already there when it rippled in and saw it in their own group's
	// feed/digest because of the ripple. The cut is the copy's arrival, NOT the 300s grace:
	// the join-to-reply flow can join the rippled copy's group, and a pre-arrival membership
	// is the only sound "they were already there" test.
	// Same
	// BuildClauses mechanism as above.
	var wasRippleGroup int
	txfc0c6fd4f6df := db.Table("messages_groups").Select(
		"EXISTS(SELECT 1 FROM messages_groups mg "+
			"INNER JOIN memberships mem ON mem.groupid = mg.groupid AND mem.userid = ? "+
			"AND mem.collection = ? AND mem.added < mg.arrival "+
			"WHERE mg.msgid = ? AND mg.rippled_in = 1 AND mg.deleted = 0)",
		myid, utils.COLLECTION_APPROVED, refmsgid)
	txfc0c6fd4f6df.Statement.BuildClauses = []string{"SELECT"}
	txfc0c6fd4f6df.Scan(&wasRippleGroup)

	// Member of an ORIGIN group of the post, but only via a membership RIPPLING created (their
	// own post rippled into that group, so we auto-joined them - ExpandService in iznik-batch).
	// They saw this post in that group's feed/digest, and they are only in that group because of
	// an earlier ripple, so the reply belongs to rippling and not to home. Same 300s join grace
	// as wasHome. Both bits can be set at once on a cross-post (one origin group joined
	// ordinarily, another via a ripple); the ladder gives home precedence, because the ordinary
	// membership alone would have shown them the post.
	// Converted to the same BuildClauses form
	// as its wasHome sibling above; the statement arrived from master as
	// db.Raw, and the Go inventory holds raw at 0.
	var wasRippleJoin int
	tx9894f2a0d95d := db.Table("messages_groups").Select(
		"EXISTS(SELECT 1 FROM messages_groups mg "+
			"INNER JOIN memberships mem ON mem.groupid = mg.groupid AND mem.userid = ? "+
			"AND mem.collection = ? AND mem.added < NOW() - INTERVAL 300 SECOND AND mem.rippled = 1 "+
			"WHERE mg.msgid = ? AND mg.rippled_in = 0 AND mg.deleted = 0)",
		myid, utils.COLLECTION_APPROVED, refmsgid)
	tx9894f2a0d95d.Statement.BuildClauses = []string{"SELECT"}
	tx9894f2a0d95d.Scan(&wasRippleJoin)

	// Had the post rippled AT ALL by reply time (a rippled-in copy, or a reach row)? This is
	// the ladder's hard guard: when 0, the reply can never be ripple-attributed. Reuse the
	// gate's reach lookup when it ran; only query rippling_reach (which may not exist yet -
	// best-effort) when it didn't.
	// Same
	// BuildClauses mechanism as above.
	var postHadRippled int
	tx461f55d25b16 := db.Table("messages_groups").Select(
		"EXISTS(SELECT 1 FROM messages_groups WHERE msgid = ? AND rippled_in = 1 AND deleted = 0)",
		refmsgid)
	tx461f55d25b16.Statement.BuildClauses = []string{"SELECT"}
	tx461f55d25b16.Scan(&postHadRippled)
	if postHadRippled == 0 && reach.reachRows > 0 {
		postHadRippled = 1
	}
	if postHadRippled == 0 && !reach.checked {
		// Same
		// BuildClauses mechanism as above.
		var hasReach int
		txa4250aa0ada3 := db.Table("rippling_reach").Select(
			"EXISTS(SELECT 1 FROM rippling_reach WHERE msgid = ?)", refmsgid)
		txa4250aa0ada3.Statement.BuildClauses = []string{"SELECT"}
		if err := txa4250aa0ada3.Scan(&hasReach).Error; err == nil && hasReach == 1 {
			postHadRippled = 1
		}
	}

	// Location evidence - nil (NULL in the row) when the replier has no usable location, which
	// is distinct from a definite "outside".
	var inOrigin, inReach *int
	if reach.haveLocation {
		v := 0
		// Inside any origin group's catchment? polyindex is the group's DPA-or-CGA; groups
		// with only a POINT placeholder can't contain anything and are excluded.
		// ORM migration site 4fc47623d055 (Tier 2 keep-raw review; wrongly
		// marked GENUINELY-RAW under "Spatial" - same BuildClauses mechanism
		// as amp.go's bare-EXISTS conversions applies unchanged).
		tx4fc47623d055 := db.Table("messages_groups").Select(
			"EXISTS(SELECT 1 FROM messages_groups mg "+
				"INNER JOIN `groups` g ON g.id = mg.groupid "+
				"WHERE mg.msgid = ? AND mg.rippled_in = 0 AND mg.deleted = 0 "+
				"AND g.polyindex IS NOT NULL AND ST_GeometryType(g.polyindex) <> 'POINT' "+
				"AND ST_Contains(g.polyindex, ST_SRID(POINT(?, ?), ?)))",
			refmsgid, reach.lng, reach.lat, utils.SRID)
		tx4fc47623d055.Statement.BuildClauses = []string{"SELECT"}
		tx4fc47623d055.Scan(&v)
		inOrigin = &v
		if reach.checked {
			r := 0
			if reach.reachRows > 0 && reach.inReach == 1 {
				r = 1
			}
			inReach = &r
		}
	}

	attribution := rippling.DeriveAttribution(wasHome, wasNotified, wasRippleGroup, wasRippleJoin,
		postHadRippled, inOrigin, inReach)

	db.Table("rippling_reply_attribution").Clauses(clause.Insert{Modifier: "IGNORE"}).Create(map[string]interface{}{
		"msgid":                   refmsgid,
		"userid":                  myid,
		"replied_at":              gorm.Expr("NOW()"),
		"was_home_member":         wasHome,
		"was_notified":            wasNotified,
		"was_ripple_group_member": wasRippleGroup,
		"was_ripple_join":         wasRippleJoin,
		"in_origin_catchment":     inOrigin,
		"in_reach":                inReach,
		"post_had_rippled":        postHadRippled,
		"attribution":             attribution,
		"client_source":           rippling.SanitizeClientSource(clientSource),
	})
}

// errChatImageTaken means the image was linked to another chat message first.
var errChatImageTaken = fiber.NewError(fiber.StatusConflict, "Image already used")

// checkChatImageUnused rejects an imageid that does not exist (400) or is already attached to
// a chat message (409). One image belongs to one message: when that message is deleted its
// chat_images row goes with it, and every other message pointing at the image is left empty.
func checkChatImageUnused(db *gorm.DB, imageid uint64) error {
	var img struct {
		ID        uint64
		Chatmsgid *uint64
	}
	db.Table("chat_images").Select("id, chatmsgid").Where("id = ?", imageid).Limit(1).Scan(&img)

	if img.ID == 0 {
		return fiber.NewError(fiber.StatusBadRequest, "Invalid imageid")
	}

	var used int64
	db.Table("chat_messages").Where("imageid = ?", imageid).Limit(1).Count(&used)

	if img.Chatmsgid != nil || used > 0 {
		return errChatImageTaken
	}

	return nil
}

// linkChatImage attaches the image to the message. The WHERE chatmsgid IS NULL makes the claim
// atomic, so of two concurrent sends of the same image only one affects a row.
func linkChatImage(db *gorm.DB, imageid uint64, msgid uint64) error {
	res := db.Table("chat_images").Where("id = ? AND chatmsgid IS NULL", imageid).Update("chatmsgid", msgid)

	if res.Error != nil {
		return res.Error
	}

	if res.RowsAffected == 0 {
		return errChatImageTaken
	}

	return nil
}

func CreateChatMessage(c *fiber.Ctx) error {
	myid := user.WhoAmI(c)
	db := database.DBConn
	id, err := strconv.ParseUint(c.Params("id"), 10, 64)

	if err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "Invalid chat id")
	}

	if myid == 0 {
		return fiber.NewError(fiber.StatusUnauthorized, "Not logged in")
	}

	var payload ChatMessage
	err = c.BodyParser(&payload)

	if err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "Invalid parameters")
	}

	chattype := utils.CHAT_MESSAGE_DEFAULT

	// modnote flag creates a ModMail message (visible as group volunteer message). It needs
	// text; who may send one is checked below, once the chat is known.
	if payload.Modnote {
		if payload.Message == "" {
			return fiber.NewError(fiber.StatusBadRequest, "Message must be non-empty")
		}
		chattype = utils.CHAT_MESSAGE_MODMAIL
	} else if payload.Refmsgid != nil {
		chattype = utils.CHAT_MESSAGE_INTERESTED
	} else if payload.Refchatid != nil {
		chattype = utils.CHAT_MESSAGE_REPORTEDUSER
	} else if payload.Imageid != nil {
		chattype = utils.CHAT_MESSAGE_IMAGE
	} else if payload.Addressid != nil {
		chattype = utils.CHAT_MESSAGE_ADDRESS
		s := fmt.Sprint(*payload.Addressid)
		payload.Message = s
	} else if payload.Message == "" {
		return fiber.NewError(fiber.StatusBadRequest, "Message must be non-empty")
	}

	chatid := []ChatRoomListEntry{}

	// Allow user1, user2, or (for User2Mod chats) a moderator of the chat's group.
	// Top-level
	// UNION, nothing wrapping it - same BuildClauses={"SELECT"} mechanism as
	// amp.go's bare-EXISTS conversions (see the comment there and the retired
	// ormharness's bareexists_test.go (removed in d22ba1d6c)); the whole
	// "SELECT ... UNION SELECT ..."
	// text goes to .Select() as one fragment.
	tx33ad97a3417c := db.Table("chat_rooms").Select(
		"id FROM chat_rooms WHERE id = ? AND user1 = ? "+
			"UNION SELECT id FROM chat_rooms WHERE id = ? AND user2 = ? "+
			"UNION SELECT cr.id FROM chat_rooms cr "+
			"INNER JOIN memberships m ON m.groupid = cr.groupid AND m.userid = ? AND m.role IN (?, ?) "+
			"WHERE cr.id = ? AND cr.chattype = ?",
		id, myid, id, myid, myid, utils.ROLE_MODERATOR, utils.ROLE_OWNER, id, utils.CHAT_TYPE_USER2MOD)
	tx33ad97a3417c.Statement.BuildClauses = []string{"SELECT"}
	tx33ad97a3417c.Scan(&chatid)

	if len(chatid) == 0 {
		// mods can also post to User2User chats if they moderate
		// either user's group (used when adding mod messages from chat review).
		type roomBasic struct {
			ID       uint64
			User1    uint64
			User2    uint64
			Groupid  uint64
			Chattype string
		}
		var room roomBasic
		db.Table("chat_rooms").Select("id, user1, user2, COALESCE(groupid, 0) AS groupid, chattype").Where("id = ?", id).Scan(&room)

		if room.ID == 0 || !canSeeChatRoom(myid, room.User1, room.User2, room.Groupid) || !mod2ModAllowed(myid, room.Chattype, room.Groupid) {
			return fiber.NewError(fiber.StatusNotFound, "Invalid chat id")
		}
	}

	// A moderator writing into a chat between two members (a note from chat review) speaks
	// for no one community, so each TrashNothing member in it must have chosen one the
	// moderator moderates. A User2Mod chat is never closed to its moderators here: a chat
	// that was opened to them can always be answered.
	var writeRoom struct {
		User1    uint64
		User2    uint64
		Groupid  uint64
		Chattype string
	}
	db.Table("chat_rooms").Select("COALESCE(user1, 0) AS user1, COALESCE(user2, 0) AS user2, COALESCE(groupid, 0) AS groupid, chattype").
		Where("id = ?", id).Scan(&writeRoom)
	// A ModMail speaks for the volunteers. A member writing in their own chat is not one, whatever
	// else they may be elsewhere; the access check above admits anyone else only as a moderator.
	if payload.Modnote && (writeRoom.User1 == myid || writeRoom.User2 == myid) {
		return fiber.NewError(fiber.StatusForbidden, "Only a volunteer can send a volunteer message")
	}
	if writeRoom.Chattype == utils.CHAT_TYPE_USER2USER && writeRoom.User1 != myid && writeRoom.User2 != myid &&
		(!modmessaging.MayContactThroughAnyGroup(db, myid, writeRoom.User1) ||
			!modmessaging.MayContactThroughAnyGroup(db, myid, writeRoom.User2)) {
		return fiber.NewError(fiber.StatusForbidden, "A TrashNothing member in this chat didn't choose a community you moderate, so you can't add a note")
	}

	// Guard a reply whose referenced post no longer exists. chat_messages.refmsgid has a FK to
	// messages.id, and prod purges deleted/rejected/expired posts quickly. If the client replies
	// to a post that has since been purged, the INSERT below would violate the FK and fail with a
	// swallowed 500 ("Error creating chat message") — surfacing as the fatal "Oh Dear" page with no
	// trace anywhere (the access log drops 500s). Detect it up front and return a clean status so
	// the client can show "this post is no longer available" instead. (CreateChatMessageLoveJunk
	// already does the equivalent check; the in-app path never had it.)
	if payload.Refmsgid != nil {
		// Same
		// BuildClauses mechanism as recordReplyAttribution's conversions above.
		var refExists int
		txa74101bfbfa2 := db.Table("messages").Select(
			"EXISTS(SELECT 1 FROM messages WHERE id = ? AND deleted IS NULL)", *payload.Refmsgid)
		txa74101bfbfa2.Statement.BuildClauses = []string{"SELECT"}
		txa74101bfbfa2.Scan(&refExists)
		if refExists == 0 {
			return fiber.NewError(fiber.StatusNotFound, "refmsg_gone")
		}

		// Only a post on a community is linked: the messages table also holds drafts and emailed
		// chat replies, and the notification mail shows the subject of what is linked. Between two
		// members it must be a post by one of them. Anything else is sent without the link, so the
		// member's message is not lost.
		var refLinkable int
		refSQL := "EXISTS(SELECT 1 FROM messages WHERE id = ? " +
			"AND EXISTS(SELECT 1 FROM messages_groups WHERE messages_groups.msgid = messages.id AND messages_groups.deleted = 0)"
		refArgs := []interface{}{*payload.Refmsgid}
		if writeRoom.Chattype == utils.CHAT_TYPE_USER2USER {
			refSQL += " AND fromuser IN (?, ?)"
			refArgs = append(refArgs, writeRoom.User1, writeRoom.User2)

			// Nor a post held for safeguarding, which only its poster may read until it is
			// approved: the chat would show it to the other member.
			refSQL += " AND (fromuser = ? OR NOT " + utils.HeldForSafeguardingSQL("messages.id") + ")"
			refArgs = append(refArgs, myid)
		}
		refSQL += ")"
		txLinkable := db.Table("messages").Select(refSQL, refArgs...)
		txLinkable.Statement.BuildClauses = []string{"SELECT"}
		txLinkable.Scan(&refLinkable)
		if refLinkable == 0 {
			payload.Refmsgid = nil
			if chattype == utils.CHAT_MESSAGE_INTERESTED {
				switch {
				case payload.Refchatid != nil:
					chattype = utils.CHAT_MESSAGE_REPORTEDUSER
				case payload.Imageid != nil:
					chattype = utils.CHAT_MESSAGE_IMAGE
				default:
					chattype = utils.CHAT_MESSAGE_DEFAULT
				}
			}
		}
	}

	// An Address message is what GET /address/{id} accepts as proof that the address was shared, so
	// it may only name an address the sender owns.
	if payload.Addressid != nil {
		var owned int64
		db.Table("users_addresses").Where("id = ? AND userid = ?", *payload.Addressid, myid).Count(&owned)

		if owned == 0 {
			return fiber.NewError(fiber.StatusForbidden, "Not your address")
		}
	}

	if payload.Imageid != nil {
		if err := checkChatImageUnused(db, *payload.Imageid); err != nil {
			return err
		}
	}

	// Rippling-out reply gate (#5): an in-app reply to a post (CHAT_MESSAGE_INTERESTED) the
	// viewer can see but whose reach has not yet reached them (replyeligible=false in the read
	// path) must be rejected on the WRITE path too — the UI gate alone is bypassable by a stale
	// or modified client, or a ?reply= deep link. Mirror the read-path reply-eligibility check:
	// a rippling_reach row exists for the post and does NOT contain the replier's location.
	//
	// This only governs a User2User reply to the POSTER — the flow reply-eligibility is about. A
	// refmsgid-bearing message to mods (User2Mod) must NEVER be reach-gated: reporting a post has
	// to work regardless of where you are. Reports carry refmsgid (to link the post) and so are
	// typed CHAT_MESSAGE_INTERESTED, so without this scope a report of a rippled post 403s when the
	// reporter is outside the post's reach polygon (Discourse #9852). Restricting to User2User does
	// not weaken reply-eligibility, since genuine Interested replies are always User2User.
	// The room type also scopes the attribution capture below (a refmsgid message in a
	// User2Mod room is a REPORT, not a reply), so fetch it once here.
	roomType := ""
	roomGroupid := uint64(0)
	reach := replyReachEvidence{}
	holdReply := false
	if chattype == utils.CHAT_MESSAGE_INTERESTED && payload.Refmsgid != nil {
		var room struct {
			Chattype string
			Groupid  uint64
		}
		db.Table("chat_rooms").Select("chattype, COALESCE(groupid, 0) AS groupid").Where("id = ?", id).Scan(&room)
		roomType = room.Chattype
		roomGroupid = room.Groupid

		// A report of an unaddressed TN post must never reach a moderator. No community
		// chose to carry that post, so no mod team has any standing to act on it, and the
		// report is instead a vote to take it down (a quorum of two removes it - see
		// microvolunteering.RecordReportVerdict). Record the vote and stop: the chat
		// message is never written, so the report cannot land in a mod inbox even from a
		// client too old to know about the /message "Report" action - which matters
		// because app bundles ship baked into the APK.
		if roomType == utils.CHAT_TYPE_USER2MOD && modmessaging.PostIsUnaddressed(db, *payload.Refmsgid) {
			microvolunteering.RecordReportVerdict(db, myid, *payload.Refmsgid, roomGroupid, payload.Message)

			ret := struct {
				Id int64 `json:"id"`
			}{}
			return c.JSON(ret)
		}

		// A reply is refused by the rule in message.ReplyRefused.
		if roomType == utils.CHAT_TYPE_USER2USER && message.ReplyRefused(db, myid, *payload.Refmsgid) {
			return fiber.NewError(fiber.StatusForbidden, "User banned from group")
		}

		if roomType == utils.CHAT_TYPE_USER2USER {
			latlng := user.GetLatLng(myid)
			if latlng.Lat != 0 || latlng.Lng != 0 {
				reach.haveLocation = true
				reach.lat = float64(latlng.Lat)
				reach.lng = float64(latlng.Lng)
				// One query answers both "does a reach row exist" and "does it contain the
				// replier" (msgid is the PK, so at most one row): the gate blocks when a reach
				// row exists that does NOT contain the point, and the attribution capture
				// below reuses the containment result instead of repeating the spatial query.
				// rippling_reach may not exist until the reach engine (PR A) ships → fail open (allow).
				// Containment consults the sandwich bounds when migrated (see
				// rippling/reachbounds.go): the ~178KB exact polygon is only touched for the
				// boundary band, and degraded bounds fall back to it so replies to completed
				// posts still resolve exactly (held-then-taken-gone flow).
				var rc struct {
					ReachRows int `gorm:"column:reach_rows"`
					InReach   int `gorm:"column:in_reach"`
				}
				// The replier's overflow rings count as being in reach, exactly as they
				// do on the feed, the badge, search and the message page: the mail
				// deliberately invites ring members, and a capped post never grows, so
				// holding a ring member's reply would sit on it until the item was taken.
				//
				// Read from rippling.AdmittedMsgids, the one answer every surface asks
				// for, and applied in Go rather than ORed into the containment
				// expression. Re-deriving it here from the same JSON is how surfaces
				// drift apart, and this is the surface where drift is worst: a member
				// the mail invited, whose reply this gate then holds indefinitely.
				ringAdmits := false
				for _, id := range rippling.AdmittedMsgids(db, reach.lng, reach.lat, utils.SRID,
					rippling.ViewerOverflowPaths(db, myid, float32(reach.lat), float32(reach.lng))) {
					if id == *payload.Refmsgid {
						ringAdmits = true
						break
					}
				}
				// Containment is the routing server's answer about the stored
				// label (rippling.ReachMembership), one batched call in place of
				// the ST_Contains against a megabyte polygon this gate used to
				// pay per reply.
				//
				// A row it could not answer for - no label stored yet, or the
				// routing server down - does NOT hold the reply. Only a
				// refusal does. On 2026-09-02 the reach engine was down for 16
				// hours and every undecided row read as "out", so members were
				// told a post three miles away had not reached them and their
				// replies were held; the notice even carried an arrival time in
				// the past, because the drive-time estimate behind that text
				// was still working. An outage now costs ordering, not replies.
				membership, gateErr := rippling.ReachMembership(db, []uint64{*payload.Refmsgid}, reach.lng, reach.lat)
				rc.ReachRows = len(membership)
				info, haveInfo := membership[*payload.Refmsgid]
				if haveInfo && info.InReach {
					rc.InReach = 1
				}
				if gateErr == nil {
					// A ring admits them: in reach, whatever the polygon said.
					if ringAdmits {
						rc.InReach = 1
					}
					reach.checked = true
					reach.reachRows = rc.ReachRows
					reach.inReach = rc.InReach
					// Out of reach: do NOT reject. HOLD the reply like an email/TN reply — create
					// the chat message below, then record a rippling_held_replies row so the poster
					// isn't notified until the post ripples to the replier. The existing
					// ripple:release-replies cron then delivers it (or 'taken-gone' if the post goes
					// first). Mirrors IncomingMailService::holdReplyIfOutsideReach for the web path.
					//
					// Undecided is not a refusal: let the reply through and
					// count it, so the size of an outage is visible after the
					// fact as well as in the Sentry alert the routing call
					// raises at the time.
					if rc.ReachRows > 0 && rc.InReach == 0 && !info.Decided && !ringAdmits {
						db.Table("rippling_event_metrics").Clauses(clause.OnConflict{
							DoUpdates: clause.Assignments(map[string]interface{}{"count": gorm.Expr("count + 1")}),
						}).Create(map[string]interface{}{
							"day":   gorm.Expr("CURDATE()"),
							"event": gorm.Expr("'reply_undecided_passthrough'"),
							"count": gorm.Expr("1"),
						})
					} else if rc.ReachRows > 0 && rc.InReach == 0 {
						// Unless this is the post's FIRST reply and the replier is
						// inside the reach the post will eventually have (see
						// firstreply.ShouldPassThrough). Holding that reply delays a
						// poster who currently has nothing, to protect an ordering the
						// replier was going to be allowed to cross anyway.
						holdReply = !firstreply.ShouldPassThrough(db, *payload.Refmsgid, reach.lng, reach.lat)
						if !holdReply {
							db.Table("firstreply_event_metrics").Clauses(clause.OnConflict{
								DoUpdates: clause.Assignments(map[string]interface{}{"count": gorm.Expr("count + 1")}),
							}).Create(map[string]interface{}{
								"day":   gorm.Expr("CURDATE()"),
								"event": gorm.Expr("'passthrough_web'"),
								"count": gorm.Expr("1"),
							})
							// Record it individually too, with where the replier was, so the batch
							// sweep can work out how long THIS reply would otherwise have waited.
							// The counter says the lever fired; only that says what firing bought.
							// Deliberately just an INSERT: working out which tick would have covered
							// them means parsing the reach schedule, and doing that here as well as
							// in the batch app would be the same geometry in two languages.
							db.Table("firstreply_passthroughs").Create(map[string]interface{}{
								"msgid":      *payload.Refmsgid,
								"userid":     myid,
								"source":     "web",
								"lat":        reach.lat,
								"lng":        reach.lng,
								"created_at": gorm.Expr("NOW()"),
							})
						}
					}
				}
			}
		}
	}

	// A reply to an offer of a child car seat waits while the replier is asked to check the seat and whether they still
	// want it, and so does a reply to an offer that looks damaged or too big to carry (replyconfirm.go). That is decided here, before the reply is written, so that the reply and what holds it
	// are written together: chats:process-incoming takes any committed unprocessed reply, whatever its age, and a reply
	// committed before its hold would be delivered by a run that landed between the two. A reply held by rippling is not
	// asked about: the question would be shown to the poster before the reply.
	var confirm *replyConfirmPlan
	if chattype == utils.CHAT_MESSAGE_INTERESTED && payload.Refmsgid != nil && roomType == utils.CHAT_TYPE_USER2USER && !holdReply {
		confirm = planReplyConfirm(db, id, *payload.Refmsgid, myid)
	}

	// We can see this chat room.  Create a chat message, but flagged as needing processing.  That means it
	// will only show up to the user who sent it until it is fully processed.
	//
	// The request body is bound straight into the row, so every flag the server owns is cleared here: a
	// sender must not be able to skip processing, the spam review or the confirm-reply hold, suppress the
	// notification email, or choose the row id.
	payload.ID = 0
	payload.Userid = myid
	payload.Chatid = id
	payload.Type = chattype
	payload.Processingrequired = true
	payload.Processingsuccessful = false
	payload.Reviewrequired = false
	payload.Reviewrejected = false
	payload.Mailedtoall = false
	payload.Seenbyall = false
	payload.Replyreceived = false
	payload.Date = time.Now()
	// The image claim shares a transaction with the insert, so a send that loses the race for
	// the image leaves no message behind.
	createErr := db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&payload).Error; err != nil {
			return err
		}

		if payload.Imageid != nil {
			// This also stops the image being purged in purge_chats.
			if err := linkChatImage(tx, *payload.Imageid, payload.ID); err != nil {
				return err
			}
		}

		// A reply held by rippling is written with its hold, in this transaction: chats:process-incoming takes any
		// committed reply, so a hold written after the commit leaves a gap in which the reply is delivered first, and a
		// hold that fails would leave an ordinary reply. A hold that cannot be written fails the send.
		if holdReply {
			if err := tx.Table("rippling_held_replies").Create(map[string]interface{}{
				"chatid":        id,
				"chatmsgid":     payload.ID,
				"msgid":         *payload.Refmsgid,
				"replieruserid": myid,
				"source":        gorm.Expr("'web'"),
				"lat":           reach.lat,
				"lng":           reach.lng,
				"status":        gorm.Expr("'held'"),
				"created_at":    gorm.Expr("NOW()"),
			}).Error; err != nil {
				return err
			}
		}

		if confirm != nil {
			// In a savepoint of its own: a hold that cannot be written leaves the reply as it would have been with
			// no question, not a reply that failed.
			if err := tx.Transaction(func(inner *gorm.DB) error { return confirm.hold(inner, payload.ID) }); err != nil {
				stdlog.Printf("Could not ask replier %d to confirm reply %d in chat %d: %v", myid, payload.ID, id, err)
			}
		}

		return nil
	})

	if createErr == errChatImageTaken || (payload.Imageid != nil && database.IsDeadlockOrLockTimeout(createErr)) {
		// Concurrent sends of one image take shared locks on its row through the
		// chat_messages FK and deadlock on the claim; the loser has lost the race either way.
		return errChatImageTaken
	}

	if createErr != nil {
		// Don't swallow the underlying DB error: without this, FK violations (e.g. a purged
		// refmsgid/chatid) and any other insert failure vanish — the access log drops 500s and
		// nothing reaches Sentry, leaving the user's "Oh Dear" undiagnosable.
		stdlog.Printf("Failed to create chat message in chat %d for user %d (refmsgid=%v): %v",
			id, myid, payload.Refmsgid, createErr)
		return fiber.NewError(fiber.StatusInternalServerError, "Error creating chat message")
	}
	newid := payload.ID

	if newid == 0 {
		return fiber.NewError(fiber.StatusInternalServerError, "Error creating chat message")
	}

	// A reply held by rippling was written with its rippling_held_replies row above. The delivery gate withholds it
	// from the poster until ripple:release-replies releases it when the post ripples to the replier. The counter
	// mirrors RippleReplyService::recordEvent so web holds appear in the sysadmin rippling dashboard beside the
	// email and TN holds; it is best-effort.
	if holdReply {
		db.Table("rippling_event_metrics").Clauses(clause.OnConflict{
			DoUpdates: clause.Assignments(map[string]interface{}{"count": gorm.Expr("count + 1")}),
		}).Create(map[string]interface{}{
			"day":   gorm.Expr("CURDATE()"),
			"event": gorm.Expr("'held'"),
			"count": gorm.Expr("1"),
		})
	}

	// The question reaches the replier by push and email, as any chat message does.
	if confirm != nil {
		confirm.notify()
	}

	// Rippling reply attribution (sysadmin KPI): for a genuine Interested reply, snapshot the
	// evidence for HOW the replier came to see the post, and the derived attribution channel.
	// Scoped to User2User: a refmsgid message in a User2Mod room is a report of the post, not
	// a reply, and must not pollute the reply-source metric. Best-effort: never blocks the reply.
	if chattype == utils.CHAT_MESSAGE_INTERESTED && payload.Refmsgid != nil && roomType == utils.CHAT_TYPE_USER2USER {
		recordReplyAttribution(db, myid, *payload.Refmsgid, reach, payload.Replysource)
	}

	// Replying to a post joins the replier to its group. This is meant to happen in the Nuxt reply
	// flow (useReplyStateMachine handleJoinGroup) via PUT /memberships, but a stale/racy client
	// isMember check can skip it, leaving a replier with a chat but NO group membership and no
	// location — the "member with no groups & no location" a mod flagged (Discourse #9969; ~2/day in
	// prod). Enforce it here, atomic with the reply, so it can't be skipped by any client. Held
	// (out-of-reach) replies are excluded: the post hasn't reached the replier yet. AddMembership is
	// the same idempotent join the LoveJunk path and the /memberships endpoint use — it skips
	// banned/already-member and writes the memberships_history processingrequired row that drives the
	// welcome email + spam check. Params mirror a normal web join's DB defaults (emailfrequency
	// 24=daily, events + volunteering allowed), NOT the LoveJunk FREQUENCY_NEVER. Best-effort: a join
	// hiccup must never fail the reply.
	//
	// A TrashNothing member is joined like anyone else, so the community's moderators can ban
	// them or hold their chat. TrashNothing joins its members to a community before they can
	// reply there, so this is for a TN account replying on Freegle itself. Any existing
	// membership, a TrashNothing placement included, is left as it is by the check below.
	if chattype == utils.CHAT_MESSAGE_INTERESTED && payload.Refmsgid != nil && roomType == utils.CHAT_TYPE_USER2USER && !holdReply {
		// Already in one of the post's groups? Then nothing needs joining: they can
		// see it and reply to it where they are. Without this check the join below
		// picks the post's LOWEST GROUP ID, which is arbitrary — and once a post
		// ripples, most of its groups are copies the replier has no connection to.
		// A Leeds member replied to a Leeds post that had rippled to Bradford four
		// minutes earlier; Bradford's id sorts first, so she was signed up to
		// Bradford, unsubscribed, and said so on ChitChat (2026-08-17). Her Leeds
		// membership was never consulted.
		var alreadyIn int64
		db.Table("messages_groups AS mg").
			Joins("INNER JOIN memberships m ON m.groupid = mg.groupid AND m.userid = ?", myid).
			Where("mg.msgid = ?", *payload.Refmsgid).
			Count(&alreadyIn)

		if alreadyIn == 0 {
			var refGroup uint64

			// Nearest to the replier, not lowest id. ST_Distance against a group's
			// catchment is 0 when they are inside it, so the group whose area they
			// actually live in wins, and failing that the closest one does — which
			// is the group they would have joined by hand. Lowest id was a lottery:
			// it is why a Leeds member replying to a Leeds post landed in Bradford.
			// COALESCE keeps groups with no usable catchment last rather than first,
			// where a NULL distance would otherwise sort them.
			if reach.haveLocation {
				db.Table("messages_groups AS mg").
					Select("mg.groupid").
					Joins("INNER JOIN `groups` g ON g.id = mg.groupid").
					Where("mg.msgid = ?", *payload.Refmsgid).
					// Must be wrapped in clause.OrderBy: GORM's Order() switches on
					// clause.OrderBy, clause.OrderByColumn and string, with no default
					// branch, so a bare clause.Expr is silently DROPPED and the query
					// runs unordered — which returns the lowest group id, the very
					// thing this is here to avoid. town.go and message.go order by
					// distance the same way.
					Order(clause.OrderBy{Expression: gorm.Expr(
						"COALESCE(ST_Distance(g.polyindex, ST_SRID(POINT(?, ?), ?)), 1e9), mg.groupid",
						reach.lng, reach.lat, utils.SRID)}).
					Limit(1).Scan(&refGroup)
			}

			// No location, or the distance query found nothing: fall back to the
			// original choice so a replier still ends up somewhere.
			if refGroup == 0 {
				db.Table("messages_groups").Select("groupid").Where("msgid = ?", *payload.Refmsgid).Order("groupid").Limit(1).Scan(&refGroup)
			}

			if refGroup > 0 {
				user.AddMembership(myid, refGroup, utils.ROLE_MEMBER, utils.COLLECTION_APPROVED, utils.FREQUENCY_DAILY, 1, 1, "Joined to reply to a post", addedorigin.Replied)
			}
		}
	}

	// A report from the website is a User2Mod chat message referencing the reported
	// post (that's what the report flow sends). Treat it as a microvolunteering Reject
	// verdict feeding the review quorum: a moderator of the reported community pulls that
	// community's copy to Pending, and once the quorum of verdicts is reached the post is
	// pulled to Pending on ALL its groups. The report's target community is the User2Mod
	// chat's group. Only User2Mod refmsgid messages are reports - a User2User refmsgid
	// message is an Interested reply to the poster, not a report. Best-effort: never
	// blocks the report.
	if chattype == utils.CHAT_MESSAGE_INTERESTED && payload.Refmsgid != nil && roomType == utils.CHAT_TYPE_USER2MOD {
		microvolunteering.RecordReportVerdict(db, myid, *payload.Refmsgid, roomGroupid, payload.Message)
	}

	// The sender is a participant, so must be on the roster to be emailed the
	// reply. A moderator writing into a members' chat is not a participant.
	var participants struct {
		Chattype string
		User1    uint64
		User2    uint64
	}
	db.Table("chat_rooms").Select("chattype, COALESCE(user1, 0) AS user1, COALESCE(user2, 0) AS user2").Where("id = ?", id).Scan(&participants)
	if myid == participants.User1 ||
		(participants.Chattype == utils.CHAT_TYPE_USER2USER && myid == participants.User2) {
		ensureRosterRow(db, id, myid)
	}

	// The sender's own closed chat reopens so it reappears in their list. Everyone else's reopens when the message
	// is delivered (the batch chat processor, or a moderator's approval): this message may yet be held for review,
	// and a held message must not bring back a chat the recipient closed. Blocked chats are left as-is.
	result := db.Table("chat_roster").
		Where("chatid = ? AND userid = ? AND status = ?", id, myid, utils.CHAT_STATUS_CLOSED).
		Update("status", utils.CHAT_STATUS_OFFLINE)

	if result.Error != nil {
		stdlog.Printf("Failed to reopen closed chat roster for chat %d: %v", id, result.Error)
	}

	ret := struct {
		Id int64 `json:"id"`
	}{}
	ret.Id = int64(newid)

	return c.JSON(ret)
}

func CreateChatMessageLoveJunk(c *fiber.Ctx) error {
	var payload ChatMessageLovejunk
	err := c.BodyParser(&payload)

	if err != nil || payload.Ljuserid == nil || payload.Partnerkey == "" || payload.Refmsgid == nil {
		return fiber.NewError(fiber.StatusBadRequest, "Invalid parameters")
	}

	err2, myid := user.GetLoveJunkUser(*payload.Ljuserid, payload.Partnerkey, payload.Firstname, payload.Lastname, payload.PostcodePrefix, payload.Profileurl)

	if err2.Code != fiber.StatusOK {
		return err2
	}

	if myid == 0 {
		return fiber.NewError(fiber.StatusUnauthorized, "Not logged in")
	}

	db := database.DBConn

	// A refused reply changes nothing, so the message and the photo are checked before the membership, the chat and
	// the roster rows are written.
	if payload.Message == "" {
		return fiber.NewError(fiber.StatusBadRequest, "Message must be non-empty")
	}

	if payload.Imageid != nil {
		if err := checkChatImageUnused(db, *payload.Imageid); err != nil {
			return err
		}
	}

	// Find the user who sent the message we are replying to, and the post's home community: the live copy that did not
	// ripple in, or a live rippled-in copy when there is none. The replier joins that one.
	type msgInfo struct {
		Fromuser uint64
		Groupid  uint64
	}

	var m msgInfo

	db.Table("messages").
		Select("fromuser, groupid").
		Joins("INNER JOIN messages_groups ON messages_groups.msgid = messages.id").
		Joins("INNER JOIN users ON users.id = messages.fromuser").
		Where("messages.id = ? AND messages.deleted IS NULL AND users.deleted IS NULL AND messages_groups.deleted = 0", payload.Refmsgid).
		Order("messages_groups.rippled_in, messages_groups.groupid").
		Limit(1).
		Scan(&m)

	if m.Fromuser == 0 {
		return fiber.NewError(fiber.StatusNotFound, "Invalid message id "+strconv.FormatUint(*payload.Refmsgid, 10))
	}

	// The same rule as an in-app reply.
	if message.ReplyRefused(db, myid, *payload.Refmsgid) {
		return fiber.NewError(fiber.StatusForbidden, "User banned from group")
	}

	// Join the community the post is on, unless they are banned from it: they are replying through another community
	// of the post, and a ban is never undone by a reply.
	var bannedHere int64
	db.Table("users_banned").Where("userid = ? AND groupid = ?", myid, m.Groupid).Count(&bannedHere)

	if bannedHere == 0 && !user.AddMembership(myid, m.Groupid, utils.ROLE_MEMBER, utils.COLLECTION_APPROVED, utils.FREQUENCY_NEVER, 0, 0, "LoveJunk user joining to reply", addedorigin.Replied) {
		return fiber.NewError(fiber.StatusForbidden, "Failed to join relevant group")
	}

	// Find the chat between m.Fromuser and myid (check both user orderings -
	// older rooms may not be normalized so user1/user2 can be in either order)
	var chat ChatRoom
	db.Table("chat_rooms").Where("chattype = ? AND ((user1 = ? AND user2 = ?) OR (user1 = ? AND user2 = ?))",
		utils.CHAT_TYPE_USER2USER, myid, m.Fromuser, m.Fromuser, myid).Scan(&chat)

	if chat.ID == 0 {
		// We don't yet have a chat.  We need to create one.
		chat.User1 = myid
		chat.User2 = m.Fromuser
		chat.Chattype = utils.CHAT_TYPE_USER2USER
		db.Create(&chat)

		if chat.ID == 0 {
			return fiber.NewError(fiber.StatusInternalServerError, "Error creating chat")
		}

		// We also need to add both users into the roster for the chat (which is what will trigger replies to come
		// back to us).
		var roster ChatRosterEntry
		roster.Chatid = chat.ID
		roster.Userid = myid
		roster.Status = utils.CHAT_STATUS_ONLINE
		now := time.Now()
		roster.Date = &now
		db.Create(&roster)

		if roster.Id == 0 {
			return fiber.NewError(fiber.StatusInternalServerError, "Error creating roster entry")
		}

		var roster2 ChatRosterEntry
		roster2.Chatid = chat.ID
		roster2.Userid = m.Fromuser
		roster2.Date = &now
		roster2.Status = utils.CHAT_STATUS_AWAY
		db.Create(&roster2)

		if roster2.Id == 0 {
			return fiber.NewError(fiber.StatusInternalServerError, "Error creating roster entry2")
		}
	}

	if payload.Offerid != nil {
		// Update the offer id in the chat room, which we need to be able to send back replies.  LoveJunk only allows
		// one offer per Freegle user and hence this can be stored in the chat room.
		db.Table("chat_rooms").Where("id = ?", chat.ID).Update("ljofferid", *payload.Offerid)
	}

	var chattype string

	if payload.Initialreply {
		chattype = utils.CHAT_MESSAGE_INTERESTED
	} else {
		chattype = utils.CHAT_MESSAGE_DEFAULT
	}

	// Create a chat message, but flagged as needing processing.
	var cm ChatMessage
	cm.Userid = myid
	cm.Chatid = chat.ID
	cm.Type = chattype
	cm.Processingrequired = true
	cm.Date = time.Now()
	cm.Message = payload.Message
	cm.Refmsgid = payload.Refmsgid
	cm.Imageid = payload.Imageid

	// As in CreateChatMessage, the image claim and the insert succeed or fail together.
	createErr := db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&cm).Error; err != nil {
			return err
		}

		if payload.Imageid != nil {
			return linkChatImage(tx, *payload.Imageid, cm.ID)
		}

		return nil
	})

	if createErr == errChatImageTaken || (payload.Imageid != nil && database.IsDeadlockOrLockTimeout(createErr)) {
		return errChatImageTaken
	}

	newid := cm.ID

	if createErr != nil || newid == 0 {
		return fiber.NewError(fiber.StatusInternalServerError, "Error creating chat message")
	}

	// A poster who closed the chat sees the reply, as for any other message. Blocked chats are left as they are.
	if result := db.Table("chat_roster").Where("chatid = ? AND status = ?", chat.ID, utils.CHAT_STATUS_CLOSED).
		Update("status", utils.CHAT_STATUS_OFFLINE); result.Error != nil {
		stdlog.Printf("Failed to reopen closed chat roster for chat %d: %v", chat.ID, result.Error)
	}

	var ret ChatMessageLovejunkResponse
	ret.Id = newid
	ret.Chatid = chat.ID
	ret.Userid = myid

	return c.JSON(ret)
}

// =============================================================================
// PATCH / DELETE handlers
// =============================================================================

func PatchChatMessage(c *fiber.Ctx) error {
	myid := user.WhoAmI(c)
	if myid == 0 {
		return fiber.NewError(fiber.StatusUnauthorized, "Not logged in")
	}

	var req PatchChatMessageRequest
	if err := c.BodyParser(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "Invalid request body")
	}

	if req.ID == 0 || req.Roomid == 0 {
		return fiber.NewError(fiber.StatusBadRequest, "id and roomid are required")
	}

	db := database.DBConn

	// Operations require message ownership.
	var msgUserid uint64
	db.Table("chat_messages").Select("userid").Where("id = ? AND chatid = ?", req.ID, req.Roomid).Scan(&msgUserid)

	if msgUserid == 0 {
		return fiber.NewError(fiber.StatusNotFound, "Message not found")
	}

	if msgUserid != myid {
		return fiber.NewError(fiber.StatusForbidden, "Not your message")
	}

	// Update replyexpected if provided.
	if req.Replyexpected != nil {
		db.Table("chat_messages").Where("id = ?", req.ID).Update("replyexpected", *req.Replyexpected)
	}

	return c.JSON(fiber.Map{"ret": 0, "status": "Success"})
}

func DeleteChatMessage(c *fiber.Ctx) error {
	myid := user.WhoAmI(c)
	if myid == 0 {
		return fiber.NewError(fiber.StatusUnauthorized, "Not logged in")
	}

	idStr := c.Query("id")
	if idStr == "" {
		return fiber.NewError(fiber.StatusBadRequest, "id is required")
	}

	id, err := strconv.ParseUint(idStr, 10, 64)
	if err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "Invalid id")
	}

	db := database.DBConn

	// Verify the message exists and belongs to this user.
	var msgUserid uint64
	db.Table("chat_messages").Select("userid").Where("id = ?", id).Scan(&msgUserid)

	if msgUserid == 0 {
		return fiber.NewError(fiber.StatusNotFound, "Message not found")
	}

	if msgUserid != myid {
		return fiber.NewError(fiber.StatusForbidden, "Not your message")
	}

	// Soft-delete: set type to Default, deleted to 1, clear imageid, remove chat_images.
	db.Table("chat_messages").Where("id = ?", id).
		Updates(map[string]interface{}{"type": utils.CHAT_MESSAGE_DEFAULT, "deleted": gorm.Expr("1"), "imageid": gorm.Expr("NULL")})
	db.Table("chat_images").Where("chatmsgid = ?", id).Delete(nil)

	return c.JSON(fiber.Map{"ret": 0, "status": "Success"})
}

// =============================================================================
// Moderation handlers
// =============================================================================

// PostChatMessageModeration handles moderation actions on chat messages:
// Approve, ApproveAllFuture, Reject, Hold, Release, Redact
func PostChatMessageModeration(c *fiber.Ctx) error {
	myid := user.WhoAmI(c)
	if myid == 0 {
		return fiber.NewError(fiber.StatusUnauthorized, "Not logged in")
	}

	var req ModerationRequest
	if err := c.BodyParser(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "Invalid request body")
	}

	if req.ID == 0 {
		return fiber.NewError(fiber.StatusBadRequest, "id is required")
	}

	db := database.DBConn

	// Check caller is a moderator on at least one group
	var modCount int64
	result := db.Table("memberships").Where("userid = ? AND role IN (?, ?)", myid, utils.ROLE_MODERATOR, utils.ROLE_OWNER).Count(&modCount)
	if result.Error != nil {
		stdlog.Printf("Failed to check moderator status for user %d: %v", myid, result.Error)
		return fiber.NewError(fiber.StatusInternalServerError, "Database error")
	}
	if modCount == 0 {
		return fiber.NewError(fiber.StatusForbidden, "Not a moderator")
	}

	// A moderator acts only on messages in their own review queue.
	if status := moderationAccess(db, myid, req.ID, req.Action); status != 0 {
		return fiber.NewError(status, "Not allowed to moderate this chat message")
	}

	// Section 11.3 of the lockdown plan: chatmessages moderation Approve stays
	// allowed (there is no subject/body field to carry a composed message, so it is
	// inherently the basic button); ApproveAllFuture changes the member's moderation
	// status and is refused along with the rest.
	switch req.Action {
	case "Approve":
		lockdown.CountApproval(myid)
		return approveChatMessage(c, db, myid, req.ID, false)
	case "ApproveAllFuture":
		if lockdown.GateMod(c, myid) {
			return nil
		}
		return approveChatMessage(c, db, myid, req.ID, true)
	case "Reject":
		if lockdown.GateMod(c, myid) {
			return nil
		}
		return rejectChatMessage(c, db, myid, req.ID)
	case "Hold":
		if lockdown.GateMod(c, myid) {
			return nil
		}
		return holdChatMessage(c, db, myid, req.ID)
	case "Release":
		if lockdown.GateMod(c, myid) {
			return nil
		}
		return releaseChatMessage(c, db, myid, req.ID)
	case "Redact":
		if lockdown.GateMod(c, myid) {
			return nil
		}
		return redactChatMessage(c, db, myid, req.ID)
	default:
		return fiber.NewError(fiber.StatusBadRequest, "Invalid action: "+req.Action)
	}
}

// =============================================================================
// Review queue helpers
// =============================================================================

// moderationAccess decides whether a moderator may act on a chat message: a User2Mod chat of one of their groups, or a User2User chat whose recipient is on one of
// their groups (or has no groups and the sender is on one of theirs). A moderator who does wider chat review may
// also Approve, the only action that review offers, for a recipient on a widerchatreview group. A moderator who is
// one of the two people in the chat never acts on it. It returns 0 when allowed, otherwise the HTTP status to
// refuse with: 404 when the message does not exist, 403 when it is outside the moderator's queue.
func moderationAccess(db *gorm.DB, myid uint64, msgID uint64, action string) int {
	var room struct {
		ID       uint64
		Userid   uint64
		User1    uint64
		User2    uint64
		Groupid  uint64
		Chattype string
	}
	db.Table("chat_messages cm").
		Select("cr.id, cm.userid, cr.user1, cr.user2, COALESCE(cr.groupid, 0) AS groupid, cr.chattype").
		Joins("INNER JOIN chat_rooms cr ON cr.id = cm.chatid").
		Where("cm.id = ?", msgID).
		Scan(&room)

	if room.ID == 0 {
		return fiber.StatusNotFound
	}

	if myid == room.User1 || myid == room.User2 {
		return fiber.StatusForbidden
	}

	// A backup moderator (membership settings active:0) is still a moderator of the community, so
	// their groups count as well as an active moderator's. Someone with no moderator role on any
	// community has none, and is refused.
	var modGroups []uint64
	db.Table("memberships").Select("groupid").
		Where("userid = ? AND role IN (?, ?)", myid, utils.ROLE_MODERATOR, utils.ROLE_OWNER).
		Scan(&modGroups)

	if len(modGroups) == 0 {
		return fiber.StatusForbidden
	}

	switch room.Chattype {
	case utils.CHAT_TYPE_USER2MOD:
		for _, g := range modGroups {
			if g == room.Groupid {
				return 0
			}
		}

	case utils.CHAT_TYPE_USER2USER:
		recipient := room.User1
		if room.Userid == room.User1 {
			recipient = room.User2
		}

		var onModsGroups int64
		db.Table("memberships").Where("userid = ? AND groupid IN ?", recipient, modGroups).Count(&onModsGroups)
		if onModsGroups > 0 {
			return 0
		}

		var recipientGroups int64
		db.Table("memberships").Where("userid = ?", recipient).Count(&recipientGroups)
		if recipientGroups == 0 {
			var senderOnModsGroups int64
			db.Table("memberships").Where("userid = ? AND groupid IN ?", room.Userid, modGroups).Count(&senderOnModsGroups)
			if senderOnModsGroups > 0 {
				return 0
			}
		}

		if action == "Approve" && user.HasWiderReview(myid) {
			var wider int64
			db.Table("memberships m").
				Joins("INNER JOIN `groups` g ON g.id = m.groupid AND g.type = ?", utils.GROUP_TYPE_FREEGLE).
				Where("m.userid = ? AND JSON_EXTRACT(g.settings, '$.widerchatreview') = 1", recipient).
				Count(&wider)
			if wider > 0 {
				return 0
			}
		}
	}

	return fiber.StatusForbidden
}

// mod2ModAllowed applies the extra Mod2Mod rule on top of canSeeChatRoom: the room is for the
// group's active moderators, so a backup moderator (membership settings active:0) is left out,
// as listChats leaves them out. Admin and Support keep access. Other chat types pass.
func mod2ModAllowed(myid uint64, chattype string, groupid uint64) bool {
	if chattype != utils.CHAT_TYPE_MOD2MOD || auth.IsAdminOrSupport(myid) {
		return true
	}

	var active int64
	database.DBConn.Table("memberships").
		Where("userid = ? AND groupid = ? AND role IN (?, ?) "+
			"AND (settings IS NULL OR LOCATE('\"active\"', settings) = 0 OR LOCATE('\"active\":1', settings) > 0)",
			myid, groupid, utils.ROLE_MODERATOR, utils.ROLE_OWNER).Count(&active)

	return active > 0
}

// canSeeChatRoom checks if a user can view a chat room.
// Allows: direct participants, moderators of the chat's group, and moderators of any group
// where either participant is a member (for review).
func canSeeChatRoom(myid uint64, user1, user2, groupid uint64) bool {
	if user1 == myid || user2 == myid {
		return true
	}

	db := database.DBConn

	// Admin and Support can see all chat rooms.
	if auth.IsAdminOrSupport(myid) {
		return true
	}

	if groupid > 0 {
		var modCount int64
		result := db.Table("memberships").Where("userid = ? AND groupid = ? AND role IN (?, ?)",
			myid, groupid, utils.ROLE_MODERATOR, utils.ROLE_OWNER).Count(&modCount)
		if result.Error != nil {
			stdlog.Printf("Failed to check chat room mod permission user %d group %d: %v", myid, groupid, result.Error)
			return false
		}
		if modCount > 0 {
			return true
		}
	}

	// Fallback: check if mod of any group where either participant is a member.
	var modCount int64
	result := db.Table("memberships m1").
		Joins("INNER JOIN memberships m2 ON m1.groupid = m2.groupid").
		Where("m1.userid = ? AND m1.role IN (?, ?) AND m2.userid IN (?, ?)",
			myid, utils.ROLE_MODERATOR, utils.ROLE_OWNER, user1, user2).
		Count(&modCount)
	if result.Error != nil {
		stdlog.Printf("Failed to check chat room fallback mod permission user %d: %v", myid, result.Error)
		return false
	}
	return modCount > 0
}

// getChatMessagesForRoom returns messages from a specific chat room (for MT viewing).
func getChatMessagesForRoom(c *fiber.Ctx, myid uint64, roomid uint64) error {
	db := database.DBConn

	// Verify user can access this chat (participant or moderator of group).
	type roomCheck struct {
		ID       uint64
		User1    uint64
		User2    uint64
		Groupid  uint64
		Chattype string
	}
	var room roomCheck
	db.Table("chat_rooms").Select("id, user1, user2, COALESCE(groupid, 0) AS groupid, chattype").Where("id = ?", roomid).Scan(&room)

	if room.ID == 0 {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"ret": 2, "status": "Chat not found"})
	}

	if !canSeeChatRoom(myid, room.User1, room.User2, room.Groupid) || !mod2ModAllowed(myid, room.Chattype, room.Groupid) {
		return c.Status(fiber.StatusForbidden).JSON(fiber.Map{"ret": 2, "status": "Permission denied"})
	}

	limit, _ := strconv.Atoi(c.Query("limit", "100"))
	if limit <= 0 || limit > 1000 {
		limit = 100
	}

	ctx, _ := strconv.ParseUint(c.Query("context", "0"), 10, 64)

	type msgRow struct {
		ID           uint64     `json:"id"`
		Chatid       uint64     `json:"chatid"`
		Userid       uint64     `json:"userid"`
		Type         string     `json:"type"`
		Message      string     `json:"message"`
		Date         *time.Time `json:"date"`
		Refmsgid     *uint64    `json:"refmsgid"`
		Reportreason *string    `json:"reportreason"`
	}

	// Mod access: this endpoint is only called by moderators viewing a chat from
	// the review queue, so include review messages.
	isParticipant := myid == room.User1 || myid == room.User2
	var reviewFilter string
	if isParticipant {
		// Mirror FetchChatMessages: gate rippling-held replies so a participant
		// cannot use this endpoint to bypass the hold that the regular chat API
		// enforces.  The sender still sees their own messages (userid = ? branch).
		reviewFilter = "(chat_messages.userid = ? OR (chat_messages.reviewrequired = 0 AND chat_messages.reviewrejected = 0 AND chat_messages.processingsuccessful = 1 " +
			"AND NOT EXISTS (SELECT 1 FROM rippling_held_replies rhr WHERE rhr.chatmsgid = chat_messages.id AND rhr.status <> 'released')))"
	} else {
		// Mod viewing — show all messages except rejected ones.
		reviewFilter = "(chat_messages.reviewrejected = 0 OR chat_messages.userid = ?)"
	}

	// isParticipant
	// (which also drives the deleted-sender filter) and ctx>0 give 2x2 = 4
	// possible rendered forms, all proven by the retired ormharness
	// (shapes.json / TestTier3Shapes_07113a2db28b, removed in d22ba1d6c).
	// The WHERE is built as a single string and passed to ONE Where() call: GORM's
	// clause.Where wraps any fragment containing "AND"/"OR" in an extra paren
	// pair once there is more than one Where expression to combine
	// (clause/where.go buildExprs), which would diverge from the golden.
	whereSQL := "chat_messages.chatid = ? AND " + reviewFilter
	whereArgs := []interface{}{roomid, myid}

	// Mods reviewing a chat must see messages from soft-deleted users.
	// Participants only see their own messages when the sender is deleted.
	if isParticipant {
		whereSQL += " AND (users.deleted IS NULL OR users.id = ?)"
		whereArgs = append(whereArgs, myid)
	}

	if ctx > 0 {
		whereSQL += " AND chat_messages.id < ?"
		whereArgs = append(whereArgs, ctx)
	}

	tx := db.Table("chat_messages").
		Select("chat_messages.id, chat_messages.chatid, chat_messages.userid, "+
			"chat_messages.type, chat_messages.message, chat_messages.date, "+
			"chat_messages.refmsgid, chat_messages.reportreason").
		Joins("INNER JOIN users ON users.id = chat_messages.userid").
		Where(whereSQL, whereArgs...)

	var msgs []msgRow
	tx.Order("chat_messages.id DESC").Limit(limit).Scan(&msgs)

	if msgs == nil {
		msgs = []msgRow{}
	}

	// Build context for pagination.
	newCtx := fiber.Map{}
	if len(msgs) > 0 {
		newCtx["id"] = msgs[len(msgs)-1].ID
	}

	return c.JSON(fiber.Map{
		"ret":          0,
		"status":       "Success",
		"chatmessages": msgs,
		"context":      newCtx,
	})
}

// getReviewQueue returns chat messages pending moderation review.
func getReviewQueue(c *fiber.Ctx, myid uint64) error {
	db := database.DBConn

	// Get groups where user is a moderator.
	var groupIDs []uint64
	db.Table("memberships").Select("groupid").Where("userid = ? AND role IN (?, ?)", myid, utils.ROLE_MODERATOR, utils.ROLE_OWNER).Scan(&groupIDs)

	if len(groupIDs) == 0 {
		return c.JSON(fiber.Map{
			"ret":          0,
			"status":       "Success",
			"chatmessages": make([]interface{}, 0),
			"chatreports":  make([]interface{}, 0),
			"context":      fiber.Map{},
		})
	}

	limit, _ := strconv.Atoi(c.Query("limit", "100"))
	if limit <= 0 || limit > 1000 {
		limit = 100
	}

	ctx, _ := strconv.ParseUint(c.Query("context", "0"), 10, 64)

	// The queue is oldest first and its context is the last row returned, so the next page is what comes after it. With
	// wider review the queue lists the moderator's own communities first and the others after, each by id, so the
	// context says which of the two the last row was in (contextwider) as well as its id.
	ctxWider := c.QueryBool("contextwider", false)

	// Find messages pending review where either participant is in the mod's groups,
	// or the chat is a User2Mod chat for one of the mod's groups.
	type reviewRow struct {
		ID              uint64          `json:"id"`
		Chatid          uint64          `json:"chatid"`
		Userid          uint64          `json:"userid"`
		Type            string          `json:"type"`
		Message         string          `json:"message"`
		Date            *time.Time      `json:"date"`
		Refmsgid        *uint64         `json:"refmsgid"`
		Reportreason    *string         `json:"reportreason"`
		Imageid         *uint64         `json:"-"`
		ImageArchived   int             `json:"-"`
		Imageuid        string          `json:"-"`
		Imagemods       json.RawMessage `json:"-"`
		RoomChattype    string          `json:"-"`
		RoomUser1       uint64          `json:"-"`
		RoomUser2       uint64          `json:"-"`
		RoomGroupid     uint64          `json:"-"`
		Widerchatreview int             `json:"-"`
		HeldBy          uint64          `json:"-"`
		HeldTimestamp   *time.Time      `json:"-"`
		Msgid           *uint64         `json:"-"`
		Groupid         uint64          `json:"-"`
		Groupidfrom     uint64          `json:"-"`
	}

	// Check if this user participates in wider chat review.
	widerReview := user.HasWiderReview(myid)

	// A moderator never acts on a chat they are one of the two people in (moderationAccess refuses
	// it), so those chats are left out of their own queue. user2 is NULL in a User2Mod chat.
	notMine := " AND COALESCE(cr.user1, 0) <> " + strconv.FormatUint(myid, 10) +
		" AND COALESCE(cr.user2, 0) <> " + strconv.FormatUint(myid, 10)

	// The conditions that move each part of the queue past the context. A cursor in the own communities leaves the
	// others whole, and one in the others leaves nothing of the own communities.
	baseCtx, widerCtx := "", ""
	if ctx > 0 {
		after := " AND cm.id > " + strconv.FormatUint(ctx, 10)

		if widerReview && ctxWider {
			baseCtx = " AND 1 = 0"
			widerCtx = after
		} else {
			baseCtx = after
		}
	}

	// Base query: messages from mod's own groups.
	//
	// The four "IN (?)" group-id lists below are bound to groupIDs (a
	// []uint64) rather than spliced in as a literal comma-joined string. This
	// is a DELIBERATE BEHAVIOUR CHANGE alongside the ORM conversion, not just
	// a mechanical rewrite: it changes the rendered statement text from
	// "IN (1,2,3)" to native "IN (?,?,?)" placeholders (GORM's slice-bind
	// expansion), same category as this file's own 62a2f6fa4bdb and
	// isochrone/message.go's markPinned (site 032b7f1b9500) - each had an
	// approved-diff entry in the retired
	// tools/orm-migration/approved-diffs.json (removed in d22ba1d6c)
	// recording exactly this kind of change; this site's two entries were
	// 5da587b4234d (this branch) and 1ff296c8656c (the widerReview branch
	// below, which shares this baseQuery). groupIDs here is always the
	// calling moderator's own memberships (never external input), so this
	// was not an exploitable injection in practice, but binding it is
	// strictly safer and removes the pattern.
	baseQuery := "SELECT DISTINCT cm.id, cm.chatid, cm.userid, cm.type, cm.message, cm.date, " +
		"cm.refmsgid, cm.reportreason, " +
		"cm.imageid, COALESCE(ci.archived, 0) AS image_archived, " +
		"COALESCE(ci.externaluid, '') AS imageuid, ci.externalmods AS imagemods, " +
		"cr.chattype AS room_chattype, cr.user1 AS room_user1, cr.user2 AS room_user2, " +
		"COALESCE(cr.groupid, 0) AS room_groupid, " +
		"0 AS widerchatreview, " +
		"COALESCE(cmh.userid, 0) AS held_by, cmh.timestamp AS held_timestamp, " +
		"cme.msgid, " +
		"COALESCE((SELECT m1.groupid FROM memberships m1 WHERE m1.userid = CASE WHEN cm.userid = cr.user1 THEN cr.user2 ELSE cr.user1 END AND m1.groupid IN (?) LIMIT 1), 0) AS groupid, " +
		"COALESCE((SELECT m2.groupid FROM memberships m2 WHERE m2.userid = cm.userid AND m2.groupid IN (?) LIMIT 1), 0) AS groupidfrom " +
		"FROM chat_messages cm " +
		"INNER JOIN chat_rooms cr ON cr.id = cm.chatid " +
		"INNER JOIN users ON users.id = cm.userid AND users.deleted IS NULL " +
		"LEFT JOIN chat_images ci ON ci.chatmsgid = cm.id " +
		"LEFT JOIN chat_messages_held cmh ON cmh.msgid = cm.id " +
		"LEFT JOIN chat_messages_byemail cme ON cme.chatmsgid = cm.id " +
		"WHERE cm.reviewrequired = 1 AND cm.reviewrejected = 0" + baseCtx + notMine +
		" AND (" +
		// User2Mod: group is one of mod's groups
		"  (cr.chattype = ? AND cr.groupid IN (?))" +
		// User2User case 1: recipient (other user) is on one of mod's groups
		"  OR (cr.chattype = ? AND EXISTS (SELECT 1 FROM memberships WHERE userid = CASE WHEN cm.userid = cr.user1 THEN cr.user2 ELSE cr.user1 END AND groupid IN (?)))" +
		// User2User case 2: recipient has NO memberships, sender is on one of mod's groups (orphan safety net)
		"  OR (cr.chattype = ? AND NOT EXISTS (SELECT 1 FROM memberships WHERE userid = CASE WHEN cm.userid = cr.user1 THEN cr.user2 ELSE cr.user1 END) AND EXISTS (SELECT 1 FROM memberships WHERE userid = cm.userid AND groupid IN (?)))" +
		")"

	var msgs []reviewRow

	if widerReview {
		// Add UNION for wider chat review: messages from any group with widerchatreview=1,
		// excluding held messages and user-reported spam.
		// Wider query: only include messages where the recipient is NOT already
		// on the mod's own groups (those are covered by the base query with
		// widerchatreview=0 and full actions).
		recipientExpr := "(CASE WHEN cm.userid = cr.user1 THEN cr.user2 ELSE cr.user1 END)"
		widerQuery := " UNION " +
			"SELECT DISTINCT cm.id, cm.chatid, cm.userid, cm.type, cm.message, cm.date, " +
			"cm.refmsgid, cm.reportreason, " +
			"cm.imageid, COALESCE(ci.archived, 0) AS image_archived, " +
			"COALESCE(ci.externaluid, '') AS imageuid, ci.externalmods AS imagemods, " +
			"cr.chattype AS room_chattype, cr.user1 AS room_user1, cr.user2 AS room_user2, " +
			"COALESCE(cr.groupid, 0) AS room_groupid, " +
			"1 AS widerchatreview, " +
			"COALESCE(cmh.userid, 0) AS held_by, cmh.timestamp AS held_timestamp, " +
			"cme.msgid, " +
			"m1.groupid AS groupid, " +
			"COALESCE(m2.groupid, 0) AS groupidfrom " +
			"FROM chat_messages cm " +
			"INNER JOIN chat_rooms cr ON cr.id = cm.chatid AND cm.reviewrequired = 1 AND cm.reviewrejected = 0 " +
			"INNER JOIN memberships m1 ON m1.userid = " + recipientExpr + " " +
			"INNER JOIN `groups` g ON m1.groupid = g.id AND g.type = 'Freegle' " +
			"INNER JOIN users ON users.id = cm.userid AND users.deleted IS NULL " +
			"LEFT JOIN memberships m2 ON m2.userid = cm.userid " +
			"LEFT JOIN chat_images ci ON ci.chatmsgid = cm.id " +
			"LEFT JOIN chat_messages_held cmh ON cmh.msgid = cm.id " +
			"LEFT JOIN chat_messages_byemail cme ON cme.chatmsgid = cm.id " +
			"WHERE JSON_EXTRACT(g.settings, '$.widerchatreview') = 1 " +
			"AND cmh.id IS NULL " +
			"AND (cm.reportreason IS NULL OR cm.reportreason != 'User') " +
			"AND NOT EXISTS (SELECT 1 FROM memberships m_check WHERE m_check.userid = " + recipientExpr + " AND m_check.groupid IN (?))" + widerCtx + notMine

		// Top-level UNION wrapped as a derived table with a trailing GROUP
		// BY/ORDER BY/LIMIT that applies to the combined result, not either
		// arm - same BuildClauses={"SELECT"} mechanism as this file's other
		// UNION conversions (see 33ad97a3417c above and modconfig.go's
		// e9ea468dab80): the whole "SELECT * FROM (...) combined GROUP BY
		// ... ORDER BY ... LIMIT ?" text goes to .Select() as one fragment,
		// so GORM renders only the SELECT clause and none of .Table()'s
		// implied FROM. Kept as one text blob (rather than decomposed into
		// native Joins/Where) so this reuses the exact same baseQuery and
		// widerQuery variables as the else-branch below - a single source of
		// truth for the query text, not two hand-maintained copies that
		// could drift apart.
		//
		// The manifest's own extracted goldenSql for this site was
		// "{{expr}}{{expr}}" (baseQuery/widerQuery are runtime-built Go
		// variables, not extractor-foldable literals), so there was nothing
		// for Layer 1 to compare against out of the box. Same fix as
		// 62a2f6fa4bdb above (see that site's approved-diff entry): an
		// approved-diff entry for 1ff296c8656c in the retired
		// tools/orm-migration/approved-diffs.json recorded the real
		// post-conversion statement text, so Layer 1
		// (TestGolden_1ff296c8656c, test/orm_reviewqueue_test.go) proved this
		// after all. It also had a Layer 2 result-parity test
		// (TestLayer2_1ff296c8656c, same file; all removed in d22ba1d6c) -
		// the manifest's own keep-raw reason asked for that extra scrutiny
		// given the query's size, on top of the text match.
		tx1ff296c8656c := db.Table("chat_messages").Select(
			"* FROM ("+baseQuery+widerQuery+") combined GROUP BY id ORDER BY widerchatreview ASC, id ASC LIMIT ?",
			groupIDs, groupIDs,
			utils.CHAT_TYPE_USER2MOD, groupIDs,
			utils.CHAT_TYPE_USER2USER, groupIDs,
			utils.CHAT_TYPE_USER2USER, groupIDs,
			groupIDs,
			limit)
		tx1ff296c8656c.Statement.BuildClauses = []string{"SELECT"}
		result := tx1ff296c8656c.Scan(&msgs)
		if result.Error != nil {
			stdlog.Printf("Failed to query wider chat review queue for user %d: %v", myid, result.Error)
		}
	} else {
		// ORM migration site 5da587b4234d (Batch C keep-raw review,
		// revisited). Non-wider twin of 1ff296c8656c above, sharing baseQuery
		// - same BuildClauses={"SELECT"} mechanism, same reasoning: the
		// manifest goldenSql for this site was "{{expr}} GROUP BY cm.id ORDER
		// BY cm.id ASC LIMIT ?", so there was no fixed golden text to compare
		// against out of the box. An approved-diff entry for 5da587b4234d in
		// the retired tools/orm-migration/approved-diffs.json recorded the
		// real post-conversion statement text, proved by Layer 1
		// (TestGolden_5da587b4234d, test/orm_reviewqueue_test.go), plus a
		// Layer 2 result-parity test (TestLayer2_5da587b4234d, same file; all
		// removed in d22ba1d6c).
		tx5da587b4234d := db.Table("chat_messages").Select(
			strings.TrimPrefix(baseQuery, "SELECT ")+" GROUP BY cm.id ORDER BY cm.id ASC LIMIT ?",
			groupIDs, groupIDs,
			utils.CHAT_TYPE_USER2MOD, groupIDs,
			utils.CHAT_TYPE_USER2USER, groupIDs,
			utils.CHAT_TYPE_USER2USER, groupIDs,
			limit)
		tx5da587b4234d.Statement.BuildClauses = []string{"SELECT"}
		result := tx5da587b4234d.Scan(&msgs)
		if result.Error != nil {
			stdlog.Printf("Failed to query chat review queue for user %d: %v", myid, result.Error)
		}
	}

	if msgs == nil {
		msgs = []reviewRow{}
	}

	// Collect held-by user IDs for batch fetching.
	heldByUserIDs := make(map[uint64]bool)
	for _, m := range msgs {
		if m.HeldBy > 0 {
			heldByUserIDs[m.HeldBy] = true
		}
	}

	// Fetch held-by user details (name, email) if any.
	type heldUserInfo struct {
		ID    uint64
		Name  string
		Email string
	}
	heldUsers := make(map[uint64]heldUserInfo)
	if len(heldByUserIDs) > 0 {
		// Was a literal
		// (non-bind) IN-list, same shape markPinned had before it was
		// switched to a bind (site 032b7f1b9500, isochrone/message.go) -
		// swept into "INSERT id read back" only because getReviewQueue's
		// other raw sites (the review-queue UNION itself) live in the same
		// function; this statement is unrelated to those and reads no id.
		ids := make([]uint64, 0, len(heldByUserIDs))
		for id := range heldByUserIDs {
			ids = append(ids, id)
		}
		var heldInfos []heldUserInfo
		db.Table("users u").
			Select("u.id, u.fullname AS name, "+
				"(SELECT e.email FROM users_emails e WHERE e.userid = u.id AND e.preferred = 1 LIMIT 1) AS email").
			Where("u.id IN ?", ids).
			Scan(&heldInfos)
		for _, h := range heldInfos {
			heldUsers[h.ID] = h
		}
	}

	// The community the post being discussed actually lives on.
	//
	// The `groupid` on each row is the group through which the MODERATOR can act
	// - the one the other member belongs to. That is not the same thing as where
	// the post is, and moderators of many communities were having to click into
	// each chat to work out whether it was theirs to handle: Discourse #10004,
	// "I usually prefer to leave that for the mods on the group for the post.
	// But I need to do a lot of clicking to work that out."
	//
	// Ordered rippled_in first so a rippled post reports the community it
	// STARTED on rather than one it spread to - that origin group's moderators
	// are the ones who know the post.
	refmsgids := make([]uint64, 0, len(msgs))
	seenRef := make(map[uint64]bool)
	for _, m := range msgs {
		if m.Refmsgid != nil && *m.Refmsgid > 0 && !seenRef[*m.Refmsgid] {
			seenRef[*m.Refmsgid] = true
			refmsgids = append(refmsgids, *m.Refmsgid)
		}
	}
	type refGroupRow struct {
		Msgid     uint64 `gorm:"column:msgid"`
		ID        uint64 `gorm:"column:id"`
		Nameshort string `gorm:"column:nameshort"`
		Namefull  string `gorm:"column:namefull"`
	}
	refGroups := make(map[uint64][]fiber.Map)
	if len(refmsgids) > 0 {
		var refRows []refGroupRow
		db.Table("messages_groups mg").
			Select("mg.msgid, g.id, g.nameshort, COALESCE(g.namefull, '') AS namefull").
			Joins("INNER JOIN `groups` g ON g.id = mg.groupid").
			Where("mg.msgid IN ? AND mg.deleted = 0", refmsgids).
			Order("mg.msgid, mg.rippled_in, mg.arrival").
			Scan(&refRows)
		// ALL the communities the post is on, not just the first. A rippled post
		// is genuinely on several, and a moderator deciding whether a chat is
		// theirs needs to see whether ANY of them is one of theirs - showing only
		// the origin hides exactly the case where it is theirs by ripple. The
		// ORDER carries the meaning instead: origin first (the query sorts on
		// rippled_in, then arrival), so the community that knows the post reads
		// first, the way group lists are shown elsewhere.
		for _, r := range refRows {
			namedisplay := r.Namefull
			if namedisplay == "" {
				namedisplay = r.Nameshort
			}
			refGroups[r.Msgid] = append(refGroups[r.Msgid], fiber.Map{
				"id":          r.ID,
				"nameshort":   r.Nameshort,
				"namedisplay": namedisplay,
			})
		}
	}

	// Build response with inline chatroom info.
	result := make([]fiber.Map, 0, len(msgs))
	for _, m := range msgs {
		name := getChatName(db, m.RoomChattype, m.RoomGroupid, m.RoomUser1, m.RoomUser2, myid)

		// Determine fromuser (sender) and touser (other participant).
		fromuserid := m.Userid
		var touserid uint64
		if m.Userid == m.RoomUser1 {
			touserid = m.RoomUser2
		} else {
			touserid = m.RoomUser1
		}

		msg := fiber.Map{
			"id":              m.ID,
			"chatid":          m.Chatid,
			"userid":          m.Userid,
			"fromuserid":      fromuserid,
			"touserid":        touserid,
			"type":            m.Type,
			"message":         m.Message,
			"date":            m.Date,
			"refmsgid":        m.Refmsgid,
			"reviewreason":    enrichReviewReason(db, m.Message, m.Reportreason),
			"widerchatreview": m.Widerchatreview > 0,
			"groupid":         m.Groupid,
			"groupidfrom":     m.Groupidfrom,
			"chatroom": fiber.Map{
				"id":       m.Chatid,
				"chattype": m.RoomChattype,
				"user1":    m.RoomUser1,
				"user2":    m.RoomUser2,
				"groupid":  m.RoomGroupid,
				"name":     name,
			},
		}

		// Add image if the message has one.
		if m.Imageid != nil {
			path, paththumb := misc.BuildChatImageUrl(*m.Imageid, m.Imageuid, string(m.Imagemods), m.ImageArchived)
			image := &ChatAttachment{
				ID:           *m.Imageid,
				Ouruid:       m.Imageuid,
				Externalmods: m.Imagemods,
				Path:         path,
				Paththumb:    paththumb,
			}
			msg["image"] = image
			msg["imageid"] = *m.Imageid
		}

		// Add msgid if the message came via email.
		if m.Msgid != nil {
			msg["msgid"] = *m.Msgid
		}

		// The communities the post itself is on, so a moderator can see at a
		// glance whether a chat is theirs to handle (Discourse #10004). Origin
		// first; a rippled post lists every community it reached.
		if m.Refmsgid != nil {
			if g, ok := refGroups[*m.Refmsgid]; ok && len(g) > 0 {
				msg["refmsggroups"] = g
			}
		}

		// Add held info if message is held by a moderator.
		if m.HeldBy > 0 {
			held := fiber.Map{
				"id": m.HeldBy,
			}
			if m.HeldTimestamp != nil {
				held["timestamp"] = m.HeldTimestamp
			}
			if h, ok := heldUsers[m.HeldBy]; ok {
				held["name"] = h.Name
				held["email"] = h.Email
			}
			msg["held"] = held
		}

		result = append(result, msg)
	}

	// Build context for pagination.
	newCtx := fiber.Map{}
	if len(msgs) > 0 {
		newCtx["id"] = msgs[len(msgs)-1].ID
		newCtx["wider"] = msgs[len(msgs)-1].Widerchatreview > 0
	}

	return c.JSON(fiber.Map{
		"ret":          0,
		"status":       "Success",
		"chatmessages": result,
		"chatreports":  make([]interface{}, 0),
		"context":      newCtx,
	})
}

// =============================================================================
// Moderation internal helpers
// =============================================================================

type reviewMessage struct {
	ID      uint64 `gorm:"column:id"`
	Chatid  uint64 `gorm:"column:chatid"`
	Userid  uint64 `gorm:"column:userid"`
	Message string `gorm:"column:message"`
	HeldBy  uint64 `gorm:"column:heldbyuser"`
}

func fetchReviewMessage(db *gorm.DB, msgID uint64) *reviewMessage {
	var msg reviewMessage
	result := db.Table("chat_messages").
		Select("chat_messages.id, chat_messages.chatid, chat_messages.userid, chat_messages.message, "+
			"COALESCE(chat_messages_held.userid, 0) AS heldbyuser").
		Joins("LEFT JOIN chat_messages_held ON chat_messages_held.msgid = chat_messages.id").
		Joins("INNER JOIN chat_rooms ON chat_rooms.id = chat_messages.chatid").
		Where("chat_messages.id = ? AND chat_messages.reviewrequired = 1", msgID).
		Scan(&msg)
	if result.Error != nil {
		stdlog.Printf("Failed to fetch review message %d: %v", msgID, result.Error)
	}

	if msg.ID == 0 {
		return nil
	}
	return &msg
}

// checkHoldConflict returns true if the message is held by a different moderator.
func checkHoldConflict(msg *reviewMessage, myid uint64) bool {
	if msg == nil {
		return false
	}
	return msg.HeldBy != 0 && msg.HeldBy != myid
}

// autoApproveModmails approves any ModMail messages after the given message in the same chat.
func autoApproveModmails(db *gorm.DB, myid uint64, chatID uint64, afterMsgID uint64) {
	var modmailIDs []uint64
	db.Table("chat_messages").Select("id").Where("chatid = ? AND id > ? AND reviewrequired = 1 AND type = 'ModMail'",
		chatID, afterMsgID).Scan(&modmailIDs)

	for _, id := range modmailIDs {
		// Converted together with its
		// identical twin in approveChatMessage (a2ab9aecba3e): a half-converted
		// pair renumbers the survivor's site ID, so gate (h) refuses the split
		// state.
		db.Table("chat_messages").Where("id = ?", id).
			Updates(map[string]interface{}{"reviewrequired": gorm.Expr("0"), "reviewedby": myid})
		deliverApproved(db, id)
	}
}

// deliverApproved does what the batch chat processor does for a message that passes its checks, for one a moderator
// has just approved: it queues the push, so the recipients hear of it as they are mailed, and reopens a chat they
// had closed. A held message gets neither while it is held. A message the processor has not reached yet gets both
// when it gets there.
func deliverApproved(db *gorm.DB, msgID uint64) {
	var processed int64
	db.Clauses(dbresolver.Write).Table("chat_messages").
		Where("id = ? AND processingrequired = 0 AND processingsuccessful = 1", msgID).Count(&processed)
	if processed == 0 {
		return
	}

	// A reply still held by rippling is not delivered by the approval: the batch reopens the chat when it releases it.
	var rippleHeld int64
	db.Clauses(dbresolver.Write).Table("rippling_held_replies").
		Where("chatmsgid = ? AND status <> 'released'", msgID).Count(&rippleHeld)

	var chatID uint64
	db.Clauses(dbresolver.Write).Table("chat_messages").Select("chatid").Where("id = ?", msgID).Scan(&chatID)
	if chatID > 0 && rippleHeld == 0 {
		if result := db.Table("chat_roster").Where("chatid = ? AND status = ?", chatID, utils.CHAT_STATUS_CLOSED).
			Update("status", utils.CHAT_STATUS_OFFLINE); result.Error != nil {
			stdlog.Printf("Failed to reopen closed chat roster for chat %d: %v", chatID, result.Error)
		}
	}

	if err := queue.QueueTask(queue.TaskPushNotifyChatMessage, map[string]interface{}{"message_id": msgID}); err != nil {
		stdlog.Printf("Failed to queue push for approved chat message %d: %v", msgID, err)
	}
}

// updateMessageCounts recalculates valid/invalid message counts for a chat room.
func updateMessageCounts(db *gorm.DB, chatID uint64) {
	type countRow struct {
		Valid int
		Count int64
	}

	var counts []countRow
	// Pin to the write host: callers invoke this immediately after UPDATEing
	// chat_messages.reviewrequired/reviewrejected on the source, and these recounted
	// totals are written back to chat_rooms. A lagging replica read would persist
	// stale valid/invalid counts that survive until the next approve/reject.
	db.Clauses(dbresolver.Write).Table("chat_messages").
		Select("CASE WHEN reviewrequired = 0 AND reviewrejected = 0 AND processingsuccessful = 1 THEN 1 ELSE 0 END AS valid, COUNT(*) AS count").
		Where("chatid = ?", chatID).
		Group("CASE WHEN reviewrequired = 0 AND reviewrejected = 0 AND processingsuccessful = 1 THEN 1 ELSE 0 END").
		Scan(&counts)

	var msgValid, msgInvalid int64
	for _, c := range counts {
		if c.Valid == 1 {
			msgValid = c.Count
		} else {
			msgInvalid = c.Count
		}
	}

	// For Mod2Mod chats, force msginvalid to 0
	var chattype string
	db.Table("chat_rooms").Select("chattype").Where("id = ?", chatID).Scan(&chattype)
	if chattype == "Mod2Mod" {
		msgInvalid = 0
	}

	db.Table("chat_rooms").Where("id = ?", chatID).
		Updates(map[string]interface{}{"msgvalid": msgValid, "msginvalid": msgInvalid, "latestmessage": time.Now()})
}

func approveChatMessage(c *fiber.Ctx, db *gorm.DB, myid uint64, msgID uint64, approveAllFuture bool) error {
	msg := fetchReviewMessage(db, msgID)
	if msg == nil {
		return fiber.NewError(fiber.StatusNotFound, "Message not found or not requiring review")
	}

	if checkHoldConflict(msg, myid) {
		return fiber.NewError(fiber.StatusConflict, "Message is held by another moderator")
	}

	// Approve the message
	// Converted together with its
	// identical twin in autoApproveModmails (7631a317a13b).
	if result := db.Table("chat_messages").Where("id = ?", msgID).
		Updates(map[string]interface{}{"reviewrequired": gorm.Expr("0"), "reviewedby": myid}); result.Error != nil {
		// Nothing below may run: the approval log row is what tells the mailer the reply was approved.
		stdlog.Printf("Failed to approve chat message %d: %v", msgID, result.Error)
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to approve message")
	}

	// A reply that waited for its sender's answer (the car seat question) and was then held for review has its question
	// hidden from the poster. It is shown with the reply.
	revealQuestionOfApprovedReply(db, msgID)

	// Log the approve action
	// Converted together with its
	// identical twin in rejectChatMessage (b8fc832d50a0): a half-converted
	// pair renumbers the survivor's site ID, so gate (h) refuses the split
	// state.
	// The batch chat mailer reads this row, by this exact text, to mail a reply approved after its look-back window
	// (ChatNotificationService::getUnmailedMessages). Change the text there too.
	db.Table("logs").Create(map[string]interface{}{
		"timestamp": gorm.Expr("NOW()"),
		"type":      log.LOG_TYPE_CHAT,
		"subtype":   log.LOG_SUBTYPE_APPROVED,
		"user":      msg.Userid,
		"byuser":    myid,
		"text":      fmt.Sprintf("Chat message %d approved", msgID),
	})

	// Auto-approve any ModMail messages after this one in the same chat
	autoApproveModmails(db, myid, msg.Chatid, msgID)

	// Update message counts
	updateMessageCounts(db, msg.Chatid)

	// Remove hold if it exists
	// Converted together with its
	// identical twins in rejectChatMessage (030c4c489394) and
	// releaseChatMessage (91271beda4fa): a half-converted group renumbers the
	// survivors' site IDs, so gate (h) refuses the split state.
	db.Table("chat_messages_held").Where("msgid = ?", msgID).Delete(nil)

	deliverApproved(db, msgID)

	// Whitelist the message text so similar messages aren't flagged again
	//.
	if msg.Message != "" {
		db.Table("spam_whitelist_subjects").Clauses(clause.Insert{Modifier: "IGNORE"}).Create(map[string]interface{}{
			"subject": msg.Message,
			"comment": gorm.Expr("'Marked as not spam'"),
		})
	}

	if approveAllFuture {
		// Set user's chatmodstatus to Unmoderated
		// Golden sets a literal
		// 'Unmoderated', so it goes through gorm.Expr rather than as a bind,
		// which would have rendered "chatmodstatus = ?".
		db.Table("users").Where("id = ?", msg.Userid).Update("chatmodstatus", gorm.Expr("'Unmoderated'"))
	}

	return c.JSON(fiber.Map{"ret": 0, "status": "Success"})
}

func rejectChatMessage(c *fiber.Ctx, db *gorm.DB, myid uint64, msgID uint64) error {
	msg := fetchReviewMessage(db, msgID)
	if msg == nil {
		return fiber.NewError(fiber.StatusNotFound, "Message not found or not requiring review")
	}

	// Reject is as destructive as Approve, so it gets the same hold check - it was
	// missing here, letting a mod reject a message another mod was reviewing.
	if checkHoldConflict(msg, myid) {
		return fiber.NewError(fiber.StatusConflict, "Message is held by another moderator")
	}

	// Reject the message
	// Converted together with its
	// identical twin below for the duplicate-message flood path (29b68b1db029):
	// a half-converted pair renumbers the survivor's site ID, so gate (h)
	// refuses the split state.
	if result := db.Table("chat_messages").Where("id = ?", msgID).
		Updates(map[string]interface{}{"reviewrequired": gorm.Expr("0"), "reviewedby": myid, "reviewrejected": gorm.Expr("1")}); result.Error != nil {
		// Nothing below may run: the message is still waiting for review, so it is not logged as rejected.
		stdlog.Printf("Failed to reject chat message %d: %v", msgID, result.Error)
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to reject message")
	}

	// Log the reject action
	// Converted together with its
	// identical twin in approveChatMessage (ef470baa050b).
	db.Table("logs").Create(map[string]interface{}{
		"timestamp": gorm.Expr("NOW()"),
		"type":      log.LOG_TYPE_CHAT,
		"subtype":   log.LOG_SUBTYPE_REJECTED,
		"user":      msg.Userid,
		"byuser":    myid,
		"text":      fmt.Sprintf("Chat message %d rejected", msgID),
	})

	// Auto-approve any ModMail messages after this one
	autoApproveModmails(db, myid, msg.Chatid, msgID)

	// Find and reject all identical pending messages from the same sender in the last 24 hours (spam
	// flood prevention). Another member's identical text is not a repeat and stays pending.
	// Only a message with text has an identity to match on: an image-only message has empty text, which
	// every other image-only message shares. A twin another moderator is holding is theirs to decide, so
	// it is left pending and held, and so is a twin outside the queue this moderator may act on.
	type dupMsg struct {
		ID     uint64
		Chatid uint64
		Userid uint64
	}
	var dups []dupMsg
	if msg.Message != "" {
		cutoff := time.Now().Add(-24 * time.Hour).Format("2006-01-02 15:04:05")
		db.Table("chat_messages").Select("id, chatid, userid").
			Where("date >= ? AND reviewrequired = 1 AND message = ? AND userid = ? AND id != ?", cutoff, msg.Message, msg.Userid, msgID).
			Where("id NOT IN (SELECT msgid FROM chat_messages_held WHERE userid != ?)", myid).
			Scan(&dups)
	}

	// Track affected chat IDs for count updates
	affectedChats := map[uint64]bool{msg.Chatid: true}

	for _, dup := range dups {
		if moderationAccess(db, myid, dup.ID, "Reject") != 0 {
			continue
		}

		// Converted together with its
		// identical twin above (09878cd3c660).
		db.Table("chat_messages").Where("id = ?", dup.ID).
			Updates(map[string]interface{}{"reviewrequired": gorm.Expr("0"), "reviewedby": myid, "reviewrejected": gorm.Expr("1")})
		db.Table("chat_messages_held").Where("msgid = ?", dup.ID).Delete(nil)
		db.Table("logs").Create(map[string]interface{}{
			"timestamp": gorm.Expr("NOW()"),
			"type":      log.LOG_TYPE_CHAT,
			"subtype":   log.LOG_SUBTYPE_REJECTED,
			"user":      dup.Userid,
			"byuser":    myid,
			"text":      fmt.Sprintf("Chat message %d rejected as a duplicate of %d", dup.ID, msgID),
		})
		affectedChats[dup.Chatid] = true
	}

	// Update message counts for all affected chats
	for chatID := range affectedChats {
		updateMessageCounts(db, chatID)
	}

	// Remove hold if it exists
	// Converted together with its
	// identical twins in approveChatMessage (2e5a6f9c7077) and
	// releaseChatMessage (91271beda4fa).
	db.Table("chat_messages_held").Where("msgid = ?", msgID).Delete(nil)

	return c.JSON(fiber.Map{"ret": 0, "status": "Success"})
}

func holdChatMessage(c *fiber.Ctx, db *gorm.DB, myid uint64, msgID uint64) error {
	// Verify the message exists and requires review
	var reviewRequired int
	db.Table("chat_messages").Select("reviewrequired").Where("id = ?", msgID).Scan(&reviewRequired)
	if reviewRequired != 1 {
		return fiber.NewError(fiber.StatusNotFound, "Message not found or not requiring review")
	}

	// A hold is an exclusive claim, so don't let one mod take another's. REPLACE
	// INTO used to overwrite the holder silently, which meant a stale screen could
	// steal a hold rather than being told about it. Release is the deliberate way
	// to break someone else's hold.
	var currentHolder uint64
	db.Table("chat_messages_held").Select("userid").Where("msgid = ?", msgID).Scan(&currentHolder)
	if currentHolder != 0 && currentHolder != myid {
		return fiber.NewError(fiber.StatusConflict, "Message is held by another moderator")
	}

	// REPLACE INTO handles re-holding your own hold, which is a harmless no-op.
	db.Table("chat_messages_held").Clauses(clause.Insert{Modifier: "REPLACE"}).
		Create(map[string]interface{}{"msgid": msgID, "userid": myid})

	return c.JSON(fiber.Map{"ret": 0, "status": "Success"})
}

func releaseChatMessage(c *fiber.Ctx, db *gorm.DB, myid uint64, msgID uint64) error {
	// Delete the hold record
	// Converted together with its
	// identical twins in approveChatMessage (2e5a6f9c7077) and
	// rejectChatMessage (030c4c489394).
	db.Table("chat_messages_held").Where("msgid = ?", msgID).Delete(nil)

	return c.JSON(fiber.Map{"ret": 0, "status": "Success"})
}

// Email regex pattern for detecting email addresses in chat messages.
var emailRegexp = regexp.MustCompile(`[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}`)

// URL regex pattern for detecting URLs in chat messages.
var urlRegexp = regexp.MustCompile(`(?i)\b(?:(?:https?):(?:/{1,3}|[a-z0-9%])|www\d{0,3}[.]|[a-z0-9.\-]+[.][a-z]{2,4}/)(?:[^\s()<>]+|\((?:[^\s()<>]+|(?:\([^\s()<>]+\)))*\))+`)

// Freegle-related domains excluded from email spam checks.
var freegleDomains = []string{"ilovefreegle.org", "trashnothing", "yahoogroups"}

// enrichReviewReason re-checks message content when reportreason is 'Spam' to provide
// a more specific reason (Money, Email, Link, etc.), matching V1 PHP behaviour.
func enrichReviewReason(db *gorm.DB, message string, reportreason *string) string {
	if reportreason == nil {
		return ""
	}
	reason := *reportreason
	if reason != "Spam" {
		return reason
	}

	// Spammer trick: encoded dot in URLs.
	msg := strings.ReplaceAll(message, "&#12290;", ".")

	if len(msg) == 0 {
		return reason
	}

	// Step 1: Check concern_keywords with literal/regex match modes.
	//
	// Mirror PHP ContentCheckService::checkConcernKeywords filters:
	//   - scope='global' only (per-group worry words are scoped to a specific
	//     group_id and must not match chat messages from other groups; chat
	//     messages have no group context here, so per-group keywords are
	//     dropped entirely)
	//   - category != 'allowed' (allowed-category place names like 'road' /
	//     'Butt Road' / 'Cock Lane' are tracked for context, not flagging)
	//
	// Without these filters, every chat message containing common place-name
	// or per-group worry tokens (e.g. 'road', 'donate', 'charity') was
	// labelled "Known spam keyword" in MT chat review even when the original
	// flag came from a URL or other content check.
	type spamWord struct {
		Word    string  `gorm:"column:word"`
		Type    string  `gorm:"column:type"`
		Action  string  `gorm:"column:action"`
		Exclude *string `gorm:"column:exclude"`
	}
	var keywords []spamWord
	db.Table("concern_keywords").
		Select("keyword AS word, match_mode AS type, action, exclude").
		Where("match_mode IN ('literal', 'regex') AND action IN ('block', 'flag') AND scope = 'global' AND category != 'allowed' AND LENGTH(TRIM(keyword)) > 0").
		Scan(&keywords)

	for _, kw := range keywords {
		word := strings.TrimSpace(kw.Word)
		if len(word) == 0 {
			continue
		}
		pattern := `(?i)\b` + regexp.QuoteMeta(word) + `\b`
		re, err := regexp.Compile(pattern)
		if err != nil {
			continue
		}
		if re.MatchString(msg) {
			if kw.Exclude != nil && *kw.Exclude != "" {
				exRe, exErr := regexp.Compile(`(?i)` + *kw.Exclude)
				if exErr == nil && exRe.MatchString(msg) {
					continue
				}
			}
			return "Known spam keyword"
		}
	}

	// Step 2: checkReview-style pattern checks (matching PHP Spam::checkReview order).

	// Script tags.
	if strings.Contains(strings.ToLower(msg), "<script") {
		return "Script"
	}

	// URL removed marker.
	if strings.Contains(msg, "(URL removed)") {
		return "Link"
	}

	// URLs — check against whitelisted domains.
	urls := urlRegexp.FindAllString(msg, -1)
	if len(urls) > 0 {
		var whitelist []string
		db.Table("spam_whitelist_links").
			Select("domain").
			Where("count >= 3 AND LENGTH(domain) > 5 AND domain NOT LIKE '%linkedin%' AND domain NOT LIKE '%goo.gl%' AND domain NOT LIKE '%bit.ly%' AND domain NOT LIKE '%tinyurl%'").
			Scan(&whitelist)

		untrustedCount := 0
		for _, u := range urls {
			// Strip protocol.
			stripped := u
			if idx := strings.Index(u, "://"); idx >= 0 {
				stripped = u[idx+3:]
			}
			trusted := false
			for _, domain := range whitelist {
				if strings.HasPrefix(strings.ToLower(stripped), strings.ToLower(domain)) {
					trusted = true
					break
				}
			}
			if !trusted {
				untrustedCount++
			}
		}
		if untrustedCount > 0 {
			return "Link"
		}
	}

	// Money symbols.
	if strings.ContainsAny(msg, "$£") || strings.Contains(msg, "(a)") {
		return "Money"
	}

	// Email addresses (excluding Freegle-related domains).
	emails := emailRegexp.FindAllString(msg, -1)
	for _, email := range emails {
		emailLower := strings.ToLower(email)

		// Exclude noreply@ on our domain.
		if strings.HasPrefix(emailLower, "noreply@") && strings.Contains(emailLower, "ilovefreegle.org") {
			continue
		}

		excluded := false
		for _, domain := range freegleDomains {
			if strings.Contains(emailLower, domain) {
				excluded = true
				break
			}
		}
		if !excluded {
			return "Email"
		}
	}

	return reason
}

func redactChatMessage(c *fiber.Ctx, db *gorm.DB, myid uint64, msgID uint64) error {
	msg := fetchReviewMessage(db, msgID)
	if msg == nil {
		return fiber.NewError(fiber.StatusNotFound, "Message not found or not requiring review")
	}

	if checkHoldConflict(msg, myid) {
		return fiber.NewError(fiber.StatusConflict, "Message is held by another moderator")
	}

	// Replace email addresses with placeholder
	cleaned := emailRegexp.ReplaceAllString(msg.Message, "(email removed)")

	if cleaned != msg.Message {
		db.Table("chat_messages").Where("id = ?", msgID).Update("message", cleaned)
	}

	return c.JSON(fiber.Map{"ret": 0, "status": "Success"})
}
