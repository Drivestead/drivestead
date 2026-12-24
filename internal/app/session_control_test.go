package app

import (
	"fmt"
	"net/http"
	"testing"
)

const wrongPassword = "not the right passphrase"

// Whoever finds an open session must not be able to push the owner out of
// their other devices or remove their passkeys.
func TestSigningOutOthersNeedsThePassword(t *testing.T) {
	h := newHarness(t)
	h.user("admin", RoleAdmin)
	phone := h.loginRemember("admin")
	open := h.login("admin")
	u, _ := h.srv.db.R.GetUserByUsername(t.Context(), "admin")
	devices, err := h.srv.db.R.ListUserDevices(t.Context(), u.ID)
	if err != nil || len(devices) != 1 {
		t.Fatalf("devices: %v %v", devices, err)
	}
	if _, err := h.srv.db.Write.Exec(`INSERT INTO passkeys (user_id, user_handle, name, credential_id, data, created_at) VALUES (?, x'02', 'k', x'01', '{}', 1)`, u.ID); err != nil {
		t.Fatal(err)
	}
	var passkey int64
	if err := h.srv.db.Read.QueryRow(`SELECT id FROM passkeys`).Scan(&passkey); err != nil {
		t.Fatal(err)
	}
	calls := []struct{ method, path string }{
		{"DELETE", fmt.Sprintf("/api/account/passkeys/%d", passkey)},
		{"DELETE", fmt.Sprintf("/api/account/devices/%d", devices[0].ID)},
		{"POST", "/api/account/devices/revoke-all"},
		{"POST", "/api/account/sessions/revoke-others"},
	}
	for _, c := range calls {
		for _, body := range []any{nil, map[string]string{"password": wrongPassword}} {
			if st, b := open.do(c.method, c.path, body); st != http.StatusUnprocessableEntity {
				t.Errorf("%s %s with %v = %d %s", c.method, c.path, body, st, b)
			}
		}
		h.srv.reauthLimiter.Reset(fmt.Sprint(u.ID))
	}
	if st, _ := phone.do("GET", "/api/vehicles", nil); st != http.StatusOK {
		t.Errorf("the other device was signed out: %d", st)
	}
	var n int
	if h.srv.db.Read.QueryRow(`SELECT count(*) FROM passkeys`).Scan(&n); n != 1 {
		t.Error("the passkey was removed")
	}

	if st, b := open.do(calls[0].method, calls[0].path, map[string]string{"password": testPassword}); st != http.StatusNoContent {
		t.Errorf("remove the passkey with the password: %d %s", st, b)
	}
	if st, b := open.do("POST", "/api/account/sessions/revoke-others", map[string]string{"password": testPassword}); st != http.StatusOK {
		t.Errorf("sign out others with the password: %d %s", st, b)
	}
	if st, _ := phone.do("GET", "/api/vehicles", nil); st != http.StatusUnauthorized {
		t.Errorf("the other device is still signed in: %d", st)
	}
}

// Forgetting the device in use is no more than signing out.
func TestForgettingThisDeviceNeedsNoPassword(t *testing.T) {
	h := newHarness(t)
	h.user("admin", RoleAdmin)
	phone := h.loginRemember("admin")
	u, _ := h.srv.db.R.GetUserByUsername(t.Context(), "admin")
	devices, _ := h.srv.db.R.ListUserDevices(t.Context(), u.ID)
	if st, b := phone.do("DELETE", fmt.Sprintf("/api/account/devices/%d", devices[0].ID), nil); st != http.StatusNoContent {
		t.Errorf("forget this device: %d %s", st, b)
	}
}

func TestSigningInAgainEndsTheOldSession(t *testing.T) {
	h := newHarness(t)
	h.user("admin", RoleAdmin)
	h.user("bob", RoleUser)
	r, _ := http.NewRequest("GET", h.url, nil)
	withCookie := func(c *http.Cookie) int {
		st, _ := (&client{h: h}).req("GET", "/api/vehicles", nil, func(r *http.Request) { r.AddCookie(c) })
		return st
	}
	for _, next := range []string{"bob", "admin"} { // the same account, then another
		c := h.login("bob")
		elsewhere := h.login("bob")
		old := c.http.Jar.Cookies(r.URL)[0]
		if st := withCookie(old); st != http.StatusOK {
			t.Fatalf("before: %d", st)
		}
		// A failed sign-in leaves the session alone.
		c.do("POST", "/api/auth/login", map[string]string{"username": next, "password": wrongPassword})
		if st := withCookie(old); st != http.StatusOK {
			t.Errorf("a failed sign-in ended the session: %d", st)
		}
		if st, b := c.do("POST", "/api/auth/login", map[string]string{"username": next, "password": testPassword}); st != http.StatusOK {
			t.Fatalf("sign in again: %d %s", st, b)
		}
		if st := withCookie(old); st != http.StatusUnauthorized {
			t.Errorf("the replaced session still works after signing in as %s: %d", next, st)
		}
		if st, _ := c.do("GET", "/api/vehicles", nil); st != http.StatusOK {
			t.Errorf("the new session: %d", st)
		}
		if st, _ := elsewhere.do("GET", "/api/vehicles", nil); st != http.StatusOK {
			t.Errorf("a session in another browser ended too: %d", st)
		}
	}
}
