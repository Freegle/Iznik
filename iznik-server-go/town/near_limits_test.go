package town

import (
	"testing"
	"time"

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
