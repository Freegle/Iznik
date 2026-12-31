package test

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/session"
	"github.com/freegle/iznik-server-go/utils"
	"github.com/golang-jwt/jwt/v4"
	"github.com/stretchr/testify/assert"
)

// Deep review round 2: session and group.

// The community page is public, so its volunteer list must not carry a volunteer's own address.
func TestGroupShowmodsDoNotExposeEmail(t *testing.T) {
	prefix := uniquePrefix("drshowmodmail")
	groupID := CreateTestGroup(t, prefix)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)

	db := database.DBConn
	db.Exec("UPDATE users_emails SET preferred = 1 WHERE userid = ?", modID)

	// No login: this is what any visitor or crawler sees.
	resp, _ := getApp().Test(httptest.NewRequest("GET", "/api/group/"+fmt.Sprint(groupID), nil))
	assert.Equal(t, 200, resp.StatusCode)

	var parsed struct {
		Showmods []map[string]interface{} `json:"showmods"`
	}
	json.Unmarshal(rsp(resp), &parsed)

	found := false
	for _, v := range parsed.Showmods {
		if uint64(v["id"].(float64)) == modID {
			found = true
			_, hasEmail := v["email"]
			assert.False(t, hasEmail, "A volunteer's email address must not be in the public community response")
			_, hasSettings := v["settings"]
			assert.False(t, hasSettings, "A volunteer's membership settings must not be in the public community response")
		}
	}
	assert.True(t, found, "The moderator should still be listed as a volunteer")
}

// The per-community badge must count spam on the same terms as the total in GET /session and the
// review list: spam older than 30 days has aged out of the queue.
func TestGroupWorkSpamAgedOutIsNotCounted(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("drspamage")

	groupID := CreateTestGroup(t, prefix)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, token := CreateTestSession(t, modID)
	senderID := CreateTestUser(t, prefix+"_sender", utils.SYSTEMROLE_USER)

	var ids []uint64
	for i, days := range []int{1, 40} {
		db.Exec("INSERT INTO messages (fromuser, type, subject, textbody, message) VALUES (?, 'Offer', ?, 'Body', 'Body')",
			senderID, fmt.Sprintf("Spam %d", i))
		var msgID uint64
		db.Raw("SELECT id FROM messages WHERE fromuser = ? ORDER BY id DESC LIMIT 1", senderID).Scan(&msgID)
		db.Exec("INSERT INTO messages_groups (msgid, groupid, collection, deleted, arrival) VALUES (?, ?, 'Spam', 0, NOW() - INTERVAL ? DAY)",
			msgID, groupID, days)
		ids = append(ids, msgID)
	}

	resp, _ := getApp().Test(httptest.NewRequest("GET", "/api/group/work?jwt="+token, nil))
	assert.Equal(t, 200, resp.StatusCode)

	var result []map[string]interface{}
	json.Unmarshal(rsp(resp), &result)

	var spam float64 = -1
	for _, w := range result {
		if uint64(w["groupid"].(float64)) == groupID {
			spam = w["spam"].(float64)
		}
	}
	assert.Equal(t, float64(1), spam, "Only the recent spam post is in the queue")

	for _, id := range ids {
		db.Exec("DELETE FROM messages_groups WHERE msgid = ?", id)
		db.Exec("DELETE FROM messages WHERE id = ?", id)
	}
}

func nativeHash(password string) (string, string) {
	salt := os.Getenv("PASSWORD_SALT")
	if salt == "" {
		salt = "zzzz"
	}
	h := sha1.New()
	h.Write([]byte(password + salt))
	return hex.EncodeToString(h.Sum(nil)), salt
}

func postPasswordLogin(email, password string) (int, float64) {
	body, _ := json.Marshal(map[string]interface{}{"email": email, "password": password})
	req := httptest.NewRequest("POST", "/api/session", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req, 5000)
	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	ret, _ := result["ret"].(float64)
	return resp.StatusCode, ret
}

// Some accounts hold an older password row whose uid is not their user id (left over from a merge).
// Setting a new password has to replace it, or the old password keeps working.
func TestPasswordChangeRetiresOlderNativeRow(t *testing.T) {
	session.ResetLoginBackoff()
	db := database.DBConn
	prefix := uniquePrefix("drpwchange")
	email := fmt.Sprintf("%s@test.com", prefix)
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)

	oldHash, salt := nativeHash("oldpassword")
	db.Exec("INSERT INTO users_logins (userid, type, uid, credentials, salt) VALUES (?, 'Native', ?, ?, ?)",
		userID, "legacy-"+prefix, oldHash, salt)
	// Rows with no uid at all exist too.
	db.Exec("INSERT INTO users_logins (userid, type, uid, credentials, salt) VALUES (?, 'Native', NULL, ?, ?)",
		userID, oldHash, salt)

	code, _ := postPasswordLogin(email, "oldpassword")
	assert.Equal(t, 200, code, "Setup: the old password works before the change")

	body, _ := json.Marshal(map[string]interface{}{"password": "newpassword"})
	req := httptest.NewRequest("PATCH", "/api/session?jwt="+token, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req, 5000)
	assert.Equal(t, 200, resp.StatusCode)

	code, _ = postPasswordLogin(email, "newpassword")
	assert.Equal(t, 200, code, "The new password works")

	code, ret := postPasswordLogin(email, "oldpassword")
	assert.Equal(t, 403, code, "The old password must stop working")
	assert.Equal(t, float64(3), ret)

	var rows int64
	db.Raw("SELECT COUNT(*) FROM users_logins WHERE userid = ? AND type = 'Native'", userID).Scan(&rows)
	assert.Equal(t, int64(1), rows, "One password row remains")

	db.Exec("DELETE FROM users_logins WHERE userid = ?", userID)
	db.Exec("DELETE FROM sessions WHERE userid = ?", userID)
}

// A partner that deletes a member must also end the member's logins, as the member's own delete does.
func TestPartnerForgetEndsSessions(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("drpartnerforget")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	CreateTestSession(t, userID)
	db.Exec("UPDATE users SET ljuserid = ? WHERE id = ?", userID, userID)

	partnerKey := "key-" + prefix
	db.Exec("INSERT INTO partners_keys (partner, `key`) VALUES (?, ?)", prefix+"_lovejunk", partnerKey)
	defer db.Exec("DELETE FROM partners_keys WHERE partner = ?", prefix+"_lovejunk")

	body, _ := json.Marshal(map[string]interface{}{"action": "Forget", "partner": partnerKey, "id": userID})
	resp := postSession(string(body))
	assert.Equal(t, 200, resp.StatusCode)

	var sessions int64
	db.Raw("SELECT COUNT(*) FROM sessions WHERE userid = ?", userID).Scan(&sessions)
	assert.Equal(t, int64(0), sessions, "A deleted member must not stay logged in")
}

// Google says whether it has verified the address. An unverified one must not be matched to an
// existing account.
func TestGoogleLoginUnverifiedEmailDoesNotMatchExistingAccount(t *testing.T) {
	prefix := uniquePrefix("drgoogleunverified")
	email := fmt.Sprintf("%s@test.com", prefix)
	victimID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	clientID := "test-google-client-id"
	uid := "google-uid-" + prefix

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{
			"sub": uid, "email": email, "email_verified": "false",
			"given_name": "Some", "family_name": "One", "name": "Some One", "aud": clientID,
		})
	}))
	defer server.Close()

	os.Setenv("GOOGLE_TOKENINFO_URL", server.URL)
	os.Setenv("GOOGLE_CLIENT_ID", clientID)
	defer os.Unsetenv("GOOGLE_TOKENINFO_URL")
	defer os.Unsetenv("GOOGLE_CLIENT_ID")

	resp := postSession(`{"googlelogin":true,"googlejwt":"fake-jwt-token"}`)
	assert.NotNil(t, resp)

	db := database.DBConn
	var loginUserID uint64
	db.Raw("SELECT userid FROM users_logins WHERE type = 'Google' AND uid = ?", uid).Scan(&loginUserID)
	assert.NotEqual(t, victimID, loginUserID, "An unverified Google address must not log in as the account that holds it")

	var victimSessions int64
	db.Raw("SELECT COUNT(*) FROM sessions WHERE userid = ?", victimID).Scan(&victimSessions)
	assert.Equal(t, int64(0), victimSessions)

	if loginUserID != 0 && loginUserID != victimID {
		db.Exec("DELETE FROM users_logins WHERE userid = ?", loginUserID)
		db.Exec("DELETE FROM users_emails WHERE userid = ?", loginUserID)
		db.Exec("DELETE FROM sessions WHERE userid = ?", loginUserID)
		db.Exec("DELETE FROM users WHERE id = ?", loginUserID)
	}
}

// An Apple or Facebook token made for another app is validly signed but is not a login for us.
// When the audience is configured it has to match.
func TestAppleLoginRefusesTokenForAnotherApp(t *testing.T) {
	prefix := uniquePrefix("drappleaud")
	email := fmt.Sprintf("%s@test.com", prefix)
	victimID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	appleUID := "apple-uid-" + prefix

	privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
	assert.NoError(t, err)
	kid := "apple-aud-kid"
	jwksServer := newAppleJWKSServer(privateKey, kid)
	defer jwksServer.Close()

	makeToken := func(aud string) string {
		token := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{
			"iss": "https://appleid.apple.com", "aud": aud, "sub": appleUID, "email": email,
			"iat": time.Now().Unix(), "exp": time.Now().Add(time.Hour).Unix(),
		})
		token.Header["kid"] = kid
		signed, _ := token.SignedString(privateKey)
		return signed
	}

	os.Setenv("APPLE_JWKS_URL", jwksServer.URL)
	os.Setenv("APPLE_CLIENT_IDS", "org.example.ours, org.example.web")
	defer os.Unsetenv("APPLE_JWKS_URL")
	defer os.Unsetenv("APPLE_CLIENT_IDS")

	resp := postAppleSession(makeToken("com.someone.else"), appleUID, email, "A", "B")
	assert.Equal(t, 401, resp.StatusCode, "A token for another app must be refused")

	var sessions int64
	database.DBConn.Raw("SELECT COUNT(*) FROM sessions WHERE userid = ?", victimID).Scan(&sessions)
	assert.Equal(t, int64(0), sessions)

	resp = postAppleSession(makeToken("org.example.web"), appleUID, email, "A", "B")
	assert.Equal(t, 200, resp.StatusCode, "A token for our own app is accepted")

	db := database.DBConn
	db.Exec("DELETE FROM users_logins WHERE userid = ? AND type = 'Apple'", victimID)
	db.Exec("DELETE FROM sessions WHERE userid = ?", victimID)
}

func TestFacebookLimitedLoginRefusesTokenForAnotherApp(t *testing.T) {
	prefix := uniquePrefix("drfblimitedaud")
	fbSub := "fb-limited-uid-" + prefix

	privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
	assert.NoError(t, err)
	kid := "fb-aud-kid"
	jwksServer := newAppleJWKSServer(privateKey, kid)
	defer jwksServer.Close()

	makeToken := func(aud string) string {
		token := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{
			"aud": aud, "sub": fbSub, "name": "FB Limited",
			"iat": time.Now().Unix(), "exp": time.Now().Add(time.Hour).Unix(),
		})
		token.Header["kid"] = kid
		signed, _ := token.SignedString(privateKey)
		return signed
	}

	os.Setenv("FACEBOOK_JWKS_URL", jwksServer.URL)
	os.Setenv("FACEBOOK_APP_ID", "1234567890")
	defer os.Unsetenv("FACEBOOK_JWKS_URL")
	defer os.Unsetenv("FACEBOOK_APP_ID")

	resp := postSession(fmt.Sprintf(`{"fblogin":1,"fbaccesstoken":"%s","fblimited":1}`, makeToken("999")))
	assert.Equal(t, 401, resp.StatusCode, "A token for another Facebook app must be refused")

	resp = postSession(fmt.Sprintf(`{"fblogin":1,"fbaccesstoken":"%s","fblimited":1}`, makeToken("1234567890")))
	assert.Equal(t, 200, resp.StatusCode, "A token for our own Facebook app is accepted")

	db := database.DBConn
	var userID uint64
	db.Raw("SELECT userid FROM users_logins WHERE type = 'Facebook' AND uid = ?", fbSub).Scan(&userID)
	if userID != 0 {
		db.Exec("DELETE FROM users_logins WHERE userid = ?", userID)
		db.Exec("DELETE FROM sessions WHERE userid = ?", userID)
		db.Exec("DELETE FROM users WHERE id = ?", userID)
	}
}

func TestFacebookLoginRefusesAccessTokenForAnotherApp(t *testing.T) {
	prefix := uniquePrefix("drfbaccessaud")
	fbID := "fb-uid-" + prefix

	appID := "1234567890"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasPrefix(r.URL.Path, "/app") {
			// Facebook names the app a token was issued to.
			id := appID
			if r.URL.Query().Get("access_token") == "token-for-another-app" {
				id = "999"
			}
			json.NewEncoder(w).Encode(map[string]string{"id": id})
			return
		}
		json.NewEncoder(w).Encode(map[string]string{"id": fbID, "name": "FB User", "first_name": "FB", "last_name": "User"})
	}))
	defer server.Close()

	os.Setenv("FACEBOOK_GRAPH_URL", server.URL)
	os.Setenv("FACEBOOK_APP_ID", appID)
	defer os.Unsetenv("FACEBOOK_GRAPH_URL")
	defer os.Unsetenv("FACEBOOK_APP_ID")

	resp := postSession(`{"fblogin":1,"fbaccesstoken":"token-for-another-app"}`)
	assert.Equal(t, 401, resp.StatusCode, "A token issued to another Facebook app must be refused")

	resp = postSession(`{"fblogin":1,"fbaccesstoken":"token-for-us"}`)
	assert.Equal(t, 200, resp.StatusCode, "A token issued to our app is accepted")

	db := database.DBConn
	var userID uint64
	db.Raw("SELECT userid FROM users_logins WHERE type = 'Facebook' AND uid = ?", fbID).Scan(&userID)
	if userID != 0 {
		db.Exec("DELETE FROM users_logins WHERE userid = ?", userID)
		db.Exec("DELETE FROM sessions WHERE userid = ?", userID)
		db.Exec("DELETE FROM users WHERE id = ?", userID)
	}
}

// Setting a password from one login ends the member's other logins, so a stolen session does not
// outlive the change. The login the change was made from keeps working.
func TestPasswordChangeEndsOtherSessions(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("drpwsessions")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)

	// A second login on another device has its own series.
	db.Exec("INSERT INTO sessions (userid, series, token, date, lastactive) VALUES (?, ?, 1, NOW(), NOW())",
		userID, userID+1000000)
	var otherID uint64
	db.Raw("SELECT id FROM sessions WHERE userid = ? AND series = ?", userID, userID+1000000).Scan(&otherID)
	assert.Greater(t, otherID, uint64(0))

	body, _ := json.Marshal(map[string]interface{}{"password": "brandnewpassword"})
	req := httptest.NewRequest("PATCH", "/api/session?jwt="+token, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req, 5000)
	assert.Equal(t, 200, resp.StatusCode)

	var other int64
	db.Raw("SELECT COUNT(*) FROM sessions WHERE id = ?", otherID).Scan(&other)
	assert.Equal(t, int64(0), other, "The other login must be ended")

	resp, _ = getApp().Test(httptest.NewRequest("GET", "/api/session?jwt="+token, nil), 5000)
	assert.Equal(t, 200, resp.StatusCode, "The login the change came from keeps working")

	db.Exec("DELETE FROM users_logins WHERE userid = ?", userID)
	db.Exec("DELETE FROM sessions WHERE userid = ?", userID)
}

// The welcome mail goes to a moderator of the community only. The modtools flag is chosen by the
// client, so it must not reveal the mail to anyone else.
func TestWelcomemailOnlyForModeratorsWhateverTheFlag(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("drwelcome")
	groupID := CreateTestGroup(t, prefix)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)
	memberID := CreateTestUser(t, prefix+"_member", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, memberID, groupID, utils.ROLE_MEMBER)
	_, memberToken := CreateTestSession(t, memberID)
	db.Exec("UPDATE `groups` SET welcomemail = 'Welcome to our community' WHERE id = ?", groupID)

	get := func(path string) map[string]interface{} {
		resp, _ := getApp().Test(httptest.NewRequest("GET", path, nil), 5000)
		assert.Equal(t, 200, resp.StatusCode)
		var out interface{}
		json.NewDecoder(resp.Body).Decode(&out)
		if list, ok := out.([]interface{}); ok {
			return list[0].(map[string]interface{})
		}
		return out.(map[string]interface{})
	}

	for _, single := range []bool{true, false} {
		id := fmt.Sprint(groupID)
		if !single {
			id += "," + id
		}
		base := "/api/group/" + id

		assert.Empty(t, get(base + "?modtools=true")["welcomemail"], "Anonymous with the flag")
		assert.Empty(t, get(base + "?modtools=true&jwt=" + memberToken)["welcomemail"], "A member with the flag")
		assert.Equal(t, "Welcome to our community", get(base + "?modtools=true&jwt=" + modToken)["welcomemail"], "A moderator with the flag")
		assert.Equal(t, "Welcome to our community", get(base + "?jwt=" + modToken)["welcomemail"], "A moderator without the flag")
	}
}
