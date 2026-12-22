package httpx

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
)

func TestRealIP(t *testing.T) {
	trusted := []netip.Prefix{netip.MustParsePrefix("172.18.0.0/16"), netip.MustParsePrefix("10.0.0.1/32")}
	tests := []struct {
		name, remote, xff, want string
	}{
		{"untrusted peer ignores XFF", "203.0.113.9:5555", "1.2.3.4", "203.0.113.9"},
		{"trusted proxy uses XFF", "172.18.0.5:5555", "198.51.100.7", "198.51.100.7"},
		{"spoofed left entries ignored", "172.18.0.5:5555", "6.6.6.6, 198.51.100.7", "198.51.100.7"},
		{"chain of trusted proxies", "172.18.0.5:5555", "198.51.100.7, 10.0.0.1", "198.51.100.7"},
		{"malformed entry stops walk", "172.18.0.5:5555", "198.51.100.7, garbage", "172.18.0.5"},
		{"no XFF from trusted proxy", "172.18.0.5:5555", "", "172.18.0.5"},
		{"ipv4-mapped ipv6", "172.18.0.5:5555", "::ffff:198.51.100.7", "198.51.100.7"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var got string
			h := RealIP(ClientIPResolver{Trusted: trusted}, nil)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { got = ClientIP(r) }))
			r := httptest.NewRequest("GET", "/", nil)
			r.RemoteAddr = tc.remote
			if tc.xff != "" {
				r.Header.Set("X-Forwarded-For", tc.xff)
			}
			h.ServeHTTP(httptest.NewRecorder(), r)
			if got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestRealIPWarnsOnceAboutUntrustedProxy(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&buf, nil))
	h := RealIP(ClientIPResolver{}, log)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	for i := 0; i < 3; i++ {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = "172.18.0.5:5555"
		r.Header.Set("X-Forwarded-For", "198.51.100.7")
		h.ServeHTTP(httptest.NewRecorder(), r)
	}
	if n := strings.Count(buf.String(), "DRIVESTEAD_TRUSTED_PROXIES"); n != 1 {
		t.Fatalf("warning logged %d times, want 1:\n%s", n, buf.String())
	}
}

func TestSecurityHeaders(t *testing.T) {
	h := SecurityHeaders(true)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
	for _, k := range []string{"Content-Security-Policy", "X-Content-Type-Options", "X-Frame-Options", "Referrer-Policy", "Strict-Transport-Security"} {
		if w.Header().Get(k) == "" {
			t.Errorf("missing %s", k)
		}
	}
	csp := w.Header().Get("Content-Security-Policy")
	for _, bad := range []string{"unsafe-inline", "unsafe-eval", "*"} {
		if contains(csp, bad) {
			t.Errorf("CSP must not contain %q: %s", bad, csp)
		}
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
