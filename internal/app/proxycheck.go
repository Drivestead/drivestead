package app

import (
	"net/http"
	"net/netip"
	"strings"

	"github.com/Drivestead/drivestead/internal/httpx"
)

// proxyCheckHeaders are echoed back by the proxy check so an admin can see
// exactly what their reverse proxy sends. The app only ever reads the
// client-IP header chosen in DRIVESTEAD_CLIENT_IP_HEADER; the rest are shown
// because a misconfigured proxy often shows up in them first.
var proxyCheckHeaders = []string{
	"X-Forwarded-For", "X-Real-Ip", "Cf-Connecting-Ip", "Cf-Ray",
	"X-Forwarded-Proto", "X-Forwarded-Host", "Forwarded", "Host",
}

type proxyCheckWarning struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type proxyCheckResult struct {
	PeerIP         string              `json:"peer_ip"`
	PeerTrusted    bool                `json:"peer_trusted"`
	ClientIP       string              `json:"client_ip"`
	ClientIPSource string              `json:"client_ip_source"`
	ClientIPHeader string              `json:"client_ip_header"`
	TrustedProxies []string            `json:"trusted_proxies"`
	BaseURL        string              `json:"base_url"`
	Headers        map[string][]string `json:"headers"`
	Warnings       []proxyCheckWarning `json:"warnings"`
}

// handleProxyCheck reports how the app sees the admin's own request through
// the reverse proxy: peer address, resolved client IP and the forwarding
// headers that arrived. Read-only; it reveals nothing beyond the caller's own
// request headers and the proxy settings already in the startup log.
func (s *Server) handleProxyCheck(w http.ResponseWriter, r *http.Request) {
	httpx.JSON(w, http.StatusOK, s.proxyCheck(r))
}

func (s *Server) proxyCheck(r *http.Request) proxyCheckResult {
	res := s.clientIPResolver()
	peer := httpx.PeerAddr(r.RemoteAddr)
	ip, src := res.Resolve(r)

	out := proxyCheckResult{
		PeerIP:         addrString(peer),
		PeerTrusted:    res.IsTrusted(peer),
		ClientIP:       addrString(ip),
		ClientIPSource: src,
		ClientIPHeader: displayHeader(s.cfg.ClientIPHeader),
		TrustedProxies: make([]string, 0, len(s.cfg.TrustedProxies)),
		BaseURL:        s.cfg.BaseURL.String(),
		Headers:        map[string][]string{},
		Warnings:       []proxyCheckWarning{},
	}
	for _, p := range s.cfg.TrustedProxies {
		out.TrustedProxies = append(out.TrustedProxies, p.String())
	}
	for _, k := range proxyCheckHeaders {
		var vals []string
		if k == "Host" {
			if r.Host != "" {
				vals = []string{r.Host}
			}
		} else {
			vals = r.Header.Values(k)
		}
		if len(vals) == 0 {
			continue
		}
		clipped := make([]string, len(vals))
		for i, v := range vals {
			if len(v) > 512 {
				v = v[:512] + "…"
			}
			clipped[i] = v
		}
		out.Headers[displayHeader(k)] = clipped
	}

	warn := func(code, msg string) { out.Warnings = append(out.Warnings, proxyCheckWarning{code, msg}) }
	hasXFF := r.Header.Get("X-Forwarded-For") != ""
	cf := strings.TrimSpace(r.Header.Get("Cf-Connecting-Ip"))

	switch {
	case !out.PeerTrusted && (hasXFF || cf != "" || r.Header.Get("X-Real-Ip") != ""):
		warn("untrusted_proxy",
			"Forwarding headers arrived from "+out.PeerIP+", which is not in DRIVESTEAD_TRUSTED_PROXIES, so they were ignored. If that address is your reverse proxy, add it (or its Docker network) to DRIVESTEAD_TRUSTED_PROXIES.")
	case !out.PeerTrusted && len(s.cfg.TrustedProxies) == 0 && peer.IsValid() && (peer.IsPrivate() || peer.IsLoopback()):
		warn("no_trusted_proxies",
			"DRIVESTEAD_TRUSTED_PROXIES is empty and the request came from a private address. If the app is behind a reverse proxy, every client will share that proxy's IP.")
	}
	if out.PeerTrusted {
		if s.cfg.ClientIPHeader != httpx.HeaderXForwardedFor && (src == httpx.SourceXForwardedFor || src == httpx.SourcePeer) {
			warn("header_missing",
				"DRIVESTEAD_CLIENT_IP_HEADER is "+out.ClientIPHeader+" but that header was missing or invalid, so the app fell back to X-Forwarded-For.")
		}
		if src == httpx.SourcePeer && !hasXFF {
			warn("no_forwarded_for",
				"The request came from a trusted proxy but carried no X-Forwarded-For header, so the proxy's own address is used as the client IP. Configure the proxy to send X-Forwarded-For.")
		} else if ip.IsValid() && res.IsTrusted(ip) {
			warn("client_ip_is_proxy",
				"The resolved client IP "+out.ClientIP+" is itself a trusted proxy. A proxy in front of the app is probably replacing X-Forwarded-For instead of appending to it (Caddy and Traefik do this for peers they don't trust). See docs/REVERSE-PROXY.md for your proxy.")
		}
		if s.cfg.ClientIPHeader == httpx.HeaderXForwardedFor && cf != "" && cf != out.ClientIP {
			warn("cf_mismatch",
				"Cloudflare reports your IP as "+cf+" but the X-Forwarded-For chain resolved to "+out.ClientIP+". Configure the proxy between Cloudflare and the app to trust its upstream (see docs/REVERSE-PROXY.md), or add Cloudflare's ranges to DRIVESTEAD_TRUSTED_PROXIES.")
		}
		if proto := strings.ToLower(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto"))); proto == "http" && s.cfg.BaseURL.Scheme == "https" {
			warn("plain_http",
				"Your proxy reports that this request reached it over plain HTTP. Redirect HTTP to HTTPS at the proxy (the app ignores X-Forwarded-Proto and always uses DRIVESTEAD_BASE_URL).")
		}
	}
	if h := hostOnly(r.Host); h != "" && !strings.EqualFold(h, s.cfg.BaseURL.Hostname()) {
		warn("host_differs",
			"The Host header ("+r.Host+") differs from DRIVESTEAD_BASE_URL. This is harmless, since the app builds every URL from DRIVESTEAD_BASE_URL, but it usually means the proxy isn't passing the original Host.")
	}
	return out
}

func addrString(a netip.Addr) string {
	if !a.IsValid() {
		return ""
	}
	return a.String()
}

// displayHeader turns canonical MIME header keys into their usual spelling.
func displayHeader(k string) string {
	switch k {
	case httpx.HeaderCFConnectingIP:
		return "CF-Connecting-IP"
	case httpx.HeaderXRealIP:
		return "X-Real-IP"
	case "Cf-Ray":
		return "CF-Ray"
	}
	return k
}

func hostOnly(hostport string) string {
	if hostport == "" {
		return ""
	}
	if ap, err := netip.ParseAddrPort(hostport); err == nil {
		return ap.Addr().String()
	}
	if i := strings.LastIndexByte(hostport, ':'); i > 0 && !strings.Contains(hostport[i:], "]") && strings.Count(hostport, ":") == 1 {
		return hostport[:i]
	}
	return strings.Trim(hostport, "[]")
}
