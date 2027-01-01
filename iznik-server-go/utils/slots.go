package utils

import "time"

// Slots lets a few requests of one heavy kind run at once. The rest wait a moment for a place, and
// the caller decides what to answer when none comes free.
type Slots struct {
	places chan struct{}
	wait   time.Duration
}

func NewSlots(n int, wait time.Duration) *Slots {
	return &Slots{places: make(chan struct{}, n), wait: wait}
}

// Take waits for a place. When ok is true the caller has one, and gives it back with release.
func (s *Slots) Take() (release func(), ok bool) {
	timer := time.NewTimer(s.wait)
	defer timer.Stop()
	select {
	case s.places <- struct{}{}:
		return func() { <-s.places }, true
	case <-timer.C:
		return nil, false
	}
}
