package cellset

import (
	"fmt"
	"strings"
	"testing"
)

func TestFromPolygonWKT_RefusesTooManyRows(t *testing.T) {
	// One cell wide: 7 degrees tall is within the limit, 13 is not.
	if _, err := FromPolygonWKT("POLYGON((0 0,0.0002 0,0.0002 7,0 7,0 0))"); err != nil {
		t.Errorf("a polygon 7 degrees tall was refused: %v", err)
	}
	if _, err := FromPolygonWKT("POLYGON((0 0,0.0002 0,0.0002 13,0 13,0 0))"); err == nil {
		t.Error("a polygon 13 degrees tall was accepted")
	}
	if _, err := FromPolygonWKT("POLYGON((0 0,13 0,13 0.0002,0 0.0002,0 0))"); err == nil {
		t.Error("a polygon 13 degrees wide was accepted")
	}
}

func TestFromPolygonWKT_RefusesCoordinatesOutsideTheWorld(t *testing.T) {
	for _, wkt := range []string{
		"POLYGON((0 0,1 0,1 91,0 91,0 0))",
		"POLYGON((0 -91,1 -91,1 0,0 0,0 -91))",
		"POLYGON((180 0,181 0,181 1,180 1,180 0))",
		"POLYGON((-181 0,-180 0,-180 1,-181 1,-181 0))",
	} {
		if _, err := FromPolygonWKT(wkt); err == nil {
			t.Errorf("accepted %s", wkt)
		}
	}
}

// Many tall edges: each edge is bucketed into every row it crosses, so the
// total of rows crossed is refused before anything is allocated for it.
func TestFromPolygonWKT_RefusesTooManyEdgeRows(t *testing.T) {
	// A zigzag between latitude 0 and 10 (about 33,000 rows), 2,000 times.
	var b strings.Builder
	b.WriteString("POLYGON((0 0")
	for i := 1; i <= 2000; i++ {
		y := 10.0
		if i%2 == 0 {
			y = 0
		}
		fmt.Fprintf(&b, ",%g %g", float64(i)*0.0001, y)
	}
	b.WriteString(",0.2 -0.001,0 -0.001,0 0))")
	if _, err := FromPolygonWKT(b.String()); err == nil {
		t.Error("a polygon crossing about 66 million edge rows was accepted")
	}
}

func TestFromPolygonWKT_AcceptsLargeGenuineArea(t *testing.T) {
	// About 90 x 54 km at UK latitudes, the largest reach measured, with
	// plenty of room above it.
	if _, err := FromPolygonWKT("POLYGON((-3.4 51.0,-2.0 51.0,-2.0 51.8,-3.4 51.8,-3.4 51.0))"); err != nil {
		t.Errorf("large genuine reach refused: %v", err)
	}
}

// A run longer than the cells left in the grid is refused, whether it is a
// run of empty cells or of set ones, and a run that would wrap the counter
// past the end does not keep the decoder going.
func TestDecodeRefusesRunPastEnd(t *testing.T) {
	cs := newCellSet(0, 0, 4, 4)
	cs.setCell(1, 1)
	good := cs.Encode()
	if _, err := Decode(good); err != nil {
		t.Fatalf("a valid encoding was refused: %v", err)
	}
	header := good[:headerSize]
	for name, runs := range map[string][]uint64{
		"empty run too long":      {17},
		"set run too long":        {0, 17},
		"wraps the counter":       {1, ^uint64(0), 1, 1, 1, 1},
		"second run past the end": {10, 7},
	} {
		b := append([]byte{}, header...)
		for _, r := range runs {
			b = appendVarint(b, r)
		}
		if _, err := Decode(b); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
