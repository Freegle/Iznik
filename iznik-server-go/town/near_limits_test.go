package town

import (
	"encoding/json"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/freegle/iznik-server-go/density"
	"github.com/gofiber/fiber/v2"
	"github.com/stretchr/testify/assert"
)

func TestNearRoutesNoFurtherThanTheTopOfAnySlider(t *testing.T) {
	assert.Equal(t, 20.0, nearMinutes(20, 20))
	assert.Equal(t, 45.0, nearMinutes(45, 20), "the outbound slider goes to 45 for everyone")
	assert.Equal(t, 45.0, nearMinutes(120, 20))
	assert.Equal(t, 45.0, nearMinutes(1e9, 30))
}

func TestNearGivesUpWhenTheRoutingSlotsAreFull(t *testing.T) {
	var releases []func()
	for i := 0; i < nearMaxConcurrent; i++ {
		release, ok := nearSlot()
		assert.True(t, ok)
		releases = append(releases, release)
	}
	_, ok := nearSlot()
	assert.False(t, ok)

	releases[0]()
	release, ok := nearSlot()
	assert.True(t, ok)
	release()
	for _, r := range releases[1:] {
		r()
	}
}

func TestNearRemembersAnswersForAMinute(t *testing.T) {
	now := time.Now()
	nearRemember("k", fiber.Map{"towns": []string{"Ely"}}, now)
	out, ok := nearCached("k", now.Add(30*time.Second))
	assert.True(t, ok)
	assert.Equal(t, []string{"Ely"}, out["towns"])
	_, ok = nearCached("k", now.Add(2*time.Minute))
	assert.False(t, ok)
}

func nearCountingCapFor(t *testing.T) *int {
	calls := 0
	old := capFor
	capFor = func(lat, lng float64) density.Result {
		calls++
		return density.Result{Band: density.BandUnknown, MaxMinutes: 30}
	}
	t.Cleanup(func() { capFor = old })
	return &calls
}

func nearGet(t *testing.T, url string) fiber.Map {
	app := fiber.New()
	app.Get("/town/near", Near)
	resp, err := app.Test(httptest.NewRequest("GET", url, nil))
	assert.NoError(t, err)
	var out fiber.Map
	assert.NoError(t, json.NewDecoder(resp.Body).Decode(&out))
	return out
}

func TestNearAnswersFromTheCacheWithoutMeasuringDensity(t *testing.T) {
	calls := nearCountingCapFor(t)
	nearRemember(nearKey(52.401, 0.262, 20, ""), fiber.Map{"towns": []string{"Ely"}, "cap_minutes": 30}, time.Now())

	out := nearGet(t, "/town/near?lat=52.401&lng=0.262&minutes=20")
	assert.Equal(t, []interface{}{"Ely"}, out["towns"])
	assert.Equal(t, 0, *calls)
}

func TestNearMeasuresNoDensityWhenTheRoutingSlotsAreFull(t *testing.T) {
	calls := nearCountingCapFor(t)
	var releases []func()
	for i := 0; i < nearMaxConcurrent; i++ {
		release, ok := nearSlot()
		assert.True(t, ok)
		releases = append(releases, release)
	}
	defer func() {
		for _, r := range releases {
			r()
		}
	}()

	out := nearGet(t, "/town/near?lat=53.123&lng=-1.456&minutes=20")
	assert.Equal(t, []interface{}{}, out["towns"])
	assert.Equal(t, 0, *calls)
}
