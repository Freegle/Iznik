package main

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"math"
	"net/http/httptest"
	"testing"
)

// originChainAt is where the origin chain node sits in an encoded label:
// magic (4), partition fingerprint (8), T (4), then the node id (4).
const originChainAt = 16

// encodedLabelWithOriginChain returns a real stored label whose origin sits
// part-way along a chain, so its origin chain field is set.
func encodedLabelWithOriginChain(t *testing.T, eng *ReachEngine) []byte {
	t.Helper()
	for _, p := range [][2]float64{{51.4545, -2.5879}, {51.46, -2.60}, {51.45, -2.57}, {51.47, -2.58}, {51.44, -2.59}, {51.455, -2.61}} {
		lbl := eng.QueryLabels(p[0], p[1], 720)
		if lbl.originChain != 0 {
			return eng.EncodeLabels(lbl)
		}
	}
	for n := 1; n < len(eng.G.Nodes); n++ {
		if eng.Ov.ChainA(NodeID(n)) != 0 {
			return eng.EncodeLabels(eng.QueryLabelsFromNode(NodeID(n), 720))
		}
	}
	t.Fatal("no chain node in the test graph")
	return nil
}

func TestStoredLabelWithOriginChainRoundTrips(t *testing.T) {
	if testing.Short() {
		t.Skip("short mode")
	}
	_, eng := buildBristolEngine(t)
	blob := encodedLabelWithOriginChain(t, eng)
	if binary.LittleEndian.Uint32(blob[originChainAt:]) == 0 {
		t.Fatal("label has no origin chain")
	}
	if _, err := eng.DecodeLabels(blob); err != nil {
		t.Fatalf("DecodeLabels refused a real label: %v", err)
	}
	if _, err := eng.ViewLabels(blob); err != nil {
		t.Fatalf("ViewLabels refused a real label: %v", err)
	}
}

func TestLabelsRefuseOriginChainNotInGraph(t *testing.T) {
	if testing.Short() {
		t.Skip("short mode")
	}
	_, eng := buildBristolEngine(t)
	blob := encodedLabelWithOriginChain(t, eng)

	// A junction (not an absorbed chain node) and a node beyond the graph.
	junction := uint32(0)
	for n := 1; n < len(eng.G.Nodes); n++ {
		if eng.Ov.IdxOf(NodeID(n)) != 0 {
			junction = uint32(n)
			break
		}
	}
	for _, v := range []uint32{0xFFFFFFFF, uint32(len(eng.Ov.Ref)), junction} {
		b := append([]byte(nil), blob...)
		binary.LittleEndian.PutUint32(b[originChainAt:], v)
		if _, err := eng.DecodeLabels(b); err == nil {
			t.Errorf("DecodeLabels accepted origin chain %d", v)
		}
		if _, err := eng.ViewLabels(b); err == nil {
			t.Errorf("ViewLabels accepted origin chain %d", v)
		}
	}
}

func TestReachSearchesRefuseNonFiniteOrHugeLimits(t *testing.T) {
	if testing.Short() {
		t.Skip("short mode")
	}
	_, eng := buildBristolEngine(t)
	origin := nearestDriveNode(eng.G, 51.4545, -2.5879)
	good := eng.QueryLabelsFromNode(origin, 720)
	if len(good.Reached) == 0 {
		t.Fatal("a 12-minute label reached nothing")
	}
	for _, lim := range []float32{float32(math.NaN()), float32(math.Inf(1)), maxSearchSeconds * 2} {
		if n := len(eng.QueryLabelsFromNode(origin, lim).Reached); n != 0 {
			t.Errorf("QueryLabelsFromNode(%v) reached %d regions", lim, n)
		}
		if n := len(eng.ReachedNodes(good, lim)); n != 0 {
			t.Errorf("ReachedNodes(%v) returned %d nodes", lim, n)
		}
	}
}

func TestReachRoutesRefuseBadInput(t *testing.T) {
	if testing.Short() {
		t.Skip("short mode")
	}
	g, eng := buildBristolEngine(t)
	prev := reachEngine()
	setReachLive(eng)
	defer func() { setReachLive(prev) }()
	app := newApp(g, "", false)

	for _, m := range []string{"NaN", "Inf", "0", "241"} {
		resp, err := app.Test(httptest.NewRequest("GET", "/v1/reach-labels?lat=51.4545&lng=-2.5879&minutes="+m, nil), 30000)
		if err != nil || resp.StatusCode != 400 {
			t.Errorf("reach-labels minutes=%s: err=%v status=%v, want 400", m, err, resp.StatusCode)
		}
	}

	blob := encodedLabelWithOriginChain(t, eng)
	binary.LittleEndian.PutUint32(blob[originChainAt:], 0xFFFFFFFF)
	body, _ := json.Marshal(map[string]interface{}{
		"labels": base64.StdEncoding.EncodeToString(blob),
		"points": []map[string]float64{{"lat": 51.4545, "lng": -2.5879}, {"lat": 51.46, "lng": -2.60}},
	})
	req := httptest.NewRequest("POST", "/v1/reach-arrival", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := app.Test(req, 30000)
	if err != nil || resp.StatusCode != 400 {
		t.Errorf("reach-arrival with a forged label: err=%v status=%v, want 400", err, resp.StatusCode)
	}
}
