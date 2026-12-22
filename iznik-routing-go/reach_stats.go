package main

import (
	"fmt"
	"math/bits"
	"strings"
)

// reachGraphStats is what `reach stats` reports beyond the overlay sizes. The
// figures size the packed-edge and drop-dead-node work in
// plans/token-burn/routing-memory.md.
type reachGraphStats struct {
	Nodes int
	Edges int

	// DeadNodes have no outgoing drive edge. IsolatedNodes have no drive edge
	// in either direction.
	DeadNodes     int
	IsolatedNodes int

	// MaxOutDegree is the largest number of drive edges leaving one base node.
	MaxOutDegree int

	// OneWayEdges are drive edges whose far end has no edge back.
	OneWayEdges int

	// ChainNodes are absorbed chain nodes. DriveChainNodes are those with a
	// usable drive offset from at least one chain end.
	ChainNodes      int
	DriveChainNodes int

	// SecsBits[k] counts base drive edges whose deciseconds need k bits
	// (k = 0 for zero). StepBits[k] counts edges whose node id step
	// |to-from| needs k bits.
	SecsBits [17]int
	StepBits [33]int

	// OverlaySecsBits is SecsBits for overlay chain edges.
	OverlaySecsBits [17]int
	OverlayEdges    int
	MaxSecs         uint16
}

func bitLen(x uint64) int { return bits.Len64(x) }

func computeReachGraphStats(g *Graph, ov *Overlay) reachGraphStats {
	var s reachGraphStats
	s.Nodes = g.NodeCount()
	s.Edges = len(g.Edges)
	hasIn := make([]bool, s.Nodes+1)

	for v := NodeID(1); v <= NodeID(s.Nodes); v++ {
		out := g.EdgesFrom(v)
		if len(out) > s.MaxOutDegree {
			s.MaxOutDegree = len(out)
		}
		if len(out) == 0 {
			s.DeadNodes++
		}
		for _, e := range out {
			hasIn[e.To] = true
			s.SecsBits[bitLen(uint64(e.Secs))]++
			if e.Secs > s.MaxSecs {
				s.MaxSecs = e.Secs
			}
			step := int64(e.To) - int64(v)
			if step < 0 {
				step = -step
			}
			s.StepBits[bitLen(uint64(step))]++
			back := false
			for _, r := range g.EdgesFrom(e.To) {
				if r.To == v {
					back = true
					break
				}
			}
			if !back {
				s.OneWayEdges++
			}
		}
	}
	for v := NodeID(1); v <= NodeID(s.Nodes); v++ {
		if len(g.EdgesFrom(v)) == 0 && !hasIn[v] {
			s.IsolatedNodes++
		}
	}

	if ov != nil {
		s.OverlayEdges = len(ov.Edges)
		for _, e := range ov.Edges {
			s.OverlaySecsBits[bitLen(uint64(e.Secs))]++
		}
		for v := NodeID(1); v <= NodeID(s.Nodes); v++ {
			if ov.ChainA(v) == 0 {
				continue
			}
			s.ChainNodes++
			if ov.OffFromA[v] != offUnusable || ov.OffFromB[v] != offUnusable {
				s.DriveChainNodes++
			}
		}
	}
	return s
}

func pctOf(n, d int) float64 {
	if d == 0 {
		return 0
	}
	return 100 * float64(n) / float64(d)
}

func (s reachGraphStats) format() string {
	var b strings.Builder
	fmt.Fprintf(&b, "  dead nodes (no outgoing drive edge): %d (%.1f%% of base)\n", s.DeadNodes, pctOf(s.DeadNodes, s.Nodes))
	fmt.Fprintf(&b, "  isolated nodes (no drive edge either way): %d (%.1f%% of base)\n", s.IsolatedNodes, pctOf(s.IsolatedNodes, s.Nodes))
	fmt.Fprintf(&b, "  largest out-degree: %d\n", s.MaxOutDegree)
	fmt.Fprintf(&b, "  one-way drive edges (no edge back): %d (%.1f%% of edges)\n", s.OneWayEdges, pctOf(s.OneWayEdges, s.Edges))
	fmt.Fprintf(&b, "  absorbed chain nodes: %d; with a usable drive offset: %d (%.1f%% of absorbed)\n",
		s.ChainNodes, s.DriveChainNodes, pctOf(s.DriveChainNodes, s.ChainNodes))
	fmt.Fprintf(&b, "  largest base edge: %d deciseconds\n", s.MaxSecs)
	writeBitHistogram(&b, "base edge deciseconds, by bits needed", s.SecsBits[:], s.Edges)
	writeBitHistogram(&b, "base edge node id step |to-from|, by bits needed", s.StepBits[:], s.Edges)
	writeBitHistogram(&b, "overlay chain edge deciseconds, by bits needed", s.OverlaySecsBits[:], s.OverlayEdges)
	over14 := 0
	for k := 15; k < len(s.SecsBits); k++ {
		over14 += s.SecsBits[k]
	}
	fmt.Fprintf(&b, "  base edges that do not fit 14-bit deciseconds: %d\n", over14)
	over18 := 0
	for k := 19; k < len(s.StepBits); k++ {
		over18 += s.StepBits[k]
	}
	fmt.Fprintf(&b, "  base edges that do not fit an 18-bit id step: %d (%.2f%%)\n", over18, pctOf(over18, s.Edges))
	return b.String()
}

func writeBitHistogram(b *strings.Builder, title string, counts []int, total int) {
	fmt.Fprintf(b, "  %s:\n", title)
	cum := 0
	for k, c := range counts {
		if c == 0 {
			continue
		}
		cum += c
		fmt.Fprintf(b, "    %2d bits: %12d  (%5.1f%%, cumulative %5.1f%%)\n", k, c, pctOf(c, total), pctOf(cum, total))
	}
}
