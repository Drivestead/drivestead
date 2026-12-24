package app

import (
	"encoding/json"
	"fmt"
	"testing"
)

// A total that doesn't match volume x price is a warning the caller can
// confirm, and a confirmed entry isn't questioned again until an amount changes.
func TestFuelTotalMismatchCanBeConfirmed(t *testing.T) {
	h := newHarness(t)
	h.user("admin", RoleAdmin)
	admin := h.user("alice", RoleUser)
	car := admin.mustID("POST", "/api/vehicles", map[string]any{"make": "Test", "model": "Car", "odometer_unit": "mi"})
	body := map[string]any{"filled_at": 1_760_000_000, "odometer": 1000, "volume": 10.0, "price_per_unit": 3.0, "total_cost": 45.0, "volume_unit": "gal_us", "is_full": true}
	path := fmt.Sprintf("/api/vehicles/%d/fuel", car)

	st, b := admin.do("POST", path, body)
	var refused struct {
		Code     string       `json:"code"`
		Warnings []odoWarning `json:"warnings"`
	}
	_ = json.Unmarshal(b, &refused)
	if st != 422 || refused.Code != "total_confirm" || len(refused.Warnings) != 1 {
		t.Fatalf("unconfirmed: %d %s", st, b)
	}
	// Confirming the odometer doesn't cover the total.
	body["confirm_odometer"] = true
	if st, b = admin.do("POST", path, body); st != 422 {
		t.Fatalf("odometer confirm only: %d %s", st, b)
	}
	body["confirm_total"] = true
	st, b = admin.do("POST", path, body)
	var saved struct {
		Log fuelDTO `json:"log"`
	}
	_ = json.Unmarshal(b, &saved)
	if st != 201 || saved.Log.PricePerUnit != 3 || saved.Log.TotalCost != 45 {
		t.Fatalf("confirmed: %d %s", st, b)
	}

	delete(body, "confirm_total")
	edit := fmt.Sprintf("/api/fuel/%d", saved.Log.ID)
	body["notes"] = "paid in cash"
	if st, b = admin.do("PUT", edit, body); st != 200 {
		t.Fatalf("note on a confirmed entry: %d %s", st, b)
	}
	body["total_cost"] = 46.0
	if st, b = admin.do("PUT", edit, body); st != 422 {
		t.Fatalf("changed total: %d %s", st, b)
	}
	// Impossible values stay errors, confirmed or not.
	body["volume"], body["confirm_total"] = -1.0, true
	if st, b = admin.do("PUT", edit, body); st != 422 && st != 400 {
		t.Fatalf("negative volume: %d %s", st, b)
	}
}
