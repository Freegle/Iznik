package test

import (
	"bytes"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/loginbackoff"
	"github.com/freegle/iznik-server-go/utils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// loginAs posts a login and returns the status and decoded body. address, when given, arrives as
// X-Real-IP, which is where the API reads the client's address from.
func loginAs(t *testing.T, payload map[string]interface{}, address string) (int, map[string]interface{}, string) {
	t.Helper()
	body, _ := json.Marshal(payload)
	req := httptest.NewRequest("POST", "/api/session", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if address != "" {
		req.Header.Set("X-Real-IP", address)
	}
	resp, err := getApp().Test(req, 5000)
	require.NoError(t, err)
	var result map[string]interface{}
	_ = json.NewDecoder(resp.Body).Decode(&result)

	return resp.StatusCode, result, resp.Header.Get("Retry-After")
}

func userWithPassword(t *testing.T, prefix string, password string) (uint64, string) {
	t.Helper()
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	salt := os.Getenv("PASSWORD_SALT")
	if salt == "" {
		salt = "zzzz"
	}
	h := sha1.New()
	h.Write([]byte(password + salt))
	database.DBConn.Exec("INSERT INTO users_logins (userid, type, uid, credentials, salt) VALUES (?, 'Native', ?, ?, ?)",
		userID, strconv.FormatUint(userID, 10), hex.EncodeToString(h.Sum(nil)), salt)

	return userID, fmt.Sprintf("%s@test.com", prefix)
}

func TestLoginRepeatedWrongPasswordsMakeTheAccountWait(t *testing.T) {
	loginbackoff.Reset()
	t.Cleanup(loginbackoff.Reset)
	_, email := userWithPassword(t, uniquePrefix("login_backoff"), "rightpassword")
	wrong := map[string]interface{}{"email": email, "password": "wrongpassword"}
	right := map[string]interface{}{"email": email, "password": "rightpassword"}

	// The first five wrong passwords get the ordinary answer.
	for i := 0; i < 5; i++ {
		status, result, _ := loginAs(t, wrong, "")
		assert.Equal(t, 403, status)
		assert.Equal(t, float64(3), result["ret"])
	}

	// The sixth is answered too, and starts the wait.
	status, _, _ := loginAs(t, wrong, "")
	assert.Equal(t, 403, status)

	// Now even the right password has to wait, so a guesser learns nothing from trying.
	status, result, retryAfter := loginAs(t, right, "")
	assert.Equal(t, 403, status)
	assert.Equal(t, float64(loginbackoff.RetLoginBackoff), result["ret"])
	assert.Equal(t, "30", retryAfter)
	assert.Equal(t, float64(30), result["retryafter"])
	assert.Equal(t, "Too many failed attempts. Please wait 30 seconds and try again, or use Forgot password.", result["status"])
	assert.Nil(t, result["jwt"])

	// The same address written with other capitals is the same member.
	status, result, _ = loginAs(t, map[string]interface{}{"email": upperFirst(email), "password": "rightpassword"}, "")
	assert.Equal(t, 403, status)
	assert.Equal(t, float64(loginbackoff.RetLoginBackoff), result["ret"])

	// Another member is not held back by this one's failures.
	_, otherEmail := userWithPassword(t, uniquePrefix("login_backoff_other"), "otherpassword")
	status, _, _ = loginAs(t, map[string]interface{}{"email": otherEmail, "password": "otherpassword"}, "")
	assert.Equal(t, 200, status)
}

func upperFirst(s string) string {
	return string(bytes.ToUpper([]byte(s[:1]))) + s[1:]
}

func TestLoginAMembersAddressesShareOneCount(t *testing.T) {
	loginbackoff.Reset()
	t.Cleanup(loginbackoff.Reset)
	prefix := uniquePrefix("login_backoff_shared")
	userID, email := userWithPassword(t, prefix, "rightpassword")
	second := prefix + "-second@test.com"
	database.DBConn.Exec("INSERT INTO users_emails (userid, email, preferred, validated) VALUES (?, ?, 0, NOW())", userID, second)
	database.DBConn.Exec("INSERT INTO users_logins (userid, type, uid, credentials) VALUES (?, 'Link', ?, ?)",
		userID, strconv.FormatUint(userID, 10), "therightkey")

	// Three wrong passwords on each address: six failures, one member.
	for i := 0; i < 3; i++ {
		status, _, _ := loginAs(t, map[string]interface{}{"email": email, "password": "wrongpassword"}, "")
		assert.Equal(t, 403, status)
		status, _, _ = loginAs(t, map[string]interface{}{"email": second, "password": "wrongpassword"}, "")
		assert.Equal(t, 403, status)
	}

	for _, right := range []map[string]interface{}{
		{"email": email, "password": "rightpassword"},
		{"email": second, "password": "rightpassword"},
	} {
		status, result, _ := loginAs(t, right, "")
		assert.Equal(t, 403, status)
		assert.Equal(t, float64(loginbackoff.RetLoginBackoff), result["ret"])
	}

	// The login link from Forgot password still works.
	status, _, _ := loginAs(t, map[string]interface{}{"u": userID, "k": "therightkey"}, "")
	assert.Equal(t, 200, status)
}

func TestLoginOneIPv6NetworkIsOneAddress(t *testing.T) {
	loginbackoff.Reset()
	t.Cleanup(loginbackoff.Reset)
	_, email := userWithPassword(t, uniquePrefix("login_backoff_v6"), "rightpassword")
	right := map[string]interface{}{"email": email, "password": "rightpassword"}

	// 2001:db8::/32 is the documentation range (RFC 3849). A new address from the same /64 each time.
	for i := 0; i < 21; i++ {
		unknown := map[string]interface{}{"email": fmt.Sprintf("%s-%d@test.com", uniquePrefix("login_backoff_v6_nobody"), i), "password": "guess"}
		status, _, _ := loginAs(t, unknown, fmt.Sprintf("2001:db8:1:2::%x", i+1))
		assert.Equal(t, 404, status)
	}

	status, result, _ := loginAs(t, right, "2001:db8:1:2::ffff")
	assert.Equal(t, 403, status)
	assert.Equal(t, float64(loginbackoff.RetLoginBackoff), result["ret"])

	// The /64 next door is someone else.
	status, _, _ = loginAs(t, right, "2001:db8:1:3::1")
	assert.Equal(t, 200, status)
}

func TestLoginSuccessStartsTheCountAgain(t *testing.T) {
	loginbackoff.Reset()
	t.Cleanup(loginbackoff.Reset)
	_, email := userWithPassword(t, uniquePrefix("login_backoff_ok"), "rightpassword")
	wrong := map[string]interface{}{"email": email, "password": "wrongpassword"}
	right := map[string]interface{}{"email": email, "password": "rightpassword"}

	for i := 0; i < 4; i++ {
		status, _, _ := loginAs(t, wrong, "")
		assert.Equal(t, 403, status)
	}
	status, _, _ := loginAs(t, right, "")
	assert.Equal(t, 200, status)

	// Five more wrong ones are again free: the four before the success no longer count.
	for i := 0; i < 5; i++ {
		status, _, _ = loginAs(t, wrong, "")
		assert.Equal(t, 403, status)
	}
	status, _, _ = loginAs(t, right, "")
	assert.Equal(t, 200, status)
}

func TestLoginOneAddressTryingManyAccountsHasToWait(t *testing.T) {
	loginbackoff.Reset()
	t.Cleanup(loginbackoff.Reset)
	// A documentation address (RFC 5737): public, and nobody's.
	const address = "203.0.113.77"
	_, email := userWithPassword(t, uniquePrefix("login_backoff_addr"), "rightpassword")
	right := map[string]interface{}{"email": email, "password": "rightpassword"}

	// One failure each against many addresses that do not exist: no single account count is reached.
	for i := 0; i < 21; i++ {
		unknown := map[string]interface{}{"email": fmt.Sprintf("%s-%d@test.com", uniquePrefix("login_backoff_nobody"), i), "password": "guess"}
		status, result, _ := loginAs(t, unknown, address)
		assert.Equal(t, 404, status)
		assert.Equal(t, float64(2), result["ret"])
	}

	// The address now waits, whoever it tries.
	status, result, _ := loginAs(t, right, address)
	assert.Equal(t, 403, status)
	assert.Equal(t, float64(loginbackoff.RetLoginBackoff), result["ret"])

	// The member themselves, from somewhere else, is not held.
	status, _, _ = loginAs(t, right, "203.0.113.78")
	assert.Equal(t, 200, status)
}

func TestLoginAnAddressThatIsNotPublicIsNotCounted(t *testing.T) {
	loginbackoff.Reset()
	t.Cleanup(loginbackoff.Reset)
	_, email := userWithPassword(t, uniquePrefix("login_backoff_private"), "rightpassword")

	// A proxy's private address stands for everyone behind it, so it is never made to wait.
	for i := 0; i < 25; i++ {
		unknown := map[string]interface{}{"email": fmt.Sprintf("%s-%d@test.com", uniquePrefix("login_backoff_private_nobody"), i), "password": "guess"}
		status, _, _ := loginAs(t, unknown, "10.0.0.9")
		assert.Equal(t, 404, status)
	}
	status, _, _ := loginAs(t, map[string]interface{}{"email": email, "password": "rightpassword"}, "10.0.0.9")
	assert.Equal(t, 200, status)
}

func TestLoginWrongLinkKeysHoldTheAddressNotTheMember(t *testing.T) {
	loginbackoff.Reset()
	t.Cleanup(loginbackoff.Reset)
	const address = "203.0.113.90"
	userID, email := userWithPassword(t, uniquePrefix("login_backoff_link"), "rightpassword")
	database.DBConn.Exec("INSERT INTO users_logins (userid, type, uid, credentials) VALUES (?, 'Link', ?, ?)",
		userID, strconv.FormatUint(userID, 10), "therightkey")
	wrong := map[string]interface{}{"u": userID, "k": "awrongkey"}
	right := map[string]interface{}{"u": userID, "k": "therightkey"}

	for i := 0; i < 21; i++ {
		status, result, _ := loginAs(t, wrong, address)
		assert.Equal(t, 403, status)
		assert.Equal(t, float64(3), result["ret"])
	}

	// The address now waits for another wrong key.
	status, result, _ := loginAs(t, wrong, address)
	assert.Equal(t, 403, status)
	assert.Equal(t, float64(loginbackoff.RetLoginBackoff), result["ret"])

	// The member is not held: their password works from elsewhere, and the right key works.
	status, _, _ = loginAs(t, map[string]interface{}{"email": email, "password": "rightpassword"}, "203.0.113.91")
	assert.Equal(t, 200, status)
	status, _, _ = loginAs(t, right, address)
	assert.Equal(t, 200, status)
}

func signupAs(t *testing.T, email string, password string) (int, map[string]interface{}) {
	t.Helper()
	body, _ := json.Marshal(map[string]interface{}{"email": email, "password": password, "firstname": "Test", "lastname": "User"})
	req := httptest.NewRequest("PUT", "/api/user", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, 5000)
	require.NoError(t, err)
	var result map[string]interface{}
	_ = json.NewDecoder(resp.Body).Decode(&result)
	return resp.StatusCode, result
}

// Signing up with an address in use and its password signs in, so it counts towards the back-off.
func TestLoginSignupPasswordCountsTowardsBackoff(t *testing.T) {
	loginbackoff.Reset()
	t.Cleanup(loginbackoff.Reset)
	_, email := userWithPassword(t, uniquePrefix("signup_backoff"), "rightpassword")

	status, result := signupAs(t, email, "rightpassword")
	assert.Equal(t, 200, status)
	assert.NotEmpty(t, result["jwt"], "the right password still signs in")

	status, _ = signupAs(t, email, "wrongpassword")
	assert.Equal(t, 409, status, "a wrong password says the address is in use")
	for i := 0; i < 10 && status == 409; i++ {
		status, _ = signupAs(t, email, "wrongpassword")
	}

	// While held, the member is told to wait, not that the address is taken. The sign-up form shows
	// "message", the login form "status".
	status, result = signupAs(t, email, "rightpassword")
	assert.Equal(t, 403, status)
	assert.Equal(t, float64(loginbackoff.RetLoginBackoff), result["ret"])
	assert.Contains(t, result["message"], "Too many failed attempts. Please wait")
	assert.Equal(t, result["status"], result["message"])
	assert.Nil(t, result["jwt"])

	// The login form is held back by the same count.
	status, result, _ = loginAs(t, map[string]interface{}{"email": email, "password": "rightpassword"}, "")
	assert.Equal(t, 403, status)
	assert.Equal(t, float64(loginbackoff.RetLoginBackoff), result["ret"])
}

// An old SHA-1 password still signs in, and is rewritten as argon2id when the setting asks for it.
func TestLoginOldSha1PasswordUpgradedWhenAsked(t *testing.T) {
	loginbackoff.Reset()
	t.Cleanup(loginbackoff.Reset)

	t.Setenv("PASSWORD_HASH_FORMAT", "")
	userID, email := userWithPassword(t, uniquePrefix("pw_keep"), "rightpassword")
	status, _, _ := loginAs(t, map[string]interface{}{"email": email, "password": "rightpassword"}, "")
	assert.Equal(t, 200, status)
	var cred string
	database.DBConn.Raw("SELECT credentials FROM users_logins WHERE userid = ? AND type = 'Native'", userID).Scan(&cred)
	assert.Len(t, cred, 40, "with the setting unset the row stays as it was")

	t.Setenv("PASSWORD_HASH_FORMAT", "argon2id")
	userID, email = userWithPassword(t, uniquePrefix("pw_upgrade"), "rightpassword")
	status, _, _ = loginAs(t, map[string]interface{}{"email": email, "password": "rightpassword"}, "")
	assert.Equal(t, 200, status)
	database.DBConn.Raw("SELECT credentials FROM users_logins WHERE userid = ? AND type = 'Native'", userID).Scan(&cred)
	assert.True(t, strings.HasPrefix(cred, "$argon2id$v=19$m=19456,t=2,p=1$"), "upgraded: %s", cred)

	// The upgraded row signs in, and a wrong password still does not.
	status, _, _ = loginAs(t, map[string]interface{}{"email": email, "password": "rightpassword"}, "")
	assert.Equal(t, 200, status)
	status, _, _ = loginAs(t, map[string]interface{}{"email": email, "password": "wrongpassword"}, "")
	assert.Equal(t, 403, status)

	// A new password set with the setting on is stored as argon2id.
	status, result := signupAs(t, uniquePrefix("pw_new")+"@example.com", "anewpassword")
	assert.Equal(t, 200, status)
	newID := uint64(result["id"].(float64))
	database.DBConn.Raw("SELECT credentials FROM users_logins WHERE userid = ? AND type = 'Native'", newID).Scan(&cred)
	assert.True(t, strings.HasPrefix(cred, "$argon2id$"), "new: %s", cred)
}
