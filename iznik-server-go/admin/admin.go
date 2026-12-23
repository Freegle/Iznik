package admin

import (
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/freegle/iznik-server-go/auth"
	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/localreach"
	"github.com/freegle/iznik-server-go/lockdown"
	"github.com/freegle/iznik-server-go/queue"
	"github.com/freegle/iznik-server-go/user"
	"github.com/freegle/iznik-server-go/utils"
	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type Admin struct {
	ID        uint64  `json:"id"`
	Createdby *uint64 `json:"-"`
	// CreatedbyUser is what the API returns as "createdby": the creator's id and name, as V1's
	// Admin::getPublic did. ModAdmin reads createdby.displayname and createdby.id.
	CreatedbyUser *AdminUser `json:"createdby" gorm:"-"`
	Subject       *string    `json:"subject"`
	Text          *string    `json:"text"`
	// Mjml is the optional MJML version of the body, used for the HTML part. Text stays the plain-text part.
	Mjml          *string    `json:"mjml"`
	CTA_Text      *string    `json:"ctatext"`
	CTA_Link      *string    `json:"ctalink"`
	Created       *time.Time `json:"created"`
	Complete      *time.Time `json:"complete"`
	Heldby        *uint64    `json:"heldby"`
	Heldat        *time.Time `json:"heldat"`
	Parentid      *uint64    `json:"parentid"`
	Activeonly    bool       `json:"activeonly"`
	Sendafter     *time.Time `json:"sendafter"`
	Pending       bool       `json:"pending"`
	Essential     bool       `json:"essential"`
	Template      *string    `json:"template"`
	Editprotected bool       `json:"editprotected"`
	// Editedat is when the content was last changed. An approval sends back the value it read
	// (see PatchAdminRequest.Editedat).
	Editedat *time.Time `json:"editedat"`
	// Who it goes to. National sends to every member and only Support or Admin may set it.
	// Otherwise it goes to members within reachmiles of lat/lng, and with neither, to nobody.
	National     bool     `json:"national"`
	Lat          *float64 `json:"lat"`
	Lng          *float64 `json:"lng"`
	Reachminutes *int     `json:"reachminutes"`
	Reachmiles   *float64 `json:"reachmiles"`
	// Unedited is set on a copy of a suggested ADMIN that is still exactly as suggested; it can be
	// approved without a test.
	Unedited bool `json:"unedited" gorm:"-"`
}

// AdminUser is the creator of an admin, as V1 returned it.
type AdminUser struct {
	ID          uint64 `json:"id"`
	Displayname string `json:"displayname"`
}

// adminColumns are the admins columns returned to moderators. V1's Admin publicatts.
const adminColumns = "id, createdby, subject, text, mjml, ctatext, ctalink, created, complete, heldby, heldat, " +
	"pending, parentid, activeonly, sendafter, essential, template, editprotected, editedat, national, lat, lng, reachminutes, reachmiles"

// addUnedited marks the copies of suggested ADMINs that are still exactly as suggested.
func addUnedited(db *gorm.DB, admins []Admin) {
	ids := []uint64{}
	for _, a := range admins {
		if a.Parentid != nil {
			ids = append(ids, a.ID)
		}
	}
	unedited := uneditedCopies(db, ids)
	for i := range admins {
		admins[i].Unedited = unedited[admins[i].ID]
	}
}

// addCreators fills in createdby as {id, displayname}.
func addCreators(db *gorm.DB, admins []Admin) {
	ids := []uint64{}
	for _, a := range admins {
		if a.Createdby != nil {
			ids = append(ids, *a.Createdby)
		}
	}
	if len(ids) == 0 {
		return
	}

	type nameRow struct {
		ID          uint64
		Displayname string
	}
	var rows []nameRow
	db.Table("users").
		Select("id, COALESCE(NULLIF(fullname, ''), TRIM(CONCAT_WS(' ', firstname, lastname))) AS displayname").
		Where("id IN (?)", ids).Scan(&rows)
	names := map[uint64]string{}
	for _, r := range rows {
		names[r.ID] = r.Displayname
	}

	for i := range admins {
		if admins[i].Createdby != nil {
			if n, ok := names[*admins[i].Createdby]; ok {
				admins[i].CreatedbyUser = &AdminUser{ID: *admins[i].Createdby, Displayname: n}
			}
		}
	}
}

// normaliseSendAfter accepts ISO 8601 (e.g. "2006-01-02T15:04:05Z", or a browser datetime-local value)
// and converts it to the MySQL DATETIME format ("2006-01-02 15:04:05") which strict mode requires.
// Nil or empty means no send-after time, which is stored as NULL.
func normaliseSendAfter(in *string) interface{} {
	if in == nil || *in == "" {
		return nil
	}
	for _, layout := range []string{time.RFC3339, "2006-01-02T15:04:05", "2006-01-02T15:04", "2006-01-02 15:04:05"} {
		if t, err := time.Parse(layout, *in); err == nil {
			return t.UTC().Format("2006-01-02 15:04:05")
		}
	}
	return *in
}

// GetAdmin handles GET /admin/:id - get a single admin by ID.
//
// @Summary Get a specific admin message
// @Tags admin
// @Produce json
// @Param id path integer true "Admin ID"
// @Success 200 {object} map[string]interface{}
// @Router /modtools/admin/{id} [get]
func GetAdmin(c *fiber.Ctx) error {
	myid := user.WhoAmI(c)
	if myid == 0 {
		return fiber.NewError(fiber.StatusUnauthorized, "Not logged in")
	}

	id, err := strconv.ParseUint(c.Params("id"), 10, 64)
	if err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "Invalid admin ID")
	}

	if !auth.IsModerator(myid) {
		return fiber.NewError(fiber.StatusForbidden, "Must be a moderator")
	}

	db := database.DBConn
	var admin Admin
	db.Table("admins").Select(adminColumns).Where("id = ?", id).Scan(&admin)

	if admin.ID == 0 {
		return fiber.NewError(fiber.StatusNotFound, "Admin not found")
	}

	one := []Admin{admin}
	addCreators(db, one)
	addUnedited(db, one)
	admin = one[0]

	return c.JSON(admin)
}

// maxAdminPage is the most ADMINs one request returns when it asks for a page.
const maxAdminPage = 100

// ListAdmins handles GET /admin - list admins for the national moderator pool.
//
// @Summary List admin messages
// @Tags admin
// @Produce json
// @Success 200 {object} map[string]interface{}
// @Router /modtools/admin [get]
func ListAdmins(c *fiber.Ctx) error {
	myid := user.WhoAmI(c)
	if myid == 0 {
		return fiber.NewError(fiber.StatusUnauthorized, "Not logged in")
	}

	if !auth.IsModerator(myid) {
		return fiber.NewError(fiber.StatusForbidden, "Must be a moderator")
	}

	db := database.DBConn

	pendingParam := c.Query("pending", "")

	// The Previous tab pages through the history: limit caps a page and before continues after
	// the last ADMIN of the previous one (the list is newest first).
	limit, _ := strconv.Atoi(c.Query("limit", "0"))
	if limit > maxAdminPage {
		limit = maxAdminPage
	}
	beforeID, _ := strconv.ParseUint(c.Query("before", "0"), 10, 64)

	// We deliberately do NOT filter on `complete` - the ModTools "Previous" tab is the
	// archive of *sent* admins (which have `complete` set), so filtering complete IS NULL
	// hid the entire history and left only stale, approved-but-never-sent admins on show
	// (Discourse 9816). The frontend partitions pending vs previous client-side by the
	// `pending` flag.
	tx := db.Table("admins a").Select("a.id, a.createdby, a.subject, a.text, a.mjml, a.ctatext, " +
		"a.ctalink, a.created, a.complete, a.heldby, a.heldat, a.pending, a.parentid, a.activeonly, " +
		"a.sendafter, a.essential, a.template, a.editprotected, a.editedat")

	if pendingParam == "true" {
		tx = tx.Where("a.pending = 1")
	} else if pendingParam == "false" {
		tx = tx.Where("a.pending = 0")
	}

	if beforeID > 0 {
		tx = tx.Where("(a.created, a.id) < (SELECT b.created, b.id FROM admins b WHERE b.id = ?)", beforeID)
	}

	tx = tx.Order("a.created DESC, a.id DESC")
	if limit > 0 {
		tx = tx.Limit(limit)
	}

	var admins []Admin
	tx.Scan(&admins)

	if admins == nil {
		admins = make([]Admin, 0)
	}

	addCreators(db, admins)
	addUnedited(db, admins)

	return c.JSON(admins)
}

type PostAdminRequest struct {
	ID            uint64  `json:"id"`
	Action        string  `json:"action"`
	Subject       string  `json:"subject"`
	Text          string  `json:"text"`
	Mjml          *string `json:"mjml,omitempty"`
	CTA_Text      *string `json:"ctatext,omitempty"`
	CTA_Link      *string `json:"ctalink,omitempty"`
	Essential     *bool   `json:"essential,omitempty"`
	Template      *string `json:"template,omitempty"`
	Editprotected *bool   `json:"editprotected,omitempty"`
	SendAfter     *string `json:"sendafter,omitempty"`
	// Email is the one address a Test goes to.
	Email string `json:"email,omitempty"`
	// Who it goes to; see Admin.National.
	National     *bool    `json:"national,omitempty"`
	Lat          *float64 `json:"lat,omitempty"`
	Lng          *float64 `json:"lng,omitempty"`
	Reachminutes *int     `json:"reachminutes,omitempty"`
}

// checkNewAdmin applies the rules shared by Test and Create: what the content may contain. Who may
// send is the moderator check in PostAdmin. It returns nil if the request is acceptable.
func checkNewAdmin(myid uint64, req PostAdminRequest) error {
	if req.Subject == "" {
		return fiber.NewError(fiber.StatusBadRequest, "subject is required")
	}

	if strings.TrimSpace(req.Text) == "" {
		return fiber.NewError(fiber.StatusBadRequest, "text is required")
	}

	if msg := checkText(req.Text); msg != "" {
		return fiber.NewError(fiber.StatusBadRequest, msg)
	}

	if req.Mjml != nil {
		if msg := checkMjml(*req.Mjml); msg != "" {
			return fiber.NewError(fiber.StatusBadRequest, msg)
		}
	}

	return nil
}

// nilIfBlank stores an empty optional MJML part as NULL.
func nilIfBlank(s *string) interface{} {
	if s == nil || strings.TrimSpace(*s) == "" {
		return nil
	}
	return *s
}

// PostAdmin handles POST /admin - action-based handler for Create, Test, Hold, Release.
//
// @Summary Create an admin message
// @Tags admin
// @Accept json
// @Produce json
// @Success 200 {object} map[string]interface{}
// @Router /modtools/admin [post]
func PostAdmin(c *fiber.Ctx) error {
	myid := user.WhoAmI(c)
	if myid == 0 {
		return fiber.NewError(fiber.StatusUnauthorized, "Not logged in")
	}

	if lockdown.GateMod(c, myid) {
		return nil
	}

	if !auth.IsModerator(myid) {
		return fiber.NewError(fiber.StatusForbidden, "Must be a moderator")
	}

	var req PostAdminRequest
	if err := c.BodyParser(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "Invalid request body")
	}

	db := database.DBConn

	switch req.Action {
	case "Hold":
		if req.ID == 0 {
			return fiber.NewError(fiber.StatusBadRequest, "id is required")
		}

		// Don't take a hold off another mod - Release is the way to do that.
		if holder, name := adminHeldByAnother(db, req.ID, myid); holder != 0 {
			return heldByAnotherResponse(c, holder, name)
		}

		// V1 recorded when the hold was taken as well as who took it; ModAdmin shows it.
		db.Table("admins").Where("id = ?", req.ID).
			Updates(map[string]interface{}{"heldby": myid, "heldat": gorm.Expr("NOW()")})
		return c.JSON(fiber.Map{"success": true})

	case "Release":
		if req.ID == 0 {
			return fiber.NewError(fiber.StatusBadRequest, "id is required")
		}

		db.Table("admins").Where("id = ?", req.ID).Update("heldby", gorm.Expr("NULL"))
		return c.JSON(fiber.Map{"success": true})

	case "Test":
		// Send this ADMIN, as it would go to a member, to one address. The token returned is
		// what lets Create go ahead with exactly this content.
		if err := checkNewAdmin(myid, req); err != nil {
			return err
		}

		email := checkTestEmail(req.Email)
		if email == "" {
			return fiber.NewError(fiber.StatusBadRequest, "Give one email address to send the test to")
		}

		content := contentOf(req)
		if err := queue.QueueTask(queue.TaskEmailAdminTest, map[string]interface{}{
			"user_id":   myid,
			"email":     email,
			"subject":   content.Subject,
			"text":      content.Text,
			"mjml":      content.Mjml,
			"ctatext":   content.CTAText,
			"ctalink":   content.CTALink,
			"essential": content.Essential,
			"template":  content.Template,
		}); err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, "Failed to queue test email")
		}

		return c.JSON(fiber.Map{"success": true, "testtoken": testToken(myid, content)})

	case "", "Create":
		// Create new admin.
		if err := checkNewAdmin(myid, req); err != nil {
			return err
		}

		essential := true
		if req.Essential != nil {
			essential = *req.Essential
		}

		template := ""
		if req.Template != nil {
			template = *req.Template
		}

		sendAfter := normaliseSendAfter(req.SendAfter)

		// Table()+map Create reads the generated id back from the same
		// sql.Result the INSERT returned, under the map key "@id" - see
		// test/insertid_gorm_writeback_test.go.
		row := map[string]interface{}{
			"createdby":     myid,
			"subject":       req.Subject,
			"text":          req.Text,
			"mjml":          nilIfBlank(req.Mjml),
			"ctatext":       req.CTA_Text,
			"ctalink":       req.CTA_Link,
			"essential":     essential,
			"template":      template,
			"editprotected": req.Editprotected != nil && *req.Editprotected,
			"sendafter":     sendAfter,
			"created":       gorm.Expr("NOW()"),
		}
		audience, err := audienceColumns(myid, req.National, req.Lat, req.Lng, req.Reachminutes)
		if err != nil {
			return err
		}
		for k, v := range audience {
			row[k] = v
		}
		if err := db.Table("admins").Create(row).Error; err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, "Failed to create admin")
		}

		var id uint64
		lastID, _ := row["@id"].(int64)
		if lastID > 0 {
			id = uint64(lastID)
		}

		return c.JSON(fiber.Map{"id": id})

	default:
		// An action this API does not know must not fall through to creating an ADMIN: a newer
		// ModTools asking for one would otherwise make a pending ADMIN by accident.
		return fiber.NewError(fiber.StatusBadRequest, "Unknown action "+req.Action)
	}
}

type PatchAdminRequest struct {
	ID            uint64  `json:"id"`
	Subject       *string `json:"subject,omitempty"`
	Text          *string `json:"text,omitempty"`
	Mjml          *string `json:"mjml,omitempty"`
	Complete      *string `json:"complete,omitempty"`
	Pending       *bool   `json:"pending,omitempty"`
	CTA_Text      *string `json:"ctatext,omitempty"`
	CTA_Link      *string `json:"ctalink,omitempty"`
	Essential     *bool   `json:"essential,omitempty"`
	Template      *string `json:"template,omitempty"`
	Editprotected *bool   `json:"editprotected,omitempty"`
	// Sendafter is held raw so an explicit null or "" (clear it) can be told from absent.
	Sendafter json.RawMessage `json:"sendafter,omitempty"`
	// Who it goes to; see Admin.National.
	National     *bool    `json:"national,omitempty"`
	Lat          *float64 `json:"lat,omitempty"`
	Lng          *float64 `json:"lng,omitempty"`
	Reachminutes *int     `json:"reachminutes,omitempty"`
	// TestToken is what a Test returned. Approving (pending false) an ADMIN with an MJML version needs
	// one for exactly the content being approved, unless it is a copy of a suggestion nobody edited.
	TestToken string `json:"testtoken,omitempty"`
	// Editedat is the ADMIN's editedat as the approver read it (null when it was never edited).
	// Approving needs it to match, so nobody approves text they have not seen.
	Editedat *string `json:"editedat,omitempty"`
}

// errAdminHeld and errAdminChanged stop the PATCH transaction; the handler writes the answer.
var (
	errAdminHeld    = errors.New("held by another moderator")
	errAdminChanged = errors.New("changed since read")
)

// adminChangedMessage is what an approver is told when the ADMIN changed after they read it.
const adminChangedMessage = "This ADMIN has been changed. Please read it again before you approve it."

// sawCurrent says whether the editedat an approver sent is the stored one. An ADMIN never
// edited matches a missing or null value; an edited one needs the same second.
func sawCurrent(sent *string, stored *time.Time) bool {
	if stored == nil {
		return sent == nil || *sent == ""
	}
	if sent == nil {
		return false
	}
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02 15:04:05"} {
		if t, err := time.Parse(layout, *sent); err == nil {
			return t.Unix() == stored.Unix()
		}
	}
	return false
}

// approvedContent is what an ADMIN will send once this PATCH is applied: the saved content with
// any fields the request changes.
func approvedContent(db *gorm.DB, req PatchAdminRequest) emailContent {
	content := storedContent(db, req.ID)
	if req.Subject != nil {
		content.Subject = *req.Subject
	}
	if req.Text != nil {
		content.Text = *req.Text
	}
	if req.Mjml != nil {
		content.Mjml = *req.Mjml
	}
	if req.CTA_Text != nil {
		content.CTAText = *req.CTA_Text
	}
	if req.CTA_Link != nil {
		content.CTALink = *req.CTA_Link
	}
	if req.Essential != nil {
		content.Essential = *req.Essential
	}
	if req.Template != nil {
		content.Template = *req.Template
	}
	return content
}

// contentChanges reports whether the request edits what the email will say.
func contentChanges(req PatchAdminRequest) bool {
	return req.Subject != nil || req.Text != nil || req.Mjml != nil || req.CTA_Text != nil ||
		req.CTA_Link != nil || req.Essential != nil || req.Template != nil
}

// PatchAdmin handles PATCH /admin - update an admin.
//
// @Summary Update an admin message
// @Tags admin
// @Accept json
// @Produce json
// @Success 200 {object} map[string]interface{}
// @Router /modtools/admin [patch]
// adminHeldByAnother returns the id and name of a DIFFERENT moderator holding this
// admin message, or 0 if it is free to act on.
func adminHeldByAnother(db *gorm.DB, id uint64, myid uint64) (uint64, string) {
	var holder uint64
	db.Table("admins").Select("COALESCE(heldby, 0)").Where("id = ?", id).Scan(&holder)
	if holder == 0 || holder == myid {
		return 0, ""
	}
	var name string
	db.Table("users").Select(utils.UserNameSQL).Where("id = ?", holder).Scan(&name)
	return holder, name
}

// heldByAnotherResponse is the 409 a moderation action gets when someone else holds
// the item, carrying who so the UI can name them rather than just failing.
func heldByAnotherResponse(c *fiber.Ctx, holder uint64, name string) error {
	return c.Status(fiber.StatusConflict).JSON(fiber.Map{
		"ret":        1,
		"status":     "Held by another moderator",
		"heldby":     holder,
		"heldbyname": name,
	})
}

func PatchAdmin(c *fiber.Ctx) error {
	myid := user.WhoAmI(c)
	if myid == 0 {
		return fiber.NewError(fiber.StatusUnauthorized, "Not logged in")
	}

	if lockdown.GateMod(c, myid) {
		return nil
	}

	if !auth.IsModerator(myid) {
		return fiber.NewError(fiber.StatusForbidden, "Must be a moderator")
	}

	var req PatchAdminRequest
	if err := c.BodyParser(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "Invalid request body")
	}

	if req.ID == 0 {
		return fiber.NewError(fiber.StatusBadRequest, "id is required")
	}

	// Validate sendafter before changing anything. V1 allowed it to be set by PATCH; null or ""
	// clears it.
	var sendafterVal interface{}
	sendafterSet := len(req.Sendafter) > 0
	if sendafterSet {
		var sa *string
		if err := json.Unmarshal(req.Sendafter, &sa); err != nil {
			return fiber.NewError(fiber.StatusBadRequest, "Invalid sendafter")
		}
		sendafterVal = normaliseSendAfter(sa)
		if str, ok := sendafterVal.(string); ok {
			if _, err := time.Parse("2006-01-02 15:04:05", str); err != nil {
				return fiber.NewError(fiber.StatusBadRequest, "Invalid sendafter")
			}
		}
	}

	if req.Text != nil {
		if strings.TrimSpace(*req.Text) == "" {
			return fiber.NewError(fiber.StatusBadRequest, "text is required")
		}
		if msg := checkText(*req.Text); msg != "" {
			return fiber.NewError(fiber.StatusBadRequest, msg)
		}
	}
	if req.Mjml != nil {
		if msg := checkMjml(*req.Mjml); msg != "" {
			return fiber.NewError(fiber.StatusBadRequest, msg)
		}
	}

	// Everything that reads the ADMIN and writes it runs under a lock on its row, so an edit
	// and an approval sent at the same time cannot interleave: the approval either sees the
	// edit (and is refused) or goes first.
	var holder uint64
	var holderName string
	err := database.DBConn.Transaction(func(db *gorm.DB) error {
		var locked uint64
		db.Table("admins").Clauses(clause.Locking{Strength: "UPDATE"}).Select("id").Where("id = ?", req.ID).Scan(&locked)
		if locked == 0 {
			return fiber.NewError(fiber.StatusNotFound, "ADMIN not found")
		}

		// Editing or completing an admin message another mod is holding is exactly the
		// case the hold exists to prevent.
		if holder, holderName = adminHeldByAnother(db, req.ID, myid); holder != 0 {
			return errAdminHeld
		}

		// An ADMIN with an MJML version does not go to members until somebody has seen a test of
		// exactly what will be sent: designed email is easy to get wrong in ways the text never is.
		// Text-only ADMINs, and copies of a suggested ADMIN that nobody has changed, need no test.
		if req.Pending != nil && !*req.Pending {
			content := approvedContent(db, req)
			unedited := !contentChanges(req) && uneditedCopies(db, []uint64{req.ID})[req.ID]
			if strings.TrimSpace(content.Mjml) != "" && !unedited && !testTokenValid(req.TestToken, myid, content) {
				return fiber.NewError(fiber.StatusBadRequest,
					"This ADMIN has a designed (MJML) version, so send a test of it before approving it. Any change after the test needs a new test.")
			}
		}

		var stored struct {
			National     bool
			Lat          *float64
			Lng          *float64
			Reachminutes *int
			Sendafter    *string
			Pending      bool
			Editedat     *time.Time
		}
		db.Table("admins").
			Select("national, lat, lng, reachminutes, DATE_FORMAT(sendafter, '%Y-%m-%d %H:%i:%s') AS sendafter, pending, editedat").
			Where("id = ?", req.ID).Scan(&stored)

		// An approval is of the version the approver read. If the ADMIN was edited since, they
		// read it again first.
		if req.Pending != nil && !*req.Pending && !sawCurrent(req.Editedat, stored.Editedat) {
			return errAdminChanged
		}

		// Sending to the whole country is for Support and Admin, as an ADMIN with no community was
		// when there were communities. So is any change to one that goes to the whole country:
		// otherwise a moderator could rewrite it after Support approved it.
		if ((req.National != nil && *req.National) || stored.National) && !auth.IsAdminOrSupport(myid) {
			return fiber.NewError(fiber.StatusForbidden, "Only Support or Admin can change an ADMIN to the whole country")
		}

		// An approved ADMIN whose content, link, audience or send time changes goes back to pending,
		// so it is approved again (and, with a designed version, tested again) before it is sent.
		// The same request may approve it again, and then the checks below apply.
		// A request that sends the same values again changes nothing and leaves it approved.
		floatChanged := func(in, was *float64) bool { return in != nil && (was == nil || *in != *was) }
		sendafterChanged := false
		if sendafterSet {
			was := ""
			if stored.Sendafter != nil {
				was = *stored.Sendafter
			}
			now, _ := sendafterVal.(string)
			sendafterChanged = now != was
		}
		changed := approvedContent(db, req) != storedContent(db, req.ID) ||
			(req.National != nil && *req.National != stored.National) ||
			floatChanged(req.Lat, stored.Lat) || floatChanged(req.Lng, stored.Lng) ||
			(req.Reachminutes != nil && (stored.Reachminutes == nil || *req.Reachminutes != *stored.Reachminutes)) ||
			sendafterChanged
		if !stored.Pending && req.Pending == nil && changed {
			back := true
			req.Pending = &back
		}

		if req.Pending != nil && !*req.Pending {
			national := stored.National
			if req.National != nil {
				national = *req.National
			}
			if national && !auth.IsAdminOrSupport(myid) {
				return fiber.NewError(fiber.StatusForbidden, "Only Support or Admin can approve an ADMIN to the whole country")
			}
			if !national && stored.Lat == nil && req.Lat == nil {
				return fiber.NewError(fiber.StatusBadRequest, "Choose who this ADMIN goes to before approving it")
			}
		}

		if req.National != nil {
			db.Table("admins").Where("id = ?", req.ID).Update("national", *req.National)
		}
		if req.Lat != nil || req.Lng != nil || req.Reachminutes != nil {
			if err := localreach.Update(db, "admins", "createdby", req.ID, req.Lat, req.Lng, req.Reachminutes); err != nil {
				return err
			}
		}

		if req.Subject != nil {
			db.Table("admins").Where("id = ?", req.ID).Update("subject", *req.Subject)
		}
		if req.Text != nil {
			db.Table("admins").Where("id = ?", req.ID).Update("text", *req.Text)
		}
		if req.Mjml != nil {
			db.Table("admins").Where("id = ?", req.ID).Update("mjml", nilIfBlank(req.Mjml))
		}
		if req.Complete != nil {
			// Completing is terminal, so drop the hold with it. Leaving it set pinned the
			// message as "Held" indefinitely, so it stayed locked to a mod who had already
			// finished with it and only a manual Release cleared it.
			db.Table("admins").Where("id = ?", req.ID).
				Updates(map[string]interface{}{"complete": gorm.Expr("NOW()"), "heldby": gorm.Expr("NULL")})
		}
		if req.Pending != nil {
			var val int
			if *req.Pending {
				val = 1
			}
			db.Table("admins").Where("id = ?", req.ID).Update("pending", val)
		}
		if req.CTA_Text != nil {
			db.Table("admins").Where("id = ?", req.ID).Update("ctatext", *req.CTA_Text)
		}
		if req.CTA_Link != nil {
			db.Table("admins").Where("id = ?", req.ID).Update("ctalink", *req.CTA_Link)
		}
		if req.Essential != nil {
			db.Table("admins").Where("id = ?", req.ID).Update("essential", *req.Essential)
		}
		if req.Template != nil {
			db.Table("admins").Where("id = ?", req.ID).Update("template", *req.Template)
		}
		if req.Editprotected != nil {
			db.Table("admins").Where("id = ?", req.ID).Update("editprotected", *req.Editprotected)
		}
		if sendafterSet {
			db.Table("admins").Where("id = ?", req.ID).Update("sendafter", sendafterVal)
		}

		// Track who changed the content and when. Approving, completing or protecting it is
		// not an edit, so it leaves editedat as the approver read it.
		if changed {
			db.Table("admins").Where("id = ?", req.ID).
				Updates(map[string]interface{}{"editedat": gorm.Expr("NOW()"), "editedby": myid})
		}
		return nil
	})

	switch {
	case errors.Is(err, errAdminHeld):
		return heldByAnotherResponse(c, holder, holderName)
	case errors.Is(err, errAdminChanged):
		return c.Status(fiber.StatusConflict).JSON(fiber.Map{"ret": 409, "status": adminChangedMessage, "message": adminChangedMessage})
	case err != nil:
		return err
	}

	return c.JSON(fiber.Map{"success": true})
}

type DeleteAdminRequest struct {
	ID uint64 `json:"id"`
}

// DeleteAdmin handles DELETE /admin - delete an admin.
//
// @Summary Delete an admin message
// @Tags admin
// @Produce json
// @Success 200 {object} map[string]interface{}
// @Router /modtools/admin [delete]
func DeleteAdmin(c *fiber.Ctx) error {
	myid := user.WhoAmI(c)
	if myid == 0 {
		return fiber.NewError(fiber.StatusUnauthorized, "Not logged in")
	}

	if lockdown.GateMod(c, myid) {
		return nil
	}

	if !auth.IsModerator(myid) {
		return fiber.NewError(fiber.StatusForbidden, "Must be a moderator")
	}

	// Support both body and query parameter for ID.
	var id uint64
	var req DeleteAdminRequest
	if err := c.BodyParser(&req); err == nil && req.ID > 0 {
		id = req.ID
	} else {
		id, _ = strconv.ParseUint(c.Query("id", "0"), 10, 64)
	}

	if id == 0 {
		return fiber.NewError(fiber.StatusBadRequest, "id is required")
	}

	db := database.DBConn

	db.Table("admins").Where("id = ?", id).Delete(nil)

	return c.JSON(fiber.Map{"success": true})
}

// audienceColumns works out who a new ADMIN goes to. National is the whole country and is for
// Support and Admin only. Anything else is shown around a centre, the place given or the
// sender's own location, out to a drive time, exactly as an event is (see localreach).
func audienceColumns(myid uint64, national *bool, lat, lng *float64, minutes *int) (map[string]interface{}, error) {
	if national != nil && *national {
		if !auth.IsAdminOrSupport(myid) {
			return nil, fiber.NewError(fiber.StatusForbidden, "Only Support or Admin can send an ADMIN to the whole country")
		}
		return map[string]interface{}{"national": true}, nil
	}

	reach, ok := localreach.Resolve(myid, lat, lng, minutes)
	if !ok {
		return nil, fiber.NewError(fiber.StatusBadRequest, "Choose where this ADMIN goes - give a postcode")
	}
	cols := reach.Columns()
	cols["national"] = false
	return cols, nil
}
