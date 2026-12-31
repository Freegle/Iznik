package misc

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/freegle/iznik-server-go/utils"
	"github.com/gofiber/fiber/v2"
	"time"
)

// getClientIP extracts the client IP for a log line, checking proxy headers first for HAProxy
// compatibility. It takes the leading X-Forwarded-For entry, which a client can write, so it is
// right for logs and wrong for anything that decides something from the address: use
// ClientAddress for that.
func getClientIP(c *fiber.Ctx) string {
	// X-Forwarded-For can contain multiple IPs: "client, proxy1, proxy2"
	// The first IP is the original client.
	if xff := c.Get("X-Forwarded-For"); xff != "" {
		ips := strings.Split(xff, ",")
		if clientIP := strings.TrimSpace(ips[0]); clientIP != "" {
			return clientIP
		}
	}

	// X-Real-IP is typically set by nginx/HAProxy.
	if xri := c.Get("X-Real-IP"); xri != "" {
		return strings.TrimSpace(xri)
	}

	// Fall back to Fiber's IP detection.
	return c.IP()
}

// SkipRequestLog reports whether the general request middleware should leave a path out of Loki.
// /clientlog is skipped because its handler writes each entry itself as source="client"; logging
// the POST as well put every batch in twice, once as an api line carrying the whole body.
func SkipRequestLog(path string) bool {
	if path == "/api/online" || strings.HasPrefix(path, "/swagger") {
		return true
	}
	return path == "/api/clientlog" || path == "/apiv2/clientlog"
}

// LokiMiddlewareConfig configures the Loki logging middleware.
type LokiMiddlewareConfig struct {
	Skip func(c *fiber.Ctx) bool
	// GetUserId extracts the user ID from the request context.
	// This is injected to avoid import cycles with the user package.
	GetUserId func(c *fiber.Ctx) *uint64
	// GetUserRole extracts the user's system role from the request context.
	// Returns nil for regular users, or role string for mods/support/admin.
	GetUserRole func(c *fiber.Ctx) *string
}

// NewLokiMiddleware creates a Fiber middleware that logs requests to Loki.
// Logging is done asynchronously to avoid impacting request latency.
func NewLokiMiddleware(config LokiMiddlewareConfig) fiber.Handler {
	loki := GetLoki()

	return func(c *fiber.Ctx) error {
		// Skip if Loki is not enabled
		if !loki.IsEnabled() {
			return c.Next()
		}

		// Skip if configured to skip this request
		if config.Skip != nil && config.Skip(c) {
			return c.Next()
		}

		start := time.Now()

		// Capture request headers before processing (context may be reused).
		requestHeaders := make(map[string]string)
		c.Request().Header.VisitAll(func(key, value []byte) {
			requestHeaders[string(key)] = string(value)
		})

		// Capture request info before c.Next(). These are copies: strings from the context point
		// into the request buffer, which the next request on the connection may reuse before the
		// line below is written.
		method := strings.Clone(c.Method())
		path := strings.Clone(c.Path())
		ip := strings.Clone(getClientIP(c))
		omitBodies := omitBodiesFromLog(path)

		// Capture query parameters.
		queryParams := make(map[string]string)
		c.Request().URI().QueryArgs().VisitAll(func(key, value []byte) {
			queryParams[string(key)] = string(value)
		})

		// Capture request body for POST/PUT/PATCH.
		var requestBody map[string]interface{}
		if method == "POST" || method == "PUT" || method == "PATCH" {
			bodyBytes := c.Body()
			if len(bodyBytes) > 0 {
				_ = json.Unmarshal(bodyBytes, &requestBody)
			}
		}

		// Get user ID from context if available
		var userId *uint64
		if config.GetUserId != nil {
			userId = config.GetUserId(c)
		}

		// Generate unique request_id to correlate API logs with headers logs.
		// Format: timestamp_ms (hex) + random bytes for uniqueness within same ms.
		timestampMs := time.Now().UnixMilli()
		randomBytes := make([]byte, 4)
		rand.Read(randomBytes)
		requestId := fmt.Sprintf("%x%s", timestampMs, hex.EncodeToString(randomBytes))

		// Process request
		err := c.Next()

		// Add X-User-Id header for HAProxy per-user rate limiting.
		if userId != nil {
			c.Set("X-User-Id", fmt.Sprintf("%d", *userId))
		}

		// Add X-User-Role header for HAProxy to exempt mods/support/admin from rate limiting.
		if config.GetUserRole != nil {
			userRole := config.GetUserRole(c)
			if userRole != nil && *userRole != "" {
				c.Set("X-User-Role", *userRole)
			}
		}

		// Capture response headers and status after processing. A handler that
		// returned an error has not written its status yet - fiber's ErrorHandler
		// does that after this middleware returns - so take the status from the
		// error, or every refusal is logged here as a 200.
		statusCode := c.Response().StatusCode()
		if err != nil {
			var fe *fiber.Error
			if errors.As(err, &fe) {
				statusCode = fe.Code
			} else {
				statusCode = fiber.StatusInternalServerError
			}
		}
		responseHeaders := make(map[string]string)
		c.Response().Header.VisitAll(func(key, value []byte) {
			responseHeaders[string(key)] = string(value)
		})

		// Capture response body — but NEVER for a streamed response.
		// Response().Body() on a SetBodyStreamWriter response drains the
		// entire stream into memory first, which silently converts streaming
		// into buffering: the userdump framed endpoint's heartbeat frames
		// never reached the wire (TTFB equalled the whole build time), so the
		// prod LB's 50s idle timeout 504'd every big dump despite them.
		var responseBody map[string]interface{}
		if !c.Response().IsBodyStream() {
			respBodyBytes := c.Response().Body()
			if len(respBodyBytes) > 0 {
				_ = json.Unmarshal(respBodyBytes, &responseBody)
			}
		}

		// Log asynchronously using goroutine to avoid blocking response.
		loki.goroutineWg.Add(1)
		utils.SafeGo("loki request log", func() {
			defer loki.goroutineWg.Done()
			duration := float64(time.Since(start).Milliseconds())

			extra := map[string]string{
				"ip":         ip,
				"request_id": requestId,
			}

			// Include trace headers for distributed tracing correlation.
			if traceId, ok := requestHeaders["X-Trace-Id"]; ok && traceId != "" {
				extra["trace_id"] = traceId
			}
			if sessionId, ok := requestHeaders["X-Session-Id"]; ok && sessionId != "" {
				extra["session_id"] = sessionId
			}
			if clientTimestamp, ok := requestHeaders["X-Client-Timestamp"]; ok && clientTimestamp != "" {
				extra["client_timestamp"] = clientTimestamp
			}

			// Include Freegle logging context headers.
			if freegleSession, ok := requestHeaders["X-Freegle-Session"]; ok && freegleSession != "" {
				extra["freegle_session"] = freegleSession
			}
			if freeglePage, ok := requestHeaders["X-Freegle-Page"]; ok && freeglePage != "" {
				extra["freegle_page"] = freeglePage
			}
			// Joins this api line to the browser's UX flow events for the same flow instance.
			if flowInstance, ok := requestHeaders["X-Freegle-Flow-Instance"]; ok && flowInstance != "" {
				extra["freegle_flow_instance"] = flowInstance
			}
			if freegleModal, ok := requestHeaders["X-Freegle-Modal"]; ok && freegleModal != "" {
				extra["freegle_modal"] = freegleModal
			}
			if freegleSite, ok := requestHeaders["X-Freegle-Site"]; ok && freegleSite != "" {
				extra["freegle_site"] = freegleSite
			}

			// Log with full request/response data, except where omitBodiesFromLog says not to.
			if omitBodies {
				queryParams, requestBody, responseBody = nil, nil, nil
			}
			loki.LogApiRequestFull("v2", method, path, statusCode, duration, userId, extra, queryParams, requestBody, responseBody)

			// Log headers separately (7-day retention for debugging).
			loki.LogApiHeaders("v2", method, path, requestHeaders, responseHeaders, userId, requestId)
		})

		return err
	}
}

// omitBodiesFromLog reports whether the request line for a path leaves out the query, the request
// body and the response body. Gift Aid declarations hold donors' names and home addresses, which
// only Gift Aid volunteers may see, and far more people can read the logs. The line itself stays.
func omitBodiesFromLog(path string) bool {
	path = strings.ToLower(path)
	for _, prefix := range []string{"/api/giftaid", "/apiv2/giftaid"} {
		if path == prefix || strings.HasPrefix(path, prefix+"/") {
			return true
		}
	}
	return false
}
