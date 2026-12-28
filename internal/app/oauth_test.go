package app

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

const testVerifier = "a-test-verifier-that-is-long-enough-for-pkce-0123456789"

func challengeOf(v string) string {
	sum := sha256.Sum256([]byte(v))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

const appRedirect = "https://ai.example/callback"

// signinOn turns on assistant access and app sign-in.
func signinOn(t *testing.T, admin *client) {
	t.Helper()
	for _, p := range []string{"mcp", "app-signin"} {
		if st, b := admin.do("PUT", "/api/admin/settings/"+p, map[string]bool{"enabled": true}); st != 200 {
			t.Fatalf("enable %s: %d %s", p, st, b)
		}
	}
}

// public sends a request with no cookie, as an app's server does.
func (h *harness) public(t *testing.T, method, path, contentType, body string) (int, map[string]any, http.Header) {
	t.Helper()
	r, _ := http.NewRequest(method, h.url+path, strings.NewReader(body))
	if contentType != "" {
		r.Header.Set("Content-Type", contentType)
	}
	cl := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := cl.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	out := map[string]any{}
	_ = json.Unmarshal(raw, &out)
	return res.StatusCode, out, res.Header
}

func (h *harness) register(t *testing.T, name string, redirects ...string) string {
	t.Helper()
	b, _ := json.Marshal(map[string]any{"client_name": name, "redirect_uris": redirects, "token_endpoint_auth_method": "client_secret_post", "logo_uri": "https://x.example/l.png"})
	st, out, _ := h.public(t, "POST", "/oauth/register", "application/json", string(b))
	if st != 201 || out["token_endpoint_auth_method"] != "none" {
		t.Fatalf("register: %d %v", st, out)
	}
	return out["client_id"].(string)
}

func (h *harness) authQuery(clientID, redirect string) url.Values {
	return url.Values{
		"client_id": {clientID}, "redirect_uri": {redirect}, "response_type": {"code"}, "state": {"xyz"},
		"code_challenge": {challengeOf(testVerifier)}, "code_challenge_method": {"S256"}, "resource": {h.url + "/mcp"},
	}
}

// authorize returns the pending request's ID.
func (h *harness) authorize(t *testing.T, q url.Values) string {
	t.Helper()
	st, _, hdr := h.public(t, "GET", "/oauth/authorize?"+q.Encode(), "", "")
	loc, _ := url.Parse(hdr.Get("Location"))
	if st != 302 || loc.Path != "/connect" || loc.Query().Get("request") == "" {
		t.Fatalf("authorize: %d %q", st, hdr.Get("Location"))
	}
	return loc.Query().Get("request")
}

func decide(t *testing.T, c *client, body map[string]any) (int, *url.URL, string) {
	t.Helper()
	st, b := c.do("POST", "/api/oauth/consent", body)
	var out struct {
		Redirect string `json:"redirect"`
	}
	_ = json.Unmarshal(b, &out)
	u, _ := url.Parse(out.Redirect)
	return st, u, string(b)
}

// approve has c allow the app and returns the code.
func (h *harness) approve(t *testing.T, c *client, clientID, redirect string) string {
	t.Helper()
	id := h.authorize(t, h.authQuery(clientID, redirect))
	st, u, body := decide(t, c, map[string]any{"request": id, "allow": true, "password": testPassword})
	if st != 200 || u.Query().Get("state") != "xyz" || u.Query().Get("iss") != h.url || u.Query().Get("code") == "" {
		t.Fatalf("approve: %d %s", st, body)
	}
	return u.Query().Get("code")
}

func (h *harness) token(t *testing.T, form url.Values) (int, map[string]any) {
	t.Helper()
	st, out, hdr := h.public(t, "POST", "/oauth/token", "application/x-www-form-urlencoded", form.Encode())
	if st == 200 && hdr.Get("Cache-Control") != "no-store" {
		t.Fatal("tokens must not be cached")
	}
	return st, out
}

func codeForm(clientID, code, redirect string) url.Values {
	return url.Values{"grant_type": {"authorization_code"}, "client_id": {clientID}, "code": {code}, "redirect_uri": {redirect}, "code_verifier": {testVerifier}}
}

func refreshForm(clientID, token string) url.Values {
	return url.Values{"grant_type": {"refresh_token"}, "client_id": {clientID}, "refresh_token": {token}}
}

// connectApp runs the whole flow and returns the client ID and tokens.
func (h *harness) connectApp(t *testing.T, c *client) (clientID, access, refresh string) {
	t.Helper()
	clientID = h.register(t, "Test AI", appRedirect)
	st, out := h.token(t, codeForm(clientID, h.approve(t, c, clientID, appRedirect), appRedirect))
	if st != 200 || out["scope"] != "read" || out["token_type"] != "Bearer" {
		t.Fatalf("token: %d %v", st, out)
	}
	return clientID, out["access_token"].(string), out["refresh_token"].(string)
}

func (h *harness) mcpStatus(t *testing.T, token string) int {
	t.Helper()
	st, _, _ := h.post(t, token, listTools, nil)
	return st
}

func TestAppSigninFlow(t *testing.T) {
	h := newHarness(t)
	admin := h.user("admin", RoleAdmin)
	amy := h.user("amy", RoleUser)
	admin.mustID("POST", "/api/vehicles", map[string]any{"make": "Secretmake", "model": "Admincar", "odometer_unit": "mi"})
	amy.mustID("POST", "/api/vehicles", map[string]any{"make": "Amymake", "model": "Amycar", "odometer_unit": "mi"})
	signinOn(t, admin)

	// Discovery, starting from the 401.
	st, _, hdr := h.post(t, "", listTools, nil)
	if st != 401 || !strings.Contains(hdr.Get("WWW-Authenticate"), `resource_metadata="`+h.url+`/.well-known/oauth-protected-resource/mcp"`) {
		t.Fatalf("challenge: %d %q", st, hdr.Get("WWW-Authenticate"))
	}
	_, meta, _ := h.public(t, "GET", "/.well-known/oauth-protected-resource/mcp", "", "")
	if meta["resource"] != h.url+"/mcp" {
		t.Fatalf("resource metadata: %v", meta)
	}
	_, as, _ := h.public(t, "GET", "/.well-known/oauth-authorization-server", "", "")
	if as["issuer"] != h.url || as["registration_endpoint"] != h.url+"/oauth/register" || fmt.Sprint(as["code_challenge_methods_supported"]) != "[S256]" {
		t.Fatalf("server metadata: %v", as)
	}

	_, access, refresh := h.connectApp(t, amy)
	s := connect(t, h, access, "")
	text, failed := call(t, s, "list_vehicles", nil)
	if failed || !strings.Contains(text, "Amymake") || strings.Contains(text, "Secretmake") {
		t.Fatalf("tools: %s", text)
	}
	// The token is for /mcp only, and the refresh token is no access token.
	for _, tok := range []string{access, refresh} {
		r := &client{h: h, http: http.DefaultClient, bearer: tok}
		if st, _ := r.do("GET", "/api/vehicles", nil); st != 401 && st != 403 {
			t.Fatalf("REST API took an app token: %d", st)
		}
	}
	if st := h.mcpStatus(t, refresh); st != 401 {
		t.Fatalf("refresh token on /mcp: %d", st)
	}

	// Listed for its user and the admin only.
	var apps []connectedApp
	_, b := amy.do("GET", "/api/account/apps", nil)
	json.Unmarshal(b, &apps)
	if len(apps) != 1 || apps[0].Name != "Test AI" || apps[0].Host != "ai.example" {
		t.Fatalf("apps: %s", b)
	}
	bob := h.user("bob", RoleUser)
	if _, b := bob.do("GET", "/api/account/apps", nil); strings.TrimSpace(string(b)) != "[]" {
		t.Fatalf("bob sees: %s", b)
	}
	if st, _ := bob.do("DELETE", fmt.Sprintf("/api/account/apps/%d", apps[0].ID), nil); st != 404 {
		t.Fatalf("bob disconnected amy's app: %d", st)
	}
	if st, _ := bob.do("GET", "/api/admin/apps", nil); st != 403 {
		t.Fatalf("bob read the admin list: %d", st)
	}
	if st, _ := amy.do("DELETE", fmt.Sprintf("/api/account/apps/%d", apps[0].ID), nil); st != 204 {
		t.Fatalf("disconnect: %d", st)
	}
	if st := h.mcpStatus(t, access); st != 401 {
		t.Fatalf("disconnected app still reads: %d", st)
	}
}

func TestAppSigninSwitches(t *testing.T) {
	h := newHarness(t)
	admin := h.user("admin", RoleAdmin)
	for _, p := range []string{"/.well-known/oauth-protected-resource", "/.well-known/oauth-authorization-server", "/oauth/authorize"} {
		if st, _, _ := h.public(t, "GET", p, "", ""); st != 404 {
			t.Fatalf("%s while off: %d", p, st)
		}
	}
	if st, _, _ := h.public(t, "POST", "/oauth/register", "application/json", `{"redirect_uris":["https://a.example/c"]}`); st != 404 {
		t.Fatalf("register while off: %d", st)
	}
	if st, _ := admin.do("PUT", "/api/admin/settings/app-signin", map[string]bool{"enabled": true}); st != 409 {
		t.Fatalf("needs assistants on: %d", st)
	}
	signinOn(t, admin)
	_, access, _ := h.connectApp(t, admin)
	for _, p := range []string{"app-signin", "mcp"} {
		signinOn(t, admin)
		if h.mcpStatus(t, access) != 200 {
			t.Fatal("token should work")
		}
		admin.do("PUT", "/api/admin/settings/"+p, map[string]bool{"enabled": false})
		if st := h.mcpStatus(t, access); st != 401 && st != 403 {
			t.Fatalf("%s off: %d", p, st)
		}
	}
}

func TestAppSigninRegistration(t *testing.T) {
	h := newHarness(t)
	signinOn(t, h.user("admin", RoleAdmin))
	for _, bad := range []string{
		"http://evil.example/c", "myapp://callback", "javascript:alert(1)", "data:text/html,x", "https://a.example/c#frag",
		"https://user@a.example/c", "https://*.example/c", "https:///c", "https://a.example/c?code=1", "//a.example/c",
		"https://ex\u0430mple.com/c", "https://a.example\\@b.example/c", "http://localhost.evil.example/c",
		"https://a.example/" + strings.Repeat("x", 600),
	} {
		b, _ := json.Marshal(map[string]any{"redirect_uris": []string{bad}})
		if st, out, _ := h.public(t, "POST", "/oauth/register", "application/json", string(b)); st != 400 {
			t.Errorf("registered %q: %d %v", bad, st, out)
		}
	}
	for _, body := range []string{`{}`, `not json`, `{"redirect_uris":["https://a.example/1","https://a.example/2","https://a.example/3","https://a.example/4","https://a.example/5","https://a.example/6"]}`,
		`{"redirect_uris":["https://a.example/c"],"client_name":"` + strings.Repeat("x", 9000) + `"}`} {
		if st, _, _ := h.public(t, "POST", "/oauth/register", "application/json", body); st != 400 {
			t.Errorf("accepted %.40q: %d", body, st)
		}
	}
	// Ten an hour from one network.
	body := `{"redirect_uris":["https://a.example/c"]}`
	for i := range 10 {
		if st, _, _ := h.public(t, "POST", "/oauth/register", "application/json", body); st != 201 {
			t.Fatalf("registration %d: %d", i, st)
		}
	}
	if st, _, _ := h.public(t, "POST", "/oauth/register", "application/json", body); st != 429 {
		t.Fatalf("eleventh: %d", st)
	}
}

func TestAppSigninAuthorizeAndConsent(t *testing.T) {
	h := newHarness(t)
	admin := h.user("admin", RoleAdmin)
	signinOn(t, admin)
	id := h.register(t, "Good\u202e <b>app</b>\n", appRedirect, "http://127.0.0.1:1111/cb")

	// Nothing is redirected anywhere on a bad request.
	for name, change := range map[string]func(url.Values){
		"unknown client": func(q url.Values) { q.Set("client_id", "nope") },
		"other address":  func(q url.Values) { q.Set("redirect_uri", "https://evil.example/c") },
		"path added":     func(q url.Values) { q.Set("redirect_uri", appRedirect+"/x") },
		"query added":    func(q url.Values) { q.Set("redirect_uri", appRedirect+"?a=1") },
		"port on https":  func(q url.Values) { q.Set("redirect_uri", "https://ai.example:444/callback") },
		"implicit":       func(q url.Values) { q.Set("response_type", "token") },
		"no PKCE":        func(q url.Values) { q.Del("code_challenge") },
		"plain PKCE":     func(q url.Values) { q.Set("code_challenge_method", "plain") },
		"other resource": func(q url.Values) { q.Set("resource", "https://other.example/mcp") },
		"repeated":       func(q url.Values) { q.Add("redirect_uri", "https://evil.example/c") },
		"long state":     func(q url.Values) { q.Set("state", strings.Repeat("s", 3000)) },
	} {
		q := h.authQuery(id, appRedirect)
		change(q)
		if st, _, hdr := h.public(t, "GET", "/oauth/authorize?"+q.Encode(), "", ""); st != 400 || hdr.Get("Location") != "" {
			t.Errorf("%s: %d %q", name, st, hdr.Get("Location"))
		}
	}
	// An app on this computer may use any port.
	h.authorize(t, h.authQuery(id, "http://127.0.0.1:52000/cb"))

	req := h.authorize(t, h.authQuery(id, appRedirect))
	st, b := admin.do("GET", "/api/oauth/consent?request="+req, nil)
	var page map[string]any
	json.Unmarshal(b, &page)
	if st != 200 || page["app_name"] != "Good <b>app</b>" || page["redirect_host"] != "ai.example" || page["local"] != false {
		t.Fatalf("page: %d %s", st, b)
	}
	// Needs a session, its CSRF token, and the password.
	anon := &client{h: h, http: http.DefaultClient}
	if st, _ := anon.do("GET", "/api/oauth/consent?request="+req, nil); st != 401 {
		t.Fatalf("anonymous: %d", st)
	}
	forged := &client{h: h, http: admin.http, csrf: "wrong"}
	if st, _, body := decide(t, forged, map[string]any{"request": req, "allow": true, "password": testPassword}); st != 403 {
		t.Fatalf("forged: %d %s", st, body)
	}
	key := newKey(t, admin, map[string]any{"name": "k", "scope": "read", "user_id": h.userID("admin"), "expires_in_days": 1, "assistant": true})
	bot := &client{h: h, http: http.DefaultClient, bearer: key}
	if st, _, _ := decide(t, bot, map[string]any{"request": req, "allow": true}); st != 403 {
		t.Fatalf("a key approved an app: %d", st)
	}
	for _, pw := range []string{"", "wrong password here"} {
		if st, _, body := decide(t, admin, map[string]any{"request": req, "allow": true, "password": pw}); st == 200 {
			t.Fatalf("approved without the password: %s", body)
		}
	}
	// Deciding takes the request; it can't be answered twice.
	st, u, body := decide(t, admin, map[string]any{"request": req, "allow": false})
	if st != 200 || u.Query().Get("error") != "access_denied" || u.Query().Get("code") != "" || u.Query().Get("state") != "xyz" {
		t.Fatalf("deny: %d %s", st, body)
	}
	if st, _, _ := decide(t, admin, map[string]any{"request": req, "allow": true, "password": testPassword}); st != 404 {
		t.Fatalf("answered twice: %d", st)
	}
}

func TestAppSigninCodes(t *testing.T) {
	h := newHarness(t)
	admin := h.user("admin", RoleAdmin)
	signinOn(t, admin)
	id := h.register(t, "A", appRedirect)
	other := h.register(t, "B", "https://b.example/c")

	for name, change := range map[string]func(url.Values){
		"wrong verifier": func(f url.Values) { f.Set("code_verifier", strings.Repeat("z", 50)) },
		"no verifier":    func(f url.Values) { f.Del("code_verifier") },
		"other address":  func(f url.Values) { f.Set("redirect_uri", "https://evil.example/c") },
		"other app":      func(f url.Values) { f.Set("client_id", other) },
		"made-up code":   func(f url.Values) { f.Set("code", "nope") },
	} {
		f := codeForm(id, h.approve(t, admin, id, appRedirect), appRedirect)
		change(f)
		if st, out := h.token(t, f); st != 400 || out["error"] != "invalid_grant" {
			t.Errorf("%s: %d %v", name, st, out)
		}
	}
	// A code used twice ends the approval, tokens and all.
	f := codeForm(id, h.approve(t, admin, id, appRedirect), appRedirect)
	_, out := h.token(t, f)
	access := out["access_token"].(string)
	if h.mcpStatus(t, access) != 200 {
		t.Fatal("token should work")
	}
	if st, _ := h.token(t, f); st != 400 {
		t.Fatal("code used twice")
	}
	if st := h.mcpStatus(t, access); st != 401 {
		t.Fatalf("tokens survived a replayed code: %d", st)
	}
	// An expired code.
	code := h.approve(t, admin, id, appRedirect)
	later := h.srv.now()
	h.srv.now = func() time.Time { return later.Add(oauthCodeLife + time.Second) }
	defer func() { h.srv.now = time.Now }()
	if st, _ := h.token(t, codeForm(id, code, appRedirect)); st != 400 {
		t.Fatal("expired code accepted")
	}
	// Malformed requests.
	if st, _, _ := h.public(t, "POST", "/oauth/token", "application/json", `{}`); st != 400 {
		t.Fatalf("json body: %d", st)
	}
	if st, _, _ := h.public(t, "GET", "/oauth/token", "", ""); st != 404 {
		t.Fatalf("GET token: %d", st)
	}
	if st, out := h.token(t, url.Values{"grant_type": {"password"}, "client_id": {id}}); st != 400 || out["error"] != "unsupported_grant_type" {
		t.Fatalf("password grant: %d %v", st, out)
	}
}

func TestAppSigninRefreshAndRevoke(t *testing.T) {
	h := newHarness(t)
	admin := h.user("admin", RoleAdmin)
	signinOn(t, admin)
	id, access, refresh := h.connectApp(t, admin)
	other := h.register(t, "B", "https://b.example/c")
	if st, _ := h.token(t, refreshForm(other, refresh)); st != 400 {
		t.Fatal("another app used the refresh token")
	}
	st, out := h.token(t, refreshForm(id, refresh))
	if st != 200 || out["refresh_token"] == refresh {
		t.Fatalf("refresh: %d %v", st, out)
	}
	access2, refresh2 := out["access_token"].(string), out["refresh_token"].(string)
	if h.mcpStatus(t, access) != 401 || h.mcpStatus(t, access2) != 200 {
		t.Fatal("the old access token should be gone and the new one work")
	}
	// The old refresh token again: someone has a copy.
	if st, _ := h.token(t, refreshForm(id, refresh)); st != 400 {
		t.Fatal("reused refresh token accepted")
	}
	if st, _ := h.token(t, refreshForm(id, refresh2)); st != 400 || h.mcpStatus(t, access2) != 401 {
		t.Fatal("reuse must end the approval")
	}

	// Access tokens expire; refresh tokens lapse when idle.
	id, access, refresh = h.connectApp(t, admin)
	start := h.srv.now()
	defer func() { h.srv.now = time.Now }()
	h.srv.now = func() time.Time { return start.Add(oauthAccessLife + time.Second) }
	if h.mcpStatus(t, access) != 401 {
		t.Fatal("expired access token")
	}
	h.srv.now = func() time.Time { return start.Add(oauthRefreshIdle + time.Hour) }
	if st, _ := h.token(t, refreshForm(id, refresh)); st != 400 {
		t.Fatal("idle refresh token")
	}
	h.srv.now = time.Now

	// The app can end its own approval.
	id, access, refresh = h.connectApp(t, admin)
	revoke := func(client, token string) int {
		st, _, _ := h.public(t, "POST", "/oauth/revoke", "application/x-www-form-urlencoded", url.Values{"client_id": {client}, "token": {token}}.Encode())
		return st
	}
	if revoke(other, refresh) != 200 || h.mcpStatus(t, access) != 200 {
		t.Fatal("another app must not revoke it")
	}
	if revoke(id, refresh) != 200 || h.mcpStatus(t, access) != 401 {
		t.Fatal("revoke")
	}
}

// Everything that signs a user out also disconnects their apps.
func TestAppSigninEndsWithAccount(t *testing.T) {
	h := newHarness(t)
	admin := h.user("admin", RoleAdmin)
	signinOn(t, admin)
	amy := h.user("amy", RoleUser)
	amyID := h.userID("amy")

	_, access, _ := h.connectApp(t, amy)
	if st, b := amy.do("POST", "/api/account/sessions/revoke-others", map[string]string{"password": testPassword}); st != 200 {
		t.Fatalf("revoke others: %d %s", st, b)
	}
	if h.mcpStatus(t, access) != 401 {
		t.Fatal("sign out other devices")
	}

	id, access, refresh := h.connectApp(t, amy)
	if st, b := amy.do("POST", "/api/account/password", map[string]string{"current_password": testPassword, "new_password": "another long passphrase here"}); st != 204 {
		t.Fatalf("password: %d %s", st, b)
	}
	if st, _ := h.token(t, refreshForm(id, refresh)); h.mcpStatus(t, access) != 401 || st != 400 {
		t.Fatal("password change")
	}

	if st, b := admin.do("PATCH", fmt.Sprintf("/api/admin/users/%d", amyID), map[string]any{"password": testPassword}); st != 200 {
		t.Fatalf("reset: %d %s", st, b)
	}
	amy = h.login("amy")
	_, access, _ = h.connectApp(t, amy)
	// Disabled outside the app's handlers: the token check catches it too.
	if _, err := h.srv.db.Write.ExecContext(context.Background(), "UPDATE users SET disabled_at = 1 WHERE id = ?", amyID); err != nil {
		t.Fatal(err)
	}
	if h.mcpStatus(t, access) != 401 {
		t.Fatal("disabled user")
	}
}

func TestAppSigninPasskey(t *testing.T) {
	h := passkeyHarness(t)
	admin := h.user("admin", RoleAdmin)
	signinOn(t, admin)
	amy := h.user("amy", RoleUser)
	k := newSoftKey(t)
	amy.addPasskey(k)
	// The test address is https://..., while requests go to the test server.
	b, _ := json.Marshal(map[string]any{"client_name": "A", "redirect_uris": []string{appRedirect}})
	st, out, _ := h.public(t, "POST", "/oauth/register", "application/json", string(b))
	if st != 201 {
		t.Fatalf("register: %d %v", st, out)
	}
	q := h.authQuery(out["client_id"].(string), appRedirect)
	q.Set("resource", testOrigin+"/mcp")
	req := h.authorize(t, q)
	confirm := func(request string) {
		ch, opts := amy.begin("/api/oauth/consent/passkey/begin", map[string]any{})
		if st, b := amy.do("POST", "/api/oauth/consent/passkey/finish?request="+request, map[string]any{"challenge": ch, "credential": k.assert(opts)}); st != 204 {
			t.Fatalf("passkey: %d %s", st, b)
		}
	}
	confirm(req)
	if st, _, body := decide(t, amy, map[string]any{"request": req, "allow": true}); st != 200 {
		t.Fatalf("allow with passkey: %d %s", st, body)
	}
	// One confirmation allows one app.
	req = h.authorize(t, q)
	if st, _, body := decide(t, amy, map[string]any{"request": req, "allow": true}); st == 200 {
		t.Fatalf("confirmation reused: %s", body)
	}
	// A confirmation is for the request it was made on.
	other := h.authorize(t, q)
	confirm(other)
	if st, _, body := decide(t, amy, map[string]any{"request": req, "allow": true}); st == 200 {
		t.Fatalf("confirmation used for another request: %s", body)
	}
	confirm(req)
	later := h.srv.now()
	h.srv.now = func() time.Time { return later.Add(consentConfirmLife + time.Second) }
	defer func() { h.srv.now = time.Now }()
	if st, _, body := decide(t, amy, map[string]any{"request": req, "allow": true}); st == 200 {
		t.Fatalf("stale confirmation: %s", body)
	}
}

// Under a sub-path, discovery is also answered where RFC 8414 puts it.
func TestAppSigninBasePath(t *testing.T) {
	h := newHarness(t, map[string]string{"DRIVESTEAD_BASE_URL": "https://cars.example/log"})
	for _, set := range []string{settingMCPEnabled, settingAppSignin} {
		if _, err := h.srv.db.Write.Exec("INSERT INTO system_settings (key, value, updated_at) VALUES (?, 'true', 0)", set); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range []string{"/.well-known/oauth-authorization-server/log", "/log/.well-known/oauth-authorization-server"} {
		if _, as, _ := h.public(t, "GET", p, "", ""); as["issuer"] != "https://cars.example/log" {
			t.Errorf("%s: %v", p, as)
		}
	}
	for _, p := range []string{"/.well-known/oauth-protected-resource/log/mcp", "/log/.well-known/oauth-protected-resource/mcp"} {
		if _, meta, _ := h.public(t, "GET", p, "", ""); meta["resource"] != "https://cars.example/log/mcp" {
			t.Errorf("%s: %v", p, meta)
		}
	}
}

func TestAppSigninCleanupAndLimits(t *testing.T) {
	h := newHarness(t)
	admin := h.user("admin", RoleAdmin)
	signinOn(t, admin)
	queries := map[string]string{
		"oauth_clients": "SELECT count(*) FROM oauth_clients", "oauth_grants": "SELECT count(*) FROM oauth_grants",
		"oauth_codes": "SELECT count(*) FROM oauth_codes", "oauth_tokens": "SELECT count(*) FROM oauth_tokens",
	}
	count := func(table string) (n int) {
		if err := h.srv.db.Read.QueryRow(queries[table]).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	h.register(t, "never used", "https://a.example/c")
	_, access, _ := h.connectApp(t, admin)
	// Approved, but the app never collected its tokens.
	id := h.register(t, "slow", appRedirect)
	h.approve(t, admin, id, appRedirect)
	var apps []connectedApp
	_, b := admin.do("GET", "/api/admin/apps", nil)
	json.Unmarshal(b, &apps)
	if len(apps) != 1 {
		t.Fatalf("only finished connections are listed: %s", b)
	}
	// Neither secrets nor their plain form are stored.
	var plain int
	h.srv.db.Read.QueryRow("SELECT count(*) FROM oauth_tokens WHERE CAST(hash AS TEXT) LIKE '%ds%t_%' OR length(hash) != 32").Scan(&plain)
	if plain != 0 || h.mcpStatus(t, access) != 200 {
		t.Fatal("tokens must be stored as hashes")
	}

	start := h.srv.now()
	defer func() { h.srv.now = time.Now }()
	h.srv.now = func() time.Time { return start.Add(25 * time.Hour) }
	h.srv.sweepOAuth(context.Background())
	if g, c := count("oauth_grants"), count("oauth_clients"); g != 1 || c != 2 {
		t.Fatalf("after a day: %d grants, %d clients", g, c)
	}
	h.srv.now = func() time.Time { return start.Add(oauthRefreshIdle + time.Hour) }
	h.srv.sweepOAuth(context.Background())
	if count("oauth_grants") != 0 || count("oauth_tokens") != 0 || count("oauth_codes") != 0 {
		t.Fatal("an idle connection should be gone")
	}

	// No more than the cap of registrations is kept.
	for i := count("oauth_clients"); i < oauthMaxClients; i++ {
		h.srv.db.Write.Exec("INSERT INTO oauth_clients (id, name, redirect_uris, created_at) VALUES (?, 'x', '[]', ?)", fmt.Sprint("filler", i), start.Add(oauthRefreshIdle+time.Hour).Unix())
	}
	if st, out, _ := h.public(t, "POST", "/oauth/register", "application/json", `{"redirect_uris":["https://a.example/c"]}`); st != 429 {
		t.Fatalf("over the cap: %d %v", st, out)
	}
}

// A code or refresh token sent many times at once works once at most, and the
// approval does not survive it.
func TestAppSigninRaces(t *testing.T) {
	h := newHarness(t)
	admin := h.user("admin", RoleAdmin)
	signinOn(t, admin)
	id := h.register(t, "A", appRedirect)
	race := func(form url.Values) (ok int, access string) {
		var mu sync.Mutex
		var wg sync.WaitGroup
		for range 8 {
			wg.Go(func() {
				res, err := http.PostForm(h.url+"/oauth/token", form)
				if err != nil {
					return
				}
				defer res.Body.Close()
				var out struct {
					Access string `json:"access_token"`
				}
				_ = json.NewDecoder(res.Body).Decode(&out)
				mu.Lock()
				defer mu.Unlock()
				if res.StatusCode == 200 {
					ok, access = ok+1, out.Access
				}
			})
		}
		wg.Wait()
		return ok, access
	}
	ok, access := race(codeForm(id, h.approve(t, admin, id, appRedirect), appRedirect))
	if ok > 1 || (access != "" && h.mcpStatus(t, access) != 401) {
		t.Fatalf("raced code: %d successes", ok)
	}
	_, _, refresh := h.connectApp(t, admin)
	var client string
	if err := h.srv.db.Read.QueryRow("SELECT client_id FROM oauth_grants").Scan(&client); err != nil {
		t.Fatal(err)
	}
	ok, access = race(refreshForm(client, refresh))
	if ok > 1 || (access != "" && h.mcpStatus(t, access) != 401) {
		t.Fatalf("raced refresh: %d successes", ok)
	}
}

func TestAppSigninSpecDetails(t *testing.T) {
	h := newHarness(t)
	admin := h.user("admin", RoleAdmin)
	signinOn(t, admin)
	id := h.register(t, "A", appRedirect)
	// redirect_uri is optional at the token endpoint (OAuth 2.1).
	f := codeForm(id, h.approve(t, admin, id, appRedirect), appRedirect)
	f.Del("redirect_uri")
	f.Set("resource", strings.Replace(h.url, "http://", "HTTP://", 1)+"/mcp")
	st, out := h.token(t, f)
	if st != 200 {
		t.Fatalf("token: %d %v", st, out)
	}
	access := out["access_token"].(string)
	for _, res := range []string{h.url + "/MCP", h.url + "/mcp/", h.url + "/mcp#x", h.url + "/mcp?a=1", "https://other.example/mcp"} {
		f := refreshForm(id, out["refresh_token"].(string))
		f.Set("resource", res)
		if st, got := h.token(t, f); st != 400 || got["error"] != "invalid_target" {
			t.Errorf("resource %q: %d %v", res, st, got)
		}
	}
	// A token in the address, or for a request from another site, is refused.
	if st, _, _ := h.public(t, "POST", "/mcp?access_token="+access, "application/json", listTools); st != 400 {
		t.Fatalf("token in query: %d", st)
	}
	if st, _, _ := h.post(t, access, listTools, func(r *http.Request) { r.Header.Set("Origin", "https://evil.example") }); st != 403 {
		t.Fatalf("foreign origin: %d", st)
	}
	// Unknown app tokens don't lock the network out (see
	// TestAppSigninSharedAddress).
	for range 25 {
		h.mcpStatus(t, accessTokenPrefix+strings.Repeat("x", 43))
	}
	if st := h.mcpStatus(t, access); st != 200 {
		t.Fatalf("after guesses: %d", st)
	}
}
