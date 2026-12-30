package db

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
)

// Migration 0028 must leave existing users as they are, with the road.
func TestMigration0028HomeVehicles(t *testing.T) {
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
	if _, err := p.UpTo(ctx, 27); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Write.ExecContext(ctx, `INSERT INTO users (id, username, password_hash, currency, created_at, updated_at) VALUES (1, 'alice', '!', 'EUR', 1, 1)`); err != nil {
		t.Fatal(err)
	}
	if err := d.Migrate(ctx, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatal(err)
	}
	u, err := d.R.GetUserByID(ctx, 1)
	if err != nil || u.Currency != "EUR" || u.HomeVehicles != "road" {
		t.Fatalf("existing user changed: %+v %v", u, err)
	}
	if _, err := d.Write.ExecContext(ctx, `UPDATE users SET home_vehicles = 'other'`); err == nil {
		t.Error("an unknown style was accepted")
	}
}
