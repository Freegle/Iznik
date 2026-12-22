package config

import (
	"encoding/json"
	"fmt"
	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/queue"
	"github.com/freegle/iznik-server-go/user"
	"github.com/freegle/iznik-server-go/utils"
	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm/clause"
	"strconv"
	"strings"
)

type ConfigItem struct {
	ID    uint64 `json:"id" gorm:"primary_key"`
	Key   string `json:"key"`
	Value string `json:"value"`
}

type ConcernKeyword struct {
	ID        uint64  `json:"id" gorm:"primary_key"`
	Keyword   string  `json:"keyword"`
	Substance *string `json:"substance"`
	Category  string  `json:"category"`
	MatchMode string  `json:"match_mode" gorm:"column:match_mode"`
	Exclude   *string `json:"exclude"`
	Scope     string  `json:"scope"`
	GroupID   uint64  `json:"group_id" gorm:"column:group_id"`
	Action    string  `json:"action"`
}

func (ConcernKeyword) TableName() string {
	return "concern_keywords"
}

type CreateConcernKeywordRequest struct {
	Keyword   string  `json:"keyword" validate:"required"`
	Substance *string `json:"substance"`
	Category  string  `json:"category" validate:"required"`
	MatchMode string  `json:"match_mode"`
	Exclude   *string `json:"exclude"`
	Scope     string  `json:"scope"`
	GroupID   uint64  `json:"group_id"`
	Action    string  `json:"action"`
}

// RequireSupportOrAdminMiddleware creates middleware that checks for Support/Admin role. The member
// is recognised as on every other route (JWT or Authorization2) and must have a live session.
func RequireSupportOrAdminMiddleware() fiber.Handler {
	return func(c *fiber.Ctx) error {
		userID, systemrole := user.SessionUserRole(c)
		if userID == 0 {
			return fiber.NewError(fiber.StatusUnauthorized, "Invalid session")
		}

		if systemrole != utils.SYSTEMROLE_SUPPORT && systemrole != utils.SYSTEMROLE_ADMIN {
			return fiber.NewError(fiber.StatusForbidden, "Support or Admin role required")
		}

		return c.Next()
	}
}

// isPublicConfigKey reports whether a key may be read through the unauthenticated
// GET /config/:key endpoint. The config store is admin-writable and holds
// operational keys that must not be world-readable; anything else has to go through
// the Support/Admin-gated /config/admin routes. Only client-facing values are
// exposed: the ads_enabled feature flag plus the app
// version metadata under the app_fd_version_* / app_mt_version_* namespaces, which
// the web and mobile clients poll to decide rollout and update prompts. The version
// keys are matched by prefix so adding a new version field (a new platform, a new
// "latest"/"date"/"required" variant) doesn't need a code change here. Verified
// against every configStore.fetch()/config.fetchv2() call site in iznik-nuxt3.
func isPublicConfigKey(key string) bool {
	switch key {
	case "ads_enabled":
		return true
	case "ux_experiments":
		// The running UX experiments' arm ranges, written by the batch (UxExperimentService)
		// and read by every client at boot. Names and bucket ranges only, nothing per member.
		return true
	}
	return strings.HasPrefix(key, "app_fd_version_") || strings.HasPrefix(key, "app_mt_version_")
}

// isBatchOwnedConfigKey reports whether a key belongs to a batch integration's login
// (Xero, CookieYes). Those rows hold OAuth state, codes and tokens; letting the
// Support/Admin endpoint write them would let someone swap in their own Xero
// organisation, or reset where the donation import reads from.
//
// The database compares keys without case or accents, so "XERO.oauth_state" and
// "xéro.oauth_state" both write the xero.oauth_state row. Case is folded here. A key
// with anything but printable ASCII in it is refused as well: no real key has one, and
// listing every character the collation treats as an ordinary letter is not practical.
func isBatchOwnedConfigKey(key string) bool {
	for _, r := range key {
		if r < ' ' || r > '~' {
			return true
		}
	}
	key = strings.ToLower(key)
	return strings.HasPrefix(key, "xero.") || strings.HasPrefix(key, "cookieyes.")
}

func Get(c *fiber.Ctx) error {
	key := c.Params("key")

	if !isPublicConfigKey(key) {
		return fiber.NewError(fiber.StatusForbidden, "Key not publicly readable")
	}

	var items []ConfigItem

	db := database.DBConn

	db.Table("config").Where("`key` = ?", key).Scan(&items)

	if len(items) > 0 {
		return c.JSON(items)
	} else {
		// Force [] rather than null to be returned.
		return c.JSON(make([]string, 0))
	}
}

// PatchAdminConfig updates config key/value pairs. Protected by RequireSupportOrAdminMiddleware.
// @Summary Update admin config
// @Tags config
// @Accept json
// @Produce json
// @Security BearerAuth
// @Router /config/admin [patch]
func PatchAdminConfig(c *fiber.Ctx) error {
	var body map[string]interface{}
	if err := c.BodyParser(&body); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "Invalid request body")
	}

	if len(body) == 0 {
		return fiber.NewError(fiber.StatusBadRequest, "No config keys provided")
	}

	// Refuse the whole request before writing any of it.
	for key := range body {
		if isBatchOwnedConfigKey(key) {
			return fiber.NewError(fiber.StatusForbidden, fmt.Sprintf("Key %s is managed by the batch, not through this endpoint", key))
		}
	}

	db := database.DBConn

	for key, value := range body {
		// Skip modtools metadata injected by the client.
		if key == "modtools" {
			continue
		}

		var strVal string
		switch v := value.(type) {
		case string:
			strVal = v
		default:
			b, err := json.Marshal(v)
			if err != nil {
				return fiber.NewError(fiber.StatusBadRequest, fmt.Sprintf("Invalid value for key %s", key))
			}
			strVal = string(b)
		}

		// ORM migration site 4eabda40530c (wave 3), through the portable
		// upsert wrapper: clause.OnConflict emits ON DUPLICATE KEY UPDATE on
		// MySQL and ON CONFLICT DO UPDATE on PostgreSQL from this one call.
		// "key" is a reserved word, so the quoting has to come from the
		// dialector rather than being hand-written.
		db.Table("config").Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "key"}},
			DoUpdates: clause.Assignments(map[string]interface{}{"value": strVal}),
		}).Create(map[string]interface{}{"key": key, "value": strVal})
	}

	return c.JSON(fiber.Map{"ret": 0, "status": "Success"})
}

// Concern Keywords endpoints

func ListConcernKeywords(c *fiber.Ctx) error {
	db := database.DBConn

	query := db.Order("keyword ASC")

	scope := c.Query("scope")
	if scope != "" {
		query = query.Where("scope = ?", scope)
	}

	groupID := c.Query("group_id")
	if groupID != "" {
		query = query.Where("group_id = ?", groupID)
	}

	var keywords []ConcernKeyword
	query.Find(&keywords)

	if keywords == nil {
		keywords = make([]ConcernKeyword, 0)
	}

	return c.JSON(keywords)
}

func CreateConcernKeyword(c *fiber.Ctx) error {
	var req CreateConcernKeywordRequest
	if err := c.BodyParser(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "Invalid request body")
	}

	if strings.TrimSpace(req.Keyword) == "" {
		return fiber.NewError(fiber.StatusBadRequest, "Keyword is required")
	}
	if req.Category == "" {
		return fiber.NewError(fiber.StatusBadRequest, "Category is required")
	}

	matchMode := req.MatchMode
	if matchMode == "" {
		matchMode = "literal"
	}
	scope := req.Scope
	if scope == "" {
		scope = "global"
	}
	action := req.Action
	if action == "" {
		action = "flag"
	}

	kw := ConcernKeyword{
		Keyword:   strings.TrimSpace(req.Keyword),
		Substance: req.Substance,
		Category:  req.Category,
		MatchMode: matchMode,
		Exclude:   req.Exclude,
		Scope:     scope,
		GroupID:   req.GroupID,
		Action:    action,
	}

	result := database.DBConn.Create(&kw)
	if result.Error != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to create concern keyword")
	}

	// A Freegle-wide block keyword is usually added in response to a wave that has
	// already landed, so have the batch apply it to the last 24 hours of chat
	// messages and posts. Flag keywords hold new content for review and are not
	// backfilled. A queue failure is logged inside QueueTask; the keyword itself
	// is created either way, so the caller still gets it back.
	if kw.Action == "block" && kw.Scope == "global" {
		queue.QueueTask(queue.TaskConcernKeywordBackfill, map[string]interface{}{
			"keyword_id": kw.ID,
		})
	}

	return c.Status(fiber.StatusOK).JSON(kw)
}

func DeleteConcernKeyword(c *fiber.Ctx) error {
	id, err := strconv.ParseUint(c.Params("id"), 10, 64)
	if err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "Invalid ID")
	}

	result := database.DBConn.Delete(&ConcernKeyword{}, id)
	if result.Error != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to delete concern keyword")
	}

	if result.RowsAffected == 0 {
		return fiber.NewError(fiber.StatusNotFound, "Concern keyword not found")
	}

	return c.Status(fiber.StatusOK).JSON(fiber.Map{"success": true})
}
