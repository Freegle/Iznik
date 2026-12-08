package dashboard

// Tests for the pure (no-DB) helpers behind the chunked dashboard rewrites (getUsersReplying,
// getUsersPosting, the newmessages counts): chunkUint64s (the IN (...) batching), topUserCounts
// (the Go-side ORDER BY ... LIMIT), and arrivalWindows (the bounded date-range walk).

import (
	"reflect"
	"testing"
	"time"

	sentrylogpackage "github.com/freegle/iznik-server-go/sentrylog"
	"github.com/stretchr/testify/assert"
)

func TestChunkUint64s_Empty(t *testing.T) {
	got := chunkUint64s(nil, 1500)
	assert.Nil(t, got)

	got = chunkUint64s([]uint64{}, 1500)
	assert.Nil(t, got)
}

func TestChunkUint64s_SingleBatch(t *testing.T) {
	ids := []uint64{1, 2, 3}
	got := chunkUint64s(ids, 1500)
	assert.Equal(t, [][]uint64{{1, 2, 3}}, got)
}

// Exactly one batch's worth must not spill into an empty second batch.
func TestChunkUint64s_ExactMultiple(t *testing.T) {
	ids := []uint64{1, 2, 3, 4}
	got := chunkUint64s(ids, 2)
	assert.Equal(t, [][]uint64{{1, 2}, {3, 4}}, got)
}

// A remainder short of a full batch must still get its own (smaller) batch.
func TestChunkUint64s_UnevenRemainder(t *testing.T) {
	ids := []uint64{1, 2, 3, 4, 5}
	got := chunkUint64s(ids, 2)
	assert.Equal(t, [][]uint64{{1, 2}, {3, 4}, {5}}, got)
}

// Order is preserved and every id appears in exactly one batch (the dashboardBatch-sized
// IN (...) batches must reconstruct the full input set with none dropped or duplicated).
func TestChunkUint64s_CoversAllIDsInOrder(t *testing.T) {
	ids := make([]uint64, 3200)
	for i := range ids {
		ids[i] = uint64(i + 1)
	}
	batches := chunkUint64s(ids, 1500)
	if assert.Len(t, batches, 3) {
		assert.Len(t, batches[0], 1500)
		assert.Len(t, batches[1], 1500)
		assert.Len(t, batches[2], 200)
	}

	var rebuilt []uint64
	for _, b := range batches {
		rebuilt = append(rebuilt, b...)
	}
	assert.Equal(t, ids, rebuilt)
}

// size <= 0 must not loop forever; it degrades to a single batch rather than an infinite loop.
func TestChunkUint64s_NonPositiveSizeIsOneBatch(t *testing.T) {
	ids := []uint64{1, 2, 3}
	assert.Equal(t, [][]uint64{{1, 2, 3}}, chunkUint64s(ids, 0))
	assert.Equal(t, [][]uint64{{1, 2, 3}}, chunkUint64s(ids, -5))
}

func TestChunkUint64s_DoesNotMutateInput(t *testing.T) {
	ids := []uint64{1, 2, 3, 4, 5}
	orig := make([]uint64, len(ids))
	copy(orig, ids)
	_ = chunkUint64s(ids, 2)
	if !reflect.DeepEqual(ids, orig) {
		t.Fatalf("input was mutated: %v", ids)
	}
}

func TestTopUserCounts_SortsDescendingByCount(t *testing.T) {
	totals := map[uint64]int{1: 5, 2: 10, 3: 1}

	got := topUserCounts(totals, 5)

	assert.Equal(t, []userCount{
		{Userid: 2, Count: 10},
		{Userid: 1, Count: 5},
		{Userid: 3, Count: 1},
	}, got)
}

// Ties break on userid ascending - deterministic, since MySQL's original ORDER BY count DESC had
// no secondary key and never guaranteed any particular tie order either.
func TestTopUserCounts_TiesBreakByUseridAscending(t *testing.T) {
	totals := map[uint64]int{30: 5, 10: 5, 20: 5}

	got := topUserCounts(totals, 5)

	assert.Equal(t, []userCount{
		{Userid: 10, Count: 5},
		{Userid: 20, Count: 5},
		{Userid: 30, Count: 5},
	}, got)
}

func TestTopUserCounts_LimitsResults(t *testing.T) {
	totals := map[uint64]int{1: 1, 2: 2, 3: 3, 4: 4, 5: 5, 6: 6}

	got := topUserCounts(totals, 5)

	assert.Len(t, got, 5)
	assert.Equal(t, uint64(6), got[0].Userid)
	assert.Equal(t, uint64(2), got[4].Userid)
}

func TestTopUserCounts_FewerThanLimitReturnsAll(t *testing.T) {
	totals := map[uint64]int{1: 1, 2: 2}

	got := topUserCounts(totals, 5)

	assert.Len(t, got, 2)
}

func TestTopUserCounts_EmptyTotals(t *testing.T) {
	got := topUserCounts(map[uint64]int{}, 5)
	assert.Empty(t, got)
}

// A range shorter than one window is a single inclusive window covering exactly [startQ, endQ] -
// the common 30-day-dashboard case collapses to one statement, same as before the rewrite.
func TestArrivalWindows_ShortRangeIsOneInclusiveWindow(t *testing.T) {
	got := arrivalWindows("2026-08-01", "2026-08-05")

	assert.Equal(t, []arrivalWindow{
		{Start: "2026-08-01", End: "2026-08-05", LastInclusive: true},
	}, got)
}

// A multi-window range: interior windows are half-open [Start, End) with each End equal to the
// next window's Start (no gap, no overlap), and only the final window is inclusive, preserving
// the replaced statements' "arrival <= endQ" semantics on the last day.
func TestArrivalWindows_MultiWindowChainsWithoutGapsOrOverlap(t *testing.T) {
	got := arrivalWindows("2026-01-01", "2026-01-20")

	assert.Equal(t, []arrivalWindow{
		{Start: "2026-01-01", End: "2026-01-08", LastInclusive: false},
		{Start: "2026-01-08", End: "2026-01-15", LastInclusive: false},
		{Start: "2026-01-15", End: "2026-01-20", LastInclusive: true},
	}, got)
}

// A range that lands exactly on a window boundary must not emit a zero-length trailing window;
// the final full window simply becomes the inclusive one.
func TestArrivalWindows_ExactMultipleOfWindow(t *testing.T) {
	got := arrivalWindows("2026-01-01", "2026-01-15")

	assert.Equal(t, []arrivalWindow{
		{Start: "2026-01-01", End: "2026-01-08", LastInclusive: false},
		{Start: "2026-01-08", End: "2026-01-15", LastInclusive: true},
	}, got)
}

// The year-plus admin range that motivated the rewrite: every window spans at most
// dashboardWindowDays days, they chain start-to-end across the whole range, and exactly the last
// one is inclusive. This is the shape that bounds each statement's messages_groups scan.
func TestArrivalWindows_YearRangeIsFullyCoveredByBoundedWindows(t *testing.T) {
	got := arrivalWindows("2025-08-11", "2026-08-12")

	assert.Greater(t, len(got), 50)
	assert.Equal(t, "2025-08-11", got[0].Start)
	assert.Equal(t, "2026-08-12", got[len(got)-1].End)
	for i, w := range got {
		start, err1 := time.Parse("2006-01-02", w.Start)
		end, err2 := time.Parse("2006-01-02", w.End)
		assert.NoError(t, err1)
		assert.NoError(t, err2)
		days := end.Sub(start).Hours() / 24
		assert.LessOrEqual(t, days, float64(dashboardWindowDays), "window %d spans more than the bound", i)
		assert.Greater(t, days, float64(0), "window %d is empty", i)
		if i < len(got)-1 {
			assert.Equal(t, got[i+1].Start, w.End, "window %d does not chain to the next", i)
			assert.False(t, w.LastInclusive)
		} else {
			assert.True(t, w.LastInclusive)
		}
	}
}

// Unparseable dates yield no windows - the walkers then return empty/zero, mirroring how the
// replaced single statements failed on a malformed date rather than scanning anything.
func TestArrivalWindows_BadDatesYieldNoWindows(t *testing.T) {
	assert.Nil(t, arrivalWindows("not-a-date", "2026-01-01"))
	assert.Nil(t, arrivalWindows("2026-01-01", "nope"))
}

// An empty range (start not before end) yields no windows: GetDashboard's endQ is always the end
// date plus one day, so a well-formed request can only hit this if end precedes start.
func TestArrivalWindows_EmptyRangeYieldsNoWindows(t *testing.T) {
	assert.Nil(t, arrivalWindows("2026-01-02", "2026-01-02"))
	assert.Nil(t, arrivalWindows("2026-01-05", "2026-01-02"))
}

func TestDashboardContextCarriesComponentAndRange(t *testing.T) {
	ctx, cancel := dashboardContext(time.Second, "users_replying", 3, "2026-01-01", "2026-01-31")
	defer cancel()

	tags := sentrylogpackage.TagsFrom(ctx)
	assert.Equal(t, "users_replying", tags["dashboard_component"])
	assert.Equal(t, "3", tags["dashboard_groups"])
	assert.Equal(t, "30", tags["dashboard_range_days"])
	_, hasDeadline := ctx.Deadline()
	assert.True(t, hasDeadline)
}

func TestDashboardContextWithoutRangeOmitsIt(t *testing.T) {
	ctx, cancel := dashboardContext(time.Second, "moderators_active", 1, "", "")
	defer cancel()

	tags := sentrylogpackage.TagsFrom(ctx)
	assert.Equal(t, "moderators_active", tags["dashboard_component"])
	assert.NotContains(t, tags, "dashboard_start")
}
