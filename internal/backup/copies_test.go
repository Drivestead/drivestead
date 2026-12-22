package backup

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const copyPass = "a long enough passphrase"

func leftovers(t *testing.T, dir string) []string {
	t.Helper()
	m, err := filepath.Glob(filepath.Join(dir, tmpPrefix+"*"))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestEncryptedCopyAndImport(t *testing.T) {
	ctx := context.Background()
	data, db := liveData(t)
	l := newLocal(t, data)
	plain, err := l.Create(ctx, db, "test", KindScheduled, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.EncryptedCopy(ctx, plain.Name, ""); !errors.Is(err, ErrNeedPassphrase) {
		t.Fatalf("a copy without a passphrase: %v", err)
	}

	c, err := l.EncryptedCopy(ctx, plain.Name, copyPass)
	if err != nil {
		t.Fatal(err)
	}
	if c.Name != plain.Name+".age" {
		t.Fatalf("name %q", c.Name)
	}
	sealed, err := io.ReadAll(c.File)
	c.Close()
	if err != nil || int64(len(sealed)) != c.Size || !strings.HasPrefix(string(sealed), "age-encryption.org/") {
		t.Fatalf("copy is not the age file it claims: %v, %d bytes", err, len(sealed))
	}
	if left := leftovers(t, l.Dir); len(left) > 0 {
		t.Fatalf("temporary files left: %v", left)
	}

	// Import into another server's folder.
	other := newLocal(t, data)
	in := func(body []byte, size int64, sum string, pass string) (Entry, error) {
		return other.Import(ctx, c.Name, strings.NewReader(string(body)), size, sum, pass)
	}
	if _, err := in(sealed, c.Size, c.SHA256, "the wrong passphrase!"); !errors.Is(err, ErrWrongPassphrase) {
		t.Fatalf("wrong passphrase: %v", err)
	}
	if _, err := in(sealed[:len(sealed)-1], c.Size, "", copyPass); !errors.Is(err, ErrChecksum) {
		t.Fatalf("short download: %v", err)
	}
	damaged := append([]byte(nil), sealed...)
	damaged[len(damaged)-20] ^= 1
	if _, err := in(damaged, c.Size, c.SHA256, copyPass); !errors.Is(err, ErrChecksum) {
		t.Fatalf("damaged download: %v", err)
	}
	// Without the stored checksum, age itself still catches the damage.
	if _, err := in(damaged, c.Size, "", copyPass); err == nil {
		t.Fatal("damaged copy imported")
	}
	if _, err := other.Import(ctx, "../x.tar.gz.age", strings.NewReader("x"), 1, ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("bad name: %v", err)
	}
	if left := leftovers(t, other.Dir); len(left) > 0 {
		t.Fatalf("temporary files left: %v", left)
	}
	if _, err := other.Get(c.Name); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a failed import left a backup: %v", err)
	}
	e, err := in(sealed, c.Size, c.SHA256, copyPass)
	if err != nil {
		t.Fatal(err)
	}
	if !e.Verified || !e.Encrypted || e.Kind != KindScheduled || e.SHA256 != c.SHA256 {
		t.Fatalf("imported: %+v", e)
	}

	// An already encrypted backup is copied as it is, but only if the
	// current passphrase opens it.
	again, err := other.EncryptedCopy(ctx, e.Name, copyPass)
	if err != nil {
		t.Fatal(err)
	}
	if again.SHA256 != e.SHA256 || again.Name != e.Name {
		t.Fatalf("re-encrypted: %+v", again)
	}
	again.Close()
	if _, err := os.Stat(filepath.Join(other.Dir, e.Name)); err != nil {
		t.Fatalf("closing removed the backup itself: %v", err)
	}
	if _, err := other.EncryptedCopy(ctx, e.Name, "a newer passphrase entirely"); !errors.Is(err, ErrOtherPassphrase) {
		t.Fatalf("old passphrase: %v", err)
	}

	// A plain backup that changed on disk since it was verified isn't sent.
	f, err := os.OpenFile(filepath.Join(l.Dir, plain.Name), os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString("x")
	f.Close()
	if _, err := l.EncryptedCopy(ctx, plain.Name, copyPass); err == nil {
		t.Fatal("changed backup was copied")
	}
	if left := leftovers(t, l.Dir); len(left) > 0 {
		t.Fatalf("temporary files left: %v", left)
	}
}
