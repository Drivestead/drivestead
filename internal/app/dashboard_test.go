package app

import (
	"encoding/json"
	"fmt"
	"math"
	"testing"
	"time"
)

// The per-vehicle cost per distance must cover only the odometer span that has
// records. A purchase odometer far below the first log used to inflate the
// distance and roughly halve the figure.
func TestDashboardCostPerDistanceIgnoresPurchaseOdometer(t *testing.T) {
	h := newHarness(t)
	h.user("admin", RoleAdmin)
	alice := h.user("alice", RoleUser)

	veh := alice.mustID("POST", "/api/vehicles", map[string]any{
		"make": "Toyota", "model": "Tacoma", "odometer_unit": "mi", "purchase_odometer": 10_000})
	// Two full fills 300 mi apart: 10 gal each at $3.00 = $30 each.
	for i, odo := range []int{20_000, 20_300} {
		alice.mustID("POST", fmt.Sprintf("/api/vehicles/%d/fuel", veh), map[string]any{
			"filled_at": 1_760_000_000 + i*86_400, "odometer": odo, "volume": f(10), "price_per_unit": f(3),
			"volume_unit": "gal_us", "is_full": true})
	}

	st, b := alice.do("GET", "/api/dashboard", nil)
	if st != 200 {
		t.Fatalf("dashboard: %d %s", st, b)
	}
	var d struct {
		Vehicles []struct {
			Fuel  *float64 `json:"fuel_cost_per_distance"`
			Total *float64 `json:"total_cost_per_distance"`
			Dist  float64  `json:"tracked_distance"`
		} `json:"vehicles"`
	}
	if err := json.Unmarshal(b, &d); err != nil || len(d.Vehicles) != 1 {
		t.Fatalf("decode: %v %s", err, b)
	}
	v := d.Vehicles[0]
	if v.Dist != 300 {
		t.Errorf("tracked distance = %v, want 300", v.Dist)
	}
	// $60 over 300 mi.
	if v.Total == nil || math.Abs(*v.Total-0.2) > 1e-9 {
		t.Errorf("total cost per distance = %v, want 0.2", v.Total)
	}
	// Fuel only over measured segments: the second fill's $30 over 300 mi.
	if v.Fuel == nil || math.Abs(*v.Fuel-0.1) > 1e-9 {
		t.Errorf("fuel cost per distance = %v, want 0.1", v.Fuel)
	}
}

// One service after a long gap must not put all the miles since the previous
// reading into this year, and without fuel there is no cost per distance.
func TestDashboardSplitsDistanceAfterGap(t *testing.T) {
	h := newHarness(t)
	h.user("admin", RoleAdmin)
	bob := h.user("bob", RoleUser)
	veh := bob.mustID("POST", "/api/vehicles", map[string]any{"make": "Testmake", "model": "Alpha", "odometer_unit": "mi"})
	year := h.srv.now().UTC().Year()
	typ := bob.mustID("POST", "/api/service-types", map[string]any{"name": "Made-up check"})
	for _, r := range []struct {
		date string
		odo  int
	}{{fmt.Sprintf("%d-01-01", year-1), 10_000}, {fmt.Sprintf("%d-01-01", year), 17_000}} {
		bob.mustID("POST", fmt.Sprintf("/api/vehicles/%d/service", veh), map[string]any{
			"service_date": r.date, "odometer": r.odo, "performed_by": "diy", "service_type_id": typ, "cost_cents": 4000})
	}
	st, b := bob.do("GET", "/api/dashboard", nil)
	var d struct {
		YTD struct {
			Distance  float64  `json:"distance"`
			Estimated bool     `json:"distance_estimated"`
			Cost      *float64 `json:"cost_per_distance"`
			NoFuel    bool     `json:"no_fuel"`
		} `json:"ytd"`
	}
	if err := json.Unmarshal(b, &d); st != 200 || err != nil {
		t.Fatalf("dashboard: %d %v %s", st, err, b)
	}
	// The reading is from January 1, so all the earlier miles were last year's.
	if d.YTD.Distance != 0 || !d.YTD.Estimated || d.YTD.Cost != nil || !d.YTD.NoFuel {
		t.Errorf("ytd = %+v", d.YTD)
	}
}

// The home page shows the vehicles used last. Only what someone did counts:
// not plans, not expenses a schedule added, not dates still to come.
func TestDashboardLastEntry(t *testing.T) {
	h := newHarness(t)
	pinNow(h, "2026-12-15T12:00:00Z")
	h.user("admin", RoleAdmin)
	alice := h.user("alice", RoleUser)
	now := h.srv.now().UTC()
	day := func(offset int) string { return now.AddDate(0, 0, offset).Format(time.DateOnly) }
	start := func(offset int) int64 {
		d := now.AddDate(0, 0, offset)
		return time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, time.UTC).Unix()
	}
	add := func() int64 {
		return alice.mustID("POST", "/api/vehicles", map[string]any{"make": "Test", "model": "Car", "odometer_unit": "mi"})
	}
	lastEntry := func(veh int64) *int64 {
		t.Helper()
		st, b := alice.do("GET", "/api/dashboard", nil)
		var d struct {
			Vehicles []struct {
				ID   int64  `json:"vehicle_id"`
				Last *int64 `json:"last_entry_at"`
			} `json:"vehicles"`
		}
		if err := json.Unmarshal(b, &d); st != 200 || err != nil {
			t.Fatalf("dashboard: %d %v %s", st, err, b)
		}
		for _, v := range d.Vehicles {
			if v.ID == veh {
				return v.Last
			}
		}
		t.Fatalf("vehicle %d missing: %s", veh, b)
		return nil
	}
	want := func(what string, veh, at int64) {
		t.Helper()
		if got := lastEntry(veh); got == nil || *got != at {
			t.Errorf("%s: last entry = %v, want %d", what, got, at)
		}
	}

	veh := add()
	if got := lastEntry(veh); got != nil {
		t.Errorf("without entries: last entry = %d, want null", *got)
	}
	alice.mustID("POST", fmt.Sprintf("/api/vehicles/%d/upgrades", veh), map[string]any{
		"name": "Roof rack", "category": "Exterior", "status": "planned"})
	if got := lastEntry(veh); got != nil {
		t.Errorf("planned upgrade: last entry = %d, want null", *got)
	}
	filled := now.AddDate(0, 0, -20).Unix()
	alice.mustID("POST", fmt.Sprintf("/api/vehicles/%d/fuel", veh), map[string]any{
		"filled_at": filled, "odometer": 1000, "volume": f(10), "price_per_unit": f(3), "volume_unit": "gal_us", "is_full": true})
	want("fill-up", veh, filled)
	// No cost: it still counts as an entry.
	alice.mustID("POST", fmt.Sprintf("/api/vehicles/%d/upgrades", veh), map[string]any{
		"name": "Floor mats", "category": "Interior", "status": "installed", "install_date": day(-9)})
	want("installed upgrade", veh, start(-9))
	loan := alice.expenses(veh).category(t, "Loan payment")
	alice.mustID("POST", fmt.Sprintf("/api/vehicles/%d/expense-recurrences", veh), map[string]any{
		"category_id": loan, "amount_cents": 35000, "interval_months": 1, "start_date": day(-2)})
	want("expense added by a schedule", veh, start(-9))
	expense := func(date string) {
		alice.mustID("POST", fmt.Sprintf("/api/vehicles/%d/expenses", veh), map[string]any{
			"category_id": loan, "expense_date": date, "amount_cents": 500})
	}
	expense(day(-5))
	want("expense", veh, start(-5))
	expense(day(30))
	want("expense in the future", veh, start(-5))
}

// The small chart on the home page: the last ten measured tanks, oldest first.
func TestDashboardRecentEconomy(t *testing.T) {
	h := newHarness(t)
	pinNow(h, "2026-12-15T12:00:00Z")
	h.user("admin", RoleAdmin)
	alice := h.user("alice", RoleUser)
	veh := alice.mustID("POST", "/api/vehicles", map[string]any{"make": "Test", "model": "Car", "odometer_unit": "mi"})
	recent := func() []float64 {
		t.Helper()
		st, b := alice.do("GET", "/api/dashboard", nil)
		var d struct {
			Vehicles []struct {
				Recent []float64 `json:"recent_economy"`
			} `json:"vehicles"`
		}
		if err := json.Unmarshal(b, &d); st != 200 || err != nil || len(d.Vehicles) != 1 || d.Vehicles[0].Recent == nil {
			t.Fatalf("dashboard: %d %v %s", st, err, b)
		}
		return d.Vehicles[0].Recent
	}
	if got := recent(); len(got) != 0 {
		t.Errorf("without fill-ups: %v", got)
	}
	// Thirteen full tanks of 10 gallons make twelve measured ones: 201, 202, ... 212 miles.
	odo, day := 1000, h.srv.now().AddDate(0, 0, -100)
	for i := 0; i <= 12; i++ {
		if i > 0 {
			odo += 200 + i
		}
		alice.mustID("POST", fmt.Sprintf("/api/vehicles/%d/fuel", veh), map[string]any{
			"filled_at": day.AddDate(0, 0, 7*i).Unix(), "odometer": odo, "volume": f(10), "price_per_unit": f(3), "volume_unit": "gal_us", "is_full": true})
	}
	got := recent()
	if len(got) != 10 || math.Abs(got[0]-20.3) > 0.01 || math.Abs(got[9]-21.2) > 0.01 {
		t.Errorf("recent = %v, want ten from 20.3 to 21.2", got)
	}
}
