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
// A TN post is placed on the community whose area holds its coordinates, and ripples from
// there. When the member then edits the location into another community's area (a post sent
// with their old address and corrected a minute later, Discourse 10379), the post must be
// withdrawn from where it is and posted again on the community that now holds it: the old
// copies removed, a new home copy Pending for the content check, and the reach cleared so it
// ripples afresh from the new home once approved.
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

// setupRehome makes a TN post at the old point, approved on its home community, rippled into a
// neighbour, with a reach row and a spatial index row, plus a third community at the new point.
func setupRehome(t *testing.T, prefix string, east float64) (msgID uint64, tnpostid, key string, tnuserid, home, rippled, newHome uint64) {
	db := database.DBConn
	msgID, tnpostid, key, tnuserid = setupTnPatchLocationMessage(t, prefix)

	home = createRehomeGroup(t, prefix+"_home", rehomeOldLat, rehomeOldLng+east)
	rippled = createRehomeGroup(t, prefix+"_rip", rehomeOldLat+0.2, rehomeOldLng+east)
	newHome = createRehomeGroup(t, prefix+"_new", rehomeNewLat, rehomeNewLng+east)

	db.Exec("DELETE FROM messages_groups WHERE msgid = ?", msgID)
	db.Exec("UPDATE messages SET lat = ?, lng = ? WHERE id = ?", rehomeOldLat, rehomeOldLng+east, msgID)
	db.Exec("INSERT INTO messages_groups (msgid, groupid, arrival, collection, rippled_in, msgtype) VALUES (?, ?, NOW(), 'Approved', 0, 'Offer')", msgID, home)
	db.Exec("INSERT INTO messages_groups (msgid, groupid, arrival, collection, rippled_in, msgtype) VALUES (?, ?, NOW(), 'Approved', 1, 'Offer')", msgID, rippled)

	db.Exec("DELETE FROM rippling_reach WHERE msgid = ?", msgID)
	if res := db.Exec(fmt.Sprintf("INSERT INTO rippling_reach (msgid, lat, lng, polygon_cells, outer_bound) VALUES (?, ?, ?, '', ST_Envelope(ST_GeomFromText(?, %d)))", utils.SRID),
		msgID, rehomeOldLat, rehomeOldLng+east, rehomeBox(rehomeOldLat, rehomeOldLng+east)); res.Error != nil {
		t.Fatalf("could not seed reach: %v", res.Error)
	}

	db.Exec("DELETE FROM messages_spatial WHERE msgid = ?", msgID)
	db.Exec(fmt.Sprintf("INSERT INTO messages_spatial (msgid, point, successful, groupid, arrival, msgtype) VALUES (?, ST_GeomFromText(?, %d), 0, ?, NOW(), 'Offer')", utils.SRID),
		msgID, fmt.Sprintf("POINT(%f %f)", rehomeOldLng+east, rehomeOldLat), home)

	return
}

func TestPatchMessageByTnMovesPostWhenLocationIsAnotherCommunitys(t *testing.T) {
	prefix := uniquePrefix("tnrehome_move")
	db := database.DBConn
	msgID, tnpostid, key, tnuserid, home, rippled, newHome := setupRehome(t, prefix, 0)
	defer db.Exec("DELETE FROM partners_keys WHERE partner = ?", prefix+"_partner")

	resp := patchTnMessage(t, tnpostid, key, prefix, tnuserid, map[string]interface{}{
		"lat": rehomeNewLat,
		"lng": rehomeNewLng,
	})
	assert.Equal(t, 200, resp.StatusCode)

	rows := rehomeRows(msgID)
	assert.Equal(t, 1, rows[home].Deleted, "the old home copy is withdrawn")
	assert.Equal(t, 1, rows[rippled].Deleted, "the copy rippled from the old home is withdrawn")
	if assert.Contains(t, rows, newHome, "the post is posted again on the community that holds its new location") {
		assert.Equal(t, 0, rows[newHome].Deleted)
		assert.Equal(t, 0, rows[newHome].RippledIn, "it is the new home copy, not a rippled one")
		assert.Equal(t, utils.COLLECTION_PENDING, rows[newHome].Collection, "it waits for the content check like any new post")
	}

	var reach int64
	db.Raw("SELECT COUNT(*) FROM rippling_reach WHERE msgid = ?", msgID).Scan(&reach)
	assert.Equal(t, int64(0), reach, "the old reach goes, so it ripples afresh from the new home")

	var spatial int64
	db.Raw("SELECT COUNT(*) FROM messages_spatial WHERE msgid = ?", msgID).Scan(&spatial)
	assert.Equal(t, int64(0), spatial, "it leaves the browse index until approved on the new home")
}

func TestPatchMessageByTnLeavesPostWhenLocationStaysInItsCommunity(t *testing.T) {
	prefix := uniquePrefix("tnrehome_stay")
	db := database.DBConn
	msgID, tnpostid, key, tnuserid, home, rippled, newHome := setupRehome(t, prefix, 1)
	defer db.Exec("DELETE FROM partners_keys WHERE partner = ?", prefix+"_partner")

	resp := patchTnMessage(t, tnpostid, key, prefix, tnuserid, map[string]interface{}{
		"lat": rehomeOldLat + 0.01,
		"lng": rehomeOldLng + 1 + 0.01,
	})
	assert.Equal(t, 200, resp.StatusCode)

	rows := rehomeRows(msgID)
	assert.Equal(t, 0, rows[home].Deleted, "a move within the home community changes nothing")
	assert.Equal(t, utils.COLLECTION_APPROVED, rows[home].Collection)
	assert.Equal(t, 0, rows[rippled].Deleted)
	assert.NotContains(t, rows, newHome)

	var reach int64
	db.Raw("SELECT COUNT(*) FROM rippling_reach WHERE msgid = ?", msgID).Scan(&reach)
	assert.Equal(t, int64(1), reach)
}

func TestPatchMessageByTnLeavesPostWhenEditHasNoNewLocation(t *testing.T) {
	prefix := uniquePrefix("tnrehome_text")
	db := database.DBConn
	msgID, tnpostid, key, tnuserid, home, _, _ := setupRehome(t, prefix, 2)
	defer db.Exec("DELETE FROM partners_keys WHERE partner = ?", prefix+"_partner")

	resp := patchTnMessage(t, tnpostid, key, prefix, tnuserid, map[string]interface{}{
		"textbody": "Now with a spare set of keys.",
	})
	assert.Equal(t, 200, resp.StatusCode)

	rows := rehomeRows(msgID)
	assert.Equal(t, 0, rows[home].Deleted)
	assert.Equal(t, utils.COLLECTION_APPROVED, rows[home].Collection)
}

func TestPatchMessageByTnPutsACrossPostOnTheNewCommunityOnce(t *testing.T) {
	// The email path made one post per community a TN post was cross-posted to. When the
	// location moves, only one of them may land on the new community.
	prefix := uniquePrefix("tnrehome_cross")
	db := database.DBConn
	msgID, tnpostid, key, tnuserid, _, rippled, newHome := setupRehome(t, prefix, 3)
	defer db.Exec("DELETE FROM partners_keys WHERE partner = ?", prefix+"_partner")

	// A second post of the same TN post, at home on the neighbouring community.
	var owner uint64
	db.Raw("SELECT fromuser FROM messages WHERE id = ?", msgID).Scan(&owner)
	second := CreateTestMessage(t, owner, rippled, prefix+" cross-post", rehomeOldLat, rehomeOldLng+3)
	db.Exec("UPDATE messages SET tnpostid = ? WHERE id = ?", tnpostid, second)
	db.Exec("DELETE FROM messages_groups WHERE msgid = ?", second)
	db.Exec("INSERT INTO messages_groups (msgid, groupid, arrival, collection, rippled_in, msgtype) VALUES (?, ?, NOW(), 'Approved', 0, 'Offer')", second, rippled)

	resp := patchTnMessage(t, tnpostid, key, prefix, tnuserid, map[string]interface{}{
		"lat": rehomeNewLat,
		"lng": rehomeNewLng + 3,
	})
	assert.Equal(t, 200, resp.StatusCode)

	var live int64
	db.Raw("SELECT COUNT(*) FROM messages_groups WHERE msgid IN (?, ?) AND groupid = ? AND deleted = 0", msgID, second, newHome).Scan(&live)
	assert.Equal(t, int64(1), live, "the new community gets the item once")

	var liveElsewhere int64
	db.Raw("SELECT COUNT(*) FROM messages_groups WHERE msgid IN (?, ?) AND groupid <> ? AND deleted = 0", msgID, second, newHome).Scan(&liveElsewhere)
	assert.Equal(t, int64(0), liveElsewhere, "every copy at the old place is withdrawn")
}
