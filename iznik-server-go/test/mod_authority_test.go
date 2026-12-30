package test

import (
	"bytes"
	json2 "encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/user"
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

// --- What adding or banning somebody gives a moderator ---

func TestModeratorAddDoesNotMakeThemAModeratorOfThePerson(t *testing.T) {
	groupID, _, _, mod, modToken := volunteers(t, "auth_add")
	prefix := uniquePrefix("auth_add2")
	person := CreateTestUser(t, prefix+"_person", utils.SYSTEMROLE_USER)

	status, _ := memberCall(t, "PUT", modToken, map[string]interface{}{"userid": person, "groupid": groupID})
	assert.Equal(t, 200, status, "a moderator may still add somebody")
	assert.False(t, user.IsModOfUser(mod, person), "an add alone gives no say over the person")

	CreateTestMessage(t, person, groupID, prefix+" offer", 55.9533, -3.1883)
	assert.True(t, user.IsModOfUser(mod, person), "once they post there, they count")
}

func TestModeratorAddCountsOnceTheyReplyOrJoinThemselves(t *testing.T) {
	groupID, _, _, mod, modToken := volunteers(t, "auth_add_reply")
	prefix := uniquePrefix("auth_add_reply2")
	db := database.DBConn
	poster := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	replier := CreateTestUser(t, prefix+"_replier", utils.SYSTEMROLE_USER)
	joiner := CreateTestUser(t, prefix+"_joiner", utils.SYSTEMROLE_USER)
	for _, id := range []uint64{replier, joiner} {
		status, _ := memberCall(t, "PUT", modToken, map[string]interface{}{"userid": id, "groupid": groupID})
		assert.Equal(t, 200, status)
		assert.False(t, user.IsModOfUser(mod, id))
	}

	msgID := CreateTestMessage(t, poster, groupID, prefix+" offer", 55.9533, -3.1883)
	chatID := CreateTestChatRoom(t, replier, &poster, nil, utils.CHAT_TYPE_USER2USER)
	db.Exec("INSERT INTO chat_messages (chatid, userid, message, type, refmsgid, date) VALUES (?, ?, 'Is it still there?', 'Interested', ?, NOW())",
		chatID, replier, msgID)
	assert.True(t, user.IsModOfUser(mod, replier), "a reply to a post there counts")

	db.Exec("INSERT INTO memberships_history (userid, groupid, collection, added_origin) VALUES (?, ?, 'Approved', 'manual')", joiner, groupID)
	assert.True(t, user.IsModOfUser(mod, joiner), "joining it themselves counts")
}

// Somebody added and then made a volunteer may never post there. What they do as a volunteer counts too. The add and the
// change of role do not: somebody else did those.
func TestSomebodyAddedCountsOnceTheyDoSomethingThere(t *testing.T) {
	groupID, _, ownerToken, mod, _ := volunteers(t, "auth_add_acts")
	db := database.DBConn
	volunteer := CreateTestUser(t, uniquePrefix("auth_add_acts2")+"_volunteer", utils.SYSTEMROLE_USER)
	memberCall(t, "PUT", ownerToken, map[string]interface{}{"userid": volunteer, "groupid": groupID})
	status, _ := memberCall(t, "PATCH", ownerToken, map[string]interface{}{"userid": volunteer, "groupid": groupID, "role": utils.ROLE_MODERATOR})
	assert.Equal(t, 200, status)
	assert.False(t, user.IsModOfUser(mod, volunteer), "added and promoted by somebody else")

	db.Exec("INSERT INTO logs (timestamp, type, subtype, byuser, groupid) VALUES (NOW(), 'Message', 'Approved', ?, ?)", volunteer, groupID)
	assert.True(t, user.IsModOfUser(mod, volunteer), "once they have dealt with something there")
}

func TestBanGivesNoSayOverSomebodyWhoNeverUsedTheCommunity(t *testing.T) {
	groupID, _, _, mod, modToken := volunteers(t, "auth_ban")
	prefix := uniquePrefix("auth_ban2")
	db := database.DBConn
	stranger := CreateTestUser(t, prefix+"_stranger", utils.SYSTEMROLE_USER)
	addedThenBanned := CreateTestUser(t, prefix+"_added", utils.SYSTEMROLE_USER)
	former := CreateTestUser(t, prefix+"_former", utils.SYSTEMROLE_USER)
	t.Cleanup(func() {
		db.Exec("DELETE FROM users_banned WHERE userid IN (?, ?, ?)", stranger, addedThenBanned, former)
	})

	status, _ := memberCall(t, "POST", modToken, map[string]interface{}{"userid": stranger, "groupid": groupID, "action": "Ban"})
	assert.Equal(t, 200, status, "banning somebody who never joined still works")
	assert.True(t, isBanned(stranger, groupID))
	assert.False(t, user.IsModOfUser(mod, stranger))

	memberCall(t, "PUT", modToken, map[string]interface{}{"userid": addedThenBanned, "groupid": groupID})
	memberCall(t, "POST", modToken, map[string]interface{}{"userid": addedThenBanned, "groupid": groupID, "action": "Ban"})
	assert.True(t, isBanned(addedThenBanned, groupID))
	assert.False(t, user.IsModOfUser(mod, addedThenBanned), "adding and then banning does not count")

	db.Exec("INSERT INTO memberships_history (userid, groupid, collection, added_origin) VALUES (?, ?, 'Approved', 'unknown')", former, groupID)
	memberCall(t, "POST", modToken, map[string]interface{}{"userid": former, "groupid": groupID, "action": "Ban"})
	assert.True(t, user.IsModOfUser(mod, former), "a ban of a former member counts")
}

func TestOrdinaryRippledAndImplicitMembershipsStillCount(t *testing.T) {
	groupID, _, _, mod, _ := volunteers(t, "auth_ordinary")
	prefix := uniquePrefix("auth_ordinary2")
	db := database.DBConn

	ordinary := CreateTestUser(t, prefix+"_ordinary", utils.SYSTEMROLE_USER)
	rippled := CreateTestUser(t, prefix+"_rippled", utils.SYSTEMROLE_USER)
	implicit := CreateTestUser(t, prefix+"_implicit", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, ordinary, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, rippled, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, implicit, groupID, utils.ROLE_MEMBER)
	db.Exec("UPDATE memberships SET rippled = 1, added_origin = 'rippled' WHERE userid = ?", rippled)
	db.Exec("UPDATE memberships SET implicit = 1, added_origin = 'tn_unaddressed' WHERE userid = ?", implicit)

	for name, id := range map[string]uint64{"ordinary": ordinary, "rippled": rippled, "implicit": implicit} {
		assert.True(t, user.IsModOfUser(mod, id), name)
	}

	outsider := CreateTestUser(t, prefix+"_outsider", utils.SYSTEMROLE_USER)
	assert.False(t, user.IsModOfUser(mod, outsider), "no link at all")
}

func TestPendingModeratorRowGivesNoSay(t *testing.T) {
	prefix := uniquePrefix("auth_pending")
	groupID := CreateTestGroup(t, prefix)
	mod := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	member := CreateTestUser(t, prefix+"_member", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, mod, groupID, utils.ROLE_MODERATOR)
	CreateTestMembership(t, member, groupID, utils.ROLE_MEMBER)
	database.DBConn.Exec("UPDATE memberships SET collection = 'Pending' WHERE userid = ? AND groupid = ?", mod, groupID)

	assert.False(t, user.IsModOfUser(mod, member))
}

func TestAddedPersonsChatsStayPrivate(t *testing.T) {
	groupID, _, _, _, modToken := volunteers(t, "auth_chat")
	prefix := uniquePrefix("auth_chat2")
	person := CreateTestUser(t, prefix+"_person", utils.SYSTEMROLE_USER)
	friend := CreateTestUser(t, prefix+"_friend", utils.SYSTEMROLE_USER)
	chatID := CreateTestChatRoom(t, person, &friend, nil, utils.CHAT_TYPE_USER2USER)
	CreateTestChatMessage(t, chatID, person, "See you at the station")

	memberCall(t, "PUT", modToken, map[string]interface{}{"userid": person, "groupid": groupID})

	req := httptest.NewRequest("GET", fmt.Sprintf("/api/chatmessages?roomid=%d&jwt=%s", chatID, modToken), nil)
	resp, _ := getApp().Test(req, 60000)
	assert.NotEqual(t, 200, resp.StatusCode, "a chat between two people is not opened by adding one of them")

	CreateTestMembership(t, friend, groupID, utils.ROLE_MEMBER)
	resp, _ = getApp().Test(httptest.NewRequest("GET", fmt.Sprintf("/api/chatmessages?roomid=%d&jwt=%s", chatID, modToken), nil), 60000)
	assert.Equal(t, 200, resp.StatusCode, "a chat with an ordinary member of the community is still open to its moderators")
}

// Chats are for the moderators of a community the person is in now. A ban of a former member leaves moderators their
// view of the account, not of the chats.
func TestBannedFormerMembersChatsStayPrivate(t *testing.T) {
	groupID, _, _, mod, modToken := volunteers(t, "auth_chat_ban")
	prefix := uniquePrefix("auth_chat_ban2")
	db := database.DBConn
	person := CreateTestUser(t, prefix+"_person", utils.SYSTEMROLE_USER)
	friend := CreateTestUser(t, prefix+"_friend", utils.SYSTEMROLE_USER)
	t.Cleanup(func() { db.Exec("DELETE FROM users_banned WHERE userid = ?", person) })
	chatID := CreateTestChatRoom(t, person, &friend, nil, utils.CHAT_TYPE_USER2USER)
	CreateTestChatMessage(t, chatID, person, "See you at the station")

	open := func() int {
		resp, _ := getApp().Test(httptest.NewRequest("GET", fmt.Sprintf("/api/chatmessages?roomid=%d&jwt=%s", chatID, modToken), nil), 60000)
		return resp.StatusCode
	}
	CreateTestMembership(t, person, groupID, utils.ROLE_MEMBER)
	db.Exec("INSERT INTO memberships_history (userid, groupid, collection, added_origin) VALUES (?, ?, 'Approved', 'manual')", person, groupID)
	assert.Equal(t, 200, open(), "a member's chats are open to the community's moderators")

	memberCall(t, "POST", modToken, map[string]interface{}{"userid": person, "groupid": groupID, "action": "Ban"})
	assert.True(t, user.IsModOfUser(mod, person))
	assert.NotEqual(t, 200, open(), "and closed once they have been banned")
}

// Reviewing a story is for the moderators of a community its author has joined, not one they are waiting to join.
func TestStoryOfSomebodyWaitingToJoinIsNotReviewable(t *testing.T) {
	groupID, _, _, _, modToken := volunteers(t, "auth_story")
	prefix := uniquePrefix("auth_story2")
	db := database.DBConn
	author := CreateTestUser(t, prefix+"_author", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, author, groupID, utils.ROLE_MEMBER)
	storyID := CreateTestStory(t, author, "A sofa "+prefix, "It found a home", true, true)

	edit := func(headline string) int {
		req := httptest.NewRequest("PATCH", "/api/story?jwt="+modToken, bytes.NewBufferString(fmt.Sprintf(`{"id":%d,"headline":"%s"}`, storyID, headline)))
		req.Header.Set("Content-Type", "application/json")
		resp, _ := getApp().Test(req, 60000)
		return resp.StatusCode
	}
	assert.Equal(t, 200, edit("Edited once"), "a member's story")
	db.Exec("UPDATE memberships SET collection = 'Pending' WHERE userid = ? AND groupid = ?", author, groupID)
	assert.Equal(t, 403, edit("Edited twice"), "somebody waiting to join")
}

func TestMemberSearchByAddressSkipsSomebodyOnlyAdded(t *testing.T) {
	groupID, _, _, _, modToken := volunteers(t, "auth_search")
	prefix := strings.ToLower(uniquePrefix("auth_search2"))
	person := CreateTestUser(t, prefix+"_person", utils.SYSTEMROLE_USER)
	database.DBConn.Exec("INSERT INTO users_emails (userid, email) VALUES (?, ?)", person, prefix+"_hidden@example.com")

	memberCall(t, "PUT", modToken, map[string]interface{}{"userid": person, "groupid": groupID})

	search := func() int {
		url := fmt.Sprintf("/api/memberships?groupid=%d&search=%s&jwt=%s", groupID, prefix+"_hidden", modToken)
		resp, _ := getApp().Test(httptest.NewRequest("GET", url, nil), 60000)
		var out struct {
			Members []map[string]interface{} `json:"members"`
		}
		json2.Unmarshal(rsp(resp), &out)
		return len(out.Members)
	}
	assert.Equal(t, 0, search(), "an address is not found on somebody a moderator only added")

	CreateTestMessage(t, person, groupID, prefix+" offer", 55.9533, -3.1883)
	assert.Equal(t, 1, search(), "once they have used the community, it is")
}

// --- Merging volunteers' accounts ---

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

	assert.True(t, user.MayMergeAccounts(mod, mod, second), "an offer, which both accounts must agree to, is still allowed")
}

func TestModeratorCannotMergeAVolunteerWhoOutranksThemSomewhere(t *testing.T) {
	groupID, _, _, mod, modToken := volunteers(t, "auth_merge_vol")
	prefix := uniquePrefix("auth_merge_vol2")
	elsewhere := CreateTestGroup(t, prefix+"_h")
	volunteer := CreateTestUser(t, prefix+"_volunteer", utils.SYSTEMROLE_MODERATOR)
	other := CreateTestUser(t, prefix+"_other", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, volunteer, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, volunteer, elsewhere, utils.ROLE_OWNER)
	CreateTestMembership(t, other, groupID, utils.ROLE_MEMBER)

	status, body := directMerge(t, modToken, volunteer, other)
	assert.Equal(t, 403, status, "an Owner of a community the moderator does not run")
	assert.Contains(t, body, "merge offer")
	status, _ = directMerge(t, modToken, other, volunteer)
	assert.Equal(t, 403, status)
	assert.True(t, userExists(volunteer) && userExists(other))

	// A moderator of the same community as the volunteer's role may.
	CreateTestMembership(t, mod, elsewhere, utils.ROLE_OWNER)
	status, _ = directMerge(t, modToken, volunteer, other)
	assert.Equal(t, 200, status, "an Owner there too")
}

// Only an Owner may make somebody a volunteer, so only an Owner may merge a volunteer with somebody who is not one.
func TestMergingAVolunteerWithAMemberIsForAnOwner(t *testing.T) {
	groupID, _, ownerToken, _, modToken := volunteers(t, "auth_merge_role")
	prefix := uniquePrefix("auth_merge_role2")
	colleague := CreateTestUser(t, prefix+"_colleague", utils.SYSTEMROLE_MODERATOR)
	member := CreateTestUser(t, prefix+"_member", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, colleague, groupID, utils.ROLE_MODERATOR)
	CreateTestMembership(t, member, groupID, utils.ROLE_MEMBER)

	status, body := directMerge(t, modToken, colleague, member)
	assert.Equal(t, 403, status, "the member would become a moderator")
	assert.Contains(t, body, "merge offer")
	status, _ = directMerge(t, modToken, member, colleague)
	assert.Equal(t, 403, status, "whichever account is kept")
	assert.True(t, userExists(colleague) && userExists(member))

	status, _ = directMerge(t, ownerToken, member, colleague)
	assert.Equal(t, 200, status, "an owner of that community may")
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
	id, _, a, b, _, token := referredOffer(t, "auth_offer_combine")
	elsewhere := CreateTestGroup(t, uniquePrefix("auth_offer_combine_h"))
	CreateTestMembership(t, b, elsewhere, utils.ROLE_OWNER)
	database.DBConn.Exec("UPDATE users SET systemrole = ? WHERE id = ?", utils.SYSTEMROLE_MODERATOR, b)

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
	assert.True(t, userExists(a) && userExists(b))

	status, _ = decide(t, id, token, "Decline")
	assert.Equal(t, 200, status, "keeping them apart is still the volunteer's call")
}
