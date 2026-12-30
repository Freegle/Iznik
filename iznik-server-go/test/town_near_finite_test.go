package test

import (
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTownNearRefusesMinutesThatAreNotFinite(t *testing.T) {
	for _, m := range []string{"NaN", "nan", "Inf", "%2BInf", "-Inf", "infinity"} {
		resp, err := getApp().Test(httptest.NewRequest("GET", "/api/town/near?lat=52.3&lng=-0.7&minutes="+m, nil), 30000)
		require.NoError(t, err)
		assert.Equal(t, 400, resp.StatusCode, m)
	}
}
