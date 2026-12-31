package test

import (
	"bytes"
	"net/http/httptest"
	"testing"

	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/utils"
	"github.com/stretchr/testify/assert"
)

// TestCreateIntent_RejectsUnauthenticated verifies 401 for unauthenticated requests.
func TestCreateIntent_RejectsUnauthenticated(t *testing.T) {
	body := []byte(`{"amount": 5.00}`)
	req := httptest.NewRequest("POST", "/apiv2/stripecreateintent", bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")

	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 401, resp.StatusCode)
}

// TestCreateIntent_RejectsBelowMinimum verifies 400 when amount < 0.30.
func TestCreateIntent_RejectsBelowMinimum(t *testing.T) {
	prefix := uniquePrefix("intlow")
	db := database.DBConn
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	defer db.Exec("DELETE FROM users WHERE id = ?", userID)
	_, jwt := CreateTestSession(t, userID)

	body := []byte(`{"amount": 0.10, "test": true}`)
	req := httptest.NewRequest("POST", "/apiv2/stripecreateintent?jwt="+jwt, bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")

	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 400, resp.StatusCode)
}

// TestCreateIntent_RejectsAboveMaximum verifies 400 when amount > 250.
func TestCreateIntent_RejectsAboveMaximum(t *testing.T) {
	prefix := uniquePrefix("inthigh")
	db := database.DBConn
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	defer db.Exec("DELETE FROM users WHERE id = ?", userID)
	_, jwt := CreateTestSession(t, userID)

	body := []byte(`{"amount": 300.00, "test": true}`)
	req := httptest.NewRequest("POST", "/apiv2/stripecreateintent?jwt="+jwt, bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")

	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 400, resp.StatusCode)
}

// TestCreateIntent_AcceptsAmountAsString verifies that amount sent as a JSON string
// does NOT return 400. Vue v-model on <input type="number"> sends numbers as strings.
// Without STRIPE_SECRET_KEY_TEST the handler returns 500; we only verify it is not 400/401.
func TestCreateIntent_AcceptsAmountAsString(t *testing.T) {
	prefix := uniquePrefix("intstr")
	db := database.DBConn
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	defer db.Exec("DELETE FROM users WHERE id = ?", userID)
	_, jwt := CreateTestSession(t, userID)

	body := []byte(`{"amount": "5.00", "test": true}`)
	req := httptest.NewRequest("POST", "/apiv2/stripecreateintent?jwt="+jwt, bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")

	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.NotEqual(t, 400, resp.StatusCode, "string amount must not cause 400 parse error")
	assert.NotEqual(t, 401, resp.StatusCode)
}

// TestCreateIntent_AcceptsAmountAsNumber verifies that a plain numeric amount also works.
func TestCreateIntent_AcceptsAmountAsNumber(t *testing.T) {
	prefix := uniquePrefix("intnum")
	db := database.DBConn
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	defer db.Exec("DELETE FROM users WHERE id = ?", userID)
	_, jwt := CreateTestSession(t, userID)

	body := []byte(`{"amount": 5.00, "test": true}`)
	req := httptest.NewRequest("POST", "/apiv2/stripecreateintent?jwt="+jwt, bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")

	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.NotEqual(t, 400, resp.StatusCode, "numeric amount must not cause 400")
	assert.NotEqual(t, 401, resp.StatusCode)
}

// TestCreateSubscription_AcceptsAmountAsString verifies the subscription endpoint
// also accepts amount sent as a JSON string.
func TestCreateSubscription_AcceptsAmountAsString(t *testing.T) {
	prefix := uniquePrefix("substr")
	db := database.DBConn
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	defer db.Exec("DELETE FROM users WHERE id = ?", userID)
	_, jwt := CreateTestSession(t, userID)

	body := []byte(`{"amount": "3", "test": true}`)
	req := httptest.NewRequest("POST", "/apiv2/stripecreatesubscription?jwt="+jwt, bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")

	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.NotEqual(t, 400, resp.StatusCode, "string amount must not cause 400 parse error")
	assert.NotEqual(t, 401, resp.StatusCode)
}

// postStripeCreate calls one of the create routes as the given member and returns the status.
func postStripeCreate(t *testing.T, path string, jwt string, body string) int {
	req := httptest.NewRequest("POST", "/apiv2/"+path+"?jwt="+jwt, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	return resp.StatusCode
}

// One member may start a limited number of payments an hour on each route. A refused amount does
// not count, and one member's use does not limit another.
func TestStripeCreateRoutesAreLimitedPerMember(t *testing.T) {
	t.Setenv("STRIPE_SECRET_KEY", "")
	t.Setenv("STRIPE_SECRET_KEY_TEST", "")

	for _, route := range []struct {
		path  string
		body  string
		limit int
	}{
		{"stripecreateintent", `{"amount": 5}`, 100},
		{"stripecreatesubscription", `{"amount": 5}`, 20},
	} {
		prefix := uniquePrefix("stripelimit")
		userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
		_, jwt := CreateTestSession(t, userID)

		assert.Equal(t, 400, postStripeCreate(t, route.path, jwt, `{"amount": 0.01}`))

		for i := 0; i < route.limit; i++ {
			// No key in the test set-up, so each allowed call ends with a 500.
			assert.NotEqual(t, 429, postStripeCreate(t, route.path, jwt, route.body), "%s call %d", route.path, i+1)
		}
		assert.Equal(t, 429, postStripeCreate(t, route.path, jwt, route.body), route.path)

		otherID := CreateTestUser(t, prefix+"_other", utils.SYSTEMROLE_USER)
		_, otherJwt := CreateTestSession(t, otherID)
		assert.NotEqual(t, 429, postStripeCreate(t, route.path, otherJwt, route.body))
	}
}
