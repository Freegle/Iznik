package alert

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"

	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/user"
	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"
)

var htmlTagRE = regexp.MustCompile(`(?s)<[^>]*>`)

// htmlIsBlank reports whether an HTML fragment carries no visible text. The ModTools alert
// composer has a plain-text textarea AND a separate Quill editor, and only the textarea is
// required. An untouched Quill editor does not serialise to "" — it emits an empty-document
// sentinel like "<p><br></p>". A bare `html == ""` check therefore lets that through, and the
// alert mails out with the boilerplate wrapper and no message in it (hit live 2026-07-13 on a
// Freegle-wide alert to every mod). Strip tags and blank entities and see if anything is left,
// so any editor's flavour of "empty" falls back to the text body.
func htmlIsBlank(s string) bool {
	t := htmlTagRE.ReplaceAllString(s, "")
	t = strings.ReplaceAll(t, "&nbsp;", " ")
	t = strings.ReplaceAll(t, "&#160;", " ")
	t = strings.ReplaceAll(t, "\u00a0", " ")
	return strings.TrimSpace(t) == ""
}

type Alert struct {
	ID        uint64  `json:"id" gorm:"primary_key"`
	Createdby *uint64 `json:"createdby"`
	Groupid   *uint64 `json:"groupid"`
	From      string  `json:"from"`
	To        string  `json:"to"`
	Subject   string  `json:"subject"`
	Text      string  `json:"text"`
	Html      string  `json:"html"`
	Askclick  int     `json:"askclick"`
	Tryhard   int     `json:"tryhard"`
	// Requirereply is the "moderators must reply" flag. The member's quoted email and the attachments
	// are not here: the mail carries them, and nothing in ModTools reads them back.
	Requirereply int    `json:"requirereply"`
	Cancelled    string `json:"cancelled"`
	Complete     string `json:"complete"`
	Created      string `json:"created"`
}

func (Alert) TableName() string {
	return "alerts"
}

type AlertStats struct {
	Responses []AlertResponseStat `json:"responses"`
	Reached   int64               `json:"reached"`
	Replied   int64               `json:"replied"`
}

type AlertResponseStat struct {
	Response string `json:"response"`
	Count    int64  `json:"count"`
}

// mayReadAlert reports whether myid may read an alert: Admin and Support, its sender, and the
// moderators it went to (those of its community, or every moderator for an alert to all).
func mayReadAlert(myid uint64, a Alert) bool {
	if myid == 0 {
		return false
	}
	if a.Createdby != nil && *a.Createdby == myid {
		return true
	}
	if a.Groupid != nil && *a.Groupid > 0 {
		return user.IsModOfGroup(myid, *a.Groupid)
	}
	return user.IsModOfAnyGroup(myid)
}

// GetAlert handles GET /alert/:id.
//
// @Summary Get alert by ID
// @Description Returns a single alert by ID to Admin/Support, its sender and the moderators it went to. Admin/Support users also get tracking stats.
// @Tags alert
// @Produce json
// @Param id path integer true "Alert ID"
// @Success 200 {object} map[string]interface{}
// @Failure 403 {object} fiber.Error "Not allowed to see this alert"
// @Failure 404 {object} fiber.Error "Alert not found"
// @Router /api/alert/{id} [get]
func GetAlert(c *fiber.Ctx) error {
	myid := user.WhoAmI(c)
	db := database.DBConn

	id, err := strconv.ParseUint(c.Params("id"), 10, 64)
	if err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "Invalid ID")
	}

	var a Alert
	db.Table("alerts").
		Select("id, createdby, groupid, `from`, `to`, subject, text, html, askclick, tryhard, requirereply, cancelled, complete, created").
		Where("id = ?", id).
		Scan(&a)

	if a.ID == 0 {
		return fiber.NewError(fiber.StatusNotFound, "Alert not found")
	}

	if !mayReadAlert(myid, a) {
		return fiber.NewError(fiber.StatusForbidden, "Not allowed to see this alert")
	}

	response := fiber.Map{
		"ret":    0,
		"status": "Success",
		"alert":  a,
	}

	// If the caller is admin/support, include tracking stats.
	if myid > 0 && user.IsAdminOrSupport(myid) {
		var stats AlertStats

		// Get response counts.
		var responseCounts []AlertResponseStat
		db.Table("alerts_tracking").
			Select("response, COUNT(*) AS count").
			Where("alertid = ? AND response IS NOT NULL", id).
			Group("response").
			Scan(&responseCounts)
		if responseCounts == nil {
			responseCounts = make([]AlertResponseStat, 0)
		}
		stats.Responses = responseCounts

		// Get reached (total tracking entries).
		db.Table("alerts_tracking").Where("alertid = ?", id).Count(&stats.Reached)
		db.Table("alerts_acknowledgements").Where("alertid = ? AND replied IS NOT NULL", id).Count(&stats.Replied)

		// Merge stats into the alert map in the response.
		alertMap := response["alert"].(Alert)
		response["alert"] = fiber.Map{
			"id":           alertMap.ID,
			"createdby":    alertMap.Createdby,
			"groupid":      alertMap.Groupid,
			"from":         alertMap.From,
			"to":           alertMap.To,
			"subject":      alertMap.Subject,
			"text":         alertMap.Text,
			"html":         alertMap.Html,
			"askclick":     alertMap.Askclick,
			"tryhard":      alertMap.Tryhard,
			"requirereply": alertMap.Requirereply,
			"cancelled":    alertMap.Cancelled,
			"complete":     alertMap.Complete,
			"created":      alertMap.Created,
			"stats":        stats,
		}
	}

	return c.JSON(response)
}

// ListAlerts handles GET /alert - admin only.
//
// @Summary List all alerts
// @Description Returns all alerts ordered by creation date descending. Requires Admin or Support role.
// @Tags alert
// @Produce json
// @Security BearerAuth
// @Success 200 {object} map[string]interface{}
// @Failure 403 {object} fiber.Error "Not authorized"
// @Router /api/alert [get]
func ListAlerts(c *fiber.Ctx) error {
	myid := user.WhoAmI(c)
	if myid == 0 {
		return fiber.NewError(fiber.StatusUnauthorized, "Not logged in")
	}

	if !user.IsAdminOrSupport(myid) {
		return fiber.NewError(fiber.StatusForbidden, "Not authorized")
	}

	db := database.DBConn

	var alerts []Alert
	db.Table("alerts").
		Select("id, createdby, groupid, `from`, `to`, subject, text, html, askclick, tryhard, requirereply, cancelled, complete, created").
		Order("created DESC").
		Scan(&alerts)

	if alerts == nil {
		alerts = make([]Alert, 0)
	}

	return c.JSON(fiber.Map{
		"ret":    0,
		"status": "Success",
		"alerts": alerts,
	})
}

// CreateAlert handles PUT /alert - admin only.
//
// @Summary Create a new alert
// @Description Creates a new alert. Requires Admin or Support role.
// @Tags alert
// @Accept json
// @Produce json
// @Security BearerAuth
// @Success 200 {object} map[string]interface{}
// @Failure 401 {object} fiber.Error "Not logged in"
// @Failure 403 {object} fiber.Error "Not authorized"
// @Router /api/alert [put]
func CreateAlert(c *fiber.Ctx) error {
	myid := user.WhoAmI(c)
	if myid == 0 {
		return fiber.NewError(fiber.StatusUnauthorized, "Not logged in")
	}

	if !user.IsAdminOrSupport(myid) {
		return fiber.NewError(fiber.StatusForbidden, "Not authorized")
	}

	type CreateRequest struct {
		From     string          `json:"from"`
		To       string          `json:"to"`
		Subject  string          `json:"subject"`
		Text     string          `json:"text"`
		Html     string          `json:"html"`
		Groupid  json.RawMessage `json:"groupid"`
		Askclick *int            `json:"askclick"`
		Tryhard  *int            `json:"tryhard"`

		// Contacting one community's volunteers about a member: the member's original email, kept in
		// full, files to send with it, and whether each moderator must reply before carrying on.
		Quoted       string             `json:"quoted"`
		Attachments  []AttachmentUpload `json:"attachments"`
		Requirereply *int               `json:"requirereply"`
	}

	var req CreateRequest
	if err := c.BodyParser(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "Invalid request body")
	}

	// groupid is optional and loosely typed by the caller: a numeric id targets
	// one group, while null, absent, an empty string, or the sentinel
	// "AllFreegle" all mean "all Freegle groups" and are stored as NULL. The
	// ModTools "Contact group" composer sends the string "AllFreegle" for its
	// all-groups option, so accept it rather than 400ing on the type mismatch.
	var groupid *uint64
	if raw := strings.TrimSpace(string(req.Groupid)); raw != "" && raw != "null" && raw != `""` && raw != `"AllFreegle"` {
		var n uint64
		if err := json.Unmarshal(req.Groupid, &n); err != nil {
			return fiber.NewError(fiber.StatusBadRequest, "Invalid groupid")
		}
		groupid = &n
	}

	wantReply := req.Requirereply != nil && *req.Requirereply == 1
	if groupid == nil && (wantReply || strings.TrimSpace(req.Quoted) != "" || len(req.Attachments) > 0) {
		return fiber.NewError(fiber.StatusBadRequest, "The original email, attachments and required replies are only for a message to one community")
	}
	if len(req.Quoted) > maxQuotedBytes {
		return fiber.NewError(fiber.StatusBadRequest, "The original email is too long")
	}
	files, err := validateAttachments(req.Attachments)
	if err != nil {
		return err
	}

	// Defaults.
	if req.To == "" {
		req.To = "Mods"
	}
	if htmlIsBlank(req.Html) {
		req.Html = strings.ReplaceAll(req.Text, "\n", "<br>")
	}

	askclick := 1
	if req.Askclick != nil {
		askclick = *req.Askclick
	}
	tryhard := 1
	if req.Tryhard != nil {
		tryhard = *req.Tryhard
	}

	db := database.DBConn

	// Plain, isolated, literal single-row
	// INSERT; id read back via GORM's map-Create "@id" writeback. "from"/"to" are
	// MySQL reserved words, but the MySQL dialect's QuoteTo backtick-quotes every
	// identifier unconditionally, so no special-casing is needed here.
	row := map[string]interface{}{
		"createdby": myid,
		"groupid":   groupid,
		"from":      req.From,
		"to":        req.To,
		"subject":   req.Subject,
		"text":      req.Text,
		"html":      req.Html,
		"askclick":  askclick,
		"tryhard":   tryhard,
		"created":   gorm.Expr("NOW()"),
	}
	if wantReply {
		row["requirereply"] = 1
	}
	if strings.TrimSpace(req.Quoted) != "" {
		row["quoted"] = req.Quoted
	}
	if err := db.Table("alerts").Create(row).Error; err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to create alert")
	}
	alertIDInt, _ := row["@id"].(int64)
	alertID := uint64(alertIDInt)

	for _, f := range files {
		if err := db.Table("alerts_attachments").Create(map[string]interface{}{
			"alertid": alertID, "name": f.name, "mime": f.mime, "size": len(f.data), "data": f.data,
		}).Error; err != nil {
			// Do not leave a half-built alert for the mailer to pick up.
			db.Table("alerts").Where("id = ?", alertID).Delete(&Alert{})
			return fiber.NewError(fiber.StatusInternalServerError, "Failed to save attachment")
		}
	}

	return c.JSON(fiber.Map{
		"ret":    0,
		"status": "Success",
		"id":     alertID,
	})
}

// RecordAlert handles POST /modtools/alert - public access for tracking alert clicks.
// Records a click (action=clicked, trackid=<id>) into alerts_tracking.
func RecordAlert(c *fiber.Ctx) error {
	type RecordRequest struct {
		Action  string `json:"action"`
		Trackid uint64 `json:"trackid"`
	}

	var req RecordRequest
	_ = c.BodyParser(&req) // Ignore error: fields checked individually below.

	if req.Action == "clicked" && req.Trackid > 0 {
		db := database.DBConn
		db.Table("alerts_tracking").Where("id = ?", req.Trackid).
			Updates(map[string]interface{}{"responded": gorm.Expr("NOW()"), "response": gorm.Expr("'Clicked'")})
	}

	return c.JSON(fiber.Map{
		"ret":    0,
		"status": "Success",
	})
}
