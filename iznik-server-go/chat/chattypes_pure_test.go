package chat

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestKnownChattypesKeepsKnownTypesOnce(t *testing.T) {
	raw := []string{}
	for i := 0; i < 1000; i++ {
		raw = append(raw, "User2User", "Nonsense", "User2Mod")
	}
	assert.Equal(t, []string{"User2User", "User2Mod"}, knownChattypes(raw))
	assert.Equal(t, []string{}, knownChattypes([]string{"Nonsense"}))
}
