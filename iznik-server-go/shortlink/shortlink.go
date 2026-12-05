package shortlink

import (
	"os"
	"strconv"
	"strings"

	"github.com/freegle/iznik-server-go/auth"
	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/lockdown"
	"github.com/freegle/iznik-server-go/user"
	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"
)

type Shortlink struct {
	ID        uint64  `json:"id" gorm:"primary_key"`
	Name      string  `json:"name"`
	Type      string  `json:"type"`
	Groupid   *uint64 `json:"groupid"`
	Url       *string `json:"url"`
	Clicks    int64   `json:"clicks"`
	Created   string  `json:"created"`
	Nameshort string  `json:"nameshort,omitempty" gorm:"-"`
}

type ClickHistory struct {
	Date  string `json:"date"`
	Count int    `json:"count"`
}

// GetShortlink handles GET /shortlink with optional id and groupid parameters.
//
// @Summary Get shortlinks
// @Description Returns a single shortlink by ID, or lists all shortlinks (optionally filtered by group)
// @Tags shortlink
// @Produce json
// @Param id query integer false "Shortlink ID"
// @Param groupid query integer false "Filter by group ID"
// @Success 200 {object} map[string]interface{}
// @Router /api/shortlink [get]
func GetShortlink(c *fiber.Ctx) error {
	db := database.DBConn
	id, _ := strconv.ParseUint(c.Query("id", "0"), 10, 64)
	groupid, _ := strconv.ParseUint(c.Query("groupid", "0"), 10, 64)

	userSite := os.Getenv("USER_SITE")
	if userSite == "" {
		userSite = "www.ilovefreegle.org"
	}

	if id > 0 {
		// Single shortlink with click history.
		var s Shortlink
		db.Table("shortlinks").Where("id = ?", id).Scan(&s)

		if s.ID == 0 {
			return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"ret": 2, "status": "Not found"})
		}

		resolveShortlinkURL(&s, userSite)

		// Get click history.
		var clicks []ClickHistory
		db.Table("shortlink_clicks").Select("DATE(timestamp) AS date, COUNT(*) AS count").Where("shortlinkid = ?", id).
			Group("date").Order("date ASC").Scan(&clicks)

		if clicks == nil {
			clicks = make([]ClickHistory, 0)
		}

		return c.JSON(fiber.Map{
			"ret":    0,
			"status": "Success",
			"shortlink": fiber.Map{
				"id":           s.ID,
				"name":         s.Name,
				"type":         s.Type,
				"groupid":      s.Groupid,
				"url":          s.Url,
				"clicks":       s.Clicks,
				"created":      s.Created,
				"nameshort":    s.Nameshort,
				"clickhistory": clicks,
			},
		})
	}

	// List all shortlinks.
	var links []Shortlink
	if groupid > 0 {
		db.Table("shortlinks").Where("groupid = ?", groupid).Order("LOWER(name) ASC").Scan(&links)
	} else {
		db.Table("shortlinks").Order("LOWER(name) ASC").Scan(&links)
	}

	if links == nil {
		links = make([]Shortlink, 0)
	}

	for i := range links {
		resolveShortlinkURL(&links[i], userSite)
	}

	return c.JSON(fiber.Map{
		"ret":        0,
		"status":     "Success",
		"shortlinks": links,
	})
}

// PostShortlink handles POST /shortlink to create a new shortlink.
//
// @Summary Create a shortlink
// @Tags shortlink
// @Accept json
// @Produce json
// @Success 200 {object} map[string]interface{}
// @Router /api/shortlink [post]
func PostShortlink(c *fiber.Ctx) error {
	db := database.DBConn

	type CreateRequest struct {
		Name    string `json:"name"`
		Groupid uint64 `json:"groupid"`
	}

	var req CreateRequest

	// Support both form and JSON.
	if strings.Contains(c.Get("Content-Type"), "application/json") {
		c.BodyParser(&req)
	}
	if req.Name == "" {
		req.Name = c.FormValue("name", c.Query("name", ""))
	}
	if req.Groupid == 0 {
		req.Groupid, _ = strconv.ParseUint(c.FormValue("groupid", c.Query("groupid", "0")), 10, 64)
	}

	if req.Name == "" || req.Groupid == 0 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"ret": 2, "status": "Invalid parameters"})
	}

	// The create page shows this message as it is.
	if !validNewName.MatchString(req.Name) {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"ret": 2, "status": "A link name can only use letters, numbers, dots, dashes and underscores, with no spaces."})
	}

	// SECURITY: shortlinks are a per-group moderator tool; creation was previously
	// unauthenticated. Require the caller to be a mod/owner of the target group
	// (admin/support included via IsModOfGroup).
	myid := user.WhoAmI(c)
	if myid == 0 {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"ret": 1, "status": "Not logged in"})
	}
	if !auth.IsModOfGroup(myid, req.Groupid) {
		return c.Status(fiber.StatusForbidden).JSON(fiber.Map{"ret": 4, "status": "Not a moderator of this group"})
	}

	// Section 11.3 of the lockdown plan: creating a shortlink is a moderator
	// tooling action, refused outright while "mods" is held.
	if lockdown.GateMod(c, myid) {
		return nil
	}

	// Check if name already exists.
	var existing uint64
	db.Table("shortlinks").Select("id").Where("name LIKE ?", exactLike(req.Name)).Scan(&existing)
	if existing > 0 {
		return c.Status(fiber.StatusConflict).JSON(fiber.Map{"ret": 3, "status": "Name already in use"})
	}

	// Create the shortlink.
	// Plain, isolated, literal single-row
	// INSERT ('Group' is a fixed literal, not a bind); id read back via GORM's
	// map-Create "@id" writeback.
	row := map[string]interface{}{
		"name":    req.Name,
		"type":    gorm.Expr("'Group'"),
		"groupid": req.Groupid,
	}
	if err := db.Table("shortlinks").Create(row).Error; err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"ret": 1, "status": "Failed to create shortlink"})
	}
	newIDInt, _ := row["@id"].(int64)
	newID := uint64(newIDInt)

	return c.JSON(fiber.Map{
		"ret":    0,
		"status": "Success",
		"id":     newID,
	})
}

// resolveShortlinkURL computes the URL for a Group-type shortlink based on group settings.
func resolveShortlinkURL(s *Shortlink, userSite string) {
	if s.Type == "Group" && s.Groupid != nil {
		var g struct {
			Nameshort string
			External  *string
			Onhere    int
		}
		database.DBConn.Table("groups").Select("nameshort, external, onhere").Where("id = ?", *s.Groupid).Scan(&g)

		s.Nameshort = g.Nameshort

		if g.External != nil && *g.External != "" {
			s.Url = g.External
		} else if g.Onhere > 0 {
			url := "https://" + userSite + "/explore/" + g.Nameshort
			s.Url = &url
		} else {
			url := "https://groups.yahoo.com/neo/groups/" + g.Nameshort
			s.Url = &url
		}
	}
}
