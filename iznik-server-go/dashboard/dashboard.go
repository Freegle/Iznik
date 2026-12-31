package dashboard

import (
	"context"
	json2 "encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/freegle/iznik-server-go/auth"
	"github.com/freegle/iznik-server-go/database"
	sentrylogpackage "github.com/freegle/iznik-server-go/sentrylog"
	"github.com/freegle/iznik-server-go/user"
	"github.com/freegle/iznik-server-go/utils"
	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"
)

// GetDashboard handles GET /dashboard with component-based or legacy response.
//
// @Summary Get dashboard data
// @Description Returns dashboard components for moderator/user dashboards
// @Tags dashboard
// @Produce json
// @Param components query string false "Comma-separated component names"
// @Param group query integer false "Group ID"
// @Param systemwide query boolean false "System-wide data"
// @Param allgroups query boolean false "All moderator groups"
// @Param start query string false "Start date (default: 30 days ago)"
// @Param end query string false "End date (default: today)"
// @Success 200 {object} map[string]interface{}
// @Router /api/dashboard [get]
func GetDashboard(c *fiber.Ctx) error {
	myid := user.WhoAmI(c)
	db := database.DBConn

	// Heatmap: return location data for recent successful messages.
	if c.Query("heatmap") == "true" || c.Query("heatmap") == "1" {
		type HeatmapPoint struct {
			Lat   float64 `json:"lat"`
			Lng   float64 `json:"lng"`
			Count int     `json:"count"`
		}

		// Aggregate successful posts into ~1km cells (2 dp ≈ 1.1km) and return a count
		// per cell. The client weights the heatmap by `count` (log-scaled), so every
		// point MUST carry one - returning raw points with no count left the client's
		// weighting NaN and the map blank. Rounding also blurs exact locations (the page
		// states locations are approximate for privacy) and shrinks the payload.
		var points []HeatmapPoint
		db.Table("messages_spatial").
			Select("ROUND(ST_Y(point), 2) AS lat, ROUND(ST_X(point), 2) AS lng, COUNT(*) AS count").
			Where("arrival > DATE_SUB(NOW(), INTERVAL 31 DAY) AND successful = 1").
			Group("ROUND(ST_Y(point), 2), ROUND(ST_X(point), 2)").
			Scan(&points)

		if points == nil {
			points = make([]HeatmapPoint, 0)
		}

		return c.JSON(fiber.Map{
			"ret":     0,
			"status":  "Success",
			"heatmap": points,
		})
	}

	// Parse date range.
	// The end date is bumped by one day so that SQL "<= endQ" includes the
	// entire final day.
	startStr := c.Query("start", "30 days ago")
	endStr := c.Query("end", "today")
	startDate := parseRelativeDate(startStr)
	endDate := parseRelativeDate(endStr).AddDate(0, 0, 1)

	// Determine group scope.
	groupID := c.QueryInt("group", 0)
	systemwide := c.Query("systemwide") == "true" || c.Query("systemwide") == "1"
	allgroups := c.Query("allgroups") == "true" || c.Query("allgroups") == "1"

	groupIDs := resolveGroupIDs(myid, uint64(groupID), systemwide, allgroups)

	// Asking for one community and for everything at once is a contradiction, and
	// resolveGroupIDs settles it by taking the community. Settle it the same way here, so
	// the components that branch on this agree with the groups they were handed. Left as
	// it was, group=5&systemwide=true would work out the figures for the whole network
	// and then file them under community 5.
	if groupID > 0 {
		systemwide = false
	}

	// Check if user is a moderator (for mod-only components). Support and Admin look at
	// communities they do not moderate.
	isMod := false
	if myid > 0 && len(groupIDs) > 0 {
		var modCount int64
		db.Table("memberships").Where("userid = ? AND role IN (?, ?) AND groupid IN ?",
			myid, utils.ROLE_MODERATOR, utils.ROLE_OWNER, groupIDs).Count(&modCount)
		isMod = modCount > 0 || auth.IsAdminOrSupport(myid)
	}

	// Anyone else asking about the whole network gets at most publicMaxRangeYears. One community
	// is not cut: its figures are few, and the authority page prints the dates the visitor picked
	// beside the total.
	if !isMod && groupID == 0 {
		startDate = clampPublicStart(startDate, endDate)
	}
	startQ := startDate.Format("2006-01-02")
	endQ := endDate.Format("2006-01-02")

	// Component-based (new style).
	// Accept both "components=X,Y" and "components[]=X&components[]=Y" query styles.
	components := c.Query("components", "")
	if components == "" {
		args := c.Context().QueryArgs()
		vals := args.PeekMulti("components[]")
		if len(vals) > 0 {
			parts := make([]string, len(vals))
			for i, v := range vals {
				parts[i] = string(v)
			}
			components = strings.Join(parts, ",")
		}
	}
	if components != "" {
		// Each component is worked out once, however often it is asked for.
		var wanted []string
		seen := map[string]bool{}
		for _, comp := range strings.Split(components, ",") {
			comp = strings.TrimSpace(comp)
			if comp == "" || seen[comp] {
				continue
			}
			seen[comp] = true
			wanted = append(wanted, comp)
		}
		if len(wanted) > maxComponents {
			return fiber.NewError(fiber.StatusBadRequest, fmt.Sprintf("At most %d components", maxComponents))
		}

		result := make(map[string]interface{})
		deadline := time.Now().Add(publicRequestWait)
		for _, comp := range wanted {
			// What is not ready in time carries on and is cached, so asking again gets it.
			wait := componentWait
			if !isMod {
				wait = time.Until(deadline)
			}
			answer := getComponent(comp, groupIDs, startQ, endQ, systemwide, isMod, wait)
			if answer == componentBusy {
				// Say so, rather than send empty figures that look like a quiet month. The
				// website asks again by itself.
				c.Set(fiber.HeaderRetryAfter, "10")
				return fiber.NewError(fiber.StatusServiceUnavailable, "Too many people are asking for statistics at once. Please try again.")
			}
			result[comp] = answer
		}
		return c.JSON(fiber.Map{
			"ret":        0,
			"status":     "Success",
			"components": result,
			"start":      startStr,
			"end":        endStr,
		})
	}

	// Legacy style - return basic dashboard.
	dashboard := make(map[string]interface{})
	dashboard["newmembers"] = 0
	dashboard["newmessages"] = 0

	// These counts are for moderators. Anyone else gets the same shape with zeros.
	if isMod && len(groupIDs) > 0 {
		// Bounded rewrite of a single COUNT(DISTINCT messages.id) JOIN messages_groups
		// statement (70-81s over a year-plus range, caught live on db3): windowed
		// messages_groups walk, then batched primary-key existence counts. This legacy count
		// has no messages.arrival condition - the INNER JOIN only required the messages row
		// to exist - so the batched count is unfiltered.
		ctx, cancel := dashboardContext(dashboardDeadline, "legacy_counts", len(groupIDs), startQ, endQ)
		defer cancel()
		bdb := db.WithContext(ctx)
		var msgCount int64
		if ids, ok := scopedMessageIDs(bdb, groupIDs, startQ, endQ); ok {
			if n, ok := countMessagesByID(bdb, ids, "", "", false); ok {
				msgCount = n
			}
		}
		dashboard["newmessages"] = msgCount

		var memCount int64
		// Converted together with its
		// identical sibling in getRecentCounts below: leaving one of two
		// textually identical statements raw is the configuration that
		// renumbers the survivor's site ID (ratchet gate h).
		db.Table("memberships").Where("groupid IN ? AND added >= ? AND added <= ?",
			groupIDs, startQ, endQ).Count(&memCount)
		dashboard["newmembers"] = memCount
	}

	return c.JSON(fiber.Map{
		"ret":       0,
		"status":    "Success",
		"dashboard": dashboard,
		"start":     startStr,
		"end":       endStr,
	})
}

// getComponent is one component's answer: nil when the caller may not have it, componentBusy when a
// visitor's could not be ready within wait.
func getComponent(comp string, groupIDs []uint64, startQ, endQ string, systemwide, isMod bool, wait time.Duration) interface{} {
	// The moderator checks stay OUTSIDE the cache below: a non-moderator must never reach
	// a cached moderator-only answer, and returning before compute is set guarantees it.
	var compute func() interface{}

	switch comp {
	case "RecentCounts":
		if !isMod {
			return nil
		}
		compute = func() interface{} { return getRecentCounts(groupIDs, startQ, endQ) }
	case "PopularPosts":
		if !isMod {
			return nil
		}
		compute = func() interface{} { return getPopularPosts(groupIDs, startQ, endQ, systemwide) }
	case "UsersPosting":
		if !isMod {
			return nil
		}
		compute = func() interface{} { return getUsersPosting(groupIDs, startQ, endQ) }
	case "UsersReplying":
		if !isMod {
			return nil
		}
		compute = func() interface{} { return getUsersReplying(groupIDs, startQ, endQ) }
	case "ModeratorsActive":
		if !isMod {
			return nil
		}
		compute = func() interface{} { return getModeratorsActive(groupIDs) }
	case "MessageBreakdown":
		compute = func() interface{} { return getMessageBreakdown(groupIDs, startQ, endQ) }
	case "Activity", "Replies", "ApprovedMessageCount",
		"Weight", "Outcomes", "ActiveUsers", "ApprovedMemberCount":
		// ApprovedMemberCount (community member counts) is public — group size is
		// not sensitive and the Authority stats page shows it to everyone. Only
		// ActiveUsers remains moderator-only.
		modOnly := comp == "ActiveUsers"
		if modOnly && !isMod {
			return nil
		}
		compute = func() interface{} { return getStatsTimeSeries(comp, groupIDs, startQ, endQ) }
	case "Donations":
		if !isMod {
			return nil
		}
		compute = func() interface{} { return getDonations(groupIDs, startQ, endQ, systemwide) }
	case "Happiness":
		if !isMod {
			return nil
		}
		compute = func() interface{} { return getHappiness(groupIDs, startQ, endQ, systemwide) }
	case "DiscourseTopics":
		if !isMod {
			return nil
		}
		compute = func() interface{} { return getDiscourseTopics() }
	}

	if compute == nil {
		return nil
	}

	if componentHook != nil {
		componentHook(comp)
	}

	key := componentCacheKey(comp, groupIDs, startQ, endQ, systemwide)
	ttl := componentTTL(comp, rangeDaysBetween(startQ, endQ))

	// The public components are open to anyone, so for callers who are not
	// moderators only a few run at once. They share answers with each other and not
	// with moderators, who would otherwise wait for a visitor's turn to come round.
	if !isMod && publicComponents[comp] {
		if wait <= 0 {
			return componentBusy
		}
		answer := cachedComponentWithin("public|"+key, ttl, wait, func() interface{} {
			release, ok := acquireSlot(publicComponentSlots, publicSlotWait)
			if !ok {
				return componentBusy
			}
			defer release()
			return compute()
		})
		if answer == nil {
			// These always have an answer, if only an empty list, so nil means we stopped waiting.
			return componentBusy
		}
		return answer
	}

	if ttl <= 0 {
		return compute()
	}
	return cachedComponentWithin(key, ttl, wait, compute)
}

// maxComponents is the most components one request may ask for. ModTools asks
// for about ten at once.
const maxComponents = 20

// publicMaxRangeYears is the longest range over the whole network for a caller who
// is not a moderator. The public stats page asks for a year.
const publicMaxRangeYears = 5

// publicComponents are the components the public stats pages use. Anything else
// is for moderators.
var publicComponents = map[string]bool{
	"Activity":             true,
	"Replies":              true,
	"ApprovedMessageCount": true,
	"MessageBreakdown":     true,
	"Weight":               true,
	"Outcomes":             true,
	"ApprovedMemberCount":  true,
}

// publicComponentSlots limits how many public components run at once for
// callers who are not moderators, per process.
var publicComponentSlots = make(chan struct{}, 4)

// publicSlotWait is how long a visitor's request waits for a turn. The website asks again by itself
// after a 503, so a short wait is better than holding the request past the load balancer's 50s.
var publicSlotWait = 10 * time.Second

// publicRequestWait is how long all of a visitor's components together may take. It is one component's
// wait, which is under the load balancer's 50s.
var publicRequestWait = componentWait

// SetPublicRequestWaitForTest changes publicRequestWait and returns a function that puts it back.
func SetPublicRequestWaitForTest(wait time.Duration) (restore func()) {
	before := publicRequestWait
	publicRequestWait = wait
	return func() { publicRequestWait = before }
}

// HoldPublicSlotsForTest takes every public slot and makes callers give up after wait, until the
// returned function is called.
func HoldPublicSlotsForTest(wait time.Duration) (letGo func()) {
	before := publicSlotWait
	publicSlotWait = wait
	for i := 0; i < cap(publicComponentSlots); i++ {
		publicComponentSlots <- struct{}{}
	}
	return func() {
		for i := 0; i < cap(publicComponentSlots); i++ {
			<-publicComponentSlots
		}
		publicSlotWait = before
	}
}

// componentHook, when set, is called each time a component is worked out. For tests.
var componentHook func(comp string)

// SetComponentHookForTest sets componentHook and returns a function that clears it.
func SetComponentHookForTest(hook func(comp string)) func() {
	componentHook = hook
	return func() { componentHook = nil }
}

// clampPublicStart moves start forward so that the range to end is at most
// publicMaxRangeYears.
func clampPublicStart(start, end time.Time) time.Time {
	earliest := end.AddDate(-publicMaxRangeYears, 0, 0)
	if start.Before(earliest) {
		return earliest
	}
	return start
}

// rangeDaysBetween is how many days the requested dashboard range spans, used only to pick
// a cache TTL. Unparseable dates return 0, which lands on the shorter TTL - the safe side.
func rangeDaysBetween(startQ, endQ string) int {
	start, err := time.Parse("2006-01-02", startQ)
	if err != nil {
		return 0
	}
	end, err := time.Parse("2006-01-02", endQ)
	if err != nil {
		return 0
	}
	days := int(end.Sub(start).Hours() / 24)
	if days < 0 {
		return 0
	}
	return days
}

func getRecentCounts(groupIDs []uint64, startQ, endQ string) map[string]int64 {
	db := database.DBConn
	result := map[string]int64{"newmembers": 0, "newmessages": 0}
	if len(groupIDs) == 0 {
		return result
	}

	// Bounded rewrite of a single COUNT(DISTINCT messages.id) JOIN messages_groups statement,
	// which over a systemwide/year-plus range scanned for 70-81s (caught live on db3): walk the
	// range in bounded windows, then count the matching messages in batched primary-key lookups.
	// The DISTINCT is preserved by scopedMessageIDs' dedup.
	var newmessages, newmembers int64
	ctx, cancel := dashboardContext(dashboardDeadline, "recent_counts", len(groupIDs), startQ, endQ)
	defer cancel()
	bdb := db.WithContext(ctx)
	if ids, ok := scopedMessageIDs(bdb, groupIDs, startQ, endQ); ok {
		if n, ok := countMessagesByID(bdb, ids, startQ, endQ, true); ok {
			newmessages = n
		}
	}

	// Identical sibling of
	// 770ce1ca6e09 above in GetDashboard; converted together (ratchet gate h).
	db.Table("memberships").Where("groupid IN ? AND added >= ? AND added <= ?",
		groupIDs, startQ, endQ).Count(&newmembers)

	result["newmessages"] = newmessages
	result["newmembers"] = newmembers

	return result
}

// getUsersPosting is the bounded rewrite of what was a single
// "COUNT(*) ... WHERE id IN (SELECT msgid FROM messages_groups ...) GROUP BY fromuser" statement:
// over a systemwide/year-plus range that one statement scanned a large fraction of the 9.4M-row
// messages_groups table for 70-81s (caught live on db3, several stacked concurrently). It now
// walks the range in bounded windows (scopedMessageIDs) and folds per-batch GROUP BY fromuser
// counts in application code. The IN-subquery deduplicated msgids, so scopedMessageIDs'
// DISTINCT set preserves the old counts for crossposted messages: each post counts once.
func getUsersPosting(groupIDs []uint64, startQ, endQ string) []map[string]interface{} {
	if len(groupIDs) == 0 {
		return []map[string]interface{}{}
	}
	ctx, cancel := dashboardContext(dashboardDeadline, "users_posting", len(groupIDs), startQ, endQ)
	defer cancel()
	db := database.DBConn.WithContext(ctx)

	ids, ok := scopedMessageIDs(db, groupIDs, startQ, endQ)
	if !ok || len(ids) == 0 {
		return []map[string]interface{}{}
	}

	type UserCount struct {
		Count    int
		Fromuser uint64
	}

	totals := make(map[uint64]int)
	for _, batch := range chunkUint64s(ids, dashboardBatch) {
		var rows []UserCount
		if err := db.Table("messages").
			Select("COUNT(*) AS count, messages.fromuser").
			Where("id IN ? AND messages.arrival >= ? AND messages.arrival <= ?", batch, startQ, endQ).
			Group("messages.fromuser").
			Scan(&rows).Error; err != nil {
			// All-or-nothing, matching the replaced single statement's fail-empty behaviour.
			return []map[string]interface{}{}
		}
		for _, r := range rows {
			totals[r.Fromuser] += r.Count
		}
	}

	users := topUserCounts(totals, 5)

	result := make([]map[string]interface{}, len(users))
	for i, u := range users {
		var displayname string
		db.Table("users").Select("COALESCE(fullname, firstname, lastname, 'Unknown')").Where("id = ?", u.Userid).Scan(&displayname)
		result[i] = map[string]interface{}{
			"id":          u.Userid,
			"displayname": displayname,
			"posts":       u.Count,
		}
	}
	return result
}

// dashboardWindowDays bounds each messages_groups arrival-range scan in the chunked dashboard
// walkers (getUsersReplying, getUsersPosting, the newmessages counts) to at most a week of rows,
// regardless of how wide the dashboard's overall date range is (Admins can pick "systemwide"
// across ~442 groups, or a custom range back to 2015) - keeps every individual statement a cheap
// seek on the existing `arrival` index instead of one scan across a large fraction of the
// 9.4M-row table. Caught live 2026-08-11: the then-unbounded getUsersPosting/newmessages
// statements ran 70-81s each over a one-year range and stacked concurrently (the API gateway
// times out at 50s, so clients retried on top), pinning db3.
const dashboardWindowDays = 7

// dashboardBatch bounds each IN (...) lookup that follows a window walk (chat_messages by
// refmsgid, messages by id) so the statement stays a bounded set of keyed index lookups rather
// than growing with the number of messages the date range/group scope matched.
const dashboardBatch = 1500

// dashboardDeadline bounds each whole chunked walk. The fiber request context can't be used
// for this (fasthttp only cancels it on server shutdown), so without an explicit deadline an
// abandoned systemwide/wide-range request would keep stepping through every remaining window.
//
// It sits below the load balancer's 50s timeout ON PURPOSE. At the old 60s the two limits
// were the wrong way round: the gateway gave up first, so a systemwide-year UsersReplying
// (observed hitting the ceiling three times in one night) burned the full minute on db3 and
// then delivered its answer to nobody, while the client - having seen a timeout, not an
// answer - retried onto the same node. Finishing inside the gateway's window means the
// caller always gets a reply, even an empty one, and stops retrying.
const dashboardDeadline = 40 * time.Second

// usersReplyingDeadline is longer than a request waits (componentWait), on purpose. A
// systemwide year of UsersReplying is 2.65 million messages_groups rows naming 630,000 posts
// whose replies have to be counted: timed in parts on production in November 2026 at about
// 65s on the read node (14s for the window scan, about 50s for 420 reply batches), and slower
// on the busier node apiv2 reads from, so at the 40s deadline it was
// cut off every time, never finished, was never cached, and the widget was always empty
// (Sentry GO-88). Allowed this long it finishes in the background after the first request
// stops waiting, and is served from the 30-minute cache from then on. Single-flight in the
// cache means reloads join that one computation rather than starting more.
const usersReplyingDeadline = 3 * time.Minute

// usersReplyingSlots limits how many UsersReplying computations run at once, per process.
var usersReplyingSlots = make(chan struct{}, 2)

// acquireSlot takes one of slots, waiting at most wait. ok is false if none came free; the
// caller then does not run.
func acquireSlot(slots chan struct{}, wait time.Duration) (release func(), ok bool) {
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case slots <- struct{}{}:
		return func() { <-slots }, true
	case <-timer.C:
		return func() {}, false
	}
}

// arrivalWindow is one bounded sub-range of a dashboard date range, as produced by
// arrivalWindows: scan it as [Start, End) normally, or [Start, End] when LastInclusive - the
// final window keeps the replaced single statements' "arrival <= endQ" semantics (endQ is the
// requested end date plus one day, per GetDashboard's parsing).
type arrivalWindow struct {
	Start         string
	End           string
	LastInclusive bool
}

// arrivalWindows splits [startQ, endQ] into dashboardWindowDays-day windows. Interior windows
// use a strict "<" upper bound equal to the next window's lower bound so no arrival can be
// double-counted across windows. Returns nil for unparseable dates - callers then return
// empty/zero, like the single statements they replaced did on error.
func arrivalWindows(startQ, endQ string) []arrivalWindow {
	start, err := time.Parse("2006-01-02", startQ)
	if err != nil {
		return nil
	}
	end, err := time.Parse("2006-01-02", endQ)
	if err != nil {
		return nil
	}

	var windows []arrivalWindow
	for winStart := start; winStart.Before(end); winStart = winStart.AddDate(0, 0, dashboardWindowDays) {
		winEnd := winStart.AddDate(0, 0, dashboardWindowDays)
		last := !winEnd.Before(end)
		if last {
			winEnd = end
		}
		windows = append(windows, arrivalWindow{
			Start:         winStart.Format("2006-01-02"),
			End:           winEnd.Format("2006-01-02"),
			LastInclusive: last,
		})
	}
	return windows
}

// scopedMessageIDs walks [startQ, endQ] in bounded windows and returns the DISTINCT msgids whose
// messages_groups arrival falls in range for the selected groups - the bounded replacement for
// "IN (SELECT msgid FROM messages_groups WHERE arrival ... AND groupid IN ...)" and for the
// mg-join side of the replaced COUNT(DISTINCT messages.id) statements. ok=false if any window's
// query failed (callers then fail empty/zero, matching the replaced statements' error
// behaviour).
func scopedMessageIDs(db *gorm.DB, groupIDs []uint64, startQ, endQ string) ([]uint64, bool) {
	seen := make(map[uint64]struct{})
	ids := []uint64{}

	for _, w := range arrivalWindows(startQ, endQ) {
		var msgids []uint64
		q := db.Table("messages_groups").Select("msgid")
		if w.LastInclusive {
			q = q.Where("arrival >= ? AND arrival <= ? AND groupid IN ?", w.Start, w.End, groupIDs)
		} else {
			q = q.Where("arrival >= ? AND arrival < ? AND groupid IN ?", w.Start, w.End, groupIDs)
		}
		if err := q.Scan(&msgids).Error; err != nil {
			return nil, false
		}
		for _, id := range msgids {
			if _, dup := seen[id]; !dup {
				seen[id] = struct{}{}
				ids = append(ids, id)
			}
		}
	}
	return ids, true
}

// countMessagesByID batches ids into dashboardBatch-sized primary-key lookups on messages and
// returns how many exist, optionally also requiring messages.arrival within [startQ, endQ] -
// the two shapes the replaced COUNT(DISTINCT messages.id) statements needed (the legacy
// dashboard count has no messages.arrival condition; getRecentCounts does). ok=false on error.
func countMessagesByID(db *gorm.DB, ids []uint64, startQ, endQ string, arrivalFiltered bool) (int64, bool) {
	var total int64
	for _, batch := range chunkUint64s(ids, dashboardBatch) {
		var n int64
		q := db.Table("messages").Select("COUNT(*)")
		if arrivalFiltered {
			q = q.Where("id IN ? AND arrival >= ? AND arrival <= ?", batch, startQ, endQ)
		} else {
			q = q.Where("id IN ?", batch)
		}
		if err := q.Scan(&n).Error; err != nil {
			return 0, false
		}
		total += n
	}
	return total, true
}

func getUsersReplying(groupIDs []uint64, startQ, endQ string) []map[string]interface{} {
	if len(groupIDs) == 0 {
		return []map[string]interface{}{}
	}
	// At most usersReplyingSlots of these run at once, whatever the scope: each can now run for
	// minutes after its request has gone, so without a limit a moderator changing the date
	// range, or several with different groups, would stack them on the database.
	release, ok := acquireSlot(usersReplyingSlots, componentWait)
	if !ok {
		return []map[string]interface{}{}
	}
	defer release()

	ctx, cancel := dashboardContext(usersReplyingDeadline, "users_replying", len(groupIDs), startQ, endQ)
	defer cancel()
	db := database.DBConn.WithContext(ctx)

	// Each reply counts once, however many of the selected communities its post reached, as
	// UsersPosting counts each post once. Rippling puts a post on several communities, and
	// counting a reply once per community made the figures about seven times too big across
	// all communities (#2104).
	ids, ok := scopedMessageIDs(db, groupIDs, startQ, endQ)
	if !ok || len(ids) == 0 {
		return []map[string]interface{}{}
	}

	totals, ok := repliesByUser(db, ids)
	if !ok {
		return []map[string]interface{}{}
	}
	users := topUserCounts(totals, 5)

	result := make([]map[string]interface{}, len(users))
	for i, u := range users {
		var displayname string
		db.Table("users").Select("COALESCE(fullname, firstname, lastname, 'Unknown')").Where("id = ?", u.Userid).Scan(&displayname)
		result[i] = map[string]interface{}{
			"id":          u.Userid,
			"displayname": displayname,
			"replies":     u.Count,
		}
	}
	return result
}

// repliesByUser counts the replies (Interested chat messages) to the posts in msgids, per
// replier, in dashboardBatch-sized IN (...) lookups on the refmsgid index, so no statement grows
// with the scope. A reply names one post and msgids holds each post once, so no reply is counted
// twice. ok is false if any lookup failed: all or nothing, so a widget is never short of a batch.
func repliesByUser(db *gorm.DB, msgids []uint64) (map[uint64]int, bool) {
	type userReplies struct {
		Userid uint64
		Count  int
	}

	totals := make(map[uint64]int)
	for _, batch := range chunkUint64s(msgids, dashboardBatch) {
		var rows []userReplies
		if err := db.Table("chat_messages").
			Select("userid, COUNT(*) AS count").
			Where("refmsgid IN ? AND type = ?", batch, utils.CHAT_MESSAGE_INTERESTED).
			Group("userid").
			Scan(&rows).Error; err != nil {
			return nil, false
		}
		for _, r := range rows {
			totals[r.Userid] += r.Count
		}
	}
	return totals, true
}

// chunkUint64s splits ids into consecutive batches of at most size, preserving order. Pure and
// DB-free so it can be unit tested directly; size <= 0 is treated as "everything in one batch"
// rather than looping forever.
func chunkUint64s(ids []uint64, size int) [][]uint64 {
	if len(ids) == 0 {
		return nil
	}
	if size <= 0 {
		size = len(ids)
	}

	batches := make([][]uint64, 0, (len(ids)+size-1)/size)
	for start := 0; start < len(ids); start += size {
		end := start + size
		if end > len(ids) {
			end = len(ids)
		}
		batches = append(batches, ids[start:end])
	}
	return batches
}

// userCount is one entry of the sorted-and-limited output of topUserCounts.
type userCount struct {
	Userid uint64
	Count  int
}

// topUserCounts sorts totals desc by count (userid asc as a deterministic tie-break - the replaced
// "ORDER BY count DESC" had no secondary key either, so ties were never guaranteed any particular
// order) and returns at most limit entries, replicating the original query's
// "ORDER BY count DESC LIMIT 5" in application code.
func topUserCounts(totals map[uint64]int, limit int) []userCount {
	users := make([]userCount, 0, len(totals))
	for userid, count := range totals {
		users = append(users, userCount{Userid: userid, Count: count})
	}
	sort.Slice(users, func(i, j int) bool {
		if users[i].Count != users[j].Count {
			return users[i].Count > users[j].Count
		}
		return users[i].Userid < users[j].Userid
	})
	if len(users) > limit {
		users = users[:limit]
	}
	return users
}

func getModeratorsActive(groupIDs []uint64) []map[string]interface{} {
	db := database.DBConn
	if len(groupIDs) == 0 {
		return []map[string]interface{}{}
	}

	type ModRow struct {
		Userid     uint64
		Lastactive *string
	}

	// Each membership's subquery reads ONE index entry: the newest one under
	// (approvedby, groupid) in the covering index lastapproved (approvedby,
	// groupid, arrival), read backwards. Two things are needed for that, and
	// both were missing once:
	//
	//   - FORCE INDEX. The index statistics on production put the
	//     cardinality of approvedby and groupid at 21, so the optimiser
	//     picked the groupid index and read every message of the group per
	//     membership.
	//   - ORDER BY the whole index key DESC LIMIT 1, not MAX(arrival). In a
	//     dependent subquery MAX is not turned into a seek: it read every
	//     approval of that moderator in that group, up to 430,000 rows.
	//
	// Measured on production for the 496-community scope (1,408
	// memberships): 14s with MAX and the forced index, 0.2s like this. The
	// arrival of the last message a moderator approved is the "last active"
	// signal; approvedat is not in any index and must not be sorted on.
	//
	// The 30s ceiling is the backstop: if this ever regresses, the query dies
	// instead of stacking - a missing widget beats a downed write node.
	ctx, cancel := dashboardContext(30*time.Second, "moderators_active", len(groupIDs), "", "")
	defer cancel()

	var mods []ModRow
	db.WithContext(ctx).Table("memberships").
		Select("userid, (SELECT messages_groups.arrival FROM messages_groups FORCE INDEX (lastapproved) "+
			"WHERE messages_groups.approvedby = memberships.userid AND messages_groups.groupid = memberships.groupid "+
			"ORDER BY messages_groups.approvedby DESC, messages_groups.groupid DESC, messages_groups.arrival DESC LIMIT 1) AS lastactive").
		Where("groupid IN (?) AND role IN (?, ?)", groupIDs, utils.ROLE_MODERATOR, utils.ROLE_OWNER).
		Having("lastactive IS NOT NULL").
		Scan(&mods)

	// One row per person, most recent first. The query is one row per membership, so a
	// moderator of several communities came back once per community, each with that
	// community's own time, in whatever order the scan returned; the page then showed the
	// first ten of those. Collapsing here keeps the per-membership subquery above, which the
	// lastapproved index answers with one seek each, and sorts a few hundred rows in memory
	// rather than asking the database to filesort a derived column.
	latest := make(map[uint64]string, len(mods))
	order := make([]uint64, 0, len(mods))
	for _, m := range mods {
		if m.Lastactive == nil {
			continue
		}
		if prev, seen := latest[m.Userid]; !seen {
			latest[m.Userid] = *m.Lastactive
			order = append(order, m.Userid)
		} else if *m.Lastactive > prev {
			latest[m.Userid] = *m.Lastactive
		}
	}
	sort.SliceStable(order, func(i, j int) bool { return latest[order[i]] > latest[order[j]] })

	result := make([]map[string]interface{}, 0, len(order))
	for _, userid := range order {
		var displayname string
		db.Table("users").Select("COALESCE(fullname, firstname, lastname, 'Unknown')").Where("id = ?", userid).Scan(&displayname)
		result = append(result, map[string]interface{}{
			"id":          userid,
			"displayname": displayname,
			"lastactive":  latest[userid],
		})
	}
	return result
}

// getMessageBreakdown returns {Offer: count, Wanted: count} summary from the stats table.
// The breakdown column contains JSON like {"Offer":10,"Wanted":5} per group/date row.
// We parse each and sum the Offer/Wanted totals.
func getMessageBreakdown(groupIDs []uint64, startQ, endQ string) map[string]int64 {
	db := database.DBConn
	if len(groupIDs) == 0 {
		return map[string]int64{}
	}

	type BreakdownRow struct {
		Breakdown *string
	}

	ctx, cancel := dashboardContext(dashboardDeadline, "message_breakdown", len(groupIDs), startQ, endQ)
	defer cancel()

	var rows []BreakdownRow
	db.WithContext(ctx).Table("stats").Select("breakdown").
		Where("type = 'MessageBreakdown' AND groupid IN ? AND date >= ? AND date <= ?",
			groupIDs, startQ, endQ).Scan(&rows)

	result := map[string]int64{"Offer": 0, "Wanted": 0}
	for _, r := range rows {
		if r.Breakdown == nil || *r.Breakdown == "" || *r.Breakdown == "[]" {
			continue
		}
		var bd map[string]int64
		if err := json2.Unmarshal([]byte(*r.Breakdown), &bd); err == nil {
			for k, v := range bd {
				result[k] += v
			}
		}
	}
	return result
}

// getStatsTimeSeries reads from the pre-computed stats table.
func getStatsTimeSeries(component string, groupIDs []uint64, startQ, endQ string) []map[string]interface{} {
	db := database.DBConn
	if len(groupIDs) == 0 {
		return []map[string]interface{}{}
	}

	// Map component names to stats table types.
	statsType := component
	switch component {
	case "Activity":
		statsType = "Activity"
	case "Replies":
		statsType = "Replies"
	case "ApprovedMessageCount":
		statsType = "ApprovedMessageCount"
	case "Weight":
		statsType = "Weight"
	case "Outcomes":
		statsType = "Outcomes"
	case "ActiveUsers":
		statsType = "ActiveUsers"
	case "ApprovedMemberCount":
		statsType = "ApprovedMemberCount"
	}

	type StatsRow struct {
		Date  string
		Count *int64
	}

	ctx, cancel := dashboardContext(dashboardDeadline, "stats_"+component, len(groupIDs), startQ, endQ)
	defer cancel()

	var rows []StatsRow
	db.WithContext(ctx).Table("stats").Select("date, SUM(count) AS count").
		Where("type = ? AND groupid IN ? AND date >= ? AND date <= ?", statsType, groupIDs, startQ, endQ).
		Group("date").Order("date ASC").Scan(&rows)

	result := make([]map[string]interface{}, len(rows))
	for i, r := range rows {
		entry := map[string]interface{}{
			"date": r.Date,
		}
		if r.Count != nil {
			entry["count"] = *r.Count
		} else {
			entry["count"] = 0
		}
		result[i] = entry
	}
	return result
}

func getDonations(groupIDs []uint64, startQ, endQ string, systemwide bool) []map[string]interface{} {
	db := database.DBConn

	type DonRow struct {
		Count float64
		Date  string
	}

	var rows []DonRow
	if systemwide {
		db.Table("users_donations").
			Select("SUM(GrossAmount) AS count, DATE(timestamp) AS date").
			Where("timestamp >= ? AND timestamp <= ?", startQ, endQ).
			Group("date").
			Order("date ASC").
			Scan(&rows)
	} else if len(groupIDs) > 0 {
		db.Table("users_donations").
			Select("SUM(GrossAmount) AS count, DATE(timestamp) AS date").
			Where("userid IN (SELECT DISTINCT userid FROM memberships WHERE groupid IN (?)) AND timestamp >= ? AND timestamp <= ?",
				groupIDs, startQ, endQ).
			Group("date").
			Order("date ASC").
			Scan(&rows)
	}

	result := make([]map[string]interface{}, len(rows))
	for i, r := range rows {
		result[i] = map[string]interface{}{
			"count": r.Count,
			"date":  r.Date,
		}
	}
	return result
}

// happinessTypes are the three ratings a member can leave, in the order the enum
// declares them.
var happinessTypes = []string{"Happy", "Fine", "Unhappy"}

// getHappiness returns the Happy/Fine/Unhappy histogram for the range.
//
// A rating is one member's view of how their post went, so it is ONE vote however many
// groups the post touched. Getting that wrong is what the old query did: it joined
// messages_outcomes to messages_groups and counted the join rows, so every rating was
// multiplied by the number of group rows the post had - including the rows rippling
// creates as a post spreads. Measured against production over the last 90 days, that
// counted 110,885 where there were 25,715 ratings: an overcount of more than four
// times, and one that grew as rippling reached further.
//
// Counting distinct messages_outcomes rows fixes it. Restricting the join to native
// rows (rippled_in = 0) keeps a post attributed to the group it was posted on, which is
// what makes a per-group dashboard mean anything; the DISTINCT is what stops a
// crossposted or rippled post voting more than once.
//
// This deliberately does NOT read the nightly stats rollup. Those rows are per group,
// so summing them across a moderator's groups reintroduces exactly the multiplication
// being removed - a post on two of their groups would count twice. Other components can
// sum that rollup because their figures are per-group by definition; happiness is not.
// The repeat cost is handled by the component cache instead: measured at 5.6s for a
// systemwide year on production, which is paid once per scope per cache window rather
// than on every dashboard load.
func getHappiness(groupIDs []uint64, startQ, endQ string, systemwide bool) []map[string]interface{} {
	if !systemwide && len(groupIDs) == 0 {
		return []map[string]interface{}{}
	}

	// Every other component that was slow enough to need caching also bounds itself, so
	// that one stuck query can't hold up the request. That matters more now they share
	// results: callers asking for the same figures wait on the first one to finish
	// instead of each running their own, so without a limit they would all wait forever.
	ctx, cancel := dashboardContext(dashboardDeadline, "happiness", len(groupIDs), startQ, endQ)
	defer cancel()

	db := database.DBConn.WithContext(ctx)

	type HappyRow struct {
		Count     int
		Happiness string
	}

	var rows []HappyRow

	q := db.Table("messages_outcomes").
		Where("messages_outcomes.timestamp >= ? AND messages_outcomes.timestamp < ? AND messages_outcomes.happiness IS NOT NULL",
			startQ, endQ)

	if systemwide {
		// Nothing to narrow by, so don't bring in the listings table at all. Each rating
		// is one row here already, so a plain count is right and no de-duplicating is
		// needed. It also means a rating still counts when the post it was left on has
		// since been deleted or moved between communities, which the join would drop.
		q = q.Select("COUNT(*) AS count, messages_outcomes.happiness")
	} else {
		// Per-community, the listings table is the only thing that says which community a
		// rating belongs to, so the join has to be here. rippled_in = 0 picks the
		// community the post was written in; counting the copies it rippled out to as
		// well was what made these figures four times too high.
		q = q.Select("COUNT(DISTINCT messages_outcomes.id) AS count, messages_outcomes.happiness").
			Joins("INNER JOIN messages_groups ON messages_groups.msgid = messages_outcomes.msgid AND messages_groups.rippled_in = 0").
			Where("messages_groups.groupid IN (?)", groupIDs)
	}

	q.Group("messages_outcomes.happiness").Scan(&rows)

	totals := map[string]int{}
	for _, r := range rows {
		totals[r.Happiness] += r.Count
	}

	return sortedHappiness(totals)
}

// sortedHappiness renders the histogram highest count first, with the rating name as a
// deterministic tie-break (the replaced ORDER BY count DESC had no secondary key, so
// ties were never guaranteed an order). Zero buckets are dropped, as an aggregate
// produced none.
func sortedHappiness(totals map[string]int) []map[string]interface{} {
	result := make([]map[string]interface{}, 0, len(totals))
	for _, h := range happinessTypes {
		if totals[h] > 0 {
			result = append(result, map[string]interface{}{"count": totals[h], "happiness": h})
		}
	}
	sort.Slice(result, func(i, j int) bool {
		ci := result[i]["count"].(int)
		cj := result[j]["count"].(int)
		if ci != cj {
			return ci > cj
		}
		return result[i]["happiness"].(string) < result[j]["happiness"].(string)
	})
	return result
}

// discourseWidgetPosts is how many posts the dashboard widget shows.
const discourseWidgetPosts = 5

// discourseCategoryTTL is how long the forum's list of categories is kept. Categories rarely
// change, and the forum limits how often it may be asked.
const discourseCategoryTTL = 24 * time.Hour

// discourseCategories holds the ids of the categories anybody may read, from the forum's
// /site.json.
var discourseCategories struct {
	sync.Mutex
	open    map[int]bool
	fetched time.Time
	tried   time.Time
}

// discourseCategoryRetry is how long to wait before asking again after the forum did not answer.
const discourseCategoryRetry = time.Hour

func resetDiscourseCategories() {
	discourseCategories.Lock()
	defer discourseCategories.Unlock()
	discourseCategories.open = nil
	discourseCategories.fetched = time.Time{}
	discourseCategories.tried = time.Time{}
}

// discourseGet asks the forum for a path as its system account.
func discourseGet(client *http.Client, apiURL string, apiKey string, path string) ([]byte, error) {
	req, err := http.NewRequest("GET", apiURL+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Api-Key", apiKey)
	req.Header.Set("Api-Username", "system")
	req.Header.Set("Accept-language", "en")

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("forum answered %d for %s", resp.StatusCode, path)
	}
	return io.ReadAll(resp.Body)
}

// openDiscourseCategories returns the categories anybody may read. A category is closed if it is
// read-restricted, or its parent is closed or not listed. When the forum cannot be asked, the
// last list is used; with no list at all, nothing is open.
func openDiscourseCategories(client *http.Client, apiURL string, apiKey string) map[int]bool {
	discourseCategories.Lock()
	defer discourseCategories.Unlock()

	if discourseCategories.open != nil && time.Since(discourseCategories.fetched) < discourseCategoryTTL {
		return discourseCategories.open
	}
	if time.Since(discourseCategories.tried) < discourseCategoryRetry {
		if discourseCategories.open == nil {
			return map[int]bool{}
		}
		return discourseCategories.open
	}
	discourseCategories.tried = time.Now()

	body, err := discourseGet(client, apiURL, apiKey, "/site.json")
	if err == nil {
		var site struct {
			Categories []struct {
				ID             int  `json:"id"`
				ReadRestricted bool `json:"read_restricted"`
				Parent         *int `json:"parent_category_id"`
			} `json:"categories"`
		}
		if json2.Unmarshal(body, &site) == nil && len(site.Categories) > 0 {
			restricted := map[int]bool{}
			parent := map[int]*int{}
			for _, c := range site.Categories {
				restricted[c.ID] = c.ReadRestricted
				parent[c.ID] = c.Parent
			}
			var closed func(id int, depth int) bool
			closed = func(id int, depth int) bool {
				r, listed := restricted[id]
				if !listed || r || depth > 10 {
					return true
				}
				if p := parent[id]; p != nil {
					return closed(*p, depth+1)
				}
				return false
			}
			open := map[int]bool{}
			for id := range restricted {
				if !closed(id, 0) {
					open[id] = true
				}
			}
			discourseCategories.open = open
			discourseCategories.fetched = time.Now()
			return open
		}
	}

	if discourseCategories.open == nil {
		return map[int]bool{}
	}
	return discourseCategories.open
}

// getDiscourseTopics returns the forum's latest posts for the dashboard widget, as a JSON string
// with a latest_posts list. Only ordinary posts in categories anybody may read are included, and
// only the fields the widget shows.
func getDiscourseTopics() interface{} {
	apiURL := os.Getenv("DISCOURSE_API")
	apiKey := os.Getenv("DISCOURSE_APIKEY")

	if apiURL == "" || apiKey == "" {
		return nil
	}

	client := &http.Client{Timeout: 5 * time.Second}
	body, err := discourseGet(client, apiURL, apiKey, "/posts.json")
	if err != nil {
		return nil
	}

	var latest struct {
		LatestPosts []map[string]interface{} `json:"latest_posts"`
	}
	if json2.Unmarshal(body, &latest) != nil {
		return nil
	}

	open := openDiscourseCategories(client, apiURL, apiKey)
	shown := []string{"id", "name", "username", "avatar_template", "created_at", "updated_at",
		"topic_id", "topic_slug", "topic_title", "post_number", "raw", "cooked"}

	posts := make([]map[string]interface{}, 0, discourseWidgetPosts)
	for _, p := range latest.LatestPosts {
		if len(posts) >= discourseWidgetPosts {
			break
		}
		// post_type 1 is an ordinary post; whispers and moderator actions are left out.
		postType, _ := p["post_type"].(float64)
		category, _ := p["category_id"].(float64)
		if postType != 1 || !open[int(category)] {
			continue
		}
		out := map[string]interface{}{}
		for _, k := range shown {
			if v, ok := p[k]; ok {
				out[k] = v
			}
		}
		posts = append(posts, out)
	}

	result, err := json2.Marshal(map[string]interface{}{"latest_posts": posts})
	if err != nil {
		return nil
	}
	return string(result)
}

// resolveGroupIDs determines which groups to query based on parameters.
func resolveGroupIDs(myid uint64, groupID uint64, systemwide, allgroups bool) []uint64 {
	var groupIDs []uint64

	if groupID > 0 {
		groupIDs = []uint64{groupID}
	} else if systemwide {
		database.DBConn.Table("groups").Select("id").Where("publish = 1 AND onhere = 1").Scan(&groupIDs)
	} else if allgroups && myid > 0 {
		database.DBConn.Table("memberships").Select("groupid").
			Where("userid = ? AND role IN (?, ?)", myid, utils.ROLE_MODERATOR, utils.ROLE_OWNER).
			Scan(&groupIDs)
	}
	return groupIDs
}

func parseRelativeDate(s string) time.Time {
	switch s {
	case "today":
		return time.Now()
	case "30 days ago":
		return time.Now().AddDate(0, 0, -30)
	case "7 days ago":
		return time.Now().AddDate(0, 0, -7)
	case "90 days ago":
		return time.Now().AddDate(0, 0, -90)
	case "1 year ago":
		return time.Now().AddDate(-1, 0, 0)
	default:
		// Try parsing as a date.
		t, err := time.Parse("2006-01-02", s)
		if err != nil {
			t, err = time.Parse(time.RFC3339, s)
			if err != nil {
				return time.Now().AddDate(0, 0, -30)
			}
		}
		return t
	}
}

// dashboardContext is the bounded context a dashboard query runs under. It carries the
// component, how many communities were asked about and the date range, so that when the
// deadline is hit the Sentry report says which figure and how broad a request it was.
// Without these a timeout is just "context deadline exceeded".
func dashboardContext(timeout time.Duration, component string, groupCount int, startQ, endQ string) (context.Context, context.CancelFunc) {
	tags := map[string]string{
		"dashboard_component": component,
		"dashboard_groups":    strconv.Itoa(groupCount),
	}
	if startQ != "" {
		tags["dashboard_start"] = startQ
		tags["dashboard_end"] = endQ
		tags["dashboard_range_days"] = strconv.Itoa(rangeDaysBetween(startQ, endQ))
	}
	ctx := sentrylogpackage.WithTags(context.Background(), tags)
	return context.WithTimeout(ctx, timeout)
}
