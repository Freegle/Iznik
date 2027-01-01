package clientlog

import "strings"

// Each distinct pair of labels is a separate Loki stream, and Loki refuses new streams past its
// limit, from every source at once. So the labels on a client line come from these short lists;
// whatever the client sent stays in the line itself.

// clientEventTypes is every event_type the website and app send, or have sent in any released
// version. The batch UX reports and ModTools look client lines up by these labels.
var clientEventTypes = map[string]bool{
	"log":                           true,
	"session_start":                 true,
	"sentry_error":                  true,
	"page_view":                     true,
	"action":                        true,
	"api_request":                   true,
	"viewport_resize":               true,
	"orientation_change":            true,
	"modal_open":                    true,
	"modal_close":                   true,
	"flow":                          true,
	"interaction":                   true,
	"api_abandoned":                 true,
	"api_failure_dropped":           true,
	"connection_wait_abandoned":     true,
	"give_posted":                   true,
	"impressions":                   true,
	"microvolunteering":             true,
	"photo_upload":                  true,
	"unhandled_rejection_non_error": true,
}

// eventTypeLabel is the event_type label for what the client sent: "log" when it sent none, the
// type itself when it is one the clients send, and "other" for anything else.
func eventTypeLabel(sent string) string {
	if sent == "" {
		return "log"
	}
	if clientEventTypes[sent] {
		return sent
	}
	return "other"
}

// levelLabel is the level label: debug, info, warn or error, and info for anything else.
func levelLabel(sent string) string {
	switch strings.ToLower(sent) {
	case "debug":
		return "debug"
	case "warn", "warning":
		return "warn"
	case "error":
		return "error"
	default:
		return "info"
	}
}
