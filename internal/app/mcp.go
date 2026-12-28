package app

// The /mcp endpoint lets an AI assistant read the records of one user over
// the Model Context Protocol (Streamable HTTP, stateless).
//
// It is read-only, off until an admin turns it on, and takes only
// "AI assistant" keys (a kind of API key that works here and nowhere else) or,
// if apps may sign in, their access tokens (oauth.go).
// Cookies are ignored, so a browser session never authorises anything here.
// The tools are in mcp_tools.go.

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Drivestead/drivestead/internal/auth"
	"github.com/Drivestead/drivestead/internal/brand"
	"github.com/Drivestead/drivestead/internal/db/store"
	"github.com/Drivestead/drivestead/internal/httpx"
)

const (
	settingMCPEnabled = "mcp_enabled"

	mcpPath        = "/mcp"
	mcpMaxBody     = 64 << 10
	mcpTimeout     = 30 * time.Second
	mcpConcurrency = 4
	// mcpAuditEvery limits the audit log to one entry per key, tool and
	// vehicle in this time, so a chatty assistant can't flood it.
	mcpAuditEvery = 10 * time.Minute
)

// assistantKeyHash is how the secret of an AI assistant key is stored. The
// NUL byte can't be sent in an HTTP header, so no "Authorization" value sent
// to the REST API can ever hash to the same thing.
func assistantKeyHash(secret string) []byte { return auth.HashToken("assistant\x00" + secret) }

// mcpState is the endpoint's in-memory state.
type mcpState struct {
	limiter *auth.RateLimiter // requests per key
	slots   chan struct{}     // requests being served
	schemas *mcp.SchemaCache

	mu      sync.Mutex
	audited map[mcpAuditKey]time.Time
}

type mcpAuditKey struct {
	keyID     int64
	tool      string
	vehicleID int64
}

func newMCPState() mcpState {
	return mcpState{
		limiter: auth.NewRateLimiter(120, 40),
		slots:   make(chan struct{}, mcpConcurrency),
		schemas: mcp.NewSchemaCache(),
		audited: map[mcpAuditKey]time.Time{},
	}
}

// shouldAudit reports whether this call is due an audit entry.
func (m *mcpState) shouldAudit(k mcpAuditKey, now time.Time) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if last, ok := m.audited[k]; ok && now.Sub(last) < mcpAuditEvery {
		return false
	}
	m.audited[k] = now
	return true
}

func (m *mcpState) sweep(now time.Time) {
	m.limiter.Sweep()
	m.mu.Lock()
	defer m.mu.Unlock()
	for k, at := range m.audited {
		if now.Sub(at) >= mcpAuditEvery {
			delete(m.audited, k)
		}
	}
}

func (s *Server) mcpEnabled(ctx context.Context) (bool, error) {
	v, err := s.db.R.GetSystemSetting(ctx, settingMCPEnabled)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return v == "true", err
}

// mcpHostAllowed reports whether the request names the configured address.
// It defends against DNS rebinding. The port is not compared, because common
// proxy settings drop it.
func (s *Server) mcpHostAllowed(host string) bool {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
	return strings.EqualFold(host, s.cfg.BaseURL.Hostname())
}

// handleMCP checks a request and hands it to the protocol library.
func (s *Server) handleMCP(w http.ResponseWriter, r *http.Request) {
	// Credentials belong in the Authorization header. A query string would
	// end up in proxy logs, so none is accepted.
	if r.URL.RawQuery != "" || r.URL.ForceQuery {
		httpx.Error(w, http.StatusBadRequest, "this address takes no query parameters")
		return
	}
	if !s.mcpHostAllowed(r.Host) {
		httpx.Error(w, http.StatusForbidden, "use the address "+brand.Name+" is configured with")
		return
	}
	// AI apps send no Origin. A browser page on another site does.
	if o := r.Header.Values("Origin"); len(o) > 0 && (len(o) != 1 || o[0] != s.cfg.Origin()) {
		httpx.Error(w, http.StatusForbidden, "requests from other sites are not allowed")
		return
	}
	p := s.authenticateAssistant(w, r)
	if p == nil {
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		httpx.Error(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), mcpTimeout)
	defer cancel()

	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, mcpMaxBody))
	if err != nil {
		httpx.Error(w, http.StatusRequestEntityTooLarge, "request body too large")
		return
	}
	// One message per request: a batch would run many tools for the price of
	// one against the rate limit.
	if t := bytes.TrimLeft(body, " \t\r\n"); len(t) > 0 && t[0] == '[' {
		httpx.Error(w, http.StatusBadRequest, "batched requests are not supported")
		return
	}

	select {
	case s.mcp.slots <- struct{}{}:
		defer func() { <-s.mcp.slots }()
	case <-ctx.Done():
		httpx.Error(w, http.StatusServiceUnavailable, "busy; try again")
		return
	}

	r = r.WithContext(context.WithValue(ctx, principalKey{}, p))
	r.Body = io.NopCloser(bytes.NewReader(body))
	w.Header().Set("Cache-Control", "no-store")

	// A server per request holds the caller, so a tool can't run for anyone
	// else.
	server := s.newMCPServer(r, p)
	mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{
		Stateless:    true,
		JSONResponse: true,
		// Its check refuses a proxy on the same machine; mcpHostAllowed
		// does the job above.
		DisableLocalhostProtection:   true,
		MaxRequestBodyBytes:          mcpMaxBody,
		PropagateRequestCancellation: true,
		StreamKeepAlive:              -1,
	}).ServeHTTP(w, r)
}

// authenticateAssistant accepts an AI assistant key or a signed-in app's
// access token in the Authorization header, and nothing else. On failure it writes the response.
func (s *Server) authenticateAssistant(w http.ResponseWriter, r *http.Request) *Principal {
	signin := false
	fail := func(status int, msg string) *Principal {
		if status == http.StatusUnauthorized {
			challenge := `Bearer realm="drivestead-mcp"`
			if signin {
				// Tells an app where to sign in (RFC 9728).
				challenge += `, resource_metadata="` + s.resourceMeta() + `", scope="` + oauthScope + `"`
				if r.Header.Get("Authorization") != "" {
					challenge += `, error="invalid_token"`
				}
			}
			w.Header().Set("WWW-Authenticate", challenge)
		}
		httpx.Error(w, status, msg)
		return nil
	}
	ip, from := httpx.ClientIP(r), httpx.ClientNetwork(r)
	// The failed-attempt count is shared with the REST API.
	if ok, _ := s.loginIPLimiter.Allowed("api:" + from); !ok {
		return fail(http.StatusTooManyRequests, "too many failed attempts")
	}
	if !s.apiLimiter.Allow("mcp:" + from) {
		return fail(http.StatusTooManyRequests, "rate limit exceeded")
	}
	enabled, err := s.mcpEnabled(r.Context())
	if err != nil || !enabled {
		return fail(http.StatusForbidden, "AI assistant access is turned off by the administrator")
	}
	signin, err = s.appSigninEnabled(r.Context())
	if err != nil {
		return fail(http.StatusInternalServerError, "internal error")
	}
	authz := r.Header.Values("Authorization")
	if len(authz) == 0 {
		return fail(http.StatusUnauthorized, "use Authorization: Bearer <AI assistant key>")
	}
	token, isApp := appToken(authz)
	if isApp && !signin {
		// Sign-in was switched off; its apps aren't guessing keys.
		return fail(http.StatusUnauthorized, "sign-in for apps is turned off")
	}
	if isApp {
		p, known := s.authenticateApp(r.Context(), token)
		if p.Principal == nil {
			// An expired token is an app's normal cue to refresh, not a
			// guess.
			if !known {
				s.loginIPLimiter.Fail("api:" + from)
			}
			return fail(http.StatusUnauthorized, "invalid or expired token")
		}
		if !s.mcp.limiter.Allow(p.limitKey) {
			return fail(http.StatusTooManyRequests, "rate limit exceeded")
		}
		return p.Principal
	}
	row, ok := s.lookupAssistantKey(r.Context(), authz)
	if !ok {
		s.loginIPLimiter.Fail("api:" + from)
		return fail(http.StatusUnauthorized, "invalid AI assistant key")
	}
	now := s.unix()
	switch {
	case row.ApiKey.RevokedAt != nil:
		return fail(http.StatusUnauthorized, "key revoked")
	case row.ApiKey.ExpiresAt <= now:
		return fail(http.StatusUnauthorized, "key expired")
	case row.User.DisabledAt != nil:
		return fail(http.StatusUnauthorized, "account disabled")
	}
	if !s.mcp.limiter.Allow(row.ApiKey.Prefix) {
		return fail(http.StatusTooManyRequests, "rate limit exceeded")
	}
	if row.ApiKey.LastUsedAt == nil || now-*row.ApiKey.LastUsedAt > 60 {
		_ = s.db.W.TouchAPIKey(r.Context(), store.TouchAPIKeyParams{LastUsedAt: &now, LastUsedIp: &ip, ID: row.ApiKey.ID})
	}
	k := row.ApiKey
	k.Scope = "read" // whatever is stored, nothing here writes
	return &Principal{User: row.User, APIKey: &k}
}

// appToken returns the access token in an Authorization header.
func appToken(authz []string) (string, bool) {
	if len(authz) != 1 {
		return "", false
	}
	scheme, token, ok := strings.Cut(authz[0], " ")
	token = strings.TrimSpace(token)
	return token, ok && strings.EqualFold(scheme, "Bearer") && strings.HasPrefix(token, accessTokenPrefix)
}

type appPrincipal struct {
	*Principal
	limitKey string
}

// authenticateApp checks an app's access token. known reports that the token
// exists, even if it can no longer be used.
func (s *Server) authenticateApp(ctx context.Context, token string) (_ appPrincipal, known bool) {
	row, err := s.db.R.GetOAuthToken(ctx, oauthHash(token))
	if err != nil {
		if !errors.Is(err, sql.ErrNoRows) {
			s.log.Error("app token lookup", "err", err)
		}
		return appPrincipal{}, false
	}
	now, g := s.unix(), row.OauthGrant
	if row.OauthToken.Kind != "access" || row.OauthToken.ExpiresAt <= now || g.ExpiresAt <= now || row.User.DisabledAt != nil {
		return appPrincipal{}, true
	}
	if g.LastUsedAt == nil || now-*g.LastUsedAt > 60 {
		_ = s.db.W.TouchOAuthGrant(ctx, store.TouchOAuthGrantParams{Now: &now, ID: g.ID})
	}
	// Stands in for an API key: read only, never admin, named in the audit
	// log. The negative ID keeps it apart from real keys.
	k := &store.ApiKey{ID: -g.ID, UserID: row.User.ID, Name: row.ClientName, Scope: "read"}
	return appPrincipal{&Principal{User: row.User, APIKey: k}, fmt.Sprintf("app:%d", g.ID)}, true
}

func (s *Server) lookupAssistantKey(ctx context.Context, authz []string) (store.GetAPIKeyByPrefixRow, bool) {
	var none store.GetAPIKeyByPrefixRow
	if len(authz) != 1 {
		return none, false
	}
	scheme, token, ok := strings.Cut(authz[0], " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return none, false
	}
	rest, ok := strings.CutPrefix(strings.TrimSpace(token), apiKeyPrefix)
	prefix, secret, ok2 := strings.Cut(rest, "_")
	if !ok || !ok2 || len(prefix) != 8 || len(secret) < 32 {
		return none, false
	}
	row, err := s.db.R.GetAPIKeyByPrefix(ctx, prefix)
	if err != nil {
		if !errors.Is(err, sql.ErrNoRows) {
			s.log.Error("assistant key lookup", "err", err)
		}
		return none, false
	}
	if !auth.EqualTokens(string(row.ApiKey.KeyHash), string(assistantKeyHash(secret))) || row.Assistant != 1 {
		return none, false
	}
	return row, true
}
