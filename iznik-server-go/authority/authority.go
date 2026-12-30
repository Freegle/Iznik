package authority

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/freegle/iznik-server-go/auth"
	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/utils"
	"github.com/gofiber/fiber/v2"
)

// AreaCodes maps OS area codes to friendly names.
var AreaCodes = map[string]string{
	"CUN": "Country", // Not an OS code
	"CTY": "County Council",
	"CED": "County Electoral Division",
	"DIS": "District Council",
	"DIW": "District Ward",
	"EUR": "European Region",
	"GLA": "Greater London Authority",
	"LAC": "Greater London Authority Assembly Constituency",
	"LBO": "London Borough",
	"LBW": "London Borough Ward",
	"MTD": "Metropolitan District",
	"MTW": "Metropolitan District Ward",
	"SPE": "Scottish Parliament Electoral Region",
	"SPC": "Scottish Parliament Constituency",
	"UTA": "Unitary Authority",
	"UTE": "Unitary Authority Electoral Division",
	"UTW": "Unitary Authority Ward",
	"WAE": "Welsh Assembly Electoral Region",
	"WAC": "Welsh Assembly Constituency",
	"WMC": "Westminster Constituency",
	"WST": "Waste Authority",
}

// Authority represents a local authority.
type Authority struct {
	ID       uint64                   `json:"id"`
	Name     string                   `json:"name"`
	AreaCode *string                  `json:"area_code"`
	Polygon  string                   `json:"polygon"`
	Centre   Centre                   `json:"centre"`
	Groups   []Group                  `json:"groups"`
	Stats    map[string]PostcodeStats `json:"stats,omitempty"`
}

// Centre represents the centre point of an authority.
type Centre struct {
	Lat float64 `json:"lat"`
	Lng float64 `json:"lng"`
}

// Group represents a Freegle group overlapping with an authority.
type Group struct {
	ID          uint64  `json:"id"`
	Nameshort   string  `json:"nameshort"`
	Namefull    *string `json:"namefull"`
	Namedisplay string  `json:"namedisplay"`
	Lat         float64 `json:"lat"`
	Lng         float64 `json:"lng"`
	Poly        *string `json:"poly"`
	Overlap     float64 `json:"overlap"`
	Overlap2    float64 `json:"overlap2"`

	// Coverage is the share of the authority this group covers.
	Coverage float64 `json:"coverage"`

	// Significant says whether the overlap is big enough for a Partnerships deal to list the
	// group as covered. The stats page still counts every group in the list.
	Significant bool `json:"significant"`
}

// SignificantOverlap is the share, either way round, at which a group overlaps an authority
// significantly. Mirrors AuthorityStatsService::SIGNIFICANT_OVERLAP in the batch app.
const SignificantOverlap = 0.05

// Significant reports whether a group overlaps an authority significantly: at least 5% of the
// group lies inside the authority (overlap), or the group covers at least 5% of the authority
// (coverage). The first keeps a small group wholly inside a big council; the second a big group
// that holds a small council.
func Significant(overlap float64, coverage float64) bool {
	return overlap >= SignificantOverlap || coverage >= SignificantOverlap
}

// SearchResult represents an authority search result.
type SearchResult struct {
	ID       uint64  `json:"id"`
	Name     string  `json:"name"`
	AreaCode *string `json:"area_code"`
}

// Single returns a single authority by ID.
// @Summary Get authority by ID
// @Description Returns a single authority by ID with polygon, centre, and overlapping groups. Optionally includes stats.
// @Tags authority
// @Produce json
// @Param id path integer true "Authority ID"
// @Param stats query boolean false "Include statistics"
// @Param start query string false "Stats start date (default: 365 days ago)"
// @Param end query string false "Stats end date (default: today)"
// @Success 200 {object} Authority
// @Failure 404 {object} fiber.Error "Authority not found"
// @Router /authority/{id} [get]
func Single(c *fiber.Ctx) error {
	id, err := strconv.ParseUint(c.Params("id"), 10, 64)
	if err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "Invalid authority ID")
	}

	// Parse stats query parameters.
	includeStats := strings.ToLower(c.Query("stats")) == "true" || c.Query("stats") == "1"
	start := c.Query("start", "365 days ago")
	end := c.Query("end", "today")

	db := database.DBConn

	// Query authority details.
	var authRow struct {
		ID       uint64  `gorm:"column:id"`
		Name     string  `gorm:"column:name"`
		AreaCode *string `gorm:"column:area_code"`
		Polygon  string  `gorm:"column:polygon"`
		Lat      float64 `gorm:"column:lat"`
		Lng      float64 `gorm:"column:lng"`
	}

	result := db.Table("authorities").
		Select("id, name, area_code, ST_AsText(COALESCE(simplified, polygon)) AS polygon, "+
			"ST_Y(ST_CENTROID(polygon)) AS lat, ST_X(ST_CENTROID(polygon)) AS lng").
		Where("id = ?", id).
		Scan(&authRow)

	if result.Error != nil || result.RowsAffected == 0 {
		return fiber.NewError(fiber.StatusNotFound, "Authority not found")
	}

	// Map area code to friendly name.
	var areaCodeFriendly *string
	if authRow.AreaCode != nil {
		if friendly, ok := AreaCodes[*authRow.AreaCode]; ok {
			areaCodeFriendly = &friendly
		}
	}

	responseGroups := GroupsForAuthority(id)

	authority := Authority{
		ID:       authRow.ID,
		Name:     authRow.Name,
		AreaCode: areaCodeFriendly,
		Polygon:  authRow.Polygon,
		Centre: Centre{
			Lat: authRow.Lat,
			Lng: authRow.Lng,
		},
		Groups: responseGroups,
	}

	// Include stats if requested. If they cannot be worked out, say so: an answer without them would
	// read as "nothing happened here".
	if includeStats {
		stats, err := boundedStats(c, id, start, end)
		switch {
		case errors.Is(err, errStatsRange):
			return fiber.NewError(fiber.StatusBadRequest, fmt.Sprintf("Please ask for at most %d years at a time.", publicStatsMaxYears))
		case errors.Is(err, errStatsBusy), errors.Is(err, context.DeadlineExceeded):
			c.Set(fiber.HeaderRetryAfter, "10")
			return fiber.NewError(fiber.StatusServiceUnavailable, "Too many people are asking for statistics at once. Please try again.")
		case err != nil:
			log.Printf("Stats for authority %d failed: %v", id, err)
			return fiber.NewError(fiber.StatusInternalServerError, "The statistics could not be worked out.")
		}
		authority.Stats = stats
	}

	return c.JSON(authority)
}

// GroupsForAuthority returns the live Freegle groups whose catchment meaningfully
// overlaps an authority's boundary. "Meaningfully" means at least 5% of the group sits
// inside the authority, or the authority is at least 5% of the group - so a small
// authority inside a big group still counts.
//
// Shared with the Partnerships page, which uses it to work out which groups a council
// sponsorship covers.
func GroupsForAuthority(id uint64) []Group {
	db := database.DBConn

	var groups []struct {
		ID        uint64  `gorm:"column:id"`
		Nameshort string  `gorm:"column:nameshort"`
		Namefull  *string `gorm:"column:namefull"`
		Lat       float64 `gorm:"column:lat"`
		Lng       float64 `gorm:"column:lng"`
		Poly      *string `gorm:"column:poly"`
		Overlap   float64 `gorm:"column:overlap"`
		Overlap2  float64 `gorm:"column:overlap2"`
		Coverage  float64 `gorm:"column:coverage"`
	}

	// ST_Area errors on anything that isn't a polygon, and a single such group aborts the
	// whole query rather than being skipped - so the geometry-type check has to guard the
	// area calls themselves, not just filter rows. A group whose catchment is not an area
	// cannot meaningfully overlap an authority anyway, so it scores zero.
	const polygonal = "ST_GeometryType(polyindex) IN ('POLYGON', 'MULTIPOLYGON') " +
		"AND ST_GeometryType(Coalesce(simplified, polygon)) IN ('POLYGON', 'MULTIPOLYGON')"

	db.Table("groups").
		Select("groups.id, nameshort, namefull, lat, lng, "+
			"CASE WHEN poly IS NOT NULL THEN poly ELSE polyofficial END AS poly, "+
			"CASE WHEN NOT ("+polygonal+") THEN 0 "+
			"WHEN ST_GeometryType(St_intersection(polyindex, Coalesce(simplified, polygon))) != 'GEOMCOLLECTION' THEN "+
			"CASE WHEN polyindex = Coalesce(simplified, polygon) THEN 1 "+
			"ELSE St_area(St_intersection(polyindex, Coalesce(simplified, polygon))) / St_area(polyindex) "+
			"END "+
			"ELSE 0 "+
			"END AS overlap, "+
			"CASE WHEN NOT ("+polygonal+") THEN 0 "+
			"WHEN ST_GeometryType(St_intersection(polyindex, Coalesce(simplified, polygon))) != 'GEOMCOLLECTION' THEN "+
			"CASE WHEN polyindex = Coalesce(simplified, polygon) THEN 1 "+
			"ELSE St_area(polyindex) / St_area(St_intersection(polyindex, Coalesce(simplified, polygon))) "+
			"END "+
			"ELSE 0 "+
			"END AS overlap2, "+
			"CASE WHEN NOT ("+polygonal+") THEN 0 "+
			"WHEN ST_GeometryType(St_intersection(polyindex, Coalesce(simplified, polygon))) != 'GEOMCOLLECTION' THEN "+
			"CASE WHEN polyindex = Coalesce(simplified, polygon) THEN 1 "+
			"ELSE St_area(St_intersection(polyindex, Coalesce(simplified, polygon))) / St_area(Coalesce(simplified, polygon)) "+
			"END "+
			"ELSE 0 "+
			"END AS coverage").
		Joins("INNER JOIN authorities ON ( polyindex = Coalesce(simplified, polygon) OR St_intersects(polyindex, Coalesce(simplified, polygon)) )").
		Where("type = ? AND publish = 1 AND onmap = 1 AND authorities.id = ?", utils.GROUP_TYPE_FREEGLE, id).
		Scan(&groups)

	// Build response groups, filtering by overlap threshold.
	var responseGroups []Group
	for _, g := range groups {
		overlap := g.Overlap
		if overlap > 0.95 {
			overlap = 1
		}

		// Exclude minor overlaps. Overlap2 is area(group) / area(intersection), never below 1 for
		// a group that touches the authority, so this keeps every touching group and the stats
		// page weights each by its share. That is intended (see 55a0e407e); the Partnerships
		// list narrows it with SignificantGroupsForAuthority.
		if overlap >= 0.05 || g.Overlap2 >= 0.05 {
			namedisplay := g.Nameshort
			if g.Namefull != nil && len(*g.Namefull) > 0 {
				namedisplay = *g.Namefull
			}

			responseGroups = append(responseGroups, Group{
				ID:          g.ID,
				Nameshort:   g.Nameshort,
				Namefull:    g.Namefull,
				Namedisplay: namedisplay,
				Lat:         g.Lat,
				Lng:         g.Lng,
				Poly:        g.Poly,
				Overlap:     overlap,
				Overlap2:    g.Overlap2,
				Coverage:    g.Coverage,
				Significant: Significant(overlap, g.Coverage),
			})
		}
	}

	if responseGroups == nil {
		responseGroups = []Group{}
	}

	return responseGroups
}

// SignificantGroupsForAuthority is GroupsForAuthority without the groups that only graze the
// boundary. The Partnerships page lists these as the communities a council deal covers.
func SignificantGroupsForAuthority(id uint64) []Group {
	var groups []Group
	for _, g := range GroupsForAuthority(id) {
		if g.Significant {
			groups = append(groups, g)
		}
	}

	if groups == nil {
		groups = []Group{}
	}

	return groups
}

// Search searches authorities by name.
// @Summary Search authorities
// @Description Searches authorities by name and returns matching results
// @Tags authority
// @Produce json
// @Param search query string true "Search term"
// @Param limit query integer false "Maximum results (default 10)"
// @Success 200 {array} SearchResult
// @Router /authority [get]
func Search(c *fiber.Ctx) error {
	search := c.Query("search")
	if search == "" {
		return fiber.NewError(fiber.StatusBadRequest, "Search term required")
	}

	limit := 10
	if limitStr := c.Query("limit"); limitStr != "" {
		if l, err := strconv.Atoi(limitStr); err == nil && l > 0 {
			limit = l
		}
	}

	// Remove non-alphanumeric characters except spaces.
	var cleanSearch strings.Builder
	for _, r := range search {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == ' ' {
			cleanSearch.WriteRune(r)
		}
	}
	searchTerm := "%" + cleanSearch.String() + "%"

	db := database.DBConn

	var results []struct {
		ID       uint64  `gorm:"column:id"`
		Name     string  `gorm:"column:name"`
		AreaCode *string `gorm:"column:area_code"`
	}

	db.Table("authorities").Select("id, name, area_code").Where("name LIKE ?", searchTerm).Limit(limit).Scan(&results)

	// Map area codes to friendly names.
	var searchResults []SearchResult
	for _, r := range results {
		var areaCodeFriendly *string
		if r.AreaCode != nil {
			if friendly, ok := AreaCodes[*r.AreaCode]; ok {
				areaCodeFriendly = &friendly
			}
		}

		searchResults = append(searchResults, SearchResult{
			ID:       r.ID,
			Name:     r.Name,
			AreaCode: areaCodeFriendly,
		})
	}

	if searchResults == nil {
		searchResults = []SearchResult{}
	}

	return c.JSON(searchResults)
}

const (
	// publicStatsMaxYears is the longest stats range a caller who is not a
	// moderator may ask for.
	publicStatsMaxYears = 5

	// statsDeadline bounds one stats computation.
	statsDeadline = 40 * time.Second

	// statsCacheTTL is how long an answer is reused for the same authority and dates.
	statsCacheTTL = 5 * time.Minute
)

// publicStatsSlots limits how many stats computations run at once for callers
// who are not moderators, per process.
var publicStatsSlots = make(chan struct{}, 2)

// publicStatsSlotWait is how long one of those callers waits for a turn. With statsDeadline it stays
// under the load balancer's 50s.
var publicStatsSlotWait = 5 * time.Second

// HoldPublicStatsSlotsForTest takes every public slot and makes callers give up after wait, until the
// returned function is called.
func HoldPublicStatsSlotsForTest(wait time.Duration) (letGo func()) {
	before := publicStatsSlotWait
	publicStatsSlotWait = wait
	for i := 0; i < cap(publicStatsSlots); i++ {
		publicStatsSlots <- struct{}{}
	}
	return func() {
		for i := 0; i < cap(publicStatsSlots); i++ {
			<-publicStatsSlots
		}
		publicStatsSlotWait = before
	}
}

type cachedStats struct {
	stats   map[string]PostcodeStats
	expires time.Time
}

var (
	statsCacheMu sync.Mutex
	statsCache   = map[string]cachedStats{}
	statsFlight  = map[string]*sync.WaitGroup{}
)

var (
	errStatsBusy  = errors.New("authority stats busy")
	errStatsRange = errors.New("authority stats range too long")
)

// boundedStats works out an authority's stats with the dates settled to whole
// days, under a time limit, and shares the answer for a few minutes with anyone
// asking for the same authority and dates. For callers who are not moderators
// the range is at most publicStatsMaxYears and only a few run at once. They share
// answers with each other and not with moderators, who do not wait for a turn.
func boundedStats(c *fiber.Ctx, id uint64, start, end string) (map[string]PostcodeStats, error) {
	startTime, err := parseRelativeDate(start)
	if err != nil {
		startTime = time.Now().AddDate(-1, 0, 0)
	}
	endTime, err := parseRelativeDate(end)
	if err != nil {
		endTime = time.Now()
	}

	myid := auth.WhoAmI(c)
	isMod := myid > 0 && (auth.IsAdminOrSupport(myid) || auth.IsModOfAnyGroup(myid))
	if !isMod && startTime.Before(endTime.AddDate(-publicStatsMaxYears, 0, -1)) {
		return nil, errStatsRange
	}

	startQ := startTime.Format("2006-01-02")
	endQ := endTime.Format("2006-01-02")
	key := strconv.FormatUint(id, 10) + "|" + startQ + "|" + endQ
	if !isMod {
		key = "public|" + key
	}

	statsCacheMu.Lock()
	if e, ok := statsCache[key]; ok && time.Now().Before(e.expires) {
		statsCacheMu.Unlock()
		return e.stats, nil
	}
	if wg, ok := statsFlight[key]; ok {
		// Someone is already working this out: wait for them and use their answer.
		statsCacheMu.Unlock()
		wg.Wait()
		statsCacheMu.Lock()
		e, ok := statsCache[key]
		statsCacheMu.Unlock()
		if ok {
			return e.stats, nil
		}
		return nil, errStatsBusy
	}
	wg := &sync.WaitGroup{}
	wg.Add(1)
	statsFlight[key] = wg
	statsCacheMu.Unlock()

	var stats map[string]PostcodeStats
	done := false
	// Deferred, so that a panic in computeStats still lets go of everyone waiting for the answer.
	defer func() {
		statsCacheMu.Lock()
		if done {
			statsCache[key] = cachedStats{stats: stats, expires: time.Now().Add(statsCacheTTL)}
			for k, e := range statsCache {
				if time.Now().After(e.expires) {
					delete(statsCache, k)
				}
			}
		}
		delete(statsFlight, key)
		statsCacheMu.Unlock()
		wg.Done()
	}()

	stats, err = computeStats(id, startQ, endQ, isMod)
	done = err == nil
	return stats, err
}

func computeStats(id uint64, startQ, endQ string, isMod bool) (map[string]PostcodeStats, error) {
	if !isMod {
		select {
		case publicStatsSlots <- struct{}{}:
			defer func() { <-publicStatsSlots }()
		case <-time.After(publicStatsSlotWait):
			return nil, errStatsBusy
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), statsDeadline)
	defer cancel()
	return GetStatsByAuthorityContext(ctx, id, startQ, endQ)
}
