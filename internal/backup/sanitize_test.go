package backup

import (
	"context"
	"database/sql"
	"io"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/Drivestead/drivestead/internal/db"
)

func TestRestoreKeepsOnlyLiveCredentials(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	live, old := filepath.Join(dir, "live.db"), filepath.Join(dir, "old.db")
	d, err := db.Open(ctx, live)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err := d.Migrate(ctx, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatal(err)
	}
	exec := func(q string) {
		t.Helper()
		if _, err := d.Write.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO users (id, username, password_hash, role, created_at, updated_at) VALUES (1, 'amy', 'x', 'user', 0, 0)`)
	exec(`INSERT INTO trusted_devices (id, user_id, name, token_hash, rotated_at, created_at, last_used_at, expires_at) VALUES (1, 1, 'phone', x'01', 0, 0, 0, 0)`)
	for _, n := range []string{"1", "2"} {
		exec(`INSERT INTO passkeys (user_id, user_handle, credential_id, data, name, created_at) VALUES (1, x'aa', x'0` + n + `', 'old', 'k` + n + `', 0)`)
		exec(`INSERT INTO push_subscriptions (user_id, endpoint, p256dh, auth, name, device_id, session_hash, created_at) VALUES (1, 'e` + n + `', 'p', 'a', 'n', 1, x'02', 0)`)
	}
	exec(`INSERT INTO oauth_clients (id, name, redirect_uris, created_at) VALUES ('c', 'app', '[]', 0)`)
	exec(`INSERT INTO oauth_grants (id, user_id, client_id, redirect_host, created_at, expires_at) VALUES (1, 1, 'c', 'a.example', 0, 0)`)
	exec(`INSERT INTO oauth_codes (hash, grant_id, redirect_uri, challenge, expires_at) VALUES (x'01', 1, 'u', 'c', 0)`)
	exec(`INSERT INTO oauth_tokens (hash, grant_id, kind, expires_at) VALUES (x'02', 1, 'refresh', 0)`)
	exec(`VACUUM INTO '` + old + `'`)
	// Since the backup: one of each removed, the other passkey used.
	exec(`DELETE FROM passkeys WHERE credential_id = x'02'`)
	exec(`DELETE FROM push_subscriptions WHERE endpoint = 'e2'`)
	exec(`UPDATE passkeys SET data = 'newer'`)

	check := func(livePath string, wantPasskeys, wantSubs int) {
		t.Helper()
		staged := filepath.Join(t.TempDir(), "staged.db")
		src, err := sql.Open("sqlite", "file:"+old)
		if err != nil {
			t.Fatal(err)
		}
		defer src.Close()
		if _, err := src.ExecContext(ctx, "VACUUM INTO ?", staged); err != nil {
			t.Fatal(err)
		}
		if err := prepareRestored(ctx, staged, livePath); err != nil {
			t.Fatal(err)
		}
		got, err := sql.Open("sqlite", "file:"+staged+"?_pragma=foreign_keys(1)")
		if err != nil {
			t.Fatal(err)
		}
		defer got.Close()
		var left int
		if err := got.QueryRow(`SELECT (SELECT count(*) FROM oauth_clients) + (SELECT count(*) FROM oauth_grants) +
			(SELECT count(*) FROM oauth_codes) + (SELECT count(*) FROM oauth_tokens)`).Scan(&left); err != nil || left != 0 {
			t.Errorf("app sign-in rows after a restore: %d %v", left, err)
		}
		var p, s, stale int
		if err := got.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM passkeys), (SELECT count(*) FROM push_subscriptions),
			(SELECT count(*) FROM push_subscriptions WHERE device_id IS NOT NULL OR session_hash IS NOT NULL)`).Scan(&p, &s, &stale); err != nil {
			t.Fatal(err)
		}
		if p != wantPasskeys || s != wantSubs || stale != 0 {
			t.Errorf("passkeys=%d subscriptions=%d stale=%d, want %d, %d, 0", p, s, stale, wantPasskeys, wantSubs)
		}
		if p == 1 {
			var data string
			if err := got.QueryRowContext(ctx, "SELECT data FROM passkeys").Scan(&data); err != nil || data != "newer" {
				t.Errorf("data = %q %v", data, err)
			}
		}
	}
	check(live, 1, 1)
	check(filepath.Join(dir, "missing.db"), 0, 0) // nothing to check against
}
