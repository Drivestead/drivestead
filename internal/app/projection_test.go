package app

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Drivestead/drivestead/internal/db/store"
	"github.com/Drivestead/drivestead/internal/mail"
)

type captureMailer struct {
	mu   sync.Mutex
	sent []mail.Message
}

func (c *captureMailer) Send(_ context.Context, _ mail.Settings, m mail.Message) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sent = append(c.sent, m)
	return nil
}

type reminderOut struct {
	ID                  int64  `json:"id"`
	Status              string `json:"status"`
	StatusEstimated     bool   `json:"status_estimated"`
	DistanceRemaining   *int64 `json:"distance_remaining"`
	EstimateUnavailable string `json:"estimate_unavailable"`
	LastReadingDate     string `json:"last_reading_date"`
	Estimate            *struct {
		DueDate           string  `json:"due_date"`
		DaysRemaining     int     `json:"days_remaining"`
		DistanceRemaining int64   `json:"distance_remaining"`
		Odometer          int64   `json:"odometer"`
		RatePerDay        float64 `json:"rate_per_day"`
		Confidence        string  `json:"confidence"`
		Readings          int     `json:"readings"`
		LastReadingDate   string  `json:"last_reading_date"`
	} `json:"estimate"`
}

func reminderByID(t *testing.T, c *client, path string, id int64) reminderOut {
	t.Helper()
	st, b := c.do("GET", path, nil)
	if st != 200 {
		t.Fatalf("GET %s: %d %s", path, st, b)
	}
	var list []reminderOut
	if err := json.Unmarshal(b, &list); err != nil {
		t.Fatal(err)
	}
	for _, r := range list {
		if r.ID == id {
			return r
		}
	}
	t.Fatalf("reminder %d not in %s", id, b)
	return reminderOut{}
}

// End to end: fill-ups every week at 40 mi/day give a high-confidence
// projection. A distance schedule not yet reached on record becomes an
// estimated "upcoming" with a predicted date, on the reminder list, on the
// dashboard and in the email, which says it is an estimate.
func TestMileageProjectionEndToEnd(t *testing.T) {
	h := newHarness(t)
	h.user("admin", RoleAdmin)
	alice := h.user("alice", RoleUser)
	bob := h.user("bob", RoleUser)

	// Noon UTC, Dec 18 2026; alice's zone is the default (UTC).
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	h.srv.now = func() time.Time { return now }

	veh := alice.mustID("POST", "/api/vehicles", map[string]any{"make": "Honda", "model": "Civic", "odometer_unit": "mi"})
	// 17 weekly fill-ups, the last 2 days ago at 30,000 + 16×280 = 34,480.
	for i := range 17 {
		at := now.AddDate(0, 0, -2-(16-i)*7)
		alice.mustID("POST", fmt.Sprintf("/api/vehicles/%d/fuel", veh), map[string]any{
			"filled_at": at.Unix(), "odometer": 30_000 + i*280, "volume": f(10), "price_per_unit": f(3),
			"volume_unit": "gal_us", "is_full": true})
	}
	// Estimated today: 34,480 + 2×40 = 34,560. Due at 35,100: 620 to go on record
	// (outside the 500 mi lead), but 540 by estimate, reached in 14 days, which
	// is inside the 14-day lead.
	soon := alice.mustID("POST", fmt.Sprintf("/api/vehicles/%d/reminders", veh), map[string]any{
		"title": "Oil change", "due_mode": "distance", "due_odometer": 35_100})
	// Due at 40,000: 5,440 to go, 136 days. Shown, status OK.
	later := alice.mustID("POST", fmt.Sprintf("/api/vehicles/%d/reminders", veh), map[string]any{
		"title": "Tire rotation", "due_mode": "distance", "due_odometer": 40_000})
	// Already passed on record: no projection.
	passed := alice.mustID("POST", fmt.Sprintf("/api/vehicles/%d/reminders", veh), map[string]any{
		"title": "Wipers", "due_mode": "distance", "due_odometer": 34_000})

	r := reminderByID(t, alice, "/api/reminders", soon)
	if r.Status != "upcoming" || !r.StatusEstimated {
		t.Fatalf("soon: status %s estimated %v, want estimated upcoming", r.Status, r.StatusEstimated)
	}
	if r.DistanceRemaining == nil || *r.DistanceRemaining != 620 {
		t.Fatalf("recorded remaining = %v, want 620 (from the last real reading)", r.DistanceRemaining)
	}
	e := r.Estimate
	if e == nil || e.Confidence != "high" || e.Odometer != 34_560 || e.DistanceRemaining != 540 ||
		e.DaysRemaining != 14 || e.DueDate != "2027-01-01" || e.LastReadingDate != "2026-12-16" || e.Readings != 17 {
		t.Fatalf("soon estimate = %+v", e)
	}

	r = reminderByID(t, alice, fmt.Sprintf("/api/vehicles/%d/reminders", veh), later)
	if r.Status != "ok" || r.StatusEstimated || r.Estimate == nil || r.Estimate.DaysRemaining != 136 {
		t.Fatalf("later: %+v %+v", r, r.Estimate)
	}
	r = reminderByID(t, alice, "/api/reminders", passed)
	if r.Status == "ok" || r.StatusEstimated || r.Estimate != nil || r.EstimateUnavailable != "" {
		t.Fatalf("passed on record: %+v", r)
	}

	// Dashboard lists the estimated item with its estimate.
	st, b := alice.do("GET", "/api/dashboard", nil)
	if st != 200 {
		t.Fatalf("dashboard: %d %s", st, b)
	}
	var dash struct {
		Reminders []reminderOut `json:"reminders"`
	}
	json.Unmarshal(b, &dash)
	var found bool
	for _, d := range dash.Reminders {
		if d.ID == soon {
			found = d.StatusEstimated && d.Estimate != nil && d.Estimate.DueDate == "2027-01-01"
		}
		if d.ID == later {
			t.Fatal("an OK reminder must not be on the dashboard attention list")
		}
	}
	if !found {
		t.Fatalf("dashboard missing estimated reminder: %s", b)
	}

	// Another user can't see it, and gets nothing about alice's vehicle.
	st, b = bob.do("GET", "/api/reminders", nil)
	if st != 200 || strings.TrimSpace(string(b)) != "[]" {
		t.Fatalf("bob sees: %d %s", st, b)
	}

	// Email: turn SMTP on, verify alice's address, run the job.
	ctx := context.Background()
	mc := &captureMailer{}
	h.srv.mail = mc
	if err := h.srv.db.W.SetSystemSetting(ctx, store.SetSystemSettingParams{
		Key: settingSMTP, Value: `{"enabled":true,"host":"smtp.invalid","port":587,"tls_mode":"starttls","from_email":"vet@example.test"}`,
		UpdatedAt: now.Unix()}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.srv.db.Write.ExecContext(ctx,
		`UPDATE users SET email = 'alice@example.test', email_verified_at = ?, notify_email = 1 WHERE username = 'alice'`, now.Unix()); err != nil {
		t.Fatal(err)
	}
	h.srv.runReminderNotifications(ctx)
	if len(mc.sent) != 1 {
		t.Fatalf("sent %d emails, want 1", len(mc.sent))
	}
	body := mc.sent[0].Body
	for _, want := range []string{
		"[APPROACHING, ESTIMATED] Honda Civic: Oil change", "estimated due around Jan 1, 2027, about 540 mi to go",
		"high confidence", "Items marked ESTIMATED are projected from your recent driving",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("email body missing %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "Tire rotation") {
		t.Errorf("OK reminder must not be emailed:\n%s", body)
	}
	// Running again sends nothing new (state recorded).
	h.srv.runReminderNotifications(ctx)
	if len(mc.sent) != 1 {
		t.Fatalf("second run sent %d emails, want still 1", len(mc.sent))
	}
}

// Low-data vehicles get no estimate, with a reason the UI can show.
func TestMileageProjectionLowData(t *testing.T) {
	h := newHarness(t)
	h.user("admin", RoleAdmin)
	alice := h.user("alice", RoleUser)
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	h.srv.now = func() time.Time { return now }

	// One fill-up only.
	thin := alice.mustID("POST", "/api/vehicles", map[string]any{"make": "Ford", "model": "Ranger", "odometer_unit": "mi"})
	alice.mustID("POST", fmt.Sprintf("/api/vehicles/%d/fuel", thin), map[string]any{
		"filled_at": now.AddDate(0, 0, -3).Unix(), "odometer": 12_000, "volume": f(10), "price_per_unit": f(3),
		"volume_unit": "gal_us", "is_full": true})
	thinRem := alice.mustID("POST", fmt.Sprintf("/api/vehicles/%d/reminders", thin), map[string]any{
		"title": "Oil", "due_mode": "distance", "due_odometer": 12_100})

	// Plenty of data but archived.
	arch := alice.mustID("POST", "/api/vehicles", map[string]any{"make": "Mazda", "model": "MX-5", "odometer_unit": "km"})
	for i := range 10 {
		alice.mustID("POST", fmt.Sprintf("/api/vehicles/%d/fuel", arch), map[string]any{
			"filled_at": now.AddDate(0, 0, -1-(9-i)*7).Unix(), "odometer": 5_000 + i*300, "volume": f(30), "price_per_unit": f(1.8),
			"volume_unit": "l", "is_full": true})
	}
	archRem := alice.mustID("POST", fmt.Sprintf("/api/vehicles/%d/reminders", arch), map[string]any{
		"title": "Oil", "due_mode": "distance", "due_odometer": 7_800})
	if st, b := alice.do("PUT", fmt.Sprintf("/api/vehicles/%d", arch), map[string]any{
		"make": "Mazda", "model": "MX-5", "odometer_unit": "km", "archived": true}); st != 200 {
		t.Fatalf("archive: %d %s", st, b)
	}

	// Date-only reminder: projection is irrelevant, no reason given.
	dateRem := alice.mustID("POST", fmt.Sprintf("/api/vehicles/%d/reminders", thin), map[string]any{
		"title": "Inspection", "due_mode": "date", "due_date": "2027-03-01"})

	for _, tc := range []struct {
		id     int64
		reason string
	}{{thinRem, "too_few"}, {archRem, "archived"}, {dateRem, ""}} {
		r := reminderByID(t, alice, "/api/reminders", tc.id)
		if r.Estimate != nil || r.StatusEstimated || r.EstimateUnavailable != tc.reason {
			t.Errorf("reminder %d: estimate %+v estimated %v reason %q, want reason %q",
				tc.id, r.Estimate, r.StatusEstimated, r.EstimateUnavailable, tc.reason)
		}
	}
}

// Without a reading for over 90 days there is no estimate, only what is on
// record and the calendar. A new fill-up brings the estimate back.
func TestMileageProjectionStopsWithoutReadings(t *testing.T) {
	h := newHarness(t)
	h.user("admin", RoleAdmin)
	alice := h.user("alice", RoleUser)
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	h.srv.now = func() time.Time { return now }

	veh := alice.mustID("POST", "/api/vehicles", map[string]any{"make": "Subaru", "model": "Outback", "odometer_unit": "mi"})
	fill := func(daysAgo, odo int) {
		alice.mustID("POST", fmt.Sprintf("/api/vehicles/%d/fuel", veh), map[string]any{
			"filled_at": now.AddDate(0, 0, -daysAgo).Unix(), "odometer": odo, "volume": f(10), "price_per_unit": f(3),
			"volume_unit": "gal_us", "is_full": true})
	}
	for i := range 10 {
		fill(91+(9-i)*7, 50_000+i*200) // the last one 91 days ago, at 51,800
	}
	add := func(body map[string]any) int64 {
		return alice.mustID("POST", fmt.Sprintf("/api/vehicles/%d/reminders", veh), body)
	}
	oil := add(map[string]any{"title": "Oil change", "due_mode": "distance", "due_odometer": 54_000})
	near := add(map[string]any{"title": "Wipers", "due_mode": "distance", "due_odometer": 52_000})
	dated := add(map[string]any{"title": "Coolant", "due_mode": "either", "due_odometer": 60_000, "due_date": "2026-12-25"})

	for _, tc := range []struct {
		id     int64
		status string
	}{{oil, "ok"}, {near, "upcoming"}, {dated, "upcoming"}} {
		r := reminderByID(t, alice, "/api/reminders", tc.id)
		if r.Estimate != nil || r.EstimateUnavailable != "stale" || r.LastReadingDate != "2026-09-18" {
			t.Errorf("reminder %d: estimate %+v reason %q since %q, want none, stale since 2026-09-18", tc.id, r.Estimate, r.EstimateUnavailable, r.LastReadingDate)
		}
		if r.Status != tc.status || r.StatusEstimated {
			t.Errorf("reminder %d: status %s estimated %v, want %s from the record or calendar", tc.id, r.Status, r.StatusEstimated, tc.status)
		}
	}

	fill(0, 51_900)
	r := reminderByID(t, alice, "/api/reminders", oil)
	if r.Estimate == nil || r.Estimate.Confidence != "low" || r.EstimateUnavailable != "" || r.LastReadingDate != "" {
		t.Fatalf("after a new fill-up: estimate %+v reason %q, want a low-confidence estimate", r.Estimate, r.EstimateUnavailable)
	}
}
