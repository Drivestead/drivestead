package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"testing"
	"testing/fstest"

	"github.com/Drivestead/drivestead/internal/config"
	"github.com/Drivestead/drivestead/internal/db"
	"github.com/Drivestead/drivestead/internal/secretbox"
)

const testPassword = "a long enough test passphrase"

type harness struct {
	origin string // what a browser would send
	t      *testing.T
	srv    *Server
	url    string
}

func newHarness(t *testing.T, extraEnv ...map[string]string) *harness {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	var h http.Handler
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { h.ServeHTTP(w, r) }))
	t.Cleanup(ts.Close)
	env := map[string]string{
		"DRIVESTEAD_BASE_URL": ts.URL, "DRIVESTEAD_DATA_DIR": dir, "DRIVESTEAD_COOKIE_SECURE": "false", "DRIVESTEAD_LOG_LEVEL": "error",
		// Most tests use a password-only admin; admin_2fa_test.go covers the default.
		"DRIVESTEAD_REQUIRE_ADMIN_2FA": "false",
	}
	for _, extra := range extraEnv {
		for k, v := range extra {
			env[k] = v
		}
	}
	cfg, err := config.LoadFrom(func(k string) (string, bool) { v, ok := env[k]; return v, ok })
	if err != nil {
		t.Fatal(err)
	}
	d, err := db.Open(ctx, cfg.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	if err := d.Migrate(ctx, log); err != nil {
		t.Fatal(err)
	}
	box, err := secretbox.Load("", dir)
	if err != nil {
		t.Fatal(err)
	}
	web := fstest.MapFS{"index.html": {Data: []byte("<!doctype html><base href=\"/\">")}}
	s, err := New(ctx, Options{Config: cfg, DB: d, Logger: log, Box: box, WebFS: web})
	if err != nil {
		t.Fatal(err)
	}
	h = s.Handler()
	return &harness{t: t, srv: s, url: ts.URL, origin: cfg.Origin()}
}

// client is a signed-in browser-like session (cookie jar + CSRF token) or an API-key client.
type client struct {
	h      *harness
	http   *http.Client
	csrf   string
	bearer string
}

func (h *harness) user(name, role string) *client {
	h.t.Helper()
	if _, err := h.srv.CreateUser(context.Background(), name, testPassword, "", role); err != nil {
		h.t.Fatal(err)
	}
	return h.login(name)
}

func (h *harness) login(name string) *client {
	h.t.Helper()
	jar, _ := cookiejar.New(nil)
	c := &client{h: h, http: &http.Client{Jar: jar}}
	if st, body := c.do("POST", "/api/auth/login", map[string]string{"username": name, "password": testPassword}); st != 200 {
		h.t.Fatalf("login %s: %d %s", name, st, body)
	}
	var me struct {
		CSRF string `json:"csrf_token"`
	}
	_, body := c.do("GET", "/api/auth/me", nil)
	json.Unmarshal(body, &me)
	if me.CSRF == "" {
		h.t.Fatalf("no csrf token: %s", body)
	}
	c.csrf = me.CSRF
	return c
}

func (c *client) req(method, path string, body any, mutate func(*http.Request)) (int, []byte) {
	c.h.t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	r, _ := http.NewRequest(method, c.h.url+path, rd)
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	if c.bearer != "" {
		r.Header.Set("Authorization", "Bearer "+c.bearer)
	} else {
		r.Header.Set("Origin", c.h.origin)
		if c.csrf != "" {
			r.Header.Set("X-CSRF-Token", c.csrf)
		}
	}
	if mutate != nil {
		mutate(r)
	}
	hc := c.http
	if hc == nil {
		hc = http.DefaultClient
	}
	res, err := hc.Do(r)
	if err != nil {
		c.h.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, b
}

func (c *client) do(method, path string, body any) (int, []byte) {
	c.h.t.Helper()
	return c.req(method, path, body, nil)
}

func (c *client) mustID(method, path string, body any) int64 {
	c.h.t.Helper()
	st, b := c.do(method, path, body)
	if st != 200 && st != 201 {
		c.h.t.Fatalf("%s %s: %d %s", method, path, st, b)
	}
	var out struct {
		ID int64 `json:"id"`
	}
	json.Unmarshal(b, &out)
	return out.ID
}

func f(v float64) *float64 { return &v }

// TestCrossUserIsolation proves one user can't read or change another's data:
// every foreign ID behaves exactly like a missing one (404), and lists are scoped.
func TestCrossUserIsolation(t *testing.T) {
	h := newHarness(t)
	h.user("admin", RoleAdmin)
	alice := h.user("alice", RoleUser)
	bob := h.user("bob", RoleUser)

	veh := alice.mustID("POST", "/api/vehicles", map[string]any{"make": "Toyota", "model": "Tacoma", "odometer_unit": "mi"})
	fuel := alice.mustID("POST", fmt.Sprintf("/api/vehicles/%d/fuel", veh), map[string]any{
		"filled_at": 1_760_000_000, "odometer": 1000, "volume": f(10), "price_per_unit": f(3.5), "volume_unit": "gal_us", "is_full": true, "station": "Alice's Gas"})
	var types []struct {
		ID int64 `json:"id"`
	}
	_, b := alice.do("GET", "/api/service-types", nil)
	json.Unmarshal(b, &types)
	if len(types) == 0 {
		t.Fatal("new users should get default service types")
	}
	svc := alice.mustID("POST", fmt.Sprintf("/api/vehicles/%d/service", veh), map[string]any{
		"service_type_id": types[0].ID, "service_date": "2026-01-02", "performed_by": "diy", "cost_cents": 1000})
	upg := alice.mustID("POST", fmt.Sprintf("/api/vehicles/%d/upgrades", veh), map[string]any{"category": "Lighting", "name": "LED bar", "status": "planned"})
	rem := alice.mustID("POST", fmt.Sprintf("/api/vehicles/%d/reminders", veh), map[string]any{"title": "Oil", "due_mode": "distance", "due_odometer": 5000})

	notFound := []struct {
		method, path string
		body         any
	}{
		{"GET", fmt.Sprintf("/api/vehicles/%d", veh), nil},
		{"PUT", fmt.Sprintf("/api/vehicles/%d", veh), map[string]any{"make": "X", "model": "Y", "odometer_unit": "mi"}},
		{"DELETE", fmt.Sprintf("/api/vehicles/%d", veh), nil},
		{"GET", fmt.Sprintf("/api/vehicles/%d/fuel", veh), nil},
		{"POST", fmt.Sprintf("/api/vehicles/%d/fuel", veh), map[string]any{"filled_at": 1_760_000_100, "odometer": 1300, "volume": f(10), "price_per_unit": f(3.5), "volume_unit": "gal_us", "is_full": true}},
		{"PUT", fmt.Sprintf("/api/fuel/%d", fuel), map[string]any{"filled_at": 1_760_000_000, "odometer": 1, "volume": f(1), "price_per_unit": f(1), "volume_unit": "gal_us", "is_full": true}},
		{"DELETE", fmt.Sprintf("/api/fuel/%d", fuel), nil},
		{"GET", fmt.Sprintf("/api/vehicles/%d/service", veh), nil},
		{"POST", fmt.Sprintf("/api/vehicles/%d/service", veh), map[string]any{"service_type_id": types[0].ID, "service_date": "2026-01-02", "performed_by": "diy"}},
		{"PUT", fmt.Sprintf("/api/service/%d", svc), map[string]any{"service_type_id": types[0].ID, "service_date": "2026-01-02", "performed_by": "diy"}},
		{"DELETE", fmt.Sprintf("/api/service/%d", svc), nil},
		{"GET", fmt.Sprintf("/api/vehicles/%d/upgrades", veh), nil},
		{"PUT", fmt.Sprintf("/api/upgrades/%d", upg), map[string]any{"category": "x", "name": "y", "status": "planned"}},
		{"DELETE", fmt.Sprintf("/api/upgrades/%d", upg), nil},
		{"GET", fmt.Sprintf("/api/vehicles/%d/reminders", veh), nil},
		{"POST", fmt.Sprintf("/api/vehicles/%d/reminders", veh), map[string]any{"title": "x", "due_mode": "distance", "due_odometer": 1}},
		{"PUT", fmt.Sprintf("/api/reminders/%d", rem), map[string]any{"title": "x", "due_mode": "distance", "due_odometer": 1}},
		{"POST", fmt.Sprintf("/api/reminders/%d/complete", rem), map[string]any{}},
		{"DELETE", fmt.Sprintf("/api/reminders/%d", rem), nil},
		{"GET", fmt.Sprintf("/api/vehicles/%d/attachments", veh), nil},
		{"PUT", fmt.Sprintf("/api/service-types/%d", types[0].ID), map[string]any{"name": "hijacked"}},
	}
	for _, tc := range notFound {
		if st, body := bob.do(tc.method, tc.path, tc.body); st != http.StatusNotFound {
			t.Errorf("bob %s %s = %d %s, want 404", tc.method, tc.path, st, body)
		}
	}

	// Bob can't attach his own record to Alice's service type either.
	bobVeh := bob.mustID("POST", "/api/vehicles", map[string]any{"make": "Ford", "model": "F-150", "odometer_unit": "mi"})
	if st, _ := bob.do("POST", fmt.Sprintf("/api/vehicles/%d/service", bobVeh), map[string]any{
		"service_type_id": types[0].ID, "service_date": "2026-01-02", "performed_by": "diy"}); st < 400 {
		t.Errorf("bob used alice's service type: %d", st)
	}

	// Lists and aggregates are scoped.
	for _, path := range []string{"/api/vehicles", "/api/reminders", "/api/fuel/defaults", "/api/dashboard", "/api/export/fuel"} {
		_, body := bob.do("GET", path, nil)
		if bytes.Contains(body, []byte("Tacoma")) || bytes.Contains(body, []byte("Alice's Gas")) || bytes.Contains(body, []byte(`"Oil"`)) {
			t.Errorf("bob sees alice's data at %s: %s", path, body)
		}
	}

	// Alice's data is intact after Bob's attempts.
	if st, _ := alice.do("GET", fmt.Sprintf("/api/vehicles/%d", veh), nil); st != 200 {
		t.Fatalf("alice lost her vehicle: %d", st)
	}
	_, body := alice.do("GET", fmt.Sprintf("/api/vehicles/%d/fuel", veh), nil)
	if !bytes.Contains(body, []byte("Alice's Gas")) {
		t.Fatalf("alice's fuel log changed: %s", body)
	}
}

func TestAuthRequiredAndCSRF(t *testing.T) {
	h := newHarness(t)
	h.user("admin", RoleAdmin)
	alice := h.user("alice", RoleUser)

	anon := &client{h: h}
	for _, p := range []string{"/api/vehicles", "/api/dashboard", "/api/admin/users", "/api/account/sessions"} {
		if st, _ := anon.do("GET", p, nil); st != http.StatusUnauthorized {
			t.Errorf("anonymous GET %s = %d, want 401", p, st)
		}
	}

	body := map[string]any{"make": "A", "model": "B", "odometer_unit": "mi"}
	if st, _ := alice.req("POST", "/api/vehicles", body, func(r *http.Request) { r.Header.Del("X-CSRF-Token") }); st != http.StatusForbidden {
		t.Errorf("missing CSRF token = %d, want 403", st)
	}
	if st, _ := alice.req("POST", "/api/vehicles", body, func(r *http.Request) { r.Header.Set("X-CSRF-Token", "wrong") }); st != http.StatusForbidden {
		t.Errorf("wrong CSRF token = %d, want 403", st)
	}
	if st, _ := alice.req("POST", "/api/vehicles", body, func(r *http.Request) { r.Header.Set("Origin", "https://evil.example") }); st != http.StatusForbidden {
		t.Errorf("cross-origin request = %d, want 403", st)
	}
	if st, _ := alice.req("POST", "/api/vehicles", body, func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") }); st != http.StatusForbidden {
		t.Errorf("Sec-Fetch-Site cross-site = %d, want 403", st)
	}
	if st, b := alice.do("POST", "/api/vehicles", body); st != http.StatusCreated {
		t.Errorf("valid request = %d %s", st, b)
	}
	// JSON endpoints refuse form posts (a classic CSRF vector).
	if st, _ := alice.req("POST", "/api/vehicles", body, func(r *http.Request) { r.Header.Set("Content-Type", "text/plain") }); st < 400 {
		t.Errorf("text/plain body accepted: %d", st)
	}
}

func TestAdminOnly(t *testing.T) {
	h := newHarness(t)
	admin := h.user("admin", RoleAdmin)
	alice := h.user("alice", RoleUser)
	for _, tc := range []struct{ method, path string }{
		{"GET", "/api/admin/users"}, {"POST", "/api/admin/users"}, {"GET", "/api/admin/settings"},
		{"PUT", "/api/admin/settings/smtp"}, {"PUT", "/api/admin/settings/api"}, {"GET", "/api/admin/api-keys"},
		{"POST", "/api/admin/api-keys"}, {"GET", "/api/admin/backup"}, {"POST", "/api/admin/restore"}, {"GET", "/api/admin/audit"},
		{"GET", "/api/admin/proxy-check"},
		{"GET", "/api/admin/system"}, {"POST", "/api/admin/system/integrity-check"},
	} {
		if st, _ := alice.do(tc.method, tc.path, map[string]any{}); st != http.StatusForbidden {
			t.Errorf("user %s %s = %d, want 403", tc.method, tc.path, st)
		}
	}
	if st, _ := admin.do("GET", "/api/admin/users", nil); st != 200 {
		t.Fatalf("admin denied: %d", st)
	}
	// The last admin can't be demoted or disabled.
	var users []struct {
		ID       int64  `json:"id"`
		Username string `json:"username"`
	}
	_, b := admin.do("GET", "/api/admin/users", nil)
	json.Unmarshal(b, &users)
	for _, u := range users {
		if u.Username == "admin" {
			if st, _ := admin.do("PATCH", fmt.Sprintf("/api/admin/users/%d", u.ID), map[string]any{"role": "user"}); st != http.StatusConflict {
				t.Errorf("demoting last admin = %d, want 409", st)
			}
		}
	}
}

func TestAPIKeys(t *testing.T) {
	h := newHarness(t)
	admin := h.user("admin", RoleAdmin)
	alice := h.user("alice", RoleUser)
	alice.mustID("POST", "/api/vehicles", map[string]any{"make": "Mazda", "model": "Miata", "odometer_unit": "mi"})

	var users []struct {
		ID       int64  `json:"id"`
		Username string `json:"username"`
	}
	_, b := admin.do("GET", "/api/admin/users", nil)
	json.Unmarshal(b, &users)
	var aliceID int64
	for _, u := range users {
		if u.Username == "alice" {
			aliceID = u.ID
		}
	}
	newKey := func(scope string) (int64, string) {
		st, b := admin.do("POST", "/api/admin/api-keys", map[string]any{"name": "k", "scope": scope, "user_id": aliceID, "expires_in_days": 30})
		if st != 201 {
			t.Fatalf("create key: %d %s", st, b)
		}
		var k struct {
			ID  int64  `json:"id"`
			Key string `json:"key"`
		}
		json.Unmarshal(b, &k)
		return k.ID, k.Key
	}
	if st, _ := admin.do("POST", "/api/admin/api-keys", map[string]any{"name": "k", "scope": "read", "user_id": aliceID, "expires_in_days": 0}); st != 422 {
		t.Errorf("key without expiry accepted: %d", st)
	}
	if st, _ := admin.do("POST", "/api/admin/api-keys", map[string]any{"name": "k", "scope": "read", "user_id": aliceID, "expires_in_days": 366}); st != 422 {
		t.Errorf("key over 365 days accepted: %d", st)
	}
	readID, readKey := newKey("read")
	_, writeKey := newKey("write")
	ro := &client{h: h, bearer: readKey}
	rw := &client{h: h, bearer: writeKey}

	if st, _ := ro.do("GET", "/api/vehicles", nil); st != http.StatusForbidden {
		t.Errorf("API disabled by default, got %d", st)
	}
	if st, _ := admin.do("PUT", "/api/admin/settings/api", map[string]bool{"enabled": true}); st != 200 {
		t.Fatal("enable API")
	}
	st, body := ro.do("GET", "/api/vehicles", nil)
	if st != 200 || !bytes.Contains(body, []byte("Miata")) {
		t.Fatalf("read key list = %d %s", st, body)
	}
	if st, _ := ro.do("POST", "/api/vehicles", map[string]any{"make": "A", "model": "B", "odometer_unit": "mi"}); st != http.StatusForbidden {
		t.Errorf("read-only key wrote: %d", st)
	}
	if st, _ := rw.do("POST", "/api/vehicles", map[string]any{"make": "A", "model": "B", "odometer_unit": "mi"}); st != http.StatusCreated {
		t.Errorf("write key = %d", st)
	}
	for _, p := range []string{"/api/admin/users", "/api/account/sessions", "/api/auth/me"} {
		if st, _ := rw.do("GET", p, nil); st == 200 {
			t.Errorf("API key reached %s", p)
		}
	}
	if st, _ := (&client{h: h, bearer: readKey[:len(readKey)-1] + "x"}).do("GET", "/api/vehicles", nil); st != http.StatusUnauthorized {
		t.Errorf("tampered key = %d", st)
	}
	if st, _ := admin.do("DELETE", fmt.Sprintf("/api/admin/api-keys/%d", readID), nil); st != 204 {
		t.Fatal("revoke")
	}
	if st, _ := ro.do("GET", "/api/vehicles", nil); st != http.StatusUnauthorized {
		t.Errorf("revoked key = %d", st)
	}
	admin.do("PUT", "/api/admin/settings/api", map[string]bool{"enabled": false})
	if st, _ := rw.do("GET", "/api/vehicles", nil); st != http.StatusForbidden {
		t.Errorf("API disabled but key works: %d", st)
	}
}

func TestLoginLockoutAndGenericErrors(t *testing.T) {
	h := newHarness(t)
	h.user("admin", RoleAdmin)
	c := &client{h: h}
	_, unknown := c.do("POST", "/api/auth/login", map[string]string{"username": "nobody", "password": "x"})
	_, wrong := c.do("POST", "/api/auth/login", map[string]string{"username": "admin", "password": "x"})
	if !bytes.Equal(unknown, wrong) {
		t.Errorf("login errors reveal whether a user exists: %s vs %s", unknown, wrong)
	}
	var last int
	for i := 0; i < 10; i++ {
		last, _ = c.do("POST", "/api/auth/login", map[string]string{"username": "admin", "password": "wrong"})
	}
	if last != http.StatusTooManyRequests {
		t.Errorf("no lockout after repeated failures: %d", last)
	}
}
