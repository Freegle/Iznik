package misc

import (
	"encoding/json"
	"regexp"
)

// ourUploadID is the form of every photo id our upload server hands out: "freegletusd-"
// followed by the tus file id.
var ourUploadID = regexp.MustCompile(`^freegletusd-[A-Za-z0-9_-]+$`)

// IsOurUploadID reports whether a photo id sent by a client is one of our own uploads.
// Two old rows on live hold other forms; they are read as before, but no new row may.
func IsOurUploadID(uid string) bool {
	return ourUploadID.MatchString(uid)
}

// ClientMods keeps only the photo settings a member's client may set: a quarter turn
// (rotate) and the flag for an AI illustration (ai). Every other key is dropped rather
// than refused, so an older app that sends something extra still works. Crops and their
// sizes are written only by our own batch. ok is false when the client sent no settings.
func ClientMods(raw []byte) (mods map[string]interface{}, ok bool) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, false
	}

	mods = map[string]interface{}{}
	var in map[string]interface{}
	if json.Unmarshal(raw, &in) != nil {
		return mods, true
	}

	if r, isNum := in["rotate"].(float64); isNum {
		turn := int(r)
		if float64(turn) == r && turn%90 == 0 {
			mods["rotate"] = ((turn % 360) + 360) % 360
		}
	}
	if ai, isBool := in["ai"].(bool); isBool && ai {
		mods["ai"] = true
	}

	return mods, true
}

// ClientModsJSON is ClientMods ready for storing, or nil when the client sent none.
func ClientModsJSON(raw []byte) *string {
	mods, ok := ClientMods(raw)
	if !ok {
		return nil
	}
	b, _ := json.Marshal(mods)
	s := string(b)
	return &s
}

// MergeClientMods lays a client's allowed settings over what is already stored, so a
// crop our batch made is kept. Stored settings that are not a JSON object are replaced.
// It returns nil when the client sent none, meaning leave the stored value alone.
func MergeClientMods(stored string, raw []byte) *string {
	mods, ok := ClientMods(raw)
	if !ok {
		return nil
	}

	// A crop turns with the photo; see Mods.Rotated.
	if r, has := mods["rotate"].(int); has {
		if m, parsed := ParseMods(stored); parsed && m.Crop() != nil && r != m.Rotate {
			stored = m.Rotated(r).JSON()
		}
	}

	out := map[string]interface{}{}
	if stored != "" && json.Unmarshal([]byte(stored), &out) != nil {
		out = map[string]interface{}{}
	}
	if out == nil {
		out = map[string]interface{}{}
	}
	for k, v := range mods {
		out[k] = v
	}

	b, _ := json.Marshal(out)
	s := string(b)
	return &s
}
