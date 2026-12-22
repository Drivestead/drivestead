package db

import (
	"context"
	"io"
	"io/fs"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/pressly/goose/v3"
)

// Migration 0015 must upgrade a database that already holds data without
// touching it, and its constraints must hold.
func TestMigration0015Reports(t *testing.T) {
	ctx := context.Background()
	d, err := Open(ctx, filepath.Join(t.TempDir(), "vet.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	p, err := provider(d.Write)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 7); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO users (id, username, password_hash, created_at, updated_at) VALUES (1, 'alice', '!', 1, 1)`,
		`INSERT INTO vehicles (id, user_id, make, model, created_at, updated_at) VALUES (10, 1, 'Toyota', 'Tacoma', 1, 1)`,
	} {
		if _, err := d.Write.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	if err := d.Migrate(ctx, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := d.Read.QueryRowContext(ctx, `SELECT count(*) FROM vehicles WHERE id = 10 AND user_id = 1`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("existing data changed: %d %v", n, err)
	}
	ok := `INSERT INTO reports (id, user_id, name, metrics, vehicle_scope, period_kind, frequency, day_of_month, created_at, updated_at)
	       VALUES (1, 1, 'Monthly', '["distance"]', 'selected', 'previous_month', 'monthly', 1, 1, 1)`
	if _, err := d.Write.ExecContext(ctx, ok); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Write.ExecContext(ctx, `INSERT INTO report_vehicles (report_id, vehicle_id) VALUES (1, 10)`); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{
		`INSERT INTO reports (user_id, name, metrics, vehicle_scope, period_kind, frequency, created_at, updated_at) VALUES (1, 'x', '{}', 'all', 'previous_month', 'none', 1, 1)`,
		`INSERT INTO reports (user_id, name, metrics, vehicle_scope, period_kind, frequency, created_at, updated_at) VALUES (1, 'x', '[]', 'all', 'last_n_days', 'none', 1, 1)`,
		`INSERT INTO reports (user_id, name, metrics, vehicle_scope, period_kind, frequency, created_at, updated_at) VALUES (1, 'x', '[]', 'all', 'previous_month', 'weekly', 1, 1)`,
		`INSERT INTO report_runs (report_id, user_id, period_start, period_end, source, status, result_json, created_at) VALUES (1, 2, '2026-11-01', '2026-11-30', 'manual', 'sent', '{}', 1)`,
		`INSERT INTO report_vehicles (report_id, vehicle_id) VALUES (1, 999)`,
	} {
		if _, err := d.Write.ExecContext(ctx, bad); err == nil {
			t.Errorf("accepted: %s", bad)
		}
	}
	// Deleting the vehicle unlinks it; deleting the user removes the report.
	if _, err := d.Write.ExecContext(ctx, `DELETE FROM vehicles WHERE id = 10`); err != nil {
		t.Fatal(err)
	}
	if err := d.Read.QueryRowContext(ctx, `SELECT count(*) FROM report_vehicles`).Scan(&n); err != nil || n != 0 {
		t.Errorf("report_vehicles left: %d", n)
	}
	if _, err := d.Write.ExecContext(ctx, `DELETE FROM users WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	if err := d.Read.QueryRowContext(ctx, `SELECT count(*) FROM reports`).Scan(&n); err != nil || n != 0 {
		t.Errorf("reports left: %d", n)
	}
}

// The live database already has 0016 applied, so 0015 arrives out of order.
func TestMigration0015AfterLaterOnes(t *testing.T) {
	ctx := context.Background()
	d, err := Open(ctx, filepath.Join(t.TempDir(), "vet.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	sub, err := fs.Sub(migrationsFS, "migrations")
	if err != nil {
		t.Fatal(err)
	}
	before, err := goose.NewProvider(goose.DialectSQLite3, d.Write, sub, goose.WithDisableGlobalRegistry(true),
		goose.WithAllowOutofOrder(true), goose.WithExcludeVersions([]int64{15}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := before.Up(ctx); err != nil {
		t.Fatal(err)
	}
	if v, err := before.GetDBVersion(ctx); err != nil || v < 16 {
		t.Fatalf("version = %d %v", v, err)
	}
	for _, q := range []string{
		`INSERT INTO users (id, username, password_hash, created_at, updated_at) VALUES (1, 'alice', '!', 1, 1)`,
		`INSERT INTO vehicles (id, user_id, make, model, created_at, updated_at) VALUES (10, 1, 'Toyota', 'Tacoma', 1, 1)`,
		`UPDATE users SET default_vehicle_id = 10 WHERE id = 1`,
	} {
		if _, err := d.Write.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	if ok, err := d.MigrationsCurrent(ctx); err != nil || ok {
		t.Fatalf("current before 0015: %v %v", ok, err)
	}
	if err := d.Migrate(ctx, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatal(err)
	}
	if ok, err := d.MigrationsCurrent(ctx); err != nil || !ok {
		t.Fatalf("current after 0015: %v %v", ok, err)
	}
	var n int
	if err := d.Read.QueryRowContext(ctx, `SELECT count(*) FROM users u JOIN vehicles v ON v.id = u.default_vehicle_id WHERE v.id = 10`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("existing data changed: %d %v", n, err)
	}
	if err := d.Read.QueryRowContext(ctx, `SELECT count(*) FROM reports`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("reports: %d %v", n, err)
	}
}
