package embedding

import (
	"encoding/binary"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/utils"
	"gorm.io/gorm"
)

// EmbeddingDim is 256-dim Matryoshka truncation of nomic-embed-text-v1.5.
const EmbeddingDim = 256

// Entry holds one message's subject (and optional body) embedding plus metadata.
type Entry struct {
	Msgid      uint64
	Fromuser   uint64
	Groupid    uint64   // messages_spatial.groupid - only ever ONE group, even for a rippled/multi-group message
	GroupIDs   []uint64 // every group the message is Approved on (origin + rippled-in copies) - used for group-scoped search
	Msgtype    string
	Lat        float64
	Lng        float64
	Subject    string
	Arrival    time.Time
	SubjectVec [EmbeddingDim]float32
	ItemKey    string                 // messages_cleaned_items.itemkey: the item the post is about, "" until worked out
	BodyVec    *[EmbeddingDim]float32 // nil when no body embedding stored
}

// Store is the in-memory embedding index.
type Store struct {
	mu      sync.RWMutex
	entries []Entry
}

// Global is the singleton embedding store.
var Global Store

// StartRefresh loads embeddings from the database at startup, then keeps the
// store current with an incremental Refresh() on each tick (see Refresh).
func StartRefresh(interval time.Duration) {
	if err := Global.Load(); err != nil {
		fmt.Printf("WARNING: initial embedding load failed: %v\n", err)
	}

	go func() {
		ticker := time.NewTicker(interval)
		for range ticker.C {
			if err := Global.Refresh(); err != nil {
				fmt.Printf("WARNING: embedding refresh failed: %v\n", err)
			}
		}
	}()
}

// embeddingRow mirrors the columns fetched by fetchEntries.
type embeddingRow struct {
	Msgid            uint64    `gorm:"column:msgid"`
	Fromuser         uint64    `gorm:"column:fromuser"`
	SubjectEmbedding []byte    `gorm:"column:subject_embedding"`
	BodyEmbedding    []byte    `gorm:"column:body_embedding"`
	Groupid          uint64    `gorm:"column:groupid"`
	Msgtype          string    `gorm:"column:msgtype"`
	Lat              float64   `gorm:"column:lat"`
	Lng              float64   `gorm:"column:lng"`
	Subject          string    `gorm:"column:subject"`
	Arrival          time.Time `gorm:"column:arrival"`
}

// fetchEntries runs the open-embedded-message SELECT shared by Load and
// Refresh, optionally narrowed by extraWhere/args (e.g. "AND me.msgid IN
// (?)"), and decodes the rows into Entries.
func fetchEntries(extraWhere string, args ...interface{}) ([]Entry, error) {
	db := database.DBConn
	if db == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	// extraWhere has
	// exactly two callers: Load passes "" and Refresh passes
	// " AND me.msgid IN (?)" - 2 possible rendered forms, both proven by the
	// retired ormharness (shapes.json / TestTier3Shapes_15d5998c44f2, removed
	// in d22ba1d6c).
	// WHERE built as a single string for ONE Where() call: GORM's
	// clause.Where wraps any fragment containing "AND"/"OR" in an extra
	// paren pair once there is more than one Where expression to combine
	// (clause/where.go buildExprs), which would diverge from the golden.
	whereSQL := "ms.successful = 0 AND ms.promised = 0" + extraWhere

	var rows []embeddingRow
	tx := db.Table("messages_embeddings me").
		Select("me.msgid, m.fromuser, me.subject_embedding, me.body_embedding, "+
			"ms.groupid, ms.msgtype, ST_Y(ms.point) as lat, ST_X(ms.point) as lng, "+
			"m.subject, ms.arrival").
		Joins("INNER JOIN messages_spatial ms ON ms.msgid = me.msgid").
		Joins("INNER JOIN messages m ON m.id = me.msgid").
		Where(whereSQL, args...)

	if result := tx.Scan(&rows); result.Error != nil {
		return nil, fmt.Errorf("query: %w", result.Error)
	}

	entries := make([]Entry, 0, len(rows))
	msgids := make([]uint64, 0, len(rows))
	for _, r := range rows {
		e, err := decodeEntry(r.Msgid, r.Fromuser, r.Groupid, r.Msgtype, r.Lat, r.Lng, r.Subject, r.Arrival, r.SubjectEmbedding, r.BodyEmbedding)
		if err != nil {
			continue // wrong-sized subject blob: skip
		}
		entries = append(entries, e)
		msgids = append(msgids, e.Msgid)
	}

	groupIDs, err := fetchGroupIDs(msgids)
	if err != nil {
		return nil, err
	}
	itemKeys, err := fetchItemKeys(msgids)
	if err != nil {
		return nil, err
	}
	for i := range entries {
		entries[i].GroupIDs = groupIDs[entries[i].Msgid]
		entries[i].ItemKey = itemKeys[entries[i].Msgid]
	}

	return entries, nil
}

// ItemKeysFor reads the item keys the store would load for these posts.
func (s *Store) ItemKeysFor(msgids []uint64) map[uint64]string {
	keys, _ := fetchItemKeys(msgids)
	return keys
}

// fetchItemKeys maps each msgid to the key of the item the post is about (messages_cleaned_items,
// written by the batch's messages:clean-items). A post without one yet is absent. Like the
// groups, a post's item can arrive after the post is in the store, so Refresh re-reads it for
// every open post. docs/developers/reference/message-items.md.
func fetchItemKeys(msgids []uint64) (map[uint64]string, error) {
	keys := make(map[uint64]string, len(msgids))
	if len(msgids) == 0 {
		return keys, nil
	}

	db := database.DBConn
	if db == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	type itemRow struct {
		Msgid   uint64 `gorm:"column:msgid"`
		Itemkey string `gorm:"column:itemkey"`
	}
	var rows []itemRow
	if err := db.Table("messages_cleaned_items").
		Select("msgid, itemkey").
		Where("msgid IN (?) AND itemkey IS NOT NULL", msgids).
		Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("item keys query: %w", err)
	}
	for _, r := range rows {
		keys[r.Msgid] = r.Itemkey
	}

	return keys, nil
}

// fetchGroupIDs maps each msgid to every group the message is Approved on.
// messages_spatial.groupid names only ONE group per message even when the message
// is Approved on several (rippling adds a messages_groups row per receiving group)
// - see message/groups.go's spatialGroupFilter comment. Search matches a mod's
// group against any of them, not just the one messages_spatial happened to store
// (Discourse 9808/751: a rippled-in post was invisible to ModTools search scoped
// to the receiving group).
//
// Errors are returned, never swallowed: silently returning an empty map would
// scope every entry to its single messages_spatial group and hide rippled-in
// posts from the receiving group's moderators. The callers keep the entries they
// already hold and retry on the next refresh tick.
func fetchGroupIDs(msgids []uint64) (map[uint64][]uint64, error) {
	if len(msgids) == 0 {
		return map[uint64][]uint64{}, nil
	}

	db := database.DBConn
	if db == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	return readGroupIDs(db.Table("messages_groups mg").Where("mg.msgid IN (?)", msgids))
}

// fetchOpenGroupIDs is fetchGroupIDs for every open post. Refresh asks for all of them every two minutes, and
// a join is much quicker than sending 31,000 ids: 0.4s against 2.5s on production for the same 370,000 rows.
func fetchOpenGroupIDs(db *gorm.DB) (map[uint64][]uint64, error) {
	return readGroupIDs(db.Table("messages_spatial ms").
		Joins("INNER JOIN messages_groups mg ON mg.msgid = ms.msgid").
		Where("ms.successful = 0 AND ms.promised = 0"))
}

// readGroupIDs maps the posts of a query on messages_groups, as mg, to the groups they are Approved on.
func readGroupIDs(query *gorm.DB) (map[uint64][]uint64, error) {
	type groupRow struct {
		Msgid   uint64 `gorm:"column:msgid"`
		Groupid uint64 `gorm:"column:groupid"`
	}
	var groupRows []groupRow
	if err := query.Select("mg.msgid, mg.groupid").
		Where("mg.collection = ? AND mg.deleted = 0", utils.COLLECTION_APPROVED).
		Scan(&groupRows).Error; err != nil {
		return nil, fmt.Errorf("groups query: %w", err)
	}

	groupIDs := make(map[uint64][]uint64)
	for _, gr := range groupRows {
		groupIDs[gr.Msgid] = append(groupIDs[gr.Msgid], gr.Groupid)
	}

	return groupIDs, nil
}

// Load reads all embeddings + spatial metadata from DB.
func (s *Store) Load() error {
	entries, err := fetchEntries("")
	if err != nil {
		return err
	}

	s.mu.Lock()
	s.entries = entries
	s.mu.Unlock()

	return nil
}

// Refresh incrementally reconciles the store against the DB instead of
// re-reading every row's BLOBs: it drops entries whose message is no longer
// open, and fetches blobs only for open messages the store doesn't already
// have. This replaces a periodic full Load() (measured at ~3.8s on prod for
// ~109k rows) with a cheap id-only diff plus a small blob fetch.
//
// Falls back to a full Load() if the store is currently empty (startup /
// first tick).
//
// Known limitation: if an existing message's embedding blob is regenerated in
// place (e.g. `embeddings:regenerate` after a model change), Refresh() will
// not pick up the new blob for a msgid it already holds. messages_embeddings
// has no updated-at column suitable for a cheap diff: created_at is DEFAULT
// CURRENT_TIMESTAMP only (no ON UPDATE CURRENT_TIMESTAMP — see migration
// 2026_04_14_000001_create_messages_embeddings_table.php), and
// EmbeddingService::processMessages upserts via INSERT ... ON DUPLICATE KEY
// UPDATE that doesn't touch created_at anyway. In practice
// embeddings:regenerate is followed by an apiv2 restart, which does a full
// Load() and picks up the regenerated blobs.
func (s *Store) Refresh() error {
	if s.Count() == 0 {
		return s.Load()
	}

	db := database.DBConn
	if db == nil {
		return fmt.Errorf("database not initialized")
	}

	var openIds []uint64
	if err := db.Table("messages_embeddings me").
		Joins("INNER JOIN messages_spatial ms ON ms.msgid = me.msgid").
		Where("ms.successful = 0 AND ms.promised = 0").
		Pluck("me.msgid", &openIds).Error; err != nil {
		return fmt.Errorf("refresh id query: %w", err)
	}

	open := make(map[uint64]bool, len(openIds))
	for _, id := range openIds {
		open[id] = true
	}

	s.mu.RLock()
	have := make(map[uint64]bool, len(s.entries))
	for i := range s.entries {
		have[s.entries[i].Msgid] = true
	}
	s.mu.RUnlock()

	var added []uint64
	for _, id := range openIds {
		if !have[id] {
			added = append(added, id)
		}
	}

	var newEntries []Entry
	if len(added) > 0 {
		var err error
		newEntries, err = fetchEntries(" AND me.msgid IN (?)", added)
		if err != nil {
			return fmt.Errorf("refresh fetch new: %w", err)
		}
	}

	// A message's groups change without the message itself changing: a post ripples
	// into a nearby group minutes after approval, while it is already in the store.
	// Re-map the groups for every open message, not just the ones being added, or
	// the receiving group's moderators cannot find the post until the next full
	// Load() (Discourse 9808/751).
	groupIDs, err := fetchOpenGroupIDs(db)
	if err != nil {
		return fmt.Errorf("refresh groups: %w", err)
	}
	itemKeys, err := fetchItemKeys(openIds)
	if err != nil {
		return fmt.Errorf("refresh item keys: %w", err)
	}

	s.mu.Lock()
	kept := make([]Entry, 0, len(s.entries)+len(newEntries))
	for i := range s.entries {
		if open[s.entries[i].Msgid] {
			kept = append(kept, s.entries[i])
		}
	}
	s.entries = append(kept, newEntries...)
	for i := range s.entries {
		s.entries[i].GroupIDs = groupIDs[s.entries[i].Msgid]
		s.entries[i].ItemKey = itemKeys[s.entries[i].Msgid]
	}
	s.mu.Unlock()

	return nil
}

// decodeEntry builds an Entry from raw DB columns. Subject embedding is
// required and must match EmbeddingDim; body embedding is optional and
// silently skipped if the wrong size.
func decodeEntry(msgid, fromuser, groupid uint64, msgtype string, lat, lng float64, subject string, arrival time.Time, subjectBytes, bodyBytes []byte) (Entry, error) {
	if len(subjectBytes) != EmbeddingDim*4 {
		return Entry{}, fmt.Errorf("subject embedding wrong size: %d", len(subjectBytes))
	}

	e := Entry{
		Msgid:    msgid,
		Fromuser: fromuser,
		Groupid:  groupid,
		Msgtype:  msgtype,
		Lat:      lat,
		Lng:      lng,
		Subject:  subject,
		Arrival:  arrival,
	}

	decodeFloats(subjectBytes, e.SubjectVec[:])

	if len(bodyBytes) == EmbeddingDim*4 {
		var body [EmbeddingDim]float32
		decodeFloats(bodyBytes, body[:])
		e.BodyVec = &body
	}

	return e, nil
}

// decodeFloats decodes little-endian float32s from raw bytes into dst.
func decodeFloats(raw []byte, dst []float32) {
	for i := 0; i < len(dst); i++ {
		bits := binary.LittleEndian.Uint32(raw[i*4 : (i+1)*4])
		dst[i] = math.Float32frombits(bits)
	}
}

// DecodeVector decodes a raw subject/body embedding BLOB (EmbeddingDim
// little-endian float32s) into a slice. Used by callers that read an embedding
// straight from the DB (e.g. the similar-posts endpoint when the source message
// is not in the in-memory store).
func DecodeVector(raw []byte) ([]float32, error) {
	if len(raw) != EmbeddingDim*4 {
		return nil, fmt.Errorf("embedding wrong size: %d", len(raw))
	}
	vec := make([]float32, EmbeddingDim)
	decodeFloats(raw, vec)
	return vec, nil
}

// FindByMsgid returns a copy of the store entry for msgid, and whether it was
// found. Used to reuse an already-loaded message's embedding without a DB read.
func (s *Store) FindByMsgid(msgid uint64) (Entry, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for i := range s.entries {
		if s.entries[i].Msgid == msgid {
			return s.entries[i], true
		}
	}
	return Entry{}, false
}

// Evict removes the entry for msgid from the in-memory store, if present, and
// reports whether one was removed. Used when a message's embedding is invalidated
// on edit: the DB row is deleted so the batch re-embeds the new content, but
// Refresh() is presence-keyed (see its "Known limitation") and would otherwise keep
// the STALE blob for a msgid it already holds if the delete+re-embed both land
// between two refresh ticks. Evicting forces the next Refresh to treat the msgid as
// new and reload the regenerated embedding, so vector search stops matching the old
// wording (Discourse 9954).
func (s *Store) Evict(msgid uint64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.entries {
		if s.entries[i].Msgid == msgid {
			s.entries = append(s.entries[:i], s.entries[i+1:]...)
			return true
		}
	}
	return false
}

// StoreSlack is how far outside the area asked for, in degrees, the store still returns a post. It is wider than
// message.VectorSearch keeps, by more than a blurred point can be from the real one: that is what decides, from the
// point that is shown.
const StoreSlack = 0.04

// VectorSearchResult from vector search. SubjectCos and BodyCos are the pure
// per-field cosines; HasBody distinguishes "body exists but cosine is 0" from
// "no body embedding" (BodyCos is 0 in both cases). The caller decides how to
// tier/order results — this struct carries the raw signal.
type VectorSearchResult struct {
	Msgid      uint64    `json:"id"`
	Fromuser   uint64    `json:"-"` // Used to exclude a post's own author from similar results
	Groupid    uint64    `json:"groupid"`
	Msgtype    string    `json:"type"`
	Lat        float64   `json:"lat"`
	Lng        float64   `json:"lng"`
	SubjectCos float32   `json:"subjectCos"`
	BodyCos    float32   `json:"bodyCos"`
	HasBody    bool      `json:"hasBody"`
	Subject    string    `json:"-"` // Used for hybrid keyword scoring, not serialized
	Arrival    time.Time `json:"-"`
	ItemKey    string    `json:"-"` // The post's item key, for item matching; "" when unknown
}

// entryInAnyGroup reports whether e is Approved on any of the requested groups.
// Groupid alone (messages_spatial's single column) only ever names the origin
// group, so a message rippled into another group would otherwise be invisible
// to a search scoped to the receiving group (Discourse 9808/751) - GroupIDs
// carries every group the message is actually Approved on.
func entryInAnyGroup(e *Entry, groupSet map[uint64]bool) bool {
	if groupSet[e.Groupid] {
		return true
	}
	for _, g := range e.GroupIDs {
		if groupSet[g] {
			return true
		}
	}
	return false
}

// Search performs brute-force cosine similarity on every entry and returns the
// top-K by max(subjectCos, bodyCos). Returning both cosines separately lets the
// caller order subject-matches ahead of body-matches (what users expect:
// a literal "table" in the subject should come before a message that only
// mentions "table" in the body).
// allowedIDs, when non-nil, restricts the scan to those msgids - used by browse-scoped
// search to make the top-K selection happen WITHIN the member's feed universe rather than
// filtering afterwards (which would let out-of-feed posts crowd feed posts out of the
// candidate set). nil = no restriction.
func (s *Store) Search(query []float32, limit int, msgtype string, groupids []uint64,
	allowedIDs map[uint64]bool, swlat, swlng, nelat, nelng float32) []VectorSearchResult {

	s.mu.RLock()
	defer s.mu.RUnlock()

	groupSet := make(map[uint64]bool, len(groupids))
	for _, g := range groupids {
		groupSet[g] = true
	}
	hasGroupFilter := len(groupids) > 0
	hasBoxFilter := nelat != 0 || nelng != 0 || swlat != 0 || swlng != 0

	type scored struct {
		idx        int
		subjectCos float32
		bodyCos    float32
		hasBody    bool
		rankScore  float32 // max(subjectCos, bodyCos) — used only for top-K selection
	}

	results := make([]scored, 0, len(s.entries))

	for i := range s.entries {
		e := &s.entries[i]

		if msgtype == "Offer" && e.Msgtype != "Offer" {
			continue
		}
		if msgtype == "Wanted" && e.Msgtype != "Wanted" {
			continue
		}
		if hasGroupFilter && !entryInAnyGroup(e, groupSet) {
			continue
		}
		if allowedIDs != nil && !allowedIDs[e.Msgid] {
			continue
		}
		if hasBoxFilter {
			lat := float32(e.Lat)
			lng := float32(e.Lng)
			if lat < swlat-StoreSlack || lat > nelat+StoreSlack || lng < swlng-StoreSlack || lng > nelng+StoreSlack {
				continue
			}
		}

		var subjectCos float32
		for j := 0; j < EmbeddingDim; j++ {
			subjectCos += query[j] * e.SubjectVec[j]
		}

		rankScore := subjectCos
		var bodyCos float32
		hasBody := e.BodyVec != nil
		if hasBody {
			for j := 0; j < EmbeddingDim; j++ {
				bodyCos += query[j] * e.BodyVec[j]
			}
			if bodyCos > rankScore {
				rankScore = bodyCos
			}
		}

		results = append(results, scored{
			idx: i, subjectCos: subjectCos, bodyCos: bodyCos,
			hasBody: hasBody, rankScore: rankScore,
		})
	}

	// Top-K by rankScore descending (selection sort — fine for N < 1000).
	// Caller re-orders into subject/body tiers; this step only bounds the
	// working set of candidates that are strong on at least one field.
	n := len(results)
	if n > limit {
		n = limit
	}
	for i := 0; i < n; i++ {
		maxIdx := i
		for j := i + 1; j < len(results); j++ {
			if results[j].rankScore > results[maxIdx].rankScore {
				maxIdx = j
			}
		}
		results[i], results[maxIdx] = results[maxIdx], results[i]
	}
	if len(results) > limit {
		results = results[:limit]
	}

	out := make([]VectorSearchResult, len(results))
	for i, r := range results {
		e := &s.entries[r.idx]
		out[i] = VectorSearchResult{
			Msgid:      e.Msgid,
			Fromuser:   e.Fromuser,
			Groupid:    e.Groupid,
			Msgtype:    e.Msgtype,
			Lat:        e.Lat,
			Lng:        e.Lng,
			SubjectCos: r.subjectCos,
			BodyCos:    r.bodyCos,
			HasBody:    r.hasBody,
			Subject:    e.Subject,
			Arrival:    e.Arrival,
			ItemKey:    e.ItemKey,
		}
	}

	return out
}

// tokenizeWords lower-cases s and splits it into a set of alphanumeric words,
// mirroring message.GetWords' tokenisation (without the stopword filter — the
// query words are already filtered). Kept in this package to avoid an import
// cycle with the message package.
func tokenizeWords(s string) map[string]bool {
	fields := strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !((r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'))
	})
	set := make(map[string]bool, len(fields))
	for _, f := range fields {
		set[f] = true
	}
	return set
}

// LexicalMatch returns every open entry whose subject contains ALL of the given
// words (case-insensitive), subject to the same type/group/allowedIDs/bbox
// filters as Search — including the rippled-in groups entryInAnyGroup matches,
// and allowedIDs, the browse-scoped Nearby-feed
// universe restriction, so the lexical guarantee can't surface a post outside
// the viewer's reach that the cosine path would have excluded. This is the
// in-memory replacement for the retired keyword index's exact-match guarantee:
// a post whose subject literally contains the query words is always findable,
// even when its embedding cosine is low (short titles, UK retail terms the
// model misses). O(N × words) over the store — single-digit ms for the ~100k
// open-message store. Words must already be lower-cased.
func (s *Store) LexicalMatch(words []string, msgtype string, groupids []uint64,
	allowedIDs map[uint64]bool, swlat, swlng, nelat, nelng float32) []VectorSearchResult {

	if len(words) == 0 {
		return nil
	}

	return s.scanInScope(msgtype, groupids, allowedIDs, swlat, swlng, nelat, nelng, func(e *Entry) bool {
		// Whole-word match (matching the retired keyword index's semantics, not a
		// substring — so "cat" doesn't match "category"). Tokenise the subject the
		// same way the query words were tokenised: lower-case, split on any
		// non-alphanumeric rune.
		subjectWords := tokenizeWords(e.Subject)
		for _, w := range words {
			if !subjectWords[w] {
				return false
			}
		}
		return true
	})
}

// ItemMatch returns every open entry about the given item (messages_cleaned_items.itemkey), subject
// to the same filters as LexicalMatch. Search uses it to find a post about exactly what was
// searched for whatever its wording, which the embedding can miss ("Aluminium walking frame"
// for "walking frame" scores low on cosine and has no "walking frame" phrase to match).
func (s *Store) ItemMatch(itemKey string, msgtype string, groupids []uint64,
	allowedIDs map[uint64]bool, swlat, swlng, nelat, nelng float32) []VectorSearchResult {

	if itemKey == "" {
		return nil
	}

	return s.scanInScope(msgtype, groupids, allowedIDs, swlat, swlng, nelat, nelng, func(e *Entry) bool {
		return e.ItemKey == itemKey
	})
}

// scanInScope returns the entries that pass Search's type, group, allowedIDs and box filters
// and the given test. Shared so the lexical and item guarantees can never reach a post the
// cosine path would have excluded.
func (s *Store) scanInScope(msgtype string, groupids []uint64, allowedIDs map[uint64]bool,
	swlat, swlng, nelat, nelng float32, match func(e *Entry) bool) []VectorSearchResult {

	s.mu.RLock()
	defer s.mu.RUnlock()

	groupSet := make(map[uint64]bool, len(groupids))
	for _, g := range groupids {
		groupSet[g] = true
	}
	hasGroupFilter := len(groupids) > 0
	hasBoxFilter := nelat != 0 || nelng != 0 || swlat != 0 || swlng != 0

	out := make([]VectorSearchResult, 0, 16)
	for i := range s.entries {
		e := &s.entries[i]

		if msgtype == "Offer" && e.Msgtype != "Offer" {
			continue
		}
		if msgtype == "Wanted" && e.Msgtype != "Wanted" {
			continue
		}
		if hasGroupFilter && !entryInAnyGroup(e, groupSet) {
			continue
		}
		if allowedIDs != nil && !allowedIDs[e.Msgid] {
			continue
		}
		if hasBoxFilter {
			lat := float32(e.Lat)
			lng := float32(e.Lng)
			if lat < swlat-StoreSlack || lat > nelat+StoreSlack || lng < swlng-StoreSlack || lng > nelng+StoreSlack {
				continue
			}
		}
		if !match(e) {
			continue
		}

		out = append(out, VectorSearchResult{
			Msgid:    e.Msgid,
			Fromuser: e.Fromuser,
			Groupid:  e.Groupid,
			Msgtype:  e.Msgtype,
			Lat:      e.Lat,
			Lng:      e.Lng,
			Subject:  e.Subject,
			Arrival:  e.Arrival,
			ItemKey:  e.ItemKey,
		})
	}
	return out
}

// SetEntries replaces the store entries (for testing).
func (s *Store) SetEntries(entries []Entry) {
	s.mu.Lock()
	s.entries = entries
	s.mu.Unlock()
}

// Count returns the number of loaded embeddings.
func (s *Store) Count() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.entries)
}
