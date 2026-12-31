package test

import (
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The load balancer lets a moderator's address off its limits for a while, and knows who is a moderator
// only from this header (haproxy.cfg, table moderators).
func TestAnswersToModeratorsSayTheirRole(t *testing.T) {
	prefix := uniquePrefix("RoleHeader")

	for _, role := range []string{"Moderator", "Support", "Admin", "User"} {
		userID := CreateTestUser(t, prefix+"_"+role, role)
		_, token := CreateTestSession(t, userID)

		resp, err := getApp().Test(httptest.NewRequest("GET", "/api/session?jwt="+token, nil), 10000)
		require.NoError(t, err)
		assert.Equal(t, 200, resp.StatusCode)

		want := role
		if role == "User" {
			want = ""
		}
		assert.Equal(t, want, resp.Header.Get("X-User-Role"), role)
	}

	resp, err := getApp().Test(httptest.NewRequest("GET", "/api/online", nil))
	require.NoError(t, err)
	assert.Equal(t, "", resp.Header.Get("X-User-Role"), "nobody signed in")
}
