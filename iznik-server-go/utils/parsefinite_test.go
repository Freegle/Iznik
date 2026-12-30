package utils

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestParseFiniteFloat(t *testing.T) {
	for _, s := range []string{"NaN", "nan", "Inf", "+Inf", "-Inf", "infinity", "1e400", "abc", ""} {
		_, err := ParseFiniteFloat(s, 64)
		assert.Error(t, err, s)
	}
	v, err := ParseFiniteFloat("52.5", 64)
	assert.NoError(t, err)
	assert.Equal(t, 52.5, v)
	v, err = ParseFiniteFloat("-0.75", 32)
	assert.NoError(t, err)
	assert.InDelta(t, -0.75, v, 1e-6)
}
