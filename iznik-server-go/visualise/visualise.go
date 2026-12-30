package visualise

import (
	"encoding/json"
	"math"
	"os"
	"strconv"
	"sync"

	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/misc"
	"github.com/freegle/iznik-server-go/utils"
	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"
)

type VisualiseRow struct {
	ID        uint64  `json:"id"`
	Msgid     uint64  `json:"msgid"`
	Attid     uint64  `json:"attid"`
	Fromuser  uint64  `json:"fromuser"`
	Touser    uint64  `json:"touser"`
	Fromlat   float64 `json:"fromlat"`
	Fromlng   float64 `json:"fromlng"`
	Tolat     float64 `json:"tolat"`
	Tolng     float64 `json:"tolng"`
	Timestamp string  `json:"timestamp"`
}

type AttachmentInfo struct {
	ID           uint64          `json:"id"`
	Archived     int             `json:"-"`
	Externaluid  string          `json:"-"`
	Externalmods json.RawMessage `json:"-"`
}

type UserIcon struct {
	ID   uint64 `json:"id"`
	Icon string `json:"icon"`
}

type OtherUser struct {
	ID   uint64  `json:"id"`
	Icon string  `json:"icon"`
	Lat  float64 `json:"lat"`
	Lng  float64 `json:"lng"`
}

type VisualiseResult struct {
	ID         uint64                 `json:"id"`
	Msgid      uint64                 `json:"msgid"`
	Fromuser   uint64                 `json:"fromuser"`
	Touser     uint64                 `json:"touser"`
	Fromlat    float64                `json:"fromlat"`
	Fromlng    float64                `json:"fromlng"`
	Tolat      float64                `json:"tolat"`
	Tolng      float64                `json:"tolng"`
	Distance   int                    `json:"distance"`
	Timestamp  string                 `json:"timestamp"`
	Attachment map[string]interface{} `json:"attachment"`
	From       UserIcon               `json:"from"`
	To         UserIcon               `json:"to"`
	Others     []OtherUser            `json:"others"`
}

// maxEntries is the most entries one request can ask for. The homepage asks for a few at a time.
const maxEntries = 100

// maxPages is how many times maxEntries one request reads, looking for entries shown inside the area.
const maxPages = 10

// entriesShownIn returns the newest entries whose giver is shown inside the area, up to limit, older than ctx
// when it is given. The table is read a little wider than the area, because the giver is shown at a blurred point.
func entriesShownIn(db *gorm.DB, swlat, swlng, nelat, nelng float64, ctx uint64, limit int) []VisualiseRow {
	kept := make([]VisualiseRow, 0, limit)
	for page := 0; page < maxPages; page++ {
		var rows []VisualiseRow
		q := db.Table("visualise").
			Select("id, msgid, attid, fromuser, touser, fromlat, fromlng, tolat, tolng, timestamp").
			Where("fromlat BETWEEN ? AND ? AND fromlng BETWEEN ? AND ?",
				swlat-utils.BlurMarginLat, nelat+utils.BlurMarginLat, swlng-utils.BlurMarginLng, nelng+utils.BlurMarginLng)
		if ctx > 0 {
			q = q.Where("id < ?", ctx)
		}
		q.Order("id DESC").Limit(maxEntries).Scan(&rows)
		for _, row := range rows {
			lat, lng := utils.ShownPoint(row.Fromuser, row.Fromlat, row.Fromlng)
			if lat >= swlat && lat <= nelat && lng >= swlng && lng <= nelng {
				kept = append(kept, row)
				if len(kept) == limit {
					return kept
				}
			}
		}
		if len(rows) < maxEntries {
			return kept
		}
		ctx = rows[len(rows)-1].ID
	}
	return kept
}

// GetVisualise returns visualisation data for the map on the homepage.
//
// @Summary Get visualisation data
// @Description Returns items that have been given/taken, with locations and user icons
// @Tags visualise
// @Produce json
// @Param swlat query number true "Southwest latitude"
// @Param swlng query number true "Southwest longitude"
// @Param nelat query number true "Northeast latitude"
// @Param nelng query number true "Northeast longitude"
// @Param limit query integer false "Max results (default 5)"
// @Param context query integer false "Pagination cursor (last ID seen)"
// @Success 200 {object} map[string]interface{}
// @Router /api/visualise [get]
func GetVisualise(c *fiber.Ctx) error {
	swlat, _ := utils.ParseFiniteFloat(c.Query("swlat", "0"), 64)
	swlng, _ := utils.ParseFiniteFloat(c.Query("swlng", "0"), 64)
	nelat, _ := utils.ParseFiniteFloat(c.Query("nelat", "0"), 64)
	nelng, _ := utils.ParseFiniteFloat(c.Query("nelng", "0"), 64)
	limit, _ := strconv.Atoi(c.Query("limit", "5"))
	if limit < 1 || limit > maxEntries {
		limit = maxEntries
	}
	ctx, _ := strconv.ParseUint(c.Query("context", "0"), 10, 64)

	if (swlat == 0 && swlng == 0) || (nelat == 0 && nelng == 0) {
		return c.JSON(fiber.Map{
			"ret":    0,
			"status": "Success",
			"list":   []interface{}{},
		})
	}

	db := database.DBConn

	rows := entriesShownIn(db, swlat, swlng, nelat, nelng, ctx, limit)

	imageDomain := os.Getenv("IMAGE_DOMAIN")
	if imageDomain == "" {
		imageDomain = "images.ilovefreegle.org"
	}

	results := make([]VisualiseResult, len(rows))
	var lastCtx uint64

	for i, row := range rows {
		lastCtx = row.ID

		// Blur locations. The distance goes with the points that are shown.
		blurredFromLat, blurredFromLng := utils.ShownPoint(row.Fromuser, row.Fromlat, row.Fromlng)
		blurredToLat, blurredToLng := utils.ShownPoint(row.Touser, row.Tolat, row.Tolng)

		results[i] = VisualiseResult{
			ID:        row.ID,
			Msgid:     row.Msgid,
			Fromuser:  row.Fromuser,
			Touser:    row.Touser,
			Fromlat:   blurredFromLat,
			Fromlng:   blurredFromLng,
			Tolat:     blurredToLat,
			Tolng:     blurredToLng,
			Distance:  int(math.Round(utils.Haversine(blurredFromLat, blurredFromLng, blurredToLat, blurredToLng) * 1609.344)),
			Timestamp: row.Timestamp,
			Others:    []OtherUser{},
		}

		// Fetch attachment, user icons, and others concurrently.
		var wg sync.WaitGroup
		var mu sync.Mutex

		// Attachment info.
		wg.Add(1)
		go func(idx int, attid uint64) {
			defer wg.Done()
			var att AttachmentInfo
			db.Table("messages_attachments").Select("id, archived, externaluid, externalmods").Where("id = ?", attid).Scan(&att)

			attPath, attThumb := getAttachmentPaths(att, imageDomain)
			mu.Lock()
			results[idx].Attachment = map[string]interface{}{
				"id":    attid,
				"path":  attPath,
				"thumb": attThumb,
			}
			mu.Unlock()
		}(i, row.Attid)

		// From user icon.
		wg.Add(1)
		go func(idx int, userid uint64) {
			defer wg.Done()
			icon := getUserIcon(db, userid, imageDomain)
			mu.Lock()
			results[idx].From = UserIcon{ID: userid, Icon: icon}
			mu.Unlock()
		}(i, row.Fromuser)

		// To user icon.
		wg.Add(1)
		go func(idx int, userid uint64) {
			defer wg.Done()
			icon := getUserIcon(db, userid, imageDomain)
			mu.Lock()
			results[idx].To = UserIcon{ID: userid, Icon: icon}
			mu.Unlock()
		}(i, row.Touser)

		// Others who replied.
		wg.Add(1)
		go func(idx int, msgid, touser, fromuser uint64) {
			defer wg.Done()

			var otherIDs []struct{ Userid uint64 }
			db.Table("chat_messages").Select("DISTINCT userid").
				Where("refmsgid = ? AND userid != ? AND userid != ?", msgid, touser, fromuser).Scan(&otherIDs)

			for _, o := range otherIDs {
				icon := getUserIcon(db, o.Userid, imageDomain)

				// Get user location from settings JSON. Not for a Trash Nothing member:
				// their mylocation is stale V1 data.
				var lat, lng float64
				db.Table("users").Select("CASE WHEN settings IS NOT NULL AND JSON_VALID(settings) AND tnuserid IS NULL "+
					"THEN COALESCE(JSON_UNQUOTE(JSON_EXTRACT(settings, '$.mylocation.lat')), 0) ELSE 0 END AS lat, "+
					"CASE WHEN settings IS NOT NULL AND JSON_VALID(settings) AND tnuserid IS NULL "+
					"THEN COALESCE(JSON_UNQUOTE(JSON_EXTRACT(settings, '$.mylocation.lng')), 0) ELSE 0 END AS lng").
					Where("id = ?", o.Userid).Row().Scan(&lat, &lng)

				if lat != 0 || lng != 0 {
					bLat, bLng := utils.ShownPoint(o.Userid, lat, lng)
					mu.Lock()
					results[idx].Others = append(results[idx].Others, OtherUser{
						ID:   o.Userid,
						Icon: icon,
						Lat:  bLat,
						Lng:  bLng,
					})
					mu.Unlock()
				}
			}
		}(i, row.Msgid, row.Touser, row.Fromuser)

		wg.Wait()
	}

	return c.JSON(fiber.Map{
		"ret":     0,
		"status":  "Success",
		"list":    results,
		"context": lastCtx,
	})
}

func getAttachmentPaths(att AttachmentInfo, imageDomain string) (string, string) {
	if att.Externaluid != "" {
		url := misc.GetImageDeliveryUrl(att.Externaluid, string(att.Externalmods))
		return url, url
	}
	if att.Archived > 0 {
		return misc.ArchivedImageUrls("img", att.ID)
	}
	return "https://" + imageDomain + "/img_" + strconv.FormatUint(att.ID, 10) + ".jpg",
		"https://" + imageDomain + "/timg_" + strconv.FormatUint(att.ID, 10) + ".jpg"
}

func getUserIcon(db *gorm.DB, userid uint64, imageDomain string) string {
	type profileRow struct {
		Profileid    uint64
		Url          string
		Externaluid  string
		Externalmods json.RawMessage
		Archived     int
	}

	var p profileRow
	db.Table("users_images ui").
		Select("ui.id AS profileid, ui.url, ui.externaluid, ui.externalmods, ui.archived").
		Joins("INNER JOIN users ON users.id = ui.userid").
		Where("ui.userid = ?", userid).
		Order("ui.id DESC").
		Limit(1).
		Scan(&p)

	if p.Profileid == 0 {
		return "https://" + imageDomain + "/defaultprofile.png"
	}

	if p.Url != "" {
		return p.Url
	}
	if p.Externaluid != "" {
		return misc.GetImageDeliveryUrl(p.Externaluid, string(p.Externalmods))
	}
	if p.Archived > 0 {
		_, thumb := misc.ArchivedImageUrls("uimg", p.Profileid)
		return thumb
	}
	return "https://" + imageDomain + "/tuimg_" + strconv.FormatUint(p.Profileid, 10) + ".jpg"
}
