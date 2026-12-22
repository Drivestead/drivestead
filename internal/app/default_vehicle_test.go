package app

import (
	"encoding/json"
	"fmt"
	"testing"
)

func TestDefaultVehicle(t *testing.T) {
	fx := newShareFixture(t)
	owner, logger, viewer, stranger, admin := fx.c["owner"], fx.c["logger"], fx.c["viewer"], fx.c["stranger"], fx.c["admin"]
	set := func(c *client, id any) int {
		st, _ := c.do("PUT", "/api/fuel/default-vehicle", map[string]any{"vehicle_id": id})
		return st
	}
	def := func(c *client) int64 {
		var out struct {
			Default *int64 `json:"default_vehicle_id"`
		}
		st, b := c.do("GET", "/api/fuel/defaults", nil)
		if st != 200 {
			t.Fatalf("defaults: %d %s", st, b)
		}
		json.Unmarshal(b, &out)
		if out.Default == nil {
			return 0
		}
		return *out.Default
	}

	if def(owner) != 0 {
		t.Fatal("a default before one was chosen")
	}
	if st := set(owner, fx.carB); st != 204 || def(owner) != fx.carB {
		t.Fatalf("owner set: %d, default %d", st, def(owner))
	}
	// It stays put when a different car is filled up.
	owner.do("POST", fmt.Sprintf("/api/vehicles/%d/fuel", fx.carA), confirmed(fuelBody(1600)))
	if def(owner) != fx.carB {
		t.Errorf("default moved after a fill-up: %d", def(owner))
	}

	// Access rules: log yes, view no, no access looks like a missing vehicle.
	if st := set(logger, fx.carA); st != 204 || def(logger) != fx.carA {
		t.Errorf("logger set shared car: %d", st)
	}
	if st := set(logger, fx.carB); st != 404 {
		t.Errorf("logger set unshared car: %d", st)
	}
	if st := set(viewer, fx.carA); st != 403 {
		t.Errorf("viewer set: %d", st)
	}
	if st := set(stranger, fx.carA); st != 404 {
		t.Errorf("stranger set: %d", st)
	}

	// Losing access hides the default without failing.
	admin.setAccess(fx.ids["logger"], map[string]any{"mode": "own"})
	if got := def(logger); got != 0 {
		t.Errorf("default survived revoked access: %d", got)
	}

	// Clearing, and deleting the default vehicle.
	if st := set(owner, nil); st != 204 || def(owner) != 0 {
		t.Errorf("clear: %d %d", st, def(owner))
	}
	set(owner, fx.carB)
	if st, b := owner.do("DELETE", fmt.Sprintf("/api/vehicles/%d", fx.carB), nil); st != 204 {
		t.Fatalf("delete vehicle: %d %s", st, b)
	}
	if def(owner) != 0 {
		t.Error("default survived vehicle deletion")
	}
	var n int
	fx.h.srv.db.Read.QueryRow(`SELECT count(*) FROM users WHERE default_vehicle_id = ?`, fx.carB).Scan(&n)
	if n != 0 {
		t.Errorf("stale default rows: %d", n)
	}
	// A user with a default can still be deleted.
	set(owner, fx.carA)
	if st, b := admin.do("DELETE", fmt.Sprintf("/api/admin/users/%d", fx.ids["owner"]), nil); st != 204 {
		t.Fatalf("delete user with a default vehicle: %d %s", st, b)
	}
}
