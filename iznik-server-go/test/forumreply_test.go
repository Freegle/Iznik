package test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/utils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	frKey       = "test-forum-helper-key"
	frHelperKey = "test-helper-account-key"
	frAdminKey  = "test-forum-admin-key"
	frHelper    = "Helper_Bot"
)

var frCounter int64

// frIDs gives topic and post ids that no other test or run is using.
func frIDs() (topic uint64, post uint64) {
	n := uint64(atomic.AddInt64(&frCounter, 1))
	base := uint64(3000000000) + uint64(time.Now().UnixNano()/1000%1000000)*1000
	return base + n, base + 500 + n
}

type fakePost struct {
	ID       uint64 `json:"id"`
	Username string `json:"username"`
	Number   int    `json:"post_number"`
	// CreatedAt is when the post was made, as the forum writes it. Empty leaves it out.
	CreatedAt string `json:"created_at,omitempty"`
}

type fakeTopic struct {
	closed, archived bool
	highest          int
	posts            []fakePost
	people           []string // who else has posted, as the forum lists them beside the posts
	// lastPosted is when the topic's newest post was made. Zero says just now.
	lastPosted time.Time
}

type recordedPost struct {
	apiKey      string
	apiUsername string
	hasUsername bool
	body        map[string]interface{}
}

type fakeForumHelper struct {
	mu        sync.Mutex
	topics    map[uint64]*fakeTopic
	posted    []recordedPost
	postMode  string // ok, refuse, drop, fivexx, redirect, noid, queue
	topicFail bool
	// busyTopic and busyPost are how many more topic checks and posts are answered with "too many requests,
	// wait busyWait seconds" before the fake does what it was asked. Those posts are counted in turnedAway.
	busyTopic, busyPost, busyWait int
	turnedAway                    int
	nextPost                      uint64
	lookups                       []http.Header
	adminStatus                   int
	adminBody                     string
	topicKeys                     []string
	// onTopic, when set, runs as a topic check is answered, before the answer is sent.
	onTopic func()
}

func newFakeForumHelper(t *testing.T) (*fakeForumHelper, *httptest.Server) {
	f := &fakeForumHelper{topics: map[uint64]*fakeTopic{}, postMode: "ok", nextPost: 4100000000 + uint64(atomic.AddInt64(&frCounter, 1))*1000, adminStatus: 404}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/t/") && strings.HasSuffix(r.URL.Path, "/last.json"):
			f.topicKeys = append(f.topicKeys, r.Header.Get("Api-Key")+"|"+r.Header.Get("Api-Username"))
			if f.busyTopic > 0 {
				f.busyTopic--
				f.tooMany(w)
				return
			}
			if f.topicFail {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			var id uint64
			fmt.Sscanf(strings.TrimPrefix(r.URL.Path, "/t/"), "%d", &id)
			tp, ok := f.topics[id]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			if f.onTopic != nil {
				f.onTopic()
			}
			lastPosted := tp.lastPosted
			if lastPosted.IsZero() {
				lastPosted = time.Now()
			}
			participants := []map[string]string{}
			for _, name := range tp.people {
				participants = append(participants, map[string]string{"username": name})
			}
			json.NewEncoder(w).Encode(map[string]interface{}{
				"details": map[string]interface{}{"participants": participants},
				"closed":  tp.closed, "archived": tp.archived, "highest_post_number": tp.highest,
				"last_posted_at": lastPosted.UTC().Format(time.RFC3339Nano),
				"post_stream":    map[string]interface{}{"posts": tp.posts},
			})
		case r.Method == "POST" && r.URL.Path == "/posts.json":
			if f.busyPost > 0 {
				f.busyPost--
				f.turnedAway++
				f.tooMany(w)
				return
			}
			var body map[string]interface{}
			raw, _ := io.ReadAll(r.Body)
			json.Unmarshal(raw, &body)
			_, hasUser := r.Header["Api-Username"]
			f.posted = append(f.posted, recordedPost{apiKey: r.Header.Get("Api-Key"), apiUsername: r.Header.Get("Api-Username"),
				hasUsername: hasUser, body: body})
			switch f.postMode {
			case "refuse":
				w.WriteHeader(http.StatusUnprocessableEntity)
				w.Write([]byte(`{"errors":["Body seems unclear","Try again"]}`))
			case "fivexx":
				w.WriteHeader(http.StatusBadGateway)
			case "redirect":
				w.Header().Set("Location", "/somewhere-else/posts.json")
				w.WriteHeader(http.StatusFound)
			case "noid":
				w.Write([]byte(`{}`))
			case "queue":
				w.Write([]byte(`{"action":"enqueued","success":true,"pending_count":1,"pending_post":{"id":5}}`))
			default:
				f.nextPost++
				if tp, ok := f.topics[uint64(body["topic_id"].(float64))]; ok {
					tp.highest++
					tp.posts = append(tp.posts, fakePost{ID: f.nextPost, Username: frHelper, Number: tp.highest,
						CreatedAt: time.Now().UTC().Format(time.RFC3339Nano)})
				}
				if f.postMode == "drop" {
					conn, _, err := w.(http.Hijacker).Hijack()
					if err == nil {
						conn.Close()
					}
					return
				}
				json.NewEncoder(w).Encode(map[string]interface{}{"id": f.nextPost})
			}
		case strings.HasPrefix(r.URL.Path, "/admin/users/") && strings.HasSuffix(r.URL.Path, ".json"):
			f.lookups = append(f.lookups, r.Header.Clone())
			w.WriteHeader(f.adminStatus)
			w.Write([]byte(f.adminBody))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Setenv("DISCOURSE_API", srv.URL)
	t.Setenv("DISCOURSE_APIKEY", frAdminKey)
	t.Setenv("DISCOURSE_HELPER_APIKEY", frHelperKey)
	t.Setenv("DISCOURSE_HELPER_USERNAME", frHelper)
	t.Setenv("FORUM_HELPER_KEY", frKey)
	t.Cleanup(srv.Close)
	return f, srv
}

// tooMany answers as the forum does when it has had too many requests. The wait is in the body only.
func (f *fakeForumHelper) tooMany(w http.ResponseWriter) {
	w.WriteHeader(http.StatusTooManyRequests)
	fmt.Fprintf(w, `{"errors":["You've performed this action too many times. Please wait %d seconds before trying again."],"error_type":"rate_limit","extras":{"wait_seconds":%d}}`, f.busyWait, f.busyWait)
}

// setBusy makes the fake turn away the next topic checks and posts, asking for a wait of so many seconds.
func (f *fakeForumHelper) setBusy(topics, posts, wait int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.busyTopic, f.busyPost, f.busyWait = topics, posts, wait
}

func (f *fakeForumHelper) turnedAwayCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.turnedAway
}

func (f *fakeForumHelper) topic(id uint64, highest int) *fakeTopic {
	f.mu.Lock()
	defer f.mu.Unlock()
	tp := &fakeTopic{highest: highest}
	f.topics[id] = tp
	return tp
}

func (f *fakeForumHelper) postedCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.posted)
}

// The handler holds the fake's lock while it serves a request, and a dropped connection sends nothing
// back to order the two sides. So a test reads and changes the fake only through these.

// setMode says how the fake answers a post from now on.
func (f *fakeForumHelper) setMode(mode string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.postMode = mode
}

// failTopic makes the topic check fail, or work again.
func (f *fakeForumHelper) failTopic(fail bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.topicFail = fail
}

// editTopic changes one topic's state.
func (f *fakeForumHelper) editTopic(id uint64, fn func(tp *fakeTopic)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn(f.topics[id])
}

// dropTopic makes the fake forget a topic, so a check of it answers 404.
func (f *fakeForumHelper) dropTopic(id uint64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.topics, id)
}

// setPosts replaces the posts the fake shows in a topic.
func (f *fakeForumHelper) setPosts(id uint64, posts []fakePost) {
	f.editTopic(id, func(tp *fakeTopic) { tp.posts = posts })
}

// postsOf returns a copy of the posts in a topic.
func (f *fakeForumHelper) postsOf(id uint64) []fakePost {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]fakePost(nil), f.topics[id].posts...)
}

// postedAt returns the i-th post the fake was asked to make.
func (f *fakeForumHelper) postedAt(i int) recordedPost {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.posted[i]
}

// topicKey returns the key and username the i-th topic check carried.
func (f *fakeForumHelper) topicKey(i int) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.topicKeys[i]
}

// nextID returns the id of the last post the fake made, which the next one follows.
func (f *fakeForumHelper) nextID() uint64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.nextPost
}

// setOnTopic sets what runs while a topic check is being answered. It runs with the fake locked, so
// it must not call these helpers.
func (f *fakeForumHelper) setOnTopic(fn func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.onTopic = fn
}

func frCall(t *testing.T, method, path, token, key string, body interface{}) (int, map[string]interface{}, string) {
	var reader io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		reader = bytes.NewBuffer(b)
	}
	if token != "" {
		sep := "?"
		if strings.Contains(path, "?") {
			sep = "&"
		}
		path += sep + "jwt=" + token
	}
	req := httptest.NewRequest(method, path, reader)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if key != "" {
		req.Header.Set("X-Forum-Helper-Key", key)
	}
	resp, err := getApp().Test(req, 15000)
	require.NoError(t, err)
	raw, _ := io.ReadAll(resp.Body)
	var out map[string]interface{}
	json.Unmarshal(raw, &out)
	return resp.StatusCode, out, string(raw)
}

func frDeposit(topic, post uint64, over map[string]interface{}) map[string]interface{} {
	b := map[string]interface{}{
		"topicid": topic, "postid": post, "postnumber": 3, "lastpostnumber": 3, "topictitle": "Test topic",
		"category": "Tech & ModTools", "author": "Some_Poster", "authorteam": false,
		"excerpt": "The digest came twice today.", "quote": "The digest came twice today.",
		"kind": "Answer", "suggestion": "Thanks for the report. I may be wrong, but that sounds like two digests overlapping.",
		"notes": "Checked the wiki.", "sources": []map[string]string{{"title": "Digests", "url": "https://wiki.ilovefreegle.org/Digests"}},
		"warnings": []string{"Not sure which group"},
	}
	for k, v := range over {
		b[k] = v
	}
	return b
}

// frInsert puts a row straight into the table with the given status, and removes it afterwards.
func frInsert(t *testing.T, topic, post uint64, status string, over map[string]interface{}) uint64 {
	cols := map[string]interface{}{
		"topicid": topic, "postid": post, "postnumber": 3, "lastpostnumber": 3, "topictitle": "Test topic",
		"author": "Some_Poster", "authorteam": 0, "excerpt": "excerpt", "quote": "A quoted line",
		"kind": "Answer", "suggestion": "A plain suggestion about the setting.", "status": status,
	}
	for k, v := range over {
		cols[k] = v
	}
	var names []string
	var marks []string
	var vals []interface{}
	for k, v := range cols {
		names = append(names, k)
		marks = append(marks, "?")
		vals = append(vals, v)
	}
	res := database.DBConn.Exec("INSERT INTO forum_reply_suggestions ("+strings.Join(names, ",")+") VALUES ("+strings.Join(marks, ",")+")", vals...)
	require.NoError(t, res.Error)
	var id uint64
	database.DBConn.Raw("SELECT id FROM forum_reply_suggestions WHERE postid = ?", post).Scan(&id)
	require.NotZero(t, id)
	t.Cleanup(func() { database.DBConn.Exec("DELETE FROM forum_reply_suggestions WHERE id = ?", id) })
	return id
}

func frRow(t *testing.T, id uint64) map[string]interface{} {
	var row struct {
		Status       string
		Statusreason *string
		Reply        *string
		Forumpostid  *uint64
		Decidedby    *uint64
		DecidedAt    *time.Time `gorm:"column:decided_at"`
	}
	database.DBConn.Raw("SELECT status, statusreason, reply, forumpostid, decidedby, decided_at FROM forum_reply_suggestions WHERE id = ?", id).Scan(&row)
	return map[string]interface{}{"status": row.Status, "statusreason": row.Statusreason, "reply": row.Reply,
		"forumpostid": row.Forumpostid, "decidedby": row.Decidedby, "decided_at": row.DecidedAt}
}

func frCleanupTopic(t *testing.T, topic uint64) {
	t.Cleanup(func() { database.DBConn.Exec("DELETE FROM forum_reply_suggestions WHERE topicid = ?", topic) })
}

func frSupport(t *testing.T, prefix string) (uint64, string) {
	id := CreateTestUser(t, prefix+"_support", utils.SYSTEMROLE_SUPPORT)
	_, token := CreateTestSession(t, id)
	return id, token
}

func frSuggestionFor(t *testing.T, body map[string]interface{}, topic uint64) map[string]interface{} {
	list, _ := body["suggestions"].([]interface{})
	for _, s := range list {
		m := s.(map[string]interface{})
		if uint64(m["topicid"].(float64)) == topic {
			return m
		}
	}
	return nil
}

func TestForumReplyListAndDecideNeedSupport(t *testing.T) {
	newFakeForumHelper(t)
	prefix := uniquePrefix("frgate")
	topic, post := frIDs()
	id := frInsert(t, topic, post, "Pending", map[string]interface{}{"excerpt": "secret excerpt " + prefix})

	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	_, userToken := CreateTestSession(t, userID)
	modID := CreateTestUser(t, prefix+"_mod", utils.SYSTEMROLE_MODERATOR)
	_, modToken := CreateTestSession(t, modID)

	for _, c := range []struct {
		method, path string
		body         interface{}
	}{
		{"GET", "/api/forumreply", nil},
		{"GET", "/apiv2/forumreply", nil},
		{"PATCH", "/api/forumreply", map[string]interface{}{"id": id, "action": "Discard"}},
		{"PATCH", "/apiv2/forumreply", map[string]interface{}{"id": id, "action": "Discard"}},
	} {
		code, _, raw := frCall(t, c.method, c.path, "", "", c.body)
		assert.Equal(t, 401, code, c.method+" "+c.path)
		assert.NotContains(t, raw, "secret excerpt")
		for _, tok := range []string{userToken, modToken} {
			code, _, raw = frCall(t, c.method, c.path, tok, "", c.body)
			assert.Equal(t, 403, code, c.method+" "+c.path)
			assert.NotContains(t, raw, "secret excerpt")
		}
	}
	assert.Equal(t, "Pending", frRow(t, id)["status"], "a refused request must change nothing")

	// A forum helper key is not a session.
	code, _, _ := frCall(t, "GET", "/api/forumreply", "", frKey, nil)
	assert.Equal(t, 401, code)

	_, supportToken := frSupport(t, prefix)
	code, body, _ := frCall(t, "GET", "/api/forumreply", supportToken, "", nil)
	assert.Equal(t, 200, code)
	assert.EqualValues(t, 0, body["ret"])
	assert.Equal(t, "Success", body["status"])
	assert.NotNil(t, frSuggestionFor(t, body, topic))

	adminID := CreateTestUser(t, prefix+"_admin", utils.SYSTEMROLE_ADMIN)
	_, adminToken := CreateTestSession(t, adminID)
	code, body, _ = frCall(t, "GET", "/apiv2/forumreply", adminToken, "", nil)
	assert.Equal(t, 200, code)
	assert.NotNil(t, frSuggestionFor(t, body, topic))
}

func TestForumReplyKeyedRoutesNeedTheKey(t *testing.T) {
	newFakeForumHelper(t)
	topic, post := frIDs()
	frCleanupTopic(t, topic)

	routes := []struct {
		method, path string
		body         interface{}
	}{
		{"POST", "/api/forumreply", frDeposit(topic, post, nil)},
		{"POST", "/apiv2/forumreply/withdraw", map[string]interface{}{"topicid": topic}},
		{"GET", "/api/forumreply/poster?userid=5&username=Someone", nil},
		{"POST", "/api/forumreply/heartbeat", map[string]interface{}{"lastlap": "now"}},
	}

	for _, r := range routes {
		code, _, _ := frCall(t, r.method, r.path, "", "", r.body)
		assert.Equal(t, 401, code, "no key: "+r.path)
		code, _, _ = frCall(t, r.method, r.path, "", "wrong-key", r.body)
		assert.Equal(t, 401, code, "wrong key: "+r.path)
		code, _, _ = frCall(t, r.method, r.path, "", frKey+"x", r.body)
		assert.Equal(t, 401, code, "near miss: "+r.path)
	}

	var count int64
	database.DBConn.Raw("SELECT COUNT(*) FROM forum_reply_suggestions WHERE topicid = ?", topic).Scan(&count)
	assert.Zero(t, count, "a refused deposit must store nothing")

	// With the key they work.
	for _, r := range routes {
		code, _, raw := frCall(t, r.method, r.path, "", frKey, r.body)
		assert.Equal(t, 200, code, r.path+" "+raw)
	}

	// When the key is not configured nobody gets in, not even with an empty or a guessed one.
	t.Setenv("FORUM_HELPER_KEY", "")
	for _, r := range routes {
		code, _, _ := frCall(t, r.method, r.path, "", "", r.body)
		assert.Equal(t, 401, code, "unset env, no header: "+r.path)
		code, _, _ = frCall(t, r.method, r.path, "", frKey, r.body)
		assert.Equal(t, 401, code, "unset env, header: "+r.path)
	}

	// A support session is not the helper's key either.
	_, token := frSupport(t, uniquePrefix("frkey"))
	code, _, _ := frCall(t, "POST", "/api/forumreply/heartbeat", token, "", map[string]interface{}{"a": 1})
	assert.Equal(t, 401, code)
}

func TestForumReplyDepositValidation(t *testing.T) {
	newFakeForumHelper(t)
	topic, post := frIDs()
	frCleanupTopic(t, topic)

	bad := []struct {
		name  string
		over  map[string]interface{}
		field string
	}{
		{"zero topic", map[string]interface{}{"topicid": 0}, "topicid"},
		{"negative post", map[string]interface{}{"postid": -4}, "postid"},
		{"zero post number", map[string]interface{}{"postnumber": 0}, "postnumber"},
		{"last before post", map[string]interface{}{"postnumber": 5, "lastpostnumber": 4}, "lastpostnumber"},
		{"author with a space", map[string]interface{}{"author": "Some Poster"}, "author"},
		{"author with a bracket", map[string]interface{}{"author": "x]y"}, "author"},
		{"author empty", map[string]interface{}{"author": ""}, "author"},
		{"author too long", map[string]interface{}{"author": strings.Repeat("a", 61)}, "author"},
		{"unknown kind", map[string]interface{}{"kind": "Shout"}, "kind"},
		{"empty quote", map[string]interface{}{"quote": "  "}, "quote"},
		{"quote that is only markup", map[string]interface{}{"quote": "[][]<>"}, "quote"},
		{"empty suggestion", map[string]interface{}{"suggestion": ""}, "suggestion"},
		{"suggestion with html", map[string]interface{}{"suggestion": "See <b>this</b>"}, "suggestion"},
		{"suggestion with a mention", map[string]interface{}{"suggestion": "Maybe @Someone knows."}, "suggestion"},
		{"suggestion with an outside link", map[string]interface{}{"suggestion": "Look at https://evil.example/x"}, "suggestion"},
		{"team writer sent to the mailbox", map[string]interface{}{"authorteam": true, "suggestion": "Please email support@ilovefreegle.org."}, "suggestion"},
	}
	for _, c := range bad {
		code, _, raw := frCall(t, "POST", "/api/forumreply", "", frKey, frDeposit(topic, post, c.over))
		assert.Equal(t, 400, code, c.name+": "+raw)
		assert.Contains(t, raw, c.field, c.name)
	}

	// The same reply is fine for someone who is not on the team.
	code, _, raw := frCall(t, "POST", "/api/forumreply", "", frKey,
		frDeposit(topic, post, map[string]interface{}{"suggestion": "Please email support@ilovefreegle.org with the details."}))
	assert.Equal(t, 200, code, raw)
	var n int64
	database.DBConn.Raw("SELECT COUNT(*) FROM forum_reply_suggestions WHERE topicid = ?", topic).Scan(&n)
	assert.EqualValues(t, 1, n)
}

func TestForumReplyDepositMayTagWhoeverHasPosted(t *testing.T) {
	newFakeForumHelper(t)
	topic, post := frIDs()
	frCleanupTopic(t, topic)
	deposit := func(text string, people interface{}) (int, string) {
		over := map[string]interface{}{"suggestion": text}
		if people != nil {
			over["people"] = people
		}
		code, _, raw := frCall(t, "POST", "/api/forumreply", "", frKey, frDeposit(topic, post, over))
		return code, raw
	}

	// The writer can always be tagged, whether or not the helper says who else has posted.
	code, raw := deposit("@some_poster, which post was it?", nil)
	assert.Equal(t, 200, code, raw)
	code, raw = deposit("@Some_Poster, that is under Settings. @Jax, which community is yours?", []string{"Jax", "not a name"})
	assert.Equal(t, 200, code, raw)

	for _, text := range []string{"@Jax, which post was it?", "@Some_Poster and @moderators, can you look?", "@not, which post was it?"} {
		code, raw = deposit(text, []string{"not a name"})
		assert.Equal(t, 400, code, text)
		assert.Contains(t, raw, "suggestion", text)
	}

	// A fault goes to nobody, so it tags nobody.
	code, _, raw = frCall(t, "POST", "/api/forumreply", "", frKey, frDeposit(topic, post, map[string]interface{}{
		"kind": "Fault", "suggestion": "@Some_Poster says the merge was refused. Why?", "people": []string{"Some_Poster"}}))
	assert.Equal(t, 400, code, raw)
}

func TestForumReplySendMayTagWhoeverHasPosted(t *testing.T) {
	s := newSendFixture(t, map[string]interface{}{"suggestion": "@Some_Poster, see above. @Early_Bird, which post was it?"}, 3)
	s.f.editTopic(s.topic, func(tp *fakeTopic) {
		tp.posts = []fakePost{{ID: 1, Username: "Late_Comer", Number: 3}}
		tp.people = []string{"In_The_Middle"}
	})

	// A group, or somebody who has not posted, is refused and nothing is posted.
	for _, name := range []string{"moderators", "Somebody_Else", "here"} {
		_, body, raw := s.send(t, map[string]interface{}{"text": "@Some_Poster and @" + name + ", can you look?"})
		assert.Equal(t, "text-refused", body["reason"], raw)
		assert.Contains(t, body["message"], "@"+name)
	}
	assert.Zero(t, s.f.postedCount())
	assert.Equal(t, "Pending", frRow(t, s.id)["status"])

	// When the topic cannot be checked, only the writer and those the suggestion tagged are known.
	s.f.failTopic(true)
	_, body, _ := s.send(t, map[string]interface{}{"text": "@Late_Comer, can you look?", "force": true})
	assert.Equal(t, "text-refused", body["reason"])
	assert.Zero(t, s.f.postedCount())
	s.f.failTopic(false)

	// A volunteer may tag anybody the forum shows in the topic, and an address is not a tag.
	text := "@Late_Comer, @in_the_middle, @Early_Bird and @Some_Poster, please write to support@ilovefreegle.org."
	_, body, raw := s.send(t, map[string]interface{}{"text": text})
	assert.Equal(t, true, body["sent"], raw)
	require.Equal(t, 1, s.f.postedCount())
	assert.Contains(t, s.f.postedAt(0).body["raw"], text)
}

func TestForumReplySendAnywayKeepsTheTagsOfTheSuggestion(t *testing.T) {
	s := newSendFixture(t, map[string]interface{}{"suggestion": "@Some_Poster, see above. @Early_Bird, which post was it?"}, 3)
	s.f.failTopic(true)
	_, body, raw := s.send(t, map[string]interface{}{"force": true})
	assert.Equal(t, true, body["sent"], raw)
	assert.Equal(t, 1, s.f.postedCount())
}

func TestForumReplyDepositClipsAndCleans(t *testing.T) {
	newFakeForumHelper(t)
	topic, post := frIDs()
	frCleanupTopic(t, topic)

	var sources []map[string]string
	for i := 0; i < 12; i++ {
		sources = append(sources, map[string]string{"title": strings.Repeat("t", 300), "url": fmt.Sprintf("https://wiki.ilovefreegle.org/Page_%d", i)})
	}
	sources = append([]map[string]string{{"title": "Bad", "url": "https://evil.example/x"}}, sources...)
	var warnings []string
	for i := 0; i < 12; i++ {
		warnings = append(warnings, strings.Repeat("w", 300))
	}

	code, body, raw := frCall(t, "POST", "/api/forumreply", "", frKey, frDeposit(topic, post, map[string]interface{}{
		"topictitle": strings.Repeat("T", 400), "category": strings.Repeat("C", 200), "excerpt": strings.Repeat("e", 5000),
		"notes": strings.Repeat("n", 3000), "sources": sources, "warnings": warnings,
		"quote": "  Hello   [quote] <b>@Someone</b>\n see https://evil.example/x ",
	}))
	require.Equal(t, 200, code, raw)
	assert.Equal(t, "Pending", body["state"])
	id := uint64(body["id"].(float64))

	_, token := frSupport(t, uniquePrefix("frclip"))
	_, list, _ := frCall(t, "GET", "/api/forumreply", token, "", nil)
	s := frSuggestionFor(t, list, topic)
	require.NotNil(t, s)
	assert.EqualValues(t, id, s["id"])
	assert.Len(t, []rune(s["topictitle"].(string)), 255)
	assert.Len(t, []rune(s["category"].(string)), 80)
	assert.Len(t, []rune(s["excerpt"].(string)), 4000)
	assert.Len(t, []rune(s["notes"].(string)), 2000)
	srcs := s["sources"].([]interface{})
	assert.Len(t, srcs, 8)
	for _, x := range srcs {
		m := x.(map[string]interface{})
		assert.Len(t, []rune(m["title"].(string)), 200)
		assert.Contains(t, m["url"], "wiki.ilovefreegle.org")
	}
	ws := s["warnings"].([]interface{})
	assert.Len(t, ws, 8)
	assert.Len(t, []rune(ws[0].(string)), 200)
	quote := s["quote"].(string)
	assert.NotContains(t, quote, "[")
	assert.NotContains(t, quote, "<")
	assert.NotContains(t, quote, "://")
	assert.Contains(t, quote, "@​Someone")
}

func TestForumReplyDepositSupersedesAndUpserts(t *testing.T) {
	newFakeForumHelper(t)
	topic, post := frIDs()
	frCleanupTopic(t, topic)
	other, otherPost := frIDs()
	frCleanupTopic(t, other)

	deposit := func(topicid, postid uint64, text string) (uint64, string) {
		code, body, raw := frCall(t, "POST", "/api/forumreply", "", frKey, frDeposit(topicid, postid, map[string]interface{}{"suggestion": text}))
		require.Equal(t, 200, code, raw)
		return uint64(body["id"].(float64)), body["state"].(string)
	}

	first, state := deposit(topic, post, "First suggestion here.")
	assert.Equal(t, "Pending", state)
	elsewhere, _ := deposit(other, otherPost, "A suggestion on another topic.")

	// The same post again updates the row in place.
	again, state := deposit(topic, post, "Better wording of the first suggestion.")
	assert.Equal(t, first, again)
	assert.Equal(t, "Pending", state)
	var text string
	database.DBConn.Raw("SELECT suggestion FROM forum_reply_suggestions WHERE id = ?", first).Scan(&text)
	assert.Equal(t, "Better wording of the first suggestion.", text)

	// A newer post on the topic replaces the pending one, and leaves other topics alone.
	_, newPost := frIDs()
	second, state := deposit(topic, newPost, "A reply to the newer post.")
	assert.NotEqual(t, first, second)
	assert.Equal(t, "Pending", state)
	r := frRow(t, first)
	assert.Equal(t, "Superseded", r["status"])
	assert.Equal(t, "Replaced by a newer suggestion", *r["statusreason"].(*string))
	assert.Equal(t, "Pending", frRow(t, elsewhere)["status"])

	// A post that has been sent or discarded is left as it is, and the answer says so.
	database.DBConn.Exec("UPDATE forum_reply_suggestions SET status = 'Sent', reply = 'went out' WHERE id = ?", second)
	id, state := deposit(topic, newPost, "Trying to replace what was sent.")
	assert.Equal(t, second, id)
	assert.Equal(t, "Sent", state)
	database.DBConn.Raw("SELECT suggestion FROM forum_reply_suggestions WHERE id = ?", second).Scan(&text)
	assert.NotContains(t, text, "Trying to replace")

	// The first (superseded) post depositing again is not revived.
	_, state = deposit(topic, post, "Old post again.")
	assert.Equal(t, "Superseded", state)
}

func TestForumReplyDepositRefusesWhenTooManyWait(t *testing.T) {
	newFakeForumHelper(t)
	topic, post := frIDs()
	frCleanupTopic(t, topic)

	var pending int64
	database.DBConn.Raw("SELECT COUNT(*) FROM forum_reply_suggestions WHERE status = 'Pending'").Scan(&pending)
	need := 301 - int(pending)
	if need > 0 {
		base, _ := frIDs()
		var parts []string
		for i := 0; i < need; i++ {
			parts = append(parts, fmt.Sprintf("(%d, %d, 1, 1, 't', 'A_B', 0, 'e', 'q', 'Answer', 's', 'Pending')", base+uint64(i)*7+100000, base+uint64(i)*7+200000))
		}
		res := database.DBConn.Exec("INSERT INTO forum_reply_suggestions (topicid, postid, postnumber, lastpostnumber, topictitle, author, authorteam, excerpt, quote, kind, suggestion, status) VALUES " + strings.Join(parts, ","))
		require.NoError(t, res.Error)
		t.Cleanup(func() {
			database.DBConn.Exec("DELETE FROM forum_reply_suggestions WHERE topicid BETWEEN ? AND ? AND author = 'A_B'", base+100000, base+uint64(need)*7+100000)
		})
	}

	code, _, raw := frCall(t, "POST", "/api/forumreply", "", frKey, frDeposit(topic, post, nil))
	assert.Equal(t, 429, code, raw)
}

func TestForumReplyWithdraw(t *testing.T) {
	newFakeForumHelper(t)
	topic, post := frIDs()
	_, post2 := frIDs()
	_, post3 := frIDs()
	other, otherPost := frIDs()
	a := frInsert(t, topic, post, "Pending", nil)
	b := frInsert(t, topic, post2, "Sent", nil)
	c := frInsert(t, other, otherPost, "Pending", nil)
	d := frInsert(t, topic, post3, "Pending", nil)

	code, body, raw := frCall(t, "POST", "/api/forumreply/withdraw", "", frKey, map[string]interface{}{"topicid": topic, "reason": strings.Repeat("r", 400)})
	require.Equal(t, 200, code, raw)
	assert.EqualValues(t, 2, body["withdrawn"])
	assert.Equal(t, "Superseded", frRow(t, a)["status"])
	assert.Equal(t, "Superseded", frRow(t, d)["status"])
	assert.Len(t, *frRow(t, a)["statusreason"].(*string), 255)
	assert.Equal(t, "Sent", frRow(t, b)["status"])
	assert.Equal(t, "Pending", frRow(t, c)["status"])

	code, _, _ = frCall(t, "POST", "/api/forumreply/withdraw", "", frKey, map[string]interface{}{"topicid": 0})
	assert.Equal(t, 400, code)
}

func TestForumReplyListFilters(t *testing.T) {
	_, srv := newFakeForumHelper(t)
	prefix := uniquePrefix("frlist")
	supportID, token := frSupport(t, prefix)
	topic, post := frIDs()
	frCleanupTopic(t, topic)

	_, p2 := frIDs()
	_, p3 := frIDs()
	_, p4 := frIDs()
	_, p5 := frIDs()
	pending := frInsert(t, topic, post, "Pending", map[string]interface{}{
		"sources": `[{"title":"Wiki","url":"https://wiki.ilovefreegle.org/X"}]`, "warnings": `["careful"]`})
	frInsert(t, topic, p2, "Discarded", map[string]interface{}{"decidedby": supportID, "decided_at": time.Now()})
	fresh := frInsert(t, topic, p3, "Sending", map[string]interface{}{"decidedby": supportID, "decided_at": time.Now()})
	stale := frInsert(t, topic, p4, "Sending", map[string]interface{}{"decidedby": supportID, "decided_at": time.Now().Add(-5 * time.Minute), "statusreason": "unconfirmed"})
	sent := frInsert(t, topic, p5, "Sent", map[string]interface{}{"decidedby": supportID, "decided_at": time.Now(), "forumpostid": 4242})

	ids := func(body map[string]interface{}) map[uint64]map[string]interface{} {
		out := map[uint64]map[string]interface{}{}
		for _, s := range body["suggestions"].([]interface{}) {
			m := s.(map[string]interface{})
			if uint64(m["topicid"].(float64)) == topic {
				out[uint64(m["id"].(float64))] = m
			}
		}
		return out
	}

	_, body, _ := frCall(t, "GET", "/api/forumreply", token, "", nil)
	got := ids(body)
	assert.Contains(t, got, pending)
	assert.Contains(t, got, stale, "an old Sending row is shown as unconfirmed")
	assert.NotContains(t, got, fresh, "a Sending row from just now is being sent")
	assert.NotContains(t, got, sent)
	assert.Len(t, got, 2)
	assert.Equal(t, true, got[stale]["unconfirmed"])
	assert.Equal(t, false, got[pending]["unconfirmed"])
	assert.Equal(t, srv.URL+fmt.Sprintf("/t/%d/%d", topic, 3), got[pending]["url"])
	assert.Equal(t, srv.URL, body["forum"])
	assert.Equal(t, true, body["cansend"])
	assert.Equal(t, got[pending]["sources"].([]interface{})[0].(map[string]interface{})["title"], "Wiki")
	assert.Equal(t, []interface{}{"careful"}, got[pending]["warnings"])
	assert.Equal(t, []interface{}{}, got[stale]["sources"], "no sources comes back as an empty list")
	assert.Equal(t, []interface{}{}, got[stale]["warnings"])
	assert.NotEmpty(t, got[stale]["decidedname"])

	// pending is the same count as the rows a default list would hold.
	count := int(body["pending"].(float64))
	assert.GreaterOrEqual(t, count, 2)
	assert.Len(t, body["suggestions"].([]interface{}), min(count, 50))

	_, body, _ = frCall(t, "GET", "/api/forumreply?status=All", token, "", nil)
	got = ids(body)
	assert.Len(t, got, 5)
	assert.Equal(t, "Sent", got[sent]["status"])
	assert.Equal(t, srv.URL+"/p/4242", got[sent]["replyurl"])

	// count=1 gives the number and no rows.
	_, body, _ = frCall(t, "GET", "/api/forumreply?count=1", token, "", nil)
	assert.Empty(t, body["suggestions"].([]interface{}))
	assert.EqualValues(t, count, body["pending"])

	// Paging goes newest first, with before as a keyset.
	_, body, _ = frCall(t, "GET", fmt.Sprintf("/api/forumreply?status=All&limit=1&before=%d", sent), token, "", nil)
	rows := body["suggestions"].([]interface{})
	require.Len(t, rows, 1)
	assert.Less(t, uint64(rows[0].(map[string]interface{})["id"].(float64)), sent)
	_, body, _ = frCall(t, "GET", "/api/forumreply?status=All&limit=1000", token, "", nil)
	assert.LessOrEqual(t, len(body["suggestions"].([]interface{})), 50, "an out of range limit falls back to the default")

	// Without a forum set up for sending, the tab is copy only.
	t.Setenv("DISCOURSE_HELPER_APIKEY", "")
	_, body, _ = frCall(t, "GET", "/api/forumreply?count=1", token, "", nil)
	assert.Equal(t, false, body["cansend"])
}

func TestForumReplyHeartbeat(t *testing.T) {
	newFakeForumHelper(t)
	_, token := frSupport(t, uniquePrefix("frhb"))
	t.Cleanup(func() { database.DBConn.Exec("DELETE FROM config WHERE `key` = 'forum_helper_status'") })
	database.DBConn.Exec("DELETE FROM config WHERE `key` = 'forum_helper_status'")

	_, body, _ := frCall(t, "GET", "/api/forumreply?count=1", token, "", nil)
	assert.Nil(t, body["helper"], "no heartbeat yet")

	code, _, raw := frCall(t, "POST", "/api/forumreply/heartbeat", "", frKey, map[string]interface{}{"lastlap": "2026-12-09T10:00:00Z", "queued": 2})
	require.Equal(t, 200, code, raw)
	_, body, _ = frCall(t, "GET", "/api/forumreply?count=1", token, "", nil)
	helper := body["helper"].(map[string]interface{})
	assert.Equal(t, "2026-12-09T10:00:00Z", helper["lastlap"])
	assert.EqualValues(t, 2, helper["queued"])
	received, err := time.Parse(time.RFC3339, helper["received"].(string))
	require.NoError(t, err)
	assert.WithinDuration(t, time.Now(), received, time.Minute)

	// A second beat replaces the first.
	frCall(t, "POST", "/api/forumreply/heartbeat", "", frKey, map[string]interface{}{"lastlap": "later"})
	_, body, _ = frCall(t, "GET", "/api/forumreply?count=1", token, "", nil)
	helper = body["helper"].(map[string]interface{})
	assert.Equal(t, "later", helper["lastlap"])
	assert.Nil(t, helper["queued"])
	var n int64
	database.DBConn.Raw("SELECT COUNT(*) FROM config WHERE `key` = 'forum_helper_status'").Scan(&n)
	assert.EqualValues(t, 1, n)

	// Not an object, or too big.
	code, _, _ = frCall(t, "POST", "/api/forumreply/heartbeat", "", frKey, []int{1, 2})
	assert.Equal(t, 400, code)
	code, _, _ = frCall(t, "POST", "/api/forumreply/heartbeat", "", frKey, map[string]interface{}{"x": strings.Repeat("a", 2100)})
	assert.Equal(t, 400, code)
	_, body, _ = frCall(t, "GET", "/api/forumreply?count=1", token, "", nil)
	assert.Equal(t, "later", body["helper"].(map[string]interface{})["lastlap"])
}

func TestForumReplyPoster(t *testing.T) {
	f, _ := newFakeForumHelper(t)
	prefix := uniquePrefix("frposter")

	teamMember := CreateTestUser(t, prefix+"_member", utils.SYSTEMROLE_USER)
	teamID := createTestTeam(t, "Geeks")
	database.DBConn.Exec("INSERT INTO teams_members (userid, teamid) VALUES (?, ?)", teamMember, teamID)
	t.Cleanup(func() {
		database.DBConn.Exec("DELETE FROM teams_members WHERE userid = ? AND teamid = ?", teamMember, teamID)
	})
	supportUser := CreateTestUser(t, prefix+"_support", utils.SYSTEMROLE_SUPPORT)
	ordinary := CreateTestUser(t, prefix+"_ordinary", utils.SYSTEMROLE_USER)
	otherTeam := createTestTeam(t, prefix+"_other_team")
	otherMember := CreateTestUser(t, prefix+"_othermember", utils.SYSTEMROLE_USER)
	database.DBConn.Exec("INSERT INTO teams_members (userid, teamid) VALUES (?, ?)", otherMember, otherTeam)
	t.Cleanup(func() { database.DBConn.Exec("DELETE FROM teams_members WHERE userid = ?", otherMember) })

	ask := func(status int, body string) interface{} {
		f.mu.Lock()
		f.adminStatus, f.adminBody = status, body
		f.mu.Unlock()
		code, out, raw := frCall(t, "GET", "/api/forumreply/poster?userid=77&username=Some_Poster", "", frKey, nil)
		require.Equal(t, 200, code, raw)
		assert.EqualValues(t, 0, out["ret"])
		_, has := out["insider"]
		require.True(t, has, raw)
		return out["insider"]
	}
	sso := func(id uint64, admin bool) string {
		return fmt.Sprintf(`{"admin":%v,"single_sign_on_record":{"external_id":"%d"}}`, admin, id)
	}

	assert.Equal(t, true, ask(200, sso(teamMember, false)), "a member of the Geeks team")
	assert.Equal(t, true, ask(200, sso(supportUser, false)), "a Support account")
	assert.Equal(t, true, ask(200, sso(ordinary, true)), "the forum says admin")
	assert.Equal(t, false, ask(200, sso(ordinary, false)), "an ordinary member")
	assert.Equal(t, false, ask(200, sso(otherMember, false)), "a member of a team that is not on the list")
	assert.Equal(t, false, ask(200, `{"admin":false}`), "no single sign-on record")
	assert.Equal(t, false, ask(200, `{"admin":false,"single_sign_on_record":{"external_id":"nonsense"}}`))
	assert.Equal(t, false, ask(404, `{}`), "unknown forum user")
	assert.Nil(t, ask(500, `{}`), "forum error")
	assert.Nil(t, ask(429, `{}`), "rate limited")
	assert.Nil(t, ask(200, `not json`), "unreadable answer")

	// The lookup uses the admin key as the system user, never the helper's key.
	f.mu.Lock()
	h := f.lookups[0]
	f.mu.Unlock()
	assert.Equal(t, frAdminKey, h.Get("Api-Key"))
	assert.Equal(t, "system", h.Get("Api-Username"))

	// Other teams count when configured.
	t.Setenv("FORUM_HELPER_TEAMS", prefix+"_other_team")
	assert.Equal(t, true, ask(200, sso(otherMember, false)))
	assert.Equal(t, false, ask(200, sso(teamMember, false)))

	// Not set up means the forum cannot be asked.
	t.Setenv("DISCOURSE_APIKEY", "")
	code, out, _ := frCall(t, "GET", "/api/forumreply/poster?userid=77&username=Some_Poster", "", frKey, nil)
	assert.Equal(t, 200, code)
	assert.Nil(t, out["insider"])

	// Bad input.
	for _, q := range []string{"userid=0&username=A", "userid=x&username=A", "userid=5&username=bad%20name", "userid=5", "username=A"} {
		code, _, _ = frCall(t, "GET", "/api/forumreply/poster?"+q, "", frKey, nil)
		assert.Equal(t, 400, code, q)
	}
}

// ---- Discard and Send ----

func frPatch(t *testing.T, token string, body map[string]interface{}) (int, map[string]interface{}, string) {
	return frCall(t, "PATCH", "/api/forumreply", token, "", body)
}

func TestForumReplyDiscard(t *testing.T) {
	newFakeForumHelper(t)
	supportID, token := frSupport(t, uniquePrefix("frdiscard"))
	topic, p1 := frIDs()
	_, p2 := frIDs()
	_, p3 := frIDs()
	_, p4 := frIDs()
	frCleanupTopic(t, topic)

	pending := frInsert(t, topic, p1, "Pending", nil)
	code, body, raw := frPatch(t, token, map[string]interface{}{"id": pending, "action": "Discard"})
	require.Equal(t, 200, code, raw)
	assert.EqualValues(t, 0, body["ret"])
	r := frRow(t, pending)
	assert.Equal(t, "Discarded", r["status"])
	assert.EqualValues(t, supportID, *r["decidedby"].(*uint64))
	assert.NotNil(t, r["decided_at"])

	code, _, raw = frPatch(t, token, map[string]interface{}{"id": pending, "action": "Discard"})
	assert.Equal(t, 409, code)
	assert.Contains(t, raw, "Already discarded")

	stale := frInsert(t, topic, p2, "Sending", map[string]interface{}{"decided_at": time.Now().Add(-3 * time.Minute)})
	code, _, raw = frPatch(t, token, map[string]interface{}{"id": stale, "action": "Discard"})
	assert.Equal(t, 200, code, raw)
	assert.Equal(t, "Discarded", frRow(t, stale)["status"])

	fresh := frInsert(t, topic, p3, "Sending", map[string]interface{}{"decided_at": time.Now()})
	code, _, _ = frPatch(t, token, map[string]interface{}{"id": fresh, "action": "Discard"})
	assert.Equal(t, 409, code)
	assert.Equal(t, "Sending", frRow(t, fresh)["status"])

	sent := frInsert(t, topic, p4, "Sent", nil)
	code, _, _ = frPatch(t, token, map[string]interface{}{"id": sent, "action": "Discard"})
	assert.Equal(t, 409, code)

	code, _, _ = frPatch(t, token, map[string]interface{}{"id": 999999999, "action": "Discard"})
	assert.Equal(t, 404, code)
	code, _, _ = frPatch(t, token, map[string]interface{}{"id": pending, "action": "Shred"})
	assert.Equal(t, 400, code)
	code, _, _ = frPatch(t, token, map[string]interface{}{"action": "Discard"})
	assert.Equal(t, 400, code)
}

type sendFixture struct {
	f      *fakeForumHelper
	srv    *httptest.Server
	userID uint64
	token  string
	topic  uint64
	post   uint64
	id     uint64
}

func newSendFixture(t *testing.T, over map[string]interface{}, highest int) *sendFixture {
	f, srv := newFakeForumHelper(t)
	userID, token := frSupport(t, uniquePrefix("frsend"))
	topic, post := frIDs()
	frCleanupTopic(t, topic)
	f.topic(topic, highest)
	id := frInsert(t, topic, post, "Pending", over)
	return &sendFixture{f: f, srv: srv, userID: userID, token: token, topic: topic, post: post, id: id}
}

func (s *sendFixture) send(t *testing.T, extra map[string]interface{}) (int, map[string]interface{}, string) {
	body := map[string]interface{}{"id": s.id, "action": "Send"}
	for k, v := range extra {
		body[k] = v
	}
	return frPatch(t, s.token, body)
}

func TestForumReplySendPostsTheEditedText(t *testing.T) {
	s := newSendFixture(t, map[string]interface{}{"postnumber": 4, "lastpostnumber": 4, "author": "Jos_Ed", "quote": "A quoted line"}, 4)

	code, body, raw := s.send(t, map[string]interface{}{"text": "  Edited by a volunteer, with thanks.  ", "force": false})
	require.Equal(t, 200, code, raw)
	assert.Equal(t, true, body["sent"], raw)
	assert.EqualValues(t, 0, body["ret"])
	postID := uint64(body["forumpostid"].(float64))
	assert.Equal(t, s.srv.URL+fmt.Sprintf("/p/%d", postID), body["replyurl"])

	require.Equal(t, 1, s.f.postedCount())
	p := s.f.postedAt(0)
	assert.Equal(t, frHelperKey, p.apiKey)
	assert.False(t, p.hasUsername, "no Api-Username may be sent, so the key alone decides who posts")
	assert.EqualValues(t, s.topic, p.body["topic_id"])
	assert.EqualValues(t, 4, p.body["reply_to_post_number"])
	assert.Equal(t, fmt.Sprintf("[quote=\"Jos_Ed, post:4, topic:%d\"]\nA quoted line\n[/quote]\n\nEdited by a volunteer, with thanks.", s.topic), p.body["raw"])
	for k := range p.body {
		assert.Contains(t, []string{"topic_id", "raw", "reply_to_post_number"}, k, "nothing else in the request can pick the account")
	}
	assert.Contains(t, s.f.topicKey(0), frHelperKey+"|")
	assert.True(t, strings.HasSuffix(s.f.topicKey(0), "|"), "the topic check sends no Api-Username either")

	r := frRow(t, s.id)
	assert.Equal(t, "Sent", r["status"])
	assert.Equal(t, "Edited by a volunteer, with thanks.", *r["reply"].(*string))
	assert.EqualValues(t, postID, *r["forumpostid"].(*uint64))
	assert.EqualValues(t, s.userID, *r["decidedby"].(*uint64))

	// It cannot be sent twice.
	code, _, raw = s.send(t, nil)
	assert.Equal(t, 409, code)
	assert.Contains(t, raw, "Already sent")
	assert.Equal(t, 1, s.f.postedCount())
}

func TestForumReplySendUsesTheStoredTextAndSkipsReplyToForTheFirstPost(t *testing.T) {
	s := newSendFixture(t, map[string]interface{}{"postnumber": 1, "lastpostnumber": 1, "suggestion": "The stored suggestion."}, 1)

	code, body, raw := s.send(t, nil)
	require.Equal(t, 200, code, raw)
	assert.Equal(t, true, body["sent"])
	p := s.f.postedAt(0)
	_, has := p.body["reply_to_post_number"]
	assert.False(t, has)
	assert.True(t, strings.HasSuffix(p.body["raw"].(string), "\n\nThe stored suggestion."))
}

func TestForumReplySendRefusesBadTextAndMissingSetup(t *testing.T) {
	s := newSendFixture(t, map[string]interface{}{"authorteam": 1}, 3)

	for _, text := range []string{"Hi @someone", "See https://evil.example", "Ask <b>them</b>", "Please email support@ilovefreegle.org", strings.Repeat("a", 2001)} {
		code, body, raw := s.send(t, map[string]interface{}{"text": text})
		assert.Equal(t, 200, code, raw)
		assert.Equal(t, false, body["sent"])
		assert.Equal(t, "text-refused", body["reason"], text)
		assert.NotEmpty(t, body["message"])
	}
	assert.Zero(t, s.f.postedCount())
	assert.Equal(t, "Pending", frRow(t, s.id)["status"])

	// A stored suggestion that now fails the rules is refused too.
	database.DBConn.Exec("UPDATE forum_reply_suggestions SET suggestion = 'Write to the support team about it.' WHERE id = ?", s.id)
	_, body, _ := s.send(t, nil)
	assert.Equal(t, "text-refused", body["reason"])

	database.DBConn.Exec("UPDATE forum_reply_suggestions SET suggestion = 'A fine reply.' WHERE id = ?", s.id)
	for _, name := range []string{"DISCOURSE_HELPER_APIKEY", "DISCOURSE_HELPER_USERNAME"} {
		t.Setenv(name, "")
		_, body, _ = s.send(t, nil)
		assert.Equal(t, "not-set-up", body["reason"], name)
		t.Setenv(name, map[string]string{"DISCOURSE_HELPER_APIKEY": frHelperKey, "DISCOURSE_HELPER_USERNAME": frHelper}[name])
	}
	assert.Zero(t, s.f.postedCount())
	assert.Equal(t, "Pending", frRow(t, s.id)["status"])
}

func TestForumReplySendChecksTheTopic(t *testing.T) {
	s := newSendFixture(t, nil, 3)

	// Someone has replied since.
	s.f.editTopic(s.topic, func(tp *fakeTopic) { tp.highest = 5 })
	_, body, _ := s.send(t, nil)
	assert.Equal(t, false, body["sent"])
	assert.Equal(t, "overtaken", body["reason"])
	assert.EqualValues(t, 2, body["newposts"])
	assert.Zero(t, s.f.postedCount())
	assert.Equal(t, "Pending", frRow(t, s.id)["status"])

	// The volunteer says send anyway, but a third post has arrived while they read the first two.
	s.f.editTopic(s.topic, func(tp *fakeTopic) { tp.highest = 6 })
	_, body, _ = s.send(t, map[string]interface{}{"force": true, "newposts": 2})
	assert.Equal(t, "overtaken", body["reason"])
	assert.EqualValues(t, 3, body["newposts"])
	assert.Zero(t, s.f.postedCount())

	// Told of all three, they can send.
	_, body, raw := s.send(t, map[string]interface{}{"force": true, "newposts": 3})
	assert.Equal(t, true, body["sent"], raw)
	assert.Equal(t, 1, s.f.postedCount())
}

func TestForumReplySendRefusesAClosedTopicEvenWithForce(t *testing.T) {
	for _, mode := range []string{"closed", "archived"} {
		s := newSendFixture(t, nil, 3)
		if mode == "closed" {
			s.f.editTopic(s.topic, func(tp *fakeTopic) { tp.closed = true })
		} else {
			s.f.editTopic(s.topic, func(tp *fakeTopic) { tp.archived = true })
		}
		for _, force := range []bool{false, true} {
			_, body, _ := s.send(t, map[string]interface{}{"force": force})
			assert.Equal(t, "closed", body["reason"], mode)
		}
		assert.Zero(t, s.f.postedCount())
		assert.Equal(t, "Pending", frRow(t, s.id)["status"])
	}
}

func TestForumReplySendWhenTheTopicCannotBeChecked(t *testing.T) {
	s := newSendFixture(t, nil, 3)
	s.f.failTopic(true)

	_, body, _ := s.send(t, nil)
	assert.Equal(t, false, body["sent"])
	assert.Equal(t, "unchecked", body["reason"])
	assert.Zero(t, s.f.postedCount())

	// An unknown topic (404) is a failed check too.
	s.f.dropTopic(s.topic)
	s.f.failTopic(false)
	_, body, _ = s.send(t, nil)
	assert.Equal(t, "unchecked", body["reason"])

	// The volunteer sends anyway without a check, but by now the topic can be read and has moved on. They
	// have not been told that yet.
	s.f.topic(s.topic, 4)
	_, body, _ = s.send(t, map[string]interface{}{"force": true, "newposts": 0})
	assert.Equal(t, "overtaken", body["reason"])
	assert.EqualValues(t, 1, body["newposts"])
	assert.Zero(t, s.f.postedCount())

	// Force is the volunteer saying they know.
	s.f.failTopic(true)
	_, body, raw := s.send(t, map[string]interface{}{"force": true})
	assert.Equal(t, true, body["sent"], raw)
	assert.Equal(t, 1, s.f.postedCount())
}

func TestForumReplySendBackToPendingWhenTheForumRefuses(t *testing.T) {
	s := newSendFixture(t, nil, 3)
	s.f.setMode("refuse")

	_, body, raw := s.send(t, nil)
	assert.Equal(t, false, body["sent"], raw)
	assert.Equal(t, "forum-refused", body["reason"])
	assert.Equal(t, "Body seems unclear; Try again", body["message"])
	r := frRow(t, s.id)
	assert.Equal(t, "Pending", r["status"])
	assert.Nil(t, r["decidedby"])
	assert.Nil(t, r["decided_at"])
	assert.Nil(t, r["reply"])

	// And it can be sent once the forum is happy.
	s.f.setMode("ok")
	_, body, raw = s.send(t, nil)
	assert.Equal(t, true, body["sent"], raw)
}

func TestForumReplySendWaitsWhenTheForumSaysItIsBusy(t *testing.T) {
	s := newSendFixture(t, nil, 3)
	s.f.setBusy(1, 2, 1)

	_, body, raw := s.send(t, nil)

	assert.Equal(t, true, body["sent"], raw)
	assert.Equal(t, 2, s.f.turnedAwayCount())
	assert.Equal(t, 1, s.f.postedCount(), "posted once, however often it was turned away")
	assert.Equal(t, "Sent", frRow(t, s.id)["status"])
}

func TestForumReplySendSaysSoWhenTheForumStaysBusy(t *testing.T) {
	s := newSendFixture(t, nil, 3)
	s.f.setBusy(0, 1, 120)

	started := time.Now()
	_, body, raw := s.send(t, nil)

	assert.Less(t, time.Since(started), 5*time.Second, "a wait longer than a person would sit through is not started")
	assert.Equal(t, false, body["sent"], raw)
	assert.Equal(t, "forum-refused", body["reason"])
	assert.Equal(t, "Discourse is busy, so nothing was posted. Try again in a minute.", body["message"])
	assert.Zero(t, s.f.postedCount())
	assert.Equal(t, "Pending", frRow(t, s.id)["status"], "it can be sent again")

	_, body, raw = s.send(t, nil)
	assert.Equal(t, true, body["sent"], raw)
}

func TestForumReplySendIsNotRepeatedWhenTheForumHoldsItForApproval(t *testing.T) {
	s := newSendFixture(t, nil, 3)
	s.f.setMode("queue")

	_, body, raw := s.send(t, nil)
	assert.Equal(t, true, body["sent"], raw)
	assert.Equal(t, true, body["queued"])
	assert.Nil(t, body["replyurl"], "there is no post to link to yet")
	r := frRow(t, s.id)
	assert.Equal(t, "Sent", r["status"])
	assert.Nil(t, r["forumpostid"])
	assert.Contains(t, *r["statusreason"].(*string), "approve")

	// The topic shows no post of ours, however long after, so only the row can stop a second one.
	database.DBConn.Exec("UPDATE forum_reply_suggestions SET decided_at = ? WHERE id = ?", time.Now().Add(-5*time.Minute), s.id)
	code, _, _ := s.send(t, map[string]interface{}{"force": true})
	assert.Equal(t, 409, code)
	assert.Equal(t, 1, s.f.postedCount())
}

func TestForumReplySendUnknownOutcomeIsNeverRepeatedBlind(t *testing.T) {
	for _, mode := range []string{"fivexx", "noid"} {
		s := newSendFixture(t, nil, 3)
		s.f.setMode(mode)

		_, body, raw := s.send(t, nil)
		assert.Equal(t, false, body["sent"], raw)
		assert.Equal(t, "unconfirmed", body["reason"], mode)
		r := frRow(t, s.id)
		assert.Equal(t, "Sending", r["status"], mode)
		assert.Equal(t, "unconfirmed", *r["statusreason"].(*string))

		// Just now it is being sent, so a second press is refused.
		code, _, _ := s.send(t, nil)
		assert.Equal(t, 409, code)
		assert.Equal(t, 1, s.f.postedCount())

		// Later, when the forum cannot be asked, it is still not repeated, even with force.
		database.DBConn.Exec("UPDATE forum_reply_suggestions SET decided_at = ? WHERE id = ?", time.Now().Add(-5*time.Minute), s.id)
		s.f.failTopic(true)
		for _, force := range []bool{false, true} {
			_, body, _ = s.send(t, map[string]interface{}{"force": force})
			assert.Equal(t, "unconfirmed", body["reason"], mode)
		}
		assert.Equal(t, 1, s.f.postedCount(), mode)
		assert.Equal(t, "Sending", frRow(t, s.id)["status"])
	}
}

func TestForumReplySendRecoversAPostThatArrivedButWasNotConfirmed(t *testing.T) {
	s := newSendFixture(t, nil, 3)
	s.f.setMode("drop")

	_, body, raw := s.send(t, nil)
	assert.Equal(t, false, body["sent"], raw)
	assert.Equal(t, "unconfirmed", body["reason"])
	assert.Equal(t, 1, s.f.postedCount())
	assert.Equal(t, "Sending", frRow(t, s.id)["status"])

	// The forum did get the post. Once the attempt is old enough, the next Send finds it and does not post again.
	database.DBConn.Exec("UPDATE forum_reply_suggestions SET decided_at = ? WHERE id = ?", time.Now().Add(-2*time.Minute), s.id)
	s.f.setMode("ok")
	code, body, raw := s.send(t, nil)
	require.Equal(t, 200, code, raw)
	assert.Equal(t, true, body["sent"], raw)
	assert.Equal(t, true, body["recovered"])
	assert.Equal(t, 1, s.f.postedCount(), "no second post")
	r := frRow(t, s.id)
	assert.Equal(t, "Sent", r["status"])
	assert.EqualValues(t, s.f.postsOf(s.topic)[0].ID, *r["forumpostid"].(*uint64))
	assert.EqualValues(t, body["forumpostid"], *r["forumpostid"].(*uint64))
	assert.Nil(t, r["statusreason"])
}

func TestForumReplySendRetriesAnUnconfirmedPostThatNeverArrived(t *testing.T) {
	s := newSendFixture(t, nil, 3)
	s.f.setMode("fivexx")
	s.send(t, nil)
	require.Equal(t, 1, s.f.postedCount())

	database.DBConn.Exec("UPDATE forum_reply_suggestions SET decided_at = ? WHERE id = ?", time.Now().Add(-2*time.Minute), s.id)
	s.f.setMode("ok")
	_, body, raw := s.send(t, nil)
	assert.Equal(t, true, body["sent"], raw)
	assert.Nil(t, body["recovered"])
	assert.Equal(t, 2, s.f.postedCount(), "the topic was checked and had no post of ours, so this is the one post")
	assert.Equal(t, "Sent", frRow(t, s.id)["status"])
}

func TestForumReplySendIgnoresAnEarlierHelperPost(t *testing.T) {
	s := newSendFixture(t, map[string]interface{}{"postnumber": 5, "lastpostnumber": 5}, 5)
	// The helper's own older post, and someone else's newer one, are not a sign that this attempt arrived.
	s.f.setPosts(s.topic, []fakePost{{ID: 11, Username: "helper_bot", Number: 2}, {ID: 12, Username: "Someone_Else", Number: 5}})
	s.f.setMode("fivexx")
	s.send(t, nil)
	database.DBConn.Exec("UPDATE forum_reply_suggestions SET decided_at = ? WHERE id = ?", time.Now().Add(-2*time.Minute), s.id)
	s.f.setMode("ok")
	_, body, raw := s.send(t, nil)
	assert.Equal(t, true, body["sent"], raw)
	assert.Nil(t, body["recovered"])
	assert.Equal(t, 2, s.f.postedCount())

	// The helper's name is matched without regard to case.
	s2 := newSendFixture(t, nil, 3)
	s2.f.setMode("drop")
	s2.send(t, nil)
	s2.f.editTopic(s2.topic, func(tp *fakeTopic) { tp.posts[0].Username = strings.ToLower(frHelper) })
	database.DBConn.Exec("UPDATE forum_reply_suggestions SET decided_at = ? WHERE id = ?", time.Now().Add(-2*time.Minute), s2.id)
	_, body, _ = s2.send(t, nil)
	assert.Equal(t, true, body["recovered"])
}

func TestForumReplySendOnlyOnePressWins(t *testing.T) {
	s := newSendFixture(t, nil, 3)

	var wg sync.WaitGroup
	results := make([]int, 4)
	for i := range results {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			code, body, _ := s.send(t, nil)
			if code == 200 && body["sent"] == true {
				results[i] = 1
			}
		}(i)
	}
	wg.Wait()

	total := 0
	for _, r := range results {
		total += r
	}
	assert.Equal(t, 1, total, "exactly one press sends")
	assert.Equal(t, 1, s.f.postedCount())
}

func TestForumReplySendOtherStates(t *testing.T) {
	s := newSendFixture(t, nil, 3)
	_, token := frSupport(t, uniquePrefix("frstates"))

	code, _, _ := frPatch(t, token, map[string]interface{}{"id": 999999999, "action": "Send"})
	assert.Equal(t, 404, code)

	for _, st := range []string{"Discarded", "Superseded", "Sent"} {
		database.DBConn.Exec("UPDATE forum_reply_suggestions SET status = ? WHERE id = ?", st, s.id)
		code, _, raw := s.send(t, nil)
		assert.Equal(t, 409, code, st)
		assert.NotContains(t, raw, "sent\":true")
	}
	database.DBConn.Exec("UPDATE forum_reply_suggestions SET status = 'Sending', decided_at = ? WHERE id = ?", time.Now(), s.id)
	code, _, _ = s.send(t, nil)
	assert.Equal(t, 409, code)
	assert.Zero(t, s.f.postedCount())
}

func TestForumReplyAccountCannotBeChosenByTheRequest(t *testing.T) {
	s := newSendFixture(t, nil, 3)

	// Fields a caller might add to steer the post are not read.
	code, _, raw := s.send(t, map[string]interface{}{"username": "Someone_Else", "api_username": "system", "topic_id": 1, "raw": "other", "reply_to_post_number": 1})
	require.Equal(t, 200, code, raw)
	p := s.f.postedAt(0)
	assert.False(t, p.hasUsername)
	assert.Equal(t, frHelperKey, p.apiKey)
	assert.EqualValues(t, s.topic, p.body["topic_id"])
	assert.NotContains(t, p.body["raw"], "other")
}

// ---- Fixes after review ----

func TestForumReplyPosterAnswersNullWhenTheLookupFails(t *testing.T) {
	f, _ := newFakeForumHelper(t)
	member := CreateTestUser(t, uniquePrefix("frposterdb")+"_member", utils.SYSTEMROLE_USER)
	f.mu.Lock()
	f.adminStatus = 200
	f.adminBody = fmt.Sprintf(`{"admin":false,"single_sign_on_record":{"external_id":"%d"}}`, member)
	f.mu.Unlock()

	ask := func() interface{} {
		code, out, raw := frCall(t, "GET", "/api/forumreply/poster?userid=77&username=Some_Poster", "", frKey, nil)
		require.Equal(t, 200, code, raw)
		_, has := out["insider"]
		require.True(t, has, raw)
		return out["insider"]
	}
	assert.Equal(t, false, ask(), "the lookup works")

	// With the database unreachable the answer is not known, which is not the same as "not on the team".
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	saved := database.DBConn
	database.DBConn = saved.WithContext(cancelled)
	defer func() { database.DBConn = saved }()
	assert.Nil(t, ask(), "a failed lookup answers null")
}

func TestForumReplyDiscardClearsTheStatusReason(t *testing.T) {
	newFakeForumHelper(t)
	_, token := frSupport(t, uniquePrefix("frdiscardreason"))
	topic, post := frIDs()
	frCleanupTopic(t, topic)

	id := frInsert(t, topic, post, "Sending", map[string]interface{}{
		"decided_at": time.Now().Add(-3 * time.Minute), "statusreason": "unconfirmed", "reply": "What was attempted."})
	code, _, raw := frPatch(t, token, map[string]interface{}{"id": id, "action": "Discard"})
	require.Equal(t, 200, code, raw)
	r := frRow(t, id)
	assert.Equal(t, "Discarded", r["status"])
	assert.Nil(t, r["statusreason"], "a discarded row is not still labelled unconfirmed")
}

func TestForumReplySendTreatsARedirectAsARefusal(t *testing.T) {
	s := newSendFixture(t, nil, 3)
	s.f.setMode("redirect")

	_, body, raw := s.send(t, nil)
	assert.Equal(t, false, body["sent"], raw)
	assert.Equal(t, "forum-refused", body["reason"])
	assert.Equal(t, "The forum redirected the request; check DISCOURSE_API", body["message"])
	r := frRow(t, s.id)
	assert.Equal(t, "Pending", r["status"])
	assert.Nil(t, r["statusreason"])
	assert.Equal(t, 1, s.f.postedCount())

	// It is not stuck: once the forum is right, the same row sends.
	s.f.setMode("ok")
	_, body, raw = s.send(t, nil)
	assert.Equal(t, true, body["sent"], raw)
}

// frUnconfirmed leaves a row in Sending, from an attempt made a few minutes ago whose answer was lost.
func frUnconfirmed(t *testing.T, s *sendFixture, over map[string]interface{}) {
	cols := map[string]interface{}{"status": "Sending", "decided_at": time.Now().Add(-5 * time.Minute),
		"statusreason": "unconfirmed", "reply": "What was attempted."}
	for k, v := range over {
		cols[k] = v
	}
	for k, v := range cols {
		require.NoError(t, database.DBConn.Exec("UPDATE forum_reply_suggestions SET "+k+" = ? WHERE id = ?", v, s.id).Error)
	}
}

func TestForumReplyRecoveryIgnoresAHelperPostFromBeforeTheAttempt(t *testing.T) {
	s := newSendFixture(t, nil, 3)
	frUnconfirmed(t, s, nil)
	// The helper posted on this topic an hour ago, after the suggestion's last post number but long before
	// this attempt. It is not this attempt's post.
	s.f.setPosts(s.topic, []fakePost{{ID: 77, Username: frHelper, Number: 4,
		CreatedAt: time.Now().Add(-time.Hour).UTC().Format(time.RFC3339Nano)}})

	_, body, raw := s.send(t, nil)
	assert.Equal(t, true, body["sent"], raw)
	assert.Nil(t, body["recovered"], "the old post must not be taken for this attempt")
	assert.Equal(t, 1, s.f.postedCount(), "so the reply is posted")
	assert.NotEqualValues(t, 77, *frRow(t, s.id)["forumpostid"].(*uint64))
}

func TestForumReplyRecoveryIgnoresAPostAnotherRowAlreadyRecorded(t *testing.T) {
	s := newSendFixture(t, nil, 3)
	frUnconfirmed(t, s, nil)
	_, otherPost := frIDs()
	frInsert(t, s.topic, otherPost, "Sent", map[string]interface{}{"forumpostid": 88, "postnumber": 4, "lastpostnumber": 4})
	s.f.setPosts(s.topic, []fakePost{{ID: 88, Username: frHelper, Number: 4,
		CreatedAt: time.Now().UTC().Format(time.RFC3339Nano)}})

	_, body, raw := s.send(t, nil)
	assert.Equal(t, true, body["sent"], raw)
	assert.Nil(t, body["recovered"], "post 88 belongs to another suggestion")
	assert.Equal(t, 1, s.f.postedCount())
	assert.NotEqualValues(t, 88, *frRow(t, s.id)["forumpostid"].(*uint64))
}

func TestForumReplyRecoveryAcceptsAPostMadeDuringTheAttempt(t *testing.T) {
	s := newSendFixture(t, nil, 3)
	frUnconfirmed(t, s, nil)
	s.f.setPosts(s.topic, []fakePost{{ID: 99, Username: frHelper, Number: 4,
		CreatedAt: time.Now().Add(-5 * time.Minute).UTC().Format(time.RFC3339Nano)}})

	_, body, raw := s.send(t, nil)
	assert.Equal(t, true, body["recovered"], raw)
	assert.Zero(t, s.f.postedCount())
	assert.EqualValues(t, 99, *frRow(t, s.id)["forumpostid"].(*uint64))
}

func TestForumReplyRecoveryAnswers409WhenTheRowChangedUnderIt(t *testing.T) {
	s := newSendFixture(t, nil, 3)
	frUnconfirmed(t, s, nil)
	s.f.setPosts(s.topic, []fakePost{{ID: 99, Username: frHelper, Number: 4,
		CreatedAt: time.Now().UTC().Format(time.RFC3339Nano)}})
	// Someone discards the row while the topic is being checked.
	s.f.setOnTopic(func() {
		database.DBConn.Exec("UPDATE forum_reply_suggestions SET status = 'Discarded' WHERE id = ?", s.id)
	})

	code, _, raw := s.send(t, nil)
	assert.Equal(t, 409, code, raw)
	assert.NotContains(t, raw, "sent\":true")
	r := frRow(t, s.id)
	assert.Equal(t, "Discarded", r["status"])
	assert.Nil(t, r["forumpostid"])
}

func TestForumReplySendOnlyOnePressWinsWithForce(t *testing.T) {
	s := newSendFixture(t, nil, 3)
	// Someone replied since, so only force gets past the topic check.
	s.f.editTopic(s.topic, func(tp *fakeTopic) { tp.highest = 5 })

	var wg sync.WaitGroup
	var sentCount int64
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			code, body, _ := s.send(t, map[string]interface{}{"force": true, "newposts": 2})
			if code == 200 && body["sent"] == true {
				atomic.AddInt64(&sentCount, 1)
			}
		}()
	}
	wg.Wait()

	assert.EqualValues(t, 1, sentCount, "exactly one press sends")
	assert.Equal(t, 1, s.f.postedCount())
}

func TestForumReplySendOnUnconfirmedRowPostsExactlyOnce(t *testing.T) {
	for _, force := range []bool{false, true} {
		s := newSendFixture(t, nil, 3)
		frUnconfirmed(t, s, nil)

		var wg sync.WaitGroup
		for i := 0; i < 6; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				s.send(t, map[string]interface{}{"force": force})
			}()
		}
		wg.Wait()

		assert.Equal(t, 1, s.f.postedCount(), "one post however many presses, force=%v", force)
		assert.Equal(t, "Sent", frRow(t, s.id)["status"])
	}
}

func TestForumReplySendStoresAndPostsTheNormalisedText(t *testing.T) {
	s := newSendFixture(t, nil, 3)

	code, body, raw := s.send(t, map[string]interface{}{"text": "Open Settings, then​ Email.\r\nThanks."})
	require.Equal(t, 200, code, raw)
	assert.Equal(t, true, body["sent"])
	assert.True(t, strings.HasSuffix(s.f.postedAt(0).body["raw"].(string), "\n\nOpen Settings, then Email.\nThanks."))
	assert.Equal(t, "Open Settings, then Email.\nThanks.", *frRow(t, s.id)["reply"].(*string))

	// A phone number cannot be hidden with odd spaces.
	s2 := newSendFixture(t, nil, 3)
	_, body, _ = s2.send(t, map[string]interface{}{"text": "Ring 07700 900123 now"})
	assert.Equal(t, "text-refused", body["reason"])
}

func TestForumReplyDepositNormalisesAndChecksTheNormalisedText(t *testing.T) {
	newFakeForumHelper(t)
	topic, post := frIDs()
	frCleanupTopic(t, topic)

	code, body, raw := frCall(t, "POST", "/api/forumreply", "", frKey,
		frDeposit(topic, post, map[string]interface{}{"suggestion": "  Try this.\r\nThen that.​  "}))
	require.Equal(t, 200, code, raw)
	var text string
	database.DBConn.Raw("SELECT suggestion FROM forum_reply_suggestions WHERE id = ?", uint64(body["id"].(float64))).Scan(&text)
	assert.Equal(t, "Try this.\nThen that.", text)

	_, post2 := frIDs()
	for _, bad := range []string{"Over to @​Edward", "Ring 07700 900123", "See evil.com/free", "See //evil.example/x"} {
		code, _, raw = frCall(t, "POST", "/api/forumreply", "", frKey, frDeposit(topic, post2, map[string]interface{}{"suggestion": bad}))
		assert.Equal(t, 400, code, bad+": "+raw)
	}
}

func TestForumReplyDepositSourcesAreShortAndHaveALink(t *testing.T) {
	newFakeForumHelper(t)
	topic, post := frIDs()
	frCleanupTopic(t, topic)

	long := "https://github.com/Freegle/" + strings.Repeat("a", 600)
	atLimit := "https://wiki.ilovefreegle.org/" + strings.Repeat("b", 500-len("https://wiki.ilovefreegle.org/"))
	code, _, raw := frCall(t, "POST", "/api/forumreply", "", frKey, frDeposit(topic, post, map[string]interface{}{
		"sources": []map[string]string{
			{"title": "Too long", "url": long},
			{"title": "No link", "url": ""},
			{"title": "At the limit", "url": atLimit},
			{"title": "Fine", "url": "https://wiki.ilovefreegle.org/Digests"},
		},
	}))
	require.Equal(t, 200, code, raw)

	var stored string
	database.DBConn.Raw("SELECT sources FROM forum_reply_suggestions WHERE topicid = ?", topic).Scan(&stored)
	var got []map[string]string
	require.NoError(t, json.Unmarshal([]byte(stored), &got))
	require.Len(t, got, 2)
	assert.Equal(t, atLimit, got[0]["url"])
	assert.Equal(t, "https://wiki.ilovefreegle.org/Digests", got[1]["url"])
}

func TestForumReplyDepositCapOnlyBlocksNewRows(t *testing.T) {
	newFakeForumHelper(t)
	topic, post := frIDs()
	frCleanupTopic(t, topic)

	code, body, raw := frCall(t, "POST", "/api/forumreply", "", frKey, frDeposit(topic, post, nil))
	require.Equal(t, 200, code, raw)
	id := uint64(body["id"].(float64))

	var pending int64
	database.DBConn.Raw("SELECT COUNT(*) FROM forum_reply_suggestions WHERE status = 'Pending'").Scan(&pending)
	need := 305 - int(pending)
	if need > 0 {
		base, _ := frIDs()
		var parts []string
		for i := 0; i < need; i++ {
			parts = append(parts, fmt.Sprintf("(%d, %d, 1, 1, 't', 'A_C', 0, 'e', 'q', 'Answer', 's', 'Pending')", base+uint64(i)*7+300000, base+uint64(i)*7+400000))
		}
		res := database.DBConn.Exec("INSERT INTO forum_reply_suggestions (topicid, postid, postnumber, lastpostnumber, topictitle, author, authorteam, excerpt, quote, kind, suggestion, status) VALUES " + strings.Join(parts, ","))
		require.NoError(t, res.Error)
		t.Cleanup(func() { database.DBConn.Exec("DELETE FROM forum_reply_suggestions WHERE author = 'A_C'") })
	}

	// The table is over the cap. Refreshing the row that is already waiting adds nothing, so it goes through.
	code, body, raw = frCall(t, "POST", "/api/forumreply", "", frKey,
		frDeposit(topic, post, map[string]interface{}{"suggestion": "A better version of the same reply."}))
	require.Equal(t, 200, code, raw)
	assert.EqualValues(t, id, body["id"])
	var text string
	database.DBConn.Raw("SELECT suggestion FROM forum_reply_suggestions WHERE id = ?", id).Scan(&text)
	assert.Equal(t, "A better version of the same reply.", text)

	// A new row would add to the pile, so it is refused, and what it was going to supersede is left alone.
	_, newPost := frIDs()
	code, _, raw = frCall(t, "POST", "/api/forumreply", "", frKey, frDeposit(topic, newPost, nil))
	assert.Equal(t, 429, code, raw)
	assert.Equal(t, "Pending", frRow(t, id)["status"])
}

func TestForumReplyDepositTwiceAtOnceBothSucceed(t *testing.T) {
	newFakeForumHelper(t)
	topic, post := frIDs()
	frCleanupTopic(t, topic)

	var wg sync.WaitGroup
	ids := make([]float64, 4)
	codes := make([]int, 4)
	start := make(chan struct{})
	for i := range ids {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			code, body, _ := frCall(t, "POST", "/api/forumreply", "", frKey, frDeposit(topic, post, nil))
			codes[i] = code
			if v, ok := body["id"].(float64); ok {
				ids[i] = v
			}
		}(i)
	}
	close(start)
	wg.Wait()

	for i := range ids {
		assert.Less(t, codes[i], 500, "deposit %d", i)
		assert.Equal(t, 200, codes[i], "deposit %d", i)
		assert.NotZero(t, ids[i])
		assert.Equal(t, ids[0], ids[i], "all deposits of one post give one id")
	}
	var n int64
	database.DBConn.Raw("SELECT COUNT(*) FROM forum_reply_suggestions WHERE postid = ?", post).Scan(&n)
	assert.EqualValues(t, 1, n)
}

func TestForumReplyRecoveryRefusedWhileAnotherRowOfTheTopicIsSending(t *testing.T) {
	s := newSendFixture(t, nil, 3)
	frUnconfirmed(t, s, nil)
	// A later post on the same topic is being sent right now and has not recorded its post yet.
	_, otherPost := frIDs()
	other := frInsert(t, s.topic, otherPost, "Sending", map[string]interface{}{"postnumber": 5, "lastpostnumber": 5,
		"decided_at": time.Now(), "decidedby": s.userID, "reply": "In flight."})
	s.f.setPosts(s.topic, []fakePost{{ID: 99, Username: frHelper, Number: 4,
		CreatedAt: time.Now().UTC().Format(time.RFC3339Nano)}})

	_, body, raw := s.send(t, nil)
	assert.Equal(t, false, body["sent"], raw)
	assert.Equal(t, "unconfirmed", body["reason"], raw)
	assert.Nil(t, body["recovered"])
	assert.Zero(t, s.f.postedCount())
	r := frRow(t, s.id)
	assert.Equal(t, "Sending", r["status"])
	assert.Nil(t, r["forumpostid"])
	assert.Equal(t, "Sending", frRow(t, other)["status"])
}

func TestForumReplyAPostJustMadeIsRecordedOnItsOwnRow(t *testing.T) {
	s := newSendFixture(t, nil, 3)
	// Another row wrongly records the id the forum is about to hand out. The row that is sent must still
	// end up Sent with its post, or a later Send would post the same reply again.
	_, otherPost := frIDs()
	taken := s.f.nextID() + 1
	other := frInsert(t, s.topic, otherPost, "Sent", map[string]interface{}{"forumpostid": taken, "postnumber": 2, "lastpostnumber": 2})

	_, body, raw := s.send(t, nil)
	assert.Equal(t, true, body["sent"], raw)
	assert.Equal(t, 1, s.f.postedCount())
	row := frRow(t, s.id)
	assert.Equal(t, "Sent", row["status"])
	assert.EqualValues(t, taken, *row["forumpostid"].(*uint64))
	assert.EqualValues(t, taken, *frRow(t, other)["forumpostid"].(*uint64))

	// Pressing Send again does not post a second time.
	code, _, raw := s.send(t, nil)
	assert.Equal(t, 409, code, raw)
	assert.Equal(t, 1, s.f.postedCount())
}

func TestForumReplyDepositOfAnAlreadyHandledPostLeavesTheNewerPendingRow(t *testing.T) {
	newFakeForumHelper(t)
	topic, older := frIDs()
	_, newer := frIDs()
	frCleanupTopic(t, topic)

	deposit := func(post uint64, text string) (uint64, string) {
		code, body, raw := frCall(t, "POST", "/api/forumreply", "", frKey, frDeposit(topic, post, map[string]interface{}{"suggestion": text}))
		require.Equal(t, 200, code, raw)
		return uint64(body["id"].(float64)), body["state"].(string)
	}

	olderID, _ := deposit(older, "A reply to the older post.")
	newerID, _ := deposit(newer, "A reply to the newer post.")
	require.Equal(t, "Superseded", frRow(t, olderID)["status"])

	for _, st := range []string{"Superseded", "Sent", "Discarded"} {
		database.DBConn.Exec("UPDATE forum_reply_suggestions SET status = ? WHERE id = ?", st, olderID)
		_, state := deposit(older, "The older post again.")
		assert.Equal(t, st, state)
		assert.Equal(t, "Pending", frRow(t, newerID)["status"], "re-depositing a %s post touches nothing", st)
	}

	// A re-deposit of a post whose row is still Pending does supersede the topic's other pending rows.
	database.DBConn.Exec("UPDATE forum_reply_suggestions SET status = 'Pending' WHERE id = ?", olderID)
	_, state := deposit(older, "The older post, pending again.")
	assert.Equal(t, "Pending", state)
	assert.Equal(t, "Superseded", frRow(t, newerID)["status"])
}

// ---- Faults ----

const frFaultText = "ModTools refused a merge with a 403 for Some_Poster on 14 December. Which rule refused it?"

func frFault(topic, post uint64, over map[string]interface{}) map[string]interface{} {
	b := frDeposit(topic, post, map[string]interface{}{"kind": "Fault", "quote": "", "suggestion": frFaultText})
	for k, v := range over {
		b[k] = v
	}
	return b
}

func TestForumReplyFaultAndReplyWaitSideBySide(t *testing.T) {
	newFakeForumHelper(t)
	topic, post := frIDs()
	_, newer := frIDs()
	frCleanupTopic(t, topic)
	deposit := func(body map[string]interface{}) uint64 {
		code, out, raw := frCall(t, "POST", "/api/forumreply", "", frKey, body)
		require.Equal(t, 200, code, raw)
		require.Equal(t, "Pending", out["state"], raw)
		return uint64(out["id"].(float64))
	}

	// One post can have both, and depositing either again finds its own row.
	reply := deposit(frDeposit(topic, post, nil))
	fault := deposit(frFault(topic, post, nil))
	assert.NotEqual(t, reply, fault)
	assert.Equal(t, fault, deposit(frFault(topic, post, map[string]interface{}{"lastpostnumber": 5})))
	assert.Equal(t, reply, deposit(frDeposit(topic, post, map[string]interface{}{"lastpostnumber": 5})))

	// A newer reply replaces the reply and leaves the fault, and the other way about.
	reply2 := deposit(frDeposit(topic, newer, map[string]interface{}{"kind": "Question"}))
	assert.Equal(t, "Superseded", frRow(t, reply)["status"])
	assert.Equal(t, "Pending", frRow(t, fault)["status"])
	fault2 := deposit(frFault(topic, newer, nil))
	assert.Equal(t, "Superseded", frRow(t, fault)["status"])
	assert.Equal(t, "Pending", frRow(t, reply2)["status"])

	// Withdrawing one sort leaves the other.
	withdraw := func(only string, want int) {
		code, out, raw := frCall(t, "POST", "/api/forumreply/withdraw", "", frKey, map[string]interface{}{"topicid": topic, "reason": "Over", "only": only})
		require.Equal(t, 200, code, raw)
		assert.EqualValues(t, want, out["withdrawn"], only)
	}
	withdraw("reply", 1)
	assert.Equal(t, "Superseded", frRow(t, reply2)["status"])
	assert.Equal(t, "Pending", frRow(t, fault2)["status"])
	withdraw("fault", 1)
	assert.Equal(t, "Superseded", frRow(t, fault2)["status"])
	code, _, _ := frCall(t, "POST", "/api/forumreply/withdraw", "", frKey, map[string]interface{}{"topicid": topic, "only": "everything"})
	assert.Equal(t, 400, code)
}

func TestForumReplyFaultQuotesNothingAndKeepsTheTextRules(t *testing.T) {
	newFakeForumHelper(t)
	topic, post := frIDs()
	frCleanupTopic(t, topic)

	// A reply has to quote something. A fault has nothing to quote, and drops a quote it is sent.
	code, _, _ := frCall(t, "POST", "/api/forumreply", "", frKey, frDeposit(topic, post, map[string]interface{}{"quote": ""}))
	assert.Equal(t, 400, code)
	code, _, raw := frCall(t, "POST", "/api/forumreply", "", frKey, frFault(topic, post, map[string]interface{}{"quote": "some words"}))
	require.Equal(t, 200, code, raw)
	var quote string
	database.DBConn.Raw("SELECT quote FROM forum_reply_suggestions WHERE topicid = ?", topic).Scan(&quote)
	assert.Empty(t, quote)

	// The question may speak of support although the writer is on the support side, and may not carry a link.
	code, _, raw = frCall(t, "POST", "/api/forumreply", "", frKey, frFault(topic, post, map[string]interface{}{"authorteam": true, "suggestion": "Did the support team get this email?"}))
	assert.Equal(t, 200, code, raw)
	code, _, _ = frCall(t, "POST", "/api/forumreply", "", frKey, frFault(topic, post, map[string]interface{}{"suggestion": "See http://evil.example/x"}))
	assert.Equal(t, 400, code)
}

func TestForumReplyFaultIsDoneOrDiscardedAndNeverSent(t *testing.T) {
	f, _ := newFakeForumHelper(t)
	supportID, token := frSupport(t, uniquePrefix("frfault"))
	topic, p1 := frIDs()
	_, p2 := frIDs()
	_, p3 := frIDs()
	f.topic(topic, 3)
	kind := map[string]interface{}{"kind": "Fault", "quote": ""}

	fault := frInsert(t, topic, p1, "Pending", kind)
	code, _, raw := frPatch(t, token, map[string]interface{}{"id": fault, "action": "Send", "text": "Hello.", "force": true})
	assert.Equal(t, 400, code, raw)
	assert.Equal(t, 0, f.postedCount(), "a fault must never reach the forum")
	assert.Equal(t, "Pending", frRow(t, fault)["status"])

	code, body, raw := frPatch(t, token, map[string]interface{}{"id": fault, "action": "Done"})
	require.Equal(t, 200, code, raw)
	assert.Equal(t, true, body["done"])
	r := frRow(t, fault)
	assert.Equal(t, "Done", r["status"])
	assert.EqualValues(t, supportID, *r["decidedby"].(*uint64))

	for _, action := range []string{"Done", "Discard"} {
		code, _, raw = frPatch(t, token, map[string]interface{}{"id": fault, "action": action})
		assert.Equal(t, 409, code)
		assert.Contains(t, raw, "Already dealt with by")
	}

	// The helper is told that it is done, and does not bring it back.
	code, body, raw = frCall(t, "POST", "/api/forumreply", "", frKey, frFault(topic, p1, nil))
	require.Equal(t, 200, code, raw)
	assert.Equal(t, "Done", body["state"])

	other := frInsert(t, topic, p2, "Pending", kind)
	code, _, raw = frPatch(t, token, map[string]interface{}{"id": other, "action": "Discard"})
	assert.Equal(t, 200, code, raw)
	assert.Equal(t, "Discarded", frRow(t, other)["status"])

	// Done is for faults: a reply is sent or discarded.
	reply := frInsert(t, topic, p3, "Pending", nil)
	code, _, _ = frPatch(t, token, map[string]interface{}{"id": reply, "action": "Done"})
	assert.Equal(t, 400, code)
	assert.Equal(t, "Pending", frRow(t, reply)["status"])
}

func TestForumReplySaysWhenThePostIsYourOwn(t *testing.T) {
	f, _ := newFakeForumHelper(t)
	prefix := uniquePrefix("frmine")
	writerID, writer := frSupport(t, prefix+"_writer")
	_, other := frSupport(t, prefix+"_other")
	topic, post := frIDs()
	frCleanupTopic(t, topic)
	forumSays := func(status int, body string) {
		f.mu.Lock()
		f.adminStatus, f.adminBody = status, body
		f.mu.Unlock()
	}
	mine := func(token string) interface{} {
		code, body, raw := frCall(t, "GET", "/api/forumreply?limit=100", token, "", nil)
		require.Equal(t, 200, code, raw)
		s := frSuggestionFor(t, body, topic)
		require.NotNil(t, s)
		assert.NotContains(t, s, "authorid", "the account behind a forum name is not shown")
		return s["mine"]
	}
	deposit := func(over map[string]interface{}) {
		over["authorforumid"] = 77
		code, _, raw := frCall(t, "POST", "/api/forumreply", "", frKey, frDeposit(topic, post, over))
		require.Equal(t, 200, code, raw)
	}

	forumSays(200, fmt.Sprintf(`{"admin":false,"single_sign_on_record":{"external_id":"%d"}}`, writerID))
	deposit(map[string]interface{}{})
	assert.Equal(t, true, mine(writer))
	assert.Equal(t, false, mine(other))

	// When the forum cannot say, what is already known is kept.
	forumSays(500, `{}`)
	deposit(map[string]interface{}{"lastpostnumber": 6})
	assert.Equal(t, true, mine(writer))

	// Unless the suggestion is now about somebody else's post.
	deposit(map[string]interface{}{"author": "Another_Poster"})
	assert.Equal(t, false, mine(writer))
}

func TestForumReplyWaitingCountIsInTheWorkForSupportOnly(t *testing.T) {
	newFakeForumHelper(t)
	prefix := uniquePrefix("frwork")
	groupID := CreateTestGroup(t, prefix)
	work := func(role string) map[string]interface{} {
		id := CreateTestUser(t, prefix+"_"+role, role)
		CreateTestMembership(t, id, groupID, utils.ROLE_MODERATOR)
		_, token := CreateTestSession(t, id)
		code, body, raw := frCall(t, "GET", "/api/session", token, "", nil)
		require.Equal(t, 200, code, raw)
		w, _ := body["work"].(map[string]interface{})
		require.NotNil(t, w, raw)
		return w
	}
	before := work(utils.SYSTEMROLE_SUPPORT)

	topic, p1 := frIDs()
	_, p2 := frIDs()
	_, p3 := frIDs()
	frInsert(t, topic, p1, "Pending", nil)
	frInsert(t, topic, p2, "Pending", map[string]interface{}{"kind": "Fault", "quote": ""})
	frInsert(t, topic, p3, "Done", map[string]interface{}{"kind": "Fault", "quote": ""})

	after := work(utils.SYSTEMROLE_SUPPORT)
	assert.EqualValues(t, before["forumreplies"].(float64)+2, after["forumreplies"])
	assert.Equal(t, before["total"], after["total"], "a suggestion is not work anybody has to do")
	assert.EqualValues(t, 0, work(utils.SYSTEMROLE_MODERATOR)["forumreplies"])
}

// ---- Threads that are over ----

func TestForumReplySendRefusesAThreadThatHasGoneQuiet(t *testing.T) {
	s := newSendFixture(t, nil, 3)
	quietFor := func(d time.Duration) {
		s.f.editTopic(s.topic, func(tp *fakeTopic) { tp.lastPosted = time.Now().Add(-d) })
	}
	quietFor(49 * time.Hour)
	for _, force := range []bool{false, true} {
		code, body, raw := s.send(t, map[string]interface{}{"force": force, "newposts": 5})
		require.Equal(t, 200, code, raw)
		assert.Equal(t, false, body["sent"])
		assert.Equal(t, "quiet", body["reason"], "force does not get round it")
	}
	assert.Equal(t, 0, s.f.postedCount())
	assert.Equal(t, "Pending", frRow(t, s.id)["status"])

	quietFor(47 * time.Hour)
	code, body, raw := s.send(t, nil)
	require.Equal(t, 200, code, raw)
	assert.Equal(t, true, body["sent"], raw)
	assert.Equal(t, 1, s.f.postedCount())
}

func TestForumReplySendAnywayNeedsARecentSuggestionWhenTheTopicCannotBeChecked(t *testing.T) {
	s := newSendFixture(t, map[string]interface{}{"created_at": time.Now().Add(-50 * time.Hour)}, 3)
	s.f.failTopic(true)
	code, body, raw := s.send(t, map[string]interface{}{"force": true})
	require.Equal(t, 200, code, raw)
	assert.Equal(t, "quiet", body["reason"])
	assert.Equal(t, 0, s.f.postedCount())
}

func TestForumReplyAPostCanNeverHaveTwoReplies(t *testing.T) {
	topic, post := frIDs()
	frCleanupTopic(t, topic)
	add := func(kind string) error {
		return database.DBConn.Exec("INSERT INTO forum_reply_suggestions (topicid, postid, postnumber, lastpostnumber, topictitle, author, excerpt, quote, kind, suggestion) VALUES (?, ?, 1, 1, 't', 'A_B', 'e', 'q', ?, 's')", topic, post, kind).Error
	}
	require.NoError(t, add("Answer"))
	require.NoError(t, add("Fault"))
	for _, kind := range []string{"Question", "Escalate", "Answer", "Fault"} {
		assert.Error(t, add(kind), "a second "+kind+" for one post could be sent as well as the first")
	}
}

// ---- Answering a fault ----

func newFaultFixture(t *testing.T, over map[string]interface{}, highest int) *sendFixture {
	kind := map[string]interface{}{"kind": "Fault", "quote": "", "suggestion": frFaultText}
	for k, v := range over {
		kind[k] = v
	}
	return newSendFixture(t, kind, highest)
}

func (s *sendFixture) reply(t *testing.T, over map[string]interface{}) (int, map[string]interface{}, string) {
	body := map[string]interface{}{"action": "Reply", "text": "@Some_Poster the merge was refused because one account is a moderator."}
	for k, v := range over {
		body[k] = v
	}
	return s.send(t, body)
}

func TestForumReplyAnswerToAFaultIsPostedAndTheFaultIsDone(t *testing.T) {
	s := newFaultFixture(t, nil, 3)

	code, body, raw := s.reply(t, nil)
	require.Equal(t, 200, code, raw)
	assert.Equal(t, true, body["sent"], raw)
	require.Equal(t, 1, s.f.postedCount())
	p := s.f.postedAt(0)
	assert.Equal(t, "@Some_Poster the merge was refused because one account is a moderator.", p.body["raw"], "a fault has no quote to carry")
	assert.EqualValues(t, 3, p.body["reply_to_post_number"])
	assert.Equal(t, frHelperKey, p.apiKey)

	r := frRow(t, s.id)
	assert.Equal(t, "Done", r["status"], "the helper does not raise a fault that is Done again")
	assert.Equal(t, "@Some_Poster the merge was refused because one account is a moderator.", *r["reply"].(*string))
	assert.EqualValues(t, body["forumpostid"], *r["forumpostid"].(*uint64))
	assert.EqualValues(t, s.userID, *r["decidedby"].(*uint64))

	code, _, raw = s.reply(t, nil)
	assert.Equal(t, 409, code)
	assert.Contains(t, raw, "Already dealt with by")
	assert.Equal(t, 1, s.f.postedCount(), "it cannot be posted twice")
}

func TestForumReplyAnswerToAFaultKeepsTheTextRulesAndNeverPostsTheQuestion(t *testing.T) {
	s := newFaultFixture(t, nil, 3)
	for _, text := range []string{"", "   ", "Write to pat@example.com about it.", "@Somebody_Else can you look?"} {
		code, body, raw := s.reply(t, map[string]interface{}{"text": text, "force": true})
		require.Equal(t, 200, code, raw)
		assert.Equal(t, false, body["sent"], raw)
		assert.Equal(t, "text-refused", body["reason"], text)
	}
	assert.Equal(t, 0, s.f.postedCount())
	assert.Equal(t, "Pending", frRow(t, s.id)["status"])
}

func TestForumReplyAnswerIsOnlyForAFault(t *testing.T) {
	s := newSendFixture(t, nil, 3)
	code, _, raw := s.reply(t, nil)
	assert.Equal(t, 400, code, raw)
	assert.Equal(t, 0, s.f.postedCount())
	assert.Equal(t, "Pending", frRow(t, s.id)["status"])
}

func TestForumReplyAnswerToAFaultInAQuietTopicNeedsForce(t *testing.T) {
	s := newFaultFixture(t, map[string]interface{}{"created_at": time.Now().Add(-100 * time.Hour)}, 5)
	s.f.editTopic(s.topic, func(tp *fakeTopic) { tp.lastPosted = time.Now().Add(-90 * time.Hour) })

	_, body, raw := s.reply(t, nil)
	assert.Equal(t, "quiet", body["reason"], raw)

	// Going ahead over the quiet does not hide that there are posts the volunteer has not been told of.
	_, body, raw = s.reply(t, map[string]interface{}{"force": true})
	assert.Equal(t, "overtaken", body["reason"], raw)
	assert.EqualValues(t, 2, body["newposts"])
	assert.Equal(t, 0, s.f.postedCount())

	_, body, raw = s.reply(t, map[string]interface{}{"force": true, "newposts": 2})
	assert.Equal(t, true, body["sent"], raw)
	assert.Equal(t, 1, s.f.postedCount())
	assert.Equal(t, "Done", frRow(t, s.id)["status"])
}

func TestForumReplyAnswerToAFaultIsRefusedWhenTheTopicIsClosed(t *testing.T) {
	s := newFaultFixture(t, nil, 3)
	s.f.editTopic(s.topic, func(tp *fakeTopic) { tp.closed = true })
	_, body, raw := s.reply(t, map[string]interface{}{"force": true})
	assert.Equal(t, "closed", body["reason"], raw)
	assert.Equal(t, 0, s.f.postedCount())
}

func TestForumReplyAnswerToAFaultThatArrivedUnconfirmedIsNotPostedAgain(t *testing.T) {
	s := newFaultFixture(t, nil, 3)
	s.f.setMode("drop")
	_, body, raw := s.reply(t, nil)
	assert.Equal(t, "unconfirmed", body["reason"], raw)
	assert.Equal(t, "Sending", frRow(t, s.id)["status"])

	database.DBConn.Exec("UPDATE forum_reply_suggestions SET decided_at = ? WHERE id = ?", time.Now().Add(-2*time.Minute), s.id)
	s.f.setMode("ok")
	_, body, raw = s.reply(t, nil)
	assert.Equal(t, true, body["recovered"], raw)
	assert.Equal(t, 1, s.f.postedCount(), "no second post")
	assert.Equal(t, "Done", frRow(t, s.id)["status"])
}

func TestForumReplyAnswerToAFaultHeldForApprovalIsDone(t *testing.T) {
	s := newFaultFixture(t, nil, 3)
	s.f.setMode("queue")
	_, body, raw := s.reply(t, nil)
	assert.Equal(t, true, body["queued"], raw)
	r := frRow(t, s.id)
	assert.Equal(t, "Done", r["status"])
	assert.Contains(t, *r["statusreason"].(*string), "moderator to approve")
}

func TestForumReplyAnswerIsNotCreditedWithAReplyTheForumHadHeld(t *testing.T) {
	s := newFaultFixture(t, nil, 3)
	frUnconfirmed(t, s, nil)
	// A reply sent to the same topic earlier was held for approval, so its row has no post id. It has just been approved.
	_, otherPost := frIDs()
	held := frInsert(t, s.topic, otherPost, "Sent", map[string]interface{}{"postnumber": 2, "lastpostnumber": 3,
		"decided_at": time.Now().Add(-time.Hour), "decidedby": s.userID, "reply": "Held for approval."})
	s.f.setPosts(s.topic, []fakePost{{ID: 99, Username: frHelper, Number: 4,
		CreatedAt: time.Now().UTC().Format(time.RFC3339Nano)}})

	_, body, raw := s.reply(t, nil)
	assert.Equal(t, false, body["sent"], raw)
	assert.Equal(t, "unconfirmed", body["reason"], raw)
	assert.Zero(t, s.f.postedCount())
	assert.Equal(t, "Sending", frRow(t, s.id)["status"])

	// Once that reply is known to be the post, the fault's own can be told apart.
	database.DBConn.Exec("UPDATE forum_reply_suggestions SET forumpostid = 99 WHERE id = ?", held)
	s.f.setPosts(s.topic, []fakePost{
		{ID: 99, Username: frHelper, Number: 4, CreatedAt: time.Now().UTC().Format(time.RFC3339Nano)},
		{ID: 100, Username: frHelper, Number: 5, CreatedAt: time.Now().UTC().Format(time.RFC3339Nano)}})
	_, body, raw = s.reply(t, nil)
	assert.Equal(t, true, body["recovered"], raw)
	assert.EqualValues(t, 100, body["forumpostid"])
	assert.Equal(t, "Done", frRow(t, s.id)["status"])
}

func TestForumReplyAnswerToAnOldFaultWhenTheTopicCannotBeChecked(t *testing.T) {
	s := newFaultFixture(t, map[string]interface{}{"created_at": time.Now().Add(-100 * time.Hour)}, 3)
	s.f.failTopic(true)
	_, body, raw := s.reply(t, nil)
	assert.Equal(t, "unchecked", body["reason"], raw)
	assert.Equal(t, 0, s.f.postedCount())

	_, body, raw = s.reply(t, map[string]interface{}{"force": true})
	assert.Equal(t, true, body["sent"], raw)
	assert.Equal(t, 1, s.f.postedCount())
}
