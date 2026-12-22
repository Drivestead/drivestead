package app

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/Drivestead/drivestead/internal/db/store"
)

func i64(v int64) *int64 { return &v }

// hist builds n full fills a day apart, 300 mi and 10 gal each (30 mpg).
func histLogs(n int) []store.FuelLog {
	var out []store.FuelLog
	for i := 0; i < n; i++ {
		out = append(out, store.FuelLog{
			ID: int64(i + 1), FilledAt: int64(1_700_000_000 + i*86400), Odometer: i64(int64(10_000 + i*300)),
			VolumeMilli: 10_000, VolumeUnit: "gal_us", IsFull: 1,
		})
	}
	return out
}

func codes(ws []odoWarning) []string {
	var c []string
	for _, w := range ws {
		c = append(c, w.Code)
	}
	return c
}

func hasCode(ws []odoWarning, code string) bool {
	for _, w := range ws {
		if w.Code == code {
			return true
		}
	}
	return false
}

func TestCheckOdometer(t *testing.T) {
	veh := store.Vehicle{ID: 1, OdometerUnit: "mi"}
	logs := histLogs(5) // last: odo 11,200 at day 4
	next := int64(1_700_000_000 + 5*86400)
	cases := []struct {
		name string
		veh  store.Vehicle
		logs []store.FuelLog
		cand odoCandidate
		want string // "" means no warnings
	}{
		{"normal fill", veh, logs, odoCandidate{FilledAt: next, Odometer: i64(11_500), VolumeMilli: 10_000, VolumeUnit: "gal_us", IsFull: true}, ""},
		{"lower than previous", veh, logs, odoCandidate{FilledAt: next, Odometer: i64(11_150), VolumeMilli: 10_000, VolumeUnit: "gal_us", IsFull: true}, "odometer_lower"},
		{"higher than later (back-entered)", veh, logs, odoCandidate{FilledAt: 1_700_000_000 + 86400/2, Odometer: i64(10_400), VolumeMilli: 5_000, VolumeUnit: "gal_us", IsFull: false}, "odometer_higher_than_later"},
		{"extra digit typed", veh, logs, odoCandidate{FilledAt: next, Odometer: i64(115_000), VolumeMilli: 10_000, VolumeUnit: "gal_us", IsFull: true}, "odometer_jump"},
		{"jump ok when previous missed", veh, logs, odoCandidate{FilledAt: next, Odometer: i64(13_000), VolumeMilli: 10_000, VolumeUnit: "gal_us", IsFull: true, MissedPrevious: true}, ""},
		{"economy too good", veh, logs, odoCandidate{FilledAt: next, Odometer: i64(11_200 + 400), VolumeMilli: 8_000, VolumeUnit: "gal_us", IsFull: true}, "economy_high"},
		{"economy too poor", veh, logs, odoCandidate{FilledAt: next, Odometer: i64(11_200 + 100), VolumeMilli: 10_000, VolumeUnit: "gal_us", IsFull: true}, "economy_low"},
		{"partial fill skips economy", veh, logs, odoCandidate{FilledAt: next, Odometer: i64(11_200 + 100), VolumeMilli: 10_000, VolumeUnit: "gal_us", IsFull: false}, ""},
		{"no history, flat cap ok", veh, nil, odoCandidate{FilledAt: next, Odometer: i64(50_000), VolumeMilli: 10_000, VolumeUnit: "gal_us", IsFull: true}, ""},
		{"thin history, flat cap", veh, histLogs(2), odoCandidate{FilledAt: next, Odometer: i64(10_300 + 2_500), VolumeMilli: 10_000, VolumeUnit: "gal_us", IsFull: true}, "odometer_jump"},
		{"below purchase odometer", store.Vehicle{OdometerUnit: "mi", PurchaseOdometer: i64(40_000)}, nil, odoCandidate{FilledAt: next, Odometer: i64(4_000), VolumeMilli: 10_000, VolumeUnit: "gal_us", IsFull: true}, "odometer_below_purchase"},
		{"km vehicle in litres", store.Vehicle{OdometerUnit: "km"}, kmLogs(), odoCandidate{FilledAt: next, Odometer: i64(20_000 + 4*500 + 520), VolumeMilli: 40_000, VolumeUnit: "l", IsFull: true}, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ws := checkOdometer(c.veh, c.logs, c.cand)
			if c.want == "" {
				if len(ws) != 0 {
					t.Fatalf("want no warnings, got %v", codes(ws))
				}
				return
			}
			if !hasCode(ws, c.want) {
				t.Fatalf("want %s, got %v", c.want, codes(ws))
			}
		})
	}
}

func kmLogs() []store.FuelLog {
	var out []store.FuelLog
	for i := 0; i < 5; i++ {
		out = append(out, store.FuelLog{
			ID: int64(i + 1), FilledAt: int64(1_700_000_000 + i*86400), Odometer: i64(int64(20_000 + i*500)),
			VolumeMilli: 40_000, VolumeUnit: "l", IsFull: 1,
		})
	}
	return out
}

func TestCheckOdometerEditSkipsSelf(t *testing.T) {
	veh := store.Vehicle{OdometerUnit: "mi"}
	logs := histLogs(5)
	// Re-saving record 5 with its own values must not compare it to itself.
	l := logs[4]
	ws := checkOdometer(veh, logs, odoCandidate{ID: l.ID, FilledAt: l.FilledAt, Odometer: l.Odometer, VolumeMilli: l.VolumeMilli, VolumeUnit: l.VolumeUnit, IsFull: true})
	if len(ws) != 0 {
		t.Fatalf("unexpected warnings on unchanged edit: %v", codes(ws))
	}
	// Moving record 3 below record 2 is flagged.
	ws = checkOdometer(veh, logs, odoCandidate{ID: 3, FilledAt: logs[2].FilledAt, Odometer: i64(10_100), VolumeMilli: 10_000, VolumeUnit: "gal_us", IsFull: true})
	if !hasCode(ws, "odometer_lower") {
		t.Fatalf("want odometer_lower, got %v", codes(ws))
	}
}

func TestCheckTripMode(t *testing.T) {
	veh := store.Vehicle{OdometerUnit: "mi"}
	logs := histLogs(5)
	next := int64(1_700_000_000 + 5*86400)
	tenths := func(v int64) *int64 { return i64(v * 10) }
	ws := checkOdometer(veh, logs, odoCandidate{FilledAt: next, TripTenths: tenths(305), VolumeMilli: 10_000, VolumeUnit: "gal_us", IsFull: true})
	if len(ws) != 0 {
		t.Fatalf("normal trip flagged: %v", codes(ws))
	}
	ws = checkOdometer(veh, logs, odoCandidate{FilledAt: next, TripTenths: tenths(3050), VolumeMilli: 10_000, VolumeUnit: "gal_us", IsFull: true})
	if !hasCode(ws, "trip_jump") {
		t.Fatalf("want trip_jump, got %v", codes(ws))
	}
	ws = checkOdometer(veh, logs, odoCandidate{FilledAt: next, Odometer: i64(11_500), TripTenths: tenths(200), VolumeMilli: 10_000, VolumeUnit: "gal_us", IsFull: true})
	if !hasCode(ws, "trip_mismatch") {
		t.Fatalf("want trip_mismatch, got %v", codes(ws))
	}
	ws = checkOdometer(veh, logs, odoCandidate{FilledAt: next, Odometer: i64(11_500), TripTenths: tenths(298), VolumeMilli: 10_000, VolumeUnit: "gal_us", IsFull: true})
	if hasCode(ws, "trip_mismatch") {
		t.Fatalf("small trip/odometer difference flagged: %v", codes(ws))
	}
}

func TestGroupThousands(t *testing.T) {
	for in, want := range map[int64]string{0: "0", 999: "999", 1000: "1,000", 1234567: "1,234,567", -4500: "-4,500"} {
		if got := groupThousands(in); got != want {
			t.Errorf("groupThousands(%d) = %q, want %q", in, got, want)
		}
	}
}

// TestFuelOdometerConfirmAPI exercises the 422 / confirm_odometer round trip.
func TestFuelOdometerConfirmAPI(t *testing.T) {
	h := newHarness(t)
	alice := h.user("alice", "admin")
	veh := alice.mustID("POST", "/api/vehicles", map[string]any{"make": "Honda", "model": "Fit", "odometer_unit": "mi"})
	path := fmt.Sprintf("/api/vehicles/%d/fuel", veh)
	fill := func(at, odo int64, extra map[string]any) map[string]any {
		m := map[string]any{"filled_at": at, "odometer": odo, "volume": f(10), "price_per_unit": f(3), "volume_unit": "gal_us", "is_full": true}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	st, body := alice.do("POST", path, fill(1_760_000_000, 50_000, nil))
	var created struct {
		Log fuelDTO `json:"log"`
	}
	json.Unmarshal(body, &created)
	first := created.Log.ID
	if st != 201 || first == 0 {
		t.Fatalf("first fill: %d %s", st, body)
	}

	st, body = alice.do("POST", path, fill(1_760_100_000, 49_000, nil))
	if st != 422 {
		t.Fatalf("lower reading: want 422, got %d %s", st, body)
	}
	var e struct {
		Code     string            `json:"code"`
		Fields   map[string]string `json:"fields"`
		Warnings []odoWarning      `json:"warnings"`
	}
	json.Unmarshal(body, &e)
	if e.Code != "odometer_confirm" || e.Fields["odometer"] == "" || len(e.Warnings) != 1 || e.Warnings[0].Code != "odometer_lower" {
		t.Fatalf("unexpected body: %s", body)
	}
	// Nothing was saved.
	_, list := alice.do("GET", path, nil)
	var l struct {
		Logs []fuelDTO `json:"logs"`
	}
	json.Unmarshal(list, &l)
	if len(l.Logs) != 1 {
		t.Fatalf("rejected fill-up was saved: %s", list)
	}

	// Confirmed: saved, and the response echoes what was overridden.
	st, body = alice.do("POST", path, fill(1_760_100_000, 49_000, map[string]any{"confirm_odometer": true}))
	if st != 201 {
		t.Fatalf("confirmed save: %d %s", st, body)
	}
	var ok struct {
		Log      fuelDTO  `json:"log"`
		Warnings []string `json:"warnings"`
	}
	json.Unmarshal(body, &ok)
	if len(ok.Warnings) != 1 {
		t.Fatalf("want 1 echoed warning, got %s", body)
	}

	// Editing only the notes of the flagged record doesn't re-ask.
	upd := fill(1_760_100_000, 49_000, map[string]any{"notes": "new odometer cluster"})
	if st, body := alice.do("PUT", fmt.Sprintf("/api/fuel/%d", ok.Log.ID), upd); st != 200 {
		t.Fatalf("notes-only edit: %d %s", st, body)
	}
	// Changing the reading on the first record to an implausible value does.
	if st, body := alice.do("PUT", fmt.Sprintf("/api/fuel/%d", first), fill(1_760_000_000, 48_000, nil)); st != 200 {
		// 48,000 is below the later 49,000: consistent, no warning expected.
		t.Fatalf("consistent edit: %d %s", st, body)
	}
	if st, body := alice.do("PUT", fmt.Sprintf("/api/fuel/%d", first), fill(1_760_000_000, 60_000, nil)); st != 422 {
		t.Fatalf("edit above later reading: want 422, got %d %s", st, body)
	}
	// Unknown fields are still rejected (the flag is a declared field, not a loophole).
	if st, _ := alice.do("POST", path, fill(1_760_200_000, 49_300, map[string]any{"confirm": true})); st != 400 {
		t.Fatalf("unknown field accepted: %d", st)
	}
}
