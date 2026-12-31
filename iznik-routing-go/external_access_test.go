package main

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

const fairnessPath = "/v1/fairness?lat=51.4545&lng=-2.5879&minutes=5&mode=drive&fairness=0"

func withSpatialAccess(t *testing.T, f func(sessionID, userID uint64) (accessResult, error)) {
	t.Helper()
	prev := spatialAccess
	spatialAccess = f
	t.Cleanup(func() { spatialAccess = prev })
}

func externalStatus(t *testing.T, path, tok string) int {
	t.Helper()
	app := newExternalApp(t)
	sep := "?"
	for _, ch := range path {
		if ch == '?' {
			sep = "&"
		}
	}
	resp, err := app.Test(httptest.NewRequest(http.MethodGet, path+sep+"jwt="+tok, nil), 30000)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.ReadAll(resp.Body)
	return resp.StatusCode
}

func TestExternalAllowsModerator(t *testing.T) {
	withSpatialAccess(t, func(_, _ uint64) (accessResult, error) { return accessModerator, nil })
	if got := externalStatus(t, fairnessPath, makeJWT(t, "12345", "67890")); got != 200 {
		t.Fatalf("moderator: got %d, want 200", got)
	}
}

func TestExternalRefusesPlainMember(t *testing.T) {
	withSpatialAccess(t, func(_, _ uint64) (accessResult, error) { return accessNotModerator, nil })
	if got := externalStatus(t, fairnessPath, makeJWT(t, "12345", "67890")); got != 403 {
		t.Fatalf("plain member: got %d, want 403", got)
	}
}

func TestExternalRefusesUnknownSession(t *testing.T) {
	withSpatialAccess(t, func(_, _ uint64) (accessResult, error) { return accessNoSession, nil })
	if got := externalStatus(t, fairnessPath, makeJWT(t, "12345", "67890")); got != 401 {
		t.Fatalf("no session: got %d, want 401", got)
	}
}

func TestExternalRefusesWhenCheckCannotBeMade(t *testing.T) {
	withSpatialAccess(t, func(_, _ uint64) (accessResult, error) { return accessNoSession, errNoAccessDB })
	if got := externalStatus(t, fairnessPath, makeJWT(t, "12345", "67890")); got != 503 {
		t.Fatalf("no database: got %d, want 503", got)
	}
}

// Routes ModTools does not call are on the internal listener only.
func TestExternalServesOnlyModToolsRoutes(t *testing.T) {
	withSpatialAccess(t, func(_, _ uint64) (accessResult, error) { return accessModerator, nil })
	tok := makeJWT(t, "12345", "67890")
	for _, p := range []string{
		"/v1/isochrone?lat=51.4545&lng=-2.5879&minutes=5",
		"/v1/digest-simulator?lat=51.4545&lng=-2.5879",
		"/v1/posts-for-member?lat=51.4545&lng=-2.5879",
		"/v1/group-actives?groupid=1",
		"/v1/leaf",
	} {
		if got := externalStatus(t, p, tok); got != 404 {
			t.Errorf("%s: got %d, want 404", p, got)
		}
	}
	if got := externalStatus(t, "/v1/groups/list", tok); got == 404 {
		t.Error("/v1/groups/list should be served on the external listener")
	}
}

// The real check against the database: a session of a member who moderates a
// community is let in, the same person without that role is not.
func TestSpatialAccessFromDatabase(t *testing.T) {
	db := ensureGroupsDB()
	if db == nil {
		t.Fatal("this test needs the test database")
	}
	var groupID uint64
	if err := db.QueryRow("SELECT id FROM `groups` LIMIT 1").Scan(&groupID); err != nil {
		t.Fatalf("no group to join: %v", err)
	}
	name := fmt.Sprintf("Spatial Access Test %d", time.Now().UnixNano())
	res, err := db.Exec("INSERT INTO users (fullname, systemrole) VALUES (?, ?)", name, "User")
	if err != nil {
		t.Fatal(err)
	}
	uid64, _ := res.LastInsertId()
	userID := uint64(uid64)
	t.Cleanup(func() { _, _ = db.Exec("DELETE FROM users WHERE id = ?", userID) })
	res, err = db.Exec("INSERT INTO sessions (userid, series, token) VALUES (?, 1, 'spatial-access-test')", userID)
	if err != nil {
		t.Fatal(err)
	}
	sid64, _ := res.LastInsertId()
	sessionID := uint64(sid64)

	if got, err := spatialAccess(sessionID, userID); err != nil || got != accessNotModerator {
		t.Fatalf("plain member: got %v, %v; want not a moderator", got, err)
	}
	if _, err := db.Exec("INSERT INTO memberships (userid, groupid, role, collection) VALUES (?, ?, ?, 'Pending')", userID, groupID, membershipModerator); err != nil {
		t.Fatal(err)
	}
	if got, err := spatialAccess(sessionID, userID); err != nil || got != accessNotModerator {
		t.Fatalf("pending moderator membership: got %v, %v; want not a moderator", got, err)
	}
	if _, err := db.Exec("UPDATE memberships SET collection = 'Approved' WHERE userid = ?", userID); err != nil {
		t.Fatal(err)
	}
	if got, err := spatialAccess(sessionID, userID); err != nil || got != accessModerator {
		t.Fatalf("community moderator: got %v, %v; want moderator", got, err)
	}
	if got, err := spatialAccess(sessionID+1000000, userID); err != nil || got != accessNoSession {
		t.Fatalf("wrong session: got %v, %v; want no session", got, err)
	}
	if _, err := db.Exec("UPDATE users SET deleted = NOW() WHERE id = ?", userID); err != nil {
		t.Fatal(err)
	}
	if got, err := spatialAccess(sessionID, userID); err != nil || got != accessNoSession {
		t.Fatalf("deleted account: got %v, %v; want no session", got, err)
	}
}

// One person holds at most two slots; more requests wait, and past the queue
// limit they are refused, while another person still gets in.
func TestPerUserLimiterHoldsTwoAndRefusesPastQueue(t *testing.T) {
	l := newPerUserLimiter(2, 4)
	if !l.acquire(1) || !l.acquire(1) {
		t.Fatal("first two should be admitted")
	}
	third := make(chan bool, 1)
	fourth := make(chan bool, 1)
	go func() { third <- l.acquire(1) }()
	go func() { fourth <- l.acquire(1) }()
	time.Sleep(50 * time.Millisecond)
	select {
	case <-third:
		t.Fatal("a third request ran while two were running")
	case <-fourth:
		t.Fatal("a fourth request ran while two were running")
	default:
	}
	if l.acquire(1) {
		t.Fatal("a fifth request in flight should be refused")
	}
	if !l.acquire(2) {
		t.Fatal("another person should be admitted")
	}
	l.release(2)
	l.release(1)
	if !<-firstOf(third, fourth) {
		t.Fatal("a waiting request should run once a slot is free")
	}
}

func firstOf(a, b chan bool) chan bool {
	out := make(chan bool, 1)
	var once sync.Once
	for _, c := range []chan bool{a, b} {
		go func(c chan bool) {
			v := <-c
			once.Do(func() { out <- v })
		}(c)
	}
	return out
}

func TestExternalGateIsHalfTheSlots(t *testing.T) {
	for total, want := range map[int]int{1: 1, 2: 1, 3: 1, 8: 4, 20: 10} {
		if got := externalSlots(total); got != want {
			t.Errorf("externalSlots(%d) = %d, want %d", total, got, want)
		}
	}
}
