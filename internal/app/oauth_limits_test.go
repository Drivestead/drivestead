package app

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/Drivestead/drivestead/internal/auth"
)

// sharedIP stands for an address many users' apps call from.
const sharedIP = "160.79.104.9"

func (h *harness) from(t *testing.T, ip, method, path, contentType, body, bearer string) int {
	t.Helper()
	r, err := http.NewRequest(method, h.url+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	r.Header.Set("X-Forwarded-For", ip)
	if contentType != "" {
		r.Header.Set("Content-Type", contentType)
	}
	if bearer != "" {
		r.Header.Set("Authorization", "Bearer "+bearer)
		r.Header.Set("Accept", "application/json, text/event-stream")
	}
	c := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := c.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	_, _ = io.Copy(io.Discard, res.Body)
	return res.StatusCode
}

func signinHarness(t *testing.T) (*harness, *client, *client) {
	t.Helper()
	h := newProxiedHarness(t)
	admin, amy := h.user("admin", RoleAdmin), h.user("amy", RoleUser)
	signinOn(t, admin)
	return h, admin, amy
}

func TestAppSigninSharedAddress(t *testing.T) {
	h, admin, _ := signinHarness(t)
	id, access, refresh := h.connectApp(t, admin)
	mcpCallFrom := func(token string) int {
		return h.from(t, sharedIP, "POST", "/mcp", "application/json", listTools, token)
	}
	token := func(form string) int {
		return h.from(t, sharedIP, "POST", "/oauth/token", "application/x-www-form-urlencoded", form, "")
	}
	// Stale app tokens and unknown clients don't shut the address out.
	for range 21 {
		if st := mcpCallFrom(accessTokenPrefix + "gone"); st != http.StatusUnauthorized {
			t.Fatalf("stale token: %d", st)
		}
	}
	for range 7 {
		token("grant_type=refresh_token&client_id=nope&refresh_token=x")
		token("grant_type=refresh_token&client_id=" + id + "&refresh_token=x")
		token("grant_type=authorization_code&client_id=" + id + "&code=x")
	}
	if st := mcpCallFrom(access); st != http.StatusOK {
		t.Fatalf("working app: %d", st)
	}
	// Nor do bad keys from the same address shut out app tokens.
	for range 25 {
		mcpCallFrom("not-a-key")
	}
	if st := mcpCallFrom("not-a-key"); st != http.StatusTooManyRequests {
		t.Fatalf("bad keys not limited: %d", st)
	}
	if st := mcpCallFrom(access); st != http.StatusOK {
		t.Fatalf("working app after bad keys: %d", st)
	}
	if st := token(refreshForm(id, refresh).Encode()); st != http.StatusOK {
		t.Fatalf("refresh: %d", st)
	}
}

func TestAppSigninWaitingRequests(t *testing.T) {
	h, _, amy := signinHarness(t)
	good := h.register(t, "good", appRedirect)
	request := h.authorize(t, h.authQuery(good, appRedirect))
	const other = "https://e.example/c"
	var queries []string
	for i := range 26 { // together more than all the places
		queries = append(queries, h.authQuery(h.register(t, fmt.Sprint("busy", i), other), other).Encode())
		if i%5 == 0 {
			h.srv.oauth.registrations.Reset("127.0.0.1")
		}
	}
	n := 0
	for _, q := range queries {
		for range 22 {
			h.from(t, fmt.Sprintf("198.51.%d.%d", n/50, n%50+1), "GET", "/oauth/authorize?"+q, "", "", "")
			n++
		}
	}
	h.srv.oauth.mu.Lock()
	perApp := map[string]int{}
	for _, p := range h.srv.oauth.pending {
		perApp[p.clientID]++
	}
	total := len(h.srv.oauth.pending)
	h.srv.oauth.mu.Unlock()
	for _, c := range perApp {
		if c > oauthMaxPendingPerClient {
			t.Fatalf("one app has %d requests waiting", c)
		}
	}
	if total > oauthMaxPending {
		t.Fatalf("%d requests waiting", total)
	}
	if st, b := amy.do("GET", "/api/oauth/consent?request="+request, nil); st != http.StatusOK {
		t.Fatalf("first request was pushed out: %d %s", st, b)
	}
}

func TestAppSigninRegistrationPlaces(t *testing.T) {
	h, admin, _ := signinHarness(t)
	ctx := context.Background()
	approved, _, _ := h.connectApp(t, admin)
	start := time.Now()
	clock := start
	h.srv.now = func() time.Time { return clock }
	n := 0
	register := func() int {
		n++
		return h.from(t, fmt.Sprintf("2001:db8:%x:%x::1", n/10, n), "POST", "/oauth/register", "application/json",
			`{"client_name":"x","redirect_uris":["https://e.example/c"]}`, "")
	}
	for range oauthMaxClients - 1 {
		if st := register(); st != http.StatusCreated {
			t.Fatalf("register %d: %d", n, st)
		}
	}
	if st := register(); st != http.StatusTooManyRequests {
		t.Fatalf("over the limit: %d", st)
	}
	clock = start.Add(oauthUnapprovedFloor + time.Minute)
	if st := register(); st != http.StatusCreated {
		t.Fatalf("an old unused registration should give way: %d", st)
	}
	if _, err := h.srv.db.R.GetOAuthClient(ctx, approved); err != nil {
		t.Fatalf("approved app removed: %v", err)
	}
	// An approved app stays while it has an approval, and for a while after.
	exists := func() bool {
		_, err := h.srv.db.R.GetOAuthClient(ctx, approved)
		return err == nil
	}
	clock = start.Add(30 * 24 * time.Hour)
	h.srv.sweepOAuth(ctx)
	if !exists() {
		t.Fatal("app with an approval removed")
	}
	if err := h.srv.db.W.DeleteUserOAuthGrants(ctx, h.userID("admin")); err != nil {
		t.Fatal(err)
	}
	h.srv.sweepOAuth(ctx)
	if !exists() {
		t.Fatal("removed right after its last approval ended")
	}
	clock = clock.Add(oauthIdleClientLife + time.Minute)
	h.srv.sweepOAuth(ctx)
	if exists() {
		t.Fatal("app with no approval kept")
	}
}

func TestAppSigninStaysOff(t *testing.T) {
	h, admin, _ := signinHarness(t)
	_, access, _ := h.connectApp(t, admin)
	for _, on := range []bool{false, true} {
		if st, b := admin.do("PUT", "/api/admin/settings/mcp", map[string]bool{"enabled": on}); st != http.StatusOK {
			t.Fatalf("assistants %v: %d %s", on, st, b)
		}
	}
	metadata := func() int {
		return h.from(t, sharedIP, "GET", "/.well-known/oauth-authorization-server", "", "", "")
	}
	if st := metadata(); st != http.StatusNotFound {
		t.Fatalf("sign-in came back on: %d", st)
	}
	if st := h.from(t, sharedIP, "POST", "/mcp", "application/json", listTools, access); st != http.StatusUnauthorized {
		t.Fatalf("app token: %d", st)
	}
	signinOn(t, admin)
	if st := metadata(); st != http.StatusOK {
		t.Fatalf("switched on again: %d", st)
	}
	u, err := url.Parse("http://car.example")
	if err != nil {
		t.Fatal(err)
	}
	h.srv.cfg.BaseURL = u
	if on, err := h.srv.appSigninEnabled(context.Background()); err != nil || on {
		t.Fatalf("on over plain http: %v %v", on, err)
	}
}

// An approval must not be created once the session behind it has ended, even
// if it ended while the password was being checked.
func TestAppSigninSessionEndedMidway(t *testing.T) {
	h, _, amy := signinHarness(t)
	id := h.register(t, "good", appRedirect)
	request := h.authorize(t, h.authQuery(id, appRedirect))
	uid := h.userID("amy")
	real := h.srv.now
	ended := false
	// The clock is read after the password check and before the approval is
	// written: end the sessions there.
	h.srv.now = func() time.Time {
		if _, waiting := h.srv.oauth.get(request, real(), false); !waiting && !ended {
			ended = true
			if err := h.srv.db.W.DeleteUserSessions(context.Background(), uid); err != nil {
				t.Error(err)
			}
		}
		return real()
	}
	st, b := amy.do("POST", "/api/oauth/consent", map[string]any{"request": request, "allow": true, "password": testPassword})
	h.srv.now = real
	if st != http.StatusUnauthorized {
		t.Fatalf("approval after sign-out: %d %s", st, b)
	}
	n, err := h.srv.db.R.CountUserOAuthGrants(context.Background(), uid)
	if err != nil || n != 0 {
		t.Fatalf("approvals: %d %v", n, err)
	}
}

func TestAppSigninSpentRefreshTokens(t *testing.T) {
	h, admin, _ := signinHarness(t)
	id, _, refresh := h.connectApp(t, admin)
	for i := range oauthMaxUsedRefresh + 5 {
		h.srv.oauth.requests = auth.NewRateLimiter(60, 30)
		_, out := h.token(t, refreshForm(id, refresh))
		next, _ := out["refresh_token"].(string)
		if next == "" {
			t.Fatalf("refresh %d: %v", i, out)
		}
		refresh = next
		at := time.Now().Add(time.Duration(i) * time.Second)
		h.srv.now = func() time.Time { return at }
	}
	var spent int
	if err := h.srv.db.Read.QueryRow(`SELECT count(*) FROM oauth_tokens WHERE used_at IS NOT NULL`).Scan(&spent); err != nil {
		t.Fatal(err)
	}
	if spent > oauthMaxUsedRefresh+1 {
		t.Fatalf("%d spent tokens kept", spent)
	}
}

func TestMCPTextDropsInvisibleSelectors(t *testing.T) {
	if got := mcpText("a\ufe00b\ufe0fc\U000e0100d\u180be", 100); got != "abcde" {
		t.Fatalf("%q", got)
	}
}
