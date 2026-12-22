package backup

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/Drivestead/drivestead/internal/brand"
)

// Verify reads a whole (unencrypted) archive and checks it the same way a
// restore would, without touching live data: only allow-listed names, a
// valid manifest whose file count matches, no truncation, and a database
// that passes PRAGMA integrity_check and looks like a Drivestead database.
// The database is extracted into a private scratch folder under tmpDir and
// removed afterwards.
func Verify(ctx context.Context, r io.Reader, tmpDir string) (*Manifest, error) {
	if err := os.MkdirAll(tmpDir, 0o700); err != nil {
		return nil, err
	}
	scratch, err := os.MkdirTemp(tmpDir, "verify-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(scratch)

	gz, err := gzip.NewReader(r)
	if err != nil {
		return nil, errors.New("not a gzip archive")
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	var (
		total  int64
		man    *Manifest
		haveDB bool
		files  int
	)
	dbPath := filepath.Join(scratch, dbName)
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
		name := hdr.Name
		if name != manifestName && name != dbName && name != keyName && !uploadPathRe.MatchString(name) {
			return nil, fmt.Errorf("unexpected file in archive: %q", name)
		}
		total += hdr.Size
		if hdr.Size < 0 || total > MaxRestoreBytes {
			return nil, errors.New("archive is too large")
		}
		switch name {
		case manifestName:
			if man != nil {
				return nil, errors.New("archive has two manifests")
			}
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
		case dbName:
			if haveDB {
				return nil, errors.New("archive has two databases")
			}
			f, err := os.OpenFile(dbPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) // #nosec G304 -- fixed name in a private temp dir
			if err != nil {
				return nil, err
			}
			n, err := io.Copy(f, io.LimitReader(tr, hdr.Size))
			cerr := f.Close()
			if err != nil || cerr != nil || n != hdr.Size {
				return nil, errors.New("archive is truncated")
			}
			haveDB = true
		default:
			n, err := io.Copy(io.Discard, io.LimitReader(tr, hdr.Size))
			if err != nil || n != hdr.Size {
				return nil, errors.New("archive is truncated")
			}
		}
		files++
	}
	// Drain to the end so a damaged gzip trailer (CRC/size) is detected.
	if err := drain(gz); err != nil {
		return nil, fmt.Errorf("read archive: %w", err)
	}
	if man == nil || !haveDB {
		return nil, errors.New("archive is missing the manifest or database")
	}
	if man.Files != files {
		return nil, fmt.Errorf("archive lists %d files but holds %d", man.Files, files)
	}
	if err := checkDB(ctx, dbPath); err != nil {
		return nil, err
	}
	return man, nil
}
