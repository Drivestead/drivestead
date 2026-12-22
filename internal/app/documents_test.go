package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Drivestead/drivestead/internal/mail"
)

func (c *client) uploadFile(path, filename string, data []byte) (int, []byte) {
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, _ := mw.CreateFormFile("file", filename)
	fw.Write(data)
	mw.Close()
	return c.req("POST", path, nil, func(r *http.Request) {
		r.Body = ioNopCloser(bytes.NewReader(body.Bytes()))
		r.ContentLength = int64(body.Len())
		r.Header.Set("Content-Type", mw.FormDataContentType())
	})
}

type docResp struct {
	ID            int64  `json:"id"`
	Status        string `json:"status"`
	DaysRemaining *int   `json:"days_remaining"`
	CanEdit       bool   `json:"can_edit"`
	Files         []struct {
		ID int64 `json:"id"`
	} `json:"files"`
}

func dateIn(days int) string { return time.Now().UTC().AddDate(0, 0, days).Format(time.DateOnly) }

func TestDocumentsCRUDAndStatus(t *testing.T) {
	h := newHarness(t)
	h.user("admin", RoleAdmin)
	alice := h.user("alice", RoleUser)
	veh := alice.mustID("POST", "/api/vehicles", map[string]any{"make": "Honda", "model": "Fit", "odometer_unit": "mi"})
	base := fmt.Sprintf("/api/vehicles/%d/documents", veh)

	// Validation.
	for name, body := range map[string]map[string]any{
		"bad type":        {"doc_type": "passport"},
		"other unlabeled": {"doc_type": "other"},
		"bad date":        {"doc_type": "insurance", "expires_on": "2026-13-01"},
		"issued > expiry": {"doc_type": "insurance", "issued_on": "2026-06-01", "expires_on": "2026-01-01"},
		"remind range":    {"doc_type": "insurance", "remind_days": 400},
	} {
		if st, b := alice.do("POST", base, body); st != 422 {
			t.Errorf("%s: want 422, got %d %s", name, st, b)
		}
	}

	cases := []struct {
		expires string
		status  string
	}{
		{dateIn(90), "ok"},
		{dateIn(5), "upcoming"},
		{dateIn(0), "due"},
		{dateIn(-1), "overdue"},
	}
	for _, c := range cases {
		st, b := alice.do("POST", base, map[string]any{"doc_type": "registration", "number": "ABC123", "expires_on": c.expires})
		if st != 201 {
			t.Fatalf("create: %d %s", st, b)
		}
		var d docResp
		json.Unmarshal(b, &d)
		if d.Status != c.status || !d.CanEdit {
			t.Errorf("expires %s: status %q can_edit %v, want %q", c.expires, d.Status, d.CanEdit, c.status)
		}
	}
	// Per-document lead window overrides the user's default (14 days).
	st, b := alice.do("POST", base, map[string]any{"doc_type": "inspection", "expires_on": dateIn(40), "remind_days": 60})
	var d docResp
	json.Unmarshal(b, &d)
	if st != 201 || d.Status != "upcoming" {
		t.Errorf("remind_days override: %d %s", st, b)
	}
	// No expiry date: always OK, no countdown.
	st, b = alice.do("POST", base, map[string]any{"doc_type": "title"})
	json.Unmarshal(b, &d)
	if st != 201 || d.Status != "ok" || d.DaysRemaining != nil {
		t.Errorf("no expiry: %d %s", st, b)
	}

	var list []docResp
	_, b = alice.do("GET", base, nil)
	json.Unmarshal(b, &list)
	if len(list) != 6 {
		t.Fatalf("list: %d docs: %s", len(list), b)
	}
	_, b = alice.do("GET", "/api/documents", nil)
	json.Unmarshal(b, &list)
	if len(list) != 6 {
		t.Fatalf("all docs: %d", len(list))
	}

	// Update and delete.
	if st, b := alice.do("PUT", fmt.Sprintf("/api/documents/%d", d.ID), map[string]any{"doc_type": "title", "label": "Pink slip"}); st != 200 {
		t.Fatalf("update: %d %s", st, b)
	}
	if st, _ := alice.do("DELETE", fmt.Sprintf("/api/documents/%d", d.ID), nil); st != 204 {
		t.Fatalf("delete: %d", st)
	}
	if st, _ := alice.do("GET", fmt.Sprintf("/api/documents/%d", d.ID), nil); st != 404 {
		t.Fatalf("deleted doc still readable: %d", st)
	}
}

func TestDocumentFilesIsolationAndLimits(t *testing.T) {
	h := newHarness(t)
	h.user("admin", RoleAdmin)
	alice := h.user("alice", RoleUser)
	bob := h.user("bob", RoleUser)
	veh := alice.mustID("POST", "/api/vehicles", map[string]any{"make": "Ford", "model": "Ranger", "odometer_unit": "mi"})
	docID := alice.mustID("POST", fmt.Sprintf("/api/vehicles/%d/documents", veh), map[string]any{"doc_type": "insurance", "number": "POL-1"})

	st, b := alice.uploadFile(fmt.Sprintf("/api/documents/%d/files", docID), "card-front.png", pngBytes(t))
	if st != 201 {
		t.Fatalf("upload: %d %s", st, b)
	}
	var file struct {
		ID int64 `json:"id"`
	}
	json.Unmarshal(b, &file)

	// Served with no-store and the sandboxing headers.
	st, body := alice.req("GET", fmt.Sprintf("/api/document-files/%d/file", file.ID), nil, nil)
	if st != 200 || len(body) == 0 {
		t.Fatalf("owner fetch: %d", st)
	}
	r, _ := http.NewRequest("GET", h.url+fmt.Sprintf("/api/document-files/%d/file", file.ID), nil)
	res, err := alice.http.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if cc := res.Header.Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", cc)
	}
	if res.Header.Get("Last-Modified") != "" {
		t.Errorf("no-store file still sends Last-Modified")
	}
	if !strings.Contains(res.Header.Get("Content-Security-Policy"), "sandbox") || res.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("missing sandbox headers: %v", res.Header)
	}

	// Another user: everything is a 404, including writes.
	for _, c := range []struct{ method, path string }{
		{"GET", fmt.Sprintf("/api/documents/%d", docID)},
		{"PUT", fmt.Sprintf("/api/documents/%d", docID)},
		{"DELETE", fmt.Sprintf("/api/documents/%d", docID)},
		{"GET", fmt.Sprintf("/api/document-files/%d/file", file.ID)},
		{"GET", fmt.Sprintf("/api/document-files/%d/thumb", file.ID)},
		{"DELETE", fmt.Sprintf("/api/document-files/%d", file.ID)},
		{"GET", fmt.Sprintf("/api/vehicles/%d/documents", veh)},
		{"POST", fmt.Sprintf("/api/vehicles/%d/documents", veh)},
	} {
		var body any
		if c.method == "PUT" || c.method == "POST" {
			body = map[string]any{"doc_type": "insurance"}
		}
		if st, b := bob.do(c.method, c.path, body); st != 404 {
			t.Errorf("bob %s %s: %d %s", c.method, c.path, st, b)
		}
	}
	if st, _ := bob.uploadFile(fmt.Sprintf("/api/documents/%d/files", docID), "x.png", pngBytes(t)); st != 404 {
		t.Errorf("bob uploaded to alice's document: %d", st)
	}
	var bobList []docResp
	_, b = bob.do("GET", "/api/documents", nil)
	json.Unmarshal(b, &bobList)
	if len(bobList) != 0 {
		t.Errorf("bob sees alice's documents: %s", b)
	}
	if st, _ := (&client{h: h}).do("GET", fmt.Sprintf("/api/document-files/%d/file", file.ID), nil); st != 401 {
		t.Errorf("anonymous fetched document file: %d", st)
	}

	// Content is checked by magic bytes.
	if st, _ := alice.uploadFile(fmt.Sprintf("/api/documents/%d/files", docID), "evil.pdf", []byte("<html><script>alert(1)</script>")); st < 400 {
		t.Errorf("HTML disguised as PDF accepted: %d", st)
	}

	// At most 4 files.
	for i := 0; i < 3; i++ {
		if st, b := alice.uploadFile(fmt.Sprintf("/api/documents/%d/files", docID), "p.png", pngBytes(t)); st != 201 {
			t.Fatalf("upload %d: %d %s", i, st, b)
		}
	}
	if st, _ := alice.uploadFile(fmt.Sprintf("/api/documents/%d/files", docID), "p.png", pngBytes(t)); st != 422 {
		t.Errorf("fifth file: want 422, got %d", st)
	}

	// Deleting the vehicle removes the document files from disk.
	f, err := h.srv.db.R.GetDocumentFileByID(context.Background(), file.ID)
	if err != nil {
		t.Fatal(err)
	}
	path, _ := h.srv.filePath(f.StorageKey, false)
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("file not on disk: %v", err)
	}
	if st, _ := alice.do("DELETE", fmt.Sprintf("/api/vehicles/%d", veh), nil); st != 204 {
		t.Fatalf("delete vehicle: %d", st)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("document file still on disk after vehicle delete (err=%v)", err)
	}
}

func TestDeleteUserRemovesDocumentFiles(t *testing.T) {
	h := newHarness(t)
	admin := h.user("admin", RoleAdmin)
	alice := h.user("alice", RoleUser)
	veh := alice.mustID("POST", "/api/vehicles", map[string]any{"make": "Kia", "model": "Soul", "odometer_unit": "mi"})
	docID := alice.mustID("POST", fmt.Sprintf("/api/vehicles/%d/documents", veh), map[string]any{"doc_type": "registration"})
	st, b := alice.uploadFile(fmt.Sprintf("/api/documents/%d/files", docID), "reg.png", pngBytes(t))
	if st != 201 {
		t.Fatalf("upload: %d %s", st, b)
	}
	var file struct {
		ID int64 `json:"id"`
	}
	json.Unmarshal(b, &file)
	f, _ := h.srv.db.R.GetDocumentFileByID(context.Background(), file.ID)
	path, _ := h.srv.filePath(f.StorageKey, false)
	u, _ := h.srv.db.R.GetUserByUsername(context.Background(), "alice")
	if st, b := admin.do("DELETE", fmt.Sprintf("/api/admin/users/%d", u.ID), nil); st != 204 {
		t.Fatalf("delete user: %d %s", st, b)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("document file still on disk after user delete (err=%v)", err)
	}
}

func (c *captureMailer) take() []mail.Message {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := c.sent
	c.sent = nil
	return out
}

func TestDocumentExpiryEmails(t *testing.T) {
	h := newHarness(t)
	h.user("admin", RoleAdmin)
	alice := h.user("alice", RoleUser)
	ctx := context.Background()
	mc := &captureMailer{}
	h.srv.mail = mc
	if _, err := h.srv.db.Write.ExecContext(ctx,
		`INSERT INTO system_settings (key, value, updated_at) VALUES ('smtp', '{"enabled":true,"host":"x","port":25,"from":"vet@example.com"}', 0)`); err != nil {
		t.Fatal(err)
	}
	if _, err := h.srv.db.Write.ExecContext(ctx,
		`UPDATE users SET email = 'alice@example.com', email_verified_at = 1 WHERE username = 'alice'`); err != nil {
		t.Fatal(err)
	}
	veh := alice.mustID("POST", "/api/vehicles", map[string]any{"make": "Toyota", "model": "Tacoma", "odometer_unit": "mi"})
	archived := alice.mustID("POST", "/api/vehicles", map[string]any{"make": "Old", "model": "Car", "odometer_unit": "mi"})
	if st, b := alice.do("PUT", fmt.Sprintf("/api/vehicles/%d", archived), map[string]any{"make": "Old", "model": "Car", "odometer_unit": "mi", "archived": true}); st != 200 {
		t.Fatalf("archive: %d %s", st, b)
	}
	soon := alice.mustID("POST", fmt.Sprintf("/api/vehicles/%d/documents", veh),
		map[string]any{"doc_type": "insurance", "number": "SECRET-POLICY-42", "expires_on": dateIn(3)})
	alice.mustID("POST", fmt.Sprintf("/api/vehicles/%d/documents", veh), map[string]any{"doc_type": "registration", "expires_on": dateIn(200)})
	alice.mustID("POST", fmt.Sprintf("/api/vehicles/%d/documents", archived), map[string]any{"doc_type": "registration", "expires_on": dateIn(-3)})

	h.srv.runReminderNotifications(ctx)
	msgs := mc.take()
	if len(msgs) != 1 {
		t.Fatalf("want 1 email, got %d", len(msgs))
	}
	m := msgs[0]
	if !strings.Contains(m.Subject, "1 vehicle document") || !strings.Contains(m.Body, "Insurance card EXPIRES in 3 day(s)") {
		t.Errorf("unexpected email: %q\n%s", m.Subject, m.Body)
	}
	if strings.Contains(m.Body, "SECRET-POLICY-42") {
		t.Errorf("document number leaked into email")
	}
	if strings.Contains(m.Body, "Old Car") {
		t.Errorf("archived vehicle's document emailed")
	}

	// Same state again: no repeat.
	h.srv.runReminderNotifications(ctx)
	if n := len(mc.take()); n != 0 {
		t.Errorf("repeat notice for unchanged state: %d", n)
	}

	// Expired: a new notice (worse state).
	real := h.srv.now
	h.srv.now = func() time.Time { return real().AddDate(0, 0, 5) }
	defer func() { h.srv.now = real }()
	h.srv.runReminderNotifications(ctx)
	msgs = mc.take()
	if len(msgs) != 1 || !strings.Contains(msgs[0].Body, "EXPIRED 2 day(s) ago") {
		t.Fatalf("expired notice: %+v", msgs)
	}

	// Renewal (new expiry date) resets the cycle and the status is OK.
	st, b := alice.do("PUT", fmt.Sprintf("/api/documents/%d", soon), map[string]any{"doc_type": "insurance", "expires_on": dateIn(365)})
	if st != 200 {
		t.Fatalf("renew: %d %s", st, b)
	}
	d, _ := h.srv.db.R.GetDocumentByID(ctx, soon)
	if d.LastNotifiedState != nil {
		t.Errorf("renewal kept notified state %q", *d.LastNotifiedState)
	}
	h.srv.runReminderNotifications(ctx)
	if n := len(mc.take()); n != 0 {
		t.Errorf("renewed document still emailed: %d", n)
	}
}
