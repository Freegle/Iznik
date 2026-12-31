package main

import (
	"log"
	"os"
	"runtime"
	"strconv"
	"sync"
	"time"

	"github.com/gofiber/fiber/v2"
)

// computeGate bounds how many graph computations run at once.
//
// Every Dijkstra holds maps sized by the reached area — a long drive-mode run
// reaches millions of nodes, hundreds of MB per computation. Concurrency was
// previously unbounded, so on 2026-08-27, when a cron pile-up on the batch
// host turned into a burst of group-proximity calls whose callers had long
// since given up, this process accumulated ~26GB (8.3G RSS + 17.3G swap) of
// concurrent working sets and swapped the host to a standstill, three times
// in one day.
//
// Bounding makes overload QUEUE instead: a waiter is a parked goroutine
// costing a few KB, and at most `slots` working sets exist at any moment.
// There is deliberately no timeout on the wait — timing work out server-side
// converts a slow answer into an error the caller retries, changing nothing;
// a queued caller applies its own patience. The long-wait log line is
// visibility, not enforcement.
//
// ROUTING_MAX_CONCURRENT overrides the slot count (default: NumCPU). Note
// /v1/isochrone fans out one Dijkstra per requested mode inside its one slot,
// so the worst case is slots × modes working sets — still bounded.
var computeGate = newGate(computeSlots())

func computeSlots() int {
	if v := os.Getenv("ROUTING_MAX_CONCURRENT"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 1 {
			return n
		}
		log.Printf("compute gate: ignoring invalid ROUTING_MAX_CONCURRENT=%q", v)
	}
	n := runtime.NumCPU()
	if n < 1 {
		n = 1
	}
	return n
}

type gate chan struct{}

func newGate(n int) gate { return make(gate, n) }

// enter blocks until a computation slot is free. Waits are expected to be
// momentary; anything over 5s means the gate is saturated and is logged so a
// building queue is visible in the log before it is visible as latency.
func (g gate) enter() {
	select {
	case g <- struct{}{}:
		return
	default:
	}
	start := time.Now()
	g <- struct{}{}
	if wait := time.Since(start); wait > 5*time.Second {
		log.Printf("compute gate: waited %.1fs for a slot (%d slots saturated)", wait.Seconds(), cap(g))
	}
}

func (g gate) exit() { <-g }

// gated wraps a handler that runs graph computations so it holds a compute
// slot for the duration of the request. Applied at the route table, so the
// full set of bounded routes is visible in one place.
func gated(h fiber.Handler) fiber.Handler {
	return func(c *fiber.Ctx) error {
		computeGate.enter()
		defer computeGate.exit()
		return h(c)
	}
}

// The external listener takes at most half the compute slots, so requests from
// ModTools can never leave the API's internal calls waiting for all of them.
// The exception is a host with a single slot, where both share it: refusing
// ModTools outright there would leave the map pages with nothing.
var externalGate = newGate(externalSlots(computeSlots()))

func externalSlots(total int) int {
	if total < 2 {
		return 1
	}
	return total / 2
}

// perUserLimiter bounds how much of the external listener one person can use.
// Each person holds at most `hold` compute slots at once; further requests
// wait their turn behind their own earlier ones, so a map page firing several
// requests together still gets every answer. A person with more than `queue`
// requests in flight is answered 429 rather than queued.
type perUserLimiter struct {
	mu    sync.Mutex
	users map[uint64]*userSlots
	hold  int
	queue int
}

type userSlots struct {
	sem      chan struct{}
	inFlight int
}

func newPerUserLimiter(hold, queue int) *perUserLimiter {
	return &perUserLimiter{users: make(map[uint64]*userSlots), hold: hold, queue: queue}
}

// acquire returns false if the person already has `queue` requests in flight.
// Otherwise it waits for one of their slots and returns true; call release
// when done.
func (l *perUserLimiter) acquire(userID uint64) bool {
	l.mu.Lock()
	u := l.users[userID]
	if u == nil {
		u = &userSlots{sem: make(chan struct{}, l.hold)}
		l.users[userID] = u
	}
	if u.inFlight >= l.queue {
		l.mu.Unlock()
		return false
	}
	u.inFlight++
	l.mu.Unlock()
	u.sem <- struct{}{}
	return true
}

func (l *perUserLimiter) release(userID uint64) {
	l.mu.Lock()
	u := l.users[userID]
	l.mu.Unlock()
	<-u.sem
	l.mu.Lock()
	u.inFlight--
	if u.inFlight == 0 {
		delete(l.users, userID)
	}
	l.mu.Unlock()
}

// The ModTools explorer fires up to five requests together and more while a
// slider is dragged; 2 running and 16 in flight leaves room for that.
var externalUsers = newPerUserLimiter(2, 16)

// externalGated is gated for the external listener: the person's own limit
// first, then the external share of the slots, then the shared pool.
func externalGated(h fiber.Handler) fiber.Handler {
	return func(c *fiber.Ctx) error {
		userID, _ := c.Locals("userID").(uint64)
		if !externalUsers.acquire(userID) {
			return fiber.NewError(fiber.StatusTooManyRequests, "too many requests in progress")
		}
		defer externalUsers.release(userID)
		externalGate.enter()
		defer externalGate.exit()
		computeGate.enter()
		defer computeGate.exit()
		return h(c)
	}
}
