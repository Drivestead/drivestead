// Package backup creates and restores full backups: a gzip'd tar holding a
// consistent SQLite snapshot (VACUUM INTO, safe while the app is running),
// the uploads folder and the secret key file.
package backup

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	_ "modernc.org/sqlite" // driver for validating restored databases

	"github.com/Drivestead/drivestead/internal/brand"
)

// Layout inside the archive.
const (
	manifestName = "manifest.json"
	dbName       = "vet.db"
	keyName      = "secret.key"
	uploadsDir   = "uploads"
	format       = 1
)

// Staging paths inside the data dir.
const (
	StagingDir  = "restore-staging"
	PendingFile = "restore-pending"
)

// Manifest describes an archive.
type Manifest struct {
	Format     int    `json:"format"`
	App        string `json:"app"`
	AppVersion string `json:"app_version"`
	CreatedAt  string `json:"created_at"`
	Files      int    `json:"files"`
}

// MaxRestoreBytes bounds the uncompressed size accepted on restore.
const MaxRestoreBytes = 20 << 30

var uploadPathRe = regexp.MustCompile(`^uploads/[0-9a-f]{2}/[0-9a-f]{32}(\.thumb\.jpg)?$`)

// Write streams a backup to w. db must be a writable connection pool.
func Write(ctx context.Context, db *sql.DB, dataDir, appVersion string, w io.Writer) error {
	tmpDir := filepath.Join(dataDir, "tmp")
	if err := os.MkdirAll(tmpDir, 0o700); err != nil {
		return err
	}
	snap := filepath.Join(tmpDir, fmt.Sprintf("snapshot-%d.db", time.Now().UnixNano()))
	defer os.Remove(snap)
	// VACUUM INTO produces a consistent, compacted copy without blocking readers.
	if _, err := db.ExecContext(ctx, "VACUUM INTO ?", snap); err != nil {
		return fmt.Errorf("snapshot database: %w", err)
	}

	gz := gzip.NewWriter(w)
	tw := tar.NewWriter(gz)
	files := 0
	addFile := func(name, path string) error {
		f, err := os.Open(path) // #nosec G304 -- path comes from operator config or is validated/constructed server-side
		if err != nil {
			return err
		}
		defer f.Close()
		st, err := f.Stat()
		if err != nil {
			return err
		}
		hdr := &tar.Header{Name: name, Mode: 0o600, Size: st.Size(), ModTime: st.ModTime(), Typeflag: tar.TypeReg}
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		_, err = io.Copy(tw, f)
		files++
		return err
	}
	if err := addFile(dbName, snap); err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(dataDir, keyName)); err == nil {
		if err := addFile(keyName, filepath.Join(dataDir, keyName)); err != nil {
			return err
		}
	}
	up := filepath.Join(dataDir, uploadsDir)
	err := filepath.WalkDir(up, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		if d.IsDir() || !d.Type().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(dataDir, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if !uploadPathRe.MatchString(rel) {
			return nil // skip temp files and anything unexpected
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		return addFile(rel, path)
	})
	if err != nil {
		return err
	}
	m, _ := json.MarshalIndent(Manifest{Format: format, App: "vet", AppVersion: appVersion,
		CreatedAt: time.Now().UTC().Format(time.RFC3339), Files: files}, "", "  ")
	if err := tw.WriteHeader(&tar.Header{Name: manifestName, Mode: 0o600, Size: int64(len(m)), ModTime: time.Now(), Typeflag: tar.TypeReg}); err != nil {
		return err
	}
	if _, err := tw.Write(m); err != nil {
		return err
	}
	if err := tw.Close(); err != nil {
		return err
	}
	return gz.Close()
}

// Stage validates an archive and extracts it into <data>/restore-staging,
// then writes the pending marker. Nothing live is touched; Apply does the
// swap at the next start, before the database is opened.
func Stage(ctx context.Context, r io.Reader, dataDir string) (*Manifest, error) {
	staging := filepath.Join(dataDir, StagingDir)
	if err := os.RemoveAll(staging); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(staging, 0o700); err != nil {
		return nil, err
	}
	ok := false
	defer func() {
		if !ok {
			os.RemoveAll(staging)
		}
	}()

	gz, err := gzip.NewReader(r)
	if err != nil {
		return nil, errors.New("not a gzip archive")
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	var total int64
	var man *Manifest
	haveDB := false
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("read archive: %w", err)
		}
		if hdr.Typeflag != tar.TypeReg {
			return nil, fmt.Errorf("unexpected entry type in archive: %q", hdr.Name)
		}
		// Allow-list of names: rules out path traversal, absolute paths,
		// symlinks and anything else unexpected.
		name := hdr.Name
		if name != manifestName && name != dbName && name != keyName && !uploadPathRe.MatchString(name) {
			return nil, fmt.Errorf("unexpected file in archive: %q", name)
		}
		total += hdr.Size
		if hdr.Size < 0 || total > MaxRestoreBytes {
			return nil, errors.New("archive is too large")
		}
		if name == manifestName {
			b, err := io.ReadAll(io.LimitReader(tr, 64<<10))
			if err != nil {
				return nil, err
			}
			man = &Manifest{}
			if err := json.Unmarshal(b, man); err != nil || man.App != "vet" {
				return nil, errors.New("archive is not a " + brand.Name + " backup")
			}
			if man.Format > format {
				return nil, errors.New("backup was made by a newer version; upgrade first")
			}
			continue
		}
		dst := filepath.Join(staging, filepath.FromSlash(name))
		if !strings.HasPrefix(dst, staging+string(os.PathSeparator)) {
			return nil, errors.New("invalid path in archive")
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
			return nil, err
		}
		f, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) // #nosec G304 -- path comes from operator config or is validated/constructed server-side
		if err != nil {
			return nil, err
		}
		n, err := io.Copy(f, io.LimitReader(tr, hdr.Size))
		cerr := f.Close()
		if err != nil || cerr != nil || n != hdr.Size {
			return nil, errors.New("archive is truncated")
		}
		if name == dbName {
			haveDB = true
		}
	}
	// Drain to the end so a damaged gzip trailer (CRC/size) is detected.
	if err := drain(gz); err != nil {
		return nil, fmt.Errorf("read archive: %w", err)
	}
	if man == nil || !haveDB {
		return nil, errors.New("archive is missing the manifest or database")
	}
	if err := checkDB(ctx, filepath.Join(staging, dbName)); err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(dataDir, PendingFile), []byte(man.CreatedAt+"\n"), 0o600); err != nil {
		return nil, err
	}
	ok = true
	return man, nil
}

// drain reads what follows the tar archive (normally a little padding) so
// the gzip trailer is checked, refusing absurd amounts of trailing data.
func drain(r io.Reader) error {
	_, err := io.CopyN(io.Discard, r, 1<<20)
	switch {
	case errors.Is(err, io.EOF):
		return nil
	case err != nil:
		return err
	}
	return errors.New("unexpected data after the end of the archive")
}

// Unstage cancels a staged restore (removes the marker and staging folder).
func Unstage(dataDir string) error {
	if err := os.Remove(filepath.Join(dataDir, PendingFile)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return os.RemoveAll(filepath.Join(dataDir, StagingDir))
}

func checkDB(ctx context.Context, path string) error {
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro")
	if err != nil {
		return err
	}
	defer db.Close()
	var res string
	if err := db.QueryRowContext(ctx, "PRAGMA integrity_check").Scan(&res); err != nil || res != "ok" {
		return errors.New("database in archive failed the integrity check")
	}
	var n int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM users").Scan(&n); err != nil {
		return errors.New("database in archive is not a " + brand.Name + " database")
	}
	return nil
}

// Apply swaps a staged restore into place. Call before opening the DB.
// The previous data is moved to <data>/pre-restore-<timestamp>/ so the
// restore can be undone by hand. Returns true if a restore was applied.
func Apply(dataDir string) (bool, error) {
	marker := filepath.Join(dataDir, PendingFile)
	if _, err := os.Stat(marker); errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	staging := filepath.Join(dataDir, StagingDir)
	if _, err := os.Stat(filepath.Join(staging, dbName)); err != nil {
		os.Remove(marker)
		return false, errors.New("restore marker present but staging is incomplete; ignoring")
	}
	// Fails closed: if the staged database can't be cleaned, keep the live one.
	if err := prepareRestored(context.Background(), filepath.Join(staging, dbName), filepath.Join(dataDir, dbName)); err != nil {
		os.Remove(marker)
		return false, fmt.Errorf("prepare restored database: %w", err)
	}
	old := filepath.Join(dataDir, "pre-restore-"+time.Now().UTC().Format("20060102-150405"))
	if err := os.MkdirAll(old, 0o700); err != nil {
		return false, err
	}
	for _, n := range []string{dbName, dbName + "-wal", dbName + "-shm", keyName, uploadsDir} {
		src := filepath.Join(dataDir, n)
		if _, err := os.Stat(src); err == nil {
			if err := os.Rename(src, filepath.Join(old, n)); err != nil {
				return false, err
			}
		}
	}
	for _, n := range []string{dbName, keyName, uploadsDir} {
		src := filepath.Join(staging, n)
		if _, err := os.Stat(src); err == nil {
			if err := os.Rename(src, filepath.Join(dataDir, n)); err != nil {
				return false, err
			}
		}
	}
	os.RemoveAll(staging)
	return true, os.Remove(marker)
}
