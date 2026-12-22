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
