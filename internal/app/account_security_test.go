package app

// Account security tests: re-authentication, single sign-on linking and
// account deletion.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/Drivestead/drivestead/internal/auth"
	"github.com/Drivestead/drivestead/internal/db/store"
)

// sessionFor signs a client in as userID with a session created at
// createdAt (unix seconds), bypassing the login form. Used for SSO-only
// accounts, which have no password to log in with.
func (h *harness) sessionFor(userID, createdAt int64) *client {
	h.t.Helper()
	tok, csrf := auth.RandomToken(32), auth.RandomToken(32)
	now := h.srv.unix()
	if err := h.srv.db.W.CreateSession(context.Background(), store.CreateSessionParams{
		TokenHash: auth.HashToken(tok), UserID: userID, CsrfToken: csrf, AuthMethod: "oidc",
		CreatedAt: createdAt, LastSeenAt: now, ExpiresAt: now + 3600,
	}); err != nil {
		h.t.Fatal(err)
	}
	jar, _ := cookiejar.New(nil)
	u, _ := url.Parse(h.url)
	jar.SetCookies(u, []*http.Cookie{{Name: h.srv.cfg.CookieName(), Value: tok, Path: "/"}})
	return &client{h: h, http: &http.Client{Jar: jar}, csrf: csrf}
}

// An SSO-only account needs a fresh sign-in to set a local password.
func TestSSOOnlyAccountNeedsFreshSessionToSetPassword(t *testing.T) {
	h := newHarness(t)
	h.user("admin", RoleAdmin)
	u, err := h.srv.CreateUser(context.Background(), "ssouser", "", "", RoleUser)
	if err != nil {
		t.Fatal(err)
	}
	body := map[string]string{"current_password": "", "new_password": "attacker chosen passphrase"}

	stale := h.sessionFor(u.ID, h.srv.unix()-3600) // stolen hour-old session
	if st, b := stale.do("POST", "/api/account/password", body); st != http.StatusForbidden {
		t.Fatalf("stale SSO session set a password: %d %s", st, b)
	}
	got, _ := h.srv.db.R.GetUserByID(context.Background(), u.ID)
	if got.PasswordHash != auth.NoPassword {
		t.Fatal("password was set")
	}

	fresh := h.sessionFor(u.ID, h.srv.unix()-60) // just signed in through the IdP
	if st, b := fresh.do("POST", "/api/account/password", body); st != http.StatusNoContent {
		t.Fatalf("fresh SSO session could not set a password: %d %s", st, b)
	}
}

// Password re-entry for sensitive changes is rate limited.
func TestReauthIsRateLimited(t *testing.T) {
	h := newHarness(t)
	h.user("admin", RoleAdmin)
	alice := h.user("alice", RoleUser)
	for i := 0; i < 6; i++ {
		st, _ := alice.do("POST", "/api/account/username", map[string]string{"username": "alice2", "password": fmt.Sprintf("wrong guess number %d", i)})
		if st != http.StatusUnprocessableEntity {
			t.Fatalf("attempt %d: status %d", i, st)
		}
	}
	// Locked now, even with the right password.
	if st, b := alice.do("POST", "/api/account/username", map[string]string{"username": "alice2", "password": testPassword}); st != http.StatusTooManyRequests {
		t.Fatalf("after 6 failures: %d %s, want 429", st, b)
	}
	// The same limiter guards every re-authenticated endpoint.
	if st, _ := alice.do("POST", "/api/account/mfa/totp/begin", map[string]string{"password": testPassword}); st != http.StatusTooManyRequests {
		t.Fatalf("TOTP begin while locked: %d, want 429", st)
	}
}

// Re-saving the same email address keeps email sign-in codes on.
func TestUnchangedEmailKeepsEmailMFA(t *testing.T) {
	h := newHarness(t)
	h.user("admin", RoleAdmin)
	alice := h.user("alice", RoleUser)
	ctx := context.Background()
	u, _ := h.srv.db.R.GetUserByUsername(ctx, "alice")
	email := "alice@example.com"
	if err := h.srv.db.W.UpdateUserEmail(ctx, store.UpdateUserEmailParams{Email: &email, Now: h.srv.unix(), ID: u.ID}); err != nil {
		t.Fatal(err)
	}
	if err := h.srv.db.W.MarkEmailVerified(ctx, store.MarkEmailVerifiedParams{Now: ptrI(h.srv.unix()), ID: u.ID, Email: &email}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.srv.setMFA(ctx, u.ID, "email", nil); err != nil {
		t.Fatal(err)
	}
	if st, b := alice.do("POST", "/api/account/email", map[string]string{"email": "Alice@Example.com", "password": testPassword}); st != 200 {
		t.Fatalf("same email: %d %s", st, b)
	}
	got, _ := h.srv.db.R.GetUserByID(ctx, u.ID)
	if got.MfaMethod != "email" || got.EmailVerifiedAt == nil {
		t.Fatalf("mfa=%s verified=%v, want email MFA kept", got.MfaMethod, got.EmailVerifiedAt != nil)
	}
}

// Deleting a user removes their photos and receipts from disk.
func TestDeleteUserRemovesFiles(t *testing.T) {
	h := newHarness(t)
	admin := h.user("admin", RoleAdmin)
	alice := h.user("alice", RoleUser)
	veh := alice.mustID("POST", "/api/vehicles", map[string]any{"make": "Mazda", "model": "MX-5", "odometer_unit": "mi"})
	st, b := alice.upload(fmt.Sprintf("/api/vehicles/%d/attachments", veh), "car.png", pngBytes(t))
	if st != 201 {
		t.Fatalf("upload: %d %s", st, b)
	}
	var att struct {
		ID int64 `json:"id"`
	}
	json.Unmarshal(b, &att)
	u, _ := h.srv.db.R.GetUserByUsername(context.Background(), "alice")
	a, err := h.srv.db.R.GetAttachment(context.Background(), store.GetAttachmentParams{ID: att.ID, UserID: u.ID})
	if err != nil {
		t.Fatal(err)
	}
	file, _ := h.srv.filePath(a.StorageKey, false)
	thumb, _ := h.srv.filePath(a.StorageKey, true)
	for _, p := range []string{file, thumb} {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("upload not on disk: %v", err)
		}
	}
	if st, b := admin.do("DELETE", fmt.Sprintf("/api/admin/users/%d", u.ID), nil); st != http.StatusNoContent {
		t.Fatalf("delete user: %d %s", st, b)
	}
	for _, p := range []string{file, thumb} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("%s still on disk after the user was deleted (err=%v)", p, err)
		}
	}
}

// Linking an SSO identity requires a same-origin navigation.
func TestSSOLinkRequiresSameOriginNavigation(t *testing.T) {
	h := newHarness(t)
	alice := h.user("alice", RoleAdmin)
	h.srv.cfg.OIDC.Issuer = "https://idp.invalid" // enabled; discovery is never reached here
	noRedirect := *alice.http
	noRedirect.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	for _, hdr := range []map[string]string{
		{"Sec-Fetch-Site": "cross-site"},
		{"Sec-Fetch-Site": "same-site"},
		{}, // no Sec-Fetch-Site and no Referer
		{"Referer": "https://evil.example/page"},
	} {
		r, _ := http.NewRequest("GET", h.url+"/api/auth/oidc/login?link=1", nil)
		for k, v := range hdr {
			r.Header.Set(k, v)
		}
		res, err := noRedirect.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		loc := res.Header.Get("Location")
		if res.StatusCode != http.StatusSeeOther || !strings.Contains(loc, "sso_error=Start+linking") {
			t.Errorf("headers %v: %d %s, want refusal", hdr, res.StatusCode, loc)
		}
	}
}

// Link-by-username never targets admins or already-linked accounts.
func TestLinkByUsernameRefusesAdminsAndLinkedAccounts(t *testing.T) {
	h := newHarness(t)
	h.user("admin", RoleAdmin)
	h.user("alice", RoleUser)
	ctx := context.Background()
	admin, _ := h.srv.db.R.GetUserByUsername(ctx, "admin")
	alice, _ := h.srv.db.R.GetUserByUsername(ctx, "alice")
	if err := h.srv.usernameLinkAllowed(ctx, admin, "oidc"); err == nil {
		t.Error("admin account was linkable by username")
	}
	if err := h.srv.usernameLinkAllowed(ctx, alice, "oidc"); err != nil {
		t.Errorf("plain account: %v", err)
	}
	if err := h.srv.db.W.CreateIdentity(ctx, store.CreateIdentityParams{UserID: alice.ID, Provider: "oidc", Issuer: "https://idp", Subject: "a", CreatedAt: 1}); err != nil {
		t.Fatal(err)
	}
	if err := h.srv.usernameLinkAllowed(ctx, alice, "oidc"); err == nil {
		t.Error("already-linked account got a second identity by username")
	}
}

// Admin user edits are validated as a whole before anything is written.
func TestAdminUpdateUserIsAllOrNothing(t *testing.T) {
	h := newHarness(t)
	admin := h.user("admin", RoleAdmin)
	h.user("bob", RoleAdmin)
	bob, _ := h.srv.db.R.GetUserByUsername(context.Background(), "bob")
	st, b := admin.do("PATCH", fmt.Sprintf("/api/admin/users/%d", bob.ID), map[string]any{"role": "user", "password": "short"})
	if st != http.StatusUnprocessableEntity {
		t.Fatalf("got %d %s", st, b)
	}
	got, _ := h.srv.db.R.GetUserByID(context.Background(), bob.ID)
	if got.Role != RoleAdmin {
		t.Fatal("role changed although the request was rejected")
	}
}
