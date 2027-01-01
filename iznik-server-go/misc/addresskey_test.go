package misc

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestAddressKey(t *testing.T) {
	assert.Equal(t, "2001:db8:1:2::/64", AddressKey("2001:db8:1:2::1"))
	assert.Equal(t, "2001:db8:1:2::/64", AddressKey("2001:db8:1:2:ffff:ffff:ffff:ffff"))
	assert.Equal(t, "203.0.113.9", AddressKey("203.0.113.9"))
	assert.Equal(t, "203.0.113.9", AddressKey("::ffff:203.0.113.9"))
	assert.Equal(t, "not an address", AddressKey("not an address"))
}
