package main

import (
	"github.com/gofiber/fiber/v2"
)

// queryLngLat reads lng and lat from the query. ok is false when either is
// missing, not a finite number, or off the globe, or when both are 0 (which is
// what a missing pair reads as).
func queryLngLat(c *fiber.Ctx) (lng, lat float64, ok bool) {
	lng = c.QueryFloat("lng", 0)
	lat = c.QueryFloat("lat", 0)
	ok = lng >= -180 && lng <= 180 && lat >= -90 && lat <= 90 && !(lng == 0 && lat == 0)
	return lng, lat, ok
}
