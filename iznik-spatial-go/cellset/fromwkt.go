package cellset

import (
	"fmt"

	"github.com/peterstace/simplefeatures/geom"
)

// FromPolygonWKT rasterises a POLYGON or MULTIPOLYGON WKT string onto the
// global CellDegrees lattice. A cell is set if and only if its CENTRE point
// is inside the polygon (even-odd rule) - a definite rule, not raster.go's
// approximate/needs-fallback one, because there is no fallback: this is the
// only stored form. At a 0.0003-degree cell that is at most ~33m of
// boundary ambiguity, well inside the few hundred metres every reach
// origin is moved by (App\Support\LocationBlur) and
// the routing server's own approximation - not a new source of error.
func FromPolygonWKT(wkt string) (*CellSet, error) {
	g, err := geom.UnmarshalWKT(wkt, geom.NoValidate{})
	if err != nil {
		return nil, fmt.Errorf("cellset: parse WKT: %w", err)
	}
	return FromGeometry(g)
}

// FromGeometry rasterises an already-parsed POLYGON or MULTIPOLYGON with the
// same rule as FromPolygonWKT - the entry point for geometries that arrive as
// WKB (e.g. group areas from the groups index) rather than text.
func FromGeometry(g geom.Geometry) (*CellSet, error) {
	edges := polygonEdges(g)
	if len(edges) == 0 {
		return nil, fmt.Errorf("cellset: no polygon rings in geometry")
	}
	for _, e := range edges {
		if !onEarth(e.x1, e.y1) || !onEarth(e.x2, e.y2) {
			return nil, fmt.Errorf("cellset: coordinate outside longitude -180..180, latitude -90..90")
		}
	}

	env := g.Envelope()
	min, max, ok := env.MinMaxXYs()
	if !ok || max.X < min.X || max.Y < min.Y {
		return nil, fmt.Errorf("cellset: degenerate envelope")
	}

	minCol, minRow := colIndex(min.X), rowIndex(min.Y)
	maxColExclusive, maxRowExclusive := colIndex(max.X)+1, rowIndex(max.Y)+1
	cols := uint32(maxColExclusive - minCol)
	rows := uint32(maxRowExclusive - minRow)
	if cols == 0 {
		cols = 1
	}
	if rows == 0 {
		rows = 1
	}

	// The SAME bound Decode enforces, applied on the way IN. Decode has always
	// refused an absurd grid before allocating for it, but until this check the
	// construction path did not - so a legitimately enormous input allocated
	// whatever its extent implied. That matters because this is reachable from
	// /v1/groups/intersecting with a group's own area: a national-scale
	// boundary spanning ~10 degrees is 33,000 cells a side, over a billion
	// cells, a 139MB bitmap, inside the spatial server. Refusing is correct -
	// the caller treats a rasterise failure as "cannot answer" and falls back
	// rather than acting on a wrong answer.
	if uint64(cols)*uint64(rows) > MaxCells {
		return nil, fmt.Errorf("cellset: %d x %d = %d cells exceeds the %d limit",
			cols, rows, uint64(cols)*uint64(rows), uint64(MaxCells))
	}

	if cols > MaxSide || rows > MaxSide {
		return nil, fmt.Errorf("cellset: %d x %d cells exceeds the %d cells a side limit", cols, rows, MaxSide)
	}
	// Each edge is bucketed into every row it crosses, so the total of those
	// is what the bucketing allocates. Count it before allocating anything.
	var edgeRows uint64
	for _, e := range edges {
		r1, r2 := rowIndex(e.y1), rowIndex(e.y2)
		if r1 > r2 {
			r1, r2 = r2, r1
		}
		edgeRows += uint64(r2-r1) + 1
		if edgeRows > MaxEdgeRows {
			return nil, fmt.Errorf("cellset: polygon edges cross more than %d rows in total", MaxEdgeRows)
		}
	}

	cs := newCellSet(minCol, minRow, cols, rows)

	// Bucket edges by the rows they can cross, so the fill is ~edges work
	// rather than rows*edges - reach polygons run to ~11k vertices.
	rowEdges := make([][]int32, rows)
	for i, e := range edges {
		lo, hi := e.y1, e.y2
		if lo > hi {
			lo, hi = hi, lo
		}
		r1 := rowIndex(lo) - minRow
		r2 := rowIndex(hi) - minRow
		if r1 < 0 {
			r1 = 0
		}
		if r2 >= int32(rows) {
			r2 = int32(rows) - 1
		}
		for r := r1; r <= r2; r++ {
			rowEdges[r] = append(rowEdges[r], int32(i))
		}
	}

	for row := uint32(0); row < rows; row++ {
		cy := float64(minRow+int32(row))*CellDegrees + CellDegrees/2

		var xs []float64
		for _, ei := range rowEdges[row] {
			e := edges[ei]
			if (e.y1 <= cy && cy < e.y2) || (e.y2 <= cy && cy < e.y1) {
				t := (cy - e.y1) / (e.y2 - e.y1)
				xs = append(xs, e.x1+t*(e.x2-e.x1))
			}
		}
		if len(xs) == 0 {
			continue
		}
		insertionSortFloats(xs)

		for col := uint32(0); col < cols; col++ {
			cx := float64(minCol+int32(col))*CellDegrees + CellDegrees/2
			n := 0
			for _, x := range xs {
				if x < cx {
					n++
				} else {
					break
				}
			}
			if n%2 == 1 {
				cs.setCell(col, row)
			}
		}
	}

	// A grid covering NOTHING is refused, not returned. Degenerate input
	// produces one silently - a ring of three identical points, an unclosed
	// two-segment ring, or a sliver thinner than a cell all fill no cell
	// centre - and the bytes for it are perfectly valid, so every caller
	// would store and trust them. For a reach that is the worst possible
	// outcome: a reach always contains its own origin, so "covers nobody" is
	// never a real answer, and once this is the only stored form there is no
	// polygon left to notice the difference. The post would simply vanish
	// from the feed and admit no replies.
	//
	// An error instead makes the write paths fail their tick and retry, which
	// is what they already do for a rasterise failure. Nothing legitimate is
	// lost: an emptied grid after a rejection clip comes from Subtract, not
	// from here, and those callers already test SetCellCount() == 0 to decide
	// whether the reach still exists at all.
	if cs.SetCellCount() == 0 {
		return nil, fmt.Errorf("cellset: geometry covers no cell centre (degenerate or thinner than %.4f degrees)", CellDegrees)
	}

	return cs, nil
}

// MaxSide is the most cells FromGeometry accepts along either side: 40,000
// cells is 12 degrees, enough for the whole of Great Britain north to south
// (about 11 degrees). The largest reach measured is about 2,700 x 4,500 cells.
const MaxSide = 40000

// MaxEdgeRows caps the total of rows crossed by all of a polygon's edges,
// which is what bucketing the edges by row costs (4 bytes each, so 128MB at
// most). A polygon's edges cross each row a few times over, so a real reach
// of 2,700 rows comes to well under a million, and a community area at the
// full 40,000 rows could cross each row 800 times before reaching it.
const MaxEdgeRows = 32 << 20

// onEarth reports whether a point is a real longitude and latitude. NaN is
// not.
func onEarth(x, y float64) bool {
	return x >= -180 && x <= 180 && y >= -90 && y <= 90
}

type edge struct {
	x1, y1, x2, y2 float64
}

// polygonEdges flattens every ring - outer and holes, across a
// multipolygon - into one edge list, matching raster.go's approach: even-odd
// classification needs no ring bookkeeping once every edge is in one list.
func polygonEdges(g geom.Geometry) []edge {
	var edges []edge
	addRing := func(seq geom.Sequence) {
		n := seq.Length()
		for i := 0; i+1 < n; i++ {
			a, b := seq.GetXY(i), seq.GetXY(i+1)
			edges = append(edges, edge{a.X, a.Y, b.X, b.Y})
		}
	}
	addPoly := func(p geom.Polygon) {
		addRing(p.ExteriorRing().Coordinates())
		for i := 0; i < p.NumInteriorRings(); i++ {
			addRing(p.InteriorRingN(i).Coordinates())
		}
	}
	switch g.Type() {
	case geom.TypePolygon:
		addPoly(g.MustAsPolygon())
	case geom.TypeMultiPolygon:
		mp := g.MustAsMultiPolygon()
		for i := 0; i < mp.NumPolygons(); i++ {
			addPoly(mp.PolygonN(i))
		}
	}
	return edges
}

// insertionSortFloats: crossing lists are short (a handful per row), so a
// plain insertion sort beats pulling in sort.Float64s' interface overhead -
// same reasoning and shape as raster.go's sortFloats.
func insertionSortFloats(xs []float64) {
	for i := 1; i < len(xs); i++ {
		for j := i; j > 0 && xs[j] < xs[j-1]; j-- {
			xs[j], xs[j-1] = xs[j-1], xs[j]
		}
	}
}
