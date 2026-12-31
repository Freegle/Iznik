package test

import (
	"bytes"
	"fmt"
	"net/http/httptest"
	"testing"

	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/utils"
	"github.com/stretchr/testify/assert"
)

// A central Freegle Alert shows to everyone in ChitChat, so only Support, Admin and the
// ChitChat Moderation team may edit or delete one. Ordinary moderators keep their
// powers over other ChitChat posts.

func patchNewsfeedMessage(t *testing.T, token string, nfID uint64, message string) int {
	body := fmt.Sprintf(`{"id":%d,"message":%q}`, nfID, message)
	req := httptest.NewRequest("PATCH", "/api/newsfeed?jwt="+token, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req)
	return resp.StatusCode
}

func groupModerator(t *testing.T, prefix string) (uint64, string) {
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, modID, groupID, utils.ROLE_MODERATOR)
	_, token := CreateTestSession(t, modID)
	return modID, token
}

func TestNewsfeedAlert_GroupModeratorCannotEdit(t *testing.T) {
	prefix := uniquePrefix("nfal_moded")
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_SUPPORT)
	nfID := CreateTestNewsfeedWithType(t, ownerID, 52.2, -0.1, "Central alert "+prefix, "Alert", 0)
	_, token := groupModerator(t, prefix)

	assert.Equal(t, 403, patchNewsfeedMessage(t, token, nfID, "Changed"))

	var message string
	database.DBConn.Raw("SELECT message FROM newsfeed WHERE id = ?", nfID).Scan(&message)
	assert.Equal(t, "Central alert "+prefix, message)
}

func TestNewsfeedAlert_GroupModeratorCannotDelete(t *testing.T) {
	prefix := uniquePrefix("nfal_moddel")
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_SUPPORT)
	nfID := CreateTestNewsfeedWithType(t, ownerID, 52.2, -0.1, "Central alert "+prefix, "Alert", 0)
	_, token := groupModerator(t, prefix)

	resp, _ := getApp().Test(httptest.NewRequest("DELETE", fmt.Sprintf("/api/newsfeed/%d?jwt=%s", nfID, token), nil))
	assert.Equal(t, 403, resp.StatusCode)
}

func TestNewsfeedAlert_ChitChatModeratorCanEdit(t *testing.T) {
	prefix := uniquePrefix("nfal_ccm")
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_SUPPORT)
	nfID := CreateTestNewsfeedWithType(t, ownerID, 52.2, -0.1, "Central alert "+prefix, "Alert", 0)
	modID, token := groupModerator(t, prefix)
	makeChitChatMod(t, modID)

	assert.Equal(t, 200, patchNewsfeedMessage(t, token, nfID, "Changed "+prefix))
}

func TestNewsfeedAlert_SupportCanEdit(t *testing.T) {
	prefix := uniquePrefix("nfal_sup")
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_SUPPORT)
	nfID := CreateTestNewsfeedWithType(t, ownerID, 52.2, -0.1, "Central alert "+prefix, "Alert", 0)
	supportID := CreateTestUser(t, prefix+"_sup", utils.SYSTEMROLE_SUPPORT)
	_, token := CreateTestSession(t, supportID)

	assert.Equal(t, 200, patchNewsfeedMessage(t, token, nfID, "Changed "+prefix))
}

func TestNewsfeedAlert_GroupModeratorStillEditsOrdinaryPosts(t *testing.T) {
	prefix := uniquePrefix("nfal_modord")
	ownerID := CreateTestUser(t, prefix+"_owner", utils.SYSTEMROLE_USER)
	nfID := CreateTestNewsfeed(t, ownerID, 52.2, -0.1, "Ordinary post "+prefix)
	_, token := groupModerator(t, prefix)

	assert.Equal(t, 200, patchNewsfeedMessage(t, token, nfID, "Tidied "+prefix))
}
