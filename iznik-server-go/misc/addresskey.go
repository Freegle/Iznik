package misc

import "net/netip"

// AddressKey is the form of a client address that limits count against. An IPv6 address becomes
// its /64, because one customer has a whole /64 to pick addresses from; an IPv4 address, or an
// IPv4 address written as IPv6, stays as it is. Anything that does not parse is returned unchanged.
func AddressKey(address string) string {
	addr, err := netip.ParseAddr(address)
	if err != nil {
		return address
	}
	addr = addr.Unmap()
	if addr.Is6() {
		if prefix, err := addr.Prefix(64); err == nil {
			return prefix.String()
		}
	}
	return addr.String()
}
