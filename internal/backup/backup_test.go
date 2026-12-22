package backup

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
)

type entry struct {
	name string
	typ  byte
	body string
}

func archive(t *testing.T, entries ...entry) *bytes.Reader {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		typ := e.typ
		if typ == 0 {
			typ = tar.TypeReg
		}
		h := &tar.Header{Name: e.name, Typeflag: typ, Mode: 0o600, Size: int64(len(e.body))}
		if typ == tar.TypeSymlink {
			h.Linkname, h.Size = "/etc/passwd", 0
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if h.Size > 0 {
			tw.Write([]byte(e.body))
		}
	}
	tw.Close()
	gz.Close()
	return bytes.NewReader(buf.Bytes())
}

const manifest = `{"app":"vet","format":1,"created_at":"2026-01-01T00:00:00Z"}`

func TestStageRejectsUnsafeEntries(t *testing.T) {
	cases := map[string]entry{
		"path traversal":   {name: "../../etc/cron.d/x", body: "boom"},
		"absolute path":    {name: "/etc/passwd", body: "boom"},
		"symlink":          {name: "uploads/1/ab/x.jpg", typ: tar.TypeSymlink},
		"unexpected file":  {name: "something.sh", body: "#!/bin/sh"},
		"nested traversal": {name: "uploads/../../x", body: "boom"},
	}
	for name, bad := range cases {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			_, err := Stage(context.Background(), archive(t, entry{name: "manifest.json", body: manifest}, bad), dir)
			if err == nil {
				t.Fatal("expected rejection")
			}
			if _, err := os.Stat(filepath.Join(dir, PendingFile)); !os.IsNotExist(err) {
				t.Fatal("no restore must be pending after a rejected archive")
			}
			if _, err := os.Stat(filepath.Join(dir, StagingDir)); !os.IsNotExist(err) {
				t.Fatal("staging directory must be cleaned up")
			}
		})
	}
}

func TestStageRejectsForeignOrIncomplete(t *testing.T) {
	dir := t.TempDir()
	if _, err := Stage(context.Background(), strings.NewReader("not gzip"), dir); err == nil {
		t.Fatal("non-gzip accepted")
	}
	if _, err := Stage(context.Background(), archive(t, entry{name: "manifest.json", body: `{"app":"other","format":1}`}), dir); err == nil {
		t.Fatal("foreign manifest accepted")
	}
	if _, err := Stage(context.Background(), archive(t, entry{name: "manifest.json", body: manifest}), dir); err == nil {
		t.Fatal("archive without database accepted")
	}
	if _, err := Stage(context.Background(), archive(t, entry{name: "manifest.json", body: manifest}, entry{name: "vet.db", body: "garbage"}), dir); err == nil {
		t.Fatal("corrupt database accepted")
	}
	if _, err := Stage(context.Background(), archive(t, entry{name: "manifest.json", body: `{"app":"vet","format":99}`}), dir); err == nil {
		t.Fatal("newer format accepted")
	}
}

func TestRoundTrip(t *testing.T) {
	ctx := context.Background()
	src := t.TempDir()
	db, err := sql.Open("sqlite", filepath.Join(src, "vet.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE users(id INTEGER); CREATE TABLE t(v TEXT); INSERT INTO t VALUES ('hello')`); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(src, "secret.key"), []byte("k"), 0o600)
	up := filepath.Join(src, "uploads", "ab")
	os.MkdirAll(up, 0o700)
	photo := strings.Repeat("a", 32)
	os.WriteFile(filepath.Join(up, photo), []byte("jpeg"), 0o600)
	os.WriteFile(filepath.Join(up, "partial.tmp"), []byte("skip me"), 0o600)

	var buf bytes.Buffer
	if err := Write(ctx, db, src, "test", &buf); err != nil {
		t.Fatal(err)
	}

	dst := t.TempDir()
	os.WriteFile(filepath.Join(dst, "vet.db"), []byte("old"), 0o600)
	man, err := Stage(ctx, &buf, dst)
	if err != nil {
		t.Fatal(err)
	}
	if man.App != "vet" || man.Files != 3 {
		t.Fatalf("manifest %+v", man)
	}
	applied, err := Apply(dst)
	if err != nil || !applied {
		t.Fatalf("apply: %v %v", applied, err)
	}
	if b, _ := os.ReadFile(filepath.Join(dst, "uploads", "ab", photo)); string(b) != "jpeg" {
		t.Fatal("upload not restored")
	}
	if _, err := os.Stat(filepath.Join(dst, "uploads", "ab", "partial.tmp")); !os.IsNotExist(err) {
		t.Fatal("temp files must not be backed up")
	}
	r, _ := sql.Open("sqlite", filepath.Join(dst, "vet.db"))
	defer r.Close()
	var v string
	if err := r.QueryRow(`SELECT v FROM t`).Scan(&v); err != nil || v != "hello" {
		t.Fatalf("restored db: %q %v", v, err)
	}
	matches, _ := filepath.Glob(filepath.Join(dst, "pre-restore-*", "vet.db"))
	if len(matches) != 1 {
		t.Fatal("previous database should be kept in pre-restore-*")
	}
	if again, _ := Apply(dst); again {
		t.Fatal("restore must apply only once")
	}
}
