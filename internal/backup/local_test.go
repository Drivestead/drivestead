package backup

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// liveData builds a small data dir with a database, key and one photo.
func liveData(t *testing.T) (string, *sql.DB) {
	t.Helper()
	src := t.TempDir()
	db, err := sql.Open("sqlite", filepath.Join(src, "vet.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.Exec(`CREATE TABLE users(id INTEGER); INSERT INTO users VALUES (1)`); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(src, "secret.key"), []byte("k"), 0o600)
	up := filepath.Join(src, "uploads", "ab")
	os.MkdirAll(up, 0o700)
	os.WriteFile(filepath.Join(up, strings.Repeat("c", 32)), []byte("jpeg"), 0o600)
	os.MkdirAll(filepath.Join(src, "tmp"), 0o700)
	return src, db
}

func newLocal(t *testing.T, data string) *Local {
	return &Local{Dir: filepath.Join(t.TempDir(), "backups"), DataDir: data, TmpDir: filepath.Join(data, "tmp")}
}

func TestCreateVerifiesAndLocksDown(t *testing.T) {
	ctx := context.Background()
	data, db := liveData(t)
	l := newLocal(t, data)
	e, err := l.Create(ctx, db, "test", KindScheduled, "")
	if err != nil {
		t.Fatal(err)
	}
	if !e.Verified || e.SHA256 == "" || e.Files != 3 || e.Encrypted {
		t.Fatalf("entry %+v", e)
	}
	if !nameRe.MatchString(e.Name) {
		t.Fatalf("name %q", e.Name)
	}
	st, _ := os.Stat(filepath.Join(l.Dir, e.Name))
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("archive mode %v, want 0600", st.Mode().Perm())
	}
	sst, _ := os.Stat(filepath.Join(l.Dir, e.Name+".json"))
	if sst.Mode().Perm() != 0o600 {
		t.Fatalf("sidecar mode %v", sst.Mode().Perm())
	}
	dst, _ := os.Stat(l.Dir)
	if dst.Mode().Perm() != 0o700 {
		t.Fatalf("dir mode %v, want 0700", dst.Mode().Perm())
	}
	list, err := l.List()
	if err != nil || len(list) != 1 || !list[0].Verified || list[0].Kind != KindScheduled {
		t.Fatalf("list %+v %v", list, err)
	}
	// No temp files are left behind.
	des, _ := os.ReadDir(l.Dir)
	for _, d := range des {
		if strings.HasPrefix(d.Name(), tmpPrefix) {
			t.Fatalf("leftover temp file %s", d.Name())
		}
	}
	if _, err := l.VerifyExisting(ctx, e.Name); err != nil {
		t.Fatalf("re-verify: %v", err)
	}
}

func TestDamagedBackupIsDetected(t *testing.T) {
	ctx := context.Background()
	data, db := liveData(t)
	l := newLocal(t, data)
	e, err := l.Create(ctx, db, "test", KindManual, "")
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(l.Dir, e.Name)
	b, _ := os.ReadFile(p)
	b[len(b)/2] ^= 0xff
	os.WriteFile(p, b, 0o600)
	if _, err := l.VerifyExisting(ctx, e.Name); err == nil {
		t.Fatal("a flipped byte must fail verification")
	}
	// Truncation changes the size, so the entry is no longer "verified".
	os.WriteFile(p, b[:len(b)-10], 0o600)
	got, _ := l.Get(e.Name)
	if got.Verified {
		t.Fatal("a truncated file must not count as verified")
	}
}

func TestEncryptedBackup(t *testing.T) {
	ctx := context.Background()
	data, db := liveData(t)
	l := newLocal(t, data)
	const pass = "correct horse battery staple"
	e, err := l.Create(ctx, db, "test", KindScheduled, pass)
	if err != nil {
		t.Fatal(err)
	}
	if !e.Encrypted || !strings.HasSuffix(e.Name, ".tar.gz.age") {
		t.Fatalf("entry %+v", e)
	}
	raw, _ := os.ReadFile(filepath.Join(l.Dir, e.Name))
	if strings.Contains(string(raw), "manifest.json") {
		t.Fatal("archive content is visible in an encrypted backup")
	}
	if _, err := l.VerifyExisting(ctx, e.Name); !errors.Is(err, ErrNeedPassphrase) {
		t.Fatalf("no passphrase: %v", err)
	}
	if _, err := l.VerifyExisting(ctx, e.Name, "the wrong passphrase entirely"); !errors.Is(err, ErrWrongPassphrase) {
		t.Fatalf("wrong passphrase: %v", err)
	}
	if _, err := l.VerifyExisting(ctx, e.Name, "the wrong passphrase entirely", pass); err != nil {
		t.Fatalf("right passphrase second: %v", err)
	}
	// It restores through the normal path once decrypted.
	f, _, _ := l.Open(e.Name)
	defer f.Close()
	plain, enc, err := MaybeDecrypt(f, pass)
	if err != nil || !enc {
		t.Fatal(err)
	}
	if _, err := Stage(ctx, plain, t.TempDir()); err != nil {
		t.Fatalf("stage decrypted: %v", err)
	}
}

func TestNamesAreAllowListed(t *testing.T) {
	data, _ := liveData(t)
	l := newLocal(t, data)
	l.Prepare()
	os.WriteFile(filepath.Join(l.Dir, "notes.txt"), []byte("x"), 0o600)
	os.WriteFile(filepath.Join(l.Dir, "vet-backup-20260101-000000.tar.gz"), []byte("legacy"), 0o600)
	os.Symlink("/etc/passwd", filepath.Join(l.Dir, "vet-backup-20260102-000000-manual-abcdef.tar.gz"))
	list, _ := l.List()
	if len(list) != 1 || list[0].Name != "vet-backup-20260101-000000.tar.gz" || list[0].Verified || list[0].Kind != KindManual {
		t.Fatalf("list %+v", list)
	}
	for _, bad := range []string{"../vet.db", "notes.txt", "vet-backup-20260102-000000-manual-abcdef.tar.gz", "/etc/passwd",
		"vet-backup-20260101-000000-manual-abcdef.tar.gz/../../x"} {
		if _, _, err := l.Open(bad); err == nil {
			t.Errorf("opened %q", bad)
		}
		if err := l.Delete(bad); err == nil {
			t.Errorf("deleted %q", bad)
		}
	}
}

func TestBusyLock(t *testing.T) {
	ctx := context.Background()
	data, db := liveData(t)
	l := newLocal(t, data)
	l.Prepare()
	unlock, err := lockFile(filepath.Join(l.Dir, lockName))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.Create(ctx, db, "test", KindManual, ""); !errors.Is(err, ErrBusy) {
		t.Fatalf("want ErrBusy, got %v", err)
	}
	unlock()
	if _, err := l.Create(ctx, db, "test", KindManual, ""); err != nil {
		t.Fatal(err)
	}
}

func TestLowDiskRefuses(t *testing.T) {
	ctx := context.Background()
	data, db := liveData(t)
	l := newLocal(t, data)
	l.Reserve = 1 << 62 // more than any disk
	if _, err := l.Create(ctx, db, "test", KindManual, ""); !errors.Is(err, ErrLowDisk) {
		t.Fatalf("want ErrLowDisk, got %v", err)
	}
	if list, _ := l.List(); len(list) != 0 {
		t.Fatal("nothing should be written")
	}
}

func TestStaleTempCleanup(t *testing.T) {
	data, _ := liveData(t)
	l := newLocal(t, data)
	l.Prepare()
	old := filepath.Join(l.Dir, tmpPrefix+"x.tmp")
	fresh := filepath.Join(l.Dir, tmpPrefix+"y.tmp")
	os.WriteFile(old, nil, 0o600)
	os.WriteFile(fresh, nil, 0o600)
	past := time.Now().Add(-2 * time.Hour)
	os.Chtimes(old, past, past)
	l.cleanStaleTmp(time.Hour)
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatal("stale temp file kept")
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Fatal("in-progress temp file removed")
	}
}

func TestResolveDirFallsBack(t *testing.T) {
	data := t.TempDir()
	// A default folder that can't be created falls back into the data dir.
	dir, warn := ResolveDir("/proc/definitely-not-writable", false, data)
	if dir != filepath.Join(data, "backups") || warn == "" {
		t.Fatalf("got %q %q", dir, warn)
	}
	dir, warn = ResolveDir(filepath.Join(data, "inside"), true, data)
	if dir != filepath.Join(data, "inside") || warn == "" {
		t.Fatalf("explicit inside data: %q %q", dir, warn)
	}
}

func mk(name string, kind Kind, at time.Time, verified bool) Entry {
	return Entry{Name: name, Kind: kind, CreatedAt: at, Verified: verified}
}

func names(es []Entry) map[string]bool {
	m := map[string]bool{}
	for _, e := range es {
		m[e.Name] = true
	}
	return m
}

func TestRetention(t *testing.T) {
	base := time.Date(2026, 12, 18, 3, 0, 0, 0, time.UTC)
	var entries []Entry
	// 120 daily scheduled backups, newest first.
	for i := 0; i < 120; i++ {
		entries = append(entries, mk(fmt.Sprintf("s%d", i), KindScheduled, base.AddDate(0, 0, -i), true))
	}
	entries = append(entries,
		mk("manual-old", KindManual, base.AddDate(-1, 0, 0), true),
		mk("unverified-old", KindScheduled, base.AddDate(-1, 0, 0), false),
	)
	for i := 0; i < 5; i++ {
		entries = append(entries, mk(fmt.Sprintf("pre-%d", i), KindPreUpgrade, base.AddDate(0, 0, -i), true))
	}
	del := names(SelectForDeletion(entries, Policy{KeepLast: 7, KeepWeekly: 4, KeepMonthly: 6, KeepPreUpgrade: 2}))
	kept := 0
	for _, e := range entries {
		if e.Kind == KindScheduled && e.Verified && !del[e.Name] {
			kept++
		}
	}
	// 7 daily + weekly beyond those (up to 4 weeks overlap) + months: Dec,
	// Nov, Oct, Sep, Aug (all 120 days span 5 months).
	if kept < 7 || kept > 7+4+6 {
		t.Fatalf("kept %d scheduled", kept)
	}
	for i := 0; i < 7; i++ {
		if del[fmt.Sprintf("s%d", i)] {
			t.Fatalf("deleted one of the newest 7: %d", i)
		}
	}
	if del["manual-old"] || del["unverified-old"] {
		t.Fatal("manual and unverified backups must never be rotated")
	}
	if del["pre-0"] || del["pre-1"] || !del["pre-2"] || !del["pre-4"] {
		t.Fatalf("pre-upgrade retention wrong: %v", del)
	}
	// The newest of each month is kept: Aug 20 (oldest in range) is the
	// newest backup in August that is within the 120 days... check one known
	// month boundary instead: Nov 30 is November's newest.
	nov30 := base.AddDate(0, 0, -18) // Dec 18 - 18 days = Nov 30
	for _, e := range entries {
		if e.CreatedAt.Equal(nov30) && e.Kind == KindScheduled && del[e.Name] {
			t.Fatal("November's newest backup was deleted")
		}
	}

	// Pre-upgrade with limit 0 keeps all.
	del = names(SelectForDeletion(entries, Policy{KeepLast: 1}))
	for i := 0; i < 5; i++ {
		if del[fmt.Sprintf("pre-%d", i)] {
			t.Fatal("keep_pre_upgrade 0 must keep all")
		}
	}
}

func TestRetentionNeverDeletesNewestGood(t *testing.T) {
	now := time.Now()
	entries := []Entry{
		mk("only", KindScheduled, now, true),
		mk("broken-newer", KindScheduled, now.Add(time.Hour), false),
	}
	if del := SelectForDeletion(entries, Policy{KeepLast: 0}); len(del) != 0 {
		t.Fatalf("deleted %v", del)
	}
	// Newest verified is a pre-upgrade backup over the pre-upgrade limit.
	entries = []Entry{
		mk("pre-new", KindPreUpgrade, now, true),
		mk("pre-old", KindPreUpgrade, now.Add(-time.Hour), true),
	}
	del := names(SelectForDeletion(entries, Policy{KeepLast: 1, KeepPreUpgrade: 1}))
	if del["pre-new"] || !del["pre-old"] {
		t.Fatalf("got %v", del)
	}
}

func TestRotateDeletesFiles(t *testing.T) {
	ctx := context.Background()
	data, db := liveData(t)
	l := newLocal(t, data)
	var made []Entry
	for i := 0; i < 3; i++ {
		e, err := l.Create(ctx, db, "test", KindScheduled, "")
		if err != nil {
			t.Fatal(err)
		}
		made = append(made, e)
		time.Sleep(1100 * time.Millisecond) // names have 1-second resolution
	}
	deleted, err := l.Rotate(Policy{KeepLast: 1})
	if err != nil || len(deleted) != 2 {
		t.Fatalf("rotate: %v %v", deleted, err)
	}
	list, _ := l.List()
	if len(list) != 1 || list[0].Name != made[2].Name {
		t.Fatalf("left %+v", list)
	}
	if _, err := os.Stat(filepath.Join(l.Dir, made[0].Name+".json")); !os.IsNotExist(err) {
		t.Fatal("sidecar not removed")
	}
}

func TestRestoreDoesNotReviveAccess(t *testing.T) {
	ctx := context.Background()
	src := t.TempDir()
	db, err := sql.Open("sqlite", filepath.Join(src, "vet.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	schema := `CREATE TABLE users(id INTEGER);
		CREATE TABLE sessions(token_hash BLOB);
		CREATE TABLE trusted_devices(token_hash BLOB);
		CREATE TABLE api_keys(key_hash BLOB, revoked_at INTEGER);
		CREATE TABLE system_settings(key TEXT PRIMARY KEY, value TEXT);
		INSERT INTO sessions VALUES (x'01');
		INSERT INTO trusted_devices VALUES (x'02');
		INSERT INTO api_keys VALUES (x'aa', NULL), (x'bb', NULL);
		INSERT INTO system_settings VALUES ('backup_schedule', '{"enabled":true,"keep_last":2,"saved_at":100}')`
	if _, err := db.Exec(schema); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := Write(ctx, db, src, "test", &buf); err != nil {
		t.Fatal(err)
	}
	// After the backup, key "aa" is revoked on the live system.
	if _, err := db.Exec(`UPDATE api_keys SET revoked_at = 555 WHERE key_hash = x'aa'`); err != nil {
		t.Fatal(err)
	}
	db.Close()

	if _, err := Stage(ctx, &buf, src); err != nil {
		t.Fatal(err)
	}
	if ok, err := Apply(src); err != nil || !ok {
		t.Fatalf("apply: %v %v", ok, err)
	}
	r, _ := sql.Open("sqlite", filepath.Join(src, "vet.db"))
	defer r.Close()
	count := func(q string) (n int) {
		if err := r.QueryRow(q).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if count("SELECT count(*) FROM sessions") != 0 || count("SELECT count(*) FROM trusted_devices") != 0 {
		t.Fatal("sessions and remembered devices must not come back")
	}
	if count("SELECT count(*) FROM api_keys WHERE revoked_at = 555 AND key_hash = x'aa'") != 1 {
		t.Fatal("a key revoked after the backup must stay revoked")
	}
	if count("SELECT count(*) FROM api_keys WHERE revoked_at IS NULL") != 1 {
		t.Fatal("other keys must be untouched")
	}
	var raw string
	if err := r.QueryRow(`SELECT value FROM system_settings WHERE key = 'backup_schedule'`).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(raw, `"saved_at":100`) || !strings.Contains(raw, `"keep_last":2`) {
		t.Fatalf("schedule: %s", raw)
	}
}
