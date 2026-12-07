package test

// GET /xero/callback (xero.Callback): the page Xero sends the treasurer to after they
// approve Freegle's Xero app. It must save the code only for the state xero:connect
// made, and never for a stale or forged one, because the batch swaps whatever is
// saved for a lasting connection.

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/xero"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func clearXeroConfig(t *testing.T) {
	t.Helper()
	require.NoError(t, database.DBConn.Exec("DELETE FROM config WHERE `key` IN (?, ?)", xero.StateKey, xero.CallbackKey).Error)
}

func setXeroState(t *testing.T, state string, createdAt time.Time) {
	t.Helper()
	value := fmt.Sprintf(`{"state":%q,"created_at":%d}`, state, createdAt.Unix())
	require.NoError(t, database.DBConn.Table("config").
		Create(map[string]interface{}{"key": xero.StateKey, "value": value}).Error)
}

func savedXeroCallback(t *testing.T) map[string]interface{} {
	t.Helper()
	var value string
	database.DBConn.Table("config").Select("value").Where("`key` = ?", xero.CallbackKey).Scan(&value)
	if value == "" {
		return nil
	}
	var parsed map[string]interface{}
	require.NoError(t, json.Unmarshal([]byte(value), &parsed))
	return parsed
}

func getXeroCallback(t *testing.T, query url.Values) (int, string) {
	t.Helper()
	resp, err := getApp().Test(httptest.NewRequest("GET", "/apiv2/xero/callback?"+query.Encode(), nil))
	require.NoError(t, err)
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	assert.Contains(t, resp.Header.Get("Content-Type"), "text/html")
	assert.Equal(t, "no-store", resp.Header.Get("Cache-Control"))
	return resp.StatusCode, string(body)
}

func TestXeroCallback_SavesCodeForMatchingState(t *testing.T) {
	clearXeroConfig(t)
	defer clearXeroConfig(t)
	setXeroState(t, "state-abc", time.Now())

	status, body := getXeroCallback(t, url.Values{"state": {"state-abc"}, "code": {"code-123"}})

	assert.Equal(t, 200, status)
	assert.Contains(t, body, "Thank you")
	saved := savedXeroCallback(t)
	require.NotNil(t, saved)
	assert.Equal(t, "state-abc", saved["state"])
	assert.Equal(t, "code-123", saved["code"])
	assert.NotContains(t, saved, "error")
}

func TestXeroCallback_RefusesWrongState(t *testing.T) {
	clearXeroConfig(t)
	defer clearXeroConfig(t)
	setXeroState(t, "state-abc", time.Now())

	status, body := getXeroCallback(t, url.Values{"state": {"state-other"}, "code": {"code-123"}})

	assert.Equal(t, 400, status)
	assert.Contains(t, body, "expired")
	assert.Nil(t, savedXeroCallback(t))
}

func TestXeroCallback_RefusesWhenNoLinkWasMade(t *testing.T) {
	clearXeroConfig(t)
	defer clearXeroConfig(t)

	status, _ := getXeroCallback(t, url.Values{"state": {""}, "code": {"code-123"}})

	assert.Equal(t, 400, status)
	assert.Nil(t, savedXeroCallback(t))
}

func TestXeroCallback_RefusesStaleLink(t *testing.T) {
	clearXeroConfig(t)
	defer clearXeroConfig(t)
	setXeroState(t, "state-abc", time.Now().Add(-xero.StateTTL-time.Minute))

	status, _ := getXeroCallback(t, url.Values{"state": {"state-abc"}, "code": {"code-123"}})

	assert.Equal(t, 400, status)
	assert.Nil(t, savedXeroCallback(t))
}

func TestXeroCallback_RecordsADecline(t *testing.T) {
	clearXeroConfig(t)
	defer clearXeroConfig(t)
	setXeroState(t, "state-abc", time.Now())

	status, body := getXeroCallback(t, url.Values{"state": {"state-abc"}, "error": {"access_denied"}})

	assert.Equal(t, 200, status)
	assert.Contains(t, body, "not been connected")
	saved := savedXeroCallback(t)
	require.NotNil(t, saved)
	assert.Equal(t, "access_denied", saved["error"])
	assert.NotContains(t, saved, "code")
}

func TestXeroCallback_RefusesNeitherCodeNorError(t *testing.T) {
	clearXeroConfig(t)
	defer clearXeroConfig(t)
	setXeroState(t, "state-abc", time.Now())

	status, _ := getXeroCallback(t, url.Values{"state": {"state-abc"}})

	assert.Equal(t, 400, status)
	assert.Nil(t, savedXeroCallback(t))
}

func TestXeroCallback_LinkWorksOnce(t *testing.T) {
	clearXeroConfig(t)
	defer clearXeroConfig(t)
	setXeroState(t, "state-abc", time.Now())

	first, _ := getXeroCallback(t, url.Values{"state": {"state-abc"}, "code": {"first"}})
	second, body := getXeroCallback(t, url.Values{"state": {"state-abc"}, "code": {"second"}})

	assert.Equal(t, 200, first)
	assert.Equal(t, 400, second)
	assert.Contains(t, body, "used already")
	assert.Equal(t, "first", savedXeroCallback(t)["code"])
}
