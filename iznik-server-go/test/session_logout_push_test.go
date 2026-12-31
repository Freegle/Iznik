package test

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/utils"
	"github.com/stretchr/testify/assert"
)

func pushTokenOwner(token string) uint64 {
	var uid uint64
	database.DBConn.Raw("SELECT userid FROM users_push_notifications WHERE subscription = ?", token).Scan(&uid)
	return uid
}

// Signing out in the app sends the phone's push token, and the server forgets that token
// for that member only. Their other devices keep getting notifications.
func TestSignOutForgetsThisPhonesPushToken(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("logout_push")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	otherID := CreateTestUser(t, prefix+"_other", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)

	phone := prefix + "-phone"
	tablet := prefix + "-tablet"
	someoneElses := prefix + "-someone-elses"
	for _, row := range []struct {
		uid uint64
		sub string
	}{{userID, phone}, {userID, tablet}, {otherID, someoneElses}} {
		db.Exec("INSERT INTO users_push_notifications (userid, type, subscription, apptype) VALUES (?, 'FCMAndroid', ?, 'User')", row.uid, row.sub)
	}

	// A token that belongs to somebody else is left alone.
	req := httptest.NewRequest("DELETE", "/api/session?jwt="+token, strings.NewReader(`{"pushid":"`+someoneElses+`"}`))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req)
	assert.Equal(t, 200, resp.StatusCode)
	assert.Equal(t, otherID, pushTokenOwner(someoneElses))

	_, token = CreateTestSession(t, userID)
	req = httptest.NewRequest("DELETE", "/api/session?jwt="+token, strings.NewReader(`{"pushid":"`+phone+`","modtools":false}`))
	req.Header.Set("Content-Type", "application/json")
	resp, _ = getApp().Test(req)
	assert.Equal(t, 200, resp.StatusCode)

	assert.Zero(t, pushTokenOwner(phone), "this phone stops getting the member's notifications")
	assert.Equal(t, userID, pushTokenOwner(tablet), "their other devices are not touched")
}

// An old app sends no token: signing out works as before and no token is touched.
func TestSignOutWithNoPushTokenLeavesTokensAlone(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("logout_nopush")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)
	phone := prefix + "-phone"
	db.Exec("INSERT INTO users_push_notifications (userid, type, subscription, apptype) VALUES (?, 'FCMAndroid', ?, 'User')", userID, phone)

	resp, _ := getApp().Test(httptest.NewRequest("DELETE", "/api/session?jwt="+token, nil))
	assert.Equal(t, 200, resp.StatusCode)
	assert.Equal(t, userID, pushTokenOwner(phone))
}
