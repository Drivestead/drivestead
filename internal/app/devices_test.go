package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// fakeClock makes the server's clock adjustable from tests without racing
// handler goroutines.
func (h *harness) fakeClock() *atomic.Int64 {
	var off atomic.Int64
	base := time.Now()
	h.srv.now = func() time.Time { return base.Add(time.Duration(off.Load())) }
	return &off
}

func advance(off *atomic.Int64, d time.Duration) { off.Add(int64(d)) }

// loginRemember signs name in with "Keep me signed in on this device".
func (h *harness) loginRemember(name string) *client {
	h.t.Helper()
	jar, _ := cookiejar.New(nil)
	c := &client{h: h, http: &http.Client{Jar: jar}}
	st, body := c.do("POST", "/api/auth/login", map[string]any{"username": name, "password": testPassword, "remember": true})
	if st != 200 {
		h.t.Fatalf("login %s: %d %s", name, st, body)
	}
	c.refreshCSRF()
	return c
}

func (c *client) refreshCSRF() {
	c.h.t.Helper()
	var me struct {
		CSRF string `json:"csrf_token"`
	}
	_, body := c.do("GET", "/api/auth/me", nil)
	json.Unmarshal(body, &me)
	c.csrf = me.CSRF
}

// deviceToken returns the device cookie the client's browser would send to
// the resume endpoint ("" if none).
func (c *client) deviceToken() string {
	u, _ := url.Parse(c.h.url + c.h.srv.cfg.DeviceCookiePath())
	for _, ck := range c.http.Jar.Cookies(u) {
		if ck.Name == c.h.srv.cfg.DeviceCookieName() {
			return ck.Value
		}
	}
	return ""
}

func (c *client) resume() (int, []byte) {
	c.h.t.Helper()
	st, b := c.do("POST", "/api/auth/device/resume", nil)
	if st == 200 {
		var out struct {
			CSRF string `json:"csrf_token"`
		}
		json.Unmarshal(b, &out)
		c.csrf = out.CSRF
	}
	return st, b
}

// withDeviceToken is a fresh browser holding only a copied device token.
func (h *harness) withDeviceToken(tok string) *client {
	jar, _ := cookiejar.New(nil)
	u, _ := url.Parse(h.url + h.srv.cfg.DeviceCookiePath())
	jar.SetCookies(u, []*http.Cookie{{Name: h.srv.cfg.DeviceCookieName(), Value: tok, Path: h.srv.cfg.DeviceCookiePath()}})
	return &client{h: h, http: &http.Client{Jar: jar}}
}

type devicesResp struct {
	Enabled bool        `json:"enabled"`
	Devices []deviceDTO `json:"devices"`
}

func (c *client) devices() devicesResp {
	c.h.t.Helper()
	st, b := c.do("GET", "/api/account/devices", nil)
	if st != 200 {
		c.h.t.Fatalf("list devices: %d %s", st, b)
	}
	var out devicesResp
	json.Unmarshal(b, &out)
	return out
}

func TestRememberDeviceResumesAfterSessionLapses(t *testing.T) {
	h := newHarness(t)
	clock := h.fakeClock()
	h.user("admin", RoleAdmin)
	h.srv.CreateUser(context.Background(), "alice", testPassword, "", RoleUser)
	phone := h.loginRemember("alice")

	tok := phone.deviceToken()
	if len(tok) < 40 {
		t.Fatalf("no device cookie after remembered sign-in: %q", tok)
	}
	// The device cookie is scoped to the resume path: other requests never carry it.
	root, _ := url.Parse(h.url + "/api/vehicles")
	for _, ck := range phone.http.Jar.Cookies(root) {
		if ck.Name == h.srv.cfg.DeviceCookieName() {
			t.Fatal("device cookie is sent outside /api/auth/device")
		}
	}
	d := phone.devices()
	if !d.Enabled || len(d.Devices) != 1 || !d.Devices[0].Current {
		t.Fatalf("device list: %+v", d)
	}

	// 8 days idle: the session is gone, the device is not.
	advance(clock, 8*24*time.Hour)
	if st, _ := phone.do("GET", "/api/vehicles", nil); st != 401 {
		t.Fatalf("session should have lapsed: %d", st)
	}
	st, b := phone.resume()
	if st != 200 || !strings.Contains(string(b), `"username":"alice"`) {
		t.Fatalf("resume: %d %s", st, b)
	}
	if st, b := phone.do("POST", "/api/vehicles", map[string]any{"make": "Ford", "model": "F-150", "odometer_unit": "mi"}); st != 201 {
		t.Fatalf("resumed session can't write (CSRF token from resume): %d %s", st, b)
	}
	var me struct {
		Method string `json:"auth_method"`
	}
	_, b = phone.do("GET", "/api/auth/me", nil)
	json.Unmarshal(b, &me)
	if me.Method != authMethodDevice {
		t.Errorf("auth_method = %q, want device", me.Method)
	}
	if nt := phone.deviceToken(); nt == "" || nt == tok {
		t.Error("device token was not rotated on resume")
	}
}

func TestNoRememberNoResume(t *testing.T) {
	h := newHarness(t)
	h.user("admin", RoleAdmin)
	alice := h.user("alice", RoleUser)
	if alice.deviceToken() != "" {
		t.Fatal("device cookie set without opting in")
	}
	if st, _ := alice.resume(); st != 401 {
		t.Fatalf("resume without a device: %d", st)
	}
	if n := len(alice.devices().Devices); n != 0 {
		t.Fatalf("devices = %d", n)
	}
}

func TestRememberDeviceDisabledByConfig(t *testing.T) {
	h := newHarness(t)
	h.user("admin", RoleAdmin)
	h.srv.CreateUser(context.Background(), "alice", testPassword, "", RoleUser)
	h.srv.cfg.RememberDevice = false
	c := h.loginRemember("alice")
	if c.deviceToken() != "" {
		t.Fatal("device trusted while the feature is off")
	}
}

func TestStolenDeviceTokenIsDetectedAndRevoked(t *testing.T) {
	h := newHarness(t)
	clock := h.fakeClock()
	h.user("admin", RoleAdmin)
	h.srv.CreateUser(context.Background(), "alice", testPassword, "", RoleUser)
	phone := h.loginRemember("alice")
	copied := phone.deviceToken() // an attacker copies the cookie

	advance(clock, 8*24*time.Hour)
	if st, b := phone.resume(); st != 200 { // the owner resumes: token rotates
		t.Fatalf("resume: %d %s", st, b)
	}
	advance(clock, 5*time.Minute)
	thief := h.withDeviceToken(copied)
	if st, _ := thief.resume(); st != 401 {
		t.Fatalf("stale copied token accepted: %d", st)
	}
	// The device is revoked, which ends the owner's session too, and the
	// event is audited.
	if st, _ := phone.do("GET", "/api/vehicles", nil); st != 401 {
		t.Errorf("device session survived token reuse: %d", st)
	}
	if st, _ := phone.resume(); st != 401 {
		t.Errorf("revoked device still resumes: %d", st)
	}
	var n int
	h.srv.db.Read.QueryRow(`SELECT count(*) FROM auth_events WHERE event = 'device_token_reuse'`).Scan(&n)
	if n != 1 {
		t.Errorf("reuse audit events = %d", n)
	}
}

func TestRotationOverlapAllowsConcurrentRequests(t *testing.T) {
	h := newHarness(t)
	clock := h.fakeClock()
	h.user("admin", RoleAdmin)
	h.srv.CreateUser(context.Background(), "alice", testPassword, "", RoleUser)
	phone := h.loginRemember("alice")
	old := phone.deviceToken()
	advance(clock, 8*24*time.Hour)
	if st, _ := phone.resume(); st != 200 {
		t.Fatal("first resume failed")
	}
	rotated := phone.deviceToken()
	advance(clock, 30*time.Second)
	// A second request that left with the old token before the rotation landed.
	late := h.withDeviceToken(old)
	if st, b := late.resume(); st != 200 {
		t.Fatalf("overlapping resume refused: %d %s", st, b)
	}
	if late.deviceToken() != old {
		t.Error("overlapping resume should not rotate again")
	}
	if st, _ := phone.do("GET", "/api/vehicles", nil); st != 200 {
		t.Error("owner's session ended by an overlapping request")
	}
	if phone.deviceToken() != rotated {
		t.Error("owner's token changed")
	}
}

func TestDeviceExpiry(t *testing.T) {
	h := newHarness(t)
	clock := h.fakeClock()
	h.user("admin", RoleAdmin)
	h.srv.CreateUser(context.Background(), "alice", testPassword, "", RoleUser)

	idle := h.loginRemember("alice")
	tok := idle.deviceToken()
	advance(clock, 91*24*time.Hour)
	if st, _ := h.withDeviceToken(tok).resume(); st != 401 {
		t.Fatalf("idle-expired device resumed: %d", st)
	}

	// Used regularly, a device still ends at the absolute limit.
	busy := h.loginRemember("alice")
	for range 13 { // resume every 29 days: 377 days in all
		advance(clock, 29*24*time.Hour)
		if st, _ := busy.resume(); st != 200 {
			busy = nil
			break
		}
	}
	if busy != nil {
		t.Fatal("device outlived DRIVESTEAD_DEVICE_MAX_LIFETIME")
	}
}

func TestResumedSessionGetsNoStepUpGrace(t *testing.T) {
	h := newHarness(t)
	clock := h.fakeClock()
	h.user("admin", RoleAdmin)
	admin := h.loginRemember("admin")
	var st struct {
		Active bool `json:"active"`
	}
	_, b := admin.do("GET", "/api/admin/step-up", nil)
	json.Unmarshal(b, &st)
	if !st.Active {
		t.Fatal("a fresh password sign-in should count as step-up")
	}
	advance(clock, 8*24*time.Hour)
	if code, b := admin.resume(); code != 200 {
		t.Fatalf("resume: %d %s", code, b)
	}
	_, b = admin.do("GET", "/api/admin/step-up", nil)
	json.Unmarshal(b, &st)
	if st.Active {
		t.Fatal("a session resumed from a device must not count as a fresh sign-in")
	}
	code, b := admin.do("POST", "/api/admin/users", map[string]any{"username": "carol", "password": testPassword, "role": "user"})
	wantStepUp(t, "create user from resumed session", code, b)
	if code, b := admin.do("POST", "/api/admin/step-up", map[string]string{"password": testPassword}); code != 200 {
		t.Fatalf("step-up with password: %d %s", code, b)
	}
	if code, b := admin.do("POST", "/api/admin/users", map[string]any{"username": "carol", "password": testPassword, "role": "user"}); code != 201 {
		t.Fatalf("create user after step-up: %d %s", code, b)
	}
}

func TestPasswordChangeRevokesOtherDevices(t *testing.T) {
	h := newHarness(t)
	clock := h.fakeClock()
	h.user("admin", RoleAdmin)
	h.srv.CreateUser(context.Background(), "alice", testPassword, "", RoleUser)
	phone := h.loginRemember("alice")
	laptop := h.loginRemember("alice")
	if n := len(laptop.devices().Devices); n != 2 {
		t.Fatalf("devices = %d", n)
	}
	if st, b := laptop.do("POST", "/api/account/password", map[string]string{"current_password": testPassword, "new_password": "another long passphrase"}); st != 204 {
		t.Fatalf("password change: %d %s", st, b)
	}
	if st, _ := phone.do("GET", "/api/vehicles", nil); st != 401 {
		t.Error("other device's session survived a password change")
	}
	if st, _ := phone.resume(); st != 401 {
		t.Error("other device can still resume after a password change")
	}
	d := laptop.devices().Devices
	if len(d) != 1 || !d[0].Current {
		t.Fatalf("the device that changed the password should stay: %+v", d)
	}
	advance(clock, 8*24*time.Hour)
	if st, _ := laptop.resume(); st != 200 {
		t.Error("current device stopped resuming after its own password change")
	}
}

func TestSignOutOthersRevokesDevices(t *testing.T) {
	h := newHarness(t)
	h.user("admin", RoleAdmin)
	h.srv.CreateUser(context.Background(), "alice", testPassword, "", RoleUser)
	phone := h.loginRemember("alice")
	desk := h.login("alice") // not remembered
	st, b := desk.do("POST", "/api/account/sessions/revoke-others", map[string]string{"password": testPassword})
	if st != 200 || !strings.Contains(string(b), `"devices_revoked":1`) {
		t.Fatalf("revoke others: %d %s", st, b)
	}
	if st, _ := phone.resume(); st != 401 {
		t.Error("phone still resumes after sign out other sessions")
	}
}

func TestRevokeDevice(t *testing.T) {
	h := newHarness(t)
	h.user("admin", RoleAdmin)
	h.srv.CreateUser(context.Background(), "alice", testPassword, "", RoleUser)
	bob := h.user("bob", RoleUser)
	phone := h.loginRemember("alice")
	laptop := h.loginRemember("alice")

	var phoneID, laptopID int64
	for _, d := range laptop.devices().Devices {
		if d.Current {
			laptopID = d.ID
		} else {
			phoneID = d.ID
		}
	}
	// Another user can neither rename nor revoke it.
	if st, _ := bob.do("PATCH", fmt.Sprintf("/api/account/devices/%d", phoneID), map[string]string{"name": "pwned"}); st != 404 {
		t.Errorf("cross-user rename: %d", st)
	}
	if st, _ := bob.do("DELETE", fmt.Sprintf("/api/account/devices/%d", phoneID), map[string]string{"password": testPassword}); st != 404 {
		t.Errorf("cross-user revoke: %d", st)
	}
	if st, _ := laptop.do("PATCH", fmt.Sprintf("/api/account/devices/%d", phoneID), map[string]string{"name": "Alex's iPhone"}); st != 204 {
		t.Errorf("rename: %d", st)
	}
	if st, _ := laptop.do("PATCH", fmt.Sprintf("/api/account/devices/%d", phoneID), map[string]string{"name": "bad\nname"}); st != 422 {
		t.Errorf("control characters accepted in name: %d", st)
	}

	// Revoking the phone from the laptop ends the phone's session at once.
	if st, _ := laptop.do("DELETE", fmt.Sprintf("/api/account/devices/%d", phoneID), map[string]string{"password": testPassword}); st != 204 {
		t.Fatalf("revoke: %d", st)
	}
	if st, _ := phone.do("GET", "/api/vehicles", nil); st != 401 {
		t.Error("revoked device's session survived")
	}
	// Revoking the current device keeps the current session but stops resume.
	if st, _ := laptop.do("DELETE", fmt.Sprintf("/api/account/devices/%d", laptopID), map[string]string{"password": testPassword}); st != 204 {
		t.Fatalf("revoke current: %d", st)
	}
	if st, _ := laptop.do("GET", "/api/vehicles", nil); st != 200 {
		t.Error("revoking this device signed this session out")
	}
	if laptop.deviceToken() != "" {
		t.Error("device cookie not cleared after revoking this device")
	}
}

func TestRevokeAllDevicesKeepsCurrentSession(t *testing.T) {
	h := newHarness(t)
	h.user("admin", RoleAdmin)
	h.srv.CreateUser(context.Background(), "alice", testPassword, "", RoleUser)
	phone := h.loginRemember("alice")
	laptop := h.loginRemember("alice")
	if st, b := laptop.do("POST", "/api/account/devices/revoke-all", map[string]string{"password": testPassword}); st != 200 || !strings.Contains(string(b), `"revoked":2`) {
		t.Fatalf("revoke all: %d %s", st, b)
	}
	if st, _ := laptop.do("GET", "/api/vehicles", nil); st != 200 {
		t.Error("current session ended")
	}
	if st, _ := phone.do("GET", "/api/vehicles", nil); st != 401 {
		t.Error("other device session survived revoke all")
	}
}

func TestLogoutForgetsDevice(t *testing.T) {
	h := newHarness(t)
	h.user("admin", RoleAdmin)
	h.srv.CreateUser(context.Background(), "alice", testPassword, "", RoleUser)
	phone := h.loginRemember("alice")
	tok := phone.deviceToken()
	if st, _ := phone.do("POST", "/api/auth/logout", nil); st != 204 {
		t.Fatal("logout failed")
	}
	if st, _ := h.withDeviceToken(tok).resume(); st != 401 {
		t.Error("device still resumes after signing out on it")
	}
}

func TestAdminDisableRevokesDevices(t *testing.T) {
	h := newHarness(t)
	h.user("first", RoleAdmin)
	admin := h.loginRemember("first")
	h.srv.CreateUser(context.Background(), "alice", testPassword, "", RoleUser)
	phone := h.loginRemember("alice")
	tok := phone.deviceToken()
	u, _ := h.srv.db.R.GetUserByUsername(context.Background(), "alice")
	if st, b := admin.do("PATCH", fmt.Sprintf("/api/admin/users/%d", u.ID), map[string]any{"disabled": true}); st != 200 && st != 204 {
		t.Fatalf("disable: %d %s", st, b)
	}
	if st, _ := h.withDeviceToken(tok).resume(); st != 401 {
		t.Error("disabled user's device resumed")
	}
	var n int
	h.srv.db.Read.QueryRow(`SELECT count(*) FROM trusted_devices WHERE user_id = ?`, u.ID).Scan(&n)
	if n != 0 {
		t.Errorf("devices left after disable: %d", n)
	}
}

func TestDeviceCookieAttributes(t *testing.T) {
	h := newHarness(t)
	h.user("admin", RoleAdmin)
	h.srv.CreateUser(context.Background(), "alice", testPassword, "", RoleUser)
	r, _ := http.NewRequest("POST", h.url+"/api/auth/login", strings.NewReader(`{"username":"alice","password":"`+testPassword+`","remember":true}`))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Origin", h.url)
	res, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	setCookies := res.Header.Values("Set-Cookie")
	var dev string
	for _, sc := range setCookies {
		if strings.HasPrefix(sc, h.srv.cfg.DeviceCookieName()+"=") {
			dev = sc
		}
	}
	for _, want := range []string{"Path=/api/auth/device", "HttpOnly", "SameSite=Strict", "Max-Age=7776000"} {
		if !strings.Contains(dev, want) {
			t.Errorf("device cookie %q lacks %s", dev, want)
		}
	}
}

func TestResumeRefusesCrossOrigin(t *testing.T) {
	h := newHarness(t)
	h.user("admin", RoleAdmin)
	h.srv.CreateUser(context.Background(), "alice", testPassword, "", RoleUser)
	phone := h.loginRemember("alice")
	st, _ := phone.req("POST", "/api/auth/device/resume", nil, func(r *http.Request) {
		r.Header.Set("Origin", "https://evil.example")
	})
	if st != http.StatusForbidden {
		t.Fatalf("cross-origin resume: %d", st)
	}
}

func TestDeviceNameFromUA(t *testing.T) {
	for ua, want := range map[string]string{
		"Mozilla/5.0 (iPhone; CPU iPhone OS 18_2 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.2 Mobile/15E148 Safari/604.1": "iPhone · Safari",
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0 Safari/537.36 Edg/131.0":                   "Windows · Edge",
		"Mozilla/5.0 (X11; Linux x86_64; rv:133.0) Gecko/20100101 Firefox/133.0":                                                                  "Linux · Firefox",
		"curl/8.0": "Unknown device",
	} {
		if got := deviceNameFromUA(ua); got != want {
			t.Errorf("%q -> %q, want %q", ua, got, want)
		}
	}
}

// A second person signing in on the same browser without ticking the box
// must not be resumed into the first person's account later.
func TestSignInWithoutRememberDropsEarlierDevice(t *testing.T) {
	h := newHarness(t)
	h.user("admin", RoleAdmin)
	h.srv.CreateUser(context.Background(), "alice", testPassword, "", RoleUser)
	h.srv.CreateUser(context.Background(), "bob", testPassword, "", RoleUser)
	shared := h.loginRemember("alice")
	if shared.deviceToken() == "" {
		t.Fatal("no device cookie")
	}
	if st, b := shared.do("POST", "/api/auth/login", map[string]any{"username": "bob", "password": testPassword}); st != 200 {
		t.Fatalf("bob sign-in: %d %s", st, b)
	}
	if shared.deviceToken() != "" {
		t.Fatal("alice's device cookie survived bob's sign-in")
	}
}

func TestAdminDeleteUserRemovesDevices(t *testing.T) {
	h := newHarness(t)
	admin := h.user("admin", RoleAdmin)
	h.srv.CreateUser(context.Background(), "alice", testPassword, "", RoleUser)
	phone := h.loginRemember("alice")
	tok := phone.deviceToken()
	u, _ := h.srv.db.R.GetUserByUsername(context.Background(), "alice")
	if st, b := admin.do("DELETE", fmt.Sprintf("/api/admin/users/%d", u.ID), nil); st != 204 {
		t.Fatalf("delete user: %d %s", st, b)
	}
	if st, _ := h.withDeviceToken(tok).resume(); st != 401 {
		t.Error("deleted user's device resumed")
	}
	var n int
	h.srv.db.Read.QueryRow(`SELECT (SELECT count(*) FROM trusted_devices WHERE user_id = ?) + (SELECT count(*) FROM sessions WHERE user_id = ?)`, u.ID, u.ID).Scan(&n)
	if n != 0 {
		t.Errorf("devices/sessions left after delete: %d", n)
	}
}

// Two tabs can both notice the lapse. The second resume must hand back the
// session the first one made, not replace it under the first tab's feet.
func TestSecondResumeReusesLiveSession(t *testing.T) {
	h := newHarness(t)
	clock := h.fakeClock()
	h.user("admin", RoleAdmin)
	h.srv.CreateUser(context.Background(), "alice", testPassword, "", RoleUser)
	phone := h.loginRemember("alice")
	advance(clock, 8*24*time.Hour)
	if st, _ := phone.resume(); st != 200 {
		t.Fatal("first resume failed")
	}
	csrf, tok := phone.csrf, phone.deviceToken()
	if st, _ := phone.resume(); st != 200 {
		t.Fatal("second resume failed")
	}
	if phone.csrf != csrf || phone.deviceToken() != tok {
		t.Error("second resume replaced the live session or rotated again")
	}
}
