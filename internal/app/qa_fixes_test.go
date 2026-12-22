package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Drivestead/drivestead/internal/db/store"
	"github.com/Drivestead/drivestead/internal/mail"
)

// fakeMailer records messages instead of sending them.
type fakeMailer struct {
	mu   sync.Mutex
	msgs []mail.Message
	fail bool
}

func (f *fakeMailer) Send(_ context.Context, _ mail.Settings, m mail.Message) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail {
		return errors.New("smtp down")
	}
	f.msgs = append(f.msgs, m)
	return nil
}

func (f *fakeMailer) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.msgs)
}

func (f *fakeMailer) setFail(v bool) {
	f.mu.Lock()
	f.fail = v
	f.mu.Unlock()
}

var codeRE = regexp.MustCompile(`\b(\d{6})\b`)

// lastCode returns the code in the most recent message.
func (f *fakeMailer) lastCode(t *testing.T) (string, string) {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.msgs) == 0 {
		t.Fatal("no email sent")
	}
	body := f.msgs[len(f.msgs)-1].Body
	m := codeRE.FindStringSubmatch(body)
	if m == nil {
		t.Fatalf("no code in %q", body)
	}
	return m[1], body
}

// withMail turns on email with a recording mailer.
func withMail(t *testing.T, h *harness) *fakeMailer {
	t.Helper()
	fm := &fakeMailer{}
	h.srv.mail = fm
	if err := h.srv.db.W.SetSystemSetting(context.Background(), store.SetSystemSettingParams{
		Key:       settingSMTP,
		Value:     `{"enabled":true,"host":"mail.test","port":25,"tls_mode":"none","from_email":"vet@example.test"}`,
		UpdatedAt: h.srv.unix(),
	}); err != nil {
		t.Fatal(err)
	}
	return fm
}

// advanceSends moves the verification-email throttle's clock forward.
func advanceSends(h *harness, d time.Duration) {
	t := h.srv.verifySends
	t.mu.Lock()
	prev := t.now
	t.now = func() time.Time { return prev().Add(d) }
	t.mu.Unlock()
}

type verifyResp struct {
	Sent        bool   `json:"verification_sent"`
	Unchanged   bool   `json:"unchanged"`
	Pending     bool   `json:"pending"`
	ExpiresIn   int    `json:"expires_in_seconds"`
	ResendAfter int    `json:"resend_after_seconds"`
	SendError   string `json:"send_error"`
	Error       string `json:"error"`
	RetryAfter  int    `json:"retry_after_seconds"`
}

func decodeVerify(t *testing.T, b []byte) verifyResp {
	t.Helper()
	var v verifyResp
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatalf("decode %s: %v", b, err)
	}
	return v
}

func TestEmailVerificationResend(t *testing.T) {
	h := newHarness(t)
	h.user("admin", RoleAdmin)
	alice := h.user("alice", RoleUser)
	fm := withMail(t, h)

	st, b := alice.do("POST", "/api/account/email", map[string]string{"email": "alice@example.com", "password": testPassword})
	v := decodeVerify(t, b)
	if st != 200 || !v.Sent || !v.Pending {
		t.Fatalf("change email: %d %s", st, b)
	}
	if v.ExpiresIn < 590 || v.ExpiresIn > 600 || v.ResendAfter < 59 || v.ResendAfter > 60 {
		t.Errorf("expires_in=%d resend_after=%d, want ~600 and ~60", v.ExpiresIn, v.ResendAfter)
	}
	first, body := fm.lastCode(t)
	if !strings.Contains(body, "expires in 10 minutes") || !strings.Contains(body, "cancels this one") {
		t.Errorf("email should state the expiry and that a new code cancels it: %q", body)
	}

	// An immediate resend (double click) is refused server-side and sends nothing.
	res, rb := alice.req("POST", "/api/account/email/resend", nil, nil)
	if res != http.StatusTooManyRequests {
		t.Fatalf("immediate resend = %d %s, want 429", res, rb)
	}
	if r := decodeVerify(t, rb); r.RetryAfter < 1 || !strings.Contains(r.Error, "wait") || !r.Pending {
		t.Errorf("429 body should give the wait and keep the pending code: %s", rb)
	}
	if fm.count() != 1 {
		t.Fatalf("emails sent = %d, want 1", fm.count())
	}

	// After the cooldown a new code is sent and the old one stops working.
	advanceSends(h, emailCodeCooldown+time.Second)
	st, b = alice.do("POST", "/api/account/email/resend", nil)
	if v := decodeVerify(t, b); st != 200 || !v.Sent || !v.Pending || v.ExpiresIn < 590 {
		t.Fatalf("resend: %d %s", st, b)
	}
	second, _ := fm.lastCode(t)
	if second == first {
		t.Skip("random codes collided; rerun")
	}
	if st, b := alice.do("POST", "/api/account/email/verify", map[string]string{"code": first}); st != 422 || !strings.Contains(string(b), "most recent") {
		t.Errorf("old code after resend: %d %s, want 422", st, b)
	}
	if st, b := alice.do("POST", "/api/account/email/verify", map[string]string{"code": second}); st != 204 {
		t.Fatalf("new code: %d %s", st, b)
	}
	if _, b := alice.do("GET", "/api/account/email/verification", nil); decodeVerify(t, b).Pending {
		t.Errorf("verified address still reports a pending code: %s", b)
	}
	advanceSends(h, emailCodeCooldown+time.Second)
	if st, _ := alice.do("POST", "/api/account/email/resend", nil); st != http.StatusConflict {
		t.Errorf("resend for a verified address = %d, want 409", st)
	}
}

func TestVerificationStatusAfterReload(t *testing.T) {
	h := newHarness(t)
	h.user("admin", RoleAdmin)
	alice := h.user("alice", RoleUser)
	withMail(t, h)
	alice.do("POST", "/api/account/email", map[string]string{"email": "alice@example.com", "password": testPassword})
	st, b := alice.do("GET", "/api/account/email/verification", nil)
	v := decodeVerify(t, b)
	if st != 200 || !v.Pending || v.ExpiresIn < 590 || v.ResendAfter < 1 {
		t.Fatalf("status: %d %s", st, b)
	}
}

func TestVerificationFailedSendKeepsOldCode(t *testing.T) {
	h := newHarness(t)
	h.user("admin", RoleAdmin)
	alice := h.user("alice", RoleUser)
	fm := withMail(t, h)
	alice.do("POST", "/api/account/email", map[string]string{"email": "alice@example.com", "password": testPassword})
	code, _ := fm.lastCode(t)

	fm.setFail(true)
	advanceSends(h, emailCodeCooldown+time.Second)
	st, b := alice.do("POST", "/api/account/email/resend", nil)
	if st != http.StatusServiceUnavailable {
		t.Fatalf("resend with mail down = %d %s, want 503", st, b)
	}
	if v := decodeVerify(t, b); v.RetryAfter < 1 || !v.Pending {
		t.Errorf("failed send should still start the cooldown and keep the old code: %s", b)
	}
	if st, b := alice.do("POST", "/api/account/email/verify", map[string]string{"code": code}); st != 204 {
		t.Errorf("earlier code after a failed resend: %d %s, want 204", st, b)
	}
}

func TestVerificationHourlyCap(t *testing.T) {
	h := newHarness(t)
	h.user("admin", RoleAdmin)
	alice := h.user("alice", RoleUser)
	fm := withMail(t, h)
	alice.do("POST", "/api/account/email", map[string]string{"email": "alice@example.com", "password": testPassword})
	for i := 1; i < emailCodeMaxPerHr; i++ {
		advanceSends(h, emailCodeCooldown+time.Second)
		if st, b := alice.do("POST", "/api/account/email/resend", nil); st != 200 {
			t.Fatalf("send %d: %d %s", i+1, st, b)
		}
	}
	advanceSends(h, emailCodeCooldown+time.Second)
	st, b := alice.do("POST", "/api/account/email/resend", nil)
	if st != http.StatusTooManyRequests {
		t.Fatalf("send over the hourly cap = %d %s, want 429", st, b)
	}
	if v := decodeVerify(t, b); v.RetryAfter <= int(emailCodeCooldown/time.Second) {
		t.Errorf("hourly cap should wait for the window, got %ds", v.RetryAfter)
	}
	if fm.count() != emailCodeMaxPerHr {
		t.Errorf("emails = %d, want %d", fm.count(), emailCodeMaxPerHr)
	}
	advanceSends(h, emailCodeMaxWindow)
	if st, b := alice.do("POST", "/api/account/email/resend", nil); st != 200 {
		t.Errorf("after the window: %d %s", st, b)
	}
}

// Changing the address also sends a code, so it shares the cooldown: a
// signed-in account can't be used to mail-bomb arbitrary addresses.
func TestEmailChangeSharesCooldown(t *testing.T) {
	h := newHarness(t)
	h.user("admin", RoleAdmin)
	alice := h.user("alice", RoleUser)
	fm := withMail(t, h)
	alice.do("POST", "/api/account/email", map[string]string{"email": "a@example.com", "password": testPassword})
	oldCode, _ := fm.lastCode(t)
	st, b := alice.do("POST", "/api/account/email", map[string]string{"email": "b@example.com", "password": testPassword})
	v := decodeVerify(t, b)
	if st != 200 || v.Sent || v.SendError == "" || v.ResendAfter < 1 || v.Pending {
		t.Fatalf("second change inside the cooldown: %d %s", st, b)
	}
	if fm.count() != 1 {
		t.Errorf("emails = %d, want 1", fm.count())
	}
	// The code for the old address must not verify the new one.
	if st, _ := alice.do("POST", "/api/account/email/verify", map[string]string{"code": oldCode}); st != 422 {
		t.Errorf("old address's code verified the new address: %d", st)
	}
	// Saving the same address again reports it as unchanged, not as "email isn't configured".
	_, b = alice.do("POST", "/api/account/email", map[string]string{"email": "b@example.com", "password": testPassword})
	if v := decodeVerify(t, b); !v.Unchanged {
		t.Errorf("same address: %s, want unchanged", b)
	}
}

func TestVerifyTooManyTries(t *testing.T) {
	h := newHarness(t)
	h.user("admin", RoleAdmin)
	alice := h.user("alice", RoleUser)
	fm := withMail(t, h)
	alice.do("POST", "/api/account/email", map[string]string{"email": "alice@example.com", "password": testPassword})
	code, _ := fm.lastCode(t)
	wrong := "000000"
	if code == wrong {
		wrong = "111111"
	}
	var last []byte
	for i := 0; i < challengeMaxTry; i++ {
		_, last = alice.do("POST", "/api/account/email/verify", map[string]string{"code": wrong})
	}
	if !strings.Contains(string(last), "too many") {
		t.Errorf("last wrong try: %s, want 'too many'", last)
	}
	if st, _ := alice.do("POST", "/api/account/email/verify", map[string]string{"code": code}); st != 422 {
		t.Errorf("right code after the attempt limit = %d, want 422", st)
	}
}

func TestAuthConfigCodeTTL(t *testing.T) {
	h := newHarness(t)
	c := &client{h: h}
	_, b := c.do("GET", "/api/auth/config", nil)
	var cfg struct {
		TTL int `json:"email_code_ttl_seconds"`
	}
	json.Unmarshal(b, &cfg)
	if cfg.TTL != int(challengeTTL/time.Second) {
		t.Errorf("email_code_ttl_seconds = %d, want %d", cfg.TTL, int(challengeTTL/time.Second))
	}
}

func TestLastAdminGuard(t *testing.T) {
	h := newHarness(t)
	admin := h.user("admin", RoleAdmin)
	h.user("bob", RoleUser)
	ctx := context.Background()
	me, _ := h.srv.db.R.GetUserByUsername(ctx, "admin")
	bob, _ := h.srv.db.R.GetUserByUsername(ctx, "bob")

	wantLastAdmin := func(what string, st int, b []byte) {
		t.Helper()
		var e struct {
			Code string `json:"code"`
		}
		json.Unmarshal(b, &e)
		if st != http.StatusConflict || e.Code != "last_admin" {
			t.Errorf("%s: %d %s, want 409 last_admin", what, st, b)
		}
	}
	st, b := admin.do("PATCH", fmt.Sprintf("/api/admin/users/%d", me.ID), map[string]string{"role": "user"})
	wantLastAdmin("demote only admin", st, b)
	st, b = admin.do("PATCH", fmt.Sprintf("/api/admin/users/%d", me.ID), map[string]bool{"disabled": true})
	wantLastAdmin("disable only admin", st, b)
	if u, _ := h.srv.db.R.GetUserByID(ctx, me.ID); u.Role != RoleAdmin || u.DisabledAt != nil {
		t.Fatalf("only admin changed: role=%s disabled=%v", u.Role, u.DisabledAt != nil)
	}

	// The statements themselves refuse, whatever the handler checked first.
	if n, _ := h.srv.db.W.SetUserRole(ctx, store.SetUserRoleParams{Role: RoleUser, Now: h.srv.unix(), ID: me.ID}); n != 0 {
		t.Error("SetUserRole demoted the last admin")
	}
	now := h.srv.unix()
	if n, _ := h.srv.db.W.SetUserDisabled(ctx, store.SetUserDisabledParams{DisabledAt: &now, Now: now, ID: me.ID}); n != 0 {
		t.Error("SetUserDisabled disabled the last admin")
	}
	if n, _ := h.srv.db.W.DeleteUser(ctx, me.ID); n != 0 {
		t.Error("DeleteUser deleted the last admin")
	}
	// Ordinary users are unaffected.
	if n, _ := h.srv.db.W.SetUserDisabled(ctx, store.SetUserDisabledParams{DisabledAt: &now, Now: now, ID: bob.ID}); n != 1 {
		t.Error("disabling a regular user was refused")
	}

	// With a second admin, one of them may step down.
	if st, b := admin.do("PATCH", fmt.Sprintf("/api/admin/users/%d", bob.ID), map[string]any{"role": "admin", "disabled": false}); st != 200 {
		t.Fatalf("promote bob: %d %s", st, b)
	}
	if st, b := admin.do("PATCH", fmt.Sprintf("/api/admin/users/%d", me.ID), map[string]string{"role": "user"}); st != 200 {
		t.Fatalf("demote self with another admin: %d %s", st, b)
	}
}

// Two admins demoting each other at the same moment must not both succeed.
func TestLastAdminGuardConcurrent(t *testing.T) {
	h := newHarness(t)
	a := h.user("alpha", RoleAdmin)
	b := h.user("bravo", RoleAdmin)
	ctx := context.Background()
	ua, _ := h.srv.db.R.GetUserByUsername(ctx, "alpha")
	ub, _ := h.srv.db.R.GetUserByUsername(ctx, "bravo")
	var wg sync.WaitGroup
	results := make([]int, 2)
	for i, tc := range []struct {
		c  *client
		id int64
	}{{a, ub.ID}, {b, ua.ID}} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i], _ = tc.c.do("PATCH", fmt.Sprintf("/api/admin/users/%d", tc.id), map[string]string{"role": "user"})
		}()
	}
	wg.Wait()
	n, err := h.srv.db.R.CountActiveAdmins(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if n < 1 {
		t.Fatalf("no admin left after concurrent demotions (statuses %v)", results)
	}
}
