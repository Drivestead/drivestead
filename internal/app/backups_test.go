package app

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Drivestead/drivestead/internal/backup"
)

func TestBackupSlots(t *testing.T) {
	ny, _ := time.LoadLocation("America/New_York")
	b := defaultBackupSettings()
	b.Timezone, b.Time = "America/New_York", "03:00"

	now := time.Date(2026, 12, 18, 2, 0, 0, 0, ny)
	if got := b.prevSlot(now); !got.Equal(time.Date(2026, 12, 17, 3, 0, 0, 0, ny)) {
		t.Errorf("daily prev before time: %v", got)
	}
	if got := b.nextSlot(now); !got.Equal(time.Date(2026, 12, 18, 3, 0, 0, 0, ny)) {
		t.Errorf("daily next: %v", got)
	}
	now = time.Date(2026, 12, 18, 3, 0, 0, 0, ny)
	if got := b.prevSlot(now); !got.Equal(now) {
		t.Errorf("daily prev at time: %v", got)
	}

	b.Frequency, b.Weekday = "weekly", int(time.Sunday)
	now = time.Date(2026, 12, 18, 12, 0, 0, 0, ny) // a Friday
	if got := b.prevSlot(now); !got.Equal(time.Date(2026, 12, 13, 3, 0, 0, 0, ny)) {
		t.Errorf("weekly prev: %v", got)
	}
	if got := b.nextSlot(now); !got.Equal(time.Date(2026, 12, 20, 3, 0, 0, 0, ny)) {
		t.Errorf("weekly next: %v", got)
	}

	// DST: 2:30 doesn't exist on 2026-03-08 in New York; the slot still
	// lands once that day and the next day is back at 02:30.
	b.Frequency, b.Time = "daily", "02:30"
	now = time.Date(2026, 3, 8, 12, 0, 0, 0, ny)
	if got := b.prevSlot(now); got.Day() != 8 {
		t.Errorf("DST gap prev: %v", got)
	}
	if got := b.nextSlot(now); got.Day() != 9 || got.Hour() != 2 || got.Minute() != 30 {
		t.Errorf("after DST gap: %v", got)
	}
}

func TestBackupDue(t *testing.T) {
	b := defaultBackupSettings()
	b.Timezone, b.Time, b.Enabled = "UTC", "03:00", true
	at := func(d, h, m int) time.Time { return time.Date(2026, 12, d, h, m, 0, 0, time.UTC) }

	b.SavedAt = at(17, 12, 0).Unix()
	if backupDue(b, backupStatus{}, at(17, 13, 0)) {
		t.Error("turning the schedule on must not fire for a slot before it was saved")
	}
	if !backupDue(b, backupStatus{}, at(18, 3, 0)) {
		t.Error("first slot after saving should fire")
	}
	ok := backupStatus{LastScheduledAt: at(18, 3, 0).Unix(), LastScheduledOK: true}
	if backupDue(b, ok, at(18, 9, 0)) {
		t.Error("already ran this slot")
	}
	// Down at 03:00 on the 19th and 20th, back at 08:00 on the 20th: runs once.
	if !backupDue(b, ok, at(20, 8, 0)) {
		t.Error("missed slot should run on start-up")
	}
	// Failure retries hourly.
	failed := backupStatus{LastScheduledAt: at(18, 3, 0).Unix(), LastScheduledOK: false}
	if backupDue(b, failed, at(18, 3, 30)) {
		t.Error("retry too soon")
	}
	if !backupDue(b, failed, at(18, 4, 1)) {
		t.Error("failed run should be retried after an hour")
	}
	b.Enabled = false
	if backupDue(b, backupStatus{}, at(18, 3, 0)) {
		t.Error("disabled schedule fired")
	}
}

type backupList struct {
	Settings backupSettingsDTO `json:"settings"`
	Status   backupStatus      `json:"status"`
	Dir      string            `json:"dir"`
	Warning  string            `json:"warning"`
	Running  bool              `json:"running"`
	Backups  []backupEntryDTO  `json:"backups"`
	NextRun  *int64            `json:"next_run"`
}

func listBackups(t *testing.T, c *client) backupList {
	t.Helper()
	st, body := c.do("GET", "/api/admin/backups", nil)
	if st != 200 {
		t.Fatalf("list: %d %s", st, body)
	}
	var l backupList
	if err := json.Unmarshal(body, &l); err != nil {
		t.Fatal(err)
	}
	return l
}

func waitBackup(t *testing.T, c *client, n int) backupList {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		l := listBackups(t, c)
		if !l.Running && len(l.Backups) >= n {
			return l
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("backup didn't finish")
	return backupList{}
}

func TestLocalBackupsFlow(t *testing.T) {
	h := newHarness(t)
	admin := h.user("admin", RoleAdmin)
	user := h.user("bob", RoleUser)

	if st, _ := user.do("GET", "/api/admin/backups", nil); st != http.StatusForbidden {
		t.Fatalf("non-admin list: %d", st)
	}
	l := listBackups(t, admin)
	if l.Warning == "" || !strings.HasSuffix(l.Dir, "backups") {
		t.Fatalf("default folder should fall back with a warning in tests: %+v", l)
	}
	if l.Settings.Enabled || l.Settings.KeepLast != 7 || l.NextRun != nil {
		t.Fatalf("defaults: %+v", l.Settings)
	}

	// Validation.
	bad := l.Settings
	bad.Time, bad.KeepLast, bad.Timezone = "25:00", 0, "Mars/Olympus"
	if st, body := admin.do("PUT", "/api/admin/settings/backup", bad); st != http.StatusUnprocessableEntity ||
		!strings.Contains(string(body), "time") || !strings.Contains(string(body), "keep_last") || !strings.Contains(string(body), "timezone") {
		t.Fatalf("validation: %d %s", st, body)
	}
	enc := l.Settings
	enc.Encrypt = true
	if st, body := admin.do("PUT", "/api/admin/settings/backup", enc); st != http.StatusUnprocessableEntity || !strings.Contains(string(body), "passphrase") {
		t.Fatalf("encrypt without passphrase: %d %s", st, body)
	}
	short := "too short"
	enc.Passphrase = &short
	if st, _ := admin.do("PUT", "/api/admin/settings/backup", enc); st != http.StatusUnprocessableEntity {
		t.Fatalf("short passphrase: %d", st)
	}

	// Enable the schedule.
	on := l.Settings
	on.Enabled, on.Time, on.KeepLast = true, "04:15", 2
	st, body := admin.do("PUT", "/api/admin/settings/backup", on)
	if st != 200 {
		t.Fatalf("save: %d %s", st, body)
	}
	l = listBackups(t, admin)
	if !l.Settings.Enabled || l.Settings.Time != "04:15" || l.NextRun == nil || l.Settings.SavedAt == 0 {
		t.Fatalf("saved: %+v", l)
	}

	// Manual backup.
	if st, body := admin.do("POST", "/api/admin/backups", nil); st != http.StatusAccepted {
		t.Fatalf("create: %d %s", st, body)
	}
	l = waitBackup(t, admin, 1)
	first := l.Backups[0]
	if first.Kind != backup.KindManual || !first.Verified || first.SHA256 == "" {
		t.Fatalf("manual backup: %+v", first)
	}
	if l.Status.LastSuccessName != first.Name {
		t.Fatalf("status: %+v", l.Status)
	}

	// Download.
	st, body = admin.do("GET", "/api/admin/backups/"+first.Name+"/download", nil)
	if st != 200 || int64(len(body)) != first.Size {
		t.Fatalf("download: %d len %d", st, len(body))
	}
	// Re-verify.
	if st, body := admin.do("POST", "/api/admin/backups/"+first.Name+"/verify", nil); st != 200 {
		t.Fatalf("verify: %d %s", st, body)
	}
	// Names outside the allow-list are 404s, whatever they point at.
	for _, n := range []string{"..%2Fvet.db", "vet.db", "secret.key", "vet-backup-x.tar.gz"} {
		if st, _ := admin.do("GET", "/api/admin/backups/"+n+"/download", nil); st != http.StatusNotFound {
			t.Errorf("download %q: %d", n, st)
		}
	}

	// The only verified backup can't be deleted.
	if st, _ := admin.do("DELETE", "/api/admin/backups/"+first.Name, nil); st != http.StatusConflict {
		t.Fatalf("delete only backup: %d", st)
	}

	// Scheduled runs rotate: keep_last 2 leaves two scheduled + the manual.
	for i := 0; i < 3; i++ {
		time.Sleep(1100 * time.Millisecond)
		if _, err := h.srv.RunBackup(context.Background(), backup.KindScheduled, nil, ""); err != nil {
			t.Fatal(err)
		}
	}
	l = listBackups(t, admin)
	kinds := map[backup.Kind]int{}
	for _, e := range l.Backups {
		kinds[e.Kind]++
	}
	if kinds[backup.KindScheduled] != 2 || kinds[backup.KindManual] != 1 {
		t.Fatalf("after rotation: %+v", kinds)
	}
	if st, _ := admin.do("DELETE", "/api/admin/backups/"+first.Name, nil); st != http.StatusNoContent {
		t.Fatalf("delete: %d", st)
	}

	// Restore from a local backup stages it (restart is a no-op in tests).
	newest := l.Backups[0].Name
	if st, body := admin.do("POST", "/api/admin/backups/"+newest+"/restore", nil); st != http.StatusAccepted {
		t.Fatalf("restore: %d %s", st, body)
	}
	if _, err := os.Stat(filepath.Join(h.srv.cfg.DataDir, backup.PendingFile)); err != nil {
		t.Fatal("restore should be pending")
	}
	_ = backup.Unstage(h.srv.cfg.DataDir)

	// A tampered file fails the checksum and leaves nothing pending.
	p := filepath.Join(l.Dir, newest)
	if err := corruptKeepSize(p); err != nil {
		t.Fatal(err)
	}
	if st, _ := admin.do("POST", "/api/admin/backups/"+newest+"/restore", nil); st != http.StatusUnprocessableEntity {
		t.Fatalf("tampered restore: %d", st)
	}
	if _, err := os.Stat(filepath.Join(h.srv.cfg.DataDir, backup.PendingFile)); !os.IsNotExist(err) {
		t.Fatal("tampered backup must not stay staged")
	}

	// Audit trail.
	_, ab := admin.do("GET", "/api/admin/audit", nil)
	for _, ev := range []string{"backup_settings_changed", "backup_created", "backup_rotated", "backup_deleted", "backup_downloaded", "restore_staged"} {
		if !strings.Contains(string(ab), ev) {
			t.Errorf("audit log missing %s", ev)
		}
	}
}

// corruptKeepSize flips a byte in the gzip trailer (CRC), which keeps the
// size the same so only the checksum and archive checks can catch it.
func corruptKeepSize(p string) error {
	b, err := os.ReadFile(p)
	if err != nil {
		return err
	}
	b[len(b)-6] ^= 0xff
	return os.WriteFile(p, b, 0o600)
}

func TestLocalBackupActionsNeedStepUp(t *testing.T) {
	h := newHarness(t)
	h.user("first", RoleAdmin)
	if _, err := h.srv.RunBackup(context.Background(), backup.KindManual, nil, ""); err != nil {
		t.Fatal(err)
	}
	entries, _ := h.srv.backups.List()
	name := entries[0].Name
	admin := staleAdmin(t, h, "admin")
	for _, g := range []struct{ method, path string }{
		{"GET", "/api/admin/backups/" + name + "/download"},
		{"POST", "/api/admin/backups/" + name + "/restore"},
		{"DELETE", "/api/admin/backups/" + name},
	} {
		st, body := admin.do(g.method, g.path, nil)
		wantStepUp(t, g.method+" "+g.path, st, body)
	}
	st, body := admin.do("PUT", "/api/admin/settings/backup", defaultBackupSettings())
	wantStepUp(t, "backup settings", st, body)
	// Verifying with a guessed passphrase is gated too (no guessing oracle);
	// plain re-verification isn't.
	st, body = admin.do("POST", "/api/admin/backups/"+name+"/verify", map[string]string{"passphrase": "some guess at a passphrase"})
	wantStepUp(t, "verify with passphrase", st, body)
	if st, body := admin.do("POST", "/api/admin/backups/"+name+"/verify", nil); st != 200 {
		t.Fatalf("plain verify: %d %s", st, body)
	}
	// Listing and making a backup don't need it.
	if st, _ := admin.do("GET", "/api/admin/backups", nil); st != 200 {
		t.Fatalf("list: %d", st)
	}
}

func TestEncryptedScheduledBackupAndFailureAlert(t *testing.T) {
	h := newHarness(t)
	admin := h.user("admin", RoleAdmin)
	ctx := context.Background()
	pass := "a long backup passphrase for tests"
	s := defaultBackupSettings()
	s.Enabled, s.Encrypt = true, true
	if st, body := admin.do("PUT", "/api/admin/settings/backup", backupSettingsDTO{backupSettings: s, Passphrase: &pass}); st != 200 {
		t.Fatalf("save: %d %s", st, body)
	}
	e, err := h.srv.RunBackup(ctx, backup.KindScheduled, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if !e.Encrypted {
		t.Fatal("backup should be encrypted")
	}
	// Restore uses the stored passphrase.
	if st, body := admin.do("POST", "/api/admin/backups/"+e.Name+"/restore", nil); st != http.StatusAccepted {
		t.Fatalf("restore encrypted: %d %s", st, body)
	}
	_ = backup.Unstage(h.srv.cfg.DataDir)

	// Uploading the encrypted file also works with the stored passphrase.
	f, _, _ := h.srv.backups.Open(e.Name)
	raw, _ := io.ReadAll(f)
	f.Close()
	st, body := admin.req("POST", "/api/admin/restore", nil, func(r *http.Request) {
		r.Header.Set("Content-Type", "application/octet-stream")
		r.Body = io.NopCloser(strings.NewReader(string(raw)))
		r.ContentLength = int64(len(raw))
	})
	if st != http.StatusAccepted {
		t.Fatalf("upload encrypted: %d %s", st, body)
	}
	_ = backup.Unstage(h.srv.cfg.DataDir)

	// With a different saved passphrase, the upload is refused with advice
	// and nothing is staged.
	other := "a completely different passphrase"
	if st, body := admin.do("PUT", "/api/admin/settings/backup", backupSettingsDTO{backupSettings: s, Passphrase: &other}); st != 200 {
		t.Fatalf("change passphrase: %d %s", st, body)
	}
	st, body = admin.req("POST", "/api/admin/restore", nil, func(r *http.Request) {
		r.Header.Set("Content-Type", "application/octet-stream")
		r.Body = io.NopCloser(strings.NewReader(string(raw)))
		r.ContentLength = int64(len(raw))
	})
	if st != http.StatusUnprocessableEntity || !strings.Contains(string(body), "age -d") {
		t.Fatalf("upload with other passphrase: %d %s", st, body)
	}
	if _, err := os.Stat(filepath.Join(h.srv.cfg.DataDir, backup.PendingFile)); !os.IsNotExist(err) {
		t.Fatal("nothing should be staged")
	}
	// A saved backup made with the old passphrase restores when it's given.
	if st, body := admin.do("POST", "/api/admin/backups/"+e.Name+"/restore", nil); st != http.StatusUnprocessableEntity || !strings.Contains(string(body), "passphrase") {
		t.Fatalf("restore without old passphrase: %d %s", st, body)
	}
	if st, body := admin.do("POST", "/api/admin/backups/"+e.Name+"/restore", map[string]string{"passphrase": pass}); st != http.StatusAccepted {
		t.Fatalf("restore with old passphrase: %d %s", st, body)
	}
	_ = backup.Unstage(h.srv.cfg.DataDir)

	// Failure alert: verified admin email + SMTP on, backups forced to fail.
	cm := &captureMailer{}
	h.srv.mail = cm
	u, _ := h.srv.db.R.GetUserByUsername(ctx, "admin")
	addr := "admin@example.com"
	h.srv.db.Write.Exec(`UPDATE users SET email = ?, email_verified_at = 1 WHERE id = ?`, addr, u.ID)
	h.srv.db.Write.Exec(`INSERT INTO system_settings(key, value, updated_at) VALUES ('smtp', '{"enabled":true,"host":"x","port":25,"tls_mode":"none","from_email":"v@example.com"}', 1)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`)
	h.srv.backups.Reserve = 1 << 62
	if _, err := h.srv.RunBackup(ctx, backup.KindScheduled, nil, ""); err == nil {
		t.Fatal("expected low-disk failure")
	}
	if m := cm.last(); cm.count() != 1 || m.To != addr || !strings.Contains(m.Body, "not enough free disk space") {
		t.Fatalf("alert: %d %+v", cm.count(), m)
	}
	// Throttled to one a day.
	h.srv.RunBackup(ctx, backup.KindScheduled, nil, "")
	if cm.count() != 1 {
		t.Fatalf("alerts not throttled: %d", cm.count())
	}
	st2 := h.srv.backupStatus(ctx)
	if st2.LastScheduledOK || st2.LastError == "" {
		t.Fatalf("status after failure: %+v", st2)
	}
}

func TestSchedulerTickRunsDueBackup(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	b := defaultBackupSettings()
	b.Enabled, b.Timezone = true, "UTC"
	b.Time = h.srv.now().UTC().Add(-time.Minute).Format("15:04")
	b.SavedAt = h.srv.now().Add(-48 * time.Hour).Unix()
	raw, _ := json.Marshal(b)
	if _, err := h.srv.db.Write.Exec(`INSERT INTO system_settings(key, value, updated_at) VALUES (?, ?, 1)`, settingBackupSchedule, string(raw)); err != nil {
		t.Fatal(err)
	}
	h.srv.backupTick(ctx)
	deadline := time.Now().Add(15 * time.Second)
	for h.srv.backupRunning.Load() && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	list, _ := h.srv.backups.List()
	if len(list) != 1 || list[0].Kind != backup.KindScheduled {
		t.Fatalf("scheduled run: %+v", list)
	}
	st := h.srv.backupStatus(ctx)
	if !st.LastScheduledOK || st.LastScheduledAt == 0 {
		t.Fatalf("status: %+v", st)
	}
	// The same slot doesn't run twice.
	h.srv.backupTick(ctx)
	time.Sleep(100 * time.Millisecond)
	for h.srv.backupRunning.Load() {
		time.Sleep(20 * time.Millisecond)
	}
	if list, _ := h.srv.backups.List(); len(list) != 1 {
		t.Fatalf("ran twice: %d", len(list))
	}
}
