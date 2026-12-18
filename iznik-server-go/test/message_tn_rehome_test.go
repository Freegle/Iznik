package test

import (
	"fmt"
	"testing"

	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/utils"
	"github.com/stretchr/testify/assert"
)

// --- PATCH /message/tn/:tnpostid moves a post whose new location is another community's ---
//
// A TN post the member did not address to a community is placed on the one whose area holds its
// coordinates, and ripples from there. When the member then edits the location into another
// community's area (a post sent with their old address and corrected a minute later, Discourse
// 10379), the post is withdrawn and posted again on the community that now holds it. Anything a
// moderator or the member decided stops the move, and so does an edit that does not really move
// the post.
//
// The communities are boxes in open sea, so no other test data can contain these points. Each
// test shifts them east by its own offset: groups from earlier tests in the run stay in the
// database, and two tests sharing a box would find each other's community.

const (
	rehomeOldLat = 56.70
	rehomeOldLng = 3.10
	rehomeNewLat = 56.90
	rehomeNewLng = 3.50
)

func rehomeBox(lat, lng float64) string {
	return fmt.Sprintf("POLYGON((%f %f, %f %f, %f %f, %f %f, %f %f))",
		lng-0.05, lat-0.05, lng+0.05, lat-0.05, lng+0.05, lat+0.05, lng-0.05, lat+0.05, lng-0.05, lat-0.05)
}

// createRehomeGroup makes a published, listed Freegle community whose area is a box round lat/lng.
func createRehomeGroup(t *testing.T, prefix string, lat, lng float64) uint64 {
	db := database.DBConn
	gid := CreateTestGroup(t, prefix)
	res := db.Exec(fmt.Sprintf("UPDATE `groups` SET polyindex = ST_GeomFromText(?, %d), lat = ?, lng = ?, publish = 1, listable = 1 WHERE id = ?", utils.SRID),
		rehomeBox(lat, lng), lat, lng, gid)
	if res.Error != nil {
		t.Fatalf("could not give group %d an area: %v", gid, res.Error)
	}
	return gid
}

type rehomeRow struct {
	Groupid    uint64
	Collection string
	Deleted    int
	RippledIn  int
}

func rehomeRows(msgID uint64) map[uint64]rehomeRow {
	var rows []rehomeRow
	database.DBConn.Raw("SELECT groupid, collection, deleted, rippled_in FROM messages_groups WHERE msgid = ?", msgID).Scan(&rows)
	out := map[uint64]rehomeRow{}
	for _, r := range rows {
		out[r.Groupid] = r
	}
	return out
}

type rehomeFixture struct {
	msgID, tnuserid, owner, home, rippled, newHome uint64
	tnpostid, key, prefix                          string
	east                                           float64
}

// setupRehome makes a TN post at the old point, approved on the community it was placed on by
// location (no consent to moderator messages, as ingestion writes it), rippled into a neighbour,
// with a reach row and a browse index row, plus a third community at the new point.
func setupRehome(t *testing.T, prefix string, east float64) rehomeFixture {
	db := database.DBConn
	f := rehomeFixture{prefix: prefix, east: east}
	f.msgID, f.tnpostid, f.key, f.tnuserid = setupTnPatchLocationMessage(t, prefix)
	db.Raw("SELECT fromuser FROM messages WHERE id = ?", f.msgID).Scan(&f.owner)

	f.home = createRehomeGroup(t, prefix+"_home", rehomeOldLat, rehomeOldLng+east)
	f.rippled = createRehomeGroup(t, prefix+"_rip", rehomeOldLat+0.2, rehomeOldLng+east)
	f.newHome = createRehomeGroup(t, prefix+"_new", rehomeNewLat, rehomeNewLng+east)

	db.Exec("DELETE FROM messages_groups WHERE msgid = ?", f.msgID)
	db.Exec("UPDATE messages SET lat = ?, lng = ? WHERE id = ?", rehomeOldLat, rehomeOldLng+east, f.msgID)
	db.Exec("INSERT INTO messages_groups (msgid, groupid, arrival, collection, rippled_in, mod_messaging_allowed, msgtype) VALUES (?, ?, NOW(), 'Approved', 0, 0, 'Offer')", f.msgID, f.home)
	db.Exec("INSERT INTO messages_groups (msgid, groupid, arrival, collection, rippled_in, mod_messaging_allowed, msgtype) VALUES (?, ?, NOW(), 'Approved', 1, 0, 'Offer')", f.msgID, f.rippled)

	db.Exec("DELETE FROM rippling_reach WHERE msgid = ?", f.msgID)
	if res := db.Exec(fmt.Sprintf("INSERT INTO rippling_reach (msgid, lat, lng, polygon_cells, outer_bound) VALUES (?, ?, ?, '', ST_Envelope(ST_GeomFromText(?, %d)))", utils.SRID),
		f.msgID, rehomeOldLat, rehomeOldLng+east, rehomeBox(rehomeOldLat, rehomeOldLng+east)); res.Error != nil {
		t.Fatalf("could not seed reach: %v", res.Error)
	}

	db.Exec("DELETE FROM messages_spatial WHERE msgid = ?", f.msgID)
	db.Exec(fmt.Sprintf("INSERT INTO messages_spatial (msgid, point, successful, groupid, arrival, msgtype) VALUES (?, ST_GeomFromText(?, %d), 0, ?, NOW(), 'Offer')", utils.SRID),
		f.msgID, fmt.Sprintf("POINT(%f %f)", rehomeOldLng+east, rehomeOldLat), f.home)

	t.Cleanup(func() { db.Exec("DELETE FROM partners_keys WHERE partner = ?", prefix+"_partner") })
	return f
}

// moveToNew sends the TN edit that puts the post in the new community's area.
func moveToNew(t *testing.T, f rehomeFixture) {
	resp := patchTnMessage(t, f.tnpostid, f.key, f.prefix, f.tnuserid, map[string]interface{}{
		"lat": rehomeNewLat,
		"lng": rehomeNewLng + f.east,
	})
	assert.Equal(t, 200, resp.StatusCode)
}

// assertNotMoved checks the post is still live on its home community and nowhere new.
func assertNotMoved(t *testing.T, f rehomeFixture, why string) {
	rows := rehomeRows(f.msgID)
	if assert.Contains(t, rows, f.home, why) {
		assert.Equal(t, 0, rows[f.home].Deleted, why)
	}
	assert.NotContains(t, rows, f.newHome, why)
}

func TestPatchMessageByTnMovesPostWhenLocationIsAnotherCommunitys(t *testing.T) {
	db := database.DBConn
	f := setupRehome(t, uniquePrefix("tnrehome_move"), 0)

	moveToNew(t, f)

	rows := rehomeRows(f.msgID)
	assert.NotContains(t, rows, f.home, "the old home copy goes, so the post can ripple back there")
	assert.NotContains(t, rows, f.rippled, "the copy rippled from the old home goes too")
	if assert.Contains(t, rows, f.newHome, "the post is posted again on the community that holds its new location") {
		assert.Equal(t, 0, rows[f.newHome].Deleted)
		assert.Equal(t, 0, rows[f.newHome].RippledIn, "it is the new home copy, not a rippled one")
		assert.Equal(t, utils.COLLECTION_PENDING, rows[f.newHome].Collection, "it waits for the content check like any new post")
	}

	var reach, spatial int64
	db.Raw("SELECT COUNT(*) FROM rippling_reach WHERE msgid = ?", f.msgID).Scan(&reach)
	assert.Equal(t, int64(0), reach, "the old reach goes, so it ripples afresh from the new home")
	db.Raw("SELECT COUNT(*) FROM messages_spatial WHERE msgid = ?", f.msgID).Scan(&spatial)
	assert.Equal(t, int64(0), spatial, "it leaves the browse index until approved on the new home")

	type membership struct {
		Implicit    int
		AddedOrigin string `gorm:"column:added_origin"`
	}
	var m membership
	db.Raw("SELECT implicit, added_origin FROM memberships WHERE userid = ? AND groupid = ?", f.owner, f.newHome).Scan(&m)
	assert.Equal(t, 1, m.Implicit, "the member gets the membership ingestion writes for a community they did not choose")
	assert.Equal(t, "tn_unaddressed", m.AddedOrigin)
}

func TestPatchMessageByTnLeavesPostWhenLocationStaysInItsCommunity(t *testing.T) {
	f := setupRehome(t, uniquePrefix("tnrehome_stay"), 1)

	resp := patchTnMessage(t, f.tnpostid, f.key, f.prefix, f.tnuserid, map[string]interface{}{
		"lat": rehomeOldLat + 0.01,
		"lng": rehomeOldLng + f.east + 0.01,
	})
	assert.Equal(t, 200, resp.StatusCode)

	assertNotMoved(t, f, "a move within the home community changes nothing")
	assert.Equal(t, 0, rehomeRows(f.msgID)[f.rippled].Deleted)
}

func TestPatchMessageByTnLeavesPostWhenEditHasNoNewLocation(t *testing.T) {
	f := setupRehome(t, uniquePrefix("tnrehome_text"), 2)

	resp := patchTnMessage(t, f.tnpostid, f.key, f.prefix, f.tnuserid, map[string]interface{}{
		"textbody": "Now with a spare set of keys.",
	})
	assert.Equal(t, 200, resp.StatusCode)

	assertNotMoved(t, f, "an edit with no coordinates moves nothing")
}

func TestPatchMessageByTnLeavesPostWhenCoordinatesAreUnchanged(t *testing.T) {
	// A post whose point already lies outside its community, for whatever reason: an edit that
	// resends the same point must not move it.
	db := database.DBConn
	f := setupRehome(t, uniquePrefix("tnrehome_same"), 4)
	db.Exec("UPDATE messages SET lat = ?, lng = ? WHERE id = ?", rehomeNewLat, rehomeNewLng+f.east, f.msgID)

	moveToNew(t, f)

	assertNotMoved(t, f, "resending the same point is not a move")
}

func TestPatchMessageByTnLeavesPostOnACommunityTheMemberChose(t *testing.T) {
	// The member addressed the post to this community, so it stays there wherever the point is.
	db := database.DBConn
	f := setupRehome(t, uniquePrefix("tnrehome_chosen"), 5)
	db.Exec("UPDATE messages_groups SET mod_messaging_allowed = 1 WHERE msgid = ? AND groupid = ?", f.msgID, f.home)

	moveToNew(t, f)

	assertNotMoved(t, f, "a community the member chose keeps the post")
}

func TestPatchMessageByTnLeavesPostAModeratorIsHolding(t *testing.T) {
	db := database.DBConn
	f := setupRehome(t, uniquePrefix("tnrehome_held"), 6)
	db.Exec("UPDATE messages_groups SET heldby = ? WHERE msgid = ? AND groupid = ?", f.owner, f.msgID, f.home)

	moveToNew(t, f)

	assertNotMoved(t, f, "a held post stays with the moderator holding it")
}

func TestPatchMessageByTnLeavesPostWithAnOutcome(t *testing.T) {
	db := database.DBConn
	f := setupRehome(t, uniquePrefix("tnrehome_taken"), 7)
	db.Exec("INSERT INTO messages_outcomes (msgid, outcome, timestamp) VALUES (?, 'Taken', NOW())", f.msgID)

	moveToNew(t, f)

	assertNotMoved(t, f, "a taken post is not brought back")
}

func TestPatchMessageByTnLeavesPostTheNewCommunityRemoved(t *testing.T) {
	// The post had rippled into the new community and a moderator there removed it.
	db := database.DBConn
	f := setupRehome(t, uniquePrefix("tnrehome_removed"), 8)
	db.Exec("INSERT INTO messages_groups (msgid, groupid, arrival, collection, rippled_in, deleted, msgtype) VALUES (?, ?, NOW(), 'Approved', 1, 1, 'Offer')", f.msgID, f.newHome)

	moveToNew(t, f)

	rows := rehomeRows(f.msgID)
	if assert.Contains(t, rows, f.home, "the post stays on its home community") {
		assert.Equal(t, 0, rows[f.home].Deleted)
	}
	assert.Equal(t, 1, rows[f.newHome].Deleted, "the new community's removal stands")
}

func TestPatchMessageByTnLeavesPostOfAMemberBannedOnTheNewCommunity(t *testing.T) {
	db := database.DBConn
	f := setupRehome(t, uniquePrefix("tnrehome_banned"), 9)
	db.Exec("INSERT INTO users_banned (userid, groupid, date) VALUES (?, ?, NOW())", f.owner, f.newHome)

	moveToNew(t, f)

	assertNotMoved(t, f, "a member banned on the new community does not get a post there")
}

func TestPatchMessageByTnPutsACrossPostOnTheNewCommunityOnce(t *testing.T) {
	// The email path made one post per community a TN post was sent to. A second post of the
	// same TN post already lives on the new community, so the moved one is withdrawn rather than
	// posted there again.
	db := database.DBConn
	f := setupRehome(t, uniquePrefix("tnrehome_cross"), 3)

	second := CreateTestMessage(t, f.owner, f.newHome, f.prefix+" cross-post", rehomeNewLat, rehomeNewLng+f.east)
	db.Exec("UPDATE messages SET tnpostid = ? WHERE id = ?", f.tnpostid, second)
	db.Exec("DELETE FROM messages_groups WHERE msgid = ?", second)
	// An email-path post: its copy takes the column default, which allows moderator messages.
	db.Exec("INSERT INTO messages_groups (msgid, groupid, arrival, collection, rippled_in, msgtype) VALUES (?, ?, NOW(), 'Approved', 0, 'Offer')", second, f.newHome)

	moveToNew(t, f)

	var live int64
	db.Raw("SELECT COUNT(*) FROM messages_groups WHERE msgid IN (?, ?) AND groupid = ? AND deleted = 0", f.msgID, second, f.newHome).Scan(&live)
	assert.Equal(t, int64(1), live, "the new community has the item once")

	var liveFirst int64
	db.Raw("SELECT COUNT(*) FROM messages_groups WHERE msgid = ? AND deleted = 0", f.msgID).Scan(&liveFirst)
	assert.Equal(t, int64(0), liveFirst, "the moved post is withdrawn")
}

func TestPatchMessageByTnMovesPostOntoACopyThatRippledThere(t *testing.T) {
	// Correcting the address to the next town is when the post has most likely rippled there
	// already. That copy becomes the home copy; the post must not be withdrawn.
	db := database.DBConn
	f := setupRehome(t, uniquePrefix("tnrehome_ripple"), 10)
	// A rippled copy takes the column default for mod_messaging_allowed, as the ripple engine writes it.
	db.Exec("INSERT INTO messages_groups (msgid, groupid, arrival, collection, rippled_in, msgtype) VALUES (?, ?, NOW(), 'Approved', 1, 'Offer')", f.msgID, f.newHome)

	moveToNew(t, f)

	rows := rehomeRows(f.msgID)
	assert.NotContains(t, rows, f.home, "the old home copy goes")
	if assert.Contains(t, rows, f.newHome) {
		assert.Equal(t, 0, rows[f.newHome].Deleted, "the post is still live")
		assert.Equal(t, 0, rows[f.newHome].RippledIn, "the rippled copy is now the home copy")
		assert.Equal(t, utils.COLLECTION_APPROVED, rows[f.newHome].Collection, "it was already approved there")
	}
	var allowed int
	db.Raw("SELECT mod_messaging_allowed FROM messages_groups WHERE msgid = ? AND groupid = ?", f.msgID, f.newHome).Scan(&allowed)
	assert.Equal(t, 0, allowed, "a community the member did not choose has no consent to moderator messages")

	var deleted *string
	db.Raw("SELECT deleted FROM messages WHERE id = ?", f.msgID).Scan(&deleted)
	assert.Nil(t, deleted, "the post itself is not withdrawn")
}

func TestPatchMessageByTnLeavesPostAModeratorSentBack(t *testing.T) {
	db := database.DBConn
	f := setupRehome(t, uniquePrefix("tnrehome_sentback"), 11)
	db.Exec("UPDATE messages_groups SET collection = 'Pending', needs_moderator = 1 WHERE msgid = ? AND groupid = ?", f.msgID, f.home)

	moveToNew(t, f)

	assertNotMoved(t, f, "a post a moderator sent back waits for that moderator")
}

func TestPatchMessageByTnKeepsACopyAModeratorRejected(t *testing.T) {
	// A receiving community turned the rippled copy away. After the move it must stay turned away.
	db := database.DBConn
	f := setupRehome(t, uniquePrefix("tnrehome_rejected"), 12)
	db.Exec("UPDATE messages_groups SET collection = 'Rejected' WHERE msgid = ? AND groupid = ?", f.msgID, f.rippled)

	moveToNew(t, f)

	rows := rehomeRows(f.msgID)
	assert.Contains(t, rows, f.newHome, "the post moves")
	if assert.Contains(t, rows, f.rippled, "the copy a moderator turned away keeps its row, so the post cannot ripple back there") {
		assert.Equal(t, 1, rows[f.rippled].Deleted, "and it leaves that community")
	}
}

func TestPatchMessageByTnChangesTheKeywordButNotTheMembersWords(t *testing.T) {
	db := database.DBConn
	f := setupRehome(t, uniquePrefix("tnrehome_type"), 13)
	db.Exec("UPDATE messages SET subject = 'OFFER: Box of picture frames (Pe22 9an)', type = 'Offer' WHERE id = ?", f.msgID)

	resp := patchTnMessage(t, f.tnpostid, f.key, f.prefix, f.tnuserid, map[string]interface{}{
		"type": "Wanted",
	})
	assert.Equal(t, 200, resp.StatusCode)

	var subject string
	db.Raw("SELECT subject FROM messages WHERE id = ?", f.msgID).Scan(&subject)
	assert.Equal(t, "WANTED: Box of picture frames (Pe22 9an)", subject)
}
