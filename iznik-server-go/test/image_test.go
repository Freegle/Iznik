package test

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/image"
	"github.com/freegle/iznik-server-go/utils"
	"github.com/gofiber/fiber/v2"
	"github.com/stretchr/testify/assert"
)

func TestCreateImageAttachment(t *testing.T) {
	prefix := uniquePrefix("CreateImage")
	groupID := CreateTestGroup(t, prefix)
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)
	_, token := CreateTestSession(t, userID)

	// Create a message to attach the image to (foreign key on messages_attachments.msgid).
	msgID := CreateTestMessage(t, userID, groupID, "Image test "+prefix, 55.9533, -3.1883)
	asDraft(t, msgID)

	body := fmt.Sprintf(`{"externaluid":"freegletusd-test-%s","imgtype":"Message","msgid":%d,"externalmods":{"rotate":90}}`, prefix, msgID)
	req := httptest.NewRequest("POST", "/api/image?jwt="+token, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")

	resp, _ := getApp().Test(req)
	assert.Equal(t, fiber.StatusOK, resp.StatusCode)

	respBody := rsp(resp)
	var result map[string]interface{}
	json.Unmarshal(respBody, &result)
	assert.NotZero(t, result["id"])
	assert.Equal(t, fmt.Sprintf("freegletusd-test-%s", prefix), result["uid"])
	assert.Equal(t, float64(0), result["ret"])
}

func TestCreateImageAttachmentWithParent(t *testing.T) {
	prefix := uniquePrefix("CreateImageParent")
	groupID := CreateTestGroup(t, prefix)
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)
	_, token := CreateTestSession(t, userID)

	// Create a community event to use as parent.
	db := database.DBConn
	db.Exec("INSERT INTO communityevents (userid, title, description, location, pending, deleted) VALUES (?, ?, 'Test event', 'Test loc', 0, 0)",
		userID, "ImageTest "+prefix)
	var eventID uint64
	db.Raw("SELECT id FROM communityevents WHERE userid = ? AND title = ? ORDER BY id DESC LIMIT 1",
		userID, "ImageTest "+prefix).Scan(&eventID)
	assert.NotZero(t, eventID)

	body := fmt.Sprintf(`{"externaluid":"freegletusd-event-%s","imgtype":"CommunityEvent","communityevent":%d}`, prefix, eventID)
	req := httptest.NewRequest("POST", "/api/image?jwt="+token, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")

	resp, _ := getApp().Test(req)
	assert.Equal(t, fiber.StatusOK, resp.StatusCode)

	respBody := rsp(resp)
	var result map[string]interface{}
	json.Unmarshal(respBody, &result)
	assert.NotZero(t, result["id"])
	assert.Equal(t, fmt.Sprintf("freegletusd-event-%s", prefix), result["uid"])
}

func TestCreateImageNoAuth(t *testing.T) {
	// SECURITY: an anonymous caller may NOT attach an image to an EXISTING message - that would
	// let anyone deface another user's post. (Unlinked pre-signup uploads with no parent id are
	// still allowed - see TestCreateImageNoAuthUnlinked.)
	prefix := uniquePrefix("CreateImageNoAuth")
	groupID := CreateTestGroup(t, prefix)
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)
	msgID := CreateTestMessage(t, userID, groupID, "NoAuth test "+prefix, 55.9533, -3.1883)

	body := fmt.Sprintf(`{"externaluid":"freegletusd-test-noauth-%s","imgtype":"Message","msgid":%d}`, prefix, msgID)
	req := httptest.NewRequest("POST", "/api/image", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")

	resp, _ := getApp().Test(req)
	assert.Equal(t, fiber.StatusUnauthorized, resp.StatusCode)
}

// TestCreateImageNoAuthUnlinked verifies the pre-signup give/post flow still works: an image
// uploaded with no parent id (linked to the draft on submit) is accepted without auth.
func TestCreateImageNoAuthUnlinked(t *testing.T) {
	prefix := uniquePrefix("CreateImageUnlinked")
	body := fmt.Sprintf(`{"externaluid":"freegletusd-unlinked-%s","imgtype":"Message"}`, prefix)
	req := httptest.NewRequest("POST", "/api/image", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")

	resp, _ := getApp().Test(req)
	assert.Equal(t, fiber.StatusOK, resp.StatusCode)
	var result map[string]interface{}
	json.Unmarshal(rsp(resp), &result)
	assert.Equal(t, float64(0), result["ret"])

	// Read the row back rather than trusting the 200. messages_attachments.contenttype
	// is NOT NULL with no default, and doCreate used to omit it for imgtype=Message:
	// under a lenient sql_mode MySQL silently substituted '' and the endpoint still
	// answered 200, so a status-only assertion passed while the column was junk. It
	// stayed that way long enough for 54,057 of the most recent 200,000 production
	// rows to carry ''. Asserting the stored value is what makes this test able to
	// fail for the reason it exists.
	db := database.DBConn
	var contenttype string
	db.Raw("SELECT contenttype FROM messages_attachments WHERE id = ?",
		uint64(result["id"].(float64))).Scan(&contenttype)
	assert.Equal(t, "image/jpeg", contenttype)
}

// TestCreateImageCrossUserDenied verifies a logged-in user cannot attach an image to another
// user's existing message.
func TestCreateImageCrossUserDenied(t *testing.T) {
	prefix := uniquePrefix("CreateImageCross")
	groupID := CreateTestGroup(t, prefix)
	ownerID := CreateTestUser(t, prefix+"owner", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)
	msgID := CreateTestMessage(t, ownerID, groupID, "Cross test "+prefix, 55.9533, -3.1883)

	attackerID := CreateTestUser(t, prefix+"attacker", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, attackerID)

	body := fmt.Sprintf(`{"externaluid":"freegletusd-cross-%s","imgtype":"Message","msgid":%d}`, prefix, msgID)
	req := httptest.NewRequest("POST", "/api/image?jwt="+token, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")

	resp, _ := getApp().Test(req)
	assert.Equal(t, fiber.StatusForbidden, resp.StatusCode)
}

// TestCreateUserAvatarOwnedByRequester verifies that uploading an avatar for
// imgtype='User' with the correct JWT succeeds and links the row to the user.
func TestCreateUserAvatarOwnedByRequester(t *testing.T) {
	prefix := uniquePrefix("AvatarOwn")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)

	body := fmt.Sprintf(
		`{"externaluid":"freegletusd-avatar-%s","imgtype":"User","user":%d}`,
		prefix, userID,
	)
	req := httptest.NewRequest("POST", "/api/image?jwt="+token, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")

	resp, _ := getApp().Test(req)
	assert.Equal(t, fiber.StatusOK, resp.StatusCode)

	respBody := rsp(resp)
	var result map[string]interface{}
	json.Unmarshal(respBody, &result)
	assert.NotZero(t, result["id"])
	assert.Equal(t, float64(0), result["ret"])

	// Confirm users_images.userid is set to the requester's ID (not NULL).
	db := database.DBConn
	var userid uint64
	db.Raw("SELECT userid FROM users_images WHERE id = ?", uint64(result["id"].(float64))).Scan(&userid)
	assert.Equal(t, userID, userid, "users_images.userid must equal the requester's ID")
}

// TestCreateUserAvatarForAnotherUser verifies that a user cannot set another
// user's avatar (avatar-hijack prevention): must return 403.
func TestCreateUserAvatarForAnotherUser(t *testing.T) {
	prefix := uniquePrefix("AvatarHijack")
	userA := CreateTestUser(t, prefix+"A", utils.SYSTEMROLE_USER)
	userB := CreateTestUser(t, prefix+"B", utils.SYSTEMROLE_USER)
	_, tokenA := CreateTestSession(t, userA)

	// User A tries to upload an avatar for User B.
	body := fmt.Sprintf(
		`{"externaluid":"freegletusd-hijack-%s","imgtype":"User","user":%d}`,
		prefix, userB,
	)
	req := httptest.NewRequest("POST", "/api/image?jwt="+tokenA, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")

	resp, _ := getApp().Test(req)
	assert.Equal(t, fiber.StatusForbidden, resp.StatusCode)
}

// TestCreateUserAvatarNoAuth verifies that uploading imgtype='User' without a
// JWT returns 401 (not the 200 that non-User types return without auth).
func TestCreateUserAvatarNoAuth(t *testing.T) {
	prefix := uniquePrefix("AvatarNoAuth")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)

	body := fmt.Sprintf(
		`{"externaluid":"freegletusd-noauth-avatar-%s","imgtype":"User","user":%d}`,
		prefix, userID,
	)
	req := httptest.NewRequest("POST", "/api/image", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")

	resp, _ := getApp().Test(req)
	assert.Equal(t, fiber.StatusUnauthorized, resp.StatusCode)
}

// TestCreateUserAvatarAdminCanSetForOther verifies that an Admin can upload an
// avatar for any user (bypasses the ownership check).
func TestCreateUserAvatarAdminCanSetForOther(t *testing.T) {
	prefix := uniquePrefix("AvatarAdmin")
	adminID := CreateTestUser(t, prefix+"Admin", utils.SYSTEMROLE_ADMIN) // role-literal-ok: part of a name prefix
	targetID := CreateTestUser(t, prefix+"Target", utils.SYSTEMROLE_USER)
	_, adminToken := CreateTestSession(t, adminID)

	body := fmt.Sprintf(
		`{"externaluid":"freegletusd-admin-avatar-%s","imgtype":"User","user":%d}`,
		prefix, targetID,
	)
	req := httptest.NewRequest("POST", "/api/image?jwt="+adminToken, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")

	resp, _ := getApp().Test(req)
	assert.Equal(t, fiber.StatusOK, resp.StatusCode)

	respBody := rsp(resp)
	var result map[string]interface{}
	json.Unmarshal(respBody, &result)
	assert.NotZero(t, result["id"])
}

func TestCreateImageMissingUID(t *testing.T) {
	prefix := uniquePrefix("CreateImageNoUID")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)

	body := `{"imgtype":"Message"}`
	req := httptest.NewRequest("POST", "/api/image?jwt="+token, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")

	resp, _ := getApp().Test(req)
	assert.Equal(t, fiber.StatusBadRequest, resp.StatusCode)
}

func TestCreateImageInvalidType(t *testing.T) {
	prefix := uniquePrefix("CreateImageBadType")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)

	body := `{"externaluid":"freegletusd-test-badtype","imgtype":"InvalidType"}`
	req := httptest.NewRequest("POST", "/api/image?jwt="+token, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")

	resp, _ := getApp().Test(req)
	assert.Equal(t, fiber.StatusBadRequest, resp.StatusCode)
}

func TestCreateImageDefaultType(t *testing.T) {
	prefix := uniquePrefix("CreateImageDefault")
	groupID := CreateTestGroup(t, prefix)
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)
	_, token := CreateTestSession(t, userID)

	// Create a message (default type is Message, so needs valid msgid).
	msgID := CreateTestMessage(t, userID, groupID, "Default type test "+prefix, 55.9533, -3.1883)
	asDraft(t, msgID)

	// No imgtype - should default to Message.
	body := fmt.Sprintf(`{"externaluid":"freegletusd-test-default-%s","msgid":%d}`, prefix, msgID)
	req := httptest.NewRequest("POST", "/api/image?jwt="+token, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")

	resp, _ := getApp().Test(req)
	assert.Equal(t, fiber.StatusOK, resp.StatusCode)

	respBody := rsp(resp)
	var result map[string]interface{}
	json.Unmarshal(respBody, &result)
	assert.NotZero(t, result["id"])
}

func TestRotateImage(t *testing.T) {
	prefix := uniquePrefix("RotateImage")
	groupID := CreateTestGroup(t, prefix)
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)
	_, token := CreateTestSession(t, userID)

	// Create a message for the image attachment.
	msgID := CreateTestMessage(t, userID, groupID, "Rotate test "+prefix, 55.9533, -3.1883)
	asDraft(t, msgID)

	// First create an image.
	createBody := fmt.Sprintf(`{"externaluid":"freegletusd-test-rotate-%s","imgtype":"Message","msgid":%d}`, prefix, msgID)
	createReq := httptest.NewRequest("POST", "/api/image?jwt="+token, strings.NewReader(createBody))
	createReq.Header.Set("Content-Type", "application/json")

	createResp, _ := getApp().Test(createReq)
	assert.Equal(t, fiber.StatusOK, createResp.StatusCode)

	createRespBody := rsp(createResp)
	var createResult map[string]interface{}
	json.Unmarshal(createRespBody, &createResult)
	assert.NotNil(t, createResult["id"], "create response should include id")
	imageID := createResult["id"].(float64)
	assert.NotZero(t, imageID)

	// Now rotate it using the same POST endpoint.
	rotateBody := fmt.Sprintf(`{"id":%d,"rotate":90,"type":"Message"}`, int(imageID))
	rotateReq := httptest.NewRequest("POST", "/api/image?jwt="+token, strings.NewReader(rotateBody))
	rotateReq.Header.Set("Content-Type", "application/json")

	rotateResp, _ := getApp().Test(rotateReq)
	assert.Equal(t, fiber.StatusOK, rotateResp.StatusCode)

	rotateRespBody := rsp(rotateResp)
	var rotateResult map[string]interface{}
	json.Unmarshal(rotateRespBody, &rotateResult)
	assert.Equal(t, float64(0), rotateResult["ret"])

	// A turn that is not a quarter turn is refused, and the stored turn stays.
	badReq := httptest.NewRequest("POST", "/api/image?jwt="+token, strings.NewReader(fmt.Sprintf(`{"id":%d,"rotate":45,"type":"Message"}`, int(imageID))))
	badReq.Header.Set("Content-Type", "application/json")
	badResp, _ := getApp().Test(badReq)
	assert.Equal(t, fiber.StatusBadRequest, badResp.StatusCode)
	var mods string
	database.DBConn.Raw("SELECT COALESCE(externalmods, '') FROM messages_attachments WHERE id = ?", int(imageID)).Scan(&mods)
	assert.Equal(t, `{"rotate":90}`, mods)
}

func TestRotateImageWithBooleanFlag(t *testing.T) {
	prefix := uniquePrefix("RotateBoolFlag")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)

	// Create a community event image.
	db := database.DBConn
	db.Exec("INSERT INTO communityevents (userid, title, description, location, pending, deleted) VALUES (?, ?, 'Test', 'Test', 0, 0)",
		userID, "RotateTest "+prefix)
	var eventID uint64
	db.Raw("SELECT id FROM communityevents WHERE userid = ? AND title = ? ORDER BY id DESC LIMIT 1",
		userID, "RotateTest "+prefix).Scan(&eventID)
	assert.NotZero(t, eventID)

	createBody := fmt.Sprintf(`{"externaluid":"freegletusd-rotate-bool-%s","imgtype":"CommunityEvent","communityevent":%d}`, prefix, eventID)
	createReq := httptest.NewRequest("POST", "/api/image?jwt="+token, strings.NewReader(createBody))
	createReq.Header.Set("Content-Type", "application/json")

	createResp, _ := getApp().Test(createReq)
	assert.Equal(t, fiber.StatusOK, createResp.StatusCode)

	createRespBody := rsp(createResp)
	var createResult map[string]interface{}
	json.Unmarshal(createRespBody, &createResult)
	assert.NotNil(t, createResult["id"], "create response should include id")
	imageID := createResult["id"].(float64)

	// Rotate using boolean flag (how the client actually sends it).
	rotateBody := fmt.Sprintf(`{"id":%d,"rotate":90,"communityevent":true}`, int(imageID))
	rotateReq := httptest.NewRequest("POST", "/api/image?jwt="+token, strings.NewReader(rotateBody))
	rotateReq.Header.Set("Content-Type", "application/json")

	rotateResp, _ := getApp().Test(rotateReq)
	assert.Equal(t, fiber.StatusOK, rotateResp.StatusCode)
}

// createUnattachedImage uploads a Message image with no parent, as the give flow does
// before the post exists. An empty token uploads anonymously, as before signup.
func createUnattachedImage(t *testing.T, token, uid string) uint64 {
	t.Helper()
	url := "/api/image"
	if token != "" {
		url += "?jwt=" + token
	}
	req := httptest.NewRequest("POST", url, strings.NewReader(fmt.Sprintf(`{"externaluid":"%s","imgtype":"Message"}`, uid)))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req)
	assert.Equal(t, fiber.StatusOK, resp.StatusCode)

	var result map[string]interface{}
	json.Unmarshal(rsp(resp), &result)

	return uint64(result["id"].(float64))
}

func rotateImage(t *testing.T, token string, id uint64) int {
	t.Helper()
	url := "/api/image"
	if token != "" {
		url += "?jwt=" + token
	}
	req := httptest.NewRequest("POST", url, strings.NewReader(fmt.Sprintf(`{"id":%d,"rotate":90,"type":"Message"}`, id)))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req)

	return resp.StatusCode
}

func TestRotateUnattachedImageWhilePosting(t *testing.T) {
	// A photo rotated while a post is being written is not attached to any message yet, so
	// there is no owner to check. Rotating it must work, as uploading it does, or the
	// rotation is silently lost when the post is made.
	prefix := uniquePrefix("RotateUnattached")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)
	imageID := createUnattachedImage(t, token, "freegletusd-rotate-unattached-"+prefix)

	assert.Equal(t, fiber.StatusOK, rotateImage(t, token, imageID))

	var mods string
	database.DBConn.Raw("SELECT externalmods FROM messages_attachments WHERE id = ?", imageID).Scan(&mods)
	assert.JSONEq(t, `{"rotate":90}`, mods)
}

func TestImageParentOfUnattachedPhoto(t *testing.T) {
	// An unattached post photo has a NULL msgid. Reading it must give parent 0 and no error:
	// scanning the NULL into a uint64 failed on every rotation made while posting, and each
	// failure went to Sentry (GO-89), although the rotation itself still worked.
	prefix := uniquePrefix("ParentOfUnattached")
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)
	imageID := createUnattachedImage(t, token, "freegletusd-parentof-unattached-"+prefix)

	parent, exists, err := image.ParentOf("Message", imageID)
	assert.NoError(t, err)
	assert.True(t, exists)
	assert.Equal(t, uint64(0), parent)
}

func TestImageParentOfAttachedPhotoAndMissingRow(t *testing.T) {
	prefix := uniquePrefix("ParentOfAttached")
	groupID := CreateTestGroup(t, prefix)
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)
	msgID := CreateTestMessage(t, userID, groupID, "ParentOf test "+prefix, 55.9533, -3.1883)
	asDraft(t, msgID)
	_, token := CreateTestSession(t, userID)

	req := httptest.NewRequest("POST", "/api/image?jwt="+token, strings.NewReader(
		fmt.Sprintf(`{"externaluid":"freegletusd-parentof-attached-%s","imgtype":"Message","msgid":%d}`, prefix, msgID)))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req)
	var result map[string]interface{}
	json.Unmarshal(rsp(resp), &result)
	imageID := uint64(result["id"].(float64))

	parent, exists, err := image.ParentOf("Message", imageID)
	assert.NoError(t, err)
	assert.True(t, exists)
	assert.Equal(t, msgID, parent)

	_, exists, err = image.ParentOf("Message", imageID+1000000000)
	assert.NoError(t, err)
	assert.False(t, exists)

	_, _, err = image.ParentOf("NoSuchType", imageID)
	assert.Error(t, err)
}

func TestRotateUnattachedImageBeforeSignup(t *testing.T) {
	// The give flow lets someone add photos before they have an account.
	prefix := uniquePrefix("RotateUnattachedAnon")
	imageID := createUnattachedImage(t, "", "freegletusd-rotate-anon-"+prefix)

	assert.Equal(t, fiber.StatusOK, rotateImage(t, "", imageID))
}

func TestRotateAttachedImageOfAnotherUserRefused(t *testing.T) {
	// Once a photo belongs to a post, only the post's owner may rotate it.
	prefix := uniquePrefix("RotateOthers")
	groupID := CreateTestGroup(t, prefix)
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, ownerID, groupID, utils.ROLE_MEMBER)
	msgID := CreateTestMessage(t, ownerID, groupID, "RotateOthers test "+prefix, 55.9533, -3.1883)
	asDraft(t, msgID)
	_, ownerToken := CreateTestSession(t, ownerID)

	req := httptest.NewRequest("POST", "/api/image?jwt="+ownerToken, strings.NewReader(
		fmt.Sprintf(`{"externaluid":"freegletusd-rotate-others-%s","imgtype":"Message","msgid":%d}`, prefix, msgID)))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req)
	var result map[string]interface{}
	json.Unmarshal(rsp(resp), &result)
	imageID := uint64(result["id"].(float64))

	otherID := CreateTestUser(t, prefix+"_other", utils.SYSTEMROLE_USER)
	_, otherToken := CreateTestSession(t, otherID)

	assert.Equal(t, fiber.StatusForbidden, rotateImage(t, otherToken, imageID))
}

func TestRotateImageNoAuth(t *testing.T) {
	// SECURITY: rotating an image now requires authentication and ownership - an anonymous
	// caller may not rotate (deface) an existing image.
	prefix := uniquePrefix("RotateNoAuth")
	groupID := CreateTestGroup(t, prefix)
	userID := CreateTestUser(t, prefix, utils.SYSTEMROLE_USER)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MEMBER)
	msgID := CreateTestMessage(t, userID, groupID, "RotateNoAuth test "+prefix, 55.9533, -3.1883)
	asDraft(t, msgID)

	// Create an image first (with auth for setup).
	_, token := CreateTestSession(t, userID)
	createBody := fmt.Sprintf(`{"externaluid":"freegletusd-rotate-noauth-%s","imgtype":"Message","msgid":%d}`, prefix, msgID)
	createReq := httptest.NewRequest("POST", "/api/image?jwt="+token, strings.NewReader(createBody))
	createReq.Header.Set("Content-Type", "application/json")
	createResp, _ := getApp().Test(createReq)
	assert.Equal(t, fiber.StatusOK, createResp.StatusCode)

	createRespBody := rsp(createResp)
	var createResult map[string]interface{}
	json.Unmarshal(createRespBody, &createResult)
	imageID := createResult["id"].(float64)

	// Rotate without auth is now rejected.
	rotateBody := fmt.Sprintf(`{"id":%d,"rotate":90,"type":"Message"}`, int(imageID))
	rotateReq := httptest.NewRequest("POST", "/api/image", strings.NewReader(rotateBody))
	rotateReq.Header.Set("Content-Type", "application/json")

	rotateResp, _ := getApp().Test(rotateReq)
	assert.Equal(t, fiber.StatusUnauthorized, rotateResp.StatusCode)
}
