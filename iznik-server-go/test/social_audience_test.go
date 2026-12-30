package test

import (
	"crypto/rand"
	"crypto/rsa"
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

// unsetForTest removes a variable for one test and puts back whatever was there.
func unsetForTest(t *testing.T, name string) {
	old, had := os.LookupEnv(name)
	os.Unsetenv(name)
	t.Cleanup(func() {
		if had {
			os.Setenv(name, old)
		}
	})
}

// signedProviderToken makes an identity token as Apple or Facebook would sign it.
func signedProviderToken(t *testing.T, key *rsa.PrivateKey, kid string, claims jwt.MapClaims) string {
	claims["iat"] = time.Now().Unix()
	claims["exp"] = time.Now().Add(time.Hour).Unix()
	token := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
	token.Header["kid"] = kid
	signed, err := token.SignedString(key)
	assert.NoError(t, err)
	return signed
}

func countSessions(userID uint64) int64 {
	var n int64
	database.DBConn.Raw("SELECT COUNT(*) FROM sessions WHERE userid = ?", userID).Scan(&n)
	return n
}

func removeSocialLogins(userID uint64) {
	database.DBConn.Exec("DELETE FROM users_logins WHERE userid = ? AND type IN ('Apple', 'Facebook', 'Google')", userID)
	database.DBConn.Exec("DELETE FROM sessions WHERE userid = ?", userID)
}

// With APPLE_CLIENT_IDS unset, a token still has to be for one of our own apps.
func TestAppleLoginWithNoSettingAcceptsOnlyOurApps(t *testing.T) {
	unsetForTest(t, "APPLE_CLIENT_IDS")
	prefix := uniquePrefix("appleaudunset")
	email := fmt.Sprintf("%s@test.com", prefix)
	memberID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	defer removeSocialLogins(memberID)

	key, err := rsa.GenerateKey(rand.Reader, 2048)
	assert.NoError(t, err)
	kid := "apple-unset-kid"
	jwks := newAppleJWKSServer(key, kid)
	defer jwks.Close()
	t.Setenv("APPLE_JWKS_URL", jwks.URL)

	login := func(aud interface{}) int {
		claims := jwt.MapClaims{"iss": "https://appleid.apple.com", "sub": "apple-uid-" + prefix, "email": email}
		if aud != nil {
			claims["aud"] = aud
		}
		return postAppleSession(signedProviderToken(t, key, kid, claims), "apple-uid-"+prefix, email, "A", "B").StatusCode
	}

	assert.Equal(t, 401, login("com.example.someotherapp"), "A token for another app is refused")
	assert.Equal(t, 401, login(nil), "A token that names no app is refused")
	assert.Equal(t, int64(0), countSessions(memberID), "Nobody was signed in")

	for _, ours := range strings.Split(session.OurAppleClientIDs, ",") {
		assert.Equal(t, 200, login(ours), "A token for our app %s is accepted", ours)
	}
}

// With FACEBOOK_APP_ID unset, a Limited Login token still has to be for our own app.
func TestFacebookLimitedLoginWithNoSettingAcceptsOnlyOurApp(t *testing.T) {
	unsetForTest(t, "FACEBOOK_APP_ID")
	prefix := uniquePrefix("fblimunset")
	email := fmt.Sprintf("%s@test.com", prefix)
	memberID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	defer removeSocialLogins(memberID)

	key, err := rsa.GenerateKey(rand.Reader, 2048)
	assert.NoError(t, err)
	kid := "fb-unset-kid"
	jwks := newAppleJWKSServer(key, kid)
	defer jwks.Close()
	t.Setenv("FACEBOOK_JWKS_URL", jwks.URL)

	login := func(aud string) int {
		token := signedProviderToken(t, key, kid, jwt.MapClaims{"aud": aud, "sub": "fb-uid-" + prefix, "email": email, "name": "FB Member"})
		return postSession(fmt.Sprintf(`{"fblogin":1,"fbaccesstoken":"%s","fblimited":1}`, token)).StatusCode
	}

	assert.Equal(t, 401, login("999"), "A token for another app is refused")
	assert.Equal(t, int64(0), countSessions(memberID), "Nobody was signed in")
	assert.Equal(t, 200, login(session.OurFacebookAppID), "A token for our own app is accepted")
}

// With FACEBOOK_APP_ID unset, an access token still has to be for our own app.
func TestFacebookLoginWithNoSettingAcceptsOnlyOurApp(t *testing.T) {
	unsetForTest(t, "FACEBOOK_APP_ID")
	prefix := uniquePrefix("fbaccunset")
	email := fmt.Sprintf("%s@test.com", prefix)
	memberID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	defer removeSocialLogins(memberID)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasPrefix(r.URL.Path, "/app") {
			id := session.OurFacebookAppID
			if r.URL.Query().Get("access_token") == "token-for-another-app" {
				id = "999"
			}
			json.NewEncoder(w).Encode(map[string]string{"id": id})
			return
		}
		json.NewEncoder(w).Encode(map[string]string{"id": "fb-uid-" + prefix, "email": email, "name": "FB Member"})
	}))
	defer server.Close()
	t.Setenv("FACEBOOK_GRAPH_URL", server.URL)

	assert.Equal(t, 401, postSession(`{"fblogin":1,"fbaccesstoken":"token-for-another-app"}`).StatusCode, "A token for another app is refused")
	assert.Equal(t, int64(0), countSessions(memberID), "Nobody was signed in")
	assert.Equal(t, 200, postSession(`{"fblogin":1,"fbaccesstoken":"token-for-us"}`).StatusCode, "A token for our own app is accepted")
}

// Who is signing in comes from the signed token. The user id beside it in the request is not signed.
func TestAppleLoginNeedsTheUserIdInTheToken(t *testing.T) {
	prefix := uniquePrefix("applenosub")
	memberID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	defer removeSocialLogins(memberID)
	appleUID := "apple-uid-" + prefix
	database.DBConn.Exec("INSERT INTO users_logins (userid, type, uid) VALUES (?, 'Apple', ?)", memberID, appleUID)

	key, err := rsa.GenerateKey(rand.Reader, 2048)
	assert.NoError(t, err)
	kid := "apple-nosub-kid"
	jwks := newAppleJWKSServer(key, kid)
	defer jwks.Close()
	t.Setenv("APPLE_JWKS_URL", jwks.URL)
	t.Setenv("APPLE_CLIENT_IDS", "org.example.ours")

	token := signedProviderToken(t, key, kid, jwt.MapClaims{"iss": "https://appleid.apple.com", "aud": "org.example.ours"})
	assert.Equal(t, 401, postAppleSession(token, appleUID, "", "A", "B").StatusCode)
	assert.Equal(t, int64(0), countSessions(memberID), "Nobody was signed in")
}

// The database treats an accented letter as equal to the plain one. The two are different mailboxes,
// so a provider's address signs in only the member who has that exact address.
func TestSocialLoginNeedsTheExactAddress(t *testing.T) {
	prefix := uniquePrefix("fbaccent")
	memberID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	defer removeSocialLogins(memberID)
	db := database.DBConn

	fbUID := "fb-uid-" + prefix
	server := newFacebookMockServer(fbUID, prefix+"@tést.com", "Not", "Them", "Not Them", 200)
	defer server.Close()
	t.Setenv("FACEBOOK_GRAPH_URL", server.URL)

	resp := postSession(`{"fblogin":1,"fbaccesstoken":"a-token"}`)
	assert.NotEqual(t, 200, resp.StatusCode)
	assert.Equal(t, int64(0), countSessions(memberID), "The member with the plain address was not signed in")

	var linked int64
	db.Raw("SELECT COUNT(*) FROM users_logins WHERE type = 'Facebook' AND uid = ?", fbUID).Scan(&linked)
	assert.Equal(t, int64(0), linked, "The Facebook login was not linked to anyone")

	// A difference of capitals is the same mailbox.
	upper := newFacebookMockServer(fbUID, strings.ToUpper(prefix)+"@Test.com", "Test", "Member", "Test Member", 200)
	defer upper.Close()
	t.Setenv("FACEBOOK_GRAPH_URL", upper.URL)
	assert.Equal(t, 200, postSession(`{"fblogin":1,"fbaccesstoken":"a-token"}`).StatusCode)
	assert.Equal(t, int64(1), countSessions(memberID))
}
