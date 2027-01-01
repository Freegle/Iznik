package newsfeed

import (
	"strings"
	"testing"

	"github.com/freegle/iznik-server-go/utils"
	"github.com/stretchr/testify/assert"
)

func TestFeedQueryHasAnArgumentForEachPlaceholder(t *testing.T) {
	q := feedQuery{myid: 7, start: "2025-12-29"}
	q.add("position", inBox+" AND newsfeed.type IN (?, ?)", "ST_Distance(position, ST_SRID(POINT(?, ?), ?)) ASC", 20,
		boxArgs(51, -1, 52, 1), []interface{}{"a", "b"}, nil, []interface{}{0.5, 51.5, utils.SRID})
	q.add("pinned", "newsfeed.pinned = 1", "newsfeed.timestamp DESC", 5)

	assert.Len(t, q.parts, 2)
	assert.Equal(t, strings.Count(strings.Join(q.parts, ""), "?"), len(q.args))
	assert.Contains(t, q.parts[0], "FORCE INDEX (position)")
	assert.Contains(t, q.parts[0], "LIMIT 20)")
	assert.Equal(t, utils.NEWSFEED_MODSTATUS_SUPPRESSED, q.args[len(q.args)-5], "the second part starts with the shared arguments")
}
