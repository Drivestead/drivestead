package app

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Drivestead/drivestead/internal/db/store"
	"github.com/Drivestead/drivestead/internal/mail"
)

// dropCar logs made-up full tanks of 10 gallons, a week apart and ending
// today, so each figure after the first tank is its MPG.
type dropCar struct {
	t     *testing.T
	c     *client
	id    int64
	odo   int64
	at    time.Time
	fills []int64
}

func newDropCar(t *testing.T, c *client, daysAgo int) *dropCar {
	d := &dropCar{t: t, c: c, odo: 1000, at: time.Now().Add(-time.Duration(daysAgo) * 24 * time.Hour)}
	d.id = c.mustID("POST", "/api/vehicles", map[string]any{"make": "Sample", "model": "Truck", "odometer_unit": "mi"})
	d.add(0, nil)
	return d
}

func (d *dropCar) body(extra map[string]any) map[string]any {
	b := map[string]any{"filled_at": d.at.Unix(), "odometer": d.odo, "volume": f(10), "price_per_unit": f(3),
		"volume_unit": "gal_us", "is_full": true, "confirm_odometer": true}
	for k, v := range extra {
		b[k] = v
	}
	return b
}

func (d *dropCar) add(mpg int64, extra map[string]any) int64 {
	d.t.Helper()
	d.odo += mpg * 10
	if len(d.fills) > 0 {
		d.at = d.at.Add(24 * time.Hour)
	}
	st, b := d.c.do("POST", fmt.Sprintf("/api/vehicles/%d/fuel", d.id), d.body(extra))
	if st != 201 {
		d.t.Fatalf("fill-up: %d %s", st, b)
	}
	var out struct {
		Log struct {
			ID int64 `json:"id"`
		} `json:"log"`
	}
	json.Unmarshal(b, &out)
	d.fills = append(d.fills, out.Log.ID)
	return out.Log.ID
}

func (d *dropCar) adds(mpg ...int64) {
	d.t.Helper()
	for _, m := range mpg {
		d.add(m, nil)
	}
}

func (d *dropCar) alert() *dropDTO {
	d.t.Helper()
	st, b := d.c.do("GET", fmt.Sprintf("/api/vehicles/%d/fuel", d.id), nil)
	if st != 200 {
		d.t.Fatalf("list: %d %s", st, b)
	}
	var out struct {
		Alert *dropDTO `json:"drop_alert"`
	}
	json.Unmarshal(b, &out)
	return out.Alert
}

func dropHarness(t *testing.T) (*harness, *captureMailer, *client) {
	h := newHarness(t)
	h.user("root", RoleAdmin)
	amy := h.user("amy", RoleUser)
	mc := &captureMailer{}
	h.srv.mail = mc
	ctx := context.Background()
	if err := h.srv.db.W.SetSystemSetting(ctx, store.SetSystemSettingParams{
		Key: settingSMTP, Value: `{"enabled":true,"host":"smtp.invalid","port":587,"tls_mode":"starttls","from_email":"app@example.test"}`,
		UpdatedAt: time.Now().Unix()}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.srv.db.Write.ExecContext(ctx,
		`UPDATE users SET email = 'amy@example.test', email_verified_at = 1, notify_email = 1 WHERE username = 'amy'`); err != nil {
		t.Fatal(err)
	}
	return h, mc, amy
}

func economyMail(sent []mail.Message) (n int, last string) {
	for _, m := range sent {
		if strings.Contains(m.Body, "Fuel economy has dropped") {
			n, last = n+1, m.Body
		}
	}
	return n, last
}

func TestEconomyDropAlert(t *testing.T) {
	ctx := context.Background()
	h, mc, amy := dropHarness(t)
	fp := h.fakePush()
	amy.subscribe("https://web.push.apple.com/amy")
	car := newDropCar(t, amy, 18)
	car.adds(28, 28, 28, 28, 28, 28, 28, 28)
	car.adds(20, 20) // the last three average 22.7, 19% down
	if a := car.alert(); a == nil || a.Percent != 19 || a.Usual != 28 || len(a.Tanks) != 3 {
		t.Fatalf("alert = %+v", a)
	}
	h.srv.runReminderNotifications(ctx)
	n, body := economyMail(mc.sent)
	if n != 1 || !strings.Contains(body, "Sample Truck: averaging 22.7 MPG, usually 28.0") ||
		!strings.Contains(body, fmt.Sprintf("/vehicles/%d?tab=fuel", car.id)) {
		t.Fatalf("emails = %d: %s", n, body)
	}
	if got := fp.take(); len(got) != 1 {
		t.Fatalf("pushes = %v", got)
	}
	// One alert per drop.
	car.adds(20)
	h.srv.runReminderNotifications(ctx)
	if n, _ := economyMail(mc.sent); n != 1 {
		t.Fatalf("repeated: %d", n)
	}
	// Recovery arms it again.
	car.adds(28, 28, 28)
	if car.alert() != nil {
		t.Fatal("alert kept after recovery")
	}
	car.adds(20, 20)
	h.srv.runReminderNotifications(ctx)
	if n, _ := economyMail(mc.sent); n != 2 {
		t.Fatalf("second drop: %d emails", n)
	}

	// Dismissing hides it and it stays quiet.
	if st, b := amy.do("POST", fmt.Sprintf("/api/vehicles/%d/economy-alert/dismiss", car.id), nil); st != 204 {
		t.Fatalf("dismiss: %d %s", st, b)
	}
	car.adds(20)
	h.srv.runReminderNotifications(ctx)
	if car.alert() != nil {
		t.Fatal("dismissed alert shown")
	}
	if n, _ := economyMail(mc.sent); n != 2 {
		t.Fatalf("after dismiss: %d emails", n)
	}
}

func TestEconomyDropCorrections(t *testing.T) {
	ctx := context.Background()
	h, mc, amy := dropHarness(t)
	car := newDropCar(t, amy, 11)
	car.adds(28, 28, 28, 28, 28, 28, 28, 28)
	last := car.add(12, nil) // a mistyped reading
	if car.alert() == nil {
		t.Fatal("no alert")
	}
	// Marking the tank unusual before the notice goes out clears it. A client
	// that leaves the field out later must not clear the mark.
	if st, b := amy.do("PUT", fmt.Sprintf("/api/fuel/%d", last), car.body(map[string]any{"unusual_tank": true})); st != 200 {
		t.Fatalf("edit: %d %s", st, b)
	}
	if st, b := amy.do("PUT", fmt.Sprintf("/api/fuel/%d", last), car.body(nil)); st != 200 || !strings.Contains(string(b), `"unusual_tank":true`) {
		t.Fatalf("edit without the field: %d %s", st, b)
	}
	h.srv.runReminderNotifications(ctx)
	if n, _ := economyMail(mc.sent); n != 0 || car.alert() != nil {
		t.Fatalf("still alerting: %d", n)
	}
	_, csv := amy.do("GET", "/api/export/fuel", nil)
	if !strings.Contains(string(csv), "unusual_tank") {
		t.Fatalf("export: %s", csv)
	}
	// Editing an old fill-up into a drop announces nothing.
	if st, b := amy.do("PUT", fmt.Sprintf("/api/fuel/%d", last), car.body(map[string]any{"unusual_tank": false})); st != 200 {
		t.Fatalf("edit: %d %s", st, b)
	}
	if car.alert() != nil {
		t.Fatal("an edit raised an alert")
	}
}

func TestEconomyDropQuietCases(t *testing.T) {
	h, _, amy := dropHarness(t)

	// Old tanks, as when back-filling records.
	old := newDropCar(t, amy, 200)
	old.adds(28, 28, 28, 28, 28, 28, 28, 20, 20, 20)
	if old.alert() != nil {
		t.Fatal("alert about the past")
	}

	// Switched off, then a higher threshold.
	put := func(body map[string]any) (int, string) {
		st, b := amy.do("PUT", "/api/account/notifications", body)
		return st, string(b)
	}
	if st, b := put(map[string]any{"economy": map[string]any{"enabled": false, "percent": 15}}); st != 200 || !strings.Contains(b, `"enabled":false`) {
		t.Fatalf("off: %d %s", st, b)
	}
	car := newDropCar(t, amy, 11)
	car.adds(28, 28, 28, 28, 28, 28, 28, 28, 20, 20)
	if car.alert() != nil {
		t.Fatal("alert while off")
	}
	put(map[string]any{"economy": map[string]any{"enabled": true, "percent": 25}})
	if car.alert() != nil {
		t.Fatal("turning it on raised an alert")
	}
	for _, bad := range []int{4, 51} {
		if st, _ := put(map[string]any{"economy": map[string]any{"enabled": true, "percent": bad}}); st != 422 {
			t.Errorf("percent %d: %d", bad, st)
		}
	}

	// The account's old email switch still turns this email off.
	if _, b := put(map[string]any{"alerts": map[string]any{"economy": map[string]any{"email": true, "push": false}}}); !strings.Contains(b, `"economy":{"email":true,"push":false}`) {
		t.Fatalf("channels: %s", b)
	}

	// Only the owner sees or dismisses it.
	bob := h.user("bob", RoleUser)
	if st, _ := bob.do("POST", fmt.Sprintf("/api/vehicles/%d/economy-alert/dismiss", car.id), nil); st != 404 {
		t.Errorf("stranger dismissed: %d", st)
	}
}
