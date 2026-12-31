package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/Drivestead/drivestead/internal/backup"
)

// Restoring a saved backup brings back every kind of upload and the newer
// tables, but not sessions or remembered devices.
func TestRestoreCoversUploadsAndSignsEveryoneOut(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	admin := h.user("admin", RoleAdmin)
	if _, err := h.srv.CreateUser(ctx, "alice", testPassword, "", RoleUser); err != nil {
		t.Fatal(err)
	}
	alice := h.loginRemember("alice")
	car := alice.mustID("POST", "/api/vehicles", map[string]any{"make": "Mazda", "model": "3", "odometer_unit": "mi"})

	// A vehicle photo, a fill-up receipt and a document file.
	mustUpload(t, alice, car, "photo", nil)
	st, b := alice.do("POST", fmt.Sprintf("/api/vehicles/%d/fuel", car), fuelBody(1000))
	var made struct {
		Log fuelDTO `json:"log"`
	}
	if json.Unmarshal(b, &made); st != http.StatusCreated {
		t.Fatalf("fill: %d %s", st, b)
	}
	fill := made.Log.ID
	mustUpload(t, alice, car, "receipt", map[string]string{"fuel_log_id": fmt.Sprint(fill)})
	doc := alice.mustID("POST", fmt.Sprintf("/api/vehicles/%d/documents", car), map[string]any{"doc_type": "insurance"})
	if st, b = alice.uploadFile(fmt.Sprintf("/api/documents/%d/files", doc), "card.png", pngBytes(t)); st != http.StatusCreated {
		t.Fatalf("document file: %d %s", st, b)
	}
	issue := alice.mustID("POST", fmt.Sprintf("/api/vehicles/%d/issues", car), issueBody("Rattle", nil))
	mustUpload(t, alice, car, "photo", map[string]string{"issue_id": fmt.Sprint(issue)})
	if st, b = alice.do("POST", fmt.Sprintf("/api/vehicles/%d/tire-sets", car), map[string]any{"date": "2026-01-01", "odometer": 1000,
		"tires": []any{map[string]any{"brand": "Corvane", "size": "205/55R16", "position": "front_left"}}}); st != http.StatusCreated {
		t.Fatalf("tires: %d %s", st, b)
	}
	uploads := func() (n int) {
		m, _ := filepath.Glob(filepath.Join(h.srv.cfg.UploadsDir(), "*", "*"))
		return len(m)
	}
	before := uploads()
	if before < 4 {
		t.Fatalf("expected four uploads, found %d files", before)
	}

	e, err := h.srv.RunBackup(ctx, backup.KindManual, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if e.Files != before+2 { // database and secret key
		t.Fatalf("archive holds %d files, want %d", e.Files, before+2)
	}
	// Lose an upload, then restore.
	matches, _ := filepath.Glob(filepath.Join(h.srv.cfg.UploadsDir(), "*", "*"))
	os.Remove(matches[0])
	if st, b = admin.do("POST", "/api/admin/backups/"+e.Name+"/restore", nil); st != http.StatusAccepted {
		t.Fatalf("restore: %d %s", st, b)
	}
	if ok, err := backup.Apply(h.srv.cfg.DataDir); err != nil || !ok {
		t.Fatalf("apply: %v %v", ok, err)
	}
	if got := uploads(); got != before {
		t.Fatalf("uploads after restore: %d, want %d", got, before)
	}
	db, err := sql.Open("sqlite", h.srv.cfg.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, q := range []string{"tire_sets", "tires", "tire_fits", "issues", "attachments WHERE issue_id IS NOT NULL"} {
		var n int
		if err := db.QueryRow("SELECT count(*) FROM " + q).Scan(&n); err != nil || n != 1 {
			t.Errorf("%s after restore: %d %v, want 1", q, n, err)
		}
	}
	for q, want := range map[string]int{
		"SELECT count(*) FROM sessions":        0,
		"SELECT count(*) FROM trusted_devices": 0,
		"SELECT count(*) FROM documents":       1,
		"SELECT count(*) FROM document_files":  1,
		"SELECT count(*) FROM attachments":     3,
		"SELECT count(*) FROM reports":         0,
	} {
		var n int
		if err := db.QueryRow(q).Scan(&n); err != nil || n != want {
			t.Errorf("%s = %d (%v), want %d", q, n, err, want)
		}
	}
}
