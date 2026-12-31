package app

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/Drivestead/drivestead/internal/db/store"
)

type tireCar struct {
	t  *testing.T
	c  *client
	id int64
}

func (x tireCar) call(want int, method, path string, body any) tiresDTO {
	x.t.Helper()
	path = strings.Replace(path, "{v}", fmt.Sprintf("/api/vehicles/%d", x.id), 1)
	st, b := x.c.do(method, path, body)
	if st != want {
		x.t.Fatalf("%s %s = %d, want %d: %s", method, path, st, want, b)
	}
	var d tiresDTO
	_ = json.Unmarshal(b, &d)
	return d
}

func (x tireCar) get() tiresDTO { x.t.Helper(); return x.call(200, "GET", "{v}/tires", nil) }

func (x tireCar) total() float64 {
	x.t.Helper()
	_, b := x.c.do("GET", "/api/dashboard", nil)
	var d struct {
		Vehicles []vehicleStats `json:"vehicles"`
	}
	if err := json.Unmarshal(b, &d); err != nil {
		x.t.Fatal(err)
	}
	for _, v := range d.Vehicles {
		if v.VehicleID == x.id {
			return float64(v.TotalCents)
		}
	}
	return -1
}

func (x tireCar) services() []serviceDTO {
	x.t.Helper()
	_, b := x.c.do("GET", fmt.Sprintf("/api/vehicles/%d/service", x.id), nil)
	var l []serviceDTO
	if err := json.Unmarshal(b, &l); err != nil {
		x.t.Fatal(err)
	}
	return l
}

func (x tireCar) fuel(day time.Time, odo int64) {
	x.t.Helper()
	if st, b := x.c.do("POST", fmt.Sprintf("/api/vehicles/%d/fuel", x.id), map[string]any{"filled_at": day.Unix(), "odometer": odo,
		"volume": f(10), "price_per_unit": f(3), "volume_unit": "gal_us", "is_full": true, "confirm_odometer": true}); st != 201 {
		x.t.Fatalf("fuel: %d %s", st, b)
	}
}

func where(d tiresDTO) map[string]int64 {
	out := map[string]int64{}
	for _, s := range d.Sets {
		for _, t := range s.Tires {
			if t.Position != nil {
				out[*t.Position] = t.ID
			}
		}
	}
	return out
}

func tireOf(t *testing.T, d tiresDTO, id int64) tireDTO {
	t.Helper()
	for _, s := range d.Sets {
		for _, x := range s.Tires {
			if x.ID == id {
				return x
			}
		}
	}
	t.Fatalf("no tire %d", id)
	return tireDTO{}
}

var road = []string{"front_left", "front_right", "rear_left", "rear_right"}

func fourTires(extra map[string]any) []any {
	var out []any
	for _, p := range road {
		m := map[string]any{"brand": "Meridian", "model": "Touring", "size": "215/55R16", "position": p, "new_depth_um": 8000}
		maps.Copy(m, extra)
		out = append(out, m)
	}
	return out
}

func with(m map[string]any, kv ...any) map[string]any {
	out := maps.Clone(m)
	for i := 0; i < len(kv); i += 2 {
		out[kv[i].(string)] = kv[i+1]
	}
	return out
}

func newTireCar(t *testing.T) (*harness, tireCar) {
	h := newHarness(t)
	h.user("admin", RoleAdmin)
	alice := h.user("alice", RoleUser)
	id := alice.mustID("POST", "/api/vehicles", map[string]any{"make": "Honda", "model": "Civic", "odometer_unit": "mi"})
	return h, tireCar{t, alice, id}
}

func TestTireLife(t *testing.T) {
	_, x := newTireCar(t)
	types := map[string]int64{}
	{
		_, b := x.c.do("GET", "/api/service-types", nil)
		var l []serviceTypeDTO
		json.Unmarshal(b, &l)
		for _, s := range l {
			types[s.Name] = s.ID
		}
	}
	// A rotation is scheduled every 5,000 miles.
	rem := x.c.mustID("POST", fmt.Sprintf("/api/vehicles/%d/reminders", x.id), map[string]any{"title": "Rotate", "service_type_id": types["Tire rotation"],
		"due_mode": "distance", "due_odometer": 15_000, "interval_distance": 5000})

	// Bought and paid for in one go: one service record.
	d := x.call(201, "POST", "{v}/tire-sets", map[string]any{"date": "2025-01-10", "odometer": 10_000, "tires": fourTires(nil),
		"service": map[string]any{"mode": "new", "cost_cents": 60_001, "performed_by": "shop", "shop_name": "Ridge Tire"}})
	if got := x.services(); len(got) != 1 || got[0].TypeName != "Tire replacement" || got[0].CostCents != 60_001 || *got[0].Odometer != 10_000 {
		t.Fatalf("services: %+v", got)
	}
	if x.total() != 60_001 {
		t.Errorf("spending %v, want 60001", x.total())
	}
	var sum int64
	for _, tire := range d.Sets[0].Tires {
		sum += *tire.CostCents
	}
	if sum != 60_001 || d.Sets[0].Name != "Meridian Touring" || d.Sets[0].State != "on" {
		t.Errorf("set: %+v", d.Sets[0])
	}
	start := where(d)

	// Rotate: one service, the schedule moves on, distance carries over.
	d = x.call(201, "POST", "{v}/tire-changes", map[string]any{"kind": "rotate", "date": "2025-06-01", "odometer": 15_100,
		"positions": map[string]any{"front_left": start["rear_left"], "front_right": start["rear_right"], "rear_left": start["front_left"], "rear_right": start["front_right"]},
		"service":   map[string]any{"mode": "new", "cost_cents": 2500, "performed_by": "shop", "complete_reminders": true}})
	if w := where(d); w["front_left"] != start["rear_left"] || w["rear_right"] != start["front_right"] {
		t.Errorf("after rotating: %v", w)
	}
	if got := tireOf(t, d, start["front_left"]); got.Distance != 5100 {
		t.Errorf("distance %d, want 5100", got.Distance)
	}
	if d.Events[0].Kind != "rotated" || d.Events[0].Detail != "Front to back" || !d.Events[0].CanUndo || *d.Events[0].CostCents != 2500 {
		t.Errorf("event: %+v", d.Events[0])
	}
	if x.total() != 62_501 || len(x.services()) != 2 {
		t.Errorf("spending %v with %d services", x.total(), len(x.services()))
	}
	_, b := x.c.do("GET", "/api/reminders", nil)
	var rems []reminderDTO
	json.Unmarshal(b, &rems)
	if len(rems) != 1 || rems[0].ID != rem || *rems[0].DueOdometer != 20_100 {
		t.Errorf("schedule: %s", b)
	}

	// Nothing can go before that, and undoing is for the latest change only.
	x.call(422, "POST", "{v}/tire-changes", map[string]any{"kind": "rotate", "date": "2025-05-01", "odometer": 15_100, "positions": start})
	x.call(422, "POST", "{v}/tire-changes", map[string]any{"kind": "rotate", "date": "2025-07-01", "odometer": 14_000, "positions": start})
	x.call(422, "POST", "{v}/tire-changes/undo", map[string]any{"date": "2025-01-10", "odometer": 10_000})
	d = x.call(200, "POST", "{v}/tire-changes/undo", map[string]any{"date": "2025-06-01", "odometer": 15_100})
	if !maps.Equal(where(d), start) {
		t.Errorf("after undo: %v, want %v", where(d), start)
	}
	// The service stays, and shows as a rotation without positions. Filling
	// them in adds no second record.
	if len(x.services()) != 2 || d.Events[0].Kind != "rotation_open" || !d.Events[0].CanFill {
		t.Fatalf("after undo: %+v", d.Events[0])
	}
	d = x.call(201, "POST", "{v}/tire-changes", map[string]any{"kind": "rotate", "date": "2025-06-01", "odometer": 15_100,
		"positions": map[string]any{"front_left": start["rear_right"], "front_right": start["rear_left"], "rear_left": start["front_right"], "rear_right": start["front_left"]},
		"service":   map[string]any{"mode": "existing", "id": d.Events[0].ServiceID}})
	if d.Events[0].Kind != "rotated" || d.Events[0].Detail != "X pattern" || len(x.services()) != 2 || x.total() != 62_501 {
		t.Errorf("filled in: %+v, %d services", d.Events[0], len(x.services()))
	}
	// Corrected the same day, back to the start: no trace of a move is left.
	d = x.call(201, "POST", "{v}/tire-changes", map[string]any{"kind": "rotate", "date": "2025-06-01", "odometer": 15_100, "positions": start})
	if !maps.Equal(where(d), start) {
		t.Errorf("corrected: %v", where(d))
	}
	for _, e := range d.Events {
		if e.Kind == "rotated" {
			t.Errorf("a rotation that was taken back: %+v", e)
		}
	}

	// Replace the two rears: the fronts are untouched, the old ones retired.
	set := d.Sets[0].ID
	d = x.call(201, "POST", "{v}/tire-changes", map[string]any{"kind": "replace", "date": "2025-09-01", "odometer": 20_000, "set_id": set, "off": "retire",
		"positions": map[string]any{"front_left": start["front_left"], "front_right": start["front_right"]},
		"new_tires": []any{map[string]any{"brand": "Meridian", "model": "Touring", "size": "215/55R16", "position": "rear_left", "price_cents": 20_000},
			map[string]any{"brand": "Meridian", "model": "Touring", "size": "215/55R16", "position": "rear_right"}},
		"service": map[string]any{"mode": "new", "cost_cents": 50_000, "performed_by": "shop"}})
	now := where(d)
	if now["front_left"] != start["front_left"] || now["rear_left"] == start["rear_left"] {
		t.Errorf("replaced: %v", now)
	}
	if old := tireOf(t, d, start["rear_left"]); old.RetiredOn == nil || old.Distance != 10_000 {
		t.Errorf("old tire: %+v", old)
	}
	if a, b := tireOf(t, d, now["rear_left"]), tireOf(t, d, now["rear_right"]); *a.CostCents != 20_000 || *b.CostCents != 30_000 || a.Distance != 0 {
		t.Errorf("new tires cost %d and %d", *a.CostCents, *b.CostCents)
	}
	if d.Events[0].Kind != "replaced" || !strings.Contains(d.Events[0].Detail, "both rear") {
		t.Errorf("event: %+v", d.Events[0])
	}
	if len(d.Groups) != 2 || d.Groups[0].Key != "front" || d.Groups[1].Key != "rear" {
		t.Errorf("groups: %+v", d.Groups)
	}

	// A winter set on, the others stored; then the winter set is retired.
	d = x.call(201, "POST", "{v}/tire-sets", map[string]any{"name": "Winter", "kind": "winter", "tires": func() []any {
		l := fourTires(nil)
		for _, m := range l {
			m.(map[string]any)["position"] = ""
		}
		return l
	}()})
	winter := d.Sets[1]
	if winter.State != "stored" || winter.Tires[0].CostCents != nil {
		t.Errorf("winter: %+v", winter)
	}
	pos := map[string]any{}
	for i, p := range road {
		pos[p] = winter.Tires[i].ID
	}
	d = x.call(201, "POST", "{v}/tire-changes", map[string]any{"kind": "swap", "date": "2025-12-01", "odometer": 23_000, "positions": pos, "stored_at": "Garage"})
	if d.Sets[0].State != "stored" || *d.Sets[0].StoredAt != "Garage" || d.Sets[1].State != "on" || d.Events[0].Kind != "swapped" {
		t.Errorf("swapped: %+v %+v", d.Sets, d.Events[0])
	}
	d = x.call(200, "POST", fmt.Sprintf("/api/tire-sets/%d/retire", winter.ID), map[string]any{"retired": true, "date": "2026-03-01", "odometer": 26_000})
	if d.Sets[1].State != "retired" || len(where(d)) != 0 || d.Sets[1].Tires[0].Distance != 3000 {
		t.Errorf("retired: %+v", d.Sets[1])
	}
	x.call(422, "POST", "{v}/tire-changes", map[string]any{"kind": "swap", "date": "2026-03-02", "odometer": 26_000, "positions": pos})
	d = x.call(200, "POST", fmt.Sprintf("/api/tire-sets/%d/retire", winter.ID), map[string]any{"retired": false})
	if d.Sets[1].State != "stored" {
		t.Errorf("brought back: %+v", d.Sets[1])
	}

	// Deletes. A service only blanks the cost; a set never takes a service.
	for _, sv := range x.services() {
		if sv.CostCents == 60_001 {
			if st, b := x.c.do("DELETE", fmt.Sprintf("/api/service/%d", sv.ID), nil); st != 204 {
				t.Fatalf("%d %s", st, b)
			}
		}
	}
	d = x.get()
	if old := tireOf(t, d, start["front_left"]); old.CostCents != nil || old.Distance != 13_000 {
		t.Errorf("after deleting the service: %+v", old)
	}
	before := x.total()
	d = x.call(200, "DELETE", fmt.Sprintf("/api/tire-sets/%d", set), nil)
	if len(d.Sets) != 1 || x.total() != before || len(x.services()) != 2 {
		t.Errorf("after deleting the set: %d sets, spending %v (was %v), %d services", len(d.Sets), x.total(), before, len(x.services()))
	}
}

func TestTireReadingsAndWheels(t *testing.T) {
	h, x := newTireCar(t)
	upg := x.c.mustID("POST", fmt.Sprintf("/api/vehicles/%d/upgrades", x.id), map[string]any{"category": "Wheels", "name": "RS-7 wheels", "status": "installed", "cost_cents": 148_000})
	d := x.call(201, "POST", "{v}/tire-sets", map[string]any{"date": "2025-01-10", "odometer": 10_000, "tires": fourTires(map[string]any{"new_wheel": 0}),
		"new_wheels": []any{map[string]any{"brand": "Ardent", "model": "RS-7", "diameter_hundredths": 1600, "width_hundredths": 750, "offset_mm": 45, "upgrade_id": upg}}})
	if x.total() != 148_000 {
		t.Errorf("wheels counted twice: %v", x.total())
	}
	wheel := d.Wheels[0]
	if *wheel.UpgradeName != "RS-7 wheels" || *d.Sets[0].Tires[3].WheelID != wheel.ID {
		t.Errorf("wheels: %+v", wheel)
	}
	id := d.Sets[0].Tires[0].ID
	day := map[string]any{"date": "2025-03-01", "odometer": 12_000}
	d = x.call(201, "POST", "{v}/tread", with(day, "tires", []any{map[string]any{"tire_id": id, "inner_um": 5000, "center_um": 7000, "outer_um": 6500}}))
	if got := tireOf(t, d, id); got.Tread.DepthUm != 5000 || got.Distance != 2000 {
		t.Errorf("the lowest of three counts: %+v", got.Tread)
	}
	// The same day and odometer corrects it.
	d = x.call(201, "POST", "{v}/tread", with(day, "tires", []any{map[string]any{"tire_id": id, "depth_um": 6000}}))
	if got := tireOf(t, d, id); got.Readings != 1 || got.Tread.DepthUm != 6000 || got.Tread.InnerUm != nil {
		t.Errorf("corrected: %+v", got)
	}
	x.call(422, "POST", "{v}/tread", with(day, "tires", []any{map[string]any{"tire_id": id, "inner_um": 5000}}))
	x.call(422, "POST", "{v}/tread", with(day, "tires", []any{map[string]any{"tire_id": id, "depth_um": 400_000}}))
	d = x.call(200, "POST", "{v}/tread/delete", day)
	if tireOf(t, d, id).Readings != 0 {
		t.Error("reading still there")
	}
	x.call(404, "POST", "{v}/tread/delete", day)

	for name, bad := range map[string]map[string]any{
		"no size":   {"brand": "B"},
		"date code": {"brand": "B", "size": "s", "date_code": "5426"},
		"signed":    {"brand": "B", "size": "s", "date_code": "+126"},
		"position":  {"brand": "B", "size": "s", "position": "roof"},
		"wheels":    {"brand": "B", "size": "s", "new_wheel": 3},
		"wheel id":  {"brand": "B", "size": "s", "wheel_id": 999},
	} {
		if st, b := x.c.do("POST", fmt.Sprintf("/api/vehicles/%d/tire-sets", x.id), map[string]any{"date": "2025-02-10", "odometer": 11_000, "tires": []any{bad}}); st != 422 {
			t.Errorf("%s: %d %s", name, st, b)
		}
	}

	// The upgrade goes: the wheels stay, without the link. The wheels go: the
	// tires stay.
	if st, b := x.c.do("DELETE", fmt.Sprintf("/api/upgrades/%d", upg), nil); st != 204 {
		t.Fatalf("%d %s", st, b)
	}
	d = x.get()
	if len(d.Wheels) != 1 || d.Wheels[0].UpgradeID != nil {
		t.Errorf("wheels: %+v", d.Wheels)
	}
	d = x.call(200, "DELETE", fmt.Sprintf("/api/wheels/%d", wheel.ID), nil)
	if len(d.Wheels) != 0 || d.Sets[0].Tires[0].WheelID != nil {
		t.Errorf("after deleting the wheels: %+v", d.Sets[0].Tires[0])
	}
	// The vehicle goes: so does everything about its tires.
	if st, b := x.c.do("DELETE", fmt.Sprintf("/api/vehicles/%d", x.id), nil); st != 204 {
		t.Fatalf("%d %s", st, b)
	}
	for _, table := range []string{"tire_sets", "tires", "tire_fits", "tire_readings", "wheels"} {
		var n int
		if err := h.srv.db.Read.QueryRow("SELECT count(*) FROM " + table).Scan(&n); err != nil || n != 0 {
			t.Errorf("%s: %d rows left, %v", table, n, err)
		}
	}
}

// Every link a request can name must be on the caller's own vehicle.
func TestTireLinksStayOnTheVehicle(t *testing.T) {
	h, x := newTireCar(t)
	bob := h.user("bob", RoleUser)
	other := tireCar{t, bob, bob.mustID("POST", "/api/vehicles", map[string]any{"make": "Ford", "model": "Secret", "odometer_unit": "mi"})}
	second := tireCar{t, x.c, x.c.mustID("POST", "/api/vehicles", map[string]any{"make": "Ford", "model": "Second", "odometer_unit": "mi"})}
	mine := x.call(201, "POST", "{v}/tire-sets", map[string]any{"date": "2025-01-10", "odometer": 10, "tires": fourTires(nil)})
	for name, o := range map[string]tireCar{"another user's": other, "my other vehicle's": second} {
		upg := o.c.mustID("POST", fmt.Sprintf("/api/vehicles/%d/upgrades", o.id), map[string]any{"category": "Wheels", "name": "W", "status": "installed"})
		theirs := o.call(201, "POST", "{v}/tire-sets", map[string]any{"date": "2025-01-10", "odometer": 10, "tires": fourTires(map[string]any{"new_wheel": 0}),
			"new_wheels": []any{map[string]any{"brand": "W"}}, "service": map[string]any{"mode": "new", "cost_cents": 100, "performed_by": "diy"}})
		svc, wheel, tire := o.services()[0].ID, theirs.Wheels[0].ID, theirs.Sets[0].Tires[0].ID
		set := fmt.Sprintf("/api/tire-sets/%d", mine.Sets[0].ID)
		own := map[string]any{"id": mine.Sets[0].Tires[0].ID, "brand": "B", "size": "s"}
		for what, c := range map[string]struct {
			method, path string
			body         map[string]any
		}{
			"service on a new set":  {"POST", "{v}/tire-sets", map[string]any{"tires": []any{map[string]any{"brand": "B", "size": "s"}}, "service": map[string]any{"mode": "existing", "id": svc}}},
			"wheel on a new set":    {"POST", "{v}/tire-sets", map[string]any{"tires": []any{map[string]any{"brand": "B", "size": "s", "wheel_id": wheel}}}},
			"upgrade on new wheels": {"POST", "{v}/tire-sets", map[string]any{"tires": []any{map[string]any{"brand": "B", "size": "s"}}, "new_wheels": []any{map[string]any{"brand": "W", "upgrade_id": upg}}}},
			"service on an edit":    {"PUT", set, map[string]any{"name": "N", "tires": []any{with(own, "bought_service_id", svc)}}},
			"wheel on an edit":      {"PUT", set, map[string]any{"name": "N", "tires": []any{with(own, "wheel_id", wheel)}}},
			"tire in an edit":       {"PUT", set, map[string]any{"name": "N", "tires": []any{with(own, "id", tire)}}},
			"tire in a swap":        {"POST", "{v}/tire-changes", map[string]any{"kind": "swap", "date": "2025-02-01", "odometer": 20, "positions": map[string]any{"spare": tire}}},
			"set of a replacement":  {"POST", "{v}/tire-changes", map[string]any{"kind": "replace", "date": "2025-02-01", "odometer": 20, "set_id": theirs.Sets[0].ID, "new_tires": []any{map[string]any{"brand": "B", "size": "s", "position": "spare"}}}},
			"service of a rotation": {"POST", "{v}/tire-changes", map[string]any{"kind": "rotate", "date": "2025-02-01", "odometer": 20, "service": map[string]any{"mode": "existing", "id": svc},
				"positions": map[string]any{"front_left": mine.Sets[0].Tires[1].ID, "front_right": mine.Sets[0].Tires[0].ID, "rear_left": mine.Sets[0].Tires[2].ID, "rear_right": mine.Sets[0].Tires[3].ID}}},
			"tread": {"POST", "{v}/tread", map[string]any{"date": "2025-02-01", "odometer": 20, "tires": []any{map[string]any{"tire_id": tire, "depth_um": 1}}}},
		} {
			path := strings.Replace(c.path, "{v}", fmt.Sprintf("/api/vehicles/%d", x.id), 1)
			if st, b := x.c.do(c.method, path, c.body); st != 422 {
				t.Errorf("%s %s: %d %s", name, what, st, b)
			}
		}
		// And the database refuses it by itself.
		for _, q := range []string{
			fmt.Sprintf("UPDATE tires SET wheel_id = %d WHERE id = %d", wheel, mine.Sets[0].Tires[0].ID),
			fmt.Sprintf("UPDATE tires SET bought_service_id = %d WHERE id = %d", svc, mine.Sets[0].Tires[0].ID),
			fmt.Sprintf("UPDATE tire_fits SET service_record_id = %d WHERE tire_id = %d", svc, mine.Sets[0].Tires[0].ID),
		} {
			if _, err := h.srv.db.Write.Exec(q); err == nil {
				t.Errorf("%s: the database accepted %s", name, q)
			}
		}
	}
	if d := x.get(); len(d.Sets) != 1 || d.Sets[0].Name != "Meridian Touring" || len(d.Events) != 1 || len(x.services()) != 0 {
		t.Errorf("a refused request left something behind: %+v", d)
	}
}

func TestTireScheduleAndAlerts(t *testing.T) {
	h, x := newTireCar(t)
	admin := h.login("admin")
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	h.srv.now = func() time.Time { return now }
	x.c, admin = h.login("alice"), h.login("admin")
	ctx := context.Background()
	mc := &captureMailer{}
	h.srv.mail = mc
	if err := h.srv.db.W.SetSystemSetting(ctx, store.SetSystemSettingParams{
		Key: settingSMTP, Value: `{"enabled":true,"host":"smtp.invalid","port":587,"tls_mode":"starttls","from_email":"app@example.test"}`,
		UpdatedAt: now.Unix()}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.srv.db.Write.ExecContext(ctx,
		`UPDATE users SET email = 'alice@example.test', email_verified_at = ?, notify_email = 1 WHERE username = 'alice'`, now.Unix()); err != nil {
		t.Fatal(err)
	}
	// 30 miles a day.
	for i := range 6 {
		x.fuel(now.AddDate(0, 0, -50+i*10), int64(28_500+i*300))
	}
	entries := func() []tireEntry {
		t.Helper()
		_, b := x.c.do("GET", "/api/tires/schedule", nil)
		var l []tireEntry
		if err := json.Unmarshal(b, &l); err != nil {
			t.Fatal(err)
		}
		return l
	}
	d := x.call(201, "POST", "{v}/tire-sets", map[string]any{"date": "2024-01-10", "odometer": 0, "tires": fourTires(nil)})
	if got := entries(); len(got) != 0 {
		t.Errorf("an entry without readings or a date code: %+v", got)
	}
	read := func(odo, depth int) {
		t.Helper()
		var l []any
		for _, tire := range d.Sets[0].Tires {
			l = append(l, map[string]any{"tire_id": tire.ID, "depth_um": depth})
		}
		x.call(201, "POST", "{v}/tread", map[string]any{"date": "2026-06-01", "odometer": odo, "tires": l})
	}
	// 1000 um per 10,000 miles: worn (3175) at 48,250.
	read(10_000, 7000)
	read(20_000, 6000)
	if got := entries(); len(got) != 0 {
		t.Errorf("an entry from two readings: %+v", got)
	}
	read(29_000, 5100)
	got := entries()
	if len(got) != 1 || got[0].Title != "Replace tires" || *got[0].DueOdometer != 48_300 && *got[0].DueOdometer != 48_200 || got[0].Status != "ok" ||
		!got[0].StatusEstimated || got[0].Kind != "tires" || got[0].Estimate == nil {
		t.Fatalf("entry: %+v", got)
	}
	// It is not in the reminders list, for clients that edit those.
	if _, b := x.c.do("GET", "/api/reminders", nil); strings.Contains(string(b), "Replace tires") {
		t.Errorf("reminders: %s", b)
	}
	h.srv.runReminderNotifications(ctx)
	if len(mc.sent) != 0 {
		t.Fatalf("sent %d too early", len(mc.sent))
	}

	// Six years old first: the age check comes before the wear.
	edit := func(kv ...any) {
		t.Helper()
		var l []any
		for _, tire := range x.get().Sets[0].Tires {
			l = append(l, with(map[string]any{"id": tire.ID, "brand": tire.Brand, "model": tire.Model, "size": tire.Size, "new_depth_um": tire.NewDepthUm}, kv...))
		}
		x.call(200, "PUT", fmt.Sprintf("/api/tire-sets/%d", d.Sets[0].ID), map[string]any{"name": "Set", "tires": l})
	}
	edit("date_code", "0121") // six years old on Jan 1, 2027
	got = entries()
	if len(got) != 1 || got[0].Title != "Check tire age" || got[0].DueDate == nil {
		t.Fatalf("entry: %+v", got)
	}
	mails := func(want int, text string) {
		t.Helper()
		h.srv.runReminderNotifications(ctx)
		h.srv.runReminderNotifications(ctx)
		if len(mc.sent) != want {
			t.Fatalf("%s: %d emails, want %d", now.Format(time.DateOnly), len(mc.sent), want)
		}
		if !strings.Contains(mc.sent[want-1].Body, text) {
			t.Errorf("email lacks %q:\n%s", text, mc.sent[want-1].Body)
		}
	}
	now = time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	mails(1, "[APPROACHING] Honda Civic: Check tire age")
	now = time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC)
	mails(2, "Check tire age")
	now = time.Date(2027, 2, 20, 12, 0, 0, 0, time.UTC) // overdue, but told once
	mails(2, "Check tire age")

	// Worn out after all: that is told as well.
	x.c = h.login("alice")
	x.fuel(now, 48_400)
	mails(3, "Replace tires")
	if e := entries(); len(e) != 1 || e[0].Title != "Replace tires" || e[0].Status == "ok" {
		t.Errorf("entry: %+v", e)
	}
	_, b := x.c.do("GET", "/api/dashboard", nil)
	if !strings.Contains(string(b), `"tire_schedule":[{`) {
		t.Error("not on Home")
	}

	// Hidden: gone from the lists and the alerts; the tires stay.
	admin = h.login("admin")
	put := func(shown bool) {
		t.Helper()
		if st, b := admin.do("PUT", "/api/admin/settings/features", map[string]any{"name": "tires", "shown": shown}); st != 200 {
			t.Fatalf("%d %s", st, b)
		}
	}
	put(false)
	edit("replace_at_um", 4000) // starts the alerts over
	h.srv.runReminderNotifications(ctx)
	if len(mc.sent) != 3 || len(entries()) != 0 || len(x.get().Sets) != 1 {
		t.Errorf("hidden: %d emails, %d entries, %d sets", len(mc.sent), len(entries()), len(x.get().Sets))
	}
	put(true)
	mails(4, "Replace tires")

	// New tires settle it.
	x.call(201, "POST", "{v}/tire-sets", map[string]any{"date": "2027-02-20", "odometer": 48_400, "tires": fourTires(nil), "off": "retire"})
	if e := entries(); len(e) != 0 {
		t.Errorf("after new tires: %+v", e)
	}
	// An archived vehicle has none either.
	set := x.get().Sets[1]
	x.call(200, "PUT", fmt.Sprintf("/api/tire-sets/%d", set.ID), map[string]any{"name": "New", "tires": []any{
		map[string]any{"id": set.Tires[0].ID, "brand": "B", "size": "s", "date_code": "0118"}}})
	if e := entries(); len(e) != 1 || e[0].Title != "Check tire age" {
		t.Errorf("one old tire: %+v", e)
	}
	if _, err := h.srv.db.Write.Exec("UPDATE vehicles SET archived_at = 1 WHERE id = ?", x.id); err != nil {
		t.Fatal(err)
	}
	if e := entries(); len(e) != 0 {
		t.Errorf("archived: %+v", e)
	}
}

func TestTireExports(t *testing.T) {
	_, x := newTireCar(t)
	d := x.call(201, "POST", "{v}/tire-sets", map[string]any{"name": "=HYPERLINK(1)", "date": "2025-01-10", "odometer": 10_000,
		"tires": fourTires(map[string]any{"new_wheel": 0, "date_code": "0124"}), "new_wheels": []any{map[string]any{"brand": "Ardent", "diameter_hundredths": 1950}},
		"service": map[string]any{"mode": "new", "cost_cents": 40_000, "performed_by": "shop"}})
	x.call(201, "POST", "{v}/tread", map[string]any{"date": "2025-03-01", "odometer": 12_000, "tires": []any{map[string]any{"tire_id": d.Sets[0].Tires[0].ID, "depth_um": 6350}}})
	_, b := x.c.do("GET", "/api/export/tires", nil)
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(lines) != 5 || !strings.Contains(lines[1], "'=HYPERLINK(1)") || !strings.Contains(lines[1], "100.00") || !strings.Contains(lines[1], "Ardent,,19.5") {
		t.Errorf("tires: %s", b)
	}
	_, b = x.c.do("GET", "/api/export/tread", nil)
	if !strings.Contains(string(b), "2025-03-01,12000,2000,6.35,8.0") {
		t.Errorf("tread: %s", b)
	}
}
