package message

import (
	"math"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/freegle/iznik-server-go/utils"
	"gorm.io/gorm"
)

// maxGroupsToListPosts is the most groups that MyGroupsPosts starts from. Somebody in more of them than this, a
// moderator of hundreds, can see so much of the country that listing their posts first saves little: in 60
// groups it took 590ms against 640ms on production.
const maxGroupsToListPosts = 50

// myGroupIDs reads the viewer's group ids. Deliberately unfiltered beyond userid: narrowing here would
// silently change which posts the browse feed shows.
func myGroupIDs(db *gorm.DB, myid uint64) []uint64 {
	var ids []uint64
	db.Raw("SELECT groupid FROM memberships WHERE userid = ?", myid).Scan(&ids)
	return ids
}

// recentCopyDays is how far back the first half of MyGroupsPosts looks. Any value gives the same answer: it
// only decides how much each half has to read. It is a little more than the Browse window (utils.OPEN_AGE),
// so that only posts kept alive by a repost are left to the second half.
const recentCopyDays = utils.OPEN_AGE + 10

// oldPostCut splits the posts for MyGroupsPosts. Every copy of a post with this id or a later one arrived in
// its community at or after from, because a copy is never dated before its post is written.
type oldPostCut struct {
	from string // a copy's arrival, as the database writes it
	id   uint64
}

const (
	oldPostCutFor = 6 * time.Hour
	// How long to do without a split when there is none to be had, before looking again.
	noOldPostCutFor = time.Minute
)

var (
	cutMu    sync.Mutex
	cut      oldPostCut
	cutUntil time.Time
)

// currentOldPostCut works the split out again every few hours; an old one is as right as a new one. The id is
// that of the last post written on the third day after from. Too high an id only means more posts to look at one
// by one, but too low a one would lose posts, so it leaves two days to spare and takes the last, not the first.
//
// The lock is not held while the database is read: two requests may both work the split out, but none waits.
func currentOldPostCut(db *gorm.DB) oldPostCut {
	cutMu.Lock()
	kept, until := cut, cutUntil
	cutMu.Unlock()
	if time.Now().Before(until) {
		return kept
	}

	from := time.Now().UTC().AddDate(0, 0, -recentCopyDays)
	const layout = "2006-01-02 15:04:05"
	// With no split every post counts as an old one and the second half answers for all of them, which is right
	// and only slower. That is for a day when nothing was posted, or when it could not be read.
	split, keep := oldPostCut{from: from.Format(layout), id: math.MaxInt64}, noOldPostCutFor
	var id *uint64
	db.Table("messages").Select("MAX(id)").
		Where("arrival >= ? AND arrival < ?", from.AddDate(0, 0, 2).Format(layout), from.AddDate(0, 0, 3).Format(layout)).
		Scan(&id)
	if id != nil {
		split.id, keep = *id, oldPostCutFor
	}

	cutMu.Lock()
	defer cutMu.Unlock()
	cut, cutUntil = split, time.Now().Add(keep)
	return split
}

// ForgetOldPostCut makes the next MyGroupsPosts work the split out again. For tests.
func ForgetOldPostCut() {
	cutMu.Lock()
	defer cutMu.Unlock()
	cutUntil = time.Time{}
}

// MyGroupsPosts is the messages_spatial rows of the posts approved in one of the viewer's groups: what goes
// after FROM, under the name alias, and what the WHERE has to add with its bindings.
//
// A group is looked for in messages_groups and never in messages_spatial.groupid, which holds only one of a
// post's groups - see the comment above myGroupsMsgIDs in the isochrone package.
func MyGroupsPosts(db *gorm.DB, alias string, myid uint64) (from string, where string, args []interface{}) {
	return postsInGroups(alias, myGroupIDs(db, myid), myid, currentOldPostCut(db))
}

// PostsInGroup is MyGroupsPosts for one group, whoever is looking.
func PostsInGroup(db *gorm.DB, alias string, groupID uint64) (from string, where string, args []interface{}) {
	return postsInGroups(alias, []uint64{groupID}, 0, currentOldPostCut(db))
}

// postsInGroups starts from the groups and not from the posts. Asked of each post, as an EXISTS, the same
// question ran on every live post in the country, about 70,000, to find the 2,000 or so in somebody's groups.
// Measured on production on 2026-12-29 for members in 3 to 25 groups, unseen count: about 550ms that way and
// 90 to 145ms this way, with the same answer.
//
// The groupid index holds the arrival, so recent copies are cheap to list, but a group's whole history is not:
// with no date the query took 7 seconds. A few posts are live through a repost in one group while their copy in
// another is older than the date. Those are all old posts, about 2,500 of them, so the second half looks at
// each old post. Checked on production the same day: of 792,498 live copies, the two halves miss none.
//
// STRAIGHT_JOIN and FORCE INDEX keep the order. Left to choose, MySQL goes back to walking every post for a
// member in six groups or more, and can start the second half from a group's whole history.
func postsInGroups(alias string, groupIDs []uint64, myid uint64, split oldPostCut) (string, string, []interface{}) {
	posts := "messages_spatial " + alias
	if len(groupIDs) == 0 {
		// A member of no groups matches no post. An empty IN () would be a syntax error that took out the
		// whole browse feed, and a new account is in this state until it joins its first community.
		return posts, "FALSE", nil
	}
	if len(groupIDs) > maxGroupsToListPosts {
		return posts, "EXISTS (SELECT 1 FROM messages_groups mg " +
			"INNER JOIN memberships mem ON mem.groupid = mg.groupid " +
			"WHERE mg.msgid = " + alias + ".msgid AND mem.userid = ? " +
			"AND mg.collection = 'Approved' AND mg.deleted = 0)", []interface{}{myid}
	}

	approved := "mg.groupid IN (" + idList(groupIDs) + ") AND mg.collection = 'Approved' AND mg.deleted = 0"

	return "(SELECT mg.msgid FROM messages_groups mg WHERE " + approved + " AND mg.arrival >= '" + split.from + "' " +
		"UNION " +
		"SELECT old.msgid FROM messages_spatial old FORCE INDEX (msgid) STRAIGHT_JOIN messages_groups mg ON mg.msgid = old.msgid " +
		"WHERE old.msgid < " + strconv.FormatUint(split.id, 10) + " AND " + approved + ") mine " +
		"STRAIGHT_JOIN " + posts + " FORCE INDEX (msgid) ON " + alias + ".msgid = mine.msgid", "TRUE", nil
}

// idList renders ids for an IN list. They are uint64, so there is nothing to inject and nothing to bind.
func idList(ids []uint64) string {
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = strconv.FormatUint(id, 10)
	}
	return strings.Join(out, ",")
}
