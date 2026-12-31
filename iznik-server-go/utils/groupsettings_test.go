package utils

import (
	"encoding/json"
	"testing"
)

func TestPublicGroupSettings(t *testing.T) {
	got := string(PublicGroupSettings(json.RawMessage(`{"spammers":{"worrywords":"one,two"},"showchat":1}`)))
	if got != `{"showchat":1}` {
		t.Errorf("got %s", got)
	}

	for _, in := range []string{"", "null", `{"showchat":1}`, `[1]`} {
		if got := string(PublicGroupSettings(json.RawMessage(in))); got != in {
			t.Errorf("%q came back as %q", in, got)
		}
	}
}
