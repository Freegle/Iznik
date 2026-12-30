package message

// Tests for the pure (no-DB) renderer in membership.go: which posts are approved in the viewer's groups, which
// the browse feed, its unseen count and the combined browse query all start from. What it finds is tested
// against a database in test/mygroups_posts_test.go.

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

var testCut = oldPostCut{from: "2026-09-20 00:00:00", id: 4000}

func manyGroups(n int) []uint64 {
	ids := make([]uint64, n)
	for i := range ids {
		ids[i] = uint64(i + 1)
	}
	return ids
}

func TestPostsInGroups_StartsFromTheGroups(t *testing.T) {
	from, where, args := postsInGroups("ms", []uint64{12, 7, 45}, 99, testCut)

	// Both halves have the groups as constants, which is what lets an index find them.
	assert.Equal(t, 2, strings.Count(from, "mg.groupid IN (12,7,45)"))
	assert.Contains(t, from, "mg.arrival >= '2026-09-20 00:00:00'")
	assert.Contains(t, from, "old.msgid < 4000")
	// Without these MySQL walks every live post for a member in several groups.
	assert.Contains(t, from, "STRAIGHT_JOIN messages_spatial ms FORCE INDEX (msgid) ON ms.msgid = mine.msgid")
	// And without this it can start from a group's whole history instead of the old live posts.
	assert.Contains(t, from, "messages_spatial old FORCE INDEX (msgid) STRAIGHT_JOIN messages_groups mg")
	assert.NotContains(t, strings.ToLower(from), "memberships")
	assert.Equal(t, "TRUE", where)
	assert.Empty(t, args)
}

func TestPostsInGroups_HonoursTheAlias(t *testing.T) {
	// message.Groups uses the table's own name, the isochrone feed its ms alias.
	from, _, _ := postsInGroups("messages_spatial", []uint64{3}, 99, testCut)

	assert.Contains(t, from, "ON messages_spatial.msgid = mine.msgid")
}

func TestPostsInGroups_NoGroupsIsAlwaysFalse(t *testing.T) {
	from, where, args := postsInGroups("ms", nil, 99, testCut)

	assert.Equal(t, "messages_spatial ms", from)
	assert.Equal(t, "FALSE", where)
	assert.NotContains(t, from+where, "IN ()", "an empty IN list is a syntax error")
	assert.Empty(t, args)
}

func TestPostsInGroups_ManyGroupsAsksOfEachPost(t *testing.T) {
	from, where, args := postsInGroups("ms", manyGroups(maxGroupsToListPosts+1), 99, testCut)

	assert.Equal(t, "messages_spatial ms", from)
	assert.Contains(t, strings.ToLower(where), "inner join memberships")
	assert.Contains(t, where, "mg.msgid = ms.msgid")
	assert.Equal(t, []interface{}{uint64(99)}, args, "it binds the viewer and does not list the groups")

	from, where, _ = postsInGroups("ms", manyGroups(maxGroupsToListPosts), 99, testCut)
	assert.Contains(t, from, "mine")
	assert.Equal(t, "TRUE", where)
}

func TestPostsInGroups_KeepsApprovedAndUndeleted(t *testing.T) {
	// Every form has to leave out a rejected post, and a copy that was removed when the origin was.
	for groups, want := range map[int]int{2: 2, maxGroupsToListPosts + 1: 1} {
		from, where, _ := postsInGroups("ms", manyGroups(groups), 99, testCut)
		assert.Equal(t, want, strings.Count(from+where, "mg.collection = 'Approved'"))
		assert.Equal(t, want, strings.Count(from+where, "mg.deleted = 0"))
	}
}
