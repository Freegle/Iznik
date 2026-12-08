package main

import (
	"strings"
	"testing"
)

// A two-way chain A-B-C-D with spurs at both ends, plus a one-way spur and a
// node on no way at all.
func TestReachGraphStatsCounts(t *testing.T) {
	nodes := lineNodes(4, 100)
	nodes = append(nodes,
		RawNodeSpec{OSMID: 200, Lat: 51.451, Lng: -2.60},
		RawNodeSpec{OSMID: 210, Lat: 51.449, Lng: -2.60},
		RawNodeSpec{OSMID: 201, Lat: 51.451, Lng: -2.597},
		RawNodeSpec{OSMID: 211, Lat: 51.449, Lng: -2.597},
	)
	ways := []RawWaySpec{
		{NodeIDs: osmIDs(nodes[:4]), Highway: "residential"},
		{NodeIDs: []int64{100, 200}, Highway: "residential"},
		{NodeIDs: []int64{100, 210}, Highway: "residential"},
		{NodeIDs: []int64{103, 201}, Highway: "residential"},
		{NodeIDs: []int64{103, 211}, Highway: "residential", Oneway: true},
	}
	g := BuildGraphFromRaw(nodes, ways, nil)
	ov := BuildOverlay(g)
	s := computeReachGraphStats(g, ov)

	if s.Nodes != 8 {
		t.Fatalf("nodes: want 8, got %d", s.Nodes)
	}
	if s.MaxOutDegree != 3 {
		t.Errorf("max out-degree: want 3 (junction A), got %d", s.MaxOutDegree)
	}
	// The one-way spur D->211 has no edge back; 211 has no way out.
	if s.OneWayEdges != 1 {
		t.Errorf("one-way edges: want 1, got %d", s.OneWayEdges)
	}
	if s.DeadNodes != 1 {
		t.Errorf("dead nodes: want 1 (the one-way sink), got %d", s.DeadNodes)
	}
	if s.IsolatedNodes != 0 {
		t.Errorf("isolated nodes: want 0, got %d", s.IsolatedNodes)
	}
	if s.ChainNodes != 2 || s.DriveChainNodes != 2 {
		t.Errorf("chain nodes: want 2 absorbed and 2 usable, got %d and %d", s.ChainNodes, s.DriveChainNodes)
	}
	sum := 0
	for _, c := range s.SecsBits {
		sum += c
	}
	if sum != s.Edges {
		t.Errorf("seconds histogram holds %d edges, graph has %d", sum, s.Edges)
	}
	sum = 0
	for _, c := range s.StepBits {
		sum += c
	}
	if sum != s.Edges {
		t.Errorf("step histogram holds %d edges, graph has %d", sum, s.Edges)
	}
	out := s.format()
	for _, want := range []string{"dead nodes", "largest out-degree: 3", "one-way drive edges", "14-bit", "18-bit"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
}

func TestReachGraphStatsBitLength(t *testing.T) {
	for in, want := range map[uint64]int{0: 0, 1: 1, 255: 8, 256: 9, 16383: 14, 16384: 15} {
		if got := bitLen(in); got != want {
			t.Errorf("bitLen(%d): want %d, got %d", in, want, got)
		}
	}
}

// A footway is not drivable: its nodes are isolated for drive, and a one-way
// chain is counted as drive chain nodes when either direction is usable.
func TestReachGraphStatsIsolatedAndOneWayChain(t *testing.T) {
	nodes := lineNodes(4, 100)
	nodes = append(nodes,
		RawNodeSpec{OSMID: 200, Lat: 51.451, Lng: -2.60},
		RawNodeSpec{OSMID: 201, Lat: 51.451, Lng: -2.597},
		RawNodeSpec{OSMID: 300, Lat: 51.40, Lng: -2.60},
		RawNodeSpec{OSMID: 301, Lat: 51.40, Lng: -2.601},
	)
	ways := []RawWaySpec{
		{NodeIDs: osmIDs(nodes[:4]), Highway: "residential", Oneway: true},
		{NodeIDs: []int64{100, 200}, Highway: "residential"},
		{NodeIDs: []int64{103, 201}, Highway: "residential"},
		{NodeIDs: []int64{300, 301}, Highway: "footway"},
	}
	g := BuildGraphFromRaw(nodes, ways, nil)
	ov := BuildOverlay(g)
	s := computeReachGraphStats(g, ov)

	if s.IsolatedNodes != 2 {
		t.Errorf("isolated nodes: want 2 (the footway), got %d", s.IsolatedNodes)
	}
	if s.DeadNodes != 2 {
		t.Errorf("dead nodes: want 2 (the footway), got %d", s.DeadNodes)
	}
	if s.ChainNodes != 2 || s.DriveChainNodes != 2 {
		t.Errorf("one-way chain: want 2 absorbed and 2 usable, got %d and %d", s.ChainNodes, s.DriveChainNodes)
	}
	// Each residential edge is about 70 m: well under 14 bits of deciseconds.
	if s.MaxSecs == 0 || s.MaxSecs >= 1<<14 {
		t.Errorf("max seconds out of range: %d", s.MaxSecs)
	}
	for k := 15; k < len(s.SecsBits); k++ {
		if s.SecsBits[k] != 0 {
			t.Errorf("unexpected edge needing %d bits", k)
		}
	}
	if s.OverlayEdges != len(ov.Edges) {
		t.Errorf("overlay edges: want %d, got %d", len(ov.Edges), s.OverlayEdges)
	}
}

func TestReachGraphStatsWithoutOverlay(t *testing.T) {
	nodes := lineNodes(2, 100)
	g := BuildGraphFromRaw(nodes, []RawWaySpec{{NodeIDs: osmIDs(nodes), Highway: "residential"}}, nil)
	s := computeReachGraphStats(g, nil)
	if s.ChainNodes != 0 || s.Edges != 2 {
		t.Errorf("want 0 chain nodes and 2 edges, got %d and %d", s.ChainNodes, s.Edges)
	}
	if pctOf(1, 0) != 0 {
		t.Error("pctOf with a zero divisor should be 0")
	}
}
