package main

import (
	"math/rand"
	"testing"
)

// referenceDriveSnappable is the earlier two-array union-find, kept as the
// oracle the single-array version must match exactly.
func referenceDriveSnappable(g *Graph) *Bitset {
	n := len(g.Nodes) - 1
	if n <= 0 {
		return nil
	}
	parent := make([]NodeID, n+1)
	for i := range parent {
		parent[i] = NodeID(i)
	}
	find := func(x NodeID) NodeID {
		for parent[x] != x {
			parent[x] = parent[parent[x]]
			x = parent[x]
		}
		return x
	}
	for from := NodeID(1); from <= NodeID(n); from++ {
		for _, e := range g.EdgesFrom(from) {
			ra, rb := find(from), find(e.To)
			if ra != rb {
				parent[ra] = rb
			}
		}
	}
	size := make([]int32, n+1)
	largest := int32(0)
	for id := NodeID(1); id <= NodeID(n); id++ {
		r := find(id)
		size[r]++
		if size[r] > largest {
			largest = size[r]
		}
	}
	threshold := int32(minDriveComponentNodes)
	if largest < threshold {
		threshold = largest
	}
	ok := NewBitset(n + 1)
	for id := NodeID(1); id <= NodeID(n); id++ {
		if size[find(id)] >= threshold {
			ok.Set(int(id))
		}
	}
	return ok
}

func requireSameSnappable(t *testing.T, g *Graph) {
	t.Helper()
	got := computeDriveSnappable(g)
	want := referenceDriveSnappable(g)
	if (got == nil) != (want == nil) {
		t.Fatalf("nil mismatch: got %v want %v", got == nil, want == nil)
	}
	if got == nil {
		return
	}
	for id := 0; id < len(g.Nodes); id++ {
		if got.Get(id) != want.Get(id) {
			t.Fatalf("node %d: got %v want %v", id, got.Get(id), want.Get(id))
		}
	}
	if got.Count() != want.Count() {
		t.Fatalf("count: got %d want %d", got.Count(), want.Count())
	}
}

func TestDriveSnappableMatchesReferenceOnFixtures(t *testing.T) {
	requireSameSnappable(t, buildSnapFixture())
	requireSameSnappable(t, makeTestGrid(nil))
}

// Many fragments of assorted sizes, some just either side of the threshold,
// chained in shuffled order so unions meet in every shape.
func TestDriveSnappableMatchesReferenceOnManyFragments(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	var nodes []RawNodeSpec
	var ways []RawWaySpec
	next := int64(1)
	addChain := func(size int, lat, lng float64) {
		ids := make([]int64, size)
		for i := range ids {
			ids[i] = next
			nodes = append(nodes, RawNodeSpec{OSMID: next, Lat: lat + float64(i)*0.0001, Lng: lng})
			next++
		}
		rng.Shuffle(len(ids), func(a, b int) { ids[a], ids[b] = ids[b], ids[a] })
		if size > 1 {
			ways = append(ways, RawWaySpec{NodeIDs: ids, Highway: "residential"})
		}
	}
	sizes := []int{999, 1000, 1001, 1, 2}
	for i := 0; i < 600; i++ {
		sizes = append(sizes, 2+rng.Intn(12))
	}
	for i, s := range sizes {
		addChain(s, 50+float64(i%40)*0.01, -3+float64(i/40)*0.01)
	}
	g := BuildGraphFromRaw(nodes, ways, nil)
	requireSameSnappable(t, g)
	if c := computeDriveSnappable(g).Count(); c != 1000+1001 {
		t.Fatalf("snappable count %d, want %d", c, 2001)
	}
}

func TestDriveSnappableSmallGraphBelowThreshold(t *testing.T) {
	nodes := []RawNodeSpec{{OSMID: 1, Lat: 51, Lng: -1}, {OSMID: 2, Lat: 51.001, Lng: -1}, {OSMID: 3, Lat: 52, Lng: -1}}
	ways := []RawWaySpec{{NodeIDs: []int64{1, 2}, Highway: "residential"}}
	requireSameSnappable(t, BuildGraphFromRaw(nodes, ways, nil))
}

func TestDriveSnappableMatchesReferenceOnBristol(t *testing.T) {
	g, err := BuildGraph("testdata/bristol.osm.pbf", nil)
	if err != nil {
		t.Skipf("bristol fixture unavailable: %v", err)
	}
	requireSameSnappable(t, g)
}

// Random short ways over a few thousand nodes make large components merge in
// both orders, which exercises the union by size and the path compression.
func TestDriveSnappableMatchesReferenceOnRandomMerges(t *testing.T) {
	rng := rand.New(rand.NewSource(11))
	const n = 6000
	nodes := make([]RawNodeSpec, n)
	for i := range nodes {
		nodes[i] = RawNodeSpec{OSMID: int64(i + 1), Lat: 51 + float64(i%80)*0.00005, Lng: -2 + float64(i/80)*0.00005}
	}
	var ways []RawWaySpec
	for i := 0; i < 4200; i++ {
		a, b := int64(1+rng.Intn(n)), int64(1+rng.Intn(n))
		if a != b {
			ways = append(ways, RawWaySpec{NodeIDs: []int64{a, b}, Highway: "residential"})
		}
	}
	requireSameSnappable(t, BuildGraphFromRaw(nodes, ways, nil))
}
