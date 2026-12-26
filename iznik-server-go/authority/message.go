package authority

import (
	"encoding/json"
	"log"

	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/message"
	"github.com/freegle/iznik-server-go/user"
	"github.com/freegle/iznik-server-go/utils"
	"github.com/gofiber/fiber/v2"
)

// Messages lists the posts shown in an area. It goes by the shown point, as the map does: going by the stored
// location would say which side of the boundary somebody lives.
func Messages(c *fiber.Ctx) error {
	id := c.Params("id", "0")
	db := database.DBConn

	myid := user.WhoAmI(c)

	msgs := []message.MessageSummary{}

	// The box round the area.
	var box struct{ Swlat, Swlng, Nelat, Nelng *float64 }
	db.Table("authorities").
		Select("ST_Y(ST_PointN(ST_ExteriorRing(ST_Envelope(polygon)), 1)) AS swlat, "+
			"ST_X(ST_PointN(ST_ExteriorRing(ST_Envelope(polygon)), 1)) AS swlng, "+
			"ST_Y(ST_PointN(ST_ExteriorRing(ST_Envelope(polygon)), 3)) AS nelat, "+
			"ST_X(ST_PointN(ST_ExteriorRing(ST_Envelope(polygon)), 3)) AS nelng").
		Where("id = ?", id).
		Scan(&box)
	if box.Swlat == nil || box.Swlng == nil || box.Nelat == nil || box.Nelng == nil {
		return c.JSON(msgs)
	}
	swlat, swlng := *box.Swlat-utils.BlurMarginLat, *box.Swlng-utils.BlurMarginLng
	nelat, nelng := *box.Nelat+utils.BlurMarginLat, *box.Nelng+utils.BlurMarginLng

	db.Table("messages_spatial").
		Select("ST_Y(point) AS lat, ST_X(point) AS lng, messages_spatial.msgid AS id, "+
			"messages_spatial.successful, messages_spatial.promised, messages_spatial.groupid, "+
			"messages_spatial.msgtype AS type, messages_spatial.arrival, messages.fromuser, "+
			"CASE WHEN messages_likes.msgid IS NULL THEN 1 ELSE 0 END AS unseen").
		Joins("INNER JOIN messages ON messages.id = messages_spatial.msgid").
		Joins("INNER JOIN `groups` ON groups.id = messages_spatial.groupid").
		Joins("LEFT JOIN messages_likes ON messages_likes.msgid = messages_spatial.msgid AND messages_likes.userid = ? AND messages_likes.type = ?", myid, utils.MESSAGE_LIKES_VIEW).
		Where("ST_Contains(ST_SRID(POLYGON(LINESTRING(POINT(?, ?), POINT(?, ?), POINT(?, ?), POINT(?, ?), POINT(?, ?))), ?), point)",
			swlng, swlat, swlng, nelat, nelng, nelat, nelng, swlat, swlng, swlat, utils.SRID).
		Where("messages_spatial.msgid > 0").
		Order("unseen DESC, messages_spatial.arrival DESC, messages_spatial.msgid DESC").
		Scan(&msgs)

	kept, err := shownInside(id, msgs)
	if err != nil {
		// An empty list would read as an area with no posts.
		log.Printf("authority %s: %v", id, err)
		return fiber.NewError(fiber.StatusInternalServerError, "Could not list the posts in this area")
	}
	return c.JSON(kept)
}

// shownInside moves each post to its shown point and keeps those inside the area.
func shownInside(authorityID string, msgs []message.MessageSummary) ([]message.MessageSummary, error) {
	kept := []message.MessageSummary{}
	if len(msgs) == 0 {
		return kept, nil
	}
	points := make([][3]float64, len(msgs))
	for ix, r := range msgs {
		msgs[ix].Lat, msgs[ix].Lng = utils.ShownPoint(r.Fromuser, r.Lat, r.Lng)
		points[ix] = [3]float64{float64(ix), msgs[ix].Lng, msgs[ix].Lat}
	}
	list, err := json.Marshal(points)
	if err != nil {
		return nil, err
	}
	var inside []int
	if err := database.DBConn.Table("authorities").
		Joins("INNER JOIN JSON_TABLE(?, '$[*]' COLUMNS (ix INT PATH '$[0]', lng DOUBLE PATH '$[1]', lat DOUBLE PATH '$[2]')) shown "+
			"ON ST_Contains(authorities.polygon, ST_SRID(POINT(shown.lng, shown.lat), ?))", string(list), utils.SRID).
		Where("authorities.id = ?", authorityID).
		Order("shown.ix").
		Pluck("shown.ix", &inside).Error; err != nil {
		return nil, err
	}
	for _, ix := range inside {
		kept = append(kept, msgs[ix])
	}
	return kept, nil
}
