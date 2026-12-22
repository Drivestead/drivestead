package app

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Drivestead/drivestead/internal/backup"
	"github.com/Drivestead/drivestead/internal/offsite"
)

// memStore is a bucket in memory.
type memStore struct {
	mu       sync.Mutex
	objs     map[string][]byte
	sums     map[string]string
	putErr   error
	delErr   error
	lastCred offsite.Credentials
	lastT    offsite.Target
}

func (m *memStore) Put(_ context.Context, name string, r io.ReaderAt, size int64, sum string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.putErr != nil {
		return m.putErr
	}
	b := make([]byte, size)
	if _, err := r.ReadAt(b, 0); err != nil && err != io.EOF {
		return err
	}
	m.objs[name], m.sums[name] = b, sum
	return nil
}

func (m *memStore) List(context.Context) ([]offsite.Object, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []offsite.Object
	for n, b := range m.objs {
		out = append(out, offsite.Object{Name: n, Size: int64(len(b))})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func (m *memStore) Get(_ context.Context, name string) (io.ReadCloser, int64, string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	b, ok := m.objs[name]
	if !ok {
		return nil, 0, "", offsite.ErrNoSuchObject
	}
	return io.NopCloser(strings.NewReader(string(b))), int64(len(b)), m.sums[name], nil
}

func (m *memStore) Delete(_ context.Context, name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.delErr != nil {
		return m.delErr
	}
	delete(m.objs, name)
	delete(m.sums, name)
	return nil
}

func (m *memStore) names() []string {
	objs, _ := m.List(context.Background())
	var out []string
	for _, o := range objs {
		out = append(out, o.Name)
	}
	return out
}

func withBucket(h *harness) *memStore {
	m := &memStore{objs: map[string][]byte{}, sums: map[string]string{}}
	h.srv.newStore = func(t offsite.Target, c offsite.Credentials) (offsite.Store, error) {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.lastT, m.lastCred = t, c
		return m, nil
	}
	return m
}

const cloudPass = "correct horse battery staple"

func cloudBody(extra map[string]any) map[string]any {
	b := map[string]any{"enabled": true, "endpoint": "https://s3.example.com", "region": "us-east-1", "bucket": "vet-backups",
		"prefix": "home", "keep_last": 2, "keep_weekly": 0, "keep_monthly": 0, "access_key": "AKIDEXAMPLE",
		"secret_key": "SECRETEXAMPLEKEY", "passphrase": cloudPass, "passphrase_saved": true}
	for k, v := range extra {
		b[k] = v
	}
	return b
}

type cloudState struct {
	Settings  remoteSettingsDTO `json:"settings"`
	Status    remoteStatus      `json:"status"`
	Uploading bool              `json:"uploading"`
}

func getCloud(t *testing.T, c *client) (cloudState, string) {
	t.Helper()
	st, body := c.do("GET", "/api/admin/backups/remote", nil)
	if st != 200 {
		t.Fatalf("cloud: %d %s", st, body)
	}
	var v cloudState
	if err := json.Unmarshal(body, &v); err != nil {
		t.Fatal(err)
	}
	return v, string(body)
}

func wait(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestCloudSettings(t *testing.T) {
	h := newHarness(t)
	m := withBucket(h)
	admin := h.user("admin", RoleAdmin)
	user := h.user("bob", RoleUser)

	for _, r := range [][2]string{{"GET", "/api/admin/backups/remote"}, {"PUT", "/api/admin/settings/backup-remote"},
		{"POST", "/api/admin/backups/remote/test"}, {"GET", "/api/admin/backups/remote/copies"},
		{"POST", "/api/admin/backups/remote/copies/x/restore"}, {"POST", "/api/admin/backups/x/upload"}} {
		var body any
		if r[0] != "GET" {
			body = cloudBody(nil)
		}
		if st, b := user.do(r[0], r[1], body); st != http.StatusForbidden {
			t.Errorf("%s %s as a user: %d %s", r[0], r[1], st, b)
		}
	}
	stale := staleAdmin(t, h, "old")
	st, b := stale.do("PUT", "/api/admin/settings/backup-remote", cloudBody(nil))
	wantStepUp(t, "save", st, b)
	st, b = stale.do("POST", "/api/admin/backups/remote/test", cloudBody(nil))
	wantStepUp(t, "test", st, b)
	st, b = stale.do("POST", "/api/admin/backups/remote/copies/vet-x.tar.gz.age/restore", nil)
	wantStepUp(t, "restore", st, b)

	for name, bad := range map[string]map[string]any{
		"passphrase":       {"passphrase": ""},
		"passphrase_saved": {"passphrase_saved": false},
		"endpoint":         {"endpoint": "http://s3.example.com"},
		"access_key":       {"access_key": "", "secret_key": ""},
		"secret_key":       {"secret_key": ""},
		"keep_last":        {"keep_last": 0},
	} {
		if st, b := admin.do("PUT", "/api/admin/settings/backup-remote", cloudBody(bad)); st != http.StatusUnprocessableEntity || !strings.Contains(string(b), `"`+name+`"`) {
			t.Errorf("%s: %d %s", name, st, b)
		}
	}
	if st, b := admin.do("PUT", "/api/admin/settings/backup-remote", cloudBody(nil)); st != 200 {
		t.Fatalf("save: %d %s", st, b)
	}
	v, raw := getCloud(t, admin)
	if !v.Settings.Enabled || !v.Settings.KeysSet || !v.Settings.PassphraseConfirmed || v.Settings.Prefix != "home/" || v.Settings.Endpoint != "s3.example.com" {
		t.Fatalf("saved: %+v", v.Settings)
	}
	for _, secret := range []string{"AKIDEXAMPLE", "SECRETEXAMPLEKEY", cloudPass} {
		if strings.Contains(raw, secret) {
			t.Fatalf("%q sent back to the browser", secret)
		}
		var n int
		if err := h.srv.db.Read.QueryRow("SELECT count(*) FROM system_settings WHERE instr(value, ?) > 0", secret).Scan(&n); err != nil || n != 0 {
			t.Fatalf("%q stored in the clear (%v)", secret, err)
		}
		if err := h.srv.db.Read.QueryRow("SELECT count(*) FROM auth_events WHERE instr(detail, ?) > 0", secret).Scan(&n); err != nil || n != 0 {
			t.Fatalf("%q written to the audit log (%v)", secret, err)
		}
	}

	// Blank keys keep the saved ones, unless the destination changes.
	keep := cloudBody(map[string]any{"access_key": "", "secret_key": "", "passphrase": "", "passphrase_saved": false, "keep_last": 3})
	if st, b := admin.do("PUT", "/api/admin/settings/backup-remote", keep); st != 200 {
		t.Fatalf("keep keys: %d %s", st, b)
	}
	keep["endpoint"] = "attacker.example.net"
	for _, path := range []string{"/api/admin/settings/backup-remote", "/api/admin/backups/remote/test"} {
		method := "PUT"
		if strings.HasSuffix(path, "test") {
			method = "POST"
		}
		if st, b := admin.do(method, path, keep); st != http.StatusUnprocessableEntity || !strings.Contains(string(b), "enter the keys again") {
			t.Errorf("saved keys went to a new endpoint: %d %s", st, b)
		}
	}
	m.mu.Lock()
	if m.lastT.Endpoint == "attacker.example.net" {
		t.Error("connected to the new endpoint with saved keys")
	}
	m.mu.Unlock()

	// The connection test leaves nothing behind.
	st, b = admin.do("POST", "/api/admin/backups/remote/test", cloudBody(nil))
	if st != 200 || !strings.Contains(string(b), `"delete_refused":false`) || len(m.names()) != 0 {
		t.Fatalf("test: %d %s %v", st, b, m.names())
	}
	m.delErr = errors.New("object locked")
	if st, b = admin.do("POST", "/api/admin/backups/remote/test", cloudBody(nil)); st != 200 || !strings.Contains(string(b), `"delete_refused":true`) {
		t.Fatalf("locked test: %d %s", st, b)
	}

	// The shared passphrase can't be removed while cloud copies need it.
	local := map[string]any{"enabled": false, "frequency": "daily", "weekday": 0, "time": "03:00", "timezone": "UTC",
		"keep_last": 7, "keep_weekly": 4, "keep_monthly": 6, "keep_pre_upgrade": 3, "encrypt": false, "alert_email": true}
	if st, b := admin.do("PUT", "/api/admin/settings/backup", local); st != 200 {
		t.Fatalf("local settings while cloud on: %d %s", st, b)
	}
	local["passphrase"] = ""
	if st, b := admin.do("PUT", "/api/admin/settings/backup", local); st != http.StatusUnprocessableEntity || !strings.Contains(string(b), "cloud copies need a passphrase") {
		t.Fatalf("passphrase removed while cloud on: %d %s", st, b)
	}
}

func TestCloudUploadRetentionAndRestore(t *testing.T) {
	h := newHarness(t)
	m := withBucket(h)
	ctx := context.Background()
	mailer := &captureMailer{}
	h.srv.mail = mailer
	admin := h.user("admin", RoleAdmin)
	if st, b := admin.do("PUT", "/api/admin/settings/backup-remote", cloudBody(nil)); st != 200 {
		t.Fatalf("save: %d %s", st, b)
	}
	// Something that isn't a backup of ours is never listed or deleted.
	m.objs["notes.txt"] = []byte("keep me")

	// "Back up now" copies the new backup, encrypted although local ones aren't.
	runNow := func(n int) backupList {
		t.Helper()
		if st, b := admin.do("POST", "/api/admin/backups", nil); st != http.StatusAccepted {
			t.Fatalf("run: %d %s", st, b)
		}
		return waitBackup(t, admin, n)
	}
	l := runNow(1)
	first := l.Backups[0]
	if first.Encrypted {
		t.Fatal("local backup should be plain here")
	}
	uploaded := func(name string) func() bool {
		return func() bool {
			v, _ := getCloud(t, admin)
			return v.Status.LastUploadName == name && !v.Uploading
		}
	}
	wait(t, "upload", uploaded(first.Name+".age"))
	m.mu.Lock()
	if !strings.HasPrefix(string(m.objs[first.Name+".age"]), "age-encryption.org/") {
		t.Error("the copy isn't encrypted")
	}
	m.mu.Unlock()
	st, b := admin.do("GET", "/api/admin/backups/remote/copies", nil)
	if st != 200 || strings.Contains(string(b), "notes.txt") || !strings.Contains(string(b), first.Name+".age") {
		t.Fatalf("copies: %d %s", st, b)
	}

	// Retention: only scheduled copies are pruned, to keep_last = 2.
	old := []string{"vet-backup-20250101-030000-scheduled-aaaaaa.tar.gz.age", "vet-backup-20250102-030000-scheduled-aaaaaa.tar.gz.age", "vet-backup-20250103-030000-scheduled-aaaaaa.tar.gz.age"}
	m.mu.Lock()
	for _, n := range old {
		m.objs[n] = []byte("x")
	}
	m.delErr = errors.New("object locked")
	m.mu.Unlock()
	e, err := h.srv.RunBackup(ctx, backup.KindScheduled, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	h.srv.uploadBackup(ctx, e.Name, nil, "")
	v, _ := getCloud(t, admin)
	if v.Status.LastError != "" || v.Status.NotDeleted != 2 || len(m.names()) != 6 {
		t.Fatalf("locked bucket: %+v %v", v.Status, m.names())
	}
	m.delErr = nil
	h.srv.uploadBackup(ctx, e.Name, nil, "")
	v, _ = getCloud(t, admin)
	left := strings.Join(m.names(), " ")
	if v.Status.NotDeleted != 0 || strings.Contains(left, old[0]) || strings.Contains(left, old[1]) || !strings.Contains(left, old[2]) ||
		!strings.Contains(left, first.Name) || !strings.Contains(left, "notes.txt") {
		t.Fatalf("after rotation: %+v %v", v.Status, left)
	}

	// A failed upload keeps the local backup, emails once and is retried.
	h.srv.db.Write.Exec(`UPDATE users SET email = 'admin@example.com', email_verified_at = 1 WHERE username = 'admin'`)
	h.srv.db.Write.Exec(`INSERT INTO system_settings(key, value, updated_at) VALUES ('smtp', '{"enabled":true,"host":"x","port":25,"tls_mode":"none","from_email":"v@example.com"}', 1)`)
	m.putErr = errors.New("network unreachable")
	sent := mailer.count()
	h.srv.uploadBackup(ctx, e.Name, nil, "")
	h.srv.uploadBackup(ctx, e.Name, nil, "")
	v, _ = getCloud(t, admin)
	if v.Status.Pending != e.Name || !strings.Contains(v.Status.LastError, "network unreachable") {
		t.Fatalf("failure: %+v", v.Status)
	}
	if got := mailer.count() - sent; got != 1 || !strings.Contains(mailer.last().Body, "network unreachable") {
		t.Fatalf("alerts: %d", got)
	}
	m.putErr = nil
	h.srv.retryUpload(ctx) // too soon
	if v, _ = getCloud(t, admin); v.Status.Pending == "" {
		t.Fatal("retried within the hour")
	}
	h.srv.updateRemoteStatus(ctx, func(st *remoteStatus) { st.LastAttemptAt -= 3700 })
	h.srv.retryUpload(ctx)
	wait(t, "retry", func() bool {
		v, _ := getCloud(t, admin)
		return v.Status.Pending == "" && v.Status.LastError == "" && !v.Uploading
	})

	// Restore a copy that is no longer on the server.
	name := first.Name + ".age"
	if st, b := admin.do("DELETE", "/api/admin/backups/"+first.Name, nil); st != 204 && st != 200 {
		t.Fatalf("delete local: %d %s", st, b)
	}
	if st, b := admin.do("POST", "/api/admin/backups/remote/copies/vet-backup-20250103-030000-scheduled-aaaaaa.tar.gz.age/restore", nil); st < 400 {
		t.Fatalf("restored junk: %d %s", st, b)
	}
	if st, b := admin.do("POST", "/api/admin/backups/remote/copies/"+name+"/restore", nil); st != http.StatusAccepted {
		t.Fatalf("restore: %d %s", st, b)
	}
	if ok, err := backup.Apply(h.srv.cfg.DataDir); err != nil || !ok {
		t.Fatalf("apply: %v %v", ok, err)
	}
}
