package main

import (
	"bufio"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// The chain tables keep an entry only for the absorbed nodes the drive graph
// uses. These tests pin that every answer an entry gave before still comes out
// the same, and that a dropped node answers as if it were not on a chain.

// fragmentGraph is one large drive component (so smaller fragments are not
// drive-snappable) with, beside it, small drive fragments with chain nodes,
// one-way chains and walk-only chains.
func fragmentGraph() *Graph {
	var nodes []RawNodeSpec
	var ways []RawWaySpec
	next := int64(1)
	line := func(n int, lat, lng0, dlng float64) []int64 {
		ids := make([]int64, n)
		for i := 0; i < n; i++ {
			nodes = append(nodes, RawNodeSpec{OSMID: next, Lat: lat, Lng: lng0 + float64(i)*dlng})
			ids[i] = next
			next++
		}
		return ids
	}
	// Big component: a ladder so it has junctions as well as chains.
	main := line(1200, 51.40, -2.80, 0.0004)
	ways = append(ways, RawWaySpec{NodeIDs: main, Highway: "residential"})
	branch := line(300, 51.41, -2.80, 0.0004)
	ways = append(ways, RawWaySpec{NodeIDs: branch, Highway: "residential"})
	ways = append(ways, RawWaySpec{NodeIDs: []int64{main[100], branch[100]}, Highway: "residential"})
	ways = append(ways, RawWaySpec{NodeIDs: []int64{main[500], branch[250]}, Highway: "residential"})
	// A one-way chain inside the big component.
	ow := line(20, 51.42, -2.80, 0.0004)
	ways = append(ways, RawWaySpec{NodeIDs: ow, Highway: "residential", Oneway: true})
	ways = append(ways, RawWaySpec{NodeIDs: []int64{main[300], ow[0]}, Highway: "residential"})
	ways = append(ways, RawWaySpec{NodeIDs: []int64{ow[19], main[320]}, Highway: "residential"})
	// A walk-only chain hanging off the big component.
	fp := line(15, 51.43, -2.80, 0.0004)
	ways = append(ways, RawWaySpec{NodeIDs: fp, Highway: "footway"})
	ways = append(ways, RawWaySpec{NodeIDs: []int64{main[700], fp[0]}, Highway: "footway"})
	// Many small drive fragments: two-way, one-way, and a loop.
	for i := 0; i < 40; i++ {
		f := line(6+i%5, 51.50+float64(i)*0.002, -2.80, 0.0004)
		ways = append(ways, RawWaySpec{NodeIDs: f, Highway: "residential", Oneway: i%3 == 0})
	}
	for i := 0; i < 10; i++ {
		f := line(8, 51.60+float64(i)*0.002, -2.80, 0.0004)
		ways = append(ways, RawWaySpec{NodeIDs: f, Highway: "footway"})
	}
	return BuildGraphFromRaw(nodes, ways, nil)
}

// requireChainTablesMatchFull compares the compact tables with the full ones.
func requireChainTablesMatchFull(t *testing.T, g *Graph) (kept, dropped int) {
	t.Helper()
	full, endB, offA, offB := buildOverlayFull(g)
	ov := BuildOverlay(g)
	if !reflect.DeepEqual(full.BaseNode, ov.BaseNode) || !reflect.DeepEqual(full.Edges, ov.Edges) {
		t.Fatal("overlay graph differs from the uncompacted build")
	}
	for v := NodeID(1); int(v) < len(full.Ref); v++ {
		fa := full.ChainA(v)
		if full.IdxOf(v) != ov.IdxOf(v) {
			t.Fatalf("node %d: junction index changed", v)
		}
		if fa == 0 {
			if ov.ChainA(v) != 0 || ov.ChainB(v) != 0 || ov.OffRawA(v) != offUnusable || ov.OffRawB(v) != offUnusable {
				t.Fatalf("node %d is not a chain node but has chain data", v)
			}
			continue
		}
		usable := offA[v] != offUnusable || offB[v] != offUnusable
		snap := g.DriveSnappable == nil || g.DriveSnappable.Get(int(v))
		if usable || snap {
			kept++
			if ov.ChainA(v) != fa || ov.ChainB(v) != endB[v] || ov.OffRawA(v) != offA[v] || ov.OffRawB(v) != offB[v] {
				t.Fatalf("node %d: chain data changed: A %d/%d B %d/%d offA %d/%d offB %d/%d", v,
					ov.ChainA(v), fa, ov.ChainB(v), endB[v], ov.OffRawA(v), offA[v], ov.OffRawB(v), offB[v])
			}
			a1, ok1 := ov.OffA(v)
			a2, ok2 := full.offFromFull(offA[v])
			b1, okb1 := ov.OffB(v)
			b2, okb2 := full.offFromFull(offB[v])
			if a1 != a2 || ok1 != ok2 || b1 != b2 || okb1 != okb2 {
				t.Fatalf("node %d: seconds changed", v)
			}
		} else {
			dropped++
			if g.DriveSnappable != nil && g.DriveSnappable.Get(int(v)) {
				t.Fatalf("node %d is drive-snappable but its chain entry was dropped", v)
			}
			if ov.ChainA(v) != 0 || ov.ChainB(v) != 0 {
				t.Fatalf("node %d is dropped but still reports chain ends", v)
			}
			if _, ok := ov.OffA(v); ok {
				t.Fatalf("node %d is dropped but has an offset", v)
			}
			if _, ok := ov.OffB(v); ok {
				t.Fatalf("node %d is dropped but has an offset", v)
			}
			if hasDriveEdge(g, v) {
				t.Fatalf("node %d is dropped but has a drive edge", v)
			}
		}
	}
	if ov.ChainTableLen() != kept {
		t.Fatalf("chain table has %d entries, want %d", ov.ChainTableLen(), kept)
	}
	return kept, dropped
}

// offFromFull is the decoding OffA does, on a raw value from the full table.
func (ov *Overlay) offFromFull(o uint16) (float32, bool) {
	if o == offUnusable {
		return 0, false
	}
	return float32(o) / 10, true
}

// referenceExpandChains is the chain pass as it ran over the full tables.
func referenceExpandChains(full *Overlay, endB []NodeID, offA, offB []uint16, out map[NodeID]float32, limit float32) {
	for vi := 1; vi < len(full.Ref); vi++ {
		v := NodeID(vi)
		a := full.ChainA(v)
		if a == 0 {
			continue
		}
		best := f32Inf
		if oa, ok := full.offFromFull(offA[v]); ok {
			if ja, ok := out[a]; ok {
				if c := ja + oa; c < best {
					best = c
				}
			}
		}
		if b := endB[v]; b != 0 {
			if ob, ok := full.offFromFull(offB[v]); ok {
				if jb, ok := out[b]; ok {
					if c := jb + ob; c < best {
						best = c
					}
				}
			}
		}
		if best <= limit {
			if cur, ok := out[v]; !ok || best < cur {
				out[v] = best
			}
		}
	}
}

// requireExpandChainsMatch seeds the junctions with random arrivals, a
// stand-in for what the region tables give, and expands them both ways.
func requireExpandChainsMatch(t *testing.T, g *Graph, seeds int) {
	t.Helper()
	full, endB, offA, offB := buildOverlayFull(g)
	ov := BuildOverlay(g)
	rng := rand.New(rand.NewSource(7))
	for s := 0; s < seeds; s++ {
		limit := float32(60 + rng.Intn(1800))
		in := map[NodeID]float32{}
		p := 0.02 + rng.Float64()*0.5
		for oi := 1; oi < len(ov.BaseNode); oi++ {
			if rng.Float64() < p {
				in[ov.BaseNode[oi]] = float32(rng.Intn(int(limit)+1)) + float32(rng.Intn(10))/10
			}
		}
		want := map[NodeID]float32{}
		got := map[NodeID]float32{}
		for k, v := range in {
			want[k], got[k] = v, v
		}
		referenceExpandChains(full, endB, offA, offB, want, limit)
		ov.expandChains(got, limit)
		if !reflect.DeepEqual(want, got) {
			t.Fatalf("seed %d: expanded chains differ (%d vs %d nodes)", s, len(want), len(got))
		}
	}
}

func TestChainTablesFragments(t *testing.T) {
	g := fragmentGraph()
	kept, dropped := requireChainTablesMatchFull(t, g)
	if kept == 0 || dropped == 0 {
		t.Fatalf("fixture must exercise both outcomes: kept %d, dropped %d", kept, dropped)
	}
	requireExpandChainsMatch(t, g, 40)
}

// The rule keeps a node with no usable offset when it is drive-snappable. The
// UK graph has no such node (every absorbed drive node is reachable from an end
// of its chain), so a graph that has one cannot be built from ways; the rule is
// checked on its own.
func TestChainKeptRule(t *testing.T) {
	snap := NewBitset(10)
	snap.Set(3)
	if !chainKept(offUnusable, offUnusable, snap, 3) {
		t.Fatal("a drive-snappable node with no usable offset must be kept")
	}
	if chainKept(offUnusable, offUnusable, snap, 4) {
		t.Fatal("a non-snappable node with no usable offset must be dropped")
	}
	if !chainKept(0, offUnusable, snap, 4) || !chainKept(offUnusable, 7, snap, 4) {
		t.Fatal("a node with a usable offset from either end must be kept")
	}
	if !chainKept(offUnusable, offUnusable, nil, 4) {
		t.Fatal("with no snappable set every absorbed node is kept")
	}
}

// Real labels on Bristol: expand the junction arrivals of a label query over
// the compact tables and over the full ones, and require the same map.
func TestChainTablesRealLabelsBristol(t *testing.T) {
	if testing.Short() {
		t.Skip("short mode")
	}
	g, eng := buildBristolEngine(t)
	full, endB, offA, offB := buildOverlayFull(g)
	for _, c := range [][3]float64{{51.4545, -2.5879, 900}, {51.49, -2.59, 600}, {51.46, -2.52, 1200}} {
		lbl := eng.QueryLabels(c[0], c[1], float32(c[2]))
		reached := eng.ReachedNodes(lbl, float32(c[2]))
		in := map[NodeID]float32{}
		for v, a := range reached {
			if eng.Ov.IdxOf(v) != 0 {
				in[v] = a
			}
		}
		want := map[NodeID]float32{}
		got := map[NodeID]float32{}
		for k, v := range in {
			want[k], got[k] = v, v
		}
		referenceExpandChains(full, endB, offA, offB, want, float32(c[2]))
		eng.Ov.expandChains(got, float32(c[2]))
		if !reflect.DeepEqual(want, got) {
			t.Fatalf("origin %v: expanded chains differ (%d vs %d nodes)", c, len(want), len(got))
		}
		if len(got) <= len(in) {
			t.Fatalf("origin %v: no chain nodes were expanded", c)
		}
	}
}

func TestChainTablesBristol(t *testing.T) {
	if testing.Short() {
		t.Skip("short mode")
	}
	g := loadBristol(t)
	kept, dropped := requireChainTablesMatchFull(t, g)
	t.Logf("bristol chain nodes: %d kept, %d dropped", kept, dropped)
	requireExpandChainsMatch(t, g, 10)
}

// A snapshot in the version 2 layout (one entry per base node, as master wrote
// it) loads to the same compact tables as a fresh build.
func TestChainTablesFromFullSnapshot(t *testing.T) {
	g := fragmentGraph()
	full, endB, offA, offB := buildOverlayFull(g)
	want := BuildOverlay(g)

	dir := t.TempDir()
	path := filepath.Join(dir, "full.snap")
	if err := saveFullLayoutSnapshot(path, g, full, endB, offA, offB); err != nil {
		t.Fatal(err)
	}
	_, got, err := LoadReachSnapshot(path)
	if err != nil {
		t.Fatal(err)
	}
	sameCompact(t, want, got)

	// Saving the compact overlay and loading it again changes nothing, and the
	// second save writes the same bytes.
	p2 := filepath.Join(dir, "compact.snap")
	if err := SaveReachSnapshot(p2, g, got); err != nil {
		t.Fatal(err)
	}
	_, got2, err := LoadReachSnapshot(p2)
	if err != nil {
		t.Fatal(err)
	}
	sameCompact(t, want, got2)
	p3 := filepath.Join(dir, "compact2.snap")
	if err := SaveReachSnapshot(p3, g, got2); err != nil {
		t.Fatal(err)
	}
	if fileHash(t, p2) != fileHash(t, p3) {
		t.Fatal("save, load, save changed the bytes")
	}
}

func sameCompact(t *testing.T, want, got *Overlay) {
	t.Helper()
	if !reflect.DeepEqual(want.Ref, got.Ref) || !reflect.DeepEqual(want.chainB, got.chainB) ||
		!reflect.DeepEqual(want.offA, got.offA) || !reflect.DeepEqual(want.offB, got.offB) ||
		!reflect.DeepEqual(want.keptBits, got.keptBits) || !reflect.DeepEqual(want.keptCount, got.keptCount) {
		t.Fatal(fmt.Sprintf("compact chain tables differ (%d vs %d entries)", want.ChainTableLen(), got.ChainTableLen()))
	}
}

// saveFullLayoutSnapshot writes a snapshot exactly as the version 2 writer did
// before the chain tables were compacted: the full per-node tables, with the
// absorbed nodes' chain ends and offsets all present.
func saveFullLayoutSnapshot(path string, g *Graph, full *Overlay, endB []NodeID, offA, offB []uint16) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	w := bufio.NewWriter(f)
	w.WriteString(graphSnapMagic)
	binary.Write(w, binary.LittleEndian, graphSnapVersion)
	for _, step := range []func() error{
		func() error { return writeSlice(w, g.Nodes) },
		func() error { return writeSlice(w, g.Quintile) },
		func() error { return writeSlice(w, g.EdgeStart) },
		func() error { return writeSlice(w, g.Edges) },
		func() error { return writeSlice(w, full.BaseNode) },
		func() error { return writeSlice(w, full.Ref) },
		func() error { return writeSlice(w, full.EdgeStart) },
		func() error { return writeSlice(w, full.Edges) },
		func() error { return writeSlice(w, endB) },
		func() error { return writeSlice(w, offA) },
		func() error { return writeSlice(w, offB) },
	} {
		if err := step(); err != nil {
			return err
		}
	}
	return w.Flush()
}

func fileHash(t *testing.T, path string) [32]byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return sha256.Sum256(b)
}
