package test

import (
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/utils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The delayed-mail page lists a member whose mail is being held once, with every kind of mail held for them.
func TestEmailDeferralsListsADelayedMemberOnce(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("deferrals")
	memberID := CreateTestUserWithEmail(t, prefix, prefix+"@test.com")
	supportID := CreateTestUser(t, prefix+"_support", utils.SYSTEMROLE_SUPPORT)
	_, token := CreateTestSession(t, supportID)

	for emailtype, count := range map[string]int{"digest_immediate": 3, "chat": 2} {
		require.NoError(t, db.Exec("INSERT INTO mail_suppressed_counts (userid, emailtype, count) VALUES (?, ?, ?)", memberID, emailtype, count).Error)
	}
	t.Cleanup(func() { db.Exec("DELETE FROM mail_suppressed_counts WHERE userid = ?", memberID) })

	resp, err := getApp().Test(httptest.NewRequest("GET", "/api/modtools/email/deferrals?jwt="+token, nil), 30000)
	require.NoError(t, err)
	require.Equal(t, 200, resp.StatusCode)

	var body struct {
		Members []struct {
			Userid  uint64 `json:"userid"`
			Skipped uint64 `json:"skipped"`
			Types   string `json:"types"`
		} `json:"members"`
	}
	require.NoError(t, json.Unmarshal(rsp(resp), &body))

	var mine []string
	for _, m := range body.Members {
		if m.Userid == memberID {
			mine = append(mine, m.Types)
			assert.Equal(t, uint64(5), m.Skipped)
		}
	}
	assert.Equal(t, []string{"chat, digest_immediate"}, mine)
}
