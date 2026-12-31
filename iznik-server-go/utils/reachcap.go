package utils

import (
	"strconv"
	"strings"

	"gorm.io/gorm"
)

// authorCapMiles resolves a post author's OUTBOUND distance cap in miles, or SQL NULL when they
// have not set one. It is the SQL twin of the batch's
// App\Services\Ripple\DistancePreferenceFilter::authorMaxDistanceMiles - the two must agree or the
// browse feed and the digest would disagree about the same post.
//
// Two keys, in priority order:
//
//	settings.myPostsMaxDistance  the member's own answer to "how far away can people see my posts",
//	                             written only when they separate it from what they see.
//	settings.browseMaxDistance   what they chose for what THEY see. Consulted as the fallback
//	                             because the two used to be one control: a member who has never
//	                             separated them gets exactly the behaviour they had before, and
//	                             separating them is what stops this key applying outbound.
//
// settings.browseReachMaxDistance is deliberately NOT consulted. That is the INBOUND-ONLY density
// band default (browse:backfill-max-distance): it says how far this member will travel to collect,
// which is a different question from how far their giveaway should travel to find a taker. Applying
// it outbound would stop a city member's posts leaving their ~4.8-mile band radius and undo the
// reason the ripple grows to the ceiling at all.
//
// "Not set" has four spellings and all of them must resolve to NULL here, because all four are
// reachable in production:
//
//	absent            JSON_EXTRACT gives SQL NULL -> CAST NULL -> GREATEST NULL -> NULLIF NULL.
//	JSON null         the normal result of re-linking the two axes, NOT a transient state: PATCH
//	                  /session replaces the settings blob wholesale, so the nulls the client sends
//	                  are stored as JSON null rather than removing the keys (verified on a live
//	                  row). NOTE JSON_EXTRACT(...) IS NULL is FALSE for this, and JSON_UNQUOTE turns
//	                  it into the *string* 'null', which CASTs to 0 - so it is the NULLIF(...,0)
//	                  that catches it, never an IS NULL test.
//	<= 0              a nonsense cap. GREATEST(...,0) folds negatives onto 0, NULLIF then drops it.
//	the sentinel      9007199254740991, meaning "no limit". This one resolves to itself rather than
//	                  to NULL, and needs no arm of its own: it is larger than any great-circle
//	                  distance on earth, so the caller's single comparison always passes it.
//
// DECIMAL(30,6), not (20,6): the sentinel is 16 integer digits and DECIMAL(20,6) holds only 14, so
// casting a stored sentinel to (20,6) saturates it at 99999999999999.999999. Under the caller's
// single comparison a saturated value still passes (it is far larger than any distance), so the
// outcome is unchanged either way - the width is here so a stored value survives the cast as
// itself rather than being silently mangled, and so a future `= sentinel` test cannot be written
// against a number that never arrives. It mattered more in an earlier draft of this clause, which
// had a dedicated `>= sentinel` arm; at (20,6) that arm could never fire.
const authorCapMiles = "COALESCE(" +
	"NULLIF(GREATEST(CAST(JSON_UNQUOTE(JSON_EXTRACT(au.settings, '$.myPostsMaxDistance')) AS DECIMAL(30,6)), 0), 0), " +
	"NULLIF(GREATEST(CAST(JSON_UNQUOTE(JSON_EXTRACT(au.settings, '$.browseMaxDistance')) AS DECIMAL(30,6)), 0), 0))"

// AuthorReachCapWhere is the OUTBOUND half of the distance preference: a post is only visible to
// viewers within the POST AUTHOR's own chosen distance of it ("how far away can people see your
// posts"), mirroring the inbound recipient-side cap in the Laravel digest. Every reader of the reach
// universe - the browse feed, its unread-count badge, and browse-scoped search - adds this same clause,
// selects AuthorCapEdgeSQL and passes what it marks to OutsideShownCap, so they stay in step.
//
// Two arms:
//
//  1. FAST PATH - neither key present at all, the common case. A bare JSON_EXTRACT presence test
//     on both keys, before any casting, so the majority of rows never reach the resolution or the
//     trigonometry. This arm is an optimisation only: it can never wrongly exclude a post (it only
//     admits early), and every state it does not catch is decided correctly by arm 2. It earns its
//     place - measured over 60,000 rows shaped like production (70% no cap, 20% linked, 10% split),
//     dropping it costs 44ms against 26ms.
//  2. within the cap - one resolution, compared against the great-circle distance from the viewer
//     to the stored post point, widened by the margin below. The sentinel is the COALESCE default,
//     so "no cap set" and an explicit "no limit" both fall out of this single comparison: the sentinel is larger than any
//     distance on earth, so it always passes. A separate sentinel arm would be redundant, and
//     resolving the keys a third time to ask the question measurably was - 54ms for the three-arm
//     form against 26ms for this one.
//
// Placeholders, in order: sentinel, viewerLat, viewerLng, viewerLat - unchanged from before the
// inbound/outbound split, so no call site had to be touched.
//
// Requires `au` (users, joined on messages.fromuser) and `ms` (messages_spatial, for the post point)
// to be in scope.
//
// The SQL can only measure from the stored post point, but whether a viewer is inside the cap must be
// decided from the shown point, as everything else worked out from a location for somebody else is
// (see ShownPoint). Measured from the stored point, the edge of the cap would draw a circle round the
// real location. So the SQL admits everything within the cap plus AuthorCapMarginMiles, which is
// further than a shown point ever is from its stored one. The same query also selects
// AuthorCapEdgeSQL, which marks the few posts within the margin of the edge, and the reader drops
// those of them that OutsideShownCap names. A post nowhere near an edge costs no extra query.
//
// The distance is an inline Haversine (3959-mile earth radius, matching the Laravel filter) over
// ST_X/ST_Y of ms.point as plain lng/lat degrees, NOT ST_Distance_Sphere - the latter errors on the
// SRID-3857-tagged points Freegle stores. The LEAST/GREATEST pair clamps ACOS's argument into [-1,1]:
// overshoot at ~0 distance is the one that actually happens, and an out-of-domain ACOS returns NULL,
// which would hide the post.
const AuthorReachCapWhere = "AND ((" +
	"JSON_EXTRACT(au.settings, '$.myPostsMaxDistance') IS NULL " +
	"AND JSON_EXTRACT(au.settings, '$.browseMaxDistance') IS NULL) " +
	"OR COALESCE(" + authorCapMiles + ", ?) + " + authorCapMarginSQL + " >= " + postDistanceMiles + ") "

// AuthorCapMarginMiles is further than a shown point can be from its stored one: at most 600 m with
// a key, about 660 m when rounded to the grid without one.
const AuthorCapMarginMiles = 0.5

const authorCapMarginSQL = "0.5"

// postDistanceMiles is the great-circle distance from the viewer to ms.point. Placeholders: viewerLat,
// viewerLng, viewerLat.
const postDistanceMiles = "(3959 * ACOS(GREATEST(-1.0, LEAST(1.0, " +
	"COS(RADIANS(?)) * COS(RADIANS(ST_Y(ms.point))) * COS(RADIANS(ST_X(ms.point)) - RADIANS(?)) " +
	"+ SIN(RADIANS(?)) * SIN(RADIANS(ST_Y(ms.point)))))))"

// AuthorCapEdgeSQL is 1 for a post within AuthorCapMarginMiles of the edge of its author's cap,
// measured from the stored point, and 0 otherwise, including when the author has no cap (a NULL cap
// makes the comparison NULL, which the COALESCE turns into 0). Only these posts can be admitted by
// AuthorReachCapWhere and still be outside the cap when measured from the shown point. A reach query
// selects it alongside what it reads anyway. Placeholders: viewerLat, viewerLng, viewerLat. Needs the
// same `au` and `ms` as AuthorReachCapWhere. Most authors have no cap, so it checks that first, as
// AuthorReachCapWhere does, and those rows cost no distance.
const AuthorCapEdgeSQL = "CASE WHEN JSON_EXTRACT(au.settings, '$.myPostsMaxDistance') IS NULL " +
	"AND JSON_EXTRACT(au.settings, '$.browseMaxDistance') IS NULL THEN 0 ELSE " +
	"COALESCE(" + authorCapMiles + " - " + authorCapMarginSQL + " < " + postDistanceMiles + ", 0) END"

// OutsideShownCap reads the posts in edge, which a reach query marked with AuthorCapEdgeSQL, and
// returns those whose shown point is further from the viewer than their author's cap. It reads them
// by key, and runs no query at all when edge is empty.
func OutsideShownCap(db *gorm.DB, edge []uint64, viewerLat, viewerLng float64) map[uint64]bool {
	if len(edge) == 0 {
		return nil
	}
	var rows []struct {
		Msgid    uint64   `gorm:"column:msgid"`
		Fromuser uint64   `gorm:"column:fromuser"`
		Lat      float64  `gorm:"column:lat"`
		Lng      float64  `gorm:"column:lng"`
		Cap      *float64 `gorm:"column:cap"`
	}
	db.Table("messages_spatial ms").
		Joins("INNER JOIN messages m ON m.id = ms.msgid").
		Joins("INNER JOIN users au ON au.id = m.fromuser").
		Where("ms.msgid IN ?", edge).
		Select("ms.msgid AS msgid, m.fromuser AS fromuser, ST_Y(ms.point) AS lat, ST_X(ms.point) AS lng, " +
			authorCapMiles + " AS cap").
		Scan(&rows)

	out := map[uint64]bool{}
	for _, r := range rows {
		if r.Cap == nil {
			continue
		}
		lat, lng := ShownPoint(r.Fromuser, r.Lat, r.Lng)
		if Haversine(viewerLat, viewerLng, lat, lng) > *r.Cap {
			out[r.Msgid] = true
		}
	}
	return out
}

// EdgeListMaxBytes, when above 0, cuts the list of edge ids CountWithCapEdge reads, as MySQL does
// when the list is longer than group_concat_max_len (1024 bytes on live). Tests set it so that they
// need not create a hundred posts.
var EdgeListMaxBytes = 0

// CountWithCapEdge counts the rows q admits and lists those AuthorCapEdgeSQL marks, in one scan. q
// is a reach query with its joins and WHERE and no SELECT. The ids come back through GROUP_CONCAT,
// which MySQL cuts short without an error, so the query also adds up how long the list should be;
// when it is shorter, the edge ids are read again with the edge condition added.
func CountWithCapEdge(q *gorm.DB, viewerLat, viewerLng float64) (uint64, []uint64, error) {
	inner := q.Session(&gorm.Session{}).
		Select("ms.msgid AS id, "+AuthorCapEdgeSQL+" AS cap_edge", viewerLat, viewerLng, viewerLat)
	var r struct {
		N     uint64  `gorm:"column:n"`
		IDs   *string `gorm:"column:ids"`
		Bytes int     `gorm:"column:bytes"`
	}
	err := q.Session(&gorm.Session{NewDB: true}).
		Table("(?) AS t", inner).
		Select("COUNT(*) AS n, " +
			"GROUP_CONCAT(CASE WHEN t.cap_edge = 1 THEN t.id END) AS ids, " +
			"COALESCE(SUM(CASE WHEN t.cap_edge = 1 THEN CHAR_LENGTH(t.id) + 1 END), 0) AS bytes").
		Scan(&r).Error
	if err != nil || r.Bytes == 0 || r.IDs == nil {
		return r.N, nil, err
	}

	list := *r.IDs
	if EdgeListMaxBytes > 0 && len(list) > EdgeListMaxBytes {
		list = list[:EdgeListMaxBytes]
	}
	if len(list) == r.Bytes-1 {
		ids := make([]uint64, 0, strings.Count(list, ",")+1)
		complete := true
		for _, s := range strings.Split(list, ",") {
			id, perr := strconv.ParseUint(s, 10, 64)
			if perr != nil {
				complete = false
				break
			}
			ids = append(ids, id)
		}
		if complete {
			return r.N, ids, nil
		}
	}

	var ids []uint64
	err = q.Session(&gorm.Session{}).
		Where(AuthorCapEdgeSQL+" = 1", viewerLat, viewerLng, viewerLat).
		Pluck("ms.msgid", &ids).Error
	return r.N, ids, err
}
