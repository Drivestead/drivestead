package offsite

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"syscall"
	"time"
)

// Network limits how the app reaches storage.
type Network struct {
	// PrivateHosts are host names the operator allows to resolve to a private
	// address, such as an egress relay aliased to the storage provider's name
	// on a Docker network, or a NAS on the LAN. Every other name must resolve
	// to a public address. Link-local addresses, which include cloud metadata
	// services, are always refused.
	PrivateHosts []string
}

func (n Network) privateAllowed(host string) bool {
	for _, h := range n.PrivateHosts {
		if strings.EqualFold(h, host) {
			return true
		}
	}
	return false
}

var cgnat = netip.MustParsePrefix("100.64.0.0/10")

// checkAddr refuses addresses an admin-supplied host name must not reach.
// It runs on the resolved address at connect time, so DNS rebinding and
// redirects are covered.
func checkAddr(ip netip.Addr, allowPrivate bool) error {
	ip = ip.Unmap()
	switch {
	case !ip.IsValid(), ip.IsUnspecified(), ip.IsMulticast(), ip.IsLinkLocalUnicast(), ip.IsLinkLocalMulticast():
		return errors.New("the storage endpoint resolves to a blocked address")
	case allowPrivate:
		return nil
	case ip.IsLoopback(), ip.IsPrivate(), cgnat.Contains(ip):
		return ErrBlockedAddress
	}
	return nil
}

type httpsOnly struct{ next http.RoundTripper }

func (h httpsOnly) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Scheme != "https" {
		return nil, errors.New("refusing a connection without TLS")
	}
	return h.next.RoundTrip(r)
}

// transport builds the guarded HTTP transport.
func (n Network) transport() http.RoundTripper {
	dial := func(ctx context.Context, network, address string) (net.Conn, error) {
		host, _, err := net.SplitHostPort(address)
		if err != nil {
			return nil, err
		}
		allow := n.privateAllowed(host)
		d := &net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second,
			Control: func(_, resolved string, _ syscall.RawConn) error {
				ap, err := netip.ParseAddrPort(resolved)
				if err != nil {
					return err
				}
				return checkAddr(ap.Addr(), allow)
			}}
		return d.DialContext(ctx, network, address)
	}
	// Proxy is left nil on purpose: a proxy from the environment would hide
	// the destination address from the check above.
	return httpsOnly{&http.Transport{
		DialContext:           dial,
		TLSClientConfig:       &tls.Config{MinVersion: tls.VersionTLS12},
		TLSHandshakeTimeout:   15 * time.Second,
		ResponseHeaderTimeout: 2 * time.Minute,
		ExpectContinueTimeout: 10 * time.Second,
		IdleConnTimeout:       time.Minute,
		MaxIdleConnsPerHost:   4,
		DisableCompression:    true,
	}}
}
