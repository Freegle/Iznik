package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/rand"
	"net/http/httptest"
	"runtime"
	"sort"
	"testing"
	"time"
)

// TestReachEvalCacheMeasure measures the label cache the way the API fills and
// reads it: stored blobs for synthetic posts, served through /v1/reach-eval.
// It prints heap held by the cache and request latency, and does nothing
// unless REACH_BENCH_DIR names a directory of reach artifacts (or is "bristol").
//
//	REACH_BENCH_DIR=/path/to/artifacts REACH_BENCH_LABELS=20000 go test -run TestReachEvalCacheMeasure -v
func TestReachEvalCacheMeasure(t *testing.T) {
	dir := getenv("REACH_BENCH_DIR", "")
	if dir == "" {
		t.Skip("REACH_BENCH_DIR not set")
	}
	var g *Graph
	var eng *ReachEngine
	if dir == "bristol" {
		g, eng = buildBristolEngine(t)
	} else {
		var err error
		eng, err = loadReachEngineCore(dir)
		if err != nil {
			t.Fatal(err)
		}
		g = eng.G
	}
	prevEng := reachEngine()
	setReachLive(eng)
	defer func() { setReachLive(prevEng) }()

	nLabels := 20000
	fmt.Sscan(getenv("REACH_BENCH_LABELS", "20000"), &nLabels)
	nDistinct := 1500
	fmt.Sscan(getenv("REACH_BENCH_DISTINCT", "1500"), &nDistinct)
	minutes := 30.0
	fmt.Sscan(getenv("REACH_BENCH_MINUTES", "30"), &minutes)
	reqSize := 600
	rng := rand.New(rand.NewSource(42))

	// Origins: random drive nodes (fixed seed).
	blobs := make([][]byte, 0, nDistinct)
	total := 0
	for len(blobs) < nDistinct {
		v := NodeID(rng.Intn(g.NodeCount()))
		if !hasDriveEdge(g, v) {
			continue
		}
		n := g.Nodes[v]
		lbl := eng.QueryLabels(float64(n.Lat), float64(n.Lng), float32(minutes*60))
		b := eng.EncodeLabels(lbl)
		blobs = append(blobs, b)
		total += len(b)
	}
	t.Logf("labels=%d mean blob=%d bytes", len(blobs), total/len(blobs))

	prevLoader := evalRowLoader
	defer func() { evalRowLoader = prevLoader }()
	evalRowLoader = func(ids []uint64) ([]evalRow, error) {
		out := make([]evalRow, 0, len(ids))
		for _, id := range ids {
			// Each row gets its own copy, as the SQL driver would give.
			out = append(out, evalRow{msgid: id, blob: append([]byte(nil), blobs[int(id)%len(blobs)]...),
				tick: 2, maxMin: minutes, schedule: fmt.Sprintf(`[{"tick":2,"drive_min":%v}]`, minutes)})
		}
		return out, nil
	}
	resetReachEvalForTest()
	prevCap := evalCacheCap
	evalCacheCap = 1 << 30
	defer func() { evalCacheCap = prevCap }()

	heap := func() uint64 {
		runtime.GC()
		runtime.GC()
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		return m.HeapAlloc
	}
	app := newApp(g, "", false)
	// Member points: random drive nodes (fixed seed).
	var pts [][2]float64
	for len(pts) < 50 {
		v := NodeID(rng.Intn(g.NodeCount()))
		if hasDriveEdge(g, v) {
			pts = append(pts, [2]float64{float64(g.Nodes[v].Lat), float64(g.Nodes[v].Lng)})
		}
	}
	call := func(p [2]float64, ids []uint64) []byte {
		body, _ := json.Marshal(map[string]any{"lat": p[0], "lng": p[1], "msgids": ids})
		req := httptest.NewRequest("POST", "/v1/reach-eval", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req, 120000)
		if err != nil || resp.StatusCode != 200 {
			t.Fatalf("reach-eval: %v %v", err, resp)
		}
		var buf bytes.Buffer
		buf.ReadFrom(resp.Body)
		return buf.Bytes()
	}

	// Warm the lazily built leaf tables (not part of the cache) before measuring.
	for i, p := range pts {
		var ids []uint64
		for k := 0; k < 300; k++ {
			ids = append(ids, uint64((i*300+k)%len(blobs)))
		}
		call(p, ids)
	}
	resetReachEvalForTest()
	before := heap()
	// Fill the cache: nLabels ids in chunks of evalMaxItems.
	for start := 0; start < nLabels; start += evalMaxItems {
		var ids []uint64
		for i := start; i < start+evalMaxItems && i < nLabels; i++ {
			ids = append(ids, uint64(i))
		}
		call(pts[0], ids)
	}
	after := heap()
	t.Logf("cache heap for %d labels: %.1f MB (%.0f bytes each)", nLabels, float64(after-before)/1e6, float64(after-before)/float64(nLabels))

	// Warm-cache request latency: reqSize ids per request, 50 member points.
	var lat []float64
	var h uint64
	for round := 0; round < 3; round++ {
		for i, p := range pts {
			ids := make([]uint64, reqSize)
			for k := range ids {
				ids[k] = uint64((i*reqSize + k*7) % nLabels)
			}
			s := time.Now()
			out := call(p, ids)
			lat = append(lat, float64(time.Since(s).Microseconds())/1000)
			if round == 0 {
				for _, c := range out {
					h = h*1099511628211 + uint64(c)
				}
			}
		}
	}
	sort.Float64s(lat)
	t.Logf("warm request (%d ids): median %.2f ms p99 %.2f ms; response hash %x", reqSize, lat[len(lat)/2], lat[len(lat)*99/100], h)
}

// TestReachEvalDecodePerUseCost times what the rejected design would add to
// every candidate a request evaluates: decoding the stored blob on each use,
// against reading it in place.
func TestReachEvalDecodePerUseCost(t *testing.T) {
	dir := getenv("REACH_BENCH_DIR", "")
	if dir == "" {
		t.Skip("REACH_BENCH_DIR not set")
	}
	var g *Graph
	var eng *ReachEngine
	if dir == "bristol" {
		g, eng = buildBristolEngine(t)
	} else {
		var err error
		if eng, err = loadReachEngineCore(dir); err != nil {
			t.Fatal(err)
		}
		g = eng.G
	}
	rng := rand.New(rand.NewSource(7))
	var blobs [][]byte
	for len(blobs) < 500 {
		v := NodeID(rng.Intn(g.NodeCount()))
		if hasDriveEdge(g, v) {
			n := g.Nodes[v]
			blobs = append(blobs, eng.EncodeLabels(eng.QueryLabels(float64(n.Lat), float64(n.Lng), 1800)))
		}
	}
	var nodes []NodeID
	for len(nodes) < 20 {
		v := NodeID(rng.Intn(g.NodeCount()))
		if hasDriveEdge(g, v) {
			nodes = append(nodes, v)
		}
	}
	decs := make([]*ReachLabels, len(blobs))
	views := make([]*ReachLabels, len(blobs))
	for i, b := range blobs {
		decs[i], _ = eng.DecodeLabels(b)
		views[i], _ = eng.ViewLabels(b)
	}
	// Warm the leaf tables so only label work is timed.
	for i := range blobs {
		for _, v := range nodes {
			eng.ArrivalAtBaseNode(decs[i], v)
		}
	}
	timeIt := func(name string, f func(i int, v NodeID) float32) {
		best := 1e18
		var sink float32
		for rep := 0; rep < 5; rep++ {
			s := time.Now()
			for i := range blobs {
				for _, v := range nodes {
					sink += f(i, v)
				}
			}
			if d := float64(time.Since(s).Nanoseconds()) / float64(len(blobs)*len(nodes)); d < best {
				best = d
			}
		}
		_ = sink
		t.Logf("%-28s %8.0f ns per candidate", name, best)
	}
	timeIt("decoded, cached", func(i int, v NodeID) float32 { return eng.ArrivalAtBaseNode(decs[i], v) })
	timeIt("blob view, cached", func(i int, v NodeID) float32 { return eng.ArrivalAtBaseNode(views[i], v) })
	timeIt("decode on every use", func(i int, v NodeID) float32 {
		l, _ := eng.DecodeLabels(blobs[i])
		return eng.ArrivalAtBaseNode(l, v)
	})
}
