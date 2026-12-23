package app

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/Drivestead/drivestead/internal/db/store"
)

func TestPredatesSchedule(t *testing.T) {
	num := func(n int64) *int64 { return &n }
	str := func(s string) *string { return &s }
	day := func(s string) time.Time {
		d, err := time.Parse(time.DateOnly, s)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	created := day("2026-12-01").Unix()
	either := store.Reminder{DueMode: "either", DueOdometer: num(55000), DueDate: str("2027-06-01"),
		IntervalDistance: num(5000), IntervalMonths: num(6), CreatedAt: created}
	distance := store.Reminder{DueMode: "distance", DueOdometer: num(55000), IntervalDistance: num(5000), CreatedAt: created}
	once := store.Reminder{DueMode: "distance", DueOdometer: num(100000), CreatedAt: created}

	for _, c := range []struct {
		name string
		rem  store.Reminder
		odo  *int64
		date string
		want bool
	}{
		{"old receipt", either, num(8000), "2019-03-01", true},
		{"old receipt, no odometer", either, nil, "2019-03-01", true},
		{"current service", either, num(52000), "2026-12-20", false},
		{"newer date but lower odometer", either, num(8000), "2026-12-20", true},
		{"distance, old reading", distance, num(8000), "2019-03-01", true},
		{"distance, old, no odometer", distance, nil, "2019-03-01", true},
		{"distance, recent, no odometer", distance, nil, "2026-11-20", false},
		{"one-off, old", once, num(8000), "2019-03-01", true},
		{"one-off, just before it was made", once, num(99000), "2026-11-20", false},
	} {
		if got := predatesSchedule(c.rem, c.odo, day(c.date)); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestOldServiceRecordKeepsSchedule(t *testing.T) {
	h := newHarness(t)
	alice := h.user("alice", RoleUser)
	veh := alice.mustID("POST", "/api/vehicles", map[string]any{"make": "Testmake", "model": "Alpha", "odometer_unit": "mi"})
	typ := alice.mustID("POST", "/api/service-types", map[string]any{"name": "Test oil"})
	alice.mustID("POST", fmt.Sprintf("/api/vehicles/%d/reminders", veh), map[string]any{
		"title": "Oil", "service_type_id": typ, "due_mode": "either", "due_odometer": 55000, "due_date": "2020-06-01",
		"interval_distance": 5000, "interval_months": 6})

	log := func(date string, odo int64) (done []int64, skipped []skippedReminder) {
		st, b := alice.do("POST", fmt.Sprintf("/api/vehicles/%d/service", veh), map[string]any{
			"service_type_id": typ, "service_date": date, "odometer": odo, "performed_by": "diy", "complete_reminders": true})
		var out struct {
			Completed []int64           `json:"completed_reminders"`
			Skipped   []skippedReminder `json:"skipped_reminders"`
		}
		if st != 201 || json.Unmarshal(b, &out) != nil {
			t.Fatalf("log service: %d %s", st, b)
		}
		return out.Completed, out.Skipped
	}
	due := func() (int64, string) {
		_, b := alice.do("GET", fmt.Sprintf("/api/vehicles/%d/reminders", veh), nil)
		var out []struct {
			Odo  int64  `json:"due_odometer"`
			Date string `json:"due_date"`
		}
		if err := json.Unmarshal(b, &out); err != nil || len(out) != 1 {
			t.Fatalf("reminders: %s", b)
		}
		return out[0].Odo, out[0].Date
	}

	if done, skipped := log("2019-03-01", 8000); len(done) != 0 || len(skipped) != 1 || skipped[0].Title != "Oil" {
		t.Fatalf("old record: done %v, skipped %v", done, skipped)
	}
	if odo, date := due(); odo != 55000 || date != "2020-06-01" {
		t.Fatalf("old record moved the schedule to %d, %s", odo, date)
	}
	if done, skipped := log("2026-01-15", 52000); len(done) != 1 || len(skipped) != 0 {
		t.Fatalf("current record: done %v, skipped %v", done, skipped)
	}
	if odo, date := due(); odo != 57000 || date != "2026-07-15" {
		t.Fatalf("current record: schedule is %d, %s", odo, date)
	}
}
