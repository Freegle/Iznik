package utils

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"log"
	"math"
	"os"
	"sync"

	"github.com/tidwall/geodesic"
)

// BlurKeyEnv names the secret that decides where a blurred point goes. It has the same value on every API
// server and for the batch, and is never committed. Changing it moves every blurred point.
const BlurKeyEnv = "LOCATION_BLUR_KEY"

// blurMetres is how far a location is moved: by between half and one and a half times this.
const blurMetres = 400

// BlurMarginLat and BlurMarginLng are further than a point can be moved anywhere in the UK and Ireland,
// in degrees, rounding included. An area search reads this much more than it was asked for, and then keeps the
// posts whose blurred point is inside.
const (
	BlurMarginLat = 0.008
	BlurMarginLng = 0.015
)

var warnNoBlurKey sync.Once

// blurSum is the same for a person and place every time, and depends on the key. The place is taken to three
// decimals, so the same address stored with more or fewer digits gives the same answer. False without a key.
func blurSum(owner uint64, lat, lng float64) ([sha256.Size]byte, bool) {
	var sum [sha256.Size]byte
	key := os.Getenv(BlurKeyEnv)
	if key == "" {
		warnNoBlurKey.Do(func() {
			log.Printf("%s is not set: locations are shown to the nearest kilometre or so", BlurKeyEnv)
		})
		return sum, false
	}
	mac := hmac.New(sha256.New, []byte(key))
	fmt.Fprintf(mac, "blur1|%d|%.3f|%.3f", owner, lat, lng)
	copy(sum[:], mac.Sum(nil))
	return sum, true
}

// unit turns eight bytes into a number from 0 up to 1.
func unit(b []byte) float64 {
	return float64(binary.BigEndian.Uint64(b)>>11) / (1 << 53)
}

// ShownPoint is where a location is shown to anybody else: moved in a direction and by a distance that depend on
// the key, whose it is and where it is. owner is the member who lives there, or who wrote the post.
//
// There is ONE shown point for a person and place, and it depends on nothing else. Every place that shows a
// location uses this, and whatever is worked out from a location for somebody else (a distance, a region, whether
// it is inside an area) is worked out from this. Do not choose another point with the help of the real location,
// for instance one on the same side of a river: which point was chosen would then say where the real one is.
//
// Without a key the location is rounded to a grid instead.
func ShownPoint(owner uint64, lat, lng float64) (float64, float64) {
	// (0,0) is not a real location - it's what an unset/unresolved lat/lng (e.g. an
	// email post whose subject location couldn't be geocoded, stored NULL and read
	// back as 0) collapses to. Moving it would step off Null Island to ~(0.004, 0),
	// fabricating a fake location that then reads as "outside the UK" (ModMessage.vue
	// outsideUK bbox check) and hides the "add a postcode" edit prompt. Leave it at
	// (0,0) so downstream can treat it as "no location known" (Discourse #9865).
	if lat == 0 && lng == 0 {
		return 0, 0
	}

	// Some old posts have invalid lat/lng values, which would result in us returning NaN.
	if !(lat <= 90 && lat >= -90 && lng <= 180 && lng >= -180) {
		// Use the center of Britain.  Dunsop Bridge has lovely ducks.
		lat = 53.945
		lng = -2.5209
	}

	sum, ok := blurSum(owner, lat, lng)
	if !ok {
		return math.Round(lat*100) / 100, math.Round(lng*100) / 100
	}

	// The square root spreads the points evenly over the ring.
	var toLat, toLng float64
	geodesic.WGS84.Direct(lat, lng, 360*unit(sum[0:8]), blurMetres*math.Sqrt(0.25+2*unit(sum[8:16])), &toLat, &toLng, nil)

	// Don't return pointless precision.
	return math.Round(toLat*1000) / 1000, math.Round(toLng*1000) / 1000
}
