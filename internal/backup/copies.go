package backup

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Cipher is an encrypted form of a local backup, ready to copy elsewhere.
type Cipher struct {
	Name   string // the local name, with .age
	File   *os.File
	Size   int64
	SHA256 string
	tmp    string
}

// Close releases the file and removes it if it was a temporary copy.
func (c *Cipher) Close() {
	c.File.Close()
	if c.tmp != "" {
		os.Remove(c.tmp)
	}
}

// ErrOtherPassphrase means an encrypted backup was made with a passphrase
// other than the current one.
var ErrOtherPassphrase = errors.New("this backup was encrypted with an earlier passphrase, so it isn't copied")

// EncryptedCopy returns the backup encrypted with passphrase, never plain.
// An encrypted backup is used as it is, after checking that the passphrase
// opens it. A plain one is encrypted into a temporary file, which is read
// back and verified like a new backup.
func (l *Local) EncryptedCopy(ctx context.Context, name, passphrase string) (*Cipher, error) {
	if passphrase == "" {
		return nil, ErrNeedPassphrase
	}
	e, err := l.Get(name)
	if err != nil {
		return nil, err
	}
	if !e.Verified {
		return nil, errors.New("only verified backups are copied")
	}
	src := filepath.Join(l.Dir, name)
	if e.Encrypted {
		if _, _, err := l.verifyFile(ctx, src, e.SHA256, passphrase); err != nil {
			if errors.Is(err, ErrWrongPassphrase) {
				return nil, ErrOtherPassphrase
			}
			return nil, err
		}
		f, err := os.Open(src) // #nosec G304 -- name passed ValidName
		if err != nil {
			return nil, err
		}
		return &Cipher{Name: name, File: f, Size: e.Size, SHA256: e.SHA256}, nil
	}

	free, ferr := freeBytes(l.Dir)
	if need := uint64(e.Size)*11/10 + l.Reserve; ferr == nil && free < need { // #nosec G115
		return nil, fmt.Errorf("%w: %s free, about %s needed to encrypt a copy", ErrLowDisk, HumanBytes(free), HumanBytes(need))
	}
	in, err := os.Open(src) // #nosec G304 -- name passed ValidName
	if err != nil {
		return nil, err
	}
	defer in.Close()
	out, err := os.CreateTemp(l.Dir, tmpPrefix+"copy-*.tmp")
	if err != nil {
		return nil, err
	}
	tmp := out.Name()
	ok := false
	defer func() {
		if !ok {
			os.Remove(tmp)
		}
	}()
	h := sha256.New()
	enc, err := Encrypt(io.MultiWriter(out, h), passphrase)
	if err == nil {
		src := NewHashingReader(in)
		if _, err = io.Copy(enc, src); err == nil {
			var got string
			// The source must still be the file that was verified.
			if got, err = src.Finish(); err == nil && got != e.SHA256 {
				err = ErrChecksum
			}
		}
		if cerr := enc.Close(); err == nil {
			err = cerr
		}
	}
	if err == nil {
		err = out.Sync()
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return nil, fmt.Errorf("encrypt copy: %w", err)
	}
	sum := hex.EncodeToString(h.Sum(nil))
	_, size, err := l.verifyFile(ctx, tmp, sum, passphrase)
	if err != nil {
		return nil, fmt.Errorf("verify encrypted copy: %w", err)
	}
	f, err := os.Open(tmp) // #nosec G304 -- created above
	if err != nil {
		return nil, err
	}
	ok = true
	return &Cipher{Name: name + ".age", File: f, Size: size, SHA256: sum, tmp: tmp}, nil
}

// NameInfo reads the kind and creation time from a backup file name.
func NameInfo(name string) (Kind, time.Time, bool) {
	m := nameRe.FindStringSubmatch(name)
	if m == nil {
		return "", time.Time{}, false
	}
	at, err := time.ParseInLocation(tsLayout, m[1], time.UTC)
	return Kind(m[2]), at, err == nil
}

// Import saves an encrypted backup fetched from elsewhere into the folder,
// after verifying it like a new one. size is the expected length and wantSHA
// the expected checksum ("" to skip). If a verified backup with this name is
// already there, r isn't read.
func (l *Local) Import(ctx context.Context, name string, r io.Reader, size int64, wantSHA string, passphrases ...string) (Entry, error) {
	kind, created, ok := NameInfo(name)
	if !ok || !strings.HasSuffix(name, ".age") {
		return Entry{}, ErrNotFound
	}
	if err := l.Prepare(); err != nil {
		return Entry{}, err
	}
	unlock, err := lockFile(filepath.Join(l.Dir, lockName))
	if err != nil {
		return Entry{}, err
	}
	defer unlock()
	if e, err := l.Get(name); err == nil {
		if e.Verified && (wantSHA == "" || e.SHA256 == wantSHA) {
			return e, nil
		}
		return Entry{}, errors.New("a different file with this name is already in the backup folder; delete it first")
	}
	if size < 0 || size > MaxRestoreBytes {
		return Entry{}, errors.New("the copy is too large")
	}
	free, ferr := freeBytes(l.Dir)
	if need := uint64(size) + l.Reserve; ferr == nil && free < need { // #nosec G115
		return Entry{}, fmt.Errorf("%w: %s free, about %s needed", ErrLowDisk, HumanBytes(free), HumanBytes(need))
	}
	f, err := os.CreateTemp(l.Dir, tmpPrefix+"fetch-*.tmp")
	if err != nil {
		return Entry{}, err
	}
	tmp := f.Name()
	done := false
	defer func() {
		if !done {
			os.Remove(tmp)
		}
	}()
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(r, size+1))
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return Entry{}, fmt.Errorf("download: %w", err)
	}
	sum := hex.EncodeToString(h.Sum(nil))
	if n != size || (wantSHA != "" && sum != wantSHA) {
		return Entry{}, ErrChecksum
	}
	man, _, err := l.verifyFile(ctx, tmp, sum, passphrases...)
	if err != nil {
		return Entry{}, err
	}
	sc := sidecar{Format: 1, Kind: kind, CreatedAt: created, Size: n, SHA256: sum, Encrypted: true,
		Verified: true, AppVersion: man.AppVersion, Files: man.Files}
	if err := writeFileAtomic(filepath.Join(l.Dir, name+sidecarExt), sc); err != nil {
		return Entry{}, err
	}
	if err := os.Rename(tmp, filepath.Join(l.Dir, name)); err != nil {
		os.Remove(filepath.Join(l.Dir, name+sidecarExt))
		return Entry{}, err
	}
	done = true
	_ = syncDir(l.Dir)
	return l.Get(name)
}
