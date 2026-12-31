// Package db opens the SQLite database and runs embedded migrations.
package db

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/url"
	"time"

	"github.com/pressly/goose/v3"
	_ "modernc.org/sqlite" // pure-Go SQLite driver, registers "sqlite"

	"github.com/Drivestead/drivestead/internal/db/store"
)

//go:embed migrations/*.sql
var migrationsFS embed.FS

// DB bundles a read pool and a single-connection write pool.
//
// SQLite allows one writer at a time. Funnelling every write through one
// connection (with BEGIN IMMEDIATE for transactions) means writers queue in
// Go instead of failing with SQLITE_BUSY, while WAL mode lets the read pool
// keep serving concurrently.
type DB struct {
	Read  *sql.DB
	Write *sql.DB
	R     *store.Queries // queries on the read pool
	W     *store.Queries // queries on the write pool
}

func dsn(path string, readOnly bool) string {
	q := url.Values{}
	for _, p := range []string{
		"journal_mode(WAL)",
		"foreign_keys(1)",
		"synchronous(NORMAL)",
		"busy_timeout(5000)",
		"temp_store(MEMORY)",
	} {
		q.Add("_pragma", p)
	}
	if readOnly {
		q.Add("_pragma", "query_only(1)")
	} else {
		q.Set("_txlock", "immediate")
	}
	return "file:" + (&url.URL{Path: path}).EscapedPath() + "?" + q.Encode()
}

// Open opens both pools. It does not run migrations.
func Open(ctx context.Context, path string) (*DB, error) {
	w, err := sql.Open("sqlite", dsn(path, false))
	if err != nil {
		return nil, err
	}
	w.SetMaxOpenConns(1)
	w.SetMaxIdleConns(1)
	w.SetConnMaxLifetime(0)
	if err := w.PingContext(ctx); err != nil {
		w.Close()
		return nil, fmt.Errorf("open database %s: %w", path, err)
	}

	r, err := sql.Open("sqlite", dsn(path, true))
	if err != nil {
		w.Close()
		return nil, err
	}
	r.SetMaxOpenConns(8)
	r.SetMaxIdleConns(8)
	r.SetConnMaxIdleTime(5 * time.Minute)
	if err := r.PingContext(ctx); err != nil {
		w.Close()
		r.Close()
		return nil, err
	}
	return &DB{Read: r, Write: w, R: store.New(r), W: store.New(w)}, nil
}

// Close closes both pools.
func (d *DB) Close() error {
	return errors.Join(d.Read.Close(), d.Write.Close())
}

// Tx runs fn in a write transaction (BEGIN IMMEDIATE). The transaction is
// committed if fn returns nil and rolled back otherwise.
func (d *DB) Tx(ctx context.Context, fn func(q *store.Queries) error) error {
	tx, err := d.Write.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := fn(store.New(tx)); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

func provider(d *sql.DB) (*goose.Provider, error) {
	sub, err := fs.Sub(migrationsFS, "migrations")
	if err != nil {
		return nil, err
	}
	// Out-of-order is allowed because features claim migration numbers ahead
	// of time and can ship in any order. Every migration is add-only and
	// independent; one must never depend on a higher-numbered one.
	return goose.NewProvider(goose.DialectSQLite3, d, sub,
		goose.WithDisableGlobalRegistry(true), goose.WithAllowOutofOrder(true))
}

// Migrate applies all pending migrations.
func (d *DB) Migrate(ctx context.Context, log *slog.Logger) error {
	p, err := provider(d.Write)
	if err != nil {
		return err
	}
	results, err := p.Up(ctx)
	for _, r := range results {
		log.Info("migration applied", "version", r.Source.Version, "file", r.Source.Path, "duration", r.Duration)
	}
	if err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	v, err := p.GetDBVersion(ctx)
	if err != nil {
		return err
	}
	log.Info("database schema up to date", "version", v)
	return nil
}

// MigrationsCurrent reports whether every embedded migration is applied.
func (d *DB) MigrationsCurrent(ctx context.Context) (bool, error) {
	pending, _, err := d.pending(ctx)
	return err == nil && len(pending) == 0, err
}

// UpgradePending lists the migrations a database made by an earlier version
// still needs. A new, empty database needs all of them, but has nothing to
// upgrade, so it returns none.
func (d *DB) UpgradePending(ctx context.Context) ([]int64, error) {
	var n int
	if err := d.Read.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'goose_db_version'`).Scan(&n); err != nil || n == 0 {
		return nil, err
	}
	pending, used, err := d.pending(ctx)
	if err != nil || !used {
		return nil, err
	}
	return pending, nil
}

// pending compares each embedded migration with the version table, since they
// may be applied out of order. used is false when none is applied. It reads
// the table directly, so that it works on the read-only pool.
func (d *DB) pending(ctx context.Context) (list []int64, used bool, err error) {
	p, err := provider(d.Read)
	if err != nil {
		return nil, false, err
	}
	rows, err := d.Read.QueryContext(ctx, `SELECT DISTINCT version_id FROM goose_db_version WHERE is_applied = 1 AND version_id > 0`)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	applied := map[int64]bool{}
	for rows.Next() {
		var v int64
		if err := rows.Scan(&v); err != nil {
			return nil, false, err
		}
		applied[v] = true
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	for _, s := range p.ListSources() {
		if !applied[s.Version] {
			list = append(list, s.Version)
		}
	}
	return list, len(applied) > 0, nil
}

// Now returns the current Unix time in seconds; a var so tests can pin it.
var Now = func() int64 { return time.Now().Unix() }

// Info describes the database for the admin System page.
type Info struct {
	SQLiteVersion string
	SchemaVersion int64 // highest applied migration
}

// Info reads the SQLite and schema versions from the read pool.
func (d *DB) Info(ctx context.Context) (Info, error) {
	var i Info
	err := d.Read.QueryRowContext(ctx,
		`SELECT sqlite_version(), COALESCE(MAX(version_id), 0) FROM goose_db_version WHERE is_applied = 1`,
	).Scan(&i.SQLiteVersion, &i.SchemaVersion)
	return i, err
}

// CheckIntegrity runs SQLite's integrity and foreign-key checks and returns
// up to limit problems; none means the database is sound. It reads the whole
// database, so callers should not run it routinely.
func (d *DB) CheckIntegrity(ctx context.Context, limit int) ([]string, error) {
	var problems []string
	rows, err := d.Read.QueryContext(ctx, fmt.Sprintf("PRAGMA integrity_check(%d)", limit))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			return nil, err
		}
		if line != "ok" {
			problems = append(problems, line)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	fk, err := d.Read.QueryContext(ctx, "PRAGMA foreign_key_check")
	if err != nil {
		return nil, err
	}
	defer fk.Close()
	for fk.Next() && len(problems) < limit {
		var table, parent string
		var rowid sql.NullInt64
		var fkid int64
		if err := fk.Scan(&table, &rowid, &parent, &fkid); err != nil {
			return nil, err
		}
		problems = append(problems, fmt.Sprintf("row %d in %s refers to a missing row in %s", rowid.Int64, table, parent))
	}
	return problems, fk.Err()
}
