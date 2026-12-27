// Package forumreply stores the replies the forum helper suggests for posts on the Freegle forum, shows
// them to the support team in ModTools, and posts one to the forum when a volunteer presses Send.
//
// The forum helper (the discourse-frontline service) holds no Freegle data and cannot post to the
// forum. It deposits a suggestion here with a shared key (FORUM_HELPER_KEY); a Support or Admin
// volunteer reads it, may edit it, and sends or discards it. Send checks the text again, checks
// that the topic has not moved on, and posts as the helper's own forum account. Rows are not kept
// for more than 31 days: the batch command discourse:purge-suggestions removes them.
//
// A suggestion of kind Fault is not a reply. Its text is a question for the AI Support Helper about a fault
// somebody reported on the forum. It is never posted: a volunteer looks into it and marks it Done, discards
// it, or posts an answer in their own words with the action Reply, which also marks it Done. A topic may have
// one reply and one fault waiting, and neither replaces the other.
//
// A reply is posted at most once. A post whose outcome is unknown (the connection dropped, the forum
// answered 5xx) leaves the row in Sending with the reason "unconfirmed", and it is not tried again
// until the topic has been checked for the helper's own post.
package forumreply

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"math/rand"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/freegle/iznik-server-go/auth"
	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/utils"
	"github.com/go-sql-driver/mysql"
	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/plugin/dbresolver"
)

const (
	// unconfirmedAfter is how long a row may sit in Sending before it counts as unconfirmed.
	unconfirmedAfter = 60 * time.Second

	// maxPending is the most Pending rows a deposit allows.
	maxPending = 300

	maxHeartbeatBytes = 2000

	// maxQuiet is how long a thread may have been quiet and still be sent a reply. The helper takes a reply
	// back after the same time; this holds when the helper is not running to do it.
	maxQuiet = 48 * time.Hour

	// maxSourceURLBytes is the longest source link kept. The service sends nothing longer.
	maxSourceURLBytes = 500

	heartbeatKey = "forum_helper_status"

	supersededReason = "Replaced by a newer suggestion"

	// kindFault is the kind of a row that is a fault to look into and not a reply.
	kindFault = "Fault"

	// queuedReason is on a Sent row whose reply the forum is holding for approval, so it has no post id.
	queuedReason = "The forum is holding it for a moderator to approve"

	// busyMessage is what the volunteer is told when the forum has had too many requests for longer than Send waits.
	busyMessage = "Discourse is busy, so nothing was posted. Try again in a minute."

	// How long Send waits, in all, for a busy forum: for the check of the topic, inside topicCheckTimeout, and
	// for the post. With the timeouts it comes to less than the 50 seconds HAProxy gives a request.
	topicBusyWait = 8 * time.Second
	postBusyWait  = 12 * time.Second
)

// The forum clients have timeouts, and do not follow redirects, so that a key is never sent
// anywhere but the forum host.
var (
	forumClient = &http.Client{
		Timeout: 20 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	topicCheckTimeout = 12 * time.Second
	posterTimeout     = 10 * time.Second
)

var authorRe = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,60}$`)

// Suggestion is one row of forum_reply_suggestions.
type Suggestion struct {
	ID             uint64     `json:"id" gorm:"primaryKey"`
	Topicid        uint64     `json:"topicid"`
	Postid         uint64     `json:"postid"`
	Postnumber     uint64     `json:"postnumber"`
	Lastpostnumber uint64     `json:"lastpostnumber"`
	Topictitle     string     `json:"topictitle"`
	Category       *string    `json:"category"`
	Author         string     `json:"author"`
	Authorteam     bool       `json:"authorteam"`
	Authorid       *uint64    `json:"-"`
	Excerpt        string     `json:"excerpt"`
	Quote          string     `json:"quote"`
	Kind           string     `json:"kind"`
	Suggestion     string     `json:"suggestion"`
	Notes          *string    `json:"notes"`
	Sources        *string    `json:"-"`
	Warnings       *string    `json:"-"`
	Status         string     `json:"status"`
	Statusreason   *string    `json:"statusreason"`
	Reply          *string    `json:"reply"`
	Decidedby      *uint64    `json:"decidedby"`
	DecidedAt      *time.Time `json:"decided_at" gorm:"column:decided_at"`
	Forumpostid    *uint64    `json:"forumpostid"`
	CreatedAt      time.Time  `json:"created_at" gorm:"column:created_at"`
	UpdatedAt      time.Time  `json:"-" gorm:"column:updated_at"`
}

func (Suggestion) TableName() string {
	return "forum_reply_suggestions"
}

// Source is a page the suggestion drew on.
type Source struct {
	Title string `json:"title"`
	URL   string `json:"url"`
}

// ListedSuggestion is a suggestion as the ModTools tab shows it. Mine is true when the post is by the
// volunteer who is looking.
type ListedSuggestion struct {
	ID             uint64     `json:"id"`
	Topicid        uint64     `json:"topicid"`
	Postid         uint64     `json:"postid"`
	Postnumber     uint64     `json:"postnumber"`
	Lastpostnumber uint64     `json:"lastpostnumber"`
	Topictitle     string     `json:"topictitle"`
	Category       *string    `json:"category"`
	Author         string     `json:"author"`
	Authorteam     bool       `json:"authorteam"`
	Mine           bool       `json:"mine"`
	Excerpt        string     `json:"excerpt"`
	Quote          string     `json:"quote"`
	Kind           string     `json:"kind"`
	Suggestion     string     `json:"suggestion"`
	Notes          *string    `json:"notes"`
	Sources        []Source   `json:"sources"`
	Warnings       []string   `json:"warnings"`
	Status         string     `json:"status"`
	Statusreason   *string    `json:"statusreason"`
	Reply          *string    `json:"reply"`
	Decidedby      *uint64    `json:"decidedby"`
	Decidedname    *string    `json:"decidedname"`
	DecidedAt      *time.Time `json:"decided_at"`
	Forumpostid    *uint64    `json:"forumpostid"`
	CreatedAt      time.Time  `json:"created_at"`
	URL            string     `json:"url"`
	Replyurl       *string    `json:"replyurl"`
	Unconfirmed    bool       `json:"unconfirmed"`
}

// ListResponse is what GET /forumreply returns.
type ListResponse struct {
	Ret         int                `json:"ret"`
	Status      string             `json:"status"`
	Suggestions []ListedSuggestion `json:"suggestions"`
	Pending     int64              `json:"pending"`
	Cansend     bool               `json:"cansend"`
	Forum       string             `json:"forum"`
	Helper      json.RawMessage    `json:"helper"`
}

// DecideRequest is the body of PATCH /forumreply. Force sends although the topic could not be checked, or
// although there are Newposts posts since the suggestion was written: the number the volunteer was told
// before they pressed Send anyway. More than that and they are told again. Action is Send for a suggested
// reply, Reply to answer a fault with Text, or Discard or Done.
type DecideRequest struct {
	ID       uint64 `json:"id"`
	Action   string `json:"action"`
	Text     string `json:"text"`
	Force    bool   `json:"force"`
	Newposts uint64 `json:"newposts"`
}

// DepositRequest is the body of POST /forumreply. Authorforumid is the writer's user id on the forum. People
// are the forum names of those who have posted in the topic, whom the suggestion may tag as well as Author.
type DepositRequest struct {
	Topicid        int64    `json:"topicid"`
	Postid         int64    `json:"postid"`
	Postnumber     int64    `json:"postnumber"`
	Lastpostnumber int64    `json:"lastpostnumber"`
	Topictitle     string   `json:"topictitle"`
	Category       string   `json:"category"`
	Author         string   `json:"author"`
	Authorteam     bool     `json:"authorteam"`
	Authorforumid  uint64   `json:"authorforumid"`
	Excerpt        string   `json:"excerpt"`
	Quote          string   `json:"quote"`
	Kind           string   `json:"kind"`
	Suggestion     string   `json:"suggestion"`
	People         []string `json:"people"`
	Notes          string   `json:"notes"`
	Sources        []Source `json:"sources"`
	Warnings       []string `json:"warnings"`
}

// WithdrawRequest is the body of POST /forumreply/withdraw. Only is "reply" or "fault" to withdraw one
// sort and leave the other; empty withdraws both.
type WithdrawRequest struct {
	Topicid int64  `json:"topicid"`
	Reason  string `json:"reason"`
	Only    string `json:"only"`
}

// ---- environment, read at call time ----

// askForum makes a request to the forum and makes it again while the forum answers 429, which means it has had too
// many requests and did nothing with this one. The forum says how long to wait. All our keys share one
// allowance, so a request can be turned away because of what something else is doing. build makes a fresh
// request each time. When the wait asked for is longer than what is left of maxWait, the 429 is returned.
func askForum(maxWait time.Duration, build func() (*http.Request, error)) (*http.Response, error) {
	deadline := time.Now().Add(maxWait)
	for {
		req, err := build()
		if err != nil {
			return nil, err
		}
		resp, err := forumClient.Do(req)
		if err != nil || resp.StatusCode != http.StatusTooManyRequests {
			return resp, err
		}
		pause := askedToWait(resp)
		if time.Now().Add(pause).After(deadline) {
			return resp, nil
		}
		resp.Body.Close()
		time.Sleep(pause)
	}
}

// askedToWait reads how long a 429 says to wait: from the header, or from the body, where the forum often
// gives it instead. At least a second.
func askedToWait(resp *http.Response) time.Duration {
	// A whole number of seconds, or a date, which is not read and leaves the body to say.
	header, _ := strconv.Atoi(resp.Header.Get("Retry-After"))
	seconds := float64(header)
	if seconds <= 0 {
		var body struct {
			Extras struct {
				WaitSeconds float64 `json:"wait_seconds"`
			} `json:"extras"`
		}
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		_ = json.Unmarshal(raw, &body)
		seconds = body.Extras.WaitSeconds
	}
	return time.Duration(math.Min(math.Max(seconds, 1), 3600) * float64(time.Second))
}

func forumBase() string {
	if b := strings.TrimRight(os.Getenv("DISCOURSE_API"), "/"); b != "" {
		return b
	}
	return "https://" + DefaultForumHost
}

func forumHost() string {
	if u, err := url.Parse(forumBase()); err == nil && u.Hostname() != "" {
		return strings.ToLower(u.Hostname())
	}
	return DefaultForumHost
}

func supportAddr() string {
	if a := strings.TrimSpace(os.Getenv("FREEGLE_SUPPORT_ADDR")); a != "" {
		return a
	}
	return DefaultSupportAddr
}

func helperTeams() []string {
	list := os.Getenv("FORUM_HELPER_TEAMS")
	if strings.TrimSpace(list) == "" {
		list = "Support,Geeks"
	}
	var out []string
	for _, n := range strings.Split(list, ",") {
		if n = strings.TrimSpace(n); n != "" {
			out = append(out, n)
		}
	}
	return out
}

// canSend is true when the forum and the helper account are all set up. Without them the tab is copy-only.
func canSend() bool {
	return os.Getenv("DISCOURSE_API") != "" && os.Getenv("DISCOURSE_HELPER_APIKEY") != "" &&
		os.Getenv("DISCOURSE_HELPER_USERNAME") != ""
}

// ---- gates ----

func requireSupport(c *fiber.Ctx) (uint64, error) {
	myid := auth.WhoAmI(c)
	if myid == 0 {
		return 0, fiber.NewError(fiber.StatusUnauthorized, "Not logged in")
	}
	if !auth.IsAdminOrSupport(myid) {
		return 0, fiber.NewError(fiber.StatusForbidden, "Support or admin required")
	}
	return myid, nil
}

// requireKey admits only the forum helper service. An unset FORUM_HELPER_KEY admits nobody.
func requireKey(c *fiber.Ctx) error {
	want := os.Getenv("FORUM_HELPER_KEY")
	got := c.Get("X-Forum-Helper-Key")
	if want == "" || got == "" || subtle.ConstantTimeCompare([]byte(got), []byte(want)) != 1 {
		return fiber.NewError(fiber.StatusUnauthorized, "Invalid key")
	}
	return nil
}

func ok(extra fiber.Map) fiber.Map {
	m := fiber.Map{"ret": 0, "status": "Success"}
	for k, v := range extra {
		m[k] = v
	}
	return m
}

// ---- helpers ----

func nullable(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func nameOf(alias string) string {
	return strings.ReplaceAll("COALESCE(NULLIF(%s.fullname, ''), NULLIF(TRIM(CONCAT(COALESCE(%s.firstname, ''), ' ', COALESCE(%s.lastname, ''))), ''), '')", "%s", alias)
}

func replyURL(postid uint64) string {
	return forumBase() + "/p/" + strconv.FormatUint(postid, 10)
}

func isUnconfirmed(s *Suggestion, now time.Time) bool {
	return s.Status == "Sending" && s.DecidedAt != nil && s.DecidedAt.Before(now.Add(-unconfirmedAfter))
}

// sameSort limits a query to faults, or to replies of every kind.
func sameSort(q *gorm.DB, fault bool) *gorm.DB {
	if fault {
		return q.Where("kind = ?", kindFault)
	}
	return q.Where("kind <> ?", kindFault)
}

func writeDB() *gorm.DB {
	return database.DBConn.Clauses(dbresolver.Write)
}

// loadRow reads one row from the primary, since it may have been written a moment ago.
func loadRow(id uint64) (*Suggestion, bool, error) {
	var rows []Suggestion
	if err := writeDB().Where("id = ?", id).Limit(1).Find(&rows).Error; err != nil {
		return nil, false, err
	}
	if len(rows) == 0 {
		return nil, false, nil
	}
	return &rows[0], true, nil
}

func nameFor(id *uint64) string {
	if id == nil {
		return ""
	}
	var name string
	database.DBConn.Table("users u").Select(nameOf("u")).Where("u.id = ?", *id).Scan(&name)
	if name == "" {
		return "a volunteer"
	}
	return name
}

// conflictMessage says why a suggestion can no longer be changed. The ModTools card reads the opening
// words to tell a finished suggestion ("Already sent", "Already discarded", "Already dealt with",
// "This suggestion was replaced") from one that is being sent right now and may yet come back, so keep the openings.
func conflictMessage(s *Suggestion) string {
	switch s.Status {
	case "Sent":
		return "Already sent by " + nameFor(s.Decidedby)
	case "Discarded":
		return "Already discarded by " + nameFor(s.Decidedby)
	case "Done":
		return "Already dealt with by " + nameFor(s.Decidedby)
	case "Superseded":
		return "This suggestion was replaced by a newer one"
	case "Sending":
		return "Being sent now by " + nameFor(s.Decidedby)
	}
	return "This suggestion cannot be changed"
}

func decodeList(raw *string, into interface{}) {
	if raw == nil || *raw == "" {
		return
	}
	_ = json.Unmarshal([]byte(*raw), into)
}

func listed(r Suggestion, names map[uint64]string, myid uint64, now time.Time) ListedSuggestion {
	l := ListedSuggestion{
		ID: r.ID, Topicid: r.Topicid, Postid: r.Postid, Postnumber: r.Postnumber, Lastpostnumber: r.Lastpostnumber,
		Topictitle: r.Topictitle, Category: r.Category, Author: r.Author, Authorteam: r.Authorteam,
		Mine:    r.Authorid != nil && *r.Authorid == myid,
		Excerpt: r.Excerpt, Quote: r.Quote, Kind: r.Kind, Suggestion: r.Suggestion, Notes: r.Notes,
		Sources: []Source{}, Warnings: []string{}, Status: r.Status, Statusreason: r.Statusreason,
		Reply: r.Reply, Decidedby: r.Decidedby, DecidedAt: r.DecidedAt, Forumpostid: r.Forumpostid,
		CreatedAt:   r.CreatedAt,
		URL:         fmt.Sprintf("%s/t/%d/%d", forumBase(), r.Topicid, r.Postnumber),
		Unconfirmed: isUnconfirmed(&r, now),
	}
	decodeList(r.Sources, &l.Sources)
	decodeList(r.Warnings, &l.Warnings)
	if l.Sources == nil {
		l.Sources = []Source{}
	}
	if l.Warnings == nil {
		l.Warnings = []string{}
	}
	if r.Decidedby != nil {
		if n, found := names[*r.Decidedby]; found && n != "" {
			l.Decidedname = &n
		}
	}
	if r.Forumpostid != nil {
		u := replyURL(*r.Forumpostid)
		l.Replyurl = &u
	}
	return l
}

// decidedNames looks up the display names of whoever decided each row.
func decidedNames(rows []Suggestion) map[uint64]string {
	names := map[uint64]string{}
	var ids []uint64
	for _, r := range rows {
		if r.Decidedby != nil {
			ids = append(ids, *r.Decidedby)
		}
	}
	if len(ids) == 0 {
		return names
	}

	type named struct {
		ID   uint64
		Name string
	}
	var found []named
	database.DBConn.Table("users u").Select("u.id AS id, "+nameOf("u")+" AS name").Where("u.id IN ?", ids).Scan(&found)
	for _, n := range found {
		names[n.ID] = n.Name
	}
	return names
}

// pendingScope selects Pending rows and Sending rows that have waited long enough to be unconfirmed.
func pendingScope(q *gorm.DB, now time.Time) *gorm.DB {
	return q.Where("(s.status = 'Pending' OR (s.status = 'Sending' AND s.decided_at < ?))", now.Add(-unconfirmedAfter))
}

// WaitingCount is how many suggestions are waiting for a volunteer. ModTools shows it beside Support in
// the menu, so that nobody has to open the tab to find out.
func WaitingCount() int64 {
	var n int64
	pendingScope(database.DBConn.Table("forum_reply_suggestions s"), time.Now()).Count(&n)
	return n
}

// ---- GET /forumreply ----

// List returns suggestions, newest first, for the Forum replies tab.
//
// @Summary List the forum helper's suggested replies
// @Tags forumreply
// @Router /forumreply [get]
func List(c *fiber.Ctx) error {
	myid, err := requireSupport(c)
	if err != nil {
		return err
	}

	now := time.Now()
	all := c.Query("status") == "All"

	var pending int64
	if err := pendingScope(database.DBConn.Table("forum_reply_suggestions s"), now).Count(&pending).Error; err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to count suggestions")
	}

	rows := []Suggestion{}
	if c.Query("count") != "1" {
		limit, _ := strconv.Atoi(c.Query("limit", "50"))
		if limit < 1 || limit > 100 {
			limit = 50
		}

		q := database.DBConn.Table("forum_reply_suggestions s").
			Select("s.*")
		if !all {
			q = pendingScope(q, now)
		}
		if before, _ := strconv.ParseUint(c.Query("before"), 10, 64); before > 0 {
			q = q.Where("s.id < ?", before)
		}
		if err := q.Order("s.id DESC").Limit(limit).Scan(&rows).Error; err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, "Failed to list suggestions")
		}
	}

	names := decidedNames(rows)
	out := make([]ListedSuggestion, 0, len(rows))
	for _, r := range rows {
		out = append(out, listed(r, names, myid, now))
	}

	var helper json.RawMessage
	var stored []string
	database.DBConn.Table("config").Where("`key` = ?", heartbeatKey).Pluck("value", &stored)
	if len(stored) > 0 && json.Valid([]byte(stored[0])) {
		helper = json.RawMessage(stored[0])
	} else {
		helper = json.RawMessage("null")
	}

	return c.JSON(ListResponse{Ret: 0, Status: "Success", Suggestions: out, Pending: pending,
		Cansend: canSend(), Forum: forumBase(), Helper: helper})
}

// ---- PATCH /forumreply ----

// Decide sends or discards a suggestion, or answers a fault or marks it as dealt with.
//
// @Summary Send or discard a suggested forum reply, or answer a fault or mark it as done
// @Tags forumreply
// @Router /forumreply [patch]
func Decide(c *fiber.Ctx) error {
	myid, err := requireSupport(c)
	if err != nil {
		return err
	}

	var req DecideRequest
	if err := c.BodyParser(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "Invalid request body")
	}
	if req.ID == 0 {
		return fiber.NewError(fiber.StatusBadRequest, "id is required")
	}

	switch req.Action {
	case "Discard":
		return finish(c, myid, req, "Discarded")
	case "Done":
		return finish(c, myid, req, "Done")
	case "Send", "Reply":
		return send(c, myid, req)
	}
	return fiber.NewError(fiber.StatusBadRequest, "action must be Send, Reply, Discard or Done")
}

// finish ends a suggestion without posting anything: status is Discarded, or Done for a fault.
func finish(c *fiber.Ctx, myid uint64, req DecideRequest, status string) error {
	row, found, err := loadRow(req.ID)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to load suggestion")
	}
	if !found {
		return fiber.NewError(fiber.StatusNotFound, "Suggestion not found")
	}

	if status == "Done" && row.Kind != kindFault {
		return fiber.NewError(fiber.StatusBadRequest, "Only a fault can be marked as done")
	}

	now := time.Now()
	if row.Status != "Pending" && !isUnconfirmed(row, now) {
		return fiber.NewError(fiber.StatusConflict, conflictMessage(row))
	}

	res := database.DBConn.Model(&Suggestion{}).
		Where("id = ? AND (status = 'Pending' OR (status = 'Sending' AND decided_at < ?))", req.ID, now.Add(-unconfirmedAfter)).
		Updates(map[string]interface{}{"status": status, "decidedby": myid, "decided_at": now, "statusreason": nil})
	if res.Error != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to update suggestion")
	}
	if res.RowsAffected == 0 {
		return fiber.NewError(fiber.StatusConflict, "This suggestion has just been dealt with")
	}

	return c.JSON(ok(fiber.Map{"discarded": status == "Discarded", "done": status == "Done"}))
}

type topicState struct {
	closed       bool
	archived     bool
	highest      uint64
	helperPostID uint64 // the helper's own newest post after the suggestion's last post, 0 when none
	lastPosted   time.Time
	people       []string // the forum names of those who have posted in the topic
}

type forumPost struct {
	ID         uint64 `json:"id"`
	Username   string `json:"username"`
	PostNumber uint64 `json:"post_number"`
	CreatedAt  string `json:"created_at"`
}

// attemptSkew is how far before the recorded time of an attempt a post may be dated and still count as
// that attempt's post, to allow for the two clocks and for the database rounding the time.
const attemptSkew = time.Minute

// postedByAttempt says whether a helper post could be the one made by the attempt recorded in row: it
// was made no earlier than the attempt (less the skew), and no other row has already recorded it. A
// post with no readable time is not ruled out by time. The bool is false when the database could not
// say.
func postedByAttempt(row *Suggestion, p forumPost) (bool, bool) {
	if row.DecidedAt != nil && p.CreatedAt != "" {
		if made, err := time.Parse(time.RFC3339Nano, p.CreatedAt); err == nil && made.Before(row.DecidedAt.Add(-attemptSkew)) {
			return false, true
		}
	}

	var others int64
	if err := writeDB().Table("forum_reply_suggestions").
		Where("forumpostid = ? AND id <> ?", p.ID, row.ID).Count(&others).Error; err != nil {
		return false, false
	}
	return others == 0, true
}

// checkTopic asks the forum about the row's topic. It returns false when the answer cannot be trusted.
// helperPostID is set only for a row that has been claimed (it has a decided_at), and only to a helper
// post that could be that attempt's own.
func checkTopic(row *Suggestion) (topicState, bool) {
	var st topicState
	topicid, lastpostnumber := row.Topicid, row.Lastpostnumber

	ctx, cancel := context.WithTimeout(context.Background(), topicCheckTimeout)
	defer cancel()

	resp, err := askForum(topicBusyWait, func() (*http.Request, error) {
		req, err := http.NewRequestWithContext(ctx, "GET", fmt.Sprintf("%s/t/%d/last.json", forumBase(), topicid), nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Api-Key", os.Getenv("DISCOURSE_HELPER_APIKEY"))
		req.Header.Set("Accept", "application/json")
		return req, nil
	})
	if err != nil {
		return st, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return st, false
	}

	var body struct {
		Closed            bool   `json:"closed"`
		Archived          bool   `json:"archived"`
		HighestPostNumber uint64 `json:"highest_post_number"`
		LastPostedAt      string `json:"last_posted_at"`
		PostStream        struct {
			Posts []forumPost `json:"posts"`
		} `json:"post_stream"`
		Details struct {
			Participants []struct {
				Username string `json:"username"`
			} `json:"participants"`
		} `json:"details"`
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil || json.Unmarshal(raw, &body) != nil {
		return st, false
	}

	st.closed, st.archived, st.highest = body.Closed, body.Archived, body.HighestPostNumber
	st.lastPosted, _ = time.Parse(time.RFC3339Nano, body.LastPostedAt)
	helper := os.Getenv("DISCOURSE_HELPER_USERNAME")
	for _, p := range body.Details.Participants {
		st.people = append(st.people, p.Username)
	}
	for _, p := range body.PostStream.Posts {
		st.people = append(st.people, p.Username)
		if row.DecidedAt == nil || !strings.EqualFold(p.Username, helper) || p.PostNumber <= lastpostnumber || p.ID <= st.helperPostID {
			continue
		}
		mine, answered := postedByAttempt(row, p)
		if !answered {
			return st, false
		}
		if mine {
			st.helperPostID = p.ID
		}
	}
	return st, true
}

// send posts a reply to the forum: a suggested reply (Send), or a volunteer's answer to a fault (Reply).
func send(c *fiber.Ctx, myid uint64, req DecideRequest) error {
	row, found, err := loadRow(req.ID)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to load suggestion")
	}
	if !found {
		return fiber.NewError(fiber.StatusNotFound, "Suggestion not found")
	}

	fault := row.Kind == kindFault
	if fault && req.Action != "Reply" {
		return fiber.NewError(fiber.StatusBadRequest, "A fault is not posted to the forum")
	}
	if !fault && req.Action == "Reply" {
		return fiber.NewError(fiber.StatusBadRequest, "Only a fault is answered with Reply")
	}
	// An answered fault is Done, which is how the helper knows not to raise it again.
	finished := "Sent"
	if fault {
		finished = "Done"
	}

	now := time.Now()
	unconfirmed := isUnconfirmed(row, now)
	if row.Status != "Pending" && !unconfirmed {
		return fiber.NewError(fiber.StatusConflict, conflictMessage(row))
	}

	text := NormaliseReplyText(req.Text)
	// A fault's own text is a question for the AI Support Helper, so it never stands in for the answer.
	if text == "" && !fault {
		text = NormaliseReplyText(row.Suggestion)
	}
	// Who the text tags is judged once the forum has said who is in the topic. The suggestion's own tags were
	// judged when it was stored.
	tagged := TagsIn(text)
	people := append([]string{row.Author}, TagsIn(row.Suggestion)...)
	if good, why := CheckReplyText(text, row.Authorteam, tagged, forumHost(), supportAddr()); !good {
		return c.JSON(ok(fiber.Map{"sent": false, "reason": "text-refused", "message": why}))
	}

	if !canSend() {
		return c.JSON(ok(fiber.Map{"sent": false, "reason": "not-set-up"}))
	}

	st, checked := checkTopic(row)
	if !checked {
		if unconfirmed {
			return c.JSON(ok(fiber.Map{"sent": false, "reason": "unconfirmed"}))
		}
		if !req.Force {
			return c.JSON(ok(fiber.Map{"sent": false, "reason": "unchecked"}))
		}
		if !fault && row.CreatedAt.Before(now.Add(-maxQuiet)) {
			return c.JSON(ok(fiber.Map{"sent": false, "reason": "quiet"}))
		}
	} else {
		if unconfirmed && st.helperPostID > 0 {
			// A helper post could belong to another suggestion of this topic that has no post recorded: one being
			// sent right now, or one the forum held for approval. So nothing is credited while there is one.
			var unplaced int64
			if err := writeDB().Table("forum_reply_suggestions").
				Where("topicid = ? AND id <> ? AND (status = 'Sending' OR (status IN ('Sent', 'Done') AND reply IS NOT NULL AND forumpostid IS NULL))",
					row.Topicid, row.ID).Count(&unplaced).Error; err != nil || unplaced > 0 {
				return c.JSON(ok(fiber.Map{"sent": false, "reason": "unconfirmed"}))
			}
			// The earlier attempt did arrive. Record it and do not post again.
			res := notHeldByAnother(database.DBConn.Model(&Suggestion{}), st.helperPostID, row.ID).
				Where("id = ? AND status = 'Sending'", row.ID).
				Updates(map[string]interface{}{"status": finished, "forumpostid": st.helperPostID, "statusreason": nil})
			if res.Error != nil {
				log.Printf("[ForumReply] could not record recovered post %d for suggestion %d: %v", st.helperPostID, row.ID, res.Error)
			} else if res.RowsAffected == 0 {
				// Someone discarded or reclaimed the row while the topic was being checked.
				return fiber.NewError(fiber.StatusConflict, "This suggestion has just been dealt with")
			}
			return c.JSON(ok(fiber.Map{"sent": true, "recovered": true, "forumpostid": st.helperPostID,
				"replyurl": replyURL(st.helperPostID)}))
		}
		if st.closed || st.archived {
			return c.JSON(ok(fiber.Map{"sent": false, "reason": "closed"}))
		}
		// A thread everybody has left is not started up again. When the forum gives no time, the age of the
		// suggestion stands in for it. Looking into a fault can take longer than that, so its answer may still
		// be posted once the volunteer has been told.
		quietSince := st.lastPosted
		if quietSince.IsZero() {
			quietSince = row.CreatedAt
		}
		if quietSince.Before(now.Add(-maxQuiet)) && !(fault && req.Force) {
			return c.JSON(ok(fiber.Map{"sent": false, "reason": "quiet"}))
		}
		if st.highest > row.Lastpostnumber {
			if newposts := st.highest - row.Lastpostnumber; !req.Force || newposts > req.Newposts {
				return c.JSON(ok(fiber.Map{"sent": false, "reason": "overtaken", "newposts": newposts}))
			}
		}
	}

	if name, unknown := UnknownTag(tagged, append(people, st.people...)); unknown {
		return c.JSON(ok(fiber.Map{"sent": false, "reason": "text-refused", "message": strangerTagged(name)}))
	}

	// Claim the row, so two people pressing Send together cannot both post.
	claim := database.DBConn.Model(&Suggestion{})
	if unconfirmed {
		claim = claim.Where("id = ? AND status = 'Sending' AND decided_at = ?", row.ID, *row.DecidedAt)
	} else {
		claim = claim.Where("id = ? AND status = 'Pending'", row.ID)
	}
	res := claim.Updates(map[string]interface{}{"status": "Sending", "decidedby": myid, "decided_at": now,
		"statusreason": nil, "reply": text})
	if res.Error != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to claim suggestion")
	}
	if res.RowsAffected == 0 {
		return fiber.NewError(fiber.StatusConflict, "This suggestion has just been dealt with")
	}

	forumPostID, queued, definitelyRefused, refusal := postReply(row, text)

	switch {
	case queued:
		upd := database.DBConn.Model(&Suggestion{}).Where("id = ?", row.ID).
			Updates(map[string]interface{}{"status": finished, "reply": text, "forumpostid": nil, "statusreason": queuedReason})
		if upd.Error != nil {
			log.Printf("[ForumReply] the forum queued suggestion %d but it could not be recorded: %v", row.ID, upd.Error)
		}
		log.Printf("[ForumReply] user %d sent suggestion %d to topic %d and the forum queued it for approval", myid, row.ID, row.Topicid)
		return c.JSON(ok(fiber.Map{"sent": true, "queued": true}))

	case forumPostID > 0:
		// The forum has just made this post for this row, so it is recorded here whatever else is going on.
		upd := database.DBConn.Model(&Suggestion{}).Where("id = ?", row.ID).
			Updates(map[string]interface{}{"status": finished, "reply": text, "forumpostid": forumPostID, "statusreason": nil})
		if upd.Error != nil {
			log.Printf("[ForumReply] posted suggestion %d as post %d but could not record it: %v", row.ID, forumPostID, upd.Error)
		}
		log.Printf("[ForumReply] user %d sent suggestion %d to topic %d as post %d", myid, row.ID, row.Topicid, forumPostID)
		return c.JSON(ok(fiber.Map{"sent": true, "forumpostid": forumPostID, "replyurl": replyURL(forumPostID)}))

	case definitelyRefused:
		upd := database.DBConn.Model(&Suggestion{}).Where("id = ? AND status = 'Sending'", row.ID).
			Updates(map[string]interface{}{"status": "Pending", "decidedby": nil, "decided_at": nil, "statusreason": nil, "reply": nil})
		if upd.Error != nil {
			log.Printf("[ForumReply] could not put suggestion %d back to Pending: %v", row.ID, upd.Error)
		}
		return c.JSON(ok(fiber.Map{"sent": false, "reason": "forum-refused", "message": refusal}))
	}

	// The outcome is not known. The row stays Sending and is checked before any retry.
	upd := database.DBConn.Model(&Suggestion{}).Where("id = ? AND status = 'Sending'", row.ID).
		Update("statusreason", "unconfirmed")
	if upd.Error != nil {
		log.Printf("[ForumReply] could not mark suggestion %d unconfirmed: %v", row.ID, upd.Error)
	}
	return c.JSON(ok(fiber.Map{"sent": false, "reason": "unconfirmed"}))
}

// notHeldByAnother limits an update to the case where no row other than id already records forumPostID.
// It guards the recovery of an unconfirmed send, where the post is one found on the forum and could have
// been credited to another row since it was found.
func notHeldByAnother(q *gorm.DB, forumPostID uint64, id uint64) *gorm.DB {
	return q.Where("NOT EXISTS (SELECT 1 FROM (SELECT id FROM forum_reply_suggestions WHERE forumpostid = ? AND id <> ?) held)", forumPostID, id)
}

// postReply posts the reply as the helper account. It returns the new post's id on success. queued says the
// forum accepted the reply and is holding it for approval (a watched word can do that), which makes no post
// yet: to post again would leave a moderator two to approve. definitelyRefused says the forum answered 4xx,
// with its reason. None of these means the outcome is not known.
func postReply(row *Suggestion, text string) (postID uint64, queued bool, definitelyRefused bool, refusal string) {
	// A fault has no quote to carry.
	raw := text
	if row.Quote != "" {
		raw = fmt.Sprintf("[quote=\"%s, post:%d, topic:%d\"]\n%s\n[/quote]\n\n%s",
			row.Author, row.Postnumber, row.Topicid, row.Quote, text)
	}

	payload := map[string]interface{}{"topic_id": row.Topicid, "raw": raw}
	if row.Postnumber > 1 {
		payload["reply_to_post_number"] = row.Postnumber
	}
	body, _ := json.Marshal(payload)

	resp, err := askForum(postBusyWait, func() (*http.Request, error) {
		req, err := http.NewRequest("POST", forumBase()+"/posts.json", strings.NewReader(string(body)))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Api-Key", os.Getenv("DISCOURSE_HELPER_APIKEY"))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json")
		return req, nil
	})
	if err != nil {
		return 0, false, false, ""
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusTooManyRequests {
		log.Printf("[ForumReply] the forum was too busy to take suggestion %d", row.ID)
		return 0, false, true, busyMessage
	}
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))

	if resp.StatusCode >= 400 && resp.StatusCode < 500 {
		var e struct {
			Errors []string `json:"errors"`
		}
		_ = json.Unmarshal(data, &e)
		msg := strings.Join(e.Errors, "; ")
		if msg == "" {
			msg = "The forum refused the post"
		}
		log.Printf("[ForumReply] the forum refused suggestion %d with HTTP %d: %s", row.ID, resp.StatusCode, clipRunes(msg, 300))
		return 0, false, true, clipRunes(msg, 300)
	}
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		// A redirect comes from something in front of the forum, before the post was looked at.
		return 0, false, true, "The forum redirected the request; check DISCOURSE_API"
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return 0, false, false, ""
	}

	var created struct {
		ID     uint64 `json:"id"`
		Action string `json:"action"`
	}
	if json.Unmarshal(data, &created) != nil {
		return 0, false, false, ""
	}
	return created.ID, created.ID == 0 && created.Action == "enqueued", false, ""
}

// ---- POST /forumreply ----

func badField(field, why string) error {
	return fiber.NewError(fiber.StatusBadRequest, field+": "+why)
}

// Deposit stores a suggestion from the forum helper.
//
// @Summary Deposit a suggested forum reply (forum helper key)
// @Tags forumreply
// @Router /forumreply [post]
func Deposit(c *fiber.Ctx) error {
	if err := requireKey(c); err != nil {
		return err
	}

	var req DepositRequest
	if err := c.BodyParser(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "Invalid request body")
	}

	if req.Topicid < 1 {
		return badField("topicid", "must be a positive number")
	}
	if req.Postid < 1 {
		return badField("postid", "must be a positive number")
	}
	if req.Postnumber < 1 {
		return badField("postnumber", "must be a positive number")
	}
	if req.Lastpostnumber < req.Postnumber {
		return badField("lastpostnumber", "must be a positive number, not before postnumber")
	}
	if !authorRe.MatchString(req.Author) {
		return badField("author", "is not a forum username")
	}
	switch req.Kind {
	case "Answer", "Question", "Escalate", kindFault:
	default:
		return badField("kind", "must be Answer, Question, Escalate or Fault")
	}
	fault := req.Kind == kindFault

	// A fault is never posted, so it quotes nothing.
	quote := NeutraliseQuote(req.Quote)
	if fault {
		quote = ""
	} else if quote == "" {
		return badField("quote", "is empty")
	}

	suggestion := NormaliseReplyText(req.Suggestion)
	// A fault's question goes to the support side, so the rule that keeps the mailbox from them is not for it.
	// Nor does it tag anybody.
	var people []string
	if !fault {
		people = append(people, req.Author)
		for _, p := range req.People {
			if len(people) > maxPeople {
				break
			}
			if authorRe.MatchString(p) {
				people = append(people, p)
			}
		}
	}
	if good, why := CheckReplyText(suggestion, req.Authorteam && !fault, people, forumHost(), supportAddr()); !good {
		return badField("suggestion", why)
	}

	sources := []Source{}
	for _, s := range req.Sources {
		if len(sources) >= 8 {
			break
		}
		if len(s.URL) <= maxSourceURLBytes && AllowedURL(s.URL, forumHost()) {
			sources = append(sources, Source{Title: clipRunes(s.Title, 200), URL: s.URL})
		}
	}
	warnings := []string{}
	for _, w := range req.Warnings {
		if len(warnings) >= 8 {
			break
		}
		warnings = append(warnings, clipRunes(w, 200))
	}

	var sourcesJSON, warningsJSON *string
	if len(sources) > 0 {
		b, _ := json.Marshal(sources)
		sourcesJSON = nullable(string(b))
	}
	if len(warnings) > 0 {
		b, _ := json.Marshal(warnings)
		warningsJSON = nullable(string(b))
	}

	fields := Suggestion{
		Topicid: uint64(req.Topicid), Postid: uint64(req.Postid), Postnumber: uint64(req.Postnumber),
		Lastpostnumber: uint64(req.Lastpostnumber), Topictitle: clipRunes(req.Topictitle, 255),
		Category: nullable(clipRunes(req.Category, 80)), Author: req.Author, Authorteam: req.Authorteam,
		Excerpt: clipRunes(req.Excerpt, 4000), Quote: quote, Kind: req.Kind, Suggestion: suggestion,
		Notes: nullable(clipRunes(req.Notes, 2000)), Sources: sourcesJSON, Warnings: warningsJSON,
	}

	if req.Authorforumid > 0 {
		if u, known := lookupForumUser(req.Authorforumid, req.Author); known && u.freegleID > 0 {
			fields.Authorid = &u.freegleID
		}
	}

	var id uint64
	var state string
	err := whileColliding(time.Sleep, func() (err error) {
		fields.ID = 0
		id, state, err = storeSuggestion(&fields)
		return err
	})
	if errors.Is(err, errTooManyPending) {
		return fiber.NewError(fiber.StatusTooManyRequests, "Too many suggestions are waiting")
	}
	if err != nil {
		log.Printf("[ForumReply] deposit failed: %v", err)
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to store suggestion")
	}

	return c.JSON(ok(fiber.Map{"id": id, "state": state}))
}

// maxPeople is how many of the topic's writers a deposit may name.
const maxPeople = 100

// depositAttempts is how many times a deposit tries the insert when it collides with another.
const depositAttempts = 4

// whileColliding runs store, and runs it again when it collided with another deposit. Two deposits of the
// same new post can collide on the insert, as a duplicate key or a deadlock. A loser tries again, after a
// short jittered pause, and finds the winner's row.
func whileColliding(pause func(time.Duration), store func() error) error {
	var err error
	for attempt := 0; attempt < depositAttempts; attempt++ {
		if attempt > 0 {
			pause(time.Duration(attempt)*10*time.Millisecond + time.Duration(rand.Intn(20))*time.Millisecond)
		}
		if err = store(); err == nil || !isRetryable(err) {
			break
		}
	}
	return err
}

var errTooManyPending = errors.New("too many pending suggestions")

// isRetryable is true for a duplicate key (1062) or a deadlock (1213).
func isRetryable(err error) bool {
	var me *mysql.MySQLError
	if errors.As(err, &me) {
		return me.Number == 1062 || me.Number == 1213
	}
	return errors.Is(err, gorm.ErrDuplicatedKey)
}

// storeSuggestion supersedes the topic's other pending suggestions of the same sort (replies, or faults)
// and then inserts the post's row, or
// refreshes it when it is still pending, in one transaction. The cap on pending rows applies only when
// a new row would be added.
func storeSuggestion(fields *Suggestion) (id uint64, state string, err error) {
	fault := fields.Kind == kindFault
	err = database.DBConn.Transaction(func(tx *gorm.DB) error {
		var existing []Suggestion
		if err := sameSort(tx.Clauses(clause.Locking{Strength: "UPDATE"}), fault).Where("postid = ?", fields.Postid).Limit(1).Find(&existing).Error; err != nil {
			return err
		}

		// Other pending suggestions of the topic are superseded only when this post's own row is new or
		// still pending; a post that was already sent, discarded or superseded touches nothing.
		if len(existing) == 0 || existing[0].Status == "Pending" {
			if err := sameSort(tx.Model(&Suggestion{}), fault).
				Where("topicid = ? AND postid <> ? AND status = 'Pending'", fields.Topicid, fields.Postid).
				Updates(map[string]interface{}{"status": "Superseded", "statusreason": supersededReason}).Error; err != nil {
				return err
			}
		}

		switch {
		case len(existing) == 0:
			var pending int64
			if err := tx.Model(&Suggestion{}).Where("status = 'Pending'").Count(&pending).Error; err != nil {
				return err
			}
			if pending > maxPending {
				return errTooManyPending
			}
			fields.Status = "Pending"
			err := tx.Create(fields).Error
			id, state = fields.ID, "Pending"
			return err
		case existing[0].Status == "Pending":
			id, state = existing[0].ID, "Pending"
			upd := map[string]interface{}{
				"topicid": fields.Topicid, "postnumber": fields.Postnumber, "lastpostnumber": fields.Lastpostnumber,
				"topictitle": fields.Topictitle, "category": fields.Category, "author": fields.Author,
				"authorteam": fields.Authorteam, "excerpt": fields.Excerpt, "quote": fields.Quote,
				"kind": fields.Kind, "suggestion": fields.Suggestion, "notes": fields.Notes,
				"sources": fields.Sources, "warnings": fields.Warnings,
			}
			// The forum could not always say who the writer is. What an earlier deposit learned is kept,
			// unless the row is now about somebody else's post.
			if fields.Authorid != nil || existing[0].Author != fields.Author {
				upd["authorid"] = fields.Authorid
			}
			return tx.Model(&Suggestion{}).Where("id = ?", id).Updates(upd).Error
		default:
			id, state = existing[0].ID, existing[0].Status
		}
		return nil
	})
	return id, state, err
}

// ---- POST /forumreply/withdraw ----

// Withdraw marks a topic's Pending suggestions Superseded, for when the topic has moved on: all of them,
// or only its replies or its faults.
//
// @Summary Withdraw a topic's pending suggestions (forum helper key)
// @Tags forumreply
// @Router /forumreply/withdraw [post]
func Withdraw(c *fiber.Ctx) error {
	if err := requireKey(c); err != nil {
		return err
	}

	var req WithdrawRequest
	if err := c.BodyParser(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "Invalid request body")
	}
	if req.Topicid < 1 {
		return badField("topicid", "must be a positive number")
	}

	q := database.DBConn.Model(&Suggestion{})
	switch req.Only {
	case "":
	case "reply", "fault":
		q = sameSort(q, req.Only == "fault")
	default:
		return badField("only", "must be reply or fault")
	}

	reason := clipRunes(strings.TrimSpace(req.Reason), 255)
	if reason == "" {
		reason = "Withdrawn"
	}

	res := q.Where("topicid = ? AND status = 'Pending'", req.Topicid).
		Updates(map[string]interface{}{"status": "Superseded", "statusreason": reason})
	if res.Error != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to withdraw suggestions")
	}

	return c.JSON(ok(fiber.Map{"withdrawn": res.RowsAffected}))
}

// ---- GET /forumreply/poster ----

// Poster says whether a forum user is on the support team or the Geeks.
//
// @Summary Is this forum user on the support team or the Geeks (forum helper key)
// @Tags forumreply
// @Router /forumreply/poster [get]
func Poster(c *fiber.Ctx) error {
	if err := requireKey(c); err != nil {
		return err
	}

	userid, err := strconv.ParseUint(c.Query("userid"), 10, 64)
	if err != nil || userid == 0 {
		return badField("userid", "must be a positive number")
	}
	username := c.Query("username")
	if !authorRe.MatchString(username) {
		return badField("username", "is not a forum username")
	}

	u, known := lookupForumUser(userid, username)
	if !known {
		return c.JSON(ok(fiber.Map{"insider": nil}))
	}
	if u.admin {
		return c.JSON(ok(fiber.Map{"insider": true}))
	}
	if u.freegleID == 0 {
		return c.JSON(ok(fiber.Map{"insider": false}))
	}

	insider, err := isInsider(u.freegleID)
	if err != nil {
		log.Printf("[ForumReply] could not look up user %d: %v", u.freegleID, err)
		return c.JSON(ok(fiber.Map{"insider": nil}))
	}
	return c.JSON(ok(fiber.Map{"insider": insider}))
}

// forumUser is what the forum says about one of its users: the Freegle account they sign in with, 0 when
// there is none, and whether they are a forum admin.
type forumUser struct {
	freegleID uint64
	admin     bool
}

// lookupForumUser asks the forum about a user. It returns false when the forum could not say; a user the
// forum does not know is an answer.
func lookupForumUser(userid uint64, username string) (forumUser, bool) {
	var u forumUser
	api := strings.TrimRight(os.Getenv("DISCOURSE_API"), "/")
	apikey := os.Getenv("DISCOURSE_APIKEY")
	if api == "" || apikey == "" {
		return u, false
	}

	ctx, cancel := context.WithTimeout(context.Background(), posterTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET",
		fmt.Sprintf("%s/admin/users/%d/%s.json", api, userid, url.PathEscape(username)), nil)
	if err != nil {
		return u, false
	}
	req.Header.Set("Api-Key", apikey)
	req.Header.Set("Api-Username", "system")
	req.Header.Set("Accept", "application/json")

	resp, err := forumClient.Do(req)
	if err != nil {
		return u, false
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return u, true
	}
	if resp.StatusCode != http.StatusOK {
		return u, false
	}

	var body struct {
		Admin              bool `json:"admin"`
		SingleSignOnRecord *struct {
			ExternalID interface{} `json:"external_id"`
		} `json:"single_sign_on_record"`
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil || json.Unmarshal(raw, &body) != nil {
		return u, false
	}

	u.admin = body.Admin
	if body.SingleSignOnRecord != nil {
		switch v := body.SingleSignOnRecord.ExternalID.(type) {
		case string:
			u.freegleID, _ = strconv.ParseUint(strings.TrimSpace(v), 10, 64)
		case float64:
			if v > 0 {
				u.freegleID = uint64(v)
			}
		}
	}
	return u, true
}

// isInsider is true for Support and Admin accounts and for members of the configured teams. An error
// means the answer is not known.
func isInsider(userid uint64) (bool, error) {
	var role string
	if err := database.DBConn.Table("users").Select("systemrole").Where("id = ?", userid).Scan(&role).Error; err != nil {
		return false, err
	}
	if role == utils.SYSTEMROLE_SUPPORT || role == utils.SYSTEMROLE_ADMIN {
		return true, nil
	}

	teams := helperTeams()
	if len(teams) == 0 {
		return false, nil
	}
	var n int64
	if err := database.DBConn.Table("teams_members tm").
		Joins("INNER JOIN teams t ON t.id = tm.teamid").
		Where("tm.userid = ? AND t.name IN ?", userid, teams).
		Count(&n).Error; err != nil {
		return false, err
	}
	return n > 0, nil
}

// ---- POST /forumreply/heartbeat ----

// Heartbeat records the forum helper's own status, which the tab shows.
//
// @Summary Record the forum helper's status (forum helper key)
// @Tags forumreply
// @Router /forumreply/heartbeat [post]
func Heartbeat(c *fiber.Ctx) error {
	if err := requireKey(c); err != nil {
		return err
	}

	raw := c.Body()
	if len(raw) > maxHeartbeatBytes {
		return fiber.NewError(fiber.StatusBadRequest, "Status is too large")
	}
	var status map[string]interface{}
	if err := json.Unmarshal(raw, &status); err != nil || status == nil {
		return fiber.NewError(fiber.StatusBadRequest, "Status must be a JSON object")
	}
	status["received"] = time.Now().UTC().Format(time.RFC3339)

	value, _ := json.Marshal(status)
	err := database.DBConn.Table("config").Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "key"}},
		DoUpdates: clause.Assignments(map[string]interface{}{"value": string(value)}),
	}).Create(map[string]interface{}{"key": heartbeatKey, "value": string(value)}).Error
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to store status")
	}

	return c.JSON(ok(nil))
}
