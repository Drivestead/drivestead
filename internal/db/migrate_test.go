package db

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
)

// Migration 0012 must upgrade a database that already holds data without
// touching it, and seed expense categories for the accounts already there.
func TestMigration0012PreservesDataAndSeedsCategories(t *testing.T) {
	for _, from := range []int64{7, 9} {
		t.Run(fmt.Sprint(from), func(t *testing.T) { migrate0012From(t, from) })
	}
}

func migrate0012From(t *testing.T, from int64) {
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
	if _, err := p.UpTo(ctx, from); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO users (id, username, password_hash, created_at, updated_at) VALUES (1, 'alice', '!', 1, 1), (2, 'guest', '!', 1, 1)`,
		`INSERT INTO vehicles (id, user_id, make, model, created_at, updated_at) VALUES (10, 1, 'Toyota', 'Tacoma', 1, 1)`,
		`INSERT INTO attachments (id, user_id, vehicle_id, kind, storage_key, mime_type, size_bytes, sha256, created_at)
		 VALUES (100, 1, 10, 'photo', 'k1', 'image/jpeg', 5, 'abc', 1)`,
	} {
		if _, err := d.Write.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}

	if err := d.Migrate(ctx, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatal(err)
	}

	var n, shared int
	if err := d.Read.QueryRowContext(ctx, `SELECT count(*), sum(shared) FROM expense_categories WHERE user_id = 1`).Scan(&n, &shared); err != nil {
		t.Fatal(err)
	}
	if n != 11 || shared != 3 {
		t.Errorf("user 1: %d categories, %d shared; want 11, 3", n, shared)
	}
	if err := d.Read.QueryRowContext(ctx, `SELECT count(*) FROM expense_categories WHERE user_id = 2`).Scan(&n); err != nil || n != 11 {
		t.Errorf("user 2: %d categories (%v)", n, err)
	}
	var key string
	var exp *int64
	if err := d.Read.QueryRowContext(ctx, `SELECT storage_key, expense_id FROM attachments WHERE id = 100`).Scan(&key, &exp); err != nil {
		t.Fatal(err)
	}
	if key != "k1" || exp != nil {
		t.Errorf("existing attachment changed: %q %v", key, exp)
	}
	// Existing rows can still be updated (the new trigger only checks
	// attachments that point at an expense).
	if _, err := d.Write.ExecContext(ctx, `UPDATE attachments SET is_cover = 1 WHERE id = 100`); err != nil {
		t.Errorf("update existing attachment: %v", err)
	}
}

// TestMigration0014PreservesAttachments upgrades a database that already has
// attachments (schema at 0007) and checks the existing
// rows survive untouched with no fill-up link, and that deleting a fill-up
// cascades to its receipts.
func TestMigration0014PreservesAttachments(t *testing.T) {
	for _, from := range []int64{7, 13} {
		t.Run(fmt.Sprint(from), func(t *testing.T) { migrate0014From(t, from) })
	}
}

func migrate0014From(t *testing.T, from int64) {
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
	if _, err := p.UpTo(ctx, from); err != nil {
		t.Fatal(err)
	}
	mustExec := func(q string, args ...any) {
		t.Helper()
		if _, err := d.Write.ExecContext(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	mustExec(`INSERT INTO users (id, username, password_hash, created_at, updated_at) VALUES (1, 'alice', '!', 1, 1)`)
	mustExec(`INSERT INTO vehicles (id, user_id, make, model, created_at, updated_at) VALUES (1, 1, 'Honda', 'Fit', 1, 1)`)
	mustExec(`INSERT INTO attachments (id, user_id, vehicle_id, kind, storage_key, mime_type, size_bytes, sha256, is_cover, created_at)
	          VALUES (1, 1, 1, 'photo', '0123456789abcdef0123456789abcdef', 'image/jpeg', 10, 'x', 1, 1)`)

	if err := d.Migrate(ctx, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatal(err)
	}
	var key string
	var cover int64
	var fuel *int64
	if err := d.Read.QueryRowContext(ctx, `SELECT storage_key, is_cover, fuel_log_id FROM attachments WHERE id = 1`).Scan(&key, &cover, &fuel); err != nil {
		t.Fatal(err)
	}
	// 0016 adds an empty default vehicle; existing accounts are unchanged.
	var def *int64
	if err := d.Read.QueryRowContext(ctx, `SELECT default_vehicle_id FROM users WHERE id = 1`).Scan(&def); err != nil || def != nil {
		t.Fatalf("default_vehicle_id: %v %v", def, err)
	}
	if key != "0123456789abcdef0123456789abcdef" || cover != 1 || fuel != nil {
		t.Fatalf("existing attachment changed: key=%s cover=%d fuel=%v", key, cover, fuel)
	}

	mustExec(`INSERT INTO fuel_logs (id, user_id, vehicle_id, filled_at, odometer, volume_milli, volume_unit, price_per_unit_mills, total_cost_cents, is_full, created_at, updated_at)
	          VALUES (1, 1, 1, 1, 100, 1000, 'gal_us', 3000, 300, 1, 1, 1)`)
	mustExec(`INSERT INTO attachments (id, user_id, vehicle_id, fuel_log_id, kind, storage_key, mime_type, size_bytes, sha256, created_at)
	          VALUES (2, 1, 1, 1, 'receipt', 'fedcba9876543210fedcba9876543210', 'image/jpeg', 10, 'y', 1)`)
	// A link to a fill-up that doesn't exist is refused by the foreign key.
	if _, err := d.Write.ExecContext(ctx, `INSERT INTO attachments (user_id, vehicle_id, fuel_log_id, kind, storage_key, mime_type, size_bytes, sha256, created_at)
	          VALUES (1, 1, 999, 'receipt', 'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa', 'image/jpeg', 10, 'z', 1)`); err == nil {
		t.Fatal("dangling fuel_log_id accepted")
	}
	mustExec(`DELETE FROM fuel_logs WHERE id = 1`)
	var n int
	d.Read.QueryRowContext(ctx, `SELECT count(*) FROM attachments`).Scan(&n)
	if n != 1 {
		t.Fatalf("want 1 attachment left after cascade, got %d", n)
	}
}

// TestTrustedDevicesMigrationOutOfOrder covers a database already
// at 0016 when 0010 (remembered devices) arrives: it must apply, keep the
// existing rows, and leave the database reporting itself current.
func TestTrustedDevicesMigrationOutOfOrder(t *testing.T) {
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
	for _, s := range p.ListSources() {
		if s.Version == 10 {
			continue
		}
		if _, err := p.ApplyVersion(ctx, s.Version, true); err != nil {
			t.Fatalf("apply %d: %v", s.Version, err)
		}
	}
	mustExec := func(q string) {
		t.Helper()
		if _, err := d.Write.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	mustExec(`INSERT INTO users (id, username, password_hash, created_at, updated_at) VALUES (1, 'alice', '!', 1, 1)`)
	mustExec(`INSERT INTO vehicles (id, user_id, make, model, created_at, updated_at) VALUES (1, 1, 'Honda', 'Fit', 1, 1)`)
	mustExec(`UPDATE users SET default_vehicle_id = 1 WHERE id = 1`)
	mustExec(`INSERT INTO sessions (token_hash, user_id, csrf_token, created_at, last_seen_at, expires_at) VALUES (x'01', 1, 'c', 1, 1, 9999999999)`)

	if ok, err := d.MigrationsCurrent(ctx); err != nil || ok {
		t.Fatalf("0010 pending but reported current: %v %v", ok, err)
	}
	if err := d.Migrate(ctx, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatal(err)
	}
	if ok, err := d.MigrationsCurrent(ctx); err != nil || !ok {
		t.Fatalf("not current after migrate: %v %v", ok, err)
	}
	count := func(q string) (n int) {
		t.Helper()
		if err := d.Write.QueryRowContext(ctx, q).Scan(&n); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		return n
	}
	if count(`SELECT count(*) FROM users WHERE default_vehicle_id = 1`) != 1 ||
		count(`SELECT count(*) FROM vehicles`) != 1 ||
		count(`SELECT count(*) FROM sessions WHERE device_id IS NULL`) != 1 {
		t.Fatal("existing rows changed")
	}
	// Revoking a device ends its sessions; deleting a user removes both.
	mustExec(`INSERT INTO trusted_devices (id, user_id, name, token_hash, rotated_at, created_at, last_used_at, expires_at) VALUES (1, 1, 'iPhone', x'02', 1, 1, 1, 9999999999)`)
	mustExec(`INSERT INTO sessions (token_hash, user_id, csrf_token, created_at, last_seen_at, expires_at, device_id) VALUES (x'03', 1, 'c', 1, 1, 9999999999, 1)`)
	mustExec(`DELETE FROM trusted_devices WHERE id = 1`)
	if count(`SELECT count(*) FROM sessions`) != 1 {
		t.Fatal("revoking a device did not end its session")
	}
}

// From the last version without tires and issues: every existing row stays as
// it was, and the new column on attachments is empty.
func TestMigrations0029And0030KeepData(t *testing.T) {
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
	if _, err := p.UpTo(ctx, 28); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO users (id, username, password_hash, created_at, updated_at) VALUES (1, 'alice', '!', 1, 1)`,
		`INSERT INTO vehicles (id, user_id, make, model, created_at, updated_at) VALUES (1, 1, 'Honda', 'Fit', 1, 1), (2, 1, 'Ford', 'Van', 1, 1)`,
		`INSERT INTO service_types (id, user_id, name) VALUES (100, 1, 'Tire rotation')`,
		`INSERT INTO service_records (id, user_id, vehicle_id, service_type_id, service_date, performed_by, cost_cents, created_at, updated_at)
		 VALUES (1, 1, 1, 100, '2026-01-01', 'shop', 500, 1, 1)`,
		`INSERT INTO attachments (id, user_id, vehicle_id, kind, storage_key, mime_type, size_bytes, sha256, is_cover, created_at)
		 VALUES (1, 1, 1, 'photo', '0123456789abcdef0123456789abcdef', 'image/jpeg', 10, 'x', 1, 1)`,
		`INSERT INTO attachments (id, user_id, vehicle_id, service_record_id, kind, storage_key, mime_type, size_bytes, sha256, created_at)
		 VALUES (2, 1, 1, 1, 'receipt', 'fedcba9876543210fedcba9876543210', 'image/jpeg', 10, 'y', 1)`,
	} {
		if _, err := d.Write.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	tables := map[string]string{ // the columns each table had at 28
		"users": "", "vehicles": "", "service_types": "", "service_records": "", "attachments": "",
	}
	dump := func(table string) (out string) {
		t.Helper()
		if err := d.Write.QueryRowContext(ctx, "SELECT group_concat(quote("+strings.ReplaceAll(tables[table], ",", ")||'|'||quote(")+"), char(10)) FROM "+table).Scan(&out); err != nil {
			t.Fatal(table, err)
		}
		return out
	}
	before := map[string]string{}
	for table := range tables {
		var cols string
		if err := d.Write.QueryRowContext(ctx, "SELECT group_concat(name) FROM pragma_table_info(?)", table).Scan(&cols); err != nil {
			t.Fatal(err)
		}
		tables[table] = cols
		before[table] = dump(table)
	}
	if err := d.Migrate(ctx, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatal(err)
	}
	for table, was := range before {
		if now := dump(table); now != was || was == "" {
			t.Errorf("%s changed:\n%s\nwas\n%s", table, now, was)
		}
	}
	var n int
	if err := d.Read.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM attachments WHERE issue_id IS NOT NULL) + (SELECT count(*) FROM pragma_foreign_key_check)`).Scan(&n); err != nil || n != 0 {
		t.Errorf("new links or broken keys: %d %v", n, err)
	}
}

// From the version before repairs: the records stay as they were, and are all
// maintenance.
func TestMigration0031KeepsServiceRecords(t *testing.T) {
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
	if _, err := p.UpTo(ctx, 30); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO users (id, username, password_hash, created_at, updated_at) VALUES (1, 'alice', '!', 1, 1)`,
		`INSERT INTO vehicles (id, user_id, make, model, created_at, updated_at) VALUES (1, 1, 'Honda', 'Fit', 1, 1)`,
		`INSERT INTO service_types (id, user_id, name) VALUES (100, 1, 'Brakes')`,
		`INSERT INTO service_records (id, user_id, vehicle_id, service_type_id, service_date, odometer, performed_by, shop_name, cost_cents, notes, created_at, updated_at)
		 VALUES (1, 1, 1, 100, '2026-01-01', 500, 'shop', 'Acme', 500, 'note', 1, 2), (2, 1, 1, 100, '2026-02-01', NULL, 'diy', NULL, 0, NULL, 3, 4)`,
	} {
		if _, err := d.Write.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	dump := func() (out string) {
		t.Helper()
		if err := d.Write.QueryRowContext(ctx, `SELECT group_concat(concat_ws('|', id, user_id, vehicle_id, service_type_id, service_date, ifnull(odometer,'-'),
			performed_by, ifnull(shop_name,'-'), cost_cents, ifnull(notes,'-'), created_at, updated_at), char(10)) FROM service_records`).Scan(&out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	before := dump()
	if err := d.Migrate(ctx, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatal(err)
	}
	if now := dump(); now != before {
		t.Errorf("records changed:\n%s\nwas\n%s", now, before)
	}
	var n int
	if err := d.Read.QueryRowContext(ctx, `SELECT count(*) FROM service_records WHERE is_repair <> 0`).Scan(&n); err != nil || n != 0 {
		t.Errorf("%d repairs, %v", n, err)
	}
}
