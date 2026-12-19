package merge

import (
	"crypto/rand"
	"encoding/hex"
	"log"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/freegle/iznik-server-go/auth"
	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/queue"
	"github.com/freegle/iznik-server-go/user"
	"github.com/freegle/iznik-server-go/utils"
	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"
)

type loginRow struct {
	ID         uint64     `json:"id"`
	UserID     uint64     `json:"userid"`
	Type       string     `json:"type"`
	UID        string     `json:"uid"`
	Added      *time.Time `json:"added"`
	LastAccess *time.Time `json:"lastaccess"`
}

func fetchLoginsForUser(userID uint64) []loginRow {
	logins := make([]loginRow, 0)
	database.DBConn.Table("users_logins").Select("id, userid, type, CAST(uid AS CHAR) AS uid, added, lastaccess").
		Where("userid = ?", userID).Order("lastaccess DESC").Scan(&logins)
	return logins
}

// obfuscateEmail replaces the middle characters of the local part with stars.
// e.g. "test@example.com" -> "t***@example.com"
func obfuscateEmail(email string) string {
	if email == "" {
		return ""
	}

	parts := strings.SplitN(email, "@", 2)
	if len(parts) != 2 {
		return email
	}

	local := parts[0]
	domain := parts[1]

	if len(local) <= 1 {
		return local + "***@" + domain
	}

	return string(local[0]) + strings.Repeat("*", len(local)-1) + "@" + domain
}

// generateUID generates a random 32-character hex string.
func generateUID() string {
	b := make([]byte, 16)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// GetMerge handles GET /merge - fetch merge by id and uid (public access with uid).
//
// @Summary Get merge by ID and UID
// @Tags merge
// @Produce json
// @Param id query integer true "Merge ID"
// @Param uid query string true "Merge UID (secret link)"
// @Success 200 {object} map[string]interface{}
// @Router /api/merge [get]
func GetMerge(c *fiber.Ctx) error {
	id, _ := strconv.ParseUint(c.Query("id", "0"), 10, 64)
	uid := c.Query("uid", "")

	if id == 0 || uid == "" {
		return fiber.NewError(fiber.StatusBadRequest, "Missing id or uid")
	}

	db := database.DBConn

	type MergeRow struct {
		ID       uint64  `json:"id"`
		User1    uint64  `json:"user1"`
		User2    uint64  `json:"user2"`
		UID      string  `json:"uid"`
		Accepted *string `json:"accepted"`
		Rejected *string `json:"rejected"`
	}

	var m MergeRow
	db.Table("merges").Select("id, user1, user2, uid, accepted, rejected").Where("id = ? AND uid = ?", id, uid).Scan(&m)

	if m.ID == 0 {
		return fiber.NewError(fiber.StatusNotFound, "Not found")
	}

	// Get user info for both users in parallel.
	var name1, email1, name2, email2 string
	var logins1, logins2 []loginRow
	var wg sync.WaitGroup
	wg.Add(6)
	go func() {
		defer wg.Done()
		db.Table("users").Select("COALESCE(fullname, 'A freegler')").Where("id = ?", m.User1).Scan(&name1)
	}()
	go func() {
		defer wg.Done()
		db.Table("users_emails").Select("COALESCE(email, '')").Where("userid = ?", m.User1).Order("preferred DESC").Limit(1).Scan(&email1)
	}()
	go func() {
		defer wg.Done()
		db.Table("users").Select("COALESCE(fullname, 'A freegler')").Where("id = ?", m.User2).Scan(&name2)
	}()
	go func() {
		defer wg.Done()
		db.Table("users_emails").Select("COALESCE(email, '')").Where("userid = ?", m.User2).Order("preferred DESC").Limit(1).Scan(&email2)
	}()
	go func() {
		defer wg.Done()
		logins1 = fetchLoginsForUser(m.User1)
	}()
	go func() {
		defer wg.Done()
		logins2 = fetchLoginsForUser(m.User2)
	}()
	wg.Wait()

	return c.JSON(fiber.Map{
		"ret":    0,
		"status": "Success",
		"merge": fiber.Map{
			"id":  m.ID,
			"uid": m.UID,
			"user1": fiber.Map{
				"id":     m.User1,
				"name":   name1,
				"email":  obfuscateEmail(email1),
				"logins": logins1,
			},
			"user2": fiber.Map{
				"id":     m.User2,
				"name":   name2,
				"email":  obfuscateEmail(email2),
				"logins": logins2,
			},
			"accepted": m.Accepted,
			"rejected": m.Rejected,
		},
	})
}

// CreateMerge handles PUT /merge - mod creates a merge offer.
//
// @Summary Create merge offer
// @Tags merge
// @Accept json
// @Produce json
// @Security BearerAuth
// @Success 200 {object} map[string]interface{}
// @Router /api/merge [put]
func CreateMerge(c *fiber.Ctx) error {
	myid := user.WhoAmI(c)
	if myid == 0 {
		return fiber.NewError(fiber.StatusUnauthorized, "Not logged in")
	}

	// Any moderator, as for a direct merge: MayMergeAccounts below decides which accounts. Checking
	// the system role here refused a community moderator whose role had not been updated, although
	// the Related Members list offered them the pair.
	if !auth.IsModOfAnyGroup(myid) {
		return fiber.NewError(fiber.StatusForbidden, "Permission denied")
	}

	type CreateRequest struct {
		User1 uint64 `json:"user1"`
		User2 uint64 `json:"user2"`
		Email *bool  `json:"email"`
	}

	var req CreateRequest
	if strings.Contains(c.Get("Content-Type"), "application/json") {
		c.BodyParser(&req)
	}
	if req.User1 == 0 {
		req.User1, _ = strconv.ParseUint(c.FormValue("user1", c.Query("user1", "0")), 10, 64)
	}
	if req.User2 == 0 {
		req.User2, _ = strconv.ParseUint(c.FormValue("user2", c.Query("user2", "0")), 10, 64)
	}

	if req.User1 == 0 || req.User2 == 0 {
		return fiber.NewError(fiber.StatusBadRequest, "Invalid parameters")
	}

	// Accepting the offer merges the two accounts, so it follows the same rules as a moderator
	// merging them directly.
	if !user.MayMergeAccounts(myid, req.User1, req.User2) {
		return fiber.NewError(fiber.StatusForbidden, user.MayNotMergeMessage(myid))
	}

	uid := generateUID()

	db := database.DBConn
	// Plain, isolated, literal single-row
	// INSERT; id read back via GORM's map-Create "@id" writeback.
	row := map[string]interface{}{
		"user1":     req.User1,
		"user2":     req.User2,
		"offeredby": myid,
		"uid":       uid,
	}
	if err := db.Table("merges").Create(row).Error; err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Create failed")
	}
	newIDInt, _ := row["@id"].(int64)
	newID := uint64(newIDInt)

	// Queue email to both users (default true).
	sendEmail := true
	if req.Email != nil {
		sendEmail = *req.Email
	}

	if sendEmail {
		if err := queue.QueueTask(queue.TaskEmailMerge, map[string]interface{}{
			"merge_id": newID,
			"uid":      uid,
			"user1":    req.User1,
			"user2":    req.User2,
		}); err != nil {
			log.Printf("Failed to queue merge email for merge %d: %v", newID, err)
		}
	}

	// Flag related users as notified.
	db.Table("users_related").
		Where("(user1 = ? AND user2 = ?) OR (user1 = ? AND user2 = ?)", req.User1, req.User2, req.User2, req.User1).
		Update("notified", gorm.Expr("1"))

	return c.JSON(fiber.Map{"ret": 0, "status": "Success", "id": newID, "uid": uid})
}

// PostMerge handles POST /merge - accept or reject a merge (public with uid).
//
// @Summary Accept or reject merge
// @Tags merge
// @Accept json
// @Produce json
// @Success 200 {object} map[string]interface{}
// @Router /api/merge [post]
func PostMerge(c *fiber.Ctx) error {
	type ActionRequest struct {
		// The page takes id from the link's query string, so it sends it as a JSON string.
		// A plain uint64 here makes the whole body fail to parse and the request is refused.
		ID     utils.FlexUint64 `json:"id"`
		UID    string           `json:"uid"`
		User1  utils.FlexUint64 `json:"user1"`
		User2  utils.FlexUint64 `json:"user2"`
		Action string           `json:"action"`
	}

	var req ActionRequest
	if strings.Contains(c.Get("Content-Type"), "application/json") {
		c.BodyParser(&req)
	}
	if req.ID == 0 {
		id, _ := strconv.ParseUint(c.FormValue("id", c.Query("id", "0")), 10, 64)
		req.ID = utils.FlexUint64(id)
	}
	if req.UID == "" {
		req.UID = c.FormValue("uid", c.Query("uid", ""))
	}
	if req.Action == "" {
		req.Action = c.FormValue("action", c.Query("action", ""))
	}

	if req.ID == 0 || req.UID == "" || req.Action == "" {
		return fiber.NewError(fiber.StatusBadRequest, "Missing parameters")
	}

	db := database.DBConn

	// Validate merge exists and uid matches.
	type MergeRow struct {
		ID       uint64     `json:"id"`
		User1    uint64     `json:"user1"`
		User2    uint64     `json:"user2"`
		UID      string     `json:"uid"`
		Accepted *time.Time `json:"accepted"`
	}

	var m MergeRow
	db.Table("merges").Select("id, user1, user2, uid, accepted").Where("id = ? AND uid = ?", uint64(req.ID), req.UID).Scan(&m)

	if m.ID == 0 {
		return fiber.NewError(fiber.StatusNotFound, "Not found")
	}

	// Validate user1/user2 match the merge record (either order).
	if req.User1 > 0 && req.User2 > 0 {
		valid := (uint64(req.User1) == m.User1 && uint64(req.User2) == m.User2) ||
			(uint64(req.User1) == m.User2 && uint64(req.User2) == m.User1)
		if !valid {
			return fiber.NewError(fiber.StatusForbidden, "User mismatch")
		}
	}

	switch req.Action {
	case "Accept":
		// The member chose which account to keep: user1 is kept and user2 is merged into it.
		// MergeUsersTx takes the account to discard first.
		if req.User1 == 0 || req.User2 == 0 {
			return fiber.NewError(fiber.StatusBadRequest, "Missing parameters")
		}

		// An offer is accepted once; the link in the email must not merge again.
		if m.Accepted != nil {
			return fiber.NewError(fiber.StatusConflict, "This merge has already been accepted")
		}

		// Either account may already have gone, for instance merged by a moderator.
		var present int64
		db.Table("users").Where("id IN (?, ?)", uint64(req.User1), uint64(req.User2)).Count(&present)
		if present != 2 {
			return fiber.NewError(fiber.StatusNotFound, "One of those accounts no longer exists")
		}

		// A TrashNothing account is never merged (.claude/rules/conventions.md).
		if user.IsTrashNothingAccount(db, uint64(req.User1)) || user.IsTrashNothingAccount(db, uint64(req.User2)) {
			return fiber.NewError(fiber.StatusBadRequest, "A TrashNothing account can't be merged.")
		}

		// MergeUsersTx also refuses when either member has opted out of merging (canmerge).
		if err := user.MergeUsersTx(db, uint64(req.User2), uint64(req.User1), uint64(req.User1)); err != nil {
			return err
		}

		db.Table("merges").Where("id = ?", uint64(req.ID)).Update("accepted", gorm.Expr("NOW()"))
	case "Reject":
		// An offer that was accepted has merged the accounts; it cannot then be rejected.
		if m.Accepted != nil {
			return fiber.NewError(fiber.StatusConflict, "This merge has already been accepted")
		}

		db.Table("merges").Where("id = ?", uint64(req.ID)).Update("rejected", gorm.Expr("NOW()"))
	default:
		return fiber.NewError(fiber.StatusBadRequest, "Invalid action")
	}

	return c.JSON(fiber.Map{"ret": 0, "status": "Success"})
}

// DeleteMerge handles DELETE /merge - mod marks related users as notified.
//
// @Summary Delete merge / mark related notified
// @Tags merge
// @Produce json
// @Param user1 query integer true "User 1 ID"
// @Param user2 query integer true "User 2 ID"
// @Security BearerAuth
// @Success 200 {object} map[string]interface{}
// @Router /api/merge [delete]
func DeleteMerge(c *fiber.Ctx) error {
	myid := user.WhoAmI(c)
	if myid == 0 {
		return fiber.NewError(fiber.StatusUnauthorized, "Not logged in")
	}

	if !auth.IsSystemMod(myid) {
		return fiber.NewError(fiber.StatusForbidden, "Permission denied")
	}

	type DeleteRequest struct {
		User1 uint64 `json:"user1"`
		User2 uint64 `json:"user2"`
	}

	var req DeleteRequest
	if strings.Contains(c.Get("Content-Type"), "application/json") {
		c.BodyParser(&req)
	}
	if req.User1 == 0 {
		req.User1, _ = strconv.ParseUint(c.FormValue("user1", c.Query("user1", "0")), 10, 64)
	}
	if req.User2 == 0 {
		req.User2, _ = strconv.ParseUint(c.FormValue("user2", c.Query("user2", "0")), 10, 64)
	}

	if req.User1 == 0 || req.User2 == 0 {
		return fiber.NewError(fiber.StatusBadRequest, "Invalid parameters")
	}

	db := database.DBConn
	db.Table("users_related").
		Where("(user1 = ? AND user2 = ?) OR (user1 = ? AND user2 = ?)", req.User1, req.User2, req.User2, req.User1).
		Update("notified", gorm.Expr("1"))

	return c.JSON(fiber.Map{"ret": 0, "status": "Success"})
}
