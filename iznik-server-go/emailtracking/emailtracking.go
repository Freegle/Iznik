package emailtracking

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	neturl "net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/freegle/iznik-server-go/auth"
	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/misc"
	"github.com/freegle/iznik-server-go/user"
	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"
)

// EmailTracking represents an email tracking record
type EmailTracking struct {
	ID                 uint64     `json:"id" gorm:"primaryKey;column:id"`
	TrackingID         string     `json:"tracking_id" gorm:"column:tracking_id"`
	EmailType          string     `json:"email_type" gorm:"column:email_type"`
	UserID             *uint64    `json:"userid" gorm:"column:userid"`
	GroupID            *uint64    `json:"groupid" gorm:"column:groupid"`
	RecipientEmail     string     `json:"recipient_email" gorm:"column:recipient_email"`
	Subject            *string    `json:"subject" gorm:"column:subject"`
	Metadata           *string    `json:"metadata" gorm:"column:metadata"`
	SentAt             *time.Time `json:"sent_at" gorm:"column:sent_at"`
	DeliveredAt        *time.Time `json:"delivered_at" gorm:"column:delivered_at"`
	BouncedAt          *time.Time `json:"bounced_at" gorm:"column:bounced_at"`
	BounceType         *string    `json:"bounce_type" gorm:"column:bounce_type"`
	OpenedAt           *time.Time `json:"opened_at" gorm:"column:opened_at"`
	OpenedVia          *string    `json:"opened_via" gorm:"column:opened_via"`
	ClickedAt          *time.Time `json:"clicked_at" gorm:"column:clicked_at"`
	ClickedLink        *string    `json:"clicked_link" gorm:"column:clicked_link"`
	ScrollDepthPercent *uint8     `json:"scroll_depth_percent" gorm:"column:scroll_depth_percent"`
	LinksClicked       uint16     `json:"links_clicked" gorm:"column:links_clicked"`
	UnsubscribedAt     *time.Time `json:"unsubscribed_at" gorm:"column:unsubscribed_at"`
	HasAMP             bool       `json:"has_amp" gorm:"column:has_amp"`
	RepliedAt          *time.Time `json:"replied_at" gorm:"column:replied_at"`
	RepliedVia         *string    `json:"replied_via" gorm:"column:replied_via"`
	CreatedAt          time.Time  `json:"created_at" gorm:"column:created_at"`
	UpdatedAt          time.Time  `json:"updated_at" gorm:"column:updated_at"`
}

func (EmailTracking) TableName() string {
	return "email_tracking"
}

// EmailTrackingClick represents a click event (includes button actions like unsubscribe)
type EmailTrackingClick struct {
	ID              uint64    `json:"id" gorm:"primary_key"`
	EmailTrackingID uint64    `json:"email_tracking_id"`
	LinkURL         string    `json:"link_url"`
	LinkPosition    *string   `json:"link_position"`
	Action          *string   `json:"action"` // e.g., "unsubscribe", "cta", "view_item"
	IPAddress       *string   `json:"ip_address"`
	UserAgent       *string   `json:"user_agent"`
	ClickedAt       time.Time `json:"clicked_at"`
}

func (EmailTrackingClick) TableName() string {
	return "email_tracking_clicks"
}

// EmailTrackingImage represents an image load event
type EmailTrackingImage struct {
	ID                     uint64    `json:"id" gorm:"primary_key"`
	EmailTrackingID        uint64    `json:"email_tracking_id"`
	ImagePosition          string    `json:"image_position"`
	EstimatedScrollPercent *uint8    `json:"estimated_scroll_percent"`
	LoadedAt               time.Time `json:"loaded_at"`
}

func (EmailTrackingImage) TableName() string {
	return "email_tracking_images"
}

// EmailStats represents aggregate statistics
type EmailStats struct {
	TotalSent       int64   `json:"total_sent"`
	Opened          int64   `json:"opened"`
	Clicked         int64   `json:"clicked"`
	LinkedBounces   int64   `json:"linked_bounces"` // Bounces matched to specific tracked emails via bounced_at
	OpenRate        float64 `json:"open_rate"`
	ClickRate       float64 `json:"click_rate"`
	ClickToOpenRate float64 `json:"click_to_open_rate"`
	BounceRate      float64 `json:"bounce_rate"`
	// Actual bounces from bounces_emails table (includes all bounces, not just tracked ones)
	TotalBounces     int64 `json:"total_bounces"`
	PermanentBounces int64 `json:"permanent_bounces"`
	TemporaryBounces int64 `json:"temporary_bounces"`
}

// AMPStats represents AMP-specific statistics
type AMPStats struct {
	TotalWithAMP    int64   `json:"total_with_amp"`
	TotalWithoutAMP int64   `json:"total_without_amp"`
	AMPPercentage   float64 `json:"amp_percentage"`
	// AMP rendering metrics - how many were actually rendered with AMP
	AMPRendered   int64   `json:"amp_rendered"`
	AMPRenderRate float64 `json:"amp_render_rate"`
	// AMP engagement metrics
	AMPOpened        int64   `json:"amp_opened"`
	AMPClicked       int64   `json:"amp_clicked"`
	AMPLinkedBounces int64   `json:"amp_linked_bounces"` // AMP emails with bounces matched to tracked emails
	AMPReplied       int64   `json:"amp_replied"`
	AMPOpenRate      float64 `json:"amp_open_rate"`
	AMPClickRate     float64 `json:"amp_click_rate"`
	AMPBounceRate    float64 `json:"amp_bounce_rate"`
	AMPReplyRate     float64 `json:"amp_reply_rate"`
	// Reply breakdown by method for AMP-enabled emails
	AMPRepliedViaAMP     int64   `json:"amp_replied_via_amp"`   // Replies via AMP form
	AMPRepliedViaEmail   int64   `json:"amp_replied_via_email"` // Replies via email
	AMPReplyViaAMPRate   float64 `json:"amp_reply_via_amp_rate"`
	AMPReplyViaEmailRate float64 `json:"amp_reply_via_email_rate"`
	// Click breakdown: reply clicks (to message/chat pages) vs other clicks
	AMPReplyClicks    int64   `json:"amp_reply_clicks"`     // Clicks to reply on web
	AMPOtherClicks    int64   `json:"amp_other_clicks"`     // Other clicks (view item, etc.)
	AMPReplyClickRate float64 `json:"amp_reply_click_rate"` // Reply click rate
	AMPOtherClickRate float64 `json:"amp_other_click_rate"` // Other click rate
	// Response rate: all ways of responding (AMP reply + email reply + click to reply on web)
	AMPResponseRate float64 `json:"amp_response_rate"`
	// Legacy action rate (for backwards compatibility)
	AMPActionRate float64 `json:"amp_action_rate"`
	// Non-AMP engagement metrics (for comparison)
	NonAMPOpened        int64   `json:"non_amp_opened"`
	NonAMPClicked       int64   `json:"non_amp_clicked"`
	NonAMPLinkedBounces int64   `json:"non_amp_linked_bounces"` // Non-AMP emails with bounces matched to tracked emails
	NonAMPReplied       int64   `json:"non_amp_replied"`
	NonAMPOpenRate      float64 `json:"non_amp_open_rate"`
	NonAMPClickRate     float64 `json:"non_amp_click_rate"`
	NonAMPBounceRate    float64 `json:"non_amp_bounce_rate"`
	NonAMPReplyRate     float64 `json:"non_amp_reply_rate"`
	// Click breakdown for non-AMP
	NonAMPReplyClicks    int64   `json:"non_amp_reply_clicks"`
	NonAMPOtherClicks    int64   `json:"non_amp_other_clicks"`
	NonAMPReplyClickRate float64 `json:"non_amp_reply_click_rate"`
	NonAMPOtherClickRate float64 `json:"non_amp_other_click_rate"`
	// Response rate: email reply + click to reply on web
	NonAMPResponseRate float64 `json:"non_amp_response_rate"`
	// Legacy action rate (for backwards compatibility)
	NonAMPActionRate float64 `json:"non_amp_action_rate"`
}

// Transparent 1x1 GIF
var transparentGIF = []byte{
	0x47, 0x49, 0x46, 0x38, 0x39, 0x61, 0x01, 0x00, 0x01, 0x00,
	0x80, 0x00, 0x00, 0x00, 0x00, 0x00, 0xff, 0xff, 0xff, 0x21,
	0xf9, 0x04, 0x01, 0x00, 0x00, 0x00, 0x00, 0x2c, 0x00, 0x00,
	0x00, 0x00, 0x01, 0x00, 0x01, 0x00, 0x00, 0x02, 0x01, 0x44,
	0x00, 0x3b,
}

// generateTrackingID creates a random tracking ID
func generateTrackingID() string {
	b := make([]byte, 16)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// emailTrackingTNJoin is the LEFT JOIN fragment that brings in the users table
// for the Trash Nothing exclusion filter. Shared across all stats handlers.
const emailTrackingTNJoin = "LEFT JOIN users ON email_tracking.userid = users.id"

// emailTrackingTNWhere is the WHERE predicate that excludes Trash Nothing users.
// Always used alongside emailTrackingTNJoin.
const emailTrackingTNWhere = "users.tnuserid IS NULL"

// statsByTypeQuery returns the StatsByType FROM-table expression and WHERE
// clause/args. FORCE INDEX (sent_at) helps a date-range scan but misleads the
// optimizer on a full-table scan, so it's included only when both dates are
// supplied - the date-range clause is likewise only appended in that case, so
// this has exactly 2 possible rendered forms.
func statsByTypeQuery(startDate, endDate string) (table, whereSQL string, whereArgs []interface{}) {
	hasDateRange := startDate != "" && endDate != ""

	table = "email_tracking"
	whereSQL = emailTrackingTNWhere

	if hasDateRange {
		table = "email_tracking FORCE INDEX (sent_at)"

		// If endDate doesn't include time, add end of day
		endDateTime := endDate
		if !strings.Contains(endDate, " ") && !strings.Contains(endDate, "T") {
			endDateTime = endDate + " 23:59:59"
		}
		whereSQL += " AND sent_at BETWEEN ? AND ?"
		whereArgs = append(whereArgs, startDate, endDateTime)
	}

	return table, whereSQL, whereArgs
}

// calcEmailRates computes the four standard email engagement rates from raw counts.
// All rates are percentages (0-100); denominators of zero produce 0 to avoid
// division-by-zero. Shared by Stats, StatsByType, and any other handler that
// displays engagement rates so that a single fix propagates everywhere.
func calcEmailRates(totalSent, opened, clicked, linkedBounces int64) (openRate, clickRate, clickToOpenRate, bounceRate float64) {
	if totalSent > 0 {
		openRate = float64(opened) / float64(totalSent) * 100
		clickRate = float64(clicked) / float64(totalSent) * 100
		bounceRate = float64(linkedBounces) / float64(totalSent) * 100
	}
	if opened > 0 {
		clickToOpenRate = float64(clicked) / float64(opened) * 100
	}
	return
}

// Pixel serves a tracking pixel and records an email open
// @Router /e/d/p/{id} [get]
// @Summary Delivery pixel
// @Description Returns a 1x1 transparent GIF
// @Tags delivery
// @Produce image/gif
// @Param id path string true "ID"
// @Success 200 {file} file
func Pixel(c *fiber.Ctx) error {
	trackingID := c.Params("id")

	// A HEAD is a probe, not a person opening the email (see Click).
	if c.Method() != fiber.MethodHead {
		RecordPixelOpen(trackingID)
	}

	c.Set("Content-Type", "image/gif")
	c.Set("Cache-Control", "no-store, no-cache, must-revalidate, max-age=0")
	c.Set("Pragma", "no-cache")
	c.Set("Expires", "Thu, 01 Jan 1970 00:00:00 GMT")

	return c.Send(transparentGIF)
}

// Click tracks a link click and redirects to the original URL
// Also handles button actions like unsubscribe via the 'a' (action) parameter
// @Router /e/d/r/{id} [get]
// @Summary Delivery redirect
// @Description Redirects to the destination URL
// @Tags delivery
// @Param id path string true "ID"
// @Param url query string true "Base64 encoded destination URL"
// @Param p query string false "Position identifier"
// @Param a query string false "Action type (e.g., unsubscribe, cta)"
// @Success 302 {string} string "Redirect"
// sendDestination answers a tracked click: a 302 for a mail client or browser,
// or the destination as JSON when the caller asks with ?format=json.
//
// The app asks for JSON. On iOS the universal-link association hands EVERY
// site path to the app, so tapping a tracked link in an email opens the app
// with the tracker's own URL - /e/d/r/... - which is not a page the app has.
// It used to push that straight into its router, land on the error page, and
// leave the member on their home page; one member, sent there by a chat
// notification's Reply button, typed her reply to the poster into ChitChat
// (2026-08-17). The app cannot follow a cross-origin 302 to learn where the
// link went, so it resolves the link here instead: the click is recorded
// exactly as it is for a browser (it was silently lost before, because the
// tap never reached the server), and the app routes itself to the answer.
func sendDestination(c *fiber.Ctx, destination string) error {
	if c.Query("format") == "json" {
		return c.JSON(fiber.Map{"url": destination})
	}
	return c.Redirect(destination)
}

func Click(c *fiber.Ctx) error {
	db := database.DBConn
	trackingID := c.Params("id")

	// Decode the URL
	urlEncoded := c.Query("url", "")
	urlBytes, err := base64.StdEncoding.DecodeString(urlEncoded)
	if err != nil {
		return sendDestination(c, "/")
	}
	rawURL := string(urlBytes)
	destinationURL := RepairDoubledSiteURL(rawURL)

	// Validate URL: either one of our own domains, or carrying a signature the
	// mailer minted at send time. Community News items link to arbitrary
	// external sites (parkrun, council pages...), which the allowlist would
	// bounce to "/" - the signature proves we generated the link, so honouring
	// it doesn't open the endpoint to open-redirect abuse. The signature is
	// over the raw destination as the mailer signed it, pre-repair.
	//
	// Third chance: an exact match against the curated Community News items.
	// Emails sent before link signing existed carry no signature, but their
	// destinations are all URLs we curated into community_news_items, so a
	// lookup there retro-fixes those links without opening the endpoint up.
	if destinationURL == "" ||
		(!isValidRedirectURL(destinationURL) &&
			!hasValidLinkSignature(rawURL, c.Query("sig")) &&
			!isCommunityNewsItemURL(db, destinationURL)) {
		return sendDestination(c, "/")
	}

	// A HEAD is a link checker or a mail scanner probing the link, never a person: answer with
	// the redirect and record nothing. Fiber answers HEAD on every GET route, and 12% of tracker
	// hits in a six hour sample on 16 Oct 2026 were HEADs (python aiohttp, empty user agents, AWS),
	// each counted as an open and a click.
	if c.Method() == fiber.MethodHead {
		return sendDestination(c, destinationURL)
	}

	// Get tracking record
	var tracking EmailTracking
	result := db.Where("tracking_id = ?", trackingID).First(&tracking)
	if result.Error != nil {
		return sendDestination(c, destinationURL)
	}

	position := c.Query("p", "")
	action := c.Query("a", "")
	ipAddress := c.IP()
	userAgent := c.Get("User-Agent")

	// Record the click
	now := time.Now()

	// If not opened yet, mark as opened via click
	if tracking.OpenedAt == nil {
		openedVia := "click"
		db.Model(&tracking).Updates(map[string]interface{}{
			"opened_at":  now,
			"opened_via": openedVia,
		})
	}

	// Handle special actions
	if action == "unsubscribe" {
		db.Model(&tracking).Update("unsubscribed_at", now)
	}

	// The statistics keep the address without its login key or other secrets; the member is
	// still sent to the address exactly as it came.
	storedURL := misc.RedactSecrets(destinationURL)

	// Update first click info
	if tracking.ClickedAt == nil {
		db.Model(&tracking).Updates(map[string]interface{}{
			"clicked_at":   now,
			"clicked_link": storedURL,
		})
	}

	// Increment click count
	db.Model(&tracking).UpdateColumn("links_clicked", tracking.LinksClicked+1)

	// Create click record
	click := EmailTrackingClick{
		EmailTrackingID: tracking.ID,
		LinkURL:         storedURL,
		LinkPosition:    &position,
		Action:          &action,
		IPAddress:       &ipAddress,
		UserAgent:       &userAgent,
		ClickedAt:       now,
	}
	db.Create(&click)

	return sendDestination(c, destinationURL)
}

// Image tracks an image load for scroll depth estimation
// @Router /e/d/i/{id} [get]
// @Summary Delivery image
// @Description Redirects to the original image
// @Tags delivery
// @Param id path string true "ID"
// @Param url query string true "Base64 encoded original image URL"
// @Param p query string true "Position identifier"
// @Param s query integer false "Scroll percentage"
// @Param sig query string false "Signature over the image URL, for one outside our own hosts"
// @Success 302 {string} string "Redirect to original image"
func Image(c *fiber.Ctx) error {
	// Journalled, not written: see journal.go. The request does no database work at all, so the
	// images of one email no longer queue on its parent row. The first-open stamp, the deepest
	// scroll estimate and the per-load row are applied by the nightly mail:tracking:fold.
	// A HEAD is a probe, not a person loading the image (see Click).
	if c.Method() != fiber.MethodHead {
		RecordImageLoad(c.Params("id"), c.Query("p", "unknown"), c.QueryInt("s", -1))
	}

	// Redirect to original image
	urlEncoded := c.Query("url", "")
	urlBytes, err := base64.StdEncoding.DecodeString(urlEncoded)
	if err != nil || len(urlBytes) == 0 {
		// Return transparent GIF as fallback
		c.Set("Content-Type", "image/gif")
		return c.Send(transparentGIF)
	}

	// Follow only an address on our own hosts or one the mailer signed, as Click does. Mail sent
	// before images were signed points at our own hosts, so it keeps its pictures.
	imageURL := string(urlBytes)
	if !isValidRedirectURL(imageURL) && !hasValidLinkSignature(imageURL, c.Query("sig")) {
		c.Set("Content-Type", "image/gif")
		return c.Send(transparentGIF)
	}

	return c.Redirect(imageURL)
}

// Note: MDN read receipts are processed by the incoming mail handler
// which updates the database directly. No HTTP endpoint needed here.

// Future enhancement: scroll depth analytics endpoints.
// Data is collected via email_tracking.scroll_depth_percent and
// email_tracking_images table but not yet exposed in the stats API.

// Stats returns email statistics (requires authentication)
// @Router /email/stats [get]
// @Summary Get email statistics
// @Description Returns aggregate email statistics for authorized users
// @Tags emailtracking
// @Produce json
// @Security BearerAuth
// @Param type query string false "Email type filter"
// @Param start query string false "Start date (YYYY-MM-DD)"
// @Param end query string false "End date (YYYY-MM-DD)"
// @Success 200 {object} map[string]interface{}
// @Failure 401 {object} fiber.Error "Unauthorized"
func Stats(c *fiber.Ctx) error {
	db := database.DBConn

	myid := user.WhoAmI(c)
	if myid == 0 {
		return fiber.NewError(fiber.StatusUnauthorized, "Not logged in")
	}

	// Check if user has support/admin role
	if !auth.IsAdminOrSupport(myid) {
		return fiber.NewError(fiber.StatusForbidden, "Support or Admin role required")
	}

	emailType := c.Query("type", "")
	startDate := c.Query("start", "")
	endDate := c.Query("end", "")

	// Build query - exclude Trash Nothing users from stats
	query := db.Model(&EmailTracking{}).
		Joins(emailTrackingTNJoin).
		Where(emailTrackingTNWhere)
	if emailType != "" {
		query = query.Where("email_type = ?", emailType)
	}
	if startDate != "" && endDate != "" {
		// If endDate doesn't include time, add end of day
		endDateTime := endDate
		if !strings.Contains(endDate, " ") && !strings.Contains(endDate, "T") {
			endDateTime = endDate + " 23:59:59"
		}
		query = query.Where("sent_at BETWEEN ? AND ?", startDate, endDateTime)
	}

	// Get counts. Clone the base query before each .Where() to avoid accumulating conditions.
	var totalSent, opened, clicked, linkedBounces int64
	query.Session(&gorm.Session{}).Count(&totalSent)
	query.Session(&gorm.Session{}).Where("opened_at IS NOT NULL").Count(&opened)
	query.Session(&gorm.Session{}).Where("clicked_at IS NOT NULL").Count(&clicked)
	query.Session(&gorm.Session{}).Where("bounced_at IS NOT NULL").Count(&linkedBounces)

	// Calculate rates (bounce rate uses linked bounces for backwards compatibility)
	openRate, clickRate, clickToOpenRate, bounceRate := calcEmailRates(totalSent, opened, clicked, linkedBounces)

	stats := EmailStats{
		TotalSent:       totalSent,
		Opened:          opened,
		Clicked:         clicked,
		LinkedBounces:   linkedBounces,
		OpenRate:        openRate,
		ClickRate:       clickRate,
		ClickToOpenRate: clickToOpenRate,
		BounceRate:      bounceRate,
	}

	// Get actual bounce counts from bounces_emails table
	bounceStats := getBouncesEmailsStats(db, startDate, endDate)
	stats.TotalBounces = bounceStats.Total
	stats.PermanentBounces = bounceStats.Permanent
	stats.TemporaryBounces = bounceStats.Temporary

	// Get AMP statistics
	ampStats := getAMPStats(db, emailType, startDate, endDate)

	return c.JSON(fiber.Map{
		"stats":     stats,
		"amp_stats": ampStats,
		"period": fiber.Map{
			"start": startDate,
			"end":   endDate,
			"type":  emailType,
		},
	})
}

// BouncesEmailsStats represents bounce statistics from the bounces_emails table
type BouncesEmailsStats struct {
	Total     int64
	Permanent int64
	Temporary int64
}

// getBouncesEmailsStats queries the bounces_emails table for actual bounce counts
// The date-range
// clause is only appended when both startDate and endDate are supplied, so
// this statement has exactly 2 possible rendered forms, both proven by the
// retired ormharness (shapes.json / TestTier3Shapes_e1daa6fea45a, removed in
// d22ba1d6c).
func getBouncesEmailsStats(db *gorm.DB, startDate, endDate string) BouncesEmailsStats {
	var stats BouncesEmailsStats

	// The WHERE is built as a single string and passed to ONE Where() call:
	// GORM's clause.Where wraps any fragment containing "AND"/"OR" in an
	// extra paren pair once there is more than one Where expression to
	// combine (clause/where.go buildExprs) - and BETWEEN ... AND ... counts,
	// so this would diverge from the golden if split into two Where() calls.
	whereSQL := "reset = 0"
	var whereArgs []interface{}

	if startDate != "" && endDate != "" {
		// If endDate doesn't include time, add end of day
		endDateTime := endDate
		if !strings.Contains(endDate, " ") && !strings.Contains(endDate, "T") {
			endDateTime = endDate + " 23:59:59"
		}
		whereSQL += " AND date BETWEEN ? AND ?"
		whereArgs = append(whereArgs, startDate, endDateTime)
	}

	db.Table("bounces_emails").
		Select("COUNT(*) as total, "+
			"SUM(CASE WHEN permanent = 1 THEN 1 ELSE 0 END) as permanent, "+
			"SUM(CASE WHEN permanent = 0 THEN 1 ELSE 0 END) as temporary").
		Where(whereSQL, whereArgs...).
		Scan(&stats)

	return stats
}

// getAMPStats calculates AMP-specific statistics for the given filters
func getAMPStats(db *gorm.DB, emailType, startDate, endDate string) AMPStats {
	var stats AMPStats

	// Build the shared date-range window (used by all four queries below).
	var endDateTime string
	hasDateRange := startDate != "" && endDate != ""
	if hasDateRange {
		// If endDate doesn't include time, add end of day
		endDateTime = endDate
		if !strings.Contains(endDate, " ") && !strings.Contains(endDate, "T") {
			endDateTime = endDate + " 23:59:59"
		}
	}

	// conditions builds the shared emailType/date-range toggles - up to four
	// possible shapes - and their flat arg list, for one of the four queries
	// below, using that query's own alias for the users join and the
	// sent_at column.
	conditions := func(userCol, dateCol string) (string, []interface{}) {
		sql := "1=1 AND " + userCol + " IS NULL"
		var args []interface{}
		if emailType != "" {
			sql += " AND email_type = ?"
			args = append(args, emailType)
		}
		if hasDateRange {
			sql += " AND " + dateCol + " BETWEEN ? AND ?"
			args = append(args, startDate, endDateTime)
		}
		return sql, args
	}

	// countsWhere/clickWhere assemble the final WHERE - has_amp sits AFTER
	// conditions for the counts queries but BEFORE it for the click-breakdown
	// queries, mirroring the original ampConditions/nonAMPConditions vs
	// "e.has_amp = 1 AND "+clickConditions string-building. Each returns ONE
	// combined string for ONE Where() call: GORM's clause.Where wraps any
	// fragment containing "AND"/"OR" in an extra paren pair once there is
	// more than one Where expression to combine (clause/where.go
	// buildExprs), which would diverge from the golden.
	countsWhere := func(userCol, dateCol, hasAmp string) (string, []interface{}) {
		cond, args := conditions(userCol, dateCol)
		return cond + " AND has_amp = " + hasAmp, args
	}
	clickWhere := func(userCol, dateCol, hasAmp string) (string, []interface{}) {
		cond, args := conditions(userCol, dateCol)
		return hasAmp + " AND " + cond, args
	}

	// Query for AMP emails.
	//
	// The
	// emailType/date-range toggles give 4 possible rendered forms, all
	// proven by the retired ormharness (shapes.json /
	// TestTier3Shapes_52ecf7eb71ac, removed in d22ba1d6c).
	var ampCounts struct {
		Total           int64
		Opened          int64
		Clicked         int64
		LinkedBounces   int64
		Replied         int64
		RepliedViaAMP   int64
		RepliedViaEmail int64
		Rendered        int64
	}
	ampWhereSQL, ampWhereArgs := countsWhere("users.tnuserid", "sent_at", "1")
	db.Table("email_tracking").
		Select("COUNT(*) as total, "+
			"SUM(CASE WHEN opened_at IS NOT NULL THEN 1 ELSE 0 END) as opened, "+
			"SUM(CASE WHEN clicked_at IS NOT NULL THEN 1 ELSE 0 END) as clicked, "+
			"SUM(CASE WHEN bounced_at IS NOT NULL THEN 1 ELSE 0 END) as linked_bounces, "+
			"SUM(CASE WHEN replied_at IS NOT NULL THEN 1 ELSE 0 END) as replied, "+
			"SUM(CASE WHEN replied_via = 'amp' THEN 1 ELSE 0 END) as replied_via_amp, "+
			"SUM(CASE WHEN replied_via = 'email' THEN 1 ELSE 0 END) as replied_via_email, "+
			"SUM(CASE WHEN opened_via = 'amp' THEN 1 ELSE 0 END) as rendered").
		Joins(emailTrackingTNJoin).
		Where(ampWhereSQL, ampWhereArgs...).Scan(&ampCounts)

	// Query for non-AMP emails.
	//
	// Same toggles
	// as the AMP query above - 4 possible rendered forms, all proven by the
	// retired ormharness (shapes.json / TestTier3Shapes_c8a4c6cbcae8, removed
	// in d22ba1d6c).
	var nonAMPCounts struct {
		Total         int64
		Opened        int64
		Clicked       int64
		LinkedBounces int64
		Replied       int64
	}
	nonAMPWhereSQL, nonAMPWhereArgs := countsWhere("users.tnuserid", "sent_at", "0")
	db.Table("email_tracking").
		Select("COUNT(*) as total, "+
			"SUM(CASE WHEN opened_at IS NOT NULL THEN 1 ELSE 0 END) as opened, "+
			"SUM(CASE WHEN clicked_at IS NOT NULL THEN 1 ELSE 0 END) as clicked, "+
			"SUM(CASE WHEN bounced_at IS NOT NULL THEN 1 ELSE 0 END) as linked_bounces, "+
			"SUM(CASE WHEN replied_at IS NOT NULL THEN 1 ELSE 0 END) as replied").
		Joins(emailTrackingTNJoin).
		Where(nonAMPWhereSQL, nonAMPWhereArgs...).Scan(&nonAMPCounts)

	// Populate stats
	stats.TotalWithAMP = ampCounts.Total
	stats.TotalWithoutAMP = nonAMPCounts.Total
	stats.AMPRendered = ampCounts.Rendered
	stats.AMPOpened = ampCounts.Opened
	stats.AMPClicked = ampCounts.Clicked
	stats.AMPLinkedBounces = ampCounts.LinkedBounces
	stats.AMPReplied = ampCounts.Replied
	stats.AMPRepliedViaAMP = ampCounts.RepliedViaAMP
	stats.AMPRepliedViaEmail = ampCounts.RepliedViaEmail
	stats.NonAMPOpened = nonAMPCounts.Opened
	stats.NonAMPClicked = nonAMPCounts.Clicked
	stats.NonAMPLinkedBounces = nonAMPCounts.LinkedBounces
	stats.NonAMPReplied = nonAMPCounts.Replied

	// Query for click breakdown (reply clicks vs other clicks)
	// Reply clicks are clicks to message/chat pages where users can reply
	// Exclude Trash Nothing users via JOIN on users table
	//
	// Same toggles,
	// applied via the e./u. aliases this query uses - 4 possible rendered
	// forms, all proven by the retired ormharness (shapes.json /
	// TestTier3Shapes_ef321afa5b7a, removed in d22ba1d6c).
	var ampClickBreakdown struct {
		ReplyClicks int64
		OtherClicks int64
	}
	ampClickWhereSQL, ampClickWhereArgs := clickWhere("u.tnuserid", "e.sent_at", "e.has_amp = 1")
	db.Table("email_tracking_clicks c").
		Select("COUNT(DISTINCT CASE WHEN c.link_url LIKE '%/message/%' OR c.link_url LIKE '%/chat/%' OR c.link_url LIKE '%/chats/%' THEN c.email_tracking_id END) as reply_clicks, "+
			"COUNT(DISTINCT CASE WHEN c.link_url NOT LIKE '%/message/%' AND c.link_url NOT LIKE '%/chat/%' AND c.link_url NOT LIKE '%/chats/%' AND c.link_url NOT LIKE 'amp://%' THEN c.email_tracking_id END) as other_clicks").
		Joins("JOIN email_tracking e ON c.email_tracking_id = e.id").
		Joins("LEFT JOIN users u ON e.userid = u.id").
		Where(ampClickWhereSQL, ampClickWhereArgs...).Scan(&ampClickBreakdown)

	// Non-AMP twin
	// of ef321afa5b7a above - 4 possible rendered forms, all proven by the
	// retired ormharness (shapes.json / TestTier3Shapes_b37a229bfb0b, removed
	// in d22ba1d6c).
	var nonAMPClickBreakdown struct {
		ReplyClicks int64
		OtherClicks int64
	}
	nonAMPClickWhereSQL, nonAMPClickWhereArgs := clickWhere("u.tnuserid", "e.sent_at", "e.has_amp = 0")
	db.Table("email_tracking_clicks c").
		Select("COUNT(DISTINCT CASE WHEN c.link_url LIKE '%/message/%' OR c.link_url LIKE '%/chat/%' OR c.link_url LIKE '%/chats/%' THEN c.email_tracking_id END) as reply_clicks, "+
			"COUNT(DISTINCT CASE WHEN c.link_url NOT LIKE '%/message/%' AND c.link_url NOT LIKE '%/chat/%' AND c.link_url NOT LIKE '%/chats/%' THEN c.email_tracking_id END) as other_clicks").
		Joins("JOIN email_tracking e ON c.email_tracking_id = e.id").
		Joins("LEFT JOIN users u ON e.userid = u.id").
		Where(nonAMPClickWhereSQL, nonAMPClickWhereArgs...).Scan(&nonAMPClickBreakdown)

	stats.AMPReplyClicks = ampClickBreakdown.ReplyClicks
	stats.AMPOtherClicks = ampClickBreakdown.OtherClicks
	stats.NonAMPReplyClicks = nonAMPClickBreakdown.ReplyClicks
	stats.NonAMPOtherClicks = nonAMPClickBreakdown.OtherClicks

	// Calculate percentages
	totalEmails := stats.TotalWithAMP + stats.TotalWithoutAMP
	if totalEmails > 0 {
		stats.AMPPercentage = float64(stats.TotalWithAMP) / float64(totalEmails) * 100
	}

	// AMP render rate: of AMP emails sent, how many were actually rendered with AMP
	if stats.TotalWithAMP > 0 {
		stats.AMPRenderRate = float64(stats.AMPRendered) / float64(stats.TotalWithAMP) * 100
	}

	// AMP rates
	if stats.TotalWithAMP > 0 {
		stats.AMPOpenRate = float64(stats.AMPOpened) / float64(stats.TotalWithAMP) * 100
		stats.AMPClickRate = float64(stats.AMPClicked) / float64(stats.TotalWithAMP) * 100
		stats.AMPBounceRate = float64(stats.AMPLinkedBounces) / float64(stats.TotalWithAMP) * 100
		stats.AMPReplyRate = float64(stats.AMPReplied) / float64(stats.TotalWithAMP) * 100
		// Reply breakdown by method
		stats.AMPReplyViaAMPRate = float64(stats.AMPRepliedViaAMP) / float64(stats.TotalWithAMP) * 100
		stats.AMPReplyViaEmailRate = float64(stats.AMPRepliedViaEmail) / float64(stats.TotalWithAMP) * 100
		// Click breakdown
		stats.AMPReplyClickRate = float64(stats.AMPReplyClicks) / float64(stats.TotalWithAMP) * 100
		stats.AMPOtherClickRate = float64(stats.AMPOtherClicks) / float64(stats.TotalWithAMP) * 100
		// Response rate: all ways of responding (AMP replies + email replies + clicks to reply on web)
		stats.AMPResponseRate = float64(stats.AMPReplied+stats.AMPReplyClicks) / float64(stats.TotalWithAMP) * 100
		// Legacy action rate (for backwards compatibility)
		stats.AMPActionRate = float64(stats.AMPClicked+stats.AMPReplied) / float64(stats.TotalWithAMP) * 100
	}

	// Non-AMP rates
	if stats.TotalWithoutAMP > 0 {
		stats.NonAMPOpenRate = float64(stats.NonAMPOpened) / float64(stats.TotalWithoutAMP) * 100
		stats.NonAMPClickRate = float64(stats.NonAMPClicked) / float64(stats.TotalWithoutAMP) * 100
		stats.NonAMPBounceRate = float64(stats.NonAMPLinkedBounces) / float64(stats.TotalWithoutAMP) * 100
		stats.NonAMPReplyRate = float64(stats.NonAMPReplied) / float64(stats.TotalWithoutAMP) * 100
		// Click breakdown
		stats.NonAMPReplyClickRate = float64(stats.NonAMPReplyClicks) / float64(stats.TotalWithoutAMP) * 100
		stats.NonAMPOtherClickRate = float64(stats.NonAMPOtherClicks) / float64(stats.TotalWithoutAMP) * 100
		// Response rate: email replies + clicks to reply on web
		stats.NonAMPResponseRate = float64(stats.NonAMPReplied+stats.NonAMPReplyClicks) / float64(stats.TotalWithoutAMP) * 100
		// Legacy action rate (for backwards compatibility)
		stats.NonAMPActionRate = float64(stats.NonAMPClicked+stats.NonAMPReplied) / float64(stats.TotalWithoutAMP) * 100
	}

	return stats
}

// UserEmailTrackingResponse represents email tracking data for a user
type UserEmailTrackingResponse struct {
	ID             uint64     `json:"id"`
	EmailType      string     `json:"email_type"`
	Subject        *string    `json:"subject"`
	SentAt         *time.Time `json:"sent_at"`
	OpenedAt       *time.Time `json:"opened_at"`
	OpenedVia      *string    `json:"opened_via"`
	ClickedAt      *time.Time `json:"clicked_at"`
	ClickedLink    *string    `json:"clicked_link"`
	LinksClicked   uint16     `json:"links_clicked"`
	BouncedAt      *time.Time `json:"bounced_at"`
	UnsubscribedAt *time.Time `json:"unsubscribed_at"`
	CreatedAt      time.Time  `json:"created_at"`
}

// UserEmails returns email tracking for a specific user (requires authentication)
// @Router /email/user/{id} [get]
// @Summary Get email tracking for a user
// @Description Returns email tracking records for a specific user (Support/Admin only). Can specify user by ID in path or email in query. When searching by email, also searches recipient_email in tracking records.
// @Tags emailtracking
// @Produce json
// @Security BearerAuth
// @Param id path int true "User ID (use 0 if searching by email)"
// @Param email query string false "User email address (alternative to ID)"
// @Param limit query int false "Number of records (default 50)"
// @Param offset query int false "Offset for pagination"
// @Success 200 {object} map[string]interface{}
// @Failure 401 {object} fiber.Error "Unauthorized"
// @Failure 403 {object} fiber.Error "Forbidden"
func UserEmails(c *fiber.Ctx) error {
	db := database.DBConn

	myid := user.WhoAmI(c)
	if myid == 0 {
		return fiber.NewError(fiber.StatusUnauthorized, "Not logged in")
	}

	// Check if user has support/admin role
	if !auth.IsAdminOrSupport(myid) {
		return fiber.NewError(fiber.StatusForbidden, "Support or Admin role required")
	}

	// Get target user ID from path or resolve from email
	targetUserID, _ := c.ParamsInt("id")
	email := c.Query("email", "")
	searchByRecipientEmail := false

	// If no valid ID but email provided, look up user by email
	if targetUserID <= 0 && email != "" {
		var userLookup struct {
			UserID uint64 `gorm:"column:userid"`
		}
		// Look the address up in users_emails.
		//
		// This used to carry "AND backwards IS NULL", which made it miss almost every
		// real address: only 140,057 of 4,476,456 rows have a null there, and 136,047 of
		// those are Freegle's own @users.ilovefreegle.org proxy addresses. A member
		// looked up by their own address was not found. V1 has no such condition anywhere.
		//
		// users_emails is the only place an address lives; users has no email column.
		// An address that matches no member is searched for in email_tracking itself.
		result := db.Table("users_emails").Select("userid").Where("email = ?", email).Limit(1).Scan(&userLookup)
		if result.Error != nil || userLookup.UserID == 0 {
			searchByRecipientEmail = true
		} else {
			targetUserID = int(userLookup.UserID)
		}
	}

	if targetUserID <= 0 && !searchByRecipientEmail {
		return fiber.NewError(fiber.StatusBadRequest, "Invalid user ID or email")
	}

	limit := c.QueryInt("limit", 50)
	offset := c.QueryInt("offset", 0)

	// Cap limit at 100
	if limit > 100 {
		limit = 100
	}

	var emails []EmailTracking
	var total int64

	if searchByRecipientEmail {
		// Search by recipient_email directly in email_tracking table
		result := db.Where("recipient_email = ?", email).
			Order("created_at DESC").
			Limit(limit).
			Offset(offset).
			Find(&emails)

		if result.Error != nil {
			return fiber.NewError(fiber.StatusInternalServerError, "Database error")
		}

		// Get total count
		db.Model(&EmailTracking{}).Where("recipient_email = ?", email).Count(&total)
	} else {
		// Search by user ID
		result := db.Where("userid = ?", targetUserID).
			Order("created_at DESC").
			Limit(limit).
			Offset(offset).
			Find(&emails)

		if result.Error != nil {
			return fiber.NewError(fiber.StatusInternalServerError, "Database error")
		}

		// Get total count
		db.Model(&EmailTracking{}).Where("userid = ?", targetUserID).Count(&total)
	}

	// Convert to response format
	response := make([]UserEmailTrackingResponse, len(emails))
	for i, e := range emails {
		response[i] = UserEmailTrackingResponse{
			ID:             e.ID,
			EmailType:      e.EmailType,
			Subject:        e.Subject,
			SentAt:         e.SentAt,
			OpenedAt:       e.OpenedAt,
			OpenedVia:      e.OpenedVia,
			ClickedAt:      e.ClickedAt,
			ClickedLink:    redactedLink(e.ClickedLink),
			LinksClicked:   e.LinksClicked,
			BouncedAt:      e.BouncedAt,
			UnsubscribedAt: e.UnsubscribedAt,
			CreatedAt:      e.CreatedAt,
		}
	}

	// Build response - include email when searching by recipient_email
	responseMap := fiber.Map{
		"emails": response,
		"total":  total,
		"limit":  limit,
		"offset": offset,
	}

	if searchByRecipientEmail {
		responseMap["email"] = email
	} else {
		responseMap["userid"] = targetUserID
	}

	return c.JSON(responseMap)
}

// DailyStats represents statistics for a single day
type DailyStats struct {
	Date          string `json:"date"`
	Sent          int64  `json:"sent"`
	Opened        int64  `json:"opened"`
	Clicked       int64  `json:"clicked"`
	LinkedBounces int64  `json:"linked_bounces"` // Bounces matched to specific tracked emails via bounced_at
	// Actual bounces from bounces_emails table (all incoming bounce notifications)
	TotalBounces     int64 `json:"total_bounces"`
	PermanentBounces int64 `json:"permanent_bounces"`
	TemporaryBounces int64 `json:"temporary_bounces"`
	// AMP-specific metrics
	AMPSent             int64 `json:"amp_sent"`
	AMPOpened           int64 `json:"amp_opened"`
	AMPClicked          int64 `json:"amp_clicked"`
	AMPLinkedBounces    int64 `json:"amp_linked_bounces"`
	AMPReplied          int64 `json:"amp_replied"`
	NonAMPSent          int64 `json:"non_amp_sent"`
	NonAMPOpened        int64 `json:"non_amp_opened"`
	NonAMPClicked       int64 `json:"non_amp_clicked"`
	NonAMPLinkedBounces int64 `json:"non_amp_linked_bounces"`
}

// EmailTypeStats represents statistics for a specific email type
type EmailTypeStats struct {
	EmailType       string  `json:"email_type"`
	TotalSent       int64   `json:"total_sent"`
	Opened          int64   `json:"opened"`
	Clicked         int64   `json:"clicked"`
	LinkedBounces   int64   `json:"linked_bounces"` // Bounces matched to specific tracked emails
	OpenRate        float64 `json:"open_rate"`
	ClickRate       float64 `json:"click_rate"`
	ClickToOpenRate float64 `json:"click_to_open_rate"`
	BounceRate      float64 `json:"bounce_rate"`
}

// TimeSeries returns daily email statistics for charting (requires authentication)
// @Router /email/stats/timeseries [get]
// @Summary Get daily email statistics for charting
// @Description Returns daily email statistics including sent/opened/clicked counts, linked_bounces (matched to tracked emails), and total_bounces/permanent_bounces/temporary_bounces (all incoming bounce notifications)
// @Tags emailtracking
// @Produce json
// @Security BearerAuth
// @Param type query string false "Email type filter"
// @Param start query string false "Start date (YYYY-MM-DD)"
// @Param end query string false "End date (YYYY-MM-DD)"
// @Success 200 {object} map[string]interface{}
// @Failure 401 {object} fiber.Error "Unauthorized"
func TimeSeries(c *fiber.Ctx) error {
	db := database.DBConn

	myid := user.WhoAmI(c)
	if myid == 0 {
		return fiber.NewError(fiber.StatusUnauthorized, "Not logged in")
	}

	// Check if user has support/admin role
	if !auth.IsAdminOrSupport(myid) {
		return fiber.NewError(fiber.StatusForbidden, "Support or Admin role required")
	}

	emailType := c.Query("type", "")
	startDate := c.Query("start", "")
	endDate := c.Query("end", "")

	// Default to last 30 days if no dates provided
	if startDate == "" || endDate == "" {
		now := time.Now()
		endDate = now.Format("2006-01-02")
		startDate = now.AddDate(0, 0, -30).Format("2006-01-02")
	}

	// Build query for daily stats including AMP breakdown
	// Exclude Trash Nothing users from stats
	//
	// The email_type
	// filter is only appended when one was supplied, so this statement has
	// exactly 2 possible rendered forms, both proven by the retired
	// ormharness (shapes.json / TestTier3Shapes_69f6acdc5a6b, removed in
	// d22ba1d6c).
	//
	// If endDate doesn't include time, add end of day
	endDateTime := endDate
	if !strings.Contains(endDate, " ") && !strings.Contains(endDate, "T") {
		endDateTime = endDate + " 23:59:59"
	}

	// WHERE built as a single string for ONE Where() call: GORM's
	// clause.Where wraps any fragment containing "AND"/"OR" in an extra
	// paren pair once there is more than one Where expression to combine
	// (clause/where.go buildExprs), which would diverge from the golden.
	tsWhereSQL := emailTrackingTNWhere + " AND sent_at BETWEEN ? AND ?"
	tsWhereArgs := []interface{}{startDate, endDateTime}
	if emailType != "" {
		tsWhereSQL += " AND email_type = ?"
		tsWhereArgs = append(tsWhereArgs, emailType)
	}

	var dailyStats []DailyStats
	db.Table("email_tracking FORCE INDEX (sent_at)").
		Select("DATE(sent_at) as date, COUNT(*) as sent, "+
			"SUM(CASE WHEN opened_at IS NOT NULL THEN 1 ELSE 0 END) as opened, "+
			"SUM(CASE WHEN clicked_at IS NOT NULL THEN 1 ELSE 0 END) as clicked, "+
			"SUM(CASE WHEN bounced_at IS NOT NULL THEN 1 ELSE 0 END) as linked_bounces, "+
			"SUM(CASE WHEN has_amp = 1 THEN 1 ELSE 0 END) as amp_sent, "+
			"SUM(CASE WHEN has_amp = 1 AND opened_at IS NOT NULL THEN 1 ELSE 0 END) as amp_opened, "+
			"SUM(CASE WHEN has_amp = 1 AND clicked_at IS NOT NULL THEN 1 ELSE 0 END) as amp_clicked, "+
			"SUM(CASE WHEN has_amp = 1 AND bounced_at IS NOT NULL THEN 1 ELSE 0 END) as amp_linked_bounces, "+
			"SUM(CASE WHEN has_amp = 1 AND replied_at IS NOT NULL THEN 1 ELSE 0 END) as amp_replied, "+
			"SUM(CASE WHEN has_amp = 0 THEN 1 ELSE 0 END) as non_amp_sent, "+
			"SUM(CASE WHEN has_amp = 0 AND opened_at IS NOT NULL THEN 1 ELSE 0 END) as non_amp_opened, "+
			"SUM(CASE WHEN has_amp = 0 AND clicked_at IS NOT NULL THEN 1 ELSE 0 END) as non_amp_clicked, "+
			"SUM(CASE WHEN has_amp = 0 AND bounced_at IS NOT NULL THEN 1 ELSE 0 END) as non_amp_linked_bounces").
		Joins(emailTrackingTNJoin).
		Where(tsWhereSQL, tsWhereArgs...).
		Group("DATE(sent_at)").Order("date ASC").Scan(&dailyStats)

	// Get daily bounce counts from bounces_emails table.
	//
	// This text is
	// entirely fixed - the extractor just could not fold the local
	// `bounceQuery` variable to a static golden. Proven (as a single shape)
	// by the retired ormharness (shapes.json / TestTier3Shapes_9d115fb3ebcd,
	// removed in d22ba1d6c).
	var dailyBounces []struct {
		Date             string `gorm:"column:date"`
		TotalBounces     int64  `gorm:"column:total_bounces"`
		PermanentBounces int64  `gorm:"column:permanent_bounces"`
		TemporaryBounces int64  `gorm:"column:temporary_bounces"`
	}
	db.Table("bounces_emails").
		Select("DATE(date) as date, COUNT(*) as total_bounces, "+
			"SUM(CASE WHEN permanent = 1 THEN 1 ELSE 0 END) as permanent_bounces, "+
			"SUM(CASE WHEN permanent = 0 THEN 1 ELSE 0 END) as temporary_bounces").
		Where("reset = 0 AND date BETWEEN ? AND ?", startDate, endDateTime).
		Group("DATE(date)").
		Scan(&dailyBounces)

	// Create a map for quick lookup
	bounceMap := make(map[string]struct {
		Total     int64
		Permanent int64
		Temporary int64
	})
	for _, b := range dailyBounces {
		bounceMap[b.Date] = struct {
			Total     int64
			Permanent int64
			Temporary int64
		}{b.TotalBounces, b.PermanentBounces, b.TemporaryBounces}
	}

	// Merge bounce data into daily stats
	existingDates := make(map[string]bool)
	for i := range dailyStats {
		existingDates[dailyStats[i].Date] = true
		if bounces, ok := bounceMap[dailyStats[i].Date]; ok {
			dailyStats[i].TotalBounces = bounces.Total
			dailyStats[i].PermanentBounces = bounces.Permanent
			dailyStats[i].TemporaryBounces = bounces.Temporary
		}
	}

	// Add entries for dates that have bounces but no email_tracking entries
	for _, b := range dailyBounces {
		if !existingDates[b.Date] {
			dailyStats = append(dailyStats, DailyStats{
				Date:             b.Date,
				TotalBounces:     b.TotalBounces,
				PermanentBounces: b.PermanentBounces,
				TemporaryBounces: b.TemporaryBounces,
			})
		}
	}

	// Sort by date to ensure chronological order
	sort.Slice(dailyStats, func(i, j int) bool {
		return dailyStats[i].Date < dailyStats[j].Date
	})

	return c.JSON(fiber.Map{
		"data": dailyStats,
		"period": fiber.Map{
			"start": startDate,
			"end":   endDate,
			"type":  emailType,
		},
	})
}

// StatsByType returns email statistics broken down by email type (requires authentication)
// @Router /email/stats/bytype [get]
// @Summary Get email statistics by email type
// @Description Returns statistics for each email type for comparison charts
// @Tags emailtracking
// @Produce json
// @Security BearerAuth
// @Param start query string false "Start date (YYYY-MM-DD)"
// @Param end query string false "End date (YYYY-MM-DD)"
// @Success 200 {object} map[string]interface{}
// @Failure 401 {object} fiber.Error "Unauthorized"
func StatsByType(c *fiber.Ctx) error {
	db := database.DBConn

	myid := user.WhoAmI(c)
	if myid == 0 {
		return fiber.NewError(fiber.StatusUnauthorized, "Not logged in")
	}

	// Check if user has support/admin role
	if !auth.IsAdminOrSupport(myid) {
		return fiber.NewError(fiber.StatusForbidden, "Support or Admin role required")
	}

	startDate := c.Query("start", "")
	endDate := c.Query("end", "")

	table, sbtWhereSQL, sbtWhereArgs := statsByTypeQuery(startDate, endDate)

	tx := db.Table(table).
		Select("email_type, COUNT(*) as total_sent, "+
			"SUM(CASE WHEN opened_at IS NOT NULL THEN 1 ELSE 0 END) as opened, "+
			"SUM(CASE WHEN clicked_at IS NOT NULL THEN 1 ELSE 0 END) as clicked, "+
			"SUM(CASE WHEN bounced_at IS NOT NULL THEN 1 ELSE 0 END) as linked_bounces").
		Joins(emailTrackingTNJoin).
		Where(sbtWhereSQL, sbtWhereArgs...)

	var rawStats []struct {
		EmailType     string `gorm:"column:email_type"`
		TotalSent     int64  `gorm:"column:total_sent"`
		Opened        int64  `gorm:"column:opened"`
		Clicked       int64  `gorm:"column:clicked"`
		LinkedBounces int64  `gorm:"column:linked_bounces"`
	}
	tx.Group("email_type").Order("total_sent DESC").Scan(&rawStats)

	// Calculate rates using the shared helper
	stats := make([]EmailTypeStats, len(rawStats))
	for i, r := range rawStats {
		openRate, clickRate, clickToOpenRate, bounceRate := calcEmailRates(r.TotalSent, r.Opened, r.Clicked, r.LinkedBounces)
		stats[i] = EmailTypeStats{
			EmailType:       r.EmailType,
			TotalSent:       r.TotalSent,
			Opened:          r.Opened,
			Clicked:         r.Clicked,
			LinkedBounces:   r.LinkedBounces,
			OpenRate:        openRate,
			ClickRate:       clickRate,
			ClickToOpenRate: clickToOpenRate,
			BounceRate:      bounceRate,
		}
	}

	return c.JSON(fiber.Map{
		"data": stats,
		"period": fiber.Map{
			"start": startDate,
			"end":   endDate,
		},
	})
}

// ClickedLinkStats represents a clicked link with count
type ClickedLinkStats struct {
	NormalizedURL string   `json:"normalized_url,omitempty"`
	URL           string   `json:"url,omitempty"`
	ClickCount    int64    `json:"click_count"`
	ExampleURLs   []string `json:"example_urls,omitempty"`
}

// normalizeURL removes user-specific data from URLs for aggregation
func normalizeURL(url string) string {
	// Parse the URL
	if url == "" {
		return ""
	}

	// Remove common tracking/user-specific query parameters
	// Keep the path but normalize numeric IDs
	result := url

	// Find query string start
	queryIdx := strings.Index(result, "?")
	path := result
	if queryIdx != -1 {
		path = result[:queryIdx]
	}

	// Normalize numeric IDs in the path (e.g., /message/12345 -> /message/{id})
	// Common patterns: /message/123, /user/123, /chat/123, /group/123
	pathParts := strings.Split(path, "/")
	for i, part := range pathParts {
		// Check if this part is purely numeric
		if len(part) > 0 && isNumeric(part) {
			pathParts[i] = "{id}"
		}
	}

	return strings.Join(pathParts, "/")
}

// isNumeric checks if a string contains only digits
func isNumeric(s string) bool {
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// TopClickedLinks returns the most clicked links (requires authentication)
// @Router /email/stats/clicks [get]
// @Summary Get top clicked links
// @Description Returns the most clicked links from emails, optionally normalized to remove user-specific data
// @Tags emailtracking
// @Produce json
// @Security BearerAuth
// @Param start query string false "Start date (YYYY-MM-DD)"
// @Param end query string false "End date (YYYY-MM-DD)"
// @Param limit query int false "Number of links to return (default 5, use 0 for all)"
// @Param aggregate query bool false "Whether to aggregate similar URLs by normalizing IDs (default true)"
// @Success 200 {object} map[string]interface{}
// @Failure 401 {object} fiber.Error "Unauthorized"
func TopClickedLinks(c *fiber.Ctx) error {
	db := database.DBConn

	myid := user.WhoAmI(c)
	if myid == 0 {
		return fiber.NewError(fiber.StatusUnauthorized, "Not logged in")
	}

	// Check if user has support/admin role
	if !auth.IsAdminOrSupport(myid) {
		return fiber.NewError(fiber.StatusForbidden, "Support or Admin role required")
	}

	startDate := c.Query("start", "")
	endDate := c.Query("end", "")
	limit := c.QueryInt("limit", 5)
	// Default to aggregated (true) unless explicitly set to false
	aggregate := c.Query("aggregate", "true") != "false"

	// Get all clicked links within the date range.
	//
	// The date-range
	// clause is only appended when both startDate and endDate are supplied, so
	// this statement has exactly 2 possible rendered forms, both proven by
	// the retired ormharness (shapes.json / TestTier3Shapes_f6e4a52a0fb6,
	// removed in d22ba1d6c).
	// WHERE built as a single string for ONE Where() call: GORM's
	// clause.Where wraps any fragment containing "AND"/"OR" in an extra
	// paren pair once there is more than one Where expression to combine
	// (clause/where.go buildExprs), which would diverge from the golden.
	tclWhereSQL := "1=1"
	var tclWhereArgs []interface{}

	if startDate != "" && endDate != "" {
		// If endDate doesn't include time, add end of day
		endDateTime := endDate
		if !strings.Contains(endDate, " ") && !strings.Contains(endDate, "T") {
			endDateTime = endDate + " 23:59:59"
		}
		tclWhereSQL += " AND c.clicked_at BETWEEN ? AND ?"
		tclWhereArgs = append(tclWhereArgs, startDate, endDateTime)
	}

	tx := db.Table("email_tracking_clicks c").
		Select("c.link_url, COUNT(*) as click_count").
		Joins("JOIN email_tracking e ON c.email_tracking_id = e.id").
		Where(tclWhereSQL, tclWhereArgs...)

	var rawClicks []struct {
		LinkURL    string `gorm:"column:link_url"`
		ClickCount int64  `gorm:"column:click_count"`
	}
	tx.Group("c.link_url").Order("click_count DESC").Scan(&rawClicks)

	// Older rows may still hold a login key: clean each address and count the links that are
	// the same once cleaned as one.
	cleanedAt := make(map[string]int, len(rawClicks))
	cleaned := rawClicks[:0]
	for _, click := range rawClicks {
		click.LinkURL = misc.RedactSecrets(click.LinkURL)
		if i, ok := cleanedAt[click.LinkURL]; ok {
			cleaned[i].ClickCount += click.ClickCount
			continue
		}
		cleanedAt[click.LinkURL] = len(cleaned)
		cleaned = append(cleaned, click)
	}
	rawClicks = cleaned
	sort.SliceStable(rawClicks, func(i, j int) bool { return rawClicks[i].ClickCount > rawClicks[j].ClickCount })

	var results []ClickedLinkStats

	if aggregate {
		// Aggregate by normalized URL
		normalizedMap := make(map[string]*ClickedLinkStats)
		for _, click := range rawClicks {
			normalized := normalizeURL(click.LinkURL)
			if normalized == "" {
				continue
			}

			if existing, ok := normalizedMap[normalized]; ok {
				existing.ClickCount += click.ClickCount
				// Keep up to 3 example URLs
				if len(existing.ExampleURLs) < 3 && !containsString(existing.ExampleURLs, click.LinkURL) {
					existing.ExampleURLs = append(existing.ExampleURLs, click.LinkURL)
				}
			} else {
				normalizedMap[normalized] = &ClickedLinkStats{
					NormalizedURL: normalized,
					ClickCount:    click.ClickCount,
					ExampleURLs:   []string{click.LinkURL},
				}
			}
		}

		// Convert map to slice
		results = make([]ClickedLinkStats, 0, len(normalizedMap))
		for _, stats := range normalizedMap {
			results = append(results, *stats)
		}

		// Sort by click count descending
		for i := 0; i < len(results); i++ {
			for j := i + 1; j < len(results); j++ {
				if results[j].ClickCount > results[i].ClickCount {
					results[i], results[j] = results[j], results[i]
				}
			}
		}
	} else {
		// Return raw URLs without aggregation
		results = make([]ClickedLinkStats, 0, len(rawClicks))
		for _, click := range rawClicks {
			if click.LinkURL == "" {
				continue
			}
			results = append(results, ClickedLinkStats{
				URL:        click.LinkURL,
				ClickCount: click.ClickCount,
			})
		}
	}

	// Apply limit (0 means all)
	totalCount := len(results)
	if limit > 0 && limit < len(results) {
		results = results[:limit]
	}

	return c.JSON(fiber.Map{
		"data":      results,
		"total":     totalCount,
		"aggregate": aggregate,
		"period": fiber.Map{
			"start": startDate,
			"end":   endDate,
		},
	})
}

// containsString checks if a slice contains a string
func containsString(slice []string, s string) bool {
	for _, item := range slice {
		if item == s {
			return true
		}
	}
	return false
}

// RepairDoubledSiteURL repairs destinations baked into emails sent while
// ChaseUpMail unconditionally prefixed the user site onto notification URLs
// that were already absolute, producing e.g.
// https://www.ilovefreegle.orghttps://www.ilovefreegle.org/stories. The
// corruption is a bare scheme+host immediately followed by a second absolute
// URL; a legitimate URL embedded in a query string is always preceded by a
// path or query separator, so only strip when the prefix contains none.
func RepairDoubledSiteURL(u string) string {
	schemeEnd := strings.Index(u, "://")
	if schemeEnd < 0 {
		return u
	}
	rest := u[schemeEnd+3:]
	for _, scheme := range []string{"https://", "http://"} {
		if i := strings.Index(rest, scheme); i > 0 && !strings.ContainsAny(rest[:i], "/?#") {
			return rest[i:]
		}
	}
	return u
}

// hasValidLinkSignature reports whether sig is a valid HMAC over the raw
// destination URL, minted by the mailer (iznik-batch EmailTracking::
// getTrackedLinkUrl) at send time. A valid signature lets the redirect honour
// destinations outside our own-domain allowlist - Community News items link
// to arbitrary external sites - without becoming an open redirect: only URLs
// we put in an email carry a signature. Reuses the AMP secret, which both
// sides already share, with a purpose prefix so AMP signatures and link
// signatures aren't interchangeable.
func hasValidLinkSignature(rawURL string, sig string) bool {
	if rawURL == "" || sig == "" {
		return false
	}

	secret := os.Getenv("AMP_SECRET")
	if secret == "" {
		secret = os.Getenv("FREEGLE_AMP_SECRET")
	}
	if secret == "" {
		return false
	}

	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte("redirect:" + rawURL))
	expected := hex.EncodeToString(mac.Sum(nil))

	return hmac.Equal([]byte(expected), []byte(sig))
}

// isCommunityNewsItemURL reports whether url is the exact destination of a
// curated Community News item. Items are authored by our own team, so
// redirecting to one is safe; this exists to keep links working in Community
// News emails sent before tracked links carried a signature.
func isCommunityNewsItemURL(db *gorm.DB, url string) bool {
	var count int64
	db.Table("community_news_items").Where("url = ?", url).Count(&count)
	return count > 0
}

// isValidRedirectURL validates URL is safe for redirect
func isValidRedirectURL(url string) bool {
	if url == "" {
		return false
	}

	// Must start with http:// or https://
	if !strings.HasPrefix(url, "http://") && !strings.HasPrefix(url, "https://") {
		return false
	}

	// Build allowed domains from environment variables
	var allowedDomains []string

	if userSite := os.Getenv("USER_SITE"); userSite != "" {
		allowedDomains = append(allowedDomains, userSite)
	}
	if modSite := os.Getenv("MOD_SITE"); modSite != "" {
		allowedDomains = append(allowedDomains, modSite)
	}
	if imageDomain := os.Getenv("IMAGE_DOMAIN"); imageDomain != "" {
		allowedDomains = append(allowedDomains, imageDomain)
	}
	if archivedDomain := os.Getenv("IMAGE_ARCHIVED_DOMAIN"); archivedDomain != "" {
		// The archive address can carry a path (images.ilovefreegle.org/archive); hosts are compared.
		allowedDomains = append(allowedDomains, strings.SplitN(archivedDomain, "/", 2)[0])
	}
	if groupDomain := os.Getenv("GROUP_DOMAIN"); groupDomain != "" {
		allowedDomains = append(allowedDomains, groupDomain)
	}

	// Allow localhost for development
	allowedDomains = append(allowedDomains, "localhost")

	// Allow Google Maps for address sharing in emails
	allowedDomains = append(allowedDomains, "maps.google.com")

	// Allow delivery service for image optimization (tracked images redirect here)
	allowedDomains = append(allowedDomains, "delivery.ilovefreegle.org")

	// Allow modtools.org for moderator chat links
	allowedDomains = append(allowedDomains, "modtools.org")

	// Allow freegle.in for Freegle PayPal short links (e.g. donate CTA)
	allowedDomains = append(allowedDomains, "freegle.in")

	// Same-origin relative paths (e.g. "/mypost/123") are safe to redirect to.
	if strings.HasPrefix(url, "/") && !strings.HasPrefix(url, "//") {
		return true
	}

	// Match on the exact host, not a naive substring: strings.Contains(url, domain) would
	// accept "https://evil.com/modtools.org" and "https://modtools.org.evil.com" as valid.
	parsed, err := neturl.Parse(url)
	if err != nil {
		return false
	}
	// Only http(s) redirects (blocks javascript:, data:, etc.).
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return false
	}
	host := strings.ToLower(parsed.Hostname())
	if host == "" {
		return false
	}
	for _, domain := range allowedDomains {
		d := strings.ToLower(domain)
		if host == d || strings.HasSuffix(host, "."+d) {
			return true
		}
	}

	// Reject URLs not matching our domains
	return false
}

// DigestPositionStat represents the click-through rate for a single post
// position within unified digest emails.
type DigestPositionStat struct {
	// Position is the zero-based ordinal of the post within the digest (0 = top).
	Position int `json:"position"`
	// Shown is the number of digest emails that displayed a post at this position.
	Shown int64 `json:"shown"`
	// EmailsClicked is the number of distinct digest emails with at least one
	// click at this position (the click-through numerator).
	EmailsClicked int64 `json:"emails_clicked"`
	// Clicks is the total number of clicks recorded at this position.
	Clicks int64 `json:"clicks"`
	// CTR is the click-through rate (EmailsClicked / Shown) as a percentage.
	CTR float64 `json:"ctr"`
}

// digestChunkDays bounds how much history a single email_tracking statement
// scans in DigestClickPositions. email_tracking is 6M+ rows with no composite
// (email_type, sent_at) index, so a FORCE INDEX(sent_at) scan over a wide
// user-selected range can take minutes and stall Galera cluster-wide commits.
const digestChunkDays = 1

// digestDateWindow is one [Start, End] sub-range of a chunked date query,
// pre-formatted for direct use as SQL BETWEEN bounds.
type digestDateWindow struct {
	Start string
	End   string
}

// chunkDateWindows splits [startDate, endDateTime] into contiguous windows no
// wider than chunkDays. Every email_tracking row's sent_at falls inside
// exactly one window, so summing GROUP BY-aggregated counts across these
// disjoint windows is mathematically identical to running one query over the
// whole range - just without any single statement scanning more than
// chunkDays worth of rows.
func chunkDateWindows(startDate, endDateTime string, chunkDays int) ([]digestDateWindow, error) {
	if chunkDays <= 0 {
		chunkDays = 1
	}

	start, err := parseDigestBound(startDate)
	if err != nil {
		return nil, err
	}
	end, err := parseDigestBound(endDateTime)
	if err != nil {
		return nil, err
	}

	if !end.After(start) {
		return []digestDateWindow{{Start: startDate, End: endDateTime}}, nil
	}

	const layout = "2006-01-02 15:04:05"
	var windows []digestDateWindow
	for chunkStart := start; !chunkStart.After(end); {
		chunkEnd := chunkStart.AddDate(0, 0, chunkDays).Add(-time.Second)
		if chunkEnd.After(end) {
			chunkEnd = end
		}
		windows = append(windows, digestDateWindow{
			Start: chunkStart.Format(layout),
			End:   chunkEnd.Format(layout),
		})
		chunkStart = chunkEnd.Add(time.Second)
	}
	return windows, nil
}

// parseDigestBound parses a start/end bound as supplied to
// DigestClickPositions: either a bare date or a date with a time component
// (endDateTime always has one by the time it reaches here; startDate may or
// may not).
func parseDigestBound(s string) (time.Time, error) {
	layouts := []string{
		"2006-01-02 15:04:05",
		"2006-01-02T15:04:05",
		"2006-01-02",
	}
	var lastErr error
	for _, layout := range layouts {
		if t, err := time.Parse(layout, s); err == nil {
			return t, nil
		} else {
			lastErr = err
		}
	}
	return time.Time{}, lastErr
}

// DigestClickPositions returns the click-through rate by post position within
// unified digest emails. This shows how a post's vertical position in the
// digest affects whether recipients click it.
//
// The metric is derived entirely from existing tracking data:
//   - The denominator ("shown") comes from email_tracking.metadata.post_msgids,
//     an ordered array of the msgids rendered in each digest. A digest with K
//     posts shows positions 0..K-1, so position N was shown by every digest with
//     more than N posts.
//   - The numerator comes from email_tracking_clicks.link_position labels of the
//     form "post_N", counting the distinct digest emails that registered a click
//     at each position.
//
// Both sides are restricted to the same cohort (digests sent in the period, with
// metadata, excluding Trash Nothing recipients) so the CTR never exceeds 100%.
//
// @Router /email/stats/digestpositions [get]
// @Summary Get digest click-through rate by post position
// @Description Returns click-through rate per post position within unified digests, for analysing how position affects engagement (Support/Admin only)
// @Tags emailtracking
// @Produce json
// @Security BearerAuth
// @Param start query string false "Start date (YYYY-MM-DD)"
// @Param end query string false "End date (YYYY-MM-DD)"
// @Param type query string false "Email type filter (default: all UnifiedDigest* types)"
// @Success 200 {object} map[string]interface{}
// @Failure 401 {object} fiber.Error "Unauthorized"
// @Failure 403 {object} fiber.Error "Forbidden"
// digestClickPositionsDeadline bounds the whole chunked walk below: each
// per-window statement is short, but a wide admin-selected range issues many of
// them, and the fiber request context alone would never fire (fasthttp only
// cancels it on server shutdown), so an abandoned request would otherwise keep
// stepping through the remaining windows.
const digestClickPositionsDeadline = 60 * time.Second

func DigestClickPositions(c *fiber.Ctx) error {
	ctx, cancel := context.WithTimeout(c.Context(), digestClickPositionsDeadline)
	defer cancel()
	db := database.DBConn.WithContext(ctx)

	myid := user.WhoAmI(c)
	if myid == 0 {
		return fiber.NewError(fiber.StatusUnauthorized, "Not logged in")
	}

	// Check if user has support/admin role
	if !auth.IsAdminOrSupport(myid) {
		return fiber.NewError(fiber.StatusForbidden, "Support or Admin role required")
	}

	startDate := c.Query("start", "")
	endDate := c.Query("end", "")

	// Default to the last 7 days when no range is supplied. email_tracking is
	// large (millions of rows/month), and these queries aggregate JSON metadata
	// per row, so a wide default window makes the chart hang. Callers can still
	// pass an explicit start/end for a longer range.
	if startDate == "" || endDate == "" {
		now := time.Now()
		endDate = now.Format("2006-01-02")
		startDate = now.AddDate(0, 0, -7).Format("2006-01-02")
	}

	// If endDate doesn't include a time component, extend it to end of day.
	endDateTime := endDate
	if !strings.Contains(endDate, " ") && !strings.Contains(endDate, "T") {
		endDateTime = endDate + " 23:59:59"
	}

	// All unified digest types by default; an exact type overrides.
	emailType := c.Query("type", "")

	// Days already summarised by email:digest-positions-rollup are summed from
	// email_digest_positions_daily. Only the unified digest types are rolled up;
	// any other exact type is computed live for the whole range, as before.
	windows, err := chunkDateWindows(startDate, endDateTime, digestChunkDays)
	if err != nil {
		windows = []digestDateWindow{{Start: startDate, End: endDateTime}}
	}

	shown := make(map[int]int64)
	emailsClickedByPos := make(map[int]int64)
	clicksByPos := make(map[int]int64)
	missingDays := 0
	liveDays := 0

	liveWindows := windows
	if digestTypeIsRolledUp(emailType) {
		var rolledDays []string
		liveWindows, rolledDays, missingDays = planDigestWindows(db, windows, time.Now())
		if len(rolledDays) > 0 && !addRolledUpDigestPositions(db, rolledDays, emailType, shown, emailsClickedByPos, clicksByPos) {
			// The summary could not be read: report those days as missing
			// rather than as zeros.
			missingDays += len(rolledDays)
		}
	}
	liveDays = len(liveWindows)
	if len(liveWindows) > 0 {
		addLiveDigestPositions(db, liveWindows, emailType, shown, emailsClickedByPos, clicksByPos)
	}

	maxPosts := 0
	for n, cnt := range shown {
		if cnt > 0 && n+1 > maxPosts {
			maxPosts = n + 1
		}
	}

	// 3. Build the per-position result, ascending, skipping positions never shown.
	data := make([]DigestPositionStat, 0, maxPosts)
	for n := 0; n < maxPosts; n++ {
		if shown[n] <= 0 {
			continue
		}
		var ctr float64
		if shown[n] > 0 {
			ctr = float64(emailsClickedByPos[n]) / float64(shown[n]) * 100
		}
		data = append(data, DigestPositionStat{
			Position:      n,
			Shown:         shown[n],
			EmailsClicked: emailsClickedByPos[n],
			Clicks:        clicksByPos[n],
			CTR:           ctr,
		})
	}

	return c.JSON(fiber.Map{
		"data": data,
		"period": fiber.Map{
			"start": startDate,
			"end":   endDate,
			"type":  emailType,
		},
		// missing_days: days in the range that are neither summarised nor
		// computed live because the live cap was reached. live_days: days
		// computed live in this request.
		"missing_days": missingDays,
		"live_days":    liveDays,
	})
}

// digestLiveDayCap is the most days DigestClickPositions computes live in one
// request. A day costs about 5 seconds on live (the denominator scans the day's
// email_tracking rows), so this keeps the request inside its deadline however
// wide the range. Days beyond it are reported as missing_days.
const digestLiveDayCap = 3

// digestRollupMarkerType is the email_type of the marker row that
// email:digest-positions-rollup writes for every day it has rolled up, so a day
// with no digests is distinguishable from a day not yet rolled up.
const digestRollupMarkerType = ""

// digestTypeIsRolledUp is true when the requested type is covered by the
// nightly rollup: all unified digest types, or one of them by name.
func digestTypeIsRolledUp(emailType string) bool {
	return emailType == "" || strings.HasPrefix(emailType, "UnifiedDigest")
}

// planDigestWindows splits windows into those to compute live, the days to read
// from the rollup, and a count of days that are neither (live cap reached).
// A window is served from the rollup only if it is exactly one whole day that
// has a marker row; partial days and unrolled days are live candidates.
// Windows that start in the future are skipped: nothing has been sent in them.
// The most recent live candidates are kept, as those are the days the nightly
// rollup has not reached.
func planDigestWindows(db *gorm.DB, windows []digestDateWindow, now time.Time) (live []digestDateWindow, rolledDays []string, missing int) {
	var wholeDays []string
	for _, w := range windows {
		if isWholeDayWindow(w) {
			wholeDays = append(wholeDays, w.Start[:10])
		}
	}

	rolled := make(map[string]bool)
	if len(wholeDays) > 0 {
		var days []string
		// keep-raw: DATE_FORMAT on the selected column scanned positionally into a string slice.
		db.Raw("SELECT DATE_FORMAT(day, '%Y-%m-%d') FROM email_digest_positions_daily WHERE email_type = ? AND day IN ?",
			digestRollupMarkerType, wholeDays).Scan(&days)
		for _, d := range days {
			rolled[d] = true
		}
	}

	var candidates []digestDateWindow
	for _, w := range windows {
		if start, err := parseDigestBound(w.Start); err == nil && start.After(now) {
			continue
		}
		if isWholeDayWindow(w) && rolled[w.Start[:10]] {
			rolledDays = append(rolledDays, w.Start[:10])
			continue
		}
		candidates = append(candidates, w)
	}

	if len(candidates) > digestLiveDayCap {
		missing = len(candidates) - digestLiveDayCap
		candidates = candidates[missing:]
	}
	return candidates, rolledDays, missing
}

// isWholeDayWindow is true for a window covering exactly 00:00:00 to 23:59:59 of
// one date, the shape email:digest-positions-rollup summarises.
func isWholeDayWindow(w digestDateWindow) bool {
	return len(w.Start) == 19 && len(w.End) == 19 &&
		strings.HasSuffix(w.Start, " 00:00:00") && strings.HasSuffix(w.End, " 23:59:59") &&
		w.Start[:10] == w.End[:10]
}

// addRolledUpDigestPositions adds the rolled-up figures for days into the maps.
// It returns false if the table could not be read.
func addRolledUpDigestPositions(db *gorm.DB, days []string, emailType string, shown, emailsClicked, clicks map[int]int64) bool {
	typeClause := "email_type LIKE 'UnifiedDigest%'"
	args := []interface{}{days}
	if emailType != "" {
		typeClause = "email_type = ?"
		args = append(args, emailType)
	}

	// Positional Row().Scan: several aggregates scanned into a struct come back as zeros.
	// keep-raw: positional Row().Scan of several aggregates with a dynamic type clause; a GORM struct Scan returns zeros.
	rows, err := db.Raw(`
		SELECT position, CAST(SUM(shown) AS SIGNED), CAST(SUM(emails_clicked) AS SIGNED), CAST(SUM(clicks) AS SIGNED)
		FROM email_digest_positions_daily
		WHERE day IN ? AND `+typeClause+`
		GROUP BY position`, args...).Rows()
	if err != nil {
		return false
	}
	defer rows.Close()

	for rows.Next() {
		var position int
		var s, e, c int64
		if err := rows.Scan(&position, &s, &e, &c); err != nil {
			return false
		}
		shown[position] += s
		emailsClicked[position] += e
		clicks[position] += c
	}
	return rows.Err() == nil
}

// addLiveDigestPositions computes the figures straight from email_tracking for
// windows and adds them into the maps. The cohort and counting rules are
// mirrored by DigestPositionsRollupService in iznik-batch, which fills the
// rollup table: the two must agree, or a chart would change shape as days move
// from live to summarised.
func addLiveDigestPositions(db *gorm.DB, windows []digestDateWindow, emailType string, shown, emailsClickedByPos, clicksByPos map[int]int64) {
	// By default consider all unified digest types; allow an exact-type override.
	typeClause := "e.email_type LIKE 'UnifiedDigest%'"
	var typeArgs []interface{}
	if emailType != "" {
		typeClause = "e.email_type = ?"
		typeArgs = append(typeArgs, emailType)
	}

	// Conditions shared by both queries to keep the cohort consistent.
	cohort := typeClause + `
		AND u.tnuserid IS NULL
		AND e.metadata IS NOT NULL
		AND JSON_LENGTH(e.metadata, '$.post_msgids') > 0
		AND e.sent_at BETWEEN ? AND ?`

	// 1. Denominator: distribution of digest sizes. A digest with `num_posts`
	//    posts displayed positions 0..num_posts-1.
	denomQuery := `
		SELECT JSON_LENGTH(e.metadata, '$.post_msgids') AS num_posts, COUNT(*) AS cnt
		-- Force the sent_at index: otherwise the optimiser full-scans the whole
		-- table (millions of rows + per-row JSON) instead of range-scanning the
		-- date window, which made the chart hang.
		FROM email_tracking e FORCE INDEX (sent_at)
		LEFT JOIN users u ON e.userid = u.id
		WHERE ` + cohort + `
		GROUP BY num_posts`

	sizeCounts := make(map[int]int64)
	for _, w := range windows {
		denomArgs := append(append([]interface{}{}, typeArgs...), w.Start, w.End)
		var chunkRows []struct {
			NumPosts int   `gorm:"column:num_posts"`
			Cnt      int64 `gorm:"column:cnt"`
		}
		if err := db.Raw(denomQuery, denomArgs...).Scan(&chunkRows).Error; err != nil {
			// Fail the whole distribution (empty chart, like the replaced
			// single statement did on error) rather than silently returning
			// totals missing an unknown subset of days.
			sizeCounts = map[int]int64{}
			break
		}
		for _, r := range chunkRows {
			sizeCounts[r.NumPosts] += r.Cnt
		}
	}

	// shown[n] = number of digests whose size was greater than n (i.e. displayed
	// a post at position n).
	for numPosts, cnt := range sizeCounts {
		for n := 0; n < numPosts; n++ {
			shown[n] += cnt
		}
	}

	// 2. Numerator: clicks on a post CARD at position N, grouped by position label.
	//
	// Two label schemes coexist:
	//   - "post_N": the legacy (verbose) digest card link.
	//   - "pN":     the current compact card link (TrackableEmail compact form,
	//               UnifiedDigest emits "p{index}" for the per-post Reply CTA).
	// Both mean "clicked the card for the post shown at vertical position N", so
	// both must be counted - otherwise this stat only sees old emails and silently
	// under-reports (compact "pN" clicks dominate live traffic). We deliberately
	// exclude the summary-index links ("yN") and image links ("iN"): the summary
	// sits at the top of the email, so a "yN" click is not a signal about the
	// post's vertical position.
	clickQuery := `
		SELECT c.link_position AS link_position,
		       COUNT(DISTINCT c.email_tracking_id) AS emails_clicked,
		       COUNT(*) AS clicks
		FROM email_tracking_clicks c
		JOIN email_tracking e ON c.email_tracking_id = e.id
		LEFT JOIN users u ON e.userid = u.id
		WHERE ` + cohort + `
		  AND c.link_position REGEXP '^(post_[0-9]+|p[0-9]+)$'
		GROUP BY c.link_position`

	emailsClicked := make(map[int]int64)
	clicks := make(map[int]int64)
	for _, w := range windows {
		clickArgs := append(append([]interface{}{}, typeArgs...), w.Start, w.End)
		var chunkRows []struct {
			LinkPosition  string `gorm:"column:link_position"`
			EmailsClicked int64  `gorm:"column:emails_clicked"`
			Clicks        int64  `gorm:"column:clicks"`
		}
		if err := db.Raw(clickQuery, clickArgs...).Scan(&chunkRows).Error; err != nil {
			// As above: all-or-nothing for the click counts.
			emailsClicked = map[int]int64{}
			clicks = map[int]int64{}
			break
		}
		for _, r := range chunkRows {
			// link_position is "post_N" or "pN"; extract the trailing integer
			// position regardless of the prefix/separator.
			s := r.LinkPosition
			i := len(s)
			for i > 0 && s[i-1] >= '0' && s[i-1] <= '9' {
				i--
			}
			if i == len(s) {
				// No trailing digits - not a positional label.
				continue
			}
			n, err := strconv.Atoi(s[i:])
			if err != nil || n < 0 {
				continue
			}
			emailsClicked[n] += r.EmailsClicked
			clicks[n] += r.Clicks
		}
	}
	for n, v := range emailsClicked {
		emailsClickedByPos[n] += v
	}
	for n, v := range clicks {
		clicksByPos[n] += v
	}
}

// ReengageFunnel represents overall funnel counts for the localised
// re-engagement email sequence within the requested period.
type ReengageFunnel struct {
	Sent      int64 `json:"sent"`
	Opened    int64 `json:"opened"`
	Clicked   int64 `json:"clicked"`
	Reengaged int64 `json:"reengaged"`
}

// ReengageStageStat represents funnel counts for a single stage (day 1-5) of
// the re-engagement sequence.
type ReengageStageStat struct {
	Stage     uint8 `json:"stage"`
	Sent      int64 `json:"sent"`
	Opened    int64 `json:"opened"`
	Clicked   int64 `json:"clicked"`
	Reengaged int64 `json:"reengaged"`
}

// ReengageArmStat represents funnel counts for a single experiment arm
// ('control', 'a', 'b', ...). The control arm is a holdout that receives
// no mail at all, so its opened/clicked counts are always zero - it still
// has a sent count and a reengaged count, which together form the baseline
// used to compute lift for the mailed arms.
type ReengageArmStat struct {
	Arm       string `json:"arm"`
	Sent      int64  `json:"sent"`
	Opened    int64  `json:"opened"`
	Clicked   int64  `json:"clicked"`
	Reengaged int64  `json:"reengaged"`
}

// ReengageSegmentStat represents send/reengagement counts for a single
// user-journey segment ('offer', 'wanted', 'replier', 'other') captured at
// send time.
type ReengageSegmentStat struct {
	Segment   string `json:"segment"`
	Sent      int64  `json:"sent"`
	Reengaged int64  `json:"reengaged"`
}

// ReengageSourceStat breaks sends down by how the community whose volunteers the
// tip names was resolved: 'home' (the member's catchment contains where they live -
// what we want), 'nearest' (no catchment matched, so nearest centre was used),
// 'unknown' (no location to test) or 'none' (no eligible volunteer; nobody named).
// It answers "are we naming the volunteers of the member's own community?" and
// whether naming genuinely local volunteers engages better. Opens/clicks are joined, so
// this needs email_tracking.
type ReengageSourceStat struct {
	Source    string `json:"source"`
	Sent      int64  `json:"sent"`
	Opened    int64  `json:"opened"`
	Clicked   int64  `json:"clicked"`
	Reengaged int64  `json:"reengaged"`
}

// ReengageEffectiveness returns funnel/effectiveness statistics for the
// localised re-engagement email sequence (requires authentication).
//
// Sends live in the `reengage` table (one row per stage sent to a user).
// Opens/clicks come from a LEFT JOIN to email_tracking via
// reengage.email_tracking_id, which is NULL for the experiment's control
// arm (a holdout that receives no mail) - the LEFT JOIN keeps those rows
// counted towards "sent" while their opened/clicked always resolve to
// zero. Actual re-engagement is reengage.reengaged_at IS NOT NULL, written
// separately from the mutable email open/click signals by the
// mail:reengage-outcomes batch job.
//
// @Router /modtools/email/stats/reengage [get]
// @Summary Get re-engagement email effectiveness
// @Description Returns funnel (sent/opened/clicked/reengaged) counts overall and broken down by stage, experiment arm and journey segment (Support/Admin only)
// @Tags emailtracking
// @Produce json
// @Security BearerAuth
// @Param start query string false "Start date (YYYY-MM-DD)"
// @Param end query string false "End date (YYYY-MM-DD)"
// @Success 200 {object} map[string]interface{}
// @Failure 401 {object} fiber.Error "Unauthorized"
// @Failure 403 {object} fiber.Error "Forbidden"
func ReengageEffectiveness(c *fiber.Ctx) error {
	db := database.DBConn

	myid := user.WhoAmI(c)
	if myid == 0 {
		return fiber.NewError(fiber.StatusUnauthorized, "Not logged in")
	}

	// Check if user has support/admin role
	if !auth.IsAdminOrSupport(myid) {
		return fiber.NewError(fiber.StatusForbidden, "Support or Admin role required")
	}

	startDate := c.Query("start", "")
	endDate := c.Query("end", "")

	// Default to the last 90 days when no range is supplied.
	if startDate == "" || endDate == "" {
		now := time.Now()
		endDate = now.Format("2006-01-02")
		startDate = now.AddDate(0, 0, -90).Format("2006-01-02")
	}

	// If endDate doesn't include a time component, extend it to end of day.
	endDateTime := endDate
	if !strings.Contains(endDate, " ") && !strings.Contains(endDate, "T") {
		endDateTime = endDate + " 23:59:59"
	}

	// Overall funnel. LEFT JOIN so control-arm rows (email_tracking_id IS
	// NULL, since no mail was sent) still count towards "sent" - they just
	// never contribute to opened/clicked.
	var funnel ReengageFunnel
	db.Table("reengage r").
		Select("COUNT(*) AS sent, SUM(CASE WHEN et.opened_at IS NOT NULL THEN 1 ELSE 0 END) AS opened, SUM(CASE WHEN et.clicked_at IS NOT NULL THEN 1 ELSE 0 END) AS clicked, SUM(CASE WHEN r.reengaged_at IS NOT NULL THEN 1 ELSE 0 END) AS reengaged").
		Joins("LEFT JOIN email_tracking et ON r.email_tracking_id = et.id").
		Where("r.sentat BETWEEN ? AND ?", startDate, endDateTime).
		Scan(&funnel)

	// Funnel broken down by stage (day 1-5).
	byStage := make([]ReengageStageStat, 0)
	db.Table("reengage r").
		Select("r.stage AS stage, COUNT(*) AS sent, SUM(CASE WHEN et.opened_at IS NOT NULL THEN 1 ELSE 0 END) AS opened, SUM(CASE WHEN et.clicked_at IS NOT NULL THEN 1 ELSE 0 END) AS clicked, SUM(CASE WHEN r.reengaged_at IS NOT NULL THEN 1 ELSE 0 END) AS reengaged").
		Joins("LEFT JOIN email_tracking et ON r.email_tracking_id = et.id").
		Where("r.sentat BETWEEN ? AND ?", startDate, endDateTime).
		Group("r.stage").
		Order("r.stage ASC").
		Scan(&byStage)

	// Funnel broken down by experiment arm. Rows predating the experiment
	// (or sent outside of one) have arm = NULL and are excluded here - they
	// are still reflected in the overall funnel above.
	byArm := make([]ReengageArmStat, 0)
	db.Table("reengage r").
		Select("r.arm AS arm, COUNT(*) AS sent, SUM(CASE WHEN et.opened_at IS NOT NULL THEN 1 ELSE 0 END) AS opened, SUM(CASE WHEN et.clicked_at IS NOT NULL THEN 1 ELSE 0 END) AS clicked, SUM(CASE WHEN r.reengaged_at IS NOT NULL THEN 1 ELSE 0 END) AS reengaged").
		Joins("LEFT JOIN email_tracking et ON r.email_tracking_id = et.id").
		Where("r.sentat BETWEEN ? AND ? AND r.arm IS NOT NULL", startDate, endDateTime).
		Group("r.arm").
		Order("r.arm ASC").
		Scan(&byArm)

	// Sent/reengaged broken down by the user-journey segment captured at
	// send time. Segment has no bearing on opens/clicks so it isn't joined
	// to email_tracking.
	bySegment := make([]ReengageSegmentStat, 0)
	db.Table("reengage r").
		Select("r.segment AS segment, COUNT(*) AS sent, SUM(CASE WHEN r.reengaged_at IS NOT NULL THEN 1 ELSE 0 END) AS reengaged").
		Where("r.sentat BETWEEN ? AND ? AND r.segment IS NOT NULL", startDate, endDateTime).
		Group("r.segment").
		Order("r.segment ASC").
		Scan(&bySegment)

	// Sends broken down by how the named volunteers' community was resolved. Rows
	// predating this instrumentation have volunteer_source = NULL and are
	// excluded here (still counted in the overall funnel). Opens/clicks are
	// joined so naming home-group volunteers can be compared against nearest
	// or none named.
	bySource := make([]ReengageSourceStat, 0)
	db.Table("reengage r").
		Select("r.volunteer_source AS source, COUNT(*) AS sent, SUM(CASE WHEN et.opened_at IS NOT NULL THEN 1 ELSE 0 END) AS opened, SUM(CASE WHEN et.clicked_at IS NOT NULL THEN 1 ELSE 0 END) AS clicked, SUM(CASE WHEN r.reengaged_at IS NOT NULL THEN 1 ELSE 0 END) AS reengaged").
		Joins("LEFT JOIN email_tracking et ON r.email_tracking_id = et.id").
		Where("r.sentat BETWEEN ? AND ? AND r.volunteer_source IS NOT NULL", startDate, endDateTime).
		Group("r.volunteer_source").
		Order("r.volunteer_source ASC").
		Scan(&bySource)

	return c.JSON(fiber.Map{
		"funnel":    funnel,
		"byStage":   byStage,
		"byArm":     byArm,
		"bySegment": bySegment,
		"bySource":  bySource,
		"period": fiber.Map{
			"start": startDate,
			"end":   endDate,
		},
	})
}

// redactedLink returns a stored link without its login key or other secrets.
func redactedLink(link *string) *string {
	if link == nil {
		return nil
	}
	cleaned := misc.RedactSecrets(*link)
	return &cleaned
}
