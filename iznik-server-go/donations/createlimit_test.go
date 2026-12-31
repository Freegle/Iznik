package donations

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestHourlyLimiterCountsPerMemberPerHour(t *testing.T) {
	l := newHourlyLimiter(2)
	now := time.Date(2026, 12, 31, 10, 15, 0, 0, time.UTC)

	assert.True(t, l.allow(1, now))
	assert.True(t, l.allow(1, now))
	assert.False(t, l.allow(1, now))
	assert.True(t, l.allow(2, now), "another member has their own count")
	assert.True(t, l.allow(1, now.Add(time.Hour)), "the count starts again the next hour")
}

func TestHourlyLimiterMemoryIsBounded(t *testing.T) {
	l := newHourlyLimiter(1)
	l.maxSize = 2
	now := time.Date(2026, 12, 31, 10, 15, 0, 0, time.UTC)

	l.allow(1, now)
	l.allow(2, now)
	assert.True(t, l.allow(3, now), "a full table lets a new member through")
	assert.Equal(t, 2, len(l.counts))

	assert.True(t, l.allow(3, now.Add(time.Hour)), "old hours are dropped to make room")
	assert.Equal(t, 1, len(l.counts))
}
