package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"strings"
	"testing"
	"time"

	"github.com/Drivestead/drivestead/internal/auth"
)

func pngBytes(t *testing.T) []byte {
	img := image.NewRGBA(image.Rect(0, 0, 40, 30))
	for x := 0; x < 40; x++ {
		img.Set(x, 10, color.RGBA{255, 0, 0, 255})
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func (c *client) upload(path, filename string, data []byte) (int, []byte) {
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	mw.WriteField("kind", "photo")
	fw, _ := mw.CreateFormFile("file", filename)
	fw.Write(data)
	mw.Close()
	return c.req("POST", path, nil, func(r *http.Request) {
		r.Body = ioNopCloser(bytes.NewReader(body.Bytes()))
		r.ContentLength = int64(body.Len())
		r.Header.Set("Content-Type", mw.FormDataContentType())
	})
}

func TestAttachmentIsolationAndValidation(t *testing.T) {
	h := newHarness(t)
	h.user("admin", RoleAdmin)
	alice := h.user("alice", RoleUser)
	bob := h.user("bob", RoleUser)
	veh := alice.mustID("POST", "/api/vehicles", map[string]any{"make": "Subaru", "model": "WRX", "odometer_unit": "mi"})

	st, b := alice.upload(fmt.Sprintf("/api/vehicles/%d/attachments", veh), "car.png", pngBytes(t))
	if st != 201 {
		t.Fatalf("upload: %d %s", st, b)
	}
	var att struct {
		ID int64 `json:"id"`
	}
	json.Unmarshal(b, &att)

	st, img := alice.do("GET", fmt.Sprintf("/api/attachments/%d/file", att.ID), nil)
	if st != 200 || !bytes.HasPrefix(img, []byte{0x89, 'P', 'N', 'G'}) && !bytes.HasPrefix(img, []byte{0xff, 0xd8}) {
		t.Fatalf("owner can't fetch file: %d", st)
	}
	for _, p := range []string{"/api/attachments/%d/file", "/api/attachments/%d/thumb"} {
		if st, _ := bob.do("GET", fmt.Sprintf(p, att.ID), nil); st != 404 {
			t.Errorf("bob fetched %s: %d", p, st)
		}
	}
	if st, _ := bob.do("POST", fmt.Sprintf("/api/attachments/%d/cover", att.ID), map[string]any{}); st != 404 {
		t.Errorf("bob set cover: %d", st)
	}
	if st, _ := bob.do("DELETE", fmt.Sprintf("/api/attachments/%d", att.ID), nil); st != 404 {
		t.Errorf("bob deleted attachment: %d", st)
	}
	if st, _ := (&client{h: h}).do("GET", fmt.Sprintf("/api/attachments/%d/file", att.ID), nil); st != 401 {
		t.Errorf("anonymous fetched file: %d", st)
	}
	// Bob can't upload into Alice's vehicle.
	if st, _ := bob.upload(fmt.Sprintf("/api/vehicles/%d/attachments", veh), "x.png", pngBytes(t)); st != 404 {
		t.Errorf("bob uploaded to alice's vehicle: %d", st)
	}
	// Content is checked by magic bytes, not by name or declared type.
	if st, _ := alice.upload(fmt.Sprintf("/api/vehicles/%d/attachments", veh), "evil.png", []byte("<html><script>alert(1)</script></html>")); st < 400 {
		t.Errorf("HTML disguised as PNG accepted: %d", st)
	}
	if st, _ := alice.upload(fmt.Sprintf("/api/vehicles/%d/attachments", veh), "x.svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg"></svg>`)); st < 400 {
		t.Errorf("SVG accepted: %d", st)
	}
}

func TestTOTPLogin(t *testing.T) {
	h := newHarness(t)
	h.user("admin", RoleAdmin)
	alice := h.user("alice", RoleUser)
	otherDevice := h.login("alice")
	st, _ := alice.do("POST", "/api/account/mfa/totp/begin", map[string]string{"password": "wrong password here"})
	if st != 422 {
		t.Fatalf("begin with wrong password = %d", st)
	}
	_, b := alice.do("POST", "/api/account/mfa/totp/begin", map[string]string{"password": testPassword})
	var en struct{ Enrollment, Secret string }
	json.Unmarshal(b, &en)
	now := time.Now()
	code, _ := auth.TOTPCode(en.Secret, now.Add(-30*time.Second))
	st, b = alice.do("POST", "/api/account/mfa/totp/confirm", map[string]string{"enrollment": en.Enrollment, "code": code})
	if st != 200 || !bytes.Contains(b, []byte("recovery_codes")) {
		t.Fatalf("confirm: %d %s", st, b)
	}
	var rc struct {
		Codes []string `json:"recovery_codes"`
	}
	json.Unmarshal(b, &rc)
	if st, _ := otherDevice.do("GET", "/api/vehicles", nil); st != 401 {
		t.Errorf("other sessions must end when two-factor is turned on: %d", st)
	}
	if st, _ := alice.do("GET", "/api/vehicles", nil); st != 200 {
		t.Errorf("the current session should survive: %d", st)
	}

	// Password alone no longer signs in.
	jar, _ := cookiejar.New(nil)
	c := &client{h: h, http: &http.Client{Jar: jar}}
	_, b = c.do("POST", "/api/auth/login", map[string]string{"username": "alice", "password": testPassword})
	var lr loginResponse
	json.Unmarshal(b, &lr)
	if lr.MFARequired != "totp" || lr.ChallengeID == "" {
		t.Fatalf("expected TOTP challenge: %s", b)
	}
	if st, _ := c.do("GET", "/api/vehicles", nil); st != 401 {
		t.Fatalf("session issued before second factor: %d", st)
	}
	if st, _ := c.do("POST", "/api/auth/login/mfa", map[string]string{"challenge": lr.ChallengeID, "code": "000000"}); st == 200 {
		t.Fatal("wrong code accepted")
	}
	// A recovery code works once.
	if st, b := c.do("POST", "/api/auth/login/mfa", map[string]string{"challenge": lr.ChallengeID, "recovery_code": rc.Codes[0]}); st != 200 {
		t.Fatalf("recovery code rejected: %d %s", st, b)
	}
	if st, _ := c.do("GET", "/api/vehicles", nil); st != 200 {
		t.Fatalf("not signed in after MFA: %d", st)
	}
	c2 := &client{h: h, http: &http.Client{Jar: func() http.CookieJar { j, _ := cookiejar.New(nil); return j }()}}
	_, b = c2.do("POST", "/api/auth/login", map[string]string{"username": "alice", "password": testPassword})
	json.Unmarshal(b, &lr)
	if st, _ := c2.do("POST", "/api/auth/login/mfa", map[string]string{"challenge": lr.ChallengeID, "recovery_code": rc.Codes[0]}); st == 200 {
		t.Fatal("recovery code reused")
	}
}

type nopCloser struct{ *bytes.Reader }

func (nopCloser) Close() error { return nil }

func ioNopCloser(r *bytes.Reader) nopCloser { return nopCloser{r} }

// TestAttachmentIDReuseNotServedStale covers a reused attachment URL: SQLite
// hands the newest deleted rowid to the next insert, so a browser must not
// keep a cached image for that URL. Responses always revalidate, and the
// ETag follows the stored bytes, not the ID.
func TestAttachmentIDReuseNotServedStale(t *testing.T) {
	h := newHarness(t)
	h.user("admin", RoleAdmin)
	alice := h.user("alice", RoleUser)
	carA := alice.mustID("POST", "/api/vehicles", map[string]any{"make": "Testmake", "model": "Alpha", "odometer_unit": "mi"})
	carB := alice.mustID("POST", "/api/vehicles", map[string]any{"make": "Testmake", "model": "Bravo", "odometer_unit": "mi"})

	fetch := func(id int64, thumb bool, inm string) (int, http.Header) {
		t.Helper()
		kind := "file"
		if thumb {
			kind = "thumb"
		}
		r, _ := http.NewRequest("GET", fmt.Sprintf("%s/api/attachments/%d/%s", h.url, id, kind), nil)
		if inm != "" {
			r.Header.Set("If-None-Match", inm)
		}
		res, err := alice.http.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		io.Copy(io.Discard, res.Body)
		res.Body.Close()
		return res.StatusCode, res.Header
	}
	uploadTo := func(veh int64, data []byte) int64 {
		t.Helper()
		st, b := alice.upload(fmt.Sprintf("/api/vehicles/%d/attachments", veh), "car.png", data)
		if st != 201 {
			t.Fatalf("upload: %d %s", st, b)
		}
		var att struct {
			ID int64 `json:"id"`
		}
		json.Unmarshal(b, &att)
		return att.ID
	}

	first := uploadTo(carA, pngBytes(t))
	st, hdr := fetch(first, false, "")
	if st != 200 {
		t.Fatalf("fetch: %d", st)
	}
	if cc := hdr.Get("Cache-Control"); !strings.Contains(cc, "no-cache") || strings.Contains(cc, "max-age") {
		t.Errorf("Cache-Control = %q, want revalidation on every use", cc)
	}
	etag := hdr.Get("ETag")
	if etag == "" {
		t.Fatal("no ETag")
	}
	if st, _ := fetch(first, false, etag); st != http.StatusNotModified {
		t.Errorf("unchanged file with matching ETag = %d, want 304", st)
	}
	_, th := fetch(first, true, "")
	if th.Get("ETag") == "" || th.Get("ETag") == etag {
		t.Errorf("thumb ETag %q must exist and differ from file ETag %q", th.Get("ETag"), etag)
	}

	// Delete the newest attachment, then upload a different image to another vehicle.
	if st, _ := alice.do("DELETE", fmt.Sprintf("/api/attachments/%d", first), nil); st != 204 {
		t.Fatalf("delete: %d", st)
	}
	other := image.NewRGBA(image.Rect(0, 0, 40, 30))
	for y := 0; y < 30; y++ {
		other.Set(5, y, color.RGBA{0, 0, 255, 255})
	}
	var buf bytes.Buffer
	png.Encode(&buf, other)
	second := uploadTo(carB, buf.Bytes())
	if second != first {
		t.Logf("ID not reused (%d vs %d); ETag check still applies", second, first)
	}
	// A browser revalidating its cached copy of the old image must get the new one.
	if st, _ := fetch(second, false, etag); st != 200 {
		t.Errorf("revalidating a stale copy under a reused URL = %d, want 200 with the new image", st)
	}
}
