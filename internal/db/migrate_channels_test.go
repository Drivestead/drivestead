package db

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
)

// Migration 0019 must count what was already sent as sent by email too, or
// every old reminder would be emailed again after the upgrade.
func TestMigration0019KeepsSentState(t *testing.T) {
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
	if _, err := p.UpTo(ctx, 18); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO users (id, username, password_hash, created_at, updated_at) VALUES (1, 'alice', '!', 1, 1)`,
		`INSERT INTO vehicles (id, user_id, make, model, created_at, updated_at) VALUES (10, 1, 'Toyota', 'Tacoma', 1, 1)`,
		`INSERT INTO reminders (id, user_id, vehicle_id, title, due_mode, due_date, last_notified_state, last_notified_at, created_at, updated_at)
		 VALUES (1, 1, 10, 'Oil', 'date', '2020-01-01', 'overdue', 123, 1, 1),
		        (2, 1, 10, 'Tires', 'date', '2020-01-01', NULL, NULL, 1, 1)`,
		`INSERT INTO documents (id, user_id, vehicle_id, doc_type, expires_on, last_notified_state, last_notified_at, created_at, updated_at)
		 VALUES (1, 1, 10, 'registration', '2020-01-01', 'due', 456, 1, 1)`,
	} {
		if _, err := d.Write.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	if err := d.Migrate(ctx, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		query string
		want  int
	}{
		{`SELECT count(*) FROM reminders WHERE id = 1 AND last_notified_state = 'overdue' AND email_notified_state = 'overdue' AND email_notified_at = 123`, 1},
		{`SELECT count(*) FROM reminders WHERE id = 2 AND email_notified_state IS NULL`, 1},
		{`SELECT count(*) FROM documents WHERE id = 1 AND last_notified_state = 'due' AND email_notified_state = 'due' AND email_notified_at = 456`, 1},
	} {
		var n int
		if err := d.Read.QueryRowContext(ctx, c.query).Scan(&n); err != nil || n != c.want {
			t.Errorf("%s: %d %v", c.query, n, err)
		}
	}
}
