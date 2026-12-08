package main

import (
	"math"
	"testing"
)

// A viewed label must give the same arrival as the decoded one at every node,
// and must refuse the same bad blobs.
func TestViewLabelsMatchDecodedLabels(t *testing.T) {
	if testing.Short() {
		t.Skip("short mode")
	}
	g, eng := buildBristolEngine(t)
	origins := []struct{ lat, lng float64 }{
		{51.4545, -2.5879}, {51.4700, -2.6000}, {51.4000, -2.5000}, {51.5100, -2.5500},
	}
	totalFinite := 0
	for _, o := range origins {
		for _, secs := range []float32{300, 720, 1500} {
			blob := eng.EncodeLabels(eng.QueryLabels(o.lat, o.lng, secs))
			dec, err := eng.DecodeLabels(blob)
			if err != nil {
				t.Fatalf("decode: %v", err)
			}
			view, err := eng.ViewLabels(blob)
			if err != nil {
				t.Fatalf("view: %v", err)
			}
			if view.blobOffs == nil {
				t.Fatal("a well-formed blob must be indexed")
			}
			scan := *view
			scan.blobOffs = nil
			if view.T != dec.T || view.originChain != dec.originChain || view.seedBase != dec.seedBase {
				t.Fatalf("header differs: view %+v dec %+v", view, dec)
			}
			checked, finite := 0, 0
			step := len(g.Nodes)/20000 + 1
			for v := 1; v < len(g.Nodes); v += step {
				n := NodeID(v)
				a, b := eng.ArrivalAtBaseNode(dec, n), eng.ArrivalAtBaseNode(view, n)
				if c := eng.ArrivalAtBaseNode(&scan, n); c != b && !(math.IsInf(float64(c), 1) && math.IsInf(float64(b), 1)) {
					t.Fatalf("node %d: indexed view %v scanned view %v", v, b, c)
				}
				checked++
				if a != b && !(math.IsInf(float64(a), 1) && math.IsInf(float64(b), 1)) {
					t.Fatalf("node %d: decoded %v view %v", v, a, b)
				}
				if a != f32Inf {
					finite++
				}
			}
			if finite == 0 {
				t.Logf("origin %v secs %v: nothing reached among %d checked", o, secs, checked)
				continue
			}
			totalFinite += finite
		}
	}

	if totalFinite < 1000 {
		t.Fatalf("only %d reached nodes compared: the test proves nothing", totalFinite)
	}
	blob := eng.EncodeLabels(eng.QueryLabels(51.4545, -2.5879, 720))
	bad := append([]byte(nil), blob...)
	bad[4] ^= 0xff
	if _, err := eng.ViewLabels(bad); err == nil {
		t.Fatal("view accepted a blob from a different partition build")
	}
	for cut := 1; cut < len(blob); cut += 7 {
		_, derr := eng.DecodeLabels(blob[:cut])
		_, verr := eng.ViewLabels(blob[:cut])
		if (derr == nil) != (verr == nil) {
			t.Fatalf("cut at %d: decode err %v, view err %v", cut, derr, verr)
		}
	}
}
