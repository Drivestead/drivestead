package httpx

import (
	"net"
	"net/http"
	"net/netip"
	"strings"
)

// Client-IP header modes accepted by DRIVESTEAD_CLIENT_IP_HEADER, in the canonical
// MIME form that config.Config.ClientIPHeader holds.
const (
	HeaderXForwardedFor  = "X-Forwarded-For"
	HeaderCFConnectingIP = "Cf-Connecting-Ip" // canonical MIME form of CF-Connecting-IP
	HeaderXRealIP        = "X-Real-Ip"        // canonical MIME form of X-Real-IP
)

// Sources reported by Resolve.
const (
	SourcePeer           = "peer"            // TCP peer address (no trusted forwarding info)
	SourceXForwardedFor  = "x-forwarded-for" // rightmost untrusted X-Forwarded-For hop
	SourceCFConnectingIP = "cf-connecting-ip"
	SourceXRealIP        = "x-real-ip"
)

// ClientIPResolver derives the client address of a request.
//
// Forwarding headers are only read when the direct TCP peer is inside one of
// the Trusted prefixes; otherwise the peer address is the client and every
// forwarding header is ignored, so a client talking to the app directly can't
// pick its own IP.
//
// Header selects which header the trusted proxies use:
//
//   - X-Forwarded-For (default): the chain is walked right to left and the
//     first hop that is not itself a trusted proxy is the client. Entries a
//     client prepends are never reached, because each proxy appends to the
//     right. This works unchanged for nginx, Nginx Proxy Manager, SWAG,
//     Caddy, Traefik, Cloudflare (orange cloud) and Cloudflare Tunnel, as
//     long as every proxy in front of the app appends rather than replaces.
//   - CF-Connecting-IP or X-Real-IP: a single-value header set by the
//     outermost proxy. It is used only when the peer is trusted and it holds
//     exactly one valid IP; otherwise the resolver falls back to the
//     X-Forwarded-For walk. Only choose one of these when every request
//     reaches the app through the proxy that sets it, because a trusted proxy
//     that passes the header through unchanged would let clients choose it.
type ClientIPResolver struct {
	Trusted []netip.Prefix
	Header  string // one of the Header* constants; "" means X-Forwarded-For
}

// IsTrusted reports whether a is inside a trusted proxy prefix.
func (c ClientIPResolver) IsTrusted(a netip.Addr) bool {
	if !a.IsValid() {
		return false
	}
	for _, p := range c.Trusted {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

// Resolve returns the client IP for r and where it came from. The address
// is invalid only if RemoteAddr itself can't be parsed (e.g. a unix socket).
func (c ClientIPResolver) Resolve(r *http.Request) (netip.Addr, string) {
	peer := PeerAddr(r.RemoteAddr)
	if !c.IsTrusted(peer) {
		return peer, SourcePeer
	}
	switch c.Header {
	case HeaderCFConnectingIP, HeaderXRealIP:
		if a, ok := singleIPHeader(r.Header, c.Header); ok {
			src := SourceXRealIP
			if c.Header == HeaderCFConnectingIP {
				src = SourceCFConnectingIP
			}
			return a, src
		}
	}
	return c.walkXFF(r.Header, peer)
}

// walkXFF walks X-Forwarded-For right to left from a trusted peer.
func (c ClientIPResolver) walkXFF(h http.Header, peer netip.Addr) (netip.Addr, string) {
	values := h.Values("X-Forwarded-For")
	if len(values) == 0 {
		return peer, SourcePeer
	}
	hops := strings.Split(strings.Join(values, ","), ",")
	ip, src := peer, SourcePeer
	for i := len(hops) - 1; i >= 0; i-- {
		a, ok := parseHop(hops[i])
		if !ok {
			// Malformed entry: stop at the last good hop rather than skip
			// past it, since anything further left is unverifiable.
			break
		}
		ip, src = a, SourceXForwardedFor
		if !c.IsTrusted(a) {
			break
		}
	}
	return ip, src
}

// singleIPHeader returns the header's value if it appears once and holds
// exactly one valid IP address.
func singleIPHeader(h http.Header, name string) (netip.Addr, bool) {
	vals := h.Values(name)
	if len(vals) != 1 || strings.Contains(vals[0], ",") {
		return netip.Addr{}, false
	}
	return parseHop(vals[0])
}

// parseHop parses one forwarding-header entry. Besides a bare address it
// accepts "ip:port" and "[ipv6]:port", which some proxies emit. Zones are
// dropped and IPv4-mapped IPv6 addresses are unmapped.
func parseHop(s string) (netip.Addr, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return netip.Addr{}, false
	}
	if a, err := netip.ParseAddr(s); err == nil {
		return a.WithZone("").Unmap(), true
	}
	if ap, err := netip.ParseAddrPort(s); err == nil {
		return ap.Addr().WithZone("").Unmap(), true
	}
	if strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]") {
		if a, err := netip.ParseAddr(s[1 : len(s)-1]); err == nil {
			return a.WithZone("").Unmap(), true
		}
	}
	return netip.Addr{}, false
}

// PeerAddr parses an http.Request RemoteAddr.
func PeerAddr(remote string) netip.Addr {
	host, _, err := net.SplitHostPort(remote)
	if err != nil {
		host = remote
	}
	a, err := netip.ParseAddr(host)
	if err != nil {
		return netip.Addr{}
	}
	return a.WithZone("").Unmap()
}
