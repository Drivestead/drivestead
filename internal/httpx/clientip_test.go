package httpx

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
)

// Addresses used below:
//
//	172.18.0.0/16   Docker network of the reverse proxy (trusted)
//	10.0.0.1        an inner proxy, e.g. cloudflared or a second hop (trusted)
//	173.245.48.10   a Cloudflare edge address, trusted only where the
//	                operator listed Cloudflare's ranges
//	198.51.100.7    the real visitor
//	6.6.6.6         an address an attacker wants to pretend to be
func resolverCase(t *testing.T, res ClientIPResolver, remote string, hdr http.Header) (string, string) {
	t.Helper()
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = remote
	for k, vs := range hdr {
		for _, v := range vs {
			r.Header.Add(k, v)
		}
	}
	ip, src := res.Resolve(r)
	if !ip.IsValid() {
		return "", src
	}
	return ip.String(), src
}

func TestResolverXForwardedFor(t *testing.T) {
	proxies := []netip.Prefix{netip.MustParsePrefix("172.18.0.0/16"), netip.MustParsePrefix("10.0.0.1/32")}
	withCF := append([]netip.Prefix{netip.MustParsePrefix("173.245.48.0/20")}, proxies...)
	tests := []struct {
		name    string
		trusted []netip.Prefix
		remote  string
		hdr     http.Header
		want    string
		src     string
	}{
		// Direct exposure / untrusted peers.
		{"no proxies configured: XFF ignored", nil, "203.0.113.9:1", http.Header{"X-Forwarded-For": {"6.6.6.6"}}, "203.0.113.9", SourcePeer},
		{"untrusted peer: XFF ignored", proxies, "203.0.113.9:1", http.Header{"X-Forwarded-For": {"6.6.6.6"}}, "203.0.113.9", SourcePeer},
		{"untrusted peer: CF header ignored", proxies, "203.0.113.9:1", http.Header{"Cf-Connecting-Ip": {"6.6.6.6"}}, "203.0.113.9", SourcePeer},

		// nginx / NPM / SWAG / Caddy / Traefik appending to XFF.
		{"single proxy", proxies, "172.18.0.5:1", http.Header{"X-Forwarded-For": {"198.51.100.7"}}, "198.51.100.7", SourceXForwardedFor},
		{"client-prepended entries ignored", proxies, "172.18.0.5:1", http.Header{"X-Forwarded-For": {"6.6.6.6, 198.51.100.7"}}, "198.51.100.7", SourceXForwardedFor},
		{"client claims a trusted address", proxies, "172.18.0.5:1", http.Header{"X-Forwarded-For": {"10.0.0.1, 198.51.100.7"}}, "198.51.100.7", SourceXForwardedFor},
		{"two trusted hops", proxies, "172.18.0.5:1", http.Header{"X-Forwarded-For": {"6.6.6.6, 198.51.100.7, 10.0.0.1"}}, "198.51.100.7", SourceXForwardedFor},
		{"split across header lines", proxies, "172.18.0.5:1", http.Header{"X-Forwarded-For": {"6.6.6.6", "198.51.100.7"}}, "198.51.100.7", SourceXForwardedFor},
		{"no XFF from trusted proxy", proxies, "172.18.0.5:1", nil, "172.18.0.5", SourcePeer},
		{"all hops trusted", proxies, "172.18.0.5:1", http.Header{"X-Forwarded-For": {"10.0.0.1"}}, "10.0.0.1", SourceXForwardedFor},
		{"malformed rightmost stops at peer", proxies, "172.18.0.5:1", http.Header{"X-Forwarded-For": {"198.51.100.7, garbage"}}, "172.18.0.5", SourcePeer},
		{"malformed left of client is never reached", proxies, "172.18.0.5:1", http.Header{"X-Forwarded-For": {"garbage, 198.51.100.7"}}, "198.51.100.7", SourceXForwardedFor},
		{"empty entries", proxies, "172.18.0.5:1", http.Header{"X-Forwarded-For": {"198.51.100.7, "}}, "172.18.0.5", SourcePeer},
		{"ipv4 with port", proxies, "172.18.0.5:1", http.Header{"X-Forwarded-For": {"198.51.100.7:4711"}}, "198.51.100.7", SourceXForwardedFor},
		{"bracketed ipv6 with port", proxies, "172.18.0.5:1", http.Header{"X-Forwarded-For": {"[2001:db8::7]:4711"}}, "2001:db8::7", SourceXForwardedFor},
		{"bracketed ipv6", proxies, "172.18.0.5:1", http.Header{"X-Forwarded-For": {"[2001:db8::7]"}}, "2001:db8::7", SourceXForwardedFor},
		{"ipv6 zone dropped", proxies, "172.18.0.5:1", http.Header{"X-Forwarded-For": {"fe80::1%eth0"}}, "fe80::1", SourceXForwardedFor},
		{"ipv4-mapped ipv6", proxies, "172.18.0.5:1", http.Header{"X-Forwarded-For": {"::ffff:198.51.100.7"}}, "198.51.100.7", SourceXForwardedFor},
		{"ipv4-mapped peer is trusted", proxies, "[::ffff:172.18.0.5]:1", http.Header{"X-Forwarded-For": {"198.51.100.7"}}, "198.51.100.7", SourceXForwardedFor},

		// Cloudflare orange cloud -> proxy -> app, operator listed CF ranges.
		{"cloudflare chain", withCF, "172.18.0.5:1", http.Header{"X-Forwarded-For": {"198.51.100.7, 173.245.48.10"}}, "198.51.100.7", SourceXForwardedFor},
		{"cloudflare chain with spoofed prefix", withCF, "172.18.0.5:1", http.Header{"X-Forwarded-For": {"6.6.6.6, 198.51.100.7, 173.245.48.10"}}, "198.51.100.7", SourceXForwardedFor},
		// Without CF ranges the edge address is the client: wrong but safe.
		{"cloudflare chain, ranges not listed", proxies, "172.18.0.5:1", http.Header{"X-Forwarded-For": {"198.51.100.7, 173.245.48.10"}}, "173.245.48.10", SourceXForwardedFor},
		// Cloudflare Tunnel: cloudflared appends the visitor to whatever the
		// visitor sent (cloudflare/cloudflared#1426).
		{"tunnel direct to app", proxies, "10.0.0.1:1", http.Header{"X-Forwarded-For": {"6.6.6.6,7.7.7.7,198.51.100.7"}}, "198.51.100.7", SourceXForwardedFor},
		{"tunnel via proxy", proxies, "172.18.0.5:1", http.Header{"X-Forwarded-For": {"6.6.6.6, 198.51.100.7, 10.0.0.1"}}, "198.51.100.7", SourceXForwardedFor},
		// XFF mode never reads CF-Connecting-IP or X-Real-IP.
		{"XFF mode ignores CF header", proxies, "172.18.0.5:1", http.Header{"X-Forwarded-For": {"198.51.100.7"}, "Cf-Connecting-Ip": {"6.6.6.6"}, "X-Real-Ip": {"6.6.6.6"}}, "198.51.100.7", SourceXForwardedFor},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, src := resolverCase(t, ClientIPResolver{Trusted: tc.trusted}, tc.remote, tc.hdr)
			if got != tc.want || src != tc.src {
				t.Fatalf("got %q (%s), want %q (%s)", got, src, tc.want, tc.src)
			}
		})
	}
}

func TestResolverSingleValueHeaders(t *testing.T) {
	proxies := []netip.Prefix{netip.MustParsePrefix("172.18.0.0/16")}
	cf := ClientIPResolver{Trusted: proxies, Header: HeaderCFConnectingIP}
	xr := ClientIPResolver{Trusted: proxies, Header: HeaderXRealIP}
	tests := []struct {
		name   string
		res    ClientIPResolver
		remote string
		hdr    http.Header
		want   string
		src    string
	}{
		{"cf header from trusted peer", cf, "172.18.0.5:1", http.Header{"Cf-Connecting-Ip": {"198.51.100.7"}, "X-Forwarded-For": {"6.6.6.6"}}, "198.51.100.7", SourceCFConnectingIP},
		{"cf header ipv6", cf, "172.18.0.5:1", http.Header{"Cf-Connecting-Ip": {"2001:db8::7"}}, "2001:db8::7", SourceCFConnectingIP},
		{"cf header from untrusted peer ignored", cf, "203.0.113.9:1", http.Header{"Cf-Connecting-Ip": {"6.6.6.6"}}, "203.0.113.9", SourcePeer},
		{"cf header missing falls back to XFF", cf, "172.18.0.5:1", http.Header{"X-Forwarded-For": {"6.6.6.6, 198.51.100.7"}}, "198.51.100.7", SourceXForwardedFor},
		{"cf header list rejected", cf, "172.18.0.5:1", http.Header{"Cf-Connecting-Ip": {"6.6.6.6, 198.51.100.7"}, "X-Forwarded-For": {"198.51.100.7"}}, "198.51.100.7", SourceXForwardedFor},
		{"cf header repeated rejected", cf, "172.18.0.5:1", http.Header{"Cf-Connecting-Ip": {"6.6.6.6", "198.51.100.7"}}, "172.18.0.5", SourcePeer},
		{"cf header garbage rejected", cf, "172.18.0.5:1", http.Header{"Cf-Connecting-Ip": {"not-an-ip"}}, "172.18.0.5", SourcePeer},
		{"cf mode ignores X-Real-IP", cf, "172.18.0.5:1", http.Header{"X-Real-Ip": {"6.6.6.6"}}, "172.18.0.5", SourcePeer},
		{"x-real-ip from trusted peer", xr, "172.18.0.5:1", http.Header{"X-Real-Ip": {"198.51.100.7"}}, "198.51.100.7", SourceXRealIP},
		{"x-real-ip from untrusted peer ignored", xr, "203.0.113.9:1", http.Header{"X-Real-Ip": {"6.6.6.6"}}, "203.0.113.9", SourcePeer},
		{"x-real-ip mode ignores CF header", xr, "172.18.0.5:1", http.Header{"Cf-Connecting-Ip": {"6.6.6.6"}}, "172.18.0.5", SourcePeer},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, src := resolverCase(t, tc.res, tc.remote, tc.hdr)
			if got != tc.want || src != tc.src {
				t.Fatalf("got %q (%s), want %q (%s)", got, src, tc.want, tc.src)
			}
		})
	}
}
