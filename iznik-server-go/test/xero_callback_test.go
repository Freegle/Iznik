package test

// GET /xero/callback (xero.Callback): the page Xero sends the treasurer to after they
// approve Freegle's Xero app. It must save the code only for the state xero:connect
// made, and never for a stale or forged one, because the batch swaps whatever is
// saved for a lasting connection.

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/utils"
	"github.com/freegle/iznik-server-go/xero"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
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
	assert.Equal(t, "no-referrer", resp.Header.Get("Referrer-Policy"))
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

// A database that cannot be read must not tell the treasurer that a good link has expired, or
// save a second approval. It registers a callback on the shared connection, so it must not run
// in parallel.
func TestXeroCallback_DatabaseFailureIsNotAnExpiredLink(t *testing.T) {
	clearXeroConfig(t)
	defer clearXeroConfig(t)
	setXeroState(t, "state-abc", time.Now())
	query := url.Values{"state": {"state-abc"}, "code": {"code-123"}}
	fail := func(tx *gorm.DB) {
		if tx.Statement.Table == "config" {
			_ = tx.AddError(errors.New("injected: connection refused"))
		}
	}

	// gorm runs Scan through its Row callbacks (the read of the state) and Count through its
	// Query ones (the check that the link has not been used).
	const name = "xero:test:config-read-fails"
	callbacks := database.DBConn.Callback()
	require.NoError(t, callbacks.Row().Before("gorm:row").Register(name, fail))
	stateStatus, stateBody := getXeroCallback(t, query)
	require.NoError(t, callbacks.Row().Remove(name))

	require.NoError(t, callbacks.Query().Before("gorm:query").Register(name, fail))
	usedStatus, usedBody := getXeroCallback(t, query)
	require.NoError(t, callbacks.Query().Remove(name))

	assert.Equal(t, 500, stateStatus)
	assert.NotContains(t, stateBody, "expired")
	assert.Equal(t, 500, usedStatus)
	assert.NotContains(t, usedBody, "Thank you")
	assert.Nil(t, savedXeroCallback(t))

	// The link was not used up.
	status, _ := getXeroCallback(t, query)
	assert.Equal(t, 200, status)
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

// A gift from Xero matched to an account that is then merged away follows the member to the
// account that is kept. Left behind it would name an account that no longer exists, and could
// never be recorded as a donation.
func TestMergeMovesXeroBankTransactions(t *testing.T) {
	prefix := uniquePrefix("merge_xero")
	db := database.DBConn
	_, adminToken := mergeAdminSetup(t, prefix)
	id1 := CreateTestUser(t, prefix+"_u1", utils.SYSTEMROLE_USER)
	id2 := CreateTestUser(t, prefix+"_u2", utils.SYSTEMROLE_USER)
	require.NoError(t, db.Table("xero_bank_transactions").Create(map[string]interface{}{
		"xero_id": prefix, "payer_name": "A Donor", "amount": 10, "transaction_date": "2026-12-01",
		"outcome": "matched", "userid": id1,
	}).Error)
	defer db.Exec("DELETE FROM xero_bank_transactions WHERE xero_id = ?", prefix)

	mergeUsers(t, adminToken, id1, id2)

	var userid uint64
	db.Table("xero_bank_transactions").Select("userid").Where("xero_id = ?", prefix).Scan(&userid)
	assert.Equal(t, id2, userid)
}
