package utils

import (
	"encoding/hex"
	"math"
	"testing"

	"github.com/tidwall/geodesic"
)

const testBlurKey = "a key for the tests"

func metres(aLat, aLng, bLat, bLng float64) float64 {
	var m float64
	geodesic.WGS84.Inverse(aLat, aLng, bLat, bLng, &m, nil, nil)
	return m
}

// place is a location and whose it is.
type place struct {
	owner    uint64
	lat, lng float64
}

// somewhere is the i-th of a spread of places over the UK, each belonging to somebody different.
func somewhere(i int) place {
	return place{uint64(1000 + i), 50.1 + float64(i%97)*0.0917, -5.3 + float64(i%89)*0.0713}
}

func TestBlurDependsOnTheKeyThePersonAndThePlace(t *testing.T) {
	p := place{7, 53.4084, -2.9916}
	at := func(key string, p place) [2]float64 {
		t.Setenv(BlurKeyEnv, key)
		la, ln := ShownPoint(p.owner, p.lat, p.lng)
		return [2]float64{la, ln}
	}
	first := at(testBlurKey, p)
	if again := at(testBlurKey, p); again != first {
		t.Fatalf("the same person and place moved from %v to %v", first, again)
	}
	if at("another key", p) == first {
		t.Error("the key made no difference")
	}
	if at(testBlurKey, place{8, p.lat, p.lng}) == first {
		t.Error("somebody else at the same place was shown at the same point")
	}
}

func TestBlurIsTheSameHoweverManyDigitsThePlaceHas(t *testing.T) {
	t.Setenv(BlurKeyEnv, testBlurKey)
	stored := place{7, 53.408371, -2.991573}
	single := place{7, float64(float32(stored.lat)), float64(float32(stored.lng))}
	aLat, aLng := ShownPoint(stored.owner, stored.lat, stored.lng)
	bLat, bLng := ShownPoint(single.owner, single.lat, single.lng)
	if aLat != bLat || aLng != bLng {
		t.Errorf("%v,%v and %v,%v", aLat, aLng, bLat, bLng)
	}
}

func TestBlurStaysInTheRingAndPointsEveryWay(t *testing.T) {
	t.Setenv(BlurKeyEnv, testBlurKey)
	var near, quarter [4]int
	for i := 0; i < 2000; i++ {
		p := somewhere(i)
		la, ln := ShownPoint(p.owner, p.lat, p.lng)
		m := metres(p.lat, p.lng, la, ln)
		// Three decimals can add or take about 65 metres.
		if m < 200-70 || m > 600+70 {
			t.Fatalf("%v moved %.0f m", p, m)
		}
		if math.Abs(la-p.lat) > BlurMarginLat || math.Abs(ln-p.lng) > BlurMarginLng {
			t.Fatalf("%v moved further than an area search allows for", p)
		}
		q := 0
		if la > p.lat {
			q++
		}
		if ln > p.lng {
			q += 2
		}
		quarter[q]++
		near[int(math.Min(3, math.Max(0, (m-200)/100)))]++
	}
	for q, n := range quarter {
		if n < 400 || n > 600 {
			t.Errorf("quarter %d has %d of 2,000", q, n)
		}
	}
	// Evenly over the ring means more points further out.
	if !(near[0] < near[1] && near[1] < near[2] && near[2] < near[3]) {
		t.Errorf("by distance: %v", near)
	}
}

func TestBlurWithoutAKeyRoundsToAGrid(t *testing.T) {
	t.Setenv(BlurKeyEnv, "")
	la, ln := ShownPoint(7, 53.4084, -2.9916)
	if la != 53.41 || ln != -2.99 {
		t.Errorf("got %v,%v", la, ln)
	}
	// Everybody in the square is shown at the same point.
	if a, b := ShownPoint(8, 53.4121, -2.9877); a != la || b != ln {
		t.Errorf("a neighbour was shown at %v,%v", a, b)
	}
}

func TestBlurLeavesNoLocationAloneAndSurvivesABadOne(t *testing.T) {
	for _, key := range []string{testBlurKey, ""} {
		t.Setenv(BlurKeyEnv, key)
		if la, ln := ShownPoint(7, 0, 0); la != 0 || ln != 0 {
			t.Errorf("no location became %v,%v", la, ln)
		}
		for _, bad := range []place{{7, 200, 500}, {7, math.NaN(), 1}} {
			la, ln := ShownPoint(bad.owner, bad.lat, bad.lng)
			if m := metres(53.945, -2.5209, la, ln); !(m < 1000) {
				t.Errorf("%v became %v,%v", bad, la, ln)
			}
		}
	}
}

// The batch has the same rule in App\Support\LocationBlur, and its test has the same figures. The two may
// round the last few metres differently, because the batch keeps four decimals.
func TestBlurAgreesWithTheBatch(t *testing.T) {
	t.Setenv(BlurKeyEnv, testBlurKey)
	for _, c := range []struct {
		p    place
		want string
	}{
		{place{7, 53.4084, -2.9916}, "650fff607a2552077b6969997cc9d329e064afe676409a04d9cf65c51bb3e5d7"},
		{place{0, 51.5074, -0.1278}, "45227a53fb17c630f80c9f6148db45f2621aa0d250db315bd3a0f41e125b143e"},
		{place{123456789, 57.4778, -4.2247}, "fd4739e0e6fcf23012c06fe587d80795f70ca1f33065e3e18b58e1503570c4a3"},
	} {
		sum, ok := blurSum(c.p.owner, c.p.lat, c.p.lng)
		if got := hex.EncodeToString(sum[:]); !ok || got != c.want {
			t.Errorf("%v: %s, want %s", c.p, got, c.want)
		}
	}
}

// The same points as iznik-batch/tests/fixtures/shown_points.json.
func TestBlurGivesTheSharedPoints(t *testing.T) {
	t.Setenv(BlurKeyEnv, testBlurKey)
	for _, c := range []struct {
		p        place
		lat, lng float64
	}{
		{place{7, 53.4084, -2.9916}, 53.405, -2.988},
		{place{8, 53.4084, -2.9916}, 53.406, -2.993},
		{place{123456789, 57.4778, -4.2247}, 57.48, -4.225},
		{place{42, 50.3755, -4.1427}, 50.375, -4.146},
		{place{99, 60.153, -1.1493}, 60.148, -1.15},
		{place{1001, 51.501, -0.1416}, 51.498, -0.141},
	} {
		if la, ln := ShownPoint(c.p.owner, c.p.lat, c.p.lng); la != c.lat || ln != c.lng {
			t.Errorf("%v: %v,%v, want %v,%v", c.p, la, ln, c.lat, c.lng)
		}
	}
}
