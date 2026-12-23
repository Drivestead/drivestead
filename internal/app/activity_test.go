package app

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/Drivestead/drivestead/internal/backup"
	"github.com/Drivestead/drivestead/internal/db"
)

type auditPage struct {
	Events     []auditEventDTO `json:"events"`
	NextBefore *int64          `json:"next_before"`
}

func (c *client) audit(query string) auditPage {
	c.h.t.Helper()
	st, b := c.do("GET", "/api/admin/audit?"+query, nil)
	var p auditPage
	if err := json.Unmarshal(b, &p); st != http.StatusOK || err != nil {
		c.h.t.Fatalf("audit %q: %d %s", query, st, b)
	}
	return p
}

func (p auditPage) events() map[string]int {
	m := map[string]int{}
	for _, e := range p.Events {
		m[e.Event]++
	}
	return m
}

func (c *client) choices() (users, vehicles map[string]string) {
	c.h.t.Helper()
	st, b := c.do("GET", "/api/admin/audit/filters", nil)
	var out struct{ Users, Vehicles []auditChoice }
	if err := json.Unmarshal(b, &out); st != http.StatusOK || err != nil {
		c.h.t.Fatalf("filters: %d %s", st, b)
	}
	users, vehicles = map[string]string{}, map[string]string{}
	for _, u := range out.Users {
		users[u.Label] = u.Value
	}
	for _, v := range out.Vehicles {
		vehicles[v.Label] = v.Value
	}
	return users, vehicles
}

func TestActivityLog(t *testing.T) {
	h := newHarness(t)
	admin := h.user("admin", RoleAdmin)
	alice := h.user("alice", RoleUser)
	car := alice.mustID("POST", "/api/vehicles", map[string]any{"make": "Mazda", "model": "Miata", "year": 1999, "odometer_unit": "mi"})
	other := alice.mustID("POST", "/api/vehicles", map[string]any{"make": "Ford", "model": "Ranger", "odometer_unit": "mi"})

	st, b := alice.do("POST", fmt.Sprintf("/api/vehicles/%d/fuel", car), fuelBody(1000))
	var made struct {
		Log fuelDTO `json:"log"`
	}
	if json.Unmarshal(b, &made); st != http.StatusCreated {
		t.Fatalf("fill: %d %s", st, b)
	}
	fill := fmt.Sprintf("/api/fuel/%d", made.Log.ID)
	edit := fuelBody(1000)
	edit["notes"] = "secret note"
	if st, b = alice.do("PUT", fill, edit); st != http.StatusOK {
		t.Fatalf("edit: %d %s", st, b)
	}
	// A refused save must not be logged.
	if st, _ = alice.do("POST", fmt.Sprintf("/api/vehicles/%d/fuel", car), map[string]any{}); st < 400 {
		t.Fatalf("empty fill accepted: %d", st)
	}
	if st, b = alice.do("DELETE", fill, nil); st != http.StatusNoContent {
		t.Fatalf("delete: %d %s", st, b)
	}

	got := admin.audit("category=activity")
	ev := got.events()
	for name, want := range map[string]int{"vehicle.create": 2, "fuel.create": 1, "fuel.update": 1, "fuel.delete": 1} {
		if ev[name] != want {
			t.Errorf("%s: %d, want %d (%v)", name, ev[name], want, ev)
		}
	}
	for _, e := range got.Events {
		if *e.Username != "alice" || strings.Contains(*e.Detail, "secret note") {
			t.Errorf("bad entry: %+v %s", e, *e.Detail)
		}
	}
	if n := admin.audit("category=security").events(); n["fuel.create"] != 0 || n["login_ok"] == 0 {
		t.Errorf("security view: %v", n)
	}
	if n := admin.audit("").events(); n["fuel.create"] != 1 || n["login_ok"] == 0 {
		t.Errorf("everything: %v", n)
	}

	users, vehicles := admin.choices()
	carKey := vehicles["1999 Mazda Miata"]
	if carKey != fmt.Sprintf("id:%d", car) || users["alice"] == "" {
		t.Fatalf("choices: %v %v", users, vehicles)
	}
	if n := admin.audit("vehicle=" + carKey).events(); n["vehicle.create"] != 1 || n["fuel.delete"] != 1 || n["login_ok"] != 0 {
		t.Errorf("by vehicle: %v", n)
	}
	if n := admin.audit("user=" + users["alice"] + "&category=activity&q=ranger").events(); len(n) != 1 || n["vehicle.create"] != 1 {
		t.Errorf("by user and text: %v", n)
	}

	// A deleted vehicle and a deleted user stay findable by name, and a new
	// vehicle that reuses the id doesn't inherit the old entries.
	if st, b = alice.do("DELETE", fmt.Sprintf("/api/vehicles/%d", other), nil); st != http.StatusNoContent {
		t.Fatalf("delete vehicle: %d %s", st, b)
	}
	reused := alice.mustID("POST", "/api/vehicles", map[string]any{"make": "Honda", "model": "Fit", "odometer_unit": "mi"})
	_, vehicles = admin.choices()
	gone := vehicles["Ford Ranger (deleted)"]
	if gone == "" {
		t.Fatalf("deleted vehicle missing: %v", vehicles)
	}
	n := admin.audit("vehicle=" + url.QueryEscape(gone)).events()
	if n["vehicle.create"] != 1 || n["vehicle.delete"] != 1 {
		t.Errorf("deleted vehicle: %v", n)
	}
	if n := admin.audit(fmt.Sprintf("vehicle=id:%d", reused)).events(); n["vehicle.create"] != 1 || len(n) != 1 {
		t.Errorf("reused id %d/%d: %v", reused, other, n)
	}

	aliceID := strings.TrimPrefix(users["alice"], "id:")
	if st, b = admin.do("DELETE", "/api/admin/users/"+aliceID, nil); st != http.StatusNoContent {
		t.Fatalf("delete user: %d %s", st, b)
	}
	users, vehicles = admin.choices()
	if users["alice (deleted)"] != "name:alice" || vehicles["1999 Mazda Miata (deleted)"] == "" {
		t.Fatalf("choices after delete: %v %v", users, vehicles)
	}
	if n := admin.audit("user=name:alice").events(); n["fuel.delete"] != 1 || n["user_deleted"] != 1 {
		t.Errorf("deleted user: %v", n)
	}

	for _, q := range []string{"category=x", "user=5", "vehicle=id:x", "before=-1"} {
		if st, _ := admin.do("GET", "/api/admin/audit?"+q, nil); st != http.StatusBadRequest {
			t.Errorf("%s: %d", q, st)
		}
	}
}

func TestActivityPagingExportAndFailedWrite(t *testing.T) {
	h := newHarness(t)
	admin := h.user("admin", RoleAdmin)
	for i := range auditPageSize + 5 {
		admin.mustID("POST", "/api/service-types", map[string]any{"name": fmt.Sprintf("type %d", i)})
	}
	admin.mustID("POST", "/api/vehicles", map[string]any{"make": "=cmd", "model": "x", "odometer_unit": "mi"})

	first := admin.audit("category=activity")
	if len(first.Events) != auditPageSize || first.NextBefore == nil {
		t.Fatalf("first page: %d", len(first.Events))
	}
	second := admin.audit(fmt.Sprintf("category=activity&before=%d", *first.NextBefore))
	if len(second.Events) != 6 || second.NextBefore != nil {
		t.Fatalf("second page: %d", len(second.Events))
	}

	st, b := admin.do("GET", "/api/admin/audit/export?category=activity", nil)
	if st != http.StatusOK {
		t.Fatalf("export: %d %s", st, b)
	}
	rows, err := csv.NewReader(strings.NewReader(string(b))).ReadAll()
	if err != nil || len(rows) != auditPageSize+7 {
		t.Fatalf("export rows: %d %v", len(rows), err)
	}
	if rows[1][4] != "'=cmd x" || rows[1][1] != "activity" {
		t.Errorf("formula not neutralised: %q", rows[1])
	}
	if n := admin.audit("category=security").events(); n["audit_exported"] != 1 {
		t.Errorf("export not logged: %v", n)
	}

	// Losing the log must not lose the user's save.
	if _, err := h.srv.db.Write.Exec(`CREATE TRIGGER no_audit BEFORE INSERT ON auth_events BEGIN SELECT RAISE(ABORT, 'no'); END`); err != nil {
		t.Fatal(err)
	}
	if st, b := admin.do("POST", "/api/service-types", map[string]any{"name": "still saved"}); st != http.StatusCreated {
		t.Fatalf("save with a broken log: %d %s", st, b)
	}
}

func TestBackupKeepsAuditLog(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	admin := h.user("admin", RoleAdmin)
	admin.mustID("POST", "/api/vehicles", map[string]any{"make": "Mazda", "model": "3", "odometer_unit": "mi"})
	e, err := h.srv.RunBackup(ctx, backup.KindManual, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	admin.mustID("POST", "/api/service-types", map[string]any{"name": "after the backup"})
	if st, b := admin.do("POST", "/api/admin/backups/"+e.Name+"/restore", map[string]any{}); st != http.StatusAccepted {
		t.Fatalf("restore: %d %s", st, b)
	}
	if ok, err := backup.Apply(h.srv.cfg.DataDir); err != nil || !ok {
		t.Fatalf("apply: %v %v", ok, err)
	}
	restored, err := db.Open(ctx, h.srv.cfg.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	for query, want := range map[string]int{
		"SELECT count(*) FROM auth_events WHERE event = 'login_ok'":                          1,
		"SELECT count(*) FROM auth_events WHERE event = 'vehicle.create' AND vehicle_id > 0": 1,
		"SELECT count(*) FROM auth_events WHERE vehicle_name = 'Mazda 3'":                    1,
		"SELECT count(*) FROM auth_events WHERE event = 'service_type.create'":               0,
	} {
		var n int
		if err := restored.Read.QueryRow(query).Scan(&n); err != nil || n != want {
			t.Errorf("%s = %d (%v), want %d", query, n, err, want)
		}
	}
}
