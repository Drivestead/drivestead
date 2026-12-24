package app

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Drivestead/drivestead/internal/auth"
)

func TestAdminPagesNeedASecondFactor(t *testing.T) {
	h := newHarness(t, map[string]string{"DRIVESTEAD_REQUIRE_ADMIN_2FA": "true"})
	admin := h.user("admin", RoleAdmin)
	bob := h.user("bob", RoleUser)

	needs := func(c *client) bool {
		_, b := c.do("GET", "/api/auth/me", nil)
		var me struct {
			Needs bool `json:"admin_needs_2fa"`
		}
		json.Unmarshal(b, &me)
		return me.Needs
	}
	refused := func(why, method, path string) {
		t.Helper()
		if st, b := admin.do(method, path, nil); st != http.StatusForbidden || !strings.Contains(string(b), codeAdmin2FARequired) {
			t.Errorf("%s: %s %s = %d %s", why, method, path, st, b)
		}
	}
	refused("password only", "GET", "/api/admin/users")
	refused("password only", "GET", "/api/admin/audit")
	refused("password only", "POST", "/api/admin/backups")
	if !needs(admin) || needs(bob) {
		t.Error("admin_needs_2fa is wrong")
	}
	if st, _ := admin.do("GET", "/api/vehicles", nil); st != 200 {
		t.Errorf("the rest of the app must keep working: %d", st)
	}

	// Only the way the session started counts, not that a passkey exists.
	setMethod := func(m string) {
		t.Helper()
		if _, err := h.srv.db.Write.Exec("UPDATE sessions SET auth_method = ?", m); err != nil {
			t.Fatal(err)
		}
	}
	setMethod(authMethodDevice)
	refused("remembered device", "GET", "/api/admin/users")
	for _, m := range []string{authMethodPasskey, "oidc", "saml"} {
		setMethod(m)
		if st, b := admin.do("GET", "/api/admin/users", nil); st != 200 {
			t.Errorf("%s sign-in: %d %s", m, st, b)
		}
		if st, _ := bob.do("GET", "/api/admin/users", nil); st != http.StatusForbidden {
			t.Errorf("%s sign-in made a user an admin: %d", m, st)
		}
	}
	setMethod("password")

	// Turning two-factor on opens the pages in the same session.
	_, b := admin.do("POST", "/api/account/mfa/totp/begin", map[string]string{"password": testPassword})
	var en struct{ Enrollment, Secret string }
	json.Unmarshal(b, &en)
	code, _ := auth.TOTPCode(en.Secret, time.Now())
	if st, b := admin.do("POST", "/api/account/mfa/totp/confirm", map[string]string{"enrollment": en.Enrollment, "code": code}); st != 200 {
		t.Fatalf("confirm: %d %s", st, b)
	}
	if st, b := admin.do("GET", "/api/admin/users", nil); st != 200 || needs(admin) {
		t.Errorf("with two-factor: %d %s", st, b)
	}
	if st, b := admin.do("POST", "/api/account/mfa/disable", map[string]string{"password": testPassword}); st != 200 && st != 204 {
		t.Fatalf("disable: %d %s", st, b)
	}
	refused("two-factor turned off again", "GET", "/api/admin/users")
}
