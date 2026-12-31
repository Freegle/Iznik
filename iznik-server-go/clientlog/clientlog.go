// Package clientlog handles client-side log entries sent from the browser.
package clientlog

import (
	"encoding/json"
	"strings"
	"sync"
	"time"

	"github.com/freegle/iznik-server-go/misc"
	"github.com/freegle/iznik-server-go/user"
	"github.com/freegle/iznik-server-go/utils"
	"github.com/gofiber/fiber/v2"
)

// inflight counts the async writers so tests can wait for them.
var inflight sync.WaitGroup

var lokiOverride *misc.LokiClient

func currentLoki() *misc.LokiClient {
	if lokiOverride != nil {
		return lokiOverride
	}
	return misc.GetLoki()
}

// LogEntry represents a single client log entry.
type LogEntry struct {
	Timestamp string                 `json:"timestamp"`
	Level     string                 `json:"level"`
	Message   string                 `json:"message"`
	TraceID   string                 `json:"trace_id"`
	SessionID string                 `json:"session_id"`
	URL       string                 `json:"url"`
	UserAgent string                 `json:"user_agent"`
	EventType string                 `json:"event_type,omitempty"`
	PageName  string                 `json:"page_name,omitempty"`
	Action    string                 `json:"action_name,omitempty"`
	Method    string                 `json:"method,omitempty"`
	Path      string                 `json:"path,omitempty"`
	Duration  float64                `json:"duration_ms,omitempty"`
	Status    int                    `json:"status,omitempty"`
	Extra     map[string]interface{} `json:"-"`
}

// ClientLogRequest represents the request body for client logs.
type ClientLogRequest struct {
	Logs []json.RawMessage `json:"logs"`
}

// ReceiveClientLogs handles POST /clientlog endpoint.
// This endpoint accepts client-side log entries and forwards them to Loki.
// Returns 204 No Content on success to minimize response size.
// Errors are silently ignored to avoid showing errors to users.
//
// @Summary Receive client logs
// @Description Accepts client-side log entries for distributed tracing
// @Tags logging
// @Accept json
// @Produce json
// @Param logs body ClientLogRequest true "Client log entries"
// @Success 204 "No Content"
func ReceiveClientLogs(c *fiber.Ctx) error {
	loki := currentLoki()

	// Always return 204 regardless of errors - fire and forget.
	defer func() {
		// Recover from any panics silently.
		recover()
	}()

	// Parse request body.
	var req ClientLogRequest
	if err := c.BodyParser(&req); err != nil {
		// Silent failure - return 204 anyway.
		return c.SendStatus(fiber.StatusNoContent)
	}

	// Per-IP rate limit, counted in entries. The excess is dropped without telling the client, who
	// gets the same 204 as ever, and the first trip in a minute leaves one line in Loki. The
	// values are copies, because the entries are written after the response, when the request
	// buffer may already hold the next request on the connection.
	traceID, sessionID, clientIP := requestFields(c)
	limit := ratePerMin()

	// Flow events have their own, much larger allowance, so a shared address (CGNAT, a school)
	// does not lose funnel data to other traffic, while a client sending nothing but "flow"
	// entries is still limited. Entries over either limit are dropped where they stand, so the
	// batch keeps its order: Loki stamps lines as they are written.
	isFlow := make([]bool, len(req.Logs))
	isAPI := make([]bool, len(req.Logs))
	nFlows := 0
	for i, raw := range req.Logs {
		var probe struct {
			EventType string `json:"event_type"`
		}
		if json.Unmarshal(raw, &probe) == nil {
			switch probe.EventType {
			case "flow":
				isFlow[i] = true
				nFlows++
			case "api_request":
				isAPI[i] = true
			}
		}
	}
	key, now := clientKey(c), time.Now()
	flowLimit := limit * flowLimitMultiple
	keepFlows, flowTripped := flowLimiter.take(key, nFlows, flowLimit, now)
	keepOthers, tripped := defaultLimiter.take(key, len(req.Logs)-nFlows, limit, now)

	// Then the bytes. An entry is counted at the size it will be written, after capClientEntry.
	bytesTripped := false
	kept := req.Logs[:0]
	for i, raw := range req.Logs {
		if isFlow[i] {
			if keepFlows == 0 {
				continue
			}
			keepFlows--
		} else {
			if keepOthers == 0 {
				continue
			}
			keepOthers--
		}

		size := len(raw)
		if !isAPI[i] && size > maxClientEntryBytes {
			size = maxClientEntryBytes
		}
		fits, t := byteLimiter.takeWhole(key, size, bytesPerMin, now)
		bytesTripped = bytesTripped || t
		if fits {
			kept = append(kept, raw)
		}
	}
	req.Logs = kept

	if tripped || flowTripped || bytesTripped {
		loki.LogCustom("clientlog_ratelimit", nil, map[string]interface{}{
			"message":            "clientlog rate limit tripped; excess entries dropped",
			"client_ip":          clientIP,
			"limit_per_min":      limit,
			"flow_limit_per_min": flowLimit,
			"flow_limit_tripped": flowTripped,
			"bytes_per_min":      bytesPerMin,
			"bytes_tripped":      bytesTripped,
			"batch_entries":      len(req.Logs),
		})
	}

	// Get user ID from context if available.
	var userId *uint64
	userIdInJWT, _, _ := user.GetJWTFromRequest(c)
	if userIdInJWT > 0 {
		userId = &userIdInJWT
	}

	// Process each log entry asynchronously.
	logs := req.Logs
	inflight.Add(1)
	utils.SafeGo("clientlog", func() {
		defer inflight.Done()
		processLogs(loki, logs, traceID, sessionID, userId, clientIP)
	})

	return c.SendStatus(fiber.StatusNoContent)
}

// processLogs writes each entry that is a JSON object to Loki, with the trace,
// session, user and address added. Anything else is skipped.
func processLogs(loki *misc.LokiClient, logs []json.RawMessage, traceID string, sessionID string, userId *uint64, clientIP string) {
	for _, rawLog := range logs {
		// Parse into a generic map to preserve all fields.
		var logData map[string]interface{}
		if err := json.Unmarshal(rawLog, &logData); err != nil || logData == nil {
			// A JSON null decodes to a nil map with no error; skip it with anything else that is not an object.
			continue
		}

		// Override trace/session from headers if present.
		if traceID != "" {
			logData["trace_id"] = traceID
		}
		if sessionID != "" {
			logData["session_id"] = sessionID
		}

		// The member is the one the session token names. Old app versions send no token, only the
		// id in the entry; that keeps its label, so Support can still find it, but the line says it
		// was only claimed.
		if userId != nil {
			logData["user_id"] = *userId
		} else if claimed, ok := logData["user_id"]; ok && claimed != nil && claimed != float64(0) && claimed != "" {
			logData["user_id_claimed"] = true
		}

		// Always record the client IP.
		if clientIP != "" {
			logData["client_ip"] = clientIP
		}

		// The labels come from fixed lists (labels.go); the line keeps what the client sent.
		sentLevel, _ := logData["level"].(string)
		sentType, _ := logData["event_type"].(string)

		capClientEntry(logData)

		// Log to Loki with client source.
		loki.LogClientEntry(levelLabel(sentLevel), eventTypeLabel(sentType), logData)
	}
}

// requestFields copies the trace and session headers and the client address out of the request,
// so they stay right after fasthttp has reused its buffer.
func requestFields(c *fiber.Ctx) (traceID, sessionID, clientIP string) {
	return strings.Clone(c.Get("X-Trace-ID")), strings.Clone(c.Get("X-Session-ID")), strings.Clone(c.IP())
}
