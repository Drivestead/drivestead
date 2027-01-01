package app

import (
	"encoding/json"
	"fmt"
	"testing"
)

// "Mark done" logs a service record and names the scheduled service it came
// from, which is then marked done exactly once.
func TestServiceLoggedFromReminder(t *testing.T) {
	fx := newShareFixture(t)
	owner := fx.c["owner"]
	path := fmt.Sprintf("/api/vehicles/%d/service", fx.carA)

	typed := owner.mustID("POST", fmt.Sprintf("/api/vehicles/%d/reminders", fx.carA), map[string]any{
		"title": "Typed", "service_type_id": fx.ownerType, "due_mode": "distance", "due_odometer": 20000, "interval_distance": 5000})
	once := owner.mustID("POST", fmt.Sprintf("/api/vehicles/%d/reminders", fx.carA), map[string]any{
		"title": "Once", "due_mode": "date", "due_date": "2030-01-01"})

	type reminder struct {
		ID        int64  `json:"id"`
		Odo       *int64 `json:"due_odometer"`
		Completed bool   `json:"completed"`
	}
	state := func(id int64) reminder {
		t.Helper()
		_, b := owner.do("GET", fmt.Sprintf("/api/vehicles/%d/reminders", fx.carA), nil)
		var out []reminder
		if err := json.Unmarshal(b, &out); err != nil {
			t.Fatalf("reminders: %s", b)
		}
		for _, r := range out {
			if r.ID == id {
				return r
			}
		}
		t.Fatalf("reminder %d missing: %s", id, b)
		return reminder{}
	}
	log := func(who string, rem int64, extra map[string]any) (int, []int64) {
		t.Helper()
		body := map[string]any{"service_type_id": fx.ownerType, "service_date": "2026-12-20", "performed_by": "diy",
			"complete_reminders": true, "complete_reminder_id": rem}
		for k, v := range extra {
			body[k] = v
		}
		st, b := fx.c[who].do("POST", path, body)
		var out struct {
			Completed []int64 `json:"completed_reminders"`
		}
		json.Unmarshal(b, &out)
		return st, out.Completed
	}
	records := func() int {
		_, b := owner.do("GET", path, nil)
		var out []any
		json.Unmarshal(b, &out)
		return len(out)
	}

	before := records()
	for who, want := range map[string]int{"viewer": 403, "stranger": 404} {
		if st, _ := log(who, typed, nil); st != want {
			t.Errorf("%s: status %d, want %d", who, st, want)
		}
	}
	for name, id := range map[string]int64{"another car's": fx.carBRem, "a missing": 999999} {
		if st, _ := log("owner", id, nil); st != 422 {
			t.Errorf("%s reminder: status %d, want 422", name, st)
		}
	}
	if records() != before {
		t.Fatal("a refused request left a record behind")
	}

	// Named and matching by type: it moves once, by one interval.
	st, done := log("logger", typed, map[string]any{"odometer": 21000})
	if st != 201 || len(done) != 1 || done[0] != typed {
		t.Fatalf("typed: status %d, completed %v", st, done)
	}
	if r := state(typed); r.Odo == nil || *r.Odo != 26000 {
		t.Fatalf("typed reminder is due at %v, want 26000", r.Odo)
	}

	// A scheduled service with no type is completed all the same.
	st, done = log("owner", once, map[string]any{"complete_reminders": false})
	if st != 201 || len(done) != 1 || !state(once).Completed {
		t.Fatalf("one-off: status %d, completed %v", st, done)
	}
	before = records()
	if st, _ := log("owner", once, nil); st != 422 || records() != before {
		t.Fatalf("logging a finished one-off again: status %d, records %d", st, records())
	}
}
