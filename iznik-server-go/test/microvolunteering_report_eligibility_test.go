package test

import (
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/microvolunteering"
	"github.com/freegle/iznik-server-go/utils"
	"github.com/stretchr/testify/assert"
)

// ageAccount makes an account look as if it was made the given number of days ago.
func ageAccount(userid uint64, days int) {
	database.DBConn.Exec("UPDATE users SET added = DATE_SUB(NOW(), INTERVAL ? DAY) WHERE id = ?", days, userid)
}

// eligibleReporter makes an account that counts towards the two reports: more than
// seven days old and a member of the community.
func eligibleReporter(t *testing.T, prefix string, groupid uint64) uint64 {
	uid := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	CreateTestMembership(t, uid, groupid, utils.ROLE_MEMBER)
	ageAccount(uid, 30)
	return uid
}

func reportVerdictsFor(msgid uint64) int64 {
	var n int64
	database.DBConn.Raw("SELECT COUNT(*) FROM microactions WHERE msgid = ?", msgid).Scan(&n)
	return n
}

// A new account's report is recorded but does not count towards the two.
func TestReportFromANewAccountDoesNotCount(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("rvnew")
	group := CreateTestGroup(t, prefix)
	poster := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	msgid := CreateTestMessage(t, poster, group, "OFFER: rvnew "+prefix, 51.5, -0.1)

	old := eligibleReporter(t, prefix+"_old", group)
	fresh := CreateTestUser(t, prefix+"_fresh", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, fresh, group, utils.ROLE_MEMBER)
	ageAccount(fresh, 3)

	microvolunteering.RecordReportVerdict(db, old, msgid, group, "spam")
	microvolunteering.RecordReportVerdict(db, fresh, msgid, group, "spam")

	assert.Equal(t, int64(2), reportVerdictsFor(msgid), "both reports are still recorded")
	assert.Equal(t, utils.COLLECTION_APPROVED, collectionOf(msgid, group),
		"an account made three days ago must not count towards the two")
}

// A report from somebody who is not a member of any community the post is on is
// recorded but does not count.
func TestReportFromANonMemberDoesNotCount(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("rvnonmem")
	group := CreateTestGroup(t, prefix)
	other := CreateTestGroup(t, prefix+"o")
	poster := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	msgid := CreateTestMessage(t, poster, group, "OFFER: rvnonmem "+prefix, 51.5, -0.1)

	old := eligibleReporter(t, prefix+"_old", group)
	elsewhere := eligibleReporter(t, prefix+"_else", other)

	microvolunteering.RecordReportVerdict(db, old, msgid, group, "spam")
	microvolunteering.RecordReportVerdict(db, elsewhere, msgid, group, "spam")

	assert.Equal(t, int64(2), reportVerdictsFor(msgid))
	assert.Equal(t, utils.COLLECTION_APPROVED, collectionOf(msgid, group),
		"a member of another community only must not count")

	// A second member who qualifies brings it to two.
	third := eligibleReporter(t, prefix+"_third", group)
	microvolunteering.RecordReportVerdict(db, third, msgid, group, "spam")
	assert.Equal(t, utils.COLLECTION_PENDING, collectionOf(msgid, group))
}

// A report recorded earlier counts by the same rule when the next arrives: the new
// account that reported first does not count even after a qualifying second report.
func TestEarlierReportsCountByTheSameRule(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("rvearly")
	group := CreateTestGroup(t, prefix)
	poster := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	msgid := CreateTestMessage(t, poster, group, "OFFER: rvearly "+prefix, 51.5, -0.1)

	fresh := CreateTestUser(t, prefix+"_fresh", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, fresh, group, utils.ROLE_MEMBER)
	microvolunteering.RecordReportVerdict(db, fresh, msgid, group, "spam")

	old := eligibleReporter(t, prefix+"_old", group)
	microvolunteering.RecordReportVerdict(db, old, msgid, group, "spam")
	assert.Equal(t, utils.COLLECTION_APPROVED, collectionOf(msgid, group))
}

// For a TrashNothing post nobody addressed to a community, membership of any one
// community is enough, but the account must still be more than seven days old.
func TestUnaddressedPostCountsAnyCommunityMember(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("rvunaddr")
	group := CreateTestGroup(t, prefix)
	other := CreateTestGroup(t, prefix+"o")
	poster := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	msgid := CreateTestMessage(t, poster, group, "OFFER: rvunaddr "+prefix, 51.5, -0.1)
	makeUnaddressed(msgid)

	first := eligibleReporter(t, prefix+"_r1", other)
	noMembership := CreateTestUser(t, prefix+"_none", utils.SYSTEMROLE_USER)
	ageAccount(noMembership, 30)
	fresh := CreateTestUser(t, prefix+"_fresh", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, fresh, other, utils.ROLE_MEMBER)

	microvolunteering.RecordReportVerdict(db, first, msgid, group, "spam")
	microvolunteering.RecordReportVerdict(db, noMembership, msgid, group, "spam")
	microvolunteering.RecordReportVerdict(db, fresh, msgid, group, "spam")
	assert.Nil(t, messageDeletedAt(msgid), "neither a non-member nor a new account counts")

	second := eligibleReporter(t, prefix+"_r2", other)
	microvolunteering.RecordReportVerdict(db, second, msgid, group, "spam")
	assert.NotNil(t, messageDeletedAt(msgid), "two members of any community remove it")
}

// The in-app check counts by the same rule as the report button.
func TestCheckMessageRejectFromANewAccountDoesNotCount(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("rvcheck")
	group := CreateTestGroup(t, prefix)
	poster := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	msgid := CreateTestMessage(t, poster, group, "OFFER: rvcheck "+prefix, 51.5, -0.1)

	old := eligibleReporter(t, prefix+"_old", group)
	microvolunteering.RecordReportVerdict(db, old, msgid, group, "spam")

	fresh := CreateTestUser(t, prefix+"_fresh", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, fresh, group, utils.ROLE_MEMBER)
	_, token := CreateTestSession(t, fresh)
	status := postMicroVolunteeringReject(t, token, msgid)
	assert.Equal(t, 200, status, "the new account's answer is still accepted")
	assert.Equal(t, utils.COLLECTION_APPROVED, collectionOf(msgid, group))
}

func postMicroVolunteeringReject(t *testing.T, token string, msgid uint64) int {
	body := fmt.Sprintf(`{"msgid":%d,"response":"Reject","comments":"Not right","msgcategory":"ShouldntBeHere"}`, msgid)
	req := httptest.NewRequest("POST", "/api/microvolunteering?jwt="+token, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	return resp.StatusCode
}
