package backup

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Backups made before the rename stay listed, restorable and rotated next
// to new ones.
func TestOldAndNewBackupNames(t *testing.T) {
	data, db := liveData(t)
	l := newLocal(t, data)
	if err := l.Prepare(); err != nil {
		t.Fatal(err)
	}
	e, err := l.Create(context.Background(), db, "test", KindScheduled, "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(e.Name, "drivestead-backup-") {
		t.Fatalf("new name %q", e.Name)
	}
	old := "vet-backup-20200101-030000-scheduled-abcdef.tar.gz"
	b, err := os.ReadFile(filepath.Join(l.Dir, e.Name))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(l.Dir, old), b, 0o600); err != nil {
		t.Fatal(err)
	}
	list, err := l.List()
	if err != nil || len(list) != 2 || list[0].Name != e.Name || list[1].Name != old {
		t.Fatalf("list %v %+v", err, list)
	}
	if kind, at, ok := NameInfo(old); !ok || kind != KindScheduled || at.Year() != 2020 {
		t.Fatalf("old name info %v %v %v", kind, at, ok)
	}
	f, _, err := l.Open(old)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := Stage(context.Background(), f, t.TempDir()); err != nil {
		t.Fatalf("restore old-named backup: %v", err)
	}
	stale := filepath.Join(l.Dir, ".vet-backup-leftover.tmp")
	if err := os.WriteFile(stale, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(stale, past, past); err != nil {
		t.Fatal(err)
	}
	l.cleanStaleTmp(time.Hour)
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Errorf("old temp file left behind: %v", err)
	}
	if err := l.Delete(old); err != nil {
		t.Fatal(err)
	}
}
