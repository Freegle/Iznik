package test

import (
	json2 "encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/merge"
	"github.com/freegle/iznik-server-go/utils"
	"github.com/stretchr/testify/assert"
	"gorm.io/gorm"
)

// accountKey is the key in the link sent to one account of an offer.
func accountKey(mergeID uint64, secret string, account uint64) string {
	return merge.LinkKey(secret, mergeID, strconv.FormatUint(account, 10))
}

// completeKey is the key the batch uses to finish an offer after the week.
func completeKey(mergeID uint64, secret string) string {
	return merge.LinkKey(secret, mergeID, "complete")
}

// answerOffer posts an answer to an offer as the /merge page does, and returns the status and body.
func answerOffer(t *testing.T, mergeID uint64, key string, keep uint64, other uint64, action string) (int, map[string]interface{}) {
	body := fmt.Sprintf(`{"id":"%d","uid":"%s","user1":%d,"user2":%d,"action":"%s","waits":true}`,
		mergeID, key, keep, other, action)
	req := httptest.NewRequest("POST", "/api/merge", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, 60000)
	assert.NoError(t, err)
	// The test app answers a refusal as plain text, so the body is kept as it came too.
	raw := rsp(resp)
	result := map[string]interface{}{}
	json2.Unmarshal(raw, &result)
	result["_body"] = string(raw)
	return resp.StatusCode, result
}

func completeOffer(t *testing.T, mergeID uint64, key string) (int, map[string]interface{}) {
	body := fmt.Sprintf(`{"id":%d,"uid":"%s","action":"Complete"}`, mergeID, key)
	req := httptest.NewRequest("POST", "/api/merge", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, 60000)
	assert.NoError(t, err)
	var result map[string]interface{}
	json2.Unmarshal(rsp(resp), &result)
	return resp.StatusCode, result
}

func getOffer(t *testing.T, mergeID uint64, key string) (int, map[string]interface{}) {
	req := httptest.NewRequest("GET", fmt.Sprintf("/api/merge?id=%d&uid=%s", mergeID, key), nil)
	resp, _ := getApp().Test(req)
	var result map[string]interface{}
	json2.Unmarshal(rsp(resp), &result)
	m, _ := result["merge"].(map[string]interface{})
	return resp.StatusCode, m
}

type offerState struct {
	Agreed   *string
	Agreedby *uint64
	Keepuser *uint64
	Accepted *string
	Rejected *string
}

func readOffer(mergeID uint64) offerState {
	var s offerState
	database.DBConn.Raw("SELECT agreed, agreedby, keepuser, accepted, rejected FROM merges WHERE id = ?", mergeID).Scan(&s)
	return s
}

// queuedTasks returns the data of each task of this type queued for the offer.
func queuedTasks(taskType string, mergeID uint64) []map[string]interface{} {
	var rows []string
	database.DBConn.Raw("SELECT data FROM background_tasks WHERE task_type = ? AND JSON_EXTRACT(data, '$.merge_id') = ? ORDER BY id",
		taskType, mergeID).Scan(&rows)
	out := make([]map[string]interface{}, 0, len(rows))
	for _, r := range rows {
		var d map[string]interface{}
		json2.Unmarshal([]byte(r), &d)
		out = append(out, d)
	}
	return out
}

func idsIn(v interface{}) []uint64 {
	out := []uint64{}
	list, _ := v.([]interface{})
	for _, x := range list {
		f, _ := x.(float64)
		out = append(out, uint64(f))
	}
	return out
}

func newOffer(t *testing.T, name string) (uint64, string, uint64, uint64) {
	prefix := uniquePrefix(name)
	a := CreateTestUser(t, prefix+"_a", utils.SYSTEMROLE_USER)
	b := CreateTestUser(t, prefix+"_b", utils.SYSTEMROLE_USER)
	mod := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	id, uid := createTestMerge(t, a, b, mod)
	return id, uid, a, b
}

func TestMergeOfferFirstYesWaitsForTheOtherAccount(t *testing.T) {
	id, uid, a, b := newOffer(t, "OfferFirstYes")

	status, body := answerOffer(t, id, accountKey(id, uid, a), a, b, "Accept")
	assert.Equal(t, 200, status)
	assert.Equal(t, true, body["waiting"])
	assert.NotEmpty(t, body["mergeon"])

	assert.True(t, userExists(a))
	assert.True(t, userExists(b), "the first yes merges nothing")

	s := readOffer(id)
	assert.NotNil(t, s.Agreed)
	assert.Nil(t, s.Accepted)
	if assert.NotNil(t, s.Agreedby) {
		assert.Equal(t, a, *s.Agreedby)
	}
	if assert.NotNil(t, s.Keepuser) {
		assert.Equal(t, a, *s.Keepuser)
	}

	tasks := queuedTasks("email_merge_check", id)
	if assert.Len(t, tasks, 1) {
		assert.Equal(t, []uint64{b}, idsIn(tasks[0]["to"]), "only the other account is asked")
		assert.Equal(t, float64(a), tasks[0]["asker"])
	}
}

func TestMergeOfferSameAccountSayingYesAgainChangesNothing(t *testing.T) {
	id, uid, a, b := newOffer(t, "OfferYesAgain")
	key := accountKey(id, uid, a)

	_, first := answerOffer(t, id, key, a, b, "Accept")
	before := readOffer(id)
	status, second := answerOffer(t, id, key, b, a, "Accept")

	assert.Equal(t, 200, status)
	assert.Equal(t, first["mergeon"], second["mergeon"])
	assert.Equal(t, true, second["waiting"])
	after := readOffer(id)
	assert.Equal(t, before, after, "nothing about the offer changes")
	assert.Len(t, queuedTasks("email_merge_check", id), 1, "no second email")
	assert.True(t, userExists(a))
	assert.True(t, userExists(b))
}

func TestMergeOfferOtherAccountSayingYesMergesKeepingTheirChoice(t *testing.T) {
	id, uid, a, b := newOffer(t, "OfferBothYes")

	answerOffer(t, id, accountKey(id, uid, a), a, b, "Accept")
	status, body := answerOffer(t, id, accountKey(id, uid, b), b, a, "Accept")

	assert.Equal(t, 200, status)
	assert.Nil(t, body["waiting"])
	assert.True(t, userExists(b), "the account the second person chose is kept")
	assert.False(t, userExists(a))
	assert.NotNil(t, readOffer(id).Accepted)

	done := queuedTasks("email_merge_done", id)
	if assert.Len(t, done, 1) {
		assert.Equal(t, float64(b), done[0]["kept"])
		assert.Contains(t, done[0]["discarded_email"], "_a@test.com")
	}

	status, _ = answerOffer(t, id, accountKey(id, uid, a), a, b, "Accept")
	assert.Equal(t, 409, status)
}

// Emails sent before the keys existed carry merges.uid itself, which does not say which account
// is answering.
func oldOffer(t *testing.T, name string) (uint64, string, uint64, uint64) {
	prefix := uniquePrefix(name)
	a := CreateTestUser(t, prefix+"_a", utils.SYSTEMROLE_USER)
	b := CreateTestUser(t, prefix+"_b", utils.SYSTEMROLE_USER)
	mod := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_USER)
	id, uid := createOldTestMerge(t, a, b, mod)
	return id, uid, a, b
}

// askedAgo is what the batch records once it has emailed the other account, that long ago.
func askedAgo(mergeID uint64, ago string) {
	database.DBConn.Exec("UPDATE merges SET agreed = NOW() - INTERVAL "+ago+", asked = NOW() - INTERVAL "+ago+" WHERE id = ?", mergeID)
}

func offerSecret(mergeID uint64) string {
	var secret string
	database.DBConn.Table("merges").Select("COALESCE(secret, '')").Where("id = ?", mergeID).Scan(&secret)
	return secret
}

func TestMergeOfferOldLinkCountsAsOneOfTheTwo(t *testing.T) {
	id, uid, a, b := oldOffer(t, "OfferOldLink")

	status, body := answerOffer(t, id, uid, a, b, "Accept")
	assert.Equal(t, 200, status)
	assert.Equal(t, true, body["waiting"])
	s := readOffer(id)
	assert.NotNil(t, s.Agreed)
	assert.Nil(t, s.Agreedby)

	tasks := queuedTasks("email_merge_check", id)
	if assert.Len(t, tasks, 1) {
		assert.ElementsMatch(t, []uint64{a, b}, idsIn(tasks[0]["to"]), "both accounts are asked")
		assert.Equal(t, float64(0), tasks[0]["asker"])
	}

	// A second yes from an old link changes nothing.
	status, _ = answerOffer(t, id, uid, b, a, "Accept")
	assert.Equal(t, 200, status)
	assert.Equal(t, s, readOffer(id))

	// The offer has a secret now, for the links in those emails. A yes from a known account fills in
	// who agreed, and does not merge.
	secret := offerSecret(id)
	assert.NotEmpty(t, secret)
	status, body = answerOffer(t, id, accountKey(id, secret, a), a, b, "Accept")
	assert.Equal(t, 200, status)
	assert.Equal(t, true, body["waiting"])
	s2 := readOffer(id)
	assert.Equal(t, s.Agreed, s2.Agreed, "the date stays")
	if assert.NotNil(t, s2.Agreedby) {
		assert.Equal(t, a, *s2.Agreedby)
	}
	assert.True(t, userExists(a))
	assert.True(t, userExists(b))
	assert.Len(t, queuedTasks("email_merge_check", id), 1)

	// Then the other account's yes merges.
	status, _ = answerOffer(t, id, accountKey(id, secret, b), a, b, "Accept")
	assert.Equal(t, 200, status)
	assert.True(t, userExists(a))
	assert.False(t, userExists(b))
}

// Both accounts of an older offer were sent the same link. No account's own key, nor the batch's, can
// be made from it, before the first yes or after.
func TestMergeOfferOldLinkMakesNobodysKey(t *testing.T) {
	id, uid, a, b := oldOffer(t, "OfferOldKeys")

	madeFromTheLink := func(when string) {
		for name, key := range map[string]string{
			"one account's": accountKey(id, uid, a), "the other's": accountKey(id, uid, b), "the batch's": completeKey(id, uid),
		} {
			status, _ := getOffer(t, id, key)
			assert.Equal(t, 404, status, "%s: %s key", when, name)
			status, _ = answerOffer(t, id, key, a, b, "Accept")
			assert.Equal(t, 404, status, "%s: %s key", when, name)
		}
	}

	madeFromTheLink("before")
	assert.Nil(t, readOffer(id).Agreed)

	status, _ := answerOffer(t, id, uid, a, b, "Accept")
	assert.Equal(t, 200, status)
	assert.NotEqual(t, uid, offerSecret(id))
	madeFromTheLink("after the first yes")
	assert.True(t, userExists(a))
	assert.True(t, userExists(b))
}

// A page from before offers waited takes any success to mean that the accounts are merged. It gets a
// refusal instead, with words that it shows as they are and that say what is really happening.
func TestMergeOfferOlderPageIsNotToldTheAccountsAreMerged(t *testing.T) {
	id, secret, a, b := newOffer(t, "OfferOlderPage")

	post := func(key string, keep, other uint64) (int, string) {
		body := fmt.Sprintf(`{"id":"%d","uid":"%s","user1":%d,"user2":%d,"action":"Accept"}`, id, key, keep, other)
		req := httptest.NewRequest("POST", "/api/merge", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		resp, err := getApp().Test(req, 60000)
		assert.NoError(t, err)
		return resp.StatusCode, string(rsp(resp))
	}

	status, said := post(accountKey(id, secret, a), a, b)
	assert.Equal(t, 400, status)
	assert.Contains(t, said, "If nobody says no by ")
	assert.NotNil(t, readOffer(id).Agreed, "the yes counts")
	assert.Len(t, queuedTasks("email_merge_check", id), 1)
	assert.True(t, userExists(b))

	// The other account's yes does merge them, and that is a success on any page.
	status, _ = post(accountKey(id, secret, b), a, b)
	assert.Equal(t, 200, status)
	assert.False(t, userExists(b))
}

func TestMergeOfferNoIsFinal(t *testing.T) {
	id, uid, a, b := newOffer(t, "OfferNo")

	answerOffer(t, id, accountKey(id, uid, a), a, b, "Accept")
	status, _ := answerOffer(t, id, accountKey(id, uid, b), a, b, "Reject")
	assert.Equal(t, 200, status)
	assert.NotNil(t, readOffer(id).Rejected)

	status, body := answerOffer(t, id, accountKey(id, uid, b), b, a, "Accept")
	assert.Equal(t, 400, status)
	assert.Contains(t, body["_body"], "separate")

	askedAgo(id, "8 DAY")
	status, _ = completeOffer(t, id, completeKey(id, uid))
	assert.Equal(t, 400, status)

	assert.True(t, userExists(a))
	assert.True(t, userExists(b))
	assert.Len(t, queuedTasks("email_merge_done", id), 0)
}

// The person who said yes can change their mind before the merge.
func TestMergeOfferFirstPersonCanSayNoAfterYes(t *testing.T) {
	id, uid, a, b := newOffer(t, "OfferChangeMind")
	key := accountKey(id, uid, a)

	answerOffer(t, id, key, a, b, "Accept")
	status, _ := answerOffer(t, id, key, a, b, "Reject")
	assert.Equal(t, 200, status)
	assert.NotNil(t, readOffer(id).Rejected)
}

func TestMergeOfferFirstYesIsRefusedForAMemberWhoOptedOut(t *testing.T) {
	id, uid, a, b := newOffer(t, "OfferOptOut")
	database.DBConn.Exec("UPDATE users SET settings = ? WHERE id = ?", `{"canmerge":false}`, b)

	status, _ := answerOffer(t, id, accountKey(id, uid, a), a, b, "Accept")
	assert.Equal(t, 400, status)
	assert.Nil(t, readOffer(id).Agreed)
	assert.Len(t, queuedTasks("email_merge_check", id), 0)
}

func TestMergeOfferFirstYesIsRefusedForATrashNothingAccount(t *testing.T) {
	id, uid, a, b := newOffer(t, "OfferTN")
	stampTN(b, 991093)

	status, _ := answerOffer(t, id, accountKey(id, uid, a), a, b, "Accept")
	assert.Equal(t, 400, status)
	assert.Nil(t, readOffer(id).Agreed)
}

func TestMergeOfferWrongKeyIsNotFound(t *testing.T) {
	id, uid, a, b := newOffer(t, "OfferWrongKey")

	status, _ := answerOffer(t, id, accountKey(id, uid, 999999999), a, b, "Accept")
	assert.Equal(t, 404, status)
	status, _ = answerOffer(t, id, completeKey(id, uid), a, b, "Accept")
	assert.Equal(t, 400, status, "the batch's key cannot answer for a member")
	status, _ = completeOffer(t, id, accountKey(id, uid, a))
	assert.Equal(t, 404, status, "a member's key cannot complete an offer")
	assert.Nil(t, readOffer(id).Agreed)
}

func TestMergeOfferCompleteAfterAWeekKeepsTheChosenAccount(t *testing.T) {
	id, uid, a, b := newOffer(t, "OfferComplete")
	answerOffer(t, id, accountKey(id, uid, a), b, a, "Accept")

	// Not yet a week.
	status, _ := completeOffer(t, id, completeKey(id, uid))
	assert.Equal(t, 409, status)
	assert.True(t, userExists(a))
	assert.True(t, userExists(b))

	askedAgo(id, "10081 MINUTE")
	status, body := completeOffer(t, id, completeKey(id, uid))
	assert.Equal(t, 200, status, fmt.Sprint(body))
	assert.True(t, userExists(b), "the account chosen at the first yes is kept")
	assert.False(t, userExists(a))
	assert.NotNil(t, readOffer(id).Accepted)
	assert.Len(t, queuedTasks("email_merge_done", id), 1)

	status, _ = completeOffer(t, id, completeKey(id, uid))
	assert.Equal(t, 409, status)
}

// The other account's week runs from when we asked it. If its email never went out, nothing merges,
// however old the first yes is.
func TestMergeOfferWeekRunsFromWhenTheOtherAccountWasAsked(t *testing.T) {
	id, secret, a, b := newOffer(t, "OfferAsked")
	answerOffer(t, id, accountKey(id, secret, a), a, b, "Accept")
	database.DBConn.Exec("UPDATE merges SET agreed = NOW() - INTERVAL 30 DAY WHERE id = ?", id)

	status, _ := completeOffer(t, id, completeKey(id, secret))
	assert.Equal(t, 409, status, "never asked")

	database.DBConn.Exec("UPDATE merges SET asked = NOW() - INTERVAL 6 DAY WHERE id = ?", id)
	status, _ = completeOffer(t, id, completeKey(id, secret))
	assert.Equal(t, 409, status, "asked six days ago")
	assert.True(t, userExists(b))

	// The page gives the day that it will happen.
	_, m := getOffer(t, id, accountKey(id, secret, b))
	on, err := time.Parse(time.RFC3339, fmt.Sprint(m["mergeon"]))
	assert.NoError(t, err)
	assert.WithinDuration(t, time.Now().Add(24*time.Hour), on, 2*time.Hour)

	database.DBConn.Exec("UPDATE merges SET asked = NOW() - INTERVAL 10081 MINUTE WHERE id = ?", id)
	status, _ = completeOffer(t, id, completeKey(id, secret))
	assert.Equal(t, 200, status)
	assert.False(t, userExists(b))
}

// An offer that can no longer be merged is closed when the batch tries to finish it, so it is
// not tried again every hour.
func TestMergeOfferCompleteClosesAnOfferThatCanNoLongerMerge(t *testing.T) {
	id, uid, a, b := newOffer(t, "OfferCompleteRefused")
	answerOffer(t, id, accountKey(id, uid, a), a, b, "Accept")
	database.DBConn.Exec("UPDATE users SET settings = ? WHERE id = ?", `{"canmerge":false}`, b)
	askedAgo(id, "8 DAY")

	status, _ := completeOffer(t, id, completeKey(id, uid))
	assert.Equal(t, 400, status)
	assert.NotNil(t, readOffer(id).Rejected)
	assert.Nil(t, readOffer(id).Accepted)
	assert.True(t, userExists(a))
	assert.True(t, userExists(b))
}

func TestMergeOfferTwoYesesAtOnceMergeOnce(t *testing.T) {
	id, uid, a, b := newOffer(t, "OfferRace")
	answerOffer(t, id, accountKey(id, uid, a), a, b, "Accept")

	var wg sync.WaitGroup
	statuses := make([]int, 3)
	for i := range statuses {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			statuses[i], _ = answerOffer(t, id, accountKey(id, uid, b), b, a, "Accept")
		}(i)
	}
	wg.Wait()

	ok := 0
	for _, s := range statuses {
		if s == 200 {
			ok++
		} else {
			assert.Contains(t, []int{404, 409}, s)
		}
	}
	assert.Equal(t, 1, ok, "exactly one request merges")
	assert.Len(t, queuedTasks("email_merge_done", id), 1)
	assert.False(t, userExists(a))
}

func TestMergeOfferTwoFirstYesesAtOnceSendOneEmail(t *testing.T) {
	id, uid, a, b := newOffer(t, "OfferRaceFirst")

	var wg sync.WaitGroup
	for i := 0; i < 3; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			answerOffer(t, id, accountKey(id, uid, a), a, b, "Accept")
		}()
	}
	wg.Wait()

	assert.Len(t, queuedTasks("email_merge_check", id), 1)
	assert.True(t, userExists(b))
}

func TestGetMergeAnswersForTheAccountInTheLink(t *testing.T) {
	id, uid, a, b := newOffer(t, "OfferGet")
	database.DBConn.Exec("INSERT INTO users_logins (userid, type, uid, credentials) VALUES (?, 'Native', ?, 'hashed')",
		a, fmt.Sprintf("native-offerget-%d", a))
	keyA := accountKey(id, uid, a)
	keyB := accountKey(id, uid, b)

	status, m := getOffer(t, id, keyA)
	assert.Equal(t, 200, status)
	assert.Equal(t, keyA, m["uid"], "the key it was called with, never merges.uid")
	assert.Equal(t, float64(a), m["you"])
	assert.Nil(t, m["agreed"])
	assert.Nil(t, m["agreedby"])
	assert.Nil(t, m["mergeon"])

	logins := m["user1"].(map[string]interface{})["logins"].([]interface{})
	if assert.Len(t, logins, 1) {
		assert.Equal(t, map[string]interface{}{"type": "Native"}, logins[0], "only the type of each login")
	}

	answerOffer(t, id, keyA, a, b, "Accept")

	_, m = getOffer(t, id, keyA)
	assert.Equal(t, "you", m["agreedby"])
	assert.NotNil(t, m["agreed"])
	assert.NotNil(t, m["mergeon"])

	_, m = getOffer(t, id, keyB)
	assert.Equal(t, float64(b), m["you"])
	assert.Equal(t, "other", m["agreedby"])

	status, _ = getOffer(t, id, completeKey(id, uid))
	assert.Equal(t, 404, status)
	status, _ = getOffer(t, id, uid)
	assert.Equal(t, 404, status, "the secret itself opens nothing")

	// The link in an email from before accounts had their own.
	old := generateTestUID()
	database.DBConn.Exec("UPDATE merges SET uid = ? WHERE id = ?", old, id)
	_, m = getOffer(t, id, old)
	assert.Equal(t, float64(0), m["you"], "an old link does not say which account")
	assert.Equal(t, "unknown", m["agreedby"])
	assert.Equal(t, old, m["uid"])
}

func TestCreateMergeDoesNotReturnTheOfferSecret(t *testing.T) {
	prefix := uniquePrefix("MergeCrtNoUID")
	groupID := CreateTestGroup(t, prefix)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
	CreateTestMembership(t, modID, groupID, utils.ROLE_OWNER)
	_, token := CreateTestSession(t, modID)
	a := CreateTestUser(t, prefix+"_a", utils.SYSTEMROLE_USER)
	b := CreateTestUser(t, prefix+"_b", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, a, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, b, groupID, utils.ROLE_MEMBER)

	body := fmt.Sprintf(`{"user1":%d,"user2":%d,"email":true}`, a, b)
	req := httptest.NewRequest("PUT", fmt.Sprintf("/api/merge?jwt=%s", token), strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := getApp().Test(req)
	assert.Equal(t, 200, resp.StatusCode)

	var result map[string]interface{}
	json2.Unmarshal(rsp(resp), &result)
	assert.NotContains(t, result, "uid")

	id := uint64(result["id"].(float64))
	tasks := queuedTasks("email_merge", id)
	if assert.Len(t, tasks, 1) {
		assert.NotContains(t, tasks[0], "uid", "the batch reads the secret from the offer")
		assert.NotContains(t, tasks[0], "secret")
	}
	assert.Len(t, offerSecret(id), 32)
	assert.NotContains(t, result, "secret")
}

// bothSayYes answers yes from each account in turn, which merges them keeping keep.
func bothSayYes(t *testing.T, mergeID uint64, uid string, keep uint64, other uint64) int {
	answerOffer(t, mergeID, accountKey(mergeID, uid, keep), keep, other, "Accept")
	status, _ := answerOffer(t, mergeID, accountKey(mergeID, uid, other), keep, other, "Accept")
	return status
}

// The first yes and the email to the other account are one step: if the email cannot be queued,
// no yes is recorded, so the week never runs without the other account being told.
func TestMergeOfferFirstYesIsNotRecordedWhenTheEmailCannotBeQueued(t *testing.T) {
	id, uid, a, b := newOffer(t, "OfferQueueFails")

	saved := merge.QueueTaskTx
	merge.QueueTaskTx = func(tx *gorm.DB, taskType string, data map[string]interface{}) error {
		return errors.New("queue unavailable")
	}
	status, _ := answerOffer(t, id, accountKey(id, uid, a), a, b, "Accept")
	merge.QueueTaskTx = saved

	assert.Equal(t, 500, status)
	assert.Nil(t, readOffer(id).Agreed, "no yes without the email")
	assert.Len(t, queuedTasks("email_merge_check", id), 0)

	// Trying again works.
	status, body := answerOffer(t, id, accountKey(id, uid, a), a, b, "Accept")
	assert.Equal(t, 200, status)
	assert.Equal(t, true, body["waiting"])
	assert.Len(t, queuedTasks("email_merge_check", id), 1)
}

// An account its owner deleted during the week is not merged by the batch, and the offer is closed.
func TestMergeOfferCompleteRefusesAnAccountDeletedDuringTheWeek(t *testing.T) {
	id, uid, a, b := newOffer(t, "OfferDeletedComplete")
	answerOffer(t, id, accountKey(id, uid, a), a, b, "Accept")
	database.DBConn.Exec("UPDATE users SET deleted = NOW() WHERE id = ?", b)
	askedAgo(id, "8 DAY")

	status, _ := completeOffer(t, id, completeKey(id, uid))
	assert.Equal(t, 404, status)
	assert.NotNil(t, readOffer(id).Rejected)
	assert.Nil(t, readOffer(id).Accepted)
	assert.True(t, userExists(a))
	assert.True(t, userExists(b))
	assert.Len(t, queuedTasks("email_merge_done", id), 0)
}

// The other account's yes does not merge into, or out of, an account that has been deleted.
func TestMergeOfferSecondYesRefusesADeletedAccount(t *testing.T) {
	id, uid, a, b := newOffer(t, "OfferDeletedYes")
	answerOffer(t, id, accountKey(id, uid, a), a, b, "Accept")
	database.DBConn.Exec("UPDATE users SET deleted = NOW() WHERE id = ?", a)

	status, _ := answerOffer(t, id, accountKey(id, uid, b), b, a, "Accept")
	assert.Equal(t, 404, status)
	assert.Nil(t, readOffer(id).Accepted)
	assert.True(t, userExists(a))
	assert.True(t, userExists(b))
}

// A closed offer says so in a field the page reads, not only in its wording, and the wording does
// not claim that a person said no: the API also closes offers that can no longer be merged. It is a
// 400 because an older page takes any 409 to mean that the accounts are already combined.
func TestMergeOfferClosedAnswerCarriesAFlag(t *testing.T) {
	id, uid, a, b := newOffer(t, "OfferClosedFlag")
	answerOffer(t, id, accountKey(id, uid, a), a, b, "Reject")

	status, body := answerOffer(t, id, accountKey(id, uid, b), b, a, "Accept")
	assert.Equal(t, 400, status)
	assert.Equal(t, true, body["closed"])
	assert.NotContains(t, body["_body"], "turned down")
}

// referredOffer is an offer that a says yes to, keeping keep, whose other account the batch could not
// email. Both accounts are on a community that mod runs. The yes is a month old.
func referredOffer(t *testing.T, name string) (id uint64, secret string, a, b, mod uint64, modToken string) {
	prefix := uniquePrefix(name)
	groupID := CreateTestGroup(t, prefix)
	mod = CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
	CreateTestMembership(t, mod, groupID, utils.ROLE_OWNER)
	_, modToken = CreateTestSession(t, mod)
	a = CreateTestUser(t, prefix+"_a", utils.SYSTEMROLE_USER)
	b = CreateTestUser(t, prefix+"_b", utils.SYSTEMROLE_USER)
	CreateTestMembership(t, a, groupID, utils.ROLE_MEMBER)
	CreateTestMembership(t, b, groupID, utils.ROLE_MEMBER)
	id, secret = createTestMerge(t, a, b, mod)

	status, _ := answerOffer(t, id, accountKey(id, secret, a), b, a, "Accept")
	assert.Equal(t, 200, status)
	database.DBConn.Exec("UPDATE merges SET agreed = NOW() - INTERVAL 30 DAY, referred = NOW() - INTERVAL 30 DAY WHERE id = ?", id)
	database.DBConn.Exec("INSERT INTO users_related (user1, user2, notified) VALUES (LEAST(?, ?), GREATEST(?, ?), 0)", a, b, a, b)
	return id, secret, a, b, mod, modToken
}

// decide sends a volunteer's decision. token is "" for somebody who is not signed in.
func decide(t *testing.T, mergeID uint64, token string, action string) (int, string) {
	url := "/api/merge"
	if token != "" {
		url += "?jwt=" + token
	}
	req := httptest.NewRequest("POST", url, strings.NewReader(fmt.Sprintf(`{"id":%d,"action":"%s"}`, mergeID, action)))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req, 60000)
	assert.NoError(t, err)
	return resp.StatusCode, string(rsp(resp))
}

// Nobody was asked, so the offer never goes ahead by itself. The page gives no date, and the other account can
// still say yes.
func TestMergeOfferReferredWaitsForAVolunteer(t *testing.T) {
	id, secret, a, b, _, _ := referredOffer(t, "OfferReferred")

	status, _ := completeOffer(t, id, completeKey(id, secret))
	assert.Equal(t, 409, status)
	assert.True(t, userExists(a))
	assert.True(t, userExists(b))

	for _, account := range []uint64{a, b} {
		_, m := getOffer(t, id, accountKey(id, secret, account))
		assert.Equal(t, true, m["referred"])
		assert.Nil(t, m["mergeon"], "no day to give")
	}

	status, body := answerOffer(t, id, accountKey(id, secret, a), b, a, "Accept")
	assert.Equal(t, 200, status)
	assert.Equal(t, true, body["waiting"])
	assert.Equal(t, true, body["referred"])
	assert.Nil(t, body["mergeon"])

	status, _ = answerOffer(t, id, accountKey(id, secret, b), b, a, "Accept")
	assert.Equal(t, 200, status)
	assert.False(t, userExists(a), "both have said yes")
}

func TestMergeOfferVolunteerCombinesAReferredOffer(t *testing.T) {
	id, _, a, b, mod, token := referredOffer(t, "OfferApprove")

	status, said := decide(t, id, token, "Approve")
	assert.Equal(t, 200, status, said)
	assert.True(t, userExists(b), "the account that the member chose is kept")
	assert.False(t, userExists(a))
	assert.NotNil(t, readOffer(id).Accepted)
	assert.Len(t, queuedTasks("email_merge_done", id), 1)

	var byMod int64
	database.DBConn.Table("logs").Where("user = ? AND byuser = ? AND subtype = 'Merged'", b, mod).Count(&byMod)
	assert.NotZero(t, byMod, "the log says who decided")

	status, _ = decide(t, id, token, "Approve")
	assert.NotEqual(t, 200, status)
}

func TestMergeOfferVolunteerKeepsThemSeparate(t *testing.T) {
	id, secret, a, b, _, token := referredOffer(t, "OfferDecline")

	status, said := decide(t, id, token, "Decline")
	assert.Equal(t, 200, status, said)
	assert.NotNil(t, readOffer(id).Rejected)
	assert.True(t, userExists(a))
	assert.True(t, userExists(b))

	var listed int64
	database.DBConn.Table("users_related").Where("user1 = LEAST(?, ?) AND user2 = GREATEST(?, ?) AND notified = 0", a, b, a, b).Count(&listed)
	assert.Zero(t, listed, "dealt with")

	status, body := answerOffer(t, id, accountKey(id, secret, b), b, a, "Accept")
	assert.Equal(t, 400, status)
	assert.Equal(t, true, body["closed"])
	status, _ = decide(t, id, token, "Approve")
	assert.Equal(t, 400, status, "a no is final")
	assert.True(t, userExists(a))
}

func TestMergeOfferDecisionIsForAVolunteerWhoMayMergeThem(t *testing.T) {
	id, secret, a, b, _, token := referredOffer(t, "OfferDecideWho")
	_, askerToken := CreateTestSession(t, a)
	_, otherToken := CreateTestSession(t, b)
	elsewhere := CreateTestUser(t, uniquePrefix("OfferElsewhere"), utils.SYSTEMROLE_MODERATOR)
	CreateTestMembership(t, elsewhere, CreateTestGroup(t, uniquePrefix("OfferElsewhereG")), utils.ROLE_OWNER)
	_, elsewhereToken := CreateTestSession(t, elsewhere)

	for _, action := range []string{"Approve", "Decline"} {
		for who, c := range map[string]struct {
			token string
			want  int
		}{
			"nobody": {"", 401}, "the member who said yes": {askerToken, 403}, "the other account": {otherToken, 403},
			"a volunteer elsewhere": {elsewhereToken, 403},
		} {
			status, _ := decide(t, id, c.token, action)
			assert.Equal(t, c.want, status, "%s: %s", action, who)
		}
	}

	// No link carries a decision, whoever holds it.
	for _, key := range []string{accountKey(id, secret, a), accountKey(id, secret, b), completeKey(id, secret)} {
		status, _ := answerOffer(t, id, key, b, a, "Approve")
		assert.Equal(t, 401, status)
	}
	assert.Nil(t, readOffer(id).Accepted)
	assert.Nil(t, readOffer(id).Rejected)

	// Only an offer that waits for a volunteer: not one that is being asked about.
	database.DBConn.Exec("UPDATE merges SET referred = NULL, asked = NOW() WHERE id = ?", id)
	for _, action := range []string{"Approve", "Decline"} {
		status, _ := decide(t, id, token, action)
		assert.Equal(t, 409, status, action)
	}
	assert.True(t, userExists(a))
	assert.True(t, userExists(b))
	assert.Nil(t, readOffer(id).Rejected)
}

// Merging is one of the things a moderator can't do in a lockdown.
func TestMergeOfferDecisionIsRefusedInALockdown(t *testing.T) {
	id, _, a, b, _, token := referredOffer(t, "OfferLockdown")
	restore := modsHeld()
	defer restore()

	for _, action := range []string{"Approve", "Decline"} {
		req := httptest.NewRequest("POST", "/api/merge?jwt="+token, strings.NewReader(fmt.Sprintf(`{"id":%d,"action":"%s"}`, id, action)))
		req.Header.Set("Content-Type", "application/json")
		resp, err := getApp().Test(req, 60000)
		assert.NoError(t, err)
		assertLockdownRefused(t, resp)
	}
	assert.Nil(t, readOffer(id).Rejected)
	assert.True(t, userExists(a))
	assert.True(t, userExists(b))
}

// relatedList is what the Related Members list gives to the owner of the token.
func relatedList(t *testing.T, token string) []map[string]interface{} {
	resp, err := getApp().Test(httptest.NewRequest("GET", "/api/memberships?collection=Related&limit=1000&jwt="+token, nil), 60000)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)
	var pairs []map[string]interface{}
	json2.Unmarshal(rsp(resp), &pairs)
	return pairs
}

func pairOf(pairs []map[string]interface{}, a, b uint64) (int, map[string]interface{}) {
	for i, p := range pairs {
		if p["user1"] == float64(min(a, b)) && p["user2"] == float64(max(a, b)) {
			return i, p
		}
	}
	return -1, nil
}

// The Related Members list says which pairs wait for a decision, so that the card can offer it. They come
// first, because an email has sent somebody to look for them, and they are not dropped like other pairs
// when an account has no login: nothing else would ever settle them.
func TestRelatedMembersPutsPairsThatWaitForADecisionFirst(t *testing.T) {
	db := database.DBConn
	id, _, a, b, mod, token := referredOffer(t, "OfferRelated")

	// A newer pair on the same community, with logins, that waits for nothing.
	var groupID uint64
	db.Table("memberships").Select("groupid").Where("userid = ?", mod).Limit(1).Scan(&groupID)
	c := CreateTestUser(t, uniquePrefix("OfferRelatedC"), utils.SYSTEMROLE_USER)
	d := CreateTestUser(t, uniquePrefix("OfferRelatedD"), utils.SYSTEMROLE_USER)
	for _, u := range []uint64{c, d} {
		CreateTestMembership(t, u, groupID, utils.ROLE_MEMBER)
		db.Exec("INSERT INTO users_logins (userid, type, uid, credentials) VALUES (?, 'Native', ?, 'x')", u, fmt.Sprintf("offer-related-%d", u))
	}
	db.Exec("INSERT INTO users_related (user1, user2, notified) VALUES (LEAST(?, ?), GREATEST(?, ?), 0)", c, d, c, d)
	db.Exec("DELETE FROM users_logins WHERE userid IN (?, ?)", a, b)

	for i := 0; i < 2; i++ { // The first look must not take it off the list.
		pairs := relatedList(t, token)
		first, p := pairOf(pairs, a, b)
		if assert.NotNil(t, p) {
			assert.Equal(t, map[string]interface{}{"id": float64(id), "saidyes": float64(a), "keep": float64(b)}, p["offer"])
		}
		second, other := pairOf(pairs, c, d)
		if assert.NotNil(t, other) {
			assert.Nil(t, other["offer"])
		}
		assert.Less(t, first, second)
	}

	db.Exec("UPDATE merges SET referred = NULL, asked = NOW() WHERE id = ?", id)
	_, p := pairOf(relatedList(t, token), a, b)
	assert.Nil(t, p, "an offer that is being asked about is not for a volunteer")
}

// The email goes to Support when the moderator who made the offer can't act, so Support sees every pair that
// waits, whatever they moderate. A moderator elsewhere does not.
func TestRelatedMembersShowsSupportEveryPairThatWaits(t *testing.T) {
	id, _, a, b, _, _ := referredOffer(t, "OfferSupport")
	support := CreateTestUser(t, uniquePrefix("OfferSupportS"), utils.SYSTEMROLE_SUPPORT)
	_, supportToken := CreateTestSession(t, support)
	elsewhere := CreateTestUser(t, uniquePrefix("OfferSupportE"), utils.SYSTEMROLE_MODERATOR)
	CreateTestMembership(t, elsewhere, CreateTestGroup(t, uniquePrefix("OfferSupportG")), utils.ROLE_OWNER)
	_, elsewhereToken := CreateTestSession(t, elsewhere)

	_, p := pairOf(relatedList(t, elsewhereToken), a, b)
	assert.Nil(t, p)
	_, p = pairOf(relatedList(t, supportToken), a, b)
	assert.NotNil(t, p)

	status, said := decide(t, id, supportToken, "Approve")
	assert.Equal(t, 200, status, said)
	assert.False(t, userExists(a))
	assert.True(t, userExists(b))
}

// A ModTools tab from before has only "Ask" and "Ignore". Either settles an offer that waits, so that it is not
// left open with nobody able to see it.
func TestMergeOfferThatWaitsIsClosedByIgnoreOrByAskingAgain(t *testing.T) {
	db := database.DBConn
	send := func(method string, token string, a, b uint64, want int) {
		req := httptest.NewRequest(method, "/api/merge?jwt="+token, strings.NewReader(fmt.Sprintf(`{"user1":%d,"user2":%d,"email":false}`, b, a)))
		req.Header.Set("Content-Type", "application/json")
		resp, err := getApp().Test(req, 60000)
		assert.NoError(t, err)
		assert.Equal(t, want, resp.StatusCode)
	}

	id, _, a, b, _, token := referredOffer(t, "OfferIgnore")
	elsewhere := CreateTestUser(t, uniquePrefix("OfferIgnoreE"), utils.SYSTEMROLE_MODERATOR)
	CreateTestMembership(t, elsewhere, CreateTestGroup(t, uniquePrefix("OfferIgnoreG")), utils.ROLE_OWNER)
	_, elsewhereToken := CreateTestSession(t, elsewhere)
	send("DELETE", elsewhereToken, a, b, 403)
	assert.Nil(t, readOffer(id).Rejected, "not by a moderator who may not merge them")
	_, p := pairOf(relatedList(t, token), a, b)
	assert.NotNil(t, p, "and it is still there for those who may")
	send("DELETE", token, a, b, 200)
	assert.NotNil(t, readOffer(id).Rejected)

	id, _, a, b, _, token = referredOffer(t, "OfferAgain")
	send("PUT", token, a, b, 200)
	assert.NotNil(t, readOffer(id).Rejected)
	var open int64
	db.Table("merges").Where("user1 = ? AND user2 = ? AND rejected IS NULL AND accepted IS NULL", b, a).Count(&open)
	assert.Equal(t, int64(1), open, "the new offer")
	assert.True(t, userExists(a))
	assert.True(t, userExists(b))
}

// Two offers for one pair can both be waiting. One decision settles both.
func TestMergeOfferDecisionSettlesEveryOfferForThePair(t *testing.T) {
	id, _, a, b, mod, token := referredOffer(t, "OfferTwice")
	other, _ := createTestMerge(t, b, a, mod)
	database.DBConn.Exec("UPDATE merges SET agreed = NOW(), agreedby = ?, keepuser = ?, referred = NOW() WHERE id = ?", a, a, other)

	status, _ := decide(t, id, token, "Decline")
	assert.Equal(t, 200, status)
	assert.NotNil(t, readOffer(id).Rejected)
	assert.NotNil(t, readOffer(other).Rejected)
}
