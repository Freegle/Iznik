package test

import (
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/user"
	"github.com/freegle/iznik-server-go/utils"
	"github.com/stretchr/testify/assert"
)

// The Related Members badge count filters with MayMergeSidesSQL and the merge itself checks
// MayMergeAccounts. If the two ever disagree, a merge is offered that answers 403 (SR-45GNT), so
// check them against each other for every kind of caller and account.
func TestMayMergeSidesSQLAgreesWithMayMergeAccounts(t *testing.T) {
	prefix := uniquePrefix("maymergesql")
	db := database.DBConn

	account := func(name, systemrole string) uint64 {
		return CreateTestUser(t, prefix+"_"+name, systemrole)
	}

	admin := account("admin", utils.SYSTEMROLE_ADMIN)
	support := account("support", utils.SYSTEMROLE_SUPPORT)
	sysMod := account("sysmod", utils.SYSTEMROLE_MODERATOR)
	nobody := account("nobody", utils.SYSTEMROLE_USER)

	member := account("member", utils.SYSTEMROLE_USER)
	modMember := account("modmember", utils.SYSTEMROLE_MODERATOR)
	supportMember := account("supportmember", utils.SYSTEMROLE_SUPPORT)
	adminMember := account("adminmember", utils.SYSTEMROLE_ADMIN)

	callers := map[string]uint64{"admin": admin, "support": support, "moderator": sysMod, "plain member": nobody}
	targets := map[string]uint64{
		"member": member, "moderator account": modMember, "support account": supportMember, "admin account": adminMember,
		"own account": sysMod,
	}

	sqlSays := func(myid, a, b uint64) bool {
		cond, args := user.MayMergeSidesSQL(myid, "u1", "u2")
		var n int64
		db.Raw("SELECT COUNT(*) FROM users u1 INNER JOIN users u2 ON u2.id = ? WHERE u1.id = ? AND "+cond,
			append([]interface{}{b, a}, args...)...).Scan(&n)
		return n == 1
	}

	allowedSomewhere, refusedSomewhere := false, false
	for callerName, caller := range callers {
		for aName, a := range targets {
			for bName, b := range targets {
				if a == b {
					continue
				}
				want := user.MayMergeAccounts(caller, a, b)
				allowedSomewhere = allowedSomewhere || want
				refusedSomewhere = refusedSomewhere || !want
				assert.Equal(t, want, sqlSays(caller, a, b), "%s merging %s with %s", callerName, aName, bName)
			}
		}
	}

	assert.True(t, allowedSomewhere && refusedSomewhere, "the cases should cover both answers")
}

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
