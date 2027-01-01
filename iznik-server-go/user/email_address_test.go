package user

import "testing"

func TestSameEmailAddress(t *testing.T) {
	same := [][2]string{
		{"member@example.com", "member@example.com"},
		{"Member@Example.COM", "member@example.com"},
		{" member@example.com ", "member@example.com"},
		{"member@example.com\u200f", "member@example.com"},
		{"mem\u00adber@example.com", "member@example.com"},
	}
	for _, p := range same {
		if !SameEmailAddress(p[0], p[1]) || !SameEmailAddress(p[1], p[0]) {
			t.Errorf("%q and %q should be the same address", p[0], p[1])
		}
	}

	// Each of these pairs is equal to the database, except the last three.
	different := [][2]string{
		{"member@example.com", "member@ex\u00e1mple.com"},
		{"member@example.com", "m\u00e9mber@example.com"},
		{"strasse@example.com", "stra\u00dfe@example.com"},
		{"kelvin@example.com", "\u212aelvin@example.com"},
		{"mem.ber@example.com", "member@example.com"},
		{"member@example.com", "member@examplecom"},
		{"", ""},
	}
	for _, p := range different {
		if SameEmailAddress(p[0], p[1]) || SameEmailAddress(p[1], p[0]) {
			t.Errorf("%q and %q should not be the same address", p[0], p[1])
		}
	}
}
