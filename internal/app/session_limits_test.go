package app

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Drivestead/drivestead/internal/mail"
)

// A device token two rotations old revokes the device.
func TestDeviceTokenTwoRotationsOldRevokesTheDevice(t *testing.T) {
	h := newHarness(t)
	clock := h.fakeClock()
	h.user("alice", RoleUser)
	phone := h.loginRemember("alice")
	stolen := phone.deviceToken()

	thief := h.withDeviceToken(stolen)
	for range 2 {
		advance(clock, 8*24*time.Hour)
		if st, b := thief.resume(); st != 200 {
			t.Fatalf("thief resume: %d %s", st, b)
		}
	}
	if st, _ := phone.resume(); st != 401 {
		t.Fatalf("owner with the old token: %d", st)
	}
	advance(clock, 8*24*time.Hour)
	if st, _ := thief.resume(); st != 401 {
		t.Errorf("the device should be revoked, thief got %d", st)
	}
}

func TestForgedDeviceReferenceRevokesNothing(t *testing.T) {
	h := newHarness(t)
	clock := h.fakeClock()
	h.user("alice", RoleUser)
	phone := h.loginRemember("alice")
	_, ref, _ := strings.Cut(phone.deviceToken(), ".")
	id, _, _ := strings.Cut(ref, ".")

	guess := h.withDeviceToken(strings.Repeat("A", 43) + "." + id + "." + strings.Repeat("B", 43))
	if st, _ := guess.resume(); st != 401 {
		t.Fatalf("forged cookie: %d", st)
	}
	advance(clock, 8*24*time.Hour)
	if st, b := phone.resume(); st != 200 {
		t.Errorf("a guessed device ID revoked the device: %d %s", st, b)
	}
}

// Cookies issued before the reference was added keep working.
func TestOldDeviceCookieStillResumes(t *testing.T) {
	h := newHarness(t)
	clock := h.fakeClock()
	h.user("alice", RoleUser)
	phone := h.loginRemember("alice")
	token, _, _ := strings.Cut(phone.deviceToken(), ".")

	old := h.withDeviceToken(token)
	advance(clock, 8*24*time.Hour)
	if st, b := old.resume(); st != 200 {
		t.Fatalf("resume: %d %s", st, b)
	}
	if !strings.Contains(old.deviceToken(), ".") {
		t.Error("the rotated cookie has no device reference")
	}
}

func TestLinkingSingleSignOnNeedsThePassword(t *testing.T) {
	h := newHarness(t)
	alice := h.user("alice", RoleUser)
	h.srv.cfg.OIDC.Issuer = "https://127.0.0.1:1" // enabled; unreachable
	noRedirect := *alice.http
	noRedirect.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	start := func() string {
		r, _ := http.NewRequest("GET", h.url+"/api/auth/oidc/login?link=1", nil)
		r.Header.Set("Sec-Fetch-Site", "same-origin")
		res, err := noRedirect.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.Header.Get("Location")
	}
	if loc := start(); !strings.Contains(loc, "confirm+your+password") {
		t.Errorf("without the password: %s", loc)
	}
	if st, _ := alice.do("POST", "/api/account/identities/link", map[string]string{"password": "not the password"}); st == 204 {
		t.Fatal("wrong password accepted")
	}
	if st, b := alice.do("POST", "/api/account/identities/link", map[string]string{"password": testPassword}); st != 204 {
		t.Fatalf("confirm: %d %s", st, b)
	}
	// Past the check, the next step is discovery, which fails here.
	if loc := start(); !strings.Contains(loc, "unreachable") {
		t.Errorf("after confirming: %s", loc)
	}
	if loc := start(); !strings.Contains(loc, "confirm+your+password") {
		t.Errorf("the confirmation was reused: %s", loc)
	}

	if _, err := h.srv.db.Write.ExecContext(context.Background(),
		`INSERT INTO user_identities (user_id, provider, issuer, subject, created_at) VALUES (?, 'oidc', 'i', 's', 0)`, h.userID("alice")); err != nil {
		t.Fatal(err)
	}
	var id int64
	if err := h.srv.db.Read.QueryRow(`SELECT id FROM user_identities`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	path := fmt.Sprintf("/api/account/identities/%d", id)
	if st, _ := alice.do("DELETE", path, nil); st == 204 {
		t.Error("unlinked without the password")
	}
	if st, b := alice.do("DELETE", path, map[string]string{"password": testPassword}); st != 204 {
		t.Errorf("unlink: %d %s", st, b)
	}
}

func TestPendingSSOSignInsAreCapped(t *testing.T) {
	st := &ssoState{flows: map[string]*ssoFlow{}}
	for i := range ssoMaxFlows + 50 {
		st.put(fmt.Sprint(i), &ssoFlow{})
	}
	if len(st.flows) != ssoMaxFlows {
		t.Errorf("held %d flows, want %d", len(st.flows), ssoMaxFlows)
	}
	if st.take(fmt.Sprint(ssoMaxFlows+49)) == nil {
		t.Error("the newest sign-in was dropped")
	}
}

func TestSMTPPasswordMustBeRetypedForANewServer(t *testing.T) {
	h := newHarness(t)
	a := h.user("admin", RoleAdmin)
	settings := func(host string, password any) (int, []byte) {
		return a.do("PUT", "/api/admin/settings/smtp", map[string]any{"host": host, "port": 587, "enabled": true,
			"tls_mode": "starttls", "username": "u", "from_email": "v@example.com", "password": password})
	}
	if st, b := settings("smtp.good.example", "s3cret-smtp-pass"); st != 200 {
		t.Fatalf("save: %d %s", st, b)
	}
	if st, b := settings("smtp.good.example", nil); st != 200 {
		t.Errorf("same server, password kept: %d %s", st, b)
	}
	if st, _ := settings("smtp.evil.example", nil); st != 400 {
		t.Errorf("new server with the stored password: %d", st)
	}
	if st, b := settings("smtp.other.example", "another-pass-entirely"); st != 200 {
		t.Errorf("new server with a new password: %d %s", st, b)
	}
}

func TestFailedSignOutIsReported(t *testing.T) {
	h := newHarness(t)
	a := h.user("alice", RoleUser)
	h.login("alice")
	// Make the delete fail the way a full or damaged disk would.
	if _, err := h.srv.db.Write.Exec(`CREATE TRIGGER no_delete BEFORE DELETE ON sessions BEGIN SELECT RAISE(ABORT, 'disk'); END`); err != nil {
		t.Fatal(err)
	}
	if st, b := a.do("POST", "/api/account/sessions/revoke-others", map[string]string{"password": testPassword}); st != 500 {
		t.Errorf("sign out others: %d %s", st, b)
	}
}

func TestStorageLimits(t *testing.T) {
	h := newHarness(t)
	a := h.user("alice", RoleUser)
	v := a.mustID("POST", "/api/vehicles", map[string]any{"make": "A", "model": "B", "odometer_unit": "mi"})
	path := fmt.Sprintf("/api/vehicles/%d/attachments", v)
	upload := func() (int, []byte) { return a.uploadTo(path, map[string]string{"kind": "photo"}, pngBytes(t)) }

	h.srv.cfg.UserStorageBytes, h.srv.cfg.MinFreeBytes = 1<<20, 0
	if st, b := upload(); st != 201 {
		t.Fatalf("within the limit: %d %s", st, b)
	}
	h.srv.cfg.UserStorageBytes = 1
	if st, b := upload(); st != 422 || !strings.Contains(string(b), "storage limit") {
		t.Errorf("over the limit: %d %s", st, b)
	}
	h.srv.cfg.UserStorageBytes, h.srv.cfg.MinFreeBytes = 0, 1<<62
	if st, b := upload(); st != 422 || !strings.Contains(string(b), "low on disk") {
		t.Errorf("no free space: %d %s", st, b)
	}
	h.srv.cfg.MinFreeBytes = 0
	if st, b := upload(); st != 201 {
		t.Errorf("limits off: %d %s", st, b)
	}
}

type flakyMailer struct {
	captureMailer
	down bool
}

func (f *flakyMailer) Send(ctx context.Context, s mail.Settings, m mail.Message) error {
	if f.down {
		return errors.New("mail server down")
	}
	return f.captureMailer.Send(ctx, s, m)
}

func TestEachReminderChannelRetriesOnItsOwn(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	push := h.fakePush()
	mc := &flakyMailer{}
	h.srv.mail = mc
	amy := h.user("amy", RoleUser)
	if _, err := h.srv.db.Write.ExecContext(ctx,
		`INSERT INTO system_settings (key, value, updated_at) VALUES ('smtp', '{"enabled":true,"host":"x","port":25,"from_email":"vet@example.com"}', 0)`); err != nil {
		t.Fatal(err)
	}
	if _, err := h.srv.db.Write.ExecContext(ctx,
		`UPDATE users SET email = 'amy@example.com', email_verified_at = 1, notify_email = 1 WHERE username = 'amy'`); err != nil {
		t.Fatal(err)
	}
	car := amy.mustID("POST", "/api/vehicles", map[string]any{"make": "Honda", "model": "Civic", "odometer_unit": "mi"})
	remind := func(title string) {
		amy.mustID("POST", fmt.Sprintf("/api/vehicles/%d/reminders", car), map[string]any{"title": title, "due_mode": "date", "due_date": "2020-01-01"})
	}
	amy.subscribe("https://web.push.apple.com/amy")
	run := func(step string, wantPush, wantMail int) {
		t.Helper()
		before := len(mc.sent)
		h.srv.runReminderNotifications(ctx)
		if p, m := len(push.take()), len(mc.sent)-before; p != wantPush || m != wantMail {
			t.Errorf("%s: %d pushes and %d emails, want %d and %d", step, p, m, wantPush, wantMail)
		}
	}

	remind("Oil change")
	mc.down = true
	run("mail down", 1, 0)
	run("mail still down", 0, 0) // the push is not repeated
	mc.down = false
	run("mail back", 0, 1)
	run("nothing owed", 0, 0)

	remind("Tires")
	push.status = 500
	run("push down", 1, 1) // one attempt, which fails
	push.status = 201
	run("push back", 1, 0)
	run("nothing owed again", 0, 0)
}
