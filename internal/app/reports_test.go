package app

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Drivestead/drivestead/internal/db/store"
	"github.com/Drivestead/drivestead/internal/mail"
)

func (c *captureMailer) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.sent)
}

func (c *captureMailer) last() mail.Message {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.sent[len(c.sent)-1]
}

// reportsHarness has SMTP configured, a capturing mailer and a pinned clock.
func reportsHarness(t *testing.T) (*harness, *captureMailer, *time.Time) {
	h := newHarness(t)
	ctx := context.Background()
	cm := &captureMailer{}
	h.srv.mail = cm
	smtp, _ := json.Marshal(mail.Settings{Enabled: true, Host: "smtp.example", Port: 587, TLSMode: mail.TLSStartTLS, FromName: "Drivestead", FromEmail: "vet@example.com"})
	if err := h.srv.db.W.SetSystemSetting(ctx, store.SetSystemSettingParams{Key: settingSMTP, Value: string(smtp), UpdatedAt: 1}); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 1, 13, 0, 0, 0, time.UTC)
	h.srv.now = func() time.Time { return now }
	return h, cm, &now
}

func verifyEmail(t *testing.T, h *harness, username, email string) {
	t.Helper()
	ctx := context.Background()
	u, err := h.srv.db.R.GetUserByUsername(ctx, username)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.srv.db.W.UpdateUserEmail(ctx, store.UpdateUserEmailParams{Email: &email, EmailVerifiedAt: ptrI(1), Now: 1, ID: u.ID}); err != nil {
		t.Fatal(err)
	}
}

func monthlyReport(vehicleIDs ...int64) map[string]any {
	scope := "all"
	if len(vehicleIDs) > 0 {
		scope = "selected"
	}
	return map[string]any{
		"name": "Monthly summary", "metrics": []string{"distance", "fuel_economy", "fuel_spend", "total_spend"},
		"vehicle_scope": scope, "vehicle_ids": vehicleIDs, "period_kind": "previous_month", "compare_previous": true,
		"per_vehicle": false, "frequency": "monthly", "day_of_month": 1, "send_hour": 7, "attach_csv": true, "enabled": true,
	}
}

func TestReportsEndToEnd(t *testing.T) {
	h, cm, now := reportsHarness(t)
	h.user("admin", RoleAdmin)
	alice := h.user("alice", RoleUser)
	verifyEmail(t, h, "alice", "alice@example.com")

	veh := alice.mustID("POST", "/api/vehicles", map[string]any{"make": "Toyota", "model": "Tacoma", "odometer_unit": "mi"})
	oct := time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC).Unix()
	nov := time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC).Unix()
	alice.mustID("POST", fmt.Sprintf("/api/vehicles/%d/fuel", veh), map[string]any{
		"filled_at": oct, "odometer": 1000, "volume": f(10), "price_per_unit": f(3.5), "volume_unit": "gal_us", "is_full": true})
	alice.mustID("POST", fmt.Sprintf("/api/vehicles/%d/fuel", veh), map[string]any{
		"filled_at": nov, "odometer": 1300, "volume": f(10), "price_per_unit": f(3), "volume_unit": "gal_us", "is_full": true})

	// Live preview of an unsaved definition.
	st, b := alice.do("POST", "/api/reports/preview", monthlyReport())
	if st != 200 {
		t.Fatalf("preview: %d %s", st, b)
	}
	var res struct {
		PeriodLabel string `json:"period_label"`
		Total       struct {
			Values   map[string]*float64 `json:"values"`
			Previous map[string]*float64 `json:"previous"`
		} `json:"total"`
	}
	json.Unmarshal(b, &res)
	if res.PeriodLabel != "November 2026" || *res.Total.Values["distance"] != 300 || *res.Total.Values["fuel_economy"] != 30 ||
		*res.Total.Values["fuel_spend"] != 30 || *res.Total.Previous["fuel_spend"] != 35 {
		t.Errorf("preview result: %s", b)
	}

	id := alice.mustID("POST", "/api/reports", monthlyReport())
	var rep reportDTO
	_, b = alice.do("GET", fmt.Sprintf("/api/reports/%d", id), nil)
	json.Unmarshal(b, &rep)
	if rep.NextRunAt == nil || time.Unix(*rep.NextRunAt, 0).UTC().Format(time.RFC3339) != "2027-01-01T07:00:00Z" {
		t.Errorf("next run = %v", rep.NextRunAt)
	}

	// Send now.
	st, b = alice.do("POST", fmt.Sprintf("/api/reports/%d/send", id), map[string]any{})
	if st != 200 || !strings.Contains(string(b), `"status":"sent"`) {
		t.Fatalf("send: %d %s", st, b)
	}
	m := cm.last()
	if m.To != "alice@example.com" || !strings.Contains(m.Subject, "Monthly summary") || !strings.Contains(m.HTML, "300 mi") ||
		!strings.Contains(m.Body, "Fuel spend") || len(m.Attachments) != 1 || !strings.HasSuffix(m.Attachments[0].Filename, ".csv") {
		t.Errorf("email: %+v", m)
	}
	var runs []runDTO
	_, b = alice.do("GET", fmt.Sprintf("/api/reports/%d/runs", id), nil)
	json.Unmarshal(b, &runs)
	if len(runs) != 1 || runs[0].Source != "manual" || runs[0].PeriodStart != "2026-11-01" {
		t.Fatalf("runs: %s", b)
	}
	st, b = alice.do("GET", fmt.Sprintf("/api/report-runs/%d", runs[0].ID), nil)
	if st != 200 || !strings.Contains(string(b), `"period_label":"November 2026"`) || !strings.Contains(string(b), `"view":{"name":`) {
		t.Errorf("get run: %d %s", st, b)
	}
	st, b = alice.do("GET", fmt.Sprintf("/api/report-runs/%d/csv", runs[0].ID), nil)
	if st != 200 || !strings.HasPrefix(string(b), "report,period_start") {
		t.Errorf("csv: %d %s", st, b)
	}

	// Scheduler: not due yet, then due, then not again.
	h.srv.runScheduledReports(context.Background())
	if cm.count() != 1 {
		t.Fatalf("sent before due: %d", cm.count())
	}
	*now = time.Date(2027, 1, 1, 7, 3, 0, 0, time.UTC)
	h.srv.runScheduledReports(context.Background())
	h.srv.runScheduledReports(context.Background())
	if cm.count() != 2 {
		t.Fatalf("scheduled sends = %d, want 2", cm.count())
	}
	if !strings.Contains(cm.last().Subject, "December 2026") {
		t.Errorf("scheduled subject %q", cm.last().Subject)
	}
	// The pinned clock jumped months, so the old session has expired.
	alice = h.login("alice")
	_, b = alice.do("GET", fmt.Sprintf("/api/reports/%d", id), nil)
	json.Unmarshal(b, &rep)
	if time.Unix(*rep.NextRunAt, 0).UTC().Format(time.DateOnly) != "2027-02-01" {
		t.Errorf("next after run = %v", time.Unix(*rep.NextRunAt, 0).UTC())
	}

	// Down for months: one catch-up, for the latest missed period.
	*now = time.Date(2027, 4, 15, 9, 0, 0, 0, time.UTC)
	h.srv.runScheduledReports(context.Background())
	if cm.count() != 3 || !strings.Contains(cm.last().Subject, "March 2027") {
		t.Errorf("catch-up: %d sends, subject %q", cm.count(), cm.last().Subject)
	}
	alice = h.login("alice")
	_, b = alice.do("GET", fmt.Sprintf("/api/reports/%d", id), nil)
	json.Unmarshal(b, &rep)
	if time.Unix(*rep.NextRunAt, 0).UTC().Format(time.DateOnly) != "2027-05-01" {
		t.Errorf("next after catch-up = %v", time.Unix(*rep.NextRunAt, 0).UTC())
	}

	// Disabling clears the schedule; time zone changes move it.
	off := monthlyReport()
	off["enabled"] = false
	if st, b := alice.do("PUT", fmt.Sprintf("/api/reports/%d", id), off); st != 200 || !strings.Contains(string(b), `"next_run_at":null`) {
		t.Errorf("disable: %d %s", st, b)
	}
	alice.do("PUT", fmt.Sprintf("/api/reports/%d", id), monthlyReport())
	prefs := map[string]any{"distance_unit": "mi", "volume_unit": "gal_us", "economy_unit": "mpg_us", "currency": "USD",
		"timezone": "America/New_York", "fuel_tracking": "odometer", "notify_email": true,
		"reminder_lead_distance": 500, "reminder_lead_days": 14, "reminder_overdue_distance": 0, "reminder_overdue_days": 0}
	if st, b := alice.do("PUT", "/api/account/preferences", prefs); st != 200 {
		t.Fatalf("prefs: %d %s", st, b)
	}
	_, b = alice.do("GET", fmt.Sprintf("/api/reports/%d", id), nil)
	json.Unmarshal(b, &rep)
	if got := time.Unix(*rep.NextRunAt, 0).UTC().Format(time.RFC3339); got != "2027-05-01T11:00:00Z" { // 07:00 EDT
		t.Errorf("next after tz change = %s", got)
	}
}

func TestReportsIsolationAndValidation(t *testing.T) {
	h, cm, _ := reportsHarness(t)
	h.user("admin", RoleAdmin)
	alice := h.user("alice", RoleUser)
	bob := h.user("bob", RoleUser)
	verifyEmail(t, h, "alice", "alice@example.com")

	veh := alice.mustID("POST", "/api/vehicles", map[string]any{"make": "Toyota", "model": "Tacoma", "odometer_unit": "mi"})
	id := alice.mustID("POST", "/api/reports", monthlyReport(veh))
	alice.do("POST", fmt.Sprintf("/api/reports/%d/send", id), map[string]any{})
	var runs []runDTO
	_, b := alice.do("GET", fmt.Sprintf("/api/reports/%d/runs", id), nil)
	json.Unmarshal(b, &runs)
	if len(runs) != 1 {
		t.Fatalf("runs: %s", b)
	}

	for _, c := range []struct {
		method, path string
		body         any
	}{
		{"GET", fmt.Sprintf("/api/reports/%d", id), nil},
		{"PUT", fmt.Sprintf("/api/reports/%d", id), monthlyReport()},
		{"DELETE", fmt.Sprintf("/api/reports/%d", id), nil},
		{"POST", fmt.Sprintf("/api/reports/%d/send", id), map[string]any{}},
		{"GET", fmt.Sprintf("/api/reports/%d/runs", id), nil},
		{"GET", fmt.Sprintf("/api/report-runs/%d", runs[0].ID), nil},
		{"GET", fmt.Sprintf("/api/report-runs/%d/csv", runs[0].ID), nil},
	} {
		if st, b := bob.do(c.method, c.path, c.body); st != 404 {
			t.Errorf("bob %s %s = %d %s", c.method, c.path, st, b)
		}
	}
	// Bob can't put Alice's vehicle in his report, or preview it.
	if st, b := bob.do("POST", "/api/reports", monthlyReport(veh)); st != 422 || !strings.Contains(string(b), "vehicle_ids") {
		t.Errorf("bob foreign vehicle: %d %s", st, b)
	}
	if st, _ := bob.do("POST", "/api/reports/preview", monthlyReport(veh)); st != 422 {
		t.Errorf("bob preview foreign vehicle: %d", st)
	}
	// Bob's "all vehicles" report sees none of Alice's data.
	_, b = bob.do("POST", "/api/reports/preview", monthlyReport())
	if !strings.Contains(string(b), `"vehicle_count":0`) {
		t.Errorf("bob all-vehicles preview: %s", b)
	}
	// Bob has no email: the report is kept in history but not sent.
	bid := bob.mustID("POST", "/api/reports", monthlyReport())
	before := cm.count()
	if st, b := bob.do("POST", fmt.Sprintf("/api/reports/%d/send", bid), map[string]any{}); st != 200 || !strings.Contains(string(b), `"status":"no_email"`) {
		t.Errorf("bob send: %d %s", st, b)
	}
	if cm.count() != before {
		t.Error("email sent to a user without a verified address")
	}

	bad := []map[string]any{}
	for _, mut := range []func(m map[string]any){
		func(m map[string]any) { m["metrics"] = []string{"nope"} },
		func(m map[string]any) { m["metrics"] = []string{} },
		func(m map[string]any) { m["name"] = "" },
		func(m map[string]any) { m["frequency"] = "weekly"; delete(m, "day_of_week") },
		func(m map[string]any) { m["day_of_month"] = 29 },
		func(m map[string]any) { m["send_hour"] = 24 },
		func(m map[string]any) { m["period_kind"] = "last_n_days" },
		func(m map[string]any) { m["period_kind"] = "forever" },
		func(m map[string]any) { m["vehicle_scope"] = "selected"; m["vehicle_ids"] = []int64{} },
		func(m map[string]any) { m["metrics"] = []string{"expense_category:1"} }, // expenses not in this build
	} {
		m := monthlyReport()
		mut(m)
		bad = append(bad, m)
	}
	for i, m := range bad {
		if st, b := alice.do("POST", "/api/reports", m); st != 422 {
			t.Errorf("bad report %d accepted: %d %s", i, st, b)
		}
	}

	// Deleting a vehicle removes it from reports; deleting a report removes its history.
	if st, _ := alice.do("DELETE", fmt.Sprintf("/api/vehicles/%d", veh), nil); st != 204 && st != 200 {
		t.Fatalf("delete vehicle: %d", st)
	}
	_, b = alice.do("GET", fmt.Sprintf("/api/reports/%d", id), nil)
	if !strings.Contains(string(b), `"vehicle_ids":[]`) {
		t.Errorf("vehicle not removed from report: %s", b)
	}
	if st, _ := alice.do("DELETE", fmt.Sprintf("/api/reports/%d", id), nil); st != 204 {
		t.Errorf("delete report: %d", st)
	}
	if st, _ := alice.do("GET", fmt.Sprintf("/api/report-runs/%d", runs[0].ID), nil); st != 404 {
		t.Errorf("run survived report delete: %d", st)
	}
}

func TestReportsLimit(t *testing.T) {
	h, _, _ := reportsHarness(t)
	h.user("admin", RoleAdmin)
	alice := h.user("alice", RoleUser)
	for i := 0; i < maxReportsPerUser; i++ {
		alice.mustID("POST", "/api/reports", monthlyReport())
	}
	if st, _ := alice.do("POST", "/api/reports", monthlyReport()); st != 409 {
		t.Errorf("report over the limit: %d", st)
	}
}

// A report covers only what its owner can see at the time: shared vehicles
// with shared expense categories, and nothing once access is removed.
func TestReportsSharing(t *testing.T) {
	h, cm, _ := reportsHarness(t)
	admin := h.user("admin", RoleAdmin)
	alice := h.user("alice", RoleUser)
	bob := h.user("bob", RoleUser)
	verifyEmail(t, h, "bob", "bob@example.com")

	car := func(c *client, model string) int64 {
		return c.mustID("POST", "/api/vehicles", map[string]any{"make": "Saab", "model": model, "odometer_unit": "mi"})
	}
	aCar, bCar := car(alice, "Sonett"), car(bob, "Viggen")
	spend := func(c *client, veh int64, category string, cents, odo int) {
		cats := c.expenses(veh)
		c.mustID("POST", fmt.Sprintf("/api/vehicles/%d/expenses", veh), map[string]any{
			"category_id": cats.category(t, category), "expense_date": "2026-11-05", "amount_cents": cents, "odometer": odo})
	}
	spend(alice, aCar, "Tolls", 700, 1000)
	spend(alice, aCar, "Tolls", 300, 1400)
	spend(alice, aCar, "Insurance", 50000, 1400) // private category
	spend(bob, bCar, "Tolls", 100, 200)

	if st, b := admin.do("POST", "/api/admin/step-up", map[string]string{"password": testPassword}); st != 200 && st != 204 {
		t.Fatalf("step up: %d %s", st, b)
	}
	bobID := h.userID("bob")
	admin.setAccess(bobID, map[string]any{"mode": "specific", "grants": []map[string]any{{"vehicle_id": aCar, "level": "view"}}})

	var tolls int64
	cats := bob.expenses(bCar)
	tolls = cats.category(t, "Tolls")
	def := monthlyReport()
	def["metrics"] = []string{"distance", "other_spend", "total_spend", fmt.Sprintf("expense_category:%d", tolls)}
	def["per_vehicle"] = true

	type result struct {
		Total struct {
			Values map[string]*float64 `json:"values"`
		} `json:"total"`
	}
	preview := func() (result, string) {
		st, b := bob.do("POST", "/api/reports/preview", def)
		if st != 200 {
			t.Fatalf("preview: %d %s", st, b)
		}
		var res result
		json.Unmarshal(b, &res)
		return res, string(b)
	}
	check := func(res result, body, key string, want float64) {
		t.Helper()
		if v := res.Total.Values[key]; v == nil || *v != want {
			t.Errorf("%s, want %v: %s", key, want, body)
		}
	}
	res, body := preview()
	check(res, body, "other_spend", 11) // 7 + 3 shared tolls + 1 of bob's; not the insurance
	check(res, body, "total_spend", 11)
	check(res, body, fmt.Sprintf("expense_category:%d", tolls), 11)
	check(res, body, "distance", 400) // from expense odometer readings
	if !strings.Contains(body, "shared by alice") {
		t.Errorf("shared vehicle not labelled: %s", body)
	}

	// Alice never sees Bob's car, and cannot read Bob's reports.
	if st, b := alice.do("POST", "/api/reports", monthlyReport(bCar)); st != 422 {
		t.Errorf("report on an unshared car: %d %s", st, b)
	}
	id := bob.mustID("POST", "/api/reports", def)
	picked := bob.mustID("POST", "/api/reports", monthlyReport(aCar))
	if st, b := bob.do("POST", fmt.Sprintf("/api/reports/%d/send", id), map[string]any{}); st != 200 {
		t.Fatalf("send: %d %s", st, b)
	}
	var runs []runDTO
	_, b := bob.do("GET", fmt.Sprintf("/api/reports/%d/runs", id), nil)
	json.Unmarshal(b, &runs)
	if len(runs) != 1 {
		t.Fatalf("runs: %s", b)
	}
	runPath := fmt.Sprintf("/api/report-runs/%d", runs[0].ID)
	if st, _ := alice.do("GET", runPath, nil); st != 404 {
		t.Errorf("alice read bob's run: %d", st)
	}

	// Revoke: the next report leaves the car out, and stored copies that
	// include it can no longer be read.
	admin.setAccess(bobID, map[string]any{"mode": "own"})
	res, body = preview()
	check(res, body, "other_spend", 1)
	if strings.Contains(body, "Sonett") {
		t.Errorf("revoked car still in preview: %s", body)
	}
	for _, p := range []string{runPath, runPath + "/csv"} {
		if st, b := bob.do("GET", p, nil); st != 404 {
			t.Errorf("GET %s after revoke: %d %s", p, st, b)
		}
	}
	if _, b := bob.do("GET", fmt.Sprintf("/api/reports/%d/runs", id), nil); strings.TrimSpace(string(b)) != "[]" {
		t.Errorf("runs after revoke: %s", b)
	}
	if _, b := bob.do("GET", fmt.Sprintf("/api/reports/%d", picked), nil); !strings.Contains(string(b), `"vehicle_ids":[]`) {
		t.Errorf("revoked car still listed: %s", b)
	}
	sent := cm.count()
	if st, b := bob.do("POST", fmt.Sprintf("/api/reports/%d/send", picked), map[string]any{}); st == 200 {
		if m := cm.last(); cm.count() > sent && strings.Contains(m.Body+m.HTML, "Sonett") {
			t.Errorf("revoked car emailed: %s", m.Body)
		}
	} else if st >= 500 {
		t.Errorf("send with no vehicles: %d %s", st, b)
	}
}
