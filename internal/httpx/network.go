package httpx

import (
	"net/http"
	"net/netip"
)

// ClientNetwork names the network the client is on, for counting attempts:
// the address itself for IPv4, and the /64 for IPv6, because one IPv6
// connection usually holds a whole /64 and could use a new address each time.
func ClientNetwork(r *http.Request) string { return Network(ClientIP(r)) }

// Network is ClientNetwork for an address in text form. Text that isn't an
// address is returned unchanged.
func Network(ip string) string {
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return ip
	}
	a = a.Unmap().WithZone("")
	if a.Is4() {
		return a.String()
	}
	p, err := a.Prefix(64)
	if err != nil {
		return ip
	}
	return p.String()
}
