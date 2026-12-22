package test

import (
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/freegle/iznik-server-go/utils"
	"github.com/stretchr/testify/assert"
)

// Support is only refused when an Admin account is involved, so the refusal says that rather than
// telling them to ask Support.
func TestCreateMergeRefusalForSupportNamesTheAdminAccount(t *testing.T) {
	prefix := uniquePrefix("mergesupportadmin")
	supportID := CreateTestUser(t, prefix+"_support", utils.SYSTEMROLE_SUPPORT)
	_, token := CreateTestSession(t, supportID)

	member := CreateTestUser(t, prefix+"_member", utils.SYSTEMROLE_USER)
	admin := CreateTestUser(t, prefix+"_admin", utils.SYSTEMROLE_ADMIN)

	body := fmt.Sprintf(`{"user1":%d,"user2":%d,"email":false}`, member, admin)
	req := httptest.NewRequest("PUT", "/api/merge?jwt="+token, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req)
	assert.Equal(t, 403, resp.StatusCode)
	assert.Contains(t, string(rsp(resp)), "Only an Admin can merge an Admin account")
}
