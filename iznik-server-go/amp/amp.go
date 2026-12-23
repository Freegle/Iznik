// Package amp provides AMP email endpoints for dynamic email content.
//
// This package implements the AMP for Email specification, allowing
// dynamic content in emails (e.g., chat messages, job listings) and
// inline actions (e.g., replying to messages).
//
// Security Model:
// - Single HMAC-SHA256 token for both read and write operations
// - Token is reusable within expiry period (default 7 days)
// - User must also be a chat member (verified server-side)
package amp

import (
	"crypto/hmac"
	"crypto/md5"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"log"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/freegle/iznik-server-go/chat"
	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/message"
	"github.com/freegle/iznik-server-go/misc"
	"github.com/freegle/iznik-server-go/utils"
	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// AMPChatMessage extends ChatMessageQuery with AMP-specific display fields.
// These fields are populated by enriching the base chat messages with user info.
type AMPChatMessage struct {
	chat.ChatMessageQuery
	FromUser  string `json:"fromUser"`
	FromImage string `json:"fromImage"`
	IsNew     bool   `json:"isNew"`
}

// AMPChatResponse wraps the enriched chat messages with AMP-specific metadata.
type AMPChatResponse struct {
	Items    []AMPChatMessage `json:"items"`
	ChatID   uint64           `json:"chatId"`
	SinceID  uint64           `json:"sinceId,omitempty"`
	CanReply bool             `json:"canReply"`
}

// ReplyResponse is the response for AMP chat reply submissions.
type ReplyResponse struct {
	Success bool   `json:"success"`
	Message string `json:"message"`
}

// getAMPSecret returns the AMP secret from environment.
func getAMPSecret() string {
	secret := os.Getenv("AMP_SECRET")
	if secret == "" {
		// Fallback for development - should be set in production
		secret = os.Getenv("FREEGLE_AMP_SECRET")
	}
	if secret == "" {
		log.Printf("[AMP] WARNING: No AMP secret configured (checked AMP_SECRET and FREEGLE_AMP_SECRET)")
	}
	return secret
}

// recordAmpReplyTracking marks an email_tracking row as replied via AMP and
// inserts a click record. No-op when the tracking ID is absent (older
// emails sent before email_tracking was wired up). Kept as a small helper
// so PostChatReply and PostDigestReply share the same write pattern
// instead of duplicating two raw statements.
func recordAmpReplyTracking(db *gorm.DB, emailTrackingID *uint64, linkURL, linkPosition string) {
	if emailTrackingID == nil {
		return
	}
	db.Table("email_tracking").Where("id = ?", *emailTrackingID).
		Updates(map[string]interface{}{"replied_at": gorm.Expr("NOW()"), "replied_via": gorm.Expr("'amp'")})
	db.Table("email_tracking_clicks").Create(map[string]interface{}{
		"email_tracking_id": *emailTrackingID,
		"link_url":          linkURL,
		"link_position":     linkPosition,
		"action":            gorm.Expr("'amp_reply'"),
		"clicked_at":        gorm.Expr("NOW()"),
	})
}

// computeHMAC generates an HMAC-SHA256 signature.
func computeHMAC(message, secret string) string {
	h := hmac.New(sha256.New, []byte(secret))
	h.Write([]byte(message))
	return hex.EncodeToString(h.Sum(nil))
}

// TokenMessage is the string an AMP token signs: "amp:" + user id + ":" + resource id + ":" + expiry.
// The separators keep each (user, resource) pair unambiguous, and it is the same string
// AmpEmail::generateToken signs in the batch.
func TokenMessage(uid, resourceID, exp string) string {
	return "amp:" + uid + ":" + resourceID + ":" + exp
}

// legacyTokenCutover is the last moment an old-format token is accepted. Before the separators were
// added, a token signed "amp" + user id + resource id + expiry with no separators. Mail sent in that
// format carries an expiry within seven days of sending, and all of it was sent before the new format
// was deployed, so every old-format token expires well before this date. The old-format branch in
// tokenSignatureValid and this variable can be deleted after 2026-12-01.
var legacyTokenCutover = time.Date(2026, time.December, 1, 0, 0, 0, 0, time.UTC).Unix()

// tokenSignatureValid reports whether token signs the user id, resource id and expiry under secret. The
// current format is TokenMessage. An old-format token is accepted only when its expiry is on or before
// legacyTokenCutover, so that mail sent before the format changed keeps working until it expires and no
// old-format token can be minted for a later expiry.
func tokenSignatureValid(token, uid, resourceID, exp string, expTime int64, secret string) bool {
	current := subtle.ConstantTimeCompare([]byte(token), []byte(computeHMAC(TokenMessage(uid, resourceID, exp), secret))) == 1

	legacy := false
	if expTime <= legacyTokenCutover {
		legacy = subtle.ConstantTimeCompare([]byte(token), []byte(computeHMAC("amp"+uid+resourceID+exp, secret))) == 1
	}

	return current || legacy
}

// ValidateToken validates HMAC-based tokens for AMP operations (read and write).
// Tokens are reusable within their expiry period.
// Returns (userID, resourceID, error). On failure, returns (0, 0, nil) for graceful fallback.
func ValidateToken(c *fiber.Ctx) (uint64, uint64, error) {
	token := c.Query("rt")  // Token
	uid := c.Query("uid")   // User ID
	exp := c.Query("exp")   // Expiry timestamp
	resID := c.Params("id") // Resource ID (chat ID, etc.)

	// Check all required params present
	if token == "" || uid == "" || exp == "" || resID == "" {
		return 0, 0, nil
	}

	// Check expiry
	expTime, err := strconv.ParseInt(exp, 10, 64)
	if err != nil || time.Now().Unix() > expTime {
		return 0, 0, nil
	}

	// Validate HMAC over TokenMessage: user_id, resource_id, expiry
	secret := getAMPSecret()
	if secret == "" {
		return 0, 0, nil
	}

	if !tokenSignatureValid(token, uid, resID, exp, expTime, secret) {
		return 0, 0, nil
	}

	userID, _ := strconv.ParseUint(uid, 10, 64)
	resourceID, _ := strconv.ParseUint(resID, 10, 64)

	// Verify user still exists
	db := database.DBConn
	var exists bool
	// BuildClauses
	// override: GORM's builder always adds a FROM clause once .Table() is
	// called, but Statement.Build only renders the clause NAMES actually
	// passed to it - restricting BuildClauses to {"SELECT"} renders the
	// SELECT clause alone and drops the (still-registered but unwalked) FROM,
	// matching a bare "SELECT EXISTS(...)" with no top-level FROM. Proven by
	// the retired ormharness's bareexists_test.go (removed in d22ba1d6c).
	tx := db.Table("users").Select("EXISTS(SELECT 1 FROM users WHERE id = ?)", userID)
	tx.Statement.BuildClauses = []string{"SELECT"}
	tx.Scan(&exists)
	if !exists {
		return 0, 0, nil
	}

	return userID, resourceID, nil
}

// AMPCORSMiddleware handles both AMP CORS spec versions (v1 Origin + v2 AMP-Email-Sender).
// See: https://amp.dev/documentation/guides-and-tutorials/learn/cors-in-email
func AMPCORSMiddleware() fiber.Handler {
	return func(c *fiber.Ctx) error {
		// Get AMP sender header (v2 spec)
		ampSender := c.Get("AMP-Email-Sender")

		// Get Origin header (v1 spec)
		origin := c.Get("Origin")
		sourceOrigin := c.Query("__amp_source_origin")

		if ampSender != "" {
			// Version 2: Just validate and echo back
			if !isAllowedSender(ampSender) {
				return fiber.NewError(fiber.StatusForbidden, "Sender not allowed")
			}
			c.Set("AMP-Email-Allow-Sender", ampSender)
			c.Set("Access-Control-Expose-Headers", "AMP-Email-Allow-Sender")
		} else if origin != "" && sourceOrigin != "" {
			// Version 1: Full CORS headers
			if !isAllowedSender(sourceOrigin) {
				return fiber.NewError(fiber.StatusForbidden, "Sender not allowed")
			}
			c.Set("Access-Control-Allow-Origin", origin)
			c.Set("Access-Control-Expose-Headers", "AMP-Access-Control-Allow-Source-Origin")
			c.Set("AMP-Access-Control-Allow-Source-Origin", sourceOrigin)
		}

		// Handle preflight OPTIONS request
		if c.Method() == "OPTIONS" {
			c.Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
			c.Set("Access-Control-Allow-Headers", "Content-Type, AMP-Email-Sender")
			c.Set("Access-Control-Max-Age", "86400")
			return c.SendStatus(fiber.StatusNoContent)
		}

		return c.Next()
	}
}

// isAllowedSender checks if the email sender is from an allowed domain.
func isAllowedSender(email string) bool {
	allowedDomains := []string{
		"@ilovefreegle.org",
		"@users.ilovefreegle.org",
		"@mail.ilovefreegle.org",
		"@gmail.dev", // Google AMP Playground for testing
	}
	for _, domain := range allowedDomains {
		if strings.HasSuffix(strings.ToLower(email), domain) {
			return true
		}
	}
	return false
}

// userInfo holds display information for a user.
type userInfo struct {
	ID       uint64
	Name     string
	ImageURL string
}

// getUserInfo fetches display name and profile image for a user.
// This matches the logic used in chat/chatroom.go for consistency.
func getUserInfo(userID uint64) userInfo {
	db := database.DBConn
	var result struct {
		ID        uint64
		Fullname  *string
		Firstname *string
		Lastname  *string
		ImageID   *uint64
		ImageURL  *string
		Email     *string
	}

	// Query user info with image and preferred email for Gravatar fallback.
	// Email is in users_emails table, not users table.
	db.Table("users u").
		Select("u.id, u.fullname, u.firstname, u.lastname, ui.id AS imageid, ui.url AS imageurl, ue.email AS email").
		Joins("LEFT JOIN users_images ui ON ui.userid = u.id").
		Joins("LEFT JOIN users_emails ue ON ue.userid = u.id").
		Where("u.id = ?", userID).
		Order("ui.default DESC, ui.id ASC, ue.preferred DESC").
		Limit(1).
		Scan(&result)

	// Build display name - same logic as chat/chatroom.go
	var name string
	if result.Fullname != nil && *result.Fullname != "" {
		name = *result.Fullname
	} else {
		firstName := ""
		lastName := ""
		if result.Firstname != nil {
			firstName = *result.Firstname
		}
		if result.Lastname != nil {
			lastName = *result.Lastname
		}
		name = strings.TrimSpace(firstName + " " + lastName)
	}
	if name == "" {
		name = "Freegler"
	}

	// Build profile image URL - match Laravel AmpEmail trait logic
	imageDomain := os.Getenv("IMAGE_DOMAIN")
	if imageDomain == "" {
		imageDomain = "images.ilovefreegle.org"
	}
	deliveryDomain := os.Getenv("DELIVERY_DOMAIN")
	if deliveryDomain == "" {
		deliveryDomain = "delivery.ilovefreegle.org"
	}

	var imageURL string
	if result.ImageURL != nil && *result.ImageURL != "" {
		// External URL exists, use it directly
		imageURL = *result.ImageURL
	} else if result.ImageID != nil {
		// Build thumbnail URL from image ID
		imageURL = "https://" + imageDomain + "/tuimg_" + strconv.FormatUint(*result.ImageID, 10) + ".jpg"
	} else if result.Email != nil && *result.Email != "" {
		// No custom image - use Gravatar based on email MD5
		emailHash := md5.Sum([]byte(strings.ToLower(strings.TrimSpace(*result.Email))))
		gravatarURL := "https://www.gravatar.com/avatar/" + hex.EncodeToString(emailHash[:]) + "?s=200&d=identicon&r=g"
		// Route through delivery service for resizing
		imageURL = "https://" + deliveryDomain + "/?url=" + url.QueryEscape(gravatarURL) + "&w=40"
	} else {
		// Fallback to default profile
		imageURL = "https://" + imageDomain + "/defaultprofile.png"
	}

	return userInfo{
		ID:       userID,
		Name:     name,
		ImageURL: imageURL,
	}
}

// GetChatMessages returns the last 5 messages for AMP email "Earlier conversation" section.
// Uses the shared FetchChatMessages function to return messages in the same format as the regular chat API,
// then enriches them with user display information for the AMP template.
// Excludes the triggering message (passed via 'exclude' param) to avoid duplication.
// @Summary Get chat messages for AMP email
// @Tags AMP
// @Produce json
// @Param id path int true "Chat ID"
// @Param rt query string true "Read token (HMAC)"
// @Param uid query int true "User ID"
// @Param exp query int true "Token expiry timestamp"
// @Param exclude query int false "Message ID to exclude (the one shown statically)"
// @Param since query int false "Message ID - messages newer than this are considered NEW"
// @Param tid query int false "Email tracking ID - records that AMP was rendered"
// @Success 200 {object} AMPChatResponse
// @Router /amp/chat/{id} [get]
func GetChatMessages(c *fiber.Ctx) error {
	userID, chatID, err := ValidateToken(c)
	if err != nil || userID == 0 {
		// Return graceful fallback response - empty items triggers fallback UI
		return c.JSON(AMPChatResponse{
			Items:    []AMPChatMessage{},
			CanReply: false,
		})
	}

	// Message ID to exclude (the one shown statically in the email)
	excludeID, _ := strconv.ParseUint(c.Query("exclude", "0"), 10, 64)
	// Messages newer than this ID can be marked as "NEW" by the client
	sinceID, _ := strconv.ParseUint(c.Query("since", "0"), 10, 64)

	db := database.DBConn

	// Track AMP render if we have an email tracking ID
	// This call to the AMP API proves the email was rendered with AMP support
	if tidStr := c.Query("tid"); tidStr != "" {
		if tid, err := strconv.ParseUint(tidStr, 10, 64); err == nil {
			// Record AMP render - always upgrade to 'amp' since it's a stronger
			// signal than pixel tracking (proves AMP content was rendered)
			db.Table("email_tracking").Where("id = ?", tid).Updates(map[string]interface{}{
				"opened_at":  gorm.Expr("COALESCE(opened_at, NOW())"),
				"opened_via": gorm.Expr("'amp'"),
			})
			// Also record in clicks table for analytics (won't duplicate due to unique tracking)
			db.Table("email_tracking_clicks").Clauses(clause.Insert{Modifier: "IGNORE"}).
				Create(map[string]interface{}{
					"email_tracking_id": tid,
					"link_url":          gorm.Expr("'amp://render'"),
					"action":            gorm.Expr("'amp_render'"),
					"clicked_at":        gorm.Expr("NOW()"),
				})
		}
	}

	// Verify user is member of this chat
	var memberUserID uint64
	db.Table("chat_roster").Select("userid").Where("chatid = ? AND userid = ?", chatID, userID).Scan(&memberUserID)

	if memberUserID == 0 {
		return c.JSON(AMPChatResponse{Items: []AMPChatMessage{}, CanReply: false})
	}

	// Use the shared function to fetch messages
	// Limit to 5, exclude the triggering message, newest first (for "earlier conversation")
	messages := chat.FetchChatMessages(chatID, userID, 5, excludeID, true, false)

	// Reverse to show oldest first (chronological order for display)
	for i, j := 0, len(messages)-1; i < j; i, j = i+1, j-1 {
		messages[i], messages[j] = messages[j], messages[i]
	}

	// Cache user info to avoid repeated lookups
	userCache := make(map[uint64]userInfo)

	// Enrich messages with user display info
	ampMessages := make([]AMPChatMessage, len(messages))
	for i, msg := range messages {
		// Get user info (from cache or fetch)
		info, ok := userCache[msg.Userid]
		if !ok {
			info = getUserInfo(msg.Userid)
			userCache[msg.Userid] = info
		}

		ampMessages[i] = AMPChatMessage{
			ChatMessageQuery: msg,
			FromUser:         info.Name,
			FromImage:        info.ImageURL,
			IsNew:            sinceID > 0 && msg.ID > sinceID,
		}
	}

	return c.JSON(AMPChatResponse{
		Items:    ampMessages,
		ChatID:   chatID,
		SinceID:  sinceID,
		CanReply: true,
	})
}

// PostChatReply handles inline replies from AMP email.
// @Summary Post reply from AMP email
// @Tags AMP
// @Accept json
// @Produce json
// @Param id path int true "Chat ID"
// @Param rt query string true "Token (HMAC)"
// @Param uid query int true "User ID"
// @Param exp query int true "Token expiry timestamp"
// @Param tid query int false "Email tracking ID for analytics"
// @Param body body object true "Message body with 'message' field"
// @Success 200 {object} ReplyResponse
// @Failure 400 {object} ReplyResponse
// @Router /amp/chat/{id}/reply [post]
func PostChatReply(c *fiber.Ctx) error {
	userID, chatID, err := ValidateToken(c)
	if err != nil || userID == 0 {
		return c.Status(fiber.StatusBadRequest).JSON(ReplyResponse{
			Success: false,
			Message: "Invalid token",
		})
	}

	// Get optional tracking ID from query param
	var emailTrackingID *uint64
	if tidStr := c.Query("tid"); tidStr != "" {
		if tid, err := strconv.ParseUint(tidStr, 10, 64); err == nil {
			emailTrackingID = &tid
		}
	}

	var body struct {
		Message string `json:"message"`
	}
	if err := c.BodyParser(&body); err != nil || strings.TrimSpace(body.Message) == "" {
		return c.Status(fiber.StatusBadRequest).JSON(ReplyResponse{
			Success: false,
			Message: "Please enter a message.",
		})
	}

	// Trim and validate message length
	message := strings.TrimSpace(body.Message)
	if len(message) > 10000 {
		return c.Status(fiber.StatusBadRequest).JSON(ReplyResponse{
			Success: false,
			Message: "Message is too long. Please keep it under 10,000 characters.",
		})
	}

	db := database.DBConn

	// Verify user is still member of chat
	var memberUserID uint64
	db.Table("chat_roster").Select("userid").Where("chatid = ? AND userid = ?", chatID, userID).Scan(&memberUserID)

	if memberUserID == 0 {
		return c.Status(fiber.StatusForbidden).JSON(ReplyResponse{
			Success: false,
			Message: "You are not a member of this conversation.",
		})
	}

	// Insert the message flagged for chats:process-incoming, exactly as a reply made on the
	// site is. The batch runs the spam checks, makes it visible to the other party and bumps
	// chat_rooms.latestmessage when it delivers. Plain, isolated, literal single-row INSERT;
	// id read back via GORM's map-Create "@id" writeback.
	row := map[string]interface{}{
		"chatid":             chatID,
		"userid":             userID,
		"message":            message,
		"type":               utils.CHAT_MESSAGE_DEFAULT,
		"date":               gorm.Expr("NOW()"),
		"processingrequired": gorm.Expr("1"),
	}
	if err := db.Table("chat_messages").Create(row).Error; err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(ReplyResponse{
			Success: false,
			Message: "Failed to send message. Please try on Freegle.",
		})
	}

	messageIDInt, _ := row["@id"].(int64)
	messageID := uint64(messageIDInt)

	recordAmpReplyTracking(db, emailTrackingID, "amp://reply", "amp_reply_form")

	// Log to Loki for dashboard analytics
	misc.GetLoki().LogChatReply("amp", chatID, userID, &messageID, emailTrackingID)

	return c.JSON(ReplyResponse{
		Success: true,
		Message: "Message sent!",
	})
}

// PostDigestReply handles AMP form submissions from immediate-digest emails.
// The resource ID is a message ID (the post the user is replying to). We
// validate the HMAC token against that message ID, look up the post's owner,
// find-or-create a User2User chat between the replier and the post owner,
// and insert the reply as a chat message — mirroring what the website "Reply"
// button does for the same post.
//
// @Summary Post reply from AMP digest email
// @Description Submits an inline reply to a digest-email post (one-time token)
// @Tags AMP
// @Accept json
// @Produce json
// @Param id path int true "Message ID (the post being replied to)"
// @Param rt query string true "Token (HMAC)"
// @Param uid query int true "User ID"
// @Param exp query int true "Token expiry timestamp"
// @Param tid query int false "Email tracking ID for analytics"
// @Param body body object true "Message body with 'message' field"
// @Success 200 {object} ReplyResponse
// @Failure 400 {object} ReplyResponse
// @Router /amp/digest/{id}/reply [post]
func PostDigestReply(c *fiber.Ctx) error {
	userID, messageID, err := ValidateToken(c)
	if err != nil || userID == 0 || messageID == 0 {
		return c.Status(fiber.StatusBadRequest).JSON(ReplyResponse{
			Success: false,
			Message: "Invalid token",
		})
	}

	var emailTrackingID *uint64
	if tidStr := c.Query("tid"); tidStr != "" {
		if tid, err := strconv.ParseUint(tidStr, 10, 64); err == nil {
			emailTrackingID = &tid
		}
	}

	var body struct {
		Message string `json:"message"`
	}
	if err := c.BodyParser(&body); err != nil || strings.TrimSpace(body.Message) == "" {
		return c.Status(fiber.StatusBadRequest).JSON(ReplyResponse{
			Success: false,
			Message: "Please enter a message.",
		})
	}

	return processDigestReply(c, userID, messageID, body.Message, emailTrackingID)
}

// PostDigestReplyShared handles the SHARED-form digest reply endpoint
// (POST /amp/digest/reply, no :id in the path). Unlike PostDigestReply, all
// identity fields come from the FORM BODY (mid, rt, exp, uid, message) so a
// single <amp-form> in the digest template can submit a reply to ANY post by
// binding mid/rt/exp from the tapped card's state — there's no per-post form.
//
// It validates the SAME HMAC as ValidateToken (TokenMessage of uid, mid, exp) using
// the body values, then runs the identical reply logic via processDigestReply.
//
// @Summary Post reply from AMP digest email (shared form)
// @Description Submits an inline reply to a digest-email post; identity in the body (mid/rt/exp/uid)
// @Tags AMP
// @Accept x-www-form-urlencoded
// @Produce json
// @Param mid formData int true "Message ID (the post being replied to)"
// @Param rt formData string true "Token (HMAC)"
// @Param uid formData int true "User ID"
// @Param exp formData int true "Token expiry timestamp"
// @Param tid formData int false "Email tracking ID for analytics"
// @Param message formData string true "Reply text"
// @Success 200 {object} ReplyResponse
// @Failure 400 {object} ReplyResponse
// @Router /amp/digest/reply [post]
func PostDigestReplyShared(c *fiber.Ctx) error {
	userID, messageID := validateBodyToken(c)
	if userID == 0 || messageID == 0 {
		return c.Status(fiber.StatusBadRequest).JSON(ReplyResponse{
			Success: false,
			Message: "Invalid token",
		})
	}

	var emailTrackingID *uint64
	if tidStr := c.FormValue("tid"); tidStr != "" {
		if tid, err := strconv.ParseUint(tidStr, 10, 64); err == nil {
			emailTrackingID = &tid
		}
	}

	messageText := c.FormValue("message")
	if strings.TrimSpace(messageText) == "" {
		return c.Status(fiber.StatusBadRequest).JSON(ReplyResponse{
			Success: false,
			Message: "Please enter a message.",
		})
	}

	return processDigestReply(c, userID, messageID, messageText, emailTrackingID)
}

// validateBodyToken is the body-based equivalent of ValidateToken: it reads
// rt/uid/exp/mid from the FORM BODY and validates the same HMAC
// (TokenMessage of uid, mid, exp). Returns (userID, messageID) or (0, 0) on any
// failure, mirroring ValidateToken's graceful-zero behaviour.
func validateBodyToken(c *fiber.Ctx) (uint64, uint64) {
	token := c.FormValue("rt")
	uid := c.FormValue("uid")
	exp := c.FormValue("exp")
	mid := c.FormValue("mid")

	if token == "" || uid == "" || exp == "" || mid == "" {
		return 0, 0
	}

	expTime, err := strconv.ParseInt(exp, 10, 64)
	if err != nil || time.Now().Unix() > expTime {
		return 0, 0
	}

	secret := getAMPSecret()
	if secret == "" {
		return 0, 0
	}

	if !tokenSignatureValid(token, uid, mid, exp, expTime, secret) {
		return 0, 0
	}

	userID, _ := strconv.ParseUint(uid, 10, 64)
	messageID, _ := strconv.ParseUint(mid, 10, 64)

	db := database.DBConn
	var exists bool
	// Same
	// BuildClauses override as ValidateToken above; see the comment there and
	// the retired ormharness's bareexists_test.go (removed in d22ba1d6c).
	tx := db.Table("users").Select("EXISTS(SELECT 1 FROM users WHERE id = ?)", userID)
	tx.Statement.BuildClauses = []string{"SELECT"}
	tx.Scan(&exists)
	if !exists {
		return 0, 0
	}

	return userID, messageID
}

// processDigestReply contains the shared digest-reply business logic used by
// both the path-based PostDigestReply and the body-based PostDigestReplyShared.
// It validates the reply length, looks up the post owner, rejects self-replies,
// find-or-creates the User2User chat, inserts the Interested chat message and
// records tracking/analytics.
func processDigestReply(c *fiber.Ctx, userID, messageID uint64, rawMessage string, emailTrackingID *uint64) error {
	replyText := strings.TrimSpace(rawMessage)
	if len(replyText) > 10000 {
		return c.Status(fiber.StatusBadRequest).JSON(ReplyResponse{
			Success: false,
			Message: "Message is too long. Please keep it under 10,000 characters.",
		})
	}

	db := database.DBConn

	// Look up the post owner using the Message model so we benefit from
	// any hooks/scopes the model defines, and reject deleted/orphan posts.
	var post message.Message
	if err := db.Select("id", "fromuser").
		Where("id = ? AND deleted IS NULL", messageID).
		First(&post).Error; err != nil || post.Fromuser == 0 {
		return c.Status(fiber.StatusBadRequest).JSON(ReplyResponse{
			Success: false,
			Message: "This post is no longer available.",
		})
	}
	fromUser := post.Fromuser

	if fromUser == userID {
		return c.Status(fiber.StatusBadRequest).JSON(ReplyResponse{
			Success: false,
			Message: "You can't reply to your own post.",
		})
	}

	// The same rules as a reply on the site: a banned member cannot reply, and a frequent
	// replier passes the reply gate first. The gate's check is on the site, so the form says
	// where to go; the digest's submit-error template shows Message.
	if message.ReplyRefused(db, userID, messageID) {
		return c.Status(fiber.StatusBadRequest).JSON(ReplyResponse{
			Success: false,
			Message: "Sorry, you can't reply to posts on Freegle at the moment.",
		})
	}
	if message.ReplyGateBlocks(db, userID, messageID) {
		return c.Status(fiber.StatusBadRequest).JSON(ReplyResponse{
			Success: false,
			Message: "You've replied to a lot of posts today. Please reply on the website, where we'll ask you a quick question first.",
		})
	}

	// Find-or-create the User2User chat via the shared helper so this
	// handler doesn't duplicate the (user1,user2) ordering logic.
	chatID, err := chat.GetOrCreateUser2UserChat(db, userID, fromUser)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(ReplyResponse{
			Success: false,
			Message: "Failed to send reply. Please try on Freegle.",
		})
	}

	// Insert the chat message via GORM so the create goes through the
	// model the rest of the API uses. Type=Interested + refmsgid links
	// the reply back to the originating post, matching what the website
	// "Reply" button on a post does (see chat.CreateChatMessage).
	refmsgid := messageID
	chatMsg := chat.ChatMessage{
		Chatid:             chatID,
		Userid:             userID,
		Type:               utils.CHAT_MESSAGE_INTERESTED,
		Refmsgid:           &refmsgid,
		Message:            replyText,
		Date:               time.Now(),
		Processingrequired: true,
	}
	if err := db.Create(&chatMsg).Error; err != nil || chatMsg.ID == 0 {
		return c.Status(fiber.StatusInternalServerError).JSON(ReplyResponse{
			Success: false,
			Message: "Failed to send reply. Please try on Freegle.",
		})
	}
	chatMessageID := chatMsg.ID

	// ChatRoom struct doesn't model the latestmessage column (it's not
	// returned in normal reads), so touch it with a small write.
	db.Table("chat_rooms").Where("id = ?", chatID).Update("latestmessage", gorm.Expr("NOW()"))

	recordAmpReplyTracking(db, emailTrackingID, "amp://digest-reply", "amp_digest_reply_form")

	misc.GetLoki().LogChatReply("amp_digest", chatID, userID, &chatMessageID, emailTrackingID)

	return c.JSON(ReplyResponse{
		Success: true,
		Message: "Reply sent! The poster will get your message.",
	})
}
