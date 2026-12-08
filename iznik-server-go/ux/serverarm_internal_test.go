package ux

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
)

// parseServerArms is handed text that encoding/json has already read once, so the config can never
// give it an object that stops part way. Its own error returns are what stop the decoder being asked
// for tokens that are not there. These tests give it text that ends at each place it reads.
func TestParseServerArmsRefusesTextThatEndsBeforeItIsWhole(t *testing.T) {
	for name, raw := range map[string]string{
		"nothing at all":                 ``,
		"an object that stops after one": `{"control":[0,49],`,
		"an arm with no range":           `{"control":`,
	} {
		arms, ok := parseServerArms(json.RawMessage(raw))

		assert.False(t, ok, name)
		assert.Nil(t, arms, name)
	}
}

func TestParseServerArmsStillReadsAWholeObjectInTheOrderItWasWritten(t *testing.T) {
	arms, ok := parseServerArms(json.RawMessage(`{"items":[50,99],"control":[0,49]}`))

	assert.True(t, ok)
	assert.Equal(t, []armRange{{arm: "items", from: 50, to: 99}, {arm: "control", from: 0, to: 49}}, arms)
}

// A row whose arms the code has no branch for would show its change to nobody while both arms were
// counted. ux:experiment create gives "control" and "b" unless it is told the names, so that is the
// row a forgotten --arms leaves.
func TestServerSwitchNamesArmsOnlyWhenEveryArmOfTheRowIsInTheCodesList(t *testing.T) {
	t.Cleanup(SetServerSwitchesForTest(map[string]ServerSwitch{
		"listed":  {Name: "listed", Arms: []string{"control", "button"}},
		"no-arms": {Name: "no-arms"},
	}))

	row := func(names ...string) []armRange {
		out := make([]armRange, 0, len(names))
		for i, n := range names {
			out = append(out, armRange{arm: n, from: i * 50, to: i*50 + 49})
		}

		return out
	}

	assert.True(t, serverSwitchNamesArms("listed", row("control", "button")), "the names in the list")
	assert.True(t, serverSwitchNamesArms("listed", row("button")), "an adopted row with only the winner")
	assert.False(t, serverSwitchNamesArms("listed", row("control", "b")), "the default names from create")
	assert.False(t, serverSwitchNamesArms("listed", row("control", "Button")), "names are matched exactly")
	assert.True(t, serverSwitchNamesArms("no-arms", row("control", "b")), "an entry that lists no arms names none, so any are taken")
	assert.False(t, serverSwitchNamesArms("unlisted", row("control", "button")), "a name the code does not have")
}
