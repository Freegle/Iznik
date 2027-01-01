package chat

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	stdlog "log"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/freegle/iznik-server-go/auth"
	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/firstreply"
	"github.com/freegle/iznik-server-go/lockdown"
	"github.com/freegle/iznik-server-go/message"
	"github.com/freegle/iznik-server-go/modmessaging"
	"github.com/freegle/iznik-server-go/queue"
	"github.com/freegle/iznik-server-go/user"
	"github.com/freegle/iznik-server-go/utils"
	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/plugin/dbresolver"
)

const chatActiveLimitMT = 365

type Tabler interface {
	TableName() string
}

type ChatRoomListEntry struct {
	ID            uint64     `json:"id" gorm:"primary_key"`
	Chattype      string     `json:"chattype"`
	Groupid       uint64     `json:"groupid"`
	User1         uint64     `json:"user1"`
	User2         uint64     `json:"user2"`
	Otheruid      uint64     `json:"otheruid"`
	Otherdeleted  *time.Time `json:"-"`
	Supporter     bool       `json:"supporter"`
	Icon          string     `json:"icon"`
	Lastdate      *time.Time `json:"lastdate"`
	Lastmsg       uint64     `json:"lastmsg"`
	Lastmsgseen   uint64     `json:"lastmsgseen"`
	Lasttype      *time.Time `json:"lasttype"`
	Name          string     `json:"name"`
	Nameshort     string     `json:"-"`
	Namefull      string     `json:"-"`
	Firstname     string     `json:"-"`
	Lastname      string     `json:"-"`
	Fullname      string     `json:"-"`
	Replyexpected uint64     `json:"replyexpected"`
	// Systemchat marks a chat with the Freegle account rather than with a person.
	// The client uses it to show a different header: most of what Freegle says is
	// not a conversation, so rating, blocking or reporting it is nonsense, and
	// "this is automated" belongs there once instead of on every message.
	Systemchat     bool            `json:"systemchat,omitempty" gorm:"-"`
	Snippet        string          `json:"snippet"`
	Unseen         uint64          `json:"unseen"`
	Chatmsg        string          `json:"-"`
	Chatmsgtype    string          `json:"-"`
	Refmsgtype     string          `json:"-"`
	Hasmessages    bool            `json:"-" gorm:"column:hasmessages"`
	Hasvisiblemsg  bool            `json:"-" gorm:"column:hasvisiblemsg"`
	Gimageid       uint64          `json:"-"`
	U1imageid      uint64          `json:"-"`
	U2imageid      uint64          `json:"-"`
	U1imageurl     string          `json:"-"`
	U2imageurl     string          `json:"-"`
	U1externaluid  string          `json:"-"`
	U2externaluid  string          `json:"-"`
	U1externalmods json.RawMessage `json:"-"`
	U2externalmods json.RawMessage `json:"-"`
	U1archived     int             `json:"-"`
	U2archived     int             `json:"-"`
	U1useprofile   bool            `json:"-"`
	U2useprofile   bool            `json:"-"`
	Status         string          `json:"status"`

	Search bool `json:"search,omitempty" gorm:"column:search"`
}

// buildUserIcon builds a profile image URL using the same logic as user.ProfileSetPath,
// ensuring chat listing icons match user profile fetch results.
//
// Chat icon rules:
//
//	User2Mod, mod viewing:  icon = member's profile (the user who contacted the group)
//	User2Mod, user viewing: icon = group logo
//	User2User:              icon = other user's profile
//
// The image data MUST come from the latest users_images row (ORDER BY id DESC
// LIMIT 1) to match GetProfileRecord(). Using an arbitrary row causes avatar
// mismatch between the chat list icon and the chat header/user profile (#281).
func buildUserIcon(imageid uint64, imageurl string, externaluid string, externalmods json.RawMessage, archived int) string {
	var profile user.UserProfile
	user.ProfileSetPath(imageid, imageurl, externaluid, externalmods, archived, &profile)
	if profile.Paththumb != "" {
		return profile.Paththumb
	}
	return "https://" + os.Getenv("IMAGE_DOMAIN") + "/defaultprofile.png"
}

func (ChatRoom) TableName() string {
	return "chat_rooms"
}

type ChatRoom struct {
	ID       uint64 `json:"id" gorm:"primary_key"`
	Chattype string `json:"chattype"`
	User1    uint64 `json:"user1"`
	User2    uint64 `json:"user2"`
	// Read only: a User2User room has no community, and a Create through this struct must leave the column NULL.
	Groupid uint64 `json:"-" gorm:"column:groupid;->"`
}

// parseChattypes extracts chattypes from query parameters.
// Handles array format (?chattypes[]=X&chattypes[]=Y) and single value. Only known chat types are
// kept, each once, because every one adds arms to the list query.
func parseChattypes(c *fiber.Ctx) []string {
	var raw []string

	// Try array format first (chattypes[]=X&chattypes[]=Y)
	vals := c.Context().QueryArgs().PeekMulti("chattypes[]")
	if len(vals) > 0 {
		for _, v := range vals {
			raw = append(raw, string(v))
		}
	} else if ct := c.Query("chattypes", ""); ct != "" {
		// Single value or comma-separated
		raw = strings.Split(ct, ",")
	} else {
		return []string{utils.CHAT_TYPE_USER2USER, utils.CHAT_TYPE_USER2MOD}
	}

	return knownChattypes(raw)
}

func knownChattypes(raw []string) []string {
	result := []string{}
	for _, v := range raw {
		switch v {
		case utils.CHAT_TYPE_USER2USER, utils.CHAT_TYPE_USER2MOD, utils.CHAT_TYPE_MOD2MOD, utils.CHAT_TYPE_GROUP:
			if !slices.Contains(result, v) {
				result = append(result, v)
			}
		}
	}

	return result
}

// =============================================================================
// GET handlers
// =============================================================================

func ListForUser(c *fiber.Ctx) error {
	myid := user.WhoAmI(c)

	if myid == 0 {
		return fiber.NewError(fiber.StatusUnauthorized, "Not logged in")
	}

	chattypes := parseChattypes(c)

	since := c.Query("since")

	// Default lookback: the chats with the volunteers have the longer window, and a chat between members has
	// CHAT_ACTIVE_LIMIT days whichever types are asked for, as the website asks for both together.
	start := time.Now().AddDate(0, 0, -chatActiveLimitMT).Format("2006-01-02")
	u2uStart := time.Now().AddDate(0, 0, -utils.CHAT_ACTIVE_LIMIT).Format("2006-01-02")
	if since != "" {
		t, err := time.Parse(time.RFC3339, since)
		if err == nil {
			start = t.Format("2006-01-02")
			u2uStart = start
		}
		// Invalid since: leave start at default (avoids empty-string TIMESTAMP bug)
	}

	search := c.Query("search")
	keepChatStr := c.Query("keepChat", "")
	keepChat := uint64(0)
	includeClosed := c.QueryBool("includeClosed", false)

	if keepChatStr != "" {
		keepChat, _ = strconv.ParseUint(keepChatStr, 10, 64)
	}

	r := listChats(myid, chattypes, start, u2uStart, search, 0, keepChat, includeClosed, true)

	if len(r) == 0 {
		// Force [] rather than null to be returned.
		return c.JSON(make([]string, 0))
	} else {
		return c.JSON(r)
	}
}

// ListForUserMT handles GET /chat/rooms for moderator chat listing.
// Returns the same data as ListForUser but wrapped in {"chatrooms": [...]} for ModTools client compatibility.
func ListForUserMT(c *fiber.Ctx) error {
	myid := user.WhoAmI(c)

	if myid == 0 {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"ret": 1, "status": "Not logged in"})
	}

	chattypes := parseChattypes(c)

	since := c.Query("since")

	var start string

	start = time.Now().AddDate(0, 0, -chatActiveLimitMT).Format("2006-01-02")
	if since != "" {
		t, err := time.Parse(time.RFC3339, since)
		if err == nil {
			start = t.Format("2006-01-02")
		}
		// Invalid since: leave start at default (avoids empty-string TIMESTAMP bug)
	}

	search := c.Query("search")

	r := listChats(myid, chattypes, start, start, search, 0, 0, false, false)
	if r == nil {
		r = []ChatRoomListEntry{}
	}

	return c.JSON(fiber.Map{"ret": 0, "status": "Success", "chatrooms": r})
}

func GetChat(c *fiber.Ctx) error {
	// convert id to uint64
	id, err := strconv.ParseUint(c.Params("id"), 10, 64)

	if err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "Invalid chat id")
	}

	myid := user.WhoAmI(c)

	if myid == 0 {
		return fiber.NewError(fiber.StatusUnauthorized, "Not logged in")
	}

	chat, err2 := GetChatRoom(id, myid)

	if !err2 {
		return c.JSON(chat)
	}

	return fiber.NewError(fiber.StatusNotFound, "Chat not found")
}

func GetChatRoom(id uint64, myid uint64) (ChatRoomListEntry, bool) {
	// Include empty (and maybe closed) chats if we're getting a specific chat.
	// Pass all chat types so any type of chat can be fetched.
	chats := listChats(myid, []string{utils.CHAT_TYPE_USER2USER, utils.CHAT_TYPE_USER2MOD, utils.CHAT_TYPE_MOD2MOD}, "2009-09-11", "2009-09-11", "", id, id, true, false)

	if len(chats) > 0 {
		return chats[0], false
	}

	// listChats only returns chats where the user is a direct participant
	// (or a moderator for User2Mod chats). Moderators may also need to view
	// User2User chats in their groups (for chat review, support, etc.).
	// Fall back to a direct lookup with permission check via canSeeChatRoom,
	// then fetch enriched data by running listChats as a participant.
	db := database.DBConn

	type roomBasic struct {
		ID       uint64 `gorm:"column:id"`
		User1    uint64 `gorm:"column:user1"`
		User2    uint64 `gorm:"column:user2"`
		Groupid  uint64 `gorm:"column:groupid"`
		Chattype string `gorm:"column:chattype"`
	}
	var room roomBasic
	db.Table("chat_rooms").Select("id, user1, user2, COALESCE(groupid, 0) AS groupid, chattype").Where("id = ?", id).Scan(&room)

	if room.ID == 0 {
		var chat ChatRoomListEntry
		return chat, true
	}

	if !canSeeChatRoom(myid, room.User1, room.User2, room.Groupid) {
		var chat ChatRoomListEntry
		return chat, true
	}

	// Fetch enriched data by running listChats as one of the participants.
	// Use user1 (or user2 if user1 is 0, e.g. User2Mod where user2 is the group).
	participant := room.User1
	if participant == 0 {
		participant = room.User2
	}
	chats = listChats(participant, []string{room.Chattype}, "2009-09-11", "2009-09-11", "", id, id, true, false)
	if len(chats) > 0 {
		return chats[0], false
	}

	var chat ChatRoomListEntry
	return chat, true
}

// GetChatRoomsMT handles GET /chatrooms for moderator operations.
// Only supports count mode. Single-chat fetch uses GET /chat/:id.
//
// @Summary Get chatroom unseen count for moderator
// @Tags chat
// @Produce json
// @Param count query boolean false "Return unseen count only"
// @Param chattypes query string false "Chat types"
// @Success 200 {object} map[string]interface{}
// @Router /api/chatrooms [get]
func GetChatRoomsMT(c *fiber.Ctx) error {
	myid := user.WhoAmI(c)
	if myid == 0 {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"ret": 1, "status": "Not logged in"})
	}

	countMode := c.QueryBool("count", false)
	chattypes := parseChattypes(c)

	if countMode {
		return countUnseenMT(c, myid, chattypes)
	}

	// the old frontend calls GET /chatrooms?id=X to fetch a single chat.
	chatID := c.QueryInt("id", 0)
	if chatID > 0 {
		chat, notFound := GetChatRoom(uint64(chatID), myid)
		if notFound {
			return fiber.NewError(fiber.StatusNotFound, "Chat not found")
		}
		return c.JSON(chat)
	}

	// Listing is handled by ListForUserMT via /chat/rooms.
	// Single-chat fetch uses GET /chat/:id.
	return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"ret": 3, "status": "Use GET /chat/:id for single chat, or /chat/rooms for listing"})
}

// =============================================================================
// PUT handler
// =============================================================================

type PutChatRoomRequest struct {
	Userid       uint64 `json:"userid"`
	Groupid      uint64 `json:"groupid"`
	Chattype     string `json:"chattype"`
	UpdateRoster *bool  `json:"updateRoster"`
}

// PutChatRoom handles PUT /chat/rooms - open/create a User2User chat with another user.
//
// @Summary Open or create a chat room with another user
// @Tags chat
// @Accept json
// @Produce json
// @Param body body PutChatRoomRequest true "User to chat with"
// @Success 200 {object} map[string]interface{}
// @Failure 400 {object} fiber.Error
// @Failure 401 {object} fiber.Error
// @Router /api/chat/rooms [put]
func PutChatRoom(c *fiber.Ctx) error {
	myid := user.WhoAmI(c)
	if myid == 0 {
		return fiber.NewError(fiber.StatusUnauthorized, "Not logged in")
	}

	var req PutChatRoomRequest
	if err := c.BodyParser(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "Invalid request body")
	}

	// Determine chat type — default to User2User.
	chattype := utils.CHAT_TYPE_USER2USER
	if req.Chattype == utils.CHAT_TYPE_USER2MOD {
		chattype = utils.CHAT_TYPE_USER2MOD
	}

	if chattype == utils.CHAT_TYPE_USER2USER {
		if req.Userid == 0 {
			return fiber.NewError(fiber.StatusBadRequest, "userid is required")
		}
		if req.Userid == myid {
			return fiber.NewError(fiber.StatusBadRequest, "Cannot create a chat with yourself")
		}
	} else if chattype == utils.CHAT_TYPE_USER2MOD {
		if req.Groupid == 0 {
			return fiber.NewError(fiber.StatusBadRequest, "groupid is required for User2Mod")
		}
	}

	db := database.DBConn
	now := time.Now()

	if chattype == utils.CHAT_TYPE_USER2MOD {
		// Determine the target user for this User2Mod chat.
		// If a moderator provides userid, they want to open the MEMBER's existing
		// chat (e.g. from ModTools Feedback page). Non-mods always get their own chat.
		chatUserID := myid
		modOpeningMembersChat := req.Userid > 0 && req.Userid != myid && auth.IsModOfGroup(myid, req.Groupid)
		if modOpeningMembersChat {
			chatUserID = req.Userid
		}

		// Find or create a chat between the target user and the group's mods.
		var existingID uint64
		db.Table("chat_rooms").Select("id").Where("user1 = ? AND chattype = ? AND groupid = ?",
			chatUserID, utils.CHAT_TYPE_USER2MOD, req.Groupid).Limit(1).Scan(&existingID)

		if existingID > 0 {
			ensureRosterRow(db, existingID, chatUserID)
			return c.JSON(fiber.Map{"ret": 0, "status": "Success", "id": existingID})
		}

		// A TrashNothing member can be contacted only through a membership of this
		// community they chose (see modmessaging.ModsMayContact), so no new chat is started
		// with anyone else. ModTools hides the Chat button for them where it can.
		if modOpeningMembersChat && !modmessaging.MayContact(db, myid, req.Userid, req.Groupid) {
			return fiber.NewError(fiber.StatusForbidden, "This member didn't choose this community, so they can't be contacted")
		}

		// Opening a brand new User2Mod room to a member is a moderator starting a
		// message to them, exactly like the "Leave Member" mod-mail gated in
		// membership.go (plan section 11.9, added after review). While "mods" is held,
		// refuse it for anyone who isn't Support or Admin. A room the member already
		// started or wrote in is unaffected - it was returned by the existingID check
		// above, before this runs; only modOpeningMembersChat's own room, and a
		// member opening their own chat, never gate here.
		if modOpeningMembersChat {
			if lockdown.GateMod(c, myid) {
				return nil
			}
		}

		// Create new User2Mod chat.
		res := gorm.WithResult()
		tx := db.Table("chat_rooms").Clauses(res, clause.OnConflict{
			DoUpdates: clause.Set{
				{Column: clause.Column{Name: "id"}, Value: gorm.Expr("LAST_INSERT_ID(id)")},
				{Column: clause.Column{Name: "latestmessage"}, Value: clause.Column{Table: "excluded", Name: "latestmessage"}},
			},
		}).Create(map[string]interface{}{
			"user1": chatUserID, "chattype": utils.CHAT_TYPE_USER2MOD, "groupid": req.Groupid, "latestmessage": now,
		})
		if tx.Error != nil {
			return fiber.NewError(fiber.StatusInternalServerError, "Failed to create chat room")
		}
		var lastID int64
		if res.Result != nil {
			lastID, _ = res.Result.LastInsertId()
		}
		if lastID == 0 {
			return fiber.NewError(fiber.StatusInternalServerError, "Failed to create chat room")
		}

		chatID := uint64(lastID)

		// Create roster entry for the chat owner.
		// Converted together with its
		// two identical twins below (e611588b2309, 60aa69c60334): a
		// half-converted group renumbers the survivors' site IDs, so gate (h)
		// refuses the split state.
		db.Table("chat_roster").Clauses(clause.OnConflict{
			DoUpdates: clause.Set{
				{Column: clause.Column{Name: "date"}, Value: clause.Column{Table: "excluded", Name: "date"}},
			},
		}).Create(map[string]interface{}{
			"chatid": chatID, "userid": chatUserID, "status": utils.CHAT_STATUS_ONLINE, "date": now,
		})

		// add ALL group moderators to the roster so they get notifications.
		var modIDs []uint64
		db.Table("memberships").Where("groupid = ? AND role IN (?, ?) AND collection = ?",
			req.Groupid, utils.ROLE_OWNER, utils.ROLE_MODERATOR, utils.COLLECTION_APPROVED).Pluck("userid", &modIDs)
		for _, modID := range modIDs {
			db.Table("chat_roster").Clauses(clause.Insert{Modifier: "IGNORE"}).Create(map[string]interface{}{
				"chatid": chatID, "userid": modID, "status": utils.CHAT_STATUS_ONLINE, "date": now,
			})
		}

		return c.JSON(fiber.Map{"ret": 0, "status": "Success", "id": chatID})
	}

	// User2User flow below.

	// Check for existing chat first (covers both user orderings).
	var existingID uint64
	db.Table("chat_rooms").Select("id").Where("((user1 = ? AND user2 = ?) OR (user1 = ? AND user2 = ?)) AND chattype = ?",
		myid, req.Userid, req.Userid, myid, utils.CHAT_TYPE_USER2USER).Limit(1).Scan(&existingID)

	if existingID > 0 {
		// Opening a chat puts the opener back on its roster if an old merge left them without a row.
		ensureRosterRow(db, existingID, myid)

		if req.UpdateRoster != nil && *req.UpdateRoster {
			// Converted together with
			// its identical twin below (a29c37823e28): a half-converted pair
			// renumbers the survivor's site ID, so gate (h) refuses the split
			// state.
			db.Table("chat_roster").Where("chatid = ? AND userid = ?", existingID, myid).
				Update("status", utils.CHAT_STATUS_ONLINE)
		}
		return c.JSON(fiber.Map{"ret": 0, "status": "Success", "id": existingID})
	}

	// Use INSERT ... ON DUPLICATE KEY UPDATE to handle concurrent creation atomically.
	// The unique key (user1, user2, chattype) ensures only one row exists;
	// LAST_INSERT_ID(id) returns the existing row's ID on conflict.
	//
	// Use the underlying sql.DB to get LastInsertId() directly from the MySQL protocol
	// response — never issue a separate SELECT LAST_INSERT_ID() as it's unsafe under
	// parallel load (GORM's connection pool may assign a different connection).
	var chatID uint64
	res := gorm.WithResult()
	tx := db.Table("chat_rooms").Clauses(res, clause.OnConflict{
		DoUpdates: clause.Set{
			{Column: clause.Column{Name: "id"}, Value: gorm.Expr("LAST_INSERT_ID(id)")},
			{Column: clause.Column{Name: "latestmessage"}, Value: clause.Column{Table: "excluded", Name: "latestmessage"}},
		},
	}).Create(map[string]interface{}{
		"user1": myid, "user2": req.Userid, "chattype": utils.CHAT_TYPE_USER2USER, "latestmessage": now,
	})
	if tx.Error != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to create chat room")
	}
	if res.Result != nil {
		if lastID, idErr := res.Result.LastInsertId(); idErr == nil && lastID > 0 {
			chatID = uint64(lastID)
		}
	}

	if chatID == 0 {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to create chat room")
	}

	// Create roster entries for both users.
	// Twin of afaa0e49a541 above.
	db.Table("chat_roster").Clauses(clause.OnConflict{
		DoUpdates: clause.Set{
			{Column: clause.Column{Name: "date"}, Value: clause.Column{Table: "excluded", Name: "date"}},
		},
	}).Create(map[string]interface{}{
		"chatid": chatID, "userid": myid, "status": utils.CHAT_STATUS_ONLINE, "date": now,
	})
	// Twin of afaa0e49a541 above.
	db.Table("chat_roster").Clauses(clause.OnConflict{
		DoUpdates: clause.Set{
			{Column: clause.Column{Name: "date"}, Value: clause.Column{Table: "excluded", Name: "date"}},
		},
	}).Create(map[string]interface{}{
		"chatid": chatID, "userid": req.Userid, "status": utils.CHAT_STATUS_ONLINE, "date": now,
	})

	// If updateRoster is true, unblock the chat for the current user after creation
	// (opening a chat unblocks it).
	if req.UpdateRoster != nil && *req.UpdateRoster {
		// Converted together with its
		// identical twin above (c3c151b4b7a5).
		db.Table("chat_roster").Where("chatid = ? AND userid = ?", chatID, myid).
			Update("status", utils.CHAT_STATUS_ONLINE)
	}

	return c.JSON(fiber.Map{"ret": 0, "status": "Success", "id": chatID})
}

// GetOrCreateUser2ModChat finds or creates a User2Mod chat room for a user on a group.
// Uses transaction + SELECT FOR UPDATE to prevent duplicate creation, matching V1
// ChatRoom::createUser2Mod(). The unique key (user1, user2, chattype) does NOT prevent
// User2Mod duplicates because user2 is NULL and MySQL treats NULLs as distinct in
// unique indexes. We must lock explicitly.
//
// ORM migration sites 65fde41159df (locked SELECT), 2451a0b54d63 (UPDATE),
// 69ed53a55edc (INSERT). db.Transaction() gives the same single-connection
// guarantee the previous db.DB().Begin()-based *sql.Tx had: under the
// read/write split, gorm.io/plugin/dbresolver's routing callbacks
// (switchSource/switchReplica/switchGuess) all no-op once
// db.Statement.ConnPool is already a transaction (see dbresolver's
// isTransaction check in callbacks.go), so every statement below - the
// locked SELECT, the UPDATE, and the INSERT - runs on the ONE connection
// Begin() opened, which is always the source/write host (Begin() itself is
// never routed to a replica). Verified empirically against two
// distinguishable real MySQL hosts, not just reasoned from source.
func GetOrCreateUser2ModChat(db *gorm.DB, userID uint64, groupID uint64) (uint64, error) {
	var chatID uint64

	err := db.Transaction(func(tx *gorm.DB) error {
		// Lock any existing row to close the timing window. Preserves the
		// original's exact corner-case behaviour of falling through to the
		// create branch below on ANY Scan failure, not just "no rows found" -
		// chatID stays 0 either way, and only chatID (not the Scan error) is
		// checked, same as the raw row.Scan(&chatID); err == nil && chatID > 0
		// condition this replaces.
		_ = tx.Table("chat_rooms").
			Clauses(clause.Locking{Strength: "UPDATE"}).
			Select("id").
			Where("user1 = ? AND groupid = ? AND chattype = ?", userID, groupID, utils.CHAT_TYPE_USER2MOD).
			Scan(&chatID)

		if chatID > 0 {
			// Existing chat found — just update latestmessage and return.
			return tx.Table("chat_rooms").Where("id = ?", chatID).Update("latestmessage", gorm.Expr("NOW()")).Error
		}

		// No existing chat — create one inside the same transaction.
		res := gorm.WithResult()
		if err := tx.Table("chat_rooms").Clauses(res).Create(map[string]interface{}{
			"user1": userID, "groupid": groupID, "chattype": utils.CHAT_TYPE_USER2MOD, "latestmessage": gorm.Expr("NOW()"),
		}).Error; err != nil {
			return fmt.Errorf("failed to insert chat room: %w", err)
		}

		lastID, err := res.Result.LastInsertId()
		if err != nil || lastID == 0 {
			return fmt.Errorf("failed to get last insert id: %w", err)
		}
		chatID = uint64(lastID)
		return nil
	})
	if err != nil {
		return 0, err
	}

	// Ensure the user and group mods are in the roster so that
	// chat notifications reach everyone.
	// Outside the
	// row-locked tx above (this runs on the plain db handle after tx.Commit/
	// Rollback) and its result is discarded - no id to read back, so the
	// row-lock entanglement above does not apply to this statement.
	// INSERT IGNORE -> clause.Insert{Modifier: "IGNORE"}, the wave 3
	// convention (never clause.OnConflict{DoNothing}, proven by the retired
	// ormharness's upsert_test.go, removed in d22ba1d6c).
	db.Table("chat_roster").Clauses(clause.Insert{Modifier: "IGNORE"}).Create(map[string]interface{}{"chatid": chatID, "userid": userID})

	var modUserIDs []uint64
	db.Table("memberships").Select("userid").Where("groupid = ? AND role IN (?, ?)", groupID, utils.ROLE_OWNER, utils.ROLE_MODERATOR).Scan(&modUserIDs)
	for _, modUID := range modUserIDs {
		// Same as
		// 1c2cfaaab39b above, once per mod; also outside the row-locked tx.
		db.Table("chat_roster").Clauses(clause.Insert{Modifier: "IGNORE"}).Create(map[string]interface{}{"chatid": chatID, "userid": modUID})
	}

	return chatID, nil
}

// GetOrCreateUser2UserChat finds or creates a User2User chat room between
// two users (either ordering). The unique key (user1, user2, chattype)
// makes INSERT ... ON DUPLICATE KEY UPDATE safe under concurrent requests:
// LAST_INSERT_ID(id) returns the existing row's ID on conflict so two
// callers always collapse to the same chat. Roster rows for both
// participants are seeded so notifications reach everyone.
func GetOrCreateUser2UserChat(db *gorm.DB, userA, userB uint64) (uint64, error) {
	if userA == 0 || userB == 0 || userA == userB {
		return 0, fmt.Errorf("invalid user pair: %d, %d", userA, userB)
	}

	// Check for existing chat first to avoid an INSERT roundtrip in the
	// hot path where the chat already exists.
	var chatID uint64
	db.Table("chat_rooms").Select("id").
		Where("((user1 = ? AND user2 = ?) OR (user1 = ? AND user2 = ?)) AND chattype = ?",
			userA, userB, userB, userA, utils.CHAT_TYPE_USER2USER).
		Limit(1).Scan(&chatID)

	if chatID == 0 {
		now := time.Now()
		res := gorm.WithResult()
		tx := db.Table("chat_rooms").Clauses(res, clause.OnConflict{
			DoUpdates: clause.Set{
				{Column: clause.Column{Name: "id"}, Value: gorm.Expr("LAST_INSERT_ID(id)")},
				{Column: clause.Column{Name: "latestmessage"}, Value: clause.Column{Table: "excluded", Name: "latestmessage"}},
			},
		}).Create(map[string]interface{}{
			"user1": userA, "user2": userB, "chattype": utils.CHAT_TYPE_USER2USER, "latestmessage": now,
		})
		if tx.Error != nil {
			return 0, fmt.Errorf("failed to insert chat room: %w", tx.Error)
		}
		if res.Result == nil {
			return 0, fmt.Errorf("failed to get last insert id: no result")
		}
		lastID, err := res.Result.LastInsertId()
		if err != nil || lastID == 0 {
			return 0, fmt.Errorf("failed to get last insert id: %w", err)
		}
		chatID = uint64(lastID)
	}

	// Seed roster entries for both participants so notifications fire.
	// Converted together with its
	// identical twin below (a70cf3624bdb).
	db.Table("chat_roster").Clauses(clause.Insert{Modifier: "IGNORE"}).Create(map[string]interface{}{
		"chatid": chatID, "userid": userA, "status": utils.CHAT_STATUS_ONLINE, "date": gorm.Expr("NOW()"),
	})
	// Twin of e71799673a73 above.
	db.Table("chat_roster").Clauses(clause.Insert{Modifier: "IGNORE"}).Create(map[string]interface{}{
		"chatid": chatID, "userid": userB, "status": utils.CHAT_STATUS_ONLINE, "date": gorm.Expr("NOW()"),
	})

	return chatID, nil
}

// CommonGroup is a group that both participants of a chat belong to.
type CommonGroup struct {
	ID          uint64 `json:"id"`
	Namedisplay string `json:"namedisplay"`
}

// GetCommonGroups handles GET /chat/{id}/commongroups - the groups the two
// participants of a chat have in common. The report flow uses this to decide
// whether to route a report to a community's moderators (a common group exists)
// or to the central spam team (none). Caller must be a participant.
func GetCommonGroups(c *fiber.Ctx) error {
	myid := user.WhoAmI(c)
	if myid == 0 {
		return fiber.NewError(fiber.StatusUnauthorized, "Not logged in")
	}

	id, err := strconv.ParseUint(c.Params("id"), 10, 64)
	if err != nil || id == 0 {
		return fiber.NewError(fiber.StatusBadRequest, "Invalid chat ID")
	}

	db := database.DBConn

	var room struct {
		ID    uint64
		User1 uint64
		User2 uint64
	}
	db.Table("chat_rooms").Select("id, user1, user2").Where("id = ?", id).Scan(&room)
	if room.ID == 0 {
		return fiber.NewError(fiber.StatusNotFound, "Chat not found")
	}
	if room.User1 != myid && room.User2 != myid {
		return fiber.NewError(fiber.StatusForbidden, "Not a member of this chat")
	}

	groups := []CommonGroup{}
	db.Table("`groups` g").
		Select("g.id, COALESCE(NULLIF(g.namefull, ''), g.nameshort) AS namedisplay").
		Joins("INNER JOIN memberships m1 ON m1.groupid = g.id AND m1.userid = ?", room.User1).
		Joins("INNER JOIN memberships m2 ON m2.groupid = g.id AND m2.userid = ?", room.User2).
		Order("namedisplay").
		Scan(&groups)

	return c.JSON(groups)
}

// =============================================================================
// POST handler (roster updates, nudge, typing, actions)
// =============================================================================

type ChatRoomPostRequest struct {
	ID          uint64 `json:"id"`
	Action      string `json:"action"`
	Status      string `json:"status"`
	Lastmsgseen uint64 `json:"lastmsgseen"`
	Allowback   bool   `json:"allowback"`
	Reason      string `json:"reason"`
	Comment     string `json:"comment"`
	Modtools    bool   `json:"modtools"`
}

type RosterEntry struct {
	Userid uint64 `json:"userid"`
	Status string `json:"status"`
}

// PostChatRoom handles POST /chatrooms - roster updates, nudge, typing actions
func PostChatRoom(c *fiber.Ctx) error {
	myid := user.WhoAmI(c)
	if myid == 0 {
		return fiber.NewError(fiber.StatusUnauthorized, "Not logged in")
	}

	var req ChatRoomPostRequest
	if err := c.BodyParser(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "Invalid request body")
	}

	db := database.DBConn

	switch req.Action {
	case "AllSeen":
		return handleAllSeen(c, db, myid, req.Modtools)
	case "Nudge":
		return handleNudge(c, db, myid, req.ID)
	case "Typing":
		return handleTyping(c, db, myid, req.ID)
	case "ReferToSupport":
		return handleReferToSupport(c, db, myid, req.ID, req.Reason)
	case "ReportNoGroup":
		return handleReportNoGroup(c, db, myid, req)
	default:
		if req.ID == 0 {
			return fiber.NewError(fiber.StatusBadRequest, "Chat ID required")
		}
		return handleRosterUpdate(c, db, myid, req)
	}
}

// =============================================================================
// Internal helpers
// =============================================================================

// listChats lists the chats of one user. start is the cutoff on a chat's latest message for the chats with the
// volunteers, and u2uStart the cutoff for a chat between two members.
func listChats(myid uint64, chattypes []string, start string, u2uStart string, search string, onlyChat uint64, keepChat uint64, includeClosed bool, memberOnly bool) []ChatRoomListEntry {
	var r []ChatRoomListEntry

	// V1 parity: unseen messages older than CHAT_ACTIVE_LIMIT days are excluded
	// from the count, regardless of the chat list's own start date (which may be
	// older for single-chat fetches or keepChat).
	unseenSince := time.Now().AddDate(0, 0, -utils.CHAT_ACTIVE_LIMIT).Format("2006-01-02")

	// The chats we can see are:
	// - a conversation that we have not closed
	// - active within the lookback period
	// - a specific chat which we have asked for which was closed or blocked, which we would otherwise exclude
	//
	// We build UNION branches dynamically based on the requested chat types.
	// For User2Mod: user is user1 (the member contacting the group)
	// For User2User: user is either user1 or user2
	// For Mod2Mod: user is a moderator of the group (joined via memberships)
	var chats []ChatRoomListEntry

	statusq := " "

	if !includeClosed {
		// Filter out closed and blocked chats.
		statusq = " AND (c1.status IS NULL OR (c1.status != '" + utils.CHAT_STATUS_CLOSED + "' AND c1.status != '" + utils.CHAT_STATUS_BLOCKED + "') "

		if keepChat > 0 {
			statusq += " OR chat_rooms.id = " + fmt.Sprintf("%d", keepChat)
		}

		statusq += ") "
	}

	onlyChatq := ""

	if onlyChat > 0 {
		onlyChatq += " AND chat_rooms.id = " + strconv.FormatUint(onlyChat, 10) + " "
	}

	atts := "chat_rooms.id, chat_rooms.chattype, chat_rooms.groupid, chat_rooms.user1, chat_rooms.user2, chat_rooms.latestmessage"

	// Build UNION branches dynamically based on requested chat types.
	unions := []string{}
	params := []interface{}{}

	for _, ct := range chattypes {
		switch ct {
		case utils.CHAT_TYPE_USER2MOD:
			if memberOnly {
				// Freegle (user-facing): only show User2Mod chats where we are the member (user1).
				// Moderators should not see other members' modmails on their personal Freegle chat list.
				unions = append(unions,
					"SELECT 0 AS search, user1 AS otheruid, nameshort, namefull, "+
						"COALESCE((SELECT fullname FROM users WHERE users.id = user1), '') AS firstname, "+
						"'' AS lastname, "+
						"COALESCE((SELECT fullname FROM users WHERE users.id = user1), '') AS fullname, "+
						"(SELECT deleted FROM users WHERE users.id = user1) AS otherdeleted, "+
						atts+", c1.status, NULL AS lasttype FROM chat_rooms "+
						"INNER JOIN `groups` ON groups.id = chat_rooms.groupid "+
						"LEFT JOIN chat_roster c1 ON c1.userid = ? AND chat_rooms.id = c1.chatid "+
						"WHERE chattype = ? AND latestmessage >= ? "+
						"AND user1 = ? "+
						statusq+" "+onlyChatq)
				params = append(params, myid, utils.CHAT_TYPE_USER2MOD, start, myid)
			} else {
				// ModTools: show User2Mod chats where we are the member OR a moderator of the group.
				// Exclude backup mods (active:0 in membership settings) unless searching.
				unions = append(unions,
					"SELECT 0 AS search, user1 AS otheruid, nameshort, namefull, "+
						"COALESCE((SELECT firstname FROM users WHERE users.id = user1), '') AS firstname, "+
						"COALESCE((SELECT lastname FROM users WHERE users.id = user1), '') AS lastname, "+
						"COALESCE((SELECT fullname FROM users WHERE users.id = user1), '') AS fullname, "+
						"(SELECT deleted FROM users WHERE users.id = user1) AS otherdeleted, "+
						atts+", c1.status, NULL AS lasttype FROM chat_rooms "+
						"INNER JOIN `groups` ON groups.id = chat_rooms.groupid "+
						"LEFT JOIN chat_roster c1 ON c1.userid = ? AND chat_rooms.id = c1.chatid "+
						"WHERE chattype = ? AND latestmessage >= ? "+
						"AND (user1 = ? OR EXISTS(SELECT 1 FROM memberships WHERE memberships.userid = ? AND memberships.groupid = chat_rooms.groupid AND memberships.role IN (?, ?) "+
						"AND (memberships.settings IS NULL OR LOCATE('\"active\"', memberships.settings) = 0 OR LOCATE('\"active\":1', memberships.settings) > 0))) "+
						statusq+" "+onlyChatq)
				params = append(params, myid, utils.CHAT_TYPE_USER2MOD, start, myid, myid, utils.ROLE_MODERATOR, utils.ROLE_OWNER)
			}

		case utils.CHAT_TYPE_USER2USER:
			// User2User: user is user1
			unions = append(unions,
				"SELECT 0 AS search, user2 AS otheruid, '' AS nameshort, '' AS namefull, firstname, lastname, fullname, users.deleted AS otherdeleted, "+
					atts+", c1.status, c2.lasttype FROM chat_rooms "+
					"LEFT JOIN chat_roster c1 ON c1.userid = ? AND chat_rooms.id = c1.chatid "+
					"LEFT JOIN chat_roster c2 ON c2.userid = user2 AND chat_rooms.id = c2.chatid "+
					"INNER JOIN users ON users.id = user2 "+
					"WHERE user1 = ? AND user1 != user2 AND chattype = ? AND latestmessage >= ? "+onlyChatq+statusq)
			params = append(params, myid, myid, utils.CHAT_TYPE_USER2USER, u2uStart)

			// User2User: user is user2
			unions = append(unions,
				"SELECT 0 AS search, user1 AS otheruid, '' AS nameshort, '' AS namefull, firstname, lastname, fullname, users.deleted AS otherdeleted, "+
					atts+", c1.status, c2.lasttype FROM chat_rooms "+
					"INNER JOIN users ON users.id = user1 "+
					"LEFT JOIN chat_roster c1 ON c1.userid = ? AND chat_rooms.id = c1.chatid "+
					"LEFT JOIN chat_roster c2 ON c2.userid = user1 AND chat_rooms.id = c2.chatid "+
					"WHERE user2 = ? AND user1 != user2 AND chattype = ? AND latestmessage >= ? "+onlyChatq+statusq)
			params = append(params, myid, myid, utils.CHAT_TYPE_USER2USER, u2uStart)

		case utils.CHAT_TYPE_MOD2MOD:
			// Mod2Mod: user is a moderator of the group.
			// Exclude backup mods and all-spam chats. No latestmessage cutoff: there
			// is one per group, and ModTools has no other way in, so a mod chat that
			// has gone quiet past the lookback must not vanish from its mods' list.
			unions = append(unions,
				"SELECT 0 AS search, 0 AS otheruid, nameshort, namefull, '' AS firstname, '' AS lastname, '' AS fullname, NULL AS otherdeleted, "+
					atts+", c1.status, NULL AS lasttype FROM chat_rooms "+
					"INNER JOIN `groups` ON groups.id = chat_rooms.groupid "+
					"INNER JOIN memberships ON memberships.groupid = chat_rooms.groupid AND memberships.userid = ? AND memberships.role IN (?, ?) "+
					"AND (memberships.settings IS NULL OR LOCATE('\"active\"', memberships.settings) = 0 OR LOCATE('\"active\":1', memberships.settings) > 0) "+
					"LEFT JOIN chat_roster c1 ON c1.userid = ? AND chat_rooms.id = c1.chatid "+
					"WHERE chattype = ? "+
					"AND (chat_rooms.msgvalid + chat_rooms.msginvalid = 0 OR chat_rooms.msgvalid > 0) "+
					statusq+" "+onlyChatq)
			params = append(params, myid, utils.ROLE_MODERATOR, utils.ROLE_OWNER, myid, utils.CHAT_TYPE_MOD2MOD)
		}
	}

	if search != "" {
		searchLike := "%" + utils.EscapeLike(search) + "%"

		// Members find a chat by the other person's name. Matching their email addresses as well
		// is for volunteers, who can see addresses anyway; to anyone else it would reveal them.
		nameOrEmail := "AND users.fullname LIKE ? "
		emailJoin2, emailJoin1 := "", ""
		if user.IsModOfAnyGroup(myid) {
			nameOrEmail = "AND (users.fullname LIKE ? OR users_emails.email LIKE ?) "
			emailJoin2 = "LEFT JOIN users_emails ON users_emails.userid = user2 "
			emailJoin1 = "LEFT JOIN users_emails ON users_emails.userid = user1 "
		}
		nameOrEmailParams := func() []interface{} {
			if emailJoin1 != "" {
				return []interface{}{searchLike, searchLike}
			}
			return []interface{}{searchLike}
		}

		for _, ct := range chattypes {
			switch ct {
			case utils.CHAT_TYPE_USER2USER:
				// Search User2User chats where user is user1 — by message content/subject.
				unions = append(unions,
					"SELECT 1 AS search, user2 AS otheruid, '' AS nameshort, '' AS namefull, firstname, lastname, fullname, users.deleted AS otherdeleted, "+
						atts+", c1.status, NULL AS lasttype FROM chat_rooms "+
						"LEFT JOIN chat_roster c1 ON c1.userid = ? AND chat_rooms.id = c1.chatid "+
						"INNER JOIN users ON users.id = user2 "+
						"INNER JOIN chat_messages ON chat_messages.chatid = chat_rooms.id "+
						"LEFT JOIN messages ON messages.id = chat_messages.refmsgid "+
						"WHERE user1 = ? AND user1 != user2 AND chattype = ? "+onlyChatq+" "+
						"AND (chat_messages.message LIKE ? OR messages.subject LIKE ?) ")
				params = append(params, myid, myid, utils.CHAT_TYPE_USER2USER, searchLike, searchLike)

				// Search User2User chats where user is user1 — by other user's name/email.
				unions = append(unions,
					"SELECT 1 AS search, user2 AS otheruid, '' AS nameshort, '' AS namefull, firstname, lastname, fullname, users.deleted AS otherdeleted, "+
						atts+", c1.status, NULL AS lasttype FROM chat_rooms "+
						"LEFT JOIN chat_roster c1 ON c1.userid = ? AND chat_rooms.id = c1.chatid "+
						"INNER JOIN users ON users.id = user2 "+
						emailJoin2+
						"WHERE user1 = ? AND user1 != user2 AND chattype = ? "+onlyChatq+" "+
						nameOrEmail)
				params = append(params, myid, myid, utils.CHAT_TYPE_USER2USER)
				params = append(params, nameOrEmailParams()...)

				// Search User2User chats where user is user2 — by message content/subject.
				unions = append(unions,
					"SELECT 1 AS search, user1 AS otheruid, '' AS nameshort, '' AS namefull, firstname, lastname, fullname, users.deleted AS otherdeleted, "+
						atts+", c1.status, c2.lasttype FROM chat_rooms "+
						"LEFT JOIN chat_roster c1 ON c1.userid = ? AND chat_rooms.id = c1.chatid "+
						"LEFT JOIN chat_roster c2 ON c2.userid = user1 AND chat_rooms.id = c2.chatid "+
						"INNER JOIN users ON users.id = user1 "+
						"INNER JOIN chat_messages ON chat_messages.chatid = chat_rooms.id "+
						"LEFT JOIN messages ON messages.id = chat_messages.refmsgid "+
						"WHERE user2 = ? AND user1 != user2 AND chattype = ? "+onlyChatq+" "+
						"AND (chat_messages.message LIKE ? OR messages.subject LIKE ?) ")
				params = append(params, myid, myid, utils.CHAT_TYPE_USER2USER, searchLike, searchLike)

				// Search User2User chats where user is user2 — by other user's name/email.
				unions = append(unions,
					"SELECT 1 AS search, user1 AS otheruid, '' AS nameshort, '' AS namefull, firstname, lastname, fullname, users.deleted AS otherdeleted, "+
						atts+", c1.status, c2.lasttype FROM chat_rooms "+
						"LEFT JOIN chat_roster c1 ON c1.userid = ? AND chat_rooms.id = c1.chatid "+
						"LEFT JOIN chat_roster c2 ON c2.userid = user1 AND chat_rooms.id = c2.chatid "+
						"INNER JOIN users ON users.id = user1 "+
						emailJoin1+
						"WHERE user2 = ? AND user1 != user2 AND chattype = ? "+onlyChatq+" "+
						nameOrEmail)
				params = append(params, myid, myid, utils.CHAT_TYPE_USER2USER)
				params = append(params, nameOrEmailParams()...)

			case utils.CHAT_TYPE_USER2MOD:
				if memberOnly {
					// Freegle: search only User2Mod chats where we are the member — by message content/subject.
					unions = append(unions,
						"SELECT 1 AS search, user1 AS otheruid, nameshort, namefull, "+
							"COALESCE((SELECT fullname FROM users WHERE users.id = user1), '') AS firstname, "+
							"'' AS lastname, "+
							"COALESCE((SELECT fullname FROM users WHERE users.id = user1), '') AS fullname, "+
							"(SELECT deleted FROM users WHERE users.id = user1) AS otherdeleted, "+
							atts+", c1.status, NULL AS lasttype FROM chat_rooms "+
							"INNER JOIN `groups` ON groups.id = chat_rooms.groupid "+
							"LEFT JOIN chat_roster c1 ON c1.userid = ? AND chat_rooms.id = c1.chatid "+
							"INNER JOIN chat_messages ON chat_messages.chatid = chat_rooms.id "+
							"LEFT JOIN messages ON messages.id = chat_messages.refmsgid "+
							"WHERE chattype = ? "+
							"AND user1 = ? "+
							onlyChatq+" "+
							"AND (chat_messages.message LIKE ? OR messages.subject LIKE ?) ")
					params = append(params, myid, utils.CHAT_TYPE_USER2MOD, myid, searchLike, searchLike)
				} else {
					// ModTools: search User2Mod chats visible to user — by message content/subject.
					unions = append(unions,
						"SELECT 1 AS search, user1 AS otheruid, nameshort, namefull, "+
							"COALESCE((SELECT firstname FROM users WHERE users.id = user1), '') AS firstname, "+
							"COALESCE((SELECT lastname FROM users WHERE users.id = user1), '') AS lastname, "+
							"COALESCE((SELECT fullname FROM users WHERE users.id = user1), '') AS fullname, "+
							"(SELECT deleted FROM users WHERE users.id = user1) AS otherdeleted, "+
							atts+", c1.status, NULL AS lasttype FROM chat_rooms "+
							"INNER JOIN `groups` ON groups.id = chat_rooms.groupid "+
							"LEFT JOIN chat_roster c1 ON c1.userid = ? AND chat_rooms.id = c1.chatid "+
							"INNER JOIN chat_messages ON chat_messages.chatid = chat_rooms.id "+
							"LEFT JOIN messages ON messages.id = chat_messages.refmsgid "+
							"WHERE chattype = ? "+
							"AND (user1 = ? OR EXISTS(SELECT 1 FROM memberships WHERE memberships.userid = ? AND memberships.groupid = chat_rooms.groupid AND memberships.role IN (?, ?))) "+
							onlyChatq+" "+
							"AND (chat_messages.message LIKE ? OR messages.subject LIKE ?) ")
					params = append(params, myid, utils.CHAT_TYPE_USER2MOD, myid, myid, utils.ROLE_MODERATOR, utils.ROLE_OWNER, searchLike, searchLike)

					// ModTools: search User2Mod chats by member's name/email.
					unions = append(unions,
						"SELECT 1 AS search, user1 AS otheruid, nameshort, namefull, "+
							"COALESCE(users.firstname, '') AS firstname, "+
							"COALESCE(users.lastname, '') AS lastname, "+
							"COALESCE(users.fullname, '') AS fullname, "+
							"users.deleted AS otherdeleted, "+
							atts+", c1.status, NULL AS lasttype FROM chat_rooms "+
							"INNER JOIN `groups` ON groups.id = chat_rooms.groupid "+
							"LEFT JOIN chat_roster c1 ON c1.userid = ? AND chat_rooms.id = c1.chatid "+
							"INNER JOIN users ON users.id = user1 "+
							"LEFT JOIN users_emails ON users_emails.userid = user1 "+
							"WHERE chattype = ? "+
							"AND (user1 = ? OR EXISTS(SELECT 1 FROM memberships WHERE memberships.userid = ? AND memberships.groupid = chat_rooms.groupid AND memberships.role IN (?, ?))) "+
							onlyChatq+" "+
							"AND (users.fullname LIKE ? OR users_emails.email LIKE ?) ")
					params = append(params, myid, utils.CHAT_TYPE_USER2MOD, myid, myid, utils.ROLE_MODERATOR, utils.ROLE_OWNER, searchLike, searchLike)
				}

			case utils.CHAT_TYPE_MOD2MOD:
				// Search Mod2Mod chats visible to user as moderator — by message content/subject.
				unions = append(unions,
					"SELECT 1 AS search, 0 AS otheruid, nameshort, namefull, '' AS firstname, '' AS lastname, '' AS fullname, NULL AS otherdeleted, "+
						atts+", c1.status, NULL AS lasttype FROM chat_rooms "+
						"INNER JOIN `groups` ON groups.id = chat_rooms.groupid "+
						"INNER JOIN memberships ON memberships.groupid = chat_rooms.groupid AND memberships.userid = ? AND memberships.role IN (?, ?) "+
						"LEFT JOIN chat_roster c1 ON c1.userid = ? AND chat_rooms.id = c1.chatid "+
						"INNER JOIN chat_messages ON chat_messages.chatid = chat_rooms.id "+
						"LEFT JOIN messages ON messages.id = chat_messages.refmsgid "+
						"WHERE chattype = ? "+onlyChatq+" "+
						"AND (chat_messages.message LIKE ? OR messages.subject LIKE ?) ")
				params = append(params, myid, utils.ROLE_MODERATOR, utils.ROLE_OWNER, myid, utils.CHAT_TYPE_MOD2MOD, searchLike, searchLike)
			}
		}
	}

	// keepChat: include a specific chat even if it predates the 'start' cutoff.
	// We add extra UNION branches for the requested chat types that match only
	// this chat ID, without the latestmessage date restriction.
	if keepChat > 0 {
		keepChatID := fmt.Sprintf("%d", keepChat)
		for _, ct := range chattypes {
			switch ct {
			case utils.CHAT_TYPE_USER2MOD:
				unions = append(unions,
					"SELECT 0 AS search, user1 AS otheruid, nameshort, namefull, "+
						"COALESCE((SELECT fullname FROM users WHERE users.id = user1), '') AS firstname, "+
						"'' AS lastname, "+
						"COALESCE((SELECT fullname FROM users WHERE users.id = user1), '') AS fullname, "+
						"(SELECT deleted FROM users WHERE users.id = user1) AS otherdeleted, "+
						atts+", c1.status, NULL AS lasttype FROM chat_rooms "+
						"INNER JOIN `groups` ON groups.id = chat_rooms.groupid "+
						"LEFT JOIN chat_roster c1 ON c1.userid = ? AND chat_rooms.id = c1.chatid "+
						"WHERE chattype = ? AND user1 = ? AND chat_rooms.id = "+keepChatID+statusq)
				params = append(params, myid, utils.CHAT_TYPE_USER2MOD, myid)

			case utils.CHAT_TYPE_USER2USER:
				// User is user1.
				unions = append(unions,
					"SELECT 0 AS search, user2 AS otheruid, '' AS nameshort, '' AS namefull, firstname, lastname, fullname, users.deleted AS otherdeleted, "+
						atts+", c1.status, c2.lasttype FROM chat_rooms "+
						"LEFT JOIN chat_roster c1 ON c1.userid = ? AND chat_rooms.id = c1.chatid "+
						"LEFT JOIN chat_roster c2 ON c2.userid = user2 AND chat_rooms.id = c2.chatid "+
						"INNER JOIN users ON users.id = user2 "+
						"WHERE user1 = ? AND user1 != user2 AND chattype = ? AND chat_rooms.id = "+keepChatID+statusq)
				params = append(params, myid, myid, utils.CHAT_TYPE_USER2USER)

				// User is user2.
				unions = append(unions,
					"SELECT 0 AS search, user1 AS otheruid, '' AS nameshort, '' AS namefull, firstname, lastname, fullname, users.deleted AS otherdeleted, "+
						atts+", c1.status, c2.lasttype FROM chat_rooms "+
						"INNER JOIN users ON users.id = user1 "+
						"LEFT JOIN chat_roster c1 ON c1.userid = ? AND chat_rooms.id = c1.chatid "+
						"LEFT JOIN chat_roster c2 ON c2.userid = user1 AND chat_rooms.id = c2.chatid "+
						"WHERE user2 = ? AND user1 != user2 AND chattype = ? AND chat_rooms.id = "+keepChatID+statusq)
				params = append(params, myid, myid, utils.CHAT_TYPE_USER2USER)
			}
		}
	}

	if len(unions) == 0 {
		return r
	}

	// Every chat list is capped, because a search over a member with many chats can be slow. A query
	// that hits the cap comes back empty, so the error is logged.
	sql := "SELECT /*+ MAX_EXECUTION_TIME(20000) */ MAX(t.search) AS search, t.otheruid, t.nameshort, t.namefull, t.firstname, t.lastname, t.fullname, t.otherdeleted, t.id, t.chattype, t.groupid, t.user1, t.user2, t.latestmessage, t.status, t.lasttype FROM (" + strings.Join(unions, " UNION ") + ") t GROUP BY t.id ORDER BY t.latestmessage DESC"

	db := database.DBConn
	// keep-raw: a UNION of hand-built chat queries with an optimizer hint, which GORM will not render.
	if err := db.Raw(sql, params...).Scan(&chats).Error; err != nil {
		stdlog.Printf("Chat list for user %d failed: %v", myid, err)
	}

	// We hide the "-gxxx" part of names, which will almost always be for TN members.
	tnre := regexp.MustCompile(utils.TN_REGEXP)

	// The Freegle account is looked up once for the whole list. 0 means the account does not exist yet, so no chat is flagged.
	freegleID := firstreply.SystemUserID(db)

	for ix, chat := range chats {
		if chat.Chattype == utils.CHAT_TYPE_USER2MOD {
			// Show the member's name to the moderator.
			if chat.Otheruid != myid && len(chat.Fullname) > 0 {
				groupName := chat.Nameshort
				if groupName == "" {
					groupName = chat.Namefull
				}
				chats[ix].Name = tnre.ReplaceAllString(chat.Fullname, "$1")
				if groupName != "" {
					chats[ix].Name += " (" + groupName + ")"
				}
			} else if chat.Otheruid != myid && (len(chat.Firstname) > 0 || len(chat.Lastname) > 0) {
				// Member has no fullname but does have firstname/lastname — use those.
				groupName := chat.Nameshort
				if groupName == "" {
					groupName = chat.Namefull
				}
				name := strings.TrimSpace(chat.Firstname + " " + chat.Lastname)
				chats[ix].Name = tnre.ReplaceAllString(name, "$1")
				if groupName != "" {
					chats[ix].Name += " (" + groupName + ")"
				}
			} else if len(chat.Namefull) > 0 {
				chats[ix].Name = chat.Namefull + " Volunteers"
			} else if len(chat.Nameshort) > 0 {
				chats[ix].Name = chat.Nameshort + " Volunteers"
			}

			// For User2Mod, otheruid should be user1 only when user1 != myid.
			if chat.Otheruid == myid {
				chats[ix].Otheruid = 0
			}
		} else if chat.Chattype == utils.CHAT_TYPE_MOD2MOD {
			if len(chat.Nameshort) > 0 {
				chats[ix].Name = chat.Nameshort + " Mods"
			} else if len(chat.Namefull) > 0 {
				chats[ix].Name = chat.Namefull + " Mods"
			}
		} else {
			if chat.Otherdeleted == nil {
				if len(chat.Fullname) > 0 {
					chats[ix].Name = chat.Fullname
				} else {
					chats[ix].Name = chat.Firstname + " " + chat.Lastname
				}

				// The same rewrite the profile shows (Discourse 9587): a non-volunteer whose
				// name trades on the Freegle brand is "A freegler". Only a suspicious name pays
				// for the exemption lookup.
				if user.SanitizeDisplayName(chats[ix].Name, false) != chats[ix].Name {
					chats[ix].Name = user.SanitizeDisplayName(chats[ix].Name, user.IsNameExempt(db, chat.Otheruid))
				}
			} else {
				chats[ix].Name = "Deleted User #" + strconv.FormatUint(chat.Otheruid, 10)
			}

			chats[ix].Name = tnre.ReplaceAllString(chats[ix].Name, "$1")
		}

		// Independent of chat type: Freegle talks to members in an ordinary
		// User2User room, so the only way the client can tell it apart from a
		// person is by who is on the other side.
		if freegleID > 0 && chat.Otheruid == freegleID {
			chats[ix].Systemchat = true
		}
	}

	// Now we have the basic chat info.  We still need:
	// - the most recent chat message (if any) for a snippet
	// - the count of unread messages for the logged-in user
	// - the count of reply requested from other people
	// - the last seen for this user.
	// - the profile pic and setting about whether to show it
	// - the supporter info for the chat users
	// This is a beast of a query.
	if len(chats) > 0 {
		var chats2 []ChatRoomListEntry

		var wg sync.WaitGroup

		wg.Add(1)
		go func() {
			defer wg.Done()

			ids := []string{}

			for _, chat := range chats {
				ids = append(ids, strconv.FormatUint(chat.ID, 10))
			}

			idlist := "(" + strings.Join(ids, ",") + ") "

			sql = "SELECT chat_rooms.id, chat_rooms.chattype, chat_rooms.groupid, chat_rooms.user1, chat_rooms.user2, " +
				"CASE WHEN JSON_EXTRACT(u1.settings, '$.useprofile') IS NULL THEN 1 ELSE JSON_EXTRACT(u1.settings, '$.useprofile') END AS u1useprofile, " +
				"CASE WHEN JSON_EXTRACT(u2.settings, '$.useprofile') IS NULL THEN 1 ELSE JSON_EXTRACT(u2.settings, '$.useprofile') END AS u2useprofile, " +
				"(SELECT COUNT(*) AS count FROM chat_messages WHERE id > " +
				"  COALESCE((SELECT lastmsgseen FROM chat_roster c1 WHERE chatid = chat_rooms.id AND userid = ? " +
				// Rippling held-reply gate: a reply held because the post hasn't yet rippled to the
				// replier's area (rippling_held_replies, status <> 'released') must not inflate the
				// poster's unseen badge — mirrors the FetchChatMessages delivery gate. Param-free.
				"  " + statusq + "), 0) AND chatid = chat_rooms.id AND userid != ? AND chat_messages.date >= ? AND (reviewrequired = 0 AND reviewrejected = 0 AND (processingsuccessful = 1 OR " + questionAskedOfMeSQL + ")) AND NOT EXISTS (SELECT 1 FROM rippling_held_replies rhr WHERE rhr.chatmsgid = chat_messages.id AND rhr.status <> 'released')) AS unseen, " +
				"(SELECT COUNT(*) AS count FROM chat_messages WHERE chatid = chat_rooms.id AND replyexpected = 1 AND" +
				"  replyreceived = 0 AND userid != ? AND chat_messages.date >= ? AND chat_rooms.chattype = ? AND processingsuccessful = 1) AS replyexpected, " +
				"i1.id AS u1imageid, " +
				"i2.id AS u2imageid, " +
				"i1.url AS u1imageurl, " +
				"i2.url AS u2imageurl, " +
				"COALESCE(i1.externaluid, '') AS u1externaluid, " +
				"COALESCE(i2.externaluid, '') AS u2externaluid, " +
				"i1.externalmods AS u1externalmods, " +
				"i2.externalmods AS u2externalmods, " +
				"COALESCE(i1.archived, 0) AS u1archived, " +
				"COALESCE(i2.archived, 0) AS u2archived, " +
				"i3.id AS gimageid, " +
				"(SELECT chat_roster.lastmsgseen FROM chat_roster WHERE chatid = chat_rooms.id AND userid = ?) AS lastmsgseen, " +
				"messages.type AS refmsgtype, " +
				// Whether the room contains ANY message at all, and whether it contains any
				// message that is NOT actively withheld from this user. A message counts as
				// visible if it is the user's own, OR it is not held for review, not rejected,
				// and not held pending a rippling reach release. A room that has messages but
				// none visible to this user is suppressed from the list below, so a reply the
				// user is not yet allowed to see never surfaces as a confusing empty chat.
				// Brand-new rooms with no messages at all keep showing (hasmessages = 0).
				"EXISTS(SELECT 1 FROM chat_messages WHERE chat_messages.chatid = chat_rooms.id) AS hasmessages, " +
				"EXISTS(SELECT 1 FROM chat_messages cmv WHERE cmv.chatid = chat_rooms.id AND " +
				"  (cmv.userid = ? OR (cmv.reviewrequired = 0 AND cmv.reviewrejected = 0 AND " +
				"   NOT EXISTS (SELECT 1 FROM rippling_held_replies rhr2 WHERE rhr2.chatmsgid = cmv.id AND rhr2.status <> 'released')))) AS hasvisiblemsg, " +
				"rcm.id AS lastmsg, rcm.message AS chatmsg, rcm.date AS lastdate, rcm.type AS chatmsgtype " +
				ChatRoomListFrom(idlist)

			// The extra trailing myid feeds the hasvisiblemsg "own messages always count"
			// check; it sits between the lastmsgseen and lastmsg-join placeholders, all of
			// which are myid, so appending one more keeps every placeholder correctly bound.
			// keep-raw: the chat list is one hand-built query with correlated subqueries for the unseen count, the snippet and the visible-message test.
			res := db.Raw(sql, myid, myid, unseenSince, myid, myid, u2uStart, utils.CHAT_TYPE_USER2USER, myid, myid, myid, myid, myid)
			res.Scan(&chats2)
		}()

		supporterMap := map[uint64]bool{}

		wg.Add(1)
		go func() {
			defer wg.Done()

			// Get the supporter status for the other users.
			ids := []uint64{myid}

			for _, chat := range chats {
				if chat.Otherdeleted == nil && chat.Otheruid > 0 {
					ids = append(ids, chat.Otheruid)
				}
			}

			if (len(ids)) > 0 {
				start := time.Now().AddDate(0, 0, -utils.SUPPORTER_PERIOD).Format("2006-01-02")

				// Use a temporary type struct to hold the supporter status as the user field is not in the DB
				// and is marked as - in the GORM definition.
				type supporterStatus struct {
					ID        uint64 `json:"id"`
					Supporter bool   `json:"supporter"`
				}
				var supporters []supporterStatus

				// ids is bound
				// directly as a []uint64 slice rather than formatted as
				// decimal text and joined into the SQL string.
				db.Table("users").
					Select("DISTINCT users.id, (CASE WHEN "+
						"((users.systemrole != ? OR "+
						"EXISTS(SELECT id FROM users_donations WHERE userid = users.id AND users_donations.timestamp >= ?) OR "+
						"EXISTS(SELECT id FROM microactions WHERE userid = users.id AND microactions.timestamp >= ?)) AND "+
						"(CASE WHEN JSON_EXTRACT(users.settings, '$.hidesupporter') IS NULL THEN 0 ELSE JSON_EXTRACT(users.settings, '$.hidesupporter') END) = 0) "+
						"THEN 1 ELSE 0 END) "+
						"AS supporter",
						utils.SYSTEMROLE_USER, start, start).
					Where("users.id IN ?", ids).
					Scan(&supporters)

				// Convert supporters into a map for easy of access below.
				for _, supporter := range supporters {
					supporterMap[supporter.ID] = supporter.Supporter
				}
			}
		}()

		wg.Wait()

		// Combine the data.
		//
		// Scalability isn't great here.
		for ix, chat1 := range chats {
			chats[ix].Supporter = false

			if chat1.Otherdeleted == nil && chat1.Otheruid > 0 {
				// Check if otheruid is in map
				if val, ok := supporterMap[chat1.Otheruid]; ok {
					chats[ix].Supporter = val
				}
			}

			for _, chat := range chats2 {
				if chat1.ID == chat.ID {
					// Suppress a User2User room whose only messages are hidden from this user -
					// a reply held because the post has not yet rippled to their area, a
					// message held for review, or a rejected message - which would otherwise
					// appear as a confusing empty chat in the list. Restricted to User2User:
					// on User2Mod / Mod2Mod a moderator MUST still see held-for-review content
					// to act on it. The sender still sees their own held message (hasvisiblemsg
					// counts own messages), a directly-requested room (onlyChat / keepChat) is
					// never suppressed so notifications and deep links still open it, and a
					// brand-new room with no messages at all is unaffected (hasmessages = false).
					if onlyChat == 0 && chat1.ID != keepChat && !chats[ix].Search &&
						chat1.Chattype == utils.CHAT_TYPE_USER2USER &&
						chat.Hasmessages && !chat.Hasvisiblemsg {
						break
					}

					if chat.Lastdate != nil {
						chats[ix].Lastdate = chat.Lastdate
						chats[ix].Lastmsg = chat.Lastmsg
						chats[ix].Lastmsgseen = chat.Lastmsgseen
					}

					if chat1.Otherdeleted == nil {
						chats[ix].Unseen = chat.Unseen
						chats[ix].Replyexpected = chat.Replyexpected

						if chat.Chattype == utils.CHAT_TYPE_MOD2MOD {
							// Mod2Mod: show group logo.
							if chat.Gimageid > 0 {
								chats[ix].Icon = "https://" + os.Getenv("IMAGE_DOMAIN") + "/gimg_" + strconv.FormatUint(chat.Gimageid, 10) + ".jpg"
							} else {
								chats[ix].Icon = "https://" + os.Getenv("IMAGE_DOMAIN") + "/defaultprofile.png"
							}
						} else if chat.Chattype == utils.CHAT_TYPE_USER2MOD {
							// User2Mod: depends on perspective.
							// - Member (user1) sees group logo (they're chatting with volunteers)
							// - Mod sees member's (user1) profile picture
							if chat.User1 == myid {
								// I'm the member — show group logo.
								if chat.Gimageid > 0 {
									chats[ix].Icon = "https://" + os.Getenv("IMAGE_DOMAIN") + "/gimg_" + strconv.FormatUint(chat.Gimageid, 10) + ".jpg"
								} else {
									chats[ix].Icon = "https://" + os.Getenv("IMAGE_DOMAIN") + "/defaultprofile.png"
								}
							} else {
								// I'm a mod — show member's profile picture.
								if chat.U1useprofile && chat.U1imageid > 0 {
									chats[ix].Icon = buildUserIcon(chat.U1imageid, chat.U1imageurl, chat.U1externaluid, chat.U1externalmods, chat.U1archived)
								} else {
									chats[ix].Icon = "https://" + os.Getenv("IMAGE_DOMAIN") + "/defaultprofile.png"
								}
							}
						} else {
							if chat.User1 == myid {
								if chat.U2useprofile && chat.U2imageid > 0 {
									chats[ix].Icon = buildUserIcon(chat.U2imageid, chat.U2imageurl, chat.U2externaluid, chat.U2externalmods, chat.U2archived)
								} else {
									chats[ix].Icon = "https://" + os.Getenv("IMAGE_DOMAIN") + "/defaultprofile.png"
								}
							} else {
								if chat.U1useprofile && chat.U1imageid > 0 {
									chats[ix].Icon = buildUserIcon(chat.U1imageid, chat.U1imageurl, chat.U1externaluid, chat.U1externalmods, chat.U1archived)
								} else {
									chats[ix].Icon = "https://" + os.Getenv("IMAGE_DOMAIN") + "/defaultprofile.png"
								}
							}
						}

					} else {
						chats[ix].Icon = "https://" + os.Getenv("IMAGE_DOMAIN") + "/defaultprofile.png"
					}

					// Snippet is set for all chats, including deleted users.
					if chats[ix].Search {
						chats[ix].Snippet = "...contains '" + search + "'"
					} else {
						chats[ix].Snippet = getSnippet(chat.Chatmsgtype, chat.Chatmsg, chat.Refmsgtype)
					}

					r = append(r, chats[ix])
					break
				}
			}
		}
	}

	return r
}

// snippetLength is the most characters a chat list snippet holds.
const snippetLength = 100

// truncateSnippet keeps the first snippetLength characters. It counts characters, not bytes, so it never cuts
// through a multi-byte character.
func truncateSnippet(s string) string {
	if utf8.RuneCountInString(s) <= snippetLength {
		return s
	}

	return string([]rune(s)[:snippetLength])
}

func getSnippet(msgtype string, chatmsg string, refmsgtype string) string {
	var ret string

	switch msgtype {
	case utils.CHAT_MESSAGE_ADDRESS:
		ret = "Address sent"
	case utils.CHAT_MESSAGE_NUDGE:
		ret = "Nudged"
	case utils.CHAT_MESSAGE_COMPLETED:
		if len(chatmsg) > 0 {
			ret = splitEmoji(chatmsg)

			ret = truncateSnippet(ret)
		} else if refmsgtype == utils.OFFER {
			ret = "Item is no longer available"
		} else {
			ret = "No longer looking for this"
		}
	case utils.CHAT_MESSAGE_PROMISED:
		ret = "Item promised"
	case utils.CHAT_MESSAGE_RENEGED:
		ret = "Promise cancelled"
	case utils.CHAT_MESSAGE_IMAGE:
		ret = "Image"
	case utils.CHAT_MESSAGE_INTERESTED:
		ret = reportSnippet(chatmsg)
	default:
		{
			// We don't want to land in the middle of an encoded emoji otherwise it will display
			// wrongly.
			ret = splitEmoji(chatmsg)

			ret = truncateSnippet(ret)
		}
	}

	return ret
}

// reportAdditionalDetailsMarker precedes a reporter's own comment in the
// boilerplate MessageReportModal.vue's report() builds. It's a fixed literal
// from our own client code, not user input, so matching against it is safe.
const reportAdditionalDetailsMarker = "Additional details: \""

// reportSnippet surfaces a reporter's own comment ahead of the report
// boilerplate that precedes it (subject line, message URL, reason), which is
// otherwise long enough on its own to push the comment past the snippet's
// truncation and leave mods seeing only the report, never why it was made
// (Discourse #10182/68810). CHAT_MESSAGE_INTERESTED also covers plain
// "Interested" replies, which carry no such boilerplate, so those fall
// through to the same truncation the default case uses.
func reportSnippet(chatmsg string) string {
	if idx := strings.Index(chatmsg, reportAdditionalDetailsMarker); idx != -1 {
		details := chatmsg[idx+len(reportAdditionalDetailsMarker):]
		details = strings.TrimSuffix(strings.TrimSpace(details), "\"")

		if details != "" {
			ret := splitEmoji(details)

			ret = truncateSnippet(ret)

			return "Reported: " + ret
		}
	}

	ret := splitEmoji(chatmsg)

	ret = truncateSnippet(ret)

	return ret
}

func splitEmoji(msg string) string {
	without := regexp.MustCompile("\\\\u.*?\\\\u/").ReplaceAllString(msg, "")

	// If we have something other than emojis, return that.  Otherwise return the emoji(s) which will be
	// rendered in the client.
	if len(without) > 0 {
		msg = without
	}

	return msg
}

func handleNudge(c *fiber.Ctx, db *gorm.DB, myid uint64, chatid uint64) error {
	if chatid == 0 {
		return fiber.NewError(fiber.StatusBadRequest, "Chat ID required")
	}

	// Verify user is a member of this chat
	var room ChatRoom
	db.Table("chat_rooms").Select("id, chattype, user1, user2").Where("id = ?", chatid).Scan(&room)
	if room.ID == 0 {
		return fiber.NewError(fiber.StatusNotFound, "Chat not found")
	}
	if room.User1 != myid && room.User2 != myid {
		return fiber.NewError(fiber.StatusForbidden, "Not a member of this chat")
	}

	// A nudge is mailed to the other member without review, so none is written for somebody on
	// the spammer list, into a chat either side has blocked, or while the sender's own message is
	// still waiting for review there. The answer is the same as for a nudge that was sent.
	if nudgeNotDelivered(db, myid, chatid) {
		return c.JSON(fiber.Map{"ret": 0, "status": "Success", "id": 0})
	}

	// Check last message - only create nudge if it's not already a nudge from this user
	type lastMsg struct {
		Type   string
		Userid uint64
	}
	var last lastMsg
	db.Table("chat_messages").Select("type, userid").Where("chatid = ?", chatid).Order("id DESC").Limit(1).Scan(&last)

	if last.Type == utils.CHAT_MESSAGE_NUDGE && last.Userid == myid {
		// Already nudged - return the existing nudge ID
		var existingId uint64
		db.Table("chat_messages").Select("id").Where("chatid = ? AND type = ? AND userid = ?",
			chatid, utils.CHAT_MESSAGE_NUDGE, myid).Order("id DESC").Limit(1).Scan(&existingId)
		return c.JSON(fiber.Map{"ret": 0, "status": "Success", "id": existingId})
	}

	// Create nudge message
	now := time.Now()

	// While "chat" is held, route the nudge through the same
	// chats:process-incoming pipeline (ChatProcessService, iznik-batch) that
	// every ordinary chat message already always uses - that pipeline, not
	// this handler, is where the chat surface's hold-and-release logic lives,
	// and it only ever looks at rows with processingrequired = 1. Left at its
	// schema default (0) the rest of the time, so an ordinary day's nudge
	// keeps being delivered instantly rather than picking up a minute's delay
	// for nothing. Not conditioned on chattype here: ChatProcessService's own
	// query already keeps User2Mod/Mod2Mod flowing and holds only User2User,
	// so gating on Held("chat") alone is enough.
	processingRequired := "0"
	if lockdown.Held("chat") {
		processingRequired = "1"
	}

	// Table()+map Create
	// reads the generated id back from the same sql.Result the INSERT
	// returned, under the map key "@id" - see
	// test/insertid_gorm_writeback_test.go.
	row := map[string]interface{}{
		"chatid":               chatid,
		"userid":               myid,
		"type":                 utils.CHAT_MESSAGE_NUDGE,
		"date":                 now,
		"message":              gorm.Expr("''"),
		"replyexpected":        gorm.Expr("1"),
		"reportreason":         gorm.Expr("NULL"),
		"reviewrequired":       gorm.Expr("0"),
		"reviewrejected":       gorm.Expr("0"),
		"processingsuccessful": gorm.Expr("1"),
		"processingrequired":   gorm.Expr(processingRequired),
	}
	if err := db.Table("chat_messages").Create(row).Error; err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to create nudge")
	}

	newIdInt, _ := row["@id"].(int64)
	newId := uint64(newIdInt)

	// The sender is on the roster after a nudge, as after any chat message, or they are never emailed the reply.
	ensureRosterRow(db, chatid, myid)

	// Update latestmessage on chat room
	// Identical SQL also appears in
	// GetOrCreateUser2ModChat, which is left entirely raw (transaction/FOR
	// UPDATE, keep-raw); that occurrence precedes this one in the file, so
	// converting only this later occurrence leaves its site ID unrenumbered.
	db.Table("chat_rooms").Where("id = ?", chatid).Update("latestmessage", gorm.Expr("NOW()"))

	// Record nudge for analytics
	db.Table("users_nudges").Create(map[string]interface{}{
		"fromuser": myid,
		"touser":   getOtherUser(room, myid),
	})

	return c.JSON(fiber.Map{"ret": 0, "status": "Success", "id": newId})
}

func nudgeNotDelivered(db *gorm.DB, myid uint64, chatid uint64) bool {
	if user.IsListedSpammer(myid) {
		return true
	}

	var blocked int64
	db.Table("chat_roster").Where("chatid = ? AND status = ?", chatid, utils.CHAT_STATUS_BLOCKED).Count(&blocked)
	if blocked > 0 {
		return true
	}

	var held int64
	db.Table("chat_messages").Where("chatid = ? AND userid = ? AND reviewrequired = 1 AND reviewrejected = 0", chatid, myid).Count(&held)
	return held > 0
}

func handleTyping(c *fiber.Ctx, db *gorm.DB, myid uint64, chatid uint64) error {
	if chatid == 0 {
		return fiber.NewError(fiber.StatusBadRequest, "Chat ID required")
	}

	// Verify the chat room exists.
	var room ChatRoom
	db.Table("chat_rooms").Select("id, chattype, COALESCE(user1, 0) AS user1, COALESCE(user2, 0) AS user2, COALESCE(groupid, 0) AS groupid").Where("id = ?", chatid).Scan(&room)
	if room.ID == 0 {
		return fiber.NewError(fiber.StatusNotFound, "Chat not found")
	}

	// Typing delays the room's emails, so only someone who may take part in the room can signal it.
	if !canUseChatRoomPresence(myid, room) {
		return c.Status(fiber.StatusForbidden).JSON(fiber.Map{"ret": 2, "status": strconv.FormatUint(chatid, 10) + " Not visible to you"})
	}

	// Bump date on recent unmailed messages to delay email batching.
	// This batches multiple chat messages into a single email when user is actively typing.
	// Uses a 30-second delay window.
	result := db.Table("chat_messages").
		Where("chatid = ? AND TIMESTAMPDIFF(SECOND, chat_messages.date, NOW()) < 30 AND mailedtoall = 0", chatid).
		Update("date", gorm.Expr("NOW()"))
	count := result.RowsAffected

	// Record the last typing time in roster.
	db.Table("chat_roster").Where("chatid = ? AND userid = ?", chatid, myid).
		Update("lasttype", gorm.Expr("NOW()"))

	return c.JSON(fiber.Map{"ret": 0, "status": "Success", "count": count})
}

// canUseChatRoomPresence says whether myid may change presence in the room (roster, typing). A
// User2User chat is for its two members only, so a moderator cannot insert themselves into it. For
// a modmail or mod-team chat the caller must be a participant or a moderator of the room's own
// community (Admin and Support count as moderators of every community) and, for a moderators' chat,
// an active moderator there. A moderator of some other community the member also belongs to is not
// enough. Without this any authenticated user could read or forge the roster of an arbitrary modmail
// or mod-team chat, or hold back another chat's emails, by guessing its (small, sequential) id.
func canUseChatRoomPresence(myid uint64, room ChatRoom) bool {
	switch room.Chattype {
	case utils.CHAT_TYPE_USER2MOD, utils.CHAT_TYPE_GROUP, utils.CHAT_TYPE_MOD2MOD:
		return (myid == room.User1 || myid == room.User2 || auth.IsModOfGroup(myid, room.Groupid)) &&
			mod2ModAllowed(myid, room.Chattype, room.Groupid)
	case utils.CHAT_TYPE_USER2USER:
		return myid == room.User1 || myid == room.User2
	}

	return false
}

func handleRosterUpdate(c *fiber.Ctx, db *gorm.DB, myid uint64, req ChatRoomPostRequest) error {
	// Verify user can see this chat and is a legitimate member
	var room ChatRoom
	db.Table("chat_rooms").Select("id, chattype, COALESCE(user1, 0) AS user1, COALESCE(user2, 0) AS user2, COALESCE(groupid, 0) AS groupid").Where("id = ?", req.ID).Scan(&room)
	if room.ID == 0 {
		return c.Status(fiber.StatusForbidden).JSON(fiber.Map{"ret": 2, "status": strconv.FormatUint(req.ID, 10) + " Not visible to you"})
	}

	canUpdate := canUseChatRoomPresence(myid, room)

	if !canUpdate {
		return c.Status(fiber.StatusForbidden).JSON(fiber.Map{"ret": 2, "status": strconv.FormatUint(req.ID, 10) + " Not visible to you"})
	}

	// Determine status - default to Online if not specified. A request with no
	// status is the client marking the chat read (it sends only lastmsgseen).
	status := req.Status
	if status == "" {
		status = utils.CHAT_STATUS_ONLINE
	}

	// Get user's IP for tracking
	ip := c.IP()

	// Insert or update roster entry.
	//
	// A Block is sticky: only an explicit Online - the Unblock button - clears
	// it. Everything else (mark-as-read with no status, Away/Offline presence,
	// Closed) leaves a Block in place. V1 and the first Go port both let the
	// mark-as-read default of Online overwrite Blocked, so a member who blocked
	// someone and then opened the conversation was silently unblocked, and the
	// other person's nudges and messages reached them again (Discourse #10153).
	if status == utils.CHAT_STATUS_BLOCKED {
		// Converted together with its
		// identical twin below (9c86a991eb7c): a half-converted pair renumbers
		// the survivor's site ID, so gate (h) refuses the split state.
		db.Table("chat_roster").Clauses(clause.OnConflict{
			DoUpdates: clause.Assignments(map[string]interface{}{
				"status": status, "lastip": ip, "date": gorm.Expr("NOW()"),
			}),
		}).Create(map[string]interface{}{
			"chatid": req.ID, "userid": myid, "status": status, "lastip": ip, "date": gorm.Expr("NOW()"),
		})

		// Blocking someone withdraws any promise you made them (V1 parity:
		// ChatRoom::updateRoster reneged on Block).
		if room.Chattype == utils.CHAT_TYPE_USER2USER {
			message.RenegePromisesTo(db, myid, getOtherUser(room, myid))
		}
	} else if req.Status == utils.CHAT_STATUS_ONLINE {
		// Explicit Online: Unblock / Unhide. Overwrites whatever was there.
		// Twin of 7db50195bb3c above.
		db.Table("chat_roster").Clauses(clause.OnConflict{
			DoUpdates: clause.Assignments(map[string]interface{}{
				"status": status, "lastip": ip, "date": gorm.Expr("NOW()"),
			}),
		}).Create(map[string]interface{}{
			"chatid": req.ID, "userid": myid, "status": status, "lastip": ip, "date": gorm.Expr("NOW()"),
		})
	} else if req.Status == "" {
		// Mark-as-read carries no status and must not change one: the open chat
		// pane sends it straight after a Hide, and defaulting it to Online
		// undid the hide, so the chat never left the list. Only the first
		// roster row for a chat takes the default.
		db.Table("chat_roster").Clauses(clause.OnConflict{
			DoUpdates: clause.Assignments(map[string]interface{}{
				"lastip": ip, "date": gorm.Expr("NOW()"),
			}),
		}).Create(map[string]interface{}{
			"chatid": req.ID, "userid": myid, "status": status, "lastip": ip, "date": gorm.Expr("NOW()"),
		})
	} else {
		// Closed, Away or Offline: never overwrite BLOCKED.
		db.Table("chat_roster").Clauses(clause.OnConflict{
			DoUpdates: clause.Assignments(map[string]interface{}{
				"status": gorm.Expr("IF(status = ?, status, ?)", utils.CHAT_STATUS_BLOCKED, status),
				"lastip": ip, "date": gorm.Expr("NOW()"),
			}),
		}).Create(map[string]interface{}{
			"chatid": req.ID, "userid": myid, "status": status, "lastip": ip, "date": gorm.Expr("NOW()"),
		})
	}

	// Update lastmsgseen if provided
	if req.Lastmsgseen > 0 {
		if req.Allowback {
			db.Table("chat_roster").Where("chatid = ? AND userid = ?", req.ID, myid).
				Update("lastmsgseen", req.Lastmsgseen)
		} else {
			// Only update forward (don't go backwards)
			db.Table("chat_roster").
				Where("chatid = ? AND userid = ? AND (lastmsgseen IS NULL OR lastmsgseen < ?)", req.ID, myid, req.Lastmsgseen).
				Update("lastmsgseen", req.Lastmsgseen)
		}

		// Check if message has been seen by all roster members
		db.Table("chat_messages").
			Where("chatid = ? AND id <= ? AND seenbyall = 0 AND NOT EXISTS ( "+
				"SELECT 1 FROM chat_roster "+
				"WHERE chatid = ? AND (lastmsgseen IS NULL OR lastmsgseen < chat_messages.id) "+
				"AND userid != chat_messages.userid "+
				")", req.ID, req.Lastmsgseen, req.ID).
			Update("seenbyall", gorm.Expr("1"))
	}

	// Get updated roster. The whole roster says which volunteers are on the chat and whether
	// somebody has blocked it, so only the community's moderators and Support see all of it;
	// anyone else gets their own row.
	var roster []RosterEntry
	rq := db.Table("chat_roster").Select("userid, status").Where("chatid = ?", req.ID)
	if !auth.IsModOfGroup(myid, room.Groupid) {
		rq = rq.Where("userid = ?", myid)
	}
	rq.Scan(&roster)

	// Get unseen count — only count messages from the last CHAT_ACTIVE_LIMIT days (V1 parity: ACTIVELIM).
	activeSince := time.Now().AddDate(0, 0, -utils.CHAT_ACTIVE_LIMIT).Format("2006-01-02")
	var unseen int64
	db.Table("chat_messages").
		Where("chatid = ? AND userid != ? "+
			"AND id > COALESCE((SELECT lastmsgseen FROM chat_roster WHERE chatid = ? AND userid = ?), 0) "+
			"AND chat_messages.date >= ? "+
			"AND reviewrequired = 0 AND reviewrejected = 0 AND (processingsuccessful = 1 OR "+questionAskedOfMeSQL+") "+
			"AND NOT EXISTS (SELECT 1 FROM rippling_held_replies rhr WHERE rhr.chatmsgid = chat_messages.id AND rhr.status <> 'released')",
			req.ID, myid, req.ID, myid, activeSince, myid).
		Count(&unseen)

	if roster == nil {
		roster = make([]RosterEntry, 0)
	}

	return c.JSON(fiber.Map{
		"ret":    0,
		"status": "Success",
		"roster": roster,
		"unseen": unseen,
		"nolog":  true,
	})
}

// maxReferReasonRunes caps the free text a moderator can attach to a referral. It is cut, not refused,
// so a long paste still refers the chat.
const maxReferReasonRunes = 2000

// repeatReferWindowSeconds is how long an identical second referral of a chat by the same moderator
// counts as a double-click, and queues nothing.
const repeatReferWindowSeconds = 120

// referMember chooses the member a referral is about. A chat with a member-to-mods side has one
// (user1); a member-to-member chat has the participant who is not the referrer; a chat between
// moderators, or one the referrer is not part of, has none.
func referMember(chattype string, user1, user2, referrer uint64) uint64 {
	switch chattype {
	case utils.CHAT_TYPE_USER2MOD:
		return user1
	case utils.CHAT_TYPE_USER2USER:
		if user1 == referrer {
			return user2
		}
		if user2 == referrer {
			return user1
		}
	}
	return 0
}

// referGroup chooses the community a referral is sent on behalf of: the mail to Support comes from
// its volunteers address, so Support's reply reaches moderators who can act on it.
//
// A chat with a community of its own (member-to-mods) uses that. A member-to-member chat has none, so
// it is a community the referrer moderates that a participant other than the referrer belongs to, which
// is also what lets the referrer see a chat they are not in. With several, the community of the latest post the chat is about comes first,
// then one both participants belong to, then the one a participant joined most recently. 0 means no
// community fits (Support or Admin referring a chat outside their own communities).
func referGroup(db *gorm.DB, chatid, chatGroup, user1, user2, referrer uint64) (uint64, error) {
	if chatGroup > 0 {
		return chatGroup, nil
	}

	var groupid uint64
	// The ordering goes in as clause.OrderBy: a bare gorm.Expr passed to Order is silently dropped.
	err := db.Table("memberships m1").
		Select("m1.groupid").
		Joins("INNER JOIN memberships m2 ON m2.groupid = m1.groupid AND m2.userid IN (?, ?) AND m2.userid != ? AND m2.collection = 'Approved'",
			user1, user2, referrer).
		Where("m1.userid = ? AND m1.role IN (?, ?) AND m1.collection = 'Approved'", referrer, utils.ROLE_MODERATOR, utils.ROLE_OWNER).
		Group("m1.groupid").
		Order(clause.OrderBy{Expression: gorm.Expr(`m1.groupid IN (
				SELECT mg.groupid FROM messages_groups mg WHERE mg.deleted = 0 AND mg.msgid = (
					SELECT cm.refmsgid FROM chat_messages cm
					WHERE cm.chatid = ? AND cm.refmsgid IS NOT NULL ORDER BY cm.id DESC LIMIT 1
				)
			) DESC, COUNT(DISTINCT m2.userid) DESC, MAX(m2.added) DESC, m1.groupid`, chatid)}).
		Limit(1).
		Row().Scan(&groupid)
	if err == sql.ErrNoRows {
		return 0, nil
	}
	return groupid, err
}

// handleReferToSupport queues a referral of a chat to Support. Nothing is stored but the queued task:
// the batch (support:first-pass) runs the AI first pass and sends Support one mail, from the volunteers
// address of the community the referral is for.
func handleReferToSupport(c *fiber.Ctx, db *gorm.DB, myid uint64, chatid uint64, reason string) error {
	if chatid == 0 {
		return fiber.NewError(fiber.StatusBadRequest, "Chat ID required")
	}

	var room struct {
		ID       uint64 `gorm:"column:id"`
		Chattype string `gorm:"column:chattype"`
		User1    uint64 `gorm:"column:user1"`
		User2    uint64 `gorm:"column:user2"`
		Groupid  uint64 `gorm:"column:groupid"`
	}
	if res := db.Table("chat_rooms").Select("id, chattype, COALESCE(user1, 0) AS user1, COALESCE(user2, 0) AS user2, COALESCE(groupid, 0) AS groupid").Where("id = ?", chatid).Scan(&room); res.Error != nil {
		stdlog.Printf("[ReferToSupport] chat lookup failed for chat %d by %d: %v", chatid, myid, res.Error)
		return fiber.NewError(fiber.StatusInternalServerError, "Couldn't refer this chat, please try again")
	}
	if room.ID == 0 {
		return fiber.NewError(fiber.StatusNotFound, "Chat not found")
	}

	// Only a moderator who may see the chat can refer it: a moderator of its community, or one
	// reviewing a chat between their members, or a participant who is a moderator. The button
	// lives in ModTools on a member-to-mods chat, where the moderator is never a participant -
	// a participants-only check refused every moderator with a 403 (Discourse 10199). Each
	// referral spends a model pass and mails Support, so a plain member may not make one.
	if !canSeeChatRoom(myid, room.User1, room.User2, room.Groupid) {
		return fiber.NewError(fiber.StatusForbidden, "You can't see this chat")
	}
	if !auth.IsSystemMod(myid) {
		return fiber.NewError(fiber.StatusForbidden, "Only moderators can refer a chat to Support")
	}
	if room.Chattype == utils.CHAT_TYPE_GROUP {
		return fiber.NewError(fiber.StatusBadRequest, "A group chat can't be referred to Support")
	}

	reason = strings.TrimSpace(reason)
	if r := []rune(reason); len(r) > maxReferReasonRunes {
		reason = string(r[:maxReferReasonRunes])
	}

	groupid, err := referGroup(db, chatid, room.Groupid, room.User1, room.User2, myid)
	if err != nil {
		// The referral still goes: the batch falls back to the referrer's own address for replies.
		stdlog.Printf("[ReferToSupport] group lookup failed for chat %d by %d: %v", chatid, myid, err)
		groupid = 0
	}

	// A double-click lands here within moments with the same reason: it is the same referral, so it
	// queues nothing and Support gets one mail. Read from the primary, where the first click wrote.
	// The comparison is on a hash of the reason, because the batch takes the reason itself out of the
	// task once it has mailed it. Two requests in the same instant can both get through; Support then
	// gets two mails, which is the worst of it.
	sum := sha256.Sum256([]byte(reason))
	reasonHash := hex.EncodeToString(sum[:])
	var recent int64
	db.Clauses(dbresolver.Write).Table("background_tasks").
		Where("task_type = ? AND created_at >= NOW() - INTERVAL ? SECOND", queue.TaskReferToSupport, repeatReferWindowSeconds).
		Where("JSON_EXTRACT(data, '$.chatid') = ? AND JSON_EXTRACT(data, '$.userid') = ?", chatid, myid).
		Where("JSON_UNQUOTE(JSON_EXTRACT(data, '$.reasonhash')) = ?", reasonHash).
		Count(&recent)
	if recent > 0 {
		return c.JSON(fiber.Map{"ret": 0, "status": "Success"})
	}

	if err := queue.QueueTask(queue.TaskReferToSupport, map[string]interface{}{
		"chatid":     chatid,
		"userid":     myid,
		"memberid":   referMember(room.Chattype, room.User1, room.User2, myid),
		"groupid":    groupid,
		"reason":     reason,
		"reasonhash": reasonHash,
	}); err != nil {
		stdlog.Printf("[ReferToSupport] queue failed for chat %d by %d: %v", chatid, myid, err)
		return fiber.NewError(fiber.StatusInternalServerError, "Couldn't refer this chat, please try again")
	}

	return c.JSON(fiber.Map{"ret": 0, "status": "Success"})
}

// handleReportNoGroup queues a report to the central spam team for a User2User
// chat whose participants share no Freegle group (so it can't be routed to a
// community's moderators). The server re-checks "no common group" so a client
// cannot misuse this to bypass community routing.
func handleReportNoGroup(c *fiber.Ctx, db *gorm.DB, myid uint64, req ChatRoomPostRequest) error {
	if req.ID == 0 {
		return fiber.NewError(fiber.StatusBadRequest, "Chat ID required")
	}
	if req.Reason == "" {
		return fiber.NewError(fiber.StatusBadRequest, "Reason required")
	}

	var room ChatRoom
	db.Table("chat_rooms").Select("id, chattype, user1, user2").Where("id = ?", req.ID).Scan(&room)
	if room.ID == 0 {
		return fiber.NewError(fiber.StatusNotFound, "Chat not found")
	}
	if room.User1 != myid && room.User2 != myid {
		return fiber.NewError(fiber.StatusForbidden, "Not a member of this chat")
	}
	if room.Chattype != utils.CHAT_TYPE_USER2USER {
		return fiber.NewError(fiber.StatusBadRequest, "Only a chat between members can be reported this way")
	}

	// Re-check that there really is no group in common; if there is, the client
	// should have used the normal group-routed report flow.
	var common int64
	db.Table("memberships m1").
		Select("COUNT(*)").
		Joins("INNER JOIN memberships m2 ON m1.groupid = m2.groupid").
		Where("m1.userid = ? AND m2.userid = ?", room.User1, room.User2).
		Scan(&common)
	if common > 0 {
		return fiber.NewError(fiber.StatusBadRequest, "Groups in common exist; use the normal report flow")
	}

	db.Table("background_tasks").Create(map[string]interface{}{
		"task_type": "email_chat_spam_report",
		"data": gorm.Expr("JSON_OBJECT('chatid', ?, 'userid', ?, 'reason', ?, 'comment', ?)",
			req.ID, myid, req.Reason, req.Comment),
	})

	return c.JSON(fiber.Map{"ret": 0, "status": "Success"})
}

func handleAllSeen(c *fiber.Ctx, db *gorm.DB, myid uint64, modtools bool) error {
	// Mark chat messages as seen, scoped to the chats the caller's client actually
	// shows. The ModTools "Mark all read" button sits above a list of moderator
	// chats (User2Mod/Mod2Mod), so it must not also clear the moderator's personal
	// member chats - doing so silently suppresses the FD unread badge for messages
	// they have never read.
	if modtools {
		// countUnseenMT uses LEFT JOIN chat_roster with COALESCE(lastmsgseen, 0), so
		// moderator-visible chats without a roster row are treated as fully unread.
		// Update existing roster rows and insert a seen pointer for chats that have
		// none, so the MT badge is guaranteed to clear.
		modChatIDs := getModeratorChatIDs(db, myid, []string{utils.CHAT_TYPE_USER2MOD, utils.CHAT_TYPE_MOD2MOD}, "", 0)
		if len(modChatIDs) > 0 {
			// modChatIDs is bound
			// directly as a []uint64 slice - GORM expands "IN ?" the same way
			// as any other IN-list conversion in this codebase - rather than
			// spliced as literal decimal text via joinIDs, which had no fixed
			// golden for the extractor to record.
			db.Table("chat_roster").
				Where("userid = ? AND chatid IN ?", myid, modChatIDs).
				Update("lastmsgseen", gorm.Expr("(SELECT COALESCE(MAX(id), 0) FROM chat_messages WHERE chatid = chat_roster.chatid)"))

			// The sibling UPDATE above
			// keeps its literal idlist text unchanged, but this INSERT ... SELECT
			// binds modChatIDs directly as a slice - GORM expands "IN (?)" from a
			// slice bind the same way it does for any other IN-list conversion in
			// this codebase, so there is no longer a runtime-varying text shape to
			// record (the manifest's old golden had an unresolved "{{expr}}" for
			// exactly this reason).
			database.InsertSelect(db, "chat_roster",
				"(chatid, userid, lastmsgseen, date) "+
					"SELECT cr.id, ?, COALESCE((SELECT MAX(id) FROM chat_messages WHERE chatid = cr.id), 0), NOW() "+
					"FROM chat_rooms cr "+
					"WHERE cr.id IN (?) "+
					"AND NOT EXISTS (SELECT 1 FROM chat_roster r2 WHERE r2.chatid = cr.id AND r2.userid = ?)",
				myid, modChatIDs, myid)
		}
	} else {
		// FD: chats the user participates in - User2User, plus User2Mod chats they
		// opened. Mod-side roster rows (Mod2Mod, or User2Mod where the user is the
		// moderator rather than user1) are left alone.
		db.Table("chat_roster").
			Where("userid = ? AND chatid IN (SELECT id FROM chat_rooms WHERE (user1 = ? OR user2 = ?) AND chattype IN (?, ?))",
				myid, myid, myid, utils.CHAT_TYPE_USER2USER, utils.CHAT_TYPE_USER2MOD).
			Update("lastmsgseen", gorm.Expr("(SELECT COALESCE(MAX(id), 0) FROM chat_messages WHERE chatid = chat_roster.chatid)"))

		// V1 parity: chats with no roster row yet (e.g. a brand-new conversation the
		// user has never opened) also count as unread, so give them a seen pointer.
		database.InsertSelect(db, "chat_roster",
			"(chatid, userid, lastmsgseen, date) "+
				"SELECT cr.id, ?, COALESCE((SELECT MAX(id) FROM chat_messages WHERE chatid = cr.id), 0), NOW() "+
				"FROM chat_rooms cr "+
				"WHERE (cr.user1 = ? OR cr.user2 = ?) AND cr.chattype IN (?, ?) "+
				"AND NOT EXISTS (SELECT 1 FROM chat_roster r2 WHERE r2.chatid = cr.id AND r2.userid = ?)",
			myid, myid, myid, utils.CHAT_TYPE_USER2USER, utils.CHAT_TYPE_USER2MOD, myid)
	}

	return c.JSON(fiber.Map{"ret": 0, "status": "Success"})
}

func getOtherUser(room ChatRoom, myid uint64) uint64 {
	if room.User1 == myid {
		return room.User2
	}
	return room.User1
}

// countUnseenMT returns the count of unseen messages across moderator chats.
func countUnseenMT(c *fiber.Ctx, myid uint64, chattypes []string) error {
	db := database.DBConn

	chatIDs := getModeratorChatIDs(db, myid, chattypes, "", 0)
	if len(chatIDs) == 0 {
		return c.JSON(fiber.Map{"ret": 0, "status": "Success", "count": 0})
	}

	activeSince := time.Now().AddDate(0, 0, -chatActiveLimitMT).Format("2006-01-02")

	// chatIDs is bound directly as
	// a []uint64 slice rather than spliced as literal decimal text via
	// joinIDs.
	var count int64
	db.Table("chat_messages").
		Joins("INNER JOIN users ON users.id = chat_messages.userid").
		Joins("LEFT JOIN chat_roster ON chat_roster.chatid = chat_messages.chatid AND chat_roster.userid = ?", myid).
		Where("chat_messages.chatid IN ? "+
			"AND chat_messages.userid != ? "+
			"AND chat_messages.reviewrequired = 0 "+
			"AND chat_messages.reviewrejected = 0 "+
			"AND chat_messages.processingsuccessful = 1 "+
			"AND chat_messages.id > COALESCE(chat_roster.lastmsgseen, 0) "+
			"AND chat_messages.date >= ? "+
			"AND users.deleted IS NULL",
			chatIDs, myid, activeSince).
		Count(&count)

	return c.JSON(fiber.Map{"ret": 0, "status": "Success", "count": count})
}

// ModeratorUser2ModChatIDs returns the member-to-volunteers chats that myid can see and has not closed: every one in
// the communities they moderate, and their own in the communities where they are an ordinary member. activeOnly leaves
// out the communities where they are a backup volunteer.
//
// The communities are found first and given to the chat query as values. MySQL can then go straight to each one's
// recent chats in the (groupid, latestmessage, chattype) index. If the chat query joins memberships itself, MySQL reads
// either every community's recent chats or the whole history of the volunteer's communities.
func ModeratorUser2ModChatIDs(db *gorm.DB, myid uint64, activeOnly bool, activeSince string) []uint64 {
	var memberships []struct {
		Groupid uint64
		Role    string
	}
	mine := db.Table("memberships").Select("groupid, role").Where("userid = ?", myid)
	if activeOnly {
		mine = mine.Where("(settings IS NULL OR LOCATE('\"active\"', settings) = 0 OR LOCATE('\"active\":1', settings) > 0)")
	}
	mine.Scan(&memberships)

	var moderates, belongs []uint64
	for _, m := range memberships {
		if m.Role == utils.ROLE_MODERATOR || m.Role == utils.ROLE_OWNER {
			moderates = append(moderates, m.Groupid)
		} else {
			belongs = append(belongs, m.Groupid)
		}
	}

	openChats := func(groups []uint64) *gorm.DB {
		return db.Table("chat_rooms").
			Select("chat_rooms.id").
			Joins("LEFT JOIN chat_roster ON chat_roster.userid = ? AND chat_rooms.id = chat_roster.chatid", myid).
			Where("chat_rooms.groupid IN ?", groups).
			Where("chat_rooms.chattype = ? AND chat_rooms.latestmessage >= ?", utils.CHAT_TYPE_USER2MOD, activeSince).
			Where("(chat_roster.status IS NULL OR chat_roster.status != ?)", utils.CHAT_STATUS_CLOSED)
	}

	var ids, own []uint64
	if len(moderates) > 0 {
		openChats(moderates).Scan(&ids)
	}
	if len(belongs) > 0 {
		openChats(belongs).Where("chat_rooms.user1 = ?", myid).Scan(&own)
	}
	return append(ids, own...)
}

// getModeratorChatIDs returns chat room IDs visible to a moderator for the given chat types.
func getModeratorChatIDs(db *gorm.DB, myid uint64, chattypes []string, search string, age int) []uint64 {
	activeDays := chatActiveLimitMT
	if age > 0 {
		activeDays = age
	}
	activeSince := time.Now().AddDate(0, 0, -activeDays).Format("2006-01-02")

	var allIDs []uint64

	// Filter to exclude chats where all messages are held for review (likely spam).
	// The countq and activeq fragment strings that used to live here are gone:
	// each branch below now builds its own conditions through the GORM chain,
	// so the shared strings had no remaining reader and left the package
	// failing to compile.
	//
	// The backup-mod filter they carried is unchanged - a member with
	// active:0 in their membership settings is still excluded unless a specific
	// chat is being searched for, which is now expressed as a conditional
	// .Where on each chain and declared as two shapes per site in the retired
	// ormharness's shapes.json (removed in d22ba1d6c).
	for _, ct := range chattypes {
		var ids []uint64

		switch ct {
		case utils.CHAT_TYPE_MOD2MOD:
			// activeq
			// is only appended when search=="", so this statement has exactly 2
			// possible rendered forms, both proven by the retired ormharness
			// (shapes.json / TestTier3Shapes_35023816be21, removed in
			// d22ba1d6c).
			// The WHERE is built as a single string and passed to ONE Where()
			// call: GORM's clause.Where wraps any fragment containing
			// "AND"/"OR" in an extra paren pair once there is more than one
			// Where expression to combine (clause/where.go buildExprs), which
			// would diverge from the golden.
			mod2modWhere := "memberships.userid = ? AND memberships.role IN (?, ?)"
			mod2modArgs := []interface{}{myid, utils.ROLE_MODERATOR, utils.ROLE_OWNER}
			if search == "" {
				mod2modWhere += " AND (memberships.settings IS NULL OR LOCATE('\"active\"', memberships.settings) = 0 OR LOCATE('\"active\":1', memberships.settings) > 0)"
			}
			mod2modWhere += " AND chat_rooms.chattype = ? AND (chat_roster.status IS NULL OR chat_roster.status != ?) " +
				"AND chat_rooms.latestmessage >= ? AND (chat_rooms.msgvalid + chat_rooms.msginvalid = 0 OR chat_rooms.msgvalid > 0)"
			mod2modArgs = append(mod2modArgs, utils.CHAT_TYPE_MOD2MOD, utils.CHAT_STATUS_CLOSED, activeSince)

			db.Table("chat_rooms").
				Select("DISTINCT chat_rooms.id").
				Joins("INNER JOIN memberships ON chat_rooms.groupid = memberships.groupid").
				Joins("LEFT JOIN chat_roster ON chat_roster.userid = ? AND chat_rooms.id = chat_roster.chatid", myid).
				Where(mod2modWhere, mod2modArgs...).
				Scan(&ids)

		case utils.CHAT_TYPE_USER2MOD:
			// User2Mod chats on modtools are not subject to the count query filter.
			ids = ModeratorUser2ModChatIDs(db, myid, search == "", activeSince)
		}

		allIDs = append(allIDs, ids...)
	}

	// Apply search filter if provided.
	if search != "" && len(allIDs) > 0 {
		// allIDs is bound directly
		// as a []uint64 slice rather than spliced as literal decimal text
		// via joinIDs.
		searchLike := "%" + search + "%"
		var filteredIDs []uint64
		db.Table("chat_rooms").
			Select("DISTINCT chat_rooms.id").
			Joins("LEFT JOIN chat_messages ON chat_messages.chatid = chat_rooms.id").
			Joins("LEFT JOIN users u1 ON u1.id = chat_rooms.user1").
			Joins("LEFT JOIN users u2 ON u2.id = chat_rooms.user2").
			Joins("LEFT JOIN users_emails ue1 ON ue1.userid = chat_rooms.user1").
			Joins("LEFT JOIN users_emails ue2 ON ue2.userid = chat_rooms.user2").
			Where("chat_rooms.id IN ? "+
				"AND (chat_messages.message LIKE ? OR u1.fullname LIKE ? OR u2.fullname LIKE ? "+
				"OR u1.firstname LIKE ? OR u2.firstname LIKE ? "+
				"OR ue1.email LIKE ? OR ue2.email LIKE ?)",
				allIDs, searchLike, searchLike, searchLike, searchLike, searchLike, searchLike, searchLike).
			Scan(&filteredIDs)
		return filteredIDs
	}

	return allIDs
}

// getChatName returns a display name for a chat room based on type.
// For User2Mod chats, returns the member's name (not the group name) so mods
// can see who they're chatting with in the ModTools chat list.
func getChatName(db *gorm.DB, chattype string, groupid uint64, user1 uint64, user2 uint64, myid uint64) string {
	switch chattype {
	case utils.CHAT_TYPE_USER2MOD:
		// if I'm the member (user1), show "GroupName Volunteers".
		// If I'm a mod, show "MemberName on GroupName".
		if user1 == myid {
			if groupid > 0 {
				var nameshort string
				db.Table("groups").Select("COALESCE(namefull, nameshort)").Where("id = ?", groupid).Scan(&nameshort)
				if nameshort != "" {
					return nameshort + " Volunteers"
				}
			}
		} else if user1 > 0 {
			var fullname string
			db.Table("users").Select(utils.UserNameSQL).Where("id = ?", user1).Scan(&fullname)
			if fullname != "" {
				if groupid > 0 {
					var groupname string
					db.Table("groups").Select("COALESCE(namefull, nameshort)").Where("id = ?", groupid).Scan(&groupname)
					if groupname != "" {
						return fullname + " on " + groupname
					}
				}
				return fullname
			}
		}
	case utils.CHAT_TYPE_MOD2MOD:
		if groupid > 0 {
			var nameshort string
			db.Table("groups").Select("nameshort").Where("id = ?", groupid).Scan(&nameshort)
			if nameshort != "" {
				return nameshort + " Mods"
			}
		}
	default:
		otheruid := user2
		if user1 != myid {
			otheruid = user1
		}
		if otheruid > 0 {
			var fullname string
			db.Table("users").Select(utils.UserNameSQL).Where("id = ?", otheruid).Scan(&fullname)
			if fullname != "" {
				return fullname
			}
		}
	}
	return ""
}

// joinIDs is no longer used - both call sites (handleAllSeen and
// getModeratorChatIDs' search branch) were converted to bind their id slice
// directly instead: ORM migration sites 3519e352775b and d44b753b35c8
// (tier9). listChats' idlist (a different, inline
// "("+strings.Join(ids,",")+")" construction) is unrelated to this helper.

// ChatRoomListFrom is the FROM/JOIN list (and room restriction) of the chat room list query,
// named so that the property the select list depends on can be asserted in a test instead of
// assumed.
//
// That property: every join here yields AT MOST ONE row per chat room. `groups`, `users` and
// `messages` join on their primary keys; i1, i2, i3, the latest-message join and rcm each match a
// primary key against a scalar (SELECT ... ORDER BY ... LIMIT 1). Nothing can fan out, which is
// why the select list above runs without DISTINCT. TestChatRoomListJoinsYieldOneRowPerRoom stacks
// extra rows on every one of those tables and checks the row count does not move.
//
// It used to carry SELECT DISTINCT. The keyword removed nothing - it cannot, given the joins -
// but it bought a temporary table and a sort of ~20 wide columns, including two JSON_EXTRACTs
// and several correlated COUNT(*) subqueries, on all 926,265 calls a day. It was the single
// largest consumer on db3 at 0.39 cores continuously; dropping it measured 621ms -> 86ms across
// 15 members with 5 to 57 rooms, with zero row-count differences.
//
// Binds three parameters, all the viewer's own id, in this order:
//  1. the latest-deliverable-message join - "... OR it is my own message"
//  2. the rcm snippet join - the same "or my own message" arm
//  3. the rcm snippet join - its trailing "OR userid = ?"
func ChatRoomListFrom(idlist string) string {
	return "FROM chat_rooms " +
		"LEFT JOIN `groups` ON groups.id = chat_rooms.groupid " +
		"LEFT JOIN users u1 ON chat_rooms.user1 = u1.id " +
		"LEFT JOIN users u2 ON chat_rooms.user2 = u2.id " +
		// Profile image join must match GetProfileRecord() logic: latest image
		// (ORDER BY id DESC LIMIT 1) so the icon is identical to what the user
		// store returns. Users may have multiple images; picking an arbitrary
		// one causes avatar mismatch between chat list and chat header (#281).
		"LEFT JOIN users_images i1 ON i1.id = (SELECT id FROM users_images WHERE userid = u1.id ORDER BY id DESC LIMIT 1) " +
		"LEFT JOIN users_images i2 ON i2.id = (SELECT id FROM users_images WHERE userid = u2.id ORDER BY id DESC LIMIT 1) " +
		"LEFT JOIN groups_images i3 ON i3.id = (SELECT id FROM groups_images WHERE groupid = chat_rooms.groupid ORDER BY id DESC LIMIT 1) " +
		"LEFT JOIN chat_messages ON chat_messages.id = " + newestMessageInRoom(deliverableSQL) +
		"LEFT JOIN messages ON messages.id = chat_messages.refmsgid " +
		// The trailing `OR cm.userid = ?` still lets the sender see their own message in the snippet,
		// matching FetchChatMessages.
		"LEFT JOIN chat_messages rcm ON rcm.id = " + newestMessageInRoom(deliverableSQL+" OR cm.userid = ?") +
		"WHERE chat_rooms.id IN " + idlist
}

// deliverableSQL is the test for whether the viewer may see the chat message cm. A reply held because the post
// has not yet rippled to the replier's area must not be the poster's snippet. Binds the viewer's id.
const deliverableSQL = "cm.reviewrequired = 0 AND cm.reviewrejected = 0 AND (cm.processingsuccessful = 1 OR cm.userid = ?) " +
	"AND NOT EXISTS (SELECT 1 FROM rippling_held_replies rhr WHERE rhr.chatmsgid = cm.id AND rhr.status <> 'released')"

// newestMessageInRoom is a subquery for the id of the newest message in chat_rooms.id that meets where.
//
// The chatid in the ORDER BY looks pointless, as there is only one, but with it MySQL can walk the
// chatmax index (chatid, id, ...) back from the end and stop at the first match. Ordered by id alone,
// or left to choose another index, it reads every message in the room and sorts them, on each poll:
// 730ms on production for a member whose chats with volunteers go back to 2021, and 12ms this way.
func newestMessageInRoom(where string) string {
	return "(SELECT cm.id FROM chat_messages cm FORCE INDEX (chatmax) WHERE cm.chatid = chat_rooms.id AND (" + where + ") " +
		"ORDER BY cm.chatid DESC, cm.id DESC LIMIT 1) "
}

// ensureRosterRow gives a chat participant a roster row if they have none. The
// chat mailer only emails people on the roster and marking a chat read only
// updates an existing row, so a participant without one never hears a reply.
// Old account merges moved rooms without their rows; opening or writing in a
// room puts the participant back. An existing row is left exactly as it is.
func ensureRosterRow(db *gorm.DB, chatID uint64, userID uint64) {
	db.Table("chat_roster").Clauses(clause.Insert{Modifier: "IGNORE"}).Create(map[string]interface{}{
		"chatid": chatID, "userid": userID, "status": utils.CHAT_STATUS_ONLINE,
	})
}
