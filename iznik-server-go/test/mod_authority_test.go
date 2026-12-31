package test

import (
	"bytes"
	json2 "encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/utils"
	"github.com/stretchr/testify/assert"
)

// memberCall sends a JSON request to /api/memberships and returns the status and body.
func memberCall(t *testing.T, method, token string, body map[string]interface{}) (int, string) {
	t.Helper()
	s, _ := json2.Marshal(body)
	req := httptest.NewRequest(method, "/api/memberships?jwt="+token, bytes.NewBuffer(s))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, 60000)
	assert.NoError(t, err)
	return resp.StatusCode, string(rsp(resp))
}

// directMerge asks POST /api/user action=Merge and returns the status and body.
func directMerge(t *testing.T, token string, id1, id2 uint64) (int, string) {
	t.Helper()
	s, _ := json2.Marshal(map[string]interface{}{"action": "Merge", "id1": id1, "id2": id2})
	req := httptest.NewRequest("POST", "/api/user?jwt="+token, bytes.NewBuffer(s))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, 60000)
	assert.NoError(t, err)
	return resp.StatusCode, string(rsp(resp))
}

// volunteers makes a community with an Owner and a Moderator, and returns their ids and tokens.
func volunteers(t *testing.T, name string) (groupID, owner uint64, ownerToken string, mod uint64, modToken string) {
	prefix := uniquePrefix(name)
	groupID = CreateTestGroup(t, prefix)
	owner = CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_MODERATOR)
	mod = CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
	CreateTestMembership(t, owner, groupID, utils.ROLE_OWNER)
	CreateTestMembership(t, mod, groupID, utils.ROLE_MODERATOR)
	_, ownerToken = CreateTestSession(t, owner)
	_, modToken = CreateTestSession(t, mod)
	return
}

func isBanned(userID, groupID uint64) bool {
	var n int64
	database.DBConn.Raw("SELECT COUNT(*) FROM users_banned WHERE userid = ? AND groupid = ?", userID, groupID).Scan(&n)
	return n > 0
}

// --- Who may change, remove or ban a volunteer ---

func TestModeratorCannotDemoteAnOwner(t *testing.T) {
	groupID, owner, _, _, modToken := volunteers(t, "auth_demote")

	resp := patchMembershipRole(t, modToken, groupID, owner, utils.ROLE_MEMBER)
	assert.Equal(t, 403, resp.StatusCode)
	assert.Contains(t, string(rsp(resp)), "Only an owner")
	assert.Equal(t, utils.ROLE_OWNER, getActualRole(groupID, owner))
}

func TestModeratorCannotRemoveOrBanAnOwner(t *testing.T) {
	groupID, owner, _, _, modToken := volunteers(t, "auth_remove")

	for _, action := range []string{"Delete Approved Member", "Reject", "Ban"} {
		status, body := memberCall(t, "POST", modToken, map[string]interface{}{"userid": owner, "groupid": groupID, "action": action})
		assert.Equal(t, 403, status, action)
		assert.Contains(t, body, "Only an owner", action)
	}

	status, _ := memberCall(t, "DELETE", modToken, map[string]interface{}{"userid": owner, "groupid": groupID, "ban": true})
	assert.Equal(t, 403, status, "ban through DELETE")
	status, _ = memberCall(t, "DELETE", modToken, map[string]interface{}{"userid": owner, "groupid": groupID})
	assert.Equal(t, 403, status, "removal through DELETE")

	assert.Equal(t, utils.ROLE_OWNER, getActualRole(groupID, owner), "the Owner is still an Owner")
	assert.False(t, isBanned(owner, groupID))
}

func TestOwnerAndSupportMayDemoteAnOwner(t *testing.T) {
	groupID, owner, ownerToken, _, _ := volunteers(t, "auth_owner_demote")
	prefix := uniquePrefix("auth_owner_demote2")
	owner2 := CreateTestUser(t, prefix+"_owner2", utils.SYSTEMROLE_MODERATOR)
	CreateTestMembership(t, owner2, groupID, utils.ROLE_OWNER)

	resp := patchMembershipRole(t, ownerToken, groupID, owner2, utils.ROLE_MEMBER)
	assert.Equal(t, 200, resp.StatusCode, "an Owner may demote another Owner")

	support := CreateTestUser(t, prefix+"_support", utils.SYSTEMROLE_SUPPORT)
	_, supportToken := CreateTestSession(t, support)
	resp = patchMembershipRole(t, supportToken, groupID, owner, utils.ROLE_MEMBER)
	assert.Equal(t, 200, resp.StatusCode, "Support may demote an Owner")
}

func TestModeratorMayStillRemoveAModeratorAndAMember(t *testing.T) {
	groupID, _, _, _, modToken := volunteers(t, "auth_mod_mod")
	prefix := uniquePrefix("auth_mod_mod2")
	mod2 := CreateTestUser(t, prefix+"_mod2", utils.SYSTEMROLE_MODERATOR)
	member := CreateTestUser(t, prefix+"_member", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, mod2, groupID, utils.ROLE_MODERATOR)
	CreateTestMembership(t, member, groupID, utils.ROLE_MEMBER)

	status, _ := memberCall(t, "DELETE", modToken, map[string]interface{}{"userid": mod2, "groupid": groupID})
	assert.Equal(t, 200, status, "a Moderator removing a Moderator")
	status, _ = memberCall(t, "POST", modToken, map[string]interface{}{"userid": member, "groupid": groupID, "action": "Ban"})
	assert.Equal(t, 200, status, "a Moderator banning a member")
	t.Cleanup(func() { database.DBConn.Exec("DELETE FROM users_banned WHERE userid = ?", member) })
}

// --- Merging a moderator's own account ---

func TestModeratorCannotMergeTheirOwnAccountDirectly(t *testing.T) {
	groupID, _, _, mod, modToken := volunteers(t, "auth_merge_own")
	prefix := uniquePrefix("auth_merge_own2")
	second := CreateTestUser(t, prefix+"_second", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, second, groupID, utils.ROLE_MEMBER)

	status, body := directMerge(t, modToken, second, mod)
	assert.Equal(t, 403, status)
	assert.Contains(t, body, "Settings")
	assert.True(t, userExists(second), "nothing was merged")

	status, _ = directMerge(t, modToken, mod, second)
	assert.Equal(t, 403, status, "nor the other way round")

}

// An offer that one account agrees to goes through a week later when the other account has not answered, so a
// moderator's own account can't be offered either.
func TestModeratorCannotOfferToMergeTheirOwnAccount(t *testing.T) {
	groupID, _, _, mod, modToken := volunteers(t, "auth_offer_own")
	prefix := uniquePrefix("auth_offer_own2")
	second := CreateTestUser(t, prefix+"_second", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, second, groupID, utils.ROLE_MEMBER)
	third := CreateTestUser(t, prefix+"_third", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, third, groupID, utils.ROLE_MEMBER)

	offer := func(token string, a, b uint64) (int, string) {
		req := httptest.NewRequest("PUT", "/api/merge?jwt="+token, strings.NewReader(fmt.Sprintf(`{"user1":%d,"user2":%d,"email":false}`, a, b)))
		req.Header.Set("Content-Type", "application/json")
		resp, err := getApp().Test(req, 60000)
		assert.NoError(t, err)
		return resp.StatusCode, string(rsp(resp))
	}
	offers := func(a, b uint64) (n int64) {
		database.DBConn.Table("merges").Where("(user1 = ? AND user2 = ?) OR (user1 = ? AND user2 = ?)", a, b, b, a).Count(&n)
		return n
	}

	for _, pair := range [][2]uint64{{mod, second}, {second, mod}} {
		status, said := offer(modToken, pair[0], pair[1])
		assert.Equal(t, 403, status, said)
		assert.Contains(t, said, "Settings")
	}
	assert.Zero(t, offers(mod, second), "nobody is asked")

	status, said := offer(modToken, second, third)
	assert.Equal(t, 200, status, said)
	assert.EqualValues(t, 1, offers(second, third), "two members can still be asked")

	support := CreateTestUser(t, prefix+"_support", utils.SYSTEMROLE_SUPPORT)
	_, supportToken := CreateTestSession(t, support)
	status, said = offer(supportToken, support, second)
	assert.Equal(t, 200, status, "Support may, as for a direct merge: "+said)
}

func TestModeratorMayStillMergeTwoMembers(t *testing.T) {
	groupID, _, _, _, modToken := volunteers(t, "auth_merge_members")
	prefix := uniquePrefix("auth_merge_members2")
	a := CreateTestUser(t, prefix+"_a", utils.SYSTEMROLE_USER)
	b := CreateTestUser(t, prefix+"_b", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, a, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, b, groupID, utils.ROLE_MEMBER)

	status, _ := directMerge(t, modToken, a, b)
	assert.Equal(t, 200, status)
}

func TestCombiningAnOfferFollowsTheDirectMergeRule(t *testing.T) {
	id, _, a, b, mod, token := referredOffer(t, "auth_offer_combine")
	// The second account is the moderator's own.
	db := database.DBConn
	db.Exec("UPDATE merges SET user2 = ?, keepuser = ? WHERE id = ?", mod, mod, id)
	db.Exec("DELETE FROM users_related WHERE user1 = LEAST(?, ?) AND user2 = GREATEST(?, ?)", a, b, a, b)
	db.Exec("INSERT INTO users_related (user1, user2, notified) VALUES (LEAST(?, ?), GREATEST(?, ?), 0)", a, mod, a, mod)

	resp, _ := getApp().Test(httptest.NewRequest("GET", "/api/memberships?collection=Related&jwt="+token, nil), 60000)
	var pairs []map[string]interface{}
	json2.Unmarshal(rsp(resp), &pairs)
	found := false
	for _, p := range pairs {
		if offer, ok := p["offer"].(map[string]interface{}); ok && uint64(offer["id"].(float64)) == id {
			found = true
			assert.Equal(t, false, offer["maycombine"], "the card does not offer what the server refuses")
		}
	}
	assert.True(t, found, "the waiting offer is still listed")

	status, said := decide(t, id, token, "Approve")
	assert.Equal(t, 403, status, said)
	assert.True(t, userExists(a) && userExists(mod))

	status, _ = decide(t, id, token, "Decline")
	assert.Equal(t, 200, status, "keeping them apart is still the volunteer's call")
}
