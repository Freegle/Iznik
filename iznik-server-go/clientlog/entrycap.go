package clientlog

import (
	"encoding/json"
	"fmt"
	"sort"
	"unicode/utf8"
)

// maxClientEntryBytes is the most one client entry may take in the log. No real entry comes near
// it. api_request entries are left to the cap every log line has (misc.LogClientEntry), as before.
const maxClientEntryBytes = 8 * 1024

// shortValueBytes is what a long field is cut down to when an entry is over the cap.
const shortValueBytes = 1024

// capClientEntry shortens an entry that is over maxClientEntryBytes and leaves any other alone.
// The longest fields are shortened first, so the small ones that say what the entry is (level,
// event_type, timestamp, url) survive.
func capClientEntry(logData map[string]interface{}) {
	if et, _ := logData["event_type"].(string); et == "api_request" {
		return
	}
	if size(logData) <= maxClientEntryBytes {
		return
	}

	type field struct {
		name string
		size int
	}
	var fields []field
	for name, v := range logData {
		fields = append(fields, field{name, size(v)})
	}
	sort.Slice(fields, func(i, j int) bool { return fields[i].size > fields[j].size })

	for _, f := range fields {
		if f.size <= shortValueBytes {
			break
		}
		if s, ok := logData[f.name].(string); ok {
			cut := shortValueBytes
			for cut > 0 && !utf8.RuneStart(s[cut]) {
				cut--
			}
			logData[f.name] = s[:cut] + fmt.Sprintf("...(shortened from %d bytes)", len(s))
		} else {
			logData[f.name] = fmt.Sprintf("...(omitted, %d bytes)", f.size)
		}
		if size(logData) <= maxClientEntryBytes {
			return
		}
	}

	// Many middling fields: keep only what says what the entry was.
	kept := map[string]interface{}{"_shortened": fmt.Sprintf("entry over %d bytes", maxClientEntryBytes)}
	for _, name := range []string{"timestamp", "level", "event_type", "message", "url", "user_id", "trace_id", "session_id"} {
		if v, ok := logData[name]; ok && size(v) <= shortValueBytes {
			kept[name] = v
		}
	}
	for name := range logData {
		delete(logData, name)
	}
	for name, v := range kept {
		logData[name] = v
	}
}

func size(v interface{}) int {
	b, err := json.Marshal(v)
	if err != nil {
		return 0
	}
	return len(b)
}
