package utils

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestRunRecoveredReportsAPanic(t *testing.T) {
	assert.True(t, RunRecovered("test", func() { panic("boom") }))
	assert.True(t, RunRecovered("test", func() { panic(errors.New("boom")) }))
	assert.False(t, RunRecovered("test", func() {}))
}

func TestSafeGoSurvivesAPanic(t *testing.T) {
	done := make(chan struct{})
	SafeGo("test", func() {
		defer close(done)
		var m map[string]int
		m["x"] = 1
	})
	<-done
}
