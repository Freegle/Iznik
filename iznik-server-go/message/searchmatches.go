package message

import (
	"context"
	"crypto/subtle"
	"math"
	"os"
	"strconv"
	"time"

	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/embedding"
	"github.com/gofiber/fiber/v2"
)

// searchMaxAgeMonths bounds how old a saved search may be and still earn its
// holder an unsolicited email.
//
// users_searches is never pruned - deleted=0 covers ~99% of a 27M-row table
// whose rows go back to 2017 - and nothing else that reads it for MATCHING
// bounds it either. Without this a member gets mail because of something they
// looked for years ago, which reads as "why are you emailing me about a sofa?"
// rather than as help. The only other consumer, the profile's saved-search list,
// bounds itself a different way (their most recent 100).
//
// Six months is a judgement, not a measurement: long enough that a slow-moving
// want survives, short enough that the search still plausibly describes what
// somebody is after. Env-settable so it can move without a deploy of this
// reasoning.
func searchMaxAgeMonths() int {
	if v := os.Getenv("FIRSTREPLY_SEARCH_MAX_AGE_MONTHS"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return n
		}
	}
	return 6
}

// SearchMatch is one member whose saved search matches a post.
type SearchMatch struct {
	Userid   uint64  `json:"userid"`
	Searchid uint64  `json:"searchid"`
	Term     string  `json:"term"`
	Score    float64 `json:"score"`
}

// SearchMatchesForPost returns the members whose saved search matches this post
// well enough to be worth an unsolicited email about it.
//
// Held to MinMatchedPostScore - the SAME constant the matched-posts email uses -
// rather than a number of its own, and that is deliberate on two counts.
//
// First, the bar. A saved search used to be matched with SQL LIKE on keywords,
// which has no score at all: "bed lever" matched "bed" and nothing could say how
// badly. That is fine on a surface somebody chose to look at and wrong for
// deciding to put mail in an inbox. Measured on hand-judged live posts, precision
// falls off a cliff below 0.85 (0.85-0.90 -> 0.92, 0.80-0.85 -> 0.43), which is
// why the email uses 0.85 rather than a browsing floor.
//
// Second, the SCALE. This compares two stored DOCUMENT embeddings - the post's
// subject against the saved term, both written by EmbeddingService the same way -
// so the cosines are directly comparable with the matched-posts ones and 0.85
// means the same thing here. Had the term been embedded as a query instead, the
// cosines would sit on the search scale (MinVectorScore, 0.65) and reusing 0.85
// would silently filter out nearly everything. That distinction is the reason the
// matched-posts email sat at 0.60 with a precision of 0.49 for as long as it did.
//
// Recall is traded away on purpose: a missed match costs one email nobody ever
// sees, a junk match teaches somebody to ignore the next one.
func SearchMatchesForPost(c *fiber.Ctx) error {
	// The answer names other members and what they searched for, so it is for
	// the batch only.
	if !validSearchMatchesKey(c) {
		return fiber.NewError(fiber.StatusForbidden, "Not allowed")
	}

	id, err := strconv.ParseUint(c.Params("id"), 10, 64)
	if err != nil || id == 0 {
		return fiber.NewError(fiber.StatusBadRequest, "Invalid message id")
	}

	limit := 10
	if v := c.QueryInt("limit"); v > 0 && v <= 100 {
		limit = v
	}

	// The post's own subject vector, from the in-memory index where possible.
	var srcVec []float32
	var srcFromuser uint64

	if e, ok := embedding.Global.FindByMsgid(id); ok {
		srcVec = e.SubjectVec[:]
		srcFromuser = e.Fromuser
	} else {
		var row struct {
			SubjectEmbedding []byte `gorm:"column:subject_embedding"`
			Fromuser         uint64 `gorm:"column:fromuser"`
		}
		database.DBConn.Table("messages_embeddings me").
			Select("me.subject_embedding, m.fromuser").
			Joins("INNER JOIN messages m ON m.id = me.msgid").
			Where("me.msgid = ?", id).
			Scan(&row)

		if len(row.SubjectEmbedding) == 0 {
			return c.JSON([]SearchMatch{})
		}

		vec, decErr := embedding.DecodeVector(row.SubjectEmbedding)
		if decErr != nil {
			return c.JSON([]SearchMatch{})
		}
		srcVec = vec
		srcFromuser = row.Fromuser
	}

	// Saved searches have no index of their own, so they are scored directly,
	// a chunk at a time, keeping only the best limit. At most a few scans run at
	// once, and each is given a time limit.
	release, ok := acquireSearchMatchesSlot(searchMatchesSlotWait)
	if !ok {
		return fiber.NewError(fiber.StatusServiceUnavailable, "Busy, try again shortly")
	}
	defer release()

	ctx, cancel := context.WithTimeout(context.Background(), searchMatchesDeadline)
	defer cancel()

	matches, scanErr := scoreSavedSearches(ctx, srcVec, srcFromuser, limit)
	if scanErr != nil {
		return fiber.NewError(fiber.StatusServiceUnavailable, "Saved search scan did not finish")
	}

	return c.JSON(matches)
}

// cosine of two equal-length vectors. The stored embeddings are normalised when
// written, but this does not assume it - an unnormalised vector would otherwise
// score arbitrarily high and walk straight through the threshold.
func cosine(a, b []float32) float64 {
	var dot, na, nb float64

	for i := range a {
		dot += float64(a[i]) * float64(b[i])
		na += float64(a[i]) * float64(a[i])
		nb += float64(b[i]) * float64(b[i])
	}

	if na == 0 || nb == 0 {
		return 0
	}

	return dot / (math.Sqrt(na) * math.Sqrt(nb))
}

// validSearchMatchesKey reports whether the request carries the key in
// SEARCH_MATCHES_KEY, in the X-Search-Matches-Key header. With no key
// configured nobody may ask. Comparison is constant-time.
func validSearchMatchesKey(c *fiber.Ctx) bool {
	want := os.Getenv("SEARCH_MATCHES_KEY")
	got := c.Get("X-Search-Matches-Key")
	if want == "" || got == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(got), []byte(want)) == 1
}

const (
	// searchMatchesDeadline bounds one whole scan.
	searchMatchesDeadline = 60 * time.Second

	// searchMatchesSlotWait is how long a request waits for a free scan slot.
	searchMatchesSlotWait = 30 * time.Second
)

// searchMatchesChunkSize is how many saved searches are read per query.
var searchMatchesChunkSize = 5000

// searchMatchesSlots limits how many scans run at once, per process.
var searchMatchesSlots = make(chan struct{}, 2)

// SetSearchMatchesChunkSizeForTest changes the chunk size and returns a
// function that puts it back.
func SetSearchMatchesChunkSizeForTest(n int) func() {
	old := searchMatchesChunkSize
	searchMatchesChunkSize = n
	return func() { searchMatchesChunkSize = old }
}

func acquireSearchMatchesSlot(wait time.Duration) (release func(), ok bool) {
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case searchMatchesSlots <- struct{}{}:
		return func() { <-searchMatchesSlots }, true
	case <-timer.C:
		return func() {}, false
	}
}

// scoreSavedSearches reads the saved searches in searchid order, a chunk at a
// time, and returns the best limit of those that score at least
// MinMatchedPostScore against srcVec, best first. The member's own searches,
// deleted ones and old ones are left out. Each row's filter is worked out in the
// query rather than in WHERE, so every chunk moves the scan on by a full chunk
// and only the rows that pass bring their embedding.
func scoreSavedSearches(ctx context.Context, srcVec []float32, srcFromuser uint64, limit int) ([]SearchMatch, error) {
	type row struct {
		Searchid      uint64 `gorm:"column:searchid"`
		Userid        uint64 `gorm:"column:userid"`
		Term          string `gorm:"column:term"`
		TermEmbedding []byte `gorm:"column:term_embedding"`
	}

	best := make([]SearchMatch, 0, limit+1)
	months := searchMaxAgeMonths()
	var after uint64

	for {
		var rows []row
		err := database.DBConn.WithContext(ctx).Table("users_searches_embeddings e").
			Select("/*+ MAX_EXECUTION_TIME(20000) */ e.searchid, s.userid, s.term, "+
				"IF(s.deleted = 0 AND s.date >= DATE_SUB(NOW(), INTERVAL ? MONTH) AND s.userid <> ?, e.term_embedding, NULL) AS term_embedding",
				months, srcFromuser).
			Joins("INNER JOIN users_searches s ON s.id = e.searchid").
			Where("e.searchid > ?", after).
			Order("e.searchid").Limit(searchMatchesChunkSize).
			Scan(&rows).Error
		if err != nil {
			return nil, err
		}

		for _, r := range rows {
			if len(r.TermEmbedding) == 0 {
				continue
			}
			vec, err := embedding.DecodeVector(r.TermEmbedding)
			if err != nil || len(vec) != len(srcVec) {
				continue
			}

			score := cosine(srcVec, vec)
			if score < MinMatchedPostScore {
				continue
			}

			best = keepBest(best, SearchMatch{
				Userid:   r.Userid,
				Searchid: r.Searchid,
				Term:     r.Term,
				Score:    score,
			}, limit)
		}

		if len(rows) < searchMatchesChunkSize {
			return best, nil
		}
		after = rows[len(rows)-1].Searchid
	}
}

// keepBest puts m into best, which is sorted best first, and keeps at most limit.
func keepBest(best []SearchMatch, m SearchMatch, limit int) []SearchMatch {
	if len(best) >= limit && m.Score <= best[len(best)-1].Score {
		return best
	}
	i := len(best)
	for i > 0 && best[i-1].Score < m.Score {
		i--
	}
	best = append(best, SearchMatch{})
	copy(best[i+1:], best[i:])
	best[i] = m
	if len(best) > limit {
		best = best[:limit]
	}
	return best
}
