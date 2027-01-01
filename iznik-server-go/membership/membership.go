package membership

import (
	"encoding/json"
	"errors"
	"fmt"
	stdlog "log"
	"strconv"
	"strings"
	"time"

	"github.com/freegle/iznik-server-go/addedorigin"
	"github.com/freegle/iznik-server-go/auth"
	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/lockdown"
	"github.com/freegle/iznik-server-go/log"
	"github.com/freegle/iznik-server-go/message"
	"github.com/freegle/iznik-server-go/modconfig"
	"github.com/freegle/iznik-server-go/modmessaging"
	"github.com/freegle/iznik-server-go/reachqueue"
	"github.com/freegle/iznik-server-go/rippling"
	"github.com/freegle/iznik-server-go/user"
	"github.com/freegle/iznik-server-go/utils"
	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// logMembershipAction inserts a mod log entry for membership actions.
func logMembershipAction(logType string, subtype string, groupid uint64, userid uint64, byuser uint64, text string) {
	var textPtr *string
	if text != "" {
		textPtr = &text
	}
	log.Log(log.LogEntry{
		Type:    logType,
		Subtype: subtype,
		Groupid: &groupid,
		User:    &userid,
		Byuser:  &byuser,
		Text:    textPtr,
	})
}

// getRoleForGroup returns the caller's role in the given group ("Owner", "Moderator", "Member"),
// or "" if not an approved member. Admin/Support users are treated as Owner.
func getRoleForGroup(myid uint64, groupid uint64) string {
	if auth.IsAdminOrSupport(myid) {
		return utils.ROLE_OWNER
	}
	db := database.DBConn
	var role string
	db.Table("memberships").Select("role").Where("userid = ? AND groupid = ? AND collection = ?",
		myid, groupid, utils.COLLECTION_APPROVED).Scan(&role)
	return role
}

// roleRank orders the roles on a community, for mayActOnMember.
func roleRank(role string) int {
	switch role {
	case utils.ROLE_OWNER:
		return 2
	case utils.ROLE_MODERATOR:
		return 1
	}
	return 0
}

// msgOnlyOwnerActsOnOwner is the refusal when a Moderator tries to change, remove or ban an Owner.
const msgOnlyOwnerActsOnOwner = "Only an owner of this community, or Support, can change, remove or ban an owner."

// mayActOnMember reports whether myid may change the role of targetid on this community, remove them
// or ban them: yes for themselves, otherwise when their own role there is at least the target's. So a
// Moderator may act on members and other Moderators, and only an Owner, Support or Admin on an Owner.
func mayActOnMember(myid, targetid, groupid uint64) bool {
	if targetid == myid {
		return true
	}

	var targetRole string
	database.DBConn.Table("memberships").Select("role").Where("userid = ? AND groupid = ?", targetid, groupid).Scan(&targetRole)

	return roleRank(getRoleForGroup(myid, groupid)) >= roleRank(targetRole)
}

// isModOfGroup checks if the caller is a Moderator or Owner of the given group,
// or has Admin/Support system role.
func isModOfGroup(myid uint64, groupid uint64) bool {
	db := database.DBConn
	if db == nil {
		return false
	}

	if auth.IsAdminOrSupport(myid) {
		return true
	}

	if groupid == 0 {
		return false
	}

	var role string
	result := db.Table("memberships").Select("role").Where("userid = ? AND groupid = ? AND collection = ?",
		myid, groupid, utils.COLLECTION_APPROVED).Scan(&role)
	if result.Error != nil {
		stdlog.Printf("Failed to check mod role for user %d group %d: %v", myid, groupid, result.Error)
		return false
	}
	return role == utils.ROLE_MODERATOR || role == utils.ROLE_OWNER
}

// isTrashNothingAccount reports whether the user is a TrashNothing member: stamped with a
// tnuserid, or with a TrashNothing address as their preferred email. A non-preferred
// TrashNothing address does not count, since volunteers may also use TrashNothing.
func isTrashNothingAccount(userid uint64) bool {
	db := database.DBConn

	var stamped int64
	db.Table("users").Where("id = ? AND tnuserid IS NOT NULL", userid).Count(&stamped)
	if stamped > 0 {
		return true
	}

	var tnPreferred int64
	db.Table("users_emails").
		Where("userid = ? AND preferred = 1 AND email LIKE ?", userid, "%@user.trashnothing.com").
		Count(&tnPreferred)
	return tnPreferred > 0
}

// PostMembershipsRequest is the body for POST /memberships (moderator actions).
type PostMembershipsRequest struct {
	Userid    uint64  `json:"userid"`
	Groupid   uint64  `json:"groupid"`
	Action    string  `json:"action"`
	Subject   *string `json:"subject"`
	Body      *string `json:"body"`
	Stdmsgid  *uint64 `json:"stdmsgid"`
	Ban       *bool   `json:"ban"`
	Happiness *string `json:"happiness"`
}

// PostMemberships handles POST /memberships - moderator actions on memberships.
// Actions: Hold, Release, Approve, Leave Approved Member, Reject,
// Delete Approved Member, Ban, Unban, ReviewHold, ReviewRelease, ReviewIgnore, HappinessReviewed.
//
// @Summary Update membership actions
// @Tags membership
// @Accept json
// @Produce json
// @Success 200 {object} map[string]interface{}
// @Router /api/memberships [post]
func PostMemberships(c *fiber.Ctx) error {
	myid := user.WhoAmI(c)
	if myid == 0 {
		return fiber.NewError(fiber.StatusUnauthorized, "Not logged in")
	}

	var req PostMembershipsRequest
	if err := c.BodyParser(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "Invalid request body")
	}

	if req.Groupid == 0 {
		return fiber.NewError(fiber.StatusBadRequest, "groupid is required")
	}

	if req.Userid == 0 {
		return fiber.NewError(fiber.StatusBadRequest, "userid is required")
	}

	if req.Action == "" {
		return fiber.NewError(fiber.StatusBadRequest, "action is required")
	}

	// Permission check: caller must be mod/owner of group or admin/support.
	if !isModOfGroup(myid, req.Groupid) {
		return fiber.NewError(fiber.StatusForbidden, "Not a moderator of this group")
	}

	switch req.Action {
	case "Reject", "Delete Approved Member", "Ban":
		if !mayActOnMember(myid, req.Userid, req.Groupid) {
			return fiber.NewError(fiber.StatusForbidden, msgOnlyOwnerActsOnOwner)
		}
	}

	db := database.DBConn

	// A hold on a membership is an exclusive claim, and was advisory only: ModTools
	// shows "Held by X" but nothing stopped another mod acting from a stale screen.
	// Refuse the actions that decide the membership, and refuse taking the hold off
	// someone. Release/ReviewRelease are deliberately absent - they are the escape
	// hatch when the holder is away.
	switch req.Action {
	case "Approve", "Reject", "Delete Approved Member", "Ban", "Hold", "ReviewHold", "ReviewIgnore":
		var holder uint64
		db.Table("memberships").Select("COALESCE(heldby, 0)").Where("userid = ? AND groupid = ?",
			req.Userid, req.Groupid).Scan(&holder)
		if holder != 0 && holder != myid {
			var holderName string
			db.Table("users").Select(utils.UserNameSQL).Where("id = ?", holder).Scan(&holderName)
			return c.Status(fiber.StatusConflict).JSON(fiber.Map{
				"ret":        1,
				"status":     "Held by another moderator",
				"heldby":     holder,
				"heldbyname": holderName,
			})
		}
	}

	switch req.Action {
	case "Hold":
		if lockdown.GateMod(c, myid) {
			return nil
		}
		if result := db.Table("memberships").Where("userid = ? AND groupid = ?", req.Userid, req.Groupid).
			Update("heldby", myid); result.Error != nil {
			stdlog.Printf("Failed to hold membership user %d group %d: %v", req.Userid, req.Groupid, result.Error)
		}
		logMembershipAction(log.LOG_TYPE_USER, log.LOG_SUBTYPE_HOLD, req.Groupid, req.Userid, myid, "")
		return c.JSON(fiber.Map{"ret": 0, "status": "Success"})

	case "Release":
		if lockdown.GateMod(c, myid) {
			return nil
		}
		db.Table("memberships").Where("userid = ? AND groupid = ?", req.Userid, req.Groupid).
			Update("heldby", gorm.Expr("NULL"))
		logMembershipAction(log.LOG_TYPE_USER, log.LOG_SUBTYPE_RELEASE, req.Groupid, req.Userid, myid, "")
		return c.JSON(fiber.Map{"ret": 0, "status": "Success"})

	case "Leave Member", "Leave Approved Member":
		// send modmail to the member without changing membership status.
		// PHP memberships.php line 291-294: just calls $u->mail().
		//
		// Despite its name this is not the member's own action: it is a moderator
		// starting a message to a member, exactly as much as a chat or mail send is
		// (plan section 11.9, added after review, correcting 10.5's original "own |
		// allowed" classification). While "mods" is held, refuse it for anyone who
		// isn't Support or Admin, before the background_tasks mail row is queued.
		if lockdown.GateMod(c, myid) {
			return nil
		}
		//
		// Except to a TrashNothing member without a membership of this community they
		// chose (see modmessaging.ModsMayContact). ModTools hides Mail and the standard
		// messages for them, with a notice saying why; this is the guard behind that.
		if !modmessaging.MayContact(db, myid, req.Userid, req.Groupid) {
			return fiber.NewError(fiber.StatusForbidden, "This member didn't choose this community, so they can't be contacted")
		}

		// A moderator mails people who have something to do with their community: a member in
		// any state, a former member, someone banned, someone who chatted with its volunteers or
		// someone with a post on it. Support and Admin may mail anyone.
		if !auth.IsAdminOrSupport(myid) && !hasTieToGroup(db, req.Userid, req.Groupid) {
			return fiber.NewError(fiber.StatusForbidden, "We can't find any link between this person and your community, so you can't send them this message.")
		}

		subject := ""
		if req.Subject != nil {
			subject = *req.Subject
		}
		body := ""
		if req.Body != nil {
			body = *req.Body
		}
		stdmsgid := uint64(0)
		if req.Stdmsgid != nil {
			stdmsgid = *req.Stdmsgid
		}
		// normaliseColumnOrder handled
		// the map-Create column reorder (data, task_type) against a JSON_OBJECT
		// value; see the retired ormharness's normalise_test.go
		// TestNormaliseColumnOrder_InsertWithNestedFunctionArgs (removed in
		// d22ba1d6c).
		db.Table("background_tasks").Create(map[string]interface{}{
			"task_type": "email_mod_stdmsg",
			"data": gorm.Expr("JSON_OBJECT('userid', ?, 'groupid', ?, 'byuser', ?, 'subject', ?, 'body', ?, 'stdmsgid', ?, 'action', ?, 'notifyposter', ?)",
				req.Userid, req.Groupid, myid, subject, body, stdmsgid, "Leave Approved Member", 1),
		})
		// V1 parity: Leave Approved Member only calls $u->mail(), no log entry.
		return c.JSON(fiber.Map{"ret": 0, "status": "Success"})

	case "Approve":
		// Map keys "collection" and
		// "heldby" already sort alphabetically in that order, so Updates(map)
		// emits the same SET order as the golden without needing an approved diff.
		if result := db.Table("memberships").Where("userid = ? AND groupid = ?", req.Userid, req.Groupid).
			Updates(map[string]interface{}{"collection": utils.COLLECTION_APPROVED, "heldby": gorm.Expr("NULL")}); result.Error != nil {
			stdlog.Printf("Failed to approve membership user %d group %d: %v", req.Userid, req.Groupid, result.Error)
		}

		// Queue welcome/approval email if stdmsg content provided.
		subject := ""
		if req.Subject != nil {
			subject = *req.Subject
		}
		body := ""
		if req.Body != nil {
			body = *req.Body
		}
		if subject != "" || body != "" {
			db.Table("background_tasks").Create(map[string]interface{}{
				"task_type": "email_mod_stdmsg",
				"data": gorm.Expr("JSON_OBJECT('userid', ?, 'groupid', ?, 'byuser', ?, 'subject', ?, 'body', ?, 'stdmsgid', ?, 'action', ?, 'notifyposter', ?)",
					req.Userid, req.Groupid, myid, subject, body, 0, "Approve Member", 1),
			})
		}

		return c.JSON(fiber.Map{"ret": 0, "status": "Success"})

	case "Reject", "Delete Approved Member":
		if lockdown.GateMod(c, myid) {
			return nil
		}
		// Decided before the membership goes: once it has, a TrashNothing member can no
		// longer be contacted, and the note explaining the removal would never be sent.
		contactable := 0
		if modmessaging.MayContact(db, myid, req.Userid, req.Groupid) {
			contactable = 1
		}
		if result := db.Table("memberships").Where("userid = ? AND groupid = ? AND collection IN (?, ?)",
			req.Userid, req.Groupid, utils.COLLECTION_PENDING, utils.COLLECTION_APPROVED).Delete(nil); result.Error != nil {
			stdlog.Printf("Failed to reject membership user %d group %d: %v", req.Userid, req.Groupid, result.Error)
		}
		// A moderator removed from their last community is no longer a moderator.
		user.SyncSystemRole(db, req.Userid)

		// Queue rejection notification if stdmsg content provided.
		subject := ""
		if req.Subject != nil {
			subject = *req.Subject
		}
		body := ""
		if req.Body != nil {
			body = *req.Body
		}
		stdmsgid := uint64(0)
		if req.Stdmsgid != nil {
			stdmsgid = *req.Stdmsgid
		}
		if subject != "" || body != "" {
			db.Table("background_tasks").Create(map[string]interface{}{
				"task_type": "email_mod_stdmsg",
				"data": gorm.Expr("JSON_OBJECT('userid', ?, 'groupid', ?, 'byuser', ?, 'subject', ?, 'body', ?, 'stdmsgid', ?, 'action', ?, 'notifyposter', ?, 'modsmaycontact', ?)",
					req.Userid, req.Groupid, myid, subject, body, stdmsgid, req.Action, 1, contactable),
			})
		}

		return c.JSON(fiber.Map{"ret": 0, "status": "Success"})

	case "Ban":
		if lockdown.GateMod(c, myid) {
			return nil
		}
		// V1 parity: removeMembership($ban=true) deletes the memberships row entirely, then
		// writes to users_banned. There is no memberships.collection='Banned' row in V1.
		// Converted together with its
		// identical twin in DeleteMemberships (d60d7b2e0f2a): a half-converted
		// pair renumbers the survivor's site ID, so gate (h) refuses the split state.
		if result := db.Table("memberships").Where("userid = ? AND groupid = ?", req.Userid, req.Groupid).
			Delete(nil); result.Error != nil {
			stdlog.Printf("Failed to delete membership for ban user %d group %d: %v", req.Userid, req.Groupid, result.Error)
		}
		user.SyncSystemRole(db, req.Userid)
		// Converted together with its
		// identical twin in DeleteMemberships (d788d299a578): a half-converted
		// pair renumbers the survivor's site ID, so gate (h) refuses the split
		// state.
		db.Table("users_banned").Clauses(clause.OnConflict{
			DoUpdates: clause.Set{
				{Column: clause.Column{Name: "byuser"}, Value: clause.Column{Table: "excluded", Name: "byuser"}},
				{Column: clause.Column{Name: "date"}, Value: gorm.Expr("NOW()")},
			},
		}).Create(map[string]interface{}{
			"userid": req.Userid, "groupid": req.Groupid, "byuser": myid,
		})
		// V1 parity: removeMembership($ban=true) logs type=Group/subtype=Left/text="via ban"
		logMembershipAction(log.LOG_TYPE_GROUP, log.LOG_SUBTYPE_LEFT, req.Groupid, req.Userid, myid, "via ban")
		message.WithdrawPostsOnBan(db, req.Userid, req.Groupid, myid)
		return c.JSON(fiber.Map{"ret": 0, "status": "Success"})

	case "Unban":
		if lockdown.GateMod(c, myid) {
			return nil
		}
		// V1 parity: unban() deletes from users_banned only — there is no memberships row to delete.
		db.Table("users_banned").Where("userid = ? AND groupid = ?", req.Userid, req.Groupid).Delete(nil)
		// V1 parity: unban() does not log.
		return c.JSON(fiber.Map{"ret": 0, "status": "Success"})

	case "ReviewHold":
		if lockdown.GateMod(c, myid) {
			return nil
		}
		// ReviewHold is used in the chat review context - sets heldby on the membership.
		db.Table("memberships").Where("userid = ? AND groupid = ?", req.Userid, req.Groupid).
			Update("heldby", myid)
		return c.JSON(fiber.Map{"ret": 0, "status": "Success"})

	case "ReviewRelease":
		if lockdown.GateMod(c, myid) {
			return nil
		}
		// ReviewRelease clears the heldby on the membership (chat review context).
		db.Table("memberships").Where("userid = ? AND groupid = ?", req.Userid, req.Groupid).
			Update("heldby", gorm.Expr("NULL"))
		return c.JSON(fiber.Map{"ret": 0, "status": "Success"})

	case "ReviewIgnore":
		if lockdown.GateMod(c, myid) {
			return nil
		}
		// Per-group: mods on adjacent communities make independent decisions (Discourse 9618 #8).
		// Closing the review is terminal for THIS group, so drop our own hold with it -
		// otherwise the row keeps a heldby that nothing clears, and the member shows as
		// held again the next time they are flagged. Only this group's row is touched,
		// so a hold on an adjacent community is left alone.
		//
		// Updates(map) emits the SET
		// list alphabetically, which is not the golden's order; the harness
		// normalises column order on both sides, moving each column with its
		// value, so the pairing is still proved.
		db.Table("memberships").
			Where("userid = ? AND groupid = ?", req.Userid, req.Groupid).
			Updates(map[string]interface{}{
				"reviewedat":        gorm.Expr("NOW()"),
				"reviewrequestedat": gorm.Expr("NULL"),
				"heldby":            gorm.Expr("NULL"),
			})
		return c.JSON(fiber.Map{"ret": 0, "status": "Success"})

	case "HappinessReviewed":
		if lockdown.GateMod(c, myid) {
			return nil
		}
		if req.Happiness == nil {
			return fiber.NewError(fiber.StatusBadRequest, "happiness is required for HappinessReviewed")
		}
		happinessID, err := strconv.ParseUint(*req.Happiness, 10, 64)
		if err != nil {
			return fiber.NewError(fiber.StatusBadRequest, "happiness must be a valid ID")
		}
		db.Table("messages_outcomes").Where("id = ?", happinessID).Update("reviewed", gorm.Expr("1"))
		return c.JSON(fiber.Map{"ret": 0, "status": "Success"})

	default:
		return fiber.NewError(fiber.StatusBadRequest, "Unknown action: "+req.Action)
	}
}

// mailDelayedCols surfaces deferral-aware mail suppression on a member row.
//
// A provider that stops accepting our mail - Yahoo did, on 2026-08-15, for
// every address it hosts - leaves the member receiving nothing while their
// own address is perfectly fine. Moderators need to see that, and to see that
// it reads differently from "bouncing", which they correctly interpret as a
// bad address and act on.
//
// All three read from mail_suppressed_counts, which the batch side writes as
// it declines to generate each email. That is deliberate: working out from
// scratch which provider is refusing a given member would mean resolving
// their send address the way the mailer does (a ranking over users_emails,
// not a flag) and then matching it by domain - which is not something a
// reporting query should be reimplementing, and would not be indexable
// either. The batch side already knows the answer at the moment it decides,
// so it records it.
//
// The consequence worth knowing: a member shows as delayed once we have
// actually held something back for them, not from the instant the provider
// is suppressed. In practice that is the next digest or post notification
// they were due.
//
// Correlated subqueries rather than joins, because a member has one row per
// type of mail held and a join would multiply member rows. Each is keyed on
// msc.userid, the leading column of the table's unique index.
//
// keep-raw: column-list fragment spliced into the four hand-written SELECTs
// below, which are the established shape in this file.
const mailDelayedCols = `(SELECT MIN(msc.firstat) FROM mail_suppressed_counts msc
	 WHERE msc.userid = u.id AND msc.caughtup_at IS NULL) AS maildelayedsince,
	(SELECT SUM(msc.count) FROM mail_suppressed_counts msc
	 WHERE msc.userid = u.id AND msc.caughtup_at IS NULL) AS maildelayedcount,
	(SELECT ms.provider FROM mail_suppressed_counts msc
	   JOIN mail_suppressions ms ON ms.id = msc.suppressionid
	 WHERE msc.userid = u.id AND msc.caughtup_at IS NULL
	 ORDER BY msc.id DESC LIMIT 1) AS maildelayedprovider`

// GetMembershipsMember is the response struct for individual members in GetMemberships.
type GetMembershipsMember struct {
	ID                  uint64                  `json:"id"`
	Userid              uint64                  `json:"userid"`
	Groupid             uint64                  `json:"groupid"`
	Role                string                  `json:"role"`
	Collection          string                  `json:"collection"`
	Added               *string                 `json:"added"`
	Heldby              *uint64                 `json:"heldby"`
	Fullname            *string                 `json:"fullname"`
	Firstname           *string                 `json:"firstname"`
	Lastname            *string                 `json:"lastname"`
	Displayname         string                  `json:"displayname" gorm:"-"`
	SettingsRaw         *string                 `json:"-" gorm:"column:settings"`
	Settings            *map[string]interface{} `json:"settings,omitempty" gorm:"-"`
	Emailfrequency      *int                    `json:"emailfrequency"`
	OurPostingStatus    *string                 `json:"ourpostingstatus" gorm:"column:ourPostingStatus"`
	Eventsallowed       *int                    `json:"eventsallowed"`
	Volunteeringallowed *int                    `json:"volunteeringallowed"`
	Bandate             *string                 `json:"bandate"`
	Bannedby            *uint64                 `json:"bannedby"`
	Reviewrequestedat   *string                 `json:"reviewrequestedat"`
	Reviewedat          *string                 `json:"reviewedat"`
	Reviewreason        *string                 `json:"reviewreason"`
	Engagement          *string                 `json:"engagement"`
	Lastmodmail         *string                 `json:"lastmodmail,omitempty"`
	Bouncing            bool                    `json:"bouncing" gorm:"column:bouncing"`
	// True when this membership exists only because rippling auto-joined the poster
	// after their post reached the group (ExpandService::addPosterMembershipToRippledGroups).
	// It records where a post travelled, not a relationship with the community, so
	// ModTools does not offer the group's moderators a chat off the back of it
	// (Discourse 10102).
	Rippled bool `json:"rippled" gorm:"column:rippled"`
	// True while the member has not knowingly joined this community: their post rippled
	// here, or TrashNothing placed it here. Cleared when they join or deal with the
	// community; moving into the area clears it only for a ripple join, and a TrashNothing
	// placement only through TrashNothing. Replaces Rippled.
	Implicit bool `json:"implicit" gorm:"column:implicit"`
	// How the membership row was created (memberships.added_origin). Never changes after
	// insert; 'unknown' for rows from before it was recorded.
	AddedOrigin string `json:"added_origin" gorm:"column:added_origin"`
	// Set while the member's email provider is refusing our mail. This is
	// deliberately NOT the same thing as Bouncing: bouncing means their
	// address is bad, whereas this is our own sending reputation with their
	// provider, and moderators must be able to tell the two apart. Pointers
	// so a query branch that does not select them reads as unknown rather
	// than as a confident "not delayed".
	MailDelayedSince    *string `json:"maildelayedsince" gorm:"column:maildelayedsince"`
	MailDelayedProvider *string `json:"maildelayedprovider" gorm:"column:maildelayedprovider"`
	MailDelayedCount    *int    `json:"maildelayedcount" gorm:"column:maildelayedcount"`
	// False for a TrashNothing member whose membership here is not one they chose
	// (implicit, rippled, or not Approved). ModTools then shows a notice instead of the
	// Chat / Mail / standard-message buttons. True for everyone else, and always true for
	// Support and Admin. Derived, not stored: see modmessaging.MayContact.
	ModMessagingAllowed bool `json:"mod_messaging_allowed" gorm:"-"`
}

// GetMemberships handles GET /memberships - list group members (moderator use).
// Query params: groupid (required for most collections), collection (default "Approved"), limit (default 100), search (optional).
// Special collection "Happiness" queries messages_outcomes instead of memberships.
//
// @Summary Get memberships for modtools
// @Tags membership
// @Produce json
// @Param groupid query integer false "Group ID"
// @Param collection query string false "Collection"
// @Param limit query integer false "Max to return"
// @Param context query integer false "Pagination cursor"
// @Param order query string false "newest (default) or oldest: newest or oldest membership first"
// @Success 200 {object} map[string]interface{}
// @Router /api/memberships [get]
func GetMemberships(c *fiber.Ctx) error {
	myid := user.WhoAmI(c)
	if myid == 0 {
		return fiber.NewError(fiber.StatusUnauthorized, "Not logged in")
	}

	groupid := uint64(c.QueryInt("groupid", 0))
	collection := c.Query("collection", "Approved")
	limit := c.QueryInt("limit", 100)

	if collection == "Happiness" {
		return getHappinessMembers(c, myid, groupid, limit)
	}

	if collection == "Spam" {
		// Member review: members flagged for review across all mod groups.
		return getSpamMembers(c, myid, groupid, limit)
	}

	if collection == "Related" {
		return getRelatedMembers(c, myid, groupid, limit)
	}

	search := c.Query("search", "")
	filter := c.QueryInt("filter", 0)
	contextID := uint64(c.QueryInt("context", 0))

	// Newest membership first unless the moderator asked for the oldest. The cursor is the last id of the
	// page, so it reads "below" for newest and "above" for oldest. The answer names the order it used, so
	// a client can tell an API that honours it from one that ignores it.
	order := memberOrderNewest
	if c.Query("order", "") == memberOrderOldest {
		order = memberOrderOldest
	}
	dir, after := "DESC", "<"
	if order == memberOrderOldest {
		dir, after = "ASC", ">"
	}

	if groupid == 0 {
		if search == "" && filter == 0 {
			// No group, no search, no filter — return empty list.
			return c.JSON([]GetMembershipsMember{})
		}
		// filter or search with no specific group — fan out to all of mod's groups.
		// Fall through.
	} else if !isModOfGroup(myid, groupid) {
		return fiber.NewError(fiber.StatusForbidden, "Not a moderator of this group")
	}

	db := database.DBConn

	// Handle Banned filter separately — V1 stores bans in users_banned only (no memberships row).
	// V1's getBanned() queries users_banned directly and synthesises 'Banned' as the collection.
	// Cursor-based pagination uses b.userid (returned as id) so callers can page through all bans.
	if filter == 5 {
		// contextID>0
		// is the only toggle - 2 possible rendered forms, both proven by the
		// retired ormharness (shapes.json / TestTier3Shapes_2c3b155f346b,
		// removed in d22ba1d6c).
		var members []GetMembershipsMember
		bannedTx := db.Table("users_banned b").
			Select("b.userid, b.groupid, ? AS role, 'Banned' AS collection, "+
				"b.date AS added, b.date AS bandate, b.byuser AS bannedby, "+
				"u.fullname, u.firstname, u.lastname, u.engagement, "+
				"b.userid AS id, NULL AS heldby, NULL AS settings, "+
				"0 AS emailfrequency, 'DEFAULT' AS ourPostingStatus, 0 AS eventsallowed, 0 AS volunteeringallowed, 0 AS rippled, 0 AS implicit, 'unknown' AS added_origin, "+
				"NULL AS reviewrequestedat, NULL AS reviewedat, NULL AS reviewreason, "+mailDelayedCols, utils.ROLE_MEMBER).
			Joins("JOIN users u ON u.id = b.userid").
			Where("b.groupid = ?", groupid)
		if contextID > 0 {
			bannedTx = bannedTx.Where("b.userid "+after+" ?", contextID)
		}
		bannedTx.Order("b.userid " + dir).Limit(limit).Scan(&members)
		if members == nil {
			members = make([]GetMembershipsMember, 0)
		}
		enrichMembers(members, myid)

		var nextContext interface{}
		if len(members) == limit {
			nextContext = members[len(members)-1].ID
		}
		return c.JSON(fiber.Map{"members": members, "context": nextContext, "order": order})
	}

	// Handle "Received mod mails" filter — returns members who have been sent mod mails,
	// ordered by join date (m.added DESC) to match the default listing order.
	if filter == 6 {
		var members []GetMembershipsMember
		// Join logs instead of users_modmails: users_modmails is pruned at 30 days by the
		// users:update-modmails cron, so an INNER JOIN on it silently drops members whose
		// only modmails are older than ~30 days.  The logs table is not pruned and is the
		// authoritative source; criteria match the modmailsonly filter in logs/logs.go.
		db.Table("memberships m").
			Select("m.id, m.userid, m.groupid, m.role, m.collection, m.added, m.heldby, "+
				"u.fullname, u.firstname, u.lastname, m.settings, "+
				"m.emailfrequency, m.ourPostingStatus, m.eventsallowed, m.volunteeringallowed, m.rippled, m.implicit, m.added_origin, "+
				"b.date AS bandate, b.byuser AS bannedby, "+
				"m.reviewrequestedat, m.reviewedat, m.reviewreason, u.engagement, "+
				"MAX(l.timestamp) AS lastmodmail, "+mailDelayedCols).
			Joins("JOIN users u ON u.id = m.userid").
			Joins("LEFT JOIN users_banned b ON b.userid = m.userid AND b.groupid = m.groupid").
			Joins("INNER JOIN logs l ON l.user = m.userid AND l.groupid = m.groupid "+
				"AND ((l.type = 'Message' AND l.subtype IN ('Rejected', 'Deleted', 'Replied')) "+
				"OR (l.type = 'User' AND l.subtype IN ('Mailed', 'Rejected', 'Deleted'))) "+
				"AND l.byuser != l.user").
			Where("m.groupid = ? AND m.collection = ?", groupid, collection).
			Group("m.userid").
			Order("m.added " + dir).
			Limit(limit).
			Scan(&members)
		if members == nil {
			members = make([]GetMembershipsMember, 0)
		}
		enrichMembers(members, myid)
		// A plain array, the shape this list has always had, so it carries no order of its own.
		return c.JSON(members)
	}

	var members []GetMembershipsMember

	selectCols := "m.id, m.userid, m.groupid, m.role, m.collection, m.added, m.heldby, " +
		"u.fullname, u.firstname, u.lastname, m.settings, " +
		"m.emailfrequency, m.ourPostingStatus, m.eventsallowed, m.volunteeringallowed, m.rippled, m.implicit, m.added_origin, " +
		"b.date AS bandate, b.byuser AS bannedby, " +
		"m.reviewrequestedat, m.reviewedat, m.reviewreason, u.engagement, u.bouncing, " + mailDelayedCols

	// filterWhereSQL returns the filter-specific WHERE fragment (with
	// comments/notes, moderation team, bouncing, or none) - one of 4 fixed
	// shapes - as a string with no args of its own (the moderation-team
	// role names are baked into the literal text, same as the original raw
	// SQL did).
	filterWhereSQL := func() string {
		switch filter {
		case 1: // With comments/notes — use EXISTS to avoid row multiplication from multi-note members
			return " AND EXISTS (SELECT 1 FROM users_comments uc WHERE uc.userid = m.userid AND uc.groupid = m.groupid)"
		case 2: // Moderation team
			return " AND m.role IN ('" + utils.ROLE_OWNER + "', '" + utils.ROLE_MODERATOR + "')"
		case 3: // Bouncing
			return " AND u.bouncing = 1"
		}
		return ""
	}

	// groupFilterSQL returns the group-scope WHERE fragment - a specific
	// group, or every group the caller moderates when groupid==0 - the
	// other fixed toggle, plus its own arg (if any).
	groupFilterSQL := func() (string, []interface{}) {
		if groupid == 0 {
			return "m.groupid IN (SELECT groupid FROM memberships WHERE userid = ? AND role IN ('" +
				utils.ROLE_MODERATOR + "', '" + utils.ROLE_OWNER + "') AND collection = '" + utils.COLLECTION_APPROVED + "')", []interface{}{myid}
		}
		return "m.groupid = ?", []interface{}{groupid}
	}

	baseTx := func() *gorm.DB {
		return db.Table("memberships m").
			Select(selectCols).
			Joins("JOIN users u ON u.id = m.userid").
			Joins("LEFT JOIN users_banned b ON b.userid = m.userid AND b.groupid = m.groupid")
	}

	// Same query, with the membership access path pinned to the group index.
	//
	// Only the name/email search uses this. That search is a leading-wildcard LIKE,
	// so no index can answer it and every candidate membership has to be looked at.
	// Left to itself the optimiser sees ORDER BY m.id with a small LIMIT and walks
	// the primary key backwards, betting it will fill the page before it has gone
	// far. For a common term it wins; for a rare one - which is what a moderator
	// looking for one person types - there is nothing to find and it walks the
	// whole table. Measured on production: a two-hit search of one community took
	// 13.0s that way against 0.9s driven from the group index, and a search that
	// matched nobody took 13.7s.
	//
	// The bet got worse on 2026-08-20, when the search branches moved from
	// ORDER BY m.added to ORDER BY m.id so that the pagination cursor (m.id < ?)
	// and the ordering agreed. That was right and stays: the cursor must keep
	// working, so the ordering is not what changes here, the access path is.
	//
	// FORCE INDEX names an index, so it is load-bearing in a way a plain query is
	// not: if this index is ever renamed or dropped, every name search 500s rather
	// than merely slowing down. The membership search tests run this SQL for that
	// reason. The index is created by iznik-batch migration
	// 2026_08_17_000001_widen_memberships_groupid_index_with_emailfrequency.
	// (Discourse 10179)
	searchTx := func() *gorm.DB {
		return db.Table("memberships m FORCE INDEX (memberships_groupid_collection_emailfrequency)").
			Select(selectCols).
			Joins("JOIN users u ON u.id = m.userid").
			Joins("LEFT JOIN users_banned b ON b.userid = m.userid AND b.groupid = m.groupid")
	}

	// The WHERE for each branch below is built as a single string and
	// passed to ONE Where() call: GORM's clause.Where wraps any fragment
	// containing "AND"/"OR" in an extra paren pair once there is more than
	// one Where expression to combine (clause/where.go buildExprs), which
	// would diverge from the golden.
	if search != "" {
		groupWhere, groupArgs := groupFilterSQL()

		// If search is a pure number, match on userid directly (fast indexed lookup).
		// Otherwise do LIKE search on name/email.
		searchID, numErr := strconv.ParseUint(search, 10, 64)
		if numErr == nil && searchID > 0 {
			// groupid==0
			// and the filter (0-3) give 2x4 = 8 possible rendered forms, all
			// proven by the retired ormharness (shapes.json /
			// TestTier3Shapes_836dc8807739, removed in d22ba1d6c).
			whereSQL := groupWhere + " AND m.collection = ?" + filterWhereSQL() + " AND m.userid = ?"
			whereArgs := append(append([]interface{}{}, groupArgs...), collection, searchID)
			// Honour the cursor, exactly as the no-search branch below does. This
			// function always hands the caller a context cursor when it returns a full
			// page (see nextContext at the end), including for searches - so a client
			// that pages through search results sends it back and, before this, got the
			// same top-`limit` rows again every time. Ordering switches from m.added to
			// m.id to match the cursor; both are set at row creation so the practical
			// order is unchanged.
			if contextID > 0 {
				whereSQL += " AND m.id " + after + " ?"
				whereArgs = append(whereArgs, contextID)
			}
			baseTx().Where(whereSQL, whereArgs...).
				Order("m.id " + dir).Limit(limit).Scan(&members)
		} else {
			searchPattern := "%" + search + "%"
			// Match firstname/lastname as well as fullname: some members (e.g. LoveJunk
			// users, created with fullname=NULL) have their name only in firstname/lastname,
			// so a fullname-only LIKE silently excludes them from name search even though
			// enrichMembers builds their displayname from those columns. (Discourse 9518/371)
			//
			// Also match the CONCATENATED firstname+lastname: enrichMembers' displayname
			// for these members is "firstname lastname" (the string ModTools actually shows
			// a mod, and the one they type/paste back into search), which contains no
			// substring equal to firstname or lastname alone, so the two LIKEs above still
			// missed a full-name search even after 9518/371. (Discourse 9518/379)
			//
			// Same
			// groupid==0 x filter toggles as 836dc8807739 above - 8 possible
			// rendered forms, all proven by the retired ormharness
			// (shapes.json / TestTier3Shapes_5f742c0fcf1f, removed in
			// d22ba1d6c).
			whereSQL := groupWhere + " AND m.collection = ?" + filterWhereSQL() +
				" AND (u.fullname LIKE ? OR u.firstname LIKE ? OR u.lastname LIKE ? OR CONCAT_WS(' ', u.firstname, u.lastname) LIKE ? OR ue.email LIKE ?)"
			whereArgs := append(append([]interface{}{}, groupArgs...), collection,
				searchPattern, searchPattern, searchPattern, searchPattern, searchPattern)
			// Same cursor handling as the numeric branch above - see comment there.
			if contextID > 0 {
				whereSQL += " AND m.id " + after + " ?"
				whereArgs = append(whereArgs, contextID)
			}
			// searchTx, not baseTx: see the comment on searchTx above. The numeric
			// branch deliberately keeps baseTx - it matches on m.userid, which that
			// column's own index answers in about a millisecond, and pinning the
			// group index there would turn that into a scan of the whole community.
			searchTx().Joins("LEFT JOIN users_emails ue ON ue.userid = m.userid").
				Where(whereSQL, whereArgs...).
				Group("m.id").Order("m.id " + dir).Limit(limit).Scan(&members)
		}
	} else {
		// Cursor-based pagination: m.id is the cursor (auto-increment correlates with join date).
		// ORDER BY m.id (DESC for newest, ASC for oldest) for deterministic per-page slicing consistent with the cursor.
		//
		// groupid==0,
		// the filter (0-3), and contextID>0 give 2x4x2 = 16 possible rendered
		// forms, all proven by the retired ormharness (shapes.json /
		// TestTier3Shapes_bbc55cf96110, removed in d22ba1d6c).
		groupWhere, groupArgs := groupFilterSQL()
		whereSQL := groupWhere + " AND m.collection = ?" + filterWhereSQL()
		whereArgs := append(append([]interface{}{}, groupArgs...), collection)
		if contextID > 0 {
			whereSQL += " AND m.id " + after + " ?"
			whereArgs = append(whereArgs, contextID)
		}
		result := baseTx().Where(whereSQL, whereArgs...).Order("m.id " + dir).Limit(limit).Scan(&members)
		if result.Error != nil {
			stdlog.Printf("Failed to query memberships group %d collection %s: %v", groupid, collection, result.Error)
		}
	}

	if members == nil {
		members = make([]GetMembershipsMember, 0)
	}

	enrichMembers(members, myid)

	// Return pagination context = last member's ID when a full page was returned (cursor for next page).
	var nextContext interface{}
	if len(members) == limit {
		nextContext = members[len(members)-1].ID
	}

	// When a filter is active, include the total matching count so the UI can display it.
	//
	// groupid==0 and
	// the filter (0-3, though this block only ever runs for filter>0) give
	// 2x4 = 8 possible rendered forms, all proven by the retired ormharness
	// (shapes.json / TestTier3Shapes_5f6ca1b9022f, removed in d22ba1d6c).
	if filter > 0 {
		var filterCount int64

		groupWhere, groupArgs := groupFilterSQL()
		whereSQL := groupWhere + " AND m.collection = ?" + filterWhereSQL()
		whereArgs := append(append([]interface{}{}, groupArgs...), collection)
		db.Table("memberships m").
			Select("COUNT(DISTINCT m.userid)").
			Joins("JOIN users u ON u.id = m.userid").
			Where(whereSQL, whereArgs...).Scan(&filterCount)

		return c.JSON(fiber.Map{
			"members":     members,
			"filtercount": filterCount,
			"context":     nextContext,
			"order":       order,
		})
	}

	return c.JSON(fiber.Map{
		"members": members,
		"context": nextContext,
		"order":   order,
	})
}

// The two orders GET /memberships lists an ordinary collection in.
const (
	memberOrderNewest = "newest"
	memberOrderOldest = "oldest"
)

// enrichMembers computes displayname from name fields, resolves posting status, and parses settings JSON.
func enrichMembers(members []GetMembershipsMember, myid uint64) {
	// Whether each member can be contacted through this membership. Which of them are
	// TrashNothing members is answered for the whole page in one query rather than per
	// row - the members list is the one screen that asks this about a hundred people at a
	// time.
	userids := make([]uint64, 0, len(members))
	for i := range members {
		userids = append(userids, members[i].Userid)
	}
	trashNothing := modmessaging.TrashNothingMembers(database.DBConn, userids)
	centrally := auth.IsAdminOrSupport(myid)

	for i := range members {
		m := &members[i]

		m.ModMessagingAllowed = centrally || modmessaging.MembershipAllowsContact(trashNothing[m.Userid], m.Collection, m.Implicit, m.Rippled)

		// Compute displayname from fullname/firstname/lastname.
		if m.Fullname != nil && *m.Fullname != "" {
			m.Displayname = *m.Fullname
		} else {
			parts := []string{}
			if m.Firstname != nil && *m.Firstname != "" {
				parts = append(parts, *m.Firstname)
			}
			if m.Lastname != nil && *m.Lastname != "" {
				parts = append(parts, *m.Lastname)
			}
			m.Displayname = strings.Join(parts, " ")
		}

		// NULL ourPostingStatus defaults to MODERATED.
		// DEFAULT stays as DEFAULT — it's an explicit status (Group.php line 967).
		if m.OurPostingStatus == nil || *m.OurPostingStatus == "" {
			moderated := utils.POSTING_STATUS_MODERATED
			m.OurPostingStatus = &moderated
		}

		// Parse settings JSON.
		if m.SettingsRaw != nil && *m.SettingsRaw != "" {
			var settings map[string]interface{}
			if json.Unmarshal([]byte(*m.SettingsRaw), &settings) == nil {
				m.Settings = &settings
			}
		}
	}
}

// getSpamMembers returns members flagged for review (reviewrequestedat IS NOT NULL and
// the flag is more recent than the last review, or never reviewed).
// Only returns memberships on groups the viewer moderates.
// Used by the Member Review page.
func getSpamMembers(c *fiber.Ctx, myid uint64, groupid uint64, limit int) error {
	db := database.DBConn

	// Get all groups this user moderates.
	var modGroupIDs []uint64

	if groupid > 0 {
		if !isModOfGroup(myid, groupid) {
			return fiber.NewError(fiber.StatusForbidden, "Not a moderator of this group")
		}
		modGroupIDs = []uint64{groupid}
	} else {
		modGroupIDs = user.GetActiveModGroupIDs(myid)
	}

	if len(modGroupIDs) == 0 {
		return c.JSON(make([]GetMembershipsMember, 0))
	}

	// Return flagged memberships on groups the mod moderates.
	//
	// Show members where reviewrequestedat is set AND either never reviewed or the flag
	// is more recent than the last review. This matches the frontend needsReview logic
	// exactly, preventing "no buttons" where the backend returns a member but the
	// frontend considers them already reviewed.
	//
	// GORM's native
	// "IN ?" slice-bind already normalizes the group-id list regardless of
	// length, so this has exactly one rendered form, proven by the retired
	// ormharness (shapes.json / TestTier3Shapes_fdd14a1656c7, removed in
	// d22ba1d6c).
	var members []GetMembershipsMember
	result := db.Table("memberships m").
		Select("m.id, m.userid, m.groupid, m.role, m.collection, m.added, m.heldby, "+
			"u.fullname, u.firstname, u.lastname, m.settings, "+
			"m.emailfrequency, m.ourPostingStatus, m.eventsallowed, m.volunteeringallowed, m.rippled, m.implicit, m.added_origin, "+
			"b.date AS bandate, b.byuser AS bannedby, "+
			"m.reviewrequestedat, m.reviewedat, m.reviewreason, u.engagement, u.bouncing, "+mailDelayedCols).
		Joins("JOIN users u ON u.id = m.userid").
		Joins("LEFT JOIN users_banned b ON b.userid = m.userid AND b.groupid = m.groupid").
		Where("m.groupid IN ? AND m.reviewrequestedat IS NOT NULL AND (m.reviewedat IS NULL OR m.reviewrequestedat > m.reviewedat)", modGroupIDs).
		Order("m.userid DESC").Limit(limit).Scan(&members)
	if result.Error != nil {
		stdlog.Printf("Failed to query spam members for user %d: %v", myid, result.Error)
	}

	if members == nil {
		members = make([]GetMembershipsMember, 0)
	}

	enrichMembers(members, myid)

	return c.JSON(members)
}

// getRelatedMembers returns pairs of users who appear to be related (same person / same household)
// based on the users_related table. Returns IDs only — frontend fetches user details from stores.
// User.php listRelated() filtering logic (deleted, no logins → auto-notified).
func getRelatedMembers(c *fiber.Ctx, myid uint64, groupid uint64, limit int) error {
	db := database.DBConn

	var modGroupIDs []uint64
	if groupid > 0 {
		if !isModOfGroup(myid, groupid) {
			return fiber.NewError(fiber.StatusForbidden, "Not a moderator of this group")
		}
		modGroupIDs = []uint64{groupid}
	} else {
		modGroupIDs = user.GetActiveModGroupIDs(myid)
	}

	// Support and Admin see every pair that waits for a decision, whatever they moderate (below).
	if len(modGroupIDs) == 0 && !auth.IsAdminOrSupport(myid) {
		return c.JSON(make([]fiber.Map, 0))
	}

	// Query related pairs where at least one user is in a modded group.
	// user1 < user2, notified = 0.
	type relatedRow struct {
		ID    uint64 `gorm:"column:id"`
		User1 uint64 `gorm:"column:user1"`
		User2 uint64 `gorm:"column:user2"`
		// Why the pair was linked, for the moderator to read on the card. NULL for rows
		// written by the browser-session detector, which the frontend words for itself.
		Reason *string `gorm:"column:reason"`
		// A merge offer that one account said yes to, and that waits for a volunteer because the other
		// can't be emailed (merge.decideOffer). 0 when there is none.
		Offer    uint64 `gorm:"column:offer"`
		Saidyes  uint64 `gorm:"column:saidyes"`
		Keepuser uint64 `gorm:"column:keepuser"`
	}

	var rows []relatedRow
	// Derived-table trick: GORM's
	// Table() passes its name argument through verbatim (no quoting) once it
	// contains a space, so a parenthesized UNION subquery can be given as the
	// "table name" with its own bind args in Table()'s variadic args.
	// A pair is only listed if this moderator may merge it. A pair with a TrashNothing account
	// is left out because the merge would be refused (Discourse 10238), and so is a pair where
	// one account is only on communities this moderator does not run (SR-45GNT): the list showed
	// it because the other account was on one of theirs, and the merge then answered 403.
	mergeable := user.MergeableSidesSQL("u1", "u2")
	mayMerge, mayMergeArgs := user.MayMergeSidesSQL(myid, "u1", "u2")
	half := func(roleArgs ...interface{}) []interface{} {
		return append(append(roleArgs, modGroupIDs), mayMergeArgs...)
	}
	args := append(half(utils.SYSTEMROLE_USER), half(utils.SYSTEMROLE_USER)...)
	db.Table("(SELECT users_related.id, user1, user2, reason FROM users_related "+
		"INNER JOIN memberships ON users_related.user1 = memberships.userid "+
		"INNER JOIN users u1 ON users_related.user1 = u1.id AND u1.deleted IS NULL AND u1.systemrole = ? "+
		"INNER JOIN users u2 ON users_related.user2 = u2.id AND u2.deleted IS NULL "+
		"WHERE user1 < user2 AND notified = 0 AND memberships.groupid IN ? AND "+mergeable+" AND "+mayMerge+" "+
		"UNION "+
		"SELECT users_related.id, user1, user2, reason FROM users_related "+
		"INNER JOIN memberships ON users_related.user2 = memberships.userid "+
		"INNER JOIN users u1 ON users_related.user1 = u1.id AND u1.deleted IS NULL "+
		"INNER JOIN users u2 ON users_related.user2 = u2.id AND u2.deleted IS NULL AND u2.systemrole = ? "+
		"WHERE user1 < user2 AND notified = 0 AND memberships.groupid IN ? AND "+mergeable+" AND "+mayMerge+") t",
		args...).
		Select("DISTINCT id, user1, user2, reason").
		Order("id DESC").
		Limit(limit).
		Scan(&rows)

	// The pairs that wait for a decision go first, because an email has sent somebody to look for them.
	// They are listed to anybody who may merge the two accounts. merges has no index on the accounts, but
	// few offers wait, so this is one pass over a small table.
	waitingQuery := db.Table("merges mo").
		Select("ur.id, ur.user1, ur.user2, ur.reason, mo.id AS offer, COALESCE(mo.agreedby, 0) AS saidyes, COALESCE(mo.keepuser, 0) AS keepuser").
		Joins("INNER JOIN users_related ur ON ur.user1 = LEAST(mo.user1, mo.user2) AND ur.user2 = GREATEST(mo.user1, mo.user2) AND ur.notified = 0").
		Joins("INNER JOIN users u1 ON u1.id = ur.user1 AND u1.deleted IS NULL").
		Joins("INNER JOIN users u2 ON u2.id = ur.user2 AND u2.deleted IS NULL").
		Where("mo.referred IS NOT NULL AND mo.accepted IS NULL AND mo.rejected IS NULL").
		Where(mergeable).
		Where(mayMerge, mayMergeArgs...)
	if groupid > 0 {
		waitingQuery = waitingQuery.Where("EXISTS (SELECT 1 FROM memberships WHERE groupid = ? AND userid IN (ur.user1, ur.user2))", groupid)
	}
	var waiting []relatedRow
	waitingQuery.Order("mo.id DESC").Scan(&waiting)

	seen := make(map[uint64]bool)
	all := make([]relatedRow, 0, len(waiting)+len(rows))
	for _, r := range append(waiting, rows...) {
		if !seen[r.ID] {
			seen[r.ID] = true
			all = append(all, r)
		}
	}
	rows = all

	if len(rows) == 0 {
		return c.JSON(make([]fiber.Map, 0))
	}

	// filter out pairs where either user has no logins (can't log in).
	// The SQL JOINs already filter deleted users and non-User systemroles.
	// Check logins in bulk.
	uidSet := make(map[uint64]bool)
	for _, r := range rows {
		uidSet[r.User1] = true
		uidSet[r.User2] = true
	}
	uidList := make([]uint64, 0, len(uidSet))
	for uid := range uidSet {
		uidList = append(uidList, uid)
	}

	type loginCount struct {
		Userid uint64 `gorm:"column:userid"`
		Count  int    `gorm:"column:count"`
	}
	var loginCounts []loginCount
	db.Table("users_logins").Select("userid, COUNT(*) as count").Where("userid IN ?", uidList).
		Group("userid").Scan(&loginCounts)
	hasLogins := make(map[uint64]bool)
	for _, lc := range loginCounts {
		if lc.Count > 0 {
			hasLogins[lc.Userid] = true
		}
	}

	// An owner's account may only be merged by an owner of their community, Support or Admin, so the
	// list says which pairs this volunteer cannot ask about, and why.
	ownersOutOfReach := make(map[uint64]bool)
	for _, id := range user.OwnersOutOfReach(myid, uidList) {
		ownersOutOfReach[id] = true
	}

	result := make([]fiber.Map, 0, len(rows))
	for _, r := range rows {
		if r.Offer == 0 && (!hasLogins[r.User1] || !hasLogins[r.User2]) {
			// Auto-mark as notified since these are not actionable. A pair that waits for a decision is.
			db.Table("users_related").Where("id = ?", r.ID).Update("notified", gorm.Expr("1"))
			continue
		}

		pair := fiber.Map{
			"id":     r.ID,
			"user1":  r.User1,
			"user2":  r.User2,
			"reason": r.Reason,
		}
		if r.Offer > 0 {
			// Whether this volunteer may combine them, or only keep them separate. Few offers wait.
			mayCombine, why := user.MayStartMerge(myid, r.User1, r.User2)
			offer := fiber.Map{"id": r.Offer, "saidyes": r.Saidyes, "keep": r.Keepuser, "maycombine": mayCombine}
			if !mayCombine {
				offer["whynot"] = why
			}
			pair["offer"] = offer
		} else if ownersOutOfReach[r.User1] || ownersOutOfReach[r.User2] {
			pair["mayask"] = false
			pair["whynot"] = user.MsgOnlyOwnersMergeOwners
		}
		result = append(result, pair)
	}

	return c.JSON(result)
}

// HappinessMember is the response struct for happiness/feedback items.
type HappinessMember struct {
	ID        uint64        `json:"id"`
	Timestamp string        `json:"timestamp"`
	Outcome   *string       `json:"outcome"`
	Happiness *string       `json:"happiness"`
	Comments  *string       `json:"comments"`
	Reviewed  int           `json:"reviewed"`
	Fromuser  uint64        `json:"fromuser"`
	Groupid   uint64        `json:"groupid"`
	User      HappinessUser `json:"user"`
	Message   HappinessMsg  `json:"message"`
}

// HappinessUser is the user info embedded in happiness results.
type HappinessUser struct {
	ID          uint64  `json:"id"`
	Displayname string  `json:"displayname"`
	Email       *string `json:"email"`
}

// HappinessMsg is the message info embedded in happiness results.
type HappinessMsg struct {
	ID      uint64  `json:"id"`
	Subject *string `json:"subject"`
}

// Rating is the response struct for user ratings in the feedback page.
type Rating struct {
	ID               uint64  `json:"id"`
	Rater            uint64  `json:"rater"`
	Ratee            uint64  `json:"ratee"`
	Rating           *string `json:"rating"`
	Reason           *string `json:"reason"`
	Text             *string `json:"text"`
	Visible          bool    `json:"visible"`
	Timestamp        string  `json:"timestamp"`
	Reviewrequired   int     `json:"reviewrequired"`
	Groupid          uint64  `json:"groupid"`
	Raterdisplayname string  `json:"raterdisplayname"`
	Rateedisplayname string  `json:"rateedisplayname"`
}

// ratingRow is the raw DB row for ratings.
type ratingRow struct {
	ID               uint64  `gorm:"column:id"`
	Rater            uint64  `gorm:"column:rater"`
	Ratee            uint64  `gorm:"column:ratee"`
	Rating           *string `gorm:"column:rating"`
	Reason           *string `gorm:"column:reason"`
	Text             *string `gorm:"column:text"`
	Visible          bool    `gorm:"column:visible"`
	Timestamp        string  `gorm:"column:timestamp"`
	Reviewrequired   int     `gorm:"column:reviewrequired"`
	Groupid          uint64  `gorm:"column:groupid"`
	Raterdisplayname string  `gorm:"column:raterdisplayname"`
	Rateedisplayname string  `gorm:"column:rateedisplayname"`
}

// HappinessResponse wraps happiness members and ratings.
type HappinessResponse struct {
	Members []HappinessMember `json:"members"`
	Ratings []Rating          `json:"ratings"`
}

// happinessRow is the raw DB row before assembly.
type happinessRow struct {
	ID        uint64  `gorm:"column:id"`
	Timestamp string  `gorm:"column:timestamp"`
	Msgid     uint64  `gorm:"column:msgid"`
	Outcome   *string `gorm:"column:outcome"`
	Happiness *string `gorm:"column:happiness"`
	Comments  *string `gorm:"column:comments"`
	Reviewed  int     `gorm:"column:reviewed"`
	Fromuser  uint64  `gorm:"column:fromuser"`
	Groupid   uint64  `gorm:"column:groupid"`
	Subject   *string `gorm:"column:subject"`
}

// Auto-generated outcome comments to filter out (not real feedback).
var happinessFilterComments = []string{
	"Sorry, this is no longer available.",
	"Thanks, this has now been taken.",
	"Thanks, I'm no longer looking for this.",
	"Sorry, this has now been taken.",
	"Thanks for the interest, but this has now been taken.",
	"Thanks, these have now been taken.",
	"Thanks, this has now been received.",
	"Withdrawn on user unsubscribe",
	"Auto-Expired",
}

// getHappinessMembers handles the Happiness collection - queries messages_outcomes.
func getHappinessMembers(c *fiber.Ctx, myid uint64, groupid uint64, limit int) error {
	db := database.DBConn

	// Determine which group IDs to query.
	var groupIDs []uint64
	if groupid > 0 {
		if !isModOfGroup(myid, groupid) {
			return fiber.NewError(fiber.StatusForbidden, "Not a moderator of this group")
		}
		groupIDs = []uint64{groupid}
	} else {
		// No group specified - get all groups where caller is a mod.
		groupIDs = user.GetActiveModGroupIDs(myid)
		if len(groupIDs) == 0 {
			return c.JSON([]HappinessMember{})
		}
	}

	filter := c.Query("filter", "")

	// Only show recent outcomes (last 31 days).
	start := time.Now().AddDate(0, 0, -31).Format("2006-01-02")

	// filter
	// (none/Happy/Unhappy/Fine) gives 4 possible rendered forms, all proven
	// by the retired ormharness (shapes.json / TestTier3Shapes_3119115f3abe,
	// removed in d22ba1d6c).
	//
	// rippled_in = 0: only Feedback for posts that ORIGINATED on the
	// group, not copies that rippled in from elsewhere (the badge count
	// queries in groupWork.go / session.go apply the same filter, and it
	// mirrors the Edit badge). Discourse 9808/633.
	// WHERE built as a single string for ONE Where() call: GORM's
	// clause.Where wraps any fragment containing "AND"/"OR" in an extra
	// paren pair once there is more than one Where expression to combine
	// (clause/where.go buildExprs), which would diverge from the golden.
	happinessWhereSQL := "mo.timestamp > ? AND mo.comments IS NOT NULL AND mo.comments NOT IN (?)"
	happinessWhereArgs := []interface{}{start, happinessFilterComments}

	switch filter {
	case "Happy":
		happinessWhereSQL += " AND mo.happiness = 'Happy'"
	case "Unhappy":
		happinessWhereSQL += " AND mo.happiness = 'Unhappy'"
	case "Fine":
		happinessWhereSQL += " AND (mo.happiness IS NULL OR mo.happiness = 'Fine')"
	}

	happinessWhereSQL += " AND mg.arrival > ?"
	happinessWhereArgs = append(happinessWhereArgs, start)

	var rows []happinessRow
	db.Table("messages_outcomes mo").
		Select("mo.id, mo.timestamp, mo.msgid, mo.outcome, mo.happiness, mo.comments, mo.reviewed, "+
			"m.fromuser, mg.groupid, m.subject").
		Joins("INNER JOIN messages_groups mg ON mg.msgid = mo.msgid AND mg.groupid IN (?) AND mg.rippled_in = 0", groupIDs).
		Joins("INNER JOIN messages m ON m.id = mo.msgid").
		Where(happinessWhereSQL, happinessWhereArgs...).
		Order("mo.reviewed ASC, mo.timestamp DESC, mo.id DESC").
		Limit(limit).Scan(&rows)

	if rows == nil {
		ratings := getVisibleRatings(db, groupIDs)
		return c.JSON(HappinessResponse{Members: []HappinessMember{}, Ratings: ratings})
	}

	// Collect unique user IDs for batch lookup.
	userIDSet := make(map[uint64]bool)
	for _, r := range rows {
		userIDSet[r.Fromuser] = true
	}

	// Fetch user display names.
	type userInfo struct {
		ID       uint64  `gorm:"column:id"`
		Fullname *string `gorm:"column:fullname"`
	}
	userIDs := make([]uint64, 0, len(userIDSet))
	for uid := range userIDSet {
		userIDs = append(userIDs, uid)
	}
	var users []userInfo
	if len(userIDs) > 0 {
		db.Table("users").Select("id, fullname").Where("id IN ?", userIDs).Scan(&users)
	}
	userMap := make(map[uint64]*userInfo)
	for i := range users {
		userMap[users[i].ID] = &users[i]
	}

	// Fetch preferred emails for each user.
	type emailInfo struct {
		Userid    uint64 `gorm:"column:userid"`
		Email     string `gorm:"column:email"`
		Preferred int    `gorm:"column:preferred"`
	}
	var emails []emailInfo
	if len(userIDs) > 0 {
		db.Table("users_emails").Select("userid, email, preferred").Where("userid IN ?", userIDs).
			Order("preferred DESC").Scan(&emails)
	}
	emailMap := make(map[uint64]string)
	for _, e := range emails {
		if _, ok := emailMap[e.Userid]; !ok || e.Preferred == 1 {
			emailMap[e.Userid] = e.Email
		}
	}

	// Assemble results, deduplicating by msgid.
	seenMsgids := make(map[uint64]bool)
	results := make([]HappinessMember, 0, len(rows))
	for _, r := range rows {
		if seenMsgids[r.Msgid] {
			continue
		}
		seenMsgids[r.Msgid] = true

		displayname := ""
		if ui, ok := userMap[r.Fromuser]; ok && ui.Fullname != nil {
			displayname = *ui.Fullname
		}
		var email *string
		if e, ok := emailMap[r.Fromuser]; ok {
			email = &e
		}

		results = append(results, HappinessMember{
			ID:        r.ID,
			Timestamp: r.Timestamp,
			Outcome:   r.Outcome,
			Happiness: r.Happiness,
			Comments:  r.Comments,
			Reviewed:  r.Reviewed,
			Fromuser:  r.Fromuser,
			Groupid:   r.Groupid,
			User: HappinessUser{
				ID:          r.Fromuser,
				Displayname: displayname,
				Email:       email,
			},
			Message: HappinessMsg{
				ID:      r.Msgid,
				Subject: r.Subject,
			},
		})
	}

	// Fetch visible ratings for the moderator's groups.
	ratings := getVisibleRatings(db, groupIDs)

	return c.JSON(HappinessResponse{Members: results, Ratings: ratings})
}

// getVisibleRatings returns ratings visible to the moderator for the given groups.
// Both rater and ratee must be members of the same group.
func getVisibleRatings(db *gorm.DB, groupIDs []uint64) []Rating {
	if len(groupIDs) == 0 {
		return []Rating{}
	}

	since := time.Now().AddDate(0, 0, -7).Format("2006-01-02")

	// Both group-id
	// lists are GORM's native "IN (?)" slice-bind, which the retired
	// harness's collapseInLists normalized regardless of length, so this
	// has exactly one rendered form, proven by the retired ormharness (shapes.json /
	// TestTier3Shapes_1a000d04649b, removed in d22ba1d6c).
	var rows []ratingRow
	db.Table("ratings").
		Select("ratings.id, ratings.rater, ratings.ratee, ratings.rating, ratings.reason, "+
			"ratings.text, ratings.visible, ratings.timestamp, ratings.reviewrequired, "+
			"m1.groupid, "+
			"CASE WHEN u1.fullname IS NOT NULL THEN u1.fullname ELSE CONCAT(u1.firstname, ' ', u1.lastname) END AS raterdisplayname, "+
			"CASE WHEN u2.fullname IS NOT NULL THEN u2.fullname ELSE CONCAT(u2.firstname, ' ', u2.lastname) END AS rateedisplayname").
		Joins("INNER JOIN memberships m1 ON m1.userid = ratings.rater").
		Joins("INNER JOIN memberships m2 ON m2.userid = ratings.ratee").
		Joins("INNER JOIN users u1 ON ratings.rater = u1.id").
		Joins("INNER JOIN users u2 ON ratings.ratee = u2.id").
		Where("ratings.timestamp >= ?", since).
		Where("m1.groupid IN (?)", groupIDs).
		Where("m2.groupid IN (?)", groupIDs).
		Where("m1.groupid = m2.groupid").
		Where("ratings.rating IS NOT NULL").
		Group("ratings.id").
		Order("ratings.timestamp DESC").
		Scan(&rows)

	if rows == nil {
		return []Rating{}
	}

	ratings := make([]Rating, len(rows))
	for i, r := range rows {
		ratings[i] = Rating{
			ID:               r.ID,
			Rater:            r.Rater,
			Ratee:            r.Ratee,
			Rating:           r.Rating,
			Reason:           r.Reason,
			Text:             r.Text,
			Visible:          r.Visible,
			Timestamp:        r.Timestamp,
			Reviewrequired:   r.Reviewrequired,
			Groupid:          r.Groupid,
			Raterdisplayname: r.Raterdisplayname,
			Rateedisplayname: r.Rateedisplayname,
		}
	}

	return ratings
}

// PutMembershipsRequest is the body for PUT /memberships (join group).
type PutMembershipsRequest struct {
	Userid  uint64 `json:"userid"`
	Groupid uint64 `json:"groupid"`
	// Manual is how a client from before origin says why: true a Join button, false the reply
	// flow. Ignored when origin is given.
	Manual *bool `json:"manual"`
	// Why the member is joining (memberships.added_origin): manual, posted, replied or signup.
	// Ignored when a moderator adds someone else, which is always moderator.
	Origin string `json:"origin"`
}

// PutMemberships handles PUT /memberships - user joins a group.
// Supports three auth modes:
//   - Partner key: partner query param with tnuserid/email for TN integration
//   - Mod-add: JWT auth where userid != myid and caller is mod of the group
//   - Self-join: JWT auth where userid == myid (or omitted)
//
// @Summary Subscribe user to group
// @Tags memberships
// @Accept json
// @Produce json
// @Param partner query string false "Partner API key"
// @Param tnuserid query integer false "Trash Nothing user ID (partner auth)"
// @Param email query string false "User email (partner auth)"
// @Param body body PutMembershipsRequest true "Request body"
// @Success 200 {object} map[string]interface{}
// @Failure 400 {object} map[string]interface{}
// @Failure 403 {object} map[string]interface{}
// @Router /api/memberships [put]
func PutMemberships(c *fiber.Ctx) error {
	db := database.DBConn

	// Partner auth path: if partner query param is present, use partner key authentication.
	partnerKey := c.Query("partner")
	if partnerKey != "" {
		return putMembershipsPartner(c, db, partnerKey)
	}

	// JWT auth path.
	myid := user.WhoAmI(c)
	if myid == 0 {
		return fiber.NewError(fiber.StatusUnauthorized, "Not logged in")
	}

	var req PutMembershipsRequest
	if err := c.BodyParser(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "Invalid request body")
	}

	if req.Groupid == 0 {
		return fiber.NewError(fiber.StatusBadRequest, "groupid is required")
	}

	userid := req.Userid
	if userid == 0 {
		userid = myid
	}

	// A member says why they are joining. A moderator adding someone else is a moderator add
	// whatever the request says (joinOrigin), so their origin is ignored rather than checked.
	if userid == myid && req.Origin != "" && !addedorigin.FromClient(req.Origin) {
		return fiber.NewError(fiber.StatusBadRequest, addedorigin.ClientValuesMessage())
	}

	// Non-self joins require moderator permissions on the target group.
	if userid != myid {
		if !isModOfGroup(myid, req.Groupid) {
			return fiber.NewError(fiber.StatusForbidden, "Not a moderator of this group")
		}

		// A TrashNothing member joins communities through TrashNothing. An add here would also
		// turn a TrashNothing placement into an ordinary membership they never chose.
		if isTrashNothingAccount(userid) {
			return fiber.NewError(fiber.StatusForbidden, "Failed - TrashNothing member")
		}
	}

	origin := joinOrigin(userid, myid, req.Origin, req.Manual)

	// The reply flow joins a replier to the post's community, a TrashNothing member as anyone.
	// A join onto an existing membership makes it ordinary, and a reply must not do that to a
	// TrashNothing placement: only choosing the community through TrashNothing does. So a TN
	// member who already has a membership here keeps it as it is, and the reply goes on.
	if origin == addedorigin.Replied && userid == myid && isTrashNothingAccount(userid) {
		var existing int64
		db.Table("memberships").Where("userid = ? AND groupid = ?", userid, req.Groupid).Count(&existing)
		if existing > 0 {
			return c.JSON(fiber.Map{"ret": 0, "status": "Success", "addedto": utils.COLLECTION_APPROVED})
		}
	}

	return addMemberToGroup(c, db, userid, req.Groupid, myid, joinManual(userid, myid, req.Origin, req.Manual), origin)
}

// joinManual decides the Joined log's Manual or Auto text for a join through PUT /memberships.
// When the member's own request gives an origin, the text follows it, so the log and
// added_origin cannot disagree: manual is a Join button, anything else joined automatically.
// The manual flag is read only from a client from before origin, or for a moderator's add.
func joinManual(userid, byuser uint64, origin string, manual *bool) *bool {
	if userid != byuser || origin == "" {
		return manual
	}
	isManual := origin == addedorigin.Manual
	return &isManual
}

// joinOrigin decides memberships.added_origin for a join through PUT /memberships. A moderator
// adding someone else is a moderator add, whatever the request says. Otherwise it is the
// request's origin, or, for a client from before origin was sent, the manual flag: true is a
// Join button and false the reply flow, the only caller that sends false. A request with
// neither is unknown, which addMemberToGroup reports.
func joinOrigin(userid, byuser uint64, origin string, manual *bool) string {
	if userid != byuser {
		return addedorigin.Moderator
	}
	if origin != "" {
		return origin
	}
	if manual != nil {
		if *manual {
			return addedorigin.Manual
		}
		return addedorigin.Replied
	}
	return addedorigin.Unknown
}

// putMembershipsPartner handles the partner auth path for PUT /memberships.
func putMembershipsPartner(c *fiber.Ctx, db *gorm.DB, partnerKey string) error {
	_, _, domain, err := user.ValidatePartnerKey(db, partnerKey)
	if err != nil {
		return fiber.NewError(fiber.StatusForbidden, "Invalid partner key")
	}

	groupidStr := c.Query("groupid", "0")
	groupid, _ := strconv.ParseUint(groupidStr, 10, 64)
	if groupid == 0 {
		return fiber.NewError(fiber.StatusBadRequest, "groupid is required")
	}

	email := c.Query("email", "")
	tnuseridStr := c.Query("tnuserid", "0")
	tnuserid, _ := strconv.ParseUint(tnuseridStr, 10, 64)

	if err := user.PartnerMayActFor(domain, tnuserid, email); err != nil {
		return err
	}

	// Check the group exists.
	var groupExists int64
	db.Table("groups").Where("id = ?", groupid).Count(&groupExists)
	if groupExists == 0 {
		return fiber.NewError(fiber.StatusNotFound, "Group not found")
	}

	// Find or create the user. This is TN's routine sync call, so it is the
	// place divergence gets stopped: an address on an account other than the
	// one holding the tnuserid moves to the member, and after a TN username
	// rename, attaching the new alias here stops the mail ingest minting a twin
	// for it. A member we have not met gets their own account, whoever holds
	// the address: joining that account would put the wrong person on the community.
	candidates := user.FindTNCandidates(db, tnuserid, email)
	candidates = user.HealTNDivergence(db, candidates, email)
	var userid uint64
	if len(candidates) > 0 {
		userid = candidates[0]
	}
	if userid == 0 {
		userid, err = user.CreatePartnerUser(db, tnuserid, email)
		if errors.Is(err, user.ErrTNIdHeld) {
			return fiber.NewError(fiber.StatusForbidden, "Failed - account deleted")
		}
		if err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, "Failed to create user")
		}
	} else {
		user.EnsurePartnerIdentifiers(db, userid, email)
	}

	// Check if banned. V1 parity: User::addMembership returns FALSE for
	// isBanned(), and the legacy partner handler reported that as ret=4
	// "Failed - likely ban" - a genuine failure. Reporting a fake "Success"
	// here instead (Discourse #9961) leaves no membership, memberships_history,
	// or log row anywhere, so a banned member's join attempt vanishes with
	// nothing for a moderator to find while the partner is told it worked.
	var bannedCount int64
	db.Table("users_banned").Where("userid = ? AND groupid = ?",
		userid, groupid).Count(&bannedCount)
	if bannedCount > 0 {
		return fiber.NewError(fiber.StatusForbidden, "Failed - banned")
	}

	// Check if already a member.
	var existingRole string
	db.Table("memberships").Select("role").Where("userid = ? AND groupid = ?",
		userid, groupid).Scan(&existingRole)
	if existingRole != "" {
		rippling.ClearRippledMembership(db, userid, groupid, "joined")
		return c.JSON(fiber.Map{"ret": 0, "status": "Success", "fduserid": userid, "addedto": utils.COLLECTION_APPROVED})
	}

	// Insert membership. ORM migration site 759766c83c01 (wave 2). Golden column
	// order (userid, groupid, role, collection) is not alphabetical, but
	// normaliseColumnOrder sorted both sides' columns together with their
	// values before comparing (the retired ormharness's normalise_test.go
	// TestNormaliseColumnOrder_Insert, removed in d22ba1d6c),
	// so the map-Create reorder is harmless. Identical twin: addMemberToGroup (27aa0e237120).
	origin := addedorigin.ForInsert("membership.putMembershipsPartner", userid, groupid, addedorigin.Partner)
	partnerJoin := db.Table("memberships").Create(map[string]interface{}{
		"userid":       userid,
		"groupid":      groupid,
		"role":         utils.ROLE_MEMBER,
		"collection":   utils.COLLECTION_APPROVED,
		"added_origin": origin,
	})
	if partnerJoin.RowsAffected > 0 {
		reachqueue.QueueMember(db, userid, reachqueue.ReasonJoined)
	}

	// Record in memberships_history with processingrequired=1 so the
	// Laravel batch (memberships:process) sends the group welcome email,
	// runs spam checks, and applies review flags. Without this row the
	// cron has nothing to do and welcomes are silently dropped.
	// processingrequired is a literal
	// 1 in the golden, not a bind, so it goes through gorm.Expr. Identical twin:
	// addMemberToGroup (2f0c55ec88d6).
	db.Table("memberships_history").Create(map[string]interface{}{
		"userid":             userid,
		"groupid":            groupid,
		"collection":         utils.COLLECTION_APPROVED,
		"processingrequired": gorm.Expr("1"),
		"added_origin":       origin,
	})

	logMembershipAction(log.LOG_TYPE_GROUP, log.LOG_SUBTYPE_JOINED, groupid, userid, userid, "via partner")

	return c.JSON(fiber.Map{"ret": 0, "status": "Success", "fduserid": userid, "addedto": utils.COLLECTION_APPROVED})
}

// addMemberToGroup is the shared logic for adding a user to a group (JWT auth paths).
// manual mirrors V1 User::addMembership: true→"Manual", false→"Auto", nil→"". origin is
// written to memberships.added_origin and the history row (see joinOrigin).
func addMemberToGroup(c *fiber.Ctx, db *gorm.DB, userid uint64, groupid uint64, byuser uint64, manual *bool, origin string) error {
	// Check the group exists.
	var groupExists int64
	db.Table("groups").Where("id = ?", groupid).Count(&groupExists)
	if groupExists == 0 {
		return fiber.NewError(fiber.StatusNotFound, "Group not found")
	}

	// Check if already a member.
	var existingRole string
	db.Table("memberships").Select("role").Where("userid = ? AND groupid = ?",
		userid, groupid).Scan(&existingRole)
	if existingRole != "" {
		rippling.ClearRippledMembership(db, userid, groupid, "joined")
		return c.JSON(fiber.Map{"ret": 0, "status": "Success", "addedto": "Approved"})
	}

	// Check if banned. V1 parity: User::addMembership returns FALSE for isBanned(),
	// a genuine failure. Reporting a fake "Success" here (Discourse #9961) leaves no
	// membership, memberships_history, or log row anywhere, so a banned member's join
	// attempt vanishes with nothing for a moderator to find while the caller (a partner
	// like TrashNothing, or a moderator using the Add button) is told it worked. Return
	// a real failure so the join doesn't silently disappear.
	var bannedCount int64
	db.Table("users_banned").Where("userid = ? AND groupid = ?",
		userid, groupid).Count(&bannedCount)
	if bannedCount > 0 {
		return fiber.NewError(fiber.StatusForbidden, "Failed - banned")
	}

	// Insert membership as approved member. ORM migration site 27aa0e237120
	// (wave 2). Identical twin of putMembershipsPartner's insert (759766c83c01);
	// see the comment there on why the map-Create column reorder is safe.
	origin = addedorigin.ForInsert("membership.addMemberToGroup", userid, groupid, origin)
	result := db.Table("memberships").Create(map[string]interface{}{
		"userid":       userid,
		"groupid":      groupid,
		"role":         utils.ROLE_MEMBER,
		"collection":   utils.COLLECTION_APPROVED,
		"added_origin": origin,
	})

	if result.RowsAffected > 0 {
		// A new membership can make the member eligible for reach mail about posts on this
		// group whose reach already covers them.
		reachqueue.QueueMember(db, userid, reachqueue.ReasonJoined)
		// Record in memberships_history with processingrequired=1 so the
		// Laravel batch (memberships:process) sends the group welcome email,
		// runs spam checks, and applies review flags. Without this row the
		// cron has nothing to do and welcomes are silently dropped.
		// Identical twin of
		// putMembershipsPartner's insert (32d907621f09).
		db.Table("memberships_history").Create(map[string]interface{}{
			"userid":             userid,
			"groupid":            groupid,
			"collection":         utils.COLLECTION_APPROVED,
			"processingrequired": gorm.Expr("1"),
			"added_origin":       origin,
		})

		// V1 parity (User.php:944-957): log text records how the user joined.
		// manual=true→"Manual" (clicked Join button), false→"Auto" (auto-joined
		// to reply/post), nil→"" (method not specified).
		joinText := ""
		if manual != nil {
			if *manual {
				joinText = "Manual"
			} else {
				joinText = "Auto"
			}
		}
		logMembershipAction(log.LOG_TYPE_GROUP, log.LOG_SUBTYPE_JOINED, groupid, userid, byuser, joinText)
	}

	return c.JSON(fiber.Map{"ret": 0, "status": "Success", "addedto": utils.COLLECTION_APPROVED})
}

// DeleteMembershipsRequest is for DELETE /memberships (leave group or ban member).
type DeleteMembershipsRequest struct {
	Userid  uint64 `json:"userid"`
	Groupid uint64 `json:"groupid"`
	Ban     *bool  `json:"ban"`
}

// msgSelfLeaveKeepsRole is the refusal a moderator sees when they try to leave a group
// they run. The frontend never offers that choice; this is the backstop. A moderator can
// change their own role to Member in ModTools, so the message says so (Discourse 10242).
const msgSelfLeaveKeepsRole = "You are a moderator of this community, so leaving would drop that role. To leave, change your own role to Member first, or ask another owner to."

// selfLeaveKeepsRole reports whether leaving this group would throw away a moderator
// role the member holds by choice. Only a membership rippling created (rippled = 1) is
// theirs to drop freely: that is how a poster stops a rippled post reaching a group. A
// chosen Owner or Moderator row needs another owner to change the role first (Discourse
// 10148: an owner left the groups she ran while trying to stop a post rippling, and the
// ripple rejoin brought her back as a plain member).
func selfLeaveKeepsRole(db *gorm.DB, userid uint64, groupid uint64) bool {
	var row struct {
		Role    string
		Rippled int
	}
	res := db.Table("memberships").Select("role, rippled").
		Where("userid = ? AND groupid = ? AND collection = ?", userid, groupid, utils.COLLECTION_APPROVED).
		Limit(1).Scan(&row)
	if res.Error != nil || res.RowsAffected == 0 {
		return false
	}
	return row.Rippled == 0 && (row.Role == utils.ROLE_MODERATOR || row.Role == utils.ROLE_OWNER)
}

// DeleteMemberships handles DELETE /memberships - user leaves a group.
// Supports partner auth (partner query param) or JWT auth.
// Frontend $delv2 sends JSON body (BaseAPI.js line 166 JSON-stringifies config.params for non-GET/POST).
//
// @Summary Unsubscribe user from group
// @Tags memberships
// @Accept json
// @Produce json
// @Param partner query string false "Partner API key"
// @Param tnuserid query integer false "Trash Nothing user ID (partner auth)"
// @Param email query string false "User email (partner auth)"
// @Param body body DeleteMembershipsRequest true "Request body"
// @Success 200 {object} map[string]interface{}
// @Failure 400 {object} map[string]interface{}
// @Failure 403 {object} map[string]interface{}
// @Router /api/memberships [delete]
func DeleteMemberships(c *fiber.Ctx) error {
	db := database.DBConn

	// Partner auth path.
	partnerKey := c.Query("partner")
	if partnerKey != "" {
		return deleteMembershipsPartner(c, db, partnerKey)
	}

	// JWT auth path.
	myid := user.WhoAmI(c)
	if myid == 0 {
		return fiber.NewError(fiber.StatusUnauthorized, "Not logged in")
	}

	var req DeleteMembershipsRequest
	if err := c.BodyParser(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "Invalid request body")
	}

	if req.Groupid == 0 {
		return fiber.NewError(fiber.StatusBadRequest, "groupid is required")
	}

	userid := req.Userid
	if userid == 0 {
		userid = myid
	}

	// Handle ban. V1 parity: delete memberships row entirely, insert into users_banned.
	if req.Ban != nil && *req.Ban {
		if !isModOfGroup(myid, req.Groupid) {
			return fiber.NewError(fiber.StatusForbidden, "Not a moderator of this group")
		}
		if !mayActOnMember(myid, userid, req.Groupid) {
			return fiber.NewError(fiber.StatusForbidden, msgOnlyOwnerActsOnOwner)
		}
		if lockdown.GateMod(c, myid) {
			return nil
		}
		// Converted together with its
		// identical twin in PostMemberships's Ban action (98ee705a8a74).
		db.Table("memberships").Where("userid = ? AND groupid = ?", userid, req.Groupid).Delete(nil)
		// Twin of dfc985e8ea67 above.
		db.Table("users_banned").Clauses(clause.OnConflict{
			DoUpdates: clause.Set{
				{Column: clause.Column{Name: "byuser"}, Value: clause.Column{Table: "excluded", Name: "byuser"}},
				{Column: clause.Column{Name: "date"}, Value: gorm.Expr("NOW()")},
			},
		}).Create(map[string]interface{}{
			"userid": userid, "groupid": req.Groupid, "byuser": myid,
		})
		logMembershipAction(log.LOG_TYPE_GROUP, log.LOG_SUBTYPE_LEFT, req.Groupid, userid, myid, "via ban")
		message.WithdrawPostsOnBan(db, userid, req.Groupid, myid)
		// A ban removes this membership; if it was the user's last Owner/Moderator
		// role, demote a now-stale Moderator systemrole (V1 updateSystemRole parity).
		user.SyncSystemRole(db, userid)
		return c.JSON(fiber.Map{"ret": 0, "status": "Success"})
	}

	// Non-self removals require mod/owner of the group. A self-leave is allowed unless it
	// would throw away a moderator role the member holds by choice.
	if userid != myid {
		if !isModOfGroup(myid, req.Groupid) {
			return fiber.NewError(fiber.StatusForbidden, "Not a moderator of this group")
		}
		if !mayActOnMember(myid, userid, req.Groupid) {
			return fiber.NewError(fiber.StatusForbidden, msgOnlyOwnerActsOnOwner)
		}
		if lockdown.GateMod(c, myid) {
			return nil
		}
		logMembershipAction(log.LOG_TYPE_USER, log.LOG_SUBTYPE_DELETED, req.Groupid, userid, myid, "")
	} else if selfLeaveKeepsRole(db, myid, req.Groupid) {
		return fiber.NewError(fiber.StatusForbidden, msgSelfLeaveKeepsRole)
	}

	// Remove the membership.
	// Converted together with its
	// identical twin in deleteMembershipsPartner (0fe2da6629e8).
	result := db.Table("memberships").Where("userid = ? AND groupid = ? AND collection = ?",
		userid, req.Groupid, utils.COLLECTION_APPROVED).Delete(nil)

	if result.RowsAffected > 0 {
		// V1 parity: User::removeMembership() always logs Group/Left when the
		// DELETE affects rows (User.php:1085-1095). Both self-leave and
		// mod-removes-other need this — otherwise the moderator audit views
		// (which query logs for type=Group/subtype=Left) lose every voluntary
		// leave and every non-ban moderator removal.
		logMembershipAction(log.LOG_TYPE_GROUP, log.LOG_SUBTYPE_LEFT, req.Groupid, userid, myid, "")
		// If that leave/removal dropped the user's last Owner/Moderator role,
		// demote a now-stale Moderator systemrole to User (V1 parity).
		user.SyncSystemRole(db, userid)
	}

	return c.JSON(fiber.Map{"ret": 0, "status": "Success"})
}

// deleteMembershipsPartner handles the partner auth path for DELETE /memberships.
func deleteMembershipsPartner(c *fiber.Ctx, db *gorm.DB, partnerKey string) error {
	_, _, domain, err := user.ValidatePartnerKey(db, partnerKey)
	if err != nil {
		return fiber.NewError(fiber.StatusForbidden, "Invalid partner key")
	}

	groupidStr := c.Query("groupid", "0")
	groupid, _ := strconv.ParseUint(groupidStr, 10, 64)
	if groupid == 0 {
		return fiber.NewError(fiber.StatusBadRequest, "groupid is required")
	}

	email := c.Query("email", "")
	tnuseridStr := c.Query("tnuserid", "0")
	tnuserid, _ := strconv.ParseUint(tnuseridStr, 10, 64)

	if err := user.PartnerMayActFor(domain, tnuserid, email); err != nil {
		return err
	}

	// Find the user - dealing with any divergence first, same as the add path,
	// so the removal lands on the account holding the tnuserid. A TN id we have
	// not met has no candidates: whoever holds the address is not the one leaving.
	candidates := user.FindTNCandidates(db, tnuserid, email)
	candidates = user.HealTNDivergence(db, candidates, email)
	if len(candidates) == 0 {
		return fiber.NewError(fiber.StatusNotFound, "User not found")
	}
	userid := candidates[0]

	// The partner path is a self-leave too, so the same protection of a chosen
	// moderator role applies.
	if selfLeaveKeepsRole(db, userid, groupid) {
		return fiber.NewError(fiber.StatusForbidden, msgSelfLeaveKeepsRole)
	}

	// Remove the membership.
	// Converted together with its
	// identical twin in DeleteMemberships (535641088fb3).
	result := db.Table("memberships").Where("userid = ? AND groupid = ? AND collection = ?",
		userid, groupid, utils.COLLECTION_APPROVED).Delete(nil)

	if result.RowsAffected > 0 {
		// V1 parity: User::removeMembership() always logs Group/Left when the
		// DELETE affects rows. byuser = the leaving user (no session in the
		// partner path).
		logMembershipAction(log.LOG_TYPE_GROUP, log.LOG_SUBTYPE_LEFT, groupid, userid, userid, "via partner")
	}

	return c.JSON(fiber.Map{"ret": 0, "status": "Success", "fduserid": userid})
}

// PatchMembershipsRequest is for PATCH /memberships (update settings).
type PatchMembershipsRequest struct {
	Userid              uint64           `json:"userid"`
	ID                  uint64           `json:"id"`
	Groupid             uint64           `json:"groupid"`
	Role                *string          `json:"role"`
	Settings            *json.RawMessage `json:"settings"`
	Configid            *uint64          `json:"configid"`
	Emailfrequency      *utils.FlexInt   `json:"emailfrequency"`
	Eventsallowed       *utils.FlexInt   `json:"eventsallowed"`
	Volunteeringallowed *utils.FlexInt   `json:"volunteeringallowed"`
	OurPostingStatus    *string          `json:"ourPostingStatus"`
}

// requestedConfigID is the config a PATCH /memberships asks for, at the top level or inside
// settings, or 0.
func requestedConfigID(req PatchMembershipsRequest) uint64 {
	if req.Configid != nil {
		return *req.Configid
	}
	if req.Settings != nil {
		var settingsMap map[string]json.RawMessage
		if json.Unmarshal(*req.Settings, &settingsMap) == nil {
			var cid uint64
			if raw, ok := settingsMap["configid"]; ok && json.Unmarshal(raw, &cid) == nil {
				return cid
			}
		}
	}
	return 0
}

// PatchMemberships handles PATCH /memberships - update membership settings.
// Users can update their own settings. Moderators can update ourPostingStatus
// and emailfrequency for members of groups they moderate (stdmsg side effects).
func PatchMemberships(c *fiber.Ctx) error {
	myid := user.WhoAmI(c)
	if myid == 0 {
		return fiber.NewError(fiber.StatusUnauthorized, "Not logged in")
	}

	var req PatchMembershipsRequest
	if err := c.BodyParser(&req); err != nil {
		stdlog.Printf("[PatchMemberships] BodyParser error for user %d: %v body=%q", myid, err, string(c.Body()))
		return fiber.NewError(fiber.StatusBadRequest, "Invalid request body")
	}

	if req.Groupid == 0 {
		stdlog.Printf("[PatchMemberships] Missing groupid for user %d: parsed=%+v body=%q", myid, req, string(c.Body()))
		return fiber.NewError(fiber.StatusBadRequest, "groupid is required")
	}

	userid := req.Userid
	if userid == 0 {
		userid = req.ID
	}
	if userid == 0 {
		userid = myid
	}

	// Users can update their own settings. Moderators can update settings for
	// members of groups they moderate (e.g. stdmsg newmodstatus/newdelstatus).
	if userid != myid {
		if !isModOfGroup(myid, req.Groupid) {
			return fiber.NewError(fiber.StatusForbidden, "Cannot modify another user's settings")
		}
	}

	db := database.DBConn

	// Verify the membership exists.
	var membershipExists int64
	db.Table("memberships").Where("userid = ? AND groupid = ? AND collection = ?",
		userid, req.Groupid, utils.COLLECTION_APPROVED).Count(&membershipExists)
	if membershipExists == 0 {
		return fiber.NewError(fiber.StatusNotFound, "Not a member of this group")
	}

	// A config the caller cannot see is refused before anything is written. It can come at the
	// top level or inside settings, as ModSettingsGroup.vue sends it.
	if cid := requestedConfigID(req); cid > 0 && isModOfGroup(myid, req.Groupid) {
		if exists, visible := modconfig.CanSeeConfigID(myid, cid); exists && !visible {
			return fiber.NewError(fiber.StatusForbidden, "You can't use that config")
		}
	}

	// Update whichever settings were provided.
	if req.Emailfrequency != nil {
		var previous int
		db.Table("memberships").Select("emailfrequency").Where("userid = ? AND groupid = ?", userid, req.Groupid).Scan(&previous)
		db.Table("memberships").Where("userid = ? AND groupid = ?", userid, req.Groupid).
			Update("emailfrequency", int(*req.Emailfrequency))
		// Reach mail goes to immediate members only, so switching to immediate is the moment
		// a member becomes eligible for it. The batch records that moment and leaves out posts
		// from before it, so immediate saved over immediate is not a switch.
		if int(*req.Emailfrequency) == utils.FREQUENCY_IMMEDIATE && previous != utils.FREQUENCY_IMMEDIATE {
			reachqueue.QueueMember(db, userid, reachqueue.ReasonFrequency)
		}
		logMembershipAction(log.LOG_TYPE_USER, log.LOG_SUBTYPE_OUR_EMAIL_FREQUENCY, req.Groupid, userid, myid,
			fmt.Sprintf("emailfrequency=%d", int(*req.Emailfrequency)))
	}

	if req.Eventsallowed != nil {
		db.Table("memberships").Where("userid = ? AND groupid = ?", userid, req.Groupid).
			Update("eventsallowed", int(*req.Eventsallowed))
	}

	if req.Volunteeringallowed != nil {
		db.Table("memberships").Where("userid = ? AND groupid = ?", userid, req.Groupid).
			Update("volunteeringallowed", int(*req.Volunteeringallowed))
	}

	if req.Settings != nil {
		// Strip configid from the settings blob — it is a top-level column, not a settings field.
		// If the caller is a mod and no top-level configid was supplied, promote the embedded value
		// so the column update below will run. Non-mods have it silently discarded.
		var settingsMap map[string]json.RawMessage
		if err := json.Unmarshal(*req.Settings, &settingsMap); err == nil {
			if raw, ok := settingsMap["configid"]; ok {
				if req.Configid == nil && isModOfGroup(myid, req.Groupid) {
					var cid uint64
					if json.Unmarshal(raw, &cid) == nil && cid > 0 {
						req.Configid = &cid
					}
				}
				delete(settingsMap, "configid")
				if cleaned, err := json.Marshal(settingsMap); err == nil {
					stripped := json.RawMessage(cleaned)
					req.Settings = &stripped
				}
			}
		}
		db.Table("memberships").Where("userid = ? AND groupid = ?", userid, req.Groupid).
			Update("settings", string(*req.Settings))
	}

	if req.Configid != nil {
		// Update the mod config used for this membership.
		// Must be mod/owner of the group to change the config.
		if !isModOfGroup(myid, req.Groupid) {
			return fiber.NewError(fiber.StatusForbidden, "Only moderators can change the config")
		}
		// The config must exist, and the caller must already be able to see it: choosing it
		// would otherwise let them see and change another team's config.
		exists, visible := modconfig.CanSeeConfigID(myid, *req.Configid)
		if !exists {
			return fiber.NewError(fiber.StatusNotFound, "Config not found")
		}
		if !visible {
			return fiber.NewError(fiber.StatusForbidden, "You can't use that config")
		}
		db.Table("memberships").Where("userid = ? AND groupid = ?", userid, req.Groupid).
			Update("configid", *req.Configid)
		logMembershipAction(log.LOG_TYPE_USER, log.LOG_SUBTYPE_CONFIG_CHANGE, req.Groupid, userid, myid,
			fmt.Sprintf("configid=%d", *req.Configid))
	}

	if req.OurPostingStatus != nil {
		// ourPostingStatus is mod-only — users must not change their own moderation status.
		if !isModOfGroup(myid, req.Groupid) {
			return fiber.NewError(fiber.StatusForbidden, "Only moderators can change posting status")
		}
		if lockdown.GateMod(c, myid) {
			return nil
		}
		db.Table("memberships").Where("userid = ? AND groupid = ?", userid, req.Groupid).
			Update("ourPostingStatus", *req.OurPostingStatus)
		logMembershipAction(log.LOG_TYPE_USER, log.LOG_SUBTYPE_OUR_POSTING_STATUS, req.Groupid, userid, myid,
			*req.OurPostingStatus)
	}

	if req.Role != nil {
		targetRole := *req.Role
		if targetRole != utils.ROLE_MEMBER && targetRole != utils.ROLE_MODERATOR && targetRole != utils.ROLE_OWNER {
			return fiber.NewError(fiber.StatusBadRequest, "Invalid role: must be Member, Moderator, or Owner")
		}

		// Must be a mod/owner of the group (or admin/support) to change anyone's role.
		if !isModOfGroup(myid, req.Groupid) {
			return fiber.NewError(fiber.StatusForbidden, "Only moderators can change roles")
		}
		if !mayActOnMember(myid, userid, req.Groupid) {
			return fiber.NewError(fiber.StatusForbidden, msgOnlyOwnerActsOnOwner)
		}
		if lockdown.GateMod(c, myid) {
			return nil
		}

		// Only owners (or admin/support) can promote to Moderator or Owner. A Moderator can
		// demote a Moderator to Member, and nobody but an Owner can touch an Owner (above).
		callerRole := getRoleForGroup(myid, req.Groupid)
		if targetRole == utils.ROLE_MODERATOR || targetRole == utils.ROLE_OWNER {
			if callerRole != utils.ROLE_OWNER {
				return fiber.NewError(fiber.StatusForbidden, "Only owners can promote to moderator or owner")
			}

			// A TrashNothing account belongs to a partner's member, not a volunteer,
			// and cannot be merged with a Freegle account, so it never moderates.
			if isTrashNothingAccount(userid) {
				return fiber.NewError(fiber.StatusBadRequest, "A TrashNothing account cannot be a moderator or owner")
			}
		}

		db.Table("memberships").Where("userid = ? AND groupid = ? AND collection = ?", userid, req.Groupid, utils.COLLECTION_APPROVED).
			Update("role", targetRole)
		logMembershipAction(log.LOG_TYPE_USER, log.LOG_SUBTYPE_ROLE_CHANGE, req.Groupid, userid, myid, targetRole)

		// V1 parity (User::updateSystemRole, legacy V1 PHP implementation):
		// changes to memberships.role must propagate to users.systemrole so the
		// global Moderator flag stays in sync. The frontend reads users.systemrole
		// to render the crown next to a user (ModLogUser.vue, byline avatars,
		// Discourse SSO). Without this, a per-group Moderator shows the crown on
		// the members page but the plain User icon in the group logs — the
		// Discourse #9481 post 545 "Trainee not showing as a Mod in the group
		// logs" report, root cause confirmed against prod (e.g. uid 41231435
		// DixieKay promoted 2026-05-27, memberships.role='Moderator' but
		// users.systemrole still 'User').
		if targetRole == utils.ROLE_MODERATOR || targetRole == utils.ROLE_OWNER {
			// Promote: only flip 'User' to 'Moderator'. V1 used the same
			// guard (UPDATE … WHERE systemrole = 'User') so Support / Admin
			// users are never silently demoted to Moderator.
			db.Table("users").Where("id = ? AND systemrole = ?", userid, utils.SYSTEMROLE_USER).
				Update("systemrole", utils.SYSTEMROLE_MODERATOR)
		} else {
			// Demote: V1 only reverts systemrole to 'User' if the user no
			// longer holds Moderator / Owner on ANY other approved group.
			// Otherwise they're still a mod elsewhere and stay Moderator.
			var remaining int64
			db.Table("memberships").Where("userid = ? AND role IN (?, ?) AND collection = ?",
				userid, utils.ROLE_MODERATOR, utils.ROLE_OWNER, utils.COLLECTION_APPROVED).
				Count(&remaining)
			if remaining == 0 {
				db.Table("users").Where("id = ? AND systemrole = ?", userid, utils.SYSTEMROLE_MODERATOR).
					Update("systemrole", utils.SYSTEMROLE_USER)
			}
		}
	}

	return c.JSON(fiber.Map{"ret": 0, "status": "Success"})
}

// hasTieToGroup reports whether the user has, or had, anything to do with the group: a
// membership in any state, a past one, a ban, a chat with its volunteers or a post on it.
func hasTieToGroup(db *gorm.DB, userid uint64, groupid uint64) bool {
	checks := []*gorm.DB{
		db.Table("memberships").Where("userid = ? AND groupid = ?", userid, groupid),
		db.Table("memberships_history").Where("userid = ? AND groupid = ?", userid, groupid),
		db.Table("users_banned").Where("userid = ? AND groupid = ?", userid, groupid),
		db.Table("chat_rooms").Where("user1 = ? AND groupid = ? AND chattype = ?", userid, groupid, utils.CHAT_TYPE_USER2MOD),
		db.Table("messages").Joins("INNER JOIN messages_groups ON messages_groups.msgid = messages.id").
			Where("messages.fromuser = ? AND messages_groups.groupid = ?", userid, groupid),
	}
	for _, q := range checks {
		var n int64
		q.Limit(1).Count(&n)
		if n > 0 {
			return true
		}
	}
	return false
}
