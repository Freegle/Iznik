package main

import (
	"math"
	"strconv"

	"github.com/gofiber/fiber/v2"
)

// maxSearchSeconds is the most any graph search will explore: twelve hours of
// driving. The largest limit a route accepts is 480 minutes (group-extent), so
// this refuses nothing a route lets through; it is a second guard for a limit
// that reaches a search some other way.
const maxSearchSeconds float32 = 12 * 60 * 60

// searchLimitOK reports whether a search limit in seconds is a finite number
// no larger than maxSearchSeconds. A NaN limit would never stop a search.
func searchLimitOK(limit float32) bool {
	return limit <= maxSearchSeconds && !math.IsNaN(float64(limit)) && !math.IsInf(float64(limit), 0)
}

// parseLimit reads a limit such as a number of minutes. It is ok only when
// the value is a finite number above 0 and no more than max.
func parseLimit(s string, max float64) (float64, bool) {
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || !(v > 0 && v <= max) {
		return 0, false
	}
	return v, true
}

// queryMinutes reads a limit from the query, returning def when it is missing
// or is not a finite number above 0 and no more than max.
func queryMinutes(c *fiber.Ctx, key string, def, max float64) float64 {
	if v, ok := parseLimit(c.Query(key), max); ok {
		return v
	}
	return def
}
