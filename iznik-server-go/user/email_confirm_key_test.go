package user

import "testing"

// EmailConfirmKeyTest in iznik-batch, which makes these keys, has the same examples.
func TestParseEmailConfirmKey(t *testing.T) {
	for stored, want := range map[string]EmailConfirmKey{
		"48291234a0123456789abcdef0123456": {RequesterID: 48291234},
		"48291234j0123456789abcdef0123456": {RequesterID: 48291234, MayJoin: true},
		"7a0123456789abcdef0123456789abcd": {RequesterID: 7},
		"4294967295j0123456789abcdef01234": {RequesterID: 4294967295, MayJoin: true},
	} {
		got, ok := ParseEmailConfirmKey(stored)
		if !ok || got != want {
			t.Errorf("%s: got %+v, %v", stored, got, ok)
		}
	}

	for _, stored := range []string{
		"",
		"0123456789abcdef0123456789abcdef", // made before keys named the requester
		"a0123456789abcdef0123456789abcde",
		"0a0123456789abcdef0123456789abcd",
		"48291234A0123456789abcdef0123456",
		"48291234b0123456789abcdef0123456",
		"48291234a0123",
		"48291234a0123456789abcdef012345z",
	} {
		if got, ok := ParseEmailConfirmKey(stored); ok {
			t.Errorf("%q should not parse, got %+v", stored, got)
		}
	}
}
