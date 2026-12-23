package app

import (
	"encoding/json"
	"fmt"
	"math"
	"testing"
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
