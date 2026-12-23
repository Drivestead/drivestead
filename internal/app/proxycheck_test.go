package app

import (
	"encoding/json"
	"net/http"
	"testing"
)

func proxyCheckAs(t *testing.T, c *client, hdr map[string]string) proxyCheckResult {
	t.Helper()
	st, b := c.req("GET", "/api/admin/proxy-check", nil, func(r *http.Request) {
		for k, v := range hdr {
			r.Header.Set(k, v)
		}
	})
	if st != http.StatusOK {
		t.Fatalf("proxy-check: %d %s", st, b)
	}
	var out proxyCheckResult
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func hasWarning(r proxyCheckResult, code string) bool {
	for _, w := range r.Warnings {
		if w.Code == code {
			return true
		}
	}
	return false
}

// The test server's peer address is always 127.0.0.1.
func TestProxyCheckUntrustedPeer(t *testing.T) {
	h := newHarness(t)
	admin := h.user("admin", RoleAdmin)
	got := proxyCheckAs(t, admin, map[string]string{"X-Forwarded-For": "6.6.6.6", "CF-Connecting-IP": "6.6.6.6"})
	if got.ClientIP != "127.0.0.1" || got.ClientIPSource != "peer" || got.PeerTrusted {
		t.Fatalf("spoofed headers from an untrusted peer were used: %+v", got)
	}
	if !hasWarning(got, "untrusted_proxy") {
		t.Errorf("missing untrusted_proxy warning: %+v", got.Warnings)
	}
	if got.Headers["X-Forwarded-For"][0] != "6.6.6.6" || got.Headers["CF-Connecting-IP"][0] != "6.6.6.6" {
		t.Errorf("headers not echoed: %+v", got.Headers)
	}
}

func TestProxyCheckTrustedXFF(t *testing.T) {
	h := newHarness(t, map[string]string{"DRIVESTEAD_TRUSTED_PROXIES": "127.0.0.1"})
	admin := h.user("admin", RoleAdmin)
	got := proxyCheckAs(t, admin, map[string]string{"X-Forwarded-For": "6.6.6.6, 198.51.100.7", "CF-Connecting-IP": "6.6.6.6"})
	if got.ClientIP != "198.51.100.7" || got.ClientIPSource != "x-forwarded-for" || !got.PeerTrusted {
		t.Fatalf("got %+v", got)
	}
	if got.ClientIPHeader != "X-Forwarded-For" {
		t.Errorf("header mode %q", got.ClientIPHeader)
	}
	// CF-Connecting-IP disagrees with the chain: hint, but don't use it.
	if !hasWarning(got, "cf_mismatch") {
		t.Errorf("missing cf_mismatch warning: %+v", got.Warnings)
	}

	got = proxyCheckAs(t, admin, nil)
	if got.ClientIP != "127.0.0.1" || !hasWarning(got, "no_forwarded_for") {
		t.Errorf("no XFF: %+v", got)
	}
	got = proxyCheckAs(t, admin, map[string]string{"X-Forwarded-For": "127.0.0.1"})
	if !hasWarning(got, "client_ip_is_proxy") {
		t.Errorf("all-trusted chain: %+v", got.Warnings)
	}
}

func TestProxyCheckCFConnectingIPMode(t *testing.T) {
	h := newHarness(t, map[string]string{"DRIVESTEAD_TRUSTED_PROXIES": "127.0.0.1", "DRIVESTEAD_CLIENT_IP_HEADER": "CF-Connecting-IP"})
	admin := h.user("admin", RoleAdmin)
	got := proxyCheckAs(t, admin, map[string]string{"CF-Connecting-IP": "198.51.100.7", "X-Forwarded-For": "6.6.6.6"})
	if got.ClientIP != "198.51.100.7" || got.ClientIPSource != "cf-connecting-ip" || len(got.Warnings) != 0 {
		t.Fatalf("got %+v", got)
	}
	got = proxyCheckAs(t, admin, map[string]string{"X-Forwarded-For": "198.51.100.7"})
	if got.ClientIP != "198.51.100.7" || got.ClientIPSource != "x-forwarded-for" || !hasWarning(got, "header_missing") {
		t.Errorf("fallback: %+v", got)
	}
}

// The resolved IP is what the audit log records, so a client behind a
// trusted proxy can't plant a fake address by prepending XFF entries.
func TestAuditLogUsesResolvedClientIP(t *testing.T) {
	h := newHarness(t, map[string]string{"DRIVESTEAD_TRUSTED_PROXIES": "127.0.0.1"})
	admin := h.user("admin", RoleAdmin)
	if st, _ := admin.req("POST", "/api/auth/login", map[string]string{"username": "admin", "password": "wrong-password-xxxxxxx"},
		func(r *http.Request) { r.Header.Set("X-Forwarded-For", "6.6.6.6, 198.51.100.7") }); st != http.StatusUnauthorized {
		t.Fatalf("bad login status %d", st)
	}
	_, b := admin.do("GET", "/api/admin/audit", nil)
	var page struct {
		Events []struct {
			IP *string `json:"ip"`
		} `json:"events"`
	}
	if err := json.Unmarshal(b, &page); err != nil {
		t.Fatalf("%v: %s", err, b)
	}
	found := false
	for _, e := range page.Events {
		if e.IP != nil && *e.IP == "6.6.6.6" {
			t.Fatalf("spoofed IP recorded: %s", b)
		}
		if e.IP != nil && *e.IP == "198.51.100.7" {
			found = true
		}
	}
	if !found {
		t.Errorf("resolved IP not in audit log: %s", b)
	}
}
