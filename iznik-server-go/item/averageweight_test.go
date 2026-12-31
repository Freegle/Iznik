package item

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"gorm.io/gorm"
)

func TestPopulationAverageWeightIsReadOnceAnHour(t *testing.T) {
	reads := 0
	saved := readAverageWeight
	readAverageWeight = func(*gorm.DB) float64 {
		reads++
		return 2.5
	}
	averageWeightUntil = time.Time{}
	defer func() {
		readAverageWeight = saved
		averageWeightUntil = time.Time{}
	}()

	assert.Equal(t, 2.5, populationAverageWeight(nil))
	assert.Equal(t, 2.5, populationAverageWeight(nil))
	assert.Equal(t, 1, reads)

	averageWeightUntil = time.Now().Add(-time.Second)
	populationAverageWeight(nil)
	assert.Equal(t, 2, reads)
}
