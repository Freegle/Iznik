package test

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/loginbackoff"
	"github.com/freegle/iznik-server-go/utils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func queuedFor(taskType string, userID uint64) int64 {
	var n int64
	database.DBConn.Raw("SELECT COUNT(*) FROM background_tasks WHERE task_type = ? AND JSON_EXTRACT(data, '$.user_id') = ?",
		taskType, userID).Scan(&n)
	return n
}

func postSessionAction(t *testing.T, body map[string]interface{}) map[string]interface{} {
	t.Helper()
	s, _ := json.Marshal(body)
	req := httptest.NewRequest("POST", "/api/session", bytes.NewReader(s))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, -1)
	require.NoError(t, err)
	require.Equal(t, 200, resp.StatusCode)
	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	return result
}

// Asking again and again sends three mails in ten minutes, and the answer does not change.
func TestMailLimitForgotPasswordUnsubscribeAndVerify(t *testing.T) {
	loginbackoff.Reset()
	t.Cleanup(loginbackoff.Reset)
	userID, email := userWithPassword(t, uniquePrefix("mail_limit"), "apassword")

	for i := 0; i < 5; i++ {
		result := postSessionAction(t, map[string]interface{}{"action": "LostPassword", "email": email})
		assert.Equal(t, float64(0), result["ret"])
		result = postSessionAction(t, map[string]interface{}{"action": "Unsubscribe", "email": email})
		assert.Equal(t, true, result["emailsent"])
	}
	assert.Equal(t, int64(3), queuedFor("email_forgot_password", userID))
	assert.Equal(t, int64(3), queuedFor("email_unsubscribe", userID))

	other := CreateTestUser(t, uniquePrefix("mail_limit_verify"), utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, other)
	for i := 0; i < 5; i++ {
		body, _ := json.Marshal(map[string]interface{}{"email": uniquePrefix("mail_limit_new") + "@example.com"})
		req := httptest.NewRequest("PATCH", "/api/session?jwt="+token, bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		resp, err := getApp().Test(req, -1)
		require.NoError(t, err)
		var result map[string]interface{}
		json.NewDecoder(resp.Body).Decode(&result)
		assert.Equal(t, float64(10), result["ret"])
	}
	assert.Equal(t, int64(3), queuedFor("email_verify", other))
}
