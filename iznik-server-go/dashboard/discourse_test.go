package dashboard

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
)

// A stand-in forum: three open categories (one a child of an open one), one restricted category and
// an open-looking child of it.
func discourseStub(t *testing.T, siteCalls *int) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/site.json":
			*siteCalls++
			w.Write([]byte(`{"categories":[
				{"id":1,"read_restricted":false},
				{"id":2,"read_restricted":false,"parent_category_id":1},
				{"id":3,"read_restricted":true},
				{"id":4,"read_restricted":false,"parent_category_id":3}
			]}`))
		case "/posts.json":
			post := func(id int, cat int, postType int) map[string]interface{} {
				return map[string]interface{}{
					"id": id, "category_id": cat, "post_type": postType, "name": "Volunteer", "username": "volunteer",
					"avatar_template": "/a/{size}.png", "updated_at": "2026-12-30T10:00:00Z", "created_at": "2026-12-30T10:00:00Z",
					"topic_id": 100 + id, "topic_slug": "a-topic", "topic_title": "A topic", "post_number": 2,
					"raw": "Some words", "cooked": "<p>Some words</p>", "user_id": 77, "email": "someone@example.com",
				}
			}
			body, _ := json.Marshal(map[string]interface{}{"latest_posts": []interface{}{
				post(1, 1, 1), post(2, 3, 1), post(3, 4, 1), post(4, 2, 4), post(5, 9, 1),
				post(6, 2, 1), post(7, 1, 1), post(8, 1, 1), post(9, 1, 1), post(10, 1, 1),
			}})
			w.Write(body)
		default:
			w.WriteHeader(404)
		}
	}))
}

func TestDiscourseTopicsLeavesOutRestrictedPostsAndWhispers(t *testing.T) {
	siteCalls := 0
	srv := discourseStub(t, &siteCalls)
	defer srv.Close()
	t.Setenv("DISCOURSE_API", srv.URL)
	t.Setenv("DISCOURSE_APIKEY", "test-key")
	resetDiscourseCategories()

	out, ok := getDiscourseTopics().(string)
	assert.True(t, ok)

	var got struct {
		LatestPosts []map[string]interface{} `json:"latest_posts"`
	}
	assert.NoError(t, json.Unmarshal([]byte(out), &got))

	var ids []int
	for _, p := range got.LatestPosts {
		ids = append(ids, int(p["id"].(float64)))
		_, hasEmail := p["email"]
		assert.False(t, hasEmail, "only the fields the widget shows")
		_, hasUserID := p["user_id"]
		assert.False(t, hasUserID)
		assert.Equal(t, "A topic", p["topic_title"])
		assert.Equal(t, "/a/{size}.png", p["avatar_template"])
	}
	// 2 and 3 are in a restricted category or under one, 4 is a whisper, 5 is in a category the forum
	// did not list. Five are shown.
	assert.Equal(t, []int{1, 6, 7, 8, 9}, ids)

	// The list of categories is kept, so the forum is not asked for it on every refresh.
	getDiscourseTopics()
	assert.Equal(t, 1, siteCalls)
}

func TestDiscourseTopicsShowsNothingWithoutCategories(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/posts.json" {
			w.Write([]byte(`{"latest_posts":[{"id":1,"category_id":1,"post_type":1}]}`))
			return
		}
		w.WriteHeader(500)
	}))
	defer srv.Close()
	t.Setenv("DISCOURSE_API", srv.URL)
	t.Setenv("DISCOURSE_APIKEY", "test-key")
	resetDiscourseCategories()

	out, _ := getDiscourseTopics().(string)
	var got struct {
		LatestPosts []map[string]interface{} `json:"latest_posts"`
	}
	json.Unmarshal([]byte(out), &got)
	assert.Empty(t, got.LatestPosts)
}
