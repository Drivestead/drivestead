package app

// Sign-in for AI apps that can't take a key: a small OAuth 2.1 authorization
// server for the /mcp endpoint. It issues only read access, only for that
// endpoint, and is off until an admin turns it on.
//
//   - Apps are public clients that register themselves (RFC 7591) and must
//     use PKCE with S256.
//   - A signed-in user approves each app and confirms with their password or
//     passkey (apps.go).
//   - Codes and tokens are random, stored as hashes, and single-use where
//     OAuth allows: a code or refresh token seen twice ends the approval.
//
// Drivestead never fetches anything from an app's address.

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"html/template"
	"io"
	"mime"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Drivestead/drivestead/internal/auth"
	"github.com/Drivestead/drivestead/internal/brand"
	"github.com/Drivestead/drivestead/internal/db/store"
	"github.com/Drivestead/drivestead/internal/httpx"
)

const (
	settingAppSignin = "app_signin_enabled"

	oauthScope = "read"

	accessTokenPrefix  = "dsat_"
	refreshTokenPrefix = "dsrt_"

	oauthCodeLife    = time.Minute
	oauthAccessLife  = time.Hour
	oauthRefreshIdle = 90 * 24 * time.Hour
	oauthGrantLife   = 365 * 24 * time.Hour
	// oauthUnapprovedLife is how long a registration nobody approved is kept.
	// When every place is taken, one older than oauthUnapprovedFloor gives way.
	oauthUnapprovedLife  = time.Hour
	oauthUnapprovedFloor = 10 * time.Minute
	// oauthIdleClientLife is how long an app with no approval left is kept.
	oauthIdleClientLife = 7 * 24 * time.Hour
	oauthPendingLife    = 10 * time.Minute

	oauthMaxClients = 200
	oauthMaxPending = 500
	// oauthMaxPendingPerClient bounds the requests one app has waiting.
	oauthMaxPendingPerClient = 20
	// oauthMaxUsedRefresh is how many spent refresh tokens an approval keeps
	// to notice reuse.
	oauthMaxUsedRefresh = 50
	oauthMaxUserApps    = 50
	oauthMaxRedirects   = 5
	oauthMaxURI         = 500
	oauthMaxState       = 2000
	oauthMaxBody        = 8 << 10
)

// oauthHash is how codes and tokens are stored. As with assistant keys, the
// NUL byte can't arrive in a header, so these hashes match nothing else.
func oauthHash(secret string) []byte { return auth.HashToken("oauth\x00" + secret) }

// pendingAuth is an authorization request waiting for its user to decide.
type pendingAuth struct {
	clientID, redirectURI, state, challenge string
	expires                                 time.Time
}

type oauthState struct {
	registrations *auth.Limiter     // registrations per network
	requests      *auth.RateLimiter // other sign-in requests per network
	consent       *stepUpStore      // one passkey confirmation for one decision

	mu      sync.Mutex
	pending map[string]pendingAuth
}

func newOAuthState() *oauthState {
	return &oauthState{
		registrations: auth.NewLimiter(10, time.Hour, time.Hour),
		requests:      auth.NewRateLimiter(60, 30),
		consent:       newStepUpStore(),
		pending:       map[string]pendingAuth{},
	}
}

func (o *oauthState) put(p pendingAuth, now time.Time) string {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.sweepLocked(now)
	// An app makes room from its own requests. When all slots are taken, the
	// app holding the most gives one up.
	count := map[string]int{}
	for _, v := range o.pending {
		count[v.clientID]++
	}
	from := ""
	switch {
	case count[p.clientID] >= oauthMaxPendingPerClient:
		from = p.clientID
	case len(o.pending) >= oauthMaxPending:
		for c, n := range count {
			if from == "" || n > count[from] {
				from = c
			}
		}
	}
	if from != "" {
		var oldest string
		for id, v := range o.pending {
			if v.clientID == from && (oldest == "" || v.expires.Before(o.pending[oldest].expires)) {
				oldest = id
			}
		}
		delete(o.pending, oldest)
	}
	id := auth.RandomToken(32)
	p.expires = now.Add(oauthPendingLife)
	o.pending[id] = p
	return id
}

// get returns a live request, removing it if take is set.
func (o *oauthState) get(id string, now time.Time, take bool) (pendingAuth, bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	p, ok := o.pending[id]
	if !ok || !p.expires.After(now) {
		return pendingAuth{}, false
	}
	if take {
		delete(o.pending, id)
	}
	return p, true
}

func (o *oauthState) sweepLocked(now time.Time) {
	for id, v := range o.pending {
		if !v.expires.After(now) {
			delete(o.pending, id)
		}
	}
}

func (o *oauthState) sweep(now time.Time) {
	o.registrations.Sweep()
	o.requests.Sweep()
	o.consent.sweep(now)
	o.mu.Lock()
	defer o.mu.Unlock()
	o.sweepLocked(now)
}

// sweepOAuth removes what has expired from the database.
func (s *Server) sweepOAuth(ctx context.Context) {
	now := s.now()
	seen, idle := now.Unix(), now.Add(-oauthIdleClientLife).Unix()
	err := errors.Join(
		s.db.W.DeleteExpiredOAuthTokens(ctx, now.Unix()),
		s.db.W.DeleteStaleOAuthGrants(ctx, store.DeleteStaleOAuthGrantsParams{Now: now.Unix(), PendingBefore: now.Add(-2 * oauthCodeLife).Unix()}),
		s.db.W.DeleteUnapprovedOAuthClients(ctx, now.Add(-oauthUnapprovedLife).Unix()),
		// approved_at marks the last time an app was seen with an approval.
		s.db.W.MarkOAuthClientsInUse(ctx, &seen),
		s.db.W.DeleteIdleOAuthClients(ctx, &idle),
	)
	if err != nil && ctx.Err() == nil {
		s.log.Error("app sign-in cleanup", "err", err)
	}
}

// appSigninEnabled reports whether apps may sign in: its own switch, and AI
// assistant access as a whole.
func (s *Server) appSigninEnabled(ctx context.Context) (bool, error) {
	on, err := s.mcpEnabled(ctx)
	if err != nil || !on || !s.appSigninPossible() {
		return false, err
	}
	v, err := s.db.R.GetSystemSetting(ctx, settingAppSignin)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return v == "true", err
}

// appSigninPossible reports whether the address is safe to issue tokens on:
// HTTPS, or this computer for testing.
func (s *Server) appSigninPossible() bool {
	return s.cfg.BaseURL.Scheme == "https" || isLoopbackHost(s.cfg.BaseURL.Hostname())
}

func (s *Server) issuer() string      { return s.cfg.Origin() + s.cfg.BasePath() }
func (s *Server) mcpResource() string { return s.issuer() + mcpPath }
func (s *Server) resourceMeta() string {
	return s.issuer() + "/.well-known/oauth-protected-resource" + mcpPath
}

// oauthGate answers 404 while sign-in is off, and limits how fast one network
// may ask.
func (s *Server) oauthGate(w http.ResponseWriter, r *http.Request) bool {
	on, err := s.appSigninEnabled(r.Context())
	if err != nil {
		s.dbErr(w, r, err)
		return false
	}
	if !on {
		notFound(w)
		return false
	}
	if !s.oauth.requests.Allow(httpx.ClientNetwork(r)) {
		oauthError(w, http.StatusTooManyRequests, "temporarily_unavailable", "too many requests")
		return false
	}
	return true
}

func oauthError(w http.ResponseWriter, status int, code, description string) {
	w.Header().Set("Cache-Control", "no-store")
	httpx.JSON(w, status, map[string]string{"error": code, "error_description": description})
}

// --- discovery ---

func (s *Server) handleResourceMetadata(w http.ResponseWriter, r *http.Request) {
	if !s.oauthGate(w, r) {
		return
	}
	writeJSON(w, map[string]any{
		"resource":                 s.mcpResource(),
		"resource_name":            brand.Name,
		"authorization_servers":    []string{s.issuer()},
		"bearer_methods_supported": []string{"header"},
		"scopes_supported":         []string{oauthScope},
	})
}

func (s *Server) handleAuthServerMetadata(w http.ResponseWriter, r *http.Request) {
	if !s.oauthGate(w, r) {
		return
	}
	base := s.issuer()
	writeJSON(w, map[string]any{
		"issuer":                                         base,
		"authorization_endpoint":                         base + "/oauth/authorize",
		"token_endpoint":                                 base + "/oauth/token",
		"registration_endpoint":                          base + "/oauth/register",
		"revocation_endpoint":                            base + "/oauth/revoke",
		"response_types_supported":                       []string{"code"},
		"response_modes_supported":                       []string{"query"},
		"grant_types_supported":                          []string{"authorization_code", "refresh_token"},
		"code_challenge_methods_supported":               []string{"S256"},
		"token_endpoint_auth_methods_supported":          []string{"none"},
		"revocation_endpoint_auth_methods_supported":     []string{"none"},
		"scopes_supported":                               []string{oauthScope},
		"authorization_response_iss_parameter_supported": true,
	})
}

// --- registration ---

func isLoopbackHost(h string) bool {
	if h == "localhost" {
		return true
	}
	a, err := netip.ParseAddr(h)
	return err == nil && a.IsLoopback()
}

// parseRedirect accepts an https address, or http to the user's own computer.
func parseRedirect(raw string) (*url.URL, bool) {
	if len(raw) == 0 || len(raw) > oauthMaxURI {
		return nil, false
	}
	for _, c := range raw {
		// Spaces, control and non-ASCII characters: a host must look like
		// what it is on the permission page.
		if c <= ' ' || c > '~' || c == '\\' {
			return nil, false
		}
	}
	u, err := url.Parse(raw)
	if err != nil || u.Opaque != "" || u.User != nil || u.Hostname() == "" || strings.Contains(raw, "#") {
		return nil, false
	}
	if strings.ContainsAny(u.Hostname(), "*%") {
		return nil, false
	}
	if u.Scheme != "https" && (u.Scheme != "http" || !isLoopbackHost(u.Hostname())) {
		return nil, false
	}
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil || q.Has("code") || q.Has("state") || q.Has("iss") || q.Has("error") {
		return nil, false
	}
	return u, true
}

// redirectAllowed reports whether asked is one of the registered addresses:
// exactly, except that an app on the user's computer may pick any port.
func redirectAllowed(registered []string, asked string) (*url.URL, bool) {
	u, ok := parseRedirect(asked)
	if !ok {
		return nil, false
	}
	if slices.Contains(registered, asked) {
		return u, true
	}
	if u.Scheme != "http" {
		return nil, false
	}
	for _, raw := range registered {
		v, ok := parseRedirect(raw)
		if ok && v.Scheme == "http" && v.Hostname() == u.Hostname() && v.EscapedPath() == u.EscapedPath() && v.RawQuery == u.RawQuery {
			return u, true
		}
	}
	return nil, false
}

// appName makes the name an app gave itself safe to show.
func appName(s string) string {
	s = strings.Join(strings.Fields(mcpText(s, 80)), " ")
	if s == "" {
		return "Unnamed app"
	}
	return s
}

func (s *Server) handleOAuthRegister(w http.ResponseWriter, r *http.Request) {
	if !s.oauthGate(w, r) {
		return
	}
	if ct, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); ct != "application/json" {
		oauthError(w, http.StatusBadRequest, "invalid_client_metadata", "content type must be application/json")
		return
	}
	// Unknown fields are ignored, as RFC 7591 requires.
	var in struct {
		Name      string   `json:"client_name"`
		Redirects []string `json:"redirect_uris"`
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, oauthMaxBody))
	if err != nil || json.Unmarshal(body, &in) != nil {
		oauthError(w, http.StatusBadRequest, "invalid_client_metadata", "invalid or oversized JSON")
		return
	}
	if len(in.Redirects) == 0 || len(in.Redirects) > oauthMaxRedirects {
		oauthError(w, http.StatusBadRequest, "invalid_redirect_uri", "give one to five redirect_uris")
		return
	}
	for _, raw := range in.Redirects {
		if _, ok := parseRedirect(raw); !ok {
			oauthError(w, http.StatusBadRequest, "invalid_redirect_uri", "use https, or http to localhost, without a fragment")
			return
		}
	}
	ok, _, wait := s.oauth.registrations.Take(httpx.ClientNetwork(r))
	if !ok {
		tooMany(w, wait)
		return
	}
	now := s.now()
	if err := s.db.W.DeleteUnapprovedOAuthClients(r.Context(), now.Add(-oauthUnapprovedLife).Unix()); err != nil {
		s.dbErr(w, r, err)
		return
	}
	uris, err := json.Marshal(in.Redirects)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	id, name := auth.RandomToken(24), appName(in.Name)
	full := false
	err = s.db.Tx(r.Context(), func(q *store.Queries) error {
		n, err := q.CountOAuthClients(r.Context())
		if err == nil && n >= oauthMaxClients {
			var freed int64
			freed, err = q.DeleteOldestUnapprovedOAuthClient(r.Context(), now.Add(-oauthUnapprovedFloor).Unix())
			n -= freed
		}
		if err != nil || n >= oauthMaxClients {
			full = err == nil
			return err
		}
		return q.CreateOAuthClient(r.Context(), store.CreateOAuthClientParams{ID: id, Name: name, RedirectUris: string(uris), CreatedAt: now.Unix()})
	})
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	if full {
		oauthError(w, http.StatusTooManyRequests, "temporarily_unavailable", "too many apps are registered")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	httpx.JSON(w, http.StatusCreated, map[string]any{
		"client_id":                  id,
		"client_id_issued_at":        now.Unix(),
		"client_name":                name,
		"redirect_uris":              in.Redirects,
		"grant_types":                []string{"authorization_code", "refresh_token"},
		"response_types":             []string{"code"},
		"token_endpoint_auth_method": "none",
	})
}

// oauthClient loads a registered app and its redirect addresses.
func (s *Server) oauthClient(ctx context.Context, id string) (store.OauthClient, []string, error) {
	c, err := s.db.R.GetOAuthClient(ctx, id)
	if err != nil {
		return c, nil, err
	}
	var uris []string
	return c, uris, json.Unmarshal([]byte(c.RedirectUris), &uris)
}

// --- authorization ---

// oneOfEach reports whether no parameter is repeated (RFC 6749 section 3.1).
// "resource" may be (RFC 8707).
func oneOfEach(v url.Values) bool {
	for k, x := range v {
		if k != "resource" && len(x) > 1 {
			return false
		}
	}
	return true
}

func (s *Server) resourceOK(v url.Values) bool {
	for _, res := range v["resource"] {
		// Scheme and host may be written in either case; nothing else may
		// differ.
		u, err := url.Parse(res)
		if err != nil || strings.Contains(res, "#") {
			return false
		}
		u.Scheme, u.Host = strings.ToLower(u.Scheme), strings.ToLower(u.Host)
		want, err := url.Parse(s.mcpResource())
		if err != nil {
			return false
		}
		want.Scheme, want.Host = strings.ToLower(want.Scheme), strings.ToLower(want.Host)
		if u.String() != want.String() {
			return false
		}
	}
	return true
}

// isPKCEValue checks the characters and length RFC 7636 allows.
func isPKCEValue(v string) bool {
	if len(v) < 43 || len(v) > 128 {
		return false
	}
	return !strings.ContainsFunc(v, func(c rune) bool {
		return (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') && !strings.ContainsRune("-._~", c)
	})
}

// authorizeProblem shows what was wrong to the person in the browser. It never
// redirects: anyone can register an app, so a redirect on error would let a
// link to this site send people anywhere (RFC 9700 section 4.11.2).
func authorizeProblem(w http.ResponseWriter, why string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusBadRequest)
	_ = authorizeProblemPage.Execute(w, map[string]string{"App": brand.Name, "Why": why})
}

var authorizeProblemPage = template.Must(template.New("problem").Parse(`<!doctype html><meta charset="utf-8">` +
	`<meta name="viewport" content="width=device-width"><title>{{.App}}</title>` +
	`<h1>This app couldn't be connected</h1><p>{{.Why}}</p>` +
	`<p>Nothing was shared. Remove the connection in the app and add it again.</p>`))

// handleOAuthAuthorize checks an app's request and hands it to the permission
// page. It grants nothing.
func (s *Server) handleOAuthAuthorize(w http.ResponseWriter, r *http.Request) {
	if !s.oauthGate(w, r) {
		return
	}
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || !oneOfEach(q) {
		authorizeProblem(w, "The request is malformed.")
		return
	}
	client, uris, err := s.oauthClient(r.Context(), q.Get("client_id"))
	if errors.Is(err, sql.ErrNoRows) {
		authorizeProblem(w, "This app isn't registered here, or its registration expired.")
		return
	}
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	if _, ok := redirectAllowed(uris, q.Get("redirect_uri")); !ok {
		authorizeProblem(w, "The app asked to be answered at an address it didn't register.")
		return
	}
	switch {
	case q.Get("response_type") != "code":
		authorizeProblem(w, "The app asked for a kind of sign-in that isn't supported.")
	case q.Get("code_challenge_method") != "S256" || !isPKCEValue(q.Get("code_challenge")):
		authorizeProblem(w, "The app didn't protect its request (PKCE with S256 is required).")
	case !s.resourceOK(q):
		authorizeProblem(w, "The app asked for access to a different service.")
	case len(q.Get("state")) > oauthMaxState:
		authorizeProblem(w, "The request is too large.")
	default:
		id := s.oauth.put(pendingAuth{clientID: client.ID, redirectURI: q.Get("redirect_uri"),
			state: q.Get("state"), challenge: q.Get("code_challenge")}, s.now())
		w.Header().Set("Cache-Control", "no-store")
		http.Redirect(w, r, s.cfg.BasePath()+"/connect?request="+url.QueryEscape(id), http.StatusFound)
	}
}

// --- tokens ---

// oauthForm reads a form-encoded body with no repeated parameters.
func oauthForm(w http.ResponseWriter, r *http.Request) (url.Values, bool) {
	ct, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, oauthMaxBody))
	if ct != "application/x-www-form-urlencoded" || err != nil || r.URL.RawQuery != "" {
		oauthError(w, http.StatusBadRequest, "invalid_request", "send a form-encoded body and no query")
		return nil, false
	}
	v, err := url.ParseQuery(string(body))
	if err != nil || !oneOfEach(v) {
		oauthError(w, http.StatusBadRequest, "invalid_request", "malformed or repeated parameters")
		return nil, false
	}
	return v, true
}

func (s *Server) handleOAuthToken(w http.ResponseWriter, r *http.Request) {
	if !s.oauthGate(w, r) {
		return
	}
	// No failed-attempt lockout here: codes and tokens are too long to guess,
	// and hosted apps share addresses. oauthGate limits the rate.
	v, ok := oauthForm(w, r)
	if !ok {
		return
	}
	if _, err := s.db.R.GetOAuthClient(r.Context(), v.Get("client_id")); err != nil {
		if !errors.Is(err, sql.ErrNoRows) {
			s.dbErr(w, r, err)
			return
		}
		oauthError(w, http.StatusUnauthorized, "invalid_client", "unknown client_id")
		return
	}
	if !s.resourceOK(v) {
		oauthError(w, http.StatusBadRequest, "invalid_target", "unknown resource")
		return
	}
	switch v.Get("grant_type") {
	case "authorization_code":
		s.redeemCode(w, r, v)
	case "refresh_token":
		s.redeemRefresh(w, r, v)
	default:
		oauthError(w, http.StatusBadRequest, "unsupported_grant_type", "use authorization_code or refresh_token")
	}
}

func invalidGrant(w http.ResponseWriter) {
	oauthError(w, http.StatusBadRequest, "invalid_grant", "the code or token is invalid, expired or already used")
}

// endReusedGrant ends an approval whose code or refresh token was presented a
// second time: someone else holds a copy.
func (s *Server) endReusedGrant(r *http.Request, g store.OauthGrant, u store.User, what string) error {
	if err := s.db.W.DeleteOAuthGrant(context.WithoutCancel(r.Context()), g.ID); err != nil {
		return err
	}
	s.audit(r, &u.ID, u.Username, "app_disconnected", what+" used twice")
	return nil
}

func (s *Server) redeemCode(w http.ResponseWriter, r *http.Request, v url.Values) {
	hash := oauthHash(v.Get("code"))
	row, err := s.db.R.GetOAuthCode(r.Context(), hash)
	if errors.Is(err, sql.ErrNoRows) {
		invalidGrant(w)
		return
	}
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	g, now := row.OauthGrant, s.unix()
	if g.ClientID != v.Get("client_id") {
		invalidGrant(w)
		return
	}
	// Marking the code used comes first, so it gets one try.
	n, err := s.db.W.UseOAuthCode(r.Context(), store.UseOAuthCodeParams{Now: &now, Hash: hash})
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	if n == 0 {
		if err := s.endReusedGrant(r, g, row.User, "sign-in code"); err != nil {
			s.dbErr(w, r, err)
			return
		}
		invalidGrant(w)
		return
	}
	verifier := v.Get("code_verifier")
	sum := sha256.Sum256([]byte(verifier))
	if row.OauthCode.ExpiresAt <= now || g.ExpiresAt <= now || row.User.DisabledAt != nil ||
		// OAuth 2.1 drops redirect_uri here; PKCE binds the code. An app that
		// still sends it must send the same one.
		(v.Has("redirect_uri") && v.Get("redirect_uri") != row.OauthCode.RedirectUri) || !isPKCEValue(verifier) ||
		!auth.EqualTokens(base64.RawURLEncoding.EncodeToString(sum[:]), row.OauthCode.Challenge) {
		invalidGrant(w)
		return
	}
	s.issueTokens(w, r, g, true)
}

func (s *Server) redeemRefresh(w http.ResponseWriter, r *http.Request, v url.Values) {
	token := v.Get("refresh_token")
	row, err := s.db.R.GetOAuthToken(r.Context(), oauthHash(token))
	if errors.Is(err, sql.ErrNoRows) || (err == nil && row.OauthToken.Kind != "refresh") {
		invalidGrant(w)
		return
	}
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	g, now := row.OauthGrant, s.unix()
	if g.ClientID != v.Get("client_id") {
		invalidGrant(w)
		return
	}
	n, err := s.db.W.UseOAuthToken(r.Context(), store.UseOAuthTokenParams{Now: &now, Hash: row.OauthToken.Hash})
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	if n == 0 {
		if err := s.endReusedGrant(r, g, row.User, "refresh token"); err != nil {
			s.dbErr(w, r, err)
			return
		}
		invalidGrant(w)
		return
	}
	if row.OauthToken.ExpiresAt <= now || g.ExpiresAt <= now || row.User.DisabledAt != nil {
		invalidGrant(w)
		return
	}
	s.issueTokens(w, r, g, false)
}

// issueTokens writes a new access and refresh token for an approval. It fails
// if the approval was ended meanwhile (the tokens' foreign key).
func (s *Server) issueTokens(w http.ResponseWriter, r *http.Request, g store.OauthGrant, first bool) {
	access, refresh := accessTokenPrefix+auth.RandomToken(32), refreshTokenPrefix+auth.RandomToken(32)
	now := s.now()
	accessEnds := min(now.Add(oauthAccessLife).Unix(), g.ExpiresAt)
	refreshEnds := min(now.Add(oauthRefreshIdle).Unix(), g.ExpiresAt)
	ctx := r.Context()
	err := s.db.Tx(ctx, func(q *store.Queries) error {
		if first {
			at := now.Unix()
			if err := q.ActivateOAuthGrant(ctx, store.ActivateOAuthGrantParams{Now: &at, ID: g.ID}); err != nil {
				return err
			}
		}
		if err := q.DeleteGrantAccessTokens(ctx, g.ID); err != nil {
			return err
		}
		if err := q.TrimUsedRefreshTokens(ctx, store.TrimUsedRefreshTokensParams{GrantID: g.ID, Keep: oauthMaxUsedRefresh}); err != nil {
			return err
		}
		if err := q.CreateOAuthToken(ctx, store.CreateOAuthTokenParams{Hash: oauthHash(access), GrantID: g.ID, Kind: "access", ExpiresAt: accessEnds}); err != nil {
			return err
		}
		return q.CreateOAuthToken(ctx, store.CreateOAuthTokenParams{Hash: oauthHash(refresh), GrantID: g.ID, Kind: "refresh", ExpiresAt: refreshEnds})
	})
	if isConstraint(err, "FOREIGN KEY") {
		invalidGrant(w)
		return
	}
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	writeJSON(w, map[string]any{
		"access_token":  access,
		"token_type":    "Bearer",
		"expires_in":    accessEnds - now.Unix(),
		"refresh_token": refresh,
		"scope":         oauthScope,
	})
}

// handleOAuthRevoke ends the approval a token belongs to (RFC 7009). It says
// the same whether or not the token existed.
func (s *Server) handleOAuthRevoke(w http.ResponseWriter, r *http.Request) {
	if !s.oauthGate(w, r) {
		return
	}
	v, ok := oauthForm(w, r)
	if !ok {
		return
	}
	row, err := s.db.R.GetOAuthToken(r.Context(), oauthHash(v.Get("token")))
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		s.dbErr(w, r, err)
		return
	}
	if err == nil && row.OauthGrant.ClientID == v.Get("client_id") {
		if err := s.db.W.DeleteOAuthGrant(r.Context(), row.OauthGrant.ID); err != nil {
			s.dbErr(w, r, err)
			return
		}
		s.audit(r, &row.User.ID, row.User.Username, "app_disconnected", "by the app")
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
}
