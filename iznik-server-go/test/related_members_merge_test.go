package test

import (
	json2 "encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/group"
	"github.com/freegle/iznik-server-go/user"
	"github.com/freegle/iznik-server-go/utils"
	"github.com/stretchr/testify/assert"
)

// The Related Members list filters with MayMergeSidesSQL and the merge itself checks
// MayMergeAccounts. If the two ever disagree, the list offers a merge that answers 403
// (SR-45GNT), so check them against each other for every kind of caller and account.
func TestMayMergeSidesSQLAgreesWithMayMergeAccounts(t *testing.T) {
	prefix := uniquePrefix("maymergesql")
	db := database.DBConn

	modded := CreateTestGroup(t, prefix+"_g")
	elsewhere := CreateTestGroup(t, prefix+"_h")

	account := func(name, systemrole string) uint64 {
		return CreateTestUser(t, prefix+"_"+name, systemrole)
	}

	admin := account("admin", utils.SYSTEMROLE_ADMIN)
	support := account("support", utils.SYSTEMROLE_SUPPORT)
	sysMod := account("sysmod", utils.SYSTEMROLE_MODERATOR)
	groupMod := account("groupmod", utils.SYSTEMROLE_USER)
	nobody := account("nobody", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, sysMod, modded, utils.ROLE_MODERATOR)
	CreateTestMembership(t, groupMod, modded, utils.ROLE_OWNER)

	member := account("member", utils.SYSTEMROLE_USER)
	modMember := account("modmember", utils.SYSTEMROLE_MODERATOR)
	supportMember := account("supportmember", utils.SYSTEMROLE_SUPPORT)
	adminMember := account("adminmember", utils.SYSTEMROLE_ADMIN)
	for _, id := range []uint64{member, modMember, supportMember, adminMember} {
		CreateTestMembership(t, id, modded, utils.ROLE_MEMBER)
	}
	outsider := account("outsider", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, outsider, elsewhere, utils.ROLE_MEMBER)
	banned := account("banned", utils.SYSTEMROLE_USER)
	db.Exec("INSERT INTO users_banned (userid, groupid, byuser, date) VALUES (?, ?, ?, NOW())", banned, modded, groupMod)
	t.Cleanup(func() { db.Exec("DELETE FROM users_banned WHERE userid = ?", banned) })

	callers := map[string]uint64{"admin": admin, "support": support, "system moderator": sysMod, "community owner": groupMod, "plain member": nobody}
	targets := map[string]uint64{
		"member": member, "moderator account": modMember, "support account": supportMember, "admin account": adminMember,
		"account on another community": outsider, "banned account": banned, "own account": groupMod,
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

// SR-45GNT: one account was on a community the moderator runs and the other only on a community
// they do not. The list showed the pair, and asking about the merge answered 403. A pair is only
// listed, and counted on the badges, if this moderator may merge it.
func TestRelatedMembersOnlyListsPairsTheModeratorMayMerge(t *testing.T) {
	prefix := uniquePrefix("relmaymerge")
	db := database.DBConn

	modded := CreateTestGroup(t, prefix+"_g")
	elsewhere := CreateTestGroup(t, prefix+"_h")
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
	CreateTestMembership(t, modID, modded, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	ordered := func(a, b uint64) (uint64, uint64) {
		if a > b {
			return b, a
		}
		return a, b
	}
	member := func(name string, groups ...uint64) uint64 {
		id := CreateTestUser(t, prefix+"_"+name, utils.SYSTEMROLE_USER)
		for _, g := range groups {
			CreateTestMembership(t, id, g, utils.ROLE_MEMBER)
		}
		db.Exec("INSERT INTO users_logins (userid, type, uid) VALUES (?, 'Native', ?)", id, prefix+"_"+name+"_login")
		return id
	}
	t.Cleanup(func() { db.Exec("DELETE FROM users_logins WHERE uid LIKE ?", prefix+"_%_login") })

	onBoth := member("both", modded, elsewhere)
	onElsewhereOnly := member("elsewhere", elsewhere)
	onModded := member("modded", modded)
	alsoOnModded := member("modded2", modded)
	// A moderator may merge an account with the Moderator system role, so its pair is listed, and
	// the counts must agree.
	modAccount := member("modaccount", modded)
	db.Exec("UPDATE users SET systemrole = ? WHERE id = ?", utils.SYSTEMROLE_MODERATOR, modAccount)

	// All the pairs share an account, so the counts must count pairs, not accounts.
	cross1, cross2 := ordered(onBoth, onElsewhereOnly)
	ours1, ours2 := ordered(onBoth, onModded)
	also1, also2 := ordered(onBoth, alsoOnModded)
	withMod1, withMod2 := ordered(onBoth, modAccount)
	for _, p := range [][2]uint64{{cross1, cross2}, {ours1, ours2}, {also1, also2}, {withMod1, withMod2}} {
		db.Exec("INSERT INTO users_related (user1, user2, notified) VALUES (?, ?, 0)", p[0], p[1])
	}
	t.Cleanup(func() { db.Exec("DELETE FROM users_related WHERE user1 = ? OR user2 = ?", onBoth, onBoth) })

	for _, url := range []string{
		fmt.Sprintf("/api/memberships?collection=Related&jwt=%s", modToken),
		fmt.Sprintf("/api/memberships?collection=Related&groupid=%d&jwt=%s", modded, modToken),
	} {
		resp, err := getApp().Test(httptest.NewRequest("GET", url, nil))
		assert.NoError(t, err)
		assert.Equal(t, 200, resp.StatusCode)

		var result []map[string]interface{}
		json2.NewDecoder(resp.Body).Decode(&result)
		listed := map[[2]uint64]bool{}
		for _, entry := range result {
			listed[[2]uint64{uint64(entry["user1"].(float64)), uint64(entry["user2"].(float64))}] = true
		}
		assert.False(t, listed[[2]uint64{cross1, cross2}], "%s: one account is only on a community the moderator does not run", url)
		assert.True(t, listed[[2]uint64{ours1, ours2}], "%s: both accounts are on the moderator's community", url)
		assert.True(t, listed[[2]uint64{also1, also2}], "%s: and so are these", url)
		assert.True(t, listed[[2]uint64{withMod1, withMod2}], "%s: a Moderator account the moderator may merge", url)
	}

	work := getSessionWork(t, modToken)
	assert.Equal(t, float64(3), work["relatedmembers"].(float64), "each pair the moderator may merge is counted, and only those")

	resp, _ := getApp().Test(httptest.NewRequest("GET", "/api/group/work?jwt="+modToken, nil))
	assert.Equal(t, 200, resp.StatusCode)
	var groupWork []group.GroupWork
	json2.Unmarshal(rsp(resp), &groupWork)
	var counted int64 = -1
	for _, w := range groupWork {
		if w.Groupid == modded {
			counted = w.Relatedmembers
		}
	}
	assert.EqualValues(t, 3, counted, "the community's count agrees with the list")

	// The merge still refuses the hidden pair, and now says why.
	body := fmt.Sprintf(`{"user1":%d,"user2":%d,"email":false}`, cross1, cross2)
	req := httptest.NewRequest("PUT", "/api/merge?jwt="+modToken, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, _ = getApp().Test(req)
	assert.Equal(t, 403, resp.StatusCode)
	assert.Contains(t, string(rsp(resp)), "Ask Support to merge these two")
}

// A community moderator whose system role was never raised to Moderator is still a moderator: the
// list offers them the pair, so the offer must go through rather than answer 403.
func TestCreateMergeByCommunityModeratorWithUserSystemRole(t *testing.T) {
	prefix := uniquePrefix("mergeusermod")
	groupID := CreateTestGroup(t, prefix)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_OWNER)
	_, token := CreateTestSession(t, modID)

	a := CreateTestUser(t, prefix+"_a", utils.SYSTEMROLE_USER)
	b := CreateTestUser(t, prefix+"_b", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, a, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, b, groupID, utils.ROLE_MEMBER)

	body := fmt.Sprintf(`{"user1":%d,"user2":%d,"email":false}`, a, b)
	req := httptest.NewRequest("PUT", "/api/merge?jwt="+token, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req)
	assert.Equal(t, 200, resp.StatusCode)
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
