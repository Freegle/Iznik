package member

import (
	"strconv"
	"strings"
	"time"

	"github.com/freegle/iznik-server-go/auth"
	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/lockdown"
	"github.com/freegle/iznik-server-go/log"
	"github.com/freegle/iznik-server-go/message"
	"github.com/freegle/iznik-server-go/user"
	"github.com/freegle/iznik-server-go/utils"
	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"
)

// MemberSummary is a row in the /modtools/members list. It is deliberately
// lighter than the full user.User returned by GetMember - just enough for
// the ModTools home page lists (new/flagged/banned/search).
type MemberSummary struct {
	ID          uint64    `json:"id"`
	Displayname string    `json:"displayname"`
	Added       time.Time `json:"added"`
	Flagreason  *string   `json:"flagreason,omitempty"`
}

// RelatedPair is a row of the filter=related list: two accounts that may be one person. The id
// is the users_related row, which the ModTools card uses to ask or ignore.
type RelatedPair struct {
	ID     uint64  `json:"id"`
	User1  uint64  `json:"user1"`
	User2  uint64  `json:"user2"`
	Reason *string `json:"reason,omitempty"`
}

// displaynameExpr is the standard "look up another member's name by id"
// SQL expression, matching the precedent used repeatedly in dashboard.go
// and team.go. It deliberately doesn't use user.GetUserById's heavier,
// side-effecting logic (InventName etc) which is unsuitable for list rows.
const displaynameExpr = "COALESCE(fullname, firstname, lastname, 'Unknown')"

// likeEscaper makes a search term safe to put inside a LIKE pattern.
var likeEscaper = strings.NewReplacer("\\", "\\\\", "%", "\\%", "_", "\\_")

// ListMembers handles GET /modtools/members - national member lists for
// ModTools (replaces the old per-group pending/spam member lists).
//
// @Summary List members for ModTools
// @Tags member
// @Produce json
// @Param filter query string false "new|flagged|banned|search|related"
// @Param q query string false "Search term (filter=search only)"
// @Param since query integer false "Hours to look back (new/flagged only)"
// @Success 200 {object} map[string]interface{}
// @Router /modtools/members [get]
func ListMembers(c *fiber.Ctx) error {
	myid := user.WhoAmI(c)
	if myid == 0 {
		return fiber.NewError(fiber.StatusUnauthorized, "Not logged in")
	}

	if !auth.IsModerator(myid) {
		return fiber.NewError(fiber.StatusForbidden, "Must be a moderator")
	}

	db := database.DBConn

	filter := c.Query("filter", "new")

	sinceHours := 24
	if s := c.Query("since"); s != "" {
		if v, err := strconv.Atoi(s); err == nil && v > 0 {
			sinceHours = v
		}
	}

	cutoff := time.Now().Add(-time.Duration(sinceHours) * time.Hour)

	if filter == "related" {
		return listRelated(c, db)
	}

	q := db.Table("users").
		Select("id, " + displaynameExpr + " AS displayname, added, reviewreason AS flagreason")

	switch filter {
	case "flagged":
		q = q.Where("reviewrequestedat IS NOT NULL AND (reviewedat IS NULL OR reviewrequestedat > reviewedat) AND deleted IS NULL").
			Where("reviewrequestedat >= ?", cutoff).
			Order("reviewrequestedat DESC")
	case "banned":
		q = q.Where("banned IS NOT NULL AND deleted IS NULL").
			Order("banned DESC")
	case "search":
		term := c.Query("q")
		if term == "" {
			return fiber.NewError(fiber.StatusBadRequest, "q is required for filter=search")
		}
		// % and _ in the term are literal characters, not wildcards.
		escaped := likeEscaper.Replace(term)
		like := "%" + escaped + "%"
		// The address lives in users_emails. It is matched from the start of the address. A
		// term that looks like a domain (it has a dot or starts with @) is also matched from the
		// end through the reversed column that exists for domain search, so both use an index.
		// The name is matched anywhere.
		emailWhere := "email LIKE ?"
		emailArgs := []interface{}{escaped + "%"}
		if strings.Contains(term, ".") || strings.HasPrefix(term, "@") {
			emailWhere += " OR backwards LIKE ?"
			emailArgs = append(emailArgs, likeEscaper.Replace(user.ReverseString(strings.ToLower(term)))+"%")
		}
		args := append([]interface{}{like, like, like}, emailArgs...)
		q = q.Where("deleted IS NULL AND (fullname LIKE ? OR firstname LIKE ? OR lastname LIKE ? "+
			"OR id IN (SELECT userid FROM users_emails WHERE "+emailWhere+"))", args...).
			Order("added DESC")
	default:
		filter = "new"
		q = q.Where("added >= ? AND deleted IS NULL", cutoff).
			Order("added DESC")
	}

	var members []MemberSummary
	if err := q.Limit(200).Scan(&members).Error; err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Database error listing members")
	}

	if members == nil {
		members = make([]MemberSummary, 0)
	}

	// Ratings review (Thumbs Up/Down feedback) is a separate, not-yet-migrated
	// ModTools page (members/feedback.vue, still on the old groupid-based
	// contract) - the home page never reads this field. Return an empty,
	// contract-shaped array rather than block on that page's redesign.
	ratings := make([]interface{}, 0)

	return c.JSON(fiber.Map{
		"members": members,
		"ratings": ratings,
	})
}

// GetMember handles GET /modtools/members/:id - a single member's full
// details for the ModTools member card.
//
// @Summary Get a specific member
// @Tags member
// @Produce json
// @Param id path integer true "Member ID"
// @Success 200 {object} map[string]interface{}
// @Router /modtools/members/{id} [get]
func GetMember(c *fiber.Ctx) error {
	myid := user.WhoAmI(c)
	if myid == 0 {
		return fiber.NewError(fiber.StatusUnauthorized, "Not logged in")
	}

	if !auth.IsModerator(myid) {
		return fiber.NewError(fiber.StatusForbidden, "Must be a moderator")
	}

	id, err := strconv.ParseUint(c.Params("id"), 10, 64)
	if err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "Invalid id")
	}

	u := user.GetUserById(id, myid)

	if u.ID != id {
		return fiber.NewError(fiber.StatusNotFound, "Member not found")
	}

	return c.JSON(fiber.Map{
		"member": u,
	})
}

type banRequest struct {
	Reason string `json:"reason"`
}

// memberTarget is the account a ban, unban or posting status change acts on.
type memberTarget struct {
	ID         uint64
	Systemrole string
	Bannedby   *uint64
}

// mayActOn applies the rules every ban, unban and posting status change shares: never on
// yourself, the account must exist, and only an Admin acts on a Moderator, Support or Admin
// account.
func mayActOn(db *gorm.DB, myid uint64, id uint64) (memberTarget, error) {
	var target memberTarget
	if id == myid {
		return target, fiber.NewError(fiber.StatusBadRequest, "You cannot do this to your own account")
	}
	if err := db.Table("users").Select("id, systemrole, bannedby").Where("id = ? AND deleted IS NULL", id).Scan(&target).Error; err != nil {
		return target, fiber.NewError(fiber.StatusInternalServerError, "Database error looking up member")
	}
	if target.ID == 0 {
		return target, fiber.NewError(fiber.StatusNotFound, "Member not found")
	}
	if target.Systemrole != utils.SYSTEMROLE_USER && !auth.IsAdmin(myid) {
		return target, fiber.NewError(fiber.StatusForbidden, "Only an admin can do this to a moderator, support or admin account")
	}
	return target, nil
}

// BanMember handles POST /modtools/members/:id/ban.
//
// @Summary Ban a member
// @Tags member
// @Produce json
// @Param id path integer true "Member ID"
// @Success 200 {object} map[string]interface{}
// @Router /modtools/members/{id}/ban [post]
func BanMember(c *fiber.Ctx) error {
	myid := user.WhoAmI(c)
	if myid == 0 {
		return fiber.NewError(fiber.StatusUnauthorized, "Not logged in")
	}

	if !auth.IsModerator(myid) {
		return fiber.NewError(fiber.StatusForbidden, "Must be a moderator")
	}

	if lockdown.GateMod(c, myid) {
		return nil
	}

	id, err := strconv.ParseUint(c.Params("id"), 10, 64)
	if err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "Invalid id")
	}

	var req banRequest
	_ = c.BodyParser(&req)

	db := database.DBConn

	if _, err := mayActOn(db, myid, id); err != nil {
		return err
	}

	// The ban and the withdrawal of the member's posts stand or fall together. A ban stops
	// someone posting, so the posts already up come down too.
	var withdrawn []uint64
	if err := db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Table("users").Where("id = ?", id).
			Updates(map[string]interface{}{
				"banned":   gorm.Expr("NOW()"),
				"bannedby": myid,
			}).Error; err != nil {
			return err
		}
		var err error
		withdrawn, err = message.WithdrawPostsOnBan(tx, id, myid)
		return err
	}); err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to ban member")
	}

	// Queued only once the ban has committed.
	message.QueueFreebieAlertsRemoved(withdrawn)

	reason := req.Reason
	log.Log(log.LogEntry{
		Type:    log.LOG_TYPE_USER,
		Subtype: log.LOG_SUBTYPE_BANNED,
		User:    &id,
		Byuser:  &myid,
		Text:    &reason,
	})

	return c.JSON(fiber.Map{"ret": 0, "status": "Success"})
}

// UnbanMember handles DELETE /modtools/members/:id/ban.
//
// @Summary Unban a member
// @Tags member
// @Produce json
// @Param id path integer true "Member ID"
// @Success 200 {object} map[string]interface{}
// @Router /modtools/members/{id}/ban [delete]
func UnbanMember(c *fiber.Ctx) error {
	myid := user.WhoAmI(c)
	if myid == 0 {
		return fiber.NewError(fiber.StatusUnauthorized, "Not logged in")
	}

	if !auth.IsModerator(myid) {
		return fiber.NewError(fiber.StatusForbidden, "Must be a moderator")
	}

	if lockdown.GateMod(c, myid) {
		return nil
	}

	id, err := strconv.ParseUint(c.Params("id"), 10, 64)
	if err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "Invalid id")
	}

	db := database.DBConn

	target, err := mayActOn(db, myid, id)
	if err != nil {
		return err
	}
	// A ban an Admin made is lifted only by an Admin.
	if target.Bannedby != nil && *target.Bannedby != myid && auth.IsAdmin(*target.Bannedby) && !auth.IsAdmin(myid) {
		return fiber.NewError(fiber.StatusForbidden, "Only an admin can lift a ban an admin made")
	}

	db.Table("users").Where("id = ?", id).
		Updates(map[string]interface{}{
			"banned":   gorm.Expr("NULL"),
			"bannedby": gorm.Expr("NULL"),
		})

	log.Log(log.LogEntry{
		Type:    log.LOG_TYPE_USER,
		Subtype: log.LOG_SUBTYPE_UNBANNED,
		User:    &id,
		Byuser:  &myid,
	})

	return c.JSON(fiber.Map{"ret": 0, "status": "Success"})
}

type patchMemberRequest struct {
	Postingstatus *string `json:"postingstatus"`
}

// PatchMember handles PATCH /modtools/members/:id.
//
// @Summary Update a member (posting status)
// @Tags member
// @Produce json
// @Param id path integer true "Member ID"
// @Success 200 {object} map[string]interface{}
// @Router /modtools/members/{id} [patch]
func PatchMember(c *fiber.Ctx) error {
	myid := user.WhoAmI(c)
	if myid == 0 {
		return fiber.NewError(fiber.StatusUnauthorized, "Not logged in")
	}

	if !auth.IsModerator(myid) {
		return fiber.NewError(fiber.StatusForbidden, "Must be a moderator")
	}

	if lockdown.GateMod(c, myid) {
		return nil
	}

	id, err := strconv.ParseUint(c.Params("id"), 10, 64)
	if err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "Invalid id")
	}

	var req patchMemberRequest
	if err := c.BodyParser(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "Invalid request")
	}

	if req.Postingstatus == nil {
		return fiber.NewError(fiber.StatusBadRequest, "postingstatus is required")
	}

	switch *req.Postingstatus {
	case utils.POSTINGSTATUS_MODERATED, utils.POSTINGSTATUS_DEFAULT, utils.POSTINGSTATUS_PROHIBITED, utils.POSTINGSTATUS_UNMODERATED:
		// valid
	default:
		return fiber.NewError(fiber.StatusBadRequest, "Invalid postingstatus")
	}

	db := database.DBConn

	if _, err := mayActOn(db, myid, id); err != nil {
		return err
	}

	db.Table("users").Where("id = ?", id).Update("postingstatus", *req.Postingstatus)

	log.Log(log.LogEntry{
		Type:    log.LOG_TYPE_USER,
		Subtype: log.LOG_SUBTYPE_OUR_POSTING_STATUS,
		User:    &id,
		Byuser:  &myid,
		Text:    req.Postingstatus,
	})

	return c.JSON(fiber.Map{"ret": 0, "status": "Success"})
}

// ClearFlag handles POST /modtools/members/:id/flag/clear - dismisses a
// member from the Flagged members list without banning them.
//
// @Summary Clear a member's flag
// @Tags member
// @Produce json
// @Param id path integer true "Member ID"
// @Success 200 {object} map[string]interface{}
// @Router /modtools/members/{id}/flag/clear [post]
func ClearFlag(c *fiber.Ctx) error {
	myid := user.WhoAmI(c)
	if myid == 0 {
		return fiber.NewError(fiber.StatusUnauthorized, "Not logged in")
	}

	if !auth.IsModerator(myid) {
		return fiber.NewError(fiber.StatusForbidden, "Must be a moderator")
	}

	id, err := strconv.ParseUint(c.Params("id"), 10, 64)
	if err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "Invalid id")
	}

	db := database.DBConn

	// Matches the spammembers predicate in session.go: a member drops out of
	// the flagged filter once reviewedat is not older than reviewrequestedat.
	db.Table("users").Where("id = ?", id).Update("reviewedat", gorm.Expr("NOW()"))

	log.Log(log.LogEntry{
		Type:    log.LOG_TYPE_USER,
		Subtype: log.LOG_SUBTYPE_FLAG_CLEARED,
		User:    &id,
		Byuser:  &myid,
	})

	return c.JSON(fiber.Map{"ret": 0, "status": "Success"})
}

// listRelated is the filter=related list: pairs of ordinary accounts nobody has dealt with yet.
// It uses the same terms as the relatedmembers work count in the session, so the badge and the
// list agree: a pair across the TrashNothing line is left out because the merge would be
// refused, and both accounts must have a login.
func listRelated(c *fiber.Ctx, db *gorm.DB) error {
	mergeable := user.MergeableSidesSQL("u1", "u2")

	var pairs []RelatedPair
	if err := db.Table("users_related ur").
		Select("ur.id, ur.user1, ur.user2, ur.reason").
		Joins("INNER JOIN users u1 ON ur.user1 = u1.id AND u1.deleted IS NULL AND u1.systemrole = ?", utils.SYSTEMROLE_USER).
		Joins("INNER JOIN users u2 ON ur.user2 = u2.id AND u2.deleted IS NULL AND u2.systemrole = ?", utils.SYSTEMROLE_USER).
		Where("ur.user1 < ur.user2 AND ur.notified = 0 AND " + mergeable + " " +
			"AND (SELECT COUNT(*) FROM users_logins WHERE userid = ur.user1) > 0 " +
			"AND (SELECT COUNT(*) FROM users_logins WHERE userid = ur.user2) > 0").
		Order("ur.id DESC").
		Limit(200).
		Scan(&pairs).Error; err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Database error listing related members")
	}

	if pairs == nil {
		pairs = make([]RelatedPair, 0)
	}

	return c.JSON(fiber.Map{
		"members": pairs,
		"ratings": make([]interface{}, 0),
	})
}
