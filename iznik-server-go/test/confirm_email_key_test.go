package test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http/httptest"
	"testing"

	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/user"
	"github.com/freegle/iznik-server-go/utils"
	"github.com/stretchr/testify/assert"
)

// confirmKey makes a key as the batch does (App\Support\EmailConfirmKey): for the member who asked,
// to add an address nobody has (holder 0) or to join the account holder that has it as well.
func confirmKey(requester, holder uint64) string {
	letter := "a"
	if holder > 0 {
		letter = "j"
	}
	start := fmt.Sprintf("%d%s%d-", requester, letter, holder)
	return start + utils.RandomHex(16)[:32-len(start)]
}

// confirmWith sends a key as the confirm page does, and returns the status, ret and body.
func confirmWith(token, key string) (int, float64, string) {
	body, _ := json.Marshal(map[string]interface{}{"key": key})
	req := httptest.NewRequest("PATCH", "/api/session?jwt="+token, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req, 10000)
	raw, _ := io.ReadAll(resp.Body)
	var result map[string]interface{}
	json.Unmarshal(raw, &result)
	ret, _ := result["ret"].(float64)
	return resp.StatusCode, ret, string(raw)
}

// waitingAddress stores an address with a key waiting to be confirmed. holder 0 means nobody has it.
func waitingAddress(t *testing.T, email, key string, holder uint64) {
	db := database.DBConn
	var userid interface{}
	if holder > 0 {
		userid = holder
	}
	canon := user.CanonicalizeEmail(email)
	db.Exec("INSERT INTO users_emails (email, canon, backwards, validatekey, validatetime, userid) VALUES (?, ?, ?, ?, NOW(), ?)",
		email, canon, reverseString(canon), key, userid)
	t.Cleanup(func() { db.Exec("DELETE FROM users_emails WHERE email = ?", email) })
}

func addressHolder(email string) (holder uint64, key *string) {
	var row struct {
		Userid      *uint64
		Validatekey *string
	}
	database.DBConn.Raw("SELECT userid, validatekey FROM users_emails WHERE email = ?", email).Scan(&row)
	if row.Userid != nil {
		holder = *row.Userid
	}
	return holder, row.Validatekey
}

// The link adds the address to the account that asked for it, whoever opens it.
func TestConfirmKeyIsOnlyForTheMemberWhoAsked(t *testing.T) {
	prefix := uniquePrefix("confirm_owner")
	asked := CreateTestUser(t, prefix+"_asked", utils.SYSTEMROLE_USER)
	_, askedToken := CreateTestSession(t, asked)
	other := CreateTestUser(t, prefix+"_other", utils.SYSTEMROLE_USER)
	_, otherToken := CreateTestSession(t, other)

	address := prefix + "_new@test.com"
	key := confirmKey(asked, 0)
	waitingAddress(t, address, key, 0)

	status, _, body := confirmWith(otherToken, key)
	assert.Equal(t, 403, status)
	assert.Contains(t, body, "different Freegle account", "the page can say why")
	holder, waiting := addressHolder(address)
	assert.Equal(t, uint64(0), holder, "the address was not added to the member who opened the link")
	assert.NotNil(t, waiting, "the key still works for the member who asked")

	status, ret, _ := confirmWith(askedToken, key)
	assert.Equal(t, 200, status)
	assert.Equal(t, float64(0), ret)
	holder, waiting = addressHolder(address)
	assert.Equal(t, asked, holder)
	assert.Nil(t, waiting, "the key is spent")
}

// Two accounts are joined only by a key whose email said they would be.
func TestConfirmKeyJoinsAccountsOnlyWhenTheEmailSaidSo(t *testing.T) {
	prefix := uniquePrefix("confirm_join")
	asked := CreateTestUser(t, prefix+"_asked", utils.SYSTEMROLE_USER)
	_, askedToken := CreateTestSession(t, asked)
	holder := CreateTestUser(t, prefix+"_holder", utils.SYSTEMROLE_USER)
	_, holderToken := CreateTestSession(t, holder)

	// The address was free when the link was sent, and is on another account by the time it is used.
	address := prefix + "_taken@test.com"
	adds := confirmKey(asked, 0)
	waitingAddress(t, address, adds, holder)

	status, _, body := confirmWith(askedToken, adds)
	assert.Equal(t, 403, status)
	assert.Contains(t, body, "out of date", "the page says to ask for a new link")
	assert.True(t, userExists(holder), "nothing was joined")
	has, _ := addressHolder(address)
	assert.Equal(t, holder, has, "the address stays where it is")

	joins := confirmKey(asked, holder)
	database.DBConn.Exec("UPDATE users_emails SET validatekey = ? WHERE email = ?", joins, address)

	// The member with the address opens the link signed in as themself.
	status, _, _ = confirmWith(holderToken, joins)
	assert.Equal(t, 403, status)
	assert.True(t, userExists(asked) && userExists(holder), "nothing was joined")

	status, ret, _ := confirmWith(askedToken, joins)
	assert.Equal(t, 200, status)
	assert.Equal(t, float64(0), ret)
	assert.False(t, userExists(holder), "joined into the account that asked")
	has, _ = addressHolder(address)
	assert.Equal(t, asked, has)
}

// A key joins only the account its email named. If the address has gone to another account since,
// as when a moderator merges the named account into a third, the link is refused.
func TestConfirmKeyJoinsOnlyTheAccountTheEmailNamed(t *testing.T) {
	prefix := uniquePrefix("confirm_named")
	asked := CreateTestUser(t, prefix+"_asked", utils.SYSTEMROLE_USER)
	_, askedToken := CreateTestSession(t, asked)
	named := CreateTestUser(t, prefix+"_named", utils.SYSTEMROLE_USER)
	third := CreateTestUser(t, prefix+"_third", utils.SYSTEMROLE_USER)

	address := prefix + "_moved@test.com"
	waitingAddress(t, address, confirmKey(asked, named), third)
	_, key := addressHolder(address)

	status, _, body := confirmWith(askedToken, *key)
	assert.Equal(t, 403, status)
	assert.Contains(t, body, "out of date")
	assert.True(t, userExists(third), "the account the email did not name was not joined")
	has, waiting := addressHolder(address)
	assert.Equal(t, third, has, "the address stays where it is")
	assert.NotNil(t, waiting)
}

// A key that exists but can no longer be used (in an older format, undated, or more than 7 days old)
// gets a 403 saying the link is out of date, so the page does not mistake it for one used already.
// A key that matches nothing still gets ret 11.
func TestConfirmKeyThatCanNoLongerBeUsedIsOutOfDate(t *testing.T) {
	prefix := uniquePrefix("confirm_old")
	member := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, member)

	refused := func(email string) {
		t.Helper()
		_, key := addressHolder(email)
		status, _, body := confirmWith(token, *key)
		assert.Equal(t, 403, status, email)
		assert.Contains(t, body, "out of date", email)
		holder, waiting := addressHolder(email)
		assert.Equal(t, uint64(0), holder, "the address was not added")
		assert.NotNil(t, waiting)
	}

	old := prefix + "_old@test.com"
	waitingAddress(t, old, utils.RandomHex(16), 0)
	refused(old)

	undated := prefix + "_undated@test.com"
	waitingAddress(t, undated, confirmKey(member, 0), 0)
	database.DBConn.Exec("UPDATE users_emails SET validatetime = NULL WHERE email = ?", undated)
	refused(undated)

	expired := prefix + "_expired@test.com"
	waitingAddress(t, expired, confirmKey(member, 0), 0)
	database.DBConn.Exec("UPDATE users_emails SET validatetime = NOW() - INTERVAL 8 DAY WHERE email = ?", expired)
	refused(expired)

	status, ret, _ := confirmWith(token, confirmKey(member, 0))
	assert.Equal(t, 200, status)
	assert.Equal(t, float64(11), ret, "a key that matches nothing")
}

// moveKey makes a key whose email said the address would only move to the member who asked.
func moveKey(requester, holder uint64) string {
	start := fmt.Sprintf("%da%d-", requester, holder)
	return start + utils.RandomHex(16)[:32-len(start)]
}

func systemRoleOf(id uint64) string {
	var role string
	database.DBConn.Raw("SELECT systemrole FROM users WHERE id = ?", id).Scan(&role)
	return role
}

// A key whose email said the address would only move moves it, and joins nothing.
func TestConfirmKeyThatOnlyMovesJoinsNothing(t *testing.T) {
	prefix := uniquePrefix("confirm_move")
	asked := CreateTestUser(t, prefix+"_asked", utils.SYSTEMROLE_USER)
	_, askedToken := CreateTestSession(t, asked)
	holder := CreateTestUser(t, prefix+"_holder", utils.SYSTEMROLE_USER)

	address := prefix + "_moving@test.com"
	key := moveKey(asked, holder)
	waitingAddress(t, address, key, holder)

	status, ret, _ := confirmWith(askedToken, key)
	assert.Equal(t, 200, status)
	assert.Equal(t, float64(0), ret)
	assert.True(t, userExists(holder), "nothing was joined")
	has, waiting := addressHolder(address)
	assert.Equal(t, asked, has, "the address moved")
	assert.Nil(t, waiting, "the key is spent")
}

// Confirming an address never joins in an account with a higher system role than the member who
// asked, even with a key that says it may (as one written before this rule would). The address
// moves, as it does for any two accounts that may not be joined.
func TestConfirmKeyDoesNotJoinAnAccountWithAHigherSystemRole(t *testing.T) {
	for _, c := range []struct{ mine, theirs string }{
		{utils.SYSTEMROLE_USER, utils.SYSTEMROLE_MODERATOR},
		{utils.SYSTEMROLE_MODERATOR, utils.SYSTEMROLE_SUPPORT},
		{utils.SYSTEMROLE_SUPPORT, utils.SYSTEMROLE_ADMIN},
	} {
		prefix := uniquePrefix("confirm_role")
		asked := CreateTestUser(t, prefix+"_asked", c.mine)
		_, askedToken := CreateTestSession(t, asked)
		holder := CreateTestUser(t, prefix+"_holder", c.theirs)

		address := prefix + "_staff@test.com"
		key := confirmKey(asked, holder)
		waitingAddress(t, address, key, holder)

		status, ret, _ := confirmWith(askedToken, key)
		assert.Equal(t, 200, status, "%s asking about %s", c.mine, c.theirs)
		assert.Equal(t, float64(0), ret)
		assert.True(t, userExists(holder), "%s was not joined into %s", c.theirs, c.mine)
		assert.Equal(t, c.mine, systemRoleOf(asked), "no higher system role was gained")
	}

	// The same system role may be joined.
	prefix := uniquePrefix("confirm_same")
	asked := CreateTestUser(t, prefix+"_asked", utils.SYSTEMROLE_SUPPORT)
	_, askedToken := CreateTestSession(t, asked)
	holder := CreateTestUser(t, prefix+"_holder", utils.SYSTEMROLE_SUPPORT)
	address := prefix + "_same@test.com"
	key := confirmKey(asked, holder)
	waitingAddress(t, address, key, holder)

	status, _, _ := confirmWith(askedToken, key)
	assert.Equal(t, 200, status)
	assert.False(t, userExists(holder), "joined")
}
