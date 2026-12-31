package handler

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/stretchr/testify/assert"
)

// The retry loops back off with a real sleep between attempts. Nothing in this file
// is about how long that wait is, only that it happens and stays within range, so
// the whole package records the waits instead of making them: before this, the file
// spent over three seconds asleep.
var recordedBackoffs []time.Duration

// productionRetrySleep is what retrySleep held before the swap below, so a test can
// check that outside the tests the retry loop really sleeps.
var productionRetrySleep func(time.Duration)

func TestMain(m *testing.M) {
	productionRetrySleep = retrySleep
	retrySleep = func(d time.Duration) {
		recordedBackoffs = append(recordedBackoffs, d)
	}
	os.Exit(m.Run())
}

// helper: create a Fiber app with a retry-wrapped test handler.
func testApp(handler fiber.Handler, maxRetries ...int) *fiber.App {
	app := fiber.New()

	n := DefaultMaxRetries
	if len(maxRetries) > 0 {
		n = maxRetries[0]
	}
	app.Get("/test", WithRetryN(n, handler))
	app.Post("/test", WithRetryN(n, handler))

	return app
}

func body(resp *http.Response) string {
	b, _ := io.ReadAll(resp.Body)
	return string(b)
}

// --- isRetryable tests ---

func TestIsRetryable_Nil(t *testing.T) {
	assert.False(t, isRetryable(nil))
}

func TestIsRetryable_ExplicitMarker(t *testing.T) {
	err := Retryable(errors.New("some third-party timeout"))
	assert.True(t, isRetryable(err))
}

func TestIsRetryable_ExplicitMarkerNil(t *testing.T) {
	assert.Nil(t, Retryable(nil))
}

func TestIsRetryable_DeadlockMessage(t *testing.T) {
	assert.True(t, isRetryable(errors.New("Deadlock found when trying to get lock")))
}

func TestIsRetryable_Error1213(t *testing.T) {
	assert.True(t, isRetryable(errors.New("Error 1213: Deadlock")))
}

func TestIsRetryable_HasGoneAway(t *testing.T) {
	assert.True(t, isRetryable(errors.New("MySQL server has gone away")))
}

func TestIsRetryable_LostConnection(t *testing.T) {
	assert.True(t, isRetryable(errors.New("Lost connection to MySQL server during query")))
}

func TestIsRetryable_LockWaitTimeout(t *testing.T) {
	assert.True(t, isRetryable(errors.New("Lock wait timeout exceeded")))
}

func TestIsRetryable_WSREP(t *testing.T) {
	assert.True(t, isRetryable(errors.New("WSREP has not yet prepared node for application use")))
}

func TestIsRetryable_CaseInsensitive(t *testing.T) {
	assert.True(t, isRetryable(errors.New("DEADLOCK FOUND WHEN TRYING TO GET LOCK")))
}

func TestIsRetryable_RegularError(t *testing.T) {
	assert.False(t, isRetryable(errors.New("invalid input")))
}

func TestIsRetryable_FiberError4xx(t *testing.T) {
	// 4xx errors are intentional — never retry.
	assert.False(t, isRetryable(fiber.NewError(400, "bad request")))
	assert.False(t, isRetryable(fiber.NewError(401, "unauthorized")))
	assert.False(t, isRetryable(fiber.NewError(403, "forbidden")))
	assert.False(t, isRetryable(fiber.NewError(404, "not found")))
}

func TestIsRetryable_FiberError5xxWithPattern(t *testing.T) {
	// 5xx with a retryable pattern should retry.
	assert.True(t, isRetryable(fiber.NewError(500, "Deadlock found")))
}

func TestIsRetryable_FiberError5xxWithoutPattern(t *testing.T) {
	// 5xx without a retryable pattern should NOT retry.
	assert.False(t, isRetryable(fiber.NewError(500, "null pointer")))
}

func TestIsRetryable_WrappedRetryable(t *testing.T) {
	// errors.As should unwrap through fmt.Errorf %w.
	inner := Retryable(errors.New("connection reset"))
	wrapped := fmt.Errorf("handler failed: %w", inner)
	assert.True(t, isRetryable(wrapped))
}

// --- Retryable() wrapper tests ---

func TestRetryable_Unwrap(t *testing.T) {
	inner := errors.New("original")
	wrapped := Retryable(inner)
	assert.True(t, errors.Is(wrapped, inner))
}

func TestRetryable_ErrorMessage(t *testing.T) {
	inner := errors.New("service unavailable")
	wrapped := Retryable(inner)
	assert.Equal(t, "service unavailable", wrapped.Error())
}

// --- WithRetry / WithRetryN integration tests ---

func TestRetry_SuccessNoRetry(t *testing.T) {
	var calls int32
	app := testApp(func(c *fiber.Ctx) error {
		atomic.AddInt32(&calls, 1)
		return c.SendString("ok")
	})

	resp, err := app.Test(httptest.NewRequest("GET", "/test", nil))
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)
	assert.Equal(t, "ok", body(resp))
	assert.Equal(t, int32(1), atomic.LoadInt32(&calls))
}

func TestRetry_NonRetryableError(t *testing.T) {
	var calls int32
	app := testApp(func(c *fiber.Ctx) error {
		atomic.AddInt32(&calls, 1)
		return fiber.NewError(400, "bad request")
	})

	resp, _ := app.Test(httptest.NewRequest("GET", "/test", nil))
	assert.Equal(t, 400, resp.StatusCode)
	// Should NOT retry a 400.
	assert.Equal(t, int32(1), atomic.LoadInt32(&calls))
}

func TestRetry_DeadlockThenSuccess(t *testing.T) {
	var calls int32
	app := testApp(func(c *fiber.Ctx) error {
		n := atomic.AddInt32(&calls, 1)
		if n <= 2 {
			return errors.New("Deadlock found when trying to get lock")
		}
		return c.SendString("recovered")
	}, 5)

	resp, err := app.Test(httptest.NewRequest("GET", "/test", nil), 10000)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)
	assert.Equal(t, "recovered", body(resp))
	assert.Equal(t, int32(3), atomic.LoadInt32(&calls))
}

func TestRetry_ExplicitRetryableThenSuccess(t *testing.T) {
	var calls int32
	app := testApp(func(c *fiber.Ctx) error {
		n := atomic.AddInt32(&calls, 1)
		if n == 1 {
			return Retryable(errors.New("third-party 503"))
		}
		return c.SendString("ok")
	}, 3)

	resp, err := app.Test(httptest.NewRequest("GET", "/test", nil), 10000)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)
	assert.Equal(t, int32(2), atomic.LoadInt32(&calls))
}

func TestRetry_AllRetriesExhausted(t *testing.T) {
	var calls int32
	app := testApp(func(c *fiber.Ctx) error {
		atomic.AddInt32(&calls, 1)
		return errors.New("MySQL server has gone away")
	}, 3)

	recordedBackoffs = nil
	resp, _ := app.Test(httptest.NewRequest("GET", "/test", nil), 10000)
	// After 1 initial + 3 retries = 4 calls, should fail.
	assert.Equal(t, 500, resp.StatusCode)
	assert.Equal(t, int32(4), atomic.LoadInt32(&calls))

	// One backoff before each retry, each a jittered wait inside the configured range.
	assert.Len(t, recordedBackoffs, 3)
	for _, d := range recordedBackoffs {
		assert.GreaterOrEqual(t, d, time.Duration(minBackoffMs)*time.Millisecond)
		assert.Less(t, d, time.Duration(maxBackoffMs)*time.Millisecond)
	}
}

func TestRetry_ResponseResetBetweenAttempts(t *testing.T) {
	// Verify the response body from a failed attempt doesn't leak into the
	// successful attempt.
	var calls int32
	app := testApp(func(c *fiber.Ctx) error {
		n := atomic.AddInt32(&calls, 1)
		if n == 1 {
			c.SendString("LEAKED")
			return errors.New("Deadlock found")
		}
		return c.SendString("CLEAN")
	}, 3)

	resp, _ := app.Test(httptest.NewRequest("GET", "/test", nil), 10000)
	assert.Equal(t, 200, resp.StatusCode)
	assert.Equal(t, "CLEAN", body(resp))
}

func TestRetry_StatusCodeResetBetweenAttempts(t *testing.T) {
	// Verify the status code from a failed attempt doesn't leak.
	var calls int32
	app := testApp(func(c *fiber.Ctx) error {
		n := atomic.AddInt32(&calls, 1)
		if n == 1 {
			c.Status(503)
			return Retryable(errors.New("service down"))
		}
		return c.Status(200).SendString("up")
	}, 3)

	resp, _ := app.Test(httptest.NewRequest("GET", "/test", nil), 10000)
	assert.Equal(t, 200, resp.StatusCode)
	assert.Equal(t, "up", body(resp))
}

func TestRetry_DefaultMaxRetries(t *testing.T) {
	// WithRetry uses DefaultMaxRetries (5).
	var calls int32
	app := fiber.New()
	app.Get("/test", WithRetry(func(c *fiber.Ctx) error {
		atomic.AddInt32(&calls, 1)
		return errors.New("Deadlock found")
	}))

	recordedBackoffs = nil
	app.Test(httptest.NewRequest("GET", "/test", nil), 30000)
	// 1 initial + 5 retries = 6 calls.
	assert.Equal(t, int32(6), atomic.LoadInt32(&calls))

	// The default path backs off before every retry too, each wait inside the range,
	// and the waits are jittered rather than one fixed delay: two requests that
	// collided on a deadlock must not retry in lockstep. Five equal waits from a
	// 150-value range would happen about once in five hundred million runs.
	assert.Len(t, recordedBackoffs, DefaultMaxRetries)
	distinct := map[time.Duration]bool{}
	for _, d := range recordedBackoffs {
		assert.GreaterOrEqual(t, d, time.Duration(minBackoffMs)*time.Millisecond)
		assert.Less(t, d, time.Duration(maxBackoffMs)*time.Millisecond)
		distinct[d] = true
	}
	assert.Greater(t, len(distinct), 1, "backoff waits should vary between retries")
}

func TestRetry_ProductionSleepIsTimeSleep(t *testing.T) {
	// The tests above record the waits instead of making them. This pins down that the
	// retry loop the API actually runs does wait.
	assert.Equal(t, reflect.ValueOf(time.Sleep).Pointer(), reflect.ValueOf(productionRetrySleep).Pointer())
}

func TestRetry_ZeroConfigUsesDefault(t *testing.T) {
	// WithRetryN(0, h) should use DefaultMaxRetries.
	var calls int32
	app := fiber.New()
	app.Get("/test", WithRetryN(0, func(c *fiber.Ctx) error {
		atomic.AddInt32(&calls, 1)
		return errors.New("Lock wait timeout exceeded")
	}))

	app.Test(httptest.NewRequest("GET", "/test", nil), 30000)
	assert.Equal(t, int32(DefaultMaxRetries+1), atomic.LoadInt32(&calls))
}

func TestRetry_POSTMethodRetries(t *testing.T) {
	// POST requests should also be retried — matching v1 behaviour where
	// both reads and writes get retry protection.
	var calls int32
	app := testApp(func(c *fiber.Ctx) error {
		n := atomic.AddInt32(&calls, 1)
		if n == 1 {
			return errors.New("Lost connection to MySQL server")
		}
		return c.SendString("ok")
	}, 3)

	resp, _ := app.Test(httptest.NewRequest("POST", "/test", nil), 10000)
	assert.Equal(t, 200, resp.StatusCode)
	assert.Equal(t, int32(2), atomic.LoadInt32(&calls))
}

// --- RetryGroup tests ---

func TestRetryGroup_Get(t *testing.T) {
	var calls int32
	app := fiber.New()
	rg := NewRetryGroup(app.Group("/api"))
	rg.Get("/test", func(c *fiber.Ctx) error {
		n := atomic.AddInt32(&calls, 1)
		if n == 1 {
			return errors.New("Deadlock found")
		}
		return c.SendString("ok")
	})

	resp, _ := app.Test(httptest.NewRequest("GET", "/api/test", nil), 10000)
	assert.Equal(t, 200, resp.StatusCode)
	assert.Equal(t, "ok", body(resp))
	assert.Equal(t, int32(2), atomic.LoadInt32(&calls))
}

func TestRetryGroup_SubGroup(t *testing.T) {
	var calls int32
	app := fiber.New()
	rg := NewRetryGroup(app.Group("/api"))
	sub := rg.Group("/v2")
	sub.Get("/test", func(c *fiber.Ctx) error {
		n := atomic.AddInt32(&calls, 1)
		if n == 1 {
			return errors.New("MySQL server has gone away")
		}
		return c.SendString("ok")
	})

	resp, _ := app.Test(httptest.NewRequest("GET", "/api/v2/test", nil), 10000)
	assert.Equal(t, 200, resp.StatusCode)
	assert.Equal(t, int32(2), atomic.LoadInt32(&calls))
}

func TestRetryGroup_Post(t *testing.T) {
	var calls int32
	app := fiber.New()
	rg := NewRetryGroup(app.Group("/api"))
	rg.Post("/create", func(c *fiber.Ctx) error {
		n := atomic.AddInt32(&calls, 1)
		if n == 1 {
			return errors.New("Deadlock found when trying to get lock")
		}
		return c.Status(201).SendString("created")
	})

	resp, _ := app.Test(httptest.NewRequest("POST", "/api/create", nil), 10000)
	assert.Equal(t, 201, resp.StatusCode)
	assert.Equal(t, "created", body(resp))
	assert.Equal(t, int32(2), atomic.LoadInt32(&calls))
}

func TestRetryGroup_Put(t *testing.T) {
	var calls int32
	app := fiber.New()
	rg := NewRetryGroup(app.Group("/api"))
	rg.Put("/thing", func(c *fiber.Ctx) error {
		n := atomic.AddInt32(&calls, 1)
		if n == 1 {
			return errors.New("Lock wait timeout exceeded")
		}
		return c.SendString("updated")
	})

	resp, _ := app.Test(httptest.NewRequest("PUT", "/api/thing", nil), 10000)
	assert.Equal(t, 200, resp.StatusCode)
	assert.Equal(t, "updated", body(resp))
	assert.Equal(t, int32(2), atomic.LoadInt32(&calls))
}

func TestRetryGroup_Patch(t *testing.T) {
	var calls int32
	app := fiber.New()
	rg := NewRetryGroup(app.Group("/api"))
	rg.Patch("/thing", func(c *fiber.Ctx) error {
		n := atomic.AddInt32(&calls, 1)
		if n == 1 {
			return errors.New("Lost connection to MySQL server during query")
		}
		return c.SendString("patched")
	})

	resp, _ := app.Test(httptest.NewRequest("PATCH", "/api/thing", nil), 10000)
	assert.Equal(t, 200, resp.StatusCode)
	assert.Equal(t, "patched", body(resp))
	assert.Equal(t, int32(2), atomic.LoadInt32(&calls))
}

func TestRetryGroup_Delete(t *testing.T) {
	var calls int32
	app := fiber.New()
	rg := NewRetryGroup(app.Group("/api"))
	rg.Delete("/thing", func(c *fiber.Ctx) error {
		n := atomic.AddInt32(&calls, 1)
		if n == 1 {
			return errors.New("WSREP has not yet prepared node for application use")
		}
		return c.SendStatus(204)
	})

	resp, _ := app.Test(httptest.NewRequest("DELETE", "/api/thing", nil), 10000)
	assert.Equal(t, 204, resp.StatusCode)
	assert.Equal(t, int32(2), atomic.LoadInt32(&calls))
}

// wrapAll wraps every handler in a multi-handler chain with its own retry
// loop. The retry is scoped to the failing handler, not the whole chain:
// middleware that called c.Next() doesn't re-run when the next handler
// recovers on retry. This test documents that scoping.
func TestRetryGroup_MultipleHandlersRetriesAreScoped(t *testing.T) {
	var middlewareCalls, handlerCalls int32
	app := fiber.New()
	rg := NewRetryGroup(app.Group("/api"))
	middleware := func(c *fiber.Ctx) error {
		atomic.AddInt32(&middlewareCalls, 1)
		return c.Next()
	}
	finalHandler := func(c *fiber.Ctx) error {
		n := atomic.AddInt32(&handlerCalls, 1)
		if n == 1 {
			return errors.New("Deadlock found")
		}
		return c.SendString("ok")
	}
	rg.Get("/chain", middleware, finalHandler)

	resp, _ := app.Test(httptest.NewRequest("GET", "/api/chain", nil), 10000)
	assert.Equal(t, 200, resp.StatusCode)
	assert.Equal(t, "ok", body(resp))
	// Middleware runs once, then finalHandler's own retry loop retries the
	// terminal call until it succeeds.
	assert.Equal(t, int32(1), atomic.LoadInt32(&middlewareCalls))
	assert.Equal(t, int32(2), atomic.LoadInt32(&handlerCalls))
}

// A non-retryable error from a grouped route must return immediately — no
// retries, original status code preserved. Regression guard: RetryGroup must
// not silently upgrade 4xx errors to retry behaviour.
func TestRetryGroup_NonRetryableStopsImmediately(t *testing.T) {
	var calls int32
	app := fiber.New()
	rg := NewRetryGroup(app.Group("/api"))
	rg.Post("/bad", func(c *fiber.Ctx) error {
		atomic.AddInt32(&calls, 1)
		return fiber.NewError(422, "validation failed")
	})

	resp, _ := app.Test(httptest.NewRequest("POST", "/api/bad", nil))
	assert.Equal(t, 422, resp.StatusCode)
	assert.Equal(t, int32(1), atomic.LoadInt32(&calls))
}

// A retried request is logged by its address, which must not carry a session token or a key.
func TestRetryLogHidesSecrets(t *testing.T) {
	calls := 0
	app := testApp(func(c *fiber.Ctx) error {
		calls++
		return errors.New("Deadlock found when trying to get lock")
	}, 1)

	r, w, err := os.Pipe()
	assert.NoError(t, err)
	stdout := os.Stdout
	os.Stdout = w
	resp, err := app.Test(httptest.NewRequest("GET", "/test?id=3&jwt=made-up-session-token", nil))
	os.Stdout = stdout
	w.Close()
	printed, _ := io.ReadAll(r)

	assert.NoError(t, err)
	io.Copy(io.Discard, resp.Body)
	assert.Equal(t, 2, calls)
	assert.Contains(t, string(printed), "RETRY")
	assert.Contains(t, string(printed), "/test?id=3")
	assert.NotContains(t, string(printed), "made-up-session-token")
}
