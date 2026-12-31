package main

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pressly/goose/v3"

	"github.com/Drivestead/drivestead/internal/backup"
	"github.com/Drivestead/drivestead/internal/config"
	"github.com/Drivestead/drivestead/internal/db"
)

// oldDatabase makes a database as version 0.3.0 plus later builds left it.
func oldDatabase(t *testing.T, env map[string]string) (*config.Config, *db.DB) {
	t.Helper()
	dir := t.TempDir()
	vars := map[string]string{"DRIVESTEAD_BASE_URL": "http://localhost:8080", "DRIVESTEAD_DATA_DIR": filepath.Join(dir, "data"), "DRIVESTEAD_BACKUP_DIR": filepath.Join(dir, "backups")}
	for k, v := range env {
		vars[k] = v
	}
	c, err := config.LoadFrom(func(k string) (string, bool) { v, ok := vars[k]; return v, ok })
	if err != nil {
		t.Fatal(err)
	}
	if err := prepareDataDir(c, false); err != nil {
		t.Fatal(err)
	}
	d, err := db.Open(context.Background(), c.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	p, err := goose.NewProvider(goose.DialectSQLite3, d.Write, os.DirFS("../../internal/db/migrations"), goose.WithDisableGlobalRegistry(true))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(context.Background(), 28); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Write.Exec(`INSERT INTO users (id, username, password_hash, currency, created_at, updated_at) VALUES (1, 'alice', '!', 'EUR', 1, 1)`); err != nil {
		t.Fatal(err)
	}
	return c, d
}

func upgradeBackups(t *testing.T, c *config.Config) []backup.Entry {
	t.Helper()
	list, err := (&backup.Local{Dir: c.BackupDir}).List()
	if err != nil {
		t.Fatal(err)
	}
	return list
}

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

func schema(t *testing.T, d *db.DB) int64 {
	t.Helper()
	i, err := d.Info(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return i.SchemaVersion
}

func TestUpgradeMakesOneBackupFirst(t *testing.T) {
	ctx := context.Background()
	c, d := oldDatabase(t, nil)
	if err := upgradeDB(ctx, c, d, quiet, false); err != nil {
		t.Fatal(err)
	}
	got := upgradeBackups(t, c)
	if len(got) != 1 || got[0].Kind != backup.KindPreUpgrade || !got[0].Verified {
		t.Fatalf("backups = %+v", got)
	}
	if v := schema(t, d); v <= 28 {
		t.Fatalf("not upgraded: %d", v)
	}
	// The backup holds the database from before.
	f, _, err := (&backup.Local{Dir: c.BackupDir}).Open(got[0].Name)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	to := t.TempDir()
	if err := os.MkdirAll(filepath.Join(to, "tmp"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := backup.Stage(ctx, f, to); err != nil {
		t.Fatal(err)
	}
	if ok, err := backup.Apply(to); err != nil || !ok {
		t.Fatalf("apply: %v %v", ok, err)
	}
	old, err := db.Open(ctx, filepath.Join(to, "vet.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	if v := schema(t, old); v != 28 {
		t.Fatalf("backup has schema %d", v)
	}
	// Nothing is pending on the next start.
	if err := upgradeDB(ctx, c, d, quiet, false); err != nil || len(upgradeBackups(t, c)) != 1 {
		t.Fatalf("second start: %v, %d backups", err, len(upgradeBackups(t, c)))
	}
}

func TestUpgradeStopsWithoutBackup(t *testing.T) {
	ctx := context.Background()
	file := filepath.Join(t.TempDir(), "not-a-folder")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	c, d := oldDatabase(t, map[string]string{"DRIVESTEAD_BACKUP_DIR": file})
	err := upgradeDB(ctx, c, d, quiet, false)
	if err == nil || !strings.Contains(err.Error(), "NOT upgraded") {
		t.Fatalf("err = %v", err)
	}
	if v := schema(t, d); v != 28 {
		t.Fatalf("upgraded to %d without a backup", v)
	}
	c.UpgradeBackup = false
	if err := upgradeDB(ctx, c, d, quiet, false); err != nil || schema(t, d) <= 28 {
		t.Fatalf("with the override: %v", err)
	}
}

func TestUpgradeUsesTheScriptsBackup(t *testing.T) {
	ctx := context.Background()
	c, d := oldDatabase(t, nil)
	first := func() string {
		_, name, made, err := backupBeforeUpgrade(ctx, c, d, quiet)
		if err != nil || !made {
			t.Fatalf("made = %v, err = %v", made, err)
		}
		return name
	}()
	if _, name, made, err := backupBeforeUpgrade(ctx, c, d, quiet); err != nil || made || name != first {
		t.Fatalf("a second one: %q made=%v err=%v", name, made, err)
	}
	// Something was logged since, so that backup would lose it.
	if _, err := d.Write.Exec(`INSERT INTO auth_events (event, created_at) VALUES ('fuel.create', 1)`); err != nil {
		t.Fatal(err)
	}
	if err := upgradeDB(ctx, c, d, quiet, false); err != nil {
		t.Fatal(err)
	}
	if n := len(upgradeBackups(t, c)); n != 2 {
		t.Fatalf("%d backups, want 2", n)
	}
}

func TestNoUpgradeBackupWhenNotNeeded(t *testing.T) {
	ctx := context.Background()
	// A new installation.
	c, _ := oldDatabase(t, nil)
	d, err := db.Open(ctx, filepath.Join(t.TempDir(), "vet.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err := upgradeDB(ctx, c, d, quiet, false); err != nil {
		t.Fatal(err)
	}
	// A restore that was just applied.
	c2, d2 := oldDatabase(t, nil)
	if err := upgradeDB(ctx, c2, d2, quiet, true); err != nil {
		t.Fatal(err)
	}
	if a, b := len(upgradeBackups(t, c)), len(upgradeBackups(t, c2)); a+b != 0 {
		t.Fatalf("%d and %d backups", a, b)
	}
}

func TestAnswerWhileUpgrading(t *testing.T) {
	c, d := oldDatabase(t, nil)
	srv := httptest.NewServer(http.NotFoundHandler()) // a free port
	c.ListenAddr = srv.Listener.Addr().String()
	srv.Close()
	stop := answerWhileUpgrading(context.Background(), c, d, quiet)
	get := func(path string) int {
		for i := 0; ; i++ {
			res, err := http.Get("http://" + c.ListenAddr + path)
			if err == nil {
				res.Body.Close()
				return res.StatusCode
			}
			if i > 1000 {
				t.Fatal(err)
			}
		}
	}
	if a, b := get("/healthz"), get("/api/vehicles"); a != 200 || b != 503 {
		t.Fatalf("healthz %d, others %d", a, b)
	}
	stop()
	if _, err := http.Get("http://" + c.ListenAddr + "/healthz"); err == nil {
		t.Fatal("still answering after stop")
	}
}
