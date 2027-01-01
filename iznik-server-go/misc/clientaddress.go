package misc

import (
	"net"
	"os"
	"strings"

	"github.com/gofiber/fiber/v2"
)

// ClientAddress returns the address of the machine that connected to haproxy. Use it for anything
// that decides something from where a request came from.
//
// It is not c.IP(). main.go sets ProxyHeader to X-Forwarded-For and does not validate it, so c.IP()
// returns the header exactly as sent: a client can write any leading entries, and haproxy only adds
// its own line after them. haproxy sets X-Real-IP to the peer address with set-header, which
// replaces whatever the client sent, so that is the one a client cannot choose. Without it (direct
// access, tests) the answer is the socket peer. Neither is ever read from X-Forwarded-For.
//
// TRUSTED_PROXY_ADDRESSES, when set, lists the addresses or ranges haproxy connects from, separated
// by commas. X-Real-IP is then believed only from those, so a request that reaches the API without
// going through haproxy is judged by its own address. Unset, the header is believed from anyone.
//
// getClientIP in lokiMiddleware.go is for log lines only, and trusts the leading X-Forwarded-For entry.
func ClientAddress(c *fiber.Ctx) string {
	peer := c.Context().RemoteIP()

	if ip := strings.TrimSpace(c.Get("X-Real-IP")); ip != "" && fromTrustedProxy(peer) {
		return ip
	}

	return peer.String()
}

func fromTrustedProxy(peer net.IP) bool {
	list := strings.TrimSpace(os.Getenv("TRUSTED_PROXY_ADDRESSES"))
	if list == "" {
		return true
	}

	for _, entry := range strings.Split(list, ",") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		if strings.Contains(entry, "/") {
			if _, network, err := net.ParseCIDR(entry); err == nil && network.Contains(peer) {
				return true
			}
		} else if ip := net.ParseIP(entry); ip != nil && ip.Equal(peer) {
			return true
		}
	}

	return false
}
