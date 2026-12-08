package test

import (
	"bytes"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/emailtracking"
	"github.com/freegle/iznik-server-go/router"
	"github.com/freegle/iznik-server-go/user"
	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"
)

// TestApp wraps fiber.App to override the default Test timeout from 1s to 30s.
type TestApp struct {
	*fiber.App
}

// Test shadows fiber.App.Test with a 30-second default timeout instead of 1s.
// Fiber's default 1s is too tight for CI environments under load.
func (a *TestApp) Test(req *http.Request, msTimeout ...int) (*http.Response, error) {
	if len(msTimeout) == 0 {
		msTimeout = []int{30000}
	}
	return a.App.Test(req, msTimeout...)
}

var app *TestApp

func init() {
	// Set environment variables needed for tests
	os.Setenv("LOVEJUNK_PARTNER_KEY", "testkey123")
	// Isolate image-delivery URL building from the environment. The apiv2
	// container sets UPLOADS for runtime (the dev value points at local tusd);
	// tests must not depend on that, nor on the production default. Pin an
	// obviously-fake test host and assert image URLs against it (uploads.test).
	os.Setenv("UPLOADS", "https://uploads.test/")
	// No test may reach the real Mapbox API. The apiv2 container carries a real key,
	// and the routing server answers drive isochrones only, so every walk or cycle
	// isochrone a test asked for went to Mapbox, locally and in CI, spending the
	// production key. Without a key they fall back to the location's own shape.
	// TestEnsureIsochroneExistsFallsBackToMapbox sets a key of its own and answers
	// api.mapbox.com itself.
	os.Unsetenv("MAPBOX_KEY")

	app = &TestApp{fiber.New()}
	app.Use(user.NewAuthMiddleware(user.Config{}))
	database.InitDatabase()

	// Ensure required reference data exists for location tests
	setupLocationTestData()

	// Verify required tables exist (created by Laravel migrations in iznik-batch)
	verifyRequiredTables()

	// Set up swagger routes BEFORE other API routes (same as main.go)
	// Handle swagger redirect - redirect exact /swagger path to /swagger/index.html
	app.Get("/swagger", func(c *fiber.Ctx) error {
		return c.Redirect("/swagger/index.html", 302)
	})

	// Serve swagger static files from swagger directory
	// Use absolute path to ensure it works regardless of where tests are run from
	swaggerPath := "/app/swagger"
	if _, err := os.Stat(swaggerPath); os.IsNotExist(err) {
		// Fallback to relative path if absolute doesn't exist (for local development)
		swaggerPath = "../swagger"
	}
	app.Static("/swagger", swaggerPath, fiber.Static{
		Index: "index.html",
	})

	// Set up all other API routes
	router.SetupRoutes(app.App)

	// NOTE: Tests now create their own data using factory functions in testUtils.go
	// Location reference data is set up by setupLocationTestData()
}

// setupLocationTestData ensures the required reference data exists for location tests
// This data is idempotent - safe to run multiple times
func setupLocationTestData() {
	db := database.DBConn

	if database.Engine() == database.EnginePostgres {
		setupLocationTestDataPostgres(db)
		return
	}

	// Create area location first (for areaname in ClosestPostcode query)
	db.Exec(`INSERT INTO locations (id, osm_id, name, type, osm_place, gridid, postcodeid, areaid, canon, popularity, osm_amenity, osm_shop, maxdimension, lat, lng, timestamp, geometry)
		VALUES (999999, '999999', 'Edinburgh', 'Point', 0, NULL, NULL, NULL, 'edinburgh', 0, 0, 0, '0.1', '55.957571', '-3.205333', '2016-08-23 06:01:25',
		ST_GeomFromText('POINT(-3.205333 55.957571)', 4326))
		ON DUPLICATE KEY UPDATE name='Edinburgh', type='Point'`)

	// Edinburgh postcode area for TestClosest, TestTypeahead, TestLatLng
	// These are real UK postcodes needed for the location API tests
	db.Exec(`INSERT INTO locations (id, osm_id, name, type, osm_place, gridid, postcodeid, areaid, canon, popularity, osm_amenity, osm_shop, maxdimension, lat, lng, timestamp, geometry)
		VALUES (1687412, '189543628', 'SA65 9ET', 'Postcode', 0, NULL, NULL, 999999, 'sa659et', 0, 0, 0, '0.002916', '52.006292', '-4.939858', '2016-08-23 06:01:25',
		ST_GeomFromText('POINT(-4.939858 52.006292)', 4326))
		ON DUPLICATE KEY UPDATE areaid=999999`)

	// Edinburgh postcodes for typeahead tests (EH3 area)
	db.Exec(`INSERT INTO locations (id, osm_id, name, type, osm_place, gridid, postcodeid, areaid, canon, popularity, osm_amenity, osm_shop, maxdimension, lat, lng, timestamp, geometry)
		VALUES (1000001, '100001', 'EH3 6SS', 'Postcode', 0, NULL, NULL, 999999, 'eh36ss', 0, 0, 0, '0.002916', '55.957571', '-3.205333', '2016-08-23 06:01:25',
		ST_GeomFromText('POINT(-3.205333 55.957571)', 4326))
		ON DUPLICATE KEY UPDATE areaid=999999`)

	db.Exec(`INSERT INTO locations (id, osm_id, name, type, osm_place, gridid, postcodeid, areaid, canon, popularity, osm_amenity, osm_shop, maxdimension, lat, lng, timestamp, geometry)
		VALUES (1000002, '100002', 'EH3 5AA', 'Postcode', 0, NULL, NULL, 999999, 'eh35aa', 0, 0, 0, '0.002916', '55.958000', '-3.206000', '2016-08-23 06:01:25',
		ST_GeomFromText('POINT(-3.206000 55.958000)', 4326))
		ON DUPLICATE KEY UPDATE areaid=999999`)

	// locations_spatial entries for spatial queries (used by ClosestPostcode)
	// Note: locations_spatial uses SRID 3857 (Web Mercator)
	db.Exec(`INSERT IGNORE INTO locations_spatial (locationid, geometry)
		VALUES (1687412, ST_GeomFromText('POINT(-4.939858 52.006292)', 3857))`)
	db.Exec(`INSERT IGNORE INTO locations_spatial (locationid, geometry)
		VALUES (1000001, ST_GeomFromText('POINT(-3.205333 55.957571)', 3857))`)
	db.Exec(`INSERT IGNORE INTO locations_spatial (locationid, geometry)
		VALUES (1000002, ST_GeomFromText('POINT(-3.206000 55.958000)', 3857))`)

	// ClosestPostcode now queries the spatial KNN with no MySQL fallback, but the
	// spatial server's index isn't reliably populated in the test environment (it
	// builds from the DB at startup, before this test data exists — see
	// jobs_test.go). Point the spatial client at a deterministic in-process mock.
	ensureSpatialMock()

	// PAF addresses for TestAddresses (linked to location 1687412)
	db.Exec(`INSERT IGNORE INTO paf_addresses (id, postcodeid, udprn) VALUES (102367696, 1687412, 50464672)`)

	// LoveJunk partner key for TestCreateChatMessageLoveJunk
	db.Exec("INSERT IGNORE INTO partners_keys (partner, `key`) VALUES ('lovejunk', 'testkey123')")
}

// setupLocationTestDataPostgres writes the same rows as setupLocationTestData in PostgreSQL's spelling:
// ON CONFLICT for ON DUPLICATE KEY and INSERT IGNORE, and SRID 4326 where MySQL carries 3857 (the baseline
// relabels the geometry columns, it does not reproject them).
func setupLocationTestDataPostgres(db *gorm.DB) {
	const locationCols = "id, osm_id, name, type, osm_place, gridid, postcodeid, areaid, canon, popularity, osm_amenity, osm_shop, maxdimension, lat, lng, timestamp, geometry"

	db.Exec("INSERT INTO locations (" + locationCols + ") " +
		"VALUES (999999, '999999', 'Edinburgh', 'Point', 0, NULL, NULL, NULL, 'edinburgh', 0, 0, 0, '0.1', '55.957571', '-3.205333', '2016-08-23 06:01:25', " +
		"ST_GeomFromText('POINT(-3.205333 55.957571)', 4326)) " +
		"ON CONFLICT (id) DO UPDATE SET name = 'Edinburgh', type = 'Point'")

	for _, loc := range []struct {
		id, osmID, name, canon, lat, lng string
	}{
		{"1687412", "189543628", "SA65 9ET", "sa659et", "52.006292", "-4.939858"},
		{"1000001", "100001", "EH3 6SS", "eh36ss", "55.957571", "-3.205333"},
		{"1000002", "100002", "EH3 5AA", "eh35aa", "55.958000", "-3.206000"},
	} {
		db.Exec("INSERT INTO locations (" + locationCols + ") " +
			"VALUES (" + loc.id + ", '" + loc.osmID + "', '" + loc.name + "', 'Postcode', 0, NULL, NULL, 999999, '" + loc.canon + "', 0, 0, 0, '0.002916', '" + loc.lat + "', '" + loc.lng + "', '2016-08-23 06:01:25', " +
			"ST_GeomFromText('POINT(" + loc.lng + " " + loc.lat + ")', 4326)) " +
			"ON CONFLICT (id) DO UPDATE SET areaid = 999999")
		db.Exec("INSERT INTO locations_spatial (locationid, geometry) " +
			"VALUES (" + loc.id + ", ST_GeomFromText('POINT(" + loc.lng + " " + loc.lat + ")', 4326)) ON CONFLICT DO NOTHING")
	}

	ensureSpatialMock()

	db.Exec("INSERT INTO paf_addresses (id, postcodeid, udprn) VALUES (102367696, 1687412, 50464672) ON CONFLICT DO NOTHING")
	db.Exec("INSERT INTO partners_keys (partner, \"key\") VALUES ('lovejunk', 'testkey123') ON CONFLICT DO NOTHING")
}

var spatialMockOnce sync.Once

// ensureSpatialMock points the spatial client (SPATIAL_KNN_URL) at an in-process
// server that answers /v1/postcodes/knn with the nearest of the test postcodes
// and returns empty for every other dataset. This keeps ClosestPostcode
// deterministic without depending on a live, populated spatial server, which the
// test environment doesn't provide.
//
// The override is process-wide and permanent (os.Setenv, not t.Setenv), so
// EVERY later test in this package talks to this mock rather than the real
// service. That is the point for the index datasets, whose contents the test
// environment cannot guarantee - but it is wrong for /v1/reach/rasterize,
// which is pure computation with no index behind it, and which must not be
// reimplemented anywhere (a second rasteriser could disagree with the real one
// at a boundary cell and nothing would catch it - see
// plans/2026-08-24-rippling-reach-raster-storage.md). The same holds for
// /v1/reach/vectorize (the inverse conversion, also pure computation). So
// those paths are forwarded to the real server, whose address is captured
// here before the override replaces it.
//
// Without the forward, the catch-all below answers a rasterise request with
// `{"results":[],"ids":[]}` and HTTP 200 - a perfectly valid-looking response
// that is not a cell set, which is exactly how this was found.
func ensureSpatialMock() {
	spatialMockOnce.Do(func() {
		realSpatial := os.Getenv("SPATIAL_KNN_URL")

		type pc struct {
			id       int64
			lng, lat float64
		}
		pts := []pc{
			{1000001, -3.205333, 55.957571},
			{1000002, -3.206000, 55.958000},
			{1687412, -4.939858, 52.006292},
		}
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if (strings.Contains(r.URL.Path, "/reach/rasterize") ||
				strings.Contains(r.URL.Path, "/reach/vectorize")) && realSpatial != "" {
				proxyToRealSpatial(w, r, realSpatial)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			if strings.Contains(r.URL.Path, "/postcodes/knn") {
				lat, _ := strconv.ParseFloat(r.URL.Query().Get("lat"), 64)
				lng, _ := strconv.ParseFloat(r.URL.Query().Get("lng"), 64)
				best, bestD := int64(0), math.MaxFloat64
				for _, p := range pts {
					d := (p.lng-lng)*(p.lng-lng) + (p.lat-lat)*(p.lat-lat)
					if d < bestD {
						bestD, best = d, p.id
					}
				}
				fmt.Fprintf(w, `{"results":[{"id":%d,"distance":%g}]}`, best, bestD)
				return
			}
			w.Write([]byte(`{"results":[],"ids":[]}`))
		}))
		os.Setenv("SPATIAL_KNN_URL", srv.URL)
	})
}

// proxyToRealSpatial forwards one request to the real spatial server and
// copies its status and body back verbatim, so a caller cannot tell it went
// through the mock. Failures are surfaced as 502 with the reason rather than
// as an empty 200, which would look like a successful conversion.
func proxyToRealSpatial(w http.ResponseWriter, r *http.Request, base string) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, "spatial mock: read body: "+err.Error(), http.StatusBadGateway)
		return
	}
	resp, err := http.Post(strings.TrimRight(base, "/")+r.URL.Path, r.Header.Get("Content-Type"), bytes.NewReader(body))
	if err != nil {
		http.Error(w, "spatial mock: forward: "+err.Error(), http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	out, err := io.ReadAll(resp.Body)
	if err != nil {
		http.Error(w, "spatial mock: read forwarded body: "+err.Error(), http.StatusBadGateway)
		return
	}
	if ct := resp.Header.Get("Content-Type"); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	w.WriteHeader(resp.StatusCode)
	w.Write(out)
}

// verifyRequiredTables checks that tables created by Laravel migrations exist.
// These tables are not in schema.sql and are created by iznik-batch migrations.
// If missing, it means migrations haven't been run before tests.
func verifyRequiredTables() {
	db := database.DBConn
	for _, table := range []string{"background_tasks", "cron_job_status", "cron_job_registry"} {
		var count int64
		if database.Engine() == database.EnginePostgres {
			db.Raw("SELECT COUNT(*) FROM information_schema.tables WHERE table_schema = current_schema() AND table_name = ?", table).Scan(&count)
		} else {
			db.Raw("SELECT COUNT(*) FROM information_schema.tables WHERE table_schema = DATABASE() AND table_name = ?", table).Scan(&count)
		}
		if count == 0 {
			panic(fmt.Sprintf("Required table '%s' not found - ensure Laravel migrations have been run (setup-test-database.sh)", table))
		}
	}
}

// cronRegistryFixture is the SysAdmin Cron Jobs tab registry the tests read. In production
// batch publishes it (cron:publish-tab) from its schedule; here it is a fixed set covering the
// jobs the housekeeper tests name.
var cronRegistryFixture = []struct {
	Command, Name, Schedule, Category string
	Interval                          int
	Active                            bool
}{
	{"deploy:green-master", "Code Deployed", "Checked hourly", "System", 10080, true},
	{"queue:background-tasks", "Background Task Queue", "Every minute", "System", 1, true},
	{"mail:chat:user2user", "Chat: User to User", "Every minute", "Email — Chat", 1, true},
	{"notifications:exhort", "Notification Exhort", "Daily at 10:00", "Email — Engagement", 1440, true},
	{"locations:update-postcodes", "Postcode Update", "Monthly (day 1, 03:00)", "Locations", 44640, true},
	{"donations:paypal-download", "PayPal Download", "Daily at 04:00", "Data", 1440, true},
	{"discourse:not-signed-up", "Discourse Not Signed Up", "Weekly (Mon 09:00)", "Discourse", 10080, true},
	{"data:check-app-releases", "App Store Releases", "Hourly at :00", "Data", 60, true},
	{"ripple:expand", "Rippling Expand", "Every minute (switched off)", "Rippling", 1, false},
	{"freegle-maint lb", "OS Patching: Load Balancer", "Weekly (Mon 4am UK time)", "Host Maintenance", 10080, true},
	{"freegle-maint db", "OS Patching: Data Nodes", "Weekly (Tue 4:40am UTC)", "Host Maintenance", 10080, true},
	{"freegle-maint mail", "OS Patching: Mail Relay", "Weekly (Wed 2:15am UTC)", "Host Maintenance", 10080, true},
	{"freegle-maint docker", "OS Patching: Docker Host", "Weekly (Wed 11:35pm UTC)", "Host Maintenance", 10080, true},
	{"freegle-maint arbitrator", "OS Patching: Arbitrator", "Weekly (Fri 4:40am UTC)", "Host Maintenance", 10080, true},
	{"freegle-maint reach", "Road Map Refresh", "Weekly (Thu 1am UTC)", "Host Maintenance", 10080, true},
	{"freegle-maint rollout", "OS Patching: Turn On Every Host", "When the live hosts change", "Host Maintenance", 20160, true},
}

// seedCronJobRegistry replaces cron_job_registry with cronRegistryFixture.
func seedCronJobRegistry() {
	db := database.DBConn
	db.Exec("DELETE FROM cron_job_registry")
	for i, j := range cronRegistryFixture {
		db.Exec("INSERT INTO cron_job_registry (command, name, description, schedule, interval_minutes, category, active, position) VALUES (?, ?, ?, ?, ?, ?, ?, ?)",
			j.Command, j.Name, j.Name+" (test fixture)", j.Schedule, j.Interval, j.Category, j.Active, i)
	}
}

func TestMain(m *testing.M) {
	// The delivery tests assert on the tracking row straight after a request, so run the handlers
	// in direct-write mode. emailtracking_journal_test.go turns the journal on for its own cases.
	emailtracking.SetJournalEnabled(false)
	dropLegacyReachGeometry()
	purgeStaleLockdownState()
	seedCronJobRegistry()

	code := m.Run()

	// Clean up test groups after all tests complete (pass or fail).
	// Test groups accumulate and bloat the groups table, causing SSR payload
	// to exceed Chrome's 65534 function parameter limit.
	cleanupTestGroups()

	os.Exit(code)
}

// Every reach fixture in this package inserts the cell grids and nothing else, which is
// the shape rippling_reach has once 2026_08_25_000001_drop_rippling_reach_legacy_geometry
// has run. A test database cloned from a dev database that still carries the pre-drop
// column gets polygon GEOMETRY NOT NULL with no default, so all of those inserts die with
// "Field 'polygon' doesn't have a default value" - taking the first-reply, reach, browse
// and nearby tests with them, for a schema reason none of those tests are about.
//
// Dropping it here rather than teaching every fixture about a column the code no longer
// reads. Safe: this runs against the disposable test database, which is rebuilt from a
// schema clone on every run, and the column's SPATIAL index goes with it.
func dropLegacyReachGeometry() {
	db := database.DBConn

	var present int
	db.Raw("SELECT COUNT(*) FROM information_schema.columns WHERE table_schema = DATABASE() " +
		"AND table_name = 'rippling_reach' AND column_name = 'polygon'").Scan(&present)
	if present == 0 {
		return
	}

	if err := db.Exec("ALTER TABLE rippling_reach DROP COLUMN polygon").Error; err != nil {
		fmt.Printf("WARNING: could not drop legacy rippling_reach.polygon: %v\n", err)
	}
}

// lockdown_handlers_test.go is the one file in this package that writes real "lockdowns"
// rows through the real HTTP endpoint (every other lockdown_gates_*_test.go uses
// lockdown.SetTestState instead, so nothing else in this binary touches the table for
// real). Each of its tests cleans up its own incident before returning, but that cleanup
// is scoped to the incident id the test itself created, so it cannot remove a row left
// behind by something outside a normal run of this file - a crashed previous run that
// never reached its cleanup, or a one-off manual press against this same test database.
// Any such row is "active" from a press nobody ever closed, and since press() refuses to
// run again while one is active, it silently turns every press test in the file into a
// 409 for the rest of the suite, cascading into every gate elsewhere that holds the
// surface it locked.
//
// Called once, here, before m.Run() starts - nothing in this binary has written a real
// lockdowns row yet at this point, so there is nothing legitimate to lose.
func purgeStaleLockdownState() {
	db := database.DBConn
	for _, table := range []string{"lockdowns", "lockdown_holds", "lockdown_counters", "lockdown_acks"} {
		result := db.Exec("DELETE FROM " + table)
		if result.Error != nil {
			fmt.Printf("WARNING: could not purge stale %s: %v\n", table, result.Error)
		} else if result.RowsAffected > 0 {
			fmt.Printf("Purged %d stale row(s) from %s left over from outside this test run\n", result.RowsAffected, table)
		}
	}
}

func cleanupTestGroups() {
	db := database.DBConn
	result := db.Exec("DELETE FROM `groups` WHERE nameshort LIKE 'TestGroup_%'")
	if result.Error != nil {
		fmt.Printf("WARNING: Failed to clean up test groups: %v\n", result.Error)
	} else {
		fmt.Printf("Cleaned up %d test groups\n", result.RowsAffected)
	}
}

func getApp() *TestApp {
	// We use this so that we only initialise fiber once.
	return app
}
