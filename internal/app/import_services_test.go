package app

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestImportFuellyServices(t *testing.T) {
	h := newHarness(t)
	alice := h.user("alice", RoleUser)
	veh := alice.mustID("POST", "/api/vehicles", map[string]any{"make": "Toyota", "model": "Tacoma", "odometer_unit": "mi"})
	data := fixture(t, "fuelly_services.csv")
	opts := map[string]any{"source": "fuelly", "vehicle_id": veh}

	var types []struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
	}
	_, b := alice.do("GET", "/api/service-types", nil)
	if err := json.Unmarshal(b, &types); err != nil {
		t.Fatalf("types: %v %s", err, b)
	}
	var oil, tires int64
	for _, x := range types {
		switch x.Name {
		case "Oil & filter change":
			oil = x.ID
		case "Tire replacement":
			tires = x.ID
		}
	}
	// Already logged: the same visit as a fixture row under another name, and
	// something else on the date of another row.
	for _, rec := range []map[string]any{
		{"service_type_id": tires, "service_date": "2023-06-20", "odometer": 52000, "cost_cents": 90000},
		{"service_type_id": tires, "service_date": "2024-02-03", "odometer": 55000},
	} {
		rec["performed_by"] = "shop"
		alice.mustID("POST", fmt.Sprintf("/api/vehicles/%d/service", veh), rec)
	}
	alice.mustID("POST", fmt.Sprintf("/api/vehicles/%d/reminders", veh), map[string]any{
		"title": "Oil", "service_type_id": oil, "due_mode": "distance", "due_odometer": 65000, "interval_distance": 5000})
	// The distance remaining follows the odometer; the due point must not move.
	due := func() string {
		_, b := alice.do("GET", fmt.Sprintf("/api/vehicles/%d/reminders", veh), nil)
		var out []struct {
			Odo       *int64 `json:"due_odometer"`
			Completed bool   `json:"completed"`
		}
		if err := json.Unmarshal(b, &out); err != nil || len(out) != 1 || out[0].Odo == nil {
			t.Fatalf("reminders: %s", b)
		}
		return fmt.Sprint(*out[0].Odo, out[0].Completed)
	}
	before := due()

	st, b := alice.importReq("/api/import/preview", "services.csv", data, opts)
	if st != 200 {
		t.Fatalf("preview %d %s", st, b)
	}
	p := decodePreview(t, b)
	if p.Counts.Service != 6 || p.Counts.Duplicates != 1 || p.Counts.Errors != 0 {
		t.Fatalf("preview counts %+v", p.Counts)
	}
	if !strings.Contains(string(b), "possible duplicate") || !strings.Contains(string(b), "same date, odometer and cost") {
		t.Fatalf("duplicates not flagged: %s", b)
	}

	if st, b := alice.importReq("/api/import/commit", "services.csv", data, opts); st != 201 {
		t.Fatalf("commit %d %s", st, b)
	}
	if after := due(); after != before {
		t.Fatalf("import changed the schedule: %s, then %s", before, after)
	}
	_, b = alice.importReq("/api/import/preview", "services.csv", data, opts)
	if p := decodePreview(t, b); p.Counts.Service != 0 || p.Counts.Duplicates != 7 {
		t.Fatalf("re-preview %+v", p.Counts)
	}
}
