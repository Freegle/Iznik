package test

import (
	"fmt"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/user"
	"github.com/freegle/iznik-server-go/utils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestValidatePartnerKeyValid(t *testing.T) {
	prefix := uniquePrefix("partner_valid")
	db := database.DBConn

	db.Exec("INSERT INTO partners_keys (partner, `key`, domain) VALUES (?, ?, ?)",
		prefix+"_partner", prefix+"_key", "test.com")

	partnerID, partnerName, domain, err := user.ValidatePartnerKey(db, prefix+"_key")
	assert.NoError(t, err)
	assert.Greater(t, partnerID, uint64(0))
	assert.Equal(t, prefix+"_partner", partnerName)
	assert.Equal(t, "test.com", domain)
}

func TestValidatePartnerKeyInvalid(t *testing.T) {
	db := database.DBConn

	_, _, _, err := user.ValidatePartnerKey(db, "nonexistent_key_xyz")
	assert.Error(t, err)
}

func TestFindByTNIdOrEmailByTNId(t *testing.T) {
	prefix := uniquePrefix("partner_findtn")
	db := database.DBConn

	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	// tnuserid is UNIQUE in production, so release it from any user left by an
	// earlier run before claiming it.
	db.Exec("UPDATE users SET tnuserid = NULL WHERE tnuserid = ?", 77777)
	db.Exec("UPDATE users SET tnuserid = ? WHERE id = ?", 77777, userID)

	found := user.FindByTNIdOrEmail(db, 77777, "")
	assert.Equal(t, userID, found)
}

func TestFindByTNIdOrEmailByEmail(t *testing.T) {
	prefix := uniquePrefix("partner_findem")
	db := database.DBConn

	email := prefix + "@test.com"
	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	db.Exec("INSERT INTO users_emails (userid, email, preferred, added) VALUES (?, ?, 1, NOW())", userID, email)

	found := user.FindByTNIdOrEmail(db, 0, email)
	assert.Equal(t, userID, found)
}

func TestFindByTNIdOrEmailNotFound(t *testing.T) {
	db := database.DBConn

	found := user.FindByTNIdOrEmail(db, 0, "nonexistent_999@test.com")
	assert.Equal(t, uint64(0), found)
}

func TestCreatePartnerUser(t *testing.T) {
	prefix := uniquePrefix("partner_create")
	db := database.DBConn

	email := prefix + "-gtest@example.com"
	// tnuserid is UNIQUE in production, so release it from any user left by an
	// earlier run before CreatePartnerUser claims it.
	db.Exec("UPDATE users SET tnuserid = NULL WHERE tnuserid = ?", 88888)
	userID, err := user.CreatePartnerUser(db, 88888, email)
	assert.NoError(t, err)
	assert.Greater(t, userID, uint64(0))

	// Verify tnuserid was set.
	var tnuserid uint64
	db.Raw("SELECT COALESCE(tnuserid, 0) FROM users WHERE id = ?", userID).Scan(&tnuserid)
	assert.Equal(t, uint64(88888), tnuserid)

	// Verify email was added.
	var emailCount int64
	db.Raw("SELECT COUNT(*) FROM users_emails WHERE userid = ? AND email = ?", userID, email).Scan(&emailCount)
	assert.Equal(t, int64(1), emailCount)

	// Verify name was extracted from email prefix (before -g).
	// The name extraction replaces underscores with spaces and title-cases.
	var fullname string
	db.Raw("SELECT fullname FROM users WHERE id = ?", userID).Scan(&fullname)
	assert.NotEmpty(t, fullname, "Name should be extracted from email")
}

func TestCreatePartnerUserNameFromAtSign(t *testing.T) {
	db := database.DBConn

	email := "john.doe@example.com"
	userID, err := user.CreatePartnerUser(db, 0, email)
	assert.NoError(t, err)
	assert.Greater(t, userID, uint64(0))

	var fullname string
	db.Raw("SELECT fullname FROM users WHERE id = ?", userID).Scan(&fullname)
	assert.Equal(t, "John Doe", fullname)
}

// A TN member can end up with TWO Freegle accounts: one carrying the tnuserid
// stamp, another owning the TN email (live case 2026-08-06). Both identities
// must be visible to callers so message actions can act as whichever owns the
// message.
func TestFindTNCandidatesTwinAccounts(t *testing.T) {
	prefix := uniquePrefix("partner_twins")
	db := database.DBConn

	tnTwin := CreateTestUser(t, prefix+"_tn", utils.SYSTEMROLE_USER)
	emailTwin := CreateTestUser(t, prefix+"_em", utils.SYSTEMROLE_USER)
	// tnuserid is UNIQUE in production - release it from earlier runs.
	db.Exec("UPDATE users SET tnuserid = NULL WHERE tnuserid = ?", 66666)
	db.Exec("UPDATE users SET tnuserid = ? WHERE id = ?", 66666, tnTwin)
	email := prefix + "-g1@test.com"
	db.Exec("INSERT INTO users_emails (userid, email, preferred, added) VALUES (?, ?, 1, NOW())", emailTwin, email)

	candidates := user.FindTNCandidates(db, 66666, email)
	assert.Equal(t, []uint64{tnTwin, emailTwin}, candidates)

	// The single-value resolver keeps its tnuserid-first preference.
	assert.Equal(t, tnTwin, user.FindByTNIdOrEmail(db, 66666, email))
}

// The prevention half: when the sync presents a known tnuserid with a NEW
// email alias (a TN username rename) before any mail has arrived from it,
// the alias must be attached to the account so the mail ingest never mints a
// twin.
func TestEnsurePartnerIdentifiersAttachesNewAlias(t *testing.T) {
	prefix := uniquePrefix("partner_ensure")
	db := database.DBConn

	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	db.Exec("UPDATE users SET tnuserid = NULL WHERE tnuserid = ?", 66668)
	db.Exec("UPDATE users SET tnuserid = ? WHERE id = ?", 66668, userID)

	newAlias := prefix + "-renamed-g9@test.com"
	user.EnsurePartnerIdentifiers(db, userID, newAlias)

	var owner uint64
	db.Table("users_emails").Select("userid").Where("email = ?", newAlias).Scan(&owner)
	assert.Equal(t, userID, owner, "the new alias must be attached to the resolved account")
}

// A site-wide ban must fail the join outright: TrashNothing must not be told
// a banned member's join succeeded.
func TestPartnerPutMemberRefusesBannedUser(t *testing.T) {
	prefix := uniquePrefix("partner_banned")
	db := database.DBConn

	partnerKey := prefix + "_key"
	db.Exec("INSERT INTO partners_keys (partner, `key`, domain) VALUES (?, ?, ?)",
		prefix+"_partner", partnerKey, "test.com")
	defer db.Exec("DELETE FROM partners_keys WHERE partner = ?", prefix+"_partner")

	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	db.Exec("UPDATE users SET banned = NOW() WHERE id = ?", userID)
	defer db.Exec("UPDATE users SET banned = NULL WHERE id = ?", userID)

	tnuserid := uint64(919192)
	db.Exec("UPDATE users SET tnuserid = NULL WHERE tnuserid = ?", tnuserid)
	db.Exec("UPDATE users SET tnuserid = ? WHERE id = ?", tnuserid, userID)

	req := httptest.NewRequest("PUT",
		fmt.Sprintf("/api/memberships?partner=%s&tnuserid=%d", partnerKey, tnuserid), nil)
	resp, err := getApp().Test(req, -1)
	require.NoError(t, err)
	assert.Equal(t, 403, resp.StatusCode, "a banned member's join must be refused, not silently accepted")
}

// An invalid partner key must be refused before anything is created.
func TestPartnerPutMemberRefusesInvalidKey(t *testing.T) {
	req := httptest.NewRequest("PUT", "/api/memberships?partner=nonexistent_key_xyz&tnuserid=1", nil)
	resp, err := getApp().Test(req, -1)
	require.NoError(t, err)
	assert.Equal(t, 403, resp.StatusCode)
}

// Pin what the two columns HOLD, which nothing did before: the direction was
// got wrong once and every test stayed green.
//
// V1's User::addEmail writes canonMail($email) and strrev(canonMail($email)) at
// both its insert sites, and canonMail strips the -gNNNN suffix and the dots out
// of the domain on purpose ("the format we have historically used"). So for a
// partner alias both columns derive from the canon, and every per-group alias of
// one member reduces to the same pair.
func TestCreatePartnerUserStoresV1CanonAndBackwards(t *testing.T) {
	prefix := uniquePrefix("partner_canon")
	db := database.DBConn

	email := prefix + "-g4707@user.trashnothing.com"
	userID, err := user.CreatePartnerUser(db, 0, email)
	require.NoError(t, err)

	var row struct {
		Canon     string `gorm:"column:canon"`
		Backwards string `gorm:"column:backwards"`
	}
	db.Table("users_emails").Select("canon, backwards").
		Where("userid = ? AND email = ?", userID, email).Scan(&row)

	wantCanon := prefix + "@usertrashnothingcom"
	assert.Equal(t, wantCanon, row.Canon,
		"canon drops the per-group suffix and the domain dots, so a member's aliases agree")
	assert.Equal(t, user.ReverseString(wantCanon), row.Backwards,
		"backwards is REVERSE(canon), the definition V1 writes")

	// A second alias of the same member must reduce to the same canon, which is
	// what stops it minting another account.
	assert.Equal(t, wantCanon, user.CanonicalizePartnerEmail(prefix+"-g1586@user.trashnothing.com"))
}

// A bare <username>@user.trashnothing.com address canonicalises as PHP's canonMail does, and as an
// alias of the same username does, so a canon lookup on either side finds the other's rows.
func TestBareTrashNothingAddressCanonicalisesAsAnAliasDoes(t *testing.T) {
	prefix := uniquePrefix("partner_bare")
	domain := "@user.trashnothing.com"

	// The same canon as an alias of the same username, and as PHP's canonMail: dots in
	// the username kept, the domain's dots dropped.
	assert.Equal(t, prefix+"@usertrashnothingcom", user.CanonicalizePartnerEmail(prefix+domain))
	assert.Equal(t, prefix+"@usertrashnothingcom", user.CanonicalizePartnerEmail(prefix+"-g7"+domain))
	assert.Equal(t, "mary.jane@usertrashnothingcom", user.CanonicalizePartnerEmail("mary.jane@user.trashnothing.com"))

	// A bare address on any other domain is an ordinary address.
	assert.Equal(t, user.CanonicalizeEmail("mary.jane@test.com"), user.CanonicalizePartnerEmail("mary.jane@test.com"))
}

func recordTNAliasReports(t *testing.T) *[]string {
	reports := []string{}
	t.Cleanup(user.SetTNAliasReporter(func(msg string) { reports = append(reports, msg) }))

	return &reports
}

func partnerJoin(t *testing.T, key string, tnuserid uint64, email string, groupID uint64) int {
	target := fmt.Sprintf("/api/memberships?partner=%s&email=%s&groupid=%d", key, url.QueryEscape(email), groupID)
	if tnuserid != 0 {
		target += fmt.Sprintf("&tnuserid=%d", tnuserid)
	}

	resp, err := getApp().Test(httptest.NewRequest("PUT", target, nil), -1)
	require.NoError(t, err)

	return resp.StatusCode
}

func partnerPromise(t *testing.T, key string, tnuserid uint64, email string, tnpostid int) int {
	return partnerAction(t, key, tnuserid, email, fmt.Sprintf(`{"tnpostid":"%d","action":"Promise"}`, tnpostid))
}

func partnerAction(t *testing.T, key string, tnuserid uint64, email string, body string) int {
	req := httptest.NewRequest("POST",
		fmt.Sprintf("/api/message?partner=%s&tnuserid=%d&email=%s", key, tnuserid, url.QueryEscape(email)),
		strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, -1)
	require.NoError(t, err)

	return resp.StatusCode
}

func addressOwner(email string) uint64 {
	var owner uint64
	database.DBConn.Table("users_emails").Select("userid").Where("email = ?", email).Scan(&owner)

	return owner
}

// giveTNAddress makes email an account's only preferred address.
func giveTNAddress(userid uint64, email string) {
	db := database.DBConn
	db.Exec("UPDATE users_emails SET preferred = 0 WHERE userid = ?", userid)
	db.Exec("INSERT INTO users_emails (userid, email, preferred, added) VALUES (?, ?, 1, NOW())", userid, email)
}

func isMember(userid, groupID uint64) bool {
	var n int64
	database.DBConn.Table("memberships").Where("userid = ? AND groupid = ?", userid, groupID).Count(&n)

	return n > 0
}

// Holding the address says nothing about who an account is, so a call naming a TN id no account
// holds resolves to nobody, not to whoever holds the address.
func TestFindTNCandidatesNeverPicksAnAccountByAddressForANamedMember(t *testing.T) {
	prefix := uniquePrefix("partner_noaddr")
	db := database.DBConn

	holder := CreateTestUser(t, prefix+"_h", utils.SYSTEMROLE_USER)
	alias := prefix + "-g7@test.com"
	giveTNAddress(holder, alias)
	db.Exec("UPDATE users SET tnuserid = NULL WHERE tnuserid = ?", 66716)

	assert.Empty(t, user.FindTNCandidates(db, 66716, alias))
	assert.Equal(t, []uint64{holder}, user.FindTNCandidates(db, 0, alias), "with no id, only an address is left")
}

// partnerCreatedAccounts counts the accounts CreatePartnerUser named from this address.
func partnerCreatedAccounts(localpart string) int64 {
	var n int64
	database.DBConn.Table("users").Where("fullname = ?", strings.Title(localpart)).Count(&n) //nolint:staticcheck

	return n
}

func TestPartnerActionIsRefusedWhileADeletedAccountHoldsTheTNId(t *testing.T) {
	prefix := uniquePrefix("partner_held_act")
	key := insertTestPartnerKey(t, prefix, "test.com")
	reports := recordTNAliasReports(t)

	deleted := CreateDeletedTestUser(t, prefix+"_d")
	stampTN(deleted, 66725)
	holder := CreateTestUser(t, prefix+"_h", utils.SYSTEMROLE_USER)
	localpart := fmt.Sprintf("heldact%d", deleted)
	alias := localpart + "-g7@test.com"
	giveTNAddress(holder, alias)

	assert.Equal(t, 403, partnerPromise(t, key, 66725, alias, 535354))

	assert.Zero(t, partnerCreatedAccounts(localpart))
	assert.Equal(t, holder, addressOwner(alias))
	assert.Empty(t, *reports)
}

func insertTestPartnerKey(t *testing.T, prefix string, domain string) string {
	db := database.DBConn
	key := prefix + "_key"
	result := db.Exec("INSERT INTO partners_keys (partner, `key`, domain) VALUES (?, ?, ?)",
		prefix+"_partner", key, domain)
	if result.Error != nil {
		t.Fatalf("ERROR: Failed to insert partner key: %v", result.Error)
	}
	return key
}
