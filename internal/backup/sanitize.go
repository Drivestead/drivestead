package backup

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"time"
)

// prepareRestored adjusts a staged database before it replaces the live one,
// so that going back in time doesn't hand access back or set off surprises:
//
//   - every sign-in session and remembered device is removed. Otherwise a
//     device or session revoked after the backup (a lost phone) would work
//     again. Everyone signs in again.
//   - API keys revoked in the live database stay revoked.
//   - the backup schedule counts as just saved, so a restore of an old
//     backup doesn't immediately run a backup and rotate the folder.
//
// Removing sessions and devices must succeed, or the restore is refused.
// Carrying revocations over is best effort: the live database may be the
// damaged thing being replaced.
func prepareRestored(ctx context.Context, stagedPath, livePath string) error {
	db, err := sql.Open("sqlite", "file:"+stagedPath)
	if err != nil {
		return err
	}
	defer db.Close()
	db.SetMaxOpenConns(1) // ATTACH is per connection

	// Push subscriptions and passkeys survive only if the database being
	// replaced still has them, so one removed since the backup stays removed.
	// This runs first: it unlinks them from the devices deleted below.
	if err := keepOnlyLiveCredentials(ctx, db, livePath); err != nil {
		return err
	}
	if err := keepOnlyLivePasskeys(ctx, db, livePath); err != nil {
		return err
	}

	// Older backups may not have every table.
	for _, t := range []struct{ table, stmt string }{
		{"sessions", "DELETE FROM sessions"},
		{"trusted_devices", "DELETE FROM trusted_devices"},
		// Connected apps sign in again.
		{"oauth_tokens", "DELETE FROM oauth_tokens"},
		{"oauth_codes", "DELETE FROM oauth_codes"},
		{"oauth_grants", "DELETE FROM oauth_grants"},
		{"oauth_clients", "DELETE FROM oauth_clients"},
	} {
		ok, err := hasTable(ctx, db, t.table)
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		if _, err := db.ExecContext(ctx, t.stmt); err != nil {
			return err
		}
	}

	if ok, err := hasTable(ctx, db, "system_settings"); err != nil {
		return err
	} else if ok {
		if err := touchSchedule(ctx, db); err != nil {
			return err
		}
	}

	if ok, err := hasTable(ctx, db, "api_keys"); err != nil || !ok {
		return err
	}
	if _, err := os.Stat(livePath); errors.Is(err, fs.ErrNotExist) {
		return nil // fresh install: nothing to carry over
	}
	if err := carryRevocations(ctx, db, livePath); err != nil {
		slog.Warn("restore: couldn't read API key revocations from the replaced database; check Admin → API Access", "err", err)
	}
	return nil
}

func hasTable(ctx context.Context, db *sql.DB, name string) (bool, error) {
	var n int
	err := db.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = ?", name).Scan(&n)
	return n > 0, err
}

// scheduleKey is the system_settings key of the backup schedule.
const scheduleKey = "backup_schedule"

func touchSchedule(ctx context.Context, db *sql.DB) error {
	var raw string
	err := db.QueryRowContext(ctx, "SELECT value FROM system_settings WHERE key = ?", scheduleKey).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	var m map[string]any
	if json.Unmarshal([]byte(raw), &m) != nil || m == nil {
		return nil // the app falls back to defaults (schedule off)
	}
	m["saved_at"] = time.Now().Unix()
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, "UPDATE system_settings SET value = ? WHERE key = ?", string(b), scheduleKey)
	return err
}

func carryRevocations(ctx context.Context, db *sql.DB, livePath string) error {
	if _, err := db.ExecContext(ctx, "ATTACH DATABASE ? AS live", livePath); err != nil {
		return err
	}
	defer func() { _, _ = db.ExecContext(ctx, "DETACH DATABASE live") }()
	_, err := db.ExecContext(ctx, `
		UPDATE api_keys SET revoked_at = (SELECT l.revoked_at FROM live.api_keys l WHERE l.key_hash = api_keys.key_hash)
		WHERE revoked_at IS NULL
		  AND EXISTS (SELECT 1 FROM live.api_keys l WHERE l.key_hash = api_keys.key_hash AND l.revoked_at IS NOT NULL)`)
	return err
}

// keepOnlyLiveCredentials drops restored push subscriptions that the replaced
// database no longer has. If that database can't be read (or there is none),
// all of them are dropped: each browser turns notifications on again.
func keepOnlyLiveCredentials(ctx context.Context, db *sql.DB, livePath string) error {
	ok, err := hasTable(ctx, db, "push_subscriptions")
	if err != nil || !ok {
		return err
	}
	if _, err := db.ExecContext(ctx, "UPDATE push_subscriptions SET session_hash = NULL, device_id = NULL"); err != nil {
		return err
	}
	if _, err := os.Stat(livePath); err == nil {
		if err = keepMatching(ctx, db, livePath, `
			DELETE FROM push_subscriptions WHERE NOT EXISTS (SELECT 1 FROM live.push_subscriptions l
			  WHERE l.endpoint = push_subscriptions.endpoint AND l.user_id = push_subscriptions.user_id)`); err == nil {
			return nil
		} else {
			slog.Warn("restore: couldn't read notification settings from the replaced database; they were removed", "err", err)
		}
	}
	_, err = db.ExecContext(ctx, "DELETE FROM push_subscriptions")
	return err
}

// keepMatching runs stmts with the database at livePath attached as "live".
func keepMatching(ctx context.Context, db *sql.DB, livePath string, stmts ...string) error {
	if _, err := db.ExecContext(ctx, "ATTACH DATABASE ? AS live", livePath); err != nil {
		return err
	}
	defer func() { _, _ = db.ExecContext(ctx, "DETACH DATABASE live") }()
	for _, q := range stmts {
		if _, err := db.ExecContext(ctx, q); err != nil {
			return err
		}
	}
	return nil
}

// keepOnlyLivePasskeys drops restored passkeys the replaced database no
// longer has, so a removed one can't come back. Survivors take the newer
// record (their signature counter only moves forward). Without a readable
// database to check against they are all dropped; the password still works.
func keepOnlyLivePasskeys(ctx context.Context, db *sql.DB, livePath string) error {
	ok, err := hasTable(ctx, db, "passkeys")
	if err != nil || !ok {
		return err
	}
	if _, err := os.Stat(livePath); err == nil {
		const same = "l.credential_id = passkeys.credential_id AND l.user_id = passkeys.user_id"
		err = keepMatching(ctx, db, livePath,
			"DELETE FROM passkeys WHERE NOT EXISTS (SELECT 1 FROM live.passkeys l WHERE "+same+")",
			"UPDATE passkeys SET (data, name, last_used_at) = (SELECT l.data, l.name, l.last_used_at FROM live.passkeys l WHERE "+same+")")
		if err == nil {
			return nil
		}
		slog.Warn("restore: couldn't read passkeys from the replaced database; they were removed", "err", err)
	}
	_, err = db.ExecContext(ctx, "DELETE FROM passkeys")
	return err
}
