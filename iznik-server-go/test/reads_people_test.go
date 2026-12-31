package test

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	json2 "encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/freegle/iznik-server-go/amp"
	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/location"
	"github.com/freegle/iznik-server-go/misc"
	"github.com/freegle/iznik-server-go/utils"
	"github.com/gofiber/fiber/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// What the API shows about members and communities to people who are not their moderators.

func getJSONAs(t *testing.T, path string, token string) (int, map[string]interface{}) {
	if token != "" {
		sep := "?"
		if strings.Contains(path, "?") {
			sep = "&"
		}
		path += sep + "jwt=" + token
	}
	resp, err := getApp().Test(httptest.NewRequest("GET", path, nil), -1)
	require.NoError(t, err)
	var body map[string]interface{}
	json2.Unmarshal(rsp(resp), &body)
	return resp.StatusCode, body
}

func createGroupAlert(t *testing.T, createdby uint64, groupid *uint64, subject string) uint64 {
	db := database.DBConn
	db.Exec("INSERT INTO alerts (createdby, groupid, `from`, `to`, subject, text, html, created) VALUES (?, ?, 'Support', 'Mods', ?, 'Alert text', '<p>Alert text</p>', NOW())",
		createdby, groupid, subject)
	var id uint64
	db.Raw("SELECT id FROM alerts WHERE subject = ? ORDER BY id DESC LIMIT 1", subject).Scan(&id)
	require.NotZero(t, id)
	return id
}

func TestReadsPeople_AlertIsReadOnlyBySenderSupportAndItsModerators(t *testing.T) {
	prefix := uniquePrefix("rp_alert")
	groupID := CreateTestGroup(t, prefix)
	otherGroup := CreateTestGroup(t, prefix+"_other")
	supportID := CreateTestUser(t, prefix+"_support", utils.SYSTEMROLE_SUPPORT)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	otherModID := CreateTestUser(t, prefix+"_othermod", utils.SYSTEMROLE_MODERATOR)
	CreateTestMembership(t, otherModID, otherGroup, utils.ROLE_MODERATOR)
	memberID := CreateTestUser(t, prefix+"_member", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, memberID, groupID, utils.ROLE_MEMBER)

	alertID := createGroupAlert(t, supportID, &groupID, prefix+"_one")
	path := fmt.Sprintf("/api/modtools/alert/%d", alertID)

	code, _ := getJSONAs(t, path, "")
	assert.Equal(t, fiber.StatusForbidden, code, "logged out")
	code, _ = getJSONAs(t, path, getToken(t, memberID))
	assert.Equal(t, fiber.StatusForbidden, code, "a member of the community")
	code, _ = getJSONAs(t, path, getToken(t, otherModID))
	assert.Equal(t, fiber.StatusForbidden, code, "a moderator of another community")

	code, body := getJSONAs(t, path, getToken(t, modID))
	assert.Equal(t, 200, code, "a moderator of the community")
	assert.Equal(t, prefix+"_one", body["alert"].(map[string]interface{})["subject"])
	code, _ = getJSONAs(t, path, getToken(t, supportID))
	assert.Equal(t, 200, code, "Support")

	// An alert to every community is for every moderator.
	allID := createGroupAlert(t, supportID, nil, prefix+"_all")
	code, _ = getJSONAs(t, fmt.Sprintf("/api/modtools/alert/%d", allID), getToken(t, otherModID))
	assert.Equal(t, 200, code, "any moderator, for an alert to all communities")
	code, _ = getJSONAs(t, fmt.Sprintf("/api/modtools/alert/%d", allID), getToken(t, memberID))
	assert.Equal(t, fiber.StatusForbidden, code, "a member, for an alert to all communities")

	// The sender can always read their own.
	senderID := CreateTestUser(t, prefix+"_sender", utils.SYSTEMROLE_USER)
	ownID := createGroupAlert(t, senderID, &otherGroup, prefix+"_own")
	code, _ = getJSONAs(t, fmt.Sprintf("/api/modtools/alert/%d", ownID), getToken(t, senderID))
	assert.Equal(t, 200, code, "the sender")
}

func putUserEmail(t *testing.T, email string, token string) (int, map[string]interface{}) {
	s, _ := json2.Marshal(map[string]interface{}{"email": email})
	path := "/api/user"
	if token != "" {
		path += "?jwt=" + token
	}
	req := httptest.NewRequest("PUT", path, bytes.NewBuffer(s))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	require.NoError(t, err)
	var body map[string]interface{}
	json2.Unmarshal(rsp(resp), &body)
	return resp.StatusCode, body
}

func TestReadsPeople_SignupWithAnExistingAddressGivesTheIdOnlyToModerators(t *testing.T) {
	prefix := uniquePrefix("rp_putuser")
	email := prefix + "@example.com"
	existingID := CreateTestUserWithEmail(t, prefix+"_existing", email)

	memberID := CreateTestUser(t, prefix+"_member", utils.SYSTEMROLE_USER)
	code, body := putUserEmail(t, email, getToken(t, memberID))
	assert.Equal(t, fiber.StatusConflict, code)
	assert.Nil(t, body["id"], "an ordinary member is not told whose address it is")

	groupID := CreateTestGroup(t, prefix)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	code, body = putUserEmail(t, email, getToken(t, modID))
	assert.Equal(t, 200, code)
	assert.Equal(t, float64(existingID), body["id"], "a community moderator adding a member gets the id")
}

func TestReadsPeople_OtherMembersMembershipsAreForModeratorsOnly(t *testing.T) {
	prefix := uniquePrefix("rp_memb")
	groupID := CreateTestGroup(t, prefix)
	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, targetID, groupID, utils.ROLE_MEMBER)
	strangerID := CreateTestUser(t, prefix+"_stranger", utils.SYSTEMROLE_USER)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)

	for _, q := range []string{"", "?modtools=true"} {
		path := fmt.Sprintf("/api/user/%d%s", targetID, q)

		_, body := getJSONAs(t, path, getToken(t, strangerID))
		assert.Empty(t, body["memberships"], "a stranger %s", q)

		_, body = getJSONAs(t, path, getToken(t, modID))
		assert.NotEmpty(t, body["memberships"], "a moderator of the member %s", q)

		_, body = getJSONAs(t, path, getToken(t, targetID))
		assert.NotEmpty(t, body["memberships"], "the member %s", q)
	}

	// Batch fetch with modtools as well.
	resp, _ := getApp().Test(httptest.NewRequest("GET", fmt.Sprintf("/api/user/%d,%d?modtools=true&jwt=%s", targetID, modID, getToken(t, strangerID)), nil), -1)
	var users []map[string]interface{}
	json2.Unmarshal(rsp(resp), &users)
	for _, u := range users {
		assert.Empty(t, u["memberships"], "a stranger, batch")
	}
}

func TestReadsPeople_MicroActionListForAGroupNeedsItsModerator(t *testing.T) {
	prefix := uniquePrefix("rp_micro")
	groupID := CreateTestGroup(t, prefix)
	memberID := CreateTestUser(t, prefix+"_member", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, memberID, groupID, utils.ROLE_MEMBER)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)

	path := fmt.Sprintf("/api/microvolunteering?list=true&groupid=%d", groupID)
	code, _ := getJSONAs(t, path, getToken(t, memberID))
	assert.Equal(t, fiber.StatusForbidden, code)
	code, _ = getJSONAs(t, path, getToken(t, modID))
	assert.Equal(t, 200, code)
}

func TestReadsPeople_StoredFullNameIsShownOnlyToTheMemberAndTheirModerators(t *testing.T) {
	prefix := uniquePrefix("rp_name")
	db := database.DBConn
	groupID := CreateTestGroup(t, prefix)
	targetID := CreateTestUser(t, prefix+"_target", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, targetID, groupID, utils.ROLE_MEMBER)
	stored := "'" + prefix + "@example.com'"
	db.Exec("UPDATE users SET fullname = ? WHERE id = ?", stored, targetID)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	strangerID := CreateTestUser(t, prefix+"_stranger", utils.SYSTEMROLE_USER)

	path := fmt.Sprintf("/api/user/%d", targetID)
	for name, token := range map[string]string{"logged out": "", "a stranger": getToken(t, strangerID)} {
		_, body := getJSONAs(t, path, token)
		assert.NotContains(t, fmt.Sprint(body["fullname"]), "@", name)
		assert.Equal(t, body["displayname"], body["fullname"], name)
	}
	_, body := getJSONAs(t, path, getToken(t, modID))
	assert.Equal(t, stored, body["fullname"], "a moderator of the member")
	_, body = getJSONAs(t, path, getToken(t, targetID))
	assert.Equal(t, stored, body["fullname"], "the member")

	// A partner gets what it got before.
	partnerKey := "key-" + prefix
	db.Exec("INSERT INTO partners_keys (partner, `key`) VALUES (?, ?)", prefix+"_partner", partnerKey)
	defer db.Exec("DELETE FROM partners_keys WHERE `key` = ?", partnerKey)
	_, body = getJSONAs(t, path+"?partner="+partnerKey, "")
	assert.Equal(t, stored, body["fullname"], "a partner")

	// Batch fetch.
	resp, _ := getApp().Test(httptest.NewRequest("GET", fmt.Sprintf("/api/user/%d,%d", targetID, modID), nil), -1)
	var users []map[string]interface{}
	json2.Unmarshal(rsp(resp), &users)
	require.Len(t, users, 2)
	for _, u := range users {
		assert.NotContains(t, fmt.Sprint(u["fullname"]), "@")
	}
}

func TestReadsPeople_DeletedMembersNameIsNotShownToOthers(t *testing.T) {
	prefix := uniquePrefix("rp_deleted")
	targetID := CreateDeletedTestUser(t, prefix)

	_, body := getJSONAs(t, fmt.Sprintf("/api/user/%d", targetID), "")
	want := fmt.Sprintf("Deleted User #%d", targetID)
	assert.Equal(t, want, body["displayname"])
	assert.Equal(t, want, body["fullname"])
	assert.NotContains(t, fmt.Sprint(body), prefix)
}

func TestReadsPeople_BounceDetailsAreForTheMemberAndTheirModerators(t *testing.T) {
	prefix := uniquePrefix("rp_bounce")
	db := database.DBConn
	groupID := CreateTestGroup(t, prefix)
	email := prefix + "@example.com"
	targetID := CreateTestUserWithEmail(t, prefix+"_target", email)
	CreateTestMembership(t, targetID, groupID, utils.ROLE_MEMBER)
	db.Exec("UPDATE users SET bouncing = 1 WHERE id = ?", targetID)
	var emailID uint64
	db.Raw("SELECT id FROM users_emails WHERE email = ?", email).Scan(&emailID)
	db.Exec("INSERT INTO bounces_emails (emailid, reason, permanent, date) VALUES (?, ?, 1, NOW())", emailID, "550 5.1.1 <"+email+">: Recipient address rejected")
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)

	path := fmt.Sprintf("/api/user/%d", targetID)
	_, body := getJSONAs(t, path, "")
	assert.Nil(t, body["bouncereason"])
	assert.Nil(t, body["bounceat"])
	assert.NotContains(t, fmt.Sprint(body), email)

	_, body = getJSONAs(t, path, getToken(t, modID))
	assert.Contains(t, body["bouncereason"], email, "a moderator of the member")
}

func setGroupWorryWords(t *testing.T, groupID uint64, words string) {
	db := database.DBConn
	settings := fmt.Sprintf(`{"spammers":{"worrywords":"%s","replydistance":30},"showchat":1}`, words)
	require.NoError(t, db.Exec("UPDATE `groups` SET settings = ? WHERE id = ?", settings, groupID).Error)
}

func TestReadsPeople_GroupModerationSettingsAreForItsModerators(t *testing.T) {
	prefix := uniquePrefix("rp_group")
	groupID := CreateTestGroup(t, prefix)
	words := "zzword" + prefix
	setGroupWorryWords(t, groupID, words)
	memberID := CreateTestUser(t, prefix+"_member", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, memberID, groupID, utils.ROLE_MEMBER)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)

	for name, token := range map[string]string{"logged out": "", "a member": getToken(t, memberID)} {
		_, body := getJSONAs(t, fmt.Sprintf("/api/group/%d", groupID), token)
		settings, ok := body["settings"].(map[string]interface{})
		require.True(t, ok, name)
		assert.NotContains(t, settings, "spammers", name)
		assert.Equal(t, float64(1), settings["showchat"], "other settings stay, %s", name)

		path := fmt.Sprintf("/api/group/%d,%d", groupID, groupID)
		if token != "" {
			path += "?jwt=" + token
		}
		resp, _ := getApp().Test(httptest.NewRequest("GET", path, nil), -1)
		raw := string(rsp(resp))
		assert.NotContains(t, raw, words, "batch, %s", name)
		assert.Contains(t, raw, "showchat", "batch, %s", name)
	}

	_, body := getJSONAs(t, fmt.Sprintf("/api/group/%d", groupID), getToken(t, modID))
	settings := body["settings"].(map[string]interface{})
	assert.Contains(t, fmt.Sprint(settings["spammers"]), words, "a moderator of the community")
}

func TestReadsPeople_NearbyGroupsCarryNoModerationSettings(t *testing.T) {
	prefix := uniquePrefix("rp_near")
	groupID := CreateTestGroup(t, prefix)
	words := "zzword" + prefix
	setGroupWorryWords(t, groupID, words)

	// CreateTestGroup puts the group's point in Edinburgh, with publish and listable left at
	// their defaults, so ask for a postcode there.
	l := location.ClosestPostcode(55.9533, -3.1883)
	require.NotZero(t, l.ID)
	resp, _ := getApp().Test(httptest.NewRequest("GET", fmt.Sprintf("/api/location/%d", l.ID), nil), -1)
	raw := string(rsp(resp))
	assert.NotContains(t, raw, "worrywords")
	assert.NotContains(t, raw, words)
}

func avatarLocation(t *testing.T, userID uint64) string {
	tracking := createTestTrackingRecord(t)
	defer cleanupTestTracking(t, tracking.TrackingID)
	resp, err := getApp().Test(httptest.NewRequest("GET", "/e/d/i/"+tracking.TrackingID[:12]+"/u/"+encodeCompactID(userID)+"/2/a0", nil), -1)
	require.NoError(t, err)
	require.Equal(t, 302, resp.StatusCode)
	return resp.Header.Get("Location")
}

func TestReadsPeople_MailAvatarNeverUsesTheEmailAddress(t *testing.T) {
	prefix := uniquePrefix("rp_avatar")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)

	loc := avatarLocation(t, userID)
	assert.NotContains(t, loc, "gravatar")
	assert.NotContains(t, loc, "@")
}

// A member with no photo gets the avatar the site draws for them, from the name it shows.
func TestReadsPeople_MailAvatarIsDrawnFromTheShownName(t *testing.T) {
	t.Setenv("FREEGLE_AVATAR_SERVER_URL", "https://avatars.example.com/avatar/")
	db := database.DBConn
	prefix := uniquePrefix("rp_avname")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)

	for stored, shown := range map[string]string{
		"Robin Smith":       "Robin%20Smith",
		"robin@example.com": "robin",
		"alice-g123":        "alice",
		"Freegle Support":   "A%20freegler",
	} {
		db.Exec("UPDATE users SET fullname = ? WHERE id = ?", stored, userID)
		assert.Equal(t, "https://avatars.example.com/avatar/"+shown+".png", avatarLocation(t, userID), stored)
	}

	db.Exec("UPDATE users SET fullname = NULL, firstname = 'Sam', lastname = 'Jones' WHERE id = ?", userID)
	assert.Equal(t, "https://avatars.example.com/avatar/Sam%20Jones.png", avatarLocation(t, userID), "no full name")

	db.Exec("UPDATE users SET firstname = NULL, lastname = NULL WHERE id = ?", userID)
	assert.Equal(t, "https://avatars.example.com/avatar/A%20freegler.png", avatarLocation(t, userID), "no name at all")

	db.Exec("UPDATE users SET fullname = 'Robin Smith', deleted = NOW() WHERE id = ?", userID)
	assert.Equal(t, fmt.Sprintf("https://avatars.example.com/avatar/Deleted%%20User%%20%%23%d.png", userID), avatarLocation(t, userID), "a deleted member")

	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
	db.Exec("UPDATE users SET fullname = 'Freegle Support' WHERE id = ?", modID)
	assert.Equal(t, "https://avatars.example.com/avatar/Freegle%20Support.png", avatarLocation(t, modID), "a volunteer keeps the name")
}

func TestReadsPeople_MailAvatarHonoursHiddenPhotoAndDeletion(t *testing.T) {
	prefix := uniquePrefix("rp_avhidden")
	db := database.DBConn
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	photo := "https://example.com/" + prefix + ".jpg"
	db.Exec("INSERT INTO users_images (userid, url) VALUES (?, ?)", userID, photo)

	assert.Equal(t, photo, avatarLocation(t, userID), "a shown photo is used")

	db.Exec("UPDATE users SET settings = JSON_SET(COALESCE(settings, '{}'), '$.useprofile', false) WHERE id = ?", userID)
	assert.NotEqual(t, photo, avatarLocation(t, userID), "a hidden photo is not")

	db.Exec("UPDATE users SET settings = JSON_SET(settings, '$.useprofile', true), deleted = NOW() WHERE id = ?", userID)
	assert.NotEqual(t, photo, avatarLocation(t, userID), "nor a deleted member's")
}

func TestReadsPeople_MailAvatarSkipsStoredGravatar(t *testing.T) {
	prefix := uniquePrefix("rp_avgrav")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	database.DBConn.Exec("INSERT INTO users_images (userid, url) VALUES (?, ?)", userID,
		"https://www.gravatar.com/avatar/0123456789abcdef0123456789abcdef?s=200&d=mm")

	assert.NotContains(t, avatarLocation(t, userID), "gravatar")
}

func TestReadsPeople_AMPChatDoesNotGiveTheOtherMembersAddress(t *testing.T) {
	ampSecret := os.Getenv("AMP_SECRET")
	if ampSecret == "" {
		ampSecret = os.Getenv("FREEGLE_AMP_SECRET")
	}
	require.NotEmpty(t, ampSecret)

	prefix := uniquePrefix("rp_amp")
	groupID := CreateTestGroup(t, prefix)
	user1ID := CreateTestUser(t, prefix+"_1", utils.SYSTEMROLE_USER)
	user2ID := CreateTestUser(t, prefix+"_2", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, user1ID, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, user2ID, groupID, utils.ROLE_MEMBER)
	chatID := CreateTestChatRoom(t, user1ID, &user2ID, nil, "User2User")
	CreateTestChatRoster(t, chatID, user1ID)
	CreateTestChatRoster(t, chatID, user2ID)
	msgID := CreateTestChatMessage(t, chatID, user2ID, "Hello from two")

	// The second member has a photo but has hidden it.
	db := database.DBConn
	db.Exec("UPDATE chat_messages SET processingsuccessful = 1 WHERE id = ?", msgID)
	db.Exec("INSERT INTO users_images (userid, url) VALUES (?, ?)", user2ID, "https://example.com/"+prefix+".jpg")
	db.Exec("UPDATE users SET settings = JSON_SET(COALESCE(settings, '{}'), '$.useprofile', false) WHERE id = ?", user2ID)
	// Their full name was filled in with an address.
	db.Exec("UPDATE users SET fullname = 'robin@example.com' WHERE id = ?", user2ID)

	exp := time.Now().Unix() + 3600
	token := generateAMPToken(user1ID, chatID, exp, ampSecret)
	resp, _ := getApp().Test(httptest.NewRequest("GET", fmt.Sprintf("/amp/chat/%d?rt=%s&uid=%d&exp=%d", chatID, token, user1ID, exp), nil), -1)
	require.Equal(t, 200, resp.StatusCode)
	var response amp.AMPChatResponse
	json2.Unmarshal(rsp(resp), &response)
	require.NotEmpty(t, response.Items)
	names := 0
	for _, item := range response.Items {
		assert.NotContains(t, item.FromImage, "gravatar")
		assert.NotContains(t, item.FromImage, prefix)
		if item.FromUser == "robin@example.com" || item.FromUser == "robin" {
			names++
			assert.Equal(t, "robin", item.FromUser, "the name as the site shows it")
			assert.True(t, strings.HasSuffix(item.FromImage, "/avatar/robin.png"), "and the avatar it draws for that name: %s", item.FromImage)
		}
	}
	assert.NotZero(t, names, "the other member's message is there")
}

func imageRedirect(t *testing.T, target string, sig string) (int, string) {
	tracking := createTestTrackingRecord(t)
	defer cleanupTestTracking(t, tracking.TrackingID)
	path := "/e/d/i/" + tracking.TrackingID + "?url=" + strings.ReplaceAll(base64.StdEncoding.EncodeToString([]byte(target)), "+", "%2B") + "&p=item_1"
	if sig != "" {
		path += "&sig=" + sig
	}
	resp, err := getApp().Test(httptest.NewRequest("GET", path, nil), -1)
	require.NoError(t, err)
	return resp.StatusCode, resp.Header.Get("Location")
}

func TestReadsPeople_TrackedImageRedirectsOnlyToOurHostsOrASignedAddress(t *testing.T) {
	code, loc := imageRedirect(t, "https://elsewhere.example.com/login", "")
	assert.Equal(t, 200, code, "an unsigned address elsewhere gets the empty picture")
	assert.Empty(t, loc)

	ours := "https://delivery.ilovefreegle.org/?url=https%3A%2F%2Fexample.com%2Fa.jpg&w=200"
	code, loc = imageRedirect(t, ours, "")
	assert.Equal(t, 302, code, "mail already sent goes on working")
	assert.Equal(t, ours, loc)

	secret := os.Getenv("AMP_SECRET")
	if secret == "" {
		secret = os.Getenv("FREEGLE_AMP_SECRET")
	}
	require.NotEmpty(t, secret)
	elsewhere := "https://elsewhere.example.com/picture.jpg"
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte("redirect:" + elsewhere))
	code, loc = imageRedirect(t, elsewhere, fmt.Sprintf("%x", mac.Sum(nil)))
	assert.Equal(t, 302, code, "a signed address is followed")
	assert.Equal(t, elsewhere, loc)

	code, _ = imageRedirect(t, elsewhere, "00"+fmt.Sprintf("%x", mac.Sum(nil))[2:])
	assert.Equal(t, 200, code, "a wrong signature is not")
}

func TestReadsPeople_PartnerForgetIsForLoveJunkOnly(t *testing.T) {
	db := database.DBConn
	prefix := uniquePrefix("rp_forget")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	db.Exec("UPDATE users SET ljuserid = ? WHERE id = ?", userID, userID)

	otherKey := "key-other-" + prefix
	db.Exec("INSERT INTO partners_keys (partner, `key`) VALUES (?, ?)", "usedandloved.example", otherKey)
	defer db.Exec("DELETE FROM partners_keys WHERE `key` = ?", otherKey)

	body, _ := json2.Marshal(map[string]interface{}{"action": "Forget", "partner": otherKey, "id": userID})
	resp := postSession(string(body))
	assert.Equal(t, fiber.StatusForbidden, resp.StatusCode)
	var deleted *string
	db.Raw("SELECT deleted FROM users WHERE id = ?", userID).Scan(&deleted)
	assert.Nil(t, deleted, "another partner cannot delete a LoveJunk member")

	for _, name := range []string{"lovejunk.com"} {
		key := "key-lj-" + prefix
		db.Exec("INSERT INTO partners_keys (partner, `key`) VALUES (?, ?)", name, key)
		defer db.Exec("DELETE FROM partners_keys WHERE `key` = ?", key)
		body, _ = json2.Marshal(map[string]interface{}{"action": "Forget", "partner": key, "id": userID})
		resp = postSession(string(body))
		assert.Equal(t, 200, resp.StatusCode, name)
	}
	db.Raw("SELECT deleted FROM users WHERE id = ?", userID).Scan(&deleted)
	assert.NotNil(t, deleted, "LoveJunk can")
}

func clientAddressApp() *fiber.App {
	app := fiber.New()
	app.Get("/", func(c *fiber.Ctx) error { return c.SendString(misc.ClientAddress(c)) })
	return app
}

func clientAddressWith(t *testing.T, header string) string {
	req := httptest.NewRequest("GET", "/", nil)
	if header != "" {
		req.Header.Set("X-Real-IP", header)
	}
	resp, err := clientAddressApp().Test(req)
	require.NoError(t, err)
	return string(rsp(resp))
}

func TestReadsPeople_ClientAddressTrustsTheHeaderOnlyFromAListedProxy(t *testing.T) {
	old, had := os.LookupEnv("TRUSTED_PROXY_ADDRESSES")
	defer func() {
		if had {
			os.Setenv("TRUSTED_PROXY_ADDRESSES", old)
		} else {
			os.Unsetenv("TRUSTED_PROXY_ADDRESSES")
		}
	}()

	// fiber's test requests come from 0.0.0.0.
	os.Unsetenv("TRUSTED_PROXY_ADDRESSES")
	assert.Equal(t, "192.0.2.7", clientAddressWith(t, "192.0.2.7"), "unset: as before")

	os.Setenv("TRUSTED_PROXY_ADDRESSES", "198.51.100.1, 198.51.100.2")
	assert.Equal(t, "0.0.0.0", clientAddressWith(t, "192.0.2.7"), "the peer is not a listed proxy")

	os.Setenv("TRUSTED_PROXY_ADDRESSES", "198.51.100.1,0.0.0.0")
	assert.Equal(t, "192.0.2.7", clientAddressWith(t, "192.0.2.7"), "the peer is a listed proxy")

	os.Setenv("TRUSTED_PROXY_ADDRESSES", "0.0.0.0/8")
	assert.Equal(t, "192.0.2.7", clientAddressWith(t, "192.0.2.7"), "the peer is in a listed range")
	assert.Equal(t, "0.0.0.0", clientAddressWith(t, ""), "no header: the peer")
}
