package db

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
)

// Migration 0023 must leave existing users as they are, with the choice off.
func TestMigration0023HideArchived(t *testing.T) {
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
	if _, err := p.UpTo(ctx, 22); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Write.ExecContext(ctx, `INSERT INTO users (id, username, password_hash, currency, created_at, updated_at) VALUES (1, 'alice', '!', 'EUR', 1, 1)`); err != nil {
		t.Fatal(err)
	}
	if err := d.Migrate(ctx, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatal(err)
	}
	u, err := d.R.GetUserByID(ctx, 1)
	if err != nil || u.Currency != "EUR" || u.HideArchived != 0 {
		t.Fatalf("existing user changed: %+v %v", u, err)
	}
	if _, err := d.Write.ExecContext(ctx, `UPDATE users SET hide_archived = 2`); err == nil {
		t.Error("a value other than 0 or 1 was accepted")
	}
}
