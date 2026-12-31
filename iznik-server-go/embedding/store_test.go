package embedding

import (
	"encoding/binary"
	"math"
	"testing"
	"time"

	"github.com/freegle/iznik-server-go/database"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func makeVec(seed float32) [EmbeddingDim]float32 {
	var v [EmbeddingDim]float32
	var norm float32
	for i := 0; i < EmbeddingDim; i++ {
		v[i] = seed + float32(i)*0.01
		norm += v[i] * v[i]
	}
	norm = float32(math.Sqrt(float64(norm)))
	for i := 0; i < EmbeddingDim; i++ {
		v[i] /= norm
	}
	return v
}

func vecPtr(v [EmbeddingDim]float32) *[EmbeddingDim]float32 {
	c := v
	return &c
}

func vecToBytes(v [EmbeddingDim]float32) []byte {
	b := make([]byte, EmbeddingDim*4)
	for i := 0; i < EmbeddingDim; i++ {
		binary.LittleEndian.PutUint32(b[i*4:], math.Float32bits(v[i]))
	}
	return b
}

func TestStoreSearch(t *testing.T) {
	s := &Store{}

	sofaVec := makeVec(0.5)
	chairVec := makeVec(0.51) // similar to sofa
	bikeVec := makeVec(5.0)   // different

	s.entries = []Entry{
		{Msgid: 1, Groupid: 100, Msgtype: "Offer", Lat: 51.5, Lng: -0.1, Subject: "OFFER: Sofa", Arrival: time.Now(), SubjectVec: sofaVec},
		{Msgid: 2, Groupid: 100, Msgtype: "Offer", Lat: 51.5, Lng: -0.1, Subject: "OFFER: Chair", Arrival: time.Now(), SubjectVec: chairVec},
		{Msgid: 3, Groupid: 200, Msgtype: "Wanted", Lat: 52.0, Lng: 0.0, Subject: "WANTED: Bike", Arrival: time.Now(), SubjectVec: bikeVec},
	}

	// Search with sofa-like query should return sofa and chair first
	results := s.Search(sofaVec[:], 10, "", nil, nil, 0, 0, 0, 0)
	assert.Len(t, results, 3)
	// Sofa should be first (highest similarity to itself)
	assert.Equal(t, uint64(1), results[0].Msgid)

	// Filter by msgtype
	results = s.Search(sofaVec[:], 10, "Offer", nil, nil, 0, 0, 0, 0)
	assert.Len(t, results, 2)
	for _, r := range results {
		assert.Equal(t, "Offer", r.Msgtype)
	}

	// Filter by groupid
	results = s.Search(sofaVec[:], 10, "", []uint64{200}, nil, 0, 0, 0, 0)
	assert.Len(t, results, 1)
	assert.Equal(t, uint64(3), results[0].Msgid)

	// Filter by bounding box (only London area, excludes bike at 52.0,0.0)
	results = s.Search(sofaVec[:], 10, "", nil, nil, 51.0, -0.5, 51.9, 0.5)
	assert.Len(t, results, 2) // sofa and chair are at 51.5,-0.1

	// Limit results
	results = s.Search(sofaVec[:], 1, "", nil, nil, 0, 0, 0, 0)
	assert.Len(t, results, 1)
	assert.Equal(t, uint64(1), results[0].Msgid) // sofa
}

func TestStoreSearchAllowedIDs(t *testing.T) {
	// Browse-scoped search restricts the scan to the member's feed universe. The
	// allowlist must exclude non-members BEFORE the top-K cut, so a strong match
	// outside the universe (msgid 1, the query vector itself) never crowds out a
	// weaker in-universe match.
	s := &Store{}

	sofaVec := makeVec(0.5)
	chairVec := makeVec(0.51)
	bikeVec := makeVec(5.0)

	s.entries = []Entry{
		{Msgid: 1, Groupid: 100, Msgtype: "Offer", Lat: 51.5, Lng: -0.1, Subject: "OFFER: Sofa", Arrival: time.Now(), SubjectVec: sofaVec},
		{Msgid: 2, Groupid: 100, Msgtype: "Offer", Lat: 51.5, Lng: -0.1, Subject: "OFFER: Chair", Arrival: time.Now(), SubjectVec: chairVec},
		{Msgid: 3, Groupid: 200, Msgtype: "Wanted", Lat: 52.0, Lng: 0.0, Subject: "WANTED: Bike", Arrival: time.Now(), SubjectVec: bikeVec},
	}

	// Universe = {2, 3}: the best match (1) is outside it and must not appear,
	// even with limit 1 (the cut happens within the universe).
	allowed := map[uint64]bool{2: true, 3: true}
	results := s.Search(sofaVec[:], 1, "", nil, allowed, 0, 0, 0, 0)
	assert.Len(t, results, 1)
	assert.Equal(t, uint64(2), results[0].Msgid)

	results = s.Search(sofaVec[:], 10, "", nil, allowed, 0, 0, 0, 0)
	assert.Len(t, results, 2)
	for _, r := range results {
		assert.True(t, allowed[r.Msgid])
	}

	// nil allowlist = no restriction.
	results = s.Search(sofaVec[:], 10, "", nil, nil, 0, 0, 0, 0)
	assert.Len(t, results, 3)
}

func TestStoreLexicalMatchAllowedIDs(t *testing.T) {
	// LexicalMatch is the exact-match guarantee that backs browse-scoped search
	// (restricted to the viewer's Nearby feed universe) alongside the cosine path
	// tested by TestStoreSearchAllowedIDs above. It must apply the same allowedIDs
	// restriction, or a post outside the universe could still surface via the
	// lexical fallback.
	s := &Store{}

	s.entries = []Entry{
		{Msgid: 1, Groupid: 100, Msgtype: "Offer", Lat: 51.5, Lng: -0.1, Subject: "OFFER: Zorbnak sofa in reach"},
		{Msgid: 2, Groupid: 100, Msgtype: "Offer", Lat: 51.5, Lng: -0.1, Subject: "OFFER: Zorbnak sofa out of reach"},
	}

	allowed := map[uint64]bool{1: true}
	results := s.LexicalMatch([]string{"zorbnak"}, "", nil, allowed, 0, 0, 0, 0)
	assert.Len(t, results, 1)
	assert.Equal(t, uint64(1), results[0].Msgid)

	// nil allowlist = no restriction.
	results = s.LexicalMatch([]string{"zorbnak"}, "", nil, nil, 0, 0, 0, 0)
	assert.Len(t, results, 2)
}

func TestStoreSearchSortOrder(t *testing.T) {
	// Verify results are sorted by score even when count <= limit
	s := &Store{}

	vec1 := makeVec(1.0)
	vec2 := makeVec(5.0)  // very different from vec1
	vec3 := makeVec(1.01) // similar to vec1

	s.entries = []Entry{
		{Msgid: 1, Groupid: 100, Msgtype: "Offer", Subject: "A", SubjectVec: vec2}, // low similarity to vec1
		{Msgid: 2, Groupid: 100, Msgtype: "Offer", Subject: "B", SubjectVec: vec3}, // high similarity
		{Msgid: 3, Groupid: 100, Msgtype: "Offer", Subject: "C", SubjectVec: vec1}, // exact match
	}

	// Request limit=10 (more than 3 entries) — all results returned, must still be sorted
	results := s.Search(vec1[:], 10, "", nil, nil, 0, 0, 0, 0)
	assert.Len(t, results, 3)
	// Exact match (msgid 3) should be first
	assert.Equal(t, uint64(3), results[0].Msgid)
	// Similar (msgid 2) should be second
	assert.Equal(t, uint64(2), results[1].Msgid)
	// Different (msgid 1) should be last
	assert.Equal(t, uint64(1), results[2].Msgid)
	// SubjectCos should be descending
	assert.Greater(t, results[0].SubjectCos, results[1].SubjectCos)
	assert.Greater(t, results[1].SubjectCos, results[2].SubjectCos)
}

func TestStoreCount(t *testing.T) {
	s := &Store{}
	assert.Equal(t, 0, s.Count())

	s.entries = make([]Entry, 5)
	assert.Equal(t, 5, s.Count())
}

func TestStoreSetEntries(t *testing.T) {
	s := &Store{}
	assert.Equal(t, 0, s.Count())

	entries := []Entry{
		{Msgid: 10, Groupid: 1, Msgtype: "Offer", Subject: "a"},
		{Msgid: 11, Groupid: 2, Msgtype: "Wanted", Subject: "b"},
	}
	s.SetEntries(entries)
	assert.Equal(t, 2, s.Count())

	// Overwrite with an empty slice — Count must drop back to zero.
	s.SetEntries([]Entry{})
	assert.Equal(t, 0, s.Count())
}

func TestStoreLoadWithoutDB(t *testing.T) {
	// When database.DBConn is nil, Load must fail fast with a clear error
	// rather than panicking. This is the path taken before InitDatabase runs
	// (e.g. in tests that never initialise the DB).
	orig := database.DBConn
	database.DBConn = nil
	defer func() { database.DBConn = orig }()

	s := &Store{}
	err := s.Load()
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "database not initialized")
}

func TestStoreSearchMsgtypeAllReturnsAll(t *testing.T) {
	// An empty msgtype filter ("" — i.e. "any") must NOT filter out anything.
	s := &Store{}
	v := makeVec(1.0)
	s.entries = []Entry{
		{Msgid: 1, Groupid: 100, Msgtype: "Offer", SubjectVec: v},
		{Msgid: 2, Groupid: 100, Msgtype: "Wanted", SubjectVec: v},
		{Msgid: 3, Groupid: 100, Msgtype: "Taken", SubjectVec: v},
	}

	results := s.Search(v[:], 10, "", nil, nil, 0, 0, 0, 0)
	assert.Len(t, results, 3)
}

func TestStoreSearchBoundingBoxTolerance(t *testing.T) {
	// The box filter allows 0.02 degrees of slack on each edge — points just
	// outside the requested box must still come back.
	s := &Store{}
	v := makeVec(1.0)
	s.entries = []Entry{
		{Msgid: 1, Msgtype: "Offer", Lat: 51.515, Lng: -0.105, SubjectVec: v}, // 0.015 outside
		{Msgid: 2, Msgtype: "Offer", Lat: 51.55, Lng: -0.1, SubjectVec: v},    // inside
		{Msgid: 3, Msgtype: "Offer", Lat: 51.6, Lng: 0.1, SubjectVec: v},      // well outside (>0.02)
	}

	// Request box: swlat=51.52 swlng=-0.10 nelat=51.58 nelng=0.00
	results := s.Search(v[:], 10, "", nil, nil, 51.52, -0.10, 51.58, 0.00)
	ids := make(map[uint64]bool, len(results))
	for _, r := range results {
		ids[r.Msgid] = true
	}
	assert.True(t, ids[1], "msgid 1 should be within 0.02 slack")
	assert.True(t, ids[2], "msgid 2 is inside the box")
	assert.False(t, ids[3], "msgid 3 is well outside the slack")
}

func TestStoreSearchEmptyStore(t *testing.T) {
	// Searching an empty store must return an empty slice, not panic.
	s := &Store{}
	v := makeVec(1.0)
	results := s.Search(v[:], 10, "", nil, nil, 0, 0, 0, 0)
	assert.Empty(t, results)
}

func TestVecToBytes(t *testing.T) {
	// Verify our encoding matches what the Go store expects
	vec := makeVec(1.0)
	b := vecToBytes(vec)
	assert.Equal(t, EmbeddingDim*4, len(b))

	// Decode back
	for i := 0; i < EmbeddingDim; i++ {
		bits := binary.LittleEndian.Uint32(b[i*4 : (i+1)*4])
		decoded := math.Float32frombits(bits)
		assert.InDelta(t, vec[i], decoded, 1e-7)
	}
}

// --- Subject + body cosines returned separately for tiering ---

// makeOrthogonalTo returns a unit vector orthogonal to ref. makeVec patterns
// all collapse near the all-ones direction (dot ≈0.97 between any two),
// making them useless as "noise" — we have to Gram-Schmidt against the
// specific reference to get a genuinely zero-cosine vector.
func makeOrthogonalTo(ref [EmbeddingDim]float32) [EmbeddingDim]float32 {
	var v [EmbeddingDim]float32
	for i := 0; i < EmbeddingDim; i++ {
		if i%2 == 0 {
			v[i] = 1.0
		} else {
			v[i] = -1.0
		}
	}
	var dot float32
	for i := 0; i < EmbeddingDim; i++ {
		dot += v[i] * ref[i]
	}
	for i := 0; i < EmbeddingDim; i++ {
		v[i] -= dot * ref[i]
	}
	var norm float32
	for i := 0; i < EmbeddingDim; i++ {
		norm += v[i] * v[i]
	}
	norm = float32(math.Sqrt(float64(norm)))
	for i := 0; i < EmbeddingDim; i++ {
		v[i] /= norm
	}
	return v
}

func TestStoreSearchReturnsBothCosinesSeparately(t *testing.T) {
	// Store exposes subjectCos and bodyCos independently so the caller can
	// tier (subject-matches first, body-matches later) instead of blending.
	s := &Store{}
	query := makeVec(1.0)
	noise := makeOrthogonalTo(query)

	s.entries = []Entry{
		{Msgid: 1, Msgtype: "Offer", Subject: "subject match + body match",
			SubjectVec: query, BodyVec: vecPtr(query)},
		{Msgid: 2, Msgtype: "Offer", Subject: "subject match + noisy body",
			SubjectVec: query, BodyVec: vecPtr(noise)},
		{Msgid: 3, Msgtype: "Offer", Subject: "noisy subject + body match",
			SubjectVec: noise, BodyVec: vecPtr(query)},
	}

	results := s.Search(query[:], 10, "", nil, nil, 0, 0, 0, 0)
	assert.Len(t, results, 3)

	byId := make(map[uint64]VectorSearchResult)
	for _, r := range results {
		byId[r.Msgid] = r
	}

	assert.InDelta(t, float32(1.0), byId[1].SubjectCos, 1e-5)
	assert.InDelta(t, float32(1.0), byId[1].BodyCos, 1e-5)
	assert.True(t, byId[1].HasBody)

	assert.InDelta(t, float32(1.0), byId[2].SubjectCos, 1e-5)
	assert.InDelta(t, float32(0), byId[2].BodyCos, 1e-5,
		"msg 2 body is orthogonal — bodyCos must be near zero")

	assert.InDelta(t, float32(0), byId[3].SubjectCos, 1e-5,
		"msg 3 subject is orthogonal — subjectCos must be near zero")
	assert.InDelta(t, float32(1.0), byId[3].BodyCos, 1e-5)
}

func TestStoreSearchMarksBodyAbsent(t *testing.T) {
	// A bodyless entry must report HasBody=false and BodyCos=0 so the caller
	// never tries to rescue it on body similarity.
	s := &Store{}
	query := makeVec(1.0)

	s.entries = []Entry{
		{Msgid: 1, Msgtype: "Offer", Subject: "subject only", SubjectVec: query, BodyVec: nil},
	}

	results := s.Search(query[:], 10, "", nil, nil, 0, 0, 0, 0)
	assert.Len(t, results, 1)
	assert.InDelta(t, float32(1.0), results[0].SubjectCos, 1e-5)
	assert.False(t, results[0].HasBody)
	assert.Equal(t, float32(0), results[0].BodyCos)
}

func TestStoreSearchTopKUsesMaxOfCosines(t *testing.T) {
	// Top-K candidate selection uses max(subjectCos, bodyCos) so that an
	// entry strong on only one field still reaches the caller, where it can
	// be tiered appropriately.
	s := &Store{}
	query := makeVec(1.0)
	noise := makeOrthogonalTo(query)

	s.entries = []Entry{
		// weak subject, no body — should NOT make top-2
		{Msgid: 1, Msgtype: "Offer", SubjectVec: noise, BodyVec: nil},
		// strong subject, no body — makes top-2
		{Msgid: 2, Msgtype: "Offer", SubjectVec: query, BodyVec: nil},
		// weak subject, strong body — makes top-2 via body
		{Msgid: 3, Msgtype: "Offer", SubjectVec: noise, BodyVec: vecPtr(query)},
	}

	results := s.Search(query[:], 2, "", nil, nil, 0, 0, 0, 0)
	assert.Len(t, results, 2)

	ids := map[uint64]bool{}
	for _, r := range results {
		ids[r.Msgid] = true
	}
	assert.True(t, ids[2], "strong-subject entry should be in top-2")
	assert.True(t, ids[3], "strong-body entry should be in top-2")
	assert.False(t, ids[1], "weak-on-both entry should be dropped")
}

func TestStoreLoadReadsSubjectAndBodyColumns(t *testing.T) {
	// This is a lightweight guard that the Row struct and SQL used by Load()
	// name the new columns. Full integration coverage lives in iznik-batch
	// tests (the Laravel command writes rows, Go reads them back).
	//
	// We can't easily mock GORM DB here without wiring a full sqlmock, so we
	// exercise the parse path via the Load's inner decoder: build a row with
	// both vectors packed, decode, and compare.
	subject := makeVec(1.0)
	body := makeVec(2.0)

	subjectBytes := vecToBytes(subject)
	bodyBytes := vecToBytes(body)

	e, err := decodeEntry(42, 7, 100, "Offer", 51.5, -0.1, "OFFER: Thing", time.Now(), subjectBytes, bodyBytes)
	assert.NoError(t, err)
	assert.Equal(t, uint64(42), e.Msgid)
	assert.Equal(t, uint64(7), e.Fromuser)
	assert.Equal(t, subject, e.SubjectVec)
	assert.NotNil(t, e.BodyVec)
	assert.Equal(t, body, *e.BodyVec)

	// NULL body → BodyVec nil
	e2, err := decodeEntry(43, 7, 100, "Offer", 51.5, -0.1, "OFFER: Bare", time.Now(), subjectBytes, nil)
	assert.NoError(t, err)
	assert.Nil(t, e2.BodyVec)
}

func TestStoreSearchFindsMessageRippledIntoSearchedGroup(t *testing.T) {
	// A message posted on origin group 100 that has also rippled into group
	// 200 gets a messages_groups row (collection=Approved) on group 200, so it
	// is visible to a member browsing group 200 - and to a mod's keyword/ID
	// search there (both check messages_groups). messages_spatial only ever
	// stores ONE groupid per message though (see the comment on
	// message/groups.go's spatialGroupFilter), so a mod of the RECEIVING group
	// (200) must still find the message via ModTools' semantic search
	// (Discourse 9808/751).
	s := &Store{}

	vec := makeVec(0.5)

	// GroupIDs carries every group the message is Approved on (origin + every
	// rippled-in copy); Groupid alone (messages_spatial's single column) would
	// only ever be the origin group.
	s.entries = []Entry{
		{Msgid: 1, Groupid: 100, GroupIDs: []uint64{100, 200}, Msgtype: "Offer", SubjectVec: vec},
	}

	results := s.Search(vec[:], 10, "", []uint64{200}, nil, 0, 0, 0, 0)
	require.Len(t, results, 1, "message rippled into group 200 must be findable when a mod searches that group")
	assert.Equal(t, uint64(1), results[0].Msgid)
}

func TestStoreLexicalMatchFindsMessageRippledIntoSearchedGroup(t *testing.T) {
	// The exact-match guarantee must honour the same group scope as the cosine
	// path (TestStoreSearchFindsMessageRippledIntoSearchedGroup above). A mod of
	// the receiving group 200 searching for a word in the subject must find a
	// message posted on origin group 100 that rippled into 200, even when its
	// cosine is too low for the semantic path to surface it.
	s := &Store{}

	s.entries = []Entry{
		{Msgid: 1, Groupid: 100, GroupIDs: []uint64{100, 200}, Msgtype: "Offer", Subject: "OFFER: Zorbnak sofa"},
		{Msgid: 2, Groupid: 300, GroupIDs: []uint64{300}, Msgtype: "Offer", Subject: "OFFER: Zorbnak table"},
	}

	results := s.LexicalMatch([]string{"zorbnak"}, "", []uint64{200}, nil, 0, 0, 0, 0)
	require.Len(t, results, 1, "message rippled into group 200 must be an exact match when a mod searches that group")
	assert.Equal(t, uint64(1), results[0].Msgid)
}

func TestStoreWordAndItemMatchesKeepTheirPoster(t *testing.T) {
	// Search moves each result to its poster's shown point, so a word or item match needs
	// the poster as much as a cosine match does.
	s := &Store{}
	s.entries = []Entry{
		{Msgid: 1, Fromuser: 77, Groupid: 100, Msgtype: "Offer", Lat: 51.5, Lng: -0.1, Subject: "OFFER: Zorbnak sofa", ItemKey: "sofa"},
	}
	words := s.LexicalMatch([]string{"zorbnak"}, "", nil, nil, 0, 0, 0, 0)
	if assert.Len(t, words, 1) {
		assert.Equal(t, uint64(77), words[0].Fromuser)
	}
	items := s.ItemMatch("sofa", "", nil, nil, 0, 0, 0, 0)
	if assert.Len(t, items, 1) {
		assert.Equal(t, uint64(77), items[0].Fromuser)
	}
}
