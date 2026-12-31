package test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"testing"

	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/message"
	"github.com/freegle/iznik-server-go/utils"
	"github.com/gofiber/fiber/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The rule for a reply to a post, which message.ReplyRefused states: the live copies of the post (messages_groups
// rows with deleted = 0, rippled-in copies included) are its communities. A reply is refused only when the replier is
// banned from at least one of them and is not an Approved member of one that has not banned them.

type replyRuleFixture struct {
	posterID  uint64
	replierID uint64
	homeID    uint64
	otherID   uint64
	msgID     uint64
}

// newReplyRuleFixture makes a post at home community A, a second community B the post has rippled into (live copy),
// and a replier who is a member of neither and banned from neither.
func newReplyRuleFixture(t *testing.T, name string) replyRuleFixture {
	t.Helper()
	db := database.DBConn
	prefix := uniquePrefix(name)

	f := replyRuleFixture{}
	f.homeID = CreateTestGroup(t, prefix+"_a")
	f.otherID = CreateTestGroup(t, prefix+"_b")
	f.posterID = CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, f.posterID, f.homeID, utils.ROLE_MEMBER)
	f.msgID = CreateTestMessage(t, f.posterID, f.homeID, "OFFER: reply rule "+name, 51.5, -0.1)
	db.Exec("INSERT INTO messages_groups (msgid, groupid, arrival, collection, autoreposts, rippled_in) "+
		"VALUES (?, ?, DATE_SUB(NOW(), INTERVAL 15 MINUTE), 'Approved', 0, 1)", f.msgID, f.otherID)
	f.replierID = CreateTestUser(t, prefix+"_replier", utils.SYSTEMROLE_USER)
	t.Cleanup(func() { db.Exec("DELETE FROM users_banned WHERE userid = ?", f.replierID) })

	return f
}

func (f replyRuleFixture) ban(t *testing.T, groupID uint64) {
	t.Helper()
	database.DBConn.Exec("INSERT INTO users_banned (userid, groupid, byuser, date) VALUES (?, ?, ?, NOW())",
		f.replierID, groupID, f.posterID)
}

// Case 1: banned from none and a member of none. A newcomer replies.
func TestReplyRuleNewcomerBannedFromNoneIsAllowed(t *testing.T) {
	f := newReplyRuleFixture(t, "rrnew")
	assert.Equal(t, fiber.StatusOK, postInterestedReply(t, f.replierID, f.posterID, f.msgID, ""))
}

// Case 3: banned from every community the post is live on.
func TestReplyRuleBannedFromEveryCommunityIsRefused(t *testing.T) {
	f := newReplyRuleFixture(t, "rrall")
	f.ban(t, f.homeID)
	f.ban(t, f.otherID)
	assert.Equal(t, fiber.StatusForbidden, postInterestedReply(t, f.replierID, f.posterID, f.msgID, ""))
}

// Case 4: banned from home, the post is live on a rippled-in community, and the replier is not a member of it.
func TestReplyRuleBannedAtHomeNotAMemberOfTheRippledCommunityIsRefused(t *testing.T) {
	f := newReplyRuleFixture(t, "rrnomem")
	f.ban(t, f.homeID)
	assert.Equal(t, fiber.StatusForbidden, postInterestedReply(t, f.replierID, f.posterID, f.msgID, ""))
}

// Case 5: as case 4, but the replier is an Approved member of the rippled-in community.
func TestReplyRuleBannedAtHomeMemberOfTheRippledCommunityIsAllowed(t *testing.T) {
	f := newReplyRuleFixture(t, "rrmem")
	f.ban(t, f.homeID)
	CreateTestMembership(t, f.replierID, f.otherID, utils.ROLE_MEMBER)
	assert.Equal(t, fiber.StatusOK, postInterestedReply(t, f.replierID, f.posterID, f.msgID, ""))
}

// Case 6: as case 5, but the rippled-in copy is deleted, so that community does not count.
func TestReplyRuleBannedAtHomeMemberOfACommunityWithADeletedCopyIsRefused(t *testing.T) {
	f := newReplyRuleFixture(t, "rrdel")
	f.ban(t, f.homeID)
	CreateTestMembership(t, f.replierID, f.otherID, utils.ROLE_MEMBER)
	database.DBConn.Exec("UPDATE messages_groups SET deleted = 1 WHERE msgid = ? AND groupid = ?", f.msgID, f.otherID)
	assert.Equal(t, fiber.StatusForbidden, postInterestedReply(t, f.replierID, f.posterID, f.msgID, ""))
}

// Case 6 from the other side: a ban on a community whose copy is deleted does not count either.
func TestReplyRuleBanOnACommunityWithADeletedCopyDoesNotRefuse(t *testing.T) {
	f := newReplyRuleFixture(t, "rrdelban")
	f.ban(t, f.otherID)
	database.DBConn.Exec("UPDATE messages_groups SET deleted = 1 WHERE msgid = ? AND groupid = ?", f.msgID, f.otherID)
	assert.Equal(t, fiber.StatusOK, postInterestedReply(t, f.replierID, f.posterID, f.msgID, ""))
}

// Case 7: no live copy. This rule does not refuse.
func TestReplyRuleNoLiveCopyIsNotRefused(t *testing.T) {
	f := newReplyRuleFixture(t, "rrnone")
	f.ban(t, f.homeID)
	database.DBConn.Exec("UPDATE messages_groups SET deleted = 1 WHERE msgid = ?", f.msgID)
	assert.False(t, message.ReplyRefused(database.DBConn, f.replierID, f.msgID))
}

// Case 2 is in chatmessage_reply_ban_test.go (one community, banned).

// The reply button is not offered when the send would be refused (case 4) and is not touched when it would be
// accepted (case 5).
func TestReplyRuleReadPathOffersTheButtonOnlyWhenTheSendIsAccepted(t *testing.T) {
	t.Setenv("RIPPLE_ENABLED", "true")

	f := newReplyRuleFixture(t, "rrread")
	f.ban(t, f.homeID)
	idStr := fmt.Sprint(f.msgID)

	msgs := message.GetMessagesByIds(f.replierID, []string{idStr}, false)
	if assert.Len(t, msgs, 1) && assert.NotNil(t, msgs[0].ReplyEligible, "banned and a member of no other community") {
		assert.False(t, *msgs[0].ReplyEligible)
	}

	CreateTestMembership(t, f.replierID, f.otherID, utils.ROLE_MEMBER)
	msgs = message.GetMessagesByIds(f.replierID, []string{idStr}, false)
	if assert.Len(t, msgs, 1) {
		assert.Nil(t, msgs[0].ReplyEligible, "banned at home but a member of the rippled-in community")
	}
}

// LoveJunk: banned from home, a member of another live community of the post. The reply is accepted and no
// membership of the home community is made.
func TestReplyRuleLoveJunkBannedAtHomeMemberElsewhereIsAcceptedWithoutJoiningHome(t *testing.T) {
	db := database.DBConn
	_, homeID, msgID, payload := loveJunkFixture(t, "rrlj")

	otherID := CreateTestGroup(t, uniquePrefix("rrlj_b"))
	db.Exec("INSERT INTO messages_groups (msgid, groupid, arrival, collection, autoreposts, rippled_in) "+
		"VALUES (?, ?, DATE_SUB(NOW(), INTERVAL 15 MINUTE), 'Approved', 0, 1)", msgID, otherID)

	// The first reply creates the replier.
	resp := postLoveJunk(t, payload)
	require.Equal(t, fiber.StatusOK, resp.StatusCode)
	var ljUserID uint64
	db.Raw("SELECT id FROM users WHERE ljuserid = ?", *payload.Ljuserid).Scan(&ljUserID)
	require.NotZero(t, ljUserID)

	db.Exec("DELETE FROM memberships WHERE userid = ?", ljUserID)
	db.Exec("INSERT INTO users_banned (userid, groupid, byuser, date) VALUES (?, ?, ?, NOW())", ljUserID, homeID, ljUserID)
	t.Cleanup(func() { db.Exec("DELETE FROM users_banned WHERE userid = ?", ljUserID) })
	CreateTestMembership(t, ljUserID, otherID, utils.ROLE_MEMBER)

	resp = postLoveJunk(t, payload)
	assert.Equal(t, fiber.StatusOK, resp.StatusCode)

	var inHome int64
	db.Raw("SELECT COUNT(*) FROM memberships WHERE userid = ? AND groupid = ?", ljUserID, homeID).Scan(&inHome)
	assert.Equal(t, int64(0), inHome, "a ban from the home community is not undone by a reply")
}

// LoveJunk: banned from home and a member of no other live community of the post.
func TestReplyRuleLoveJunkBannedAtHomeMemberOfNoOtherIsRefused(t *testing.T) {
	db := database.DBConn
	_, homeID, msgID, payload := loveJunkFixture(t, "rrljno")

	otherID := CreateTestGroup(t, uniquePrefix("rrljno_b"))
	db.Exec("INSERT INTO messages_groups (msgid, groupid, arrival, collection, autoreposts, rippled_in) "+
		"VALUES (?, ?, DATE_SUB(NOW(), INTERVAL 15 MINUTE), 'Approved', 0, 1)", msgID, otherID)

	resp := postLoveJunk(t, payload)
	require.Equal(t, fiber.StatusOK, resp.StatusCode)
	var ljUserID uint64
	db.Raw("SELECT id FROM users WHERE ljuserid = ?", *payload.Ljuserid).Scan(&ljUserID)
	require.NotZero(t, ljUserID)

	db.Exec("DELETE FROM memberships WHERE userid = ?", ljUserID)
	db.Exec("INSERT INTO users_banned (userid, groupid, byuser, date) VALUES (?, ?, ?, NOW())", ljUserID, homeID, ljUserID)
	t.Cleanup(func() { db.Exec("DELETE FROM users_banned WHERE userid = ?", ljUserID) })

	resp = postLoveJunk(t, payload)
	assert.Equal(t, fiber.StatusForbidden, resp.StatusCode)
}

// LoveJunk: the home copy is deleted and a rippled-in copy is live. The reply is accepted and the replier joins the
// live community.
func TestReplyRuleLoveJunkWithADeletedHomeCopyUsesALiveRippledInCopy(t *testing.T) {
	db := database.DBConn
	_, homeID, msgID, payload := loveJunkFixture(t, "rrljrip")

	rippledID := CreateTestGroup(t, uniquePrefix("rrljrip_b"))
	db.Exec("UPDATE messages_groups SET deleted = 1 WHERE msgid = ? AND groupid = ?", msgID, homeID)
	db.Exec("INSERT INTO messages_groups (msgid, groupid, arrival, collection, autoreposts, rippled_in) "+
		"VALUES (?, ?, DATE_SUB(NOW(), INTERVAL 15 MINUTE), 'Approved', 0, 1)", msgID, rippledID)

	resp := postLoveJunk(t, payload)
	assert.Equal(t, fiber.StatusOK, resp.StatusCode)

	var ljUserID uint64
	db.Raw("SELECT id FROM users WHERE ljuserid = ?", *payload.Ljuserid).Scan(&ljUserID)
	var inRippled int64
	db.Raw("SELECT COUNT(*) FROM memberships WHERE userid = ? AND groupid = ?", ljUserID, rippledID).Scan(&inRippled)
	assert.Equal(t, int64(1), inRippled, "joined to the community with the live rippled-in copy")
}

// A bulk interest from a member the rule refuses gets 403 and writes no interest row.
func TestReplyRuleBulkInterestFromARefusedMemberWritesNothing(t *testing.T) {
	db := database.DBConn
	f := newReplyRuleFixture(t, "rrbulk")
	f.ban(t, f.homeID)
	chairID := addBulkItem(t, f.msgID, "Chair", 14, "Used")

	body, _ := json.Marshal(map[string]interface{}{
		"action":       "BulkInterest",
		"id":           f.msgID,
		"bulkinterest": []map[string]interface{}{{"bulkitemid": chairID, "quantity": 2}},
	})
	req := httptest.NewRequest("POST", "/api/message?jwt="+getToken(t, f.replierID), bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, 10000)
	require.NoError(t, err)
	assert.Equal(t, fiber.StatusForbidden, resp.StatusCode)

	var rows int64
	db.Raw("SELECT COUNT(*) FROM messages_bulk_items_interest WHERE msgid = ? AND userid = ?", f.msgID, f.replierID).Scan(&rows)
	assert.Equal(t, int64(0), rows)
}

// The read path says why a post is view-only when the rule refuses it: replyrefused is true for case 4, and absent for a
// post the viewer may reply to and for a post blocked only by reach.
func TestReplyRuleReadPathMarksARefusedPostAndNoOther(t *testing.T) {
	t.Setenv("RIPPLE_ENABLED", "true")
	f := newReplyRuleFixture(t, "rrmark")
	f.ban(t, f.homeID)
	idStr := fmt.Sprint(f.msgID)

	msgs := message.GetMessagesByIds(f.replierID, []string{idStr}, false)
	if assert.Len(t, msgs, 1) && assert.NotNil(t, msgs[0].ReplyRefused, "refused by the rule") {
		assert.True(t, *msgs[0].ReplyRefused)
		assert.NotNil(t, msgs[0].ReplyEligible)
	}
	raw, _ := json.Marshal(msgs[0])
	assert.Contains(t, string(raw), `"replyrefused":true`)

	// Member of the rippled-in community: allowed, so absent.
	CreateTestMembership(t, f.replierID, f.otherID, utils.ROLE_MEMBER)
	msgs = message.GetMessagesByIds(f.replierID, []string{idStr}, false)
	if assert.Len(t, msgs, 1) {
		assert.Nil(t, msgs[0].ReplyRefused, "the viewer may reply")
	}
}

// postBulkInterestAs posts a BulkInterest for one item as callerID, optionally on behalf of another member.
func postBulkInterestAs(t *testing.T, callerID, msgID, itemID uint64, qty int, onBehalfOf *uint64) int {
	t.Helper()
	payload := map[string]interface{}{
		"action":       "BulkInterest",
		"id":           msgID,
		"bulkinterest": []map[string]interface{}{{"bulkitemid": itemID, "quantity": qty}},
	}
	if onBehalfOf != nil {
		payload["interestuserid"] = *onBehalfOf
	}
	body, _ := json.Marshal(payload)
	req := httptest.NewRequest("POST", "/api/message?jwt="+getToken(t, callerID), bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, 10000)
	require.NoError(t, err)
	return resp.StatusCode
}

// The rule refuses a member registering their own interest, not a withdrawal: a member banned after replying can still
// take their interest back.
func TestReplyRuleBulkInterestWithdrawalByARefusedMemberIsAllowed(t *testing.T) {
	db := database.DBConn
	f := newReplyRuleFixture(t, "rrwithdraw")
	chairID := addBulkItem(t, f.msgID, "Chair", 14, "Used")
	db.Exec("INSERT INTO messages_bulk_items_interest (bulkitemid, msgid, userid, quantity, state) VALUES (?, ?, ?, 2, 'Interested')",
		chairID, f.msgID, f.replierID)
	f.ban(t, f.homeID)

	assert.Equal(t, fiber.StatusOK, postBulkInterestAs(t, f.replierID, f.msgID, chairID, 0, nil))

	var state string
	var qty int
	db.Raw("SELECT state, quantity FROM messages_bulk_items_interest WHERE bulkitemid = ? AND userid = ?", chairID, f.replierID).
		Row().Scan(&state, &qty)
	assert.Equal(t, "Withdrawn", state)
	assert.Equal(t, 0, qty)
}

// A giver recording interest for a member the rule now refuses is not refused: the rule covers the member replying.
func TestReplyRuleBulkInterestRecordedByTheGiverForARefusedMemberIsAllowed(t *testing.T) {
	db := database.DBConn
	f := newReplyRuleFixture(t, "rrgiver")
	chairID := addBulkItem(t, f.msgID, "Chair", 14, "Used")
	// The member replied before the rule refused them; the giver changes only the quantity.
	db.Exec("INSERT INTO messages_bulk_items_interest (bulkitemid, msgid, userid, quantity, state) VALUES (?, ?, ?, 1, 'Interested')",
		chairID, f.msgID, f.replierID)
	f.ban(t, f.homeID)

	assert.Equal(t, fiber.StatusOK, postBulkInterestAs(t, f.posterID, f.msgID, chairID, 2, &f.replierID))

	var rows int64
	db.Raw("SELECT COUNT(*) FROM messages_bulk_items_interest WHERE msgid = ? AND userid = ?", f.msgID, f.replierID).Scan(&rows)
	assert.Equal(t, int64(1), rows)
}

// Only an Approved membership counts: a member waiting in Pending on the rippled-in community is still refused.
func TestReplyRuleBannedAtHomePendingMemberOfTheRippledCommunityIsRefused(t *testing.T) {
	f := newReplyRuleFixture(t, "rrpend")
	f.ban(t, f.homeID)
	CreateTestMembership(t, f.replierID, f.otherID, utils.ROLE_MEMBER)
	database.DBConn.Exec("UPDATE memberships SET collection = 'Pending' WHERE userid = ? AND groupid = ?", f.replierID, f.otherID)
	assert.Equal(t, fiber.StatusForbidden, postInterestedReply(t, f.replierID, f.posterID, f.msgID, ""))
}

// A community that has banned the member does not count as one they belong to, even while they are still listed on
// it: banned from the only community and still its member, the reply is refused.
func TestReplyRuleBannedFromAndStillListedOnTheSameCommunityIsRefused(t *testing.T) {
	f := newReplyRuleFixture(t, "rrlisted")
	database.DBConn.Exec("UPDATE messages_groups SET deleted = 1 WHERE msgid = ? AND groupid = ?", f.msgID, f.otherID)
	CreateTestMembership(t, f.replierID, f.homeID, utils.ROLE_MEMBER)
	f.ban(t, f.homeID)
	assert.True(t, message.ReplyRefused(database.DBConn, f.replierID, f.msgID))
}

// The list form answers per post: of two posts, only the one on the community that banned the member is refused.
func TestReplyRuleRefusedAmongNamesOnlyTheRefusedPost(t *testing.T) {
	db := database.DBConn
	f := newReplyRuleFixture(t, "rramong")
	f.ban(t, f.homeID)
	cleanID := CreateTestGroup(t, uniquePrefix("rramong_clean"))
	CreateTestMembership(t, f.replierID, cleanID, utils.ROLE_MEMBER)
	cleanMsg := CreateTestMessage(t, f.posterID, cleanID, "OFFER: reply rule clean", 51.5, -0.1)

	refused := message.ReplyRefusedAmong(db, f.replierID, []uint64{f.msgID, cleanMsg})
	assert.Equal(t, map[uint64]bool{f.msgID: true}, refused)
}

// A poster banned from the only community of their own live post is not told they cannot reply to it: the post carries no
// replyrefused for its owner.
func TestReplyRuleReadPathNeverMarksTheOwnersOwnPost(t *testing.T) {
	t.Setenv("RIPPLE_ENABLED", "true")
	f := newReplyRuleFixture(t, "rrown")
	db := database.DBConn
	db.Exec("DELETE FROM messages_groups WHERE msgid = ? AND groupid = ?", f.msgID, f.otherID)
	db.Exec("INSERT INTO users_banned (userid, groupid, byuser, date) VALUES (?, ?, ?, NOW())", f.posterID, f.homeID, f.posterID)
	t.Cleanup(func() { db.Exec("DELETE FROM users_banned WHERE userid = ?", f.posterID) })

	msgs := message.GetMessagesByIds(f.posterID, []string{fmt.Sprint(f.msgID)}, false)
	if assert.Len(t, msgs, 1) {
		assert.Nil(t, msgs[0].ReplyRefused, "the owner's own post is never refused")
		// replyeligible is worked out as for any viewer; only replyrefused is left off the owner's post.
		if assert.NotNil(t, msgs[0].ReplyEligible, "replyeligible is still set for the owner") {
			assert.False(t, *msgs[0].ReplyEligible)
		}
	}
}
