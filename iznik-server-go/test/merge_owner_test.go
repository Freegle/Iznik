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

// ownerMergeSetup makes a community with an owner, a moderator, an owner of another community, and two
// accounts: ownerAcct is an owner of the community, member is a plain member of it.
type ownerMergeFixture struct {
	group, owner, mod, otherOwner, support, ownerAcct, member uint64
	ownerToken, modToken, otherOwnerToken, supportToken       string
}

func ownerMergeSetup(t *testing.T, name string) ownerMergeFixture {
	prefix := uniquePrefix(name)
	var f ownerMergeFixture
	f.group = CreateTestGroup(t, prefix)
	otherGroup := CreateTestGroup(t, prefix+"_other")

	f.owner = CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_MODERATOR)
	CreateTestMembership(t, f.owner, f.group, utils.ROLE_OWNER)
	f.mod = CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
	CreateTestMembership(t, f.mod, f.group, utils.ROLE_MODERATOR)
	f.otherOwner = CreateTestUser(t, prefix+"_oowner", utils.SYSTEMROLE_MODERATOR)
	CreateTestMembership(t, f.otherOwner, f.group, utils.ROLE_MODERATOR)
	CreateTestMembership(t, f.otherOwner, otherGroup, utils.ROLE_OWNER)
	f.support = CreateTestUser(t, prefix+"_support", utils.SYSTEMROLE_SUPPORT)

	f.ownerAcct = CreateTestUser(t, prefix+"_acct", utils.SYSTEMROLE_MODERATOR)
	CreateTestMembership(t, f.ownerAcct, f.group, utils.ROLE_OWNER)
	f.member = CreateTestUser(t, prefix+"_member", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, f.member, f.group, utils.ROLE_MEMBER)

	_, f.ownerToken = CreateTestSession(t, f.owner)
	_, f.modToken = CreateTestSession(t, f.mod)
	_, f.otherOwnerToken = CreateTestSession(t, f.otherOwner)
	_, f.supportToken = CreateTestSession(t, f.support)
	return f
}

func ownerDirectMerge(t *testing.T, token string, id1, id2 uint64) (int, string) {
	body := fmt.Sprintf(`{"action":"Merge","id1":%d,"id2":%d}`, id1, id2)
	req := httptest.NewRequest("POST", "/api/user?jwt="+token, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, 60000)
	assert.NoError(t, err)
	return resp.StatusCode, string(rsp(resp))
}

func offerMerge(t *testing.T, token string, u1, u2 uint64) (int, string) {
	body := fmt.Sprintf(`{"user1":%d,"user2":%d,"email":false}`, u1, u2)
	req := httptest.NewRequest("PUT", "/api/merge?jwt="+token, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, 60000)
	assert.NoError(t, err)
	return resp.StatusCode, string(rsp(resp))
}

func TestMergeOwnerAccountNeedsAnOwnerOfTheirCommunity(t *testing.T) {
	f := ownerMergeSetup(t, "MergeOwnerDirect")

	for who, token := range map[string]string{"a moderator": f.modToken, "an owner of another community": f.otherOwnerToken} {
		status, body := ownerDirectMerge(t, token, f.member, f.ownerAcct)
		assert.Equal(t, 403, status, who)
		assert.Contains(t, body, user.MsgOnlyOwnersMergeOwners, who)
		status, _ = ownerDirectMerge(t, token, f.ownerAcct, f.member)
		assert.Equal(t, 403, status, who+", either way round")

		status, body = offerMerge(t, token, f.member, f.ownerAcct)
		assert.Equal(t, 403, status, who+": an offer")
		assert.Contains(t, body, user.MsgOnlyOwnersMergeOwners)
	}
	assert.True(t, userExists(f.member))
	assert.True(t, userExists(f.ownerAcct))

	status, body := offerMerge(t, f.ownerToken, f.member, f.ownerAcct)
	assert.Equal(t, 200, status, body)

	status, body = ownerDirectMerge(t, f.ownerToken, f.member, f.ownerAcct)
	assert.Equal(t, 200, status, "an owner of the community: "+body)
	assert.False(t, userExists(f.member))
}

func TestMergeOwnerAccountBySupport(t *testing.T) {
	f := ownerMergeSetup(t, "MergeOwnerSupport")
	status, body := ownerDirectMerge(t, f.supportToken, f.member, f.ownerAcct)
	assert.Equal(t, 200, status, body)
}

// A moderator may still merge two plain members.
func TestMergeMembersByModeratorUnchanged(t *testing.T) {
	f := ownerMergeSetup(t, "MergeOwnerPlain")
	other := CreateTestUser(t, uniquePrefix("MergeOwnerPlainB"), utils.SYSTEMROLE_USER)
	CreateTestMembership(t, other, f.group, utils.ROLE_MEMBER)
	status, body := ownerDirectMerge(t, f.modToken, f.member, other)
	assert.Equal(t, 200, status, body)
}

// An offer made earlier by somebody who may not now offer it does not go ahead, even when both say yes,
// and the batch does not finish it after the week. Both close it.
func TestMergeOfferOfAnOwnerMadeByAModeratorDoesNotGoAhead(t *testing.T) {
	f := ownerMergeSetup(t, "MergeOwnerOld")
	id, secret := createTestMerge(t, f.member, f.ownerAcct, f.mod)

	status, body := answerOffer(t, id, accountKey(id, secret, f.member), f.ownerAcct, f.member, "Accept")
	assert.Equal(t, 400, status)
	assert.Equal(t, true, body["closed"])
	assert.NotNil(t, readOffer(id).Rejected)
	assert.Nil(t, readOffer(id).Accepted)

	// The batch, a week after a yes recorded before this rule.
	id2, secret2 := createTestMerge(t, f.member, f.ownerAcct, f.mod)
	database.DBConn.Exec("UPDATE merges SET agreed = NOW() - INTERVAL 8 DAY, asked = NOW() - INTERVAL 8 DAY, agreedby = ?, keepuser = ? WHERE id = ?",
		f.member, f.ownerAcct, id2)
	status, _ = completeOffer(t, id2, completeKey(id2, secret2))
	assert.Equal(t, 400, status)
	assert.NotNil(t, readOffer(id2).Rejected)
	assert.True(t, userExists(f.member))
	assert.True(t, userExists(f.ownerAcct))
}

// When an owner of the community made the offer, the members agreeing merges them, as before.
func TestMergeOfferOfAnOwnerMadeByAnOwnerGoesAhead(t *testing.T) {
	f := ownerMergeSetup(t, "MergeOwnerOK")
	id, secret := createTestMerge(t, f.member, f.ownerAcct, f.owner)
	assert.Equal(t, 200, bothSayYes(t, id, secret, f.ownerAcct, f.member))
	assert.False(t, userExists(f.member))
	assert.True(t, userExists(f.ownerAcct))
}

// A moderator cannot combine an offer that waits for a volunteer when one account is an owner; the list
// says so, and does not offer to ask about a pair with an owner in it.
func TestMergeOwnerRelatedMembersAndDecision(t *testing.T) {
	f := ownerMergeSetup(t, "MergeOwnerList")
	db := database.DBConn
	for _, u := range []uint64{f.member, f.ownerAcct} {
		db.Exec("INSERT INTO users_logins (userid, type, uid, credentials) VALUES (?, 'Native', ?, 'x')", u, fmt.Sprintf("merge-owner-%d", u))
	}
	db.Exec("INSERT INTO users_related (user1, user2, notified) VALUES (LEAST(?, ?), GREATEST(?, ?), 0)",
		f.member, f.ownerAcct, f.member, f.ownerAcct)

	_, p := pairOf(relatedList(t, f.modToken), f.member, f.ownerAcct)
	if assert.NotNil(t, p) {
		assert.Equal(t, false, p["mayask"])
		assert.Equal(t, user.MsgOnlyOwnersMergeOwners, p["whynot"])
	}
	_, p = pairOf(relatedList(t, f.ownerToken), f.member, f.ownerAcct)
	if assert.NotNil(t, p) {
		assert.Nil(t, p["mayask"], "an owner of the community may ask")
	}

	// A referred offer made by the owner.
	id, secret := createTestMerge(t, f.member, f.ownerAcct, f.owner)
	status, _ := answerOffer(t, id, accountKey(id, secret, f.member), f.ownerAcct, f.member, "Accept")
	assert.Equal(t, 200, status)
	db.Exec("UPDATE merges SET referred = NOW() WHERE id = ?", id)

	_, p = pairOf(relatedList(t, f.modToken), f.member, f.ownerAcct)
	if assert.NotNil(t, p) {
		offer := p["offer"].(map[string]interface{})
		assert.Equal(t, false, offer["maycombine"])
		assert.Equal(t, user.MsgOnlyOwnersMergeOwners, offer["whynot"])
	}

	status, said := decide(t, id, f.modToken, "Approve")
	assert.Equal(t, 403, status, said)
	assert.True(t, userExists(f.member))

	status, said = decide(t, id, f.ownerToken, "Approve")
	assert.Equal(t, 200, status, said)
	assert.False(t, userExists(f.member))
}
