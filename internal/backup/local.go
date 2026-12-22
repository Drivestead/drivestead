package backup

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Kind says why a local backup was made. Rotation only ever removes
// scheduled backups (and pre-upgrade ones, when a limit is set).
type Kind string

const (
	KindScheduled  Kind = "scheduled"
	KindManual     Kind = "manual"
	KindPreUpgrade Kind = "pre-upgrade"
)

// ValidKind reports whether k is a known kind.
func ValidKind(k Kind) bool {
	return k == KindScheduled || k == KindManual || k == KindPreUpgrade
}

// Entry describes one local backup file.
type Entry struct {
	Name       string    `json:"name"`
	Kind       Kind      `json:"kind"`
	CreatedAt  time.Time `json:"created_at"`
	Size       int64     `json:"size"`
	SHA256     string    `json:"sha256,omitempty"`
	Verified   bool      `json:"verified"`
	Encrypted  bool      `json:"encrypted"`
	AppVersion string    `json:"app_version,omitempty"`
	Files      int       `json:"files,omitempty"`
}

// sidecar is the small JSON file written next to each verified archive.
type sidecar struct {
	Format     int       `json:"format"`
	Kind       Kind      `json:"kind"`
	CreatedAt  time.Time `json:"created_at"`
	Size       int64     `json:"size"`
	SHA256     string    `json:"sha256"`
	Encrypted  bool      `json:"encrypted"`
	Verified   bool      `json:"verified"`
	AppVersion string    `json:"app_version"`
	Files      int       `json:"files"`
}

var (
	// ErrBusy means another backup or rotation holds the lock.
	ErrBusy = errors.New("another backup is running; try again in a moment")
	// ErrNotFound means no backup with that name exists.
	ErrNotFound = errors.New("backup not found")
	// ErrLowDisk means the free-space check failed.
	ErrLowDisk = errors.New("not enough free disk space for a backup")
	// ErrChecksum means a file no longer matches the checksum recorded
	// when it was made.
	ErrChecksum = errors.New("backup file doesn't match its recorded checksum; it may be damaged")
)

// Names are generated server-side ("vet-backup-" ones predate the rename); anything else in the folder is ignored
// and can never be read, restored or deleted through the app.
var (
	nameRe   = regexp.MustCompile(`^(?:drivestead|vet)-backup-(\d{8}-\d{6})-(scheduled|manual|pre-upgrade)-[0-9a-f]{6}\.tar\.gz(\.age)?$`)
	legacyRe = regexp.MustCompile(`^(?:drivestead|vet)-backup-(\d{8}-\d{6})\.tar\.gz$`) // made by `vet backup` before scheduling existed
)

const (
	tsLayout   = "20060102-150405"
	sidecarExt = ".json"
	tmpPrefix  = ".drivestead-backup-"
	lockName   = ".lock"
)

// ValidName reports whether name is a backup file name the app manages.
func ValidName(name string) bool { return nameRe.MatchString(name) || legacyRe.MatchString(name) }

// Local manages the backup folder.
type Local struct {
	Dir     string // where archives live (e.g. /backups)
	DataDir string // live data dir (database, uploads, key)
	TmpDir  string // scratch space for snapshots and verification
	// Reserve is the free space (bytes) a backup must leave on the backup
	// volume.
	Reserve uint64
}

// DefaultReserve keeps 500 MiB free on the backup volume.
const DefaultReserve = 500 << 20

// Prepare creates the folder (0700) if needed and tightens its mode.
func (l *Local) Prepare() error {
	if err := os.MkdirAll(l.Dir, 0o700); err != nil {
		return err
	}
	return os.Chmod(l.Dir, 0o700) // #nosec G302 -- directory needs the x bit
}

// Writable reports whether the folder can be written.
func (l *Local) Writable() error {
	if err := l.Prepare(); err != nil {
		return err
	}
	f, err := os.CreateTemp(l.Dir, tmpPrefix+"probe-")
	if err != nil {
		return err
	}
	name := f.Name()
	f.Close()
	return os.Remove(name)
}

// FreeBytes reports free space on the backup volume.
func (l *Local) FreeBytes() (uint64, error) { return freeBytes(l.Dir) }

// List returns the backups in the folder, newest first.
func (l *Local) List() ([]Entry, error) {
	des, err := os.ReadDir(l.Dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Entry
	for _, de := range des {
		name := de.Name()
		if !ValidName(name) || !de.Type().IsRegular() {
			continue
		}
		e, err := l.entry(name)
		if err != nil {
			continue
		}
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].Name > out[j].Name
		}
		return out[i].CreatedAt.After(out[j].CreatedAt)
	})
	return out, nil
}

// entry builds an Entry from the file and its sidecar. A file whose size
// differs from the sidecar's is reported as unverified.
func (l *Local) entry(name string) (Entry, error) {
	st, err := os.Lstat(filepath.Join(l.Dir, name))
	if err != nil {
		return Entry{}, err
	}
	if !st.Mode().IsRegular() {
		return Entry{}, ErrNotFound
	}
	e := Entry{Name: name, Size: st.Size(), Kind: KindManual, Encrypted: strings.HasSuffix(name, ".age")}
	if m := nameRe.FindStringSubmatch(name); m != nil {
		e.CreatedAt, _ = time.ParseInLocation(tsLayout, m[1], time.UTC)
		e.Kind = Kind(m[2])
	} else if m := legacyRe.FindStringSubmatch(name); m != nil {
		e.CreatedAt, _ = time.ParseInLocation(tsLayout, m[1], time.UTC)
	}
	if sc, err := l.readSidecar(name); err == nil {
		e.SHA256, e.AppVersion, e.Files = sc.SHA256, sc.AppVersion, sc.Files
		e.Verified = sc.Verified && sc.Size == st.Size() && sc.Kind == e.Kind
		if !sc.CreatedAt.IsZero() {
			e.CreatedAt = sc.CreatedAt
		}
	}
	return e, nil
}

func (l *Local) readSidecar(name string) (sidecar, error) {
	var sc sidecar
	f, err := os.Open(filepath.Join(l.Dir, name+sidecarExt)) // #nosec G304 -- name passed ValidName
	if err != nil {
		return sc, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 8<<10))
	if err != nil {
		return sc, err
	}
	return sc, json.Unmarshal(b, &sc)
}

// Get returns one entry by name.
func (l *Local) Get(name string) (Entry, error) {
	if !ValidName(name) {
		return Entry{}, ErrNotFound
	}
	e, err := l.entry(name)
	if errors.Is(err, fs.ErrNotExist) {
		return Entry{}, ErrNotFound
	}
	return e, err
}

// Open opens a backup for reading. The caller closes it.
func (l *Local) Open(name string) (*os.File, Entry, error) {
	e, err := l.Get(name)
	if err != nil {
		return nil, Entry{}, err
	}
	f, err := os.Open(filepath.Join(l.Dir, name)) // #nosec G304 -- name passed ValidName
	if err != nil {
		return nil, Entry{}, err
	}
	return f, e, nil
}

// Delete removes a backup and its sidecar.
func (l *Local) Delete(name string) error {
	if _, err := l.Get(name); err != nil {
		return err
	}
	unlock, err := lockFile(filepath.Join(l.Dir, lockName))
	if err != nil {
		return err
	}
	defer unlock()
	return l.remove(name)
}

func (l *Local) remove(name string) error {
	if err := os.Remove(filepath.Join(l.Dir, name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := os.Remove(filepath.Join(l.Dir, name+sidecarExt)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return syncDir(l.Dir)
}

// Rotate deletes what the policy selects and returns what it deleted.
func (l *Local) Rotate(p Policy) ([]Entry, error) {
	unlock, err := lockFile(filepath.Join(l.Dir, lockName))
	if err != nil {
		return nil, err
	}
	defer unlock()
	entries, err := l.List()
	if err != nil {
		return nil, err
	}
	var deleted []Entry
	for _, e := range SelectForDeletion(entries, p) {
		if err := l.remove(e.Name); err != nil {
			return deleted, err
		}
		deleted = append(deleted, e)
	}
	return deleted, nil
}

// SpaceNeeded estimates the space a new backup needs on the backup volume:
// 1.5x the newest backup, or 1.5x the live data size when there is none.
func (l *Local) SpaceNeeded() uint64 {
	var base int64
	if entries, err := l.List(); err == nil && len(entries) > 0 {
		base = entries[0].Size
	} else {
		base = l.liveSize()
	}
	return uint64(base)*3/2 + l.Reserve // #nosec G115 -- sizes are non-negative
}

func (l *Local) liveSize() int64 {
	var n int64
	if st, err := os.Stat(filepath.Join(l.DataDir, dbName)); err == nil {
		n += st.Size()
	}
	_ = filepath.WalkDir(filepath.Join(l.DataDir, uploadsDir), func(_ string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			if info, err := d.Info(); err == nil {
				n += info.Size()
			}
		}
		return nil
	})
	return n
}

// CheckSpace returns ErrLowDisk (wrapped with the numbers) if the backup
// volume doesn't have SpaceNeeded free, or the data volume can't hold the
// temporary database snapshot.
func (l *Local) CheckSpace() error {
	need := l.SpaceNeeded()
	free, err := freeBytes(l.Dir)
	if err != nil {
		return nil // unknown platform: don't block backups
	}
	if free < need {
		return fmt.Errorf("%w: %s free in the backup folder, about %s needed", ErrLowDisk, HumanBytes(free), HumanBytes(need))
	}
	if st, err := os.Stat(filepath.Join(l.DataDir, dbName)); err == nil {
		if dfree, err := freeBytes(l.TmpDir); err == nil {
			dneed := uint64(st.Size())*11/10 + 32<<20 // #nosec G115
			if dfree < dneed {
				return fmt.Errorf("%w: %s free on the data volume, about %s needed for the database snapshot", ErrLowDisk, HumanBytes(dfree), HumanBytes(dneed))
			}
		}
	}
	return nil
}

// Create makes a new backup in the folder: snapshot, write to a hidden
// temp file (0600), fsync, read it back and verify it fully, record its
// SHA-256 in a sidecar, then atomically rename it into place. A non-empty
// passphrase encrypts it with age.
func (l *Local) Create(ctx context.Context, db *sql.DB, appVersion string, kind Kind, passphrase string) (Entry, error) {
	if !ValidKind(kind) {
		return Entry{}, fmt.Errorf("unknown backup kind %q", kind)
	}
	if err := l.Prepare(); err != nil {
		return Entry{}, err
	}
	unlock, err := lockFile(filepath.Join(l.Dir, lockName))
	if err != nil {
		return Entry{}, err
	}
	defer unlock()
	l.cleanStaleTmp(time.Hour)
	if err := l.CheckSpace(); err != nil {
		return Entry{}, err
	}

	now := time.Now().UTC()
	var rnd [3]byte
	_, _ = rand.Read(rnd[:])
	name := fmt.Sprintf("drivestead-backup-%s-%s-%s.tar.gz", now.Format(tsLayout), kind, hex.EncodeToString(rnd[:]))
	if passphrase != "" {
		name += ".age"
	}
	final := filepath.Join(l.Dir, name)
	tmp := filepath.Join(l.Dir, tmpPrefix+name+".tmp")
	ok := false
	defer func() {
		if !ok {
			os.Remove(tmp)
		}
	}()

	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) // #nosec G304 -- generated name
	if err != nil {
		return Entry{}, err
	}
	h := sha256.New()
	var w io.Writer = io.MultiWriter(f, h)
	var enc io.WriteCloser
	if passphrase != "" {
		if enc, err = Encrypt(w, passphrase); err != nil {
			f.Close()
			return Entry{}, err
		}
		w = enc
	}
	err = Write(ctx, db, l.DataDir, appVersion, w)
	if err == nil && enc != nil {
		err = enc.Close()
	}
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return Entry{}, fmt.Errorf("write backup: %w", err)
	}
	sum := hex.EncodeToString(h.Sum(nil))

	// Read back what is on disk and verify it end to end.
	man, size, err := l.verifyFile(ctx, tmp, sum, passphrase)
	if err != nil {
		return Entry{}, fmt.Errorf("verify backup: %w", err)
	}

	sc := sidecar{Format: 1, Kind: kind, CreatedAt: now, Size: size, SHA256: sum, Encrypted: passphrase != "",
		Verified: true, AppVersion: appVersion, Files: man.Files}
	if err := writeFileAtomic(filepath.Join(l.Dir, name+sidecarExt), sc); err != nil {
		return Entry{}, err
	}
	if err := os.Rename(tmp, final); err != nil {
		os.Remove(filepath.Join(l.Dir, name+sidecarExt))
		return Entry{}, err
	}
	ok = true
	if err := syncDir(l.Dir); err != nil {
		return Entry{}, err
	}
	return Entry{Name: name, Kind: kind, CreatedAt: now, Size: size, SHA256: sum, Verified: true,
		Encrypted: passphrase != "", AppVersion: appVersion, Files: man.Files}, nil
}

// verifyFile re-reads path, checks its SHA-256 against want (if set),
// decrypts it if needed and runs Verify on the archive.
func (l *Local) verifyFile(ctx context.Context, path, want string, passphrases ...string) (*Manifest, int64, error) {
	f, err := os.Open(path) // #nosec G304 -- generated or validated name
	if err != nil {
		return nil, 0, err
	}
	defer f.Close()
	h := sha256.New()
	cr := &countingReader{r: io.TeeReader(f, h)}
	plain, _, err := MaybeDecrypt(cr, passphrases...)
	if err != nil {
		return nil, 0, err
	}
	man, err := Verify(ctx, plain, l.TmpDir)
	if err != nil {
		return nil, 0, err
	}
	if _, err := io.Copy(io.Discard, cr); err != nil {
		return nil, 0, err
	}
	if want != "" && hex.EncodeToString(h.Sum(nil)) != want {
		return nil, 0, ErrChecksum
	}
	return man, cr.n, nil
}

// VerifyExisting re-checks a stored backup (checksum and full archive check).
func (l *Local) VerifyExisting(ctx context.Context, name string, passphrases ...string) (*Manifest, error) {
	e, err := l.Get(name)
	if err != nil {
		return nil, err
	}
	man, _, err := l.verifyFile(ctx, filepath.Join(l.Dir, name), e.SHA256, passphrases...)
	return man, err
}

// cleanStaleTmp removes temp files left by interrupted runs. Call with the
// lock held.
func (l *Local) cleanStaleTmp(olderThan time.Duration) {
	des, err := os.ReadDir(l.Dir)
	if err != nil {
		return
	}
	for _, de := range des {
		n := de.Name()
		if !(strings.HasPrefix(n, tmpPrefix) || strings.HasPrefix(n, ".vet-backup-")) || !de.Type().IsRegular() {
			continue
		}
		if info, err := de.Info(); err == nil && time.Since(info.ModTime()) > olderThan {
			_ = os.Remove(filepath.Join(l.Dir, n))
		}
	}
}

type countingReader struct {
	r io.Reader
	n int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

// HashingReader wraps r and records the SHA-256 of everything read.
type HashingReader struct {
	r io.Reader
	h interface {
		io.Writer
		Sum([]byte) []byte
	}
}

// NewHashingReader returns a HashingReader over r.
func NewHashingReader(r io.Reader) *HashingReader {
	h := sha256.New()
	return &HashingReader{r: io.TeeReader(r, h), h: h}
}

func (hr *HashingReader) Read(p []byte) (int, error) { return hr.r.Read(p) }

// Finish drains the rest of the input and returns the hex digest.
func (hr *HashingReader) Finish() (string, error) {
	if _, err := io.Copy(io.Discard, hr.r); err != nil {
		return "", err
	}
	return hex.EncodeToString(hr.h.Sum(nil)), nil
}

func writeFileAtomic(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp := filepath.Join(filepath.Dir(path), tmpPrefix+filepath.Base(path)+".tmp")
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600) // #nosec G304 -- generated name
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, path)
}

func syncDir(dir string) error {
	d, err := os.Open(dir) // #nosec G304 -- operator-configured dir
	if err != nil {
		return err
	}
	defer d.Close()
	_ = d.Sync() // best effort: some filesystems don't support fsync on directories
	return nil
}

// HumanBytes formats a byte count for messages.
func HumanBytes(n uint64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := uint64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}

// FreeSpace reports the space available to the app on the volume holding dir.
func FreeSpace(dir string) (uint64, error) { return freeBytes(dir) }
