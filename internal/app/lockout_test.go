package app

import (
	"fmt"
	"net/http"
	"testing"
	"time"
)

// signInFrom tries a password sign-in from a made-up client address.
func (h *harness) signInFrom(ip, name, password string) int {
	h.t.Helper()
	c := &client{h: h}
	st, _ := c.req("POST", "/api/auth/login", map[string]string{"username": name, "password": password},
		func(r *http.Request) { r.Header.Set("X-Forwarded-For", ip) })
	return st
}

func newProxiedHarness(t *testing.T) *harness {
	return newHarness(t, map[string]string{"DRIVESTEAD_TRUSTED_PROXIES": "127.0.0.1"})
}

func TestStrangerCannotLockAnAccount(t *testing.T) {
	h := newProxiedHarness(t)
	h.user("admin", RoleAdmin)
	for range 9 {
		h.signInFrom("198.51.100.7", "admin", "wrong")
	}
	if st := h.signInFrom("198.51.100.7", "admin", testPassword); st != http.StatusTooManyRequests {
		t.Errorf("the guessing network isn't locked: %d", st)
	}
	if st := h.signInFrom("203.0.113.9", "admin", testPassword); st != http.StatusOK {
		t.Errorf("someone else's failures locked the owner out: %d", st)
	}
}

// Guesses from many networks lock the account, but not for a network its
// owner signed in from.
func TestSpreadOutGuessingLocksUnknownNetworksOnly(t *testing.T) {
	h := newProxiedHarness(t)
	h.user("admin", RoleAdmin)
	if st := h.signInFrom("2001:db8:1:2::10", "admin", testPassword); st != http.StatusOK {
		t.Fatalf("first sign-in: %d", st)
	}
	last := map[string]int{}
	for i := range 32 {
		for _, name := range []string{"admin", "nobody"} {
			last[name] = h.signInFrom(fmt.Sprintf("198.51.100.%d", i+1), name, "wrong")
		}
	}
	for name, st := range last {
		if st != http.StatusTooManyRequests {
			t.Errorf("guesses against %s from 32 networks still get %d", name, st)
		}
	}
	if st := h.signInFrom("203.0.113.9", "admin", testPassword); st != http.StatusTooManyRequests {
		t.Errorf("unknown network got in during the lock: %d", st)
	}
	// Same /64, another address.
	if st := h.signInFrom("2001:db8:1:2::99", "admin", testPassword); st != http.StatusOK {
		t.Errorf("the owner's own network is locked: %d", st)
	}
	// A known network still has its own limit.
	var st int
	for range 9 {
		st = h.signInFrom("2001:db8:1:2::99", "admin", "wrong")
	}
	if st != http.StatusTooManyRequests {
		t.Errorf("a known network can guess without limit: %d", st)
	}
}

func TestKnownNetworkExpires(t *testing.T) {
	h := newProxiedHarness(t)
	h.user("admin", RoleAdmin)
	h.signInFrom("203.0.113.9", "admin", testPassword)
	if !h.srv.knownNetwork(t.Context(), " Admin ", "203.0.113.9") {
		t.Fatal("a network just used isn't known")
	}
	if h.srv.knownNetwork(t.Context(), "admin", "203.0.113.10") || h.srv.knownNetwork(t.Context(), "nobody", "203.0.113.9") {
		t.Error("an unused network is known")
	}
	h.srv.now = func() time.Time { return time.Now().Add(knownNetworkWindow + time.Hour) }
	if h.srv.knownNetwork(t.Context(), "admin", "203.0.113.9") {
		t.Error("still known after 90 days")
	}
}

// One IPv6 connection holds a whole /64; changing address must not help.
func TestIPv6AddressesShareALimit(t *testing.T) {
	h := newProxiedHarness(t)
	h.user("admin", RoleAdmin)
	for i := range 21 {
		h.signInFrom(fmt.Sprintf("2001:db8:9:9::%x", i+1), fmt.Sprintf("user%d", i), "wrong")
	}
	if st := h.signInFrom("2001:db8:9:9::ffff", "admin", testPassword); st != http.StatusTooManyRequests {
		t.Errorf("a new address in the same /64 got %d", st)
	}
}
