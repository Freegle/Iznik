package utils

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestSlotsLetAFewInAndTurnTheRestAway(t *testing.T) {
	s := NewSlots(2, 10*time.Millisecond)
	first, ok := s.Take()
	assert.True(t, ok)
	second, ok := s.Take()
	assert.True(t, ok)

	_, ok = s.Take()
	assert.False(t, ok, "both places are taken")

	first()
	third, ok := s.Take()
	assert.True(t, ok, "a place given back can be taken again")
	second()
	third()
}

func TestSlotsWaitForAPlaceToComeFree(t *testing.T) {
	s := NewSlots(1, 5*time.Second)
	first, ok := s.Take()
	assert.True(t, ok)
	time.AfterFunc(30*time.Millisecond, first)

	started := time.Now()
	second, ok := s.Take()
	assert.True(t, ok)
	assert.Less(t, time.Since(started), 4*time.Second)
	second()
}
