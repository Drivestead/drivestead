package app

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Drivestead/drivestead/internal/db/store"
)

func TestWarranties(t *testing.T) {
	h := newHarness(t)
	h.user("admin", RoleAdmin)
	alice := h.user("alice", RoleUser)
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	h.srv.now = func() time.Time { return now }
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

	car := alice.mustID("POST", "/api/vehicles", map[string]any{"make": "Honda", "model": "Civic", "odometer_unit": "mi"})
	alice.mustID("POST", fmt.Sprintf("/api/vehicles/%d/fuel", car), map[string]any{
		"filled_at": now.AddDate(0, 0, -1).Unix(), "odometer": 30_000, "volume": f(10), "price_per_unit": f(3),
		"volume_unit": "gal_us", "is_full": true})
	path := fmt.Sprintf("/api/vehicles/%d/warranties", car)

	for _, bad := range []map[string]any{
		{"name": "No end"},
		{"end_date": "2027-01-01"},
		{"name": "Bad date", "end_date": "2027-13-01"},
		{"name": "Other record", "end_date": "2027-01-01", "service_record_id": 999},
		{"name": "Two records", "end_date": "2027-01-01", "service_record_id": 1, "upgrade_id": 1},
	} {
		if st, body := alice.do("POST", path, bad); st != 422 && st != 400 {
			t.Errorf("%v = %d: %s", bad, st, body)
		}
	}

	// Long gone when entered (an old receipt): listed, never announced.
	alice.mustID("POST", path, map[string]any{"name": "Old battery", "end_date": "2025-01-01"})
	ending := alice.mustID("POST", path, map[string]any{"name": "Alternator", "end_date": "2026-12-28"})
	// Whichever comes first: the miles are nearly used up, the date is far off.
	alice.mustID("POST", path, map[string]any{"name": "Powertrain", "end_date": "2030-01-01", "end_odometer": 30_100})
	alice.mustID("POST", path, map[string]any{"name": "Paint", "end_date": "2030-01-01"})

	list := func() map[string]warrantyDTO {
		t.Helper()
		_, body := alice.do("GET", "/api/warranties", nil)
		var l []warrantyDTO
		if err := json.Unmarshal(body, &l); err != nil {
			t.Fatalf("%v: %s", err, body)
		}
		out := map[string]warrantyDTO{}
		for _, d := range l {
			out[d.Name] = d
		}
		return out
	}
	got := list()
	for name, want := range map[string]string{"Old battery": "expired", "Alternator": "ending", "Powertrain": "ending", "Paint": "covered"} {
		if got[name].Status != want {
			t.Errorf("%s = %s, want %s", name, got[name].Status, want)
		}
	}

	h.srv.runReminderNotifications(ctx)
	if len(mc.sent) != 1 {
		t.Fatalf("sent %d emails, want 1", len(mc.sent))
	}
	body := mc.sent[0].Body
	for _, want := range []string{"Alternator warranty (ends Dec 28, 2026)", "Powertrain warranty (ends Jan 1, 2030 or 30,100 mi)"} {
		if !strings.Contains(body, want) {
			t.Errorf("email missing %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "Old battery") || strings.Contains(body, "Paint") {
		t.Errorf("unexpected warranty in email:\n%s", body)
	}

	// Once per state: nothing a week later, one notice when it expires.
	now = now.AddDate(0, 0, 8)
	h.srv.runReminderNotifications(ctx)
	if len(mc.sent) != 1 {
		t.Fatalf("repeated: %d emails", len(mc.sent))
	}
	now = now.AddDate(0, 0, 5)
	h.srv.runReminderNotifications(ctx)
	if len(mc.sent) != 2 || !strings.Contains(mc.sent[1].Body, "[EXPIRED] Honda Civic: Alternator") {
		t.Fatalf("want one expiry notice, got %d", len(mc.sent))
	}
	now = now.AddDate(0, 0, 30)
	h.srv.runReminderNotifications(ctx)
	if len(mc.sent) != 2 {
		t.Fatalf("expiry repeated: %d emails", len(mc.sent))
	}

	// Email off for warranties: a new end is not emailed. (Back to the first
	// day, while the session is still valid.)
	now = time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	put := func(alerts map[string]any) (int, []byte) {
		return alice.do("PUT", "/api/account/notifications", map[string]any{"alerts": alerts})
	}
	if st, body := put(map[string]any{"warranty": map[string]any{"email": false, "push": false}}); st != 200 {
		t.Fatalf("put = %d: %s", st, body)
	}
	if st, _ := put(map[string]any{"backup": map[string]any{"email": true, "push": true}}); st != 400 {
		t.Errorf("a non-admin set backup alerts: %d", st)
	}
	st, body2 := alice.do("PUT", fmt.Sprintf("/api/warranties/%d", ending), map[string]any{"name": "Alternator", "end_date": "2026-12-30"})
	if st != 200 {
		t.Fatalf("update = %d: %s", st, body2)
	}
	h.srv.runReminderNotifications(ctx)
	if len(mc.sent) != 2 {
		t.Fatalf("switched off, but sent %d emails", len(mc.sent))
	}
	// Turning it back on does not send the backlog.
	put(map[string]any{"warranty": map[string]any{"email": true, "push": false}})
	h.srv.runReminderNotifications(ctx)
	if len(mc.sent) != 2 {
		t.Fatalf("backlog sent: %d emails", len(mc.sent))
	}

	// Deleting the covered record removes its warranty.
	upg := alice.mustID("POST", fmt.Sprintf("/api/vehicles/%d/upgrades", car), map[string]any{"category": "Audio", "name": "Head unit", "status": "installed"})
	alice.mustID("POST", path, map[string]any{"name": "Head unit cover", "end_date": "2030-01-01", "upgrade_id": upg})
	if got := list()["Head unit cover"]; got.RecordName != "Head unit" || !got.CanEdit {
		t.Errorf("record warranty: %+v", got)
	}
	if st, body := alice.do("DELETE", fmt.Sprintf("/api/upgrades/%d", upg), nil); st != 204 {
		t.Fatalf("delete upgrade = %d: %s", st, body)
	}
	if _, ok := list()["Head unit cover"]; ok {
		t.Error("warranty outlived its upgrade")
	}
}
