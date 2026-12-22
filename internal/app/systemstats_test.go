package app

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func getSystemStats(t *testing.T, c *client) (systemStats, string) {
	t.Helper()
	st, b := c.do("GET", "/api/admin/system", nil)
	if st != http.StatusOK {
		t.Fatalf("system stats: %d %s", st, b)
	}
	var out systemStats
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out, string(b)
}

func TestSystemStatsTotalsOnly(t *testing.T) {
	h := newHarness(t)
	admin := h.user("admin", RoleAdmin)
	alice := h.user("alice", RoleUser)

	before, _ := getSystemStats(t, admin)
	alice.mustID("POST", "/api/vehicles", map[string]any{"make": "Secretmake", "model": "Hiddenmodel", "year": 2020})
	alice.do("POST", "/api/auth/login", map[string]string{"username": "alice", "password": "wrong-password-xxxxxxx"})

	got, raw := getSystemStats(t, admin)
	if got.Records.Users != 2 || got.Records.Vehicles != before.Records.Vehicles+1 {
		t.Errorf("counts: %+v", got.Records)
	}
	if got.Activity.FailedSignInsDay != 1 || got.Activity.FailedSignInsWeek != 1 || got.Activity.ActiveSessions < 2 {
		t.Errorf("activity: %+v", got.Activity)
	}
	if got.Storage.DatabaseBytes <= 0 || got.Database.SQLiteVersion == "" || !got.Database.SchemaCurrent || got.Database.SchemaVersion < 16 {
		t.Errorf("storage/database: %+v %+v", got.Storage, got.Database)
	}
	if got.App.MemoryBytes == 0 || got.Backups.Count == nil {
		t.Errorf("app/backups: %+v %+v", got.App, got.Backups)
	}
	// Totals only: no one's records, no account names, no server paths.
	for _, secret := range []string{"Secretmake", "Hiddenmodel", "alice", h.srv.cfg.DataDir, h.srv.backups.Dir, "vet.db"} {
		if strings.Contains(raw, secret) {
			t.Errorf("response contains %q: %s", secret, raw)
		}
	}
}

func TestIntegrityCheck(t *testing.T) {
	h := newHarness(t)
	admin := h.user("admin", RoleAdmin)

	// State-changing method: the CSRF token is required.
	noToken := *admin
	noToken.csrf = ""
	if st, _ := noToken.do("POST", "/api/admin/system/integrity-check", nil); st != http.StatusForbidden {
		t.Errorf("without CSRF token: %d", st)
	}

	st, b := admin.do("POST", "/api/admin/system/integrity-check", map[string]any{})
	if st != http.StatusOK || !strings.Contains(string(b), `"ok":true`) || !strings.Contains(string(b), `"problems":[]`) {
		t.Fatalf("check: %d %s", st, b)
	}
	if _, log := admin.do("GET", "/api/admin/audit", nil); !strings.Contains(string(log), "integrity_check") {
		t.Errorf("not audited: %s", log)
	}

	// Only one at a time.
	h.srv.integrityRunning.Store(true)
	defer h.srv.integrityRunning.Store(false)
	if st, _ := admin.do("POST", "/api/admin/system/integrity-check", map[string]any{}); st != http.StatusConflict {
		t.Errorf("second check: %d, want 409", st)
	}
}

func TestCheckIntegrityReportsBrokenReferences(t *testing.T) {
	h := newHarness(t)
	ctx := t.Context()
	conn, err := h.srv.db.Write.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		"PRAGMA foreign_keys = OFF",
		"INSERT INTO recovery_codes (user_id, code_hash, created_at) VALUES (999, x'00', 0)",
		"PRAGMA foreign_keys = ON",
	} {
		if _, err := conn.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	conn.Close()
	problems, err := h.srv.db.CheckIntegrity(ctx, 20)
	if err != nil || len(problems) != 1 || !strings.Contains(problems[0], "recovery_codes") {
		t.Fatalf("problems %v, err %v", problems, err)
	}
}
