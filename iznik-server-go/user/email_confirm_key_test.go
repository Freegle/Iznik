package user

import "testing"

// EmailConfirmKeyTest in iznik-batch, which makes these keys, has the same examples.
func TestParseEmailConfirmKey(t *testing.T) {
	for stored, want := range map[string]EmailConfirmKey{
		"48291234a0-0123456789abcdefghijk": {RequesterID: 48291234},
		"48291234j51234567-0123456789abcd": {RequesterID: 48291234, HolderID: 51234567, MayJoin: true},
		"7a0-0123456789abcdefghijklmnopqr": {RequesterID: 7},
		"4294967295j7-0123456789abcdefghi": {RequesterID: 4294967295, HolderID: 7, MayJoin: true},
		"48291234a51234567-0123456789abcd": {RequesterID: 48291234, HolderID: 51234567},
	} {
		got, ok := ParseEmailConfirmKey(stored)
		if !ok || got != want {
			t.Errorf("%s: got %+v, %v", stored, got, ok)
		}
	}

	for _, stored := range []string{
		"",
		"0123456789abcdef0123456789abcdef", // made before keys named the requester
		"48291234a0123456789abcdef0123456", // made before keys named the account with the address
		"48291234j0123456789abcdef0123456",
		"48291234j0-0123456789abcdefghijk", // "j" names an account
		"48291234j07-0123456789abcdefghij",
		"48291234a07-0123456789abcdefghij",
		"0a0-0123456789abcdefghijklmnopqr",
		"48291234A0-0123456789abcdefghijk",
		"48291234b0-0123456789abcdefghijk",
		"48291234a0-0123456789a", // too little random text
		"48291234a0-0123456789abcdefghijK",
		"48291234a0_0123456789abcdefghijk",
	} {
		if got, ok := ParseEmailConfirmKey(stored); ok {
			t.Errorf("%q should not parse, got %+v", stored, got)
		}
	}
}

func TestEmailConfirmKeyStillHolds(t *testing.T) {
	adds := EmailConfirmKey{RequesterID: 10}
	joins := EmailConfirmKey{RequesterID: 10, HolderID: 20, MayJoin: true}
	moves := EmailConfirmKey{RequesterID: 10, HolderID: 20}

	for _, c := range []struct {
		key  EmailConfirmKey
		now  uint64
		want bool
	}{
		{adds, 0, true}, {adds, 10, true}, {adds, 20, false},
		{joins, 0, true}, {joins, 10, true}, {joins, 20, true}, {joins, 30, false},
		{moves, 0, true}, {moves, 10, true}, {moves, 20, true}, {moves, 30, false},
	} {
		if got := c.key.StillHolds(c.now); got != c.want {
			t.Errorf("%+v with the address on %d: got %v", c.key, c.now, got)
		}
	}
}
