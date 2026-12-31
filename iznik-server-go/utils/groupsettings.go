package utils

import "encoding/json"

// moderationOnlyGroupSettings are the keys of groups.settings that only a community's moderators
// see. "spammers" holds the worry words, the reply distance and the duplicate checks that decide
// whether a post is held for review.
var moderationOnlyGroupSettings = []string{"spammers"}

// PublicGroupSettings returns a community's settings without the keys only its moderators see.
// Every other key is kept, because the website reads them and treats missing settings as not
// yet loaded. Settings that are empty or not a JSON object are returned as they are.
func PublicGroupSettings(settings json.RawMessage) json.RawMessage {
	if len(settings) == 0 {
		return settings
	}

	var m map[string]json.RawMessage
	if json.Unmarshal(settings, &m) != nil || m == nil {
		return settings
	}

	changed := false
	for _, key := range moderationOnlyGroupSettings {
		if _, ok := m[key]; ok {
			delete(m, key)
			changed = true
		}
	}
	if !changed {
		return settings
	}

	out, err := json.Marshal(m)
	if err != nil {
		return json.RawMessage("{}")
	}
	return out
}
