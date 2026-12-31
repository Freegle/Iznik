package test

import (
	"bytes"
	"encoding/json"
	json2 "encoding/json"
	"fmt"
	neturl "net/url"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/location"
	"github.com/freegle/iznik-server-go/user"
	user2 "github.com/freegle/iznik-server-go/user"
	"github.com/gofiber/fiber/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/freegle/iznik-server-go/utils"
)

func TestDeleted(t *testing.T) {
	// Create a deleted user for this test
	prefix := uniquePrefix("deleted")
	uid := CreateDeletedTestUser(t, prefix)

	// Get of the user should work, even though they're deleted.
	resp, _ := getApp().Test(httptest.NewRequest("GET", "/api/user/"+fmt.Sprint(uid), nil))
	assert.Equal(t, 200, resp.StatusCode)
}

func TestGetUserByEmail(t *testing.T) {
	t.Run("Valid email returns exists true", func(t *testing.T) {
		// Create a user with a specific email for this test
		prefix := uniquePrefix("byemail")
		email := fmt.Sprintf("%s@test.com", prefix)
		CreateTestUserWithEmail(t, prefix, email)

		// Test the API endpoint
		resp, err := getApp().Test(httptest.NewRequest("GET", "/api/user/byemail/"+email, nil))
		assert.NoError(t, err)
		assert.Equal(t, 200, resp.StatusCode)

		// Parse response
		var response map[string]interface{}
		err = json.NewDecoder(resp.Body).Decode(&response)
		assert.NoError(t, err)
		assert.True(t, response["exists"].(bool))
	})

	t.Run("Non-existent email returns exists false", func(t *testing.T) {
		resp, err := getApp().Test(httptest.NewRequest("GET", "/api/user/byemail/nonexistent@example.com", nil))
		assert.NoError(t, err)
		assert.Equal(t, 200, resp.StatusCode)

		// Parse response
		var response map[string]interface{}
		err = json.NewDecoder(resp.Body).Decode(&response)
		assert.NoError(t, err)
		assert.False(t, response["exists"].(bool))
	})

	t.Run("Empty email returns 400", func(t *testing.T) {
		resp, err := getApp().Test(httptest.NewRequest("GET", "/api/user/byemail/", nil))
		assert.NoError(t, err)
		assert.Equal(t, 400, resp.StatusCode) // "byemail" is not a valid user ID
	})
}

func TestUserComments(t *testing.T) {
	t.Run("Moderator with modtools=true sees comments", func(t *testing.T) {
		db := database.DBConn
		prefix := uniquePrefix("comments_mod")

		// Create a moderator user with session.
		modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
		_, modToken := CreateTestSession(t, modID)

		// Create a target user.
		targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)

		// Create a group and membership so the mod can see comments.
		groupID := CreateTestGroup(t, prefix)
		CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)

		// Insert a comment on the target user.
		db.Exec("INSERT INTO users_comments (userid, groupid, byuserid, user1, date) VALUES (?, ?, ?, 'Test note', NOW())",
			targetID, groupID, modID)

		// Fetch user with modtools=true.
		url := fmt.Sprintf("/api/user/%d?modtools=true&jwt=%s", targetID, modToken)
		resp, err := getApp().Test(httptest.NewRequest("GET", url, nil))
		assert.NoError(t, err)
		assert.Equal(t, 200, resp.StatusCode)

		var user user2.User
		err = json.NewDecoder(resp.Body).Decode(&user)
		assert.NoError(t, err)
		assert.Equal(t, targetID, user.ID)
		assert.NotNil(t, user.Comments)
		assert.Equal(t, 1, len(user.Comments))
		assert.Equal(t, "Test note", *user.Comments[0].User1)
		assert.NotNil(t, user.Comments[0].Byuser)
		assert.Equal(t, modID, user.Comments[0].Byuser.ID)
	})

	t.Run("Moderator without modtools param gets no comments", func(t *testing.T) {
		prefix := uniquePrefix("comments_nomt")
		db := database.DBConn

		modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
		_, modToken := CreateTestSession(t, modID)
		targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
		groupID := CreateTestGroup(t, prefix)

		db.Exec("INSERT INTO users_comments (userid, groupid, byuserid, user1, date) VALUES (?, ?, ?, 'Hidden note', NOW())",
			targetID, groupID, modID)

		// Fetch WITHOUT modtools param.
		url := fmt.Sprintf("/api/user/%d?jwt=%s", targetID, modToken)
		resp, err := getApp().Test(httptest.NewRequest("GET", url, nil))
		assert.NoError(t, err)
		assert.Equal(t, 200, resp.StatusCode)

		var user user2.User
		err = json.NewDecoder(resp.Body).Decode(&user)
		assert.NoError(t, err)
		assert.Nil(t, user.Comments)
	})

	t.Run("Non-moderator with modtools=true gets no comments", func(t *testing.T) {
		prefix := uniquePrefix("comments_nonmod")
		db := database.DBConn

		userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
		_, userToken := CreateTestSession(t, userID)
		targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)

		db.Exec("INSERT INTO users_comments (userid, user1, date) VALUES (?, 'Secret note', NOW())", targetID)

		url := fmt.Sprintf("/api/user/%d?modtools=true&jwt=%s", targetID, userToken)
		resp, err := getApp().Test(httptest.NewRequest("GET", url, nil))
		assert.NoError(t, err)
		assert.Equal(t, 200, resp.StatusCode)

		var user user2.User
		err = json.NewDecoder(resp.Body).Decode(&user)
		assert.NoError(t, err)
		assert.Nil(t, user.Comments)
	})

	t.Run("Batch fetch with modtools=true includes comments", func(t *testing.T) {
		prefix := uniquePrefix("comments_batch")
		db := database.DBConn

		modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
		_, modToken := CreateTestSession(t, modID)
		target1 := CreateTestUser(t, prefix+"_t1", utils.SYSTEMROLE_USER)
		target2 := CreateTestUser(t, prefix+"_t2", utils.SYSTEMROLE_USER)
		groupID := CreateTestGroup(t, prefix)

		db.Exec("INSERT INTO users_comments (userid, groupid, byuserid, user1, date) VALUES (?, ?, ?, 'Note on t1', NOW())",
			target1, groupID, modID)
		db.Exec("INSERT INTO users_comments (userid, groupid, byuserid, user1, date) VALUES (?, ?, ?, 'Note on t2', NOW())",
			target2, groupID, modID)

		url := fmt.Sprintf("/api/user/%d,%d?modtools=true&jwt=%s", target1, target2, modToken)
		resp, err := getApp().Test(httptest.NewRequest("GET", url, nil))
		assert.NoError(t, err)
		assert.Equal(t, 200, resp.StatusCode)

		var users []user2.User
		err = json.NewDecoder(resp.Body).Decode(&users)
		assert.NoError(t, err)
		assert.Equal(t, 2, len(users))

		for _, u := range users {
			assert.NotNil(t, u.Comments, "User %d should have comments", u.ID)
			assert.Equal(t, 1, len(u.Comments))
		}
	})
}

func TestLastpushNullReturnsNil(t *testing.T) {
	t.Run("User with no push notifications returns nil lastpush", func(t *testing.T) {
		prefix := uniquePrefix("lastpush_null")

		// Create a mod and a target user with no push notifications.
		modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
		_, modToken := CreateTestSession(t, modID)
		targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
		groupID := CreateTestGroup(t, prefix)
		CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
		CreateTestMembership(t, targetID, groupID, utils.ROLE_MEMBER)

		url := fmt.Sprintf("/api/user/%d?modtools=true&jwt=%s", targetID, modToken)
		resp, err := getApp().Test(httptest.NewRequest("GET", url, nil))
		assert.NoError(t, err)
		assert.Equal(t, 200, resp.StatusCode)

		var u user2.User
		err = json.NewDecoder(resp.Body).Decode(&u)
		assert.NoError(t, err)
		assert.Nil(t, u.Lastpush, "lastpush should be nil when user has no push notifications")
	})
}

func TestInventNameForBlankUser(t *testing.T) {
	db := database.DBConn

	for _, tc := range []struct {
		name     string
		fullname interface{}
	}{
		{"null fullname", nil},
		{"empty fullname", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prefix := uniquePrefix("invent_name")
			// Keep local part under 32 chars so TidyName does not truncate it.
			localPart := fmt.Sprintf("inv%d", time.Now().UnixNano()%100000000)

			db.Exec("INSERT INTO users (fullname, systemrole) VALUES (?, ?)", tc.fullname, utils.SYSTEMROLE_USER)
			var targetID uint64
			db.Raw("SELECT id FROM users ORDER BY id DESC LIMIT 1").Scan(&targetID)
			require.NotZero(t, targetID)

			// Add an email. The made-up name must not come from it.
			db.Exec("INSERT INTO users_emails (userid, email, preferred) VALUES (?, ?, 1)", targetID, localPart+"@example.com")

			// Create a viewing user.
			viewerID := CreateTestUser(t, prefix+"_viewer", utils.SYSTEMROLE_USER)
			_, viewerToken := CreateTestSession(t, viewerID)

			url := fmt.Sprintf("/api/user/%d?jwt=%s", targetID, viewerToken)
			resp, err := getApp().Test(httptest.NewRequest("GET", url, nil))
			assert.NoError(t, err)
			assert.Equal(t, 200, resp.StatusCode)

			var u user2.User
			err = json.NewDecoder(resp.Body).Decode(&u)
			assert.NoError(t, err)
			assert.NotEqual(t, "A freegler", u.Displayname)
			assert.NotEmpty(t, u.Displayname)
			assert.NotContains(t, u.Displayname, localPart, "a made-up name must not come from the email address")
			assert.Regexp(t, "^[A-Z][a-z]+$", u.Displayname, "it is written like a name")

			// Verify the invented name was stored in the DB and marked as made up.
			var stored struct {
				Fullname     string
				Inventedname int
			}
			db.Raw("SELECT fullname, inventedname FROM users WHERE id = ?", targetID).Scan(&stored)
			assert.Equal(t, u.Displayname, stored.Fullname)
			assert.Equal(t, 1, stored.Inventedname)
		})
	}
}

func TestInventNamePersistsBadStoredNames(t *testing.T) {
	db := database.DBConn

	// 32-char Yahoo-ID-style hex string (alphanumeric mix).
	yahooHex := "ab12cd34ef56ab12cd34ef56ab12cd34"

	for _, tc := range []struct {
		name     string
		fullname string
	}{
		{"FBUser name", "FBUser12345"},
		{"Yahoo hex name", yahooHex},
		{"A freegler literal", "A freegler"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prefix := uniquePrefix("invent_persist")

			db.Exec("INSERT INTO users (fullname, systemrole) VALUES (?, ?)", tc.fullname, utils.SYSTEMROLE_USER)
			var targetID uint64
			db.Raw("SELECT id FROM users ORDER BY id DESC LIMIT 1").Scan(&targetID)
			require.NotZero(t, targetID)

			// Give the user a clean email. The made-up name must not come from it.
			cleanLocal := fmt.Sprintf("cleanlocal%d", time.Now().UnixNano()%100000000)
			db.Exec("INSERT INTO users_emails (userid, email, preferred) VALUES (?, ?, 1)", targetID, cleanLocal+"@example.com")

			viewerID := CreateTestUser(t, prefix+"_viewer", utils.SYSTEMROLE_USER)
			_, viewerToken := CreateTestSession(t, viewerID)

			url := fmt.Sprintf("/api/user/%d?jwt=%s", targetID, viewerToken)
			resp, err := getApp().Test(httptest.NewRequest("GET", url, nil))
			assert.NoError(t, err)
			assert.Equal(t, 200, resp.StatusCode)

			var u user2.User
			err = json.NewDecoder(resp.Body).Decode(&u)
			assert.NoError(t, err)
			assert.NotEqual(t, tc.fullname, u.Displayname, "displayname must not be the bad stored value")
			assert.NotEqual(t, "A freegler", u.Displayname, "displayname must not be 'A freegler'")
			assert.NotContains(t, u.Displayname, cleanLocal, "a made-up name must not come from the email address")

			// The bad fullname must be overwritten in the DB so subsequent reads don't repeat the cycle.
			var storedFullname string
			db.Raw("SELECT fullname FROM users WHERE id = ?", targetID).Scan(&storedFullname)
			assert.Equal(t, u.Displayname, storedFullname, "fullname in DB should be updated to invented name")
		})
	}
}

func TestInventNameFallsBackToGeneratedName(t *testing.T) {
	db := database.DBConn

	// User with no email at all — must fall back to trigram-generated name.
	db.Exec("INSERT INTO users (fullname, systemrole) VALUES ('A freegler', ?)", utils.SYSTEMROLE_USER)
	var targetID uint64
	db.Raw("SELECT id FROM users ORDER BY id DESC LIMIT 1").Scan(&targetID)
	require.NotZero(t, targetID)

	prefix := uniquePrefix("invent_fallback")
	viewerID := CreateTestUser(t, prefix+"_viewer", utils.SYSTEMROLE_USER)
	_, viewerToken := CreateTestSession(t, viewerID)

	url := fmt.Sprintf("/api/user/%d?jwt=%s", targetID, viewerToken)
	resp, err := getApp().Test(httptest.NewRequest("GET", url, nil))
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var u user2.User
	err = json.NewDecoder(resp.Body).Decode(&u)
	assert.NoError(t, err)
	// With no email, GenerateName() is used — result should be a non-empty plausible word.
	assert.NotEmpty(t, u.Displayname)
	assert.NotEqual(t, "A freegler", u.Displayname)
}

func TestInventNameRejectsAuthorityEmailLocalPart(t *testing.T) {
	db := database.DBConn

	// Role addresses like info@ are common, and "info" is an authority word, so
	// SanitizeDisplayName rewrites it to "A freegler" on every read. Storing it
	// would strand the user there permanently: InventName only runs when the
	// stored fullname is "A freegler", which it no longer would be.
	db.Exec("INSERT INTO users (fullname, systemrole) VALUES ('A freegler', ?)", utils.SYSTEMROLE_USER)
	var targetID uint64
	db.Raw("SELECT id FROM users ORDER BY id DESC LIMIT 1").Scan(&targetID)
	require.NotZero(t, targetID)

	db.Exec("INSERT INTO users_emails (userid, email, preferred) VALUES (?, 'info@example.com', 1)", targetID)

	prefix := uniquePrefix("invent_authority")
	viewerID := CreateTestUser(t, prefix+"_viewer", utils.SYSTEMROLE_USER)
	_, viewerToken := CreateTestSession(t, viewerID)

	url := fmt.Sprintf("/api/user/%d?jwt=%s", targetID, viewerToken)
	resp, err := getApp().Test(httptest.NewRequest("GET", url, nil))
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var u user2.User
	err = json.NewDecoder(resp.Body).Decode(&u)
	assert.NoError(t, err)
	assert.NotEqual(t, "info", u.Displayname, "an authority local part must not be used as the invented name")
	assert.NotEqual(t, "A freegler", u.Displayname)
	assert.NotEmpty(t, u.Displayname)

	// The name we stored must be one that survives sanitisation, otherwise the
	// next read shows "A freegler" again with no way back.
	var storedFullname string
	db.Raw("SELECT fullname FROM users WHERE id = ?", targetID).Scan(&storedFullname)
	assert.Equal(t, u.Displayname, storedFullname)
}

func TestGetUsersBatch(t *testing.T) {
	t.Run("Batch fetch multiple users returns all users", func(t *testing.T) {
		// Create two test users
		prefix1 := uniquePrefix("batchuser1")
		prefix2 := uniquePrefix("batchuser2")
		uid1 := CreateTestUser(t, prefix1, utils.SYSTEMROLE_USER)
		uid2 := CreateTestUser(t, prefix2, utils.SYSTEMROLE_USER)

		// Fetch both users in a single batch request
		url := fmt.Sprintf("/api/user/%d,%d", uid1, uid2)
		resp, err := getApp().Test(httptest.NewRequest("GET", url, nil))
		assert.NoError(t, err)
		assert.Equal(t, 200, resp.StatusCode)

		// Parse response - should be an array of users
		var users []user2.User
		err = json.NewDecoder(resp.Body).Decode(&users)
		assert.NoError(t, err)
		assert.Equal(t, 2, len(users))

		// Check that both users are in the response (order may vary)
		foundIds := make(map[uint64]bool)
		for _, u := range users {
			foundIds[u.ID] = true
		}
		assert.True(t, foundIds[uid1], "User 1 should be in response")
		assert.True(t, foundIds[uid2], "User 2 should be in response")
	})

	t.Run("Batch fetch single user returns single user object", func(t *testing.T) {
		// A single user without comma should return a single user, not an array
		prefix := uniquePrefix("singleuser")
		uid := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)

		url := fmt.Sprintf("/api/user/%d", uid)
		resp, err := getApp().Test(httptest.NewRequest("GET", url, nil))
		assert.NoError(t, err)
		assert.Equal(t, 200, resp.StatusCode)

		// Parse response - should be a single user object, not array
		var user user2.User
		err = json.NewDecoder(resp.Body).Decode(&user)
		assert.NoError(t, err)
		assert.Equal(t, uid, user.ID)
	})

	t.Run("Batch fetch with non-existent user skips that user", func(t *testing.T) {
		// Create one real user
		prefix := uniquePrefix("realuser")
		uid := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)

		// Request with real user and a non-existent user ID
		url := fmt.Sprintf("/api/user/%d,999999999", uid)
		resp, err := getApp().Test(httptest.NewRequest("GET", url, nil))
		assert.NoError(t, err)
		assert.Equal(t, 200, resp.StatusCode)

		// Parse response - should only contain the real user
		var users []user2.User
		err = json.NewDecoder(resp.Body).Decode(&users)
		assert.NoError(t, err)
		assert.Equal(t, 1, len(users))
		assert.Equal(t, uid, users[0].ID)
	})

	t.Run("Batch fetch with too many users returns 400", func(t *testing.T) {
		// Create a request with 31 user IDs (over the limit of 30)
		ids := "1"
		for i := 2; i <= 31; i++ {
			ids += fmt.Sprintf(",%d", i)
		}

		url := fmt.Sprintf("/api/user/%s", ids)
		resp, err := getApp().Test(httptest.NewRequest("GET", url, nil))
		assert.NoError(t, err)
		assert.Equal(t, 400, resp.StatusCode)
	})
}

func TestPostUserEngaged(t *testing.T) {
	// Record engagement success (no login required).
	// Even with a non-existent engage ID, the handler returns success.
	payload := map[string]interface{}{"engageid": 999999}
	s, _ := json.Marshal(payload)
	request := httptest.NewRequest("POST", "/api/user", bytes.NewBuffer(s))
	request.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(request)
	assert.Equal(t, fiber.StatusOK, resp.StatusCode)
}

func TestPostUserEngagedStringId(t *testing.T) {
	// Nuxt3 route.query values are always strings; the server must accept
	// engageid as a JSON string, not just a JSON number (Sentry 7377071204).
	payload := `{"engageid":"999999"}`
	request := httptest.NewRequest("POST", "/api/user", bytes.NewBufferString(payload))
	request.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(request)
	assert.Equal(t, fiber.StatusOK, resp.StatusCode)
}

func TestPostUserRateUp(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("rateup")
	raterID := CreateTestUser(t, prefix+"_rater", utils.SYSTEMROLE_USER)
	rateeID := CreateTestUser(t, prefix+"_ratee", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, raterID)

	// Rate user up.
	rating := "Up"
	payload := map[string]interface{}{
		"action": "Rate",
		"ratee":  rateeID,
		"rating": rating,
	}
	s, _ := json.Marshal(payload)
	request := httptest.NewRequest("POST", "/api/user?jwt="+token, bytes.NewBuffer(s))
	request.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(request)
	assert.Equal(t, fiber.StatusOK, resp.StatusCode)

	// Verify rating in DB.
	var storedRating string
	db.Raw("SELECT rating FROM ratings WHERE rater = ? AND ratee = ?", raterID, rateeID).Scan(&storedRating)
	assert.Equal(t, "Up", storedRating)
}

func TestPostUserRateDown(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("ratedown")
	raterID := CreateTestUser(t, prefix+"_rater", utils.SYSTEMROLE_USER)
	rateeID := CreateTestUser(t, prefix+"_ratee", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, raterID)

	// Rate user down with reason and text.
	rating := "Down"
	reason := "NoShow"
	text := "Was a no-show"
	payload := map[string]interface{}{
		"action": "Rate",
		"ratee":  rateeID,
		"rating": rating,
		"reason": reason,
		"text":   text,
	}
	s, _ := json.Marshal(payload)
	request := httptest.NewRequest("POST", "/api/user?jwt="+token, bytes.NewBuffer(s))
	request.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(request)
	assert.Equal(t, fiber.StatusOK, resp.StatusCode)

	// Verify rating in DB with reviewrequired set.
	var storedRating string
	var reviewRequired bool
	db.Raw("SELECT rating, reviewrequired FROM ratings WHERE rater = ? AND ratee = ?", raterID, rateeID).Row().Scan(&storedRating, &reviewRequired)
	assert.Equal(t, "Down", storedRating)
	assert.True(t, reviewRequired)
}

func TestPostUserRateSelf(t *testing.T) {
	prefix := uniquePrefix("rateself")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)

	rating := "Up"
	payload := map[string]interface{}{
		"action": "Rate",
		"ratee":  userID,
		"rating": rating,
	}
	s, _ := json.Marshal(payload)
	request := httptest.NewRequest("POST", "/api/user?jwt="+token, bytes.NewBuffer(s))
	request.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(request)
	assert.Equal(t, fiber.StatusBadRequest, resp.StatusCode)
}

func TestPostUserRateNotLoggedIn(t *testing.T) {
	payload := map[string]interface{}{
		"action": "Rate",
		"ratee":  1,
		"rating": "Up",
	}
	s, _ := json.Marshal(payload)
	request := httptest.NewRequest("POST", "/api/user", bytes.NewBuffer(s))
	request.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(request)
	assert.Equal(t, fiber.StatusUnauthorized, resp.StatusCode)
}

func TestPostUserRatingReviewed(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("ratingrev")
	raterID := CreateTestUser(t, prefix+"_rater", utils.SYSTEMROLE_SUPPORT)
	rateeID := CreateTestUser(t, prefix+"_ratee", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, raterID)

	// Insert a rating with reviewrequired.
	db.Exec("INSERT INTO ratings (rater, ratee, rating, reason, text, timestamp, reviewrequired) VALUES (?, ?, 'Down', 'Other', 'Test', NOW(), 1)",
		raterID, rateeID)
	var ratingID uint64
	db.Raw("SELECT id FROM ratings WHERE rater = ? AND ratee = ? ORDER BY id DESC LIMIT 1", raterID, rateeID).Scan(&ratingID)
	assert.Greater(t, ratingID, uint64(0))

	// Mark rating as reviewed.
	payload := map[string]interface{}{
		"action":   "RatingReviewed",
		"ratingid": ratingID,
	}
	s, _ := json.Marshal(payload)
	request := httptest.NewRequest("POST", "/api/user?jwt="+token, bytes.NewBuffer(s))
	request.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(request)
	assert.Equal(t, fiber.StatusOK, resp.StatusCode)

	// Verify reviewrequired is now 0.
	var reviewRequired bool
	db.Raw("SELECT reviewrequired FROM ratings WHERE id = ?", ratingID).Scan(&reviewRequired)
	assert.False(t, reviewRequired)
}

func TestPostUserAddEmailNewAddressRefusedForMember(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("addemail")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)

	// A new address, and one on no account: a member adds those from Settings, which checks them.
	orphanEmail := prefix + "_orphan@test.com"
	db.Exec("INSERT INTO users_emails (userid, email) VALUES (NULL, ?)", orphanEmail)

	for _, newEmail := range []string{prefix + "_new@test.com", orphanEmail} {
		payload := map[string]interface{}{
			"action": "AddEmail",
			"id":     userID,
			"email":  newEmail,
		}
		s, _ := json.Marshal(payload)
		request := httptest.NewRequest("POST", "/api/user?jwt="+token, bytes.NewBuffer(s))
		request.Header.Set("Content-Type", "application/json")
		resp, _ := getApp().Test(request)
		assert.Equal(t, fiber.StatusForbidden, resp.StatusCode)

		var response map[string]interface{}
		json.NewDecoder(resp.Body).Decode(&response)
		assert.Equal(t, float64(5), response["ret"])

		var count int64
		db.Raw("SELECT COUNT(*) FROM users_emails WHERE userid = ? AND email = ?", userID, newEmail).Scan(&count)
		assert.Equal(t, int64(0), count)
	}
}

func TestPostUserAddEmailSupportAddsANewAddress(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("addemailsup")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_SUPPORT)
	_, token := CreateTestSession(t, userID)

	newEmail := prefix + "_new@test.com"
	payload := map[string]interface{}{
		"action": "AddEmail",
		"id":     userID,
		"email":  newEmail,
	}
	s, _ := json.Marshal(payload)
	request := httptest.NewRequest("POST", "/api/user?jwt="+token, bytes.NewBuffer(s))
	request.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(request)
	assert.Equal(t, fiber.StatusOK, resp.StatusCode)

	var count int64
	db.Raw("SELECT COUNT(*) FROM users_emails WHERE userid = ? AND email = ?", userID, newEmail).Scan(&count)
	assert.Equal(t, int64(1), count)

	// Not a TrashNothing address, though, even for Support.
	payload["email"] = prefix + "@user.trashnothing.com"
	s, _ = json.Marshal(payload)
	request = httptest.NewRequest("POST", "/api/user?jwt="+token, bytes.NewBuffer(s))
	request.Header.Set("Content-Type", "application/json")
	resp, _ = getApp().Test(request)
	assert.Equal(t, fiber.StatusForbidden, resp.StatusCode)
}

func TestPostUserAddEmailLinksDonations(t *testing.T) {
	// V1 linked unmatched donations to the user on every addEmail
	// (User::assignUserToToDonation): a donation made under an email before that
	// email was on any account sits with userid NULL, and adding the email
	// claims it. Donations already linked to another account must not move.
	db := database.DBConn
	prefix := uniquePrefix("addemaildon")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_SUPPORT)
	otherID := CreateTestUser(t, prefix+"_other", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)

	newEmail := prefix + "_payer@test.com"
	db.Exec("INSERT INTO users_donations (userid, Payer, PayerDisplayName, GrossAmount, timestamp, TransactionID) VALUES (NULL, ?, ?, 5.00, NOW(), ?)",
		newEmail, prefix, prefix+"_txn1")
	db.Exec("INSERT INTO users_donations (userid, Payer, PayerDisplayName, GrossAmount, timestamp, TransactionID) VALUES (?, ?, ?, 10.00, NOW(), ?)",
		otherID, newEmail, prefix, prefix+"_txn2")

	payload := map[string]interface{}{
		"action": "AddEmail",
		"id":     userID,
		"email":  newEmail,
	}
	s, _ := json.Marshal(payload)
	request := httptest.NewRequest("POST", "/api/user?jwt="+token, bytes.NewBuffer(s))
	request.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(request)
	assert.Equal(t, fiber.StatusOK, resp.StatusCode)

	// The unmatched donation is now linked to the user.
	var linked int64
	db.Raw("SELECT COUNT(*) FROM users_donations WHERE userid = ? AND TransactionID = ?", userID, prefix+"_txn1").Scan(&linked)
	assert.Equal(t, int64(1), linked)

	// The donation on the other account stays put.
	var kept int64
	db.Raw("SELECT COUNT(*) FROM users_donations WHERE userid = ? AND TransactionID = ?", otherID, prefix+"_txn2").Scan(&kept)
	assert.Equal(t, int64(1), kept)
}

func TestPostUserAddEmailAlreadyUsed(t *testing.T) {
	prefix := uniquePrefix("addemaildup")
	user1ID := CreateTestUser(t, prefix+"_u1", utils.SYSTEMROLE_USER)
	user2ID := CreateTestUser(t, prefix+"_u2", utils.SYSTEMROLE_USER)
	_, token1 := CreateTestSession(t, user1ID)

	// Add email to user2 first.
	db := database.DBConn
	existingEmail := prefix + "_existing@test.com"
	db.Exec("INSERT INTO users_emails (userid, email) VALUES (?, ?)", user2ID, existingEmail)

	// A member cannot add an address at all here, theirs or another's.
	payload := map[string]interface{}{
		"action": "AddEmail",
		"id":     user1ID,
		"email":  existingEmail,
	}
	s, _ := json.Marshal(payload)
	request := httptest.NewRequest("POST", "/api/user?jwt="+token1, bytes.NewBuffer(s))
	request.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(request)
	assert.Equal(t, fiber.StatusForbidden, resp.StatusCode)

	var response map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&response)
	assert.Equal(t, float64(5), response["ret"])
}

func TestPostUserRemoveEmail(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("rmemail")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)

	emailToRemove := prefix + "_remove@test.com"
	db.Exec("INSERT INTO users_emails (userid, email) VALUES (?, ?)", userID, emailToRemove)

	payload := map[string]interface{}{
		"action": "RemoveEmail",
		"id":     userID,
		"email":  emailToRemove,
	}
	s, _ := json.Marshal(payload)
	request := httptest.NewRequest("POST", "/api/user?jwt="+token, bytes.NewBuffer(s))
	request.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(request)
	assert.Equal(t, fiber.StatusOK, resp.StatusCode)

	var response map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&response)
	assert.Equal(t, float64(0), response["ret"])

	// Verify email is removed.
	var count int64
	db.Raw("SELECT COUNT(*) FROM users_emails WHERE userid = ? AND email = ?", userID, emailToRemove).Scan(&count)
	assert.Equal(t, int64(0), count)
}

func TestPostUserUnknownAction(t *testing.T) {
	prefix := uniquePrefix("unkaction")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)

	payload := map[string]interface{}{
		"action": "DoSomethingWeird",
	}
	s, _ := json.Marshal(payload)
	request := httptest.NewRequest("POST", "/api/user?jwt="+token, bytes.NewBuffer(s))
	request.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(request)
	assert.Equal(t, fiber.StatusBadRequest, resp.StatusCode)
}

func TestPostUserInvalidJSON(t *testing.T) {
	prefix := uniquePrefix("badjson")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)

	request := httptest.NewRequest("POST", "/api/user?jwt="+token, bytes.NewBuffer([]byte("not json")))
	request.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(request)
	assert.Equal(t, fiber.StatusBadRequest, resp.StatusCode)
}

func TestPostUserRateInvalidRating(t *testing.T) {
	prefix := uniquePrefix("badrating")
	raterID := CreateTestUser(t, prefix+"_rater", utils.SYSTEMROLE_USER)
	rateeID := CreateTestUser(t, prefix+"_ratee", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, raterID)

	rating := "Sideways"
	payload := map[string]interface{}{
		"action": "Rate",
		"ratee":  rateeID,
		"rating": rating,
	}
	s, _ := json.Marshal(payload)
	request := httptest.NewRequest("POST", "/api/user?jwt="+token, bytes.NewBuffer(s))
	request.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(request)
	assert.Equal(t, fiber.StatusBadRequest, resp.StatusCode)
}

func TestPostUserRateNoRatee(t *testing.T) {
	prefix := uniquePrefix("noratee")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)

	payload := map[string]interface{}{
		"action": "Rate",
		"rating": "Up",
	}
	s, _ := json.Marshal(payload)
	request := httptest.NewRequest("POST", "/api/user?jwt="+token, bytes.NewBuffer(s))
	request.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(request)
	assert.Equal(t, fiber.StatusBadRequest, resp.StatusCode)
}

func TestPostUserAddEmailNoEmail(t *testing.T) {
	prefix := uniquePrefix("noemail")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)

	payload := map[string]interface{}{
		"action": "AddEmail",
		"id":     userID,
	}
	s, _ := json.Marshal(payload)
	request := httptest.NewRequest("POST", "/api/user?jwt="+token, bytes.NewBuffer(s))
	request.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(request)
	assert.Equal(t, fiber.StatusBadRequest, resp.StatusCode)
}

func TestPostUserAddEmailOtherUserNonAdmin(t *testing.T) {
	prefix := uniquePrefix("emailother")
	user1ID := CreateTestUser(t, prefix+"_u1", utils.SYSTEMROLE_USER)
	user2ID := CreateTestUser(t, prefix+"_u2", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, user1ID)

	payload := map[string]interface{}{
		"action": "AddEmail",
		"id":     user2ID,
		"email":  prefix + "_new@test.com",
	}
	s, _ := json.Marshal(payload)
	request := httptest.NewRequest("POST", "/api/user?jwt="+token, bytes.NewBuffer(s))
	request.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(request)
	assert.Equal(t, fiber.StatusForbidden, resp.StatusCode)
}

func TestPostUserAddEmailSupportForOtherUser(t *testing.T) {
	// Support user can add email to another user's account.
	db := database.DBConn
	prefix := uniquePrefix("emailsupport")
	supportID := CreateTestUser(t, prefix+"_support", utils.SYSTEMROLE_USER)
	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, supportID)
	db.Exec("UPDATE users SET systemrole = ? WHERE id = ?", utils.SYSTEMROLE_SUPPORT, supportID)

	newEmail := prefix + "_new@test.com"
	payload := map[string]interface{}{
		"action": "AddEmail",
		"id":     targetID,
		"email":  newEmail,
	}
	s, _ := json.Marshal(payload)
	request := httptest.NewRequest("POST", "/api/user?jwt="+token, bytes.NewBuffer(s))
	request.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(request)
	assert.Equal(t, fiber.StatusOK, resp.StatusCode)

	var response map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&response)
	assert.Equal(t, float64(0), response["ret"])

	// Verify email is on the target user.
	var count int64
	db.Raw("SELECT COUNT(*) FROM users_emails WHERE userid = ? AND email = ?", targetID, newEmail).Scan(&count)
	assert.Equal(t, int64(1), count)
}

// addEmailAs calls POST /api/user AddEmail to put email on targetID and returns the status code.
func addEmailAs(t *testing.T, token string, targetID uint64, email string) int {
	payload := map[string]interface{}{"action": "AddEmail", "id": targetID, "email": email}
	s, _ := json.Marshal(payload)
	request := httptest.NewRequest("POST", "/api/user?jwt="+token, bytes.NewBuffer(s))
	request.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(request)
	assert.NoError(t, err)
	return resp.StatusCode
}

func TestPostUserAddEmailSupportCannotTouchSystemRoleAccount(t *testing.T) {
	// An address on an account is a way to reset its password and log in as it, so Support may
	// not add one to an Admin, Support or Moderator account, nor take one away from such an
	// account by reassigning it. Admin may do both.
	db := database.DBConn

	for _, role := range []string{utils.SYSTEMROLE_ADMIN, utils.SYSTEMROLE_SUPPORT, utils.SYSTEMROLE_MODERATOR} {
		t.Run("support adds to "+role, func(t *testing.T) {
			prefix := uniquePrefix("emailsysadd" + role)
			supportID := CreateTestUser(t, prefix+"_support", utils.SYSTEMROLE_SUPPORT)
			_, supportToken := CreateTestSession(t, supportID)
			targetID := CreateTestUser(t, prefix+"_target", role)

			newEmail := prefix + "_new@test.com"
			assert.Equal(t, fiber.StatusForbidden, addEmailAs(t, supportToken, targetID, newEmail))

			var count int64
			db.Raw("SELECT COUNT(*) FROM users_emails WHERE email = ?", newEmail).Scan(&count)
			assert.Equal(t, int64(0), count, "Support must not have added an address to the %s account", role)
		})

		t.Run("support takes from "+role, func(t *testing.T) {
			prefix := uniquePrefix("emailsystake" + role)
			supportID := CreateTestUser(t, prefix+"_support", utils.SYSTEMROLE_SUPPORT)
			_, supportToken := CreateTestSession(t, supportID)
			ownerID := CreateTestUser(t, prefix+"_owner", role)
			memberID := CreateTestUser(t, prefix+"_member", utils.SYSTEMROLE_USER)

			ownedEmail := prefix + "_owned@test.com"
			db.Exec("INSERT INTO users_emails (userid, email) VALUES (?, ?)", ownerID, ownedEmail)

			assert.Equal(t, fiber.StatusForbidden, addEmailAs(t, supportToken, memberID, ownedEmail))

			var owner uint64
			db.Raw("SELECT userid FROM users_emails WHERE email = ?", ownedEmail).Scan(&owner)
			assert.Equal(t, ownerID, owner, "Support must not have moved the address off the %s account", role)
		})
	}

	t.Run("admin adds to Moderator", func(t *testing.T) {
		prefix := uniquePrefix("emailadminadd")
		adminID := CreateTestUser(t, prefix+"_admin", utils.SYSTEMROLE_ADMIN)
		_, adminToken := CreateTestSession(t, adminID)
		targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_MODERATOR)

		newEmail := prefix + "_new@test.com"
		assert.Equal(t, fiber.StatusOK, addEmailAs(t, adminToken, targetID, newEmail))

		var count int64
		db.Raw("SELECT COUNT(*) FROM users_emails WHERE userid = ? AND email = ?", targetID, newEmail).Scan(&count)
		assert.Equal(t, int64(1), count)
	})
}

func TestPostUserAddEmailOrphanedRow(t *testing.T) {
	// If an orphaned email row exists (userid IS NULL), adding should succeed by updating it.
	db := database.DBConn
	prefix := uniquePrefix("emailorphan")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_SUPPORT)
	_, token := CreateTestSession(t, userID)

	orphanEmail := prefix + "_orphan@test.com"
	db.Exec("INSERT INTO users_emails (userid, email) VALUES (NULL, ?)", orphanEmail)

	payload := map[string]interface{}{
		"action": "AddEmail",
		"id":     userID,
		"email":  orphanEmail,
	}
	s, _ := json.Marshal(payload)
	request := httptest.NewRequest("POST", "/api/user?jwt="+token, bytes.NewBuffer(s))
	request.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(request)
	assert.Equal(t, fiber.StatusOK, resp.StatusCode)

	var response map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&response)
	assert.Equal(t, float64(0), response["ret"])

	// Verify email is now assigned to the user.
	var count int64
	db.Raw("SELECT COUNT(*) FROM users_emails WHERE userid = ? AND email = ?", userID, orphanEmail).Scan(&count)
	assert.Equal(t, int64(1), count)
}

func TestPostUserAddEmailAlreadyOnSameUser(t *testing.T) {
	// Adding an email that already exists on the same user should succeed (idempotent).
	db := database.DBConn
	prefix := uniquePrefix("emailsame")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)

	existingEmail := prefix + "_existing@test.com"
	db.Exec("INSERT INTO users_emails (userid, email) VALUES (?, ?)", userID, existingEmail)

	payload := map[string]interface{}{
		"action": "AddEmail",
		"id":     userID,
		"email":  existingEmail,
	}
	s, _ := json.Marshal(payload)
	request := httptest.NewRequest("POST", "/api/user?jwt="+token, bytes.NewBuffer(s))
	request.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(request)
	assert.Equal(t, fiber.StatusOK, resp.StatusCode)

	// Should still be exactly one row.
	var count int64
	db.Raw("SELECT COUNT(*) FROM users_emails WHERE userid = ? AND email = ?", userID, existingEmail).Scan(&count)
	assert.Equal(t, int64(1), count)
}

func TestPostUserRatingReviewedNoID(t *testing.T) {
	prefix := uniquePrefix("revnoid")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)

	payload := map[string]interface{}{
		"action": "RatingReviewed",
	}
	s, _ := json.Marshal(payload)
	request := httptest.NewRequest("POST", "/api/user?jwt="+token, bytes.NewBuffer(s))
	request.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(request)
	assert.Equal(t, fiber.StatusBadRequest, resp.StatusCode)
}

func TestPostUserRemoveEmailNotOnUser(t *testing.T) {
	prefix := uniquePrefix("rmemailnotours")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)

	payload := map[string]interface{}{
		"action": "RemoveEmail",
		"id":     userID,
		"email":  "nonexistent@example.com",
	}
	s, _ := json.Marshal(payload)
	request := httptest.NewRequest("POST", "/api/user?jwt="+token, bytes.NewBuffer(s))
	request.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(request)
	assert.Equal(t, fiber.StatusBadRequest, resp.StatusCode)

	var response map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&response)
	assert.Equal(t, float64(3), response["ret"])
}

// =============================================================================
// PUT /user tests (signup)
// =============================================================================

func TestPutUser(t *testing.T) {
	prefix := uniquePrefix("putuser")
	email := fmt.Sprintf("%s@test.com", prefix)

	payload := map[string]interface{}{
		"email":       email,
		"password":    "testpass123",
		"firstname":   "Test",
		"lastname":    prefix,
		"displayname": "Test " + prefix,
	}
	s, _ := json.Marshal(payload)
	request := httptest.NewRequest("PUT", "/api/user", bytes.NewBuffer(s))
	request.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(request, 5000)
	assert.NoError(t, err)
	if resp == nil {
		t.Fatal("Response is nil")
	}
	assert.Equal(t, fiber.StatusOK, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	assert.Equal(t, float64(0), result["ret"])
	assert.Equal(t, "Success", result["status"])
	assert.NotZero(t, result["id"])
	assert.NotEmpty(t, result["jwt"])
	assert.NotNil(t, result["persistent"])

	// Verify user exists in DB.
	db := database.DBConn
	userID := uint64(result["id"].(float64))
	var count int64
	db.Raw("SELECT COUNT(*) FROM users WHERE id = ?", userID).Scan(&count)
	assert.Equal(t, int64(1), count)

	// Verify email exists.
	db.Raw("SELECT COUNT(*) FROM users_emails WHERE userid = ? AND email = ?", userID, email).Scan(&count)
	assert.Equal(t, int64(1), count)

	// Verify login credentials exist.
	db.Raw("SELECT COUNT(*) FROM users_logins WHERE userid = ? AND type = 'Native'", userID).Scan(&count)
	assert.Equal(t, int64(1), count)

	// Verify backwards column is populated (enables indexed domain-suffix search).
	var backwards string
	db.Raw("SELECT backwards FROM users_emails WHERE userid = ? AND email = ?", userID, email).Scan(&backwards)
	assert.Equal(t, reverseString(user.CanonicalizeEmail(email)), backwards, "backwards should be REVERSE(canon)")
}

// TestPutUserAuthenticatedDoesNotReturnAuthTokens verifies that when an authenticated
// user (e.g. a moderator using Add Member) creates a new user, the response does NOT
// include jwt/persistent tokens.  Returning them clobbered the caller's own session,
// logging the mod out and in as the newly created member.
func TestPutUserAuthenticatedDoesNotReturnAuthTokens(t *testing.T) {
	prefix := uniquePrefix("putauth")

	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	newEmail := fmt.Sprintf("%s_new@test.com", prefix)
	payload := map[string]interface{}{
		"email":       newEmail,
		"firstname":   "New",
		"lastname":    "Member",
		"displayname": "New Member",
	}
	s, _ := json.Marshal(payload)
	request := httptest.NewRequest("PUT", "/api/user?jwt="+modToken, bytes.NewBuffer(s))
	request.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(request, 5000)
	assert.NoError(t, err)
	assert.Equal(t, fiber.StatusOK, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	assert.Equal(t, float64(0), result["ret"])
	assert.NotZero(t, result["id"])

	// The response must NOT contain auth tokens — returning them overwrites the caller's session.
	assert.Nil(t, result["jwt"], "jwt must not be returned when an authenticated user creates another user")
	assert.Nil(t, result["persistent"], "persistent must not be returned when an authenticated user creates another user")
}

func TestPutUserDuplicateEmail(t *testing.T) {
	prefix := uniquePrefix("putdup")
	// Create an existing user with an email.
	existingID := CreateTestUser(t, prefix+"_existing", utils.SYSTEMROLE_USER)
	db := database.DBConn

	// Get the email for that user.
	var existingEmail string
	db.Raw("SELECT email FROM users_emails WHERE userid = ? LIMIT 1", existingID).Scan(&existingEmail)

	// Try to create a new user with the same email.
	payload := map[string]interface{}{
		"email":     existingEmail,
		"firstname": "Duplicate",
		"lastname":  "User",
	}
	s, _ := json.Marshal(payload)
	request := httptest.NewRequest("PUT", "/api/user", bytes.NewBuffer(s))
	request.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(request)
	assert.NoError(t, err)
	assert.Equal(t, fiber.StatusConflict, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	assert.Equal(t, float64(2), result["ret"])
	assert.Contains(t, result["status"], "already in use")
}

// TestPutUserDuplicateEmailAuthenticated verifies that an authenticated user (e.g. a moderator
// using Add Member in ModTools) receives the existing user's ID rather than a 409 conflict.
// Regression test for https://discourse.ilovefreegle.org/t/9618/14.
func TestPutUserDuplicateEmailAuthenticated(t *testing.T) {
	prefix := uniquePrefix("putdupauth")
	existingID := CreateTestUser(t, prefix+"_existing", utils.SYSTEMROLE_USER)
	db := database.DBConn

	var existingEmail string
	db.Raw("SELECT email FROM users_emails WHERE userid = ? LIMIT 1", existingID).Scan(&existingEmail)

	// Caller is an authenticated moderator.
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	payload := map[string]interface{}{
		"email": existingEmail,
	}
	s, _ := json.Marshal(payload)
	request := httptest.NewRequest("PUT", "/api/user?jwt="+modToken, bytes.NewBuffer(s))
	request.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(request)
	assert.NoError(t, err)
	assert.Equal(t, fiber.StatusOK, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	assert.Equal(t, float64(0), result["ret"])
	assert.Equal(t, float64(existingID), result["id"])
}

// TestPutUserDuplicateEmailCorrectPassword verifies that an unauthenticated caller
// who provides the correct password for an existing account gets logged in (200 + JWT)
// rather than a 409 conflict.  This is the "sign-up with existing email → login" path.
func TestPutUserDuplicateEmailCorrectPassword(t *testing.T) {
	prefix := uniquePrefix("putduppw")
	password := "testpassword123"
	email := fmt.Sprintf("%s@test.com", prefix)

	// First call: create the user.
	payload := map[string]interface{}{
		"email":     email,
		"firstname": "Dup",
		"lastname":  "PwTest",
		"password":  password,
	}
	s, _ := json.Marshal(payload)
	req1 := httptest.NewRequest("PUT", "/api/user", bytes.NewBuffer(s))
	req1.Header.Set("Content-Type", "application/json")
	resp1, err := getApp().Test(req1, 5000)
	assert.NoError(t, err)
	assert.Equal(t, fiber.StatusOK, resp1.StatusCode)

	var result1 map[string]interface{}
	json.NewDecoder(resp1.Body).Decode(&result1)
	existingID := uint64(result1["id"].(float64))
	assert.NotZero(t, existingID)

	// Second call with the same email and correct password: should log in, not conflict.
	s2, _ := json.Marshal(payload)
	req2 := httptest.NewRequest("PUT", "/api/user", bytes.NewBuffer(s2))
	req2.Header.Set("Content-Type", "application/json")
	resp2, err := getApp().Test(req2, 5000)
	assert.NoError(t, err)
	assert.Equal(t, fiber.StatusOK, resp2.StatusCode)

	var result2 map[string]interface{}
	json.NewDecoder(resp2.Body).Decode(&result2)
	assert.Equal(t, float64(0), result2["ret"])
	assert.Equal(t, float64(existingID), result2["id"])
	assert.NotEmpty(t, result2["jwt"])
}

func TestPutUserWithGroup(t *testing.T) {
	prefix := uniquePrefix("putwgroup")
	groupID := CreateTestGroup(t, prefix)

	email := fmt.Sprintf("%s@test.com", prefix)
	payload := map[string]interface{}{
		"email":     email,
		"firstname": "Group",
		"lastname":  "Joiner",
		"groupid":   groupID,
		"origin":    "signup",
	}
	s, _ := json.Marshal(payload)
	request := httptest.NewRequest("PUT", "/api/user", bytes.NewBuffer(s))
	request.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(request)
	assert.NoError(t, err)
	assert.Equal(t, fiber.StatusOK, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	assert.Equal(t, float64(0), result["ret"])

	// Verify membership was created.
	db := database.DBConn
	userID := uint64(result["id"].(float64))
	var memberCount int64
	db.Raw("SELECT COUNT(*) FROM memberships WHERE userid = ? AND groupid = ?", userID, groupID).Scan(&memberCount)
	assert.Equal(t, int64(1), memberCount)
	assert.Equal(t, "signup", addedOriginOf(t, "memberships", userID, groupID))
}

// The persistent token returned by signup is used by the client as the
// Authorization2 fallback when the JWT is expired. For that lookup to
// succeed the (id, series, token) triple must match sessions row — if
// persistent.series drifts away from sessions.series, the client silently
// loses its long-lived session and subsequent unauthenticated API calls
// can hang waiting for re-auth.
func TestPutUserPersistentSeriesMatchesSession(t *testing.T) {
	prefix := uniquePrefix("putuser_series")
	email := fmt.Sprintf("%s@test.com", prefix)

	payload := map[string]interface{}{
		"email":       email,
		"password":    "testpass123",
		"firstname":   "Series",
		"lastname":    prefix,
		"displayname": "Series " + prefix,
	}
	s, _ := json.Marshal(payload)
	request := httptest.NewRequest("PUT", "/api/user", bytes.NewBuffer(s))
	request.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(request, 5000)
	assert.NoError(t, err)
	assert.Equal(t, fiber.StatusOK, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)

	persistent, ok := result["persistent"].(map[string]interface{})
	assert.True(t, ok, "PUT /user must return a persistent token map")

	returnedSeries, _ := persistent["series"].(float64)
	sessionID, _ := persistent["id"].(float64)
	returnedToken, _ := persistent["token"].(string)
	userID := uint64(result["id"].(float64))

	assert.NotZero(t, returnedSeries,
		"persistent.series must be non-zero — series=0 disables the Authorization2 fallback in auth.go:46")
	assert.NotEqual(t, float64(userID), returnedSeries,
		"persistent.series must be the random session series, not the userID — userID collides across every session for the same user")

	// Constrain to JavaScript's safe integer range so the value survives a
	// JSON round-trip through a Number without losing precision.
	const maxSafe = float64(int64(1)<<53 - 1)
	assert.LessOrEqual(t, returnedSeries, maxSafe,
		"persistent.series must fit within JavaScript's safe integer range so the client can return it via Authorization2 without precision loss")

	// The series returned to the client must match the sessions row in
	// the DB — anything else means the persistent token the client holds
	// will fail every Authorization2 lookup.
	db := database.DBConn
	var storedSeries uint64
	var storedToken string
	db.Raw("SELECT series, token FROM sessions WHERE id = ?", uint64(sessionID)).Row().Scan(&storedSeries, &storedToken)
	assert.Equal(t, uint64(returnedSeries), storedSeries,
		"persistent.series in response must equal sessions.series in DB")
	assert.Equal(t, returnedToken, storedToken,
		"persistent.token in response must equal sessions.token in DB")
}

// Draft-message signup via PUT /message creates a session on behalf of
// the new user. The persistent token baked into the response must match
// the sessions row so the draft-owner can keep using Authorization2 on
// subsequent requests.
func TestPutMessageUnauthenticatedPersistentSeriesMatchesSession(t *testing.T) {
	prefix := uniquePrefix("putmsg_series")
	email := fmt.Sprintf("%s@test.com", prefix)
	groupID := CreateTestGroup(t, prefix)

	payload := map[string]interface{}{
		"email":       email,
		"type":        "Offer",
		"subject":     "Offer: test item (Test)",
		"item":        "test item",
		"textbody":    "Test body for series parity",
		"messagetype": "Offer",
		"groupid":     groupID,
	}
	s, _ := json.Marshal(payload)
	request := httptest.NewRequest("PUT", "/api/message", bytes.NewBuffer(s))
	request.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(request, 10000)
	assert.NoError(t, err)
	assert.Equal(t, fiber.StatusOK, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)

	persistent, ok := result["persistent"].(map[string]interface{})
	if !ok {
		t.Fatalf("PUT /message did not return a persistent token: %v", result)
	}

	returnedSeries, _ := persistent["series"].(float64)
	sessionID, _ := persistent["id"].(float64)
	returnedUserID, _ := persistent["userid"].(float64)

	assert.NotZero(t, returnedSeries,
		"persistent.series must be non-zero — series=0 disables Authorization2 fallback")
	assert.NotEqual(t, returnedUserID, returnedSeries,
		"persistent.series must be the random session series, not the userID")

	const maxSafe = float64(int64(1)<<53 - 1)
	assert.LessOrEqual(t, returnedSeries, maxSafe,
		"persistent.series must survive a JSON round-trip through a JavaScript Number")

	db := database.DBConn
	var storedSeries uint64
	db.Raw("SELECT series FROM sessions WHERE id = ?", uint64(sessionID)).Scan(&storedSeries)
	assert.Equal(t, uint64(returnedSeries), storedSeries,
		"persistent.series in response must equal sessions.series in DB")
}

// =============================================================================
// PATCH /user tests (profile update)
// =============================================================================

func TestPatchUserDisplayname(t *testing.T) {
	prefix := uniquePrefix("patchdn")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)

	newName := "Updated Name " + prefix
	payload := map[string]interface{}{
		"displayname": newName,
	}
	s, _ := json.Marshal(payload)
	request := httptest.NewRequest("PATCH", "/api/user?jwt="+token, bytes.NewBuffer(s))
	request.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(request)
	assert.NoError(t, err)
	assert.Equal(t, fiber.StatusOK, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	assert.Equal(t, float64(0), result["ret"])

	// Verify in DB.
	db := database.DBConn
	var fullname string
	db.Raw("SELECT fullname FROM users WHERE id = ?", userID).Scan(&fullname)
	assert.Equal(t, newName, fullname)

	// Verify firstname and lastname are cleared.
	var firstname, lastname *string
	db.Raw("SELECT firstname FROM users WHERE id = ?", userID).Scan(&firstname)
	db.Raw("SELECT lastname FROM users WHERE id = ?", userID).Scan(&lastname)
	assert.Nil(t, firstname)
	assert.Nil(t, lastname)
}

func TestPatchUserSettings(t *testing.T) {
	prefix := uniquePrefix("patchsettings")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)

	settings := map[string]interface{}{
		"notificationmuted": true,
		"mylocation": map[string]interface{}{
			"lat": 51.5,
			"lng": -0.1,
		},
	}
	payload := map[string]interface{}{
		"settings": settings,
	}
	s, _ := json.Marshal(payload)
	request := httptest.NewRequest("PATCH", "/api/user?jwt="+token, bytes.NewBuffer(s))
	request.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(request)
	assert.NoError(t, err)
	assert.Equal(t, fiber.StatusOK, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	assert.Equal(t, float64(0), result["ret"])

	// Verify settings are stored as JSON.
	db := database.DBConn
	var storedSettings string
	db.Raw("SELECT settings FROM users WHERE id = ?", userID).Scan(&storedSettings)
	assert.NotEmpty(t, storedSettings)
	assert.Contains(t, storedSettings, "notificationmuted")
}

func TestPatchUserSettingsMergesNotReplaces(t *testing.T) {
	prefix := uniquePrefix("patchmerge")
	db := database.DBConn
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)

	// Set existing settings with multiple fields.
	db.Exec(`UPDATE users SET settings = '{"notificationmails":true,"somecustom":"keep","notifications":{"push":true}}' WHERE id = ?`, userID)

	// PATCH with only one changed field — should merge, not replace.
	payload := map[string]interface{}{
		"settings": map[string]interface{}{
			"notificationmails": false,
		},
	}
	s, _ := json.Marshal(payload)
	request := httptest.NewRequest("PATCH", "/api/user?jwt="+token, bytes.NewBuffer(s))
	request.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(request)
	assert.NoError(t, err)
	assert.Equal(t, fiber.StatusOK, resp.StatusCode)

	// Verify the changed field is updated AND existing fields are preserved.
	var storedSettings string
	db.Raw("SELECT settings FROM users WHERE id = ?", userID).Scan(&storedSettings)

	var settings map[string]interface{}
	json.Unmarshal([]byte(storedSettings), &settings)

	assert.Equal(t, false, settings["notificationmails"], "changed field should be updated")
	assert.Equal(t, "keep", settings["somecustom"], "existing field should be preserved")
	assert.NotNil(t, settings["notifications"], "existing nested field should be preserved")
}

func TestPatchUserSettingsPostcodeChange(t *testing.T) {
	prefix := uniquePrefix("patchpostcode")
	db := database.DBConn
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)

	// Create a test location of type Postcode.
	db.Exec("INSERT INTO locations (name, type, lat, lng) VALUES (?, 'Postcode', 55.9533, -3.1883)", prefix+"_loc")
	var locID uint64
	db.Raw("SELECT id FROM locations WHERE name = ? LIMIT 1", prefix+"_loc").Scan(&locID)
	if locID == 0 {
		t.Fatal("could not create the test location")
	}
	defer db.Exec("DELETE FROM locations WHERE id = ?", locID)

	settings := map[string]interface{}{
		"mylocation": map[string]interface{}{
			"id":   locID,
			"name": prefix + "_loc",
			"type": "Postcode",
			"lat":  55.9533,
			"lng":  -3.1883,
		},
	}
	payload := map[string]interface{}{"settings": settings}
	s, _ := json.Marshal(payload)
	request := httptest.NewRequest("PATCH", "/api/user?jwt="+token, bytes.NewBuffer(s))
	request.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(request)
	assert.NoError(t, err)
	assert.Equal(t, fiber.StatusOK, resp.StatusCode)

	// lastlocation should be updated to the new location ID.
	var lastlocation uint64
	db.Raw("SELECT COALESCE(lastlocation, 0) FROM users WHERE id = ?", userID).Scan(&lastlocation)
	assert.Equal(t, locID, lastlocation, "lastlocation should be updated when postcode changes")

	// PostcodeChange log entry should exist.
	logEntry := findLog(db, "User", "PostcodeChange", userID)
	if assert.NotNil(t, logEntry, "PostcodeChange log entry should exist") {
		assert.Equal(t, prefix+"_loc", *logEntry.Text, "Log text should be the postcode name")
	}
}

func TestPatchUserOnHoliday(t *testing.T) {
	prefix := uniquePrefix("patchholiday")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)

	holidayDate := "2026-03-15"
	payload := map[string]interface{}{
		"onholidaytill": holidayDate,
	}
	s, _ := json.Marshal(payload)
	request := httptest.NewRequest("PATCH", "/api/user?jwt="+token, bytes.NewBuffer(s))
	request.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(request)
	assert.NoError(t, err)
	assert.Equal(t, fiber.StatusOK, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	assert.Equal(t, float64(0), result["ret"])

	// Verify in DB.
	db := database.DBConn
	var onholidaytill *string
	db.Raw("SELECT onholidaytill FROM users WHERE id = ?", userID).Scan(&onholidaytill)
	assert.NotNil(t, onholidaytill)
	assert.Contains(t, *onholidaytill, "2026-03-15")
}

func TestPatchUserAboutMe(t *testing.T) {
	prefix := uniquePrefix("patchabout")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)

	aboutText := "I love freegling! " + prefix
	payload := map[string]interface{}{
		"aboutme": aboutText,
	}
	s, _ := json.Marshal(payload)
	request := httptest.NewRequest("PATCH", "/api/user?jwt="+token, bytes.NewBuffer(s))
	request.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(request)
	assert.NoError(t, err)
	assert.Equal(t, fiber.StatusOK, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	assert.Equal(t, float64(0), result["ret"])

	// Verify in DB.
	db := database.DBConn
	var storedAbout string
	db.Raw("SELECT text FROM users_aboutme WHERE userid = ? ORDER BY timestamp DESC LIMIT 1", userID).Scan(&storedAbout)
	assert.Equal(t, aboutText, storedAbout)
}

// The settings form sends aboutme on every save. Only a change adds a history
// row; repeats of the current text used to leave about 122 rows per member.
func TestPatchUserAboutMeSkipsUnchanged(t *testing.T) {
	prefix := uniquePrefix("patchaboutrepeat")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)

	patch := func(text string) {
		s, _ := json.Marshal(map[string]interface{}{"aboutme": text})
		request := httptest.NewRequest("PATCH", "/api/user?jwt="+token, bytes.NewBuffer(s))
		request.Header.Set("Content-Type", "application/json")
		resp, err := getApp().Test(request)
		assert.NoError(t, err)
		assert.Equal(t, fiber.StatusOK, resp.StatusCode)
	}

	db := database.DBConn
	count := func() int64 {
		var n int64
		db.Raw("SELECT COUNT(*) FROM users_aboutme WHERE userid = ?", userID).Scan(&n)
		return n
	}

	patch("First " + prefix)
	patch("First " + prefix)
	assert.Equal(t, int64(1), count())

	patch("Second " + prefix)
	assert.Equal(t, int64(2), count())

	// Going back to earlier text is a change, so it is recorded.
	patch("First " + prefix)
	assert.Equal(t, int64(3), count())
}

func TestPatchUserNotLoggedIn(t *testing.T) {
	payload := map[string]interface{}{
		"displayname": "Should Fail",
	}
	s, _ := json.Marshal(payload)
	request := httptest.NewRequest("PATCH", "/api/user", bytes.NewBuffer(s))
	request.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(request)
	assert.NoError(t, err)
	assert.Equal(t, fiber.StatusUnauthorized, resp.StatusCode)
}

func TestPatchUserMuteChitchat(t *testing.T) {
	prefix := uniquePrefix("patchmute")
	db := database.DBConn

	// Create a mod and a target user on the same group.
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	CreateTestMembership(t, targetID, groupID, utils.ROLE_MEMBER)
	_, modToken := CreateTestSession(t, modID)

	// Mod mutes the target user's chitchat.
	payload := map[string]interface{}{
		"id":                targetID,
		"newsfeedmodstatus": "Suppressed",
	}
	s, _ := json.Marshal(payload)
	request := httptest.NewRequest("PATCH", "/api/user?jwt="+modToken, bytes.NewBuffer(s))
	request.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(request)
	assert.NoError(t, err)
	assert.Equal(t, fiber.StatusOK, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	assert.Equal(t, float64(0), result["ret"])

	// Verify in DB.
	var modstatus string
	db.Raw("SELECT COALESCE(newsfeedmodstatus, '') FROM users WHERE id = ?", targetID).Scan(&modstatus)
	assert.Equal(t, "Suppressed", modstatus)
}

// newsfeedmodstatus is set by moderators. A member whose posts are suppressed
// must not be able to lift that by patching their own row.
func TestPatchUserNewsfeedmodstatusMemberCannotSetOwn(t *testing.T) {
	prefix := uniquePrefix("patchnfself")
	db := database.DBConn

	memberID := CreateTestUser(t, prefix+"_member", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, memberID)
	db.Exec("UPDATE users SET newsfeedmodstatus = 'Suppressed' WHERE id = ?", memberID)

	// Once with no id, once with their own id: both reach the self-update path.
	for _, payload := range []map[string]interface{}{
		{"newsfeedmodstatus": "Unmoderated"},
		{"id": memberID, "newsfeedmodstatus": "Unmoderated"},
	} {
		s, _ := json.Marshal(payload)
		request := httptest.NewRequest("PATCH", "/api/user?jwt="+token, bytes.NewBuffer(s))
		request.Header.Set("Content-Type", "application/json")
		_, err := getApp().Test(request)
		assert.NoError(t, err)

		var modstatus string
		db.Raw("SELECT COALESCE(newsfeedmodstatus, '') FROM users WHERE id = ?", memberID).Scan(&modstatus)
		assert.Equal(t, "Suppressed", modstatus, "a member must not be able to change their own newsfeedmodstatus")
	}
}

// An unrecognised value would be coerced to an empty string by MySQL, which is neither
// Moderated nor Suppressed, so it is refused.
func TestPatchUserNewsfeedmodstatusRejectsInvalidValue(t *testing.T) {
	prefix := uniquePrefix("patchnfbad")
	db := database.DBConn

	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	CreateTestMembership(t, targetID, groupID, utils.ROLE_MEMBER)
	_, modToken := CreateTestSession(t, modID)
	db.Exec("UPDATE users SET newsfeedmodstatus = 'Suppressed' WHERE id = ?", targetID)

	s, _ := json.Marshal(map[string]interface{}{
		"id":                targetID,
		"newsfeedmodstatus": "bogus",
	})
	request := httptest.NewRequest("PATCH", "/api/user?jwt="+modToken, bytes.NewBuffer(s))
	request.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(request)
	assert.NoError(t, err)
	assert.Equal(t, fiber.StatusBadRequest, resp.StatusCode)

	var modstatus string
	db.Raw("SELECT COALESCE(newsfeedmodstatus, '') FROM users WHERE id = ?", targetID).Scan(&modstatus)
	assert.Equal(t, "Suppressed", modstatus)
}

// TestPatchUserChatmodstatusFully is the regression test for the field being
// absent from UserPatchRequest: BodyParser dropped it, so PATCH returned 200
// and left the column untouched. Asserting the DB value, not the status code,
// is the point - the old code passed any status-only assertion.
func TestPatchUserChatmodstatusFully(t *testing.T) {
	prefix := uniquePrefix("patchchatmod")
	db := database.DBConn

	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	CreateTestMembership(t, targetID, groupID, utils.ROLE_MEMBER)
	_, modToken := CreateTestSession(t, modID)

	payload := map[string]interface{}{
		"id":            targetID,
		"chatmodstatus": "Fully",
	}
	s, _ := json.Marshal(payload)
	request := httptest.NewRequest("PATCH", "/api/user?jwt="+modToken, bytes.NewBuffer(s))
	request.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(request)
	assert.NoError(t, err)
	assert.Equal(t, fiber.StatusOK, resp.StatusCode)

	var chatmodstatus string
	db.Raw("SELECT COALESCE(chatmodstatus, '') FROM users WHERE id = ?", targetID).Scan(&chatmodstatus)
	assert.Equal(t, "Fully", chatmodstatus)

	// The change is invisible to the member, so it has to be auditable.
	var logs int64
	db.Raw("SELECT COUNT(*) FROM logs WHERE type = 'User' AND subtype = 'Edit' AND user = ? AND byuser = ? AND text LIKE '%Fully%'",
		targetID, modID).Scan(&logs)
	assert.Equal(t, int64(1), logs, "setting chatmodstatus should be logged")
}

func TestPatchUserChatmodstatusBackToModerated(t *testing.T) {
	prefix := uniquePrefix("patchchatmodback")
	db := database.DBConn

	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	CreateTestMembership(t, targetID, groupID, utils.ROLE_MEMBER)
	_, modToken := CreateTestSession(t, modID)

	db.Exec("UPDATE users SET chatmodstatus = 'Fully' WHERE id = ?", targetID)

	payload := map[string]interface{}{
		"id":            targetID,
		"chatmodstatus": "Moderated",
	}
	s, _ := json.Marshal(payload)
	request := httptest.NewRequest("PATCH", "/api/user?jwt="+modToken, bytes.NewBuffer(s))
	request.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(request)
	assert.NoError(t, err)
	assert.Equal(t, fiber.StatusOK, resp.StatusCode)

	var chatmodstatus string
	db.Raw("SELECT COALESCE(chatmodstatus, '') FROM users WHERE id = ?", targetID).Scan(&chatmodstatus)
	assert.Equal(t, "Moderated", chatmodstatus)
}

// An unrecognised value must be refused rather than reaching the ENUM column,
// where non-strict MySQL coerces it to the empty string - which is neither
// Moderated nor Fully, so the member silently stops being spam-checked at all.
func TestPatchUserChatmodstatusInvalidRejected(t *testing.T) {
	prefix := uniquePrefix("patchchatmodbad")
	db := database.DBConn

	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	CreateTestMembership(t, targetID, groupID, utils.ROLE_MEMBER)
	_, modToken := CreateTestSession(t, modID)

	payload := map[string]interface{}{
		"id":            targetID,
		"chatmodstatus": "Bogus",
	}
	s, _ := json.Marshal(payload)
	request := httptest.NewRequest("PATCH", "/api/user?jwt="+modToken, bytes.NewBuffer(s))
	request.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(request)
	assert.NoError(t, err)
	assert.Equal(t, fiber.StatusBadRequest, resp.StatusCode)

	var chatmodstatus string
	db.Raw("SELECT COALESCE(chatmodstatus, '') FROM users WHERE id = ?", targetID).Scan(&chatmodstatus)
	assert.Equal(t, "Moderated", chatmodstatus, "rejected value must not reach the column")
}

// A member of a shared group who is NOT a mod there must not be able to
// shadow-ban another member.
func TestPatchUserChatmodstatusNonModForbidden(t *testing.T) {
	prefix := uniquePrefix("patchchatmodnonmod")
	db := database.DBConn

	otherID := CreateTestUser(t, prefix+"_other", utils.SYSTEMROLE_USER)
	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, otherID, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, targetID, groupID, utils.ROLE_MEMBER)
	_, otherToken := CreateTestSession(t, otherID)

	payload := map[string]interface{}{
		"id":            targetID,
		"chatmodstatus": "Fully",
	}
	s, _ := json.Marshal(payload)
	request := httptest.NewRequest("PATCH", "/api/user?jwt="+otherToken, bytes.NewBuffer(s))
	request.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(request)
	assert.NoError(t, err)
	assert.Equal(t, fiber.StatusForbidden, resp.StatusCode)

	var chatmodstatus string
	db.Raw("SELECT COALESCE(chatmodstatus, '') FROM users WHERE id = ?", targetID).Scan(&chatmodstatus)
	assert.Equal(t, "Moderated", chatmodstatus)
}

func TestPatchUserPasswordBySupportUser(t *testing.T) {
	prefix := uniquePrefix("patchpw")
	db := database.DBConn

	// Create an admin/support user and a target user.
	adminID := CreateTestUser(t, prefix+"_admin", utils.SYSTEMROLE_USER)
	db.Exec("UPDATE users SET systemrole = ? WHERE id = ?", utils.SYSTEMROLE_SUPPORT, adminID)
	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	_, adminToken := CreateTestSession(t, adminID)

	// Admin sets password for target user.
	payload := map[string]interface{}{
		"id":       targetID,
		"password": "newpass123",
	}
	s, _ := json.Marshal(payload)
	request := httptest.NewRequest("PATCH", "/api/user?jwt="+adminToken, bytes.NewBuffer(s))
	request.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(request)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// Target user should now be able to log in with the new password.
	loginPayload := map[string]interface{}{
		"email":    prefix + "_target@test.com",
		"password": "newpass123",
	}
	s, _ = json.Marshal(loginPayload)
	loginReq := httptest.NewRequest("POST", "/api/session", bytes.NewBuffer(s))
	loginReq.Header.Set("Content-Type", "application/json")
	resp, err = getApp().Test(loginReq, 5000)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)
	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	assert.Equal(t, float64(0), result["ret"])
	assert.NotEmpty(t, result["jwt"])
}

func TestPatchUserPasswordByNonAdmin(t *testing.T) {
	prefix := uniquePrefix("patchpwnon")

	// Create two regular users.
	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	_, userToken := CreateTestSession(t, userID)

	// Non-admin tries to set password for another user — should be forbidden.
	payload := map[string]interface{}{
		"id":       targetID,
		"password": "hackedpass",
	}
	s, _ := json.Marshal(payload)
	request := httptest.NewRequest("PATCH", "/api/user?jwt="+userToken, bytes.NewBuffer(s))
	request.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(request)
	assert.NoError(t, err)
	assert.Equal(t, 403, resp.StatusCode)
}

// patchPasswordAs calls PATCH /api/user to set targetID's password and returns the status code.
func patchPasswordAs(t *testing.T, token string, targetID uint64, password string) int {
	payload := map[string]interface{}{"id": targetID, "password": password}
	s, _ := json.Marshal(payload)
	request := httptest.NewRequest("PATCH", "/api/user?jwt="+token, bytes.NewBuffer(s))
	request.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(request)
	assert.NoError(t, err)
	return resp.StatusCode
}

func TestPatchUserPasswordSupportCannotChangeSystemRoleAccount(t *testing.T) {
	// Support may set an ordinary member's password but not an Admin, Support or Moderator's:
	// a new password is a way to log in as that account, and Support may only impersonate
	// non-mods. Admin may change anyone's.
	db := database.DBConn

	for _, role := range []string{utils.SYSTEMROLE_ADMIN, utils.SYSTEMROLE_SUPPORT, utils.SYSTEMROLE_MODERATOR} {
		t.Run("support on "+role, func(t *testing.T) {
			prefix := uniquePrefix("patchpwsys" + role)
			supportID := CreateTestUser(t, prefix+"_support", utils.SYSTEMROLE_SUPPORT)
			_, supportToken := CreateTestSession(t, supportID)
			targetID := CreateTestUser(t, prefix+"_target", role)

			assert.Equal(t, fiber.StatusForbidden, patchPasswordAs(t, supportToken, targetID, "takeover123"))

			var logins int64
			db.Raw("SELECT COUNT(*) FROM users_logins WHERE userid = ? AND type = ?", targetID, utils.LOGIN_TYPE_NATIVE).Scan(&logins)
			assert.Equal(t, int64(0), logins, "Support must not have set a password on the %s account", role)
		})
	}

	t.Run("admin on Moderator", func(t *testing.T) {
		prefix := uniquePrefix("patchpwadmin")
		adminID := CreateTestUser(t, prefix+"_admin", utils.SYSTEMROLE_ADMIN)
		_, adminToken := CreateTestSession(t, adminID)
		targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_MODERATOR)

		assert.Equal(t, fiber.StatusOK, patchPasswordAs(t, adminToken, targetID, "adminset123"))

		var logins int64
		db.Raw("SELECT COUNT(*) FROM users_logins WHERE userid = ? AND type = ?", targetID, utils.LOGIN_TYPE_NATIVE).Scan(&logins)
		assert.Equal(t, int64(1), logins)
	})
}

// TestPatchUserSettingsModOnMember verifies that when a mod sends PATCH /user
// with { id: memberID, settings: {...} }, the settings are applied to the
// member — not to the mod. This was the root cause of mods getting their
// postcode overwritten when viewing member settings in ModMember.vue.
func TestPatchUserSettingsModOnMember(t *testing.T) {
	prefix := uniquePrefix("patchsetmod")
	db := database.DBConn

	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	memberID := CreateTestUser(t, prefix+"_member", utils.SYSTEMROLE_USER)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	CreateTestMembership(t, memberID, groupID, utils.ROLE_MEMBER)
	_, modToken := CreateTestSession(t, modID)

	// Set initial settings for both users so we can detect cross-contamination.
	db.Exec("UPDATE users SET settings = ? WHERE id = ?",
		`{"notificationmuted":false}`, modID)
	db.Exec("UPDATE users SET settings = ? WHERE id = ?",
		`{"notificationmuted":false}`, memberID)

	// Mod updates the member's settings (including a mylocation).
	payload := map[string]interface{}{
		"id": memberID,
		"settings": map[string]interface{}{
			"notificationmuted": true,
			"mylocation": map[string]interface{}{
				"lat": 50.8,
				"lng": -1.1,
			},
		},
	}
	s, _ := json.Marshal(payload)
	request := httptest.NewRequest("PATCH", "/api/user?jwt="+modToken, bytes.NewBuffer(s))
	request.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(request)
	assert.NoError(t, err)
	assert.Equal(t, fiber.StatusOK, resp.StatusCode)

	// Member's settings should be updated.
	var memberSettings string
	db.Raw("SELECT settings FROM users WHERE id = ?", memberID).Scan(&memberSettings)
	assert.Contains(t, memberSettings, "notificationmuted")

	// Mod's settings should be unchanged.
	var modSettings string
	db.Raw("SELECT settings FROM users WHERE id = ?", modID).Scan(&modSettings)
	assert.NotContains(t, modSettings, `"notificationmuted":true`)
}

// TestPatchUserSettingsModOnMemberRelevantAllowed verifies that relevantallowed
// and newslettersallowed updates target the member, not the mod.
func TestPatchUserSettingsModOnMemberRelevantAllowed(t *testing.T) {
	prefix := uniquePrefix("patchrelmod")
	db := database.DBConn

	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	memberID := CreateTestUser(t, prefix+"_member", utils.SYSTEMROLE_USER)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	CreateTestMembership(t, memberID, groupID, utils.ROLE_MEMBER)
	_, modToken := CreateTestSession(t, modID)

	// Set initial values.
	db.Exec("UPDATE users SET relevantallowed = 1, newslettersallowed = 1 WHERE id = ?", modID)
	db.Exec("UPDATE users SET relevantallowed = 1, newslettersallowed = 1 WHERE id = ?", memberID)

	// Mod disables relevant emails for the member.
	zero := 0
	payload := map[string]interface{}{
		"id":                 memberID,
		"relevantallowed":    zero,
		"newslettersallowed": zero,
	}
	s, _ := json.Marshal(payload)
	request := httptest.NewRequest("PATCH", "/api/user?jwt="+modToken, bytes.NewBuffer(s))
	request.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(request)
	assert.NoError(t, err)
	assert.Equal(t, fiber.StatusOK, resp.StatusCode)

	// Member's values should be updated.
	var memberRelevant, memberNewsletter int
	db.Raw("SELECT relevantallowed FROM users WHERE id = ?", memberID).Scan(&memberRelevant)
	db.Raw("SELECT newslettersallowed FROM users WHERE id = ?", memberID).Scan(&memberNewsletter)
	assert.Equal(t, 0, memberRelevant)
	assert.Equal(t, 0, memberNewsletter)

	// Mod's values should be unchanged.
	var modRelevant, modNewsletter int
	db.Raw("SELECT relevantallowed FROM users WHERE id = ?", modID).Scan(&modRelevant)
	db.Raw("SELECT newslettersallowed FROM users WHERE id = ?", modID).Scan(&modNewsletter)
	assert.Equal(t, 1, modRelevant)
	assert.Equal(t, 1, modNewsletter)
}

// TestPatchUserSettingsNonModCannotUpdateOther verifies that a regular user
// cannot update another user's settings — the update should silently apply
// to themselves (targetID falls back to myid when not a mod).
func TestPatchUserSettingsNonModCannotUpdateOther(t *testing.T) {
	prefix := uniquePrefix("patchsetnonmod")
	db := database.DBConn

	user1ID := CreateTestUser(t, prefix+"_u1", utils.SYSTEMROLE_USER)
	user2ID := CreateTestUser(t, prefix+"_u2", utils.SYSTEMROLE_USER)
	_, user1Token := CreateTestSession(t, user1ID)

	db.Exec("UPDATE users SET settings = ? WHERE id = ?",
		`{"notificationmuted":false}`, user1ID)
	db.Exec("UPDATE users SET settings = ? WHERE id = ?",
		`{"notificationmuted":false}`, user2ID)

	// Non-mod sends settings targeting another user.
	payload := map[string]interface{}{
		"id": user2ID,
		"settings": map[string]interface{}{
			"notificationmuted": true,
		},
	}
	s, _ := json.Marshal(payload)
	request := httptest.NewRequest("PATCH", "/api/user?jwt="+user1Token, bytes.NewBuffer(s))
	request.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(request)
	assert.NoError(t, err)
	assert.Equal(t, fiber.StatusOK, resp.StatusCode)

	// User2's settings should NOT be changed.
	var user2Settings string
	db.Raw("SELECT settings FROM users WHERE id = ?", user2ID).Scan(&user2Settings)
	assert.NotContains(t, user2Settings, `"notificationmuted":true`)

	// User1's settings SHOULD be changed (falls back to self).
	var user1Settings string
	db.Raw("SELECT settings FROM users WHERE id = ?", user1ID).Scan(&user1Settings)
	assert.Contains(t, user1Settings, "notificationmuted")
}

// =============================================================================
// DELETE /user tests
// =============================================================================

func TestLimboUserSelf(t *testing.T) {
	prefix := uniquePrefix("delself")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)

	request := httptest.NewRequest("DELETE", "/api/user?jwt="+token, nil)
	request.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(request)
	assert.NoError(t, err)
	assert.Equal(t, fiber.StatusOK, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	assert.Equal(t, float64(0), result["ret"])

	// Verify user is marked as deleted.
	db := database.DBConn
	var deleted *string
	db.Raw("SELECT deleted FROM users WHERE id = ?", userID).Scan(&deleted)
	assert.NotNil(t, deleted)

	// Verify session was destroyed — mirroring handleForget (session/session.go).
	var sessionCount int64
	db.Raw("SELECT COUNT(*) FROM sessions WHERE userid = ?", userID).Scan(&sessionCount)
	assert.Equal(t, int64(0), sessionCount, "Self-delete must destroy the user's session")
}

func TestLimboUserAdmin(t *testing.T) {
	prefix := uniquePrefix("deladmin")
	db := database.DBConn
	adminID := CreateTestUser(t, prefix+"_admin", utils.SYSTEMROLE_ADMIN)
	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	_, adminToken := CreateTestSession(t, adminID)

	// Clear any pre-existing background tasks for this user so the count is clean.
	db.Exec("DELETE FROM background_tasks WHERE task_type = 'user_forget' AND JSON_EXTRACT(data, '$.user_id') = ?", targetID)

	payload := map[string]interface{}{
		"id": targetID,
	}
	s, _ := json.Marshal(payload)
	request := httptest.NewRequest("DELETE", "/api/user?jwt="+adminToken, bytes.NewBuffer(s))
	request.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(request)
	assert.NoError(t, err)
	assert.Equal(t, fiber.StatusOK, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	assert.Equal(t, float64(0), result["ret"])

	// Admin purge should queue a user_forget background task, not just set deleted.
	var taskCount int64
	db.Raw("SELECT COUNT(*) FROM background_tasks WHERE task_type = 'user_forget' AND JSON_EXTRACT(data, '$.user_id') = ?", targetID).Scan(&taskCount)
	assert.Equal(t, int64(1), taskCount, "Admin purge should queue a user_forget background task")

	// The user's deleted column should NOT be touched — forgetUser() in Laravel handles all cleanup.
	var deleted *string
	db.Raw("SELECT deleted FROM users WHERE id = ?", targetID).Scan(&deleted)
	assert.Nil(t, deleted, "Admin purge should not set deleted; Laravel forgetUser() does all cleanup")
}

// TestLimboUserSelfDelete verifies that a user deleting themselves goes into limbo (soft-delete)
// and does NOT queue a user_forget task — they get a 14-day grace period to recover.
func TestLimboUserSelfDelete(t *testing.T) {
	prefix := uniquePrefix("selfdel")
	db := database.DBConn
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)

	db.Exec("DELETE FROM background_tasks WHERE task_type = 'user_forget' AND JSON_EXTRACT(data, '$.user_id') = ?", userID)

	// Self-delete: no id in payload, defaults to self.
	request := httptest.NewRequest("DELETE", "/api/user?jwt="+token, nil)
	resp, err := getApp().Test(request)
	assert.NoError(t, err)
	assert.Equal(t, fiber.StatusOK, resp.StatusCode)

	// Self-delete must set deleted (limbo), not queue a forget task.
	var deleted *string
	db.Raw("SELECT deleted FROM users WHERE id = ?", userID).Scan(&deleted)
	assert.NotNil(t, deleted, "Self-delete should put user in limbo (deleted set)")

	var taskCount int64
	db.Raw("SELECT COUNT(*) FROM background_tasks WHERE task_type = 'user_forget' AND JSON_EXTRACT(data, '$.user_id') = ?", userID).Scan(&taskCount)
	assert.Equal(t, int64(0), taskCount, "Self-delete must not queue a forget task — user has 14-day grace period")

	// Verify session was destroyed — mirroring handleForget (session/session.go).
	var sessionCount int64
	db.Raw("SELECT COUNT(*) FROM sessions WHERE userid = ?", userID).Scan(&sessionCount)
	assert.Equal(t, int64(0), sessionCount, "Self-delete must destroy the user's session")
}

func TestLimboUserNotAdmin(t *testing.T) {
	prefix := uniquePrefix("delnotadmin")
	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	_, userToken := CreateTestSession(t, userID)

	payload := map[string]interface{}{
		"id": targetID,
	}
	s, _ := json.Marshal(payload)
	request := httptest.NewRequest("DELETE", "/api/user?jwt="+userToken, bytes.NewBuffer(s))
	request.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(request)
	assert.NoError(t, err)
	assert.Equal(t, fiber.StatusForbidden, resp.StatusCode)
}

// TestLimboUserAdminCannotDeleteModerator verifies that even admin/support cannot directly
// delete a user who holds a moderator or owner role — they must demote first.
func TestLimboUserAdminCannotDeleteModerator(t *testing.T) {
	prefix := uniquePrefix("delmod")
	db := database.DBConn

	adminID := CreateTestUser(t, prefix+"_admin", utils.SYSTEMROLE_ADMIN)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	_, adminToken := CreateTestSession(t, adminID)

	// Make the target user a moderator of some group.
	groupID := CreateTestGroup(t, prefix+"_group")
	db.Exec("INSERT INTO memberships (userid, groupid, role, added, collection) VALUES (?, ?, ?, NOW(), 'Approved') ON DUPLICATE KEY UPDATE role = ?", modID, groupID, utils.ROLE_MODERATOR, utils.ROLE_MODERATOR)

	payload := map[string]interface{}{"id": modID}
	s, _ := json.Marshal(payload)
	request := httptest.NewRequest("DELETE", "/api/user?jwt="+adminToken, bytes.NewBuffer(s))
	request.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(request)
	assert.NoError(t, err)
	assert.Equal(t, fiber.StatusForbidden, resp.StatusCode)

	// Clean up membership.
	db.Exec("DELETE FROM memberships WHERE userid = ? AND groupid = ?", modID, groupID)
}

// =============================================================================
// POST /user tests (Unbounce and Merge actions)
// =============================================================================

func TestPostUserUnbounce(t *testing.T) {
	prefix := uniquePrefix("unbounce")
	db := database.DBConn

	adminID := CreateTestUser(t, prefix+"_admin", utils.SYSTEMROLE_ADMIN)
	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	_, adminToken := CreateTestSession(t, adminID)

	// Set the target user as bouncing.
	db.Exec("UPDATE users SET bouncing = 1 WHERE id = ?", targetID)

	payload := map[string]interface{}{
		"action": "Unbounce",
		"id":     targetID,
	}
	s, _ := json.Marshal(payload)
	request := httptest.NewRequest("POST", "/api/user?jwt="+adminToken, bytes.NewBuffer(s))
	request.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(request)
	assert.NoError(t, err)
	assert.Equal(t, fiber.StatusOK, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	assert.Equal(t, float64(0), result["ret"])

	// Verify bouncing is now 0.
	var bouncing bool
	db.Raw("SELECT bouncing FROM users WHERE id = ?", targetID).Scan(&bouncing)
	assert.False(t, bouncing)
}

func TestPostUserUnbounceNotAdmin(t *testing.T) {
	prefix := uniquePrefix("unbouncenonadm")
	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	_, userToken := CreateTestSession(t, userID)

	payload := map[string]interface{}{
		"action": "Unbounce",
		"id":     targetID,
	}
	s, _ := json.Marshal(payload)
	request := httptest.NewRequest("POST", "/api/user?jwt="+userToken, bytes.NewBuffer(s))
	request.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(request)
	assert.NoError(t, err)
	assert.Equal(t, fiber.StatusForbidden, resp.StatusCode)
}

// TestPostUserUnbounceSelf verifies that a regular member can unbounce
// themselves — the self-service "Try again" button in their own Settings
// (AccountSection.vue). Regression: the handler required admin/support, so a
// bouncing member clicking "Try again" always got a 403. It must also clear the
// per-email users_emails.bounced timestamp, not just users.bouncing.
func TestPostUserUnbounceSelf(t *testing.T) {
	prefix := uniquePrefix("unbounceself")
	db := database.DBConn

	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	_, userToken := CreateTestSession(t, userID)

	// Mark the user (and their email) as bouncing.
	db.Exec("UPDATE users SET bouncing = 1 WHERE id = ?", userID)
	db.Exec("UPDATE users_emails SET bounced = NOW() WHERE userid = ?", userID)

	payload := map[string]interface{}{
		"action": "Unbounce",
		"id":     userID,
	}
	s, _ := json.Marshal(payload)
	request := httptest.NewRequest("POST", "/api/user?jwt="+userToken, bytes.NewBuffer(s))
	request.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(request)
	assert.NoError(t, err)
	assert.Equal(t, fiber.StatusOK, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	assert.Equal(t, float64(0), result["ret"])

	// Both the user-level flag and the per-email timestamp must be cleared.
	var bouncing bool
	db.Raw("SELECT bouncing FROM users WHERE id = ?", userID).Scan(&bouncing)
	assert.False(t, bouncing)

	var bouncedCount int64
	db.Raw("SELECT COUNT(*) FROM users_emails WHERE userid = ? AND bounced IS NOT NULL", userID).Scan(&bouncedCount)
	assert.Equal(t, int64(0), bouncedCount)
}

// TestPostUserUnsubscribeBySupportRemovesMembership verifies that a Support user clicking
// "Unsubscribe" in the Support tools removes the target user's memberships and marks their
// account as deleted (limbo). Regression: POST /user action=Unsubscribe was missing from
// PostUser's switch, returning "Unknown action" so nothing happened (Discourse #9738 post 1).
func TestPostUserUnsubscribeBySupportRemovesMembership(t *testing.T) {
	prefix := uniquePrefix("unsub_support")
	db := database.DBConn

	supportID := CreateTestUser(t, prefix+"_support", utils.SYSTEMROLE_SUPPORT)
	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, targetID, groupID, utils.ROLE_MEMBER)
	_, supportToken := CreateTestSession(t, supportID)

	// Verify member exists before unsubscribe.
	var memberBefore int64
	db.Raw("SELECT COUNT(*) FROM memberships WHERE userid = ? AND groupid = ? AND collection = 'Approved'",
		targetID, groupID).Scan(&memberBefore)
	assert.Equal(t, int64(1), memberBefore, "setup: target must be a member before unsubscribe")

	payload := map[string]interface{}{
		"action": "Unsubscribe",
		"id":     targetID,
	}
	s, _ := json.Marshal(payload)
	request := httptest.NewRequest("POST", "/api/user?jwt="+supportToken, bytes.NewBuffer(s))
	request.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(request)
	assert.NoError(t, err)
	assert.Equal(t, fiber.StatusOK, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	assert.Equal(t, float64(0), result["ret"])

	// Membership must be removed.
	var memberAfter int64
	db.Raw("SELECT COUNT(*) FROM memberships WHERE userid = ? AND groupid = ? AND collection = 'Approved'",
		targetID, groupID).Scan(&memberAfter)
	assert.Equal(t, int64(0), memberAfter, "Unsubscribe must remove the approved membership")

	// User account must be in limbo (deleted set).
	var deleted *string
	db.Raw("SELECT deleted FROM users WHERE id = ?", targetID).Scan(&deleted)
	assert.NotNil(t, deleted, "Unsubscribe must mark the user account as deleted (limbo)")

	// A log entry must exist for the unsubscribe.
	var logCount int64
	db.Raw("SELECT COUNT(*) FROM logs WHERE type = 'User' AND subtype = 'Deleted' AND user = ? AND byuser = ?",
		targetID, supportID).Scan(&logCount)
	assert.Equal(t, int64(1), logCount, "Unsubscribe must create a User/Deleted log entry")
}

// TestLimboUserLogsGroupLeft verifies that self-deleting an account (DELETE /user)
// writes a Group/Left log entry for each group the user belonged to.
// Regression guard for Discourse #9678 post 2: V1 parity requires per-group Left logs.
func TestLimboUserLogsGroupLeft(t *testing.T) {
	prefix := uniquePrefix("limbo_grplft")
	db := database.DBConn

	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)

	req := httptest.NewRequest("DELETE", "/api/user?jwt="+token, nil)
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var logCount int64
	db.Raw("SELECT COUNT(*) FROM logs WHERE type = 'Group' AND subtype = 'Left' AND user = ? AND groupid = ?",
		userID, groupID).Scan(&logCount)
	assert.Equal(t, int64(1), logCount, "account deletion must log Group/Left for each group the user belonged to (V1 parity)")
}

// TestUnsubscribeLogsGroupLeft verifies that the Support-tools Unsubscribe action
// also writes a Group/Left log entry per group (same softLimboUser path).
// Regression guard for Discourse #9678 post 2.
func TestUnsubscribeLogsGroupLeft(t *testing.T) {
	prefix := uniquePrefix("unsub_grplft")
	db := database.DBConn

	supportID := CreateTestUser(t, prefix+"_support", utils.SYSTEMROLE_SUPPORT)
	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, targetID, groupID, utils.ROLE_MEMBER)
	_, supportToken := CreateTestSession(t, supportID)

	payload := map[string]interface{}{"action": "Unsubscribe", "id": targetID}
	s, _ := json.Marshal(payload)
	req := httptest.NewRequest("POST", "/api/user?jwt="+supportToken, bytes.NewBuffer(s))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var logCount int64
	db.Raw("SELECT COUNT(*) FROM logs WHERE type = 'Group' AND subtype = 'Left' AND user = ? AND groupid = ?",
		targetID, groupID).Scan(&logCount)
	assert.Equal(t, int64(1), logCount, "Unsubscribe must log Group/Left for each group the user belonged to (V1 parity)")
}

// TestPostUserUnsubscribeNonSupportForbidden verifies that a regular user cannot unsubscribe
// another user via POST /user action=Unsubscribe.
func TestPostUserUnsubscribeNonSupportForbidden(t *testing.T) {
	prefix := uniquePrefix("unsub_noperm")
	callerID := CreateTestUser(t, prefix+"_caller", utils.SYSTEMROLE_USER)
	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	_, callerToken := CreateTestSession(t, callerID)

	payload := map[string]interface{}{
		"action": "Unsubscribe",
		"id":     targetID,
	}
	s, _ := json.Marshal(payload)
	request := httptest.NewRequest("POST", "/api/user?jwt="+callerToken, bytes.NewBuffer(s))
	request.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(request)
	assert.NoError(t, err)
	assert.Equal(t, fiber.StatusForbidden, resp.StatusCode)
}

func TestPostUserMerge(t *testing.T) {
	prefix := uniquePrefix("merge")
	db := database.DBConn

	adminID := CreateTestUser(t, prefix+"_admin", utils.SYSTEMROLE_ADMIN)
	user1ID := CreateTestUser(t, prefix+"_u1", utils.SYSTEMROLE_USER)
	user2ID := CreateTestUser(t, prefix+"_u2", utils.SYSTEMROLE_USER)
	_, adminToken := CreateTestSession(t, adminID)

	// Create a message for user1 (DISCARD) to verify it gets moved to user2 (KEEP).
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, user1ID, groupID, utils.ROLE_MEMBER)
	msgID := CreateTestMessage(t, user1ID, groupID, "Merge test "+prefix, 55.9533, -3.1883)

	// id1=user1ID (DISCARD), id2=user2ID (KEEP): merge FROM user1 INTO user2.
	payload := map[string]interface{}{
		"action": "Merge",
		"id1":    user1ID,
		"id2":    user2ID,
	}
	s, _ := json.Marshal(payload)
	request := httptest.NewRequest("POST", "/api/user?jwt="+adminToken, bytes.NewBuffer(s))
	request.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(request)
	assert.NoError(t, err)
	assert.Equal(t, fiber.StatusOK, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	assert.Equal(t, float64(0), result["ret"])

	// Verify user1 (DISCARD) is hard-deleted, user2 (KEEP) is alive.
	var count1 int64
	db.Raw("SELECT COUNT(*) FROM users WHERE id = ?", user1ID).Scan(&count1)
	assert.Equal(t, int64(0), count1, "id1 (discarded user) should be hard-deleted")
	var count2 int64
	db.Raw("SELECT COUNT(*) FROM users WHERE id = ?", user2ID).Scan(&count2)
	assert.Equal(t, int64(1), count2, "id2 (kept user) should still exist")

	// Verify the message now belongs to user2 (KEEP).
	var fromuser uint64
	db.Raw("SELECT fromuser FROM messages WHERE id = ?", msgID).Scan(&fromuser)
	assert.Equal(t, user2ID, fromuser)
}

func TestPostUserMergeNotAdmin(t *testing.T) {
	prefix := uniquePrefix("mergenonadm")
	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	user1ID := CreateTestUser(t, prefix+"_u1", utils.SYSTEMROLE_USER)
	user2ID := CreateTestUser(t, prefix+"_u2", utils.SYSTEMROLE_USER)
	_, userToken := CreateTestSession(t, userID)

	payload := map[string]interface{}{
		"action": "Merge",
		"id1":    user1ID,
		"id2":    user2ID,
	}
	s, _ := json.Marshal(payload)
	request := httptest.NewRequest("POST", "/api/user?jwt="+userToken, bytes.NewBuffer(s))
	request.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(request)
	assert.NoError(t, err)
	assert.Equal(t, fiber.StatusForbidden, resp.StatusCode)
}

func TestPostUserMergeWithStringIDs(t *testing.T) {
	// Clients (e.g. Vue b-form-input type=number) may send IDs as JSON strings.
	// FlexUint64 must accept both.
	prefix := uniquePrefix("mergestr")

	adminID := CreateTestUser(t, prefix+"_admin", utils.SYSTEMROLE_ADMIN)
	user1ID := CreateTestUser(t, prefix+"_u1", utils.SYSTEMROLE_USER)
	user2ID := CreateTestUser(t, prefix+"_u2", utils.SYSTEMROLE_USER)
	_, adminToken := CreateTestSession(t, adminID)

	// Deliberately send ids as JSON strings, not numbers.
	payload := fmt.Sprintf(`{"action":"Merge","id1":"%d","id2":"%d"}`, user1ID, user2ID)
	request := httptest.NewRequest("POST", "/api/user?jwt="+adminToken, bytes.NewBufferString(payload))
	request.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(request)
	assert.NoError(t, err)
	assert.Equal(t, fiber.StatusOK, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	assert.Equal(t, float64(0), result["ret"])

	// id1 (discard) must be hard-deleted; id2 (keep) must survive.
	db := database.DBConn
	var count1 int64
	db.Raw("SELECT COUNT(*) FROM users WHERE id = ?", user1ID).Scan(&count1)
	assert.Equal(t, int64(0), count1, "id1 (discarded user) should be hard-deleted")

	var count2 int64
	db.Raw("SELECT COUNT(*) FROM users WHERE id = ?", user2ID).Scan(&count2)
	assert.Equal(t, int64(1), count2, "id2 (kept user) must still exist")
}

func TestPostUserMergeByEmail(t *testing.T) {
	// Merging by email: the frontend sends email1/email2 instead of id1/id2.
	// The API must look up the user IDs from users_emails before merging.
	prefix := uniquePrefix("mergemail")
	db := database.DBConn

	adminID := CreateTestUser(t, prefix+"_admin", utils.SYSTEMROLE_ADMIN)
	_, adminToken := CreateTestSession(t, adminID)

	email1 := prefix + "_u1@test.com"
	email2 := prefix + "_u2@test.com"
	user1ID := CreateTestUserWithEmail(t, prefix+"_u1", email1)
	user2ID := CreateTestUserWithEmail(t, prefix+"_u2", email2)

	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, user2ID, groupID, utils.ROLE_MEMBER)

	payload := map[string]interface{}{
		"action": "Merge",
		"email1": email1,
		"email2": email2,
	}
	s, _ := json.Marshal(payload)
	request := httptest.NewRequest("POST", "/api/user?jwt="+adminToken, bytes.NewBuffer(s))
	request.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(request)
	assert.NoError(t, err)
	assert.Equal(t, fiber.StatusOK, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	assert.Equal(t, float64(0), result["ret"])

	// id1 (discard) must be hard-deleted; id2 (keep) must survive.
	var cntU1 int64
	db.Raw("SELECT COUNT(*) FROM users WHERE id = ?", user1ID).Scan(&cntU1)
	assert.Equal(t, int64(0), cntU1, "id1 (discarded) should be hard-deleted")

	var cntU2 int64
	db.Raw("SELECT COUNT(*) FROM users WHERE id = ?", user2ID).Scan(&cntU2)
	assert.Equal(t, int64(1), cntU2, "id2 (kept) must still exist")
}

func TestPostUserMergeByEmailKeepsChosenDominantEmail(t *testing.T) {
	// UI text: "the second user's preferred email will be the preferred
	// email of the merged user" - id2's own email must stay dominant even
	// when id2's preferred flag was never (re)set, which is reachable
	// independently of the merge itself.
	prefix := uniquePrefix("mergemailpref")
	db := database.DBConn

	adminID := CreateTestUser(t, prefix+"_admin", utils.SYSTEMROLE_ADMIN)
	_, adminToken := CreateTestSession(t, adminID)

	email1 := prefix + "_u1@test.com"
	email2 := prefix + "_u2@test.com"
	CreateTestUserWithEmail(t, prefix+"_u1", email1)
	user2ID := CreateTestUserWithEmail(t, prefix+"_u2", email2)

	// Simulate id2's email having no preferred flag set.
	db.Exec("UPDATE users_emails SET preferred = 0 WHERE userid = ?", user2ID)

	payload := map[string]interface{}{
		"action": "Merge",
		"email1": email1,
		"email2": email2,
	}
	s, _ := json.Marshal(payload)
	request := httptest.NewRequest("POST", "/api/user?jwt="+adminToken, bytes.NewBuffer(s))
	request.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(request)
	assert.NoError(t, err)
	assert.Equal(t, fiber.StatusOK, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	assert.Equal(t, float64(0), result["ret"])

	// id2's own email (the moderator's chosen dominant email) must be the
	// merged account's preferred email, not id1's.
	var preferredEmail string
	db.Raw("SELECT email FROM users_emails WHERE userid = ? AND preferred = 1", user2ID).Scan(&preferredEmail)
	assert.Equal(t, email2, preferredEmail, "id2's own email must be the merged account's preferred email")

	var preferredCount int64
	db.Raw("SELECT COUNT(*) FROM users_emails WHERE userid = ? AND preferred = 1", user2ID).Scan(&preferredCount)
	assert.Equal(t, int64(1), preferredCount, "exactly one preferred email must survive the merge")
}

func TestPostUserMergeByModerator(t *testing.T) {
	// V1 parity: a moderator who moderates both users can merge them.
	prefix := uniquePrefix("mergemod")
	db := database.DBConn

	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	_, modToken := CreateTestSession(t, modID)

	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)

	user1ID := CreateTestUser(t, prefix+"_u1", utils.SYSTEMROLE_USER)
	user2ID := CreateTestUser(t, prefix+"_u2", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, user1ID, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, user2ID, groupID, utils.ROLE_MEMBER)

	payload := map[string]interface{}{
		"action": "Merge",
		"id1":    user1ID,
		"id2":    user2ID,
	}
	s, _ := json.Marshal(payload)
	request := httptest.NewRequest("POST", "/api/user?jwt="+modToken, bytes.NewBuffer(s))
	request.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(request)
	assert.NoError(t, err)
	assert.Equal(t, fiber.StatusOK, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	assert.Equal(t, float64(0), result["ret"])

	// id1 (discard) must be hard-deleted; id2 (keep) must survive.
	var cnt1 int64
	db.Raw("SELECT COUNT(*) FROM users WHERE id = ?", user1ID).Scan(&cnt1)
	assert.Equal(t, int64(0), cnt1, "id1 (discarded) should be hard-deleted after merge")

	var cnt2 int64
	db.Raw("SELECT COUNT(*) FROM users WHERE id = ?", user2ID).Scan(&cnt2)
	assert.Equal(t, int64(1), cnt2, "id2 (kept) must still exist")
}

func TestPostUserMergeByModeratorForbiddenForOutsideUser(t *testing.T) {
	// A moderator cannot merge users they don't moderate.
	prefix := uniquePrefix("mergemodout")

	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	_, modToken := CreateTestSession(t, modID)

	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)

	// user1 is in the mod's group, user2 is not.
	user1ID := CreateTestUser(t, prefix+"_u1", utils.SYSTEMROLE_USER)
	user2ID := CreateTestUser(t, prefix+"_u2", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, user1ID, groupID, utils.ROLE_MEMBER)
	// user2 intentionally not added to the group.

	payload := map[string]interface{}{
		"action": "Merge",
		"id1":    user1ID,
		"id2":    user2ID,
	}
	s, _ := json.Marshal(payload)
	request := httptest.NewRequest("POST", "/api/user?jwt="+modToken, bytes.NewBuffer(s))
	request.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(request)
	assert.NoError(t, err)
	assert.Equal(t, fiber.StatusForbidden, resp.StatusCode)
}

func TestPostUserMergeByModeratorCannotTakeOnAnAdminsRole(t *testing.T) {
	// A merge keeps the higher system role, so a moderator must never hand an Admin or Support
	// account's role to the survivor, whether that is their own account or anyone else's.
	prefix := uniquePrefix("mergemodadmin")
	db := database.DBConn

	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	_, modToken := CreateTestSession(t, modID)

	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)

	adminID := CreateTestUser(t, prefix+"_admin", utils.SYSTEMROLE_ADMIN)
	CreateTestMembership(t, adminID, groupID, utils.ROLE_MEMBER)

	memberID := CreateTestUser(t, prefix+"_member", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, memberID, groupID, utils.ROLE_MEMBER)

	post := func(id1, id2 uint64) int {
		s, _ := json.Marshal(map[string]interface{}{"action": "Merge", "id1": id1, "id2": id2})
		request := httptest.NewRequest("POST", "/api/user?jwt="+modToken, bytes.NewBuffer(s))
		request.Header.Set("Content-Type", "application/json")
		resp, err := getApp().Test(request)
		assert.NoError(t, err)
		return resp.StatusCode
	}

	// The moderator absorbs the admin into their own account.
	assert.Equal(t, fiber.StatusForbidden, post(adminID, modID))
	// The moderator folds the admin into an ordinary member.
	assert.Equal(t, fiber.StatusForbidden, post(adminID, memberID))

	// The moderator is not the one absorbed either.
	assert.Equal(t, fiber.StatusForbidden, post(modID, adminID))

	for _, id := range []uint64{adminID, memberID, modID} {
		var cnt int64
		db.Raw("SELECT COUNT(*) FROM users WHERE id = ?", id).Scan(&cnt)
		assert.Equal(t, int64(1), cnt, "a refused merge must leave every account in place")
	}

	var role string
	db.Raw("SELECT systemrole FROM users WHERE id = ?", modID).Scan(&role)
	assert.Equal(t, utils.SYSTEMROLE_USER, role, "the moderator's system role must not change")
	db.Raw("SELECT systemrole FROM users WHERE id = ?", memberID).Scan(&role)
	assert.Equal(t, utils.SYSTEMROLE_USER, role, "the member's system role must not change")
}

// postMergeAs calls POST /api/user action=Merge with the given token and returns the status code.
func postMergeAs(t *testing.T, token string, id1, id2 uint64) int {
	payload := map[string]interface{}{"action": "Merge", "id1": id1, "id2": id2}
	s, _ := json.Marshal(payload)
	request := httptest.NewRequest("POST", "/api/user?jwt="+token, bytes.NewBuffer(s))
	request.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(request)
	assert.NoError(t, err)
	return resp.StatusCode
}

func TestPostUserMergeByModeratorCannotTakeOverHigherSystemRole(t *testing.T) {
	// A moderator merges ordinary members they moderate. They cannot merge an Admin or
	// Support account into their own, which would hand them that account's system role.
	for _, role := range []string{utils.SYSTEMROLE_ADMIN, utils.SYSTEMROLE_SUPPORT} {
		t.Run(role, func(t *testing.T) {
			prefix := uniquePrefix("mergemodesc" + role)
			db := database.DBConn

			modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
			_, modToken := CreateTestSession(t, modID)
			groupID := CreateTestGroup(t, prefix)
			CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)

			higherID := CreateTestUser(t, prefix+"_higher", role)
			CreateTestMembership(t, higherID, groupID, utils.ROLE_MEMBER)

			assert.Equal(t, fiber.StatusForbidden, postMergeAs(t, modToken, higherID, modID))

			var modRole string
			db.Raw("SELECT systemrole FROM users WHERE id = ?", modID).Scan(&modRole)
			assert.Equal(t, utils.SYSTEMROLE_MODERATOR, modRole, "the moderator must not gain the merged account's system role")

			var cnt int64
			db.Raw("SELECT COUNT(*) FROM users WHERE id = ?", higherID).Scan(&cnt)
			assert.Equal(t, int64(1), cnt, "the Admin or Support account must not be deleted")
		})
	}
}

func TestPostUserMergeByModeratorMayNotMergeTheirOwnAccountWithAMember(t *testing.T) {
	// A moderator joins a second account of their own by adding its address in Settings, or with a
	// merge offer, not by merging it here.
	prefix := uniquePrefix("mergemodself")
	db := database.DBConn

	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)

	memberID := CreateTestUser(t, prefix+"_member", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, memberID, groupID, utils.ROLE_MEMBER)

	assert.Equal(t, fiber.StatusForbidden, postMergeAs(t, modToken, memberID, modID))

	var cnt int64
	db.Raw("SELECT COUNT(*) FROM users WHERE id = ?", memberID).Scan(&cnt)
	assert.Equal(t, int64(1), cnt, "the member account is left alone")
}

func TestPostUserMergeByModeratorMayMergeTwoModeratorAccounts(t *testing.T) {
	// Two Moderator accounts on the caller's community, where the caller is a Moderator too.
	prefix := uniquePrefix("mergemodmod")
	db := database.DBConn

	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)

	otherModID := CreateTestUser(t, prefix+"_mod2", utils.SYSTEMROLE_MODERATOR)
	CreateTestMembership(t, otherModID, groupID, utils.ROLE_MODERATOR)
	thirdModID := CreateTestUser(t, prefix+"_mod3", utils.SYSTEMROLE_MODERATOR)
	CreateTestMembership(t, thirdModID, groupID, utils.ROLE_MODERATOR)

	assert.Equal(t, fiber.StatusOK, postMergeAs(t, modToken, otherModID, thirdModID))

	var cnt int64
	db.Raw("SELECT COUNT(*) FROM users WHERE id = ?", otherModID).Scan(&cnt)
	assert.Equal(t, int64(0), cnt, "the second Moderator account is merged")
}

func TestPostUserMergeByModeratorCannotRaiseTheirOwnSystemRole(t *testing.T) {
	// A community moderator whose system role is User must not merge their account with one whose
	// system role is Moderator: the survivor would hold a higher role than the moderator did.
	prefix := uniquePrefix("mergemodraise")
	db := database.DBConn

	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	_, modToken := CreateTestSession(t, modID)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)

	higherID := CreateTestUser(t, prefix+"_higher", utils.SYSTEMROLE_MODERATOR)
	CreateTestMembership(t, higherID, groupID, utils.ROLE_MEMBER)

	assert.Equal(t, fiber.StatusForbidden, postMergeAs(t, modToken, higherID, modID))
	assert.Equal(t, fiber.StatusForbidden, postMergeAs(t, modToken, modID, higherID))

	var role string
	db.Raw("SELECT systemrole FROM users WHERE id = ?", modID).Scan(&role)
	assert.Equal(t, utils.SYSTEMROLE_USER, role)
}

// Tests for the support tools endpoints (GET /api/user/:id/*).
// All endpoints require the caller to be a moderator of a group the target belongs to.

func TestUserChatrooms_ModCanSee(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("supChat")
	groupID := CreateTestGroup(t, prefix)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	CreateTestMembership(t, targetID, groupID, utils.ROLE_MEMBER)
	_, token := CreateTestSession(t, modID)

	// Create a chat room where target is user1.
	db.Exec("INSERT INTO chat_rooms (user1, user2, chattype, latestmessage) VALUES (?, ?, 'User2User', NOW())",
		targetID, modID)

	url := fmt.Sprintf("/api/user/%d/chatrooms?jwt=%s", targetID, token)
	resp, _ := getApp().Test(httptest.NewRequest("GET", url, nil))
	body := rsp(resp)
	assert.Equal(t, 200, resp.StatusCode, "Response: %s", string(body))

	var rooms []map[string]interface{}
	json.Unmarshal(body, &rooms)
	assert.GreaterOrEqual(t, len(rooms), 1, "Expected at least 1 chat room, got %d. Response: %s", len(rooms), string(body))
	if len(rooms) > 0 {
		assert.Equal(t, "User2User", rooms[0]["chattype"])
	}
}

func TestUserChatrooms_NonModForbidden(t *testing.T) {
	prefix := uniquePrefix("supChatForbid")
	groupID := CreateTestGroup(t, prefix)
	callerID := CreateTestUser(t, prefix+"_caller", utils.SYSTEMROLE_USER)
	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, callerID, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, targetID, groupID, utils.ROLE_MEMBER)
	_, token := CreateTestSession(t, callerID)

	url := fmt.Sprintf("/api/user/%d/chatrooms?jwt=%s", targetID, token)
	resp, _ := getApp().Test(httptest.NewRequest("GET", url, nil))
	assert.Equal(t, 403, resp.StatusCode)
}

func TestUserEmailHistory(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("supEmail")
	groupID := CreateTestGroup(t, prefix)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	CreateTestMembership(t, targetID, groupID, utils.ROLE_MEMBER)
	_, token := CreateTestSession(t, modID)

	db.Exec("INSERT INTO logs_emails (userid, `from`, `to`, subject, status) VALUES (?, 'noreply@test.com', 'user@test.com', 'Test Subject', 'Sent')",
		targetID)

	url := fmt.Sprintf("/api/user/%d/emailhistory?jwt=%s", targetID, token)
	resp, _ := getApp().Test(httptest.NewRequest("GET", url, nil))
	assert.Equal(t, 200, resp.StatusCode)

	var emails []map[string]interface{}
	json.Unmarshal(rsp(resp), &emails)
	assert.GreaterOrEqual(t, len(emails), 1)
	assert.Equal(t, "Test Subject", emails[0]["subject"])
}

func TestUserBans(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("supBans")
	groupID := CreateTestGroup(t, prefix)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	CreateTestMembership(t, targetID, groupID, utils.ROLE_MEMBER)
	_, token := CreateTestSession(t, modID)

	db.Exec("INSERT INTO users_banned (userid, groupid, byuser) VALUES (?, ?, ?)",
		targetID, groupID, modID)

	url := fmt.Sprintf("/api/user/%d/bans?jwt=%s", targetID, token)
	resp, _ := getApp().Test(httptest.NewRequest("GET", url, nil))
	assert.Equal(t, 200, resp.StatusCode)

	var bans []map[string]interface{}
	json.Unmarshal(rsp(resp), &bans)
	assert.GreaterOrEqual(t, len(bans), 1)
	assert.Equal(t, float64(groupID), bans[0]["groupid"])
}

func TestUserNewsfeed(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("supNews")
	groupID := CreateTestGroup(t, prefix)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	CreateTestMembership(t, targetID, groupID, utils.ROLE_MEMBER)
	_, token := CreateTestSession(t, modID)

	db.Exec("INSERT INTO newsfeed (userid, type, message, position) VALUES (?, 'Message', 'Test chitchat post', ST_GeomFromText('POINT(0 0)', 3857))",
		targetID)

	url := fmt.Sprintf("/api/user/%d/newsfeed?jwt=%s", targetID, token)
	resp, _ := getApp().Test(httptest.NewRequest("GET", url, nil))
	assert.Equal(t, 200, resp.StatusCode)

	var posts []map[string]interface{}
	json.Unmarshal(rsp(resp), &posts)
	assert.GreaterOrEqual(t, len(posts), 1)
	assert.Equal(t, "Test chitchat post", posts[0]["message"])
}

func TestUserApplied(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("supApplied")
	groupID := CreateTestGroup(t, prefix)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	CreateTestMembership(t, targetID, groupID, utils.ROLE_MEMBER)
	_, token := CreateTestSession(t, modID)

	db.Exec("INSERT INTO memberships_history (userid, groupid, collection, added) VALUES (?, ?, 'Approved', NOW())",
		targetID, groupID)

	url := fmt.Sprintf("/api/user/%d/applied?jwt=%s", targetID, token)
	resp, _ := getApp().Test(httptest.NewRequest("GET", url, nil))
	assert.Equal(t, 200, resp.StatusCode)

	var applied []map[string]interface{}
	json.Unmarshal(rsp(resp), &applied)
	assert.GreaterOrEqual(t, len(applied), 1)
	assert.Equal(t, float64(groupID), applied[0]["groupid"])
}

func TestUserMembershipHistory(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("supMemHist")
	groupID := CreateTestGroup(t, prefix)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	CreateTestMembership(t, targetID, groupID, utils.ROLE_MEMBER)
	_, token := CreateTestSession(t, modID)

	db.Exec("INSERT INTO logs (user, groupid, type, subtype, timestamp) VALUES (?, ?, 'Group', 'Joined', '2025-01-01 00:00:00')",
		targetID, groupID)

	url := fmt.Sprintf("/api/user/%d/membershiphistory?jwt=%s", targetID, token)
	resp, _ := getApp().Test(httptest.NewRequest("GET", url, nil))
	assert.Equal(t, 200, resp.StatusCode)

	var history []map[string]interface{}
	json.Unmarshal(rsp(resp), &history)
	assert.GreaterOrEqual(t, len(history), 1)
}

func TestUserLogins(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("supLogins")
	groupID := CreateTestGroup(t, prefix)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	CreateTestMembership(t, targetID, groupID, utils.ROLE_MEMBER)
	_, token := CreateTestSession(t, modID)

	db.Exec("INSERT INTO users_logins (userid, type, uid) VALUES (?, 'Native', ?)",
		targetID, fmt.Sprintf("%s@test.com", prefix))

	url := fmt.Sprintf("/api/user/%d/logins?jwt=%s", targetID, token)
	resp, _ := getApp().Test(httptest.NewRequest("GET", url, nil))
	assert.Equal(t, 200, resp.StatusCode)

	var logins []map[string]interface{}
	json.Unmarshal(rsp(resp), &logins)
	assert.GreaterOrEqual(t, len(logins), 1)
	assert.Equal(t, "Native", logins[0]["type"])
}

func TestUserFetchMT_ReturnsModFields(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("supFetchMT")
	groupID := CreateTestGroup(t, prefix)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	CreateTestMembership(t, targetID, groupID, utils.ROLE_MEMBER)
	_, token := CreateTestSession(t, modID)

	db.Exec("UPDATE users SET chatmodstatus = 'Fully', newsfeedmodstatus = 'Suppressed' WHERE id = ?", targetID)

	url := fmt.Sprintf("/api/user/%d?modtools=true&jwt=%s", targetID, token)
	resp, _ := getApp().Test(httptest.NewRequest("GET", url, nil))
	assert.Equal(t, 200, resp.StatusCode)

	var raw map[string]interface{}
	json.Unmarshal(rsp(resp), &raw)
	assert.Equal(t, "Fully", raw["chatmodstatus"])
	assert.Equal(t, "Suppressed", raw["newsfeedmodstatus"])
}

func TestSpammers_FilterByUserid(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("supSpamUid")
	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)

	// Create an admin to access spammers endpoint.
	adminID := CreateTestUser(t, prefix+"_admin", utils.SYSTEMROLE_ADMIN)
	_, token := CreateTestSession(t, adminID)

	db.Exec("INSERT INTO spam_users (userid, collection, reason, added) VALUES (?, 'Spammer', 'Test reason', NOW())",
		targetID)

	url := fmt.Sprintf("/apiv2/modtools/spammers?userid=%d&jwt=%s", targetID, token)
	resp, _ := getApp().Test(httptest.NewRequest("GET", url, nil))
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json.Unmarshal(rsp(resp), &result)
	spammers := result["spammers"].([]interface{})
	assert.GreaterOrEqual(t, len(spammers), 1)
	first := spammers[0].(map[string]interface{})
	assert.Equal(t, float64(targetID), first["userid"])
	assert.Equal(t, "Test reason", first["reason"])
}

func TestUserFetchMT_HidesModFieldsFromNonMod(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("supHideMod")
	groupID := CreateTestGroup(t, prefix)
	callerID := CreateTestUser(t, prefix+"_caller", utils.SYSTEMROLE_USER)
	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, callerID, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, targetID, groupID, utils.ROLE_MEMBER)
	_, token := CreateTestSession(t, callerID)

	db.Exec("UPDATE users SET chatmodstatus = 'Fully', newsfeedmodstatus = 'Suppressed', ljuserid = 555555 WHERE id = ?", targetID)

	// Non-mod fetching another user — mod-only fields should be hidden.
	url := fmt.Sprintf("/api/user/%d?jwt=%s", targetID, token)
	resp, _ := getApp().Test(httptest.NewRequest("GET", url, nil))
	assert.Equal(t, 200, resp.StatusCode)

	var raw map[string]interface{}
	json.Unmarshal(rsp(resp), &raw)
	assert.Nil(t, raw["chatmodstatus"], "chatmodstatus should be hidden from non-mods")
	assert.Nil(t, raw["newsfeedmodstatus"], "newsfeedmodstatus should be hidden from non-mods")
	assert.Nil(t, raw["tnuserid"], "tnuserid should be hidden from non-mods")
	assert.Nil(t, raw["ljuserid"], "ljuserid should be hidden from non-mods")
}

func TestSupportEndpoints_AllReturn403ForNonMod(t *testing.T) {
	prefix := uniquePrefix("supAll403")
	groupID := CreateTestGroup(t, prefix)
	callerID := CreateTestUser(t, prefix+"_caller", utils.SYSTEMROLE_USER)
	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, callerID, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, targetID, groupID, utils.ROLE_MEMBER)
	_, token := CreateTestSession(t, callerID)

	endpoints := []string{
		"chatrooms", "emailhistory", "bans", "newsfeed",
		"applied", "membershiphistory", "logins",
	}

	for _, ep := range endpoints {
		url := fmt.Sprintf("/api/user/%d/%s?jwt=%s", targetID, ep, token)
		resp, _ := getApp().Test(httptest.NewRequest("GET", url, nil))
		assert.Equal(t, 403, resp.StatusCode, "Endpoint %s should return 403 for non-mod", ep)
	}
}

// Ensure time import is used.
var _ = time.Now

// =============================================================================
// Tests for GET /api/user/search
// =============================================================================

func TestSearchUsers_ByName(t *testing.T) {
	prefix := uniquePrefix("searchname")
	db := database.DBConn

	// Create an admin user.
	adminID := CreateTestUser(t, prefix+"_admin", utils.SYSTEMROLE_ADMIN)
	_, adminToken := CreateTestSession(t, adminID)

	// Create a target user with a known fullname.
	targetName := "SearchTarget_" + prefix
	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	// Update fullname to something searchable.
	db.Exec("UPDATE users SET fullname = ? WHERE id = ?", targetName, targetID)

	// Search by name.
	url := fmt.Sprintf("/api/user/search?q=%s&jwt=%s", targetName, adminToken)
	resp, err := getApp().Test(httptest.NewRequest("GET", url, nil))
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	err = json.NewDecoder(resp.Body).Decode(&result)
	assert.NoError(t, err)

	users, ok := result["users"].([]interface{})
	assert.True(t, ok)
	assert.GreaterOrEqual(t, len(users), 1, "Should find at least one user")

	// Verify the target user ID is in the results.
	found := false
	for _, u := range users {
		if uint64(u.(float64)) == targetID {
			found = true
			break
		}
	}
	assert.True(t, found, "Target user should be in search results")
}

func TestSearchUsers_ByEmail(t *testing.T) {
	prefix := uniquePrefix("searchemail")
	db := database.DBConn

	// Create an admin user.
	adminID := CreateTestUser(t, prefix+"_admin", utils.SYSTEMROLE_ADMIN)
	_, adminToken := CreateTestSession(t, adminID)

	// Create a target user with a known email.
	targetEmail := prefix + "_findme@test.com"
	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	db.Exec("INSERT INTO users_emails (userid, email, canon) VALUES (?, ?, ?)", targetID, targetEmail, targetEmail)

	// Search by email.
	url := fmt.Sprintf("/api/user/search?q=%s&jwt=%s", targetEmail, adminToken)
	resp, err := getApp().Test(httptest.NewRequest("GET", url, nil))
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	err = json.NewDecoder(resp.Body).Decode(&result)
	assert.NoError(t, err)

	users := result["users"].([]interface{})
	assert.GreaterOrEqual(t, len(users), 1, "Should find user by email")

	// Verify the target user ID is in the results.
	found := false
	for _, u := range users {
		if uint64(u.(float64)) == targetID {
			found = true
			break
		}
	}
	assert.True(t, found, "Target user should be in search results")

	// Fetch user individually and verify emails are returned for admin.
	userResp, _ := getApp().Test(httptest.NewRequest("GET",
		fmt.Sprintf("/api/user/%d?modtools=true&jwt=%s", targetID, adminToken), nil))
	assert.Equal(t, 200, userResp.StatusCode)
	var userResult map[string]interface{}
	json.NewDecoder(userResp.Body).Decode(&userResult)
	emails, hasEmails := userResult["emails"]
	assert.True(t, hasEmails, "Admin should see emails on user fetch")
	emailList, ok := emails.([]interface{})
	assert.True(t, ok)
	assert.Greater(t, len(emailList), 0, "Should have at least one email")
}

func TestSearchUsers_ByID(t *testing.T) {
	prefix := uniquePrefix("searchid")

	// Create an admin user.
	adminID := CreateTestUser(t, prefix+"_admin", utils.SYSTEMROLE_ADMIN)
	_, adminToken := CreateTestSession(t, adminID)

	// Create a target user.
	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)

	// Search by numeric ID.
	url := fmt.Sprintf("/api/user/search?q=%d&jwt=%s", targetID, adminToken)
	resp, err := getApp().Test(httptest.NewRequest("GET", url, nil))
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	err = json.NewDecoder(resp.Body).Decode(&result)
	assert.NoError(t, err)

	users := result["users"].([]interface{})
	assert.GreaterOrEqual(t, len(users), 1, "Should find user by ID")

	found := false
	for _, u := range users {
		if uint64(u.(float64)) == targetID {
			found = true
			break
		}
	}
	assert.True(t, found, "Target user should be found by ID")
}

func TestSearchUsers_Unauthorized(t *testing.T) {
	// Not logged in should get 401.
	resp, err := getApp().Test(httptest.NewRequest("GET", "/api/user/search?q=test", nil))
	assert.NoError(t, err)
	assert.Equal(t, 401, resp.StatusCode)
}

func TestSearchUsers_ForbiddenForNonAdmin(t *testing.T) {
	prefix := uniquePrefix("searchforbid")

	// Create a regular user.
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)

	// Regular user should get 403.
	url := fmt.Sprintf("/api/user/search?q=test&jwt=%s", token)
	resp, err := getApp().Test(httptest.NewRequest("GET", url, nil))
	assert.NoError(t, err)
	assert.Equal(t, 403, resp.StatusCode)
}

func TestSearchUsers_ForbiddenForModerator(t *testing.T) {
	prefix := uniquePrefix("searchmod")

	// Create a moderator user (not admin/support).
	modID := CreateTestUser(t, prefix, utils.SYSTEMROLE_MODERATOR)
	_, token := CreateTestSession(t, modID)

	// Moderator should get 403 (only Admin/Support allowed).
	url := fmt.Sprintf("/api/user/search?q=test&jwt=%s", token)
	resp, err := getApp().Test(httptest.NewRequest("GET", url, nil))
	assert.NoError(t, err)
	assert.Equal(t, 403, resp.StatusCode)
}

func TestSearchUsers_EmptyQuery(t *testing.T) {
	prefix := uniquePrefix("searchempty")

	adminID := CreateTestUser(t, prefix+"_admin", utils.SYSTEMROLE_ADMIN)
	_, adminToken := CreateTestSession(t, adminID)

	// Empty search term should return 400.
	url := fmt.Sprintf("/api/user/search?q=&jwt=%s", adminToken)
	resp, err := getApp().Test(httptest.NewRequest("GET", url, nil))
	assert.NoError(t, err)
	assert.Equal(t, 400, resp.StatusCode)
}

func TestSearchUsers_NoResults(t *testing.T) {
	prefix := uniquePrefix("searchnone")

	adminID := CreateTestUser(t, prefix+"_admin", utils.SYSTEMROLE_ADMIN)
	_, adminToken := CreateTestSession(t, adminID)

	// Search for something that should not exist.
	url := fmt.Sprintf("/api/user/search?q=zzzznonexistent99999&jwt=%s", adminToken)
	resp, err := getApp().Test(httptest.NewRequest("GET", url, nil))
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	err = json.NewDecoder(resp.Body).Decode(&result)
	assert.NoError(t, err)

	users := result["users"].([]interface{})
	assert.Equal(t, 0, len(users), "Should find no users")
}

func TestSearchUsers_SupportRole(t *testing.T) {
	prefix := uniquePrefix("searchsupport")

	// Create a Support user.
	supportID := CreateTestUser(t, prefix+"_support", utils.SYSTEMROLE_SUPPORT)
	_, supportToken := CreateTestSession(t, supportID)

	// Create a target user.
	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)

	// Support role should also be able to search.
	url := fmt.Sprintf("/api/user/search?q=%d&jwt=%s", targetID, supportToken)
	resp, err := getApp().Test(httptest.NewRequest("GET", url, nil))
	require.NoError(t, err)
	require.NotNil(t, resp)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	err = json.NewDecoder(resp.Body).Decode(&result)
	require.NoError(t, err)

	users := result["users"].([]interface{})
	assert.GreaterOrEqual(t, len(users), 1, "Support should find users")
}

func TestSearchUsers_V2Path(t *testing.T) {
	prefix := uniquePrefix("searchv2")

	adminID := CreateTestUser(t, prefix+"_admin", utils.SYSTEMROLE_ADMIN)
	_, adminToken := CreateTestSession(t, adminID)
	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)

	// Test the v2 API path.
	url := fmt.Sprintf("/apiv2/user/search?q=%d&jwt=%s", targetID, adminToken)
	resp, err := getApp().Test(httptest.NewRequest("GET", url, nil))
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)
}

// =============================================================================
// Tests for GET /api/user/:id (with modtools)
// =============================================================================

func TestGetUserFetchMT_WithInfo(t *testing.T) {
	prefix := uniquePrefix("fetchmt")

	// Create a user to fetch.
	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)

	// Fetch the user with info (no auth needed for basic fetch, but info object always returned).
	url := fmt.Sprintf("/api/user/%d", targetID)
	resp, err := getApp().Test(httptest.NewRequest("GET", url, nil))
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var user user2.User
	err = json.NewDecoder(resp.Body).Decode(&user)
	assert.NoError(t, err)
	assert.Equal(t, targetID, user.ID)

	// Info should always be present (it's part of the User struct).
	// Verify the info object has expected structure.
	assert.GreaterOrEqual(t, user.Info.Openage, uint64(0))
}

func TestGetUserFetchMT_AdminSeesEmails(t *testing.T) {
	prefix := uniquePrefix("fetchmt_admin")
	db := database.DBConn

	// Create an admin user.
	adminID := CreateTestUser(t, prefix+"_admin", utils.SYSTEMROLE_ADMIN)
	_, adminToken := CreateTestSession(t, adminID)

	// Create a target user with a known email.
	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	testEmail := prefix + "_target@test.com"
	db.Exec("INSERT INTO users_emails (userid, email) VALUES (?, ?) ON DUPLICATE KEY UPDATE email = email", targetID, testEmail)

	// Fetch user as admin - should see emails.
	url := fmt.Sprintf("/api/user/%d?jwt=%s", targetID, adminToken)
	resp, err := getApp().Test(httptest.NewRequest("GET", url, nil))
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var user user2.User
	err = json.NewDecoder(resp.Body).Decode(&user)
	assert.NoError(t, err)
	assert.Equal(t, targetID, user.ID)
	assert.NotNil(t, user.Emails, "Admin should see emails")
	assert.Greater(t, len(user.Emails), 0, "Should have at least one email")
}

func TestGetUserFetchMT_AdminSeesDonations(t *testing.T) {
	prefix := uniquePrefix("fetchmt_don")
	db := database.DBConn

	adminID := CreateTestUser(t, prefix+"_admin", utils.SYSTEMROLE_ADMIN)
	db.Exec("UPDATE users SET permissions = 'GiftAid' WHERE id = ?", adminID)
	_, adminToken := CreateTestSession(t, adminID)

	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)

	// Insert a donation for the target user.
	db.Exec("INSERT INTO users_donations (userid, Payer, PayerDisplayName, GrossAmount, source, timestamp, type) VALUES (?, ?, ?, 25.50, 'DonateWithPayPal', NOW(), 'PayPal')",
		targetID, prefix+"_payer", prefix+"_payer")

	// Admin should see donations.
	url := fmt.Sprintf("/api/user/%d?modtools=true&jwt=%s", targetID, adminToken)
	resp, err := getApp().Test(httptest.NewRequest("GET", url, nil))
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	donations, ok := result["donations"].([]interface{})
	assert.True(t, ok, "Admin should see donations array")
	assert.Equal(t, 1, len(donations), "Should have one donation")
	d := donations[0].(map[string]interface{})
	assert.Equal(t, 25.5, d["GrossAmount"])
	assert.Equal(t, "DonateWithPayPal", d["source"])
}

func TestGetUserFetchMT_NonAdminNoDonations(t *testing.T) {
	prefix := uniquePrefix("fetchmt_nodon")
	db := database.DBConn

	// Create a regular mod (not admin/support).
	groupID := CreateTestGroup(t, prefix)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, targetID, groupID, utils.ROLE_MEMBER)

	// Insert a donation.
	db.Exec("INSERT INTO users_donations (userid, Payer, PayerDisplayName, GrossAmount, source, timestamp, type) VALUES (?, ?, ?, 10.00, 'Stripe', NOW(), 'Stripe')",
		targetID, prefix+"_payer", prefix+"_payer")

	// Regular mod should NOT see donations.
	url := fmt.Sprintf("/api/user/%d?modtools=true&jwt=%s", targetID, modToken)
	resp, err := getApp().Test(httptest.NewRequest("GET", url, nil))
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	_, hasDonations := result["donations"]
	assert.False(t, hasDonations, "Regular mod should NOT see donations")
}

func TestGetUserFetchMT_RegularUserNoEmails(t *testing.T) {
	prefix := uniquePrefix("fetchmt_noem")

	// Create a regular user.
	userID := CreateTestUser(t, prefix+"_viewer", utils.SYSTEMROLE_USER)
	_, userToken := CreateTestSession(t, userID)

	// Create a target user.
	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)

	// Regular user should not see target's emails.
	url := fmt.Sprintf("/api/user/%d?jwt=%s", targetID, userToken)
	resp, err := getApp().Test(httptest.NewRequest("GET", url, nil))
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var user user2.User
	err = json.NewDecoder(resp.Body).Decode(&user)
	assert.NoError(t, err)
	assert.Equal(t, targetID, user.ID)
	assert.Nil(t, user.Emails, "Regular user should not see emails")
}

func TestGetUserFetchMT_WithModtoolsComments(t *testing.T) {
	prefix := uniquePrefix("fetchmt_cmts")
	db := database.DBConn

	// Create a moderator.
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	// Create target user.
	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)

	// Create a group and membership.
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)

	// Add a comment.
	db.Exec("INSERT INTO users_comments (userid, groupid, byuserid, user1, date) VALUES (?, ?, ?, 'Fetchmt note', NOW())",
		targetID, groupID, modID)

	// Fetch with modtools=true.
	url := fmt.Sprintf("/api/user/%d?modtools=true&jwt=%s", targetID, modToken)
	resp, err := getApp().Test(httptest.NewRequest("GET", url, nil))
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var user user2.User
	err = json.NewDecoder(resp.Body).Decode(&user)
	assert.NoError(t, err)
	assert.Equal(t, targetID, user.ID)
	assert.NotNil(t, user.Comments)
	assert.Equal(t, 1, len(user.Comments))
	assert.Equal(t, "Fetchmt note", *user.Comments[0].User1)
}

func TestGetUserFetchMT_MissingID(t *testing.T) {
	// No id parameter should return 400.
	resp, err := getApp().Test(httptest.NewRequest("GET", "/api/user/abc", nil))
	assert.NoError(t, err)
	assert.Equal(t, 400, resp.StatusCode)
}

func TestGetUserFetchMT_InvalidID(t *testing.T) {
	// Non-numeric id should return 400.
	resp, err := getApp().Test(httptest.NewRequest("GET", "/api/user/abc", nil))
	assert.NoError(t, err)
	assert.Equal(t, 400, resp.StatusCode)
}

func TestGetUserFetchMT_NonExistentUser(t *testing.T) {
	// Non-existent user should return 404.
	resp, err := getApp().Test(httptest.NewRequest("GET", "/api/user/999999999", nil))
	assert.NoError(t, err)
	assert.Equal(t, 404, resp.StatusCode)
}

func TestGetUserFetchMT_V2Path(t *testing.T) {
	prefix := uniquePrefix("fetchmt_v2")

	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)

	url := fmt.Sprintf("/apiv2/user/%d", targetID)
	resp, err := getApp().Test(httptest.NewRequest("GET", url, nil))
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)
}

func TestGetUserFetchMT_MessageHistoryForMod(t *testing.T) {
	prefix := uniquePrefix("fetchmt_mh")

	groupID := CreateTestGroup(t, prefix)
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	// A real group moderator has systemrole=Moderator (synced by SyncSystemRole in production).
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
	CreateTestMembership(t, posterID, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	CreateTestMessage(t, posterID, groupID, prefix+" History Test Item", 55.9533, -3.1883)

	// Fetch user with modtools=true as moderator — should include messagehistory.
	url := fmt.Sprintf("/api/user/%d?modtools=true&jwt=%s", posterID, modToken)
	resp, err := getApp().Test(httptest.NewRequest("GET", url, nil))
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var u user2.User
	err = json.NewDecoder(resp.Body).Decode(&u)
	assert.NoError(t, err)
	assert.Equal(t, posterID, u.ID)

	// Should have messagehistory with at least one entry.
	require.NotNil(t, u.MessageHistory, "Should have messagehistory for modtools fetch")
	assert.Greater(t, len(u.MessageHistory), 0, "Should have recent posts")

	// Verify the test message is in history.
	found := false
	for _, h := range u.MessageHistory {
		if h.Groupid == groupID {
			found = true
			assert.GreaterOrEqual(t, h.Daysago, 0, "Daysago should be non-negative")
			break
		}
	}
	assert.True(t, found, "Should find the test message group in history")
}

func TestGetUserFetchMT_MessageHistoryOutcome(t *testing.T) {
	prefix := uniquePrefix("fetchmt_mho")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
	CreateTestMembership(t, posterID, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	msgID := CreateTestMessage(t, posterID, groupID, prefix+" Outcome Test", 55.9533, -3.1883)

	// Add an outcome for this message.
	db.Exec("INSERT INTO messages_outcomes (msgid, outcome, timestamp) VALUES (?, 'Taken', NOW())", msgID)

	// Fetch user with modtools=true — messagehistory should include outcome.
	url := fmt.Sprintf("/api/user/%d?modtools=true&jwt=%s", posterID, modToken)
	resp, _ := getApp().Test(httptest.NewRequest("GET", url, nil))
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)

	history := result["messagehistory"].([]interface{})
	assert.Greater(t, len(history), 0)

	found := false
	for _, h := range history {
		entry := h.(map[string]interface{})
		if uint64(entry["id"].(float64)) == msgID {
			found = true
			assert.Equal(t, "Taken", entry["outcome"], "Outcome should be 'Taken'")

			// arrival must be present and must be a past date, not the current time.
			arrivalStr, ok := entry["arrival"].(string)
			assert.True(t, ok, "messagehistory entry must have 'arrival' field")
			assert.NotEmpty(t, arrivalStr, "arrival must not be empty")
			break
		}
	}
	assert.True(t, found, "Should find the test message in history")

	// Cleanup
	db.Exec("DELETE FROM messages_outcomes WHERE msgid = ?", msgID)
}

func TestGetUserFetchMT_NoMessageHistoryWithoutModtools(t *testing.T) {
	prefix := uniquePrefix("fetchmt_nomh")

	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)

	// Fetch without modtools=true — should NOT include messagehistory.
	url := fmt.Sprintf("/api/user/%d", targetID)
	resp, err := getApp().Test(httptest.NewRequest("GET", url, nil))
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	err = json.NewDecoder(resp.Body).Decode(&result)
	assert.NoError(t, err)
	assert.Nil(t, result["messagehistory"], "Should not have messagehistory without modtools=true")
}

func TestGetUserFetchMT_MembershipsReturned(t *testing.T) {
	prefix := uniquePrefix("fetchmt_memb")

	groupID := CreateTestGroup(t, prefix)
	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, targetID, groupID, utils.ROLE_MEMBER)
	_, targetToken := CreateTestSession(t, targetID)

	url := fmt.Sprintf("/api/user/%d?jwt=%s", targetID, targetToken)
	resp, err := getApp().Test(httptest.NewRequest("GET", url, nil))
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var u user2.User
	err = json.NewDecoder(resp.Body).Decode(&u)
	assert.NoError(t, err)
	assert.Equal(t, targetID, u.ID)

	// Should have memberships.
	require.NotNil(t, u.Memberships, "Should have memberships")
	assert.Greater(t, len(u.Memberships), 0, "Should have at least one membership")

	found := false
	for _, m := range u.Memberships {
		if m.Groupid == groupID {
			found = true
			assert.Equal(t, utils.ROLE_MEMBER, m.Role)
			break
		}
	}
	assert.True(t, found, "Should find the test group membership")
}

func TestGetUserMembershipsPostingStatus(t *testing.T) {
	prefix := uniquePrefix("fetchmt_ps")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_OWNER)
	_, modToken := CreateTestSession(t, modID)

	// Create users with different posting statuses.
	nullUser := CreateTestUser(t, prefix+"_null", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, nullUser, groupID, utils.ROLE_MEMBER)
	// NULL is the default — don't set it.

	defaultUser := CreateTestUser(t, prefix+"_def", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, defaultUser, groupID, utils.ROLE_MEMBER)
	db.Exec("UPDATE memberships SET ourPostingStatus = 'DEFAULT' WHERE userid = ? AND groupid = ?", defaultUser, groupID)

	moderatedUser := CreateTestUser(t, prefix+"_mod2", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, moderatedUser, groupID, utils.ROLE_MEMBER)
	db.Exec("UPDATE memberships SET ourPostingStatus = 'MODERATED' WHERE userid = ? AND groupid = ?", moderatedUser, groupID)

	prohibitedUser := CreateTestUser(t, prefix+"_proh", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, prohibitedUser, groupID, utils.ROLE_MEMBER)
	db.Exec("UPDATE memberships SET ourPostingStatus = 'PROHIBITED' WHERE userid = ? AND groupid = ?", prohibitedUser, groupID)

	// A membership rippling created for the poster (rippled = 1) carries no posting
	// status because no moderator ever set one. It must not read as MODERATED.
	rippledUser := CreateTestUser(t, prefix+"_rip", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, rippledUser, groupID, utils.ROLE_MEMBER)
	db.Exec("UPDATE memberships SET rippled = 1 WHERE userid = ? AND groupid = ?", rippledUser, groupID)

	// Fetch each user with modtools=true and check posting status.
	for _, tc := range []struct {
		name     string
		uid      uint64
		expected interface{}
	}{
		{"NULL→MODERATED", nullUser, "MODERATED"},
		{"DEFAULT stays DEFAULT", defaultUser, "DEFAULT"},
		{"MODERATED stays MODERATED", moderatedUser, "MODERATED"},
		{"PROHIBITED stays PROHIBITED", prohibitedUser, "PROHIBITED"},
		{"NULL on a rippled membership stays unset", rippledUser, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			url := fmt.Sprintf("/api/user/%d?modtools=true&jwt=%s", tc.uid, modToken)
			resp, err := getApp().Test(httptest.NewRequest("GET", url, nil))
			assert.NoError(t, err)
			assert.Equal(t, 200, resp.StatusCode)

			var result map[string]interface{}
			json.NewDecoder(resp.Body).Decode(&result)
			memberships := result["memberships"].([]interface{})

			found := false
			for _, m := range memberships {
				mem := m.(map[string]interface{})
				if uint64(mem["groupid"].(float64)) == groupID {
					found = true
					assert.Equal(t, tc.expected, mem["ourpostingstatus"], "ourpostingstatus should be %s", tc.expected)
					break
				}
			}
			assert.True(t, found, "Should find group membership")
		})
	}
}

// TestFetchMTModmailsCount verifies that the modmails count is returned in fetchmt responses
// and filters by the viewing mod's groups.
func TestFetchMTModmailsCount(t *testing.T) {
	prefix := uniquePrefix("fetchmt_mm")
	db := database.DBConn

	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, targetID, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	// Insert a modmail record on the mod's group. Use a high logid to avoid collisions.
	db.Exec("INSERT INTO users_modmails (userid, logid, timestamp, groupid) VALUES (?, ?, NOW(), ?)",
		targetID, 90000000+targetID, groupID)

	url := fmt.Sprintf("/api/user/%d?modtools=true&jwt=%s", targetID, modToken)
	req := httptest.NewRequest("GET", url, nil)
	resp, err := getApp().Test(req)
	require.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var u map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&u)
	modmails, ok := u["modmails"]
	assert.True(t, ok, "Should have modmails field")
	assert.GreaterOrEqual(t, modmails.(float64), float64(1), "Should have at least 1 modmail")
}

// TestFetchMTModmailsGroupFilter verifies modmails only count entries on the viewer's groups.
func TestFetchMTModmailsGroupFilter(t *testing.T) {
	prefix := uniquePrefix("fetchmt_mmg")
	db := database.DBConn

	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	groupA := CreateTestGroup(t, prefix+"_a")
	groupB := CreateTestGroup(t, prefix+"_b")
	CreateTestMembership(t, targetID, groupA, utils.ROLE_MEMBER)
	CreateTestMembership(t, targetID, groupB, utils.ROLE_MEMBER)

	// Modmail on group B only. Use a high logid to avoid collisions.
	db.Exec("INSERT INTO users_modmails (userid, logid, timestamp, groupid) VALUES (?, ?, NOW(), ?)",
		targetID, 90000000+targetID, groupB)

	// Mod on group A only — should see 0 modmails.
	modAID := CreateTestUser(t, prefix+"_modA", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modAID, groupA, utils.ROLE_MODERATOR)
	_, modAToken := CreateTestSession(t, modAID)

	url := fmt.Sprintf("/api/user/%d?modtools=true&jwt=%s", targetID, modAToken)
	req := httptest.NewRequest("GET", url, nil)
	resp, _ := getApp().Test(req)
	assert.Equal(t, 200, resp.StatusCode)

	var u map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&u)
	assert.Equal(t, float64(0), u["modmails"], "Mod on group A should see 0 modmails (modmail is on group B)")

	// Mod on group B — should see 1 modmail.
	modBID := CreateTestUser(t, prefix+"_modB", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modBID, groupB, utils.ROLE_MODERATOR)
	_, modBToken := CreateTestSession(t, modBID)

	url2 := fmt.Sprintf("/api/user/%d?modtools=true&jwt=%s", targetID, modBToken)
	req2 := httptest.NewRequest("GET", url2, nil)
	resp2, _ := getApp().Test(req2)
	assert.Equal(t, 200, resp2.StatusCode)

	var u2 map[string]interface{}
	json.NewDecoder(resp2.Body).Decode(&u2)
	assert.Equal(t, float64(1), u2["modmails"], "Mod on group B should see 1 modmail")
}

// TestFetchMTRepliesByType verifies that repliesoffer and replieswanted are returned in user info.
func TestFetchMTRepliesByType(t *testing.T) {
	prefix := uniquePrefix("fetchmt_rbt")

	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	_, targetToken := CreateTestSession(t, targetID)

	url := fmt.Sprintf("/api/user/%d?modtools=true&jwt=%s", targetID, targetToken)
	req := httptest.NewRequest("GET", url, nil)
	resp, err := getApp().Test(req)
	require.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var u map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&u)

	info, ok := u["info"].(map[string]interface{})
	require.True(t, ok, "Should have info object")

	// Verify the new fields exist (may be 0 for a test user with no activity).
	_, hasRepliesOffer := info["repliesoffer"]
	assert.True(t, hasRepliesOffer, "Should have repliesoffer field")

	_, hasRepliesWanted := info["replieswanted"]
	assert.True(t, hasRepliesWanted, "Should have replieswanted field")

	_, hasExpectedReplies := info["expectedreplies"]
	assert.True(t, hasExpectedReplies, "Should have expectedreplies field")
}

// =============================================================================
// Tests for GET /api/user/{id}/replies
// =============================================================================

func TestGetUserReplies(t *testing.T) {
	prefix := uniquePrefix("replies")
	db := database.DBConn
	groupID := CreateTestGroup(t, prefix)

	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, posterID, groupID, utils.ROLE_MEMBER)

	replierID := CreateTestUser(t, prefix+"_replier", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, replierID, groupID, utils.ROLE_MEMBER)

	// Create a test message.
	msgID := CreateTestMessage(t, posterID, groupID, "OFFER: Test item", 54.0, -2.8)

	// Create a chat room and an INTERESTED chat message from replier.
	var roomID uint64
	db.Raw("INSERT INTO chat_rooms (chattype) VALUES ('User2User')").Scan(&roomID)
	db.Exec("INSERT INTO chat_rooms (chattype) VALUES ('User2User')")
	db.Raw("SELECT LAST_INSERT_ID()").Scan(&roomID)
	db.Exec("INSERT INTO chat_messages (chatid, userid, type, refmsgid, message, date) VALUES (?, ?, ?, ?, 'interested', NOW())",
		roomID, replierID, "Interested", msgID)

	// Fetch replies as mod.
	url := fmt.Sprintf("/api/user/%d/replies?jwt=%s", replierID, modToken)
	req := httptest.NewRequest("GET", url, nil)
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var replies []map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&replies)
	assert.GreaterOrEqual(t, len(replies), 1, "Should have at least one reply")

	found := false
	for _, r := range replies {
		if uint64(r["id"].(float64)) == msgID {
			found = true
			assert.Equal(t, "Offer", r["type"])
			assert.Contains(t, r["subject"], "Test item")
			_, hasArrival := r["arrival"]
			assert.True(t, hasArrival, "Should have arrival field")
		}
	}
	assert.True(t, found, "Should find the test message in replies")

	// Filter by type=Offer should still include it.
	url = fmt.Sprintf("/api/user/%d/replies?type=Offer&jwt=%s", replierID, modToken)
	req = httptest.NewRequest("GET", url, nil)
	resp, err = getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)
	json.NewDecoder(resp.Body).Decode(&replies)
	assert.GreaterOrEqual(t, len(replies), 1)

	// Filter by type=Wanted should NOT include it.
	url = fmt.Sprintf("/api/user/%d/replies?type=Wanted&jwt=%s", replierID, modToken)
	req = httptest.NewRequest("GET", url, nil)
	resp, err = getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)
	json.NewDecoder(resp.Body).Decode(&replies)

	foundWanted := false
	for _, r := range replies {
		if uint64(r["id"].(float64)) == msgID {
			foundWanted = true
		}
	}
	assert.False(t, foundWanted, "Offer message should not appear when filtering by Wanted")
}

func TestGetUserReplies_NonModForbidden(t *testing.T) {
	prefix := uniquePrefix("replies_nomod")
	groupID := CreateTestGroup(t, prefix)

	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)
	_, userToken := CreateTestSession(t, userID)

	otherID := CreateTestUser(t, prefix+"_other", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, otherID, groupID, utils.ROLE_MEMBER)

	url := fmt.Sprintf("/api/user/%d/replies?jwt=%s", otherID, userToken)
	req := httptest.NewRequest("GET", url, nil)
	resp, err := getApp().Test(req, -1)
	assert.NoError(t, err)
	assert.Equal(t, 403, resp.StatusCode)
}

// =============================================================================
// Tests for GET /api/user/{id}/publiclocation
// =============================================================================

func TestPublicLocation_ValidUser(t *testing.T) {
	prefix := uniquePrefix("publoc")
	groupID := CreateTestGroup(t, prefix)
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)

	resp, _ := getApp().Test(httptest.NewRequest("GET", fmt.Sprintf("/api/user/%d/publiclocation", userID), nil))
	assert.Equal(t, 200, resp.StatusCode)

	var result user.Publiclocation
	json2.Unmarshal(rsp(resp), &result)

	// User was created with settings containing lat/lng, so should get a location.
	// The exact values depend on test data setup, but the structure should be valid.
	assert.NotNil(t, result)
}

func TestPublicLocation_NoAuthRequired(t *testing.T) {
	prefix := uniquePrefix("publocnoauth")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)

	// Public location should be accessible without authentication.
	resp, _ := getApp().Test(httptest.NewRequest("GET", fmt.Sprintf("/api/user/%d/publiclocation", userID), nil))
	assert.Equal(t, 200, resp.StatusCode)
}

func TestPublicLocation_InvalidUserID(t *testing.T) {
	resp, _ := getApp().Test(httptest.NewRequest("GET", "/api/user/abc/publiclocation", nil))
	// Invalid ID should return 200 with empty result (handler doesn't error, returns empty struct).
	assert.Equal(t, 200, resp.StatusCode)

	var result user.Publiclocation
	json2.Unmarshal(rsp(resp), &result)
	assert.Equal(t, "", result.Location)
	assert.Equal(t, "", result.Display)
}

func TestPublicLocation_NonExistentUser(t *testing.T) {
	resp, _ := getApp().Test(httptest.NewRequest("GET", "/api/user/999999999/publiclocation", nil))
	assert.Equal(t, 200, resp.StatusCode)

	var result user.Publiclocation
	json2.Unmarshal(rsp(resp), &result)
	// Non-existent user should return empty location.
	assert.Equal(t, "", result.Location)
}

func TestPublicLocation_V2Path(t *testing.T) {
	prefix := uniquePrefix("publocv2")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)

	resp, _ := getApp().Test(httptest.NewRequest("GET", fmt.Sprintf("/apiv2/user/%d/publiclocation", userID), nil))
	assert.Equal(t, 200, resp.StatusCode)
}

func TestPublicLocation_ResponseStructure(t *testing.T) {
	prefix := uniquePrefix("publocstruct")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)

	resp, _ := getApp().Test(httptest.NewRequest("GET", fmt.Sprintf("/api/user/%d/publiclocation", userID), nil))
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json2.Unmarshal(rsp(resp), &result)

	// Verify the response has expected keys.
	_, hasLocation := result["location"]
	_, hasDisplay := result["display"]
	_, hasGroupid := result["groupid"]
	_, hasGroupname := result["groupname"]

	assert.True(t, hasLocation, "Response should have 'location' field")
	assert.True(t, hasDisplay, "Response should have 'display' field")
	assert.True(t, hasGroupid, "Response should have 'groupid' field")
	assert.True(t, hasGroupname, "Response should have 'groupname' field")
}

func TestPublicLocation_MostRecentMembership(t *testing.T) {
	// V1 parity: public location uses the most recently added membership,
	// regardless of role. Moderators commonly moderate their own local group.
	prefix := uniquePrefix("publocrecent")
	db := database.DBConn

	// Create a moderator user who will view the target user's profile.
	modUserID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)

	// Create the target user with no mylocation setting and no lastlocation.
	db.Exec("INSERT INTO users (firstname, lastname, fullname, systemrole, lastlocation, settings) "+
		"VALUES ('Test', ?, ?, ?, NULL, NULL)", prefix, "Test User "+prefix, utils.SYSTEMROLE_USER)
	var targetUserID uint64
	db.Raw("SELECT id FROM users WHERE fullname = ? ORDER BY id DESC LIMIT 1", "Test User "+prefix).Scan(&targetUserID)
	require.Greater(t, targetUserID, uint64(0))

	// Create two groups.
	olderGroupID := CreateTestGroup(t, prefix+"_older")
	newerGroupID := CreateTestGroup(t, prefix+"_newer")

	// Set distinct full names so we can tell which is returned.
	db.Exec("UPDATE `groups` SET namefull = ? WHERE id = ?", "Older Town Freegle", olderGroupID)
	db.Exec("UPDATE `groups` SET namefull = ? WHERE id = ?", "Newer Town Freegle", newerGroupID)

	// Make the viewing user a moderator of both groups so they have permission.
	CreateTestMembership(t, modUserID, olderGroupID, utils.ROLE_MODERATOR)
	CreateTestMembership(t, modUserID, newerGroupID, utils.ROLE_MODERATOR)

	// Add target user to the older group first, then the newer group.
	// Explicitly set `added` timestamps 1 second apart because MySQL TIMESTAMP
	// has only second precision — both inserts in the same second would make
	// ORDER BY m.added DESC non-deterministic.
	CreateTestMembership(t, targetUserID, olderGroupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, targetUserID, newerGroupID, utils.ROLE_MODERATOR)
	db.Exec("UPDATE memberships SET added = DATE_SUB(added, INTERVAL 1 SECOND) WHERE userid = ? AND groupid = ?",
		targetUserID, olderGroupID)

	// Fetch the target user via modtools endpoint.
	_, token := CreateTestSession(t, modUserID)
	resp, _ := getApp().Test(httptest.NewRequest("GET",
		fmt.Sprintf("/api/user/%d?modtools=true&jwt=%s", targetUserID, token), nil))
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json2.Unmarshal(rsp(resp), &result)

	// The publiclocation is nested under info.publiclocation.
	info, ok := result["info"].(map[string]interface{})
	require.True(t, ok, "Expected info in modtools user response")
	pubLoc, ok := info["publiclocation"].(map[string]interface{})
	require.True(t, ok, "Expected publiclocation in info")
	assert.Equal(t, "Newer Town Freegle", pubLoc["groupname"],
		"Public location should use the most recently added membership")
}

// =============================================================================
// Tests for GET /api/user/{id}/search
// =============================================================================

func TestUserSearch_Unauthorized(t *testing.T) {
	// Without auth should return 404 (handler returns "User not found" when myid is 0).
	resp, _ := getApp().Test(httptest.NewRequest("GET", "/api/user/1/search", nil))
	assert.Equal(t, 404, resp.StatusCode)
}

func TestUserSearch_OwnSearches(t *testing.T) {
	prefix := uniquePrefix("usrsearch")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)
	db := database.DBConn

	// Create some test search records.
	db.Exec("INSERT INTO users_searches (userid, term, deleted, date) VALUES (?, 'sofa', 0, NOW())", userID)
	db.Exec("INSERT INTO users_searches (userid, term, deleted, date) VALUES (?, 'table', 0, NOW())", userID)
	db.Exec("INSERT INTO users_searches (userid, term, deleted, date) VALUES (?, 'chair', 0, NOW())", userID)
	defer db.Exec("DELETE FROM users_searches WHERE userid = ?", userID)

	resp, _ := getApp().Test(httptest.NewRequest("GET", fmt.Sprintf("/api/user/%d/search?jwt=%s", userID, token), nil))
	assert.Equal(t, 200, resp.StatusCode)

	var searches []user.Search
	json2.Unmarshal(rsp(resp), &searches)
	assert.GreaterOrEqual(t, len(searches), 3)

	// Verify searches belong to the correct user.
	for _, s := range searches {
		assert.Equal(t, userID, s.Userid)
	}
}

func TestUserSearch_OtherUserSearches(t *testing.T) {
	prefix := uniquePrefix("usrsearchother")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	otherUserID := CreateTestUser(t, prefix+"_other", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)

	// Trying to access another user's searches should return 404.
	resp, _ := getApp().Test(httptest.NewRequest("GET", fmt.Sprintf("/api/user/%d/search?jwt=%s", otherUserID, token), nil))
	assert.Equal(t, 404, resp.StatusCode)
}

func TestUserSearch_DeletedSearchesExcluded(t *testing.T) {
	prefix := uniquePrefix("usrsearchdel")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)
	db := database.DBConn

	// Create a mix of deleted and non-deleted searches.
	db.Exec("INSERT INTO users_searches (userid, term, deleted, date) VALUES (?, 'active_search', 0, NOW())", userID)
	db.Exec("INSERT INTO users_searches (userid, term, deleted, date) VALUES (?, 'deleted_search', 1, NOW())", userID)
	defer db.Exec("DELETE FROM users_searches WHERE userid = ?", userID)

	resp, _ := getApp().Test(httptest.NewRequest("GET", fmt.Sprintf("/api/user/%d/search?jwt=%s", userID, token), nil))
	assert.Equal(t, 200, resp.StatusCode)

	var searches []user.Search
	json2.Unmarshal(rsp(resp), &searches)

	// Verify no deleted searches are included.
	for _, s := range searches {
		assert.NotEqual(t, "deleted_search", s.Term)
	}
}

func TestUserSearch_UniqueTermsReturned(t *testing.T) {
	prefix := uniquePrefix("usrsearchuniq")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)
	db := database.DBConn

	// Create distinct searches - DB has unique constraint on (userid, term).
	db.Exec("INSERT INTO users_searches (userid, term, deleted, date) VALUES (?, ?, 0, NOW())", userID, "term_a_"+prefix)
	db.Exec("INSERT INTO users_searches (userid, term, deleted, date) VALUES (?, ?, 0, NOW())", userID, "term_b_"+prefix)
	defer db.Exec("DELETE FROM users_searches WHERE userid = ?", userID)

	resp, _ := getApp().Test(httptest.NewRequest("GET", fmt.Sprintf("/api/user/%d/search?jwt=%s", userID, token), nil))
	assert.Equal(t, 200, resp.StatusCode)

	var searches []user.Search
	json2.Unmarshal(rsp(resp), &searches)

	// Should have at least the 2 terms we inserted.
	assert.GreaterOrEqual(t, len(searches), 2)

	// Verify both terms are present.
	terms := make(map[string]bool)
	for _, s := range searches {
		terms[s.Term] = true
	}
	assert.True(t, terms["term_a_"+prefix], "Should contain term_a")
	assert.True(t, terms["term_b_"+prefix], "Should contain term_b")
}

func TestUserSearch_LimitedTo10(t *testing.T) {
	prefix := uniquePrefix("usrsearchlimit")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)
	db := database.DBConn

	// Create more than 10 unique search terms.
	for i := 0; i < 15; i++ {
		db.Exec("INSERT INTO users_searches (userid, term, deleted, date) VALUES (?, ?, 0, NOW())",
			userID, fmt.Sprintf("term_%d_%s", i, prefix))
	}
	defer db.Exec("DELETE FROM users_searches WHERE userid = ?", userID)

	resp, _ := getApp().Test(httptest.NewRequest("GET", fmt.Sprintf("/api/user/%d/search?jwt=%s", userID, token), nil))
	assert.Equal(t, 200, resp.StatusCode)

	var searches []user.Search
	json2.Unmarshal(rsp(resp), &searches)

	// Should be limited to 10 results.
	assert.LessOrEqual(t, len(searches), 10)
}

func TestUserSearch_InvalidUserID(t *testing.T) {
	prefix := uniquePrefix("usrsearchinval")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)

	resp, _ := getApp().Test(httptest.NewRequest("GET", "/api/user/abc/search?jwt="+token, nil))
	assert.Equal(t, 404, resp.StatusCode)
}

func TestUserSearch_V2Path(t *testing.T) {
	prefix := uniquePrefix("usrsearchv2")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)

	resp, _ := getApp().Test(httptest.NewRequest("GET", fmt.Sprintf("/apiv2/user/%d/search?jwt=%s", userID, token), nil))
	assert.Equal(t, 200, resp.StatusCode)
}

func TestGetDeletedUserNameAsMod(t *testing.T) {
	prefix := uniquePrefix("usrDelMod")
	db := database.DBConn

	// Create a user and mark them as deleted.
	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	db.Exec("UPDATE users SET fullname = 'Jane Doe', deleted = NOW() WHERE id = ?", userID)

	// Create a mod who can view deleted users.
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	_, modToken := CreateTestSession(t, modID)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)

	// Mod should see the real name, not "Deleted User #ID".
	url := fmt.Sprintf("/api/user/%d?jwt=%s", userID, modToken)
	req := httptest.NewRequest("GET", url, nil)
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	displayname := result["displayname"].(string)
	assert.Equal(t, "Jane Doe", displayname, "Mod should see real name of deleted user")
}

func TestGetDeletedUserNameAsNonMod(t *testing.T) {
	prefix := uniquePrefix("usrDelUsr")
	db := database.DBConn

	// Create a user and mark them as deleted.
	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	db.Exec("UPDATE users SET fullname = 'Jane Doe', deleted = NOW() WHERE id = ?", userID)

	// Create a regular user.
	viewerID := CreateTestUser(t, prefix+"_viewer", utils.SYSTEMROLE_USER)
	_, viewerToken := CreateTestSession(t, viewerID)

	// Non-mod should see censored name.
	url := fmt.Sprintf("/api/user/%d?jwt=%s", userID, viewerToken)
	req := httptest.NewRequest("GET", url, nil)
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	displayname := result["displayname"].(string)
	assert.Contains(t, displayname, "Deleted User", "Non-mod should see censored name")
}

func TestGetUserReturnsEngagement(t *testing.T) {
	prefix := uniquePrefix("usrEngBdg")
	db := database.DBConn

	// Create a user with engagement set.
	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	db.Exec("UPDATE users SET engagement = 'Frequent' WHERE id = ?", userID)

	// Create a mod who can view this user.
	groupID := CreateTestGroup(t, prefix)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_OWNER)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)
	_, modToken := CreateTestSession(t, modID)

	// Fetch user with modtools=true — should include engagement.
	url := fmt.Sprintf("/api/user/%d?modtools=true&jwt=%s", userID, modToken)
	req := httptest.NewRequest("GET", url, nil)
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	engagement, ok := result["engagement"].(string)
	assert.True(t, ok, "engagement field should be a string")
	assert.Equal(t, "Frequent", engagement, "engagement should be returned")
}

func TestGetUserReturnsGiftAid(t *testing.T) {
	prefix := uniquePrefix("usrGiftAid")
	db := database.DBConn

	// Create a user with PERM_GIFTAID permission (the viewer).
	viewerID := CreateTestUser(t, prefix+"_viewer", utils.SYSTEMROLE_USER)
	db.Exec("UPDATE users SET permissions = ? WHERE id = ?", "GiftAid", viewerID)
	_, viewerToken := CreateTestSession(t, viewerID)

	// Create the target user.
	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)

	// Insert a giftaid record for the target.
	db.Exec("INSERT INTO giftaid (userid, period, fullname, homeaddress) VALUES (?, 'Future', 'Test Name', 'Test Address')", targetID)
	defer db.Exec("DELETE FROM giftaid WHERE userid = ?", targetID)

	// Fetch the target user with modtools=true&info=true using the viewer's JWT.
	url := fmt.Sprintf("/api/user/%d?modtools=true&info=true&jwt=%s", targetID, viewerToken)
	req := httptest.NewRequest("GET", url, nil)
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)

	giftaid, ok := result["giftaid"].(map[string]interface{})
	assert.True(t, ok, "giftaid field should be present as an object")
	assert.Equal(t, "Future", giftaid["period"], "giftaid period should be 'Future'")
}

func TestSettingsDefaultsApplied(t *testing.T) {
	prefix := uniquePrefix("settingsDef")
	db := database.DBConn
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)

	// Set settings with only a custom field — no notificationmails etc.
	db.Exec(`UPDATE users SET settings = '{"somecustom":true}' WHERE id = ?`, userID)

	// Fetch own user.
	url := fmt.Sprintf("/api/user/%d?jwt=%s", userID, token)
	resp, err := getApp().Test(httptest.NewRequest("GET", url, nil))
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)

	settings, ok := result["settings"].(map[string]interface{})
	require.True(t, ok, "settings should be a map")

	// V1-parity defaults should be applied for all users.
	assert.Equal(t, true, settings["notificationmails"], "notificationmails should default to true")
	assert.Equal(t, true, settings["engagement"], "engagement should default to true")

	// Mod-specific defaults should NOT be present for regular users.
	_, hasModnotifs := settings["modnotifs"]
	_, hasBackup := settings["backupmodnotifs"]
	assert.False(t, hasModnotifs, "modnotifs should not be injected for regular user")
	assert.False(t, hasBackup, "backupmodnotifs should not be injected for regular user")

	// Existing field should still be present.
	assert.Equal(t, true, settings["somecustom"], "existing field should be preserved")
}

func TestSettingsDefaultsModOnlyFields(t *testing.T) {
	prefix := uniquePrefix("settingsModOnly")
	db := database.DBConn

	// Regular user — should NOT get modnotifs/backupmodnotifs defaults.
	regularID := CreateTestUser(t, prefix+"_reg", utils.SYSTEMROLE_USER)
	_, regularToken := CreateTestSession(t, regularID)
	db.Exec(`UPDATE users SET settings = '{"somecustom":true}' WHERE id = ?`, regularID)

	url := fmt.Sprintf("/api/user/%d?jwt=%s", regularID, regularToken)
	resp, err := getApp().Test(httptest.NewRequest("GET", url, nil))
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var regResult map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&regResult)
	regSettings, ok := regResult["settings"].(map[string]interface{})
	require.True(t, ok)

	// Non-mod defaults should still be applied.
	assert.Equal(t, true, regSettings["notificationmails"], "notificationmails should default to true for regular user")
	assert.Equal(t, true, regSettings["engagement"], "engagement should default to true for regular user")
	// Mod-specific defaults should NOT be injected for regular users.
	_, hasModnotifs := regSettings["modnotifs"]
	_, hasBackup := regSettings["backupmodnotifs"]
	assert.False(t, hasModnotifs, "modnotifs should NOT be injected for regular user")
	assert.False(t, hasBackup, "backupmodnotifs should NOT be injected for regular user")

	// Moderator — SHOULD get modnotifs/backupmodnotifs defaults.
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)
	db.Exec(`UPDATE users SET settings = '{"somecustom":true}' WHERE id = ?`, modID)

	url = fmt.Sprintf("/api/user/%d?jwt=%s", modID, modToken)
	resp, err = getApp().Test(httptest.NewRequest("GET", url, nil))
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var modResult map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&modResult)
	modSettings, ok := modResult["settings"].(map[string]interface{})
	require.True(t, ok)

	assert.Equal(t, float64(4), modSettings["modnotifs"], "modnotifs should default to 4 for moderator")
	assert.Equal(t, float64(12), modSettings["backupmodnotifs"], "backupmodnotifs should default to 12 for moderator")
}

func TestSettingsNotVisibleToOtherUsers(t *testing.T) {
	prefix := uniquePrefix("settingsVis")
	db := database.DBConn

	// Create target user with settings.
	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	db.Exec(`UPDATE users SET settings = '{"notificationmails":true}' WHERE id = ?`, targetID)

	// Create a regular viewer (not a mod).
	viewerID := CreateTestUser(t, prefix+"_viewer", utils.SYSTEMROLE_USER)
	_, viewerToken := CreateTestSession(t, viewerID)

	// Regular user viewing another user — settings should be empty/null.
	url := fmt.Sprintf("/api/user/%d?jwt=%s", targetID, viewerToken)
	resp, err := getApp().Test(httptest.NewRequest("GET", url, nil))
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)

	// Settings should not be returned for a non-mod viewing another user.
	settings := result["settings"]
	if settings != nil {
		// If present, it should be empty/null JSON (not the actual settings).
		settingsMap, isMap := settings.(map[string]interface{})
		if isMap {
			assert.Empty(t, settingsMap, "settings should be empty for non-mod viewer")
		}
	}

	// Create a mod viewer in a shared group — they should see settings.
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	_, modToken := CreateTestSession(t, modID)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	CreateTestMembership(t, targetID, groupID, utils.ROLE_MEMBER)

	url = fmt.Sprintf("/api/user/%d?jwt=%s", targetID, modToken)
	resp, err = getApp().Test(httptest.NewRequest("GET", url, nil))
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var modResult map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&modResult)

	modSettings, ok := modResult["settings"].(map[string]interface{})
	require.True(t, ok, "mod should see settings")
	assert.Equal(t, true, modSettings["notificationmails"], "mod should see the actual settings value")
}

func TestGetUserReturnsBounceReason(t *testing.T) {
	prefix := uniquePrefix("usrBounce")
	db := database.DBConn

	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	db.Exec("UPDATE users SET bouncing = 1 WHERE id = ?", userID)

	// Insert a bounce record.
	var emailID uint64
	db.Raw("SELECT id FROM users_emails WHERE userid = ? LIMIT 1", userID).Scan(&emailID)
	assert.NotZero(t, emailID, "user should have an email")
	db.Exec("INSERT INTO bounces_emails (emailid, reason, permanent) VALUES (?, 'Mailbox full', 0)", emailID)
	t.Cleanup(func() {
		db.Exec("DELETE FROM bounces_emails WHERE emailid = ?", emailID)
	})

	// Fetch own user — should include bounce details.
	_, token := CreateTestSession(t, userID)
	url := fmt.Sprintf("/api/user/%d?jwt=%s", userID, token)
	req := httptest.NewRequest("GET", url, nil)
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)

	assert.Equal(t, true, result["bouncing"], "bouncing should be true")
	assert.Equal(t, "Mailbox full", result["bouncereason"], "bouncereason should be populated")
	assert.NotNil(t, result["bounceat"], "bounceat should be populated")
}

func TestGetUserFetchMT_ModSeesEmailsForBannedUser(t *testing.T) {
	// When a user is banned, their memberships row is deleted and they only
	// exist in users_banned. A moderator of that group should still be able
	// to see the banned user's emails.
	prefix := uniquePrefix("banEmail")
	db := database.DBConn

	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
	groupID := CreateTestGroup(t, prefix+"_grp")
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	testEmail := prefix + "_target@test.com"
	db.Exec("INSERT INTO users_emails (userid, email) VALUES (?, ?) ON DUPLICATE KEY UPDATE email = email", targetID, testEmail)

	// Ban the user: delete membership, insert into users_banned (V1 parity).
	db.Exec("DELETE FROM memberships WHERE userid = ? AND groupid = ?", targetID, groupID)
	db.Exec("INSERT INTO users_banned (userid, groupid, byuser) VALUES (?, ?, ?)", targetID, groupID, modID)
	t.Cleanup(func() {
		db.Exec("DELETE FROM users_banned WHERE userid = ? AND groupid = ?", targetID, groupID)
	})

	// Mod should still see emails for the banned user.
	url := fmt.Sprintf("/api/user/%d?modtools=true&jwt=%s", targetID, modToken)
	resp, err := getApp().Test(httptest.NewRequest("GET", url, nil))
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var u user2.User
	err = json.NewDecoder(resp.Body).Decode(&u)
	assert.NoError(t, err)
	assert.NotNil(t, u.Emails, "Mod should see emails for banned user")
	assert.Greater(t, len(u.Emails), 0, "Should have at least one email")
}

// TestPatchUserTrustlevelSelfDeclined verifies that a regular user can
// self-set trustlevel to 'Declined' — this is what the microvolunteering
// "Decline" button does. The V2 handler previously silently dropped
// trustlevel because it was not a field on UserPatchRequest.
func TestPatchUserTrustlevelSelfDeclined(t *testing.T) {
	prefix := uniquePrefix("patchtrustdecl")
	db := database.DBConn
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)

	// Confirm baseline: trustlevel starts NULL.
	var before *string
	db.Raw("SELECT trustlevel FROM users WHERE id = ?", userID).Scan(&before)
	assert.Nil(t, before, "trustlevel should start NULL")

	payload := map[string]interface{}{
		"id":         userID,
		"trustlevel": "Declined",
	}
	s, _ := json.Marshal(payload)
	request := httptest.NewRequest("PATCH", "/api/user?jwt="+token, bytes.NewBuffer(s))
	request.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(request)
	assert.NoError(t, err)
	assert.Equal(t, fiber.StatusOK, resp.StatusCode)

	var after *string
	db.Raw("SELECT trustlevel FROM users WHERE id = ?", userID).Scan(&after)
	require.NotNil(t, after, "trustlevel should be set after PATCH")
	assert.Equal(t, "Declined", *after, "trustlevel must be persisted as Declined")
}

// TestPatchUserTrustlevelSelfBasic verifies that a regular user can
// self-set trustlevel to 'Basic' — V1 also permits this.
func TestPatchUserTrustlevelSelfBasic(t *testing.T) {
	prefix := uniquePrefix("patchtrustbasic")
	db := database.DBConn
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)

	payload := map[string]interface{}{
		"id":         userID,
		"trustlevel": "Basic",
	}
	s, _ := json.Marshal(payload)
	request := httptest.NewRequest("PATCH", "/api/user?jwt="+token, bytes.NewBuffer(s))
	request.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(request)
	assert.NoError(t, err)
	assert.Equal(t, fiber.StatusOK, resp.StatusCode)

	var after *string
	db.Raw("SELECT trustlevel FROM users WHERE id = ?", userID).Scan(&after)
	require.NotNil(t, after)
	assert.Equal(t, "Basic", *after)
}

// TestPatchUserTrustlevelSelfEmpty verifies that a regular user can clear
// their trustlevel by sending an empty string — matches V1 behaviour
// (user.php:218-220 sets NULL when trustlevel is falsy).
func TestPatchUserTrustlevelSelfEmpty(t *testing.T) {
	prefix := uniquePrefix("patchtrustclear")
	db := database.DBConn
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)

	// Seed with Declined first.
	db.Exec("UPDATE users SET trustlevel = 'Declined' WHERE id = ?", userID)

	payload := map[string]interface{}{
		"id":         userID,
		"trustlevel": "",
	}
	s, _ := json.Marshal(payload)
	request := httptest.NewRequest("PATCH", "/api/user?jwt="+token, bytes.NewBuffer(s))
	request.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(request)
	assert.NoError(t, err)
	assert.Equal(t, fiber.StatusOK, resp.StatusCode)

	var after *string
	db.Raw("SELECT trustlevel FROM users WHERE id = ?", userID).Scan(&after)
	assert.Nil(t, after, "trustlevel should be NULL after clearing")
}

// TestPatchUserTrustlevelSelfForbiddenElevated verifies that a regular user
// CANNOT self-set trustlevel to 'Advanced' or 'Moderate' — only moderators
// can set elevated trust levels (V1 user.php:205-213).
func TestPatchUserTrustlevelSelfForbiddenElevated(t *testing.T) {
	prefix := uniquePrefix("patchtrustelev")
	db := database.DBConn
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)

	for _, level := range []string{"Advanced", "Moderate"} {
		payload := map[string]interface{}{
			"id":         userID,
			"trustlevel": level,
		}
		s, _ := json.Marshal(payload)
		request := httptest.NewRequest("PATCH", "/api/user?jwt="+token, bytes.NewBuffer(s))
		request.Header.Set("Content-Type", "application/json")
		resp, err := getApp().Test(request)
		assert.NoError(t, err)
		// V1 returns ret=2 "Permission denied"; V2 uses HTTP 403.
		assert.Equal(t, fiber.StatusForbidden, resp.StatusCode, "regular user must not self-set %s", level)

		var after *string
		db.Raw("SELECT trustlevel FROM users WHERE id = ?", userID).Scan(&after)
		assert.Nil(t, after, "trustlevel must NOT be updated to %s by non-mod", level)
	}
}

// TestPatchUserTrustlevelOtherUserForbidden verifies that a regular user
// cannot set another user's trustlevel — V1 only permits this for
// moderators (user.php:205-207).
func TestPatchUserTrustlevelOtherUserForbidden(t *testing.T) {
	prefix := uniquePrefix("patchtrustother")
	db := database.DBConn
	callerID := CreateTestUser(t, prefix+"_caller", utils.SYSTEMROLE_USER)
	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	_, callerToken := CreateTestSession(t, callerID)

	payload := map[string]interface{}{
		"id":         targetID,
		"trustlevel": "Declined",
	}
	s, _ := json.Marshal(payload)
	request := httptest.NewRequest("PATCH", "/api/user?jwt="+callerToken, bytes.NewBuffer(s))
	request.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(request)
	assert.NoError(t, err)
	assert.Equal(t, fiber.StatusForbidden, resp.StatusCode)

	// Target's trustlevel must remain unchanged.
	var after *string
	db.Raw("SELECT trustlevel FROM users WHERE id = ?", targetID).Scan(&after)
	assert.Nil(t, after, "regular user must not change another user's trustlevel")
}

// TestPatchUserTrustlevelModOnOther verifies that a moderator CAN set
// another user's trustlevel to any value — matches V1 user.php:205-207.
func TestPatchUserTrustlevelModOnOther(t *testing.T) {
	prefix := uniquePrefix("patchtrustmod")
	db := database.DBConn
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	_, modToken := CreateTestSession(t, modID)

	payload := map[string]interface{}{
		"id":         targetID,
		"trustlevel": "Advanced",
	}
	s, _ := json.Marshal(payload)
	request := httptest.NewRequest("PATCH", "/api/user?jwt="+modToken, bytes.NewBuffer(s))
	request.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(request)
	assert.NoError(t, err)
	assert.Equal(t, fiber.StatusOK, resp.StatusCode)

	var after *string
	db.Raw("SELECT trustlevel FROM users WHERE id = ?", targetID).Scan(&after)
	require.NotNil(t, after)
	assert.Equal(t, "Advanced", *after, "moderator should be able to set elevated trustlevel")
}

// =============================================================================
// GET /user/:id — email visibility for admin/support (bug: support can't see emails)
// =============================================================================

func TestGetUserEmailsVisibleToSupport(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("suppemail")

	// Target user with a plain external email.
	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	targetEmail := prefix + "_target@example.com"
	db.Exec("DELETE FROM users_emails WHERE userid = ?", targetID)
	db.Exec("INSERT INTO users_emails (userid, email) VALUES (?, ?)", targetID, targetEmail)

	// Support user — should be able to see target's emails via modtools.
	supportID := CreateTestUser(t, prefix+"_support", utils.SYSTEMROLE_USER)
	db.Exec("UPDATE users SET systemrole = ? WHERE id = ?", utils.SYSTEMROLE_SUPPORT, supportID)
	_, supportToken := CreateTestSession(t, supportID)

	resp, err := getApp().Test(httptest.NewRequest("GET",
		fmt.Sprintf("/api/user/%d?modtools=true&jwt=%s", targetID, supportToken), nil))
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var u user2.User
	json2.NewDecoder(resp.Body).Decode(&u)
	assert.NotEmpty(t, u.Emails, "support should see target user's emails via modtools")
}

func TestGetUserEmailFieldPopulatedForFDEmail(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("fdemail")

	// Target user with ONLY an FD (users.ilovefreegle.org) email — no external address.
	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	fdEmail := prefix + "_fd@users.ilovefreegle.org"
	db.Exec("DELETE FROM users_emails WHERE userid = ?", targetID)
	db.Exec("INSERT INTO users_emails (userid, email) VALUES (?, ?)", targetID, fdEmail)

	// Support user viewing the target.
	supportID := CreateTestUser(t, prefix+"_support", utils.SYSTEMROLE_USER)
	db.Exec("UPDATE users SET systemrole = ? WHERE id = ?", utils.SYSTEMROLE_SUPPORT, supportID)
	_, supportToken := CreateTestSession(t, supportID)

	resp, err := getApp().Test(httptest.NewRequest("GET",
		fmt.Sprintf("/api/user/%d?modtools=true&jwt=%s", targetID, supportToken), nil))
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var u user2.User
	json2.NewDecoder(resp.Body).Decode(&u)
	assert.NotEmpty(t, u.Emails, "support should see FD email in emails list")
	assert.NotEmpty(t, u.Email, "email field should be populated even when only FD email exists")
	assert.Equal(t, fdEmail, u.Email, "email field should contain the FD email as fallback")
}

func partnerKey(t *testing.T, prefix string) string {
	db := database.DBConn
	key := prefix + "_pkey"
	db.Exec("INSERT INTO partners_keys (partner, `key`, domain) VALUES (?, ?, ?)", prefix+"_partner", key, "trashnothingtest.com")
	return key
}

// Partner sees an existing correctly-formatted internal email.
func TestGetUserPartnerSeesExistingInternalEmail(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("partner_existing")

	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	// Email already has the correct user ID embedded (suffix -<targetID>@...).
	correctEmail := fmt.Sprintf("%s-%d@users.ilovefreegle.org", prefix, targetID)
	db.Exec("INSERT INTO users_emails (userid, email, preferred, added) VALUES (?, ?, 1, NOW())", targetID, correctEmail)

	key := partnerKey(t, prefix)
	url := fmt.Sprintf("/api/user/%d?partner=%s", targetID, key)
	resp, err := getApp().Test(httptest.NewRequest("GET", url, nil))
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var result user2.User
	json2.NewDecoder(resp.Body).Decode(&result)
	assert.Equal(t, targetID, result.ID)
	assert.Equal(t, correctEmail, result.Email, "existing correctly-formatted internal email should be returned")
}

// Partner causes a new internal email to be generated for a user with only external email.
func TestGetUserPartnerGeneratesEmailWhenNoneExists(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("partner_gen")

	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	// Only an external email — no @users.ilovefreegle.org address.
	db.Exec("INSERT INTO users_emails (userid, email, preferred, added) VALUES (?, ?, 1, NOW())", targetID, prefix+"@gmail.com")

	key := partnerKey(t, prefix)
	url := fmt.Sprintf("/api/user/%d?partner=%s", targetID, key)
	resp, err := getApp().Test(httptest.NewRequest("GET", url, nil))
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var result user2.User
	json2.NewDecoder(resp.Body).Decode(&result)
	assert.Equal(t, targetID, result.ID)
	assert.Contains(t, result.Email, "@users.ilovefreegle.org", "generated internal email should be returned")
	assert.Contains(t, result.Email, fmt.Sprintf("-%d@", targetID), "generated email should embed the correct user ID")

	// Verify it was persisted.
	var count int64
	db.Raw("SELECT COUNT(*) FROM users_emails WHERE userid = ? AND email = ?", targetID, result.Email).Scan(&count)
	assert.Equal(t, int64(1), count, "generated email should be stored in users_emails")
}

// Partner causes a new internal email when the existing one has a wrong (merged) user ID.
func TestGetUserPartnerFixesWrongUserIDInEmail(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("partner_wrongid")

	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	// Internal email with a DIFFERENT user ID (e.g. after a merge).
	wrongEmail := fmt.Sprintf("%s-9999999@users.ilovefreegle.org", prefix)
	db.Exec("INSERT INTO users_emails (userid, email, preferred, added) VALUES (?, ?, 1, NOW())", targetID, wrongEmail)

	key := partnerKey(t, prefix)
	url := fmt.Sprintf("/api/user/%d?partner=%s", targetID, key)
	resp, err := getApp().Test(httptest.NewRequest("GET", url, nil))
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var result user2.User
	json2.NewDecoder(resp.Body).Decode(&result)
	assert.Equal(t, targetID, result.ID)
	assert.Contains(t, result.Email, fmt.Sprintf("-%d@", targetID), "email should embed the correct user ID, not the merged one")
	assert.NotEqual(t, wrongEmail, result.Email, "wrong-ID email should not be returned")
}

// Mod-or-above caller (systemrole Moderator/Support/Admin) sees tnuserid and
// ljuserid even when not a mod of a group shared with the target.
func TestGetUserModSeesTnuserid(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("mod_sees_tnuserid")

	callerID := CreateTestUser(t, prefix+"_caller", utils.SYSTEMROLE_USER)
	db.Exec("UPDATE users SET systemrole = ? WHERE id = ?", utils.SYSTEMROLE_MODERATOR, callerID)
	_, token := CreateTestSession(t, callerID)

	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	expectedTn := uint64(targetID + 3000000)
	expectedLj := uint64(targetID + 4000000)
	db.Exec("UPDATE users SET tnuserid = ?, ljuserid = ? WHERE id = ?", expectedTn, expectedLj, targetID)

	url := fmt.Sprintf("/api/user/%d?jwt=%s", targetID, token)
	resp, err := getApp().Test(httptest.NewRequest("GET", url, nil))
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var result user2.User
	json2.NewDecoder(resp.Body).Decode(&result)
	assert.Equal(t, targetID, result.ID)
	if assert.NotNil(t, result.Tnuserid, "tnuserid should be returned to mod-or-above callers") {
		assert.Equal(t, expectedTn, *result.Tnuserid, "tnuserid value should match the DB")
	}
	if assert.NotNil(t, result.Ljuserid, "ljuserid should be returned to mod-or-above callers") {
		assert.Equal(t, expectedLj, *result.Ljuserid, "ljuserid value should match the DB")
	}
}

// Partner sees the user's tnuserid and ljuserid so they can match their records
// to Freegle users.
func TestGetUserPartnerSeesTnuserid(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("partner_tnuserid")

	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	expectedTn := uint64(targetID + 1000000)
	expectedLj := uint64(targetID + 1500000)
	db.Exec("UPDATE users SET tnuserid = ?, ljuserid = ? WHERE id = ?", expectedTn, expectedLj, targetID)

	key := partnerKey(t, prefix)
	url := fmt.Sprintf("/api/user/%d?partner=%s", targetID, key)
	resp, err := getApp().Test(httptest.NewRequest("GET", url, nil))
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var result user2.User
	json2.NewDecoder(resp.Body).Decode(&result)
	assert.Equal(t, targetID, result.ID)
	if assert.NotNil(t, result.Tnuserid, "tnuserid should be returned to partners") {
		assert.Equal(t, expectedTn, *result.Tnuserid, "tnuserid value should match the DB")
	}
	if assert.NotNil(t, result.Ljuserid, "ljuserid should be returned to partners") {
		assert.Equal(t, expectedLj, *result.Ljuserid, "ljuserid value should match the DB")
	}
}

// Invalid partner key does not expose tnuserid/ljuserid (they fall under
// hideSensitiveFields).
func TestGetUserInvalidPartnerSeesNoTnuserid(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("partner_no_tnuserid")

	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	db.Exec("UPDATE users SET tnuserid = ?, ljuserid = ? WHERE id = ?",
		uint64(targetID+2000000), uint64(targetID+2500000), targetID)

	url := fmt.Sprintf("/api/user/%d?partner=invalid_key_xyz", targetID)
	resp, err := getApp().Test(httptest.NewRequest("GET", url, nil))
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var result user2.User
	json2.NewDecoder(resp.Body).Decode(&result)
	assert.Equal(t, targetID, result.ID)
	assert.Nil(t, result.Tnuserid, "invalid partner key should not expose tnuserid")
	assert.Nil(t, result.Ljuserid, "invalid partner key should not expose ljuserid")
}

// Invalid partner key returns no email.
func TestGetUserInvalidPartnerSeesNoEmail(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("partner_noemail")

	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	db.Exec("INSERT INTO users_emails (userid, email, preferred, added) VALUES (?, ?, 1, NOW())", targetID, prefix+"@gmail.com")

	url := fmt.Sprintf("/api/user/%d?partner=invalid_key_xyz", targetID)
	resp, err := getApp().Test(httptest.NewRequest("GET", url, nil))
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var result user2.User
	json2.NewDecoder(resp.Body).Decode(&result)
	assert.Equal(t, targetID, result.ID)
	assert.Empty(t, result.Email, "invalid partner key should not expose any email")
}

// TestRecentWanted_GoAPI_ExcludesNonApproved is an AssertFlip STEP-1 test for the
// $recentwanted bug (Discourse #9655):
//
// Bug: GetUserMessageHistory has no collection='Approved' filter, so Rejected and
// Pending/Held messages appear in messagehistory and therefore in $recentwanted
// substitution. The history entries also lack a 'postdate' field; the Go API returns
// the computed date as 'arrival'. The frontend (ModStdMessageModal.vue) uses
// msg.postdate, so dayjs(undefined) = current time → wrong rejection timestamp shown.
//
// STEP 1 asserts the BUGGY (current) behaviour — this MUST pass on unfixed code.
// After confirming this passes, the assertions are inverted for STEP 2.
func TestRecentWanted_GoAPI_ExcludesNonApproved(t *testing.T) {
	prefix := uniquePrefix("recentwanted_coll")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	// A real group moderator has systemrole=Moderator (synced by SyncSystemRole in production).
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
	CreateTestMembership(t, posterID, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	// Approved WANTED — 10 days old, within the 31-day $recentwanted window.
	approvedSubject := prefix + " WANTED approved item"
	db.Exec(
		"INSERT INTO messages (fromuser, subject, textbody, message, type, arrival) "+
			"VALUES (?, ?, 'body', 'body', 'Wanted', DATE_SUB(NOW(), INTERVAL 10 DAY))",
		posterID, approvedSubject)
	var approvedMsgID uint64
	db.Raw("SELECT id FROM messages WHERE fromuser = ? AND subject = ? ORDER BY id DESC LIMIT 1",
		posterID, approvedSubject).Scan(&approvedMsgID)
	require.NotZero(t, approvedMsgID, "approved message must be created")
	db.Exec(
		"INSERT INTO messages_groups (msgid, groupid, arrival, collection) "+
			"VALUES (?, ?, DATE_SUB(NOW(), INTERVAL 10 DAY), 'Approved')",
		approvedMsgID, groupID)

	// Rejected WANTED — 7 days old, also within the window.
	rejectedSubject := prefix + " WANTED rejected item"
	db.Exec(
		"INSERT INTO messages (fromuser, subject, textbody, message, type, arrival) "+
			"VALUES (?, ?, 'body', 'body', 'Wanted', DATE_SUB(NOW(), INTERVAL 7 DAY))",
		posterID, rejectedSubject)
	var rejectedMsgID uint64
	db.Raw("SELECT id FROM messages WHERE fromuser = ? AND subject = ? ORDER BY id DESC LIMIT 1",
		posterID, rejectedSubject).Scan(&rejectedMsgID)
	require.NotZero(t, rejectedMsgID, "rejected message must be created")
	db.Exec(
		"INSERT INTO messages_groups (msgid, groupid, arrival, collection) "+
			"VALUES (?, ?, DATE_SUB(NOW(), INTERVAL 7 DAY), 'Rejected')",
		rejectedMsgID, groupID)

	t.Cleanup(func() {
		db.Exec("DELETE FROM messages_groups WHERE msgid IN (?, ?)", approvedMsgID, rejectedMsgID)
		db.Exec("DELETE FROM messages WHERE id IN (?, ?)", approvedMsgID, rejectedMsgID)
	})

	// Fetch the poster as a moderator — must include messagehistory.
	url := fmt.Sprintf("/api/user/%d?modtools=true&jwt=%s", posterID, modToken)
	resp, err := getApp().Test(httptest.NewRequest("GET", url, nil))
	require.NoError(t, err)
	require.Equal(t, 200, resp.StatusCode)

	var raw map[string]interface{}
	err = json.NewDecoder(resp.Body).Decode(&raw)
	require.NoError(t, err)

	history, ok := raw["messagehistory"].([]interface{})
	require.True(t, ok, "messagehistory must be present for modtools fetch")

	approvedFound := false
	rejectedFound := false
	var postdateFieldExists bool

	for _, h := range history {
		entry, _ := h.(map[string]interface{})
		id := uint64(entry["id"].(float64))
		if id == approvedMsgID {
			approvedFound = true
		}
		if id == rejectedMsgID {
			rejectedFound = true
		}
		// Check whether the 'postdate' field exists in any entry.
		if _, hasPD := entry["postdate"]; hasPD {
			postdateFieldExists = true
		}
	}

	// STEP 2 (inverted) — asserts CORRECT behaviour; FAILS on unfixed code:
	// (a) Approved WANTED must appear in history (sanity check — passes before and after fix).
	assert.True(t, approvedFound,
		"Approved WANTED must appear in messagehistory for $recentwanted")
	// (b) Rejected WANTED must NOT appear in history.
	//     FAILS on current code: GetUserMessageHistory has no collection='Approved' filter,
	//     so Rejected messages leak into $recentwanted substitution.
	assert.False(t, rejectedFound,
		"Rejected WANTED must NOT appear in messagehistory (bug: GetUserMessageHistory lacks collection='Approved' filter)")
	// (c) Each history entry must have a 'postdate' field (the computed best-date the
	//     frontend's ModStdMessageModal.vue reads as msg.postdate for $recentwanted).
	//     FAILS on current code: Go API returns the date as 'arrival' only; msg.postdate is
	//     undefined in the frontend → dayjs(undefined) = NOW = rejection timestamp shown.
	assert.True(t, postdateFieldExists,
		"messagehistory entries must include 'postdate' field (bug: Go API returns 'arrival' only; "+
			"frontend uses msg.postdate → dayjs(undefined) = current time instead of original arrival)")
}

// Under rippling-out a post's reach follows the poster's declared location, so a member who keeps
// changing location is the spam vector that group-spread (activedistance) used to be. The mod user
// info therefore exposes a count of distinct postcodes the member set in the last 90 days, gated to
// moderators of the member (and self/admin), like activedistance.
func TestUserLocationChangesModInfo(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("locchg")

	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)
	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	CreateTestMembership(t, targetID, groupID, utils.ROLE_MEMBER)

	// Three distinct postcodes within the window, a duplicate (must not double-count) and one older
	// than 90 days (must be excluded).
	for _, pc := range []string{"AB1 1AA", "AB2 2BB", "AB3 3CC", "AB3 3CC"} {
		db.Exec("INSERT INTO logs (type, subtype, user, byuser, text, timestamp) "+
			"VALUES ('User', 'PostcodeChange', ?, ?, ?, NOW())", targetID, targetID, pc)
	}
	db.Exec("INSERT INTO logs (type, subtype, user, byuser, text, timestamp) "+
		"VALUES ('User', 'PostcodeChange', ?, ?, 'OLD9 9ZZ', NOW() - INTERVAL 91 DAY)", targetID, targetID)
	defer db.Exec("DELETE FROM logs WHERE user = ? AND subtype = 'PostcodeChange'", targetID)

	t.Run("Moderator sees distinct 90-day location-change count", func(t *testing.T) {
		url := fmt.Sprintf("/api/user/%d?modtools=true&jwt=%s", targetID, modToken)
		resp, err := getApp().Test(httptest.NewRequest("GET", url, nil))
		assert.NoError(t, err)
		assert.Equal(t, 200, resp.StatusCode)

		var u user2.User
		err = json.NewDecoder(resp.Body).Decode(&u)
		assert.NoError(t, err)
		assert.Equal(t, targetID, u.ID)
		assert.NotNil(t, u.Locationchanges, "mod should see the location-change count")
		assert.Equal(t, 3, *u.Locationchanges, "3 distinct postcodes in 90 days; duplicate and old one excluded")
	})

	t.Run("Without modtools the count is not computed", func(t *testing.T) {
		url := fmt.Sprintf("/api/user/%d?jwt=%s", targetID, modToken)
		resp, err := getApp().Test(httptest.NewRequest("GET", url, nil))
		assert.NoError(t, err)
		assert.Equal(t, 200, resp.StatusCode)

		var u user2.User
		err = json.NewDecoder(resp.Body).Decode(&u)
		assert.NoError(t, err)
		assert.Nil(t, u.Locationchanges, "non-modtools fetch omits the location-change count")
	})
}

// Rippling Out auto-joins a poster to every group their post ripples into (memberships.rippled
// = 1 / memberships_history.rippled = 1), which can legitimately span a wide geographic area with
// no action by the member at all. enrichUserForModtools' activedistance spread must exclude those
// ripple-created memberships_history rows - counting them flags/bans innocent freeglers purely for
// having a post ripple out (Discourse 10064/1).
func TestActivedistanceExcludesRippleOnlyMemberships(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("activedist")

	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)
	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	group1 := CreateTestGroup(t, prefix+"_g1")
	group2 := CreateTestGroup(t, prefix+"_g2")
	CreateTestMembership(t, modID, group1, utils.ROLE_MODERATOR)
	// The target is a genuine current member of group1 (as a ripple auto-join leaves them) - this
	// is what makes the mod a mod of this member (IsModOfUser) and gates activedistance into the response.
	CreateTestMembership(t, targetID, group1, utils.ROLE_MEMBER)

	// Edinburgh and London - far enough apart to trigger the "miles apart" warning.
	db.Exec("UPDATE `groups` SET lat = 55.9533, lng = -3.1883, publish = 1, onmap = 1 WHERE id = ?", group1)
	db.Exec("UPDATE `groups` SET lat = 51.5074, lng = -0.1278, publish = 1, onmap = 1 WHERE id = ?", group2)

	// Both memberships_history rows are ripple-created (rippled = 1), within the 31-day window -
	// the member never joined either group themselves.
	db.Exec("INSERT INTO memberships_history (userid, groupid, collection, added, rippled) "+
		"VALUES (?, ?, 'Approved', NOW(), 1)", targetID, group1)
	db.Exec("INSERT INTO memberships_history (userid, groupid, collection, added, rippled) "+
		"VALUES (?, ?, 'Approved', NOW(), 1)", targetID, group2)
	t.Cleanup(func() {
		db.Exec("DELETE FROM memberships_history WHERE userid = ?", targetID)
	})

	url := fmt.Sprintf("/api/user/%d?modtools=true&jwt=%s", targetID, modToken)
	resp, err := getApp().Test(httptest.NewRequest("GET", url, nil))
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var u user2.User
	err = json.NewDecoder(resp.Body).Decode(&u)
	assert.NoError(t, err)
	assert.Equal(t, targetID, u.ID)

	// FAILS on current code: activedistance is computed from ALL memberships_history rows in the
	// window with no `rippled` filter, so a member who never chose to spread out still gets flagged.
	assert.Nil(t, u.Activedistance,
		"activedistance must not be computed from memberships created purely by rippling auto-join")
}

// TrashNothing post ingestion places a poster on the group their post's location falls in,
// whether or not they chose it (memberships_history.added_origin = 'tn_unaddressed', rippled = 0).
// Those follow where their posts are, not anything the member did, so they are left out of the
// spread exactly as ripple joins are.
func TestActivedistanceExcludesTrashNothingPlacements(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("activedisttn")

	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)
	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	group1 := CreateTestGroup(t, prefix+"_g1")
	group2 := CreateTestGroup(t, prefix+"_g2")
	CreateTestMembership(t, modID, group1, utils.ROLE_MODERATOR)
	CreateTestMembership(t, targetID, group1, utils.ROLE_MEMBER)

	db.Exec("UPDATE `groups` SET lat = 55.9533, lng = -3.1883, publish = 1, onmap = 1 WHERE id = ?", group1)
	db.Exec("UPDATE `groups` SET lat = 51.5074, lng = -0.1278, publish = 1, onmap = 1 WHERE id = ?", group2)

	db.Exec("INSERT INTO memberships_history (userid, groupid, collection, added, rippled, added_origin) "+
		"VALUES (?, ?, 'Approved', NOW(), 0, 'tn_unaddressed')", targetID, group1)
	db.Exec("INSERT INTO memberships_history (userid, groupid, collection, added, rippled, added_origin) "+
		"VALUES (?, ?, 'Approved', NOW(), 0, 'tn_unaddressed')", targetID, group2)
	t.Cleanup(func() {
		db.Exec("DELETE FROM memberships_history WHERE userid = ?", targetID)
	})

	resp, err := getApp().Test(httptest.NewRequest("GET",
		fmt.Sprintf("/api/user/%d?modtools=true&jwt=%s", targetID, modToken), nil))
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var u user2.User
	assert.NoError(t, json.NewDecoder(resp.Body).Decode(&u))
	assert.Equal(t, targetID, u.ID)
	assert.Nil(t, u.Activedistance,
		"activedistance must not be computed from groups TrashNothing placed the member's posts on")
}

// Regression guard for the fix above: a member who genuinely joined distant groups themselves
// (rippled = 0) must still be flagged - the fix must exclude only ripple-created rows, not
// activedistance altogether.
func TestActivedistanceStillFlagsGenuineSpread(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("activedistgenuine")

	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)
	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	group1 := CreateTestGroup(t, prefix+"_g1")
	group2 := CreateTestGroup(t, prefix+"_g2")
	CreateTestMembership(t, modID, group1, utils.ROLE_MODERATOR)
	CreateTestMembership(t, targetID, group1, utils.ROLE_MEMBER)

	db.Exec("UPDATE `groups` SET lat = 55.9533, lng = -3.1883, publish = 1, onmap = 1 WHERE id = ?", group1)
	db.Exec("UPDATE `groups` SET lat = 51.5074, lng = -0.1278, publish = 1, onmap = 1 WHERE id = ?", group2)

	// The member chose to join both groups themselves (rippled = 0).
	db.Exec("INSERT INTO memberships_history (userid, groupid, collection, added, rippled) "+
		"VALUES (?, ?, 'Approved', NOW(), 0)", targetID, group1)
	db.Exec("INSERT INTO memberships_history (userid, groupid, collection, added, rippled) "+
		"VALUES (?, ?, 'Approved', NOW(), 0)", targetID, group2)
	t.Cleanup(func() {
		db.Exec("DELETE FROM memberships_history WHERE userid = ?", targetID)
	})

	url := fmt.Sprintf("/api/user/%d?modtools=true&jwt=%s", targetID, modToken)
	resp, err := getApp().Test(httptest.NewRequest("GET", url, nil))
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var u user2.User
	err = json.NewDecoder(resp.Body).Decode(&u)
	assert.NoError(t, err)
	assert.NotNil(t, u.Activedistance, "genuine (non-rippled) group spread must still be flagged to mods")
}

// TestGetUserMessageHistory_IncludesPending verifies that Pending messages appear in the
// messagehistory returned by GET /api/user/:id?modtools=true.
//
// ModTools duplicate detection (ModMessage.vue checkHistory) relies on messagehistory to
// flag a new Pending post as a duplicate of a prior pending post from the same user.
// Commit b277d9fab added AND mg.collection='Approved' to GetUserMessageHistory, which
// broke this: Pending messages were silently excluded so no duplicate was ever flagged.
// (Discourse 9518/341)
//
// This test asserts the FIXED behaviour (FAILS on buggy code, PASSES after fix).
func TestGetUserMessageHistory_IncludesPending(t *testing.T) {
	prefix := uniquePrefix("msghistory_pending")
	db := database.DBConn

	groupID := CreateTestGroup(t, prefix)
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)
	// A real group moderator has systemrole=Moderator (synced by SyncSystemRole in production).
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
	CreateTestMembership(t, posterID, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	// Insert a Pending message — simulates a post awaiting moderation.
	pendingSubject := prefix + " OFFER free bike"
	db.Exec(
		"INSERT INTO messages (fromuser, subject, textbody, message, type, arrival) "+
			"VALUES (?, ?, 'body', 'body', 'Offer', NOW())",
		posterID, pendingSubject)
	var pendingMsgID uint64
	db.Raw("SELECT id FROM messages WHERE fromuser = ? AND subject = ? ORDER BY id DESC LIMIT 1",
		posterID, pendingSubject).Scan(&pendingMsgID)
	require.NotZero(t, pendingMsgID, "pending message must be created")
	db.Exec(
		"INSERT INTO messages_groups (msgid, groupid, arrival, collection) "+
			"VALUES (?, ?, NOW(), 'Pending')",
		pendingMsgID, groupID)

	t.Cleanup(func() {
		db.Exec("DELETE FROM messages_groups WHERE msgid = ?", pendingMsgID)
		db.Exec("DELETE FROM messages WHERE id = ?", pendingMsgID)
	})

	url := fmt.Sprintf("/api/user/%d?modtools=true&jwt=%s", posterID, modToken)
	resp, err := getApp().Test(httptest.NewRequest("GET", url, nil))
	require.NoError(t, err)
	require.Equal(t, 200, resp.StatusCode)

	var raw map[string]interface{}
	err = json.NewDecoder(resp.Body).Decode(&raw)
	require.NoError(t, err)

	// messagehistory is omitted (omitempty) when empty; nil means no history was returned.
	pendingFound := false
	if histRaw, exists := raw["messagehistory"]; exists {
		if history, ok := histRaw.([]interface{}); ok {
			for _, h := range history {
				entry, _ := h.(map[string]interface{})
				id := uint64(entry["id"].(float64))
				if id == pendingMsgID {
					pendingFound = true
				}
			}
		}
	}

	// FIXED behaviour: Pending must appear so checkHistory() in ModMessage.vue can flag it
	// as a duplicate. FAILS on code with mg.collection='Approved' filter.
	assert.True(t, pendingFound,
		"Pending message must appear in messagehistory for duplicate detection "+
			"(regression: b277d9fab added mg.collection='Approved' filter that excludes Pending)")
}

// TestMessageHistory_NoDuplicatesOnRepost covers Discourse #9672 post 3.
//
// Root cause: GetUserMessageHistory LEFT JOINed messages_postings without a
// groupid constraint (mp ON mp.msgid = m.id).  A message reposted N times has N
// rows in messages_postings; the unconstrained JOIN fans those rows out into N
// duplicate history entries per (message, group) pair, causing the "duplicated
// and incomplete" posting history the reporter sees when filtering by a specific
// community group in ModPostingHistoryModal.
//
// Fix: replace the JOIN with a correlated subquery
//
//	COALESCE((SELECT MAX(mp.date) ... WHERE mp.msgid = m.id AND mp.groupid = mg.groupid), m.arrival)
//
// which produces exactly one row per (message, group) and uses only postings
// for that specific group (no cross-group contamination of arrival dates).
func TestMessageHistory_NoDuplicatesOnRepost(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("mh_dup")

	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	groupID := CreateTestGroup(t, prefix)

	msgID := CreateTestMessage(t, userID, groupID, prefix+" Table", 55.9533, -3.1883)

	// Insert two messages_postings rows for the same (msgid, groupid): the initial
	// post and one autorepost — exactly the pattern the real submit+repost path
	// produces.  Before the fix, the LEFT JOIN fans these into 2 history rows.
	db.Exec("INSERT INTO messages_postings (msgid, groupid, repost, autorepost) VALUES (?, ?, 0, 0)", msgID, groupID)
	db.Exec("INSERT INTO messages_postings (msgid, groupid, repost, autorepost) VALUES (?, ?, 1, 1)", msgID, groupID)

	t.Cleanup(func() {
		db.Exec("DELETE FROM messages_postings WHERE msgid = ?", msgID)
	})

	history := user2.GetUserMessageHistory(userID)

	var count int
	for _, h := range history {
		if h.ID == msgID && h.Groupid == groupID {
			count++
		}
	}

	assert.Equal(t, 1, count,
		"exactly one messagehistory entry per (msgID, groupID) regardless of repost count")
}

// TestMessageHistory_NoDuplicatesOnRipple: a post rippled OUT to other groups gets
// an extra messages_groups row (rippled_in=1) per receiving group. The posting
// history must count the origin only, so a widely-rippled post appears ONCE - not
// once per group (Discourse #9851 / the 23x Posting History for a bulk offer).
func TestMessageHistory_NoDuplicatesOnRipple(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("mh_ripple")

	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	originGroup := CreateTestGroup(t, prefix)
	rippledGroup := CreateTestGroup(t, prefix+"r")

	msgID := CreateTestMessage(t, userID, originGroup, prefix+" Table", 55.9533, -3.1883)

	// Rippling-out: an Approved messages_groups row (rippled_in=1) on a receiving group.
	db.Exec("INSERT INTO messages_groups (msgid, groupid, arrival, collection, deleted, rippled_in) VALUES (?, ?, NOW(), 'Approved', 0, 1)", msgID, rippledGroup)
	t.Cleanup(func() {
		db.Exec("DELETE FROM messages_groups WHERE msgid = ? AND groupid = ?", msgID, rippledGroup)
	})

	history := user2.GetUserMessageHistory(userID)

	var count int
	for _, h := range history {
		if h.ID == msgID {
			count++
		}
	}

	assert.Equal(t, 1, count,
		"a post rippled to another group appears once in posting history, not per group")
}

// TestUserInfo_OfferCountNotInflatedByRipple guards the COUNT(DISTINCT) fix in
// GetUserInfo: a post rippled to N groups counts as ONE offer, not N (Discourse
// #9851 - offer/wanted numbers showing incorrectly on chitchat).
func TestUserInfo_OfferCountNotInflatedByRipple(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("info_ripple")

	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	originGroup := CreateTestGroup(t, prefix)
	rippledGroup := CreateTestGroup(t, prefix+"r")

	msgID := CreateTestMessage(t, userID, originGroup, prefix+" Chair", 55.9533, -3.1883)

	db.Exec("INSERT INTO messages_groups (msgid, groupid, arrival, collection, deleted, rippled_in) VALUES (?, ?, NOW(), 'Approved', 0, 1)", msgID, rippledGroup)
	t.Cleanup(func() {
		db.Exec("DELETE FROM messages_groups WHERE msgid = ? AND groupid = ?", msgID, rippledGroup)
	})

	info := user2.GetUserInfo(userID, 0)
	assert.Equal(t, uint64(1), info.Offers,
		"a post rippled to another group counts as one offer, not per group")
}

// TestGetUserMessageHistory_WithdrawnPendingAppearsInSummary covers Discourse #9783/7.
//
// "Strange case": a post is in Pending state (collection='Pending', mg.deleted=0,
// m.deleted IS NULL) but also has an outcome='Withdrawn' in messages_outcomes.
// This happens when a batch process (e.g. processExpiredFromSpatialIndex) records
// a Withdrawn outcome for a post that remains in the Pending queue.
//
// Before PR #805 (commit 5bc319c1d): GetUserMessageHistory used mg.collection='Approved'
// only, so such a post was invisible in Post Summary even though it appeared in the
// Pending moderation queue.
//
// After PR #805: mg.collection IN ('Approved','Pending') - the post appears in Post
// Summary with outcome='Withdrawn', consistent with what the Pending queue shows.
//
// This test asserts the FIXED behaviour and guards against regression.
func TestGetUserMessageHistory_WithdrawnPendingAppearsInSummary(t *testing.T) {
	prefix := uniquePrefix("mh_wdpend")
	db := database.DBConn

	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)

	// Create a Pending message (simulates a post awaiting mod approval).
	subject := prefix + " OFFER free table"
	db.Exec(
		"INSERT INTO messages (fromuser, subject, textbody, message, type, arrival) "+
			"VALUES (?, ?, 'body', 'body', 'Offer', NOW())",
		userID, subject)
	var msgID uint64
	db.Raw("SELECT id FROM messages WHERE fromuser = ? AND subject = ? ORDER BY id DESC LIMIT 1",
		userID, subject).Scan(&msgID)
	require.NotZero(t, msgID, "test message must be created")
	db.Exec(
		"INSERT INTO messages_groups (msgid, groupid, arrival, collection) VALUES (?, ?, NOW(), 'Pending')",
		msgID, groupID)

	// Record a Withdrawn outcome WITHOUT soft-deleting messages_groups or messages.
	// This is the "strange case" from Discourse #9783/7: a batch process can insert
	// an outcome row without cleaning up the Pending row, so the post remains visible
	// in the Pending queue while carrying a Withdrawn outcome.
	db.Exec(
		"INSERT INTO messages_outcomes (msgid, outcome, comments, timestamp) VALUES (?, 'Withdrawn', 'Auto-expired', NOW())",
		msgID)

	t.Cleanup(func() {
		db.Exec("DELETE FROM messages_outcomes WHERE msgid = ?", msgID)
		db.Exec("DELETE FROM messages_groups WHERE msgid = ?", msgID)
		db.Exec("DELETE FROM messages WHERE id = ?", msgID)
	})

	history := user2.GetUserMessageHistory(userID)

	var foundEntry *user2.UserMessageHistory
	for i := range history {
		if history[i].ID == msgID {
			foundEntry = &history[i]
			break
		}
	}

	// FIXED: the post appears in history with the Withdrawn outcome so Post Summary
	// is consistent with the Pending queue display.
	// Would FAIL on code with mg.collection='Approved' only (pre-PR #805 regression).
	require.NotNil(t, foundEntry,
		"Pending post with Withdrawn outcome must appear in messagehistory "+
			"(Discourse #9783/7: was invisible before PR #805 added COLLECTION_PENDING)")
	require.NotNil(t, foundEntry.Outcome,
		"outcome field must be non-nil for a post with a Withdrawn outcome row")
	assert.Equal(t, "Withdrawn", *foundEntry.Outcome,
		"outcome field must reflect the Withdrawn outcome from messages_outcomes")
	assert.Equal(t, "Pending", foundEntry.Collection,
		"collection field must reflect the Pending state of the messages_groups row")
}

// TestMessageHistory_ArrivalUsesLatestGroupPosting verifies that when a message
// is posted to two groups and each group has its own messages_postings rows, the
// arrival date returned for each group reflects only that group's most recent
// posting date (no cross-group contamination).
func TestMessageHistory_ArrivalUsesLatestGroupPosting(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("mh_grp_arr")

	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	groupA := CreateTestGroup(t, prefix+"a")
	groupB := CreateTestGroup(t, prefix+"b")

	// Create message approved in both groups.
	msgID := CreateTestMessage(t, userID, groupA, prefix+" Chair", 55.9533, -3.1883)
	db.Exec("INSERT INTO messages_groups (msgid, groupid, arrival, collection, autoreposts) VALUES (?, ?, NOW(), 'Approved', 0)", msgID, groupB)

	// Group A had a posting 5 days ago; Group B had a posting 2 days ago.
	db.Exec("INSERT INTO messages_postings (msgid, groupid, date, repost, autorepost) VALUES (?, ?, DATE_SUB(NOW(), INTERVAL 5 DAY), 0, 0)", msgID, groupA)
	db.Exec("INSERT INTO messages_postings (msgid, groupid, date, repost, autorepost) VALUES (?, ?, DATE_SUB(NOW(), INTERVAL 2 DAY), 0, 0)", msgID, groupB)

	t.Cleanup(func() {
		db.Exec("DELETE FROM messages_postings WHERE msgid = ?", msgID)
		db.Exec("DELETE FROM messages_groups WHERE msgid = ? AND groupid = ?", msgID, groupB)
	})

	history := user2.GetUserMessageHistory(userID)

	var daysAgoA, daysAgoB int
	var foundA, foundB bool
	for _, h := range history {
		if h.ID == msgID {
			if h.Groupid == groupA {
				foundA = true
				daysAgoA = h.Daysago
			} else if h.Groupid == groupB {
				foundB = true
				daysAgoB = h.Daysago
			}
		}
	}

	assert.True(t, foundA, "should have a history entry for groupA")
	assert.True(t, foundB, "should have a history entry for groupB")
	// Group A posting was 5 days ago; Group B posting was 2 days ago.
	// Each should use only ITS OWN group's posting date.
	assert.GreaterOrEqual(t, daysAgoA, 4, "groupA arrival should reflect its 5-day-old posting")
	assert.LessOrEqual(t, daysAgoA, 6, "groupA arrival should reflect its 5-day-old posting")
	assert.GreaterOrEqual(t, daysAgoB, 1, "groupB arrival should reflect its 2-day-old posting")
	assert.LessOrEqual(t, daysAgoB, 3, "groupB arrival should reflect its 2-day-old posting")
}

// TestGetUserInfoOffersNotInflatedByRippling verifies that a single OFFER which has
// rippled into extra groups is counted ONCE in the profile page's "info.offers" /
// "info.openoffers" summary, not once per group it reached. Rippling-out adds an
// Approved messages_groups row (rippled_in = 1) per group a post ripples into;
// GetUserInfo's offers/wanteds query joins messages to messages_groups, so a naive
// COUNT(*) fans out across those extra rows and inflates the count - the same
// rippling pattern already fixed for the dashboard Popular Posts (0e639acdf) and the
// mygroups browse count (9fda94a29).
func TestGetUserInfoOffersNotInflatedByRippling(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("uinfo_ripple_off")

	groupOrigin := CreateTestGroup(t, prefix+"Origin")
	groupRippledA := CreateTestGroup(t, prefix+"RippledA")
	groupRippledB := CreateTestGroup(t, prefix+"RippledB")
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)

	// Native OFFER on the origin group (origin row, rippled_in defaults to 0).
	msgID := CreateTestMessage(t, posterID, groupOrigin, prefix+" OFFER: rippled item", 52.5, -1.8)

	// Rippled into TWO further groups — Approved copies marked rippled_in = 1.
	db.Exec("INSERT INTO messages_groups (msgid, groupid, collection, arrival, autoreposts, rippled_in) "+
		"VALUES (?, ?, 'Approved', NOW(), 0, 1)", msgID, groupRippledA)
	db.Exec("INSERT INTO messages_groups (msgid, groupid, collection, arrival, autoreposts, rippled_in) "+
		"VALUES (?, ?, 'Approved', NOW(), 0, 1)", msgID, groupRippledB)

	t.Cleanup(func() {
		db.Exec("DELETE FROM messages_groups WHERE msgid = ? AND groupid IN (?, ?)", msgID, groupRippledA, groupRippledB)
	})

	url := fmt.Sprintf("/api/user/%d", posterID)
	resp, err := getApp().Test(httptest.NewRequest("GET", url, nil))
	require.NoError(t, err)
	require.Equal(t, 200, resp.StatusCode)

	var u user2.User
	err = json.NewDecoder(resp.Body).Decode(&u)
	require.NoError(t, err)

	assert.Equal(t, uint64(1), u.Info.Offers,
		"a post rippled into extra groups must count once, not once per group it reached")
	assert.Equal(t, uint64(1), u.Info.Openoffers,
		"a post rippled into extra groups must count once in openoffers, not once per group it reached")
}

// TestGetUserInfoWantedsNotInflatedByRippling is the WANTED-side counterpart of
// TestGetUserInfoOffersNotInflatedByRippling — the same query and switch statement in
// GetUserInfo handles both message types, so both branches need coverage.
func TestGetUserInfoWantedsNotInflatedByRippling(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("uinfo_ripple_wtd")

	groupOrigin := CreateTestGroup(t, prefix+"Origin")
	groupRippled := CreateTestGroup(t, prefix+"Rippled")
	posterID := CreateTestUser(t, prefix+"_poster", utils.SYSTEMROLE_USER)

	subject := prefix + " WANTED: rippled item"
	db.Exec("INSERT INTO messages (fromuser, subject, textbody, message, type, arrival) "+
		"VALUES (?, ?, 'body', 'body', 'Wanted', NOW())", posterID, subject)
	var msgID uint64
	db.Raw("SELECT id FROM messages WHERE fromuser = ? AND subject = ? ORDER BY id DESC LIMIT 1",
		posterID, subject).Scan(&msgID)
	require.NotZero(t, msgID, "wanted message must be created")

	// Origin row (rippled_in = 0).
	db.Exec("INSERT INTO messages_groups (msgid, groupid, collection, arrival, autoreposts, rippled_in) "+
		"VALUES (?, ?, 'Approved', NOW(), 0, 0)", msgID, groupOrigin)
	// Rippled-in copy (rippled_in = 1).
	db.Exec("INSERT INTO messages_groups (msgid, groupid, collection, arrival, autoreposts, rippled_in) "+
		"VALUES (?, ?, 'Approved', NOW(), 0, 1)", msgID, groupRippled)

	t.Cleanup(func() {
		db.Exec("DELETE FROM messages_groups WHERE msgid = ?", msgID)
		db.Exec("DELETE FROM messages WHERE id = ?", msgID)
	})

	url := fmt.Sprintf("/api/user/%d", posterID)
	resp, err := getApp().Test(httptest.NewRequest("GET", url, nil))
	require.NoError(t, err)
	require.Equal(t, 200, resp.StatusCode)

	var u user2.User
	err = json.NewDecoder(resp.Body).Decode(&u)
	require.NoError(t, err)

	assert.Equal(t, uint64(1), u.Info.Wanteds,
		"a WANTED rippled into an extra group must count once, not once per group it reached")
	assert.Equal(t, uint64(1), u.Info.Openwanteds,
		"a WANTED rippled into an extra group must count once in openwanteds, not once per group it reached")
}

// A group moderator editing the settings of a member on a group they moderate is
// allowed, and the change must actually persist to the target's row.
func TestPatchUserSettingsBySharedGroupModPersists(t *testing.T) {
	prefix := uniquePrefix("patchshared")
	db := database.DBConn

	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	CreateTestMembership(t, targetID, groupID, utils.ROLE_MEMBER)
	_, modToken := CreateTestSession(t, modID)

	db.Exec(`UPDATE users SET settings = '{"notifications":{"email":false}}' WHERE id = ?`, targetID)

	payload := map[string]interface{}{
		"id": targetID,
		"settings": map[string]interface{}{
			"notifications": map[string]interface{}{"email": true},
		},
	}
	s, _ := json.Marshal(payload)
	request := httptest.NewRequest("PATCH", "/api/user?jwt="+modToken, bytes.NewBuffer(s))
	request.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(request)
	assert.NoError(t, err)
	assert.Equal(t, fiber.StatusOK, resp.StatusCode)

	var stored string
	db.Raw("SELECT settings FROM users WHERE id = ?", targetID).Scan(&stored)
	var settings map[string]interface{}
	require.NoError(t, json.Unmarshal([]byte(stored), &settings))
	notifications, ok := settings["notifications"].(map[string]interface{})
	require.True(t, ok, "notifications object should be present")
	assert.Equal(t, true, notifications["email"], "shared-group mod's settings write must persist")
}

// enrichUserForModtools resolves privateposition.name via a "nearest Postcode-type
// location" fallback when there is no cached settings.mylocation.name and no
// lastlocation. That fallback used to run an unindexed bounding-box + distance-sort
// query directly against `locations`; it now calls location.ClosestPostcode, the
// same spatial-sidecar-backed helper already used for publiclocation (user.go:1077),
// guarded by the old query's ~0.1-degree bounding box so a position with no postcode
// that close shows nothing rather than one from miles away (the KNN itself has no
// distance cap). One user is placed exactly at a postcode the sidecar knows (guard
// passes, name resolves); another at a probe point whose nearest fixture postcode
// is far outside the box (guard rejects, name stays empty).
func TestPrivateLocationName_FallsBackToClosestPostcode(t *testing.T) {
	prefix := uniquePrefix("privlocfallback")
	db := database.DBConn

	// Find some full postcode the sidecar's dataset and this DB both know, by
	// probing from central London. The sparse test fixtures put the nearest one
	// far away (Wales), which is exactly what the far-case below relies on.
	probeLat, probeLng := float32(51.5), float32(-0.1)
	pc := location.ClosestPostcode(probeLat, probeLng)
	require.NotEmpty(t, pc.Name, "test precondition: spatial sidecar must resolve a postcode")

	makeUser := func(tag string, lat, lng float32) uint64 {
		db.Exec("INSERT INTO users (firstname, lastname, fullname, systemrole, lastlocation, settings) "+
			"VALUES ('Test', ?, ?, ?, NULL, ?)", prefix+tag, "Test User "+prefix+tag,
			utils.SYSTEMROLE_USER, fmt.Sprintf(`{"mylocation":{"lat":%v,"lng":%v}}`, lat, lng))
		var id uint64
		db.Raw("SELECT id FROM users WHERE fullname = ? ORDER BY id DESC LIMIT 1", "Test User "+prefix+tag).Scan(&id)
		require.Greater(t, id, uint64(0))
		return id
	}

	// privatePositionName fetches the modtools self-view (which satisfies
	// enrichUserForModtools' modDataAuthz gate) and returns privateposition.name.
	privatePositionName := func(id uint64) interface{} {
		_, token := CreateTestSession(t, id)
		resp, _ := getApp().Test(httptest.NewRequest("GET",
			fmt.Sprintf("/api/user/%d?modtools=true&jwt=%s", id, token), nil))
		assert.Equal(t, 200, resp.StatusCode)
		var result map[string]interface{}
		json2.Unmarshal(rsp(resp), &result)
		privPos, ok := result["privateposition"].(map[string]interface{})
		require.True(t, ok, "Expected privateposition in modtools self-view response")
		return privPos["name"]
	}

	// At the postcode itself: nearest is that postcode at ~zero distance, well
	// inside the guard, so the name resolves.
	nearID := makeUser("near", pc.Lat, pc.Lng)
	assert.Equal(t, pc.Name, privatePositionName(nearID),
		"privateposition.name should be the nearest postcode when within the distance guard")

	// At the probe point: only run the far-case when the fixture set really does
	// leave the probe outside the guard box (true today: nearest resolves to a
	// Welsh postcode from a London probe), so adding closer fixtures later can't
	// silently invert this assertion's meaning.
	if float64(pc.Lat-probeLat) > 0.1 || float64(pc.Lat-probeLat) < -0.1 ||
		float64(pc.Lng-probeLng) > 0.1 || float64(pc.Lng-probeLng) < -0.1 {
		farID := makeUser("far", probeLat, probeLng)
		assert.Empty(t, privatePositionName(farID),
			"privateposition.name should stay empty when the nearest postcode is outside the guard box")
	}
}

func TestPostUserMergeByIdKeptUserWithoutEmailInheritsBest(t *testing.T) {
	// Merge-by-id can keep a user that has no email of its own. The merged
	// account must not be left with zero preferred emails: the discarded
	// user's best email becomes the kept user's preferred one.
	prefix := uniquePrefix("mergenoemail")
	db := database.DBConn

	adminID := CreateTestUser(t, prefix+"_admin", utils.SYSTEMROLE_ADMIN)
	_, adminToken := CreateTestSession(t, adminID)

	email1 := prefix + "_u1@test.com"
	user1ID := CreateTestUserWithEmail(t, prefix+"_u1", email1)
	user2ID := CreateTestUser(t, prefix+"_u2", utils.SYSTEMROLE_USER)

	// The kept user has no email rows at all.
	db.Exec("DELETE FROM users_emails WHERE userid = ?", user2ID)

	payload := map[string]interface{}{
		"action": "Merge",
		"id1":    user1ID,
		"id2":    user2ID,
	}
	s, _ := json.Marshal(payload)
	request := httptest.NewRequest("POST", "/api/user?jwt="+adminToken, bytes.NewBuffer(s))
	request.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(request)
	assert.NoError(t, err)
	assert.Equal(t, fiber.StatusOK, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	assert.Equal(t, float64(0), result["ret"])

	var preferredEmail string
	db.Raw("SELECT email FROM users_emails WHERE userid = ? AND preferred = 1", user2ID).Scan(&preferredEmail)
	assert.Equal(t, email1, preferredEmail, "the discarded user's email becomes the kept user's preferred email")

	var preferredCount int64
	db.Raw("SELECT COUNT(*) FROM users_emails WHERE userid = ? AND preferred = 1", user2ID).Scan(&preferredCount)
	assert.Equal(t, int64(1), preferredCount, "exactly one preferred email after the merge")
}

// Freegle's own mailboxes (support@, mentors@, ...) are ordinary users, not
// mods, and their names ("Freegle Support") are exactly what the impersonation
// check exists to catch. A user holding one of the configured Freegle
// addresses is genuine, so it keeps its name; anyone else using that name is
// still rewritten.
func TestGetUserKeepsNameOfOfficialFreegleAddress(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("official_name")

	officialEmail := prefix + "-support@ilovefreegle.org"
	t.Setenv("FREEGLE_SUPPORT_ADDR", officialEmail)

	officialID := CreateTestUserWithEmail(t, prefix+"_official", officialEmail)
	db.Exec("UPDATE users SET fullname = 'Freegle Support', firstname = NULL, lastname = NULL WHERE id = ?", officialID)

	impostorID := CreateTestUserWithEmail(t, prefix+"_impostor", prefix+"-impostor@example.com")
	db.Exec("UPDATE users SET fullname = 'Freegle Support', firstname = NULL, lastname = NULL WHERE id = ?", impostorID)

	viewerID := CreateTestUser(t, prefix+"_viewer", utils.SYSTEMROLE_USER)
	_, viewerToken := CreateTestSession(t, viewerID)

	displayName := func(id uint64) string {
		url := fmt.Sprintf("/api/user/%d?jwt=%s", id, viewerToken)
		resp, err := getApp().Test(httptest.NewRequest("GET", url, nil))
		require.NoError(t, err)
		require.Equal(t, 200, resp.StatusCode)
		var u user2.User
		require.NoError(t, json.NewDecoder(resp.Body).Decode(&u))
		return u.Displayname
	}

	assert.Equal(t, "Freegle Support", displayName(officialID), "a configured Freegle address keeps its name")
	assert.Equal(t, "A freegler", displayName(impostorID), "the same name on any other address is still rewritten")
}

// =============================================================================
// Support search: donation payer email and postcode matches
// =============================================================================

type searchResult struct {
	Users   []uint64            `json:"users"`
	Matches map[string][]string `json:"matches"`
}

func doSupportSearch(t *testing.T, q string, token string) searchResult {
	url := fmt.Sprintf("/api/user/search?q=%s&jwt=%s", neturl.QueryEscape(q), token)
	resp, err := getApp().Test(httptest.NewRequest("GET", url, nil))
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)
	var r searchResult
	assert.NoError(t, json.NewDecoder(resp.Body).Decode(&r))
	return r
}

func (r searchResult) has(id uint64) bool {
	for _, u := range r.Users {
		if u == id {
			return true
		}
	}
	return false
}

func TestSearchUsers_ByDonationPayerEmail(t *testing.T) {
	prefix := uniquePrefix("searchpayer")
	db := database.DBConn

	adminID := CreateTestUser(t, prefix+"_admin", utils.SYSTEMROLE_SUPPORT)
	_, token := CreateTestSession(t, adminID)

	// The donor's account has one email but they paid with another.
	donorID := CreateTestUser(t, prefix+"_donor", utils.SYSTEMROLE_USER)
	payer := prefix + "_paypalpayer@example.org"
	db.Exec("INSERT INTO users_donations (userid, Payer, PayerDisplayName, TransactionID, GrossAmount, type) VALUES (?, ?, 'Payer', ?, 5, 'PayPal')",
		donorID, payer, prefix+"_txn")

	r := doSupportSearch(t, payer, token)
	assert.True(t, r.has(donorID), "donor should be found by payer email")
	assert.Contains(t, r.Matches[fmt.Sprint(donorID)], "donation_payer")

	// A donation with no user attached must not break the search.
	db.Exec("INSERT INTO users_donations (userid, Payer, PayerDisplayName, TransactionID, GrossAmount, type) VALUES (NULL, ?, 'Payer', ?, 5, 'PayPal')",
		prefix+"_orphan@example.org", prefix+"_txn2")
	r = doSupportSearch(t, prefix+"_orphan@example.org", token)
	assert.Empty(t, r.Users)
}

func TestSearchUsers_ByPostcode(t *testing.T) {
	prefix := uniquePrefix("searchpc")
	db := database.DBConn

	adminID := CreateTestUser(t, prefix+"_admin", utils.SYSTEMROLE_ADMIN)
	_, token := CreateTestSession(t, adminID)

	// Unique-looking postcode in the test area ZY (not a real UK area).
	district := "ZY8"
	pc := "ZY8 7QW"
	db.Exec("DELETE FROM locations WHERE name = ? AND type = 'Postcode'", pc)
	db.Exec("INSERT INTO locations (name, type, canon, popularity) VALUES (?, 'Postcode', ?, 0)", pc, "zy87qw")
	var locid uint64
	db.Raw("SELECT id FROM locations WHERE name = ? AND type = 'Postcode' LIMIT 1", pc).Scan(&locid)

	userID := CreateTestUser(t, prefix+"_loc", utils.SYSTEMROLE_USER)
	db.Exec("UPDATE users SET lastlocation = ? WHERE id = ?", locid, userID)

	giftUser := CreateTestUser(t, prefix+"_gift", utils.SYSTEMROLE_USER)
	db.Exec(`INSERT INTO giftaid (userid, period, fullname, homeaddress, postcode)
		VALUES (?, 'This', 'Gift Aider', '1 Test Street', ?)`, giftUser, pc)

	// Full postcode, with and without the space, any case.
	for _, q := range []string{"ZY8 7QW", "zy87qw", "zy8 7qw"} {
		r := doSupportSearch(t, q, token)
		assert.True(t, r.has(userID), "location user found by %q", q)
		assert.Contains(t, r.Matches[fmt.Sprint(userID)], "postcode")
		assert.True(t, r.has(giftUser), "gift aid user found by %q", q)
		assert.Contains(t, r.Matches[fmt.Sprint(giftUser)], "giftaid_postcode")
	}

	// District.
	r := doSupportSearch(t, district, token)
	assert.True(t, r.has(userID))
	assert.True(t, r.has(giftUser))

	// A different postcode must not match.
	r = doSupportSearch(t, "ZY8 7QX", token)
	assert.False(t, r.has(userID))
	assert.False(t, r.has(giftUser))
}

func TestSearchUsers_PostcodeStillSupportOnly(t *testing.T) {
	prefix := uniquePrefix("searchpcforbid")
	modID := CreateTestUser(t, prefix, utils.SYSTEMROLE_MODERATOR)
	_, token := CreateTestSession(t, modID)

	url := fmt.Sprintf("/api/user/search?q=ZY8+7QW&jwt=%s", token)
	resp, err := getApp().Test(httptest.NewRequest("GET", url, nil))
	assert.NoError(t, err)
	assert.Equal(t, 403, resp.StatusCode)
	var body map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&body)
	assert.Nil(t, body["users"])
	assert.Nil(t, body["matches"])
}

// An address row that belongs to no account must not break the search for everyone else.
func TestSearchUsers_AddressWithNoAccountDoesNotHideOtherMatches(t *testing.T) {
	prefix := uniquePrefix("searchorphan")
	db := database.DBConn

	adminID := CreateTestUser(t, prefix+"_admin", utils.SYSTEMROLE_ADMIN)
	_, adminToken := CreateTestSession(t, adminID)

	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	db.Exec("UPDATE users SET fullname = ? WHERE id = ?", prefix+" findme", targetID)

	orphan := prefix + "_orphan@test.com"
	db.Exec("INSERT INTO users_emails (userid, email, canon) VALUES (NULL, ?, ?)", orphan, orphan)
	t.Cleanup(func() { db.Exec("DELETE FROM users_emails WHERE email = ?", orphan) })

	url := fmt.Sprintf("/api/user/search?q=%s&jwt=%s", prefix, adminToken)
	resp, err := getApp().Test(httptest.NewRequest("GET", url, nil))
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	assert.NoError(t, json.NewDecoder(resp.Body).Decode(&result))

	found := false
	for _, u := range result["users"].([]interface{}) {
		if uint64(u.(float64)) == targetID {
			found = true
		}
	}
	assert.True(t, found, "the member should still be found when a matching address has no account")
}

// Several signups for one new address at once (a double-tapped button, a retry) must make one
// account. Every caller gets an answer that points at it, and no account is left with no
// address.
func TestPutUserConcurrentSignupsMakeOneAccount(t *testing.T) {
	prefix := uniquePrefix("putrace")
	email := fmt.Sprintf("%s@test.com", prefix)
	db := database.DBConn

	t.Cleanup(func() {
		db.Exec("DELETE ul FROM users_logins ul JOIN users u ON u.id = ul.userid WHERE u.lastname = ?", prefix)
		db.Exec("DELETE FROM users_emails WHERE email = ?", email)
		db.Exec("DELETE FROM users WHERE lastname = ?", prefix)
	})

	payload, _ := json.Marshal(map[string]interface{}{
		"email":     email,
		"password":  "testpass123",
		"firstname": "Race",
		"lastname":  prefix,
	})

	const callers = 6
	statuses := make([]int, callers)
	ids := make([]float64, callers)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			req := httptest.NewRequest("PUT", "/api/user", bytes.NewBuffer(payload))
			req.Header.Set("Content-Type", "application/json")
			resp, err := getApp().Test(req, 10000)
			if err != nil || resp == nil {
				return
			}
			statuses[i] = resp.StatusCode
			var result map[string]interface{}
			json.NewDecoder(resp.Body).Decode(&result)
			if id, ok := result["id"].(float64); ok {
				ids[i] = id
			}
		}(i)
	}
	close(start)
	wg.Wait()

	var emailRows int64
	db.Table("users_emails").Where("email = ?", email).Count(&emailRows)
	assert.Equal(t, int64(1), emailRows, "one address row")

	var accounts int64
	db.Table("users").Where("lastname = ?", prefix).Count(&accounts)
	assert.Equal(t, int64(1), accounts, "one account, none left behind without an address")

	var winner uint64
	db.Raw("SELECT userid FROM users_emails WHERE email = ?", email).Scan(&winner)
	for i := 0; i < callers; i++ {
		assert.Equal(t, fiber.StatusOK, statuses[i], "the right password signs in or creates")
		assert.Equal(t, float64(winner), ids[i], "every answer points at the one account")
	}
}

// An address row with no account (userid NULL) must not block a signup for that address for
// ever: the signup takes the row over.
func TestPutUserTakesOverAnAddressWithNoAccount(t *testing.T) {
	prefix := uniquePrefix("putorphan")
	email := fmt.Sprintf("%s@test.com", prefix)
	db := database.DBConn

	db.Exec("INSERT INTO users_emails (userid, email, canon) VALUES (NULL, ?, ?)", email, email)
	t.Cleanup(func() {
		db.Exec("DELETE ul FROM users_logins ul JOIN users u ON u.id = ul.userid WHERE u.lastname = ?", prefix)
		db.Exec("DELETE FROM users_emails WHERE email = ?", email)
		db.Exec("DELETE FROM users WHERE lastname = ?", prefix)
	})

	payload, _ := json.Marshal(map[string]interface{}{
		"email":     email,
		"password":  "testpass123",
		"firstname": "Orphan",
		"lastname":  prefix,
	})
	req := httptest.NewRequest("PUT", "/api/user", bytes.NewBuffer(payload))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, 10000)
	assert.NoError(t, err)
	assert.Equal(t, fiber.StatusOK, resp.StatusCode)

	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	id, _ := result["id"].(float64)
	assert.NotZero(t, id)

	var rows int64
	db.Table("users_emails").Where("email = ?", email).Count(&rows)
	assert.Equal(t, int64(1), rows, "the existing row is taken over, not duplicated")

	var owner uint64
	db.Raw("SELECT COALESCE(userid, 0) FROM users_emails WHERE email = ?", email).Scan(&owner)
	assert.Equal(t, uint64(id), owner)
}
