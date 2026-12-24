package app

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Drivestead/drivestead/internal/auth"
	"github.com/Drivestead/drivestead/internal/db/store"
	"github.com/Drivestead/drivestead/internal/mail"
)

// verified gives name a verified address, name@example.test.
func (h *harness) verified(name string) {
	h.t.Helper()
	addr := name + "@example.test"
	if err := h.srv.db.W.UpdateUserEmail(context.Background(), store.UpdateUserEmailParams{
		Email: &addr, EmailVerifiedAt: ptrI(1), Now: 1, ID: h.userID(name)}); err != nil {
		h.t.Fatal(err)
	}
}

// taken waits for the background sends and returns what arrived since the last
// call.
func (h *harness) taken(fm *fakeMailer) []mail.Message {
	h.srv.securityMail.Wait()
	fm.mu.Lock()
	defer fm.mu.Unlock()
	out := fm.msgs
	fm.msgs = nil
	return out
}

func (h *harness) wantMail(fm *fakeMailer, step, to, text string) {
	h.t.Helper()
	got := h.taken(fm)
	if len(got) != 1 || got[0].To != to || !strings.Contains(got[0].Subject+"\n"+got[0].Body, text) {
		h.t.Errorf("%s: want one email to %s with %q, got %+v", step, to, text, got)
	}
}

func TestLockoutEmails(t *testing.T) {
	h := newProxiedHarness(t)
	fm := withMail(t, h)
	h.user("sam", RoleUser)
	h.user("noaddress", RoleUser)
	h.verified("sam")

	for range 7 {
		h.signInFrom("198.51.100.7", "sam", "wrong")
	}
	if got := h.taken(fm); len(got) != 0 {
		t.Fatalf("emailed before the lock: %+v", got)
	}
	h.signInFrom("198.51.100.7", "sam", "wrong")
	h.wantMail(fm, "lock", "sam@example.test", "IP address: 198.51.100.7")

	// A flood from other networks, up to the account-wide lock, adds nothing.
	for i := range 6 {
		for range 9 {
			h.signInFrom(fmt.Sprintf("203.0.113.%d", i+1), "sam", "wrong")
			h.signInFrom(fmt.Sprintf("203.0.114.%d", i+1), "noaddress", "wrong")
			h.signInFrom(fmt.Sprintf("203.0.115.%d", i+1), "nobody", "wrong")
		}
	}
	if got := h.taken(fm); len(got) != 0 {
		t.Errorf("a flood sent %d more emails: %+v", len(got), got)
	}
	// The next period reports again.
	h.srv.lockNotices.Reset(fmt.Sprintf("password|%d", h.userID("sam")))
	for range 8 {
		h.signInFrom("192.0.2.1", "sam", "wrong")
	}
	h.srv.loginUserLimiter.Reset("sam")
	for range 8 {
		h.signInFrom("192.0.2.2", "sam", "wrong")
	}
	h.wantMail(fm, "next period", "sam@example.test", "Too many wrong passwords")
}

func TestSpreadOutGuessingEmailsOnce(t *testing.T) {
	h := newProxiedHarness(t)
	fm := withMail(t, h)
	h.user("sam", RoleUser)
	h.verified("sam")
	for i := range 40 {
		h.signInFrom(fmt.Sprintf("198.51.100.%d", i+1), "sam", "wrong")
	}
	h.wantMail(fm, "wide lock", "sam@example.test", "from many places")
}

// Using up a network's own limit across many names says nothing about the
// account that happened to be last.
func TestNetworkLockEmailsNobody(t *testing.T) {
	h := newProxiedHarness(t)
	fm := withMail(t, h)
	h.user("sam", RoleUser)
	h.verified("sam")
	for i := range 19 {
		h.signInFrom("198.51.100.7", fmt.Sprintf("name%d", i), "wrong")
	}
	h.signInFrom("198.51.100.7", "sam", "wrong")
	if st := h.signInFrom("198.51.100.7", "sam", "wrong"); st != http.StatusTooManyRequests {
		t.Fatalf("the network isn't locked: %d", st)
	}
	if got := h.taken(fm); len(got) != 0 {
		t.Errorf("emailed: %+v", got)
	}
}

func TestDisabledAndPasswordlessAccountsGetNoLockEmail(t *testing.T) {
	h := newProxiedHarness(t)
	fm := withMail(t, h)
	for _, name := range []string{"gone", "ssoonly"} {
		h.user(name, RoleUser)
		h.verified(name)
	}
	ctx := context.Background()
	if _, err := h.srv.db.W.SetUserDisabled(ctx, store.SetUserDisabledParams{DisabledAt: ptrI(1), Now: 1, ID: h.userID("gone")}); err != nil {
		t.Fatal(err)
	}
	if err := h.srv.db.W.UpdateUserPassword(ctx, store.UpdateUserPasswordParams{PasswordHash: auth.NoPassword, Now: 1, ID: h.userID("ssoonly")}); err != nil {
		t.Fatal(err)
	}
	for i, name := range []string{"gone", "ssoonly"} {
		for range 9 {
			h.signInFrom(fmt.Sprintf("198.51.100.%d", i+1), name, "wrong")
		}
	}
	if got := h.taken(fm); len(got) != 0 {
		t.Errorf("emailed: %+v", got)
	}
}

// stuckMailer never answers until released.
type stuckMailer struct{ release chan struct{} }

func (m stuckMailer) Send(ctx context.Context, _ mail.Settings, _ mail.Message) error {
	select {
	case <-m.release:
	case <-ctx.Done():
	}
	return ctx.Err()
}

// A mail server that hangs must not hold up a sign-in or a password change,
// nor make a lockout slower for an account that exists.
func TestStuckMailServerHoldsNothingUp(t *testing.T) {
	h := newProxiedHarness(t)
	withMail(t, h)
	c := h.user("sam", RoleUser)
	h.verified("sam")
	m := stuckMailer{release: make(chan struct{})}
	h.srv.mail = m
	defer func() { close(m.release); h.srv.securityMail.Wait() }()

	start := time.Now()
	bodies := map[string]string{}
	for range 8 {
		for _, name := range []string{"sam", "nobody"} {
			cl := &client{h: h}
			st, body := cl.req("POST", "/api/auth/login", map[string]string{"username": name, "password": "wrong"},
				func(r *http.Request) { r.Header.Set("X-Forwarded-For", "198.51.100.7") })
			bodies[name] = fmt.Sprint(st, string(body))
		}
	}
	if bodies["sam"] != bodies["nobody"] {
		t.Errorf("the answers differ: %v", bodies)
	}
	if st, b := c.do("POST", "/api/account/password", map[string]string{"current_password": testPassword, "new_password": "another long passphrase 42"}); st != 204 {
		t.Errorf("password change: %d %s", st, b)
	}
	if d := time.Since(start); d > securityMailTimeout/2 {
		t.Errorf("held up for %s", d)
	}
}

func TestAccountChangeEmails(t *testing.T) {
	h := newHarness(t)
	fm := withMail(t, h)
	admin := h.user("admin", RoleAdmin)
	c := h.user("sam", RoleUser)
	h.verified("sam")
	const sam, newPass = "sam@example.test", "another long passphrase 42"

	// Failures of the mail server don't matter.
	fm.setFail(true)
	if st, b := c.do("POST", "/api/account/password", map[string]string{"current_password": testPassword, "new_password": newPass}); st != 204 {
		t.Fatalf("change with failing mail: %d %s", st, b)
	}
	h.srv.securityMail.Wait()
	fm.setFail(false)
	if st, b := c.do("POST", "/api/account/password", map[string]string{"current_password": newPass, "new_password": testPassword}); st != 204 {
		t.Fatalf("change: %d %s", st, b)
	}
	h.wantMail(fm, "own change", sam, "password of your")

	if st, b := c.do("POST", "/api/account/mfa/email/enable", map[string]string{"password": testPassword}); st != 200 {
		t.Fatalf("email codes on: %d %s", st, b)
	}
	h.wantMail(fm, "two-factor on", sam, "code sent to this address")
	if st, b := c.do("POST", "/api/account/mfa/disable", map[string]string{"password": testPassword}); st != 204 {
		t.Fatalf("two-factor off: %d %s", st, b)
	}
	h.wantMail(fm, "two-factor off", sam, "turned off")

	// Wrong passwords inside a session.
	for range 7 {
		c.do("POST", "/api/account/password", map[string]string{"current_password": "wrong", "new_password": newPass})
	}
	h.wantMail(fm, "confirm lock", sam, "Someone who is signed in")

	// An admin resets the password and moves the address in one go: the
	// notices go to the address the owner had.
	path := fmt.Sprintf("/api/admin/users/%d", h.userID("sam"))
	if st, b := admin.do("POST", "/api/admin/step-up", map[string]string{"password": testPassword}); st >= 300 {
		t.Fatalf("step up: %d %s", st, b)
	}
	if st, b := admin.do("PATCH", path, map[string]any{"password": newPass, "email": "other@example.test"}); st != 200 {
		t.Fatalf("admin reset: %d %s", st, b)
	}
	got := h.taken(fm)
	if len(got) != 2 {
		t.Fatalf("admin reset: want 2 emails, got %+v", got)
	}
	all := got[0].Body + got[1].Body
	for _, m := range got {
		if m.To != sam {
			t.Errorf("sent to %s", m.To)
		}
		if strings.Contains(m.Subject+m.Body, newPass) || strings.Contains(m.Body, "other@") {
			t.Errorf("gives too much away: %q", m.Body)
		}
	}
	if !strings.Contains(all, "administrator admin set a new password") || !strings.Contains(all, "no longer come here") {
		t.Errorf("unexpected text: %s", all)
	}
}

func TestSecondFactorLockEmail(t *testing.T) {
	h := newHarness(t)
	fm := withMail(t, h)
	h.user("sam", RoleUser)
	h.verified("sam")
	if _, err := h.srv.setMFA(context.Background(), h.userID("sam"), "email", nil); err != nil {
		t.Fatal(err)
	}
	// Wrong passwords first: they must not use up this notice.
	h.srv.lockNotices.Take(fmt.Sprintf("password|%d", h.userID("sam")))
	for range 3 {
		c := &client{h: h}
		_, body := c.do("POST", "/api/auth/login", map[string]string{"username": "sam", "password": testPassword})
		id := between(string(body), `"challenge":"`, `"`)
		for range 4 {
			c.do("POST", "/api/auth/login/mfa", map[string]string{"challenge": id, "code": "x"})
		}
	}
	var n int
	for _, m := range h.taken(fm) {
		if strings.Contains(m.Subject, "Too many wrong codes") {
			n++
		}
	}
	if n != 1 {
		t.Errorf("want one second-factor lock email, got %d", n)
	}
}

func between(s, a, b string) string {
	_, s, _ = strings.Cut(s, a)
	s, _, _ = strings.Cut(s, b)
	return s
}
