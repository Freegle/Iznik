package test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"strconv"
	"testing"

	"github.com/freegle/iznik-server-go/database"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// postWithoutSigningIn makes a draft with an address that has no account, as the
// give and ask flows do, and returns the new member and the session it was given.
func postWithoutSigningIn(t *testing.T, email string) (userID uint64, sessionID uint64, jwt string) {
	t.Helper()
	body, _ := json.Marshal(map[string]interface{}{
		"type": "Offer", "item": "Kettle", "collection": "Draft", "email": email,
	})
	req := httptest.NewRequest("PUT", "/api/message", bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, 10000)
	require.NoError(t, err)
	require.Equal(t, 200, resp.StatusCode)

	var out map[string]interface{}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&out))
	jwt, _ = out["jwt"].(string)
	require.NotEmpty(t, jwt)
	pers, _ := out["persistent"].(map[string]interface{})
	uidf, _ := pers["userid"].(float64)
	sidf, _ := pers["id"].(float64)
	require.NotZero(t, uidf)
	require.NotZero(t, sidf)

	return uint64(uidf), uint64(sidf), jwt
}

func sessionStillWorks(t *testing.T, jwt string) bool {
	t.Helper()
	resp, err := getApp().Test(httptest.NewRequest("GET", "/api/giftaid?jwt="+jwt, nil))
	require.NoError(t, err)

	return resp.StatusCode != 401
}

func signInWithEmailedLink(t *testing.T, userID uint64) string {
	t.Helper()
	key := "linkkey" + strconv.FormatUint(userID, 10)
	database.DBConn.Exec("INSERT INTO users_logins (userid, type, uid, credentials) VALUES (?, 'Link', ?, ?)",
		userID, strconv.FormatUint(userID, 10), key)
	status, result, _ := loginAs(t, map[string]interface{}{"u": userID, "k": key}, "")
	require.Equal(t, 200, status)
	jwt, _ := result["jwt"].(string)
	require.NotEmpty(t, jwt)

	return jwt
}

func TestEmailedLinkEndsSessionMadeByPostingWithoutSigningIn(t *testing.T) {
	email := uniquePrefix("unproven_link") + "@example.com"
	userID, sessionID, draftJWT := postWithoutSigningIn(t, email)
	assert.True(t, sessionStillWorks(t, draftJWT))

	var marked int64
	database.DBConn.Raw("SELECT COUNT(*) FROM sessions WHERE id = ? AND unproven = 1", sessionID).Scan(&marked)
	assert.Equal(t, int64(1), marked, "a session made by posting without signing in is marked")

	linkJWT := signInWithEmailedLink(t, userID)

	assert.False(t, sessionStillWorks(t, draftJWT), "the session made without proving the address has ended")
	assert.True(t, sessionStillWorks(t, linkJWT), "the browser that opened the link is signed in")
}

func TestSocialSignInEndsSessionMadeByPostingWithoutSigningIn(t *testing.T) {
	prefix := uniquePrefix("unproven_google")
	email := prefix + "@example.com"
	userID, _, draftJWT := postWithoutSigningIn(t, email)

	clientID := "test-google-client-id"
	server := newGoogleMockServer("google-uid-"+prefix, email, "Test", "Member", "Test Member", clientID, 200)
	defer server.Close()
	os.Setenv("GOOGLE_TOKENINFO_URL", server.URL)
	os.Setenv("GOOGLE_CLIENT_ID", clientID)
	defer os.Unsetenv("GOOGLE_TOKENINFO_URL")
	defer os.Unsetenv("GOOGLE_CLIENT_ID")

	status, result, _ := loginAs(t, map[string]interface{}{"googlelogin": true, "googlejwt": "fake-jwt-token"}, "")
	require.Equal(t, 200, status)
	pers, _ := result["persistent"].(map[string]interface{})
	uidf, _ := pers["userid"].(float64)
	require.Equal(t, userID, uint64(uidf), "Google with that address signs in to the same account")
	googleJWT, _ := result["jwt"].(string)

	assert.False(t, sessionStillWorks(t, draftJWT))
	assert.True(t, sessionStillWorks(t, googleJWT))
}

func TestEmailedLinkLeavesOrdinarySessionsSignedIn(t *testing.T) {
	email := uniquePrefix("unproven_other") + "@example.com"
	userID, _, _ := postWithoutSigningIn(t, email)

	// A second device signed in the ordinary way, before and after the first proof.
	_, before := CreateTestSession(t, userID)
	signInWithEmailedLink(t, userID)
	assert.True(t, sessionStillWorks(t, before))

	_, after := CreateTestSession(t, userID)
	signInWithEmailedLink(t, userID)
	assert.True(t, sessionStillWorks(t, before))
	assert.True(t, sessionStillWorks(t, after))
}

func TestPostingWithoutSigningInWorksAfterAnotherMemberProvesTheirAddress(t *testing.T) {
	prefix := uniquePrefix("unproven_again")
	firstID, _, _ := postWithoutSigningIn(t, prefix+"-a@example.com")
	signInWithEmailedLink(t, firstID)

	// Somebody new can still post without signing in, and stays signed in.
	_, _, jwt := postWithoutSigningIn(t, fmt.Sprintf("%s-b@example.com", prefix))
	assert.True(t, sessionStillWorks(t, jwt))

	// The proven address still needs signing in to post with, as before.
	body, _ := json.Marshal(map[string]interface{}{
		"type": "Offer", "item": "Kettle", "collection": "Draft", "email": prefix + "-a@example.com",
	})
	req := httptest.NewRequest("PUT", "/api/message", bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, 10000)
	require.NoError(t, err)
	assert.Equal(t, 401, resp.StatusCode)
}
