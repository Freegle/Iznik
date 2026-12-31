package message

import (
	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/rippling"
	"github.com/freegle/iznik-server-go/user"
	"github.com/freegle/iznik-server-go/utils"
	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"
	"math"
	"sort"
	"strconv"
	"sync"
	"time"
)

// boundsLikesChunk bounds how many msgids go into a single messages_likes IN (...) lookup used
// to compute "unseen" for the spatial arm of Bounds(). A viewport-scale polygon only matches a
// handful of messages_spatial rows, but the no-location myGroupsBoundingBox fallback (unioning
// every group a member belongs to) can match most of the table, so this keeps that IN list - and
// the statement - short regardless of how large the match set gets.
const boundsLikesChunk = 1000

// chunkWindows splits ids into consecutive windows of at most size, preserving order. Pure and
// DB-free so it can be unit tested directly; size <= 0 is treated as "everything in one window"
// rather than looping forever.
func chunkWindows(ids []uint64, size int) [][]uint64 {
	if len(ids) == 0 {
		return nil
	}
	if size <= 0 {
		size = len(ids)
	}

	windows := make([][]uint64, 0, (len(ids)+size-1)/size)
	for start := 0; start < len(ids); start += size {
		end := start + size
		if end > len(ids) {
			end = len(ids)
		}
		windows = append(windows, ids[start:end])
	}
	return windows
}

// viewedMessageIDs returns the subset of ids that have a messages_likes row for (userid, type),
// batching the lookup in boundsLikesChunk-sized IN (...) queries. Only the existing `userid`
// secondary index on messages_likes is needed (InnoDB appends the clustering key
// (msgid,userid,type) to it, so this is a covering scan) - no new index required.
func viewedMessageIDs(db *gorm.DB, ids []uint64, userid uint64, likeType string) map[uint64]bool {
	viewed := make(map[uint64]bool, len(ids))

	for _, chunk := range chunkWindows(ids, boundsLikesChunk) {
		var chunkIDs []uint64
		db.Raw("SELECT msgid FROM messages_likes WHERE userid = ? AND type = ? AND msgid IN (?)",
			userid, likeType, chunk).Scan(&chunkIDs)

		for _, id := range chunkIDs {
			viewed[id] = true
		}
	}

	return viewed
}

// applyUnseen sets the Unseen flag on msgs to match the old LEFT JOIN's CASE semantics: unseen
// when there is no messages_likes row for (msgid, myid, type). viewed is nil/empty for an
// anonymous caller (myid == 0), which correctly makes every post unseen here too, since a nil map
// read is always false - exactly what the old LEFT JOIN produced, as its ON clause could never
// match userid = 0.
func applyUnseen(msgs []MessageSummary, viewed map[uint64]bool) {
	for ix := range msgs {
		msgs[ix].Unseen = !viewed[msgs[ix].ID]
	}
}

// ownMessageIDs returns the subset of ids the given user wrote, batched in the same
// chunk size as viewedMessageIDs. It reads only the messages table's own primary key and
// fromuser, so it is a cheap way to answer "which of these are mine" for a list we have
// already decided to return.
func ownMessageIDs(db *gorm.DB, ids []uint64, userid uint64) map[uint64]bool {
	own := make(map[uint64]bool, len(ids))

	for _, chunk := range chunkWindows(ids, boundsLikesChunk) {
		var chunkIDs []uint64
		db.Raw("SELECT id FROM messages WHERE fromuser = ? AND id IN (?)", userid, chunk).Scan(&chunkIDs)

		for _, id := range chunkIDs {
			own[id] = true
		}
	}

	return own
}

// whenVisibleRow is one answer from stampWhenVisible's batched lookup.
type whenVisibleRow struct {
	ID           uint64
	Posted       time.Time
	VisibleSince time.Time
}

// whenVisibleChunk is the IN-list size for the date lookup. Measured on production over the
// 54,343 posts a country-wide no-location in-bounds call returns: 1,000-id chunks took
// 2.6-4.0s in total, 10,000-id chunks 1.7s, and 20,000 flipped the plan and took 8s - so this
// is the sweet spot, not the likes lookup's boundsLikesChunk.
const whenVisibleChunk = 10000

// whenVisibleTTL is how long a post's two dates are remembered in-process. They move only on
// a repost (the daily autorepost batch) or an onward ripple, and every browse surface reads
// the same cache, so a few minutes' lag is invisible - while the country-wide in-bounds
// fallback, asked for the same tens of thousands of posts by member after member, stops
// paying ~1.7s of lookups per call. A var so tests can shorten it.
var whenVisibleTTL = 5 * time.Minute

// whenVisibleSweepAt bounds the cache: once it holds this many entries the next store sweeps
// out the expired ones. Live posts number ~60k, so this is hit only by churn.
const whenVisibleSweepAt = 200000

type whenVisibleEntry struct {
	row     whenVisibleRow
	expires time.Time
}

var (
	whenVisibleMu    sync.Mutex
	whenVisibleCache = map[uint64]whenVisibleEntry{}
)

// whenVisibleCached splits ids into the answers still valid in the cache at now and the ids
// that need a lookup. Pure, so the cache contract is unit-testable without a database.
func whenVisibleCached(ids []uint64, now time.Time) (hits map[uint64]whenVisibleRow, misses []uint64) {
	hits = make(map[uint64]whenVisibleRow, len(ids))
	whenVisibleMu.Lock()
	defer whenVisibleMu.Unlock()
	for _, id := range ids {
		if e, ok := whenVisibleCache[id]; ok && e.expires.After(now) {
			hits[id] = e.row
			continue
		}
		misses = append(misses, id)
	}
	return hits, misses
}

// whenVisibleStore remembers freshly looked-up rows until now+whenVisibleTTL, sweeping expired
// entries first when the cache has grown past whenVisibleSweepAt.
func whenVisibleStore(rows []whenVisibleRow, now time.Time) {
	whenVisibleMu.Lock()
	defer whenVisibleMu.Unlock()
	if len(whenVisibleCache) >= whenVisibleSweepAt {
		for id, e := range whenVisibleCache {
			if !e.expires.After(now) {
				delete(whenVisibleCache, id)
			}
		}
	}
	expires := now.Add(whenVisibleTTL)
	for _, r := range rows {
		whenVisibleCache[r.ID] = whenVisibleEntry{row: r, expires: expires}
	}
}

// stampWhenVisible fills Posted (when the post was written, messages.arrival) and VisibleSince
// (the oldest arrival across the groups the post is live on) on every summary - the two clocks
// the browse list needs: the client's "Newest posted" sort and each card's age badge both read
// VisibleSince, and the badge adds "first posted N days" from Posted (message.MessageSummary).
//
// This feed answered with neither, so a member who moved the map and sorted by Newest posted
// got the ripple-bumped spatial arrival as the order while the cards, re-rendered from the
// full message record, printed the group arrival - the same two-clock contradiction the reach
// feed fixed (Discourse 9844, 9808/801). The list locks its order at first paint, so the field
// has to be on the summary, not repaired later from the full record.
//
// Batched in boundsLikesChunk-sized IN (...) lookups, for the same reason viewedMessageIDs is:
// the no-location country-wide fallback can match most of messages_spatial, and a correlated
// subquery inside that SELECT would turn into one messages_groups probe per matched row.
func stampWhenVisible(db *gorm.DB, msgs []MessageSummary) {
	ids := make([]uint64, len(msgs))
	for ix, m := range msgs {
		ids[ix] = m.ID
	}

	when := whenVisible(db, ids)
	for ix := range msgs {
		if r, ok := when[msgs[ix].ID]; ok {
			msgs[ix].Posted = r.Posted
			msgs[ix].VisibleSince = r.VisibleSince
		}
	}
}

// whenVisible answers Posted and VisibleSince for each id: from the in-process cache where
// it can, and otherwise in whenVisibleChunk-sized batches. Shared by the in-bounds feed and
// search results, which both need the same two dates the browse card is built from.
func whenVisible(db *gorm.DB, ids []uint64) map[uint64]whenVisibleRow {
	now := time.Now()
	when, misses := whenVisibleCached(ids, now)
	for _, chunk := range chunkWindows(misses, whenVisibleChunk) {
		var rows []whenVisibleRow
		// Same expression as message.go's full-record select and message/groups.go, so every
		// surface the card is built from agrees. A post with no live group row dates from
		// its write time.
		db.Raw("SELECT m.id, m.arrival AS posted, "+
			"COALESCE(MIN(mg.arrival), m.arrival) AS visible_since "+
			"FROM messages m "+
			"LEFT JOIN messages_groups mg ON mg.msgid = m.id AND mg.deleted = 0 "+
			"WHERE m.id IN (?) GROUP BY m.id, m.arrival", chunk).Scan(&rows)
		for _, r := range rows {
			when[r.ID] = r
		}
		whenVisibleStore(rows, now)
	}
	return when
}

// shownArea is an area of the map, as it was asked for.
type shownArea struct{ swlat, swlng, nelat, nelng float64 }

func (a shownArea) contains(lat, lng float64) bool {
	return lat >= a.swlat && lat <= a.nelat && lng >= a.swlng && lng <= a.nelng
}

// blurSummaries replaces each location with its blurred point.
func blurSummaries(msgs []MessageSummary) {
	for ix, m := range msgs {
		// Protect anonymity of poster a bit.
		msgs[ix].Lat, msgs[ix].Lng = utils.ShownPoint(m.Fromuser, m.Lat, m.Lng)
	}
}

// keepShownInside keeps the posts whose blurred point is in the area. The locations are left as they are.
func keepShownInside(msgs []MessageSummary, area shownArea) []MessageSummary {
	kept := make([]MessageSummary, 0, len(msgs))
	for _, m := range msgs {
		if !area.contains(utils.ShownPoint(m.Fromuser, m.Lat, m.Lng)) {
			continue
		}
		kept = append(kept, m)
	}
	return kept
}

// anonymousBoundsMax is the most posts an area answers with for somebody who is not signed in when
// every place in boundsSlots is taken.
const anonymousBoundsMax = 10000

// boundsSlots is for reading a whole area for somebody who is not signed in. A view of London holds
// about 40,000 posts and takes a second or two, so only a few are read at once.
var boundsSlots = utils.NewSlots(4, time.Second)

// anonymousWant is how many posts to read for somebody who is not signed in, newest first: the limit
// they asked for, or 0 for the whole area. Call done once the answer is built.
func anonymousWant(limit uint64) (want uint64, done func()) {
	if limit > 0 && limit <= anonymousBoundsMax {
		return limit, func() {}
	}
	if release, ok := boundsSlots.Take(); ok {
		return 0, release
	}
	return anonymousBoundsMax, func() {}
}

func Bounds(c *fiber.Ctx) error {
	db := database.DBConn

	myid := user.WhoAmI(c)

	swlat, _ := utils.ParseFiniteFloat(c.Query("swlat"), 32)
	swlng, _ := utils.ParseFiniteFloat(c.Query("swlng"), 32)
	nelat, _ := utils.ParseFiniteFloat(c.Query("nelat"), 32)
	nelng, _ := utils.ParseFiniteFloat(c.Query("nelng"), 32)
	limit := c.Query("limit", "")
	limit64, _ := strconv.ParseUint(limit, 10, 64)

	msgs := []MessageSummary{}

	// The posts that belong in an area are the ones shown in it. Both queries below read a little more
	// than was asked for, and keepShownInside picks from that, so that the answer goes with the map.
	area := shownArea{math.Min(swlat, nelat), math.Min(swlng, nelng), math.Max(swlat, nelat), math.Max(swlng, nelng)}
	if area.swlat == area.nelat || area.swlng == area.nelng {
		// No area at all, which is also what a request with nothing in it asks for.
		return c.JSON(msgs)
	}
	swlat, swlng, nelat, nelng = area.swlat, area.swlng, area.nelat, area.nelng
	swlat, swlng, nelat, nelng = swlat-utils.BlurMarginLat, swlng-utils.BlurMarginLng, nelat+utils.BlurMarginLat, nelng+utils.BlurMarginLng

	// Groups used to be able to restrict visibility to viewers inside a moderator-drawn
	// postvisibility polygon. That's gone: how far a freegler sees is now their own choice,
	// via the distance slider and the rippling reach model, and a group can't override it.

	// The posts in the bounds that everyone can see: the spatial index, which the daily batch
	// prunes of expired posts.
	// NOT converted here (raw, keep-raw reason recorded in the manifest):
	// master removed the LEFT JOIN messages_likes + CASE this site used to
	// compute "unseen" inline - see the comment below this query for why
	// (it turned a wide, no-location bounding box into tens of thousands of
	// per-row lookups into the 86M-row messages_likes table; unseen is now
	// computed separately via viewedMessageIDs/applyUnseen). Re-merging a
	// GORM chain for the simplified form is plausible but was not attempted
	// here: this is a merge-conflict resolution, not a fresh conversion, and
	// this exact site was already flagged for spatial review once before
	// (see the site history this replaces). Left for a properly tested
	// re-conversion attempt rather than guessed at under a merge.
	//
	// Somebody who is not signed in has nothing unseen and no posts of their own, so an answer with a
	// limit is simply the newest posts, and only that many are read, with room for the ones
	// keepShownInside drops. In the rare case that room was not enough, the area is read again in
	// full, so the answer is the same either way.
	want := uint64(0)
	if myid == 0 {
		var done func()
		want, done = anonymousWant(limit64)
		defer done()
	}
	// rows is how many to read, newest first; 0 reads them all, still newest first when want is set,
	// because the answer is then cut to the newest want.
	readSpatial := func(rows uint64) []MessageSummary {
		found := []MessageSummary{}
		order := ""
		if want > 0 {
			order = " ORDER BY messages_spatial.arrival DESC, messages_spatial.msgid DESC"
		}
		if rows > 0 {
			order += " LIMIT " + strconv.FormatUint(rows, 10)
		}
		// keep-raw: the existing spatial query, only moved into this function; see the note above.
		db.Raw(""+
			"SELECT ST_Y(point) AS lat, "+
			"ST_X(point) AS lng, "+
			"messages_spatial.msgid AS id, "+
			"messages_spatial.successful, "+
			"messages_spatial.promised, "+
			"messages_spatial.groupid, "+
			"messages_spatial.msgtype AS type, "+
			"messages_spatial.arrival, "+
			"messages.fromuser "+
			"FROM messages_spatial "+
			"INNER JOIN messages ON messages.id = messages_spatial.msgid "+
			// The groups join no longer filters on visibility, but is kept so that a post whose
			// group has been deleted doesn't show up.
			"INNER JOIN `groups` ON groups.id = messages_spatial.groupid "+
			"WHERE ST_Contains(ST_SRID(POLYGON(LINESTRING(POINT(?, ?), POINT(?, ?), POINT(?, ?), POINT(?, ?), POINT(?, ?))), ?), point) "+
			// A post is not live until its reach exists - see rippling.ReachPendingFilter.
			// It exempts the viewer's own posts, as does the own-posts arm below.
			"AND "+rippling.ReachPendingFilter("messages_spatial.msgid", myid)+order,
			swlng, swlat,
			swlng, nelat,
			nelng, nelat,
			nelng, swlat,
			swlng, swlat,
			utils.SRID,
		).Scan(&found)
		return found
	}
	if want > 0 {
		read := want + want/2 + 100
		found := readSpatial(read)
		msgs = keepShownInside(found, area)
		if uint64(len(found)) == read && uint64(len(msgs)) < want {
			msgs = keepShownInside(readSpatial(0), area)
		}
		if uint64(len(msgs)) > want {
			// Already newest first, which is the order the sort below keeps for them.
			msgs = msgs[:want]
		}
	} else {
		msgs = keepShownInside(readSpatial(0), area)
	}

	// unseen used to come from a LEFT JOIN against messages_likes on every matched
	// messages_spatial row. For a viewport-scale polygon that's a handful of rows and is cheap,
	// but the no-location myGroupsBoundingBox fallback can send a polygon spanning most of the
	// member's country, which matched most of messages_spatial and turned into tens of thousands
	// of per-row point lookups into the 86M-row messages_likes table on every call. Computing it
	// here instead, via one batched lookup scoped to just the ids this call matched, keeps the
	// same result without that fan-out.
	var viewed map[uint64]bool
	if myid != 0 {
		ids := make([]uint64, len(msgs))
		for ix, m := range msgs {
			ids[ix] = m.ID
		}
		viewed = viewedMessageIDs(db, ids, myid, utils.MESSAGE_LIKES_VIEW)
	}
	applyUnseen(msgs, viewed)

	// We also want to include our own messages, so that it is less obvious if a message is delayed for approval and
	// hasn't made it into messages_spatial yet. This arm queries the messages table directly, so it bypasses the
	// spatial-index pruning above; we therefore apply the same age-based expiry the My Posts endpoint uses so an
	// aged-out own post drops off browse at the same time it drops off My Posts (rather than lingering here within
	// the 90-day window until the daily batch inserts an outcome row).
	start := time.Now().AddDate(0, 0, -utils.OPEN_AGE).Format("2006-01-02")

	ownMsgs := []MessageSummary{}
	// Bind
	// order mirrors clause build order: Select's own two binds (the IN list),
	// then the bound messages_likes Joins ON clause, then Where.
	db.Table("messages").
		Select("messages.lat, messages.lng, messages.id, messages.fromuser, "+
			"ANY_VALUE(CASE WHEN messages_outcomes.outcome IN (?, ?) THEN 1 ELSE 0 END) AS successful, "+
			PromisedSQL("messages.id", "messages.availablenow")+" AS promised, "+
			"MIN(messages_groups.groupid) AS groupid, "+
			"messages.type,"+
			"MAX(messages_groups.arrival) AS arrival, "+
			"ANY_VALUE(CASE WHEN messages_likes.msgid IS NULL THEN 1 ELSE 0 END) AS unseen",
			utils.OUTCOME_TAKEN, utils.OUTCOME_RECEIVED).
		Joins("INNER JOIN messages_groups ON messages_groups.msgid = messages.id").
		Joins("INNER JOIN `groups` ON groups.id = messages_groups.groupid").
		Joins("LEFT JOIN messages_outcomes ON messages_outcomes.msgid = messages.id").
		Joins("LEFT JOIN messages_likes ON messages_likes.msgid = messages.id AND messages_likes.userid = ? AND messages_likes.type = ?", myid, utils.MESSAGE_LIKES_VIEW).
		Where("fromuser = ? AND messages_groups.arrival >= ? AND "+
			"ST_Contains(ST_SRID(POLYGON(LINESTRING(POINT(?, ?), POINT(?, ?), POINT(?, ?), POINT(?, ?), POINT(?, ?))), ?), ST_SRID(POINT(messages.lng, messages.lat), ?)) "+
			"AND messages_outcomes.id IS NULL "+
			// Withdrawn while Pending: deleted group row, no outcome (Discourse 10216/2).
			"AND messages_groups.deleted = 0",
			myid, start, swlng, swlat, swlng, nelat, nelng, nelat, nelng, swlat, swlng, swlat, utils.SRID, utils.SRID).
		Group("messages.id").
		Scan(&ownMsgs)
	ownMsgs = keepShownInside(ownMsgs, area)

	// Drop own posts that have aged out, and note their ids so they don't linger via the spatial arm
	// either (before the daily batch has pruned their spatial row).
	activeOwn := filterExpiredMessages(db, ownMsgs)
	activeOwnIDs := make(map[uint64]bool, len(activeOwn))
	for _, m := range activeOwn {
		activeOwnIDs[m.ID] = true
	}
	expiredOwn := make(map[uint64]bool)
	for _, m := range ownMsgs {
		if !activeOwnIDs[m.ID] {
			expiredOwn[m.ID] = true
		}
	}

	merged := make([]MessageSummary, 0, len(msgs)+len(activeOwn))
	seen := make(map[uint64]bool, len(msgs)+len(activeOwn))
	for _, m := range msgs {
		if expiredOwn[m.ID] || seen[m.ID] {
			continue
		}
		seen[m.ID] = true
		merged = append(merged, m)
	}
	for _, m := range activeOwn {
		if seen[m.ID] {
			continue
		}
		seen[m.ID] = true
		merged = append(merged, m)
	}
	msgs = merged

	// Flag the viewer's own posts, as the other browse feeds do (message.Groups,
	// isochrone.Messages): the client pins them above the feed, and this endpoint is what
	// browse switches to the moment the member moves the map - so without this a member's
	// own post was pinned until they panned, then vanished into the list.
	//
	// Asked as its own batched lookup over the ids we are actually returning, rather than
	// taken from the own arm above: that arm carries its own bounds test, OPEN_AGE window and
	// outcome filter, so an own post that reached this list via the SPATIAL arm alone would
	// not be in it and would go unflagged. Authorship is not a property of which arm found
	// the post.
	if myid != 0 {
		ids := make([]uint64, len(msgs))
		for ix, m := range msgs {
			ids[ix] = m.ID
		}
		own := ownMessageIDs(db, ids, myid)
		for ix := range msgs {
			if own[msgs[ix].ID] {
				msgs[ix].Mine = true
			}
		}
	}

	// Order to match the old combined SQL: unseen first, then most-recent arrival, then highest id.
	sort.SliceStable(msgs, func(i, j int) bool {
		if msgs[i].Unseen != msgs[j].Unseen {
			return msgs[i].Unseen
		}
		if !msgs[i].Arrival.Equal(msgs[j].Arrival) {
			return msgs[i].Arrival.After(msgs[j].Arrival)
		}
		return msgs[i].ID > msgs[j].ID
	})

	if limit64 > 0 && uint64(len(msgs)) > limit64 {
		msgs = msgs[:limit64]
	}

	// Date every summary the way the card will (see stampWhenVisible) - after the cut, since
	// the order above does not read these dates and only what is returned needs them.
	if len(msgs) > 0 {
		stampWhenVisible(db, msgs)
	}

	blurSummaries(msgs)

	return c.JSON(msgs)
}
