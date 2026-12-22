package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"
)

// staleAdmin returns a client for an admin whose session is an hour old, so
// no step-up is active.
func staleAdmin(t *testing.T, h *harness, name string) *client {
	t.Helper()
	if _, err := h.srv.CreateUser(context.Background(), name, testPassword, "", RoleAdmin); err != nil {
		t.Fatal(err)
	}
	u, _ := h.srv.db.R.GetUserByUsername(context.Background(), name)
	return h.sessionFor(u.ID, h.srv.unix()-3600)
}

func wantStepUp(t *testing.T, what string, st int, body []byte) {
	t.Helper()
	var e struct {
		Code string `json:"code"`
	}
	json.Unmarshal(body, &e)
	if st != http.StatusForbidden || e.Code != codeStepUpRequired {
		t.Errorf("%s without step-up: %d %s, want 403 %s", what, st, body, codeStepUpRequired)
	}
}

func TestAdminActionsNeedStepUp(t *testing.T) {
	h := newHarness(t)
	h.user("first", RoleAdmin)
	h.user("bob", RoleUser)
	b, _ := h.srv.db.R.GetUserByUsername(context.Background(), "bob")
	admin := staleAdmin(t, h, "admin")

	gated := []struct {
		method, path string
		body         any
	}{
		{"GET", "/api/admin/backup", nil},
		{"POST", "/api/admin/users", map[string]string{"username": "eve", "password": testPassword, "role": "admin"}},
		{"PATCH", fmt.Sprintf("/api/admin/users/%d", b.ID), map[string]string{"role": "admin"}},
		{"PATCH", fmt.Sprintf("/api/admin/users/%d", b.ID), map[string]string{"password": "a brand new long passphrase"}},
		{"PATCH", fmt.Sprintf("/api/admin/users/%d", b.ID), map[string]bool{"reset_mfa": true}},
		{"PATCH", fmt.Sprintf("/api/admin/users/%d", b.ID), map[string]bool{"disabled": false}},
		{"DELETE", fmt.Sprintf("/api/admin/users/%d", b.ID), nil},
		{"POST", "/api/admin/api-keys", map[string]any{"name": "k", "scope": "read", "user_id": b.ID, "expires_in_days": 7}},
		{"PUT", "/api/admin/settings/smtp", map[string]any{"enabled": false}},
		{"PUT", "/api/admin/settings/api", map[string]bool{"enabled": true}},
	}
	for _, g := range gated {
		st, body := admin.do(g.method, g.path, g.body)
		wantStepUp(t, g.method+" "+g.path, st, body)
	}
	st, body := admin.req("POST", "/api/admin/restore", nil, func(r *http.Request) { r.Header.Set("Content-Type", "application/gzip") })
	wantStepUp(t, "restore", st, body)

	// Reducing access stays instant.
	if st, b := admin.do("PATCH", fmt.Sprintf("/api/admin/users/%d", b.ID), map[string]bool{"disabled": true}); st != 200 {
		t.Errorf("disable without step-up: %d %s", st, b)
	}
	if st, b := admin.do("PUT", "/api/admin/settings/api", map[string]bool{"enabled": false}); st != 200 {
		t.Errorf("API off without step-up: %d %s", st, b)
	}

	// Status, wrong password, right password.
	var status stepUpStatus
	_, sb := admin.do("GET", "/api/admin/step-up", nil)
	json.Unmarshal(sb, &status)
	if status.Active || !status.NeedPassword {
		t.Fatalf("status before: %+v", status)
	}
	if st, _ := admin.do("POST", "/api/admin/step-up", map[string]string{"password": "not the password at all"}); st != http.StatusUnprocessableEntity {
		t.Fatalf("wrong password: %d", st)
	}
	if st, b := admin.do("POST", "/api/admin/step-up", map[string]string{"password": testPassword}); st != 200 {
		t.Fatalf("step-up: %d %s", st, b)
	}
	_, sb = admin.do("GET", "/api/admin/step-up", nil)
	json.Unmarshal(sb, &status)
	if !status.Active || status.ExpiresAt == nil {
		t.Fatalf("status after: %+v", status)
	}
	if st, _ := admin.do("GET", "/api/admin/backup", nil); st != 200 {
		t.Fatalf("backup after step-up: %d", st)
	}
	if st, b := admin.do("PATCH", fmt.Sprintf("/api/admin/users/%d", b.ID), map[string]bool{"disabled": false}); st != 200 {
		t.Fatalf("re-enable after step-up: %d %s", st, b)
	}

	// The step-up belongs to that session only.
	other := staleAdmin(t, h, "admin2")
	st, body = other.do("GET", "/api/admin/backup", nil)
	wantStepUp(t, "backup from another admin session", st, body)

	// And it expires.
	real := h.srv.now
	h.srv.now = func() time.Time { return real().Add(stepUpWindow + time.Second) }
	defer func() { h.srv.now = real }()
	st, body = admin.do("GET", "/api/admin/backup", nil)
	wantStepUp(t, "backup after the window", st, body)
}

func TestFreshSignInCountsAsStepUp(t *testing.T) {
	h := newHarness(t)
	admin := h.user("admin", RoleAdmin) // just signed in with the password
	if st, b := admin.do("GET", "/api/admin/backup", nil); st != 200 {
		t.Fatalf("backup right after sign-in: %d %s", st, b)
	}
}

func TestSSOOnlyAdminStepUpNeedsFreshSignIn(t *testing.T) {
	h := newHarness(t)
	h.user("first", RoleAdmin)
	u, err := h.srv.CreateUser(context.Background(), "ssoadmin", "", "", RoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	stale := h.sessionFor(u.ID, h.srv.unix()-3600)
	if st, b := stale.do("POST", "/api/admin/step-up", map[string]string{"password": ""}); st != http.StatusForbidden {
		t.Fatalf("stale SSO admin stepped up: %d %s", st, b)
	}
	recent := h.sessionFor(u.ID, h.srv.unix()-7*60) // past the 5-minute window, inside reauth's 10
	if st, b := recent.do("POST", "/api/admin/step-up", map[string]string{"password": ""}); st != 200 {
		t.Fatalf("recent SSO admin: %d %s", st, b)
	}
}
